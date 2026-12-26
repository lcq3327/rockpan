package vfs

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/driver/fakedriver"
	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/store"
)

func TestWindowsIllegalNameRoundTrip(t *testing.T) {
	samples := []string{
		`2026:05*报告?"草稿"<v1>|final.docx`,
		`普通中文全角：冒号与？问号.md`,
		`trailing-space `,
		`trailing-dot.`,
		`normal_file-123.mp4`,
	}
	for _, orig := range samples {
		win := ToWindowsName(orig)
		for _, bad := range []rune{':', '*', '?', '"', '<', '>', '|'} {
			if bytes.ContainsRune([]byte(win), bad) {
				t.Fatalf("ToWindowsName(%q) 仍残留非法字符 %q: %q", orig, bad, win)
			}
		}
		if win[len(win)-1] == ' ' || win[len(win)-1] == '.' {
			t.Fatalf("ToWindowsName(%q) 仍以空格或句点结尾: %q", orig, win)
		}
		back := FromWindowsName(win)
		if back != orig {
			t.Fatalf("双向映射不无损: orig=%q -> win=%q -> back=%q", orig, win, back)
		}
	}
}

func TestVFSCacheInvalidationAndZeroByteStagingFallback(t *testing.T) {
	ctx := context.Background()
	now := time.Now()
	v := New(Config{
		StagingDir: t.TempDir(),
		Now:        func() time.Time { return now },
	})

	var listCalls atomic.Int32
	fake := fakedriver.New("acc-1", "BaiduNetdisk", nil)
	_ = fake.Put(ctx, "/", "a:b?.txt", bytes.NewReader([]byte("hello")), 5, now)

	fake.SetFaultHook(func(op, _ string) error {
		if op == "list" {
			listCalls.Add(1)
		}
		return nil
	})

	if err := v.Mount(store.Mount{
		ID:        "m1",
		AccountID: "acc-1",
		VFSPath:   "/baidu",
		Profile:   "docs",
	}, fake); err != nil {
		t.Fatal(err)
	}

	// 1. 根路径列出挂载点。
	roots, err := v.List(ctx, "/")
	if err != nil || len(roots) != 1 || roots[0].Name != "baidu" {
		t.Fatalf("根虚拟目录结果异常: %v err=%v", roots, err)
	}

	// 2. 连续两次 List 命中 10min TTL 缓存，且 Stat 直接命中父目录缓存（零额外 List 请求）。
	items1, err := v.List(ctx, "/baidu")
	if err != nil || len(items1) != 1 {
		t.Fatalf("首次 List 失败: %v err=%v", items1, err)
	}
	_, _ = v.List(ctx, "/baidu")
	if listCalls.Load() != 1 {
		t.Fatalf("期望缓存生效仅触发 1 次底层 List，实际=%d", listCalls.Load())
	}
	stEnt, err := v.Stat(ctx, "/baidu/"+items1[0].Name)
	if err != nil || stEnt.Size != 5 {
		t.Fatalf("转义文件名 Stat 失败: %+v err=%v", stEnt, err)
	}

	// 3. 模拟百度禁止 0 字节上传 -> OpenWrite 0B 落入本地虚拟占位 -> 随后写入正式内容上传成功并失效缓存。
	fake.SetFaultHook(func(op, _ string) error {
		if op == "list" {
			listCalls.Add(1)
		}
		if op == "put" {
			// 先测试 0B 拦截钩子。
			return errs.Wrap(errs.ErrNotSupported, "BaiduNetdisk", "put", nil)
		}
		return nil
	})
	wh0, err := v.OpenWrite(ctx, "/baidu/office.docx")
	if err != nil {
		t.Fatal(err)
	}
	if err := wh0.Close(); err != nil {
		t.Fatalf("0B 暂存占位应成功兼容，实际报错: %v", err)
	}
	phStat, err := v.Stat(ctx, "/baidu/office.docx")
	if err != nil || phStat.Size != 0 {
		t.Fatalf("0B 占位 Stat 失败: %+v err=%v", phStat, err)
	}

	// 放行非空写入，验证写后读缓存立即失效。
	fake.SetFaultHook(func(op, _ string) error {
		if op == "list" {
			listCalls.Add(1)
		}
		return nil
	})
	wh1, err := v.OpenWrite(ctx, "/baidu/office.docx")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = wh1.Write([]byte("final-doc-bytes"))
	if err := wh1.Close(); err != nil {
		t.Fatalf("正式写入提交失败: %v", err)
	}

	itemsAfter, err := v.List(ctx, "/baidu")
	if err != nil || len(itemsAfter) != 2 {
		t.Fatalf("写后读应立即看见新文件，实际=%v err=%v", itemsAfter, err)
	}
	if listCalls.Load() != 2 {
		t.Fatalf("写入后应失效缓存并重新拉取 1 次 List（累计 2 次），实际=%d", listCalls.Load())
	}
}

func TestFiveScenarioProfilesAndHotSwitchWithoutRemount(t *testing.T) {
	// 1. 精确对齐设计方案 §23.2 五档 TTL、连接数、分片与直链策略。
	cases := []struct {
		profile   string
		wantTTL   time.Duration
		wantConn  int
		wantChunk int64
		wantMode  string
	}{
		{ProfileStream, 60 * time.Second, 16, 4 * 1024 * 1024, "redirect"},
		{ProfileBackup, 5 * time.Minute, 8, 1 * 1024 * 1024, "auto"},
		{ProfileTransfer, 0, 32, 16 * 1024 * 1024, "redirect"},
		{ProfileDocs, 10 * time.Minute, 4, 64 * 1024, "redirect"},
		{ProfileObsidian, 15 * time.Second, 4, 64 * 1024, "proxy"},
	}
	for _, tc := range cases {
		if got := ProfileTTL(tc.profile); got != tc.wantTTL {
			t.Fatalf("ProfileTTL(%q) = %v, want %v", tc.profile, got, tc.wantTTL)
		}
		spec := LookupProfile(tc.profile)
		if spec.MaxConnections != tc.wantConn || spec.ChunkBytes != tc.wantChunk {
			t.Fatalf("LookupProfile(%q) 预算不符: got conn=%d chunk=%d", tc.profile, spec.MaxConnections, spec.ChunkBytes)
		}
		if eff := EffectiveLinkMode(tc.profile, "auto"); eff != tc.wantMode {
			t.Fatalf("EffectiveLinkMode(%q, auto) = %q, want %q", tc.profile, eff, tc.wantMode)
		}
	}
	// obsidian 即使配置了 redirect 也必须强制走 proxy 保 ETag。
	if eff := EffectiveLinkMode(ProfileObsidian, "redirect"); eff != "proxy" {
		t.Fatalf("obsidian 必须强制 proxy，实际=%q", eff)
	}

	// 2. 验证运行期免重挂热切换：docs(10m 缓存) -> transfer(0 缓存) -> obsidian(强制 proxy + 15s 缓存)。
	ctx := context.Background()
	now := time.Now()
	v := New(Config{
		StagingDir: t.TempDir(),
		Now:        func() time.Time { return now },
	})
	var listCalls atomic.Int32
	fake := fakedriver.New("acc-hot", "139Yun", nil)
	_ = fake.Put(ctx, "/", "readme.md", bytes.NewReader([]byte("# RockPan")), 9, now)
	fake.SetFaultHook(func(op, _ string) error {
		if op == "list" {
			listCalls.Add(1)
		}
		return nil
	})

	if err := v.Mount(store.Mount{
		ID:        "m-hot",
		AccountID: "acc-hot",
		VFSPath:   "/notes",
		Profile:   ProfileDocs,
	}, fake); err != nil {
		t.Fatal(err)
	}

	_, _ = v.List(ctx, "/notes")
	_, _ = v.List(ctx, "/notes")
	if listCalls.Load() != 1 {
		t.Fatalf("docs 档期望命中缓存仅触发 1 次 List，实际=%d", listCalls.Load())
	}

	// 热切换为 transfer（0 缓存）：旧缓存立即失效，连续两次 List 均穿透到底层驱动。
	updTransfer, err := v.UpdateMountProfile("/notes", ProfileTransfer, "")
	if err != nil {
		t.Fatalf("热切换至 transfer 失败: %v", err)
	}
	if updTransfer.Profile != ProfileTransfer || updTransfer.LinkMode != "auto" {
		t.Fatalf("transfer 挂载状态异常: %+v", updTransfer)
	}
	_, _ = v.List(ctx, "/notes")
	_, _ = v.List(ctx, "/notes")
	if listCalls.Load() != 3 {
		t.Fatalf("transfer 档不缓存，连续两次 List 应各触发 1 次底层请求（累计 3 次），实际=%d", listCalls.Load())
	}

	// 热切换为 obsidian：自动锁定 LinkMode=proxy，15s 短缓存重新生效。
	updObs, err := v.UpdateMountProfile("/notes", ProfileObsidian, "redirect")
	if err != nil {
		t.Fatalf("热切换至 obsidian 失败: %v", err)
	}
	if updObs.Profile != ProfileObsidian || updObs.LinkMode != "proxy" {
		t.Fatalf("obsidian 应强制锁定 LinkMode=proxy，实际=%+v", updObs)
	}
	_, _ = v.List(ctx, "/notes")
	_, _ = v.List(ctx, "/notes")
	if listCalls.Load() != 4 {
		t.Fatalf("obsidian 档 15s 缓存生效后应仅新增 1 次 List（累计 4 次），实际=%d", listCalls.Load())
	}
	now = now.Add(16 * time.Second)
	_, _ = v.List(ctx, "/notes")
	if listCalls.Load() != 5 {
		t.Fatalf("超过 obsidian 15s TTL 后应重新拉取（累计 5 次），实际=%d", listCalls.Load())
	}

	// 非法档位必须被拒绝且不破坏原挂载绑定。
	if _, badErr := v.UpdateMountProfile("/notes", "unknown-mode", ""); badErr == nil {
		t.Fatalf("非法 profile 期望返回错误")
	}
}

func TestDirCacheLookupChildO1AndExpiry(t *testing.T) {
	now := time.Unix(1700000000, 0)
	c := newDirCache(func() time.Time { return now })

	c.set("/vault", "/", []driver.Entry{
		{ID: "first-dup", Name: "dup.md", Size: 11},
		{ID: "second-dup", Name: "dup.md", Size: 22},
		{ID: "b", Name: "note.md", Size: 99},
	}, 15*time.Second)

	dup, ok := c.lookupChild("/vault", "/", "dup.md")
	if !ok || dup.ID != "first-dup" || dup.Size != 11 {
		t.Fatalf("同名条目应保留首项语义，实际: %+v ok=%v", dup, ok)
	}
	hit, ok := c.lookupChild("/vault", "/", "note.md")
	if !ok || hit.ID != "b" || hit.Size != 99 {
		t.Fatalf("期望 O(1) 命中 note.md，实际: %+v ok=%v", hit, ok)
	}
	if _, ok := c.lookupChild("/vault", "/", "missing.md"); ok {
		t.Fatalf("不存在条目不应命中")
	}

	now = now.Add(15 * time.Second)
	if _, ok := c.lookupChild("/vault", "/", "note.md"); ok {
		t.Fatalf("到达 TTL 边界后应过期失效并返回 false")
	}
	if _, ok := c.get("/vault", "/"); ok {
		t.Fatalf("过期驱逐后 dirCache.get 也应返回 false")
	}
}

func TestDirCacheBoundedLRUEviction(t *testing.T) {
	now := time.Unix(1700000000, 0)
	c := newDirCacheWithLimits(func() time.Time { return now }, 2, 5)

	c.set("/m", "/d1", []driver.Entry{{Name: "a"}, {Name: "b"}}, time.Minute)
	c.set("/m", "/d2", []driver.Entry{{Name: "c"}, {Name: "d"}}, time.Minute)
	// 访问 /d1 刷新其 LRU 热度，后续插入 /d3 应优先淘汰最久未用的 /d2。
	if _, ok := c.lookupChild("/m", "/d1", "a"); !ok {
		t.Fatal("expected /d1/a hit")
	}
	c.set("/m", "/d3", []driver.Entry{{Name: "e"}}, time.Minute)
	if _, ok := c.get("/m", "/d2"); ok {
		t.Fatal("expected LRU entry /d2 to be evicted when maxDirs=2 exceeded")
	}
	if _, ok := c.get("/m", "/d1"); !ok {
		t.Fatal("expected recently accessed /d1 to stay cached")
	}

	// 验证 maxEntries=5 上限触发淘汰（先插入 4 项，再插入 3 项总计 7 > 5）。
	c.set("/m", "/big", []driver.Entry{{Name: "1"}, {Name: "2"}, {Name: "3"}, {Name: "4"}}, time.Minute)
	if c.totalEntries > 5 {
		t.Fatalf("expected totalEntries <= 5 after eviction, got %d", c.totalEntries)
	}
	c.invalidateSubtree("/m", "/")
	if c.totalEntries != 0 || len(c.items) != 0 || c.lruList.Len() != 0 {
		t.Fatalf("expected clean cache after mount invalidation: entries=%d items=%d list=%d", c.totalEntries, len(c.items), c.lruList.Len())
	}
}

func TestWriteHandleAbortAndDetachToFile(t *testing.T) {
	stageDir := t.TempDir()
	var committed atomic.Bool

	// 1. Abort 必须清理 .part 且不调用 commitFn。
	whAbort, err := newWriteHandle(stageDir, "abort.bin", func(_ io.Reader, _ int64, _ FileHashes, _ time.Time) error {
		committed.Store(true)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	abortPath := whAbort.partPath
	_, _ = whAbort.Write([]byte("temp-bytes"))
	if err := whAbort.Abort(); err != nil {
		t.Fatalf("Abort failed: %v", err)
	}
	if committed.Load() {
		t.Fatal("Abort must never invoke commitFn")
	}
	if _, err := os.Stat(abortPath); !os.IsNotExist(err) {
		t.Fatalf("expected aborted .part removed, stat err=%v", err)
	}

	// 2. DetachToFile 必须零拷贝移交文件句柄且不调用 commitFn、不删除文件。
	whDetach, err := newWriteHandle(stageDir, "detach.bin", func(_ io.Reader, _ int64, _ FileHashes, _ time.Time) error {
		committed.Store(true)
		return fmt.Errorf("should not commit")
	})
	if err != nil {
		t.Fatal(err)
	}
	_, _ = whDetach.Write([]byte("hello-detach"))
	f, sz, err := whDetach.DetachToFile()
	if err != nil || f == nil || sz != 12 {
		t.Fatalf("DetachToFile unexpected result: f=%v sz=%d err=%v", f, sz, err)
	}
	defer func() {
		name := f.Name()
		_ = f.Close()
		_ = os.Remove(name)
	}()
	if committed.Load() {
		t.Fatal("DetachToFile must never invoke commitFn")
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(f)
	if err != nil || string(got) != "hello-detach" {
		t.Fatalf("detached file content mismatch: got=%q err=%v", string(got), err)
	}
	if _, _, err := whDetach.DetachToFile(); err == nil {
		t.Fatal("second DetachToFile must fail with os.ErrClosed")
	}
}
