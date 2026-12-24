package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	stdpath "path"
	"sort"
	"strings"
	"time"

	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/store"
	"github.com/lcq3327/rockpan/core/vfs"
)

func (s *Server) tryGetUnionPool(ctx context.Context, driveID string) (*store.UnionPool, bool, error) {
	if s.cfg.Store == nil {
		return nil, false, nil
	}
	cleanID := strings.TrimSpace(driveID)
	if cleanID == "" {
		return nil, false, nil
	}
	pool, err := s.cfg.Store.GetUnionPool(ctx, cleanID)
	if err != nil {
		if errors.Is(err, errs.ErrNotFound) {
			return nil, false, nil
		}
		return nil, false, err
	}
	return &pool, true, nil
}

func isDriveStatusHealthy(status string) bool {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "error", "need_relogin", "disabled", "offline", "disconnected":
		return false
	default:
		return true
	}
}

func (s *Server) computeUnionPoolPermissions(
	ctx context.Context,
	members []store.UnionMember,
	accDriveMap map[string]DriveEntityDTO,
) (DrivePermissionsDTO, bool) {
	allowDel := s.isVFSDeleteAllowed(ctx)
	var perms DrivePermissionsDTO
	perms.DeleteGateEnabled = allowDel
	hasWritable := false
	anyCanDelete := false

	for _, mem := range members {
		if mem.ReadOnly {
			continue
		}
		drv, ok := accDriveMap[mem.AccountID]
		if !ok || !isDriveStatusHealthy(drv.Status) || drv.ReadOnly || drv.Permissions.ReadOnlyReason != "" {
			continue
		}
		hasWritable = true
		if drv.Permissions.CanMkdir {
			perms.CanMkdir = true
		}
		if drv.Permissions.CanCreateFile {
			perms.CanCreateFile = true
		}
		if drv.Permissions.CanRename {
			perms.CanRename = true
		}
		if drv.Permissions.CanMove {
			perms.CanMove = true
		}
		if drv.Permissions.CanCopy {
			perms.CanCopy = true
		}
		if drv.Permissions.CanUpload {
			perms.CanUpload = true
		}
		if drv.Permissions.CanDelete {
			anyCanDelete = true
		}
	}

	if !hasWritable {
		return readOnlyDrivePermissions("合并池内所有成员网盘均为只读或不可用"), false
	}
	perms.CanDelete = anyCanDelete && allowDel
	return perms, true
}

func (s *Server) buildUnionPoolAccountDriveMap(ctx context.Context, members []store.UnionMember) map[string]DriveEntityDTO {
	out := make(map[string]DriveEntityDTO, len(members))
	if s.cfg.Store == nil {
		return out
	}
	mounts, _ := s.cfg.Store.ListMounts(ctx)
	for _, mem := range members {
		if _, seen := out[mem.AccountID]; seen {
			continue
		}
		acc, err := s.cfg.Store.GetAccount(ctx, mem.AccountID)
		if err != nil {
			continue
		}
		out[mem.AccountID] = s.buildAccountDriveDTO(ctx, acc, mounts, nil, nil)
	}
	return out
}

func (s *Server) buildUnionPoolDriveDTO(
	ctx context.Context,
	pool store.UnionPool,
	accDriveMap map[string]DriveEntityDTO,
) DriveEntityDTO {
	members, _ := store.ParseUnionMembers(pool.MembersJSON)
	seenAcc := make(map[string]bool, len(members))
	var aggQuota DriveQuotaDTO
	hasHealthy := false

	for _, mem := range members {
		drv, ok := accDriveMap[mem.AccountID]
		if !ok {
			continue
		}
		if isDriveStatusHealthy(drv.Status) {
			hasHealthy = true
		}
		if !seenAcc[mem.AccountID] {
			seenAcc[mem.AccountID] = true
			if drv.Quota.Total > 0 {
				aggQuota.Total += drv.Quota.Total
				used := drv.Quota.Used
				if used < 0 {
					used = 0
				}
				if used > drv.Quota.Total {
					used = drv.Quota.Total
				}
				aggQuota.Used += used
			}
		}
	}

	status := "ok"
	statusMsg := ""
	if !hasHealthy {
		status = "error"
		statusMsg = "合并池成员网盘均不可用"
	}

	perms, hasWritable := s.computeUnionPoolPermissions(ctx, members, accDriveMap)
	return DriveEntityDTO{
		ID:                pool.ID,
		Name:              pool.Name,
		VolumeName:        pool.Name,
		Driver:            "UnionPool",
		DriverTitle:       "多盘合并池",
		Status:            status,
		StatusMsg:         statusMsg,
		IsTempShare:       false,
		IsUnionPool:       true,
		UnionMemberCount:  len(members),
		UnionWritePolicy:  pool.WritePolicy,
		UnionReadPolicy:   pool.ReadPolicy,
		Letter:            "",
		Mounted:           status == "ok",
		AutoMount:         true,
		ReadOnly:          !hasWritable,
		Profile:           vfs.ProfileStream,
		LinkMode:          "auto",
		EffectiveLinkMode: "auto",
		ProxyMode:         ProxyModeDirect,
		Quota:             aggQuota,
		Permissions:       perms,
		UpdatedAt:         pool.UpdatedAt,
	}
}

func (s *Server) findMountBindingByVFSPath(mountVFSPath string) (vfs.MountBinding, bool) {
	if s.cfg.VFS == nil {
		return vfs.MountBinding{}, false
	}
	for _, b := range s.cfg.VFS.ListMounts() {
		if b.Mount.VFSPath == mountVFSPath {
			return b, true
		}
	}
	return vfs.MountBinding{}, false
}

func (s *Server) resolveUnionPoolEntryVFS(
	ctx context.Context,
	poolID string,
	relPath string,
) (store.UnionPool, vfs.MountBinding, string, string, driver.Entry, error) {
	if s.cfg.Store == nil || s.cfg.VFS == nil {
		return store.UnionPool{}, vfs.MountBinding{}, "", "", driver.Entry{}, &apiStatusError{http.StatusServiceUnavailable, "存储或虚拟文件系统服务尚未就绪"}
	}
	cleanRel := normalizeBrowserVFSPath(relPath)
	pool, err := s.cfg.Store.GetUnionPool(ctx, poolID)
	if err != nil {
		return store.UnionPool{}, vfs.MountBinding{}, "", "", driver.Entry{}, err
	}
	members, err := store.ParseUnionMembers(pool.MembersJSON)
	if err != nil {
		return pool, vfs.MountBinding{}, "", "", driver.Entry{}, err
	}
	bindings, bindErrs, stCode, _, errMsg := s.resolveUnionMemberBindings(ctx, members)
	if stCode != 0 {
		return pool, vfs.MountBinding{}, "", "", driver.Entry{}, &apiStatusError{stCode, errMsg}
	}

	sort.SliceStable(bindings, func(i, j int) bool {
		return bindings[i].Priority < bindings[j].Priority
	})

	parentDir := stdpath.Dir(cleanRel)
	firstFoundDirMatched := false
	var lastErr error

	for _, mb := range bindings {
		if pool.ReadPolicy == store.UnionReadFirstFound && firstFoundDirMatched {
			break
		}
		if pool.ReadPolicy == store.UnionReadFirstFound {
			parentVFS, pErr := vfs.JoinUnionMemberVFSPath(mb.MountVFSPath, mb.RootPath, parentDir)
			if pErr == nil {
				if _, dErr := s.cfg.VFS.Stat(ctx, parentVFS); dErr == nil {
					firstFoundDirMatched = true
				}
			}
		}

		fullVFS, pErr := vfs.JoinUnionMemberVFSPath(mb.MountVFSPath, mb.RootPath, cleanRel)
		if pErr != nil {
			lastErr = pErr
			continue
		}
		ent, stErr := s.cfg.VFS.Stat(ctx, fullVFS)
		if stErr == nil {
			resolvedBinding, ok := s.findMountBindingByVFSPath(mb.MountVFSPath)
			if !ok {
				resolvedBinding, _, _, _ = s.ensureDriveVFSBinding(ctx, mb.AccountID)
			}
			return pool, resolvedBinding, fullVFS, mb.AccountID, ent, nil
		}
		if !errors.Is(stErr, errs.ErrNotFound) {
			lastErr = stErr
		}
	}

	if lastErr != nil {
		return pool, vfs.MountBinding{}, "", "", driver.Entry{}, lastErr
	}
	if len(bindings) == 0 && len(bindErrs) > 0 {
		return pool, vfs.MountBinding{}, "", "", driver.Entry{}, &apiStatusError{http.StatusBadGateway, "合并池成员不可用: " + bindErrs[0].Error}
	}
	return pool, vfs.MountBinding{}, "", "", driver.Entry{}, errs.Wrap(errs.ErrNotFound, "unions", "resolve_entry", nil)
}

func (s *Server) resolveDriveReadFileVFS(ctx context.Context, driveID, relPath string) (vfs.MountBinding, string, error) {
	pool, isUnion, err := s.tryGetUnionPool(ctx, driveID)
	if err != nil {
		return vfs.MountBinding{}, "", err
	}
	if isUnion {
		_, binding, fullVFS, _, _, rErr := s.resolveUnionPoolEntryVFS(ctx, pool.ID, relPath)
		return binding, fullVFS, rErr
	}
	binding, _, _, err := s.ensureDriveVFSBinding(ctx, driveID)
	if err != nil {
		return vfs.MountBinding{}, "", err
	}
	return binding, joinDriveVFSPath(binding.Mount.VFSPath, relPath), nil
}

func (s *Server) handleListUnionDriveFiles(
	w http.ResponseWriter,
	r *http.Request,
	pool store.UnionPool,
	relDir, sortBy, order, query string,
) {
	if s.cfg.Store == nil || s.cfg.VFS == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "存储或虚拟文件系统服务尚未就绪")
		return
	}
	start := time.Now()
	ctx, cancel := context.WithTimeout(r.Context(), unionListTimeout)
	defer cancel()

	members, err := store.ParseUnionMembers(pool.MembersJSON)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	bindings, bindErrs, stCode, errCode, errMsg := s.resolveUnionMemberBindings(ctx, members)
	if stCode != 0 {
		writeJSONErrorWithCode(w, stCode, errCode, errMsg)
		return
	}

	entries, listErrs, err := vfs.ListUnion(ctx, s.cfg.VFS, bindings, pool.ReadPolicy, relDir)
	s.RecordAuditEvent("", "unions", "union_drive_ls", pool.ID+":"+relDir, time.Since(start), err, "")
	if err != nil {
		writeJSONError(w, errs.HTTPStatus(err), err.Error())
		return
	}
	if len(entries) == 0 && len(bindings) == 0 && len(bindErrs) > 0 {
		writeJSONError(w, http.StatusBadGateway, "合并池成员不可用: "+bindErrs[0].Error)
		return
	}

	mountVFSPathByAcc := make(map[string]string, len(bindings))
	for _, mb := range bindings {
		mountVFSPathByAcc[mb.AccountID] = mb.MountVFSPath
	}

	lowerQ := strings.ToLower(query)
	items := make([]DriveFileEntryDTO, 0, len(entries))
	for _, ent := range entries {
		if lowerQ != "" && !strings.Contains(strings.ToLower(ent.Name), lowerQ) {
			continue
		}
		var modUnix int64
		if !ent.ModTime.IsZero() {
			modUnix = ent.ModTime.Unix()
		}
		srcPath := ent.Path
		if rootVFS, ok := mountVFSPathByAcc[ent.SourceAccountID]; ok && ent.SourceVFSPath != "" {
			srcPath = driveRelPathFromVFS(rootVFS, ent.SourceVFSPath)
		}
		items = append(items, DriveFileEntryDTO{
			Name:          ent.Name,
			Path:          ent.Path,
			Size:          ent.Size,
			ModTime:       modUnix,
			IsDir:         ent.IsDir,
			Category:      inferMediaCategory(ent.Name, ent.IsDir),
			Hash:          ent.Hash,
			InCryptScope:  false,
			SourceDriveID: ent.SourceAccountID,
			SourcePath:    srcPath,
			SourceCount:   ent.SourceCount,
		})
	}

	sort.Slice(items, func(i, j int) bool {
		if items[i].IsDir != items[j].IsDir {
			return items[i].IsDir
		}
		var cmp int
		switch sortBy {
		case "size":
			switch {
			case items[i].Size < items[j].Size:
				cmp = -1
			case items[i].Size > items[j].Size:
				cmp = 1
			default:
				cmp = strings.Compare(strings.ToLower(items[i].Name), strings.ToLower(items[j].Name))
			}
		case "mtime":
			switch {
			case items[i].ModTime < items[j].ModTime:
				cmp = -1
			case items[i].ModTime > items[j].ModTime:
				cmp = 1
			default:
				cmp = strings.Compare(strings.ToLower(items[i].Name), strings.ToLower(items[j].Name))
			}
		default:
			cmp = strings.Compare(strings.ToLower(items[i].Name), strings.ToLower(items[j].Name))
		}
		if order == "desc" {
			return cmp > 0
		}
		return cmp < 0
	})

	crumbs := []BrowserBreadcrumb{{Label: "/", Path: "/"}}
	if relDir != "/" {
		cur := ""
		for _, seg := range strings.Split(strings.TrimPrefix(relDir, "/"), "/") {
			if seg == "" {
				continue
			}
			cur += "/" + seg
			crumbs = append(crumbs, BrowserBreadcrumb{Label: seg, Path: cur})
		}
	}
	parentPath := ""
	if relDir != "/" {
		parentPath = stdpath.Dir(relDir)
	}

	accDriveMap := s.buildUnionPoolAccountDriveMap(ctx, members)
	_, hasWritable := s.computeUnionPoolPermissions(ctx, members, accDriveMap)
	dto := s.buildUnionPoolDriveDTO(ctx, pool, accDriveMap)

	allErrs := make([]vfs.UnionMemberError, 0, len(bindErrs)+len(listErrs))
	allErrs = append(allErrs, bindErrs...)
	allErrs = append(allErrs, listErrs...)

	writeJSON(w, http.StatusOK, map[string]any{
		"drive_id":           pool.ID,
		"path":               relDir,
		"parent_path":        parentPath,
		"sort_by":            sortBy,
		"order":              order,
		"query":              query,
		"mounted":            dto.Mounted,
		"letter":             "",
		"read_only":          !hasWritable,
		"allow_delete":       s.isVFSDeleteAllowed(ctx),
		"crypt_enabled":      false,
		"crypt_scope_prefix": "",
		"breadcrumbs":        crumbs,
		"entries":            items,
		"member_errors":      allErrs,
	})
}

func (s *Server) computeUnionDirCounts(
	ctx context.Context,
	pool store.UnionPool,
	bindings []vfs.UnionMemberBinding,
	relDir string,
	deep bool,
) (itemCount, folderCount, fileCount int, totalSize int64, deepComputed bool) {
	entries, _, err := vfs.ListUnion(ctx, s.cfg.VFS, bindings, pool.ReadPolicy, relDir)
	if err != nil {
		return 0, 0, 0, 0, false
	}
	if !deep {
		itemCount = len(entries)
		for _, ent := range entries {
			if ent.IsDir {
				folderCount++
			} else {
				fileCount++
				totalSize += ent.Size
			}
		}
		return itemCount, folderCount, fileCount, totalSize, false
	}

	// 有限深度递归统计，防止超深或循环异常目录拖垮请求。
	type walkItem struct {
		path  string
		depth int
	}
	queue := []walkItem{{path: relDir, depth: 0}}
	visited := 0
	const maxDirs = 200
	const maxDepth = 12
	for len(queue) > 0 && visited < maxDirs {
		cur := queue[0]
		queue = queue[1:]
		visited++
		children, _, lErr := vfs.ListUnion(ctx, s.cfg.VFS, bindings, pool.ReadPolicy, cur.path)
		if lErr != nil {
			continue
		}
		if cur.depth == 0 {
			itemCount = len(children)
		}
		for _, ent := range children {
			if ent.IsDir {
				folderCount++
				if cur.depth < maxDepth {
					queue = append(queue, walkItem{path: ent.Path, depth: cur.depth + 1})
				}
			} else {
				fileCount++
				totalSize += ent.Size
			}
		}
	}
	return itemCount, folderCount, fileCount, totalSize, true
}

func (s *Server) handleStatUnionDriveEntry(
	w http.ResponseWriter,
	r *http.Request,
	pool store.UnionPool,
	relPath string,
	deep bool,
) {
	start := time.Now()
	timeout := vfsMetaOpTimeout
	if deep {
		timeout = unionListTimeout
	}
	ctx, cancel := context.WithTimeout(r.Context(), timeout)
	defer cancel()

	members, err := store.ParseUnionMembers(pool.MembersJSON)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	bindings, bindErrs, stCode, errCode, errMsg := s.resolveUnionMemberBindings(ctx, members)
	if stCode != 0 {
		writeJSONErrorWithCode(w, stCode, errCode, errMsg)
		return
	}
	if len(bindings) == 0 && len(bindErrs) > 0 {
		writeJSONError(w, http.StatusBadGateway, "合并池成员不可用: "+bindErrs[0].Error)
		return
	}

	accDriveMap := s.buildUnionPoolAccountDriveMap(ctx, members)
	perms, _ := s.computeUnionPoolPermissions(ctx, members, accDriveMap)

	if relPath == "/" {
		itemCount, folderCount, fileCount, totalSize, deepComputed := s.computeUnionDirCounts(ctx, pool, bindings, "/", deep)
		s.RecordAuditEvent("", "unions", "union_drive_stat", pool.ID+":/", time.Since(start), nil, fmt.Sprintf("deep=%v", deep))
		writeJSON(w, http.StatusOK, DriveEntryStatDTO{
			DriveID:      pool.ID,
			DriveName:    pool.Name,
			Name:         pool.Name,
			Path:         "/",
			Size:         0,
			ModTime:      pool.UpdatedAt,
			IsDir:        true,
			Category:     "dir",
			InCryptScope: false,
			ItemCount:    itemCount,
			FolderCount:  folderCount,
			FileCount:    fileCount,
			TotalSize:    totalSize,
			DeepComputed: deepComputed,
			Permissions:  perms,
		})
		return
	}

	_, _, _, _, ent, err := s.resolveUnionPoolEntryVFS(ctx, pool.ID, relPath)
	if err != nil {
		s.RecordAuditEvent("", "unions", "union_drive_stat", pool.ID+":"+relPath, time.Since(start), err, "")
		writeAPIStatusError(w, err)
		return
	}

	entryName := ent.Name
	if entryName == "" {
		entryName = stdpath.Base(relPath)
	}
	var modUnix int64
	if !ent.ModTime.IsZero() {
		modUnix = ent.ModTime.Unix()
	}

	dto := DriveEntryStatDTO{
		DriveID:      pool.ID,
		DriveName:    pool.Name,
		Name:         entryName,
		Path:         relPath,
		Size:         ent.Size,
		ModTime:      modUnix,
		IsDir:        ent.IsDir,
		Category:     inferMediaCategory(entryName, ent.IsDir),
		Hash:         ent.Hash,
		InCryptScope: false,
		Permissions:  perms,
	}
	if ent.IsDir {
		dto.ItemCount, dto.FolderCount, dto.FileCount, dto.TotalSize, dto.DeepComputed =
			s.computeUnionDirCounts(ctx, pool, bindings, relPath, deep)
	}
	s.RecordAuditEvent("", "unions", "union_drive_stat", pool.ID+":"+relPath, time.Since(start), nil, fmt.Sprintf("deep=%v", deep))
	writeJSON(w, http.StatusOK, dto)
}

func (s *Server) handleListUnionDriveSubtitles(w http.ResponseWriter, r *http.Request, pool store.UnionPool, relPath string) {
	ctx, cancel := context.WithTimeout(r.Context(), vfsBrowserListTimeout)
	defer cancel()

	members, err := store.ParseUnionMembers(pool.MembersJSON)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	bindings, _, stCode, errCode, errMsg := s.resolveUnionMemberBindings(ctx, members)
	if stCode != 0 {
		writeJSONErrorWithCode(w, stCode, errCode, errMsg)
		return
	}

	parentRel := stdpath.Dir(relPath)
	entries, _, err := vfs.ListUnion(ctx, s.cfg.VFS, bindings, pool.ReadPolicy, parentRel)
	if err != nil {
		writeJSONError(w, errs.HTTPStatus(err), err.Error())
		return
	}

	videoBase := stdpath.Base(relPath)
	videoStem := strings.TrimSuffix(videoBase, stdpath.Ext(videoBase))
	tracks := make([]DriveSubtitleTrackDTO, 0, 4)

	for _, ent := range entries {
		if ent.IsDir {
			continue
		}
		ext, matched := isSubtitleTrackMatch(videoStem, ent.Name)
		if !matched {
			continue
		}
		label, lang := inferSubtitleMeta(videoStem, ent.Name, ext)
		subRel := stdpath.Join(parentRel, ent.Name)
		if !strings.HasPrefix(subRel, "/") {
			subRel = "/" + subRel
		}
		tracks = append(tracks, DriveSubtitleTrackDTO{
			Name:  ent.Name,
			Path:  subRel,
			Ext:   ext,
			Label: label,
			Lang:  lang,
		})
	}

	sort.Slice(tracks, func(i, j int) bool {
		if tracks[i].Ext != tracks[j].Ext {
			return tracks[i].Ext == ".vtt"
		}
		return strings.ToLower(tracks[i].Name) < strings.ToLower(tracks[j].Name)
	})
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":     true,
		"tracks": tracks,
	})
}

func (s *Server) selectUnionWriteTargetForDir(
	ctx context.Context,
	pool store.UnionPool,
	relDir string,
) (vfs.UnionWriteTarget, string, int, string, string) {
	members, err := store.ParseUnionMembers(pool.MembersJSON)
	if err != nil {
		return vfs.UnionWriteTarget{}, "", http.StatusInternalServerError, "", err.Error()
	}
	bindings, bindErrs, stCode, errCode, errMsg := s.resolveUnionMemberBindings(ctx, members)
	if stCode != 0 {
		return vfs.UnionWriteTarget{}, "", stCode, errCode, errMsg
	}
	if len(bindings) == 0 && len(bindErrs) > 0 {
		return vfs.UnionWriteTarget{}, "", http.StatusBadGateway, "", "合并池成员不可用: " + bindErrs[0].Error
	}
	target, selErr := vfs.SelectWriteTarget(ctx, bindings, pool.WritePolicy, s.unionRRCounter(pool.ID), storageQuotaAccountTimeout)
	if selErr != nil {
		return vfs.UnionWriteTarget{}, "", errs.HTTPStatus(selErr), "", selErr.Error()
	}
	if s.cfg.VFS.IsEncryptedPath(target.TargetRootVFS) {
		return vfs.UnionWriteTarget{}, "", http.StatusBadRequest, "union_crypt_forbidden", "目标路径位于私密保险箱加密作用域，禁止写入"
	}
	combinedRel := joinUnionRelPath(target.Binding.RootPath, relDir)
	if dirErr := ensureVFSDirChain(ctx, s.cfg.VFS, target.Binding.MountVFSPath, combinedRel); dirErr != nil {
		return vfs.UnionWriteTarget{}, "", errs.HTTPStatus(dirErr), "", dirErr.Error()
	}
	fullTargetDir := joinDriveVFSPath(target.TargetRootVFS, relDir)
	if s.cfg.VFS.IsEncryptedPath(fullTargetDir) {
		return vfs.UnionWriteTarget{}, "", http.StatusBadRequest, "union_crypt_forbidden", "目标路径位于私密保险箱加密作用域，禁止写入"
	}
	return target, fullTargetDir, 0, "", ""
}

func (s *Server) handleDriveMkdir(w http.ResponseWriter, r *http.Request, driveID string) {
	if s.cfg.VFS == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "虚拟文件系统尚未初始化")
		return
	}
	start := time.Now()
	ctx, cancel := context.WithTimeout(r.Context(), vfsMetaOpTimeout)
	defer cancel()

	var req struct {
		ParentPath     string `json:"parent_path"`
		Name           string `json:"name"`
		Recursive      bool   `json:"recursive"`
		EnsureExisting bool   `json:"ensure_existing"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 8*1024)).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "新建文件夹参数格式非法")
		return
	}
	if hasDotDotSegment(req.ParentPath) {
		writeJSONError(w, http.StatusBadRequest, "禁止云端路径越界访问 (..)")
		return
	}
	leaf := strings.TrimSpace(req.Name)
	if !isValidSingleSegmentName(leaf) {
		writeJSONError(w, http.StatusBadRequest, "文件夹名称不能为空且不能包含路径分隔符")
		return
	}
	relDir := normalizeBrowserVFSPath(req.ParentPath)
	winLeaf := vfs.ToWindowsName(leaf)
	relTarget := stdpath.Join(relDir, winLeaf)

	if pool, isUnion, pErr := s.tryGetUnionPool(ctx, driveID); pErr != nil {
		writeJSONError(w, errs.HTTPStatus(pErr), pErr.Error())
		return
	} else if isUnion {
		target, fullTargetDir, stCode, errCode, errMsg := s.selectUnionWriteTargetForDir(ctx, *pool, relDir)
		if stCode != 0 {
			writeJSONErrorWithCode(w, stCode, errCode, errMsg)
			return
		}
		targetVFS := stdpath.Join(fullTargetDir, winLeaf)
		err := s.cfg.VFS.MakeDir(ctx, targetVFS)
		if err != nil && req.EnsureExisting {
			ent, stErr := s.cfg.VFS.Stat(ctx, targetVFS)
			if stErr == nil {
				if !ent.IsDir {
					conflictErr := errors.New("目标路径已存在同名文件，无法创建文件夹")
					s.RecordAuditEvent(target.Binding.AccountID, "unions", "union_mkdir", relTarget, time.Since(start), conflictErr, "pool="+pool.ID)
					s.recordVFSOpLog(r.Context(), "", "mkdir", relTarget, targetVFS, conflictErr, false)
					writeJSONError(w, http.StatusConflict, conflictErr.Error())
					return
				}
				s.RecordAuditEvent(target.Binding.AccountID, "unions", "union_mkdir", relTarget, time.Since(start), nil, "pool="+pool.ID+",already_exists=1")
				writeJSON(w, http.StatusOK, map[string]any{
					"ok":                true,
					"already_exists":    true,
					"pool_id":           pool.ID,
					"target_account_id": target.Binding.AccountID,
					"path":              relTarget,
					"name":              winLeaf,
				})
				return
			}
			if errors.Is(err, errs.ErrAlreadyExists) {
				s.RecordAuditEvent(target.Binding.AccountID, "unions", "union_mkdir", relTarget, time.Since(start), stErr, "pool="+pool.ID)
				s.recordVFSOpLog(r.Context(), "", "mkdir", relTarget, targetVFS, stErr, false)
				writeJSONError(w, errs.HTTPStatus(stErr), stErr.Error())
				return
			}
		}
		s.RecordAuditEvent(target.Binding.AccountID, "unions", "union_mkdir", relTarget, time.Since(start), err, "pool="+pool.ID)
		s.recordVFSOpLog(r.Context(), "", "mkdir", relTarget, targetVFS, err, false)
		if err != nil {
			writeJSONError(w, errs.HTTPStatus(err), err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":                true,
			"pool_id":           pool.ID,
			"target_account_id": target.Binding.AccountID,
			"path":              relTarget,
			"name":              winLeaf,
		})
		return
	}

	binding, _, _, err := s.ensureDriveVFSBinding(ctx, driveID)
	if err != nil {
		writeAPIStatusError(w, err)
		return
	}
	if stCode, errCode, reason := s.checkVFSBindingPermission(ctx, binding, "mkdir"); stCode != 0 {
		writeJSONErrorWithCode(w, stCode, errCode, reason)
		return
	}
	if req.Recursive && relDir != "/" {
		if dirErr := ensureVFSDirChain(ctx, s.cfg.VFS, binding.Mount.VFSPath, relDir); dirErr != nil {
			s.RecordAuditEvent(binding.Mount.AccountID, "drives", "drive_mkdir", relTarget, time.Since(start), dirErr, "")
			s.recordVFSOpLog(r.Context(), "", "mkdir", relTarget, joinDriveVFSPath(binding.Mount.VFSPath, relTarget), dirErr, false)
			writeJSONError(w, errs.HTTPStatus(dirErr), dirErr.Error())
			return
		}
	}
	targetVFS := stdpath.Join(joinDriveVFSPath(binding.Mount.VFSPath, relDir), winLeaf)
	err = s.cfg.VFS.MakeDir(ctx, targetVFS)
	if err != nil && req.EnsureExisting {
		ent, stErr := s.cfg.VFS.Stat(ctx, targetVFS)
		if stErr == nil {
			if !ent.IsDir {
				conflictErr := errors.New("目标路径已存在同名文件，无法创建文件夹")
				s.RecordAuditEvent(binding.Mount.AccountID, "drives", "drive_mkdir", relTarget, time.Since(start), conflictErr, "")
				s.recordVFSOpLog(r.Context(), "", "mkdir", relTarget, targetVFS, conflictErr, false)
				writeJSONError(w, http.StatusConflict, conflictErr.Error())
				return
			}
			s.RecordAuditEvent(binding.Mount.AccountID, "drives", "drive_mkdir", relTarget, time.Since(start), nil, "already_exists=1")
			writeJSON(w, http.StatusOK, map[string]any{
				"ok":             true,
				"already_exists": true,
				"path":           relTarget,
				"name":           winLeaf,
			})
			return
		}
		if errors.Is(err, errs.ErrAlreadyExists) {
			s.RecordAuditEvent(binding.Mount.AccountID, "drives", "drive_mkdir", relTarget, time.Since(start), stErr, "")
			s.recordVFSOpLog(r.Context(), "", "mkdir", relTarget, targetVFS, stErr, false)
			writeJSONError(w, errs.HTTPStatus(stErr), stErr.Error())
			return
		}
	}
	s.RecordAuditEvent(binding.Mount.AccountID, "drives", "drive_mkdir", relTarget, time.Since(start), err, "")
	s.recordVFSOpLog(r.Context(), "", "mkdir", relTarget, targetVFS, err, false)
	if err != nil {
		writeJSONError(w, errs.HTTPStatus(err), err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":   true,
		"path": relTarget,
		"name": winLeaf,
	})
}

func (s *Server) handleDriveCreateFile(w http.ResponseWriter, r *http.Request, driveID string) {
	if s.cfg.VFS == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "虚拟文件系统尚未初始化")
		return
	}
	start := time.Now()
	ctx, cancel := context.WithTimeout(r.Context(), vfsMetaOpTimeout)
	defer cancel()

	var req struct {
		ParentPath string `json:"parent_path"`
		Name       string `json:"name"`
		OnConflict string `json:"on_conflict"`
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
	if hasDotDotSegment(req.ParentPath) {
		writeJSONError(w, http.StatusBadRequest, "禁止云端路径越界访问 (..)")
		return
	}
	leaf := strings.TrimSpace(req.Name)
	if !isValidSingleSegmentName(leaf) {
		writeJSONError(w, http.StatusBadRequest, "文件名不能为空且不能包含路径分隔符")
		return
	}
	relDir := normalizeBrowserVFSPath(req.ParentPath)
	winLeaf := vfs.ToWindowsName(leaf)
	relTarget := stdpath.Join(relDir, winLeaf)

	if pool, isUnion, pErr := s.tryGetUnionPool(ctx, driveID); pErr != nil {
		writeJSONError(w, errs.HTTPStatus(pErr), pErr.Error())
		return
	} else if isUnion {
		target, fullTargetDir, stCode, errCode, errMsg := s.selectUnionWriteTargetForDir(ctx, *pool, relDir)
		if stCode != 0 {
			writeJSONErrorWithCode(w, stCode, errCode, errMsg)
			return
		}
		targetVFS := stdpath.Join(fullTargetDir, winLeaf)
		finalPath, skipped, err := s.cfg.VFS.CreateEmptyFile(ctx, targetVFS, policy)
		if errors.Is(err, errs.ErrConflict) {
			sugg, _ := s.cfg.VFS.NextUniqueName(ctx, fullTargetDir, winLeaf)
			writeConflictJSON(w, relTarget, sugg)
			return
		}
		finalName := winLeaf
		if finalPath != "" {
			finalName = stdpath.Base(finalPath)
		}
		relFinal := stdpath.Join(relDir, finalName)
		s.RecordAuditEvent(target.Binding.AccountID, "unions", "union_create_file", relFinal, time.Since(start), err, "pool="+pool.ID)
		s.recordVFSOpLog(r.Context(), "", "create_file", relTarget, finalPath, err, skipped)
		if err != nil {
			writeJSONError(w, errs.HTTPStatus(err), err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":                true,
			"pool_id":           pool.ID,
			"target_account_id": target.Binding.AccountID,
			"path":              relFinal,
			"name":              finalName,
			"skipped":           skipped,
			"conflict_action":   string(policy),
		})
		return
	}

	binding, _, _, err := s.ensureDriveVFSBinding(ctx, driveID)
	if err != nil {
		writeAPIStatusError(w, err)
		return
	}
	if stCode, errCode, reason := s.checkVFSBindingPermission(ctx, binding, "create_file"); stCode != 0 {
		writeJSONErrorWithCode(w, stCode, errCode, reason)
		return
	}
	fullTargetDir := joinDriveVFSPath(binding.Mount.VFSPath, relDir)
	targetVFS := stdpath.Join(fullTargetDir, winLeaf)
	finalPath, skipped, err := s.cfg.VFS.CreateEmptyFile(ctx, targetVFS, policy)
	if errors.Is(err, errs.ErrConflict) {
		sugg, _ := s.cfg.VFS.NextUniqueName(ctx, fullTargetDir, winLeaf)
		writeConflictJSON(w, relTarget, sugg)
		return
	}
	finalName := winLeaf
	if finalPath != "" {
		finalName = stdpath.Base(finalPath)
	}
	relFinal := stdpath.Join(relDir, finalName)
	s.RecordAuditEvent(binding.Mount.AccountID, "drives", "drive_create_file", relFinal, time.Since(start), err, "")
	s.recordVFSOpLog(r.Context(), "", "create_file", relTarget, finalPath, err, skipped)
	if err != nil {
		writeJSONError(w, errs.HTTPStatus(err), err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":              true,
		"path":            relFinal,
		"name":            finalName,
		"skipped":         skipped,
		"conflict_action": string(policy),
	})
}

func (s *Server) handleDriveWriteTarget(w http.ResponseWriter, r *http.Request, driveID string) {
	if s.cfg.VFS == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "虚拟文件系统尚未初始化")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), vfsMetaOpTimeout)
	defer cancel()

	rawDir := strings.TrimSpace(r.URL.Query().Get("dir"))
	if hasDotDotSegment(rawDir) {
		writeJSONError(w, http.StatusBadRequest, "禁止云端目标目录越界访问 (..)")
		return
	}
	relDir := normalizeBrowserVFSPath(rawDir)

	if pool, isUnion, pErr := s.tryGetUnionPool(ctx, driveID); pErr != nil {
		writeJSONError(w, errs.HTTPStatus(pErr), pErr.Error())
		return
	} else if isUnion {
		target, fullTargetDir, stCode, errCode, errMsg := s.selectUnionWriteTargetForDir(ctx, *pool, relDir)
		if stCode != 0 {
			writeJSONErrorWithCode(w, stCode, errCode, errMsg)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":                true,
			"pool_id":           pool.ID,
			"target_account_id": target.Binding.AccountID,
			"target_vfs_dir":    fullTargetDir,
		})
		return
	}

	binding, isTempShare, _, err := s.ensureDriveVFSBinding(ctx, driveID)
	if err != nil {
		writeAPIStatusError(w, err)
		return
	}
	if isTempShare || binding.Mount.ReadOnly {
		writeJSONError(w, http.StatusForbidden, "该网盘处于只读或临时分享模式，禁止写入")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":                true,
		"target_account_id": binding.Mount.AccountID,
		"target_vfs_dir":    joinDriveVFSPath(binding.Mount.VFSPath, relDir),
	})
}
