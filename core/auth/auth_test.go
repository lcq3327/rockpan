package auth

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestOAuthDefaultsUninjectedAndCapabilities(t *testing.T) {
	restore := SetOAuthDefaultsForTest(OAuthDefaults{})
	defer restore()

	// 验证公开源码默认未注入态。
	if BaiduClientID != "" || BaiduClientSecret != "" || GoogleClientID != "" || GoogleClientSecret != "" || OAuthWorkerURL != "" {
		t.Fatalf("源码仓默认值必须全为空，避免密钥入库")
	}

	caps := CurrentCapabilities()
	if caps.PrivateOAuthInjected || caps.WorkerConfigured {
		t.Fatalf("未注入态能力摘要异常: %+v", caps)
	}
	if caps.Baidu.Mode != "manual" || caps.Baidu.RecommendedChannel != "manual" || caps.Baidu.OneClickSupported {
		t.Fatalf("未注入态百度能力应降级为 manual: %+v", caps.Baidu)
	}
	if caps.Google.Mode != "manual" || caps.Google.RecommendedChannel != "manual" || caps.Google.OneClickSupported {
		t.Fatalf("未注入态 Google 能力应降级为 manual: %+v", caps.Google)
	}
	if caps.OneDrive.Mode != "manual" || caps.OneDrive.RecommendedChannel != "manual" || caps.OneDrive.OneClickSupported {
		t.Fatalf("未注入态 OneDrive 能力应降级为 manual: %+v", caps.OneDrive)
	}
}

func TestOAuthDefaultsInjectedDirectAndZeroSecretLeak(t *testing.T) {
	bdID := "TEST_BD_APP_ID_123456"
	bdSec := "TEST_BD_PRIV_SECRET_NEVER_EXPOSE_9876"
	gdID := "TEST_GD_CLIENT_ID_654321.apps.googleusercontent.com"
	gdSec := "TEST_GD_PRIV_SECRET_NEVER_EXPOSE_5432"

	restore := SetOAuthDefaultsForTest(OAuthDefaults{
		Baidu:  OAuthAppConfig{ClientID: bdID, ClientSecret: bdSec},
		Google: OAuthAppConfig{ClientID: gdID, ClientSecret: gdSec},
	})
	defer restore()

	caps := CurrentCapabilities()
	if !caps.PrivateOAuthInjected || caps.WorkerConfigured {
		t.Fatalf("直连注入态能力开关异常: %+v", caps)
	}
	if !caps.Baidu.PrivateOAuthReady || !caps.Baidu.DirectSecretReady || caps.Baidu.RecommendedChannel != "device_qr" || caps.Baidu.Mode != "private_direct" {
		t.Fatalf("注入态百度推荐通道异常: %+v", caps.Baidu)
	}
	if !caps.Google.PrivateOAuthReady || !caps.Google.DirectSecretReady || caps.Google.RecommendedChannel != "local_oauth" || caps.Google.Mode != "private_direct" {
		t.Fatalf("注入态 Google 推荐通道异常: %+v", caps.Google)
	}

	capsJSON, err := json.Marshal(caps)
	if err != nil {
		t.Fatal(err)
	}
	d := CurrentOAuthDefaults()
	cfgJSON, _ := json.Marshal(d.Baidu)
	combined := string(capsJSON) + "\n" + string(cfgJSON) + "\n" + d.Baidu.String() + "\n" + d.Google.String()

	for _, forbidden := range []string{bdSec, gdSec, bdID, gdID} {
		if strings.Contains(combined, forbidden) {
			t.Fatalf("公开能力或摘要中禁止泄露明文凭据 %q，输出=%s", forbidden, combined)
		}
	}
	if caps.Baidu.ClientIDMask == "" || caps.Google.ClientIDMask == "" {
		t.Fatalf("注入后应生成脱敏后的 client_id_mask: %+v", caps)
	}
}

func TestWorkerURLValidationAndExchange(t *testing.T) {
	badURLs := []string{
		"",
		"http://oauth.example.workers.dev",
		"https://user:pass@oauth.example.workers.dev",
		"https://oauth.example.workers.dev?foo=bar",
		"https://oauth.example.workers.dev#hash",
		"https://169.254.169.254/latest",
		"https://api.oplist.org",
		"https://sub.oplist.org",
		"https://api.extscreen.com",
	}
	for _, u := range badURLs {
		if err := ValidateWorkerURL(u); err == nil {
			t.Fatalf("不安全的 Worker URL %q 必须被拦截", u)
		}
	}

	if err := ValidateWorkerURL("https://my-oauth.example.workers.dev"); err != nil {
		t.Fatalf("合法 HTTPS 私有 Worker 应放行，实际=%v", err)
	}
	renewEP, err := WorkerRenewEndpoint("https://my-oauth.example.workers.dev/")
	if err != nil || renewEP != "https://my-oauth.example.workers.dev/renew" {
		t.Fatalf("WorkerRenewEndpoint 结果异常: ep=%q err=%v", renewEP, err)
	}

	// 启动本地 TLS 模拟 Cloudflare Worker，验证无本地 secret 换码与错误脱敏。
	var leakedTestToken = "SENSITIVE_UPSTREAM_TOKEN_ABCD1234"
	workerSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/exchange" || r.Method != http.MethodPost {
			http.NotFound(w, r)
			return
		}
		raw, _ := io.ReadAll(r.Body)
		if bytes.Contains(raw, []byte("client_secret")) {
			http.Error(w, "client_secret must not be sent from client", http.StatusBadRequest)
			return
		}
		var req map[string]string
		_ = json.Unmarshal(raw, &req)
		w.Header().Set("Content-Type", "application/json")
		if req["code"] == "fail_code" {
			w.WriteHeader(http.StatusBadGateway)
			_, _ = fmt.Fprintf(w, `{"error":"bad_code","error_description":"access_token=%s failed"}`, leakedTestToken)
			return
		}
		_, _ = fmt.Fprintf(w, `{"access_token":"wk_at_ok","refresh_token":"wk_rt_ok_999","expires_in":3600}`)
	}))
	defer workerSrv.Close()

	res, err := ExchangeCodeViaWorker(
		context.Background(),
		workerSrv.Client(),
		workerSrv.URL,
		"gdrive",
		"auth_code_123",
		"http://127.0.0.1:51234/callback",
		"pkce_ver_xyz",
		"",
	)
	if err != nil {
		t.Fatalf("ExchangeCodeViaWorker 成功路径失败: %v", err)
	}
	if res.RefreshToken != "wk_rt_ok_999" || res.AccessToken != "wk_at_ok" {
		t.Fatalf("Worker 返回令牌异常: %+v", res)
	}

	_, err = ExchangeCodeViaWorker(
		context.Background(),
		workerSrv.Client(),
		workerSrv.URL,
		"gdrive",
		"fail_code",
		"http://127.0.0.1:51234/callback",
		"pkce_ver_xyz",
		"",
	)
	if err == nil {
		t.Fatalf("Worker 错误响应必须返回错误")
	}
	if strings.Contains(err.Error(), leakedTestToken) {
		t.Fatalf("Worker 错误信息未经过 vault.Redact 脱敏: %s", err.Error())
	}
}

func TestDetectLocalProxiesParallelWithin300ms(t *testing.T) {
	// 1. 本地模拟 HTTP 代理监听器
	httpLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer httpLn.Close()
	go func() {
		for {
			c, err := httpLn.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				buf := make([]byte, 256)
				_, _ = conn.Read(buf)
				_, _ = io.WriteString(conn, "HTTP/1.1 200 Connection Established\r\n\r\n")
			}(c)
		}
	}()
	httpPort := httpLn.Addr().(*net.TCPAddr).Port

	// 2. 本地模拟 SOCKS5 代理监听器
	socksLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer socksLn.Close()
	go func() {
		for {
			c, err := socksLn.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				var hdr [3]byte
				if _, err := io.ReadFull(conn, hdr[:]); err == nil && hdr[0] == 0x05 {
					_, _ = conn.Write([]byte{0x05, 0x00})
				}
			}(c)
		}
	}()
	socksPort := socksLn.Addr().(*net.TCPAddr).Port

	// 3. 本地模拟非代理普通 TCP 监听（必须被协议握手过滤掉）
	noiseLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer noiseLn.Close()
	go func() {
		for {
			c, err := noiseLn.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				_, _ = io.WriteString(conn, "SSH-2.0-FakeBanner\r\n")
			}(c)
		}
	}()
	noisePort := noiseLn.Addr().(*net.TCPAddr).Port

	// 4. 构造一批已关闭端口模拟未运行的代理软件
	closedPorts := make([]int, 0, 4)
	for i := 0; i < 4; i++ {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		closedPorts = append(closedPorts, ln.Addr().(*net.TCPAddr).Port)
		_ = ln.Close()
	}

	candidates := []ProxyCandidate{
		{URL: fmt.Sprintf("http://127.0.0.1:%d", closedPorts[0]), Scheme: "http", Port: closedPorts[0], Source: "builtin", Label: "closed-0"},
		{URL: fmt.Sprintf("http://127.0.0.1:%d", noisePort), Scheme: "http", Port: noisePort, Source: "builtin", Label: "non-proxy-noise"},
		{URL: fmt.Sprintf("http://127.0.0.1:%d", closedPorts[1]), Scheme: "http", Port: closedPorts[1], Source: "builtin", Label: "closed-1"},
		{URL: fmt.Sprintf("socks5://127.0.0.1:%d", socksPort), Scheme: "socks5", Port: socksPort, Source: "builtin", Label: "mock-socks5"},
		{URL: fmt.Sprintf("http://127.0.0.1:%d", closedPorts[2]), Scheme: "http", Port: closedPorts[2], Source: "builtin", Label: "closed-2"},
		{URL: fmt.Sprintf("http://127.0.0.1:%d", httpPort), Scheme: "http", Port: httpPort, Source: "builtin", Label: "mock-http"},
		{URL: fmt.Sprintf("socks5://127.0.0.1:%d", closedPorts[3]), Scheme: "socks5", Port: closedPorts[3], Source: "builtin", Label: "closed-3"},
	}

	t0 := time.Now()
	res := DetectLocalProxiesWithOptions(context.Background(), ProxyDetectOptions{
		Timeout:    DefaultProxyDetectTimeout,
		Candidates: candidates,
		SkipEnv:    true,
	})
	wall := time.Since(t0)

	if wall >= 300*time.Millisecond || res.ElapsedMs >= 300 {
		t.Fatalf("代理并行探测耗时超标 (<300ms): wall=%v elapsed_ms=%d", wall, res.ElapsedMs)
	}
	if !res.Found || len(res.Proxies) != 2 {
		t.Fatalf("期望精确识别 2 个真实代理并过滤噪声/关闭端口，实际=%+v", res)
	}
	if res.Recommended == "" {
		t.Fatalf("未返回推荐代理 URL: %+v", res)
	}

	// 验证完整默认探测函数（含环境变量和 6 个常见端口）也严格在 300ms 内返回。
	t1 := time.Now()
	defRes := DetectLocalProxies(context.Background())
	if time.Since(t1) >= 300*time.Millisecond || defRes.ElapsedMs >= 300 {
		t.Fatalf("默认 DetectLocalProxies 耗时超标 (<300ms): wall=%v elapsed_ms=%d", time.Since(t1), defRes.ElapsedMs)
	}
}

func TestDetectLocalProxiesEnvPriorityAndNoCredentialLeak(t *testing.T) {
	envMock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer envMock.Close()

	// 即使环境变量中携带账密，探测结果也必须剥离明文用户名密码且保持环境变量最高优先级。
	uParts := strings.TrimPrefix(envMock.URL, "http://")
	secretUser := "env_proxy_user"
	secretPass := "ENV_PROXY_SECRET_PWD_7788"
	t.Setenv("HTTPS_PROXY", "http://"+secretUser+":"+secretPass+"@"+uParts)
	t.Setenv("HTTP_PROXY", "")
	t.Setenv("ALL_PROXY", "")

	res := DetectLocalProxies(context.Background())
	if !res.Found || res.Recommended != envMock.URL {
		t.Fatalf("期望环境变量代理优先命中 %s，实际=%+v", envMock.URL, res)
	}
	raw, _ := json.Marshal(res)
	if strings.Contains(string(raw), secretPass) || strings.Contains(string(raw), secretUser) {
		t.Fatalf("代理探测结果绝不可回传环境变量代理账密: %s", string(raw))
	}
}

func TestReleaseToolOAuthEnvCLIValidation(t *testing.T) {
	goBin := filepath.Join(runtime.GOROOT(), "bin", "go")
	if runtime.GOOS == "windows" {
		goBin += ".exe"
	}
	if _, err := os.Stat(goBin); err != nil {
		if p, lookErr := exec.LookPath("go"); lookErr == nil {
			goBin = p
		}
	}

	tmp := t.TempDir()
	// 1. 显式传入不存在的 --oauth-env 必须报错退出。
	missingPath := filepath.Join(tmp, "does-not-exist.env")
	badCmd := exec.Command(goBin, "run", "../../tools/release", "--root", tmp, "--oauth-env", missingPath, "--build-android-so")
	if out, err := badCmd.CombinedOutput(); err == nil {
		t.Fatalf("不存在的 --oauth-env 路径必须报错退出，实际输出:\n%s", string(out))
	}

	// 2. 准备模拟最小合规仓库与微型可执行文件，验证 --oauth-env 打包全流程零密钥打印且不入 sbom.json。
	fakeRepo := filepath.Join(tmp, "repo")
	if err := os.MkdirAll(filepath.Join(fakeRepo, "patches"), 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(fakeRepo, "LICENSE"), []byte("GNU AFFERO GENERAL PUBLIC LICENSE\nVersion 3\n"), 0o644)
	_ = os.WriteFile(filepath.Join(fakeRepo, "NOTICE"), []byte("RockPan\n7c26f1012c2951441233dce4ef309753fc76165d\n"), 0o644)
	_ = os.WriteFile(filepath.Join(fakeRepo, "THIRD-PARTY-NOTICES.md"), []byte("# Notices\n"), 0o644)
	_ = os.WriteFile(filepath.Join(fakeRepo, "patches", "SUMMARY.md"), []byte("# Summary\n"), 0o644)

	miniDir := filepath.Join(tmp, "minibin")
	_ = os.MkdirAll(miniDir, 0o755)
	_ = os.WriteFile(filepath.Join(miniDir, "go.mod"), []byte("module github.com/lcq3327/rockpan\n\ngo 1.26.4\n"), 0o644)
	_ = os.WriteFile(filepath.Join(miniDir, "main.go"), []byte("package main\nfunc main() {}\n"), 0o644)
	binName := "rockpan-core"
	if runtime.GOOS == "windows" {
		binName = "RockPan.exe"
	}
	binPath := filepath.Join(tmp, binName)
	buildMini := exec.Command(goBin, "build", "-o", binPath, ".")
	buildMini.Dir = miniDir
	if out, err := buildMini.CombinedOutput(); err != nil {
		t.Fatalf("编译测试用微型二进制失败: %v\n%s", err, string(out))
	}

	bdSec := "REL_TEST_BAIDU_SECRET_ABC_999"
	gdSec := "REL_TEST_GOOGLE_SECRET_XYZ_888"
	envPath := filepath.Join(tmp, "private-oauth.env")
	envContent := strings.Join([]string{
		"# test oauth env",
		"ROCKPAN_BAIDU_CLIENT_ID=rel_bd_id_12345",
		"ROCKPAN_BAIDU_CLIENT_SECRET=" + bdSec,
		"ROCKPAN_GOOGLE_CLIENT_ID=rel_gd_id_67890",
		"ROCKPAN_GOOGLE_CLIENT_SECRET=" + gdSec,
		"ROCKPAN_OAUTH_WORKER_URL=https://oauth-test.example.workers.dev",
	}, "\n")
	if err := os.WriteFile(envPath, []byte(envContent), 0o600); err != nil {
		t.Fatal(err)
	}

	outDir := filepath.Join(tmp, "dist")
	runRel := exec.Command(goBin, "run", "../../tools/release",
		"--root", fakeRepo,
		"--oauth-env", envPath,
		"--platform", "test-amd64",
		"--package-binary", binPath,
		"--out-dir", outDir,
	)
	outBytes, err := runRel.CombinedOutput()
	if err != nil {
		t.Fatalf("tools/release 执行失败: %v\n%s", err, string(outBytes))
	}
	outStr := string(outBytes)
	if !strings.Contains(outStr, "已启用私有 OAuth 构建期注入") {
		t.Fatalf("未输出私有 OAuth 注入启用状态: %s", outStr)
	}
	for _, secretVal := range []string{bdSec, gdSec, "rel_bd_id_12345", "rel_gd_id_67890"} {
		if strings.Contains(outStr, secretVal) {
			t.Fatalf("tools/release 控制台输出绝不可泄漏密钥或 ID (%q):\n%s", secretVal, outStr)
		}
	}

	// 验证非法的 http:// Worker 地址会被拦截。
	badEnv := filepath.Join(tmp, "bad-worker.env")
	_ = os.WriteFile(badEnv, []byte("ROCKPAN_OAUTH_WORKER_URL=http://insecure.workers.dev\n"), 0o600)
	badWorkerCmd := exec.Command(goBin, "run", "../../tools/release", "--root", tmp, "--oauth-env", badEnv, "--build-android-so")
	if out, err := badWorkerCmd.CombinedOutput(); err == nil {
		t.Fatalf("非 HTTPS Worker 地址必须被拦截报错:\n%s", string(out))
	}
}
