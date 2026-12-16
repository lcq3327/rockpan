package api

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/lcq3327/rockpan/core/vfs"
)

func TestP6RouterContractStubsAuthLockAndExistingRoutes(t *testing.T) {
	srv, _, v := newS803TestServer(t, func(cfg *Config) {
		cfg.VFS = vfs.New(vfs.Config{StagingDir: t.TempDir()})
	})

	// 1. 验证全部 P6 冻结路由均返回 501 not_implemented 与所属任务卡号
	cases := []struct {
		method   string
		path     string
		wantCard string
	}{
		{http.MethodGet, "/api/sync-pairs", "P6-01"},
		{http.MethodPost, "/api/sync-pairs", "P6-01"},
		{http.MethodPatch, "/api/sync-pairs/sp-1", "P6-01"},
		{http.MethodDelete, "/api/sync-pairs/sp-1", "P6-01"},
		{http.MethodPost, "/api/sync-pairs/sp-1/dry-run", "P6-01"},
		{http.MethodPost, "/api/sync-pairs/sp-1/run", "P6-01"},
		{http.MethodGet, "/api/sync-pairs/sp-1/conflicts", "P6-01"},
		{http.MethodPost, "/api/sync-pairs/sp-1/conflicts/c-1/resolve", "P6-01"},
		{http.MethodGet, "/api/offline-cache", "P6-02"},
		{http.MethodPost, "/api/offline-cache/pin", "P6-02"},
		{http.MethodPost, "/api/offline-cache/sync", "P6-02"},
		{http.MethodDelete, "/api/offline-cache/oc-1", "P6-02"},
		{http.MethodGet, "/api/offline-cache/oc-1/file", "P6-02"},
		{http.MethodGet, "/api/mobile/photo-backup", "P6-02"},
		{http.MethodPut, "/api/mobile/photo-backup", "P6-02"},
		{http.MethodPost, "/api/mobile/photo-backup/run", "P6-02"},
		{http.MethodGet, "/api/console/status", "P6-03"},
		{http.MethodGet, "/api/console/shares", "P6-03"},
		{http.MethodPost, "/api/console/shares", "P6-03"},
		{http.MethodDelete, "/api/console/shares/csl-1", "P6-03"},
	}

	for _, tc := range cases {
		var body any
		if tc.method == http.MethodPost || tc.method == http.MethodPatch || tc.method == http.MethodPut {
			body = map[string]any{}
		}
		resp, raw := callS803API(t, srv, tc.method, tc.path, body)
		if resp.StatusCode != http.StatusNotImplemented {
			t.Fatalf("%s %s 期望 501，实际=%d body=%s", tc.method, tc.path, resp.StatusCode, string(raw))
		}
		var payload map[string]any
		if err := json.Unmarshal(raw, &payload); err != nil {
			t.Fatalf("%s %s JSON 解析失败: %v", tc.method, tc.path, err)
		}
		if payload["code"] != "not_implemented" || payload["card"] != tc.wantCard {
			t.Fatalf("%s %s 契约字段异常: %v", tc.method, tc.path, payload)
		}
	}

	// 2. 错用 HTTP Method 返回 405；未知子路径返回 404；已有 P5 与 /api/drives 路由不受影响
	for _, bad := range []struct {
		method string
		path   string
		want   int
	}{
		{http.MethodDelete, "/api/sync-pairs", http.StatusMethodNotAllowed},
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
