package xfer

import (
	"context"
	"encoding/json"
	"io"
	"strings"
	"sync"
	"time"

	"github.com/lcq3327/rockpan/core/store"
	"golang.org/x/time/rate"
)

const (
	// PrefXferLimits 持久化全局上下行限速配置键（bytes/sec JSON 信封）。
	PrefXferLimits = "xfer.limits.v1"
	// PrefXferWifiOnly 持久化「仅 Wi-Fi 自动传输与备份」开关状态键。
	PrefXferWifiOnly = "xfer.wifi_only.v1"

	// DirectionUpload 与 DirectionDownload 标识令牌桶方向。
	DirectionUpload   = "upload"
	DirectionDownload = "download"

	minThrottleBurst = 4 * 1024
	maxThrottleBurst = 128 * 1024

	// DefaultMediaYieldBPS 为观影播放期间后台传输自动让渡的默认上限（2 MiB/s）。
	DefaultMediaYieldBPS int64 = 2 * 1024 * 1024
	minMediaYieldBPS     int64 = 256 * 1024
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

type persistedLimitsPayload struct {
	GlobalUploadBPS   int64 `json:"global_upload_bps"`
	GlobalDownloadBPS int64 `json:"global_download_bps"`
}

// NormalizeNetworkType 将各端宿主上报的网络类型名称归一为标准枚举（wifi / cellular / ethernet / none / unknown）。
func NormalizeNetworkType(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "wifi", "wi-fi", "wlan":
		return "wifi"
	case "cellular", "mobile", "3g", "4g", "5g", "lte", "wwan":
		return "cellular"
	case "ethernet", "eth":
		return "ethernet"
	case "none", "offline":
		return "none"
	default:
		return "unknown"
	}
}

func calcThrottleBurst(bps int64) int {
	if bps <= 0 {
		return 0
	}
	// 以 ~62.5ms 突发窗口对齐常见缓冲尺寸，兼顾热调响应延迟与 < 15% 速率精度。
	b := int(bps / 16)
	if bps >= minThrottleBurst {
		if b < minThrottleBurst {
			b = minThrottleBurst
		}
		if b > maxThrottleBurst {
			b = maxThrottleBurst
		}
		return b
	}
	b = int(bps / 4)
	if b < 1 {
		b = 1
	}
	return b
}

func newRateLimiter(bps int64) *rate.Limiter {
	if bps <= 0 {
		return nil
	}
	return rate.NewLimiter(rate.Limit(bps), calcThrottleBurst(bps))
}

func isNetworkBlockedState(wifiOnly bool, netType string, metered bool) bool {
	if !wifiOnly {
		return false
	}
	if metered {
		return true
	}
	switch netType {
	case "cellular", "none":
		return true
	default:
		return false
	}
}

// ThrottleController 协调全局/单任务令牌桶限速与网络切换自动挂起策略。
type ThrottleController struct {
	mu                sync.RWMutex
	st                *store.Store
	limits            RateLimitConfig
	globalUp          *rate.Limiter
	globalDown        *rate.Limiter
	taskLimiters      map[string]*rate.Limiter
	mediaYieldEnabled bool
	mediaYieldBPS     int64
	mediaYieldLim     *rate.Limiter
	mediaActiveFn     func() bool
	netPolicy         NetworkPolicy
	onBlock           func()
	onUnblock         func()
	initialized       bool
}

// NewThrottleController 创建限速与网络策略控制器，并在存在持久化存储时恢复上次设置。
func NewThrottleController(st *store.Store) *ThrottleController {
	c := &ThrottleController{
		st: st,
		limits: RateLimitConfig{
			TaskLimits: make(map[string]int64),
		},
		taskLimiters:      make(map[string]*rate.Limiter),
		mediaYieldEnabled: true,
		mediaYieldBPS:     DefaultMediaYieldBPS,
		mediaYieldLim:     newRateLimiter(DefaultMediaYieldBPS),
		netPolicy: NetworkPolicy{
			NetworkType: "unknown",
		},
		initialized: true,
	}
	if st != nil {
		ctx, cancel := context.WithTimeout(context.TODO(), 2*time.Second)
		c.LoadPersisted(ctx)
		cancel()
	}
	return c
}

// SetNetworkHooks 注册网络进入阻塞态（挂起）与解除阻塞态（恢复）时由引擎执行的回调。
func (c *ThrottleController) SetNetworkHooks(onBlock, onUnblock func()) {
	if c == nil {
		return
	}
	c.mu.Lock()
	c.onBlock = onBlock
	c.onUnblock = onUnblock
	c.mu.Unlock()
}

// LoadPersisted 从 SQLite prefs 恢复全局限速与「仅 Wi-Fi」开关配置。
func (c *ThrottleController) LoadPersisted(ctx context.Context) {
	if c == nil || c.st == nil {
		return
	}
	if ctx == nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(context.TODO(), 2*time.Second)
		defer cancel()
	}

	var loadedLimits *persistedLimitsPayload
	if rawLimits, err := c.st.GetPref(ctx, PrefXferLimits); err == nil && strings.TrimSpace(rawLimits) != "" {
		var p persistedLimitsPayload
		if json.Unmarshal([]byte(rawLimits), &p) == nil {
			if p.GlobalUploadBPS < 0 {
				p.GlobalUploadBPS = 0
			}
			if p.GlobalDownloadBPS < 0 {
				p.GlobalDownloadBPS = 0
			}
			loadedLimits = &p
		}
	}

	var loadedWifi *bool
	if rawWifi, err := c.st.GetPref(ctx, PrefXferWifiOnly); err == nil {
		trimmed := strings.TrimSpace(rawWifi)
		enabled := trimmed == "1" || strings.EqualFold(trimmed, "true")
		loadedWifi = &enabled
	}

	var hook func()
	c.mu.Lock()
	if loadedLimits != nil {
		if c.limits.GlobalUploadBPS != loadedLimits.GlobalUploadBPS {
			c.limits.GlobalUploadBPS = loadedLimits.GlobalUploadBPS
			c.globalUp = newRateLimiter(loadedLimits.GlobalUploadBPS)
		}
		if c.limits.GlobalDownloadBPS != loadedLimits.GlobalDownloadBPS {
			c.limits.GlobalDownloadBPS = loadedLimits.GlobalDownloadBPS
			c.globalDown = newRateLimiter(loadedLimits.GlobalDownloadBPS)
		}
	}
	if loadedWifi != nil {
		wasBlocked := isNetworkBlockedState(c.netPolicy.WifiOnly, c.netPolicy.NetworkType, c.netPolicy.Metered)
		c.netPolicy.WifiOnly = *loadedWifi
		nowBlocked := isNetworkBlockedState(c.netPolicy.WifiOnly, c.netPolicy.NetworkType, c.netPolicy.Metered)
		c.netPolicy.PausedByNetwork = nowBlocked
		if !wasBlocked && nowBlocked {
			hook = c.onBlock
		} else if wasBlocked && !nowBlocked {
			hook = c.onUnblock
		}
	}
	c.mu.Unlock()

	if hook != nil {
		hook()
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

// SetGlobalLimits 热更新全局上下行速率上限并持久化到 PrefXferLimits（0 表示不限速）。
func (c *ThrottleController) SetGlobalLimits(ctx context.Context, upBPS, downBPS int64) error {
	if c == nil {
		return nil
	}
	if upBPS < 0 {
		upBPS = 0
	}
	if downBPS < 0 {
		downBPS = 0
	}

	if c.st != nil {
		if ctx == nil {
			var cancel context.CancelFunc
			ctx, cancel = context.WithTimeout(context.TODO(), 2*time.Second)
			defer cancel()
		}
		raw, err := json.Marshal(persistedLimitsPayload{
			GlobalUploadBPS:   upBPS,
			GlobalDownloadBPS: downBPS,
		})
		if err != nil {
			return err
		}
		if err := c.st.SetPref(ctx, PrefXferLimits, string(raw)); err != nil {
			return err
		}
	}

	c.mu.Lock()
	if c.limits.GlobalUploadBPS != upBPS {
		c.limits.GlobalUploadBPS = upBPS
		c.globalUp = newRateLimiter(upBPS)
	}
	if c.limits.GlobalDownloadBPS != downBPS {
		c.limits.GlobalDownloadBPS = downBPS
		c.globalDown = newRateLimiter(downBPS)
	}
	c.mu.Unlock()
	return nil
}

// SetTaskLimit 热更新单任务专属速率上限（0 表示撤销单任务限速，回退全局配额）。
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
	if c.taskLimiters == nil {
		c.taskLimiters = make(map[string]*rate.Limiter)
	}
	if bps == 0 {
		delete(c.limits.TaskLimits, taskID)
		delete(c.taskLimiters, taskID)
	} else if prev, ok := c.limits.TaskLimits[taskID]; !ok || prev != bps || c.taskLimiters[taskID] == nil {
		c.limits.TaskLimits[taskID] = bps
		c.taskLimiters[taskID] = newRateLimiter(bps)
	}
	c.mu.Unlock()
	return nil
}

// DeleteTaskLimit 清理已完成或被删除任务的单任务限速记录。
func (c *ThrottleController) DeleteTaskLimit(taskID string) {
	if c == nil || taskID == "" {
		return
	}
	c.mu.Lock()
	delete(c.limits.TaskLimits, taskID)
	delete(c.taskLimiters, taskID)
	c.mu.Unlock()
}

// GetTaskLimit 返回指定任务的专属速率上限（未单独限速返回 0）。
func (c *ThrottleController) GetTaskLimit(taskID string) int64 {
	if c == nil || taskID == "" {
		return 0
	}
	c.mu.RLock()
	v := c.limits.TaskLimits[taskID]
	c.mu.RUnlock()
	return v
}

// SetMediaActiveFn 注入本机网关媒体流活跃探测回调，用于观影期间动态让渡带宽。
func (c *ThrottleController) SetMediaActiveFn(fn func() bool) {
	if c == nil {
		return
	}
	c.mu.Lock()
	c.mediaActiveFn = fn
	c.mu.Unlock()
}

// SetMediaYield 热更新观影带宽让渡开关与让渡期间后台传输速率上限（bytes/sec）。
func (c *ThrottleController) SetMediaYield(enabled bool, bps int64) {
	if c == nil {
		return
	}
	if bps <= 0 {
		bps = DefaultMediaYieldBPS
	} else if bps < minMediaYieldBPS {
		bps = minMediaYieldBPS
	}
	c.mu.Lock()
	c.mediaYieldEnabled = enabled
	if c.mediaYieldBPS != bps || c.mediaYieldLim == nil {
		c.mediaYieldBPS = bps
		c.mediaYieldLim = newRateLimiter(bps)
	}
	c.mu.Unlock()
}

// GetMediaYield 返回当前观影带宽让渡开关、限速上限及是否正在生效。
func (c *ThrottleController) GetMediaYield() (enabled bool, bps int64, active bool) {
	if c == nil {
		return false, DefaultMediaYieldBPS, false
	}
	c.mu.RLock()
	enabled = c.mediaYieldEnabled
	bps = c.mediaYieldBPS
	fn := c.mediaActiveFn
	c.mu.RUnlock()
	if enabled && fn != nil && fn() {
		active = true
	}
	return enabled, bps, active
}

// EffectiveLimitBPS 返回指定方向与任务当前实际生效的最低非零速率上限（均不限速返回 0）。
func (c *ThrottleController) EffectiveLimitBPS(direction, taskID string) int64 {
	if c == nil {
		return 0
	}
	c.mu.RLock()
	var gBPS int64
	if strings.EqualFold(direction, DirectionUpload) {
		gBPS = c.limits.GlobalUploadBPS
	} else {
		gBPS = c.limits.GlobalDownloadBPS
	}
	var tBPS int64
	if taskID != "" {
		tBPS = c.limits.TaskLimits[taskID]
	}
	yEnabled := c.mediaYieldEnabled
	yBPS := c.mediaYieldBPS
	yFn := c.mediaActiveFn
	c.mu.RUnlock()

	eff := int64(0)
	applyCap := func(v int64) {
		if v > 0 && (eff == 0 || v < eff) {
			eff = v
		}
	}
	applyCap(gBPS)
	applyCap(tBPS)
	if yEnabled && yFn != nil && yFn() {
		applyCap(yBPS)
	}
	return eff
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

// SetWifiOnly 切换「仅 Wi-Fi 自动传输与备份」开关，持久化状态并按需触发队列暂停或恢复。
func (c *ThrottleController) SetWifiOnly(ctx context.Context, enabled bool) error {
	if c == nil {
		return nil
	}
	if c.st != nil {
		if ctx == nil {
			var cancel context.CancelFunc
			ctx, cancel = context.WithTimeout(context.TODO(), 2*time.Second)
			defer cancel()
		}
		val := "0"
		if enabled {
			val = "1"
		}
		if err := c.st.SetPref(ctx, PrefXferWifiOnly, val); err != nil {
			return err
		}
	}

	var hook func()
	c.mu.Lock()
	wasBlocked := isNetworkBlockedState(c.netPolicy.WifiOnly, c.netPolicy.NetworkType, c.netPolicy.Metered)
	c.netPolicy.WifiOnly = enabled
	nowBlocked := isNetworkBlockedState(c.netPolicy.WifiOnly, c.netPolicy.NetworkType, c.netPolicy.Metered)
	c.netPolicy.PausedByNetwork = nowBlocked
	if !wasBlocked && nowBlocked {
		hook = c.onBlock
	} else if wasBlocked && !nowBlocked {
		hook = c.onUnblock
	}
	c.mu.Unlock()

	if hook != nil {
		hook()
	}
	return nil
}

// SetNetworkState 更新当前宿主上报的网络类型与计费标志，联动挂起或恢复队列并返回更新后的快照。
func (c *ThrottleController) SetNetworkState(netType string, metered bool) NetworkPolicy {
	norm := NormalizeNetworkType(netType)
	if c == nil {
		return NetworkPolicy{NetworkType: norm, Metered: metered}
	}

	var hook func()
	c.mu.Lock()
	wasBlocked := isNetworkBlockedState(c.netPolicy.WifiOnly, c.netPolicy.NetworkType, c.netPolicy.Metered)
	c.netPolicy.NetworkType = norm
	c.netPolicy.Metered = metered
	nowBlocked := isNetworkBlockedState(c.netPolicy.WifiOnly, c.netPolicy.NetworkType, c.netPolicy.Metered)
	c.netPolicy.PausedByNetwork = nowBlocked
	snap := c.netPolicy
	if !wasBlocked && nowBlocked {
		hook = c.onBlock
	} else if wasBlocked && !nowBlocked {
		hook = c.onUnblock
	}
	c.mu.Unlock()

	if hook != nil {
		hook()
	}
	return snap
}

// IsNetworkBlocked 判定当前网络策略是否应阻断自动传输/备份。
func (c *ThrottleController) IsNetworkBlocked() bool {
	if c == nil {
		return false
	}
	c.mu.RLock()
	blocked := isNetworkBlockedState(c.netPolicy.WifiOnly, c.netPolicy.NetworkType, c.netPolicy.Metered)
	c.mu.RUnlock()
	return blocked
}

func (c *ThrottleController) globalLimiterLocked(direction string) *rate.Limiter {
	if strings.EqualFold(direction, DirectionUpload) {
		return c.globalUp
	}
	return c.globalDown
}

func (c *ThrottleController) snapshotLimiters(direction, taskID string) (*rate.Limiter, *rate.Limiter, *rate.Limiter) {
	c.mu.RLock()
	gLim := c.globalLimiterLocked(direction)
	var tLim *rate.Limiter
	if taskID != "" {
		tLim = c.taskLimiters[taskID]
	}
	var yLim *rate.Limiter
	var yFn func() bool
	if c.mediaYieldEnabled && c.mediaYieldLim != nil && c.mediaActiveFn != nil {
		yLim = c.mediaYieldLim
		yFn = c.mediaActiveFn
	}
	c.mu.RUnlock()
	if yFn != nil && !yFn() {
		yLim = nil
	}
	return gLim, tLim, yLim
}

func (c *ThrottleController) suggestedSliceLen(direction, taskID string, bufLen int) int {
	if c == nil || bufLen <= 0 {
		return bufLen
	}
	gLim, tLim, yLim := c.snapshotLimiters(direction, taskID)
	maxLen := bufLen
	if gLim != nil {
		if b := gLim.Burst(); b > 0 && b < maxLen {
			maxLen = b
		}
	}
	if tLim != nil {
		if b := tLim.Burst(); b > 0 && b < maxLen {
			maxLen = b
		}
	}
	if yLim != nil {
		if b := yLim.Burst(); b > 0 && b < maxLen {
			maxLen = b
		}
	}
	if maxLen < 1 {
		maxLen = 1
	}
	return maxLen
}

// Wait 按当前生效的单任务、全局及观影让渡令牌桶burst步进消费 n 字节配额，防止单次 WaitN 超出 burst 上限报错。
func (c *ThrottleController) Wait(ctx context.Context, direction, taskID string, n int) error {
	if c == nil || n <= 0 {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	remaining := n
	for remaining > 0 {
		if err := ctx.Err(); err != nil {
			return err
		}
		// 每轮重新读取最新 limiter 引用（且每个 limiter 创建后 burst 不可变），确保热调/取消即时生效且绝不越界。
		gLim, tLim, yLim := c.snapshotLimiters(direction, taskID)
		if gLim == nil && tLim == nil && yLim == nil {
			return nil
		}
		step := remaining
		if gLim != nil {
			if b := gLim.Burst(); b > 0 && step > b {
				step = b
			}
		}
		if tLim != nil {
			if b := tLim.Burst(); b > 0 && step > b {
				step = b
			}
		}
		if yLim != nil {
			if b := yLim.Burst(); b > 0 && step > b {
				step = b
			}
		}
		if step < 1 {
			step = 1
		}
		if tLim != nil {
			if err := tLim.WaitN(ctx, step); err != nil {
				return err
			}
		}
		if gLim != nil {
			if err := gLim.WaitN(ctx, step); err != nil {
				return err
			}
		}
		if yLim != nil {
			if err := yLim.WaitN(ctx, step); err != nil {
				return err
			}
		}
		remaining -= step
	}
	return nil
}

// WrapReader 用全局+单任务双令牌桶封装输入流（不修改原始 io.Reader 语义，支持大块分步限速）。
func (c *ThrottleController) WrapReader(ctx context.Context, r io.Reader, direction, taskID string) io.Reader {
	if c == nil || r == nil {
		return r
	}
	if ctx == nil {
		ctx = context.Background()
	}
	return &rateLimitedReader{
		ctx:       ctx,
		r:         r,
		ctrl:      c,
		direction: direction,
		taskID:    taskID,
	}
}

// WrapWriter 用全局+单任务双令牌桶封装输出流（按 burst 分步等待令牌后再写出）。
func (c *ThrottleController) WrapWriter(ctx context.Context, w io.Writer, direction, taskID string) io.Writer {
	if c == nil || w == nil {
		return w
	}
	if ctx == nil {
		ctx = context.Background()
	}
	return &rateLimitedWriter{
		ctx:       ctx,
		w:         w,
		ctrl:      c,
		direction: direction,
		taskID:    taskID,
	}
}

type rateLimitedReader struct {
	ctx       context.Context
	r         io.Reader
	ctrl      *ThrottleController
	direction string
	taskID    string
}

func (rr *rateLimitedReader) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return rr.r.Read(p)
	}
	if err := rr.ctx.Err(); err != nil {
		return 0, err
	}
	maxN := rr.ctrl.suggestedSliceLen(rr.direction, rr.taskID, len(p))
	if maxN <= 0 || maxN > len(p) {
		maxN = len(p)
	}
	n, err := rr.r.Read(p[:maxN])
	if n > 0 {
		if wErr := rr.ctrl.Wait(rr.ctx, rr.direction, rr.taskID, n); wErr != nil {
			return n, wErr
		}
	}
	return n, err
}

type rateLimitedWriter struct {
	ctx       context.Context
	w         io.Writer
	ctrl      *ThrottleController
	direction string
	taskID    string
}

func (rw *rateLimitedWriter) Write(p []byte) (int, error) {
	if len(p) == 0 {
		return rw.w.Write(p)
	}
	written := 0
	for written < len(p) {
		if err := rw.ctx.Err(); err != nil {
			return written, err
		}
		step := rw.ctrl.suggestedSliceLen(rw.direction, rw.taskID, len(p)-written)
		if step <= 0 || step > len(p)-written {
			step = len(p) - written
		}
		if err := rw.ctrl.Wait(rw.ctx, rw.direction, rw.taskID, step); err != nil {
			return written, err
		}
		n, err := rw.w.Write(p[written : written+step])
		written += n
		if err != nil {
			return written, err
		}
		if n < step {
			return written, io.ErrShortWrite
		}
	}
	return written, nil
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

// GetTaskRateLimit 查询指定任务的单任务限速配额（0 表示未单独限制）。
func (e *Engine) GetTaskRateLimit(taskID string) int64 {
	return e.throttle.GetTaskLimit(taskID)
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

// SetMediaActiveFn 注入网关媒体流活跃探测函数，用于在观影时自动让渡后台带宽。
func (e *Engine) SetMediaActiveFn(fn func() bool) {
	e.throttle.SetMediaActiveFn(fn)
}

// SetMediaYield 热更新观影带宽让渡开关与让渡期间后台传输速率上限（bytes/sec）。
func (e *Engine) SetMediaYield(enabled bool, bps int64) {
	e.throttle.SetMediaYield(enabled, bps)
}

// GetMediaYield 返回观影带宽让渡配置与实时生效状态。
func (e *Engine) GetMediaYield() (enabled bool, bps int64, active bool) {
	return e.throttle.GetMediaYield()
}
