package application

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"slices"
	"sort"
	"time"

	"portico/internal/mcpgateway/domain"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// 持锁将工具注册到对应的共享或独立服务。目录内重名时保留先注册者，
// 避免覆盖已有处理器或在禁用另一上游时误删工具。
func (a *Aggregator) registerToolsLocked(up *upstream, tools []*mcp.Tool) {
	seen := make(map[string]bool, len(tools))
	for _, tool := range tools {
		public := domain.PublicToolName(up.cfg.Name, tool.Name)
		if seen[public] {
			log.Printf("mcpgateway: 上游 %q 工具 %q 消毒后与既有工具重名，跳过", up.cfg.Name, tool.Name)
			continue
		}
		seen[public] = true
		if ref, taken := a.tools[a.registryKey(up.cfg.ID, public)]; taken && ref.serverID != up.cfg.ID {
			log.Printf("mcpgateway: 公共工具名 %q 已被上游 #%d 占用，跳过上游 %q 的工具 %q",
				public, ref.serverID, up.cfg.Name, tool.Name)
			continue
		}
		schema := sanitizeInputSchema(up.cfg.Name, tool)
		published := &mcp.Tool{
			Name:        public,
			Description: tool.Description,
			InputSchema: schema,
			Annotations: tool.Annotations,
		}
		ref := toolRef{serverID: up.cfg.ID, upstreamName: tool.Name, published: published}
		a.serverLocked(up.cfg.ID).AddTool(published, a.makeCallHandler(ref))
		up.toolNames = append(up.toolNames, public)
		up.toolDetails = append(up.toolDetails, newToolInfo(up, tool, public, schema))
		a.tools[a.registryKey(up.cfg.ID, public)] = ref
	}
}

// UI 快照复用发布时的 schema，序列化失败仅留空该字段。
func newToolInfo(up *upstream, tool *mcp.Tool, public string, schema any) ToolInfo {
	info := ToolInfo{
		ServerID:     up.cfg.ID,
		ServerName:   up.cfg.Name,
		PublicName:   public,
		UpstreamName: tool.Name,
		Description:  tool.Description,
	}
	if ann := tool.Annotations; ann != nil {
		info.ReadOnly = ann.ReadOnlyHint
		if ann.DestructiveHint != nil {
			info.Destructive = *ann.DestructiveHint
		}
	}
	if data, err := json.Marshal(schema); err == nil {
		info.InputSchema = string(data)
	}
	return info
}

// 收到工具变更通知后沿用现有会话刷新目录。
func (a *Aggregator) onUpstreamToolsChanged(id int64) {
	a.mu.Lock()
	if a.closed {
		a.mu.Unlock()
		return
	}
	up := a.ups[id]
	if up == nil || up.state != StateConnected || up.session == nil {
		a.mu.Unlock()
		return
	}
	session := up.session
	gen := up.generation
	a.wg.Add(1)
	a.mu.Unlock()
	go func() {
		defer a.wg.Done()
		a.refreshTools(id, session, gen)
	}()
}

func (a *Aggregator) refreshTools(id int64, session UpstreamSession, gen int64) {
	ctx, cancel := context.WithTimeout(context.Background(), connectTimeout)
	defer cancel()
	var tools []*mcp.Tool
	for tool, err := range session.Tools(ctx, nil) {
		if err != nil {
			log.Printf("mcpgateway: 上游 #%d 工具列表刷新失败: %v", id, diagnosticError(id, err))
			return
		}
		tools = append(tools, tool)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	up := a.ups[id]
	if up == nil || up.session != session || up.generation != gen || a.closed {
		return
	}
	a.removeToolsLocked(up)
	a.registerToolsLocked(up, tools)
	a.updateCatalogLocked()
	log.Printf("mcpgateway: 上游 %q 工具列表已刷新，当前 %d 个工具", up.cfg.Name, len(up.toolNames))
}

// 发现和调用证据只属于当前发布的工具，不能沿用到刷新后的目录或新连接。
func (a *Aggregator) removeToolsLocked(up *upstream) {
	up.discovered = nil
	up.invoked = nil
	if a.bound[up.cfg.ID] != nil {
		for token, id := range a.bindings {
			if id == up.cfg.ID {
				delete(a.seen, token)
				delete(a.called, token)
			}
		}
	}
	if len(up.toolNames) > 0 {
		a.serverLocked(up.cfg.ID).RemoveTools(up.toolNames...)
		for _, name := range up.toolNames {
			delete(a.tools, a.registryKey(up.cfg.ID, name))
		}
		up.toolNames = nil
		up.toolDetails = nil
		a.catalogDirty = true
	}
}

// detachLocked 保留上游记录并递增代际，使在途连接失效。
// 调用方须持锁，批量摘除后统一调用 flushCatalogLocked。
func (a *Aggregator) detachLocked(up *upstream) {
	a.genSeq++
	up.generation = a.genSeq
	a.removeToolsLocked(up)
	session := up.session
	up.session = nil
	if session != nil {
		a.wg.Add(1)
		go func() {
			defer a.wg.Done()
			_ = session.Close() // stdio 关闭会等待子进程退出，不能占用聚合器的锁
		}()
	}
}

func (a *Aggregator) teardownLocked(id int64) {
	up, ok := a.ups[id]
	if !ok {
		return
	}
	a.detachLocked(up)
	delete(a.ups, id)
}

// SDK 取到 handler 后，工具可能被撤销、同名重建或移入统一入口。
func (a *Aggregator) activeToolLocked(ref toolRef, token string) bool {
	if a.bound[ref.serverID] != nil {
		if token == "" || a.bindings[token] != ref.serverID {
			return false
		}
	} else if token != "" {
		return false
	}
	return a.tools[a.registryKey(ref.serverID, ref.published.Name)] == ref
}

func (a *Aggregator) makeCallHandler(ref toolRef) mcp.ToolHandler {
	serverID := ref.serverID
	return func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		var token string
		if req.Extra != nil {
			token = req.Extra.Header.Get("X-Portico-Binding")
		}
		a.mu.Lock()
		up := a.ups[serverID]
		var session UpstreamSession
		var timeoutSec int
		if up != nil && a.activeToolLocked(ref, token) {
			session = up.session
			timeoutSec = up.cfg.TimeoutSec
		}
		a.mu.Unlock()

		if session == nil {
			return toolErrorResult("上游 MCP 服务当前不可用（未连接）"), nil
		}
		if timeoutSec <= 0 {
			timeoutSec = domain.DefaultTimeoutSec
		}
		callCtx, cancel := context.WithTimeout(ctx, time.Duration(timeoutSec)*time.Second)
		defer cancel()

		// 保留 json.RawMessage，避免把参数解码为通用对象后丢失数字精度。
		res, err := session.CallTool(callCtx, &mcp.CallToolParams{
			Name:      ref.upstreamName,
			Arguments: req.Params.Arguments,
		})
		if err != nil {
			// 调用方取消或超时无需拆除共享会话，否则会中断并发调用。
			// 工具级错误随结果透传，只有调用本身失败才检查上游状态。
			if callCtx.Err() != nil {
				return toolErrorResult(fmt.Sprintf("调用已取消或超时: %v", err)), nil
			}
			a.markFailed(serverID, session, err)
			return toolErrorResult(fmt.Sprintf("调用上游 MCP 服务失败: %v", diagnosticError(serverID, err))), nil
		}
		if res != nil && !res.IsError && req.Session != nil {
			c := reportedClient(req.Session)
			a.mu.Lock()
			if a.activeToolLocked(ref, token) {
				if token != "" {
					a.called[token] = true
				} else if c != "" && up.discovered[c] {
					if up.invoked == nil {
						up.invoked = map[string]bool{}
					}
					up.invoked[c] = true
				}
			}
			a.mu.Unlock()
		}
		return res, nil
	}
}

// 批量摘除工具后只重建一次目录。
func (a *Aggregator) flushCatalogLocked() {
	if a.catalogDirty {
		a.updateCatalogLocked()
	}
}

// 目录按内容比较，重复通知不应推进版本。ToolInfo 只含值字段，浅拷贝即可隔离调用方。
func (a *Aggregator) updateCatalogLocked() {
	a.catalogDirty = false
	out := make([]ToolInfo, 0, len(a.tools))
	for _, up := range a.ups {
		out = append(out, up.toolDetails...)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].ServerID != out[j].ServerID {
			return out[i].ServerID < out[j].ServerID
		}
		return out[i].PublicName < out[j].PublicName
	})
	if !slices.Equal(out, a.catalog) {
		a.catalog = out
		a.catalogRevision++
	}
}

func toolErrorResult(msg string) *mcp.CallToolResult {
	return &mcp.CallToolResult{
		IsError: true,
		Content: []mcp.Content{&mcp.TextContent{Text: msg}},
	}
}

// SDK 注册工具时要求输入 schema 为 object，否则会 panic。
// 缺失、无法序列化或类型不符时用宽松的 object schema。
func sanitizeInputSchema(serverName string, tool *mcp.Tool) any {
	permissive := map[string]any{"type": "object"}
	if tool.InputSchema == nil {
		return permissive
	}
	data, err := json.Marshal(tool.InputSchema)
	if err != nil {
		log.Printf("mcpgateway: 上游 %q 工具 %q 的 inputSchema 无法序列化，降级为宽松 schema: %v", serverName, tool.Name, err)
		return permissive
	}
	var probe struct {
		Type string `json:"type"`
	}
	if err := json.Unmarshal(data, &probe); err != nil || probe.Type != "object" {
		log.Printf("mcpgateway: 上游 %q 工具 %q 的 inputSchema 缺少 type=object，降级为宽松 schema", serverName, tool.Name)
		return permissive
	}
	return json.RawMessage(data)
}
