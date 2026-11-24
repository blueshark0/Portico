package infrastructure

import (
	"bufio"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	sessiondomain "portico/internal/sessions/domain"
)

const (
	claudeSessionMarker      = "_session_"
	claudeMetadataReadLimit  = 512 * 1024
	claudeMetadataLineLimit  = 200
	claudeMetadataTitleLimit = 160
	claudeMetadataCacheLimit = 1000
	claudeMetadataCacheTTL   = 5 * time.Minute
	claudeMetadataRetryTTL   = 5 * time.Second
)

var (
	claudeSessionUUIDPattern = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
	claudeIgnoredTextBlocks  = []*regexp.Regexp{
		regexp.MustCompile(`(?s)<system-reminder\b[^>]*>.*?</system-reminder>`),
		regexp.MustCompile(`(?s)<local-command-stdout\b[^>]*>.*?</local-command-stdout>`),
		regexp.MustCompile(`(?s)<local-command-stderr\b[^>]*>.*?</local-command-stderr>`),
		regexp.MustCompile(`(?s)<command-name\b[^>]*>.*?</command-name>`),
		regexp.MustCompile(`(?s)<command-message\b[^>]*>.*?</command-message>`),
		regexp.MustCompile(`(?s)<command-args\b[^>]*>.*?</command-args>`),
	}
)

// ClaudeMetadataReader 只读取 Claude Code 会话文件的开头，标题不参与路由。
type ClaudeMetadataReader struct {
	projectsDir string

	refreshMu sync.Mutex
	cacheMu   sync.Mutex
	cache     map[string]claudeMetadataCacheEntry
	now       func() time.Time
}

type claudeMetadataCacheEntry struct {
	metadata       sessiondomain.SessionMetadata
	path           string
	incompleteFile os.FileInfo // 读到文件末尾，后续追加仍可能补上标题。
	expiresAt      time.Time
}

func NewClaudeMetadataReader() *ClaudeMetadataReader {
	home, err := os.UserHomeDir()
	if err != nil {
		return &ClaudeMetadataReader{}
	}
	return &ClaudeMetadataReader{projectsDir: filepath.Join(home, ".claude", "projects")}
}

// ReadClaudeSessionMetadataBatch 按原始会话 ID 返回展示信息，同一 UUID 只读取一次。
// 个别文件读取失败时，仍返回其余会话的结果。
func (r *ClaudeMetadataReader) ReadClaudeSessionMetadataBatch(rawSessionIDs []string) (map[string]sessiondomain.SessionMetadata, error) {
	if r == nil || r.projectsDir == "" || len(rawSessionIDs) == 0 {
		return nil, nil
	}
	uuidsByRawID := make(map[string]string, len(rawSessionIDs))
	entries := make(map[string]claudeMetadataCacheEntry, len(rawSessionIDs))
	for _, rawID := range rawSessionIDs {
		if uuid, ok := parseClaudeSessionUUID(rawID); ok {
			uuidsByRawID[rawID] = uuid
			entries[uuid] = claudeMetadataCacheEntry{}
		}
	}
	if len(entries) == 0 {
		return nil, nil
	}

	var err error
	if r.loadCachedMetadata(entries, r.currentTime()) {
		err = r.refreshMetadata(entries)
	}
	metadataByRawID := make(map[string]sessiondomain.SessionMetadata, len(uuidsByRawID))
	for rawID, uuid := range uuidsByRawID {
		metadataByRawID[rawID] = entries[uuid].metadata
	}
	return metadataByRawID, err
}

func (r *ClaudeMetadataReader) loadCachedMetadata(entries map[string]claudeMetadataCacheEntry, now time.Time) bool {
	r.cacheMu.Lock()
	defer r.cacheMu.Unlock()
	needsRefresh := false
	for uuid := range entries {
		entry := r.cache[uuid]
		entries[uuid] = entry
		if !now.Before(entry.expiresAt) {
			needsRefresh = true
		}
	}
	return needsRefresh
}

func (r *ClaudeMetadataReader) refreshMetadata(entries map[string]claudeMetadataCacheEntry) error {
	// 重叠的列表查询复用先完成的刷新。纯缓存命中无需等待磁盘 I/O。
	r.refreshMu.Lock()
	defer r.refreshMu.Unlock()
	now := r.currentTime()
	if !r.loadCachedMetadata(entries, now) {
		return nil
	}

	var readErrors []error
	unresolved := make(map[string]struct{})
	for uuid, entry := range entries {
		if now.Before(entry.expiresAt) {
			continue
		}
		entries[uuid] = claudeMetadataCacheEntry{}
		if entry.path == "" {
			unresolved[uuid] = struct{}{}
			continue
		}
		refreshed, err := entry.refreshFile()
		switch {
		case os.IsNotExist(err):
			unresolved[uuid] = struct{}{}
		case err != nil:
			readErrors = append(readErrors, err)
		default:
			entries[uuid] = r.storeMetadata(uuid, refreshed)
		}
	}

	if len(unresolved) > 0 {
		paths, err := findClaudeMetadataPaths(r.projectsDir, unresolved)
		if err != nil {
			return errors.Join(append(readErrors, err)...)
		}
		for uuid := range unresolved {
			var entry claudeMetadataCacheEntry
			if path := paths[uuid]; path != "" {
				entry, err = readClaudeMetadataFile(path)
				if err != nil && !os.IsNotExist(err) {
					readErrors = append(readErrors, err)
					continue
				}
			}
			entries[uuid] = r.storeMetadata(uuid, entry)
		}
	}
	return errors.Join(readErrors...)
}

func findClaudeMetadataPaths(projectsDir string, unresolved map[string]struct{}) (map[string]string, error) {
	projects, err := os.ReadDir(projectsDir)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}

	// 项目目录按名称排序，重复 UUID 仍采用路径排序靠前的文件。
	paths := make(map[string]string, len(unresolved))
	for _, project := range projects {
		if !project.IsDir() && project.Type()&os.ModeSymlink == 0 {
			continue
		}
		dir := filepath.Join(projectsDir, project.Name())
		transcripts, _ := os.ReadDir(dir)
		for _, transcript := range transcripts {
			uuid, ok := strings.CutSuffix(transcript.Name(), ".jsonl")
			if _, wanted := unresolved[uuid]; !ok || !wanted || transcript.IsDir() || paths[uuid] != "" {
				continue
			}
			paths[uuid] = filepath.Join(dir, transcript.Name())
			if len(paths) == len(unresolved) {
				return paths, nil
			}
		}
	}
	return paths, nil
}

func (entry claudeMetadataCacheEntry) refreshFile() (claudeMetadataCacheEntry, error) {
	if previous := entry.incompleteFile; previous != nil {
		info, err := os.Stat(entry.path)
		if err != nil {
			return claudeMetadataCacheEntry{}, err
		}
		if info.Size() == previous.Size() && info.ModTime().Equal(previous.ModTime()) && os.SameFile(previous, info) {
			return entry, nil
		}
	}
	return readClaudeMetadataFile(entry.path)
}

func (r *ClaudeMetadataReader) currentTime() time.Time {
	if r.now != nil {
		return r.now()
	}
	return time.Now()
}

func (r *ClaudeMetadataReader) storeMetadata(sessionUUID string, entry claudeMetadataCacheEntry) claudeMetadataCacheEntry {
	now := r.currentTime()
	ttl := claudeMetadataCacheTTL
	if entry.path == "" || entry.incompleteFile != nil {
		ttl = claudeMetadataRetryTTL
	}
	entry.expiresAt = now.Add(ttl)
	r.cacheMu.Lock()
	defer r.cacheMu.Unlock()
	if r.cache == nil {
		r.cache = make(map[string]claudeMetadataCacheEntry)
	}
	if _, exists := r.cache[sessionUUID]; !exists && len(r.cache) >= claudeMetadataCacheLimit {
		for key, entry := range r.cache {
			if !now.Before(entry.expiresAt) {
				delete(r.cache, key)
			}
		}
	}
	if _, exists := r.cache[sessionUUID]; !exists && len(r.cache) >= claudeMetadataCacheLimit {
		// 缓存有硬上限；没有过期项时淘汰最早过期的一项。
		oldestKey := ""
		var oldestExpiry time.Time
		for key, entry := range r.cache {
			if oldestKey == "" || entry.expiresAt.Before(oldestExpiry) {
				oldestKey = key
				oldestExpiry = entry.expiresAt
			}
		}
		if oldestKey != "" {
			delete(r.cache, oldestKey)
		}
	}
	r.cache[sessionUUID] = entry
	return entry
}

// 与前端 displaySessionId 保持一致：新版是 JSON，旧版在末尾携带 _session_。
func parseClaudeSessionUUID(rawSessionID string) (string, bool) {
	trimmed := strings.TrimSpace(rawSessionID)
	candidate := ""
	if strings.HasPrefix(trimmed, "{") {
		var metadata struct {
			SessionID string `json:"session_id"`
		}
		if json.Unmarshal([]byte(trimmed), &metadata) == nil {
			candidate = metadata.SessionID
		}
	}
	if candidate == "" {
		if marker := strings.LastIndex(trimmed, claudeSessionMarker); marker >= 0 {
			candidate = trimmed[marker+len(claudeSessionMarker):]
		} else {
			candidate = trimmed
		}
	}
	candidate = strings.TrimSpace(candidate)
	if !claudeSessionUUIDPattern.MatchString(candidate) {
		return "", false
	}
	return strings.ToLower(candidate), true
}

type claudeTranscriptEntry struct {
	Type        string `json:"type"`
	IsMeta      bool   `json:"isMeta"`
	IsSidechain bool   `json:"isSidechain"`
	Cwd         string `json:"cwd"`
	GitBranch   string `json:"gitBranch"`
	Message     struct {
		Role    string          `json:"role"`
		Content json.RawMessage `json:"content"`
	} `json:"message"`
}

func readClaudeMetadataFile(path string) (claudeMetadataCacheEntry, error) {
	file, err := os.Open(path)
	if err != nil {
		return claudeMetadataCacheEntry{}, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return claudeMetadataCacheEntry{}, err
	}

	result := claudeMetadataCacheEntry{path: path}
	limited := &io.LimitedReader{R: file, N: claudeMetadataReadLimit}
	reader := bufio.NewReader(limited)
	for lineNumber := 0; lineNumber < claudeMetadataLineLimit; lineNumber++ {
		line, readErr := reader.ReadBytes('\n')
		if len(line) > 0 {
			var entry claudeTranscriptEntry
			if json.Unmarshal(line, &entry) == nil {
				applyClaudeLocation(&result.metadata, entry)
				if entry.Type == "user" && !entry.IsMeta && !entry.IsSidechain &&
					(entry.Message.Role == "" || entry.Message.Role == "user") {
					if title := normalizeClaudeTitle(claudeUserText(entry.Message.Content)); title != "" {
						result.metadata.Title = title
						return result, nil
					}
				}
			}
		}
		if readErr == io.EOF {
			if limited.N > 0 {
				result.incompleteFile = info
			}
			return result, nil
		}
		if readErr != nil {
			return claudeMetadataCacheEntry{}, readErr
		}
	}
	return result, nil
}

func applyClaudeLocation(metadata *sessiondomain.SessionMetadata, entry claudeTranscriptEntry) {
	if entry.Cwd != "" {
		metadata.ProjectName = claudeProjectName(entry.Cwd)
	}
	if entry.GitBranch != "" {
		metadata.GitBranch = strings.TrimSpace(entry.GitBranch)
	}
}

func claudeProjectName(cwd string) string {
	cleaned := filepath.Clean(strings.TrimSpace(cwd))
	if cleaned == "." || cleaned == string(filepath.Separator) {
		return ""
	}
	return filepath.Base(cleaned)
}

func claudeUserText(content json.RawMessage) string {
	if len(content) == 0 {
		return ""
	}
	var plain string
	if json.Unmarshal(content, &plain) == nil {
		return plain
	}
	var blocks []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(content, &blocks) != nil {
		return ""
	}
	parts := make([]string, 0, len(blocks))
	for _, block := range blocks {
		if block.Type == "text" && block.Text != "" {
			parts = append(parts, block.Text)
		}
	}
	return strings.Join(parts, "\n")
}

func normalizeClaudeTitle(text string) string {
	for _, pattern := range claudeIgnoredTextBlocks {
		text = pattern.ReplaceAllString(text, "")
	}
	return truncateClaudeTitle(strings.Join(strings.Fields(text), " "))
}

func truncateClaudeTitle(text string) string {
	if utf8.RuneCountInString(text) <= claudeMetadataTitleLimit {
		return text
	}
	seen := 0
	for index := range text {
		if seen == claudeMetadataTitleLimit-1 {
			return text[:index] + "…"
		}
		seen++
	}
	return text
}
