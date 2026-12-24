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
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/store"
	"github.com/lcq3327/rockpan/core/vfs"
	"github.com/lcq3327/rockpan/core/xfer"
)

const (
	vfsBrowserListTimeout = 60 * time.Second
	vfsMetaOpTimeout      = 30 * time.Second
	prefVFSAllowDelete    = "vfs.allow_delete.v1"

	conflictAsk       = "ask"
	conflictOverwrite = "overwrite"
	conflictSkip      = "skip"
	conflictRename    = "rename"
)

var errBatchResponseWritten = errors.New("batch response already written")

// BrowserBreadcrumb 表示云端或本地路径面包屑节点。
type BrowserBreadcrumb struct {
	Label string `json:"label"`
	Path  string `json:"path"`
}

// VFSBrowserEntry 表示只读云端目录枚举项（若挂载开启 Crypt，VFS 已自动呈现解密后逻辑名与逻辑大小）。
type VFSBrowserEntry struct {
	Name       string `json:"name"`
	VFSPath    string `json:"vfs_path"`
	Size       int64  `json:"size"`
	ModTime    int64  `json:"mod_time"`
	IsDir      bool   `json:"is_dir"`
	Category   string `json:"category"`
	AccountID  string `json:"account_id,omitempty"`
	MountLabel string `json:"mount_label,omitempty"`
}

// LocalFSRoot 表示本机快捷目录或可用盘符入口。
type LocalFSRoot struct {
	Label    string `json:"label"`
	Path     string `json:"path"`
	Category string `json:"category"`
}

// LocalFSEntry 表示受限本地文件系统枚举项。
type LocalFSEntry struct {
	Name     string `json:"name"`
	Path     string `json:"path"`
	Size     int64  `json:"size"`
	ModTime  int64  `json:"mod_time"`
	IsDir    bool   `json:"is_dir"`
	Category string `json:"category"`
}

func (s *Server) handleVFSList(w http.ResponseWriter, r *http.Request) {
	if s.cfg.VFS == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "虚拟文件系统尚未初始化")
		return
	}
	start := time.Now()
	// 严格遵循 D-013：列表类元数据请求派生自 r.Context() 并施加 60s 显式超时，严禁使用 context.Background()。
	ctx, cancel := context.WithTimeout(r.Context(), vfsBrowserListTimeout)
	defer cancel()

	rawPath := strings.TrimSpace(r.URL.Query().Get("path"))
	if hasDotDotSegment(rawPath) {
		writeJSONError(w, http.StatusBadRequest, "禁止云端路径越界访问 (..)")
		return
	}
	cleanP := normalizeBrowserVFSPath(rawPath)

	mountMeta := s.snapshotMountLabels(ctx)
	var currentAccID string
	if cleanP != "/" {
		if binding, _, err := s.cfg.VFS.Resolve(cleanP); err == nil {
			currentAccID = binding.Mount.AccountID
		}
	}

	entries, err := s.cfg.VFS.List(ctx, cleanP)
	s.RecordAuditEvent(currentAccID, "vfs", "vfs_ls", cleanP, time.Since(start), err, "")
	if err != nil {
		writeJSONError(w, errs.HTTPStatus(err), err.Error())
		return
	}

	items := make([]VFSBrowserEntry, 0, len(entries))
	for _, ent := range entries {
		var modUnix int64
		if !ent.ModTime.IsZero() {
			modUnix = ent.ModTime.Unix()
		}
		accID := currentAccID
		var mLabel string
		if info, ok := mountMeta[ent.Path]; ok {
			if accID == "" {
				accID = info.accountID
			}
			mLabel = info.displayLabel
		}
		items = append(items, VFSBrowserEntry{
			Name:       ent.Name,
			VFSPath:    ent.Path,
			Size:       ent.Size,
			ModTime:    modUnix,
			IsDir:      ent.IsDir,
			Category:   inferMediaCategory(ent.Name, ent.IsDir),
			AccountID:  accID,
			MountLabel: mLabel,
		})
	}

	sort.Slice(items, func(i, j int) bool {
		if items[i].IsDir != items[j].IsDir {
			return items[i].IsDir
		}
		return strings.ToLower(items[i].Name) < strings.ToLower(items[j].Name)
	})

	parentPath := ""
	if cleanP != "/" {
		parentPath = stdpath.Dir(cleanP)
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"path":         cleanP,
		"parent_path":  parentPath,
		"account_id":   currentAccID,
		"allow_delete": s.isVFSDeleteAllowed(ctx),
		"breadcrumbs":  buildVFSBreadcrumbs(cleanP, mountMeta),
		"entries":      items,
	})
}

type mountLabelInfo struct {
	accountID    string
	displayLabel string
}

func (s *Server) snapshotMountLabels(ctx context.Context) map[string]mountLabelInfo {
	out := make(map[string]mountLabelInfo)
	if s.cfg.VFS == nil {
		return out
	}
	accLabels := make(map[string]string)
	if s.cfg.Store != nil {
		if accs, err := s.cfg.Store.ListAccounts(ctx); err == nil {
			for _, a := range accs {
				accLabels[a.ID] = a.Label
			}
		}
	}
	for _, b := range s.cfg.VFS.ListMounts() {
		lbl := strings.TrimSpace(accLabels[b.Mount.AccountID])
		if b.Mount.Letter != "" && lbl != "" {
			lbl = b.Mount.Letter + " " + lbl
		} else if b.Mount.Letter != "" {
			lbl = b.Mount.Letter + " " + strings.TrimPrefix(b.Mount.VFSPath, "/")
		}
		out[b.Mount.VFSPath] = mountLabelInfo{
			accountID:    b.Mount.AccountID,
			displayLabel: lbl,
		}
	}
	return out
}

func buildVFSBreadcrumbs(cleanP string, mountMeta map[string]mountLabelInfo) []BrowserBreadcrumb {
	crumbs := []BrowserBreadcrumb{{Label: "全部挂载网盘", Path: "/"}}
	if cleanP == "/" {
		return crumbs
	}
	segs := strings.Split(strings.TrimPrefix(cleanP, "/"), "/")
	cur := ""
	for idx, seg := range segs {
		if seg == "" {
			continue
		}
		cur += "/" + seg
		label := seg
		if idx == 0 {
			if info, ok := mountMeta[cur]; ok && info.displayLabel != "" {
				label = info.displayLabel
			}
		}
		crumbs = append(crumbs, BrowserBreadcrumb{Label: label, Path: cur})
	}
	return crumbs
}

func (s *Server) handleLocalFSList(w http.ResponseWriter, r *http.Request) {
	rawPath := strings.TrimSpace(r.URL.Query().Get("path"))
	incRaw := strings.TrimSpace(r.URL.Query().Get("include_files"))
	includeFiles := incRaw == "1" || strings.EqualFold(incRaw, "true")

	includeRoots := true
	if incRootsRaw := strings.TrimSpace(r.URL.Query().Get("include_roots")); incRootsRaw != "" {
		includeRoots = incRootsRaw == "1" || strings.EqualFold(incRootsRaw, "true")
	}
	refreshRaw := strings.TrimSpace(r.URL.Query().Get("refresh"))
	forceRefresh := refreshRaw == "1" || strings.EqualFold(refreshRaw, "true")

	if rawPath == "" {
		roots := s.discoverLocalRootsCached(forceRefresh)
		entries := make([]LocalFSEntry, 0, len(roots))
		for _, rt := range roots {
			entries = append(entries, LocalFSEntry{
				Name:     rt.Label,
				Path:     rt.Path,
				IsDir:    true,
				Category: rt.Category,
			})
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"path":         "",
			"parent_path":  "",
			"is_root_list": true,
			"roots":        roots,
			"breadcrumbs":  []BrowserBreadcrumb{{Label: "本机位置", Path: ""}},
			"entries":      entries,
		})
		return
	}

	cleanPath, code, errMsg := validateAndCleanLocalPath(rawPath)
	if errMsg != "" {
		writeJSONError(w, code, errMsg)
		return
	}
	customKey := cleanCustomVaultKeyPath()
	protectedDirs := protectedRockPanDataDirs()
	if isForbiddenRockPanLocalPathFast(cleanPath, customKey, protectedDirs) {
		writeJSONError(w, http.StatusForbidden, "安全策略拒绝读取 RockPan 自身数据库或保险箱密钥路径")
		return
	}

	fi, err := os.Stat(cleanPath)
	if err != nil {
		if os.IsNotExist(err) {
			writeJSONError(w, http.StatusNotFound, "本地目录不存在")
			return
		}
		if os.IsPermission(err) {
			writeJSONError(w, http.StatusForbidden, "操作系统拒绝访问该本地目录")
			return
		}
		writeJSONError(w, http.StatusBadRequest, "无法读取该本地路径")
		return
	}
	if !fi.IsDir() {
		writeJSONError(w, http.StatusBadRequest, "目标本地路径不是文件夹")
		return
	}

	dirEntries, err := os.ReadDir(cleanPath)
	if err != nil {
		if os.IsPermission(err) {
			writeJSONError(w, http.StatusForbidden, "没有权限读取该目录内容")
			return
		}
		writeJSONError(w, http.StatusInternalServerError, "枚举本地目录失败")
		return
	}

	type indexedLocalEntry struct {
		entry LocalFSEntry
		lower string
	}
	wrapped := make([]indexedLocalEntry, 0, len(dirEntries))
	for _, de := range dirEntries {
		typ := de.Type()
		if !includeFiles && typ.IsRegular() {
			// 选择文件夹模式下在系统调用前直接跳过普通文件，避免千级文件目录触发海量 Stat/Env 调用。
			continue
		}

		name := de.Name()
		if isSensitiveRockPanFileName(name) {
			continue
		}
		fullPath := filepath.Join(cleanPath, name)
		if isForbiddenRockPanLocalPathFast(fullPath, customKey, protectedDirs) {
			continue
		}

		isSymlink := typ&os.ModeSymlink != 0
		isDir := typ.IsDir()
		var size int64
		var modUnix int64

		if isSymlink {
			if !includeFiles {
				// 先用一次 Stat 过滤非目录与悬空链接，再做 EvalSymlinks 校验安全边界。
				probeFI, pErr := os.Stat(fullPath)
				if pErr != nil || !probeFI.IsDir() {
					continue
				}
				resolved, lErr := filepath.EvalSymlinks(fullPath)
				if lErr != nil || isForbiddenRockPanLocalPathFast(resolved, customKey, protectedDirs) {
					continue
				}
				isDir = true
				size = probeFI.Size()
				modUnix = probeFI.ModTime().Unix()
			} else {
				resolved, lErr := filepath.EvalSymlinks(fullPath)
				if lErr != nil || isForbiddenRockPanLocalPathFast(resolved, customKey, protectedDirs) {
					continue
				}
				tfi, sErr := os.Stat(resolved)
				if sErr != nil {
					continue
				}
				isDir = tfi.IsDir()
				size = tfi.Size()
				modUnix = tfi.ModTime().Unix()
			}
		} else if isDir || typ.IsRegular() {
			if info, iErr := de.Info(); iErr == nil {
				size = info.Size()
				modUnix = info.ModTime().Unix()
			}
		} else {
			// Windows junction / 重解析点等非常规类型回退 Stat 确认。
			tfi, sErr := os.Stat(fullPath)
			if sErr != nil {
				continue
			}
			isDir = tfi.IsDir()
			if !includeFiles && !isDir {
				continue
			}
			size = tfi.Size()
			modUnix = tfi.ModTime().Unix()
		}

		if !isDir && !includeFiles {
			continue
		}
		wrapped = append(wrapped, indexedLocalEntry{
			entry: LocalFSEntry{
				Name:     name,
				Path:     fullPath,
				Size:     size,
				ModTime:  modUnix,
				IsDir:    isDir,
				Category: inferMediaCategory(name, isDir),
			},
			lower: strings.ToLower(name),
		})
	}

	sort.Slice(wrapped, func(i, j int) bool {
		if wrapped[i].entry.IsDir != wrapped[j].entry.IsDir {
			return wrapped[i].entry.IsDir
		}
		return wrapped[i].lower < wrapped[j].lower
	})

	items := make([]LocalFSEntry, len(wrapped))
	for i := range wrapped {
		items[i] = wrapped[i].entry
	}

	roots := []LocalFSRoot{}
	if includeRoots {
		roots = s.discoverLocalRootsCached(forceRefresh)
	}

	parentPath := ""
	if dir := filepath.Dir(cleanPath); dir != cleanPath {
		parentPath = dir
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"path":         cleanPath,
		"parent_path":  parentPath,
		"is_root_list": false,
		"roots":        roots,
		"breadcrumbs":  buildLocalBreadcrumbs(cleanPath),
		"entries":      items,
	})
}

func (s *Server) handleCreateXferBatch(w http.ResponseWriter, r *http.Request) {
	if s.cfg.Xfer == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "传输引擎未启用")
		return
	}
	if s.cfg.VFS == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "虚拟文件系统尚未初始化")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), vfsBrowserListTimeout)
	defer cancel()

	var req struct {
		AccountID      string   `json:"account_id"`
		Direction      string   `json:"direction"`
		VFSPaths       []string `json:"vfs_paths"`
		TargetLocalDir string   `json:"target_local_dir"`
		LocalPaths     []string `json:"local_paths"`
		TargetVFSDir   string   `json:"target_vfs_dir"`
		OnConflict     string   `json:"on_conflict"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 64*1024)).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "批量传输请求参数格式非法")
		return
	}

	direction := strings.TrimSpace(req.Direction)
	if direction != "download" && direction != "upload" {
		writeJSONError(w, http.StatusBadRequest, "传输方向必须为 download 或 upload")
		return
	}

	const maxBatchTasks = 500
	const maxBatchUploadFiles = 2000
	const maxBatchUploadDepth = 64
	enqueued := []store.XferTask{}
	batchID := ""
	createdDirs := 0
	totalDirs := 0
	totalFiles := 0
	var totalBytes int64
	skippedDirs := 0
	skippedConflicts := 0
	resolvedLocalDir := ""

	if direction == "download" {
		if len(req.VFSPaths) == 0 {
			writeJSONError(w, http.StatusBadRequest, "请至少勾选一个待下载的云端文件或目录")
			return
		}
		rawLocalDir := strings.TrimSpace(req.TargetLocalDir)
		if rawLocalDir == "" {
			rawLocalDir = s.resolveEffectiveDownloadDir(ctx)
		}
		cleanLocalDir, code, errMsg := validateAndCleanLocalPath(rawLocalDir)
		if errMsg != "" {
			writeJSONError(w, code, errMsg)
			return
		}
		if isForbiddenRockPanLocalPath(cleanLocalDir) {
			writeJSONError(w, http.StatusForbidden, "禁止将文件下载至 RockPan 内部数据目录")
			return
		}
		if fi, stErr := os.Stat(cleanLocalDir); stErr == nil && !fi.IsDir() {
			writeJSONError(w, http.StatusBadRequest, "目标本地保存路径不是文件夹")
			return
		}
		resolvedLocalDir = cleanLocalDir

		for _, rawVP := range req.VFSPaths {
			if len(enqueued) >= maxBatchTasks {
				break
			}
			if hasDotDotSegment(rawVP) {
				writeJSONError(w, http.StatusBadRequest, "云端路径包含非法越界段 (..)")
				return
			}
			cleanVP := normalizeBrowserVFSPath(rawVP)
			if cleanVP == "/" {
				writeJSONError(w, http.StatusBadRequest, "不能直接整盘下载虚拟根目录")
				return
			}
			binding, _, resErr := s.cfg.VFS.Resolve(cleanVP)
			if resErr != nil {
				writeJSONError(w, errs.HTTPStatus(resErr), resErr.Error())
				return
			}
			accID := strings.TrimSpace(req.AccountID)
			if accID == "" {
				accID = binding.Mount.AccountID
			}

			ent, statErr := s.cfg.VFS.Stat(ctx, cleanVP)
			if statErr != nil {
				writeJSONError(w, errs.HTTPStatus(statErr), statErr.Error())
				return
			}
			if !ent.IsDir {
				dstLocal := filepath.Join(cleanLocalDir, sanitizeLocalLeafName(ent.Name))
				if isForbiddenRockPanLocalPath(dstLocal) {
					writeJSONError(w, http.StatusForbidden, "目标文件名命中本地敏感保护策略")
					return
				}
				t, enqErr := s.cfg.Xfer.Enqueue(ctx, accID, "download", dstLocal, cleanVP)
				if enqErr != nil {
					writeJSONError(w, errs.HTTPStatus(enqErr), enqErr.Error())
					return
				}
				enqueued = append(enqueued, t)
				continue
			}

			// 单层目录展开下载：在本地目标目录下创建同名子目录，将该层全部直接文件批量入队。
			children, lsErr := s.cfg.VFS.List(ctx, cleanVP)
			if lsErr != nil {
				writeJSONError(w, errs.HTTPStatus(lsErr), lsErr.Error())
				return
			}
			subDir := filepath.Join(cleanLocalDir, sanitizeLocalLeafName(ent.Name))
			for _, child := range children {
				if len(enqueued) >= maxBatchTasks {
					break
				}
				if child.IsDir {
					skippedDirs++
					continue
				}
				dstLocal := filepath.Join(subDir, sanitizeLocalLeafName(child.Name))
				if isForbiddenRockPanLocalPath(dstLocal) {
					continue
				}
				t, enqErr := s.cfg.Xfer.Enqueue(ctx, accID, "download", dstLocal, child.Path)
				if enqErr != nil {
					writeJSONError(w, errs.HTTPStatus(enqErr), enqErr.Error())
					return
				}
				enqueued = append(enqueued, t)
			}
		}
	} else {
		if len(req.LocalPaths) == 0 {
			writeJSONError(w, http.StatusBadRequest, "请至少选择一个待上传的本地文件或目录")
			return
		}
		conflictPolicy, cPolErr := normalizeConflictPolicy(req.OnConflict, conflictOverwrite)
		if cPolErr != nil {
			writeJSONError(w, http.StatusBadRequest, cPolErr.Error())
			return
		}
		if hasDotDotSegment(req.TargetVFSDir) {
			writeJSONError(w, http.StatusBadRequest, "目标云端路径包含非法越界段 (..)")
			return
		}
		cleanTargetVFS := normalizeBrowserVFSPath(req.TargetVFSDir)
		if cleanTargetVFS == "/" {
			writeJSONError(w, http.StatusBadRequest, "请选择具体已挂载网盘下的目标目录，不能直接上传至虚拟根 /")
			return
		}
		binding, _, resErr := s.cfg.VFS.Resolve(cleanTargetVFS)
		if resErr != nil {
			writeJSONError(w, errs.HTTPStatus(resErr), resErr.Error())
			return
		}
		accID := strings.TrimSpace(req.AccountID)
		if accID == "" {
			accID = binding.Mount.AccountID
		}
		if suf, rErr := randomHex(6); rErr == nil {
			batchID = "ub-" + suf
		} else {
			batchID = fmt.Sprintf("ub-%d", time.Now().UnixNano())
		}

		ensureUploadDir := func(dirVFS string) error {
			if mkErr := s.cfg.VFS.MakeDir(ctx, dirVFS); mkErr != nil {
				if errors.Is(mkErr, errs.ErrAlreadyExists) {
					ent, stErr := s.cfg.VFS.Stat(ctx, dirVFS)
					if stErr != nil {
						return stErr
					}
					if !ent.IsDir {
						return errs.WrapWithDetail(errs.ErrNotDir, "xfer", "batch_upload", "target_is_file", "目标同名路径已存在文件，无法创建文件夹", nil)
					}
					return nil
				}
				// 部分驱动在目录已存在时可能返回泛化错误，复查 Stat 确为目录则幂等放行。
				if ent, checkErr := s.cfg.VFS.Stat(ctx, dirVFS); checkErr == nil {
					if !ent.IsDir {
						return errs.WrapWithDetail(errs.ErrNotDir, "xfer", "batch_upload", "target_is_file", "目标同名路径已存在文件，无法创建文件夹", nil)
					}
					return nil
				}
				return mkErr
			}
			createdDirs++
			return nil
		}

		enqueueUploadFile := func(localFilePath string, fileSize int64, dstVFSDir string, leafName string) error {
			if len(enqueued) >= maxBatchUploadFiles {
				return nil
			}
			winLeaf := vfs.ToWindowsName(leafName)
			_, dstVFS, skip, suggested, cErr := resolveVFSConflict(ctx, s.cfg.VFS, dstVFSDir, winLeaf, conflictPolicy)
			if errors.Is(cErr, errs.ErrConflict) {
				writeConflictJSON(w, dstVFS, suggested)
				return errBatchResponseWritten
			}
			if cErr != nil {
				return cErr
			}
			if skip {
				skippedConflicts++
				return nil
			}
			t, enqErr := s.cfg.Xfer.EnqueueWithOptions(ctx, xfer.EnqueueOptions{
				AccountID: accID,
				Direction: "upload",
				LocalPath: localFilePath,
				VFSPath:   dstVFS,
				BatchID:   batchID,
			})
			if enqErr != nil {
				return enqErr
			}
			enqueued = append(enqueued, t)
			totalFiles++
			totalBytes += fileSize
			return nil
		}

		for _, rawLP := range req.LocalPaths {
			if len(enqueued) >= maxBatchUploadFiles {
				break
			}
			cleanLP, code, errMsg := validateAndCleanLocalPath(rawLP)
			if errMsg != "" {
				writeJSONError(w, code, errMsg)
				return
			}
			if isForbiddenRockPanLocalPath(cleanLP) {
				writeJSONError(w, http.StatusForbidden, "安全策略禁止上传 RockPan 自身数据库或保险箱密钥文件")
				return
			}
			fi, stErr := os.Stat(cleanLP)
			if stErr != nil {
				writeJSONError(w, http.StatusNotFound, "待上传的本地路径不存在")
				return
			}
			if !fi.IsDir() {
				if err := enqueueUploadFile(cleanLP, fi.Size(), cleanTargetVFS, filepath.Base(cleanLP)); err != nil {
					if errors.Is(err, errBatchResponseWritten) {
						return
					}
					writeJSONError(w, errs.HTTPStatus(err), err.Error())
					return
				}
				continue
			}

			// 递归遍历本地目录（含多层子目录与空目录，跳过符号链接及敏感系统文件）。
			type walkNode struct {
				localDir string
				vfsDir   string
				depth    int
			}
			rootVFSDir := stdpath.Join(cleanTargetVFS, vfs.ToWindowsName(filepath.Base(cleanLP)))
			queue := []walkNode{{localDir: cleanLP, vfsDir: rootVFSDir, depth: 0}}
			for len(queue) > 0 {
				cur := queue[0]
				queue = queue[1:]
				if cur.depth > maxBatchUploadDepth {
					writeJSONError(w, http.StatusBadRequest, fmt.Sprintf("本地目录嵌套层级超过 %d 层上限", maxBatchUploadDepth))
					return
				}
				if err := ensureUploadDir(cur.vfsDir); err != nil {
					writeJSONError(w, errs.HTTPStatus(err), err.Error())
					return
				}
				totalDirs++

				dirEntries, rdErr := os.ReadDir(cur.localDir)
				if rdErr != nil {
					writeJSONError(w, http.StatusForbidden, "无法读取待上传本地目录")
					return
				}
				for _, de := range dirEntries {
					childPath := filepath.Join(cur.localDir, de.Name())
					if isSensitiveRockPanEntry(de.Name(), childPath) {
						continue
					}
					if de.Type()&os.ModeSymlink != 0 {
						continue
					}
					if de.IsDir() {
						childVFSDir := stdpath.Join(cur.vfsDir, vfs.ToWindowsName(de.Name()))
						queue = append(queue, walkNode{
							localDir: childPath,
							vfsDir:   childVFSDir,
							depth:    cur.depth + 1,
						})
						continue
					}
					if len(enqueued) >= maxBatchUploadFiles {
						continue
					}
					var fSize int64
					if info, iErr := de.Info(); iErr == nil {
						fSize = info.Size()
					}
					if err := enqueueUploadFile(childPath, fSize, cur.vfsDir, de.Name()); err != nil {
						if errors.Is(err, errBatchResponseWritten) {
							return
						}
						writeJSONError(w, errs.HTTPStatus(err), err.Error())
						return
					}
				}
			}
		}
	}

	if len(enqueued) == 0 && skippedConflicts == 0 && createdDirs == 0 {
		writeJSONError(w, http.StatusBadRequest, "所选条目中没有可传输的文件或可新建的目录")
		return
	}

	if direction == "download" && len(enqueued) > 0 && resolvedLocalDir != "" {
		s.recordLastDownloadDir(ctx, resolvedLocalDir)
	}

	resp := map[string]any{
		"ok":                true,
		"tasks":             enqueued,
		"enqueued_count":    len(enqueued),
		"created_dirs":      createdDirs,
		"total_files":       totalFiles,
		"total_dirs":        totalDirs,
		"total_bytes":       totalBytes,
		"skipped_dirs":      skippedDirs,
		"skipped_conflicts": skippedConflicts,
	}
	if batchID != "" {
		resp["batch_id"] = batchID
	}
	if resolvedLocalDir != "" {
		resp["target_local_dir"] = resolvedLocalDir
	}
	writeJSON(w, http.StatusOK, resp)
}

func hasDotDotSegment(raw string) bool {
	s := strings.ReplaceAll(strings.TrimSpace(raw), "\\", "/")
	for _, seg := range strings.Split(s, "/") {
		if seg == ".." {
			return true
		}
	}
	return false
}

func normalizeBrowserVFSPath(raw string) string {
	s := strings.ReplaceAll(strings.TrimSpace(raw), "\\", "/")
	if s == "" || s == "/" {
		return "/"
	}
	return stdpath.Clean("/" + strings.TrimPrefix(s, "/"))
}

func validateAndCleanLocalPath(raw string) (cleanPath string, status int, errMsg string) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", http.StatusBadRequest, "本地路径不能为空"
	}
	if strings.ContainsRune(trimmed, 0) {
		return "", http.StatusBadRequest, "本地路径包含非法空字符"
	}
	if hasDotDotSegment(trimmed) {
		return "", http.StatusBadRequest, "禁止本地路径越界访问 (..)"
	}
	// 阻断 Windows 设备命名空间与 UNC 网络路径探测（如 \\.\、\\?\、\\server\share）。
	if strings.HasPrefix(trimmed, `\\`) || strings.HasPrefix(trimmed, "//") {
		return "", http.StatusForbidden, "禁止通过本机选择器访问 UNC 网络共享或设备命名空间"
	}
	if runtime.GOOS == "windows" && len(trimmed) == 2 && trimmed[1] == ':' {
		c := trimmed[0]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') {
			trimmed += `\`
		}
	}
	if !filepath.IsAbs(trimmed) {
		return "", http.StatusBadRequest, "本地路径必须为绝对路径"
	}
	return filepath.Clean(trimmed), 0, ""
}

func cleanCustomVaultKeyPath() string {
	if customKey := strings.TrimSpace(os.Getenv("ROCKPAN_VAULT_KEY_FILE")); customKey != "" {
		return filepath.Clean(customKey)
	}
	return ""
}

func isForbiddenRockPanLocalPath(cleanPath string) bool {
	return isForbiddenRockPanLocalPathFast(cleanPath, cleanCustomVaultKeyPath(), protectedRockPanDataDirs())
}

func isForbiddenRockPanLocalPathFast(cleanPath, customKey string, protectedDirs []string) bool {
	base := filepath.Base(cleanPath)
	if isSensitiveRockPanFileName(base) {
		return true
	}
	if customKey != "" && sameLocalPath(cleanPath, customKey) {
		return true
	}
	for _, dir := range protectedDirs {
		if isSameOrSubLocalPath(cleanPath, dir) {
			return true
		}
	}
	return false
}

func isSensitiveRockPanEntry(name, fullPath string) bool {
	return isSensitiveRockPanEntryFast(name, fullPath, cleanCustomVaultKeyPath(), protectedRockPanDataDirs())
}

func isSensitiveRockPanEntryFast(name, fullPath, customKey string, protectedDirs []string) bool {
	if isSensitiveRockPanFileName(name) {
		return true
	}
	return isForbiddenRockPanLocalPathFast(fullPath, customKey, protectedDirs)
}

func isSensitiveRockPanFileName(name string) bool {
	lower := strings.ToLower(strings.TrimSpace(name))
	if lower == "" {
		return false
	}
	if lower == "rockpan.db" || strings.HasPrefix(lower, "rockpan.db-") || strings.HasPrefix(lower, "rockpan.db.") {
		return true
	}
	if lower == "vault.key" || lower == ".rockpan-machine.key" {
		return true
	}
	if strings.HasPrefix(lower, "vault") && strings.HasSuffix(lower, ".key") {
		return true
	}
	return false
}

func protectedRockPanDataDirs() []string {
	var dirs []string
	if appData := strings.TrimSpace(os.Getenv("LOCALAPPDATA")); appData != "" {
		dirs = append(dirs, filepath.Clean(filepath.Join(appData, "RockPan")))
	}
	if xdg := strings.TrimSpace(os.Getenv("XDG_CONFIG_HOME")); xdg != "" {
		dirs = append(dirs, filepath.Clean(filepath.Join(xdg, "rockpan")))
	}
	if home, err := os.UserHomeDir(); err == nil && strings.TrimSpace(home) != "" && home != "/" {
		dirs = append(dirs, filepath.Clean(filepath.Join(home, ".config", "rockpan")))
	}
	return dirs
}

func sameLocalPath(a, b string) bool {
	if runtime.GOOS == "windows" {
		return strings.EqualFold(filepath.Clean(a), filepath.Clean(b))
	}
	return filepath.Clean(a) == filepath.Clean(b)
}

func isSameOrSubLocalPath(target, baseDir string) bool {
	if baseDir == "" {
		return false
	}
	tClean := filepath.Clean(target)
	bClean := filepath.Clean(baseDir)
	if sameLocalPath(tClean, bClean) {
		return true
	}
	sep := string(filepath.Separator)
	prefix := bClean
	if !strings.HasSuffix(prefix, sep) {
		prefix += sep
	}
	if runtime.GOOS == "windows" {
		return strings.HasPrefix(strings.ToLower(tClean), strings.ToLower(prefix))
	}
	return strings.HasPrefix(tClean, prefix)
}

func sanitizeLocalLeafName(name string) string {
	clean := strings.TrimSpace(name)
	clean = strings.ReplaceAll(clean, "/", "_")
	clean = strings.ReplaceAll(clean, `\`, "_")
	if clean == "" || clean == "." || clean == ".." {
		return "unnamed_item"
	}
	return clean
}

const localRootsCacheTTL = 15 * time.Second

func extractDriveLetterByte(raw string) (byte, bool) {
	s := strings.TrimSpace(raw)
	if len(s) >= 2 && s[1] == ':' {
		ch := s[0]
		if ch >= 'a' && ch <= 'z' {
			ch -= 'a' - 'A'
		}
		if ch >= 'A' && ch <= 'Z' {
			return ch, true
		}
	}
	return 0, false
}

func driveLettersFingerprint(letters map[byte]bool) string {
	if len(letters) == 0 {
		return ""
	}
	var buf [26]byte
	n := 0
	for ch := byte('A'); ch <= 'Z'; ch++ {
		if letters[ch] {
			buf[n] = ch
			n++
		}
	}
	return string(buf[:n])
}

func (s *Server) activeMountedDriveLetters() map[byte]bool {
	letters := make(map[byte]bool)
	if s == nil {
		return letters
	}
	if s.cfg.Platform != nil {
		for _, am := range s.cfg.Platform.ListActiveMounts() {
			if ch, ok := extractDriveLetterByte(am.Letter); ok {
				letters[ch] = true
			}
		}
	}
	if s.cfg.VFS != nil {
		for _, b := range s.cfg.VFS.ListMounts() {
			if ch, ok := extractDriveLetterByte(b.Mount.Letter); ok {
				letters[ch] = true
			}
		}
	}
	return letters
}

func (s *Server) discoverLocalRootsCached(forceRefresh bool) []LocalFSRoot {
	exclude := s.activeMountedDriveLetters()
	if s == nil {
		return discoverLocalRootsExcluding(exclude)
	}
	key := driveLettersFingerprint(exclude)

	s.localRootsMu.Lock()
	if !forceRefresh && len(s.localRootsCached) > 0 && s.localRootsKey == key && time.Since(s.localRootsAt) < localRootsCacheTTL {
		out := make([]LocalFSRoot, len(s.localRootsCached))
		copy(out, s.localRootsCached)
		s.localRootsMu.Unlock()
		return out
	}
	s.localRootsMu.Unlock()

	fresh := discoverLocalRootsExcluding(exclude)

	s.localRootsMu.Lock()
	s.localRootsCached = fresh
	s.localRootsKey = key
	s.localRootsAt = time.Now()
	out := make([]LocalFSRoot, len(fresh))
	copy(out, fresh)
	s.localRootsMu.Unlock()
	return out
}

func discoverLocalRoots() []LocalFSRoot {
	return discoverLocalRootsExcluding(nil)
}

func discoverLocalRootsExcluding(excludeLetters map[byte]bool) []LocalFSRoot {
	customKey := cleanCustomVaultKeyPath()
	protectedDirs := protectedRockPanDataDirs()

	var roots []LocalFSRoot
	seen := make(map[string]bool)
	pushUnique := func(rt LocalFSRoot) {
		clean := filepath.Clean(rt.Path)
		key := clean
		if runtime.GOOS == "windows" {
			key = strings.ToLower(clean)
		}
		if seen[key] || isForbiddenRockPanLocalPathFast(clean, customKey, protectedDirs) {
			return
		}
		seen[key] = true
		rt.Path = clean
		roots = append(roots, rt)
	}

	addShortcut := func(label, p, category string) {
		trimmed := strings.TrimSpace(p)
		if trimmed == "" || strings.HasPrefix(trimmed, `\\`) || strings.HasPrefix(trimmed, "//") {
			return
		}
		clean := filepath.Clean(trimmed)
		if isForbiddenRockPanLocalPathFast(clean, customKey, protectedDirs) {
			return
		}
		if fi, err := os.Stat(clean); err == nil && fi.IsDir() {
			pushUnique(LocalFSRoot{
				Label:    label,
				Path:     clean,
				Category: category,
			})
		}
	}

	if home, err := os.UserHomeDir(); err == nil && strings.TrimSpace(home) != "" {
		addShortcut("用户主目录", home, "home")
		addShortcut("下载 (Downloads)", filepath.Join(home, "Downloads"), "downloads")
		addShortcut("文档 (Documents)", filepath.Join(home, "Documents"), "docs")
		addShortcut("桌面 (Desktop)", filepath.Join(home, "Desktop"), "folder")
	}

	for _, drvRoot := range discoverLocalDrives(excludeLetters) {
		pushUnique(drvRoot)
	}
	return roots
}

// discoverAndroidQuickRoots 探测 Android 共享存储常见相册、图片、下载与文档目录及应用私有下载目录，供移动端目录选择器使用。
func discoverAndroidQuickRoots(storageRoot, appDownloadsDir string) []LocalFSRoot {
	roots := make([]LocalFSRoot, 0, 7)
	seen := make(map[string]bool)
	appendIfDir := func(label, rawPath, category string) {
		trimmed := strings.TrimSpace(rawPath)
		if trimmed == "" {
			return
		}
		clean := filepath.Clean(trimmed)
		if seen[clean] {
			return
		}
		fi, err := os.Stat(clean)
		if err != nil || !fi.IsDir() {
			return
		}
		seen[clean] = true
		roots = append(roots, LocalFSRoot{
			Label:    label,
			Path:     clean,
			Category: category,
		})
	}

	if strings.TrimSpace(storageRoot) != "" {
		base := filepath.Clean(storageRoot)
		appendIfDir("手机相册 (DCIM/Camera)", filepath.Join(base, "DCIM", "Camera"), "image")
		appendIfDir("相册与截屏 (DCIM)", filepath.Join(base, "DCIM"), "image")
		appendIfDir("图片目录 (Pictures)", filepath.Join(base, "Pictures"), "image")
		appendIfDir("系统下载 (Download)", filepath.Join(base, "Download"), "downloads")
		appendIfDir("文档目录 (Documents)", filepath.Join(base, "Documents"), "docs")
		appendIfDir("共享存储 (/storage/emulated/0)", base, "drive")
	}
	if strings.TrimSpace(appDownloadsDir) != "" {
		appendIfDir("RockPan 应用下载目录", appDownloadsDir, "downloads")
	}
	return roots
}

func buildLocalBreadcrumbs(cleanPath string) []BrowserBreadcrumb {
	crumbs := []BrowserBreadcrumb{{Label: "本机位置", Path: ""}}
	if cleanPath == "" {
		return crumbs
	}
	vol := filepath.VolumeName(cleanPath)
	sep := string(filepath.Separator)
	if vol != "" {
		rootPath := vol + sep
		crumbs = append(crumbs, BrowserBreadcrumb{Label: vol, Path: rootPath})
		rest := strings.TrimPrefix(cleanPath, rootPath)
		rest = strings.TrimPrefix(rest, vol)
		rest = strings.Trim(rest, `/\`)
		if rest == "" {
			return crumbs
		}
		cur := rootPath
		for _, seg := range strings.Split(rest, sep) {
			if seg == "" {
				continue
			}
			cur = filepath.Join(cur, seg)
			crumbs = append(crumbs, BrowserBreadcrumb{Label: seg, Path: cur})
		}
		return crumbs
	}

	crumbs = append(crumbs, BrowserBreadcrumb{Label: "/", Path: "/"})
	rest := strings.Trim(cleanPath, "/")
	if rest == "" {
		return crumbs
	}
	cur := "/"
	for _, seg := range strings.Split(rest, "/") {
		if seg == "" {
			continue
		}
		cur = filepath.Join(cur, seg)
		crumbs = append(crumbs, BrowserBreadcrumb{Label: seg, Path: cur})
	}
	return crumbs
}

func inferMediaCategory(name string, isDir bool) string {
	if isDir {
		return "folder"
	}
	ext := strings.ToLower(stdpath.Ext(strings.ReplaceAll(name, `\`, "/")))
	switch ext {
	case ".mp4", ".mkv", ".avi", ".mov", ".wmv", ".flv", ".webm", ".ts", ".m2ts", ".rmvb", ".m4v":
		return "video"
	case ".mp3", ".flac", ".wav", ".aac", ".ogg", ".m4a", ".ape", ".opus", ".wma":
		return "audio"
	case ".jpg", ".jpeg", ".png", ".gif", ".webp", ".bmp", ".svg", ".heic", ".avif", ".tiff":
		return "image"
	case ".pdf", ".doc", ".docx", ".xls", ".xlsx", ".ppt", ".pptx", ".txt", ".md", ".csv", ".json", ".yaml", ".yml", ".epub":
		return "doc"
	case ".zip", ".rar", ".7z", ".tar", ".gz", ".bz2", ".xz", ".zst", ".iso":
		return "archive"
	default:
		return "other"
	}
}

func (s *Server) isVFSDeleteAllowed(ctx context.Context) bool {
	if s.cfg.Store == nil {
		return false
	}
	v, err := s.cfg.Store.GetPref(ctx, prefVFSAllowDelete)
	if err != nil {
		return false
	}
	return strings.TrimSpace(v) == "1"
}

func isValidSingleSegmentName(name string) bool {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" || trimmed == "." || trimmed == ".." {
		return false
	}
	if strings.ContainsAny(trimmed, `/\`) || strings.ContainsRune(trimmed, 0) {
		return false
	}
	return true
}

func appendCopySuffix(name string) string {
	ext := stdpath.Ext(name)
	if ext == "" || ext == name {
		return name + " (副本)"
	}
	stem := strings.TrimSuffix(name, ext)
	return stem + " (副本)" + ext
}

func normalizeConflictPolicy(raw, defaultPolicy string) (string, error) {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return defaultPolicy, nil
	}
	switch s {
	case conflictAsk, conflictOverwrite, conflictSkip, conflictRename:
		return s, nil
	default:
		return "", errors.New("不支持的同名冲突策略，仅允许 overwrite / skip / rename / ask")
	}
}

func nextUniqueConflictName(ctx context.Context, v *vfs.VFS, dirPath, leafName string) (string, error) {
	ext := stdpath.Ext(leafName)
	stem := leafName
	if ext == leafName {
		ext = ""
	} else if ext != "" {
		stem = strings.TrimSuffix(leafName, ext)
	}
	for i := 1; i <= 999; i++ {
		cand := fmt.Sprintf("%s (%d)%s", stem, i, ext)
		_, err := v.Stat(ctx, stdpath.Join(dirPath, cand))
		if errors.Is(err, errs.ErrNotFound) {
			return cand, nil
		}
		if err != nil {
			return "", err
		}
	}
	return "", errors.New("同名自动重命名候选序号已耗尽")
}

// resolveVFSConflict 检测目标目录中同名碰撞并按 on_conflict 策略计算最终落盘名。
func resolveVFSConflict(ctx context.Context, v *vfs.VFS, dstDir, leafName, policy string) (finalName, finalPath string, skip bool, suggested string, err error) {
	target := stdpath.Join(dstDir, leafName)
	_, statErr := v.Stat(ctx, target)
	if errors.Is(statErr, errs.ErrNotFound) {
		return leafName, target, false, "", nil
	}
	if statErr != nil {
		return "", "", false, "", statErr
	}

	switch policy {
	case conflictOverwrite:
		return leafName, target, false, "", nil
	case conflictSkip:
		return leafName, target, true, "", nil
	case conflictRename:
		nextName, nErr := nextUniqueConflictName(ctx, v, dstDir, leafName)
		if nErr != nil {
			return "", "", false, "", nErr
		}
		return nextName, stdpath.Join(dstDir, nextName), false, "", nil
	default:
		sugg, _ := nextUniqueConflictName(ctx, v, dstDir, leafName)
		return leafName, target, false, sugg, errs.ErrConflict
	}
}

func writeConflictJSON(w http.ResponseWriter, conflictPath, suggestedName string) {
	writeJSON(w, http.StatusConflict, map[string]any{
		"error":          "目标位置已存在同名文件或文件夹",
		"code":           "conflict",
		"conflict_path":  conflictPath,
		"suggested_name": suggestedName,
	})
}

func (s *Server) handleGetVFSSettings(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()

	writeJSON(w, http.StatusOK, map[string]any{
		"allow_delete": s.isVFSDeleteAllowed(ctx),
	})
}

func (s *Server) handleSetVFSSettings(w http.ResponseWriter, r *http.Request) {
	if s.cfg.Store == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "存储服务未初始化")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()

	var req struct {
		AllowDelete bool `json:"allow_delete"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4*1024)).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "云端安全设置参数格式非法")
		return
	}

	val := "0"
	if req.AllowDelete {
		val = "1"
	}
	if err := s.cfg.Store.SetPref(ctx, prefVFSAllowDelete, val); err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.RecordAuditEvent("", "vfs", "vfs_settings", "/", 0, nil, "allow_delete="+val)
	writeJSON(w, http.StatusOK, map[string]any{
		"allow_delete": req.AllowDelete,
	})
}

func (s *Server) recordVFSOpLog(ctx context.Context, batchID, opType, srcPath, dstPath string, opErr error, skipped bool) {
	if s == nil || s.cfg.Store == nil {
		return
	}
	bid := strings.TrimSpace(batchID)
	if bid == "" {
		bid = fmt.Sprintf("%s-%d", opType, time.Now().UnixNano())
	}
	status := store.OpLogStatusOK
	errMsg := ""
	if skipped {
		status = store.OpLogStatusSkipped
	} else if opErr != nil {
		status = store.OpLogStatusFailed
		errMsg = opErr.Error()
	}
	logCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	_, _ = s.cfg.Store.InsertOpLog(logCtx, store.OpLog{
		BatchID: bid,
		OpType:  opType,
		SrcPath: srcPath,
		DstPath: dstPath,
		Status:  status,
		ErrMsg:  errMsg,
		TS:      time.Now().Unix(),
	})
}

func (s *Server) executeVFSCopyStream(parentCtx, metaCtx context.Context, cleanSrc, dstPath string) (int64, error) {
	if s.cfg.VFS == nil {
		return 0, errs.Wrap(errs.ErrNotSupported, "vfs", "copy", nil)
	}
	res, err := s.cfg.VFS.CopyEntry(parentCtx, metaCtx, cleanSrc, stdpath.Dir(dstPath), vfs.FileOpOptions{
		OnConflict: vfs.ConflictOverwrite,
		NewName:    stdpath.Base(dstPath),
	})
	return res.BytesCopied, err
}

func (s *Server) handleVFSMkdir(w http.ResponseWriter, r *http.Request) {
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
		BatchID    string `json:"batch_id"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 8*1024)).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "新建文件夹参数格式非法")
		return
	}
	if hasDotDotSegment(req.ParentPath) {
		writeJSONError(w, http.StatusBadRequest, "禁止云端路径越界访问 (..)")
		return
	}
	parent := normalizeBrowserVFSPath(req.ParentPath)
	if parent == "/" {
		writeJSONError(w, http.StatusBadRequest, "不能直接在虚拟根 / 下新建文件夹，请先进入具体挂载网盘")
		return
	}
	name := strings.TrimSpace(req.Name)
	if !isValidSingleSegmentName(name) {
		writeJSONError(w, http.StatusBadRequest, "文件夹名称不能为空且不能包含路径分隔符")
		return
	}

	target := stdpath.Join(parent, name)
	binding, _, rErr := s.cfg.VFS.Resolve(target)
	if rErr != nil {
		writeJSONError(w, errs.HTTPStatus(rErr), rErr.Error())
		return
	}
	if stCode, errCode, reason := s.checkVFSBindingPermission(ctx, binding, "mkdir"); stCode != 0 {
		s.RecordAuditEvent(binding.Mount.AccountID, "vfs", "vfs_mkdir", target, time.Since(start), errs.ErrPermission, errCode)
		s.recordVFSOpLog(r.Context(), req.BatchID, "mkdir", target, target, errors.New(reason), false)
		writeJSONErrorWithCode(w, stCode, errCode, reason)
		return
	}

	err := s.cfg.VFS.MakeDir(ctx, target)
	s.RecordAuditEvent(binding.Mount.AccountID, "vfs", "vfs_mkdir", target, time.Since(start), err, "")
	s.recordVFSOpLog(r.Context(), req.BatchID, "mkdir", target, target, err, false)
	if err != nil {
		writeJSONError(w, errs.HTTPStatus(err), err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":   true,
		"path": target,
	})
}

func (s *Server) handleVFSRename(w http.ResponseWriter, r *http.Request) {
	if s.cfg.VFS == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "虚拟文件系统尚未初始化")
		return
	}
	start := time.Now()
	ctx, cancel := context.WithTimeout(r.Context(), vfsMetaOpTimeout)
	defer cancel()

	var req struct {
		Path    string `json:"path"`
		NewName string `json:"new_name"`
		BatchID string `json:"batch_id"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 8*1024)).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "重命名参数格式非法")
		return
	}
	if hasDotDotSegment(req.Path) {
		writeJSONError(w, http.StatusBadRequest, "禁止云端路径越界访问 (..)")
		return
	}
	cleanSrc := normalizeBrowserVFSPath(req.Path)
	if cleanSrc == "/" {
		writeJSONError(w, http.StatusBadRequest, "不能重命名虚拟根目录")
		return
	}
	binding, _, err := s.cfg.VFS.Resolve(cleanSrc)
	if err != nil {
		writeJSONError(w, errs.HTTPStatus(err), err.Error())
		return
	}
	if cleanSrc == binding.Mount.VFSPath {
		writeJSONError(w, http.StatusForbidden, "不能直接重命名顶层挂载点")
		return
	}
	if stCode, errCode, reason := s.checkVFSBindingPermission(ctx, binding, "rename"); stCode != 0 {
		s.RecordAuditEvent(binding.Mount.AccountID, "vfs", "vfs_rename", cleanSrc, time.Since(start), errs.ErrPermission, errCode)
		s.recordVFSOpLog(r.Context(), req.BatchID, "rename", cleanSrc, "", errors.New(reason), false)
		writeJSONErrorWithCode(w, stCode, errCode, reason)
		return
	}

	newName := strings.TrimSpace(req.NewName)
	if !isValidSingleSegmentName(newName) {
		writeJSONError(w, http.StatusBadRequest, "新名称不能为空且不能包含路径分隔符")
		return
	}

	dstPath := stdpath.Join(stdpath.Dir(cleanSrc), newName)
	if dstPath == cleanSrc {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "path": dstPath})
		return
	}
	if _, statErr := s.cfg.VFS.Stat(ctx, dstPath); statErr == nil {
		writeJSONError(w, http.StatusConflict, "目标位置已存在同名文件或文件夹")
		return
	}

	mvRes, err := s.cfg.VFS.MoveEntry(r.Context(), ctx, cleanSrc, stdpath.Dir(cleanSrc), vfs.FileOpOptions{
		OnConflict: vfs.ConflictAsk,
		NewName:    newName,
	})
	if mvRes.DstPath != "" {
		dstPath = mvRes.DstPath
	}
	s.RecordAuditEvent(binding.Mount.AccountID, "vfs", "vfs_rename", dstPath, time.Since(start), err, "")
	s.recordVFSOpLog(r.Context(), req.BatchID, "rename", cleanSrc, dstPath, err, false)
	if err != nil {
		if errors.Is(err, errs.ErrConflict) {
			writeJSONError(w, http.StatusConflict, "目标位置已存在同名文件或文件夹")
			return
		}
		writeJSONError(w, errs.HTTPStatus(err), err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":       true,
		"old_path": cleanSrc,
		"path":     dstPath,
	})
}

func (s *Server) handleVFSMove(w http.ResponseWriter, r *http.Request) {
	if s.cfg.VFS == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "虚拟文件系统尚未初始化")
		return
	}
	start := time.Now()
	ctx, cancel := context.WithTimeout(r.Context(), vfsMetaOpTimeout)
	defer cancel()

	var req struct {
		SrcPath    string `json:"src_path"`
		DstDir     string `json:"dst_dir"`
		OnConflict string `json:"on_conflict"`
		BatchID    string `json:"batch_id"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 8*1024)).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "移动参数格式非法")
		return
	}
	policy, polErr := normalizeConflictPolicy(req.OnConflict, conflictAsk)
	if polErr != nil {
		writeJSONError(w, http.StatusBadRequest, polErr.Error())
		return
	}
	if hasDotDotSegment(req.SrcPath) || hasDotDotSegment(req.DstDir) {
		writeJSONError(w, http.StatusBadRequest, "禁止云端路径越界访问 (..)")
		return
	}
	cleanSrc := normalizeBrowserVFSPath(req.SrcPath)
	cleanDstDir := normalizeBrowserVFSPath(req.DstDir)
	if cleanSrc == "/" || cleanDstDir == "/" {
		writeJSONError(w, http.StatusBadRequest, "请选择具体网盘内的源条目和目标文件夹")
		return
	}

	srcBind, _, err := s.cfg.VFS.Resolve(cleanSrc)
	if err != nil {
		writeJSONError(w, errs.HTTPStatus(err), err.Error())
		return
	}
	dstBind, _, err := s.cfg.VFS.Resolve(cleanDstDir)
	if err != nil {
		writeJSONError(w, errs.HTTPStatus(err), err.Error())
		return
	}
	if cleanSrc == srcBind.Mount.VFSPath {
		writeJSONError(w, http.StatusForbidden, "不能移动顶层挂载点")
		return
	}

	isCrossMount := srcBind.Mount.VFSPath != dstBind.Mount.VFSPath
	if stCode, errCode, reason := s.checkVFSBindingPermission(ctx, srcBind, "move"); stCode != 0 {
		s.RecordAuditEvent(srcBind.Mount.AccountID, "vfs", "vfs_move", cleanSrc, time.Since(start), errs.ErrPermission, errCode)
		s.recordVFSOpLog(r.Context(), req.BatchID, "move", cleanSrc, cleanDstDir, errors.New(reason), false)
		writeJSONErrorWithCode(w, stCode, errCode, reason)
		return
	}
	if isCrossMount {
		if stCode, errCode, reason := s.checkVFSBindingPermission(ctx, dstBind, "copy"); stCode != 0 {
			s.RecordAuditEvent(dstBind.Mount.AccountID, "vfs", "vfs_move", cleanDstDir, time.Since(start), errs.ErrPermission, errCode)
			s.recordVFSOpLog(r.Context(), req.BatchID, "move", cleanSrc, cleanDstDir, errors.New(reason), false)
			writeJSONErrorWithCode(w, stCode, errCode, reason)
			return
		}
		if !s.isVFSDeleteAllowed(ctx) {
			reason := "跨网盘移动会删除源文件，请先在「设置」开启云端删除保护开关，或改用「复制」功能"
			s.RecordAuditEvent(srcBind.Mount.AccountID, "vfs", "vfs_move", cleanSrc, time.Since(start), errs.ErrPermission, "delete_gate_disabled")
			s.recordVFSOpLog(r.Context(), req.BatchID, "move", cleanSrc, cleanDstDir, errors.New(reason), false)
			writeJSONErrorWithCode(w, http.StatusBadRequest, "delete_gate_disabled", reason)
			return
		}
		if stCode, errCode, reason := s.checkVFSBindingPermission(ctx, srcBind, "delete"); stCode != 0 {
			s.RecordAuditEvent(srcBind.Mount.AccountID, "vfs", "vfs_move", cleanSrc, time.Since(start), errs.ErrPermission, errCode)
			s.recordVFSOpLog(r.Context(), req.BatchID, "move", cleanSrc, cleanDstDir, errors.New(reason), false)
			writeJSONErrorWithCode(w, stCode, errCode, reason)
			return
		}
	}

	if cleanDstDir == cleanSrc || strings.HasPrefix(cleanDstDir, cleanSrc+"/") {
		writeJSONError(w, http.StatusBadRequest, "不能把文件夹移动到其自身或子目录内")
		return
	}
	if dstEnt, statErr := s.cfg.VFS.Stat(ctx, cleanDstDir); statErr != nil {
		writeJSONError(w, errs.HTTPStatus(statErr), statErr.Error())
		return
	} else if !dstEnt.IsDir {
		writeJSONError(w, http.StatusBadRequest, "目标路径不是文件夹")
		return
	}

	origDstPath := stdpath.Join(cleanDstDir, stdpath.Base(cleanSrc))
	if origDstPath == cleanSrc {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "path": origDstPath})
		return
	}
	_, finalDstPath, skip, suggested, cErr := resolveVFSConflict(ctx, s.cfg.VFS, cleanDstDir, stdpath.Base(cleanSrc), policy)
	if errors.Is(cErr, errs.ErrConflict) {
		writeConflictJSON(w, finalDstPath, suggested)
		return
	}
	if cErr != nil {
		writeJSONError(w, errs.HTTPStatus(cErr), cErr.Error())
		return
	}
	if skip {
		s.RecordAuditEvent(srcBind.Mount.AccountID, "vfs", "vfs_move", origDstPath, time.Since(start), nil, "conflict=skip")
		s.recordVFSOpLog(r.Context(), req.BatchID, "move", cleanSrc, origDstPath, nil, true)
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":              true,
			"skipped":         true,
			"conflict_action": conflictSkip,
			"src_path":        cleanSrc,
			"path":            origDstPath,
			"cross_mount":     isCrossMount,
		})
		return
	}

	mvRes, err := s.cfg.VFS.MoveEntry(r.Context(), ctx, cleanSrc, cleanDstDir, vfs.FileOpOptions{
		OnConflict: vfs.ConflictPolicy(policy),
		NewName:    stdpath.Base(finalDstPath),
	})
	if mvRes.DstPath != "" {
		finalDstPath = mvRes.DstPath
	}
	detail := "cross_mount=false"
	if isCrossMount {
		detail = "cross_mount=true"
	}
	s.RecordAuditEvent(srcBind.Mount.AccountID, "vfs", "vfs_move", finalDstPath, time.Since(start), err, detail)
	s.recordVFSOpLog(r.Context(), req.BatchID, "move", cleanSrc, finalDstPath, err, false)
	if err != nil {
		if errors.Is(err, errs.ErrConflict) {
			sugg, _ := s.cfg.VFS.NextUniqueName(ctx, cleanDstDir, stdpath.Base(finalDstPath))
			writeConflictJSON(w, finalDstPath, sugg)
			return
		}
		writeJSONError(w, errs.HTTPStatus(err), err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":              true,
		"src_path":        cleanSrc,
		"path":            finalDstPath,
		"is_dir":          mvRes.IsDir,
		"cross_mount":     mvRes.CrossMount,
		"bytes_moved":     mvRes.BytesMoved,
		"files_moved":     mvRes.FilesMoved,
		"dirs_created":    mvRes.DirsCreated,
		"conflict_action": policy,
	})
}

func (s *Server) handleVFSCopy(w http.ResponseWriter, r *http.Request) {
	if s.cfg.VFS == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "虚拟文件系统尚未初始化")
		return
	}
	start := time.Now()
	metaCtx, metaCancel := context.WithTimeout(r.Context(), vfsMetaOpTimeout)
	defer metaCancel()

	var req struct {
		SrcPath    string `json:"src_path"`
		DstDir     string `json:"dst_dir"`
		NewName    string `json:"new_name"`
		OnConflict string `json:"on_conflict"`
		BatchID    string `json:"batch_id"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 8*1024)).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "复制参数格式非法")
		return
	}
	policy, polErr := normalizeConflictPolicy(req.OnConflict, conflictAsk)
	if polErr != nil {
		writeJSONError(w, http.StatusBadRequest, polErr.Error())
		return
	}
	if hasDotDotSegment(req.SrcPath) || hasDotDotSegment(req.DstDir) {
		writeJSONError(w, http.StatusBadRequest, "禁止云端路径越界访问 (..)")
		return
	}
	cleanSrc := normalizeBrowserVFSPath(req.SrcPath)
	cleanDstDir := normalizeBrowserVFSPath(req.DstDir)
	if cleanSrc == "/" || cleanDstDir == "/" {
		writeJSONError(w, http.StatusBadRequest, "请选择具体网盘内的源条目和目标文件夹")
		return
	}

	srcBind, _, err := s.cfg.VFS.Resolve(cleanSrc)
	if err != nil {
		writeJSONError(w, errs.HTTPStatus(err), err.Error())
		return
	}
	if cleanSrc == srcBind.Mount.VFSPath {
		writeJSONError(w, http.StatusBadRequest, "不支持直接复制顶层挂载点")
		return
	}
	dstBind, _, err := s.cfg.VFS.Resolve(cleanDstDir)
	if err != nil {
		writeJSONError(w, errs.HTTPStatus(err), err.Error())
		return
	}
	if stCode, errCode, reason := s.checkVFSBindingPermission(metaCtx, dstBind, "copy"); stCode != 0 {
		s.RecordAuditEvent(dstBind.Mount.AccountID, "vfs", "vfs_copy", cleanDstDir, time.Since(start), errs.ErrPermission, errCode)
		s.recordVFSOpLog(r.Context(), req.BatchID, "copy", cleanSrc, cleanDstDir, errors.New(reason), false)
		writeJSONErrorWithCode(w, stCode, errCode, reason)
		return
	}

	srcEnt, err := s.cfg.VFS.Stat(metaCtx, cleanSrc)
	if err != nil {
		writeJSONError(w, errs.HTTPStatus(err), err.Error())
		return
	}
	if dstDirEnt, err := s.cfg.VFS.Stat(metaCtx, cleanDstDir); err != nil {
		writeJSONError(w, errs.HTTPStatus(err), err.Error())
		return
	} else if !dstDirEnt.IsDir {
		writeJSONError(w, http.StatusBadRequest, "目标路径不是文件夹")
		return
	}
	if srcEnt.IsDir && (cleanDstDir == cleanSrc || strings.HasPrefix(cleanDstDir, cleanSrc+"/")) {
		writeJSONError(w, http.StatusBadRequest, "不能把文件夹复制到其自身或子目录内")
		return
	}

	leafName := strings.TrimSpace(req.NewName)
	if leafName != "" {
		if !isValidSingleSegmentName(leafName) {
			writeJSONError(w, http.StatusBadRequest, "目标名称不能为空且不能包含路径分隔符")
			return
		}
	} else {
		leafName = stdpath.Base(cleanSrc)
		if stdpath.Join(cleanDstDir, leafName) == cleanSrc {
			leafName = appendCopySuffix(leafName)
		}
	}

	finalLeaf, dstPath, skip, suggested, cErr := resolveVFSConflict(metaCtx, s.cfg.VFS, cleanDstDir, leafName, policy)
	if errors.Is(cErr, errs.ErrConflict) {
		writeConflictJSON(w, dstPath, suggested)
		return
	}
	if cErr != nil {
		writeJSONError(w, errs.HTTPStatus(cErr), cErr.Error())
		return
	}
	if skip {
		s.RecordAuditEvent(dstBind.Mount.AccountID, "vfs", "vfs_copy", dstPath, time.Since(start), nil, "conflict=skip")
		s.recordVFSOpLog(r.Context(), req.BatchID, "copy", cleanSrc, dstPath, nil, true)
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":              true,
			"skipped":         true,
			"conflict_action": conflictSkip,
			"src_path":        cleanSrc,
			"dst_path":        dstPath,
			"is_dir":          srcEnt.IsDir,
			"bytes_copied":    0,
		})
		return
	}

	cpRes, copyErr := s.cfg.VFS.CopyEntry(r.Context(), metaCtx, cleanSrc, cleanDstDir, vfs.FileOpOptions{
		OnConflict: vfs.ConflictPolicy(policy),
		NewName:    finalLeaf,
	})
	if cpRes.DstPath != "" {
		dstPath = cpRes.DstPath
	}

	detail := fmt.Sprintf("src_mount=%s,dst_mount=%s,native=%v,dir=%v", srcBind.Mount.VFSPath, dstBind.Mount.VFSPath, cpRes.UsedNativeCopy, srcEnt.IsDir)
	s.RecordAuditEvent(dstBind.Mount.AccountID, "vfs", "vfs_copy", dstPath, time.Since(start), copyErr, detail)
	s.recordVFSOpLog(r.Context(), req.BatchID, "copy", cleanSrc, dstPath, copyErr, false)
	if copyErr != nil {
		if errors.Is(copyErr, errs.ErrConflict) {
			sugg, _ := s.cfg.VFS.NextUniqueName(metaCtx, cleanDstDir, finalLeaf)
			writeConflictJSON(w, dstPath, sugg)
			return
		}
		if errors.Is(copyErr, errs.ErrNotSupported) && strings.Contains(copyErr.Error(), "流式读取") {
			writeJSONError(w, http.StatusNotImplemented, copyErr.Error())
			return
		}
		writeJSONError(w, errs.HTTPStatus(copyErr), copyErr.Error())
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":               true,
		"src_path":         cleanSrc,
		"dst_path":         dstPath,
		"is_dir":           cpRes.IsDir,
		"used_native_copy": cpRes.UsedNativeCopy,
		"bytes_copied":     cpRes.BytesCopied,
		"files_copied":     cpRes.FilesCopied,
		"dirs_created":     cpRes.DirsCreated,
		"conflict_action":  policy,
	})
}

func (s *Server) handleVFSDelete(w http.ResponseWriter, r *http.Request) {
	if s.cfg.VFS == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "虚拟文件系统尚未初始化")
		return
	}
	start := time.Now()
	ctx, cancel := context.WithTimeout(r.Context(), vfsMetaOpTimeout)
	defer cancel()

	var req struct {
		Path        string `json:"path"`
		ConfirmName string `json:"confirm_name"`
		BatchID     string `json:"batch_id"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 8*1024)).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "删除参数格式非法")
		return
	}

	if !s.isVFSDeleteAllowed(ctx) {
		s.RecordAuditEvent("", "vfs", "vfs_delete", req.Path, time.Since(start), errs.ErrPermission, "delete_disabled")
		writeJSONError(w, http.StatusForbidden, "云端删除功能默认关闭，请先到「设置」开启云端删除保护开关")
		return
	}

	if hasDotDotSegment(req.Path) {
		writeJSONError(w, http.StatusBadRequest, "禁止云端路径越界访问 (..)")
		return
	}
	cleanP := normalizeBrowserVFSPath(req.Path)
	if cleanP == "/" {
		writeJSONError(w, http.StatusForbidden, "不能删除虚拟根目录")
		return
	}
	binding, _, err := s.cfg.VFS.Resolve(cleanP)
	if err != nil {
		writeJSONError(w, errs.HTTPStatus(err), err.Error())
		return
	}
	if cleanP == binding.Mount.VFSPath {
		writeJSONError(w, http.StatusForbidden, "不能直接删除顶层网盘挂载点")
		return
	}
	if stCode, errCode, reason := s.checkVFSBindingPermission(ctx, binding, "delete"); stCode != 0 {
		s.RecordAuditEvent(binding.Mount.AccountID, "vfs", "vfs_delete", cleanP, time.Since(start), errs.ErrPermission, errCode)
		s.recordVFSOpLog(r.Context(), req.BatchID, "delete", cleanP, "", errors.New(reason), false)
		writeJSONErrorWithCode(w, stCode, errCode, reason)
		return
	}

	ent, err := s.cfg.VFS.Stat(ctx, cleanP)
	if err != nil {
		writeJSONError(w, errs.HTTPStatus(err), err.Error())
		return
	}
	expectedName := ent.Name
	if expectedName == "" {
		expectedName = stdpath.Base(cleanP)
	}
	if strings.TrimSpace(req.ConfirmName) != expectedName {
		s.RecordAuditEvent(binding.Mount.AccountID, "vfs", "vfs_delete", cleanP, time.Since(start), errs.ErrPermission, "confirm_name_mismatch")
		writeJSONError(w, http.StatusBadRequest, "二次确认名称不匹配，请完整输入目标名称「"+expectedName+"」")
		return
	}

	err = s.cfg.VFS.Remove(ctx, cleanP)
	s.RecordAuditEvent(binding.Mount.AccountID, "vfs", "vfs_delete", cleanP, time.Since(start), err, "confirm_name_verified")
	s.recordVFSOpLog(r.Context(), req.BatchID, "delete", cleanP, "", err, false)
	if err != nil {
		writeJSONError(w, errs.HTTPStatus(err), err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":           true,
		"deleted_path": cleanP,
	})
}
