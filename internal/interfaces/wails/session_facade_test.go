package wails

import (
	"errors"
	"reflect"
	"testing"

	observabilitydomain "portico/internal/observability/domain"
	sessionapp "portico/internal/sessions/application"
	sessiondomain "portico/internal/sessions/domain"
)

type sessionListRepo struct {
	sessionapp.Repository
	bindings []sessiondomain.SessionBinding
}

func (r *sessionListRepo) GetRecentPlatformSessions(string, int) ([]sessiondomain.SessionBinding, error) {
	return nil, nil
}

func (r *sessionListRepo) GetPlatformSessions(string) ([]sessiondomain.SessionBinding, error) {
	return r.bindings, nil
}

type sessionUsageSpy struct {
	calls    int
	platform string
	ids      []string
}

func (q *sessionUsageSpy) SessionUsageForSessions(platform string, ids []string) (map[string]observabilitydomain.SessionUsage, error) {
	q.calls++
	q.platform, q.ids = platform, append([]string(nil), ids...)
	return map[string]observabilitydomain.SessionUsage{"active": {Requests: 3}}, nil
}

func TestSessionFacadeUsageIsLimitedToActiveBindings(t *testing.T) {
	repo := &sessionListRepo{bindings: []sessiondomain.SessionBinding{{Platform: "claude", SessionID: "active"}}}
	usage := &sessionUsageSpy{}
	facade := NewSessionFacade(sessionapp.NewService(repo), usage, nil, nil)
	summaries, err := facade.ListByPlatform("claude")
	if err != nil {
		t.Fatal(err)
	}
	if usage.calls != 1 || usage.platform != "claude" || !reflect.DeepEqual(usage.ids, []string{"active"}) {
		t.Fatalf("unexpected usage query: %+v", usage)
	}
	if len(summaries) != 1 || summaries[0].Requests != 3 {
		t.Fatalf("unexpected summaries: %+v", summaries)
	}
	repo.bindings = nil
	summaries, err = facade.ListByPlatform("claude")
	if err != nil || len(summaries) != 0 || usage.calls != 1 {
		t.Fatalf("empty bindings must skip usage query: summaries=%+v calls=%d err=%v", summaries, usage.calls, err)
	}
}

type sessionMetadataSpy struct {
	calls    [][]string
	metadata map[string]sessiondomain.SessionMetadata
	err      error
}

func (s *sessionMetadataSpy) ReadClaudeSessionMetadataBatch(sessionIDs []string) (map[string]sessiondomain.SessionMetadata, error) {
	s.calls = append(s.calls, append([]string(nil), sessionIDs...))
	return s.metadata, s.err
}

func TestSessionFacadeAddsClaudeDisplayMetadata(t *testing.T) {
	rawID := `{"user_id":"user_123","session_id":"0b7f3d2a-8f7c-4e9a-a2a1-9c8f24d51a01"}`
	repo := &sessionListRepo{bindings: []sessiondomain.SessionBinding{
		{Platform: "claude", SessionID: rawID},
		{Platform: "claude", SessionID: "second-session"},
	}}
	reader := &sessionMetadataSpy{metadata: map[string]sessiondomain.SessionMetadata{
		rawID:            {Title: "优化会话标题", ProjectName: "Portico", GitBranch: "main"},
		"second-session": {Title: "另一条会话"},
	}}
	facade := NewSessionFacade(sessionapp.NewService(repo), nil, reader, nil)
	summaries, err := facade.ListByPlatform("claude")
	if err != nil || len(summaries) != 2 {
		t.Fatalf("unexpected summaries: %+v err=%v", summaries, err)
	}
	if !reflect.DeepEqual(reader.calls, [][]string{{rawID, "second-session"}}) || summaries[0].SessionID != rawID ||
		summaries[0].Title != "优化会话标题" || summaries[0].ProjectName != "Portico" || summaries[0].GitBranch != "main" ||
		summaries[1].SessionID != "second-session" || summaries[1].Title != "另一条会话" {
		t.Fatalf("metadata mismatch: calls=%+v summaries=%+v", reader.calls, summaries)
	}
}

func TestSessionFacadeSkipsNonClaudeAndDegradesMetadataErrors(t *testing.T) {
	repo := &sessionListRepo{bindings: []sessiondomain.SessionBinding{{Platform: "codex", SessionID: "codex-session"}}}
	reader := &sessionMetadataSpy{}
	facade := NewSessionFacade(sessionapp.NewService(repo), nil, reader, nil)
	if _, err := facade.ListByPlatform("codex"); err != nil || len(reader.calls) != 0 {
		t.Fatalf("non-Claude must skip metadata: calls=%+v err=%v", reader.calls, err)
	}

	repo.bindings = []sessiondomain.SessionBinding{
		{Platform: "claude", SessionID: "unreadable"},
		{Platform: "claude", SessionID: "readable"},
	}
	reader.metadata = map[string]sessiondomain.SessionMetadata{"readable": {Title: "Available title"}}
	reader.err = errors.New("unreadable transcript")
	summaries, err := facade.ListByPlatform("claude")
	if err != nil || len(summaries) != 2 || summaries[0].SessionID != "unreadable" || summaries[0].Title != "" ||
		summaries[1].SessionID != "readable" || summaries[1].Title != "Available title" {
		t.Fatalf("metadata error must degrade only display: summaries=%+v err=%v", summaries, err)
	}
}
