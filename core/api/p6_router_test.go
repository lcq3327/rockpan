package api

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/lcq3327/rockpan/core/vfs"
)

func TestP6RouterContractImplementedAuthLockAndExistingRoutes(t *testing.T) {
	srv, _, v := newS803TestServer(t, func(cfg *Config) {
		cfg.VFS = vfs.New(vfs.Config{StagingDir: t.TempDir()})
	})

	// 1. 验证原 P6 冻结路由均已摘除 501 桩并按真实实现分发（P6-01～P6-03 全部就位）
	listEndpoints := []struct {
		path    string
		wantKey string
	}{
		{"/api/sync-pairs", "pairs"},
		{"/api/offline-cache", "items"},
		{"/api/mobile/photo-backup", "config"},
		{"/api/console/status", "api_addr"},
		{"/api/console/shares", "shares"},
	}
	for _, ep := range listEndpoints {
		resp, raw := callS803API(t, srv, http.MethodGet, ep.path, nil)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET %s 期望 200，实际=%d body=%s", ep.path, resp.StatusCode, string(raw))
		}
		var body map[string]any
		if err := json.Unmarshal(raw, &body); err != nil {
			t.Fatalf("GET %s JSON 解析失败: %v", ep.path, err)
		}
		if _, ok := body[ep.wantKey]; !ok {
			t.Fatalf("GET %s 缺少预期字段 %q: %s", ep.path, ep.wantKey, string(raw))
		}
	}

	validationEndpoints := []struct {
		method string
		path   string
		body   any
		want   int
	}{
		{http.MethodPost, "/api/sync-pairs", map[string]any{}, http.StatusBadRequest},
		{http.MethodPost, "/api/sync-pairs/sp-missing/dry-run", nil, http.StatusNotFound},
		{http.MethodGet, "/api/sync-pairs/sp-missing/conflicts", nil, http.StatusNotFound},
		{http.MethodPost, "/api/offline-cache/pin", map[string]any{}, http.StatusBadRequest},
		{http.MethodDelete, "/api/offline-cache/oc-missing", nil, http.StatusNotFound},
		{http.MethodPost, "/api/console/shares", map[string]any{}, http.StatusBadRequest},
		{http.MethodDelete, "/api/console/shares/csl-missing", nil, http.StatusNotFound},
	}
	for _, tc := range validationEndpoints {
		resp, raw := callS803API(t, srv, tc.method, tc.path, tc.body)
		if resp.StatusCode == http.StatusNotImplemented {
			t.Fatalf("%s %s 仍残留 501 桩: %s", tc.method, tc.path, string(raw))
		}
		if resp.StatusCode != tc.want {
			t.Fatalf("%s %s 期望 %d，实际=%d body=%s", tc.method, tc.path, tc.want, resp.StatusCode, string(raw))
		}
	}

	// 2. 错用 HTTP Method 返回 405；未知子路径返回 404；已有 P5 与 /api/drives 路由不受影响
	for _, bad := range []struct {
		method string
		path   string
		want   int
	}{
		{http.MethodDelete, "/api/sync-pairs", http.StatusMethodNotAllowed},
		{http.MethodPost, "/api/offline-cache", http.StatusMethodNotAllowed},
		{http.MethodDelete, "/api/mobile/photo-backup", http.StatusMethodNotAllowed},
		{http.MethodPost, "/api/console/status", http.StatusMethodNotAllowed},
		{http.MethodGet, "/api/sync-pairs/sp-1/unknown", http.StatusNotFound},
		{http.MethodGet, "/api/console/shares/csl-1/extra", http.StatusNotFound},
	} {
		resp, _ := callS803API(t, srv, bad.method, bad.path, nil)
		if resp.StatusCode != bad.want {
			t.Fatalf("%s %s 期望 %d，实际=%d", bad.method, bad.path, bad.want, resp.StatusCode)
		}
	}

	for _, existing := range []string{"/api/drives", "/api/offline-tasks"} {
		respOK, rawOK := callS803API(t, srv, http.MethodGet, existing, nil)
		if respOK.StatusCode != http.StatusOK {
			t.Fatalf("GET %s 被 P6 路由误伤: status=%d body=%s", existing, respOK.StatusCode, string(rawOK))
		}
	}

	// 3. 验证保险箱锁定时全部 P6 路由自动受 423 Locked 守卫保护
	v.Lock()
	for _, lockedPath := range []string{"/api/sync-pairs", "/api/offline-cache", "/api/mobile/photo-backup", "/api/console/shares"} {
		respLocked, rawLocked := callS803API(t, srv, http.MethodGet, lockedPath, nil)
		if respLocked.StatusCode != http.StatusLocked {
			t.Fatalf("Vault 锁定时期望 %s 返回 423，实际=%d: %s", lockedPath, respLocked.StatusCode, string(rawLocked))
		}
	}
}
