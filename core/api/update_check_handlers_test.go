package api

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/lcq3327/rockpan/core/store"
	"github.com/lcq3327/rockpan/core/vault"
	"github.com/lcq3327/rockpan/core/version"
)

func doUpdateJSONReq(t *testing.T, srv *Server, method, path string, body any) (*http.Response, []byte) {
	t.Helper()
	var rdr io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		rdr = bytes.NewReader(b)
	}
	req := httptest.NewRequest(method, path, rdr)
	req.Header.Set("Authorization", "Bearer "+srv.AuthKey())
	req.Header.Set("X-RockPan-Client", "webview")
	w := httptest.NewRecorder()
	srv.routeAPI(w, req)
	resp := w.Result()
	raw, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	return resp, raw
}

func TestCompareSemverAndValidateUpdateURL(t *testing.T) {
	cases := []struct {
		cur  string
		lat  string
		want int
	}{
		{"v2.3.1", "v2.3.2", -1},
		{"v2.3.2", "v2.3.1", 1},
		{"v2.3.1", "2.3.1", 0},
		{"v2.3.1-ci", "v2.3.1", -1},
		{"v2.3.1", "v2.3.1-rc1", 1},
		{"v2.3.10", "v2.3.2", 1},
		{"dev", "v2.3.1", -1},
	}
	for _, tc := range cases {
		if got := compareSemver(tc.cur, tc.lat); got != tc.want {
			t.Fatalf("compareSemver(%q, %q) = %d, want %d", tc.cur, tc.lat, got, tc.want)
		}
	}

	prev := updateCheckAllowTestHTTP
	updateCheckAllowTestHTTP = false
	defer func() { updateCheckAllowTestHTTP = prev }()

	if out, err := validateUpdateSourceURL(""); err != nil || out != "" {
		t.Fatalf("空串应使用默认源: out=%q err=%v", out, err)
	}
	if out, err := validateUpdateSourceURL("https://releases.example.com/rockpan/latest.json"); err != nil || out == "" {
		t.Fatalf("合法 HTTPS 更新源不应被拦截: err=%v", err)
	}

	blocked := []string{
		"http://releases.example.com/latest.json",
		"https://127.0.0.1/latest.json",
		"https://localhost/latest.json",
		"https://192.168.1.10/latest.json",
		"https://169.254.169.254/latest.json",
		"https://user:pass@releases.example.com/latest.json",
	}
	for _, u := range blocked {
		if _, err := validateUpdateSourceURL(u); err == nil {
			t.Fatalf("非法更新源 %q 应被 SSRF/HTTPS 校验拦截", u)
		}
	}
}

func TestUpdateSettingsAndCheckClosure(t *testing.T) {
	prevVer := version.Version
	version.Version = "v2.3.1"
	defer func() { version.Version = prevVer }()

	sealer, err := vault.NewMemorySealer()
	if err != nil {
		t.Fatal(err)
	}
	srv, _, _ := newTestDeviceServer(t, sealer, "UpdateCheck-Master!")

	// 1. 初始默认设置读取
	rGet, rawGet := doUpdateJSONReq(t, srv, http.MethodGet, "/api/settings/update", nil)
	if rGet.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/settings/update 失败: %d %s", rGet.StatusCode, string(rawGet))
	}
	var stDTO UpdateSettingsDTO
	_ = json.Unmarshal(rawGet, &stDTO)
	if stDTO.CurrentVersion != "v2.3.1" || stDTO.EffectiveURL != defaultUpdateReleaseAPIURL {
		t.Fatalf("默认更新配置异常: %+v", stDTO)
	}

	// 2. 生产 SSRF 拦截校验
	prevHTTP := updateCheckAllowTestHTTP
	updateCheckAllowTestHTTP = false
	badCfgResp, _ := doUpdateJSONReq(t, srv, http.MethodPost, "/api/settings/update/config", map[string]any{
		"release_api_url": "http://127.0.0.1:8080/latest.json",
		"use_proxy":       false,
	})
	if badCfgResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("非 HTTPS/本地源期望 400，实际=%d", badCfgResp.StatusCode)
	}

	// 3. 开启测试 HTTP 桩，分别测试 GitHub 格式有新版、自定义 latest.json 已最新、以及 404 私有仓引导
	updateCheckAllowTestHTTP = true
	defer func() { updateCheckAllowTestHTTP = prevHTTP }()

	mode := "github_new"
	var mockSrv *httptest.Server
	mockSrv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch mode {
		case "github_new":
			writeJSON(w, http.StatusOK, map[string]any{
				"tag_name":     "v2.4.0",
				"html_url":     "https://github.com/lcq3327/rockpan/releases/tag/v2.4.0",
				"body":         "## 更新亮点\n- 新增内置音视频预览",
				"published_at": "2026-12-20T12:00:00Z",
				"assets": []map[string]any{
					{"name": "RockPan-v2.4.0-android-tv-arm64-v8a.apk", "browser_download_url": mockSrv.URL + "/tv-arm64.apk"},
					{"name": "RockPan-v2.4.0-android-tv-armeabi-v7a.apk", "browser_download_url": mockSrv.URL + "/tv-armeabi.apk"},
				},
			})
		case "custom_same":
			writeJSON(w, http.StatusOK, map[string]any{
				"version":      "2.3.1",
				"download_url": "https://mirror.example.com/rockpan/v2.3.1",
				"notes":        "mirror latest",
			})
		case "private_404":
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"message":"Not Found"}`))
		}
	}))
	defer mockSrv.Close()

	cfgResp, _ := doUpdateJSONReq(t, srv, http.MethodPost, "/api/settings/update/config", map[string]any{
		"release_api_url": mockSrv.URL + "/releases/latest",
		"use_proxy":       false,
	})
	if cfgResp.StatusCode != http.StatusOK {
		t.Fatalf("保存更新配置失败: %d", cfgResp.StatusCode)
	}

	// 3a. 发现新版本
	chk1, raw1 := doUpdateJSONReq(t, srv, http.MethodPost, "/api/settings/update/check", map[string]any{})
	if chk1.StatusCode != http.StatusOK {
		t.Fatalf("检查更新失败: %d %s", chk1.StatusCode, string(raw1))
	}
	var dto1 UpdateCheckResultDTO
	_ = json.Unmarshal(raw1, &dto1)
	if dto1.Status != "update_available" || !dto1.HasUpdate || dto1.LatestVersion != "v2.4.0" || dto1.ReleaseURL == "" {
		t.Fatalf("期望识别出新版 v2.4.0，实际=%+v", dto1)
	}
	if dto1.AndroidTVArm64URL == "" || dto1.AndroidTVArmeabiURL == "" {
		t.Fatalf("期望解析出 TV 双架构 APK 下载地址，实际=%+v", dto1)
	}

	// 3b. 自定义 latest.json 已是最新
	mode = "custom_same"
	chk2, raw2 := doUpdateJSONReq(t, srv, http.MethodPost, "/api/settings/update/check", map[string]any{})
	if chk2.StatusCode != http.StatusOK {
		t.Fatalf("检查自定义镜像失败: %d", chk2.StatusCode)
	}
	var dto2 UpdateCheckResultDTO
	_ = json.Unmarshal(raw2, &dto2)
	if dto2.Status != "up_to_date" || dto2.HasUpdate || dto2.LatestVersion != "2.3.1" {
		t.Fatalf("期望判定 up_to_date，实际=%+v", dto2)
	}

	// 3c. 远端 404 返回友好私有仓提示
	mode = "private_404"
	chk3, raw3 := doUpdateJSONReq(t, srv, http.MethodPost, "/api/settings/update/check", map[string]any{})
	if chk3.StatusCode != http.StatusOK {
		t.Fatalf("404 远端应返回 HTTP 200 结构化提示，实际=%d", chk3.StatusCode)
	}
	var dto3 UpdateCheckResultDTO
	_ = json.Unmarshal(raw3, &dto3)
	if dto3.Status != "unreachable_private" || dto3.HasUpdate {
		t.Fatalf("期望 status=unreachable_private，实际=%+v", dto3)
	}

	// 4. 复位为空串恢复默认源
	resetResp, resetRaw := doUpdateJSONReq(t, srv, http.MethodPost, "/api/settings/update/config", map[string]any{
		"release_api_url": "",
		"use_proxy":       true,
	})
	if resetResp.StatusCode != http.StatusOK {
		t.Fatalf("重置更新配置失败: %d", resetResp.StatusCode)
	}
	var resetDTO UpdateSettingsDTO
	_ = json.Unmarshal(resetRaw, &resetDTO)
	if resetDTO.ReleaseAPIURL != "" || resetDTO.EffectiveURL != defaultUpdateReleaseAPIURL || !resetDTO.UseProxy {
		t.Fatalf("重置默认更新源失败: %+v", resetDTO)
	}
}

func TestMigrationQuickAccessFavoritesAndUpdateConfig(t *testing.T) {
	lightKDF := vault.KDFParams{Time: 1, Memory: 8 * 1024, Threads: 1}
	prevKDF := migrationTestKDF
	migrationTestKDF = &lightKDF
	defer func() { migrationTestKDF = prevKDF }()

	ctx := context.Background()
	sealerA, err := vault.NewMemorySealer()
	if err != nil {
		t.Fatal(err)
	}
	sealerB, err := vault.NewMemorySealer()
	if err != nil {
		t.Fatal(err)
	}

	srvA, stA, _ := newTestDeviceServer(t, sealerA, "DevA-Pass-123456")
	srvB, stB, _ := newTestDeviceServer(t, sealerB, "DevB-Pass-123456")

	// 设备 A 保存 2 条快捷收藏 + 更新配置
	if err := srvA.saveQuickAccessList(ctx, PrefQuickAccessFavorites, []QuickAccessItem{
		{DriveID: "acc-1", Path: "/Docs/Plan.md", Name: "Plan.md", Timestamp: 100},
		{DriveID: "acc-2", Path: "/Media", Name: "Media", IsDir: true, Timestamp: 200},
	}); err != nil {
		t.Fatal(err)
	}
	if err := srvA.saveUpdateCheckConfig(ctx, updateCheckConfig{
		ReleaseAPIURL: "https://mirror.example.com/rockpan/latest.json",
		UseProxy:      true,
	}); err != nil {
		t.Fatal(err)
	}
	_ = stA

	expResp, bundleRaw := doUpdateJSONReq(t, srvA, http.MethodPost, "/api/migration/export", map[string]any{
		"passphrase": "Migration-Passphrase-2026!",
	})
	if expResp.StatusCode != http.StatusOK {
		t.Fatalf("导出 .rpbak 失败: %d", expResp.StatusCode)
	}

	// 设备 B 已有 1 条重叠收藏 + 1 条自有收藏
	if err := srvB.saveQuickAccessList(ctx, PrefQuickAccessFavorites, []QuickAccessItem{
		{DriveID: "acc-1", Path: "/Docs/Plan.md", Name: "Plan.md", Timestamp: 50},
		{DriveID: "acc-3", Path: "/LocalOnly", Name: "LocalOnly", IsDir: true, Timestamp: 150},
	}); err != nil {
		t.Fatal(err)
	}

	// skip 模式导入应按 (drive_id, path) 去重合并出 3 条收藏，并恢复更新源配置
	impSkipResp, rawSkip := doUpdateJSONReq(t, srvB, http.MethodPost, "/api/migration/import", map[string]any{
		"bundle_b64":      base64.StdEncoding.EncodeToString(bundleRaw),
		"passphrase":      "Migration-Passphrase-2026!",
		"conflict_policy": "skip",
	})
	if impSkipResp.StatusCode != http.StatusOK {
		t.Fatalf("skip 导入失败: %d %s", impSkipResp.StatusCode, string(rawSkip))
	}
	favsAfterSkip, err := srvB.loadQuickAccessList(ctx, PrefQuickAccessFavorites)
	if err != nil {
		t.Fatal(err)
	}
	if len(favsAfterSkip) != 3 {
		t.Fatalf("skip 合并收藏期望 3 条去重结果，实际=%d (%+v)", len(favsAfterSkip), favsAfterSkip)
	}
	cfgB := srvB.loadUpdateCheckConfig(ctx)
	if cfgB.ReleaseAPIURL != "https://mirror.example.com/rockpan/latest.json" || !cfgB.UseProxy {
		t.Fatalf("更新源配置未通过 .rpbak 迁移恢复: %+v", cfgB)
	}

	// overwrite 模式应完全替换为设备 A 的 2 条收藏
	impOverResp, rawOver := doUpdateJSONReq(t, srvB, http.MethodPost, "/api/migration/import", map[string]any{
		"bundle_b64":      base64.StdEncoding.EncodeToString(bundleRaw),
		"passphrase":      "Migration-Passphrase-2026!",
		"conflict_policy": "overwrite",
	})
	if impOverResp.StatusCode != http.StatusOK {
		t.Fatalf("overwrite 导入失败: %d %s", impOverResp.StatusCode, string(rawOver))
	}
	favsAfterOver, _ := srvB.loadQuickAccessList(ctx, PrefQuickAccessFavorites)
	if len(favsAfterOver) != 2 {
		t.Fatalf("overwrite 收藏期望 2 条，实际=%d", len(favsAfterOver))
	}
	_ = stB
	_ = store.Account{}
}
