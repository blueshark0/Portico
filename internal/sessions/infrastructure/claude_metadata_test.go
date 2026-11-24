package infrastructure

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	sessiondomain "portico/internal/sessions/domain"
)

const claudeMetadataTestUUID = "0b7f3d2a-8f7c-4e9a-a2a1-9c8f24d51a01"

func TestParseClaudeSessionUUID(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want string
		ok   bool
	}{
		{name: "direct", raw: claudeMetadataTestUUID, want: claudeMetadataTestUUID, ok: true},
		{name: "metadata JSON", raw: `{"user_id":"user_123","session_id":"` + claudeMetadataTestUUID + `"}`, want: claudeMetadataTestUUID, ok: true},
		{name: "legacy", raw: "user_hash_account__session_" + claudeMetadataTestUUID, want: claudeMetadataTestUUID, ok: true},
		{name: "normalize case", raw: strings.ToUpper(claudeMetadataTestUUID), want: claudeMetadataTestUUID, ok: true},
		{name: "empty", raw: "", ok: false},
		{name: "not UUID", raw: "session-main", ok: false},
		{name: "path traversal", raw: "../../" + claudeMetadataTestUUID, ok: false},
		{name: "JSON with wrong type", raw: `{"session_id":42}`, ok: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := parseClaudeSessionUUID(tt.raw)
			if got != tt.want || ok != tt.ok {
				t.Fatalf("parseClaudeSessionUUID(%q) = %q, %v; want %q, %v", tt.raw, got, ok, tt.want, tt.ok)
			}
		})
	}
}

func TestClaudeMetadataReaderFindsFirstMeaningfulPrompt(t *testing.T) {
	root := t.TempDir()
	writeClaudeMetadataTestFile(t, root, "-home-user-project", []string{
		claudeMetadataTestLine(t, map[string]any{"type": "summary", "summary": "old title"}),
		claudeMetadataTestLine(t, map[string]any{"type": "user", "isMeta": true, "message": map[string]any{"role": "user", "content": "meta"}}),
		claudeMetadataTestLine(t, map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": []any{map[string]any{"type": "tool_result", "content": "result"}}}}),
		claudeMetadataTestLine(t, map[string]any{"type": "user", "isSidechain": true, "message": map[string]any{"role": "user", "content": "sidechain"}}),
		"{not-json",
		claudeMetadataTestLine(t, map[string]any{
			"type": "user", "cwd": "/home/user/workspace/Portico", "gitBranch": " main ",
			"message": map[string]any{"role": "user", "content": []any{
				map[string]any{"type": "text", "text": "<system-reminder>hidden</system-reminder>\n  优化 会话\n标题  "},
				map[string]any{"type": "text", "text": "并保留上下文"},
			}},
		}),
		claudeMetadataTestLine(t, map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": "later"}}),
	})

	reader := &ClaudeMetadataReader{projectsDir: root}
	metadata, err := readClaudeMetadataForTest(reader, `{"session_id":"`+claudeMetadataTestUUID+`"}`)
	if err != nil {
		t.Fatal(err)
	}
	if metadata.Title != "优化 会话 标题 并保留上下文" || metadata.ProjectName != "Portico" || metadata.GitBranch != "main" {
		t.Fatalf("unexpected metadata: %+v", metadata)
	}
}

func TestClaudeMetadataReaderSkipsCommandOnlyMessage(t *testing.T) {
	root := t.TempDir()
	writeClaudeMetadataTestFile(t, root, "project", []string{
		claudeMetadataTestLine(t, map[string]any{"type": "user", "cwd": "/work/project", "message": map[string]any{"role": "user", "content": "<command-name>/review</command-name><command-args>all</command-args>"}}),
		claudeMetadataTestLine(t, map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": "检查这个改动"}}),
	})
	metadata, err := readClaudeMetadataForTest(&ClaudeMetadataReader{projectsDir: root}, claudeMetadataTestUUID)
	if err != nil || metadata.Title != "检查这个改动" || metadata.ProjectName != "project" {
		t.Fatalf("unexpected command fallback: metadata=%+v err=%v", metadata, err)
	}
}

func TestClaudeMetadataReaderReturnsLocationWithoutTitle(t *testing.T) {
	root := t.TempDir()
	writeClaudeMetadataTestFile(t, root, "project", []string{
		claudeMetadataTestLine(t, map[string]any{"type": "user", "cwd": "/work/Portico", "gitBranch": "main", "message": map[string]any{"role": "user", "content": "<system-reminder>only system</system-reminder>"}}),
	})
	metadata, err := readClaudeMetadataForTest(&ClaudeMetadataReader{projectsDir: root}, claudeMetadataTestUUID)
	if err != nil || metadata.Title != "" || metadata.ProjectName != "Portico" || metadata.GitBranch != "main" {
		t.Fatalf("unexpected empty-title metadata: metadata=%+v err=%v", metadata, err)
	}
}

func TestClaudeMetadataReaderCachesResultsAtReadBoundary(t *testing.T) {
	for _, tc := range []struct {
		name    string
		padding string
	}{
		{name: "bytes", padding: strings.Repeat(" ", claudeMetadataReadLimit)},
		{name: "lines", padding: strings.Repeat("{}\n", claudeMetadataLineLimit-2) + "{}"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			now := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
			reader := &ClaudeMetadataReader{projectsDir: root, now: func() time.Time { return now }}
			writeClaudeMetadataTestFile(t, root, "project", []string{
				`{"type":"summary","cwd":"/work/Portico","gitBranch":"main"}`,
				tc.padding,
				`{"type":"user","message":{"content":"beyond the limit"}}`,
			})
			first, err := readClaudeMetadataForTest(reader, claudeMetadataTestUUID)
			if err != nil || first.Title != "" || first.ProjectName != "Portico" || first.GitBranch != "main" {
				t.Fatalf("unexpected metadata at boundary: metadata=%+v err=%v", first, err)
			}

			writeClaudeMetadataTestFile(t, root, "project", []string{
				`{"type":"user","message":{"content":"rewritten transcript"}}`,
			})
			now = now.Add(claudeMetadataRetryTTL)
			cached, err := readClaudeMetadataForTest(reader, claudeMetadataTestUUID)
			if err != nil || cached != first {
				t.Fatalf("expected capped result to stay cached: metadata=%+v err=%v", cached, err)
			}
			now = now.Add(claudeMetadataCacheTTL - claudeMetadataRetryTTL)
			refreshed, err := readClaudeMetadataForTest(reader, claudeMetadataTestUUID)
			if err != nil || refreshed.Title != "rewritten transcript" {
				t.Fatalf("expected refresh after long TTL: metadata=%+v err=%v", refreshed, err)
			}
		})
	}
}

func TestClaudeMetadataReaderMatchesBatchByRawID(t *testing.T) {
	const otherUUID = "7d56def4-1d9c-4942-9c72-b70c29b50008"
	const missingUUID = "c6cc7826-a1b8-4f55-9062-21d2d187dbdd"
	root := t.TempDir()
	writeClaudeMetadataTestFile(t, root, "a-project", []string{`{"type":"user","message":{"content":"first match"}}`})
	writeClaudeMetadataTestFile(t, root, "b-project", []string{`{"type":"user","message":{"content":"duplicate UUID"}}`})
	otherPath := writeClaudeMetadataTestFile(t, root, "c-project", []string{`{"type":"user","message":{"content":"other session"}}`})
	if err := os.Rename(otherPath, filepath.Join(filepath.Dir(otherPath), otherUUID+".jsonl")); err != nil {
		t.Fatal(err)
	}

	rawID := `{"session_id":"` + claudeMetadataTestUUID + `"}`
	reader := &ClaudeMetadataReader{projectsDir: root}
	metadata, err := reader.ReadClaudeSessionMetadataBatch([]string{rawID, claudeMetadataTestUUID, otherUUID, missingUUID, "invalid"})
	if err != nil || metadata[rawID].Title != "first match" || metadata[claudeMetadataTestUUID] != metadata[rawID] ||
		metadata[otherUUID].Title != "other session" || metadata[missingUUID].Title != "" || metadata["invalid"].Title != "" {
		t.Fatalf("unexpected batch result: metadata=%+v err=%v", metadata, err)
	}
	if len(reader.cache) != 3 {
		t.Fatalf("expected one cache entry per valid UUID, got %d", len(reader.cache))
	}
}

func TestNormalizeClaudeTitleTruncatesByRune(t *testing.T) {
	exact := strings.Repeat("a", claudeMetadataTitleLimit)
	if got := normalizeClaudeTitle(exact); got != exact {
		t.Fatalf("title at the limit must stay unchanged: length=%d", len([]rune(got)))
	}

	long := strings.Repeat("界", claudeMetadataTitleLimit+20)
	got := normalizeClaudeTitle(long)
	if !utf8.ValidString(got) || len([]rune(got)) != claudeMetadataTitleLimit || !strings.HasSuffix(got, "…") {
		t.Fatalf("long title must be valid UTF-8 and truncated with an ellipsis: length=%d", len([]rune(got)))
	}
	want := strings.Repeat("界", claudeMetadataTitleLimit-1) + "…"
	if got != want {
		t.Fatalf("unexpected truncated title: got=%q want=%q", got, want)
	}
}

func TestClaudeMetadataReaderCachesCompleteMetadataUntilTTL(t *testing.T) {
	root := t.TempDir()
	now := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
	reader := &ClaudeMetadataReader{projectsDir: root, now: func() time.Time { return now }}
	writeClaudeMetadataTestFile(t, root, "project", []string{
		claudeMetadataTestLine(t, map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": "first title"}}),
	})
	first, err := readClaudeMetadataForTest(reader, claudeMetadataTestUUID)
	if err != nil || first.Title != "first title" {
		t.Fatalf("unexpected first read: metadata=%+v err=%v", first, err)
	}

	writeClaudeMetadataTestFile(t, root, "project", []string{
		claudeMetadataTestLine(t, map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": "updated title"}}),
	})
	cached, err := readClaudeMetadataForTest(reader, claudeMetadataTestUUID)
	if err != nil || cached.Title != "first title" {
		t.Fatalf("cache hit must skip the changed file: metadata=%+v err=%v", cached, err)
	}

	now = now.Add(claudeMetadataCacheTTL)
	refreshed, err := readClaudeMetadataForTest(reader, claudeMetadataTestUUID)
	if err != nil || refreshed.Title != "updated title" {
		t.Fatalf("expired cache must reread the file: metadata=%+v err=%v", refreshed, err)
	}
}

func TestClaudeMetadataReaderUsesShortRetryForMissingFile(t *testing.T) {
	root := t.TempDir()
	now := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
	reader := &ClaudeMetadataReader{projectsDir: root, now: func() time.Time { return now }}
	if metadata, err := readClaudeMetadataForTest(reader, claudeMetadataTestUUID); err != nil || metadata.Title != "" {
		t.Fatalf("unexpected missing-file result: metadata=%+v err=%v", metadata, err)
	}

	writeClaudeMetadataTestFile(t, root, "project", []string{
		claudeMetadataTestLine(t, map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": "available now"}}),
	})
	cached, err := readClaudeMetadataForTest(reader, claudeMetadataTestUUID)
	if err != nil || cached.Title != "" {
		t.Fatalf("negative cache must be used briefly: metadata=%+v err=%v", cached, err)
	}

	now = now.Add(claudeMetadataRetryTTL)
	retried, err := readClaudeMetadataForTest(reader, claudeMetadataTestUUID)
	if err != nil || retried.Title != "available now" {
		t.Fatalf("negative cache must expire quickly: metadata=%+v err=%v", retried, err)
	}
}

func TestClaudeMetadataReaderUsesShortRetryForIncompleteMetadata(t *testing.T) {
	root := t.TempDir()
	now := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
	reader := &ClaudeMetadataReader{projectsDir: root, now: func() time.Time { return now }}
	writeClaudeMetadataTestFile(t, root, "project", []string{
		claudeMetadataTestLine(t, map[string]any{"type": "summary", "summary": "not a prompt"}),
	})
	if metadata, err := readClaudeMetadataForTest(reader, claudeMetadataTestUUID); err != nil || metadata.Title != "" {
		t.Fatalf("unexpected incomplete result: metadata=%+v err=%v", metadata, err)
	}

	writeClaudeMetadataTestFile(t, root, "project", []string{
		claudeMetadataTestLine(t, map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": "completed title"}}),
	})
	now = now.Add(claudeMetadataRetryTTL)
	retried, err := readClaudeMetadataForTest(reader, claudeMetadataTestUUID)
	if err != nil || retried.Title != "completed title" {
		t.Fatalf("incomplete metadata must be retried quickly: metadata=%+v err=%v", retried, err)
	}
}

func TestClaudeMetadataReaderChecksIncompleteFileVersionBeforeReading(t *testing.T) {
	root := t.TempDir()
	now := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
	reader := &ClaudeMetadataReader{projectsDir: root, now: func() time.Time { return now }}
	const prompt = `{"type":"user","message":{"content":"new title"}}`
	path := writeClaudeMetadataTestFile(t, root, "project", []string{strings.Repeat(" ", len(prompt))})
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if metadata, err := readClaudeMetadataForTest(reader, claudeMetadataTestUUID); err != nil || metadata.Title != "" {
		t.Fatalf("unexpected initial result: metadata=%+v err=%v", metadata, err)
	}

	// 内容改变但大小、时间和文件标识相同，用于验证短 TTL 重试只检查文件属性。
	writeClaudeMetadataTestFile(t, root, "project", []string{prompt})
	if err := os.Chtimes(path, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	now = now.Add(claudeMetadataRetryTTL)
	if metadata, err := readClaudeMetadataForTest(reader, claudeMetadataTestUUID); err != nil || metadata.Title != "" {
		t.Fatalf("expected cached incomplete result: metadata=%+v err=%v", metadata, err)
	}

	changedTime := info.ModTime().Add(time.Minute)
	if err := os.Chtimes(path, changedTime, changedTime); err != nil {
		t.Fatal(err)
	}
	now = now.Add(claudeMetadataRetryTTL)
	if metadata, err := readClaudeMetadataForTest(reader, claudeMetadataTestUUID); err != nil || metadata.Title != "new title" {
		t.Fatalf("expected reread after modification: metadata=%+v err=%v", metadata, err)
	}
}

func TestClaudeMetadataReaderRediscoversMovedTranscript(t *testing.T) {
	root := t.TempDir()
	now := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
	reader := &ClaudeMetadataReader{projectsDir: root, now: func() time.Time { return now }}
	path := writeClaudeMetadataTestFile(t, root, "old-project", []string{`{"type":"summary"}`})
	if metadata, err := readClaudeMetadataForTest(reader, claudeMetadataTestUUID); err != nil || metadata.Title != "" {
		t.Fatalf("unexpected initial result: metadata=%+v err=%v", metadata, err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	writeClaudeMetadataTestFile(t, root, "new-project", []string{`{"type":"user","message":{"content":"new location"}}`})
	now = now.Add(claudeMetadataRetryTTL)
	if metadata, err := readClaudeMetadataForTest(reader, claudeMetadataTestUUID); err != nil || metadata.Title != "new location" {
		t.Fatalf("expected rediscovered transcript: metadata=%+v err=%v", metadata, err)
	}
}

func TestClaudeMetadataReaderConcurrentCacheAccess(t *testing.T) {
	root := t.TempDir()
	writeClaudeMetadataTestFile(t, root, "project", []string{
		claudeMetadataTestLine(t, map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": "shared title"}}),
	})
	reader := &ClaudeMetadataReader{projectsDir: root}

	const workers = 16
	var wg sync.WaitGroup
	failures := make(chan string, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 20; j++ {
				metadata, err := readClaudeMetadataForTest(reader, claudeMetadataTestUUID)
				if err != nil {
					failures <- err.Error()
					return
				}
				if metadata.Title != "shared title" {
					failures <- "concurrent read returned unexpected metadata"
					return
				}
			}
		}()
	}
	wg.Wait()
	close(failures)
	for failure := range failures {
		t.Error(failure)
	}
}

func TestClaudeMetadataReaderMissingAndInvalidIDFallBack(t *testing.T) {
	reader := &ClaudeMetadataReader{projectsDir: t.TempDir()}
	for _, id := range []string{claudeMetadataTestUUID, "not-a-uuid", "../../escape"} {
		metadata, err := readClaudeMetadataForTest(reader, id)
		if err != nil || metadata.Title != "" || metadata.ProjectName != "" || metadata.GitBranch != "" {
			t.Fatalf("expected empty fallback for %q: metadata=%+v err=%v", id, metadata, err)
		}
	}
}

func readClaudeMetadataForTest(reader *ClaudeMetadataReader, id string) (sessiondomain.SessionMetadata, error) {
	metadata, err := reader.ReadClaudeSessionMetadataBatch([]string{id})
	return metadata[id], err
}

func writeClaudeMetadataTestFile(t *testing.T, root, project string, lines []string) string {
	t.Helper()
	dir := filepath.Join(root, project)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, claudeMetadataTestUUID+".jsonl")
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func claudeMetadataTestLine(t *testing.T, value map[string]any) string {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}
