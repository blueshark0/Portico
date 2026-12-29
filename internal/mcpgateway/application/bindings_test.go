package application

import (
	"context"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"net/http"
	"net/http/httptest"
	"portico/internal/mcpgateway/domain"
	"testing"
	"time"
)

type bindingTransport string

func (v bindingTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("X-Portico-Binding", string(v))
	return http.DefaultTransport.RoundTrip(r)
}

func TestBindingIsolation(t *testing.T) {
	agg := newTestAggregator(t, &fakeRepo{}, func(_ context.Context, cfg domain.McpServer) (UpstreamSession, error) {
		return &fakeSession{tools: []*mcp.Tool{{Name: "echo", InputSchema: objectSchema()}}, callFn: func(_ context.Context, p *mcp.CallToolParams) (*mcp.CallToolResult, error) { return echoCall(p), nil }}, nil
	})
	a := domain.McpServer{ID: -1, Name: "a", Enabled: true}
	b := domain.McpServer{ID: -2, Name: "b", Enabled: true}
	agg.Bind(map[string]domain.McpServer{"claude-binding": a, "codex-binding": b})
	ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
	defer cancel()
	if err := agg.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	waitForState(t, agg, -1, StateConnected)
	waitForState(t, agg, -2, StateConnected)
	ts := httptest.NewServer(agg.Handler())
	defer ts.Close()
	connect := func(token string) *mcp.ClientSession {
		client := mcp.NewClient(&mcp.Implementation{Name: "same-reported-name", Version: "1"}, nil)
		session, err := client.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: ts.URL, HTTPClient: &http.Client{Transport: bindingTransport(token)}}, nil)
		if err != nil {
			t.Fatal(err)
		}
		return session
	}
	claude := connect("claude-binding")
	defer claude.Close()
	codex := connect("codex-binding")
	defer codex.Close()
	legacy := connect("")
	defer legacy.Close()
	if list, err := legacy.ListTools(ctx, nil); err != nil || len(list.Tools) != 0 {
		t.Fatal("legacy leak", err)
	}
	probe := func(session *mcp.ClientSession, allowed, denied string) {
		list, err := session.ListTools(ctx, nil)
		if err != nil || len(list.Tools) != 1 || list.Tools[0].Name != allowed {
			t.Fatal("list", list, err)
		}
		if res, err := session.CallTool(ctx, &mcp.CallToolParams{Name: allowed}); err != nil || res.IsError {
			t.Fatal("call", err)
		}
		if res, err := session.CallTool(ctx, &mcp.CallToolParams{Name: denied}); err == nil && !res.IsError {
			t.Fatal("foreign call allowed")
		}
	}
	probe(claude, "a__echo", "b__echo")
	if !agg.Verified("claude-binding") || agg.Verified("codex-binding") {
		t.Fatal("call attribution")
	}
	probe(codex, "b__echo", "a__echo")
	agg.Bind(map[string]domain.McpServer{"codex-binding": b})
	if _, err := claude.ListTools(ctx, nil); err == nil {
		t.Fatal("old session allowed")
	}
	if _, err := claude.CallTool(ctx, &mcp.CallToolParams{Name: "a__echo"}); err == nil {
		t.Fatal("old call allowed")
	}
	probe(codex, "b__echo", "a__echo")
}
