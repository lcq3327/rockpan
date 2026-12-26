package api

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lcq3327/rockpan/core/auth"
	"github.com/lcq3327/rockpan/core/driver/aliyundrive"
	"github.com/lcq3327/rockpan/core/driver/baidu"
	"github.com/lcq3327/rockpan/core/driver/cloud189"
	"github.com/lcq3327/rockpan/core/driver/gdrive"
	"github.com/lcq3327/rockpan/core/driver/onedrive"
	"github.com/lcq3327/rockpan/core/driver/pikpak"
	"github.com/lcq3327/rockpan/core/driver/quarkuc"
	"github.com/lcq3327/rockpan/core/driver/s3"
	"github.com/lcq3327/rockpan/core/driver/thunder"
	"github.com/lcq3327/rockpan/core/driver/wopan"
	"github.com/lcq3327/rockpan/core/driver/yun139"
	"github.com/lcq3327/rockpan/core/store"
	"github.com/lcq3327/rockpan/core/vault"
)

func buildTestQRPNGDataURL(t *testing.T) string {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 12, 12))
	img.Set(3, 3, color.RGBA{R: 0, G: 0, B: 0, A: 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(buf.Bytes())
}

func newS803TestServer(t *testing.T, cfgModifier func(*Config)) (*Server, *store.Store, *vault.Vault) {
	t.Helper()
	ctx := context.Background()
	tmp := t.TempDir()
	st, err := store.Open(ctx, filepath.Join(tmp, "s803.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })

	sealer, _ := vault.NewMemorySealer()
	v := vault.New(sealer)
	env, err := v.InitNew("")
	if err != nil {
		t.Fatal(err)
	}
	_ = st.SaveVaultMeta(ctx, store.VaultMeta{
		HasMasterPwd: env.HasMasterPwd,
		WrappedDEK:   env.WrappedDEK,
		Nonce:        env.Nonce,
		Salt:         env.Salt,
	})

	cfg := Config{
		ListenAddr: "127.0.0.1:0",
		Store:      st,
		Vault:      v,
	}
	if cfgModifier != nil {
		cfgModifier(&cfg)
	}
	srv, err := NewServer(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Close(context.Background()) })
	return srv, st, v
}

func callS803API(t *testing.T, srv *Server, method, path string, body any) (*http.Response, []byte) {
	t.Helper()
	var rdr io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		rdr = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, srv.BaseURL()+path, rdr)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+srv.AuthKey())
	req.Header.Set("X-RockPan-Client", "webview")
	if method != http.MethodGet {
		req.Header.Set("Origin", srv.BaseURL())
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := (&http.Client{}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	return resp, raw
}

func TestDriveConnectNoOpenListRegression(t *testing.T) {
	allDrivers := []string{
		yun139.DriverName,
		wopan.DriverName,
		cloud189.PrimaryDriverName,
		quarkuc.QuarkDriverName,
		quarkuc.UCDriverName,
		baidu.DriverName,
		gdrive.DriverName,
		aliyundrive.DriverName,
		thunder.DriverName,
		thunder.ExpertDriverName,
	}
	for _, drv := range allDrivers {
		origins := strings.Join(NativeCaptureOrigins(drv), ",")
		if strings.Contains(strings.ToLower(origins), "oplist.org") {
			t.Fatalf("%s NativeCaptureOrigins 禁止保留 oplist.org: %s", drv, origins)
		}
		targetURL, title := resolveEmbeddedLoginTarget(drv)
		if strings.Contains(strings.ToLower(targetURL), "oplist.org") || strings.Contains(strings.ToLower(title), "oplist") {
			t.Fatalf("%s resolveEmbeddedLoginTarget 禁止指向 oplist.org: url=%s title=%s", drv, targetURL, title)
		}
	}

	restoreEmpty := auth.SetOAuthDefaultsForTest(auth.OAuthDefaults{})
	defer restoreEmpty()

	var openURLCalled atomic.Int32
	srv, _, _ := newS803TestServer(t, func(cfg *Config) {
		cfg.OpenURLFn = func(_ string) error {
			openURLCalled.Add(1)
			return nil
		}
	})

	catResp, catRaw := callS803API(t, srv, http.MethodGet, "/api/drives/connect/catalog", nil)
	if catResp.StatusCode != http.StatusOK {
		t.Fatalf("GET catalog 失败: %d %s", catResp.StatusCode, string(catRaw))
	}
	if strings.Contains(strings.ToLower(string(catRaw)), "oplist") {
		t.Fatalf("catalog 返回绝不可包含 oplist 文案或地址: %s", string(catRaw))
	}
	var cat DriveConnectCatalogResponse
	_ = json.Unmarshal(catRaw, &cat)
	for _, p := range append(cat.Primary, cat.Extended...) {
		if p.RequiresOnlineOptIn {
			t.Fatalf("%s RequiresOnlineOptIn 应为 false，实际为 true", p.Driver)
		}
	}

	for _, drv := range []string{baidu.DriverName, gdrive.DriverName, aliyundrive.DriverName} {
		resp, raw := callS803API(t, srv, http.MethodPost, "/api/oauth-link/start", map[string]any{
			"driver":         drv,
			"use_online_api": true,
			"auto_mount":     false,
		})
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("%s 即使传 use_online_api=true 也不得回退 OpenList 公共页面，期望 400，实际=%d %s", drv, resp.StatusCode, string(raw))
		}
	}

	openResp, _ := callS803API(t, srv, http.MethodPost, "/api/open-url", map[string]any{
		"url": "https://api.oplist.org/",
	})
	if openResp.StatusCode != http.StatusBadRequest || openURLCalled.Load() != 0 {
		t.Fatalf("/api/open-url 必须阻断 oplist.org 跳转: code=%d called=%d", openResp.StatusCode, openURLCalled.Load())
	}
}

func TestAliyunPureGoNativeQRAndVaultOAuth(t *testing.T) {
	aliyundrive.Register()
	ctx := context.Background()

	const (
		aliCID  = "ALI_VAULT_CID_2026"
		aliCSec = "ALI_VAULT_SECRET_NEVER_LEAK_1122"
		aliRT   = "eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9.eyJzdWIiOiJ1c2VyX3M4MDMifQ.sig"
	)

	var pollCount atomic.Int32
	aliMock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/oauth/authorize/qrcode":
			var body struct {
				ClientID     string `json:"client_id"`
				ClientSecret string `json:"client_secret"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body.ClientID != aliCID || body.ClientSecret != aliCSec {
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`{"code":"InvalidClient","message":"bad app"}`))
				return
			}
			_, _ = w.Write([]byte(`{"sid":"sid_ali_s803","qrCodeUrl":"https://www.alipan.com/o/oauth/authorize?sid=sid_ali_s803"}`))
		case "/oauth/qrcode/sid_ali_s803/status":
			switch pollCount.Add(1) {
			case 1:
				_, _ = w.Write([]byte(`{"status":"WaitLogin"}`))
			case 2:
				_, _ = w.Write([]byte(`{"status":"ScanSuccess"}`))
			default:
				_, _ = w.Write([]byte(`{"status":"LoginSuccess","authCode":"ali_code_803"}`))
			}
		case "/oauth/access_token":
			_, _ = w.Write([]byte(`{"access_token":"ali_at_803","refresh_token":"` + aliRT + `"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer aliMock.Close()

	restoreEP := setAliyunQREndpointsForTest(&aliyundrive.QREndpoints{
		APIBaseURL: aliMock.URL,
		HTTPClient: aliMock.Client(),
	})
	defer restoreEP()

	srv, st, v := newS803TestServer(t, nil)

	saveResp, saveRaw := callS803API(t, srv, http.MethodPost, "/api/settings/oauth-apps", map[string]any{
		"driver":        "AliyundriveOpen",
		"client_id":     aliCID,
		"client_secret": aliCSec,
	})
	if saveResp.StatusCode != http.StatusOK {
		t.Fatalf("保存阿里云盘 OAuth 应用失败: %d %s", saveResp.StatusCode, string(saveRaw))
	}

	startResp, startRaw := callS803API(t, srv, http.MethodPost, "/api/drives/connect/start", map[string]any{
		"driver":     "AliyundriveOpen",
		"method":     "native_qr",
		"auto_mount": false,
	})
	if startResp.StatusCode != http.StatusOK {
		t.Fatalf("启动阿里云盘原生扫码失败: %d %s", startResp.StatusCode, string(startRaw))
	}
	if strings.Contains(string(startRaw), aliCSec) {
		t.Fatalf("扫码响应泄漏秘钥: %s", string(startRaw))
	}
	var startDTO DriveConnectSessionDTO
	_ = json.Unmarshal(startRaw, &startDTO)
	if startDTO.Method != "native_qr" || !strings.HasPrefix(startDTO.QRDataURL, "data:image/png;base64,") {
		t.Fatalf("阿里云盘扫码响应异常: %+v", startDTO)
	}

	// 1. waiting -> 2. scanned -> 3. confirmed
	_, st1Raw := callS803API(t, srv, http.MethodGet, "/api/drives/connect/"+startDTO.ConnectID+"/status", nil)
	var st1 DriveConnectSessionDTO
	_ = json.Unmarshal(st1Raw, &st1)
	if st1.State != "waiting" {
		t.Fatalf("首次轮询期望 waiting，实际=%+v", st1)
	}

	_, st2Raw := callS803API(t, srv, http.MethodGet, "/api/drives/connect/"+startDTO.ConnectID+"/status", nil)
	var st2 DriveConnectSessionDTO
	_ = json.Unmarshal(st2Raw, &st2)
	if st2.State != "scanned" {
		t.Fatalf("二次轮询期望 scanned，实际=%+v", st2)
	}

	_, st3Raw := callS803API(t, srv, http.MethodGet, "/api/drives/connect/"+startDTO.ConnectID+"/status", nil)
	var st3 DriveConnectSessionDTO
	_ = json.Unmarshal(st3Raw, &st3)
	if st3.State != "confirmed" || st3.AccountID == "" {
		t.Fatalf("三次轮询期望 confirmed，实际=%+v", st3)
	}

	cred, err := st.GetCredential(ctx, st3.AccountID)
	if err != nil {
		t.Fatal(err)
	}
	plain, err := v.OpenCredential(st3.AccountID, cred.Cipher, cred.Nonce)
	if err != nil {
		t.Fatal(err)
	}
	defer vault.WipeBytes(plain)
	var add map[string]any
	_ = json.Unmarshal(plain, &add)
	if add["refresh_token"] != aliRT || add["use_online_api"] != false || add["client_id"] != aliCID || add["client_secret"] != aliCSec {
		t.Fatalf("阿里云盘入库凭据异常: %+v", add)
	}
}

func TestBaiduVaultOAuthNativeDeviceQR(t *testing.T) {
	baidu.Register()
	restoreEmpty := auth.SetOAuthDefaultsForTest(auth.OAuthDefaults{})
	defer restoreEmpty()

	const (
		bdCID  = "BD_VAULT_CID_S803"
		bdCSec = "BD_VAULT_SECRET_S803_999"
	)

	bdMock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/device/code":
			if r.URL.Query().Get("client_id") != bdCID {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"error":"invalid_client"}`))
				return
			}
			_, _ = w.Write([]byte(`{"device_code":"dev_vault_1","user_code":"XY12","verification_url":"https://openapi.baidu.com/device","interval":2}`))
		case "/token":
			_, _ = w.Write([]byte(`{"access_token":"bd_vault_at","refresh_token":"bd_vault_rt_123456"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer bdMock.Close()

	srv, st, v := newS803TestServer(t, func(cfg *Config) {
		cfg.BaiduDeviceEndpoint = bdMock.URL + "/device/code"
		cfg.BaiduTokenEndpoint = bdMock.URL + "/token"
	})

	if resp, _ := callS803API(t, srv, http.MethodPost, "/api/settings/oauth-apps", map[string]any{
		"driver":        "BaiduNetdisk",
		"client_id":     bdCID,
		"client_secret": bdCSec,
	}); resp.StatusCode != http.StatusOK {
		t.Fatalf("保存百度 OAuth 失败: %d", resp.StatusCode)
	}

	startResp, startRaw := callS803API(t, srv, http.MethodPost, "/api/drives/connect/start", map[string]any{
		"driver":     "BaiduNetdisk",
		"method":     "native_qr",
		"auto_mount": false,
	})
	if startResp.StatusCode != http.StatusOK {
		t.Fatalf("Vault 凭据启动百度扫码失败: %d %s", startResp.StatusCode, string(startRaw))
	}
	var startDTO DriveConnectSessionDTO
	_ = json.Unmarshal(startRaw, &startDTO)
	if startDTO.Method != "native_qr" || !startDTO.UsedPrivateOAuth || !strings.HasPrefix(startDTO.QRDataURL, "data:image/png;base64,") {
		t.Fatalf("百度扫码返回异常: %+v", startDTO)
	}

	_, stRaw := callS803API(t, srv, http.MethodGet, "/api/drives/connect/"+startDTO.ConnectID+"/status", nil)
	var stDTO DriveConnectSessionDTO
	_ = json.Unmarshal(stRaw, &stDTO)
	if stDTO.State != "confirmed" || stDTO.AccountID == "" {
		t.Fatalf("百度扫码期望 confirmed，实际=%+v", stDTO)
	}

	cred, _ := st.GetCredential(context.Background(), stDTO.AccountID)
	plain, _ := v.OpenCredential(stDTO.AccountID, cred.Cipher, cred.Nonce)
	defer vault.WipeBytes(plain)
	var add map[string]any
	_ = json.Unmarshal(plain, &add)
	if add["download_api"] != "official" || add["use_online_api"] != false || add["refresh_token"] != "bd_vault_rt_123456" {
		t.Fatalf("百度入库凭据异常: %+v", add)
	}
}

func TestHeadlessQRWebViewIPCUpdateAndSealing(t *testing.T) {
	yun139.Register()
	wopan.Register()
	thunder.Register()

	var specMu sync.Mutex
	var specs []LoginHelperSpec
	srv, _, _ := newS803TestServer(t, func(cfg *Config) {
		cfg.SpawnHelperFn = func(spec LoginHelperSpec) error {
			specMu.Lock()
			specs = append(specs, spec)
			specMu.Unlock()
			return nil
		}
	})

	lastSpec := func() LoginHelperSpec {
		specMu.Lock()
		defer specMu.Unlock()
		return specs[len(specs)-1]
	}

	postIPC := func(spec LoginHelperSpec, payload map[string]any) (*http.Response, []byte) {
		b, _ := json.Marshal(payload)
		req, _ := http.NewRequest(http.MethodPost, spec.DeliverURL, bytes.NewReader(b))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-RockPan-IPC", spec.IPCKey)
		resp, err := (&http.Client{}).Do(req)
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		return resp, raw
	}

	validPNG := buildTestQRPNGDataURL(t)

	for _, tc := range []struct {
		drv       string
		target    string
		credEvent map[string]any
	}{
		{
			drv:    "139Yun",
			target: "https://yun.139.com/w/",
			credEvent: map[string]any{
				"native_capture": true,
				"provider":       "139Yun",
				"cookies": []map[string]any{
					{"name": "RMKEY", "value": "rm_s803_headless_1122", "domain": "mail.10086.cn", "http_only": true},
				},
			},
		},
		{
			drv:    "WoPan",
			target: "https://pan.wo.cn/",
			credEvent: map[string]any{
				"access_token":  "wopan_s803_access_12345678",
				"refresh_token": "wopan_s803_refresh_99",
			},
		},
		{
			drv:    "Thunder",
			target: "https://pan.xunlei.com/",
			credEvent: map[string]any{
				"login_type":    "refresh_token",
				"refresh_token": "thunder_s803_rt_8899001122",
				"client_id":     "Xqp0kJBXWhwaTpB6",
			},
		},
	} {
		startResp, startRaw := callS803API(t, srv, http.MethodPost, "/api/drives/connect/start", map[string]any{
			"driver":     tc.drv,
			"method":     "webview_scan",
			"auto_mount": false,
		})
		if startResp.StatusCode != http.StatusOK {
			t.Fatalf("%s 启动 HeadlessQR 失败: %d %s", tc.drv, startResp.StatusCode, string(startRaw))
		}
		var startDTO DriveConnectSessionDTO
		_ = json.Unmarshal(startRaw, &startDTO)
		spec := lastSpec()
		if !spec.HeadlessQR || spec.TargetURL != tc.target {
			t.Fatalf("%s HeadlessQR 或 TargetURL 异常: %+v", tc.drv, spec)
		}

		// 非法图像载荷必须被 400 拦截
		badResp, _ := postIPC(spec, map[string]any{
			"event":       "qr_update",
			"qr_data_url": "javascript:alert(1)",
			"scan_state":  "waiting",
		})
		if badResp.StatusCode != http.StatusBadRequest {
			t.Fatalf("%s 非法二维码 DataURL 期望 400，实际=%d", tc.drv, badResp.StatusCode)
		}

		// 推送合法活体二维码更新
		qrResp, qrRaw := postIPC(spec, map[string]any{
			"event":       "qr_update",
			"qr_data_url": validPNG,
			"scan_state":  "waiting",
		})
		if qrResp.StatusCode != http.StatusOK {
			t.Fatalf("%s 推送 qr_update 失败: %d %s", tc.drv, qrResp.StatusCode, string(qrRaw))
		}
		_, s1Raw := callS803API(t, srv, http.MethodGet, "/api/drives/connect/"+startDTO.ConnectID+"/status", nil)
		var s1 DriveConnectSessionDTO
		_ = json.Unmarshal(s1Raw, &s1)
		if s1.QRDataURL != validPNG || s1.State != "waiting" {
			t.Fatalf("%s 轮询未拿到实时二维码: %+v", tc.drv, s1)
		}

		// 推送已扫码确认中状态
		_, _ = postIPC(spec, map[string]any{
			"event":       "qr_update",
			"qr_data_url": validPNG,
			"scan_state":  "scanned",
		})
		_, s2Raw := callS803API(t, srv, http.MethodGet, "/api/drives/connect/"+startDTO.ConnectID+"/status", nil)
		var s2 DriveConnectSessionDTO
		_ = json.Unmarshal(s2Raw, &s2)
		if s2.State != "scanned" {
			t.Fatalf("%s 轮询期望 scanned，实际=%+v", tc.drv, s2)
		}

		// 最终回传凭据并加密入库
		finResp, finRaw := postIPC(spec, tc.credEvent)
		if finResp.StatusCode != http.StatusOK {
			t.Fatalf("%s 回传最终凭据失败: %d %s", tc.drv, finResp.StatusCode, string(finRaw))
		}
		_, s3Raw := callS803API(t, srv, http.MethodGet, "/api/drives/connect/"+startDTO.ConnectID+"/status", nil)
		var s3 DriveConnectSessionDTO
		_ = json.Unmarshal(s3Raw, &s3)
		if s3.State != "confirmed" || s3.AccountID == "" {
			t.Fatalf("%s 最终状态期望 confirmed，实际=%+v", tc.drv, s3)
		}
	}
}

func TestGoogleDriveOptionalProxyAndDirectQR(t *testing.T) {
	gdrive.Register()
	restoreEmpty := auth.SetOAuthDefaultsForTest(auth.OAuthDefaults{})
	defer restoreEmpty()

	const (
		gdCID  = "GD_VAULT_CID_S803"
		gdCSec = "GD_VAULT_SECRET_S803_888"
	)

	gTokenMock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"gd_s803_at","refresh_token":"gd_s803_rt_secret"}`))
	}))
	defer gTokenMock.Close()

	var detectFound atomic.Bool
	var openBrowserHits atomic.Int32
	srv, st, _ := newS803TestServer(t, func(cfg *Config) {
		cfg.GoogleTokenEndpoint = gTokenMock.URL
		cfg.OAuthHTTPClient = gTokenMock.Client()
		cfg.OpenURLFn = func(_ string) error {
			openBrowserHits.Add(1)
			return nil
		}
		cfg.ProxyDetectFn = func(_ context.Context) auth.ProxyDetectResult {
			if !detectFound.Load() {
				return auth.ProxyDetectResult{Found: false}
			}
			return auth.ProxyDetectResult{Found: true, Recommended: "http://127.0.0.1:7897", LatencyMs: 4}
		}
	})

	if resp, _ := callS803API(t, srv, http.MethodPost, "/api/settings/oauth-apps", map[string]any{
		"driver":        "GoogleDrive",
		"client_id":     gdCID,
		"client_secret": gdCSec,
	}); resp.StatusCode != http.StatusOK {
		t.Fatalf("保存 Google OAuth 失败: %d", resp.StatusCode)
	}

	// 1. 无任何可用代理时（Found=false），Google Drive 必须正常返回 200 直连二维码与授权链接，绝不返回 400
	detectFound.Store(false)
	respDirect, rawDirect := callS803API(t, srv, http.MethodPost, "/api/drives/connect/start", map[string]any{
		"driver":       "GoogleDrive",
		"method":       "oauth_browser",
		"auto_mount":   false,
		"open_browser": false,
	})
	if respDirect.StatusCode != http.StatusOK {
		t.Fatalf("无代理时 GoogleDrive 应允许直连返回 200，实际=%d %s", respDirect.StatusCode, string(rawDirect))
	}
	if openBrowserHits.Load() != 0 {
		t.Fatalf("未传 open_browser=true 时不得自动弹出外部浏览器")
	}
	var dtoDirect DriveConnectSessionDTO
	_ = json.Unmarshal(rawDirect, &dtoDirect)
	if dtoDirect.ProxyURL != "" || !strings.HasPrefix(dtoDirect.AuthURL, "https://accounts.google.com/o/oauth2/v2/auth") || !strings.HasPrefix(dtoDirect.QRDataURL, "data:image/png;base64,") {
		t.Fatalf("Google 直连响应异常: %+v", dtoDirect)
	}

	// /api/oauth-link/start 同样不返回 400
	olinkResp, _ := callS803API(t, srv, http.MethodPost, "/api/oauth-link/start", map[string]any{
		"driver":     "GoogleDrive",
		"auto_mount": false,
	})
	if olinkResp.StatusCode != http.StatusOK {
		t.Fatalf("无代理时 /api/oauth-link/start 期望 200，实际=%d", olinkResp.StatusCode)
	}

	// 2. 即使本机存在代理，显式传入 use_proxy=false 也必须强制直连
	detectFound.Store(true)
	useProxyFalse := false
	respForceDirect, rawForceDirect := callS803API(t, srv, http.MethodPost, "/api/drives/connect/start", map[string]any{
		"driver":     "GoogleDrive",
		"method":     "oauth_browser",
		"use_proxy":  &useProxyFalse,
		"proxy":      "http://127.0.0.1:7897",
		"auto_mount": false,
	})
	if respForceDirect.StatusCode != http.StatusOK {
		t.Fatalf("use_proxy=false 启动失败: %d %s", respForceDirect.StatusCode, string(rawForceDirect))
	}
	var dtoForceDirect DriveConnectSessionDTO
	_ = json.Unmarshal(rawForceDirect, &dtoForceDirect)
	if dtoForceDirect.ProxyURL != "" || dtoForceDirect.ProxyAutoDetected {
		t.Fatalf("use_proxy=false 时必须忽略代理保持直连: %+v", dtoForceDirect)
	}

	// 3. 显式传入 use_proxy=true + 自定义代理并完成回调换码，校验账号落盘代理
	useProxyTrue := true
	const customProxy = "socks5://127.0.0.1:10808"
	respProxied, rawProxied := callS803API(t, srv, http.MethodPost, "/api/drives/connect/start", map[string]any{
		"driver":     "GoogleDrive",
		"method":     "oauth_browser",
		"use_proxy":  &useProxyTrue,
		"proxy":      customProxy,
		"auto_mount": false,
	})
	if respProxied.StatusCode != http.StatusOK {
		t.Fatalf("use_proxy=true 启动失败: %d %s", respProxied.StatusCode, string(rawProxied))
	}
	var dtoProxied DriveConnectSessionDTO
	_ = json.Unmarshal(rawProxied, &dtoProxied)
	if dtoProxied.ProxyURL != customProxy {
		t.Fatalf("期望 proxy_url=%q，实际=%q", customProxy, dtoProxied.ProxyURL)
	}

	authU, _ := url.Parse(dtoProxied.AuthURL)
	stateParam := authU.Query().Get("state")
	cbResp, err := (&http.Client{}).Get(dtoProxied.RedirectURI + "?code=gd_code_s803&state=" + url.QueryEscape(stateParam))
	if err != nil {
		t.Fatal(err)
	}
	_ = cbResp.Body.Close()
	if cbResp.StatusCode != http.StatusOK {
		t.Fatalf("回调换码失败: %d", cbResp.StatusCode)
	}

	_, stRaw := callS803API(t, srv, http.MethodGet, "/api/drives/connect/"+dtoProxied.ConnectID+"/status", nil)
	var stDTO DriveConnectSessionDTO
	_ = json.Unmarshal(stRaw, &stDTO)
	if stDTO.State != "confirmed" || stDTO.AccountID == "" {
		t.Fatalf("期望 confirmed，实际=%+v", stDTO)
	}
	acc, err := st.GetAccount(context.Background(), stDTO.AccountID)
	if err != nil || acc.Proxy != customProxy {
		t.Fatalf("Google 账号应持久化所选代理 %q，实际=%+v err=%v", customProxy, acc, err)
	}
}

func TestBaiduZeroConfigPassportQRAndWoPanNativeQR(t *testing.T) {
	baidu.Register()
	wopan.Register()
	restoreEmpty := auth.SetOAuthDefaultsForTest(auth.OAuthDefaults{})
	defer restoreEmpty()

	rawQRPNG := []byte("\x89PNG\r\n\x1a\napi-test-qr-img")
	rawQRB64 := base64.StdEncoding.EncodeToString(rawQRPNG)
	var bdStep, wpStep atomic.Int32
	var bdMock *httptest.Server
	bdMock = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v2/api/getqrcode":
			host := strings.TrimPrefix(bdMock.URL, "http://")
			_, _ = w.Write([]byte(`{"errno":0,"sign":"bd-api-sign","imgurl":"` + host + `/qr.png"}`))
		case "/qr.png":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(rawQRPNG)
		case "/channel/unicast":
			if bdStep.Add(1) == 1 {
				_, _ = w.Write([]byte(`{"errno":0,"channel_v":"{\"status\":1}"}`))
				return
			}
			_, _ = w.Write([]byte(`{"errno":0,"channel_v":"{\"status\":0,\"v\":\"bd-ticket-s8\"}"}`))
		case "/v3/login/main/qrbdusslogin":
			http.SetCookie(w, &http.Cookie{Name: "BDUSS", Value: "bduss_api_secret_ok", Path: "/"})
			_, _ = w.Write([]byte(`{"errInfo":{"no":"0"}}`))
		case "/disk/main":
			http.SetCookie(w, &http.Cookie{Name: "STOKEN", Value: "stoken_api_secret_ok", Path: "/"})
			_, _ = w.Write([]byte(`ok`))
		case "/api/gettemplatevariable":
			_, _ = w.Write([]byte(`{"errno":0,"result":{"bdstoken":"bdstoken_api_ok","username":"百度免密测试"}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer bdMock.Close()

	wpMock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("X-YP-Client-Id"); got != "1001000021" {
			t.Fatalf("WoPan 扫码 X-YP-Client-Id 期望 %q，实际 %q", "1001000021", got)
		}
		if got := r.Header.Get("client-id"); got != "1001000021" {
			t.Fatalf("WoPan 扫码 client-id 期望 %q，实际 %q", "1001000021", got)
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/QRCode/generate":
			_, _ = w.Write([]byte(`{"meta":{"code":"200","message":"ok"},"result":{"image":"` + rawQRB64 + `","uuid":"wp-api-uuid"}}`))
		case "/QRCode/query":
			if wpStep.Add(1) == 1 {
				_, _ = w.Write([]byte(`{"meta":{"code":"200","message":"ok"},"result":{"state":2}}`))
				return
			}
			_, _ = w.Write([]byte(`{"meta":{"code":"200","message":"ok"},"result":{"state":3,"token":"wopan_api_access_12345678","refreshToken":"wopan_api_refresh_87654321"}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer wpMock.Close()

	srv, st, v := newS803TestServer(t, func(cfg *Config) {
		cfg.BaiduWebQREndpoints = &baidu.WebQREndpoints{
			GetQRCodeURL:   bdMock.URL + "/v2/api/getqrcode",
			UnicastURL:     bdMock.URL + "/channel/unicast",
			QRLoginURL:     bdMock.URL + "/v3/login/main/qrbdusslogin",
			PanMainURL:     bdMock.URL + "/disk/main",
			TplVarURL:      bdMock.URL + "/api/gettemplatevariable",
			AllowedImgHost: "127.0.0.1",
			HTTPClient:     bdMock.Client(),
		}
		cfg.WoPanQREndpoints = &wopan.QREndpoints{
			GenerateURL: wpMock.URL + "/QRCode/generate",
			QueryURL:    wpMock.URL + "/QRCode/query",
			HTTPClient:  wpMock.Client(),
		}
	})

	// 1. 百度网盘：无任何 OAuth 配置下直接 method=native_qr 出码并闭环入库。
	bdStartResp, bdStartRaw := callS803API(t, srv, http.MethodPost, "/api/drives/connect/start", map[string]any{
		"driver":     "BaiduNetdisk",
		"method":     "native_qr",
		"auto_mount": false,
	})
	if bdStartResp.StatusCode != http.StatusOK {
		t.Fatalf("百度免 OAuth 扫码启动失败: %d %s", bdStartResp.StatusCode, string(bdStartRaw))
	}
	var bdStartDTO DriveConnectSessionDTO
	_ = json.Unmarshal(bdStartRaw, &bdStartDTO)
	if bdStartDTO.Method != "native_qr" || bdStartDTO.UsedPrivateOAuth || !strings.HasPrefix(bdStartDTO.QRDataURL, "data:image/png;base64,") {
		t.Fatalf("百度免密扫码启动返回异常: %+v", bdStartDTO)
	}

	var bdSt DriveConnectSessionDTO
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		_, stRaw := callS803API(t, srv, http.MethodGet, "/api/drives/connect/"+bdStartDTO.ConnectID+"/status", nil)
		if strings.Contains(string(stRaw), "bduss_api_secret_ok") || strings.Contains(string(stRaw), "stoken_api_secret_ok") {
			t.Fatalf("状态响应泄漏明文百度 Cookie: %s", string(stRaw))
		}
		_ = json.Unmarshal(stRaw, &bdSt)
		if bdSt.State == "confirmed" {
			break
		}
		time.Sleep(30 * time.Millisecond)
	}
	if bdSt.State != "confirmed" || bdSt.AccountID == "" {
		t.Fatalf("百度免密扫码未确认入库: %+v", bdSt)
	}
	bdCred, _ := st.GetCredential(context.Background(), bdSt.AccountID)
	bdPlain, _ := v.OpenCredential(bdSt.AccountID, bdCred.Cipher, bdCred.Nonce)
	var bdAdd map[string]any
	_ = json.Unmarshal(bdPlain, &bdAdd)
	if bdAdd["auth_mode"] != "web_cookie" || bdAdd["bduss"] != "bduss_api_secret_ok" || bdAdd["download_api"] != "official" {
		t.Fatalf("百度免密加密入库凭据异常: %+v", bdAdd)
	}

	// 2. 联通云盘：method=native_qr 纯 Go 直出扫码并加密入库。
	wpStartResp, wpStartRaw := callS803API(t, srv, http.MethodPost, "/api/drives/connect/start", map[string]any{
		"driver":     "WoPan",
		"method":     "native_qr",
		"auto_mount": false,
	})
	if wpStartResp.StatusCode != http.StatusOK {
		t.Fatalf("联通纯 Go 扫码启动失败: %d %s", wpStartResp.StatusCode, string(wpStartRaw))
	}
	var wpStartDTO DriveConnectSessionDTO
	_ = json.Unmarshal(wpStartRaw, &wpStartDTO)
	if wpStartDTO.Method != "native_qr" || !strings.HasPrefix(wpStartDTO.QRDataURL, "data:image/png;base64,") {
		t.Fatalf("联通扫码启动返回异常: %+v", wpStartDTO)
	}

	_, s1Raw := callS803API(t, srv, http.MethodGet, "/api/drives/connect/"+wpStartDTO.ConnectID+"/status", nil)
	var wpSt1 DriveConnectSessionDTO
	_ = json.Unmarshal(s1Raw, &wpSt1)
	if wpSt1.State != "scanned" {
		t.Fatalf("联通第 1 次轮询期望 scanned，实际=%+v", wpSt1)
	}

	_, s2Raw := callS803API(t, srv, http.MethodGet, "/api/drives/connect/"+wpStartDTO.ConnectID+"/status", nil)
	if strings.Contains(string(s2Raw), "wopan_api_access_12345678") || strings.Contains(string(s2Raw), "wopan_api_refresh_87654321") {
		t.Fatalf("联通状态接口泄漏明文令牌: %s", string(s2Raw))
	}
	var wpSt2 DriveConnectSessionDTO
	_ = json.Unmarshal(s2Raw, &wpSt2)
	if wpSt2.State != "confirmed" || wpSt2.AccountID == "" {
		t.Fatalf("联通第 2 次轮询期望 confirmed，实际=%+v", wpSt2)
	}
	wpCred, _ := st.GetCredential(context.Background(), wpSt2.AccountID)
	wpPlain, _ := v.OpenCredential(wpSt2.AccountID, wpCred.Cipher, wpCred.Nonce)
	var wpAdd map[string]any
	_ = json.Unmarshal(wpPlain, &wpAdd)
	if wpAdd["access_token"] != "wopan_api_access_12345678" || wpAdd["refresh_token"] != "wopan_api_refresh_87654321" || wpAdd["root_folder_id"] != "0" {
		t.Fatalf("联通纯 Go 扫码加密入库凭据异常: %+v", wpAdd)
	}
}

func TestGoogleDriveBrowserOAuthCallbackSuccessCancelAndOpenURL(t *testing.T) {
	gdrive.Register()
	restoreEmpty := auth.SetOAuthDefaultsForTest(auth.OAuthDefaults{})
	defer restoreEmpty()

	const (
		gdCID  = "GD_BROWSER_CID_TEST"
		gdCSec = "GD_BROWSER_SECRET_TEST_123"
	)

	gTokenMock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"gd_browser_at","refresh_token":"gd_browser_rt_ok"}`))
	}))
	defer gTokenMock.Close()

	var openedMu sync.Mutex
	var openedURLs []string
	srv, st, v := newS803TestServer(t, func(cfg *Config) {
		cfg.GoogleTokenEndpoint = gTokenMock.URL
		cfg.OAuthHTTPClient = gTokenMock.Client()
		cfg.OpenURLFn = func(target string) error {
			openedMu.Lock()
			openedURLs = append(openedURLs, target)
			openedMu.Unlock()
			return nil
		}
	})

	if resp, _ := callS803API(t, srv, http.MethodPost, "/api/settings/oauth-apps", map[string]any{
		"driver":        "GoogleDrive",
		"client_id":     gdCID,
		"client_secret": gdCSec,
	}); resp.StatusCode != http.StatusOK {
		t.Fatalf("保存 Google OAuth 失败: %d", resp.StatusCode)
	}

	// 1. 验证点击式 /api/open-url 允许官方授权地址与 Google Cloud 控制台地址，但继续拦截 oplist.org。
	for _, allowed := range []string{
		"https://accounts.google.com/o/oauth2/v2/auth?client_id=test&scope=drive",
		"https://console.cloud.google.com/apis/credentials",
	} {
		r, body := callS803API(t, srv, http.MethodPost, "/api/open-url", map[string]any{"url": allowed})
		if r.StatusCode != http.StatusOK {
			t.Fatalf("合法官方地址 %s 期望 200，实际=%d %s", allowed, r.StatusCode, string(body))
		}
	}
	if r, _ := callS803API(t, srv, http.MethodPost, "/api/open-url", map[string]any{"url": "https://api.oplist.org/"}); r.StatusCode != http.StatusBadRequest {
		t.Fatalf("oplist.org 地址必须仍被 400 拦截，实际=%d", r.StatusCode)
	}
	openedMu.Lock()
	if len(openedURLs) != 2 {
		openedMu.Unlock()
		t.Fatalf("期望触发 2 次 OpenURLFn，实际=%v", openedURLs)
	}
	openedMu.Unlock()

	// 2. 启动 Google Drive 会话，模拟成功回调（携带 rockpan://oauth-done 返回页）与入库。
	useProxyFalse := false
	st1Resp, st1Raw := callS803API(t, srv, http.MethodPost, "/api/drives/connect/start", map[string]any{
		"driver":     "GoogleDrive",
		"method":     "oauth_browser",
		"use_proxy":  &useProxyFalse,
		"auto_mount": false,
	})
	if st1Resp.StatusCode != http.StatusOK {
		t.Fatalf("启动 Google OAuth 失败: %d %s", st1Resp.StatusCode, string(st1Raw))
	}
	var dto1 DriveConnectSessionDTO
	_ = json.Unmarshal(st1Raw, &dto1)
	u1, _ := url.Parse(dto1.AuthURL)
	state1 := u1.Query().Get("state")

	cbOK, err := (&http.Client{}).Get(dto1.RedirectURI + "?state=" + url.QueryEscape(state1) + "&code=ok_code")
	if err != nil {
		t.Fatal(err)
	}
	cbOKRaw, _ := io.ReadAll(cbOK.Body)
	_ = cbOK.Body.Close()
	if cbOK.StatusCode != http.StatusOK || !strings.Contains(string(cbOKRaw), "rockpan://oauth-done") {
		t.Fatalf("成功回调页应返回 200 且包含 rockpan://oauth-done，实际 code=%d body=%s", cbOK.StatusCode, string(cbOKRaw))
	}

	_, pollOKRaw := callS803API(t, srv, http.MethodGet, "/api/drives/connect/"+dto1.ConnectID+"/status", nil)
	var pollOK DriveConnectSessionDTO
	_ = json.Unmarshal(pollOKRaw, &pollOK)
	if pollOK.State != "confirmed" || pollOK.AccountID == "" {
		t.Fatalf("成功回调后期望 confirmed，实际=%+v", pollOK)
	}
	cred, _ := st.GetCredential(context.Background(), pollOK.AccountID)
	plain, _ := v.OpenCredential(pollOK.AccountID, cred.Cipher, cred.Nonce)
	var savedAdd map[string]any
	_ = json.Unmarshal(plain, &savedAdd)
	if savedAdd["refresh_token"] != "gd_browser_rt_ok" || savedAdd["use_online_api"] != false {
		t.Fatalf("Google 浏览器授权入库凭据异常: %+v", savedAdd)
	}

	// 3. 再次启动会话，模拟用户取消授权且附带 XSS 字符的 error_description，验证立即转 error 且 HTML 安全转义。
	st2Resp, st2Raw := callS803API(t, srv, http.MethodPost, "/api/drives/connect/start", map[string]any{
		"driver":     "GoogleDrive",
		"method":     "oauth_browser",
		"use_proxy":  &useProxyFalse,
		"auto_mount": false,
	})
	if st2Resp.StatusCode != http.StatusOK {
		t.Fatalf("启动第二次 Google OAuth 失败: %d %s", st2Resp.StatusCode, string(st2Raw))
	}
	var dto2 DriveConnectSessionDTO
	_ = json.Unmarshal(st2Raw, &dto2)
	u2, _ := url.Parse(dto2.AuthURL)
	state2 := u2.Query().Get("state")

	cbCancel, err := (&http.Client{}).Get(dto2.RedirectURI + "?state=" + url.QueryEscape(state2) + "&error=access_denied&error_description=" + url.QueryEscape("<script>alert(1)</script>"))
	if err != nil {
		t.Fatal(err)
	}
	cbCancelRaw, _ := io.ReadAll(cbCancel.Body)
	_ = cbCancel.Body.Close()
	cbCancelHTML := string(cbCancelRaw)
	if cbCancel.StatusCode != http.StatusOK {
		t.Fatalf("取消授权回调期望 200（供浏览器拉回应用），实际=%d", cbCancel.StatusCode)
	}
	if !strings.Contains(cbCancelHTML, "rockpan://oauth-done") {
		t.Fatalf("取消授权页缺少 rockpan://oauth-done 深链: %s", cbCancelHTML)
	}
	if strings.Contains(cbCancelHTML, "<script>alert(1)</script>") {
		t.Fatalf("安全违规：回调页面未对 error_description 进行 HTML 转义: %s", cbCancelHTML)
	}

	_, pollCancelRaw := callS803API(t, srv, http.MethodGet, "/api/drives/connect/"+dto2.ConnectID+"/status", nil)
	var pollCancel DriveConnectSessionDTO
	_ = json.Unmarshal(pollCancelRaw, &pollCancel)
	if pollCancel.State != "error" || !strings.Contains(pollCancel.Message, "access_denied") {
		t.Fatalf("取消授权后会话状态期望立即置为 error 且含 access_denied，实际=%+v", pollCancel)
	}
}

func TestExtendedDriversConnectS3OneDriveAndPikPak(t *testing.T) {
	s3.Register()
	onedrive.Register()
	pikpak.Register()

	ctx := context.Background()
	srv, st, v := newS803TestServer(t, nil)

	// 1. 验证 Catalog 包含 7 个扩展盘及零 oplist 文案。
	catResp, catRaw := callS803API(t, srv, http.MethodGet, "/api/drives/connect/catalog", nil)
	if catResp.StatusCode != http.StatusOK {
		t.Fatalf("GET catalog 失败: %d %s", catResp.StatusCode, string(catRaw))
	}
	var cat DriveConnectCatalogResponse
	if err := json.Unmarshal(catRaw, &cat); err != nil {
		t.Fatal(err)
	}
	if len(cat.Extended) != 7 {
		t.Fatalf("期望 7 个扩展网盘，实际=%d", len(cat.Extended))
	}
	if strings.Contains(strings.ToLower(string(catRaw)), "oplist") {
		t.Fatalf("catalog 不应出现 oplist 字样: %s", string(catRaw))
	}

	// 2. S3 配置接入：拦截公网明文 HTTP / 元数据 SSRF，放行 HTTPS R2 配置并加密入库。
	badS3, _ := callS803API(t, srv, http.MethodPost, "/api/drives/connect/start", map[string]any{
		"driver":     "S3",
		"method":     "s3_config",
		"auto_mount": false,
		"addition": map[string]any{
			"endpoint":          "http://169.254.169.254/latest",
			"bucket":            "test-bkt",
			"access_key_id":     "ak_test",
			"secret_access_key": "sk_test_12345",
		},
	})
	if badS3.StatusCode != http.StatusBadRequest {
		t.Fatalf("期望拒绝 S3 元数据 SSRF 地址返回 400，实际=%d", badS3.StatusCode)
	}

	okS3, okS3Raw := callS803API(t, srv, http.MethodPost, "/api/drives/connect/start", map[string]any{
		"driver":     "S3",
		"method":     "s3_config",
		"label":      "Cloudflare R2 素材库",
		"root_dir":   "/assets",
		"auto_mount": false,
		"addition": map[string]any{
			"endpoint":            "https://123456.r2.cloudflarestorage.com/",
			"bucket":              "media-bucket",
			"region":              "auto",
			"access_key_id":       "r2_ak_123",
			"secret_access_key":   "r2_sk_secret_12345",
			"list_object_version": "v2",
		},
	})
	if okS3.StatusCode != http.StatusOK {
		t.Fatalf("S3 R2 接入失败: %d %s", okS3.StatusCode, string(okS3Raw))
	}
	var s3Sess DriveConnectSessionDTO
	_ = json.Unmarshal(okS3Raw, &s3Sess)
	if s3Sess.State != "confirmed" || s3Sess.AccountID == "" {
		t.Fatalf("S3 接入会话状态异常: %+v", s3Sess)
	}
	s3Cred, _ := st.GetCredential(ctx, s3Sess.AccountID)
	s3Plain, _ := v.OpenCredential(s3Sess.AccountID, s3Cred.Cipher, s3Cred.Nonce)
	var s3Map map[string]any
	_ = json.Unmarshal(s3Plain, &s3Map)
	if s3Map["root_folder_path"] != "/assets" || s3Map["enable_direct_upload"] != false {
		t.Fatalf("S3 落库字段清洗异常: %+v", s3Map)
	}

	// 3. OneDrive D-010 拦截缺少 client_id/client_secret，通过自建凭据写入成功且强关 use_online_api。
	badOD, _ := callS803API(t, srv, http.MethodPost, "/api/drives/connect/start", map[string]any{
		"driver":     "Onedrive",
		"method":     "onedrive_token",
		"auto_mount": false,
		"addition": map[string]any{
			"refresh_token": "od_rt_missing_app_id",
		},
	})
	if badOD.StatusCode != http.StatusBadRequest {
		t.Fatalf("缺少 OneDrive 自建 Client ID/Secret 应返回 400，实际=%d", badOD.StatusCode)
	}

	okOD, okODRaw := callS803API(t, srv, http.MethodPost, "/api/drives/connect/start", map[string]any{
		"driver":     "Onedrive",
		"method":     "onedrive_token",
		"label":      "Work OneDrive",
		"root_dir":   "/WorkDocs",
		"auto_mount": false,
		"addition": map[string]any{
			"region":        "cn",
			"client_id":     "od_client_123",
			"client_secret": "od_sec_456",
			"refresh_token": "M.R3_BL2.valid_rt_value",
		},
	})
	if okOD.StatusCode != http.StatusOK {
		t.Fatalf("OneDrive 接入失败: %d %s", okOD.StatusCode, string(okODRaw))
	}

	// 4. PikPak 账号密码接入，强制关闭 skip_verification。
	okPK, okPKRaw := callS803API(t, srv, http.MethodPost, "/api/drives/connect/start", map[string]any{
		"driver":     "PikPak",
		"method":     "password",
		"username":   "pk@example.com",
		"password":   "pk_password_value",
		"auto_mount": false,
		"addition": map[string]any{
			"platform": "web",
		},
	})
	if okPK.StatusCode != http.StatusOK {
		t.Fatalf("PikPak 接入失败: %d %s", okPK.StatusCode, string(okPKRaw))
	}
	var pkSess DriveConnectSessionDTO
	_ = json.Unmarshal(okPKRaw, &pkSess)
	pkCred, _ := st.GetCredential(ctx, pkSess.AccountID)
	pkPlain, _ := v.OpenCredential(pkSess.AccountID, pkCred.Cipher, pkCred.Nonce)
	var pkMap map[string]any
	_ = json.Unmarshal(pkPlain, &pkMap)
	if pkMap["skip_verification"] != false || pkMap["platform"] != "web" {
		t.Fatalf("PikPak 落库凭据安全清洗异常: %+v", pkMap)
	}
}

func TestDualPlatformCatalogPriorityAndAndroidWebViewLogin(t *testing.T) {
	baidu.Register()
	yun139.Register()
	wopan.Register()
	cloud189.Register()
	quarkuc.Register()
	aliyundrive.Register()
	thunder.Register()
	gdrive.Register()
	onedrive.Register()
	pikpak.Register()
	s3.Register()

	restoreEmpty := auth.SetOAuthDefaultsForTest(auth.OAuthDefaults{})
	defer restoreEmpty()

	var helperSpawned atomic.Int32
	srv, st, v := newS803TestServer(t, func(cfg *Config) {
		cfg.SpawnHelperFn = func(_ LoginHelperSpec) error {
			helperSpawned.Add(1)
			return nil
		}
	})

	// 1. 校验 desktop vs android 双端默认连接方式矩阵。
	_, deskRaw := callS803API(t, srv, http.MethodGet, "/api/drives/connect/catalog?client=desktop", nil)
	_, andRaw := callS803API(t, srv, http.MethodGet, "/api/drives/connect/catalog?client=android", nil)
	var deskCat, andCat DriveConnectCatalogResponse
	_ = json.Unmarshal(deskRaw, &deskCat)
	_ = json.Unmarshal(andRaw, &andCat)

	byDriver := func(cat DriveConnectCatalogResponse) map[string]DriveConnectProviderDTO {
		m := make(map[string]DriveConnectProviderDTO)
		for _, p := range append(cat.Primary, cat.Extended...) {
			m[p.Driver] = p
		}
		return m
	}
	deskMap := byDriver(deskCat)
	andMap := byDriver(andCat)

	wantDesktopPrimary := map[string]string{
		baidu.DriverName:           "native_qr",
		cloud189.PrimaryDriverName: "native_qr",
		yun139.DriverName:          "webview_scan",
		wopan.DriverName:           "native_qr",
		gdrive.DriverName:          "oauth_browser",
		quarkuc.QuarkDriverName:    "native_qr",
		quarkuc.UCDriverName:       "native_qr",
		aliyundrive.DriverName:    "native_qr",
		thunder.DriverName:        "webview_scan",
		onedrive.DriverName:       "oauth_browser",
		pikpak.DriverName:         "password",
		s3.DriverName:             "s3_config",
	}
	for drv, want := range wantDesktopPrimary {
		if deskMap[drv].PrimaryMethod != want {
			t.Fatalf("desktop %s 默认方式期望 %s，实际=%s", drv, want, deskMap[drv].PrimaryMethod)
		}
	}

	wantAndroidPrimary := map[string]string{
		baidu.DriverName:           "android_webview_login",
		cloud189.PrimaryDriverName: "native_qr",
		yun139.DriverName:          "android_webview_login",
		wopan.DriverName:           "android_webview_login",
		gdrive.DriverName:          "oauth_browser",
		quarkuc.QuarkDriverName:    "android_webview_login",
		quarkuc.UCDriverName:       "android_webview_login",
		aliyundrive.DriverName:    "android_webview_login",
		thunder.DriverName:        "password",
		onedrive.DriverName:       "oauth_browser",
		pikpak.DriverName:         "password",
		s3.DriverName:             "s3_config",
	}
	for drv, want := range wantAndroidPrimary {
		p := andMap[drv]
		if p.PrimaryMethod != want {
			t.Fatalf("android %s 默认方式期望 %s，实际=%s", drv, want, p.PrimaryMethod)
		}
		if p.PrimaryMethod == "webview_scan" {
			t.Fatalf("android %s 不得使用桌面端 webview_scan", drv)
		}
		for _, fb := range p.FallbackMethods {
			if fb.Method == "webview_scan" {
				t.Fatalf("android %s 备选不应出现 webview_scan", drv)
			}
		}
	}

	// 2. 启动安卓百度应用内隔离网页登录，不得派生桌面子进程且应返回 IPC 凭据通道。
	startResp, startRaw := callS803API(t, srv, http.MethodPost, "/api/drives/connect/start", map[string]any{
		"driver":     baidu.DriverName,
		"method":     "android_webview_login",
		"label":      "手机百度盘",
		"root_dir":   "/MobileBackup",
		"auto_mount": false,
	})
	if startResp.StatusCode != http.StatusOK {
		t.Fatalf("启动 android_webview_login 失败: %d %s", startResp.StatusCode, string(startRaw))
	}
	if helperSpawned.Load() != 0 {
		t.Fatalf("android_webview_login 不应派生桌面 --login-helper 子进程")
	}
	var startDTO DriveConnectSessionDTO
	_ = json.Unmarshal(startRaw, &startDTO)
	if startDTO.DeliverURL == "" || startDTO.IPCKey == "" || len(startDTO.CaptureOrigins) == 0 {
		t.Fatalf("android_webview_login 缺少 IPC 回传信息: %+v", startDTO)
	}

	// 2.5 先上报仅含匿名 BAIDUID 的未登录快照，必须返回 202 Accepted 且保持会话 waiting 绝不判死。
	anonPayload, _ := json.Marshal(map[string]any{
		"native_capture": true,
		"provider":       baidu.DriverName,
		"source_url":     "https://pan.baidu.com/",
		"cookies": []map[string]any{
			{"name": "BAIDUID", "value": "ANON_ONLY_123456", "domain": ".baidu.com"},
		},
	})
	anonReq, _ := http.NewRequest(http.MethodPost, startDTO.DeliverURL, bytes.NewReader(anonPayload))
	anonReq.Header.Set("Content-Type", "application/json")
	anonReq.Header.Set("X-RockPan-IPC", startDTO.IPCKey)
	anonResp, err := (&http.Client{}).Do(anonReq)
	if err != nil {
		t.Fatalf("POST 匿名 android IPC 失败: %v", err)
	}
	_ = anonResp.Body.Close()
	if anonResp.StatusCode != http.StatusAccepted {
		t.Fatalf("匿名未登录快照期望返回 202 Accepted，实际=%d", anonResp.StatusCode)
	}
	_, waitingRaw := callS803API(t, srv, http.MethodGet, "/api/drives/connect/"+startDTO.ConnectID+"/status", nil)
	var waitingDTO DriveConnectSessionDTO
	_ = json.Unmarshal(waitingRaw, &waitingDTO)
	if waitingDTO.State != "waiting" {
		t.Fatalf("匿名快照后会话必须保持 waiting，实际=%+v", waitingDTO)
	}

	// 3. 回传百度 Web 登录 BDUSS/STOKEN Cookie，应按 web_cookie 模式加密封存入 Vault。
	bdussSecret := "BAIDU_WEB_BDUSS_SECRET_LONG_1234567890"
	stokenSecret := "BAIDU_WEB_STOKEN_SECRET_654321"
	ipcPayload, _ := json.Marshal(map[string]any{
		"native_capture": true,
		"provider":       baidu.DriverName,
		"source_url":     "https://pan.baidu.com/",
		"cookies": []map[string]any{
			{"name": "BDUSS", "value": bdussSecret, "domain": ".baidu.com", "http_only": true},
			{"name": "STOKEN", "value": stokenSecret, "domain": "pan.baidu.com", "http_only": true},
		},
	})
	ipcReq, _ := http.NewRequest(http.MethodPost, startDTO.DeliverURL, bytes.NewReader(ipcPayload))
	ipcReq.Header.Set("Content-Type", "application/json")
	ipcReq.Header.Set("X-RockPan-IPC", startDTO.IPCKey)
	ipcResp, err := (&http.Client{}).Do(ipcReq)
	if err != nil {
		t.Fatalf("POST android IPC 失败: %v", err)
	}
	_ = ipcResp.Body.Close()
	if ipcResp.StatusCode != http.StatusOK {
		t.Fatalf("POST android IPC 状态码异常: %d", ipcResp.StatusCode)
	}

	pollResp, pollRaw := callS803API(t, srv, http.MethodGet, "/api/drives/connect/"+startDTO.ConnectID+"/status", nil)
	if pollResp.StatusCode != http.StatusOK {
		t.Fatalf("轮询 android_webview_login 状态失败: %d %s", pollResp.StatusCode, string(pollRaw))
	}
	if strings.Contains(string(pollRaw), bdussSecret) || strings.Contains(string(pollRaw), stokenSecret) {
		t.Fatalf("状态接口不得泄漏 BDUSS/STOKEN 明文: %s", string(pollRaw))
	}
	var pollDTO DriveConnectSessionDTO
	_ = json.Unmarshal(pollRaw, &pollDTO)
	if pollDTO.State != "confirmed" || pollDTO.AccountID == "" {
		t.Fatalf("期望确认入库，实际=%+v", pollDTO)
	}
	ctx := context.Background()
	cred, _ := st.GetCredential(ctx, pollDTO.AccountID)
	plain, err := v.OpenCredential(pollDTO.AccountID, cred.Cipher, cred.Nonce)
	if err != nil {
		t.Fatalf("解封百度网页会话凭据失败: %v", err)
	}
	var addMap map[string]any
	_ = json.Unmarshal(plain, &addMap)
	if addMap["auth_mode"] != "web_cookie" || addMap["bduss"] != bdussSecret || addMap["root_folder_path"] != "/MobileBackup" {
		t.Fatalf("百度 web_cookie 入库字段异常: %+v", addMap)
	}

	// 4. 配置百度内置 Worker 时，安卓端仍优先更稳定的应用内官方网页登录，且备选保留 oauth_browser。
	restoreWorker := auth.SetOAuthDefaultsForTest(auth.OAuthDefaults{
		WorkerURL: "https://worker.example.workers.dev",
		Baidu:     auth.OAuthAppConfig{ClientID: "BD_PUB_CID_999"},
	})
	defer restoreWorker()
	_, andWorkerRaw := callS803API(t, srv, http.MethodGet, "/api/drives/connect/catalog?client=android", nil)
	var andWorkerCat DriveConnectCatalogResponse
	_ = json.Unmarshal(andWorkerRaw, &andWorkerCat)
	bdProv := byDriver(andWorkerCat)[baidu.DriverName]
	if bdProv.PrimaryMethod != "android_webview_login" {
		t.Fatalf("注入 OAuth Worker 后安卓百度应仍优先 android_webview_login，实际=%s", bdProv.PrimaryMethod)
	}
	hasOAuthFallback := false
	for _, fb := range bdProv.FallbackMethods {
		if fb.Method == "oauth_browser" {
			hasOAuthFallback = true
			break
		}
	}
	if !hasOAuthFallback {
		t.Fatalf("安卓百度备选应包含 oauth_browser: %+v", bdProv.FallbackMethods)
	}
}

func TestOneDriveOAuthBrowserWorkerFlow(t *testing.T) {
	onedrive.Register()
	ctx := context.Background()

	var sawProvider atomic.Value
	workerSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/exchange" {
			http.NotFound(w, r)
			return
		}
		var body map[string]string
		_ = json.NewDecoder(r.Body).Decode(&body)
		sawProvider.Store(body["provider"])
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"access_token":"od_wk_at_ok","refresh_token":"M.R3_BL2.worker_refresh_999","expires_in":3600}`)
	}))
	defer workerSrv.Close()

	restore := auth.SetOAuthDefaultsForTest(auth.OAuthDefaults{
		WorkerURL: workerSrv.URL,
		OneDrive:  auth.OAuthAppConfig{ClientID: "OD_CLIENT_ID_2026"},
	})
	defer restore()

	srv, st, v := newS803TestServer(t, func(cfg *Config) {
		cfg.OAuthHTTPClient = workerSrv.Client()
	})

	startResp, startRaw := callS803API(t, srv, http.MethodPost, "/api/drives/connect/start", map[string]any{
		"driver":     onedrive.DriverName,
		"method":     "oauth_browser",
		"region":     "cn",
		"root_dir":   "/WorkOD",
		"auto_mount": false,
	})
	if startResp.StatusCode != http.StatusOK {
		t.Fatalf("启动 OneDrive oauth_browser 失败: %d %s", startResp.StatusCode, string(startRaw))
	}
	var startDTO DriveConnectSessionDTO
	_ = json.Unmarshal(startRaw, &startDTO)
	if !strings.Contains(startDTO.AuthURL, "login.chinacloudapi.cn") || startDTO.RedirectURI == "" {
		t.Fatalf("OneDrive CN 区域授权 URL 异常: %+v", startDTO)
	}

	uParsed, err := url.Parse(startDTO.AuthURL)
	if err != nil {
		t.Fatal(err)
	}
	stateVal := uParsed.Query().Get("state")
	cbResp, err := http.Get(startDTO.RedirectURI + "?code=od_auth_code_123&state=" + url.QueryEscape(stateVal))
	if err != nil {
		t.Fatalf("模拟回调 OneDrive 监听失败: %v", err)
	}
	_ = cbResp.Body.Close()

	pollResp, pollRaw := callS803API(t, srv, http.MethodGet, "/api/drives/connect/"+startDTO.ConnectID+"/status", nil)
	if pollResp.StatusCode != http.StatusOK {
		t.Fatalf("轮询 OneDrive OAuth 状态失败: %d %s", pollResp.StatusCode, string(pollRaw))
	}
	var pollDTO DriveConnectSessionDTO
	_ = json.Unmarshal(pollRaw, &pollDTO)
	if pollDTO.State != "confirmed" || pollDTO.AccountID == "" {
		t.Fatalf("OneDrive OAuth 期望 confirmed，实际=%+v", pollDTO)
	}
	if gotProv, _ := sawProvider.Load().(string); gotProv != "onedrive:cn" {
		t.Fatalf("Worker 期望收到 provider=onedrive:cn，实际=%q", gotProv)
	}
	cred, _ := st.GetCredential(ctx, pollDTO.AccountID)
	plain, _ := v.OpenCredential(pollDTO.AccountID, cred.Cipher, cred.Nonce)
	var addMap map[string]any
	_ = json.Unmarshal(plain, &addMap)
	if addMap["region"] != "cn" || addMap["use_online_api"] != true || addMap["root_folder_path"] != "/WorkOD" {
		t.Fatalf("OneDrive Worker 授权入库异常: %+v", addMap)
	}
}
