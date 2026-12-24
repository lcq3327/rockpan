package cloud189

import (
	"context"
	"errors"
	"io"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/errs"
)

// FallbackDriver 包装主驱动（189CloudPC）与备驱动（189Cloud）：
// 当主驱动因接口变更、网络故障或熔断不可用时，读路径自动无缝切到备驱动并标记降级态，主驱动恢复后自动切回。
type FallbackDriver struct {
	primary    driver.FSDriver
	backup     driver.FSDriver
	degraded   atomic.Bool
	onDegraded func(degraded bool)
}

// NewFallbackDriver 构造主备双驱动包装器；backup 允许为 nil（此时等价于单主驱动）。
func NewFallbackDriver(primary, backup driver.FSDriver, onDegraded func(degraded bool)) *FallbackDriver {
	return &FallbackDriver{
		primary:    primary,
		backup:     backup,
		onDegraded: onDegraded,
	}
}

// IsDegraded 返回当前是否处于备驱动降级运行态。
func (f *FallbackDriver) IsDegraded() bool {
	return f.degraded.Load()
}

func (f *FallbackDriver) setDegraded(v bool) {
	prev := f.degraded.Swap(v)
	if prev != v && f.onDegraded != nil {
		f.onDegraded(v)
	}
}

func shouldFallback(err error) bool {
	if err == nil {
		return false
	}
	return errors.Is(err, errs.ErrCircuitOpen) ||
		errors.Is(err, errs.ErrDriverPanic) ||
		errors.Is(err, errs.ErrNetwork) ||
		errors.Is(err, errs.ErrRateLimited) ||
		errors.Is(err, errs.ErrNotSupported)
}

func (f *FallbackDriver) AccountID() string { return f.primary.AccountID() }
func (f *FallbackDriver) DriverName() string {
	if f.IsDegraded() && f.backup != nil {
		return f.backup.DriverName()
	}
	return f.primary.DriverName()
}

func (f *FallbackDriver) List(ctx context.Context, dirPath string) ([]driver.Entry, error) {
	res, err := f.primary.List(ctx, dirPath)
	if err == nil {
		f.setDegraded(false)
		return res, nil
	}
	if f.backup != nil && shouldFallback(err) {
		bRes, bErr := f.backup.List(ctx, dirPath)
		if bErr == nil {
			f.setDegraded(true)
			return bRes, nil
		}
	}
	return nil, err
}

func (f *FallbackDriver) Stat(ctx context.Context, relPath string) (driver.Entry, error) {
	ent, err := f.primary.Stat(ctx, relPath)
	if err == nil {
		f.setDegraded(false)
		return ent, nil
	}
	if f.backup != nil && shouldFallback(err) {
		bEnt, bErr := f.backup.Stat(ctx, relPath)
		if bErr == nil {
			f.setDegraded(true)
			return bEnt, nil
		}
	}
	return driver.Entry{}, err
}

func (f *FallbackDriver) ResolveLink(ctx context.Context, relPath string, clientHeader http.Header) (*driver.ResolvedLink, error) {
	lk, err := f.primary.ResolveLink(ctx, relPath, clientHeader)
	if err == nil {
		f.setDegraded(false)
		return lk, nil
	}
	if f.backup != nil && shouldFallback(err) {
		bLk, bErr := f.backup.ResolveLink(ctx, relPath, clientHeader)
		if bErr == nil {
			f.setDegraded(true)
			return bLk, nil
		}
	}
	return nil, err
}

func (f *FallbackDriver) Quota(ctx context.Context) (driver.QuotaInfo, error) {
	q, err := f.primary.Quota(ctx)
	if err == nil {
		f.setDegraded(false)
		return q, nil
	}
	if f.backup != nil && shouldFallback(err) {
		bQ, bErr := f.backup.Quota(ctx)
		if bErr == nil {
			f.setDegraded(true)
			return bQ, nil
		}
	}
	return driver.QuotaInfo{}, err
}

func (f *FallbackDriver) MakeDir(ctx context.Context, parentPath, name string) error {
	return f.primary.MakeDir(ctx, parentPath, name)
}

func (f *FallbackDriver) Rename(ctx context.Context, relPath, newName string) error {
	return f.primary.Rename(ctx, relPath, newName)
}

func (f *FallbackDriver) Move(ctx context.Context, srcPath, dstDirPath string) error {
	return f.primary.Move(ctx, srcPath, dstDirPath)
}

func (f *FallbackDriver) Remove(ctx context.Context, relPath string) error {
	return f.primary.Remove(ctx, relPath)
}

func (f *FallbackDriver) Put(ctx context.Context, dstDirPath, name string, r io.Reader, size int64, modTime time.Time) error {
	return f.primary.Put(ctx, dstDirPath, name, r, size, modTime)
}

// InvalidatePathCache 向主备驱动透传路径缓存失效请求。
func (f *FallbackDriver) InvalidatePathCache(relPath string) {
	if f == nil {
		return
	}
	if inv, ok := f.primary.(driver.PathCacheInvalidator); ok && inv != nil {
		inv.InvalidatePathCache(relPath)
	}
	if f.backup != nil {
		if inv, ok := f.backup.(driver.PathCacheInvalidator); ok && inv != nil {
			inv.InvalidatePathCache(relPath)
		}
	}
}

func (f *FallbackDriver) Close(ctx context.Context) error {
	err1 := f.primary.Close(ctx)
	var err2 error
	if f.backup != nil {
		err2 = f.backup.Close(ctx)
	}
	if err1 != nil {
		return err1
	}
	return err2
}
