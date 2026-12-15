package android

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/driver/fakedriver"
	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/store"
	"github.com/lcq3327/rockpan/core/vault"
	"github.com/lcq3327/rockpan/core/vfs"
)

func proxyTestByteAt(offset int64) byte {
	return byte((offset*131 + (offset>>20)*17 + (offset>>31)*7) % 251)
}

type proxyVirtualDriver struct {
	*fakedriver.FakeDriver

	vMu              sync.RWMutex
	virtualSizes     map[string]int64
	resolveLinkCalls atomic.Int64
	openRangeCalls   atomic.Int64

	blockMu    sync.Mutex
	blockCalls map[int64]int64
	rangeHook  func(ctx context.Context, relPath string, start, length int64) (io.ReadCloser, bool, error)
}

func newProxyVirtualDriver(accountID string, sizes map[string]int64) *proxyVirtualDriver {
	cp := make(map[string]int64, len(sizes))
	for k, v := range sizes {
		cp[k] = v
	}
	return &proxyVirtualDriver{
		FakeDriver:   fakedriver.New(accountID, "Quark", nil),
		virtualSizes: cp,
		blockCalls:   make(map[int64]int64),
	}
}

func (d *proxyVirtualDriver) setRangeHook(fn func(ctx context.Context, relPath string, start, length int64) (io.ReadCloser, bool, error)) {
	d.vMu.Lock()
	d.rangeHook = fn
	d.vMu.Unlock()
}

func (d *proxyVirtualDriver) recordBlockCall(blockIdx int64) {
	d.blockMu.Lock()
	d.blockCalls[blockIdx]++
	d.blockMu.Unlock()
}

func (d *proxyVirtualDriver) blockCallCount(blockIdx int64) int64 {
	d.blockMu.Lock()
	defer d.blockMu.Unlock()
	return d.blockCalls[blockIdx]
}

func (d *proxyVirtualDriver) Stat(ctx context.Context, relPath string) (driver.Entry, error) {
	d.vMu.RLock()
	sz, ok := d.virtualSizes[relPath]
	d.vMu.RUnlock()
	if ok {
		return driver.Entry{
			ID:      "virt:" + relPath,
			Path:    relPath,
			Name:    filepath.Base(relPath),
			Size:    sz,
			ModTime: time.Unix(1734000000, 0),
			IsDir:   false,
			Hash:    fmt.Sprintf("sha256:virt-%d", sz),
		}, nil
	}
	return d.FakeDriver.Stat(ctx, relPath)
}

func (d *proxyVirtualDriver) ResolveLink(ctx context.Context, relPath string, hdr http.Header) (*driver.ResolvedLink, error) {
	d.vMu.RLock()
	sz, ok := d.virtualSizes[relPath]
	d.vMu.RUnlock()
	if !ok {
		return d.FakeDriver.ResolveLink(ctx, relPath, hdr)
	}

	d.resolveLinkCalls.Add(1)
	return &driver.ResolvedLink{
		Policy:        driver.LinkMustProxy,
		ContentLength: sz,
		Header:        make(http.Header),
		OpenRange: func(streamCtx context.Context, start, length int64) (io.ReadCloser, error) {
			d.openRangeCalls.Add(1)
			d.recordBlockCall(start / ProxyFDBlockSize)

			d.vMu.RLock()
			hook := d.rangeHook
			d.vMu.RUnlock()
			if hook != nil {
				if rc, handled, err := hook(streamCtx, relPath, start, length); handled {
					return rc, err
				}
			}

			if sz < 0 {
				return nil, errs.Wrap(errs.ErrNotSupported, "Quark", "range_read", nil)
			}
			if start < 0 {
				start = 0
			}
			if start > sz {
				start = sz
			}
			n := sz - start
			if length >= 0 && length < n {
				n = length
			}
			buf := make([]byte, n)
			for i := int64(0); i < n; i++ {
				buf[i] = proxyTestByteAt(start + i)
			}
			return io.NopCloser(bytes.NewReader(buf)), nil
		},
	}, nil
}

type blockingStallReader struct {
	ctx context.Context
}

func (r *blockingStallReader) Read(_ []byte) (int, error) {
	<-r.ctx.Done()
	return 0, r.ctx.Err()
}

func (r *blockingStallReader) Close() error {
	return nil
}

func doProxyHTTPReq(t *testing.T, method, urlStr, authHeader, authCode string, extraHeaders map[string]string) (*http.Response, []byte) {
	t.Helper()
	req, err := http.NewRequest(method, urlStr, nil)
	if err != nil {
		t.Fatalf("构造 HTTP 请求失败: %v", err)
	}
	if authHeader != "" {
		req.Header.Set(authHeader, authCode)
	}
	for k, v := range extraHeaders {
		if strings.EqualFold(k, "Host") {
			req.Host = v
		} else {
			req.Header.Set(k, v)
		}
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("请求 ProxyFD 端点失败: %v", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("读取 ProxyFD 响应体失败: %v", err)
	}
	return resp, body
}

func assertBytesMatchPattern(t *testing.T, got []byte, startOffset int64) {
	t.Helper()
	for i, b := range got {
		want := proxyTestByteAt(startOffset + int64(i))
		if b != want {
			t.Fatalf("偏移 %d 字节不匹配: got=0x%02x want=0x%02x", startOffset+int64(i), b, want)
		}
	}
}

func mountVirtualVFS(t *testing.T, drv driver.FSDriver) *vfs.VFS {
	t.Helper()
	v := vfs.New(vfs.Config{StagingDir: t.TempDir()})
	if err := v.Mount(store.Mount{
		ID:      "mnt-pfd",
		VFSPath: "/quark",
		Profile: vfs.ProfileStream,
	}, drv); err != nil {
		t.Fatalf("挂载测试 VFS 失败: %v", err)
	}
	return v
}

func TestProxyFDLargeFileRandomSeekAndCrossBlock(t *testing.T) {
	const fiveGiB int64 = 5 * 1024 * 1024 * 1024
	drv := newProxyVirtualDriver("acc-pfd-large", map[string]int64{
		"/movie_5gb.mkv": fiveGiB,
	})
	v := mountVirtualVFS(t, drv)
	pm := NewProxyFDManager(v, ProxyFDConfig{})
	t.Cleanup(func() { _ = pm.Close() })

	ctx := context.Background()
	res, err := pm.Open(ctx, "/quark/movie_5gb.mkv")
	if err != nil {
		t.Fatalf("Open 5GiB 文件失败: %v", err)
	}
	if res.Size != fiveGiB || res.BlockSize != ProxyFDBlockSize {
		t.Fatalf("Open 元数据异常: %+v", res)
	}
	if res.AuthHeader != ProxyFDAuthHeader || len(res.AuthCode) < 32 || !strings.HasPrefix(res.ReadURL, "http://127.0.0.1:") {
		t.Fatalf("Open 回环端点/认证信息异常: %+v", res)
	}

	// HEAD 请求仅返回元数据长度，不应触发任何分块拉取。
	headResp, headBody := doProxyHTTPReq(t, http.MethodHead, res.ReadURL, res.AuthHeader, res.AuthCode, map[string]string{
		"Range": fmt.Sprintf("bytes=%d-%d", 2*1024*1024*1024, 2*1024*1024*1024+4095),
	})
	if headResp.StatusCode != http.StatusPartialContent || len(headBody) != 0 || headResp.ContentLength != 4096 {
		t.Fatalf("HEAD 请求响应异常: status=%d len=%d cl=%d", headResp.StatusCode, len(headBody), headResp.ContentLength)
	}
	if drv.openRangeCalls.Load() != 0 {
		t.Fatalf("HEAD 请求不应触发上游 OpenRange，实际次数=%d", drv.openRangeCalls.Load())
	}

	seekCases := []struct {
		name      string
		rangeHdr  string
		wantStart int64
		wantLen   int64
	}{
		{
			name:      "文件起始 4KiB",
			rangeHdr:  "bytes=0-4095",
			wantStart: 0,
			wantLen:   4096,
		},
		{
			name:      "块内未对齐随机偏移",
			rangeHdr:  "bytes=12345-20121",
			wantStart: 12345,
			wantLen:   7777,
		},
		{
			name:      "块0与块1跨块边界",
			rangeHdr:  fmt.Sprintf("bytes=%d-%d", ProxyFDBlockSize-137, ProxyFDBlockSize-137+511),
			wantStart: ProxyFDBlockSize - 137,
			wantLen:   512,
		},
		{
			name:      ">2GiB 跨 2MiB 块边界",
			rangeHdr:  fmt.Sprintf("bytes=%d-%d", 2*1024*1024*1024+ProxyFDBlockSize-100, 2*1024*1024*1024+ProxyFDBlockSize-100+65535),
			wantStart: 2*1024*1024*1024 + ProxyFDBlockSize - 100,
			wantLen:   64 * 1024,
		},
		{
			name:      "3GiB 跨 3 块连续 5MiB 读取",
			rangeHdr:  fmt.Sprintf("bytes=%d-%d", 3*1024*1024*1024+1000, 3*1024*1024*1024+1000+5*1024*1024-1),
			wantStart: 3*1024*1024*1024 + 1000,
			wantLen:   5 * 1024 * 1024,
		},
		{
			name:      "近末尾越界裁剪",
			rangeHdr:  fmt.Sprintf("bytes=%d-%d", fiveGiB-100, fiveGiB+500),
			wantStart: fiveGiB - 100,
			wantLen:   100,
		},
		{
			name:      "后缀范围 bytes=-1024",
			rangeHdr:  "bytes=-1024",
			wantStart: fiveGiB - 1024,
			wantLen:   1024,
		},
	}

	for _, tc := range seekCases {
		resp, body := doProxyHTTPReq(t, http.MethodGet, res.ReadURL, res.AuthHeader, res.AuthCode, map[string]string{
			"Range": tc.rangeHdr,
		})
		if resp.StatusCode != http.StatusPartialContent {
			t.Fatalf("%s 期望 206，实际=%d body=%s", tc.name, resp.StatusCode, string(body))
		}
		wantCR := fmt.Sprintf("bytes %d-%d/%d", tc.wantStart, tc.wantStart+tc.wantLen-1, fiveGiB)
		if gotCR := resp.Header.Get("Content-Range"); gotCR != wantCR {
			t.Fatalf("%s Content-Range 异常: got=%q want=%q", tc.name, gotCR, wantCR)
		}
		if int64(len(body)) != tc.wantLen {
			t.Fatalf("%s 返回长度不符: got=%d want=%d", tc.name, len(body), tc.wantLen)
		}
		assertBytesMatchPattern(t, body, tc.wantStart)
	}

	// 越界 Range 必须返回 416。
	oobResp, _ := doProxyHTTPReq(t, http.MethodGet, res.ReadURL, res.AuthHeader, res.AuthCode, map[string]string{
		"Range": fmt.Sprintf("bytes=%d-", fiveGiB),
	})
	if oobResp.StatusCode != http.StatusRequestedRangeNotSatisfiable {
		t.Fatalf("越界 Range 期望 416，实际=%d", oobResp.StatusCode)
	}

	// 再次读取同一 >2GiB 范围应直接命中 LRU 缓存，不新增上游 OpenRange。
	beforeCalls := drv.openRangeCalls.Load()
	beforeHits := pm.Stats().Hits
	hitStart := int64(2*1024*1024*1024) + ProxyFDBlockSize - 100
	hitResp, hitBody := doProxyHTTPReq(t, http.MethodGet, res.ReadURL, res.AuthHeader, res.AuthCode, map[string]string{
		"Range": fmt.Sprintf("bytes=%d-%d", hitStart, hitStart+4095),
	})
	if hitResp.StatusCode != http.StatusPartialContent || len(hitBody) != 4096 {
		t.Fatalf("缓存二次读取异常: status=%d len=%d", hitResp.StatusCode, len(hitBody))
	}
	assertBytesMatchPattern(t, hitBody, hitStart)
	if drv.openRangeCalls.Load() != beforeCalls {
		t.Fatalf("命中缓存后不应再请求上游 OpenRange: before=%d after=%d", beforeCalls, drv.openRangeCalls.Load())
	}
	if pm.Stats().Hits <= beforeHits {
		t.Fatalf("命中缓存后 Hits 应递增: before=%d after=%d", beforeHits, pm.Stats().Hits)
	}
}

func TestProxyFDConcurrentSingleflight(t *testing.T) {
	const fiveGiB int64 = 5 * 1024 * 1024 * 1024
	drv := newProxyVirtualDriver("acc-pfd-sf", map[string]int64{
		"/sf.bin": fiveGiB,
	})
	targetBlockStart := int64(2*1024*1024*1024) + 3*ProxyFDBlockSize
	entered := make(chan struct{})
	release := make(chan struct{})
	var enteredOnce sync.Once

	drv.setRangeHook(func(ctx context.Context, _ string, start, length int64) (io.ReadCloser, bool, error) {
		if start == targetBlockStart {
			enteredOnce.Do(func() { close(entered) })
			select {
			case <-release:
			case <-ctx.Done():
				return nil, true, ctx.Err()
			}
		}
		return nil, false, nil
	})

	v := mountVirtualVFS(t, drv)
	pm := NewProxyFDManager(v, ProxyFDConfig{})
	t.Cleanup(func() { _ = pm.Close() })

	res, err := pm.Open(context.Background(), "/quark/sf.bin")
	if err != nil {
		t.Fatal(err)
	}

	const workers = 24
	var wg sync.WaitGroup
	errCh := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			off := targetBlockStart + int64(idx)*1024 + 13
			req, _ := http.NewRequest(http.MethodGet, res.ReadURL, nil)
			req.Header.Set(res.AuthHeader, res.AuthCode)
			req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", off, off+4095))
			resp, reqErr := http.DefaultClient.Do(req)
			if reqErr != nil {
				errCh <- reqErr
				return
			}
			body, readErr := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			if readErr != nil {
				errCh <- readErr
				return
			}
			if resp.StatusCode != http.StatusPartialContent || len(body) != 4096 {
				errCh <- fmt.Errorf("worker %d status=%d len=%d", idx, resp.StatusCode, len(body))
				return
			}
			for j, b := range body {
				if want := proxyTestByteAt(off + int64(j)); b != want {
					errCh <- fmt.Errorf("worker %d mismatch at %d: got=%d want=%d", idx, j, b, want)
					return
				}
			}
		}(i)
	}

	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		close(release)
		t.Fatal("等待 singleflight 进入上游超时")
	}
	time.Sleep(30 * time.Millisecond)
	close(release)
	wg.Wait()
	close(errCh)

	for e := range errCh {
		t.Fatalf("并发同块读取失败: %v", e)
	}
	targetBlkIdx := targetBlockStart / ProxyFDBlockSize
	if got := drv.blockCallCount(targetBlkIdx); got != 1 {
		t.Fatalf("singleflight 合并失败: 同块上游请求次数 got=%d want=1", got)
	}
}

func TestProxyFDLRUEvictionAnd32MiBCap(t *testing.T) {
	const fileSize int64 = 64 * 1024 * 1024 // 32 个 2 MiB 块
	drv := newProxyVirtualDriver("acc-pfd-lru", map[string]int64{
		"/lru_64mb.bin": fileSize,
	})
	v := mountVirtualVFS(t, drv)
	pm := NewProxyFDManager(v, ProxyFDConfig{})
	t.Cleanup(func() { _ = pm.Close() })

	res, err := pm.Open(context.Background(), "/quark/lru_64mb.bin")
	if err != nil {
		t.Fatal(err)
	}

	readBlockByte := func(blkIdx int64) {
		t.Helper()
		off := blkIdx*ProxyFDBlockSize + 7
		resp, body := doProxyHTTPReq(t, http.MethodGet, res.ReadURL, res.AuthHeader, res.AuthCode, map[string]string{
			"Range": fmt.Sprintf("bytes=%d-%d", off, off+127),
		})
		if resp.StatusCode != http.StatusPartialContent || len(body) != 128 {
			t.Fatalf("读取块 %d 失败: status=%d len=%d", blkIdx, resp.StatusCode, len(body))
		}
		assertBytesMatchPattern(t, body, off)
		if st := pm.Stats(); st.UsedBytes > ProxyFDCacheCapBytes {
			t.Fatalf("缓存超出 32 MiB 上限: used=%d cap=%d", st.UsedBytes, ProxyFDCacheCapBytes)
		}
	}

	// 1. 填满 16 块（16 * 2 MiB = 32 MiB）。
	for blk := int64(0); blk < 16; blk++ {
		readBlockByte(blk)
	}
	st := pm.Stats()
	if st.UsedBytes != ProxyFDCacheCapBytes || st.Evictions != 0 {
		t.Fatalf("填满 32 MiB 后统计异常: %+v", st)
	}

	// 2. 重读块 0，将其提升到 MRU 头部（不应触发上游）。
	beforeCalls := drv.openRangeCalls.Load()
	readBlockByte(0)
	if drv.openRangeCalls.Load() != beforeCalls {
		t.Fatalf("重读块 0 应命中缓存")
	}

	// 3. 继续读取 8 个新块（16..23），应淘汰块 1..8，保留块 0 且峰值始终 <= 32 MiB。
	for blk := int64(16); blk < 24; blk++ {
		readBlockByte(blk)
	}
	st = pm.Stats()
	if st.UsedBytes != ProxyFDCacheCapBytes || st.Evictions != 8 {
		t.Fatalf("淘汰 8 块后统计异常: %+v", st)
	}

	// 4. 验证块 0 仍在缓存中，而块 1 已被淘汰（重读触发第 2 次上游拉取）。
	beforeCalls = drv.openRangeCalls.Load()
	readBlockByte(0)
	if drv.openRangeCalls.Load() != beforeCalls {
		t.Fatalf("被提至 MRU 的块 0 不应被淘汰")
	}

	readBlockByte(1)
	if drv.blockCallCount(1) != 2 {
		t.Fatalf("最久未使用的块 1 应已被淘汰并重新回源: calls=%d", drv.blockCallCount(1))
	}
}

func TestProxyFDSecurityAndHandleLifecycle(t *testing.T) {
	drv := newProxyVirtualDriver("acc-pfd-sec", map[string]int64{
		"/normal.bin":  4096,
		"/empty.bin":   0,
		"/unknown.bin": -1,
	})
	v := mountVirtualVFS(t, drv)

	// 1. 禁止绑定非回环地址。
	badPM := NewProxyFDManager(v, ProxyFDConfig{ListenAddr: "192.168.1.9:0"})
	if err := badPM.Start(); !errors.Is(err, errs.ErrPermission) {
		t.Fatalf("非回环监听必须被拦截为 ErrPermission，实际=%v", err)
	}
	_ = badPM.Close()

	pm := NewProxyFDManager(v, ProxyFDConfig{})
	t.Cleanup(func() { _ = pm.Close() })
	ctx := context.Background()

	// 2. 目录与未知长度文件拦截。
	if _, err := pm.Open(ctx, "/quark"); !errors.Is(err, errs.ErrIsDir) {
		t.Fatalf("打开目录期望 ErrIsDir，实际=%v", err)
	}
	if _, err := pm.Open(ctx, "/quark/unknown.bin"); !errors.Is(err, errs.ErrNotSupported) {
		t.Fatalf("未知长度流期望 ErrNotSupported 以触发降级，实际=%v", err)
	}

	// 3. 0 字节文件处理。
	emptyRes, err := pm.Open(ctx, "/quark/empty.bin")
	if err != nil {
		t.Fatalf("Open 0 字节文件失败: %v", err)
	}
	emptyResp, emptyBody := doProxyHTTPReq(t, http.MethodGet, emptyRes.ReadURL, emptyRes.AuthHeader, emptyRes.AuthCode, nil)
	if emptyResp.StatusCode != http.StatusOK || len(emptyBody) != 0 {
		t.Fatalf("0 字节文件 GET 异常: status=%d len=%d", emptyResp.StatusCode, len(emptyBody))
	}
	emptyRangeResp, _ := doProxyHTTPReq(t, http.MethodGet, emptyRes.ReadURL, emptyRes.AuthHeader, emptyRes.AuthCode, map[string]string{
		"Range": "bytes=0-0",
	})
	if emptyRangeResp.StatusCode != http.StatusRequestedRangeNotSatisfiable {
		t.Fatalf("0 字节文件 Range 期望 416，实际=%d", emptyRangeResp.StatusCode)
	}
	if err := pm.Release(emptyRes.HandleID); err != nil {
		t.Fatal(err)
	}

	// 4. 鉴权头、Host、Origin 与方法守卫。
	res, err := pm.Open(ctx, "/quark/normal.bin")
	if err != nil {
		t.Fatal(err)
	}
	if st := pm.Stats(); st.ActiveHandles != 1 {
		t.Fatalf("期望 1 个活跃句柄，实际=%d", st.ActiveHandles)
	}

	noAuthResp, _ := doProxyHTTPReq(t, http.MethodGet, res.ReadURL, "", "", nil)
	if noAuthResp.StatusCode != http.StatusForbidden {
		t.Fatalf("缺少认证头期望 403，实际=%d", noAuthResp.StatusCode)
	}
	badAuthResp, _ := doProxyHTTPReq(t, http.MethodGet, res.ReadURL, res.AuthHeader, "wrong-credential-value", nil)
	if badAuthResp.StatusCode != http.StatusForbidden {
		t.Fatalf("错误认证头期望 403，实际=%d", badAuthResp.StatusCode)
	}
	badHostResp, _ := doProxyHTTPReq(t, http.MethodGet, res.ReadURL, res.AuthHeader, res.AuthCode, map[string]string{
		"Host": "evil.example.com:8730",
	})
	if badHostResp.StatusCode != http.StatusForbidden {
		t.Fatalf("非回环 Host 期望 403，实际=%d", badHostResp.StatusCode)
	}
	originResp, _ := doProxyHTTPReq(t, http.MethodGet, res.ReadURL, res.AuthHeader, res.AuthCode, map[string]string{
		"Origin": "http://evil.example.com",
	})
	if originResp.StatusCode != http.StatusForbidden {
		t.Fatalf("携带 Origin 头期望 403，实际=%d", originResp.StatusCode)
	}
	postResp, _ := doProxyHTTPReq(t, http.MethodPost, res.ReadURL, res.AuthHeader, res.AuthCode, nil)
	if postResp.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("POST 请求期望 405，实际=%d", postResp.StatusCode)
	}

	// 5. Release 释放句柄后返回 404，且幂等。
	if err := pm.Release(res.HandleID); err != nil {
		t.Fatal(err)
	}
	if err := pm.Release(res.HandleID); err != nil {
		t.Fatal(err)
	}
	if st := pm.Stats(); st.ActiveHandles != 0 {
		t.Fatalf("Release 后活跃句柄应归零，实际=%d", st.ActiveHandles)
	}
	afterReleaseResp, _ := doProxyHTTPReq(t, http.MethodGet, res.ReadURL, res.AuthHeader, res.AuthCode, nil)
	if afterReleaseResp.StatusCode != http.StatusNotFound {
		t.Fatalf("句柄释放后请求应返回 404，实际=%d", afterReleaseResp.StatusCode)
	}
}

func TestProxyFDIdleTimeoutAndRecovery(t *testing.T) {
	drv := newProxyVirtualDriver("acc-pfd-idle", map[string]int64{
		"/video.mkv": 4 * ProxyFDBlockSize,
	})
	v := mountVirtualVFS(t, drv)
	pm := NewProxyFDManager(v, ProxyFDConfig{
		IdleTimeout: 120 * time.Millisecond,
	})
	t.Cleanup(func() { _ = pm.Close() })

	res, err := pm.Open(context.Background(), "/quark/video.mkv")
	if err != nil {
		t.Fatal(err)
	}

	// 1. 首次读取注入永久挂起流 -> 应在 120ms 空闲超时后断开返回 503，且不污染缓存。
	drv.setRangeHook(func(ctx context.Context, _ string, _, _ int64) (io.ReadCloser, bool, error) {
		return &blockingStallReader{ctx: ctx}, true, nil
	})
	resp, _ := doProxyHTTPReq(t, http.MethodGet, res.ReadURL, res.AuthHeader, res.AuthCode, map[string]string{
		"Range": "bytes=0-1023",
	})
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("空闲超时期望返回 503，实际=%d", resp.StatusCode)
	}
	if st := pm.Stats(); st.UsedBytes != 0 {
		t.Fatalf("超时失败的分块不得写入缓存: used=%d", st.UsedBytes)
	}

	// 2. 清除挂起故障后可正常恢复读取。
	drv.setRangeHook(nil)
	okResp, okBody := doProxyHTTPReq(t, http.MethodGet, res.ReadURL, res.AuthHeader, res.AuthCode, map[string]string{
		"Range": "bytes=0-1023",
	})
	if okResp.StatusCode != http.StatusPartialContent || len(okBody) != 1024 {
		t.Fatalf("恢复读取失败: status=%d len=%d", okResp.StatusCode, len(okBody))
	}
	assertBytesMatchPattern(t, okBody, 0)

	// 3. 缓存直链若在第二块遭遇 ErrTokenExpired，应自动重解析一次链接并成功。
	var expiredOnce atomic.Bool
	drv.setRangeHook(func(_ context.Context, _ string, start, _ int64) (io.ReadCloser, bool, error) {
		if start == ProxyFDBlockSize && expiredOnce.CompareAndSwap(false, true) {
			return nil, true, errs.Wrap(errs.ErrTokenExpired, "Quark", "range_read", nil)
		}
		return nil, false, nil
	})
	beforeResolve := drv.resolveLinkCalls.Load()
	blk1Resp, blk1Body := doProxyHTTPReq(t, http.MethodGet, res.ReadURL, res.AuthHeader, res.AuthCode, map[string]string{
		"Range": fmt.Sprintf("bytes=%d-%d", ProxyFDBlockSize, ProxyFDBlockSize+511),
	})
	if blk1Resp.StatusCode != http.StatusPartialContent || len(blk1Body) != 512 {
		t.Fatalf("直链过期重解析重试失败: status=%d len=%d", blk1Resp.StatusCode, len(blk1Body))
	}
	assertBytesMatchPattern(t, blk1Body, ProxyFDBlockSize)
	if drv.resolveLinkCalls.Load() <= beforeResolve {
		t.Fatalf("直链过期后应重新调用 ResolveLink")
	}
}

func TestProxyFDBridgeIntegrationAndGracefulClose(t *testing.T) {
	vault.ClearAndroidHardwareKEK()
	tmp := t.TempDir()
	rt := NewRuntime()
	t.Cleanup(func() {
		_ = rt.Stop()
		vault.ClearAndroidHardwareKEK()
	})

	seedB64 := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0x33}, 32))
	startCfg, _ := json.Marshal(StartConfig{
		DataDir:         filepath.Join(tmp, "data"),
		CacheDir:        filepath.Join(tmp, "cache"),
		KeystoreSeedB64: seedB64,
	})
	startRaw := rt.StartJSON(string(startCfg))
	if !strings.Contains(startRaw, `"ok":true`) {
		t.Fatalf("启动 Android Runtime 失败: %s", startRaw)
	}

	const fourGiB int64 = 4 * 1024 * 1024 * 1024
	drv := newProxyVirtualDriver("acc-bridge-pfd", map[string]int64{
		"/4k.mkv":   fourGiB,
		"/live.bin": -1,
	})
	ctx := context.Background()
	mnt := store.Mount{
		ID:        "mnt-bridge-pfd",
		AccountID: "acc-bridge-pfd",
		VFSPath:   "/quark",
		Profile:   vfs.ProfileStream,
	}
	if err := rt.VFS().Mount(mnt, drv); err != nil {
		t.Fatal(err)
	}

	callBridge := func(req BridgeRequest) (bool, string, map[string]any) {
		t.Helper()
		b, _ := json.Marshal(req)
		raw := rt.CallJSON(string(b))
		var env struct {
			OK       bool           `json:"ok"`
			ErrClass string         `json:"ec"`
			Error    string         `json:"err"`
			Data     map[string]any `json:"d"`
		}
		if err := json.Unmarshal([]byte(raw), &env); err != nil {
			t.Fatalf("解析桥接响应失败 (%s): %v", raw, err)
		}
		return env.OK, env.ErrClass, env.Data
	}

	// 1. 未知长度文件返回 not_supported 便于 Kotlin 降级回退。
	ok, ec, _ := callBridge(BridgeRequest{Op: "proxy_open", DocID: "/quark/live.bin"})
	if ok || ec != "not_supported" {
		t.Fatalf("未知长度文件期望 ok=false ec=not_supported，实际 ok=%v ec=%q", ok, ec)
	}

	// 2. proxy_open 打开 >2GiB 文件并执行随机 Range 读取。
	ok, ec, openData := callBridge(BridgeRequest{Op: "proxy_open", DocID: "/quark/4k.mkv"})
	if !ok {
		t.Fatalf("proxy_open 失败: ec=%s", ec)
	}
	hid, _ := openData["hid"].(string)
	readURL, _ := openData["read_url"].(string)
	authHdr, _ := openData["auth_hdr"].(string)
	authVal, _ := openData["auth_tok"].(string)
	seekOff := int64(3*1024*1024*1024) + 555

	resp, body := doProxyHTTPReq(t, http.MethodGet, readURL, authHdr, authVal, map[string]string{
		"Range": fmt.Sprintf("bytes=%d-%d", seekOff, seekOff+2047),
	})
	if resp.StatusCode != http.StatusPartialContent || len(body) != 2048 {
		t.Fatalf("桥接端点 Range 读取失败: status=%d len=%d", resp.StatusCode, len(body))
	}
	assertBytesMatchPattern(t, body, seekOff)

	// 3. proxy_stats 检查缓存与句柄数，随后 proxy_release 释放句柄。
	ok, _, statsData := callBridge(BridgeRequest{Op: "proxy_stats"})
	if !ok || int64(statsData["used_bytes"].(float64)) != ProxyFDBlockSize || int(statsData["active_handles"].(float64)) != 1 {
		t.Fatalf("proxy_stats 统计异常: %v", statsData)
	}
	ok, _, relData := callBridge(BridgeRequest{Op: "proxy_release", HandleID: hid})
	if !ok || relData["released"] != true {
		t.Fatalf("proxy_release 失败: %v", relData)
	}

	// 4. 单独压测并发读写与 Close() 优雅关闭无泄漏/无竞态。
	stressPM := NewProxyFDManager(rt.VFS(), ProxyFDConfig{})
	stressRes, err := stressPM.Open(ctx, "/quark/4k.mkv")
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			off := int64(idx) * ProxyFDBlockSize
			req, _ := http.NewRequest(http.MethodGet, stressRes.ReadURL, nil)
			req.Header.Set(stressRes.AuthHeader, stressRes.AuthCode)
			req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", off, off+255))
			r, rErr := http.DefaultClient.Do(req)
			if rErr == nil {
				_, _ = io.Copy(io.Discard, r.Body)
				_ = r.Body.Close()
			}
			_ = stressPM.Stats()
		}(i)
	}
	time.Sleep(10 * time.Millisecond)
	if err := stressPM.Close(); err != nil {
		t.Fatalf("stressPM Close 失败: %v", err)
	}
	if err := stressPM.Close(); err != nil {
		t.Fatalf("stressPM 二次 Close 应幂等: %v", err)
	}
	wg.Wait()

	finalStats := stressPM.Stats()
	if finalStats.ActiveHandles != 0 || finalStats.UsedBytes != 0 {
		t.Fatalf("Close 后句柄与缓存应全部释放: %+v", finalStats)
	}
	if _, err := stressPM.Open(ctx, "/quark/4k.mkv"); !errors.Is(err, errs.ErrCanceled) {
		t.Fatalf("Close 后调用 Open 期望 ErrCanceled，实际=%v", err)
	}
}
