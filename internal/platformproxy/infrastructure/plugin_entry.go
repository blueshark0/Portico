package infrastructure

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"

	"github.com/pelletier/go-toml/v2"
)

var ErrEntryConflict = errors.New("conflict")

// PluginEntry 的自定义服务名由调用方校验，独立网关无需插件绑定。
type PluginEntry struct {
	Home, Client, Name, Endpoint, Binding string
}

func (e PluginEntry) read() (string, []byte, error) {
	path := filepath.Join(e.Home, ".claude.json")
	initial := []byte("{}\n")
	if e.Client == "codex" {
		path = filepath.Join(e.Home, ".codex", "config.toml")
		initial = nil
		if fi, err := os.Lstat(filepath.Dir(path)); err == nil && !fi.IsDir() {
			return "", nil, ErrEntryConflict
		}
	} else if e.Client != "claude" {
		return "", nil, ErrEntryConflict
	}
	if fi, err := os.Lstat(path); err == nil && !fi.Mode().IsRegular() {
		return "", nil, ErrEntryConflict
	}
	b, _, err := readConfigFile(path, initial)
	return path, b, err
}
func (e PluginEntry) servers(b []byte) (map[string]any, error) {
	var doc map[string]any
	field := "mcp_servers"
	if e.Client == "claude" {
		field = "mcpServers"
		if validateJSONObject(b) != nil || json.Unmarshal(b, &doc) != nil {
			return nil, ErrEntryConflict
		}
	} else if toml.Unmarshal(b, &doc) != nil {
		return nil, ErrEntryConflict
	}
	v, ok := doc[field]
	if !ok {
		return nil, nil
	}
	servers, ok := v.(map[string]any)
	if !ok {
		return nil, ErrEntryConflict
	}
	return servers, nil
}

func (e PluginEntry) Names() ([]string, error) {
	_, b, err := e.read()
	if err != nil {
		return nil, err
	}
	servers, err := e.servers(b)
	return slices.Sorted(maps.Keys(servers)), err
}

func (e PluginEntry) digest(b []byte) (string, error) {
	servers, err := e.servers(b)
	if err != nil {
		return "", err
	}
	item, ok := servers[e.Name]
	if !ok {
		return "", nil
	}
	data, err := json.Marshal(item)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", sha256.Sum256(data)), nil
}
func (e PluginEntry) Digest() (string, error) {
	_, b, err := e.read()
	if err != nil {
		return "", err
	}
	return e.digest(b)
}
func (e PluginEntry) edit(data []byte, enable bool) ([]byte, error) {
	if e.Client == "claude" {
		headers := map[string]string{"Authorization": codexMcpAuthorization}
		if e.Binding != "" {
			headers["X-Portico-Binding"] = e.Binding
		}
		raw, err := json.Marshal(claudeMcpEntry{Type: "http", URL: e.Endpoint, Headers: headers})
		if err != nil {
			return nil, err
		}
		return applyJSONFieldEdits(data, []jsonFieldEdit{{Path: "mcpServers." + e.Name, Raw: string(raw), Present: enable}})
	}
	path := []string{"mcp_servers", e.Name}
	if !enable {
		return removeTOMLSubtree(data, path)
	}
	fields := []codexMcpField{
		{path: appendTOMLPath(path, "url"), raw: strconv.Quote(e.Endpoint)},
		{path: appendTOMLPath(path, "http_headers", "Authorization"), raw: strconv.Quote(codexMcpAuthorization)},
	}
	if e.Binding != "" {
		fields = append(fields, codexMcpField{path: appendTOMLPath(path, "http_headers", "X-Portico-Binding"), raw: strconv.Quote(e.Binding)})
	}
	var err error
	for _, f := range fields {
		data, err = applyTOMLFieldEdit(data, f.path, f.raw, true)
		if err != nil {
			return nil, err
		}
	}
	return data, nil
}

// Commit 写入前复核整个文件，因为单条回执无法发现其他配置项的变动。
func (e PluginEntry) Commit(owned string, enable bool, save func(string) error) error {
	path, before, err := e.read()
	if err != nil {
		return err
	}
	current, err := e.digest(before)
	if err != nil {
		return err
	}
	if current != "" && owned != current {
		return ErrEntryConflict
	}
	if (current != "") == enable {
		return save(current)
	}
	after, err := e.edit(before, enable)
	if err != nil {
		return err
	}
	next, err := e.digest(after)
	if err != nil || (next != "") != enable {
		return ErrEntryConflict
	}
	_, check, err := e.read()
	if err != nil || !bytes.Equal(check, before) {
		return ErrEntryConflict
	}
	if err = writeConfigFileIfChanged(path, before, after); err != nil {
		return err
	}
	actual, err := e.Digest()
	if err != nil {
		return err
	}
	if actual != next {
		return ErrEntryConflict
	}
	if err = save(next); err != nil {
		if _, b, re := e.read(); re == nil && bytes.Equal(b, after) {
			err = errors.Join(err, writeConfigFileIfChanged(path, after, before))
		}
	}
	return err
}

// MatchesGateway 只核对接入状态，不凭同名键认领外部条目。
func (e PluginEntry) MatchesGateway() (bool, error) {
	_, before, err := e.read()
	if err != nil {
		return false, err
	}
	cur, err := e.digest(before)
	if err != nil || cur == "" {
		return false, err
	}
	expected, err := e.ExpectedDigest()
	return cur == expected, err
}

// ExpectedDigest 用写入时的同一模板重算回执，不访问客户端文件。
func (e PluginEntry) ExpectedDigest() (string, error) {
	var empty []byte
	if e.Client == "claude" {
		empty = []byte("{}")
	}
	raw, err := e.edit(empty, true)
	if err != nil {
		return "", err
	}
	return e.digest(raw)
}
