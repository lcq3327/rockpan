// Package guard 提供驱动调用隔离：熔断器、元数据总超时、数据流空闲超时、panic 捕获与账号级 QPS 限速。
package guard

import (
	"sync"
	"time"

	"github.com/lcq3327/rockpan/core/errs"
)

// BreakerState 表示熔断器当前所处状态。
type BreakerState string

const (
	StateClosed   BreakerState = "closed"
	StateOpen     BreakerState = "open"
	StateHalfOpen BreakerState = "half_open"
)

// Breaker 实现三态熔断器：连续 Threshold 次可计入故障后进入 Open 冷却，冷却期满放行单次探测请求。
type Breaker struct {
	mu               sync.Mutex
	threshold        int
	cooldown         time.Duration
	now              func() time.Time
	state            BreakerState
	consecutiveFails int
	openedAt         time.Time
	halfOpenInFlight bool
}

// NewBreaker 创建熔断器；threshold <= 0 默认 3 次，cooldown <= 0 默认 5 分钟。
func NewBreaker(threshold int, cooldown time.Duration, nowFn func() time.Time) *Breaker {
	if threshold <= 0 {
		threshold = 3
	}
	if cooldown <= 0 {
		cooldown = 5 * time.Minute
	}
	if nowFn == nil {
		nowFn = time.Now
	}
	return &Breaker{
		threshold: threshold,
		cooldown:  cooldown,
		now:       nowFn,
		state:     StateClosed,
	}
}

// Allow 判断当前请求是否允许放行。
func (b *Breaker) Allow() bool {
	b.mu.Lock()
	defer b.mu.Unlock()

	switch b.state {
	case StateClosed:
		return true
	case StateOpen:
		if b.now().Sub(b.openedAt) >= b.cooldown {
			b.state = StateHalfOpen
			b.halfOpenInFlight = true
			return true
		}
		return false
	case StateHalfOpen:
		if !b.halfOpenInFlight {
			b.halfOpenInFlight = true
			return true
		}
		return false
	default:
		return true
	}
}

// Record 根据调用结果推进熔断状态；ErrNotFound 等业务错误（CountsForBreaker==false）不会计入失败。
func (b *Breaker) Record(err error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	if err == nil {
		b.consecutiveFails = 0
		b.state = StateClosed
		b.halfOpenInFlight = false
		return
	}

	if !errs.CountsForBreaker(err) {
		if b.state == StateHalfOpen {
			// 半开探测遇到 404 说明远端服务已可达且响应正常，可恢复 Closed。
			b.consecutiveFails = 0
			b.state = StateClosed
			b.halfOpenInFlight = false
		}
		return
	}

	b.consecutiveFails++
	if b.state == StateHalfOpen || b.consecutiveFails >= b.threshold {
		b.state = StateOpen
		b.openedAt = b.now()
		b.halfOpenInFlight = false
	}
}

// State 返回当前熔断器状态快照。
func (b *Breaker) State() BreakerState {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.state == StateOpen && b.now().Sub(b.openedAt) >= b.cooldown {
		return StateHalfOpen
	}
	return b.state
}

// Reset 手动重置熔断器（例如用户更新凭据重登后）。
func (b *Breaker) Reset() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.state = StateClosed
	b.consecutiveFails = 0
	b.halfOpenInFlight = false
}
