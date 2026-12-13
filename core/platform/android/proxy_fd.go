package android

import (
	"container/list"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/guard"
	"github.com/lcq3327/rockpan/core/vault"
	"github.com/lcq3327/rockpan/core/vfs"
)

const (
	// ProxyFDBlockSize 为 Android ProxyFD 分块 Range 缓存固定块大小（2 MiB）。
	ProxyFDBlockSize = 2 * 1024 * 1024
	// ProxyFDCacheCapBytes 为 Android ProxyFD 全局 LRU 缓存容量上限（32 MiB）。
	ProxyFDCacheCapBytes = 32 * 1024 * 1024
	// ProxyFDAuthHeader 为本机回环 ProxyFD 二进制端点请求头名。
	ProxyFDAuthHeader = "X-RockPan-Proxy-Auth"

	proxyLinkCacheTTL = 5 * time.Minute
)

// ProxyFDConfig 配置 Android ProxyFD 分块 LRU Range 缓存参数（S7-01 实现）。
type ProxyFDConfig struct {
	BlockSize     int64
	CacheCapBytes int64
	ListenAddr    string
	IdleTimeout   time.Duration
}

// ProxyOpenResult 返回供 Android StorageManager.openProxyFileDescriptor 使用的会话元数据与回环 Range 端点。
type ProxyOpenResult struct {
	HandleID   string `json:"hid"`
	DocID      string `json:"id"`
	Name       string `json:"n"`
	MIME       string `json:"m"`
	Size       int64  `json:"sz"`
	MTimeMs    int64  `json:"mt"`
	BlockSize  int64  `json:"bs"`
	ReadURL    string `json:"read_url"`
	AuthHeader string `json:"auth_hdr"`
	AuthCode   string `json:"auth_tok"`
}

// ProxyStats 描述当前 ProxyFD LRU 缓存占用、活跃句柄数及命中统计。
type ProxyStats struct {
	BlockSize     int64  `json:"block_size"`
	CacheCapBytes int64  `json:"cache_cap_bytes"`
	UsedBytes     int64  `json:"used_bytes"`
	ActiveHandles int    `json:"active_handles"`
	Hits          uint64 `json:"hits"`
	Misses        uint64 `json:"misses"`
	Evictions     uint64 `json:"evictions"`
}

type blockCacheKey struct {
	docID    string
	size     int64
	mtimeMs  int64
	hash     string
	blockIdx int64
}

type lruBlock struct {
	key  blockCacheKey
	data []byte // 插入缓存后保持严格不可变，释放锁后切片写回无竞态
	size int64
}

type blockFlight struct {
	done chan struct{}
	data []byte
	err  error
}

type proxyHandle struct {
	id      string
	docID   string
	name    string
	mime    string
	size    int64
	mtimeMs int64
	hash    string

	linkMu      sync.Mutex
	cachedLink  *driver.ResolvedLink
	linkExpires time.Time
}

func (h *proxyHandle) getOrResolveLink(ctx context.Context, vfsInst *vfs.VFS, forceRefresh bool) (*driver.ResolvedLink, bool, error) {
	now := time.Now()
	h.linkMu.Lock()
	defer h.linkMu.Unlock()

	if !forceRefresh && h.cachedLink != nil && now.Before(h.linkExpires) {
		return h.cachedLink, true, nil
	}
	if forceRefresh {
		h.cachedLink = nil
		h.linkExpires = time.Time{}
	}

	metaCtx, cancel := context.WithTimeout(ctx, metaOpTimeout)
	defer cancel()
	lk, _, err := vfsInst.ResolveLink(metaCtx, h.docID, nil)
	if err != nil {
		return nil, false, err
	}
	h.cachedLink = lk
	h.linkExpires = time.Now().Add(proxyLinkCacheTTL)
	return lk, false, nil
}

// ProxyFDManager 管理只读 ProxyFD 会话与 2 MiB 分块 / 32 MiB LRU Range 缓存。
type ProxyFDManager struct {
	vfs *vfs.VFS
	cfg ProxyFDConfig

	mu         sync.RWMutex
	started    bool
	closed     bool
	ln         net.Listener
	httpSrv    *http.Server
	serveDone  chan struct{}
	authCode   string
	baseCtx    context.Context
	baseCancel context.CancelFunc
	handles    map[string]*proxyHandle

	fetchWG sync.WaitGroup

	flightMu sync.Mutex
	flights  map[blockCacheKey]*blockFlight

	cacheMu     sync.Mutex
	cacheClosed bool
	lruList     *list.List
	lruMap      map[blockCacheKey]*list.Element
	usedBytes   int64
	hits        uint64
	misses      uint64
	evictions   uint64
}

// NewProxyFDManager 初始化只读 ProxyFD 缓存管理器配置边界。
func NewProxyFDManager(vfsInst *vfs.VFS, cfg ProxyFDConfig) *ProxyFDManager {
	if cfg.BlockSize <= 0 {
		cfg.BlockSize = ProxyFDBlockSize
	}
	if cfg.CacheCapBytes <= 0 {
		cfg.CacheCapBytes = ProxyFDCacheCapBytes
	}
	if cfg.CacheCapBytes < cfg.BlockSize {
		cfg.CacheCapBytes = cfg.BlockSize
	}
	if strings.TrimSpace(cfg.ListenAddr) == "" {
		cfg.ListenAddr = "127.0.0.1:0"
	} else {
		cfg.ListenAddr = strings.TrimSpace(cfg.ListenAddr)
	}
	if cfg.IdleTimeout <= 0 {
		cfg.IdleTimeout = streamIdleMax
	}
	return &ProxyFDManager{
		vfs:     vfsInst,
		cfg:     cfg,
		handles: make(map[string]*proxyHandle),
		flights: make(map[blockCacheKey]*blockFlight),
		lruList: list.New(),
		lruMap:  make(map[blockCacheKey]*list.Element),
	}
}

// Start 显式启动内部本机回环二进制 Range 服务端（幂等；若未手动调用则首次 Open 自动按需拉起）。
func (m *ProxyFDManager) Start() error {
	if m == nil {
		return errs.WrapWithDetail(errs.ErrNotSupported, "android", "proxy_start", "nil_manager", "ProxyFD 管理器未初始化", nil)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.ensureStartedLocked()
}

// Addr 返回当前回环 Range 服务监听的 host:port（未启动或已关闭时返回空串）。
func (m *ProxyFDManager) Addr() string {
	if m == nil {
		return ""
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.ln == nil || m.closed {
		return ""
	}
	return m.ln.Addr().String()
}

func (m *ProxyFDManager) ensureStartedLocked() error {
	if m.closed {
		return errs.WrapWithDetail(errs.ErrCanceled, "android", "proxy_start", "manager_closed", "ProxyFD 管理器已关闭", nil)
	}
	if m.started && m.ln != nil {
		return nil
	}
	if err := validateLoopbackListenAddr(m.cfg.ListenAddr); err != nil {
		return err
	}

	authBytes := make([]byte, 32)
	if _, err := rand.Read(authBytes); err != nil {
		return errs.Wrap(errs.ErrNetwork, "android", "proxy_start", err)
	}
	authCode := hex.EncodeToString(authBytes)

	ln, err := net.Listen("tcp", m.cfg.ListenAddr)
	if err != nil {
		return errs.WrapWithDetail(errs.ErrNetwork, "android", "proxy_start", "listen_failed", "无法启动 ProxyFD 回环监听", err)
	}

	baseCtx, baseCancel := context.WithCancel(context.Background())
	srv := &http.Server{
		Handler:           http.HandlerFunc(m.serveHTTP),
		ReadHeaderTimeout: 15 * time.Second,
	}
	serveDone := make(chan struct{})

	m.started = true
	m.ln = ln
	m.httpSrv = srv
	m.serveDone = serveDone
	m.authCode = authCode
	m.baseCtx = baseCtx
	m.baseCancel = baseCancel

	go func() {
		defer close(serveDone)
		_ = srv.Serve(ln)
	}()
	return nil
}

// Open 为指定 VFS 文档分配只读 ProxyFD 会话与本机 Range 读取端点。
func (m *ProxyFDManager) Open(ctx context.Context, rawDocID string) (ProxyOpenResult, error) {
	if m == nil || m.vfs == nil {
		return ProxyOpenResult{}, errs.WrapWithDetail(errs.ErrNotSupported, "android", "proxy_open", "proxy_fd_uninit", "ProxyFD 管理器尚未初始化", nil)
	}
	if ctx == nil {
		return ProxyOpenResult{}, errs.WrapWithDetail(errs.ErrCanceled, "android", "proxy_open", "nil_ctx", "禁止传入 nil context", nil)
	}
	if m.isClosed() {
		return ProxyOpenResult{}, errs.WrapWithDetail(errs.ErrCanceled, "android", "proxy_open", "manager_closed", "ProxyFD 管理器已关闭", nil)
	}

	cleanID := normalizeDocPath(rawDocID)
	if cleanID == "/" {
		return ProxyOpenResult{}, errs.Wrap(errs.ErrIsDir, "android", "proxy_open", nil)
	}

	ent, err := m.vfs.Stat(ctx, cleanID)
	if err != nil {
		return ProxyOpenResult{}, err
	}
	if ent.IsDir {
		return ProxyOpenResult{}, errs.Wrap(errs.ErrIsDir, "android", "proxy_open", nil)
	}
	if ent.Size < 0 {
		return ProxyOpenResult{}, errs.WrapWithDetail(errs.ErrNotSupported, "android", "proxy_open", "unknown_size", "文件长度未知，降级回退顺序流管道", nil)
	}

	hidBytes := make([]byte, 16)
	if _, err := rand.Read(hidBytes); err != nil {
		return ProxyOpenResult{}, errs.Wrap(errs.ErrNetwork, "android", "proxy_open", err)
	}
	hid := hex.EncodeToString(hidBytes)
	mtimeMs := ent.ModTime.UnixMilli()
	mimeType := detectFileMIME(ent.Name)

	m.mu.Lock()
	if err := m.ensureStartedLocked(); err != nil {
		m.mu.Unlock()
		return ProxyOpenResult{}, err
	}
	h := &proxyHandle{
		id:      hid,
		docID:   cleanID,
		name:    ent.Name,
		mime:    mimeType,
		size:    ent.Size,
		mtimeMs: mtimeMs,
		hash:    ent.Hash,
	}
	m.handles[hid] = h
	addr := m.ln.Addr().String()
	authCode := m.authCode
	blockSize := m.cfg.BlockSize
	m.mu.Unlock()

	return ProxyOpenResult{
		HandleID:   hid,
		DocID:      cleanID,
		Name:       ent.Name,
		MIME:       mimeType,
		Size:       ent.Size,
		MTimeMs:    mtimeMs,
		BlockSize:  blockSize,
		ReadURL:    fmt.Sprintf("http://%s/pfd/%s", addr, hid),
		AuthHeader: ProxyFDAuthHeader,
		AuthCode:   authCode,
	}, nil
}

// Release 释放指定 ProxyFD 句柄（幂等；保留全局 LRU 热块以加速相邻重开）。
func (m *ProxyFDManager) Release(handleID string) error {
	if m == nil {
		return nil
	}
	hid := strings.TrimSpace(handleID)
	if hid == "" {
		return nil
	}
	m.mu.Lock()
	delete(m.handles, hid)
	m.mu.Unlock()
	return nil
}

// Stats 返回当前 ProxyFD LRU 缓存容量与活跃句柄统计快照。
func (m *ProxyFDManager) Stats() ProxyStats {
	if m == nil {
		return ProxyStats{
			BlockSize:     ProxyFDBlockSize,
			CacheCapBytes: ProxyFDCacheCapBytes,
		}
	}
	m.mu.RLock()
	blockSize := m.cfg.BlockSize
	capBytes := m.cfg.CacheCapBytes
	activeHandles := len(m.handles)
	m.mu.RUnlock()

	m.cacheMu.Lock()
	usedBytes := m.usedBytes
	hits := m.hits
	misses := m.misses
	evictions := m.evictions
	m.cacheMu.Unlock()

	return ProxyStats{
		BlockSize:     blockSize,
		CacheCapBytes: capBytes,
		UsedBytes:     usedBytes,
		ActiveHandles: activeHandles,
		Hits:          hits,
		Misses:        misses,
		Evictions:     evictions,
	}
}

// Close 优雅停止内部回环 ProxyFD HTTP 服务、等待在途拉取协程退出并释放全部缓存与句柄。
func (m *ProxyFDManager) Close() error {
	if m == nil {
		return nil
	}

	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return nil
	}
	m.closed = true
	m.started = false
	srv := m.httpSrv
	serveDone := m.serveDone
	baseCancel := m.baseCancel
	m.httpSrv = nil
	m.ln = nil
	m.serveDone = nil
	m.baseCancel = nil
	m.authCode = ""
	clear(m.handles)
	m.mu.Unlock()

	if baseCancel != nil {
		baseCancel()
	}

	var closeErr error
	if srv != nil {
		srv.SetKeepAlivesEnabled(false)
		shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		closeErr = srv.Shutdown(shutCtx)
		cancel()
		if closeErr != nil {
			_ = srv.Close()
		}
		if serveDone != nil {
			<-serveDone
		}
	}

	m.fetchWG.Wait()

	m.cacheMu.Lock()
	m.cacheClosed = true
	if m.lruList != nil {
		m.lruList.Init()
	}
	clear(m.lruMap)
	m.usedBytes = 0
	m.cacheMu.Unlock()

	return closeErr
}

func (m *ProxyFDManager) isClosed() bool {
	m.mu.RLock()
	closed := m.closed
	m.mu.RUnlock()
	return closed
}

func (m *ProxyFDManager) lookupRequestAuthAndHandle(hid string) (*proxyHandle, string, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.closed || m.authCode == "" {
		return nil, "", false
	}
	return m.handles[hid], m.authCode, true
}

func (m *ProxyFDManager) authorizeRequest(r *http.Request) (string, bool) {
	if !isProxyAllowedHost(r.Host) {
		return "", false
	}
	if strings.TrimSpace(r.Header.Get("Origin")) != "" {
		return "", false
	}
	m.mu.RLock()
	closed := m.closed
	expectedAuth := m.authCode
	m.mu.RUnlock()
	if closed || expectedAuth == "" {
		return "", false
	}
	gotAuth := strings.TrimSpace(r.Header.Get(ProxyFDAuthHeader))
	if gotAuth == "" || subtle.ConstantTimeCompare([]byte(gotAuth), []byte(expectedAuth)) != 1 {
		return "", false
	}
	return expectedAuth, true
}

func (m *ProxyFDManager) serveHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		return
	}
	if _, ok := m.authorizeRequest(r); !ok {
		http.Error(w, "Forbidden", http.StatusForbidden)
		return
	}

	if !strings.HasPrefix(r.URL.Path, "/pfd/") {
		http.NotFound(w, r)
		return
	}
	hid := strings.TrimPrefix(r.URL.Path, "/pfd/")
	if hid == "" || strings.Contains(hid, "/") {
		http.NotFound(w, r)
		return
	}

	h, _, active := m.lookupRequestAuthAndHandle(hid)
	if !active || h == nil {
		http.NotFound(w, r)
		return
	}

	w.Header().Set("Accept-Ranges", "bytes")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", h.mime)

	rangeHdr := strings.TrimSpace(r.Header.Get("Range"))
	if h.size == 0 {
		if rangeHdr != "" {
			w.Header().Set("Content-Range", "bytes */0")
			http.Error(w, "Range Not Satisfiable", http.StatusRequestedRangeNotSatisfiable)
			return
		}
		w.Header().Set("Content-Length", "0")
		w.WriteHeader(http.StatusOK)
		return
	}

	start, length := int64(0), h.size
	isPartial := false
	if rangeHdr != "" {
		rngStart, rngEnd, ok := parseProxyByteRange(rangeHdr, h.size)
		if !ok {
			w.Header().Set("Content-Range", fmt.Sprintf("bytes */%d", h.size))
			http.Error(w, "Range Not Satisfiable", http.StatusRequestedRangeNotSatisfiable)
			return
		}
		start = rngStart
		length = rngEnd - rngStart + 1
		isPartial = true
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", rngStart, rngEnd, h.size))
	}

	w.Header().Set("Content-Length", strconv.FormatInt(length, 10))
	if r.Method == http.MethodHead {
		if isPartial {
			w.WriteHeader(http.StatusPartialContent)
		} else {
			w.WriteHeader(http.StatusOK)
		}
		return
	}
	if length == 0 {
		if isPartial {
			w.WriteHeader(http.StatusPartialContent)
		} else {
			w.WriteHeader(http.StatusOK)
		}
		return
	}

	firstBlock := start / m.cfg.BlockSize
	lastBlock := (start + length - 1) / m.cfg.BlockSize
	reqEnd := start + length
	wroteHeader := false

	for blkIdx := firstBlock; blkIdx <= lastBlock; blkIdx++ {
		blkData, err := m.getBlock(r.Context(), h, blkIdx)
		if err != nil {
			if !wroteHeader {
				http.Error(w, vault.Redact(err.Error()), errs.HTTPStatus(err))
			}
			return
		}

		blkGlobalStart := blkIdx * m.cfg.BlockSize
		inBlkStart := int64(0)
		if blkIdx == firstBlock {
			inBlkStart = start - blkGlobalStart
		}
		inBlkEnd := int64(len(blkData))
		if blkGlobalStart+inBlkEnd > reqEnd {
			inBlkEnd = reqEnd - blkGlobalStart
		}
		if inBlkStart < 0 || inBlkStart > inBlkEnd || inBlkEnd > int64(len(blkData)) {
			if !wroteHeader {
				http.Error(w, "Block slice out of bounds", http.StatusInternalServerError)
			}
			return
		}

		if !wroteHeader {
			if isPartial {
				w.WriteHeader(http.StatusPartialContent)
			} else {
				w.WriteHeader(http.StatusOK)
			}
			wroteHeader = true
		}
		if _, wErr := w.Write(blkData[inBlkStart:inBlkEnd]); wErr != nil {
			return
		}
	}
}

func (m *ProxyFDManager) getBlock(reqCtx context.Context, h *proxyHandle, blockIdx int64) ([]byte, error) {
	key := blockCacheKey{
		docID:    h.docID,
		size:     h.size,
		mtimeMs:  h.mtimeMs,
		hash:     h.hash,
		blockIdx: blockIdx,
	}

	if data, hit := m.getCachedBlock(key); hit {
		return data, nil
	}

	m.flightMu.Lock()
	call, inFlight := m.flights[key]
	if !inFlight {
		if data, hit := m.getCachedBlock(key); hit {
			m.flightMu.Unlock()
			return data, nil
		}

		m.mu.RLock()
		if m.closed || m.baseCtx == nil {
			m.mu.RUnlock()
			m.flightMu.Unlock()
			return nil, errs.WrapWithDetail(errs.ErrCanceled, "android", "proxy_read", "manager_closed", "ProxyFD 管理器已关闭", nil)
		}
		baseCtx := m.baseCtx
		m.fetchWG.Add(1)
		m.mu.RUnlock()

		m.cacheMu.Lock()
		m.misses++
		m.cacheMu.Unlock()

		call = &blockFlight{done: make(chan struct{})}
		m.flights[key] = call
		m.flightMu.Unlock()

		go m.runBlockFetch(baseCtx, h, blockIdx, key, call)
	} else {
		m.flightMu.Unlock()
	}

	select {
	case <-call.done:
		if call.err != nil {
			return nil, call.err
		}
		return call.data, nil
	case <-reqCtx.Done():
		return nil, errs.Wrap(errs.ErrCanceled, "android", "proxy_read", reqCtx.Err())
	}
}

func (m *ProxyFDManager) runBlockFetch(baseCtx context.Context, h *proxyHandle, blockIdx int64, key blockCacheKey, call *blockFlight) {
	defer m.fetchWG.Done()

	data, err := m.fetchBlockFromUpstream(baseCtx, h, blockIdx)
	if err == nil {
		m.putCachedBlock(key, data)
	}

	m.flightMu.Lock()
	call.data = data
	call.err = err
	delete(m.flights, key)
	close(call.done)
	m.flightMu.Unlock()
}

func (m *ProxyFDManager) fetchBlockFromUpstream(ctx context.Context, h *proxyHandle, blockIdx int64) ([]byte, error) {
	blockStart := blockIdx * m.cfg.BlockSize
	if blockStart < 0 || blockStart >= h.size {
		return nil, errs.WrapWithDetail(errs.ErrNotSupported, "android_proxy_fd", "read_block", "offset_out_of_bounds", "请求分块偏移超出文件大小", nil)
	}
	expectedLen := h.size - blockStart
	if expectedLen > m.cfg.BlockSize {
		expectedLen = m.cfg.BlockSize
	}

	lk, fromCache, err := h.getOrResolveLink(ctx, m.vfs, false)
	if err != nil {
		return nil, err
	}
	data, readErr := readBlockRange(ctx, lk, blockStart, expectedLen, m.cfg.IdleTimeout)
	if readErr == nil {
		return data, nil
	}
	if !fromCache || ctx.Err() != nil || !shouldRefreshCachedLink(readErr) {
		return nil, readErr
	}

	// 仅当缓存的直链返回鉴权或链接失效类错误时重新 ResolveLink 重试一次，避免对慢连接重复触发空闲超时。
	freshLk, _, refreshErr := h.getOrResolveLink(ctx, m.vfs, true)
	if refreshErr != nil {
		return nil, readErr
	}
	return readBlockRange(ctx, freshLk, blockStart, expectedLen, m.cfg.IdleTimeout)
}

func shouldRefreshCachedLink(err error) bool {
	return errors.Is(err, errs.ErrTokenExpired) ||
		errors.Is(err, errs.ErrNeedRelogin) ||
		errors.Is(err, errs.ErrPermission) ||
		errors.Is(err, errs.ErrNotFound)
}

func readBlockRange(ctx context.Context, lk *driver.ResolvedLink, start, expectedLen int64, idleTimeout time.Duration) ([]byte, error) {
	if expectedLen <= 0 {
		return []byte{}, nil
	}
	if lk == nil || lk.OpenRange == nil {
		return nil, errs.WrapWithDetail(errs.ErrNotSupported, "android_proxy_fd", "read_block", "nil_open_range", "驱动未提供 Range 读取能力", nil)
	}

	streamCtx, streamCancel := context.WithCancel(ctx)
	defer streamCancel()

	var setupMu sync.Mutex
	setupTimedOut := false
	setupTimer := time.AfterFunc(idleTimeout, func() {
		setupMu.Lock()
		setupTimedOut = true
		setupMu.Unlock()
		streamCancel()
	})
	rc, err := lk.OpenRange(streamCtx, start, expectedLen)
	setupTimer.Stop()
	if err != nil {
		setupMu.Lock()
		timedOut := setupTimedOut
		setupMu.Unlock()
		if timedOut {
			return nil, errs.WrapWithDetail(errs.ErrNetwork, "android_proxy_fd", "open_range", "idle_timeout", "分块连接建立空闲超时", context.DeadlineExceeded)
		}
		return nil, err
	}

	idleRC := guard.NewIdleTimeoutReadCloser(rc, streamCancel, "android_proxy_fd", idleTimeout)
	defer idleRC.Close()

	buf := make([]byte, expectedLen)
	n, readErr := io.ReadFull(io.LimitReader(idleRC, expectedLen), buf)
	if readErr != nil {
		if errors.Is(readErr, io.EOF) || errors.Is(readErr, io.ErrUnexpectedEOF) {
			return nil, errs.WrapWithDetail(errs.ErrNetwork, "android_proxy_fd", "read_block", "short_read", fmt.Sprintf("上游分块读取提前中断（期望 %d 字节，实际 %d 字节）", expectedLen, n), readErr)
		}
		return nil, readErr
	}
	return buf, nil
}

func (m *ProxyFDManager) getCachedBlock(key blockCacheKey) ([]byte, bool) {
	m.cacheMu.Lock()
	defer m.cacheMu.Unlock()
	if m.cacheClosed || m.lruMap == nil {
		return nil, false
	}
	elem, ok := m.lruMap[key]
	if !ok {
		return nil, false
	}
	m.lruList.MoveToFront(elem)
	m.hits++
	blk := elem.Value.(*lruBlock)
	return blk.data, true
}

func (m *ProxyFDManager) putCachedBlock(key blockCacheKey, data []byte) {
	sz := int64(len(data))
	if sz <= 0 || sz > m.cfg.CacheCapBytes {
		return
	}

	m.cacheMu.Lock()
	defer m.cacheMu.Unlock()
	if m.cacheClosed || m.lruList == nil || m.lruMap == nil {
		return
	}

	if existing, ok := m.lruMap[key]; ok {
		oldBlk := existing.Value.(*lruBlock)
		m.usedBytes -= oldBlk.size
		m.lruList.Remove(existing)
		delete(m.lruMap, key)
	}

	// 插入新块前先淘汰尾部最久未使用块，保证任意时刻 usedBytes 严格 <= CacheCapBytes。
	for m.usedBytes+sz > m.cfg.CacheCapBytes && m.lruList.Len() > 0 {
		tail := m.lruList.Back()
		if tail == nil {
			break
		}
		evicted := tail.Value.(*lruBlock)
		m.lruList.Remove(tail)
		delete(m.lruMap, evicted.key)
		m.usedBytes -= evicted.size
		m.evictions++
	}

	if m.usedBytes+sz > m.cfg.CacheCapBytes {
		return
	}

	elem := m.lruList.PushFront(&lruBlock{
		key:  key,
		data: data,
		size: sz,
	})
	m.lruMap[key] = elem
	m.usedBytes += sz
}

func parseProxyByteRange(rangeHeader string, size int64) (start int64, end int64, ok bool) {
	if size <= 0 || !strings.HasPrefix(rangeHeader, "bytes=") {
		return 0, 0, false
	}
	spec := strings.TrimSpace(strings.TrimPrefix(rangeHeader, "bytes="))
	if spec == "" || strings.Contains(spec, ",") {
		return 0, 0, false
	}
	dash := strings.IndexByte(spec, '-')
	if dash < 0 {
		return 0, 0, false
	}
	startStr := strings.TrimSpace(spec[:dash])
	endStr := strings.TrimSpace(spec[dash+1:])

	if startStr == "" {
		suffixLen, err := strconv.ParseInt(endStr, 10, 64)
		if err != nil || suffixLen <= 0 {
			return 0, 0, false
		}
		if suffixLen > size {
			suffixLen = size
		}
		return size - suffixLen, size - 1, true
	}

	s, err := strconv.ParseInt(startStr, 10, 64)
	if err != nil || s < 0 || s >= size {
		return 0, 0, false
	}
	if endStr == "" {
		return s, size - 1, true
	}
	e, err := strconv.ParseInt(endStr, 10, 64)
	if err != nil || e < s {
		return 0, 0, false
	}
	if e >= size {
		e = size - 1
	}
	return s, e, true
}

func validateLoopbackListenAddr(addr string) error {
	host, _, err := net.SplitHostPort(strings.TrimSpace(addr))
	if err != nil {
		return errs.WrapWithDetail(errs.ErrNotSupported, "android", "proxy_start", "bad_listen_addr", fmt.Sprintf("非法 ProxyFD 监听地址 %q", addr), err)
	}
	if !isProxyLoopbackHost(strings.Trim(host, "[]")) {
		return errs.WrapWithDetail(errs.ErrPermission, "android", "proxy_start", "non_loopback_bind", "安全拦截：ProxyFD 二进制端点仅允许绑定本机回环地址", nil)
	}
	return nil
}

func isProxyLoopbackHost(host string) bool {
	h := strings.ToLower(strings.TrimSpace(host))
	if h == "localhost" {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

func isProxyAllowedHost(hostPort string) bool {
	if strings.TrimSpace(hostPort) == "" {
		return false
	}
	h := hostPort
	if splitHost, _, err := net.SplitHostPort(hostPort); err == nil {
		h = splitHost
	} else {
		h = strings.Trim(h, "[]")
	}
	return isProxyLoopbackHost(h)
}

func handleProxyOpenBridge(pm *ProxyFDManager, req BridgeRequest) string {
	if pm == nil {
		return marshalErr(errs.WrapWithDetail(errs.ErrNotSupported, "android", "proxy_open", "proxy_fd_uninit", "ProxyFD 管理器尚未初始化", nil))
	}
	ctx, cancel := context.WithTimeout(context.Background(), metaOpTimeout)
	defer cancel()
	res, err := pm.Open(ctx, req.DocID)
	if err != nil {
		return marshalErr(err)
	}
	return marshalOK(res)
}

func handleProxyReleaseBridge(pm *ProxyFDManager, req BridgeRequest) string {
	if pm == nil {
		return marshalOK(map[string]any{"released": false})
	}
	if err := pm.Release(req.HandleID); err != nil {
		return marshalErr(err)
	}
	return marshalOK(map[string]any{"released": true, "hid": req.HandleID})
}

func handleProxyStatsBridge(pm *ProxyFDManager) string {
	return marshalOK(pm.Stats())
}
