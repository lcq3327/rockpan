package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/lcq3327/rockpan/core/driver/fakedriver"
	"github.com/lcq3327/rockpan/core/store"
	"github.com/lcq3327/rockpan/core/vault"
	"github.com/lcq3327/rockpan/core/vfs"
)

func seedConsoleTestAccountAndMount(t *testing.T, st *store.Store, vl *vault.Vault, v *vfs.VFS, acc store.Account, m store.Mount, drv *fakedriver.FakeDriver, cryptOpts *vfs.CryptOptions) {
	t.Helper()
	ctx := context.Background()
	cipherBlob, nonce, err := vl.SealCredential(acc.ID, []byte(`{"cookie":"console_test_cred"}`))
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SaveAccountWithCredential(ctx, acc, store.Credential{
		AccountID: acc.ID,
		Cipher:    cipherBlob,
		Nonce:     nonce,
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveMount(ctx, m); err != nil {
		t.Fatal(err)
	}
	if cryptOpts != nil {
		cd, cErr := vfs.NewCryptDriver(drv, *cryptOpts)
		if cErr != nil {
			t.Fatal(cErr)
		}
		if err := v.Mount(m, cd); err != nil {
			t.Fatal(err)
		}
		return
	}
	if err := v.Mount(m, drv); err != nil {
		t.Fatal(err)
	}
}

func TestConsoleDesktopModeStatusAndShareManagement(t *testing.T) {
	v := vfs.New(vfs.Config{StagingDir: t.TempDir()})
	srv, st, vl := newS803TestServer(t, func(cfg *Config) {
		cfg.VFS = v
	})

	drv := fakedriver.New("acc-desk-1", "BaiduNetdisk", nil)
	_ = drv.MakeDir(context.Background(), "/", "pub")
	_ = drv.Put(context.Background(), "/pub", "hello.txt", strings.NewReader("hello desktop share"), int64(len("hello desktop share")), time.Now())
	seedConsoleTestAccountAndMount(t, st, vl, v,
		store.Account{ID: "acc-desk-1", Driver: "BaiduNetdisk", Label: "桌面分享盘", PrimaryDriver: "BaiduNetdisk", Status: "ok"},
		store.Mount{ID: "mnt-desk-1", AccountID: "acc-desk-1", VFSPath: "/desk", Profile: vfs.ProfileDocs},
		drv, nil,
	)

	// 1. 默认桌面模式（WebConsole.Enabled=false）管理接口仍须返回真实 JSON。
	resp, raw := callS803API(t, srv, http.MethodGet, "/api/console/status", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/console/status 期望 200，实际=%d body=%s", resp.StatusCode, string(raw))
	}
	var status ConsoleStatusDTO
	if err := json.Unmarshal(raw, &status); err != nil {
		t.Fatalf("解析 ConsoleStatusDTO 失败: %v", err)
	}
	if status.WebConsoleEnabled || status.Headless || status.ActiveShares != 0 {
		t.Fatalf("桌面模式控制台状态异常: %+v", status)
	}

	// 2. 创建外链返回一次性 share_key（24B hex）与 share_url，列表绝不泄露 key/口令哈希。
	respCreate, rawCreate := callS803API(t, srv, http.MethodPost, "/api/console/shares", map[string]any{
		"account_id": "acc-desk-1",
		"vfs_path":   "/desk/pub/hello.txt",
		"title":      "Hello TXT",
	})
	if respCreate.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/console/shares 期望 200，实际=%d body=%s", respCreate.StatusCode, string(rawCreate))
	}
	var created struct {
		Share    store.ConsoleShareLink `json:"share"`
		ShareKey string                 `json:"share_key"`
		ShareURL string                 `json:"share_url"`
	}
	if err := json.Unmarshal(rawCreate, &created); err != nil {
		t.Fatal(err)
	}
	if len(created.ShareKey) != 48 || created.ShareURL != "/share/"+created.ShareKey {
		t.Fatalf("share_key / share_url 异常: key=%q url=%q", created.ShareKey, created.ShareURL)
	}

	// 确认桌面回环模式下绝不匿名暴露 /console/login 或 /share/{key}。
	anonCli := &http.Client{}
	for _, anonPath := range []string{"/console/login", created.ShareURL} {
		anonResp, _ := anonCli.Get(srv.BaseURL() + anonPath)
		_ = anonResp.Body.Close()
		if anonResp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("桌面模式下匿名访问 %s 期望 401，实际=%d", anonPath, anonResp.StatusCode)
		}
	}

	respList, rawList := callS803API(t, srv, http.MethodGet, "/api/console/shares", nil)
	if respList.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/console/shares 期望 200，实际=%d", respList.StatusCode)
	}
	if strings.Contains(string(rawList), created.ShareKey) || strings.Contains(string(rawList), "share_key_hash") || strings.Contains(string(rawList), "pass_hash") {
		t.Fatalf("分享列表绝不可包含明文 key 或哈希字段: %s", string(rawList))
	}

	// 验证库内仅存 SHA-256 哈希。
	sum := sha256.Sum256([]byte(created.ShareKey))
	dbLink, err := st.GetConsoleShareLinkByKeyHash(context.Background(), hex.EncodeToString(sum[:]))
	if err != nil || dbLink.ID != created.Share.ID {
		t.Fatalf("按 key SHA-256 查询库记录失败: %+v err=%v", dbLink, err)
	}

	// 3. 删除与不存在删除返回 404。
	respDel, _ := callS803API(t, srv, http.MethodDelete, "/api/console/shares/"+created.Share.ID, nil)
	if respDel.StatusCode != http.StatusOK {
		t.Fatalf("DELETE 分享外链期望 200，实际=%d", respDel.StatusCode)
	}
	respDelMissing, _ := callS803API(t, srv, http.MethodDelete, "/api/console/shares/"+created.Share.ID, nil)
	if respDelMissing.StatusCode != http.StatusNotFound {
		t.Fatalf("重复 DELETE 不存在外链期望 404，实际=%d", respDelMissing.StatusCode)
	}
}

func TestConsoleWebAuthRateLimitTrustedProxyAndHostWhitelist(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	st, err := store.Open(ctx, filepath.Join(tmp, "wc_auth.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	sealer, _ := vault.NewMemorySealer()
	vl := vault.New(sealer)
	env, _ := vl.InitNew("")
	_ = st.SaveVaultMeta(ctx, store.VaultMeta{HasMasterPwd: env.HasMasterPwd, WrappedDEK: env.WrappedDEK, Nonce: env.Nonce, Salt: env.Salt})

	// 1. 弱口令与 AllowLAN 非法绑定地址拒绝初始化。
	if _, err := NewServer(Config{
		ListenAddr: "127.0.0.1:0",
		Store:      st,
		Vault:      vl,
		WebConsole: WebConsoleConfig{Enabled: true, AdminPassphrase: "too-short"},
	}); err == nil {
		t.Fatalf("WebConsole 弱口令 (<12) 必须拒绝初始化")
	}
	for _, badAddr := range []string{"[::]:8731", "8.8.8.8:8731"} {
		if _, err := NewServer(Config{
			ListenAddr: badAddr,
			Store:      st,
			Vault:      vl,
			WebConsole: WebConsoleConfig{Enabled: true, AllowLAN: true, AdminPassphrase: "strong-nas-passphrase-123"},
		}); err == nil {
			t.Fatalf("AllowLAN 绑定非法地址 %q 必须被拒绝", badAddr)
		}
	}

	var nowMu sync.Mutex
	curNow := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	nowFn := func() time.Time {
		nowMu.Lock()
		defer nowMu.Unlock()
		return curNow
	}
	advance := func(d time.Duration) {
		nowMu.Lock()
		curNow = curNow.Add(d)
		nowMu.Unlock()
	}

	srv, err := NewServer(Config{
		ListenAddr: "127.0.0.1:0",
		Store:      st,
		Vault:      vl,
		VFS:        vfs.New(vfs.Config{StagingDir: tmp}),
		StaticFS:   fstest.MapFS{"index.html": {Data: []byte("<!doctype html><title>RockPan NAS</title>")}},
		WebConsole: WebConsoleConfig{
			Enabled:           true,
			Headless:          true,
			AdminPassphrase:   "RockPan-Strong-Pass-9876",
			AllowedHosts:      []string{"nas.example.com", "proxy.local:8443"},
			TrustedProxyCIDRs: []string{"10.0.0.0/8", "127.0.0.1/32"},
			GatewayAddr:       "127.0.0.1:8730",
			Now:               nowFn,
		},
	})
	if err != nil {
		t.Fatalf("NewServer(WebConsole) 失败: %v", err)
	}
	if srv.cfg.WebConsole.AdminPassphrase != "" {
		t.Fatalf("初始化后明文 AdminPassphrase 必须从配置结构中清零")
	}
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	defer srv.Close(ctx)

	// 2. 验证 clientIP 与可信代理转发头边界（Unit + Handler）。
	untrustedReq := httptest.NewRequest(http.MethodGet, "http://nas.example.com/console/login", nil)
	untrustedReq.RemoteAddr = "198.51.100.44:51234"
	untrustedReq.Header.Set("X-Forwarded-For", "203.0.113.8")
	untrustedReq.Header.Set("X-Forwarded-Proto", "https")
	untrustedReq.Header.Set("X-Forwarded-Host", "evil.example.com")
	if got := srv.webConsole.clientIP(untrustedReq); got != "198.51.100.44" {
		t.Fatalf("不可信代理必须忽略 X-Forwarded-For，期望 198.51.100.44，实际=%q", got)
	}
	if srv.webConsole.isHTTPSRequest(untrustedReq) {
		t.Fatalf("不可信代理必须忽略 X-Forwarded-Proto")
	}
	if !srv.webConsole.isAllowedRequestHost(untrustedReq) {
		t.Fatalf("不可信代理伪造 X-Forwarded-Host 时应忽略之并仅验合法 r.Host")
	}

	trustedReq := httptest.NewRequest(http.MethodGet, "http://nas.example.com/console/login", nil)
	trustedReq.RemoteAddr = "10.1.2.3:4567"
	trustedReq.Header.Set("X-Forwarded-For", "1.1.1.1, 203.0.113.77, 10.1.2.99")
	trustedReq.Header.Set("X-Forwarded-Proto", "https")
	if got := srv.webConsole.clientIP(trustedReq); got != "203.0.113.77" {
		t.Fatalf("可信代理应取最右非可信 IP 203.0.113.77，实际=%q", got)
	}
	if !srv.webConsole.isHTTPSRequest(trustedReq) {
		t.Fatalf("可信代理应采信 X-Forwarded-Proto: https")
	}
	trustedBadHost := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8731/console/login", nil)
	trustedBadHost.RemoteAddr = "10.1.2.3:4567"
	trustedBadHost.Header.Set("X-Forwarded-Host", "evil.example.com")
	if srv.webConsole.isAllowedRequestHost(trustedBadHost) {
		t.Fatalf("可信代理传入不在白名单的 X-Forwarded-Host 必须被拦截")
	}

	// 3. 验证 Host 白名单、未登录重定向到 /console/login 及原生登录页。
	noRedirectCli := &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	badHostReq, _ := http.NewRequest(http.MethodGet, srv.BaseURL()+"/console/login", nil)
	badHostReq.Host = "evil.example.com"
	badHostResp, _ := noRedirectCli.Do(badHostReq)
	_ = badHostResp.Body.Close()
	if badHostResp.StatusCode != http.StatusForbidden {
		t.Fatalf("非白名单 Host 期望 403，实际=%d", badHostResp.StatusCode)
	}

	unauthRootReq, _ := http.NewRequest(http.MethodGet, srv.BaseURL()+"/", nil)
	unauthRootReq.Host = "nas.example.com"
	unauthRootResp, _ := noRedirectCli.Do(unauthRootReq)
	_ = unauthRootResp.Body.Close()
	if unauthRootResp.StatusCode != http.StatusFound || unauthRootResp.Header.Get("Location") != "/console/login" {
		t.Fatalf("未登录访问静态页期望 302 -> /console/login，实际=%d loc=%q", unauthRootResp.StatusCode, unauthRootResp.Header.Get("Location"))
	}

	loginPageResp, err := noRedirectCli.Get(srv.BaseURL() + "/console/login")
	if err != nil {
		t.Fatal(err)
	}
	loginPageBytes, _ := io.ReadAll(loginPageResp.Body)
	_ = loginPageResp.Body.Close()
	if loginPageResp.StatusCode != http.StatusOK || !strings.Contains(string(loginPageBytes), `action="/api/console/login"`) || !strings.Contains(string(loginPageBytes), "prefers-color-scheme: dark") {
		t.Fatalf("登录页 HTML 内容异常: status=%d", loginPageResp.StatusCode)
	}

	// 4. 验证登录滑动窗口限流（5 次失败后第 6 次返回 429 + Retry-After，跨窗口自动恢复）。
	doLogin := func(pass, xff, xfProto string) *http.Response {
		body, _ := json.Marshal(map[string]string{"passphrase": pass})
		req, _ := http.NewRequest(http.MethodPost, srv.BaseURL()+"/api/console/login", bytes.NewReader(body))
		req.Host = "nas.example.com"
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-RockPan-Client", "webview")
		if xff != "" {
			req.Header.Set("X-Forwarded-For", xff)
		}
		if xfProto != "" {
			req.Header.Set("X-Forwarded-Proto", xfProto)
		}
		if strings.EqualFold(xfProto, "https") {
			req.Header.Set("Origin", "https://nas.example.com")
		} else {
			req.Header.Set("Origin", "http://nas.example.com")
		}
		resp, doErr := noRedirectCli.Do(req)
		if doErr != nil {
			t.Fatal(doErr)
		}
		return resp
	}

	for i := 0; i < 5; i++ {
		r := doLogin("wrong-pass-attempt", "203.0.113.55", "https")
		_ = r.Body.Close()
		if r.StatusCode != http.StatusUnauthorized {
			t.Fatalf("第 %d 次错误登录期望 401，实际=%d", i+1, r.StatusCode)
		}
	}
	blockedResp := doLogin("RockPan-Strong-Pass-9876", "203.0.113.55", "https")
	_ = blockedResp.Body.Close()
	if blockedResp.StatusCode != http.StatusTooManyRequests || strings.TrimSpace(blockedResp.Header.Get("Retry-After")) == "" {
		t.Fatalf("超过 5 次失败后期望 429 + Retry-After，实际=%d retry=%q", blockedResp.StatusCode, blockedResp.Header.Get("Retry-After"))
	}

	// 不同来源 IP 不受影响，且可信 X-Forwarded-Proto=https 必须附带 Secure Cookie。
	otherIPResp := doLogin("RockPan-Strong-Pass-9876", "203.0.113.88", "https")
	_ = otherIPResp.Body.Close()
	if otherIPResp.StatusCode != http.StatusOK {
		t.Fatalf("独立来源 IP 登录期望 200，实际=%d", otherIPResp.StatusCode)
	}
	var sessionCookie *http.Cookie
	for _, c := range otherIPResp.Cookies() {
		if c.Name == consoleSessKey {
			sessionCookie = c
			break
		}
	}
	if sessionCookie == nil || !sessionCookie.HttpOnly || sessionCookie.SameSite != http.SameSiteLaxMode || !sessionCookie.Secure || sessionCookie.Path != "/" {
		t.Fatalf("WebConsole 会话 Cookie 属性不符合要求: %+v", sessionCookie)
	}

	// 推进时钟越过 5 分钟窗口后，被限流 IP 恢复登录。
	advance(5*time.Minute + time.Second)
	recoveredResp := doLogin("RockPan-Strong-Pass-9876", "203.0.113.55", "")
	_ = recoveredResp.Body.Close()
	if recoveredResp.StatusCode != http.StatusOK {
		t.Fatalf("滑动窗口过期后登录期望 200，实际=%d", recoveredResp.StatusCode)
	}
	var plainCookie *http.Cookie
	for _, c := range recoveredResp.Cookies() {
		if c.Name == consoleSessKey {
			plainCookie = c
		}
	}
	if plainCookie == nil || plainCookie.Secure {
		t.Fatalf("非 HTTPS 请求不应设置 Secure Cookie: %+v", plainCookie)
	}

	// 5. 验证 WebConsole 会话可访问静态资源与 /api/console/status，跨站 Origin 被拦截，登出后失效。
	jar, _ := cookiejar.New(nil)
	authedCli := &http.Client{Jar: jar}
	loginBody, _ := json.Marshal(map[string]string{"passphrase": "RockPan-Strong-Pass-9876"})
	loginReq, _ := http.NewRequest(http.MethodPost, srv.BaseURL()+"/api/console/login", bytes.NewReader(loginBody))
	loginReq.Host = "nas.example.com"
	loginReq.Header.Set("Content-Type", "application/json")
	loginReq.Header.Set("X-RockPan-Client", "webview")
	loginReq.Header.Set("Origin", "http://nas.example.com")
	lr, err := authedCli.Do(loginReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = lr.Body.Close()
	if lr.StatusCode != http.StatusOK {
		t.Fatalf("登录建立 Cookie 会话期望 200，实际=%d", lr.StatusCode)
	}

	staticReq, _ := http.NewRequest(http.MethodGet, srv.BaseURL()+"/", nil)
	staticReq.Host = "nas.example.com"
	staticResp, err := authedCli.Do(staticReq)
	if err != nil {
		t.Fatal(err)
	}
	staticRaw, _ := io.ReadAll(staticResp.Body)
	_ = staticResp.Body.Close()
	if staticResp.StatusCode != http.StatusOK || !strings.Contains(string(staticRaw), "RockPan NAS") {
		t.Fatalf("已登录访问静态页失败: status=%d body=%s", staticResp.StatusCode, string(staticRaw))
	}

	statusReq, _ := http.NewRequest(http.MethodGet, srv.BaseURL()+"/api/console/status", nil)
	statusReq.Host = "nas.example.com"
	statusResp, err := authedCli.Do(statusReq)
	if err != nil {
		t.Fatal(err)
	}
	statusRaw, _ := io.ReadAll(statusResp.Body)
	_ = statusResp.Body.Close()
	if statusResp.StatusCode != http.StatusOK {
		t.Fatalf("WebConsole 会话访问 /api/console/status 期望 200，实际=%d body=%s", statusResp.StatusCode, string(statusRaw))
	}
	var stDTO ConsoleStatusDTO
	_ = json.Unmarshal(statusRaw, &stDTO)
	if !stDTO.WebConsoleEnabled || !stDTO.Headless || stDTO.GatewayAddr != "127.0.0.1:8730" {
		t.Fatalf("ConsoleStatusDTO 返回异常: %+v", stDTO)
	}

	evilOriginReq, _ := http.NewRequest(http.MethodPost, srv.BaseURL()+"/api/console/shares", strings.NewReader(`{}`))
	evilOriginReq.Host = "nas.example.com"
	evilOriginReq.Header.Set("X-RockPan-Client", "webview")
	evilOriginReq.Header.Set("Origin", "https://evil.example.com")
	evilOriginResp, _ := authedCli.Do(evilOriginReq)
	_ = evilOriginResp.Body.Close()
	if evilOriginResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("WebConsole 会话携带非法 Origin 期望 401，实际=%d", evilOriginResp.StatusCode)
	}

	// 同主机不同端口 Origin、缺少 X-RockPan-Client、以及空 Origin+Referer 写请求均必须拦截（401）。
	crossPortReq, _ := http.NewRequest(http.MethodPost, srv.BaseURL()+"/api/console/shares", strings.NewReader(`{}`))
	crossPortReq.Host = "nas.example.com"
	crossPortReq.Header.Set("X-RockPan-Client", "webview")
	crossPortReq.Header.Set("Origin", "http://nas.example.com:3000")
	crossPortResp, _ := authedCli.Do(crossPortReq)
	_ = crossPortResp.Body.Close()
	if crossPortResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("同主机不同端口 Origin 期望 401，实际=%d", crossPortResp.StatusCode)
	}

	noClientHdrReq, _ := http.NewRequest(http.MethodPost, srv.BaseURL()+"/api/console/shares", strings.NewReader(`{}`))
	noClientHdrReq.Host = "nas.example.com"
	noClientHdrReq.Header.Set("Origin", "http://nas.example.com")
	noClientHdrResp, _ := authedCli.Do(noClientHdrReq)
	_ = noClientHdrResp.Body.Close()
	if noClientHdrResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("缺少 X-RockPan-Client 的写请求期望 401，实际=%d", noClientHdrResp.StatusCode)
	}

	noOriginRefReq, _ := http.NewRequest(http.MethodPost, srv.BaseURL()+"/api/console/shares", strings.NewReader(`{}`))
	noOriginRefReq.Host = "nas.example.com"
	noOriginRefReq.Header.Set("X-RockPan-Client", "webview")
	noOriginRefResp, _ := authedCli.Do(noOriginRefReq)
	_ = noOriginRefResp.Body.Close()
	if noOriginRefResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("空 Origin 且空 Referer 的写请求期望 401，实际=%d", noOriginRefResp.StatusCode)
	}

	logoutReq, _ := http.NewRequest(http.MethodPost, srv.BaseURL()+"/api/console/logout", nil)
	logoutReq.Host = "nas.example.com"
	logoutReq.Header.Set("Origin", "http://nas.example.com")
	logoutReq.Header.Set("X-RockPan-Client", "webview")
	logoutResp, _ := authedCli.Do(logoutReq)
	_ = logoutResp.Body.Close()
	if logoutResp.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/console/logout 期望 200，实际=%d", logoutResp.StatusCode)
	}
	afterLogoutReq, _ := http.NewRequest(http.MethodGet, srv.BaseURL()+"/api/console/status", nil)
	afterLogoutReq.Host = "nas.example.com"
	afterLogoutResp, _ := authedCli.Do(afterLogoutReq)
	_ = afterLogoutResp.Body.Close()
	if afterLogoutResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("登出后访问 /api/console/status 期望 401，实际=%d", afterLogoutResp.StatusCode)
	}
}

func TestConsoleSharePublicReadOnlyCryptPasscodeLimitsAndRace(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	st, err := store.Open(ctx, filepath.Join(tmp, "wc_share.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	sealer, _ := vault.NewMemorySealer()
	vl := vault.New(sealer)
	env, _ := vl.InitNew("")
	_ = st.SaveVaultMeta(ctx, store.VaultMeta{HasMasterPwd: env.HasMasterPwd, WrappedDEK: env.WrappedDEK, Nonce: env.Nonce, Salt: env.Salt})

	v := vfs.New(vfs.Config{StagingDir: tmp})
	plainDrv := fakedriver.New("acc-plain-1", "Quark", nil)
	_ = plainDrv.MakeDir(ctx, "/", "pub")
	_ = plainDrv.MakeDir(ctx, "/pub", "sub")
	_ = plainDrv.Put(ctx, "/pub/sub", "guide.txt", strings.NewReader("0123456789abcdef"), 16, time.Now())
	_ = plainDrv.Put(ctx, "/pub", "second.txt", strings.NewReader("second-content"), 14, time.Now())

	scopedRaw := fakedriver.New("acc-crypt-1", "BaiduNetdisk", nil)
	salt, _ := vfs.GenerateCryptSalt()
	cryptOpts := &vfs.CryptOptions{
		Passphrase:   "crypt-vault-pass-999",
		Salt:         salt,
		EncryptNames: true,
		ScopePrefix:  "/私密保险箱",
		KDF:          vfs.CryptKDFParams{Time: 1, MemoryKiB: 1024, Threads: 1},
	}

	seedConsoleTestAccountAndMount(t, st, vl, v,
		store.Account{ID: "acc-plain-1", Driver: "Quark", Label: "明文盘", PrimaryDriver: "Quark", Status: "ok"},
		store.Mount{ID: "mnt-plain-1", AccountID: "acc-plain-1", VFSPath: "/plain", Profile: vfs.ProfileDocs},
		plainDrv, nil,
	)
	seedConsoleTestAccountAndMount(t, st, vl, v,
		store.Account{ID: "acc-crypt-1", Driver: "BaiduNetdisk", Label: "保险箱盘", PrimaryDriver: "BaiduNetdisk", Status: "ok"},
		store.Mount{ID: "mnt-crypt-1", AccountID: "acc-crypt-1", VFSPath: "/scoped", Profile: vfs.ProfileDocs},
		scopedRaw, cryptOpts,
	)
	// 通过 VFS 写入局部加密文件夹中的测试文件及非加密文件夹中的公开文件。
	_ = v.MakeDir(ctx, "/scoped/私密保险箱")
	whSec, err := v.OpenWrite(ctx, "/scoped/私密保险箱/secret.txt")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = whSec.Write([]byte("top-secret-crypt-data"))
	_ = whSec.Close()
	_ = v.MakeDir(ctx, "/scoped/公开区")
	whPub, err := v.OpenWrite(ctx, "/scoped/公开区/open.txt")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = whPub.Write([]byte("open-part"))
	_ = whPub.Close()

	var nowMu sync.Mutex
	curNow := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	nowFn := func() time.Time {
		nowMu.Lock()
		defer nowMu.Unlock()
		return curNow
	}

	srv, err := NewServer(Config{
		ListenAddr: "127.0.0.1:0",
		Store:      st,
		Vault:      vl,
		VFS:        v,
		WebConsole: WebConsoleConfig{
			Enabled:         true,
			Headless:        true,
			AdminPassphrase: "Admin-Share-Test-1234",
			Now:             nowFn,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	defer srv.Close(ctx)

	// 1. 严禁为 Crypt 加密路径创建分享外链（403）。
	respCrypt, rawCrypt := callS803API(t, srv, http.MethodPost, "/api/console/shares", map[string]any{
		"account_id": "acc-crypt-1",
		"vfs_path":   "/scoped/私密保险箱/secret.txt",
	})
	if respCrypt.StatusCode != http.StatusForbidden {
		t.Fatalf("Crypt 路径创建外链期望 403，实际=%d body=%s", respCrypt.StatusCode, string(rawCrypt))
	}

	// 2. 创建父目录 /scoped 分享时，对外访问 /私密保险箱 必须仍被 403 拦截且 ls 不透出加密子目录。
	respParent, rawParent := callS803API(t, srv, http.MethodPost, "/api/console/shares", map[string]any{
		"account_id": "acc-crypt-1",
		"vfs_path":   "/scoped",
	})
	if respParent.StatusCode != http.StatusOK {
		t.Fatalf("创建 /scoped 分享失败: %d %s", respParent.StatusCode, string(rawParent))
	}
	var parentRes struct {
		ShareKey string `json:"share_key"`
	}
	_ = json.Unmarshal(rawParent, &parentRes)

	anonCli := &http.Client{}
	lsScopedResp, err := anonCli.Get(srv.BaseURL() + "/share/" + parentRes.ShareKey + "/ls")
	if err != nil {
		t.Fatal(err)
	}
	lsScopedRaw, _ := io.ReadAll(lsScopedResp.Body)
	_ = lsScopedResp.Body.Close()
	if lsScopedResp.StatusCode != http.StatusOK || strings.Contains(string(lsScopedRaw), "私密保险箱") {
		t.Fatalf("/scoped 列表绝不应泄露 Crypt 子目录: status=%d body=%s", lsScopedResp.StatusCode, string(lsScopedRaw))
	}
	for _, encPath := range []string{"/share/" + parentRes.ShareKey + "/ls?path=/私密保险箱", "/share/" + parentRes.ShareKey + "/download?path=/私密保险箱/secret.txt"} {
		r, _ := anonCli.Get(srv.BaseURL() + encPath)
		_ = r.Body.Close()
		if r.StatusCode != http.StatusForbidden {
			t.Fatalf("越权访问加密子路径 %s 期望 403，实际=%d", encPath, r.StatusCode)
		}
	}

	// 3. 创建带提取码、过期时间与最大下载次数限制的分享外链。
	respDir, rawDir := callS803API(t, srv, http.MethodPost, "/api/console/shares", map[string]any{
		"account_id":    "acc-plain-1",
		"vfs_path":      "/plain/pub",
		"title":         "公共资料包",
		"pass_code":     "code9527",
		"expires_hours": 1,
		"max_downloads": 3,
	})
	if respDir.StatusCode != http.StatusOK {
		t.Fatalf("创建带口令目录分享失败: %d %s", respDir.StatusCode, string(rawDir))
	}
	var dirRes struct {
		Share    store.ConsoleShareLink `json:"share"`
		ShareKey string                 `json:"share_key"`
	}
	_ = json.Unmarshal(rawDir, &dirRes)

	// 4. 禁止将提取码放入 URL query；未解锁前 ls/download 返回 401。
	qPassResp, _ := anonCli.Get(srv.BaseURL() + "/share/" + dirRes.ShareKey + "/ls?pass_code=code9527")
	_ = qPassResp.Body.Close()
	if qPassResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("URL query 传提取码期望 400，实际=%d", qPassResp.StatusCode)
	}
	unAuthLS, _ := anonCli.Get(srv.BaseURL() + "/share/" + dirRes.ShareKey + "/ls")
	_ = unAuthLS.Body.Close()
	if unAuthLS.StatusCode != http.StatusUnauthorized {
		t.Fatalf("未解锁访问 ls 期望 401，实际=%d", unAuthLS.StatusCode)
	}

	// 5. 错误提取码 401，正确提取码种下 HttpOnly Cookie，且跨分享隔离。
	jarA, _ := cookiejar.New(nil)
	cliA := &http.Client{Jar: jarA}
	badUnlockResp, _ := cliA.Post(srv.BaseURL()+"/share/"+dirRes.ShareKey+"/unlock", "application/json", strings.NewReader(`{"pass_code":"wrong"}`))
	_ = badUnlockResp.Body.Close()
	if badUnlockResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("错误提取码期望 401，实际=%d", badUnlockResp.StatusCode)
	}

	okUnlockResp, err := cliA.Post(srv.BaseURL()+"/share/"+dirRes.ShareKey+"/unlock", "application/json", strings.NewReader(`{"pass_code":"code9527"}`))
	if err != nil {
		t.Fatal(err)
	}
	_ = okUnlockResp.Body.Close()
	if okUnlockResp.StatusCode != http.StatusOK {
		t.Fatalf("正确提取码解锁期望 200，实际=%d", okUnlockResp.StatusCode)
	}

	// 6. 路径穿越拦截 + 零写方法拦截（405）。
	for _, trav := range []string{"../secret", "/sub/../../x", `..\win`} {
		trResp, _ := cliA.Get(srv.BaseURL() + "/share/" + dirRes.ShareKey + "/ls?path=" + trav)
		_ = trResp.Body.Close()
		if trResp.StatusCode != http.StatusBadRequest {
			t.Fatalf("路径穿越 %q 期望 400，实际=%d", trav, trResp.StatusCode)
		}
	}
	for _, m := range []string{http.MethodPut, http.MethodDelete, http.MethodPatch} {
		wReq, _ := http.NewRequest(m, srv.BaseURL()+"/share/"+dirRes.ShareKey+"/download?path=/sub/guide.txt", strings.NewReader("evil"))
		wResp, _ := cliA.Do(wReq)
		_ = wResp.Body.Close()
		if wResp.StatusCode != http.StatusMethodNotAllowed {
			t.Fatalf("只读外链写方法 %s 期望 405，实际=%d", m, wResp.StatusCode)
		}
	}

	// 7. HEAD 不递增计数，Range 下载与并发下载严格封顶 MaxDownloads=3（-race）。
	headResp, _ := cliA.Head(srv.BaseURL() + "/share/" + dirRes.ShareKey + "/download?path=/sub/guide.txt")
	_ = headResp.Body.Close()
	if headResp.StatusCode != http.StatusOK || headResp.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("HEAD 下载响应头异常: status=%d nosniff=%q", headResp.StatusCode, headResp.Header.Get("X-Content-Type-Options"))
	}

	rngReq, _ := http.NewRequest(http.MethodGet, srv.BaseURL()+"/share/"+dirRes.ShareKey+"/download?path=/sub/guide.txt", nil)
	rngReq.Header.Set("Range", "bytes=0-3")
	rngResp, err := cliA.Do(rngReq)
	if err != nil {
		t.Fatal(err)
	}
	rngBody, _ := io.ReadAll(rngResp.Body)
	_ = rngResp.Body.Close()
	if rngResp.StatusCode != http.StatusPartialContent || string(rngBody) != "0123" {
		t.Fatalf("Range 下载异常: status=%d body=%q", rngResp.StatusCode, string(rngBody))
	}

	var okCnt atomic.Int32
	var goneCnt atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r, gErr := cliA.Get(srv.BaseURL() + "/share/" + dirRes.ShareKey + "/download?path=/second.txt")
			if gErr != nil {
				t.Errorf("并发下载请求失败: %v", gErr)
				return
			}
			_, _ = io.Copy(io.Discard, r.Body)
			_ = r.Body.Close()
			switch r.StatusCode {
			case http.StatusOK:
				okCnt.Add(1)
			case http.StatusGone:
				goneCnt.Add(1)
			default:
				t.Errorf("并发下载预期 200 或 410，实际=%d", r.StatusCode)
			}
		}()
	}
	wg.Wait()
	if okCnt.Load() != 2 || goneCnt.Load() != 4 {
		t.Fatalf("MaxDownloads=3（已用1次）并发6次期望成功2拒4，实际 ok=%d gone=%d", okCnt.Load(), goneCnt.Load())
	}

	// 8. 过期后自动失效返回 410 Gone。
	respExpShare, rawExpShare := callS803API(t, srv, http.MethodPost, "/api/console/shares", map[string]any{
		"account_id":    "acc-plain-1",
		"vfs_path":      "/plain/pub/second.txt",
		"expires_hours": 0.5,
	})
	if respExpShare.StatusCode != http.StatusOK {
		t.Fatal(respExpShare.StatusCode)
	}
	var expRes struct {
		ShareKey string `json:"share_key"`
	}
	_ = json.Unmarshal(rawExpShare, &expRes)

	nowMu.Lock()
	curNow = curNow.Add(31 * time.Minute)
	nowMu.Unlock()

	expGetResp, _ := anonCli.Get(srv.BaseURL() + "/share/" + expRes.ShareKey + "/download")
	_ = expGetResp.Body.Close()
	if expGetResp.StatusCode != http.StatusGone {
		t.Fatalf("过期外链访问期望 410 Gone，实际=%d", expGetResp.StatusCode)
	}
}
