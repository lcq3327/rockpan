package driver

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/lcq3327/rockpan/core/errs"
	xproxy "golang.org/x/net/proxy"
)

type routeCtxKey struct{}

// AccountRoute 携带当前驱动调用所属账号的出站策略（代理与是否允许第三方在线刷新 API）。
type AccountRoute struct {
	AccountID      string
	DriverName     string
	ProxyURL       string
	AllowOnlineAPI bool
}

// WithAccountRoute 将账号路由上下文注入 ctx，供底层 PolicyTransport 读取。
func WithAccountRoute(ctx context.Context, route AccountRoute) context.Context {
	return context.WithValue(ctx, routeCtxKey{}, route)
}

func routeFromContext(ctx context.Context) (AccountRoute, bool) {
	if ctx == nil {
		return AccountRoute{}, false
	}
	r, ok := ctx.Value(routeCtxKey{}).(AccountRoute)
	return r, ok
}

// PolicyTransport 实现 D-010 第三方令牌服务拦截、云元数据 SSRF 拦截，以及 D-012 账号级独立 HTTP/SOCKS5 代理路由。
type PolicyTransport struct {
	mu              sync.RWMutex
	directTransport http.RoundTripper
	proxyTransports map[string]http.RoundTripper
	domainFallbacks map[string]string // 域名后缀（如 "googleapis.com"）-> 兜底 proxyURL（解决无 ctx 后台刷新请求）
}

// NewPolicyTransport 创建包装默认直连传输器的策略路由器。
func NewPolicyTransport(direct http.RoundTripper) *PolicyTransport {
	if direct == nil {
		direct = &http.Transport{
			Proxy:                 nil, // 显式置空，避免系统环境变量代理污染国内盘直连
			MaxIdleConns:          100,
			IdleConnTimeout:       90 * time.Second,
			TLSHandshakeTimeout:   15 * time.Second,
			ExpectContinueTimeout: 1 * time.Second,
		}
	} else if ht, ok := direct.(*http.Transport); ok {
		cloned := ht.Clone()
		cloned.Proxy = nil
		direct = cloned
	}
	return &PolicyTransport{
		directTransport: direct,
		proxyTransports: make(map[string]http.RoundTripper),
		domainFallbacks: make(map[string]string),
	}
}

// SetDomainFallbackProxy 为特定海外域名后缀注册兜底代理（供 GoogleDrive 等内部未透传 ctx 的刷新调用使用）。
func (pt *PolicyTransport) SetDomainFallbackProxy(domainSuffix, proxyURL string) {
	suffix := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(domainSuffix), "."))
	if suffix == "" {
		return
	}
	pt.mu.Lock()
	if strings.TrimSpace(proxyURL) == "" {
		delete(pt.domainFallbacks, suffix)
	} else {
		pt.domainFallbacks[suffix] = strings.TrimSpace(proxyURL)
	}
	pt.mu.Unlock()
}

func (pt *PolicyTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	host := strings.ToLower(req.URL.Hostname())
	route, hasRoute := routeFromContext(req.Context())
	drv := route.DriverName
	if drv == "" {
		drv = "transport"
	}

	// 1. SSRF 防护：拦截云主机元数据地址 169.254.169.254。
	if ip := net.ParseIP(host); ip != nil && isMetadataIP(ip) {
		return nil, errs.WrapWithDetail(errs.ErrOutboundBlocked, drv, "http", "ssrf_metadata", "禁止访问云元数据地址", nil)
	}

	// 2. D-010 第三方令牌服务硬拦截。
	if host == "api.extscreen.com" || strings.HasSuffix(host, ".extscreen.com") {
		return nil, errs.WrapWithDetail(errs.ErrOutboundBlocked, drv, "http", "plaintext_token_api", "已拦截不安全的明文第三方令牌服务 api.extscreen.com", nil)
	}
	if host == "api.oplist.org" || strings.HasSuffix(host, ".oplist.org") {
		if !hasRoute || !route.AllowOnlineAPI {
			return nil, errs.WrapWithDetail(errs.ErrOutboundBlocked, drv, "http", "online_api_disabled", "当前账号未授权使用第三方在线 Token 刷新服务", nil)
		}
	}

	// 3. D-012 按账号路由代理（ctx 优先 -> 海外域名兜底 -> 默认直连）。
	proxyStr := strings.TrimSpace(route.ProxyURL)
	if proxyStr == "" {
		proxyStr = pt.matchDomainFallback(host)
	}
	if proxyStr == "" {
		return pt.directTransport.RoundTrip(req)
	}

	rt, err := pt.getOrCreateProxyTransport(proxyStr, drv)
	if err != nil {
		return nil, err
	}
	return rt.RoundTrip(req)
}

func (pt *PolicyTransport) matchDomainFallback(host string) string {
	pt.mu.RLock()
	defer pt.mu.RUnlock()
	for suffix, proxyURL := range pt.domainFallbacks {
		if host == suffix || strings.HasSuffix(host, "."+suffix) {
			return proxyURL
		}
	}
	return ""
}

func (pt *PolicyTransport) getOrCreateProxyTransport(proxyStr, drv string) (http.RoundTripper, error) {
	pt.mu.RLock()
	if existing, ok := pt.proxyTransports[proxyStr]; ok {
		pt.mu.RUnlock()
		return existing, nil
	}
	pt.mu.RUnlock()

	u, err := url.Parse(proxyStr)
	if err != nil || u.Host == "" {
		return nil, errs.WrapWithDetail(errs.ErrNetwork, drv, "proxy", "invalid_proxy_url", fmt.Sprintf("代理地址格式非法: %s", proxyStr), err)
	}

	tr := &http.Transport{
		MaxIdleConns:          64,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   15 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
	}

	scheme := strings.ToLower(u.Scheme)
	switch scheme {
	case "http", "https":
		tr.Proxy = http.ProxyURL(u)
	case "socks5", "socks5h":
		var auth *xproxy.Auth
		if u.User != nil {
			pwd, _ := u.User.Password()
			auth = &xproxy.Auth{User: u.User.Username(), Password: pwd}
		}
		dialer, dialErr := xproxy.SOCKS5("tcp", u.Host, auth, &net.Dialer{Timeout: 15 * time.Second})
		if dialErr != nil {
			return nil, errs.WrapWithDetail(errs.ErrNetwork, drv, "proxy", "socks5_init", "初始化 SOCKS5 代理失败", dialErr)
		}
		if ctxDialer, ok := dialer.(xproxy.ContextDialer); ok {
			tr.DialContext = ctxDialer.DialContext
		} else {
			tr.DialContext = func(_ context.Context, network, addr string) (net.Conn, error) {
				return dialer.Dial(network, addr)
			}
		}
	default:
		return nil, errs.WrapWithDetail(errs.ErrNotSupported, drv, "proxy", "unsupported_proxy_scheme", fmt.Sprintf("不支持的代理协议: %s", scheme), nil)
	}

	pt.mu.Lock()
	pt.proxyTransports[proxyStr] = tr
	pt.mu.Unlock()
	return tr, nil
}

func isMetadataIP(ip net.IP) bool {
	ip4 := ip.To4()
	return ip4 != nil && ip4[0] == 169 && ip4[1] == 254 && ip4[2] == 169 && ip4[3] == 254
}
