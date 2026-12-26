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
