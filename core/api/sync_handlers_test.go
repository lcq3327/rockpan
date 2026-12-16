package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/driver/fakedriver"
	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/platform"
	"github.com/lcq3327/rockpan/core/store"
	"github.com/lcq3327/rockpan/core/vault"
	"github.com/lcq3327/rockpan/core/vfs"
	"github.com/lcq3327/rockpan/core/xfer"
)

type syncMockPlatform struct{}

func (syncMockPlatform) PreflightCheck(context.Context) (platform.PreflightReport, error) {
	return platform.PreflightReport{}, nil
}

func (syncMockPlatform) AvailableDriveLetters() ([]string, error) {
	return []string{"Z:"}, nil
}

func (syncMockPlatform) Mount(_ context.Context, req platform.MountRequest) (platform.ActiveMount, error) {
	return platform.ActiveMount{MountID: req.MountID, Letter: req.Letter, VFSPath: req.VFSPath}, nil
}

func (syncMockPlatform) Unmount(context.Context, string) error { return nil }
func (syncMockPlatform) UnmountAll(context.Context) error      { return nil }
func (syncMockPlatform) ListActiveMounts() []platform.ActiveMount {
	return nil
}

type syncAPITestEnv struct {
	tmpDir string
	st     *store.Store
	vl     *vault.Vault
	vfs    *vfs.VFS
	eng    *xfer.Engine
	srv    *Server
	dstDrv *fakedriver.FakeDriver
	roDrv  *fakedriver.FakeDriver
	secDrv *fakedriver.FakeDriver
}

func setupSyncAPITestEnv(t *testing.T) *syncAPITestEnv {
	t.Helper()
	ctx := context.Background()
	tmp := t.TempDir()

	appDir := filepath.Join(tmp, "appdata")
	if err := os.MkdirAll(appDir, 0o755); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(ctx, filepath.Join(appDir, "sync_api.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })

	sealer, err := vault.NewMemorySealer()
	if err != nil {
		t.Fatal(err)
	}
	vl := vault.New(sealer)
	env, err := vl.InitNew("")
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

	v := vfs.New(vfs.Config{StagingDir: filepath.Join(tmp, "vfs-staging")})
	dstDrv := fakedriver.New("acc-sync-dst", "Quark", nil)
	roDrv := fakedriver.New("acc-sync-ro", "BaiduNetdisk", nil)
	secBaseDrv := fakedriver.New("acc-sync-sec", "AliyundriveOpen", nil)

	seedDrive := func(acc store.Account, mnt store.Mount, drv driver.FSDriver) {
		c, n, sErr := vl.SealCredential(acc.ID, []byte(`{"cred":"ok"}`))
		if sErr != nil {
			t.Fatal(sErr)
		}
		if err := st.SaveAccountWithCredential(ctx, acc, store.Credential{
			AccountID: acc.ID,
			Cipher:    c,
			Nonce:     n,
		}); err != nil {
			t.Fatal(err)
		}
		if err := st.SaveMount(ctx, mnt); err != nil {
			t.Fatal(err)
		}
		if err := v.Mount(mnt, drv); err != nil {
			t.Fatal(err)
		}
	}

	seedDrive(
		store.Account{ID: "acc-sync-dst", Driver: "Quark", Label: "同步网盘", PrimaryDriver: "Quark", Status: "ok"},
		store.Mount{ID: "mnt-sync-dst", AccountID: "acc-sync-dst", VFSPath: "/dst", Profile: vfs.ProfileDocs},
		dstDrv,
	)
	seedDrive(
		store.Account{ID: "acc-sync-ro", Driver: "BaiduNetdisk", Label: "只读网盘", PrimaryDriver: "BaiduNetdisk", Status: "ok"},
		store.Mount{ID: "mnt-sync-ro", AccountID: "acc-sync-ro", VFSPath: "/ro", Profile: vfs.ProfileDocs, ReadOnly: true},
		roDrv,
	)

	salt, err := vfs.GenerateCryptSalt()
	if err != nil {
		t.Fatal(err)
	}
	cryptDrv, err := vfs.NewCryptDriver(secBaseDrv, vfs.CryptOptions{
		Passphrase:   "sync-crypt-pass",
		Salt:         salt,
		EncryptNames: true,
		ScopePrefix:  "/私密保险箱",
		KDF:          vfs.CryptKDFParams{Time: 1, MemoryKiB: 8 * 1024, Threads: 1},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cryptDrv.Close(context.Background()) })

	seedDrive(
		store.Account{ID: "acc-sync-sec", Driver: "AliyundriveOpen", Label: "加密网盘", PrimaryDriver: "AliyundriveOpen", Status: "ok"},
		store.Mount{ID: "mnt-sync-sec", AccountID: "acc-sync-sec", VFSPath: "/sec", Profile: vfs.ProfileDocs},
		cryptDrv,
	)

	eng := xfer.NewEngine(xfer.Config{
		Store:         st,
		VFS:           v,
		MaxConcurrent: 2,
	})
	eng.SetNetworkState("wifi", false)

	srv, err := NewServer(Config{
		ListenAddr: "127.0.0.1:0",
		Store:      st,
		Vault:      vl,
		VFS:        v,
		Xfer:       eng,
		Platform:   syncMockPlatform{},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Close(context.Background()) })

	return &syncAPITestEnv{
		tmpDir: tmp,
		st:     st,
		vl:     vl,
		vfs:    v,
		eng:    eng,
		srv:    srv,
		dstDrv: dstDrv,
		roDrv:  roDrv,
		secDrv: secBaseDrv,
	}
}

func (e *syncAPITestEnv) doJSON(t *testing.T, method, path string, body any) (int, []byte) {
	t.Helper()
	var rdr io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		rdr = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, e.srv.BaseURL()+path, rdr)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+e.srv.AuthKey())
	req.Header.Set("X-RockPan-Client", "webview")
	if method != http.MethodGet {
		req.Header.Set("Origin", e.srv.BaseURL())
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := (&http.Client{Timeout: 15 * time.Second}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	return resp.StatusCode, raw
}

func writeSyncLocalFile(t *testing.T, baseDir, relPath, content string, mtime time.Time) {
	t.Helper()
	full := filepath.Join(baseDir, filepath.FromSlash(relPath))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	if !mtime.IsZero() {
		if err := os.Chtimes(full, mtime, mtime); err != nil {
			t.Fatal(err)
		}
	}
}

func readSyncLocalFile(t *testing.T, baseDir, relPath string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(baseDir, filepath.FromSlash(relPath)))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func readSyncRemoteFile(t *testing.T, v *vfs.VFS, vfsPath string) string {
	t.Helper()
	ctx := context.Background()
	link, _, err := v.ResolveLink(ctx, vfsPath, nil)
	if err != nil {
		t.Fatal(err)
	}
	if link == nil || link.OpenRange == nil {
		t.Fatalf("missing OpenRange for %s", vfsPath)
	}
	r, err := link.OpenRange(ctx, 0, -1)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	bBytes, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	return string(bBytes)
}

func writeSyncFakeRemoteFile(t *testing.T, drv *fakedriver.FakeDriver, dirPath, name, content string, mtime time.Time) {
	t.Helper()
	ctx := context.Background()
	if dirPath != "/" {
		parts := strings.Split(strings.Trim(dirPath, "/"), "/")
		curr := "/"
		for _, p := range parts {
			if p == "" {
				continue
			}
			_ = drv.MakeDir(ctx, curr, p)
			if curr == "/" {
				curr = "/" + p
			} else {
				curr = curr + "/" + p
			}
		}
	}
	if err := drv.Put(ctx, dirPath, name, bytes.NewReader([]byte(content)), int64(len(content)), mtime); err != nil {
		t.Fatal(err)
	}
}

func TestSyncHandlersCRUDAndValidation(t *testing.T) {
	env := setupSyncAPITestEnv(t)
	localDir := filepath.Join(env.tmpDir, "work_docs")
	if err := os.MkdirAll(localDir, 0o755); err != nil {
		t.Fatal(err)
	}

	// 1. 参数校验拒绝：盘符根、相对路径、受保护目录、挂载根 /、Crypt 加密作用域、越界 ..、非法策略与 Cron
	vol := filepath.VolumeName(env.tmpDir)
	driveRoot := vol + string(filepath.Separator)
	if driveRoot == "" {
		driveRoot = "/"
	}

	protDir := filepath.Join(env.tmpDir, "protected_appdata", "RockPan")
	_ = os.MkdirAll(protDir, 0o700)
	t.Setenv("LOCALAPPDATA", filepath.Join(env.tmpDir, "protected_appdata"))

	regularFile := filepath.Join(env.tmpDir, "not_a_dir.txt")
	_ = os.WriteFile(regularFile, []byte("file"), 0o600)

	invalidPayloads := []struct {
		name   string
		body   map[string]any
		status int
	}{
		{"empty_name", map[string]any{"name": "", "local_dir": localDir, "account_id": "acc-sync-dst", "remote_dir": "/dst/S"}, http.StatusBadRequest},
		{"drive_root", map[string]any{"name": "R1", "local_dir": driveRoot, "account_id": "acc-sync-dst", "remote_dir": "/dst/S"}, http.StatusBadRequest},
		{"relative_local", map[string]any{"name": "R2", "local_dir": "relative/sync", "account_id": "acc-sync-dst", "remote_dir": "/dst/S"}, http.StatusBadRequest},
		{"regular_file_local", map[string]any{"name": "R3", "local_dir": regularFile, "account_id": "acc-sync-dst", "remote_dir": "/dst/S"}, http.StatusBadRequest},
		{"protected_appdata", map[string]any{"name": "R4", "local_dir": protDir, "account_id": "acc-sync-dst", "remote_dir": "/dst/S"}, http.StatusForbidden},
		{"empty_account", map[string]any{"name": "R5", "local_dir": localDir, "account_id": "", "remote_dir": "/dst/S"}, http.StatusBadRequest},
		{"unknown_account", map[string]any{"name": "R6", "local_dir": localDir, "account_id": "acc-missing", "remote_dir": "/dst/S"}, http.StatusNotFound},
		{"remote_root_slash", map[string]any{"name": "R7", "local_dir": localDir, "account_id": "acc-sync-dst", "remote_dir": "/"}, http.StatusBadRequest},
		{"remote_dotdot", map[string]any{"name": "R8", "local_dir": localDir, "account_id": "acc-sync-dst", "remote_dir": "/dst/../etc"}, http.StatusBadRequest},
		{"remote_trash", map[string]any{"name": "R9", "local_dir": localDir, "account_id": "acc-sync-dst", "remote_dir": "/dst/.rockpan_trash"}, http.StatusForbidden},
		{"remote_crypt", map[string]any{"name": "R10", "local_dir": localDir, "account_id": "acc-sync-sec", "remote_dir": "/sec/私密保险箱/docs"}, http.StatusForbidden},
		{"invalid_conflict_policy", map[string]any{"name": "R11", "local_dir": localDir, "account_id": "acc-sync-dst", "remote_dir": "/dst/S", "conflict_policy": "merge_all"}, http.StatusBadRequest},
		{"invalid_delete_policy", map[string]any{"name": "R12", "local_dir": localDir, "account_id": "acc-sync-dst", "remote_dir": "/dst/S", "delete_policy": "wipe"}, http.StatusBadRequest},
		{"invalid_cron", map[string]any{"name": "R13", "local_dir": localDir, "account_id": "acc-sync-dst", "remote_dir": "/dst/S", "schedule_cron": "bad cron"}, http.StatusBadRequest},
	}

	for _, tc := range invalidPayloads {
		code, raw := env.doJSON(t, http.MethodPost, "/api/sync-pairs", tc.body)
		if code != tc.status {
			t.Fatalf("%s: expected HTTP %d, got %d: %s", tc.name, tc.status, code, string(raw))
		}
	}

	// 2. 创建合法规则（验证盘内相对路径 "/SyncWork" 自动规范化为 "/dst/SyncWork" 且默认 keep_both / trash_only）
	code, raw := env.doJSON(t, http.MethodPost, "/api/sync-pairs", map[string]any{
		"name":       "项目文档双向同步",
		"local_dir":  localDir,
		"account_id": "acc-sync-dst",
		"remote_dir": "/SyncWork",
		"device_id":  "win-dev",
		"wifi_only":  true,
	})
	if code != http.StatusCreated {
		t.Fatalf("create sync pair failed %d: %s", code, string(raw))
	}
	var createOut struct {
		Pair store.SyncPair `json:"pair"`
	}
	if err := json.Unmarshal(raw, &createOut); err != nil {
		t.Fatal(err)
	}
	p := createOut.Pair
	if p.ID == "" || p.RemoteDir != "/dst/SyncWork" || p.ConflictPolicy != store.SyncConflictPolicyKeepBoth || p.DeletePolicy != store.SyncDeletePolicyTrashOnly || !p.Enabled || !p.WifiOnly {
		t.Fatalf("unexpected created pair: %+v", p)
	}

	// 3. List
	code, raw = env.doJSON(t, http.MethodGet, "/api/sync-pairs", nil)
	if code != http.StatusOK {
		t.Fatalf("list sync pairs failed %d: %s", code, string(raw))
	}
	var listOut struct {
		Pairs []store.SyncPair `json:"pairs"`
	}
	if err := json.Unmarshal(raw, &listOut); err != nil {
		t.Fatal(err)
	}
	if len(listOut.Pairs) != 1 || listOut.Pairs[0].ID != p.ID {
		t.Fatalf("unexpected list result: %+v", listOut)
	}

	// 4. Patch + 拒绝非法 Patch
	code, raw = env.doJSON(t, http.MethodPatch, "/api/sync-pairs/"+p.ID, map[string]any{
		"conflict_policy": "invalid_pol",
	})
	if code != http.StatusBadRequest {
		t.Fatalf("expected 400 on invalid patch policy, got %d: %s", code, string(raw))
	}

	code, raw = env.doJSON(t, http.MethodPatch, "/api/sync-pairs/"+p.ID, map[string]any{
		"name":          "项目文档同步V2",
		"wifi_only":     false,
		"enabled":       false,
		"ignore_rules":  "*.tmp",
		"schedule_cron": "*/30 * * * *",
	})
	if code != http.StatusOK {
		t.Fatalf("patch sync pair failed %d: %s", code, string(raw))
	}
	var patchOut struct {
		Pair store.SyncPair `json:"pair"`
	}
	if err := json.Unmarshal(raw, &patchOut); err != nil {
		t.Fatal(err)
	}
	if patchOut.Pair.Name != "项目文档同步V2" || patchOut.Pair.WifiOnly || patchOut.Pair.Enabled || patchOut.Pair.IgnoreRules != "*.tmp" || patchOut.Pair.ScheduleCron != "*/30 * * * *" {
		t.Fatalf("unexpected patched pair: %+v", patchOut.Pair)
	}

	// 5. Delete 及删后 404 检查
	code, raw = env.doJSON(t, http.MethodDelete, "/api/sync-pairs/"+p.ID, nil)
	if code != http.StatusOK {
		t.Fatalf("delete sync pair failed %d: %s", code, string(raw))
	}
	code, _ = env.doJSON(t, http.MethodPost, "/api/sync-pairs/"+p.ID+"/dry-run", map[string]any{})
	if code != http.StatusNotFound {
		t.Fatalf("expected 404 after delete on dry-run, got %d", code)
	}
	code, _ = env.doJSON(t, http.MethodGet, "/api/sync-pairs/"+p.ID+"/conflicts", nil)
	if code != http.StatusNotFound {
		t.Fatalf("expected 404 after delete on conflicts, got %d", code)
	}
}

func TestSyncHandlersDryRunRunAndConflictResolve(t *testing.T) {
	ctx := context.Background()
	env := setupSyncAPITestEnv(t)
	localDir := filepath.Join(env.tmpDir, "bidir_docs")
	if err := os.MkdirAll(localDir, 0o755); err != nil {
		t.Fatal(err)
	}

	code, raw := env.doJSON(t, http.MethodPost, "/api/sync-pairs", map[string]any{
		"name":            "三方与冲突测试",
		"local_dir":       localDir,
		"account_id":      "acc-sync-dst",
		"remote_dir":      "/dst/BidirWork",
		"device_id":       "laptop-b",
		"conflict_policy": "keep_both",
		"delete_policy":   "trash_only",
	})
	if code != http.StatusCreated {
		t.Fatalf("create failed %d: %s", code, string(raw))
	}
	var created struct {
		Pair store.SyncPair `json:"pair"`
	}
	if err := json.Unmarshal(raw, &created); err != nil {
		t.Fatal(err)
	}
	pairID := created.Pair.ID

	// 初始种子文件：both_u1.txt / both_u2.txt / both_u3.txt 先建基线
	baseT := time.Now().Add(-2 * time.Minute).Truncate(time.Second)
	writeSyncLocalFile(t, localDir, "both_u1.txt", "base-1", baseT)
	writeSyncLocalFile(t, localDir, "both_u2.txt", "base-2", baseT)
	writeSyncLocalFile(t, localDir, "both_u3.txt", "base-3", baseT)
	writeSyncLocalFile(t, localDir, "only_local.txt", "local-upload-content", baseT)

	// Dry-Run 验证只读：不修改云端目录
	code, raw = env.doJSON(t, http.MethodPost, "/api/sync-pairs/"+pairID+"/dry-run", map[string]any{})
	if code != http.StatusOK {
		t.Fatalf("dry-run failed %d: %s", code, string(raw))
	}
	var dryRep xfer.SyncRunReport
	if err := json.Unmarshal(raw, &dryRep); err != nil {
		t.Fatal(err)
	}
	if !dryRep.DryRun || dryRep.Pushed != 4 {
		t.Fatalf("unexpected initial dry-run report: %+v", dryRep)
	}
	if _, err := env.vfs.Stat(ctx, "/dst/BidirWork/only_local.txt"); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("dry-run must not mutate remote, stat err=%v", err)
	}

	// 首次 Run 建立基线并推送 4 个文件
	code, raw = env.doJSON(t, http.MethodPost, "/api/sync-pairs/"+pairID+"/run", map[string]any{})
	if code != http.StatusOK {
		t.Fatalf("initial run failed %d: %s", code, string(raw))
	}
	var initRep xfer.SyncRunReport
	if err := json.Unmarshal(raw, &initRep); err != nil {
		t.Fatal(err)
	}
	if initRep.DryRun || initRep.Pushed != 4 {
		t.Fatalf("unexpected initial run report: %+v", initRep)
	}

	// 制造双边独立修改触发 3 条冲突 + 1 条单边远端拉取
	tLocal := time.Now().Add(-30 * time.Second).Truncate(time.Second)
	tRemote := time.Now().Add(-15 * time.Second).Truncate(time.Second)
	writeSyncLocalFile(t, localDir, "both_u1.txt", "LOCAL-WIN-BODY-1", tLocal)
	writeSyncFakeRemoteFile(t, env.dstDrv, "/BidirWork", "both_u1.txt", "REMOTE-BODY-1", tRemote)

	writeSyncLocalFile(t, localDir, "both_u2.txt", "LOCAL-BODY-2", tLocal)
	writeSyncFakeRemoteFile(t, env.dstDrv, "/BidirWork", "both_u2.txt", "REMOTE-WIN-BODY-2", tRemote)

	writeSyncLocalFile(t, localDir, "both_u3.txt", "LOCAL-BOTH-3", tLocal)
	writeSyncFakeRemoteFile(t, env.dstDrv, "/BidirWork", "both_u3.txt", "REMOTE-BOTH-3", tRemote)

	writeSyncFakeRemoteFile(t, env.dstDrv, "/BidirWork", "only_remote.txt", "remote-pull-content", tRemote)
	env.vfs.InvalidatePath("/dst/BidirWork")

	// Dry-Run 验证探测到 3 个冲突和 1 个 pull，但不产生 conflict 台账
	code, raw = env.doJSON(t, http.MethodPost, "/api/sync-pairs/"+pairID+"/dry-run", map[string]any{})
	if code != http.StatusOK {
		t.Fatalf("conflict dry-run failed %d: %s", code, string(raw))
	}
	var cDry xfer.SyncRunReport
	_ = json.Unmarshal(raw, &cDry)
	if cDry.Conflicts != 3 || cDry.Pulled != 1 {
		t.Fatalf("expected 3 conflicts and 1 pull in dry-run, got %+v", cDry)
	}

	code, raw = env.doJSON(t, http.MethodGet, "/api/sync-pairs/"+pairID+"/conflicts", nil)
	if code != http.StatusOK {
		t.Fatalf("list conflicts failed %d: %s", code, string(raw))
	}
	var emptyConflicts struct {
		Conflicts []store.SyncConflict `json:"conflicts"`
	}
	_ = json.Unmarshal(raw, &emptyConflicts)
	if len(emptyConflicts.Conflicts) != 0 {
		t.Fatalf("dry-run must not persist sync_conflict, got %d", len(emptyConflicts.Conflicts))
	}

	// Run 落地 keep_both 冲突副本与单边拉取
	code, raw = env.doJSON(t, http.MethodPost, "/api/sync-pairs/"+pairID+"/run", map[string]any{})
	if code != http.StatusOK {
		t.Fatalf("conflict run failed %d: %s", code, string(raw))
	}
	var cRun xfer.SyncRunReport
	_ = json.Unmarshal(raw, &cRun)
	if cRun.Conflicts != 3 || cRun.Pulled != 1 {
		t.Fatalf("expected 3 conflicts and 1 pull in run, got %+v", cRun)
	}
	if got := readSyncLocalFile(t, localDir, "only_remote.txt"); got != "remote-pull-content" {
		t.Fatalf("pulled file content mismatch: %q", got)
	}

	// 检查 sync_pair 状态已回写
	code, raw = env.doJSON(t, http.MethodGet, "/api/sync-pairs", nil)
	if code != http.StatusOK {
		t.Fatalf("list pairs failed %d: %s", code, string(raw))
	}
	var pairsResp struct {
		Pairs []store.SyncPair `json:"pairs"`
	}
	_ = json.Unmarshal(raw, &pairsResp)
	if len(pairsResp.Pairs) != 1 || pairsResp.Pairs[0].LastRunAt == 0 || pairsResp.Pairs[0].LastSummary == "" {
		t.Fatalf("sync_pair run status not persisted: %+v", pairsResp.Pairs)
	}

	// 查询冲突列表
	code, raw = env.doJSON(t, http.MethodGet, "/api/sync-pairs/"+pairID+"/conflicts", nil)
	if code != http.StatusOK {
		t.Fatalf("list conflicts failed %d: %s", code, string(raw))
	}
	var cList struct {
		Conflicts []store.SyncConflict `json:"conflicts"`
	}
	_ = json.Unmarshal(raw, &cList)
	if len(cList.Conflicts) != 3 {
		t.Fatalf("expected 3 conflicts, got %d", len(cList.Conflicts))
	}

	byRel := make(map[string]store.SyncConflict)
	for _, item := range cList.Conflicts {
		if item.Resolved || !strings.Contains(item.ConflictPath, ".conflict-laptop-b-") {
			t.Fatalf("unexpected conflict item: %+v", item)
		}
		byRel[item.RelPath] = item
	}

	// 非法 choice 返回 400
	code, _ = env.doJSON(t, http.MethodPost, "/api/sync-pairs/"+pairID+"/conflicts/"+byRel["both_u1.txt"].ID+"/resolve", map[string]any{
		"choice": "drop_all",
	})
	if code != http.StatusBadRequest {
		t.Fatalf("expected 400 on invalid conflict choice, got %d", code)
	}

	// 裁决 1: use_local -> 回写本地冲突副本内容到双方原路径
	code, raw = env.doJSON(t, http.MethodPost, "/api/sync-pairs/"+pairID+"/conflicts/"+byRel["both_u1.txt"].ID+"/resolve", map[string]any{
		"choice": "use_local",
	})
	if code != http.StatusOK {
		t.Fatalf("resolve use_local failed %d: %s", code, string(raw))
	}
	var res1 struct {
		Conflict store.SyncConflict `json:"conflict"`
	}
	_ = json.Unmarshal(raw, &res1)
	if !res1.Conflict.Resolved {
		t.Fatalf("expected conflict resolved=true: %+v", res1.Conflict)
	}
	if got := readSyncLocalFile(t, localDir, "both_u1.txt"); got != "LOCAL-WIN-BODY-1" {
		t.Fatalf("local both_u1 after use_local = %q", got)
	}
	if got := readSyncRemoteFile(t, env.vfs, "/dst/BidirWork/both_u1.txt"); got != "LOCAL-WIN-BODY-1" {
		t.Fatalf("remote both_u1 after use_local = %q", got)
	}

	// 裁决 2: use_remote -> 拉取云端原路径内容覆盖本地原路径
	code, raw = env.doJSON(t, http.MethodPost, "/api/sync-pairs/"+pairID+"/conflicts/"+byRel["both_u2.txt"].ID+"/resolve", map[string]any{
		"choice": "use_remote",
	})
	if code != http.StatusOK {
		t.Fatalf("resolve use_remote failed %d: %s", code, string(raw))
	}
	if got := readSyncLocalFile(t, localDir, "both_u2.txt"); got != "REMOTE-WIN-BODY-2" {
		t.Fatalf("local both_u2 after use_remote = %q", got)
	}
	if got := readSyncRemoteFile(t, env.vfs, "/dst/BidirWork/both_u2.txt"); got != "REMOTE-WIN-BODY-2" {
		t.Fatalf("remote both_u2 after use_remote = %q", got)
	}

	// 裁决 3: keep_both -> 保留双方文件并标记 resolved=true
	code, raw = env.doJSON(t, http.MethodPost, "/api/sync-pairs/"+pairID+"/conflicts/"+byRel["both_u3.txt"].ID+"/resolve", map[string]any{
		"choice": "keep_both",
	})
	if code != http.StatusOK {
		t.Fatalf("resolve keep_both failed %d: %s", code, string(raw))
	}
	if got := readSyncLocalFile(t, localDir, "both_u3.txt"); got != "REMOTE-BOTH-3" {
		t.Fatalf("local both_u3 after keep_both = %q", got)
	}
	if got := readSyncLocalFile(t, localDir, byRel["both_u3.txt"].ConflictPath); got != "LOCAL-BOTH-3" {
		t.Fatalf("local conflict copy after keep_both = %q", got)
	}

	// include_resolved=false 过滤后应为空
	code, raw = env.doJSON(t, http.MethodGet, "/api/sync-pairs/"+pairID+"/conflicts?include_resolved=false", nil)
	if code != http.StatusOK {
		t.Fatalf("list unresolved conflicts failed %d: %s", code, string(raw))
	}
	var unresolved struct {
		Conflicts []store.SyncConflict `json:"conflicts"`
	}
	_ = json.Unmarshal(raw, &unresolved)
	if len(unresolved.Conflicts) != 0 {
		t.Fatalf("expected 0 unresolved conflicts, got %d", len(unresolved.Conflicts))
	}

	// 验证 op_log 已有 sync 记录
	logs, total, err := env.st.ListOpLogs(ctx, store.OpLogFilter{OpType: "sync", Limit: 50})
	if err != nil || total == 0 || len(logs) == 0 {
		t.Fatalf("expected sync op_logs persisted, total=%d err=%v", total, err)
	}
}

func TestSyncHandlersDeleteGateWifiOnlyAndReadOnly(t *testing.T) {
	ctx := context.Background()
	env := setupSyncAPITestEnv(t)
	localDir := filepath.Join(env.tmpDir, "gate_sync")
	if err := os.MkdirAll(localDir, 0o755); err != nil {
		t.Fatal(err)
	}

	// 创建 propagate_delete 规则
	code, raw := env.doJSON(t, http.MethodPost, "/api/sync-pairs", map[string]any{
		"name":          "删除门控测试",
		"local_dir":     localDir,
		"account_id":    "acc-sync-dst",
		"remote_dir":    "/dst/GateWork",
		"delete_policy": "propagate_delete",
		"wifi_only":     true,
	})
	if code != http.StatusCreated {
		t.Fatalf("create failed %d: %s", code, string(raw))
	}
	var created struct {
		Pair store.SyncPair `json:"pair"`
	}
	_ = json.Unmarshal(raw, &created)
	pairID := created.Pair.ID

	writeSyncLocalFile(t, localDir, "victim.txt", "victim-bytes", time.Now().Add(-time.Minute).Truncate(time.Second))
	code, raw = env.doJSON(t, http.MethodPost, "/api/sync-pairs/"+pairID+"/run", map[string]any{})
	if code != http.StatusOK {
		t.Fatalf("seed run failed %d: %s", code, string(raw))
	}

	// 删除本地文件；未开全局删除门控 (prefVFSAllowDelete != 1) 时，远端不得被物理删除
	if err := os.Remove(filepath.Join(localDir, "victim.txt")); err != nil {
		t.Fatal(err)
	}
	code, raw = env.doJSON(t, http.MethodPost, "/api/sync-pairs/"+pairID+"/run", map[string]any{})
	if code != http.StatusOK {
		t.Fatalf("gated run failed %d: %s", code, string(raw))
	}
	var gatedRep xfer.SyncRunReport
	_ = json.Unmarshal(raw, &gatedRep)
	if gatedRep.Deleted != 0 || gatedRep.Skipped == 0 {
		t.Fatalf("expected delete blocked by gate, got %+v", gatedRep)
	}
	if got := readSyncRemoteFile(t, env.vfs, "/dst/GateWork/victim.txt"); got != "victim-bytes" {
		t.Fatalf("remote victim.txt should still exist when gate closed, got %q", got)
	}

	// 切换至蜂窝网络：wifi_only=true 跳过执行并写入 skipped_network
	env.eng.SetNetworkState("cellular", true)
	code, raw = env.doJSON(t, http.MethodPost, "/api/sync-pairs/"+pairID+"/run", map[string]any{})
	if code != http.StatusOK {
		t.Fatalf("wifi skipped run failed %d: %s", code, string(raw))
	}
	var netRep xfer.SyncRunReport
	_ = json.Unmarshal(raw, &netRep)
	if !netRep.SkippedNetwork || netRep.Status != "skipped_network" {
		t.Fatalf("expected skipped_network report, got %+v", netRep)
	}

	// 恢复 Wi-Fi 并开启删除门控后执行物理删除传播
	env.eng.SetNetworkState("wifi", false)
	if err := env.st.SetPref(ctx, prefVFSAllowDelete, "1"); err != nil {
		t.Fatal(err)
	}
	code, raw = env.doJSON(t, http.MethodPost, "/api/sync-pairs/"+pairID+"/run", map[string]any{})
	if code != http.StatusOK {
		t.Fatalf("allowed delete run failed %d: %s", code, string(raw))
	}
	var delRep xfer.SyncRunReport
	_ = json.Unmarshal(raw, &delRep)
	if delRep.Deleted != 1 {
		t.Fatalf("expected 1 physical delete after gate enabled, got %+v", delRep)
	}
	if _, err := env.vfs.Stat(ctx, "/dst/GateWork/victim.txt"); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("expected victim.txt physically deleted from remote, got err=%v", err)
	}

	// 只读挂载在 Run 时必须返回 403
	roLocal := filepath.Join(env.tmpDir, "ro_local")
	_ = os.MkdirAll(roLocal, 0o755)
	code, raw = env.doJSON(t, http.MethodPost, "/api/sync-pairs", map[string]any{
		"name":       "只读盘保护",
		"local_dir":  roLocal,
		"account_id": "acc-sync-ro",
		"remote_dir": "/ro/RODir",
	})
	if code != http.StatusCreated {
		t.Fatalf("create ro pair failed %d: %s", code, string(raw))
	}
	var roCreated struct {
		Pair store.SyncPair `json:"pair"`
	}
	_ = json.Unmarshal(raw, &roCreated)
	code, raw = env.doJSON(t, http.MethodPost, "/api/sync-pairs/"+roCreated.Pair.ID+"/run", map[string]any{})
	if code != http.StatusForbidden {
		t.Fatalf("expected 403 running sync on readonly mount, got %d: %s", code, string(raw))
	}
}

func TestSyncHandlersConcurrentRunLockRace(t *testing.T) {
	env := setupSyncAPITestEnv(t)
	localDir := filepath.Join(env.tmpDir, "race_sync")
	if err := os.MkdirAll(localDir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeSyncLocalFile(t, localDir, "shared.txt", "concurrent-payload", time.Now().Add(-time.Minute).Truncate(time.Second))

	code, raw := env.doJSON(t, http.MethodPost, "/api/sync-pairs", map[string]any{
		"name":       "并发锁竞态测试",
		"local_dir":  localDir,
		"account_id": "acc-sync-dst",
		"remote_dir": "/dst/RaceWork",
	})
	if code != http.StatusCreated {
		t.Fatalf("create failed %d: %s", code, string(raw))
	}
	var created struct {
		Pair store.SyncPair `json:"pair"`
	}
	_ = json.Unmarshal(raw, &created)
	pairID := created.Pair.ID

	var wg sync.WaitGroup
	errCh := make(chan string, 16)
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			endpoint := "/api/sync-pairs/" + pairID + "/run"
			if idx%2 == 1 {
				endpoint = "/api/sync-pairs/" + pairID + "/dry-run"
			}
			stCode, body := env.doJSON(t, http.MethodPost, endpoint, map[string]any{})
			if stCode != http.StatusOK {
				errCh <- endpoint + " failed: " + string(body)
			}
		}(i)
	}
	wg.Wait()
	close(errCh)

	for msg := range errCh {
		t.Fatal(msg)
	}
	if got := readSyncRemoteFile(t, env.vfs, "/dst/RaceWork/shared.txt"); got != "concurrent-payload" {
		t.Fatalf("unexpected remote content after concurrent runs: %q", got)
	}
}
