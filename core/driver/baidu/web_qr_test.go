package baidu

import (
	"bytes"
	"context"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestDeviceQRFetchesQRCodeURLAndSendsUA(t *testing.T) {
	t.Parallel()

	rawPNG := []byte("\x89PNG\r\n\x1a\nfake-device-qr-img")
	var gotDevUA, gotImgUA, gotTokUA string
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/device/code":
			gotDevUA = r.Header.Get("User-Agent")
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"device_code":"dev-99","user_code":"XY99","verification_url":"https://openapi.baidu.com/device","qrcode_url":"` + srv.URL + `/qr.png","interval":2}`))
		case "/qr.png":
			gotImgUA = r.Header.Get("User-Agent")
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(rawPNG)
		case "/token":
			gotTokUA = r.Header.Get("User-Agent")
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"access_token":"at-99","refresh_token":"rt-99"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	sess, err := StartDeviceQR(context.Background(), "cid", "csec", srv.URL+"/device/code", srv.URL+"/token")
	if err != nil {
		t.Fatalf("StartDeviceQR 失败: %v", err)
	}
	wantDataURL := "data:image/png;base64," + base64.StdEncoding.EncodeToString(rawPNG)
	if sess.QRDataURL != wantDataURL {
		t.Fatalf("期望直接使用 qrcode_url 下载的图片 %q，实际=%q", wantDataURL, sess.QRDataURL)
	}
	res, err := sess.Poll(context.Background())
	if err != nil || res.State != "confirmed" {
		t.Fatalf("Poll 期望 confirmed，实际=%+v err=%v", res, err)
	}
	if gotDevUA != baiduOpenDeviceUA || gotImgUA != baiduOpenDeviceUA || gotTokUA != baiduOpenDeviceUA {
		t.Fatalf("User-Agent 未统一携带 %q: dev=%q img=%q tok=%q", baiduOpenDeviceUA, gotDevUA, gotImgUA, gotTokUA)
	}
}

func TestWebQRFlowOfflineAndCancellation(t *testing.T) {
	t.Parallel()

	pngBytes := []byte("\x89PNG\r\n\x1a\nbaidu-passport-qr")
	var unicastStep atomic.Int32

	var mock *httptest.Server
	mock = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v2/api/getqrcode":
			w.Header().Set("Content-Type", "application/json")
			hostNoScheme := strings.TrimPrefix(mock.URL, "http://")
			_, _ = w.Write([]byte(`{"errno":0,"sign":"bd-sign-01","imgurl":"` + hostNoScheme + `/v2/api/qrcode?sign=bd-sign-01"}`))
		case "/v2/api/qrcode":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(pngBytes)
		case "/channel/unicast":
			w.Header().Set("Content-Type", "application/json")
			switch unicastStep.Add(1) {
			case 1:
				_, _ = w.Write([]byte(`{"errno":1}`))
			case 2:
				_, _ = w.Write([]byte(`tangram_guid_123({"errno":0,"channel_v":"{\"status\":1}"});`))
			default:
				_, _ = w.Write([]byte(`{"errno":0,"channel_v":"{\"status\":0,\"v\":\"ticket-bd-xyz\"}"}`))
			}
		case "/v3/login/main/qrbdusslogin":
			if r.URL.Query().Get("bduss") != "ticket-bd-xyz" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			http.SetCookie(w, &http.Cookie{Name: "BDUSS", Value: "bduss_cookie_ok_12345", Path: "/"})
			_, _ = w.Write([]byte(`{"errInfo":{"no":"0"}}`))
		case "/disk/main":
			http.SetCookie(w, &http.Cookie{Name: "STOKEN", Value: "stoken_cookie_ok_67890", Path: "/"})
			_, _ = w.Write([]byte(`<html>pan</html>`))
		case "/api/gettemplatevariable":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"errno":0,"result":{"bdstoken":"bds_tok_abcde","username":"百度测试号"}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer mock.Close()

	ep := &WebQREndpoints{
		GetQRCodeURL:   mock.URL + "/v2/api/getqrcode",
		UnicastURL:     mock.URL + "/channel/unicast",
		QRLoginURL:     mock.URL + "/v3/login/main/qrbdusslogin",
		PanMainURL:     mock.URL + "/disk/main",
		TplVarURL:      mock.URL + "/api/gettemplatevariable",
		AllowedImgHost: strings.Split(strings.TrimPrefix(mock.URL, "http://"), ":")[0],
		HTTPClient:     mock.Client(),
	}

	ctx := context.Background()
	sess, err := StartWebQR(ctx, ep)
	if err != nil {
		t.Fatalf("StartWebQR 失败: %v", err)
	}
	defer sess.Close()

	if !bytes.HasPrefix([]byte(sess.QRDataURL), []byte("data:image/png;base64,")) {
		t.Fatalf("QRDataURL 格式异常: %q", sess.QRDataURL)
	}

	var gotScanned, gotConfirmed bool
	var finalRes WebQRPollResult
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		res, pErr := sess.Poll(ctx)
		if pErr != nil {
			t.Fatalf("Poll 出错: %v", pErr)
		}
		if res.State == "scanned" {
			gotScanned = true
		}
		if res.State == "confirmed" {
			gotConfirmed = true
			finalRes = res
			break
		}
		time.Sleep(40 * time.Millisecond)
	}
	if !gotConfirmed {
		t.Fatalf("超时未等到 confirmed，当前快照=%+v gotScanned=%v", finalRes, gotScanned)
	}
	if finalRes.BDUSS != "bduss_cookie_ok_12345" ||
		finalRes.STOKEN != "stoken_cookie_ok_67890" ||
		finalRes.BDSToken != "bds_tok_abcde" ||
		finalRes.LoginName != "百度测试号" {
		t.Fatalf("换取的百度网页会话信息不完整: %+v", finalRes)
	}
}

func TestWebQRExpiredAndCloseCleanup(t *testing.T) {
	t.Parallel()

	pngBytes := []byte("\x89PNG\r\n\x1a\nexpired-qr")
	var mock *httptest.Server
	mock = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v2/api/getqrcode":
			_, _ = w.Write([]byte(`{"errno":0,"sign":"bd-exp","imgurl":"` + mock.URL + `/qr.png"}`))
		case "/qr.png":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(pngBytes)
		case "/channel/unicast":
			_, _ = w.Write([]byte(`{"errno":2}`))
		}
	}))
	defer mock.Close()

	sess, err := StartWebQR(context.Background(), &WebQREndpoints{
		GetQRCodeURL:   mock.URL + "/v2/api/getqrcode",
		UnicastURL:     mock.URL + "/channel/unicast",
		QRLoginURL:     mock.URL + "/qrbdusslogin",
		PanMainURL:     mock.URL + "/disk/main",
		TplVarURL:      mock.URL + "/tpl",
		AllowedImgHost: "127.0.0.1",
		HTTPClient:     mock.Client(),
	})
	if err != nil {
		t.Fatal(err)
	}

	deadline := time.Now().Add(2 * time.Second)
	expired := false
	for time.Now().Before(deadline) {
		res, _ := sess.Poll(context.Background())
		if res.State == "expired" {
			expired = true
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if !expired {
		t.Fatalf("errno=2 后会话应进入 expired")
	}
	sess.Close()
}
