package driver

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/store"
	"github.com/lcq3327/rockpan/core/vault"
	xproxy "golang.org/x/net/proxy"
)

const (
	// PrefNetworkProxy 存储顶层全局代理设置与按网盘路由配置（非敏感元信息，认证口令独立封存在 Vault）。
	PrefNetworkProxy = "network.proxy.v1"
	// VaultProxyGlobalAAD 绑定全局代理可选认证口令的 Vault AAD（D-021）。
	VaultProxyGlobalAAD = "proxy:global"

	// 网盘出站代理路由模式枚举：直连 | 跟随全局代理 | 独立自定义代理。
	ProxyModeDirect = "direct"
	ProxyModeGlobal = "global"
	ProxyModeCustom = "custom"
)

// NetworkProxyEnvelope 为持久化在 SQLite pref 表（network.proxy.v1）的全局代理与按网盘路由信封。
type NetworkProxyEnvelope struct {
	Enabled           bool              `json:"enabled"`
	Type              string            `json:"type"`
	Host              string            `json:"host"`
	Port              int               `json:"port"`
	Username          string            `json:"username,omitempty"`
	AuthPassCipherB64 string            `json:"auth_pass_cipher_b64,omitempty"`
	AuthPassNonceB64  string            `json:"auth_pass_nonce_b64,omitempty"`
	DriveModes        map[string]string `json:"drive_modes,omitempty"`
	ProxiedDriveIDs   []string          `json:"proxied_drive_ids,omitempty"`
	UpdatedAt         int64             `json:"updated_at,omitempty"`
}

// NormalizeProxyType 校验并规范化代理协议枚举（仅支持 http / https / socks5 / socks5h）。
func NormalizeProxyType(raw string) (string, bool) {
	s := strings.ToLower(strings.TrimSpace(raw))
	switch s {
	case "http", "https", "socks5", "socks5h":
		return s, true
	default:
		return "", false
	}
}

// BuildProxyURL 构造完整的代理出站 URL（含可选用户名与认证口令）；参数非法时返回空串。
func BuildProxyURL(scheme, host string, port int, username, authPass string) string {
	normScheme, ok := NormalizeProxyType(scheme)
	if !ok {
		if strings.TrimSpace(scheme) == "" {
			normScheme = "http"
		} else {
			return ""
		}
	}
	cleanHost := strings.TrimSpace(host)
	cleanHost = strings.TrimPrefix(cleanHost, "[")
	cleanHost = strings.TrimSuffix(cleanHost, "]")
	if cleanHost == "" || port <= 0 || port > 65535 {
		return ""
	}
	u := &url.URL{
		Scheme: normScheme,
		Host:   net.JoinHostPort(cleanHost, strconv.Itoa(port)),
	}
	cleanUser := strings.TrimSpace(username)
	if authPass != "" {
		u.User = url.UserPassword(cleanUser, authPass)
	} else if cleanUser != "" {
		u.User = url.User(cleanUser)
	}
	return u.String()
}

// BuildRedactedProxyURL 生成不暴露认证口令的脱敏代理展示地址（无需解密 Vault 口令）。
func BuildRedactedProxyURL(scheme, host string, port int, username string, hasAuthPass bool) string {
	normScheme, ok := NormalizeProxyType(scheme)
	if !ok {
		if strings.TrimSpace(scheme) == "" {
			normScheme = "http"
		} else {
			return ""
		}
	}
	cleanHost := strings.TrimSpace(host)
	cleanHost = strings.TrimPrefix(cleanHost, "[")
	cleanHost = strings.TrimSuffix(cleanHost, "]")
	if cleanHost == "" || port <= 0 || port > 65535 {
		return ""
	}
	u := &url.URL{
		Scheme: normScheme,
		Host:   net.JoinHostPort(cleanHost, strconv.Itoa(port)),
	}
	cleanUser := strings.TrimSpace(username)
	if hasAuthPass {
		u.User = url.UserPassword(cleanUser, "xxxxx")
	} else if cleanUser != "" {
		u.User = url.User(cleanUser)
	}
	return u.Redacted()
}

// ResolveDriveProxyMode 解析指定账号生效的代理路由模式（direct | global | custom）。
func ResolveDriveProxyMode(env NetworkProxyEnvelope, acc store.Account) string {
	if rawMode, ok := env.DriveModes[acc.ID]; ok {
		switch strings.ToLower(strings.TrimSpace(rawMode)) {
		case ProxyModeDirect:
			return ProxyModeDirect
		case ProxyModeGlobal:
			return ProxyModeGlobal
		case ProxyModeCustom:
			if strings.TrimSpace(acc.Proxy) != "" {
				return ProxyModeCustom
			}
			return ProxyModeDirect
		}
	}
	if acc.ID != "" {
		for _, id := range env.ProxiedDriveIDs {
			if strings.TrimSpace(id) == acc.ID {
				return ProxyModeGlobal
			}
		}
	}
	if strings.TrimSpace(acc.Proxy) != "" {
		return ProxyModeCustom
	}
	return ProxyModeDirect
}

// ResolveAccountEffectiveProxy 解析指定账号实际出站代理 URL 与强制直连标志（global 停用时显式直连防兜底串台）。
func ResolveAccountEffectiveProxy(env NetworkProxyEnvelope, globalRawURL string, acc store.Account) (proxyURL string, direct bool, mode string) {
	mode = ResolveDriveProxyMode(env, acc)
	switch mode {
	case ProxyModeCustom:
		p := strings.TrimSpace(acc.Proxy)
		if p == "" {
			return "", true, ProxyModeDirect
		}
		return p, false, ProxyModeCustom
	case ProxyModeGlobal:
		gp := strings.TrimSpace(globalRawURL)
		if env.Enabled && gp != "" {
			return gp, false, ProxyModeGlobal
		}
		return "", true, ProxyModeGlobal
	default:
		return "", true, ProxyModeDirect
	}
}

// LoadNetworkProxyEnvelope 从 SQLite pref 读取持久化代理设置信封；缺失或空值时返回默认直连信封。
func LoadNetworkProxyEnvelope(ctx context.Context, st *store.Store) (NetworkProxyEnvelope, error) {
	def := NetworkProxyEnvelope{
		Type:            "http",
		DriveModes:      make(map[string]string),
		ProxiedDriveIDs: []string{},
	}
	if st == nil {
		return def, nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	raw, err := st.GetPref(ctx, PrefNetworkProxy)
	if err != nil {
		if errors.Is(err, errs.ErrNotFound) {
			return def, nil
		}
		return def, err
	}
	if strings.TrimSpace(raw) == "" {
		return def, nil
	}
	var env NetworkProxyEnvelope
	if uErr := json.Unmarshal([]byte(raw), &env); uErr != nil {
		return def, nil
	}
	if normType, ok := NormalizeProxyType(env.Type); ok {
		env.Type = normType
	} else {
		env.Type = "http"
	}
	if env.DriveModes == nil {
		env.DriveModes = make(map[string]string)
	}
	if env.ProxiedDriveIDs == nil {
		env.ProxiedDriveIDs = []string{}
	}
	return env, nil
}

func decodeBase64Flexible(raw string) ([]byte, error) {
	trimmed := strings.TrimSpace(raw)
	if b, err := base64.RawStdEncoding.DecodeString(trimmed); err == nil {
		return b, nil
	}
	return base64.StdEncoding.DecodeString(trimmed)
}

// UnsealGlobalProxyURL 按需从 Vault 解封认证口令并拼装内存态全局代理 URL（Vault 未解锁时返回 needsVault=true）。
func UnsealGlobalProxyURL(env NetworkProxyEnvelope, v *vault.Vault) (rawURL string, needsVault bool, err error) {
	if !env.Enabled || strings.TrimSpace(env.Host) == "" || env.Port <= 0 || env.Port > 65535 {
		return "", false, nil
	}
	var authPass string
	if env.AuthPassCipherB64 != "" && env.AuthPassNonceB64 != "" {
		if v == nil || !v.IsUnlocked() {
			return "", true, nil
		}
		cipherBlob, cErr := decodeBase64Flexible(env.AuthPassCipherB64)
		if cErr != nil {
			return "", false, cErr
		}
		nonce, nErr := decodeBase64Flexible(env.AuthPassNonceB64)
		if nErr != nil {
			return "", false, nErr
		}
		plain, oErr := v.OpenCredential(VaultProxyGlobalAAD, cipherBlob, nonce)
		if oErr != nil {
			return "", false, oErr
		}
		authPass = string(plain)
		vault.WipeBytes(plain)
	}
	return BuildProxyURL(env.Type, env.Host, env.Port, env.Username, authPass), false, nil
}

type routeCtxKey struct{}

// AccountRoute 携带当前驱动调用所属账号的出站策略（代理、显式直连与是否允许第三方在线刷新 API）。
type AccountRoute struct {
	AccountID      string
	DriverName     string
	ProxyURL       string
	Direct         bool
	AllowOnlineAPI bool
}

// ProxyResolver 按账号 ID 与驱动名称动态解析当前有效出站代理或强制直连标志。
type ProxyResolver = func(accountID, driverName string) (proxyURL string, direct bool)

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

// TransportHealStats 汇总底层传输层幂等重连与死连接池重置统计。
type TransportHealStats struct {
	Retries    uint64 `json:"transport_retries"`
	IdleResets uint64 `json:"idle_conn_resets"`
}

// PolicyTransport 实现 D-010 第三方令牌服务拦截、云元数据 SSRF 拦截，以及 D-012/D-021 账号级动态 HTTP/SOCKS5 代理路由。
type PolicyTransport struct {
	mu                sync.RWMutex
	directTransport   http.RoundTripper
	hlsDirectStrict   http.RoundTripper
	hlsDirectLoopback http.RoundTripper
	proxyTransports   map[string]http.RoundTripper
	domainFallbacks   map[string]string // 域名后缀（如 "googleapis.com"）-> 兜底 proxyURL（解决无 ctx 后台刷新请求）
	proxyResolver     ProxyResolver
	retryBaseDelay    time.Duration
	retries           atomic.Uint64
	idleResets        atomic.Uint64
}

// Stats 返回底层传输层断线重试与空闲连接池重置计数。
func (pt *PolicyTransport) Stats() TransportHealStats {
	if pt == nil {
		return TransportHealStats{}
	}
	return TransportHealStats{
		Retries:    pt.retries.Load(),
		IdleResets: pt.idleResets.Load(),
	}
}

// NewPolicyTransport 创建包装默认直连传输器的策略路由器。
func NewPolicyTransport(direct http.RoundTripper) *PolicyTransport {
	if direct == nil {
		direct = &http.Transport{
			Proxy:                 nil, // 显式置空，避免系统环境变量代理污染国内盘直连
			DialContext:           (&net.Dialer{Timeout: 15 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
			MaxIdleConns:          100,
			MaxIdleConnsPerHost:   16,
			IdleConnTimeout:       30 * time.Second,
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
		retryBaseDelay:  150 * time.Millisecond,
	}
}

// SetProxyResolver 注册动态代理路由解析器，每次出站请求按账号实时计算代理或显式直连。
func (pt *PolicyTransport) SetProxyResolver(fn func(accountID, driverName string) (proxyURL string, direct bool)) {
	pt.mu.Lock()
	pt.proxyResolver = fn
	pt.mu.Unlock()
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

// ClearDomainFallbacks 清空全部域名兜底代理映射，防止关停或切换直连后旧代理残留。
func (pt *PolicyTransport) ClearDomainFallbacks() {
	pt.mu.Lock()
	clear(pt.domainFallbacks)
	pt.mu.Unlock()
}

// RecalculateDomainFallbacks 原子替换整张域名兜底代理表（传入空映射即彻底清空兜底代理）。
func (pt *PolicyTransport) RecalculateDomainFallbacks(fallbacks map[string]string) {
	next := make(map[string]string, len(fallbacks))
	for rawSuffix, rawProxy := range fallbacks {
		suffix := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(rawSuffix), "."))
		proxyURL := strings.TrimSpace(rawProxy)
		if suffix != "" && proxyURL != "" {
			next[suffix] = proxyURL
		}
	}
	pt.mu.Lock()
	pt.domainFallbacks = next
	pt.mu.Unlock()
}

// DomainFallbacks 返回当前域名兜底代理映射的只读副本。
func (pt *PolicyTransport) DomainFallbacks() map[string]string {
	pt.mu.RLock()
	defer pt.mu.RUnlock()
	out := make(map[string]string, len(pt.domainFallbacks))
	for k, v := range pt.domainFallbacks {
		out[k] = v
	}
	return out
}

// CloseIdleConnections 关闭底层直连及已缓存代理传输器的空闲连接，保证热切换后立即生效。
func (pt *PolicyTransport) CloseIdleConnections() {
	pt.mu.RLock()
	transports := make([]http.RoundTripper, 0, 3+len(pt.proxyTransports))
	if pt.directTransport != nil {
		transports = append(transports, pt.directTransport)
	}
	if pt.hlsDirectStrict != nil {
		transports = append(transports, pt.hlsDirectStrict)
	}
	if pt.hlsDirectLoopback != nil {
		transports = append(transports, pt.hlsDirectLoopback)
	}
	for _, rt := range pt.proxyTransports {
		transports = append(transports, rt)
	}
	pt.mu.RUnlock()

	type idleCloser interface {
		CloseIdleConnections()
	}
	for _, rt := range transports {
		if ic, ok := rt.(idleCloser); ok {
			ic.CloseIdleConnections()
		}
	}
}

func (pt *PolicyTransport) getOrCreateHLSDirectTransport(allowLoopback bool) http.RoundTripper {
	pt.mu.RLock()
	var cached http.RoundTripper
	if allowLoopback {
		cached = pt.hlsDirectLoopback
	} else {
		cached = pt.hlsDirectStrict
	}
	pt.mu.RUnlock()
	if cached != nil {
		return cached
	}

	var created http.RoundTripper
	if ht, ok := pt.directTransport.(*http.Transport); ok {
		cloned := ht.Clone()
		cloned.Proxy = nil
		cloned.DialContext = NewHLSSSRFDialContext(allowLoopback, ht.DialContext)
		created = cloned
	} else {
		created = pt.directTransport
	}

	pt.mu.Lock()
	defer pt.mu.Unlock()
	if allowLoopback {
		if pt.hlsDirectLoopback == nil {
			pt.hlsDirectLoopback = created
		}
		return pt.hlsDirectLoopback
	}
	if pt.hlsDirectStrict == nil {
		pt.hlsDirectStrict = created
	}
	return pt.hlsDirectStrict
}

// RoundTripHLS 执行带 HLS 拨号级 SSRF 守卫的策略路由请求：代理账号保留代理出口，直连路径使用带 IP 校验的拨号器。
func (pt *PolicyTransport) RoundTripHLS(req *http.Request, allowLoopback bool) (*http.Response, error) {
	return pt.roundTripWithDirect(req, pt.getOrCreateHLSDirectTransport(allowLoopback))
}

func (pt *PolicyTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	// 当上下文显式激活 HLS SSRF 策略时，上游驱动前置元数据/OAuth 请求同样经 URL 校验与拨号 IP 守卫。
	if policy := HLSFetchPolicyFromContext(req.Context()); policy.Active {
		if err := ValidateHLSUpstreamURL(req.URL, policy.AllowLoopback); err != nil {
			return nil, err
		}
		return pt.RoundTripHLS(req, policy.AllowLoopback)
	}
	return pt.roundTripWithDirect(req, pt.directTransport)
}

func (pt *PolicyTransport) roundTripWithDirect(req *http.Request, directRT http.RoundTripper) (*http.Response, error) {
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

	// 3. D-012 / D-021 按账号动态路由（ctx.Direct -> ProxyResolver -> ctx.ProxyURL -> 域名兜底 -> 默认直连）。
	pt.mu.RLock()
	resolver := pt.proxyResolver
	pt.mu.RUnlock()

	var (
		proxyStr    string
		forceDirect bool
	)
	if hasRoute && route.Direct {
		forceDirect = true
	} else if hasRoute && resolver != nil && (route.AccountID != "" || route.DriverName != "") {
		resProxy, resDirect := resolver(route.AccountID, route.DriverName)
		if resDirect {
			forceDirect = true
		} else {
			proxyStr = strings.TrimSpace(resProxy)
		}
	}
	if !forceDirect && proxyStr == "" && hasRoute {
		proxyStr = strings.TrimSpace(route.ProxyURL)
	}
	if !forceDirect && proxyStr == "" {
		proxyStr = pt.matchDomainFallback(host)
	}
	if forceDirect || proxyStr == "" {
		return pt.roundTripWithRetry(directRT, req)
	}

	rt, err := pt.getOrCreateProxyTransport(proxyStr, drv)
	if err != nil {
		return nil, err
	}
	return pt.roundTripWithRetry(rt, req)
}

func isIdempotentRetryableRequest(req *http.Request) bool {
	if req == nil {
		return false
	}
	switch req.Method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
	default:
		return false
	}
	return req.Body == nil || req.Body == http.NoBody || req.GetBody != nil
}

func isRetryableTransportErr(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.Canceled) ||
		errors.Is(err, context.DeadlineExceeded) ||
		errors.Is(err, errs.ErrOutboundBlocked) ||
		errors.Is(err, errs.ErrPermission) {
		return false
	}
	if errors.Is(err, io.EOF) ||
		errors.Is(err, io.ErrUnexpectedEOF) ||
		errors.Is(err, syscall.ECONNRESET) ||
		errors.Is(err, syscall.EPIPE) ||
		errors.Is(err, syscall.ECONNABORTED) {
		return true
	}
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return true
	}
	lower := strings.ToLower(err.Error())
	for _, kw := range []string{
		"forcibly closed by the remote host",
		"connection reset by peer",
		"broken pipe",
		"use of closed network connection",
		"unexpected eof",
		"http2: client connection lost",
		"http2: server sent goaway",
		"http2: stream error",
		"http2: response body closed",
		"tls handshake timeout",
		"server closed idle connection",
		"i/o timeout",
		"wsarecv",
		"temporary failure in name resolution",
	} {
		if strings.Contains(lower, kw) {
			return true
		}
	}
	return false
}

func (pt *PolicyTransport) roundTripWithRetry(rt http.RoundTripper, req *http.Request) (*http.Response, error) {
	resp, err := rt.RoundTrip(req)
	if err == nil || !isIdempotentRetryableRequest(req) || !isRetryableTransportErr(err) || req.Context().Err() != nil {
		return resp, err
	}

	baseDelay := pt.retryBaseDelay
	if baseDelay <= 0 {
		baseDelay = 150 * time.Millisecond
	}
	const maxRetries = 2
	for attempt := 1; attempt <= maxRetries; attempt++ {
		if attempt == 1 {
			if ic, ok := rt.(interface{ CloseIdleConnections() }); ok {
				ic.CloseIdleConnections()
				pt.idleResets.Add(1)
			}
		}
		pt.retries.Add(1)
		wait := baseDelay * time.Duration(1<<uint(attempt-1))
		timer := time.NewTimer(wait)
		select {
		case <-req.Context().Done():
			timer.Stop()
			return nil, err
		case <-timer.C:
		}

		clone := req.Clone(req.Context())
		clone.Close = true
		if req.Body != nil && req.Body != http.NoBody && req.GetBody != nil {
			body, gbErr := req.GetBody()
			if gbErr != nil {
				return nil, err
			}
			clone.Body = body
		}

		resp, err = rt.RoundTrip(clone)
		if err == nil || !isRetryableTransportErr(err) || req.Context().Err() != nil {
			return resp, err
		}
	}
	return nil, err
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
		return nil, errs.WrapWithDetail(errs.ErrNetwork, drv, "proxy", "invalid_proxy_url", fmt.Sprintf("代理地址格式非法: %s", vault.Redact(proxyStr)), err)
	}

	tr := &http.Transport{
		MaxIdleConns:          64,
		MaxIdleConnsPerHost:   16,
		IdleConnTimeout:       30 * time.Second,
		TLSHandshakeTimeout:   15 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
	}

	scheme := strings.ToLower(u.Scheme)
	switch scheme {
	case "http", "https":
		tr.Proxy = http.ProxyURL(u)
		tr.DialContext = (&net.Dialer{Timeout: 15 * time.Second, KeepAlive: 30 * time.Second}).DialContext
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
	if existing, ok := pt.proxyTransports[proxyStr]; ok {
		pt.mu.Unlock()
		return existing, nil
	}
	pt.proxyTransports[proxyStr] = tr
	pt.mu.Unlock()
	return tr, nil
}

func isMetadataIP(ip net.IP) bool {
	ip4 := ip.To4()
	return ip4 != nil && ip4[0] == 169 && ip4[1] == 254 && ip4[2] == 169 && ip4[3] == 254
}
