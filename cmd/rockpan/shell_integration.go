package main

import (
	"fmt"
	"path/filepath"
	"strings"
)

func formatShellUploadCommand(exePath string) string {
	cleaned := strings.TrimSpace(exePath)
	if cleaned == "" {
		return ""
	}
	return fmt.Sprintf(`"%s" --upload "%%1"`, filepath.Clean(cleaned))
}

func matchesShellUploadCommand(regVal, exePath string) bool {
	if !strings.Contains(strings.ToLower(regVal), "--upload") {
		return false
	}
	got := normalizeComparablePath(extractCommandExePath(regVal))
	want := normalizeComparablePath(exePath)
	return got != "" && want != "" && got == want
}
