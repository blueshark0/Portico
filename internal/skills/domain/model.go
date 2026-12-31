package domain

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
)

type Clients struct {
	Claude bool `json:"claude"`
	Codex  bool `json:"codex"`
}

func (c Clients) Has(name string) bool {
	return (name == "claude" && c.Claude) || (name == "codex" && c.Codex)
}

func (c Clients) Any() bool { return c.Claude || c.Codex }

type Skill struct {
	Name        string   `json:"name"`
	Title       string   `json:"title"`
	Description string   `json:"description"`
	Plugin      string   `json:"plugin"`
	Version     string   `json:"version"`
	Digest      string   `json:"digest"`
	Files       []string `json:"files"`
	Supported   Clients  `json:"supported"`
	Clients     Clients  `json:"clients"`
	Follow      bool     `json:"follow"`
}

type Source struct {
	ID        string   `json:"id"`
	Kind      string   `json:"kind"`
	Location  string   `json:"location"`
	Subdir    string   `json:"subdir"`
	Remote    string   `json:"remote"`
	Branch    string   `json:"branch"`
	Revision  string   `json:"revision"`
	Markets   []string `json:"markets"`
	Skills    []Skill  `json:"skills"`
	Daily     bool     `json:"daily"`
	Checked   int64    `json:"checked"`
	Available bool     `json:"available"`
	Problem   string   `json:"problem"`
}

type Instructions struct {
	Text    string  `json:"text"`
	Clients Clients `json:"clients"`
}

type Catalog struct {
	Sources      []Source          `json:"sources"`
	Instructions Instructions      `json:"instructions"`
	Backups      []string          `json:"backups"`
	Synced       map[string]string `json:"synced"`
	Issues       map[string]string `json:"issues"`
}

type MarketplaceEntry struct {
	Name   string `json:"name"`
	Subdir string `json:"subdir"`
}

type Input struct {
	Kind     string `json:"kind"`
	Location string `json:"location"`
	Branch   string `json:"branch"`
	Subdir   string `json:"subdir"`
	Daily    bool   `json:"daily"`
}

type Draft struct {
	ID          string  `json:"id"`
	Name        string  `json:"name"`
	Title       string  `json:"title"`
	Description string  `json:"description"`
	Body        string  `json:"body"`
	Template    string  `json:"template"`
	Clients     Clients `json:"clients"`
	Follow      bool    `json:"follow"`
}

type Preview struct {
	Token       string `json:"token"`
	Source      Source `json:"source"`
	Diff        string `json:"diff"`
	FastForward bool   `json:"fastForward"`
	Changed     bool   `json:"changed"`
}

type File struct {
	Data       []byte
	Executable bool
}

type Bundle map[string]File

func (b Bundle) Digest() string {
	// encoding/json 对 map 键排序，同时覆盖文件内容和可执行位。
	raw, _ := json.Marshal(b)
	return fmt.Sprintf("%x", sha256.Sum256(raw))
}

type Snapshot struct {
	Source  Source
	Bundles map[string]Bundle
	Head    string
}

type State struct {
	Sources      []Source
	Instructions Instructions
	Previous     map[string]Source
	Bundles      map[string]Bundle
	Installed    map[string]string
}

var slug = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`)

func ValidName(s string) bool {
	return slug.MatchString(s) && !strings.HasSuffix(s, ".") && !strings.EqualFold(s, "synced")
}
