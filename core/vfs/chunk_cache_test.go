package vfs

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/driver/fakedriver"
	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/store"
)

type chunkTestDriver struct {
	*fakedriver.FakeDriver
	data           []byte
	resolveCalls   atomic.Int32
	openRangeCalls atomic.Int32
	failFirstToken atomic.Bool
	shortCap       int
	delay          time.Duration

	mu          sync.Mutex
	failNextEOF bool
}

func (d *chunkTestDriver) Stat(ctx context.Context, relPath string) (driver.Entry, error) {
	if relPath == "/blob.bin" {
		return driver.Entry{
			ID:      "blob-1",
			Path:    "/blob.bin",
			Name:    "blob.bin",
			Size:    int64(len(d.data)),
			ModTime: time.Unix(1735000000, 0),
			Hash:    "hash-v1",
		}, nil
	}
	return d.FakeDriver.Stat(ctx, relPath)
}

func (d *chunkTestDriver) ResolveLink(_ context.Context, relPath string, _ http.Header) (*driver.ResolvedLink, error) {
	if relPath != "/blob.bin" {
		return nil, errs.ErrNotFound
	}
	callNum := d.resolveCalls.Add(1)
	return &driver.ResolvedLink{
		Policy:        driver.LinkMustProxy,
		ContentLength: int64(len(d.data)),
		Header:        make(http.Header),
		OpenRange: func(_ context.Context, start, length int64) (io.ReadCloser, error) {
			d.openRangeCalls.Add(1)
			if d.failFirstToken.Load() && callNum == 1 && start >= 1024 {
				return nil, errs.Wrap(errs.ErrTokenExpired, "chunkTest", "open_range", nil)
			}
			d.mu.Lock()
			if d.failNextEOF {
				d.failNextEOF = false
				d.mu.Unlock()
				return io.NopCloser(bytes.NewReader(nil)), nil
			}
			d.mu.Unlock()
			if d.delay > 0 {
				time.Sleep(d.delay)
			}
			if start >= int64(len(d.data)) {
				return io.NopCloser(bytes.NewReader(nil)), nil
			}
			end := int64(len(d.data))
			if length > 0 && start+length < end {
				end = start + length
			}
			if d.shortCap > 0 && end-start > int64(d.shortCap) {
				end = start + int64(d.shortCap)
			}
			slice := make([]byte, end-start)
			copy(slice, d.data[start:end])
			return io.NopCloser(bytes.NewReader(slice)), nil
		},
	}, nil
}

func makePatternBytes(size int) []byte {
	b := make([]byte, size)
	for i := range b {
		b[i] = byte((i*31 + 17) % 251)
	}
	return b
}

func TestChunkReadCacheHitEvictionAndSingleflight(t *testing.T) {
	ctx := context.Background()
	const chunkSize = 1024
	data := makePatternBytes(chunkSize * 5) // 5 chunks
	drv := &chunkTestDriver{
		FakeDriver: fakedriver.New("acc-cc", "Fake", nil),
		data:       data,
		delay:      25 * time.Millisecond,
	}
	cfg := ChunkCacheConfig{
		ChunkSize:     chunkSize,
		MaxBytes:      chunkSize * 2, // hold at most 2 chunks
		PrefetchAhead: 0,
		LinkTTL:       time.Minute,
		IdleTimeout:   5 * time.Second,
	}
	v := New(Config{StagingDir: t.TempDir(), ReadCache: &cfg})
	if err := v.Mount(store.Mount{ID: "m1", AccountID: "acc-cc", VFSPath: "/c", Profile: ProfileStream}, drv); err != nil {
		t.Fatal(err)
	}
	ent, err := v.Stat(ctx, "/c/blob.bin")
	if err != nil {
		t.Fatal(err)
	}
	r := v.NewCachedFileReader("/c/blob.bin", ent)
	defer r.Close()

	// 1. 并发 6 路同块读取必须通过 singleflight 合并为 1 次上游 OpenRange。
	var wg sync.WaitGroup
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			buf := make([]byte, 256)
			n, rErr := r.ReadAt(ctx, buf, 100)
			if rErr != nil || n != 256 || !bytes.Equal(buf, data[100:356]) {
				t.Errorf("concurrent read mismatch: n=%d err=%v", n, rErr)
			}
		}()
	}
	wg.Wait()
	if got := drv.openRangeCalls.Load(); got != 1 {
		t.Fatalf("expected singleflight to trigger 1 OpenRange call, got %d", got)
	}

	// 2. 跨块读取（块 0 尾部 + 块 1 头部）：块 0 命中缓存，仅拉取块 1。
	drv.delay = 0
	cross := make([]byte, 400)
	if n, err := r.ReadAt(ctx, cross, chunkSize-200); err != nil || n != 400 || !bytes.Equal(cross, data[chunkSize-200:chunkSize+200]) {
		t.Fatalf("cross-chunk read failed: n=%d err=%v", n, err)
	}
	if got := drv.openRangeCalls.Load(); got != 2 {
		t.Fatalf("expected 2 OpenRange calls after cross-chunk read, got %d", got)
	}

	// 3. 写入块 2 触发容量上限淘汰（保留块 1、块 2，淘汰块 0），再读块 0 会重新拉取。
	buf2 := make([]byte, 128)
	if n, err := r.ReadAt(ctx, buf2, chunkSize*2); err != nil || n != 128 || !bytes.Equal(buf2, data[chunkSize*2:chunkSize*2+128]) {
		t.Fatalf("chunk 2 read failed: n=%d err=%v", n, err)
	}
	st := v.ReadCache().Stats()
	if st.UsedBytes > chunkSize*2 || st.Evictions < 1 {
		t.Fatalf("expected bounded LRU eviction, got %+v", st)
	}
	before := drv.openRangeCalls.Load()
	_, _ = r.ReadAt(ctx, buf2, 0)
	if drv.openRangeCalls.Load() != before+1 {
		t.Fatalf("expected evicted chunk 0 to re-fetch from upstream")
	}

	// 4. InvalidatePath 必须清空指定路径分块。
	v.ReadCache().InvalidatePath("/c/blob.bin")
	if v.ReadCache().Stats().UsedBytes != 0 {
		t.Fatalf("expected UsedBytes=0 after InvalidatePath, got %d", v.ReadCache().Stats().UsedBytes)
	}
	// Prefix invalidation sanity check.
	_, _ = r.ReadAt(ctx, buf2, 0)
	v.ReadCache().InvalidatePrefix("/c")
	if v.ReadCache().Stats().UsedBytes != 0 {
		t.Fatalf("expected UsedBytes=0 after InvalidatePrefix, got %d", v.ReadCache().Stats().UsedBytes)
	}
}

func TestChunkReadCachePrefetchAndAutoRefreshLink(t *testing.T) {
	ctx := context.Background()
	const chunkSize = 1024
	data := makePatternBytes(chunkSize * 5)
	drv := &chunkTestDriver{
		FakeDriver: fakedriver.New("acc-pf", "Fake", nil),
		data:       data,
	}
	drv.failFirstToken.Store(true)

	cfg := ChunkCacheConfig{
		ChunkSize:     chunkSize,
		MaxBytes:      chunkSize * 8,
		PrefetchAhead: 2,
		LinkTTL:       time.Minute,
		IdleTimeout:   5 * time.Second,
	}
	v := New(Config{StagingDir: t.TempDir(), ReadCache: &cfg})
	if err := v.Mount(store.Mount{ID: "m1", AccountID: "acc-pf", VFSPath: "/pf", Profile: ProfileStream}, drv); err != nil {
		t.Fatal(err)
	}
	ent, err := v.Stat(ctx, "/pf/blob.bin")
	if err != nil {
		t.Fatal(err)
	}
	r := v.NewCachedFileReader("/pf/blob.bin", ent)
	defer r.Close()

	// 1. 首次读取块 0 缓存直链；随后读取块 1 时该缓存直链返回 ErrTokenExpired，必须自动刷新一次并成功读取。
	buf := make([]byte, chunkSize)
	if n, err := r.ReadAt(ctx, buf, 0); err != nil || n != chunkSize || !bytes.Equal(buf, data[:chunkSize]) {
		t.Fatalf("chunk 0 initial read failed, got n=%d err=%v", n, err)
	}
	if n, err := r.ReadAt(ctx, buf, chunkSize); err != nil || n != chunkSize || !bytes.Equal(buf, data[chunkSize:chunkSize*2]) {
		t.Fatalf("expected auto-refresh on expired cached link, got n=%d err=%v", n, err)
	}
	if drv.resolveCalls.Load() != 2 {
		t.Fatalf("expected 2 ResolveLink calls after auto-refresh, got %d", drv.resolveCalls.Load())
	}

	// 2. 连续读取块 1 后应已触发异步预读块 2。
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if v.ReadCache().Stats().Prefetches >= 1 && v.ReadCache().Stats().UsedBytes >= chunkSize*3 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	st := v.ReadCache().Stats()
	if st.Prefetches < 1 || st.UsedBytes < chunkSize*3 {
		t.Fatalf("expected sequential prefetch of chunk 2, stats=%+v", st)
	}

	// 3. 模拟缓存直链突然返回 0 字节提前 EOF，必须自动刷新直链重试成功。
	drv.mu.Lock()
	drv.failNextEOF = true
	drv.mu.Unlock()
	if n, err := r.ReadAt(ctx, buf, chunkSize*3); err != nil || n != chunkSize || !bytes.Equal(buf, data[chunkSize*3:chunkSize*4]) {
		t.Fatalf("expected auto-refresh on premature EOF, got n=%d err=%v", n, err)
	}
}

func TestChunkReadCacheShortReturnFallback(t *testing.T) {
	ctx := context.Background()
	data := makePatternBytes(4096)
	drv := &chunkTestDriver{
		FakeDriver: fakedriver.New("acc-sh", "Fake", nil),
		data:       data,
		shortCap:   128,
	}
	cfg := ChunkCacheConfig{
		ChunkSize:     1024,
		MaxBytes:      4096,
		PrefetchAhead: 0,
		LinkTTL:       time.Minute,
		IdleTimeout:   5 * time.Second,
	}
	v := New(Config{StagingDir: t.TempDir(), ReadCache: &cfg})
	if err := v.Mount(store.Mount{ID: "m1", AccountID: "acc-sh", VFSPath: "/sh", Profile: ProfileStream}, drv); err != nil {
		t.Fatal(err)
	}
	ent, err := v.Stat(ctx, "/sh/blob.bin")
	if err != nil {
		t.Fatal(err)
	}
	r := v.NewCachedFileReader("/sh/blob.bin", ent)
	defer r.Close()

	// 读取偏移 500 处（超出首段短返 128B），验证回退精确 Range 读取且不将不完整分片写入 LRU。
	buf := make([]byte, 100)
	if n, err := r.ReadAt(ctx, buf, 500); err != nil || n != 100 || !bytes.Equal(buf, data[500:600]) {
		t.Fatalf("short-return fallback failed: n=%d err=%v", n, err)
	}
	if v.ReadCache().Stats().UsedBytes != 0 {
		t.Fatalf("short partial chunks must not pollute LRU cache, used=%d", v.ReadCache().Stats().UsedBytes)
	}
}

func TestChunkReadCacheReconfigureAndClear(t *testing.T) {
	rc := NewChunkReadCache(ChunkCacheConfig{
		ChunkSize:     1024,
		MaxBytes:      32 * 1024 * 1024,
		PrefetchAhead: 2,
	})
	bigChunk := make([]byte, 10*1024*1024)
	rc.put(readChunkKey{vfsPath: "/a", chunkIdx: 0}, bigChunk)
	rc.put(readChunkKey{vfsPath: "/a", chunkIdx: 1}, bigChunk)
	rc.put(readChunkKey{vfsPath: "/a", chunkIdx: 2}, bigChunk)

	if st := rc.Stats(); st.UsedBytes != 30*1024*1024 {
		t.Fatalf("expected 30 MiB used, got %d", st.UsedBytes)
	}
	// Shrink to 16 MiB floor -> should evict 2 oldest chunks leaving 10 MiB.
	rc.Reconfigure(8*1024*1024, 6)
	st := rc.Stats()
	if st.MaxBytes != 16*1024*1024 || st.PrefetchAhead != 6 || st.UsedBytes != 10*1024*1024 || st.Evictions != 2 {
		t.Fatalf("unexpected stats after reconfigure shrink: %+v", st)
	}
	freed := rc.Clear()
	if freed != 10*1024*1024 || rc.Stats().UsedBytes != 0 {
		t.Fatalf("expected clear to free 10 MiB, freed=%d stats=%+v", freed, rc.Stats())
	}
}

func TestCachedFileReaderEnsureSizeResolvesZeroStat(t *testing.T) {
	ctx := context.Background()
	data := []byte("hello-zero-stat-video-payload")
	drv := &chunkTestDriver{
		FakeDriver: fakedriver.New("acc-zs", "BaiduNetdisk", nil),
		data:       data,
	}
	v := New(Config{StagingDir: t.TempDir()})
	if err := v.Mount(store.Mount{ID: "m-zs", AccountID: "acc-zs", VFSPath: "/zs", Profile: ProfileStream}, drv); err != nil {
		t.Fatal(err)
	}
	r := v.NewCachedFileReader("/zs/blob.bin", driver.Entry{
		Name:    "blob.bin",
		Path:    "/blob.bin",
		Size:    0,
		ModTime: time.Now(),
	})
	defer r.Close()

	if sz := r.EnsureSize(ctx); sz != int64(len(data)) {
		t.Fatalf("expected EnsureSize=%d, got %d", len(data), sz)
	}
}

type healingChunkDriver struct {
	*fakedriver.FakeDriver
	data         []byte
	resolveCalls atomic.Int32
	failFreshNet atomic.Bool
	splitOnce    atomic.Bool
}

func (d *healingChunkDriver) Stat(ctx context.Context, relPath string) (driver.Entry, error) {
	if relPath == "/vid.mp4" {
		return driver.Entry{ID: "vid-1", Path: "/vid.mp4", Name: "vid.mp4", Size: int64(len(d.data)), ModTime: time.Unix(1735000000, 0), Hash: "h-vid"}, nil
	}
	return d.FakeDriver.Stat(ctx, relPath)
}

type unexpectedEOFReader struct {
	part []byte
	done bool
}

func (r *unexpectedEOFReader) Read(p []byte) (int, error) {
	if r.done {
		return 0, io.ErrUnexpectedEOF
	}
	n := copy(p, r.part)
	r.part = r.part[n:]
	if len(r.part) == 0 {
		r.done = true
		return n, io.ErrUnexpectedEOF
	}
	return n, nil
}

func (r *unexpectedEOFReader) Close() error { return nil }

func (d *healingChunkDriver) ResolveLink(_ context.Context, _ string, _ http.Header) (*driver.ResolvedLink, error) {
	call := d.resolveCalls.Add(1)
	return &driver.ResolvedLink{
		Policy:        driver.LinkMustProxy,
		ContentLength: int64(len(d.data)),
		OpenRange: func(_ context.Context, start, length int64) (io.ReadCloser, error) {
			if d.failFreshNet.Load() && call == 1 {
				return nil, errs.Wrap(errs.ErrNetwork, "healing", "open_range", nil)
			}
			end := int64(len(d.data))
			if length > 0 && start+length < end {
				end = start + length
			}
			if d.splitOnce.CompareAndSwap(true, false) && end-start > 300 {
				return &unexpectedEOFReader{part: append([]byte(nil), d.data[start:start+300]...)}, nil
			}
			return io.NopCloser(bytes.NewReader(d.data[start:end])), nil
		},
	}, nil
}

func TestChunkReadCacheInvalidateAllLinksFreshRetryAndPartialResume(t *testing.T) {
	ctx := context.Background()
	const chunkSize = 1024
	data := makePatternBytes(chunkSize * 2)
	drv := &healingChunkDriver{
		FakeDriver: fakedriver.New("acc-heal", "Fake", nil),
		data:       data,
	}
	drv.failFreshNet.Store(true)

	cfg := ChunkCacheConfig{
		ChunkSize:     chunkSize,
		MaxBytes:      chunkSize * 4,
		PrefetchAhead: 0,
		LinkTTL:       time.Minute,
		IdleTimeout:   5 * time.Second,
	}
	v := New(Config{StagingDir: t.TempDir(), ReadCache: &cfg})
	if err := v.Mount(store.Mount{ID: "m-h", AccountID: "acc-heal", VFSPath: "/h", Profile: ProfileStream}, drv); err != nil {
		t.Fatal(err)
	}
	ent, err := v.Stat(ctx, "/h/vid.mp4")
	if err != nil {
		t.Fatal(err)
	}
	r := v.NewCachedFileReader("/h/vid.mp4", ent)
	defer r.Close()

	// 1. Fresh-link transient ErrNetwork retries once with a newly resolved link.
	buf := make([]byte, chunkSize)
	if n, err := r.ReadAt(ctx, buf, 0); err != nil || n != chunkSize || !bytes.Equal(buf, data[:chunkSize]) {
		t.Fatalf("fresh-link retry failed: n=%d err=%v", n, err)
	}
	if drv.resolveCalls.Load() != 2 {
		t.Fatalf("expected 2 ResolveLink calls after fresh-link retry, got %d", drv.resolveCalls.Load())
	}

	// 2. InvalidateAllLinks forces next read to re-resolve link.
	drv.failFreshNet.Store(false)
	v.InvalidateAllLinks()
	drv.splitOnce.Store(true)
	if n, err := r.ReadAt(ctx, buf, chunkSize); err != nil || n != chunkSize || !bytes.Equal(buf, data[chunkSize:chunkSize*2]) {
		t.Fatalf("mid-chunk resume failed: n=%d err=%v", n, err)
	}
	st := v.ReadCache().Stats()
	if st.LinkRefreshes < 2 || st.ChunkRetries < 1 || st.PartialResumes < 1 || st.UsedBytes != chunkSize*2 {
		t.Fatalf("expected self-heal stats and complete cached chunk, got %+v", st)
	}
}
