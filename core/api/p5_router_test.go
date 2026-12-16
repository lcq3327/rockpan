package api

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/lcq3327/rockpan/core/vfs"
)

func TestP5ContractRoutesImplementedAndPreserveExistingRoutes(t *testing.T) {
	srv, _, v := newS803TestServer(t, func(cfg *Config) {
		cfg.VFS = vfs.New(vfs.Config{StagingDir: t.TempDir()})
	})

	// 1. 验证原 P5 路由已全部摘除 501 桩并正常分发（P5-01～P5-08 全部就位）
	respList, rawList := callS803API(t, srv, http.MethodGet, "/api/offline-tasks", nil)
	if respList.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/offline-tasks 期望 200，实际 %d: %s", respList.StatusCode, string(rawList))
	}
	var listBody map[string]any
	if err := json.Unmarshal(rawList, &listBody); err != nil {
		t.Fatalf("GET /api/offline-tasks JSON 解析失败: %v", err)
	}
	if _, ok := listBody["tasks"]; !ok {
		t.Fatalf("GET /api/offline-tasks 缺少 tasks 字段: %s", string(rawList))
	}

	respBadPost, _ := callS803API(t, srv, http.MethodPost, "/api/offline-tasks", map[string]any{})
	if respBadPost.StatusCode != http.StatusBadRequest {
		t.Fatalf("POST /api/offline-tasks 空参数期望 400，实际 %d", respBadPost.StatusCode)
	}

	respMissingCancel, _ := callS803API(t, srv, http.MethodPost, "/api/offline-tasks/t-not-exist/cancel", map[string]any{})
	if respMissingCancel.StatusCode != http.StatusNotFound {
		t.Fatalf("POST /api/offline-tasks/t-not-exist/cancel 期望 404，实际 %d", respMissingCancel.StatusCode)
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
	for _, lockedPath := range []string{"/api/trash", "/api/offline-tasks"} {
		respLocked, rawLocked := callS803API(t, srv, http.MethodGet, lockedPath, nil)
		if respLocked.StatusCode != http.StatusLocked {
			t.Fatalf("Vault 锁定时期望 %s 返回 423，实际 %d: %s", lockedPath, respLocked.StatusCode, string(rawLocked))
		}
	}
}
