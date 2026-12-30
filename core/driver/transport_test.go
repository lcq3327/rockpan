package driver_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/driver/fakedriver"
	"github.com/lcq3327/rockpan/core/store"
	"github.com/lcq3327/rockpan/core/vault"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func okDirectResponse() *http.Response {
	return &http.Response{
		StatusCode: http.StatusOK,
		Body:       http.NoBody,
		Header:     make(http.Header),
	}
}

func TestPolicyTransportDirectBypassesDomainFallback(t *testing.T) {
	var proxyHits, directHits atomic.Int32
	proxySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		proxyHits.Add(1)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer proxySrv.Close()

	pt := driver.NewPolicyTransport(roundTripFunc(func(_ *http.Request) (*http.Response, error) {
		directHits.Add(1)
		return okDirectResponse(), nil
	}))
	pt.SetDomainFallbackProxy("googleapis.com", proxySrv.URL)

	ctx := context.Background()
	// 1. 无 ctx 请求命中 domainFallbacks 走代理。
	req1, _ := http.NewRequestWithContext(ctx, http.MethodGet, "http://www.googleapis.com/drive/v3/files", nil)
	if resp, err := pt.RoundTrip(req1); err != nil {
		t.Fatalf("无 ctx 兜底代理请求失败: %v", err)
	} else {
		_ = resp.Body.Close()
	}
	if proxyHits.Load() != 1 || directHits.Load() != 0 {
		t.Fatalf("期望命中 domainFallbacks 走代理，实际 proxy=%d direct=%d", proxyHits.Load(), directHits.Load())
	}

	// 2. 显式 Direct=true 的账号即便访问 googleapis.com 也必须强制直连，绝不命中 domainFallbacks。
	directCtx := driver.WithAccountRoute(ctx, driver.AccountRoute{
		AccountID:  "acc-direct",
		DriverName: "GoogleDrive",
		Direct:     true,
	})
	req2, _ := http.NewRequestWithContext(directCtx, http.MethodGet, "http://www.googleapis.com/drive/v3/files", nil)
	if resp, err := pt.RoundTrip(req2); err != nil {
		t.Fatalf("Direct=true 直连请求失败: %v", err)
	} else {
		_ = resp.Body.Close()
	}
	if proxyHits.Load() != 1 || directHits.Load() != 1 {
		t.Fatalf("Direct=true 未绕过 domainFallbacks: proxy=%d direct=%d", proxyHits.Load(), directHits.Load())
	}

	// 3. ClearDomainFallbacks 与 RecalculateDomainFallbacks 彻底清理旧兜底，无残留。
	pt.ClearDomainFallbacks()
	if got := pt.DomainFallbacks(); len(got) != 0 {
		t.Fatalf("ClearDomainFallbacks 后应为空，实际=%v", got)
	}
	req3, _ := http.NewRequestWithContext(ctx, http.MethodGet, "http://www.googleapis.com/drive/v3/files", nil)
	if resp, err := pt.RoundTrip(req3); err != nil {
		t.Fatalf("清空兜底后直连失败: %v", err)
	} else {
		_ = resp.Body.Close()
	}
	if proxyHits.Load() != 1 || directHits.Load() != 2 {
		t.Fatalf("清空兜底后仍走代理: proxy=%d direct=%d", proxyHits.Load(), directHits.Load())
	}

	pt.RecalculateDomainFallbacks(map[string]string{".googleapis.com": proxySrv.URL})
	if got := pt.DomainFallbacks(); got["googleapis.com"] != proxySrv.URL {
		t.Fatalf("RecalculateDomainFallbacks 规范化异常: %v", got)
	}
	req4, _ := http.NewRequestWithContext(ctx, http.MethodGet, "http://api.googleapis.com/oauth2/v4/token", nil)
	if resp, err := pt.RoundTrip(req4); err != nil {
		t.Fatalf("重算兜底代理后请求失败: %v", err)
	} else {
		_ = resp.Body.Close()
	}
	if proxyHits.Load() != 2 {
		t.Fatalf("重算后应命中新兜底代理，实际 proxy=%d", proxyHits.Load())
	}

	pt.RecalculateDomainFallbacks(nil)
	if got := pt.DomainFallbacks(); len(got) != 0 {
		t.Fatalf("RecalculateDomainFallbacks(nil) 应清空映射，实际=%v", got)
	}
}

func TestPolicyTransportDynamicResolverAndHotSwitchRace(t *testing.T) {
	var globalProxyHits, customProxyHits, directHits atomic.Int32
	globalProxySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		globalProxyHits.Add(1)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer globalProxySrv.Close()

	customProxySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		customProxyHits.Add(1)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer customProxySrv.Close()

	pt := driver.NewPolicyTransport(roundTripFunc(func(_ *http.Request) (*http.Response, error) {
		directHits.Add(1)
		return okDirectResponse(), nil
	}))
	pt.SetDomainFallbackProxy("googleapis.com", globalProxySrv.URL)

	var (
		mu     sync.RWMutex
		routes = map[string]struct {
			proxy  string
			direct bool
		}{
			"acc-gd":   {proxy: globalProxySrv.URL, direct: false},
			"acc-bd":   {proxy: "", direct: true},
			"acc-cust": {proxy: customProxySrv.URL, direct: false},
		}
	)

	pt.SetProxyResolver(func(accountID, _ string) (string, bool) {
		mu.RLock()
		r, ok := routes[accountID]
		mu.RUnlock()
		if !ok {
			return "", false
		}
		return r.proxy, r.direct
	})

	ctx := context.Background()
	var wg sync.WaitGroup
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 20; j++ {
				for _, tc := range []struct {
					accID string
					url   string
				}{
					{"acc-gd", "http://www.googleapis.com/drive/v3/files"},
					{"acc-bd", "http://pan.baidu.com/rest/2.0/xpan/file"},
					{"acc-cust", "http://example.com/list"},
				} {
					rCtx := driver.WithAccountRoute(ctx, driver.AccountRoute{
						AccountID:  tc.accID,
						DriverName: "TestDrv",
						ProxyURL:   globalProxySrv.URL, // 故意塞入旧 ctx 代理以验证动态 resolver 覆盖权
					})
					req, _ := http.NewRequestWithContext(rCtx, http.MethodGet, tc.url, nil)
					resp, err := pt.RoundTrip(req)
					if err != nil {
						t.Errorf("RoundTrip(%s) 失败: %v", tc.accID, err)
						return
					}
					_ = resp.Body.Close()
				}
			}
		}()
	}

	// 并发热切换：关闭全局代理，并将 acc-gd 切直连、清空 domainFallbacks。
	time.Sleep(10 * time.Millisecond)
	mu.Lock()
	routes["acc-gd"] = struct {
		proxy  string
		direct bool
	}{proxy: "", direct: true}
	mu.Unlock()
	pt.ClearDomainFallbacks()

	wg.Wait()

	if customProxyHits.Load() != 120 {
		t.Fatalf("自定义代理盘应精准命中 120 次，实际=%d", customProxyHits.Load())
	}
	if directHits.Load() < 120 {
		t.Fatalf("国内直连盘 + 热切后直连次数不足 120: %d", directHits.Load())
	}
	if globalProxyHits.Load() >= 120 {
		t.Fatalf("acc-gd 热切直连后不应继续走满 120 次代理: %d", globalProxyHits.Load())
	}

	// 热切完成后，后续所有 acc-gd 请求必须 100% 直连，acc-cust 依然走自定义代理。
	beforeGlobal := globalProxyHits.Load()
	beforeDirect := directHits.Load()
	beforeCustom := customProxyHits.Load()

	for i := 0; i < 5; i++ {
		rGD := driver.WithAccountRoute(ctx, driver.AccountRoute{
			AccountID:  "acc-gd",
			DriverName: "GoogleDrive",
			ProxyURL:   globalProxySrv.URL,
		})
		reqGD, _ := http.NewRequestWithContext(rGD, http.MethodGet, "http://www.googleapis.com/drive/v3/about", nil)
		resp, err := pt.RoundTrip(reqGD)
		if err != nil {
			t.Fatalf("热切后 acc-gd 请求失败: %v", err)
		}
		_ = resp.Body.Close()

		rCust := driver.WithAccountRoute(ctx, driver.AccountRoute{AccountID: "acc-cust", DriverName: "CustomDrv"})
		reqCust, _ := http.NewRequestWithContext(rCust, http.MethodGet, "http://example.com/stat", nil)
		resp2, err := pt.RoundTrip(reqCust)
		if err != nil {
			t.Fatalf("acc-cust 请求失败: %v", err)
		}
		_ = resp2.Body.Close()
	}

	if globalProxyHits.Load() != beforeGlobal {
		t.Fatalf("热切后 acc-gd 仍触发代理请求: before=%d after=%d", beforeGlobal, globalProxyHits.Load())
	}
	if directHits.Load()-beforeDirect != 5 {
		t.Fatalf("热切后 acc-gd 应全部走直连，增量=%d", directHits.Load()-beforeDirect)
	}
	if customProxyHits.Load()-beforeCustom != 5 {
		t.Fatalf("acc-cust 应继续走自定义代理，增量=%d", customProxyHits.Load()-beforeCustom)
	}
}

func TestManagerRefreshProxyRoutingRecalculatesDomainFallbacks(t *testing.T) {
	const testOverseasDriver = "TestOverseasProxyDrive"
	driver.RegisterAdapter(driver.AdapterSpec{
		DriverName:        testOverseasDriver,
		DefaultLinkPolicy: driver.LinkMustProxy,
		FallbackDomains:   []string{"googleapis.com", "google.com"},
	})

	ctx := context.Background()
	tmpDir := t.TempDir()
	st, err := store.Open(ctx, filepath.Join(tmpDir, "mgr_proxy.db"))
	if err != nil {
		t.Fatalf("store.Open 失败: %v", err)
	}
	defer st.Close()

	memSeal, _ := vault.NewMemorySealer()
	v := vault.New(memSeal)
	envMeta, err := v.InitNew("master-s8-02")
	if err != nil {
		t.Fatalf("vault.InitNew 失败: %v", err)
	}

	var (
		globalHits atomic.Int32
		customHits atomic.Int32
		lastAuth   atomic.Value
	)
	globalProxySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		globalHits.Add(1)
		lastAuth.Store(r.Header.Get("Proxy-Authorization"))
		w.WriteHeader(http.StatusOK)
	}))
	defer globalProxySrv.Close()

	customProxySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		customHits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer customProxySrv.Close()

	directTargetSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer directTargetSrv.Close()

	gu, _ := url.Parse(globalProxySrv.URL)
	gPort, _ := strconv.Atoi(gu.Port())

	// 加密封存全局代理口令至 Vault (AAD = "proxy:global")。
	cipherBlob, nonce, err := v.SealCredential(driver.VaultProxyGlobalAAD, []byte("proxy-secret-s802"))
	if err != nil {
		t.Fatalf("SealCredential 失败: %v", err)
	}

	saveAcc := func(id, drvName, proxy string) {
		c, n, sErr := v.SealCredential(id, []byte(`{"token":"dummy"}`))
		if sErr != nil {
			t.Fatal(sErr)
		}
		if err := st.SaveAccountWithCredential(ctx, store.Account{
			ID:            id,
			Driver:        drvName,
			Label:         id,
			Proxy:         proxy,
			PrimaryDriver: drvName,
		}, store.Credential{
			AccountID: id,
			Cipher:    c,
			Nonce:     n,
		}); err != nil {
			t.Fatal(err)
		}
	}
	saveAcc("acc-gd", testOverseasDriver, "")
	saveAcc("acc-bd", "BaiduNetdisk", "")
	saveAcc("acc-cust", "Quark", customProxySrv.URL)

	proxyPref := driver.NetworkProxyEnvelope{
		Enabled:           true,
		Type:              "http",
		Host:              gu.Hostname(),
		Port:              gPort,
		Username:          "u_s802",
		AuthPassCipherB64: base64.RawStdEncoding.EncodeToString(cipherBlob),
		AuthPassNonceB64:  base64.RawStdEncoding.EncodeToString(nonce),
		DriveModes: map[string]string{
			"acc-gd":   driver.ProxyModeGlobal,
			"acc-bd":   driver.ProxyModeDirect,
			"acc-cust": driver.ProxyModeCustom,
		},
		ProxiedDriveIDs: []string{"acc-gd"},
	}
	rawPref, _ := json.Marshal(proxyPref)
	if err := st.SetPref(ctx, driver.PrefNetworkProxy, string(rawPref)); err != nil {
		t.Fatalf("SetPref 失败: %v", err)
	}

	mgr, err := driver.NewManager(driver.ManagerConfig{
		DataDir: tmpDir,
		TempDir: tmpDir,
		Store:   st,
		Vault:   v,
	})
	if err != nil {
		t.Fatalf("NewManager 失败: %v", err)
	}

	// 注册假驱动实例以验证 RefreshAccountRoutes 会同步驱逐受影响缓存实例。
	fakeGD := fakedriver.New("acc-gd", testOverseasDriver, nil)
	fakeBD := fakedriver.New("acc-bd", "BaiduNetdisk", nil)
	mgr.RegisterCustomDriver("acc-gd", fakeGD)
	mgr.RegisterCustomDriver("acc-bd", fakeBD)

	pt := mgr.Transport()
	fallbacks := pt.DomainFallbacks()
	if !strings.Contains(fallbacks["googleapis.com"], "u_s802:proxy-secret-s802@") {
		t.Fatalf("启动后 googleapis.com 兜底代理未注册有效地址: %v", fallbacks)
	}

	// 1. acc-gd 走带认证全局代理，acc-bd 直连，acc-cust 走独立代理，无 ctx googleapis.com 命中兜底代理。
	gdCtx := driver.WithAccountRoute(ctx, driver.AccountRoute{AccountID: "acc-gd", DriverName: testOverseasDriver})
	reqGD, _ := http.NewRequestWithContext(gdCtx, http.MethodGet, "http://www.googleapis.com/drive/v3/files", nil)
	if resp, err := pt.RoundTrip(reqGD); err != nil {
		t.Fatalf("acc-gd 请求失败: %v", err)
	} else {
		_ = resp.Body.Close()
	}

	bdCtx := driver.WithAccountRoute(ctx, driver.AccountRoute{AccountID: "acc-bd", DriverName: "BaiduNetdisk"})
	reqBD, _ := http.NewRequestWithContext(bdCtx, http.MethodGet, directTargetSrv.URL+"/bd", nil)
	if resp, err := pt.RoundTrip(reqBD); err != nil {
		t.Fatalf("acc-bd 直连请求失败: %v", err)
	} else {
		_ = resp.Body.Close()
	}

	custCtx := driver.WithAccountRoute(ctx, driver.AccountRoute{AccountID: "acc-cust", DriverName: "Quark"})
	reqCust, _ := http.NewRequestWithContext(custCtx, http.MethodGet, "http://example.com/quark", nil)
	if resp, err := pt.RoundTrip(reqCust); err != nil {
		t.Fatalf("acc-cust 自定义代理请求失败: %v", err)
	} else {
		_ = resp.Body.Close()
	}

	reqNoCtx, _ := http.NewRequestWithContext(ctx, http.MethodGet, "http://oauth2.googleapis.com/token", nil)
	if resp, err := pt.RoundTrip(reqNoCtx); err != nil {
		t.Fatalf("无 ctx googleapis.com 兜底代理请求失败: %v", err)
	} else {
		_ = resp.Body.Close()
	}

	if globalHits.Load() != 2 || customHits.Load() != 1 {
		t.Fatalf("流量分流异常: global=%d custom=%d", globalHits.Load(), customHits.Load())
	}
	wantAuth := "Basic " + base64.StdEncoding.EncodeToString([]byte("u_s802:proxy-secret-s802"))
	if gotAuth, _ := lastAuth.Load().(string); gotAuth != wantAuth {
		t.Fatalf("Proxy-Authorization 期望 %q，实际=%q", wantAuth, gotAuth)
	}

	// 2. 关停全局代理 -> RefreshAccountRoutes 立即清空 domainFallbacks 且 acc-gd 切回直连，acc-cust 不受影响。
	proxyPref.Enabled = false
	rawOff, _ := json.Marshal(proxyPref)
	if err := st.SetPref(ctx, driver.PrefNetworkProxy, string(rawOff)); err != nil {
		t.Fatal(err)
	}
	if err := mgr.RefreshAccountRoutes(ctx, "acc-gd"); err != nil {
		t.Fatalf("RefreshAccountRoutes 失败: %v", err)
	}
	if len(pt.DomainFallbacks()) != 0 {
		t.Fatalf("关停全局代理后 domainFallbacks 必须完全清空，实际=%v", pt.DomainFallbacks())
	}

	// 此时即使拿着带旧 ProxyURL 的 ctx，也应被动态 resolver 纠正为直连。
	staleCtx := driver.WithAccountRoute(ctx, driver.AccountRoute{
		AccountID:  "acc-gd",
		DriverName: testOverseasDriver,
		ProxyURL:   globalProxySrv.URL,
	})
	reqStale, _ := http.NewRequestWithContext(staleCtx, http.MethodGet, directTargetSrv.URL+"/after-off", nil)
	if resp, err := pt.RoundTrip(reqStale); err != nil {
		t.Fatalf("关停全局代理后直连请求失败: %v", err)
	} else {
		_ = resp.Body.Close()
	}
	if globalHits.Load() != 2 {
		t.Fatalf("关停全局代理后不应再命中全局代理，实际 globalHits=%d", globalHits.Load())
	}

	// 3. 验证 Vault 锁定态启动后再解锁可自动补齐加密全局代理。
	proxyPref.Enabled = true
	rawOn, _ := json.Marshal(proxyPref)
	_ = st.SetPref(ctx, driver.PrefNetworkProxy, string(rawOn))

	vLocked := vault.New(memSeal)
	mgr2, err := driver.NewManager(driver.ManagerConfig{
		DataDir: tmpDir,
		TempDir: tmpDir,
		Store:   st,
		Vault:   vLocked,
	})
	if err != nil {
		t.Fatalf("锁定态 NewManager 失败: %v", err)
	}
	if len(mgr2.Transport().DomainFallbacks()) != 0 {
		t.Fatalf("Vault 锁定时不应暴露解密后的兜底代理: %v", mgr2.Transport().DomainFallbacks())
	}
	if err := vLocked.Unlock(envMeta, "master-s8-02"); err != nil {
		t.Fatal(err)
	}
	if err := mgr2.RefreshProxyRouting(ctx); err != nil {
		t.Fatalf("解锁后 RefreshProxyRouting 失败: %v", err)
	}
	if !strings.Contains(mgr2.Transport().DomainFallbacks()["googleapis.com"], "proxy-secret-s802") {
		t.Fatalf("解锁后未恢复全局代理兜底路由: %v", mgr2.Transport().DomainFallbacks())
	}
}

func TestPolicyTransportRetriesIdempotentConnectionReset(t *testing.T) {
	resetErr := errors.New(`read tcp 10.242.1.2:58598->112.34.111.108:443: wsarecv: An existing connection was forcibly closed by the remote host.`)

	// 1. GET retries twice on transient TCP reset with Close=true and succeeds on attempt 3.
	var getAttempts atomic.Int32
	var seenClose [3]bool
	pt := driver.NewPolicyTransport(roundTripFunc(func(req *http.Request) (*http.Response, error) {
		n := getAttempts.Add(1)
		if n <= 3 {
			seenClose[n-1] = req.Close
		}
		if n < 3 {
			return nil, resetErr
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Body:       io.NopCloser(strings.NewReader("ok")),
			Header:     make(http.Header),
		}, nil
	}))
	getReq, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, "https://example.test/api/quota", nil)
	resp, err := pt.RoundTrip(getReq)
	if err != nil {
		t.Fatalf("GET expected retry recovery, got err=%v", err)
	}
	_ = resp.Body.Close()
	if getAttempts.Load() != 3 || seenClose[0] || !seenClose[1] || !seenClose[2] {
		t.Fatalf("unexpected retry behavior: attempts=%d seenClose=%v", getAttempts.Load(), seenClose)
	}

	// 2. Non-idempotent POST must NOT be retried.
	var postAttempts atomic.Int32
	ptPost := driver.NewPolicyTransport(roundTripFunc(func(_ *http.Request) (*http.Response, error) {
		postAttempts.Add(1)
		return nil, resetErr
	}))
	postReq, _ := http.NewRequestWithContext(context.Background(), http.MethodPost, "https://example.test/api/create", strings.NewReader("x=1"))
	if _, pErr := ptPost.RoundTrip(postReq); pErr == nil {
		t.Fatalf("POST expected reset error")
	}
	if postAttempts.Load() != 1 {
		t.Fatalf("POST must not retry, attempts=%d", postAttempts.Load())
	}

	// 3. Canceled context must NOT be retried.
	var cancelAttempts atomic.Int32
	ptCancel := driver.NewPolicyTransport(roundTripFunc(func(_ *http.Request) (*http.Response, error) {
		cancelAttempts.Add(1)
		return nil, context.Canceled
	}))
	cCtx, cancel := context.WithCancel(context.Background())
	cancel()
	cReq, _ := http.NewRequestWithContext(cCtx, http.MethodGet, "https://example.test/api/list", nil)
	if _, cErr := ptCancel.RoundTrip(cReq); cErr == nil {
		t.Fatalf("canceled GET expected error")
	}
	if cancelAttempts.Load() != 1 {
		t.Fatalf("canceled GET must not retry, attempts=%d", cancelAttempts.Load())
	}
}

func TestPolicyTransportRetriesTLSStreamErrorsAndTracksStats(t *testing.T) {
	cases := []string{
		"net/http: TLS handshake timeout",
		"http2: stream error: stream ID 7; INTERNAL_ERROR",
		"read tcp 10.0.0.2:1234->1.2.3.4:443: wsarecv: forcibly closed",
	}
	for _, msg := range cases {
		var attempts atomic.Int32
		pt := driver.NewPolicyTransport(roundTripFunc(func(_ *http.Request) (*http.Response, error) {
			if attempts.Add(1) == 1 {
				return nil, errors.New(msg)
			}
			return okDirectResponse(), nil
		}))
		req, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, "https://example.test/api/stat", nil)
		resp, err := pt.RoundTrip(req)
		if err != nil {
			t.Fatalf("case %q expected retry success, got err=%v", msg, err)
		}
		_ = resp.Body.Close()
		st := pt.Stats()
		if attempts.Load() != 2 || st.Retries != 1 {
			t.Fatalf("case %q unexpected stats: attempts=%d stats=%+v", msg, attempts.Load(), st)
		}
	}
}
