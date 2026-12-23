package baidu

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/errs"
)

func TestSanitizeForcesOfficialDownloadAPIAndDisablesOnlineAPI(t *testing.T) {
	for _, attempt := range []string{"crack", "crack_video"} {
		raw := `{
			"download_api": "` + attempt + `",
			"use_online_api": true,
			"api_url_address": "https://api.oplist.org/baiduyun/renewapi",
			"client_id": "cid-demo",
			"client_secret": "csec-demo",
			"refresh_token": "rt-demo-value"
		}`
		cleaned, err := SanitizeAddition(raw, false)
		if err != nil {
			t.Fatalf("SanitizeAddition(%s) 失败: %v", attempt, err)
		}
		var got map[string]any
		if err := json.Unmarshal([]byte(cleaned), &got); err != nil {
			t.Fatalf("解析清洗结果失败: %v", err)
		}
		if got["download_api"] != "official" {
			t.Fatalf("红线校验失败：传入 %q 后 download_api 未被强制洗成 official，实际=%v", attempt, got["download_api"])
		}
		if got["use_online_api"] != false || got["api_url_address"] != "" {
			t.Fatalf("未 opt-in 时应强制关闭 use_online_api 并清空地址，实际=%v", got)
		}
		if got["root_folder_path"] != "/" {
			t.Fatalf("缺省 root_folder_path 应兜底为 \"/\"，实际=%v", got["root_folder_path"])
		}
	}

	cleanedSub, err := SanitizeAddition(`{"root_folder_path":"docs/2026","client_id":"cid-demo","client_secret":"csec-demo","refresh_token":"rt-demo-value"}`, false)
	if err != nil {
		t.Fatalf("SanitizeAddition(subdir) 失败: %v", err)
	}
	var gotSub map[string]any
	if err := json.Unmarshal([]byte(cleanedSub), &gotSub); err != nil {
		t.Fatalf("解析清洗结果失败: %v", err)
	}
	if gotSub["root_folder_path"] != "/docs/2026" {
		t.Fatalf("显式子目录应归一化为 \"/docs/2026\"，实际=%v", gotSub["root_folder_path"])
	}

	// 未开启 allowOnlineAPI 且缺少 client_id/client_secret 时应拒绝。
	_, err = SanitizeAddition(`{"refresh_token":"rt-only"}`, false)
	if !errors.Is(err, errs.ErrNeedRelogin) {
		t.Fatalf("缺少自建 OAuth client_id/secret 时期望返回 ErrNeedRelogin，实际: %v", err)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func TestTransportBlocksOnlineTokenAPIWithoutOptIn(t *testing.T) {
	pt := driver.NewPolicyTransport(roundTripFunc(func(req *http.Request) (*http.Response, error) {
		t.Fatalf("未授权请求不应到达底层网络: %s", req.URL.String())
		return nil, nil
	}))
	ctx := driver.WithAccountRoute(context.Background(), driver.AccountRoute{
		AccountID:      "acc-baidu",
		DriverName:     DriverName,
		AllowOnlineAPI: false,
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.oplist.org/baiduyun/renewapi", nil)
	if err != nil {
		t.Fatal(err)
	}
	_, err = pt.RoundTrip(req)
	if !errors.Is(err, errs.ErrOutboundBlocked) {
		t.Fatalf("期望拦截 api.oplist.org 并返回 ErrOutboundBlocked，实际: %v", err)
	}
}

func TestBaiduToRockErrMapping(t *testing.T) {
	cases := []struct {
		in   error
		want error
	}{
		{errors.New("empty files are not allowed by baidu netdisk"), errs.ErrNotSupported},
		{errors.New("req: [https://pan.baidu.com/rest/2.0/xpan/file] ,errno: 111"), errs.ErrTokenExpired},
		{errors.New("req: [https://pan.baidu.com/rest/2.0/xpan/nas] ,errno: -6"), errs.ErrNeedRelogin},
		{errors.New("invalid_grant : refresh token expired"), errs.ErrNeedRelogin},
		{errors.New("req: [https://pan.baidu.com/rest/2.0/xpan/multimedia] ,errno: 31034"), errs.ErrRateLimited},
		{errors.New("req: [https://pan.baidu.com/rest/2.0/xpan/file] ,errno: -9"), errs.ErrNotFound},
		{errors.New("req: [https://pan.baidu.com/rest/2.0/xpan/file] ,errno: -8"), errs.ErrAlreadyExists},
		{errors.New("req: [https://pan.baidu.com/rest/2.0/xpan/file] ,errno: -10"), errs.ErrQuotaExceeded},
	}
	for _, tc := range cases {
		got := toRockErr("list", tc.in)
		if !errors.Is(got, tc.want) {
			t.Fatalf("toRockErr(%v) = %v, want %v", tc.in, got, tc.want)
		}
	}
}

func TestBaiduDeviceQRFlow(t *testing.T) {
	var polls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/device/code":
			_, _ = w.Write([]byte(`{"device_code":"dc-123","user_code":"abcd1234","verification_url":"https://openapi.baidu.com/device","interval":2}`))
		case "/token":
			if polls.Add(1) == 1 {
				_, _ = w.Write([]byte(`{"error":"authorization_pending"}`))
				return
			}
			_, _ = w.Write([]byte(`{"access_token":"bd-at","refresh_token":"bd-rt"}`))
		}
	}))
	defer srv.Close()

	sess, err := StartDeviceQR(context.Background(), "cid", "csec", srv.URL+"/device/code", srv.URL+"/token")
	if err != nil || !strings.HasPrefix(sess.QRDataURL, "data:image/png;base64,") {
		t.Fatalf("StartDeviceQR 失败: sess=%+v err=%v", sess, err)
	}
	r1, err := sess.Poll(context.Background())
	if err != nil || r1.State != "waiting" {
		t.Fatalf("首次轮询期望 waiting: %+v err=%v", r1, err)
	}
	r2, err := sess.Poll(context.Background())
	if err != nil || r2.State != "confirmed" || r2.Addition["download_api"] != "official" {
		t.Fatalf("二次轮询期望 confirmed 且锁死 official: %+v err=%v", r2, err)
	}
}
