package application

import (
	"context"
	"net/http"
	"strconv"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"portico/internal/mcpgateway/domain"
)

// 仅待确认的旧插件绑定保留独立目录，确认后移至统一网关。
type boundServer struct {
	config  domain.McpServer
	server  *mcp.Server
	handler http.Handler
}

// Publish 在同一把锁下撤销过期工具和绑定。仅待确认的旧配置保留原来的隔离端点。
func (a *Aggregator) Publish(shared map[int64]domain.McpServer, entries map[string]domain.McpServer) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closed {
		return
	}
	for id, old := range a.shared {
		if cfg, ok := shared[id]; !ok || old.Fingerprint() != cfg.Fingerprint() {
			a.teardownLocked(id)
		}
	}
	a.shared = shared
	next := map[int64]*boundServer{}
	keys := map[string]int64{}
	for token, cfg := range entries {
		if token == "" || cfg.ID >= 0 {
			continue
		}
		keys[token] = cfg.ID
		if next[cfg.ID] != nil {
			continue
		}
		b := a.bound[cfg.ID]
		if b != nil && b.config.Fingerprint() != cfg.Fingerprint() {
			a.teardownLocked(cfg.ID)
			b = nil
		}
		if b == nil {
			server := mcp.NewServer(&mcp.Implementation{Name: "portico", Version: "1"}, &mcp.ServerOptions{HasTools: true, SupportedProtocolVersions: supportedProtocolVersions})
			b = &boundServer{config: cfg, server: server, handler: mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, &mcp.StreamableHTTPOptions{SessionTimeout: sessionTimeout})}
		}
		next[cfg.ID] = b
	}
	for id := range a.bound {
		if next[id] == nil {
			a.teardownLocked(id)
		}
	}
	for token := range a.seen {
		if keys[token] != a.bindings[token] || next[keys[token]] != a.bound[keys[token]] {
			delete(a.seen, token)
		}
	}
	for token := range a.called {
		if keys[token] != a.bindings[token] || next[keys[token]] != a.bound[keys[token]] {
			delete(a.called, token)
		}
	}
	a.bound, a.bindings = next, keys
	a.flushCatalogLocked()
	a.NotifyChanged()
}

func (a *Aggregator) BoundStatus(token string) string {
	a.mu.Lock()
	defer a.mu.Unlock()
	id, ok := a.bindings[token]
	if !ok {
		return "pending"
	}
	if up := a.ups[id]; up != nil {
		if up.state != StateConnected {
			return up.state
		}
		if a.seen[token] {
			return "connected"
		}
	}
	return "pending"
}

func (a *Aggregator) serveBound(w http.ResponseWriter, r *http.Request) {
	token := r.Header.Get("X-Portico-Binding")
	if token == "" {
		a.handler.ServeHTTP(w, r)
		return
	}
	a.mu.Lock()
	id := a.bindings[token]
	target := a.bound[id]
	a.mu.Unlock()
	if target == nil {
		http.Error(w, "inactive binding", http.StatusForbidden)
		return
	}
	// 只有在已建立的 MCP 会话成功请求后，才报告该接入端已连接。
	// SSE 首次 Write / Flush 隐式发送 200，不一定调用 WriteHeader。
	response := &boundResponse{ResponseWriter: w, ok: true}
	target.handler.ServeHTTP(response, r)
	if response.ok && r.Method == http.MethodPost && r.Header.Get("Mcp-Session-Id") != "" {
		a.mu.Lock()
		if a.bindings[token] == id && a.bound[id] == target {
			a.seen[token] = true
		}
		a.mu.Unlock()
	}
}

type boundResponse struct {
	http.ResponseWriter
	ok bool
}

func (w *boundResponse) Unwrap() http.ResponseWriter { return w.ResponseWriter }
func (w *boundResponse) Flush()                      { _ = http.NewResponseController(w.ResponseWriter).Flush() }
func (w *boundResponse) WriteHeader(code int) {
	w.ok = code == http.StatusOK
	w.ResponseWriter.WriteHeader(code)
}

func (a *Aggregator) serverLocked(id int64) *mcp.Server {
	if b := a.bound[id]; b != nil {
		return b.server
	}
	return a.mcpServer
}
func (a *Aggregator) registryKey(id int64, name string) string {
	if a.bound[id] != nil {
		return strconv.FormatInt(id, 10) + "/" + name
	}
	return name
}

func (a *Aggregator) Verified(token string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	up := a.ups[a.bindings[token]]
	return up != nil && up.state == StateConnected && a.seen[token] && a.called[token]
}

// 客户端自行报告的名称仅用于展示验证结果，不作为访问控制依据。
func reportedClient(session *mcp.ServerSession) string {
	params := session.InitializeParams()
	if params == nil || params.ClientInfo == nil {
		return ""
	}
	n := strings.ToLower(params.ClientInfo.Name)
	switch {
	case strings.Contains(n, "claude"):
		return "claude"
	case strings.Contains(n, "codex"):
		return "codex"
	}
	return ""
}

func (a *Aggregator) observeDiscovery(next mcp.MethodHandler) mcp.MethodHandler {
	return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
		result, err := next(ctx, method, req)
		list, ok := result.(*mcp.ListToolsResult)
		if !ok || err != nil || list == nil {
			return result, err
		}
		if c := reportedClient(req.(*mcp.ListToolsRequest).Session); c != "" {
			a.mu.Lock()
			for _, tool := range list.Tools {
				ref := a.tools[tool.Name]
				if up := a.ups[ref.serverID]; up != nil && ref.published == tool {
					if up.discovered == nil {
						up.discovered = map[string]bool{}
					}
					up.discovered[c] = true
				}
			}
			a.mu.Unlock()
		}
		return result, err
	}
}
func (a *Aggregator) SharedStatus(id int64, c string) string {
	a.mu.Lock()
	defer a.mu.Unlock()
	up := a.ups[id]
	if up == nil || a.bound[id] != nil || up.state == StateDisabled {
		return "pending"
	}
	if up.state != StateConnected {
		return up.state
	}
	if up.invoked[c] {
		return "effective"
	}
	if up.discovered[c] {
		return "connected"
	}
	return "reload"
}
func (a *Aggregator) ResetClient(c string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, up := range a.ups {
		delete(up.discovered, c)
		delete(up.invoked, c)
	}
}
