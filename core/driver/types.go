// Package driver 封装上游 OpenList 驱动的隔离适配、账号级代理路由、凭据自动加密写回与错误归类。
package driver

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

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
