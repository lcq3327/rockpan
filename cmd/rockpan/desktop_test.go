package main

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lcq3327/rockpan/core/store"
)

func TestSingleInstanceKeys(t *testing.T) {
	m1, w1 := singleInstanceKeys(`C:\Users\Alice\AppData\Local\RockPan\`)
	m2, w2 := singleInstanceKeys(`c:/users/alice/appdata/local/rockpan`)
	if m1 != m2 || w1 != w2 {
		t.Fatalf("expected identical keys across case/slash variants: (%q,%q) vs (%q,%q)", m1, w1, m2, w2)
	}
	if !strings.HasPrefix(m1, `Local\RockPanDesktopInstance_`) || !strings.HasPrefix(w1, "RockPanTray_") {
		t.Fatalf("unexpected key prefix: mutex=%q tray=%q", m1, w1)
	}
	m3, w3 := singleInstanceKeys(`C:\Users\Bob\AppData\Local\RockPan`)
	if m1 == m3 || w1 == w3 {
		t.Fatalf("expected distinct keys per data dir: (%q,%q) == (%q,%q)", m1, w1, m3, w3)
	}
}

func TestWindowBoundsRoundTripAndClamp(t *testing.T) {
	orig := windowBounds{
		X:         120,
		Y:         80,
		Width:     1360,
		Height:    840,
		HasPos:    true,
		Maximized: true,
	}
	raw := marshalWindowBounds(orig)
	parsed, ok := parseWindowBounds(raw)
	if !ok || parsed != orig {
		t.Fatalf("round-trip failed: ok=%v got=%+v want=%+v", ok, parsed, orig)
	}
	if _, ok := parseWindowBounds(`{"width":0,"height":500}`); ok {
		t.Fatalf("expected zero-width bounds to be rejected")
	}

	primary := rect32{Left: 0, Top: 0, Right: 1920, Bottom: 1040}

	// 离屏副屏坐标必须被夹回主屏工作区。
	offScreen := clampWindowBounds(windowBounds{X: 3000, Y: -500, Width: 1200, Height: 700, HasPos: true}, primary)
	if offScreen.X != 720 || offScreen.Y != 0 || offScreen.Width != 1200 || offScreen.Height != 700 {
		t.Fatalf("unexpected off-screen clamp: %+v", offScreen)
	}

	// 超大窗口必须受限于工作区尺寸。
	oversized := clampWindowBounds(windowBounds{X: 10, Y: 10, Width: 3000, Height: 2000, HasPos: true}, primary)
	if oversized.Width != 1920 || oversized.Height != 1040 || oversized.X != 0 || oversized.Y != 0 {
		t.Fatalf("unexpected oversized clamp: %+v", oversized)
	}

	// 无坐标时应在工作区居中。
	centered := clampWindowBounds(windowBounds{Width: 1240, Height: 760, HasPos: false}, primary)
	if !centered.HasPos || centered.X != 340 || centered.Y != 140 {
		t.Fatalf("unexpected centered bounds: %+v", centered)
	}

	// 极小分辨率屏下允许收缩至工作区尺寸。
	tiny := clampWindowBounds(windowBounds{Width: 1240, Height: 760, HasPos: false}, rect32{Left: 0, Top: 0, Right: 800, Bottom: 500})
	if tiny.Width != 800 || tiny.Height != 500 || tiny.X != 0 || tiny.Y != 0 {
		t.Fatalf("unexpected tiny screen clamp: %+v", tiny)
	}

	if got := scaleWindowDIP(860, 144); got != 1290 {
		t.Fatalf("scaleWindowDIP(860, 144) = %d, want 1290", got)
	}
	if got := scaleWindowDIP(860, 0); got != 860 {
		t.Fatalf("scaleWindowDIP(860, 0) = %d, want 860", got)
	}
}

func TestAutoStartHelpers(t *testing.T) {
	exe := filepath.Join("dir with space", "RockPan.exe")
	cmd := formatAutoStartCommand(exe)
	if !strings.HasPrefix(cmd, `"`) || !strings.HasSuffix(cmd, `" --minimized`) {
		t.Fatalf("unexpected autostart command: %q", cmd)
	}
	if !matchesAutoStartCommand(cmd, exe) {
		t.Fatalf("expected matching autostart command %q for %q", cmd, exe)
	}
	if !matchesAutoStartCommand(`"C:\Program Files\RockPan\RockPan.exe" --minimized`, `c:/program files/rockpan/rockpan.exe`) {
		t.Fatalf("expected case- and slash-insensitive match")
	}
	if matchesAutoStartCommand(`"C:\Old\RockPan.exe" --minimized`, `C:\New\RockPan.exe`) {
		t.Fatalf("expected moved exe path not to match")
	}
	if matchesAutoStartCommand("", exe) || extractCommandExePath("   ") != "" {
		t.Fatalf("expected empty command handling")
	}
}

func TestDesktopLabelsAndTooltip(t *testing.T) {
	if title := desktopWindowTitle(); title == "" || !strings.HasPrefix(title, "RockPan") {
		t.Fatalf("expected non-empty desktop title starting with RockPan, got %q", title)
	}
	if got := formatTrayTooltip("v2.7.2", 0); !strings.Contains(got, "v2.7.2") {
		t.Fatalf("unexpected idle tooltip: %q", got)
	}
	if got := formatTrayTooltip("v2.7.2", 3); !strings.Contains(got, "3 个盘符") {
		t.Fatalf("unexpected mounted tooltip: %q", got)
	}
	longVer := strings.Repeat("v", 200)
	if runes := []rune(formatTrayTooltip(longVer, 1)); len(runes) > 120 {
		t.Fatalf("tooltip exceeded 120 runes: %d", len(runes))
	}
	if got := formatTrayDriveMenuLabel(trayMountItem{Letter: "Z", Label: "百度网盘"}); got != "打开盘符 Z: (百度网盘)" {
		t.Fatalf("unexpected drive menu label: %q", got)
	}
	if got := formatTrayDriveMenuLabel(trayMountItem{Letter: "Y:\\"}); got != "打开盘符 Y:" {
		t.Fatalf("unexpected unlabeled drive menu label: %q", got)
	}
}

func TestRunParallelAutoMount(t *testing.T) {
	mounts := []store.Mount{
		{ID: "m1", Letter: "Z:", AutoMount: true},
		{ID: "m2", Letter: "Y:", AutoMount: false}, // must be skipped
		{ID: "m3", Letter: "X:", AutoMount: true},
		{ID: "m4", Letter: "W:", AutoMount: true},
		{ID: "m5", Letter: "V:", AutoMount: true},
		{ID: "m6", Letter: "U:", AutoMount: true},
		{ID: "m7", Letter: "T:", AutoMount: true},
	}

	var (
		inFlight atomic.Int64
		maxSeen  atomic.Int64
		skipped  atomic.Bool
	)
	updateMax := func(v int64) {
		for {
			cur := maxSeen.Load()
			if v <= cur || maxSeen.CompareAndSwap(cur, v) {
				return
			}
		}
	}

	okN, badN := runParallelAutoMount(context.Background(), mounts, 3, 2*time.Second, func(ctx context.Context, m store.Mount) error {
		if m.ID == "m2" {
			skipped.Store(true)
		}
		cur := inFlight.Add(1)
		updateMax(cur)
		defer inFlight.Add(-1)

		if m.ID == "m1" {
			time.Sleep(80 * time.Millisecond)
			return errors.New("offline drive")
		}
		time.Sleep(30 * time.Millisecond)
		return nil
	}, nil)

	if skipped.Load() {
		t.Fatalf("AutoMount=false entry must be skipped")
	}
	if okN != 5 || badN != 1 {
		t.Fatalf("unexpected counts: ok=%d bad=%d (want 5, 1)", okN, badN)
	}
	if maxSeen.Load() > 3 || maxSeen.Load() < 2 {
		t.Fatalf("expected bounded concurrency in [2,3], got %d", maxSeen.Load())
	}

	// 验证父上下文取消后立即停止派发剩余挂载。
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	okC, badC := runParallelAutoMount(ctx, mounts, 2, time.Second, func(_ context.Context, _ store.Mount) error {
		return nil
	}, nil)
	if okC != 0 || badC != 0 {
		t.Fatalf("expected no mounts after canceled ctx, got ok=%d bad=%d", okC, badC)
	}
}
