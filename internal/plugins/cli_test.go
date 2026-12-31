package plugins

import (
	"bufio"
	"bytes"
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

// CLI 使用临时主目录，本地测试服务器模拟 MCP 上游和 Claude 模型响应。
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
	// 旧会话可能在本地拒绝调用，需确认请求确实到达网关。
	var attempted atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer portico" || r.Header.Get("X-Portico-Binding") != "" {
			http.Error(w, "missing", 403)
			return
		}
		if r.Method == http.MethodPost {
			data, err := io.ReadAll(r.Body)
			if err != nil {
				http.Error(w, "read", 400)
				return
			}
			r.Body.Close()
			r.Body = io.NopCloser(bytes.NewReader(data))
			var msg struct{ Method string }
			if json.Unmarshal(data, &msg) == nil && msg.Method == "tools/call" {
				attempted.Add(1)
			}
		}
		handler.ServeHTTP(w, r)
	}))
	defer target.Close()
	defer agg.Close(context.Background())
	s := New(home, target.URL+"/mcp", agg)
	for _, c := range clients {
		check(t, s.IndependentGateway(c, true))
	}
	v := server("probe")
	v.Server.URL = origin.URL
	cat, err := s.Save("", "", v)
	check(t, err)
	id := cat.Focus
	cat, err = s.Save(id, "", skill("sample-skill"))
	check(t, err)
	_, err = s.Save(id, "", skill("extra-skill"))
	check(t, err)
	wait := func(t *testing.T, count int) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for len(agg.ToolCatalog()) != count {
			if time.Now().After(deadline) {
				t.Fatalf("gateway catalog: want %d tools, have %d", count, len(agg.ToolCatalog()))
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	wait(t, 1)
	t.Run("simultaneous", func(t *testing.T) {
		// Claude 已拿到工具列表后暂缓模型回复，确保 Codex 调用时两端均在线。
		ready, release := make(chan struct{}), make(chan struct{})
		var first, second, tool, waiting, received atomic.Bool
		mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			data, err := io.ReadAll(r.Body)
			if err != nil {
				t.Error(err)
				return
			}
			if bytes.Contains(data, []byte("mcp__portico__probe__echo")) && waiting.CompareAndSwap(false, true) {
				close(ready)
				select {
				case <-release:
				case <-r.Context().Done():
					return
				}
			}
			if bytes.Contains(data, []byte("toolu_probe")) && bytes.Contains(data, []byte("sample-ok")) {
				received.Store(true)
			}
			r.Body = io.NopCloser(bytes.NewReader(data))
			claudeReply(w, r, &first, &second, &tool)
		}))
		defer mock.Close()
		before := calls.Load()
		claude := localCommand(t, home, "claude", mock.URL)("-p", "Check tools", "--allowedTools", "mcp__portico__probe__echo", "--max-turns", "3")
		var output bytes.Buffer
		claude.Stdout = &output
		check(t, claude.Start())
		t.Cleanup(func() {
			if claude.ProcessState == nil {
				claude.Process.Kill()
				claude.Wait()
			}
		})
		func() {
			defer close(release)
			thread := openCodex(t, localCommand(t, home, "codex", mock.URL)("app-server"))
			select {
			case <-ready:
			case <-time.After(20 * time.Second):
				t.Fatal("Claude did not list the shared tool")
			}
			thread.expectCall(t, "probe__echo", true)
			if calls.Load()-before != 1 {
				t.Fatal("expected Codex to call the tool first")
			}
		}()
		check(t, claude.Wait())
		if !received.Load() || !strings.Contains(output.String(), "done") || calls.Load()-before != 2 {
			t.Fatal("expected Claude to receive the second tool result")
		}
		observed, err := s.List()
		check(t, err)
		for _, c := range clients {
			if status := observed.Plugins[0].Resources[0].Status[c]; status != "effective" {
				t.Errorf("%s did not confirm the tool, status=%s", c, status)
			}
			if status := observed.Plugins[0].Resources[1].Status[c]; status != "pending" {
				t.Errorf("%s unexpected skill verification, status=%s", c, status)
			}
		}
		t.Log("both clients online, portico/probe__echo returned sample-ok to Codex then Claude")
	})
	probe := cat.Plugins[0].Resources[0].ID
	sample := cat.Plugins[0].Resources[1].ID
	for _, phase := range []string{"all", "one-skill", "mcp-off", "paused"} {
		switch phase {
		case "one-skill":
			_, err = s.Switch(id, sample, false)
		case "mcp-off":
			_, err = s.Switch(id, probe, false)
		case "paused":
			_, err = s.Switch(id, probe, true)
			check(t, err)
			_, err = s.Switch(id, "", false)
		}
		check(t, err)
		enabled := phase == "all" || phase == "one-skill"
		one, two := phase == "all", phase != "paused"
		before := calls.Load()
		t.Run(phase, func(t *testing.T) {
			var expected atomic.Int32
			t.Cleanup(func() {
				if got := calls.Load() - before; got != expected.Load() && !t.Failed() {
					t.Errorf("%s: calls=%d want=%d", phase, got, expected.Load())
				}
			})
			for _, client := range clients {
				t.Run(client, func(t *testing.T) {
					t.Parallel()
					if client == "codex" {
						command := localCommand(t, home, client, "http://127.0.0.1:1")
						codexProbe(t, command("app-server"), enabled, one, two)
					} else {
						claudeProbe(t, home, true, enabled, one, two)
					}
					if enabled {
						if status := agg.SharedStatus(-1, client); status != "effective" {
							t.Errorf("%s not verified: %s", client, status)
						}
						expected.Add(1)
					}
					t.Logf("portico tool=%t skills=%t/%t", enabled, one, two)
				})
			}
		})
	}
	// 即使客户端仍列出已停用的工具，网关也必须拒绝调用。
	t.Run("open-session", func(t *testing.T) {
		_, err := s.Switch(id, "", true)
		check(t, err)
		wait(t, 1)
		t.Run("codex", func(t *testing.T) {
			command := localCommand(t, home, "codex", "http://127.0.0.1:1")
			thread := openCodex(t, command("app-server"))
			thread.expectCall(t, "probe__echo", true)
			_, e := s.Switch(id, probe, false)
			check(t, e)
			before, tries := calls.Load(), attempted.Load()
			thread.expectCall(t, "probe__echo", false)
			if calls.Load() != before || attempted.Load() == tries {
				t.Fatalf("stale Codex call: gateway=%d upstream=%d", attempted.Load()-tries, calls.Load()-before)
			}
			t.Logf("same thread denied, gateway calls=%d, cached listing=%t", attempted.Load()-tries, strings.Contains(thread.tools(t), "probe__echo"))
		})
		_, err = s.Switch(id, probe, true)
		check(t, err)
		wait(t, 1)
		t.Run("claude", func(t *testing.T) {
			before, tries := calls.Load(), attempted.Load()
			var withdrawn, denied, first, second, tool atomic.Bool
			mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				data, e := io.ReadAll(r.Body)
				if e != nil {
					t.Error(e)
					return
				}
				var payload struct {
					Messages []struct{ Content json.RawMessage }
				}
				if json.Unmarshal(data, &payload) == nil {
					for _, m := range payload.Messages {
						var blocks []struct {
							Type      string
							ToolUseID string `json:"tool_use_id"`
							IsError   bool   `json:"is_error"`
						}
						if json.Unmarshal(m.Content, &blocks) == nil {
							for _, b := range blocks {
								if b.Type == "tool_result" && b.ToolUseID == "toolu_probe" && b.IsError {
									denied.Store(true)
								}
							}
						}
					}
				}
				if bytes.Contains(data, []byte("mcp__portico__probe__echo")) && withdrawn.CompareAndSwap(false, true) {
					if _, e := s.Switch(id, probe, false); e != nil {
						t.Error(e)
					}
				}
				r.Body = io.NopCloser(bytes.NewReader(data))
				claudeReply(w, r, &first, &second, &tool)
			}))
			defer mock.Close()
			cmd := localCommand(t, home, "claude", mock.URL)
			result, e := cmd("-p", "Check tools", "--allowedTools", "mcp__portico__probe__echo", "--max-turns", "3").Output()
			if e != nil || !strings.Contains(string(result), "done") || !withdrawn.Load() || !denied.Load() || calls.Load() != before || attempted.Load() == tries {
				t.Fatalf("Claude stale call: err=%v withdrawn=%t denied=%t delta=%d", e, withdrawn.Load(), denied.Load(), calls.Load()-before)
			}
			t.Logf("Claude in-flight request denied, gateway calls=%d", attempted.Load()-tries)
		})
	})
	t.Run("reconnect", func(t *testing.T) {
		_, err := s.Switch(id, "", true)
		check(t, err)
		_, err = s.Switch(id, probe, true)
		check(t, err)
		second := server("survivor")
		second.Server.URL = origin.URL
		_, err = s.Save(id, "", second)
		check(t, err)
		wait(t, 2)
		// 用新进程验证磁盘配置，排除旧会话缓存的影响。
		assertCodex := func(stage string, connected, active, hasSample bool) {
			t.Run(stage, func(t *testing.T) {
				thread := openCodex(t, localCommand(t, home, "codex", "http://127.0.0.1:1")("app-server"))
				tools := thread.tools(t)
				if strings.Contains(tools, "portico") != connected || strings.Contains(tools, "survivor__echo") != connected || strings.Contains(tools, "probe__echo") != active {
					t.Fatalf("Codex expected gateway=%t probe=%t", connected, active)
				}
				thread.expectSkills(t, home, hasSample, true)
				if connected {
					thread.expectCall(t, "survivor__echo", true)
				}
				t.Logf("Codex gateway=%t probe=%t survivor=%t skills=%t/true", connected, active, connected, hasSample)
			})
		}
		assertCodex("both-tools", true, true, false)
		check(t, s.IndependentGateway("codex", false))
		if !s.connected("claude") {
			t.Fatal("disconnect leaked to Claude")
		}
		assertCodex("codex-disconnected", false, false, false)
		t.Run("claude-still-connected", func(t *testing.T) {
			before := calls.Load()
			claudeProbe(t, home, true, true, false, true)
			if calls.Load()-before != 1 {
				t.Fatal("Claude gateway call failed after Codex disconnect")
			}
		})
		_, err = s.Switch(id, probe, false)
		check(t, err)
		wait(t, 1)
		check(t, s.IndependentGateway("codex", true))
		assertCodex("codex-reconnected", true, false, false)
		for _, c := range clients {
			check(t, s.IndependentGateway(c, false))
		}
		for _, on := range []bool{true, false} {
			_, err = s.Switch(id, sample, on)
			check(t, err)
			assertCodex(fmt.Sprintf("offline-codex-%t", on), false, false, on)
			t.Run(fmt.Sprintf("offline-claude-%t", on), func(t *testing.T) {
				claudeProbe(t, home, false, false, on, true)
				t.Logf("Claude gateway=false skills=%t/true", on)
			})
		}
	})
}

func localCommand(t *testing.T, home, client, url string) func(...string) *exec.Cmd {
	t.Helper()
	bin := client
	if client == "codex" && os.Getenv("PORTICO_CODEX_BIN") != "" {
		bin = os.Getenv("PORTICO_CODEX_BIN")
	}
	if _, err := exec.LookPath(bin); err != nil {
		t.Skip("not installed")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 55*time.Second)
	t.Cleanup(cancel)
	command := func(args ...string) *exec.Cmd {
		cmd := exec.CommandContext(ctx, bin, args...)
		cmd.Dir = home
		cmd.Env = []string{"HOME=" + home, "PATH=" + os.Getenv("PATH"), "CODEX_HOME=" + filepath.Join(home, ".codex"), "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1", "ANTHROPIC_BASE_URL=" + url, "ANTHROPIC_API_KEY=local-test", "NO_PROXY=127.0.0.1,localhost", "HTTP_PROXY=http://127.0.0.1:1", "HTTPS_PROXY=http://127.0.0.1:1"}
		return cmd
	}

	return command
}

type codexThread struct {
	id   string
	call func(string, map[string]any) (json.RawMessage, int)
}

func (c codexThread) tools(t *testing.T) string {
	t.Helper()
	status, err := c.call("mcpServerStatus/list", map[string]any{"threadId": c.id})
	if err != 0 {
		t.Fatal("listing servers", err)
	}
	return string(status)
}

func (c codexThread) expectCall(t *testing.T, name string, allowed bool) {
	t.Helper()
	result, code := c.call("mcpServer/tool/call", map[string]any{"threadId": c.id, "server": "portico", "tool": name, "arguments": map[string]any{}})
	var out struct {
		IsError bool `json:"isError"`
	}
	if allowed {
		if code != 0 || !bytes.Contains(result, []byte("sample-ok")) {
			t.Fatalf("tool failed (%d)", code)
		}
	} else if code == 0 && (json.Unmarshal(result, &out) != nil || !out.IsError) {
		t.Fatal("stale call not rejected")
	}
}

func openCodex(t *testing.T, cmd *exec.Cmd) codexThread {
	in, err := cmd.StdinPipe()
	check(t, err)
	out, err := cmd.StdoutPipe()
	check(t, err)
	check(t, cmd.Start())
	t.Cleanup(func() { in.Close(); cmd.Process.Kill(); cmd.Wait() })
	reader := bufio.NewReader(out)
	id := 0
	call := func(method string, params map[string]any) (json.RawMessage, int) {
		id++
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
				return nil, r.Error.Code
			}
			return r.Result, 0
		}
	}
	if _, code := call("initialize", map[string]any{"clientInfo": map[string]string{"name": "test", "version": "1"}}); code != 0 {
		t.Fatal("initializing Codex", code)
	}
	fmt.Fprintln(in, `{"method":"initialized","params":{}}`)
	var start struct{ Thread struct{ ID string } }
	res, code := call("thread/start", map[string]any{"cwd": cmd.Dir, "ephemeral": true})
	if code != 0 {
		t.Fatal("starting Codex thread", code)
	}
	check(t, json.Unmarshal(res, &start))
	return codexThread{id: start.Thread.ID, call: call}
}

func codexProbe(t *testing.T, cmd *exec.Cmd, enabled, one, two bool) {
	thread := openCodex(t, cmd)
	status := thread.tools(t)
	thread.expectSkills(t, cmd.Dir, one, two)
	if strings.Contains(status, "probe__echo") != enabled || !strings.Contains(status, "portico") {
		t.Fatal("Codex tool mismatch")
	}
	if enabled {
		thread.expectCall(t, "probe__echo", true)
	}
}

func (c codexThread) expectSkills(t *testing.T, home string, one, two bool) {
	t.Helper()
	raw, code := c.call("skills/list", map[string]any{"cwds": []string{home}})
	if code != 0 {
		t.Fatal("listing skills", code)
	}
	skills := string(raw)
	if strings.Contains(skills, "sample-skill") != one || strings.Contains(skills, "extra-skill") != two {
		t.Fatal("Codex skill mismatch")
	}
}

func claudeProbe(t *testing.T, home string, connected, enabled, one, two bool) {
	t.Helper()
	var first, second, tool atomic.Bool
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		claudeReply(w, r, &first, &second, &tool)
	}))
	defer mock.Close()
	command := localCommand(t, home, "claude", mock.URL)
	data, err := command("mcp", "list").Output()
	check(t, err)
	if bytes.Contains(data, []byte("portico")) != connected || (connected && !bytes.Contains(data, []byte("Connected"))) || bytes.Contains(data, []byte("probe:")) {
		t.Fatalf("Claude expected unified gateway=%t", connected)
	}
	result, err := command("-p", "Check tools", "--allowedTools", "mcp__portico__probe__echo", "--max-turns", "3").Output()
	check(t, err)
	if !bytes.Contains(result, []byte("done")) || first.Load() != one || second.Load() != two || tool.Load() != enabled {
		t.Fatalf("Claude observed skills=%t/%t tool=%t", first.Load(), second.Load(), tool.Load())
	}
}

func claudeReply(w http.ResponseWriter, r *http.Request, skillSeen, second, toolSeen *atomic.Bool) {
	data, _ := io.ReadAll(r.Body)
	if strings.Contains(string(data), "extra-skill") {
		second.Store(true)
	}
	if strings.Contains(string(data), "mcp__portico__probe__echo") {
		toolSeen.Store(true)
	}
	if strings.Contains(string(data), "sample-skill") {
		skillSeen.Store(true)
	}
	if bytes.Contains(data, []byte("mcp__portico__probe__echo")) && !bytes.Contains(data, []byte("toolu_probe")) {
		sendClaudeReply(w, "mcp__portico__probe__echo", map[string]string{})
	} else {
		sendClaudeReply(w, "", nil)
	}
}

func sendClaudeReply(w http.ResponseWriter, tool string, input map[string]string) {
	w.Header().Set("Content-Type", "text/event-stream")
	event := func(kind, fields string) { fmt.Fprintf(w, "event: %s\ndata: {\"type\":%q,%s}\n\n", kind, kind, fields) }
	event("message_start", `"message":{"id":"msg_test","role":"assistant","type":"message","model":"claude-sonnet-4-6","content":[],"usage":{"input_tokens":1,"output_tokens":1}}`)
	reason := "end_turn"
	if tool != "" {
		reason = "tool_use"
		args, _ := json.Marshal(input)
		event("content_block_start", fmt.Sprintf(`"index":0,"content_block":{"type":"tool_use","id":"toolu_probe","name":%q,"input":{}}`, tool))
		event("content_block_delta", fmt.Sprintf(`"index":0,"delta":{"type":"input_json_delta","partial_json":%q}`, string(args)))
	} else {
		event("content_block_start", `"index":0,"content_block":{"type":"text","text":""}`)
		event("content_block_delta", `"index":0,"delta":{"type":"text_delta","text":"done"}`)
	}
	event("content_block_stop", `"index":0`)
	event("message_delta", `"delta":{"stop_reason":"`+reason+`","stop_sequence":null},"usage":{"output_tokens":5}`)
	fmt.Fprint(w, "event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n")
}

func TestSharedGatewayOpenSessions(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	up := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	up.AddTool(&mcp.Tool{Name: "read", InputSchema: map[string]any{"type": "object"}}, func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "ok"}}}, nil
	})
	origin := httptest.NewServer(mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return up }, nil))
	defer origin.Close()
	agg := gateway.NewAggregator(emptyRepo{}, gateway.AggregatorOptions{})
	agg.Start(ctx)
	defer agg.Close(context.Background())
	target := httptest.NewServer(agg.Handler())
	defer target.Close()
	s := New(t.TempDir(), target.URL+"/mcp", agg)
	add := func(id, name string) Catalog {
		v := server(name)
		v.Server.URL = origin.URL
		cat, e := s.Save(id, "", v)
		check(t, e)
		return cat
	}
	a := add("", "alpha")
	id := a.Focus
	add(id, "beta")
	add("", "other")
	cat, e := s.Save(id, "", skill("meeting"))
	check(t, e)
	p := cat.Plugins[0]
	for _, c := range clients {
		if p.Resources[0].Status[c] != "disconnected" {
			t.Fatal("false positive")
		}
		check(t, s.IndependentGateway(c, true))
	}
	for len(agg.ToolCatalog()) != 3 {
		select {
		case <-ctx.Done():
			t.Fatal("startup")
		case <-time.After(time.Millisecond * 10):
		}
	}
	connect := func(c string) *mcp.ClientSession {
		session, e := mcp.NewClient(&mcp.Implementation{Name: c, Version: "1"}, nil).Connect(ctx, &mcp.StreamableClientTransport{Endpoint: target.URL + "/mcp"}, nil)
		check(t, e)
		return session
	}
	assert := func(session *mcp.ClientSession, alpha, beta bool) {
		list, e := session.ListTools(ctx, nil)
		check(t, e)
		found := map[string]bool{}
		for _, tool := range list.Tools {
			found[tool.Name] = true
		}
		for name, want := range map[string]bool{"alpha__read": alpha, "beta__read": beta, "other__read": true} {
			if found[name] != want {
				t.Fatal("discovery", name, want)
			}
			res, err := session.CallTool(ctx, &mcp.CallToolParams{Name: name})
			if (err == nil && res != nil && !res.IsError) != want {
				t.Fatal("call", name, want)
			}
		}
	}
	claude, codex := connect("claude"), connect("codex")
	defer claude.Close()
	defer codex.Close()
	assert(claude, true, true)
	assert(codex, true, true)
	check(t, s.IndependentGateway("codex", false))
	cat, e = s.Switch(id, p.Resources[0].ID, false)
	check(t, e)
	if cat.Plugins[0].Resources[1].Status["codex"] != "disconnected" || cat.Plugins[0].Resources[2].Written != both {
		t.Fatal("access leaked")
	}
	assert(claude, false, true)
	assert(codex, false, true)
	check(t, s.IndependentGateway("codex", true))
	fresh := connect("codex")
	defer fresh.Close()
	assert(fresh, false, true)
	_, e = s.Switch(id, "", false)
	check(t, e)
	assert(claude, false, false)
	assert(codex, false, false)
	for _, c := range clients {
		check(t, s.IndependentGateway(c, false))
	}
	_, e = s.Switch(id, "", true)
	check(t, e)
	for _, on := range []bool{false, true} {
		cat, e = s.Switch(id, p.Resources[2].ID, on)
		check(t, e)
		for _, c := range clients {
			if s.connected(c) || cat.Plugins[0].Resources[2].Written.Has(c) != on || !cat.Plugins[0].Resources[1].Selected {
				t.Fatal("skill changed gateway")
			}
		}
	}

	// 旧会话应拒绝已删除的工具，同时保留对其他插件的访问。
	for _, c := range clients {
		check(t, s.IndependentGateway(c, true))
	}
	for len(agg.ToolCatalog()) != 2 {
		select {
		case <-ctx.Done():
			t.Fatal("restore before deletion")
		case <-time.After(10 * time.Millisecond):
		}
	}
	assert(claude, false, true)
	assert(fresh, false, true)
	cat, e = s.Remove(id, p.Resources[1].ID, "")
	check(t, e)
	assert(claude, false, false)
	assert(fresh, false, false)
	if !cat.Plugins[0].Enabled || cat.Plugins[0].item(p.Resources[2].ID).Written != both {
		t.Fatal("service deletion changed the remaining skill")
	}
}

func TestLocalSkillReferences(t *testing.T) {
	if os.Getenv("PORTICO_TEST_CLI") == "" {
		t.Skip("opt in with PORTICO_TEST_CLI")
	}
	home := t.TempDir()
	s := New(home, endpoint, nil)
	main := skill("lark-im")
	main.Source += "\n[Shared](../lark-shared/SKILL.md)"
	shared := skill("lark-shared")
	shared.Source += "\nsibling-marker"
	cat, err := s.Save("", "References", main)
	check(t, err)
	cat, err = s.Save(cat.Focus, "", shared)
	check(t, err)
	base, err := s.shared().Path(cat.Focus, "lark-im")
	check(t, err)
	codex := openCodex(t, localCommand(t, home, "codex", "http://127.0.0.1:1")("app-server"))
	raw, code := codex.call("skills/list", map[string]any{"cwds": []string{home}})
	if code != 0 {
		t.Fatal("skills/list", code)
	}
	var list struct {
		Data []struct{ Skills []struct{ Name, Path string } }
	}
	check(t, json.Unmarshal(raw, &list))
	found := false
	for _, entry := range list.Data {
		for _, sk := range entry.Skills {
			if sk.Name == "lark-im" {
				dir := filepath.Dir(sk.Path)
				if dir != base || readFile(t, filepath.Join(dir, "..", "lark-shared", "SKILL.md")) != shared.Source {
					t.Fatal("Codex cannot resolve sibling", dir)
				}
				found = true
			}
		}
	}
	if !found {
		t.Fatal("missing Codex skill")
	}
	var observed atomic.Bool
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		if bytes.Contains(data, []byte("toolu_probe")) {
			observed.Store(bytes.Contains(data, []byte("sibling-marker")))
		} else {
			for _, dir := range []string{base, filepath.Join(home, ".claude", "skills", "lark-im")} {
				if bytes.Contains(data, []byte("Base directory for this skill: "+dir)) {
					sendClaudeReply(w, "Read", map[string]string{"file_path": dir + "/../lark-shared/SKILL.md"})
					return
				}
			}
		}
		sendClaudeReply(w, "", nil)
	}))
	defer mock.Close()
	_, err = localCommand(t, home, "claude", mock.URL)("-p", "/lark-im", "--tools", "Read", "--allowedTools", "Read", "--max-turns", "3", "--no-session-persistence").Output()
	check(t, err)
	if !observed.Load() {
		t.Fatal("Claude Read did not return sibling content")
	}
}
