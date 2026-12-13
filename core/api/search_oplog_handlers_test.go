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
