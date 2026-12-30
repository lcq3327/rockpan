package gw

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/driver/fakedriver"
	"github.com/lcq3327/rockpan/core/store"
	"github.com/lcq3327/rockpan/core/vfs"
)

type hlsFakeDriver struct {
	*fakedriver.FakeDriver
	variants  []driver.VideoStreamVariant
	linkCalls atomic.Int32
}

func (d *hlsFakeDriver) SupportsVideoStreams() bool { return true }

func (d *hlsFakeDriver) ListVideoStreams(_ context.Context, _ string) ([]driver.VideoStreamVariant, error) {
	return d.variants, nil
}

func (d *hlsFakeDriver) ResolveLink(ctx context.Context, relPath string, hdr http.Header) (*driver.ResolvedLink, error) {
	d.linkCalls.Add(1)
	lk, err := d.FakeDriver.ResolveLink(ctx, relPath, hdr)
	if err != nil {
		return nil, err
	}
	lk.Policy = driver.LinkMustProxy
	return lk, nil
}

func TestRewriteM3U8PlaylistRewritesSegmentsKeysAndMaps(t *testing.T) {
	raw := `#EXTM3U
#EXT-X-VERSION:7
#EXT-X-MAP:URI="init.mp4"
#EXT-X-KEY:METHOD=AES-128,URI="/keys/k.key"
#EXTINF:4.0,
seg_0.ts
#EXTINF:4.0,
https://cdn.example.com/other/seg_1.ts
#EXT-X-ENDLIST`

	var captured []string
	out := RewriteM3U8Playlist(raw, "https://pan.example.com/hls/master.m3u8", func(absURL string) string {
		captured = append(captured, absURL)
		return "http://127.0.0.1:8730/s-hls-seg/tok"
	})
	if strings.Contains(out, "init.mp4") || strings.Contains(out, "/keys/k.key") || strings.Contains(out, "seg_0.ts") || strings.Contains(out, "seg_1.ts") {
		t.Fatalf("改写后不应残留原始 URI:\n%s", out)
	}
	want := []string{
		"https://pan.example.com/hls/init.mp4",
		"https://pan.example.com/keys/k.key",
		"https://pan.example.com/hls/seg_0.ts",
		"https://cdn.example.com/other/seg_1.ts",
	}
	if len(captured) != len(want) {
		t.Fatalf("改写数量不符: got=%v want=%v", captured, want)
	}
	for i := range want {
		if captured[i] != want[i] {
			t.Fatalf("第 %d 项绝对路径不符: got=%q want=%q", i, captured[i], want[i])
		}
	}
}

func TestHLSProxyCORSAndPooledChunkCache(t *testing.T) {
	ctx := context.Background()

	var segGotUA, segGotRange string
	var cdn *httptest.Server
	cdn = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/nested.m3u8":
			w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
			_, _ = w.Write([]byte("#EXTM3U\n#EXTINF:2.0,\nchunk.ts\n#EXT-X-ENDLIST\n"))
		case "/chunk.ts":
			segGotUA = r.Header.Get("User-Agent")
			segGotRange = r.Header.Get("Range")
			w.Header().Set("Content-Type", "video/mp2t")
			w.WriteHeader(http.StatusPartialContent)
			_, _ = w.Write([]byte("TS-DATA"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer cdn.Close()

	v := vfs.New(vfs.Config{StagingDir: t.TempDir()})
	fd := fakedriver.New("acc-hls", "BaiduNetdisk", nil)
	payload := bytes.Repeat([]byte("A1B2C3D4"), 1024) // 8 KiB
	_ = fd.Put(ctx, "/", "demo.mp4", bytes.NewReader(payload), int64(len(payload)), time.Now())

	hdr := make(http.Header)
	hdr.Set("User-Agent", "TestCloudUA/1.0")
	drv := &hlsFakeDriver{
		FakeDriver: fd,
		variants: []driver.VideoStreamVariant{
			{
				Quality:  "1080p",
				Label:    "1080P",
				Format:   "hls",
				Playlist: "#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=1000\n" + cdn.URL + "/nested.m3u8\n",
				BaseURL:  cdn.URL + "/master.m3u8",
				Header:   hdr,
			},
		},
	}
	if err := v.Mount(store.Mount{ID: "m-hls", AccountID: "acc-hls", VFSPath: "/baidu", Profile: vfs.ProfileStream}, drv); err != nil {
		t.Fatal(err)
	}

	srv, err := NewServer(Config{ListenAddr: "127.0.0.1:0", VFS: v, AllowTestRedirectHTTP: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	defer srv.Close(ctx)

	cli := &http.Client{Timeout: 10 * time.Second}

	// 1. 回环 CORS 放行 127.0.0.1，拒绝外部来源
	hlsURL := srv.SignHLSURL("/baidu/demo.mp4", "auto", time.Hour)
	optReq, _ := http.NewRequest(http.MethodOptions, hlsURL, nil)
	optReq.Header.Set("Origin", "http://127.0.0.1:5173")
	optResp, err := cli.Do(optReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = optResp.Body.Close()
	if optResp.StatusCode != http.StatusNoContent || optResp.Header.Get("Access-Control-Allow-Origin") != "http://127.0.0.1:5173" {
		t.Fatalf("回环 CORS 预检异常: status=%d hdr=%v", optResp.StatusCode, optResp.Header)
	}

	// 2. 拉取主 M3U8 -> 嵌套 M3U8 递归改写 -> 分片 Range 透传 Header
	plReq, _ := http.NewRequest(http.MethodGet, hlsURL, nil)
	plReq.Header.Set("Origin", "https://evil.example.com")
	plResp, err := cli.Do(plReq)
	if err != nil {
		t.Fatal(err)
	}
	plBody, _ := io.ReadAll(plResp.Body)
	_ = plResp.Body.Close()
	if plResp.StatusCode != http.StatusOK || plResp.Header.Get("Access-Control-Allow-Origin") != "" {
		t.Fatalf("非回环来源不应授予 CORS: status=%d acao=%q", plResp.StatusCode, plResp.Header.Get("Access-Control-Allow-Origin"))
	}
	var nestedURL string
	for _, ln := range strings.Split(string(plBody), "\n") {
		if strings.HasPrefix(ln, srv.BaseURL()+"/s-hls-seg/") {
			nestedURL = strings.TrimSpace(ln)
			break
		}
	}
	if nestedURL == "" {
		t.Fatalf("未找到改写后的嵌套 M3U8 地址:\n%s", string(plBody))
	}

	nestedResp, err := cli.Get(nestedURL)
	if err != nil {
		t.Fatal(err)
	}
	nestedBody, _ := io.ReadAll(nestedResp.Body)
	_ = nestedResp.Body.Close()
	var segURL string
	for _, ln := range strings.Split(string(nestedBody), "\n") {
		if strings.HasPrefix(ln, srv.BaseURL()+"/s-hls-seg/") {
			segURL = strings.TrimSpace(ln)
			break
		}
	}
	if segURL == "" {
		t.Fatalf("未找到递归改写后的 TS 分片地址:\n%s", string(nestedBody))
	}

	segReq, _ := http.NewRequest(http.MethodGet, segURL, nil)
	segReq.Header.Set("Range", "bytes=0-6")
	segResp, err := cli.Do(segReq)
	if err != nil {
		t.Fatal(err)
	}
	segData, _ := io.ReadAll(segResp.Body)
	_ = segResp.Body.Close()
	if segResp.StatusCode != http.StatusPartialContent || string(segData) != "TS-DATA" || segGotUA != "TestCloudUA/1.0" || segGotRange != "bytes=0-6" {
		t.Fatalf("HLS 分片代理异常: status=%d data=%q ua=%q range=%q", segResp.StatusCode, string(segData), segGotUA, segGotRange)
	}

	// 3. 连续 Range 请求复用 CachedFileReader，ResolveLink 仅触发一次
	proxyStream := srv.SignStreamURL("/baidu/demo.mp4", time.Hour) + "?proxy=1"
	for _, rng := range []string{"bytes=0-15", "bytes=16-31", "bytes=64-127"} {
		r, _ := http.NewRequest(http.MethodGet, proxyStream, nil)
		r.Header.Set("Range", rng)
		resp, doErr := cli.Do(r)
		if doErr != nil {
			t.Fatal(doErr)
		}
		_, _ = io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusPartialContent {
			t.Fatalf("Range %s 期望 206，实际=%d", rng, resp.StatusCode)
		}
	}
	if got := drv.linkCalls.Load(); got != 1 {
		t.Fatalf("连续 Range 读取应复用 CachedFileReader，ResolveLink 期望 1 次，实际=%d", got)
	}

	// 4. FFmpeg 参数构造与非法分片名拦截
	copyArgs := strings.Join(BuildFFmpegRemuxArgs("http://127.0.0.1:8730/in", "/tmp/out", false), " ")
	if !strings.Contains(copyArgs, "-c:v copy") || !strings.Contains(copyArgs, "-c:a aac") {
		t.Fatalf("copy 模式参数错误: %s", copyArgs)
	}
	h264Args := strings.Join(BuildFFmpegRemuxArgs("http://127.0.0.1:8730/in", "/tmp/out", true), " ")
	if !strings.Contains(h264Args, "-c:v libx264") {
		t.Fatalf("h264 模式参数错误: %s", h264Args)
	}
	remuxIdx := srv.SignRemuxURL("/baidu/demo.mp4", "copy", time.Hour)
	badSegURL := strings.Replace(remuxIdx, "/index.m3u8", "/../../etc/passwd", 1)
	badResp, err := cli.Get(badSegURL)
	if err != nil {
		t.Fatal(err)
	}
	_ = badResp.Body.Close()
	if badResp.StatusCode != http.StatusForbidden {
		t.Fatalf("非法 remux 分片名期望 403，实际=%d", badResp.StatusCode)
	}
}

func TestHLSSegmentCacheLookaheadAndMediaActivity(t *testing.T) {
	var seg0Calls, seg1Calls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/play.m3u8":
			w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
			_, _ = w.Write([]byte("#EXTM3U\n#EXTINF:4,\nseg0.ts\n#EXTINF:4,\nseg1.ts\n#EXT-X-ENDLIST\n"))
		case "/seg0.ts":
			seg0Calls.Add(1)
			w.Header().Set("Content-Type", "video/mp2t")
			_, _ = w.Write([]byte("SEGMENT-ZERO-BYTES"))
		case "/seg1.ts":
			seg1Calls.Add(1)
			w.Header().Set("Content-Type", "video/mp2t")
			_, _ = w.Write([]byte("SEGMENT-ONE-BYTES"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer upstream.Close()

	v := vfs.New(vfs.Config{StagingDir: t.TempDir()})
	srv, err := NewServer(Config{
		ListenAddr:            "127.0.0.1:0",
		VFS:                   v,
		AllowTestRedirectHTTP: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	defer srv.Close(context.Background())

	if srv.IsMediaStreamActive() {
		t.Fatalf("expected media stream inactive before any playback")
	}

	rawPlaylist := "#EXTM3U\n#EXTINF:4,\nseg0.ts\n#EXTINF:4,\nseg1.ts\n#EXT-X-ENDLIST\n"
	rewritten := srv.rewriteAndChainPlaylist(rawPlaylist, upstream.URL+"/play.m3u8", nil)
	var segURLs []string
	for _, ln := range strings.Split(rewritten, "\n") {
		if strings.HasPrefix(ln, srv.BaseURL()+"/s-hls-seg/") {
			segURLs = append(segURLs, strings.TrimSpace(ln))
		}
	}
	if len(segURLs) != 2 {
		t.Fatalf("expected 2 rewritten segment URLs, got %d", len(segURLs))
	}

	cli := &http.Client{Timeout: 5 * time.Second}
	// First GET on seg0 -> miss, caches seg0, triggers async prefetch for seg1.
	resp, err := cli.Get(segURLs[0])
	if err != nil {
		t.Fatal(err)
	}
	body0, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if string(body0) != "SEGMENT-ZERO-BYTES" {
		t.Fatalf("unexpected seg0 body: %q", string(body0))
	}
	if !srv.IsMediaStreamActive() {
		t.Fatalf("expected media stream active after HLS segment GET")
	}

	// Second GET on seg0 -> cache hit, upstream still called once.
	resp2, err := cli.Get(segURLs[0])
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.ReadAll(resp2.Body)
	_ = resp2.Body.Close()
	if seg0Calls.Load() != 1 {
		t.Fatalf("expected seg0 upstream fetched once, got %d", seg0Calls.Load())
	}

	// Wait briefly for lookahead prefetch of seg1, then GET seg1 should hit cache.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && seg1Calls.Load() == 0 {
		time.Sleep(15 * time.Millisecond)
	}
	time.Sleep(40 * time.Millisecond)
	resp3, err := cli.Get(segURLs[1])
	if err != nil {
		t.Fatal(err)
	}
	body1, _ := io.ReadAll(resp3.Body)
	_ = resp3.Body.Close()
	if string(body1) != "SEGMENT-ONE-BYTES" || seg1Calls.Load() != 1 {
		t.Fatalf("expected prefetched seg1 hit once, body=%q calls=%d", string(body1), seg1Calls.Load())
	}

	st := srv.HLSCacheStats()
	if st.Hits < 2 || st.Prefetches < 1 || st.UsedBytes <= 0 {
		t.Fatalf("unexpected HLS cache stats: %+v", st)
	}
	freed := srv.ClearHLSCache()
	if freed <= 0 || srv.HLSCacheStats().UsedBytes != 0 {
		t.Fatalf("expected ClearHLSCache to free bytes, freed=%d stats=%+v", freed, srv.HLSCacheStats())
	}
}

func TestHLSSegmentTransientDropRetriesAndInvalidatePooledLinks(t *testing.T) {
	var segHits atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/drop.ts" {
			if segHits.Add(1) == 1 {
				hj, ok := w.(http.Hijacker)
				if ok {
					conn, _, err := hj.Hijack()
					if err == nil {
						_ = conn.Close()
						return
					}
				}
			}
			w.Header().Set("Content-Type", "video/mp2t")
			_, _ = w.Write([]byte("RECOVERED-TS"))
			return
		}
		http.NotFound(w, r)
	}))
	defer upstream.Close()

	v := vfs.New(vfs.Config{StagingDir: t.TempDir()})
	srv, err := NewServer(Config{
		ListenAddr:            "127.0.0.1:0",
		VFS:                   v,
		AllowTestRedirectHTTP: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	defer srv.Close(context.Background())

	srv.hlsState.putPlaylist("/baidu/demo.mp4|auto", "#EXTM3U\n")
	srv.InvalidatePooledLinks()
	if _, ok := srv.hlsState.getPlaylist("/baidu/demo.mp4|auto"); ok {
		t.Fatalf("expected InvalidatePooledLinks to clear cached playlists")
	}

	tok := srv.hlsState.registerSegment(upstream.URL+"/drop.ts", nil)
	cli := &http.Client{Timeout: 5 * time.Second}
	resp, err := cli.Get(srv.BaseURL() + "/s-hls-seg/" + tok)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || string(body) != "RECOVERED-TS" || segHits.Load() != 2 {
		t.Fatalf("expected HLS segment retry recovery, status=%d body=%q hits=%d", resp.StatusCode, string(body), segHits.Load())
	}
	if st := srv.HLSCacheStats(); st.Retries < 1 {
		t.Fatalf("expected HLSCacheStats.Retries >= 1, got %+v", st)
	}
}
