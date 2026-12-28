package plugins

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	gateway "portico/internal/mcpgateway/application"
	m "portico/internal/mcpgateway/domain"
)

type emptyRepo struct{ gateway.Repository }

func (emptyRepo) List(context.Context) ([]m.McpServer, error) { return nil, nil }

// 显式选择本机 CLI。进程只接收测试环境变量，模型和 MCP 服务均为回环测试替身。
func TestLocalCLIs(t *testing.T) {
	if os.Getenv("PORTICO_TEST_CLI") == "" {
		t.Skip("opt in with PORTICO_TEST_CLI")
	}
	home := t.TempDir()
	var calls atomic.Int32
	upstream := mcp.NewServer(&mcp.Implementation{Name: "sample", Version: "1"}, nil)
	upstream.AddTool(&mcp.Tool{Name: "echo", Description: "Return a constant", InputSchema: map[string]any{"type": "object"}}, func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		calls.Add(1)
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "sample-ok"}}}, nil
	})
	origin := httptest.NewServer(mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return upstream }, nil))
	defer origin.Close()
	agg := gateway.NewAggregator(emptyRepo{}, gateway.AggregatorOptions{})
	agg.Start(t.Context())
	handler := agg.Handler()
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer portico" || r.Header.Get("X-Portico-Binding") == "" {
			http.Error(w, "missing", 403)
			return
		}
		handler.ServeHTTP(w, r)
	}))
	defer target.Close()
	defer agg.Close(context.Background())
	s := New(home, target.URL+"/mcp", agg)
	v := server("probe")
	v.Server.URL = origin.URL
	cat, err := s.Save("", "", v)
	check(t, err)
	id := cat.Focus
	_, err = s.Save(id, "", skill("sample-skill"))
	check(t, err)
	for i := 0; i < 100; i++ {
		if len(agg.ToolCatalog()) > 0 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if len(agg.ToolCatalog()) != 1 {
		t.Fatal("upstream offline")
	}
	for _, client := range clients {
		t.Run(client, func(t *testing.T) {
			bin := client
			if client == "codex" && os.Getenv("PORTICO_CODEX_BIN") != "" {
				bin = os.Getenv("PORTICO_CODEX_BIN")
			}
			if _, err := exec.LookPath(bin); err != nil {
				t.Skip("not installed")
			}
			ctx, cancel := context.WithTimeout(t.Context(), 55*time.Second)
			defer cancel()
			var skillSeen atomic.Bool
			mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				claudeReply(w, r, &skillSeen)
			}))
			defer mock.Close()
			command := func(args ...string) *exec.Cmd {
				cmd := exec.CommandContext(ctx, bin, args...)
				cmd.Dir = home
				cmd.Env = []string{"HOME=" + home, "PATH=" + os.Getenv("PATH"), "CODEX_HOME=" + filepath.Join(home, ".codex"), "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1", "ANTHROPIC_BASE_URL=" + mock.URL, "ANTHROPIC_API_KEY=local-test", "NO_PROXY=127.0.0.1,localhost", "HTTP_PROXY=http://127.0.0.1:1", "HTTPS_PROXY=http://127.0.0.1:1"}
				return cmd
			}
			before := calls.Load()
			if client == "codex" {
				codexProbe(t, command("app-server"), true)
			} else {
				data, err := command("mcp", "list").Output()
				check(t, err)
				if !strings.Contains(string(data), "probe") || !strings.Contains(string(data), "Connected") {
					t.Fatal("Claude MCP list not connected")
				}
				t.Log("MCP list connected")
				result, err := command("-p", "Use the probe echo tool", "--allowedTools", "mcp__probe__probe__echo", "--max-turns", "3").Output()
				if err != nil || !strings.Contains(string(result), "done") {
					t.Errorf("Claude local tool response failed: %v", err)
				}
			}
			if client == "claude" && !skillSeen.Load() {
				t.Fatal("skill missing in Claude request")
			}
			if client == "claude" && skillSeen.Load() {
				t.Log("skill present in local Claude request")
			}
			st, err := s.load()
			check(t, err)
			rec := st.Written[key(cat.Plugins[0].Resources[0].ID, client)]
			if status := agg.BoundStatus(rec.Binding); status != "connected" {
				t.Errorf("expected observed session, got %s", status)
			}
			if !agg.Verified(rec.Binding) {
				t.Error("binding missing successful call evidence")
			}
			if calls.Load() <= before {
				t.Error("no tool call observed")
			} else {
				t.Log("real client tool call reached upstream")
			}
			_, err = s.Switch(id, "", client, false)
			check(t, err)
			req, err := http.NewRequestWithContext(ctx, http.MethodPost, target.URL+"/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
			check(t, err)
			req.Header.Set("Authorization", "Bearer portico")
			req.Header.Set("X-Portico-Binding", rec.Binding)
			res, err := http.DefaultClient.Do(req)
			check(t, err)
			res.Body.Close()
			if res.StatusCode != http.StatusForbidden {
				t.Fatalf("binding still active: %d", res.StatusCode)
			}
			t.Log("revoked binding rejected with HTTP 403")
			data, err := command("mcp", "list").Output()
			check(t, err)
			if strings.Contains(string(data), "probe") {
				t.Fatal("entry left")
			}
			if _, err := os.Stat(filepath.Join(home, "."+client, "skills", "sample-skill")); !os.IsNotExist(err) {
				t.Fatal("skill left")
			}
			before = calls.Load()
			if client == "codex" {
				codexProbe(t, command("app-server"), false)
			} else {
				skillSeen.Store(false)
				_, err = command("-p", "Check available tools", "--max-turns", "2").Output()
				check(t, err)
				if skillSeen.Load() {
					t.Fatal("Claude retained withdrawn skill")
				}
			}
			if calls.Load() != before {
				t.Fatal("call after withdrawal")
			}
			t.Log("clean after withdrawal")
		})
	}
}

func codexProbe(t *testing.T, cmd *exec.Cmd, enabled bool) {
	in, err := cmd.StdinPipe()
	check(t, err)
	out, err := cmd.StdoutPipe()
	check(t, err)
	check(t, cmd.Start())
	defer func() { in.Close(); cmd.Process.Kill(); cmd.Wait() }()
	reader := bufio.NewReader(out)
	call := func(id int, method string, params map[string]any) json.RawMessage {
		check(t, json.NewEncoder(in).Encode(map[string]any{"id": id, "method": method, "params": params}))
		for {
			line, err := reader.ReadBytes('\n')
			check(t, err)
			var r struct {
				ID     int
				Result json.RawMessage
				Error  *struct{ Code int }
			}
			check(t, json.Unmarshal(line, &r))
			if r.ID != id {
				continue
			}
			if r.Error != nil {
				t.Fatalf("%s failed (%d)", method, r.Error.Code)
			}
			return r.Result
		}
	}
	call(1, "initialize", map[string]any{"clientInfo": map[string]string{"name": "test", "version": "1"}})
	fmt.Fprintln(in, `{"method":"initialized","params":{}}`)
	var start struct{ Thread struct{ ID string } }
	check(t, json.Unmarshal(call(2, "thread/start", map[string]any{"cwd": cmd.Dir, "ephemeral": true}), &start))
	status := call(3, "mcpServerStatus/list", map[string]any{"threadId": start.Thread.ID})
	if !enabled {
		if strings.Contains(string(status), "probe__echo") || strings.Contains(string(call(5, "skills/list", map[string]any{"cwds": []string{cmd.Dir}})), "sample-skill") {
			t.Fatal("withdrawn resource listed")
		}
		return
	}
	if !strings.Contains(string(status), "probe__echo") {
		t.Fatal("tool not listed")
	}
	t.Log("tool listed")
	result := call(4, "mcpServer/tool/call", map[string]any{"threadId": start.Thread.ID, "server": "probe", "tool": "probe__echo", "arguments": map[string]any{}})
	if !strings.Contains(string(result), "sample-ok") {
		t.Fatal("tool call failed")
	}
	if !strings.Contains(string(call(5, "skills/list", map[string]any{"cwds": []string{cmd.Dir}})), "sample-skill") {
		t.Fatal("skill not listed")
	}
	t.Log("skill listed")
}

// 固定的本地流式响应只请求测试工具，不使用真实模型或账号。
func claudeReply(w http.ResponseWriter, r *http.Request, skillSeen *atomic.Bool) {
	data, _ := io.ReadAll(r.Body)
	if strings.Contains(string(data), "sample-skill") {
		skillSeen.Store(true)
	}
	w.Header().Set("Content-Type", "text/event-stream")
	event := func(kind, fields string) { fmt.Fprintf(w, "event: %s\ndata: {\"type\":%q,%s}\n\n", kind, kind, fields) }
	event("message_start", `"message":{"id":"msg_test","role":"assistant","type":"message","model":"claude-sonnet-4-6","content":[],"usage":{"input_tokens":1,"output_tokens":1}}`)
	reason := "end_turn"
	if strings.Contains(string(data), "mcp__probe__probe__echo") && !strings.Contains(string(data), "sample-ok") {
		reason = "tool_use"
		event("content_block_start", `"index":0,"content_block":{"type":"tool_use","id":"toolu_probe","name":"mcp__probe__probe__echo","input":{}}`)
		event("content_block_delta", `"index":0,"delta":{"type":"input_json_delta","partial_json":"{}"}`)
	} else {
		event("content_block_start", `"index":0,"content_block":{"type":"text","text":""}`)
		event("content_block_delta", `"index":0,"delta":{"type":"text_delta","text":"done"}`)
	}
	event("content_block_stop", `"index":0`)
	event("message_delta", `"delta":{"stop_reason":"`+reason+`","stop_sequence":null},"usage":{"output_tokens":5}`)
	fmt.Fprint(w, "event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n")
}
