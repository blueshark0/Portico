package application

import (
	"context"
	"fmt"
	"maps"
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
	// ReplaceAll 必须在同一事务中保存偏好和传入的各平台配置。
	ReplaceAll(ctx context.Context, preferences domain.AppPreferences, profiles []domain.RouteProfile) error
}

// ProxyConfigSink 让中继在偏好保存后立即更新代理。界面保存和快照恢复都由应用层通知。
type ProxyConfigSink interface {
	SetProxyConfig(enabled bool, url string)
}

// 删除或归档供应商后，应用层须等事务提交再通知会话服务解绑。快照恢复也遵守此规则。
type ProviderLifecycleSink interface {
	ProvidersRetired(platform kernel.Platform, ids []kernel.ProviderID)
}

type Service struct {
	repo Repository

	profileCacheMu sync.RWMutex
	profileCache   map[kernel.Platform]domain.RouteProfile

	// 所有路由配置写入共用这把锁，确保供应商标识的分配、校验和退役判断基于同一版配置。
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
	return s.saveProfileLocked(ctx, profile)
}

// SaveModelMappingScheme 仅在显式启用时切换方案。编辑当前方案会同步更新兼容字段。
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
			// 只有跨供应商复制时，后端才会从当前配置填入可信来源。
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

// CopyModelMappingScheme 在同一平台内跨供应商复制方案，读写期间持有路由配置写锁。
// 副本默认停用，只复制映射规则并记录来源，不带来源供应商的模型白名单或凭证。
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
			Mapping:                cloneModelMap(sourceScheme.Mapping),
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

// SetActiveModelMappingScheme 收到空名称时停用映射，保留已保存的方案。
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
	return s.saveProfileLocked(ctx, profile)
}

// 新标识只能由后端分配，防止界面伪造标识或用过期配置恢复已删除的供应商。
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

// saveProfileLocked 要求调用方持有 writeMu。供应商改名不影响按标识关联的会话和历史用量。
func (s *Service) saveProfileLocked(ctx context.Context, profile domain.RouteProfile) (domain.RouteProfile, error) {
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
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	saved, err := s.repo.SaveAppPreferences(ctx, preferences)
	if err != nil {
		return domain.AppPreferences{}, err
	}
	s.notifyProxyConfig(saved)
	return saved, nil
}

// ReplaceAll 在同一事务中恢复偏好和快照中的平台配置，提交后再刷新缓存并发送通知。
// 快照沿用原设备分配的供应商标识，要求非空且跨平台唯一。
func (s *Service) ReplaceAll(ctx context.Context, preferences domain.AppPreferences, profiles ...domain.RouteProfile) error {
	return s.ReplaceAllUsing(ctx, preferences, profiles, s.repo.ReplaceAll)
}

func (s *Service) ReplaceAllUsing(ctx context.Context, preferences domain.AppPreferences, profiles []domain.RouteProfile, write func(context.Context, domain.AppPreferences, []domain.RouteProfile) error) error {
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
	if err := write(ctx, preferences, normalized); err != nil {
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

// 中继依赖路由服务，构造完成后才能注册代理配置通知。
func (s *Service) RegisterProxyConfigSink(sink ProxyConfigSink) {
	s.proxySinkMu.Lock()
	s.proxySink = sink
	s.proxySinkMu.Unlock()
}

func (s *Service) RegisterProviderLifecycleSink(sink ProviderLifecycleSink) {
	s.lifecycleSinkMu.Lock()
	s.lifecycleSink = sink
	s.lifecycleSinkMu.Unlock()
}

// 必须先保存配置并刷新缓存，再通知会话服务。若在途请求晚于通知写入绑定，
// 中继会在写入后重读配置，发现供应商已退役就解绑。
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
		next.SupportedModels = cloneModelMap(provider.SupportedModels)
		next.APIKeys = cloneProviderAPIKeys(provider.APIKeys)
		next.ModelMapping = cloneModelMap(provider.ModelMapping)
		next.ModelMappingSchemes = cloneModelMappingSchemes(provider.ModelMappingSchemes)
		next.RequestBodyReplacements = cloneRequestBodyReplacements(provider.RequestBodyReplacements)
		cloned.Providers = append(cloned.Providers, next)
	}
	return cloned
}

func cloneModelMap[V any](input map[string]V) map[string]V {
	cloned := make(map[string]V, len(input))
	maps.Copy(cloned, input)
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
		scheme.Mapping = cloneModelMap(scheme.Mapping)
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
