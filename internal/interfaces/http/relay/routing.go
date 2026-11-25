package relay

import (
	"context"
	"fmt"
	"time"

	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
	routingdomain "portico/internal/routing/domain"
	"portico/internal/shared/kernel"
)

func ReplaceModelInRequestBody(bodyBytes []byte, newModel string) ([]byte, error) {
	result := gjson.GetBytes(bodyBytes, "model")
	if !result.Exists() {
		return bodyBytes, fmt.Errorf("请求体中未找到 model 字段")
	}
	modified, err := sjson.SetBytes(bodyBytes, "model", newModel)
	if err != nil {
		return bodyBytes, fmt.Errorf("替换模型名失败: %w", err)
	}
	return modified, nil
}

// routeToManualProvider 编排一次请求的路由：会话绑定优先，其次默认供应商。
// 供应商解析与模型改写的决策本身在 routing/domain（RouteProfile.ResolveProvider
// 与 Provider.PlanModelRewrite），relay 只负责 HTTP 编排与转发。
func (s *Server) routeToManualProvider(ctx *RelayContext) (bool, error) {
	kind := ctx.Platform.String()
	sessionID := ctx.RequestMeta.SessionID
	relayDebugf("session=%s platform=%s", sessionID, kind)

	if provider, sessionAlreadyBound, sessionGeneration, ok := s.resolveBoundProvider(ctx, kind, sessionID); ok {
		s.recordSessionActivity(kind, sessionID, provider.ID, sessionGeneration)
		fwdCtx, err := s.prepareForwardContext(ctx, provider)
		if err != nil {
			return false, err
		}
		return s.executeAndHandleSession(fwdCtx, sessionID, sessionAlreadyBound, sessionGeneration)
	}

	provider, err := ctx.Profile.ResolveDefaultProvider(ctx.RequestMeta.RequestedModel)
	if err != nil {
		return false, err
	}
	relayDebugf("using default provider: %s", provider.Name)
	fwdCtx, err := s.prepareForwardContext(ctx, provider)
	if err != nil {
		return false, err
	}
	return s.executeAndHandleSession(fwdCtx, sessionID, false, s.sessionGeneration(kind, sessionID))
}

func (s *Server) resolveBoundProvider(
	ctx *RelayContext,
	kind string,
	sessionID string,
) (*routingdomain.Provider, bool, uint64, bool) {
	if sessionID == "" || s.sessionCache == nil {
		return nil, false, 0, false
	}

	boundProviderID, generation, err := s.sessionCache.GetSessionProviderSnapshot(kind, sessionID)
	if err != nil {
		relayWarnf("查询会话绑定失败: %v", err)
		return nil, false, generation, false
	}
	if boundProviderID.IsZero() {
		return nil, false, generation, false
	}

	relayDebugf("session already bound: %s", boundProviderID)
	provider, err := ctx.Profile.ResolveBoundProvider(boundProviderID, ctx.RequestMeta.RequestedModel)
	if err == nil {
		return provider, true, generation, true
	}

	// 标识永不复用：解析失败只可能是供应商已删除、已归档、配置不完整或不支持该模型，
	// 不会错配到别的上游。解除绑定后本次请求回退默认供应商。
	relayWarnf("检测到失效会话绑定，session=%s provider=%s error=%v", sessionID, boundProviderID, err)
	s.clearInvalidSessionBinding(kind, sessionID)
	return nil, false, generation, false
}

func (s *Server) sessionGeneration(kind, sessionID string) uint64 {
	if sessionID == "" || s.sessionCache == nil {
		return 0
	}
	return s.sessionCache.SessionGeneration(kind, sessionID)
}

func (s *Server) clearInvalidSessionBinding(kind, sessionID string) {
	if sessionID == "" {
		return
	}
	if s.sessionCache != nil {
		s.sessionCache.InvalidateSession(kind, sessionID)
	}
	if s.sessionService == nil {
		return
	}
	if err := s.sessionService.Unbind(kind, sessionID); err != nil {
		relayWarnf("清理失效会话绑定失败: %v", err)
	}
}

func (s *Server) prepareForwardContext(ctx *RelayContext, provider *routingdomain.Provider) (*ForwardContext, error) {
	currentBodyBytes := ctx.BodyBytes
	requestedModel := ctx.RequestMeta.RequestedModel
	bodyHasModelField := ctx.RequestMeta.BodyHasModelField
	opts := ctx.RequestMeta.RouteOptions
	if opts == nil {
		opts = &relayRouteOptions{}
	}
	if ctx.Platform == kernel.PlatformClaude && len(provider.RequestBodyReplacements) > 0 {
		modifiedBody, err := applyRequestBodyReplacements(currentBodyBytes, provider.RequestBodyReplacements)
		if err != nil {
			return nil, err
		}
		currentBodyBytes = modifiedBody
		if bodyHasModelField {
			requestedModel = gjson.GetBytes(currentBodyBytes, "model").String()
		}
	}
	rewrite := provider.PlanModelRewrite(requestedModel, bodyHasModelField, opts.forceBodyRewrite)
	if rewrite.ShouldRewriteBody {
		bodyModelValue := rewrite.EffectiveModel
		if opts.bodyModelFormatter != nil {
			bodyModelValue = opts.bodyModelFormatter(rewrite.EffectiveModel)
		}
		relayDebugf("remap model: %s -> %s", requestedModel, bodyModelValue)
		modifiedBody, err := ReplaceModelInRequestBody(currentBodyBytes, bodyModelValue)
		if err != nil {
			return nil, fmt.Errorf("替换模型名失败: %w", err)
		}
		currentBodyBytes = modifiedBody
	}
	targetEndpoint := ctx.RequestMeta.Endpoint
	if opts.endpointMutator != nil {
		newEndpoint, err := opts.endpointMutator(targetEndpoint, requestedModel, rewrite.EffectiveModel)
		if err != nil {
			return nil, err
		}
		targetEndpoint = newEndpoint
	}
	targetQuery := ctx.Query
	if opts.queryMutator != nil {
		targetQuery = opts.queryMutator(cloneMap(ctx.Query), *provider)
	}
	if targetQuery == nil {
		targetQuery = make(map[string]string)
	}
	targetHeaders := ctx.Headers
	if opts.headerMutator != nil {
		targetHeaders = opts.headerMutator(cloneMap(ctx.Headers), *provider)
	}
	if targetHeaders == nil {
		targetHeaders = make(map[string]string)
	}
	return &ForwardContext{
		GinCtx:           ctx.GinCtx,
		Platform:         ctx.Platform,
		Provider:         provider,
		Endpoint:         targetEndpoint,
		Query:            targetQuery,
		Headers:          targetHeaders,
		BodyBytes:        currentBodyBytes,
		IsStream:         ctx.RequestMeta.IsStream,
		IsFast:           ctx.RequestMeta.IsFast,
		IsBackgroundTask: ctx.RequestMeta.IsBackgroundTask,
		Model:            rewrite.EffectiveModel,
		SessionID:        ctx.RequestMeta.SessionID,
	}, nil
}

func (s *Server) executeAndHandleSession(
	fwdCtx *ForwardContext,
	sessionID string,
	sessionAlreadyBound bool,
	sessionGeneration uint64,
) (bool, error) {
	kind := fwdCtx.Platform.String()
	relayDebugf("forwarding provider=%s model=%s", fwdCtx.Provider.Name, fwdCtx.Model)
	startTime := time.Now()
	ok, err := s.forwardRequest(fwdCtx)
	duration := time.Since(startTime)
	if ok {
		if sessionAlreadyBound {
			s.recordCodexSessionVisibility(kind, sessionID, fwdCtx.IsBackgroundTask, sessionGeneration)
		} else {
			s.handleSuccessfulSession(kind, sessionID, fwdCtx.Provider.ID, sessionGeneration, fwdCtx.IsBackgroundTask)
		}
		relayDebugf("request succeeded provider=%s duration=%.2fs", fwdCtx.Provider.Name, duration.Seconds())
		return true, nil
	}
	errorMsg := "未知错误"
	if err != nil {
		errorMsg = err.Error()
	}
	relayWarnf("请求失败: provider=%s error=%s duration=%.2fs", fwdCtx.Provider.Name, errorMsg, duration.Seconds())
	return false, err
}

func (s *Server) handleSuccessfulSession(kind, sessionID string, providerID kernel.ProviderID, generation uint64, backgroundTask bool) {
	if sessionID == "" || s.sessionCache == nil {
		return
	}
	if err := s.sessionCache.BindSessionToProviderGeneration(kind, sessionID, providerID, generation); err != nil {
		relayWarnf("绑定会话失败: %v", err)
		return
	}
	// 写后校验：供应商可能在本次请求转发期间被删除或归档。退役通知只能解除通知时
	// 已经落库的绑定，所以在写入之后再读一次当前配置。routing 先刷新配置缓存再发通知，
	// 因此两者必有其一生效：通知晚于写入，就会查到这条绑定；早于写入，这里就会
	// 读到退役后的配置。
	if !s.providerStillRoutable(kind, providerID) {
		relayWarnf("供应商在请求期间已退出路由，解除刚建立的绑定，session=%s provider=%s", sessionID, providerID)
		s.clearInvalidSessionBinding(kind, sessionID)
		return
	}
	s.recordCodexSessionVisibility(kind, sessionID, backgroundTask, generation)
}

// providerStillRoutable 判断供应商当前是否仍可被会话绑定（存在且未归档）。
// 读不到配置时按可路由处理：宁可留下一条会在下次请求时被校验掉的绑定，
// 也不因读取失败误删有效绑定。
func (s *Server) providerStillRoutable(kind string, providerID kernel.ProviderID) bool {
	if s.routingService == nil {
		return true
	}
	profile, err := s.routingService.GetProfile(context.Background(), kind)
	if err != nil {
		relayWarnf("写后校验读取配置失败: %v", err)
		return true
	}
	provider := profile.FindProviderByID(providerID)
	return provider != nil && !provider.Archived
}

// recordSessionActivity 在已绑定请求转发前续期；即使上游随后失败，本次请求仍算会话活动。
func (s *Server) recordSessionActivity(kind, sessionID string, providerID kernel.ProviderID, generation uint64) {
	if sessionID == "" || s.sessionCache == nil {
		return
	}
	currentGeneration, persist := s.sessionCache.RecordSessionSuccessGeneration(kind, sessionID, providerID, generation)
	if !currentGeneration || !persist {
		return
	}
	if s.sessionUpdateWorker != nil {
		s.sessionUpdateWorker.Enqueue(sessionUpdateRequest{platform: kind, sessionID: sessionID, generation: generation})
		return
	}
	if err := s.sessionCache.UpdateSessionSuccessGeneration(kind, sessionID, generation); err != nil {
		relayWarnf("更新会话时间失败: %v", err)
	}
}

// recordCodexSessionVisibility 经由会话缓存记录可见性：同一会话可见性不变时
// 不再在请求 goroutine 里同步写 SQLite（只在首次分类或后台→主会话时写一次）。
func (s *Server) recordCodexSessionVisibility(kind, sessionID string, backgroundTask bool, generation uint64) {
	if kind != kernel.PlatformCodex.String() {
		return
	}
	var err error
	switch {
	case s.sessionCache != nil:
		err = s.sessionCache.RecordSessionBackground(kind, sessionID, backgroundTask, generation)
	case s.sessionService != nil:
		err = s.sessionService.RecordSessionBackground(kind, sessionID, backgroundTask)
	}
	if err != nil {
		relayWarnf("更新 Codex 会话可见性失败: %v", err)
	}
}
