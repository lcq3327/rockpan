package main

import (
	"crypto/sha256"
	"encoding/hex"
	"path"
	"strings"
)

func singleInstanceKeys(dataDir string) (mutexName, trayWindowTitle string) {
	cleaned := strings.TrimSpace(dataDir)
	if cleaned != "" {
		cleaned = strings.ReplaceAll(cleaned, `\`, "/")
		cleaned = path.Clean(cleaned)
	}
	normalized := strings.ToLower(cleaned)
	sum := sha256.Sum256([]byte(normalized))
	hash16 := hex.EncodeToString(sum[:8])
	return `Local\RockPanDesktopInstance_` + hash16, "RockPanTray_" + hash16
}
