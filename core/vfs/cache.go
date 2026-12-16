package vfs

import (
	"strings"
	"sync"
	"time"

	"github.com/lcq3327/rockpan/core/driver"
)

// ProfileTTL 按挂载预设返回目录元数据缓存有效期（对齐设计方案 §23.2：transfer 为 0 不缓存，backup 为 5min，docs 为 10min）。
func ProfileTTL(profile string) time.Duration {
	return LookupProfile(profile).DirCacheTTL
}

type dirCacheEntry struct {
	entries   []driver.Entry
	byName    map[string]driver.Entry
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
	k := cacheKey(mountPrefix, cleanParentDir)
	now := c.nowFn()

	c.mu.RLock()
	item, ok := c.items[k]
	if !ok {
		c.mu.RUnlock()
		return driver.Entry{}, false
	}
	if !now.Before(item.expiresAt) {
		c.mu.RUnlock()
		c.mu.Lock()
		if cur, still := c.items[k]; still && !now.Before(cur.expiresAt) {
			delete(c.items, k)
		}
		c.mu.Unlock()
		return driver.Entry{}, false
	}
	ent, found := item.byName[cloudChildName]
	c.mu.RUnlock()
	if !found {
		return driver.Entry{}, false
	}
	return ent, true
}

func (c *dirCache) set(mountPrefix, cleanRelDir string, entries []driver.Entry, ttl time.Duration) {
	if ttl <= 0 {
		return
	}
	cp := make([]driver.Entry, len(entries))
	copy(cp, entries)
	byName := make(map[string]driver.Entry, len(cp))
	for _, e := range cp {
		if _, exists := byName[e.Name]; !exists {
			byName[e.Name] = e
		}
	}

	c.mu.Lock()
	c.items[cacheKey(mountPrefix, cleanRelDir)] = dirCacheEntry{
		entries:   cp,
		byName:    byName,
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
