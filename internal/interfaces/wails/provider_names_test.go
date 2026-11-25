package wails

import (
	"context"
	"errors"
	"testing"

	observabilitydomain "portico/internal/observability/domain"
	routingdomain "portico/internal/routing/domain"
	sessionapp "portico/internal/sessions/application"
	sessiondomain "portico/internal/sessions/domain"
	"portico/internal/shared/kernel"
)

type directoryStub struct {
	profiles map[string]routingdomain.RouteProfile
	failing  map[string]bool
}

func (d *directoryStub) GetProfile(_ context.Context, platform string) (routingdomain.RouteProfile, error) {
	if d.failing[platform] {
		return routingdomain.RouteProfile{}, errors.New("disk unavailable")
	}
	return d.profiles[platform], nil
}

func testDirectory() *directoryStub {
	return &directoryStub{
		profiles: map[string]routingdomain.RouteProfile{
			"claude": {Platform: kernel.PlatformClaude, Providers: []routingdomain.Provider{{ID: "p-live", Name: "renamed"}}},
			"codex":  {Platform: kernel.PlatformCodex},
		},
		failing: map[string]bool{"gemini": true},
	}
}

type logQueriesStub struct {
	ObservabilityQueries
	logs    []observabilitydomain.RequestLog
	options []observabilitydomain.LogProviderOption
}

func (q *logQueriesStub) ListRequestLogs(string, kernel.ProviderID, string, string, string, int, int) (observabilitydomain.RequestLogPage, error) {
	return observabilitydomain.RequestLogPage{Items: append([]observabilitydomain.RequestLog(nil), q.logs...)}, nil
}

func (q *logQueriesStub) ListProviders(string) ([]observabilitydomain.LogProviderOption, error) {
	return append([]observabilitydomain.LogProviderOption(nil), q.options...), nil
}

// 日志行显示当前名称；供应商已删除时保留写入时的快照。
func TestObservabilityFacadeShowsCurrentProviderNames(t *testing.T) {
	queries := &logQueriesStub{logs: []observabilitydomain.RequestLog{
		{Platform: "claude", Provider: "old name", ProviderID: "p-live"},
		{Platform: "claude", Provider: "deleted snapshot", ProviderID: "p-gone"},
	}}
	page, err := NewObservabilityFacade(queries, testDirectory()).ListRequestLogs("", "", "today", "all", "all", 1, 20)
	if err != nil {
		t.Fatal(err)
	}
	if page.Items[0].Provider != "renamed" || page.Items[1].Provider != "deleted snapshot" {
		t.Fatalf("unexpected names: %+v", page.Items)
	}
}

// 筛选项：存在的显示当前名称；配置里确实没有的标为已删除；配置读取失败的平台不能误标已删除。
func TestObservabilityFacadeMarksRemovedProviderOptions(t *testing.T) {
	queries := &logQueriesStub{options: []observabilitydomain.LogProviderOption{
		{ProviderID: "p-live", Platform: "claude", Name: "old name"},
		{ProviderID: "p-gone", Platform: "claude", Name: "gone"},
		{ProviderID: "g-unknown", Platform: "gemini", Name: "gemini snapshot"},
	}}
	options, err := NewObservabilityFacade(queries, testDirectory()).ListProviders("")
	if err != nil {
		t.Fatal(err)
	}
	want := []observabilitydomain.LogProviderOption{
		{ProviderID: "p-live", Platform: "claude", Name: "renamed"},
		{ProviderID: "p-gone", Platform: "claude", Name: "gone", Removed: true},
		{ProviderID: "g-unknown", Platform: "gemini", Name: "gemini snapshot"},
	}
	for idx := range want {
		if options[idx] != want[idx] {
			t.Fatalf("option %d = %+v, want %+v", idx, options[idx], want[idx])
		}
	}
}

func TestSessionFacadeResolvesProviderNamesByID(t *testing.T) {
	repo := &sessionListRepo{bindings: []sessiondomain.SessionBinding{
		{Platform: "claude", SessionID: "live", ProviderID: "p-live"},
		{Platform: "claude", SessionID: "gone", ProviderID: "p-gone"},
	}}
	facade := NewSessionFacade(sessionapp.NewService(repo), nil, nil, testDirectory())
	summaries, err := facade.ListByPlatform("claude")
	if err != nil {
		t.Fatal(err)
	}
	if summaries[0].ProviderName != "renamed" || summaries[0].ProviderRemoved {
		t.Fatalf("live session: %+v", summaries[0])
	}
	if summaries[1].ProviderName != "" || !summaries[1].ProviderRemoved || summaries[1].ProviderID != "p-gone" {
		t.Fatalf("removed provider session: %+v", summaries[1])
	}

	// 配置读取失败：不显示名称，也不误标为已删除。
	repo.bindings = []sessiondomain.SessionBinding{{Platform: "gemini", SessionID: "s", ProviderID: "g-1"}}
	summaries, err = facade.ListByPlatform("gemini")
	if err != nil {
		t.Fatal(err)
	}
	if summaries[0].ProviderRemoved || summaries[0].ProviderName != "" {
		t.Fatalf("unknown state must not be reported as removed: %+v", summaries[0])
	}
}
