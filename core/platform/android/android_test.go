package android

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/driver/baidu"
	"github.com/lcq3327/rockpan/core/driver/fakedriver"
	"github.com/lcq3327/rockpan/core/platform"
	"github.com/lcq3327/rockpan/core/store"
	"github.com/lcq3327/rockpan/core/vault"
	"github.com/lcq3327/rockpan/core/vfs"
)

type over4GBFakeDriver struct {
	*fakedriver.FakeDriver
	hugePath string
	hugeSize int64
}

func (d *over4GBFakeDriver) Stat(ctx context.Context, relPath string) (driver.Entry, error) {
	if relPath == d.hugePath {
		return driver.Entry{
			ID:      "huge-5gb",
			Path:    d.hugePath,
			Name:    "4k_bluray.mkv",
			Size:    d.hugeSize,
			ModTime: time.Unix(1730000000, 0),
			IsDir:   false,
		}, nil
	}
	return d.FakeDriver.Stat(ctx, relPath)
}

func (d *over4GBFakeDriver) ResolveLink(ctx context.Context, relPath string, hdr http.Header) (*driver.ResolvedLink, error) {
	if relPath == d.hugePath {
		return &driver.ResolvedLink{
			Policy:        driver.LinkMustProxy,
			ContentLength: d.hugeSize,
			Header:        make(http.Header),
			OpenRange: func(_ context.Context, start, length int64) (io.ReadCloser, error) {
				if length < 0 || length > 1024*1024 {
					length = 1024
				}
				buf := make([]byte, length)
				for i := int64(0); i < length; i++ {
					buf[i] = byte((start + i) % 251)
				}
				return io.NopCloser(bytes.NewReader(buf)), nil
			},
		}, nil
	}
	return d.FakeDriver.ResolveLink(ctx, relPath, hdr)
}

func TestROMKeepAliveGuidesAndTrustedLANPairing(t *testing.T) {
	// 1. 验证主流国产 ROM 保活向导精准匹配。
	cases := []struct {
		mfr, brand string
		wantKey    string
	}{
		{"Xiaomi", "Redmi", "xiaomi"},
		{"HUAWEI", "HUAWEI", "huawei"},
		{"HONOR", "HONOR", "honor"},
		{"OPPO", "OnePlus", "oppo"},
		{"vivo", "iQOO", "vivo"},
		{"samsung", "samsung", "samsung"},
		{"Google", "Pixel", "generic"},
	}
	for _, tc := range cases {
		g := LookupROMGuide(tc.mfr, tc.brand)
		if g.VendorKey != tc.wantKey || len(g.Steps) < 3 {
			t.Fatalf("LookupROMGuide(%q,%q) = %+v, want key=%q", tc.mfr, tc.brand, g, tc.wantKey)
		}
	}

	// 2. 验证局域网 RFC1918 与 Tailscale 100.64/10 配对码往返通过，且公网明文 HTTP 严格拦截。
	now := time.Unix(1800000000, 0)
	uri, err := BuildPairingURI(PairingPayload{
		Label:     "书房主力 PC",
		WebDAVURL: "http://192.168.31.88:8730/",
		Username:  "rockpan",
		AuthCode:  "a1b2c3d4e5f6g7h8",
		ExpiresAt: now.Add(10 * time.Minute).Unix(),
	})
	if err != nil {
		t.Fatalf("生成局域网配对二维码失败: %v", err)
	}
	parsed, err := ParsePairingInput(uri, now)
	if err != nil || parsed.WebDAVURL != "http://192.168.31.88:8730/" || parsed.LANNotice == "" {
		t.Fatalf("解析局域网配对码异常: %+v err=%v", parsed, err)
	}

	// Tailscale CGNAT 内网 IP 允许 HTTP 配对。
	if _, err := ValidateTrustedLANEndpoint("http://100.88.12.34:8730"); err != nil {
		t.Fatalf("Tailscale CGNAT 地址不应被拦截: %v", err)
	}
	// 公网 IP 与外部域名走明文 HTTP 必须被安全阻断。
	for _, unsafeURL := range []string{
		"http://8.8.8.8:8730",
		"http://nas.example.com:8730",
		"http://user:pass123456789@192.168.1.5:8730",
	} {
		if _, err := ValidateTrustedLANEndpoint(unsafeURL); err == nil {
			t.Fatalf("期望阻断不安全明文配对地址 %q，但返回了 nil", unsafeURL)
		}
	}
	// 过期配对码必须拒绝。
	if _, err := ParsePairingInput(uri, now.Add(20*time.Minute)); err == nil {
		t.Fatalf("过期配对二维码期望被拒绝")
	}
}

func TestCompactJSONBridgeDocumentsProviderLifecycleAndOver4GBStream(t *testing.T) {
	vault.ClearAndroidHardwareKEK()
	tmp := t.TempDir()
	rt := NewRuntime()
	t.Cleanup(func() {
		_ = rt.Stop()
		vault.ClearAndroidHardwareKEK()
	})

	// 1. 未注入 Keystore 硬件根密钥时启动必须被拒绝。
	noKeyResp := rt.StartJSON(fmt.Sprintf(`{"data_dir":%q}`, filepath.ToSlash(tmp)))
	if strings.Contains(noKeyResp, `"ok":true`) {
		t.Fatalf("未提供 Keystore 根密钥时必须拒绝启动: %s", noKeyResp)
	}

	// 2. 注入 32B 模拟 AndroidKeyStore 根密钥启动完整核心栈。
	seedB64 := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0x42}, 32))
	startCfg, _ := json.Marshal(StartConfig{
		DataDir:         filepath.Join(tmp, "data"),
		CacheDir:        filepath.Join(tmp, "cache"),
		KeystoreSeedB64: seedB64,
		Hints: RuntimeHints{
			Manufacturer:        "Xiaomi",
			Brand:               "Redmi",
			SDKInt:              34,
			BatteryUnrestricted: false,
			ForegroundService:   true,
		},
	})
	startRaw := rt.StartJSON(string(startCfg))
	var startEnv struct {
		OK   bool           `json:"ok"`
		Error string        `json:"err"`
		Data map[string]any `json:"d"`
	}
	if err := json.Unmarshal([]byte(startRaw), &startEnv); err != nil || !startEnv.OK {
		t.Fatalf("启动 Android 核心桥失败: raw=%s err=%v", startRaw, err)
	}
	launchURL, _ := startEnv.Data["launch_url"].(string)
	if !strings.HasPrefix(launchURL, "http://127.0.0.1:") {
		t.Fatalf("期望返回本机安全 WebView 启动链接，实际=%q", launchURL)
	}
	apiBaseURL, _ := startEnv.Data["api_base_url"].(string)
	apiToken, _ := startEnv.Data["api_token"].(string)
	if !strings.HasPrefix(apiBaseURL, "http://127.0.0.1:") || apiToken == "" {
		t.Fatalf("期望返回本机 API 基地址与非空 api_token，实际 base=%q token_len=%d", apiBaseURL, len(apiToken))
	}
	// 验证原生 Compose 客户端使用 Bearer api_token + X-RockPan-Client: android-native 可直接访问受保护接口。
	httpCli := &http.Client{Timeout: 5 * time.Second}
	nativeReq, err := http.NewRequest(http.MethodGet, apiBaseURL+"/api/vault/status", nil)
	if err != nil {
		t.Fatal(err)
	}
	nativeReq.Header.Set("Authorization", "Bearer "+apiToken)
	nativeReq.Header.Set("X-RockPan-Client", "android-native")
	nativeResp, err := httpCli.Do(nativeReq)
	if err != nil {
		t.Fatalf("android-native 请求 /api/vault/status 失败: %v", err)
	}
	nativeBody, _ := io.ReadAll(nativeResp.Body)
	_ = nativeResp.Body.Close()
	if nativeResp.StatusCode != http.StatusOK {
		t.Fatalf("android-native 请求期望 200，实际=%d body=%s", nativeResp.StatusCode, string(nativeBody))
	}
	var vaultStatus struct {
		Unlocked bool `json:"unlocked"`
	}
	if err := json.Unmarshal(nativeBody, &vaultStatus); err != nil || !vaultStatus.Unlocked {
		t.Fatalf("android-native 解析 /api/vault/status 异常: body=%s err=%v", string(nativeBody), err)
	}
	// 缺省客户端头或错误 Token 必须继续被 401 拦截。
	badReq, _ := http.NewRequest(http.MethodGet, apiBaseURL+"/api/vault/status", nil)
	badReq.Header.Set("Authorization", "Bearer invalid-token")
	badReq.Header.Set("X-RockPan-Client", "android-native")
	badResp, err := httpCli.Do(badReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = badResp.Body.Close()
	if badResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("错误 Token 期望 401，实际=%d", badResp.StatusCode)
	}
	noHdrResp, err := httpCli.Get(apiBaseURL + "/api/vault/status")
	if err != nil {
		t.Fatal(err)
	}
	_ = noHdrResp.Body.Close()
	if noHdrResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("缺少鉴权头期望 401，实际=%d", noHdrResp.StatusCode)
	}

	// 3. 挂载包含 5GiB (>4GB) 虚拟视频的模拟网盘，验证 SAF roots / list / create / commit_write / rename / move / open_read / remove 全链路。
	ctx := context.Background()
	const fiveGiB int64 = 5 * 1024 * 1024 * 1024
	baseFake := fakedriver.New("acc-saf", "Quark", nil)
	_ = baseFake.Put(ctx, "/", "hello.md", bytes.NewReader([]byte("# Mobile Note")), 13, time.Now())
	drv := &over4GBFakeDriver{
		FakeDriver: baseFake,
		hugePath:   "/4k_bluray.mkv",
		hugeSize:   fiveGiB,
	}

	_ = rt.Store().SaveAccountWithCredential(ctx, store.Account{
		ID:            "acc-saf",
		Driver:        "Quark",
		Label:         "手机夸克盘",
		PrimaryDriver: "Quark",
		Status:        "ok",
	}, store.Credential{
		AccountID: "acc-saf",
		Cipher:    []byte{1, 2, 3, 4},
		Nonce:     []byte("123456789012"),
	})
	mnt := store.Mount{
		ID:        "mnt-saf",
		AccountID: "acc-saf",
		VFSPath:   "/quark",
		Letter:    "Z:",
		Profile:   vfs.ProfileStream,
	}
	_ = rt.Store().SaveMount(ctx, mnt)
	if err := rt.VFS().Mount(mnt, drv); err != nil {
		t.Fatal(err)
	}
	_, _ = rt.PlatformManager().Mount(ctx, platform.MountRequest{
		MountID: mnt.ID,
		Letter:  mnt.Letter,
		VFSPath: mnt.VFSPath,
	})

	call := func(req BridgeRequest) map[string]any {
		t.Helper()
		b, _ := json.Marshal(req)
		raw := rt.CallJSON(string(b))
		var env struct {
			OK    bool           `json:"ok"`
			Error string         `json:"err"`
			Data  map[string]any `json:"d"`
		}
		if err := json.Unmarshal([]byte(raw), &env); err != nil {
			t.Fatalf("解析响应失败 (%s): %v", raw, err)
		}
		if !env.OK {
			t.Fatalf("Call(%s) 返回失败: %s", req.Op, raw)
		}
		return env.Data
	}

	// 3a. queryRoots + health 30s 自愈探针。
	rootsData := call(BridgeRequest{Op: "roots"})
	rootsArr, _ := rootsData["roots"].([]any)
	if len(rootsArr) != 1 {
		t.Fatalf("期望 1 个 SAF Root，实际=%v", rootsData)
	}
	healthData := call(BridgeRequest{Op: "health"})
	if healthData["alive"] != true || healthData["vault_unlocked"] != true {
		t.Fatalf("健康探针状态异常: %v", healthData)
	}

	// 3b. 新建子目录 -> 写入暂存文件并流式 commit_write -> 重命名 -> 移动 -> 删除。
	dirDoc := call(BridgeRequest{
		Op:       "create",
		ParentID: "/quark",
		MIME:     SAFMimeTypeDir,
		Name:     "微信接收",
	})
	if dirDoc["id"] != "/quark/微信接收" || dirDoc["m"] != SAFMimeTypeDir {
		t.Fatalf("新建 SAF 目录返回异常: %v", dirDoc)
	}

	fileDoc := call(BridgeRequest{
		Op:       "create",
		ParentID: "/quark",
		MIME:     "text/markdown",
		Name:     "draft.md",
	})
	stageFile := filepath.Join(tmp, "cache", "saf_write_01.tmp")
	wantPayload := []byte("写入自 WPS Android DocumentsProvider 流")
	if err := os.WriteFile(stageFile, wantPayload, 0o600); err != nil {
		t.Fatal(err)
	}
	writtenDoc := call(BridgeRequest{
		Op:          "commit_write",
		DocID:       fileDoc["id"].(string),
		StageFile:   stageFile,
		DeleteStage: true,
	})
	if int64(writtenDoc["sz"].(float64)) != int64(len(wantPayload)) {
		t.Fatalf("commit_write 后文件大小不符: %v", writtenDoc)
	}
	if _, stErr := os.Stat(stageFile); !os.IsNotExist(stErr) {
		t.Fatalf("DeleteStage=true 应在上传完成后清理本地暂存文件")
	}

	renamedDoc := call(BridgeRequest{
		Op:    "rename",
		DocID: "/quark/draft.md",
		Name:  "final.md",
	})
	if renamedDoc["id"] != "/quark/final.md" {
		t.Fatalf("rename 返回新 DocID 异常: %v", renamedDoc)
	}

	movedDoc := call(BridgeRequest{
		Op:          "move",
		DocID:       "/quark/final.md",
		TargetDirID: "/quark/微信接收",
	})
	if movedDoc["id"] != "/quark/微信接收/final.md" {
		t.Fatalf("move 返回新 DocID 异常: %v", movedDoc)
	}

	// 3c. >4GB (5GiB) 视频文件 open_read 签发本机直连流 URL 并精确读取末尾字节窗口。
	readInfo := call(BridgeRequest{
		Op:    "open_read",
		DocID: "/quark/4k_bluray.mkv",
	})
	if int64(readInfo["sz"].(float64)) != fiveGiB {
		t.Fatalf("5GiB 文件大小被截断: %v", readInfo)
	}
	streamURL, _ := readInfo["stream_url"].(string)
	tailStart := fiveGiB - 512
	req, _ := http.NewRequest(http.MethodGet, streamURL, nil)
	req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", tailStart, fiveGiB-1))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	tailBytes, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusPartialContent || len(tailBytes) != 512 || tailBytes[0] != byte(tailStart%251) {
		t.Fatalf("5GiB 末尾 Range 流读取异常: status=%d len=%d", resp.StatusCode, len(tailBytes))
	}

	// 3d. 删除文档并验证提示更新。
	_ = call(BridgeRequest{Op: "remove", DocID: "/quark/微信接收/final.md"})
	hintsRes := call(BridgeRequest{
		Op: "update_hints",
		Hints: RuntimeHints{
			Manufacturer:        "HUAWEI",
			Brand:               "HUAWEI",
			BatteryUnrestricted: true,
			ForegroundService:   true,
		},
	})
	if hintsRes["rom_guide"] == nil {
		t.Fatalf("update_hints 未返回匹配的 ROM 保活向导: %v", hintsRes)
	}
}

func TestPreflightAndroidPermissionsAndHints(t *testing.T) {
	mgr := NewManager(RuntimeHints{
		Manufacturer:           "Xiaomi",
		Brand:                  "Redmi",
		SDKInt:                 34,
		BatteryUnrestricted:    false,
		ForegroundService:      true,
		NotificationsGranted:   false,
		StorageAllFilesGranted: false,
	})
	rep, err := mgr.PreflightCheck(context.Background())
	if err != nil {
		t.Fatalf("PreflightCheck 失败: %v", err)
	}
	findItem := func(key string) (platform.PreflightItem, bool) {
		for _, it := range rep.Items {
			if it.Key == key {
				return it, true
			}
		}
		return platform.PreflightItem{}, false
	}

	notif, ok := findItem("android_notifications")
	if !ok || notif.Status != platform.StatusWarn {
		t.Fatalf("SDK 34 未授通知权时 android_notifications 应为 warn，实际: ok=%v item=%+v", ok, notif)
	}
	stItem, ok := findItem("android_local_storage")
	if !ok || stItem.Status != platform.StatusWarn {
		t.Fatalf("未授权本地存储时 android_local_storage 应为 warn，实际: ok=%v item=%+v", ok, stItem)
	}

	mgr.UpdateHints(RuntimeHints{
		Manufacturer:           "Xiaomi",
		Brand:                  "Redmi",
		SDKInt:                 34,
		BatteryUnrestricted:    true,
		ForegroundService:      true,
		NotificationsGranted:   true,
		StorageAllFilesGranted: true,
		ExternalDownloadsDir:   filepath.Join(t.TempDir(), "dl"),
	})
	repGranted, err := mgr.PreflightCheck(context.Background())
	if err != nil {
		t.Fatalf("授予权限后 PreflightCheck 失败: %v", err)
	}
	findGranted := func(key string) (platform.PreflightItem, bool) {
		for _, it := range repGranted.Items {
			if it.Key == key {
				return it, true
			}
		}
		return platform.PreflightItem{}, false
	}
	if it, ok := findGranted("android_notifications"); !ok || it.Status != platform.StatusOK {
		t.Fatalf("授通知权后 android_notifications 应为 ok，实际: %+v", it)
	}
	if it, ok := findGranted("android_local_storage"); !ok || it.Status != platform.StatusOK {
		t.Fatalf("授存储权后 android_local_storage 应为 ok，实际: %+v", it)
	}
	if it, ok := findGranted("android_battery_keepalive"); !ok || it.Status != platform.StatusOK {
		t.Fatalf("加入省电白名单后 android_battery_keepalive 应为 ok，实际: %+v", it)
	}

	vault.ClearAndroidHardwareKEK()
	tmp := t.TempDir()
	extDL := filepath.Join(tmp, "ext_downloads")
	origEnv, hadEnv := os.LookupEnv("ROCKPAN_ANDROID_DOWNLOADS_DIR")
	t.Cleanup(func() {
		if hadEnv {
			_ = os.Setenv("ROCKPAN_ANDROID_DOWNLOADS_DIR", origEnv)
		} else {
			_ = os.Unsetenv("ROCKPAN_ANDROID_DOWNLOADS_DIR")
		}
	})
	rt := NewRuntime()
	t.Cleanup(func() {
		_ = rt.Stop()
		vault.ClearAndroidHardwareKEK()
	})
	seedB64 := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0x24}, 32))
	if _, err := rt.Start(StartConfig{
		DataDir:              filepath.Join(tmp, "data"),
		CacheDir:             filepath.Join(tmp, "cache"),
		ExternalDownloadsDir: extDL,
		KeystoreSeedB64:      seedB64,
		Hints: RuntimeHints{
			SDKInt:                 34,
			NotificationsGranted:   true,
			StorageAllFilesGranted: true,
		},
	}); err != nil {
		t.Fatalf("带 ExternalDownloadsDir 启动 Runtime 失败: %v", err)
	}
	if fi, err := os.Stat(extDL); err != nil || !fi.IsDir() {
		t.Fatalf("Start 后应自动创建 ExternalDownloadsDir，实际 err=%v", err)
	}
	if got := os.Getenv("ROCKPAN_ANDROID_DOWNLOADS_DIR"); got != filepath.Clean(extDL) {
		t.Fatalf("ROCKPAN_ANDROID_DOWNLOADS_DIR = %q, want %q", got, filepath.Clean(extDL))
	}
}

func startPhotoBackupTestRuntime(t *testing.T) (*Runtime, *fakedriver.FakeDriver, string) {
	t.Helper()
	vault.ClearAndroidHardwareKEK()
	tmp := t.TempDir()
	rt := NewRuntime()
	t.Cleanup(func() {
		_ = rt.Stop()
		vault.ClearAndroidHardwareKEK()
	})

	seedB64 := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0x55}, 32))
	autoRestore := false
	if _, err := rt.Start(StartConfig{
		DataDir:           filepath.Join(tmp, "data"),
		CacheDir:          filepath.Join(tmp, "cache"),
		KeystoreSeedB64:   seedB64,
		AutoRestoreMounts: &autoRestore,
		Hints: RuntimeHints{
			Manufacturer: "Google",
			Brand:        "Pixel",
			SDKInt:       34,
		},
	}); err != nil {
		t.Fatalf("启动测试 Runtime 失败: %v", err)
	}

	ctx := context.Background()
	const accID = "acc-photo-test"
	if err := rt.Store().SaveAccountWithCredential(ctx, store.Account{
		ID:            accID,
		Driver:        "Quark",
		Label:         "相册备份测试盘",
		PrimaryDriver: "Quark",
		Status:        "ok",
	}, store.Credential{
		AccountID: accID,
		Cipher:    []byte{1, 2, 3, 4},
		Nonce:     []byte("123456789012"),
	}); err != nil {
		t.Fatal(err)
	}
	drv := fakedriver.New(accID, "Quark", nil)
	mnt := store.Mount{
		ID:        "mnt-photo-test",
		AccountID: accID,
		VFSPath:   "/quark",
		Profile:   vfs.ProfileStream,
	}
	if err := rt.Store().SaveMount(ctx, mnt); err != nil {
		t.Fatal(err)
	}
	if err := rt.VFS().Mount(mnt, drv); err != nil {
		t.Fatal(err)
	}

	albumDir := filepath.Join(tmp, "DCIM", "Camera")
	if err := os.MkdirAll(albumDir, 0o755); err != nil {
		t.Fatal(err)
	}
	return rt, drv, albumDir
}

func callBridgeMap(t *testing.T, rt *Runtime, req BridgeRequest) map[string]any {
	t.Helper()
	b, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	raw := rt.CallJSON(string(b))
	var env struct {
		OK    bool           `json:"ok"`
		Error string         `json:"err"`
		Data  map[string]any `json:"d"`
	}
	if err := json.Unmarshal([]byte(raw), &env); err != nil {
		t.Fatalf("解析桥接响应失败 (%s): %v", raw, err)
	}
	if !env.OK {
		t.Fatalf("CallJSON(%s) 失败: %s", req.Op, raw)
	}
	return env.Data
}

func TestPhotoBackupPowerAndNetworkGating(t *testing.T) {
	ctx := context.Background()
	rt, drv, albumDir := startPhotoBackupTestRuntime(t)

	// 写入混合媒体与非媒体文件（.txt / .tmp 应被扩展名过滤器忽略）
	if err := os.WriteFile(filepath.Join(albumDir, "IMG_001.jpg"), []byte("jpeg-bytes-1"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(albumDir, "VID_002.mp4"), []byte("mp4-bytes-2"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(albumDir, "notes.txt"), []byte("ignore-text"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(albumDir, "IMG_003.jpg.tmp"), []byte("ignore-tmp"), 0o600); err != nil {
		t.Fatal(err)
	}

	srcJSON, _ := json.Marshal([]string{albumDir})
	cfg, err := rt.Store().SaveMobilePhotoBackup(ctx, store.MobilePhotoBackupConfig{
		ID:             "mpb-gate-1",
		AccountID:      "acc-photo-test",
		TargetDir:      "/quark/CameraBackup",
		SourceDirsJSON: string(srcJSON),
		WifiOnly:       true,
		ChargingOnly:   true,
		BatteryMinPct:  30,
		IntervalMin:    30,
		Enabled:        false,
	})
	if err != nil {
		t.Fatal(err)
	}

	// 1. 未启用时应优雅跳过
	disabledTick := callBridgeMap(t, rt, BridgeRequest{Op: "photo_backup_tick"})
	if disabledTick["blocked_reason"] != "disabled" || int(disabledTick["uploaded"].(float64)) != 0 {
		t.Fatalf("未启用时应返回 disabled 跳过: %v", disabledTick)
	}

	// 开启开关
	cfg.Enabled = true
	if _, err := rt.Store().SaveMobilePhotoBackup(ctx, cfg); err != nil {
		t.Fatal(err)
	}

	// 2. 蜂窝/计费网络拦截
	meteredTrue := true
	callBridgeMap(t, rt, BridgeRequest{Op: "set_network", NetworkType: NetworkTypeCellular, IsMetered: &meteredTrue})
	chargingTrue := true
	highBatt := 90
	callBridgeMap(t, rt, BridgeRequest{Op: "set_power", Charging: &chargingTrue, BatteryPct: &highBatt})

	wifiBlockedTick := callBridgeMap(t, rt, BridgeRequest{Op: "photo_backup_tick"})
	if wifiBlockedTick["blocked_reason"] != "wifi_only" || int(wifiBlockedTick["uploaded"].(float64)) != 0 {
		t.Fatalf("蜂窝网络下应被仅 Wi-Fi 拦截: %v", wifiBlockedTick)
	}

	// 3. 切回 Wi-Fi 但未充电拦截
	meteredFalse := false
	callBridgeMap(t, rt, BridgeRequest{Op: "set_network", NetworkType: NetworkTypeWiFi, IsMetered: &meteredFalse})
	chargingFalse := false
	callBridgeMap(t, rt, BridgeRequest{Op: "set_power", Charging: &chargingFalse, BatteryPct: &highBatt})

	notChargingTick := callBridgeMap(t, rt, BridgeRequest{Op: "photo_backup_tick"})
	if notChargingTick["blocked_reason"] != "not_charging" || int(notChargingTick["uploaded"].(float64)) != 0 {
		t.Fatalf("未充电时应被 ChargingOnly 拦截: %v", notChargingTick)
	}

	// 4. 已充电但低电量拦截 (15% < 30%)
	lowBatt := 15
	callBridgeMap(t, rt, BridgeRequest{Op: "set_power", Charging: &chargingTrue, BatteryPct: &lowBatt})
	lowBattTick := callBridgeMap(t, rt, BridgeRequest{Op: "photo_backup_tick"})
	if lowBattTick["blocked_reason"] != "low_battery" || int(lowBattTick["uploaded"].(float64)) != 0 {
		t.Fatalf("低电量时应被 BatteryMinPct 拦截: %v", lowBattTick)
	}

	// 5. 全部条件满足：Wi-Fi + 充电 + 85% 电量，仅上传 2 个媒体文件
	okBatt := 85
	pwrSnap := callBridgeMap(t, rt, BridgeRequest{Op: "set_power", Charging: &chargingTrue, BatteryPct: &okBatt})
	if pwrSnap["charging"] != true || int(pwrSnap["battery_pct"].(float64)) != 85 {
		t.Fatalf("set_power 返回快照异常: %v", pwrSnap)
	}

	okTick := callBridgeMap(t, rt, BridgeRequest{Op: "photo_backup_tick"})
	if int(okTick["uploaded"].(float64)) != 2 || int(okTick["skipped"].(float64)) != 0 {
		t.Fatalf("满足条件后应上传 2 个媒体文件: %v", okTick)
	}

	// 校验远端仅存在媒体文件
	remoteEntries, err := drv.List(ctx, "/CameraBackup")
	if err != nil || len(remoteEntries) != 2 {
		t.Fatalf("远端备份目录应仅包含 2 个媒体文件: entries=%+v err=%v", remoteEntries, err)
	}
	if _, err := drv.Stat(ctx, "/CameraBackup/notes.txt"); err == nil {
		t.Fatalf("非媒体文件 notes.txt 不应被上传")
	}

	updatedCfg, err := rt.Store().GetMobilePhotoBackup(ctx)
	if err != nil || updatedCfg.UploadedCount != 2 || updatedCfg.LastErr != "" {
		t.Fatalf("统计字段更新异常: %+v err=%v", updatedCfg, err)
	}
}

func TestPhotoBackupIncrementalDeduplicationAndConcurrency(t *testing.T) {
	ctx := context.Background()
	rt, drv, albumDir := startPhotoBackupTestRuntime(t)

	subDir := filepath.Join(albumDir, "2026")
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		t.Fatal(err)
	}
	photo1 := filepath.Join(albumDir, "a.png")
	photo2 := filepath.Join(subDir, "b.heic")
	if err := os.WriteFile(photo1, []byte("png-v1"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(photo2, []byte("heic-v1"), 0o600); err != nil {
		t.Fatal(err)
	}

	// 故意将库中 SourceDirs 留空或指向别处，验证测试 SourceDirs 注入覆盖生效
	if _, err := rt.Store().SaveMobilePhotoBackup(ctx, store.MobilePhotoBackupConfig{
		ID:             "mpb-dedup-1",
		AccountID:      "acc-photo-test",
		TargetDir:      "/quark/MobilePhotos",
		SourceDirsJSON: "[]",
		WifiOnly:       true,
		ChargingOnly:   false,
		BatteryMinPct:  20,
		IntervalMin:    30,
		Enabled:        true,
	}); err != nil {
		t.Fatal(err)
	}

	cfgResp := callBridgeMap(t, rt, BridgeRequest{Op: "photo_backup_config"})
	if cfgResp["configured"] != true || cfgResp["enabled"] != true {
		t.Fatalf("photo_backup_config 返回异常: %v", cfgResp)
	}

	meteredFalse := false
	callBridgeMap(t, rt, BridgeRequest{Op: "set_network", NetworkType: NetworkTypeWiFi, IsMetered: &meteredFalse})
	chargingFalse := false
	battPct := 75
	callBridgeMap(t, rt, BridgeRequest{Op: "set_power", Charging: &chargingFalse, BatteryPct: &battPct})

	// 第一次 tick（注入 SourceDirs）应上传 2 个文件并写入 backup_state
	tick1 := callBridgeMap(t, rt, BridgeRequest{
		Op:         "photo_backup_tick",
		SourceDirs: []string{albumDir},
	})
	if int(tick1["uploaded"].(float64)) != 2 || int(tick1["skipped"].(float64)) != 0 {
		t.Fatalf("首次增量备份期望 uploaded=2 skipped=0，实际=%v", tick1)
	}

	stateKey := "mobile-photo:mpb-dedup-1"
	stA, err := rt.Store().GetBackupState(ctx, stateKey, "a.png")
	if err != nil || stA.Size != int64(len("png-v1")) {
		t.Fatalf("backup_state 未记录 a.png: %+v err=%v", stA, err)
	}

	// 第二次 tick：无变更应全部跳过
	tick2 := callBridgeMap(t, rt, BridgeRequest{
		Op:         "photo_backup_tick",
		SourceDirs: []string{albumDir},
	})
	if int(tick2["uploaded"].(float64)) != 0 || int(tick2["skipped"].(float64)) != 2 {
		t.Fatalf("第二次 tick 应增量跳过已上传文件: %v", tick2)
	}

	// 修改 a.png 内容与时间并新增 c.webp -> 第三次 tick 应仅传 2 个（a.png 更新 + c.webp 新增），跳过 1 个（b.heic）
	if err := os.WriteFile(photo1, []byte("png-v2-modified-content"), 0o600); err != nil {
		t.Fatal(err)
	}
	newTime := time.Now().Add(2 * time.Minute)
	_ = os.Chtimes(photo1, newTime, newTime)
	if err := os.WriteFile(filepath.Join(albumDir, "c.webp"), []byte("webp-new"), 0o600); err != nil {
		t.Fatal(err)
	}

	tick3 := callBridgeMap(t, rt, BridgeRequest{
		Op:         "photo_backup_tick",
		SourceDirs: []string{albumDir},
	})
	if int(tick3["uploaded"].(float64)) != 2 || int(tick3["skipped"].(float64)) != 1 {
		t.Fatalf("第三次增量备份期望 uploaded=2 skipped=1，实际=%v", tick3)
	}

	// 验证远端文件已是最新版本
	lk, err := drv.ResolveLink(ctx, "/MobilePhotos/a.png", make(http.Header))
	if err != nil {
		t.Fatal(err)
	}
	rc, err := lk.OpenRange(ctx, 0, -1)
	if err != nil {
		t.Fatal(err)
	}
	remoteData, _ := io.ReadAll(rc)
	_ = rc.Close()
	if string(remoteData) != "png-v2-modified-content" {
		t.Fatalf("远端更新后内容不符: %q", string(remoteData))
	}

	// 并发测试 set_power / set_network / photo_backup_tick 无数据竞争
	var wg sync.WaitGroup
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			p := 60 + idx
			c := idx%2 == 0
			_ = callBridgeMap(t, rt, BridgeRequest{Op: "set_power", Charging: &c, BatteryPct: &p})
			_ = callBridgeMap(t, rt, BridgeRequest{Op: "photo_backup_tick", SourceDirs: []string{albumDir}})
		}(i)
	}
	wg.Wait()
}

func TestEnsureProcessTempDirSetsEnvWhenForced(t *testing.T) {
	t.Setenv("TMPDIR", "")
	t.Setenv("SQLITE_TMPDIR", "")
	baseDir := t.TempDir()

	got := ensureProcessTempDir(baseDir, true)
	want := filepath.Join(baseDir, "sqlite-tmp")
	if got != want {
		t.Fatalf("ensureProcessTempDir 返回值不符: 期望=%q 实际=%q", want, got)
	}
	if st, err := os.Stat(want); err != nil || !st.IsDir() {
		t.Fatalf("未创建临时目录 %q: err=%v", want, err)
	}
	if os.Getenv("TMPDIR") != want || os.Getenv("SQLITE_TMPDIR") != want {
		t.Fatalf("环境变量未正确写入: TMPDIR=%q SQLITE_TMPDIR=%q", os.Getenv("TMPDIR"), os.Getenv("SQLITE_TMPDIR"))
	}
}

func TestAndroidMasterPasswordColdStartLockedThenUnlock(t *testing.T) {
	vault.ClearAndroidHardwareKEK()
	tmp := t.TempDir()
	dataDir := filepath.Join(tmp, "data")
	cacheDir := filepath.Join(tmp, "cache")
	seedB64 := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0x5A}, 32))
	const masterPwd = "AndroidMasterPwd#2026"

	// 1. 首次启动初始化带主密码的 Vault 并写入持久化 SQLite。
	rt1 := NewRuntime()
	t.Cleanup(func() {
		_ = rt1.Stop()
		vault.ClearAndroidHardwareKEK()
	})
	if _, err := rt1.Start(StartConfig{
		DataDir:          dataDir,
		CacheDir:         cacheDir,
		KeystoreSeedB64:  seedB64,
		MasterPassphrase: masterPwd,
	}); err != nil {
		t.Fatalf("首次初始化带主密码 Android 核心失败: %v", err)
	}
	if err := rt1.Stop(); err != nil {
		t.Fatalf("停止首次运行栈失败: %v", err)
	}

	// 2. 模拟冷启动：不传 MasterPassphrase，必须保持锁定态而非启动失败。
	rt2 := NewRuntime()
	t.Cleanup(func() {
		_ = rt2.Stop()
	})
	snap, err := rt2.Start(StartConfig{
		DataDir:         dataDir,
		CacheDir:        cacheDir,
		KeystoreSeedB64: seedB64,
	})
	if err != nil {
		t.Fatalf("开启主密码后不传密码冷启动不应失败: %v", err)
	}
	apiBase, _ := snap["api_base_url"].(string)
	apiToken, _ := snap["api_token"].(string)
	if apiBase == "" || apiToken == "" {
		t.Fatalf("冷启动锁定态应正常返回本机 API 端点: %+v", snap)
	}

	httpCli := &http.Client{Timeout: 5 * time.Second}
	doNative := func(method, path, body string) (*http.Response, []byte) {
		t.Helper()
		var rdr io.Reader
		if body != "" {
			rdr = strings.NewReader(body)
		}
		req, rErr := http.NewRequest(method, apiBase+path, rdr)
		if rErr != nil {
			t.Fatal(rErr)
		}
		req.Header.Set("Authorization", "Bearer "+apiToken)
		req.Header.Set("X-RockPan-Client", "android-native")
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		resp, dErr := httpCli.Do(req)
		if dErr != nil {
			t.Fatal(dErr)
		}
		raw, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		return resp, raw
	}

	// 锁定态下 /api/vault/status 返回 locked=true，业务接口返回 423 Locked。
	stResp, stRaw := doNative(http.MethodGet, "/api/vault/status", "")
	if stResp.StatusCode != http.StatusOK {
		t.Fatalf("锁定态 /api/vault/status 期望 200，实际=%d body=%s", stResp.StatusCode, string(stRaw))
	}
	var stDTO struct {
		HasMasterPassword bool `json:"has_master_password"`
		Unlocked          bool `json:"unlocked"`
		Locked            bool `json:"locked"`
	}
	if err := json.Unmarshal(stRaw, &stDTO); err != nil || !stDTO.HasMasterPassword || !stDTO.Locked || stDTO.Unlocked {
		t.Fatalf("冷启动期望锁定态且 has_master_password=true，实际=%+v raw=%s", stDTO, string(stRaw))
	}
	lockedResp, _ := doNative(http.MethodGet, "/api/accounts", "")
	if lockedResp.StatusCode != http.StatusLocked {
		t.Fatalf("锁定态访问业务接口期望 423，实际=%d", lockedResp.StatusCode)
	}

	// 3. 调用 /api/vault/unlock 输入正确主密码后成功解锁，业务接口恢复 200。
	ulResp, ulRaw := doNative(http.MethodPost, "/api/vault/unlock", fmt.Sprintf(`{"password":%q}`, masterPwd))
	if ulResp.StatusCode != http.StatusOK {
		t.Fatalf("/api/vault/unlock 解锁期望 200，实际=%d body=%s", ulResp.StatusCode, string(ulRaw))
	}
	if err := json.Unmarshal(ulRaw, &stDTO); err != nil || !stDTO.Unlocked || stDTO.Locked {
		t.Fatalf("解锁后期望 unlocked=true locked=false，实际=%+v raw=%s", stDTO, string(ulRaw))
	}
	accResp, accRaw := doNative(http.MethodGet, "/api/accounts", "")
	if accResp.StatusCode != http.StatusOK {
		t.Fatalf("解锁后访问 /api/accounts 期望 200，实际=%d body=%s", accResp.StatusCode, string(accRaw))
	}
}

func TestAndroidUnlockLockAutoMountRace(t *testing.T) {
	vault.ClearAndroidHardwareKEK()
	ctx := context.Background()
	tmp := t.TempDir()
	dataDir := filepath.Join(tmp, "data")
	cacheDir := filepath.Join(tmp, "cache")
	seedB64 := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0x6B}, 32))
	const masterPwd = "AndroidRaceMaster#2026"

	// 1. 构造可控百度网页会话上游：Init() 同步请求 /api/quota，用于确定性验证“恢复中锁定”与“解锁->锁定->再解锁”。
	var (
		phase           atomic.Int32
		inFlight        atomic.Int32
		maxInFlight     atomic.Int32
		ctxCanceledSeen atomic.Bool
		secondMountHits atomic.Int32
	)
	phase.Store(1)
	enteredPhase1 := make(chan struct{}, 1)
	enteredPhase2 := make(chan struct{}, 1)
	releasePhase2 := make(chan struct{})

	gatedUpstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/m2/api/quota" {
			secondMountHits.Add(1)
			_, _ = w.Write([]byte(`{"errno":0,"total":1000,"used":10}`))
			return
		}
		if r.URL.Path == "/m1/api/quota" {
			cur := inFlight.Add(1)
			for {
				prev := maxInFlight.Load()
				if cur <= prev || maxInFlight.CompareAndSwap(prev, cur) {
					break
				}
			}
			defer inFlight.Add(-1)

			switch phase.Load() {
			case 1:
				select {
				case enteredPhase1 <- struct{}{}:
				default:
				}
				<-r.Context().Done()
				ctxCanceledSeen.Store(true)
				return
			case 2:
				select {
				case enteredPhase2 <- struct{}{}:
				default:
				}
				select {
				case <-releasePhase2:
				case <-r.Context().Done():
					return
				}
				phase.Store(3)
			}
			_, _ = w.Write([]byte(`{"errno":0,"total":1000,"used":10}`))
			return
		}
		_, _ = w.Write([]byte(`{"errno":0,"list":[]}`))
	}))
	defer gatedUpstream.Close()

	// 2. 初始化带主密码与两个 AutoMount=true 账号的 Android 运行库，随后停止进入锁定冷启动。
	rt1 := NewRuntime()
	t.Cleanup(func() {
		_ = rt1.Stop()
		vault.ClearAndroidHardwareKEK()
	})
	autoFalse := false
	if _, err := rt1.Start(StartConfig{
		DataDir:           dataDir,
		CacheDir:          cacheDir,
		KeystoreSeedB64:   seedB64,
		MasterPassphrase:  masterPwd,
		AutoRestoreMounts: &autoFalse,
	}); err != nil {
		t.Fatalf("初始化 Android Runtime 失败: %v", err)
	}
	seedBaidu := func(accID, mntID, vfsPath, basePrefix string) {
		addRaw, _ := json.Marshal(map[string]any{
			"auth_mode":             "web_cookie",
			"bduss":                 "bd_" + accID,
			"stoken":                "st_" + accID,
			"bdstoken":              "bds_" + accID,
			"pan_base_url":          gatedUpstream.URL + basePrefix,
			"pcs_download_base_url": gatedUpstream.URL + basePrefix,
			"pcs_upload_base_url":   gatedUpstream.URL + basePrefix,
		})
		cipherBlob, nonce, sErr := rt1.vlt.SealCredential(accID, addRaw)
		if sErr != nil {
			t.Fatal(sErr)
		}
		if sErr := rt1.Store().SaveAccountWithCredential(ctx, store.Account{
			ID:            accID,
			Driver:        baidu.DriverName,
			Label:         accID,
			PrimaryDriver: baidu.DriverName,
			Status:        "ok",
		}, store.Credential{
			AccountID: accID,
			Cipher:    cipherBlob,
			Nonce:     nonce,
		}); sErr != nil {
			t.Fatal(sErr)
		}
		if sErr := rt1.Store().SaveMount(ctx, store.Mount{
			ID:        mntID,
			AccountID: accID,
			VFSPath:   vfsPath,
			Profile:   vfs.ProfileDocs,
			AutoMount: true,
			LinkMode:  "proxy",
		}); sErr != nil {
			t.Fatal(sErr)
		}
	}
	seedBaidu("acc-and-race-1", "mnt-and-race-1", "/andrace1", "/m1")
	seedBaidu("acc-and-race-2", "mnt-and-race-2", "/andrace2", "/m2")
	if err := rt1.Stop(); err != nil {
		t.Fatalf("停止初始 Runtime 失败: %v", err)
	}

	// 3. 锁定态冷启动，启用自动挂载恢复。
	rt2 := NewRuntime()
	t.Cleanup(func() { _ = rt2.Stop() })
	snap, err := rt2.Start(StartConfig{
		DataDir:         dataDir,
		CacheDir:        cacheDir,
		KeystoreSeedB64: seedB64,
	})
	if err != nil {
		t.Fatalf("Android 锁定冷启动失败: %v", err)
	}
	apiBase, _ := snap["api_base_url"].(string)
	apiToken, _ := snap["api_token"].(string)
	httpCli := &http.Client{Timeout: 10 * time.Second}
	doNative := func(method, path, body string) (*http.Response, []byte) {
		t.Helper()
		var rdr io.Reader
		if body != "" {
			rdr = strings.NewReader(body)
		}
		req, rErr := http.NewRequest(method, apiBase+path, rdr)
		if rErr != nil {
			t.Fatal(rErr)
		}
		req.Header.Set("Authorization", "Bearer "+apiToken)
		req.Header.Set("X-RockPan-Client", "android-native")
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		resp, dErr := httpCli.Do(req)
		if dErr != nil {
			t.Fatal(dErr)
		}
		raw, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		return resp, raw
	}

	// (a) 首次解锁进入异步恢复 -> 立即触发手动锁定：锁定取消并等待恢复退出，跳过后续挂载且锁后 VFS 零挂载残留。
	if resp, raw := doNative(http.MethodPost, "/api/vault/unlock", fmt.Sprintf(`{"password":%q}`, masterPwd)); resp.StatusCode != http.StatusOK {
		t.Fatalf("首次解锁失败: %d %s", resp.StatusCode, string(raw))
	}
	select {
	case <-enteredPhase1:
	case <-time.After(5 * time.Second):
		t.Fatalf("等待首次自动挂载进入上游超时")
	}
	if resp, raw := doNative(http.MethodPost, "/api/vault/lock", `{}`); resp.StatusCode != http.StatusOK {
		t.Fatalf("恢复进行中手动锁定失败: %d %s", resp.StatusCode, string(raw))
	}
	waitCancel := time.Now().Add(2 * time.Second)
	for time.Now().Before(waitCancel) && !ctxCanceledSeen.Load() {
		time.Sleep(15 * time.Millisecond)
	}
	if !ctxCanceledSeen.Load() {
		t.Fatalf("Android OnVaultLocked 应取消在途自动挂载恢复上下文")
	}
	if hits := secondMountHits.Load(); hits != 0 {
		t.Fatalf("锁定取消后不应继续激活后续挂载 mnt-and-race-2，实际 hits=%d", hits)
	}
	if mounts := rt2.VFS().ListMounts(); len(mounts) != 0 {
		t.Fatalf("锁定后 VFS 应零挂载残留，实际=%d", len(mounts))
	}
	if rt2.apiSrv.IsAutoMountInProgress() {
		t.Fatalf("锁定后 autoMountInProgress 必须为 false")
	}

	// (b) 二次解锁：恢复暂停期间 autoMountInProgress 保持 true，放行后仅挂载 1 次且无并发重复。
	phase.Store(2)
	if resp, raw := doNative(http.MethodPost, "/api/vault/unlock", fmt.Sprintf(`{"password":%q}`, masterPwd)); resp.StatusCode != http.StatusOK {
		t.Fatalf("二次解锁失败: %d %s", resp.StatusCode, string(raw))
	}
	select {
	case <-enteredPhase2:
	case <-time.After(5 * time.Second):
		t.Fatalf("等待二次自动挂载进入上游超时")
	}
	if !rt2.apiSrv.IsAutoMountInProgress() {
		t.Fatalf("二次解锁恢复进行中，autoMountInProgress 不得过早清零")
	}

	close(releasePhase2)
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) && rt2.apiSrv.IsAutoMountInProgress() {
		time.Sleep(40 * time.Millisecond)
	}
	if rt2.apiSrv.IsAutoMountInProgress() {
		t.Fatalf("二次解锁恢复完成后 autoMountInProgress 应归零")
	}
	if got := maxInFlight.Load(); got != 1 {
		t.Fatalf("解锁->锁定->再解锁不得并发重复挂载，期望 maxInFlight=1，实际=%d", got)
	}
	if mounts := rt2.VFS().ListMounts(); len(mounts) != 2 {
		t.Fatalf("二次解锁后期望恢复 2 个挂载，实际=%+v", mounts)
	}
}

func TestAndroidVaultLockBoundedWaitAndAbortOnTimeout(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	cacheDir := t.TempDir()
	seedB64 := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0x4b}, 32))
	const masterPwd = "Android-LockWait-2026!"

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/quota":
			_, _ = w.Write([]byte(`{"errno":0,"total":1000,"used":10}`))
		default:
			_, _ = w.Write([]byte(`{"errno":0,"list":[]}`))
		}
	}))
	defer upstream.Close()

	rt1 := NewRuntime()
	t.Cleanup(func() {
		_ = rt1.Stop()
		vault.ClearAndroidHardwareKEK()
	})
	autoFalse := false
	if _, err := rt1.Start(StartConfig{
		DataDir:           dataDir,
		CacheDir:          cacheDir,
		KeystoreSeedB64:   seedB64,
		MasterPassphrase:  masterPwd,
		AutoRestoreMounts: &autoFalse,
	}); err != nil {
		t.Fatalf("初始化 Android Runtime 失败: %v", err)
	}
	addRaw, _ := json.Marshal(map[string]any{
		"auth_mode":             "web_cookie",
		"bduss":                 "bd_and_wait",
		"stoken":                "st_and_wait",
		"bdstoken":              "bds_and_wait",
		"pan_base_url":          upstream.URL,
		"pcs_download_base_url": upstream.URL,
		"pcs_upload_base_url":   upstream.URL,
	})
	cipherBlob, nonce, err := rt1.vlt.SealCredential("acc-and-wait-1", addRaw)
	if err != nil {
		t.Fatal(err)
	}
	if err := rt1.Store().SaveAccountWithCredential(ctx, store.Account{
		ID:            "acc-and-wait-1",
		Driver:        baidu.DriverName,
		Label:         "acc-and-wait-1",
		PrimaryDriver: baidu.DriverName,
		Status:        "ok",
	}, store.Credential{
		AccountID: "acc-and-wait-1",
		Cipher:    cipherBlob,
		Nonce:     nonce,
	}); err != nil {
		t.Fatal(err)
	}
	if err := rt1.Store().SaveMount(ctx, store.Mount{
		ID:        "mnt-and-wait-1",
		AccountID: "acc-and-wait-1",
		VFSPath:   "/andwait1",
		Profile:   vfs.ProfileDocs,
		AutoMount: true,
		LinkMode:  "proxy",
	}); err != nil {
		t.Fatal(err)
	}
	if err := rt1.Stop(); err != nil {
		t.Fatal(err)
	}

	var phase atomic.Int32
	phase.Store(1)

	entered1 := make(chan struct{}, 1)
	release1 := make(chan struct{})
	var release1Once sync.Once
	unblock1 := func() { release1Once.Do(func() { close(release1) }) }
	t.Cleanup(unblock1)
	var exited1 atomic.Bool

	entered2 := make(chan struct{}, 1)
	release2 := make(chan struct{})
	var release2Once sync.Once
	unblock2 := func() { release2Once.Do(func() { close(release2) }) }
	t.Cleanup(unblock2)

	rt2 := NewRuntime()
	t.Cleanup(func() { _ = rt2.Stop() })
	snap, err := rt2.Start(StartConfig{
		DataDir:              dataDir,
		CacheDir:             cacheDir,
		KeystoreSeedB64:      seedB64,
		vaultLockWaitTimeout: 180 * time.Millisecond,
		activateMountHook: func(callCtx context.Context, m store.Mount, next func(context.Context, store.Mount) error) error {
			switch phase.Load() {
			case 1:
				select {
				case entered1 <- struct{}{}:
				default:
				}
				<-release1
				exited1.Store(true)
				return callCtx.Err()
			case 2:
				select {
				case entered2 <- struct{}{}:
				default:
				}
				<-release2
				return callCtx.Err()
			default:
				return next(callCtx, m)
			}
		},
	})
	if err != nil {
		t.Fatalf("Android 锁定冷启动失败: %v", err)
	}
	apiBase, _ := snap["api_base_url"].(string)
	apiToken, _ := snap["api_token"].(string)
	httpCli := &http.Client{Timeout: 10 * time.Second}
	doNative := func(method, path, body string) (*http.Response, []byte) {
		t.Helper()
		var rdr io.Reader
		if body != "" {
			rdr = strings.NewReader(body)
		}
		req, rErr := http.NewRequest(method, apiBase+path, rdr)
		if rErr != nil {
			t.Fatal(rErr)
		}
		req.Header.Set("Authorization", "Bearer "+apiToken)
		req.Header.Set("X-RockPan-Client", "android-native")
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		resp, dErr := httpCli.Do(req)
		if dErr != nil {
			t.Fatal(dErr)
		}
		raw, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		return resp, raw
	}

	// (a) 旧恢复未退出前 /api/vault/lock 不得提前返回；释放退出后才锁箱并清理挂载。
	if resp, raw := doNative(http.MethodPost, "/api/vault/unlock", fmt.Sprintf(`{"password":%q}`, masterPwd)); resp.StatusCode != http.StatusOK {
		t.Fatalf("阶段 1 解锁失败: %d %s", resp.StatusCode, string(raw))
	}
	select {
	case <-entered1:
	case <-time.After(5 * time.Second):
		ms, lErr := rt2.Store().ListMounts(ctx)
		t.Fatalf("等待阶段 1 进入激活钩子超时 (unlocked=%v inProg=%v mounts=%d lErr=%v)", rt2.vlt.IsUnlocked(), rt2.apiSrv.IsAutoMountInProgress(), len(ms), lErr)
	}

	lockDone1 := make(chan int, 1)
	go func() {
		resp, _ := doNative(http.MethodPost, "/api/vault/lock", `{}`)
		lockDone1 <- resp.StatusCode
	}()
	select {
	case code := <-lockDone1:
		t.Fatalf("旧恢复未退出前 /api/vault/lock 不得提前返回，实际=%d", code)
	case <-time.After(70 * time.Millisecond):
	}
	unblock1()
	select {
	case code := <-lockDone1:
		if code != http.StatusOK {
			t.Fatalf("释放恢复后 /api/vault/lock 期望 200，实际=%d", code)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("等待阶段 1 /api/vault/lock 返回超时")
	}
	if !exited1.Load() || rt2.vlt.IsUnlocked() {
		t.Fatalf("锁定完成后期望恢复已退出且 Vault 已锁定: exited=%v unlocked=%v", exited1.Load(), rt2.vlt.IsUnlocked())
	}

	// (b) 恢复卡死超出等待上限时，/api/vault/lock 返回 503 且保持未锁态（无假锁定）。
	phase.Store(2)
	if resp, raw := doNative(http.MethodPost, "/api/vault/unlock", fmt.Sprintf(`{"password":%q}`, masterPwd)); resp.StatusCode != http.StatusOK {
		t.Fatalf("阶段 2 解锁失败: %d %s", resp.StatusCode, string(raw))
	}
	select {
	case <-entered2:
	case <-time.After(5 * time.Second):
		t.Fatalf("等待阶段 2 进入激活钩子超时")
	}
	if resp, raw := doNative(http.MethodPost, "/api/vault/lock", `{}`); resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("等待超时时 Android /api/vault/lock 期望 503，实际=%d %s", resp.StatusCode, string(raw))
	}
	if !rt2.vlt.IsUnlocked() {
		t.Fatalf("锁定超时中止后 Android Vault 必须保持未锁态")
	}
	// 首次 503 超时后立即再次锁定：旧恢复仍在途，必须继续等待并返回 503，绝不跳过在途挂载。
	if resp, raw := doNative(http.MethodPost, "/api/vault/lock", `{}`); resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("首次 503 后旧恢复仍在途，立即再次 Android /api/vault/lock 期望仍返回 503，实际=%d %s", resp.StatusCode, string(raw))
	}
	if !rt2.vlt.IsUnlocked() {
		t.Fatalf("二次 503 中止后 Android Vault 仍必须保持未锁态")
	}

	// (c) 503 超时后直接释放卡死且不先重试锁定，旧恢复协程退出必须主动将 autoMountInProgress 归零，随后再次锁定成功并可正常再解锁。
	unblock2()
	inProgDeadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(inProgDeadline) && rt2.apiSrv.IsAutoMountInProgress() {
		time.Sleep(20 * time.Millisecond)
	}
	if rt2.apiSrv.IsAutoMountInProgress() {
		t.Fatalf("503 超时后释放旧恢复协程退出，未重试锁定前 autoMountInProgress 应回归 false")
	}
	if resp, raw := doNative(http.MethodPost, "/api/vault/lock", `{}`); resp.StatusCode != http.StatusOK {
		t.Fatalf("卡死解除后再次锁定应成功，实际=%d %s", resp.StatusCode, string(raw))
	}
	if rt2.vlt.IsUnlocked() || len(rt2.VFS().ListMounts()) != 0 {
		t.Fatalf("锁定后期望 Vault 已锁且零挂载，实际 unlocked=%v mounts=%d", rt2.vlt.IsUnlocked(), len(rt2.VFS().ListMounts()))
	}

	phase.Store(3)
	if resp, raw := doNative(http.MethodPost, "/api/vault/unlock", fmt.Sprintf(`{"password":%q}`, masterPwd)); resp.StatusCode != http.StatusOK {
		t.Fatalf("再解锁失败: %d %s", resp.StatusCode, string(raw))
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) && len(rt2.VFS().ListMounts()) == 0 {
		time.Sleep(30 * time.Millisecond)
	}
	if len(rt2.VFS().ListMounts()) != 1 {
		t.Fatalf("再解锁后期望恢复 1 个挂载，实际=%d", len(rt2.VFS().ListMounts()))
	}
}

func TestAndroidRuntimeStopTimeoutAbortsAndRetriesCleanly(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	cacheDir := t.TempDir()
	seedB64 := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0x7c}, 32))

	// 1. 预置一条 AutoMount=true 的挂载记录（无主密码，冷启动直接解锁并进入后台恢复）。
	rtSeed := NewRuntime()
	t.Cleanup(func() {
		_ = rtSeed.Stop()
		vault.ClearAndroidHardwareKEK()
	})
	autoFalse := false
	if _, err := rtSeed.Start(StartConfig{
		DataDir:           dataDir,
		CacheDir:          cacheDir,
		KeystoreSeedB64:   seedB64,
		AutoRestoreMounts: &autoFalse,
	}); err != nil {
		t.Fatalf("初始化种子 Runtime 失败: %v", err)
	}
	cipherBlob, nonce, err := rtSeed.vlt.SealCredential("acc-stop-retry", []byte(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	if err := rtSeed.Store().SaveAccountWithCredential(ctx, store.Account{
		ID:            "acc-stop-retry",
		Driver:        "Fake",
		Label:         "Stop重试测试盘",
		PrimaryDriver: "Fake",
		Status:        "ok",
	}, store.Credential{
		AccountID: "acc-stop-retry",
		Cipher:    cipherBlob,
		Nonce:     nonce,
	}); err != nil {
		t.Fatal(err)
	}
	if err := rtSeed.Store().SaveMount(ctx, store.Mount{
		ID:        "mnt-stop-retry",
		AccountID: "acc-stop-retry",
		VFSPath:   "/stopretry",
		Profile:   vfs.ProfileDocs,
		AutoMount: true,
		LinkMode:  "proxy",
	}); err != nil {
		t.Fatal(err)
	}
	if err := rtSeed.Stop(); err != nil {
		t.Fatal(err)
	}

	// 2. 启动运行态并在 activateMountHook 内阻塞，使首次 Stop() 触发等待超时。
	entered := make(chan struct{}, 1)
	release := make(chan struct{})
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }

	rt := NewRuntime()
	defer func() {
		unblock()
		_ = rt.Stop()
	}()

	if _, err := rt.Start(StartConfig{
		DataDir:         dataDir,
		CacheDir:        cacheDir,
		KeystoreSeedB64: seedB64,
		stopWaitTimeout: 150 * time.Millisecond,
		activateMountHook: func(callCtx context.Context, _ store.Mount, _ func(context.Context, store.Mount) error) error {
			select {
			case entered <- struct{}{}:
			default:
			}
			<-release
			return callCtx.Err()
		},
	}); err != nil {
		t.Fatalf("启动 Android Runtime 失败: %v", err)
	}
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatalf("等待后台自动挂载进入钩子超时")
	}

	// 3. 首次 Stop() 等待超时：必须返回超时错误且完整保留运行态、Vault 解锁态、Store 与 bgCancelAutoMount。
	stopErr := rt.Stop()
	if stopErr == nil || !strings.Contains(stopErr.Error(), context.DeadlineExceeded.Error()) {
		t.Fatalf("恢复阻塞期间首次 Stop() 期望返回超时错误，实际=%v", stopErr)
	}
	rt.mu.RLock()
	stillStarted := rt.started
	vltRef := rt.vlt
	stRef := rt.st
	apiRef := rt.apiSrv
	rt.mu.RUnlock()
	rt.bgMu.Lock()
	hasCancelAuto := rt.bgCancelAutoMount != nil
	rt.bgMu.Unlock()
	if !stillStarted || vltRef == nil || !vltRef.IsUnlocked() || stRef == nil || apiRef == nil || !hasCancelAuto {
		t.Fatalf("Stop() 超时中止后不得销毁运行态或锁箱: started=%v unlocked=%v hasStore=%v hasAPI=%v hasCancelAuto=%v",
			stillStarted, vltRef != nil && vltRef.IsUnlocked(), stRef != nil, apiRef != nil, hasCancelAuto)
	}

	// 4. 释放阻塞后二次 Stop() 必须顺利完成等待退出、销毁资源并锁定 Vault。
	unblock()
	if err := rt.Stop(); err != nil {
		t.Fatalf("释放阻塞后二次 Stop() 期望 nil，实际=%v", err)
	}
	rt.mu.RLock()
	stopped := !rt.started && rt.st == nil && rt.vlt == nil && rt.apiSrv == nil
	rt.mu.RUnlock()
	if !stopped || vltRef.IsUnlocked() {
		t.Fatalf("二次 Stop() 后应完成完整销毁并锁箱: stopped=%v unlocked=%v", stopped, vltRef.IsUnlocked())
	}
}
