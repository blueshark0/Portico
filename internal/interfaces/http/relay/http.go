package relay

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	observabilitydomain "portico/internal/observability/domain"
	routingdomain "portico/internal/routing/domain"
	"portico/internal/shared/kernel"
)

func (s *Server) readRequestBody(c *gin.Context) ([]byte, error) {
	if c.Request.Body == nil {
		return nil, nil
	}
	data, err := io.ReadAll(c.Request.Body)
	if err != nil {
		return nil, err
	}
	c.Request.Body = io.NopCloser(bytes.NewReader(data))
	return data, nil
}

// MCPOAuthCallbackPath 必须与注册给授权服务器的回调路径一致。
const MCPOAuthCallbackPath = "/mcp/oauth/callback"

func (s *Server) registerRoutes(router gin.IRouter) {
	if s.mcpOAuthCallback != nil {
		// 浏览器重定向不带 CLI 占位 token，回调须在入站鉴权前注册，单独校验一次性 state。
		router.GET(MCPOAuthCallbackPath, gin.WrapH(s.mcpOAuthCallback))
	}
	router.Use(s.inboundAuthMiddleware())
	router.POST("/v1/messages", s.proxyHandler(kernel.PlatformClaude, "/v1/messages"))
	router.POST("/responses", s.proxyHandler(kernel.PlatformCodex, "/responses"))
	router.POST("/responses/compact", s.proxyHandler(kernel.PlatformCodex, "/responses/compact"))
	router.POST("/gemini/v1beta/*proxyPath", s.proxyHandler(kernel.PlatformGemini, ""))
	router.POST("/gemini/v1/*proxyPath", s.proxyHandler(kernel.PlatformGemini, ""))
	if s.mcpGateway != nil {
		// MCP SDK 自行处理消息、SSE 和会话终止，代理不能提前读取请求体。
		router.Any("/mcp", gin.WrapH(s.mcpGateway.Handler()))
	}
}

func (s *Server) proxyHandler(platform kernel.Platform, defaultEndpoint string) gin.HandlerFunc {
	handler := GetPlatformHandler(platform, defaultEndpoint)
	return func(c *gin.Context) {
		bodyBytes, err := s.readRequestBody(c)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request body"})
			return
		}
		query := flattenQuery(c.Request.URL.Query())
		headers := cloneHeaders(c.Request.Header)
		requestMeta := handler.ExtractRequestMeta(c.Request.URL.Path, bodyBytes, query, headers)
		if requestMeta.RequestedModel == "" {
			relayDebugf("request missing model: platform=%s path=%s", platform, c.Request.URL.Path)
		}
		profile, err := s.loadProfile(platform.String())
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		ctx := &RelayContext{
			GinCtx:      c,
			Platform:    platform,
			BodyBytes:   bodyBytes,
			Query:       query,
			Headers:     headers,
			Profile:     profile,
			RequestMeta: requestMeta,
		}
		if ok, err := s.routeToManualProvider(ctx); !ok {
			// 追加 JSON 会破坏已写出的 SSE 流或上游错误响应。
			if c.Writer.Written() {
				c.Abort()
				return
			}
			errorMsg := "路由失败"
			if err != nil {
				errorMsg = err.Error()
			}
			c.JSON(http.StatusBadGateway, gin.H{"error": errorMsg})
		}
	}
}

var inboundCredentialHeaderNames = []string{"Authorization", "X-Api-Key", "X-Goog-Api-Key", "Cookie"}

func stripInboundCredentialHeaders(headers map[string]string) {
	for key := range headers {
		for _, name := range inboundCredentialHeaderNames {
			if strings.EqualFold(key, name) {
				delete(headers, key)
				break
			}
		}
	}
}

// 即使供应商没有可用密钥，也要先剥离客户端的占位 token 和真实凭证。
func applyProviderCredentials(headers map[string]string, platform kernel.Platform, provider *routingdomain.Provider) {
	stripInboundCredentialHeaders(headers)
	apiKey := provider.EffectiveAPIKey()
	if apiKey == "" {
		return
	}
	switch platform {
	case kernel.PlatformGemini:
		headers["X-Goog-Api-Key"] = apiKey
	case kernel.PlatformClaude:
		// 同时兼容 Anthropic 官方 API 和使用 Bearer 认证的中转商。
		headers["Authorization"] = "Bearer " + apiKey
		headers["X-Api-Key"] = apiKey
	default:
		headers["Authorization"] = "Bearer " + apiKey
	}
}

func (s *Server) forwardRequest(fwdCtx *ForwardContext) (bool, error) {
	c := fwdCtx.GinCtx
	provider := fwdCtx.Provider
	targetURL := joinURL(provider.APIURL, fwdCtx.Endpoint)
	headers := upstreamRequestHeaders(fwdCtx)
	requestLog := &observabilitydomain.RequestLog{
		Platform:   fwdCtx.Platform.String(),
		Provider:   provider.Name,
		ProviderID: provider.ID,
		Model:      fwdCtx.Model,
		SessionID:  fwdCtx.SessionID,
		IsStream:   fwdCtx.IsStream,
		IsFast:     fwdCtx.IsFast,
	}
	start := time.Now()
	// 代理配置错误或建连失败的请求也要记入日志。
	defer func() {
		requestLog.DurationSec = time.Since(start).Seconds()
		s.enqueueRequestLog(requestLog)
	}()
	client, err := s.upstreamClientFor(upstreamClientOptions{
		proxyURL:           s.getProxyURLForProvider(provider),
		insecureSkipVerify: provider.InsecureSkipVerify,
	})
	if err != nil {
		return false, fmt.Errorf("invalid proxy URL: %w", err)
	}
	// 上游请求随客户端断开而取消。调试时不要把请求体和凭证拼进命令。
	req, err := newUpstreamRequest(c.Request.Context(), targetURL, fwdCtx, headers)
	if err != nil {
		return false, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return false, fmt.Errorf("请求上游失败: %w", err)
	}
	if resp == nil {
		return false, fmt.Errorf("empty response")
	}
	if resp.Body != nil {
		defer resp.Body.Close()
	}
	requestLog.HttpCode = resp.StatusCode
	if resp.StatusCode >= http.StatusOK && resp.StatusCode < http.StatusMultipleChoices {
		return s.relaySuccessResponse(fwdCtx, resp, start, requestLog)
	}
	return s.relayErrorResponse(fwdCtx, resp)
}

func upstreamRequestHeaders(fwdCtx *ForwardContext) map[string]string {
	headers := cloneMap(fwdCtx.Headers)
	applyProviderCredentials(headers, fwdCtx.Platform, fwdCtx.Provider)
	if _, ok := headers["Accept"]; !ok {
		headers["Accept"] = "application/json"
	}
	if _, ok := headers["Content-Type"]; !ok {
		// 沿用旧请求库为 JSON 请求补全类型的行为。
		headers["Content-Type"] = "application/json"
	}
	return headers
}

func newUpstreamRequest(ctx context.Context, targetURL string, fwdCtx *ForwardContext, headers map[string]string) (*http.Request, error) {
	req, err := http.NewRequestWithContext(
		ctx,
		http.MethodPost,
		targetURL,
		bytes.NewReader(fwdCtx.BodyBytes),
	)
	if err != nil {
		return nil, fmt.Errorf("创建上游请求失败: %w", err)
	}
	if fwdCtx.Query != nil {
		query := req.URL.Query()
		for key, value := range fwdCtx.Query {
			query.Add(key, value)
		}
		req.URL.RawQuery = query.Encode()
	}
	for key, value := range headers {
		req.Header[key] = []string{value}
	}
	return req, nil
}

func (s *Server) relaySuccessResponse(
	fwdCtx *ForwardContext,
	resp *http.Response,
	start time.Time,
	requestLog *observabilitydomain.RequestLog,
) (bool, error) {
	responseHook := withFirstTokenTiming(start, requestLog, s.requestLogHook(fwdCtx.Platform, requestLog))
	var codexOutcome *codexStreamOutcome
	if fwdCtx.Platform == kernel.PlatformCodex {
		codexOutcome = &codexStreamOutcome{}
		logHook := responseHook
		responseHook = func(data []byte) (bool, []byte) {
			codexOutcome.Observe(data)
			return logHook(data)
		}
	}
	_, copyErr := writeUpstreamResponse(fwdCtx.GinCtx.Writer, resp, responseHook)
	if codexOutcome != nil {
		return codexOutcome.result(copyErr)
	}
	return copyErr == nil, copyErr
}

// 客户端需要上游的错误详情和重试提示，只有日志副本可以截断。
// 原样转发错误后仍须返回失败，以免新会话绑定到该供应商。
func (s *Server) relayErrorResponse(fwdCtx *ForwardContext, resp *http.Response) (bool, error) {
	var errBody upstreamErrorCollector
	if _, copyErr := writeUpstreamResponse(fwdCtx.GinCtx.Writer, resp, errBody.hook); copyErr != nil {
		relayWarnf("透传上游错误响应失败: %v", copyErr)
	}
	errBody.logWith(fwdCtx.Provider.Name, fwdCtx.Model, resp.StatusCode)
	return false, fmt.Errorf("upstream status %d", resp.StatusCode)
}

func joinURL(base string, endpoint string) string {
	base = strings.TrimSuffix(base, "/")
	endpoint = "/" + strings.TrimPrefix(endpoint, "/")
	return base + endpoint
}
