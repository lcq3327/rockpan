package vfs

import (
	"strings"
	"sync"
	"time"

	"github.com/lcq3327/rockpan/core/driver"
)

// ProfileTTL 按挂载预设返回目录元数据缓存有效期（对齐设计方案 §10.2）。
func ProfileTTL(profile string) time.Duration {
	switch strings.ToLower(strings.TrimSpace(profile)) {
	case "docs", "backup":
		return 10 * time.Minute
	case "obsidian":
		return 2 * time.Minute
	case "stream":
		return 60 * time.Second
	default:
		return 60 * time.Second
	}
}

type dirCacheEntry struct {
	entries   []driver.Entry
	expiresAt time.Time
}

type dirCache struct {
	mu    sync.RWMutex
	nowFn func() time.Time
	items map[string]dirCacheEntry
}

func newDirCache(nowFn func() time.Time) *dirCache {
	if nowFn == nil {
		nowFn = time.Now
	}
	return &dirCache{
		nowFn: nowFn,
		items: make(map[string]dirCacheEntry),
	}
}

func cacheKey(mountPrefix, cleanRelDir string) string {
	return mountPrefix + "::" + cleanRelDir
}

func (c *dirCache) get(mountPrefix, cleanRelDir string) ([]driver.Entry, bool) {
	k := cacheKey(mountPrefix, cleanRelDir)
	now := c.nowFn()

	c.mu.RLock()
	item, ok := c.items[k]
	c.mu.RUnlock()
	if !ok {
		return nil, false
	}
	if !now.Before(item.expiresAt) {
		c.mu.Lock()
		if cur, still := c.items[k]; still && !now.Before(cur.expiresAt) {
			delete(c.items, k)
		}
		c.mu.Unlock()
		return nil, false
	}
	cp := make([]driver.Entry, len(item.entries))
	copy(cp, item.entries)
	return cp, true
}

func (c *dirCache) lookupChild(mountPrefix, cleanParentDir, cloudChildName string) (driver.Entry, bool) {
	entries, ok := c.get(mountPrefix, cleanParentDir)
	if !ok {
		return driver.Entry{}, false
	}
	for _, e := range entries {
		if e.Name == cloudChildName {
			return e, true
		}
	}
	return driver.Entry{}, false
}

func (c *dirCache) set(mountPrefix, cleanRelDir string, entries []driver.Entry, ttl time.Duration) {
	if ttl <= 0 {
		return
	}
	cp := make([]driver.Entry, len(entries))
	copy(cp, entries)

	c.mu.Lock()
	c.items[cacheKey(mountPrefix, cleanRelDir)] = dirCacheEntry{
		entries:   cp,
		expiresAt: c.nowFn().Add(ttl),
	}
	c.mu.Unlock()
}

// invalidateSubtree 在写操作后立即清除目标目录及其子树的缓存，确保写后读强一致。
func (c *dirCache) invalidateSubtree(mountPrefix, cleanRelDir string) {
	prefixKey := cacheKey(mountPrefix, cleanRelDir)
	mountAllPrefix := mountPrefix + "::"

	c.mu.Lock()
	defer c.mu.Unlock()
	if cleanRelDir == "/" {
		for k := range c.items {
			if strings.HasPrefix(k, mountAllPrefix) {
				delete(c.items, k)
			}
		}
		return
	}
	for k := range c.items {
		if k == prefixKey || strings.HasPrefix(k, prefixKey+"/") {
			delete(c.items, k)
		}
	}
}

func (c *dirCache) invalidateMount(mountPrefix string) {
	c.invalidateSubtree(mountPrefix, "/")
}
