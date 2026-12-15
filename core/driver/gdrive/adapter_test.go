package gdrive

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/driver/baidu"
	"github.com/lcq3327/rockpan/core/driver/yun139"
	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/store"
)

func TestGoogleDriveSanitizeAndDocsNotSupported(t *testing.T) {
	// 1. 默认 allowOnlineAPI=false 时强制关闭在线 API。
	cleanedOff, err := SanitizeAddition(`{
		"use_online_api": true,
		"api_url_address": "https://api.oplist.org/googleui/renewapi",
		"client_id": "gid",
		"client_secret": "gsec",
		"refresh_token": "grt"
	}`, false)
	if err != nil {
		t.Fatalf("SanitizeAddition(false) 失败: %v", err)
	}
	var mOff map[string]any
	_ = json.Unmarshal([]byte(cleanedOff), &mOff)
	if mOff["use_online_api"] != false || mOff["api_url_address"] != "" {
		t.Fatalf("未 opt-in 时 GoogleDrive 应强制关闭在线 API，实际: %v", mOff)
	}

	// 2. 用户显式勾选确认（allowOnlineAPI=true）时允许免 client_id 使用官方续期端点（D-015）。
	cleanedOn, err := SanitizeAddition(`{
		"use_online_api": true,
		"refresh_token": "grt-public"
	}`, true)
	if err != nil {
		t.Fatalf("SanitizeAddition(true) 失败: %v", err)
	}
	var mOn map[string]any
	_ = json.Unmarshal([]byte(cleanedOn), &mOn)
	if mOn["use_online_api"] != true || mOn["api_url_address"] != defaultGoogleOnlineAPI {
		t.Fatalf("显式 opt-in 时应填充默认续期地址，实际: %v", mOn)
	}

	docsErr := toRockErr("link", errors.New("Only files with binary content can be downloaded. Use Export with Docs Editors files.: [{google global fileNotDownloadable}]"))
	if !errors.Is(docsErr, errs.ErrNotSupported) {
		t.Fatalf("Google Docs 原生文件期望映射为 ErrNotSupported，实际: %v", docsErr)
	}
}

// TestPerAccountProxyIsolation 验证：
// 1. 配置了 proxy 的 GoogleDrive 流量（含无 ctx 的 refreshToken 域名兜底请求与真实驱动 Init CONNECT 请求）100% 走本地代理；
// 2. 未配置 proxy 的国内网盘（139Yun / BaiduNetdisk）即使在宿主机存在 HTTP_PROXY 环境变量时仍 0 次经过代理、100% 直连。
func TestPerAccountProxyIsolation(t *testing.T) {
	Register()
	baidu.Register()
	yun139.Register()

	var googleProxyHits atomic.Int32
	var googleConnectHits atomic.Int32
	var domesticProxyHits atomic.Int32
	var domesticDirectHits atomic.Int32

	// 1. 启动本地 mock 国内网盘服务器（直连目标）。
	domesticSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		domesticDirectHits.Add(1)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"errno":0}`))
	}))
	defer domesticSrv.Close()

	// 2. 启动本地 mock HTTP/CONNECT 代理服务器。
	proxySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host := strings.ToLower(r.Host)
		if r.Method == http.MethodConnect {
			if strings.Contains(host, "googleapis.com") || strings.Contains(host, "google.com") {
				googleConnectHits.Add(1)
			} else {
				domesticProxyHits.Add(1)
			}
			// 拒绝实际外网隧道即可证明上游 GoogleDrive.Init()->refreshToken() 已经命中该代理。
			http.Error(w, "mock connect intercepted", http.StatusBadGateway)
			return
		}
		if strings.Contains(host, "googleapis.com") || strings.Contains(host, "google.com") || strings.Contains(r.URL.Path, "generate_204") {
			googleProxyHits.Add(1)
			w.WriteHeader(http.StatusNoContent)
			return
		}
		domesticProxyHits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer proxySrv.Close()

	// 故意污染环境变量，证明直连传输器不会被系统代理劫持。
	t.Setenv("HTTP_PROXY", proxySrv.URL)
	t.Setenv("HTTPS_PROXY", proxySrv.URL)

	// 3. 验证 CheckProxy 5s 预检通过该代理返回可达与延迟。
	probeRes, err := CheckProxyTarget(context.Background(), proxySrv.URL, "http://www.googleapis.com/generate_204")
	if err != nil || !probeRes.Reachable || probeRes.StatusCode != http.StatusNoContent {
		t.Fatalf("CheckProxyTarget 失败: res=%+v err=%v", probeRes, err)
	}

	// 4. 构造 Manager 并同时运行 GoogleDrive（配 proxy）与国内网盘路由（未配 proxy）。
	mgr, err := driver.NewManager(driver.ManagerConfig{
		DataDir: t.TempDir(),
		TempDir: t.TempDir(),
	})
	if err != nil {
		t.Fatalf("NewManager 失败: %v", err)
	}

	// 实例化真实上游 GoogleDrive（其 Init() 会无 ctx 调用 refreshToken -> POST https://www.googleapis.com/oauth2/v4/token）。
	_, _ = mgr.InstantiateRaw(context.Background(), store.Account{
		ID:            "acc-google",
		Driver:        DriverName,
		PrimaryDriver: DriverName,
		Proxy:         proxySrv.URL,
	}, `{"client_id":"cid","client_secret":"csec","refresh_token":"rt"}`)

	if googleConnectHits.Load() < 1 {
		t.Fatalf("期望真实 GoogleDrive.Init()->refreshToken() 的 CONNECT 请求经过代理，实际 connectHits=%d", googleConnectHits.Load())
	}

	httpCli := &http.Client{Transport: mgr.Transport()}

	// 4a. GoogleDrive 带 ctx 请求 -> 必须命中代理。
	gCtx := driver.WithAccountRoute(context.Background(), driver.AccountRoute{
		AccountID:  "acc-google",
		DriverName: DriverName,
		ProxyURL:   proxySrv.URL,
	})
	gReq1, _ := http.NewRequestWithContext(gCtx, http.MethodGet, "http://www.googleapis.com/drive/v3/files", nil)
	gResp1, err := httpCli.Do(gReq1)
	if err != nil {
		t.Fatalf("Google 带 ctx 请求经过代理失败: %v", err)
	}
	_ = gResp1.Body.Close()

	// 4b. GoogleDrive 无 ctx 后台刷新请求 -> 靠 FallbackDomains 仍必须 100% 命中代理。
	gReq2, _ := http.NewRequestWithContext(context.Background(), http.MethodPost, "http://www.googleapis.com/oauth2/v4/token", strings.NewReader("grant_type=refresh_token"))
	gResp2, err := httpCli.Do(gReq2)
	if err != nil {
		t.Fatalf("Google 无 ctx 兜底请求经过代理失败: %v", err)
	}
	_ = gResp2.Body.Close()

	// 4c. 国内盘（139Yun 与 BaiduNetdisk，ProxyURL=""）并发访问国内服务端 -> 0 次走代理，100% 直连。
	for _, domDrv := range []string{yun139.DriverName, baidu.DriverName} {
		dCtx := driver.WithAccountRoute(context.Background(), driver.AccountRoute{
			AccountID:  "acc-" + domDrv,
			DriverName: domDrv,
			ProxyURL:   "",
		})
		dReq, _ := http.NewRequestWithContext(dCtx, http.MethodGet, domesticSrv.URL+"/xpan/nas", nil)
		dResp, err := httpCli.Do(dReq)
		if err != nil {
			t.Fatalf("国内盘 %s 直连请求失败: %v", domDrv, err)
		}
		_, _ = io.Copy(io.Discard, dResp.Body)
		_ = dResp.Body.Close()
	}

	if domesticProxyHits.Load() != 0 {
		t.Fatalf("国内网盘流量严禁经过 Google 代理！domesticProxyHits=%d", domesticProxyHits.Load())
	}
	if domesticDirectHits.Load() != 2 {
		t.Fatalf("期望 2 次国内盘请求全部直连到达国内服务器，实际=%d", domesticDirectHits.Load())
	}
	// CheckProxyTarget(1) + gReq1(1) + gReq2(1) = 3 次 HTTP 代理命中 + >=1 次 HTTPS CONNECT 命中。
	if googleProxyHits.Load() != 3 {
		t.Fatalf("期望 Google HTTP 请求 100%% 命中代理（3 次），实际=%d", googleProxyHits.Load())
	}
}
