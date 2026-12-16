package api

import (
	"encoding/json"
	"net/http"
	"testing"
)

func TestP5ContractRoutesReturn501AndPreserveExistingRoutes(t *testing.T) {
	srv, _, v := newS803TestServer(t, nil)

	// 1. 验证 P5-01～P5-08 全部冻结路由均返回 501 与正确归属卡号，不误伤已有路由
	cases := []struct {
		method string
		path   string
		card   string
	}{
		{http.MethodGet, "/api/drives/d1/archive/ls?path=/a.zip", "P5-01"},
		{http.MethodGet, "/api/drives/d1/archive/preview?path=/a.zip&entry=b.txt", "P5-01"},
		{http.MethodPost, "/api/drives/d1/archive/extract", "P5-01"},
		{http.MethodPost, "/api/drives/d1/batch-rename/preview", "P5-02"},
		{http.MethodPost, "/api/drives/d1/batch-rename/execute", "P5-02"},
		{http.MethodPost, "/api/drives/d1/batch-rename/rollback", "P5-02"},
		{http.MethodPost, "/api/vfs/diff", "P5-02"},
		{http.MethodGet, "/api/storage/analytics", "P5-03"},
		{http.MethodPost, "/api/storage/clean-empty-dirs", "P5-03"},
		{http.MethodGet, "/api/media/prefs", "P5-04"},
		{http.MethodPut, "/api/media/prefs", "P5-04"},
		{http.MethodGet, "/api/drives/d1/exif?path=/a.jpg", "P5-04"},
		{http.MethodGet, "/api/drives/d1/album-timeline", "P5-04"},
		{http.MethodGet, "/api/dlna/devices", "P5-05"},
		{http.MethodPost, "/api/dlna/cast", "P5-05"},
		{http.MethodPost, "/api/dlna/control", "P5-05"},
		{http.MethodGet, "/api/drives/d1/playlist.m3u", "P5-05"},
		{http.MethodGet, "/api/storage/quotas", "P5-06"},
		{http.MethodGet, "/api/unions", "P5-06"},
		{http.MethodPost, "/api/unions", "P5-06"},
		{http.MethodPatch, "/api/unions/u1", "P5-06"},
		{http.MethodDelete, "/api/unions/u1", "P5-06"},
		{http.MethodGet, "/api/unions/u1/ls", "P5-06"},
		{http.MethodPost, "/api/unions/u1/upload", "P5-06"},
		{http.MethodGet, "/api/auto-rules", "P5-07"},
		{http.MethodPost, "/api/auto-rules", "P5-07"},
		{http.MethodPatch, "/api/auto-rules/r1", "P5-07"},
		{http.MethodDelete, "/api/auto-rules/r1", "P5-07"},
		{http.MethodPost, "/api/auto-rules/r1/dry-run", "P5-07"},
		{http.MethodPost, "/api/auto-rules/r1/run", "P5-07"},
		{http.MethodGet, "/api/trash", "P5-07"},
		{http.MethodPost, "/api/trash/restore", "P5-07"},
		{http.MethodPost, "/api/trash/purge", "P5-07"},
		{http.MethodGet, "/api/offline-tasks", "P5-08"},
		{http.MethodPost, "/api/offline-tasks", "P5-08"},
		{http.MethodPost, "/api/offline-tasks/t1/cancel", "P5-08"},
	}

	for _, tc := range cases {
		resp, raw := callS803API(t, srv, tc.method, tc.path, map[string]any{})
		if resp.StatusCode != http.StatusNotImplemented {
			t.Fatalf("%s %s 期望 501，实际 %d: %s", tc.method, tc.path, resp.StatusCode, string(raw))
		}
		var out map[string]any
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatalf("%s %s JSON 解析失败: %v", tc.method, tc.path, err)
		}
		if out["code"] != "not_implemented" || out["card"] != tc.card {
			t.Fatalf("%s %s 响应字段不匹配: got=%v wantCard=%s", tc.method, tc.path, out, tc.card)
		}
	}

	// 2. 验证错用 Method 返回 405，且已有 /api/drives 与 /api/drives/connect/catalog 不被劫持
	respMethod, _ := callS803API(t, srv, http.MethodPost, "/api/drives/d1/exif", map[string]any{})
	if respMethod.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("POST /api/drives/d1/exif 期望 405，实际 %d", respMethod.StatusCode)
	}
	for _, existing := range []string{"/api/drives", "/api/drives/connect/catalog"} {
		respOK, rawOK := callS803API(t, srv, http.MethodGet, existing, nil)
		if respOK.StatusCode != http.StatusOK {
			t.Fatalf("GET %s 被 P5 路由误伤: status=%d body=%s", existing, respOK.StatusCode, string(rawOK))
		}
	}

	// 3. 验证保险箱锁定时全部 P5 路由自动受 423 Locked 守卫保护
	v.Lock()
	respLocked, rawLocked := callS803API(t, srv, http.MethodGet, "/api/trash", nil)
	if respLocked.StatusCode != http.StatusLocked {
		t.Fatalf("Vault 锁定时期望 423，实际 %d: %s", respLocked.StatusCode, string(rawLocked))
	}
}
