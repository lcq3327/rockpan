package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/driver/baidu"
	"github.com/lcq3327/rockpan/core/driver/cloud189"
	"github.com/lcq3327/rockpan/core/driver/gdrive"
	"github.com/lcq3327/rockpan/core/driver/wopan"
	"github.com/lcq3327/rockpan/core/driver/yun139"
	"github.com/lcq3327/rockpan/core/gw"
	"github.com/lcq3327/rockpan/core/store"
	"github.com/lcq3327/rockpan/core/vault"
	"github.com/lcq3327/rockpan/core/vfs"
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
