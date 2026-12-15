package guard

import (
	"bytes"
	"context"
	"errors"
	"io"
	"testing"
	"time"

	"github.com/lcq3327/rockpan/core/errs"
)

func TestBreakerIgnoresNotFoundAndTripsOnTransientAndPanic(t *testing.T) {
	now := time.Now()
	r := NewRunner(Config{
		AccountID:        "acc-test",
		DriverName:       "139Yun",
		FailureThreshold: 3,
		Cooldown:         5 * time.Minute,
		Now:              func() time.Time { return now },
	})

	// 1. 连续 10 次 ErrNotFound 绝不能触发熔断（D-013）。
	for i := 0; i < 10; i++ {
		err := r.DoMeta(context.Background(), "get", "/missing.txt", func(_ context.Context) error {
			return errs.Wrap(errs.ErrNotFound, "139Yun", "get", nil)
		})
		if !errors.Is(err, errs.ErrNotFound) {
			t.Fatalf("期望返回 ErrNotFound，实际: %v", err)
		}
	}
	if r.Breaker().State() != StateClosed {
		t.Fatalf("404 后熔断器应保持 Closed，实际: %s", r.Breaker().State())
	}

	// 2. 2 次限流 + 1 次驱动 panic -> 达到阈值 3 次，进入 Open，且进程不崩溃。
	for i := 0; i < 2; i++ {
		_ = r.DoMeta(context.Background(), "list", "/", func(_ context.Context) error {
			return errs.Wrap(errs.ErrRateLimited, "139Yun", "list", nil)
		})
	}
	panicErr := r.DoMeta(context.Background(), "list", "/", func(_ context.Context) error {
		panic("simulated nil pointer in upstream driver")
	})
	if !errors.Is(panicErr, errs.ErrDriverPanic) {
		t.Fatalf("驱动 panic 应被转换为 ErrDriverPanic，实际: %v", panicErr)
	}
	if r.Breaker().State() != StateOpen {
		t.Fatalf("连续 3 次故障后应进入 Open，实际: %s", r.Breaker().State())
	}

	// 3. 冷却期内直接拒绝并返回 ErrCircuitOpen。
	blockedErr := r.DoMeta(context.Background(), "list", "/", func(_ context.Context) error {
		t.Fatal("Open 状态下不应执行底层驱动函数")
		return nil
	})
	if !errors.Is(blockedErr, errs.ErrCircuitOpen) {
		t.Fatalf("期望返回 ErrCircuitOpen，实际: %v", blockedErr)
	}

	// 4. 推进时钟越过 5 分钟冷却期，半开探测成功后恢复 Closed。
	now = now.Add(6 * time.Minute)
	if err := r.DoMeta(context.Background(), "list", "/", func(_ context.Context) error { return nil }); err != nil {
		t.Fatalf("半开探测成功不应报错: %v", err)
	}
	if r.Breaker().State() != StateClosed {
		t.Fatalf("半开探测成功后应恢复 Closed，实际: %s", r.Breaker().State())
	}
}

type trickleReader struct {
	chunks int
	delay  time.Duration
}

func (tr *trickleReader) Read(p []byte) (int, error) {
	if tr.chunks <= 0 {
		return 0, io.EOF
	}
	time.Sleep(tr.delay)
	tr.chunks--
	p[0] = 'x'
	return 1, nil
}

func (tr *trickleReader) Close() error { return nil }

func TestIdleTimeoutStreamContinuesWhileActiveAndCutsWhenStalled(t *testing.T) {
	// 场景 A：空闲超时 80ms，每 25ms 持续产生字节共 6 次（总耗时 150ms > 80ms），绝不能被误杀！
	ctxA, cancelA := context.WithCancel(context.Background())
	_ = ctxA
	streamA := NewIdleTimeoutReadCloser(&trickleReader{chunks: 6, delay: 25 * time.Millisecond}, cancelA, "BaiduNetdisk", 80*time.Millisecond)
	defer streamA.Close()

	data, err := io.ReadAll(streamA)
	if err != nil || !bytes.Equal(data, []byte("xxxxxx")) {
		t.Fatalf("持续有字节流动时不应超时中断: data=%q err=%v", string(data), err)
	}

	// 场景 B：空闲超时 50ms，底层流停顿阻塞直到 ctx 被取消 -> 必须准时触发空闲超时返回 ErrNetwork。
	ctxB, cancelB := context.WithCancel(context.Background())
	pr, pw := io.Pipe()
	go func() {
		<-ctxB.Done()
		_ = pw.CloseWithError(ctxB.Err())
	}()
	streamB := NewIdleTimeoutReadCloser(pr, cancelB, "BaiduNetdisk", 50*time.Millisecond)
	defer streamB.Close()

	buf := make([]byte, 8)
	_, err = streamB.Read(buf)
	if !errors.Is(err, errs.ErrNetwork) {
		t.Fatalf("停顿超时应返回 ErrNetwork，实际: %v", err)
	}
}
