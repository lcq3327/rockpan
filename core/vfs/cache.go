package vfs

import (
	"container/list"
	"strings"
	"sync"
	"time"

	"github.com/lcq3327/rockpan/core/driver"
)

const (
	defaultDirCacheMaxDirs    = 2048
	defaultDirCacheMaxEntries = 100000
)

// ProfileTTL 按挂载预设返回目录元数据缓存有效期（对齐设计方案 §23.2：transfer 为 0 不缓存，backup 为 5min，docs 为 10min）。
func ProfileTTL(profile string) time.Duration {
	return LookupProfile(profile).DirCacheTTL
}

type dirCacheItem struct {
	key       string
	entries   []driver.Entry
	byName    map[string]driver.Entry
	expiresAt time.Time
}

type dirCache struct {
	mu           sync.Mutex
	nowFn        func() time.Time
	maxDirs      int
	maxEntries   int
	totalEntries int
	lruList      *list.List
	items        map[string]*list.Element
}

func newDirCache(nowFn func() time.Time) *dirCache {
	return newDirCacheWithLimits(nowFn, defaultDirCacheMaxDirs, defaultDirCacheMaxEntries)
}

func newDirCacheWithLimits(nowFn func() time.Time, maxDirs, maxEntries int) *dirCache {
	if nowFn == nil {
		nowFn = time.Now
	}
	if maxDirs <= 0 {
		maxDirs = defaultDirCacheMaxDirs
	}
	if maxEntries <= 0 {
		maxEntries = defaultDirCacheMaxEntries
	}
	return &dirCache{
		nowFn:      nowFn,
		maxDirs:    maxDirs,
		maxEntries: maxEntries,
		lruList:    list.New(),
		items:      make(map[string]*list.Element),
	}
}

func cacheKey(mountPrefix, cleanRelDir string) string {
	return mountPrefix + "::" + cleanRelDir
}

func (c *dirCache) removeElementLocked(elem *list.Element) {
	if elem == nil {
		return
	}
	it := elem.Value.(*dirCacheItem)
	delete(c.items, it.key)
	c.totalEntries -= len(it.entries)
	if c.totalEntries < 0 {
		c.totalEntries = 0
	}
	c.lruList.Remove(elem)
}

func (c *dirCache) get(mountPrefix, cleanRelDir string) ([]driver.Entry, bool) {
	k := cacheKey(mountPrefix, cleanRelDir)
	now := c.nowFn()

	c.mu.Lock()
	defer c.mu.Unlock()
	elem, ok := c.items[k]
	if !ok {
		return nil, false
	}
	it := elem.Value.(*dirCacheItem)
	if !now.Before(it.expiresAt) {
		c.removeElementLocked(elem)
		return nil, false
	}
	c.lruList.MoveToFront(elem)
	cp := make([]driver.Entry, len(it.entries))
	copy(cp, it.entries)
	return cp, true
}

func (c *dirCache) lookupChild(mountPrefix, cleanParentDir, cloudChildName string) (driver.Entry, bool) {
	k := cacheKey(mountPrefix, cleanParentDir)
	now := c.nowFn()

	c.mu.Lock()
	defer c.mu.Unlock()
	elem, ok := c.items[k]
	if !ok {
		return driver.Entry{}, false
	}
	it := elem.Value.(*dirCacheItem)
	if !now.Before(it.expiresAt) {
		c.removeElementLocked(elem)
		return driver.Entry{}, false
	}
	ent, found := it.byName[cloudChildName]
	if !found {
		return driver.Entry{}, false
	}
	c.lruList.MoveToFront(elem)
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
	k := cacheKey(mountPrefix, cleanRelDir)
	it := &dirCacheItem{
		key:       k,
		entries:   cp,
		byName:    byName,
		expiresAt: c.nowFn().Add(ttl),
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	if existing, ok := c.items[k]; ok {
		c.removeElementLocked(existing)
	}
	elem := c.lruList.PushFront(it)
	c.items[k] = elem
	c.totalEntries += len(cp)

	for c.lruList.Len() > 1 && (c.lruList.Len() > c.maxDirs || c.totalEntries > c.maxEntries) {
		tail := c.lruList.Back()
		if tail == nil {
			break
		}
		c.removeElementLocked(tail)
	}
}

// invalidateSubtree 在写操作后立即清除目标目录及其子树的缓存，确保写后读强一致。
func (c *dirCache) invalidateSubtree(mountPrefix, cleanRelDir string) {
	prefixKey := cacheKey(mountPrefix, cleanRelDir)
	mountAllPrefix := mountPrefix + "::"

	c.mu.Lock()
	defer c.mu.Unlock()
	if cleanRelDir == "/" {
		for k, elem := range c.items {
			if strings.HasPrefix(k, mountAllPrefix) {
				c.removeElementLocked(elem)
			}
		}
		return
	}
	for k, elem := range c.items {
		if k == prefixKey || strings.HasPrefix(k, prefixKey+"/") {
			c.removeElementLocked(elem)
		}
	}
}

func (c *dirCache) invalidateMount(mountPrefix string) {
	c.invalidateSubtree(mountPrefix, "/")
}
