package api

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"math"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	stdpath "path"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/guard"
	"github.com/lcq3327/rockpan/core/store"
	"github.com/lcq3327/rockpan/core/vault"
	"github.com/lcq3327/rockpan/core/vfs"
	"golang.org/x/crypto/argon2"
)

const (
	consoleSessKey    = "rp_csid"
	shareUnlockPrefix = "rp_su_"

	consoleMinAdminPassLen   = 12
	consoleLoginMaxFailures  = 5
	consoleLoginWindow       = 5 * time.Minute
	shareUnlockMaxFailures   = 10
	shareUnlockWindow        = 5 * time.Minute
	webConsoleSessionTTL     = 24 * time.Hour
	shareUnlockCookieTTL     = 1 * time.Hour
	shareRelayCopyBufBytes   = 64 * 1024
	consoleArgonTime         = uint32(3)
	consoleArgonMemoryKiB    = uint32(64 * 1024)
	consoleArgonThreads      = uint8(4)
	consoleArgonHashLen      = uint32(32)
	consoleArgonSaltLen      = 16
)

// WebConsoleConfig 配置无头 NAS / Docker Web 控制台、可信代理与防爆破鉴权参数。
type WebConsoleConfig struct {
	Enabled           bool
	Headless          bool
	AllowLAN          bool
	AdminPassphrase   string
	AllowedHosts      []string
	TrustedProxyCIDRs []string
	GatewayAddr       string
	Now               func() time.Time
}

type allowedHostRule struct {
	host string
	port string
}

type webConsoleSession struct {
	clientIP  string
	createdAt time.Time
	expiresAt time.Time
}

type slidingWindowLimiter struct {
	mu          sync.Mutex
	window      time.Duration
	maxFailures int
	nowFn       func() time.Time
	failures    map[string][]time.Time
}

func newSlidingWindowLimiter(window time.Duration, maxFailures int, nowFn func() time.Time) *slidingWindowLimiter {
	if nowFn == nil {
		nowFn = time.Now
	}
	return &slidingWindowLimiter{
		window:      window,
		maxFailures: maxFailures,
		nowFn:       nowFn,
		failures:    make(map[string][]time.Time),
	}
}

func (l *slidingWindowLimiter) checkBlocked(key string) (retryAfterSec int, blocked bool) {
	if l == nil {
		return 0, false
	}
	now := l.nowFn()
	l.mu.Lock()
	defer l.mu.Unlock()
	list := l.pruneKeyLocked(key, now)
	if len(list) < l.maxFailures {
		return 0, false
	}
	rem := list[0].Add(l.window).Sub(now)
	sec := int(math.Ceil(rem.Seconds()))
	if sec < 1 {
		sec = 1
	}
	return sec, true
}

func (l *slidingWindowLimiter) recordFailure(key string) {
	if l == nil {
		return
	}
	now := l.nowFn()
	l.mu.Lock()
	defer l.mu.Unlock()
	list := l.pruneKeyLocked(key, now)
	list = append(list, now)
	l.failures[key] = list
	if len(l.failures) > 1024 {
		cutoff := now.Add(-l.window)
		for k, entries := range l.failures {
			kept := filterTimesAfter(entries, cutoff)
			if len(kept) == 0 {
				delete(l.failures, k)
			} else {
				l.failures[k] = kept
			}
		}
	}
}

func (l *slidingWindowLimiter) reset(key string) {
	if l == nil {
		return
	}
	l.mu.Lock()
	delete(l.failures, key)
	l.mu.Unlock()
}

func (l *slidingWindowLimiter) pruneKeyLocked(key string, now time.Time) []time.Time {
	entries := l.failures[key]
	if len(entries) == 0 {
		return nil
	}
	kept := filterTimesAfter(entries, now.Add(-l.window))
	if len(kept) == 0 {
		delete(l.failures, key)
		return nil
	}
	l.failures[key] = kept
	return kept
}

func filterTimesAfter(entries []time.Time, cutoff time.Time) []time.Time {
	idx := 0
	for idx < len(entries) && !entries[idx].After(cutoff) {
		idx++
	}
	if idx == 0 {
		return entries
	}
	if idx >= len(entries) {
		return nil
	}
	out := make([]time.Time, len(entries)-idx)
	copy(out, entries[idx:])
	return out
}

type webConsoleState struct {
	enabled          bool
	headless         bool
	allowLAN         bool
	gatewayAddr      string
	adminHash        string
	allowedHostsRaw  []string
	allowedHosts     []allowedHostRule
	trustedRaw       []string
	trustedPrefixes  []netip.Prefix
	nowFn            func() time.Time
	loginLimiter     *slidingWindowLimiter
	shareLimiter     *slidingWindowLimiter
	shareHMACKey     []byte
	sessionsMu       sync.RWMutex
	sessions         map[string]webConsoleSession
	store            *store.Store
	vfs              *vfs.VFS
	isVaultLockedFn  func() bool
	isCryptStoreFn   func(ctx context.Context, vfsPath string) bool
	listenAddrFn     func() string
}

func newWebConsoleState(
	cfg WebConsoleConfig,
	st *store.Store,
	v *vfs.VFS,
	isLockedFn func() bool,
	isCryptStoreFn func(ctx context.Context, vfsPath string) bool,
	listenAddrFn func() string,
) (*webConsoleState, error) {
	nowFn := cfg.Now
	if nowFn == nil {
		nowFn = time.Now
	}

	var allowedRaw []string
	var allowedRules []allowedHostRule
	for _, raw := range cfg.AllowedHosts {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			continue
		}
		rule, err := parseAllowedHostRule(trimmed)
		if err != nil {
			return nil, err
		}
		allowedRaw = append(allowedRaw, trimmed)
		allowedRules = append(allowedRules, rule)
	}

	trustedRaw, trustedPrefixes, err := parseTrustedProxyCIDRs(cfg.TrustedProxyCIDRs)
	if err != nil {
		return nil, err
	}

	hmacKey := make([]byte, 32)
	if _, err := rand.Read(hmacKey); err != nil {
		return nil, err
	}

	wc := &webConsoleState{
		enabled:         cfg.Enabled,
		headless:        cfg.Headless,
		allowLAN:        cfg.AllowLAN,
		gatewayAddr:     strings.TrimSpace(cfg.GatewayAddr),
		allowedHostsRaw: allowedRaw,
		allowedHosts:    allowedRules,
		trustedRaw:      trustedRaw,
		trustedPrefixes: trustedPrefixes,
		nowFn:           nowFn,
		loginLimiter:    newSlidingWindowLimiter(consoleLoginWindow, consoleLoginMaxFailures, nowFn),
		shareLimiter:    newSlidingWindowLimiter(shareUnlockWindow, shareUnlockMaxFailures, nowFn),
		shareHMACKey:    hmacKey,
		sessions:        make(map[string]webConsoleSession),
		store:           st,
		vfs:             v,
		isVaultLockedFn: isLockedFn,
		isCryptStoreFn:  isCryptStoreFn,
		listenAddrFn:    listenAddrFn,
	}

	if cfg.Enabled {
		trimmedPass := strings.TrimSpace(cfg.AdminPassphrase)
		if utf8.RuneCountInString(trimmedPass) < consoleMinAdminPassLen {
			return nil, errs.WrapWithDetail(
				errs.ErrPermission,
				"api",
				"init_web_console",
				"weak_admin_passphrase",
				"安全拦截：启用无头 Web 控制台时必须通过环境变量提供至少 12 位管理员口令",
				nil,
			)
		}
		passBytes := []byte(trimmedPass)
		defer vault.WipeBytes(passBytes)

		hashed, hashErr := hashPassphraseArgon2id(passBytes)
		if hashErr != nil {
			return nil, hashErr
		}
		wc.adminHash = hashed
	}
	return wc, nil
}

func hashPassphraseArgon2id(plain []byte) (string, error) {
	if len(plain) == 0 {
		return "", errors.New("api: 空口令禁止派生哈希")
	}
	salt := make([]byte, consoleArgonSaltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	sum := argon2.IDKey(plain, salt, consoleArgonTime, consoleArgonMemoryKiB, consoleArgonThreads, consoleArgonHashLen)
	defer vault.WipeBytes(sum)

	return fmt.Sprintf(
		"$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version,
		consoleArgonMemoryKiB,
		consoleArgonTime,
		consoleArgonThreads,
		base64.RawStdEncoding.EncodeToString(salt),
		base64.RawStdEncoding.EncodeToString(sum),
	), nil
}

func verifyPassphraseArgon2id(plain []byte, encoded string) bool {
	if len(plain) == 0 || strings.TrimSpace(encoded) == "" {
		return false
	}
	parts := strings.Split(strings.TrimSpace(encoded), "$")
	if len(parts) != 6 || parts[0] != "" || parts[1] != "argon2id" {
		return false
	}
	var ver int
	if _, err := fmt.Sscanf(parts[2], "v=%d", &ver); err != nil || ver != argon2.Version {
		return false
	}
	var mem, iters uint32
	var threads uint8
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &mem, &iters, &threads); err != nil {
		return false
	}
	if mem < 1024 || mem > 512*1024 || iters < 1 || iters > 16 || threads < 1 || threads > 16 {
		return false
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil || len(salt) < 8 || len(salt) > 64 {
		return false
	}
	expectedHash, err := base64.RawStdEncoding.DecodeString(parts[5])
	if err != nil || len(expectedHash) < 16 || len(expectedHash) > 128 {
		return false
	}
	derived := argon2.IDKey(plain, salt, iters, mem, threads, uint32(len(expectedHash)))
	defer vault.WipeBytes(derived)
	return subtle.ConstantTimeCompare(derived, expectedHash) == 1
}

func parseAllowedHostRule(raw string) (allowedHostRule, error) {
	cleaned := strings.TrimSpace(raw)
	if cleaned == "" || strings.ContainsAny(cleaned, "/\\@?# \t\r\n") {
		return allowedHostRule{}, fmt.Errorf("api: 非法 AllowedHosts 条目 %q", raw)
	}
	if h, p, err := net.SplitHostPort(cleaned); err == nil {
		host := strings.ToLower(strings.Trim(strings.TrimSpace(h), "[]"))
		port := strings.TrimSpace(p)
		if host == "" || port == "" {
			return allowedHostRule{}, fmt.Errorf("api: 非法 AllowedHosts 条目 %q", raw)
		}
		if portNum, pErr := strconv.Atoi(port); pErr != nil || portNum < 1 || portNum > 65535 {
			return allowedHostRule{}, fmt.Errorf("api: 非法 AllowedHosts 端口 %q", raw)
		}
		if addr, aErr := netip.ParseAddr(host); aErr == nil {
			host = addr.Unmap().String()
		}
		return allowedHostRule{host: host, port: port}, nil
	}
	host := strings.ToLower(strings.Trim(cleaned, "[]"))
	if strings.Contains(host, ":") {
		addr, aErr := netip.ParseAddr(host)
		if aErr != nil {
			return allowedHostRule{}, fmt.Errorf("api: 非法 AllowedHosts IPv6/端口条目 %q", raw)
		}
		host = addr.Unmap().String()
	}
	return allowedHostRule{host: host}, nil
}

func parseTrustedProxyCIDRs(cidrs []string) ([]string, []netip.Prefix, error) {
	var rawList []string
	var prefixes []netip.Prefix
	for _, raw := range cidrs {
		s := strings.TrimSpace(raw)
		if s == "" {
			continue
		}
		if strings.Contains(s, "/") {
			pfx, err := netip.ParsePrefix(s)
			if err != nil {
				return nil, nil, fmt.Errorf("api: 非法 TrustedProxyCIDR %q: %w", raw, err)
			}
			addr := pfx.Addr().Unmap()
			bits := pfx.Bits()
			if pfx.Addr().Is4In6() {
				bits -= 96
				if bits < 0 {
					bits = 0
				}
			}
			norm := netip.PrefixFrom(addr, bits).Masked()
			rawList = append(rawList, norm.String())
			prefixes = append(prefixes, norm)
			continue
		}
		addr, err := netip.ParseAddr(strings.Trim(s, "[]"))
		if err != nil {
			return nil, nil, fmt.Errorf("api: 非法 TrustedProxy IP %q: %w", raw, err)
		}
		addr = addr.Unmap()
		norm := netip.PrefixFrom(addr, addr.BitLen())
		rawList = append(rawList, s)
		prefixes = append(prefixes, norm)
	}
	return rawList, prefixes, nil
}

func parseRemoteAddrIP(remoteAddr string) (netip.Addr, bool) {
	raw := strings.TrimSpace(remoteAddr)
	if raw == "" {
		return netip.Addr{}, false
	}
	if h, _, err := net.SplitHostPort(raw); err == nil {
		raw = h
	}
	raw = strings.Trim(raw, "[]")
	if zoneIdx := strings.IndexByte(raw, '%'); zoneIdx >= 0 {
		raw = raw[:zoneIdx]
	}
	addr, err := netip.ParseAddr(raw)
	if err != nil {
		return netip.Addr{}, false
	}
	return addr.Unmap(), true
}

func firstCSVValue(raw string) string {
	val := strings.TrimSpace(raw)
	if idx := strings.IndexByte(val, ','); idx >= 0 {
		val = strings.TrimSpace(val[:idx])
	}
	return val
}

func (wc *webConsoleState) isTrustedProxyRemote(r *http.Request) bool {
	if wc == nil || len(wc.trustedPrefixes) == 0 || r == nil {
		return false
	}
	addr, ok := parseRemoteAddrIP(r.RemoteAddr)
	if !ok {
		return false
	}
	for _, pfx := range wc.trustedPrefixes {
		if pfx.Contains(addr) {
			return true
		}
	}
	return false
}

func (wc *webConsoleState) isTrustedIP(addr netip.Addr) bool {
	u := addr.Unmap()
	for _, pfx := range wc.trustedPrefixes {
		if pfx.Contains(u) {
			return true
		}
	}
	return false
}

// clientIP 解析客户端真实来源 IP：仅当 r.RemoteAddr 命中 TrustedProxyCIDRs 时才采信 X-Forwarded-For。
func (wc *webConsoleState) clientIP(r *http.Request) string {
	if r == nil {
		return ""
	}
	remoteAddr, ok := parseRemoteAddrIP(r.RemoteAddr)
	remoteStr := strings.TrimSpace(r.RemoteAddr)
	if ok {
		remoteStr = remoteAddr.String()
	}
	if wc == nil || !wc.isTrustedProxyRemote(r) {
		return remoteStr
	}
	xff := strings.TrimSpace(r.Header.Get("X-Forwarded-For"))
	if xff == "" {
		return remoteStr
	}
	segs := strings.Split(xff, ",")
	var leftMost netip.Addr
	for i := len(segs) - 1; i >= 0; i-- {
		parsed, valid := parseRemoteAddrIP(segs[i])
		if !valid {
			continue
		}
		leftMost = parsed
		if !wc.isTrustedIP(parsed) {
			return parsed.String()
		}
	}
	if leftMost.IsValid() {
		return leftMost.String()
	}
	return remoteStr
}

func (wc *webConsoleState) isHTTPSRequest(r *http.Request) bool {
	if r == nil {
		return false
	}
	if r.TLS != nil {
		return true
	}
	if wc != nil && wc.isTrustedProxyRemote(r) {
		proto := strings.ToLower(firstCSVValue(r.Header.Get("X-Forwarded-Proto")))
		return proto == "https"
	}
	return false
}

func splitHostPortClean(hostPort string) (host string, port string, ok bool) {
	trimmed := strings.TrimSpace(hostPort)
	if trimmed == "" || strings.ContainsAny(trimmed, "/\\@?# \t\r\n") {
		return "", "", false
	}
	if h, p, err := net.SplitHostPort(trimmed); err == nil {
		host = strings.ToLower(strings.Trim(strings.TrimSpace(h), "[]"))
		port = strings.TrimSpace(p)
		if host == "" {
			return "", "", false
		}
		if addr, aErr := netip.ParseAddr(host); aErr == nil {
			host = addr.Unmap().String()
		}
		return host, port, true
	}
	host = strings.ToLower(strings.Trim(trimmed, "[]"))
	if addr, aErr := netip.ParseAddr(host); aErr == nil {
		host = addr.Unmap().String()
	} else if strings.Contains(host, ":") {
		return "", "", false
	}
	return host, "", true
}

func defaultPortForScheme(scheme string) string {
	if strings.EqualFold(scheme, "https") {
		return "443"
	}
	return "80"
}

func (wc *webConsoleState) effectiveRequestTarget(r *http.Request) (scheme, host, port string, ok bool) {
	if r == nil {
		return "", "", "", false
	}
	rawHost := strings.TrimSpace(r.Host)
	if wc != nil && wc.isTrustedProxyRemote(r) {
		if xfh := strings.TrimSpace(firstCSVValue(r.Header.Get("X-Forwarded-Host"))); xfh != "" {
			rawHost = xfh
		}
	}
	host, port, ok = splitHostPortClean(rawHost)
	if !ok || host == "" {
		return "", "", "", false
	}
	scheme = "http"
	if wc.isHTTPSRequest(r) {
		scheme = "https"
	}
	if port == "" {
		port = defaultPortForScheme(scheme)
	}
	return scheme, host, port, true
}

func (wc *webConsoleState) isAllowedHostValue(hostPort string) bool {
	host, port, ok := splitHostPortClean(hostPort)
	if !ok {
		return false
	}
	if wc != nil && wc.listenAddrFn != nil {
		if lh, lp, lOK := splitHostPortClean(wc.listenAddrFn()); lOK && lh != "" {
			if strings.EqualFold(host, lh) && (lp == "" || port == lp || (port == "" && (lp == "80" || lp == "443"))) {
				return true
			}
		}
	}
	if isLoopbackHostPort(hostPort) {
		if wc != nil && wc.listenAddrFn != nil {
			if _, lp, lOK := splitHostPortClean(wc.listenAddrFn()); lOK && lp != "" {
				return port == lp || (port == "" && (lp == "80" || lp == "443"))
			}
		}
		return true
	}
	if wc == nil {
		return false
	}
	for _, rule := range wc.allowedHosts {
		if !strings.EqualFold(host, rule.host) {
			continue
		}
		if rule.port == "" || port == rule.port {
			return true
		}
	}
	return false
}

func (wc *webConsoleState) isAllowedRequestHost(r *http.Request) bool {
	if r == nil || !wc.isAllowedHostValue(r.Host) {
		return false
	}
	if wc != nil && wc.isTrustedProxyRemote(r) {
		if xfh := strings.TrimSpace(firstCSVValue(r.Header.Get("X-Forwarded-Host"))); xfh != "" {
			if !wc.isAllowedHostValue(xfh) {
				return false
			}
		}
	}
	return true
}

// isAllowedOrigin 严格校验 Origin 或退化 Referer 与当前请求目标协议、主机及端口完全一致，阻止跨端口同站 CSRF。
func (wc *webConsoleState) isAllowedOrigin(r *http.Request, origin string) bool {
	raw := strings.TrimSpace(origin)
	if raw == "" || strings.EqualFold(raw, "null") {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil {
		return false
	}
	origScheme := strings.ToLower(u.Scheme)
	if origScheme != "http" && origScheme != "https" {
		return false
	}
	origHost, origPort, ok := splitHostPortClean(u.Host)
	if !ok || origHost == "" {
		return false
	}
	if origPort == "" {
		origPort = defaultPortForScheme(origScheme)
	}
	reqScheme, reqHost, reqPort, reqOK := wc.effectiveRequestTarget(r)
	if !reqOK {
		return false
	}
	if origScheme != reqScheme || !strings.EqualFold(origHost, reqHost) || origPort != reqPort {
		return false
	}
	return wc.isAllowedHostValue(u.Host)
}

func (wc *webConsoleState) hasSameOriginWriteProof(r *http.Request) bool {
	if r == nil {
		return false
	}
	if origin := strings.TrimSpace(r.Header.Get("Origin")); origin != "" {
		return wc.isAllowedOrigin(r, origin)
	}
	if ref := strings.TrimSpace(r.Header.Get("Referer")); ref != "" {
		return wc.isAllowedOrigin(r, ref)
	}
	return false
}

func (wc *webConsoleState) createSession(clientIP string) (string, error) {
	sid, err := randomHex(32)
	if err != nil {
		return "", err
	}
	now := wc.nowFn()
	wc.sessionsMu.Lock()
	if len(wc.sessions) > 256 {
		for k, sess := range wc.sessions {
			if !now.Before(sess.expiresAt) {
				delete(wc.sessions, k)
			}
		}
	}
	wc.sessions[sid] = webConsoleSession{
		clientIP:  clientIP,
		createdAt: now,
		expiresAt: now.Add(webConsoleSessionTTL),
	}
	wc.sessionsMu.Unlock()
	return sid, nil
}

func (wc *webConsoleState) hasValidSession(r *http.Request) bool {
	if wc == nil || !wc.enabled || r == nil {
		return false
	}
	c, err := r.Cookie(consoleSessKey)
	if err != nil || strings.TrimSpace(c.Value) == "" {
		return false
	}
	now := wc.nowFn()
	wc.sessionsMu.RLock()
	sess, ok := wc.sessions[c.Value]
	wc.sessionsMu.RUnlock()
	if !ok {
		return false
	}
	if !now.Before(sess.expiresAt) {
		wc.sessionsMu.Lock()
		delete(wc.sessions, c.Value)
		wc.sessionsMu.Unlock()
		return false
	}
	return true
}

func (wc *webConsoleState) deleteSession(r *http.Request) {
	if wc == nil || r == nil {
		return
	}
	c, err := r.Cookie(consoleSessKey)
	if err != nil || strings.TrimSpace(c.Value) == "" {
		return
	}
	wc.sessionsMu.Lock()
	delete(wc.sessions, c.Value)
	wc.sessionsMu.Unlock()
}

func (wc *webConsoleState) handleLoginPage(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		writeJSONError(w, http.StatusMethodNotAllowed, "不支持的请求方法")
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Frame-Options", "DENY")
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodHead {
		return
	}
	_, _ = w.Write([]byte(consoleLoginPageHTML))
}

func (wc *webConsoleState) handleLoginPOST(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, "不支持的请求方法")
		return
	}
	// 在触及登录限流器前先做同源写证明与非表单客户端头校验，阻断跨站表单/脚本恶意刷爆 429 封锁。
	if !wc.hasSameOriginWriteProof(r) {
		writeJSONError(w, http.StatusForbidden, "非法来源 Origin 或 Referer")
		return
	}
	if !isConsoleFormContentType(r.Header.Get("Content-Type")) && !isValidRockPanClientHeader(r) {
		writeJSONError(w, http.StatusForbidden, "缺少受保护客户端请求头")
		return
	}

	ip := wc.clientIP(r)
	if retrySec, blocked := wc.loginLimiter.checkBlocked(ip); blocked {
		w.Header().Set("Retry-After", strconv.Itoa(retrySec))
		writeJSONError(w, http.StatusTooManyRequests, "登录失败次数过多，请稍后再试")
		return
	}

	rawBody, err := io.ReadAll(io.LimitReader(r.Body, 4096))
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "读取登录请求失败")
		return
	}
	defer vault.WipeBytes(rawBody)

	passBytes, isFormSubmit := parseConsolePassInput(r.Header.Get("Content-Type"), rawBody)
	defer vault.WipeBytes(passBytes)

	if len(passBytes) == 0 || !verifyPassphraseArgon2id(passBytes, wc.adminHash) {
		wc.loginLimiter.recordFailure(ip)
		writeJSONError(w, http.StatusUnauthorized, "管理员口令错误")
		return
	}

	wc.loginLimiter.reset(ip)
	sid, err := wc.createSession(ip)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "签发控制台会话失败")
		return
	}

	http.SetCookie(w, &http.Cookie{
		Name:     consoleSessKey,
		Value:    sid,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   wc.isHTTPSRequest(r),
		MaxAge:   int(webConsoleSessionTTL.Seconds()),
	})

	if isFormSubmit && strings.Contains(strings.ToLower(r.Header.Get("Accept")), "text/html") {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (wc *webConsoleState) handleLogoutPOST(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, "不支持的请求方法")
		return
	}
	if !isValidRockPanClientHeader(r) || !wc.hasSameOriginWriteProof(r) {
		writeJSONError(w, http.StatusForbidden, "非法来源或缺少受保护客户端请求头")
		return
	}
	wc.deleteSession(r)
	http.SetCookie(w, &http.Cookie{
		Name:     consoleSessKey,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   wc.isHTTPSRequest(r),
		MaxAge:   -1,
	})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func isConsoleFormContentType(contentType string) bool {
	ct := strings.ToLower(strings.TrimSpace(contentType))
	if idx := strings.IndexByte(ct, ';'); idx >= 0 {
		ct = strings.TrimSpace(ct[:idx])
	}
	return ct == "application/x-www-form-urlencoded"
}

func parseConsolePassInput(contentType string, rawBody []byte) (passBytes []byte, isForm bool) {
	if isConsoleFormContentType(contentType) {
		vals, err := url.ParseQuery(string(rawBody))
		if err != nil {
			return nil, true
		}
		v := strings.TrimSpace(vals.Get("passphrase"))
		if v == "" {
			v = strings.TrimSpace(vals.Get("pass_code"))
		}
		if v == "" {
			v = strings.TrimSpace(vals.Get("password"))
		}
		return []byte(v), true
	}
	var payload struct {
		Passphrase string `json:"passphrase"`
		PassCode   string `json:"pass_code"`
		Password   string `json:"password"`
	}
	if err := unmarshalJSONStrictBytes(rawBody, &payload); err == nil {
		v := strings.TrimSpace(payload.Passphrase)
		if v == "" {
			v = strings.TrimSpace(payload.PassCode)
		}
		if v == "" {
			v = strings.TrimSpace(payload.Password)
		}
		return []byte(v), false
	}
	return nil, false
}

func unmarshalJSONStrictBytes(raw []byte, dst any) error {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" {
		return errors.New("empty json")
	}
	return json.Unmarshal(raw, dst)
}

func (wc *webConsoleState) handleShareRoute(w http.ResponseWriter, r *http.Request) {
	if wc == nil || !wc.enabled || wc.store == nil || wc.vfs == nil {
		writeJSONError(w, http.StatusNotFound, "只读外链分享未启用")
		return
	}
	if wc.isVaultLockedFn != nil && wc.isVaultLockedFn() {
		writeJSONError(w, http.StatusLocked, "保险箱已锁定，暂无法读取分享内容")
		return
	}

	rest := strings.TrimPrefix(r.URL.Path, "/share/")
	rest = strings.TrimSuffix(rest, "/")
	if rest == "" {
		writeJSONError(w, http.StatusNotFound, "分享外链不存在")
		return
	}
	parts := strings.Split(rest, "/")
	rawKey := strings.TrimSpace(parts[0])
	if rawKey == "" || rawKey == "." || rawKey == ".." || strings.ContainsAny(rawKey, "\\\x00 \t\r\n") {
		writeJSONError(w, http.StatusBadRequest, "非法分享外链标识")
		return
	}

	// 严格禁止将提取码放进 URL 查询参数，防止浏览器历史与代理日志泄漏明文提取码。
	if queryContainsPassParam(r.URL.Query()) {
		writeJSONError(w, http.StatusBadRequest, "安全拦截：禁止在 URL 查询参数中传递提取码")
		return
	}

	// 只读分享路由严禁任何写操作方法（除 /unlock 的 POST 外，其余仅允许 GET/HEAD）。
	isUnlockRoute := len(parts) == 2 && parts[1] == "unlock"
	if isUnlockRoute {
		if r.Method != http.MethodPost {
			writeJSONError(w, http.StatusMethodNotAllowed, "不支持的请求方法")
			return
		}
	} else {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			writeJSONError(w, http.StatusMethodNotAllowed, "只读外链严禁写入或修改操作")
			return
		}
	}

	ctx, cancel := context.WithTimeout(r.Context(), vfsBrowserListTimeout)
	defer cancel()

	sum := sha256.Sum256([]byte(rawKey))
	keyHash := hex.EncodeToString(sum[:])
	link, err := wc.store.GetConsoleShareLinkByKeyHash(ctx, keyHash)
	if err != nil {
		writeJSONError(w, errs.HTTPStatus(err), "分享外链不存在")
		return
	}

	nowUnix := wc.nowFn().Unix()
	if !link.Enabled {
		writeJSONError(w, http.StatusForbidden, "分享外链已被吊销或停用")
		return
	}
	if link.ExpiresAt > 0 && nowUnix >= link.ExpiresAt {
		writeJSONError(w, http.StatusGone, "分享外链已过期")
		return
	}
	if link.MaxDownloads > 0 && link.DownloadCount >= link.MaxDownloads {
		writeJSONError(w, http.StatusGone, "分享外链已达到最大下载次数上限")
		return
	}

	// 每次对外访问前再次强制复核 Crypt 加密作用域，确保加密路径绝对零明文外泄（D-020）。
	if wc.isEncryptedSharePath(ctx, link.VFSPath) {
		writeJSONError(w, http.StatusForbidden, "安全拦截：禁止对外共享私密保险箱加密路径")
		return
	}

	switch {
	case len(parts) == 1:
		wc.handleShareLanding(w, r, rawKey, link)
	case len(parts) == 2 && parts[1] == "unlock":
		wc.handleShareUnlock(w, r, rawKey, link)
	case len(parts) == 2 && parts[1] == "ls":
		wc.handleShareList(w, r, ctx, link)
	case len(parts) == 2 && parts[1] == "download":
		wc.handleShareDownload(w, r, ctx, link)
	default:
		writeJSONError(w, http.StatusNotFound, "未知分享外链接口路径")
	}
}

func queryContainsPassParam(q url.Values) bool {
	for _, k := range []string{"pass", "pass_code", "passcode", "code", "pwd", "password"} {
		if strings.TrimSpace(q.Get(k)) != "" {
			return true
		}
	}
	return false
}

func (wc *webConsoleState) isEncryptedSharePath(ctx context.Context, vfsPath string) bool {
	if wc == nil {
		return true
	}
	if wc.vfs != nil && wc.vfs.IsEncryptedPath(vfsPath) {
		return true
	}
	if wc.isCryptStoreFn != nil && wc.isCryptStoreFn(ctx, vfsPath) {
		return true
	}
	return false
}

func shareUnlockName(linkID string) string {
	var b strings.Builder
	b.Grow(len(shareUnlockPrefix) + len(linkID))
	b.WriteString(shareUnlockPrefix)
	for _, ch := range linkID {
		if (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9') || ch == '-' || ch == '_' {
			b.WriteRune(ch)
		}
	}
	return b.String()
}

func (wc *webConsoleState) signShareUnlockValue(link store.ConsoleShareLink, expUnix int64) string {
	expStr := strconv.FormatInt(expUnix, 10)
	mac := hmac.New(sha256.New, wc.shareHMACKey)
	_, _ = mac.Write([]byte(link.ID + "\n" + link.ShareKeyHash + "\n" + expStr))
	return expStr + "." + hex.EncodeToString(mac.Sum(nil))
}

func (wc *webConsoleState) hasValidShareUnlockCookie(r *http.Request, link store.ConsoleShareLink) bool {
	if !link.HasPass {
		return true
	}
	if wc == nil || r == nil {
		return false
	}
	c, err := r.Cookie(shareUnlockName(link.ID))
	if err != nil || strings.TrimSpace(c.Value) == "" {
		return false
	}
	expStr, sigHex, ok := strings.Cut(strings.TrimSpace(c.Value), ".")
	if !ok {
		return false
	}
	expUnix, err := strconv.ParseInt(expStr, 10, 64)
	if err != nil || wc.nowFn().Unix() > expUnix {
		return false
	}
	expected := wc.signShareUnlockValue(link, expUnix)
	return subtle.ConstantTimeCompare([]byte(strings.TrimSpace(c.Value)), []byte(expected)) == 1 && sigHex != ""
}

func (wc *webConsoleState) handleShareUnlock(w http.ResponseWriter, r *http.Request, rawKey string, link store.ConsoleShareLink) {
	if origin := strings.TrimSpace(r.Header.Get("Origin")); origin != "" {
		if !wc.isAllowedOrigin(r, origin) {
			writeJSONError(w, http.StatusForbidden, "非法来源 Origin")
			return
		}
	}
	limiterKey := wc.clientIP(r) + ":" + link.ID
	if retrySec, blocked := wc.shareLimiter.checkBlocked(limiterKey); blocked {
		w.Header().Set("Retry-After", strconv.Itoa(retrySec))
		writeJSONError(w, http.StatusTooManyRequests, "提取码错误次数过多，请稍后再试")
		return
	}

	rawBody, err := io.ReadAll(io.LimitReader(r.Body, 4096))
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "读取解锁请求失败")
		return
	}
	defer vault.WipeBytes(rawBody)

	passBytes, isForm := parseConsolePassInput(r.Header.Get("Content-Type"), rawBody)
	defer vault.WipeBytes(passBytes)

	if link.HasPass {
		if len(passBytes) == 0 || !verifyPassphraseArgon2id(passBytes, link.PassHash) {
			wc.shareLimiter.recordFailure(limiterKey)
			writeJSONError(w, http.StatusUnauthorized, "提取码错误")
			return
		}
	}
	wc.shareLimiter.reset(limiterKey)

	nowUnix := wc.nowFn().Unix()
	ttlSec := int(shareUnlockCookieTTL.Seconds())
	if link.ExpiresAt > 0 {
		rem := int(link.ExpiresAt - nowUnix)
		if rem > 0 && rem < ttlSec {
			ttlSec = rem
		}
	}
	expUnix := nowUnix + int64(ttlSec)
	cookiePath := "/share/" + url.PathEscape(rawKey)

	http.SetCookie(w, &http.Cookie{
		Name:     shareUnlockName(link.ID),
		Value:    wc.signShareUnlockValue(link, expUnix),
		Path:     cookiePath,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   wc.isHTTPSRequest(r),
		MaxAge:   ttlSec,
	})

	if isForm && strings.Contains(strings.ToLower(r.Header.Get("Accept")), "text/html") {
		http.Redirect(w, r, cookiePath, http.StatusSeeOther)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"unlocked": true})
}

func resolveShareSubPath(rootVFSPath string, isDir bool, rawSub string) (targetVFSPath string, relSubPath string, err error) {
	trimmed := strings.TrimSpace(rawSub)
	if strings.ContainsRune(trimmed, 0) || strings.Contains(trimmed, "\\") {
		return "", "", errs.WrapWithDetail(errs.ErrPermission, "share", "path", "bad_chars", "禁止非法路径字符", nil)
	}
	for _, seg := range strings.Split(trimmed, "/") {
		if seg == ".." {
			return "", "", errs.WrapWithDetail(errs.ErrPermission, "share", "path", "traversal_forbidden", "禁止路径穿越访问 (..)", nil)
		}
	}
	if !isDir {
		if trimmed != "" && trimmed != "/" {
			return "", "", errs.WrapWithDetail(errs.ErrNotSupported, "share", "path", "file_subpath_forbidden", "单文件分享不支持子路径参数", nil)
		}
		return rootVFSPath, "/", nil
	}
	if trimmed == "" || trimmed == "/" || trimmed == "." {
		return rootVFSPath, "/", nil
	}
	cleanRel := stdpath.Clean("/" + strings.TrimPrefix(trimmed, "/"))
	if cleanRel == "/" || cleanRel == "." {
		return rootVFSPath, "/", nil
	}
	target := stdpath.Join(rootVFSPath, strings.TrimPrefix(cleanRel, "/"))
	rootPrefix := strings.TrimSuffix(rootVFSPath, "/") + "/"
	if target != rootVFSPath && !strings.HasPrefix(target, rootPrefix) {
		return "", "", errs.WrapWithDetail(errs.ErrPermission, "share", "path", "outside_root", "禁止越出分享根目录访问", nil)
	}
	return target, cleanRel, nil
}

type shareEntryDTO struct {
	Name    string `json:"name"`
	RelPath string `json:"rel_path"`
	Size    int64  `json:"size"`
	ModTime int64  `json:"mod_time"`
	IsDir   bool   `json:"is_dir"`
}

func (wc *webConsoleState) handleShareList(w http.ResponseWriter, r *http.Request, ctx context.Context, link store.ConsoleShareLink) {
	if link.HasPass && !wc.hasValidShareUnlockCookie(r, link) {
		writeJSONError(w, http.StatusUnauthorized, "需要输入提取码解锁后查看")
		return
	}
	targetVFSPath, relSubPath, pathErr := resolveShareSubPath(link.VFSPath, link.IsDir, r.URL.Query().Get("path"))
	if pathErr != nil {
		writeJSONError(w, http.StatusBadRequest, pathErr.Error())
		return
	}
	if wc.isEncryptedSharePath(ctx, targetVFSPath) {
		writeJSONError(w, http.StatusForbidden, "安全拦截：禁止浏览私密保险箱加密子目录")
		return
	}

	if !link.IsDir {
		ent, err := wc.vfs.Stat(ctx, targetVFSPath)
		if err != nil {
			writeJSONError(w, errs.HTTPStatus(err), err.Error())
			return
		}
		var modUnix int64
		if !ent.ModTime.IsZero() {
			modUnix = ent.ModTime.Unix()
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"title":   link.Title,
			"is_dir":  false,
			"path":    "/",
			"entries": []shareEntryDTO{{Name: ent.Name, RelPath: "/", Size: ent.Size, ModTime: modUnix, IsDir: false}},
		})
		return
	}

	entries, err := wc.vfs.List(ctx, targetVFSPath)
	if err != nil {
		writeJSONError(w, errs.HTTPStatus(err), err.Error())
		return
	}

	rootPrefix := strings.TrimSuffix(link.VFSPath, "/")
	items := make([]shareEntryDTO, 0, len(entries))
	for _, ent := range entries {
		if wc.isEncryptedSharePath(ctx, ent.Path) {
			continue
		}
		rel := strings.TrimPrefix(ent.Path, rootPrefix)
		if rel == "" {
			rel = "/" + ent.Name
		}
		if !strings.HasPrefix(rel, "/") {
			rel = "/" + rel
		}
		var modUnix int64
		if !ent.ModTime.IsZero() {
			modUnix = ent.ModTime.Unix()
		}
		items = append(items, shareEntryDTO{
			Name:    ent.Name,
			RelPath: rel,
			Size:    ent.Size,
			ModTime: modUnix,
			IsDir:   ent.IsDir,
		})
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].IsDir != items[j].IsDir {
			return items[i].IsDir
		}
		return strings.ToLower(items[i].Name) < strings.ToLower(items[j].Name)
	})

	writeJSON(w, http.StatusOK, map[string]any{
		"title":   link.Title,
		"is_dir":  true,
		"path":    relSubPath,
		"entries": items,
	})
}

func (wc *webConsoleState) handleShareDownload(w http.ResponseWriter, r *http.Request, ctx context.Context, link store.ConsoleShareLink) {
	if link.HasPass && !wc.hasValidShareUnlockCookie(r, link) {
		writeJSONError(w, http.StatusUnauthorized, "需要输入提取码解锁后下载")
		return
	}
	targetVFSPath, _, pathErr := resolveShareSubPath(link.VFSPath, link.IsDir, r.URL.Query().Get("path"))
	if pathErr != nil {
		writeJSONError(w, http.StatusBadRequest, pathErr.Error())
		return
	}
	if wc.isEncryptedSharePath(ctx, targetVFSPath) {
		writeJSONError(w, http.StatusForbidden, "安全拦截：禁止下载私密保险箱加密文件")
		return
	}

	ent, err := wc.vfs.Stat(ctx, targetVFSPath)
	if err != nil {
		writeJSONError(w, errs.HTTPStatus(err), err.Error())
		return
	}
	if ent.IsDir {
		writeJSONError(w, http.StatusBadRequest, "暂不支持直接打包下载目录，请进入目录选择单个文件下载")
		return
	}

	lk, _, err := wc.vfs.ResolveLink(ctx, targetVFSPath, r.Header)
	if err != nil {
		writeJSONError(w, errs.HTTPStatus(err), err.Error())
		return
	}
	if lk.OpenRange == nil {
		writeJSONError(w, http.StatusBadGateway, "当前网盘驱动未提供流式只读代理通道")
		return
	}

	totalSize := ent.Size
	if lk.ContentLength > 0 {
		totalSize = lk.ContentLength
	}
	var start, length int64 = 0, totalSize
	isPartial := false

	if rangeHdr := strings.TrimSpace(r.Header.Get("Range")); rangeHdr != "" {
		if totalSize <= 0 {
			w.Header().Set("Content-Range", "bytes */0")
			http.Error(w, "Range Not Satisfiable", http.StatusRequestedRangeNotSatisfiable)
			return
		}
		rngStart, rngEnd, ok := parseShareByteRange(rangeHdr, totalSize)
		if !ok {
			w.Header().Set("Content-Range", fmt.Sprintf("bytes */%d", totalSize))
			http.Error(w, "Range Not Satisfiable", http.StatusRequestedRangeNotSatisfiable)
			return
		}
		start = rngStart
		length = rngEnd - rngStart + 1
		isPartial = true
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", rngStart, rngEnd, totalSize))
	}

	fileName := strings.TrimSpace(ent.Name)
	if fileName == "" {
		fileName = stdpath.Base(targetVFSPath)
	}

	if r.Method == http.MethodHead {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Accept-Ranges", "bytes")
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Disposition", formatAttachmentDisposition(fileName))
		w.Header().Set("Content-Length", strconv.FormatInt(length, 10))
		if isPartial {
			w.WriteHeader(http.StatusPartialContent)
		} else {
			w.WriteHeader(http.StatusOK)
		}
		return
	}

	var idleRC io.ReadCloser
	var streamCancel context.CancelFunc
	if length > 0 {
		streamCtx, cancelFn := context.WithCancel(r.Context())
		streamCancel = cancelFn
		rc, err := lk.OpenRange(streamCtx, start, length)
		if err != nil {
			streamCancel()
			w.Header().Del("Content-Range")
			writeJSONError(w, errs.HTTPStatus(err), err.Error())
			return
		}
		idleRC = guard.NewIdleTimeoutReadCloser(rc, streamCancel, "console_share_download", 30*time.Second)
	}
	if streamCancel != nil {
		defer streamCancel()
	}
	if idleRC != nil {
		defer idleRC.Close()
	}

	// 仅在起始位置请求且确认后端流可读时原子扣减/递增一次下载次数，防止失败请求或分片续传误耗尽次数上限。
	if start == 0 {
		if _, incErr := wc.store.IncrementConsoleShareDownload(ctx, link.ID, wc.nowFn().Unix()); incErr != nil {
			status := errs.HTTPStatus(incErr)
			if errors.Is(incErr, errs.ErrPermission) {
				status = http.StatusGone
			}
			w.Header().Del("Content-Range")
			writeJSONError(w, status, incErr.Error())
			return
		}
	}

	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Accept-Ranges", "bytes")
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", formatAttachmentDisposition(fileName))
	w.Header().Set("Content-Length", strconv.FormatInt(length, 10))

	if length == 0 {
		if isPartial {
			w.WriteHeader(http.StatusPartialContent)
		} else {
			w.WriteHeader(http.StatusOK)
		}
		return
	}

	if isPartial {
		w.WriteHeader(http.StatusPartialContent)
	} else {
		w.WriteHeader(http.StatusOK)
	}
	buf := make([]byte, shareRelayCopyBufBytes)
	_, _ = io.CopyBuffer(w, io.LimitReader(idleRC, length), buf)
}

func parseShareByteRange(rangeHeader string, size int64) (start int64, end int64, ok bool) {
	if !strings.HasPrefix(rangeHeader, "bytes=") {
		return 0, 0, false
	}
	spec := strings.TrimSpace(strings.TrimPrefix(rangeHeader, "bytes="))
	if comma := strings.IndexByte(spec, ','); comma >= 0 {
		spec = strings.TrimSpace(spec[:comma])
	}
	dash := strings.IndexByte(spec, '-')
	if dash < 0 {
		return 0, 0, false
	}
	startStr := strings.TrimSpace(spec[:dash])
	endStr := strings.TrimSpace(spec[dash+1:])
	if startStr == "" {
		suffixLen, err := strconv.ParseInt(endStr, 10, 64)
		if err != nil || suffixLen <= 0 {
			return 0, 0, false
		}
		if suffixLen > size {
			suffixLen = size
		}
		return size - suffixLen, size - 1, true
	}
	s, err := strconv.ParseInt(startStr, 10, 64)
	if err != nil || s < 0 || s >= size {
		return 0, 0, false
	}
	if endStr == "" {
		return s, size - 1, true
	}
	e, err := strconv.ParseInt(endStr, 10, 64)
	if err != nil || e < s {
		return 0, 0, false
	}
	if e >= size {
		e = size - 1
	}
	return s, e, true
}

func formatAttachmentDisposition(filename string) string {
	clean := strings.Map(func(r rune) rune {
		if r == '\r' || r == '\n' || r == '"' || r == '\\' || r < 0x20 {
			return '_'
		}
		return r
	}, filename)
	if clean == "" {
		clean = "download.bin"
	}
	asciiFallback := strings.Map(func(r rune) rune {
		if r > 0x7e || r < 0x20 {
			return '_'
		}
		return r
	}, clean)
	return fmt.Sprintf(`attachment; filename="%s"; filename*=UTF-8''%s`, asciiFallback, url.PathEscape(clean))
}

func (wc *webConsoleState) handleShareLanding(w http.ResponseWriter, r *http.Request, rawKey string, link store.ConsoleShareLink) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Frame-Options", "SAMEORIGIN")
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodHead {
		return
	}

	unlocked := wc.hasValidShareUnlockCookie(r, link)
	escTitle := html.EscapeString(link.Title)
	escKey := url.PathEscape(rawKey)

	var bodyHTML string
	if link.HasPass && !unlocked {
		bodyHTML = fmt.Sprintf(`<!doctype html>
<html lang="zh-CN">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<title>%s - 提取码验证 · RockPan</title>
<style>
:root{color-scheme:light dark;--bg:#f6f7f9;--card:#ffffff;--fg:#0f172a;--muted:#475569;--border:#e2e8f0;--accent:#4f46e5;--accent-fg:#ffffff;--err:#dc2626;}
@media(prefers-color-scheme:dark){:root{--bg:#0e1015;--card:#1a1e28;--fg:#f1f5f9;--muted:#94a3b8;--border:rgba(255,255,255,.12);--accent:#6366f1;--err:#fca5a5;}}
*{box-sizing:border-box}body{margin:0;min-height:100vh;display:flex;align-items:center;justify-content:center;padding:1.5rem;background:var(--bg);color:var(--fg);font-family:system-ui,-apple-system,sans-serif}
.card{width:100%%;max-width:24rem;padding:1.75rem;border-radius:.875rem;background:var(--card);border:1px solid var(--border);box-shadow:0 8px 24px rgba(0,0,0,.08)}
h1{margin:0 0 .5rem;font-size:1.125rem}p{margin:0 0 1.25rem;color:var(--muted);font-size:.875rem}
label{display:block;font-size:.8125rem;font-weight:600;margin-bottom:.375rem;color:var(--muted)}
input{width:100%%;padding:.625rem .75rem;border-radius:.5rem;border:1px solid var(--border);background:transparent;color:inherit;font-size:.9375rem;margin-bottom:1rem}
button{width:100%%;padding:.625rem 1rem;border:none;border-radius:.5rem;background:var(--accent);color:var(--accent-fg);font-weight:600;font-size:.9375rem;cursor:pointer}
.err{margin-top:.75rem;font-size:.8125rem;color:var(--err);min-height:1.25rem}
</style>
</head>
<body>
<main class="card">
  <h1>只读分享受提取码保护</h1>
  <p>%s</p>
  <form id="unlock-form" method="post" action="/share/%s/unlock">
    <label for="pass_code">请输入提取码</label>
    <input id="pass_code" name="pass_code" type="password" autocomplete="off" required>
    <button type="submit">验证并访问</button>
    <div id="err-msg" class="err" role="alert"></div>
  </form>
</main>
<script>
document.getElementById('unlock-form').addEventListener('submit', async function(e){
  e.preventDefault();
  var errEl = document.getElementById('err-msg');
  errEl.textContent = '';
  var code = document.getElementById('pass_code').value;
  try {
    var resp = await fetch('/share/%s/unlock', {
      method: 'POST',
      credentials: 'same-origin',
      headers: {'Content-Type': 'application/json'},
      body: JSON.stringify({pass_code: code})
    });
    if (resp.ok) { location.reload(); return; }
    var d = await resp.json().catch(function(){return {};});
    errEl.textContent = d.error || '提取码错误';
  } catch (err) {
    errEl.textContent = '网络请求失败';
  }
});
</script>
</body>
</html>`, escTitle, escTitle, escKey, escKey)
	} else {
		modeText := "只读文件分享"
		if link.IsDir {
			modeText = "只读目录分享"
		}
		bodyHTML = fmt.Sprintf(`<!doctype html>
<html lang="zh-CN">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<title>%s - 只读分享 · RockPan</title>
<style>
:root{color-scheme:light dark;--bg:#f6f7f9;--card:#ffffff;--fg:#0f172a;--muted:#475569;--border:#e2e8f0;--accent:#4f46e5;--accent-fg:#ffffff;}
@media(prefers-color-scheme:dark){:root{--bg:#0e1015;--card:#1a1e28;--fg:#f1f5f9;--muted:#94a3b8;--border:rgba(255,255,255,.12);--accent:#6366f1;}}
*{box-sizing:border-box}body{margin:0;padding:1.5rem;background:var(--bg);color:var(--fg);font-family:system-ui,-apple-system,sans-serif}
.wrap{max-width:48rem;margin:0 auto;background:var(--card);border:1px solid var(--border);border-radius:.875rem;padding:1.5rem}
header{display:flex;align-items:center;justify-content:space-between;gap:1rem;border-bottom:1px solid var(--border);padding-bottom:1rem;margin-bottom:1rem}
h1{margin:0;font-size:1.125rem}.badge{font-size:.75rem;color:var(--muted)}
.nav{display:flex;align-items:center;gap:.5rem;margin-bottom:1rem;font-size:.875rem;color:var(--muted)}
ul{list-style:none;margin:0;padding:0}li{display:flex;align-items:center;justify-content:space-between;gap:1rem;padding:.625rem .25rem;border-bottom:1px solid var(--border)}
a,button.btn{display:inline-flex;align-items:center;padding:.375rem .75rem;border-radius:.5rem;border:1px solid var(--border);background:transparent;color:inherit;text-decoration:none;font-size:.8125rem;cursor:pointer}
a.primary{background:var(--accent);border-color:var(--accent);color:var(--accent-fg)}
</style>
</head>
<body>
<main class="wrap">
  <header>
    <div><h1>%s</h1><div class="badge">%s · 零写入权限</div></div>
  </header>
  <div id="nav" class="nav"></div>
  <ul id="list"><li>正在加载...</li></ul>
</main>
<script>
var shareBase = '/share/%s';
var curPath = '/';
async function loadDir(p) {
  curPath = p || '/';
  var resp = await fetch(shareBase + '/ls?path=' + encodeURIComponent(curPath), {credentials:'same-origin'});
  var ul = document.getElementById('list');
  var nav = document.getElementById('nav');
  if (!resp.ok) {
    var e = await resp.json().catch(function(){return {};});
    ul.textContent = '';
    var errLi = document.createElement('li');
    errLi.textContent = e.error || '加载失败';
    ul.appendChild(errLi);
    return;
  }
  var data = await resp.json();
  nav.textContent = '';
  nav.appendChild(document.createTextNode('当前路径: ' + (data.path || '/')));
  if (curPath !== '/') {
    var upBtn = document.createElement('button');
    upBtn.className = 'btn';
    upBtn.id = 'up-btn';
    upBtn.type = 'button';
    upBtn.textContent = '返回上级';
    upBtn.onclick = function() {
      var segs = curPath.split('/').filter(Boolean);
      segs.pop();
      loadDir('/' + segs.join('/'));
    };
    nav.appendChild(document.createTextNode(' '));
    nav.appendChild(upBtn);
  }
  ul.textContent = '';
  (data.entries || []).forEach(function(item) {
    var li = document.createElement('li');
    var nameSpan = document.createElement('span');
    nameSpan.textContent = (item.is_dir ? '[目录] ' : '') + item.name + (item.is_dir ? '' : ' (' + item.size + ' B)');
    li.appendChild(nameSpan);
    if (item.is_dir) {
      var openBtn = document.createElement('button');
      openBtn.className = 'btn';
      openBtn.type = 'button';
      openBtn.textContent = '进入';
      openBtn.onclick = function() { loadDir(item.rel_path); };
      li.appendChild(openBtn);
    } else {
      var dl = document.createElement('a');
      dl.className = 'primary';
      dl.textContent = '下载';
      dl.href = shareBase + '/download?path=' + encodeURIComponent(item.rel_path);
      li.appendChild(dl);
    }
    ul.appendChild(li);
  });
  if ((data.entries || []).length === 0) {
    var emptyLi = document.createElement('li');
    emptyLi.textContent = '空目录';
    ul.appendChild(emptyLi);
  }
}
loadDir('/');
</script>
</body>
</html>`, escTitle, escTitle, modeText, escKey)
	}
	_, _ = w.Write([]byte(bodyHTML))
}

const consoleLoginPageHTML = `<!doctype html>
<html lang="zh-CN">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<title>RockPan 无头控制台登录</title>
<style>
:root {
  color-scheme: light dark;
  --bg: #f6f7f9;
  --card: #ffffff;
  --fg: #0f172a;
  --muted: #475569;
  --border: #e2e8f0;
  --accent: #4f46e5;
  --accent-hover: #4338ca;
  --accent-fg: #ffffff;
  --err: #dc2626;
}
@media (prefers-color-scheme: dark) {
  :root {
    --bg: #0e1015;
    --card: #1a1e28;
    --fg: #f1f5f9;
    --muted: #94a3b8;
    --border: rgba(255, 255, 255, 0.12);
    --accent: #6366f1;
    --accent-hover: #4f46e5;
    --err: #fca5a5;
  }
}
* { box-sizing: border-box; }
body {
  margin: 0;
  min-height: 100vh;
  display: flex;
  align-items: center;
  justify-content: center;
  padding: 1.5rem;
  background: var(--bg);
  color: var(--fg);
  font-family: system-ui, -apple-system, "Segoe UI", sans-serif;
}
.card {
  width: 100%;
  max-width: 24rem;
  padding: 1.75rem;
  border-radius: 0.875rem;
  background: var(--card);
  border: 1px solid var(--border);
  box-shadow: 0 10px 28px rgba(0, 0, 0, 0.08);
}
h1 { margin: 0 0 0.375rem; font-size: 1.25rem; }
p { margin: 0 0 1.25rem; font-size: 0.875rem; color: var(--muted); }
label { display: block; font-size: 0.8125rem; font-weight: 600; margin-bottom: 0.375rem; color: var(--muted); }
input {
  width: 100%;
  padding: 0.625rem 0.75rem;
  border-radius: 0.5rem;
  border: 1px solid var(--border);
  background: transparent;
  color: inherit;
  font-size: 0.9375rem;
  margin-bottom: 1rem;
}
button {
  width: 100%;
  padding: 0.65rem 1rem;
  border: none;
  border-radius: 0.5rem;
  background: var(--accent);
  color: var(--accent-fg);
  font-weight: 600;
  font-size: 0.9375rem;
  cursor: pointer;
}
button:hover { background: var(--accent-hover); }
.err { margin-top: 0.75rem; min-height: 1.25rem; font-size: 0.8125rem; color: var(--err); }
</style>
</head>
<body>
<main class="card">
  <h1>RockPan 无头控制台</h1>
  <p>请输入管理员口令（至少 12 位）以继续管理网盘与外链。</p>
  <form id="login-form" method="post" action="/api/console/login">
    <label for="passphrase">管理员口令</label>
    <input id="passphrase" name="passphrase" type="password" autocomplete="current-password" minlength="12" required>
    <button type="submit">登录控制台</button>
    <div id="err-msg" class="err" role="alert"></div>
  </form>
</main>
<script>
document.getElementById('login-form').addEventListener('submit', async function(e) {
  e.preventDefault();
  var errEl = document.getElementById('err-msg');
  errEl.textContent = '';
  var inputEl = document.getElementById('passphrase');
  try {
    var resp = await fetch('/api/console/login', {
      method: 'POST',
      credentials: 'same-origin',
      headers: { 'Content-Type': 'application/json', 'X-RockPan-Client': 'webview' },
      body: JSON.stringify({ passphrase: inputEl.value })
    });
    if (resp.ok) {
      window.location.replace('/');
      return;
    }
    var data = await resp.json().catch(function() { return {}; });
    if (resp.status === 429) {
      var retryAfter = resp.headers.get('Retry-After') || '300';
      errEl.textContent = (data.error || '登录尝试过于频繁') + '（请等待 ' + retryAfter + ' 秒）';
      return;
    }
    errEl.textContent = data.error || '登录失败';
  } catch (err) {
    errEl.textContent = '无法连接控制台服务';
  }
});
</script>
</body>
</html>`
