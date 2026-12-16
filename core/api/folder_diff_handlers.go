package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	stdpath "path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/vfs"
	"github.com/lcq3327/rockpan/core/xfer"
)

type folderDiffRequest struct {
	LeftKind      string   `json:"left_kind"`
	LeftPath      string   `json:"left_path"`
	RightKind     string   `json:"right_kind"`
	RightPath     string   `json:"right_path"`
	MaxDepth      int      `json:"max_depth,omitempty"`
	SyncDirection string   `json:"sync_direction,omitempty"`
	SyncPaths     []string `json:"sync_paths,omitempty"`
	OnConflict    string   `json:"on_conflict,omitempty"`
}

type resolvedDiffSide struct {
	kind     string
	vfsPath  string
	localDir string
	binding  vfs.MountBinding
	nodes    map[string]vfs.DiffNode
	trunc    bool
}

func (s *Server) resolveAndWalkDiffSide(
	ctx context.Context,
	kindRaw string,
	rawPath string,
	maxDepth int,
	customKey string,
	protectedDirs []string,
) (resolvedDiffSide, int, string, string) {
	kind := strings.ToLower(strings.TrimSpace(kindRaw))
	switch kind {
	case "local":
		cleanPath, stCode, errMsg := validateAndCleanLocalPath(rawPath)
		if errMsg != "" {
			return resolvedDiffSide{}, stCode, "", errMsg
		}
		if isForbiddenRockPanLocalPathFast(cleanPath, customKey, protectedDirs) {
			return resolvedDiffSide{}, http.StatusForbidden, "forbidden_local_path", "安全策略禁止读取或对比 RockPan 数据库与保险箱密钥目录"
		}
		realPath, evalErr := filepath.EvalSymlinks(cleanPath)
		if evalErr != nil {
			if os.IsNotExist(evalErr) {
				return resolvedDiffSide{}, http.StatusNotFound, "", "本地目录不存在"
			}
			if os.IsPermission(evalErr) {
				return resolvedDiffSide{}, http.StatusForbidden, "", "操作系统拒绝访问该本地目录"
			}
			return resolvedDiffSide{}, http.StatusBadRequest, "", "无法解析该本地目录路径"
		}
		if isForbiddenRockPanLocalPathFast(realPath, customKey, protectedDirs) {
			return resolvedDiffSide{}, http.StatusForbidden, "forbidden_local_path", "安全策略禁止通过符号链接访问 RockPan 数据库或保险箱密钥目录"
		}
		fi, statErr := os.Stat(realPath)
		if statErr != nil {
			if os.IsPermission(statErr) {
				return resolvedDiffSide{}, http.StatusForbidden, "", "操作系统拒绝读取该本地目录"
			}
			return resolvedDiffSide{}, http.StatusBadRequest, "", "无法读取该本地目录"
		}
		if !fi.IsDir() {
			return resolvedDiffSide{}, http.StatusBadRequest, "", "本地对比路径必须是文件夹"
		}
		if hasDirectSensitiveRockPanContent(realPath, customKey) {
			return resolvedDiffSide{}, http.StatusForbidden, "forbidden_local_path", "安全策略禁止对比包含 RockPan 数据库或保险箱密钥的目录"
		}

		nodes, trunc, walkErr := vfs.WalkLocalDiffTree(ctx, realPath, maxDepth, vfs.FolderDiffMaxSideEntries, func(name, full string) bool {
			return isSensitiveRockPanEntryFast(name, full, customKey, protectedDirs)
		})
		if walkErr != nil {
			if os.IsPermission(walkErr) {
				return resolvedDiffSide{}, http.StatusForbidden, "", "没有权限读取本地目录内容"
			}
			return resolvedDiffSide{}, http.StatusInternalServerError, "", walkErr.Error()
		}
		return resolvedDiffSide{
			kind:     "local",
			localDir: realPath,
			nodes:    nodes,
			trunc:    trunc,
		}, 0, "", ""

	case "cloud":
		if hasDotDotSegment(rawPath) {
			return resolvedDiffSide{}, http.StatusBadRequest, "", "禁止云端路径越界访问 (..)"
		}
		cleanVFS := normalizeBrowserVFSPath(rawPath)
		if cleanVFS == "/" {
			return resolvedDiffSide{}, http.StatusBadRequest, "", "不能直接对比虚拟根目录 /，请选择具体挂载网盘或子目录"
		}
		binding, _, resErr := s.cfg.VFS.Resolve(cleanVFS)
		if resErr != nil {
			return resolvedDiffSide{}, errs.HTTPStatus(resErr), "", resErr.Error()
		}
		nodes, trunc, walkErr := vfs.WalkVFSDiffTree(ctx, s.cfg.VFS, cleanVFS, maxDepth, vfs.FolderDiffMaxSideEntries)
		if walkErr != nil {
			return resolvedDiffSide{}, errs.HTTPStatus(walkErr), "", walkErr.Error()
		}
		return resolvedDiffSide{
			kind:    "cloud",
			vfsPath: cleanVFS,
			binding: binding,
			nodes:   nodes,
			trunc:   trunc,
		}, 0, "", ""

	default:
		return resolvedDiffSide{}, http.StatusBadRequest, "", "目录类型仅支持 cloud 或 local"
	}
}

func normalizeDiffSyncConflict(raw string) (string, error) {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return conflictOverwrite, nil
	}
	switch s {
	case conflictOverwrite, conflictRename, conflictSkip:
		return s, nil
	default:
		return "", errors.New("同步冲突策略仅支持 overwrite / rename / skip")
	}
}

func hasDirectSensitiveRockPanContent(realDir, customKey string) bool {
	if customKey != "" {
		if realKey, err := filepath.EvalSymlinks(customKey); err == nil {
			if sameLocalPath(realDir, filepath.Dir(realKey)) {
				return true
			}
		} else if sameLocalPath(realDir, filepath.Dir(customKey)) {
			return true
		}
	}
	entries, err := os.ReadDir(realDir)
	if err != nil {
		return false
	}
	for _, de := range entries {
		if isSensitiveRockPanFileName(de.Name()) {
			return true
		}
	}
	return false
}

func sameDiffLocation(a, b resolvedDiffSide) bool {
	if a.kind != b.kind {
		return false
	}
	if a.kind == "cloud" {
		return a.vfsPath == b.vfsPath
	}
	return sameLocalPath(a.localDir, b.localDir)
}

func (s *Server) handleVFSDiff(w http.ResponseWriter, r *http.Request) {
	if s.cfg.VFS == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "虚拟文件系统尚未初始化")
		return
	}
	start := time.Now()
	ctx, cancel := context.WithTimeout(r.Context(), vfsBrowserListTimeout)
	defer cancel()

	var req folderDiffRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, 256*1024)).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "目录对比参数格式非法")
		return
	}

	syncDir := strings.ToLower(strings.TrimSpace(req.SyncDirection))
	if syncDir != "" && syncDir != "left_to_right" && syncDir != "right_to_left" {
		writeJSONError(w, http.StatusBadRequest, "sync_direction 仅支持 left_to_right 或 right_to_left")
		return
	}
	if syncDir != "" && len(req.SyncPaths) == 0 {
		writeJSONError(w, http.StatusBadRequest, "执行正向同步时必须至少选择一个条目")
		return
	}
	if syncDir == "" && len(req.SyncPaths) > 0 {
		writeJSONError(w, http.StatusBadRequest, "传入 sync_paths 时必须指定 sync_direction")
		return
	}

	conflictPolicy, polErr := normalizeDiffSyncConflict(req.OnConflict)
	if polErr != nil {
		writeJSONError(w, http.StatusBadRequest, polErr.Error())
		return
	}

	maxDepth := vfs.NormalizeFolderDiffDepth(req.MaxDepth)
	customKey := cleanCustomVaultKeyPath()
	protectedDirs := protectedRockPanDataDirs()

	leftSide, lStatus, lCode, lMsg := s.resolveAndWalkDiffSide(ctx, req.LeftKind, req.LeftPath, maxDepth, customKey, protectedDirs)
	if lStatus != 0 {
		writeJSONErrorWithCode(w, lStatus, lCode, lMsg)
		return
	}
	rightSide, rStatus, rCode, rMsg := s.resolveAndWalkDiffSide(ctx, req.RightKind, req.RightPath, maxDepth, customKey, protectedDirs)
	if rStatus != 0 {
		writeJSONErrorWithCode(w, rStatus, rCode, rMsg)
		return
	}

	items := vfs.DiffTreeMaps(leftSide.nodes, rightSide.nodes)
	if items == nil {
		items = []vfs.FolderDiffItem{}
	}
	truncated := leftSide.trunc || rightSide.trunc

	if syncDir == "" {
		s.RecordAuditEvent("", "vfs", "vfs_diff", req.LeftPath+"<->"+req.RightPath, time.Since(start), nil, fmt.Sprintf("items=%d truncated=%v", len(items), truncated))
		writeJSON(w, http.StatusOK, map[string]any{
			"items":     items,
			"truncated": truncated,
		})
		return
	}

	if sameDiffLocation(leftSide, rightSide) {
		writeJSONError(w, http.StatusBadRequest, "左右两侧指向同一目录，无需同步")
		return
	}

	srcSide, dstSide := leftSide, rightSide
	if syncDir == "right_to_left" {
		srcSide, dstSide = rightSide, leftSide
	}

	// 正向补齐前先校验目标端写入权限或本地安全边界。
	if dstSide.kind == "cloud" {
		if permStatus, permCode, reason := s.checkVFSBindingPermission(ctx, dstSide.binding, "copy"); permStatus != 0 {
			writeJSONErrorWithCode(w, permStatus, permCode, reason)
			return
		}
	} else {
		if isForbiddenRockPanLocalPathFast(dstSide.localDir, customKey, protectedDirs) {
			writeJSONErrorWithCode(w, http.StatusForbidden, "forbidden_local_path", "目标本地目录命中安全保护策略")
			return
		}
	}

	// 仅非 local->local 的跨端/跨盘同步才依赖传输引擎；local->cloud / cloud->local / cloud->cloud 需要 Xfer。
	if (srcSide.kind == "cloud" || dstSide.kind == "cloud") && s.cfg.Xfer == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "传输引擎尚未就绪")
		return
	}

	dirsToEnsure, filesToCopy, stCode, errMsg := collectAdditiveSyncTargets(srcSide.nodes, dstSide.nodes, req.SyncPaths)
	if stCode != 0 {
		writeJSONError(w, stCode, errMsg)
		return
	}

	queued, errStatus, errCode, syncErrMsg := s.enqueueAdditiveDiffSync(
		ctx,
		srcSide,
		dstSide,
		dirsToEnsure,
		filesToCopy,
		conflictPolicy,
		customKey,
		protectedDirs,
	)
	if errStatus != 0 {
		writeJSONErrorWithCode(w, errStatus, errCode, syncErrMsg)
		return
	}

	s.RecordAuditEvent("", "vfs", "vfs_diff_sync", syncDir, time.Since(start), nil, fmt.Sprintf("queued=%d", queued))
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":        true,
		"queued":    queued,
		"items":     items,
		"truncated": truncated,
	})
}

func collectAdditiveSyncTargets(
	srcNodes map[string]vfs.DiffNode,
	dstNodes map[string]vfs.DiffNode,
	rawSyncPaths []string,
) (dirs []string, files []string, stCode int, errMsg string) {
	dirSet := make(map[string]bool)
	fileSet := make(map[string]bool)

	for _, rawRel := range rawSyncPaths {
		if hasDotDotSegment(rawRel) {
			return nil, nil, http.StatusBadRequest, "同步相对路径包含非法越界段 (..)"
		}
		rel := vfs.CleanDiffRelPath(rawRel)
		if rel == "" {
			return nil, nil, http.StatusBadRequest, "同步相对路径不能为空"
		}

		// 正向补齐原则：仅当条目存在于源端时才处理；对仅存在于目标端的条目绝不删除。
		node, ok := srcNodes[rel]
		if !ok {
			continue
		}
		if !node.IsDir {
			if parent := stdpath.Dir(rel); parent != "." && parent != "" {
				dirSet[parent] = true
			}
			fileSet[rel] = true
			continue
		}

		dirSet[rel] = true
		prefix := rel + "/"
		for childRel, childNode := range srcNodes {
			if !strings.HasPrefix(childRel, prefix) {
				continue
			}
			if childNode.IsDir {
				dirSet[childRel] = true
				continue
			}
			// 展开选中的目录时，补齐目标端缺失或大小/时间/哈希不一致的文件，避免冗余覆盖完全一致的文件。
			if dstChild, exists := dstNodes[childRel]; exists {
				subItems := vfs.DiffTreeMaps(
					map[string]vfs.DiffNode{childRel: childNode},
					map[string]vfs.DiffNode{childRel: dstChild},
				)
				if len(subItems) == 1 && subItems[0].Category == vfs.DiffCategoryIdentical {
					continue
				}
			}
			if parent := stdpath.Dir(childRel); parent != "." && parent != "" {
				dirSet[parent] = true
			}
			fileSet[childRel] = true
		}
	}

	dirs = make([]string, 0, len(dirSet))
	for d := range dirSet {
		dirs = append(dirs, d)
	}
	sort.Slice(dirs, func(i, j int) bool {
		di := strings.Count(dirs[i], "/")
		dj := strings.Count(dirs[j], "/")
		if di != dj {
			return di < dj
		}
		return dirs[i] < dirs[j]
	})

	files = make([]string, 0, len(fileSet))
	for f := range fileSet {
		files = append(files, f)
	}
	sort.Strings(files)
	return dirs, files, 0, ""
}

func (s *Server) enqueueAdditiveDiffSync(
	ctx context.Context,
	srcSide resolvedDiffSide,
	dstSide resolvedDiffSide,
	dirsToEnsure []string,
	filesToCopy []string,
	conflictPolicy string,
	customKey string,
	protectedDirs []string,
) (queued int, errStatus int, errCode string, errMsg string) {
	// 1. 预先在目标端创建所需子目录骨架。
	for _, relDir := range dirsToEnsure {
		if dstSide.kind == "cloud" {
			targetVFS := stdpath.Join(dstSide.vfsPath, relDir)
			targetRelInMount := driveRelPathFromVFS(dstSide.binding.Mount.VFSPath, targetVFS)
			if err := ensureVFSDirChain(ctx, s.cfg.VFS, dstSide.binding.Mount.VFSPath, targetRelInMount); err != nil {
				return queued, errs.HTTPStatus(err), "", err.Error()
			}
		} else {
			if _, st, code, msg := ensureSafeLocalSubdir(dstSide.localDir, relDir, customKey, protectedDirs); st != 0 {
				return queued, st, code, msg
			}
		}
	}

	// 2. 分场景执行纯正向拷贝/传输入队（绝不触发 Move 删除源）。
	switch {
	case srcSide.kind == "cloud" && dstSide.kind == "cloud":
		grouped := make(map[string][]string)
		var groupOrder []string
		for _, relFile := range filesToCopy {
			relParent := stdpath.Dir(relFile)
			if relParent == "." {
				relParent = ""
			}
			if _, ok := grouped[relParent]; !ok {
				groupOrder = append(groupOrder, relParent)
			}
			grouped[relParent] = append(grouped[relParent], stdpath.Join(srcSide.vfsPath, relFile))
		}
		sort.Strings(groupOrder)
		for _, relParent := range groupOrder {
			dstDirVFS := dstSide.vfsPath
			if relParent != "" {
				dstDirVFS = stdpath.Join(dstSide.vfsPath, relParent)
				targetRelInMount := driveRelPathFromVFS(dstSide.binding.Mount.VFSPath, dstDirVFS)
				if err := ensureVFSDirChain(ctx, s.cfg.VFS, dstSide.binding.Mount.VFSPath, targetRelInMount); err != nil {
					return queued, errs.HTTPStatus(err), "", err.Error()
				}
			}
			res, err := s.cfg.Xfer.EnqueueCloudBatch(ctx, xfer.CloudBatchOptions{
				SrcPaths:       grouped[relParent],
				DstDir:         dstDirVFS,
				Move:           false,
				ConflictPolicy: conflictPolicy,
				AllowDelete:    false,
			})
			if err != nil {
				return queued, errs.HTTPStatus(err), "", err.Error()
			}
			queued += res.EnqueuedCount
		}
		return queued, 0, "", ""

	case srcSide.kind == "local" && dstSide.kind == "cloud":
		accID := dstSide.binding.Mount.AccountID
		for _, relFile := range filesToCopy {
			localPath := filepath.Join(srcSide.localDir, filepath.FromSlash(relFile))
			if isSensitiveRockPanEntryFast(filepath.Base(localPath), localPath, customKey, protectedDirs) {
				continue
			}
			realSrc, evalErr := filepath.EvalSymlinks(localPath)
			if evalErr != nil || !isSameOrSubLocalPath(realSrc, srcSide.localDir) || isForbiddenRockPanLocalPathFast(realSrc, customKey, protectedDirs) {
				return queued, http.StatusForbidden, "forbidden_local_path", "安全策略禁止读取受保护本地文件或越界符号链接"
			}

			relParent := stdpath.Dir(relFile)
			dstDirVFS := dstSide.vfsPath
			if relParent != "." && relParent != "" {
				dstDirVFS = stdpath.Join(dstSide.vfsPath, relParent)
				targetRelInMount := driveRelPathFromVFS(dstSide.binding.Mount.VFSPath, dstDirVFS)
				if err := ensureVFSDirChain(ctx, s.cfg.VFS, dstSide.binding.Mount.VFSPath, targetRelInMount); err != nil {
					return queued, errs.HTTPStatus(err), "", err.Error()
				}
			}
			leaf := vfs.ToWindowsName(stdpath.Base(relFile))
			_, finalVFS, skip, _, cErr := resolveVFSConflict(ctx, s.cfg.VFS, dstDirVFS, leaf, conflictPolicy)
			if cErr != nil {
				return queued, errs.HTTPStatus(cErr), "", cErr.Error()
			}
			if skip {
				continue
			}
			if _, err := s.cfg.Xfer.Enqueue(ctx, accID, "upload", realSrc, finalVFS); err != nil {
				return queued, errs.HTTPStatus(err), "", err.Error()
			}
			queued++
		}
		return queued, 0, "", ""

	case srcSide.kind == "cloud" && dstSide.kind == "local":
		accID := srcSide.binding.Mount.AccountID
		for _, relFile := range filesToCopy {
			relParent := stdpath.Dir(relFile)
			if relParent == "." {
				relParent = ""
			}
			realLocalParent, st, code, msg := ensureSafeLocalSubdir(dstSide.localDir, relParent, customKey, protectedDirs)
			if st != 0 {
				return queued, st, code, msg
			}

			leaf := sanitizeLocalLeafName(stdpath.Base(relFile))
			targetLocal := filepath.Join(realLocalParent, leaf)
			if isSensitiveRockPanEntryFast(leaf, targetLocal, customKey, protectedDirs) {
				return queued, http.StatusForbidden, "forbidden_local_path", "安全策略禁止写入 RockPan 受保护本地文件名"
			}
			if info, lErr := os.Lstat(targetLocal); lErr == nil {
				if info.Mode()&os.ModeSymlink != 0 {
					return queued, http.StatusForbidden, "forbidden_local_path", "目标本地路径为符号链接，已禁止覆盖"
				}
				switch conflictPolicy {
				case conflictSkip:
					continue
				case conflictRename:
					_, nextPath, uErr := nextUniqueLocalFilePath(realLocalParent, leaf)
					if uErr != nil {
						return queued, http.StatusConflict, "", uErr.Error()
					}
					targetLocal = nextPath
				}
			}

			srcVFS := stdpath.Join(srcSide.vfsPath, relFile)
			if _, err := s.cfg.Xfer.Enqueue(ctx, accID, "download", targetLocal, srcVFS); err != nil {
				return queued, errs.HTTPStatus(err), "", err.Error()
			}
			queued++
		}
		return queued, 0, "", ""

	default: // local -> local 正向拷贝
		for _, relFile := range filesToCopy {
			srcPath := filepath.Join(srcSide.localDir, filepath.FromSlash(relFile))
			if isSensitiveRockPanEntryFast(filepath.Base(srcPath), srcPath, customKey, protectedDirs) {
				continue
			}
			realSrc, evalErr := filepath.EvalSymlinks(srcPath)
			if evalErr != nil || !isSameOrSubLocalPath(realSrc, srcSide.localDir) || isForbiddenRockPanLocalPathFast(realSrc, customKey, protectedDirs) {
				return queued, http.StatusForbidden, "forbidden_local_path", "安全策略禁止读取受保护本地文件"
			}

			relParent := stdpath.Dir(relFile)
			if relParent == "." {
				relParent = ""
			}
			realLocalParent, st, code, msg := ensureSafeLocalSubdir(dstSide.localDir, relParent, customKey, protectedDirs)
			if st != 0 {
				return queued, st, code, msg
			}

			leaf := sanitizeLocalLeafName(filepath.Base(relFile))
			targetLocal := filepath.Join(realLocalParent, leaf)
			if isSensitiveRockPanEntryFast(leaf, targetLocal, customKey, protectedDirs) {
				return queued, http.StatusForbidden, "forbidden_local_path", "安全策略禁止写入 RockPan 受保护本地文件名"
			}
			if info, lErr := os.Lstat(targetLocal); lErr == nil {
				if info.Mode()&os.ModeSymlink != 0 {
					return queued, http.StatusForbidden, "forbidden_local_path", "目标本地路径为符号链接，已禁止覆盖"
				}
				switch conflictPolicy {
				case conflictSkip:
					continue
				case conflictRename:
					_, nextPath, uErr := nextUniqueLocalFilePath(realLocalParent, leaf)
					if uErr != nil {
						return queued, http.StatusConflict, "", uErr.Error()
					}
					targetLocal = nextPath
				}
			}
			if err := copyLocalFileAtomically(realSrc, targetLocal); err != nil {
				return queued, http.StatusInternalServerError, "", err.Error()
			}
			queued++
		}
		return queued, 0, "", ""
	}
}

func ensureSafeLocalSubdir(
	realBaseDir string,
	relDir string,
	customKey string,
	protectedDirs []string,
) (realSub string, errStatus int, errCode string, errMsg string) {
	targetDir := realBaseDir
	cleanRel := vfs.CleanDiffRelPath(relDir)
	if cleanRel != "" {
		segs := strings.Split(cleanRel, "/")
		for i, seg := range segs {
			segs[i] = sanitizeLocalLeafName(seg)
		}
		targetDir = filepath.Join(append([]string{realBaseDir}, segs...)...)
	}
	if !isSameOrSubLocalPath(targetDir, realBaseDir) || isForbiddenRockPanLocalPathFast(targetDir, customKey, protectedDirs) {
		return "", http.StatusForbidden, "forbidden_local_path", "目标本地子目录命中安全越界拦截"
	}
	if err := os.MkdirAll(targetDir, 0o755); err != nil {
		return "", http.StatusBadRequest, "", "创建本地目标子目录失败: " + err.Error()
	}
	resolved, evalErr := filepath.EvalSymlinks(targetDir)
	if evalErr != nil || !isSameOrSubLocalPath(resolved, realBaseDir) || isForbiddenRockPanLocalPathFast(resolved, customKey, protectedDirs) {
		return "", http.StatusForbidden, "forbidden_local_path", "目标本地子目录包含不安全的符号链接跳出"
	}
	return resolved, 0, "", ""
}

func copyLocalFileAtomically(srcPath, dstPath string) error {
	srcFile, err := os.Open(srcPath)
	if err != nil {
		return err
	}
	defer srcFile.Close()

	info, err := srcFile.Stat()
	if err != nil {
		return err
	}
	tmpFile, err := os.CreateTemp(filepath.Dir(dstPath), ".rp-diff-*")
	if err != nil {
		return err
	}
	tmpPath := tmpFile.Name()
	cleanupTmp := true
	defer func() {
		if cleanupTmp {
			_ = os.Remove(tmpPath)
		}
	}()

	if _, err := io.Copy(tmpFile, srcFile); err != nil {
		_ = tmpFile.Close()
		return err
	}
	if err := tmpFile.Close(); err != nil {
		return err
	}
	_ = os.Chtimes(tmpPath, info.ModTime(), info.ModTime())
	_ = os.Remove(dstPath)
	if err := os.Rename(tmpPath, dstPath); err != nil {
		return err
	}
	cleanupTmp = false
	return nil
}
