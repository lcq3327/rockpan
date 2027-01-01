// Package driver 封装上游 OpenList 驱动的隔离适配、账号级代理路由、凭据自动加密写回与错误归类。
package driver

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/guard"
	"github.com/lcq3327/rockpan/core/store"
)

// LinkPolicy 定义直链可否由网关直接签发 302 或必须本机中继。
type LinkPolicy string

const (
	LinkAuto        LinkPolicy = "auto"
	LinkPreferProxy LinkPolicy = "prefer_proxy"
	LinkMustProxy   LinkPolicy = "must_proxy"
)

// Entry 表示统一的文件或目录元数据。
type Entry struct {
	ID      string
	Path    string
	Name    string
	Size    int64
	ModTime time.Time
	IsDir   bool
	// Hash 为网盘原生内容摘要（如 "sha256:..." / "sha1:..." / "md5:..."），供 WebDAV ETag 优先使用。
	Hash string
	// ThumbURL 为上游网盘返回的可选缩略图地址（仅限非加密路径按需代理使用，严禁写入日志或持久化）。
	ThumbURL string
}

// ResolvedLink 表示驱动解析出的下载源信息，既支持带自定义 Header 的 URL 也支持流式 RangeReader。
type ResolvedLink struct {
	URL           string
	Header        http.Header
	Policy        LinkPolicy
	ContentLength int64
	OpenRange     func(ctx context.Context, start, length int64) (io.ReadCloser, error)
}

// QuotaInfo 表示网盘空间容量（单位字节）。
type QuotaInfo struct {
	Total int64
	Used  int64
}

// FSDriver 是提供给 core/vfs 与 cmd/rockpan-cli 调用的统一受控文件系统驱动接口。
// 所有方法均已经过 core/guard 包装（超时、熔断、限速、panic 隔离与错误分类）。
type FSDriver interface {
	AccountID() string
	DriverName() string
	List(ctx context.Context, dirPath string) ([]Entry, error)
	Stat(ctx context.Context, relPath string) (Entry, error)
	ResolveLink(ctx context.Context, relPath string, clientHeader http.Header) (*ResolvedLink, error)
	MakeDir(ctx context.Context, parentPath, name string) error
	Rename(ctx context.Context, relPath, newName string) error
	Move(ctx context.Context, srcPath, dstDirPath string) error
	Remove(ctx context.Context, relPath string) error
	Put(ctx context.Context, dstDirPath, name string, r io.Reader, size int64, modTime time.Time) error
	Quota(ctx context.Context) (QuotaInfo, error)
	Close(ctx context.Context) error
}

// VideoStreamVariant 描述单个云端视频转码/HLS 清晰度变体，支持预取或延迟拉取 M3U8 播放列表。
type VideoStreamVariant struct {
	Quality   string
	Label     string
	Format    string // "hls" | "mp4"
	URL       string
	Header    http.Header
	Playlist  string
	BaseURL   string
	LazyFetch func(ctx context.Context) (playlist string, baseURL string, hdr http.Header, err error)
}

// VideoStreamProvider 为支持云端 HLS/多清晰度视频转码流的驱动可选扩展接口。
type VideoStreamProvider interface {
	ListVideoStreams(ctx context.Context, relPath string) ([]VideoStreamVariant, error)
}

// VideoStreamSupportReporter 允许驱动零网络成本声明自身是否具备云端转码流能力。
type VideoStreamSupportReporter interface {
	SupportsVideoStreams() bool
}

// HLSFetchPolicy 控制 HLS 播放列表及前置元数据拉取时的 SSRF 防护策略，并可回传重定向前的原始可信基址。
type HLSFetchPolicy struct {
	// Active 区分显式激活的 HLS 拉取链路与常规非 HLS 调用，避免影响普通网盘浏览请求。
	Active        bool
	AllowLoopback bool
	// OnInitialURL 在发出首个网络请求前记录原始目标地址，防止 302 重定向污染 trustBaseURL。
	OnInitialURL func(rawURL string)
	// LookupIP 可选自定义域名解析器（默认走 net.DefaultResolver，便于离线单测验证拨号阶段 DNS 拦截）。
	LookupIP func(ctx context.Context, host string) ([]net.IP, error)
}

type hlsFetchPolicyCtxKey struct{}

// WithHLSFetchPolicy 将 HLS 拉取 SSRF 策略与原始基址回调注入上下文，并标记策略已激活。
func WithHLSFetchPolicy(ctx context.Context, policy HLSFetchPolicy) context.Context {
	policy.Active = true
	return context.WithValue(ctx, hlsFetchPolicyCtxKey{}, policy)
}

// HLSFetchPolicyFromContext 从上下文读取 HLS 拉取策略（默认严格拦截回环与内网地址）。
func HLSFetchPolicyFromContext(ctx context.Context) HLSFetchPolicy {
	if ctx == nil {
		return HLSFetchPolicy{}
	}
	p, _ := ctx.Value(hlsFetchPolicyCtxKey{}).(HLSFetchPolicy)
	return p
}

var hlsSafePlaybackHeaders = map[string]struct{}{
	"User-Agent":        {},
	"Accept":            {},
	"Accept-Encoding":   {},
	"Accept-Language":   {},
	"Range":             {},
	"If-Range":          {},
	"If-None-Match":     {},
	"If-Modified-Since": {},
}

// IsBlockedHLSIP 判断目标 IP 是否属于禁止 HLS 代理访问的回环、私网、链路本地、云元数据或 CGNAT 网段。
func IsBlockedHLSIP(ip net.IP, allowLoopback bool) bool {
	if ip == nil {
		return true
	}
	if ip4 := ip.To4(); ip4 != nil {
		ip = ip4
	}
	if ip.IsUnspecified() || ip.IsMulticast() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsPrivate() {
		return true
	}
	if ip.IsLoopback() && !allowLoopback {
		return true
	}
	if ip4 := ip.To4(); ip4 != nil && ip4[0] == 100 && ip4[1] >= 64 && ip4[1] <= 127 {
		return true
	}
	return false
}

// ValidateHLSUpstreamURL 校验 HLS 播放列表及分片上游地址安全性，在发包前拦截非 HTTP(S)、本机保留域名与私网/回环 IP。
func ValidateHLSUpstreamURL(u *url.URL, allowLoopback bool) error {
	if u == nil || strings.TrimSpace(u.Host) == "" {
		return errs.WrapWithDetail(errs.ErrOutboundBlocked, "gw", "hls_ssrf", "invalid_url", "HLS 上游地址非法", nil)
	}
	scheme := strings.ToLower(strings.TrimSpace(u.Scheme))
	if scheme != "http" && scheme != "https" {
		return errs.WrapWithDetail(errs.ErrOutboundBlocked, "gw", "hls_ssrf", "bad_scheme", "HLS 仅允许 HTTP/HTTPS 协议", nil)
	}
	host := strings.ToLower(strings.TrimSpace(u.Hostname()))
	if host == "" {
		return errs.WrapWithDetail(errs.ErrOutboundBlocked, "gw", "hls_ssrf", "empty_host", "HLS 上游主机名为空", nil)
	}
	if !allowLoopback {
		if host == "localhost" || strings.HasSuffix(host, ".localhost") || strings.HasSuffix(host, ".local") || strings.HasSuffix(host, ".internal") {
			return errs.WrapWithDetail(errs.ErrOutboundBlocked, "gw", "hls_ssrf", "local_host", "禁止 HLS 代理访问本机或内网保留域名", nil)
		}
	}
	if ip := net.ParseIP(host); ip != nil && IsBlockedHLSIP(ip, allowLoopback) {
		return errs.WrapWithDetail(errs.ErrOutboundBlocked, "gw", "hls_ssrf", "blocked_ip", "禁止 HLS 代理访问回环、私网、链路本地或云元数据 IP", nil)
	}
	return nil
}

// NewHLSSSRFDialContext 构造带 DNS 解析后 IP 校验的拨号器，防止域名解析或 DNS 重绑定命中内网/回环/元数据地址。
func NewHLSSSRFDialContext(allowLoopback bool, baseDial func(ctx context.Context, network, addr string) (net.Conn, error)) func(ctx context.Context, network, addr string) (net.Conn, error) {
	if baseDial == nil {
		baseDial = (&net.Dialer{Timeout: 15 * time.Second, KeepAlive: 30 * time.Second}).DialContext
	}
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(addr)
		if err != nil {
			return nil, err
		}
		cleanHost := strings.ToLower(strings.Trim(strings.TrimSpace(host), "[]"))
		if !allowLoopback {
			if cleanHost == "localhost" || strings.HasSuffix(cleanHost, ".localhost") || strings.HasSuffix(cleanHost, ".local") || strings.HasSuffix(cleanHost, ".internal") {
				return nil, errs.WrapWithDetail(errs.ErrOutboundBlocked, "gw", "hls_ssrf", "local_host", "禁止 HLS 代理拨号本机或内网保留域名", nil)
			}
		}
		var ips []net.IP
		if parsed := net.ParseIP(cleanHost); parsed != nil {
			ips = []net.IP{parsed}
		} else {
			lookupIP := HLSFetchPolicyFromContext(ctx).LookupIP
			var (
				resolved []net.IP
				rErr     error
			)
			if lookupIP != nil {
				resolved, rErr = lookupIP(ctx, cleanHost)
			} else {
				resolved, rErr = net.DefaultResolver.LookupIP(ctx, "ip", cleanHost)
			}
			if rErr != nil {
				return nil, rErr
			}
			ips = resolved
		}
		for _, ip := range ips {
			if IsBlockedHLSIP(ip, allowLoopback) {
				return nil, errs.WrapWithDetail(errs.ErrOutboundBlocked, "gw", "hls_ssrf", "blocked_ip", "禁止 HLS 代理连接回环、私网、链路本地或云元数据 IP", nil)
			}
		}
		var lastErr error
		for _, ip := range ips {
			conn, dErr := baseDial(ctx, network, net.JoinHostPort(ip.String(), port))
			if dErr == nil {
				return conn, nil
			}
			lastErr = dErr
		}
		if lastErr == nil {
			lastErr = errors.New("未解析到可用目标 IP")
		}
		return nil, lastErr
	}
}

func effectiveHLSURLPort(u *url.URL) string {
	if p := u.Port(); p != "" {
		return p
	}
	if strings.EqualFold(u.Scheme, "https") {
		return "443"
	}
	return "80"
}

func isSameOriginHLSURL(a, b *url.URL) bool {
	if a == nil || b == nil {
		return false
	}
	return strings.EqualFold(a.Scheme, b.Scheme) &&
		strings.EqualFold(a.Hostname(), b.Hostname()) &&
		effectiveHLSURLPort(a) == effectiveHLSURLPort(b)
}

func isTrustedHLSTarget(trustBaseURL, targetURL string, allowedDomains []string) bool {
	targetU, err := url.Parse(strings.TrimSpace(targetURL))
	if err != nil || targetU.Hostname() == "" {
		return false
	}
	var baseU *url.URL
	if strings.TrimSpace(trustBaseURL) != "" {
		baseU, _ = url.Parse(strings.TrimSpace(trustBaseURL))
	}
	if baseU != nil && isSameOriginHLSURL(baseU, targetU) {
		return true
	}
	if matchesDomainSuffix(strings.ToLower(strings.TrimSpace(targetU.Hostname())), allowedDomains) {
		// 禁止 HTTPS 可信基址向明文 HTTP 允许域降级透传敏感头。
		if baseU == nil || !strings.EqualFold(baseU.Scheme, "https") || strings.EqualFold(targetU.Scheme, "https") {
			return true
		}
	}
	return false
}

// FilterHLSHeader 按原始可信基址过滤 HLS 请求头：非可信目标仅保留播放必需安全头，剥离 Referer 及所有凭据/非白名单头。
func FilterHLSHeader(trustBaseURL, targetURL string, hdr http.Header, allowedDomains []string) http.Header {
	if len(hdr) == 0 {
		return nil
	}
	if isTrustedHLSTarget(trustBaseURL, targetURL, allowedDomains) {
		return hdr.Clone()
	}
	out := make(http.Header)
	for k, vals := range hdr {
		canon := http.CanonicalHeaderKey(k)
		if _, safe := hlsSafePlaybackHeaders[canon]; !safe {
			continue
		}
		cp := make([]string, len(vals))
		copy(cp, vals)
		out[canon] = cp
	}
	return out
}

func checkHLSRedirect(req *http.Request, via []*http.Request, trustBaseURL string, initialHdr http.Header, allowLoopback bool, allowedDomains []string) error {
	if len(via) >= 10 {
		return errors.New("HLS 上游重定向次数过多")
	}
	if err := ValidateHLSUpstreamURL(req.URL, allowLoopback); err != nil {
		return err
	}
	effectiveTrust := strings.TrimSpace(trustBaseURL)
	if effectiveTrust == "" && len(via) > 0 && via[0].URL != nil {
		effectiveTrust = via[0].URL.String()
	}
	baseHdr := initialHdr
	if len(baseHdr) == 0 && len(via) > 0 {
		baseHdr = via[0].Header
	}
	// 发生 HTTPS -> HTTP 降级时一律按非可信目标剥离凭据与 Referer，避免经中间跳降级外泄。
	downgraded := len(via) > 0 && via[len(via)-1].URL != nil &&
		strings.EqualFold(via[len(via)-1].URL.Scheme, "https") &&
		strings.EqualFold(req.URL.Scheme, "http")
	var filtered http.Header
	if downgraded {
		filtered = FilterHLSHeader("", req.URL.String(), baseHdr, nil)
	} else {
		filtered = FilterHLSHeader(effectiveTrust, req.URL.String(), baseHdr, allowedDomains)
	}
	if filtered == nil {
		filtered = make(http.Header)
	}
	if len(via) > 0 {
		if rng := via[0].Header.Get("Range"); rng != "" && filtered.Get("Range") == "" {
			filtered.Set("Range", rng)
		}
	}
	req.Header = filtered
	return nil
}

// CheckHLSRedirectIfActive 供共享 HTTP/Resty 客户端注入重定向策略：
// 未激活 HLSFetchPolicy 时保持标准 Go 10 跳默认语义；激活时执行 HLS SSRF 与跨第三方去 Referer/凭据守卫。
func CheckHLSRedirectIfActive(req *http.Request, via []*http.Request) error {
	policy := HLSFetchPolicyFromContext(req.Context())
	if !policy.Active {
		if len(via) >= 10 {
			return errors.New("stopped after 10 redirects")
		}
		return nil
	}
	var allowedDomains []string
	if route, ok := routeFromContext(req.Context()); ok {
		switch route.DriverName {
		case "BaiduNetdisk":
			allowedDomains = []string{".baidu.com", ".baidupcs.com"}
		}
	}
	return checkHLSRedirect(req, via, "", nil, policy.AllowLoopback, allowedDomains)
}

// NewHLSRedirectClient 构造专用 HLS 重定向客户端：每跳执行 SSRF 校验，并按原始 trustBaseURL 过滤敏感头与 Referer、禁止 HTTPS 降级携带凭据。
func NewHLSRedirectClient(base *http.Client, trustBaseURL string, initialHdr http.Header, allowLoopback bool, allowedDomains ...string) *http.Client {
	var cli http.Client
	if base != nil {
		cli = *base
	}
	cli.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		return checkHLSRedirect(req, via, trustBaseURL, initialHdr, allowLoopback, allowedDomains)
	}
	return &cli
}

type hlsSSRFTransport struct {
	base          http.RoundTripper
	allowLoopback bool
}

func (t *hlsSSRFTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if err := ValidateHLSUpstreamURL(req.URL, t.allowLoopback); err != nil {
		return nil, err
	}
	if pt, ok := t.base.(*PolicyTransport); ok {
		return pt.RoundTripHLS(req, t.allowLoopback)
	}
	return t.base.RoundTrip(req)
}

// NewHLSGuardedClient 为驱动内 HLS 播放列表拉取构造带 URL/拨号/重定向三层 SSRF 守卫的客户端，同时兼容账号级代理路由。
func NewHLSGuardedClient(ctx context.Context, base *http.Client, allowedDomains ...string) *http.Client {
	policy := HLSFetchPolicyFromContext(ctx)
	var cli http.Client
	if base != nil {
		cli = *base
	}
	var rt http.RoundTripper
	switch tr := cli.Transport.(type) {
	case *PolicyTransport:
		rt = tr
	case *http.Transport:
		cloned := tr.Clone()
		cloned.DisableKeepAlives = true
		cloned.DialContext = NewHLSSSRFDialContext(policy.AllowLoopback, tr.DialContext)
		rt = cloned
	case nil:
		rt = &http.Transport{
			Proxy:             nil,
			DisableKeepAlives: true,
			DialContext:       NewHLSSSRFDialContext(policy.AllowLoopback, nil),
		}
	default:
		rt = tr
	}
	cli.Transport = &hlsSSRFTransport{
		base:          rt,
		allowLoopback: policy.AllowLoopback,
	}
	return NewHLSRedirectClient(&cli, "", nil, policy.AllowLoopback, allowedDomains...)
}

// NewRedirectHeaderPreservingClient 构造在跨域名 302 重定向时保留关键流媒体请求头的 HTTP 客户端副本。
// 始终保留 User-Agent/Referer/Range/Accept-Encoding/Accept；Authorization 仅限同源、同主域或回环保留；
// Cookie 仅限同源、同主域、回环或显式允许的 cookieDomains 后缀保留。
func NewRedirectHeaderPreservingClient(base *http.Client, cookieDomains ...string) *http.Client {
	var cli http.Client
	if base != nil {
		cli = *base
	}
	origCheck := cli.CheckRedirect
	cli.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= 10 {
			return errors.New("stopped after 10 redirects")
		}
		if origCheck != nil {
			if err := origCheck(req, via); err != nil {
				return err
			}
		}
		if len(via) == 0 {
			return nil
		}
		initial := via[0]
		for _, hdrName := range []string{"User-Agent", "Referer", "Range", "Accept-Encoding", "Accept"} {
			if req.Header.Get(hdrName) == "" {
				if val := initial.Header.Get(hdrName); val != "" {
					req.Header.Set(hdrName, val)
				}
			}
		}
		reqHost := strings.ToLower(req.URL.Hostname())
		initHost := strings.ToLower(initial.URL.Hostname())
		sameOrParent := sameHostOrParentDomain(reqHost, initHost)
		if req.Header.Get("Authorization") == "" && sameOrParent {
			if val := initial.Header.Get("Authorization"); val != "" {
				req.Header.Set("Authorization", val)
			}
		}
		if req.Header.Get("Cookie") == "" && (sameOrParent || matchesDomainSuffix(reqHost, cookieDomains)) {
			if val := initial.Header.Get("Cookie"); val != "" {
				req.Header.Set("Cookie", val)
			}
		}
		return nil
	}
	return &cli
}

func sameHostOrParentDomain(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	if a == b {
		return true
	}
	if isLoopbackHostName(a) && isLoopbackHostName(b) {
		return true
	}
	if net.ParseIP(a) != nil || net.ParseIP(b) != nil {
		return false
	}
	ap := strings.Split(a, ".")
	bp := strings.Split(b, ".")
	if len(ap) < 2 || len(bp) < 2 {
		return false
	}
	return ap[len(ap)-1] == bp[len(bp)-1] && ap[len(ap)-2] == bp[len(bp)-2]
}

func isLoopbackHostName(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func matchesDomainSuffix(host string, domains []string) bool {
	if host == "" {
		return false
	}
	for _, raw := range domains {
		bare := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(raw)), ".")
		if bare == "" {
			continue
		}
		if host == bare || strings.HasSuffix(host, "."+bare) {
			return true
		}
	}
	return false
}

// Searcher 为支持云盘原生关键词检索的驱动可选扩展接口（S7-04 跨盘聚合搜索优先调用；未实现时自动降级本地索引/缓存）。
type Searcher interface {
	Search(ctx context.Context, dirPath, keyword string, limit int) ([]Entry, error)
}

// Copier 为支持网盘服务端原生同盘复制的驱动可选扩展接口（S8-01 接入 rockpanfacade.Copy；未实现时由 VFS 自动回退流式/递归复制）。
type Copier interface {
	Copy(ctx context.Context, srcPath, dstDirPath string) error
}

// TrashEntry 描述云盘原生回收站中的单个已删除条目（P5-07 轨道 B 适配用）。
type TrashEntry struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	OrigPath  string    `json:"orig_path"`
	Size      int64     `json:"size"`
	IsDir     bool      `json:"is_dir"`
	DeletedAt time.Time `json:"deleted_at"`
	ExpiresAt time.Time `json:"expires_at"`
}

// TrashBin 为支持云端原生回收站查询、恢复与彻底清理的可选驱动接口。
type TrashBin interface {
	ListTrash(ctx context.Context) ([]TrashEntry, error)
	RestoreTrash(ctx context.Context, trashID string) error
	PurgeTrash(ctx context.Context, trashID string) error
}

// OfflineJob 描述云盘原生离线下载任务的远端状态快照（P5-08 统一离线中心适配用）。
type OfflineJob struct {
	RemoteID    string    `json:"remote_id"`
	Name        string    `json:"name"`
	SourceURL   string    `json:"source_url"`
	Status      string    `json:"status"`
	ProgressPct int       `json:"progress_pct"`
	TotalBytes  int64     `json:"total_bytes"`
	ErrMsg      string    `json:"err_msg"`
	CreatedAt   time.Time `json:"created_at"`
}

// OfflineDownloader 为支持原生云端离线下载的可选驱动接口（如 PikPak；未实现时由上层诚实回退本地中继）。
type OfflineDownloader interface {
	SubmitOfflineTask(ctx context.Context, parentDir, rawURL, name string) (OfflineJob, error)
	ListOfflineTasks(ctx context.Context, cursor string) ([]OfflineJob, error)
	CancelOfflineTask(ctx context.Context, remoteTaskID string) error
}

// PathCacheInvalidator 为内部缓存了远端目录对象节点的驱动提供按路径前缀强制穿透缓存的能力。
type PathCacheInvalidator interface {
	InvalidatePathCache(relPath string)
}

// RouteUpdater 允许自定义原生驱动在运行时热更新账号代理路由，无需重建驱动实例。
type RouteUpdater interface {
	UpdateAccountRoute(route AccountRoute)
}

// CustomDriverDeps 为原生自研驱动实例（如百度免密扫码网页会话驱动）提供安全隔离依赖。
type CustomDriverDeps struct {
	Account               store.Account
	SanitizedAdditionJSON string
	HTTPClient            *http.Client
	Route                 AccountRoute
	Runner                *guard.Runner
	IdleTimeout           time.Duration
}

// AdapterSpec 定义单个上游网盘驱动在 RockPan 中的合规清洗、直链策略与错误映射规则。
type AdapterSpec struct {
	// DriverName 对应上游 Config.Name（如 "139Yun"、"WoPan"、"189CloudPC"、"BaiduNetdisk"、"GoogleDrive"）。
	DriverName string
	// DefaultLinkPolicy 指定该盘默认的 302/中继策略。
	DefaultLinkPolicy LinkPolicy
	// FallbackDomains 指定无 ctx 请求（如 GoogleDrive 后台刷新）匹配代理时的域名后缀列表。
	FallbackDomains []string
	// SanitizeAddition 在传给上游前清洗配置 JSON（例如强制禁用在线 API、锁死百度 DownloadAPI="official"）。
	SanitizeAddition func(rawJSON string, allowOnlineAPI bool) (string, error)
	// InstantiateCustom 可选：为特定认证模式（如百度网页扫码会话）构造自研受控 FSDriver。
	// 返回 (drv, true, nil) 时绕过上游 rockpanfacade，直接使用自研驱动。
	InstantiateCustom func(ctx context.Context, deps CustomDriverDeps) (FSDriver, bool, error)
	// MapError 将上游驱动抛出的原始错误归类为 core/errs 标准错误（即 AGENTS.md §4 的 toRockErr）。
	MapError func(op string, err error) error
}

var (
	adapterMu sync.RWMutex
	adapters  = make(map[string]AdapterSpec)
)

// RegisterAdapter 注册一个具体网盘的适配规范。
func RegisterAdapter(spec AdapterSpec) {
	if spec.DriverName == "" {
		panic("driver: AdapterSpec.DriverName 不能为空")
	}
	adapterMu.Lock()
	adapters[spec.DriverName] = spec
	adapterMu.Unlock()
}

// LookupAdapter 查询指定驱动注册名的适配规范。
func LookupAdapter(driverName string) (AdapterSpec, bool) {
	adapterMu.RLock()
	spec, ok := adapters[driverName]
	adapterMu.RUnlock()
	return spec, ok
}
