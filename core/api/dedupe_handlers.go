package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/store"
	"github.com/lcq3327/rockpan/core/vfs"
)

const (
	dedupeDefaultMinSizeBytes int64 = 1024 * 1024 // 1 MiB
	dedupeDefaultMaxDepth           = 32
	dedupeMaxDepthLimit             = 64
	dedupeDefaultMaxFiles           = 50000
	dedupeMaxFilesCap               = 200000
	dedupeMinFilesCap               = 100
	dedupeMaxBodyBytes              = 256 * 1024
	dedupeScanTimeout               = 15 * time.Minute
	dedupeListTimeout               = 45 * time.Second
	dedupeCleanBatchLimit           = 500
	dedupeRetainScanLimit           = 5
)

const (
	DedupeModeSmart    = "smart"
	DedupeModeHashOnly = "hash_only"
	DedupeModeNameSize = "name_size"
)

// DedupeScanRequest 描述跨盘重复文件扫描的配置参数。
type DedupeScanRequest struct {
	DriveIDs         []string `json:"drive_ids"`
	MinSizeBytes     *int64   `json:"min_size_bytes"`
	IncludeEmpty     bool     `json:"include_empty"`
	MatchMode        string   `json:"match_mode"`
	IncludeEncrypted bool     `json:"include_encrypted"`
	MaxDepth         int      `json:"max_depth"`
	MaxFiles         int      `json:"max_files"`
}

// DedupeDriveStatusDTO 记录单个网盘在一次查重扫描中的进度与状态。
type DedupeDriveStatusDTO struct {
	DriveID      string `json:"drive_id"`
	DriveName    string `json:"drive_name"`
	DriveTitle   string `json:"drive_title"`
	Status       string `json:"status"` // pending | scanning | done | skipped | error
	ScannedDirs  int    `json:"scanned_dirs"`
	ScannedFiles int    `json:"scanned_files"`
	ScannedBytes int64  `json:"scanned_bytes"`
	Reason       string `json:"reason,omitempty"`
}

// DedupeFileDTO 表示重复文件组内的单个云盘文件副本（仅暴露盘内相对路径，绝不泄露内部 vfs_path）。
type DedupeFileDTO struct {
	DriveID              string `json:"drive_id"`
	DriveName            string `json:"drive_name"`
	DriveTitle           string `json:"drive_title"`
	DriveLetter          string `json:"drive_letter,omitempty"`
	Mounted              bool   `json:"mounted"`
	Path                 string `json:"path"`
	Name                 string `json:"name"`
	Size                 int64  `json:"size"`
	ModTime              int64  `json:"mod_time"`
	Category             string `json:"category"`
	Hash                 string `json:"hash,omitempty"`
	InCryptScope         bool   `json:"in_crypt_scope"`
	CanDelete            bool   `json:"can_delete"`
	DeleteDisabledReason string `json:"delete_disabled_reason,omitempty"`
}

// DedupeGroupDTO 表示一组重复文件及其可释放冗余空间统计。
type DedupeGroupDTO struct {
	ID               string          `json:"id"`
	MatchType        string          `json:"match_type"` // hash | name_size
	Confidence       string          `json:"confidence"` // exact | likely
	Signature        string          `json:"signature"`
	Name             string          `json:"name"`
	Category         string          `json:"category"`
	Size             int64           `json:"size"`
	ReclaimableBytes int64           `json:"reclaimable_bytes"`
	CrossDrive       bool            `json:"cross_drive"`
	DeletableCount   int             `json:"deletable_count"`
	Files            []DedupeFileDTO `json:"files"`
}

// DedupeScanDTO 汇总一次跨盘查重扫描任务的状态、进度和重复组结果。
type DedupeScanDTO struct {
	ID                 string                 `json:"id"`
	Status             string                 `json:"status"` // idle | running | completed | cancelled | failed
	MatchMode          string                 `json:"match_mode"`
	MinSizeBytes       int64                  `json:"min_size_bytes"`
	IncludeEncrypted   bool                   `json:"include_encrypted"`
	StartedAt          int64                  `json:"started_at"`
	FinishedAt         int64                  `json:"finished_at"`
	TotalDrives        int                    `json:"total_drives"`
	ScannedDrives      int                    `json:"scanned_drives"`
	ScannedDirs        int                    `json:"scanned_dirs"`
	ScannedFiles       int                    `json:"scanned_files"`
	ScannedBytes       int64                  `json:"scanned_bytes"`
	CurrentDrive       string                 `json:"current_drive"`
	CurrentPath        string                 `json:"current_path"`
	Truncated          bool                   `json:"truncated"`
	GroupCount         int                    `json:"group_count"`
	ExactGroupCount    int                    `json:"exact_group_count"`
	LikelyGroupCount   int                    `json:"likely_group_count"`
	DuplicateFileCount int                    `json:"duplicate_file_count"`
	ReclaimableBytes   int64                  `json:"reclaimable_bytes"`
	Error              string                 `json:"error,omitempty"`
	DriveStatuses      []DedupeDriveStatusDTO `json:"drive_statuses"`
	Groups             []DedupeGroupDTO       `json:"groups"`
}

// DedupeCleanTarget 指定待安全清理的单个网盘副本（drive_id + 盘内相对路径）。
type DedupeCleanTarget struct {
	DriveID string `json:"drive_id"`
	Path    string `json:"path"`
}

// DedupeCleanRequest 描述带强防误删确认的批量去重清理请求。
type DedupeCleanRequest struct {
	ScanID                string              `json:"scan_id"`
	Items                 []DedupeCleanTarget `json:"items"`
	ConfirmCount          int                 `json:"confirm_count"`
	ConfirmText           string              `json:"confirm_text"`
	AllowDeleteAllInGroup bool                `json:"allow_delete_all_in_group"`
}

// DedupeCleanItemResult 描述批量清理中单个副本的执行结果。
type DedupeCleanItemResult struct {
	DriveID   string `json:"drive_id"`
	DriveName string `json:"drive_name"`
	Path      string `json:"path"`
	Size      int64  `json:"size"`
	OK        bool   `json:"ok"`
	Error     string `json:"error,omitempty"`
	Code      string `json:"code,omitempty"`
}

// DedupeCleanResponse 汇总批量重复文件清理后的释放空间与更新后扫描快照。
type DedupeCleanResponse struct {
	OK           bool                    `json:"ok"`
	BatchID      string                  `json:"batch_id"`
	DeletedCount int                     `json:"deleted_count"`
	FailedCount  int                     `json:"failed_count"`
	FreedBytes   int64                   `json:"freed_bytes"`
	Deleted      []DedupeCleanItemResult `json:"deleted"`
	Failed       []DedupeCleanItemResult `json:"failed"`
	Scan         *DedupeScanDTO          `json:"scan,omitempty"`
}

type dedupeScanJob struct {
	mu     sync.Mutex
	cancel context.CancelFunc
	doneCh chan struct{}
	dto    DedupeScanDTO
}

type dedupeDriveTarget struct {
	DriveID              string
	DriveName            string
	DriveTitle           string
	DriveLetter          string
	Mounted              bool
	IsTempShare          bool
	WholeCryptLocked     bool
	WholeCryptConfigured bool
	SkippedReason        string
	CanDelete            bool
	DeleteDisabledReason string
}

type normalizedDedupeScanOptions struct {
	DriveIDs         []string
	MinSizeBytes     int64
	IncludeEmpty     bool
	MatchMode        string
	IncludeEncrypted bool
	MaxDepth         int
	MaxFiles         int
}

func (j *dedupeScanJob) snapshotDTO() DedupeScanDTO {
	j.mu.Lock()
	defer j.mu.Unlock()
	return cloneDedupeScanDTO(j.dto)
}

func cloneDedupeScanDTO(src DedupeScanDTO) DedupeScanDTO {
	out := src
	out.DriveStatuses = make([]DedupeDriveStatusDTO, len(src.DriveStatuses))
	copy(out.DriveStatuses, src.DriveStatuses)

	out.Groups = make([]DedupeGroupDTO, len(src.Groups))
	for i, g := range src.Groups {
		gc := g
		gc.Files = make([]DedupeFileDTO, len(g.Files))
		copy(gc.Files, g.Files)
		out.Groups[i] = gc
	}
	return out
}

func emptyIdleDedupeScanDTO() DedupeScanDTO {
	return DedupeScanDTO{
		Status:        "idle",
		MatchMode:     DedupeModeSmart,
		MinSizeBytes:  dedupeDefaultMinSizeBytes,
		DriveStatuses: []DedupeDriveStatusDTO{},
		Groups:        []DedupeGroupDTO{},
	}
}

func normalizeDedupeScanRequest(req DedupeScanRequest) (normalizedDedupeScanOptions, error) {
	minSize := dedupeDefaultMinSizeBytes
	if req.MinSizeBytes != nil {
		if *req.MinSizeBytes < 0 {
			return normalizedDedupeScanOptions{}, errors.New("min_size_bytes 不能为负数")
		}
		minSize = *req.MinSizeBytes
	}

	mode := strings.ToLower(strings.TrimSpace(req.MatchMode))
	if mode == "" {
		mode = DedupeModeSmart
	}
	switch mode {
	case DedupeModeSmart, DedupeModeHashOnly, DedupeModeNameSize:
	default:
		return normalizedDedupeScanOptions{}, errors.New("不支持的 match_mode，仅允许 smart / hash_only / name_size")
	}

	maxDepth := req.MaxDepth
	if maxDepth <= 0 {
		maxDepth = dedupeDefaultMaxDepth
	} else if maxDepth > dedupeMaxDepthLimit {
		maxDepth = dedupeMaxDepthLimit
	}

	maxFiles := req.MaxFiles
	if maxFiles <= 0 {
		maxFiles = dedupeDefaultMaxFiles
	} else if maxFiles < dedupeMinFilesCap {
		maxFiles = dedupeMinFilesCap
	} else if maxFiles > dedupeMaxFilesCap {
		maxFiles = dedupeMaxFilesCap
	}

	seenIDs := make(map[string]bool, len(req.DriveIDs))
	cleanIDs := make([]string, 0, len(req.DriveIDs))
	for _, rawID := range req.DriveIDs {
		id := strings.TrimSpace(rawID)
		if id == "" || seenIDs[id] {
			continue
		}
		seenIDs[id] = true
		cleanIDs = append(cleanIDs, id)
	}

	return normalizedDedupeScanOptions{
		DriveIDs:         cleanIDs,
		MinSizeBytes:     minSize,
		IncludeEmpty:     req.IncludeEmpty,
		MatchMode:        mode,
		IncludeEncrypted: req.IncludeEncrypted,
		MaxDepth:         maxDepth,
		MaxFiles:         maxFiles,
	}, nil
}

func isAllHexASCII(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

// normalizeDedupeHash 规范化网盘摘要字符串并校验十六进制合法性，无前缀时按长度推断 sha256/sha1/md5。
func normalizeDedupeHash(raw string) (algo, hexVal string) {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return "", ""
	}
	if prefix, rest, ok := strings.Cut(s, ":"); ok {
		a := strings.TrimSpace(prefix)
		h := strings.TrimSpace(rest)
		if a == "" || !isAllHexASCII(h) {
			return "", ""
		}
		return a, h
	}
	if !isAllHexASCII(s) {
		return "", ""
	}
	switch len(s) {
	case 64:
		return "sha256", s
	case 40:
		return "sha1", s
	case 32:
		return "md5", s
	default:
		return "", ""
	}
}

func dedupeGroupID(prefix, key string) string {
	sum := sha256.Sum256([]byte(prefix + "|" + key))
	return "grp-" + hex.EncodeToString(sum[:8])
}

func finalizeDedupeGroup(matchType, confidence, signature, fallbackName string, files []DedupeFileDTO) DedupeGroupDTO {
	sorted := make([]DedupeFileDTO, len(files))
	copy(sorted, files)
	sort.Slice(sorted, func(i, j int) bool {
		if sorted[i].ModTime != sorted[j].ModTime {
			return sorted[i].ModTime > sorted[j].ModTime
		}
		if sorted[i].DriveID != sorted[j].DriveID {
			return sorted[i].DriveID < sorted[j].DriveID
		}
		return sorted[i].Path < sorted[j].Path
	})

	driveSet := make(map[string]bool, len(sorted))
	delCount := 0
	for _, f := range sorted {
		driveSet[f.DriveID] = true
		if f.CanDelete {
			delCount++
		}
	}

	name := strings.TrimSpace(sorted[0].Name)
	if name == "" {
		name = fallbackName
	}
	cat := strings.TrimSpace(sorted[0].Category)
	if cat == "" {
		cat = inferMediaCategory(name, false)
	}
	size := sorted[0].Size
	var reclaimable int64
	if len(sorted) > 1 && size > 0 {
		reclaimable = size * int64(len(sorted)-1)
	}

	return DedupeGroupDTO{
		ID:               dedupeGroupID(matchType, signature+"|"+strconv.FormatInt(size, 10)),
		MatchType:        matchType,
		Confidence:       confidence,
		Signature:        signature,
		Name:             name,
		Category:         cat,
		Size:             size,
		ReclaimableBytes: reclaimable,
		CrossDrive:       len(driveSet) >= 2,
		DeletableCount:   delCount,
		Files:            sorted,
	}
}

// buildDedupeGroups 基于零下载元数据与摘要构建去重分组，保证同算法不同摘要的文件绝不混组。
func buildDedupeGroups(files []DedupeFileDTO, matchMode string) []DedupeGroupDTO {
	if len(files) < 2 {
		return []DedupeGroupDTO{}
	}
	mode := strings.ToLower(strings.TrimSpace(matchMode))
	if mode == "" {
		mode = DedupeModeSmart
	}

	bySize := make(map[int64][]DedupeFileDTO)
	for _, f := range files {
		bySize[f.Size] = append(bySize[f.Size], f)
	}

	groups := make([]DedupeGroupDTO, 0)
	for size, bucket := range bySize {
		if len(bucket) < 2 {
			continue
		}
		consumed := make([]bool, len(bucket))

		if mode == DedupeModeSmart || mode == DedupeModeHashOnly {
			hashIdxBuckets := make(map[string][]int)
			hashOrder := make([]string, 0)
			for idx, f := range bucket {
				algo, hexVal := normalizeDedupeHash(f.Hash)
				if algo == "" || hexVal == "" {
					continue
				}
				key := algo + ":" + hexVal
				if _, exists := hashIdxBuckets[key]; !exists {
					hashOrder = append(hashOrder, key)
				}
				hashIdxBuckets[key] = append(hashIdxBuckets[key], idx)
			}
			sort.Strings(hashOrder)
			for _, key := range hashOrder {
				idxs := hashIdxBuckets[key]
				if len(idxs) < 2 {
					continue
				}
				grpFiles := make([]DedupeFileDTO, 0, len(idxs))
				for _, idx := range idxs {
					consumed[idx] = true
					grpFiles = append(grpFiles, bucket[idx])
				}
				groups = append(groups, finalizeDedupeGroup("hash", "exact", key, grpFiles[0].Name, grpFiles))
			}
		}

		if mode == DedupeModeSmart || mode == DedupeModeNameSize {
			type candItem struct {
				file   DedupeFileDTO
				algo   string
				hexVal string
			}
			nameBuckets := make(map[string][]candItem)
			nameOrder := make([]string, 0)
			for idx, f := range bucket {
				if consumed[idx] {
					continue
				}
				lowerName := strings.ToLower(strings.TrimSpace(f.Name))
				if lowerName == "" {
					continue
				}
				algo, hexVal := normalizeDedupeHash(f.Hash)
				if _, exists := nameBuckets[lowerName]; !exists {
					nameOrder = append(nameOrder, lowerName)
				}
				nameBuckets[lowerName] = append(nameBuckets[lowerName], candItem{
					file:   f,
					algo:   algo,
					hexVal: hexVal,
				})
			}
			sort.Strings(nameOrder)
			for _, lowerName := range nameOrder {
				cands := nameBuckets[lowerName]
				if len(cands) < 2 {
					continue
				}
				sort.Slice(cands, func(i, j int) bool {
					if cands[i].file.DriveID != cands[j].file.DriveID {
						return cands[i].file.DriveID < cands[j].file.DriveID
					}
					return cands[i].file.Path < cands[j].file.Path
				})
				type cluster struct {
					hashes map[string]string
					items  []DedupeFileDTO
				}
				var clusters []*cluster
				for _, cand := range cands {
					var target *cluster
					for _, cl := range clusters {
						if cand.algo == "" {
							target = cl
							break
						}
						if existingHex, ok := cl.hashes[cand.algo]; !ok || existingHex == cand.hexVal {
							target = cl
							break
						}
					}
					if target == nil {
						target = &cluster{
							hashes: make(map[string]string),
						}
						clusters = append(clusters, target)
					}
					if cand.algo != "" {
						target.hashes[cand.algo] = cand.hexVal
					}
					target.items = append(target.items, cand.file)
				}
				for clIdx, cl := range clusters {
					if len(cl.items) < 2 {
						continue
					}
					sig := fmt.Sprintf("name_size:%s:%d", lowerName, size)
					if clIdx > 0 {
						sig = fmt.Sprintf("%s#%d", sig, clIdx+1)
					}
					groups = append(groups, finalizeDedupeGroup("name_size", "likely", sig, lowerName, cl.items))
				}
			}
		}
	}

	sort.Slice(groups, func(i, j int) bool {
		if groups[i].ReclaimableBytes != groups[j].ReclaimableBytes {
			return groups[i].ReclaimableBytes > groups[j].ReclaimableBytes
		}
		if groups[i].Confidence != groups[j].Confidence {
			return groups[i].Confidence == "exact"
		}
		if groups[i].Size != groups[j].Size {
			return groups[i].Size > groups[j].Size
		}
		return strings.ToLower(groups[i].Name) < strings.ToLower(groups[j].Name)
	})

	return groups
}

func recalcDedupeScanSummary(dto *DedupeScanDTO) {
	if dto == nil {
		return
	}
	if dto.Groups == nil {
		dto.Groups = []DedupeGroupDTO{}
	}
	if dto.DriveStatuses == nil {
		dto.DriveStatuses = []DedupeDriveStatusDTO{}
	}
	var exactCount, likelyCount, dupFiles int
	var reclaimable int64
	for idx := range dto.Groups {
		g := &dto.Groups[idx]
		if len(g.Files) > 1 && g.Size > 0 {
			g.ReclaimableBytes = g.Size * int64(len(g.Files)-1)
		} else {
			g.ReclaimableBytes = 0
		}
		driveSet := make(map[string]bool, len(g.Files))
		delCount := 0
		for _, f := range g.Files {
			driveSet[f.DriveID] = true
			if f.CanDelete {
				delCount++
			}
		}
		g.CrossDrive = len(driveSet) >= 2
		g.DeletableCount = delCount
		if g.Confidence == "exact" {
			exactCount++
		} else {
			likelyCount++
		}
		if len(g.Files) > 1 {
			dupFiles += len(g.Files) - 1
		}
		reclaimable += g.ReclaimableBytes
	}
	dto.GroupCount = len(dto.Groups)
	dto.ExactGroupCount = exactCount
	dto.LikelyGroupCount = likelyCount
	dto.DuplicateFileCount = dupFiles
	dto.ReclaimableBytes = reclaimable
}

func (s *Server) resolveDriveDeleteCapability(ctx context.Context, acc store.Account, m store.Mount, isTempShare bool) (canDelete bool, disabledReason string) {
	if isTempShare {
		return false, "临时分享挂载仅支持只读浏览，无法删除副本"
	}
	if m.ReadOnly {
		return false, "该网盘已开启只读模式，请在网盘设置中关闭只读后清理"
	}
	switch strings.ToLower(strings.TrimSpace(acc.Status)) {
	case "need_relogin":
		return false, "网盘授权已失效，请重新登录后再执行清理"
	case "disabled":
		return false, "该网盘账号已停用，禁止删除操作"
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
	if !caps.CanDelete {
		return false, pickCapabilityReason(caps.ReadOnlyReason, "当前网盘驱动不支持删除操作")
	}
	return true, ""
}

func (s *Server) buildDedupeDriveTargets(ctx context.Context, opts normalizedDedupeScanOptions) ([]dedupeDriveTarget, error) {
	if s.cfg.Store == nil {
		return nil, &apiStatusError{http.StatusServiceUnavailable, "存储服务未初始化"}
	}
	accs, err := s.cfg.Store.ListAccounts(ctx)
	if err != nil {
		return nil, err
	}
	mounts, _ := s.cfg.Store.ListMounts(ctx)
	tempShares, _ := s.loadAndSweepTempShareMounts(ctx)

	accMap := make(map[string]store.Account, len(accs))
	for _, a := range accs {
		accMap[a.ID] = a
	}

	vaultLocked := s.isVaultLocked()
	buildRegularTarget := func(acc store.Account) dedupeDriveTarget {
		title := friendlyDriverTitle(acc.Driver)
		name := strings.TrimSpace(acc.Label)
		if name == "" {
			name = title
		}
		m, hasMount := s.findAccountPrimaryMount(mounts, acc.ID)
		mounted, letter := false, ""
		if hasMount {
			mounted, letter = s.resolveActiveMountState(m)
		}
		canDel, delReason := s.resolveDriveDeleteCapability(ctx, acc, m, false)
		var skipReason string
		var wholeCrypt, wholeCryptLocked bool
		if hasMount {
			env, _ := s.loadCryptMountEnvelope(ctx, m.ID)
			if env.Enabled && strings.TrimSpace(env.ScopePrefix) == "" {
				wholeCrypt = true
				if vaultLocked {
					wholeCryptLocked = true
				}
			}
		}
		switch strings.ToLower(strings.TrimSpace(acc.Status)) {
		case "disabled":
			skipReason = "账号已停用"
		case "need_relogin":
			skipReason = "网盘授权已失效，需重新登录"
		default:
			if wholeCrypt && !opts.IncludeEncrypted {
				skipReason = "全盘加密网盘已跳过（未勾选扫描加密保险箱）"
			} else if wholeCryptLocked {
				skipReason = "保险箱未解锁，已跳过全盘加密网盘"
			}
		}
		return dedupeDriveTarget{
			DriveID:              acc.ID,
			DriveName:            name,
			DriveTitle:           title,
			DriveLetter:          letter,
			Mounted:              hasMount && mounted,
			WholeCryptConfigured: wholeCrypt,
			WholeCryptLocked:     wholeCryptLocked,
			SkippedReason:        skipReason,
			CanDelete:            canDel,
			DeleteDisabledReason: delReason,
		}
	}

	targets := make([]dedupeDriveTarget, 0)
	if len(opts.DriveIDs) == 0 {
		for _, acc := range accs {
			targets = append(targets, buildRegularTarget(acc))
		}
		if len(targets) == 0 {
			return nil, &apiStatusError{http.StatusBadRequest, "尚未添加任何网盘，无法发起查重扫描"}
		}
		return targets, nil
	}

	tempByID := make(map[string]int, len(tempShares))
	for i, ts := range tempShares {
		tempByID[ts.ID] = i
	}
	for _, id := range opts.DriveIDs {
		if acc, ok := accMap[id]; ok {
			targets = append(targets, buildRegularTarget(acc))
			continue
		}
		if tsIdx, ok := tempByID[id]; ok {
			ts := tempShares[tsIdx]
			title := strings.TrimSpace(ts.Title)
			if title == "" {
				title = friendlyDriverTitle(ts.Provider) + " 临时分享"
			}
			mounted, letter := s.resolveActiveMountState(store.Mount{
				ID:      ts.ID,
				VFSPath: ts.VFSPath,
				Letter:  ts.Letter,
			})
			targets = append(targets, dedupeDriveTarget{
				DriveID:              ts.ID,
				DriveName:            title,
				DriveTitle:           friendlyDriverTitle(ts.Provider),
				DriveLetter:          letter,
				Mounted:              mounted,
				IsTempShare:          true,
				CanDelete:            false,
				DeleteDisabledReason: "临时分享挂载仅支持只读浏览，无法删除副本",
			})
			continue
		}
		return nil, &apiStatusError{http.StatusNotFound, "指定的网盘不存在: " + id}
	}
	return targets, nil
}

func (s *Server) cancelAllDedupeScans() {
	if s == nil {
		return
	}
	s.dedupeMu.Lock()
	jobs := make([]*dedupeScanJob, 0, len(s.dedupeScans))
	for _, j := range s.dedupeScans {
		jobs = append(jobs, j)
	}
	s.dedupeMu.Unlock()

	for _, j := range jobs {
		j.mu.Lock()
		cancel := j.cancel
		doneCh := j.doneCh
		j.mu.Unlock()
		if cancel != nil {
			cancel()
		}
		if doneCh != nil {
			select {
			case <-doneCh:
			case <-time.After(3 * time.Second):
			}
		}
	}
}

func (s *Server) trimDedupeScanHistoryLocked(keepID string) {
	if len(s.dedupeScans) <= dedupeRetainScanLimit {
		return
	}
	type pair struct {
		id        string
		startedAt int64
		running   bool
	}
	var items []pair
	for id, j := range s.dedupeScans {
		j.mu.Lock()
		st := j.dto.Status
		sa := j.dto.StartedAt
		j.mu.Unlock()
		items = append(items, pair{id: id, startedAt: sa, running: st == "running"})
	}
	sort.Slice(items, func(i, j int) bool {
		return items[i].startedAt < items[j].startedAt
	})
	for _, it := range items {
		if len(s.dedupeScans) <= dedupeRetainScanLimit {
			break
		}
		if it.id == keepID || it.running {
			continue
		}
		delete(s.dedupeScans, it.id)
	}
}

func (s *Server) handleStartDedupeScan(w http.ResponseWriter, r *http.Request) {
	if s.cfg.VFS == nil || s.cfg.Store == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "虚拟文件系统或存储服务尚未初始化")
		return
	}
	var req DedupeScanRequest
	if r.Body != nil {
		err := json.NewDecoder(io.LimitReader(r.Body, dedupeMaxBodyBytes)).Decode(&req)
		if err != nil && !errors.Is(err, io.EOF) {
			writeJSONError(w, http.StatusBadRequest, "查重扫描参数格式非法")
			return
		}
	}
	opts, err := normalizeDedupeScanRequest(req)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}

	reqCtx, reqCancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer reqCancel()

	targets, err := s.buildDedupeDriveTargets(reqCtx, opts)
	if err != nil {
		writeAPIStatusError(w, err)
		return
	}

	scanHex, hErr := randomHex(6)
	if hErr != nil {
		scanHex = strconv.FormatInt(time.Now().UnixNano(), 16)
	}
	scanID := "dedupe-" + scanHex

	statuses := make([]DedupeDriveStatusDTO, len(targets))
	for i, tgt := range targets {
		st := "pending"
		if tgt.SkippedReason != "" {
			st = "skipped"
		}
		statuses[i] = DedupeDriveStatusDTO{
			DriveID:    tgt.DriveID,
			DriveName:  tgt.DriveName,
			DriveTitle: tgt.DriveTitle,
			Status:     st,
			Reason:     tgt.SkippedReason,
		}
	}

	scanCtx, scanCancel := context.WithTimeout(context.Background(), dedupeScanTimeout)
	job := &dedupeScanJob{
		cancel: scanCancel,
		doneCh: make(chan struct{}),
		dto: DedupeScanDTO{
			ID:               scanID,
			Status:           "running",
			MatchMode:        opts.MatchMode,
			MinSizeBytes:     opts.MinSizeBytes,
			IncludeEncrypted: opts.IncludeEncrypted,
			StartedAt:        time.Now().Unix(),
			TotalDrives:      len(targets),
			DriveStatuses:    statuses,
			Groups:           []DedupeGroupDTO{},
		},
	}

	// 若之前存在正在运行的查重任务，先取消它避免并争抢网盘配额。
	var prevJob *dedupeScanJob
	s.dedupeMu.Lock()
	if s.dedupeScans == nil {
		s.dedupeScans = make(map[string]*dedupeScanJob)
	}
	if s.latestDedupeID != "" {
		if pj, ok := s.dedupeScans[s.latestDedupeID]; ok {
			pj.mu.Lock()
			isRunning := pj.dto.Status == "running"
			pj.mu.Unlock()
			if isRunning {
				prevJob = pj
			}
		}
	}
	s.dedupeScans[scanID] = job
	s.latestDedupeID = scanID
	s.trimDedupeScanHistoryLocked(scanID)
	s.dedupeMu.Unlock()

	if prevJob != nil {
		prevJob.mu.Lock()
		pCancel := prevJob.cancel
		pDone := prevJob.doneCh
		prevJob.mu.Unlock()
		if pCancel != nil {
			pCancel()
		}
		if pDone != nil {
			select {
			case <-pDone:
			case <-time.After(2 * time.Second):
			}
		}
	}

	go s.runDedupeScanJob(scanCtx, job, targets, opts)

	snap := job.snapshotDTO()
	writeJSON(w, http.StatusOK, snap)
}

func (s *Server) runDedupeScanJob(ctx context.Context, job *dedupeScanJob, targets []dedupeDriveTarget, opts normalizedDedupeScanOptions) {
	defer close(job.doneCh)
	defer func() {
		job.mu.Lock()
		if job.cancel != nil {
			job.cancel()
		}
		job.mu.Unlock()
	}()

	var collectedMu sync.Mutex
	var collected []DedupeFileDTO
	var totalFilesAtomic atomic.Int64
	vaultLocked := s.isVaultLocked()

	sem := make(chan struct{}, 3)
	var wg sync.WaitGroup

	for idx, tgt := range targets {
		if tgt.SkippedReason != "" {
			job.mu.Lock()
			job.dto.ScannedDrives++
			job.mu.Unlock()
			continue
		}

		wg.Add(1)
		go func(driveIdx int, target dedupeDriveTarget) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				job.mu.Lock()
				job.dto.DriveStatuses[driveIdx].Status = "skipped"
				job.dto.DriveStatuses[driveIdx].Reason = "扫描已取消"
				job.dto.ScannedDrives++
				job.mu.Unlock()
				return
			}

			job.mu.Lock()
			job.dto.DriveStatuses[driveIdx].Status = "scanning"
			job.dto.CurrentDrive = target.DriveName
			job.dto.CurrentPath = "/"
			job.mu.Unlock()

			bindCtx, bindCancel := context.WithTimeout(ctx, dedupeListTimeout)
			binding, _, scopePrefix, bindErr := s.ensureDriveVFSBinding(bindCtx, target.DriveID)
			bindCancel()
			if bindErr != nil {
				job.mu.Lock()
				if ctx.Err() != nil {
					job.dto.DriveStatuses[driveIdx].Status = "skipped"
					job.dto.DriveStatuses[driveIdx].Reason = "扫描已取消"
				} else {
					job.dto.DriveStatuses[driveIdx].Status = "error"
					job.dto.DriveStatuses[driveIdx].Reason = bindErr.Error()
				}
				job.dto.ScannedDrives++
				job.mu.Unlock()
				return
			}

			cryptEnabled := scopePrefix != "" || target.WholeCryptConfigured
			type dirNode struct {
				relDir string
				depth  int
			}
			queue := []dirNode{{relDir: "/", depth: 0}}
			visited := map[string]bool{"/": true}
			var driveErr error

			for len(queue) > 0 {
				if ctx.Err() != nil || totalFilesAtomic.Load() >= int64(opts.MaxFiles) {
					if totalFilesAtomic.Load() >= int64(opts.MaxFiles) {
						job.mu.Lock()
						job.dto.Truncated = true
						job.mu.Unlock()
					}
					break
				}
				cur := queue[0]
				queue = queue[1:]

				fullDirVFS := joinDriveVFSPath(binding.Mount.VFSPath, cur.relDir)
				if cur.relDir != "/" {
					inCrypt := isPathInCryptScope(cryptEnabled, scopePrefix, cur.relDir) || s.cfg.VFS.IsEncryptedPath(fullDirVFS)
					if inCrypt && (!opts.IncludeEncrypted || vaultLocked) {
						continue
					}
				}

				job.mu.Lock()
				job.dto.CurrentDrive = target.DriveName
				job.dto.CurrentPath = cur.relDir
				job.mu.Unlock()

				listCtx, listCancel := context.WithTimeout(ctx, dedupeListTimeout)
				entries, lErr := s.cfg.VFS.List(listCtx, fullDirVFS)
				listCancel()
				if lErr != nil {
					if cur.relDir == "/" {
						driveErr = lErr
					}
					continue
				}

				job.mu.Lock()
				job.dto.ScannedDirs++
				job.dto.DriveStatuses[driveIdx].ScannedDirs++
				job.mu.Unlock()

				localMatched := make([]DedupeFileDTO, 0, len(entries))
				var localScannedFiles int
				var localScannedBytes int64

				for _, ent := range entries {
					if ent.Name == "." || ent.Name == ".." {
						continue
					}
					relPath := normalizeBrowserVFSPath(driveRelPathFromVFS(binding.Mount.VFSPath, ent.Path))
					inCrypt := isPathInCryptScope(cryptEnabled, scopePrefix, relPath) || s.cfg.VFS.IsEncryptedPath(ent.Path)
					if inCrypt && (!opts.IncludeEncrypted || vaultLocked) {
						continue
					}
					if ent.IsDir {
						nextDepth := cur.depth + 1
						if nextDepth >= opts.MaxDepth {
							job.mu.Lock()
							job.dto.Truncated = true
							job.mu.Unlock()
							continue
						}
						if !visited[relPath] {
							visited[relPath] = true
							queue = append(queue, dirNode{relDir: relPath, depth: nextDepth})
						}
						continue
					}

					if ent.Size < 0 {
						continue
					}
					localScannedFiles++
					localScannedBytes += ent.Size

					if ent.Size == 0 && !opts.IncludeEmpty {
						continue
					}
					if ent.Size < opts.MinSizeBytes {
						continue
					}

					prevTotal := totalFilesAtomic.Add(1)
					if prevTotal > int64(opts.MaxFiles) {
						job.mu.Lock()
						job.dto.Truncated = true
						job.mu.Unlock()
						break
					}

					var modUnix int64
					if !ent.ModTime.IsZero() {
						modUnix = ent.ModTime.Unix()
					}
					localMatched = append(localMatched, DedupeFileDTO{
						DriveID:              target.DriveID,
						DriveName:            target.DriveName,
						DriveTitle:           target.DriveTitle,
						DriveLetter:          target.DriveLetter,
						Mounted:              target.Mounted,
						Path:                 relPath,
						Name:                 ent.Name,
						Size:                 ent.Size,
						ModTime:              modUnix,
						Category:             inferMediaCategory(ent.Name, false),
						Hash:                 strings.TrimSpace(ent.Hash),
						InCryptScope:         inCrypt,
						CanDelete:            target.CanDelete,
						DeleteDisabledReason: target.DeleteDisabledReason,
					})
				}

				if len(localMatched) > 0 {
					collectedMu.Lock()
					collected = append(collected, localMatched...)
					collectedMu.Unlock()
				}
				if localScannedFiles > 0 {
					job.mu.Lock()
					job.dto.ScannedFiles += localScannedFiles
					job.dto.ScannedBytes += localScannedBytes
					job.dto.DriveStatuses[driveIdx].ScannedFiles += localScannedFiles
					job.dto.DriveStatuses[driveIdx].ScannedBytes += localScannedBytes
					job.mu.Unlock()
				}
			}

			job.mu.Lock()
			if driveErr != nil {
				if ctx.Err() != nil {
					job.dto.DriveStatuses[driveIdx].Status = "skipped"
					job.dto.DriveStatuses[driveIdx].Reason = "扫描已取消"
				} else {
					job.dto.DriveStatuses[driveIdx].Status = "error"
					job.dto.DriveStatuses[driveIdx].Reason = driveErr.Error()
				}
			} else if ctx.Err() != nil {
				job.dto.DriveStatuses[driveIdx].Status = "skipped"
				job.dto.DriveStatuses[driveIdx].Reason = "扫描已取消"
			} else {
				job.dto.DriveStatuses[driveIdx].Status = "done"
			}
			job.dto.ScannedDrives++
			job.mu.Unlock()
		}(idx, tgt)
	}

	wg.Wait()

	collectedMu.Lock()
	groups := buildDedupeGroups(collected, opts.MatchMode)
	collectedMu.Unlock()

	job.mu.Lock()
	job.dto.Groups = groups
	recalcDedupeScanSummary(&job.dto)
	job.dto.FinishedAt = time.Now().Unix()
	job.dto.CurrentDrive = ""
	job.dto.CurrentPath = ""
	if errors.Is(ctx.Err(), context.Canceled) {
		job.dto.Status = "cancelled"
	} else if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		job.dto.Status = "completed"
		job.dto.Truncated = true
	} else {
		job.dto.Status = "completed"
	}
	job.mu.Unlock()
}

func (s *Server) findDedupeJob(scanID string) (*dedupeScanJob, bool) {
	s.dedupeMu.Lock()
	defer s.dedupeMu.Unlock()
	if s.dedupeScans == nil {
		return nil, false
	}
	id := strings.TrimSpace(scanID)
	if id == "" || id == "latest" {
		if s.latestDedupeID == "" {
			return nil, false
		}
		j, ok := s.dedupeScans[s.latestDedupeID]
		return j, ok
	}
	j, ok := s.dedupeScans[id]
	return j, ok
}

func (s *Server) handleGetLatestDedupeScan(w http.ResponseWriter, r *http.Request) {
	job, ok := s.findDedupeJob("latest")
	if !ok {
		writeJSON(w, http.StatusOK, emptyIdleDedupeScanDTO())
		return
	}
	writeJSON(w, http.StatusOK, job.snapshotDTO())
}

func (s *Server) handleGetDedupeScan(w http.ResponseWriter, r *http.Request, scanID string) {
	job, ok := s.findDedupeJob(scanID)
	if !ok {
		writeJSONError(w, http.StatusNotFound, "未找到指定的查重扫描记录")
		return
	}
	writeJSON(w, http.StatusOK, job.snapshotDTO())
}

func (s *Server) handleCancelDedupeScan(w http.ResponseWriter, r *http.Request, scanID string) {
	job, ok := s.findDedupeJob(scanID)
	if !ok {
		writeJSONError(w, http.StatusNotFound, "未找到指定的查重扫描记录")
		return
	}
	job.mu.Lock()
	cancel := job.cancel
	doneCh := job.doneCh
	job.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if doneCh != nil {
		select {
		case <-doneCh:
		case <-time.After(3 * time.Second):
		}
	}
	writeJSON(w, http.StatusOK, job.snapshotDTO())
}

func dedupeCleanTargetKey(driveID, relPath string) string {
	return strings.TrimSpace(driveID) + "\x00" + normalizeBrowserVFSPath(relPath)
}

func (s *Server) pruneCleanedFilesFromScan(scanID string, cleaned []DedupeCleanTarget) *DedupeScanDTO {
	if len(cleaned) == 0 {
		if job, ok := s.findDedupeJob(scanID); ok {
			snap := job.snapshotDTO()
			return &snap
		}
		return nil
	}
	job, ok := s.findDedupeJob(scanID)
	if !ok {
		return nil
	}
	removed := make(map[string]bool, len(cleaned))
	for _, it := range cleaned {
		removed[dedupeCleanTargetKey(it.DriveID, it.Path)] = true
	}

	job.mu.Lock()
	defer job.mu.Unlock()
	keptGroups := make([]DedupeGroupDTO, 0, len(job.dto.Groups))
	for _, grp := range job.dto.Groups {
		remFiles := make([]DedupeFileDTO, 0, len(grp.Files))
		for _, f := range grp.Files {
			if removed[dedupeCleanTargetKey(f.DriveID, f.Path)] {
				continue
			}
			remFiles = append(remFiles, f)
		}
		if len(remFiles) < 2 {
			continue
		}
		grp.Files = remFiles
		keptGroups = append(keptGroups, grp)
	}
	job.dto.Groups = keptGroups
	recalcDedupeScanSummary(&job.dto)
	snap := cloneDedupeScanDTO(job.dto)
	return &snap
}

func (s *Server) handleDedupeClean(w http.ResponseWriter, r *http.Request) {
	if s.cfg.VFS == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "虚拟文件系统尚未初始化")
		return
	}
	start := time.Now()
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Minute)
	defer cancel()

	var req DedupeCleanRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, dedupeMaxBodyBytes)).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "批量清理参数格式非法")
		return
	}

	if !s.isVFSDeleteAllowed(ctx) {
		msg := "云端删除保护开关默认关闭，请先在「设置 → 安全与保险箱」开启云端删除开关后再执行清理"
		s.RecordAuditEvent("", "dedupe", "dedupe_clean", "", time.Since(start), errs.ErrPermission, "delete_gate_disabled")
		writeJSONErrorWithCode(w, http.StatusForbidden, "delete_gate_disabled", msg)
		return
	}

	if len(req.Items) == 0 {
		writeJSONError(w, http.StatusBadRequest, "请选择至少一个待清理的文件副本")
		return
	}
	if len(req.Items) > dedupeCleanBatchLimit {
		writeJSONError(w, http.StatusBadRequest, fmt.Sprintf("单次批量清理最多支持 %d 个文件", dedupeCleanBatchLimit))
		return
	}
	if req.ConfirmCount != len(req.Items) {
		writeJSONError(w, http.StatusBadRequest, "待清理文件数量与二次确认数量不一致，请刷新页面后重试")
		return
	}
	if !strings.EqualFold(strings.TrimSpace(req.ConfirmText), "DELETE") {
		writeJSONError(w, http.StatusBadRequest, "请完整输入 DELETE 完成不可逆删除二次确认")
		return
	}

	dedupTargets := make([]DedupeCleanTarget, 0, len(req.Items))
	targetSet := make(map[string]bool, len(req.Items))
	for _, raw := range req.Items {
		did := strings.TrimSpace(raw.DriveID)
		if did == "" {
			writeJSONError(w, http.StatusBadRequest, "待清理条目的 drive_id 不能为空")
			return
		}
		if hasDotDotSegment(raw.Path) {
			writeJSONError(w, http.StatusBadRequest, "禁止云端路径越界访问 (..)")
			return
		}
		rel := normalizeBrowserVFSPath(raw.Path)
		if rel == "/" {
			writeJSONError(w, http.StatusBadRequest, "不能直接删除网盘根目录")
			return
		}
		k := dedupeCleanTargetKey(did, rel)
		if targetSet[k] {
			continue
		}
		targetSet[k] = true
		dedupTargets = append(dedupTargets, DedupeCleanTarget{DriveID: did, Path: rel})
	}

	if strings.TrimSpace(req.ScanID) != "" && !req.AllowDeleteAllInGroup {
		if job, ok := s.findDedupeJob(req.ScanID); ok {
			snap := job.snapshotDTO()
			for _, grp := range snap.Groups {
				allSelected := len(grp.Files) > 0
				for _, f := range grp.Files {
					if !targetSet[dedupeCleanTargetKey(f.DriveID, f.Path)] {
						allSelected = false
						break
					}
				}
				if allSelected {
					msg := fmt.Sprintf("安全校验拦截：文件组「%s」的所有副本均被勾选，请至少保留 1 个副本以免误清空全部备份", grp.Name)
					writeJSONErrorWithCode(w, http.StatusBadRequest, "would_delete_all_copies", msg)
					return
				}
			}
		}
	}

	bHex, _ := randomHex(4)
	if bHex == "" {
		bHex = strconv.FormatInt(time.Now().UnixNano(), 16)
	}
	batchID := "dedupe-" + bHex

	deletedRes := make([]DedupeCleanItemResult, 0, len(dedupTargets))
	failedRes := make([]DedupeCleanItemResult, 0)
	cleanedTargets := make([]DedupeCleanTarget, 0, len(dedupTargets))
	var freedBytes int64

	type driveCacheEntry struct {
		binding vfs.MountBinding
		name    string
		err     error
	}
	driveCache := make(map[string]driveCacheEntry)

	for _, tgt := range dedupTargets {
		cached, ok := driveCache[tgt.DriveID]
		if !ok {
			accPtr, tempMeta, rErr := s.resolveDriveTarget(ctx, tgt.DriveID)
			var dName string
			if tempMeta != nil {
				dName = strings.TrimSpace(tempMeta.Title)
			} else if accPtr != nil {
				dName = strings.TrimSpace(accPtr.Label)
				if dName == "" {
					dName = friendlyDriverTitle(accPtr.Driver)
				}
			}
			var binding vfs.MountBinding
			var bErr error
			if rErr != nil {
				bErr = rErr
			} else {
				binding, _, _, bErr = s.ensureDriveVFSBinding(ctx, tgt.DriveID)
			}
			cached = driveCacheEntry{binding: binding, name: dName, err: bErr}
			driveCache[tgt.DriveID] = cached
		}

		if cached.err != nil {
			failedRes = append(failedRes, DedupeCleanItemResult{
				DriveID:   tgt.DriveID,
				DriveName: cached.name,
				Path:      tgt.Path,
				OK:        false,
				Error:     cached.err.Error(),
				Code:      "bind_failed",
			})
			s.recordVFSOpLog(r.Context(), batchID, "delete", tgt.DriveID+":"+tgt.Path, "", cached.err, false)
			continue
		}

		fullVFS := joinDriveVFSPath(cached.binding.Mount.VFSPath, tgt.Path)
		if fullVFS == cached.binding.Mount.VFSPath {
			errMsg := "不能删除顶层网盘挂载点"
			failedRes = append(failedRes, DedupeCleanItemResult{
				DriveID:   tgt.DriveID,
				DriveName: cached.name,
				Path:      tgt.Path,
				OK:        false,
				Error:     errMsg,
				Code:      "mount_root_forbidden",
			})
			continue
		}

		if stCode, errCode, reason := s.checkVFSBindingPermission(ctx, cached.binding, "delete"); stCode != 0 {
			failedRes = append(failedRes, DedupeCleanItemResult{
				DriveID:   tgt.DriveID,
				DriveName: cached.name,
				Path:      tgt.Path,
				OK:        false,
				Error:     reason,
				Code:      errCode,
			})
			s.RecordAuditEvent(cached.binding.Mount.AccountID, "dedupe", "dedupe_clean", fullVFS, time.Since(start), errs.ErrPermission, errCode)
			s.recordVFSOpLog(r.Context(), batchID, "delete", fullVFS, "", errors.New(reason), false)
			continue
		}

		var fileSize int64
		statCtx, statCancel := context.WithTimeout(ctx, 20*time.Second)
		ent, stErr := s.cfg.VFS.Stat(statCtx, fullVFS)
		statCancel()
		if stErr != nil {
			failedRes = append(failedRes, DedupeCleanItemResult{
				DriveID:   tgt.DriveID,
				DriveName: cached.name,
				Path:      tgt.Path,
				OK:        false,
				Error:     stErr.Error(),
				Code:      "stat_failed",
			})
			s.recordVFSOpLog(r.Context(), batchID, "delete", fullVFS, "", stErr, false)
			continue
		}
		if ent.IsDir {
			errMsg := "去重清理仅允许删除文件副本，不支持直接删除目录"
			failedRes = append(failedRes, DedupeCleanItemResult{
				DriveID:   tgt.DriveID,
				DriveName: cached.name,
				Path:      tgt.Path,
				OK:        false,
				Error:     errMsg,
				Code:      "dir_not_allowed",
			})
			continue
		}
		fileSize = ent.Size

		delCtx, delCancel := context.WithTimeout(ctx, vfsMetaOpTimeout)
		remErr := s.cfg.VFS.Remove(delCtx, fullVFS)
		delCancel()
		s.RecordAuditEvent(cached.binding.Mount.AccountID, "dedupe", "dedupe_clean", fullVFS, time.Since(start), remErr, batchID)
		s.recordVFSOpLog(r.Context(), batchID, "delete", fullVFS, "", remErr, false)
		if remErr != nil {
			failedRes = append(failedRes, DedupeCleanItemResult{
				DriveID:   tgt.DriveID,
				DriveName: cached.name,
				Path:      tgt.Path,
				Size:      fileSize,
				OK:        false,
				Error:     remErr.Error(),
				Code:      "delete_failed",
			})
			continue
		}

		if s.cfg.Store != nil {
			_, _ = s.cfg.Store.DeleteFileIndexByPrefix(ctx, fullVFS)
		}
		freedBytes += fileSize
		cleanedTargets = append(cleanedTargets, tgt)
		deletedRes = append(deletedRes, DedupeCleanItemResult{
			DriveID:   tgt.DriveID,
			DriveName: cached.name,
			Path:      tgt.Path,
			Size:      fileSize,
			OK:        true,
		})
	}

	updatedScan := s.pruneCleanedFilesFromScan(req.ScanID, cleanedTargets)
	writeJSON(w, http.StatusOK, DedupeCleanResponse{
		OK:           len(failedRes) == 0,
		BatchID:      batchID,
		DeletedCount: len(deletedRes),
		FailedCount:  len(failedRes),
		FreedBytes:   freedBytes,
		Deleted:      deletedRes,
		Failed:       failedRes,
		Scan:         updatedScan,
	})
}
