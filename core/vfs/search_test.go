package vfs

import (
	"context"
	"errors"
	"io"
	"net/http"
	stdpath "path"
	"strings"
	"testing"
	"time"

	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/store"
)

type mockSearchBaseDriver struct {
	accountID string
	name      string
	dirs      map[string][]driver.Entry
	searchFn  func(ctx context.Context, dirPath, keyword string, limit int) ([]driver.Entry, error)
}

func (m *mockSearchBaseDriver) AccountID() string  { return m.accountID }
func (m *mockSearchBaseDriver) DriverName() string { return m.name }
func (m *mockSearchBaseDriver) List(_ context.Context, dirPath string) ([]driver.Entry, error) {
	clean := cleanVFSPath(dirPath)
	items, ok := m.dirs[clean]
	if !ok {
		return nil, nil
	}
	cp := make([]driver.Entry, len(items))
	copy(cp, items)
	return cp, nil
}
func (m *mockSearchBaseDriver) Stat(_ context.Context, targetPath string) (driver.Entry, error) {
	clean := cleanVFSPath(targetPath)
	parent := stdpath.Dir(clean)
	base := stdpath.Base(clean)
	for _, it := range m.dirs[parent] {
		if it.Name == base {
			return it, nil
		}
	}
	return driver.Entry{}, errs.ErrNotFound
}
func (m *mockSearchBaseDriver) ResolveLink(_ context.Context, _ string, _ http.Header) (*driver.ResolvedLink, error) {
	return nil, errs.ErrNotSupported
}
func (m *mockSearchBaseDriver) MakeDir(_ context.Context, _, _ string) error { return errs.ErrNotSupported }
func (m *mockSearchBaseDriver) Rename(_ context.Context, _, _ string) error  { return errs.ErrNotSupported }
func (m *mockSearchBaseDriver) Move(_ context.Context, _, _ string) error    { return errs.ErrNotSupported }
func (m *mockSearchBaseDriver) Remove(_ context.Context, _ string) error     { return errs.ErrNotSupported }
func (m *mockSearchBaseDriver) Put(_ context.Context, _, _ string, _ io.Reader, _ int64, _ time.Time) error {
	return errs.ErrNotSupported
}
func (m *mockSearchBaseDriver) Quota(_ context.Context) (driver.QuotaInfo, error) {
	return driver.QuotaInfo{}, nil
}
func (m *mockSearchBaseDriver) Close(_ context.Context) error { return nil }

type mockNativeSearcherDriver struct {
	*mockSearchBaseDriver
}

func (m *mockNativeSearcherDriver) Search(ctx context.Context, dirPath, keyword string, limit int) ([]driver.Entry, error) {
	if m.searchFn != nil {
		return m.searchFn(ctx, dirPath, keyword, limit)
	}
	return nil, errs.ErrNotSupported
}

func openTestVFSStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(context.Background(), ":memory:")
	if err != nil {
		t.Fatalf("store.Open failed: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func TestSearchAndReindexHardIsolatePrivateVault(t *testing.T) {
	ctx := context.Background()
	st := openTestVFSStore(t)
	v := New(Config{StagingDir: t.TempDir()})

	// 1. 盘 A：局部作用域密库（/私密保险箱），其余目录明文
	baseA := &mockNativeSearcherDriver{
		mockSearchBaseDriver: &mockSearchBaseDriver{
			accountID: "acc-baidu",
			name:      "BaiduNetdisk",
			dirs: map[string][]driver.Entry{
				"/": {
					{Name: "工作文档", Path: "/工作文档", IsDir: true},
					{Name: "私密保险箱", Path: "/私密保险箱", IsDir: true},
					{Name: "项目预算表.xlsx", Path: "/项目预算表.xlsx", Size: 1024, ModTime: time.Unix(1700000100, 0)},
				},
				"/工作文档": {
					{Name: "2026年度工作总结.docx", Path: "/工作文档/2026年度工作总结.docx", Size: 2048, ModTime: time.Unix(1700000200, 0)},
				},
				"/私密保险箱": {
					{Name: "rp1_FAKE_CIPHER", Path: "/私密保险箱/rp1_FAKE_CIPHER", Size: 999},
				},
			},
		},
	}
	// 故意让原生搜索尝试越权返回密文/密区路径，验证 VFS 硬过滤拦截
	baseA.searchFn = func(_ context.Context, _, keyword string, _ int) ([]driver.Entry, error) {
		if strings.Contains(keyword, "总结") || strings.Contains(keyword, "绝密") {
			return []driver.Entry{
				{Name: "2026年度工作总结.docx", Path: "/工作文档/2026年度工作总结.docx", Size: 2048, ModTime: time.Unix(1700000200, 0)},
				{Name: "绝密口令.txt", Path: "/私密保险箱/绝密口令.txt", Size: 64, ModTime: time.Unix(1700000300, 0)},
				{Name: "secret.rpcrypt", Path: "/secret.rpcrypt", Size: 128, ModTime: time.Unix(1700000400, 0)},
			}, nil
		}
		return nil, nil
	}

	saltA, _ := GenerateCryptSalt()
	cryptA, err := NewCryptDriver(baseA, CryptOptions{
		Passphrase:   "vault-secret-123",
		Salt:         saltA,
		EncryptNames: true,
		ScopePrefix:  "/私密保险箱",
	})
	if err != nil {
		t.Fatalf("NewCryptDriver(scoped) failed: %v", err)
	}
	if err := v.Mount(store.Mount{ID: "m-baidu", AccountID: "acc-baidu", VFSPath: "/baidu", Profile: ProfileDocs}, cryptA); err != nil {
		t.Fatalf("Mount(/baidu) failed: %v", err)
	}

	// 2. 盘 B：整盘加密保险箱
	baseB := &mockSearchBaseDriver{
		accountID: "acc-vault",
		name:      "AliyunDrive",
		dirs: map[string][]driver.Entry{
			"/": {
				{Name: "绝密资产清单.pdf", Path: "/绝密资产清单.pdf", Size: 4096},
			},
		},
	}
	saltB, _ := GenerateCryptSalt()
	cryptB, err := NewCryptDriver(baseB, CryptOptions{
		Passphrase:   "whole-vault-456",
		Salt:         saltB,
		EncryptNames: false,
		ScopePrefix:  "",
	})
	if err != nil {
		t.Fatalf("NewCryptDriver(whole) failed: %v", err)
	}
	if err := v.Mount(store.Mount{ID: "m-vault", AccountID: "acc-vault", VFSPath: "/vault", Profile: ProfileDocs}, cryptB); err != nil {
		t.Fatalf("Mount(/vault) failed: %v", err)
	}

	// 预先人为注入历史脏索引（模拟从普通盘升级为加密保险箱前的历史明文索引）
	if err := st.UpsertFileIndexEntries(ctx, []store.FileIndexEntry{
		{AccountID: "acc-vault", VFSPath: "/vault/旧时代明文密件.pdf", Name: "旧时代明文密件.pdf", Size: 100, MTime: 1700000001},
		{AccountID: "acc-baidu", VFSPath: "/baidu/私密保险箱/升级前残留密件.txt", Name: "升级前残留密件.txt", Size: 50, MTime: 1700000002},
	}); err != nil {
		t.Fatalf("seed dirty index failed: %v", err)
	}

	// 直接请求对密区建索引必须报错拒绝，并顺带清理残留
	_, reindexVaultErr := v.Reindex(ctx, st, "/baidu/私密保险箱", 4)
	if !errors.Is(reindexVaultErr, errs.ErrPermission) {
		t.Fatalf("expected ErrPermission reindexing encrypted vault path, got: %v", reindexVaultErr)
	}

	// 全盘重建索引：非密区正常落库，整盘与局部密区 0 条写入且历史脏索引全部清除
	res, err := v.Reindex(ctx, st, "/", 4)
	if err != nil {
		t.Fatalf("Reindex(/) failed: %v", err)
	}
	if res.IndexedCount == 0 || res.SkippedVaults == 0 {
		t.Fatalf("expected non-zero indexed count and skipped vaults, got %+v", res)
	}

	vaultCnt, err := st.CountFileIndexByAccount(ctx, "acc-vault")
	if err != nil || vaultCnt != 0 {
		t.Fatalf("whole-mount vault must have 0 rows in file_index_fts, got cnt=%d err=%v", vaultCnt, err)
	}
	baiduLeak, err := st.SearchFileIndex(ctx, store.FileIndexQuery{Keyword: "残留"})
	if err != nil || len(baiduLeak) != 0 {
		t.Fatalf("scoped vault historical residue must be wiped, got hits=%+v err=%v", baiduLeak, err)
	}
	baiduWork, err := st.SearchFileIndex(ctx, store.FileIndexQuery{Keyword: "工作总结"})
	if err != nil || len(baiduWork) != 1 || baiduWork[0].VFSPath != "/baidu/工作文档/2026年度工作总结.docx" {
		t.Fatalf("expected plaintext doc indexed, got hits=%+v err=%v", baiduWork, err)
	}

	// 全局搜索 "总结"：仅命中明文工作总结，密区 path/绝密/rpcrypt 均被彻底过滤；/vault 标记 Skipped=true
	searchResp, err := v.Search(ctx, st, SearchRequest{
		Query: "总结",
		Scope: SearchScopeAll,
	})
	if err != nil {
		t.Fatalf("Search(all) failed: %v", err)
	}
	if len(searchResp.Hits) != 1 || searchResp.Hits[0].VFSPath != "/baidu/工作文档/2026年度工作总结.docx" || searchResp.Hits[0].Source != SearchSourceNative {
		t.Fatalf("unexpected search hits (vault leaked?): %+v", searchResp.Hits)
	}
	var vaultSkipped bool
	for _, src := range searchResp.Sources {
		if src.MountPath == "/vault" && src.Skipped && src.Reason == "encrypted_vault" {
			vaultSkipped = true
		}
	}
	if !vaultSkipped {
		t.Fatalf("expected /vault source marked Skipped=true, got %+v", searchResp.Sources)
	}
}

func TestCrossDriveSearchTimeoutDegradesGracefully(t *testing.T) {
	ctx := context.Background()
	st := openTestVFSStore(t)
	v := New(Config{StagingDir: t.TempDir()})

	// 盘 1：原生搜索极快返回
	fastDrv := &mockNativeSearcherDriver{
		mockSearchBaseDriver: &mockSearchBaseDriver{
			accountID: "acc-fast",
			name:      "139Yun",
			dirs:      map[string][]driver.Entry{"/": {}},
		},
	}
	fastDrv.searchFn = func(_ context.Context, _, keyword string, _ int) ([]driver.Entry, error) {
		return []driver.Entry{
			{Name: "快盘合同.pdf", Path: "/法务/快盘合同.pdf", Size: 1024, ModTime: time.Unix(1700000500, 0)},
		}, nil
	}

	// 盘 2：原生搜索阻塞超时，但本地 file_index_fts 有降级索引
	slowDrv := &mockNativeSearcherDriver{
		mockSearchBaseDriver: &mockSearchBaseDriver{
			accountID: "acc-slow",
			name:      "OneDrive",
			dirs:      map[string][]driver.Entry{"/": {}},
		},
	}
	slowDrv.searchFn = func(sCtx context.Context, _, _ string, _ int) ([]driver.Entry, error) {
		<-sCtx.Done()
		return nil, sCtx.Err()
	}

	// 盘 3：未实现 driver.Searcher，依靠 v.List 缓存实现降级检索
	cacheDrv := &mockSearchBaseDriver{
		accountID: "acc-webdav",
		name:      "WebDAV",
		dirs: map[string][]driver.Entry{
			"/": {{Name: "备份合同.docx", Path: "/备份合同.docx", Size: 2048, ModTime: time.Unix(1700000100, 0)}},
		},
	}

	if err := v.Mount(store.Mount{ID: "m1", AccountID: "acc-fast", VFSPath: "/fast", Profile: ProfileDocs}, fastDrv); err != nil {
		t.Fatal(err)
	}
	if err := v.Mount(store.Mount{ID: "m2", AccountID: "acc-slow", VFSPath: "/slow", Profile: ProfileDocs}, slowDrv); err != nil {
		t.Fatal(err)
	}
	if err := v.Mount(store.Mount{ID: "m3", AccountID: "acc-webdav", VFSPath: "/dav", Profile: ProfileDocs}, cacheDrv); err != nil {
		t.Fatal(err)
	}

	// 为慢盘写入 FTS5 本地索引，并预热 webdav 缓存
	if err := st.UpsertFileIndexEntries(ctx, []store.FileIndexEntry{
		{AccountID: "acc-slow", VFSPath: "/slow/归档/慢盘合同.pdf", Name: "慢盘合同.pdf", Size: 512, MTime: 1700000300},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := v.List(ctx, "/dav"); err != nil {
		t.Fatal(err)
	}

	resp, err := v.Search(ctx, st, SearchRequest{
		Query:         "合同",
		Scope:         SearchScopeAll,
		PerMountDelay: 60 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("Search(all) should not fail on partial drive timeout: %v", err)
	}
	if len(resp.Hits) != 3 {
		t.Fatalf("expected 3 hits (fast native + slow index + dav cache), got %d: %+v", len(resp.Hits), resp.Hits)
	}

	sourcesByMount := map[string]SearchSourceStatus{}
	for _, src := range resp.Sources {
		sourcesByMount[src.MountPath] = src
	}
	if sourcesByMount["/fast"].Source != SearchSourceNative || sourcesByMount["/fast"].Degraded {
		t.Fatalf("expected /fast healthy native, got %+v", sourcesByMount["/fast"])
	}
	if sourcesByMount["/slow"].Source != SearchSourceIndex || !sourcesByMount["/slow"].Degraded {
		t.Fatalf("expected /slow degraded to index, got %+v", sourcesByMount["/slow"])
	}
	if sourcesByMount["/dav"].Source != SearchSourceCache {
		t.Fatalf("expected /dav cache fallback, got %+v", sourcesByMount["/dav"])
	}
}

func TestSearchFacetFiltersAndIncrementalDirUpsert(t *testing.T) {
	ctx := context.Background()
	st := openTestVFSStore(t)
	v := New(Config{StagingDir: t.TempDir()})

	inner := &mockSearchBaseDriver{
		accountID: "acc-media",
		name:      "OneDrive",
		dirs: map[string][]driver.Entry{
			"/": {
				{Name: "movie_hd.mp4", Path: "/movie_hd.mp4", Size: 200 * 1024 * 1024, ModTime: time.Unix(1700002000, 0)},
				{Name: "notes.md", Path: "/notes.md", Size: 1024, ModTime: time.Unix(1700003000, 0)},
				{Name: "私密保险箱", Path: "/私密保险箱", IsDir: true, ModTime: time.Unix(1700001000, 0)},
			},
			"/私密保险箱": {
				{Name: "secret.mp4", Path: "/私密保险箱/secret.mp4", Size: 300 * 1024 * 1024, ModTime: time.Unix(1700004000, 0)},
			},
		},
	}
	scopedCrypt, err := NewCryptDriver(inner, CryptOptions{
		Passphrase:  "vault_test_key_123",
		Salt:        []byte("0123456789abcdef"),
		ScopePrefix: "/私密保险箱",
		KDF:         CryptKDFParams{Time: 1, MemoryKiB: 8 * 1024, Threads: 1},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := v.Mount(store.Mount{ID: "m-med", AccountID: "acc-media", VFSPath: "/od", Profile: ProfileStream}, scopedCrypt); err != nil {
		t.Fatal(err)
	}

	// 预先存在更深层子目录索引，验证 UpsertDirIndexIncremental 不会清除子目录索引且绝不写入密区。
	if err := st.UpsertFileIndexEntries(ctx, []store.FileIndexEntry{
		{AccountID: "acc-media", VFSPath: "/od/归档/deep_clip.mkv", Name: "deep_clip.mkv", Size: 600 * 1024 * 1024, MTime: 1700005000},
	}); err != nil {
		t.Fatal(err)
	}
	rootEntries, err := v.List(ctx, "/od")
	if err != nil {
		t.Fatal(err)
	}
	if err := v.UpsertDirIndexIncremental(ctx, st, "/od", rootEntries); err != nil {
		t.Fatalf("UpsertDirIndexIncremental(/od) failed: %v", err)
	}
	// 尝试增量写入密区必须直接忽略（0 密文写入）
	_ = v.UpsertDirIndexIncremental(ctx, st, "/od/私密保险箱", []driver.Entry{
		{Name: "leaked_movie.mp4", Path: "/od/私密保险箱/leaked_movie.mp4", Size: 500 * 1024 * 1024, ModTime: time.Unix(1700009000, 0)},
	})

	// 1. 纯筛选（空关键词）按 video + MinSize >= 100MiB + SortBy=size
	resp, err := v.Search(ctx, st, SearchRequest{
		Scope:    SearchScopeAll,
		Category: "video",
		MinSize:  100 * 1024 * 1024,
		SortBy:   "size",
	})
	if err != nil {
		t.Fatalf("Search(filter-only) failed: %v", err)
	}
	if len(resp.Hits) != 2 || resp.Hits[0].Name != "deep_clip.mkv" || resp.Hits[1].Name != "movie_hd.mp4" {
		t.Fatalf("unexpected filter-only hits (must include deep_clip & movie_hd, exclude vault): %+v", resp.Hits)
	}

	// 2. ModifiedAfter + doc 过滤
	docResp, err := v.Search(ctx, st, SearchRequest{
		Scope:         SearchScopeAll,
		Category:      "doc",
		ModifiedAfter: 1700002500,
	})
	if err != nil || len(docResp.Hits) != 1 || docResp.Hits[0].Name != "notes.md" {
		t.Fatalf("unexpected doc+time hits: %+v err=%v", docResp.Hits, err)
	}

	// 3. ReindexWithOptions 受条目上限与每目录节流约束正常运行，并跳过密区目录
	rx, err := v.ReindexWithOptions(ctx, st, "/od", ReindexOptions{MaxDepth: 2, MaxEntries: 10, PerDirDelay: time.Millisecond})
	if err != nil || rx.IndexedCount != 2 || rx.SkippedVaults == 0 {
		t.Fatalf("ReindexWithOptions(skip vault) 异常: %+v err=%v", rx, err)
	}
	rxCap, err := v.ReindexWithOptions(ctx, st, "/od", ReindexOptions{MaxDepth: 2, MaxEntries: 1, PerDirDelay: time.Millisecond})
	if err != nil || rxCap.IndexedCount != 1 {
		t.Fatalf("ReindexWithOptions(MaxEntries=1) 异常: %+v err=%v", rxCap, err)
	}
}
