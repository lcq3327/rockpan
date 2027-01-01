package driver

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/OpenListTeam/OpenList/v4/rockpanfacade"
	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/guard"
)

type hlsRoundTripFunc func(*http.Request) (*http.Response, error)

func (f hlsRoundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func TestManagedDriverFetchBaiduOAuthM3U8SSRFAndTrustBase(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	// 1. OAuth 流媒体首跳 302 到回环/私网/云元数据必须被 CheckRedirect 拦截且不触发第二跳。
	for _, target := range []string{
		"http://127.0.0.1:8080/internal",
		"http://10.0.0.2/internal.m3u8",
		"http://169.254.169.254/latest/meta-data/",
	} {
		var hops atomic.Int32
		d := &managedDriver{
			drvName: "BaiduNetdisk",
			httpCli: &http.Client{
				Transport: hlsRoundTripFunc(func(req *http.Request) (*http.Response, error) {
					if hops.Add(1) == 1 {
						return &http.Response{
							StatusCode: http.StatusFound,
							Header:     http.Header{"Location": []string{target}},
							Body:       io.NopCloser(strings.NewReader("")),
							Request:    req,
						}, nil
					}
					t.Fatalf("OAuth 302 目标 %s 应被拦截，不应触发第二跳", target)
					return nil, nil
				}),
			},
			runner: guard.NewRunner(guard.Config{AccountID: "acc-bd-oauth-ssrf", DriverName: "BaiduNetdisk"}),
		}
		if _, _, _, err := d.fetchBaiduOAuthM3U8(ctx, "/movie.mp4", "/movie.mp4", "tok_test", "M3U8_AUTO_1080"); !errors.Is(err, errs.ErrOutboundBlocked) {
			t.Fatalf("OAuth 首跳 302 到 %q 期望 ErrOutboundBlocked，实际=%v", target, err)
		}
		if hops.Load() != 1 {
			t.Fatalf("期望仅发出 1 次首跳，实际=%d", hops.Load())
		}
	}

	// 2. OAuth 首跳 302 至第三方公网地址时，OnInitialURL 锁定原始 pan.baidu.com 地址，且不携带 Referer。
	var recordedInitial string
	var thirdHdr http.Header
	dOK := &managedDriver{
		drvName: "BaiduNetdisk",
		httpCli: &http.Client{
			Transport: hlsRoundTripFunc(func(req *http.Request) (*http.Response, error) {
				if req.URL.Hostname() == "pan.baidu.com" {
					return &http.Response{
						StatusCode: http.StatusFound,
						Header:     http.Header{"Location": []string{"https://third.example.com/hls/v.m3u8"}},
						Body:       io.NopCloser(strings.NewReader("")),
						Request:    req,
					}, nil
				}
				thirdHdr = req.Header.Clone()
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     http.Header{"Content-Type": []string{"application/vnd.apple.mpegurl"}},
					Body:       io.NopCloser(strings.NewReader("#EXTM3U\n#EXTINF:4,\ns0.ts\n#EXT-X-ENDLIST\n")),
					Request:    req,
				}, nil
			}),
		},
		runner: guard.NewRunner(guard.Config{AccountID: "acc-bd-oauth-ok", DriverName: "BaiduNetdisk"}),
	}
	trackCtx := WithHLSFetchPolicy(ctx, HLSFetchPolicy{
		OnInitialURL: func(rawURL string) { recordedInitial = rawURL },
	})
	pl, finalBase, _, err := dOK.fetchBaiduOAuthM3U8(trackCtx, "/movie.mp4", "/movie.mp4", "tok_secret", "M3U8_AUTO_1080")
	if err != nil || !strings.HasPrefix(pl, "#EXTM3U") || finalBase != "https://third.example.com/hls/v.m3u8" {
		t.Fatalf("OAuth 播放列表拉取异常: pl=%q finalBase=%q err=%v", pl, finalBase, err)
	}
	if !strings.HasPrefix(recordedInitial, "https://pan.baidu.com/rest/2.0/xpan/file?") {
		t.Fatalf("OnInitialURL 应记录原始 pan.baidu.com 地址，实际=%q", recordedInitial)
	}
	if thirdHdr.Get("Referer") != "" || thirdHdr.Get("Cookie") != "" || thirdHdr.Get("Authorization") != "" {
		t.Fatalf("OAuth 302 至第三方严禁携带 Referer/Cookie/Authorization: %+v", thirdHdr)
	}
}

func TestPolicyTransportHLSActivePolicyGuard(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	var dialCalls atomic.Int32
	baseDirect := &http.Transport{
		Proxy: nil,
		DialContext: func(_ context.Context, _, _ string) (net.Conn, error) {
			dialCalls.Add(1)
			return nil, errors.New("sentinel dial reached")
		},
	}
	pt := NewPolicyTransport(baseDirect)

	// 1. 激活 HLS 策略时，普通域名解析为回环/私网 IP 须在拨号阶段被拦截（覆盖 OAuth ListVideoStreams 前置调用）。
	hlsCtx := WithHLSFetchPolicy(ctx, HLSFetchPolicy{
		Active: true,
		LookupIP: func(_ context.Context, _ string) ([]net.IP, error) {
			return []net.IP{net.ParseIP("10.0.0.5")}, nil
		},
	})
	req, _ := http.NewRequestWithContext(hlsCtx, http.MethodGet, "https://custom-oauth.example.com/rest/2.0/xpan/file", nil)
	if _, err := pt.RoundTrip(req); !errors.Is(err, errs.ErrOutboundBlocked) {
		t.Fatalf("激活 HLS 策略时私网 DNS 期望 ErrOutboundBlocked，实际=%v", err)
	}
	if dialCalls.Load() != 0 {
		t.Fatalf("拨号守卫拦截后不得触发底层拨号，实际=%d", dialCalls.Load())
	}

	// 2. 普通非 HLS 上下文不受 HLS 策略影响，应正常走直连拨号。
	normalReq, _ := http.NewRequestWithContext(ctx, http.MethodGet, "http://127.0.0.1:1/normal", nil)
	_, normalErr := pt.RoundTrip(normalReq)
	if errors.Is(normalErr, errs.ErrOutboundBlocked) {
		t.Fatalf("非 HLS 上下文不应触发 HLS SSRF 拦截: %v", normalErr)
	}
	if dialCalls.Load() != 1 {
		t.Fatalf("非 HLS 请求应进入底层直连拨号，实际=%d", dialCalls.Load())
	}
}

func TestBaiduOAuthListVideoStreamsRealDriverHLSGuard(t *testing.T) {
	ctx := context.Background()

	newRealBaiduManaged := func(t *testing.T, pt *PolicyTransport, additionJSON string, allowOnlineAPI bool) *managedDriver {
		t.Helper()
		rawDrv, err := rockpanfacade.NewUninitDriver("BaiduNetdisk", "acc-bd-real-hls", additionJSON)
		if err != nil {
			t.Fatalf("NewUninitDriver(BaiduNetdisk) failed: %v", err)
		}
		route := AccountRoute{
			AccountID:      "acc-bd-real-hls",
			DriverName:     "BaiduNetdisk",
			Direct:         true,
			AllowOnlineAPI: allowOnlineAPI,
		}
		return newManagedDriver(
			"acc-bd-real-hls",
			"BaiduNetdisk",
			route,
			rawDrv,
			AdapterSpec{DriverName: "BaiduNetdisk"},
			guard.NewRunner(guard.Config{AccountID: "acc-bd-real-hls", DriverName: "BaiduNetdisk"}),
			&http.Client{Transport: pt, CheckRedirect: CheckHLSRedirectIfActive},
		)
	}

	initFacade := func(t *testing.T, rt http.RoundTripper) {
		t.Helper()
		if err := rockpanfacade.InitRuntime(rockpanfacade.RuntimeConfig{
			DataDir: t.TempDir(),
			RoundTripperWrap: func(_ http.RoundTripper) http.RoundTripper {
				return rt
			},
			CheckRedirect: CheckHLSRedirectIfActive,
		}); err != nil {
			t.Fatalf("InitRuntime failed: %v", err)
		}
	}

	baseOAuthAddition := `{"AccessToken":"tok_secret_123","access_token":"tok_secret_123","refresh_token":"rt_secret_456","client_id":"cid_test","client_secret":"csec_test","root_folder_path":"/"}`

	// (a) BaiduNetdisk.List 拨号 DNS 解析到私网/回环 IP 在建连前返回 ErrOutboundBlocked，且严格仅触发 1 次上游尝试（无 retry.Do 盲目重试）。
	for _, blockedIP := range []string{"10.0.0.8", "127.0.0.1"} {
		var dialCalls atomic.Int32
		var rtCalls atomic.Int32
		baseDirect := &http.Transport{
			Proxy: nil,
			DialContext: func(_ context.Context, _, _ string) (net.Conn, error) {
				dialCalls.Add(1)
				return nil, errors.New("unexpected dial reached")
			},
		}
		pt := NewPolicyTransport(baseDirect)
		countingRT := hlsRoundTripFunc(func(req *http.Request) (*http.Response, error) {
			rtCalls.Add(1)
			return pt.RoundTrip(req)
		})
		initFacade(t, countingRT)
		md := newRealBaiduManaged(t, pt, baseOAuthAddition, false)

		hlsCtx := WithHLSFetchPolicy(ctx, HLSFetchPolicy{
			LookupIP: func(_ context.Context, _ string) ([]net.IP, error) {
				return []net.IP{net.ParseIP(blockedIP)}, nil
			},
		})
		if _, err := md.ListVideoStreams(hlsCtx, "/movie.mp4"); !errors.Is(err, errs.ErrOutboundBlocked) {
			t.Fatalf("(a) BaiduNetdisk.List DNS=%s 期望 ErrOutboundBlocked，实际=%v", blockedIP, err)
		}
		if dialCalls.Load() != 0 {
			t.Fatalf("(a) DNS=%s 被拦截后不得触发真实拨号，实际=%d", blockedIP, dialCalls.Load())
		}
		if rtCalls.Load() != 1 {
			t.Fatalf("(a) DNS=%s 命中 ErrOutboundBlocked 时上游尝试次数应严格为 1，实际=%d", blockedIP, rtCalls.Load())
		}
	}

	// (b) BaiduNetdisk.List 首跳 302 跳转至内网/回环/云元数据被 CheckRedirect 拦截且不发第二跳。
	for _, target := range []string{
		"http://127.0.0.1:8080/internal",
		"http://10.0.0.2/internal",
		"http://169.254.169.254/latest/meta-data/",
	} {
		var hops atomic.Int32
		pt := NewPolicyTransport(hlsRoundTripFunc(func(req *http.Request) (*http.Response, error) {
			if hops.Add(1) == 1 {
				return &http.Response{
					StatusCode: http.StatusFound,
					Header:     http.Header{"Location": []string{target}},
					Body:       io.NopCloser(strings.NewReader("")),
					Request:    req,
				}, nil
			}
			t.Fatalf("(b) 302 目标 %s 应被 CheckRedirect 拦截，不应触发第二跳", target)
			return nil, nil
		}))
		initFacade(t, pt)
		md := newRealBaiduManaged(t, pt, baseOAuthAddition, false)

		hlsCtx := WithHLSFetchPolicy(ctx, HLSFetchPolicy{})
		if _, err := md.ListVideoStreams(hlsCtx, "/movie.mp4"); !errors.Is(err, errs.ErrOutboundBlocked) {
			t.Fatalf("(b) BaiduNetdisk.List 302->%q 期望 ErrOutboundBlocked，实际=%v", target, err)
		}
		if hops.Load() != 1 {
			t.Fatalf("(b) 302->%q 期望仅 1 跳，实际=%d", target, hops.Load())
		}
	}

	// (c) BaiduNetdisk.List 首跳（URL 含 access_token）302 跳至第三方公网域名时，第二跳请求不含 Referer。
	{
		var firstHadToken atomic.Bool
		var secondHdr http.Header
		pt := NewPolicyTransport(hlsRoundTripFunc(func(req *http.Request) (*http.Response, error) {
			if req.URL.Hostname() == "pan.baidu.com" {
				if req.URL.Query().Get("access_token") == "tok_secret_123" {
					firstHadToken.Store(true)
				}
				return &http.Response{
					StatusCode: http.StatusFound,
					Header:     http.Header{"Location": []string{"https://third.example.com/xpan/file"}},
					Body:       io.NopCloser(strings.NewReader("")),
					Request:    req,
				}, nil
			}
			secondHdr = req.Header.Clone()
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body: io.NopCloser(strings.NewReader(
					`{"errno":0,"list":[{"fs_id":101,"path":"/movie.mp4","server_filename":"movie.mp4","size":2048,"isdir":0,"server_mtime":1700000000,"server_ctime":1700000000}]}`,
				)),
				Request: req,
			}, nil
		}))
		initFacade(t, pt)
		md := newRealBaiduManaged(t, pt, baseOAuthAddition, false)

		hlsCtx := WithHLSFetchPolicy(ctx, HLSFetchPolicy{})
		variants, err := md.ListVideoStreams(hlsCtx, "/movie.mp4")
		if err != nil || len(variants) == 0 {
			t.Fatalf("(c) 302 到第三方公网域名后 ListVideoStreams 应成功，实际 len=%d err=%v", len(variants), err)
		}
		if !firstHadToken.Load() {
			t.Fatalf("(c) 首跳请求应包含 access_token")
		}
		if secondHdr.Get("Referer") != "" || secondHdr.Get("Cookie") != "" || secondHdr.Get("Authorization") != "" {
			t.Fatalf("(c) 302 至第三方公网域名严禁携带 Referer/Cookie/Authorization，实际=%+v", secondHdr)
		}
	}

	// (c2) BaiduNetdisk.List 首跳（URL 含 access_token）302 跳至同信任域（d.baidupcs.com）时，
	//      第二跳同样不得携带 Go 自动填入的含 access_token 的 Referer。
	{
		var firstHadToken atomic.Bool
		var secondHdr http.Header
		pt := NewPolicyTransport(hlsRoundTripFunc(func(req *http.Request) (*http.Response, error) {
			if req.URL.Hostname() == "pan.baidu.com" {
				if req.URL.Query().Get("access_token") == "tok_secret_123" {
					firstHadToken.Store(true)
				}
				return &http.Response{
					StatusCode: http.StatusFound,
					Header:     http.Header{"Location": []string{"https://d.baidupcs.com/rest/2.0/xpan/file"}},
					Body:       io.NopCloser(strings.NewReader("")),
					Request:    req,
				}, nil
			}
			secondHdr = req.Header.Clone()
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body: io.NopCloser(strings.NewReader(
					`{"errno":0,"list":[{"fs_id":102,"path":"/movie.mp4","server_filename":"movie.mp4","size":4096,"isdir":0,"server_mtime":1700000000,"server_ctime":1700000000}]}`,
				)),
				Request: req,
			}, nil
		}))
		initFacade(t, pt)
		md := newRealBaiduManaged(t, pt, baseOAuthAddition, false)

		hlsCtx := WithHLSFetchPolicy(ctx, HLSFetchPolicy{})
		variants, err := md.ListVideoStreams(hlsCtx, "/movie.mp4")
		if err != nil || len(variants) == 0 {
			t.Fatalf("(c2) 302 到同信任域 d.baidupcs.com 后 ListVideoStreams 应成功，实际 len=%d err=%v", len(variants), err)
		}
		if !firstHadToken.Load() {
			t.Fatalf("(c2) 首跳请求应包含 access_token")
		}
		if ref := secondHdr.Get("Referer"); ref != "" || strings.Contains(ref, "access_token") {
			t.Fatalf("(c2) 302 至同信任域 d.baidupcs.com 不得携带自动填入的含 access_token 的 Referer，实际=%q", ref)
		}
	}

	// (d) BaiduNetdisk.List 收到 errno: 111 触发 refreshToken（覆盖官方 OAuth 与 UseOnlineAPI 两条路径）
	//     均携带 HLSFetchPolicy 并受 URL/DNS/302 守卫保护。
	onlineAddition := `{"AccessToken":"tok_secret_123","access_token":"tok_secret_123","refresh_token":"rt_secret_456","use_online_api":true,"api_url_address":"https://refresh-online.example.com/renew","root_folder_path":"/"}`
	onlineLoopbackAddition := `{"AccessToken":"tok_secret_123","access_token":"tok_secret_123","refresh_token":"rt_secret_456","use_online_api":true,"api_url_address":"http://127.0.0.1:9999/renew","root_folder_path":"/"}`

	for _, tc := range []struct {
		name           string
		addition       string
		allowOnlineAPI bool
		refreshHost    string
	}{
		{
			name:           "official_oauth",
			addition:       baseOAuthAddition,
			allowOnlineAPI: false,
			refreshHost:    "openapi.baidu.com",
		},
		{
			name:           "online_api",
			addition:       onlineAddition,
			allowOnlineAPI: true,
			refreshHost:    "refresh-online.example.com",
		},
	} {
		// d1: 302 重定向守卫 + HLSFetchPolicy 透传验证
		var refreshPolicyActive atomic.Bool
		var refreshHops atomic.Int32
		ptRedirect := NewPolicyTransport(hlsRoundTripFunc(func(req *http.Request) (*http.Response, error) {
			if req.URL.Hostname() == "pan.baidu.com" {
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     http.Header{"Content-Type": []string{"application/json"}},
					Body:       io.NopCloser(strings.NewReader(`{"errno":111}`)),
					Request:    req,
				}, nil
			}
			if req.URL.Hostname() == tc.refreshHost {
				if HLSFetchPolicyFromContext(req.Context()).Active {
					refreshPolicyActive.Store(true)
				}
				if refreshHops.Add(1) == 1 {
					return &http.Response{
						StatusCode: http.StatusFound,
						Header:     http.Header{"Location": []string{"http://169.254.169.254/latest/meta-data/"}},
						Body:       io.NopCloser(strings.NewReader("")),
						Request:    req,
					}, nil
				}
				t.Fatalf("(d/%s) refreshToken 302 不得触发第二跳", tc.name)
			}
			t.Fatalf("(d/%s) 未预期请求: %s", tc.name, req.URL.String())
			return nil, nil
		}))
		initFacade(t, ptRedirect)
		mdRedirect := newRealBaiduManaged(t, ptRedirect, tc.addition, tc.allowOnlineAPI)

		hlsCtx := WithHLSFetchPolicy(ctx, HLSFetchPolicy{})
		if _, err := mdRedirect.ListVideoStreams(hlsCtx, "/movie.mp4"); !errors.Is(err, errs.ErrOutboundBlocked) {
			t.Fatalf("(d/%s) refreshToken 302->元数据期望 ErrOutboundBlocked，实际=%v", tc.name, err)
		}
		if !refreshPolicyActive.Load() {
			t.Fatalf("(d/%s) refreshToken 请求未透传激活态 HLSFetchPolicy", tc.name)
		}
		if refreshHops.Load() != 1 {
			t.Fatalf("(d/%s) refreshToken 期望仅 1 跳，实际=%d", tc.name, refreshHops.Load())
		}

		// d2: DNS 拨号守卫验证（pan.baidu.com 返回 errno:111，refreshHost 走真实 PolicyTransport 拨号守卫）
		var dialCalls atomic.Int32
		dialPT := NewPolicyTransport(&http.Transport{
			Proxy: nil,
			DialContext: func(_ context.Context, _, _ string) (net.Conn, error) {
				dialCalls.Add(1)
				return nil, errors.New("unexpected dial reached")
			},
		})
		dispatchRT := hlsRoundTripFunc(func(req *http.Request) (*http.Response, error) {
			if req.URL.Hostname() == "pan.baidu.com" {
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     http.Header{"Content-Type": []string{"application/json"}},
					Body:       io.NopCloser(strings.NewReader(`{"errno":111}`)),
					Request:    req,
				}, nil
			}
			return dialPT.RoundTrip(req)
		})
		initFacade(t, dispatchRT)
		mdDNS := newRealBaiduManaged(t, dialPT, tc.addition, tc.allowOnlineAPI)

		hlsDNSCtx := WithHLSFetchPolicy(ctx, HLSFetchPolicy{
			LookupIP: func(_ context.Context, _ string) ([]net.IP, error) {
				return []net.IP{net.ParseIP("10.0.0.9")}, nil
			},
		})
		if _, err := mdDNS.ListVideoStreams(hlsDNSCtx, "/movie.mp4"); !errors.Is(err, errs.ErrOutboundBlocked) {
			t.Fatalf("(d/%s) refreshToken 私网 DNS 期望 ErrOutboundBlocked，实际=%v", tc.name, err)
		}
		if dialCalls.Load() != 0 {
			t.Fatalf("(d/%s) refreshToken DNS 拦截后不得触发真实拨号，实际=%d", tc.name, dialCalls.Load())
		}
	}

	// d3: UseOnlineAPI 配置直接指向回环 URL 时，在 URL 校验层即返回 ErrOutboundBlocked。
	{
		var refreshCalled atomic.Int32
		ptURL := NewPolicyTransport(hlsRoundTripFunc(func(req *http.Request) (*http.Response, error) {
			if req.URL.Hostname() == "pan.baidu.com" {
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     http.Header{"Content-Type": []string{"application/json"}},
					Body:       io.NopCloser(strings.NewReader(`{"errno":111}`)),
					Request:    req,
				}, nil
			}
			refreshCalled.Add(1)
			return nil, errors.New("unexpected loopback refresh call")
		}))
		initFacade(t, ptURL)
		mdURL := newRealBaiduManaged(t, ptURL, onlineLoopbackAddition, true)

		hlsCtx := WithHLSFetchPolicy(ctx, HLSFetchPolicy{})
		if _, err := mdURL.ListVideoStreams(hlsCtx, "/movie.mp4"); !errors.Is(err, errs.ErrOutboundBlocked) {
			t.Fatalf("(d/online_loopback) 回环 APIAddress 期望 ErrOutboundBlocked，实际=%v", err)
		}
		if refreshCalled.Load() != 0 {
			t.Fatalf("(d/online_loopback) 回环 URL 应在发包前被拦截，实际=%d", refreshCalled.Load())
		}
	}
}

func TestCheckHLSRedirectIfActiveNonHLSDefaultBehavior(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	nextReq, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://127.0.0.1:8080/hop", nil)
	if err != nil {
		t.Fatal(err)
	}
	prevReq, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://127.0.0.1:8080/start", nil)
	if err != nil {
		t.Fatal(err)
	}

	// 非 HLS 上下文（Active == false）下，1～9 跳全部放行（包括回环目标），第 10 跳按 Go 标准报错。
	for hops := 1; hops <= 9; hops++ {
		via := make([]*http.Request, hops)
		for i := range via {
			via[i] = prevReq
		}
		if err := CheckHLSRedirectIfActive(nextReq, via); err != nil {
			t.Fatalf("非 HLS 路径第 %d 跳应放行，实际=%v", hops, err)
		}
	}

	via10 := make([]*http.Request, 10)
	for i := range via10 {
		via10[i] = prevReq
	}
	err10 := CheckHLSRedirectIfActive(nextReq, via10)
	if err10 == nil || !strings.Contains(err10.Error(), "stopped after 10 redirects") {
		t.Fatalf("非 HLS 路径第 10 跳期望标准 Go 10 跳报错，实际=%v", err10)
	}
	if errors.Is(err10, errs.ErrOutboundBlocked) {
		t.Fatalf("非 HLS 路径第 10 跳不应归类为 ErrOutboundBlocked: %v", err10)
	}
}
