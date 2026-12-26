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

// SearchRequest 描述 VFS 跨盘聚合搜索的请求与多维筛选参数。
type SearchRequest struct {
	Query          string
	Scope          string // dir | drive | all
	CurrentPath    string
	Category       string // "" | folder | video | audio | image | doc | archive | other
	MinSize        int64
	MaxSize        int64
	ModifiedAfter  int64
	ModifiedBefore int64
	SortBy         string // "" | mtime | size | name
	Limit          int
	PerMountDelay  time.Duration
}

// HasFilters 返回检索请求是否携带非关键词属性过滤条件。
func (r SearchRequest) HasFilters() bool {
	return strings.TrimSpace(r.Category) != "" || r.MinSize > 0 || r.MaxSize > 0 || r.ModifiedAfter > 0 || r.ModifiedBefore > 0
}

// ReindexOptions 控制增量/后台重建索引的遍历深度、每盘条目上限与远端请求节流节奏。
type ReindexOptions struct {
	MaxDepth    int
	MaxEntries  int
	PerDirDelay time.Duration
}

// ClassifyFileCategory 根据文件名扩展名与目录标记归一化媒体分类（folder/video/audio/image/doc/archive/other）。
func ClassifyFileCategory(name string, isDir bool) string {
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

// NormalizeSearchCategory 校验并规范化搜索类型筛选枚举。
func NormalizeSearchCategory(raw string) (string, bool) {
	s := strings.ToLower(strings.TrimSpace(raw))
	switch s {
	case "":
		return "", true
	case "dir", "folder":
		return "folder", true
	case "video", "audio", "image", "doc", "archive", "other":
		return s, true
	default:
		return "", false
	}
}

// NormalizeSearchSortBy 校验并规范化搜索结果排序字段（默认按 mtime 倒序）。
func NormalizeSearchSortBy(raw string) (string, bool) {
	s := strings.ToLower(strings.TrimSpace(raw))
	switch s {
	case "", "mtime":
		return "mtime", true
	case "size", "name":
		return s, true
	default:
		return "mtime", false
	}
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
	return v.ReindexWithOptions(ctx, st, rootVFSPath, ReindexOptions{
		MaxDepth:   maxDepth,
		MaxEntries: maxReindexEntries,
	})
}

// ReindexWithOptions 按指定深度、条目预算与目录间节流间隔执行索引重建，供前端手动触发与后台空闲索引共享。
func (v *VFS) ReindexWithOptions(ctx context.Context, st *store.Store, rootVFSPath string, opts ReindexOptions) (ReindexResult, error) {
	if v == nil {
		return ReindexResult{}, errs.WrapWithDetail(errs.ErrNotSupported, "vfs", "reindex", "nil_vfs", "VFS 未初始化", nil)
	}
	if st == nil {
		return ReindexResult{}, errs.WrapWithDetail(errs.ErrNotSupported, "vfs", "reindex", "nil_store", "本地数据库未初始化", nil)
	}
	maxDepth := opts.MaxDepth
	if maxDepth <= 0 {
		maxDepth = defaultReindexMaxDepth
	} else if maxDepth > maxReindexMaxDepth {
		maxDepth = maxReindexMaxDepth
	}
	maxEntries := opts.MaxEntries
	if maxEntries <= 0 || maxEntries > maxReindexEntries {
		maxEntries = maxReindexEntries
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
		cnt, skipped, wErr := v.reindexMountPrefix(ctx, st, b, cleanRoot, maxDepth, maxEntries, opts.PerDirDelay)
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
		cnt, skipped, wErr := v.reindexMountPrefix(ctx, st, b, b.Mount.VFSPath, maxDepth, maxEntries, opts.PerDirDelay)
		if wErr != nil {
			return res, wErr
		}
		res.IndexedCount += cnt
		res.SkippedVaults += skipped
	}
	return res, nil
}

// UpsertDirIndexIncremental 在目录浏览热路径上顺带刷新该层目录的明文直接子项索引（严禁写入任何密区路径）。
func (v *VFS) UpsertDirIndexIncremental(ctx context.Context, st *store.Store, dirVFS string, items []driver.Entry) error {
	if v == nil || st == nil {
		return nil
	}
	cleanDir := cleanVFSPath(dirVFS)
	if cleanDir == "/" || v.isPathBlockedForIndex(cleanDir) {
		return nil
	}
	b, _, err := v.Resolve(cleanDir)
	if err != nil {
		return nil
	}
	if v.isMountWholeEncrypted(b) {
		return nil
	}
	safeEntries := make([]store.FileIndexEntry, 0, len(items))
	for _, item := range items {
		childPath := cleanVFSPath(stdpath.Join(cleanDir, item.Name))
		if v.isPathBlockedForIndex(childPath) || hasCryptArtifactName(item.Name) {
			continue
		}
		var modUnix int64
		if !item.ModTime.IsZero() {
			modUnix = item.ModTime.Unix()
		}
		sz := item.Size
		if item.IsDir {
			sz = 0
		}
		safeEntries = append(safeEntries, store.FileIndexEntry{
			AccountID: b.Mount.AccountID,
			VFSPath:   childPath,
			Name:      item.Name,
			Size:      sz,
			MTime:     modUnix,
			IsDir:     item.IsDir,
		})
	}
	return st.ReplaceFileIndexDirChildren(ctx, b.Mount.AccountID, cleanDir, safeEntries)
}

func (v *VFS) reindexMountPrefix(ctx context.Context, st *store.Store, b MountBinding, startVFS string, maxDepth, maxEntries int, perDirDelay time.Duration) (int, int, error) {
	type walkItem struct {
		vfsPath string
		depth   int
	}
	queue := []walkItem{{vfsPath: startVFS, depth: 0}}
	visited := make(map[string]struct{})
	entries := make([]store.FileIndexEntry, 0, 64)
	skippedVaults := 0

	for stepIdx := 0; len(queue) > 0; stepIdx++ {
		if err := ctx.Err(); err != nil {
			return 0, skippedVaults, err
		}
		if stepIdx > 0 && perDirDelay > 0 {
			timer := time.NewTimer(perDirDelay)
			select {
			case <-ctx.Done():
				timer.Stop()
				return 0, skippedVaults, ctx.Err()
			case <-timer.C:
			}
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
			sz := item.Size
			if item.IsDir {
				sz = 0
			}
			entries = append(entries, store.FileIndexEntry{
				AccountID: b.Mount.AccountID,
				VFSPath:   childPath,
				Name:      item.Name,
				Size:      sz,
				MTime:     modUnix,
				IsDir:     item.IsDir,
			})
			if len(entries) >= maxEntries {
				break
			}
			if item.IsDir && cur.depth+1 < maxDepth {
				queue = append(queue, walkItem{vfsPath: childPath, depth: cur.depth + 1})
			}
		}
		if len(entries) >= maxEntries {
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

// Search 按作用域（dir/drive/all）并发调度原生驱动检索及本地 FTS5/缓存降级，统一应用多维筛选与排序。
func (v *VFS) Search(ctx context.Context, st *store.Store, req SearchRequest) (SearchResponse, error) {
	scope := normalizeSearchScope(req.Scope)
	query := strings.TrimSpace(req.Query)
	if normCat, ok := NormalizeSearchCategory(req.Category); ok {
		req.Category = normCat
	}
	if normSort, ok := NormalizeSearchSortBy(req.SortBy); ok {
		req.SortBy = normSort
	}
	resp := SearchResponse{
		Query: query,
		Scope: scope,
	}
	if v == nil || (query == "" && !req.HasFilters()) {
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
				if len(tokens) == 0 || matchAllTokens(name, tokens) {
					hit := SearchHit{
						MountPath: b.Mount.VFSPath,
						AccountID: b.Mount.AccountID,
						Driver:    b.Driver.DriverName(),
						Name:      name,
						VFSPath:   b.Mount.VFSPath,
						IsDir:     true,
						Source:    SearchSourceCache,
					}
					if matchesSearchFilters(hit, req) {
						resp.Hits = append(resp.Hits, hit)
					}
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

			hits, status := v.searchSingleMount(ctx, mountCtx, st, target.binding, target.scopeVFS, target.cloudRoot, req, limit, target.allowEpheme)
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
	sortSearchHits(resp.Hits, req.SortBy)
	if len(resp.Hits) > limit {
		resp.Hits = resp.Hits[:limit]
	}
	return resp, nil
}

func matchesSearchFilters(hit SearchHit, req SearchRequest) bool {
	if cat := strings.TrimSpace(req.Category); cat != "" {
		if ClassifyFileCategory(hit.Name, hit.IsDir) != cat {
			return false
		}
	}
	if req.MinSize > 0 && hit.Size < req.MinSize {
		return false
	}
	if req.MaxSize > 0 && hit.Size > req.MaxSize {
		return false
	}
	if req.ModifiedAfter > 0 && hit.ModTime < req.ModifiedAfter {
		return false
	}
	if req.ModifiedBefore > 0 && hit.ModTime > req.ModifiedBefore {
		return false
	}
	return true
}

func sortSearchHits(hits []SearchHit, sortBy string) {
	switch strings.ToLower(strings.TrimSpace(sortBy)) {
	case "size":
		sort.SliceStable(hits, func(i, j int) bool {
			if hits[i].Size != hits[j].Size {
				return hits[i].Size > hits[j].Size
			}
			if hits[i].ModTime != hits[j].ModTime {
				return hits[i].ModTime > hits[j].ModTime
			}
			return hits[i].VFSPath < hits[j].VFSPath
		})
	case "name":
		sort.SliceStable(hits, func(i, j int) bool {
			li := strings.ToLower(hits[i].Name)
			lj := strings.ToLower(hits[j].Name)
			if li != lj {
				return li < lj
			}
			return hits[i].VFSPath < hits[j].VFSPath
		})
	default:
		sort.SliceStable(hits, func(i, j int) bool {
			if hits[i].ModTime != hits[j].ModTime {
				return hits[i].ModTime > hits[j].ModTime
			}
			return hits[i].VFSPath < hits[j].VFSPath
		})
	}
}

func (v *VFS) searchSingleMount(
	parentCtx context.Context,
	mountCtx context.Context,
	st *store.Store,
	b MountBinding,
	scopeVFS string,
	cloudRoot string,
	req SearchRequest,
	limit int,
	allowEphemeralVaultDir bool,
) ([]SearchHit, SearchSourceStatus) {
	query := strings.TrimSpace(req.Query)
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
			if len(tokens) > 0 && !matchAllTokens(e.Name, tokens) {
				continue
			}
			var modUnix int64
			if !e.ModTime.IsZero() {
				modUnix = e.ModTime.Unix()
			}
			hit := SearchHit{
				MountPath: b.Mount.VFSPath,
				AccountID: b.Mount.AccountID,
				Driver:    b.Driver.DriverName(),
				Name:      e.Name,
				VFSPath:   e.Path,
				Size:      e.Size,
				ModTime:   modUnix,
				IsDir:     e.IsDir,
				Source:    SearchSourceCache,
			}
			if !matchesSearchFilters(hit, req) {
				continue
			}
			hits = append(hits, hit)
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

	// 2. 当存在关键词时，优先尝试驱动原生 Searcher 接口并对返回条目统一应用多维过滤（密区依然硬隔离）。
	var nativeErr error
	if query != "" {
		if searcher := resolveNativeSearcher(b.Driver); searcher != nil {
			fetchLimit := limit
			if req.HasFilters() && fetchLimit < maxSearchLimit {
				fetchLimit = maxSearchLimit
			}
			rawEntries, err := searcher.Search(mountCtx, cloudRoot, query, fetchLimit)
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
					hit := SearchHit{
						MountPath: b.Mount.VFSPath,
						AccountID: b.Mount.AccountID,
						Driver:    b.Driver.DriverName(),
						Name:      ToWindowsName(e.Name),
						VFSPath:   vfsPath,
						Size:      e.Size,
						ModTime:   modUnix,
						IsDir:     e.IsDir,
						Source:    SearchSourceNative,
					}
					if !matchesSearchFilters(hit, req) {
						continue
					}
					hits = append(hits, hit)
					if len(hits) >= limit {
						break
					}
				}
				status.Source = SearchSourceNative
				return hits, status
			}
			nativeErr = err
		}
	}

	// 3. 检索本地 FTS5 索引表（file_index_fts），直接利用 SQLite 多维过滤与排序并做二次密区隔离检查。
	if st != nil {
		localCtx, localCancel := context.WithTimeout(parentCtx, 2*time.Second)
		indexedCnt, cntErr := st.CountFileIndexByAccount(localCtx, b.Mount.AccountID)
		rows, sErr := st.SearchFileIndex(localCtx, store.FileIndexQuery{
			Keyword:        query,
			AccountID:      b.Mount.AccountID,
			Prefix:         scopeVFS,
			Category:       req.Category,
			MinSize:        req.MinSize,
			MaxSize:        req.MaxSize,
			ModifiedAfter:  req.ModifiedAfter,
			ModifiedBefore: req.ModifiedBefore,
			SortBy:         req.SortBy,
			Limit:          limit,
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
					IsDir:     row.IsDir,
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
	cacheHits := v.searchMountDirCache(b, scopeVFS, tokens, req, limit)
	if len(cacheHits) == 0 && scopeVFS != b.Mount.VFSPath && nativeErr == nil {
		if listEntries, listErr := v.listCachedOrRemoteDir(mountCtx, scopeVFS); listErr == nil {
			for _, e := range listEntries {
				if v.isPathBlockedForIndex(e.Path) || hasCryptArtifactName(e.Name) {
					continue
				}
				if len(tokens) > 0 && !matchAllTokens(e.Name, tokens) {
					continue
				}
				var modUnix int64
				if !e.ModTime.IsZero() {
					modUnix = e.ModTime.Unix()
				}
				hit := SearchHit{
					MountPath: b.Mount.VFSPath,
					AccountID: b.Mount.AccountID,
					Driver:    b.Driver.DriverName(),
					Name:      e.Name,
					VFSPath:   e.Path,
					Size:      e.Size,
					ModTime:   modUnix,
					IsDir:     e.IsDir,
					Source:    SearchSourceCache,
				}
				if !matchesSearchFilters(hit, req) {
					continue
				}
				cacheHits = append(cacheHits, hit)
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
	} else if query != "" {
		status.Degraded = true
		status.Reason = "no_native_search_or_index"
	}
	return cacheHits, status
}

func (v *VFS) listCachedOrRemoteDir(ctx context.Context, dirVFS string) ([]driver.Entry, error) {
	return v.List(ctx, dirVFS)
}

func (v *VFS) searchMountDirCache(b MountBinding, scopeVFS string, tokens []string, req SearchRequest, limit int) []SearchHit {
	if v == nil || v.cache == nil || (len(tokens) == 0 && !req.HasFilters()) {
		return nil
	}
	prefixKey := b.Mount.VFSPath + "::"
	now := v.cache.nowFn()

	type snapshotDir struct {
		cloudDir string
		entries  []driver.Entry
	}
	v.cache.mu.Lock()
	var dirs []snapshotDir
	for k, elem := range v.cache.items {
		if elem == nil {
			continue
		}
		item := elem.Value.(*dirCacheItem)
		if !strings.HasPrefix(k, prefixKey) || !now.Before(item.expiresAt) {
			continue
		}
		cloudDir := strings.TrimPrefix(k, prefixKey)
		cp := make([]driver.Entry, len(item.entries))
		copy(cp, item.entries)
		dirs = append(dirs, snapshotDir{cloudDir: cloudDir, entries: cp})
	}
	v.cache.mu.Unlock()

	var hits []SearchHit
	for _, d := range dirs {
		for _, e := range d.entries {
			if hasCryptArtifactName(e.Name) {
				continue
			}
			if len(tokens) > 0 && !matchAllTokens(e.Name, tokens) {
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
			hit := SearchHit{
				MountPath: b.Mount.VFSPath,
				AccountID: b.Mount.AccountID,
				Driver:    b.Driver.DriverName(),
				Name:      ToWindowsName(e.Name),
				VFSPath:   vfsPath,
				Size:      e.Size,
				ModTime:   modUnix,
				IsDir:     e.IsDir,
				Source:    SearchSourceCache,
			}
			if !matchesSearchFilters(hit, req) {
				continue
			}
			hits = append(hits, hit)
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
