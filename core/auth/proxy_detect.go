package auth

import (
	"bufio"
	"context"
	"crypto/tls"
	"io"
	"net"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// DefaultProxyDetectTimeout 定义并行本地代理探测的单次硬超时（250ms），保证整体侦测控制在 300ms 内完成。
const DefaultProxyDetectTimeout = 250 * time.Millisecond

// ProxyCandidate 描述待探测的本机或环境变量代理候选条目。
type ProxyCandidate struct {
	URL    string `json:"url"`
	Scheme string `json:"scheme"`
	Port   int    `json:"port"`
	Source string `json:"source"` // env | builtin | custom
	Label  string `json:"label"`
}

// DetectedProxy 描述探测确认可用的代理及其握手往返延迟。
type DetectedProxy struct {
	URL       string `json:"url"`
	Scheme    string `json:"scheme"`
	Port      int    `json:"port"`
	Source    string `json:"source"`
	Label     string `json:"label"`
	LatencyMs int64  `json:"latency_ms"`
}

// ProxyDetectResult 汇总本机代理探测结果，供前端自动填充推荐代理与展示延迟。
type ProxyDetectResult struct {
	Found       bool            `json:"found"`
	Recommended string          `json:"recommended"`
	LatencyMs   int64           `json:"latency_ms"`
	Proxies     []DetectedProxy `json:"proxies"`
	ElapsedMs   int64           `json:"elapsed_ms"`
}

// ProxyDetectOptions 允许调整探测超时、跳过环境变量或注入自定义候选列表（用于离线单测）。
type ProxyDetectOptions struct {
	Timeout    time.Duration
	Candidates []ProxyCandidate
	SkipEnv    bool
}

var defaultPortSpecs = []ProxyCandidate{
	{URL: "http://127.0.0.1:7897", Scheme: "http", Port: 7897, Source: "builtin", Label: "Clash Verge / Mihomo (7897)"},
	{URL: "http://127.0.0.1:7890", Scheme: "http", Port: 7890, Source: "builtin", Label: "Clash / Mihomo (7890)"},
	{URL: "socks5://127.0.0.1:10808", Scheme: "socks5", Port: 10808, Source: "builtin", Label: "v2rayN SOCKS5 (10808)"},
	{URL: "http://127.0.0.1:10809", Scheme: "http", Port: 10809, Source: "builtin", Label: "v2rayN HTTP (10809)"},
	{URL: "http://127.0.0.1:20171", Scheme: "http", Port: 20171, Source: "builtin", Label: "v2rayA HTTP (20171)"},
	{URL: "socks5://127.0.0.1:1080", Scheme: "socks5", Port: 1080, Source: "builtin", Label: "本地 SOCKS5 代理 (1080)"},
}

var proxyEnvKeys = []string{
	"HTTPS_PROXY",
	"https_proxy",
	"HTTP_PROXY",
	"http_proxy",
	"ALL_PROXY",
	"all_proxy",
}

// DefaultProxyCandidates 生成去重且剥离明文凭据后的本机与环境变量代理候选清单。
func DefaultProxyCandidates(skipEnv bool) []ProxyCandidate {
	seen := make(map[string]int) // normalized URL -> index in out
	out := make([]ProxyCandidate, 0, len(defaultPortSpecs)+4)

	if !skipEnv {
		for _, k := range proxyEnvKeys {
			raw := strings.TrimSpace(os.Getenv(k))
			if raw == "" {
				continue
			}
			cand, ok := normalizeProxyCandidate(raw, "env", "系统环境变量 ("+k+")")
			if !ok {
				continue
			}
			if _, dup := seen[cand.URL]; dup {
				continue
			}
			seen[cand.URL] = len(out)
			out = append(out, cand)
		}
	}

	for _, spec := range defaultPortSpecs {
		if _, dup := seen[spec.URL]; dup {
			continue
		}
		seen[spec.URL] = len(out)
		out = append(out, spec)
	}
	return out
}

func normalizeProxyCandidate(raw, source, label string) (ProxyCandidate, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ProxyCandidate{}, false
	}
	if !strings.Contains(s, "://") {
		s = "http://" + s
	}
	u, err := url.Parse(s)
	if err != nil || u.Host == "" {
		return ProxyCandidate{}, false
	}
	scheme := strings.ToLower(strings.TrimSpace(u.Scheme))
	switch scheme {
	case "http", "https", "socks5", "socks5h":
	default:
		return ProxyCandidate{}, false
	}
	host := u.Hostname()
	portStr := u.Port()
	if host == "" {
		return ProxyCandidate{}, false
	}
	if portStr == "" {
		switch scheme {
		case "https":
			portStr = "443"
		case "http":
			portStr = "80"
		case "socks5", "socks5h":
			portStr = "1080"
		}
	}
	portNum, err := strconv.Atoi(portStr)
	if err != nil || portNum <= 0 || portNum > 65535 {
		return ProxyCandidate{}, false
	}
	// 严格剥离任何可能存在的 username/password，防止系统环境变量代理账密透传到 UI 响应。
	cleanURL := (&url.URL{
		Scheme: scheme,
		Host:   net.JoinHostPort(host, portStr),
	}).String()
	return ProxyCandidate{
		URL:    cleanURL,
		Scheme: scheme,
		Port:   portNum,
		Source: source,
		Label:  label,
	}, true
}

// DetectLocalProxies 使用默认 250ms 并行探测常见本机代理与环境变量代理。
func DetectLocalProxies(ctx context.Context) ProxyDetectResult {
	return DetectLocalProxiesWithOptions(ctx, ProxyDetectOptions{})
}

// DetectLocalProxiesWithOptions 使用可配置选项并行探测本地代理，返回排序后的可用列表与总耗时。
func DetectLocalProxiesWithOptions(ctx context.Context, opts ProxyDetectOptions) ProxyDetectResult {
	if ctx == nil {
		ctx = context.Background()
	}
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = DefaultProxyDetectTimeout
	}

	candidates := opts.Candidates
	if len(candidates) == 0 {
		candidates = DefaultProxyCandidates(opts.SkipEnv)
	}

	startAll := time.Now()
	probeCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	deadline := time.Now().Add(timeout)

	type indexedDetected struct {
		priority int
		proxy    DetectedProxy
	}

	var (
		mu   sync.Mutex
		wg   sync.WaitGroup
		hits []indexedDetected
	)

	for i, c := range candidates {
		cand := c
		prio := i
		wg.Add(1)
		go func() {
			defer wg.Done()
			latMs, ok := probeSingleProxy(probeCtx, deadline, cand)
			if !ok {
				return
			}
			mu.Lock()
			hits = append(hits, indexedDetected{
				priority: prio,
				proxy: DetectedProxy{
					URL:       cand.URL,
					Scheme:    cand.Scheme,
					Port:      cand.Port,
					Source:    cand.Source,
					Label:     cand.Label,
					LatencyMs: latMs,
				},
			})
			mu.Unlock()
		}()
	}

	wg.Wait()
	elapsedMs := time.Since(startAll).Milliseconds()

	if len(hits) == 0 {
		return ProxyDetectResult{
			Found:     false,
			Proxies:   []DetectedProxy{},
			ElapsedMs: elapsedMs,
		}
	}

	// 优先保留候选序（环境变量优先于固定端口），同一来源下按往返延迟升序。
	sort.Slice(hits, func(i, j int) bool {
		iEnv := hits[i].proxy.Source == "env"
		jEnv := hits[j].proxy.Source == "env"
		if iEnv != jEnv {
			return iEnv
		}
		if hits[i].proxy.LatencyMs != hits[j].proxy.LatencyMs {
			return hits[i].proxy.LatencyMs < hits[j].proxy.LatencyMs
		}
		return hits[i].priority < hits[j].priority
	})

	proxies := make([]DetectedProxy, len(hits))
	for i, h := range hits {
		proxies[i] = h.proxy
	}

	return ProxyDetectResult{
		Found:       true,
		Recommended: proxies[0].URL,
		LatencyMs:   proxies[0].LatencyMs,
		Proxies:     proxies,
		ElapsedMs:   elapsedMs,
	}
}

func probeSingleProxy(ctx context.Context, deadline time.Time, cand ProxyCandidate) (int64, bool) {
	u, err := url.Parse(strings.TrimSpace(cand.URL))
	if err != nil || u.Host == "" {
		return 0, false
	}
	host := u.Hostname()
	portStr := u.Port()
	if portStr == "" && cand.Port > 0 {
		portStr = strconv.Itoa(cand.Port)
	}
	if host == "" || portStr == "" {
		return 0, false
	}
	addr := net.JoinHostPort(host, portStr)
	scheme := strings.ToLower(strings.TrimSpace(cand.Scheme))
	if scheme == "" {
		scheme = strings.ToLower(strings.TrimSpace(u.Scheme))
	}

	t0 := time.Now()
	dialer := &net.Dialer{Timeout: time.Until(deadline)}
	if dialer.Timeout <= 0 {
		return 0, false
	}

	var conn net.Conn
	if scheme == "https" {
		tlsDialer := &tls.Dialer{
			NetDialer: dialer,
			Config: &tls.Config{
				ServerName: host,
				MinVersion: tls.VersionTLS12,
			},
		}
		conn, err = tlsDialer.DialContext(ctx, "tcp", addr)
	} else {
		conn, err = dialer.DialContext(ctx, "tcp", addr)
	}
	if err != nil {
		return 0, false
	}
	defer conn.Close()
	_ = conn.SetDeadline(deadline)

	switch scheme {
	case "socks5", "socks5h":
		if !verifySOCKS5Greeting(conn) {
			return 0, false
		}
	case "http", "https":
		if !verifyHTTPProxyGreeting(conn, addr) {
			return 0, false
		}
	default:
		return 0, false
	}

	lat := time.Since(t0).Milliseconds()
	if lat < 0 {
		lat = 0
	}
	return lat, true
}

func verifySOCKS5Greeting(conn net.Conn) bool {
	// 发送 SOCKS5 无认证方法协商帧（VER=5, NMETHODS=1, METHOD=0x00）
	if _, err := conn.Write([]byte{0x05, 0x01, 0x00}); err != nil {
		return false
	}
	var resp [2]byte
	if _, err := io.ReadFull(conn, resp[:]); err != nil {
		return false
	}
	return resp[0] == 0x05 && resp[1] != 0xff
}

func verifyHTTPProxyGreeting(conn net.Conn, hostHdr string) bool {
	reqText := "HEAD / HTTP/1.1\r\nHost: " + hostHdr + "\r\nConnection: close\r\n\r\n"
	if _, err := io.WriteString(conn, reqText); err != nil {
		return false
	}
	br := bufio.NewReaderSize(conn, 64)
	line, err := br.ReadString('\n')
	if err != nil && len(line) == 0 {
		return false
	}
	return strings.HasPrefix(line, "HTTP/")
}
