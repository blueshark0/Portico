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

// registerToolsLocked 把上游工具注册进单例 server 与注册表。调用方必须持有 a.mu。
// 冲突处理：同一上游内消毒后重名 → 跳过；跨上游公共名冲突（注册表已被别的
// serverID 占用）→ 跳过并 log，先注册者保留——避免后者静默替换前者 handler、
// 以及任一上游被禁用时误删共享公共名对应的工具。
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

// newToolInfo 生成工具的 UI 快照；schema 以发布到下游的消毒结果为准。
// schema 序列化失败时降级为空串而不是让整个注册失败。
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

// onUpstreamToolsChanged 上游发出 notifications/tools/list_changed 时触发
// 该上游的工具重拉与注册表刷新（不断开连接）。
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
		return // 期间已重连/禁用/删除/关闭，旧会话的刷新结果作废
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

// detachLocked 摘除上游全部工具并异步关闭会话，但保留记录；
// 同时递增代际使进行中的连接结果作废。调用方必须持有 a.mu，
// 并在本批摘除结束后调用 flushCatalogLocked。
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
			_ = session.Close() // stdio：SDK 已实现 stdin 关闭→5s→SIGTERM→SIGKILL
		}()
	}
}

// teardownLocked 摘除连接并删除记录。调用方必须持有 a.mu。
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

		// Arguments 为 json.RawMessage，赋给 any 后按原始字节转发，不做二次编解码
		res, err := session.CallTool(callCtx, &mcp.CallToolParams{
			Name:      ref.upstreamName,
			Arguments: req.Params.Arguments,
		})
		if err != nil {
			// 我方上下文结束（调用方取消或本工具超时）不代表上游故障：
			// 误拆共享会话会中断该上游上并发的无关调用并重启 stdio 进程。
			// 只有非上下文类错误才按传输故障判离线重连；工具级错误
			// （res.IsError）原样透传不判离线。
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

// flushCatalogLocked 在一批摘除结束后重建一次目录；没有工具被摘除时不做任何事。
func (a *Aggregator) flushCatalogLocked() {
	if a.catalogDirty {
		a.updateCatalogLocked()
	}
}

// updateCatalogLocked 只在注册表变化时排序和比较。ToolInfo 的字段都是值类型，
// 调用方拿到浅拷贝也不会影响内部状态。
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

// sanitizeInputSchema 防御 AddTool 的 panic 约定：InputSchema 必须为 type=object
// 的 JSON Schema。上游 schema 合法时以 json.RawMessage 原样透传保真，
// 否则降级为宽松 object schema 并记录日志。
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
