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
