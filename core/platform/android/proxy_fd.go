package android

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/vfs"
)

const (
	// ProxyFDBlockSize 为 Android ProxyFD 分块 Range 缓存固定块大小（2 MiB）。
	ProxyFDBlockSize = 2 * 1024 * 1024
	// ProxyFDCacheCapBytes 为 Android ProxyFD 全局 LRU 缓存容量上限（32 MiB）。
	ProxyFDCacheCapBytes = 32 * 1024 * 1024
	// ProxyFDAuthHeader 为本机回环 ProxyFD 二进制端点请求头名。
	ProxyFDAuthHeader = "X-RockPan-Proxy-Auth"
)

// ProxyFDConfig 配置 Android ProxyFD 分块 LRU Range 缓存参数（S7-01 实现）。
type ProxyFDConfig struct {
	BlockSize     int64
	CacheCapBytes int64
	ListenAddr    string
	IdleTimeout   time.Duration
}

// ProxyOpenResult 返回供 Android StorageManager.openProxyFileDescriptor 使用的会话元数据与回环 Range 端点。
type ProxyOpenResult struct {
	HandleID   string `json:"hid"`
	DocID      string `json:"id"`
	Name       string `json:"n"`
	MIME       string `json:"m"`
	Size       int64  `json:"sz"`
	MTimeMs    int64  `json:"mt"`
	BlockSize  int64  `json:"bs"`
	ReadURL    string `json:"read_url"`
	AuthHeader string `json:"auth_hdr"`
	AuthCode   string `json:"auth_tok"`
}

// ProxyStats 描述当前 ProxyFD LRU 缓存占用、活跃句柄数及命中统计。
type ProxyStats struct {
	BlockSize     int64  `json:"block_size"`
	CacheCapBytes int64  `json:"cache_cap_bytes"`
	UsedBytes     int64  `json:"used_bytes"`
	ActiveHandles int    `json:"active_handles"`
	Hits          uint64 `json:"hits"`
	Misses        uint64 `json:"misses"`
	Evictions     uint64 `json:"evictions"`
}

// ProxyFDManager 管理只读 ProxyFD 会话与 2 MiB 分块 / 32 MiB LRU Range 缓存（S7-00 冻结契约，S7-01 填充实现）。
type ProxyFDManager struct {
	mu  sync.RWMutex
	vfs *vfs.VFS
	cfg ProxyFDConfig
}

// NewProxyFDManager 初始化只读 ProxyFD 缓存管理器配置边界。
func NewProxyFDManager(vfsInst *vfs.VFS, cfg ProxyFDConfig) *ProxyFDManager {
	if cfg.BlockSize <= 0 {
		cfg.BlockSize = ProxyFDBlockSize
	}
	if cfg.CacheCapBytes <= 0 {
		cfg.CacheCapBytes = ProxyFDCacheCapBytes
	}
	if strings.TrimSpace(cfg.ListenAddr) == "" {
		cfg.ListenAddr = "127.0.0.1:0"
	}
	if cfg.IdleTimeout <= 0 {
		cfg.IdleTimeout = streamIdleMax
	}
	return &ProxyFDManager{
		vfs: vfsInst,
		cfg: cfg,
	}
}

// Open 为指定 VFS 文档分配只读 ProxyFD 会话与本机 Range 读取端点（S7-00 契约桩返回 ErrNotSupported，S7-01 实现）。
func (m *ProxyFDManager) Open(_ context.Context, _ string) (ProxyOpenResult, error) {
	return ProxyOpenResult{}, errs.WrapWithDetail(
		errs.ErrNotSupported,
		"android",
		"proxy_open",
		"proxy_fd_pending",
		"ProxyFD 分块 LRU 随机读引擎将在 S7-01 接入",
		nil,
	)
}

// Release 释放指定 ProxyFD 句柄引用计数。
func (m *ProxyFDManager) Release(_ string) error {
	return nil
}

// Stats 返回当前 ProxyFD LRU 缓存容量与活跃句柄统计快照。
func (m *ProxyFDManager) Stats() ProxyStats {
	if m == nil {
		return ProxyStats{
			BlockSize:     ProxyFDBlockSize,
			CacheCapBytes: ProxyFDCacheCapBytes,
		}
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	return ProxyStats{
		BlockSize:     m.cfg.BlockSize,
		CacheCapBytes: m.cfg.CacheCapBytes,
	}
}

// Close 优雅停止内部回环 ProxyFD HTTP 服务并释放缓存。
func (m *ProxyFDManager) Close() error {
	return nil
}

func handleProxyOpenBridge(pm *ProxyFDManager, req BridgeRequest) string {
	if pm == nil {
		return marshalErr(errs.WrapWithDetail(errs.ErrNotSupported, "android", "proxy_open", "proxy_fd_uninit", "ProxyFD 管理器尚未初始化", nil))
	}
	ctx, cancel := context.WithTimeout(context.Background(), metaOpTimeout)
	defer cancel()
	res, err := pm.Open(ctx, req.DocID)
	if err != nil {
		return marshalErr(err)
	}
	return marshalOK(res)
}

func handleProxyReleaseBridge(pm *ProxyFDManager, req BridgeRequest) string {
	if pm == nil {
		return marshalOK(map[string]any{"released": false})
	}
	if err := pm.Release(req.HandleID); err != nil {
		return marshalErr(err)
	}
	return marshalOK(map[string]any{"released": true, "hid": req.HandleID})
}

func handleProxyStatsBridge(pm *ProxyFDManager) string {
	return marshalOK(pm.Stats())
}
