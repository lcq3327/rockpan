package api

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/gw"
	"github.com/lcq3327/rockpan/core/store"
	"github.com/lcq3327/rockpan/core/vault"
	"github.com/lcq3327/rockpan/core/vfs"
	"github.com/lcq3327/rockpan/core/xfer"
)

type apiMountMemDriver struct {
	id    string
	files map[string][]byte
}

func (d *apiMountMemDriver) AccountID() string  { return d.id }
func (d *apiMountMemDriver) DriverName() string { return "mock" }
func (d *apiMountMemDriver) List(_ context.Context, _ string) ([]driver.Entry, error) {
	return nil, nil
}
func (d *apiMountMemDriver) Stat(_ context.Context, relPath string) (driver.Entry, error) {
	if relPath == "/" || relPath == "" {
		return driver.Entry{Name: "/", Path: "/", IsDir: true, ModTime: time.Now()}, nil
	}
	if b, ok := d.files[relPath]; ok {
		return driver.Entry{Name: filepath.Base(relPath), Path: relPath, Size: int64(len(b)), ModTime: time.Now()}, nil
	}
	return driver.Entry{}, errs.ErrNotFound
}
func (d *apiMountMemDriver) ResolveLink(_ context.Context, _ string, _ http.Header) (*driver.ResolvedLink, error) {
	return nil, errs.ErrNotFound
}
func (d *apiMountMemDriver) MakeDir(_ context.Context, _, _ string) error { return nil }
func (d *apiMountMemDriver) Rename(_ context.Context, _, _ string) error  { return nil }
func (d *apiMountMemDriver) Move(_ context.Context, _, _ string) error    { return nil }
func (d *apiMountMemDriver) Remove(_ context.Context, _ string) error     { return nil }
func (d *apiMountMemDriver) Put(_ context.Context, dstDir, name string, r io.Reader, _ int64, _ time.Time) error {
	b, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	if d.files == nil {
		d.files = make(map[string][]byte)
	}
	p := strings.TrimRight(dstDir, "/") + "/" + name
	d.files[p] = b
	return nil
}
func (d *apiMountMemDriver) Quota(_ context.Context) (driver.QuotaInfo, error) {
	return driver.QuotaInfo{Total: 1 << 30, Used: 1024}, nil
}
func (d *apiMountMemDriver) Close(_ context.Context) error { return nil }

func TestLocalMountHandlersLifecycleAndVaultLock(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	st, err := store.Open(ctx, filepath.Join(tmp, "rockpan.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })

	sealer, err := vault.NewMemorySealer()
	if err != nil {
		t.Fatal(err)
	}
	vlt := vault.New(sealer)
	env, err := vlt.InitNew("StrongMaster#2026")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SaveVaultMeta(ctx, store.VaultMeta{
		HasMasterPwd: env.HasMasterPwd,
		WrappedDEK:   env.WrappedDEK,
		Nonce:        env.Nonce,
		Salt:         env.Salt,
	}); err != nil {
		t.Fatal(err)
	}

	vfsInst := vfs.New(vfs.Config{StagingDir: tmp})
	gwSrv, err := gw.NewServer(gw.Config{ListenAddr: "127.0.0.1:0", VFS: vfsInst})
	if err != nil {
		t.Fatal(err)
	}
	if err := gwSrv.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = gwSrv.Close(context.Background()) })

	xfEng := xfer.NewEngine(xfer.Config{Store: st, VFS: vfsInst})
	srv, err := NewServer(Config{
		ListenAddr: "127.0.0.1:0",
		Store:      st,
		Vault:      vlt,
		VFS:        vfsInst,
		Xfer:       xfEng,
		Gateway:    gwSrv,
	})
	if err != nil {
		t.Fatal(err)
	}

	doJSON := func(method, path string, body any) (int, []byte) {
		t.Helper()
		var r io.Reader
		if body != nil {
			raw, _ := json.Marshal(body)
			r = bytes.NewReader(raw)
		}
		req := httptest.NewRequest(method, path, r)
		req.Host = srv.Addr()
		req.Header.Set("Authorization", "Bearer "+srv.AuthKey())
		req.Header.Set("X-RockPan-Client", "android-native")
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		w := httptest.NewRecorder()
		srv.serveHTTP(w, req)
		return w.Code, w.Body.Bytes()
	}

	// 1. 初始状态自动生成加密持久化固定口令且不落明文。
	code, raw := doJSON(http.MethodGet, "/api/local-mount/status", nil)
	if code != http.StatusOK {
		t.Fatalf("GET status failed: %d %s", code, string(raw))
	}
	var st1 LocalMountStatusDTO
	if err := json.Unmarshal(raw, &st1); err != nil {
		t.Fatal(err)
	}
	if st1.WebDAV.BasicKey == "" || len(st1.WebDAV.BasicKey) < 16 {
		t.Fatalf("expected generated fixed WebDAV key, got %q", st1.WebDAV.BasicKey)
	}
	prefRaw, err := st.GetPref(ctx, prefLocalMountCfg)
	if err != nil || strings.Contains(prefRaw, st1.WebDAV.BasicKey) {
		t.Fatalf("expected WebDAV key sealed in prefs without plaintext, err=%v", err)
	}

	// 2. 开启本机固定 WebDAV 并校验拒绝敏感路径。
	code, _ = doJSON(http.MethodPost, "/api/local-mount/config", map[string]any{"fuse_root_dir": "/system/evil"})
	if code != http.StatusBadRequest {
		t.Fatalf("expected 400 for /system/evil, got %d", code)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	freePort := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()

	code, raw = doJSON(http.MethodPost, "/api/local-mount/config", map[string]any{
		"webdav_enabled":         true,
		"webdav_port":            freePort,
		"fuse_root_dir":          "/storage/emulated/0/RockPanTest",
		"fuse_nomedia":           true,
		"fuse_write_cache_mb":    2048,
		"fuse_sync_threshold_mb": 16,
	})
	if code != http.StatusOK {
		t.Fatalf("POST config enable failed: %d %s", code, string(raw))
	}
	var st2 LocalMountStatusDTO
	_ = json.Unmarshal(raw, &st2)
	if !st2.WebDAV.Enabled || st2.WebDAV.Port != freePort || st2.Fuse.WriteCacheMB != 2048 {
		t.Fatalf("unexpected updated status: %+v", st2)
	}

	// 3. 旋转口令保持端口与运行态。
	code, raw = doJSON(http.MethodPost, "/api/local-mount/config", map[string]any{"rotate_webdav_key": true})
	if code != http.StatusOK {
		t.Fatalf("rotate key failed: %d %s", code, string(raw))
	}
	var st3 LocalMountStatusDTO
	_ = json.Unmarshal(raw, &st3)
	if st3.WebDAV.BasicKey == st1.WebDAV.BasicKey || !st3.WebDAV.Enabled {
		t.Fatalf("expected rotated key while staying enabled")
	}

	// 4. 测试同步 commit-stage 写入并清理暂存文件。
	drv := &apiMountMemDriver{id: "acc-1"}
	if err := vfsInst.Mount(store.Mount{ID: "mnt-1", AccountID: "acc-1", VFSPath: "/demo", ReadOnly: false}, drv); err != nil {
		t.Fatal(err)
	}
	stageFile := filepath.Join(tmp, "note.part")
	if err := os.WriteFile(stageFile, []byte("synced content"), 0o600); err != nil {
		t.Fatal(err)
	}
	code, raw = doJSON(http.MethodPost, "/api/local-mount/commit-stage", map[string]any{
		"vfs_path":     "/demo/note.txt",
		"stage_file":   stageFile,
		"async":        false,
		"delete_stage": true,
	})
	if code != http.StatusOK {
		t.Fatalf("sync commit-stage failed: %d %s", code, string(raw))
	}
	if string(drv.files["/note.txt"]) != "synced content" {
		t.Fatalf("unexpected committed content: %q", string(drv.files["/note.txt"]))
	}
	if _, err := os.Stat(stageFile); !os.IsNotExist(err) {
		t.Fatalf("expected stage file deleted after sync commit")
	}

	// 5. 批量挂载跳过加密盘（测试 Crypt 标记）。
	cBlob, cNonce, sErr := vlt.SealCredential("acc-crypt", []byte(`{"mode":"mock"}`))
	if sErr != nil {
		t.Fatal(sErr)
	}
	if err := st.SaveAccountWithCredential(ctx, store.Account{ID: "acc-crypt", Driver: "baidu", Label: "私密盘", Status: "ok"}, store.Credential{AccountID: "acc-crypt", Cipher: cBlob, Nonce: cNonce}); err != nil {
		t.Fatal(err)
	}
	_ = st.SaveMount(ctx, store.Mount{ID: "mnt-crypt", AccountID: "acc-crypt", VFSPath: "/crypt-demo"})
	saltB64 := base64.RawStdEncoding.EncodeToString([]byte("0123456789abcdef"))
	rawEnv, _ := json.Marshal(cryptMountEnvelope{Enabled: true, SaltB64: saltB64})
	_ = st.SetPref(ctx, prefCryptMountPrefix+"mnt-crypt", string(rawEnv))

	code, raw = doJSON(http.MethodPost, "/api/local-mount/batch", map[string]any{"action": "mount_all", "include_crypt": false})
	if code != http.StatusOK {
		t.Fatalf("batch mount_all failed: %d %s", code, string(raw))
	}
	var batchRes struct {
		SkippedCrypt int `json:"skipped_crypt"`
	}
	_ = json.Unmarshal(raw, &batchRes)
	if batchRes.SkippedCrypt != 1 {
		t.Fatalf("expected skipped_crypt=1, got %d (%s)", batchRes.SkippedCrypt, string(raw))
	}

	// 6. 锁定保险箱必须立即关停本机固定 WebDAV 与全部挂载。
	code, raw = doJSON(http.MethodPost, "/api/vault/lock", map[string]any{})
	if code != http.StatusOK {
		t.Fatalf("vault lock failed: %d %s", code, string(raw))
	}
	if gwSrv.LocalDAVStatus().Enabled {
		t.Fatal("expected LocalDAV disabled immediately after vault lock")
	}
}

func TestLocalMountSubdirRenameAndLANLockGuard(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	st, err := store.Open(ctx, filepath.Join(tmp, "rockpan.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })

	sealer, err := vault.NewMemorySealer()
	if err != nil {
		t.Fatal(err)
	}
	vlt := vault.New(sealer)
	env, err := vlt.InitNew("StrongMaster#2026")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SaveVaultMeta(ctx, store.VaultMeta{
		HasMasterPwd: env.HasMasterPwd,
		WrappedDEK:   env.WrappedDEK,
		Nonce:        env.Nonce,
		Salt:         env.Salt,
	}); err != nil {
		t.Fatal(err)
	}

	vfsInst := vfs.New(vfs.Config{StagingDir: tmp})
	gwSrv, err := gw.NewServer(gw.Config{ListenAddr: "127.0.0.1:0", VFS: vfsInst})
	if err != nil {
		t.Fatal(err)
	}
	if err := gwSrv.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = gwSrv.Close(context.Background()) })

	drvMgr, err := driver.NewManager(driver.ManagerConfig{DataDir: tmp, TempDir: tmp, Store: st, Vault: vlt})
	if err != nil {
		t.Fatal(err)
	}
	srv, err := NewServer(Config{
		ListenAddr: "127.0.0.1:0",
		Store:      st,
		Vault:      vlt,
		DriverMgr:  drvMgr,
		VFS:        vfsInst,
		Gateway:    gwSrv,
	})
	if err != nil {
		t.Fatal(err)
	}

	doJSON := func(method, path string, body any) (int, []byte) {
		t.Helper()
		var r io.Reader
		if body != nil {
			raw, _ := json.Marshal(body)
			r = bytes.NewReader(raw)
		}
		req := httptest.NewRequest(method, path, r)
		req.Host = srv.Addr()
		req.Header.Set("Authorization", "Bearer "+srv.AuthKey())
		req.Header.Set("X-RockPan-Client", "android-native")
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		w := httptest.NewRecorder()
		srv.serveHTTP(w, req)
		return w.Code, w.Body.Bytes()
	}

	addAcc := func(id, label, vfsPath string) {
		t.Helper()
		cBlob, cNonce, sErr := vlt.SealCredential(id, []byte(`{"mode":"mock"}`))
		if sErr != nil {
			t.Fatal(sErr)
		}
		if err := st.SaveAccountWithCredential(ctx, store.Account{ID: id, Driver: "baidu", Label: label, Status: "ok"}, store.Credential{AccountID: id, Cipher: cBlob, Nonce: cNonce}); err != nil {
			t.Fatal(err)
		}
		if err := st.SaveMount(ctx, store.Mount{ID: "mnt-" + id, AccountID: id, VFSPath: vfsPath}); err != nil {
			t.Fatal(err)
		}
	}

	addAcc("acc-a", "百度主力", "/drive-a")
	addAcc("acc-b", "夸克资源", "/QuarkBox")

	// 1. 拒绝非法/保留/超长子目录名。
	badNames := []string{"", "   ", ".", "..", "a/b", `a\b`, "a:b", ".nomedia", "SOURCE-CODE.txt", "source-code.txt", strings.Repeat("盘", 65)}
	for _, name := range badNames {
		code, raw := doJSON(http.MethodPost, "/api/local-mount/drive-mode", map[string]any{
			"drive_id":     "acc-a",
			"mount_subdir": name,
		})
		if code != http.StatusBadRequest {
			t.Fatalf("expected 400 for subdir %q, got %d (%s)", name, code, string(raw))
		}
	}

	// 2. 拒绝与其他网盘重名（忽略大小写）返回 409。
	code, raw := doJSON(http.MethodPost, "/api/local-mount/drive-mode", map[string]any{
		"drive_id":     "acc-a",
		"mount_subdir": "quarkbox",
	})
	if code != http.StatusConflict {
		t.Fatalf("expected 409 for duplicate subdir, got %d (%s)", code, string(raw))
	}

	// 3. 已挂载状态下重命名子目录：旧路径卸载、新路径热生效并可 Resolve。
	drvA := &apiMountMemDriver{id: "acc-a", files: map[string][]byte{"/hello.txt": []byte("ok")}}
	drvMgr.RegisterCustomDriver("acc-a", drvA)
	if err := vfsInst.Mount(store.Mount{ID: "mnt-acc-a", AccountID: "acc-a", VFSPath: "/drive-a"}, drvA); err != nil {
		t.Fatal(err)
	}
	code, raw = doJSON(http.MethodPost, "/api/local-mount/drive-mode", map[string]any{
		"drive_id":     "acc-a",
		"mount_subdir": "百度影视",
	})
	if code != http.StatusOK {
		t.Fatalf("rename mounted subdir failed: %d %s", code, string(raw))
	}
	var stAfter LocalMountStatusDTO
	if err := json.Unmarshal(raw, &stAfter); err != nil {
		t.Fatal(err)
	}
	if _, _, err := vfsInst.Resolve("/drive-a/hello.txt"); err == nil {
		t.Fatal("expected old VFS path /drive-a to be unmounted after rename")
	}
	if _, _, err := vfsInst.Resolve("/百度影视/hello.txt"); err != nil {
		t.Fatalf("expected new VFS path /百度影视 to remain mounted after rename, err=%v", err)
	}
	var foundA *LocalMountDriveItemDTO
	for i := range stAfter.Drives {
		if stAfter.Drives[i].DriveID == "acc-a" {
			foundA = &stAfter.Drives[i]
			break
		}
	}
	if foundA == nil || foundA.FuseSubdir != "百度影视" || !foundA.Mounted || foundA.VFSPath != "/百度影视" {
		t.Fatalf("unexpected renamed drive dto: %+v", foundA)
	}

	// 4. 开启 LAN WebDAV 后，/api/local-mount/status 返回 lan.active、lan.basic_key 与单盘 lan_webdav_url。
	code, raw = doJSON(http.MethodPost, "/api/gateway/lan", map[string]any{
		"enabled":    true,
		"bind_ip":    "127.0.0.1",
		"port":       0,
		"basic_user": "rockpan",
	})
	if code != http.StatusOK {
		t.Fatalf("enable lan failed: %d %s", code, string(raw))
	}
	code, raw = doJSON(http.MethodGet, "/api/local-mount/status", nil)
	if code != http.StatusOK {
		t.Fatalf("get local mount status failed: %d %s", code, string(raw))
	}
	var stLAN LocalMountStatusDTO
	if err := json.Unmarshal(raw, &stLAN); err != nil {
		t.Fatal(err)
	}
	if !stLAN.LAN.Active || stLAN.LAN.BasicKey == "" || len(stLAN.LAN.BasicKey) < 12 {
		t.Fatalf("expected active LAN with decrypted key in local mount status, got %+v", stLAN.LAN)
	}
	var lanDriveURL string
	for _, d := range stLAN.Drives {
		if d.DriveID == "acc-a" {
			lanDriveURL = d.LANWebDAVURL
			break
		}
	}
	if !strings.HasPrefix(lanDriveURL, stLAN.LAN.BaseURL+"/") || !strings.HasSuffix(lanDriveURL, "/百度影视") {
		t.Fatalf("unexpected lan_webdav_url: %q (base=%q)", lanDriveURL, stLAN.LAN.BaseURL)
	}

	// 5. 锁定保险箱必须同步关停 LAN WebDAV 与 LocalDAV。
	code, raw = doJSON(http.MethodPost, "/api/vault/lock", map[string]any{})
	if code != http.StatusOK {
		t.Fatalf("vault lock failed: %d %s", code, string(raw))
	}
	if gwSrv.LANStatus().Enabled || gwSrv.LocalDAVStatus().Enabled {
		t.Fatalf("expected both LAN and LocalDAV disabled after vault lock")
	}
}
