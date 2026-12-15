package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	stdpath "path"
	"sort"
	"strconv"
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

type s704MemFile struct {
	content []byte
	modTime time.Time
	isDir   bool
}

type s704MemDriver struct {
	accountID string
	name      string
	mu        sync.Mutex
	files     map[string]s704MemFile
	failPutFn func() bool
}

func newS704MemDriver(accountID, name string) *s704MemDriver {
	return &s704MemDriver{
		accountID: accountID,
		name:      name,
		files: map[string]s704MemFile{
			"/": {isDir: true, modTime: time.Unix(1700000000, 0)},
		},
	}
}

func (d *s704MemDriver) AccountID() string  { return d.accountID }
func (d *s704MemDriver) DriverName() string { return d.name }
func (d *s704MemDriver) List(_ context.Context, dirPath string) ([]driver.Entry, error) {
	cleanDir := stdpath.Clean("/" + strings.TrimPrefix(strings.TrimSpace(dirPath), "/"))
	d.mu.Lock()
	defer d.mu.Unlock()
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
func (d *s704MemDriver) Stat(_ context.Context, relPath string) (driver.Entry, error) {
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
func (d *s704MemDriver) ResolveLink(_ context.Context, relPath string, _ http.Header) (*driver.ResolvedLink, error) {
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
			if start < 0 {
				start = 0
			}
			if int(start) > len(cp) {
				start = int64(len(cp))
			}
			end := len(cp)
			if length > 0 && int(start+length) < end {
				end = int(start + length)
			}
			return io.NopCloser(bytes.NewReader(cp[start:end])), nil
		},
	}, nil
}
func (d *s704MemDriver) MakeDir(_ context.Context, parentPath, name string) error {
	cleanParent := stdpath.Clean("/" + strings.TrimPrefix(strings.TrimSpace(parentPath), "/"))
	full := stdpath.Join(cleanParent, name)
	d.mu.Lock()
	defer d.mu.Unlock()
	d.files[cleanParent] = s704MemFile{isDir: true, modTime: time.Now()}
	d.files[full] = s704MemFile{isDir: true, modTime: time.Now()}
	return nil
}
func (d *s704MemDriver) Rename(_ context.Context, relPath, newName string) error {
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
func (d *s704MemDriver) Move(_ context.Context, srcPath, dstDirPath string) error {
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
func (d *s704MemDriver) Remove(_ context.Context, relPath string) error {
	clean := stdpath.Clean("/" + strings.TrimPrefix(strings.TrimSpace(relPath), "/"))
	d.mu.Lock()
	defer d.mu.Unlock()
	if _, ok := d.files[clean]; !ok {
		return errs.ErrNotFound
	}
	delete(d.files, clean)
	return nil
}
func (d *s704MemDriver) Put(_ context.Context, dstDirPath, name string, r io.Reader, _ int64, modTime time.Time) error {
	if d.failPutFn != nil && d.failPutFn() {
		return errs.WrapWithDetail(errs.ErrNetwork, "mock", "put", "injected_net_err", "模拟网络闪断写入失败", errors.New("eof"))
	}
	blob, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	cleanDir := stdpath.Clean("/" + strings.TrimPrefix(strings.TrimSpace(dstDirPath), "/"))
	full := stdpath.Join(cleanDir, name)
	d.mu.Lock()
	defer d.mu.Unlock()
	d.files[cleanDir] = s704MemFile{isDir: true, modTime: time.Now()}
	if modTime.IsZero() {
		modTime = time.Now()
	}
	d.files[full] = s704MemFile{content: blob, modTime: modTime}
	return nil
}
func (d *s704MemDriver) Quota(_ context.Context) (driver.QuotaInfo, error) {
	return driver.QuotaInfo{Total: 1024 * 1024, Used: 1024}, nil
}
func (d *s704MemDriver) Close(_ context.Context) error { return nil }

func setupS704APITestServer(t *testing.T) (*Server, *store.Store, *vfs.VFS, *vault.Vault) {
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
		t.Fatalf("InitNew failed: %v", err)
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
	})
	if err != nil {
		t.Fatalf("NewServer failed: %v", err)
	}
	return srv, st, vfsInst, vlt
}

func seedS704AccountMount(t *testing.T, st *store.Store, vfsInst *vfs.VFS, id, label, vfsPath string, drv driver.FSDriver, cryptCfg *vfs.CryptOptions) {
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
		AutoMount: true,
	}
	if err := st.SaveMount(ctx, m); err != nil {
		t.Fatalf("SaveMount failed: %v", err)
	}
	actualDrv := drv
	if cryptCfg != nil {
		cd, err := vfs.NewCryptDriver(drv, *cryptCfg)
		if err != nil {
			t.Fatalf("NewCryptDriver failed: %v", err)
		}
		actualDrv = cd
	}
	if err := vfsInst.Mount(m, actualDrv); err != nil {
		t.Fatalf("vfs.Mount failed: %v", err)
	}
}

func TestSearchAndReindexAPIIsolatesPrivateVaultZeroRows(t *testing.T) {
	srv, st, vfsInst, _ := setupS704APITestServer(t)
	ctx := context.Background()

	// 普通工作盘（含局部 /私密保险箱）
	drvPlain := newS704MemDriver("acc-work", "BaiduNetdisk")
	drvPlain.files["/工作"] = s704MemFile{isDir: true, modTime: time.Unix(1700000050, 0)}
	drvPlain.files["/工作/年度计划.md"] = s704MemFile{content: []byte("# Plan"), modTime: time.Unix(1700000100, 0)}
	drvPlain.files["/私密保险箱"] = s704MemFile{isDir: true, modTime: time.Unix(1700000150, 0)}
	drvPlain.files["/私密保险箱/rp1_CIPHER_FILE"] = s704MemFile{content: []byte("cipher-payload"), modTime: time.Unix(1700000200, 0)}
	saltWork, _ := vfs.GenerateCryptSalt()
	seedS704AccountMount(t, st, vfsInst, "acc-work", "办公百度盘", "/work", drvPlain, &vfs.CryptOptions{
		Passphrase:   "pass-work-123",
		Salt:         saltWork,
		EncryptNames: true,
		ScopePrefix:  "/私密保险箱",
	})

	// 整盘私密保险箱
	drvVault := newS704MemDriver("acc-vault", "AliyunDrive")
	drvVault.files["/机密合同.pdf"] = s704MemFile{content: []byte("secret-pdf"), modTime: time.Unix(1700000300, 0)}
	saltVault, _ := vfs.GenerateCryptSalt()
	seedS704AccountMount(t, st, vfsInst, "acc-vault", "整盘保险箱", "/vault", drvVault, &vfs.CryptOptions{
		Passphrase:   "pass-vault-456",
		Salt:         saltVault,
		EncryptNames: false,
		ScopePrefix:  "",
	})

	// 1. 尝试显式对局部保险箱建索引必须被 403 拒绝
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/search/reindex", bytes.NewBufferString(`{"drive_id":"acc-work","path":"/私密保险箱"}`))
	srv.routeAPI(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 Forbidden for vault reindex, got %d body=%s", rec.Code, rec.Body.String())
	}

	// 2. 全盘重建索引后，SQLite file_index_fts 中密区记录必须恒为 0
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/search/reindex", bytes.NewBufferString(`{}`))
	srv.routeAPI(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("reindex failed: status=%d body=%s", rec.Code, rec.Body.String())
	}

	vaultRows, err := st.CountFileIndexByAccount(ctx, "acc-vault")
	if err != nil || vaultRows != 0 {
		t.Fatalf("whole-drive vault must have 0 rows in file_index_fts, got=%d err=%v", vaultRows, err)
	}
	cipherLeak, err := st.SearchFileIndex(ctx, store.FileIndexQuery{Keyword: "CIPHER", AccountID: "acc-work"})
	if err != nil || len(cipherLeak) != 0 {
		t.Fatalf("cipher residue must not enter file_index_fts, got=%+v err=%v", cipherLeak, err)
	}
	plainHits, err := st.SearchFileIndex(ctx, store.FileIndexQuery{Keyword: "年度计划"})
	if err != nil || len(plainHits) != 1 {
		t.Fatalf("expected plaintext hit indexed, got=%+v err=%v", plainHits, err)
	}

	// 3. 跨盘全局搜索，返回相对 path（不含挂载前缀 /work），且保险箱盘标注 Skipped=true
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/search?q="+strings.ReplaceAll("年度计划", " ", "%20")+"&scope=all", nil)
	srv.routeAPI(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/search failed: status=%d body=%s", rec.Code, rec.Body.String())
	}
	var resp SearchResponseDTO
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal search response failed: %v", err)
	}
	if len(resp.Hits) != 1 || resp.Hits[0].DriveID != "acc-work" || resp.Hits[0].Path != "/工作/年度计划.md" || resp.Hits[0].Drive != "办公百度盘" {
		t.Fatalf("unexpected SearchResponseDTO hits: %+v", resp.Hits)
	}
	var sawVaultSkipped bool
	for _, src := range resp.Sources {
		if src.DriveID == "acc-vault" && src.Skipped && src.Reason == "encrypted_vault" {
			sawVaultSkipped = true
		}
	}
	if !sawVaultSkipped {
		t.Fatalf("expected acc-vault skipped status in Sources, got %+v", resp.Sources)
	}
}

func TestOpLogBatchRecordingAndRetryClosure(t *testing.T) {
	srv, _, vfsInst, _ := setupS704APITestServer(t)
	ctx := context.Background()

	srcDrv := newS704MemDriver("acc-src", "WebDAV")
	srcDrv.files["/src.txt"] = s704MemFile{
		content: []byte("hello-oplog-retry"),
		modTime: time.Unix(1700000500, 0),
	}
	var failPut = true
	dstDrv := newS704MemDriver("acc-dst", "OneDrive")
	dstDrv.failPutFn = func() bool { return failPut }

	if err := vfsInst.Mount(store.Mount{ID: "ms", AccountID: "acc-src", VFSPath: "/src", Profile: vfs.ProfileDocs}, srcDrv); err != nil {
		t.Fatal(err)
	}
	if err := vfsInst.Mount(store.Mount{ID: "md", AccountID: "acc-dst", VFSPath: "/dst", Profile: vfs.ProfileDocs}, dstDrv); err != nil {
		t.Fatal(err)
	}

	// 1. 执行 mkdir（成功）+ cross-drive copy（失败），共享同一 batch_id
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/vfs/mkdir", bytes.NewBufferString(`{"parent_path":"/dst","name":"Archive","batch_id":"batch-ui-1"}`))
	srv.routeAPI(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("mkdir failed: %d %s", rec.Code, rec.Body.String())
	}

	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/vfs/copy", bytes.NewBufferString(`{"src_path":"/src/src.txt","dst_dir":"/dst/Archive","on_conflict":"overwrite","batch_id":"batch-ui-1"}`))
	srv.routeAPI(rec, req)
	if rec.Code == http.StatusOK {
		t.Fatalf("expected initial copy failure, got 200")
	}

	// 2. 查询 op_log 按 batch_id 与 status=failed 过滤
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/op-logs?batch_id=batch-ui-1&status=failed", nil)
	srv.routeAPI(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("list op-logs failed: %d %s", rec.Code, rec.Body.String())
	}
	var logList OpLogListDTO
	if err := json.Unmarshal(rec.Body.Bytes(), &logList); err != nil {
		t.Fatal(err)
	}
	if logList.Total != 1 || len(logList.Items) != 1 || logList.Items[0].OpType != "copy" || logList.Items[0].DstPath != "/dst/Archive/src.txt" {
		t.Fatalf("unexpected failed op_log list: %+v", logList)
	}
	failedID := logList.Items[0].ID

	// 3. 恢复远端写入能力并单条重试 /api/op-logs/{id}/retry，验证闭环状态翻转为 ok 且文件落地
	failPut = false
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/op-logs/"+strconv.FormatInt(failedID, 10)+"/retry", nil)
	srv.routeAPI(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("retry op_log failed: %d %s", rec.Code, rec.Body.String())
	}
	var retryResp struct {
		OK   bool        `json:"ok"`
		Item store.OpLog `json:"item"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &retryResp); err != nil {
		t.Fatal(err)
	}
	if !retryResp.OK || retryResp.Item.Status != store.OpLogStatusOK || retryResp.Item.ErrMsg != "" {
		t.Fatalf("expected retried item ok, got %+v", retryResp)
	}

	ent, err := vfsInst.Stat(ctx, "/dst/Archive/src.txt")
	if err != nil || ent.Size != int64(len("hello-oplog-retry")) {
		t.Fatalf("expected retried copied file on dst, got ent=%+v err=%v", ent, err)
	}

	// 4. 对已成功记录再次点击重试必须返回 400（仅失败记录可重跑，不做自动撤销）
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/op-logs/"+strconv.FormatInt(failedID, 10)+"/retry", nil)
	srv.routeAPI(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 retrying already-ok op_log, got %d body=%s", rec.Code, rec.Body.String())
	}
}

type s804SearchableMemDriver struct {
	*s704MemDriver
}

func (d *s804SearchableMemDriver) Search(_ context.Context, _ string, keyword string, limit int) ([]driver.Entry, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	kw := strings.ToLower(strings.TrimSpace(keyword))
	var out []driver.Entry
	for p, f := range d.files {
		if p == "/" {
			continue
		}
		name := stdpath.Base(p)
		if kw != "" && !strings.Contains(strings.ToLower(name), kw) {
			continue
		}
		out = append(out, driver.Entry{
			ID:      p,
			Path:    p,
			Name:    name,
			Size:    int64(len(f.content)),
			ModTime: f.modTime,
			IsDir:   f.isDir,
		})
		if limit > 0 && len(out) >= limit {
			break
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out, nil
}

func setupS804SearchTestServer(t *testing.T) (*Server, *store.Store, *driver.Manager, *vfs.VFS) {
	t.Helper()
	ctx := context.Background()
	tmp := t.TempDir()
	st, err := store.Open(ctx, ":memory:")
	if err != nil {
		t.Fatalf("store.Open failed: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	sealer, _ := vault.NewMemorySealer()
	vlt := vault.New(sealer)
	env, err := vlt.InitNew("")
	if err != nil {
		t.Fatalf("InitNew failed: %v", err)
	}
	if err := st.SaveVaultMeta(ctx, store.VaultMeta{
		HasMasterPwd: env.HasMasterPwd,
		WrappedDEK:   env.WrappedDEK,
		Nonce:        env.Nonce,
		Salt:         env.Salt,
	}); err != nil {
		t.Fatalf("SaveVaultMeta failed: %v", err)
	}

	mgr, err := driver.NewManager(driver.ManagerConfig{
		DataDir: tmp,
		TempDir: tmp,
		Store:   st,
		Vault:   vlt,
	})
	if err != nil {
		t.Fatalf("driver.NewManager failed: %v", err)
	}

	vfsInst := vfs.New(vfs.Config{StagingDir: tmp})
	srv, err := NewServer(Config{
		ListenAddr: "127.0.0.1:0",
		Store:      st,
		Vault:      vlt,
		DriverMgr:  mgr,
		VFS:        vfsInst,
	})
	if err != nil {
		t.Fatalf("NewServer failed: %v", err)
	}
	return srv, st, mgr, vfsInst
}

func TestCrossDriveSearchAllAutoActivatesUnmountedConfiguredDrives(t *testing.T) {
	srv, st, mgr, vfsInst := setupS804SearchTestServer(t)
	ctx := context.Background()

	// 1. 已激活挂载到 VFS 的网盘
	drvMounted := newS704MemDriver("acc-mounted", "Quark")
	drvMounted.files["/报告"] = s704MemFile{isDir: true, modTime: time.Unix(1700000100, 0)}
	drvMounted.files["/报告/季度总结.md"] = s704MemFile{content: []byte("summary"), modTime: time.Unix(1700000400, 0)}
	seedS704AccountMount(t, st, vfsInst, "acc-mounted", "已挂夸克盘", "/mounted", drvMounted, nil)
	if _, err := vfsInst.List(ctx, "/mounted/报告"); err != nil {
		t.Fatalf("warm mounted cache failed: %v", err)
	}

	// 2. 仅存 Store 账号+凭据、连 Mount 行和 VFS 挂载都没有（模拟刚添加或未点开）
	if err := st.SaveAccountWithCredential(ctx, store.Account{
		ID:     "acc-lazy-plain",
		Driver: "WebDAV",
		Label:  "未点开日常盘",
		Status: "ok",
	}, store.Credential{
		AccountID: "acc-lazy-plain",
		Cipher:    []byte("cipher"),
		Nonce:     []byte("0123456789ab"),
	}); err != nil {
		t.Fatalf("save acc-lazy-plain failed: %v", err)
	}
	drvLazyPlain := newS704MemDriver("acc-lazy-plain", "WebDAV")
	drvLazyPlain.files["/季度预算.xlsx"] = s704MemFile{content: []byte("budget"), modTime: time.Unix(1700000500, 0)}
	mgr.RegisterCustomDriver("acc-lazy-plain", drvLazyPlain)

	// 3. 存有 AutoMount=false 的 DB Mount 但从未挂载到内存 VFS、带原生 Searcher 的网盘
	if err := st.SaveAccountWithCredential(ctx, store.Account{
		ID:     "acc-lazy-native",
		Driver: "AliyunDrive",
		Label:  "未挂原生盘",
		Status: "ok",
	}, store.Credential{
		AccountID: "acc-lazy-native",
		Cipher:    []byte("cipher"),
		Nonce:     []byte("0123456789ab"),
	}); err != nil {
		t.Fatalf("save acc-lazy-native failed: %v", err)
	}
	if err := st.SaveMount(ctx, store.Mount{
		ID:        "mnt-lazy-native",
		AccountID: "acc-lazy-native",
		VFSPath:   "/lazy-native",
		Profile:   vfs.ProfileStream,
		AutoMount: false,
	}); err != nil {
		t.Fatalf("save lazy mount failed: %v", err)
	}
	drvLazyNativeBase := newS704MemDriver("acc-lazy-native", "AliyunDrive")
	drvLazyNativeBase.files["/项目"] = s704MemFile{isDir: true, modTime: time.Unix(1700000100, 0)}
	drvLazyNativeBase.files["/项目/季度规划.pdf"] = s704MemFile{content: []byte("roadmap"), modTime: time.Unix(1700000600, 0)}
	mgr.RegisterCustomDriver("acc-lazy-native", &s804SearchableMemDriver{s704MemDriver: drvLazyNativeBase})

	// 4. 状态为 need_relogin 的未挂载账号，应安全跳过并在 Sources 报告
	if err := st.SaveAccountWithCredential(ctx, store.Account{
		ID:     "acc-relogin",
		Driver: "BaiduNetdisk",
		Label:  "失效百度盘",
		Status: "need_relogin",
	}, store.Credential{
		AccountID: "acc-relogin",
		Cipher:    []byte("cipher"),
		Nonce:     []byte("0123456789ab"),
	}); err != nil {
		t.Fatalf("save acc-relogin failed: %v", err)
	}

	// 验证省略 scope 参数时默认走 scope=all 并自动纳管所有健康未激活网盘
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/search?q=季度", nil)
	srv.routeAPI(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/search default scope failed: status=%d body=%s", rec.Code, rec.Body.String())
	}
	var resp SearchResponseDTO
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal response failed: %v", err)
	}
	if resp.Scope != vfs.SearchScopeAll {
		t.Fatalf("expected default search scope=all, got %q", resp.Scope)
	}

	hitByDrive := make(map[string]SearchHitDTO, len(resp.Hits))
	for _, h := range resp.Hits {
		hitByDrive[h.DriveID] = h
	}
	if h, ok := hitByDrive["acc-mounted"]; !ok || h.Path != "/报告/季度总结.md" || h.Drive != "已挂夸克盘" {
		t.Fatalf("missing or invalid hit from acc-mounted: %+v (all=%+v)", h, resp.Hits)
	}
	if h, ok := hitByDrive["acc-lazy-plain"]; !ok || h.Path != "/季度预算.xlsx" || h.Drive != "未点开日常盘" {
		t.Fatalf("missing or invalid hit from acc-lazy-plain: %+v (all=%+v)", h, resp.Hits)
	}
	if h, ok := hitByDrive["acc-lazy-native"]; !ok || h.Path != "/项目/季度规划.pdf" || h.Drive != "未挂原生盘" {
		t.Fatalf("missing or invalid hit from acc-lazy-native: %+v (all=%+v)", h, resp.Hits)
	}

	var reloginSrc SearchSourceStatusDTO
	for _, sItem := range resp.Sources {
		if sItem.DriveID == "acc-relogin" {
			reloginSrc = sItem
		}
	}
	if !reloginSrc.Skipped || reloginSrc.Reason != "need_relogin" {
		t.Fatalf("expected acc-relogin skipped with need_relogin reason, got %+v (all=%+v)", reloginSrc, resp.Sources)
	}
	if len(vfsInst.ListMounts()) != 3 {
		t.Fatalf("expected 3 active VFS mounts after lazy activation, got %d", len(vfsInst.ListMounts()))
	}

	// 新开服务实例测试全盘 /api/search/reindex ({}) 自动激活未挂载账号并建立 FTS 索引
	srv2, st2, mgr2, vfs2 := setupS804SearchTestServer(t)
	if err := st2.SaveAccountWithCredential(ctx, store.Account{
		ID:     "acc-reindex-lazy",
		Driver: "WebDAV",
		Label:  "待索引未挂盘",
		Status: "ok",
	}, store.Credential{
		AccountID: "acc-reindex-lazy",
		Cipher:    []byte("cipher"),
		Nonce:     []byte("0123456789ab"),
	}); err != nil {
		t.Fatal(err)
	}
	drvReindex := newS704MemDriver("acc-reindex-lazy", "WebDAV")
	drvReindex.files["/研发文档"] = s704MemFile{isDir: true, modTime: time.Unix(1700000100, 0)}
	drvReindex.files["/研发文档/全盘索引验证.txt"] = s704MemFile{content: []byte("indexed"), modTime: time.Unix(1700000700, 0)}
	mgr2.RegisterCustomDriver("acc-reindex-lazy", drvReindex)

	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/search/reindex", bytes.NewBufferString(`{}`))
	srv2.routeAPI(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("global reindex failed: %d %s", rec.Code, rec.Body.String())
	}
	if len(vfs2.ListMounts()) != 1 {
		t.Fatalf("expected acc-reindex-lazy mounted during global reindex, got %d mounts", len(vfs2.ListMounts()))
	}
	ftsRows, err := st2.SearchFileIndex(ctx, store.FileIndexQuery{Keyword: "全盘索引验证", AccountID: "acc-reindex-lazy"})
	if err != nil || len(ftsRows) != 1 {
		t.Fatalf("expected lazy drive indexed in FTS5 after global reindex, got %+v err=%v", ftsRows, err)
	}
}

func TestSearchFacetFiltersAndIdleIncrementalIndexer(t *testing.T) {
	srv, st, mgr, _ := setupS804SearchTestServer(t)
	ctx := context.Background()

	// 1. 添加一个普通明文盘 + 一个整盘私密保险箱盘
	drvPlain := newS704MemDriver("acc-idx-plain", "OneDrive")
	drvPlain.files["/影片"] = s704MemFile{isDir: true, modTime: time.Unix(1700000100, 0)}
	drvPlain.files["/影片/demo_4k.mp4"] = s704MemFile{
		content: bytes.Repeat([]byte("a"), 2048),
		modTime: time.Unix(1700008000, 0),
	}
	drvPlain.files["/notes.md"] = s704MemFile{
		content: []byte("# hello"),
		modTime: time.Unix(1700001000, 0),
	}
	if err := st.SaveAccountWithCredential(ctx, store.Account{
		ID: "acc-idx-plain", Driver: "Onedrive", Label: "自动索引盘", Status: "ok",
	}, store.Credential{AccountID: "acc-idx-plain", Cipher: []byte("cipher"), Nonce: []byte("0123456789ab")}); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveMount(ctx, store.Mount{
		ID: "mnt-idx-plain", AccountID: "acc-idx-plain", VFSPath: "/idx-plain", Profile: vfs.ProfileStream,
	}); err != nil {
		t.Fatal(err)
	}
	mgr.RegisterCustomDriver("acc-idx-plain", drvPlain)

	// 整盘 Crypt 盘应被空闲索引完全跳过
	drvVault := newS704MemDriver("acc-idx-vault", "WebDAV")
	drvVault.files["/vault_movie.mp4"] = s704MemFile{content: []byte("vault"), modTime: time.Unix(1700009000, 0)}
	if err := st.SaveAccountWithCredential(ctx, store.Account{
		ID: "acc-idx-vault", Driver: "WebDAV", Label: "私密全盘", Status: "ok",
	}, store.Credential{AccountID: "acc-idx-vault", Cipher: []byte("cipher"), Nonce: []byte("0123456789ab")}); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveMount(ctx, store.Mount{
		ID: "mnt-idx-vault", AccountID: "acc-idx-vault", VFSPath: "/idx-vault", Profile: vfs.ProfileDocs,
	}); err != nil {
		t.Fatal(err)
	}
	mgr.RegisterCustomDriver("acc-idx-vault", drvVault)
	if err := st.SetPref(ctx, prefCryptMountPrefix+"mnt-idx-vault", `{"enabled":true,"scope_prefix":""}`); err != nil {
		t.Fatal(err)
	}

	// 2. 手动触发单轮后台空闲增量索引
	indexedCnt, err := srv.RunIdleIndexPass(ctx)
	if err != nil {
		t.Fatalf("RunIdleIndexPass failed: %v", err)
	}
	if indexedCnt < 2 {
		t.Fatalf("expected >= 2 items indexed on plain drive, got %d", indexedCnt)
	}
	vaultCnt, _ := st.CountFileIndexByAccount(ctx, "acc-idx-vault")
	if vaultCnt != 0 {
		t.Fatalf("whole-encrypted vault must have 0 rows in index after idle pass, got %d", vaultCnt)
	}

	// 3. 验证 /api/search 多维筛选 + 纯筛选（无关键词）+ 非法参数拒绝
	badRec := httptest.NewRecorder()
	srv.routeAPI(badRec, httptest.NewRequest(http.MethodGet, "/api/search?category=bad_type", nil))
	if badRec.Code != http.StatusBadRequest {
		t.Fatalf("invalid category expected 400, got %d", badRec.Code)
	}

	fltRec := httptest.NewRecorder()
	srv.routeAPI(fltRec, httptest.NewRequest(http.MethodGet, "/api/search?category=video&min_size=1024&sort_by=size", nil))
	if fltRec.Code != http.StatusOK {
		t.Fatalf("filter-only /api/search failed: %d %s", fltRec.Code, fltRec.Body.String())
	}
	var fltResp SearchResponseDTO
	if err := json.Unmarshal(fltRec.Body.Bytes(), &fltResp); err != nil {
		t.Fatal(err)
	}
	if len(fltResp.Hits) != 1 || fltResp.Hits[0].Name != "demo_4k.mp4" {
		t.Fatalf("expected only demo_4k.mp4 from filter search, got %+v", fltResp.Hits)
	}

	// 4. 验证 /api/search/index-status 与 /api/search/index-config
	stRec := httptest.NewRecorder()
	srv.routeAPI(stRec, httptest.NewRequest(http.MethodGet, "/api/search/index-status", nil))
	if stRec.Code != http.StatusOK {
		t.Fatalf("GET /api/search/index-status failed: %d %s", stRec.Code, stRec.Body.String())
	}
	var idxStatus SearchIndexStatusDTO
	if err := json.Unmarshal(stRec.Body.Bytes(), &idxStatus); err != nil {
		t.Fatal(err)
	}
	if !idxStatus.Config.Enabled || idxStatus.TotalIndexed < 2 {
		t.Fatalf("unexpected search index status: %+v", idxStatus)
	}

	cfgRec := httptest.NewRecorder()
	srv.routeAPI(cfgRec, httptest.NewRequest(http.MethodPost, "/api/search/index-config", bytes.NewBufferString(`{"enabled":false,"interval_minutes":60}`)))
	if cfgRec.Code != http.StatusOK {
		t.Fatalf("POST /api/search/index-config failed: %d %s", cfgRec.Code, cfgRec.Body.String())
	}
	var nextCfg SearchIndexStatusDTO
	_ = json.Unmarshal(cfgRec.Body.Bytes(), &nextCfg)
	if nextCfg.Config.Enabled || nextCfg.Config.IntervalMinutes != 60 {
		t.Fatalf("index config not updated cleanly: %+v", nextCfg.Config)
	}
	if skippedCnt, _ := srv.RunIdleIndexPass(ctx); skippedCnt != 0 {
		t.Fatalf("disabled idle indexer should index 0 entries, got %d", skippedCnt)
	}
}
