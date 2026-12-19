package wopan

import (
	"context"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestWoPanQRLoginFlowOffline(t *testing.T) {
	t.Parallel()

	sampleB64 := base64.StdEncoding.EncodeToString([]byte("\x89PNG\r\n\x1a\nfake-wopan-qr"))
	var pollStep atomic.Int32
	mockSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("X-YP-Client-Id"); got != "1001000021" {
			t.Fatalf("缺少或错误的 X-YP-Client-Id 请求头: 期望 %q，实际 %q", "1001000021", got)
		}
		if got := r.Header.Get("client-id"); got != "1001000021" {
			t.Fatalf("缺少或错误的 client-id 请求头: 期望 %q，实际 %q", "1001000021", got)
		}
		if _, hasAT := r.Header["X-Yp-Access-Token"]; !hasAT {
			t.Fatalf("缺少 X-YP-Access-Token 请求头")
		}
		if got := r.Header.Get("Origin"); got != woPanOrigin {
			t.Fatalf("缺少或错误的 Origin 请求头: %q", got)
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/QRCode/generate":
			_, _ = fmt.Fprintf(w, `{"meta":{"code":"200","message":"请求成功"},"result":{"image":%q,"uuid":"wp-uuid-001"}}`, sampleB64)
		case "/QRCode/query":
			if got := r.URL.Query().Get("uuid"); got != "wp-uuid-001" {
				t.Fatalf("query uuid 不匹配: %q", got)
			}
			switch pollStep.Add(1) {
			case 1:
				_, _ = w.Write([]byte(`{"meta":{"code":"200","message":"请求成功"},"result":{"state":1,"token":null,"refreshToken":null}}`))
			case 2:
				_, _ = w.Write([]byte(`{"meta":{"code":"200","message":"请求成功"},"result":{"state":2,"token":null,"refreshToken":null}}`))
			case 3:
				_, _ = w.Write([]byte(`{"meta":{"code":"200","message":"请求成功"},"result":{"state":3,"token":"wopan_qr_access_token_abcdef","refreshToken":"wopan_qr_refresh_token_1234"}}`))
			default:
				_, _ = w.Write([]byte(`{"meta":{"code":"200","message":"请求成功"},"result":{"state":4,"token":null,"refreshToken":null}}`))
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer mockSrv.Close()

	ep := &QREndpoints{
		GenerateURL: mockSrv.URL + "/QRCode/generate",
		QueryURL:    mockSrv.URL + "/QRCode/query",
		HTTPClient:  mockSrv.Client(),
	}

	ctx := context.Background()
	sess, err := StartQRLogin(ctx, ep)
	if err != nil {
		t.Fatalf("StartQRLogin 失败: %v", err)
	}
	defer sess.Close()

	if sess.UUID != "wp-uuid-001" || sess.QRDataURL != "data:image/png;base64,"+sampleB64 {
		t.Fatalf("QRSession 输出异常: uuid=%q dataURL=%q", sess.UUID, sess.QRDataURL)
	}

	r1, err := sess.Poll(ctx)
	if err != nil || r1.State != "waiting" {
		t.Fatalf("第 1 次轮询期望 waiting，实际=%+v err=%v", r1, err)
	}

	r2, err := sess.Poll(ctx)
	if err != nil || r2.State != "scanned" {
		t.Fatalf("第 2 次轮询期望 scanned，实际=%+v err=%v", r2, err)
	}

	r3, err := sess.Poll(ctx)
	if err != nil || r3.State != "confirmed" ||
		r3.AccessToken != "wopan_qr_access_token_abcdef" ||
		r3.RefreshToken != "wopan_qr_refresh_token_1234" {
		t.Fatalf("第 3 次轮询期望 confirmed 及双令牌，实际=%+v err=%v", r3, err)
	}

	r4, err := sess.Poll(ctx)
	if err != nil || r4.State != "expired" {
		t.Fatalf("第 4 次轮询期望 expired，实际=%+v err=%v", r4, err)
	}
}

func TestWoPanQRLoginErrorsAndNon200(t *testing.T) {
	t.Parallel()

	mockSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/bad-generate":
			_, _ = w.Write([]byte(`{"meta":{"code":"500","message":"服务暂不可用"},"result":{}}`))
		case "/ok-generate":
			_, _ = w.Write([]byte(`{"meta":{"code":"200","message":"ok"},"result":{"image":"data:image/png;base64,aGVsbG8=","uuid":"wp-uuid-err"}}`))
		case "/query-non200":
			_, _ = w.Write([]byte(`{"meta":{"code":"4001","message":"无效请求"},"result":{"state":0}}`))
		}
	}))
	defer mockSrv.Close()

	ctx := context.Background()
	if _, err := StartQRLogin(ctx, &QREndpoints{
		GenerateURL: mockSrv.URL + "/bad-generate",
		QueryURL:    mockSrv.URL + "/query-non200",
		HTTPClient:  mockSrv.Client(),
	}); err == nil || !strings.Contains(err.Error(), "服务暂不可用") {
		t.Fatalf("非 200 generate 应报错并带后端信息，实际 err=%v", err)
	}

	sess, err := StartQRLogin(ctx, &QREndpoints{
		GenerateURL: mockSrv.URL + "/ok-generate",
		QueryURL:    mockSrv.URL + "/query-non200",
		HTTPClient:  mockSrv.Client(),
	})
	if err != nil {
		t.Fatalf("StartQRLogin 失败: %v", err)
	}
	if sess.QRDataURL != "data:image/png;base64,aGVsbG8=" {
		t.Fatalf("应保留已有 data:image 前缀: %q", sess.QRDataURL)
	}
	res, pErr := sess.Poll(ctx)
	if pErr != nil || res.State != "error" {
		t.Fatalf("非过期非 200 query 期望 state=error，实际=%+v err=%v", res, pErr)
	}
	sess.Close()
	closedRes, _ := sess.Poll(ctx)
	if closedRes.State != "expired" {
		t.Fatalf("Close 后轮询应返回 expired，实际=%+v", closedRes)
	}
}
