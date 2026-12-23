package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	stdpath "path"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/platform"
	"github.com/lcq3327/rockpan/core/store"
	"github.com/lcq3327/rockpan/core/vfs"
)

// DefaultMountVolumeName 生成 V2.2 默认本地挂载磁盘标识格式：「XX 网盘 - 4 位大写随机码」（D-021）。
func DefaultMountVolumeName(driverName string) string {
	base := strings.TrimSpace(friendlyDriverTitle(driverName))
	if base == "" {
		base = "云盘"
	}
	hexCode, err := randomHex(2)
	if err != nil || len(hexCode) < 4 {
		hexCode = "0000"
	} else {
		hexCode = strings.ToUpper(hexCode[:4])
	}
	return fmt.Sprintf("%s - %s", base, hexCode)
}

// ValidateVolumeName 校验自定义本地挂载盘名称，禁止空串、超长、控制字符与非法文件卷标字符。
func ValidateVolumeName(raw string) (string, error) {
	cleaned := strings.TrimSpace(raw)
	if cleaned == "" {
		return "", fmt.Errorf("本地挂载盘名称不能为空")
	}
	if utf8.RuneCountInString(cleaned) > 64 {
		return "", fmt.Errorf("本地挂载盘名称不能超过 64 个字符")
	}
	for _, r := range cleaned {
		if unicode.IsControl(r) || strings.ContainsRune(`\/:*?"<>|`, r) {
			return "", fmt.Errorf("本地挂载盘名称包含非法字符 %q", r)
		}
	}
	return cleaned, nil
}

// DriveEntryStatDTO 描述单盘文件或目录的统一属性详情及所属盘实时操作权限（GET /api/drives/{id}/stat）。
type DriveEntryStatDTO struct {
	DriveID      string              `json:"drive_id"`
	DriveName    string              `json:"drive_name"`
	Name         string              `json:"name"`
	Path         string              `json:"path"`
	Size         int64               `json:"size"`
	ModTime      int64               `json:"mod_time"`
	IsDir        bool                `json:"is_dir"`
	Category     string              `json:"category"`
	Hash         string              `json:"hash,omitempty"`
	InCryptScope bool                `json:"in_crypt_scope"`
	ItemCount    int                 `json:"item_count,omitempty"`
	FolderCount  int                 `json:"folder_count,omitempty"`
	FileCount    int                 `json:"file_count,omitempty"`
	TotalSize    int64               `json:"total_size,omitempty"`
	DeepComputed bool                `json:"deep_computed"`
	Permissions  DrivePermissionsDTO `json:"permissions"`
}

func readOnlyDrivePermissions(reason string) DrivePermissionsDTO {
	if strings.TrimSpace(reason) == "" {
		reason = "当前网盘处于只读状态"
	}
	return DrivePermissionsDTO{
		CanMkdir:          false,
		CanCreateFile:     false,
		CanRename:         false,
		CanMove:           false,
		CanCopy:           false,
		CanDelete:         false,
		CanUpload:         false,
		DeleteGateEnabled: false,
		ReadOnlyReason:    reason,
	}
}

func (s *Server) computeDrivePermissions(ctx context.Context, acc store.Account, m store.Mount, isTempShare bool) DrivePermissionsDTO {
	if isTempShare {
		return readOnlyDrivePermissions("临时分享挂载仅支持只读浏览，无法新建、编辑或删除")
	}
	if m.ReadOnly {
		return readOnlyDrivePermissions("该网盘已开启只读模式，可在网盘设置中关闭后进行编辑")
	}
	switch strings.ToLower(strings.TrimSpace(acc.Status)) {
	case "need_relogin":
		return readOnlyDrivePermissions("网盘授权已失效，请重新登录后再执行新建、编辑或删除")
	case "disabled":
		return readOnlyDrivePermissions("该网盘账号已停用，无法执行编辑操作")
	}

	var activeDrv driver.FSDriver
	if s != nil && s.cfg.VFS != nil && strings.TrimSpace(m.VFSPath) != "" {
		for _, b := range s.cfg.VFS.ListMounts() {
			if b.Mount.VFSPath == m.VFSPath && b.Driver != nil {
				activeDrv = vfs.UnwrapDriver(b.Driver)
				break
			}
		}
	}
	caps := driver.InspectCapabilities(activeDrv, acc.Driver)
	allowDel := s.isVFSDeleteAllowed(ctx)

	dto := DrivePermissionsDTO{
		CanMkdir:          caps.CanMkdir,
		CanCreateFile:     caps.CanCreateFile,
		CanRename:         caps.CanRename,
		CanMove:           caps.CanMove,
		CanCopy:           caps.CanUpload || caps.CanMkdir,
		CanDelete:         caps.CanDelete && allowDel,
		CanUpload:         caps.CanUpload,
		DeleteGateEnabled: allowDel,
	}
	if !dto.CanMkdir && !dto.CanCreateFile && !dto.CanRename && !dto.CanMove && !dto.CanUpload {
		reason := strings.TrimSpace(caps.ReadOnlyReason)
		if reason == "" {
			reason = "当前网盘驱动为只读模式，不支持写入或编辑"
		}
		dto.ReadOnlyReason = reason
	}
	return dto
}

func (s *Server) fillDrivePermissionsAndVolume(ctx context.Context, acc store.Account, m store.Mount, dto *DriveEntityDTO) {
	if dto == nil {
		return
	}
	volName := strings.TrimSpace(m.VolumeName)
	if volName == "" {
		volName = strings.TrimSpace(acc.Label)
	}
	if volName == "" {
		volName = DefaultMountVolumeName(acc.Driver)
	}
	dto.VolumeName = volName
	dto.Permissions = s.computeDrivePermissions(ctx, acc, m, dto.IsTempShare)
}

func (s *Server) applyLiveVolumeRename(ctx context.Context, m store.Mount) error {
	if s.cfg.Platform == nil || strings.TrimSpace(m.Letter) == "" || strings.TrimSpace(m.VolumeName) == "" {
		return nil
	}
	if renamer, ok := s.cfg.Platform.(platform.VolumeRenamer); ok {
		return renamer.RenameVolume(ctx, m.Letter, m.VolumeName)
	}
	return nil
}

func isTempShareBinding(b vfs.MountBinding) bool {
	if strings.HasPrefix(strings.TrimSpace(b.Mount.ID), "shmnt-") {
		return true
	}
	if b.Driver != nil && strings.HasSuffix(strings.ToLower(strings.TrimSpace(b.Driver.DriverName())), "share") {
		return true
	}
	return false
}

func (s *Server) checkVFSBindingPermission(ctx context.Context, b vfs.MountBinding, op string) (status int, code string, msg string) {
	if isTempShareBinding(b) {
		return http.StatusForbidden, "temp_share_readonly", "临时分享挂载仅支持只读浏览，无法新建、编辑、移动或删除"
	}
	if b.Mount.ReadOnly {
		return http.StatusForbidden, "read_only_mount", "该网盘已开启只读模式，可在网盘设置中关闭后进行编辑"
	}

	drvName := ""
	var rawDrv driver.FSDriver
	if b.Driver != nil {
		rawDrv = vfs.UnwrapDriver(b.Driver)
		drvName = rawDrv.DriverName()
	}

	if s != nil && s.cfg.Store != nil && strings.TrimSpace(b.Mount.AccountID) != "" {
		if acc, err := s.cfg.Store.GetAccount(ctx, b.Mount.AccountID); err == nil {
			if drvName == "" {
				drvName = acc.Driver
			}
			switch strings.ToLower(strings.TrimSpace(acc.Status)) {
			case "need_relogin":
				return http.StatusForbidden, "need_relogin", "网盘授权已失效，请重新登录后再执行该操作"
			case "disabled":
				return http.StatusForbidden, "account_disabled", "该网盘账号已停用，禁止操作"
			}
		}
	}

	caps := driver.InspectCapabilities(rawDrv, drvName)
	switch op {
	case "mkdir":
		if !caps.CanMkdir {
			return http.StatusNotImplemented, "driver_unsupported", pickCapabilityReason(caps.ReadOnlyReason, "当前网盘驱动不支持新建文件夹")
		}
	case "create_file":
		if !caps.CanCreateFile {
			return http.StatusNotImplemented, "driver_unsupported", pickCapabilityReason(caps.ReadOnlyReason, "当前网盘驱动不支持新建空白文件")
		}
	case "rename":
		if !caps.CanRename {
			return http.StatusNotImplemented, "driver_unsupported", pickCapabilityReason(caps.ReadOnlyReason, "当前网盘驱动不支持重命名")
		}
	case "move":
		if !caps.CanMove && !caps.CanRename {
			return http.StatusNotImplemented, "driver_unsupported", pickCapabilityReason(caps.ReadOnlyReason, "当前网盘驱动不支持移动文件")
		}
	case "copy":
		if !caps.CanUpload && !caps.CanMkdir {
			return http.StatusNotImplemented, "driver_unsupported", pickCapabilityReason(caps.ReadOnlyReason, "目标网盘驱动不支持写入，无法复制至此网盘")
		}
	case "delete":
		if !caps.CanDelete {
			return http.StatusNotImplemented, "driver_unsupported", pickCapabilityReason(caps.ReadOnlyReason, "当前网盘驱动不支持删除操作")
		}
	}
	return 0, "", ""
}

func pickCapabilityReason(custom, fallback string) string {
	if s := strings.TrimSpace(custom); s != "" {
		return s
	}
	return fallback
}

func writeJSONErrorWithCode(w http.ResponseWriter, status int, code, msg string) {
	payload := map[string]any{"error": msg}
	if strings.TrimSpace(code) != "" {
		payload["code"] = code
	}
	writeJSON(w, status, payload)
}

func (s *Server) handleVFSCreateFile(w http.ResponseWriter, r *http.Request) {
	if s.cfg.VFS == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "虚拟文件系统尚未初始化")
		return
	}
	start := time.Now()
	ctx, cancel := context.WithTimeout(r.Context(), vfsMetaOpTimeout)
	defer cancel()

	var req struct {
		Path       string `json:"path"`
		ParentPath string `json:"parent_path"`
		Name       string `json:"name"`
		OnConflict string `json:"on_conflict"`
		BatchID    string `json:"batch_id"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 8*1024)).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "新建文件参数格式非法")
		return
	}

	policy, polErr := vfs.NormalizeConflictPolicy(req.OnConflict, vfs.ConflictAsk)
	if polErr != nil {
		writeJSONError(w, http.StatusBadRequest, polErr.Error())
		return
	}

	var targetVFS string
	if strings.TrimSpace(req.Path) != "" {
		if hasDotDotSegment(req.Path) {
			writeJSONError(w, http.StatusBadRequest, "禁止云端路径越界访问 (..)")
			return
		}
		targetVFS = normalizeBrowserVFSPath(req.Path)
		if targetVFS == "/" {
			writeJSONError(w, http.StatusBadRequest, "不能直接在虚拟根 / 下新建文件，请先进入具体挂载网盘")
			return
		}
		if !isValidSingleSegmentName(stdpath.Base(targetVFS)) {
			writeJSONError(w, http.StatusBadRequest, "文件名不能为空且不能包含路径分隔符")
			return
		}
	} else {
		if hasDotDotSegment(req.ParentPath) {
			writeJSONError(w, http.StatusBadRequest, "禁止云端路径越界访问 (..)")
			return
		}
		parent := normalizeBrowserVFSPath(req.ParentPath)
		if parent == "/" {
			writeJSONError(w, http.StatusBadRequest, "不能直接在虚拟根 / 下新建文件，请先进入具体挂载网盘")
			return
		}
		leaf := strings.TrimSpace(req.Name)
		if !isValidSingleSegmentName(leaf) {
			writeJSONError(w, http.StatusBadRequest, "文件名不能为空且不能包含路径分隔符")
			return
		}
		targetVFS = stdpath.Join(parent, leaf)
	}

	binding, _, err := s.cfg.VFS.Resolve(targetVFS)
	if err != nil {
		writeJSONError(w, errs.HTTPStatus(err), err.Error())
		return
	}
	if targetVFS == binding.Mount.VFSPath {
		writeJSONError(w, http.StatusForbidden, "不能直接将顶层挂载点作为文件创建")
		return
	}
	if stCode, errCode, reason := s.checkVFSBindingPermission(ctx, binding, "create_file"); stCode != 0 {
		s.RecordAuditEvent(binding.Mount.AccountID, "vfs", "vfs_create_file", targetVFS, time.Since(start), errs.ErrPermission, errCode)
		s.recordVFSOpLog(r.Context(), req.BatchID, "create_file", targetVFS, targetVFS, errors.New(reason), false)
		writeJSONErrorWithCode(w, stCode, errCode, reason)
		return
	}

	finalPath, skipped, err := s.cfg.VFS.CreateEmptyFile(ctx, targetVFS, policy)
	if errors.Is(err, errs.ErrConflict) {
		sugg, _ := s.cfg.VFS.NextUniqueName(ctx, stdpath.Dir(targetVFS), stdpath.Base(targetVFS))
		writeConflictJSON(w, targetVFS, sugg)
		return
	}

	logDst := finalPath
	if logDst == "" {
		logDst = targetVFS
	}
	s.RecordAuditEvent(binding.Mount.AccountID, "vfs", "vfs_create_file", logDst, time.Since(start), err, "")
	s.recordVFSOpLog(r.Context(), req.BatchID, "create_file", targetVFS, logDst, err, skipped)
	if err != nil {
		writeJSONError(w, errs.HTTPStatus(err), err.Error())
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":              true,
		"path":            finalPath,
		"name":            stdpath.Base(finalPath),
		"skipped":         skipped,
		"conflict_action": string(policy),
	})
}

func (s *Server) handleStatDriveEntry(w http.ResponseWriter, r *http.Request, driveID string) {
	if s.cfg.VFS == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "虚拟文件系统尚未初始化")
		return
	}
	start := time.Now()

	rawPath := strings.TrimSpace(r.URL.Query().Get("path"))
	if hasDotDotSegment(rawPath) {
		writeJSONError(w, http.StatusBadRequest, "禁止云端属性查询路径越界访问 (..)")
		return
	}
	relPath := normalizeBrowserVFSPath(rawPath)

	deepRaw := strings.TrimSpace(r.URL.Query().Get("deep"))
	deep := deepRaw == "1" || strings.EqualFold(deepRaw, "true")

	timeout := vfsMetaOpTimeout
	if deep {
		timeout = vfsBrowserListTimeout
	}
	ctx, cancel := context.WithTimeout(r.Context(), timeout)
	defer cancel()

	if pool, isUnion, pErr := s.tryGetUnionPool(ctx, driveID); pErr != nil {
		writeJSONError(w, errs.HTTPStatus(pErr), pErr.Error())
		return
	} else if isUnion {
		s.handleStatUnionDriveEntry(w, r, *pool, relPath, deep)
		return
	}

	accPtr, tempMeta, err := s.resolveDriveTarget(ctx, driveID)
	if err != nil {
		writeAPIStatusError(w, err)
		return
	}
	binding, isTempShare, scopePrefix, err := s.ensureDriveVFSBinding(ctx, driveID)
	if err != nil {
		writeAPIStatusError(w, err)
		return
	}

	fullVFSPath := joinDriveVFSPath(binding.Mount.VFSPath, relPath)
	ent, err := s.cfg.VFS.Stat(ctx, fullVFSPath)
	if err != nil {
		s.RecordAuditEvent(binding.Mount.AccountID, "drives", "drive_stat", relPath, time.Since(start), err, "")
		writeJSONError(w, errs.HTTPStatus(err), err.Error())
		return
	}

	summary, err := s.cfg.VFS.StatDirSummary(ctx, fullVFSPath, deep)
	if err != nil {
		s.RecordAuditEvent(binding.Mount.AccountID, "drives", "drive_stat", relPath, time.Since(start), err, "")
		writeJSONError(w, errs.HTTPStatus(err), err.Error())
		return
	}

	var driveName string
	var perms DrivePermissionsDTO
	if tempMeta != nil {
		driveName = strings.TrimSpace(tempMeta.Title)
		if driveName == "" {
			driveName = friendlyDriverTitle(tempMeta.Provider) + " 临时分享"
		}
		perms = readOnlyDrivePermissions("临时分享挂载仅支持只读浏览，无法新建、编辑或删除")
	} else if accPtr != nil {
		driveName = strings.TrimSpace(accPtr.Label)
		if driveName == "" {
			driveName = friendlyDriverTitle(accPtr.Driver)
		}
		perms = s.computeDrivePermissions(ctx, *accPtr, binding.Mount, isTempShare)
	}

	entryName := ent.Name
	if relPath == "/" && driveName != "" {
		entryName = driveName
	} else if entryName == "" {
		entryName = stdpath.Base(relPath)
	}

	cryptEnv, _ := s.loadCryptMountEnvelope(ctx, binding.Mount.ID)
	inCrypt := isPathInCryptScope(cryptEnv.Enabled, scopePrefix, relPath) || s.cfg.VFS.IsEncryptedPath(fullVFSPath)

	var modUnix int64
	if !ent.ModTime.IsZero() {
		modUnix = ent.ModTime.Unix()
	}

	s.RecordAuditEvent(binding.Mount.AccountID, "drives", "drive_stat", relPath, time.Since(start), nil, fmt.Sprintf("deep=%v", deep))
	writeJSON(w, http.StatusOK, DriveEntryStatDTO{
		DriveID:      driveID,
		DriveName:    driveName,
		Name:         entryName,
		Path:         relPath,
		Size:         ent.Size,
		ModTime:      modUnix,
		IsDir:        ent.IsDir,
		Category:     inferMediaCategory(entryName, ent.IsDir),
		Hash:         ent.Hash,
		InCryptScope: inCrypt,
		ItemCount:    summary.ItemCount,
		FolderCount:  summary.FolderCount,
		FileCount:    summary.FileCount,
		TotalSize:    summary.TotalSize,
		DeepComputed: summary.DeepComputed,
		Permissions:  perms,
	})
}

func (s *Server) handleRenameDriveVolume(w http.ResponseWriter, r *http.Request, driveID string) {
	start := time.Now()
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()

	var req struct {
		VolumeName string `json:"volume_name"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4*1024)).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "挂载盘改名参数格式非法")
		return
	}
	cleanedVol, err := ValidateVolumeName(req.VolumeName)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}

	if _, isUnion, pErr := s.tryGetUnionPool(ctx, driveID); pErr != nil {
		writeJSONError(w, errs.HTTPStatus(pErr), pErr.Error())
		return
	} else if isUnion {
		writeJSONError(w, http.StatusBadRequest, "多盘合并池请在「合并池与配额」中修改名称")
		return
	}

	accPtr, tempMeta, err := s.resolveDriveTarget(ctx, driveID)
	if err != nil {
		writeAPIStatusError(w, err)
		return
	}
	if tempMeta != nil {
		writeJSONError(w, http.StatusForbidden, "临时分享盘不支持修改本地挂载盘名称")
		return
	}

	m, err := s.ensureDrivePrimaryMount(ctx, *accPtr)
	if err != nil {
		writeAPIStatusError(w, err)
		return
	}

	m.VolumeName = cleanedVol
	if err := s.cfg.Store.SaveMount(ctx, m); err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}

	liveApplied := false
	if _, ok := s.cfg.Platform.(platform.VolumeRenamer); ok && strings.TrimSpace(m.Letter) != "" && s.isMountActiveInPlatform(m) {
		if rErr := s.applyLiveVolumeRename(ctx, m); rErr != nil {
			s.RecordAuditEvent(accPtr.ID, accPtr.Driver, "rename_volume", m.VFSPath, time.Since(start), rErr, cleanedVol)
			s.recordVFSOpLog(r.Context(), "", "rename_volume", m.VFSPath, cleanedVol, rErr, false)
			writeJSONError(w, http.StatusBadGateway, "挂载名称已保存，但实时刷新本地磁盘显示名称失败: "+rErr.Error())
			return
		}
		liveApplied = true
	}

	s.RecordAuditEvent(accPtr.ID, accPtr.Driver, "rename_volume", m.VFSPath, time.Since(start), nil, cleanedVol)
	s.recordVFSOpLog(r.Context(), "", "rename_volume", m.VFSPath, cleanedVol, nil, false)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":           true,
		"id":           accPtr.ID,
		"volume_name":  cleanedVol,
		"letter":       m.Letter,
		"live_applied": liveApplied,
	})
}
