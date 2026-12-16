package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/lcq3327/rockpan/core/driver/fakedriver"
	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/store"
	"github.com/lcq3327/rockpan/core/vfs"
	"github.com/lcq3327/rockpan/core/xfer"
)

func seedP6MobileAccountAndMount(t *testing.T, srv *Server, st *store.Store, accID, vfsPath string) (*fakedriver.FakeDriver, *vfs.VFS) {
	t.Helper()
	ctx := context.Background()
	if err := st.SaveAccountWithCredential(ctx, store.Account{
		ID:            accID,
		Driver:        "Quark",
		Label:         "移动测试盘",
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
		ID:        "mnt-" + accID,
		AccountID: accID,
		VFSPath:   vfsPath,
		Profile:   vfs.ProfileStream,
	}
	if err := st.SaveMount(ctx, mnt); err != nil {
		t.Fatal(err)
	}
	if err := srv.cfg.VFS.Mount(mnt, drv); err != nil {
		t.Fatal(err)
	}
	return drv, srv.cfg.VFS
}

func TestOfflineCacheHTTPEndpointsAndCryptIsolation(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	srv, st, v := newS803TestServer(t, func(cfg *Config) {
		cfg.VFS = vfs.New(vfs.Config{StagingDir: filepath.Join(tmp, "staging")})
	})

	drv, vfsInst := seedP6MobileAccountAndMount(t, srv, st, "acc-api-oc", "/quark")
	docBytes := []byte("offline-http-payload-2026")
	if err := drv.Put(ctx, "/", "manual.pdf", bytes.NewReader(docBytes), int64(len(docBytes)), time.Unix(1750000000, 0)); err != nil {
		t.Fatal(err)
	}

	// 再挂载一个 CryptDriver 加密盘，验证 403 crypt_cache_forbidden 硬隔离
	if err := st.SaveAccountWithCredential(ctx, store.Account{
		ID:            "acc-api-crypt",
		Driver:        "Quark",
		Label:         "加密盘",
		PrimaryDriver: "Quark",
		Status:        "ok",
	}, store.Credential{
		AccountID: "acc-api-crypt",
		Cipher:    []byte{1, 2, 3, 4},
		Nonce:     []byte("123456789012"),
	}); err != nil {
		t.Fatal(err)
	}
	rawCryptCloud := fakedriver.New("acc-api-crypt", "Quark", nil)
	salt, err := vfs.GenerateCryptSalt()
	if err != nil {
		t.Fatal(err)
	}
	cd, err := vfs.NewCryptDriver(rawCryptCloud, vfs.CryptOptions{
		Passphrase:   "api-p6-mobile-crypt-pass",
		Salt:         salt,
		EncryptNames: true,
		KDF:          vfs.CryptKDFParams{Time: 1, MemoryKiB: 8 * 1024, Threads: 1},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cd.Close(context.Background()) })
	if err := vfsInst.Mount(store.Mount{
		ID:        "mnt-api-crypt",
		AccountID: "acc-api-crypt",
		VFSPath:   "/secret",
		Profile:   vfs.ProfileStream,
	}, cd); err != nil {
		t.Fatal(err)
	}
	wh, err := vfsInst.OpenWrite(ctx, "/secret/private.txt")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = wh.Write([]byte("do-not-cache"))
	if err := wh.Close(); err != nil {
		t.Fatal(err)
	}

	// 1. 初始列表为空
	resp, raw := callS803API(t, srv, http.MethodGet, "/api/offline-cache", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/offline-cache status=%d body=%s", resp.StatusCode, string(raw))
	}
	var listRes struct {
		CapBytes  int64                    `json:"cap_bytes"`
		UsedBytes int64                    `json:"used_bytes"`
		Items     []store.OfflineCacheItem `json:"items"`
	}
	if err := json.Unmarshal(raw, &listRes); err != nil {
		t.Fatal(err)
	}
	if listRes.CapBytes != store.DefaultOfflineCacheCapBytes || listRes.UsedBytes != 0 || len(listRes.Items) != 0 {
		t.Fatalf("初始离线缓存响应异常: %+v", listRes)
	}

	// 2. 加密作用域 Pin 必须返回 HTTP 403 crypt_cache_forbidden
	respCrypt, rawCrypt := callS803API(t, srv, http.MethodPost, "/api/offline-cache/pin", map[string]any{
		"account_id": "acc-api-crypt",
		"vfs_path":   "/secret/private.txt",
	})
	if respCrypt.StatusCode != http.StatusForbidden {
		t.Fatalf("加密路径 Pin 期望 403，实际=%d body=%s", respCrypt.StatusCode, string(rawCrypt))
	}
	var errPayload map[string]any
	_ = json.Unmarshal(rawCrypt, &errPayload)
	if errPayload["code"] != "crypt_cache_forbidden" {
		t.Fatalf("期望错误码 crypt_cache_forbidden，实际=%v", errPayload)
	}

	// 3. 正常文件 Pin（支持账号+盘内相对路径解析）
	respPin, rawPin := callS803API(t, srv, http.MethodPost, "/api/offline-cache/pin", map[string]any{
		"account_id": "acc-api-oc",
		"vfs_path":   "/manual.pdf",
	})
	if respPin.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/offline-cache/pin 失败: status=%d body=%s", respPin.StatusCode, string(rawPin))
	}
	var pinRes struct {
		Item store.OfflineCacheItem `json:"item"`
	}
	if err := json.Unmarshal(rawPin, &pinRes); err != nil || pinRes.Item.ID == "" {
		t.Fatalf("Pin 响应解析异常: raw=%s err=%v", string(rawPin), err)
	}
	if pinRes.Item.VFSPath != "/quark/manual.pdf" {
		t.Fatalf("Pin 路径解析错误: got=%q want=/quark/manual.pdf", pinRes.Item.VFSPath)
	}

	// 4. Sync 同步落盘
	respSync, rawSync := callS803API(t, srv, http.MethodPost, "/api/offline-cache/sync", map[string]any{})
	if respSync.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/offline-cache/sync 失败: status=%d body=%s", respSync.StatusCode, string(rawSync))
	}
	var syncRes struct {
		Synced    int   `json:"synced"`
		Evicted   int   `json:"evicted"`
		UsedBytes int64 `json:"used_bytes"`
	}
	if err := json.Unmarshal(rawSync, &syncRes); err != nil {
		t.Fatal(err)
	}
	if syncRes.Synced != 1 || syncRes.UsedBytes != int64(len(docBytes)) {
		t.Fatalf("Sync 结果异常: %+v", syncRes)
	}

	// 5. 注入驱动断网故障后仍可通过 HTTP 读取离线文件副本
	drv.SetFaultHook(func(op, _ string) error {
		return errs.Wrap(errs.ErrNetwork, "Quark", op, errors.New("network down"))
	})
	respFile, rawFile := callS803API(t, srv, http.MethodGet, "/api/offline-cache/"+pinRes.Item.ID+"/file", nil)
	if respFile.StatusCode != http.StatusOK || !bytes.Equal(rawFile, docBytes) {
		t.Fatalf("断网后读取离线文件失败: status=%d body=%q", respFile.StatusCode, string(rawFile))
	}
	respHead, _ := callS803API(t, srv, http.MethodHead, "/api/offline-cache/"+pinRes.Item.ID+"/file", nil)
	if respHead.StatusCode != http.StatusOK {
		t.Fatalf("HEAD /api/offline-cache/{id}/file 期望 200，实际=%d", respHead.StatusCode)
	}

	// 6. 删除缓存条目并验证清理
	respDel, rawDel := callS803API(t, srv, http.MethodDelete, "/api/offline-cache/"+pinRes.Item.ID, nil)
	if respDel.StatusCode != http.StatusOK {
		t.Fatalf("DELETE /api/offline-cache/{id} 失败: status=%d body=%s", respDel.StatusCode, string(rawDel))
	}
	respMissing, _ := callS803API(t, srv, http.MethodGet, "/api/offline-cache/"+pinRes.Item.ID+"/file", nil)
	if respMissing.StatusCode != http.StatusNotFound {
		t.Fatalf("删除后读取离线文件应返回 404，实际=%d", respMissing.StatusCode)
	}

	// 7. 保险箱锁定 423 守卫
	v.Lock()
	respLocked, _ := callS803API(t, srv, http.MethodGet, "/api/offline-cache", nil)
	if respLocked.StatusCode != http.StatusLocked {
		t.Fatalf("保险箱锁定时应返回 423，实际=%d", respLocked.StatusCode)
	}
}

func TestMobilePhotoBackupHTTPEndpointsAndIncrementalRun(t *testing.T) {
	tmp := t.TempDir()
	var xferEng *xfer.Engine
	srv, st, _ := newS803TestServer(t, func(cfg *Config) {
		cfg.VFS = vfs.New(vfs.Config{StagingDir: filepath.Join(tmp, "staging")})
	})
	xferEng = xfer.NewEngine(xfer.Config{
		Store: st,
		VFS:   srv.cfg.VFS,
	})
	if err := xferEng.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { xferEng.Close() })
	srv.cfg.Xfer = xferEng

	drv, _ := seedP6MobileAccountAndMount(t, srv, st, "acc-api-mpb", "/quark")

	// 1. 初始配置为 null
	respGet0, rawGet0 := callS803API(t, srv, http.MethodGet, "/api/mobile/photo-backup", nil)
	if respGet0.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/mobile/photo-backup status=%d body=%s", respGet0.StatusCode, string(rawGet0))
	}
	var get0 struct {
		Config *MobilePhotoBackupConfigDTO `json:"config"`
	}
	if err := json.Unmarshal(rawGet0, &get0); err != nil || get0.Config != nil {
		t.Fatalf("初始配置期望 config=null: raw=%s err=%v", string(rawGet0), err)
	}

	// 2. 非法参数校验
	respBad, _ := callS803API(t, srv, http.MethodPut, "/api/mobile/photo-backup", map[string]any{
		"account_id":      "acc-api-mpb",
		"target_dir":      "/quark/../escape",
		"battery_min_pct": 150,
	})
	if respBad.StatusCode != http.StatusBadRequest {
		t.Fatalf("非法越界路径或越界电量应返回 400，实际=%d", respBad.StatusCode)
	}

	// 3. 准备本地相册目录并通过 PUT /api/mobile/photo-backup 保存（校验 source_dirs 数组契约）
	albumDir := filepath.Join(tmp, "DCIM")
	if err := os.MkdirAll(albumDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(albumDir, "p1.jpg"), []byte("photo-1-data"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(albumDir, "p2.png"), []byte("photo-2-data"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(albumDir, "readme.txt"), []byte("not-media"), 0o600); err != nil {
		t.Fatal(err)
	}

	respPut, rawPut := callS803API(t, srv, http.MethodPut, "/api/mobile/photo-backup", map[string]any{
		"account_id":      "acc-api-mpb",
		"target_dir":      "/quark/PhoneAlbum",
		"source_dirs":     []string{albumDir},
		"wifi_only":       true,
		"charging_only":   false,
		"battery_min_pct": 25,
		"interval_min":    45,
		"enabled":         true,
	})
	if respPut.StatusCode != http.StatusOK {
		t.Fatalf("PUT /api/mobile/photo-backup 失败: status=%d body=%s", respPut.StatusCode, string(rawPut))
	}
	var putRes struct {
		Config MobilePhotoBackupConfigDTO `json:"config"`
	}
	if err := json.Unmarshal(rawPut, &putRes); err != nil {
		t.Fatal(err)
	}
	if len(putRes.Config.SourceDirs) != 1 || putRes.Config.SourceDirs[0] != filepath.Clean(albumDir) {
		t.Fatalf("source_dirs 双向序列化异常: %+v", putRes.Config)
	}
	if putRes.Config.BatteryMinPct != 25 || putRes.Config.IntervalMin != 45 || !putRes.Config.WifiOnly || !putRes.Config.Enabled {
		t.Fatalf("配置保存字段异常: %+v", putRes.Config)
	}

	// 4. 蜂窝网络下触发运行应被仅 Wi-Fi 拦截
	xferEng.SetNetworkState("cellular", true)
	respBlocked, rawBlocked := callS803API(t, srv, http.MethodPost, "/api/mobile/photo-backup/run", nil)
	if respBlocked.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/mobile/photo-backup/run status=%d body=%s", respBlocked.StatusCode, string(rawBlocked))
	}
	var blockedRes struct {
		Uploaded      int    `json:"uploaded"`
		Skipped       int    `json:"skipped"`
		BlockedReason string `json:"blocked_reason"`
	}
	_ = json.Unmarshal(rawBlocked, &blockedRes)
	if blockedRes.BlockedReason != "wifi_only" || blockedRes.Uploaded != 0 {
		t.Fatalf("蜂窝网络下手动触发应按仅 Wi-Fi 拦截: %s", string(rawBlocked))
	}

	// 5. 切回 Wi-Fi 后触发第一次增量备份（uploaded=2, skipped=0）
	xferEng.SetNetworkState("wifi", false)
	respRun1, rawRun1 := callS803API(t, srv, http.MethodPost, "/api/mobile/photo-backup/run", nil)
	if respRun1.StatusCode != http.StatusOK {
		t.Fatalf("Run1 失败: status=%d body=%s", respRun1.StatusCode, string(rawRun1))
	}
	var run1 struct {
		Uploaded int    `json:"uploaded"`
		Skipped  int    `json:"skipped"`
		Err      string `json:"err"`
	}
	_ = json.Unmarshal(rawRun1, &run1)
	if run1.Uploaded != 2 || run1.Skipped != 0 || run1.Err != "" {
		t.Fatalf("Run1 结果异常: %+v raw=%s", run1, string(rawRun1))
	}

	entries, err := drv.List(context.Background(), "/PhoneAlbum")
	if err != nil || len(entries) != 2 {
		t.Fatalf("远端目录应有 2 个媒体文件: entries=%+v err=%v", entries, err)
	}

	// 6. 第二次增量备份（uploaded=0, skipped=2）并验证 GET 返回更新后的统计
	respRun2, rawRun2 := callS803API(t, srv, http.MethodPost, "/api/mobile/photo-backup/run", nil)
	if respRun2.StatusCode != http.StatusOK {
		t.Fatalf("Run2 失败: status=%d body=%s", respRun2.StatusCode, string(rawRun2))
	}
	var run2 struct {
		Uploaded int `json:"uploaded"`
		Skipped  int `json:"skipped"`
	}
	_ = json.Unmarshal(rawRun2, &run2)
	if run2.Uploaded != 0 || run2.Skipped != 2 {
		t.Fatalf("Run2 应全部增量跳过: %+v", run2)
	}

	respGet1, rawGet1 := callS803API(t, srv, http.MethodGet, "/api/mobile/photo-backup", nil)
	if respGet1.StatusCode != http.StatusOK {
		t.Fatal(respGet1.StatusCode)
	}
	var get1 struct {
		Config MobilePhotoBackupConfigDTO `json:"config"`
	}
	_ = json.Unmarshal(rawGet1, &get1)
	if get1.Config.LastScanAt == 0 || get1.Config.SkippedCount != 2 || get1.Config.UploadedCount != 0 {
		t.Fatalf("GET /api/mobile/photo-backup 未同步更新统计: %+v", get1.Config)
	}
}
