package application

import (
	"context"
	"fmt"
	"strings"
	"sync"

	"portico/internal/routing/domain"
	"portico/internal/shared/kernel"
)

type Repository interface {
	GetProfile(ctx context.Context, platform kernel.Platform) (domain.RouteProfile, error)
	SaveProfile(ctx context.Context, profile domain.RouteProfile) (domain.RouteProfile, error)
	GetAppPreferences(ctx context.Context) (domain.AppPreferences, error)
	SaveAppPreferences(ctx context.Context, preferences domain.AppPreferences) (domain.AppPreferences, error)
	// ReplaceAll 在单个事务里替换偏好与全部 profile（云端快照恢复用）。
	ReplaceAll(ctx context.Context, preferences domain.AppPreferences, profiles []domain.RouteProfile) error
}

// ProxyConfigSink 在偏好保存成功后接收最新代理配置（由 relay server 实现）。
// 通知必须发生在 application 层："偏好持久化 ⇒ 中继立即生效"这一不变式
// 对所有调用入口（UI facade、configsync 快照恢复）都要成立，不能只在
// 某个 facade 里维护。
type ProxyConfigSink interface {
	SetProxyConfig(enabled bool, url string)
}

// ProviderLifecycleSink 在供应商退出路由（被删除或被归档）并已落库后接收通知，
// 由组合根接到会话上下文，解除指向这些供应商的会话绑定。routing 不依赖 sessions；
// 所有写入口（界面保存、模型映射变更、configsync 快照恢复）都经同一处通知。
type ProviderLifecycleSink interface {
	ProvidersRetired(platform kernel.Platform, ids []kernel.ProviderID)
}

type Service struct {
	repo Repository

	profileCacheMu sync.RWMutex
	profileCache   map[kernel.Platform]domain.RouteProfile

	// writeMu 串行化全部 profile 写入（整份保存、快照恢复、模型映射变更）：
	// 分配标识、校验"标识必须已存在"以及保存前后求差，都必须基于同一个当前版本。
	writeMu sync.Mutex

	proxySinkMu sync.RWMutex
	proxySink   ProxyConfigSink

	lifecycleSinkMu sync.RWMutex
	lifecycleSink   ProviderLifecycleSink
}

func NewService(repo Repository) *Service {
	return &Service{
		repo:         repo,
		profileCache: make(map[kernel.Platform]domain.RouteProfile),
	}
}

func (s *Service) GetProfile(ctx context.Context, platform string) (domain.RouteProfile, error) {
	parsed, err := kernel.ParsePlatform(platform)
	if err != nil {
		return domain.RouteProfile{}, err
	}
	return s.getProfile(ctx, parsed)
}

func (s *Service) SaveProfile(ctx context.Context, profile domain.RouteProfile) (domain.RouteProfile, error) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	return s.saveProfileLocked(ctx, profile, true)
}

// SaveModelMappingScheme creates or updates one scheme without changing the
// active scheme unless activate is true. Editing an active scheme updates the
// compatibility ModelMapping mirror through RouteProfile.Normalize.
func (s *Service) SaveModelMappingScheme(
	ctx context.Context,
	platform string,
	providerID kernel.ProviderID,
	originalName string,
	scheme domain.ModelMappingScheme,
	activate bool,
) (domain.RouteProfile, error) {
	scheme.Name = strings.TrimSpace(scheme.Name)
	originalName = strings.TrimSpace(originalName)
	normalizedMapping := make(map[string]string, len(scheme.Mapping))
	for requestModel, targetModel := range scheme.Mapping {
		requestModel = strings.TrimSpace(requestModel)
		targetModel = strings.TrimSpace(targetModel)
		if requestModel == "" || targetModel == "" {
			return domain.RouteProfile{}, fmt.Errorf("模型映射规则的请求模型和目标模型不能为空")
		}
		if _, exists := normalizedMapping[requestModel]; exists {
			return domain.RouteProfile{}, fmt.Errorf("请求模型重复：%s", requestModel)
		}
		normalizedMapping[requestModel] = targetModel
	}
	scheme.Mapping = normalizedMapping

	return s.mutateModelMapping(ctx, platform, providerID, func(provider *domain.Provider) error {
		index := -1
		if originalName != "" {
			index = findModelMappingScheme(provider.ModelMappingSchemes, originalName)
			if index < 0 {
				return fmt.Errorf("模型映射方案不存在：%s", originalName)
			}
		}
		for idx, existing := range provider.ModelMappingSchemes {
			if idx != index && strings.EqualFold(existing.Name, scheme.Name) {
				return fmt.Errorf("模型映射方案名称重复：%s", scheme.Name)
			}
		}
		if index < 0 {
			// 普通新建/同供应商复制不携带来源信息；跨供应商复制必须走
			// CopyModelMappingScheme，由后端从当前 profile 写入可信来源。
			scheme.CopiedFromProviderID = ""
			scheme.CopiedFromProviderName = ""
			scheme.CopiedFromSchemeName = ""
			provider.ModelMappingSchemes = append(provider.ModelMappingSchemes, scheme)
		} else {
			original := provider.ModelMappingSchemes[index]
			scheme.CopiedFromProviderID = original.CopiedFromProviderID
			scheme.CopiedFromProviderName = original.CopiedFromProviderName
			scheme.CopiedFromSchemeName = original.CopiedFromSchemeName
			if strings.EqualFold(provider.ActiveModelMappingScheme, originalName) {
				provider.ActiveModelMappingScheme = scheme.Name
			}
			provider.ModelMappingSchemes[index] = scheme
		}
		if activate {
			provider.ActiveModelMappingScheme = scheme.Name
		}
		return nil
	})
}

// CopyModelMappingScheme 在同一客户端 profile 内跨供应商复制方案。
// 来源与目标在一次 modelMappingMu 临界区内读取和保存，副本默认不启用，
// 且只复制映射规则，不携带来源供应商的模型白名单、凭证或其他配置。
func (s *Service) CopyModelMappingScheme(
	ctx context.Context,
	platform string,
	sourceProviderID kernel.ProviderID,
	sourceSchemeName string,
	targetProviderID kernel.ProviderID,
	targetSchemeName string,
) (domain.RouteProfile, error) {
	targetSchemeName = strings.TrimSpace(targetSchemeName)
	if targetSchemeName == "" {
		return domain.RouteProfile{}, fmt.Errorf("模型映射方案名称不能为空")
	}
	if sourceProviderID == targetProviderID {
		return domain.RouteProfile{}, fmt.Errorf("跨供应商复制的来源和目标不能相同")
	}

	return s.mutateModelMappingProfile(ctx, platform, func(profile *domain.RouteProfile) error {
		target := profile.FindProviderByID(targetProviderID)
		if target == nil {
			return fmt.Errorf("provider %s not found", targetProviderID)
		}
		source := profile.FindProviderByID(sourceProviderID)
		if source == nil {
			return fmt.Errorf("来源供应商不存在：%s", sourceProviderID)
		}
		if source.Archived {
			return fmt.Errorf("不能从已归档供应商复制模型映射方案")
		}
		sourceIndex := findModelMappingScheme(source.ModelMappingSchemes, sourceSchemeName)
		if sourceIndex < 0 {
			return fmt.Errorf("模型映射方案不存在：%s", strings.TrimSpace(sourceSchemeName))
		}
		if findModelMappingScheme(target.ModelMappingSchemes, targetSchemeName) >= 0 {
			return fmt.Errorf("模型映射方案名称重复：%s", targetSchemeName)
		}

		sourceScheme := source.ModelMappingSchemes[sourceIndex]
		target.ModelMappingSchemes = append(target.ModelMappingSchemes, domain.ModelMappingScheme{
			Name:                   targetSchemeName,
			Mapping:                cloneStringMap(sourceScheme.Mapping),
			CopiedFromProviderID:   source.ID,
			CopiedFromProviderName: source.Name,
			CopiedFromSchemeName:   sourceScheme.Name,
		})
		return nil
	})
}

func (s *Service) DeleteModelMappingScheme(
	ctx context.Context,
	platform string,
	providerID kernel.ProviderID,
	name string,
) (domain.RouteProfile, error) {
	return s.mutateModelMapping(ctx, platform, providerID, func(provider *domain.Provider) error {
		index := findModelMappingScheme(provider.ModelMappingSchemes, name)
		if index < 0 {
			return fmt.Errorf("模型映射方案不存在：%s", name)
		}
		if strings.EqualFold(provider.ActiveModelMappingScheme, provider.ModelMappingSchemes[index].Name) {
			return fmt.Errorf("启用中的模型映射方案不能删除，请先切换或停用")
		}
		provider.ModelMappingSchemes = append(
			provider.ModelMappingSchemes[:index],
			provider.ModelMappingSchemes[index+1:]...,
		)
		return nil
	})
}

// SetActiveModelMappingScheme activates one scheme; an empty name disables
// mapping while preserving every saved scheme.
func (s *Service) SetActiveModelMappingScheme(
	ctx context.Context,
	platform string,
	providerID kernel.ProviderID,
	name string,
) (domain.RouteProfile, error) {
	return s.mutateModelMapping(ctx, platform, providerID, func(provider *domain.Provider) error {
		name = strings.TrimSpace(name)
		if name == "" {
			provider.ActiveModelMappingScheme = ""
			return nil
		}
		index := findModelMappingScheme(provider.ModelMappingSchemes, name)
		if index < 0 {
			return fmt.Errorf("模型映射方案不存在：%s", name)
		}
		provider.ActiveModelMappingScheme = provider.ModelMappingSchemes[index].Name
		return nil
	})
}

func (s *Service) mutateModelMapping(
	ctx context.Context,
	platform string,
	providerID kernel.ProviderID,
	mutate func(*domain.Provider) error,
) (domain.RouteProfile, error) {
	return s.mutateModelMappingProfile(ctx, platform, func(profile *domain.RouteProfile) error {
		provider := profile.FindProviderByID(providerID)
		if provider == nil {
			return fmt.Errorf("provider %s not found", providerID)
		}
		return mutate(provider)
	})
}

func (s *Service) mutateModelMappingProfile(
	ctx context.Context,
	platform string,
	mutate func(*domain.RouteProfile) error,
) (domain.RouteProfile, error) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()

	parsed, err := kernel.ParsePlatform(platform)
	if err != nil {
		return domain.RouteProfile{}, err
	}
	profile, err := s.getProfile(ctx, parsed)
	if err != nil {
		return domain.RouteProfile{}, err
	}
	if err := mutate(&profile); err != nil {
		return domain.RouteProfile{}, err
	}
	return s.saveProfileLocked(ctx, profile, true)
}

// assignProviderIDs 为新建供应商（标识为空）分配标识，并拒绝当前配置里不存在的
// 非空标识：标识只能由后端产生，界面既不能自造，也不能把已删除的供应商复活。
func assignProviderIDs(profile *domain.RouteProfile, current domain.RouteProfile) error {
	for idx := range profile.Providers {
		provider := &profile.Providers[idx]
		if provider.ID.IsZero() {
			provider.ID = kernel.NewProviderID()
			continue
		}
		if current.FindProviderByID(provider.ID) == nil {
			return fmt.Errorf("供应商 %s 不存在或已被删除，请刷新后重试", provider.Name)
		}
	}
	return nil
}

func findModelMappingScheme(schemes []domain.ModelMappingScheme, name string) int {
	name = strings.TrimSpace(name)
	for idx, scheme := range schemes {
		if strings.EqualFold(scheme.Name, name) {
			return idx
		}
	}
	return -1
}

func (s *Service) ReplaceProfile(ctx context.Context, profile domain.RouteProfile) (domain.RouteProfile, error) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	return s.saveProfileLocked(ctx, profile, false)
}

// saveProfileLocked 要求调用方持有 writeMu。
func (s *Service) saveProfileLocked(ctx context.Context, profile domain.RouteProfile, enforceStableNames bool) (domain.RouteProfile, error) {
	profile = profile.Normalize()
	if _, err := kernel.ParsePlatform(profile.Platform.String()); err != nil {
		return domain.RouteProfile{}, err
	}
	current, err := s.getProfile(ctx, profile.Platform)
	if err != nil {
		return domain.RouteProfile{}, err
	}
	if err := assignProviderIDs(&profile, current); err != nil {
		return domain.RouteProfile{}, err
	}
	if err := profile.Validate(); err != nil {
		return domain.RouteProfile{}, err
	}
	if enforceStableNames {
		originalNames := make(map[kernel.ProviderID]string, len(current.Providers))
		for _, provider := range current.Providers {
			originalNames[provider.ID] = provider.Name
		}
		for _, provider := range profile.Providers {
			if oldName, ok := originalNames[provider.ID]; ok && oldName != provider.Name {
				return domain.RouteProfile{}, fmt.Errorf("provider id %s 的 name 不可修改", provider.ID)
			}
		}
	}
	saved, err := s.repo.SaveProfile(ctx, profile)
	if err != nil {
		return domain.RouteProfile{}, err
	}
	s.storeProfileCache(saved)
	s.notifyProvidersRetired(current, saved)
	return saved, nil
}

func (s *Service) GetAppPreferences(ctx context.Context) (domain.AppPreferences, error) {
	return s.repo.GetAppPreferences(ctx)
}

func (s *Service) SaveAppPreferences(ctx context.Context, preferences domain.AppPreferences) (domain.AppPreferences, error) {
	saved, err := s.repo.SaveAppPreferences(ctx, preferences)
	if err != nil {
		return domain.AppPreferences{}, err
	}
	s.notifyProxyConfig(saved)
	return saved, nil
}

// ReplaceAll 原子替换应用偏好与全部平台 profile（云端快照恢复入口）：
// 全部校验通过后单事务落库，避免恢复到一半失败留下混合状态；
// 成功后刷新缓存并推送代理配置到 relay。
//
// 快照里的标识原样采用（它们本就由某台设备的后端生成），但必须非空且跨平台唯一。
func (s *Service) ReplaceAll(ctx context.Context, preferences domain.AppPreferences, profiles ...domain.RouteProfile) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()

	normalized := make([]domain.RouteProfile, 0, len(profiles))
	previous := make([]domain.RouteProfile, 0, len(profiles))
	owners := make(map[kernel.ProviderID]kernel.Platform)
	for _, profile := range profiles {
		next := profile.Normalize()
		if err := next.Validate(); err != nil {
			return err
		}
		for _, provider := range next.Providers {
			if owner, dup := owners[provider.ID]; dup {
				return fmt.Errorf("供应商标识 %s 同时出现在 %s 与 %s 平台", provider.ID, owner, next.Platform)
			}
			owners[provider.ID] = next.Platform
		}
		current, err := s.getProfile(ctx, next.Platform)
		if err != nil {
			return err
		}
		previous = append(previous, current)
		normalized = append(normalized, next)
	}
	if err := s.repo.ReplaceAll(ctx, preferences, normalized); err != nil {
		return err
	}
	for _, profile := range normalized {
		s.storeProfileCache(profile)
	}
	for idx, profile := range normalized {
		s.notifyProvidersRetired(previous[idx], profile)
	}
	s.notifyProxyConfig(preferences)
	return nil
}

// RegisterProxyConfigSink 由组合根在装配期调用（relay server 构造依赖本
// Service，无法在构造函数里互相注入）。
func (s *Service) RegisterProxyConfigSink(sink ProxyConfigSink) {
	s.proxySinkMu.Lock()
	s.proxySink = sink
	s.proxySinkMu.Unlock()
}

// RegisterProviderLifecycleSink 由组合根在装配期调用。
func (s *Service) RegisterProviderLifecycleSink(sink ProviderLifecycleSink) {
	s.lifecycleSinkMu.Lock()
	s.lifecycleSink = sink
	s.lifecycleSinkMu.Unlock()
}

// notifyProvidersRetired 在新配置已落库、缓存已刷新之后调用：此时新请求已解析
// 不到这些供应商，再解除绑定就不会被并发请求重新绑回去。
func (s *Service) notifyProvidersRetired(before, after domain.RouteProfile) {
	retired := retiredProviderIDs(before, after)
	if len(retired) == 0 {
		return
	}
	s.lifecycleSinkMu.RLock()
	sink := s.lifecycleSink
	s.lifecycleSinkMu.RUnlock()
	if sink != nil {
		sink.ProvidersRetired(after.Platform, retired)
	}
}

// retiredProviderIDs 返回本次写入后退出路由的供应商：被删除的，以及本次被归档的。
// 改名、改配置不算退役：会话绑定只认标识，改名后继续路由到同一个供应商。
func retiredProviderIDs(before, after domain.RouteProfile) []kernel.ProviderID {
	var retired []kernel.ProviderID
	for _, previous := range before.Providers {
		next := after.FindProviderByID(previous.ID)
		if next == nil || (next.Archived && !previous.Archived) {
			retired = append(retired, previous.ID)
		}
	}
	return retired
}

func (s *Service) notifyProxyConfig(preferences domain.AppPreferences) {
	s.proxySinkMu.RLock()
	sink := s.proxySink
	s.proxySinkMu.RUnlock()
	if sink != nil {
		sink.SetProxyConfig(preferences.ProxyEnabled, preferences.ProxyURL)
	}
}

func (s *Service) getProfile(ctx context.Context, platform kernel.Platform) (domain.RouteProfile, error) {
	if cached, ok := s.loadProfileCache(platform); ok {
		return cached, nil
	}
	profile, err := s.repo.GetProfile(ctx, platform)
	if err != nil {
		return domain.RouteProfile{}, err
	}
	s.storeProfileCache(profile)
	return cloneRouteProfile(profile), nil
}

func (s *Service) loadProfileCache(platform kernel.Platform) (domain.RouteProfile, bool) {
	s.profileCacheMu.RLock()
	defer s.profileCacheMu.RUnlock()

	profile, ok := s.profileCache[platform]
	if !ok {
		return domain.RouteProfile{}, false
	}
	return cloneRouteProfile(profile), true
}

func (s *Service) storeProfileCache(profile domain.RouteProfile) {
	s.profileCacheMu.Lock()
	defer s.profileCacheMu.Unlock()
	s.profileCache[profile.Platform] = cloneRouteProfile(profile.Normalize())
}

func cloneRouteProfile(profile domain.RouteProfile) domain.RouteProfile {
	cloned := domain.RouteProfile{
		Platform:  profile.Platform,
		Providers: make([]domain.Provider, 0, len(profile.Providers)),
	}
	if profile.DefaultProviderID != nil {
		value := *profile.DefaultProviderID
		cloned.DefaultProviderID = &value
	}
	for _, provider := range profile.Providers {
		next := provider
		if provider.ArchivedAt != nil {
			archivedAt := *provider.ArchivedAt
			next.ArchivedAt = &archivedAt
		}
		next.SupportedModels = cloneBoolMap(provider.SupportedModels)
		next.APIKeys = cloneProviderAPIKeys(provider.APIKeys)
		next.ModelMapping = cloneStringMap(provider.ModelMapping)
		next.ModelMappingSchemes = cloneModelMappingSchemes(provider.ModelMappingSchemes)
		next.RequestBodyReplacements = cloneRequestBodyReplacements(provider.RequestBodyReplacements)
		cloned.Providers = append(cloned.Providers, next)
	}
	return cloned
}

func cloneBoolMap(input map[string]bool) map[string]bool {
	if input == nil {
		return map[string]bool{}
	}
	cloned := make(map[string]bool, len(input))
	for key, value := range input {
		cloned[key] = value
	}
	return cloned
}

func cloneStringMap(input map[string]string) map[string]string {
	if input == nil {
		return map[string]string{}
	}
	cloned := make(map[string]string, len(input))
	for key, value := range input {
		cloned[key] = value
	}
	return cloned
}

func cloneProviderAPIKeys(input []domain.ProviderAPIKey) []domain.ProviderAPIKey {
	if input == nil {
		return nil
	}
	cloned := make([]domain.ProviderAPIKey, len(input))
	copy(cloned, input)
	return cloned
}

func cloneModelMappingSchemes(input []domain.ModelMappingScheme) []domain.ModelMappingScheme {
	if input == nil {
		return nil
	}
	cloned := make([]domain.ModelMappingScheme, 0, len(input))
	for _, scheme := range input {
		scheme.Mapping = cloneStringMap(scheme.Mapping)
		cloned = append(cloned, scheme)
	}
	return cloned
}

func cloneRequestBodyReplacements(input []domain.RequestBodyReplacement) []domain.RequestBodyReplacement {
	if input == nil {
		return []domain.RequestBodyReplacement{}
	}
	return append([]domain.RequestBodyReplacement(nil), input...)
}
