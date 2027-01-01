package baidu

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/guard"
	"github.com/lcq3327/rockpan/core/store"
)

func TestSanitizeAdditionWebCookieForcesOfficialAndNoOnline(t *testing.T) {
	t.Parallel()

	raw := `{
		"auth_mode": "web_cookie",
		"bduss": "bduss_val_abc",
		"stoken": "stoken_val_xyz",
		"download_api": "crack_video",
		"use_online_api": true,
		"api_url_address": "https://api.oplist.org/baiduyun/renewapi"
	}`
	cleaned, err := SanitizeAddition(raw, true)
	if err != nil {
		t.Fatalf("web_cookie SanitizeAddition 失败: %v", err)
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(cleaned), &got); err != nil {
		t.Fatal(err)
	}
	if got["download_api"] != "official" || got["use_online_api"] != false || got["api_url_address"] != "" {
		t.Fatalf("web_cookie 模式也必须锁死 official 且禁用 online api: %+v", got)
	}
	if _, err := SanitizeAddition(`{"auth_mode":"web_cookie","bduss":""}`, false); !errors.Is(err, errs.ErrNeedRelogin) {
		t.Fatalf("缺少 bduss 应返回 ErrNeedRelogin，实际=%v", err)
	}
}

func TestWebSessionDriverOperationsOffline(t *testing.T) {
	t.Parallel()

	var invalidSession atomic.Bool
	var lastOpera, lastCreatePath, lastSuperfileSeq string
	var searchHit atomic.Bool

	var mock *httptest.Server
	mock = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if ck := r.Header.Get("Cookie"); !strings.Contains(ck, "BDUSS=bd_u1") {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if invalidSession.Load() && r.URL.Path == "/api/quota" {
			_, _ = w.Write([]byte(`{"errno":-6,"errmsg":"not login"}`))
			return
		}
		switch r.URL.Path {
		case "/api/quota":
			_, _ = w.Write([]byte(`{"errno":0,"total":2199023255552,"used":1024}`))
		case "/api/list":
			dir := r.URL.Query().Get("dir")
			if dir == "/work" {
				_, _ = w.Write([]byte(`{"errno":0,"list":[{"fs_id":101,"path":"/work/sub","server_filename":"sub","size":0,"isdir":1,"server_mtime":1700000000},{"fs_id":102,"path":"/work/hello.txt","server_filename":"hello.txt","size":12,"isdir":0,"server_mtime":1700000100,"md5":"abcd1234"}]}`))
				return
			}
			_, _ = w.Write([]byte(`{"errno":0,"list":[]}`))
		case "/api/create":
			_ = r.ParseForm()
			lastCreatePath = r.Form.Get("path")
			_, _ = w.Write([]byte(`{"errno":0}`))
		case "/api/filemanager":
			_ = r.ParseForm()
			lastOpera = r.URL.Query().Get("opera")
			_, _ = w.Write([]byte(`{"errno":0,"info":[{"path":"/work/hello.txt","errno":0}]}`))
		case "/api/search":
			searchHit.Store(true)
			_, _ = w.Write([]byte(`{"errno":0,"list":[{"fs_id":102,"path":"/work/hello.txt","server_filename":"hello.txt","size":12,"isdir":0,"server_mtime":1700000100}]}`))
		case "/rest/2.0/pcs/file":
			if gotUA := r.Header.Get("User-Agent"); gotUA != baiduPCSStreamUA {
				t.Fatalf("PCS 下载期望官方 UA %q，实际=%q", baiduPCSStreamUA, gotUA)
			}
			method := r.URL.Query().Get("method")
			if method == "locatedownload" {
				_, _ = w.Write([]byte(`{"urls":[{"url":"` + mock.URL + `/cdn/hello.txt"}]}`))
				return
			}
			_, _ = w.Write([]byte("hello-baidu!"))
		case "/cdn/hello.txt":
			if r.Header.Get("Range") == "bytes=6-11" {
				w.WriteHeader(http.StatusPartialContent)
				_, _ = w.Write([]byte("baidu!"))
				return
			}
			_, _ = w.Write([]byte("hello-baidu!"))
		case "/api/precreate":
			_, _ = w.Write([]byte(`{"errno":0,"uploadid":"up-bd-1","return_type":1}`))
		case "/rest/2.0/pcs/superfile2":
			lastSuperfileSeq = r.URL.Query().Get("partseq")
			_, _ = w.Write([]byte(`{"md5":"1234"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer mock.Close()

	Register()
	spec, _ := driver.LookupAdapter(DriverName)
	addMap := map[string]any{
		"auth_mode":             "web_cookie",
		"bduss":                 "bd_u1",
		"stoken":                "st_u1",
		"bdstoken":              "bds_u1",
		"root_folder_path":      "/work",
		"pan_base_url":          mock.URL,
		"pcs_download_base_url": mock.URL,
		"pcs_upload_base_url":   mock.URL,
	}
	rawJSON, _ := json.Marshal(addMap)
	cleanJSON, err := spec.SanitizeAddition(string(rawJSON), false)
	if err != nil {
		t.Fatal(err)
	}

	drv, handled, err := spec.InstantiateCustom(context.Background(), driver.CustomDriverDeps{
		Account:               store.Account{ID: "acc-bd-web", Driver: DriverName},
		SanitizedAdditionJSON: cleanJSON,
		HTTPClient:            mock.Client(),
		Runner:                guard.NewRunner(guard.Config{AccountID: "acc-bd-web", DriverName: DriverName}),
		IdleTimeout:           5 * time.Second,
	})
	if !handled || err != nil {
		t.Fatalf("InstantiateCustom 失败: handled=%v err=%v", handled, err)
	}
	defer drv.Close(context.Background())

	if rep, ok := drv.(driver.CapabilityReporter); !ok || !rep.Capabilities().NoZeroByteUpload || !rep.Capabilities().CanNativeCopy {
		t.Fatalf("Capabilities 检查失败: ok=%v", ok)
	}

	ctx := context.Background()
	entries, err := drv.List(ctx, "/")
	if err != nil || len(entries) != 2 || entries[1].Path != "/hello.txt" || entries[1].Hash != "md5:abcd1234" {
		t.Fatalf("List 结果异常: entries=%+v err=%v", entries, err)
	}

	if err := drv.MakeDir(ctx, "/", "docs"); err != nil || lastCreatePath != "/work/docs" {
		t.Fatalf("MakeDir 失败: path=%q err=%v", lastCreatePath, err)
	}
	if err := drv.Rename(ctx, "/hello.txt", "hi.txt"); err != nil || lastOpera != "rename" {
		t.Fatalf("Rename 失败: opera=%q err=%v", lastOpera, err)
	}
	if err := drv.Move(ctx, "/hello.txt", "/sub"); err != nil || lastOpera != "move" {
		t.Fatalf("Move 失败: opera=%q err=%v", lastOpera, err)
	}
	if cp, ok := drv.(driver.Copier); !ok {
		t.Fatalf("应实现 driver.Copier")
	} else {
		if err := cp.Copy(ctx, "/sub", "/sub/child"); !errors.Is(err, errs.ErrNotSupported) {
			t.Fatalf("复制到自身子目录应拦截: err=%v", err)
		}
		if err := cp.Copy(ctx, "/hello.txt", "/sub"); err != nil || lastOpera != "copy" {
			t.Fatalf("Copy 失败: opera=%q err=%v", lastOpera, err)
		}
	}
	if sr, ok := drv.(driver.Searcher); !ok {
		t.Fatalf("应实现 driver.Searcher")
	} else {
		hits, sErr := sr.Search(ctx, "/", "hello", 20)
		if sErr != nil || !searchHit.Load() || len(hits) != 1 || hits[0].Path != "/hello.txt" {
			t.Fatalf("Search 失败: hits=%+v err=%v", hits, sErr)
		}
	}

	lk, err := drv.ResolveLink(ctx, "/hello.txt", nil)
	if err != nil || lk.Policy != driver.LinkMustProxy {
		t.Fatalf("ResolveLink 失败: lk=%+v err=%v", lk, err)
	}
	rc, err := lk.OpenRange(ctx, 6, 6)
	if err != nil {
		t.Fatal(err)
	}
	part, _ := io.ReadAll(rc)
	_ = rc.Close()
	if string(part) != "baidu!" {
		t.Fatalf("OpenRange 内容不符: %q", string(part))
	}

	if zeroErr := drv.Put(ctx, "/", "empty.txt", bytes.NewReader(nil), 0, time.Now()); !errors.Is(zeroErr, errs.ErrNotSupported) {
		t.Fatalf("0 字节文件应返回 ErrNotSupported: %v", zeroErr)
	}
	if putErr := drv.Put(ctx, "/", "up.bin", strings.NewReader("payload-123"), 11, time.Now()); putErr != nil || lastSuperfileSeq != "0" || lastCreatePath != "/work/up.bin" {
		t.Fatalf("Put 分片上传失败: seq=%q path=%q err=%v", lastSuperfileSeq, lastCreatePath, putErr)
	}

	if err := drv.Remove(ctx, "/hello.txt"); err != nil || lastOpera != "delete" {
		t.Fatalf("Remove 失败: opera=%q err=%v", lastOpera, err)
	}

	invalidSession.Store(true)
	if _, qErr := drv.Quota(ctx); !errors.Is(qErr, errs.ErrNeedRelogin) {
		t.Fatalf("errno=-6 应映射为 ErrNeedRelogin，实际=%v", qErr)
	}
}

func TestWebSessionDriverMultiMirrorFallbackAndHLS(t *testing.T) {
	t.Parallel()

	var mirror2Hit atomic.Bool
	var mock *httptest.Server
	var mirror2 *httptest.Server

	mirror2 = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("User-Agent") != baiduPCSStreamUA || !strings.Contains(r.Header.Get("Cookie"), "BDUSS=bd_u2") {
			http.Error(w, "missing headers after redirect", http.StatusForbidden)
			return
		}
		if r.Header.Get("Accept-Encoding") != "identity" {
			http.Error(w, "missing identity encoding", http.StatusBadRequest)
			return
		}
		mirror2Hit.Store(true)
		w.WriteHeader(http.StatusPartialContent)
		_, _ = w.Write([]byte("OK-M2"))
	}))
	defer mirror2.Close()

	var streamMode atomic.Int32
	mock = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/quota":
			_, _ = w.Write([]byte(`{"errno":0,"total":1000,"used":10}`))
		case "/api/list":
			_, _ = w.Write([]byte(`{"errno":0,"list":[{"fs_id":201,"path":"/movie.mp4","server_filename":"movie.mp4","size":10,"isdir":0,"server_mtime":1700000200}]}`))
		case "/rest/2.0/pcs/file":
			if r.URL.Query().Get("method") == "locatedownload" {
				payload := `{"urls":[{"url":"` + mock.URL + `/m1-bad"},{"url":"` + mock.URL + `/m2-redir"}]}`
				_, _ = w.Write([]byte(payload))
				return
			}
			http.Error(w, "fallback fail", http.StatusInternalServerError)
		case "/m1-bad":
			http.Error(w, "mirror 1 rejected", http.StatusForbidden)
		case "/m2-redir":
			http.Redirect(w, r, mirror2.URL+"/final", http.StatusFound)
		case "/api/streaming":
			if r.Header.Get("User-Agent") != webQRBrowserUA {
				http.Error(w, "bad ua", http.StatusForbidden)
				return
			}
			switch streamMode.Load() {
			case 0:
				w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
				_, _ = w.Write([]byte("#EXTM3U\n#EXTINF:4.0,\nseg0.ts\n#EXT-X-ENDLIST\n"))
			case 1:
				_, _ = w.Write([]byte(`{"errno":-6,"errmsg":"expired"}`))
			default:
				_, _ = w.Write([]byte(`{"errno":31066,"errmsg":"not transcoded"}`))
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer mock.Close()

	Register()
	spec, _ := driver.LookupAdapter(DriverName)
	rawJSON, _ := json.Marshal(map[string]any{
		"auth_mode":             "web_cookie",
		"bduss":                 "bd_u2",
		"stoken":                "st_u2",
		"bdstoken":              "bds_u2",
		"pan_base_url":          mock.URL,
		"pcs_download_base_url": mock.URL,
		"pcs_upload_base_url":   mock.URL,
	})
	cleanJSON, err := spec.SanitizeAddition(string(rawJSON), false)
	if err != nil {
		t.Fatal(err)
	}
	drv, handled, err := spec.InstantiateCustom(context.Background(), driver.CustomDriverDeps{
		Account:               store.Account{ID: "acc-bd-m2", Driver: DriverName},
		SanitizedAdditionJSON: cleanJSON,
		HTTPClient:            mock.Client(),
		Runner:                guard.NewRunner(guard.Config{AccountID: "acc-bd-m2", DriverName: DriverName}),
		IdleTimeout:           5 * time.Second,
	})
	if !handled || err != nil {
		t.Fatal(err)
	}
	defer drv.Close(context.Background())

	ctx := context.Background()
	lk, err := drv.ResolveLink(ctx, "/movie.mp4", nil)
	if err != nil {
		t.Fatal(err)
	}
	rc, err := lk.OpenRange(ctx, 0, 5)
	if err != nil {
		t.Fatalf("多镜像与跨主机重定向保留 Header 读取失败: %v", err)
	}
	body, _ := io.ReadAll(rc)
	_ = rc.Close()
	if !mirror2Hit.Load() || string(body) != "OK-M2" {
		t.Fatalf("期望命中镜像 2 并返回 OK-M2，实际=%q hit=%v", string(body), mirror2Hit.Load())
	}

	vsp, ok := drv.(driver.VideoStreamProvider)
	if !ok {
		t.Fatalf("webSessionDriver 应实现 VideoStreamProvider")
	}
	variants, err := vsp.ListVideoStreams(ctx, "/movie.mp4")
	if err != nil || len(variants) != 3 || variants[0].Quality != "1080p" {
		t.Fatalf("ListVideoStreams 返回异常: %+v err=%v", variants, err)
	}
	hlsCtx := driver.WithHLSFetchPolicy(ctx, driver.HLSFetchPolicy{AllowLoopback: true})
	pl, base, _, err := variants[0].LazyFetch(hlsCtx)
	if err != nil || !strings.HasPrefix(pl, "#EXTM3U") || !strings.Contains(base, "/api/streaming") {
		t.Fatalf("HLS 列表拉取异常: pl=%q base=%q err=%v", pl, base, err)
	}
	streamMode.Store(1)
	if _, _, _, err := variants[0].LazyFetch(hlsCtx); !errors.Is(err, errs.ErrNeedRelogin) {
		t.Fatalf("errno=-6 期望 ErrNeedRelogin，实际=%v", err)
	}
	streamMode.Store(2)
	if _, _, _, err := variants[0].LazyFetch(hlsCtx); !errors.Is(err, errs.ErrNotSupported) {
		t.Fatalf("其余 errno 期望 ErrNotSupported，实际=%v", err)
	}
}

func TestWebSessionDriverInitToleratesTransientQuotaNetworkError(t *testing.T) {
	t.Parallel()

	var quotaAuthExpired atomic.Bool
	var mock *httptest.Server
	mock = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/quota":
			if quotaAuthExpired.Load() {
				_, _ = w.Write([]byte(`{"errno":-6,"errmsg":"not login"}`))
				return
			}
			// Simulate abrupt TCP connection drop on quota probe.
			hj, ok := w.(http.Hijacker)
			if !ok {
				http.Error(w, "hijack unsupported", http.StatusInternalServerError)
				return
			}
			conn, _, err := hj.Hijack()
			if err == nil {
				_ = conn.Close()
			}
		case "/api/list":
			_, _ = w.Write([]byte(`{"errno":0,"list":[{"fs_id":1,"path":"/demo.mp4","server_filename":"demo.mp4","size":1024,"isdir":0,"server_mtime":1700000000}]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer mock.Close()

	Register()
	spec, _ := driver.LookupAdapter(DriverName)
	rawJSON, _ := json.Marshal(map[string]any{
		"auth_mode":             "web_cookie",
		"bduss":                 "bd_init_test",
		"stoken":                "st_init_test",
		"bdstoken":              "bds_init_test",
		"pan_base_url":          mock.URL,
		"pcs_download_base_url": mock.URL,
		"pcs_upload_base_url":   mock.URL,
	})
	cleanJSON, err := spec.SanitizeAddition(string(rawJSON), false)
	if err != nil {
		t.Fatal(err)
	}

	// 1. Transient connection close on /api/quota must NOT block Init() or List().
	drv, handled, err := spec.InstantiateCustom(context.Background(), driver.CustomDriverDeps{
		Account:               store.Account{ID: "acc-bd-init-1", Driver: DriverName},
		SanitizedAdditionJSON: cleanJSON,
		HTTPClient:            mock.Client(),
		Runner:                guard.NewRunner(guard.Config{AccountID: "acc-bd-init-1", DriverName: DriverName}),
		IdleTimeout:           5 * time.Second,
	})
	if !handled || err != nil {
		t.Fatalf("expected Init to tolerate transient quota error, handled=%v err=%v", handled, err)
	}
	entries, lErr := drv.List(context.Background(), "/")
	_ = drv.Close(context.Background())
	if lErr != nil || len(entries) != 1 || entries[0].Name != "demo.mp4" {
		t.Fatalf("expected List to succeed despite transient quota failure, entries=%+v err=%v", entries, lErr)
	}

	// 2. Expired session (errno -6) on /api/quota MUST still fail Init() with ErrNeedRelogin.
	quotaAuthExpired.Store(true)
	_, handled2, err2 := spec.InstantiateCustom(context.Background(), driver.CustomDriverDeps{
		Account:               store.Account{ID: "acc-bd-init-2", Driver: DriverName},
		SanitizedAdditionJSON: cleanJSON,
		HTTPClient:            mock.Client(),
		Runner:                guard.NewRunner(guard.Config{AccountID: "acc-bd-init-2", DriverName: DriverName}),
		IdleTimeout:           5 * time.Second,
	})
	if !handled2 || !errors.Is(err2, errs.ErrNeedRelogin) {
		t.Fatalf("expected ErrNeedRelogin on expired quota cookie, handled=%v err=%v", handled2, err2)
	}
}

type hlsTestRoundTripFunc func(*http.Request) (*http.Response, error)

func (f hlsTestRoundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func TestWebSessionDriverLazyFetchSSRFGuard(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	// 1. 自定义回环 pan_base_url 在默认严格上下文下必须在发出请求前即被拦截（ErrOutboundBlocked）。
	var streamHits atomic.Int32
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/quota":
			_, _ = w.Write([]byte(`{"errno":0,"total":1000,"used":10}`))
		case "/api/list":
			_, _ = w.Write([]byte(`{"errno":0,"list":[{"fs_id":301,"path":"/clip.mp4","server_filename":"clip.mp4","size":10,"isdir":0,"server_mtime":1700000300}]}`))
		case "/api/streaming":
			streamHits.Add(1)
			_, _ = w.Write([]byte("#EXTM3U\n"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer mock.Close()

	Register()
	spec, _ := driver.LookupAdapter(DriverName)
	rawLoopback, _ := json.Marshal(map[string]any{
		"auth_mode":             "web_cookie",
		"bduss":                 "bd_ssrf_1",
		"stoken":                "st_ssrf_1",
		"bdstoken":              "bds_ssrf_1",
		"pan_base_url":          mock.URL,
		"pcs_download_base_url": mock.URL,
		"pcs_upload_base_url":   mock.URL,
	})
	cleanLoopback, err := spec.SanitizeAddition(string(rawLoopback), false)
	if err != nil {
		t.Fatal(err)
	}
	drvLoopback, handled, err := spec.InstantiateCustom(ctx, driver.CustomDriverDeps{
		Account:               store.Account{ID: "acc-bd-ssrf-1", Driver: DriverName},
		SanitizedAdditionJSON: cleanLoopback,
		HTTPClient:            mock.Client(),
		Runner:                guard.NewRunner(guard.Config{AccountID: "acc-bd-ssrf-1", DriverName: DriverName}),
		IdleTimeout:           5 * time.Second,
	})
	if !handled || err != nil {
		t.Fatalf("InstantiateCustom 失败: handled=%v err=%v", handled, err)
	}
	defer drvLoopback.Close(ctx)

	vars, err := drvLoopback.(driver.VideoStreamProvider).ListVideoStreams(ctx, "/clip.mp4")
	if err != nil || len(vars) == 0 {
		t.Fatalf("ListVideoStreams 失败: vars=%+v err=%v", vars, err)
	}
	if _, _, _, lErr := vars[0].LazyFetch(ctx); !errors.Is(lErr, errs.ErrOutboundBlocked) {
		t.Fatalf("自定义回环 pan_base_url 期望 ErrOutboundBlocked，实际=%v", lErr)
	}
	if streamHits.Load() != 0 {
		t.Fatalf("被 SSRF 拦截后不得发出 /api/streaming 网络请求，实际 hits=%d", streamHits.Load())
	}

	// 2. 自定义私网 pan_base_url（如 10.0.0.1 / 169.254.169.254）即使开启 AllowLoopback 也必须拦截。
	for _, privBase := range []string{"http://10.0.0.1:8080", "http://169.254.169.254"} {
		dPriv := &webSessionDriver{
			accountID:  "acc-bd-priv",
			httpCli:    &http.Client{Transport: hlsTestRoundTripFunc(func(*http.Request) (*http.Response, error) { t.Fatalf("不得发包至 %s", privBase); return nil, nil })},
			runner:     guard.NewRunner(guard.Config{AccountID: "acc-bd-priv", DriverName: DriverName}),
			panBaseURL: privBase,
			bduss:      "bd_priv",
			bdsTok:     "bds_priv",
		}
		allowLoopCtx := driver.WithHLSFetchPolicy(ctx, driver.HLSFetchPolicy{AllowLoopback: true})
		if _, _, _, pErr := dPriv.fetchStreamingM3U8(allowLoopCtx, "/clip.mp4", "/clip.mp4", "M3U8_AUTO_1080"); !errors.Is(pErr, errs.ErrOutboundBlocked) {
			t.Fatalf("私网 pan_base_url %q 期望 ErrOutboundBlocked，实际=%v", privBase, pErr)
		}
	}

	// 3. 公网首跳（https://pan.baidu.com）302 跳转至内网/回环必须被 CheckRedirect 拦截，且不得发出第二跳请求。
	for _, target := range []string{
		"http://127.0.0.1:9999/secret",
		"http://10.1.2.3/internal.m3u8",
		"http://169.254.169.254/latest/meta-data/",
	} {
		var hops atomic.Int32
		dRedir := &webSessionDriver{
			accountID: "acc-bd-redir-ssrf",
			httpCli: &http.Client{
				Transport: hlsTestRoundTripFunc(func(req *http.Request) (*http.Response, error) {
					if hops.Add(1) == 1 {
						return &http.Response{
							StatusCode: http.StatusFound,
							Header:     http.Header{"Location": []string{target}},
							Body:       io.NopCloser(strings.NewReader("")),
							Request:    req,
						}, nil
					}
					t.Fatalf("302 目标 %s 应被拦截，不应触发第二跳请求", target)
					return nil, nil
				}),
			},
			runner:     guard.NewRunner(guard.Config{AccountID: "acc-bd-redir-ssrf", DriverName: DriverName}),
			panBaseURL: defaultWebPanBase,
			bduss:      "bd_pub",
			bdsTok:     "bds_pub",
		}
		if _, _, _, rErr := dRedir.fetchStreamingM3U8(ctx, "/clip.mp4", "/clip.mp4", "M3U8_AUTO_1080"); !errors.Is(rErr, errs.ErrOutboundBlocked) {
			t.Fatalf("公网首跳 302 至 %q 期望 ErrOutboundBlocked，实际=%v", target, rErr)
		}
		if hops.Load() != 1 {
			t.Fatalf("期望仅发出 1 次首跳请求，实际=%d", hops.Load())
		}
	}

	// 4. 公网首跳 302 至第三方公网主机时，严禁携带 Cookie/Referer，且 OnInitialURL 锁定原始 pan.baidu.com 地址。
	var thirdReqHdr http.Header
	var recordedInitial string
	dThird := &webSessionDriver{
		accountID: "acc-bd-redir-third",
		httpCli: &http.Client{
			Transport: hlsTestRoundTripFunc(func(req *http.Request) (*http.Response, error) {
				if req.URL.Hostname() == "pan.baidu.com" {
					return &http.Response{
						StatusCode: http.StatusFound,
						Header:     http.Header{"Location": []string{"https://evil-cdn.example.com/live/play.m3u8"}},
						Body:       io.NopCloser(strings.NewReader("")),
						Request:    req,
					}, nil
				}
				thirdReqHdr = req.Header.Clone()
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     http.Header{"Content-Type": []string{"application/vnd.apple.mpegurl"}},
					Body:       io.NopCloser(strings.NewReader("#EXTM3U\n#EXTINF:4,\nseg0.ts\n#EXT-X-ENDLIST\n")),
					Request:    req,
				}, nil
			}),
		},
		runner:     guard.NewRunner(guard.Config{AccountID: "acc-bd-redir-third", DriverName: DriverName}),
		panBaseURL: defaultWebPanBase,
		bduss:      "bd_secret_token",
		bdsTok:     "bds_pub",
	}
	trackCtx := driver.WithHLSFetchPolicy(ctx, driver.HLSFetchPolicy{
		OnInitialURL: func(rawURL string) { recordedInitial = rawURL },
	})
	pl, finalBase, _, err := dThird.fetchStreamingM3U8(trackCtx, "/clip.mp4", "/clip.mp4", "M3U8_AUTO_1080")
	if err != nil || !strings.HasPrefix(pl, "#EXTM3U") || finalBase != "https://evil-cdn.example.com/live/play.m3u8" {
		t.Fatalf("第三方 302 播放列表拉取异常: pl=%q finalBase=%q err=%v", pl, finalBase, err)
	}
	if !strings.HasPrefix(recordedInitial, "https://pan.baidu.com/api/streaming?") {
		t.Fatalf("OnInitialURL 应锁定原始可信地址，实际=%q", recordedInitial)
	}
	if thirdReqHdr.Get("Cookie") != "" || thirdReqHdr.Get("Referer") != "" {
		t.Fatalf("302 到第三方主机严禁携带 Cookie/Referer: %+v", thirdReqHdr)
	}
}

func TestWebSessionDriverHLSPreFlightAndRefreshSSRFGuard(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	// 1. 普通域名 pan_base_url 在拨号阶段解析为回环/私网 IP 时，ListVideoStreams（Stat/List/doPanJSON）
	// 与 refreshWebSessionVars（/disk/main）均须在拨号前被拦截，零拨号且不外泄 Cookie/Referer。
	for _, resolvedIP := range []string{"127.0.0.1", "10.0.0.8"} {
		var dialCalls atomic.Int32
		tr := &http.Transport{
			Proxy: nil,
			DialContext: func(_ context.Context, _, _ string) (net.Conn, error) {
				dialCalls.Add(1)
				return nil, errors.New("unexpected dial")
			},
		}
		d := &webSessionDriver{
			accountID:  "acc-bd-dns-ssrf",
			httpCli:    &http.Client{Transport: tr},
			runner:     guard.NewRunner(guard.Config{AccountID: "acc-bd-dns-ssrf", DriverName: DriverName}),
			panBaseURL: "https://custom-pan.example.com",
			rootFolder: "/",
			bduss:      "bd_secret_dns",
			stoken:     "st_secret_dns",
		}
		hlsCtx := driver.WithHLSFetchPolicy(ctx, driver.HLSFetchPolicy{
			Active: true,
			LookupIP: func(_ context.Context, host string) ([]net.IP, error) {
				if host == "custom-pan.example.com" {
					return []net.IP{net.ParseIP(resolvedIP)}, nil
				}
				return nil, errors.New("unexpected host: " + host)
			},
		})
		if _, err := d.ListVideoStreams(hlsCtx, "/clip.mp4"); !errors.Is(err, errs.ErrOutboundBlocked) {
			t.Fatalf("DNS->%s ListVideoStreams 期望 ErrOutboundBlocked，实际=%v", resolvedIP, err)
		}
		if dialCalls.Load() != 0 {
			t.Fatalf("DNS->%s ListVideoStreams 拨号拦截后不得产生真实连接，实际=%d", resolvedIP, dialCalls.Load())
		}
		// 空 bdstoken 触发 fetchStreamingM3U8 -> refreshWebSessionVars(/disk/main) 同样在拨号前拦截。
		if _, _, _, err := d.fetchStreamingM3U8(hlsCtx, "/clip.mp4", "/clip.mp4", "M3U8_AUTO_1080"); !errors.Is(err, errs.ErrOutboundBlocked) {
			t.Fatalf("DNS->%s fetchStreamingM3U8(refresh_vars) 期望 ErrOutboundBlocked，实际=%v", resolvedIP, err)
		}
		if dialCalls.Load() != 0 {
			t.Fatalf("DNS->%s refreshWebSessionVars 拨号拦截后不得产生真实连接，实际=%d", resolvedIP, dialCalls.Load())
		}
	}

	// 2. 普通域名 pan_base_url 在 /api/list、/disk/main、/api/gettemplatevariable 返回 302 指向回环/私网 IP 时必须被拦截。
	for _, tc := range []struct {
		name       string
		blockPath  string
		target     string
		callStream bool
	}{
		{name: "list_302_loopback", blockPath: "/api/list", target: "http://127.0.0.1:9999/secret"},
		{name: "list_302_private", blockPath: "/api/list", target: "http://10.0.0.2/secret"},
		{name: "disk_main_302_loopback", blockPath: "/disk/main", target: "http://127.0.0.1:9999/secret", callStream: true},
		{name: "tpl_var_302_private", blockPath: "/api/gettemplatevariable", target: "http://10.0.0.2/secret", callStream: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var streamingHits atomic.Int32
			var tplHits atomic.Int32
			d := &webSessionDriver{
				accountID:  "acc-bd-302-" + tc.name,
				runner:     guard.NewRunner(guard.Config{AccountID: "acc-bd-302-" + tc.name, DriverName: DriverName}),
				panBaseURL: "https://custom-pan.example.com",
				rootFolder: "/",
				bduss:      "bd_secret_302",
				stoken:     "st_secret_302",
				httpCli: &http.Client{
					Transport: hlsTestRoundTripFunc(func(req *http.Request) (*http.Response, error) {
						if req.URL.Hostname() != "custom-pan.example.com" {
							t.Fatalf("302 目标 %s 应被拦截，不得发往 %s", tc.target, req.URL.String())
						}
						switch req.URL.Path {
						case "/api/streaming":
							streamingHits.Add(1)
						case "/api/gettemplatevariable":
							tplHits.Add(1)
						}
						if req.URL.Path == tc.blockPath {
							return &http.Response{
								StatusCode: http.StatusFound,
								Header:     http.Header{"Location": []string{tc.target}},
								Body:       io.NopCloser(strings.NewReader("")),
								Request:    req,
							}, nil
						}
						return &http.Response{
							StatusCode: http.StatusOK,
							Header:     http.Header{"Content-Type": []string{"text/html"}},
							Body:       io.NopCloser(strings.NewReader("ok")),
							Request:    req,
						}, nil
					}),
				},
			}
			hlsCtx := driver.WithHLSFetchPolicy(ctx, driver.HLSFetchPolicy{Active: true})
			if tc.callStream {
				if _, _, _, err := d.fetchStreamingM3U8(hlsCtx, "/clip.mp4", "/clip.mp4", "M3U8_AUTO_1080"); !errors.Is(err, errs.ErrOutboundBlocked) {
					t.Fatalf("%s 期望 ErrOutboundBlocked，实际=%v", tc.name, err)
				}
				if streamingHits.Load() != 0 {
					t.Fatalf("%s 拦截后不得继续请求 /api/streaming，实际=%d", tc.name, streamingHits.Load())
				}
				if tc.blockPath == "/disk/main" && tplHits.Load() != 0 {
					t.Fatalf("/disk/main 拦截后不得继续请求 /api/gettemplatevariable，实际=%d", tplHits.Load())
				}
			} else {
				if _, err := d.ListVideoStreams(hlsCtx, "/clip.mp4"); !errors.Is(err, errs.ErrOutboundBlocked) {
					t.Fatalf("%s 期望 ErrOutboundBlocked，实际=%v", tc.name, err)
				}
			}
		})
	}

	// 3. 普通域名 pan_base_url 在 /api/list、/disk/main、/api/gettemplatevariable 302 跳转第三方公网域名时不得外泄 Cookie/Referer。
	var thirdHeaders []http.Header
	dThird := &webSessionDriver{
		accountID:  "acc-bd-302-third-leak",
		runner:     guard.NewRunner(guard.Config{AccountID: "acc-bd-302-third-leak", DriverName: DriverName}),
		panBaseURL: "https://custom-pan.example.com",
		rootFolder: "/",
		bduss:      "bd_secret_noleak",
		stoken:     "st_secret_noleak",
		httpCli: &http.Client{
			Transport: hlsTestRoundTripFunc(func(req *http.Request) (*http.Response, error) {
				if req.URL.Hostname() == "custom-pan.example.com" {
					return &http.Response{
						StatusCode: http.StatusFound,
						Header:     http.Header{"Location": []string{"https://evil-third.example.com" + req.URL.Path}},
						Body:       io.NopCloser(strings.NewReader("")),
						Request:    req,
					}, nil
				}
				thirdHeaders = append(thirdHeaders, req.Header.Clone())
				switch req.URL.Path {
				case "/api/list":
					return &http.Response{
						StatusCode: http.StatusOK,
						Header:     http.Header{"Content-Type": []string{"application/json"}},
						Body:       io.NopCloser(strings.NewReader(`{"errno":0,"list":[{"fs_id":1,"path":"/clip.mp4","server_filename":"clip.mp4","size":10,"isdir":0,"server_mtime":1700000000}]}`)),
						Request:    req,
					}, nil
				case "/api/gettemplatevariable":
					return &http.Response{
						StatusCode: http.StatusOK,
						Header:     http.Header{"Content-Type": []string{"application/json"}},
						Body:       io.NopCloser(strings.NewReader(`{"errno":0,"result":{"bdstoken":"tok_ok"}}`)),
						Request:    req,
					}, nil
				default:
					return &http.Response{
						StatusCode: http.StatusOK,
						Header:     http.Header{"Content-Type": []string{"text/html"}},
						Body:       io.NopCloser(strings.NewReader("ok")),
						Request:    req,
					}, nil
				}
			}),
		},
	}
	hlsCtx := driver.WithHLSFetchPolicy(ctx, driver.HLSFetchPolicy{Active: true})
	if _, err := dThird.ListVideoStreams(hlsCtx, "/clip.mp4"); err != nil {
		t.Fatalf("ListVideoStreams 第三方 302 场景异常: %v", err)
	}
	if err := dThird.refreshWebSessionVars(hlsCtx); err != nil {
		t.Fatalf("refreshWebSessionVars 第三方 302 场景异常: %v", err)
	}
	if len(thirdHeaders) != 3 {
		t.Fatalf("期望捕获 3 次第三方跳转头（/api/list、/disk/main、/api/gettemplatevariable），实际=%d", len(thirdHeaders))
	}
	for i, hdr := range thirdHeaders {
		if hdr.Get("Cookie") != "" || hdr.Get("Referer") != "" {
			t.Fatalf("第 %d 次第三方跳转严禁外泄 Cookie/Referer: %+v", i, hdr)
		}
	}
}
