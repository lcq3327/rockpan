// Package fakedriver 提供经过 core/guard 包装的内存虚拟驱动，供 VFS、WebDAV、挂载与降级单测使用（无需真实网盘账号）。
package fakedriver

import (
	"bytes"
	"context"
	"io"
	"net/http"
	stdpath "path"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/guard"
)

type memNode struct {
	name    string
	isDir   bool
	modTime time.Time
	data    []byte
}

// FakeDriver 实现 driver.FSDriver，支持目录/文件增删改查、精确字节 Range 读取与故障注入。
type FakeDriver struct {
	accountID string
	drvName   string
	policy    driver.LinkPolicy
	runner    *guard.Runner

	mu        sync.RWMutex
	nodes     map[string]*memNode
	faultHook func(op, path string) error
}

// New 创建带根节点的内存测试驱动。
func New(accountID, driverName string, runnerCfg *guard.Config) *FakeDriver {
	if driverName == "" {
		driverName = "FakeDrive"
	}
	cfg := guard.Config{AccountID: accountID, DriverName: driverName}
	if runnerCfg != nil {
		cfg = *runnerCfg
		cfg.AccountID = accountID
		cfg.DriverName = driverName
	}
	f := &FakeDriver{
		accountID: accountID,
		drvName:   driverName,
		policy:    driver.LinkMustProxy,
		runner:    guard.NewRunner(cfg),
		nodes: map[string]*memNode{
			"/": {name: "/", isDir: true, modTime: time.Now()},
		},
	}
	return f
}

// SetFaultHook 注入故障回调（可在内部返回错误或直接 panic 以验证 guard 隔离）。
func (f *FakeDriver) SetFaultHook(fn func(op, path string) error) {
	f.mu.Lock()
	f.faultHook = fn
	f.mu.Unlock()
}

// Runner 返回内部守护执行器以便检查熔断状态。
func (f *FakeDriver) Runner() *guard.Runner { return f.runner }

func (f *FakeDriver) AccountID() string  { return f.accountID }
func (f *FakeDriver) DriverName() string { return f.drvName }

func (f *FakeDriver) checkFault(op, p string) error {
	f.mu.RLock()
	fn := f.faultHook
	f.mu.RUnlock()
	if fn != nil {
		return fn(op, p)
	}
	return nil
}

func norm(p string) string {
	s := strings.ReplaceAll(strings.TrimSpace(p), "\\", "/")
	if s == "" || s == "/" {
		return "/"
	}
	return stdpath.Clean("/" + strings.TrimPrefix(s, "/"))
}

func (f *FakeDriver) List(ctx context.Context, dirPath string) ([]driver.Entry, error) {
	cleanDir := norm(dirPath)
	var out []driver.Entry
	err := f.runner.DoMeta(ctx, "list", cleanDir, func(_ context.Context) error {
		if err := f.checkFault("list", cleanDir); err != nil {
			return err
		}
		f.mu.RLock()
		defer f.mu.RUnlock()

		dirNode, ok := f.nodes[cleanDir]
		if !ok {
			return errs.Wrap(errs.ErrNotFound, f.drvName, "list", nil)
		}
		if !dirNode.isDir {
			return errs.Wrap(errs.ErrNotDir, f.drvName, "list", nil)
		}
		for k, n := range f.nodes {
			if k == "/" {
				continue
			}
			if stdpath.Dir(k) == cleanDir {
				out = append(out, driver.Entry{
					ID:      k,
					Path:    k,
					Name:    n.name,
					Size:    int64(len(n.data)),
					ModTime: n.modTime,
					IsDir:   n.isDir,
				})
			}
		}
		sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
		return nil
	})
	return out, err
}

func (f *FakeDriver) Stat(ctx context.Context, relPath string) (driver.Entry, error) {
	cleanP := norm(relPath)
	var ent driver.Entry
	err := f.runner.DoMeta(ctx, "stat", cleanP, func(_ context.Context) error {
		if err := f.checkFault("stat", cleanP); err != nil {
			return err
		}
		f.mu.RLock()
		defer f.mu.RUnlock()
		n, ok := f.nodes[cleanP]
		if !ok {
			return errs.Wrap(errs.ErrNotFound, f.drvName, "stat", nil)
		}
		ent = driver.Entry{
			ID:      cleanP,
			Path:    cleanP,
			Name:    n.name,
			Size:    int64(len(n.data)),
			ModTime: n.modTime,
			IsDir:   n.isDir,
		}
		return nil
	})
	return ent, err
}

func (f *FakeDriver) ResolveLink(ctx context.Context, relPath string, _ http.Header) (*driver.ResolvedLink, error) {
	cleanP := norm(relPath)
	var lk *driver.ResolvedLink
	err := f.runner.DoMeta(ctx, "link", cleanP, func(_ context.Context) error {
		if err := f.checkFault("link", cleanP); err != nil {
			return err
		}
		f.mu.RLock()
		n, ok := f.nodes[cleanP]
		if !ok {
			f.mu.RUnlock()
			return errs.Wrap(errs.ErrNotFound, f.drvName, "link", nil)
		}
		if n.isDir {
			f.mu.RUnlock()
			return errs.Wrap(errs.ErrIsDir, f.drvName, "link", nil)
		}
		snapshot := make([]byte, len(n.data))
		copy(snapshot, n.data)
		f.mu.RUnlock()

		lk = &driver.ResolvedLink{
			Policy:        f.policy,
			ContentLength: int64(len(snapshot)),
			Header:        make(http.Header),
			OpenRange: func(_ context.Context, start, length int64) (io.ReadCloser, error) {
				total := int64(len(snapshot))
				if start < 0 {
					start = 0
				}
				if start > total {
					start = total
				}
				end := total
				if length >= 0 && start+length < total {
					end = start + length
				}
				return io.NopCloser(bytes.NewReader(snapshot[start:end])), nil
			},
		}
		return nil
	})
	return lk, err
}

func (f *FakeDriver) MakeDir(ctx context.Context, parentPath, name string) error {
	cleanParent := norm(parentPath)
	target := stdpath.Join(cleanParent, name)
	return f.runner.DoMeta(ctx, "mkdir", target, func(_ context.Context) error {
		if err := f.checkFault("mkdir", target); err != nil {
			return err
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		pNode, ok := f.nodes[cleanParent]
		if !ok {
			return errs.Wrap(errs.ErrNotFound, f.drvName, "mkdir", nil)
		}
		if !pNode.isDir {
			return errs.Wrap(errs.ErrNotDir, f.drvName, "mkdir", nil)
		}
		if _, exists := f.nodes[target]; exists {
			return errs.Wrap(errs.ErrAlreadyExists, f.drvName, "mkdir", nil)
		}
		f.nodes[target] = &memNode{name: name, isDir: true, modTime: time.Now()}
		return nil
	})
}

func (f *FakeDriver) Rename(ctx context.Context, relPath, newName string) error {
	cleanP := norm(relPath)
	dst := stdpath.Join(stdpath.Dir(cleanP), newName)
	return f.runner.DoMeta(ctx, "rename", cleanP, func(_ context.Context) error {
		if err := f.checkFault("rename", cleanP); err != nil {
			return err
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		return f.relocateLocked(cleanP, dst, newName)
	})
}

func (f *FakeDriver) Move(ctx context.Context, srcPath, dstDirPath string) error {
	cleanSrc := norm(srcPath)
	cleanDstDir := norm(dstDirPath)
	return f.runner.DoMeta(ctx, "move", cleanSrc, func(_ context.Context) error {
		if err := f.checkFault("move", cleanSrc); err != nil {
			return err
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		dstDir, ok := f.nodes[cleanDstDir]
		if !ok || !dstDir.isDir {
			return errs.Wrap(errs.ErrNotFound, f.drvName, "move", nil)
		}
		base := stdpath.Base(cleanSrc)
		return f.relocateLocked(cleanSrc, stdpath.Join(cleanDstDir, base), base)
	})
}

func (f *FakeDriver) relocateLocked(oldPath, newPath, newName string) error {
	node, ok := f.nodes[oldPath]
	if !ok {
		return errs.Wrap(errs.ErrNotFound, f.drvName, "relocate", nil)
	}
	if oldPath == newPath {
		return nil
	}
	delete(f.nodes, oldPath)
	node.name = newName
	node.modTime = time.Now()
	f.nodes[newPath] = node
	if node.isDir {
		prefix := oldPath + "/"
		for k, child := range f.nodes {
			if strings.HasPrefix(k, prefix) {
				delete(f.nodes, k)
				f.nodes[newPath+"/"+strings.TrimPrefix(k, prefix)] = child
			}
		}
	}
	return nil
}

func (f *FakeDriver) Remove(ctx context.Context, relPath string) error {
	cleanP := norm(relPath)
	return f.runner.DoMeta(ctx, "remove", cleanP, func(_ context.Context) error {
		if err := f.checkFault("remove", cleanP); err != nil {
			return err
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		if cleanP == "/" {
			return errs.Wrap(errs.ErrPermission, f.drvName, "remove", nil)
		}
		if _, ok := f.nodes[cleanP]; !ok {
			return errs.Wrap(errs.ErrNotFound, f.drvName, "remove", nil)
		}
		delete(f.nodes, cleanP)
		prefix := cleanP + "/"
		for k := range f.nodes {
			if strings.HasPrefix(k, prefix) {
				delete(f.nodes, k)
			}
		}
		return nil
	})
}

func (f *FakeDriver) Put(ctx context.Context, dstDirPath, name string, r io.Reader, _ int64, modTime time.Time) error {
	cleanDst := norm(dstDirPath)
	target := stdpath.Join(cleanDst, name)
	return f.runner.DoStreamSetup(ctx, "put", target, func(_ context.Context) error {
		if err := f.checkFault("put", target); err != nil {
			return err
		}
		data, err := io.ReadAll(r)
		if err != nil {
			return errs.Wrap(errs.ErrNetwork, f.drvName, "put", err)
		}
		if modTime.IsZero() {
			modTime = time.Now()
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		parent, ok := f.nodes[cleanDst]
		if !ok || !parent.isDir {
			return errs.Wrap(errs.ErrNotFound, f.drvName, "put", nil)
		}
		f.nodes[target] = &memNode{name: name, isDir: false, modTime: modTime, data: data}
		return nil
	})
}

func (f *FakeDriver) Quota(_ context.Context) (driver.QuotaInfo, error) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	var used int64
	for _, n := range f.nodes {
		used += int64(len(n.data))
	}
	return driver.QuotaInfo{Total: 100 << 30, Used: used}, nil
}

func (f *FakeDriver) Close(_ context.Context) error { return nil }
