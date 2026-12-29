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
		if ref, taken := a.tools[registryKey(up.cfg.ID, public)]; taken && ref.serverID != up.cfg.ID {
			log.Printf("mcpgateway: 公共工具名 %q 已被上游 #%d 占用，跳过上游 %q 的工具 %q",
				public, ref.serverID, up.cfg.Name, tool.Name)
			continue
		}
		schema := sanitizeInputSchema(up.cfg.Name, tool)
		a.serverLocked(up.cfg.ID).AddTool(&mcp.Tool{
			Name:        public,
			Description: tool.Description,
			InputSchema: schema,
			Annotations: tool.Annotations,
		}, a.makeCallHandler(up.cfg.ID, tool.Name))
		up.toolNames = append(up.toolNames, public)
		up.toolDetails = append(up.toolDetails, newToolInfo(up, tool, public, schema))
		a.tools[registryKey(up.cfg.ID, public)] = toolRef{serverID: up.cfg.ID, upstreamName: tool.Name}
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
	if len(up.toolNames) > 0 {
		a.serverLocked(up.cfg.ID).RemoveTools(up.toolNames...)
		for _, name := range up.toolNames {
			delete(a.tools, registryKey(up.cfg.ID, name))
		}
		up.toolNames = nil
		up.toolDetails = nil
	}
	a.registerToolsLocked(up, tools)
	a.updateCatalogLocked()
	log.Printf("mcpgateway: 上游 %q 工具列表已刷新，当前 %d 个工具", up.cfg.Name, len(up.toolNames))
}

// detachLocked 摘除上游全部工具并异步关闭会话，但保留记录；
// 同时递增代际使进行中的连接结果作废。调用方必须持有 a.mu，
// 并在本批摘除结束后调用 flushCatalogLocked。
func (a *Aggregator) detachLocked(up *upstream) {
	a.genSeq++
	up.generation = a.genSeq
	if len(up.toolNames) > 0 {
		a.serverLocked(up.cfg.ID).RemoveTools(up.toolNames...)
		for _, name := range up.toolNames {
			delete(a.tools, registryKey(up.cfg.ID, name))
		}
		up.toolNames = nil
		up.toolDetails = nil
		a.catalogDirty = true
	}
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

// makeCallHandler 生成转发闭包；每次调用按 serverID 现查会话，重连后自动生效。
func (a *Aggregator) makeCallHandler(serverID int64, upstreamName string) mcp.ToolHandler {
	return func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		a.mu.Lock()
		up := a.ups[serverID]
		var session UpstreamSession
		var timeoutSec int
		if up != nil {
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
			Name:      upstreamName,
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
		if serverID < 0 && res != nil && !res.IsError && req.Extra != nil {
			token := req.Extra.Header.Get("X-Portico-Binding")
			a.mu.Lock()
			if a.bindings[token] == serverID && a.ups[serverID] == up {
				a.called[token] = true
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
