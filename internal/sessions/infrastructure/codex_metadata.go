package infrastructure

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	sessiondomain "portico/internal/sessions/domain"
	"portico/internal/shared/storage"
)

const (
	codexMetadataBatchSize   = 500
	codexMetadataBusyTimeout = 20 * time.Millisecond
	codexIndexReadLimit      = 4 << 20
)

var codexStateFile = regexp.MustCompile(`^state_([0-9]+)\.sqlite$`)

// ReadCodexSessionMetadataBatch 只为当前列表读取本地展示信息，不保留连接或缓存。
func ReadCodexSessionMetadataBatch(sessionIDs []string) (map[string]sessiondomain.SessionMetadata, error) {
	wanted := make(map[string]bool, len(sessionIDs))
	ids := make([]any, 0, len(sessionIDs))
	for _, id := range sessionIDs {
		if id != "" && !wanted[id] {
			wanted[id] = true
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return nil, nil
	}

	home := os.Getenv("CODEX_HOME")
	if home == "" {
		userHome, err := os.UserHomeDir()
		if err != nil {
			return nil, err
		}
		home = filepath.Join(userHome, ".codex")
	}
	result := make(map[string]sessiondomain.SessionMetadata, len(ids))
	path, err := codexStatePath(home)
	if err == nil && path != "" {
		err = readCodexThreads(path, ids, result)
		if err == nil {
			return result, nil
		}
	}
	// 仅在状态库不存在或不可读时回退。单个 ID 未命中不额外扫描索引。
	indexErr := readCodexIndex(filepath.Join(home, "session_index.jsonl"), wanted, result)
	return result, errors.Join(err, indexErr)
}

// 版本号按数值比较，排除备份、WAL 和共享内存文件。
func codexStatePath(home string) (string, error) {
	entries, err := os.ReadDir(home)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	var path string
	latest := -1
	for _, entry := range entries {
		match := codexStateFile.FindStringSubmatch(entry.Name())
		if entry.IsDir() || match == nil {
			continue
		}
		if version, err := strconv.Atoi(match[1]); err == nil && version > latest {
			path, latest = filepath.Join(home, entry.Name()), version
		}
	}
	return path, nil
}

func readCodexThreads(path string, ids []any, result map[string]sessiondomain.SessionMetadata) error {
	db, err := sql.Open("sqlite", storage.SQLiteReadOnlyDSNWithBusyTimeout(path, codexMetadataBusyTimeout))
	if err != nil {
		return err
	}
	defer db.Close()

	for len(ids) > 0 {
		n := min(len(ids), codexMetadataBatchSize)
		if err := queryCodexThreads(db, ids[:n], result); err != nil {
			return err
		}
		ids = ids[n:]
	}
	return nil
}

func queryCodexThreads(db *sql.DB, ids []any, result map[string]sessiondomain.SessionMetadata) error {
	placeholders := strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")
	query := func(name string) (*sql.Rows, error) {
		return db.Query(`SELECT id, COALESCE(NULLIF(TRIM(`+name+`, char(9,10,13,32)), ''), title, ''),
			COALESCE(cwd, ''), COALESCE(git_branch, '')
			FROM threads WHERE id IN (`+placeholders+`)`, ids...)
	}
	rows, err := query("name")
	// 旧版状态库没有独立的 name 列，仍可使用首条消息和项目路径。
	if err != nil && strings.Contains(err.Error(), "no such column: name") {
		rows, err = query("NULL")
	}
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id, title, cwd, branch string
		if err := rows.Scan(&id, &title, &cwd, &branch); err != nil {
			return err
		}
		result[id] = sessiondomain.SessionMetadata{
			Title:       normalizeSessionTitle(title),
			ProjectName: sessionProjectName(cwd),
			GitBranch:   strings.TrimSpace(branch),
		}
	}
	return rows.Err()
}

func readCodexIndex(path string, wanted map[string]bool, result map[string]sessiondomain.SessionMetadata) error {
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer f.Close()
	// 改名会追加记录。只读取尾部，忽略不完整的行，同一 ID 以最后一次命名为准。
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if _, err := f.Seek(max(0, info.Size()-codexIndexReadLimit), io.SeekStart); err != nil {
		return err
	}
	data, err := io.ReadAll(io.LimitReader(f, codexIndexReadLimit))
	if err != nil {
		return err
	}
	for line := range bytes.Lines(data) {
		var entry struct {
			ID   string `json:"id"`
			Name string `json:"thread_name"`
		}
		if json.Unmarshal(line, &entry) != nil || !wanted[entry.ID] {
			continue
		}
		if title := normalizeSessionTitle(entry.Name); title != "" {
			result[entry.ID] = sessiondomain.SessionMetadata{Title: title}
		}
	}
	return nil
}
