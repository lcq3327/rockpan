package gw

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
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
	listFn    func(ctx context.Context, relPath string) ([]driver.VideoStreamVariant, error)
	linkCalls atomic.Int32
}

func (d *hlsFakeDriver) SupportsVideoStreams() bool { return true }

func (d *hlsFakeDriver) ListVideoStreams(ctx context.Context, relPath string) ([]driver.VideoStreamVariant, error) {
	if d.listFn != nil {
		return d.listFn(ctx, relPath)
	}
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
	rewritten := srv.rewriteAndChainPlaylist(rawPlaylist, upstream.URL+"/play.m3u8", upstream.URL+"/play.m3u8", nil)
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

	tok := srv.hlsState.registerSegment(upstream.URL+"/drop.ts", upstream.URL+"/play.m3u8", nil)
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

func TestHLSProxySSRFBlockingAndSensitiveHeaderIsolation(t *testing.T) {
	ctx := context.Background()

	// 1. 默认关闭 AllowTestRedirectHTTP 时，必须拦截回环、私网、链路本地/云元数据与保留域名（播放列表与分片均拦截）。
	loopbackTarget := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "video/mp2t")
		_, _ = w.Write([]byte("SHOULD-NOT-BE-REACHED"))
	}))
	defer loopbackTarget.Close()

	vStrict := vfs.New(vfs.Config{StagingDir: t.TempDir()})
	fdStrict := fakedriver.New("acc-ssrf", "BaiduNetdisk", nil)
	_ = fdStrict.Put(ctx, "/", "ssrf.mp4", strings.NewReader("video"), 5, time.Now())
	drvStrict := &hlsFakeDriver{
		FakeDriver: fdStrict,
		variants: []driver.VideoStreamVariant{
			{
				Quality: "1080p",
				Format:  "hls",
				URL:     loopbackTarget.URL + "/playlist.m3u8",
			},
		},
	}
	if err := vStrict.Mount(store.Mount{ID: "m-ssrf", AccountID: "acc-ssrf", VFSPath: "/strict", Profile: vfs.ProfileStream}, drvStrict); err != nil {
		t.Fatal(err)
	}
	strictSrv, err := NewServer(Config{ListenAddr: "127.0.0.1:0", VFS: vStrict})
	if err != nil {
		t.Fatal(err)
	}
	if err := strictSrv.Start(); err != nil {
		t.Fatal(err)
	}
	defer strictSrv.Close(ctx)

	cli := &http.Client{Timeout: 5 * time.Second}
	// 1a. 播放列表指向回环地址必须被拦截（403）。
	plURL := strictSrv.SignHLSURL("/strict/ssrf.mp4", "1080p", time.Hour)
	plResp, err := cli.Get(plURL)
	if err != nil {
		t.Fatal(err)
	}
	_ = plResp.Body.Close()
	if plResp.StatusCode != http.StatusForbidden {
		t.Fatalf("默认配置下播放列表拉取回环地址期望 403，实际=%d", plResp.StatusCode)
	}

	// 1b. 分片代理指向回环、私网、云元数据、CGNAT、localhost 均必须返回 403。
	for _, blockedURL := range []string{
		loopbackTarget.URL + "/seg.ts",
		"http://127.0.0.1:8080/seg.ts",
		"http://[::1]:8080/seg.ts",
		"http://localhost:8080/seg.ts",
		"http://10.0.0.1/seg.ts",
		"http://192.168.1.10/seg.ts",
		"http://169.254.169.254/latest/meta-data/",
		"http://100.64.0.1/seg.ts",
		"http://[::ffff:169.254.169.254]/latest/meta-data/",
	} {
		tok := strictSrv.hlsState.registerSegment(blockedURL, blockedURL, nil)
		resp, gErr := cli.Get(strictSrv.BaseURL() + "/s-hls-seg/" + tok)
		if gErr != nil {
			t.Fatalf("请求受禁分片 %q 失败: %v", blockedURL, gErr)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusForbidden {
			t.Fatalf("受禁地址 %q 期望 403，实际=%d", blockedURL, resp.StatusCode)
		}
	}

	// 2. 302 跳转至内网/云元数据地址必须被 CheckRedirect 拦截（403）。
	redirUpstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/to-meta.ts":
			http.Redirect(w, r, "http://169.254.169.254/latest/meta-data/", http.StatusFound)
		case "/to-private.ts":
			http.Redirect(w, r, "http://10.1.2.3/internal.ts", http.StatusFound)
		default:
			http.NotFound(w, r)
		}
	}))
	defer redirUpstream.Close()

	// 3. 跨第三方主机不泄漏 Cookie / Authorization，同源与显式允许后缀保留敏感头。
	var thirdPartyCookie, thirdPartyAuth, thirdPartyUA string
	thirdParty := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		thirdPartyCookie = r.Header.Get("Cookie")
		thirdPartyAuth = r.Header.Get("Authorization")
		thirdPartyUA = r.Header.Get("User-Agent")
		w.Header().Set("Content-Type", "video/mp2t")
		_, _ = w.Write([]byte("THIRD-PARTY-SEG"))
	}))
	defer thirdParty.Close()

	var sameOriginCookie, sameOriginAuth string
	sameOrigin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sameOriginCookie = r.Header.Get("Cookie")
		sameOriginAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "video/mp2t")
		_, _ = w.Write([]byte("SAME-ORIGIN-SEG"))
	}))
	defer sameOrigin.Close()

	vTest := vfs.New(vfs.Config{StagingDir: t.TempDir()})
	testSrv, err := NewServer(Config{
		ListenAddr:            "127.0.0.1:0",
		VFS:                   vTest,
		AllowTestRedirectHTTP: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := testSrv.Start(); err != nil {
		t.Fatal(err)
	}
	defer testSrv.Close(ctx)

	for _, redirPath := range []string{"/to-meta.ts", "/to-private.ts"} {
		tok := testSrv.hlsState.registerSegment(redirUpstream.URL+redirPath, redirUpstream.URL+redirPath, nil)
		resp, gErr := cli.Get(testSrv.BaseURL() + "/s-hls-seg/" + tok)
		if gErr != nil {
			t.Fatalf("请求重定向分片 %s 失败: %v", redirPath, gErr)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusForbidden {
			t.Fatalf("302 跳转内网/元数据 %s 期望 403，实际=%d", redirPath, resp.StatusCode)
		}
	}

	sensitiveHdr := make(http.Header)
	sensitiveHdr.Set("Cookie", "BDUSS=secret_cookie_token")
	sensitiveHdr.Set("Authorization", "Bearer secret_bearer_token")
	sensitiveHdr.Set("Proxy-Authorization", "Basic c2VjcmV0")
	sensitiveHdr.Set("Referer", "https://pan.baidu.com/disk/main?token=secret")
	sensitiveHdr.Set("X-Custom-Secret", "top-secret")
	sensitiveHdr.Set("User-Agent", "RockPanPlayer/1.0")

	m3u8 := "#EXTM3U\n#EXTINF:4,\n" + sameOrigin.URL + "/ok.ts\n#EXTINF:4,\n" + thirdParty.URL + "/leak.ts\n#EXT-X-ENDLIST\n"
	rewritten := testSrv.rewriteAndChainPlaylist(m3u8, sameOrigin.URL+"/master.m3u8", sameOrigin.URL+"/master.m3u8", sensitiveHdr)
	var segURLs []string
	for _, ln := range strings.Split(rewritten, "\n") {
		if strings.HasPrefix(ln, testSrv.BaseURL()+"/s-hls-seg/") {
			segURLs = append(segURLs, strings.TrimSpace(ln))
		}
	}
	if len(segURLs) != 2 {
		t.Fatalf("期望改写出 2 个分片代理 URL，实际=%d", len(segURLs))
	}

	rSame, err := cli.Get(segURLs[0])
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.ReadAll(rSame.Body)
	_ = rSame.Body.Close()
	if sameOriginCookie != "BDUSS=secret_cookie_token" || sameOriginAuth != "Bearer secret_bearer_token" {
		t.Fatalf("同源分片应保留 Cookie/Authorization，实际 cookie=%q auth=%q", sameOriginCookie, sameOriginAuth)
	}

	rThird, err := cli.Get(segURLs[1])
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.ReadAll(rThird.Body)
	_ = rThird.Body.Close()
	if thirdPartyCookie != "" || thirdPartyAuth != "" {
		t.Fatalf("跨第三方主机严禁泄漏 Cookie/Authorization，实际 cookie=%q auth=%q", thirdPartyCookie, thirdPartyAuth)
	}
	if thirdPartyUA != "RockPanPlayer/1.0" {
		t.Fatalf("非敏感 User-Agent 应正常保留，实际=%q", thirdPartyUA)
	}

	// 验证显式允许域名后缀（HTTPS）可保留，但 HTTPS -> HTTP 降级与非白名单第三方域必须剥离敏感头。
	allowedHdr := filterHLSSegmentHeader("https://pan.baidu.com/m.m3u8", "https://d1.baidupcs.com/s.ts", sensitiveHdr, hlsAllowedAuthDomains)
	if allowedHdr.Get("Cookie") == "" || allowedHdr.Get("Authorization") == "" {
		t.Fatalf("显式允许后缀域名（同为 HTTPS）应保留敏感头")
	}
	downgradeHdr := filterHLSSegmentHeader("https://pan.baidu.com/m.m3u8", "http://d1.baidupcs.com/s.ts", sensitiveHdr, hlsAllowedAuthDomains)
	if downgradeHdr.Get("Cookie") != "" || downgradeHdr.Get("Authorization") != "" {
		t.Fatalf("HTTPS 播放列表降级到 HTTP 分片不应携带敏感头")
	}
	evilHdr := filterHLSSegmentHeader("https://pan.baidu.com/m.m3u8", "https://evil.example.com/s.ts", sensitiveHdr, hlsAllowedAuthDomains)
	if evilHdr.Get("Cookie") != "" || evilHdr.Get("Authorization") != "" || evilHdr.Get("Proxy-Authorization") != "" || evilHdr.Get("Referer") != "" || evilHdr.Get("X-Custom-Secret") != "" {
		t.Fatalf("任意第三方域名必须剥离 Cookie/Authorization/Proxy-Authorization/Referer 及自定义敏感头: %+v", evilHdr)
	}
	if evilHdr.Get("User-Agent") != "RockPanPlayer/1.0" {
		t.Fatalf("第三方域名应保留安全播放头 User-Agent，实际=%q", evilHdr.Get("User-Agent"))
	}
}

func TestHLSProxyRedirectTrustBaseAndHeaderLeakPrevention(t *testing.T) {
	ctx := context.Background()

	var (
		mu              sync.Mutex
		thirdPartyCalls = make(map[string]http.Header)
	)
	recordThird := func(path string, hdr http.Header) {
		mu.Lock()
		thirdPartyCalls[path] = hdr.Clone()
		mu.Unlock()
	}
	getThird := func(path string) http.Header {
		mu.Lock()
		defer mu.Unlock()
		return thirdPartyCalls[path]
	}

	thirdParty := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		recordThird(r.URL.Path, r.Header)
		switch r.URL.Path {
		case "/ext/play.m3u8":
			w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
			_, _ = w.Write([]byte("#EXTM3U\n#EXTINF:4,\nrel.ts\n#EXT-X-ENDLIST\n"))
		case "/ext/rel.ts":
			w.Header().Set("Content-Type", "video/mp2t")
			_, _ = w.Write([]byte("EXT-REL-TS"))
		case "/sub/nested.m3u8":
			w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
			_, _ = w.Write([]byte("#EXTM3U\n#EXTINF:4,\nnested_seg.ts\n#EXT-X-ENDLIST\n"))
		case "/sub/nested_seg.ts":
			w.Header().Set("Content-Type", "video/mp2t")
			_, _ = w.Write([]byte("NESTED-TS"))
		case "/direct/seg.ts":
			w.Header().Set("Content-Type", "video/mp2t")
			_, _ = w.Write([]byte("DIRECT-TS"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer thirdParty.Close()

	var trusted *httptest.Server
	trusted = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/master-redir.m3u8":
			// (a) 可信主播放列表 302 跳转到第三方主机
			http.Redirect(w, r, thirdParty.URL+"/ext/play.m3u8", http.StatusFound)
		case "/master-nested.m3u8":
			// (b) 可信主播放列表指向同源嵌套列表，该嵌套列表再 302 到第三方主机
			w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
			_, _ = w.Write([]byte("#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=1000\n" + trusted.URL + "/nested-redir.m3u8\n"))
		case "/nested-redir.m3u8":
			http.Redirect(w, r, thirdParty.URL+"/sub/nested.m3u8", http.StatusFound)
		case "/master-direct-seg.m3u8":
			// (c) 可信主播放列表指向同源分片，该分片直接 302 到第三方主机
			w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
			_, _ = w.Write([]byte("#EXTM3U\n#EXTINF:4,\n" + trusted.URL + "/seg-redir.ts\n#EXT-X-ENDLIST\n"))
		case "/seg-redir.ts":
			http.Redirect(w, r, thirdParty.URL+"/direct/seg.ts", http.StatusFound)
		default:
			http.NotFound(w, r)
		}
	}))
	defer trusted.Close()

	baseHdr := make(http.Header)
	baseHdr.Set("Cookie", "BDUSS=top-secret-cookie")
	baseHdr.Set("Authorization", "Bearer top-secret-token")
	baseHdr.Set("Proxy-Authorization", "Basic c2VjcmV0")
	baseHdr.Set("Referer", trusted.URL+"/disk/main?secret=1")
	baseHdr.Set("X-Private-Token", "should-strip")
	baseHdr.Set("User-Agent", "RockPanHLS/2.0")

	v := vfs.New(vfs.Config{StagingDir: t.TempDir()})
	fd := fakedriver.New("acc-hls-redir", "BaiduNetdisk", nil)
	_ = fd.Put(ctx, "/", "a.mp4", strings.NewReader("v"), 1, time.Now())
	_ = fd.Put(ctx, "/", "b.mp4", strings.NewReader("v"), 1, time.Now())
	_ = fd.Put(ctx, "/", "c.mp4", strings.NewReader("v"), 1, time.Now())
	drv := &hlsFakeDriver{
		FakeDriver: fd,
		variants: []driver.VideoStreamVariant{
			{Quality: "1080p", Format: "hls", URL: trusted.URL + "/master-redir.m3u8", Header: baseHdr},
			{Quality: "720p", Format: "hls", URL: trusted.URL + "/master-nested.m3u8", Header: baseHdr},
			{Quality: "480p", Format: "hls", URL: trusted.URL + "/master-direct-seg.m3u8", Header: baseHdr},
		},
	}
	if err := v.Mount(store.Mount{ID: "m-hls-r", AccountID: "acc-hls-redir", VFSPath: "/hlsr", Profile: vfs.ProfileStream}, drv); err != nil {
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

	cli := &http.Client{Timeout: 5 * time.Second}
	firstSegURL := func(m3u8Body string) string {
		for _, ln := range strings.Split(m3u8Body, "\n") {
			if strings.HasPrefix(ln, srv.BaseURL()+"/s-hls-seg/") {
				return strings.TrimSpace(ln)
			}
		}
		return ""
	}
	assertNoLeak := func(label, path string) {
		t.Helper()
		h := getThird(path)
		if h == nil {
			t.Fatalf("%s: 第三方未收到预期请求 %s", label, path)
		}
		for _, forbidden := range []string{"Cookie", "Authorization", "Proxy-Authorization", "Referer", "X-Private-Token"} {
			if val := h.Get(forbidden); val != "" {
				t.Fatalf("%s (%s): 严禁向第三方泄漏 %s=%q", label, path, forbidden, val)
			}
		}
		if h.Get("User-Agent") != "RockPanHLS/2.0" {
			t.Fatalf("%s (%s): 安全播放头 User-Agent 应保留，实际=%q", label, path, h.Get("User-Agent"))
		}
	}

	// (a) 可信播放列表 302 到第三方后，第三方列表请求及相对分片 rel.ts 均不得携带 Cookie/Authorization/Referer。
	respA, err := cli.Get(srv.SignHLSURL("/hlsr/a.mp4", "1080p", time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	bodyA, _ := io.ReadAll(respA.Body)
	_ = respA.Body.Close()
	if respA.StatusCode != http.StatusOK {
		t.Fatalf("(a) 主播放列表期望 200，实际=%d", respA.StatusCode)
	}
	segA := firstSegURL(string(bodyA))
	if segA == "" {
		t.Fatalf("(a) 未改写出相对分片 URL:\n%s", string(bodyA))
	}
	segAResp, err := cli.Get(segA)
	if err != nil {
		t.Fatal(err)
	}
	segAData, _ := io.ReadAll(segAResp.Body)
	_ = segAResp.Body.Close()
	if segAResp.StatusCode != http.StatusOK || string(segAData) != "EXT-REL-TS" {
		t.Fatalf("(a) 相对分片读取失败: status=%d data=%q", segAResp.StatusCode, string(segAData))
	}
	assertNoLeak("(a) 播放列表 302 目标", "/ext/play.m3u8")
	assertNoLeak("(a) 播放列表 302 后的相对分片", "/ext/rel.ts")

	// (b) 嵌套 .m3u8 302 到第三方，嵌套列表请求及其相对分片 nested_seg.ts 均不得携带敏感头与 Referer。
	respB, err := cli.Get(srv.SignHLSURL("/hlsr/b.mp4", "720p", time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	bodyB, _ := io.ReadAll(respB.Body)
	_ = respB.Body.Close()
	nestedProxyURL := firstSegURL(string(bodyB))
	if nestedProxyURL == "" {
		t.Fatalf("(b) 未找到嵌套 M3U8 代理 URL:\n%s", string(bodyB))
	}
	nestedResp, err := cli.Get(nestedProxyURL)
	if err != nil {
		t.Fatal(err)
	}
	nestedBody, _ := io.ReadAll(nestedResp.Body)
	_ = nestedResp.Body.Close()
	if nestedResp.StatusCode != http.StatusOK {
		t.Fatalf("(b) 嵌套 M3U8 期望 200，实际=%d", nestedResp.StatusCode)
	}
	nestedSegProxyURL := firstSegURL(string(nestedBody))
	if nestedSegProxyURL == "" {
		t.Fatalf("(b) 未找到嵌套相对分片代理 URL:\n%s", string(nestedBody))
	}
	nestedSegResp, err := cli.Get(nestedSegProxyURL)
	if err != nil {
		t.Fatal(err)
	}
	nestedSegData, _ := io.ReadAll(nestedSegResp.Body)
	_ = nestedSegResp.Body.Close()
	if nestedSegResp.StatusCode != http.StatusOK || string(nestedSegData) != "NESTED-TS" {
		t.Fatalf("(b) 嵌套相对分片读取失败: status=%d data=%q", nestedSegResp.StatusCode, string(nestedSegData))
	}
	assertNoLeak("(b) 嵌套 .m3u8 302 目标", "/sub/nested.m3u8")
	assertNoLeak("(b) 嵌套 .m3u8 302 后的相对分片", "/sub/nested_seg.ts")

	// (c) 分片直接 302 到第三方，不得携带 Cookie/Authorization/Referer，保留 Range 与 User-Agent。
	respC, err := cli.Get(srv.SignHLSURL("/hlsr/c.mp4", "480p", time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	bodyC, _ := io.ReadAll(respC.Body)
	_ = respC.Body.Close()
	segC := firstSegURL(string(bodyC))
	if segC == "" {
		t.Fatalf("(c) 未找到分片代理 URL:\n%s", string(bodyC))
	}
	segCReq, _ := http.NewRequest(http.MethodGet, segC, nil)
	segCReq.Header.Set("Range", "bytes=0-3")
	segCResp, err := cli.Do(segCReq)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.ReadAll(segCResp.Body)
	_ = segCResp.Body.Close()
	if segCResp.StatusCode != http.StatusOK {
		t.Fatalf("(c) 分片 302 期望 200，实际=%d", segCResp.StatusCode)
	}
	assertNoLeak("(c) 分片直接 302 目标", "/direct/seg.ts")
	if gotRange := getThird("/direct/seg.ts").Get("Range"); gotRange != "bytes=0-3" {
		t.Fatalf("(c) 分片 302 应保留安全头 Range，实际=%q", gotRange)
	}
}

func TestHLSProxyLazyFetchSSRFGuardAndTrustBaseIsolation(t *testing.T) {
	ctx := context.Background()

	// 1. 严格模式下，LazyFetch 指向内网/回环或 302 跳转至内网/回环均被拦截并返回 403。
	var loopbackHits atomic.Int32
	loopbackSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		loopbackHits.Add(1)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("#EXTM3U\n"))
	}))
	defer loopbackSrv.Close()

	vStrict := vfs.New(vfs.Config{StagingDir: t.TempDir()})
	fdStrict := fakedriver.New("acc-lazy-ssrf", "BaiduNetdisk", nil)
	_ = fdStrict.Put(ctx, "/", "lazy.mp4", strings.NewReader("v"), 1, time.Now())
	drvStrict := &hlsFakeDriver{
		FakeDriver: fdStrict,
		variants: []driver.VideoStreamVariant{
			{
				Quality: "1080p",
				Format:  "hls",
				LazyFetch: func(callCtx context.Context) (string, string, http.Header, error) {
					cli := driver.NewHLSGuardedClient(callCtx, loopbackSrv.Client(), ".baidu.com")
					req, _ := http.NewRequestWithContext(callCtx, http.MethodGet, loopbackSrv.URL+"/api/streaming", nil)
					resp, err := cli.Do(req)
					if err != nil {
						return "", "", nil, err
					}
					defer resp.Body.Close()
					return "#EXTM3U\n", loopbackSrv.URL + "/api/streaming", nil, nil
				},
			},
		},
	}
	if err := vStrict.Mount(store.Mount{ID: "m-lazy-s", AccountID: "acc-lazy-ssrf", VFSPath: "/lazys", Profile: vfs.ProfileStream}, drvStrict); err != nil {
		t.Fatal(err)
	}
	strictSrv, err := NewServer(Config{ListenAddr: "127.0.0.1:0", VFS: vStrict})
	if err != nil {
		t.Fatal(err)
	}
	if err := strictSrv.Start(); err != nil {
		t.Fatal(err)
	}
	defer strictSrv.Close(ctx)

	cli := &http.Client{Timeout: 5 * time.Second}
	resp, err := cli.Get(strictSrv.SignHLSURL("/lazys/lazy.mp4", "1080p", time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden || loopbackHits.Load() != 0 {
		t.Fatalf("严格模式 LazyFetch 访问回环期望 403 且 0 次发包，实际 status=%d hits=%d", resp.StatusCode, loopbackHits.Load())
	}

	// 2. LazyFetch 经 302 跳转第三方后，OnInitialURL 锁定的原始基址不得被最终跳转地址污染。
	var thirdSegHdr http.Header
	thirdCDN := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/cdn/chunk0.ts" {
			thirdSegHdr = r.Header.Clone()
			w.Header().Set("Content-Type", "video/mp2t")
			_, _ = w.Write([]byte("CDN-CHUNK"))
			return
		}
		http.NotFound(w, r)
	}))
	defer thirdCDN.Close()

	vTest := vfs.New(vfs.Config{StagingDir: t.TempDir()})
	fdTest := fakedriver.New("acc-lazy-trust", "BaiduNetdisk", nil)
	_ = fdTest.Put(ctx, "/", "lazy2.mp4", strings.NewReader("v"), 1, time.Now())
	drvTest := &hlsFakeDriver{
		FakeDriver: fdTest,
		variants: []driver.VideoStreamVariant{
			{
				Quality: "1080p",
				Format:  "hls",
				LazyFetch: func(callCtx context.Context) (string, string, http.Header, error) {
					policy := driver.HLSFetchPolicyFromContext(callCtx)
					if policy.OnInitialURL != nil {
						policy.OnInitialURL("https://pan.baidu.com/api/streaming?type=M3U8_AUTO_1080")
					}
					hdr := make(http.Header)
					hdr.Set("Cookie", "BDUSS=secret_lazy_cookie")
					hdr.Set("Referer", "https://pan.baidu.com/disk/main")
					hdr.Set("User-Agent", "BaiduLazyUA/1.0")
					return "#EXTM3U\n#EXTINF:4,\nchunk0.ts\n#EXT-X-ENDLIST\n", thirdCDN.URL + "/cdn/play.m3u8", hdr, nil
				},
			},
		},
	}
	if err := vTest.Mount(store.Mount{ID: "m-lazy-t", AccountID: "acc-lazy-trust", VFSPath: "/lazyt", Profile: vfs.ProfileStream}, drvTest); err != nil {
		t.Fatal(err)
	}
	testSrv, err := NewServer(Config{ListenAddr: "127.0.0.1:0", VFS: vTest, AllowTestRedirectHTTP: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := testSrv.Start(); err != nil {
		t.Fatal(err)
	}
	defer testSrv.Close(ctx)

	plResp, err := cli.Get(testSrv.SignHLSURL("/lazyt/lazy2.mp4", "1080p", time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	plBody, _ := io.ReadAll(plResp.Body)
	_ = plResp.Body.Close()
	if plResp.StatusCode != http.StatusOK {
		t.Fatalf("LazyFetch 播放列表期望 200，实际=%d", plResp.StatusCode)
	}
	var segProxyURL string
	for _, ln := range strings.Split(string(plBody), "\n") {
		if strings.HasPrefix(ln, testSrv.BaseURL()+"/s-hls-seg/") {
			segProxyURL = strings.TrimSpace(ln)
			break
		}
	}
	if segProxyURL == "" {
		t.Fatalf("未改写出 LazyFetch 相对分片代理地址:\n%s", string(plBody))
	}
	segResp, err := cli.Get(segProxyURL)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.ReadAll(segResp.Body)
	_ = segResp.Body.Close()
	if segResp.StatusCode != http.StatusOK || thirdSegHdr == nil {
		t.Fatalf("拉取 LazyFetch 相对分片失败: status=%d", segResp.StatusCode)
	}
	if thirdSegHdr.Get("Cookie") != "" || thirdSegHdr.Get("Referer") != "" {
		t.Fatalf("LazyFetch 重定向到第三方后的相对分片严禁携带 Cookie/Referer: %+v", thirdSegHdr)
	}
	if thirdSegHdr.Get("User-Agent") != "BaiduLazyUA/1.0" {
		t.Fatalf("应保留安全播放头 User-Agent，实际=%q", thirdSegHdr.Get("User-Agent"))
	}
}

func TestHLSProxyInjectsPolicyBeforeResolveVideoStreams(t *testing.T) {
	ctx := context.Background()

	var loopbackHits atomic.Int32
	loopbackSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		loopbackHits.Add(1)
		_, _ = w.Write([]byte(`{"errno":0,"list":[]}`))
	}))
	defer loopbackSrv.Close()

	var policyActiveSeen atomic.Bool
	v := vfs.New(vfs.Config{StagingDir: t.TempDir()})
	fd := fakedriver.New("acc-preflight-ssrf", "BaiduNetdisk", nil)
	_ = fd.Put(ctx, "/", "pre.mp4", strings.NewReader("v"), 1, time.Now())
	drv := &hlsFakeDriver{
		FakeDriver: fd,
		listFn: func(callCtx context.Context, _ string) ([]driver.VideoStreamVariant, error) {
			p := driver.HLSFetchPolicyFromContext(callCtx)
			policyActiveSeen.Store(p.Active)
			cli := driver.NewHLSGuardedClient(callCtx, loopbackSrv.Client(), ".baidu.com")
			req, _ := http.NewRequestWithContext(callCtx, http.MethodGet, loopbackSrv.URL+"/api/list", nil)
			resp, err := cli.Do(req)
			if err != nil {
				return nil, err
			}
			_ = resp.Body.Close()
			return nil, nil
		},
	}
	if err := v.Mount(store.Mount{ID: "m-pre", AccountID: "acc-preflight-ssrf", VFSPath: "/pre", Profile: vfs.ProfileStream}, drv); err != nil {
		t.Fatal(err)
	}
	srv, err := NewServer(Config{ListenAddr: "127.0.0.1:0", VFS: v})
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	defer srv.Close(ctx)

	cli := &http.Client{Timeout: 5 * time.Second}
	resp, err := cli.Get(srv.SignHLSURL("/pre/pre.mp4", "1080p", time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if !policyActiveSeen.Load() {
		t.Fatalf("handleSignedHLSPlaylist 调用 ResolveVideoStreams 前必须已激活 HLSFetchPolicy")
	}
	if resp.StatusCode != http.StatusForbidden || loopbackHits.Load() != 0 {
		t.Fatalf("前置元数据 SSRF 期望返回 403 且 0 次发包，实际 status=%d hits=%d", resp.StatusCode, loopbackHits.Load())
	}
}
