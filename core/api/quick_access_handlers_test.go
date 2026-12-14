package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"testing"
)

func TestQuickAccessFavoritesAndRecentsLifecycle(t *testing.T) {
	st, _, _, _, doJSON := setupCloudAPITestEnv(t)

	// 1. 初始状态应返回空切片（非 null）。
	code, raw := doJSON(http.MethodGet, "/api/quick-access", nil)
	if code != http.StatusOK {
		t.Fatalf("GET /api/quick-access 失败: %d %s", code, string(raw))
	}
	var initRes struct {
		Favorites []QuickAccessItemDTO `json:"favorites"`
		Recents   []QuickAccessItemDTO `json:"recents"`
	}
	if err := json.Unmarshal(raw, &initRes); err != nil {
		t.Fatalf("解析初始化响应失败: %v", err)
	}
	if initRes.Favorites == nil || initRes.Recents == nil || len(initRes.Favorites) != 0 || len(initRes.Recents) != 0 {
		t.Fatalf("初始快捷访问应为空非 null 切片，实际=%+v", initRes)
	}

	// 2. 校验 .. 越界拦截 (400) 与未知网盘拦截 (404)。
	if badCode, _ := doJSON(http.MethodPost, "/api/quick-access/favorites", map[string]any{
		"drive_id": "acc-api-src",
		"path":     "/../secret",
		"name":     "secret",
		"is_dir":   true,
	}); badCode != http.StatusBadRequest {
		t.Fatalf("越界路径期望 400，实际=%d", badCode)
	}
	if notFoundCode, _ := doJSON(http.MethodPost, "/api/quick-access/favorites", map[string]any{
		"drive_id": "missing-drive",
		"path":     "/docs",
		"name":     "docs",
		"is_dir":   true,
	}); notFoundCode != http.StatusNotFound {
		t.Fatalf("不存在的网盘期望 404，实际=%d", notFoundCode)
	}

	// 3. 添加文件夹与文件收藏，去重并验证富集字段。
	c1, r1 := doJSON(http.MethodPost, "/api/quick-access/favorites", map[string]any{
		"drive_id":       "acc-api-src",
		"path":           "/工作文档/2026/",
		"name":           "2026",
		"is_dir":         true,
		"category":       "folder",
		"in_crypt_scope": true,
	})
	if c1 != http.StatusOK {
		t.Fatalf("添加文件夹收藏失败: %d %s", c1, string(r1))
	}
	c2, r2 := doJSON(http.MethodPost, "/api/quick-access/favorites", map[string]any{
		"drive_id": "acc-api-dst",
		"path":     "/设计方案.pdf",
		"name":     "设计方案.pdf",
		"is_dir":   false,
		"category": "doc",
		"size":     4096,
	})
	if c2 != http.StatusOK {
		t.Fatalf("添加文件收藏失败: %d %s", c2, string(r2))
	}
	// 重复收藏同一目录应去重并置顶，不增加总数。
	cDup, rDup := doJSON(http.MethodPost, "/api/quick-access/favorites", map[string]any{
		"drive_id": "acc-api-src",
		"path":     "/工作文档/2026",
		"name":     "2026",
		"is_dir":   true,
	})
	if cDup != http.StatusOK {
		t.Fatalf("重复收藏去重失败: %d %s", cDup, string(rDup))
	}
	var favOut struct {
		Favorites []QuickAccessItemDTO `json:"favorites"`
	}
	_ = json.Unmarshal(rDup, &favOut)
	if len(favOut.Favorites) != 2 {
		t.Fatalf("去重后应有 2 个收藏，实际=%+v", favOut.Favorites)
	}
	if favOut.Favorites[0].Path != "/工作文档/2026" || favOut.Favorites[0].DriveName != "源百度盘" || favOut.Favorites[0].DriveTitle != "百度网盘" {
		t.Fatalf("首条收藏富集或置顶异常: %+v", favOut.Favorites[0])
	}

	// 4. 按 query 删除单条收藏。
	delFavURL := "/api/quick-access/favorites?drive_id=acc-api-src&path=" + url.QueryEscape("/工作文档/2026")
	cDel, rDel := doJSON(http.MethodDelete, delFavURL, nil)
	if cDel != http.StatusOK {
		t.Fatalf("删除收藏失败: %d %s", cDel, string(rDel))
	}
	_ = json.Unmarshal(rDel, &favOut)
	if len(favOut.Favorites) != 1 || favOut.Favorites[0].DriveID != "acc-api-dst" {
		t.Fatalf("删除后收藏列表异常: %+v", favOut.Favorites)
	}

	// 5. 写入 25 条最近访问，验证 LRU 上限为 20 且最新在前。
	for i := 1; i <= 25; i++ {
		cRec, rRec := doJSON(http.MethodPost, "/api/quick-access/recents", map[string]any{
			"drive_id": "acc-api-src",
			"path":     fmt.Sprintf("/dir-%02d", i),
			"name":     fmt.Sprintf("dir-%02d", i),
			"is_dir":   true,
		})
		if cRec != http.StatusOK {
			t.Fatalf("记录最近访问 #%d 失败: %d %s", i, cRec, string(rRec))
		}
	}
	var recOut struct {
		Recents []QuickAccessItemDTO `json:"recents"`
	}
	_, recRaw := doJSON(http.MethodGet, "/api/quick-access", nil)
	_ = json.Unmarshal(recRaw, &recOut)
	if len(recOut.Recents) != maxQuickAccessRecents {
		t.Fatalf("最近访问 LRU 上限应为 %d，实际=%d", maxQuickAccessRecents, len(recOut.Recents))
	}
	if recOut.Recents[0].Path != "/dir-25" || recOut.Recents[len(recOut.Recents)-1].Path != "/dir-06" {
		t.Fatalf("最近访问 LRU 排序异常: first=%s last=%s", recOut.Recents[0].Path, recOut.Recents[len(recOut.Recents)-1].Path)
	}

	// 重新访问 dir-10 应置顶至索引 0 且总数仍为 20。
	_, bumpRaw := doJSON(http.MethodPost, "/api/quick-access/recents", map[string]any{
		"drive_id": "acc-api-src",
		"path":     "/dir-10",
		"name":     "dir-10",
		"is_dir":   true,
	})
	_ = json.Unmarshal(bumpRaw, &recOut)
	if len(recOut.Recents) != maxQuickAccessRecents || recOut.Recents[0].Path != "/dir-10" {
		t.Fatalf("重新访问置顶异常: len=%d first=%+v", len(recOut.Recents), recOut.Recents[0])
	}

	// 6. 移除单条最近访问，随后清空最近访问。
	_, delRecRaw := doJSON(http.MethodDelete, "/api/quick-access/recents?drive_id=acc-api-src&path="+url.QueryEscape("/dir-10"), nil)
	_ = json.Unmarshal(delRecRaw, &recOut)
	if len(recOut.Recents) != maxQuickAccessRecents-1 {
		t.Fatalf("移除单条最近访问后期望 %d 条，实际=%d", maxQuickAccessRecents-1, len(recOut.Recents))
	}
	cClr, clrRaw := doJSON(http.MethodDelete, "/api/quick-access/recents", nil)
	if cClr != http.StatusOK {
		t.Fatalf("清空最近访问失败: %d %s", cClr, string(clrRaw))
	}
	_ = json.Unmarshal(clrRaw, &recOut)
	if len(recOut.Recents) != 0 {
		t.Fatalf("清空后最近访问应为 0 条，实际=%d", len(recOut.Recents))
	}

	// 7. 删除目标网盘账号后，GET /api/quick-access 自动过滤残留收藏项。
	if err := st.DeleteAccount(context.Background(), "acc-api-dst"); err != nil {
		t.Fatalf("删除账号失败: %v", err)
	}
	_, afterDelRaw := doJSON(http.MethodGet, "/api/quick-access", nil)
	_ = json.Unmarshal(afterDelRaw, &favOut)
	if len(favOut.Favorites) != 0 {
		t.Fatalf("已删除账号的收藏应自动过滤，实际=%+v", favOut.Favorites)
	}
}
