package vfs

import (
	"container/list"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/guard"
)

const (
	// DefaultReadChunkSize 为统一 VFS 分块预读缓存默认块大小（2 MiB）。
	DefaultReadChunkSize int64 = 2 * 1024 * 1024
	// DefaultReadCacheMaxBytes 为统一 VFS 分块 LRU 缓存默认容量上限（64 MiB）。
	DefaultReadCacheMaxBytes int64 = 64 * 1024 * 1024
	// DefaultReadPrefetchAhead 为连续顺序读时默认异步预读的后续块数量。
	DefaultReadPrefetchAhead = 2
	// DefaultReadLinkTTL 为文件直链在缓存读句柄中的默认有效期。
	DefaultReadLinkTTL = 5 * time.Minute
	// DefaultReadIdleTimeout 为单个分块 Range 拉取空闲超时上限。
	DefaultReadIdleTimeout = 30 * time.Second

	maxConcurrentPrefetches = 6
)

// ChunkCacheConfig 配置 VFS 统一分块 LRU 与预读缓存参数。
type ChunkCacheConfig struct {
	ChunkSize     int64
	MaxBytes      int64
	PrefetchAhead int
	LinkTTL       time.Duration
	IdleTimeout   time.Duration
}

// ChunkCacheStats 报告分块 LRU 缓存占用、命中/淘汰/预读与断线自愈计数。
type ChunkCacheStats struct {
	ChunkSize      int64  `json:"chunk_size"`
	MaxBytes       int64  `json:"max_bytes"`
	UsedBytes      int64  `json:"used_bytes"`
	PrefetchAhead  int    `json:"prefetch_ahead"`
	Hits           uint64 `json:"hits"`
	Misses         uint64 `json:"misses"`
	Evictions      uint64 `json:"evictions"`
	Prefetches     uint64 `json:"prefetches"`
	LinkRefreshes  uint64 `json:"link_refreshes"`
	ChunkRetries   uint64 `json:"chunk_retries"`
	PartialResumes uint64 `json:"partial_resumes"`
}

type readChunkKey struct {
	vfsPath     string
	size        int64
	modTimeNano int64
	hash        string
	chunkIdx    int64
}

type cachedChunk struct {
	key  readChunkKey
	data []byte // 插入后严格不可变，释放锁后安全并发读取
	size int64
}

type readChunkFlight struct {
	done     chan struct{}
	data     []byte
	complete bool
	err      error
}

// ChunkReadCache 为 WinFsp / FUSE / WebDAV 提供跨句柄共享的分块 LRU + singleflight 去重 + 顺序预读缓存。
type ChunkReadCache struct {
	cfg ChunkCacheConfig

	flightMu       sync.Mutex
	flights        map[readChunkKey]*readChunkFlight
	prefetchSem    chan struct{}
	prefetchAhead  atomic.Int32
	linkEpoch      atomic.Uint64
	linkRefreshes  atomic.Uint64
	chunkRetries   atomic.Uint64
	partialResumes atomic.Uint64

	mu         sync.Mutex
	lruList    *list.List
	lruMap     map[readChunkKey]*list.Element
	usedBytes  int64
	hits       uint64
	misses     uint64
	evictions  uint64
	prefetches uint64
}

// NewChunkReadCache 创建带容量上限与并发去重能力的分块读缓存实例。
func NewChunkReadCache(cfg ChunkCacheConfig) *ChunkReadCache {
	if cfg.ChunkSize <= 0 {
		cfg.ChunkSize = DefaultReadChunkSize
	}
	if cfg.MaxBytes <= 0 {
		cfg.MaxBytes = DefaultReadCacheMaxBytes
	}
	if cfg.MaxBytes < cfg.ChunkSize {
		cfg.MaxBytes = cfg.ChunkSize
	}
	if cfg.PrefetchAhead < 0 {
		cfg.PrefetchAhead = 0
	}
	if cfg.LinkTTL <= 0 {
		cfg.LinkTTL = DefaultReadLinkTTL
	}
	if cfg.IdleTimeout <= 0 {
		cfg.IdleTimeout = DefaultReadIdleTimeout
	}
	rc := &ChunkReadCache{
		cfg:         cfg,
		flights:     make(map[readChunkKey]*readChunkFlight),
		prefetchSem: make(chan struct{}, maxConcurrentPrefetches),
		lruList:     list.New(),
		lruMap:      make(map[readChunkKey]*list.Element),
	}
	rc.prefetchAhead.Store(int32(cfg.PrefetchAhead))
	return rc
}

// Reconfigure 热调整分块读缓存容量上限（[16 MiB, 512 MiB]）与顺序预读块数（[0, 8]），缩容时自动淘汰 LRU 尾部。
func (c *ChunkReadCache) Reconfigure(maxBytes int64, prefetchAhead int) {
	if c == nil {
		return
	}
	minBytes := int64(16 * 1024 * 1024)
	if c.cfg.ChunkSize > minBytes {
		minBytes = c.cfg.ChunkSize
	}
	const maxAllowedBytes int64 = 512 * 1024 * 1024
	if maxBytes < minBytes {
		maxBytes = minBytes
	}
	if maxBytes > maxAllowedBytes {
		maxBytes = maxAllowedBytes
	}
	if prefetchAhead < 0 {
		prefetchAhead = 0
	}
	if prefetchAhead > 8 {
		prefetchAhead = 8
	}

	c.mu.Lock()
	c.cfg.MaxBytes = maxBytes
	c.cfg.PrefetchAhead = prefetchAhead
	for c.usedBytes > c.cfg.MaxBytes && c.lruList.Len() > 0 {
		tail := c.lruList.Back()
		if tail == nil {
			break
		}
		c.removeElementLocked(tail)
		c.evictions++
	}
	c.mu.Unlock()
	c.prefetchAhead.Store(int32(prefetchAhead))
}

// Clear 清空全部内存分块缓存并返回释放的字节数。
func (c *ChunkReadCache) Clear() int64 {
	if c == nil {
		return 0
	}
	c.mu.Lock()
	freed := c.usedBytes
	c.lruList = list.New()
	c.lruMap = make(map[readChunkKey]*list.Element)
	c.usedBytes = 0
	c.mu.Unlock()
	return freed
}

// InvalidateAllLinks 递增直链纪元，使全部已打开读句柄在下一次读取时重新签发新鲜直链（适配 Wi-Fi/蜂窝切换与一键自愈）。
func (c *ChunkReadCache) InvalidateAllLinks() {
	if c == nil {
		return
	}
	c.linkEpoch.Add(1)
}

// Stats 返回当前分块读缓存的容量及运行统计快照。
func (c *ChunkReadCache) Stats() ChunkCacheStats {
	if c == nil {
		return ChunkCacheStats{}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return ChunkCacheStats{
		ChunkSize:      c.cfg.ChunkSize,
		MaxBytes:       c.cfg.MaxBytes,
		UsedBytes:      c.usedBytes,
		PrefetchAhead:  int(c.prefetchAhead.Load()),
		Hits:           c.hits,
		Misses:         c.misses,
		Evictions:      c.evictions,
		Prefetches:     c.prefetches,
		LinkRefreshes:  c.linkRefreshes.Load(),
		ChunkRetries:   c.chunkRetries.Load(),
		PartialResumes: c.partialResumes.Load(),
	}
}

// InvalidatePath 淘汰指定虚拟路径的全部缓存分块，确保写后读一致。
func (c *ChunkReadCache) InvalidatePath(vfsPath string) {
	if c == nil {
		return
	}
	clean := cleanVFSPath(vfsPath)
	c.mu.Lock()
	defer c.mu.Unlock()
	for k, elem := range c.lruMap {
		if k.vfsPath == clean {
			c.removeElementLocked(elem)
		}
	}
}

// InvalidatePrefix 淘汰指定挂载点前缀下的全部缓存分块。
func (c *ChunkReadCache) InvalidatePrefix(mountPrefix string) {
	if c == nil {
		return
	}
	mp := cleanVFSPath(mountPrefix)
	sub := mp + "/"
	c.mu.Lock()
	defer c.mu.Unlock()
	for k, elem := range c.lruMap {
		if k.vfsPath == mp || strings.HasPrefix(k.vfsPath, sub) {
			c.removeElementLocked(elem)
		}
	}
}

func (c *ChunkReadCache) removeElementLocked(elem *list.Element) {
	if elem == nil {
		return
	}
	blk := elem.Value.(*cachedChunk)
	delete(c.lruMap, blk.key)
	c.usedBytes -= blk.size
	if c.usedBytes < 0 {
		c.usedBytes = 0
	}
	c.lruList.Remove(elem)
}

func (c *ChunkReadCache) get(key readChunkKey) ([]byte, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	elem, ok := c.lruMap[key]
	if !ok {
		return nil, false
	}
	c.lruList.MoveToFront(elem)
	c.hits++
	return elem.Value.(*cachedChunk).data, true
}

func (c *ChunkReadCache) has(key readChunkKey) bool {
	c.mu.Lock()
	_, ok := c.lruMap[key]
	c.mu.Unlock()
	return ok
}

func (c *ChunkReadCache) put(key readChunkKey, data []byte) {
	sz := int64(len(data))
	if sz <= 0 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if sz > c.cfg.MaxBytes {
		return
	}
	if existing, ok := c.lruMap[key]; ok {
		c.removeElementLocked(existing)
	}
	for c.usedBytes+sz > c.cfg.MaxBytes && c.lruList.Len() > 0 {
		tail := c.lruList.Back()
		if tail == nil {
			break
		}
		c.removeElementLocked(tail)
		c.evictions++
	}
	if c.usedBytes+sz > c.cfg.MaxBytes {
		return
	}
	elem := c.lruList.PushFront(&cachedChunk{
		key:  key,
		data: data,
		size: sz,
	})
	c.lruMap[key] = elem
	c.usedBytes += sz
}

// CachedFileReader 封装单一虚拟文件的分块 LRU 读、直链续期与顺序预读状态。
type CachedFileReader struct {
	vfs         *VFS
	cache       *ChunkReadCache
	vfsPath     string
	modTimeNano int64
	hash        string

	size atomic.Int64

	linkMu      sync.Mutex
	link        *driver.ResolvedLink
	linkEpoch   uint64
	linkExpires time.Time

	seqMu        sync.Mutex
	lastChunkIdx int64
	seqStreak    int
	hasReadChunk bool

	closed atomic.Bool
}

// NewCachedFileReader 为指定 VFS 文件创建带共享分块 LRU、singleflight 与自动直链续期的随机读句柄。
func (v *VFS) NewCachedFileReader(vfsPath string, ent driver.Entry) *CachedFileReader {
	clean := cleanVFSPath(vfsPath)
	c := v.readCache
	if c == nil {
		c = NewChunkReadCache(ChunkCacheConfig{})
	}
	r := &CachedFileReader{
		vfs:         v,
		cache:       c,
		vfsPath:     clean,
		modTimeNano: ent.ModTime.UnixNano(),
		hash:        ent.Hash,
	}
	r.size.Store(ent.Size)
	return r
}

// Size 返回当前已知文件总字节数。
func (r *CachedFileReader) Size() int64 {
	return r.size.Load()
}

// EnsureSize 在静态元数据大小为 0 时主动解析一次直链以补齐真实 ContentLength。
func (r *CachedFileReader) EnsureSize(ctx context.Context) int64 {
	if sz := r.size.Load(); sz > 0 {
		return sz
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if _, _, err := r.getOrResolveLink(ctx, false); err != nil {
		return r.size.Load()
	}
	return r.size.Load()
}

// Close 标记读句柄关闭（保留全局热分块以加速相邻重开）。
func (r *CachedFileReader) Close() error {
	r.closed.Store(true)
	return nil
}

func (r *CachedFileReader) chunkKey(chunkIdx int64) readChunkKey {
	return readChunkKey{
		vfsPath:     r.vfsPath,
		size:        r.size.Load(),
		modTimeNano: r.modTimeNano,
		hash:        r.hash,
		chunkIdx:    chunkIdx,
	}
}

func (r *CachedFileReader) getOrResolveLink(ctx context.Context, forceRefresh bool) (*driver.ResolvedLink, bool, error) {
	now := time.Now()
	curEpoch := r.cache.linkEpoch.Load()
	r.linkMu.Lock()
	defer r.linkMu.Unlock()

	hadLink := r.link != nil
	epochChanged := hadLink && r.linkEpoch != curEpoch
	if !forceRefresh && hadLink && !epochChanged && now.Before(r.linkExpires) {
		return r.link, true, nil
	}
	if forceRefresh || epochChanged {
		r.link = nil
		r.linkExpires = time.Time{}
	}

	metaCtx, cancel := context.WithTimeout(ctx, r.cache.cfg.IdleTimeout)
	defer cancel()
	lk, _, err := r.vfs.ResolveLink(metaCtx, r.vfsPath, nil)
	if err != nil {
		return nil, false, err
	}
	if lk.ContentLength > 0 {
		r.size.Store(lk.ContentLength)
	}
	r.link = lk
	r.linkEpoch = curEpoch
	r.linkExpires = time.Now().Add(r.cache.cfg.LinkTTL)
	if forceRefresh || epochChanged {
		r.cache.linkRefreshes.Add(1)
	}
	return lk, false, nil
}

// ReadAt 在任意 64 位偏移读取数据：命中分块 LRU 零网络请求，并发同块请求合并，连续读自动异步预读。
func (r *CachedFileReader) ReadAt(ctx context.Context, p []byte, offset int64) (int, error) {
	if offset < 0 {
		return 0, errs.WrapWithDetail(errs.ErrNotSupported, "vfs", "read_at", "negative_offset", "读取偏移不能为负数", nil)
	}
	if len(p) == 0 {
		return 0, nil
	}
	if ctx == nil {
		ctx = context.Background()
	}

	fileSize := r.size.Load()
	if fileSize == 0 {
		// 若静态属性为 0 仍确认一次是否确实为空文件。
		return 0, io.EOF
	}
	if fileSize > 0 && offset >= fileSize {
		return 0, io.EOF
	}

	chunkSize := r.cache.cfg.ChunkSize
	totalCopied := 0

	for totalCopied < len(p) {
		curOff := offset + int64(totalCopied)
		fileSize = r.size.Load()
		if fileSize > 0 && curOff >= fileSize {
			if totalCopied > 0 {
				return totalCopied, nil
			}
			return 0, io.EOF
		}

		chunkIdx := curOff / chunkSize
		blk, _, err := r.getOrFetchChunk(ctx, chunkIdx)
		if err != nil {
			if totalCopied > 0 {
				return totalCopied, nil
			}
			return 0, err
		}

		chunkStart := chunkIdx * chunkSize
		inStart := curOff - chunkStart
		wantRemain := len(p) - totalCopied
		if fileSize > 0 {
			if fileRemain := fileSize - curOff; int64(wantRemain) > fileRemain {
				wantRemain = int(fileRemain)
			}
		}

		// 上游返回短分块且未覆盖当前偏移时，直接回退精确偏移 Range 读取保证结果完整。
		if int64(len(blk)) <= inStart {
			direct, dErr := r.readDirectRange(ctx, curOff, int64(wantRemain))
			if dErr != nil {
				if errors.Is(dErr, io.EOF) {
					if totalCopied > 0 {
						return totalCopied, nil
					}
					return 0, io.EOF
				}
				if totalCopied > 0 {
					return totalCopied, nil
				}
				return 0, dErr
			}
			if len(direct) == 0 {
				break
			}
			n := copy(p[totalCopied:], direct)
			totalCopied += n
			if int64(len(direct)) < int64(wantRemain) {
				break
			}
			continue
		}

		inEnd := int64(len(blk))
		if inStart+int64(wantRemain) < inEnd {
			inEnd = inStart + int64(wantRemain)
		}
		n := copy(p[totalCopied:], blk[inStart:inEnd])
		totalCopied += n

		r.maybePrefetch(chunkIdx)

		if int64(len(blk)) < chunkSize {
			// 当前块不足整块，若文件未结束但上游仅返回短分片，停止在本轮避免空转重试。
			if fileSize <= 0 || chunkStart+int64(len(blk)) >= fileSize {
				break
			}
			if inEnd == int64(len(blk)) && totalCopied < len(p) {
				continue
			}
		}
	}

	if totalCopied == 0 {
		return 0, io.EOF
	}
	return totalCopied, nil
}

func (r *CachedFileReader) getOrFetchChunk(reqCtx context.Context, chunkIdx int64) ([]byte, bool, error) {
	key := r.chunkKey(chunkIdx)
	if data, hit := r.cache.get(key); hit {
		return data, true, nil
	}

	c := r.cache
	c.flightMu.Lock()
	if data, hit := c.get(key); hit {
		c.flightMu.Unlock()
		return data, true, nil
	}
	call, inFlight := c.flights[key]
	if !inFlight {
		c.mu.Lock()
		c.misses++
		c.mu.Unlock()

		call = &readChunkFlight{done: make(chan struct{})}
		c.flights[key] = call
		c.flightMu.Unlock()

		fetchCtx, cancel := context.WithTimeout(context.Background(), c.cfg.IdleTimeout)
		go func() {
			defer cancel()
			data, complete, err := r.fetchChunkUpstream(fetchCtx, chunkIdx)
			if err == nil && complete && len(data) > 0 {
				c.put(r.chunkKey(chunkIdx), data)
			}
			c.flightMu.Lock()
			call.data = data
			call.complete = complete
			call.err = err
			delete(c.flights, key)
			close(call.done)
			c.flightMu.Unlock()
		}()
	} else {
		c.flightMu.Unlock()
	}

	select {
	case <-call.done:
		if call.err != nil {
			return nil, false, call.err
		}
		return call.data, call.complete, nil
	case <-reqCtx.Done():
		return nil, false, errs.Wrap(errs.ErrCanceled, "vfs_chunk_cache", "read_chunk", reqCtx.Err())
	}
}

func (r *CachedFileReader) fetchChunkUpstream(ctx context.Context, chunkIdx int64) ([]byte, bool, error) {
	chunkStart := chunkIdx * r.cache.cfg.ChunkSize
	fileSize := r.size.Load()
	if fileSize > 0 && chunkStart >= fileSize {
		return nil, false, io.EOF
	}
	expectedLen := r.cache.cfg.ChunkSize
	if fileSize > 0 && fileSize-chunkStart < expectedLen {
		expectedLen = fileSize - chunkStart
	}

	lk, fromCache, err := r.getOrResolveLink(ctx, false)
	if err != nil {
		return nil, false, err
	}
	data, complete, readErr := r.readChunkWithLink(ctx, lk, chunkStart, expectedLen)
	if readErr == nil {
		return data, complete, nil
	}
	if ctx.Err() != nil {
		return nil, false, readErr
	}
	if fromCache && shouldRefreshReadLink(readErr) {
		// 缓存直链失效或返回 401/403/404/提前 EOF 时强制重新解析直链重试一次。
		freshLk, _, refreshErr := r.getOrResolveLink(ctx, true)
		if refreshErr != nil {
			return nil, false, readErr
		}
		r.cache.chunkRetries.Add(1)
		return r.readChunkWithLink(ctx, freshLk, chunkStart, expectedLen)
	}
	if !fromCache && shouldRetryFreshLinkError(readErr) {
		// 新签直链遭遇瞬时 CDN 抖动/403/5xx 时退避 120ms 并重新签发一次直链。
		if !sleepWithCtx(ctx, 120*time.Millisecond) {
			return nil, false, readErr
		}
		freshLk, _, refreshErr := r.getOrResolveLink(ctx, true)
		if refreshErr != nil {
			return nil, false, readErr
		}
		r.cache.chunkRetries.Add(1)
		return r.readChunkWithLink(ctx, freshLk, chunkStart, expectedLen)
	}
	return nil, false, readErr
}

func (r *CachedFileReader) readDirectRange(ctx context.Context, start, length int64) ([]byte, error) {
	if length <= 0 {
		return nil, nil
	}
	lk, fromCache, err := r.getOrResolveLink(ctx, false)
	if err != nil {
		return nil, err
	}
	data, _, readErr := r.readChunkWithLink(ctx, lk, start, length)
	if readErr == nil {
		return data, nil
	}
	if ctx.Err() != nil {
		return nil, readErr
	}
	if fromCache && shouldRefreshReadLink(readErr) {
		freshLk, _, refreshErr := r.getOrResolveLink(ctx, true)
		if refreshErr != nil {
			return nil, readErr
		}
		r.cache.chunkRetries.Add(1)
		data, _, retryErr := r.readChunkWithLink(ctx, freshLk, start, length)
		return data, retryErr
	}
	if !fromCache && shouldRetryFreshLinkError(readErr) {
		if !sleepWithCtx(ctx, 120*time.Millisecond) {
			return nil, readErr
		}
		freshLk, _, refreshErr := r.getOrResolveLink(ctx, true)
		if refreshErr != nil {
			return nil, readErr
		}
		r.cache.chunkRetries.Add(1)
		data, _, retryErr := r.readChunkWithLink(ctx, freshLk, start, length)
		return data, retryErr
	}
	return nil, readErr
}

func (r *CachedFileReader) readChunkOnce(ctx context.Context, lk *driver.ResolvedLink, dst []byte, start int64) (int, error) {
	streamCtx, streamCancel := context.WithCancel(ctx)
	defer streamCancel()

	var setupMu sync.Mutex
	setupTimedOut := false
	setupTimer := time.AfterFunc(r.cache.cfg.IdleTimeout, func() {
		setupMu.Lock()
		setupTimedOut = true
		setupMu.Unlock()
		streamCancel()
	})
	rc, err := lk.OpenRange(streamCtx, start, int64(len(dst)))
	setupTimer.Stop()
	if err != nil {
		setupMu.Lock()
		timedOut := setupTimedOut
		setupMu.Unlock()
		if timedOut {
			return 0, errs.WrapWithDetail(errs.ErrNetwork, "vfs_chunk_cache", "open_range", "idle_timeout", "分块连接建立空闲超时", context.DeadlineExceeded)
		}
		return 0, err
	}

	idleRC := guard.NewIdleTimeoutReadCloser(rc, streamCancel, "vfs_chunk_cache", r.cache.cfg.IdleTimeout)
	defer idleRC.Close()

	return io.ReadFull(io.LimitReader(idleRC, int64(len(dst))), dst)
}

func (r *CachedFileReader) readChunkWithLink(ctx context.Context, lk *driver.ResolvedLink, start, expectedLen int64) ([]byte, bool, error) {
	if lk == nil || lk.OpenRange == nil {
		return nil, false, errs.WrapWithDetail(errs.ErrNotSupported, "vfs_chunk_cache", "read_chunk", "nil_open_range", "驱动未提供 Range 读取能力", nil)
	}
	if expectedLen <= 0 {
		return []byte{}, true, nil
	}

	buf := make([]byte, expectedLen)
	n, readErr := r.readChunkOnce(ctx, lk, buf, start)
	if readErr != nil {
		fileSize := r.size.Load()
		if n > 0 && int64(n) < expectedLen && ctx.Err() == nil && isMidStreamDisconnectErr(readErr, fileSize, start+int64(n)) {
			remStart := start + int64(n)
			resumeLk := lk
			if freshLk, _, fErr := r.getOrResolveLink(ctx, true); fErr == nil && freshLk != nil && freshLk.OpenRange != nil {
				resumeLk = freshLk
			}
			r.cache.partialResumes.Add(1)
			n2, contErr := r.readChunkOnce(ctx, resumeLk, buf[n:], remStart)
			total := n + n2
			if contErr == nil && int64(total) == expectedLen {
				return buf, true, nil
			}
			if total > 0 {
				return buf[:total], false, nil
			}
			return nil, false, contErr
		}
		if errors.Is(readErr, io.EOF) || errors.Is(readErr, io.ErrUnexpectedEOF) {
			if n > 0 {
				// 兼容部分短返回模拟或上游单次响应上限，不写入 LRU 缓存以避免覆盖不完整块。
				return buf[:n], false, nil
			}
			return nil, false, io.EOF
		}
		return nil, false, readErr
	}
	if int64(n) < expectedLen {
		return buf[:n], false, nil
	}
	return buf, true, nil
}

func shouldRefreshReadLink(err error) bool {
	if err == nil {
		return false
	}
	return errors.Is(err, errs.ErrTokenExpired) ||
		errors.Is(err, errs.ErrNeedRelogin) ||
		errors.Is(err, errs.ErrPermission) ||
		errors.Is(err, errs.ErrNotFound) ||
		errors.Is(err, errs.ErrNetwork) ||
		errors.Is(err, io.EOF)
}

func shouldRetryFreshLinkError(err error) bool {
	if err == nil {
		return false
	}
	return errors.Is(err, errs.ErrNetwork) ||
		errors.Is(err, errs.ErrTokenExpired) ||
		errors.Is(err, io.ErrUnexpectedEOF)
}

func isMidStreamDisconnectErr(err error, fileSize, readEnd int64) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, io.ErrUnexpectedEOF) {
		return fileSize > 0 && readEnd < fileSize
	}
	if errors.Is(err, errs.ErrNetwork) ||
		errors.Is(err, syscall.ECONNRESET) ||
		errors.Is(err, syscall.EPIPE) {
		return true
	}
	low := strings.ToLower(err.Error())
	return strings.Contains(low, "wsarecv") ||
		strings.Contains(low, "connection reset") ||
		strings.Contains(low, "broken pipe") ||
		strings.Contains(low, "forcibly closed")
}

func sleepWithCtx(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

func (r *CachedFileReader) maybePrefetch(chunkIdx int64) {
	pfAhead := int(r.cache.prefetchAhead.Load())
	if r.closed.Load() || pfAhead <= 0 {
		return
	}
	r.seqMu.Lock()
	if !r.hasReadChunk {
		r.hasReadChunk = true
		r.lastChunkIdx = chunkIdx
		r.seqStreak = 0
		r.seqMu.Unlock()
		return
	}
	if chunkIdx == r.lastChunkIdx+1 {
		r.seqStreak++
		r.lastChunkIdx = chunkIdx
	} else if chunkIdx != r.lastChunkIdx {
		r.seqStreak = 0
		r.lastChunkIdx = chunkIdx
	}
	streak := r.seqStreak
	r.seqMu.Unlock()

	if streak < 1 {
		return
	}
	ahead := 1
	if streak >= 2 && pfAhead >= 2 {
		ahead = pfAhead
	}
	fileSize := r.size.Load()
	for i := 1; i <= ahead; i++ {
		nextIdx := chunkIdx + int64(i)
		if fileSize > 0 && nextIdx*r.cache.cfg.ChunkSize >= fileSize {
			break
		}
		r.spawnPrefetch(nextIdx)
	}
}

func (r *CachedFileReader) spawnPrefetch(chunkIdx int64) {
	c := r.cache
	key := r.chunkKey(chunkIdx)
	if c.has(key) {
		return
	}
	c.flightMu.Lock()
	_, inFlight := c.flights[key]
	if inFlight {
		c.flightMu.Unlock()
		return
	}
	select {
	case c.prefetchSem <- struct{}{}:
	default:
		c.flightMu.Unlock()
		return
	}
	call := &readChunkFlight{done: make(chan struct{})}
	c.flights[key] = call
	c.flightMu.Unlock()

	c.mu.Lock()
	c.prefetches++
	c.mu.Unlock()

	go func() {
		defer func() { <-c.prefetchSem }()
		ctx, cancel := context.WithTimeout(context.Background(), c.cfg.IdleTimeout)
		defer cancel()

		var (
			data     []byte
			complete bool
			err      error
		)
		if !r.closed.Load() {
			data, complete, err = r.fetchChunkUpstream(ctx, chunkIdx)
			if err == nil && complete && len(data) > 0 {
				c.put(r.chunkKey(chunkIdx), data)
			}
		} else {
			err = fmt.Errorf("reader closed")
		}

		c.flightMu.Lock()
		call.data = data
		call.complete = complete
		call.err = err
		delete(c.flights, key)
		close(call.done)
		c.flightMu.Unlock()
	}()
}
