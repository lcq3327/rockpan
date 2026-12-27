package xfer

import (
	"bytes"
	"context"
	"io"
	"sync/atomic"
	"testing"
	"time"
)

func TestAdaptiveControllerAIMD(t *testing.T) {
	now := time.Date(2026, 12, 27, 8, 0, 0, 0, time.UTC)
	ac := NewAdaptiveController()
	ac.nowFn = func() time.Time { return now }

	if got := ac.EffectiveConcurrency("/baidu", 8); got != 8 {
		t.Fatalf("initial concurrency expected 8, got %d", got)
	}

	// Rate limit halves 8 -> 4 and enters 15s cooldown.
	ac.OnThrottle("/baidu", 8, "rate_limited", true)
	if got := ac.EffectiveConcurrency("/baidu", 8); got != 4 {
		t.Fatalf("after rate limit expected 4, got %d", got)
	}
	if !ac.InRateLimitCooldown("/baidu") {
		t.Fatalf("expected mount in rate limit cooldown")
	}

	snaps := ac.Snapshot()
	if len(snaps) != 1 || snaps[0].State != "backing_off" || snaps[0].ThrottleEvents != 1 || snaps[0].CooldownSec <= 0 {
		t.Fatalf("unexpected backing_off snapshot: %+v", snaps)
	}

	// Successes inside cooldown must not increase concurrency.
	for i := 0; i < 6; i++ {
		ac.OnSuccess("/baidu", 8)
	}
	if got := ac.EffectiveConcurrency("/baidu", 8); got != 4 {
		t.Fatalf("expected concurrency pinned at 4 during cooldown, got %d", got)
	}

	// Advance past cooldown -> 3 clean completions recover 4 -> 5.
	now = now.Add(16 * time.Second)
	if ac.InRateLimitCooldown("/baidu") {
		t.Fatalf("expected rate limit cooldown expired")
	}
	ac.OnSuccess("/baidu", 8)
	ac.OnSuccess("/baidu", 8)
	if got := ac.EffectiveConcurrency("/baidu", 8); got != 4 {
		t.Fatalf("expected 4 after only 2 successes, got %d", got)
	}
	ac.OnSuccess("/baidu", 8)
	if got := ac.EffectiveConcurrency("/baidu", 8); got != 5 {
		t.Fatalf("expected 5 after 3 successes, got %d", got)
	}
	snaps = ac.Snapshot()
	if snaps[0].State != "recovering" {
		t.Fatalf("expected recovering state, got %+v", snaps[0])
	}

	// Slow watchdog halves 5 -> 2 with 5s non-rate-limit cooldown.
	ac.OnThrottle("/baidu", 8, "slow_watchdog", false)
	if got := ac.EffectiveConcurrency("/baidu", 8); got != 2 {
		t.Fatalf("after slow watchdog expected 2, got %d", got)
	}
	if ac.InRateLimitCooldown("/baidu") {
		t.Fatalf("slow watchdog should not mark rate-limit cooldown")
	}

	// Disabled bypass returns ceiling directly.
	ac.SetEnabled(false)
	if got := ac.EffectiveConcurrency("/baidu", 8); got != 8 {
		t.Fatalf("disabled controller expected ceiling 8, got %d", got)
	}
	if ac.InRateLimitCooldown("/baidu") {
		t.Fatalf("disabled controller should not report cooldown")
	}
	ac.SetEnabled(true)

	// Recover all the way to ceiling and verify optimal state & cap clamping.
	now = now.Add(6 * time.Second)
	for i := 0; i < 30; i++ {
		ac.OnSuccess("/baidu", 8)
	}
	if got := ac.EffectiveConcurrency("/baidu", 8); got != 8 {
		t.Fatalf("expected clamped ceiling 8, got %d", got)
	}
	snaps = ac.Snapshot()
	if snaps[0].State != "optimal" {
		t.Fatalf("expected optimal state at ceiling, got %+v", snaps[0])
	}
}

func TestThrottleControllerMediaYield(t *testing.T) {
	tc := NewThrottleController(nil)
	var mediaActive atomic.Bool
	tc.SetMediaActiveFn(func() bool { return mediaActive.Load() })
	tc.SetMediaYield(true, 256*1024)

	if eff := tc.EffectiveLimitBPS(DirectionDownload, "t1"); eff != 0 {
		t.Fatalf("expected unlimited when media inactive, got %d", eff)
	}
	en, bps, act := tc.GetMediaYield()
	if !en || bps != 256*1024 || act {
		t.Fatalf("unexpected inactive yield state: enabled=%v bps=%d active=%v", en, bps, act)
	}

	mediaActive.Store(true)
	if eff := tc.EffectiveLimitBPS(DirectionDownload, "t1"); eff != 256*1024 {
		t.Fatalf("expected media yield cap 262144, got %d", eff)
	}
	_, _, act = tc.GetMediaYield()
	if !act {
		t.Fatalf("expected active=true while mediaActive is true")
	}

	// Verify actual reader throttling obeys media yield limiter (256 KiB/s, burst 16 KiB).
	payload := make([]byte, 96*1024)
	r := tc.WrapReader(context.Background(), bytes.NewReader(payload), DirectionDownload, "t1")
	start := time.Now()
	if _, err := io.ReadAll(r); err != nil {
		t.Fatalf("throttled read failed: %v", err)
	}
	elapsed := time.Since(start)
	if elapsed < 200*time.Millisecond {
		t.Fatalf("expected media yield throttling to delay 96 KiB read (>=200ms), got %v", elapsed)
	}

	// Disabling yield immediately restores unlimited effective cap.
	tc.SetMediaYield(false, 256*1024)
	if eff := tc.EffectiveLimitBPS(DirectionDownload, "t1"); eff != 0 {
		t.Fatalf("expected unlimited when yield disabled, got %d", eff)
	}
}
