package store

import (
	"context"
	stdpath "path"
	"sort"
	"strings"
	"time"
)

const (
	defaultAnalyticsColdDays      = 180
	minAnalyticsColdDays          = 1
	maxAnalyticsColdDays          = 3650
	defaultAnalyticsTopLimit      = 200
	defaultAnalyticsColdLimit     = 200
	defaultAnalyticsEmptyDirLimit = 200
	defaultAnalyticsTopDirLimit   = 30
	maxAnalyticsLimitCap          = 2000
)

var storageCategoryOrder = []string{"video", "image", "doc", "archive", "audio", "other"}

var extToStorageCategory = buildExtToStorageCategoryMap()

func buildExtToStorageCategoryMap() map[string]string {
	m := make(map[string]string, 64)
	for cat, exts := range categoryExtGroups {
		for _, ext := range exts {
			clean := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(ext)), ".")
			if clean != "" {
				m[clean] = cat
			}
		}
	}
	return m
}

// StorageAnalyticsOptions 控制基于 file_index_fts 的全盘空间占用分析参数与隐私隔离过滤器。
type StorageAnalyticsOptions struct {
	ColdDays      int
	TopLimit      int
	ColdLimit     int
	EmptyDirLimit int
	TopDirLimit   int
	NowUnix       int64
	AccountLabels map[string]string
	ExcludePathFn func(accountID, vfsPath string) bool
}

// AccountStorageStat 汇总单个网盘账号的已索引空间占用与文件数量。
type AccountStorageStat struct {
	AccountID  string `json:"account_id"`
	Label      string `json:"label"`
	TotalBytes int64  `json:"total_bytes"`
	FileCount  int64  `json:"file_count"`
}

// CategoryStorageStat 汇总单类媒体/文档文件在全盘中的占用空间与文件数。
type CategoryStorageStat struct {
	Category   string `json:"category"`
	TotalBytes int64  `json:"total_bytes"`
	FileCount  int64  `json:"file_count"`
}

// DirStorageStat 汇总单个目录子树（递归）的占用空间与文件数。
type DirStorageStat struct {
	AccountID  string `json:"account_id"`
	VFSPath    string `json:"vfs_path"`
	TotalBytes int64  `json:"total_bytes"`
	FileCount  int64  `json:"file_count"`
}

// StorageFileItem 描述大文件榜或长期未修改冷文件中的单个非目录文件记录。
type StorageFileItem struct {
	AccountID string `json:"account_id"`
	VFSPath   string `json:"vfs_path"`
	Name      string `json:"name"`
	Size      int64  `json:"size"`
	MTime     int64  `json:"mtime"`
}

// EmptyDirCandidate 描述符合条件且不含已知子孙项的待清理空目录候选。
type EmptyDirCandidate struct {
	AccountID string `json:"account_id"`
	VFSPath   string `json:"vfs_path"`
}

// StorageAnalyticsReport 汇总全盘空间分布、分类占比、大文件/冷文件清单与空目录清理候选。
type StorageAnalyticsReport struct {
	TotalIndexedBytes int64                 `json:"total_indexed_bytes"`
	ByAccount         []AccountStorageStat  `json:"by_account"`
	ByCategory        []CategoryStorageStat `json:"by_category"`
	TopDirs           []DirStorageStat      `json:"top_dirs"`
	TopFiles          []StorageFileItem     `json:"top_files"`
	ColdFiles         []StorageFileItem     `json:"cold_files"`
	EmptyDirs         []EmptyDirCandidate   `json:"empty_dirs"`
	ColdDays          int                   `json:"cold_days"`
	EncryptedIsolated bool                  `json:"encrypted_isolated"`
}

// ComputeStorageAnalytics 基于 file_index_fts 全文索引计算全盘空间占用分布、冷文件与空目录候选，
// 并严格执行调用方传入的加密路径隔离过滤（ExcludePathFn）及挂载根/.rockpan_trash 剔除。
func (s *Store) ComputeStorageAnalytics(ctx context.Context, opts StorageAnalyticsOptions) (StorageAnalyticsReport, error) {
	coldDays := opts.ColdDays
	switch {
	case coldDays == 0:
		coldDays = defaultAnalyticsColdDays
	case coldDays < minAnalyticsColdDays:
		coldDays = minAnalyticsColdDays
	case coldDays > maxAnalyticsColdDays:
		coldDays = maxAnalyticsColdDays
	}

	topLimit := normalizeAnalyticsLimit(opts.TopLimit, defaultAnalyticsTopLimit)
	coldLimit := normalizeAnalyticsLimit(opts.ColdLimit, defaultAnalyticsColdLimit)
	emptyLimit := normalizeAnalyticsLimit(opts.EmptyDirLimit, defaultAnalyticsEmptyDirLimit)
	topDirLimit := normalizeAnalyticsLimit(opts.TopDirLimit, defaultAnalyticsTopDirLimit)

	nowUnix := opts.NowUnix
	if nowUnix <= 0 {
		nowUnix = time.Now().Unix()
	}
	coldCutoff := nowUnix - int64(coldDays)*86400

	dbLabels := s.loadAccountLabelMap(ctx)
	resolveAccountLabel := func(accountID string) string {
		if opts.AccountLabels != nil {
			if lbl := strings.TrimSpace(opts.AccountLabels[accountID]); lbl != "" {
				return lbl
			}
		}
		if lbl := strings.TrimSpace(dbLabels[accountID]); lbl != "" {
			return lbl
		}
		return accountID
	}

	hasDescendant := make(map[string]bool)
	descRows, err := s.db.QueryContext(ctx, `SELECT vfs_path FROM file_index_fts;`)
	if err != nil {
		return StorageAnalyticsReport{}, err
	}
	for descRows.Next() {
		var rawPath string
		if scanErr := descRows.Scan(&rawPath); scanErr != nil {
			_ = descRows.Close()
			return StorageAnalyticsReport{}, scanErr
		}
		cleanP := normalizeIndexVFSPath(rawPath)
		if cleanP != "" && cleanP != "/" {
			// 在隔离过滤之前先记录所有非自身祖先目录存在子孙项，避免“仅含加密子目录的普通父目录”被误判为空目录。
			markStrictAncestors(hasDescendant, cleanP)
		}
	}
	if err := descRows.Err(); err != nil {
		_ = descRows.Close()
		return StorageAnalyticsReport{}, err
	}
	_ = descRows.Close()

	rows, err := s.db.QueryContext(ctx, `
		SELECT account_id, vfs_path, name, ext, size, mtime
		FROM file_index_fts;
	`)
	if err != nil {
		return StorageAnalyticsReport{}, err
	}
	defer rows.Close()

	report := StorageAnalyticsReport{
		ByAccount:         []AccountStorageStat{},
		ByCategory:        make([]CategoryStorageStat, 0, len(storageCategoryOrder)),
		TopDirs:           []DirStorageStat{},
		TopFiles:          []StorageFileItem{},
		ColdFiles:         []StorageFileItem{},
		EmptyDirs:         []EmptyDirCandidate{},
		ColdDays:          coldDays,
		EncryptedIsolated: true,
	}

	accStats := make(map[string]*AccountStorageStat)
	catStats := make(map[string]*CategoryStorageStat, len(storageCategoryOrder))
	for _, cat := range storageCategoryOrder {
		catStats[cat] = &CategoryStorageStat{Category: cat}
	}
	dirStats := make(map[string]*DirStorageStat)
	seenPaths := make(map[string]bool)

	var topFiles []StorageFileItem
	var coldFiles []StorageFileItem
	var dirCandidates []EmptyDirCandidate

	for rows.Next() {
		var (
			accID   string
			rawPath string
			name    string
			ext     string
			size    int64
			mtime   int64
		)
		if err := rows.Scan(&accID, &rawPath, &name, &ext, &size, &mtime); err != nil {
			return StorageAnalyticsReport{}, err
		}

		accID = strings.TrimSpace(accID)
		cleanPath := normalizeIndexVFSPath(rawPath)
		if cleanPath == "" || cleanPath == "/" {
			continue
		}
		if size < 0 {
			size = 0
		}

		if opts.ExcludePathFn != nil && opts.ExcludePathFn(accID, cleanPath) {
			continue
		}

		dedupKey := accID + "\x00" + cleanPath
		if seenPaths[dedupKey] {
			continue
		}
		seenPaths[dedupKey] = true

		cleanName := strings.TrimSpace(name)
		if cleanName == "" {
			cleanName = stdpath.Base(cleanPath)
		}
		normExt := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(ext)), ".")
		isDir := size == 0 && (normExt == "" || hasDescendant[cleanPath] || strings.EqualFold(cleanName, ".rockpan_trash"))

		if isDir {
			if normExt == "" && vfsPathDepth(cleanPath) >= 2 && !hasTrashPathSegment(cleanPath) {
				dirCandidates = append(dirCandidates, EmptyDirCandidate{
					AccountID: accID,
					VFSPath:   cleanPath,
				})
			}
			continue
		}

		report.TotalIndexedBytes += size

		accStat, ok := accStats[accID]
		if !ok {
			accStat = &AccountStorageStat{
				AccountID: accID,
				Label:     resolveAccountLabel(accID),
			}
			accStats[accID] = accStat
		}
		accStat.TotalBytes += size
		accStat.FileCount++

		if normExt == "" {
			normExt = strings.TrimPrefix(strings.ToLower(stdpath.Ext(cleanName)), ".")
		}
		cat := classifyStorageCategory(normExt)
		catStats[cat].TotalBytes += size
		catStats[cat].FileCount++

		// 递归累加到深度 >= 2 的祖先目录（显式排除一级挂载根与 .rockpan_trash 子树）。
		anc := stdpath.Dir(cleanPath)
		for anc != "/" && anc != "." && anc != "" {
			if vfsPathDepth(anc) >= 2 && !hasTrashPathSegment(anc) {
				dk := accID + "\x00" + anc
				ds, exists := dirStats[dk]
				if !exists {
					ds = &DirStorageStat{
						AccountID: accID,
						VFSPath:   anc,
					}
					dirStats[dk] = ds
				}
				ds.TotalBytes += size
				ds.FileCount++
			}
			next := stdpath.Dir(anc)
			if next == anc {
				break
			}
			anc = next
		}

		item := StorageFileItem{
			AccountID: accID,
			VFSPath:   cleanPath,
			Name:      cleanName,
			Size:      size,
			MTime:     mtime,
		}
		topFiles = append(topFiles, item)
		if len(topFiles) >= topLimit*8 {
			sortTopFiles(topFiles)
			topFiles = topFiles[:topLimit]
		}

		if mtime > 0 && mtime < coldCutoff {
			coldFiles = append(coldFiles, item)
			if len(coldFiles) >= coldLimit*8 {
				sortColdFiles(coldFiles)
				coldFiles = coldFiles[:coldLimit]
			}
		}
	}
	if err := rows.Err(); err != nil {
		return StorageAnalyticsReport{}, err
	}

	for _, st := range accStats {
		report.ByAccount = append(report.ByAccount, *st)
	}
	sort.Slice(report.ByAccount, func(i, j int) bool {
		if report.ByAccount[i].TotalBytes != report.ByAccount[j].TotalBytes {
			return report.ByAccount[i].TotalBytes > report.ByAccount[j].TotalBytes
		}
		if report.ByAccount[i].FileCount != report.ByAccount[j].FileCount {
			return report.ByAccount[i].FileCount > report.ByAccount[j].FileCount
		}
		return report.ByAccount[i].AccountID < report.ByAccount[j].AccountID
	})

	catRank := make(map[string]int, len(storageCategoryOrder))
	for idx, c := range storageCategoryOrder {
		catRank[c] = idx
		report.ByCategory = append(report.ByCategory, *catStats[c])
	}
	sort.Slice(report.ByCategory, func(i, j int) bool {
		if report.ByCategory[i].TotalBytes != report.ByCategory[j].TotalBytes {
			return report.ByCategory[i].TotalBytes > report.ByCategory[j].TotalBytes
		}
		if report.ByCategory[i].FileCount != report.ByCategory[j].FileCount {
			return report.ByCategory[i].FileCount > report.ByCategory[j].FileCount
		}
		return catRank[report.ByCategory[i].Category] < catRank[report.ByCategory[j].Category]
	})

	for _, ds := range dirStats {
		report.TopDirs = append(report.TopDirs, *ds)
	}
	sort.Slice(report.TopDirs, func(i, j int) bool {
		if report.TopDirs[i].TotalBytes != report.TopDirs[j].TotalBytes {
			return report.TopDirs[i].TotalBytes > report.TopDirs[j].TotalBytes
		}
		if report.TopDirs[i].FileCount != report.TopDirs[j].FileCount {
			return report.TopDirs[i].FileCount > report.TopDirs[j].FileCount
		}
		if report.TopDirs[i].AccountID != report.TopDirs[j].AccountID {
			return report.TopDirs[i].AccountID < report.TopDirs[j].AccountID
		}
		return report.TopDirs[i].VFSPath < report.TopDirs[j].VFSPath
	})
	if len(report.TopDirs) > topDirLimit {
		report.TopDirs = report.TopDirs[:topDirLimit]
	}

	sortTopFiles(topFiles)
	if len(topFiles) > topLimit {
		topFiles = topFiles[:topLimit]
	}
	if len(topFiles) > 0 {
		report.TopFiles = topFiles
	}

	sortColdFiles(coldFiles)
	if len(coldFiles) > coldLimit {
		coldFiles = coldFiles[:coldLimit]
	}
	if len(coldFiles) > 0 {
		report.ColdFiles = coldFiles
	}

	for _, cand := range dirCandidates {
		if hasDescendant[cand.VFSPath] {
			continue
		}
		report.EmptyDirs = append(report.EmptyDirs, cand)
	}
	sort.Slice(report.EmptyDirs, func(i, j int) bool {
		di := vfsPathDepth(report.EmptyDirs[i].VFSPath)
		dj := vfsPathDepth(report.EmptyDirs[j].VFSPath)
		if di != dj {
			return di > dj
		}
		if report.EmptyDirs[i].VFSPath != report.EmptyDirs[j].VFSPath {
			return report.EmptyDirs[i].VFSPath < report.EmptyDirs[j].VFSPath
		}
		return report.EmptyDirs[i].AccountID < report.EmptyDirs[j].AccountID
	})
	if len(report.EmptyDirs) > emptyLimit {
		report.EmptyDirs = report.EmptyDirs[:emptyLimit]
	}

	return report, nil
}

func (s *Store) loadAccountLabelMap(ctx context.Context) map[string]string {
	out := make(map[string]string)
	rows, err := s.db.QueryContext(ctx, `SELECT id, label FROM account;`)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var id, label string
		if err := rows.Scan(&id, &label); err == nil {
			out[strings.TrimSpace(id)] = strings.TrimSpace(label)
		}
	}
	return out
}

func normalizeAnalyticsLimit(raw, fallback int) int {
	if raw <= 0 {
		return fallback
	}
	if raw > maxAnalyticsLimitCap {
		return maxAnalyticsLimitCap
	}
	return raw
}

func classifyStorageCategory(normExt string) string {
	if cat, ok := extToStorageCategory[normExt]; ok {
		return cat
	}
	return "other"
}

func markStrictAncestors(hasDescendant map[string]bool, cleanPath string) {
	cur := stdpath.Dir(cleanPath)
	for cur != "/" && cur != "." && cur != "" {
		hasDescendant[cur] = true
		next := stdpath.Dir(cur)
		if next == cur {
			break
		}
		cur = next
	}
}

func vfsPathDepth(cleanPath string) int {
	trimmed := strings.Trim(cleanPath, "/")
	if trimmed == "" {
		return 0
	}
	return strings.Count(trimmed, "/") + 1
}

func hasTrashPathSegment(cleanPath string) bool {
	return strings.Contains(strings.ToLower(cleanPath), ".rockpan_trash")
}

func sortTopFiles(items []StorageFileItem) {
	sort.Slice(items, func(i, j int) bool {
		if items[i].Size != items[j].Size {
			return items[i].Size > items[j].Size
		}
		if items[i].MTime != items[j].MTime {
			return items[i].MTime > items[j].MTime
		}
		if items[i].AccountID != items[j].AccountID {
			return items[i].AccountID < items[j].AccountID
		}
		return items[i].VFSPath < items[j].VFSPath
	})
}

func sortColdFiles(items []StorageFileItem) {
	sort.Slice(items, func(i, j int) bool {
		if items[i].Size != items[j].Size {
			return items[i].Size > items[j].Size
		}
		if items[i].MTime != items[j].MTime {
			return items[i].MTime < items[j].MTime
		}
		if items[i].AccountID != items[j].AccountID {
			return items[i].AccountID < items[j].AccountID
		}
		return items[i].VFSPath < items[j].VFSPath
	})
}
