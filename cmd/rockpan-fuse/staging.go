package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"
)

const pendingUploadsFilename = "pending_uploads.json"

// PendingUploadItem 记录同步/异步提交失败而保留在本地暂存目录的文件，供安卓端挂载中心展示与一键重试。
type PendingUploadItem struct {
	ID        string `json:"id"`
	VFSPath   string `json:"vfs_path"`
	StageFile string `json:"stage_file"`
	SizeBytes int64  `json:"size_bytes"`
	Error     string `json:"error"`
	UpdatedAt int64  `json:"updated_at"`
}

type activeOverlay struct {
	stageFile string
	size      int64
	modTime   time.Time
	refs      int
}

// StageManager 管理本地分级写回暂存、读己所写一致性映射与断网待重传列表。
type StageManager struct {
	dir                string
	cacheCapBytes      int64
	syncThresholdBytes int64
	ownerUID           int
	dav                *DAVClient

	mu       sync.Mutex
	overlays map[string]*activeOverlay
	pending  []PendingUploadItem
	wg       sync.WaitGroup
}

func NewStageManager(dir string, writeCacheMB, syncThresholdMB, ownerUID int, dav *DAVClient) (*StageManager, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	if writeCacheMB <= 0 {
		writeCacheMB = defaultWriteCacheMB
	}
	if syncThresholdMB <= 0 {
		syncThresholdMB = defaultSyncThresholdMB
	}
	sm := &StageManager{
		dir:                filepath.Clean(dir),
		cacheCapBytes:      int64(writeCacheMB) * 1024 * 1024,
		syncThresholdBytes: int64(syncThresholdMB) * 1024 * 1024,
		ownerUID:           ownerUID,
		dav:                dav,
		overlays:           make(map[string]*activeOverlay),
	}
	sm.chownToApp(sm.dir)
	sm.loadPendingLocked()
	return sm, nil
}

// chownToApp 确保 root 守护进程落盘的暂存目录、.part 文件与 pending_uploads.json 始终归属非特权 App UID，
// 以便核心 /api/local-mount/commit-stage 与 Kotlin 挂载中心正常读取和清理。
func (sm *StageManager) chownToApp(path string) {
	if sm.ownerUID > 0 && os.Geteuid() == 0 {
		_ = os.Chown(path, sm.ownerUID, sm.ownerUID)
	}
}

func (sm *StageManager) pendingFilePath() string {
	return filepath.Join(sm.dir, pendingUploadsFilename)
}

func (sm *StageManager) loadPendingLocked() {
	raw, err := os.ReadFile(sm.pendingFilePath())
	if err != nil {
		return
	}
	var items []PendingUploadItem
	if json.Unmarshal(raw, &items) == nil {
		kept := make([]PendingUploadItem, 0, len(items))
		for _, it := range items {
			if _, err := os.Stat(it.StageFile); err == nil {
				kept = append(kept, it)
				sm.overlays[normalizeVFSPath(it.VFSPath)] = &activeOverlay{
					stageFile: it.StageFile,
					size:      it.SizeBytes,
					modTime:   time.Unix(it.UpdatedAt, 0),
					refs:      0,
				}
			}
		}
		sm.pending = kept
	}
}

func (sm *StageManager) persistPendingLocked() {
	raw, err := json.MarshalIndent(sm.pending, "", "  ")
	if err != nil {
		return
	}
	tmp := sm.pendingFilePath() + ".tmp"
	if os.WriteFile(tmp, raw, 0o600) == nil {
		sm.chownToApp(tmp)
		if os.Rename(tmp, sm.pendingFilePath()) == nil {
			sm.chownToApp(sm.pendingFilePath())
		}
	}
}

func randomStageID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return "stg-" + hex.EncodeToString(b)
}

// LookupOverlay 返回当前路径未完成上传或待重传的本地暂存文件（实现读己所写一致性）。
func (sm *StageManager) LookupOverlay(vfsPath string) (stageFile string, size int64, modTime time.Time, ok bool) {
	norm := normalizeVFSPath(vfsPath)
	sm.mu.Lock()
	defer sm.mu.Unlock()
	ov, exists := sm.overlays[norm]
	if !exists {
		return "", 0, time.Time{}, false
	}
	if fi, err := os.Stat(ov.stageFile); err == nil {
		ov.size = fi.Size()
		ov.modTime = fi.ModTime()
	}
	return ov.stageFile, ov.size, ov.modTime, true
}

func (sm *StageManager) CreateStageFile(vfsPath string) (string, *os.File, error) {
	norm := normalizeVFSPath(vfsPath)
	path := filepath.Join(sm.dir, randomStageID()+".part")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR|os.O_TRUNC, 0o600)
	if err != nil {
		return "", nil, err
	}
	sm.chownToApp(path)
	sm.mu.Lock()
	sm.overlays[norm] = &activeOverlay{
		stageFile: path,
		size:      0,
		modTime:   time.Now(),
		refs:      1,
	}
	sm.mu.Unlock()
	return path, f, nil
}

func (sm *StageManager) OpenOverlayForWrite(vfsPath string, truncate bool) (string, *os.File, bool, error) {
	norm := normalizeVFSPath(vfsPath)
	sm.mu.Lock()
	ov, ok := sm.overlays[norm]
	if !ok {
		sm.mu.Unlock()
		return "", nil, false, nil
	}
	flags := os.O_CREATE | os.O_RDWR
	if truncate {
		flags |= os.O_TRUNC
	}
	f, err := os.OpenFile(ov.stageFile, flags, 0o600)
	if err != nil {
		sm.mu.Unlock()
		return "", nil, false, err
	}
	ov.refs++
	path := ov.stageFile
	sm.mu.Unlock()
	return path, f, true, nil
}

func (sm *StageManager) RemoveOverlay(vfsPath string) {
	norm := normalizeVFSPath(vfsPath)
	sm.mu.Lock()
	if ov, ok := sm.overlays[norm]; ok {
		delete(sm.overlays, norm)
		_ = os.Remove(ov.stageFile)
	}
	sm.removePendingByPathLocked(norm)
	sm.persistPendingLocked()
	sm.mu.Unlock()
}

func (sm *StageManager) RenameOverlay(oldPath, newPath string) {
	o := normalizeVFSPath(oldPath)
	n := normalizeVFSPath(newPath)
	sm.mu.Lock()
	if ov, ok := sm.overlays[o]; ok {
		delete(sm.overlays, o)
		sm.overlays[n] = ov
	}
	for i := range sm.pending {
		if normalizeVFSPath(sm.pending[i].VFSPath) == o {
			sm.pending[i].VFSPath = n
		}
	}
	sm.persistPendingLocked()
	sm.mu.Unlock()
}

func (sm *StageManager) removePendingByPathLocked(norm string) {
	next := sm.pending[:0]
	for _, it := range sm.pending {
		if normalizeVFSPath(it.VFSPath) != norm {
			next = append(next, it)
		}
	}
	sm.pending = next
}

func (sm *StageManager) recordPendingLocked(norm, stageFile string, size int64, err error) {
	sm.removePendingByPathLocked(norm)
	msg := ""
	if err != nil {
		msg = err.Error()
	}
	sm.pending = append(sm.pending, PendingUploadItem{
		ID:        randomStageID(),
		VFSPath:   norm,
		StageFile: stageFile,
		SizeBytes: size,
		Error:     msg,
		UpdatedAt: time.Now().Unix(),
	})
	sm.persistPendingLocked()
}

// CommitOnClose 按大小执行分级自适应写回（<=阈值同步，>阈值异步入队），失败均保留暂存并写入 pending_uploads.json。
func (sm *StageManager) CommitOnClose(ctx context.Context, vfsPath, stageFile string) (mode string, err error) {
	norm := normalizeVFSPath(vfsPath)
	fi, statErr := os.Stat(stageFile)
	if statErr != nil {
		sm.mu.Lock()
		if ov, ok := sm.overlays[norm]; ok && ov.stageFile == stageFile {
			delete(sm.overlays, norm)
		}
		sm.mu.Unlock()
		return "none", statErr
	}
	size := fi.Size()

	sm.mu.Lock()
	if ov, ok := sm.overlays[norm]; ok && ov.stageFile == stageFile {
		ov.size = size
		ov.modTime = fi.ModTime()
		if ov.refs > 0 {
			ov.refs--
		}
	}
	sm.mu.Unlock()

	if size <= sm.syncThresholdBytes {
		err = sm.commitSync(ctx, norm, stageFile, size)
		if err != nil {
			sm.mu.Lock()
			sm.recordPendingLocked(norm, stageFile, size, err)
			sm.mu.Unlock()
			return "sync", err
		}
		sm.mu.Lock()
		if ov, ok := sm.overlays[norm]; ok && ov.stageFile == stageFile && ov.refs == 0 {
			delete(sm.overlays, norm)
		}
		sm.removePendingByPathLocked(norm)
		sm.persistPendingLocked()
		sm.mu.Unlock()
		_ = os.Remove(stageFile)
		sm.pruneExcessCache()
		return "sync", nil
	}

	// 大文件异步提交后台传输队列（优先调用 /api/local-mount/commit-stage?async=true）。
	sm.wg.Add(1)
	go func() {
		defer sm.wg.Done()
		bgCtx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		err := sm.dav.CommitStage(bgCtx, norm, stageFile, true, false)
		sm.mu.Lock()
		if err != nil {
			sm.recordPendingLocked(norm, stageFile, size, err)
		} else {
			if ov, ok := sm.overlays[norm]; ok && ov.stageFile == stageFile && ov.refs == 0 {
				delete(sm.overlays, norm)
			}
			sm.removePendingByPathLocked(norm)
			sm.persistPendingLocked()
		}
		sm.mu.Unlock()
		if err == nil {
			sm.pruneExcessCache()
		}
	}()
	return "async", nil
}

func (sm *StageManager) commitSync(ctx context.Context, norm, stageFile string, size int64) error {
	f, err := os.Open(stageFile)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := sm.dav.PutStream(ctx, norm, f, size); err != nil {
		if sm.dav.apiBaseURL != "" && sm.dav.apiAuthKey != "" {
			return sm.dav.CommitStage(ctx, norm, stageFile, false, false)
		}
		return err
	}
	return nil
}

// WaitAsync 等待在飞异步提交请求完成（供关闭守护进程与单测使用）。
func (sm *StageManager) WaitAsync() {
	sm.wg.Wait()
}

// pruneExcessCache 清理超出 WriteCacheMB 的非活跃、非待重传暂存文件，绝不删除 pending_uploads 保护的文件。
func (sm *StageManager) pruneExcessCache() {
	sm.mu.Lock()
	protected := make(map[string]bool, len(sm.overlays)+len(sm.pending))
	for _, ov := range sm.overlays {
		protected[filepath.Clean(ov.stageFile)] = true
	}
	for _, it := range sm.pending {
		protected[filepath.Clean(it.StageFile)] = true
	}
	sm.mu.Unlock()

	entries, err := os.ReadDir(sm.dir)
	if err != nil {
		return
	}
	type fileRec struct {
		path string
		size int64
		mod  time.Time
	}
	var total int64
	var candidates []fileRec
	for _, e := range entries {
		if e.IsDir() || e.Name() == pendingUploadsFilename || e.Name() == pendingUploadsFilename+".tmp" {
			continue
		}
		full := filepath.Join(sm.dir, e.Name())
		fi, err := e.Info()
		if err != nil {
			continue
		}
		total += fi.Size()
		if !protected[filepath.Clean(full)] {
			candidates = append(candidates, fileRec{path: full, size: fi.Size(), mod: fi.ModTime()})
		}
	}
	if total <= sm.cacheCapBytes {
		return
	}
	sort.Slice(candidates, func(i, j int) bool {
		return candidates[i].mod.Before(candidates[j].mod)
	})
	for _, c := range candidates {
		if total <= sm.cacheCapBytes {
			break
		}
		if os.Remove(c.path) == nil {
			total -= c.size
		}
	}
}

func (sm *StageManager) PendingItems() []PendingUploadItem {
	sm.mu.Lock()
	defer sm.mu.Unlock()
	out := make([]PendingUploadItem, len(sm.pending))
	copy(out, sm.pending)
	return out
}

func formatDebugStats(mode string, size int64) string {
	return fmt.Sprintf("mode=%s size=%d", mode, size)
}
