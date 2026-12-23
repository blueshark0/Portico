package infrastructure

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"portico/internal/shared/storage"
)

func newCodexState(t *testing.T, dir, filename string) *sql.DB {
	t.Helper()
	path := filepath.Join(dir, filename)
	db, err := sql.Open("sqlite", storage.SQLiteDSN(path))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(`CREATE TABLE threads (
		id TEXT PRIMARY KEY, name TEXT, title TEXT, cwd TEXT, git_branch TEXT)`); err != nil {
		t.Fatal(err)
	}
	return db
}

func TestCodexMetadataUsesLatestVersionAndRefreshes(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CODEX_HOME", dir)
	newCodexState(t, dir, "state_9.sqlite")
	db := newCodexState(t, dir, "state_10.sqlite")
	for _, name := range []string{"state_11.sqlite.backup", "state_12.sqlite-wal", "state_invalid.sqlite"} {
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Exec(`INSERT INTO threads VALUES
		('named', '  自定义  标题 ', '原始问题', ?, ' main '),
		('first', char(9), '  第一行' || char(10) || '第二行 ', NULL, NULL),
		('long', NULL, ?, NULL, NULL),
		('other', '其他会话', NULL, NULL, NULL)`,
		filepath.Join(dir, "Portico"), strings.Repeat("界", 200)); err != nil {
		t.Fatal(err)
	}
	// 状态库正常时，未命中也不扫描索引文件。
	if err := os.WriteFile(filepath.Join(dir, "session_index.jsonl"), []byte(`{"id":"absent","thread_name":"旧标题"}`), 0600); err != nil {
		t.Fatal(err)
	}
	got, err := ReadCodexSessionMetadataBatch([]string{"named", "named", "first", "long", "absent", "", "x') OR 1=1 --"})
	if err != nil || len(got) != 3 {
		t.Fatalf("got=%+v err=%v", got, err)
	}
	if m := got["named"]; m.Title != "自定义 标题" || m.ProjectName != "Portico" || m.GitBranch != "main" {
		t.Fatalf("named metadata: %+v", m)
	}
	if m := got["first"]; m.Title != "第一行 第二行" || m.ProjectName != "" || m.GitBranch != "" {
		t.Fatalf("first message: %+v", m)
	}
	if got["long"].Title != strings.Repeat("界", sessionTitleLimit-1)+"…" {
		t.Fatalf("long title: %q", got["long"].Title)
	}

	if _, err := db.Exec("UPDATE threads SET name = '新标题' WHERE id = 'named'"); err != nil {
		t.Fatal(err)
	}
	got, err = ReadCodexSessionMetadataBatch([]string{"named"})
	if err != nil || got["named"].Title != "新标题" {
		t.Fatalf("rename not visible: %+v err=%v", got, err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	// 最后一个连接关闭后，SQLite 会清理普通 WAL 数据库的共享内存文件。
	if _, err := os.Stat(filepath.Join(dir, "state_10.sqlite-shm")); !os.IsNotExist(err) {
		t.Fatalf("shared memory still open after read: %v", err)
	}
}

func TestCodexMetadataLegacySchemaAndMultipleBatches(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CODEX_HOME", dir)
	db := newCodexState(t, dir, "state_5.sqlite")
	if _, err := db.Exec(`ALTER TABLE threads DROP COLUMN name;
		INSERT INTO threads VALUES ('0', '第一批', NULL, NULL), (?, '第二批', NULL, 'main')`, fmt.Sprint(codexMetadataBatchSize)); err != nil {
		t.Fatal(err)
	}
	ids := make([]string, codexMetadataBatchSize+1)
	for i := range ids {
		ids[i] = fmt.Sprint(i)
	}
	got, err := ReadCodexSessionMetadataBatch(ids)
	if err != nil || len(got) != 2 || got["0"].Title != "第一批" || got[ids[len(ids)-1]].Title != "第二批" {
		t.Fatalf("got=%+v err=%v", got, err)
	}
}

func TestCodexMetadataFallsBackToLatestIndexName(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("CODEX_HOME", "")
	dir := filepath.Join(home, ".codex")
	if got, err := ReadCodexSessionMetadataBatch([]string{"one"}); err != nil || len(got) != 0 {
		t.Fatalf("missing home: got=%+v err=%v", got, err)
	}
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	data := `{"id":"one","thread_name":"旧标题"}
bad line
{"id":"other","thread_name":"其他会话"}
{"id":"one","thread_name":" 新\n标题 "}
{"id":"one",`
	if err := os.WriteFile(filepath.Join(dir, "session_index.jsonl"), []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	got, err := ReadCodexSessionMetadataBatch([]string{"one"})
	if err != nil || len(got) != 1 || got["one"].Title != "新 标题" {
		t.Fatalf("index fallback: got=%+v err=%v", got, err)
	}
	if err := os.WriteFile(filepath.Join(dir, "state_5.sqlite"), []byte("invalid database"), 0600); err != nil {
		t.Fatal(err)
	}
	if got, err := ReadCodexSessionMetadataBatch([]string{""}); err != nil || len(got) != 0 {
		t.Fatalf("empty IDs must skip reads: got=%+v err=%v", got, err)
	}
	got, err = ReadCodexSessionMetadataBatch([]string{"one"})
	if err == nil || got["one"].Title != "新 标题" {
		t.Fatalf("invalid state: got=%+v err=%v", got, err)
	}
}

func TestCodexMetadataBusyDatabaseFallsBackPromptly(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CODEX_HOME", dir)
	db := newCodexState(t, dir, "state_5.sqlite")
	// 切换到回滚日志模式，在临时库模拟阻塞读取的独占锁。
	if _, err := db.Exec("PRAGMA journal_mode=DELETE; BEGIN EXCLUSIVE"); err != nil {
		t.Fatal(err)
	}
	defer db.Exec("ROLLBACK")
	if err := os.WriteFile(filepath.Join(dir, "session_index.jsonl"), []byte(`{"id":"one","thread_name":"索引标题"}`), 0600); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	got, err := ReadCodexSessionMetadataBatch([]string{"one"})
	if err == nil || got["one"].Title != "索引标题" || time.Since(start) > time.Second {
		t.Fatalf("busy fallback: got=%+v elapsed=%v err=%v", got, time.Since(start), err)
	}
}
