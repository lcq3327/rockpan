package main

import (
	"fmt"
	"path/filepath"
	"strings"
)

func formatAutoStartCommand(exePath string) string {
	cleaned := strings.TrimSpace(exePath)
	if cleaned == "" {
		return ""
	}
	return fmt.Sprintf(`"%s" --minimized`, filepath.Clean(cleaned))
}

func extractCommandExePath(cmdLine string) string {
	s := strings.TrimSpace(cmdLine)
	if s == "" {
		return ""
	}
	if strings.HasPrefix(s, `"`) {
		rest := s[1:]
		if idx := strings.IndexByte(rest, '"'); idx >= 0 {
			return strings.TrimSpace(rest[:idx])
		}
		return strings.TrimSpace(rest)
	}
	if idx := strings.IndexAny(s, " \t"); idx >= 0 {
		return strings.TrimSpace(s[:idx])
	}
	return s
}

func normalizeComparablePath(p string) string {
	s := strings.Trim(strings.TrimSpace(p), `"`)
	if s == "" {
		return ""
	}
	s = strings.ReplaceAll(s, `\`, "/")
	s = strings.TrimRight(s, "/")
	return strings.ToLower(s)
}

func matchesAutoStartCommand(regVal, exePath string) bool {
	got := normalizeComparablePath(extractCommandExePath(regVal))
	want := normalizeComparablePath(exePath)
	return got != "" && want != "" && got == want
}
