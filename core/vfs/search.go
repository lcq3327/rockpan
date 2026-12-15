package vfs

import (
	"context"
	stdpath "path"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/store"
)

const (
	SearchScopeDir   = "dir"
	SearchScopeDrive = "drive"
	SearchScopeAll   = "all"

	SearchSourceNative = "native"
	SearchSourceIndex  = "index"
	SearchSourceCache  = "cache"

	defaultSearchTimeout   = 6 * time.Second
	defaultSearchLimit     = 100
	maxSearchLimit         = 300
	defaultReindexMaxDepth = 6
	maxReindexMaxDepth     = 16
	maxReindexEntries      = 10000
)

// SearchRequest 描述 VFS 跨盘聚合搜索的请求参数。
type SearchRequest struct {
	Query         string
	Scope         string // dir | drive | all
	CurrentPath   string
	Limit         int
	PerMountDelay time.Duration
}

// SearchHit 表示聚合搜索返回的单条跨盘匹配结果。
type SearchHit struct {
	MountPath string
	AccountID string
	Driver    string
	Name      string
	VFSPath   string
	Size      int64
	ModTime   int64
	IsDir     bool
	Source    string // native | index | cache
}

// SearchSourceStatus 记录单个挂载盘在本次搜索中的执行来源与降级/隔离状态。
type SearchSourceStatus struct {
	MountPath string
	AccountID string
	Driver    string
	Source    string
	Degraded  bool
	Skipped   bool
	Reason    string
}

// SearchResponse 汇总跨盘聚合搜索的结果集与各盘状态。
type SearchResponse struct {
	Query   string
	Scope   string
	Hits    []SearchHit
	Sources []SearchSourceStatus
}

// ReindexResult 汇总一次索引重建写入与私密保险箱隔离清理结果。
type ReindexResult struct {
	IndexedCount  int
	SkippedVaults int
	PurgedRows    int64
}

// PurgeEncryptedIndex 主动清理所有已加密私密保险箱（整盘或局部作用域）在 file_index_fts 中的残留明文索引。
func (v *VFS) PurgeEncryptedIndex(ctx context.Context, st *store.Store) (int64, error) {
	if v == nil || st == nil {
		return 0, nil
	}
	var purged int64
	for _, b := range v.ListMounts() {
		cd, ok := b.Driver.(*CryptDriver)
		if !ok || cd == nil {
			continue
		}
		vaultPrefix, wholeMount := mountVaultVFSPrefix(b, cd)
		if wholeMount {
			n, err := st.DeleteAccountFileIndex(ctx, b.Mount.AccountID)
			if err != nil {
				return purged, err
			}
			purged += n
		}
		if vaultPrefix != "" {
			n, err := st.DeleteFileIndexByPrefix(ctx, vaultPrefix)
			if err != nil {
				return purged, err
			}
			purged += n
		}
	}
	return purged, nil
}

// Reindex 为指定挂载目录或全部分区重建本地明文全文索引，严格拦截并清除任何私密保险箱加密路径（D-020）。
func (v *VFS) Reindex(ctx context.Context, st *store.Store, rootVFSPath string, maxDepth int) (ReindexResult, error) {
	if v == nil {
		return ReindexResult{}, errs.WrapWithDetail(errs.ErrNotSupported, "vfs", "reindex", "nil_vfs", "VFS 未初始化", nil)
	}
	if st == nil {
		return ReindexResult{}, errs.WrapWithDetail(errs.ErrNotSupported, "vfs", "reindex", "nil_store", "本地数据库未初始化", nil)
	}
	if maxDepth <= 0 {
		maxDepth = defaultReindexMaxDepth
	} else if maxDepth > maxReindexMaxDepth {
		maxDepth = maxReindexMaxDepth
	}

	var res ReindexResult
	purged, err := v.PurgeEncryptedIndex(ctx, st)
	if err != nil {
		return res, err
	}
	res.PurgedRows += purged

	cleanRoot := cleanVFSPath(rootVFSPath)
	if cleanRoot != "/" {
		if v.isPathBlockedForIndex(cleanRoot) {
			n, _ := st.DeleteFileIndexByPrefix(ctx, cleanRoot)
			res.PurgedRows += n
			res.SkippedVaults++
			return res, errs.WrapWithDetail(errs.ErrPermission, "vfs", "reindex", "encrypted_vault_forbidden", "私密保险箱加密路径禁止建立明文索引", nil)
		}
		b, _, rErr := v.Resolve(cleanRoot)
		if rErr != nil {
			return res, rErr
		}
		cnt, skipped, wErr := v.reindexMountPrefix(ctx, st, b, cleanRoot, maxDepth)
		res.IndexedCount += cnt
		res.SkippedVaults += skipped
		return res, wErr
	}

	mounts := v.ListMounts()
	for _, b := range mounts {
		if v.isMountWholeEncrypted(b) {
			res.SkippedVaults++
			continue
		}
		cnt, skipped, wErr := v.reindexMountPrefix(ctx, st, b, b.Mount.VFSPath, maxDepth)
		if wErr != nil {
			return res, wErr
		}
		res.IndexedCount += cnt
		res.SkippedVaults += skipped
	}
	return res, nil
}

func (v *VFS) reindexMountPrefix(ctx context.Context, st *store.Store, b MountBinding, startVFS string, maxDepth int) (int, int, error) {
	type walkItem struct {
		vfsPath string
		depth   int
	}
	queue := []walkItem{{vfsPath: startVFS, depth: 0}}
	visited := make(map[string]struct{})
	entries := make([]store.FileIndexEntry, 0, 64)
	skippedVaults := 0

	for len(queue) > 0 {
		if err := ctx.Err(); err != nil {
			return 0, skippedVaults, err
		}
		cur := queue[0]
		queue = queue[1:]

		if _, seen := visited[cur.vfsPath]; seen {
			continue
		}
		visited[cur.vfsPath] = struct{}{}

		if v.isPathBlockedForIndex(cur.vfsPath) {
			skippedVaults++
			continue
		}

		items, err := v.List(ctx, cur.vfsPath)
		if err != nil {
			return 0, skippedVaults, err
		}
		for _, item := range items {
			childPath := cleanVFSPath(stdpath.Join(cur.vfsPath, item.Name))
			if v.isPathBlockedForIndex(childPath) || hasCryptArtifactName(item.Name) {
				skippedVaults++
				continue
			}
			var modUnix int64
			if !item.ModTime.IsZero() {
				modUnix = item.ModTime.Unix()
			}
			entries = append(entries, store.FileIndexEntry{
				AccountID: b.Mount.AccountID,
				VFSPath:   childPath,
				Name:      item.Name,
				Size:      item.Size,
				MTime:     modUnix,
			})
			if len(entries) >= maxReindexEntries {
				break
			}
			if item.IsDir && cur.depth+1 < maxDepth {
				queue = append(queue, walkItem{vfsPath: childPath, depth: cur.depth + 1})
			}
		}
		if len(entries) >= maxReindexEntries {
			break
		}
	}

	// 二次硬校验，确保写入 file_index_fts 前 0 条加密路径或密文残留名混入。
	safeEntries := make([]store.FileIndexEntry, 0, len(entries))
	for _, e := range entries {
		if v.isPathBlockedForIndex(e.VFSPath) || hasCryptArtifactName(e.Name) {
			skippedVaults++
			continue
		}
		safeEntries = append(safeEntries, e)
	}

	if err := st.ReplaceFileIndexPrefix(ctx, b.Mount.AccountID, startVFS, safeEntries); err != nil {
		return 0, skippedVaults, err
	}
	return len(safeEntries), skippedVaults, nil
}

// Search 按作用域（dir/drive/all）并发调度原生驱动检索及本地 FTS5/缓存降级，孤立失败盘而不阻塞全局返回。
func (v *VFS) Search(ctx context.Context, st *store.Store, req SearchRequest) (SearchResponse, error) {
	scope := normalizeSearchScope(req.Scope)
	query := strings.TrimSpace(req.Query)
	resp := SearchResponse{
		Query: query,
		Scope: scope,
	}
	if v == nil || query == "" {
		return resp, nil
	}

	limit := req.Limit
	if limit <= 0 {
		limit = defaultSearchLimit
	} else if limit > maxSearchLimit {
		limit = maxSearchLimit
	}

	perMountDelay := req.PerMountDelay
	if perMountDelay <= 0 {
		perMountDelay = defaultSearchTimeout
	}

	type mountTarget struct {
		binding     MountBinding
		scopeVFS    string
		cloudRoot   string
		allowEpheme bool // dir 作用域直接定位至已解锁私密目录时，仅做内存只读过滤，严禁落库
	}

	var targets []mountTarget
	cleanCur := cleanVFSPath(req.CurrentPath)

	switch scope {
	case SearchScopeDir:
		if cleanCur == "/" {
			// 在虚拟根目录按当前目录搜索：仅匹配已挂载网盘根目录名称
			tokens := splitTokensLower(query)
			for _, b := range v.ListMounts() {
				name := strings.TrimPrefix(b.Mount.VFSPath, "/")
				if matchAllTokens(name, tokens) {
					resp.Hits = append(resp.Hits, SearchHit{
						MountPath: b.Mount.VFSPath,
						AccountID: b.Mount.AccountID,
						Driver:    b.Driver.DriverName(),
						Name:      name,
						VFSPath:   b.Mount.VFSPath,
						IsDir:     true,
						Source:    SearchSourceCache,
					})
				}
				resp.Sources = append(resp.Sources, SearchSourceStatus{
					MountPath: b.Mount.VFSPath,
					AccountID: b.Mount.AccountID,
					Driver:    b.Driver.DriverName(),
					Source:    SearchSourceCache,
				})
			}
			return resp, nil
		}
		b, cloudRoot, err := v.Resolve(cleanCur)
		if err != nil {
			return resp, err
		}
		targets = append(targets, mountTarget{
			binding:     b,
			scopeVFS:    cleanCur,
			cloudRoot:   cloudRoot,
			allowEpheme: v.IsEncryptedPath(cleanCur),
		})
	case SearchScopeDrive:
		if cleanCur == "/" {
			return resp, errs.WrapWithDetail(errs.ErrNotFound, "vfs", "search", "missing_drive_path", "当前位于根目录，请先选择一个网盘或切换全部网盘搜索", nil)
		}
		b, _, err := v.Resolve(cleanCur)
		if err != nil {
			return resp, err
		}
		_, cloudRoot, err := v.Resolve(b.Mount.VFSPath)
		if err != nil {
			cloudRoot = "/"
		}
		targets = append(targets, mountTarget{
			binding:   b,
			scopeVFS:  b.Mount.VFSPath,
			cloudRoot: cloudRoot,
		})
	case SearchScopeAll:
		for _, b := range v.ListMounts() {
			_, cloudRoot, err := v.Resolve(b.Mount.VFSPath)
			if err != nil {
				cloudRoot = "/"
			}
			targets = append(targets, mountTarget{
				binding:   b,
				scopeVFS:  b.Mount.VFSPath,
				cloudRoot: cloudRoot,
			})
		}
	}

	if len(targets) == 0 {
		return resp, nil
	}

	type mountOutcome struct {
		hits   []SearchHit
		status SearchSourceStatus
	}

	outcomes := make([]mountOutcome, len(targets))
	var wg sync.WaitGroup

	for idx, tgt := range targets {
		wg.Add(1)
		go func(i int, target mountTarget) {
			defer wg.Done()
			mountCtx, cancel := context.WithTimeout(ctx, perMountDelay)
			defer cancel()

			hits, status := v.searchSingleMount(ctx, mountCtx, st, target.binding, target.scopeVFS, target.cloudRoot, query, limit, target.allowEpheme)
			outcomes[i] = mountOutcome{hits: hits, status: status}
		}(idx, tgt)
	}
	wg.Wait()

	for _, out := range outcomes {
		resp.Sources = append(resp.Sources, out.status)
		resp.Hits = append(resp.Hits, out.hits...)
	}

	sort.SliceStable(resp.Sources, func(i, j int) bool {
		return resp.Sources[i].MountPath < resp.Sources[j].MountPath
	})
	sort.SliceStable(resp.Hits, func(i, j int) bool {
		if resp.Hits[i].ModTime != resp.Hits[j].ModTime {
			return resp.Hits[i].ModTime > resp.Hits[j].ModTime
		}
		return resp.Hits[i].VFSPath < resp.Hits[j].VFSPath
	})
	if len(resp.Hits) > limit {
		resp.Hits = resp.Hits[:limit]
	}
	return resp, nil
}

func (v *VFS) searchSingleMount(
	parentCtx context.Context,
	mountCtx context.Context,
	st *store.Store,
	b MountBinding,
	scopeVFS string,
	cloudRoot string,
	query string,
	limit int,
	allowEphemeralVaultDir bool,
) ([]SearchHit, SearchSourceStatus) {
	status := SearchSourceStatus{
		MountPath: b.Mount.VFSPath,
		AccountID: b.Mount.AccountID,
		Driver:    b.Driver.DriverName(),
		Source:    SearchSourceIndex,
	}

	// 1. 隐私硬隔离判定：
	// - 当目标为整盘加密保险箱时，在 drive / all 作用域直接隔离跳过（绝不查库、不漏密文）；
	// - 仅当用户主动进入已解锁密区并在 dir 作用域过滤时，才允许仅在内存中列出当前目录匹配（0 落库）。
	if allowEphemeralVaultDir {
		entries, err := v.listCachedOrRemoteDir(mountCtx, scopeVFS)
		if err != nil {
			status.Source = SearchSourceCache
			status.Degraded = true
			status.Reason = err.Error()
			return nil, status
		}
		tokens := splitTokensLower(query)
		hits := make([]SearchHit, 0, len(entries))
		for _, e := range entries {
			if !matchAllTokens(e.Name, tokens) {
				continue
			}
			var modUnix int64
			if !e.ModTime.IsZero() {
				modUnix = e.ModTime.Unix()
			}
			hits = append(hits, SearchHit{
				MountPath: b.Mount.VFSPath,
				AccountID: b.Mount.AccountID,
				Driver:    b.Driver.DriverName(),
				Name:      e.Name,
				VFSPath:   e.Path,
				Size:      e.Size,
				ModTime:   modUnix,
				IsDir:     e.IsDir,
				Source:    SearchSourceCache,
			})
			if len(hits) >= limit {
				break
			}
		}
		status.Source = SearchSourceCache
		status.Reason = "encrypted_vault_ephemeral"
		return hits, status
	}

	if v.isMountWholeEncrypted(b) || v.IsEncryptedPath(scopeVFS) {
		status.Source = SearchSourceIndex
		status.Skipped = true
		status.Reason = "encrypted_vault"
		return nil, status
	}

	// 2. 尝试调用驱动原生 Searcher 接口（若为局部加密挂载，仅对其内部明文路径有效且对结果二次做密区过滤）。
	var nativeErr error
	if searcher := resolveNativeSearcher(b.Driver); searcher != nil {
		rawEntries, err := searcher.Search(mountCtx, cloudRoot, query, limit)
		if err == nil {
			hits := make([]SearchHit, 0, len(rawEntries))
			for _, e := range rawEntries {
				vfsPath, ok := cloudPathToVFSPath(b, cloudRoot, e.Path, e.Name)
				if !ok || !isUnderVFSPrefix(vfsPath, scopeVFS) {
					continue
				}
				if v.isPathBlockedForIndex(vfsPath) || hasCryptArtifactName(e.Name) {
					continue
				}
				var modUnix int64
				if !e.ModTime.IsZero() {
					modUnix = e.ModTime.Unix()
				}
				hits = append(hits, SearchHit{
					MountPath: b.Mount.VFSPath,
					AccountID: b.Mount.AccountID,
					Driver:    b.Driver.DriverName(),
					Name:      ToWindowsName(e.Name),
					VFSPath:   vfsPath,
					Size:      e.Size,
					ModTime:   modUnix,
					IsDir:     e.IsDir,
					Source:    SearchSourceNative,
				})
				if len(hits) >= limit {
					break
				}
			}
			status.Source = SearchSourceNative
			return hits, status
		}
		nativeErr = err
	}

	// 3. 降级检索本地 FTS5 索引表（file_index_fts），使用未受远端超时取消的 parentCtx 并对返回记录二次过滤确保密区 0 泄漏。
	if st != nil {
		localCtx, localCancel := context.WithTimeout(parentCtx, 2*time.Second)
		indexedCnt, cntErr := st.CountFileIndexByAccount(localCtx, b.Mount.AccountID)
		rows, sErr := st.SearchFileIndex(localCtx, store.FileIndexQuery{
			Keyword:   query,
			AccountID: b.Mount.AccountID,
			Prefix:    scopeVFS,
			Limit:     limit,
		})
		localCancel()
		if sErr == nil && (len(rows) > 0 || (cntErr == nil && indexedCnt > 0)) {
			hits := make([]SearchHit, 0, len(rows))
			for _, row := range rows {
				if v.isPathBlockedForIndex(row.VFSPath) || hasCryptArtifactName(row.Name) {
					continue
				}
				hits = append(hits, SearchHit{
					MountPath: b.Mount.VFSPath,
					AccountID: b.Mount.AccountID,
					Driver:    b.Driver.DriverName(),
					Name:      row.Name,
					VFSPath:   row.VFSPath,
					Size:      row.Size,
					ModTime:   row.MTime,
					IsDir:     row.Ext == "" && row.Size == 0,
					Source:    SearchSourceIndex,
				})
			}
			status.Source = SearchSourceIndex
			if nativeErr != nil {
				status.Degraded = true
				status.Reason = nativeErr.Error()
			}
			return hits, status
		}
	}

	// 4. 最终回退到内存目录缓存快照；若作用域为单目录且缓存为空，则枚举单层目录避免空手返回。
	tokens := splitTokensLower(query)
	cacheHits := v.searchMountDirCache(b, scopeVFS, tokens, limit)
	if len(cacheHits) == 0 && scopeVFS != b.Mount.VFSPath && nativeErr == nil {
		if listEntries, listErr := v.listCachedOrRemoteDir(mountCtx, scopeVFS); listErr == nil {
			for _, e := range listEntries {
				if v.isPathBlockedForIndex(e.Path) || hasCryptArtifactName(e.Name) || !matchAllTokens(e.Name, tokens) {
					continue
				}
				var modUnix int64
				if !e.ModTime.IsZero() {
					modUnix = e.ModTime.Unix()
				}
				cacheHits = append(cacheHits, SearchHit{
					MountPath: b.Mount.VFSPath,
					AccountID: b.Mount.AccountID,
					Driver:    b.Driver.DriverName(),
					Name:      e.Name,
					VFSPath:   e.Path,
					Size:      e.Size,
					ModTime:   modUnix,
					IsDir:     e.IsDir,
					Source:    SearchSourceCache,
				})
				if len(cacheHits) >= limit {
					break
				}
			}
		} else if nativeErr == nil {
			nativeErr = listErr
		}
	}

	status.Source = SearchSourceCache
	if nativeErr != nil {
		status.Degraded = true
		status.Reason = nativeErr.Error()
	} else {
		status.Degraded = true
		status.Reason = "no_native_search_or_index"
	}
	return cacheHits, status
}

func (v *VFS) listCachedOrRemoteDir(ctx context.Context, dirVFS string) ([]driver.Entry, error) {
	return v.List(ctx, dirVFS)
}

func (v *VFS) searchMountDirCache(b MountBinding, scopeVFS string, tokens []string, limit int) []SearchHit {
	if v == nil || v.cache == nil || len(tokens) == 0 {
		return nil
	}
	prefixKey := b.Mount.VFSPath + "::"
	now := v.cache.nowFn()

	type snapshotDir struct {
		cloudDir string
		entries  []driver.Entry
	}
	v.cache.mu.RLock()
	var dirs []snapshotDir
	for k, item := range v.cache.items {
		if !strings.HasPrefix(k, prefixKey) || !now.Before(item.expiresAt) {
			continue
		}
		cloudDir := strings.TrimPrefix(k, prefixKey)
		cp := make([]driver.Entry, len(item.entries))
		copy(cp, item.entries)
		dirs = append(dirs, snapshotDir{cloudDir: cloudDir, entries: cp})
	}
	v.cache.mu.RUnlock()

	var hits []SearchHit
	for _, d := range dirs {
		for _, e := range d.entries {
			if !matchAllTokens(e.Name, tokens) || hasCryptArtifactName(e.Name) {
				continue
			}
			vfsPath, ok := cloudPathToVFSPath(b, d.cloudDir, stdpath.Join(d.cloudDir, e.Name), e.Name)
			if !ok || !isUnderVFSPrefix(vfsPath, scopeVFS) || v.isPathBlockedForIndex(vfsPath) {
				continue
			}
			var modUnix int64
			if !e.ModTime.IsZero() {
				modUnix = e.ModTime.Unix()
			}
			hits = append(hits, SearchHit{
				MountPath: b.Mount.VFSPath,
				AccountID: b.Mount.AccountID,
				Driver:    b.Driver.DriverName(),
				Name:      ToWindowsName(e.Name),
				VFSPath:   vfsPath,
				Size:      e.Size,
				ModTime:   modUnix,
				IsDir:     e.IsDir,
				Source:    SearchSourceCache,
			})
			if len(hits) >= limit {
				return hits
			}
		}
	}
	return hits
}

func (v *VFS) isMountWholeEncrypted(b MountBinding) bool {
	cd, ok := b.Driver.(*CryptDriver)
	if !ok || cd == nil {
		return false
	}
	if cd.ScopePrefix() == "" {
		return true
	}
	_, cloudRoot, err := v.Resolve(b.Mount.VFSPath)
	if err != nil {
		return false
	}
	return cd.InScope(cloudRoot)
}

func (v *VFS) isPathBlockedForIndex(vfsPath string) bool {
	cleanP := cleanVFSPath(vfsPath)
	if v.IsEncryptedPath(cleanP) {
		return true
	}
	return hasCryptArtifactPath(cleanP)
}

func hasCryptArtifactPath(vfsPath string) bool {
	if strings.HasSuffix(strings.ToLower(vfsPath), cryptContentOnlySuffix) {
		return true
	}
	for _, seg := range strings.Split(strings.Trim(vfsPath, "/"), "/") {
		if hasCryptArtifactName(seg) {
			return true
		}
	}
	return false
}

func hasCryptArtifactName(name string) bool {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return false
	}
	return strings.HasPrefix(trimmed, cryptNamePrefix) || strings.HasSuffix(strings.ToLower(trimmed), cryptContentOnlySuffix)
}

func mountVaultVFSPrefix(b MountBinding, cd *CryptDriver) (string, bool) {
	if cd == nil {
		return "", false
	}
	scope := cd.ScopePrefix()
	if scope == "" {
		return b.Mount.VFSPath, true
	}
	rootPrefix := strings.TrimSpace(b.Mount.RootID)
	if rootPrefix == "" || rootPrefix == "/" {
		return cleanVFSPath(stdpath.Join(b.Mount.VFSPath, encodePathSegments(strings.TrimPrefix(scope, "/")))), false
	}
	cleanRoot := cleanVFSPath(rootPrefix)
	if scope == cleanRoot {
		return b.Mount.VFSPath, true
	}
	if strings.HasPrefix(scope, cleanRoot+"/") {
		rel := strings.TrimPrefix(scope, cleanRoot+"/")
		return cleanVFSPath(stdpath.Join(b.Mount.VFSPath, encodePathSegments(rel))), false
	}
	return "", false
}

func resolveNativeSearcher(drv driver.FSDriver) driver.Searcher {
	if s, ok := drv.(driver.Searcher); ok {
		return s
	}
	if cd, ok := drv.(*CryptDriver); ok && cd != nil && cd.ScopePrefix() != "" {
		if s, ok := cd.inner.(driver.Searcher); ok {
			return s
		}
	}
	return nil
}

func cloudPathToVFSPath(b MountBinding, cloudBase, rawCloudPath, fallbackName string) (string, bool) {
	candidate := strings.TrimSpace(rawCloudPath)
	if candidate == "" {
		if strings.TrimSpace(fallbackName) == "" {
			return "", false
		}
		candidate = stdpath.Join(cloudBase, fallbackName)
	}
	if !strings.HasPrefix(candidate, "/") {
		if cloudBase != "" && cloudBase != "/" {
			candidate = stdpath.Join(cloudBase, candidate)
		} else {
			candidate = "/" + candidate
		}
	}
	cleanCloud := cleanVFSPath(candidate)

	rel := strings.TrimPrefix(cleanCloud, "/")
	rootPrefix := strings.TrimSpace(b.Mount.RootID)
	if strings.HasPrefix(rootPrefix, "/") && rootPrefix != "/" {
		cleanRoot := cleanVFSPath(rootPrefix)
		switch {
		case cleanCloud == cleanRoot:
			rel = ""
		case strings.HasPrefix(cleanCloud, cleanRoot+"/"):
			rel = strings.TrimPrefix(cleanCloud, cleanRoot+"/")
		default:
			return "", false
		}
	}
	if rel == "" {
		return b.Mount.VFSPath, true
	}
	return cleanVFSPath(stdpath.Join(b.Mount.VFSPath, encodePathSegments(rel))), true
}

func encodePathSegments(rel string) string {
	segs := strings.Split(strings.Trim(rel, "/"), "/")
	for i, seg := range segs {
		segs[i] = ToWindowsName(seg)
	}
	return strings.Join(segs, "/")
}

func isUnderVFSPrefix(vfsPath, prefix string) bool {
	p := cleanVFSPath(vfsPath)
	pre := cleanVFSPath(prefix)
	if pre == "/" {
		return true
	}
	return p == pre || strings.HasPrefix(p, pre+"/")
}

func normalizeSearchScope(scope string) string {
	switch strings.ToLower(strings.TrimSpace(scope)) {
	case SearchScopeDrive:
		return SearchScopeDrive
	case SearchScopeAll:
		return SearchScopeAll
	default:
		return SearchScopeDir
	}
}

func splitTokensLower(query string) []string {
	fields := strings.Fields(strings.ToLower(strings.TrimSpace(query)))
	out := make([]string, 0, len(fields))
	for _, f := range fields {
		if f != "" {
			out = append(out, f)
		}
	}
	return out
}

func matchAllTokens(target string, tokens []string) bool {
	if len(tokens) == 0 {
		return false
	}
	low := strings.ToLower(target)
	for _, tok := range tokens {
		if !strings.Contains(low, tok) {
			return false
		}
	}
	return true
}
