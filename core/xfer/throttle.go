package xfer

import (
	"context"
	"sync"

	"github.com/lcq3327/rockpan/core/store"
)

const (
	// PrefXferLimits 持久化全局上下行限速配置键（KiB/s 或 B/s JSON 信封）。
	PrefXferLimits = "xfer.limits.v1"
	// PrefXferWifiOnly 持久化「仅 Wi-Fi 自动传输与备份」开关状态键。
	PrefXferWifiOnly = "xfer.wifi_only.v1"
)

// RateLimitConfig 描述全局与单任务上下行限速策略（单位 bytes/sec，0 表示不限速）。
type RateLimitConfig struct {
	GlobalUploadBPS   int64            `json:"global_upload_bps"`
	GlobalDownloadBPS int64            `json:"global_download_bps"`
	TaskLimits        map[string]int64 `json:"task_limits,omitempty"`
}

// NetworkPolicy 描述「仅 Wi-Fi 传输」守卫开关与当前宿主网络状态快照。
type NetworkPolicy struct {
	WifiOnly        bool   `json:"wifi_only"`
	NetworkType     string `json:"network_type"`
	Metered         bool   `json:"metered"`
	PausedByNetwork bool   `json:"paused_by_network"`
}

// ThrottleController 协调全局/单任务令牌桶限速与网络切换自动挂起策略（S7-00 冻结契约，S7-03 完整实现）。
type ThrottleController struct {
	mu          sync.RWMutex
	st          *store.Store
	limits      RateLimitConfig
	netPolicy   NetworkPolicy
	initialized bool
}

// NewThrottleController 创建限速与网络策略控制器。
func NewThrottleController(st *store.Store) *ThrottleController {
	return &ThrottleController{
		st: st,
		limits: RateLimitConfig{
			TaskLimits: make(map[string]int64),
		},
		netPolicy: NetworkPolicy{
			NetworkType: "unknown",
		},
		initialized: true,
	}
}

// GetLimits 返回当前生效的全局与单任务限速快照（深拷贝 map 防并发读写冲突）。
func (c *ThrottleController) GetLimits() RateLimitConfig {
	if c == nil {
		return RateLimitConfig{}
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	cp := make(map[string]int64, len(c.limits.TaskLimits))
	for k, v := range c.limits.TaskLimits {
		cp[k] = v
	}
	return RateLimitConfig{
		GlobalUploadBPS:   c.limits.GlobalUploadBPS,
		GlobalDownloadBPS: c.limits.GlobalDownloadBPS,
		TaskLimits:        cp,
	}
}

// SetGlobalLimits 更新全局上下行速率上限（S7-00 契约占位：规范化负值为 0 并更新内存态；S7-03 接入令牌桶与持久化）。
func (c *ThrottleController) SetGlobalLimits(_ context.Context, upBPS, downBPS int64) error {
	if c == nil {
		return nil
	}
	if upBPS < 0 {
		upBPS = 0
	}
	if downBPS < 0 {
		downBPS = 0
	}
	c.mu.Lock()
	c.limits.GlobalUploadBPS = upBPS
	c.limits.GlobalDownloadBPS = downBPS
	c.mu.Unlock()
	return nil
}

// SetTaskLimit 更新单任务专属速率上限（0 表示撤销单任务限速，回退全局配额）。
func (c *ThrottleController) SetTaskLimit(taskID string, bps int64) error {
	if c == nil || taskID == "" {
		return nil
	}
	if bps < 0 {
		bps = 0
	}
	c.mu.Lock()
	if c.limits.TaskLimits == nil {
		c.limits.TaskLimits = make(map[string]int64)
	}
	if bps == 0 {
		delete(c.limits.TaskLimits, taskID)
	} else {
		c.limits.TaskLimits[taskID] = bps
	}
	c.mu.Unlock()
	return nil
}

// GetNetworkPolicy 返回当前「仅 Wi-Fi」策略与网络状态快照。
func (c *ThrottleController) GetNetworkPolicy() NetworkPolicy {
	if c == nil {
		return NetworkPolicy{NetworkType: "unknown"}
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.netPolicy
}

// SetWifiOnly 切换「仅 Wi-Fi 自动传输与备份」开关（S7-03 接入暂停/恢复与持久化）。
func (c *ThrottleController) SetWifiOnly(_ context.Context, enabled bool) error {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	c.netPolicy.WifiOnly = enabled
	c.mu.Unlock()
	return nil
}

// SetNetworkState 更新当前宿主上报的网络类型与计费标志，返回更新后的策略快照。
func (c *ThrottleController) SetNetworkState(netType string, metered bool) NetworkPolicy {
	if c == nil {
		return NetworkPolicy{NetworkType: netType, Metered: metered}
	}
	c.mu.Lock()
	c.netPolicy.NetworkType = netType
	c.netPolicy.Metered = metered
	snap := c.netPolicy
	c.mu.Unlock()
	return snap
}

// IsNetworkBlocked 判定当前网络策略是否应阻断自动传输/备份（S7-00 契约桩恒返回 false，待 S7-03 激活）。
func (c *ThrottleController) IsNetworkBlocked() bool {
	return false
}

// GetRateLimits 返回传输引擎当前的全局与单任务限速配置。
func (e *Engine) GetRateLimits() RateLimitConfig {
	return e.throttle.GetLimits()
}

// SetGlobalRateLimits 热更新全局上下行限速配额。
func (e *Engine) SetGlobalRateLimits(ctx context.Context, upBPS, downBPS int64) error {
	return e.throttle.SetGlobalLimits(ctx, upBPS, downBPS)
}

// SetTaskRateLimit 热更新指定传输任务的限速配额。
func (e *Engine) SetTaskRateLimit(taskID string, bps int64) error {
	return e.throttle.SetTaskLimit(taskID, bps)
}

// GetNetworkPolicy 返回当前引擎绑定的仅 Wi-Fi 网络策略快照。
func (e *Engine) GetNetworkPolicy() NetworkPolicy {
	return e.throttle.GetNetworkPolicy()
}

// SetWifiOnly 设置是否启用仅 Wi-Fi 自动传输与备份。
func (e *Engine) SetWifiOnly(ctx context.Context, enabled bool) error {
	return e.throttle.SetWifiOnly(ctx, enabled)
}

// SetNetworkState 接收宿主上报的网络类型切换事件并联动挂起/恢复策略。
func (e *Engine) SetNetworkState(netType string, metered bool) NetworkPolicy {
	return e.throttle.SetNetworkState(netType, metered)
}

// IsWifiOnlyBlocked 返回当前网络环境是否被仅 Wi-Fi 策略阻断。
func (e *Engine) IsWifiOnlyBlocked() bool {
	return e.throttle.IsNetworkBlocked()
}
