package api

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	stdpath "path"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/store"
	"github.com/lcq3327/rockpan/core/vault"
	"github.com/lcq3327/rockpan/core/vfs"
)

type p503MemFile struct {
	content []byte
	modTime time.Time
	isDir   bool
}

type p503MemDriver struct {
	accountID        string
	name             string
	mu               sync.Mutex
	files            map[string]p503MemFile
	invalidatedPaths []string
	failListPaths    map[string]error
}

func newP503MemDriver(accountID, name string) *p503MemDriver {
	return &p503MemDriver{
		accountID: accountID,
		name:      name,
		files: map[string]p503MemFile{
			"/": {isDir: true, modTime: time.Unix(1700000000, 0)},
		},
	}
}

func (d *p503MemDriver) AccountID() string  { return d.accountID }
func (d *p503MemDriver) DriverName() string { return d.name }
func (d *p503MemDriver) List(_ context.Context, dirPath string) ([]driver.Entry, error) {
	cleanDir := stdpath.Clean("/" + strings.TrimPrefix(strings.TrimSpace(dirPath), "/"))
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.failListPaths != nil {
		if fErr, ok := d.failListPaths[cleanDir]; ok {
			return nil, fErr
		}
	}
	if cur, ok := d.files[cleanDir]; !ok || !cur.isDir {
		return nil, errs.ErrNotFound
	}
	prefix := cleanDir + "/"
	if cleanDir == "/" {
		prefix = "/"
	}
	var out []driver.Entry
	for p, f := range d.files {
		if p == cleanDir || !strings.HasPrefix(p, prefix) {
			continue
		}
		rest := strings.TrimPrefix(p, prefix)
		if rest == "" || strings.Contains(rest, "/") {
			continue
		}
		out = append(out, driver.Entry{
			ID:      p,
			Path:    p,
			Name:    rest,
			Size:    int64(len(f.content)),
			ModTime: f.modTime,
			IsDir:   f.isDir,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}
func (d *p503MemDriver) Stat(_ context.Context, relPath string) (driver.Entry, error) {
	clean := stdpath.Clean("/" + strings.TrimPrefix(strings.TrimSpace(relPath), "/"))
	d.mu.Lock()
	defer d.mu.Unlock()
	f, ok := d.files[clean]
	if !ok {
		return driver.Entry{}, errs.ErrNotFound
	}
	return driver.Entry{
		ID:      clean,
		Path:    clean,
		Name:    stdpath.Base(clean),
		Size:    int64(len(f.content)),
		ModTime: f.modTime,
		IsDir:   f.isDir,
	}, nil
}
func (d *p503MemDriver) ResolveLink(_ context.Context, relPath string, _ http.Header) (*driver.ResolvedLink, error) {
	clean := stdpath.Clean("/" + strings.TrimPrefix(strings.TrimSpace(relPath), "/"))
	d.mu.Lock()
	f, ok := d.files[clean]
	d.mu.Unlock()
	if !ok || f.isDir {
		return nil, errs.ErrNotFound
	}
	cp := append([]byte(nil), f.content...)
	return &driver.ResolvedLink{
		ContentLength: int64(len(cp)),
		OpenRange: func(_ context.Context, start, length int64) (io.ReadCloser, error) {
			return io.NopCloser(bytes.NewReader(cp)), nil
		},
	}, nil
}
func (d *p503MemDriver) MakeDir(_ context.Context, parentPath, name string) error {
	cleanParent := stdpath.Clean("/" + strings.TrimPrefix(strings.TrimSpace(parentPath), "/"))
	full := stdpath.Join(cleanParent, name)
	d.mu.Lock()
	defer d.mu.Unlock()
	d.files[cleanParent] = p503MemFile{isDir: true, modTime: time.Now()}
	d.files[full] = p503MemFile{isDir: true, modTime: time.Now()}
	return nil
}
func (d *p503MemDriver) Rename(_ context.Context, relPath, newName string) error {
	src := stdpath.Clean("/" + strings.TrimPrefix(strings.TrimSpace(relPath), "/"))
	dst := stdpath.Join(stdpath.Dir(src), newName)
	d.mu.Lock()
	defer d.mu.Unlock()
	f, ok := d.files[src]
	if !ok {
		return errs.ErrNotFound
	}
	delete(d.files, src)
	d.files[dst] = f
	return nil
}
func (d *p503MemDriver) Move(_ context.Context, srcPath, dstDirPath string) error {
	src := stdpath.Clean("/" + strings.TrimPrefix(strings.TrimSpace(srcPath), "/"))
	dst := stdpath.Join(stdpath.Clean("/"+strings.TrimPrefix(strings.TrimSpace(dstDirPath), "/")), stdpath.Base(src))
	d.mu.Lock()
	defer d.mu.Unlock()
	f, ok := d.files[src]
	if !ok {
		return errs.ErrNotFound
	}
	delete(d.files, src)
	d.files[dst] = f
	return nil
}
func (d *p503MemDriver) Remove(_ context.Context, relPath string) error {
	clean := stdpath.Clean("/" + strings.TrimPrefix(strings.TrimSpace(relPath), "/"))
	d.mu.Lock()
	defer d.mu.Unlock()
	if _, ok := d.files[clean]; !ok {
		return errs.ErrNotFound
	}
	delete(d.files, clean)
	return nil
}
func (d *p503MemDriver) Put(_ context.Context, dstDirPath, name string, r io.Reader, _ int64, modTime time.Time) error {
	blob, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	cleanDir := stdpath.Clean("/" + strings.TrimPrefix(strings.TrimSpace(dstDirPath), "/"))
	full := stdpath.Join(cleanDir, name)
	d.mu.Lock()
	defer d.mu.Unlock()
	d.files[cleanDir] = p503MemFile{isDir: true, modTime: time.Now()}
	if modTime.IsZero() {
		modTime = time.Now()
	}
	d.files[full] = p503MemFile{content: blob, modTime: modTime}
	return nil
}
func (d *p503MemDriver) Quota(_ context.Context) (driver.QuotaInfo, error) {
	return driver.QuotaInfo{Total: 1024 * 1024, Used: 1024}, nil
}
func (d *p503MemDriver) InvalidatePathCache(relPath string) {
	clean := stdpath.Clean("/" + strings.TrimPrefix(strings.TrimSpace(relPath), "/"))
	d.mu.Lock()
	d.invalidatedPaths = append(d.invalidatedPaths, clean)
	d.mu.Unlock()
}
func (d *p503MemDriver) Close(_ context.Context) error { return nil }

func setupP503TestServer(t *testing.T) (*Server, *store.Store, *vfs.VFS, *vault.Vault) {
	t.Helper()
	ctx := context.Background()
	st, err := store.Open(ctx, ":memory:")
	if err != nil {
		t.Fatalf("store.Open failed: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	vlt := vault.New(nil)
	env, err := vlt.InitNew("")
	if err != nil {
		t.Fatalf("vault.InitNew failed: %v", err)
	}
	if err := st.SaveVaultMeta(ctx, store.VaultMeta{
		HasMasterPwd: env.HasMasterPwd,
		WrappedDEK:   env.WrappedDEK,
		Nonce:        env.Nonce,
		Salt:         env.Salt,
	}); err != nil {
		t.Fatalf("SaveVaultMeta failed: %v", err)
	}

	vfsInst := vfs.New(vfs.Config{StagingDir: t.TempDir()})
	srv, err := NewServer(Config{
		ListenAddr: "127.0.0.1:0",
		Store:      st,
		Vault:      vlt,
		VFS:        vfsInst,
		CryptKDF: &vfs.CryptKDFParams{
			Time:      1,
			MemoryKiB: 1024,
			Threads:   1,
		},
	})
	if err != nil {
		t.Fatalf("NewServer failed: %v", err)
	}
	return srv, st, vfsInst, vlt
}

func seedP503AccountMount(
	t *testing.T,
	srv *Server,
	st *store.Store,
	vfsInst *vfs.VFS,
	id, label, vfsPath string,
	readOnly bool,
	drv driver.FSDriver,
	cryptScope *string,
) {
	t.Helper()
	ctx := context.Background()
	if err := st.SaveAccountWithCredential(ctx, store.Account{
		ID:     id,
		Driver: drv.DriverName(),
		Label:  label,
		Status: "ok",
	}, store.Credential{
		AccountID: id,
		Cipher:    []byte("test-cipher-blob"),
		Nonce:     []byte("0123456789ab"),
	}); err != nil {
		t.Fatalf("SaveAccountWithCredential failed: %v", err)
	}

	m := store.Mount{
		ID:        "mnt-" + id,
		AccountID: id,
		VFSPath:   vfsPath,
		Profile:   vfs.ProfileDocs,
		ReadOnly:  readOnly,
		AutoMount: true,
	}
	if err := st.SaveMount(ctx, m); err != nil {
		t.Fatalf("SaveMount failed: %v", err)
	}

	actualDrv := drv
	if cryptScope != nil {
		salt, err := vfs.GenerateCryptSalt()
		if err != nil {
			t.Fatalf("GenerateCryptSalt failed: %v", err)
		}
		pass := []byte("pass-" + id + "-123456")
		cipherBlob, nonce, err := srv.cfg.Vault.SealCredential("crypt:"+m.ID, pass)
		if err != nil {
			t.Fatalf("SealCredential failed: %v", err)
		}
		env := cryptMountEnvelope{
			Enabled:      true,
			EncryptNames: true,
			ScopePrefix:  *cryptScope,
			SaltB64:      base64.RawStdEncoding.EncodeToString(salt),
			CipherB64:    base64.RawStdEncoding.EncodeToString(cipherBlob),
			NonceB64:     base64.RawStdEncoding.EncodeToString(nonce),
			UpdatedAt:    time.Now().Unix(),
		}
		rawEnv, _ := json.Marshal(env)
		if err := st.SetPref(ctx, prefCryptMountPrefix+m.ID, string(rawEnv)); err != nil {
			t.Fatalf("SetPref crypt envelope failed: %v", err)
		}
		cd, err := vfs.NewCryptDriver(drv, vfs.CryptOptions{
			Passphrase:   string(pass),
			Salt:         salt,
			EncryptNames: true,
			ScopePrefix:  *cryptScope,
			KDF:          *srv.cfg.CryptKDF,
		})
		if err != nil {
			t.Fatalf("NewCryptDriver failed: %v", err)
		}
		actualDrv = cd
	}

	if err := vfsInst.Mount(m, actualDrv); err != nil {
		t.Fatalf("vfs.Mount failed: %v", err)
	}
}

func TestStorageAnalyticsIsolatesCryptVault(t *testing.T) {
	srv, st, vfsInst, _ := setupP503TestServer(t)
	ctx := context.Background()

	// 1. 普通明文盘
	drvPlain := newP503MemDriver("acc-plain", "BaiduNetdisk")
	seedP503AccountMount(t, srv, st, vfsInst, "acc-plain", "明文百度盘", "/plain", false, drvPlain, nil)

	// 2. 局部 Crypt 加密盘（仅 /私密保险箱 加密）
	drvScoped := newP503MemDriver("acc-scoped", "BaiduNetdisk")
	scopedPrefix := "/私密保险箱"
	seedP503AccountMount(t, srv, st, vfsInst, "acc-scoped", "混合工作盘", "/mixed", false, drvScoped, &scopedPrefix)

	// 3. 整盘 Crypt 加密盘
	drvWhole := newP503MemDriver("acc-whole", "AliyundriveOpen")
	wholePrefix := ""
	seedP503AccountMount(t, srv, st, vfsInst, "acc-whole", "整盘保险箱", "/vault", false, drvWhole, &wholePrefix)

	oldTS := time.Now().Unix() - 240*86400
	recentTS := time.Now().Unix() - 5*86400

	// 刻意向 file_index_fts 写入明文路径以及残留的整盘/局部加密路径与 Crypt 密文工件，验证接口 0 泄漏过滤。
	if err := st.UpsertFileIndexEntries(ctx, []store.FileIndexEntry{
		{AccountID: "acc-plain", VFSPath: "/plain/video/demo.mp4", Name: "demo.mp4", Size: 4096, MTime: oldTS},
		{AccountID: "acc-plain", VFSPath: "/plain/empty_dir", Name: "empty_dir", Size: 0, MTime: recentTS, IsDir: true},
		{AccountID: "acc-plain", VFSPath: "/plain/rp1_leftover.rpcrypt", Name: "rp1_leftover.rpcrypt", Size: 7777, MTime: oldTS},
		{AccountID: "acc-scoped", VFSPath: "/mixed/docs/spec.pdf", Name: "spec.pdf", Size: 1024, MTime: recentTS},
		{AccountID: "acc-scoped", VFSPath: "/mixed/私密保险箱/secret_plan.pdf", Name: "secret_plan.pdf", Size: 999999, MTime: oldTS},
		{AccountID: "acc-scoped", VFSPath: "/mixed/私密保险箱/empty_vault_sub", Name: "empty_vault_sub", Size: 0, MTime: oldTS, IsDir: true},
		{AccountID: "acc-whole", VFSPath: "/vault/top_secret.iso", Name: "top_secret.iso", Size: 888888, MTime: oldTS},
		{AccountID: "acc-whole", VFSPath: "/vault/vault_empty", Name: "vault_empty", Size: 0, MTime: oldTS, IsDir: true},
	}); err != nil {
		t.Fatalf("UpsertFileIndexEntries failed: %v", err)
	}

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/storage/analytics?cold_days=90", nil)
	srv.routeAPI(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/storage/analytics status=%d body=%s", rec.Code, rec.Body.String())
	}

	bodyStr := rec.Body.String()
	for _, forbidden := range []string{
		"secret_plan",
		"top_secret",
		"私密保险箱",
		"empty_vault_sub",
		"vault_empty",
		"acc-whole",
		"整盘保险箱",
		"rp1_leftover",
		".rpcrypt",
	} {
		if strings.Contains(bodyStr, forbidden) {
			t.Fatalf("encrypted vault artifact %q leaked in analytics response: %s", forbidden, bodyStr)
		}
	}

	var report store.StorageAnalyticsReport
	if err := json.Unmarshal(rec.Body.Bytes(), &report); err != nil {
		t.Fatalf("unmarshal analytics report failed: %v", err)
	}
	if !report.EncryptedIsolated || report.ColdDays != 90 {
		t.Fatalf("unexpected report flags: isolated=%v cold_days=%d", report.EncryptedIsolated, report.ColdDays)
	}
	if report.TotalIndexedBytes != 5120 {
		t.Fatalf("TotalIndexedBytes = %d, want 5120", report.TotalIndexedBytes)
	}
	if len(report.ByAccount) != 2 || len(report.TopFiles) != 2 || len(report.ColdFiles) != 1 || len(report.EmptyDirs) != 0 {
		t.Fatalf("unexpected isolated report counts: %+v", report)
	}
	if report.ColdFiles[0].VFSPath != "/plain/video/demo.mp4" {
		t.Fatalf("unexpected cold_files: %+v", report)
	}
}

func TestCleanEmptyDirsDeleteGateAndLiveSafety(t *testing.T) {
	srv, st, vfsInst, _ := setupP503TestServer(t)
	ctx := context.Background()

	drvPlain := newP503MemDriver("acc-plain", "BaiduNetdisk")
	drvPlain.files["/empty_leaf"] = p503MemFile{isDir: true, modTime: time.Unix(1700000100, 0)}
	drvPlain.files["/parent_empty"] = p503MemFile{isDir: true, modTime: time.Unix(1700000100, 0)}
	drvPlain.files["/parent_empty/child_empty"] = p503MemFile{isDir: true, modTime: time.Unix(1700000100, 0)}
	drvPlain.files["/not_empty"] = p503MemFile{isDir: true, modTime: time.Unix(1700000100, 0)}
	drvPlain.files["/.rockpan_trash"] = p503MemFile{isDir: true, modTime: time.Unix(1700000100, 0)}
	drvPlain.files["/.rockpan_trash/sub"] = p503MemFile{isDir: true, modTime: time.Unix(1700000100, 0)}
	drvPlain.files["/私密保险箱"] = p503MemFile{isDir: true, modTime: time.Unix(1700000100, 0)}

	scopedPrefix := "/私密保险箱"
	seedP503AccountMount(t, srv, st, vfsInst, "acc-plain", "普通盘", "/plain", false, drvPlain, &scopedPrefix)

	drvRO := newP503MemDriver("acc-ro", "BaiduNetdisk")
	drvRO.files["/empty_ro"] = p503MemFile{isDir: true, modTime: time.Unix(1700000100, 0)}
	seedP503AccountMount(t, srv, st, vfsInst, "acc-ro", "只读盘", "/ro", true, drvRO, nil)

	// 写入索引以验证清理成功后会同步清除 file_index_fts 中的空目录记录
	if err := st.UpsertFileIndexEntries(ctx, []store.FileIndexEntry{
		{AccountID: "acc-plain", VFSPath: "/plain/empty_leaf", Name: "empty_leaf", Size: 0, MTime: 1700000100, IsDir: true},
		{AccountID: "acc-plain", VFSPath: "/plain/parent_empty/child_empty", Name: "child_empty", Size: 0, MTime: 1700000100, IsDir: true},
	}); err != nil {
		t.Fatalf("UpsertFileIndexEntries failed: %v", err)
	}

	// 1. 删除保护开关关闭时，硬门控必须立即返回 403 delete_gate_disabled
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/storage/clean-empty-dirs", bytes.NewBufferString(`{"vfs_paths":["/plain/empty_leaf"]}`))
	srv.routeAPI(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 when delete gate disabled, got %d body=%s", rec.Code, rec.Body.String())
	}
	var errPayload map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &errPayload)
	if errPayload["code"] != "delete_gate_disabled" {
		t.Fatalf("expected code=delete_gate_disabled, got %v", errPayload)
	}
	if _, ok := drvPlain.files["/empty_leaf"]; !ok {
		t.Fatalf("/empty_leaf must not be deleted while delete gate is disabled")
	}

	// 2. 开启删除保护开关，验证挂载根 / .rockpan_trash / 只读盘 / 加密目录均被拒绝
	if err := st.SetPref(ctx, prefVFSAllowDelete, "1"); err != nil {
		t.Fatalf("SetPref allow_delete failed: %v", err)
	}

	refuseCases := []struct {
		name     string
		vfsPath  string
		wantCode string
	}{
		{"mount_root", "/plain", "mount_root_forbidden"},
		{"trash_root", "/plain/.rockpan_trash", "trash_protected"},
		{"trash_sub", "/plain/.rockpan_trash/sub", "trash_protected"},
		{"readonly_drive", "/ro/empty_ro", "read_only_mount"},
		{"crypt_scope", "/plain/私密保险箱/empty_vault", "encrypted_vault_forbidden"},
	}
	for _, tc := range refuseCases {
		payload, _ := json.Marshal(map[string]any{"vfs_paths": []string{tc.vfsPath}})
		rec = httptest.NewRecorder()
		req = httptest.NewRequest(http.MethodPost, "/api/storage/clean-empty-dirs", bytes.NewReader(payload))
		srv.routeAPI(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("%s: expected 403 Forbidden, got %d body=%s", tc.name, rec.Code, rec.Body.String())
		}
		var out map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		if out["code"] != tc.wantCode {
			t.Fatalf("%s: expected code=%s, got %v", tc.name, tc.wantCode, out)
		}
	}

	// 3. 预热 VFS 目录缓存使其认为 /plain/not_empty 为空，随后向底层驱动注入新文件，验证实时二次 List 安全跳过
	if _, err := vfsInst.List(ctx, "/plain/not_empty"); err != nil {
		t.Fatalf("warm list failed: %v", err)
	}
	drvPlain.mu.Lock()
	drvPlain.files["/not_empty/keep.txt"] = p503MemFile{content: []byte("important"), modTime: time.Now()}
	drvPlain.mu.Unlock()

	// 写入扫描快照以验证清理成功后会同步移除已删目录与复核非空目录
	srv.emptyDirScans = map[string]*emptyDirScanJob{
		"emptys-test": {
			dto: EmptyDirScanDTO{
				ID:     "emptys-test",
				Status: "completed",
				DriveStatuses: []EmptyDirDriveStatusDTO{
					{DriveID: "acc-plain", DriveName: "普通盘", Status: "done", EmptyCount: 4},
				},
				Items: []EmptyDirItemDTO{
					{AccountID: "acc-plain", DriveID: "acc-plain", VFSPath: "/plain/empty_leaf", Path: "/empty_leaf", Kind: "leaf_empty"},
					{AccountID: "acc-plain", DriveID: "acc-plain", VFSPath: "/plain/parent_empty/child_empty", Path: "/parent_empty/child_empty", Kind: "leaf_empty"},
					{AccountID: "acc-plain", DriveID: "acc-plain", VFSPath: "/plain/parent_empty", Path: "/parent_empty", Kind: "nested_empty"},
					{AccountID: "acc-plain", DriveID: "acc-plain", VFSPath: "/plain/not_empty", Path: "/not_empty", Kind: "leaf_empty"},
				},
			},
		},
	}
	srv.latestEmptyDirID = "emptys-test"

	// 混合提交父子嵌套空目录（刻意把父目录放前面）+ 独立空目录 + 实际非空目录
	batchBody := `{"vfs_paths":["/plain/parent_empty","/plain/empty_leaf","/plain/parent_empty/child_empty","/plain/not_empty"]}`
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/storage/clean-empty-dirs", bytes.NewBufferString(batchBody))
	srv.routeAPI(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("clean-empty-dirs failed: status=%d body=%s", rec.Code, rec.Body.String())
	}

	var cleanOut struct {
		OK      bool     `json:"ok"`
		BatchID string   `json:"batch_id"`
		Deleted int      `json:"deleted"`
		Skipped int      `json:"skipped"`
		Errors  []string `json:"errors"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &cleanOut); err != nil {
		t.Fatalf("unmarshal clean-empty-dirs response failed: %v", err)
	}
	if !cleanOut.OK || cleanOut.Deleted != 3 || cleanOut.Skipped != 1 || len(cleanOut.Errors) != 0 {
		t.Fatalf("unexpected clean-empty-dirs response: %+v", cleanOut)
	}

	drvPlain.mu.Lock()
	_, leafExists := drvPlain.files["/empty_leaf"]
	_, childExists := drvPlain.files["/parent_empty/child_empty"]
	_, parentExists := drvPlain.files["/parent_empty"]
	_, nonEmptyExists := drvPlain.files["/not_empty"]
	_, keepFileExists := drvPlain.files["/not_empty/keep.txt"]
	invCopy := append([]string(nil), drvPlain.invalidatedPaths...)
	drvPlain.mu.Unlock()

	if leafExists || childExists || parentExists {
		t.Fatalf("expected all 3 empty dirs deleted, got leaf=%v child=%v parent=%v", leafExists, childExists, parentExists)
	}
	if !nonEmptyExists || !keepFileExists {
		t.Fatalf("non-empty directory must be preserved by live safety check")
	}

	// 验证底层 PathCacheInvalidator 被触发（含目标与父目录）
	invSet := make(map[string]bool, len(invCopy))
	for _, p := range invCopy {
		invSet[p] = true
	}
	if !invSet["/not_empty"] || !invSet["/"] || !invSet["/parent_empty"] || !invSet["/parent_empty/child_empty"] {
		t.Fatalf("expected PathCacheInvalidator invoked for targets and parents, got: %v", invCopy)
	}

	// 验证已删除空目录从索引清除，但复核非空的 /plain/not_empty/keep.txt 已自动回写 file_index_fts
	idxRows, sErr := st.SearchFileIndex(ctx, store.FileIndexQuery{AccountID: "acc-plain", Keyword: "keep.txt"})
	if sErr != nil || len(idxRows) != 1 || idxRows[0].VFSPath != "/plain/not_empty/keep.txt" {
		t.Fatalf("expected skipped non-empty dir children written back to file_index_fts, got=%+v err=%v", idxRows, sErr)
	}
	emptyIdxRows, _ := st.SearchFileIndex(ctx, store.FileIndexQuery{AccountID: "acc-plain", Keyword: "empty_leaf"})
	if len(emptyIdxRows) != 0 {
		t.Fatalf("expected deleted empty_leaf purged from file_index_fts, got=%+v", emptyIdxRows)
	}

	// 验证最新内存扫描快照已同步清除已删与非空目录
	latestJob, ok := srv.findEmptyDirJob("latest")
	if !ok {
		t.Fatalf("expected latest empty dir job present")
	}
	snap := latestJob.snapshotDTO()
	if snap.EmptyCount != 0 || len(snap.Items) != 0 || snap.DriveStatuses[0].EmptyCount != 0 {
		t.Fatalf("expected pruned empty scan snapshot, got: %+v", snap)
	}

	logs, total, err := st.ListOpLogs(ctx, store.OpLogFilter{BatchID: cleanOut.BatchID, OpType: "delete", Limit: 20})
	if err != nil {
		t.Fatalf("ListOpLogs failed: %v", err)
	}
	if total != 4 || len(logs) != 4 {
		t.Fatalf("expected 4 op_log records in batch %s, got total=%d logs=%+v", cleanOut.BatchID, total, logs)
	}
	statusByPath := make(map[string]string, len(logs))
	for _, l := range logs {
		statusByPath[l.SrcPath] = l.Status
	}
	if statusByPath["/plain/empty_leaf"] != store.OpLogStatusOK ||
		statusByPath["/plain/parent_empty/child_empty"] != store.OpLogStatusOK ||
		statusByPath["/plain/parent_empty"] != store.OpLogStatusOK ||
		statusByPath["/plain/not_empty"] != store.OpLogStatusSkipped {
		t.Fatalf("unexpected op_log statuses: %+v", statusByPath)
	}
}

func TestEmptyDirLiveScanZeroFalsePositivesAndCascade(t *testing.T) {
	srv, st, vfsInst, _ := setupP503TestServer(t)
	ctx := context.Background()

	drv := newP503MemDriver("acc-scan", "BaiduNetdisk")
	drv.files["/leaf_empty"] = p503MemFile{isDir: true, modTime: time.Unix(1700000100, 0)}
	drv.files["/cascade_root"] = p503MemFile{isDir: true, modTime: time.Unix(1700000100, 0)}
	drv.files["/cascade_root/cascade_leaf"] = p503MemFile{isDir: true, modTime: time.Unix(1700000100, 0)}
	drv.files["/has_file"] = p503MemFile{isDir: true, modTime: time.Unix(1700000100, 0)}
	drv.files["/has_file/doc.txt"] = p503MemFile{content: []byte("hello"), modTime: time.Unix(1700000100, 0)}
	drv.files["/mixed_parent"] = p503MemFile{isDir: true, modTime: time.Unix(1700000100, 0)}
	drv.files["/mixed_parent/empty_sub"] = p503MemFile{isDir: true, modTime: time.Unix(1700000100, 0)}
	drv.files["/mixed_parent/real_sub"] = p503MemFile{isDir: true, modTime: time.Unix(1700000100, 0)}
	drv.files["/mixed_parent/real_sub/keep.bin"] = p503MemFile{content: []byte("123"), modTime: time.Unix(1700000100, 0)}
	drv.files["/list_fail_parent"] = p503MemFile{isDir: true, modTime: time.Unix(1700000100, 0)}
	drv.files["/list_fail_parent/unreadable"] = p503MemFile{isDir: true, modTime: time.Unix(1700000100, 0)}
	drv.files["/deep_a"] = p503MemFile{isDir: true, modTime: time.Unix(1700000100, 0)}
	drv.files["/deep_a/deep_b"] = p503MemFile{isDir: true, modTime: time.Unix(1700000100, 0)}
	drv.files["/deep_a/deep_b/deep_c"] = p503MemFile{isDir: true, modTime: time.Unix(1700000100, 0)}
	drv.files["/deep_a/deep_b/deep_c/file.dat"] = p503MemFile{content: []byte("x"), modTime: time.Unix(1700000100, 0)}
	drv.files["/.rockpan_trash"] = p503MemFile{isDir: true, modTime: time.Unix(1700000100, 0)}
	drv.files["/.rockpan_trash/trash_empty"] = p503MemFile{isDir: true, modTime: time.Unix(1700000100, 0)}
	drv.files["/私密保险箱"] = p503MemFile{isDir: true, modTime: time.Unix(1700000100, 0)}
	drv.files["/私密保险箱/vault_empty"] = p503MemFile{isDir: true, modTime: time.Unix(1700000100, 0)}
	drv.failListPaths = map[string]error{
		"/list_fail_parent/unreadable": context.DeadlineExceeded,
	}

	scopedPrefix := "/私密保险箱"
	seedP503AccountMount(t, srv, st, vfsInst, "acc-scan", "主盘", "/scan", false, drv, &scopedPrefix)

	// 刻意在只读盘造一个空目录，验证返回 CanDelete=false
	drvRO := newP503MemDriver("acc-ro-scan", "BaiduNetdisk")
	drvRO.files["/ro_empty"] = p503MemFile{isDir: true, modTime: time.Unix(1700000100, 0)}
	seedP503AccountMount(t, srv, st, vfsInst, "acc-ro-scan", "只读盘", "/roscan", true, drvRO, nil)

	// 刻意预置脏索引：声称 /has_file 无子项，验证实盘扫描绝不受其误导
	_ = st.UpsertFileIndexEntries(ctx, []store.FileIndexEntry{
		{AccountID: "acc-scan", VFSPath: "/scan/has_file", Name: "has_file", IsDir: true},
	})

	// 1. max_depth=1 扫描：deep_a 因子目录 deep_b 超出深度上限绝不能判空；unreadable 失败导致其父目录也不判空
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/storage/empty-dirs/scans", bytes.NewBufferString(`{"drive_ids":["acc-scan","acc-ro-scan"],"max_depth":1}`))
	srv.routeAPI(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("start empty dir scan failed: code=%d body=%s", rec.Code, rec.Body.String())
	}
	var started EmptyDirScanDTO
	if err := json.Unmarshal(rec.Body.Bytes(), &started); err != nil {
		t.Fatalf("unmarshal start resp failed: %v", err)
	}
	var done EmptyDirScanDTO
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		gRec := httptest.NewRecorder()
		gReq := httptest.NewRequest(http.MethodGet, "/api/storage/empty-dirs/scans/"+started.ID, nil)
		srv.routeAPI(gRec, gReq)
		if gRec.Code != http.StatusOK {
			t.Fatalf("get scan failed: code=%d body=%s", gRec.Code, gRec.Body.String())
		}
		_ = json.Unmarshal(gRec.Body.Bytes(), &done)
		if done.Status != "running" {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if done.Status != "completed" || !done.Truncated {
		t.Fatalf("expected completed truncated scan under max_depth=1, got: %+v", done)
	}
	depth1Set := make(map[string]EmptyDirItemDTO, len(done.Items))
	for _, it := range done.Items {
		depth1Set[it.VFSPath] = it
	}
	for _, forbidden := range []string{"/scan/has_file", "/scan/mixed_parent", "/scan/list_fail_parent", "/scan/list_fail_parent/unreadable", "/scan/deep_a", "/scan/.rockpan_trash", "/scan/私密保险箱", "/scan/cascade_root"} {
		if _, leaked := depth1Set[forbidden]; leaked {
			t.Fatalf("false positive or protected dir %q appeared under max_depth=1: %+v", forbidden, done.Items)
		}
	}
	if _, ok := depth1Set["/scan/leaf_empty"]; !ok {
		t.Fatalf("expected /scan/leaf_empty detected, got: %+v", done.Items)
	}
	if roItem, ok := depth1Set["/roscan/ro_empty"]; !ok || roItem.CanDelete {
		t.Fatalf("expected /roscan/ro_empty with CanDelete=false, got: %+v", roItem)
	}

	// 2. max_depth=10 完整扫描：识别 leaf_empty 与级联空目录 cascade_root -> cascade_leaf
	rec2 := httptest.NewRecorder()
	req2 := httptest.NewRequest(http.MethodPost, "/api/storage/empty-dirs/scans", bytes.NewBufferString(`{"drive_ids":["acc-scan"],"max_depth":10}`))
	srv.routeAPI(rec2, req2)
	var started2 EmptyDirScanDTO
	_ = json.Unmarshal(rec2.Body.Bytes(), &started2)
	var done2 EmptyDirScanDTO
	deadline2 := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline2) {
		gRec := httptest.NewRecorder()
		gReq := httptest.NewRequest(http.MethodGet, "/api/storage/empty-dirs/scans/latest", nil)
		srv.routeAPI(gRec, gReq)
		_ = json.Unmarshal(gRec.Body.Bytes(), &done2)
		if done2.Status != "running" {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if done2.Status != "completed" || done2.EmptyCount != 4 || done2.LeafEmptyCount != 3 || done2.NestedEmptyCount != 1 {
		t.Fatalf("expected 4 empty dirs (3 leaf + 1 nested), got: %+v", done2)
	}
	gotByPath := make(map[string]EmptyDirItemDTO, len(done2.Items))
	for _, it := range done2.Items {
		gotByPath[it.VFSPath] = it
	}
	if gotByPath["/scan/cascade_root"].Kind != "nested_empty" || gotByPath["/scan/cascade_root"].EmptySubdirCount != 1 {
		t.Fatalf("expected cascade_root as nested_empty with 1 subdir, got: %+v", gotByPath["/scan/cascade_root"])
	}
	if gotByPath["/scan/mixed_parent/empty_sub"].Kind != "leaf_empty" {
		t.Fatalf("expected mixed_parent/empty_sub detected as leaf_empty, got: %+v", gotByPath["/scan/mixed_parent/empty_sub"])
	}
	if _, bad := gotByPath["/scan/mixed_parent"]; bad {
		t.Fatalf("mixed_parent containing real file must not be empty")
	}
	if _, bad := gotByPath["/scan/list_fail_parent"]; bad {
		t.Fatalf("list_fail_parent containing unreadable child must not be empty")
	}

	// 3. 取消接口幂等校验
	cRec := httptest.NewRecorder()
	cReq := httptest.NewRequest(http.MethodPost, "/api/storage/empty-dirs/scans/"+done2.ID+"/cancel", nil)
	srv.routeAPI(cRec, cReq)
	if cRec.Code != http.StatusOK {
		t.Fatalf("cancel endpoint failed: code=%d body=%s", cRec.Code, cRec.Body.String())
	}
}
