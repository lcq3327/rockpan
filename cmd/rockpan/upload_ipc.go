package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const defaultUploadIPCMaxAge = 10 * time.Minute

type pendingUploadPayload struct {
	Paths     []string `json:"paths"`
	CreatedAt int64    `json:"created_at"`
}

func ipcInboxDir(dataDir string) string {
	return filepath.Join(strings.TrimSpace(dataDir), "ipc_inbox")
}

// enqueuePendingUploadPaths 将资源管理器右键传入的路径写入私有 ipc_inbox 供单实例主窗口消费。
func enqueuePendingUploadPaths(dataDir string, paths []string) error {
	cleaned := make([]string, 0, len(paths))
	seen := make(map[string]bool, len(paths))
	for _, raw := range paths {
		p := strings.TrimSpace(raw)
		if p == "" || seen[p] {
			continue
		}
		seen[p] = true
		cleaned = append(cleaned, p)
	}
	if len(cleaned) == 0 || strings.TrimSpace(dataDir) == "" {
		return nil
	}
	dir := ipcInboxDir(dataDir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	data, err := json.Marshal(pendingUploadPayload{
		Paths:     cleaned,
		CreatedAt: time.Now().Unix(),
	})
	if err != nil {
		return err
	}
	name := fmt.Sprintf("upload-%d-%d.json", time.Now().UnixNano(), os.Getpid())
	target := filepath.Join(dir, name)
	tmp := target + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, target); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// drainPendingUploadPaths 原子读取并清理 ipc_inbox 内未过期的待上传路径（按文件顺序去重）。
func drainPendingUploadPaths(dataDir string, maxAge time.Duration) []string {
	if strings.TrimSpace(dataDir) == "" {
		return nil
	}
	if maxAge <= 0 {
		maxAge = defaultUploadIPCMaxAge
	}
	dir := ipcInboxDir(dataDir)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	names := make([]string, 0, len(entries))
	for _, ent := range entries {
		if ent.IsDir() {
			continue
		}
		n := ent.Name()
		if strings.HasPrefix(n, "upload-") && strings.HasSuffix(n, ".json") {
			names = append(names, n)
		}
	}
	sort.Strings(names)

	cutoff := time.Now().Add(-maxAge).Unix()
	out := make([]string, 0)
	seen := make(map[string]bool)
	for _, n := range names {
		full := filepath.Join(dir, n)
		raw, rErr := os.ReadFile(full)
		_ = os.Remove(full)
		if rErr != nil {
			continue
		}
		var payload pendingUploadPayload
		if err := json.Unmarshal(raw, &payload); err != nil {
			continue
		}
		if payload.CreatedAt > 0 && payload.CreatedAt < cutoff {
			continue
		}
		for _, p := range payload.Paths {
			clean := strings.TrimSpace(p)
			if clean == "" || seen[clean] {
				continue
			}
			seen[clean] = true
			out = append(out, clean)
		}
	}
	return out
}
