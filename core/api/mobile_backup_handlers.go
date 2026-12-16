package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	stdpath "path"
	"path/filepath"
	"strings"
	"time"

	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/store"
	"github.com/lcq3327/rockpan/core/vfs"
	"github.com/lcq3327/rockpan/core/xfer"
)

const mobilePhotoBackupJobPrefix = "mobile-photo:"

// MobilePhotoBackupConfigDTO 对齐 ui/src/api/p6.ts 中的移动端相册备份配置契约。
type MobilePhotoBackupConfigDTO struct {
	ID            string   `json:"id"`
	AccountID     string   `json:"account_id"`
	TargetDir     string   `json:"target_dir"`
	SourceDirs    []string `json:"source_dirs"`
	WifiOnly      bool     `json:"wifi_only"`
	ChargingOnly  bool     `json:"charging_only"`
	BatteryMinPct int      `json:"battery_min_pct"`
	IntervalMin   int      `json:"interval_min"`
	Enabled       bool     `json:"enabled"`
	LastScanAt    int64    `json:"last_scan_at"`
	UploadedCount int      `json:"uploaded_count"`
	SkippedCount  int      `json:"skipped_count"`
	LastErr       string   `json:"last_err"`
	UpdatedAt     int64    `json:"updated_at"`
}

// MobilePhotoBackupRunOptions 控制相册增量备份单次扫描的宿主门控与目录覆盖参数。
type MobilePhotoBackupRunOptions struct {
	SourceDirs             []string
	IgnoreDisabled         bool
	SkipPowerGateIfUnknown bool
	PowerKnown             bool
	Charging               bool
	BatteryPct             int
}

// MobilePhotoBackupRunResult 汇总单次移动端相册增量扫描结果。
type MobilePhotoBackupRunResult struct {
	ConfigID      string `json:"config_id,omitempty"`
	Enabled       bool   `json:"enabled"`
	Uploaded      int    `json:"uploaded"`
	Skipped       int    `json:"skipped"`
	BlockedReason string `json:"blocked_reason,omitempty"`
	Err           string `json:"err,omitempty"`
}

type mobilePhotoBackupSaveRequest struct {
	ID            string    `json:"id"`
	AccountID     string    `json:"account_id"`
	TargetDir     string    `json:"target_dir"`
	SourceDirs    *[]string `json:"source_dirs"`
	WifiOnly      *bool     `json:"wifi_only"`
	ChargingOnly  *bool     `json:"charging_only"`
	BatteryMinPct *int      `json:"battery_min_pct"`
	IntervalMin   *int      `json:"interval_min"`
	Enabled       *bool     `json:"enabled"`
}

func parseSourceDirsJSON(raw string) []string {
	var dirs []string
	if strings.TrimSpace(raw) != "" {
		_ = json.Unmarshal([]byte(raw), &dirs)
	}
	if dirs == nil {
		dirs = []string{}
	}
	return dirs
}

func toMobilePhotoBackupDTO(cfg store.MobilePhotoBackupConfig) MobilePhotoBackupConfigDTO {
	return MobilePhotoBackupConfigDTO{
		ID:            cfg.ID,
		AccountID:     cfg.AccountID,
		TargetDir:     cfg.TargetDir,
		SourceDirs:    parseSourceDirsJSON(cfg.SourceDirsJSON),
		WifiOnly:      cfg.WifiOnly,
		ChargingOnly:  cfg.ChargingOnly,
		BatteryMinPct: cfg.BatteryMinPct,
		IntervalMin:   cfg.IntervalMin,
		Enabled:       cfg.Enabled,
		LastScanAt:    cfg.LastScanAt,
		UploadedCount: cfg.UploadedCount,
		SkippedCount:  cfg.SkippedCount,
		LastErr:       cfg.LastErr,
		UpdatedAt:     cfg.UpdatedAt,
	}
}

func sanitizeSourceDirs(raw []string) ([]string, error) {
	seen := make(map[string]struct{}, len(raw))
	out := make([]string, 0, len(raw))
	for _, item := range raw {
		s := strings.TrimSpace(item)
		if s == "" {
			continue
		}
		if strings.ContainsRune(s, 0) || hasDotDotSegment(s) {
			return nil, fmt.Errorf("本地相册目录包含非法字符或越界段 (..): %q", item)
		}
		clean := filepath.Clean(s)
		if _, dup := seen[clean]; dup {
			continue
		}
		seen[clean] = struct{}{}
		out = append(out, clean)
	}
	return out, nil
}

func (s *Server) resolvePhotoBackupTargetDir(ctx context.Context, accountID, rawTargetDir string) (string, error) {
	if hasDotDotSegment(rawTargetDir) {
		return "", errors.New("网盘目标备份目录不能包含越界段 (..)")
	}
	cleanTarget := normalizeBrowserVFSPath(rawTargetDir)
	if cleanTarget == "/" {
		return "", errors.New("网盘目标备份目录不能为虚拟根目录 /")
	}
	if s == nil || s.cfg.VFS == nil {
		return cleanTarget, nil
	}
	if _, _, err := s.cfg.VFS.Resolve(cleanTarget); err == nil {
		return cleanTarget, nil
	}
	for _, b := range s.cfg.VFS.ListMounts() {
		if b.Mount.AccountID == accountID {
			if cleanTarget == b.Mount.VFSPath || strings.HasPrefix(cleanTarget, b.Mount.VFSPath+"/") {
				return cleanTarget, nil
			}
			return stdpath.Join(b.Mount.VFSPath, cleanTarget), nil
		}
	}
	if s.cfg.Store != nil {
		if mounts, err := s.cfg.Store.ListMounts(ctx); err == nil {
			for _, m := range mounts {
				if m.AccountID == accountID && strings.TrimSpace(m.VFSPath) != "" {
					mp := normalizeBrowserVFSPath(m.VFSPath)
					if cleanTarget == mp || strings.HasPrefix(cleanTarget, mp+"/") {
						return cleanTarget, nil
					}
					return stdpath.Join(mp, cleanTarget), nil
				}
			}
		}
	}
	return cleanTarget, nil
}

func (s *Server) handleGetMobilePhotoBackup(w http.ResponseWriter, r *http.Request) {
	if s.cfg.Store == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "存储层未初始化")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()

	cfg, err := s.cfg.Store.GetMobilePhotoBackup(ctx)
	if err != nil {
		if errors.Is(err, errs.ErrNotFound) {
			writeJSON(w, http.StatusOK, map[string]any{"config": nil})
			return
		}
		writeJSONError(w, errs.HTTPStatus(err), err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"config": toMobilePhotoBackupDTO(cfg)})
}

func (s *Server) handleSaveMobilePhotoBackup(w http.ResponseWriter, r *http.Request) {
	if s.cfg.Store == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "存储层未初始化")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()

	var req mobilePhotoBackupSaveRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, 64*1024)).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "请求参数格式非法")
		return
	}

	existing, err := s.cfg.Store.GetMobilePhotoBackup(ctx)
	hasExisting := err == nil

	cfg := store.MobilePhotoBackupConfig{
		ID:             strings.TrimSpace(req.ID),
		AccountID:      strings.TrimSpace(req.AccountID),
		TargetDir:      strings.TrimSpace(req.TargetDir),
		SourceDirsJSON: "[]",
		WifiOnly:       true,
		ChargingOnly:   false,
		BatteryMinPct:  20,
		IntervalMin:    30,
		Enabled:        false,
	}
	if hasExisting {
		if cfg.ID == "" {
			cfg.ID = existing.ID
		}
		if cfg.AccountID == "" {
			cfg.AccountID = existing.AccountID
		}
		if cfg.TargetDir == "" {
			cfg.TargetDir = existing.TargetDir
		}
		cfg.SourceDirsJSON = existing.SourceDirsJSON
		cfg.WifiOnly = existing.WifiOnly
		cfg.ChargingOnly = existing.ChargingOnly
		cfg.BatteryMinPct = existing.BatteryMinPct
		cfg.IntervalMin = existing.IntervalMin
		cfg.Enabled = existing.Enabled
	}

	if cfg.AccountID == "" {
		writeJSONError(w, http.StatusBadRequest, "请选择目标网盘账号")
		return
	}
	if _, accErr := s.cfg.Store.GetAccount(ctx, cfg.AccountID); accErr != nil {
		writeJSONError(w, errs.HTTPStatus(accErr), "目标网盘账号不存在")
		return
	}
	if cfg.TargetDir == "" {
		writeJSONError(w, http.StatusBadRequest, "请填写网盘目标相册备份目录")
		return
	}
	resolvedTarget, targetErr := s.resolvePhotoBackupTargetDir(ctx, cfg.AccountID, cfg.TargetDir)
	if targetErr != nil {
		writeJSONError(w, http.StatusBadRequest, targetErr.Error())
		return
	}
	cfg.TargetDir = resolvedTarget

	if req.SourceDirs != nil {
		cleanDirs, dirErr := sanitizeSourceDirs(*req.SourceDirs)
		if dirErr != nil {
			writeJSONError(w, http.StatusBadRequest, dirErr.Error())
			return
		}
		encoded, encErr := json.Marshal(cleanDirs)
		if encErr != nil {
			writeJSONError(w, http.StatusBadRequest, "序列化本地相册目录失败")
			return
		}
		cfg.SourceDirsJSON = string(encoded)
	}
	if req.WifiOnly != nil {
		cfg.WifiOnly = *req.WifiOnly
	}
	if req.ChargingOnly != nil {
		cfg.ChargingOnly = *req.ChargingOnly
	}
	if req.BatteryMinPct != nil {
		if *req.BatteryMinPct < 0 || *req.BatteryMinPct > 100 {
			writeJSONError(w, http.StatusBadRequest, "最低电量阈值必须在 0～100 之间")
			return
		}
		cfg.BatteryMinPct = *req.BatteryMinPct
	}
	if req.IntervalMin != nil {
		if *req.IntervalMin <= 0 {
			writeJSONError(w, http.StatusBadRequest, "备份周期（分钟）必须大于 0")
			return
		}
		cfg.IntervalMin = *req.IntervalMin
	}
	if req.Enabled != nil {
		cfg.Enabled = *req.Enabled
	}

	saved, saveErr := s.cfg.Store.SaveMobilePhotoBackup(ctx, cfg)
	if saveErr != nil {
		writeJSONError(w, http.StatusBadRequest, saveErr.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"config": toMobilePhotoBackupDTO(saved)})
}

func (s *Server) handleRunMobilePhotoBackup(w http.ResponseWriter, r *http.Request) {
	if s.cfg.Store == nil || s.cfg.VFS == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "存储或虚拟文件系统未初始化")
		return
	}
	var req struct {
		SourceDirs []string `json:"source_dirs"`
	}
	if r.Body != nil {
		if err := json.NewDecoder(io.LimitReader(r.Body, 32*1024)).Decode(&req); err != nil && !errors.Is(err, io.EOF) {
			writeJSONError(w, http.StatusBadRequest, "请求参数格式非法")
			return
		}
	}

	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Minute)
	defer cancel()

	res, err := RunMobilePhotoBackup(ctx, s.cfg.Store, s.cfg.VFS, s.cfg.Xfer, MobilePhotoBackupRunOptions{
		SourceDirs:             req.SourceDirs,
		IgnoreDisabled:         true,
		SkipPowerGateIfUnknown: true,
	})
	if err != nil {
		if errors.Is(err, errs.ErrNotFound) {
			writeJSONError(w, http.StatusNotFound, "尚未配置移动端自动相册备份")
			return
		}
		writeJSONError(w, errs.HTTPStatus(err), err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"uploaded":       res.Uploaded,
		"skipped":        res.Skipped,
		"err":            res.Err,
		"blocked_reason": res.BlockedReason,
	})
}

func isPhotoBackupMediaFile(name string) bool {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" || strings.HasPrefix(trimmed, ".") {
		return false
	}
	lower := strings.ToLower(trimmed)
	if strings.HasSuffix(lower, ".tmp") || strings.HasSuffix(lower, ".part") ||
		strings.HasSuffix(lower, ".pending") || strings.HasSuffix(lower, ".crdownload") {
		return false
	}
	switch strings.ToLower(filepath.Ext(lower)) {
	case ".jpg", ".jpeg", ".png", ".webp", ".heic", ".heif", ".gif", ".mp4", ".mov", ".mkv":
		return true
	default:
		return false
	}
}

func isPhotoBackupWifiBlocked(eng *xfer.Engine, cfgWifiOnly bool) bool {
	if eng == nil {
		return false
	}
	if eng.IsWifiOnlyBlocked() {
		return true
	}
	if !cfgWifiOnly {
		return false
	}
	pol := eng.GetNetworkPolicy()
	if pol.PausedByNetwork || pol.Metered {
		return true
	}
	nt := strings.ToLower(strings.TrimSpace(pol.NetworkType))
	return nt == "cellular" || nt == "mobile" || nt == "none" || nt == "offline"
}

func ensureMobileVFSFolder(ctx context.Context, vfsInst *vfs.VFS, vfsDir string) error {
	cleanDir := normalizeBrowserVFSPath(vfsDir)
	if cleanDir == "/" {
		return nil
	}
	binding, _, err := vfsInst.Resolve(cleanDir)
	if err != nil {
		return err
	}
	mountRoot := binding.Mount.VFSPath
	if cleanDir == mountRoot {
		return nil
	}
	rel := strings.TrimPrefix(cleanDir, mountRoot+"/")
	cur := mountRoot
	for _, seg := range strings.Split(rel, "/") {
		if seg == "" {
			continue
		}
		cur = stdpath.Join(cur, seg)
		ent, stErr := vfsInst.Stat(ctx, cur)
		if stErr == nil {
			if !ent.IsDir {
				return errs.WrapWithDetail(errs.ErrNotDir, binding.Driver.DriverName(), "photo_backup_mkdir", "not_dir", "远端备份路径存在同名文件: "+cur, nil)
			}
			continue
		}
		if !errors.Is(stErr, errs.ErrNotFound) {
			return stErr
		}
		if mkErr := vfsInst.MakeDir(ctx, cur); mkErr != nil && !errors.Is(mkErr, errs.ErrAlreadyExists) {
			return mkErr
		}
	}
	return nil
}

func ensurePhotoBackupStateAnchorJob(ctx context.Context, st *store.Store, cfg store.MobilePhotoBackupConfig, firstSrcDir string) error {
	stateJobID := mobilePhotoBackupJobPrefix + cfg.ID
	if _, err := st.GetBackupJob(ctx, stateJobID); err == nil {
		return nil
	} else if !errors.Is(err, errs.ErrNotFound) {
		return err
	}
	return st.SaveBackupJob(ctx, store.BackupJob{
		ID:           stateJobID,
		AccountID:    cfg.AccountID,
		Label:        "移动端相册自动增量备份(" + cfg.ID + ")",
		LocalDir:     firstSrcDir,
		RemoteVFSDir: cfg.TargetDir,
		Enabled:      false,
		ScheduleCron: "",
	})
}

// RunMobilePhotoBackup 执行 Android 自动相册增量备份扫描与门控检查（供 HTTP API 与 Android JNI 桥共用）。
func RunMobilePhotoBackup(
	ctx context.Context,
	st *store.Store,
	vfsInst *vfs.VFS,
	xferEng *xfer.Engine,
	opts MobilePhotoBackupRunOptions,
) (MobilePhotoBackupRunResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if st == nil || vfsInst == nil {
		return MobilePhotoBackupRunResult{}, errs.WrapWithDetail(errs.ErrNotSupported, "mobile", "photo_backup", "not_initialized", "存储或 VFS 尚未初始化", nil)
	}

	cfg, err := st.GetMobilePhotoBackup(ctx)
	if err != nil {
		return MobilePhotoBackupRunResult{}, err
	}

	res := MobilePhotoBackupRunResult{
		ConfigID: cfg.ID,
		Enabled:  cfg.Enabled,
	}
	if !opts.IgnoreDisabled && !cfg.Enabled {
		res.BlockedReason = "disabled"
		return res, nil
	}

	nowUnix := time.Now().Unix()

	if isPhotoBackupWifiBlocked(xferEng, cfg.WifiOnly) {
		res.BlockedReason = "wifi_only"
		res.Err = "仅 Wi-Fi 策略生效，当前网络受限已暂停相册备份"
		_ = st.UpdateMobilePhotoBackupStats(ctx, cfg.ID, nowUnix, 0, 0, res.Err)
		return res, nil
	}

	if !opts.SkipPowerGateIfUnknown || opts.PowerKnown {
		if cfg.ChargingOnly && (!opts.PowerKnown || !opts.Charging) {
			res.BlockedReason = "not_charging"
			res.Err = "已启用仅充电时备份，当前未处于充电状态"
			_ = st.UpdateMobilePhotoBackupStats(ctx, cfg.ID, nowUnix, 0, 0, res.Err)
			return res, nil
		}
		if cfg.BatteryMinPct > 0 && opts.PowerKnown && opts.BatteryPct < cfg.BatteryMinPct {
			res.BlockedReason = "low_battery"
			res.Err = fmt.Sprintf("当前电量 %d%% 低于最低阈值 %d%%", opts.BatteryPct, cfg.BatteryMinPct)
			_ = st.UpdateMobilePhotoBackupStats(ctx, cfg.ID, nowUnix, 0, 0, res.Err)
			return res, nil
		}
	}

	rawDirs := opts.SourceDirs
	if len(rawDirs) == 0 {
		rawDirs = parseSourceDirsJSON(cfg.SourceDirsJSON)
	}
	sourceDirs, dirErr := sanitizeSourceDirs(rawDirs)
	if dirErr != nil {
		res.Err = dirErr.Error()
		_ = st.UpdateMobilePhotoBackupStats(ctx, cfg.ID, nowUnix, 0, 0, res.Err)
		return res, nil
	}
	if len(sourceDirs) == 0 {
		res.Err = "未配置本地相册扫描目录"
		_ = st.UpdateMobilePhotoBackupStats(ctx, cfg.ID, nowUnix, 0, 0, res.Err)
		return res, nil
	}

	targetRoot := normalizeBrowserVFSPath(cfg.TargetDir)
	binding, _, resErr := vfsInst.Resolve(targetRoot)
	if resErr != nil {
		res.Err = resErr.Error()
		_ = st.UpdateMobilePhotoBackupStats(ctx, cfg.ID, nowUnix, 0, 0, res.Err)
		return res, resErr
	}
	if binding.Mount.ReadOnly {
		permErr := errs.WrapWithDetail(errs.ErrPermission, binding.Driver.DriverName(), "photo_backup", "read_only_mount", "目标挂载点处于只读模式", nil)
		res.Err = permErr.Error()
		_ = st.UpdateMobilePhotoBackupStats(ctx, cfg.ID, nowUnix, 0, 0, res.Err)
		return res, permErr
	}
	drvName := ""
	if binding.Driver != nil {
		drvName = binding.Driver.DriverName()
	}
	routeCtx := driver.WithAccountRoute(ctx, driver.AccountRoute{
		AccountID:  binding.Mount.AccountID,
		DriverName: drvName,
	})

	if anchorErr := ensurePhotoBackupStateAnchorJob(ctx, st, cfg, sourceDirs[0]); anchorErr != nil {
		res.Err = anchorErr.Error()
		_ = st.UpdateMobilePhotoBackupStats(ctx, cfg.ID, nowUnix, 0, 0, res.Err)
		return res, anchorErr
	}

	stateJobID := mobilePhotoBackupJobPrefix + cfg.ID
	multiRoot := len(sourceDirs) > 1
	copyBuf := make([]byte, 256*1024)
	var firstErrMsg string

	for _, srcDir := range sourceDirs {
		if ctx.Err() != nil {
			break
		}
		dirInfo, stErr := os.Stat(srcDir)
		if stErr != nil || !dirInfo.IsDir() {
			if firstErrMsg == "" && !os.IsNotExist(stErr) && stErr != nil {
				firstErrMsg = stErr.Error()
			}
			continue
		}

		rootPrefix := filepath.Base(srcDir)
		_ = filepath.WalkDir(srcDir, func(fullPath string, d fs.DirEntry, walkErr error) error {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if walkErr != nil {
				if firstErrMsg == "" {
					firstErrMsg = walkErr.Error()
				}
				return nil
			}
			name := d.Name()
			if d.IsDir() {
				if fullPath != srcDir && strings.HasPrefix(name, ".") {
					return filepath.SkipDir
				}
				return nil
			}
			if !isPhotoBackupMediaFile(name) {
				return nil
			}
			info, infoErr := d.Info()
			if infoErr != nil {
				if firstErrMsg == "" {
					firstErrMsg = infoErr.Error()
				}
				return nil
			}

			rel, relErr := filepath.Rel(srcDir, fullPath)
			if relErr != nil {
				return nil
			}
			relSlash := filepath.ToSlash(rel)
			if multiRoot {
				relSlash = stdpath.Join(rootPrefix, relSlash)
			}
			relSlash = strings.TrimPrefix(stdpath.Clean(relSlash), "/")
			if relSlash == "" || relSlash == "." || hasDotDotSegment(relSlash) {
				return nil
			}

			fileSize := info.Size()
			fileMTime := info.ModTime().Unix()
			prev, prevErr := st.GetBackupState(ctx, stateJobID, relSlash)
			if prevErr == nil && prev.FailCount == 0 && prev.Size == fileSize && prev.MTime == fileMTime {
				res.Skipped++
				return nil
			}

			remotePath := stdpath.Join(targetRoot, relSlash)
			if mkErr := ensureMobileVFSFolder(routeCtx, vfsInst, stdpath.Dir(remotePath)); mkErr != nil {
				if firstErrMsg == "" {
					firstErrMsg = mkErr.Error()
				}
				_ = st.UpsertBackupState(ctx, store.BackupState{
					JobID:     stateJobID,
					RelPath:   relSlash,
					Size:      fileSize,
					MTime:     fileMTime,
					SyncedAt:  time.Now().Unix(),
					FailCount: prev.FailCount + 1,
					LastErr:   mkErr.Error(),
				})
				return nil
			}

			if vfs.RequiresPreDeleteOnOverwrite(binding.Driver) {
				if _, existErr := vfsInst.Stat(routeCtx, remotePath); existErr == nil {
					_ = vfsInst.Remove(routeCtx, remotePath)
				}
			}

			upErr := uploadLocalFileToVFS(routeCtx, vfsInst, fullPath, remotePath, copyBuf)
			if upErr != nil {
				if firstErrMsg == "" {
					firstErrMsg = upErr.Error()
				}
				_ = st.UpsertBackupState(ctx, store.BackupState{
					JobID:     stateJobID,
					RelPath:   relSlash,
					Size:      fileSize,
					MTime:     fileMTime,
					SyncedAt:  time.Now().Unix(),
					FailCount: prev.FailCount + 1,
					LastErr:   upErr.Error(),
				})
				return nil
			}

			if uErr := st.UpsertBackupState(ctx, store.BackupState{
				JobID:     stateJobID,
				RelPath:   relSlash,
				Size:      fileSize,
				MTime:     fileMTime,
				SyncedAt:  time.Now().Unix(),
				FailCount: 0,
				LastErr:   "",
			}); uErr != nil && firstErrMsg == "" {
				firstErrMsg = uErr.Error()
			}
			res.Uploaded++
			return nil
		})
	}

	res.Err = firstErrMsg
	_ = st.UpdateMobilePhotoBackupStats(ctx, cfg.ID, time.Now().Unix(), res.Uploaded, res.Skipped, res.Err)
	return res, nil
}

func uploadLocalFileToVFS(ctx context.Context, vfsInst *vfs.VFS, localPath, remoteVFSPath string, buf []byte) error {
	f, err := os.Open(localPath)
	if err != nil {
		return err
	}
	defer f.Close()

	wh, err := vfsInst.OpenWrite(ctx, remoteVFSPath)
	if err != nil {
		return err
	}
	if _, cpErr := io.CopyBuffer(wh, f, buf); cpErr != nil {
		_ = wh.Close()
		return cpErr
	}
	return wh.Close()
}
