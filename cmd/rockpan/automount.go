package main

import (
	"context"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/lcq3327/rockpan/core/store"
)

func runParallelAutoMount(
	ctx context.Context,
	mounts []store.Mount,
	maxConcurrent int,
	perMountTimeout time.Duration,
	activate func(context.Context, store.Mount) error,
	logger *slog.Logger,
) (succeeded, failed int) {
	if activate == nil || len(mounts) == 0 {
		return 0, 0
	}
	targets := make([]store.Mount, 0, len(mounts))
	for _, m := range mounts {
		if m.AutoMount {
			targets = append(targets, m)
		}
	}
	if len(targets) == 0 {
		return 0, 0
	}
	if maxConcurrent <= 0 {
		maxConcurrent = 4
	}
	if maxConcurrent > len(targets) {
		maxConcurrent = len(targets)
	}
	if perMountTimeout <= 0 {
		perMountTimeout = 25 * time.Second
	}

	sem := make(chan struct{}, maxConcurrent)
	var (
		wg  sync.WaitGroup
		okN atomic.Int64
		bad atomic.Int64
	)

	for _, m := range targets {
		if ctx.Err() != nil {
			break
		}
		select {
		case sem <- struct{}{}:
		case <-ctx.Done():
			goto wait
		}
		wg.Add(1)
		go func(mount store.Mount) {
			defer wg.Done()
			defer func() { <-sem }()
			mCtx, mCancel := context.WithTimeout(ctx, perMountTimeout)
			defer mCancel()
			if err := activate(mCtx, mount); err != nil {
				bad.Add(1)
				if logger != nil {
					logger.Warn("startup auto-mount failed",
						"mount_id", mount.ID,
						"letter", mount.Letter,
						"error", err,
					)
				}
				return
			}
			okN.Add(1)
		}(m)
	}

wait:
	wg.Wait()
	return int(okN.Load()), int(bad.Load())
}

type desktopAutoMountConfig struct {
	AppCtx             context.Context
	IsUnlocked         func() bool
	ListMounts         func(context.Context) ([]store.Mount, error)
	Logger             *slog.Logger
	SmokeTest          bool
	OnStartOnce        func()
	OnProbeStart       func()
	OnSetInProgress    func(bool)
	RestoreLAN         func(context.Context)
	ActivateMount      func(context.Context, store.Mount) error
	RestoreTempShares  func(context.Context)
	RestorePairedPeers func(context.Context)
}

// desktopAutoMountCoordinator 管理桌面端解锁后自动挂载恢复的单飞、代际与有界超时取消等待。
type desktopAutoMountCoordinator struct {
	cfg           desktopAutoMountConfig
	xferStartOnce sync.Once
	mu            sync.Mutex
	stopping      bool
	restoreGen    uint64
	restoreCancel context.CancelFunc
	restoreDone   chan struct{}
	bgWg          sync.WaitGroup
}

func newDesktopAutoMountCoordinator(cfg desktopAutoMountConfig) *desktopAutoMountCoordinator {
	return &desktopAutoMountCoordinator{cfg: cfg}
}

func (c *desktopAutoMountCoordinator) CancelAndWait(waitCtx context.Context) error {
	c.mu.Lock()
	c.restoreGen++
	cancel := c.restoreCancel
	done := c.restoreDone
	c.restoreCancel = nil
	c.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if done != nil {
		select {
		case <-done:
		case <-waitCtx.Done():
			return waitCtx.Err()
		}
	}
	c.mu.Lock()
	if c.restoreDone == nil && c.cfg.OnSetInProgress != nil {
		c.cfg.OnSetInProgress(false)
	}
	c.mu.Unlock()
	return nil
}

func (c *desktopAutoMountCoordinator) Stop(waitCtx context.Context) error {
	c.mu.Lock()
	c.stopping = true
	c.mu.Unlock()
	err := c.CancelAndWait(waitCtx)
	if err == nil {
		c.bgWg.Wait()
	}
	return err
}

func (c *desktopAutoMountCoordinator) StartUnlocked() {
	if c.cfg.SmokeTest {
		return
	}
	c.mu.Lock()
	if c.stopping || !c.cfg.IsUnlocked() || c.cfg.AppCtx.Err() != nil {
		c.mu.Unlock()
		return
	}
	if c.cfg.OnStartOnce != nil {
		c.xferStartOnce.Do(c.cfg.OnStartOnce)
	}
	if c.cfg.OnProbeStart != nil {
		c.cfg.OnProbeStart()
	}
	if c.restoreDone != nil {
		c.mu.Unlock()
		return
	}
	c.restoreGen++
	gen := c.restoreGen
	runCtx, runCancel := context.WithCancel(c.cfg.AppCtx)
	done := make(chan struct{})
	c.restoreCancel = runCancel
	c.restoreDone = done
	if c.cfg.OnSetInProgress != nil {
		c.cfg.OnSetInProgress(true)
	}
	c.bgWg.Add(1)
	c.mu.Unlock()

	go func() {
		defer func() {
			runCancel()
			c.mu.Lock()
			if c.restoreGen == gen {
				if c.cfg.OnSetInProgress != nil {
					c.cfg.OnSetInProgress(false)
				}
				c.restoreCancel = nil
				c.restoreDone = nil
			} else if c.restoreDone == done {
				c.restoreDone = nil
			}
			c.mu.Unlock()
			close(done)
			c.bgWg.Done()
		}()
		shouldContinue := func() bool {
			if runCtx.Err() != nil || !c.cfg.IsUnlocked() {
				return false
			}
			c.mu.Lock()
			ok := !c.stopping && c.restoreGen == gen
			c.mu.Unlock()
			return ok
		}
		if !shouldContinue() {
			return
		}
		autoCtx, cancel := context.WithTimeout(runCtx, 60*time.Second)
		defer cancel()
		if c.cfg.RestoreLAN != nil {
			c.cfg.RestoreLAN(autoCtx)
		}
		if !shouldContinue() {
			return
		}
		mounts, listErr := c.cfg.ListMounts(autoCtx)
		if listErr != nil {
			if c.cfg.Logger != nil {
				c.cfg.Logger.Warn("startup list mounts failed", "error", listErr)
			}
		} else if shouldContinue() {
			runParallelAutoMount(autoCtx, mounts, 4, 25*time.Second, c.cfg.ActivateMount, c.cfg.Logger)
		}
		if !shouldContinue() {
			return
		}
		if c.cfg.RestoreTempShares != nil {
			c.cfg.RestoreTempShares(autoCtx)
		}
		if !shouldContinue() {
			return
		}
		if c.cfg.RestorePairedPeers != nil {
			c.cfg.RestorePairedPeers(autoCtx)
		}
	}()
}
