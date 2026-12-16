package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lcq3327/rockpan/core/driver/fakedriver"
	"github.com/lcq3327/rockpan/core/store"
	"github.com/lcq3327/rockpan/core/vault"
	"github.com/lcq3327/rockpan/core/vfs"
	"github.com/lcq3327/rockpan/core/xfer"
)

type p5RenameDiffEnv struct {
	st     *store.Store
	vl     *vault.Vault
	vfs    *vfs.VFS
	eng    *xfer.Engine
	srv    *Server
	srcDrv *fakedriver.FakeDriver
	dstDrv *fakedriver.FakeDriver
	roDrv  *fakedriver.FakeDriver
	tmpDir string
}

func setupP5RenameDiffTestEnv(t *testing.T) *p5RenameDiffEnv {
	t.Helper()
	ctx := context.Background()
	tmp := t.TempDir()

	dbDir := filepath.Join(tmp, "appdata")
	if err := os.MkdirAll(dbDir, 0o755); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(ctx, filepath.Join(dbDir, "p5_rename_diff.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })

	memSeal, err := vault.NewMemorySealer()
	if err != nil {
		t.Fatal(err)
	}
	vl := vault.New(memSeal)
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
	srcDrv := fakedriver.New("acc-p5-src", "Quark", nil)
	dstDrv := fakedriver.New("acc-p5-dst", "BaiduNetdisk", nil)
	roDrv := fakedriver.New("acc-p5-ro", "Quark", nil)

	s801SeedAccountAndMount(t, st, vl, v,
		store.Account{ID: "acc-p5-src", Driver: "Quark", Label: "源夸克盘", PrimaryDriver: "Quark", Status: "ok"},
		store.Mount{ID: "mnt-p5-src", AccountID: "acc-p5-src", VFSPath: "/src", Profile: vfs.ProfileDocs},
		srcDrv,
	)
	s801SeedAccountAndMount(t, st, vl, v,
		store.Account{ID: "acc-p5-dst", Driver: "BaiduNetdisk", Label: "目标百度盘", PrimaryDriver: "BaiduNetdisk", Status: "ok"},
		store.Mount{ID: "mnt-p5-dst", AccountID: "acc-p5-dst", VFSPath: "/dst", Profile: vfs.ProfileDocs},
		dstDrv,
	)
	s801SeedAccountAndMount(t, st, vl, v,
		store.Account{ID: "acc-p5-ro", Driver: "Quark", Label: "只读网盘", PrimaryDriver: "Quark", Status: "ok"},
		store.Mount{ID: "mnt-p5-ro", AccountID: "acc-p5-ro", VFSPath: "/ro", Profile: vfs.ProfileDocs, ReadOnly: true},
		roDrv,
	)

	eng := xfer.NewEngine(xfer.Config{
		Store:               st,
		VFS:                 v,
		MaxConcurrent:       2,
		IdleTimeout:         5 * time.Second,
		CloudStageThreshold: 256 * 1024,
		CloudStagingDir:     filepath.Join(tmp, "cloud-staging"),
	})
	if err := eng.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(eng.Close)

	srv, err := NewServer(Config{
		ListenAddr: "127.0.0.1:0",
		Store:      st,
		Vault:      vl,
		VFS:        v,
		Xfer:       eng,
		Platform:   newS801MockPlatform(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Close(ctx) })

	return &p5RenameDiffEnv{
		st:     st,
		vl:     vl,
		vfs:    v,
		eng:    eng,
		srv:    srv,
		srcDrv: srcDrv,
		dstDrv: dstDrv,
		roDrv:  roDrv,
		tmpDir: tmp,
	}
}

func (e *p5RenameDiffEnv) doJSON(t *testing.T, method, path string, body any) (int, []byte) {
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
	req.Header.Set("Origin", e.srv.BaseURL())
	cli := &http.Client{Timeout: 15 * time.Second}
	resp, err := cli.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, raw
}

func readFakeFileContent(t *testing.T, drv *fakedriver.FakeDriver, path string) string {
	t.Helper()
	ctx := context.Background()
	lk, err := drv.ResolveLink(ctx, path, make(http.Header))
	if err != nil {
		t.Fatalf("ResolveLink(%s) 失败: %v", path, err)
	}
	rc, err := lk.OpenRange(ctx, 0, -1)
	if err != nil {
		t.Fatalf("OpenRange(%s) 失败: %v", path, err)
	}
	defer rc.Close()
	b, err := io.ReadAll(rc)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func waitAllXferDone(t *testing.T, st *store.Store, expectedCount int) {
	t.Helper()
	ctx := context.Background()
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		tasks, err := st.ListXferTasks(ctx, 100)
		if err == nil && len(tasks) >= expectedCount {
			done := 0
			for _, tk := range tasks {
				if tk.Status == "failed" {
					t.Fatalf("传输任务失败 (%s): %s", tk.ID, tk.ErrMsg)
				}
				if tk.Status == "done" {
					done++
				}
			}
			if done >= expectedCount {
				return
			}
		}
		time.Sleep(35 * time.Millisecond)
	}
	t.Fatalf("等待 %d 个传输任务完成超时", expectedCount)
}

func TestBatchRenameSwapCycleRollbackAndGuardsAPI(t *testing.T) {
	ctx := context.Background()
	env := setupP5RenameDiffTestEnv(t)
	now := time.Now()

	_ = env.srcDrv.MakeDir(ctx, "/", "work")
	_ = env.srcDrv.Put(ctx, "/work", "a.txt", bytes.NewReader([]byte("alpha-data")), 10, now)
	_ = env.srcDrv.Put(ctx, "/work", "b.txt", bytes.NewReader([]byte("beta-data")), 9, now)
	_ = env.srcDrv.Put(ctx, "/work", "taken.txt", bytes.NewReader([]byte("existing-data")), 13, now)

	_ = env.roDrv.MakeDir(ctx, "/", "work")
	_ = env.roDrv.Put(ctx, "/work", "ro.txt", bytes.NewReader([]byte("ro")), 2, now)

	// 1. 非法正则返回 400
	code, raw := env.doJSON(t, http.MethodPost, "/api/drives/acc-p5-src/batch-rename/preview", map[string]any{
		"paths": []string{"/work/a.txt"},
		"rules": []map[string]any{
			{"type": "replace", "find": "[bad-regex", "replace": "x", "use_regex": true},
		},
	})
	if code != http.StatusBadRequest {
		t.Fatalf("非法正则期望 400，实际 %d: %s", code, string(raw))
	}

	// 2. 与现存文件冲突 -> preview 标冲突，execute 严格 409 拒绝覆盖
	conflictReq := map[string]any{
		"paths": []string{"/work/a.txt"},
		"rules": []map[string]any{
			{"type": "replace", "find": "a.txt", "replace": "taken.txt"},
		},
	}
	code, raw = env.doJSON(t, http.MethodPost, "/api/drives/acc-p5-src/batch-rename/preview", conflictReq)
	if code != http.StatusOK {
		t.Fatalf("conflict preview 失败 %d: %s", code, string(raw))
	}
	var prevConf struct {
		Items       []vfs.BatchRenamePreviewItem `json:"items"`
		HasConflict bool                         `json:"has_conflict"`
	}
	if err := json.Unmarshal(raw, &prevConf); err != nil {
		t.Fatal(err)
	}
	if !prevConf.HasConflict || len(prevConf.Items) != 1 || prevConf.Items[0].Status != vfs.RenameStatusConflictExisting {
		t.Fatalf("期望 conflict_existing: %+v", prevConf)
	}

	code, raw = env.doJSON(t, http.MethodPost, "/api/drives/acc-p5-src/batch-rename/execute", conflictReq)
	if code != http.StatusConflict {
		t.Fatalf("冲突执行期望 409，实际 %d: %s", code, string(raw))
	}
	if got := readFakeFileContent(t, env.srcDrv, "/work/taken.txt"); got != "existing-data" {
		t.Fatalf("冲突文件不应被覆盖: got=%q", got)
	}

	// 3. 只读盘 403 拦截
	for _, ep := range []string{"preview", "execute", "rollback"} {
		body := map[string]any{"paths": []string{"/work/ro.txt"}, "rules": []map[string]any{{"type": "trim"}}}
		if ep == "rollback" {
			body = map[string]any{"batch_id": "bren-none"}
		}
		code, raw = env.doJSON(t, http.MethodPost, "/api/drives/acc-p5-ro/batch-rename/"+ep, body)
		if code != http.StatusForbidden {
			t.Fatalf("只读盘 %s 期望 403，实际 %d: %s", ep, code, string(raw))
		}
	}

	// 4. a.txt <-> b.txt 环形互换 + op_log + 一键回滚闭环
	swapReq := map[string]any{
		"paths": []string{"/work/a.txt", "/work/b.txt"},
		"rules": []map[string]any{
			{"type": "replace", "find": "a.txt", "replace": "__TMP_SWAP__"},
			{"type": "replace", "find": "b.txt", "replace": "a.txt"},
			{"type": "replace", "find": "__TMP_SWAP__", "replace": "b.txt"},
		},
	}
	code, raw = env.doJSON(t, http.MethodPost, "/api/drives/acc-p5-src/batch-rename/preview", swapReq)
	if code != http.StatusOK {
		t.Fatalf("swap preview 失败 %d: %s", code, string(raw))
	}
	var swapPrev struct {
		Items       []vfs.BatchRenamePreviewItem `json:"items"`
		HasConflict bool                         `json:"has_conflict"`
	}
	_ = json.Unmarshal(raw, &swapPrev)
	if swapPrev.HasConflict || len(swapPrev.Items) != 2 {
		t.Fatalf("互换预览不应冲突: %+v", swapPrev)
	}

	code, raw = env.doJSON(t, http.MethodPost, "/api/drives/acc-p5-src/batch-rename/execute", swapReq)
	if code != http.StatusOK {
		t.Fatalf("swap execute 失败 %d: %s", code, string(raw))
	}
	var execResp struct {
		OK           bool   `json:"ok"`
		BatchID      string `json:"batch_id"`
		RenamedCount int    `json:"renamed_count"`
	}
	_ = json.Unmarshal(raw, &execResp)
	if !execResp.OK || !strings.HasPrefix(execResp.BatchID, "bren-") || execResp.RenamedCount != 2 {
		t.Fatalf("swap execute 返回异常: %+v", execResp)
	}

	if gotA := readFakeFileContent(t, env.srcDrv, "/work/a.txt"); gotA != "beta-data" {
		t.Fatalf("互换后 /work/a.txt 内容异常: %q", gotA)
	}
	if gotB := readFakeFileContent(t, env.srcDrv, "/work/b.txt"); gotB != "alpha-data" {
		t.Fatalf("互换后 /work/b.txt 内容异常: %q", gotB)
	}
	entriesAfterSwap, _ := env.srcDrv.List(ctx, "/work")
	for _, ent := range entriesAfterSwap {
		if strings.HasPrefix(ent.Name, ".rp_ren_") {
			t.Fatalf("互换完成后不应残留临时文件: %s", ent.Name)
		}
	}

	logs, _, err := env.st.ListOpLogs(ctx, store.OpLogFilter{
		BatchID: execResp.BatchID,
		OpType:  "batch_rename",
		Status:  store.OpLogStatusOK,
		Limit:   200,
	})
	if err != nil || len(logs) != 2 {
		t.Fatalf("期望写入 2 条 batch_rename op_log: err=%v len=%d", err, len(logs))
	}

	// 一键回滚互换
	code, raw = env.doJSON(t, http.MethodPost, "/api/drives/acc-p5-src/batch-rename/rollback", map[string]any{
		"batch_id": execResp.BatchID,
	})
	if code != http.StatusOK {
		t.Fatalf("swap rollback 失败 %d: %s", code, string(raw))
	}
	var rbResp struct {
		OK            bool `json:"ok"`
		RestoredCount int  `json:"restored_count"`
	}
	_ = json.Unmarshal(raw, &rbResp)
	if !rbResp.OK || rbResp.RestoredCount != 2 {
		t.Fatalf("rollback 返回异常: %+v", rbResp)
	}
	if gotA := readFakeFileContent(t, env.srcDrv, "/work/a.txt"); gotA != "alpha-data" {
		t.Fatalf("回滚后 /work/a.txt 未恢复: %q", gotA)
	}
	if gotB := readFakeFileContent(t, env.srcDrv, "/work/b.txt"); gotB != "beta-data" {
		t.Fatalf("回滚后 /work/b.txt 未恢复: %q", gotB)
	}

	// 5. 回滚遭遇外部新增文件碰撞 -> 必须 409 Conflict 阻断
	code, raw = env.doJSON(t, http.MethodPost, "/api/drives/acc-p5-src/batch-rename/execute", map[string]any{
		"paths": []string{"/work/a.txt"},
		"rules": []map[string]any{{"type": "affix", "suffix": "_moved"}},
	})
	if code != http.StatusOK {
		t.Fatalf("单独重命名失败 %d: %s", code, string(raw))
	}
	var exec2 struct {
		BatchID string `json:"batch_id"`
	}
	_ = json.Unmarshal(raw, &exec2)

	// 外部在原位新建同名占位文件
	_ = env.srcDrv.Put(ctx, "/work", "a.txt", bytes.NewReader([]byte("external-new")), 12, time.Now())

	code, raw = env.doJSON(t, http.MethodPost, "/api/drives/acc-p5-src/batch-rename/rollback", map[string]any{
		"batch_id": exec2.BatchID,
	})
	if code != http.StatusConflict {
		t.Fatalf("外部文件占位回滚期望 409，实际 %d: %s", code, string(raw))
	}
	if got := readFakeFileContent(t, env.srcDrv, "/work/a.txt"); got != "external-new" {
		t.Fatalf("外部新增文件被错误覆盖: %q", got)
	}
}

func TestFolderDiffCloudLocalAdditiveSyncAndSecurityAPI(t *testing.T) {
	ctx := context.Background()
	env := setupP5RenameDiffTestEnv(t)
	now := time.Now().Truncate(time.Second)

	// 1. 本地安全黑名单防护（LOCALAPPDATA\RockPan、ROCKPAN_VAULT_KEY_FILE、vault.key 所在目录及文件本身）
	protBase := filepath.Join(env.tmpDir, "localappdata")
	t.Setenv("LOCALAPPDATA", protBase)
	rockpanProtected := filepath.Join(protBase, "RockPan")
	_ = os.MkdirAll(rockpanProtected, 0o755)

	keyParent := filepath.Join(env.tmpDir, "key_parent")
	_ = os.MkdirAll(keyParent, 0o755)
	customKeyFile := filepath.Join(keyParent, "custom_vault.key")
	_ = os.WriteFile(customKeyFile, []byte("key-secret"), 0o600)
	t.Setenv("ROCKPAN_VAULT_KEY_FILE", customKeyFile)

	vaultDir := filepath.Join(env.tmpDir, "vault_dir")
	_ = os.MkdirAll(vaultDir, 0o755)
	vaultKeyPath := filepath.Join(vaultDir, "vault.key")
	_ = os.WriteFile(vaultKeyPath, []byte("vault-key"), 0o600)

	normalLocal := filepath.Join(env.tmpDir, "normal_local")
	_ = os.MkdirAll(normalLocal, 0o755)
	_ = env.dstDrv.MakeDir(ctx, "/", "safe_cloud")

	forbiddenPaths := []string{
		rockpanProtected,
		customKeyFile,
		keyParent,
		vaultDir,
		vaultKeyPath,
	}
	for _, fp := range forbiddenPaths {
		code, raw := env.doJSON(t, http.MethodPost, "/api/vfs/diff", map[string]any{
			"left_kind":  "local",
			"left_path":  fp,
			"right_kind": "cloud",
			"right_path": "/dst/safe_cloud",
		})
		if code != http.StatusForbidden {
			t.Fatalf("敏感路径 %s 期望 403，实际 %d: %s", fp, code, string(raw))
		}
	}

	// 2. 网盘 <-> 网盘 差异对比 + 正向补齐（绝不删除对侧）
	_ = env.srcDrv.MakeDir(ctx, "/", "sync")
	_ = env.srcDrv.MakeDir(ctx, "/sync", "sub")
	_ = env.srcDrv.Put(ctx, "/sync", "only_l.txt", bytes.NewReader([]byte("left-only-payload")), 17, now)
	_ = env.srcDrv.Put(ctx, "/sync/sub", "nested.txt", bytes.NewReader([]byte("nested-payload")), 14, now)
	_ = env.srcDrv.Put(ctx, "/sync", "diff.txt", bytes.NewReader([]byte("new-content")), 11, now)
	_ = env.srcDrv.Put(ctx, "/sync", "same.txt", bytes.NewReader([]byte("same")), 4, now)

	_ = env.dstDrv.MakeDir(ctx, "/", "sync")
	_ = env.dstDrv.Put(ctx, "/sync", "only_r.txt", bytes.NewReader([]byte("right-keep")), 10, now)
	_ = env.dstDrv.Put(ctx, "/sync", "diff.txt", bytes.NewReader([]byte("old")), 3, now)
	_ = env.dstDrv.Put(ctx, "/sync", "same.txt", bytes.NewReader([]byte("same")), 4, now)

	code, raw := env.doJSON(t, http.MethodPost, "/api/vfs/diff", map[string]any{
		"left_kind":  "cloud",
		"left_path":  "/src/sync",
		"right_kind": "cloud",
		"right_path": "/dst/sync",
	})
	if code != http.StatusOK {
		t.Fatalf("cloud<->cloud diff 失败 %d: %s", code, string(raw))
	}
	var diffResp struct {
		Items     []vfs.FolderDiffItem `json:"items"`
		Truncated bool                 `json:"truncated"`
	}
	_ = json.Unmarshal(raw, &diffResp)
	catByRel := map[string]string{}
	for _, it := range diffResp.Items {
		catByRel[it.RelPath] = it.Category
	}
	if catByRel["only_l.txt"] != vfs.DiffCategoryOnlyLeft ||
		catByRel["only_r.txt"] != vfs.DiffCategoryOnlyRight ||
		catByRel["diff.txt"] != vfs.DiffCategorySizeOrTimeDiff ||
		catByRel["same.txt"] != vfs.DiffCategoryIdentical ||
		catByRel["sub/nested.txt"] != vfs.DiffCategoryOnlyLeft {
		t.Fatalf("diff 分类结果不符合预期: %+v", catByRel)
	}

	// 只读目标盘同步必须 403 拒绝
	_ = env.roDrv.MakeDir(ctx, "/", "sync")
	code, raw = env.doJSON(t, http.MethodPost, "/api/vfs/diff", map[string]any{
		"left_kind":      "cloud",
		"left_path":      "/src/sync",
		"right_kind":     "cloud",
		"right_path":     "/ro/sync",
		"sync_direction": "left_to_right",
		"sync_paths":     []string{"only_l.txt"},
	})
	if code != http.StatusForbidden {
		t.Fatalf("只读目标同步期望 403，实际 %d: %s", code, string(raw))
	}

	// 执行 left_to_right 正向补齐（包含一个 only_r.txt 验证绝不删除）
	code, raw = env.doJSON(t, http.MethodPost, "/api/vfs/diff", map[string]any{
		"left_kind":      "cloud",
		"left_path":      "/src/sync",
		"right_kind":     "cloud",
		"right_path":     "/dst/sync",
		"sync_direction": "left_to_right",
		"sync_paths":     []string{"only_l.txt", "sub/nested.txt", "diff.txt", "only_r.txt"},
		"on_conflict":    "overwrite",
	})
	if code != http.StatusOK {
		t.Fatalf("cloud->cloud sync 失败 %d: %s", code, string(raw))
	}
	var syncResp struct {
		OK     bool `json:"ok"`
		Queued int  `json:"queued"`
	}
	_ = json.Unmarshal(raw, &syncResp)
	if !syncResp.OK || syncResp.Queued != 3 {
		t.Fatalf("cloud->cloud sync 期望 queued=3: %+v", syncResp)
	}
	waitAllXferDone(t, env.st, 3)

	if got := readFakeFileContent(t, env.dstDrv, "/sync/only_l.txt"); got != "left-only-payload" {
		t.Fatalf("补齐 only_l.txt 内容异常: %q", got)
	}
	if got := readFakeFileContent(t, env.dstDrv, "/sync/sub/nested.txt"); got != "nested-payload" {
		t.Fatalf("补齐 sub/nested.txt 内容异常: %q", got)
	}
	if got := readFakeFileContent(t, env.dstDrv, "/sync/diff.txt"); got != "new-content" {
		t.Fatalf("覆盖 diff.txt 内容异常: %q", got)
	}
	if got := readFakeFileContent(t, env.dstDrv, "/sync/only_r.txt"); got != "right-keep" {
		t.Fatalf("目标端独有文件 only_r.txt 绝不能被删除或修改: %q", got)
	}

	// 3. 本地 <-> 网盘 对比与双向正向补齐
	localSyncDir := filepath.Join(env.tmpDir, "local_sync")
	_ = os.MkdirAll(localSyncDir, 0o755)
	_ = os.WriteFile(filepath.Join(localSyncDir, "local_only.txt"), []byte("from-local"), 0o644)
	_ = os.Chtimes(filepath.Join(localSyncDir, "local_only.txt"), now, now)
	_ = os.WriteFile(filepath.Join(localSyncDir, "shared.txt"), []byte("same"), 0o644)
	_ = os.Chtimes(filepath.Join(localSyncDir, "shared.txt"), now, now)

	_ = env.dstDrv.MakeDir(ctx, "/", "lc_sync")
	_ = env.dstDrv.Put(ctx, "/lc_sync", "cloud_only.txt", bytes.NewReader([]byte("from-cloud")), 10, now)
	_ = env.dstDrv.Put(ctx, "/lc_sync", "shared.txt", bytes.NewReader([]byte("same")), 4, now)

	// local -> cloud
	code, raw = env.doJSON(t, http.MethodPost, "/api/vfs/diff", map[string]any{
		"left_kind":      "local",
		"left_path":      localSyncDir,
		"right_kind":     "cloud",
		"right_path":     "/dst/lc_sync",
		"sync_direction": "left_to_right",
		"sync_paths":     []string{"local_only.txt"},
	})
	if code != http.StatusOK {
		t.Fatalf("local->cloud sync 失败 %d: %s", code, string(raw))
	}
	waitAllXferDone(t, env.st, 4)
	if got := readFakeFileContent(t, env.dstDrv, "/lc_sync/local_only.txt"); got != "from-local" {
		t.Fatalf("local->cloud 上传后内容异常: %q", got)
	}

	// cloud -> local
	code, raw = env.doJSON(t, http.MethodPost, "/api/vfs/diff", map[string]any{
		"left_kind":      "local",
		"left_path":      localSyncDir,
		"right_kind":     "cloud",
		"right_path":     "/dst/lc_sync",
		"sync_direction": "right_to_left",
		"sync_paths":     []string{"cloud_only.txt"},
	})
	if code != http.StatusOK {
		t.Fatalf("cloud->local sync 失败 %d: %s", code, string(raw))
	}
	waitAllXferDone(t, env.st, 5)
	dlBytes, err := os.ReadFile(filepath.Join(localSyncDir, "cloud_only.txt"))
	if err != nil || string(dlBytes) != "from-cloud" {
		t.Fatalf("cloud->local 下载后内容异常: err=%v got=%q", err, string(dlBytes))
	}
	if _, err := os.Stat(filepath.Join(localSyncDir, "local_only.txt")); err != nil {
		t.Fatalf("本地原有文件 local_only.txt 不应被删除: %v", err)
	}
}
