package api

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"image"
	"image/color"
	"image/png"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/lcq3327/rockpan/core/auth"
	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/driver/aliyundrive"
	"github.com/lcq3327/rockpan/core/driver/baidu"
	"github.com/lcq3327/rockpan/core/driver/cloud189"
	"github.com/lcq3327/rockpan/core/driver/fakedriver"
	"github.com/lcq3327/rockpan/core/driver/gdrive"
	"github.com/lcq3327/rockpan/core/driver/quarkuc"
	"github.com/lcq3327/rockpan/core/driver/thunder"
	webdavdrv "github.com/lcq3327/rockpan/core/driver/webdav"
	"github.com/lcq3327/rockpan/core/driver/wopan"
	"github.com/lcq3327/rockpan/core/driver/yun139"
	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/gw"
	"github.com/lcq3327/rockpan/core/platform"
	"github.com/lcq3327/rockpan/core/share"
	"github.com/lcq3327/rockpan/core/store"
	"github.com/lcq3327/rockpan/core/vault"
	"github.com/lcq3327/rockpan/core/version"
	"github.com/lcq3327/rockpan/core/vfs"
	"github.com/lcq3327/rockpan/core/xfer"
	qrcodegen "github.com/skip2/go-qrcode"
)

func TestAPISecurityAndZeroPlaintextCredentialLeak(t *testing.T) {
	yun139.Register()
	wopan.Register()
	cloud189.Register()
	baidu.Register()
	gdrive.Register()

	ctx := context.Background()
	tmp := t.TempDir()
	dbPath := filepath.Join(tmp, "rockpan.db")
	st, err := store.Open(ctx, dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	v := vault.New(nil)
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

	mgr, err := driver.NewManager(driver.ManagerConfig{
		DataDir: tmp,
		TempDir: tmp,
		Store:   st,
		Vault:   v,
	})
	if err != nil {
		t.Fatal(err)
	}
	vfsInst := vfs.New(vfs.Config{StagingDir: tmp})
	gwSrv, err := gw.NewServer(gw.Config{ListenAddr: "127.0.0.1:0", VFS: vfsInst})
	if err != nil {
		t.Fatal(err)
	}
	_ = gwSrv.Start()
	defer gwSrv.Close(ctx)

	staticFS := fstest.MapFS{
		"index.html": {Data: []byte("<!doctype html><title>RockPan</title>")},
	}

	srv, err := NewServer(Config{
		ListenAddr: "127.0.0.1:0",
		Store:      st,
		Vault:      v,
		DriverMgr:  mgr,
		VFS:        vfsInst,
		Gateway:    gwSrv,
		StaticFS:   staticFS,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	defer srv.Close(ctx)

	cli := &http.Client{}

	// 1. 未经过 __launch 引导直接访问静态页或 /api/accounts 必须被 401 拦截。
	r1, err := cli.Get(srv.BaseURL() + "/api/accounts")
	if err != nil {
		t.Fatal(err)
	}
	_ = r1.Body.Close()
	if r1.StatusCode != http.StatusUnauthorized {
		t.Fatalf("未授权访问期望 401，实际=%d", r1.StatusCode)
	}

	// 2. 伪造跨站 Origin 发起 POST 创建账号必须被 401 拦截（防 CSRF）。
	csrfReq, _ := http.NewRequest(http.MethodPost, srv.BaseURL()+"/api/accounts", strings.NewReader(`{}`))
	csrfReq.Header.Set("Authorization", "Bearer "+srv.AuthKey())
	csrfReq.Header.Set("X-RockPan-Client", "webview")
	csrfReq.Header.Set("Origin", "https://evil.example.com")
	csrfResp, err := cli.Do(csrfReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = csrfResp.Body.Close()
	if csrfResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("跨站 Origin 期望 401 拦截，实际=%d", csrfResp.StatusCode)
	}

	// 3. 合法同源创建百度账号（故意传入 crack，验证被强制洗成 official，且数据库与响应均无明文凭据）。
	secretMarker := "TOP_SECRET_BAIDU_REFRESH_VALUE_999"
	createBody := `{
		"driver": "BaiduNetdisk",
		"label": "我的百度盘",
		"addition": {
			"download_api": "crack",
			"client_id": "cid-123",
			"client_secret": "csec-456",
			"refresh_token": "` + secretMarker + `"
		}
	}`
	createReq, _ := http.NewRequest(http.MethodPost, srv.BaseURL()+"/api/accounts", strings.NewReader(createBody))
	createReq.Header.Set("Authorization", "Bearer "+srv.AuthKey())
	createReq.Header.Set("X-RockPan-Client", "webview")
	createReq.Header.Set("Origin", srv.BaseURL())
	createResp, err := cli.Do(createReq)
	if err != nil {
		t.Fatal(err)
	}
	respBytes, _ := io.ReadAll(createResp.Body)
	_ = createResp.Body.Close()
	if createResp.StatusCode != http.StatusOK {
		t.Fatalf("创建账号失败: status=%d body=%s", createResp.StatusCode, string(respBytes))
	}

	// 4. 查询 /api/accounts 列表，验证绝不回传明文凭据，且 SQLite credential 表内密文不包含明文串。
	listReq, _ := http.NewRequest(http.MethodGet, srv.BaseURL()+"/api/accounts", nil)
	listReq.Header.Set("Authorization", "Bearer "+srv.AuthKey())
	listReq.Header.Set("X-RockPan-Client", "webview")
	listResp, err := cli.Do(listReq)
	if err != nil {
		t.Fatal(err)
	}
	listRaw, _ := io.ReadAll(listResp.Body)
	_ = listResp.Body.Close()
	if strings.Contains(string(listRaw), secretMarker) || strings.Contains(string(listRaw), "csec-456") {
		t.Fatalf("严重违规：/api/accounts 响应泄漏了明文凭据: %s", string(listRaw))
	}

	var parsed struct {
		Accounts []AccountDTO `json:"accounts"`
	}
	_ = json.Unmarshal(listRaw, &parsed)
	if len(parsed.Accounts) != 1 {
		t.Fatalf("期望 1 个账号，实际=%d", len(parsed.Accounts))
	}
	credRow, err := st.GetCredential(ctx, parsed.Accounts[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(credRow.Cipher, []byte(secretMarker)) {
		t.Fatalf("严重违规：SQLite credential 表中出现了未加密明文！")
	}
}

func TestScanLoginEmbeddedHelperIPCSealing(t *testing.T) {
	yun139.Register()
	wopan.Register()
	cloud189.Register()
	baidu.Register()
	gdrive.Register()

	ctx := context.Background()
	tmp := t.TempDir()
	st, err := store.Open(ctx, filepath.Join(tmp, "rockpan.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	v := vault.New(nil)
	env, _ := v.InitNew("")
	_ = st.SaveVaultMeta(ctx, store.VaultMeta{
		HasMasterPwd: env.HasMasterPwd,
		WrappedDEK:   env.WrappedDEK,
		Nonce:        env.Nonce,
		Salt:         env.Salt,
	})

	var capturedSpec LoginHelperSpec
	srv, err := NewServer(Config{
		ListenAddr: "127.0.0.1:0",
		Store:      st,
		Vault:      v,
		SpawnHelperFn: func(spec LoginHelperSpec) error {
			capturedSpec = spec
			return nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	defer srv.Close(ctx)

	cli := &http.Client{}
	startReq, _ := http.NewRequest(http.MethodPost, srv.BaseURL()+"/api/scan-login/start", strings.NewReader(`{
		"driver": "WoPan",
		"mode": "webview_scan",
		"auto_mount": false
	}`))
	startReq.Header.Set("Authorization", "Bearer "+srv.AuthKey())
	startReq.Header.Set("X-RockPan-Client", "webview")
	startReq.Header.Set("Origin", srv.BaseURL())
	startResp, err := cli.Do(startReq)
	if err != nil {
		t.Fatal(err)
	}
	var startData struct {
		SessionID string `json:"session_id"`
		Mode      string `json:"mode"`
	}
	_ = json.NewDecoder(startResp.Body).Decode(&startData)
	_ = startResp.Body.Close()

	if startData.SessionID == "" || startData.Mode != "webview_scan" || capturedSpec.IPCKey == "" {
		t.Fatalf("启动内嵌扫码会话异常: start=%+v spec=%+v", startData, capturedSpec)
	}

	// 伪造错误 IPC 密钥必须被 403 拒绝。
	badIPC, _ := http.NewRequest(http.MethodPost, capturedSpec.DeliverURL, strings.NewReader(`{"access_token":"1234567890123456","refresh_token":"rt"}`))
	badIPC.Header.Set("X-RockPan-IPC", "wrong-key")
	badResp, err := cli.Do(badIPC)
	if err != nil {
		t.Fatal(err)
	}
	_ = badResp.Body.Close()
	if badResp.StatusCode != http.StatusForbidden {
		t.Fatalf("错误 IPC 密钥期望 403，实际=%d", badResp.StatusCode)
	}

	// 模拟内嵌 WebView2 扫码成功后自动回传真实长度的联通令牌。
	goodIPC, _ := http.NewRequest(http.MethodPost, capturedSpec.DeliverURL, strings.NewReader(`{
		"access_token": "wopan_valid_16byte_key_abc",
		"refresh_token": "wopan_refresh_xyz"
	}`))
	goodIPC.Header.Set("X-RockPan-IPC", capturedSpec.IPCKey)
	goodResp, err := cli.Do(goodIPC)
	if err != nil {
		t.Fatal(err)
	}
	_ = goodResp.Body.Close()
	if goodResp.StatusCode != http.StatusOK {
		t.Fatalf("合法 IPC 回传期望 200，实际=%d", goodResp.StatusCode)
	}

	// 轮询状态接口确认已成为 confirmed 且凭据已密文入库。
	stReq, _ := http.NewRequest(http.MethodGet, srv.BaseURL()+"/api/scan-login/"+startData.SessionID+"/status", nil)
	stReq.Header.Set("Authorization", "Bearer "+srv.AuthKey())
	stReq.Header.Set("X-RockPan-Client", "webview")
	stResp, err := cli.Do(stReq)
	if err != nil {
		t.Fatal(err)
	}
	var stData struct {
		State     string `json:"state"`
		AccountID string `json:"account_id"`
	}
	_ = json.NewDecoder(stResp.Body).Decode(&stData)
	_ = stResp.Body.Close()
	if stData.State != "confirmed" || stData.AccountID == "" {
		t.Fatalf("扫码完成状态异常: %+v", stData)
	}

	cred, err := st.GetCredential(ctx, stData.AccountID)
	if err != nil || bytes.Contains(cred.Cipher, []byte("wopan_valid_16byte_key_abc")) {
		t.Fatalf("扫码回传凭据未正确加密落盘: err=%v", err)
	}
}

type mockRewriteRT struct {
	target *url.URL
	base   http.RoundTripper
}

func (m mockRewriteRT) RoundTrip(req *http.Request) (*http.Response, error) {
	cloned := req.Clone(req.Context())
	cloned.URL.Scheme = m.target.Scheme
	cloned.URL.Host = m.target.Host
	cloned.Host = m.target.Host
	return m.base.RoundTrip(cloned)
}

func TestIsolatedHelperBinaryHardlinkAndCleanup(t *testing.T) {
	tmp := t.TempDir()
	fakeExe := filepath.Join(tmp, "RockPan.exe")
	if err := os.WriteFile(fakeExe, []byte("MZ-mock-binary"), 0o700); err != nil {
		t.Fatal(err)
	}
	fakeAppData := filepath.Join(tmp, "appdata")
	t.Setenv("APPDATA", fakeAppData)

	helperPath, cleanup, err := prepareIsolatedHelperBinary(fakeExe)
	if err != nil {
		t.Fatalf("prepareIsolatedHelperBinary 失败: %v", err)
	}
	if filepath.Base(helperPath) == "RockPan.exe" {
		t.Fatalf("辅助进程文件名必须与主进程区分以避免 WebView2 数据目录冲突: %s", helperPath)
	}
	if _, err := os.Stat(helperPath); err != nil {
		t.Fatalf("辅助进程可执行文件不存在: %v", err)
	}

	wvDataDir := filepath.Join(fakeAppData, filepath.Base(helperPath))
	if err := os.MkdirAll(wvDataDir, 0o700); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(wvDataDir, "EBWebView.lock"), []byte("1"), 0o600)

	cleanup()

	if _, err := os.Stat(helperPath); !os.IsNotExist(err) {
		t.Fatalf("cleanup 后辅助可执行文件应已清理: %v", err)
	}
	if _, err := os.Stat(wvDataDir); !os.IsNotExist(err) {
		t.Fatalf("cleanup 后隔离 WebView2 数据目录应已清理: %v", err)
	}
	if _, err := os.Stat(fakeExe); err != nil {
		t.Fatalf("cleanup 绝不可误删主程序自身: %v", err)
	}
}

func TestMultiChannelSMSAndOAuthLinkExchange(t *testing.T) {
	yun139.Register()
	wopan.Register()
	cloud189.Register()
	baidu.Register()
	gdrive.Register()

	ctx := context.Background()
	tmp := t.TempDir()
	st, err := store.Open(ctx, filepath.Join(tmp, "rockpan.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	v := vault.New(nil)
	env, _ := v.InitNew("")
	_ = st.SaveVaultMeta(ctx, store.VaultMeta{
		HasMasterPwd: env.HasMasterPwd,
		WrappedDEK:   env.WrappedDEK,
		Nonce:        env.Nonce,
		Salt:         env.Salt,
	})

	// Mock 联通短信网关与百度 OAuth 换码网关
	woMock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		if bytes.Contains(raw, []byte("PcWebLogin")) {
			_, _ = w.Write([]byte(`{"status":"200","msg":"ok","rsp":{"rsp_code":"0000","rsp_desc":"ok","data":{"needSmsCode":"1"}}}`))
			return
		}
		_, _ = w.Write([]byte(`{"status":"200","msg":"ok","rsp":{"rsp_code":"0000","rsp_desc":"ok","data":{"access_token":"wo_sms_at_1234567890abcd","refresh_token":"wo_sms_rt_998877","expires_in":7200}}}`))
	}))
	defer woMock.Close()
	woURL, _ := url.Parse(woMock.URL)

	bdMock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"bd_at_demo","refresh_token":"21.bd_exchanged_refresh_9876543210.2592000.123456"}`))
	}))
	defer bdMock.Close()
	bdURL, _ := url.Parse(bdMock.URL)

	srv, err := NewServer(Config{
		ListenAddr:        "127.0.0.1:0",
		Store:             st,
		Vault:             v,
		WoPanRoundTripper: mockRewriteRT{target: woURL, base: woMock.Client().Transport},
		OAuthHTTPClient:   &http.Client{Transport: mockRewriteRT{target: bdURL, base: bdMock.Client().Transport}},
		OpenURLFn:         func(_ string) error { return nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	defer srv.Close(ctx)

	cli := &http.Client{}
	postAPI := func(path, body string) (*http.Response, []byte) {
		t.Helper()
		req, _ := http.NewRequest(http.MethodPost, srv.BaseURL()+path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+srv.AuthKey())
		req.Header.Set("X-RockPan-Client", "webview")
		req.Header.Set("Origin", srv.BaseURL())
		resp, err := cli.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		return resp, b
	}

	// 1. 测试联通手机短信两步登录全链路
	r1, b1 := postAPI("/api/sms-login/start", `{"driver":"WoPan","phone":"18612345678","password":"demoPwd","auto_mount":false}`)
	if r1.StatusCode != http.StatusOK {
		t.Fatalf("sms-login/start 失败: %d %s", r1.StatusCode, string(b1))
	}
	var smsStart struct {
		SessionID string `json:"session_id"`
		State     string `json:"state"`
	}
	_ = json.Unmarshal(b1, &smsStart)
	if smsStart.State != "need_sms" || smsStart.SessionID == "" {
		t.Fatalf("期望 need_sms，实际: %+v", smsStart)
	}

	r2, b2 := postAPI("/api/sms-login/verify", `{"session_id":"`+smsStart.SessionID+`","sms_code":"888666"}`)
	if r2.StatusCode != http.StatusOK {
		t.Fatalf("sms-login/verify 失败: %d %s", r2.StatusCode, string(b2))
	}
	var smsDone struct {
		State     string `json:"state"`
		AccountID string `json:"account_id"`
	}
	_ = json.Unmarshal(b2, &smsDone)
	if smsDone.State != "confirmed" || smsDone.AccountID == "" {
		t.Fatalf("短信验证完成态异常: %+v", smsDone)
	}
	woCred, err := st.GetCredential(ctx, smsDone.AccountID)
	if err != nil || bytes.Contains(woCred.Cipher, []byte("wo_sms_at_1234567890abcd")) {
		t.Fatalf("短信登录凭据未加密落库: err=%v", err)
	}

	// 2. 测试复制认证链接 + 手动粘贴浏览器回调 URL 换取百度 OAuth 令牌
	r3, b3 := postAPI("/api/oauth-link/start", `{
		"driver":"BaiduNetdisk",
		"client_id":"demo_cid",
		"client_secret":"demo_csec",
		"auto_mount":false
	}`)
	if r3.StatusCode != http.StatusOK {
		t.Fatalf("oauth-link/start 失败: %d %s", r3.StatusCode, string(b3))
	}
	var olink struct {
		SessionID   string `json:"session_id"`
		Mode        string `json:"mode"`
		AuthURL     string `json:"auth_url"`
		RedirectURI string `json:"redirect_uri"`
		QRDataURL   string `json:"qr_data_url"`
	}
	_ = json.Unmarshal(b3, &olink)
	if olink.Mode != "local_oauth" || olink.QRDataURL == "" || !strings.Contains(olink.AuthURL, "openapi.baidu.com") {
		t.Fatalf("oauth-link/start 返回异常: %+v", olink)
	}
	parsedAuth, _ := url.Parse(olink.AuthURL)
	stateVal := parsedAuth.Query().Get("state")

	cbPasted := olink.RedirectURI + "?code=auth_code_xyz&state=" + stateVal
	r4, b4 := postAPI("/api/oauth-link/exchange", `{"session_id":"`+olink.SessionID+`","pasted_input":"`+cbPasted+`"}`)
	if r4.StatusCode != http.StatusOK {
		t.Fatalf("oauth-link/exchange 失败: %d %s", r4.StatusCode, string(b4))
	}
	var exDone struct {
		State     string `json:"state"`
		AccountID string `json:"account_id"`
	}
	_ = json.Unmarshal(b4, &exDone)
	if exDone.State != "confirmed" || exDone.AccountID == "" {
		t.Fatalf("粘贴回调换码结果异常: %+v", exDone)
	}
}

func TestQuarkNativeQRScanSessionSealing(t *testing.T) {
	quarkuc.Register()

	ctx := context.Background()
	tmp := t.TempDir()
	st, err := store.Open(ctx, filepath.Join(tmp, "rockpan.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	v := vault.New(nil)
	env, _ := v.InitNew("")
	_ = st.SaveVaultMeta(ctx, store.VaultMeta{
		HasMasterPwd: env.HasMasterPwd,
		WrappedDEK:   env.WrappedDEK,
		Nonce:        env.Nonce,
		Salt:         env.Salt,
	})

	qrMock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/cas/ajax/getTokenForQrcodeLogin":
			_, _ = w.Write([]byte(`{"status":2000000,"message":"ok","data":{"members":{"token":"qk_tok_1"}}}`))
		case "/cas/ajax/getServiceTicketByQrcodeToken":
			_, _ = w.Write([]byte(`{"status":2000000,"message":"ok","data":{"members":{"service_ticket":"qk_st_1"}}}`))
		case "/account/info":
			http.SetCookie(w, &http.Cookie{Name: "__pus", Value: "qk_pus_secret_999", Path: "/", HttpOnly: true})
			_, _ = w.Write([]byte(`{"status":200,"data":{"nickname":"QuarkUser"}}`))
		case "/1/clouddrive/config":
			http.SetCookie(w, &http.Cookie{Name: "__puus", Value: "qk_puus_secret_888", Path: "/", HttpOnly: true})
			_, _ = w.Write([]byte(`{"status":200,"code":0}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer qrMock.Close()

	srv, err := NewServer(Config{
		ListenAddr: "127.0.0.1:0",
		Store:      st,
		Vault:      v,
		QuarkUCQREndpoints: &quarkuc.QREndpoints{
			AuthBaseURL: qrMock.URL,
			PanBaseURL:  qrMock.URL,
			APIBaseURL:  qrMock.URL,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	defer srv.Close(ctx)

	cli := &http.Client{}
	startReq, _ := http.NewRequest(http.MethodPost, srv.BaseURL()+"/api/scan-login/start", strings.NewReader(`{"driver":"Quark","auto_mount":false}`))
	startReq.Header.Set("Authorization", "Bearer "+srv.AuthKey())
	startReq.Header.Set("X-RockPan-Client", "webview")
	startReq.Header.Set("Origin", srv.BaseURL())
	startResp, err := cli.Do(startReq)
	if err != nil {
		t.Fatal(err)
	}
	var startPayload struct {
		SessionID string `json:"session_id"`
		Mode      string `json:"mode"`
		QRDataURL string `json:"qr_data_url"`
	}
	_ = json.NewDecoder(startResp.Body).Decode(&startPayload)
	_ = startResp.Body.Close()
	if startPayload.Mode != "native_qr" || startPayload.QRDataURL == "" {
		t.Fatalf("夸克页内二维码初始化异常: %+v", startPayload)
	}

	pollReq, _ := http.NewRequest(http.MethodGet, srv.BaseURL()+"/api/scan-login/"+startPayload.SessionID+"/status", nil)
	pollReq.Header.Set("Authorization", "Bearer "+srv.AuthKey())
	pollReq.Header.Set("X-RockPan-Client", "webview")
	pollResp, err := cli.Do(pollReq)
	if err != nil {
		t.Fatal(err)
	}
	var pollPayload struct {
		State     string `json:"state"`
		AccountID string `json:"account_id"`
	}
	_ = json.NewDecoder(pollResp.Body).Decode(&pollPayload)
	_ = pollResp.Body.Close()
	if pollPayload.State != "confirmed" || pollPayload.AccountID == "" {
		t.Fatalf("夸克扫码确认落库失败: %+v", pollPayload)
	}
	cred, err := st.GetCredential(ctx, pollPayload.AccountID)
	if err != nil || bytes.Contains(cred.Cipher, []byte("qk_puus_secret_888")) {
		t.Fatalf("夸克凭据未加密落库: err=%v", err)
	}
}

func TestAliyunOptInAndThunderScanUpgrade(t *testing.T) {
	aliyundrive.Register()
	thunder.Register()

	ctx := context.Background()
	tmp := t.TempDir()
	st, err := store.Open(ctx, filepath.Join(tmp, "rockpan.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	v := vault.New(nil)
	env, _ := v.InitNew("")
	_ = st.SaveVaultMeta(ctx, store.VaultMeta{
		HasMasterPwd: env.HasMasterPwd,
		WrappedDEK:   env.WrappedDEK,
		Nonce:        env.Nonce,
		Salt:         env.Salt,
	})

	var lastSpec LoginHelperSpec
	srv, err := NewServer(Config{
		ListenAddr: "127.0.0.1:0",
		Store:      st,
		Vault:      v,
		SpawnHelperFn: func(spec LoginHelperSpec) error {
			lastSpec = spec
			return nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	defer srv.Close(ctx)

	cli := &http.Client{}
	post := func(path, body string) (*http.Response, []byte) {
		req, _ := http.NewRequest(http.MethodPost, srv.BaseURL()+path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+srv.AuthKey())
		req.Header.Set("X-RockPan-Client", "webview")
		req.Header.Set("Origin", srv.BaseURL())
		resp, err := cli.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		return resp, b
	}

	// 1. D-010：阿里云盘未显式勾选 use_online_api 时一键扫码必须被 400 阻断
	rDeny, _ := post("/api/scan-login/start", `{"driver":"AliyundriveOpen","use_online_api":false,"auto_mount":false}`)
	if rDeny.StatusCode != http.StatusBadRequest {
		t.Fatalf("未同意公共通道的阿里云盘扫码应返回 400，实际=%d", rDeny.StatusCode)
	}

	// 2. 迅雷扫码回传 refresh_token 自动升级为 ThunderExpert 并密文入库
	rXL, bXL := post("/api/scan-login/start", `{"driver":"Thunder","auto_mount":false}`)
	if rXL.StatusCode != http.StatusOK {
		t.Fatalf("启动迅雷扫码失败: %d %s", rXL.StatusCode, string(bXL))
	}
	ipcReq, _ := http.NewRequest(http.MethodPost, lastSpec.DeliverURL, strings.NewReader(`{
		"login_type":"refresh_token",
		"refresh_token":"xl_captured_refresh_value_777",
		"client_id":"Xqp0kJBXWhwaTpB6",
		"device_id":"wdi10.0123456789abcdef0123456789abcdef"
	}`))
	ipcReq.Header.Set("X-RockPan-IPC", lastSpec.IPCKey)
	ipcResp, err := cli.Do(ipcReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = ipcResp.Body.Close()
	if ipcResp.StatusCode != http.StatusOK {
		t.Fatalf("迅雷 IPC 回传期望 200，实际=%d", ipcResp.StatusCode)
	}

	accs, err := st.ListAccounts(ctx)
	if err != nil || len(accs) != 1 || accs[0].Driver != thunder.ExpertDriverName {
		t.Fatalf("迅雷扫码账号应自动升级为 ThunderExpert，实际: %+v err=%v", accs, err)
	}
}

func TestXferAndBackupAPIEndpoints(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	st, err := store.Open(ctx, filepath.Join(tmp, "rockpan.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	accID := "acc-bk-1"
	_ = st.SaveAccountWithCredential(ctx, store.Account{
		ID:            accID,
		Driver:        "Quark",
		Label:         "夸克备份",
		PrimaryDriver: "Quark",
	}, store.Credential{
		AccountID: accID,
		Cipher:    []byte{1},
		Nonce:     []byte("123456789012"),
	})

	v := vfs.New(vfs.Config{StagingDir: filepath.Join(tmp, "stage")})
	fake := fakedriver.New(accID, "Quark", nil)
	_ = v.Mount(store.Mount{ID: "mnt-q", AccountID: accID, VFSPath: "/quark"}, fake)

	eng := xfer.NewEngine(xfer.Config{Store: st, VFS: v, MaxConcurrent: 2})
	_ = eng.Start(ctx)
	defer eng.Close()

	srv, err := NewServer(Config{
		ListenAddr: "127.0.0.1:0",
		Store:      st,
		VFS:        v,
		Xfer:       eng,
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = srv.Start()
	defer srv.Close(ctx)

	srcDir := filepath.Join(tmp, "local_docs")
	_ = os.MkdirAll(srcDir, 0o700)
	_ = os.WriteFile(filepath.Join(srcDir, "readme.txt"), []byte("backup-payload"), 0o600)

	cli := &http.Client{}
	bodyJSON, _ := json.Marshal(map[string]any{
		"account_id":     accID,
		"label":          "文档备份规则",
		"local_dir":      srcDir,
		"remote_vfs_dir": "/quark/DocsBackup",
		"enabled":        true,
		"run_now":        true,
	})
	req, _ := http.NewRequest(http.MethodPost, srv.BaseURL()+"/api/backups", bytes.NewReader(bodyJSON))
	req.Header.Set("Authorization", "Bearer "+srv.AuthKey())
	req.Header.Set("X-RockPan-Client", "webview")
	req.Header.Set("Origin", srv.BaseURL())
	resp, err := cli.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	rawResp, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("创建并运行备份规则失败: %d %s", resp.StatusCode, string(rawResp))
	}

	tasksReq, _ := http.NewRequest(http.MethodGet, srv.BaseURL()+"/api/xfer/tasks", nil)
	tasksReq.Header.Set("Authorization", "Bearer "+srv.AuthKey())
	tasksReq.Header.Set("X-RockPan-Client", "webview")
	tasksResp, err := cli.Do(tasksReq)
	if err != nil {
		t.Fatal(err)
	}
	var taskList struct {
		Tasks []store.XferTask `json:"tasks"`
	}
	_ = json.NewDecoder(tasksResp.Body).Decode(&taskList)
	_ = tasksResp.Body.Close()
	if len(taskList.Tasks) != 1 {
		t.Fatalf("期望生成 1 条上传备份任务，实际: %+v", taskList.Tasks)
	}
}

func TestCryptMountSealingAndShareAPIEndpoints(t *testing.T) {
	quarkuc.Register()

	ctx := context.Background()
	tmp := t.TempDir()
	dbPath := filepath.Join(tmp, "rockpan.db")
	st, err := store.Open(ctx, dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	memSealer, _ := vault.NewMemorySealer()
	vl := vault.New(memSealer)
	env, err := vl.InitNew("")
	if err != nil {
		t.Fatal(err)
	}
	_ = st.SaveVaultMeta(ctx, store.VaultMeta{
		HasMasterPwd: env.HasMasterPwd,
		WrappedDEK:   env.WrappedDEK,
		Nonce:        env.Nonce,
		Salt:         env.Salt,
	})

	mgr, err := driver.NewManager(driver.ManagerConfig{
		DataDir: tmp,
		TempDir: tmp,
		Store:   st,
		Vault:   vl,
	})
	if err != nil {
		t.Fatal(err)
	}

	accID := "acc-quark-s205"
	credPlain := []byte(`{"cookie":"__puus=own_quark_session_123"}`)
	cBlob, cNonce, err := vl.SealCredential(accID, credPlain)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SaveAccountWithCredential(ctx, store.Account{
		ID:            accID,
		Driver:        "Quark",
		Label:         "我的夸克",
		PrimaryDriver: "Quark",
	}, store.Credential{
		AccountID: accID,
		Cipher:    cBlob,
		Nonce:     cNonce,
	}); err != nil {
		t.Fatal(err)
	}

	fakeCloud := fakedriver.New(accID, "Quark", nil)
	mgr.RegisterCustomDriver(accID, fakeCloud)

	mnt := store.Mount{
		ID:        "mnt-crypt-1",
		AccountID: accID,
		VFSPath:   "/qvault",
		Profile:   "docs",
	}
	if err := st.SaveMount(ctx, mnt); err != nil {
		t.Fatal(err)
	}

	v := vfs.New(vfs.Config{StagingDir: filepath.Join(tmp, "stage")})
	_ = v.Mount(mnt, fakeCloud)

	var shareUpstream *httptest.Server
	shareUpstream = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/share/sharepage/token":
			_, _ = w.Write([]byte(`{"status":200,"code":0,"data":{"stoken":"st_api_1","title":"API分享测试","author":{"nick_name":"Tester"}}}`))
		case "/share/sharepage/detail":
			_, _ = w.Write([]byte(`{"status":200,"code":0,"data":{"list":[{"fid":"f1","file_name":"notes.txt","size":12,"file":true,"updated_at":1733500000000,"share_fid_token":"tk1"}]},"metadata":{"_total":1}}`))
		case "/file/download":
			_, _ = w.Write([]byte(`{"status":200,"code":0,"data":[{"fid":"f1","download_url":"` + shareUpstream.URL + `/dl/notes.txt","size":12}]}`))
		case "/dl/notes.txt":
			_, _ = w.Write([]byte("HELLO-SHARE!"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer shareUpstream.Close()

	fastKDF := vfs.CryptKDFParams{Time: 1, MemoryKiB: 8 * 1024, Threads: 1}
	srv, err := NewServer(Config{
		ListenAddr: "127.0.0.1:0",
		Store:      st,
		Vault:      vl,
		DriverMgr:  mgr,
		VFS:        v,
		ShareEndpoints: &share.Endpoints{
			QuarkAPIBase: shareUpstream.URL,
			HTTPClient:   shareUpstream.Client(),
		},
		CryptKDF: &fastKDF,
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = srv.Start()
	defer srv.Close(ctx)

	cli := &http.Client{}
	doJSONReq := func(method, path string, payload any) (int, []byte) {
		var rdr io.Reader
		if payload != nil {
			b, _ := json.Marshal(payload)
			rdr = bytes.NewReader(b)
		}
		req, _ := http.NewRequest(method, srv.BaseURL()+path, rdr)
		req.Header.Set("Authorization", "Bearer "+srv.AuthKey())
		req.Header.Set("X-RockPan-Client", "webview")
		req.Header.Set("Origin", srv.BaseURL())
		resp, err := cli.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		return resp.StatusCode, raw
	}

	// 1. 开启挂载点客户端透明加密并验证 SQLite 零明文口令残留 + VFS 热重载透明加解密。
	secretPass := "ULTRA_SECRET_MOUNT_PASSPHRASE_2026"
	code, raw := doJSONReq(http.MethodPost, "/api/crypt/mounts/mnt-crypt-1", map[string]any{
		"enabled":       true,
		"passphrase":    secretPass,
		"encrypt_names": true,
	})
	if code != http.StatusOK {
		t.Fatalf("启用 Crypt 挂载失败: %d %s", code, string(raw))
	}

	dbBytes, _ := os.ReadFile(dbPath)
	if bytes.Contains(dbBytes, []byte(secretPass)) {
		t.Fatal("严重安全事故：SQLite 数据库文件中检出明文加密挂载口令！")
	}

	wh, err := v.OpenWrite(ctx, "/qvault/日记.md")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = wh.Write([]byte("PLAIN_DIARY_BODY_777"))
	if err := wh.Close(); err != nil {
		t.Fatal(err)
	}

	cloudItems, _ := fakeCloud.List(ctx, "/")
	if len(cloudItems) != 1 || strings.Contains(cloudItems[0].Name, "日记") {
		t.Fatalf("底层云盘未生效文件名加密: %+v", cloudItems)
	}
	stEnt, err := v.Stat(ctx, "/qvault/日记.md")
	if err != nil || stEnt.Size != 20 {
		t.Fatalf("VFS 透明解密 Stat 失败: %+v err=%v", stEnt, err)
	}

	// 2. 解析夸克分享链接，验证免转存默认关闭拦截 -> 知情同意开启后放行 -> 7 天临时只读挂载。
	code, raw = doJSONReq(http.MethodPost, "/api/share/parse", map[string]any{
		"raw_text":   "https://pan.quark.cn/s/sh9988 提取码：1234",
		"account_id": accID,
	})
	if code != http.StatusOK {
		t.Fatalf("解析分享失败: %d %s", code, string(raw))
	}
	var parseRes struct {
		SessionID string `json:"session_id"`
		Supported bool   `json:"supported"`
	}
	_ = json.Unmarshal(raw, &parseRes)
	if !parseRes.Supported || parseRes.SessionID == "" {
		t.Fatalf("期望分享支持解析并返回 session_id: %s", string(raw))
	}

	// 默认未开启免转存时必须返回 403。
	code, _ = doJSONReq(http.MethodPost, "/api/share/direct-link", map[string]any{
		"session_id": parseRes.SessionID,
		"account_id": accID,
		"fid":        "f1",
	})
	if code != http.StatusForbidden {
		t.Fatalf("未开启免转存知情同意期望 403，实际=%d", code)
	}

	// 未勾选 confirm_tos_risk 不允许开启。
	code, _ = doJSONReq(http.MethodPost, "/api/share/settings", map[string]any{
		"direct_link_opt_in": true,
		"confirm_tos_risk":   false,
	})
	if code != http.StatusBadRequest {
		t.Fatalf("未确认风险提示期望 400，实际=%d", code)
	}

	// 显式确认风险后开启免转存并提取 curl / aria2c。
	code, _ = doJSONReq(http.MethodPost, "/api/share/settings", map[string]any{
		"direct_link_opt_in": true,
		"confirm_tos_risk":   true,
	})
	if code != http.StatusOK {
		t.Fatalf("保存免转存设置失败: %d", code)
	}

	code, raw = doJSONReq(http.MethodPost, "/api/share/direct-link", map[string]any{
		"session_id": parseRes.SessionID,
		"account_id": accID,
		"fid":        "f1",
	})
	if code != http.StatusOK || !strings.Contains(string(raw), "aria2c") {
		t.Fatalf("提取免转存导出命令失败: %d %s", code, string(raw))
	}

	// 创建 7 天临时只读挂载并验证可经 VFS 读取。
	code, raw = doJSONReq(http.MethodPost, "/api/share/temp-mounts", map[string]any{
		"session_id": parseRes.SessionID,
		"account_id": accID,
	})
	if code != http.StatusOK {
		t.Fatalf("创建临时分享挂载失败: %d %s", code, string(raw))
	}
	var tempMeta share.TempShareMountMeta
	_ = json.Unmarshal(raw, &tempMeta)
	shStat, err := v.Stat(ctx, tempMeta.VFSPath+"/notes.txt")
	if err != nil || shStat.Size != 12 {
		t.Fatalf("临时分享挂载 VFS Stat 失败: %+v err=%v", shStat, err)
	}

	code, _ = doJSONReq(http.MethodDelete, "/api/share/temp-mounts/"+tempMeta.ID, nil)
	if code != http.StatusOK {
		t.Fatalf("卸载临时分享挂载失败: %d", code)
	}
}

func TestMountProfileHotSwitchAndDiagnosticsZipZeroCredentialLeak(t *testing.T) {
	baidu.Register()
	ctx := context.Background()
	tmp := t.TempDir()
	st, err := store.Open(ctx, filepath.Join(tmp, "diag_test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	v := vault.New(nil)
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

	mgr, err := driver.NewManager(driver.ManagerConfig{
		DataDir: tmp,
		TempDir: tmp,
		Store:   st,
		Vault:   v,
	})
	if err != nil {
		t.Fatal(err)
	}
	vfsInst := vfs.New(vfs.Config{StagingDir: tmp})
	gwSrv, err := gw.NewServer(gw.Config{
		ListenAddr: "127.0.0.1:0",
		BasicUser:  "rp-diag-user",
		BasicKey:   "SUPER_SECRET_GW_KEY_DO_NOT_EXPORT_123",
		VFS:        vfsInst,
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = gwSrv.Start()
	defer gwSrv.Close(ctx)

	credSecret := "SENSITIVE_REFRESH_TOKEN_NEVER_IN_ZIP_888999"
	proxySecret := "PROXY_PASSWORD_NEVER_IN_ZIP_777"
	logSecret := "UPSTREAM_RAW_BEARER_TOKEN_666555"
	privateDirName := "MyTopSecretFolderPath2026"

	srv, err := NewServer(Config{
		ListenAddr: "127.0.0.1:0",
		Store:      st,
		Vault:      v,
		DriverMgr:  mgr,
		VFS:        vfsInst,
		Gateway:    gwSrv,
		ExtraDiagLogsFn: func() []string {
			return []string{
				`[aliyundrive_open] token exchange: old_secret_tok_111111 -> ` + logSecret,
				`Authorization: Bearer ` + logSecret,
			}
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	defer srv.Close(ctx)

	cli := &http.Client{}
	doReq := func(method, path string, body any) (*http.Response, []byte) {
		var rdr io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			rdr = bytes.NewReader(b)
		}
		req, _ := http.NewRequest(method, srv.BaseURL()+path, rdr)
		req.Header.Set("Authorization", "Bearer "+srv.AuthKey())
		req.Header.Set("X-RockPan-Client", "webview")
		req.Header.Set("Origin", srv.BaseURL())
		resp, reqErr := cli.Do(req)
		if reqErr != nil {
			t.Fatal(reqErr)
		}
		raw, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		return resp, raw
	}

	// 1. 创建加密账号（同时在代理地址中故意混入敏感密码，验证导出时仅保留协议名）。
	accResp, accRaw := doReq(http.MethodPost, "/api/accounts", map[string]any{
		"driver": "BaiduNetdisk",
		"label":  "诊断测试盘",
		"proxy":  "socks5://myuser:" + proxySecret + "@127.0.0.1:1080",
		"addition": map[string]any{
			"client_id":     "cid-diag",
			"client_secret": "CSEC_NEVER_EXPORT_444",
			"refresh_token": credSecret,
		},
	})
	if accResp.StatusCode != http.StatusOK {
		t.Fatalf("创建测试账号失败: %d %s", accResp.StatusCode, string(accRaw))
	}
	var createdAcc struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(accRaw, &createdAcc)

	// 写入探针记录与含深层目录的挂载配置，并在内存中挂入 VFS。
	_ = st.AppendProbeLog(ctx, store.ProbeLog{
		AccountID: createdAcc.ID,
		OK:        true,
		LatencyMs: 42,
	})
	mnt := store.Mount{
		ID:        "mnt-diag",
		AccountID: createdAcc.ID,
		VFSPath:   "/z-diag",
		RootID:    "/" + privateDirName + "/Notes",
		Letter:    "Z:",
		Profile:   vfs.ProfileDocs,
		LinkMode:  "auto",
	}
	if err := st.SaveMount(ctx, mnt); err != nil {
		t.Fatal(err)
	}
	fake := fakedriver.New(createdAcc.ID, "BaiduNetdisk", nil)
	if err := vfsInst.Mount(mnt, fake); err != nil {
		t.Fatal(err)
	}

	// 2. 运行期调用 /api/mounts/{id}/profile 热切换为 obsidian，验证 hot_applied=true 且强制 proxy。
	profResp, profRaw := doReq(http.MethodPost, "/api/mounts/mnt-diag/profile", map[string]any{
		"profile": "obsidian",
	})
	if profResp.StatusCode != http.StatusOK {
		t.Fatalf("热切换场景档失败: %d %s", profResp.StatusCode, string(profRaw))
	}
	var profData struct {
		Profile           string `json:"profile"`
		LinkMode          string `json:"link_mode"`
		EffectiveLinkMode string `json:"effective_link_mode"`
		HotApplied        bool   `json:"hot_applied"`
	}
	_ = json.Unmarshal(profRaw, &profData)
	if !profData.HotApplied || profData.Profile != "obsidian" || profData.EffectiveLinkMode != "proxy" {
		t.Fatalf("热切换返回状态不符预期: %+v", profData)
	}
	resolvedBind, _, err := vfsInst.Resolve("/z-diag/test.md")
	if err != nil || resolvedBind.Mount.Profile != "obsidian" || resolvedBind.Mount.LinkMode != "proxy" {
		t.Fatalf("VFS 内存挂载未实时热更新: %+v err=%v", resolvedBind.Mount, err)
	}

	// 3. 导出脱敏诊断包 ZIP，逐个解压文件断言零凭据泄漏与必要诊断文件齐全。
	zipResp, zipBytes := doReq(http.MethodGet, "/api/diagnostics/export", nil)
	if zipResp.StatusCode != http.StatusOK {
		t.Fatalf("导出诊断包失败: %d %s", zipResp.StatusCode, string(zipBytes))
	}
	if ct := zipResp.Header.Get("Content-Type"); ct != "application/zip" {
		t.Fatalf("期望 Content-Type=application/zip，实际=%q", ct)
	}

	zr, err := zip.NewReader(bytes.NewReader(zipBytes), int64(len(zipBytes)))
	if err != nil {
		t.Fatalf("解析返回的诊断包 ZIP 失败: %v", err)
	}

	foundFiles := make(map[string]string, len(zr.File))
	forbiddenSubstrings := []string{
		credSecret,
		"CSEC_NEVER_EXPORT_444",
		proxySecret,
		logSecret,
		"old_secret_tok_111111",
		"SUPER_SECRET_GW_KEY_DO_NOT_EXPORT_123",
		privateDirName,
		string(env.WrappedDEK),
	}
	for _, f := range zr.File {
		rc, openErr := f.Open()
		if openErr != nil {
			t.Fatal(openErr)
		}
		content, _ := io.ReadAll(rc)
		_ = rc.Close()
		text := string(content)
		foundFiles[f.Name] = text

		for _, secret := range forbiddenSubstrings {
			if secret != "" && strings.Contains(text, secret) {
				t.Fatalf("严重安全违规：诊断包文件 %s 泄漏了敏感字段 %q！内容:\n%s", f.Name, secret, text)
			}
		}
	}

	for _, must := range []string{"manifest.json", "preflight.json", "mounts.json", "drivers_health.json", "xfer_summary.json", "recent_logs.jsonl"} {
		if _, ok := foundFiles[must]; !ok {
			t.Fatalf("诊断包缺少必需文件 %s", must)
		}
	}
	if !strings.Contains(foundFiles["mounts.json"], `"profile": "obsidian"`) {
		t.Fatalf("mounts.json 未反映热切换后的 obsidian 场景档: %s", foundFiles["mounts.json"])
	}
	if !strings.Contains(foundFiles["mounts.json"], `"d=2:Notes"`) {
		t.Fatalf("mounts.json 未按 SafePath 脱敏深层挂载子路径: %s", foundFiles["mounts.json"])
	}
	if !strings.Contains(foundFiles["recent_logs.jsonl"], "update_mount_profile") {
		t.Fatalf("recent_logs.jsonl 未记录热切换结构化日志: %s", foundFiles["recent_logs.jsonl"])
	}
}

func TestMobileROMGuidesAndLANPairingVaultSealing(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	st, err := store.Open(ctx, filepath.Join(tmp, "mobile_pair.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	v := vault.New(nil)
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

	vfsInst := vfs.New(vfs.Config{StagingDir: tmp})
	pairSecret := "LAN_PAIR_SECRET_CODE_NEVER_PLAINTEXT_9988"
	gwSrv, err := gw.NewServer(gw.Config{
		ListenAddr: "127.0.0.1:0",
		BasicUser:  "rockpan",
		BasicKey:   pairSecret,
		VFS:        vfsInst,
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = gwSrv.Start()
	defer gwSrv.Close(ctx)

	srv, err := NewServer(Config{
		ListenAddr: "127.0.0.1:0",
		Store:      st,
		Vault:      v,
		VFS:        vfsInst,
		Gateway:    gwSrv,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	defer srv.Close(ctx)

	cli := &http.Client{}
	doJSON := func(method, path string, body any) (int, []byte) {
		var rdr io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			rdr = bytes.NewReader(b)
		}
		req, _ := http.NewRequest(method, srv.BaseURL()+path, rdr)
		req.Header.Set("Authorization", "Bearer "+srv.AuthKey())
		req.Header.Set("X-RockPan-Client", "webview")
		req.Header.Set("Origin", srv.BaseURL())
		resp, reqErr := cli.Do(req)
		if reqErr != nil {
			t.Fatal(reqErr)
		}
		raw, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		return resp.StatusCode, raw
	}

	// 1. 查询国产机型保活向导（匹配 vivo/OriginOS）。
	code, romRaw := doJSON(http.MethodGet, "/api/mobile/rom-guides?manufacturer=vivo&brand=iQOO", nil)
	if code != http.StatusOK || !strings.Contains(string(romRaw), `"vendor_key":"vivo"`) {
		t.Fatalf("查询 vivo 保活向导失败: code=%d body=%s", code, string(romRaw))
	}

	// 2. 公网 IP 明文 HTTP 配对请求必须被 403 安全拦截。
	badCode, _ := doJSON(http.MethodPost, "/api/mobile/pair/create", map[string]any{
		"target_url": "http://8.8.4.4:8730/",
	})
	if badCode != http.StatusForbidden {
		t.Fatalf("公网明文 HTTP 配对期望 403，实际=%d", badCode)
	}

	// 3. 可信私网 IP 生成配对二维码 PNG DataURL，并在手机侧导入（验证 SQLite pref 零明文落盘）。
	okCode, createRaw := doJSON(http.MethodPost, "/api/mobile/pair/create", map[string]any{
		"target_url":  "http://192.168.10.50:8730/",
		"label":       "客厅 NAS",
		"ttl_minutes": 15,
	})
	if okCode != http.StatusOK {
		t.Fatalf("生成私网配对二维码失败: code=%d body=%s", okCode, string(createRaw))
	}
	var createRes struct {
		PairURI   string `json:"pair_uri"`
		QRDataURL string `json:"qr_data_url"`
	}
	_ = json.Unmarshal(createRaw, &createRes)
	if !strings.HasPrefix(createRes.PairURI, "rockpan://pair?") || !strings.HasPrefix(createRes.QRDataURL, "data:image/png;base64,") {
		t.Fatalf("配对二维码格式异常: %+v", createRes)
	}

	impCode, impRaw := doJSON(http.MethodPost, "/api/mobile/pair/import", map[string]any{
		"qr_text": createRes.PairURI,
	})
	if impCode != http.StatusOK {
		t.Fatalf("导入配对二维码失败: code=%d body=%s", impCode, string(impRaw))
	}

	// 验证列表接口与底层 pref 表绝不出现明文鉴权码。
	listCode, listRaw := doJSON(http.MethodGet, "/api/mobile/pair/peers", nil)
	if listCode != http.StatusOK || strings.Contains(string(listRaw), pairSecret) {
		t.Fatalf("配对列表接口异常或泄漏了明文密钥: code=%d body=%s", listCode, string(listRaw))
	}
	storedPref, err := st.GetPref(ctx, prefMobilePairedPeers)
	if err != nil || strings.Contains(storedPref, pairSecret) {
		t.Fatalf("严重违规：pref 表中存储了明文配对密钥或读取失败: err=%v raw=%s", err, storedPref)
	}
}

type ctxProbeFSDriver struct {
	driver.FSDriver
	onList func(ctx context.Context)
}

func (d *ctxProbeFSDriver) List(ctx context.Context, dir string) ([]driver.Entry, error) {
	if d.onList != nil {
		d.onList(ctx)
	}
	return d.FSDriver.List(ctx, dir)
}

func TestVFSBrowserLocalListAndBatchXferEndpoints(t *testing.T) {
	quarkuc.Register()

	ctx := context.Background()
	tmp := t.TempDir()
	dbPath := filepath.Join(tmp, "rockpan.db")
	st, err := store.Open(ctx, dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	memSealer, _ := vault.NewMemorySealer()
	vl := vault.New(memSealer)
	env, err := vl.InitNew("")
	if err != nil {
		t.Fatal(err)
	}
	_ = st.SaveVaultMeta(ctx, store.VaultMeta{
		HasMasterPwd: env.HasMasterPwd,
		WrappedDEK:   env.WrappedDEK,
		Nonce:        env.Nonce,
		Salt:         env.Salt,
	})

	mgr, err := driver.NewManager(driver.ManagerConfig{
		DataDir: tmp,
		TempDir: tmp,
		Store:   st,
		Vault:   vl,
	})
	if err != nil {
		t.Fatal(err)
	}

	accID := "acc-s401"
	credSecret := "S401_NEVER_LEAK_COOKIE_VALUE_8899"
	cBlob, cNonce, err := vl.SealCredential(accID, []byte(`{"cookie":"__puus=`+credSecret+`"}`))
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SaveAccountWithCredential(ctx, store.Account{
		ID:            accID,
		Driver:        "Quark",
		Label:         "主网盘",
		PrimaryDriver: "Quark",
	}, store.Credential{
		AccountID: accID,
		Cipher:    cBlob,
		Nonce:     cNonce,
	}); err != nil {
		t.Fatal(err)
	}

	var observedRemaining time.Duration
	var observedHasDeadline bool
	rawFake := fakedriver.New(accID, "Quark", nil)
	probedDrv := &ctxProbeFSDriver{
		FSDriver: rawFake,
		onList: func(listCtx context.Context) {
			if dl, ok := listCtx.Deadline(); ok {
				observedHasDeadline = true
				observedRemaining = time.Until(dl)
			}
		},
	}
	mgr.RegisterCustomDriver(accID, probedDrv)

	v := vfs.New(vfs.Config{StagingDir: filepath.Join(tmp, "staging")})
	// 使用 transfer 档（0 缓存）以每次确定性触发底层 Driver.List 校验 60s ctx 超时传递。
	plainMnt := store.Mount{
		ID:        "mnt-plain-s401",
		AccountID: accID,
		VFSPath:   "/cloud",
		Letter:    "Z:",
		Profile:   vfs.ProfileTransfer,
	}
	_ = st.SaveMount(ctx, plainMnt)
	if err := v.Mount(plainMnt, probedDrv); err != nil {
		t.Fatal(err)
	}

	// 准备云端目录结构：空目录 /cloud/empty、媒体文件 /cloud/movie.mkv、单层目录 /cloud/pack/{a.txt,b.pdf}。
	_ = v.MakeDir(ctx, "/cloud/empty")
	_ = v.MakeDir(ctx, "/cloud/pack")
	_ = v.MakeDir(ctx, "/cloud/uploads")
	writeVFSFile := func(vp, content string) {
		wh, wErr := v.OpenWrite(ctx, vp)
		if wErr != nil {
			t.Fatal(wErr)
		}
		_, _ = wh.Write([]byte(content))
		if cErr := wh.Close(); cErr != nil {
			t.Fatal(cErr)
		}
	}
	writeVFSFile("/cloud/movie.mkv", "FAKE-MKV-STREAM-DATA")
	writeVFSFile("/cloud/pack/a.txt", "PACK-A")
	writeVFSFile("/cloud/pack/b.pdf", "PACK-B-PDF")

	// 另挂一个开启 Crypt 文件名+内容加密的挂载点 /secretbox，验证 /api/vfs/ls 自动呈现解密后逻辑视图。
	rawCryptBackend := fakedriver.New(accID+"-crypt", "Quark", nil)
	cryptMnt := store.Mount{
		ID:        "mnt-crypt-s401",
		AccountID: accID,
		VFSPath:   "/secretbox",
		Letter:    "Y:",
		Profile:   vfs.ProfileDocs,
	}
	_ = st.SaveMount(ctx, cryptMnt)
	_ = v.Mount(cryptMnt, rawCryptBackend)

	xferEng := xfer.NewEngine(xfer.Config{
		Store:         st,
		VFS:           v,
		MaxConcurrent: 2,
	})
	if err := xferEng.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer xferEng.Close()

	fastKDF := vfs.CryptKDFParams{Time: 1, MemoryKiB: 8 * 1024, Threads: 1}
	srv, err := NewServer(Config{
		ListenAddr: "127.0.0.1:0",
		Store:      st,
		Vault:      vl,
		DriverMgr:  mgr,
		VFS:        v,
		Xfer:       xferEng,
		CryptKDF:   &fastKDF,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	defer srv.Close(ctx)

	cli := &http.Client{}
	doJSON := func(method, path string, payload any) (int, []byte) {
		var rdr io.Reader
		if payload != nil {
			b, _ := json.Marshal(payload)
			rdr = bytes.NewReader(b)
		}
		req, _ := http.NewRequest(method, srv.BaseURL()+path, rdr)
		req.Header.Set("Authorization", "Bearer "+srv.AuthKey())
		req.Header.Set("X-RockPan-Client", "webview")
		req.Header.Set("Origin", srv.BaseURL())
		resp, reqErr := cli.Do(req)
		if reqErr != nil {
			t.Fatal(reqErr)
		}
		raw, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if strings.Contains(string(raw), credSecret) {
			t.Fatalf("响应泄漏了明文账号凭据: %s", string(raw))
		}
		return resp.StatusCode, raw
	}

	// 启用 /secretbox 的 Crypt 透明加密并写入逻辑文件。
	mgr.RegisterCustomDriver(accID, rawCryptBackend)
	cryptPass := "S401_CRYPT_MOUNT_PASSPHRASE_SECRET"
	cCode, cRaw := doJSON(http.MethodPost, "/api/crypt/mounts/mnt-crypt-s401", map[string]any{
		"enabled":       true,
		"passphrase":    cryptPass,
		"encrypt_names": true,
	})
	if cCode != http.StatusOK {
		t.Fatalf("开启 Crypt 失败: %d %s", cCode, string(cRaw))
	}
	mgr.RegisterCustomDriver(accID, probedDrv)
	writeVFSFile("/secretbox/机密合同.pdf", "CONFIDENTIAL-CONTRACT")

	// 1. VFS 根挂载列表枚举。
	code, rootRaw := doJSON(http.MethodGet, "/api/vfs/ls?path=/", nil)
	if code != http.StatusOK {
		t.Fatalf("枚举 VFS 根失败: %d %s", code, string(rootRaw))
	}
	var rootResp struct {
		Path    string            `json:"path"`
		Entries []VFSBrowserEntry `json:"entries"`
	}
	_ = json.Unmarshal(rootRaw, &rootResp)
	if rootResp.Path != "/" || len(rootResp.Entries) != 2 {
		t.Fatalf("期望 VFS 根包含 2 个挂载点，实际: %+v", rootResp)
	}

	// 2. 子目录枚举、媒体分类推断与 60s ctx 超时传递校验。
	code, subRaw := doJSON(http.MethodGet, "/api/vfs/ls?path=/cloud", nil)
	if code != http.StatusOK {
		t.Fatalf("枚举 /cloud 失败: %d %s", code, string(subRaw))
	}
	if !observedHasDeadline || observedRemaining < 50*time.Second || observedRemaining > 61*time.Second {
		t.Fatalf("期望 /api/vfs/ls 向底层传递约 60s ctx 超时，实际 hasDeadline=%v remaining=%v", observedHasDeadline, observedRemaining)
	}
	var subResp struct {
		AccountID string            `json:"account_id"`
		Entries   []VFSBrowserEntry `json:"entries"`
	}
	_ = json.Unmarshal(subRaw, &subResp)
	if subResp.AccountID != accID {
		t.Fatalf("期望解析出挂载所属 account_id=%s，实际=%s", accID, subResp.AccountID)
	}
	foundMovie := false
	for _, e := range subResp.Entries {
		if e.Name == "movie.mkv" && e.Category == "video" && !e.IsDir {
			foundMovie = true
		}
	}
	if !foundMovie {
		t.Fatalf("未在 /cloud 枚举到 video 分类的 movie.mkv: %+v", subResp.Entries)
	}

	// 3. 空目录枚举（entries 必须为空数组 [] 而非 null）与 Crypt 挂载逻辑解密视图校验。
	code, emptyRaw := doJSON(http.MethodGet, "/api/vfs/ls?path=/cloud/empty", nil)
	if code != http.StatusOK || !strings.Contains(string(emptyRaw), `"entries":[]`) {
		t.Fatalf("空目录枚举结果不符合预期: code=%d body=%s", code, string(emptyRaw))
	}
	code, cryptLsRaw := doJSON(http.MethodGet, "/api/vfs/ls?path=/secretbox", nil)
	if code != http.StatusOK || !strings.Contains(string(cryptLsRaw), "机密合同.pdf") || strings.Contains(string(cryptLsRaw), cryptPass) {
		t.Fatalf("Crypt 挂载目录未自动呈现解密后逻辑名或发生口令泄漏: code=%d body=%s", code, string(cryptLsRaw))
	}

	// 4. 云端与本地路径越界校验。
	if badCode, _ := doJSON(http.MethodGet, "/api/vfs/ls?path="+url.QueryEscape("/cloud/../secretbox"), nil); badCode != http.StatusBadRequest {
		t.Fatalf("VFS 越界路径期望 400，实际=%d", badCode)
	}
	if badCode, _ := doJSON(http.MethodGet, "/api/fs/local-list?path="+url.QueryEscape(tmp+`/../..`), nil); badCode != http.StatusBadRequest {
		t.Fatalf("本地 .. 越界路径期望 400，实际=%d", badCode)
	}
	if badCode, _ := doJSON(http.MethodGet, "/api/fs/local-list?path=relative/dir", nil); badCode != http.StatusBadRequest {
		t.Fatalf("本地相对路径期望 400，实际=%d", badCode)
	}

	// 5. 本地盘符/主目录根枚举、临时目录枚举与敏感数据文件（rockpan.db* / vault.key）黑名单过滤。
	code, localRootsRaw := doJSON(http.MethodGet, "/api/fs/local-list", nil)
	if code != http.StatusOK || !strings.Contains(string(localRootsRaw), `"is_root_list":true`) {
		t.Fatalf("枚举本地快捷根与盘符失败: code=%d body=%s", code, string(localRootsRaw))
	}

	// 在 tmp 下放置敏感密钥文件与普通用户文件/子目录。
	_ = os.WriteFile(filepath.Join(tmp, "rockpan.db-wal"), []byte("wal"), 0o600)
	_ = os.WriteFile(filepath.Join(tmp, "vault.key"), []byte("raw-kek"), 0o600)
	_ = os.WriteFile(filepath.Join(tmp, ".rockpan-machine.key"), []byte("mach-kek"), 0o600)
	localSrcDir := filepath.Join(tmp, "user_workspace")
	_ = os.MkdirAll(filepath.Join(localSrcDir, "Photos"), 0o755)
	upFile1 := filepath.Join(localSrcDir, "report.pdf")
	upFile2 := filepath.Join(localSrcDir, "song.flac")
	_ = os.WriteFile(upFile1, []byte("PDF-UPLOAD-1"), 0o644)
	_ = os.WriteFile(upFile2, []byte("FLAC-UPLOAD-2"), 0o644)

	// 枚举含 rockpan.db 与 vault.key 的 tmp 目录，验证敏感文件被彻底隐藏而 user_workspace 正常可见。
	code, tmpListRaw := doJSON(http.MethodGet, "/api/fs/local-list?path="+url.QueryEscape(tmp)+"&include_files=1", nil)
	if code != http.StatusOK {
		t.Fatalf("枚举本地临时目录失败: %d %s", code, string(tmpListRaw))
	}
	tmpListStr := string(tmpListRaw)
	for _, forbidden := range []string{"rockpan.db", "rockpan.db-wal", "vault.key", ".rockpan-machine.key"} {
		if strings.Contains(tmpListStr, forbidden) {
			t.Fatalf("严重违规：/api/fs/local-list 泄漏了敏感数据文件名 %q: %s", forbidden, tmpListStr)
		}
	}
	if !strings.Contains(tmpListStr, "user_workspace") {
		t.Fatalf("本地目录枚举未返回正常子目录 user_workspace: %s", tmpListStr)
	}

	// 直接请求敏感文件路径必须返回 403。
	if fCode, _ := doJSON(http.MethodGet, "/api/fs/local-list?path="+url.QueryEscape(filepath.Join(tmp, "vault.key")), nil); fCode != http.StatusForbidden {
		t.Fatalf("直接探测 vault.key 期望 403，实际=%d", fCode)
	}

	// include_files=0 仅返回文件夹，include_files=1 同时返回文件。
	_, dirOnlyRaw := doJSON(http.MethodGet, "/api/fs/local-list?path="+url.QueryEscape(localSrcDir)+"&include_files=0", nil)
	if strings.Contains(string(dirOnlyRaw), "report.pdf") || !strings.Contains(string(dirOnlyRaw), "Photos") {
		t.Fatalf("include_files=0 应仅返回文件夹: %s", string(dirOnlyRaw))
	}
	_, withFilesRaw := doJSON(http.MethodGet, "/api/fs/local-list?path="+url.QueryEscape(localSrcDir)+"&include_files=1", nil)
	if !strings.Contains(string(withFilesRaw), "report.pdf") || !strings.Contains(string(withFilesRaw), `"category":"audio"`) {
		t.Fatalf("include_files=1 应返回文件与媒体分类: %s", string(withFilesRaw))
	}

	// 6. POST /api/xfer/batch 批量上传与批量下载（含单层目录展开 + 敏感文件上传阻断）。
	if secUpCode, _ := doJSON(http.MethodPost, "/api/xfer/batch", map[string]any{
		"direction":      "upload",
		"local_paths":    []string{filepath.Join(tmp, "vault.key")},
		"target_vfs_dir": "/cloud/uploads",
	}); secUpCode != http.StatusForbidden {
		t.Fatalf("尝试通过批量入队上传 vault.key 期望 403 拦截，实际=%d", secUpCode)
	}

	upCode, upBatchRaw := doJSON(http.MethodPost, "/api/xfer/batch", map[string]any{
		"direction":      "upload",
		"local_paths":    []string{upFile1, upFile2},
		"target_vfs_dir": "/cloud/uploads",
	})
	if upCode != http.StatusOK {
		t.Fatalf("批量上传入队失败: %d %s", upCode, string(upBatchRaw))
	}
	var upBatchResp struct {
		EnqueuedCount int `json:"enqueued_count"`
	}
	_ = json.Unmarshal(upBatchRaw, &upBatchResp)
	if upBatchResp.EnqueuedCount != 2 {
		t.Fatalf("期望批量上传入队 2 个文件，实际=%d", upBatchResp.EnqueuedCount)
	}

	dlTargetDir := filepath.Join(tmp, "downloads_out")
	dlCode, dlBatchRaw := doJSON(http.MethodPost, "/api/xfer/batch", map[string]any{
		"direction":        "download",
		"vfs_paths":        []string{"/cloud/movie.mkv", "/cloud/pack"},
		"target_local_dir": dlTargetDir,
	})
	if dlCode != http.StatusOK {
		t.Fatalf("批量下载（单文件+单层目录）入队失败: %d %s", dlCode, string(dlBatchRaw))
	}
	var dlBatchResp struct {
		EnqueuedCount int `json:"enqueued_count"`
	}
	_ = json.Unmarshal(dlBatchRaw, &dlBatchResp)
	if dlBatchResp.EnqueuedCount != 3 {
		t.Fatalf("期望批量下载入队 3 个文件（1 单文件 + 2 目录子文件），实际=%d", dlBatchResp.EnqueuedCount)
	}

	// 等待传输引擎完成全部 5 条任务，验证落盘内容一致。
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		tasks, _ := st.ListXferTasks(ctx, 20)
		doneCnt := 0
		for _, tk := range tasks {
			if tk.Status == "done" {
				doneCnt++
			} else if tk.Status == "failed" {
				t.Fatalf("批量传输任务执行失败: %+v", tk)
			}
		}
		if doneCnt == 5 {
			break
		}
		time.Sleep(80 * time.Millisecond)
	}
	gotB, err := os.ReadFile(filepath.Join(dlTargetDir, "pack", "b.pdf"))
	if err != nil || string(gotB) != "PACK-B-PDF" {
		t.Fatalf("单层目录批量下载落盘校验失败: err=%v content=%q", err, string(gotB))
	}
}

func TestDecodeShareQREndpointNineProvidersAndBombGuard(t *testing.T) {
	ctx := context.Background()
	srv, err := NewServer(Config{
		ListenAddr: "127.0.0.1:0",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	defer srv.Close(ctx)

	cli := &http.Client{}

	// 1. 未携带会话鉴权必须 401 拒绝。
	unauthReq, _ := http.NewRequest(http.MethodPost, srv.BaseURL()+"/api/share/decode-qr", bytes.NewReader([]byte("test")))
	unauthResp, err := cli.Do(unauthReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = unauthResp.Body.Close()
	if unauthResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("未鉴权请求期望 401，实际=%d", unauthResp.StatusCode)
	}

	postRawImage := func(contentType string, payload []byte) (int, []byte) {
		req, _ := http.NewRequest(http.MethodPost, srv.BaseURL()+"/api/share/decode-qr", bytes.NewReader(payload))
		req.Header.Set("Authorization", "Bearer "+srv.AuthKey())
		req.Header.Set("X-RockPan-Client", "webview")
		req.Header.Set("Origin", srv.BaseURL())
		req.Header.Set("Content-Type", contentType)
		resp, reqErr := cli.Do(req)
		if reqErr != nil {
			t.Fatal(reqErr)
		}
		raw, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		return resp.StatusCode, raw
	}

	postMultipartImage := func(filename string, imgBytes []byte, explicitPass string) (int, []byte) {
		var body bytes.Buffer
		mw := multipart.NewWriter(&body)
		if explicitPass != "" {
			_ = mw.WriteField("passcode", explicitPass)
		}
		fw, cErr := mw.CreateFormFile("file", filename)
		if cErr != nil {
			t.Fatal(cErr)
		}
		_, _ = fw.Write(imgBytes)
		_ = mw.Close()

		req, _ := http.NewRequest(http.MethodPost, srv.BaseURL()+"/api/share/decode-qr", &body)
		req.Header.Set("Authorization", "Bearer "+srv.AuthKey())
		req.Header.Set("X-RockPan-Client", "webview")
		req.Header.Set("Origin", srv.BaseURL())
		req.Header.Set("Content-Type", mw.FormDataContentType())
		resp, reqErr := cli.Do(req)
		if reqErr != nil {
			t.Fatal(reqErr)
		}
		raw, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		return resp.StatusCode, raw
	}

	// 2. 九大网盘分享二维码 PNG 经 /api/share/decode-qr 100% 还原盘种、URL 与提取码（覆盖 multipart 与原始 image/png 两种传输形态）。
	nineCases := []struct {
		useMultipart bool
		qrContent    string
		wantProvider string
		wantCleanURL string
		wantShareID  string
		wantPass     string
	}{
		{true, "夸克分享 https://pan.quark.cn/s/qkApi01 提取码：q1w2", "Quark", "https://pan.quark.cn/s/qkApi01", "qkApi01", "q1w2"},
		{false, "https://drive.uc.cn/s/ucApi02?pwd=u3c4", "UC", "https://drive.uc.cn/s/ucApi02", "ucApi02", "u3c4"},
		{true, "https://www.alipan.com/s/aliApi03 提取码: a5l6", "AliyundriveOpen", "https://www.alipan.com/s/aliApi03", "aliApi03", "a5l6"},
		{false, "https://pan.xunlei.com/s/xlApi04?pwd=x7l8", "Thunder", "https://pan.xunlei.com/s/xlApi04", "xlApi04", "x7l8"},
		{true, "https://pan.baidu.com/s/1bdApi05 提取码：b9d0", "BaiduNetdisk", "https://pan.baidu.com/s/1bdApi05", "1bdApi05", "b9d0"},
		{false, "https://cloud.189.cn/t/tyApi06 访问码：t1y2", "189CloudPC", "https://cloud.189.cn/t/tyApi06", "tyApi06", "t1y2"},
		{true, "https://caiyun.139.com/w/i/ydApi07 口令: y3d4", "139Yun", "https://caiyun.139.com/w/i/ydApi07", "ydApi07", "y3d4"},
		{false, "https://pan.wo.cn/s/woApi08?code=w5o6", "WoPan", "https://pan.wo.cn/s/woApi08", "woApi08", "w5o6"},
		{true, "https://drive.google.com/drive/folders/1gdApi09", "GoogleDrive", "https://drive.google.com/drive/folders/1gdApi09", "1gdApi09", ""},
	}

	for _, tc := range nineCases {
		pngBytes, encErr := qrcodegen.Encode(tc.qrContent, qrcodegen.Medium, 280)
		if encErr != nil {
			t.Fatal(encErr)
		}
		var code int
		var raw []byte
		if tc.useMultipart {
			code, raw = postMultipartImage("share.png", pngBytes, "")
		} else {
			code, raw = postRawImage("image/png", pngBytes)
		}
		if code != http.StatusOK {
			t.Fatalf("解码 %s 二维码失败: code=%d body=%s", tc.wantProvider, code, string(raw))
		}
		var got share.DecodedShareQR
		if err := json.Unmarshal(raw, &got); err != nil {
			t.Fatal(err)
		}
		if got.Detected.Provider != tc.wantProvider ||
			got.Detected.CleanURL != tc.wantCleanURL ||
			got.Detected.ShareID != tc.wantShareID ||
			got.Detected.Passcode != tc.wantPass {
			t.Fatalf("%s 还原结果不符: got=%+v", tc.wantProvider, got.Detected)
		}
	}

	// 3. 超大伪造图片头（60000x60000 解压炸弹）必须被前置 400 拦截。
	var bombBuf bytes.Buffer
	bombBuf.Write([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'})
	ihdr := make([]byte, 13)
	binary.BigEndian.PutUint32(ihdr[0:4], 60000)
	binary.BigEndian.PutUint32(ihdr[4:8], 60000)
	ihdr[8] = 8
	ihdr[9] = 6
	_ = binary.Write(&bombBuf, binary.BigEndian, uint32(len(ihdr)))
	bombBuf.WriteString("IHDR")
	bombBuf.Write(ihdr)
	crc := crc32.NewIEEE()
	_, _ = crc.Write([]byte("IHDR"))
	_, _ = crc.Write(ihdr)
	_ = binary.Write(&bombBuf, binary.BigEndian, crc.Sum32())

	bombCode, _ := postRawImage("image/png", bombBuf.Bytes())
	if bombCode != http.StatusBadRequest {
		t.Fatalf("伪造超大尺寸 PNG 头期望 400 拦截，实际=%d", bombCode)
	}

	// 4. 超过 10 MiB 请求体必须被 413 拦截。
	hugePayload := bytes.Repeat([]byte{0x41}, share.MaxQRImageBytes+512*1024)
	hugeCode, _ := postRawImage("image/png", hugePayload)
	if hugeCode != http.StatusRequestEntityTooLarge {
		t.Fatalf("超过 10 MiB 请求体期望 413 拦截，实际=%d", hugeCode)
	}

	// 5. 不含二维码的普通图片应返回 422。
	blank := image.NewRGBA(image.Rect(0, 0, 80, 80))
	for y := 0; y < 80; y++ {
		for x := 0; x < 80; x++ {
			blank.Set(x, y, color.RGBA{R: 200, G: 210, B: 220, A: 255})
		}
	}
	var blankPNG bytes.Buffer
	_ = png.Encode(&blankPNG, blank)
	blankCode, _ := postMultipartImage("blank.png", blankPNG.Bytes(), "")
	if blankCode != http.StatusUnprocessableEntity {
		t.Fatalf("无二维码普通图片期望 422，实际=%d", blankCode)
	}
}

type apiGateState struct {
	releaseGate chan struct{}
	headReached chan struct{}
	once        sync.Once
}

type apiSeqPlayDriver struct {
	*fakedriver.FakeDriver
	raw           []byte
	headGateBytes int64

	mu   sync.Mutex
	gate *apiGateState
}

func (d *apiSeqPlayDriver) setGate(releaseGate, headReached chan struct{}) {
	d.mu.Lock()
	d.gate = &apiGateState{releaseGate: releaseGate, headReached: headReached}
	d.mu.Unlock()
}

func (d *apiSeqPlayDriver) ResolveLink(_ context.Context, _ string, _ http.Header) (*driver.ResolvedLink, error) {
	return &driver.ResolvedLink{
		Policy:        driver.LinkMustProxy,
		ContentLength: int64(len(d.raw)),
		Header:        make(http.Header),
		OpenRange: func(ctx context.Context, start, length int64) (io.ReadCloser, error) {
			end := int64(len(d.raw))
			if length > 0 && start+length < end {
				end = start + length
			}
			slice := d.raw[start:end]
			d.mu.Lock()
			gs := d.gate
			d.mu.Unlock()
			if start == 0 && gs != nil && gs.releaseGate != nil && d.headGateBytes > 0 && int64(len(slice)) > d.headGateBytes {
				return &apiGatedReader{
					ctx:         ctx,
					head:        slice[:d.headGateBytes],
					rest:        slice[d.headGateBytes:],
					releaseGate: gs.releaseGate,
					onGate: func() {
						gs.once.Do(func() {
							if gs.headReached != nil {
								close(gs.headReached)
							}
						})
					},
				}, nil
			}
			return io.NopCloser(bytes.NewReader(slice)), nil
		},
	}, nil
}

type apiGatedReader struct {
	ctx         context.Context
	head        []byte
	rest        []byte
	headSent    bool
	releaseGate chan struct{}
	onGate      func()
}

func (g *apiGatedReader) Read(p []byte) (int, error) {
	if len(g.head) > 0 {
		n := copy(p, g.head)
		g.head = g.head[n:]
		return n, nil
	}
	if !g.headSent {
		g.headSent = true
		if g.onGate != nil {
			g.onGate()
		}
		select {
		case <-g.releaseGate:
		case <-g.ctx.Done():
			return 0, g.ctx.Err()
		}
	}
	if len(g.rest) == 0 {
		return 0, io.EOF
	}
	n := copy(p, g.rest)
	g.rest = g.rest[n:]
	return n, nil
}

func (g *apiGatedReader) Close() error { return nil }

func TestXferTelemetryDiskSpaceSequentialPlayAndDeleteTempAPI(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	st, err := store.Open(ctx, filepath.Join(tmp, "api_s403.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	accID := "acc-s403-api"
	_ = st.SaveAccountWithCredential(ctx, store.Account{
		ID:            accID,
		Driver:        "139Yun",
		Label:         "S403API盘",
		PrimaryDriver: "139Yun",
	}, store.Credential{
		AccountID: accID,
		Cipher:    []byte{1},
		Nonce:     []byte("123456789012"),
	})

	const fileSize = 2*1024*1024 + 512*1024 // 2.5 MiB
	videoData := make([]byte, fileSize)
	for i := range videoData {
		videoData[i] = byte(i % 251)
	}
	baseFake := fakedriver.New(accID, "139Yun", nil)
	_ = baseFake.Put(ctx, "/", "clip.mp4", bytes.NewReader(videoData), int64(len(videoData)), time.Now())

	releaseGate := make(chan struct{})
	headReached := make(chan struct{})
	spyDrv := &apiSeqPlayDriver{
		FakeDriver:    baseFake,
		raw:           videoData,
		headGateBytes: 256 * 1024,
	}
	spyDrv.setGate(releaseGate, headReached)

	v := vfs.New(vfs.Config{StagingDir: filepath.Join(tmp, "staging")})
	if err := v.Mount(store.Mount{
		ID:        "mnt-s403-api",
		AccountID: accID,
		VFSPath:   "/media",
		Profile:   vfs.ProfileStream,
	}, spyDrv); err != nil {
		t.Fatal(err)
	}

	var availBytes atomic.Uint64
	availBytes.Store(512 * 1024 * 1024)

	eng := xfer.NewEngine(xfer.Config{
		Store:             st,
		VFS:               v,
		MaxConcurrent:     2,
		IdleTimeout:       5 * time.Second,
		DiskSpaceReserve:  32 * 1024 * 1024,
		TailPrefetchBytes: 1024 * 1024,
		Watchdog:          xfer.WatchdogConfig{Disabled: true},
		FreeSpaceFn: func(string) (uint64, error) {
			return availBytes.Load(), nil
		},
	})
	if err := eng.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer eng.Close()

	srv, err := NewServer(Config{
		ListenAddr: "127.0.0.1:0",
		Store:      st,
		VFS:        v,
		Xfer:       eng,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	defer srv.Close(ctx)

	cli := &http.Client{}
	doJSON := func(method, path string, payload any) (int, []byte) {
		var rdr io.Reader
		if payload != nil {
			b, _ := json.Marshal(payload)
			rdr = bytes.NewReader(b)
		}
		req, _ := http.NewRequest(method, srv.BaseURL()+path, rdr)
		req.Header.Set("Authorization", "Bearer "+srv.AuthKey())
		req.Header.Set("X-RockPan-Client", "webview")
		req.Header.Set("Origin", srv.BaseURL())
		resp, reqErr := cli.Do(req)
		if reqErr != nil {
			t.Fatal(reqErr)
		}
		raw, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		return resp.StatusCode, raw
	}

	// 1. 发起 sequential_play 下载任务。
	dst1 := filepath.Join(tmp, "out", "clip1.mp4")
	code, createRaw := doJSON(http.MethodPost, "/api/xfer/tasks", map[string]any{
		"account_id":      accID,
		"direction":       "download",
		"local_path":      dst1,
		"vfs_path":        "/media/clip.mp4",
		"sequential_play": true,
	})
	if code != http.StatusOK {
		t.Fatalf("创建 sequential_play 下载失败: code=%d body=%s", code, string(createRaw))
	}
	var created XferTaskDTO
	_ = json.Unmarshal(createRaw, &created)
	if !created.SequentialPlay {
		t.Fatalf("POST /api/xfer/tasks 应回显 sequential_play=true: %s", string(createRaw))
	}

	select {
	case <-headReached:
	case <-time.After(4 * time.Second):
		t.Fatal("等待首部达到门控超时")
	}

	// 2. 查询 /api/xfer/tasks 校验实时速率、playable 与全局 summary 字段。
	var listResp struct {
		Tasks   []XferTaskDTO      `json:"tasks"`
		Summary xfer.EngineSummary `json:"summary"`
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		lCode, listRaw := doJSON(http.MethodGet, "/api/xfer/tasks", nil)
		if lCode != http.StatusOK {
			t.Fatalf("GET /api/xfer/tasks 失败: %d %s", lCode, string(listRaw))
		}
		_ = json.Unmarshal(listRaw, &listResp)
		if len(listResp.Tasks) == 1 && listResp.Tasks[0].Playable {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if len(listResp.Tasks) != 1 {
		close(releaseGate)
		t.Fatalf("期望 1 条任务，实际=%d", len(listResp.Tasks))
	}
	tk := listResp.Tasks[0]
	if !tk.Playable || !tk.TailPrefetched || tk.PlayableBytes < 256*1024 || tk.SpeedBPS <= 0 {
		close(releaseGate)
		t.Fatalf("GET /api/xfer/tasks 遥测字段异常: %+v", tk)
	}
	if listResp.Summary.TotalDownloadBPS <= 0 || listResp.Summary.ActiveDownloads != 1 {
		close(releaseGate)
		t.Fatalf("GET /api/xfer/tasks summary 汇总异常: %+v", listResp.Summary)
	}

	// 3. DELETE ?delete_temp=0 删除任务记录但保留本地 .part 断点文件。
	delKeepCode, delKeepRaw := doJSON(http.MethodDelete, "/api/xfer/tasks/"+created.ID+"?delete_temp=0", nil)
	if delKeepCode != http.StatusOK || !strings.Contains(string(delKeepRaw), `"delete_temp":false`) {
		close(releaseGate)
		t.Fatalf("DELETE ?delete_temp=0 失败: %d %s", delKeepCode, string(delKeepRaw))
	}
	if _, err := os.Stat(dst1 + ".part"); err != nil {
		close(releaseGate)
		t.Fatalf("delete_temp=0 时必须保留本地 .part 文件: err=%v", err)
	}
	close(releaseGate)

	// 4. 新建任务并在写入后调用 DELETE ?delete_temp=1 彻底删除 .part。
	gate2 := make(chan struct{})
	reached2 := make(chan struct{})
	spyDrv.setGate(gate2, reached2)

	dst2 := filepath.Join(tmp, "out", "clip2.mp4")
	code2, createRaw2 := doJSON(http.MethodPost, "/api/xfer/tasks", map[string]any{
		"account_id": accID,
		"direction":  "download",
		"local_path": dst2,
		"vfs_path":   "/media/clip.mp4",
	})
	if code2 != http.StatusOK {
		t.Fatalf("创建任务 2 失败: %d %s", code2, string(createRaw2))
	}
	var created2 XferTaskDTO
	_ = json.Unmarshal(createRaw2, &created2)
	select {
	case <-reached2:
	case <-time.After(4 * time.Second):
		t.Fatal("等待任务 2 达到门控超时")
	}
	delPurgeCode, delPurgeRaw := doJSON(http.MethodDelete, "/api/xfer/tasks/"+created2.ID+"?delete_temp=1", nil)
	if delPurgeCode != http.StatusOK || !strings.Contains(string(delPurgeRaw), `"delete_temp":true`) {
		close(gate2)
		t.Fatalf("DELETE ?delete_temp=1 失败: %d %s", delPurgeCode, string(delPurgeRaw))
	}
	if _, err := os.Stat(dst2 + ".part"); !os.IsNotExist(err) {
		t.Fatalf("delete_temp=1 时应彻底删除本地 .part 文件: err=%v", err)
	}

	// 5. 本地磁盘空间不足时 POST /api/xfer/tasks 应返回 507 Insufficient Storage。
	availBytes.Store(4 * 1024 * 1024)
	fullCode, fullRaw := doJSON(http.MethodPost, "/api/xfer/tasks", map[string]any{
		"account_id": accID,
		"direction":  "download",
		"local_path": filepath.Join(tmp, "out", "clip3.mp4"),
		"vfs_path":   "/media/clip.mp4",
	})
	if fullCode != http.StatusInsufficientStorage {
		t.Fatalf("满盘预检期望 507，实际 code=%d body=%s", fullCode, string(fullRaw))
	}
}

func TestExternalBridgeRPCSettingsAndPush(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	dbPath := filepath.Join(tmp, "ext_rpc.db")
	st, err := store.Open(ctx, dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	vl := vault.New(nil)
	env, err := vl.InitNew("")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SaveVaultMeta(ctx, store.VaultMeta{
		HasMasterPwd: env.HasMasterPwd,
		WrappedDEK:   env.WrappedDEK,
		Nonce:        env.Nonce,
		Salt:         env.Salt,
	}); err != nil {
		t.Fatal(err)
	}

	fakeDrv := fakedriver.New("acc-ext-1", "139Yun", nil)
	sampleContent := []byte("0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZ-ROCKPAN-STREAM")
	if err := fakeDrv.MakeDir(ctx, "/", "电影"); err != nil {
		t.Fatal(err)
	}
	if err := fakeDrv.Put(ctx, "/电影", "测试视频 4K.mp4", bytes.NewReader(sampleContent), int64(len(sampleContent)), time.Now()); err != nil {
		t.Fatal(err)
	}

	v := vfs.New(vfs.Config{StagingDir: filepath.Join(tmp, "staging")})
	if err := v.Mount(store.Mount{
		ID:        "mnt-ext-1",
		AccountID: "acc-ext-1",
		VFSPath:   "/pan",
		Profile:   vfs.ProfileStream,
	}, fakeDrv); err != nil {
		t.Fatal(err)
	}

	gwSrv, err := gw.NewServer(gw.Config{
		ListenAddr: "127.0.0.1:0",
		VFS:        v,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := gwSrv.Start(); err != nil {
		t.Fatal(err)
	}
	defer gwSrv.Close(ctx)

	type recordedRPC struct {
		Method string          `json:"method"`
		Params json.RawMessage `json:"params"`
	}
	var rpcMu sync.Mutex
	var recorded []recordedRPC

	mockAria2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			JSONRPC string          `json:"jsonrpc"`
			ID      any             `json:"id"`
			Method  string          `json:"method"`
			Params  json.RawMessage `json:"params"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "bad rpc", http.StatusBadRequest)
			return
		}
		rpcMu.Lock()
		recorded = append(recorded, recordedRPC{Method: req.Method, Params: req.Params})
		rpcMu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		switch req.Method {
		case "aria2.getVersion":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0",
				"id":      req.ID,
				"result": map[string]any{
					"version":         "1.37.0",
					"enabledFeatures": []string{"Async DNS", "HTTPS"},
				},
			})
		case "aria2.addUri":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0",
				"id":      req.ID,
				"result":  "gid-rockpan-001",
			})
		default:
			_ = json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0",
				"id":      req.ID,
				"error":   map[string]any{"code": -32601, "message": "Method not found"},
			})
		}
	}))
	defer mockAria2.Close()

	srv, err := NewServer(Config{
		ListenAddr:   "127.0.0.1:0",
		Store:        st,
		Vault:        vl,
		VFS:          v,
		Gateway:      gwSrv,
		StreamSigner: gwSrv,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	defer srv.Close(ctx)

	cli := &http.Client{}
	doJSON := func(method, path string, payload any) (int, []byte) {
		var rdr io.Reader
		if payload != nil {
			b, _ := json.Marshal(payload)
			rdr = bytes.NewReader(b)
		}
		req, _ := http.NewRequest(method, srv.BaseURL()+path, rdr)
		req.Header.Set("Authorization", "Bearer "+srv.AuthKey())
		req.Header.Set("X-RockPan-Client", "webview")
		req.Header.Set("Origin", srv.BaseURL())
		resp, reqErr := cli.Do(req)
		if reqErr != nil {
			t.Fatal(reqErr)
		}
		raw, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		return resp.StatusCode, raw
	}

	const rpcSecret = "super-secret-aria2-token-999"
	saveCode, saveRaw := doJSON(http.MethodPost, "/api/external/settings", map[string]any{
		"rpc_endpoint": mockAria2.URL,
		"rpc_secret":   rpcSecret,
		"default_dir":  `D:\Downloads\RockPan`,
	})
	if saveCode != http.StatusOK {
		t.Fatalf("保存外部联动配置失败: %d %s", saveCode, string(saveRaw))
	}
	if strings.Contains(string(saveRaw), rpcSecret) {
		t.Fatal("POST /api/external/settings 响应禁止回传明文 RPC 密钥")
	}

	prefRaw, err := st.GetPref(ctx, prefExternalBridgeSettings)
	if err != nil {
		t.Fatalf("读取 pref 失败: %v", err)
	}
	if strings.Contains(prefRaw, rpcSecret) {
		t.Fatalf("安全事故：pref 表中包含明文 rpc_secret: %s", prefRaw)
	}
	dbBytes, err := os.ReadFile(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(dbBytes, []byte(rpcSecret)) {
		t.Fatal("安全事故：SQLite 数据库文件中检出明文 rpc_secret！")
	}

	getCode, getRaw := doJSON(http.MethodGet, "/api/external/settings", nil)
	if getCode != http.StatusOK || strings.Contains(string(getRaw), rpcSecret) {
		t.Fatalf("GET /api/external/settings 异常或泄漏密钥: %d %s", getCode, string(getRaw))
	}
	if !strings.Contains(string(getRaw), `"has_rpc_secret":true`) {
		t.Fatalf("期望 has_rpc_secret=true: %s", string(getRaw))
	}

	// 验证 aria2.getVersion 携带 token:<secret>。
	testCode, testRaw := doJSON(http.MethodPost, "/api/external/test-rpc", map[string]any{})
	if testCode != http.StatusOK || !strings.Contains(string(testRaw), `"version":"1.37.0"`) {
		t.Fatalf("POST /api/external/test-rpc 失败: %d %s", testCode, string(testRaw))
	}

	// 验证推送 VFS 文件到 aria2.addUri 并校验 127.0.0.1 HMAC 免密流可 Range 读取。
	pushCode, pushRaw := doJSON(http.MethodPost, "/api/external/push-rpc", map[string]any{
		"vfs_paths": []string{"/pan/电影/测试视频 4K.mp4"},
	})
	if pushCode != http.StatusOK {
		t.Fatalf("POST /api/external/push-rpc 失败: %d %s", pushCode, string(pushRaw))
	}
	var pushResp struct {
		OK          bool   `json:"ok"`
		PushedCount int    `json:"pushed_count"`
		Items       []struct {
			FileName  string `json:"file_name"`
			StreamURL string `json:"stream_url"`
			GID       string `json:"gid"`
		} `json:"items"`
	}
	_ = json.Unmarshal(pushRaw, &pushResp)
	if !pushResp.OK || pushResp.PushedCount != 1 || len(pushResp.Items) != 1 || pushResp.Items[0].GID != "gid-rockpan-001" {
		t.Fatalf("push-rpc 返回结构异常: %s", string(pushRaw))
	}

	rpcMu.Lock()
	defer rpcMu.Unlock()
	if len(recorded) != 2 {
		t.Fatalf("期望记录 2 次 RPC 调用，实际=%d", len(recorded))
	}

	var verParams []string
	_ = json.Unmarshal(recorded[0].Params, &verParams)
	if recorded[0].Method != "aria2.getVersion" || len(verParams) != 1 || verParams[0] != "token:"+rpcSecret {
		t.Fatalf("aria2.getVersion 参数异常: method=%s params=%s", recorded[0].Method, string(recorded[0].Params))
	}

	var addParams []json.RawMessage
	_ = json.Unmarshal(recorded[1].Params, &addParams)
	if recorded[1].Method != "aria2.addUri" || len(addParams) != 3 {
		t.Fatalf("aria2.addUri 参数异常: method=%s params=%s", recorded[1].Method, string(recorded[1].Params))
	}
	var tok string
	var uris []string
	var opts map[string]string
	_ = json.Unmarshal(addParams[0], &tok)
	_ = json.Unmarshal(addParams[1], &uris)
	_ = json.Unmarshal(addParams[2], &opts)

	if tok != "token:"+rpcSecret {
		t.Fatalf("aria2.addUri token 参数不匹配: %q", tok)
	}
	if len(uris) != 1 || !strings.HasPrefix(uris[0], "http://127.0.0.1:") || !strings.Contains(uris[0], "/s/") {
		t.Fatalf("aria2.addUri 必须接收本机 HMAC 签名流 URL: %v", uris)
	}
	if opts["out"] != "测试视频 4K.mp4" || opts["dir"] != `D:\Downloads\RockPan` {
		t.Fatalf("aria2.addUri 选项参数不匹配: %+v", opts)
	}

	// 直接用无 BasicAuth 的普通 HTTP 客户端以 Range 请求拉取签发的 127.0.0.1 HMAC 流。
	streamReq, _ := http.NewRequest(http.MethodGet, uris[0], nil)
	streamReq.Header.Set("Range", "bytes=10-19")
	streamResp, err := cli.Do(streamReq)
	if err != nil {
		t.Fatal(err)
	}
	streamBody, _ := io.ReadAll(streamResp.Body)
	_ = streamResp.Body.Close()
	if streamResp.StatusCode != http.StatusPartialContent || string(streamBody) != "ABCDEFGHIJ" {
		t.Fatalf("HMAC 签名流 Range 读取异常: status=%d body=%q", streamResp.StatusCode, string(streamBody))
	}
}

func TestExternalBridgePlayablePartStreamAndPlayer(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	st, err := store.Open(ctx, filepath.Join(tmp, "ext_play.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	accID := "acc-ext-play"
	if err := st.SaveAccountWithCredential(ctx, store.Account{
		ID:            accID,
		Driver:        "139Yun",
		Label:         "S404播放测试盘",
		PrimaryDriver: "139Yun",
	}, store.Credential{
		AccountID: accID,
		Cipher:    []byte{1},
		Nonce:     []byte("123456789012"),
	}); err != nil {
		t.Fatal(err)
	}
	const fileSize = 2*1024*1024 + 512*1024
	videoData := make([]byte, fileSize)
	for i := range videoData {
		videoData[i] = byte(i % 251)
	}
	baseFake := fakedriver.New(accID, "139Yun", nil)
	_ = baseFake.Put(ctx, "/", "movie.mp4", bytes.NewReader(videoData), int64(len(videoData)), time.Now())

	releaseGate := make(chan struct{})
	headReached := make(chan struct{})
	spyDrv := &apiSeqPlayDriver{
		FakeDriver:    baseFake,
		raw:           videoData,
		headGateBytes: 256 * 1024,
	}
	spyDrv.setGate(releaseGate, headReached)

	v := vfs.New(vfs.Config{StagingDir: filepath.Join(tmp, "staging")})
	if err := v.Mount(store.Mount{
		ID:        "mnt-ext-play",
		AccountID: accID,
		VFSPath:   "/media",
		Profile:   vfs.ProfileStream,
	}, spyDrv); err != nil {
		t.Fatal(err)
	}

	eng := xfer.NewEngine(xfer.Config{
		Store:             st,
		VFS:               v,
		MaxConcurrent:     2,
		IdleTimeout:       5 * time.Second,
		DiskSpaceReserve:  32 * 1024 * 1024,
		TailPrefetchBytes: 1024 * 1024,
		Watchdog:          xfer.WatchdogConfig{Disabled: true},
		FreeSpaceFn: func(string) (uint64, error) {
			return 512 * 1024 * 1024, nil
		},
	})
	if err := eng.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer eng.Close()

	dummyPlayer := filepath.Join(tmp, "fake-player.exe")
	if err := os.WriteFile(dummyPlayer, []byte("stub"), 0o644); err != nil {
		t.Fatal(err)
	}

	var launchedMu sync.Mutex
	var launchedExe, launchedURL string

	srv, err := NewServer(Config{
		ListenAddr: "127.0.0.1:0",
		Store:      st,
		VFS:        v,
		Xfer:       eng,
		LaunchPlayerFn: func(playerExe, streamURL string) error {
			launchedMu.Lock()
			launchedExe = playerExe
			launchedURL = streamURL
			launchedMu.Unlock()
			return nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	defer srv.Close(ctx)

	cli := &http.Client{}
	doJSON := func(method, path string, payload any) (int, []byte) {
		var rdr io.Reader
		if payload != nil {
			b, _ := json.Marshal(payload)
			rdr = bytes.NewReader(b)
		}
		req, _ := http.NewRequest(method, srv.BaseURL()+path, rdr)
		req.Header.Set("Authorization", "Bearer "+srv.AuthKey())
		req.Header.Set("X-RockPan-Client", "webview")
		req.Header.Set("Origin", srv.BaseURL())
		resp, reqErr := cli.Do(req)
		if reqErr != nil {
			t.Fatal(reqErr)
		}
		raw, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		return resp.StatusCode, raw
	}

	// 1. 先创建一条普通未完成的队列/暂停任务，验证未就绪时必须返回 409 Conflict。
	notReadyID := "xfer-not-ready"
	if err := st.SaveXferTask(ctx, store.XferTask{
		ID:        notReadyID,
		AccountID: accID,
		Direction: "download",
		LocalPath: filepath.Join(tmp, "notready.mp4"),
		VFSPath:   "/media/movie.mp4",
		Status:    "paused",
	}); err != nil {
		t.Fatal(err)
	}
	nrCode, _ := doJSON(http.MethodPost, "/api/external/open-player", map[string]any{
		"xfer_task_id": notReadyID,
		"player_path":  dummyPlayer,
	})
	if nrCode != http.StatusConflict {
		t.Fatalf("未就绪下载任务期望 409 Conflict，实际=%d", nrCode)
	}

	// 2. 启动 sequential_play 任务并等待进入 playable=true。
	dst := filepath.Join(tmp, "out", "movie.mp4")
	code, createRaw := doJSON(http.MethodPost, "/api/xfer/tasks", map[string]any{
		"account_id":      accID,
		"direction":       "download",
		"local_path":      dst,
		"vfs_path":        "/media/movie.mp4",
		"sequential_play": true,
	})
	if code != http.StatusOK {
		close(releaseGate)
		t.Fatalf("创建 sequential_play 任务失败: %d %s", code, string(createRaw))
	}
	var created XferTaskDTO
	_ = json.Unmarshal(createRaw, &created)

	select {
	case <-headReached:
	case <-time.After(4 * time.Second):
		close(releaseGate)
		t.Fatal("等待边下边播首部就绪超时")
	}

	deadline := time.Now().Add(3 * time.Second)
	playableReady := false
	for time.Now().Before(deadline) {
		lCode, listRaw := doJSON(http.MethodGet, "/api/xfer/tasks", nil)
		if lCode == http.StatusOK {
			var listResp struct {
				Tasks []XferTaskDTO `json:"tasks"`
			}
			_ = json.Unmarshal(listRaw, &listResp)
			for _, tk := range listResp.Tasks {
				if tk.ID == created.ID && tk.Playable {
					playableReady = true
					break
				}
			}
		}
		if playableReady {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if !playableReady {
		close(releaseGate)
		t.Fatal("任务未能及时进入 playable 状态")
	}

	// 3. 调起外部播放器并验证直接传参（非 shell）与 /__part_stream/ HMAC 签名校验 + Range 读取。
	playCode, playRaw := doJSON(http.MethodPost, "/api/external/open-player", map[string]any{
		"xfer_task_id": created.ID,
		"player_path":  dummyPlayer,
	})
	if playCode != http.StatusOK {
		close(releaseGate)
		t.Fatalf("open-player 失败: %d %s", playCode, string(playRaw))
	}

	launchedMu.Lock()
	gotExe, gotURL := launchedExe, launchedURL
	launchedMu.Unlock()
	if gotExe != filepath.Clean(dummyPlayer) || !strings.Contains(gotURL, "/__part_stream/") {
		close(releaseGate)
		t.Fatalf("播放器调起参数异常: exe=%q url=%q", gotExe, gotURL)
	}

	rngReq, _ := http.NewRequest(http.MethodGet, gotURL, nil)
	rngReq.Header.Set("Range", "bytes=4-19")
	rngResp, err := cli.Do(rngReq)
	if err != nil {
		close(releaseGate)
		t.Fatal(err)
	}
	rngBody, _ := io.ReadAll(rngResp.Body)
	_ = rngResp.Body.Close()
	if rngResp.StatusCode != http.StatusPartialContent || !bytes.Equal(rngBody, videoData[4:20]) {
		close(releaseGate)
		t.Fatalf("边下边播 .part 流 Range 校验失败: status=%d len=%d", rngResp.StatusCode, len(rngBody))
	}

	// 篡改签名必须返回 403。
	tamperedURL := strings.Replace(gotURL, "/__part_stream/", "/__part_stream/9", 1)
	tampResp, err := cli.Get(tamperedURL)
	if err != nil {
		close(releaseGate)
		t.Fatal(err)
	}
	_ = tampResp.Body.Close()
	if tampResp.StatusCode != http.StatusForbidden {
		close(releaseGate)
		t.Fatalf("篡改 .part 流签名期望 403，实际=%d", tampResp.StatusCode)
	}

	close(releaseGate)
	_, _ = doJSON(http.MethodDelete, "/api/xfer/tasks/"+created.ID+"?delete_temp=1", nil)
}

func TestExternalBridgeShareOptInGate(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	st, err := store.Open(ctx, filepath.Join(tmp, "ext_share_gate.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	vl := vault.New(nil)
	env, err := vl.InitNew("")
	if err != nil {
		t.Fatal(err)
	}
	_ = st.SaveVaultMeta(ctx, store.VaultMeta{
		HasMasterPwd: env.HasMasterPwd,
		WrappedDEK:   env.WrappedDEK,
		Nonce:        env.Nonce,
		Salt:         env.Salt,
	})

	accID := "acc-q-gate"
	credBytes := []byte(`{"cookie":"__puus=gate_cookie_val"}`)
	ciph, nonce, err := vl.SealCredential(accID, credBytes)
	if err != nil {
		t.Fatal(err)
	}
	_ = st.SaveAccountWithCredential(ctx, store.Account{
		ID:            accID,
		Driver:        "Quark",
		Label:         "夸克门禁号",
		PrimaryDriver: "Quark",
	}, store.Credential{
		AccountID: accID,
		Cipher:    ciph,
		Nonce:     nonce,
	})

	shareUpstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/share/sharepage/token":
			_, _ = w.Write([]byte(`{"status":200,"code":0,"data":{"stoken":"st_gate","title":"门禁测试"}}`))
		case "/share/sharepage/detail":
			_, _ = w.Write([]byte(`{"status":200,"code":0,"data":{"list":[{"fid":"f1","file_name":"demo.mp4","size":1024,"file":true,"updated_at":1733500000000,"share_fid_token":"tk1"}]},"metadata":{"_total":1}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer shareUpstream.Close()

	v := vfs.New(vfs.Config{StagingDir: filepath.Join(tmp, "staging")})
	gwSrv, err := gw.NewServer(gw.Config{ListenAddr: "127.0.0.1:0", VFS: v})
	if err != nil {
		t.Fatal(err)
	}
	_ = gwSrv.Start()
	defer gwSrv.Close(ctx)

	srv, err := NewServer(Config{
		ListenAddr:   "127.0.0.1:0",
		Store:        st,
		Vault:        vl,
		VFS:          v,
		Gateway:      gwSrv,
		StreamSigner: gwSrv,
		ShareEndpoints: &share.Endpoints{
			QuarkAPIBase: shareUpstream.URL,
			HTTPClient:   shareUpstream.Client(),
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = srv.Start()
	defer srv.Close(ctx)

	cli := &http.Client{}
	doJSON := func(method, path string, payload any) (int, []byte) {
		var rdr io.Reader
		if payload != nil {
			b, _ := json.Marshal(payload)
			rdr = bytes.NewReader(b)
		}
		req, _ := http.NewRequest(method, srv.BaseURL()+path, rdr)
		req.Header.Set("Authorization", "Bearer "+srv.AuthKey())
		req.Header.Set("X-RockPan-Client", "webview")
		req.Header.Set("Origin", srv.BaseURL())
		resp, reqErr := cli.Do(req)
		if reqErr != nil {
			t.Fatal(reqErr)
		}
		raw, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		return resp.StatusCode, raw
	}

	pCode, pRaw := doJSON(http.MethodPost, "/api/share/parse", map[string]any{
		"raw_text":   "https://pan.quark.cn/s/gate01",
		"account_id": accID,
	})
	if pCode != http.StatusOK {
		t.Fatalf("解析分享失败: %d %s", pCode, string(pRaw))
	}
	var pRes struct {
		SessionID string `json:"session_id"`
	}
	_ = json.Unmarshal(pRaw, &pRes)

	// direct_link_opt_in=false 时，无论是推 RPC 还是外部播放器都必须被 403 门禁拦下。
	pushCode, pushRaw := doJSON(http.MethodPost, "/api/external/push-rpc", map[string]any{
		"share_session_id": pRes.SessionID,
		"share_account_id": accID,
		"share_fid":        "f1",
	})
	if pushCode != http.StatusForbidden {
		t.Fatalf("未开启免转存知情同意时 push-rpc 期望 403，实际=%d body=%s", pushCode, string(pushRaw))
	}

	playCode, playRaw := doJSON(http.MethodPost, "/api/external/open-player", map[string]any{
		"share_session_id": pRes.SessionID,
		"share_account_id": accID,
		"share_fid":        "f1",
	})
	if playCode != http.StatusForbidden {
		t.Fatalf("未开启免转存知情同意时 open-player 期望 403，实际=%d body=%s", playCode, string(playRaw))
	}
}

func TestLANGatewayToggleSourceCodeAndPairedPeerVFSMount(t *testing.T) {
	webdavdrv.Register()

	ctx := context.Background()
	tmp := t.TempDir()

	// 1. 启动「桌面端」核心（包含一个模拟网盘挂载 /cloud 与测试文件 /cloud/note.md）。
	stA, err := store.Open(ctx, filepath.Join(tmp, "desktop.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer stA.Close()

	memSealerA, _ := vault.NewMemorySealer()
	vlA := vault.New(memSealerA)
	envA, err := vlA.InitNew("")
	if err != nil {
		t.Fatal(err)
	}
	_ = stA.SaveVaultMeta(ctx, store.VaultMeta{
		HasMasterPwd: envA.HasMasterPwd,
		WrappedDEK:   envA.WrappedDEK,
		Nonce:        envA.Nonce,
		Salt:         envA.Salt,
	})

	vfsA := vfs.New(vfs.Config{StagingDir: filepath.Join(tmp, "stageA")})
	fakeA := fakedriver.New("acc-desk", "139Yun", nil)
	noteContent := "hello from desktop rockpan core"
	if err := fakeA.Put(ctx, "/", "note.md", bytes.NewReader([]byte(noteContent)), int64(len(noteContent)), time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := vfsA.Mount(store.Mount{
		ID:        "mnt-desk",
		AccountID: "acc-desk",
		VFSPath:   "/cloud",
		Profile:   vfs.ProfileDocs,
	}, fakeA); err != nil {
		t.Fatal(err)
	}

	gwSrvA, err := gw.NewServer(gw.Config{
		ListenAddr: "127.0.0.1:0",
		VFS:        vfsA,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := gwSrvA.Start(); err != nil {
		t.Fatal(err)
	}
	defer gwSrvA.Close(ctx)

	apiSrvA, err := NewServer(Config{
		ListenAddr: "127.0.0.1:0",
		Store:      stA,
		Vault:      vlA,
		VFS:        vfsA,
		Gateway:    gwSrvA,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := apiSrvA.Start(); err != nil {
		t.Fatal(err)
	}
	defer apiSrvA.Close(ctx)

	cli := &http.Client{Timeout: 10 * time.Second}
	doJSON := func(srv *Server, method, path string, payload any) (int, []byte) {
		var rdr io.Reader
		if payload != nil {
			b, _ := json.Marshal(payload)
			rdr = bytes.NewReader(b)
		}
		req, _ := http.NewRequest(method, srv.BaseURL()+path, rdr)
		req.Header.Set("Authorization", "Bearer "+srv.AuthKey())
		req.Header.Set("X-RockPan-Client", "webview")
		req.Header.Set("Origin", srv.BaseURL())
		resp, reqErr := cli.Do(req)
		if reqErr != nil {
			t.Fatal(reqErr)
		}
		raw, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		return resp.StatusCode, raw
	}

	// 2. /api/gateway/lan 必须拦截通配地址 0.0.0.0、公网 IP 8.8.8.8 与不足 12 位的弱口令。
	if code, _ := doJSON(apiSrvA, http.MethodPost, "/api/gateway/lan", map[string]any{
		"enabled":    true,
		"bind_ip":    "0.0.0.0",
		"port":       8730,
		"passphrase": "STRONG_LAN_PASSPHRASE_123",
	}); code != http.StatusForbidden {
		t.Fatalf("0.0.0.0 局域网绑定期望 403，实际=%d", code)
	}
	if code, _ := doJSON(apiSrvA, http.MethodPost, "/api/gateway/lan", map[string]any{
		"enabled":    true,
		"bind_ip":    "8.8.8.8",
		"port":       8730,
		"passphrase": "STRONG_LAN_PASSPHRASE_123",
	}); code != http.StatusForbidden {
		t.Fatalf("公网 IP 局域网绑定期望 403，实际=%d", code)
	}
	if code, _ := doJSON(apiSrvA, http.MethodPost, "/api/gateway/lan", map[string]any{
		"enabled":    true,
		"bind_ip":    "127.0.0.1",
		"port":       0,
		"passphrase": "short",
	}); code != http.StatusBadRequest {
		t.Fatalf("不足 12 位弱口令期望 400，实际=%d", code)
	}

	// 3. 动态开启局域网 WebDAV，验证配置加密落库、暴露只读 /SOURCE-CODE.txt 与禁止写入/删除。
	lanPass := "S501_DESKTOP_LAN_AUTH_KEY_9876"
	lanCode, lanRaw := doJSON(apiSrvA, http.MethodPost, "/api/gateway/lan", map[string]any{
		"enabled":    true,
		"bind_ip":    "127.0.0.1",
		"port":       0,
		"basic_user": "rockpan",
		"passphrase": lanPass,
	})
	if lanCode != http.StatusOK {
		t.Fatalf("开启局域网共享失败: code=%d body=%s", lanCode, string(lanRaw))
	}
	var lanDTO LANGatewayStatusDTO
	_ = json.Unmarshal(lanRaw, &lanDTO)
	if !lanDTO.Active || !lanDTO.Enabled || lanDTO.SourceCodePath != "/SOURCE-CODE.txt" || lanDTO.SourceCodeNotice == "" || !strings.HasPrefix(lanDTO.BaseURL, "http://127.0.0.1:") {
		t.Fatalf("局域网状态响应异常: %+v", lanDTO)
	}
	storedLANPref, err := stA.GetPref(ctx, prefGatewayLANState)
	if err != nil || strings.Contains(storedLANPref, lanPass) {
		t.Fatalf("严重违规：gateway.lan.v1 持久化包含明文口令或读取失败: err=%v raw=%s", err, storedLANPref)
	}

	// 校验只读 AGPL 声明文件。
	srcReq, _ := http.NewRequest(http.MethodGet, lanDTO.BaseURL+"/SOURCE-CODE.txt", nil)
	srcReq.SetBasicAuth("rockpan", lanPass)
	srcResp, err := cli.Do(srcReq)
	if err != nil {
		t.Fatal(err)
	}
	srcBody, _ := io.ReadAll(srcResp.Body)
	_ = srcResp.Body.Close()
	if srcResp.StatusCode != http.StatusOK || !strings.Contains(string(srcBody), "AGPL-3.0") {
		t.Fatalf("GET /SOURCE-CODE.txt 异常: status=%d body=%s", srcResp.StatusCode, string(srcBody))
	}
	putSrcReq, _ := http.NewRequest(http.MethodPut, lanDTO.BaseURL+"/SOURCE-CODE.txt", strings.NewReader("overwrite"))
	putSrcReq.SetBasicAuth("rockpan", lanPass)
	putSrcResp, err := cli.Do(putSrcReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = putSrcResp.Body.Close()
	if putSrcResp.StatusCode != http.StatusForbidden {
		t.Fatalf("PUT /SOURCE-CODE.txt 期望 403，实际=%d", putSrcResp.StatusCode)
	}

	// 4. 在桌面端签发配对码（默认绑定当前激活的 LAN 地址与只读权限）。
	qrCode, qrRaw := doJSON(apiSrvA, http.MethodPost, "/api/mobile/pair/create", map[string]any{
		"label":       "书房桌面核心",
		"ttl_minutes": 15,
	})
	if qrCode != http.StatusOK {
		t.Fatalf("签发配对二维码失败: code=%d body=%s", qrCode, string(qrRaw))
	}
	var qrRes struct {
		PairURI string `json:"pair_uri"`
		DavURL  string `json:"dav_url"`
	}
	_ = json.Unmarshal(qrRaw, &qrRes)
	if !strings.HasPrefix(qrRes.PairURI, "rockpan://pair?") || qrRes.DavURL != lanDTO.BaseURL+"/" {
		t.Fatalf("配对码未自动对齐当前局域网地址: %+v (lan=%s)", qrRes, lanDTO.BaseURL)
	}

	// 5. 启动「客户端/手机端」核心，导入配对码并验证自动经 WebDav 驱动挂入 /peer-<id>。
	stB, err := store.Open(ctx, filepath.Join(tmp, "mobile.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer stB.Close()

	memSealerB, _ := vault.NewMemorySealer()
	vlB := vault.New(memSealerB)
	envB, _ := vlB.InitNew("")
	_ = stB.SaveVaultMeta(ctx, store.VaultMeta{
		HasMasterPwd: envB.HasMasterPwd,
		WrappedDEK:   envB.WrappedDEK,
		Nonce:        envB.Nonce,
		Salt:         envB.Salt,
	})
	mgrB, err := driver.NewManager(driver.ManagerConfig{
		DataDir: filepath.Join(tmp, "dataB"),
		TempDir: filepath.Join(tmp, "tmpB"),
		Store:   stB,
		Vault:   vlB,
	})
	if err != nil {
		t.Fatal(err)
	}
	vfsB := vfs.New(vfs.Config{StagingDir: filepath.Join(tmp, "stageB")})
	apiSrvB, err := NewServer(Config{
		ListenAddr: "127.0.0.1:0",
		Store:      stB,
		Vault:      vlB,
		DriverMgr:  mgrB,
		VFS:        vfsB,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := apiSrvB.Start(); err != nil {
		t.Fatal(err)
	}
	defer apiSrvB.Close(ctx)

	impCode, impRaw := doJSON(apiSrvB, http.MethodPost, "/api/mobile/pair/import", map[string]any{
		"qr_text": qrRes.PairURI,
	})
	if impCode != http.StatusOK {
		t.Fatalf("导入配对二维码失败: code=%d body=%s", impCode, string(impRaw))
	}
	var impRes struct {
		Peer PairedPeerDTO `json:"peer"`
	}
	_ = json.Unmarshal(impRaw, &impRes)
	if !impRes.Peer.Mounted || !impRes.Peer.ReadOnly || !strings.HasPrefix(impRes.Peer.VFSPath, "/peer-") {
		t.Fatalf("配对导入后未自动挂载至 VFS /peer-<id>: %+v", impRes.Peer)
	}

	// 6. 通过 /api/vfs/ls 与底层 VFS 读取对端文件及 SOURCE-CODE.txt，并验证只读拦截。
	lsCode, lsRaw := doJSON(apiSrvB, http.MethodGet, "/api/vfs/ls?path="+url.QueryEscape(impRes.Peer.VFSPath), nil)
	if lsCode != http.StatusOK || !strings.Contains(string(lsRaw), "cloud") || !strings.Contains(string(lsRaw), "SOURCE-CODE.txt") {
		t.Fatalf("配对节点 /api/vfs/ls 目录内容异常: code=%d body=%s", lsCode, string(lsRaw))
	}
	lk, _, err := vfsB.ResolveLink(ctx, impRes.Peer.VFSPath+"/cloud/note.md", nil)
	if err != nil {
		t.Fatalf("读取对端配对文件 ResolveLink 失败: %v", err)
	}
	rc, err := lk.OpenRange(ctx, 0, -1)
	if err != nil {
		t.Fatalf("读取对端配对文件 OpenRange 失败: %v", err)
	}
	gotNote, _ := io.ReadAll(rc)
	_ = rc.Close()
	if string(gotNote) != noteContent {
		t.Fatalf("通过 VFS /peer-<id> 读取内容不符: got=%q want=%q", string(gotNote), noteContent)
	}
	if _, wErr := vfsB.OpenWrite(ctx, impRes.Peer.VFSPath+"/cloud/blocked.txt"); wErr == nil {
		t.Fatalf("默认只读配对节点应拒绝写入操作")
	}

	// 7. 模拟进程重启恢复：使用同一 SQLite 与 Vault 初始化新 VFS + Server，调用 RestorePairedPeerMounts 自动重挂。
	vfsB2 := vfs.New(vfs.Config{StagingDir: filepath.Join(tmp, "stageB2")})
	mgrB2, err := driver.NewManager(driver.ManagerConfig{
		DataDir: filepath.Join(tmp, "dataB2"),
		TempDir: filepath.Join(tmp, "tmpB2"),
		Store:   stB,
		Vault:   vlB,
	})
	if err != nil {
		t.Fatal(err)
	}
	apiSrvB2, err := NewServer(Config{
		ListenAddr: "127.0.0.1:0",
		Store:      stB,
		Vault:      vlB,
		DriverMgr:  mgrB2,
		VFS:        vfsB2,
	})
	if err != nil {
		t.Fatal(err)
	}
	apiSrvB2.RestorePairedPeerMounts(ctx)
	if mountsB2 := vfsB2.ListMounts(); len(mountsB2) != 1 || mountsB2[0].Mount.VFSPath != impRes.Peer.VFSPath {
		t.Fatalf("重启恢复配对节点 VFS 挂载失败: %+v", mountsB2)
	}
	_ = mgrB2.CloseAccount(ctx, impRes.Peer.ID)

	// 8. 删除配对节点同步卸载 VFS，并关闭桌面端局域网网关。
	delCode, _ := doJSON(apiSrvB, http.MethodDelete, "/api/mobile/pair/peers/"+impRes.Peer.ID, nil)
	if delCode != http.StatusOK {
		t.Fatalf("删除配对节点失败: code=%d", delCode)
	}
	if remaining := vfsB.ListMounts(); len(remaining) != 0 {
		t.Fatalf("删除配对节点后应从 VFS 卸载，残留=%+v", remaining)
	}

	offCode, offRaw := doJSON(apiSrvA, http.MethodPost, "/api/gateway/lan", map[string]any{"enabled": false})
	if offCode != http.StatusOK {
		t.Fatalf("关闭局域网共享失败: code=%d body=%s", offCode, string(offRaw))
	}
	var offDTO LANGatewayStatusDTO
	_ = json.Unmarshal(offRaw, &offDTO)
	if offDTO.Active || offDTO.Enabled {
		t.Fatalf("关闭后局域网状态应为 false: %+v", offDTO)
	}
}

func TestVaultLockedModeUnlockAndMasterPasswordLifecycle(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	st, err := store.Open(ctx, filepath.Join(tmp, "vault-lock.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })

	sealer, err := vault.NewMemorySealer()
	if err != nil {
		t.Fatal(err)
	}

	// 1. 初始无主密码建库，存一条加密账号凭据，再开启主密码 "PassPhase1!"。
	v1 := vault.New(sealer)
	env0, err := v1.InitNew("")
	if err != nil {
		t.Fatal(err)
	}
	_ = st.SaveVaultMeta(ctx, store.VaultMeta{
		HasMasterPwd: env0.HasMasterPwd,
		WrappedDEK:   env0.WrappedDEK,
		Nonce:        env0.Nonce,
		Salt:         env0.Salt,
	})
	credSecret := `{"refresh_token":"stay_valid_after_rekey_777"}`
	cBlob, cNonce, err := v1.SealCredential("acc-rekey", []byte(credSecret))
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SaveAccountWithCredential(ctx, store.Account{
		ID:     "acc-rekey",
		Driver: "BaiduNetdisk",
		Label:  "主密码跨重封装测试盘",
		Status: "ok",
	}, store.Credential{
		AccountID: "acc-rekey",
		Cipher:    cBlob,
		Nonce:     cNonce,
	}); err != nil {
		t.Fatal(err)
	}

	env1, err := v1.ChangeMasterPassword(env0, "", "PassPhase1!")
	if err != nil {
		t.Fatal(err)
	}
	_ = st.SaveVaultMeta(ctx, store.VaultMeta{
		HasMasterPwd: env1.HasMasterPwd,
		WrappedDEK:   env1.WrappedDEK,
		Nonce:        env1.Nonce,
		Salt:         env1.Salt,
	})

	// 2. 模拟桌面端重启：构造未解锁的新 Vault（Locked Mode）挂上 Server。
	v2 := vault.New(sealer)
	vfsInst := vfs.New(vfs.Config{StagingDir: filepath.Join(tmp, "stage")})
	staticFS := fstest.MapFS{
		"index.html": {Data: []byte("<!doctype html><title>RockPan</title>")},
	}

	var unlockedCalls atomic.Int32
	srv, err := NewServer(Config{
		ListenAddr: "127.0.0.1:0",
		Store:      st,
		Vault:      v2,
		VFS:        vfsInst,
		StaticFS:   staticFS,
		OnVaultUnlocked: func(_ context.Context) {
			unlockedCalls.Add(1)
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Close(ctx) })

	cli := &http.Client{}
	doJSON := func(method, path string, body any) (int, []byte) {
		var rdr io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			rdr = bytes.NewReader(b)
		}
		req, _ := http.NewRequest(method, srv.BaseURL()+path, rdr)
		req.Header.Set("Authorization", "Bearer "+srv.AuthKey())
		req.Header.Set("X-RockPan-Client", "webview")
		req.Header.Set("Origin", srv.BaseURL())
		resp, reqErr := cli.Do(req)
		if reqErr != nil {
			t.Fatal(reqErr)
		}
		raw, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		return resp.StatusCode, raw
	}

	// 锁定态下静态首页、/api/vault/status 必须正常可访；敏感接口统一返回 423 Locked。
	uiReq, _ := http.NewRequest(http.MethodGet, srv.BaseURL()+"/", nil)
	uiReq.Header.Set("Authorization", "Bearer "+srv.AuthKey())
	uiResp, err := cli.Do(uiReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = uiResp.Body.Close()
	if uiResp.StatusCode != http.StatusOK {
		t.Fatalf("锁定态下前端静态页期望 200，实际=%d", uiResp.StatusCode)
	}

	stCode, stRaw := doJSON(http.MethodGet, "/api/vault/status", nil)
	if stCode != http.StatusOK {
		t.Fatalf("GET /api/vault/status 期望 200，实际=%d body=%s", stCode, string(stRaw))
	}
	var stDTO VaultStatusDTO
	_ = json.Unmarshal(stRaw, &stDTO)
	if !stDTO.Initialized || !stDTO.HasMasterPassword || !stDTO.Locked || stDTO.Unlocked {
		t.Fatalf("锁定态状态响应异常: %+v", stDTO)
	}

	for _, lockedPath := range []string{"/api/accounts", "/api/mounts", "/api/probes/summary"} {
		c, raw := doJSON(http.MethodGet, lockedPath, nil)
		if c != http.StatusLocked {
			t.Fatalf("锁定态访问 %s 期望 423 Locked，实际=%d body=%s", lockedPath, c, string(raw))
		}
	}

	// 3. 错密码解锁返回 403，回调不得触发，依然维持 423。
	badCode, _ := doJSON(http.MethodPost, "/api/vault/unlock", map[string]any{"password": "WrongPassword!"})
	if badCode != http.StatusForbidden {
		t.Fatalf("错误主密码解锁期望 403，实际=%d", badCode)
	}
	if unlockedCalls.Load() != 0 {
		t.Fatalf("错密码时不得触发 OnVaultUnlocked")
	}

	// 4. 正确密码解锁返回 200、触发恢复回调、放行 /api/accounts。
	okCode, okRaw := doJSON(http.MethodPost, "/api/vault/unlock", map[string]any{"password": "PassPhase1!"})
	if okCode != http.StatusOK {
		t.Fatalf("正确密码解锁失败: code=%d body=%s", okCode, string(okRaw))
	}
	if unlockedCalls.Load() != 1 {
		t.Fatalf("解锁成功期望触发 1 次 OnVaultUnlocked，实际=%d", unlockedCalls.Load())
	}
	accCode, _ := doJSON(http.MethodGet, "/api/accounts", nil)
	if accCode != http.StatusOK {
		t.Fatalf("解锁后访问 /api/accounts 期望 200，实际=%d", accCode)
	}

	// 5. 修改主密码：旧密码校验失败 403；旧密码正确则 O(1) 重封装为 "PassPhase2!"。
	badChgCode, _ := doJSON(http.MethodPost, "/api/vault/master-password", map[string]any{
		"action":           "change",
		"current_password": "NotOldPassword!",
		"new_password":     "PassPhase2!",
	})
	if badChgCode != http.StatusForbidden {
		t.Fatalf("错误旧密码改密期望 403，实际=%d", badChgCode)
	}
	chgCode, chgRaw := doJSON(http.MethodPost, "/api/vault/master-password", map[string]any{
		"action":           "change",
		"current_password": "PassPhase1!",
		"new_password":     "PassPhase2!",
	})
	if chgCode != http.StatusOK {
		t.Fatalf("修改主密码失败: code=%d body=%s", chgCode, string(chgRaw))
	}

	// 6. 主动锁定并验证旧密码失效、新密码解封、原账号密文仍可无损解密。
	lockCode, _ := doJSON(http.MethodPost, "/api/vault/lock", nil)
	if lockCode != http.StatusOK {
		t.Fatalf("手动锁定失败: code=%d", lockCode)
	}
	if codeAfterLock, _ := doJSON(http.MethodGet, "/api/accounts", nil); codeAfterLock != http.StatusLocked {
		t.Fatalf("手动锁定后 /api/accounts 期望 423，实际=%d", codeAfterLock)
	}
	if oldUnlock, _ := doJSON(http.MethodPost, "/api/vault/unlock", map[string]any{"password": "PassPhase1!"}); oldUnlock != http.StatusForbidden {
		t.Fatalf("改密后旧密码应失效(403)，实际=%d", oldUnlock)
	}
	if newUnlock, _ := doJSON(http.MethodPost, "/api/vault/unlock", map[string]any{"password": "PassPhase2!"}); newUnlock != http.StatusOK {
		t.Fatalf("改密后新密码解锁失败: code=%d", newUnlock)
	}

	credRow, err := st.GetCredential(ctx, "acc-rekey")
	if err != nil {
		t.Fatal(err)
	}
	opened, err := v2.OpenCredential("acc-rekey", credRow.Cipher, credRow.Nonce)
	if err != nil || string(opened) != credSecret {
		t.Fatalf("O(1) 改密重封装后原账号凭据解密失败: err=%v got=%q", err, string(opened))
	}

	// 7. 关闭主密码后验证新建 Vault 空口令可直接解锁。
	disCode, disRaw := doJSON(http.MethodPost, "/api/vault/master-password", map[string]any{
		"action":           "disable",
		"current_password": "PassPhase2!",
	})
	if disCode != http.StatusOK {
		t.Fatalf("关闭主密码失败: code=%d body=%s", disCode, string(disRaw))
	}
	var disDTO VaultStatusDTO
	_ = json.Unmarshal(disRaw, &disDTO)
	if disDTO.HasMasterPassword {
		t.Fatalf("关闭主密码后 has_master_password 应为 false: %+v", disDTO)
	}

	vmFinal, err := st.GetVaultMeta(ctx)
	if err != nil {
		t.Fatal(err)
	}
	v3 := vault.New(sealer)
	if err := v3.Unlock(vault.Envelope{
		HasMasterPwd: vmFinal.HasMasterPwd,
		WrappedDEK:   vmFinal.WrappedDEK,
		Nonce:        vmFinal.Nonce,
		Salt:         vmFinal.Salt,
	}, ""); err != nil {
		t.Fatalf("关闭主密码后无口令解锁应成功: %v", err)
	}
}

func TestProbesSummaryAndRunEndpoints(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	st, err := store.Open(ctx, filepath.Join(tmp, "probes-api.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })

	sealer, _ := vault.NewMemorySealer()
	v := vault.New(sealer)
	env, _ := v.InitNew("")
	_ = st.SaveVaultMeta(ctx, store.VaultMeta{
		HasMasterPwd: env.HasMasterPwd,
		WrappedDEK:   env.WrappedDEK,
		Nonce:        env.Nonce,
		Salt:         env.Salt,
	})

	cBlob, cNonce, _ := v.SealCredential("acc-probe-1", []byte(`{"cookie":"mock"}`))
	_ = st.SaveAccountWithCredential(ctx, store.Account{
		ID:            "acc-probe-1",
		Driver:        "Quark",
		Label:         "探针测试夸克",
		PrimaryDriver: "Quark",
		Status:        "ok",
	}, store.Credential{
		AccountID: "acc-probe-1",
		Cipher:    cBlob,
		Nonce:     cNonce,
	})

	var failMode atomic.Bool
	failMode.Store(true)

	srv, err := NewServer(Config{
		ListenAddr: "127.0.0.1:0",
		Store:      st,
		Vault:      v,
	})
	if err != nil {
		t.Fatal(err)
	}
	sched := driver.NewProbeScheduler(driver.ProbeSchedulerConfig{
		Store:          st,
		Vault:          v,
		DisableStagger: true,
		ProbeFunc: func(_ context.Context, _ store.Account) (bool, error) {
			if failMode.Load() {
				return false, errs.Wrap(errs.ErrNeedRelogin, "Quark", "list", nil)
			}
			return false, nil
		},
		OnAccountEvent: srv.HandleProbeEvent,
	})
	srv.SetProbeScheduler(sched)
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Close(ctx) })

	cli := &http.Client{}
	doJSON := func(method, path string, body any) (int, []byte) {
		var rdr io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			rdr = bytes.NewReader(b)
		}
		req, _ := http.NewRequest(method, srv.BaseURL()+path, rdr)
		req.Header.Set("Authorization", "Bearer "+srv.AuthKey())
		req.Header.Set("X-RockPan-Client", "webview")
		req.Header.Set("Origin", srv.BaseURL())
		resp, reqErr := cli.Do(req)
		if reqErr != nil {
			t.Fatal(reqErr)
		}
		raw, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		return resp.StatusCode, raw
	}

	// 连续手动巡检 3 次失败后，摘要必须出现 1 条告警（need_relogin）及 3 条人话建议。
	for i := 0; i < 3; i++ {
		code, raw := doJSON(http.MethodPost, "/api/probes/run", map[string]any{})
		if code != http.StatusOK {
			t.Fatalf("POST /api/probes/run 第 %d 次失败: code=%d body=%s", i+1, code, string(raw))
		}
	}

	sumCode, sumRaw := doJSON(http.MethodGet, "/api/probes/summary", nil)
	if sumCode != http.StatusOK {
		t.Fatalf("GET /api/probes/summary 失败: code=%d body=%s", sumCode, string(sumRaw))
	}
	var sumDTO ProbesSummaryDTO
	_ = json.Unmarshal(sumRaw, &sumDTO)
	if sumDTO.AlertCount != 1 || sumDTO.NeedReloginCount != 1 || len(sumDTO.Alerts) != 1 || len(sumDTO.Alerts[0].Advice.Reasons) != 3 {
		t.Fatalf("探针连续 3 次失败后摘要未命中告警: %+v", sumDTO)
	}
	logs, lErr := st.ListRecentProbes(ctx, "acc-probe-1", 10)
	if lErr != nil || len(logs) != 3 || logs[0].OK {
		t.Fatalf("probe_log 期望落库 3 条失败记录: len=%d err=%v logs=%+v", len(logs), lErr, logs)
	}

	// 账号列表同步变更为 need_relogin。
	_, accRaw := doJSON(http.MethodGet, "/api/accounts", nil)
	if !strings.Contains(string(accRaw), `"need_relogin"`) {
		t.Fatalf("期望账号列表状态变为 need_relogin: %s", string(accRaw))
	}

	// 恢复成功后再次单账号巡检：告警清零，账号状态回到 ok。
	failMode.Store(false)
	recCode, recRaw := doJSON(http.MethodPost, "/api/probes/run", map[string]any{"account_id": "acc-probe-1"})
	if recCode != http.StatusOK {
		t.Fatalf("恢复后单账号巡检失败: code=%d body=%s", recCode, string(recRaw))
	}
	var recDTO ProbesSummaryDTO
	_ = json.Unmarshal(recRaw, &recDTO)
	if recDTO.AlertCount != 0 || recDTO.NeedReloginCount != 0 || len(recDTO.Items) != 1 || recDTO.Items[0].AccountStatus != "ok" {
		t.Fatalf("恢复后探针告警未清零: %+v", recDTO)
	}
}

func TestXferSpeedTierAPIAndVFSLightMaintenance(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()

	st, err := store.Open(ctx, filepath.Join(tmp, "s503-api.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })

	sealer, _ := vault.NewMemorySealer()
	vl := vault.New(sealer)
	env, _ := vl.InitNew("")
	_ = st.SaveVaultMeta(ctx, store.VaultMeta{
		HasMasterPwd: env.HasMasterPwd,
		WrappedDEK:   env.WrappedDEK,
		Nonce:        env.Nonce,
		Salt:         env.Salt,
	})

	v := vfs.New(vfs.Config{StagingDir: filepath.Join(tmp, "stage")})
	drvA := fakedriver.New("acc-a", "139Yun", nil)
	drvB := fakedriver.New("acc-b", "WoPan", nil)
	payload := bytes.Repeat([]byte("RockPan-Cross-Drive-Stream-Copy-0123456789!"), 4096)
	if err := drvA.Put(ctx, "/", "report.bin", bytes.NewReader(payload), int64(len(payload)), time.Now()); err != nil {
		t.Fatal(err)
	}

	if err := v.Mount(store.Mount{ID: "mnt-a", AccountID: "acc-a", VFSPath: "/driveA", Profile: vfs.ProfileDocs}, drvA); err != nil {
		t.Fatal(err)
	}
	if err := v.Mount(store.Mount{ID: "mnt-b", AccountID: "acc-b", VFSPath: "/driveB", Profile: vfs.ProfileStream}, drvB); err != nil {
		t.Fatal(err)
	}

	eng := xfer.NewEngine(xfer.Config{Store: st, VFS: v, MaxConcurrent: 4})
	if err := eng.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(eng.Close)

	srv, err := NewServer(Config{
		ListenAddr: "127.0.0.1:0",
		Store:      st,
		Vault:      vl,
		VFS:        v,
		Xfer:       eng,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Close(ctx) })

	cli := &http.Client{Timeout: 10 * time.Second}
	doJSON := func(method, path string, body any) (int, []byte) {
		var rdr io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			rdr = bytes.NewReader(b)
		}
		req, _ := http.NewRequest(method, srv.BaseURL()+path, rdr)
		req.Header.Set("Authorization", "Bearer "+srv.AuthKey())
		req.Header.Set("X-RockPan-Client", "webview")
		req.Header.Set("Origin", srv.BaseURL())
		resp, reqErr := cli.Do(req)
		if reqErr != nil {
			t.Fatal(reqErr)
		}
		raw, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		return resp.StatusCode, raw
	}

	// 1. 速度倍率查询、非法档位拦截、切换 turbo/eco 持久化校验。
	gCode, gRaw := doJSON(http.MethodGet, "/api/xfer/speed-tier", nil)
	if gCode != http.StatusOK || !strings.Contains(string(gRaw), `"tier":"normal"`) {
		t.Fatalf("默认速度倍率应为 normal: code=%d body=%s", gCode, string(gRaw))
	}
	if badCode, _ := doJSON(http.MethodPost, "/api/xfer/speed-tier", map[string]any{"tier": "ultra"}); badCode != http.StatusBadRequest {
		t.Fatalf("非法速度倍率期望 400，实际=%d", badCode)
	}
	tCode, tRaw := doJSON(http.MethodPost, "/api/xfer/speed-tier", map[string]any{"tier": "turbo"})
	if tCode != http.StatusOK || !strings.Contains(string(tRaw), `"tier":"turbo"`) {
		t.Fatalf("切换 turbo 倍率失败: code=%d body=%s", tCode, string(tRaw))
	}
	if savedPref, pErr := st.GetPref(ctx, xfer.PrefXferSpeedTier); pErr != nil || savedPref != xfer.SpeedTierTurbo {
		t.Fatalf("速度倍率未持久化至 pref: err=%v val=%q", pErr, savedPref)
	}
	if eCode, _ := doJSON(http.MethodPost, "/api/xfer/speed-tier", map[string]any{"tier": "eco"}); eCode != http.StatusOK {
		t.Fatalf("切换 eco 倍率失败: code=%d", eCode)
	}

	// 2. 新建目录、重命名与冲突拦截、同盘移动与跨盘移动拒绝。
	if c, r := doJSON(http.MethodPost, "/api/vfs/mkdir", map[string]any{"parent_path": "/driveA", "name": "Projects"}); c != http.StatusOK {
		t.Fatalf("mkdir 失败: code=%d body=%s", c, string(r))
	}
	if c, r := doJSON(http.MethodPost, "/api/vfs/mkdir", map[string]any{"parent_path": "/driveB", "name": "Mirror"}); c != http.StatusOK {
		t.Fatalf("driveB mkdir 失败: code=%d body=%s", c, string(r))
	}
	if c, r := doJSON(http.MethodPost, "/api/vfs/rename", map[string]any{"path": "/driveA/report.bin", "new_name": "q4_report.bin"}); c != http.StatusOK {
		t.Fatalf("rename 失败: code=%d body=%s", c, string(r))
	}
	if c, r := doJSON(http.MethodPost, "/api/vfs/move", map[string]any{"src_path": "/driveA/q4_report.bin", "dst_dir": "/driveA/Projects"}); c != http.StatusOK {
		t.Fatalf("同盘 move 失败: code=%d body=%s", c, string(r))
	}
	if c, _ := doJSON(http.MethodPost, "/api/vfs/move", map[string]any{"src_path": "/driveA/Projects/q4_report.bin", "dst_dir": "/driveB/Mirror"}); c != http.StatusBadRequest {
		t.Fatalf("跨挂载移动应返回 400，实际=%d", c)
	}

	// 3. 跨盘流式复制：/driveA/Projects/q4_report.bin -> /driveB/Mirror/q4_report.bin，校验源文件仍在且目标字节完全一致。
	cpCode, cpRaw := doJSON(http.MethodPost, "/api/vfs/copy", map[string]any{
		"src_path": "/driveA/Projects/q4_report.bin",
		"dst_dir":  "/driveB/Mirror",
	})
	if cpCode != http.StatusOK {
		t.Fatalf("跨盘流式复制失败: code=%d body=%s", cpCode, string(cpRaw))
	}
	if _, err := v.Stat(ctx, "/driveA/Projects/q4_report.bin"); err != nil {
		t.Fatalf("复制后源文件应保持完整存在: %v", err)
	}
	lkB, _, err := v.ResolveLink(ctx, "/driveB/Mirror/q4_report.bin", nil)
	if err != nil {
		t.Fatalf("读取跨盘复制目标文件链接失败: %v", err)
	}
	rcB, err := lkB.OpenRange(ctx, 0, -1)
	if err != nil {
		t.Fatalf("读取跨盘复制目标流失败: %v", err)
	}
	gotCopyBytes, _ := io.ReadAll(rcB)
	_ = rcB.Close()
	if !bytes.Equal(gotCopyBytes, payload) {
		t.Fatalf("跨盘流式复制字节校验不一致: got=%d want=%d", len(gotCopyBytes), len(payload))
	}

	// 同名重命名碰撞校验 409。
	if c, _ := doJSON(http.MethodPost, "/api/vfs/mkdir", map[string]any{"parent_path": "/driveA", "name": "OtherDir"}); c != http.StatusOK {
		t.Fatal("创建 OtherDir 失败")
	}
	if c, _ := doJSON(http.MethodPost, "/api/vfs/rename", map[string]any{"path": "/driveA/OtherDir", "new_name": "Projects"}); c != http.StatusConflict {
		t.Fatalf("重命名冲突期望 409 Conflict，实际=%d", c)
	}

	// 4. 云端删除双门控保护：默认关闭返回 403 -> 开启开关后错名返回 400 -> 准确输入名称执行删除并写审计日志。
	if c, _ := doJSON(http.MethodPost, "/api/vfs/delete", map[string]any{
		"path":         "/driveB/Mirror/q4_report.bin",
		"confirm_name": "q4_report.bin",
	}); c != http.StatusForbidden {
		t.Fatalf("默认未开启云端删除开关时期望 403，实际=%d", c)
	}
	if c, r := doJSON(http.MethodPost, "/api/vfs/settings", map[string]any{"allow_delete": true}); c != http.StatusOK {
		t.Fatalf("开启云端删除开关失败: code=%d body=%s", c, string(r))
	}
	if c, _ := doJSON(http.MethodPost, "/api/vfs/delete", map[string]any{
		"path":         "/driveB/Mirror/q4_report.bin",
		"confirm_name": "wrong_name.bin",
	}); c != http.StatusBadRequest {
		t.Fatalf("确认名称不匹配期望 400，实际=%d", c)
	}
	if c, r := doJSON(http.MethodPost, "/api/vfs/delete", map[string]any{
		"path":         "/driveB/Mirror/q4_report.bin",
		"confirm_name": "q4_report.bin",
	}); c != http.StatusOK {
		t.Fatalf("名称校验通过后删除失败: code=%d body=%s", c, string(r))
	}
	if _, err := v.Stat(ctx, "/driveB/Mirror/q4_report.bin"); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("删除后目标文件应不存在，实际 err=%v", err)
	}

	// 校验诊断审计环记录了 vfs_delete 与 confirm_name_verified。
	diagLines := strings.Join(srv.diagLogs.Snapshot(), "\n")
	if !strings.Contains(diagLines, "vfs_delete") || !strings.Contains(diagLines, "confirm_name_verified") {
		t.Fatalf("诊断审计日志未记录云端删除事件: %s", diagLines)
	}
}

func TestS601AuthCapabilitiesAndProxyDetectEndpoints(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	st, err := store.Open(ctx, filepath.Join(tmp, "s601-caps.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })

	sealer, _ := vault.NewMemorySealer()
	v := vault.New(sealer)
	env, _ := v.InitNew("")
	_ = st.SaveVaultMeta(ctx, store.VaultMeta{
		HasMasterPwd: env.HasMasterPwd,
		WrappedDEK:   env.WrappedDEK,
		Nonce:        env.Nonce,
		Salt:         env.Salt,
	})

	proxyMock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer proxyMock.Close()
	t.Setenv("HTTPS_PROXY", proxyMock.URL)
	t.Setenv("HTTP_PROXY", "")
	t.Setenv("ALL_PROXY", "")

	srv, err := NewServer(Config{
		ListenAddr: "127.0.0.1:0",
		Store:      st,
		Vault:      v,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Close(context.Background()) })

	cli := &http.Client{}
	getAPI := func(path string) (int, []byte) {
		t.Helper()
		req, _ := http.NewRequest(http.MethodGet, srv.BaseURL()+path, nil)
		req.Header.Set("Authorization", "Bearer "+srv.AuthKey())
		req.Header.Set("X-RockPan-Client", "webview")
		resp, err := cli.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		return resp.StatusCode, b
	}

	// 1. 未注入态 /api/auth/capabilities 返回 manual 能力，0 secret。
	restoreEmpty := auth.SetOAuthDefaultsForTest(auth.OAuthDefaults{})
	code1, body1 := getAPI("/api/auth/capabilities")
	restoreEmpty()
	if code1 != http.StatusOK {
		t.Fatalf("未注入态 GET /api/auth/capabilities 失败: %d %s", code1, string(body1))
	}
	var capEmpty auth.AuthCapabilities
	_ = json.Unmarshal(body1, &capEmpty)
	if capEmpty.PrivateOAuthInjected || capEmpty.Baidu.Mode != "manual" || capEmpty.Google.Mode != "manual" {
		t.Fatalf("未注入态能力返回异常: %+v", capEmpty)
	}

	// 2. 注入态 /api/auth/capabilities 仅返回布尔可用性与遮罩标签，0 字节 secret 与完整 ID。
	bdID := "API_TEST_BD_CLIENT_ID_112233"
	bdSec := "API_TEST_BD_SECRET_DO_NOT_LEAK_9988"
	gdID := "API_TEST_GD_CLIENT_ID_445566"
	gdSec := "API_TEST_GD_SECRET_DO_NOT_LEAK_7766"
	restoreInj := auth.SetOAuthDefaultsForTest(auth.OAuthDefaults{
		Baidu:  auth.OAuthAppConfig{ClientID: bdID, ClientSecret: bdSec},
		Google: auth.OAuthAppConfig{ClientID: gdID, ClientSecret: gdSec},
	})
	code2, body2 := getAPI("/api/auth/capabilities")
	restoreInj()
	if code2 != http.StatusOK {
		t.Fatalf("注入态 GET /api/auth/capabilities 失败: %d %s", code2, string(body2))
	}
	for _, sensitive := range []string{bdSec, gdSec, bdID, gdID} {
		if strings.Contains(string(body2), sensitive) {
			t.Fatalf("严重违规：/api/auth/capabilities 泄漏敏感串 %q: %s", sensitive, string(body2))
		}
	}
	var capInj auth.AuthCapabilities
	_ = json.Unmarshal(body2, &capInj)
	if !capInj.PrivateOAuthInjected || capInj.Baidu.RecommendedChannel != "device_qr" || capInj.Google.RecommendedChannel != "local_oauth" {
		t.Fatalf("注入态能力摘要异常: %+v", capInj)
	}

	// 3. GET /api/proxy/detect 在 <300ms 内识别本地代理。
	t0 := time.Now()
	pCode, pBody := getAPI("/api/proxy/detect")
	if pCode != http.StatusOK || time.Since(t0) >= 300*time.Millisecond {
		t.Fatalf("GET /api/proxy/detect 异常或超时: code=%d dur=%v body=%s", pCode, time.Since(t0), string(pBody))
	}
	var pRes auth.ProxyDetectResult
	_ = json.Unmarshal(pBody, &pRes)
	if !pRes.Found || pRes.Recommended != proxyMock.URL {
		t.Fatalf("未正确探测到环境代理 %s: %+v", proxyMock.URL, pRes)
	}
}

func TestS601BaiduPrivateOAuthAutoDeviceQRAndFallback(t *testing.T) {
	baidu.Register()
	ctx := context.Background()
	tmp := t.TempDir()
	st, err := store.Open(ctx, filepath.Join(tmp, "s601-baidu.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })

	sealer, _ := vault.NewMemorySealer()
	v := vault.New(sealer)
	env, _ := v.InitNew("")
	_ = st.SaveVaultMeta(ctx, store.VaultMeta{
		HasMasterPwd: env.HasMasterPwd,
		WrappedDEK:   env.WrappedDEK,
		Nonce:        env.Nonce,
		Salt:         env.Salt,
	})

	bdID := "BD_PRIV_CID_2026"
	bdSec := "BD_PRIV_SECRET_NEVER_IN_HTTP_123456"
	var pollHits atomic.Int32
	bdMock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/device/code":
			if r.URL.Query().Get("client_id") != bdID {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"error":"invalid_client"}`))
				return
			}
			_, _ = w.Write([]byte(`{"device_code":"dev_code_99","user_code":"ABCD-1234","verification_url":"https://openapi.baidu.com/device","interval":2}`))
		case "/token":
			if pollHits.Add(1) == 1 {
				_, _ = w.Write([]byte(`{"error":"authorization_pending"}`))
				return
			}
			_, _ = w.Write([]byte(`{"access_token":"bd_priv_at_ok","refresh_token":"bd_priv_rt_secret_xyz"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer bdMock.Close()

	srv, err := NewServer(Config{
		ListenAddr:          "127.0.0.1:0",
		Store:               st,
		Vault:               v,
		BaiduDeviceEndpoint: bdMock.URL + "/device/code",
		BaiduTokenEndpoint:  bdMock.URL + "/token",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Close(context.Background()) })

	cli := &http.Client{}
	callAPI := func(method, path, body string) (int, []byte) {
		t.Helper()
		var rdr io.Reader
		if body != "" {
			rdr = strings.NewReader(body)
		}
		req, _ := http.NewRequest(method, srv.BaseURL()+path, rdr)
		req.Header.Set("Authorization", "Bearer "+srv.AuthKey())
		req.Header.Set("X-RockPan-Client", "webview")
		if method != http.MethodGet {
			req.Header.Set("Origin", srv.BaseURL())
		}
		resp, err := cli.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		return resp.StatusCode, b
	}

	// 1. 未注入态且显式要求 OAuth 设备码模式时，平滑降级返回 400 引导信息。
	restoreEmpty := auth.SetOAuthDefaultsForTest(auth.OAuthDefaults{})
	fallCode, _ := callAPI(http.MethodPost, "/api/scan-login/start", `{"driver":"BaiduNetdisk","mode":"device_qr","auto_mount":false}`)
	restoreEmpty()
	if fallCode != http.StatusBadRequest {
		t.Fatalf("未注入态显式 device_qr 扫码应平滑降级返回 400，实际=%d", fallCode)
	}

	// 2. 注入态下免填任何 client_id/client_secret 直接出设备扫码二维码。
	restoreInj := auth.SetOAuthDefaultsForTest(auth.OAuthDefaults{
		Baidu: auth.OAuthAppConfig{ClientID: bdID, ClientSecret: bdSec},
	})
	defer restoreInj()

	startCode, startBody := callAPI(http.MethodPost, "/api/scan-login/start", `{"driver":"BaiduNetdisk","auto_mount":false}`)
	if startCode != http.StatusOK {
		t.Fatalf("注入态百度自动设备扫码启动失败: %d %s", startCode, string(startBody))
	}
	for _, sensitive := range []string{bdSec, bdID} {
		if strings.Contains(string(startBody), sensitive) {
			t.Fatalf("扫码响应不可包含凭据 %q: %s", sensitive, string(startBody))
		}
	}
	var startResp struct {
		SessionID        string `json:"session_id"`
		Mode             string `json:"mode"`
		QRDataURL        string `json:"qr_data_url"`
		UsedPrivateOAuth bool   `json:"used_private_oauth"`
	}
	_ = json.Unmarshal(startBody, &startResp)
	if startResp.Mode != "native_qr" || !startResp.UsedPrivateOAuth || !strings.HasPrefix(startResp.QRDataURL, "data:image/png;base64,") {
		t.Fatalf("注入态百度扫码响应字段异常: %+v", startResp)
	}

	// 3. 首次轮询为 waiting，二次轮询确认并加密落盘。
	_, st1Body := callAPI(http.MethodGet, "/api/scan-login/"+startResp.SessionID+"/status", "")
	var st1 struct {
		State string `json:"state"`
	}
	_ = json.Unmarshal(st1Body, &st1)
	if st1.State != "waiting" {
		t.Fatalf("首次轮询期望 waiting，实际=%+v", st1)
	}

	_, st2Body := callAPI(http.MethodGet, "/api/scan-login/"+startResp.SessionID+"/status", "")
	var st2 struct {
		State     string `json:"state"`
		AccountID string `json:"account_id"`
	}
	_ = json.Unmarshal(st2Body, &st2)
	if st2.State != "confirmed" || st2.AccountID == "" {
		t.Fatalf("二次轮询期望 confirmed，实际=%+v", st2)
	}

	cred, err := st.GetCredential(ctx, st2.AccountID)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(cred.Cipher, []byte("bd_priv_rt_secret_xyz")) || bytes.Contains(cred.Cipher, []byte(bdSec)) {
		t.Fatalf("数据库密文不得包含明文凭据")
	}
	plain, err := v.OpenCredential(st2.AccountID, cred.Cipher, cred.Nonce)
	if err != nil {
		t.Fatal(err)
	}
	var add map[string]any
	_ = json.Unmarshal(plain, &add)
	if add["download_api"] != "official" || add["use_online_api"] != false || add["refresh_token"] != "bd_priv_rt_secret_xyz" {
		t.Fatalf("百度加密入库凭据校验失败: %v", add)
	}
}

func TestS601GooglePrivateOAuthAutoProxyLoopbackAndWorkerMode(t *testing.T) {
	gdrive.Register()
	ctx := context.Background()
	tmp := t.TempDir()
	st, err := store.Open(ctx, filepath.Join(tmp, "s601-gdrive.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })

	sealer, _ := vault.NewMemorySealer()
	v := vault.New(sealer)
	env, _ := v.InitNew("")
	_ = st.SaveVaultMeta(ctx, store.VaultMeta{
		HasMasterPwd: env.HasMasterPwd,
		WrappedDEK:   env.WrappedDEK,
		Nonce:        env.Nonce,
		Salt:         env.Salt,
	})

	gdID := "GD_PRIV_CID_2026"
	gdSec := "GD_PRIV_SECRET_NEVER_EXPOSE_456"

	var receivedVerifier string
	gTokenMock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		receivedVerifier = r.FormValue("code_verifier")
		w.Header().Set("Content-Type", "application/json")
		if r.FormValue("client_id") != gdID || r.FormValue("client_secret") != gdSec {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":"invalid_client"}`))
			return
		}
		_, _ = w.Write([]byte(`{"access_token":"gd_direct_at","refresh_token":"gd_direct_rt_secret_111"}`))
	}))
	defer gTokenMock.Close()

	// 本地模拟可用代理，并先测试无探测可用代理 + 未注入态。
	var capturedAuthURL string
	const fakeDetectedProxy = "http://127.0.0.1:7897"
	var detectFound atomic.Bool
	detectFound.Store(false)

	srv, err := NewServer(Config{
		ListenAddr:          "127.0.0.1:0",
		Store:               st,
		Vault:               v,
		GoogleTokenEndpoint: gTokenMock.URL,
		OAuthHTTPClient:     gTokenMock.Client(),
		OpenURLFn: func(u string) error {
			capturedAuthURL = u
			return nil
		},
		ProxyDetectFn: func(_ context.Context) auth.ProxyDetectResult {
			if !detectFound.Load() {
				return auth.ProxyDetectResult{Found: false}
			}
			return auth.ProxyDetectResult{
				Found:       true,
				Recommended: fakeDetectedProxy,
				LatencyMs:   3,
			}
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Close(context.Background()) })

	cli := &http.Client{}
	callAPI := func(method, path, body string) (int, []byte) {
		t.Helper()
		var rdr io.Reader
		if body != "" {
			rdr = strings.NewReader(body)
		}
		req, _ := http.NewRequest(method, srv.BaseURL()+path, rdr)
		req.Header.Set("Authorization", "Bearer "+srv.AuthKey())
		req.Header.Set("X-RockPan-Client", "webview")
		if method != http.MethodGet {
			req.Header.Set("Origin", srv.BaseURL())
		}
		resp, err := cli.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		return resp.StatusCode, b
	}

	// 1. 未探测到代理且未手动填代理时，平滑拒绝并返回 400 提示。
	restoreEmpty := auth.SetOAuthDefaultsForTest(auth.OAuthDefaults{})
	noProxyCode, _ := callAPI(http.MethodPost, "/api/oauth-link/start", `{"driver":"GoogleDrive","auto_mount":false}`)
	restoreEmpty()
	if noProxyCode != http.StatusBadRequest {
		t.Fatalf("无代理时 GoogleDrive 应返回 400，实际=%d", noProxyCode)
	}

	// 2. 开启代理探测 + 直连私有 OAuth 注入：免填代理与密钥，自动拉起回环监听并自动关窗。
	detectFound.Store(true)
	restoreDirect := auth.SetOAuthDefaultsForTest(auth.OAuthDefaults{
		Google: auth.OAuthAppConfig{ClientID: gdID, ClientSecret: gdSec},
	})
	startCode, startBody := callAPI(http.MethodPost, "/api/oauth-link/start", `{"driver":"GoogleDrive","auto_mount":false,"open_browser":true}`)
	restoreDirect()
	if startCode != http.StatusOK {
		t.Fatalf("注入态 Google 一键授权启动失败: %d %s", startCode, string(startBody))
	}
	if strings.Contains(string(startBody), gdSec) {
		t.Fatalf("响应不得包含明文 client_secret: %s", string(startBody))
	}
	var startData struct {
		SessionID         string `json:"session_id"`
		Mode              string `json:"mode"`
		RedirectURI       string `json:"redirect_uri"`
		ProxyURL          string `json:"proxy_url"`
		ProxyAutoDetected bool   `json:"proxy_auto_detected"`
		UsedPrivateOAuth  bool   `json:"used_private_oauth"`
	}
	_ = json.Unmarshal(startBody, &startData)
	if startData.Mode != "local_oauth" || !startData.ProxyAutoDetected || !startData.UsedPrivateOAuth || startData.ProxyURL != fakeDetectedProxy {
		t.Fatalf("Google 自动侦测代理+私有 OAuth 响应异常: %+v", startData)
	}
	parsedAuth, _ := url.Parse(capturedAuthURL)
	stateParam := parsedAuth.Query().Get("state")
	if parsedAuth.Query().Get("code_challenge") == "" || stateParam == "" {
		t.Fatalf("Google 授权链接缺少 PKCE challenge 或 state: %s", capturedAuthURL)
	}

	// 模拟浏览器完成授权后跳回本机回环回调端口。
	cbResp, err := cli.Get(startData.RedirectURI + "?code=gd_auth_code_777&state=" + url.QueryEscape(stateParam))
	if err != nil {
		t.Fatal(err)
	}
	cbBytes, _ := io.ReadAll(cbResp.Body)
	_ = cbResp.Body.Close()
	if cbResp.StatusCode != http.StatusOK || !strings.Contains(cbResp.Header.Get("Content-Type"), "text/html") || !strings.Contains(string(cbBytes), "window.close()") {
		t.Fatalf("回环回调页面应自动返回关窗 HTML: status=%d ct=%s body=%s", cbResp.StatusCode, cbResp.Header.Get("Content-Type"), string(cbBytes))
	}
	if strings.Contains(string(cbBytes), gdSec) || receivedVerifier == "" {
		t.Fatalf("回调页面不得泄密且必须携带 PKCE verifier: verifier=%q", receivedVerifier)
	}

	_, stBody := callAPI(http.MethodGet, "/api/oauth-link/"+startData.SessionID+"/status", "")
	var stData struct {
		State     string `json:"state"`
		AccountID string `json:"account_id"`
	}
	_ = json.Unmarshal(stBody, &stData)
	if stData.State != "confirmed" || stData.AccountID == "" {
		t.Fatalf("Google 回环授权状态应为 confirmed: %+v", stData)
	}
	acc, err := st.GetAccount(ctx, stData.AccountID)
	if err != nil || acc.Proxy != fakeDetectedProxy || acc.UseOnlineAPI {
		t.Fatalf("Google 账号代理或在线 API 标记异常: acc=%+v err=%v", acc, err)
	}

	// 3. 测试 Cloudflare Worker 模式（零 client_secret，换码后保存到私有 Worker /renew 而非 api.oplist.org）。
	workerSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/exchange" {
			http.NotFound(w, r)
			return
		}
		raw, _ := io.ReadAll(r.Body)
		if bytes.Contains(raw, []byte("client_secret")) {
			http.Error(w, "forbidden secret in client payload", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"gd_wk_at","refresh_token":"gd_wk_rt_secret_222"}`))
	}))
	defer workerSrv.Close()

	srvWorker, err := NewServer(Config{
		ListenAddr:      "127.0.0.1:0",
		Store:           st,
		Vault:           v,
		OAuthHTTPClient: workerSrv.Client(),
		OpenURLFn:       func(_ string) error { return nil },
		ProxyDetectFn: func(_ context.Context) auth.ProxyDetectResult {
			return auth.ProxyDetectResult{Found: true, Recommended: fakeDetectedProxy}
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := srvWorker.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srvWorker.Close(context.Background()) })

	restoreWorker := auth.SetOAuthDefaultsForTest(auth.OAuthDefaults{
		Google:    auth.OAuthAppConfig{ClientID: gdID, WorkerURL: workerSrv.URL},
		WorkerURL: workerSrv.URL,
	})
	defer restoreWorker()

	wReq, _ := http.NewRequest(http.MethodPost, srvWorker.BaseURL()+"/api/oauth-link/start", strings.NewReader(`{"driver":"GoogleDrive","auto_mount":false}`))
	wReq.Header.Set("Authorization", "Bearer "+srvWorker.AuthKey())
	wReq.Header.Set("X-RockPan-Client", "webview")
	wReq.Header.Set("Origin", srvWorker.BaseURL())
	wResp, err := cli.Do(wReq)
	if err != nil {
		t.Fatal(err)
	}
	wStartBytes, _ := io.ReadAll(wResp.Body)
	_ = wResp.Body.Close()
	if wResp.StatusCode != http.StatusOK {
		t.Fatalf("Worker 模式启动失败: %d %s", wResp.StatusCode, string(wStartBytes))
	}
	var wStart struct {
		SessionID   string `json:"session_id"`
		AuthURL     string `json:"auth_url"`
		RedirectURI string `json:"redirect_uri"`
	}
	_ = json.Unmarshal(wStartBytes, &wStart)
	pW, _ := url.Parse(wStart.AuthURL)

	cbW, err := cli.Get(wStart.RedirectURI + "?code=gd_worker_code&state=" + url.QueryEscape(pW.Query().Get("state")))
	if err != nil {
		t.Fatal(err)
	}
	_ = cbW.Body.Close()
	if cbW.StatusCode != http.StatusOK {
		t.Fatalf("Worker 模式回调换码失败: status=%d", cbW.StatusCode)
	}

	wsReq, _ := http.NewRequest(http.MethodGet, srvWorker.BaseURL()+"/api/oauth-link/"+wStart.SessionID+"/status", nil)
	wsReq.Header.Set("Authorization", "Bearer "+srvWorker.AuthKey())
	wsReq.Header.Set("X-RockPan-Client", "webview")
	wsResp, _ := cli.Do(wsReq)
	wsBytes, _ := io.ReadAll(wsResp.Body)
	_ = wsResp.Body.Close()
	var wDone struct {
		State     string `json:"state"`
		AccountID string `json:"account_id"`
	}
	_ = json.Unmarshal(wsBytes, &wDone)
	if wDone.State != "confirmed" || wDone.AccountID == "" {
		t.Fatalf("Worker 模式状态未确认: %+v", wDone)
	}

	wAcc, err := st.GetAccount(ctx, wDone.AccountID)
	if err != nil || !wAcc.UseOnlineAPI {
		t.Fatalf("Worker 模式账号应启用自定义续期地址: acc=%+v err=%v", wAcc, err)
	}
	wCred, err := st.GetCredential(ctx, wDone.AccountID)
	if err != nil {
		t.Fatal(err)
	}
	wPlain, err := v.OpenCredential(wDone.AccountID, wCred.Cipher, wCred.Nonce)
	if err != nil {
		t.Fatal(err)
	}
	var wAdd map[string]any
	_ = json.Unmarshal(wPlain, &wAdd)
	wantRenew := workerSrv.URL + "/renew"
	gotRenew, _ := wAdd["api_url_address"].(string)
	if gotRenew != wantRenew || strings.Contains(gotRenew, "api.oplist.org") {
		t.Fatalf("Worker 模式必须保存私有续期地址 %q，实际=%v", wantRenew, wAdd["api_url_address"])
	}
	if secVal, _ := wAdd["client_secret"].(string); secVal != "" {
		t.Fatalf("Worker 模式不得向本地写入 client_secret")
	}
}



type fakeMountPlatform struct {
	mu        sync.Mutex
	preflight platform.PreflightReport
	active    map[string]platform.ActiveMount
}

func newFakeMountPlatform() *fakeMountPlatform {
	return &fakeMountPlatform{
		preflight: platform.PreflightReport{
			OS:              "windows",
			Ready:           true,
			Backend:         "webdav-wnet",
			WinFspInstalled: false,
		},
		active: make(map[string]platform.ActiveMount),
	}
}

func (p *fakeMountPlatform) SetPreflight(rep platform.PreflightReport) {
	p.mu.Lock()
	p.preflight = rep
	p.mu.Unlock()
}

func (p *fakeMountPlatform) PreflightCheck(context.Context) (platform.PreflightReport, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.preflight, nil
}

func (p *fakeMountPlatform) AvailableDriveLetters() ([]string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	var out []string
	for ch := byte('Z'); ch >= 'D'; ch-- {
		l := string(ch) + ":"
		if _, used := p.active[l]; !used {
			out = append(out, l)
		}
	}
	return out, nil
}

func (p *fakeMountPlatform) Mount(_ context.Context, req platform.MountRequest) (platform.ActiveMount, error) {
	l, err := platform.NormalizeDriveLetter(req.Letter)
	if err != nil {
		return platform.ActiveMount{}, err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	am := platform.ActiveMount{
		MountID:   req.MountID,
		Letter:    l,
		Backend:   platform.BackendWebDAV,
		RemoteUNC: `\\127.0.0.1@8730\DavWWWRoot` + req.VFSPath,
		VFSPath:   req.VFSPath,
		MountedAt: time.Now().Unix(),
	}
	p.active[l] = am
	return am, nil
}

func (p *fakeMountPlatform) Unmount(_ context.Context, letter string) error {
	l, err := platform.NormalizeDriveLetter(letter)
	if err != nil {
		return err
	}
	p.mu.Lock()
	delete(p.active, l)
	p.mu.Unlock()
	return nil
}

func (p *fakeMountPlatform) UnmountAll(context.Context) error {
	p.mu.Lock()
	clear(p.active)
	p.mu.Unlock()
	return nil
}

func (p *fakeMountPlatform) ListActiveMounts() []platform.ActiveMount {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := make([]platform.ActiveMount, 0, len(p.active))
	for _, am := range p.active {
		out = append(out, am)
	}
	return out
}

type oversizedStatFakeDriver struct {
	*fakedriver.FakeDriver
	fakeSizes map[string]int64
}

func (d *oversizedStatFakeDriver) Stat(ctx context.Context, relPath string) (driver.Entry, error) {
	ent, err := d.FakeDriver.Stat(ctx, relPath)
	if err != nil {
		return driver.Entry{}, err
	}
	if sz, ok := d.fakeSizes[ent.Path]; ok {
		ent.Size = sz
	}
	return ent, nil
}

func TestDriveEntityUnifiedAPIAndPartialPrivateVault(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()

	dbPath := filepath.Join(tmp, "s603-drives.db")
	st, err := store.Open(ctx, dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })

	sealer, _ := vault.NewMemorySealer()
	vl := vault.New(sealer)
	env, err := vl.InitNew("")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SaveVaultMeta(ctx, store.VaultMeta{
		HasMasterPwd: env.HasMasterPwd,
		WrappedDEK:   env.WrappedDEK,
		Nonce:        env.Nonce,
		Salt:         env.Salt,
	}); err != nil {
		t.Fatal(err)
	}

	mgr, err := driver.NewManager(driver.ManagerConfig{
		DataDir: tmp,
		TempDir: tmp,
		Store:   st,
		Vault:   vl,
	})
	if err != nil {
		t.Fatal(err)
	}

	secretTok1 := "SECRET_QUARK_COOKIE_DO_NOT_LEAK_S603"
	secretTok2 := "SECRET_139_TOKEN_DO_NOT_LEAK_S603"
	saveTestAcc := func(id, drvName, label, secret string) {
		cBlob, cNonce, sErr := vl.SealCredential(id, []byte(`{"cookie":"`+secret+`"}`))
		if sErr != nil {
			t.Fatal(sErr)
		}
		if err := st.SaveAccountWithCredential(ctx, store.Account{
			ID:            id,
			Driver:        drvName,
			Label:         label,
			PrimaryDriver: drvName,
			Status:        "ok",
		}, store.Credential{
			AccountID: id,
			Cipher:    cBlob,
			Nonce:     cNonce,
		}); err != nil {
			t.Fatal(err)
		}
	}
	acc1 := "acc-s603-1"
	acc2 := "acc-s603-2"
	acc3 := "acc-s603-3"
	saveTestAcc(acc1, "Quark", "我的夸克", secretTok1)
	saveTestAcc(acc2, "139Yun", "我的移动盘", secretTok2)
	saveTestAcc(acc3, "GoogleDrive", "我的谷歌盘", "SECRET_GDRIVE_REFRESH_S603")

	baseFake1 := fakedriver.New(acc1, "Quark", nil)
	fake1 := &oversizedStatFakeDriver{
		FakeDriver: baseFake1,
		fakeSizes:  make(map[string]int64),
	}
	fake2 := fakedriver.New(acc2, "139Yun", nil)
	mgr.RegisterCustomDriver(acc1, fake1)
	mgr.RegisterCustomDriver(acc2, fake2)

	// 预置一个正常 PNG 图片（1x1）、一个 HTML、一个 SVG、一个伪装 PNG 的 SVG、一个超大占位图。
	var pngBuf bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	img.Set(0, 0, color.RGBA{R: 10, G: 20, B: 30, A: 255})
	_ = png.Encode(&pngBuf, img)
	_ = fake1.Put(ctx, "/", "photo.png", bytes.NewReader(pngBuf.Bytes()), int64(pngBuf.Len()), time.Now())
	_ = fake1.Put(ctx, "/", "evil.html", bytes.NewReader([]byte("<html><script>alert(1)</script></html>")), 38, time.Now())
	_ = fake1.Put(ctx, "/", "evil.svg", bytes.NewReader([]byte(`<svg onload="alert(1)"><circle r="5"/></svg>`)), 43, time.Now())
	_ = fake1.Put(ctx, "/", "disguised.png", bytes.NewReader([]byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`)), 71, time.Now())
	bigText := bytes.Repeat([]byte("X"), previewMaxTextBytes+1)
	_ = fake1.Put(ctx, "/", "huge.txt", bytes.NewReader(bigText), int64(len(bigText)), time.Now())
	_ = fake1.Put(ctx, "/", "huge.jpg", bytes.NewReader([]byte("small-stub")), 10, time.Now())
	fake1.fakeSizes["/huge.jpg"] = previewMaxImageBytes + 1
	_ = fake2.Put(ctx, "/", "mirror.txt", bytes.NewReader([]byte("FROM-DRIVE-2")), 12, time.Now())

	// 预置 1 条 7 天临时分享盘记录。
	tempMeta := share.TempShareMountMeta{
		ID:        "shmnt-s603",
		AccountID: acc1,
		Provider:  "Quark",
		ShareID:   "share603",
		Title:     "设计素材临时盘",
		VFSPath:   "/share-share603",
		CreatedAt: time.Now().Unix(),
		ExpiresAt: time.Now().Add(6 * 24 * time.Hour).Unix(),
	}
	tempRaw, _ := json.Marshal([]share.TempShareMountMeta{tempMeta})
	_ = st.SetPref(ctx, prefShareTempMountList, string(tempRaw))

	v := vfs.New(vfs.Config{StagingDir: filepath.Join(tmp, "staging")})
	gwSrv, err := gw.NewServer(gw.Config{ListenAddr: "127.0.0.1:0", VFS: v})
	if err != nil {
		t.Fatal(err)
	}
	if err := gwSrv.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = gwSrv.Close(ctx) })

	fakePlat := newFakeMountPlatform()
	fastKDF := vfs.CryptKDFParams{Time: 1, MemoryKiB: 8 * 1024, Threads: 1}
	srv, err := NewServer(Config{
		ListenAddr: "127.0.0.1:0",
		Store:      st,
		Vault:      vl,
		DriverMgr:  mgr,
		VFS:        v,
		Gateway:    gwSrv,
		Platform:   fakePlat,
		CryptKDF:   &fastKDF,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Close(ctx) })

	cli := &http.Client{Timeout: 10 * time.Second}
	doReq := func(method, path string, body any) (*http.Response, []byte) {
		var rdr io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			rdr = bytes.NewReader(b)
		}
		req, _ := http.NewRequest(method, srv.BaseURL()+path, rdr)
		req.Header.Set("Authorization", "Bearer "+srv.AuthKey())
		req.Header.Set("X-RockPan-Client", "webview")
		req.Header.Set("Origin", srv.BaseURL())
		resp, rErr := cli.Do(req)
		if rErr != nil {
			t.Fatal(rErr)
		}
		raw, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if strings.Contains(string(raw), secretTok1) || strings.Contains(string(raw), secretTok2) {
			t.Fatalf("接口响应泄漏了明文网盘凭据 (%s): %s", path, string(raw))
		}
		return resp, raw
	}
	uploadMultipart := func(driveID, dir, onConflict, fileName string, content []byte) (int, []byte) {
		var buf bytes.Buffer
		mw := multipart.NewWriter(&buf)
		if dir != "" {
			_ = mw.WriteField("dir", dir)
		}
		if onConflict != "" {
			_ = mw.WriteField("on_conflict", onConflict)
		}
		fw, cErr := mw.CreateFormFile("file", fileName)
		if cErr != nil {
			t.Fatal(cErr)
		}
		_, _ = fw.Write(content)
		_ = mw.Close()

		req, _ := http.NewRequest(http.MethodPost, srv.BaseURL()+"/api/drives/"+driveID+"/upload", &buf)
		req.Header.Set("Authorization", "Bearer "+srv.AuthKey())
		req.Header.Set("X-RockPan-Client", "webview")
		req.Header.Set("Origin", srv.BaseURL())
		req.Header.Set("Content-Type", mw.FormDataContentType())
		resp, rErr := cli.Do(req)
		if rErr != nil {
			t.Fatal(rErr)
		}
		raw, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		return resp.StatusCode, raw
	}

	// 1. GET /api/drives：返回统一实体（含 7 天临时分享盘），屏蔽 vfs_path 且无明文凭据，正常环境 mount_issue_hint 静默省略。
	resp, drivesRaw := doReq(http.MethodGet, "/api/drives", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/drives 失败: %d %s", resp.StatusCode, string(drivesRaw))
	}
	if strings.Contains(string(drivesRaw), `"vfs_path"`) {
		t.Fatalf("GET /api/drives 应屏蔽内部 vfs_path 术语: %s", string(drivesRaw))
	}
	var listRes struct {
		Drives         []DriveEntityDTO   `json:"drives"`
		MountIssueHint *MountIssueHintDTO `json:"mount_issue_hint"`
	}
	_ = json.Unmarshal(drivesRaw, &listRes)
	if len(listRes.Drives) != 4 || listRes.MountIssueHint != nil {
		t.Fatalf("期望 4 个网盘实体且正常环境下 mount_issue_hint 为 nil: count=%d hint=%+v", len(listRes.Drives), listRes.MountIssueHint)
	}
	foundShare := false
	for _, d := range listRes.Drives {
		if d.ID == "shmnt-s603" && d.IsTempShare && d.ReadOnly {
			foundShare = true
		}
	}
	if !foundShare {
		t.Fatalf("GET /api/drives 缺少 7 天临时分享盘实体: %+v", listRes.Drives)
	}

	// 2. POST /api/drives/{id}/mount 自动分配盘符 + 按需环境异常引导。
	mResp, mRaw := doReq(http.MethodPost, "/api/drives/"+acc1+"/mount", map[string]any{})
	if mResp.StatusCode != http.StatusOK {
		t.Fatalf("一键挂载失败: %d %s", mResp.StatusCode, string(mRaw))
	}
	var mOut struct {
		Mounted        bool               `json:"mounted"`
		Letter         string             `json:"letter"`
		MountIssueHint *MountIssueHintDTO `json:"mount_issue_hint"`
	}
	_ = json.Unmarshal(mRaw, &mOut)
	if !mOut.Mounted || mOut.Letter != "Z:" || mOut.MountIssueHint != nil {
		t.Fatalf("一键挂载结果异常: %+v", mOut)
	}

	fakePlat.SetPreflight(platform.PreflightReport{
		OS:              "windows",
		Ready:           false,
		WinFspInstalled: false,
		Items: []platform.PreflightItem{
			{
				Key:           "basic_auth_level",
				Title:         "BasicAuthLevel",
				Status:        platform.StatusErr,
				FixPowerShell: `Set-ItemProperty "HKLM:\SYSTEM\CurrentControlSet\Services\WebClient\Parameters" -Name BasicAuthLevel -Value 2`,
			},
		},
	})
	m2Resp, m2Raw := doReq(http.MethodPost, "/api/drives/"+acc2+"/mount", map[string]any{"enable": true})
	if m2Resp.StatusCode != http.StatusOK {
		t.Fatalf("挂载 acc2 失败: %d %s", m2Resp.StatusCode, string(m2Raw))
	}
	var m2Out struct {
		Letter         string             `json:"letter"`
		MountIssueHint *MountIssueHintDTO `json:"mount_issue_hint"`
	}
	_ = json.Unmarshal(m2Raw, &m2Out)
	if m2Out.Letter != "Y:" || m2Out.MountIssueHint == nil || !m2Out.MountIssueHint.NeedFix || !strings.Contains(m2Out.MountIssueHint.FixPowerShell, "BasicAuthLevel") {
		t.Fatalf("缺 WinFsp 且 WebClient 异常时应按需返回 mount_issue_hint: %+v", m2Out)
	}
	fakePlat.SetPreflight(platform.PreflightReport{OS: "windows", Ready: true})

	// 卸载 acc1 盘符。
	umResp, umRaw := doReq(http.MethodPost, "/api/drives/"+acc1+"/mount", map[string]any{"enable": false})
	if umResp.StatusCode != http.StatusOK || !strings.Contains(string(umRaw), `"mounted":false`) {
		t.Fatalf("卸载盘符失败: %d %s", umResp.StatusCode, string(umRaw))
	}

	// 3. PATCH /api/drives/{id}/settings：统一更新别名/场景/代理（密码脱敏）/局部「私密保险箱」并热重载。
	cryptPass := "S603_PRIVATE_VAULT_PASSPHRASE!"
	if shResp, _ := doReq(http.MethodPatch, "/api/drives/shmnt-s603/settings", map[string]any{"name": "x"}); shResp.StatusCode != http.StatusForbidden {
		t.Fatalf("临时分享盘修改设置期望 403，实际=%d", shResp.StatusCode)
	}
	pResp, pRaw := doReq(http.MethodPatch, "/api/drives/"+acc1+"/settings", map[string]any{
		"name":    "工作主盘",
		"profile": "obsidian",
		"crypt": map[string]any{
			"enabled":       true,
			"encrypt_names": true,
			"scope_prefix":  "/私密保险箱",
			"passphrase":    cryptPass,
		},
	})
	if pResp.StatusCode != http.StatusOK {
		t.Fatalf("PATCH settings 失败: %d %s", pResp.StatusCode, string(pRaw))
	}
	pStr := string(pRaw)
	if strings.Contains(pStr, cryptPass) {
		t.Fatalf("PATCH settings 响应泄漏口令: %s", pStr)
	}
	if !strings.Contains(pStr, `"profile":"obsidian"`) || !strings.Contains(pStr, `"scope_prefix":"/私密保险箱"`) {
		t.Fatalf("PATCH settings 响应缺少预期字段: %s", pStr)
	}
	// 验证独立代理更新、密码脱敏及非法代理拦截（使用未挂载盘 acc3）。
	if badProxyResp, _ := doReq(http.MethodPatch, "/api/drives/"+acc3+"/settings", map[string]any{"proxy": "ftp://invalid"}); badProxyResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("非法代理协议期望 400，实际=%d", badProxyResp.StatusCode)
	}
	proxyResp, proxyRaw := doReq(http.MethodPatch, "/api/drives/"+acc3+"/settings", map[string]any{
		"proxy": "http://alice:supersecretpass@127.0.0.1:7897",
	})
	if proxyResp.StatusCode != http.StatusOK || strings.Contains(string(proxyRaw), "supersecretpass") || !strings.Contains(string(proxyRaw), "http://alice:xxxxx@127.0.0.1:7897") {
		t.Fatalf("代理更新与脱敏响应异常: status=%d body=%s", proxyResp.StatusCode, string(proxyRaw))
	}
	dbRaw, _ := os.ReadFile(dbPath)
	if bytes.Contains(dbRaw, []byte(cryptPass)) {
		t.Fatal("严重安全事故：SQLite 数据库中检出明文 Crypt 口令！")
	}

	// 4. 流式上传明文区文件与保险箱内文件，校验明文区直通、保险箱云端零明文、/files 排序与搜索。
	if uCode, uRaw := uploadMultipart(acc1, "/", "overwrite", "公开.txt", []byte("PLAIN-HELLO")); uCode != http.StatusOK {
		t.Fatalf("上传明文区文件失败: %d %s", uCode, string(uRaw))
	}
	if uCode, uRaw := uploadMultipart(acc1, "/私密保险箱", "overwrite", "绝密备忘.md", []byte("# TOP_SECRET_VAULT_NOTE")); uCode != http.StatusOK {
		t.Fatalf("上传保险箱文件失败: %d %s", uCode, string(uRaw))
	}

	// 底层驱动确认：/公开.txt 明文可见，/私密保险箱 内零明文文件名与载荷。
	if _, err := fake1.Stat(ctx, "/公开.txt"); err != nil {
		t.Fatalf("明文区文件应直通底层网盘: %v", err)
	}
	rawVaultItems, err := fake1.List(ctx, "/私密保险箱")
	if err != nil || len(rawVaultItems) != 1 || strings.Contains(rawVaultItems[0].Name, "绝密备忘") {
		t.Fatalf("保险箱内底层文件名必须加密，实际=%+v err=%v", rawVaultItems, err)
	}
	rawVaultLk, _ := fake1.ResolveLink(ctx, "/私密保险箱/"+rawVaultItems[0].Name, nil)
	rcRaw, _ := rawVaultLk.OpenRange(ctx, 0, -1)
	rawVaultBlob, _ := io.ReadAll(rcRaw)
	_ = rcRaw.Close()
	if bytes.Contains(rawVaultBlob, []byte("TOP_SECRET_VAULT_NOTE")) {
		t.Fatal("严重安全事故：保险箱云端载荷检出明文！")
	}

	// 验证 GET /api/drives/{id}/files 排序（size desc）与关键字过滤（q）。
	lsResp, lsRaw := doReq(http.MethodGet, "/api/drives/"+acc1+"/files?path=/&sort_by=size&order=desc", nil)
	if lsResp.StatusCode != http.StatusOK {
		t.Fatalf("GET files 失败: %d %s", lsResp.StatusCode, string(lsRaw))
	}
	if strings.Contains(string(lsRaw), `"vfs_path"`) {
		t.Fatalf("GET files 不应暴露内部 vfs_path: %s", string(lsRaw))
	}
	var lsOut struct {
		Breadcrumbs []BrowserBreadcrumb `json:"breadcrumbs"`
		Entries     []DriveFileEntryDTO `json:"entries"`
	}
	_ = json.Unmarshal(lsRaw, &lsOut)
	if len(lsOut.Breadcrumbs) != 1 || lsOut.Breadcrumbs[0].Label != "/" || lsOut.Breadcrumbs[0].Path != "/" {
		t.Fatalf("未挂载盘根目录面包屑应仅显示 / 而不显示网盘名称，实际=%+v", lsOut.Breadcrumbs)
	}
	if len(lsOut.Entries) < 2 || !lsOut.Entries[0].IsDir || lsOut.Entries[0].Name != "私密保险箱" || !lsOut.Entries[0].InCryptScope {
		t.Fatalf("GET files 首项应为在加密域内的「私密保险箱」目录，实际=%+v", lsOut.Entries)
	}
	// 非目录文件应按 size 降序排列。
	for i := 2; i < len(lsOut.Entries); i++ {
		if !lsOut.Entries[i-1].IsDir && !lsOut.Entries[i].IsDir && lsOut.Entries[i-1].Size < lsOut.Entries[i].Size {
			t.Fatalf("size desc 排序异常: %+v", lsOut.Entries)
		}
	}

	qResp, qRaw := doReq(http.MethodGet, "/api/drives/"+acc1+"/files?path="+url.QueryEscape("/私密保险箱")+"&q="+url.QueryEscape("绝密"), nil)
	if qResp.StatusCode != http.StatusOK {
		t.Fatalf("GET files 搜索保险箱失败: %d %s", qResp.StatusCode, string(qRaw))
	}
	var qOut struct {
		Breadcrumbs []BrowserBreadcrumb `json:"breadcrumbs"`
		Entries     []DriveFileEntryDTO `json:"entries"`
	}
	_ = json.Unmarshal(qRaw, &qOut)
	if len(qOut.Breadcrumbs) != 2 || qOut.Breadcrumbs[0].Label != "/" || qOut.Breadcrumbs[1].Label != "私密保险箱" {
		t.Fatalf("子目录面包屑不应包含网盘名称，实际=%+v", qOut.Breadcrumbs)
	}
	if len(qOut.Entries) != 1 || qOut.Entries[0].Name != "绝密备忘.md" || !qOut.Entries[0].InCryptScope {
		t.Fatalf("保险箱搜索解密视图异常: %+v", qOut.Entries)
	}

	// 已挂载盘 (acc2 -> Y:) 的面包屑根应直接显示盘符挂载路径 Y:\。
	ls2Resp, ls2Raw := doReq(http.MethodGet, "/api/drives/"+acc2+"/files?path=/", nil)
	if ls2Resp.StatusCode != http.StatusOK {
		t.Fatalf("GET acc2 files 失败: %d %s", ls2Resp.StatusCode, string(ls2Raw))
	}
	var ls2Out struct {
		Breadcrumbs []BrowserBreadcrumb `json:"breadcrumbs"`
	}
	_ = json.Unmarshal(ls2Raw, &ls2Out)
	if len(ls2Out.Breadcrumbs) != 1 || ls2Out.Breadcrumbs[0].Label != `Y:\` || ls2Out.Breadcrumbs[0].Path != "/" {
		t.Fatalf("已挂载盘根目录面包屑应显示挂载路径 Y:\\，实际=%+v", ls2Out.Breadcrumbs)
	}

	// 5. 同名冲突策略 on_conflict（upload + /api/vfs/copy + /api/vfs/move）。
	if code, raw := uploadMultipart(acc1, "/", "ask", "公开.txt", []byte("NEW-ASK")); code != http.StatusConflict || !strings.Contains(string(raw), `"suggested_name":"公开 (1).txt"`) {
		t.Fatalf("upload on_conflict=ask 期望 409 与建议重命名，实际=%d %s", code, string(raw))
	}
	if code, raw := uploadMultipart(acc1, "/", "skip", "公开.txt", []byte("NEW-SKIP")); code != http.StatusOK || !strings.Contains(string(raw), `"skipped":true`) {
		t.Fatalf("upload on_conflict=skip 期望 200 skipped=true，实际=%d %s", code, string(raw))
	}
	if code, raw := uploadMultipart(acc1, "/", "rename", "公开.txt", []byte("NEW-RENAMED")); code != http.StatusOK || !strings.Contains(string(raw), `"name":"公开 (1).txt"`) {
		t.Fatalf("upload on_conflict=rename 期望生成 公开 (1).txt，实际=%d %s", code, string(raw))
	}
	if code, _ := uploadMultipart(acc1, "/", "overwrite", "公开.txt", []byte("OVERWRITTEN-OK")); code != http.StatusOK {
		t.Fatalf("upload on_conflict=overwrite 失败: %d", code)
	}
	lkOver, _ := fake1.ResolveLink(ctx, "/公开.txt", nil)
	rcOver, _ := lkOver.OpenRange(ctx, 0, -1)
	overBytes, _ := io.ReadAll(rcOver)
	_ = rcOver.Close()
	if string(overBytes) != "OVERWRITTEN-OK" {
		t.Fatalf("overwrite 后内容不符: %q", string(overBytes))
	}

	// 联动 vfs_browser_handlers.go：跨盘 copy 的 on_conflict=skip/rename/overwrite。
	var mnts []store.Mount
	mnts, _ = st.ListMounts(ctx)
	m1, _ := srv.findAccountPrimaryMount(mnts, acc1)
	m2, _ := srv.findAccountPrimaryMount(mnts, acc2)
	if cResp, _ := doReq(http.MethodPost, "/api/vfs/copy", map[string]any{
		"src_path":    m2.VFSPath + "/mirror.txt",
		"dst_dir":     m1.VFSPath,
		"new_name":    "公开.txt",
		"on_conflict": "ask",
	}); cResp.StatusCode != http.StatusConflict {
		t.Fatalf("vfs/copy on_conflict=ask 期望 409，实际=%d", cResp.StatusCode)
	}
	if cResp, cRaw := doReq(http.MethodPost, "/api/vfs/copy", map[string]any{
		"src_path":    m2.VFSPath + "/mirror.txt",
		"dst_dir":     m1.VFSPath,
		"new_name":    "公开.txt",
		"on_conflict": "skip",
	}); cResp.StatusCode != http.StatusOK || !strings.Contains(string(cRaw), `"skipped":true`) {
		t.Fatalf("vfs/copy on_conflict=skip 异常: %d %s", cResp.StatusCode, string(cRaw))
	}
	if cResp, cRaw := doReq(http.MethodPost, "/api/vfs/copy", map[string]any{
		"src_path":    m2.VFSPath + "/mirror.txt",
		"dst_dir":     m1.VFSPath,
		"new_name":    "公开.txt",
		"on_conflict": "rename",
	}); cResp.StatusCode != http.StatusOK || !strings.Contains(string(cRaw), `公开 (2).txt`) {
		t.Fatalf("vfs/copy on_conflict=rename 期望生成 公开 (2).txt，实际=%d %s", cResp.StatusCode, string(cRaw))
	}

	// 同盘 move 的 on_conflict 测试。
	_ = v.MakeDir(ctx, m1.VFSPath+"/target")
	_, _ = doReq(http.MethodPost, "/api/vfs/copy", map[string]any{
		"src_path": m1.VFSPath + "/公开.txt",
		"dst_dir":  m1.VFSPath + "/target",
	})
	if mvResp, _ := doReq(http.MethodPost, "/api/vfs/move", map[string]any{
		"src_path":    m1.VFSPath + "/公开 (1).txt",
		"dst_dir":     m1.VFSPath + "/target",
		"on_conflict": "skip",
	}); mvResp.StatusCode != http.StatusOK {
		t.Fatalf("vfs/move skip 失败: %d", mvResp.StatusCode)
	}

	// 6. GET /api/drives/{id}/preview 安全预览与沙箱头校验。
	prevPNGResp, prevPNGRaw := doReq(http.MethodGet, "/api/drives/"+acc1+"/preview?path=/photo.png", nil)
	if prevPNGResp.StatusCode != http.StatusOK ||
		prevPNGResp.Header.Get("X-Content-Type-Options") != "nosniff" ||
		prevPNGResp.Header.Get("Content-Security-Policy") != "sandbox" ||
		prevPNGResp.Header.Get("Content-Type") != "image/png" ||
		!bytes.Equal(prevPNGRaw, pngBuf.Bytes()) {
		t.Fatalf("PNG 安全预览响应或响应头异常: status=%d hdr=%v", prevPNGResp.StatusCode, prevPNGResp.Header)
	}

	prevMDResp, prevMDRaw := doReq(http.MethodGet, "/api/drives/"+acc1+"/preview?path="+url.QueryEscape("/私密保险箱/绝密备忘.md"), nil)
	if prevMDResp.StatusCode != http.StatusOK ||
		prevMDResp.Header.Get("X-Content-Type-Options") != "nosniff" ||
		prevMDResp.Header.Get("Content-Security-Policy") != "sandbox" ||
		!strings.HasPrefix(prevMDResp.Header.Get("Content-Type"), "text/plain") ||
		string(prevMDRaw) != "# TOP_SECRET_VAULT_NOTE" {
		t.Fatalf("保险箱 Markdown 安全预览失败: status=%d hdr=%v body=%q", prevMDResp.StatusCode, prevMDResp.Header, string(prevMDRaw))
	}

	for _, blocked := range []string{"/evil.html", "/evil.svg", "/disguised.png"} {
		bResp, _ := doReq(http.MethodGet, "/api/drives/"+acc1+"/preview?path="+url.QueryEscape(blocked), nil)
		if bResp.StatusCode != http.StatusUnsupportedMediaType ||
			bResp.Header.Get("X-Content-Type-Options") != "nosniff" ||
			bResp.Header.Get("Content-Security-Policy") != "sandbox" {
			t.Fatalf("危险格式/伪装脚本 %s 期望 415 + 沙箱头，实际=%d hdr=%v", blocked, bResp.StatusCode, bResp.Header)
		}
	}

	for _, tooBig := range []string{"/huge.txt", "/huge.jpg"} {
		hResp, _ := doReq(http.MethodGet, "/api/drives/"+acc1+"/preview?path="+url.QueryEscape(tooBig), nil)
		if hResp.StatusCode != http.StatusRequestEntityTooLarge {
			t.Fatalf("超限文件 %s 期望 413，实际=%d", tooBig, hResp.StatusCode)
		}
	}

	// 7. DELETE /api/drives/{id}：删除临时分享盘与普通网盘并清理挂载与 Crypt 信封。
	if dShResp, _ := doReq(http.MethodDelete, "/api/drives/shmnt-s603", nil); dShResp.StatusCode != http.StatusOK {
		t.Fatalf("删除临时分享盘失败: %d", dShResp.StatusCode)
	}
	if dAccResp, _ := doReq(http.MethodDelete, "/api/drives/"+acc1, nil); dAccResp.StatusCode != http.StatusOK {
		t.Fatalf("删除网盘实体 acc1 失败: %d", dAccResp.StatusCode)
	}
	if _, err := st.GetAccount(ctx, acc1); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("删除网盘实体后账号应级联移除，实际 err=%v", err)
	}
	if _, ok := srv.loadCryptMountEnvelope(ctx, m1.ID); ok {
		t.Fatalf("删除网盘实体后应清理关联 Crypt 信封")
	}
	_, afterDrivesRaw := doReq(http.MethodGet, "/api/drives", nil)
	if strings.Contains(string(afterDrivesRaw), acc1) || strings.Contains(string(afterDrivesRaw), "shmnt-s603") {
		t.Fatalf("删除后 /api/drives 仍残留已删除实体: %s", string(afterDrivesRaw))
	}
	_ = fmt.Sprintf("verified-%s", acc2)
}

func TestDriveConnectEngineAndNativeWebView2HttpOnlyCapture(t *testing.T) {
	yun139.Register()
	wopan.Register()
	cloud189.Register()
	baidu.Register()
	gdrive.Register()
	quarkuc.Register()
	aliyundrive.Register()
	thunder.Register()
	driver.RegisterAdapter(driver.AdapterSpec{
		DriverName:        "fake",
		DefaultLinkPolicy: driver.LinkPreferProxy,
	})

	ctx := context.Background()
	tmp := t.TempDir()
	st, err := store.Open(ctx, filepath.Join(tmp, "s602-connect.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })

	v := vault.New(nil)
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

	mgr, err := driver.NewManager(driver.ManagerConfig{
		DataDir: tmp,
		TempDir: tmp,
		Store:   st,
		Vault:   v,
	})
	if err != nil {
		t.Fatal(err)
	}

	vfsInst := vfs.New(vfs.Config{StagingDir: tmp})
	fakePlat := newFakeMountPlatform()

	var specMu sync.Mutex
	var capturedSpecs []LoginHelperSpec

	srv, err := NewServer(Config{
		ListenAddr: "127.0.0.1:0",
		Store:      st,
		Vault:      v,
		DriverMgr:  mgr,
		VFS:        vfsInst,
		Platform:   fakePlat,
		SpawnHelperFn: func(spec LoginHelperSpec) error {
			specMu.Lock()
			capturedSpecs = append(capturedSpecs, spec)
			specMu.Unlock()
			return nil
		},
		ProxyDetectFn: func(context.Context) auth.ProxyDetectResult {
			return auth.ProxyDetectResult{Found: true, Recommended: "http://127.0.0.1:7897", LatencyMs: 5}
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = srv.Close(cctx)
	})

	doAPI := func(method, path string, body any) (*http.Response, []byte) {
		var rdr io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			rdr = bytes.NewReader(b)
		}
		req, reqErr := http.NewRequest(method, srv.BaseURL()+path, rdr)
		if reqErr != nil {
			t.Fatal(reqErr)
		}
		req.Header.Set("Authorization", "Bearer "+srv.AuthKey())
		req.Header.Set("X-RockPan-Client", "webview")
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Origin", srv.BaseURL())
		}
		resp, doErr := (&http.Client{Timeout: 10 * time.Second}).Do(req)
		if doErr != nil {
			t.Fatal(doErr)
		}
		raw, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		return resp, raw
	}

	postIPC := func(deliverURL, ipcKey string, payload map[string]any) (*http.Response, []byte) {
		b, _ := json.Marshal(payload)
		req, err := http.NewRequest(http.MethodPost, deliverURL, bytes.NewReader(b))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-RockPan-IPC", ipcKey)
		resp, err := (&http.Client{Timeout: 10 * time.Second}).Do(req)
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		return resp, raw
	}

	lastSpec := func() LoginHelperSpec {
		specMu.Lock()
		defer specMu.Unlock()
		return capturedSpecs[len(capturedSpecs)-1]
	}

	// 1. Catalog 校验：桌面端五大主力盘 + 七大扩展盘；所有非 S3 网盘始终暴露位于末尾的手动备选（无需开启开发者模式），且支持直接通过 manual_token 或 developer-mode 偏好读写。
	catResp, catRaw := doAPI(http.MethodGet, "/api/drives/connect/catalog?client=desktop", nil)
	if catResp.StatusCode != http.StatusOK {
		t.Fatalf("GET catalog 失败: %d %s", catResp.StatusCode, string(catRaw))
	}
	var catOut DriveConnectCatalogResponse
	if err := json.Unmarshal(catRaw, &catOut); err != nil {
		t.Fatalf("解析 catalog 失败: %v", err)
	}
	if len(catOut.Primary) != 5 || len(catOut.Extended) != 7 || catOut.DeveloperMode || catOut.ClientPlatform != "desktop" {
		t.Fatalf("catalog 梯队、平台或默认开发者模式异常: primary=%d extended=%d dev=%v plat=%s", len(catOut.Primary), len(catOut.Extended), catOut.DeveloperMode, catOut.ClientPlatform)
	}
	for _, p := range append(catOut.Primary, catOut.Extended...) {
		if p.Driver == "S3" {
			continue
		}
		if len(p.FallbackMethods) == 0 || p.FallbackMethods[len(p.FallbackMethods)-1].Method != "manual_token" {
			t.Fatalf("非 S3 网盘 %s 必须将 manual_token 作为末尾备选: %+v", p.Driver, p.FallbackMethods)
		}
	}
	if mResp, mRaw := doAPI(http.MethodPost, "/api/drives/connect/start", map[string]any{
		"driver":     "BaiduNetdisk",
		"method":     "manual_token",
		"auto_mount": false,
		"addition": map[string]any{
			"auth_mode": "web_cookie",
			"bduss":     "manual-bduss-fallback-test-value-01",
		},
	}); mResp.StatusCode != http.StatusOK {
		t.Fatalf("默认状态也应允许使用 manual_token 作为备选接入，实际=%d %s", mResp.StatusCode, string(mRaw))
	}
	if dmResp, _ := doAPI(http.MethodPost, "/api/settings/developer-mode", map[string]any{"enabled": true}); dmResp.StatusCode != http.StatusOK {
		t.Fatalf("开启开发者模式失败: %d", dmResp.StatusCode)
	}
	_, _ = doAPI(http.MethodPost, "/api/settings/developer-mode", map[string]any{"enabled": false})

	// 2. 移动云盘 139Yun：脱离页面 JS 可见性，仅通过 WebView2 HttpOnly 多域 Cookie 快照完成提取并设预设目录。
	s139Resp, s139Raw := doAPI(http.MethodPost, "/api/drives/connect/start", map[string]any{
		"driver":     "139Yun",
		"method":     "webview_scan",
		"label":      "工作移动盘",
		"root_dir":   `工作资料\2026`,
		"auto_mount": false,
	})
	if s139Resp.StatusCode != http.StatusOK {
		t.Fatalf("start 139Yun connect 失败: %d %s", s139Resp.StatusCode, string(s139Raw))
	}
	var s139DTO DriveConnectSessionDTO
	_ = json.Unmarshal(s139Raw, &s139DTO)
	spec139 := lastSpec()
	if !strings.Contains(strings.Join(spec139.CaptureOrigins, ","), "mail.10086.cn") {
		t.Fatalf("139Yun LoginHelperSpec 缺少 mail.10086.cn 巡检域: %+v", spec139.CaptureOrigins)
	}

	rmKeySecret := "rmkey-httponly-139-secret-9988"
	cmSecret := "coremail-httponly-139-secret-7766"
	ipc139Resp, ipc139Raw := postIPC(spec139.DeliverURL, spec139.IPCKey, map[string]any{
		"native_capture": true,
		"capture_source": "webview2_com_cookies",
		"provider":       "139Yun",
		"source_url":     "https://yun.139.com/w/",
		"cookies": []map[string]any{
			{"name": "RMKEY", "value": rmKeySecret, "domain": "mail.10086.cn", "http_only": true, "secure": true},
			{"name": "Coremail", "value": cmSecret, "domain": ".mail.10086.cn", "http_only": true},
			{"name": "ud_id", "value": "udid-99887766", "domain": "yun.139.com", "http_only": true},
			{"name": "ORCHES-I-ACCOUNT", "value": "13800138000", "domain": "yun.139.com"},
		},
	})
	if ipc139Resp.StatusCode != http.StatusOK {
		t.Fatalf("139Yun IPC 回传 HttpOnly Cookie 失败: %d %s", ipc139Resp.StatusCode, string(ipc139Raw))
	}
	st139Resp, st139Raw := doAPI(http.MethodGet, "/api/drives/connect/"+s139DTO.ConnectID+"/status", nil)
	if st139Resp.StatusCode != http.StatusOK {
		t.Fatalf("查询 139Yun 连接状态失败: %d", st139Resp.StatusCode)
	}
	if strings.Contains(string(st139Raw), rmKeySecret) || strings.Contains(string(st139Raw), cmSecret) {
		t.Fatalf("状态接口泄漏明文 Cookie: %s", string(st139Raw))
	}
	var st139DTO DriveConnectSessionDTO
	_ = json.Unmarshal(st139Raw, &st139DTO)
	if st139DTO.State != "confirmed" || st139DTO.AccountID == "" {
		t.Fatalf("139Yun 期望已确认加密入库，实际=%+v", st139DTO)
	}
	cred139, _ := st.GetCredential(ctx, st139DTO.AccountID)
	plain139, err := v.OpenCredential(st139DTO.AccountID, cred139.Cipher, cred139.Nonce)
	if err != nil {
		t.Fatalf("Vault 解封 139Yun 凭据失败: %v", err)
	}
	defer vault.WipeBytes(plain139)
	var add139 map[string]any
	_ = json.Unmarshal(plain139, &add139)
	if mc, _ := add139["mail_cookies"].(string); !strings.Contains(mc, rmKeySecret) || !strings.Contains(mc, cmSecret) {
		t.Fatalf("139Yun 密文块应完整保留 HttpOnly Cookie: %+v", add139)
	}
	if add139["user_domain_id"] != "udid-99887766" || add139["root_folder_id"] != "/工作资料/2026" {
		t.Fatalf("139Yun user_domain_id 或 preset root_dir 不符: %+v", add139)
	}

	// 验证 139Yun 原生 RequestHeaders Basic Authorization 提取能力。
	basic139 := base64.StdEncoding.EncodeToString([]byte("13800138000:secret-token-xyz"))
	ext139, _, ok139 := ExtractCredentialFromNativeCapture("139Yun", NativeCaptureEvent{
		Provider:       "139Yun",
		RequestHeaders: map[string]string{"Authorization": "Basic " + basic139},
		Cookies:        []NativeCapturedCookie{{Name: "ud_id", Value: "ud-req-1", Domain: "yun.139.com", HTTPOnly: true}},
	})
	if !ok139 || ext139["authorization"] != basic139 || ext139["user_domain_id"] != "ud-req-1" {
		t.Fatalf("139Yun 原生请求头提取失败: ok=%v ext=%+v", ok139, ext139)
	}

	// 3. 联通云盘 WoPan：HttpOnly Cookie 与原生 ResponseBody JSON 提取校验。
	sWpResp, sWpRaw := doAPI(http.MethodPost, "/api/drives/connect/start", map[string]any{
		"driver":     "WoPan",
		"method":     "webview_scan",
		"auto_mount": false,
	})
	if sWpResp.StatusCode != http.StatusOK {
		t.Fatalf("start WoPan connect 失败: %d %s", sWpResp.StatusCode, string(sWpRaw))
	}
	var sWpDTO DriveConnectSessionDTO
	_ = json.Unmarshal(sWpRaw, &sWpDTO)
	specWp := lastSpec()

	wpAccessSecret := "wp_httponly_access_1234567890"
	wpRefreshSecret := "wp_httponly_refresh_09876543"
	if resp, raw := postIPC(specWp.DeliverURL, specWp.IPCKey, map[string]any{
		"native_capture": true,
		"capture_source": "webview2_com_cookies",
		"provider":       "WoPan",
		"source_url":     "https://pan.wo.cn/",
		"cookies": []map[string]any{
			{"name": "access_token", "value": wpAccessSecret, "domain": "pan.wo.cn", "http_only": true, "secure": true},
			{"name": "refresh_token", "value": wpRefreshSecret, "domain": ".wopan.com.cn", "http_only": true},
		},
	}); resp.StatusCode != http.StatusOK {
		t.Fatalf("WoPan IPC 回传失败: %d %s", resp.StatusCode, string(raw))
	}
	_, stWpRaw := doAPI(http.MethodGet, "/api/drives/connect/"+sWpDTO.ConnectID+"/status", nil)
	if strings.Contains(string(stWpRaw), wpAccessSecret) || strings.Contains(string(stWpRaw), wpRefreshSecret) {
		t.Fatalf("WoPan 状态响应泄漏明文令牌: %s", string(stWpRaw))
	}
	var stWpDTO DriveConnectSessionDTO
	_ = json.Unmarshal(stWpRaw, &stWpDTO)
	if stWpDTO.State != "confirmed" || stWpDTO.AccountID == "" {
		t.Fatalf("WoPan 应已确认入库，实际=%+v", stWpDTO)
	}
	credWp, _ := st.GetCredential(ctx, stWpDTO.AccountID)
	plainWp, _ := v.OpenCredential(stWpDTO.AccountID, credWp.Cipher, credWp.Nonce)
	defer vault.WipeBytes(plainWp)
	var addWp map[string]any
	_ = json.Unmarshal(plainWp, &addWp)
	if addWp["access_token"] != wpAccessSecret || addWp["refresh_token"] != wpRefreshSecret {
		t.Fatalf("WoPan 密封令牌不符: %+v", addWp)
	}

	extWp, _, okWp := ExtractCredentialFromNativeCapture("WoPan", NativeCaptureEvent{
		Provider:     "WoPan",
		ResponseBody: `{"STATUS":"200","RSP":{"ACCESS_TOKEN":"wopan_body_access_token_998877","REFRESH_TOKEN":"wopan_body_refresh_1122"}}`,
	})
	if !okWp || extWp["access_token"] != "wopan_body_access_token_998877" || extWp["refresh_token"] != "wopan_body_refresh_1122" {
		t.Fatalf("WoPan ResponseBody 提取失败: ok=%v ext=%+v", okWp, extWp)
	}

	// 4. 阿里云盘 AliyundriveOpen：D-010 拦截校验 + HttpOnly Cookie + bizExt base64 响应体捕获。
	if noOptResp, _ := doAPI(http.MethodPost, "/api/drives/connect/start", map[string]any{
		"driver":           "AliyundriveOpen",
		"method":           "webview_scan",
		"use_online_api":   false,
		"use_web_fallback": true,
	}); noOptResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("阿里云盘未同意在线续期且无自建凭据应被 D-010 拒绝(400)，实际=%d", noOptResp.StatusCode)
	}

	// Case A: HttpOnly Cookie + explicit D-010 opt-in
	sAliResp, sAliRaw := doAPI(http.MethodPost, "/api/drives/connect/start", map[string]any{
		"driver":           "AliyundriveOpen",
		"method":           "webview_scan",
		"use_online_api":   true,
		"use_web_fallback": true,
		"auto_mount":       false,
	})
	if sAliResp.StatusCode != http.StatusOK {
		t.Fatalf("start AliyundriveOpen web fallback 失败: %d %s", sAliResp.StatusCode, string(sAliRaw))
	}
	var sAliDTO DriveConnectSessionDTO
	_ = json.Unmarshal(sAliRaw, &sAliDTO)
	specAli := lastSpec()
	if specAli.TargetURL != "https://www.alipan.com/" {
		t.Fatalf("阿里云盘网页兜底应指向 alipan.com，实际=%s", specAli.TargetURL)
	}

	aliCookieSecret := "ali_httponly_refresh_token_abcdef123456"
	if resp, raw := postIPC(specAli.DeliverURL, specAli.IPCKey, map[string]any{
		"native_capture": true,
		"capture_source": "webview2_com_cookies",
		"provider":       "AliyundriveOpen",
		"source_url":     "https://www.alipan.com/",
		"cookies": []map[string]any{
			{"name": "pds_refresh_token", "value": aliCookieSecret, "domain": "alipan.com", "http_only": true, "secure": true},
		},
	}); resp.StatusCode != http.StatusOK {
		t.Fatalf("AliyundriveOpen HttpOnly Cookie 回传失败: %d %s", resp.StatusCode, string(raw))
	}
	_, stAliRaw := doAPI(http.MethodGet, "/api/drives/connect/"+sAliDTO.ConnectID+"/status", nil)
	if strings.Contains(string(stAliRaw), aliCookieSecret) {
		t.Fatalf("阿里云盘状态响应泄漏明文 refresh_token: %s", string(stAliRaw))
	}
	var stAliDTO DriveConnectSessionDTO
	_ = json.Unmarshal(stAliRaw, &stAliDTO)
	if stAliDTO.State != "confirmed" || stAliDTO.AccountID == "" {
		t.Fatalf("阿里云盘状态应为 confirmed，实际=%+v", stAliDTO)
	}
	credAli, _ := st.GetCredential(ctx, stAliDTO.AccountID)
	plainAli, _ := v.OpenCredential(stAliDTO.AccountID, credAli.Cipher, credAli.Nonce)
	defer vault.WipeBytes(plainAli)
	var addAli map[string]any
	_ = json.Unmarshal(plainAli, &addAli)
	if addAli["refresh_token"] != aliCookieSecret || addAli["use_online_api"] != true {
		t.Fatalf("阿里云盘 Vault 密封参数不符: %+v", addAli)
	}

	// Case B: bizExt base64 响应体捕获 + 自建凭据（关闭在线续期）。
	sAliSelfResp, sAliSelfRaw := doAPI(http.MethodPost, "/api/drives/connect/start", map[string]any{
		"driver":           "AliyundriveOpen",
		"method":           "webview_scan",
		"use_online_api":   false,
		"use_web_fallback": true,
		"client_id":        "self-ali-cid",
		"client_secret":    "self-ali-csec",
		"auto_mount":       false,
	})
	if sAliSelfResp.StatusCode != http.StatusOK {
		t.Fatalf("start AliyundriveOpen self-oauth 失败: %d %s", sAliSelfResp.StatusCode, string(sAliSelfRaw))
	}
	var sAliSelfDTO DriveConnectSessionDTO
	_ = json.Unmarshal(sAliSelfRaw, &sAliSelfDTO)
	specAliSelf := lastSpec()
	aliBizRefresh := "ali_bizext_refresh_token_xyz987654321"
	bizJSON := fmt.Sprintf(`{"pds_login_result":{"refreshToken":%q,"nickName":"13911112222"}}`, aliBizRefresh)
	bodyEnvelope, _ := json.Marshal(map[string]any{
		"content": map[string]any{
			"data": map[string]any{
				"bizExt": base64.StdEncoding.EncodeToString([]byte(bizJSON)),
			},
		},
	})
	if resp, raw := postIPC(specAliSelf.DeliverURL, specAliSelf.IPCKey, map[string]any{
		"native_capture": true,
		"capture_source": "webview2_com_body",
		"provider":       "AliyundriveOpen",
		"source_url":     "https://auth.alipan.com/v2/oauth/token",
		"response_body":  string(bodyEnvelope),
	}); resp.StatusCode != http.StatusOK {
		t.Fatalf("AliyundriveOpen bizExt 捕获回传失败: %d %s", resp.StatusCode, string(raw))
	}
	_, stAliSelfRaw := doAPI(http.MethodGet, "/api/drives/connect/"+sAliSelfDTO.ConnectID+"/status", nil)
	var stAliSelfDTO DriveConnectSessionDTO
	_ = json.Unmarshal(stAliSelfRaw, &stAliSelfDTO)
	if stAliSelfDTO.State != "confirmed" || stAliSelfDTO.AccountID == "" {
		t.Fatalf("AliyundriveOpen self-oauth 状态应为 confirmed: %+v", stAliSelfDTO)
	}
	credAliSelf, _ := st.GetCredential(ctx, stAliSelfDTO.AccountID)
	plainAliSelf, _ := v.OpenCredential(stAliSelfDTO.AccountID, credAliSelf.Cipher, credAliSelf.Nonce)
	defer vault.WipeBytes(plainAliSelf)
	var addAliSelf map[string]any
	_ = json.Unmarshal(plainAliSelf, &addAliSelf)
	if addAliSelf["refresh_token"] != aliBizRefresh || addAliSelf["use_online_api"] != false || addAliSelf["client_id"] != "self-ali-cid" {
		t.Fatalf("AliyundriveOpen self-oauth 密封凭据不符: %+v", addAliSelf)
	}

	// 5. 预设目录验证 /api/drives/connect/validate-dir。
	for _, badDir := range []string{"../secret", `C:\Users`, "/ok/../../bad"} {
		bResp, _ := doAPI(http.MethodPost, "/api/drives/connect/validate-dir", map[string]any{
			"driver":   "BaiduNetdisk",
			"root_dir": badDir,
		})
		if bResp.StatusCode != http.StatusBadRequest {
			t.Fatalf("非法路径 %q 期望 400，实际=%d", badDir, bResp.StatusCode)
		}
	}

	fakeDrv := fakedriver.New("acc-fake-val", "fake", nil)
	_ = fakeDrv.MakeDir(ctx, "/", "工作资料")
	_ = fakeDrv.Put(ctx, "/", "hello.txt", strings.NewReader("hi"), 2, time.Now())
	fakeCipher, fakeNonce, _ := v.SealCredential("acc-fake-val", []byte("{}"))
	_ = st.SaveAccountWithCredential(ctx, store.Account{
		ID:            "acc-fake-val",
		Driver:        "fake",
		PrimaryDriver: "fake",
		Label:         "TestFake",
		Status:        "ok",
	}, store.Credential{
		AccountID: "acc-fake-val",
		Cipher:    fakeCipher,
		Nonce:     fakeNonce,
	})
	mgr.RegisterCustomDriver("acc-fake-val", fakeDrv)

	vOkResp, vOkRaw := doAPI(http.MethodPost, "/api/drives/connect/validate-dir", map[string]any{
		"account_id": "acc-fake-val",
		"root_dir":   `工作资料\`,
	})
	if vOkResp.StatusCode != http.StatusOK || !strings.Contains(string(vOkRaw), `"/工作资料"`) || !strings.Contains(string(vOkRaw), `"is_dir":true`) {
		t.Fatalf("校验有效目录失败: %d %s", vOkResp.StatusCode, string(vOkRaw))
	}
	vFileResp, _ := doAPI(http.MethodPost, "/api/drives/connect/validate-dir", map[string]any{
		"account_id": "acc-fake-val",
		"root_dir":   "/hello.txt",
	})
	if vFileResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("将文件当预设目录校验应返回 400，实际=%d", vFileResp.StatusCode)
	}
}

func TestDriveBreadcrumbRootLabel(t *testing.T) {
	cases := []struct {
		mounted bool
		letter  string
		want    string
	}{
		{mounted: true, letter: "r:", want: `R:\`},
		{mounted: true, letter: `Z:\`, want: `Z:\`},
		{mounted: true, letter: "/mnt/rockpan/", want: "/mnt/rockpan"},
		{mounted: false, letter: "R:", want: "/"},
		{mounted: false, letter: "", want: "/"},
	}
	for _, tc := range cases {
		if got := driveBreadcrumbRootLabel(tc.mounted, tc.letter); got != tc.want {
			t.Fatalf("driveBreadcrumbRootLabel(%v, %q) = %q, want %q", tc.mounted, tc.letter, got, tc.want)
		}
	}
}

func TestTianyiActiveMountLetterSyncAndAutoMountFlag(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	st, err := store.Open(ctx, filepath.Join(tmp, "mount-sync.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })

	vl := vault.New(nil)
	env, _ := vl.InitNew("")
	_ = st.SaveVaultMeta(ctx, store.VaultMeta{
		HasMasterPwd: env.HasMasterPwd,
		WrappedDEK:   env.WrappedDEK,
		Nonce:        env.Nonce,
		Salt:         env.Salt,
	})
	mgr, err := driver.NewManager(driver.ManagerConfig{
		DataDir: tmp,
		TempDir: tmp,
		Store:   st,
		Vault:   vl,
	})
	if err != nil {
		t.Fatal(err)
	}
	vInst := vfs.New(vfs.Config{StagingDir: filepath.Join(tmp, "staging")})
	fakePlat := newFakeMountPlatform()

	accID := "acc-189-sync"
	cipher, nonce, _ := vl.SealCredential(accID, []byte("{}"))
	_ = st.SaveAccountWithCredential(ctx, store.Account{
		ID:            accID,
		Driver:        "189CloudPC",
		PrimaryDriver: "189CloudPC",
		Label:         "天翼云盘-sync",
		Status:        "ok",
	}, store.Credential{AccountID: accID, Cipher: cipher, Nonce: nonce})
	fake189 := fakedriver.New(accID, "189CloudPC", nil)
	_ = fake189.MakeDir(ctx, "/", "文档")
	mgr.RegisterCustomDriver(accID, fake189)

	// 写入两个挂载记录：旧记录未挂载且无盘符，新记录对应 VFSPath 且已在 Platform 激活 Z:。
	oldM := store.Mount{ID: "mnt-old-empty", AccountID: accID, VFSPath: "/drive-old", Profile: vfs.ProfileStream, LinkMode: "auto", CreatedAt: 100}
	activeM := store.Mount{ID: "mnt-active-z", AccountID: accID, VFSPath: "/drive-active", Letter: "Z:", Profile: vfs.ProfileStream, LinkMode: "auto", AutoMount: true, CreatedAt: 200}
	_ = st.SaveMount(ctx, oldM)
	_ = st.SaveMount(ctx, activeM)
	if _, err := fakePlat.Mount(ctx, platform.MountRequest{MountID: activeM.ID, Letter: "Z:", VFSPath: activeM.VFSPath}); err != nil {
		t.Fatal(err)
	}
	// VFS 故意绑定一个没有 Letter 的副本，检验 resolveActiveMountState 能从 Platform 实时补齐 Z:。
	noLetterBind := activeM
	noLetterBind.Letter = ""
	if err := vInst.Mount(noLetterBind, fake189); err != nil {
		t.Fatal(err)
	}

	srv, err := NewServer(Config{
		ListenAddr: "127.0.0.1:0",
		Store:      st,
		Vault:      vl,
		DriverMgr:  mgr,
		VFS:        vInst,
		Platform:   fakePlat,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Close(ctx) })

	srv.SetAutoMountInProgress(true)

	cli := &http.Client{}
	call := func(path string) []byte {
		req, _ := http.NewRequest(http.MethodGet, srv.BaseURL()+path, nil)
		req.Header.Set("Authorization", "Bearer "+srv.AuthKey())
		req.Header.Set("X-RockPan-Client", "webview")
		resp, rErr := cli.Do(req)
		if rErr != nil {
			t.Fatal(rErr)
		}
		b, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		return b
	}

	drvRaw := call("/api/drives")
	var drvList struct {
		AutoMountInProgress bool             `json:"auto_mount_in_progress"`
		Drives              []DriveEntityDTO `json:"drives"`
	}
	_ = json.Unmarshal(drvRaw, &drvList)
	if !drvList.AutoMountInProgress || len(drvList.Drives) != 1 || !drvList.Drives[0].Mounted || drvList.Drives[0].Letter != "Z:" {
		t.Fatalf("GET /api/drives 应优先选择活动挂载 Z: 并暴露 auto_mount_in_progress=true，实际=%+v", drvList)
	}

	srv.SetAutoMountInProgress(false)
	drvRaw2 := call("/api/drives")
	_ = json.Unmarshal(drvRaw2, &drvList)
	if drvList.AutoMountInProgress {
		t.Fatalf("SetAutoMountInProgress(false) 后期望 auto_mount_in_progress=false")
	}

	filesRaw := call("/api/drives/" + accID + "/files?path=%2F")
	var filesRes struct {
		Mounted     bool                `json:"mounted"`
		Letter      string              `json:"letter"`
		Breadcrumbs []BrowserBreadcrumb `json:"breadcrumbs"`
	}
	_ = json.Unmarshal(filesRaw, &filesRes)
	if !filesRes.Mounted || filesRes.Letter != "Z:" || len(filesRes.Breadcrumbs) == 0 || filesRes.Breadcrumbs[0].Label != `Z:\` {
		t.Fatalf("GET /api/drives/{id}/files 应从 Platform 实时补齐盘符 Z:\\，实际=%+v", filesRes)
	}
}

func TestVersionMetadataExposedInVaultAndPreflight(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	st, err := store.Open(ctx, filepath.Join(tmp, "ver_meta.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	vl := vault.New(nil)
	env, err := vl.InitNew("")
	if err != nil {
		t.Fatal(err)
	}
	_ = st.SaveVaultMeta(ctx, store.VaultMeta{
		HasMasterPwd: env.HasMasterPwd,
		WrappedDEK:   env.WrappedDEK,
		Nonce:        env.Nonce,
		Salt:         env.Salt,
	})

	srv, err := NewServer(Config{
		ListenAddr: "127.0.0.1:0",
		Store:      st,
		Vault:      vl,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Close(ctx) })

	cli := &http.Client{}
	getEndpoint := func(ep string) (int, []byte) {
		req, _ := http.NewRequest(http.MethodGet, srv.BaseURL()+ep, nil)
		req.Header.Set("Authorization", "Bearer "+srv.AuthKey())
		req.Header.Set("X-RockPan-Client", "webview")
		resp, rErr := cli.Do(req)
		if rErr != nil {
			t.Fatal(rErr)
		}
		b, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		return resp.StatusCode, b
	}

	wantVer := version.Current().Version
	wantCommit := version.Current().Commit

	vCode, vBody := getEndpoint("/api/vault/status")
	if vCode != http.StatusOK {
		t.Fatalf("GET /api/vault/status 期望 200，实际=%d body=%s", vCode, string(vBody))
	}
	var stDTO VaultStatusDTO
	_ = json.Unmarshal(vBody, &stDTO)
	if stDTO.AppVersion != wantVer || stDTO.GitCommit == "" || stDTO.GitCommit != wantCommit {
		t.Fatalf("/api/vault/status 版本元数据不匹配: want=(%s,%s) got=(%s,%s)", wantVer, wantCommit, stDTO.AppVersion, stDTO.GitCommit)
	}

	pCode, pBody := getEndpoint("/api/preflight")
	if pCode != http.StatusOK {
		t.Fatalf("GET /api/preflight 期望 200，实际=%d body=%s", pCode, string(pBody))
	}
	var pf struct {
		AppVersion string `json:"app_version"`
		GitCommit  string `json:"git_commit"`
	}
	_ = json.Unmarshal(pBody, &pf)
	if pf.AppVersion != wantVer || pf.GitCommit == "" || pf.GitCommit != wantCommit {
		t.Fatalf("/api/preflight 版本元数据不匹配: want=(%s,%s) got=(%s,%s)", wantVer, wantCommit, pf.AppVersion, pf.GitCommit)
	}
}

func TestBuildMountIssueHintDeduplicatesRestartService(t *testing.T) {
	hint := buildMountIssueHint(platform.PreflightReport{
		OS:              "windows",
		Ready:           false,
		WinFspInstalled: false,
		Items: []platform.PreflightItem{
			{
				Key:           "webclient_service",
				Status:        platform.StatusErr,
				FixPowerShell: `Set-Service -Name WebClient -StartupType Manual; Restart-Service -Name WebClient -Force`,
			},
			{
				Key:           "mrxdav_driver",
				Status:        platform.StatusErr,
				FixPowerShell: `Set-Service -Name MRxDAV -StartupType Manual; Start-Service -Name MRxDAV; Restart-Service -Name WebClient -Force`,
			},
		},
	})
	if hint == nil || !hint.NeedFix {
		t.Fatalf("expected non-nil NeedFix hint, got %+v", hint)
	}
	if cnt := strings.Count(hint.FixPowerShell, "Restart-Service -Name WebClient -Force"); cnt != 1 {
		t.Fatalf("expected Restart-Service exactly once, got %d in %q", cnt, hint.FixPowerShell)
	}
	if !strings.HasSuffix(hint.FixPowerShell, "Restart-Service -Name WebClient -Force") {
		t.Fatalf("expected Restart-Service at end of merged script, got %q", hint.FixPowerShell)
	}
}

func TestAndroidNativeClientAuth(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	st, err := store.Open(ctx, filepath.Join(tmp, "rockpan.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	v := vault.New(nil)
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
	mgr, err := driver.NewManager(driver.ManagerConfig{DataDir: tmp, TempDir: tmp, Store: st, Vault: v})
	if err != nil {
		t.Fatal(err)
	}
	vfsInst := vfs.New(vfs.Config{StagingDir: tmp})
	gwSrv, err := gw.NewServer(gw.Config{ListenAddr: "127.0.0.1:0", VFS: vfsInst})
	if err != nil {
		t.Fatal(err)
	}
	_ = gwSrv.Start()
	defer gwSrv.Close(ctx)

	srv, err := NewServer(Config{
		ListenAddr: "127.0.0.1:0",
		Store:      st,
		Vault:      v,
		DriverMgr:  mgr,
		VFS:        vfsInst,
		Gateway:    gwSrv,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	defer srv.Close(ctx)

	cli := &http.Client{Timeout: 5 * time.Second}
	cases := []struct {
		name       string
		method     string
		path       string
		clientHdr  string
		bearer     string
		origin     string
		wantStatus int
	}{
		{"valid_get", http.MethodGet, "/api/vault/status", "android-native", srv.AuthKey(), "", http.StatusOK},
		// 未设置主密码时 handleVaultLock 返回 400（而非 401），证明已通过鉴权进入业务处理器。
		{"valid_post_no_origin", http.MethodPost, "/api/vault/lock", "android-native", srv.AuthKey(), "", http.StatusBadRequest},
		{"bad_origin_post", http.MethodPost, "/api/vault/lock", "android-native", srv.AuthKey(), "https://evil.example.com", http.StatusUnauthorized},
		{"unknown_client_header", http.MethodGet, "/api/vault/status", "other-app", srv.AuthKey(), "", http.StatusUnauthorized},
		{"missing_client_header", http.MethodGet, "/api/vault/status", "", srv.AuthKey(), "", http.StatusUnauthorized},
		{"invalid_bearer", http.MethodGet, "/api/vault/status", "android-native", "wrong-key", "", http.StatusUnauthorized},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req, err := http.NewRequest(tc.method, srv.BaseURL()+tc.path, nil)
			if err != nil {
				t.Fatal(err)
			}
			if tc.bearer != "" {
				req.Header.Set("Authorization", "Bearer "+tc.bearer)
			}
			if tc.clientHdr != "" {
				req.Header.Set("X-RockPan-Client", tc.clientHdr)
			}
			if tc.origin != "" {
				req.Header.Set("Origin", tc.origin)
			}
			resp, err := cli.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			_ = resp.Body.Close()
			if resp.StatusCode != tc.wantStatus {
				t.Fatalf("%s: want status %d, got %d", tc.name, tc.wantStatus, resp.StatusCode)
			}
		})
	}
}

func TestBatchMountDrivesAPI(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	st, err := store.Open(ctx, filepath.Join(tmp, "batch_mount.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()

	memSeal, err := vault.NewMemorySealer()
	if err != nil {
		t.Fatal(err)
	}
	v := vault.New(memSeal)
	env, err := v.InitNew("")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SaveVaultMeta(ctx, store.VaultMeta{
		HasMasterPwd: env.HasMasterPwd,
		WrappedDEK:   env.WrappedDEK,
		Nonce:        env.Nonce,
		Salt:         env.Salt,
	}); err != nil {
		t.Fatal(err)
	}
	mgr, err := driver.NewManager(driver.ManagerConfig{DataDir: tmp, TempDir: tmp, Store: st, Vault: v})
	if err != nil {
		t.Fatal(err)
	}
	vfsInst := vfs.New(vfs.Config{StagingDir: filepath.Join(tmp, "vfs")})
	gwSrv, err := gw.NewServer(gw.Config{ListenAddr: "127.0.0.1:0", VFS: vfsInst})
	if err != nil {
		t.Fatal(err)
	}
	if err := gwSrv.Start(); err != nil {
		t.Fatal(err)
	}
	defer gwSrv.Close(ctx)

	plat := newS801MockPlatform()
	acc1 := store.Account{ID: "acc-batch-1", Driver: "BaiduNetdisk", Label: "批量盘1", PrimaryDriver: "BaiduNetdisk", Status: "ok"}
	acc2 := store.Account{ID: "acc-batch-2", Driver: "Quark", Label: "批量盘2", PrimaryDriver: "Quark", Status: "ok"}
	for _, acc := range []store.Account{acc1, acc2} {
		c, n, sErr := v.SealCredential(acc.ID, []byte(`{"token":"mock"}`))
		if sErr != nil {
			t.Fatal(sErr)
		}
		if sErr := st.SaveAccountWithCredential(ctx, acc, store.Credential{AccountID: acc.ID, Cipher: c, Nonce: n}); sErr != nil {
			t.Fatal(sErr)
		}
		mgr.RegisterCustomDriver(acc.ID, fakedriver.New(acc.ID, acc.Driver, nil))
	}
	if err := st.SaveMount(ctx, store.Mount{
		ID:        "mnt-batch-1",
		AccountID: acc1.ID,
		VFSPath:   "/batch-1",
		Letter:    "W:",
		Profile:   "stream",
		AutoMount: true,
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveMount(ctx, store.Mount{
		ID:        "mnt-batch-2",
		AccountID: acc2.ID,
		VFSPath:   "/batch-2",
		Letter:    "",
		Profile:   "stream",
		AutoMount: false,
	}); err != nil {
		t.Fatal(err)
	}

	srv, err := NewServer(Config{
		ListenAddr: "127.0.0.1:0",
		Store:      st,
		Vault:      v,
		DriverMgr:  mgr,
		VFS:        vfsInst,
		Gateway:    gwSrv,
		Platform:   plat,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	defer srv.Close(ctx)

	cli := &http.Client{Timeout: 5 * time.Second}
	doJSON := func(method, path string, body any) (int, []byte) {
		var r io.Reader
		if body != nil {
			b, mErr := json.Marshal(body)
			if mErr != nil {
				t.Fatal(mErr)
			}
			r = bytes.NewReader(b)
		}
		req, nErr := http.NewRequest(method, srv.BaseURL()+path, r)
		if nErr != nil {
			t.Fatal(nErr)
		}
		req.Header.Set("Authorization", "Bearer "+srv.AuthKey())
		req.Header.Set("X-RockPan-Client", "android-native")
		req.Header.Set("Content-Type", "application/json")
		resp, dErr := cli.Do(req)
		if dErr != nil {
			t.Fatal(dErr)
		}
		defer func() { _ = resp.Body.Close() }()
		raw, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, raw
	}

	// GET -> 405, 非法 action -> 400
	if code, _ := doJSON(http.MethodGet, "/api/drives/mount-batch", nil); code != http.StatusMethodNotAllowed {
		t.Fatalf("GET mount-batch 期望 405，实际 %d", code)
	}
	if code, _ := doJSON(http.MethodPost, "/api/drives/mount-batch", map[string]any{"action": "bogus"}); code != http.StatusBadRequest {
		t.Fatalf("非法 action 期望 400，实际 %d", code)
	}

	// 仅挂载 auto_mount=true
	code, raw := doJSON(http.MethodPost, "/api/drives/mount-batch", map[string]any{
		"action":          "mount_all",
		"only_auto_mount": true,
	})
	if code != http.StatusOK {
		t.Fatalf("mount_all(auto) 期望 200，实际 %d: %s", code, string(raw))
	}
	var r1 BatchMountResult
	if err := json.Unmarshal(raw, &r1); err != nil {
		t.Fatal(err)
	}
	if r1.Succeeded != 1 || r1.Skipped != 1 || r1.Failed != 0 {
		t.Fatalf("mount_all(auto) 统计异常: %+v", r1)
	}

	// 再次全量挂载：已挂载的跳过，未挂载的补齐并自动分配不冲突盘符
	code2, raw2 := doJSON(http.MethodPost, "/api/drives/mount-batch", map[string]any{
		"action":          "mount_all",
		"only_auto_mount": false,
	})
	if code2 != http.StatusOK {
		t.Fatalf("mount_all(all) 期望 200，实际 %d: %s", code2, string(raw2))
	}
	var r2 BatchMountResult
	if err := json.Unmarshal(raw2, &r2); err != nil {
		t.Fatal(err)
	}
	if r2.Succeeded != 1 || r2.Skipped != 1 || r2.Failed != 0 {
		t.Fatalf("mount_all(all) 统计异常: %+v", r2)
	}
	if got := plat.ListActiveMounts(); len(got) != 2 || strings.EqualFold(got[0].Letter, got[1].Letter) {
		t.Fatalf("期望 2 个不冲突盘符，实际 %+v", got)
	}

	// 一键全部卸载（同步卸载平台与 VFS）
	code3, raw3 := doJSON(http.MethodPost, "/api/drives/mount-batch", map[string]any{
		"action": "unmount_all",
	})
	if code3 != http.StatusOK {
		t.Fatalf("unmount_all 期望 200，实际 %d: %s", code3, string(raw3))
	}
	var r3 BatchMountResult
	if err := json.Unmarshal(raw3, &r3); err != nil {
		t.Fatal(err)
	}
	if r3.Succeeded != 2 || r3.Failed != 0 {
		t.Fatalf("unmount_all 期望卸载 2 个盘符，实际 %+v", r3)
	}
	if got := plat.ListActiveMounts(); len(got) != 0 {
		t.Fatalf("期望平台已全部卸载，实际 %+v", got)
	}
	if got := vfsInst.ListMounts(); len(got) != 0 {
		t.Fatalf("期望 VFS 已全部卸载，实际 %+v", got)
	}
}

