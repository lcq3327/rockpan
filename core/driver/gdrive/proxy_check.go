package gdrive

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/errs"
)

const defaultProbeEndpoint = "https://www.googleapis.com/generate_204"

// ProbeResult 描述代理连通性与往返延迟探测结果。
type ProbeResult struct {
	Reachable  bool          `json:"reachable"`
	Latency    time.Duration `json:"latency"`
	LatencyMs  int64         `json:"latency_ms"`
	StatusCode int           `json:"status_code"`
}

// CheckProxy 使用 5s 硬超时经指定 HTTP/SOCKS5 代理探测 Google API 端点可达性。
func CheckProxy(ctx context.Context, proxyURL string) (ProbeResult, error) {
	return CheckProxyTarget(ctx, proxyURL, defaultProbeEndpoint)
}

// CheckProxyTarget 允许测试注入本地目标地址验证代理连通性与超时行为。
func CheckProxyTarget(ctx context.Context, proxyURL, targetURL string) (ProbeResult, error) {
	cleanProxy := strings.TrimSpace(proxyURL)
	if cleanProxy == "" {
		return ProbeResult{}, errs.WrapWithDetail(errs.ErrNetwork, DriverName, "proxy_check", "empty_proxy", "请先填写 HTTP 或 SOCKS5 代理地址", nil)
	}
	if strings.TrimSpace(targetURL) == "" {
		targetURL = defaultProbeEndpoint
	}

	probeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	pt := driver.NewPolicyTransport(nil)
	rCtx := driver.WithAccountRoute(probeCtx, driver.AccountRoute{
		DriverName: DriverName,
		ProxyURL:   cleanProxy,
	})

	req, err := http.NewRequestWithContext(rCtx, http.MethodGet, targetURL, nil)
	if err != nil {
		return ProbeResult{}, errs.Wrap(errs.ErrNetwork, DriverName, "proxy_check", err)
	}

	start := time.Now()
	resp, err := (&http.Client{Transport: pt}).Do(req)
	dur := time.Since(start)
	if err != nil {
		return ProbeResult{Latency: dur, LatencyMs: dur.Milliseconds()}, errs.WrapWithDetail(
			errs.ErrNetwork,
			DriverName,
			"proxy_check",
			"proxy_unreachable",
			fmt.Sprintf("无法通过代理 %s 连接 Google 服务，请检查代理端口与节点状态", cleanProxy),
			err,
		)
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1024))
	_ = resp.Body.Close()

	if resp.StatusCode >= 500 {
		return ProbeResult{
			Reachable:  false,
			Latency:    dur,
			LatencyMs:  dur.Milliseconds(),
			StatusCode: resp.StatusCode,
		}, errs.WrapWithDetail(errs.ErrNetwork, DriverName, "proxy_check", "proxy_bad_gateway", fmt.Sprintf("代理返回异常状态码 %d", resp.StatusCode), nil)
	}

	return ProbeResult{
		Reachable:  true,
		Latency:    dur,
		LatencyMs:  dur.Milliseconds(),
		StatusCode: resp.StatusCode,
	}, nil
}
