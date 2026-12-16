package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	stdpath "path"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/store"
	"github.com/lcq3327/rockpan/core/vfs"
)

var offlineCacheManagers sync.Map // *Server -> *vfs.OfflineCacheManager

func setServerOfflineCacheManager(s *Server, mgr *vfs.OfflineCacheManager) {
	if s == nil {
		return
	}
	if mgr == nil {
		offlineCacheManagers.Delete(s)
		return
	}
	offlineCacheManagers.Store(s, mgr)
}

func (s *Server) defaultOfflineCacheDir() string {
	if s != nil && s.cfg.VFS != nil {
		stageDir := strings.TrimSpace(s.cfg.VFS.StagingDir())
		if stageDir != "" {
			clean := filepath.Clean(stageDir)
			if strings.EqualFold(filepath.Base(clean), "staging") {
				return filepath.Join(filepath.Dir(clean), "offline-cache")
			}
			return filepath.Join(clean, "offline-cache")
		}
	}
	return filepath.Join(os.TempDir(), "rockpan-offline-cache")
}

func (s *Server) getOfflineCacheManager() *vfs.OfflineCacheManager {
	if s == nil {
		return nil
	}
	if v, ok := offlineCacheManagers.Load(s); ok {
		return v.(*vfs.OfflineCacheManager)
	}
	mgr := vfs.NewOfflineCacheManager(vfs.OfflineCacheConfig{
		Store:        s.cfg.Store,
		VFS:          s.cfg.VFS,
		CacheDir:     s.defaultOfflineCacheDir(),
		CapBytes:     store.DefaultOfflineCacheCapBytes,
		RoundTripper: s.archiveRoundTripper(),
	})
	actual, _ := offlineCacheManagers.LoadOrStore(s, mgr)
	return actual.(*vfs.OfflineCacheManager)
}

func (s *Server) resolvePinVFSPath(ctx context.Context, accountID, rawPath string) (string, error) {
	if hasDotDotSegment(rawPath) {
		return "", errs.WrapWithDetail(errs.ErrPermission, "api", "offline_pin", "path_traversal", "离线缓存路径禁止包含越界段 (..)", nil)
	}
	clean := normalizeBrowserVFSPath(rawPath)
	if clean == "/" {
		return "", errs.WrapWithDetail(errs.ErrIsDir, "api", "offline_pin", "root_not_allowed", "不能将根目录固定为离线缓存", nil)
	}
	if s.cfg.VFS == nil {
		return clean, nil
	}
	if _, _, err := s.cfg.VFS.Resolve(clean); err == nil {
		return clean, nil
	}
	accID := strings.TrimSpace(accountID)
	if accID != "" {
		for _, b := range s.cfg.VFS.ListMounts() {
			if b.Mount.AccountID == accID {
				return stdpath.Join(b.Mount.VFSPath, clean), nil
			}
		}
		if s.cfg.DriverMgr != nil {
			if b, _, _, err := s.ensureDriveVFSBinding(ctx, accID); err == nil {
				return stdpath.Join(b.Mount.VFSPath, clean), nil
			}
		}
	}
	return clean, nil
}

func writeOfflineCacheError(w http.ResponseWriter, err error) {
	var re *errs.RockError
	if errors.As(err, &re) && re.Code == "crypt_cache_forbidden" {
		writeJSONErrorWithCode(w, http.StatusForbidden, "crypt_cache_forbidden", err.Error())
		return
	}
	if errors.Is(err, errs.ErrPermission) {
		writeJSONErrorWithCode(w, http.StatusForbidden, "permission_denied", err.Error())
		return
	}
	writeJSONError(w, errs.HTTPStatus(err), err.Error())
}

func (s *Server) handleListOfflineCache(w http.ResponseWriter, r *http.Request) {
	if s.cfg.Store == nil || s.cfg.VFS == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "离线缓存服务尚未就绪")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()

	mgr := s.getOfflineCacheManager()
	items, used, capBytes, err := mgr.ListItems(ctx)
	if err != nil {
		writeOfflineCacheError(w, err)
		return
	}
	if items == nil {
		items = []store.OfflineCacheItem{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"cap_bytes":  capBytes,
		"used_bytes": used,
		"items":      items,
	})
}

func (s *Server) handlePinOfflineCache(w http.ResponseWriter, r *http.Request) {
	if s.cfg.Store == nil || s.cfg.VFS == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "离线缓存服务尚未就绪")
		return
	}
	var req struct {
		AccountID string `json:"account_id"`
		VFSPath   string `json:"vfs_path"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 32*1024)).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "请求参数格式非法")
		return
	}
	if strings.TrimSpace(req.VFSPath) == "" {
		writeJSONError(w, http.StatusBadRequest, "请指定要固定缓存的文件路径")
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()

	fullPath, err := s.resolvePinVFSPath(ctx, req.AccountID, req.VFSPath)
	if err != nil {
		writeOfflineCacheError(w, err)
		return
	}

	mgr := s.getOfflineCacheManager()
	item, err := mgr.PinFile(ctx, req.AccountID, fullPath)
	if err != nil {
		writeOfflineCacheError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"item": item})
}

func (s *Server) handleSyncOfflineCache(w http.ResponseWriter, r *http.Request) {
	if s.cfg.Store == nil || s.cfg.VFS == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "离线缓存服务尚未就绪")
		return
	}
	var req struct {
		ID string `json:"id"`
	}
	if r.Body != nil {
		if err := json.NewDecoder(io.LimitReader(r.Body, 16*1024)).Decode(&req); err != nil && !errors.Is(err, io.EOF) {
			writeJSONError(w, http.StatusBadRequest, "请求参数格式非法")
			return
		}
	}

	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Minute)
	defer cancel()

	mgr := s.getOfflineCacheManager()
	itemID := strings.TrimSpace(req.ID)
	if itemID != "" {
		_, evicted, err := mgr.SyncItem(ctx, itemID)
		if err != nil {
			writeOfflineCacheError(w, err)
			return
		}
		used, _ := s.cfg.Store.SumOfflineCacheBytes(ctx)
		writeJSON(w, http.StatusOK, map[string]any{
			"synced":     1,
			"evicted":    evicted,
			"used_bytes": used,
		})
		return
	}

	res, err := mgr.SyncAll(ctx)
	if err != nil {
		writeOfflineCacheError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"synced":     res.Synced,
		"evicted":    res.Evicted,
		"used_bytes": res.UsedBytes,
	})
}

func (s *Server) handleDeleteOfflineCache(w http.ResponseWriter, r *http.Request, itemID string) {
	if s.cfg.Store == nil || s.cfg.VFS == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "离线缓存服务尚未就绪")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()

	mgr := s.getOfflineCacheManager()
	used, err := mgr.RemoveItem(ctx, itemID)
	if err != nil {
		writeOfflineCacheError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":         true,
		"used_bytes": used,
	})
}

func (s *Server) handleReadOfflineCacheFile(w http.ResponseWriter, r *http.Request, itemID string) {
	if s.cfg.Store == nil || s.cfg.VFS == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "离线缓存服务尚未就绪")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()

	mgr := s.getOfflineCacheManager()
	f, item, err := mgr.OpenCachedFile(ctx, itemID)
	if err != nil {
		writeOfflineCacheError(w, err)
		return
	}
	defer f.Close()

	modTime := time.Unix(item.UpdatedAt, 0)
	if item.RemoteMTime > 0 {
		modTime = time.Unix(item.RemoteMTime, 0)
	}
	http.ServeContent(w, r, vfs.CacheFileNameForDisplay(item.VFSPath), modTime, f)
}
