package android

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lcq3327/rockpan/core/driver"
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
