package application

import (
	"net/http"
	"strconv"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"portico/internal/mcpgateway/domain"
)

// 插件使用负数 ID，与原 SQLite 自增 ID 和独立连接的工具目录隔离。
// 同一资源的多个客户端共享上游连接，每个客户端有独立可撤销的随机绑定。
type boundServer struct {
	config  domain.McpServer
	server  *mcp.Server
	handler http.Handler
}

func (a *Aggregator) Bind(entries map[string]domain.McpServer) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closed {
		return
	}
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
func registryKey(id int64, name string) string {
	if id < 0 {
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
