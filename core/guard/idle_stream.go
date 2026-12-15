package guard

import (
	"context"
	"errors"
	"io"
	"sync"
	"time"

	"github.com/lcq3327/rockpan/core/errs"
)

// IdleTimeoutReadCloser 为大文件下载/上传流提供空闲超时保护（见 D-013；慢连接/僵死看门狗思路参考
// https://github.com/huaotem-bot/GeZi-downloader ，AGPL-3.0）：
// 只要持续有字节读写即自动续期，仅当连续 idleTimeout 无任何字节进展时触发 cancel 并返回 ErrNetwork。
type IdleTimeoutReadCloser struct {
	rc          io.ReadCloser
	cancel      context.CancelFunc
	driverName  string
	idleTimeout time.Duration

	mu       sync.Mutex
	timer    *time.Timer
	timedOut bool
	closed   bool
}

// NewIdleTimeoutReadCloser 包装底层流与关联请求的 cancel 函数；idleTimeout <= 0 默认 30 秒。
func NewIdleTimeoutReadCloser(rc io.ReadCloser, cancel context.CancelFunc, driverName string, idleTimeout time.Duration) *IdleTimeoutReadCloser {
	if idleTimeout <= 0 {
		idleTimeout = 30 * time.Second
	}
	w := &IdleTimeoutReadCloser{
		rc:          rc,
		cancel:      cancel,
		driverName:  driverName,
		idleTimeout: idleTimeout,
	}
	w.timer = time.AfterFunc(idleTimeout, w.onIdleExpire)
	return w
}

func (w *IdleTimeoutReadCloser) onIdleExpire() {
	w.mu.Lock()
	if w.closed {
		w.mu.Unlock()
		return
	}
	w.timedOut = true
	cancel := w.cancel
	rc := w.rc
	w.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if rc != nil {
		_ = rc.Close()
	}
}

func (w *IdleTimeoutReadCloser) Read(p []byte) (int, error) {
	w.mu.Lock()
	if w.timedOut {
		w.mu.Unlock()
		return 0, errs.WrapWithDetail(errs.ErrNetwork, w.driverName, "stream_read", "idle_timeout", "数据流空闲超时中断", context.DeadlineExceeded)
	}
	if !w.closed && w.timer != nil {
		w.timer.Reset(w.idleTimeout)
	}
	w.mu.Unlock()

	n, err := w.rc.Read(p)

	w.mu.Lock()
	timedOut := w.timedOut
	if n > 0 && !w.closed && w.timer != nil {
		w.timer.Reset(w.idleTimeout)
	}
	w.mu.Unlock()

	if err != nil && !errors.Is(err, io.EOF) && timedOut {
		return n, errs.WrapWithDetail(errs.ErrNetwork, w.driverName, "stream_read", "idle_timeout", "数据流空闲超时中断", err)
	}
	return n, err
}

func (w *IdleTimeoutReadCloser) Close() error {
	w.mu.Lock()
	if w.closed {
		w.mu.Unlock()
		return nil
	}
	w.closed = true
	if w.timer != nil {
		w.timer.Stop()
	}
	cancel := w.cancel
	w.mu.Unlock()

	err := w.rc.Close()
	if cancel != nil {
		cancel()
	}
	return err
}
