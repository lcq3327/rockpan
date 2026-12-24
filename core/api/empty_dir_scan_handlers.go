package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	stdpath "path"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/lcq3327/rockpan/core/errs"
)

const (
	emptyDirDefaultMaxDepth = 16
	emptyDirMaxDepthLimit   = 32
	emptyDirDefaultMaxDirs  = 2000
	emptyDirMaxDirsCap      = 10000
	emptyDirMinDirsCap      = 50
	emptyDirMaxBodyBytes    = 256 * 1024
	emptyDirScanTimeout     = 15 * time.Minute
	emptyDirListTimeout     = 45 * time.Second
	emptyDirRetainScanLimit = 5
)

// EmptyDirScanRequest 描述按需云端实盘空目录扫描的参数。
type EmptyDirScanRequest struct {
	DriveIDs []string `json:"drive_ids"`
	MaxDepth int      `json:"max_depth"`
	MaxDirs  int      `json:"max_dirs"`
}

// EmptyDirDriveStatusDTO 记录单个网盘在实盘空目录扫描中的进度与状态。
type EmptyDirDriveStatusDTO struct {
	DriveID     string `json:"drive_id"`
	DriveName   string `json:"drive_name"`
	DriveTitle  string `json:"drive_title"`
	Status      string `json:"status"` // pending | scanning | done | skipped | error
	ScannedDirs int    `json:"scanned_dirs"`
	SkippedDirs int    `json:"skipped_dirs"`
	EmptyCount  int    `json:"empty_count"`
	Reason      string `json:"reason,omitempty"`
}

// EmptyDirItemDTO 表示经云端实时枚举确认的空目录（纯空目录或仅含已确认空子目录的级联空目录）。
type EmptyDirItemDTO struct {
	AccountID            string `json:"account_id"`
	DriveID              string `json:"drive_id"`
	DriveName            string `json:"drive_name"`
	DriveTitle           string `json:"drive_title"`
	DriveLetter          string `json:"drive_letter,omitempty"`
	Mounted              bool   `json:"mounted"`
	VFSPath              string `json:"vfs_path"`
	Path                 string `json:"path"`
	Name                 string `json:"name"`
	Depth                int    `json:"depth"`
	Kind                 string `json:"kind"` // leaf_empty | nested_empty
	EmptySubdirCount     int    `json:"empty_subdir_count"`
	CanDelete            bool   `json:"can_delete"`
	DeleteDisabledReason string `json:"delete_disabled_reason,omitempty"`
	VerifiedAt           int64  `json:"verified_at"`
}

// EmptyDirScanDTO 汇总一次按需云端实盘空目录扫描任务的状态、进度与已确认空目录清单。
type EmptyDirScanDTO struct {
	ID               string                   `json:"id"`
	Status           string                   `json:"status"` // idle | running | completed | cancelled | failed
	StartedAt        int64                    `json:"started_at"`
	FinishedAt       int64                    `json:"finished_at"`
	TotalDrives      int                      `json:"total_drives"`
	ScannedDrives    int                      `json:"scanned_drives"`
	ScannedDirs      int                      `json:"scanned_dirs"`
	SkippedDirs      int                      `json:"skipped_dirs"`
	EmptyCount       int                      `json:"empty_count"`
	LeafEmptyCount   int                      `json:"leaf_empty_count"`
	NestedEmptyCount int                      `json:"nested_empty_count"`
	CurrentDrive     string                   `json:"current_drive"`
	CurrentPath      string                   `json:"current_path"`
	Truncated        bool                     `json:"truncated"`
	DriveStatuses    []EmptyDirDriveStatusDTO `json:"drive_statuses"`
	Items            []EmptyDirItemDTO        `json:"items"`
}

type emptyDirScanJob struct {
	mu     sync.Mutex
	cancel context.CancelFunc
	doneCh chan struct{}
	dto    EmptyDirScanDTO
}

func (j *emptyDirScanJob) snapshotDTO() EmptyDirScanDTO {
	j.mu.Lock()
	defer j.mu.Unlock()
	cp := j.dto
	if j.dto.DriveStatuses != nil {
		cp.DriveStatuses = append([]EmptyDirDriveStatusDTO(nil), j.dto.DriveStatuses...)
	} else {
		cp.DriveStatuses = []EmptyDirDriveStatusDTO{}
	}
	if j.dto.Items != nil {
		cp.Items = append([]EmptyDirItemDTO(nil), j.dto.Items...)
	} else {
		cp.Items = []EmptyDirItemDTO{}
	}
	return cp
}

func emptyIdleEmptyDirScanDTO() EmptyDirScanDTO {
	return EmptyDirScanDTO{
		Status:        "idle",
		DriveStatuses: []EmptyDirDriveStatusDTO{},
		Items:         []EmptyDirItemDTO{},
	}
}

type normalizedEmptyDirScanOptions struct {
	DriveIDs []string
	MaxDepth int
	MaxDirs  int
}

func normalizeEmptyDirScanRequest(req EmptyDirScanRequest) (normalizedEmptyDirScanOptions, error) {
	maxDepth := req.MaxDepth
	if maxDepth <= 0 {
		maxDepth = emptyDirDefaultMaxDepth
	} else if maxDepth > emptyDirMaxDepthLimit {
		maxDepth = emptyDirMaxDepthLimit
	}
	maxDirs := req.MaxDirs
	if maxDirs <= 0 {
		maxDirs = emptyDirDefaultMaxDirs
	} else if maxDirs < emptyDirMinDirsCap {
		maxDirs = emptyDirMinDirsCap
	} else if maxDirs > emptyDirMaxDirsCap {
		maxDirs = emptyDirMaxDirsCap
	}

	seen := make(map[string]bool, len(req.DriveIDs))
	ids := make([]string, 0, len(req.DriveIDs))
	for _, raw := range req.DriveIDs {
		id := strings.TrimSpace(raw)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		ids = append(ids, id)
	}
	return normalizedEmptyDirScanOptions{
		DriveIDs: ids,
		MaxDepth: maxDepth,
		MaxDirs:  maxDirs,
	}, nil
}

func recalcEmptyDirScanSummary(dto *EmptyDirScanDTO) {
	if dto == nil {
		return
	}
	if dto.Items == nil {
		dto.Items = []EmptyDirItemDTO{}
	}
	if dto.DriveStatuses == nil {
		dto.DriveStatuses = []EmptyDirDriveStatusDTO{}
	}
	leaf, nested := 0, 0
	for _, it := range dto.Items {
		if it.Kind == "nested_empty" {
			nested++
		} else {
			leaf++
		}
	}
	dto.EmptyCount = len(dto.Items)
	dto.LeafEmptyCount = leaf
	dto.NestedEmptyCount = nested
}

func (s *Server) cancelAllEmptyDirScans() {
	if s == nil {
		return
	}
	s.emptyDirMu.Lock()
	jobs := make([]*emptyDirScanJob, 0, len(s.emptyDirScans))
	for _, j := range s.emptyDirScans {
		jobs = append(jobs, j)
	}
	s.emptyDirMu.Unlock()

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

func (s *Server) trimEmptyDirScanHistoryLocked(keepID string) {
	if len(s.emptyDirScans) <= emptyDirRetainScanLimit {
		return
	}
	type pair struct {
		id        string
		startedAt int64
		running   bool
	}
	items := make([]pair, 0, len(s.emptyDirScans))
	for id, j := range s.emptyDirScans {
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
		if len(s.emptyDirScans) <= emptyDirRetainScanLimit {
			break
		}
		if it.id == keepID || it.running {
			continue
		}
		delete(s.emptyDirScans, it.id)
	}
}

func (s *Server) findEmptyDirJob(scanID string) (*emptyDirScanJob, bool) {
	s.emptyDirMu.Lock()
	defer s.emptyDirMu.Unlock()
	if s.emptyDirScans == nil {
		return nil, false
	}
	id := strings.TrimSpace(scanID)
	if id == "" || id == "latest" {
		if s.latestEmptyDirID == "" {
			return nil, false
		}
		j, ok := s.emptyDirScans[s.latestEmptyDirID]
		return j, ok
	}
	j, ok := s.emptyDirScans[id]
	return j, ok
}

// pruneEmptyDirScanPaths 在空目录清理完成后，同步从最新扫描快照中移除已删除或实盘复核非空的目录，
// 并一并移除其祖先目录（避免非空父目录继续显示为级联空目录）与重算汇总统计。
func (s *Server) pruneEmptyDirScanPaths(deletedPaths, nonEmptyPaths map[string]bool) {
	if s == nil || (len(deletedPaths) == 0 && len(nonEmptyPaths) == 0) {
		return
	}
	invalidAncestors := make(map[string]bool)
	for p := range nonEmptyPaths {
		cur := stdpath.Dir(p)
		for cur != "/" && cur != "." && cur != "" {
			invalidAncestors[cur] = true
			next := stdpath.Dir(cur)
			if next == cur {
				break
			}
			cur = next
		}
	}

	s.emptyDirMu.Lock()
	job := s.emptyDirScans[s.latestEmptyDirID]
	s.emptyDirMu.Unlock()
	if job == nil {
		return
	}

	job.mu.Lock()
	defer job.mu.Unlock()
	if len(job.dto.Items) == 0 {
		return
	}
	kept := make([]EmptyDirItemDTO, 0, len(job.dto.Items))
	removedCountByDrive := make(map[string]int)
	for _, it := range job.dto.Items {
		if deletedPaths[it.VFSPath] || nonEmptyPaths[it.VFSPath] || invalidAncestors[it.VFSPath] {
			removedCountByDrive[it.DriveID]++
			continue
		}
		kept = append(kept, it)
	}
	job.dto.Items = kept
	for i := range job.dto.DriveStatuses {
		if dec := removedCountByDrive[job.dto.DriveStatuses[i].DriveID]; dec > 0 {
			nextCnt := job.dto.DriveStatuses[i].EmptyCount - dec
			if nextCnt < 0 {
				nextCnt = 0
			}
			job.dto.DriveStatuses[i].EmptyCount = nextCnt
		}
	}
	recalcEmptyDirScanSummary(&job.dto)
}

func (s *Server) handleStartEmptyDirScan(w http.ResponseWriter, r *http.Request) {
	if s.cfg.VFS == nil || s.cfg.Store == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "虚拟文件系统或存储服务尚未初始化")
		return
	}
	var req EmptyDirScanRequest
	if r.Body != nil {
		err := json.NewDecoder(io.LimitReader(r.Body, emptyDirMaxBodyBytes)).Decode(&req)
		if err != nil && !errors.Is(err, io.EOF) {
			writeJSONError(w, http.StatusBadRequest, "空目录扫描参数格式非法")
			return
		}
	}
	opts, err := normalizeEmptyDirScanRequest(req)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}

	reqCtx, reqCancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer reqCancel()

	// 严格禁止扫描加密保险箱（D-020），避免向清理清单暴露密区目录名或误删保险箱结构。
	targets, err := s.buildDedupeDriveTargets(reqCtx, normalizedDedupeScanOptions{
		DriveIDs:         opts.DriveIDs,
		IncludeEncrypted: false,
	})
	if err != nil {
		writeAPIStatusError(w, err)
		return
	}

	scanHex, hErr := randomHex(6)
	if hErr != nil {
		scanHex = strconv.FormatInt(time.Now().UnixNano(), 16)
	}
	scanID := "emptys-" + scanHex

	statuses := make([]EmptyDirDriveStatusDTO, len(targets))
	for i, tgt := range targets {
		st := "pending"
		if tgt.SkippedReason != "" {
			st = "skipped"
		}
		statuses[i] = EmptyDirDriveStatusDTO{
			DriveID:    tgt.DriveID,
			DriveName:  tgt.DriveName,
			DriveTitle: tgt.DriveTitle,
			Status:     st,
			Reason:     tgt.SkippedReason,
		}
	}

	scanCtx, scanCancel := context.WithTimeout(context.Background(), emptyDirScanTimeout)
	job := &emptyDirScanJob{
		cancel: scanCancel,
		doneCh: make(chan struct{}),
		dto: EmptyDirScanDTO{
			ID:            scanID,
			Status:        "running",
			StartedAt:     time.Now().Unix(),
			TotalDrives:   len(targets),
			DriveStatuses: statuses,
			Items:         []EmptyDirItemDTO{},
		},
	}

	// 若之前存在运行中的空目录扫描任务，先取消它避免并发争抢云盘接口配额。
	var prevJob *emptyDirScanJob
	s.emptyDirMu.Lock()
	if s.emptyDirScans == nil {
		s.emptyDirScans = make(map[string]*emptyDirScanJob)
	}
	if s.latestEmptyDirID != "" {
		if pj, ok := s.emptyDirScans[s.latestEmptyDirID]; ok {
			pj.mu.Lock()
			isRunning := pj.dto.Status == "running"
			pj.mu.Unlock()
			if isRunning {
				prevJob = pj
			}
		}
	}
	s.emptyDirScans[scanID] = job
	s.latestEmptyDirID = scanID
	s.trimEmptyDirScanHistoryLocked(scanID)
	s.emptyDirMu.Unlock()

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

	go s.runEmptyDirScanJob(scanCtx, job, targets, opts)

	writeJSON(w, http.StatusOK, job.snapshotDTO())
}

func (s *Server) runEmptyDirScanJob(ctx context.Context, job *emptyDirScanJob, targets []dedupeDriveTarget, opts normalizedEmptyDirScanOptions) {
	defer close(job.doneCh)
	defer func() {
		job.mu.Lock()
		if job.cancel != nil {
			job.cancel()
		}
		job.mu.Unlock()
	}()

	type scanDirNode struct {
		relPath        string
		vfsPath        string
		name           string
		depth          int
		listed         bool
		listFailed     bool
		hasFileOrOther bool
		childDirs      []string
		verifiedAt     int64
		confirmedEmpty bool
		emptySubCount  int
	}

	var collectedMu sync.Mutex
	var collected []EmptyDirItemDTO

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

			bindCtx, bindCancel := context.WithTimeout(ctx, emptyDirListTimeout)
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
			rootVFS := binding.Mount.VFSPath
			rootNode := &scanDirNode{
				relPath: "/",
				vfsPath: rootVFS,
				name:    "/",
				depth:   0,
			}
			nodes := map[string]*scanDirNode{"/": rootNode}
			queue := []*scanDirNode{rootNode}
			driveListed := 0
			driveSkipped := 0
			driveTruncated := false
			var driveErr error

			for len(queue) > 0 {
				if ctx.Err() != nil {
					break
				}
				if driveListed >= opts.MaxDirs {
					driveTruncated = true
					break
				}
				cur := queue[0]
				queue = queue[1:]

				if cur.relPath != "/" {
					if containsTrashPathSegment(cur.vfsPath) ||
						hasCryptArtifactVFSPath(cur.vfsPath) ||
						isPathInCryptScope(cryptEnabled, scopePrefix, cur.relPath) ||
						s.cfg.VFS.IsEncryptedPath(cur.vfsPath) {
						cur.hasFileOrOther = true
						driveSkipped++
						job.mu.Lock()
						job.dto.SkippedDirs++
						job.dto.DriveStatuses[driveIdx].SkippedDirs++
						job.mu.Unlock()
						continue
					}
				}

				job.mu.Lock()
				job.dto.CurrentDrive = target.DriveName
				job.dto.CurrentPath = cur.relPath
				job.mu.Unlock()

				// 每次枚举前强制穿透 VFS 与驱动对象节点缓存，确保依据实时云端目录真相判断。
				s.cfg.VFS.InvalidatePath(cur.vfsPath)

				listCtx, listCancel := context.WithTimeout(ctx, emptyDirListTimeout)
				entries, lErr := s.cfg.VFS.List(listCtx, cur.vfsPath)
				listCancel()
				if lErr != nil {
					cur.listFailed = true
					driveSkipped++
					job.mu.Lock()
					job.dto.SkippedDirs++
					job.dto.DriveStatuses[driveIdx].SkippedDirs++
					job.mu.Unlock()
					if cur.relPath == "/" {
						driveErr = lErr
					}
					continue
				}

				cur.listed = true
				cur.verifiedAt = time.Now().Unix()
				driveListed++
				job.mu.Lock()
				job.dto.ScannedDirs++
				job.dto.DriveStatuses[driveIdx].ScannedDirs++
				job.mu.Unlock()

				// 顺带以显式 is_dir 回写本层明文索引，自动修复历史缺失 is_dir 的脏记录。
				if s.cfg.Store != nil && s.isAutoIndexEnabled(ctx) && !isPathInCryptScope(cryptEnabled, scopePrefix, cur.relPath) {
					idxCtx, idxCancel := context.WithTimeout(ctx, 2*time.Second)
					_ = s.cfg.VFS.UpsertDirIndexIncremental(idxCtx, s.cfg.Store, cur.vfsPath, entries)
					idxCancel()
				}

				for _, ent := range entries {
					if ent.Name == "." || ent.Name == ".." {
						continue
					}
					if !ent.IsDir {
						cur.hasFileOrOther = true
						continue
					}

					relChild := normalizeBrowserVFSPath(driveRelPathFromVFS(rootVFS, ent.Path))
					childVFS := joinDriveVFSPath(rootVFS, relChild)
					if containsTrashPathSegment(childVFS) ||
						hasCryptArtifactVFSPath(childVFS) ||
						isPathInCryptScope(cryptEnabled, scopePrefix, relChild) ||
						s.cfg.VFS.IsEncryptedPath(childVFS) {
						// 含受保护回收站或加密子目录的父目录绝不判为空目录。
						cur.hasFileOrOther = true
						continue
					}

					cur.childDirs = append(cur.childDirs, relChild)
					nextDepth := cur.depth + 1
					if nextDepth > opts.MaxDepth {
						// 超过深度上限的子目录不再枚举：标记当前父目录不可判空，宁漏勿错。
						cur.hasFileOrOther = true
						driveTruncated = true
						continue
					}
					if _, exists := nodes[relChild]; !exists {
						childNode := &scanDirNode{
							relPath: relChild,
							vfsPath: childVFS,
							name:    ent.Name,
							depth:   nextDepth,
						}
						nodes[relChild] = childNode
						queue = append(queue, childNode)
					}
				}
			}

			if driveTruncated {
				job.mu.Lock()
				job.dto.Truncated = true
				job.mu.Unlock()
			}

			// 自底向上汇总：仅当自身已成功 List、无文件/受保护子项，且所有子目录均已确认空时才判定为空目录。
			ordered := make([]*scanDirNode, 0, len(nodes))
			for _, n := range nodes {
				ordered = append(ordered, n)
			}
			sort.Slice(ordered, func(i, j int) bool {
				if ordered[i].depth != ordered[j].depth {
					return ordered[i].depth > ordered[j].depth
				}
				return ordered[i].vfsPath < ordered[j].vfsPath
			})

			driveItems := make([]EmptyDirItemDTO, 0)
			if ctx.Err() == nil && driveErr == nil {
				for _, n := range ordered {
					if n.depth == 0 || !n.listed || n.listFailed || n.hasFileOrOther {
						continue
					}
					allChildrenEmpty := true
					subEmptyTotal := 0
					for _, childRel := range n.childDirs {
						cn := nodes[childRel]
						if cn == nil || !cn.confirmedEmpty {
							allChildrenEmpty = false
							break
						}
						subEmptyTotal += 1 + cn.emptySubCount
					}
					if !allChildrenEmpty {
						continue
					}
					n.confirmedEmpty = true
					n.emptySubCount = subEmptyTotal
					kind := "leaf_empty"
					if len(n.childDirs) > 0 {
						kind = "nested_empty"
					}
					driveItems = append(driveItems, EmptyDirItemDTO{
						AccountID:            target.DriveID,
						DriveID:              target.DriveID,
						DriveName:            target.DriveName,
						DriveTitle:           target.DriveTitle,
						DriveLetter:          target.DriveLetter,
						Mounted:              target.Mounted,
						VFSPath:              n.vfsPath,
						Path:                 n.relPath,
						Name:                 n.name,
						Depth:                n.depth,
						Kind:                 kind,
						EmptySubdirCount:     subEmptyTotal,
						CanDelete:            target.CanDelete,
						DeleteDisabledReason: target.DeleteDisabledReason,
						VerifiedAt:           n.verifiedAt,
					})
				}
			}

			if len(driveItems) > 0 {
				collectedMu.Lock()
				collected = append(collected, driveItems...)
				collectedMu.Unlock()
			}

			job.mu.Lock()
			job.dto.DriveStatuses[driveIdx].EmptyCount = len(driveItems)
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
				if driveTruncated {
					job.dto.DriveStatuses[driveIdx].Reason = "已达目录或深度上限（未枚举目录未纳入）"
				}
			}
			job.dto.ScannedDrives++
			job.mu.Unlock()
		}(idx, tgt)
	}

	wg.Wait()

	collectedMu.Lock()
	sort.Slice(collected, func(i, j int) bool {
		if collected[i].Depth != collected[j].Depth {
			return collected[i].Depth > collected[j].Depth
		}
		if collected[i].VFSPath != collected[j].VFSPath {
			return collected[i].VFSPath < collected[j].VFSPath
		}
		return collected[i].DriveID < collected[j].DriveID
	})
	items := collected
	collectedMu.Unlock()

	job.mu.Lock()
	job.dto.Items = items
	recalcEmptyDirScanSummary(&job.dto)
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

func (s *Server) handleGetLatestEmptyDirScan(w http.ResponseWriter, _ *http.Request) {
	job, ok := s.findEmptyDirJob("latest")
	if !ok {
		writeJSON(w, http.StatusOK, emptyIdleEmptyDirScanDTO())
		return
	}
	writeJSON(w, http.StatusOK, job.snapshotDTO())
}

func (s *Server) handleGetEmptyDirScan(w http.ResponseWriter, _ *http.Request, scanID string) {
	job, ok := s.findEmptyDirJob(scanID)
	if !ok {
		writeJSONError(w, errs.HTTPStatus(errs.ErrNotFound), "未找到指定的空目录扫描任务")
		return
	}
	writeJSON(w, http.StatusOK, job.snapshotDTO())
}

func (s *Server) handleCancelEmptyDirScan(w http.ResponseWriter, _ *http.Request, scanID string) {
	job, ok := s.findEmptyDirJob(scanID)
	if !ok {
		writeJSONError(w, errs.HTTPStatus(errs.ErrNotFound), "未找到指定的空目录扫描任务")
		return
	}
	job.mu.Lock()
	cancel := job.cancel
	doneCh := job.doneCh
	running := job.dto.Status == "running"
	job.mu.Unlock()
	if running && cancel != nil {
		cancel()
		if doneCh != nil {
			select {
			case <-doneCh:
			case <-time.After(3 * time.Second):
			}
		}
	}
	writeJSON(w, http.StatusOK, job.snapshotDTO())
}
