package api

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lcq3327/rockpan/core/auth"
	"github.com/lcq3327/rockpan/core/store"
	"github.com/lcq3327/rockpan/core/vault"
)

func TestOAuthAppHandlersVaultSealingMaskingAndPriority(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	st, err := store.Open(ctx, filepath.Join(tmp, "oauth-apps.db"))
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
	call := func(method, path, body string) (int, []byte) {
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
			req.Header.Set("Content-Type", "application/json")
		}
		resp, err := cli.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		return resp.StatusCode, b
	}

	restoreEmpty := auth.SetOAuthDefaultsForTest(auth.OAuthDefaults{})
	defer restoreEmpty()

	// 1. 初始列表包含 BaiduNetdisk / AliyundriveOpen / GoogleDrive / Onedrive 且均未配置
	c1, b1 := call(http.MethodGet, "/api/settings/oauth-apps", "")
	if c1 != http.StatusOK {
		t.Fatalf("GET /api/settings/oauth-apps 失败: %d %s", c1, string(b1))
	}
	var list1 struct {
		Apps []OAuthAppStatusDTO `json:"apps"`
	}
	_ = json.Unmarshal(b1, &list1)
	if len(list1.Apps) != 4 {
		t.Fatalf("期望返回 4 个 OAuth 应用状态，实际=%d", len(list1.Apps))
	}
	for _, item := range list1.Apps {
		if item.Configured || item.BuiltIn {
			t.Fatalf("初始态不应已配置: %+v", item)
		}
	}

	// 2. 校验非法驱动与空参数返回 400
	if cBad, _ := call(http.MethodPost, "/api/settings/oauth-apps", `{"driver":"Quark","client_id":"cid","client_secret":"sec"}`); cBad != http.StatusBadRequest {
		t.Fatalf("非法驱动应返回 400，实际=%d", cBad)
	}
	if cBad2, _ := call(http.MethodPost, "/api/settings/oauth-apps", `{"driver":"AliyundriveOpen","client_id":"cid","client_secret":""}`); cBad2 != http.StatusBadRequest {
		t.Fatalf("空秘钥应返回 400，实际=%d", cBad2)
	}

	// 3. 保存阿里云盘自建应用凭据：接口和 SQLite pref 均不出现明文，Vault 用正确 AAD 可解封
	const (
		aliCID  = "ALI_SELF_CLIENT_ID_202699"
		aliCSec = "ALI_SELF_SECRET_NEVER_EXPOSE_9876"
	)
	cSave, bSave := call(http.MethodPost, "/api/settings/oauth-apps", `{"driver":"AliyundriveOpen","client_id":"`+aliCID+`","client_secret":"`+aliCSec+`"}`)
	if cSave != http.StatusOK {
		t.Fatalf("保存阿里云盘 OAuth 凭据失败: %d %s", cSave, string(bSave))
	}
	if strings.Contains(string(bSave), aliCID) || strings.Contains(string(bSave), aliCSec) {
		t.Fatalf("保存响应不可包含明文 client_id 或 client_secret: %s", string(bSave))
	}

	rawPref, err := st.GetPref(ctx, PrefOAuthAppPrefix+"AliyundriveOpen")
	if err != nil {
		t.Fatalf("读取 pref 失败: %v", err)
	}
	if strings.Contains(rawPref, aliCID) || strings.Contains(rawPref, aliCSec) {
		t.Fatalf("数据库 pref 明文泄漏凭据: %s", rawPref)
	}

	var prefEnv oauthAppPrefEnvelope
	_ = json.Unmarshal([]byte(rawPref), &prefEnv)
	cBlob, _ := base64.RawStdEncoding.DecodeString(prefEnv.CipherB64)
	nonce, _ := base64.RawStdEncoding.DecodeString(prefEnv.NonceB64)
	if _, wrongErr := v.OpenCredential(VaultOAuthAppAADPrefix+"BaiduNetdisk", cBlob, nonce); wrongErr == nil {
		t.Fatalf("使用错误 AAD 绝不应解密成功")
	}
	plain, openErr := v.OpenCredential(VaultOAuthAppAADPrefix+"AliyundriveOpen", cBlob, nonce)
	if openErr != nil {
		t.Fatalf("使用正确 AAD 解密失败: %v", openErr)
	}
	var sealed oauthAppSealedPayload
	_ = json.Unmarshal(plain, &sealed)
	if sealed.ClientID != aliCID || sealed.ClientSecret != aliCSec {
		t.Fatalf("解封出的凭据与保存不符: %+v", sealed)
	}

	// 4. 校验 built_in 标志与 Vault 优先覆盖顺序、删除后回退 built_in
	restoreInj := auth.SetOAuthDefaultsForTest(auth.OAuthDefaults{
		Google: auth.OAuthAppConfig{ClientID: "BUILTIN_GD_ID_001", ClientSecret: "BUILTIN_GD_SEC_001"},
	})
	defer restoreInj()

	cSaveGD, _ := call(http.MethodPost, "/api/settings/oauth-apps", `{"driver":"GoogleDrive","client_id":"VAULT_GD_ID_999","client_secret":"VAULT_GD_SEC_999"}`)
	if cSaveGD != http.StatusOK {
		t.Fatalf("保存 Google OAuth 失败: %d", cSaveGD)
	}
	resVault := srv.resolveOAuthAppCredentials(ctx, "GoogleDrive", "", "")
	defer resVault.Wipe()
	if resVault.Source != "vault" || resVault.ClientID != "VAULT_GD_ID_999" || string(resVault.ClientSecBuf) != "VAULT_GD_SEC_999" {
		t.Fatalf("期望优先命中 Vault 凭据，实际=%+v", resVault)
	}

	_, bList2 := call(http.MethodGet, "/api/settings/oauth-apps", "")
	if strings.Contains(string(bList2), "VAULT_GD_SEC_999") || strings.Contains(string(bList2), "BUILTIN_GD_SEC_001") {
		t.Fatalf("列表接口不可回传秘钥: %s", string(bList2))
	}

	cDel, bDel := call(http.MethodDelete, "/api/settings/oauth-apps/GoogleDrive", "")
	if cDel != http.StatusOK {
		t.Fatalf("删除 Google OAuth 失败: %d %s", cDel, string(bDel))
	}
	var delOut struct {
		App OAuthAppStatusDTO `json:"app"`
	}
	_ = json.Unmarshal(bDel, &delOut)
	if delOut.App.Configured || !delOut.App.BuiltIn {
		t.Fatalf("删除 Vault 后应保留 built_in=true 且 configured=false，实际=%+v", delOut.App)
	}

	resBuiltIn := srv.resolveOAuthAppCredentials(ctx, "GoogleDrive", "", "")
	defer resBuiltIn.Wipe()
	if resBuiltIn.Source != "builtin" || resBuiltIn.ClientID != "BUILTIN_GD_ID_001" {
		t.Fatalf("删除 Vault 后应平滑回退 builtin，实际=%+v", resBuiltIn)
	}
}
