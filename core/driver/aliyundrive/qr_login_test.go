package aliyundrive

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/lcq3327/rockpan/core/errs"
)

func buildTinyPNGBytes(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 8, 8))
	img.Set(2, 2, color.RGBA{R: 0, G: 0, B: 0, A: 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestStartQRLoginMissingCredentials(t *testing.T) {
	ctx := context.Background()
	_, err := StartQRLogin(ctx, "", "secret-val", nil)
	if !errors.Is(err, errs.ErrNeedRelogin) {
		t.Fatalf("缺少 client_id 期望 ErrNeedRelogin，实际=%v", err)
	}
	_, err = StartQRLogin(ctx, "cid-val", "", nil)
	if !errors.Is(err, errs.ErrNeedRelogin) {
		t.Fatalf("缺少 client_secret 期望 ErrNeedRelogin，实际=%v", err)
	}
}

func TestAliyunQRLoginFullLifecycleAndImageFallback(t *testing.T) {
	ctx := context.Background()
	const (
		testCID  = "ali_test_cid_2026"
		testCSec = "ali_test_csec_never_leak_998877"
		testRT   = "eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9.eyJzdWIiOiJ1c2VyMSJ9.sig"
		testAT   = "ali_access_tok_123456"
	)

	pngPayload := buildTinyPNGBytes(t)
	var pollStep atomic.Int32
	var useHTMLQR atomic.Bool

	var srvURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/oauth/authorize/qrcode":
			var body struct {
				ClientID     string   `json:"client_id"`
				ClientSecret string   `json:"client_secret"`
				Scopes       []string `json:"scopes"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body.ClientID != testCID || body.ClientSecret != testCSec || len(body.Scopes) == 0 {
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`{"code":"InvalidClient","message":"bad credentials"}`))
				return
			}
			w.Header().Set("Content-Type", "application/json")
			qrURL := srvURL + "/qr-img/sid-100"
			if useHTMLQR.Load() {
				qrURL = "https://www.alipan.com/o/oauth/authorize?sid=sid-100"
			}
			_, _ = w.Write([]byte(`{"sid":"sid-100","qrCodeUrl":"` + qrURL + `"}`))

		case "/qr-img/sid-100":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(pngPayload)

		case "/oauth/qrcode/sid-100/status":
			w.Header().Set("Content-Type", "application/json")
			switch pollStep.Add(1) {
			case 1:
				_, _ = w.Write([]byte(`{"status":"WaitLogin"}`))
			case 2:
				_, _ = w.Write([]byte(`{"status":"ScanSuccess"}`))
			default:
				_, _ = w.Write([]byte(`{"status":"LoginSuccess","authCode":"ali_auth_code_5566"}`))
			}

		case "/oauth/access_token":
			var req struct {
				ClientID     string `json:"client_id"`
				ClientSecret string `json:"client_secret"`
				GrantType    string `json:"grant_type"`
				Code         string `json:"code"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			if req.GrantType != "authorization_code" || req.Code != "ali_auth_code_5566" || req.ClientID != testCID || req.ClientSecret != testCSec {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"code":"InvalidGrant","message":"bad code"}`))
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"access_token":"` + testAT + `","refresh_token":"` + testRT + `"}`))

		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	srvURL = srv.URL

	// 1. 直接拉取服务端 PNG 图片路径
	sess, err := StartQRLogin(ctx, testCID, testCSec, &QREndpoints{
		APIBaseURL: srv.URL,
		HTTPClient: srv.Client(),
	})
	if err != nil {
		t.Fatalf("StartQRLogin 失败: %v", err)
	}
	wantImgPrefix := "data:image/png;base64," + base64.StdEncoding.EncodeToString(pngPayload)
	if sess.QRDataURL != wantImgPrefix {
		t.Fatalf("直拉官方 PNG 二维码失败: got=%q want=%q", sess.QRDataURL, wantImgPrefix)
	}

	// 2. 轮询 WaitLogin -> ScanSuccess -> LoginSuccess 换取 refresh_token
	r1, err := sess.Poll(ctx)
	if err != nil || r1.State != "waiting" {
		t.Fatalf("首次 Poll 期望 waiting，实际=%+v err=%v", r1, err)
	}
	r2, err := sess.Poll(ctx)
	if err != nil || r2.State != "scanned" {
		t.Fatalf("二次 Poll 期望 scanned，实际=%+v err=%v", r2, err)
	}
	r3, err := sess.Poll(ctx)
	if err != nil || r3.State != "confirmed" {
		t.Fatalf("三次 Poll 期望 confirmed，实际=%+v err=%v", r3, err)
	}
	if r3.Addition["refresh_token"] != testRT || r3.Addition["use_online_api"] != false {
		t.Fatalf("换取的 Addition 异常: %+v", r3.Addition)
	}

	rawAdd, _ := json.Marshal(r3.Addition)
	sanitized, err := SanitizeAddition(string(rawAdd), false)
	if err != nil {
		t.Fatalf("SanitizeAddition(false) 应通过校验: %v", err)
	}
	if !strings.Contains(sanitized, `"use_online_api":false`) {
		t.Fatalf("SanitizeAddition 结果应关闭在线续期: %s", sanitized)
	}

	// 3. 当 qrCodeUrl 为普通授权 URL 时，本地编码为 PNG DataURL 兜底
	useHTMLQR.Store(true)
	sess2, err := StartQRLogin(ctx, testCID, testCSec, &QREndpoints{
		APIBaseURL: srv.URL,
		HTTPClient: srv.Client(),
	})
	if err != nil {
		t.Fatalf("本地二维码编码兜底失败: %v", err)
	}
	defer sess2.Close()
	if !strings.HasPrefix(sess2.QRDataURL, "data:image/png;base64,") {
		t.Fatalf("本地二维码编码格式错误: %q", sess2.QRDataURL)
	}
}

func TestAliyunQRLoginExpiredRateLimitAndInvalidClient(t *testing.T) {
	ctx := context.Background()
	const testCSec = "ali_secret_must_never_appear_in_error"

	// 1. InvalidClient (HTTP 401)
	srvInvalid := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"code":"InvalidClient","message":"secret ` + testCSec + ` rejected"}`))
	}))
	defer srvInvalid.Close()

	_, err := StartQRLogin(ctx, "bad_cid", testCSec, &QREndpoints{
		APIBaseURL: srvInvalid.URL,
		HTTPClient: srvInvalid.Client(),
	})
	if !errors.Is(err, errs.ErrNeedRelogin) {
		t.Fatalf("InvalidClient 期望 ErrNeedRelogin，实际=%v", err)
	}
	if strings.Contains(err.Error(), testCSec) {
		t.Fatalf("错误信息绝不可泄漏 client_secret: %v", err)
	}

	// 2. TooManyRequests (HTTP 429) on Start and Poll, plus QRCodeExpired
	var mode atomic.Int32
	srvOps := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/oauth/authorize/qrcode" {
			if mode.Load() == 1 {
				w.WriteHeader(http.StatusTooManyRequests)
				_, _ = w.Write([]byte(`{"code":"TooManyRequests","message":"rate limited"}`))
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"sid":"sid-ops","qrCodeUrl":"https://www.alipan.com/o/oauth/authorize?sid=sid-ops"}`))
			return
		}
		if r.URL.Path == "/oauth/qrcode/sid-ops/status" {
			if mode.Load() == 2 {
				w.WriteHeader(http.StatusTooManyRequests)
				_, _ = w.Write([]byte(`{"code":"TooManyRequests","message":"poll too fast"}`))
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"status":"QRCodeExpired"}`))
		}
	}))
	defer srvOps.Close()

	mode.Store(1)
	_, err = StartQRLogin(ctx, "cid", testCSec, &QREndpoints{
		APIBaseURL: srvOps.URL,
		HTTPClient: srvOps.Client(),
	})
	if !errors.Is(err, errs.ErrRateLimited) {
		t.Fatalf("429 Start 期望 ErrRateLimited，实际=%v", err)
	}

	mode.Store(0)
	sess, err := StartQRLogin(ctx, "cid", testCSec, &QREndpoints{
		APIBaseURL: srvOps.URL,
		HTTPClient: srvOps.Client(),
	})
	if err != nil {
		t.Fatalf("StartQRLogin 失败: %v", err)
	}
	defer sess.Close()

	mode.Store(2)
	if _, err := sess.Poll(ctx); !errors.Is(err, errs.ErrRateLimited) {
		t.Fatalf("429 Poll 期望 ErrRateLimited，实际=%v", err)
	}

	mode.Store(3)
	res, err := sess.Poll(ctx)
	if err != nil || res.State != "expired" {
		t.Fatalf("QRCodeExpired 期望 state=expired，实际=%+v err=%v", res, err)
	}
}
