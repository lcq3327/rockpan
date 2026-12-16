package vfs

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"os"
	stdpath "path"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/store"
)

// OfflineCacheConfig 配置离线星标文件缓存管理器。
type OfflineCacheConfig struct {
	Store        *store.Store
	VFS          *VFS
	CacheDir     string
	CapBytes     int64
	RoundTripper http.RoundTripper
	NowFn        func() time.Time
}

// OfflineCacheSyncResult 汇总单次或全量离线缓存同步结果与配额淘汰情况。
type OfflineCacheSyncResult struct {
	Synced    int   `json:"synced"`
	Evicted   int   `json:"evicted"`
	UsedBytes int64 `json:"used_bytes"`
}

// OfflineCacheManager 管理星标文件的原子离线下载、Crypt 加密域硬隔离与 LRU 配额淘汰。
type OfflineCacheManager struct {
	Store        *store.Store
	VFS          *VFS
	CacheDir     string
	CapBytes     int64
	RoundTripper http.RoundTripper
	NowFn        func() time.Time

	mu sync.Mutex
}

// NewOfflineCacheManager 创建带默认 512 MiB 配额上限的离线缓存管理器。
func NewOfflineCacheManager(cfg OfflineCacheConfig) *OfflineCacheManager {
	capBytes := cfg.CapBytes
	if capBytes <= 0 {
		capBytes = store.DefaultOfflineCacheCapBytes
	}
	nowFn := cfg.NowFn
	if nowFn == nil {
		nowFn = time.Now
	}
	return &OfflineCacheManager{
		Store:        cfg.Store,
		VFS:          cfg.VFS,
		CacheDir:     strings.TrimSpace(cfg.CacheDir),
		CapBytes:     capBytes,
		RoundTripper: cfg.RoundTripper,
		NowFn:        nowFn,
	}
}

// EffectiveCapBytes 返回生效的缓存容量配额上限（缺省 512 MiB）。
func (m *OfflineCacheManager) EffectiveCapBytes() int64 {
	if m == nil || m.CapBytes <= 0 {
		return store.DefaultOfflineCacheCapBytes
	}
	return m.CapBytes
}

func (m *OfflineCacheManager) now() time.Time {
	if m != nil && m.NowFn != nil {
		return m.NowFn()
	}
	return time.Now()
}

func (m *OfflineCacheManager) effectiveCacheDir() string {
	if m != nil && strings.TrimSpace(m.CacheDir) != "" {
		return filepath.Clean(m.CacheDir)
	}
	if m != nil && m.VFS != nil && strings.TrimSpace(m.VFS.StagingDir()) != "" {
		return filepath.Join(m.VFS.StagingDir(), "offline-cache")
	}
	return filepath.Join(os.TempDir(), "rockpan-offline-cache")
}

func (m *OfflineCacheManager) validateReady(op string) error {
	if m == nil || m.Store == nil || m.VFS == nil {
		return errs.WrapWithDetail(errs.ErrNotSupported, "vfs", op, "offline_cache_uninitialized", "离线缓存管理器未就绪", nil)
	}
	return nil
}

func normalizeCacheVFSPath(raw string) (string, error) {
	s := strings.ReplaceAll(strings.TrimSpace(raw), "\\", "/")
	if strings.ContainsRune(s, 0) {
		return "", errs.WrapWithDetail(errs.ErrNotSupported, "vfs", "offline_cache", "invalid_path", "离线缓存路径包含非法空字符", nil)
	}
	for _, seg := range strings.Split(s, "/") {
		if seg == ".." {
			return "", errs.WrapWithDetail(errs.ErrPermission, "vfs", "offline_cache", "path_traversal", "离线缓存路径禁止包含越界段 (..)", nil)
		}
	}
	clean := cleanVFSPath(s)
	if clean == "/" {
		return "", errs.WrapWithDetail(errs.ErrIsDir, "vfs", "offline_cache", "root_not_allowed", "不能将根目录固定为离线缓存文件", nil)
	}
	return clean, nil
}

func (m *OfflineCacheManager) itemCachePath(accountID, vfsPath string) string {
	sum := sha256.Sum256([]byte(accountID + "\x00" + vfsPath))
	return filepath.Join(m.effectiveCacheDir(), hex.EncodeToString(sum[:])+".cache")
}

func removeCacheFiles(localPath string) {
	clean := strings.TrimSpace(localPath)
	if clean == "" {
		return
	}
	_ = os.Remove(clean + ".part")
	_ = os.Remove(clean)
}

func withRouteContext(ctx context.Context, binding MountBinding) context.Context {
	drvName := ""
	if binding.Driver != nil {
		drvName = binding.Driver.DriverName()
	}
	return driver.WithAccountRoute(ctx, driver.AccountRoute{
		AccountID:  binding.Mount.AccountID,
		DriverName: drvName,
	})
}

func (m *OfflineCacheManager) checkAndPurgeEncryptedLocked(ctx context.Context, item store.OfflineCacheItem, op string) error {
	if !m.VFS.IsEncryptedPath(item.VFSPath) {
		return nil
	}
	removeCacheFiles(item.LocalCachePath)
	removeCacheFiles(m.itemCachePath(item.AccountID, item.VFSPath))
	if item.ID != "" {
		nowUnix := m.now().Unix()
		_, _ = m.Store.UpsertOfflineCacheItem(ctx, store.OfflineCacheItem{
			ID:             item.ID,
			AccountID:      item.AccountID,
			VFSPath:        item.VFSPath,
			LocalCachePath: "",
			SizeBytes:      0,
			RemoteMTime:    item.RemoteMTime,
			RemoteHash:     item.RemoteHash,
			Status:         store.OfflineCacheStatusError,
			Pinned:         false,
			LastAccessedAt: item.LastAccessedAt,
			UpdatedAt:      nowUnix,
		})
	}
	return errs.WrapWithDetail(
		errs.ErrPermission,
		"vfs",
		op,
		"crypt_cache_forbidden",
		"私密保险箱加密作用域严禁落盘离线缓存",
		nil,
	)
}

// PinFile 将指定虚拟文件固定为离线缓存星标项；若路径处于 Crypt 加密作用域则严格返回 ErrPermission(crypt_cache_forbidden)。
func (m *OfflineCacheManager) PinFile(ctx context.Context, accountID, vfsPath string) (store.OfflineCacheItem, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := m.validateReady("offline_pin"); err != nil {
		return store.OfflineCacheItem{}, err
	}
	cleanPath, err := normalizeCacheVFSPath(vfsPath)
	if err != nil {
		return store.OfflineCacheItem{}, err
	}

	// D-020 加密硬隔离：加密作用域严禁写入或标记离线明文缓存
	if m.VFS.IsEncryptedPath(cleanPath) {
		return store.OfflineCacheItem{}, errs.WrapWithDetail(
			errs.ErrPermission,
			"vfs",
			"offline_pin",
			"crypt_cache_forbidden",
			"私密保险箱加密作用域严禁落盘离线缓存",
			nil,
		)
	}

	binding, _, err := m.VFS.Resolve(cleanPath)
	if err != nil {
		return store.OfflineCacheItem{}, err
	}
	if cleanPath == binding.Mount.VFSPath {
		return store.OfflineCacheItem{}, errs.WrapWithDetail(errs.ErrIsDir, "vfs", "offline_pin", "mount_root", "不能直接固定挂载根目录", nil)
	}

	accID := strings.TrimSpace(accountID)
	if accID == "" {
		accID = strings.TrimSpace(binding.Mount.AccountID)
	}
	if accID == "" {
		return store.OfflineCacheItem{}, errs.WrapWithDetail(errs.ErrNotSupported, "vfs", "offline_pin", "empty_account_id", "账号 ID 不能为空", nil)
	}

	routeCtx := withRouteContext(ctx, binding)
	ent, err := m.VFS.Stat(routeCtx, cleanPath)
	if err != nil {
		return store.OfflineCacheItem{}, err
	}
	if ent.IsDir {
		return store.OfflineCacheItem{}, errs.WrapWithDetail(errs.ErrIsDir, "vfs", "offline_pin", "dir_not_supported", "离线缓存仅支持固定单个文件", nil)
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	nowUnix := m.now().Unix()
	if existing, getErr := m.Store.GetOfflineCacheItemByPath(ctx, accID, cleanPath); getErr == nil {
		status := existing.Status
		localPath := existing.LocalCachePath
		sizeBytes := existing.SizeBytes
		if status == store.OfflineCacheStatusCached && localPath != "" {
			if fi, stErr := os.Stat(localPath); stErr != nil || fi.Size() != sizeBytes {
				status = store.OfflineCacheStatusPending
				localPath = ""
				sizeBytes = 0
			} else if existing.RemoteMTime != ent.ModTime.Unix() || (existing.RemoteHash != "" && ent.Hash != "" && existing.RemoteHash != ent.Hash) {
				status = store.OfflineCacheStatusStale
			}
		} else {
			status = store.OfflineCacheStatusPending
			localPath = ""
			sizeBytes = 0
		}
		return m.Store.UpsertOfflineCacheItem(ctx, store.OfflineCacheItem{
			ID:             existing.ID,
			AccountID:      accID,
			VFSPath:        cleanPath,
			LocalCachePath: localPath,
			SizeBytes:      sizeBytes,
			RemoteMTime:    ent.ModTime.Unix(),
			RemoteHash:     ent.Hash,
			Status:         status,
			Pinned:         true,
			LastAccessedAt: nowUnix,
			UpdatedAt:      nowUnix,
		})
	}

	return m.Store.UpsertOfflineCacheItem(ctx, store.OfflineCacheItem{
		AccountID:      accID,
		VFSPath:        cleanPath,
		LocalCachePath: "",
		SizeBytes:      0,
		RemoteMTime:    ent.ModTime.Unix(),
		RemoteHash:     ent.Hash,
		Status:         store.OfflineCacheStatusPending,
		Pinned:         true,
		LastAccessedAt: nowUnix,
		UpdatedAt:      nowUnix,
	})
}

// ListItems 返回全部离线缓存条目、当前已占用字节数及容量上限。
func (m *OfflineCacheManager) ListItems(ctx context.Context) ([]store.OfflineCacheItem, int64, int64, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := m.validateReady("offline_list"); err != nil {
		return nil, 0, m.EffectiveCapBytes(), err
	}
	items, err := m.Store.ListOfflineCacheItems(ctx)
	if err != nil {
		return nil, 0, m.EffectiveCapBytes(), err
	}
	used, err := m.Store.SumOfflineCacheBytes(ctx)
	if err != nil {
		return nil, 0, m.EffectiveCapBytes(), err
	}
	return items, used, m.EffectiveCapBytes(), nil
}

// RemoveItem 删除指定离线缓存记录及其本地磁盘副本，返回删除后的总占用字节数。
func (m *OfflineCacheManager) RemoveItem(ctx context.Context, id string) (int64, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := m.validateReady("offline_remove"); err != nil {
		return 0, err
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	item, err := m.Store.GetOfflineCacheItem(ctx, id)
	if err != nil {
		return 0, err
	}
	removeCacheFiles(item.LocalCachePath)
	removeCacheFiles(m.itemCachePath(item.AccountID, item.VFSPath))
	if err := m.Store.DeleteOfflineCacheItem(ctx, item.ID); err != nil {
		return 0, err
	}
	return m.Store.SumOfflineCacheBytes(ctx)
}

// SyncItem 同步单条离线缓存（通过 .part 临时文件原子写入并执行配额 LRU 淘汰）。
func (m *OfflineCacheManager) SyncItem(ctx context.Context, id string) (store.OfflineCacheItem, int, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := m.validateReady("offline_sync_item"); err != nil {
		return store.OfflineCacheItem{}, 0, err
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	item, err := m.Store.GetOfflineCacheItem(ctx, id)
	if err != nil {
		return store.OfflineCacheItem{}, 0, err
	}
	return m.syncItemLocked(ctx, item)
}

// SyncAll 同步全部离线缓存条目并统一执行 LRU 配额回收。
func (m *OfflineCacheManager) SyncAll(ctx context.Context) (OfflineCacheSyncResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := m.validateReady("offline_sync_all"); err != nil {
		return OfflineCacheSyncResult{}, err
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	items, err := m.Store.ListOfflineCacheItems(ctx)
	if err != nil {
		return OfflineCacheSyncResult{}, err
	}

	var res OfflineCacheSyncResult
	var firstCryptErr error
	var firstErr error
	for _, it := range items {
		if ctx.Err() != nil {
			if firstErr == nil {
				firstErr = ctx.Err()
			}
			break
		}
		if !it.Pinned && it.Status == store.OfflineCacheStatusError {
			continue
		}
		_, evicted, sErr := m.syncItemLocked(ctx, it)
		res.Evicted += evicted
		if sErr != nil {
			if errors.Is(sErr, errs.ErrPermission) && firstCryptErr == nil {
				firstCryptErr = sErr
			} else if firstErr == nil {
				firstErr = sErr
			}
			continue
		}
		res.Synced++
	}
	if used, sumErr := m.Store.SumOfflineCacheBytes(ctx); sumErr == nil {
		res.UsedBytes = used
	}
	if firstCryptErr != nil {
		return res, firstCryptErr
	}
	return res, firstErr
}

func (m *OfflineCacheManager) syncItemLocked(ctx context.Context, item store.OfflineCacheItem) (store.OfflineCacheItem, int, error) {
	// D-020: 若路径已处于或后续变更为加密目录，自动清除旧缓存并拒绝同步
	if err := m.checkAndPurgeEncryptedLocked(ctx, item, "offline_sync"); err != nil {
		return store.OfflineCacheItem{}, 0, err
	}

	binding, _, err := m.VFS.Resolve(item.VFSPath)
	if err != nil {
		return store.OfflineCacheItem{}, 0, err
	}
	routeCtx := withRouteContext(ctx, binding)

	ent, err := m.VFS.Stat(routeCtx, item.VFSPath)
	if err != nil {
		return store.OfflineCacheItem{}, 0, err
	}
	if ent.IsDir {
		return store.OfflineCacheItem{}, 0, errs.WrapWithDetail(errs.ErrIsDir, "vfs", "offline_sync", "dir_not_supported", "不能同步目录到离线文件缓存", nil)
	}

	finalPath := m.itemCachePath(item.AccountID, item.VFSPath)
	if item.Status == store.OfflineCacheStatusCached && item.LocalCachePath != "" {
		if fi, stErr := os.Stat(item.LocalCachePath); stErr == nil &&
			fi.Size() == ent.Size &&
			item.SizeBytes == ent.Size &&
			item.RemoteMTime == ent.ModTime.Unix() &&
			(item.RemoteHash == "" || ent.Hash == "" || item.RemoteHash == ent.Hash) {
			evicted, evErr := m.enforceCapLocked(ctx, item.ID)
			return item, evicted, evErr
		}
	}

	lk, _, err := m.VFS.ResolveLink(routeCtx, item.VFSPath, make(http.Header))
	if err != nil {
		m.markSyncErrorLocked(ctx, item)
		return store.OfflineCacheItem{}, 0, err
	}
	opener := NewHTTPRangeOpener(m.RoundTripper, lk)
	if opener == nil {
		m.markSyncErrorLocked(ctx, item)
		return store.OfflineCacheItem{}, 0, errs.WrapWithDetail(errs.ErrNotSupported, "vfs", "offline_sync", "no_stream_opener", "当前驱动不支持离线缓存流式拉取", nil)
	}

	if mkErr := os.MkdirAll(m.effectiveCacheDir(), 0o700); mkErr != nil {
		return store.OfflineCacheItem{}, 0, mkErr
	}

	partPath := finalPath + ".part"
	_ = os.Remove(partPath)

	rc, err := opener(routeCtx, 0, -1)
	if err != nil {
		m.markSyncErrorLocked(ctx, item)
		return store.OfflineCacheItem{}, 0, err
	}
	written, dlErr := writeStreamAtomically(ctx, rc, partPath, finalPath)
	_ = rc.Close()
	if dlErr != nil {
		_ = os.Remove(partPath)
		m.markSyncErrorLocked(ctx, item)
		return store.OfflineCacheItem{}, 0, dlErr
	}

	nowUnix := m.now().Unix()
	lastAccessed := item.LastAccessedAt
	if lastAccessed <= 0 {
		lastAccessed = nowUnix
	}
	saved, err := m.Store.UpsertOfflineCacheItem(ctx, store.OfflineCacheItem{
		ID:             item.ID,
		AccountID:      item.AccountID,
		VFSPath:        item.VFSPath,
		LocalCachePath: finalPath,
		SizeBytes:      written,
		RemoteMTime:    ent.ModTime.Unix(),
		RemoteHash:     ent.Hash,
		Status:         store.OfflineCacheStatusCached,
		Pinned:         item.Pinned,
		LastAccessedAt: lastAccessed,
		UpdatedAt:      nowUnix,
	})
	if err != nil {
		return store.OfflineCacheItem{}, 0, err
	}

	evicted, evErr := m.enforceCapLocked(ctx, saved.ID)
	return saved, evicted, evErr
}

func (m *OfflineCacheManager) markSyncErrorLocked(ctx context.Context, item store.OfflineCacheItem) {
	if item.LocalCachePath == "" {
		_, _ = m.Store.UpsertOfflineCacheItem(ctx, store.OfflineCacheItem{
			ID:             item.ID,
			AccountID:      item.AccountID,
			VFSPath:        item.VFSPath,
			LocalCachePath: "",
			SizeBytes:      0,
			RemoteMTime:    item.RemoteMTime,
			RemoteHash:     item.RemoteHash,
			Status:         store.OfflineCacheStatusError,
			Pinned:         item.Pinned,
			LastAccessedAt: item.LastAccessedAt,
			UpdatedAt:      m.now().Unix(),
		})
	}
}

func writeStreamAtomically(ctx context.Context, r io.Reader, partPath, finalPath string) (int64, error) {
	f, err := os.OpenFile(partPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return 0, err
	}
	buf := make([]byte, 64*1024)
	var written int64
	for {
		if ctx != nil && ctx.Err() != nil {
			_ = f.Close()
			return written, ctx.Err()
		}
		nr, rErr := r.Read(buf)
		if nr > 0 {
			nw, wErr := f.Write(buf[:nr])
			written += int64(nw)
			if wErr != nil {
				_ = f.Close()
				return written, wErr
			}
			if nw != nr {
				_ = f.Close()
				return written, io.ErrShortWrite
			}
		}
		if rErr != nil {
			if errors.Is(rErr, io.EOF) {
				break
			}
			_ = f.Close()
			return written, rErr
		}
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return written, err
	}
	if err := f.Close(); err != nil {
		return written, err
	}
	if err := os.Rename(partPath, finalPath); err != nil {
		return written, err
	}
	return written, nil
}

// EnforceCap 当总缓存占用超过 CapBytes 时按「非固定优先 + 最久未访问优先」执行 LRU 磁盘文件与元数据淘汰。
func (m *OfflineCacheManager) EnforceCap(ctx context.Context, protectID string) (int, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := m.validateReady("offline_enforce_cap"); err != nil {
		return 0, err
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	return m.enforceCapLocked(ctx, protectID)
}

func (m *OfflineCacheManager) enforceCapLocked(ctx context.Context, protectID string) (int, error) {
	capBytes := m.EffectiveCapBytes()
	used, err := m.Store.SumOfflineCacheBytes(ctx)
	if err != nil {
		return 0, err
	}
	if used <= capBytes {
		return 0, nil
	}

	candidates, err := m.Store.ListEvictableCacheItems(ctx)
	if err != nil {
		return 0, err
	}

	evicted := 0
	for _, cand := range candidates {
		if used <= capBytes {
			break
		}
		if protectID != "" && cand.ID == protectID {
			continue
		}
		if cand.SizeBytes <= 0 && strings.TrimSpace(cand.LocalCachePath) == "" {
			continue
		}
		removeCacheFiles(cand.LocalCachePath)
		removeCacheFiles(m.itemCachePath(cand.AccountID, cand.VFSPath))
		if delErr := m.Store.DeleteOfflineCacheItem(ctx, cand.ID); delErr != nil && !errors.Is(delErr, errs.ErrNotFound) {
			return evicted, delErr
		}
		used -= cand.SizeBytes
		if used < 0 {
			used = 0
		}
		evicted++
	}
	return evicted, nil
}

// OpenCachedFile 打开本地离线缓存副本只读句柄，并刷新该条目的 last_accessed_at（断网离线模式下可用）。
func (m *OfflineCacheManager) OpenCachedFile(ctx context.Context, id string) (*os.File, store.OfflineCacheItem, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := m.validateReady("offline_open_cached"); err != nil {
		return nil, store.OfflineCacheItem{}, err
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	item, err := m.Store.GetOfflineCacheItem(ctx, id)
	if err != nil {
		return nil, store.OfflineCacheItem{}, err
	}
	if encErr := m.checkAndPurgeEncryptedLocked(ctx, item, "offline_open_cached"); encErr != nil {
		return nil, store.OfflineCacheItem{}, encErr
	}
	if (item.Status != store.OfflineCacheStatusCached && item.Status != store.OfflineCacheStatusStale) || strings.TrimSpace(item.LocalCachePath) == "" {
		return nil, store.OfflineCacheItem{}, errs.WrapWithDetail(errs.ErrNotFound, "vfs", "offline_open_cached", "cache_not_ready", "该文件尚未完成离线缓存同步", nil)
	}

	f, openErr := os.Open(item.LocalCachePath)
	if openErr != nil {
		return nil, store.OfflineCacheItem{}, errs.WrapWithDetail(errs.ErrNotFound, "vfs", "offline_open_cached", "cache_file_missing", "本地离线缓存文件缺失", openErr)
	}

	nowUnix := m.now().Unix()
	_ = m.Store.TouchOfflineCacheItem(ctx, item.ID, nowUnix)
	item.LastAccessedAt = nowUnix
	return f, item, nil
}

// CacheFileNameForDisplay 返回缓存路径的叶子文件名（用于调试或展示）。
func CacheFileNameForDisplay(vfsPath string) string {
	base := stdpath.Base(strings.ReplaceAll(strings.TrimSpace(vfsPath), "\\", "/"))
	if base == "" || base == "." || base == "/" {
		return "offline-file"
	}
	return base
}
