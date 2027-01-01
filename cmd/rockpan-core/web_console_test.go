package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lcq3327/rockpan/core/driver/baidu"
	"github.com/lcq3327/rockpan/core/driver/fakedriver"
	webdavdrv "github.com/lcq3327/rockpan/core/driver/webdav"
	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/gw"
	"github.com/lcq3327/rockpan/core/store"
	"github.com/lcq3327/rockpan/core/vault"
	"github.com/lcq3327/rockpan/core/vfs"
)

func TestWebConsoleHeadlessRejectsWeakPassAndInvalidBinds(t *testing.T) {
	// 1. 启用 WebConsole 但未提供 >=12 位 ROCKPAN_ADMIN_PASSWORD 时必须拒绝启动。
	t.Setenv("ROCKPAN_ADMIN_PASSWORD", "")
	if err := runHeadless(context.Background(), HeadlessConfig{
		DataDir:    t.TempDir(),
		GWAddr:     "127.0.0.1:0",
		APIAddr:    "127.0.0.1:0",
		WebConsole: true,
		SmokeTest:  true,
	}); err == nil {
		t.Fatalf("空管理员口令启用 --web-console 必须拒绝启动")
	}

	t.Setenv("ROCKPAN_ADMIN_PASSWORD", "short-11-ch")
	if err := runHeadless(context.Background(), HeadlessConfig{
		DataDir:    t.TempDir(),
		GWAddr:     "127.0.0.1:0",
		APIAddr:    "127.0.0.1:0",
		WebConsole: true,
		SmokeTest:  true,
	}); err == nil {
		t.Fatalf("<12 位弱口令启用 --web-console 必须拒绝启动")
	}

	// 2. 未开启 --web-console 时禁止开启 --api-allow-lan 或 --api-bind-private。
	for _, cfg := range []HeadlessConfig{
		{DataDir: t.TempDir(), GWAddr: "127.0.0.1:0", APIAddr: "192.168.1.10:0", APIAllowLAN: true, SmokeTest: true},
		{DataDir: t.TempDir(), GWAddr: "127.0.0.1:0", APIAddr: "127.0.0.1:0", APIBindPrivate: true, SmokeTest: true},
	} {
		if err := runHeadless(context.Background(), cfg); err == nil {
			t.Fatalf("未启用 --web-console 时 %+v 必须被拒绝", cfg)
		}
	}

	// 3. 启用 --api-allow-lan 但传入未指定地址 :: 或公网 IP 必须被 gw.ValidateLANListenAddr 拒绝。
	t.Setenv("ROCKPAN_ADMIN_PASSWORD", "StrongHeadlessPass_2026")
	for _, badAddr := range []string{"[::]:8731", "8.8.8.8:8731"} {
		if err := runHeadless(context.Background(), HeadlessConfig{
			DataDir:     t.TempDir(),
			GWAddr:      "127.0.0.1:0",
			APIAddr:     badAddr,
			WebConsole:  true,
			APIAllowLAN: true,
			SmokeTest:   true,
		}); err == nil {
			t.Fatalf("APIAllowLAN 绑定非法地址 %q 必须被拒绝", badAddr)
		}
	}

	// 4. 验证 RFC1918 私网 IPv4 筛选逻辑跳过回环、链路本地、公网与 IPv6。
	picked, err := pickFirstRFC1918IPv4([]net.Addr{
		&net.IPNet{IP: net.ParseIP("127.0.0.1"), Mask: net.CIDRMask(8, 32)},
		&net.IPNet{IP: net.ParseIP("169.254.10.20"), Mask: net.CIDRMask(16, 32)},
		&net.IPNet{IP: net.ParseIP("8.8.8.8"), Mask: net.CIDRMask(24, 32)},
		&net.IPNet{IP: net.ParseIP("fd00::1"), Mask: net.CIDRMask(64, 128)},
		&net.IPNet{IP: net.ParseIP("172.18.0.5"), Mask: net.CIDRMask(16, 32)},
		&net.IPNet{IP: net.ParseIP("192.168.1.99"), Mask: net.CIDRMask(24, 32)},
	})
	if err != nil || picked != netip.MustParseAddr("172.18.0.5") {
		t.Fatalf("pickFirstRFC1918IPv4 期望 172.18.0.5，实际=%v err=%v", picked, err)
	}
	if _, err := pickFirstRFC1918IPv4([]net.Addr{
		&net.IPNet{IP: net.ParseIP("127.0.0.1"), Mask: net.CIDRMask(8, 32)},
		&net.IPNet{IP: net.ParseIP("8.8.4.4"), Mask: net.CIDRMask(24, 32)},
	}); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("无私网 IPv4 时应返回 ErrNotFound，实际: %v", err)
	}
}

func TestWebConsoleHeadlessSmokeTestNoRegression(t *testing.T) {
	// 1. 默认回环无头模式 --smoke-test 不退化（无需管理员口令）。
	t.Setenv("ROCKPAN_ADMIN_PASSWORD", "")
	if err := runHeadless(context.Background(), HeadlessConfig{
		DataDir:      t.TempDir(),
		GWAddr:       "127.0.0.1:0",
		APIAddr:      "127.0.0.1:0",
		CleanupStale: false,
		SmokeTest:    true,
	}); err != nil {
		t.Fatalf("默认 --smoke-test 失败: %v", err)
	}

	// 2. 开启 --web-console 搭配强口令执行 --smoke-test 同样应通过。
	t.Setenv("ROCKPAN_ADMIN_PASSWORD", "SmokeTestStrongPass123")
	if err := runHeadless(context.Background(), HeadlessConfig{
		DataDir:      t.TempDir(),
		GWAddr:       "127.0.0.1:0",
		APIAddr:      "127.0.0.1:0",
		WebConsole:   true,
		CleanupStale: false,
		SmokeTest:    true,
	}); err != nil {
		t.Fatalf("WebConsole --smoke-test 失败: %v", err)
	}

	// 3. 若当前宿主机存在可用 RFC1918 私网网卡，验证 --api-bind-private 绑定真实私网 IP 且不退化。
	if privIP, pErr := findFirstPrivateIPv4(); pErr == nil && privIP.IsPrivate() {
		ctx, cancel := context.WithCancel(context.Background())
		readyCh := make(chan string, 1)
		errCh := make(chan error, 1)
		go func() {
			errCh <- runHeadless(ctx, HeadlessConfig{
				DataDir:        t.TempDir(),
				GWAddr:         "127.0.0.1:0",
				APIAddr:        "127.0.0.1:0",
				WebConsole:     true,
				APIBindPrivate: true,
				OnReady: func(_, apiAddr string) {
					readyCh <- apiAddr
				},
			})
		}()
		select {
		case boundAddr := <-readyCh:
			host, _, _ := net.SplitHostPort(boundAddr)
			if host != privIP.String() {
				cancel()
				t.Fatalf("--api-bind-private 期望绑定 %s，实际=%s", privIP.String(), boundAddr)
			}
			cancel()
			if rErr := <-errCh; rErr != nil {
				t.Fatalf("--api-bind-private 退出异常: %v", rErr)
			}
		case rErr := <-errCh:
			cancel()
			t.Fatalf("--api-bind-private 启动失败: %v", rErr)
		case <-time.After(8 * time.Second):
			cancel()
			t.Fatalf("--api-bind-private 启动超时")
		}
	}
}

func TestWebConsoleHeadlessFullStackE2ERateLimitProxyAndReadOnlyShares(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	t.Setenv("ROCKPAN_VAULT_KEY_FILE", filepath.Join(dataDir, "vault.key"))
	t.Setenv("ROCKPAN_MASTER_PASSWORD", "HeadlessMasterPass-2026")
	t.Setenv("ROCKPAN_ADMIN_PASSWORD", "HeadlessAdminPass-2026")

	// 1. 启动两个上游内存 WebDAV 模拟网盘（用于 runHeadless 自动挂载恢复真实读取与 Crypt 隔离测试）。
	upstreamDrv := fakedriver.New("upstream-fake", "FakeDrive", nil)
	_ = upstreamDrv.MakeDir(ctx, "/", "pub")
	_ = upstreamDrv.Put(ctx, "/pub", "nas-guide.txt", strings.NewReader("RockPan NAS ReadOnly Payload"), 28, time.Now())
	upstreamPlainVFS := vfs.New(vfs.Config{StagingDir: t.TempDir()})
	if err := upstreamPlainVFS.Mount(store.Mount{ID: "up-plain", AccountID: "upstream-fake", VFSPath: "/nas", Profile: vfs.ProfileDocs}, upstreamDrv); err != nil {
		t.Fatal(err)
	}
	upstreamPlainGW, err := gw.NewServer(gw.Config{ListenAddr: "127.0.0.1:0", VFS: upstreamPlainVFS})
	if err != nil {
		t.Fatal(err)
	}
	if err := upstreamPlainGW.Start(); err != nil {
		t.Fatal(err)
	}
	defer upstreamPlainGW.Close(ctx)
	plainUser, plainKey := upstreamPlainGW.Credentials()

	cryptUpstreamDrv := fakedriver.New("upstream-crypt", "FakeDrive", nil)
	upstreamCryptVFS := vfs.New(vfs.Config{StagingDir: t.TempDir()})
	if err := upstreamCryptVFS.Mount(store.Mount{ID: "up-crypt", AccountID: "upstream-crypt", VFSPath: "/secretbox", Profile: vfs.ProfileDocs}, cryptUpstreamDrv); err != nil {
		t.Fatal(err)
	}
	upstreamCryptGW, err := gw.NewServer(gw.Config{ListenAddr: "127.0.0.1:0", VFS: upstreamCryptVFS})
	if err != nil {
		t.Fatal(err)
	}
	if err := upstreamCryptGW.Start(); err != nil {
		t.Fatal(err)
	}
	defer upstreamCryptGW.Close(ctx)
	cryptUser, cryptKey := upstreamCryptGW.Credentials()

	// 2. 预置 Vault、Account 与 AutoMount（无盘符，仅挂入 VFS）到 dataDir/rockpan.db。
	st, err := store.Open(ctx, filepath.Join(dataDir, "rockpan.db"))
	if err != nil {
		t.Fatal(err)
	}
	vl := vault.New(nil)
	env, err := vl.InitNew("HeadlessMasterPass-2026")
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

	seedWebDAVAccount := func(accID, mntID, vfsPath, gwBase, user, key string) {
		addRaw, _ := json.Marshal(map[string]any{
			"vendor":                   "other",
			"address":                  gwBase + "/",
			"username":                 user,
			"password":                 key,
			"root_folder_path":         "/",
			"tls_insecure_skip_verify": false,
		})
		cipherBlob, nonce, sErr := vl.SealCredential(accID, addRaw)
		if sErr != nil {
			t.Fatal(sErr)
		}
		if sErr := st.SaveAccountWithCredential(ctx, store.Account{
			ID:            accID,
			Driver:        webdavdrv.DriverName,
			Label:         accID,
			PrimaryDriver: webdavdrv.DriverName,
			Status:        "ok",
		}, store.Credential{
			AccountID: accID,
			Cipher:    cipherBlob,
			Nonce:     nonce,
		}); sErr != nil {
			t.Fatal(sErr)
		}
		if sErr := st.SaveMount(ctx, store.Mount{
			ID:        mntID,
			AccountID: accID,
			VFSPath:   vfsPath,
			Profile:   vfs.ProfileDocs,
			AutoMount: true,
			LinkMode:  "proxy",
		}); sErr != nil {
			t.Fatal(sErr)
		}
	}
	seedWebDAVAccount("acc-headless-plain", "mnt-headless-plain", "/nas", upstreamPlainGW.BaseURL(), plainUser, plainKey)
	seedWebDAVAccount("acc-headless-crypt", "mnt-headless-crypt", "/vault", upstreamCryptGW.BaseURL(), cryptUser, cryptKey)
	_ = st.Close()

	// 3. 拉起无头守护进程：故意将 TrustedProxies 设为 10.0.0.0/8（不包含 127.0.0.1），
	//    以真实验证不可信代理来源（127.0.0.1）发出的 X-Forwarded-* 请求头会被彻底忽略！
	runCtx, cancelRun := context.WithCancel(ctx)
	defer cancelRun()
	type readyInfo struct {
		gwAddr  string
		apiAddr string
	}
	readyCh := make(chan readyInfo, 1)
	errCh := make(chan error, 1)

	go func() {
		errCh <- runHeadless(runCtx, HeadlessConfig{
			DataDir:        dataDir,
			GWAddr:         "127.0.0.1:0",
			APIAddr:        "127.0.0.1:0",
			WebConsole:     true,
			AllowedHosts:   []string{"nas.home.arpa"},
			TrustedProxies: []string{"10.0.0.0/8"},
			OnReady: func(gwAddr, apiAddr string) {
				readyCh <- readyInfo{gwAddr: gwAddr, apiAddr: apiAddr}
			},
		})
	}()

	var apiBase string
	select {
	case info := <-readyCh:
		apiBase = "http://" + info.apiAddr
	case rErr := <-errCh:
		t.Fatalf("runHeadless 启动失败: %v", rErr)
	case <-time.After(10 * time.Second):
		t.Fatalf("等待 runHeadless 就绪超时")
	}

	// 4. 验证不可信来源 IP 伪造 X-Forwarded-For/X-Forwarded-Proto/X-Forwarded-Host 被忽略，且触发 429 限流。
	noRedirCli := &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Timeout:       10 * time.Second,
	}
	for i := 0; i < 5; i++ {
		req, _ := http.NewRequest(http.MethodPost, apiBase+"/api/console/login", strings.NewReader(`{"passphrase":"wrong-attempt-000"}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", apiBase)
		req.Header.Set("X-RockPan-Client", "webview")
		// 故意每次更换伪造 X-Forwarded-For：因为 127.0.0.1 不在 TrustedProxies(10.0.0.0/8) 中，必须被忽略，仍按真实来源 IP 累计限流！
		req.Header.Set("X-Forwarded-For", "198.51.100."+string(rune('1'+i)))
		req.Header.Set("X-Forwarded-Proto", "https")
		resp, err := noRedirCli.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("第 %d 次错误登录期望 401，实际=%d", i+1, resp.StatusCode)
		}
	}
	// 第 6 次即使带正确口令与新伪造 XFF，也必须被 429 + Retry-After 拦截。
	rateLimitedReq, _ := http.NewRequest(http.MethodPost, apiBase+"/api/console/login", strings.NewReader(`{"passphrase":"HeadlessAdminPass-2026"}`))
	rateLimitedReq.Header.Set("Content-Type", "application/json")
	rateLimitedReq.Header.Set("Origin", apiBase)
	rateLimitedReq.Header.Set("X-RockPan-Client", "webview")
	rateLimitedReq.Header.Set("X-Forwarded-For", "203.0.113.250")
	rateLimitedResp, err := noRedirCli.Do(rateLimitedReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = rateLimitedResp.Body.Close()
	if rateLimitedResp.StatusCode != http.StatusTooManyRequests || strings.TrimSpace(rateLimitedResp.Header.Get("Retry-After")) == "" {
		t.Fatalf("不可信代理伪造 XFF 不得绕过登录限流，期望 429 + Retry-After，实际=%d retry=%q", rateLimitedResp.StatusCode, rateLimitedResp.Header.Get("Retry-After"))
	}

	// 5. 重启一个独立实例（新限流器，使用正确口令登录）验证状态、Crypt 禁止与只读外链全流程。
	cancelRun()
	if rErr := <-errCh; rErr != nil {
		t.Fatalf("第一阶段 runHeadless 退出报错: %v", rErr)
	}

	runCtx2, cancelRun2 := context.WithCancel(ctx)
	defer cancelRun2()
	readyCh2 := make(chan readyInfo, 1)
	errCh2 := make(chan error, 1)
	go func() {
		errCh2 <- runHeadless(runCtx2, HeadlessConfig{
			DataDir:        dataDir,
			GWAddr:         "127.0.0.1:0",
			APIAddr:        "127.0.0.1:0",
			WebConsole:     true,
			AllowedHosts:   []string{"nas.home.arpa"},
			TrustedProxies: []string{"10.0.0.0/8"},
			OnReady: func(gwAddr, apiAddr string) {
				readyCh2 <- readyInfo{gwAddr: gwAddr, apiAddr: apiAddr}
			},
		})
	}()

	select {
	case info := <-readyCh2:
		apiBase = "http://" + info.apiAddr
	case rErr := <-errCh2:
		t.Fatalf("第二阶段 runHeadless 启动失败: %v", rErr)
	case <-time.After(10 * time.Second):
		t.Fatalf("第二阶段 runHeadless 就绪超时")
	}

	jar, _ := cookiejar.New(nil)
	adminCli := &http.Client{Jar: jar, Timeout: 10 * time.Second}
	loginReq, _ := http.NewRequest(http.MethodPost, apiBase+"/api/console/login", strings.NewReader(`{"passphrase":"HeadlessAdminPass-2026"}`))
	loginReq.Header.Set("Content-Type", "application/json")
	loginReq.Header.Set("Origin", apiBase)
	loginReq.Header.Set("X-RockPan-Client", "webview")
	loginReq.Header.Set("X-Forwarded-Proto", "https") // 127.0.0.1 非可信代理，不得设置 Secure Cookie，否则 HTTP 后续请求不会带 Cookie
	loginResp, err := adminCli.Do(loginReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = loginResp.Body.Close()
	if loginResp.StatusCode != http.StatusOK {
		t.Fatalf("正确管理员口令登录失败: %d", loginResp.StatusCode)
	}
	for _, c := range loginResp.Cookies() {
		if c.Name == "rp_csid" && c.Secure {
			t.Fatalf("非可信代理 HTTP 伪造 X-Forwarded-Proto: https 时不应设置 Secure Cookie")
		}
	}

	postConsoleAPI := func(path string, body []byte) (*http.Response, []byte) {
		t.Helper()
		req, rErr := http.NewRequest(http.MethodPost, apiBase+path, bytes.NewReader(body))
		if rErr != nil {
			t.Fatal(rErr)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-RockPan-Client", "webview")
		req.Header.Set("Origin", apiBase)
		resp, dErr := adminCli.Do(req)
		if dErr != nil {
			t.Fatal(dErr)
		}
		raw, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		return resp, raw
	}

	// 开启 /vault 挂载点的 Crypt 透明加密，并验证禁止为其创建只读外链（403）。
	cryptResp, cryptBody := postConsoleAPI("/api/crypt/mounts/mnt-headless-crypt", []byte(`{"enabled":true,"encrypt_names":true,"passphrase":"vault-crypt-pass-123"}`))
	if cryptResp.StatusCode != http.StatusOK {
		t.Fatalf("开启 Crypt 挂载失败: %d body=%s", cryptResp.StatusCode, string(cryptBody))
	}

	cryptShareResp, _ := postConsoleAPI("/api/console/shares", []byte(`{"account_id":"acc-headless-crypt","vfs_path":"/vault"}`))
	if cryptShareResp.StatusCode != http.StatusForbidden {
		t.Fatalf("Crypt 路径创建外链期望 403，实际=%d", cryptShareResp.StatusCode)
	}

	// 创建带提取码与 MaxDownloads=2 的有效外链，以及一个超短过期（已过期）外链。
	createBody, _ := json.Marshal(map[string]any{
		"account_id":    "acc-headless-plain",
		"vfs_path":      "/nas/nas/pub/nas-guide.txt",
		"title":         "NAS 指南",
		"pass_code":     "nas2026",
		"expires_hours": 1,
		"max_downloads": 2,
	})
	createResp, createRaw := postConsoleAPI("/api/console/shares", createBody)
	if createResp.StatusCode != http.StatusOK {
		t.Fatalf("创建只读外链失败: status=%d body=%s", createResp.StatusCode, string(createRaw))
	}
	var created struct {
		Share struct {
			ID string `json:"id"`
		} `json:"share"`
		ShareKey string `json:"share_key"`
		ShareURL string `json:"share_url"`
	}
	_ = json.Unmarshal(createRaw, &created)

	// 验证公开匿名客户端：解锁 -> 下载 2 次成功（计数递增）-> 第 3 次 410 Gone。
	pubJar, _ := cookiejar.New(nil)
	pubCli := &http.Client{Jar: pubJar, Timeout: 10 * time.Second}

	if r, _ := pubCli.Get(apiBase + created.ShareURL + "/download"); true {
		_ = r.Body.Close()
		if r.StatusCode != http.StatusUnauthorized {
			t.Fatalf("未解锁下载期望 401，实际=%d", r.StatusCode)
		}
	}
	unlockResp, err := pubCli.Post(apiBase+created.ShareURL+"/unlock", "application/json", strings.NewReader(`{"pass_code":"nas2026"}`))
	if err != nil {
		t.Fatal(err)
	}
	_ = unlockResp.Body.Close()
	if unlockResp.StatusCode != http.StatusOK {
		t.Fatalf("提取码解锁期望 200，实际=%d", unlockResp.StatusCode)
	}

	for attempt := 1; attempt <= 2; attempt++ {
		dlResp, dlErr := pubCli.Get(apiBase + created.ShareURL + "/download")
		if dlErr != nil {
			t.Fatal(dlErr)
		}
		dlBytes, _ := io.ReadAll(dlResp.Body)
		_ = dlResp.Body.Close()
		if dlResp.StatusCode != http.StatusOK || string(dlBytes) != "RockPan NAS ReadOnly Payload" {
			t.Fatalf("第 %d 次只读下载失败: status=%d body=%q", attempt, dlResp.StatusCode, string(dlBytes))
		}
	}

	// 验证 download_count 已递增到 2，第 3 次下载返回 410 Gone。
	listResp, _ := adminCli.Get(apiBase + "/api/console/shares")
	listRaw, _ := io.ReadAll(listResp.Body)
	_ = listResp.Body.Close()
	if !strings.Contains(string(listRaw), `"download_count":2`) {
		t.Fatalf("期望 download_count=2，实际=%s", string(listRaw))
	}

	overLimitResp, _ := pubCli.Get(apiBase + created.ShareURL + "/download")
	_ = overLimitResp.Body.Close()
	if overLimitResp.StatusCode != http.StatusGone {
		t.Fatalf("超出 MaxDownloads=2 后下载期望 410 Gone，实际=%d", overLimitResp.StatusCode)
	}

	// 测试过期外链（通过 1 秒 TTL 并等待过期）返回 410 Gone。
	shortBody, _ := json.Marshal(map[string]any{
		"account_id":    "acc-headless-plain",
		"vfs_path":      "/nas/nas/pub/nas-guide.txt",
		"expires_hours": 0.0002,
	})
	_, shortRaw := postConsoleAPI("/api/console/shares", shortBody)
	var shortCreated struct {
		ShareURL string `json:"share_url"`
	}
	_ = json.Unmarshal(shortRaw, &shortCreated)

	time.Sleep(1500 * time.Millisecond)
	expiredResp, _ := pubCli.Get(apiBase + shortCreated.ShareURL + "/download")
	_ = expiredResp.Body.Close()
	if expiredResp.StatusCode != http.StatusGone {
		t.Fatalf("过期外链访问期望 410 Gone，实际=%d", expiredResp.StatusCode)
	}

	cancelRun2()
	if rErr := <-errCh2; rErr != nil {
		t.Fatalf("第二阶段 runHeadless 优雅退出报错: %v", rErr)
	}
}

func TestWebConsoleHeadlessMasterPasswordColdStartCSRFAndShareLandingDOM(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	const masterPwd = "HeadlessColdMaster#2026"
	const adminPwd = "HeadlessColdAdmin#2026"

	t.Setenv("ROCKPAN_VAULT_KEY_FILE", filepath.Join(dataDir, "vault.key"))
	t.Setenv("ROCKPAN_ADMIN_PASSWORD", adminPwd)
	// 故意清空主密码环境变量，模拟开启主密码后的无头 Web 控制台冷启动。
	t.Setenv("ROCKPAN_MASTER_PASSWORD", "")

	// 1. 预置一个带主密码的 Vault 以及模拟 WebDAV AutoMount，验证解锁后自动挂载生效。
	upstreamDrv := fakedriver.New("upstream-cold", "FakeDrive", nil)
	_ = upstreamDrv.MakeDir(ctx, "/", "docs")
	_ = upstreamDrv.Put(ctx, "/docs", "readme.txt", strings.NewReader("cold-start-ok"), 13, time.Now())
	upstreamVFS := vfs.New(vfs.Config{StagingDir: t.TempDir()})
	if err := upstreamVFS.Mount(store.Mount{ID: "up-cold", AccountID: "upstream-cold", VFSPath: "/cold", Profile: vfs.ProfileDocs}, upstreamDrv); err != nil {
		t.Fatal(err)
	}
	upstreamGW, err := gw.NewServer(gw.Config{ListenAddr: "127.0.0.1:0", VFS: upstreamVFS})
	if err != nil {
		t.Fatal(err)
	}
	if err := upstreamGW.Start(); err != nil {
		t.Fatal(err)
	}
	defer upstreamGW.Close(ctx)
	upUser, upKey := upstreamGW.Credentials()

	st, err := store.Open(ctx, filepath.Join(dataDir, "rockpan.db"))
	if err != nil {
		t.Fatal(err)
	}
	vl := vault.New(nil)
	env, err := vl.InitNew(masterPwd)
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
	addRaw, _ := json.Marshal(map[string]any{
		"vendor":                   "other",
		"address":                  upstreamGW.BaseURL() + "/",
		"username":                 upUser,
		"password":                 upKey,
		"root_folder_path":         "/",
		"tls_insecure_skip_verify": false,
	})
	cipherBlob, nonce, err := vl.SealCredential("acc-cold", addRaw)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SaveAccountWithCredential(ctx, store.Account{
		ID:            "acc-cold",
		Driver:        webdavdrv.DriverName,
		Label:         "冷启动网盘",
		PrimaryDriver: webdavdrv.DriverName,
		Status:        "ok",
	}, store.Credential{
		AccountID: "acc-cold",
		Cipher:    cipherBlob,
		Nonce:     nonce,
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveMount(ctx, store.Mount{
		ID:        "mnt-cold",
		AccountID: "acc-cold",
		VFSPath:   "/cold",
		Profile:   vfs.ProfileDocs,
		AutoMount: true,
		LinkMode:  "proxy",
	}); err != nil {
		t.Fatal(err)
	}
	_ = st.Close()

	// 2. 启动无头 --web-console（不传主密码）：必须成功启动并保持锁定态。
	runCtx, cancelRun := context.WithCancel(ctx)
	defer cancelRun()
	readyCh := make(chan string, 1)
	errCh := make(chan error, 1)
	go func() {
		errCh <- runHeadless(runCtx, HeadlessConfig{
			DataDir:    dataDir,
			GWAddr:     "127.0.0.1:0",
			APIAddr:    "127.0.0.1:0",
			WebConsole: true,
			OnReady: func(_, apiAddr string) {
				readyCh <- apiAddr
			},
		})
	}()

	var apiAddr, apiBase string
	select {
	case apiAddr = <-readyCh:
		apiBase = "http://" + apiAddr
	case rErr := <-errCh:
		t.Fatalf("开启主密码后无头 --web-console 冷启动不应失败: %v", rErr)
	case <-time.After(10 * time.Second):
		t.Fatalf("等待无头 --web-console 冷启动就绪超时")
	}

	jar, _ := cookiejar.New(nil)
	cli := &http.Client{Jar: jar, Timeout: 10 * time.Second}
	loginReq, _ := http.NewRequest(http.MethodPost, apiBase+"/api/console/login", strings.NewReader(`{"passphrase":"`+adminPwd+`"}`))
	loginReq.Header.Set("Content-Type", "application/json")
	loginReq.Header.Set("Origin", apiBase)
	loginReq.Header.Set("X-RockPan-Client", "webview")
	loginResp, err := cli.Do(loginReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = loginResp.Body.Close()
	if loginResp.StatusCode != http.StatusOK {
		t.Fatalf("管理员登录失败: %d", loginResp.StatusCode)
	}

	// 验证锁定态：/api/vault/status 返回 locked=true，业务接口返回 423。
	vsResp, err := cli.Get(apiBase + "/api/vault/status")
	if err != nil {
		t.Fatal(err)
	}
	vsRaw, _ := io.ReadAll(vsResp.Body)
	_ = vsResp.Body.Close()
	var vsDTO struct {
		HasMasterPassword bool `json:"has_master_password"`
		Unlocked          bool `json:"unlocked"`
		Locked            bool `json:"locked"`
	}
	if err := json.Unmarshal(vsRaw, &vsDTO); err != nil || !vsDTO.HasMasterPassword || !vsDTO.Locked || vsDTO.Unlocked {
		t.Fatalf("冷启动锁定态异常: status=%d body=%s", vsResp.StatusCode, string(vsRaw))
	}
	lockedResp, _ := cli.Get(apiBase + "/api/accounts")
	_ = lockedResp.Body.Close()
	if lockedResp.StatusCode != http.StatusLocked {
		t.Fatalf("锁定态访问业务接口期望 423，实际=%d", lockedResp.StatusCode)
	}

	// 3. 验证跨端口同站 CSRF 防护（#11）：无头控制台非 GET 请求严格要求 X-RockPan-Client 与精确同源 Origin/Referer。
	doWrite := func(path, body, clientHdr, origin, referer string) (*http.Response, []byte) {
		t.Helper()
		req, rErr := http.NewRequest(http.MethodPost, apiBase+path, strings.NewReader(body))
		if rErr != nil {
			t.Fatal(rErr)
		}
		req.Header.Set("Content-Type", "application/json")
		if clientHdr != "" {
			req.Header.Set("X-RockPan-Client", clientHdr)
		}
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		if referer != "" {
			req.Header.Set("Referer", referer)
		}
		resp, dErr := cli.Do(req)
		if dErr != nil {
			t.Fatal(dErr)
		}
		raw, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		return resp, raw
	}

	unlockBody := `{"password":"` + masterPwd + `"}`
	// 3a. 缺少 X-RockPan-Client 必须被拒（401）。
	if r, _ := doWrite("/api/vault/unlock", unlockBody, "", apiBase, ""); r.StatusCode != http.StatusUnauthorized {
		t.Fatalf("缺少 X-RockPan-Client 期望 401，实际=%d", r.StatusCode)
	}
	// 3b. 空 Origin 且空 Referer 写请求必须被拒（401）。
	if r, _ := doWrite("/api/vault/unlock", unlockBody, "webview", "", ""); r.StatusCode != http.StatusUnauthorized {
		t.Fatalf("空 Origin+Referer 写请求期望 401，实际=%d", r.StatusCode)
	}
	// 3c. 同主机不同端口 Origin（回环 :3000 请求当前端口）必须被拒（401）。
	if r, _ := doWrite("/api/vault/unlock", unlockBody, "webview", "http://127.0.0.1:3000", ""); r.StatusCode != http.StatusUnauthorized {
		t.Fatalf("同主机不同端口 Origin 期望 401，实际=%d", r.StatusCode)
	}
	// 3d. 正常带 X-RockPan-Client + 同源 Origin 调用 /api/vault/unlock 解锁成功（200）。
	ulResp, ulRaw := doWrite("/api/vault/unlock", unlockBody, "webview", apiBase, "")
	if ulResp.StatusCode != http.StatusOK {
		t.Fatalf("同源带头 /api/vault/unlock 期望 200，实际=%d body=%s", ulResp.StatusCode, string(ulRaw))
	}
	if err := json.Unmarshal(ulRaw, &vsDTO); err != nil || !vsDTO.Unlocked || vsDTO.Locked {
		t.Fatalf("解锁后期望 unlocked=true locked=false，实际=%s", string(ulRaw))
	}

	// 4. 等待 OnVaultUnlocked 延迟自动挂载完成，创建公开只读分享并验证落地页脚本不含 innerHTML DOM XSS（#2）。
	var shareURL string
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		r, raw := doWrite("/api/console/shares", `{"account_id":"acc-cold","vfs_path":"/cold/cold/docs","title":"冷启动分享"}`, "webview", apiBase, "")
		if r.StatusCode == http.StatusOK {
			var res struct {
				ShareURL string `json:"share_url"`
			}
			_ = json.Unmarshal(raw, &res)
			shareURL = res.ShareURL
			break
		}
		time.Sleep(80 * time.Millisecond)
	}
	if shareURL == "" {
		t.Fatalf("解锁后未能在超时内完成自动挂载并创建分享外链")
	}

	landResp, err := http.Get(apiBase + shareURL)
	if err != nil {
		t.Fatal(err)
	}
	landHTMLBytes, _ := io.ReadAll(landResp.Body)
	_ = landResp.Body.Close()
	landHTML := string(landHTMLBytes)
	if landResp.StatusCode != http.StatusOK {
		t.Fatalf("访问分享落地页期望 200，实际=%d", landResp.StatusCode)
	}
	if strings.Contains(landHTML, ".innerHTML") {
		t.Fatalf("公开分享落地页严禁使用 innerHTML 拼接动态内容:\n%s", landHTML)
	}
	if !strings.Contains(landHTML, "createTextNode") || !strings.Contains(landHTML, "createElement('button')") {
		t.Fatalf("公开分享落地页应使用安全 DOM API 构建路径与按钮:\n%s", landHTML)
	}

	cancelRun()
	if rErr := <-errCh; rErr != nil {
		t.Fatalf("无头冷启动测试退出报错: %v", rErr)
	}
}

func TestWebConsoleLoginSameOriginGuardAndNoLockoutPoisoning(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	const adminPwd = "HeadlessLoginGuard#2026"
	t.Setenv("ROCKPAN_VAULT_KEY_FILE", filepath.Join(dataDir, "vault.key"))
	t.Setenv("ROCKPAN_ADMIN_PASSWORD", adminPwd)
	t.Setenv("ROCKPAN_MASTER_PASSWORD", "")

	runCtx, cancelRun := context.WithCancel(ctx)
	defer cancelRun()
	readyCh := make(chan string, 1)
	errCh := make(chan error, 1)
	go func() {
		errCh <- runHeadless(runCtx, HeadlessConfig{
			DataDir:    dataDir,
			GWAddr:     "127.0.0.1:0",
			APIAddr:    "127.0.0.1:0",
			WebConsole: true,
			OnReady: func(_, apiAddr string) {
				readyCh <- apiAddr
			},
		})
	}()

	var apiBase string
	select {
	case apiAddr := <-readyCh:
		apiBase = "http://" + apiAddr
	case rErr := <-errCh:
		t.Fatalf("runHeadless 启动失败: %v", rErr)
	case <-time.After(10 * time.Second):
		t.Fatalf("runHeadless 就绪超时")
	}

	noRedirCli := &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Timeout:       10 * time.Second,
	}

	// 1. 跨站表单 POST 与空 Origin+Referer 表单 POST 连续发送 6 次：均须返回 403，且不得增加 loginLimiter 失败计数。
	for i := 0; i < 6; i++ {
		formBody := url.Values{"passphrase": {"wrong-pass-attempt"}}.Encode()
		req1, _ := http.NewRequest(http.MethodPost, apiBase+"/api/console/login", strings.NewReader(formBody))
		req1.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req1.Header.Set("Origin", "https://evil.example.com")
		resp1, err := noRedirCli.Do(req1)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp1.Body.Close()
		if resp1.StatusCode != http.StatusForbidden {
			t.Fatalf("跨站表单登录第 %d 次期望 403，实际=%d", i+1, resp1.StatusCode)
		}

		req2, _ := http.NewRequest(http.MethodPost, apiBase+"/api/console/login", strings.NewReader(formBody))
		req2.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		resp2, err := noRedirCli.Do(req2)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp2.Body.Close()
		if resp2.StatusCode != http.StatusForbidden {
			t.Fatalf("空 Origin+Referer 表单登录第 %d 次期望 403，实际=%d", i+1, resp2.StatusCode)
		}

		// 2. 缺少 X-RockPan-Client 的 JSON 登录（即便带同源 Origin）也必须返回 403 且不计入限流。
		req3, _ := http.NewRequest(http.MethodPost, apiBase+"/api/console/login", strings.NewReader(`{"passphrase":"wrong-json"}`))
		req3.Header.Set("Content-Type", "application/json")
		req3.Header.Set("Origin", apiBase)
		resp3, err := noRedirCli.Do(req3)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp3.Body.Close()
		if resp3.StatusCode != http.StatusForbidden {
			t.Fatalf("缺少 X-RockPan-Client 的 JSON 登录第 %d 次期望 403，实际=%d", i+1, resp3.StatusCode)
		}
	}

	// 3. 前述 18 次非法请求均未污染 loginLimiter：无 JS 同源表单提交（不带 X-RockPan-Client，仅带同源 Origin）仍可一次登录成功并 303 重定向。
	goodForm := url.Values{"passphrase": {adminPwd}}.Encode()
	formReq, _ := http.NewRequest(http.MethodPost, apiBase+"/api/console/login", strings.NewReader(goodForm))
	formReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	formReq.Header.Set("Origin", apiBase)
	formReq.Header.Set("Accept", "text/html,application/xhtml+xml")
	formResp, err := noRedirCli.Do(formReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = formResp.Body.Close()
	if formResp.StatusCode != http.StatusSeeOther || formResp.Header.Get("Location") != "/" {
		t.Fatalf("合法同源无 JS 表单登录期望 303 -> /（未被跨站请求触发 429），实际=%d loc=%q", formResp.StatusCode, formResp.Header.Get("Location"))
	}

	// 4. 带同源 Origin + X-RockPan-Client 的 JSON 登录也可正常工作。
	jsonReq, _ := http.NewRequest(http.MethodPost, apiBase+"/api/console/login", strings.NewReader(`{"passphrase":"`+adminPwd+`"}`))
	jsonReq.Header.Set("Content-Type", "application/json")
	jsonReq.Header.Set("Origin", apiBase)
	jsonReq.Header.Set("X-RockPan-Client", "webview")
	jsonResp, err := noRedirCli.Do(jsonReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = jsonResp.Body.Close()
	if jsonResp.StatusCode != http.StatusOK {
		t.Fatalf("合法 JSON 登录期望 200，实际=%d", jsonResp.StatusCode)
	}

	cancelRun()
	if rErr := <-errCh; rErr != nil {
		t.Fatalf("退出报错: %v", rErr)
	}
}

func TestWebConsoleHeadlessUnlockLockAutoMountRace(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	const masterPwd = "HeadlessRaceMaster#2026"
	const adminPwd = "HeadlessRaceAdmin#2026"
	const gwUser = "raceuser"
	const gwKey = "race-gateway-secret-key"

	t.Setenv("ROCKPAN_VAULT_KEY_FILE", filepath.Join(dataDir, "vault.key"))
	t.Setenv("ROCKPAN_ADMIN_PASSWORD", adminPwd)
	t.Setenv("ROCKPAN_MASTER_PASSWORD", "")

	// 1. 构造可控百度网页会话上游：Init() 同步请求 /api/quota，可精确门控首轮锁定取消与二轮再解锁。
	var (
		phase           atomic.Int32 // 1=首轮解锁阻塞等待取消，2=二轮解锁暂停后放行，3=自由放行
		inFlight        atomic.Int32
		maxInFlight     atomic.Int32
		ctxCanceledSeen atomic.Bool
		secondMountHits atomic.Int32
	)
	phase.Store(1)
	enteredPhase1 := make(chan struct{}, 1)
	enteredPhase2 := make(chan struct{}, 1)
	releasePhase2 := make(chan struct{})

	gatedUpstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/m2/api/quota" {
			secondMountHits.Add(1)
			_, _ = w.Write([]byte(`{"errno":0,"total":1000,"used":10}`))
			return
		}
		if r.URL.Path == "/m1/api/quota" {
			cur := inFlight.Add(1)
			for {
				prev := maxInFlight.Load()
				if cur <= prev || maxInFlight.CompareAndSwap(prev, cur) {
					break
				}
			}
			defer inFlight.Add(-1)

			switch phase.Load() {
			case 1:
				select {
				case enteredPhase1 <- struct{}{}:
				default:
				}
				<-r.Context().Done()
				ctxCanceledSeen.Store(true)
				return
			case 2:
				select {
				case enteredPhase2 <- struct{}{}:
				default:
				}
				select {
				case <-releasePhase2:
				case <-r.Context().Done():
					return
				}
				phase.Store(3)
			}
			_, _ = w.Write([]byte(`{"errno":0,"total":1000,"used":10}`))
			return
		}
		_, _ = w.Write([]byte(`{"errno":0,"list":[]}`))
	}))
	defer gatedUpstream.Close()

	// 2. 预置主密码 Vault 与两个 AutoMount=true 的百度网页会话账号（用于验证取消后跳过后续挂载且锁后零残留）。
	st, err := store.Open(ctx, filepath.Join(dataDir, "rockpan.db"))
	if err != nil {
		t.Fatal(err)
	}
	vl := vault.New(nil)
	env, err := vl.InitNew(masterPwd)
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
	seedBaidu := func(accID, mntID, vfsPath, basePrefix string) {
		addRaw, _ := json.Marshal(map[string]any{
			"auth_mode":             "web_cookie",
			"bduss":                 "bd_" + accID,
			"stoken":                "st_" + accID,
			"bdstoken":              "bds_" + accID,
			"pan_base_url":          gatedUpstream.URL + basePrefix,
			"pcs_download_base_url": gatedUpstream.URL + basePrefix,
			"pcs_upload_base_url":   gatedUpstream.URL + basePrefix,
		})
		cipherBlob, nonce, sErr := vl.SealCredential(accID, addRaw)
		if sErr != nil {
			t.Fatal(sErr)
		}
		if sErr := st.SaveAccountWithCredential(ctx, store.Account{
			ID:            accID,
			Driver:        baidu.DriverName,
			Label:         accID,
			PrimaryDriver: baidu.DriverName,
			Status:        "ok",
		}, store.Credential{
			AccountID: accID,
			Cipher:    cipherBlob,
			Nonce:     nonce,
		}); sErr != nil {
			t.Fatal(sErr)
		}
		if sErr := st.SaveMount(ctx, store.Mount{
			ID:        mntID,
			AccountID: accID,
			VFSPath:   vfsPath,
			Profile:   vfs.ProfileDocs,
			AutoMount: true,
			LinkMode:  "proxy",
		}); sErr != nil {
			t.Fatal(sErr)
		}
	}
	seedBaidu("acc-race-1", "mnt-race-1", "/race1", "/m1")
	seedBaidu("acc-race-2", "mnt-race-2", "/race2", "/m2")
	_ = st.Close()

	runCtx, cancelRun := context.WithCancel(ctx)
	defer cancelRun()
	type readyAddrs struct {
		gwAddr  string
		apiAddr string
	}
	readyCh := make(chan readyAddrs, 1)
	errCh := make(chan error, 1)
	go func() {
		errCh <- runHeadless(runCtx, HeadlessConfig{
			DataDir:      dataDir,
			GWAddr:       "127.0.0.1:0",
			APIAddr:      "127.0.0.1:0",
			WebConsole:   true,
			BasicUser:    gwUser,
			BasicAuthKey: gwKey,
			OnReady: func(gwAddr, apiAddr string) {
				readyCh <- readyAddrs{gwAddr: gwAddr, apiAddr: apiAddr}
			},
		})
	}()

	var gwBase, apiBase string
	select {
	case a := <-readyCh:
		gwBase = "http://" + a.gwAddr
		apiBase = "http://" + a.apiAddr
	case rErr := <-errCh:
		t.Fatalf("runHeadless 启动失败: %v", rErr)
	case <-time.After(10 * time.Second):
		t.Fatalf("runHeadless 就绪超时")
	}

	jar, _ := cookiejar.New(nil)
	cli := &http.Client{Jar: jar, Timeout: 10 * time.Second}
	postAPI := func(path, body string) (*http.Response, []byte) {
		t.Helper()
		req, _ := http.NewRequest(http.MethodPost, apiBase+path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", apiBase)
		req.Header.Set("X-RockPan-Client", "webview")
		resp, dErr := cli.Do(req)
		if dErr != nil {
			t.Fatal(dErr)
		}
		raw, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		return resp, raw
	}

	if resp, raw := postAPI("/api/console/login", `{"passphrase":"`+adminPwd+`"}`); resp.StatusCode != http.StatusOK {
		t.Fatalf("登录失败: %d %s", resp.StatusCode, string(raw))
	}

	// (a) 首次解锁触发异步自动挂载 -> 等待确认进入恢复 -> 立即手动锁定：锁定取消并等待恢复退出，不触发后续挂载且锁后零挂载残留。
	if resp, raw := postAPI("/api/vault/unlock", `{"password":"`+masterPwd+`"}`); resp.StatusCode != http.StatusOK {
		t.Fatalf("首次解锁失败: %d %s", resp.StatusCode, string(raw))
	}
	select {
	case <-enteredPhase1:
	case <-time.After(5 * time.Second):
		t.Fatalf("等待首次自动挂载进入上游超时")
	}

	if resp, raw := postAPI("/api/vault/lock", `{}`); resp.StatusCode != http.StatusOK {
		t.Fatalf("恢复进行中手动锁定失败: %d %s", resp.StatusCode, string(raw))
	}
	waitCancel := time.Now().Add(2 * time.Second)
	for time.Now().Before(waitCancel) && !ctxCanceledSeen.Load() {
		time.Sleep(15 * time.Millisecond)
	}
	if !ctxCanceledSeen.Load() {
		t.Fatalf("OnVaultLocked 应取消在途自动挂载恢复上下文")
	}
	if hits := secondMountHits.Load(); hits != 0 {
		t.Fatalf("锁定取消后恢复协程应在步骤间提前退出，不应再激活后续挂载 mnt-race-2，实际 hits=%d", hits)
	}

	// 验证锁后 WebDAV 根目录零挂载残留。
	pfReq, _ := http.NewRequest("PROPFIND", gwBase+"/", nil)
	pfReq.Header.Set("Depth", "1")
	pfReq.SetBasicAuth(gwUser, gwKey)
	pfResp, err := cli.Do(pfReq)
	if err != nil {
		t.Fatal(err)
	}
	pfBody, _ := io.ReadAll(pfResp.Body)
	_ = pfResp.Body.Close()
	if strings.Contains(string(pfBody), "/race1") || strings.Contains(string(pfBody), "/race2") {
		t.Fatalf("锁定后 VFS 不应残留挂载:\n%s", string(pfBody))
	}

	// (b) 再次解锁：新代际恢复暂停期间 auto_mount_in_progress 必须保持 true（无过早清零），放行后仅挂载一次且无并发重复。
	phase.Store(2)
	if resp, raw := postAPI("/api/vault/unlock", `{"password":"`+masterPwd+`"}`); resp.StatusCode != http.StatusOK {
		t.Fatalf("二次解锁失败: %d %s", resp.StatusCode, string(raw))
	}
	select {
	case <-enteredPhase2:
	case <-time.After(5 * time.Second):
		t.Fatalf("等待二次自动挂载进入上游超时")
	}

	readAutoMountInProgress := func() bool {
		resp, gErr := cli.Get(apiBase + "/api/drives")
		if gErr != nil {
			t.Fatal(gErr)
		}
		raw, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		var dto struct {
			AutoMountInProgress bool `json:"auto_mount_in_progress"`
		}
		_ = json.Unmarshal(raw, &dto)
		return dto.AutoMountInProgress
	}
	if !readAutoMountInProgress() {
		t.Fatalf("二次解锁恢复进行中，auto_mount_in_progress 不得被过早清零")
	}

	close(releasePhase2)
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) && readAutoMountInProgress() {
		time.Sleep(40 * time.Millisecond)
	}
	if readAutoMountInProgress() {
		t.Fatalf("二次解锁恢复完成后 auto_mount_in_progress 应归零")
	}
	if got := maxInFlight.Load(); got != 1 {
		t.Fatalf("解锁->锁定->再次解锁全程不得并发重复恢复挂载，期望 maxInFlight=1，实际=%d", got)
	}

	pfResp2, err := cli.Do(pfReq)
	if err != nil {
		t.Fatal(err)
	}
	pfBody2, _ := io.ReadAll(pfResp2.Body)
	_ = pfResp2.Body.Close()
	if !strings.Contains(string(pfBody2), "/race1") || !strings.Contains(string(pfBody2), "/race2") {
		t.Fatalf("二次解锁完成后应成功恢复 /race1 与 /race2 挂载:\n%s", string(pfBody2))
	}

	cancelRun()
	if rErr := <-errCh; rErr != nil {
		t.Fatalf("退出报错: %v", rErr)
	}
}

func TestHeadlessVaultLockBoundedWaitAndAbortOnTimeout(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	const (
		adminPwd  = "Admin-LockWait-2026!"
		masterPwd = "Master-LockWait-2026!"
		gwUser    = "rockpan"
		gwKey     = "gw-lockwait-secret-key"
	)
	t.Setenv("ROCKPAN_VAULT_KEY_FILE", filepath.Join(dataDir, "vault.key"))
	t.Setenv(adminPassEnvName, adminPwd)
	t.Setenv("ROCKPAN_MASTER_PASSWORD", "")

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/quota":
			_, _ = w.Write([]byte(`{"errno":0,"total":1000,"used":10}`))
		default:
			_, _ = w.Write([]byte(`{"errno":0,"list":[]}`))
		}
	}))
	defer upstream.Close()

	st, err := store.Open(ctx, filepath.Join(dataDir, "rockpan.db"))
	if err != nil {
		t.Fatal(err)
	}
	vl := vault.New(nil)
	env, err := vl.InitNew(masterPwd)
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
	addRaw, _ := json.Marshal(map[string]any{
		"auth_mode":             "web_cookie",
		"bduss":                 "bd_wait",
		"stoken":                "st_wait",
		"bdstoken":              "bds_wait",
		"pan_base_url":          upstream.URL,
		"pcs_download_base_url": upstream.URL,
		"pcs_upload_base_url":   upstream.URL,
	})
	cipherBlob, nonce, err := vl.SealCredential("acc-wait-1", addRaw)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SaveAccountWithCredential(ctx, store.Account{
		ID:            "acc-wait-1",
		Driver:        baidu.DriverName,
		Label:         "acc-wait-1",
		PrimaryDriver: baidu.DriverName,
		Status:        "ok",
	}, store.Credential{
		AccountID: "acc-wait-1",
		Cipher:    cipherBlob,
		Nonce:     nonce,
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveMount(ctx, store.Mount{
		ID:        "mnt-wait-1",
		AccountID: "acc-wait-1",
		VFSPath:   "/wait1",
		Profile:   vfs.ProfileDocs,
		AutoMount: true,
		LinkMode:  "proxy",
	}); err != nil {
		t.Fatal(err)
	}
	_ = st.Close()

	var phase atomic.Int32
	phase.Store(1)

	entered1 := make(chan struct{}, 1)
	release1 := make(chan struct{})
	var release1Once sync.Once
	unblock1 := func() { release1Once.Do(func() { close(release1) }) }
	t.Cleanup(unblock1)
	var exited1 atomic.Bool

	entered2 := make(chan struct{}, 1)
	release2 := make(chan struct{})
	var release2Once sync.Once
	unblock2 := func() { release2Once.Do(func() { close(release2) }) }
	t.Cleanup(unblock2)

	runCtx, cancelRun := context.WithCancel(ctx)
	defer cancelRun()
	type readyAddrs struct {
		gwAddr  string
		apiAddr string
	}
	readyCh := make(chan readyAddrs, 1)
	errCh := make(chan error, 1)
	go func() {
		errCh <- runHeadless(runCtx, HeadlessConfig{
			DataDir:              dataDir,
			GWAddr:               "127.0.0.1:0",
			APIAddr:              "127.0.0.1:0",
			WebConsole:           true,
			BasicUser:            gwUser,
			BasicAuthKey:         gwKey,
			vaultLockWaitTimeout: 180 * time.Millisecond,
			activateMountHook: func(callCtx context.Context, m store.Mount, next func(context.Context, store.Mount) error) error {
				switch phase.Load() {
				case 1:
					select {
					case entered1 <- struct{}{}:
					default:
					}
					// 刻意等待测试门闩释放，验证未退出前 /api/vault/lock 不得提前返回。
					<-release1
					exited1.Store(true)
					return callCtx.Err()
				case 2:
					select {
					case entered2 <- struct{}{}:
					default:
					}
					// 模拟卡死驱动忽略 ctx 取消，验证等待超时后 /api/vault/lock 返回 503 且保持未锁态。
					<-release2
					return callCtx.Err()
				default:
					return next(callCtx, m)
				}
			},
			OnReady: func(gwAddr, apiAddr string) {
				readyCh <- readyAddrs{gwAddr: gwAddr, apiAddr: apiAddr}
			},
		})
	}()

	var gwBase, apiBase string
	select {
	case a := <-readyCh:
		gwBase = "http://" + a.gwAddr
		apiBase = "http://" + a.apiAddr
	case rErr := <-errCh:
		t.Fatalf("runHeadless 启动失败: %v", rErr)
	case <-time.After(10 * time.Second):
		t.Fatalf("runHeadless 就绪超时")
	}

	jar, _ := cookiejar.New(nil)
	cli := &http.Client{Jar: jar, Timeout: 10 * time.Second}
	postAPI := func(path, body string) (*http.Response, []byte) {
		t.Helper()
		req, _ := http.NewRequest(http.MethodPost, apiBase+path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", apiBase)
		req.Header.Set("X-RockPan-Client", "webview")
		resp, dErr := cli.Do(req)
		if dErr != nil {
			t.Fatal(dErr)
		}
		raw, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		return resp, raw
	}
	isVaultUnlocked := func() bool {
		resp, gErr := cli.Get(apiBase + "/api/vault/status")
		if gErr != nil {
			t.Fatal(gErr)
		}
		raw, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		var dto struct {
			Unlocked bool `json:"unlocked"`
		}
		_ = json.Unmarshal(raw, &dto)
		return dto.Unlocked
	}

	if resp, raw := postAPI("/api/console/login", `{"passphrase":"`+adminPwd+`"}`); resp.StatusCode != http.StatusOK {
		t.Fatalf("登录失败: %d %s", resp.StatusCode, string(raw))
	}

	// (a) 旧恢复未退出前 /api/vault/lock 不得提前返回；释放退出后才完成锁箱与清理。
	if resp, raw := postAPI("/api/vault/unlock", `{"password":"`+masterPwd+`"}`); resp.StatusCode != http.StatusOK {
		t.Fatalf("阶段 1 解锁失败: %d %s", resp.StatusCode, string(raw))
	}
	select {
	case <-entered1:
	case <-time.After(5 * time.Second):
		t.Fatalf("等待阶段 1 进入激活钩子超时")
	}

	lockDone1 := make(chan int, 1)
	go func() {
		resp, _ := postAPI("/api/vault/lock", `{}`)
		lockDone1 <- resp.StatusCode
	}()
	select {
	case code := <-lockDone1:
		t.Fatalf("旧恢复协程尚未退出前 /api/vault/lock 不得提前返回，实际提前返回 status=%d", code)
	case <-time.After(70 * time.Millisecond):
	}
	unblock1()
	select {
	case code := <-lockDone1:
		if code != http.StatusOK {
			t.Fatalf("释放恢复后 /api/vault/lock 期望 200，实际=%d", code)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("释放恢复后等待 /api/vault/lock 完成超时")
	}
	if !exited1.Load() || isVaultUnlocked() {
		t.Fatalf("锁定返回后应确认恢复已退出且 Vault 已锁定: exited=%v unlocked=%v", exited1.Load(), isVaultUnlocked())
	}

	// (b) 恢复卡死超出等待上限时，/api/vault/lock 必须中止并返回 503 且保持未锁态（无假锁定）。
	phase.Store(2)
	if resp, raw := postAPI("/api/vault/unlock", `{"password":"`+masterPwd+`"}`); resp.StatusCode != http.StatusOK {
		t.Fatalf("阶段 2 解锁失败: %d %s", resp.StatusCode, string(raw))
	}
	select {
	case <-entered2:
	case <-time.After(5 * time.Second):
		t.Fatalf("等待阶段 2 进入激活钩子超时")
	}
	if resp, raw := postAPI("/api/vault/lock", `{}`); resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("恢复超时未退出时 /api/vault/lock 期望 503，实际=%d body=%s", resp.StatusCode, string(raw))
	}
	if !isVaultUnlocked() {
		t.Fatalf("锁定中止后 Vault 必须保持未锁态（严禁假锁定）")
	}
	// 首次 503 超时后立即再次锁定：旧恢复仍在途，必须继续等待并返回 503，绝不跳过在途挂载。
	if resp, raw := postAPI("/api/vault/lock", `{}`); resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("首次 503 后旧恢复仍在途，立即再次 /api/vault/lock 期望仍返回 503，实际=%d body=%s", resp.StatusCode, string(raw))
	}
	if !isVaultUnlocked() {
		t.Fatalf("二次 503 中止后无头端 Vault 仍必须保持未锁态")
	}

	// (c) 503 超时后直接释放卡死且不先重试锁定，旧恢复协程退出必须主动将 auto_mount_in_progress 归零，随后再锁定成功并再解锁恢复挂载。
	unblock2()
	readAutoMountInProgress := func() bool {
		resp, gErr := cli.Get(apiBase + "/api/drives")
		if gErr != nil {
			t.Fatal(gErr)
		}
		raw, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		var dto struct {
			AutoMountInProgress bool `json:"auto_mount_in_progress"`
		}
		_ = json.Unmarshal(raw, &dto)
		return dto.AutoMountInProgress
	}
	inProgDeadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(inProgDeadline) && readAutoMountInProgress() {
		time.Sleep(25 * time.Millisecond)
	}
	if readAutoMountInProgress() {
		t.Fatalf("503 超时后释放旧恢复协程退出，未重试锁定前无头端 auto_mount_in_progress 应回归 false")
	}
	if resp, raw := postAPI("/api/vault/lock", `{}`); resp.StatusCode != http.StatusOK {
		t.Fatalf("卡死恢复退出后再次锁定应返回 200，实际=%d %s", resp.StatusCode, string(raw))
	}
	if isVaultUnlocked() {
		t.Fatalf("二次锁定后 Vault 应处于锁定态")
	}
	phase.Store(3)
	if resp, raw := postAPI("/api/vault/unlock", `{"password":"`+masterPwd+`"}`); resp.StatusCode != http.StatusOK {
		t.Fatalf("再解锁失败: %d %s", resp.StatusCode, string(raw))
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		pfReq, _ := http.NewRequest("PROPFIND", gwBase+"/", nil)
		pfReq.Header.Set("Depth", "1")
		pfReq.SetBasicAuth(gwUser, gwKey)
		pfResp, pErr := cli.Do(pfReq)
		if pErr == nil {
			body, _ := io.ReadAll(pfResp.Body)
			_ = pfResp.Body.Close()
			if strings.Contains(string(body), "/wait1") {
				break
			}
		}
		time.Sleep(40 * time.Millisecond)
	}
	pfReq, _ := http.NewRequest("PROPFIND", gwBase+"/", nil)
	pfReq.Header.Set("Depth", "1")
	pfReq.SetBasicAuth(gwUser, gwKey)
	pfResp, err := cli.Do(pfReq)
	if err != nil {
		t.Fatal(err)
	}
	pfBody, _ := io.ReadAll(pfResp.Body)
	_ = pfResp.Body.Close()
	if !strings.Contains(string(pfBody), "/wait1") {
		t.Fatalf("再解锁后期望恢复 /wait1 挂载:\n%s", string(pfBody))
	}

	cancelRun()
	if rErr := <-errCh; rErr != nil {
		t.Fatalf("退出报错: %v", rErr)
	}
}
