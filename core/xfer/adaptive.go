package xfer

import (
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	adaptiveSuccessThreshold = 3
	adaptiveRateCooldown     = 15 * time.Second
	adaptiveSlowCooldown     = 5 * time.Second
)

// AdaptiveMountSnapshot 描述单一挂载点当前的 AIMD 自适应并发状态快照。
type AdaptiveMountSnapshot struct {
	MountPrefix        string `json:"mount_prefix"`
	CurrentConcurrency int    `json:"current_concurrency"`
	CeilingConcurrency int    `json:"ceiling_concurrency"`
	ThrottleEvents     int64  `json:"throttle_events"`
	State              string `json:"state"` // "optimal" | "backing_off" | "recovering"
	CooldownSec        int    `json:"cooldown_sec"`
	LastEvent          string `json:"last_event,omitempty"`
}

type adaptiveMountState struct {
	curLimit       int
	ceiling        int
	successStreak  int
	throttleEvents int64
	cooldownUntil  time.Time
	lastRateLimit  bool
	lastEvent      string
}

// AdaptiveController 为每个挂载点维护 AIMD（乘性减、加性增）并发控制器，
// 在遇到网盘限流或持续慢连接时自动降载退避，连续稳定成功后逐步恢复上限。
type AdaptiveController struct {
	mu      sync.Mutex
	enabled bool
	nowFn   func() time.Time
	mounts  map[string]*adaptiveMountState
}

// NewAdaptiveController 创建默认开启的 AIMD 自适应并发控制器。
func NewAdaptiveController() *AdaptiveController {
	return &AdaptiveController{
		enabled: true,
		nowFn:   time.Now,
		mounts:  make(map[string]*adaptiveMountState),
	}
}

func normalizeAdaptiveMountKey(mountKey string) string {
	k := strings.TrimSpace(mountKey)
	if k == "" {
		return "_global"
	}
	return k
}

func (a *AdaptiveController) now() time.Time {
	if a.nowFn != nil {
		return a.nowFn()
	}
	return time.Now()
}

func (a *AdaptiveController) ensureMountLocked(key string, ceiling int) *adaptiveMountState {
	if a.mounts == nil {
		a.mounts = make(map[string]*adaptiveMountState)
	}
	if ceiling < 1 {
		ceiling = 1
	}
	st, ok := a.mounts[key]
	if !ok {
		st = &adaptiveMountState{
			curLimit: ceiling,
			ceiling:  ceiling,
		}
		a.mounts[key] = st
		return st
	}
	st.ceiling = ceiling
	if st.curLimit < 1 {
		st.curLimit = 1
	}
	if st.curLimit > ceiling {
		st.curLimit = ceiling
	}
	return st
}

// SetEnabled 动态启用或旁路 AIMD 自适应并发调度。
func (a *AdaptiveController) SetEnabled(enabled bool) {
	if a == nil {
		return
	}
	a.mu.Lock()
	a.enabled = enabled
	a.mu.Unlock()
}

// Enabled 返回 AIMD 自适应并发调度是否处于启用状态。
func (a *AdaptiveController) Enabled() bool {
	if a == nil {
		return false
	}
	a.mu.Lock()
	v := a.enabled
	a.mu.Unlock()
	return v
}

// EffectiveConcurrency 返回指定挂载点在给定上限内当前允许的并发度（[1, ceiling]）。
func (a *AdaptiveController) EffectiveConcurrency(mountKey string, ceiling int) int {
	if ceiling < 1 {
		return 1
	}
	if a == nil || ceiling <= 1 {
		return ceiling
	}
	key := normalizeAdaptiveMountKey(mountKey)
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.enabled {
		return ceiling
	}
	st := a.ensureMountLocked(key, ceiling)
	return clampInt(st.curLimit, 1, ceiling)
}

// OnSuccess 记录一次分片/传输成功完成；冷却期外连续成功满 3 次则加性递增并发上限 1。
func (a *AdaptiveController) OnSuccess(mountKey string, ceiling int) {
	if a == nil || ceiling < 1 {
		return
	}
	key := normalizeAdaptiveMountKey(mountKey)
	now := a.now()
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.enabled {
		return
	}
	st := a.ensureMountLocked(key, ceiling)
	if !now.Before(st.cooldownUntil) && st.lastRateLimit {
		st.lastRateLimit = false
	}
	if st.curLimit >= ceiling {
		st.successStreak = 0
		return
	}
	if now.Before(st.cooldownUntil) {
		return
	}
	st.successStreak++
	if st.successStreak >= adaptiveSuccessThreshold {
		st.curLimit++
		if st.curLimit > ceiling {
			st.curLimit = ceiling
		}
		st.successStreak = 0
		if st.curLimit == ceiling {
			st.lastEvent = ""
		}
	}
}

// OnThrottle 记录一次限流或慢连接看门狗触发，执行乘性减半并发度并进入冷却窗口。
func (a *AdaptiveController) OnThrottle(mountKey string, ceiling int, reason string, isRateLimit bool) {
	if a == nil || ceiling < 1 {
		return
	}
	key := normalizeAdaptiveMountKey(mountKey)
	now := a.now()
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.enabled {
		return
	}
	st := a.ensureMountLocked(key, ceiling)
	next := st.curLimit / 2
	if next < 1 {
		next = 1
	}
	st.curLimit = next
	st.successStreak = 0
	st.throttleEvents++
	st.lastEvent = strings.TrimSpace(reason)
	st.lastRateLimit = isRateLimit
	cd := adaptiveSlowCooldown
	if isRateLimit {
		cd = adaptiveRateCooldown
	}
	until := now.Add(cd)
	if until.After(st.cooldownUntil) {
		st.cooldownUntil = until
	}
}

// InRateLimitCooldown 判断挂载点是否正处于由 429/限流触发的冷却避让期。
func (a *AdaptiveController) InRateLimitCooldown(mountKey string) bool {
	if a == nil {
		return false
	}
	key := normalizeAdaptiveMountKey(mountKey)
	now := a.now()
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.enabled {
		return false
	}
	st, ok := a.mounts[key]
	if !ok {
		return false
	}
	return st.lastRateLimit && now.Before(st.cooldownUntil)
}

// Snapshot 返回按挂载前缀排序的实时 AIMD 并发控制状态快照。
func (a *AdaptiveController) Snapshot() []AdaptiveMountSnapshot {
	if a == nil {
		return []AdaptiveMountSnapshot{}
	}
	now := a.now()
	a.mu.Lock()
	out := make([]AdaptiveMountSnapshot, 0, len(a.mounts))
	for key, st := range a.mounts {
		state := "optimal"
		cdSec := 0
		if now.Before(st.cooldownUntil) {
			state = "backing_off"
			rem := st.cooldownUntil.Sub(now)
			cdSec = int((rem + time.Second - 1) / time.Second)
			if cdSec < 1 {
				cdSec = 1
			}
		} else if st.curLimit < st.ceiling {
			state = "recovering"
		}
		out = append(out, AdaptiveMountSnapshot{
			MountPrefix:        key,
			CurrentConcurrency: st.curLimit,
			CeilingConcurrency: st.ceiling,
			ThrottleEvents:     st.throttleEvents,
			State:              state,
			CooldownSec:        cdSec,
			LastEvent:          st.lastEvent,
		})
	}
	a.mu.Unlock()
	sort.Slice(out, func(i, j int) bool {
		return out[i].MountPrefix < out[j].MountPrefix
	})
	return out
}
