package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	stdpath "path"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/store"
	"github.com/lcq3327/rockpan/core/vfs"
)

// SearchHitDTO 表示跨盘聚合搜索单条命中文件或目录（向前端屏蔽内部 vfs_path 术语，仅保留 drive_id 与相对 path）。
type SearchHitDTO struct {
	DriveID  string `json:"drive_id"`
	Drive    string `json:"drive_name"`
	Name     string `json:"name"`
	Path     string `json:"path"`
	Size     int64  `json:"size"`
	ModTime  int64  `json:"mod_time"`
	IsDir    bool   `json:"is_dir"`
	Category string `json:"category"`
	Source   string `json:"source"` // native | index | cache
}

// SearchSourceStatusDTO 描述单个网盘在并发聚合检索中的来源与超时/未解锁状态。
type SearchSourceStatusDTO struct {
	DriveID  string `json:"drive_id"`
	Drive    string `json:"drive_name"`
	Source   string `json:"source"`
	Degraded bool   `json:"degraded"`
	Skipped  bool   `json:"skipped"`
	Reason   string `json:"reason,omitempty"`
}

// SearchResponseDTO 汇总跨盘聚合搜索命中项与各网盘并发源状态。
type SearchResponseDTO struct {
	Query   string                  `json:"query"`
	Scope   string                  `json:"scope"` // dir | drive | all
	Hits    []SearchHitDTO          `json:"hits"`
	Sources []SearchSourceStatusDTO `json:"sources"`
}

// OpLogListDTO 返回持久化 op_log 分页列表。
type OpLogListDTO struct {
	Items []store.OpLog `json:"items"`
	Total int           `json:"total"`
}

type driveDisplayMeta struct {
	DriveID     string
	DriveName   string
	VFSPath     string
	AccountID   string
	VaultLocked bool
}

func (s *Server) buildDriveSearchMeta(ctx context.Context) (byMount map[string]driveDisplayMeta, byAcc map[string]driveDisplayMeta, configuredVaultWhole []driveDisplayMeta, configuredScopedVault []struct {
	MountPath   string
	ScopePrefix string
}) {
	byMount = make(map[string]driveDisplayMeta)
	byAcc = make(map[string]driveDisplayMeta)
	if s.cfg.Store == nil {
		return
	}

	accs, _ := s.cfg.Store.ListAccounts(ctx)
	mounts, _ := s.cfg.Store.ListMounts(ctx)
	mountByAcc := make(map[string]store.Mount, len(mounts))
	for _, m := range mounts {
		if _, ok := mountByAcc[m.AccountID]; !ok {
			mountByAcc[m.AccountID] = m
		}
	}

	vaultLocked := s.isVaultLocked()
	for _, acc := range accs {
		name := strings.TrimSpace(acc.Label)
		if name == "" {
			name = friendlyDriverTitle(acc.Driver)
		}
		m, hasMount := mountByAcc[acc.ID]
		meta := driveDisplayMeta{
			DriveID:   acc.ID,
			DriveName: name,
			AccountID: acc.ID,
			VFSPath:   m.VFSPath,
		}
		if hasMount {
			env, _ := s.loadCryptMountEnvelope(ctx, m.ID)
			if env.Enabled {
				if env.ScopePrefix == "" {
					meta.VaultLocked = vaultLocked
					if vaultLocked {
						configuredVaultWhole = append(configuredVaultWhole, meta)
					}
				} else {
					configuredScopedVault = append(configuredScopedVault, struct {
						MountPath   string
						ScopePrefix string
					}{MountPath: m.VFSPath, ScopePrefix: env.ScopePrefix})
				}
			}
			byMount[m.VFSPath] = meta
		}
		byAcc[acc.ID] = meta
	}

	tempShares, _ := s.loadAndSweepTempShareMounts(ctx)
	for _, ts := range tempShares {
		title := strings.TrimSpace(ts.Title)
		if title == "" {
			title = friendlyDriverTitle(ts.Provider) + " 临时分享"
		}
		byMount[ts.VFSPath] = driveDisplayMeta{
			DriveID:   ts.ID,
			DriveName: title,
			VFSPath:   ts.VFSPath,
			AccountID: ts.ID,
		}
	}
	return
}

func (s *Server) ensureAllConfiguredDrivesBoundForSearch(ctx context.Context, warmRootCache bool) []SearchSourceStatusDTO {
	if s.cfg.Store == nil || s.cfg.VFS == nil {
		return nil
	}

	activeMounts := s.cfg.VFS.ListMounts()
	activeByAcc := make(map[string]bool, len(activeMounts))
	activeByPath := make(map[string]bool, len(activeMounts))
	for _, b := range activeMounts {
		if strings.TrimSpace(b.Mount.AccountID) != "" {
			activeByAcc[b.Mount.AccountID] = true
		}
		if strings.TrimSpace(b.Mount.VFSPath) != "" {
			activeByPath[b.Mount.VFSPath] = true
		}
	}

	accs, _ := s.cfg.Store.ListAccounts(ctx)
	mounts, _ := s.cfg.Store.ListMounts(ctx)
	mountByAcc := make(map[string]store.Mount, len(mounts))
	for _, m := range mounts {
		if _, ok := mountByAcc[m.AccountID]; !ok {
			mountByAcc[m.AccountID] = m
		}
	}

	type bindCandidate struct {
		driveID   string
		driveName string
	}

	vaultLocked := s.isVaultLocked()
	candidates := make([]bindCandidate, 0, len(accs))
	extraSources := make([]SearchSourceStatusDTO, 0)

	for _, acc := range accs {
		name := strings.TrimSpace(acc.Label)
		if name == "" {
			name = friendlyDriverTitle(acc.Driver)
		}
		m, hasMount := mountByAcc[acc.ID]
		if activeByAcc[acc.ID] || (hasMount && activeByPath[m.VFSPath]) {
			continue
		}
		if hasMount {
			env, _ := s.loadCryptMountEnvelope(ctx, m.ID)
			if env.Enabled && env.ScopePrefix == "" && vaultLocked {
				continue
			}
		}
		switch strings.ToLower(strings.TrimSpace(acc.Status)) {
		case "disabled":
			extraSources = append(extraSources, SearchSourceStatusDTO{
				DriveID: acc.ID,
				Drive:   name,
				Source:  vfs.SearchSourceIndex,
				Skipped: true,
				Reason:  "account_disabled",
			})
			continue
		case "need_relogin":
			extraSources = append(extraSources, SearchSourceStatusDTO{
				DriveID: acc.ID,
				Drive:   name,
				Source:  vfs.SearchSourceIndex,
				Skipped: true,
				Reason:  "need_relogin",
			})
			continue
		}
		if s.cfg.DriverMgr == nil {
			continue
		}
		candidates = append(candidates, bindCandidate{
			driveID:   acc.ID,
			driveName: name,
		})
	}

	if s.cfg.DriverMgr != nil {
		tempShares, _ := s.loadAndSweepTempShareMounts(ctx)
		for _, ts := range tempShares {
			if activeByPath[ts.VFSPath] {
				continue
			}
			title := strings.TrimSpace(ts.Title)
			if title == "" {
				title = friendlyDriverTitle(ts.Provider) + " 临时分享"
			}
			candidates = append(candidates, bindCandidate{
				driveID:   ts.ID,
				driveName: title,
			})
		}
	}

	if len(candidates) == 0 {
		return extraSources
	}

	sem := make(chan struct{}, 4)
	var wg sync.WaitGroup
	var mu sync.Mutex

	for _, cand := range candidates {
		wg.Add(1)
		go func(c bindCandidate) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				return
			}

			bindCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
			binding, _, _, bErr := s.ensureDriveVFSBinding(bindCtx, c.driveID)
			if bErr != nil {
				cancel()
				mu.Lock()
				extraSources = append(extraSources, SearchSourceStatusDTO{
					DriveID:  c.driveID,
					Drive:    c.driveName,
					Source:   vfs.SearchSourceIndex,
					Degraded: true,
					Skipped:  true,
					Reason:   bErr.Error(),
				})
				mu.Unlock()
				return
			}

			if warmRootCache && binding.Driver != nil && !s.cfg.VFS.IsEncryptedPath(binding.Mount.VFSPath) {
				rawDrv := vfs.UnwrapDriver(binding.Driver)
				if _, hasNative := rawDrv.(driver.Searcher); !hasNative {
					cnt, cErr := s.cfg.Store.CountFileIndexByAccount(bindCtx, binding.Mount.AccountID)
					if cErr != nil || cnt == 0 {
						warmCtx, wCancel := context.WithTimeout(bindCtx, 2*time.Second)
						_, _ = s.cfg.VFS.List(warmCtx, binding.Mount.VFSPath)
						wCancel()
					}
				}
			}
			cancel()
		}(cand)
	}
	wg.Wait()
	return extraSources
}

func (s *Server) handleCrossDriveSearch(w http.ResponseWriter, r *http.Request) {
	if s.cfg.VFS == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "虚拟文件系统尚未初始化")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()

	q := r.URL.Query()
	keyword := strings.TrimSpace(q.Get("q"))
	if keyword == "" {
		keyword = strings.TrimSpace(q.Get("keyword"))
	}
	scope := strings.ToLower(strings.TrimSpace(q.Get("scope")))
	if scope == "" {
		scope = vfs.SearchScopeAll
	}
	if scope != vfs.SearchScopeDir && scope != vfs.SearchScopeDrive && scope != vfs.SearchScopeAll {
		writeJSONError(w, http.StatusBadRequest, "scope 仅支持 dir / drive / all")
		return
	}

	rawPath := q.Get("path")
	if rawPath == "" {
		rawPath = q.Get("current_path")
	}
	rawVFSPath := q.Get("vfs_path")
	if hasDotDotSegment(rawPath) || hasDotDotSegment(rawVFSPath) {
		writeJSONError(w, http.StatusBadRequest, "禁止搜索路径越界访问 (..)")
		return
	}

	limit := 100
	if lStr := strings.TrimSpace(q.Get("limit")); lStr != "" {
		if n, err := strconv.Atoi(lStr); err == nil && n > 0 {
			limit = n
		}
	}

	rawCategory := strings.TrimSpace(q.Get("category"))
	category, okCat := vfs.NormalizeSearchCategory(rawCategory)
	if !okCat {
		writeJSONError(w, http.StatusBadRequest, "category 仅支持 folder / video / audio / image / doc / archive / other")
		return
	}
	rawSortBy := strings.TrimSpace(q.Get("sort_by"))
	sortBy, okSort := vfs.NormalizeSearchSortBy(rawSortBy)
	if !okSort {
		writeJSONError(w, http.StatusBadRequest, "sort_by 仅支持 mtime / size / name")
		return
	}

	parseNonNegInt64 := func(key string) (int64, bool) {
		rawVal := strings.TrimSpace(q.Get(key))
		if rawVal == "" {
			return 0, true
		}
		v, pErr := strconv.ParseInt(rawVal, 10, 64)
		if pErr != nil || v < 0 {
			return 0, false
		}
		return v, true
	}
	minSize, okMin := parseNonNegInt64("min_size")
	maxSize, okMax := parseNonNegInt64("max_size")
	modAfter, okAfter := parseNonNegInt64("modified_after")
	modBefore, okBefore := parseNonNegInt64("modified_before")
	if !okMin || !okMax || !okAfter || !okBefore {
		writeJSONError(w, http.StatusBadRequest, "体积与时间筛选参数必须为非负整数")
		return
	}
	if maxSize > 0 && minSize > 0 && maxSize < minSize {
		writeJSONError(w, http.StatusBadRequest, "max_size 不能小于 min_size")
		return
	}

	hasFilters := category != "" || minSize > 0 || maxSize > 0 || modAfter > 0 || modBefore > 0
	if keyword == "" && !hasFilters {
		writeJSON(w, http.StatusOK, SearchResponseDTO{
			Query:   "",
			Scope:   scope,
			Hits:    []SearchHitDTO{},
			Sources: []SearchSourceStatusDTO{},
		})
		return
	}

	var extraSources []SearchSourceStatusDTO
	if scope == vfs.SearchScopeAll {
		extraSources = s.ensureAllConfiguredDrivesBoundForSearch(ctx, true)
	}

	byMount, byAcc, lockedWholeVaults, _ := s.buildDriveSearchMeta(ctx)

	currentVFSPath := "/"
	driveID := strings.TrimSpace(q.Get("drive_id"))
	if rawVFSPath != "" {
		currentVFSPath = normalizeBrowserVFSPath(rawVFSPath)
	} else if scope != vfs.SearchScopeAll && driveID != "" {
		relPath := normalizeBrowserVFSPath(rawPath)
		binding, _, _, bErr := s.ensureDriveVFSBinding(ctx, driveID)
		if bErr != nil {
			// 若目标网盘已配置私密保险箱但当前处于未解锁态，返回受保护跳过状态而非报内部错误。
			if accMeta, ok := byAcc[driveID]; ok && accMeta.VaultLocked {
				writeJSON(w, http.StatusOK, SearchResponseDTO{
					Query: keyword,
					Scope: scope,
					Hits:  []SearchHitDTO{},
					Sources: []SearchSourceStatusDTO{{
						DriveID: accMeta.DriveID,
						Drive:   accMeta.DriveName,
						Source:  vfs.SearchSourceIndex,
						Skipped: true,
						Reason:  "vault_locked",
					}},
				})
				return
			}
			writeAPIStatusError(w, bErr)
			return
		}
		if scope == vfs.SearchScopeDrive {
			currentVFSPath = binding.Mount.VFSPath
		} else {
			currentVFSPath = joinDriveVFSPath(binding.Mount.VFSPath, relPath)
		}
	} else if rawPath != "" {
		currentVFSPath = normalizeBrowserVFSPath(rawPath)
	}

	// 全局搜索时清理 Vault/加密目录在 file_index_fts 中任何可能的历史遗留。
	if s.cfg.Store != nil {
		_, _ = s.cfg.VFS.PurgeEncryptedIndex(ctx, s.cfg.Store)
	}

	vfsResp, err := s.cfg.VFS.Search(ctx, s.cfg.Store, vfs.SearchRequest{
		Query:          keyword,
		Scope:          scope,
		CurrentPath:    currentVFSPath,
		Category:       category,
		MinSize:        minSize,
		MaxSize:        maxSize,
		ModifiedAfter:  modAfter,
		ModifiedBefore: modBefore,
		SortBy:         sortBy,
		Limit:          limit,
	})
	if err != nil {
		writeJSONError(w, errs.HTTPStatus(err), err.Error())
		return
	}

	resolveMeta := func(mountPath, accID, drv string) (string, string) {
		if m, ok := byMount[mountPath]; ok {
			return m.DriveID, m.DriveName
		}
		if m, ok := byAcc[accID]; ok {
			return m.DriveID, m.DriveName
		}
		id := accID
		if id == "" {
			id = strings.TrimPrefix(mountPath, "/")
		}
		name := friendlyDriverTitle(drv)
		if name == "" {
			name = strings.TrimPrefix(mountPath, "/")
		}
		return id, name
	}

	hits := make([]SearchHitDTO, 0, len(vfsResp.Hits))
	for _, h := range vfsResp.Hits {
		dID, dName := resolveMeta(h.MountPath, h.AccountID, h.Driver)
		relPath := driveRelPathFromVFS(h.MountPath, h.VFSPath)
		hits = append(hits, SearchHitDTO{
			DriveID:  dID,
			Drive:    dName,
			Name:     h.Name,
			Path:     relPath,
			Size:     h.Size,
			ModTime:  h.ModTime,
			IsDir:    h.IsDir,
			Category: inferMediaCategory(h.Name, h.IsDir),
			Source:   h.Source,
		})
	}

	sources := make([]SearchSourceStatusDTO, 0, len(vfsResp.Sources)+len(extraSources)+len(lockedWholeVaults))
	seenDrive := make(map[string]bool, len(vfsResp.Sources))
	for _, st := range vfsResp.Sources {
		dID, dName := resolveMeta(st.MountPath, st.AccountID, st.Driver)
		seenDrive[dID] = true
		sources = append(sources, SearchSourceStatusDTO{
			DriveID:  dID,
			Drive:    dName,
			Source:   st.Source,
			Degraded: st.Degraded,
			Skipped:  st.Skipped,
			Reason:   st.Reason,
		})
	}
	if scope == vfs.SearchScopeAll {
		for _, es := range extraSources {
			if seenDrive[es.DriveID] {
				continue
			}
			seenDrive[es.DriveID] = true
			sources = append(sources, es)
		}
		for _, lv := range lockedWholeVaults {
			if seenDrive[lv.DriveID] {
				continue
			}
			seenDrive[lv.DriveID] = true
			sources = append(sources, SearchSourceStatusDTO{
				DriveID: lv.DriveID,
				Drive:   lv.DriveName,
				Source:  vfs.SearchSourceIndex,
				Skipped: true,
				Reason:  "vault_locked",
			})
		}
	}

	writeJSON(w, http.StatusOK, SearchResponseDTO{
		Query:   vfsResp.Query,
		Scope:   vfsResp.Scope,
		Hits:    hits,
		Sources: sources,
	})
}

func (s *Server) handleSearchReindex(w http.ResponseWriter, r *http.Request) {
	if s.cfg.VFS == nil || s.cfg.Store == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "搜索索引服务尚未初始化")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()

	var req struct {
		DriveID  string `json:"drive_id"`
		Path     string `json:"path"`
		VFSPath  string `json:"vfs_path"`
		MaxDepth int    `json:"max_depth"`
	}
	if r.Body != nil {
		decErr := json.NewDecoder(io.LimitReader(r.Body, 8*1024)).Decode(&req)
		if decErr != nil && !errors.Is(decErr, io.EOF) {
			writeJSONError(w, http.StatusBadRequest, "重建索引参数格式非法")
			return
		}
	}
	if hasDotDotSegment(req.Path) || hasDotDotSegment(req.VFSPath) {
		writeJSONError(w, http.StatusBadRequest, "禁止路径越界访问 (..)")
		return
	}

	isGlobalReindex := strings.TrimSpace(req.VFSPath) == "" &&
		strings.TrimSpace(req.DriveID) == "" &&
		(strings.TrimSpace(req.Path) == "" || normalizeBrowserVFSPath(req.Path) == "/")
	if isGlobalReindex {
		_ = s.ensureAllConfiguredDrivesBoundForSearch(ctx, false)
	}

	_, byAcc, lockedWholeVaults, lockedScopedVaults := s.buildDriveSearchMeta(ctx)

	targetVFS := "/"
	if strings.TrimSpace(req.VFSPath) != "" {
		targetVFS = normalizeBrowserVFSPath(req.VFSPath)
	} else if did := strings.TrimSpace(req.DriveID); did != "" {
		if accMeta, ok := byAcc[did]; ok && accMeta.VaultLocked {
			_, _ = s.cfg.Store.DeleteAccountFileIndex(ctx, accMeta.AccountID)
			writeJSONError(w, http.StatusForbidden, "私密保险箱加密网盘禁止建立明文搜索索引")
			return
		}
		binding, _, _, bErr := s.ensureDriveVFSBinding(ctx, did)
		if bErr != nil {
			writeAPIStatusError(w, bErr)
			return
		}
		relPath := normalizeBrowserVFSPath(req.Path)
		targetVFS = joinDriveVFSPath(binding.Mount.VFSPath, relPath)
	} else if strings.TrimSpace(req.Path) != "" {
		targetVFS = normalizeBrowserVFSPath(req.Path)
	}

	// 即便当前处于 Vault 锁定态，也要按 DB Crypt 配置二次拦截并彻底擦除残留索引。
	if targetVFS != "/" {
		for _, lv := range lockedWholeVaults {
			if lv.VFSPath != "" && (targetVFS == lv.VFSPath || strings.HasPrefix(targetVFS, lv.VFSPath+"/")) {
				_, _ = s.cfg.Store.DeleteAccountFileIndex(ctx, lv.AccountID)
				writeJSONError(w, http.StatusForbidden, "私密保险箱加密网盘禁止建立明文搜索索引")
				return
			}
		}
		for _, sv := range lockedScopedVaults {
			vaultPrefix := joinDriveVFSPath(sv.MountPath, sv.ScopePrefix)
			if targetVFS == vaultPrefix || strings.HasPrefix(targetVFS, vaultPrefix+"/") {
				_, _ = s.cfg.Store.DeleteFileIndexByPrefix(ctx, vaultPrefix)
				writeJSONError(w, http.StatusForbidden, "私密保险箱加密目录禁止建立明文搜索索引")
				return
			}
		}
	}

	res, err := s.cfg.VFS.Reindex(ctx, s.cfg.Store, targetVFS, req.MaxDepth)
	// 同时清理数据库中标记为 Vault 加密的锁定挂载残留，确保 Vault 锁定时亦维持 0 条密文/密区索引。
	for _, lv := range lockedWholeVaults {
		if n, dErr := s.cfg.Store.DeleteAccountFileIndex(ctx, lv.AccountID); dErr == nil {
			res.PurgedRows += n
		}
		res.SkippedVaults++
	}
	for _, sv := range lockedScopedVaults {
		vaultPrefix := joinDriveVFSPath(sv.MountPath, sv.ScopePrefix)
		if n, dErr := s.cfg.Store.DeleteFileIndexByPrefix(ctx, vaultPrefix); dErr == nil {
			res.PurgedRows += n
		}
	}
	if err != nil {
		writeJSONError(w, errs.HTTPStatus(err), err.Error())
		return
	}
	s.recordReindexCompletion(ctx, targetVFS)

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":             true,
		"path":           targetVFS,
		"indexed_count":  res.IndexedCount,
		"skipped_vaults": res.SkippedVaults,
		"purged_rows":    res.PurgedRows,
	})
}

func (s *Server) handleListOpLogs(w http.ResponseWriter, r *http.Request) {
	if s.cfg.Store == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "存储服务未初始化")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()

	q := r.URL.Query()
	filter := store.OpLogFilter{
		BatchID: strings.TrimSpace(q.Get("batch_id")),
		Status:  strings.TrimSpace(q.Get("status")),
		OpType:  strings.TrimSpace(q.Get("op_type")),
	}
	if limitStr := strings.TrimSpace(q.Get("limit")); limitStr != "" {
		if n, err := strconv.Atoi(limitStr); err == nil && n > 0 {
			filter.Limit = n
		}
	}
	if offsetStr := strings.TrimSpace(q.Get("offset")); offsetStr != "" {
		if n, err := strconv.Atoi(offsetStr); err == nil && n >= 0 {
			filter.Offset = n
		}
	}

	items, total, err := s.cfg.Store.ListOpLogs(ctx, filter)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if items == nil {
		items = []store.OpLog{}
	}
	writeJSON(w, http.StatusOK, OpLogListDTO{
		Items: items,
		Total: total,
	})
}

func (s *Server) handleRetryOpLog(w http.ResponseWriter, r *http.Request, idStr string) {
	if s.cfg.Store == nil || s.cfg.VFS == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "服务尚未初始化")
		return
	}
	id, err := strconv.ParseInt(strings.TrimSpace(idStr), 10, 64)
	if err != nil || id <= 0 {
		writeJSONError(w, http.StatusBadRequest, "操作日志 ID 非法")
		return
	}

	metaCtx, cancel := context.WithTimeout(r.Context(), vfsMetaOpTimeout)
	defer cancel()

	entry, err := s.cfg.Store.GetOpLog(metaCtx, id)
	if err != nil {
		writeJSONError(w, errs.HTTPStatus(err), err.Error())
		return
	}
	if entry.Status != store.OpLogStatusFailed {
		writeJSONError(w, http.StatusBadRequest, "仅支持对失败（failed）状态的操作日志执行重试")
		return
	}
	if entry.OpType == "backup" {
		writeJSONError(w, http.StatusBadRequest, "备份失败条目请前往「备份中心」重新触发备份任务")
		return
	}
	if hasDotDotSegment(entry.SrcPath) || hasDotDotSegment(entry.DstPath) {
		writeJSONError(w, http.StatusBadRequest, "日志记录包含越界路径，拒绝执行重试")
		return
	}

	cleanSrc := normalizeBrowserVFSPath(entry.SrcPath)
	cleanDst := ""
	if strings.TrimSpace(entry.DstPath) != "" {
		cleanDst = normalizeBrowserVFSPath(entry.DstPath)
	}

	var retryErr error
	switch entry.OpType {
	case "mkdir":
		target := cleanDst
		if target == "" {
			target = cleanSrc
		}
		if target == "" || target == "/" {
			retryErr = errors.New("目标目录路径无效")
		} else {
			retryErr = s.cfg.VFS.MakeDir(metaCtx, target)
		}
	case "rename", "move":
		if cleanSrc == "/" || cleanDst == "" || cleanDst == "/" {
			retryErr = errors.New("源路径或目标路径无效")
		} else {
			dstDir := stdpath.Dir(cleanDst)
			if dstBind, _, rErr := s.cfg.VFS.Resolve(dstDir); rErr != nil {
				retryErr = rErr
			} else if dstBind.Mount.ReadOnly {
				retryErr = errs.WrapWithDetail(errs.ErrPermission, "vfs", entry.OpType, "read_only_mount", "目标挂载点为只读模式", nil)
			} else {
				retryErr = s.cfg.VFS.MoveOrRename(metaCtx, cleanSrc, cleanDst)
			}
		}
	case "copy":
		if cleanSrc == "/" || cleanDst == "" || cleanDst == "/" {
			retryErr = errors.New("复制源路径或目标路径无效")
		} else {
			_, retryErr = s.executeVFSCopyStream(r.Context(), metaCtx, cleanSrc, cleanDst)
		}
	case "delete":
		if !s.isVFSDeleteAllowed(metaCtx) {
			retryErr = errs.WrapWithDetail(errs.ErrPermission, "vfs", "delete", "delete_disabled", "云端删除功能处于关闭状态，请先到设置开启后重试", nil)
		} else if cleanSrc == "" || cleanSrc == "/" {
			retryErr = errors.New("删除路径无效")
		} else if b, _, rErr := s.cfg.VFS.Resolve(cleanSrc); rErr != nil {
			retryErr = rErr
		} else if b.Mount.ReadOnly {
			retryErr = errs.WrapWithDetail(errs.ErrPermission, "vfs", "delete", "read_only_mount", "目标挂载点为只读模式", nil)
		} else {
			retryErr = s.cfg.VFS.Remove(metaCtx, cleanSrc)
		}
	default:
		writeJSONError(w, http.StatusBadRequest, "不支持的操作类型重试: "+entry.OpType)
		return
	}

	nextStatus := store.OpLogStatusOK
	nextErrMsg := ""
	if retryErr != nil {
		nextStatus = store.OpLogStatusFailed
		nextErrMsg = retryErr.Error()
	}

	updateCtx, uCancel := context.WithTimeout(context.WithoutCancel(r.Context()), 2*time.Second)
	defer uCancel()
	updated, upErr := s.cfg.Store.UpdateOpLogStatus(updateCtx, entry.ID, nextStatus, nextErrMsg, time.Now().Unix())
	if upErr != nil {
		writeJSONError(w, http.StatusInternalServerError, upErr.Error())
		return
	}
	s.RecordAuditEvent("", "vfs", "op_log_retry_"+entry.OpType, cleanSrc, 0, retryErr, "op_log_id="+strconv.FormatInt(entry.ID, 10))

	if retryErr != nil {
		writeJSON(w, errs.HTTPStatus(retryErr), map[string]any{
			"ok":    false,
			"error": retryErr.Error(),
			"item":  updated,
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":   true,
		"item": updated,
	})
}
