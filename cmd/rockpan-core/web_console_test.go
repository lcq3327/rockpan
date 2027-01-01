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
	"net/netip"
	"path/filepath"
	"strings"
	"testing"
	"time"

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
