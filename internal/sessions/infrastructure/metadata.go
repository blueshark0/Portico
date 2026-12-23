package infrastructure

import (
	"path/filepath"
	"strings"
	"unicode/utf8"
)

const sessionTitleLimit = 160

func sessionProjectName(cwd string) string {
	cleaned := filepath.Clean(strings.TrimSpace(cwd))
	if cleaned == "." || cleaned == string(filepath.Separator) {
		return ""
	}
	return filepath.Base(cleaned)
}

func normalizeSessionTitle(text string) string {
	text = strings.Join(strings.Fields(text), " ")
	if utf8.RuneCountInString(text) <= sessionTitleLimit {
		return text
	}
	seen := 0
	for index := range text {
		if seen == sessionTitleLimit-1 {
			return text[:index] + "…"
		}
		seen++
	}
	return text
}
