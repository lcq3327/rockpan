package xfer

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	stdpath "path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/guard"
	"github.com/lcq3327/rockpan/core/store"
	"github.com/lcq3327/rockpan/core/vfs"
)

const (
	SyncActionPush         = "push"
	SyncActionPull         = "pull"
	SyncActionMkdirLocal   = "mkdir_local"
	SyncActionMkdirRemote  = "mkdir_remote"
	SyncActionTrashLocal   = "trash_local"
	SyncActionTrashRemote  = "trash_remote"
	SyncActionDeleteLocal  = "delete_local"
	SyncActionDeleteRemote = "delete_remote"
	SyncActionConflictCopy = "conflict_copy"
	SyncActionSkip         = "skip"

	syncSmallFileHashThreshold = 4 * 1024 * 1024
	syncDefaultIdleTimeout     = 30 * time.Second
	syncMetaTimeout            = 45 * time.Second
	syncModTimeTolerance       = 2 * time.Second
)

// SyncEngineConfig 注入受控三方双向同步所需的存储、VFS、网络门控、回收站与删除保护开关。
type SyncEngineConfig struct {
	Store             *store.Store
	VFS               *vfs.VFS
	Engine            *Engine
	Trash             *vfs.TrashManager
	DeleteGateAllowed func(ctx context.Context, accountID string) bool
	NowFn             func() time.Time
}

// SyncPlanAction 描述单条相对路径在三方差异比对后的计划/执行动作（对齐 SyncPlanActionDTO）。
type SyncPlanAction struct {
	RelPath    string `json:"rel_path"`
	IsDir      bool   `json:"is_dir"`
	Action     string `json:"action"`
	Reason     string `json:"reason,omitempty"`
	LocalSize  int64  `json:"local_size,omitempty"`
	RemoteSize int64  `json:"remote_size,omitempty"`
}

// SyncRunReport 汇总单次双向同步 Dry-Run 或实盘执行统计（对齐 SyncRunReportDTO）。
type SyncRunReport struct {
	PairID         string           `json:"pair_id"`
	DryRun         bool             `json:"dry_run"`
	Pushed         int              `json:"pushed"`
	Pulled         int              `json:"pulled"`
	Trashed        int              `json:"trashed"`
	Deleted        int              `json:"deleted"`
	Conflicts      int              `json:"conflicts"`
	Skipped        int              `json:"skipped"`
	SkippedNetwork bool             `json:"skipped_network,omitempty"`
	Status         string           `json:"status,omitempty"`
	Summary        string           `json:"summary,omitempty"`
	Actions        []SyncPlanAction `json:"actions"`
	StartedAt      int64            `json:"started_at"`
	FinishedAt     int64            `json:"finished_at"`
}

type syncTreeNode struct {
	RelPath string
	IsDir   bool
	Size    int64
	ModTime time.Time
	Hash    string
}

type syncPlannedEntry struct {
	planAction     SyncPlanAction
	localNode      syncTreeNode
	hasLocal       bool
	remoteNode     syncTreeNode
	hasRemote      bool
	baseEntry      store.SyncStateEntry
	hasBase        bool
	refreshBase    bool
	deleteBase     bool
	isParentDir    bool
	conflictWinner string
}

type syncContextPaths struct {
	realLocalRoot    string
	remoteRoot       string
	binding          vfs.MountBinding
	remoteRootExists bool
	conflictPolicy   string
	deletePolicy     string
}

func (c SyncEngineConfig) now() time.Time {
	if c.NowFn != nil {
		return c.NowFn()
	}
	return time.Now()
}

func (c SyncEngineConfig) trashManager() *vfs.TrashManager {
	if c.Trash != nil {
		return c.Trash
	}
	if c.VFS != nil && c.Store != nil {
		return &vfs.TrashManager{
			VFS:   c.VFS,
			Store: c.Store,
			Now:   c.now,
		}
	}
	return nil
}

func (c SyncEngineConfig) isDeleteGateAllowed(ctx context.Context, accountID string) bool {
	if c.DeleteGateAllowed == nil {
		return false
	}
	return c.DeleteGateAllowed(ctx, accountID)
}

func isSyncWifiBlocked(eng *Engine) bool {
	if eng == nil {
		return false
	}
	if eng.IsWifiOnlyBlocked() {
		return true
	}
	pol := eng.GetNetworkPolicy()
	if pol.PausedByNetwork || pol.Metered {
		return true
	}
	nt := strings.ToLower(strings.TrimSpace(pol.NetworkType))
	return nt == "cellular" || nt == "mobile" || nt == "none" || nt == "offline"
}

func isSyncSkippedName(name string) bool {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return true
	}
	if trimmed == vfs.TrashDirName {
		return true
	}
	lower := strings.ToLower(trimmed)
	if strings.HasSuffix(lower, ".part") || strings.Contains(lower, ".conflict-") {
		return true
	}
	return false
}

func validateSyncPairAndRoots(ctx context.Context, cfg SyncEngineConfig, pair store.SyncPair, requireWritable bool) (syncContextPaths, error) {
	if cfg.VFS == nil {
		return syncContextPaths{}, errs.WrapWithDetail(errs.ErrNotSupported, "xfer", "bidir_sync", "nil_vfs", "虚拟文件系统尚未初始化", nil)
	}
	rawLocal := strings.TrimSpace(pair.LocalDir)
	if rawLocal == "" || hasPathDotDotSegment(rawLocal) {
		return syncContextPaths{}, errs.WrapWithDetail(errs.ErrNotSupported, "xfer", "bidir_sync", "invalid_local_dir", "本地同步目录不能为空或包含越界路径", nil)
	}
	cleanLocal := filepath.Clean(rawLocal)
	if !filepath.IsAbs(cleanLocal) || filepath.Dir(cleanLocal) == cleanLocal {
		return syncContextPaths{}, errs.WrapWithDetail(errs.ErrNotSupported, "xfer", "bidir_sync", "invalid_local_dir", "本地同步目录必须为非盘符根目录的绝对路径", nil)
	}

	fi, err := os.Stat(cleanLocal)
	if err != nil {
		if os.IsNotExist(err) {
			return syncContextPaths{}, errs.WrapWithDetail(errs.ErrNotFound, "xfer", "bidir_sync", "local_dir_not_found", "本地同步目录不存在", err)
		}
		if os.IsPermission(err) {
			return syncContextPaths{}, errs.WrapWithDetail(errs.ErrPermission, "xfer", "bidir_sync", "local_dir_permission", "无权访问本地同步目录", err)
		}
		return syncContextPaths{}, err
	}
	if !fi.IsDir() {
		return syncContextPaths{}, errs.WrapWithDetail(errs.ErrNotDir, "xfer", "bidir_sync", "local_not_dir", "本地同步路径必须是文件夹", nil)
	}
	realLocal, err := filepath.EvalSymlinks(cleanLocal)
	if err != nil {
		realLocal = cleanLocal
	}

	rawRemote := strings.TrimSpace(pair.RemoteDir)
	if rawRemote == "" || hasPathDotDotSegment(rawRemote) {
		return syncContextPaths{}, errs.WrapWithDetail(errs.ErrNotSupported, "xfer", "bidir_sync", "invalid_remote_dir", "远端同步目录不能为空或包含越界路径", nil)
	}
	remoteRoot := cleanCloudVFSPath(rawRemote)
	if remoteRoot == "/" {
		return syncContextPaths{}, errs.WrapWithDetail(errs.ErrNotSupported, "xfer", "bidir_sync", "invalid_remote_dir", "远端同步目录不能指向虚拟根目录 /", nil)
	}
	for _, seg := range strings.Split(strings.TrimPrefix(remoteRoot, "/"), "/") {
		if seg == vfs.TrashDirName {
			return syncContextPaths{}, errs.WrapWithDetail(errs.ErrPermission, "xfer", "bidir_sync", "trash_dir_forbidden", "远端同步目录不能指向回收站隐藏目录", nil)
		}
	}

	binding, _, err := cfg.VFS.Resolve(remoteRoot)
	if err != nil {
		return syncContextPaths{}, err
	}
	if cfg.VFS.IsEncryptedPath(remoteRoot) {
		return syncContextPaths{}, errs.WrapWithDetail(errs.ErrPermission, "xfer", "bidir_sync", "encrypted_scope_forbidden", "受控双向同步严格禁止直接同步私密保险箱加密作用域路径", nil)
	}
	if requireWritable && binding.Mount.ReadOnly {
		return syncContextPaths{}, errs.WrapWithDetail(errs.ErrPermission, binding.Driver.DriverName(), "bidir_sync", "read_only_mount", "目标网盘挂载点为只读模式，禁止执行双向同步写入", nil)
	}

	conflictPol := strings.ToLower(strings.TrimSpace(pair.ConflictPolicy))
	if conflictPol == "" {
		conflictPol = store.SyncConflictPolicyKeepBoth
	}
	if !store.IsValidSyncConflictPolicy(conflictPol) {
		return syncContextPaths{}, errs.WrapWithDetail(errs.ErrNotSupported, "xfer", "bidir_sync", "invalid_conflict_policy", "不支持的冲突策略: "+conflictPol, nil)
	}

	deletePol := strings.ToLower(strings.TrimSpace(pair.DeletePolicy))
	if deletePol == "" {
		deletePol = store.SyncDeletePolicyTrashOnly
	}
	if !store.IsValidSyncDeletePolicy(deletePol) {
		return syncContextPaths{}, errs.WrapWithDetail(errs.ErrNotSupported, "xfer", "bidir_sync", "invalid_delete_policy", "不支持的删除策略: "+deletePol, nil)
	}

	cfg.VFS.InvalidatePath(remoteRoot)
	metaCtx, cancel := context.WithTimeout(ctx, syncMetaTimeout)
	rootEnt, stErr := cfg.VFS.Stat(metaCtx, remoteRoot)
	cancel()
	remoteExists := true
	if stErr != nil {
		if errors.Is(stErr, errs.ErrNotFound) {
			remoteExists = false
		} else {
			return syncContextPaths{}, stErr
		}
	} else if !rootEnt.IsDir {
		return syncContextPaths{}, errs.WrapWithDetail(errs.ErrNotDir, "xfer", "bidir_sync", "remote_not_dir", "远端同步路径必须是文件夹", nil)
	}

	return syncContextPaths{
		realLocalRoot:    realLocal,
		remoteRoot:       remoteRoot,
		binding:          binding,
		remoteRootExists: remoteExists,
		conflictPolicy:   conflictPol,
		deletePolicy:     deletePol,
	}, nil
}

func scanSyncLocalTree(ctx context.Context, localRoot string, matcher *BackupIgnoreMatcher) (map[string]syncTreeNode, error) {
	nodes := make(map[string]syncTreeNode)
	err := filepath.WalkDir(localRoot, func(currPath string, d fs.DirEntry, wErr error) error {
		if wErr != nil {
			return wErr
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if d.Type()&os.ModeSymlink != 0 {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}

		rel, relErr := filepath.Rel(localRoot, currPath)
		if relErr != nil {
			return relErr
		}
		relSlash := vfs.CleanDiffRelPath(filepath.ToSlash(rel))
		if relSlash == "" {
			return nil
		}

		if isSyncSkippedName(d.Name()) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}

		if d.IsDir() {
			if matcher != nil && matcher.IsIgnored(relSlash, true) {
				return filepath.SkipDir
			}
			if matcher != nil {
				matcher.LoadDirGitignore(localRoot, relSlash)
			}
			fi, iErr := d.Info()
			if iErr != nil {
				return nil
			}
			nodes[relSlash] = syncTreeNode{
				RelPath: relSlash,
				IsDir:   true,
				ModTime: fi.ModTime(),
			}
			return nil
		}

		if matcher != nil && matcher.IsIgnored(relSlash, false) {
			return nil
		}
		fi, iErr := d.Info()
		if iErr != nil || fi.IsDir() {
			return nil
		}
		nodes[relSlash] = syncTreeNode{
			RelPath: relSlash,
			IsDir:   false,
			Size:    fi.Size(),
			ModTime: fi.ModTime(),
		}
		return nil
	})
	return nodes, err
}

func scanSyncRemoteTree(ctx context.Context, v *vfs.VFS, remoteRoot string, remoteExists bool, matcher *BackupIgnoreMatcher) (map[string]syncTreeNode, error) {
	nodes := make(map[string]syncTreeNode)
	if !remoteExists {
		return nodes, nil
	}

	type walkItem struct {
		vfsDir    string
		relPrefix string
	}
	queue := []walkItem{{vfsDir: remoteRoot, relPrefix: ""}}

	for len(queue) > 0 {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		cur := queue[0]
		queue = queue[1:]

		lsCtx, cancel := context.WithTimeout(ctx, syncMetaTimeout)
		entries, err := v.List(lsCtx, cur.vfsDir)
		cancel()
		if err != nil {
			return nil, err
		}

		for _, ent := range entries {
			if isSyncSkippedName(ent.Name) {
				continue
			}
			childVFS := stdpath.Join(cur.vfsDir, ent.Name)
			if v.IsEncryptedPath(childVFS) {
				// 加密作用域隔离：不扫描也不向下遍历受 Crypt 保护的远端子树。
				continue
			}
			rel := ent.Name
			if cur.relPrefix != "" {
				rel = cur.relPrefix + "/" + ent.Name
			}
			rel = vfs.CleanDiffRelPath(rel)
			if rel == "" {
				continue
			}
			if matcher != nil && matcher.IsIgnored(rel, ent.IsDir) {
				continue
			}

			size := ent.Size
			if ent.IsDir {
				size = 0
			}
			nodes[rel] = syncTreeNode{
				RelPath: rel,
				IsDir:   ent.IsDir,
				Size:    size,
				ModTime: ent.ModTime,
				Hash:    ent.Hash,
			}
			if ent.IsDir {
				queue = append(queue, walkItem{vfsDir: childVFS, relPrefix: rel})
			}
		}
	}
	return nodes, nil
}

func absTimeDiff(a, b time.Time) time.Duration {
	d := a.Sub(b)
	if d < 0 {
		return -d
	}
	return d
}

func isRecognizedSyncHash(raw string) bool {
	algo, hexVal := parseRemoteHash(raw)
	if hexVal == "" {
		return false
	}
	switch algo {
	case "sha256", "sha1", "md5":
		return true
	case "":
		return len(hexVal) == 64 || len(hexVal) == 40 || len(hexVal) == 32
	default:
		return false
	}
}

func compareHashStrings(leftRaw, rightRaw string) (same bool, comparable bool) {
	lAlg, lHex := parseRemoteHash(leftRaw)
	rAlg, rHex := parseRemoteHash(rightRaw)
	if lHex == "" || rHex == "" {
		return false, false
	}
	if lAlg == "" {
		switch len(lHex) {
		case 64:
			lAlg = "sha256"
		case 40:
			lAlg = "sha1"
		case 32:
			lAlg = "md5"
		}
	}
	if rAlg == "" {
		switch len(rHex) {
		case 64:
			rAlg = "sha256"
		case 40:
			rAlg = "sha1"
		case 32:
			rAlg = "md5"
		}
	}
	if lAlg == "" || rAlg == "" || lAlg != rAlg {
		return false, false
	}
	return lHex == rHex, true
}

func areLocalAndRemoteEqualByHash(ctx context.Context, localPath string, ln, rn syncTreeNode) bool {
	if ln.IsDir != rn.IsDir {
		return false
	}
	if ln.IsDir && rn.IsDir {
		return true
	}
	if !isRecognizedSyncHash(rn.Hash) || ln.Size != rn.Size {
		return false
	}
	hashes, err := computeLocalFileHashes(ctx, localPath, rn.Hash)
	if err != nil {
		return false
	}
	return hashesMatchRemote(hashes, rn.Hash)
}

func areLocalAndRemoteEqual(ctx context.Context, localPath string, ln, rn syncTreeNode) bool {
	if ln.IsDir != rn.IsDir {
		return false
	}
	if ln.IsDir && rn.IsDir {
		return true
	}
	if isRecognizedSyncHash(rn.Hash) {
		return areLocalAndRemoteEqualByHash(ctx, localPath, ln, rn)
	}
	if ln.Size != rn.Size {
		return false
	}
	if ln.ModTime.IsZero() || rn.ModTime.IsZero() {
		return false
	}
	return absTimeDiff(ln.ModTime, rn.ModTime) <= syncModTimeTolerance
}

func hasLocalChangedSinceBase(ctx context.Context, base store.SyncStateEntry, ln syncTreeNode, localPath string) bool {
	if base.IsDir != ln.IsDir {
		return true
	}
	if ln.IsDir {
		return false
	}
	if ln.Size != base.BaseSize {
		return true
	}
	mtimeSame := ln.ModTime.Unix() == base.BaseLocalMTime
	if base.BaseHash != "" && (!mtimeSame || ln.Size <= syncSmallFileHashThreshold) {
		hashes, err := computeLocalFileHashes(ctx, localPath, base.BaseHash)
		if err == nil {
			return !hashesMatchRemote(hashes, base.BaseHash)
		}
	}
	return !mtimeSame
}

func hasRemoteChangedSinceBase(base store.SyncStateEntry, rn syncTreeNode) bool {
	if base.IsDir != rn.IsDir {
		return true
	}
	if rn.IsDir {
		return false
	}
	if rn.Size != base.BaseSize {
		return true
	}
	if base.BaseHash != "" && rn.Hash != "" {
		if same, comparable := compareHashStrings(base.BaseHash, rn.Hash); comparable {
			return !same
		}
	}
	if base.BaseRemoteMTime > 0 && !rn.ModTime.IsZero() {
		return rn.ModTime.Unix() != base.BaseRemoteMTime
	}
	return (base.BaseRemoteMTime == 0) != rn.ModTime.IsZero()
}

func buildSyncPlan(
	ctx context.Context,
	cfg SyncEngineConfig,
	pair store.SyncPair,
	paths syncContextPaths,
) (SyncRunReport, []syncPlannedEntry, error) {
	now := cfg.now()
	report := SyncRunReport{
		PairID:    pair.ID,
		Actions:   []SyncPlanAction{},
		StartedAt: now.Unix(),
	}

	baseMap := make(map[string]store.SyncStateEntry)
	if cfg.Store != nil && strings.TrimSpace(pair.ID) != "" {
		states, err := cfg.Store.ListSyncStates(ctx, pair.ID)
		if err != nil {
			return SyncRunReport{}, nil, err
		}
		for _, st := range states {
			norm := vfs.CleanDiffRelPath(st.RelPath)
			if norm == "" {
				continue
			}
			st.RelPath = norm
			baseMap[norm] = st
		}
	}

	matcher := NewBackupIgnoreMatcherForDir(paths.realLocalRoot, pair.IgnoreRules)
	localNodes, err := scanSyncLocalTree(ctx, paths.realLocalRoot, matcher)
	if err != nil {
		return SyncRunReport{}, nil, err
	}
	remoteNodes, err := scanSyncRemoteTree(ctx, cfg.VFS, paths.remoteRoot, paths.remoteRootExists, matcher)
	if err != nil {
		return SyncRunReport{}, nil, err
	}

	allRelSet := make(map[string]struct{}, len(baseMap)+len(localNodes)+len(remoteNodes))
	for k := range baseMap {
		allRelSet[k] = struct{}{}
	}
	for k := range localNodes {
		allRelSet[k] = struct{}{}
	}
	for k := range remoteNodes {
		allRelSet[k] = struct{}{}
	}

	allRels := make([]string, 0, len(allRelSet))
	for k := range allRelSet {
		allRels = append(allRels, k)
	}
	sort.Strings(allRels)

	gateAllowed := cfg.isDeleteGateAllowed(ctx, pair.AccountID)
	planned := make([]syncPlannedEntry, 0, len(allRels))

	for _, rel := range allRels {
		base, inBase := baseMap[rel]
		ln, inLocal := localNodes[rel]
		rn, inRemote := remoteNodes[rel]
		localPath := filepath.Join(paths.realLocalRoot, filepath.FromSlash(rel))

		item := syncPlannedEntry{
			localNode:  ln,
			hasLocal:   inLocal,
			remoteNode: rn,
			hasRemote:  inRemote,
			baseEntry:  base,
			hasBase:    inBase,
		}

		// 检查是否已被规则忽略且本地/远端仍留有基线记录：若被忽略，清理陈旧基线并不做同步操作。
		if !inLocal && !inRemote {
			if inBase {
				item.deleteBase = true
				planned = append(planned, item)
			}
			continue
		}

		switch {
		case !inBase && inLocal && !inRemote:
			if ln.IsDir {
				item.planAction = SyncPlanAction{RelPath: rel, IsDir: true, Action: SyncActionMkdirRemote, Reason: "local_only"}
			} else {
				item.planAction = SyncPlanAction{RelPath: rel, IsDir: false, Action: SyncActionPush, Reason: "local_only", LocalSize: ln.Size}
				report.Pushed++
			}

		case !inBase && !inLocal && inRemote:
			if rn.IsDir {
				item.planAction = SyncPlanAction{RelPath: rel, IsDir: true, Action: SyncActionMkdirLocal, Reason: "remote_only"}
			} else {
				item.planAction = SyncPlanAction{RelPath: rel, IsDir: false, Action: SyncActionPull, Reason: "remote_only", RemoteSize: rn.Size}
				report.Pulled++
			}

		case !inBase && inLocal && inRemote:
			if ln.IsDir && rn.IsDir {
				item.refreshBase = true
				item.isParentDir = true
			} else if !ln.IsDir && !rn.IsDir && areLocalAndRemoteEqual(ctx, localPath, ln, rn) {
				item.planAction = SyncPlanAction{RelPath: rel, IsDir: false, Action: SyncActionSkip, Reason: "identical", LocalSize: ln.Size, RemoteSize: rn.Size}
				item.refreshBase = true
				report.Skipped++
			} else if ln.IsDir != rn.IsDir {
				item.planAction = SyncPlanAction{RelPath: rel, IsDir: ln.IsDir, Action: SyncActionSkip, Reason: "type_mismatch", LocalSize: ln.Size, RemoteSize: rn.Size}
				report.Skipped++
			} else {
				applyConflictDecision(&item, &report, paths.conflictPolicy, rel, ln.Size, rn.Size, "both_created")
			}

		case inBase && inLocal && inRemote:
			if ln.IsDir && rn.IsDir {
				item.isParentDir = true
			} else if ln.IsDir != rn.IsDir {
				item.planAction = SyncPlanAction{RelPath: rel, IsDir: ln.IsDir, Action: SyncActionSkip, Reason: "type_mismatch", LocalSize: ln.Size, RemoteSize: rn.Size}
				report.Skipped++
			} else {
				localChanged := hasLocalChangedSinceBase(ctx, base, ln, localPath)
				remoteChanged := hasRemoteChangedSinceBase(base, rn)
				switch {
				case !localChanged && !remoteChanged:
					item.planAction = SyncPlanAction{RelPath: rel, IsDir: false, Action: SyncActionSkip, Reason: "unchanged", LocalSize: ln.Size, RemoteSize: rn.Size}
					report.Skipped++
				case areLocalAndRemoteEqualByHash(ctx, localPath, ln, rn):
					item.planAction = SyncPlanAction{RelPath: rel, IsDir: false, Action: SyncActionSkip, Reason: "identical", LocalSize: ln.Size, RemoteSize: rn.Size}
					item.refreshBase = true
					report.Skipped++
				case localChanged && !remoteChanged:
					item.planAction = SyncPlanAction{RelPath: rel, IsDir: false, Action: SyncActionPush, Reason: "local_modified", LocalSize: ln.Size, RemoteSize: rn.Size}
					report.Pushed++
				case !localChanged && remoteChanged:
					item.planAction = SyncPlanAction{RelPath: rel, IsDir: false, Action: SyncActionPull, Reason: "remote_modified", LocalSize: ln.Size, RemoteSize: rn.Size}
					report.Pulled++
				default:
					applyConflictDecision(&item, &report, paths.conflictPolicy, rel, ln.Size, rn.Size, "both_modified")
				}
			}

		case inBase && !inLocal && inRemote:
			// 本地删除而远端存在：若远端同时发生更新且非 local_wins，则优先保留远端更新防止静默丢数据。
			if !rn.IsDir && hasRemoteChangedSinceBase(base, rn) && paths.conflictPolicy != store.SyncConflictPolicyLocalWins {
				item.planAction = SyncPlanAction{RelPath: rel, IsDir: false, Action: SyncActionPull, Reason: "remote_modified_while_local_deleted", RemoteSize: rn.Size}
				report.Pulled++
			} else {
				applyUnilateralDeleteDecision(&item, &report, paths.deletePolicy, gateAllowed, true, rel, rn.IsDir, rn.Size)
			}

		case inBase && inLocal && !inRemote:
			// 远端删除而本地存在：若本地同时发生更新且非 remote_wins，则优先保留本地更新防止静默丢数据。
			if !ln.IsDir && hasLocalChangedSinceBase(ctx, base, ln, localPath) && paths.conflictPolicy != store.SyncConflictPolicyRemoteWins {
				item.planAction = SyncPlanAction{RelPath: rel, IsDir: false, Action: SyncActionPush, Reason: "local_modified_while_remote_deleted", LocalSize: ln.Size}
				report.Pushed++
			} else {
				applyUnilateralDeleteDecision(&item, &report, paths.deletePolicy, gateAllowed, false, rel, ln.IsDir, ln.Size)
			}
		}

		if item.planAction.Action != "" {
			report.Actions = append(report.Actions, item.planAction)
		}
		planned = append(planned, item)
	}

	report.FinishedAt = cfg.now().Unix()
	report.Status = "ok"
	if report.Conflicts > 0 {
		report.Status = "conflict"
	}
	report.Summary = formatSyncRunSummary(report)
	return report, planned, nil
}

func applyConflictDecision(
	item *syncPlannedEntry,
	report *SyncRunReport,
	conflictPolicy, rel string,
	localSize, remoteSize int64,
	reason string,
) {
	switch conflictPolicy {
	case store.SyncConflictPolicyLocalWins:
		item.planAction = SyncPlanAction{
			RelPath:    rel,
			IsDir:      false,
			Action:     SyncActionPush,
			Reason:     "conflict_local_wins",
			LocalSize:  localSize,
			RemoteSize: remoteSize,
		}
		item.conflictWinner = store.SyncConflictSideLocal
		report.Pushed++
	case store.SyncConflictPolicyRemoteWins:
		item.planAction = SyncPlanAction{
			RelPath:    rel,
			IsDir:      false,
			Action:     SyncActionPull,
			Reason:     "conflict_remote_wins",
			LocalSize:  localSize,
			RemoteSize: remoteSize,
		}
		item.conflictWinner = store.SyncConflictSideRemote
		report.Pulled++
	default:
		item.planAction = SyncPlanAction{
			RelPath:    rel,
			IsDir:      false,
			Action:     SyncActionConflictCopy,
			Reason:     reason,
			LocalSize:  localSize,
			RemoteSize: remoteSize,
		}
		report.Conflicts++
	}
}

func applyUnilateralDeleteDecision(
	item *syncPlannedEntry,
	report *SyncRunReport,
	deletePolicy string,
	gateAllowed bool,
	localWasDeleted bool,
	rel string,
	isDir bool,
	survivingSize int64,
) {
	switch deletePolicy {
	case store.SyncDeletePolicyNeverDelete:
		if localWasDeleted {
			if isDir {
				item.planAction = SyncPlanAction{RelPath: rel, IsDir: true, Action: SyncActionMkdirLocal, Reason: "never_delete_restore_local"}
			} else {
				item.planAction = SyncPlanAction{RelPath: rel, IsDir: false, Action: SyncActionPull, Reason: "never_delete_restore_local", RemoteSize: survivingSize}
				report.Pulled++
			}
		} else {
			if isDir {
				item.planAction = SyncPlanAction{RelPath: rel, IsDir: true, Action: SyncActionMkdirRemote, Reason: "never_delete_restore_remote"}
			} else {
				item.planAction = SyncPlanAction{RelPath: rel, IsDir: false, Action: SyncActionPush, Reason: "never_delete_restore_remote", LocalSize: survivingSize}
				report.Pushed++
			}
		}

	case store.SyncDeletePolicyPropagateDelete:
		if !gateAllowed {
			item.planAction = SyncPlanAction{
				RelPath:    rel,
				IsDir:      isDir,
				Action:     SyncActionSkip,
				Reason:     "delete_gate_disabled",
				LocalSize:  item.localNode.Size,
				RemoteSize: item.remoteNode.Size,
			}
			report.Skipped++
			return
		}
		if localWasDeleted {
			item.planAction = SyncPlanAction{RelPath: rel, IsDir: isDir, Action: SyncActionDeleteRemote, Reason: "local_deleted", RemoteSize: survivingSize}
			if !isDir {
				report.Deleted++
			}
		} else {
			item.planAction = SyncPlanAction{RelPath: rel, IsDir: isDir, Action: SyncActionDeleteLocal, Reason: "remote_deleted", LocalSize: survivingSize}
			if !isDir {
				report.Deleted++
			}
		}

	default: // trash_only
		if localWasDeleted {
			item.planAction = SyncPlanAction{RelPath: rel, IsDir: isDir, Action: SyncActionTrashRemote, Reason: "local_deleted", RemoteSize: survivingSize}
			if !isDir {
				report.Trashed++
			}
		} else {
			item.planAction = SyncPlanAction{RelPath: rel, IsDir: isDir, Action: SyncActionTrashLocal, Reason: "remote_deleted", LocalSize: survivingSize}
			if !isDir {
				report.Trashed++
			}
		}
	}
}

func formatSyncRunSummary(rep SyncRunReport) string {
	return fmt.Sprintf("推送 %d，拉取 %d，移入回收站 %d，物理删除 %d，冲突副本 %d，跳过 %d",
		rep.Pushed, rep.Pulled, rep.Trashed, rep.Deleted, rep.Conflicts, rep.Skipped)
}

// PlanBidirSync 执行只读三方比对（Dry-Run），返回计划动作明细且不修改本地、远端或数据库状态。
func PlanBidirSync(ctx context.Context, cfg SyncEngineConfig, pair store.SyncPair) (SyncRunReport, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	paths, err := validateSyncPairAndRoots(ctx, cfg, pair, false)
	if err != nil {
		return SyncRunReport{}, err
	}
	rep, _, err := buildSyncPlan(ctx, cfg, pair, paths)
	if err != nil {
		return SyncRunReport{}, err
	}
	rep.DryRun = true
	return rep, nil
}

// ExecuteBidirSync 执行受控三方双向同步：按计划分阶段落地目录、传输、软删/门控删、冲突副本留存与基线/台账更新。
func ExecuteBidirSync(ctx context.Context, cfg SyncEngineConfig, pair store.SyncPair) (SyncRunReport, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if pair.WifiOnly && cfg.Engine != nil && isSyncWifiBlocked(cfg.Engine) {
		nowTS := cfg.now().Unix()
		rep := SyncRunReport{
			PairID:         pair.ID,
			DryRun:         false,
			SkippedNetwork: true,
			Status:         "skipped_network",
			Summary:        "skipped_network: 当前非 Wi-Fi 网络，已按仅 Wi-Fi 策略跳过本次双向同步",
			Actions:        []SyncPlanAction{},
			StartedAt:      nowTS,
			FinishedAt:     nowTS,
		}
		if cfg.Store != nil && strings.TrimSpace(pair.ID) != "" {
			_ = cfg.Store.UpdateSyncPairRunStatus(ctx, pair.ID, nowTS, rep.Status, rep.Summary)
		}
		return rep, nil
	}

	paths, err := validateSyncPairAndRoots(ctx, cfg, pair, true)
	if err != nil {
		return SyncRunReport{}, err
	}
	if !paths.remoteRootExists {
		if mkErr := ensureVFSDirAll(ctx, cfg.VFS, paths.remoteRoot); mkErr != nil {
			return SyncRunReport{}, mkErr
		}
		paths.remoteRootExists = true
	}

	rep, planned, err := buildSyncPlan(ctx, cfg, pair, paths)
	if err != nil {
		return SyncRunReport{}, err
	}
	rep.DryRun = false

	batchID := newXferID("sync")
	var opLogs []store.OpLog
	appendOpLog := func(srcPath, dstPath, status, errMsg string) {
		if cfg.Store == nil {
			return
		}
		opLogs = append(opLogs, store.OpLog{
			BatchID: batchID,
			OpType:  "sync",
			SrcPath: srcPath,
			DstPath: dstPath,
			Status:  status,
			ErrMsg:  errMsg,
			TS:      cfg.now().Unix(),
		})
	}

	// Phase 0: 清理已双边不存在的陈旧基线，或刷新已存在目录/一致文件的基线
	for _, it := range planned {
		if it.deleteBase && cfg.Store != nil && pair.ID != "" {
			_ = cfg.Store.DeleteSyncState(ctx, pair.ID, it.planAction.RelPath)
			continue
		}
		if it.refreshBase && cfg.Store != nil && pair.ID != "" {
			if it.isParentDir || it.localNode.IsDir {
				_ = upsertSyncDirState(ctx, cfg, pair.ID, it.localNode.RelPath, it.planAction.Action)
			} else {
				localPath := filepath.Join(paths.realLocalRoot, filepath.FromSlash(it.localNode.RelPath))
				_ = upsertSyncFileStateFromNodes(ctx, cfg, pair.ID, it.localNode.RelPath, localPath, it.localNode, it.remoteNode, SyncActionSkip)
			}
		}
	}

	// Phase 1: 浅层优先创建目录（mkdir_remote / mkdir_local）
	var dirCreates []syncPlannedEntry
	var dirDeletes []syncPlannedEntry
	var fileActions []syncPlannedEntry
	for _, it := range planned {
		switch it.planAction.Action {
		case SyncActionMkdirRemote, SyncActionMkdirLocal:
			dirCreates = append(dirCreates, it)
		case SyncActionTrashLocal, SyncActionTrashRemote, SyncActionDeleteLocal, SyncActionDeleteRemote:
			if it.planAction.IsDir {
				dirDeletes = append(dirDeletes, it)
			} else {
				fileActions = append(fileActions, it)
			}
		case SyncActionPush, SyncActionPull, SyncActionConflictCopy:
			fileActions = append(fileActions, it)
		}
	}

	sort.Slice(dirCreates, func(i, j int) bool {
		di := strings.Count(dirCreates[i].planAction.RelPath, "/")
		dj := strings.Count(dirCreates[j].planAction.RelPath, "/")
		if di != dj {
			return di < dj
		}
		return dirCreates[i].planAction.RelPath < dirCreates[j].planAction.RelPath
	})

	for _, dc := range dirCreates {
		rel := dc.planAction.RelPath
		if dc.planAction.Action == SyncActionMkdirRemote {
			remoteDir := stdpath.Join(paths.remoteRoot, rel)
			if mkErr := ensureVFSDirAll(ctx, cfg.VFS, remoteDir); mkErr != nil {
				appendOpLog(filepath.Join(paths.realLocalRoot, filepath.FromSlash(rel)), remoteDir, store.OpLogStatusFailed, mkErr.Error())
				flushSyncOpLogs(ctx, cfg.Store, opLogs)
				return rep, mkErr
			}
			_ = upsertSyncDirState(ctx, cfg, pair.ID, rel, SyncActionMkdirRemote)
			appendOpLog(filepath.Join(paths.realLocalRoot, filepath.FromSlash(rel)), remoteDir, store.OpLogStatusOK, "")
		} else {
			localDir := filepath.Join(paths.realLocalRoot, filepath.FromSlash(rel))
			if mkErr := os.MkdirAll(localDir, 0o755); mkErr != nil {
				appendOpLog(stdpath.Join(paths.remoteRoot, rel), localDir, store.OpLogStatusFailed, mkErr.Error())
				flushSyncOpLogs(ctx, cfg.Store, opLogs)
				return rep, mkErr
			}
			_ = upsertSyncDirState(ctx, cfg, pair.ID, rel, SyncActionMkdirLocal)
			appendOpLog(stdpath.Join(paths.remoteRoot, rel), localDir, store.OpLogStatusOK, "")
		}
	}

	// Phase 2: 执行全部文件级动作（push / pull / conflict_copy / trash / delete）
	for _, fa := range fileActions {
		if err := ctx.Err(); err != nil {
			flushSyncOpLogs(ctx, cfg.Store, opLogs)
			return rep, err
		}
		rel := fa.planAction.RelPath
		localPath := filepath.Join(paths.realLocalRoot, filepath.FromSlash(rel))
		remotePath := stdpath.Join(paths.remoteRoot, rel)

		switch fa.planAction.Action {
		case SyncActionPush:
			if err := syncPushFile(ctx, cfg, pair.ID, rel, localPath, remotePath, SyncActionPush); err != nil {
				appendOpLog(localPath, remotePath, store.OpLogStatusFailed, err.Error())
				flushSyncOpLogs(ctx, cfg.Store, opLogs)
				return rep, err
			}
			detail := ""
			if fa.conflictWinner != "" {
				detail = "conflict_policy=local_wins"
			}
			appendOpLog(localPath, remotePath, store.OpLogStatusOK, detail)

		case SyncActionPull:
			if err := syncPullFile(ctx, cfg, pair.ID, rel, remotePath, localPath, SyncActionPull); err != nil {
				appendOpLog(remotePath, localPath, store.OpLogStatusFailed, err.Error())
				flushSyncOpLogs(ctx, cfg.Store, opLogs)
				return rep, err
			}
			detail := ""
			if fa.conflictWinner != "" {
				detail = "conflict_policy=remote_wins"
			}
			appendOpLog(remotePath, localPath, store.OpLogStatusOK, detail)

		case SyncActionConflictCopy:
			conflictRel, err := executeKeepBothConflictCopy(ctx, cfg, pair, paths, rel, localPath, remotePath, fa.planAction.Reason)
			if err != nil {
				appendOpLog(localPath, remotePath, store.OpLogStatusFailed, err.Error())
				flushSyncOpLogs(ctx, cfg.Store, opLogs)
				return rep, err
			}
			appendOpLog(localPath, filepath.Join(paths.realLocalRoot, filepath.FromSlash(conflictRel)), store.OpLogStatusOK, "conflict_copy:"+fa.planAction.Reason)

		case SyncActionTrashLocal:
			trashDst, err := moveLocalPathToTrash(paths.realLocalRoot, localPath, cfg.now())
			if err != nil {
				appendOpLog(localPath, trashDst, store.OpLogStatusFailed, err.Error())
				flushSyncOpLogs(ctx, cfg.Store, opLogs)
				return rep, err
			}
			if cfg.Store != nil && pair.ID != "" {
				_ = cfg.Store.DeleteSyncState(ctx, pair.ID, rel)
			}
			appendOpLog(localPath, trashDst, store.OpLogStatusOK, "trash_local")

		case SyncActionTrashRemote:
			trashView, err := softDeleteRemotePath(ctx, cfg, remotePath)
			if err != nil && !errors.Is(err, errs.ErrNotFound) {
				appendOpLog(remotePath, "", store.OpLogStatusFailed, err.Error())
				flushSyncOpLogs(ctx, cfg.Store, opLogs)
				return rep, err
			}
			if cfg.Store != nil && pair.ID != "" {
				_ = cfg.Store.DeleteSyncState(ctx, pair.ID, rel)
			}
			appendOpLog(remotePath, trashView.TrashVFSPath, store.OpLogStatusOK, "trash_remote")

		case SyncActionDeleteLocal:
			if err := os.RemoveAll(localPath); err != nil && !os.IsNotExist(err) {
				appendOpLog(localPath, "", store.OpLogStatusFailed, err.Error())
				flushSyncOpLogs(ctx, cfg.Store, opLogs)
				return rep, err
			}
			if cfg.Store != nil && pair.ID != "" {
				_ = cfg.Store.DeleteSyncState(ctx, pair.ID, rel)
			}
			appendOpLog(localPath, "", store.OpLogStatusOK, "delete_local")

		case SyncActionDeleteRemote:
			rmCtx, rmCancel := context.WithTimeout(ctx, syncMetaTimeout)
			err := cfg.VFS.Remove(rmCtx, remotePath)
			rmCancel()
			if err != nil && !errors.Is(err, errs.ErrNotFound) {
				appendOpLog(remotePath, "", store.OpLogStatusFailed, err.Error())
				flushSyncOpLogs(ctx, cfg.Store, opLogs)
				return rep, err
			}
			if cfg.Store != nil && pair.ID != "" {
				_ = cfg.Store.DeleteSyncState(ctx, pair.ID, rel)
			}
			appendOpLog(remotePath, "", store.OpLogStatusOK, "delete_remote")
		}
	}

	// Phase 3: 深层优先清理空置目录
	sort.Slice(dirDeletes, func(i, j int) bool {
		di := strings.Count(dirDeletes[i].planAction.RelPath, "/")
		dj := strings.Count(dirDeletes[j].planAction.RelPath, "/")
		if di != dj {
			return di > dj
		}
		return dirDeletes[i].planAction.RelPath > dirDeletes[j].planAction.RelPath
	})

	for _, dd := range dirDeletes {
		rel := dd.planAction.RelPath
		localDir := filepath.Join(paths.realLocalRoot, filepath.FromSlash(rel))
		remoteDir := stdpath.Join(paths.remoteRoot, rel)

		switch dd.planAction.Action {
		case SyncActionTrashLocal, SyncActionDeleteLocal:
			entries, rdErr := os.ReadDir(localDir)
			if rdErr != nil {
				if os.IsNotExist(rdErr) && cfg.Store != nil && pair.ID != "" {
					_ = cfg.Store.DeleteSyncState(ctx, pair.ID, rel)
				}
				continue
			}
			if len(entries) > 0 {
				continue
			}
			if dd.planAction.Action == SyncActionTrashLocal {
				_, _ = moveLocalPathToTrash(paths.realLocalRoot, localDir, cfg.now())
			} else {
				_ = os.Remove(localDir)
			}
			if cfg.Store != nil && pair.ID != "" {
				_ = cfg.Store.DeleteSyncState(ctx, pair.ID, rel)
			}

		case SyncActionTrashRemote, SyncActionDeleteRemote:
			lsCtx, lsCancel := context.WithTimeout(ctx, syncMetaTimeout)
			entries, lsErr := cfg.VFS.List(lsCtx, remoteDir)
			lsCancel()
			if lsErr != nil {
				if errors.Is(lsErr, errs.ErrNotFound) && cfg.Store != nil && pair.ID != "" {
					_ = cfg.Store.DeleteSyncState(ctx, pair.ID, rel)
				}
				continue
			}
			if len(entries) > 0 {
				continue
			}
			if dd.planAction.Action == SyncActionTrashRemote {
				if _, err := softDeleteRemotePath(ctx, cfg, remoteDir); err != nil && !errors.Is(err, errs.ErrNotFound) {
					flushSyncOpLogs(ctx, cfg.Store, opLogs)
					return rep, err
				}
			} else {
				rmCtx, rmCancel := context.WithTimeout(ctx, syncMetaTimeout)
				err := cfg.VFS.Remove(rmCtx, remoteDir)
				rmCancel()
				if err != nil && !errors.Is(err, errs.ErrNotFound) {
					flushSyncOpLogs(ctx, cfg.Store, opLogs)
					return rep, err
				}
			}
			if cfg.Store != nil && pair.ID != "" {
				_ = cfg.Store.DeleteSyncState(ctx, pair.ID, rel)
			}
		}
	}

	flushSyncOpLogs(ctx, cfg.Store, opLogs)
	rep.FinishedAt = cfg.now().Unix()
	rep.Summary = formatSyncRunSummary(rep)
	if cfg.Store != nil && strings.TrimSpace(pair.ID) != "" {
		_ = cfg.Store.UpdateSyncPairRunStatus(ctx, pair.ID, rep.FinishedAt, rep.Status, rep.Summary)
	}
	return rep, nil
}

// ResolveSyncConflictWithChoice 对已留存的 keep_both 冲突执行裁决（keep_both / use_local / use_remote）并在后两者实际回写胜出侧后标记 resolved=true。
func ResolveSyncConflictWithChoice(
	ctx context.Context,
	cfg SyncEngineConfig,
	pair store.SyncPair,
	conflict store.SyncConflict,
	choice string,
) (store.SyncConflict, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if cfg.Store == nil {
		return store.SyncConflict{}, errs.WrapWithDetail(errs.ErrNotSupported, "xfer", "sync_resolve", "nil_store", "存储服务未就绪", nil)
	}
	normChoice := strings.ToLower(strings.TrimSpace(choice))
	switch normChoice {
	case "keep_both", "use_local", "use_remote":
	default:
		return store.SyncConflict{}, fmt.Errorf("不支持的冲突裁决选项 %q，仅支持 keep_both、use_local 或 use_remote", choice)
	}

	if normChoice == "keep_both" {
		reason := "resolved:keep_both"
		if err := cfg.Store.ResolveSyncConflict(ctx, conflict.ID, reason); err != nil {
			return store.SyncConflict{}, err
		}
		flushSyncOpLogs(ctx, cfg.Store, []store.OpLog{{
			BatchID: newXferID("syncres"),
			OpType:  "sync",
			SrcPath: conflict.ConflictPath,
			DstPath: conflict.RelPath,
			Status:  store.OpLogStatusOK,
			ErrMsg:  reason,
			TS:      cfg.now().Unix(),
		}})
		return cfg.Store.GetSyncConflict(ctx, conflict.ID)
	}

	paths, err := validateSyncPairAndRoots(ctx, cfg, pair, true)
	if err != nil {
		return store.SyncConflict{}, err
	}

	rel := vfs.CleanDiffRelPath(conflict.RelPath)
	conflictRel := vfs.CleanDiffRelPath(conflict.ConflictPath)
	localOrig := filepath.Join(paths.realLocalRoot, filepath.FromSlash(rel))
	remoteOrig := stdpath.Join(paths.remoteRoot, rel)
	localConflict := filepath.Join(paths.realLocalRoot, filepath.FromSlash(conflictRel))
	remoteConflict := stdpath.Join(paths.remoteRoot, conflictRel)

	if normChoice == "use_local" {
		if conflictRel != "" {
			if fi, stErr := os.Stat(localConflict); stErr == nil && !fi.IsDir() {
				if cpErr := copyFileAtomicallyViaPart(localConflict, localOrig); cpErr != nil {
					return store.SyncConflict{}, cpErr
				}
			} else if cpErr := downloadVFSToLocalAtomically(ctx, cfg, remoteConflict, localOrig); cpErr != nil {
				if _, origErr := os.Stat(localOrig); origErr != nil {
					return store.SyncConflict{}, cpErr
				}
			}
		}
		if pushErr := syncPushFile(ctx, cfg, pair.ID, rel, localOrig, remoteOrig, "resolve_use_local"); pushErr != nil {
			return store.SyncConflict{}, pushErr
		}
		reason := "resolved:use_local"
		if err := cfg.Store.ResolveSyncConflict(ctx, conflict.ID, reason); err != nil {
			return store.SyncConflict{}, err
		}
		flushSyncOpLogs(ctx, cfg.Store, []store.OpLog{{
			BatchID: newXferID("syncres"),
			OpType:  "sync",
			SrcPath: localOrig,
			DstPath: remoteOrig,
			Status:  store.OpLogStatusOK,
			ErrMsg:  reason,
			TS:      cfg.now().Unix(),
		}})
		return cfg.Store.GetSyncConflict(ctx, conflict.ID)
	}

	// normChoice == "use_remote"
	if pullErr := syncPullFile(ctx, cfg, pair.ID, rel, remoteOrig, localOrig, "resolve_use_remote"); pullErr != nil {
		return store.SyncConflict{}, pullErr
	}
	reason := "resolved:use_remote"
	if err := cfg.Store.ResolveSyncConflict(ctx, conflict.ID, reason); err != nil {
		return store.SyncConflict{}, err
	}
	flushSyncOpLogs(ctx, cfg.Store, []store.OpLog{{
		BatchID: newXferID("syncres"),
		OpType:  "sync",
		SrcPath: remoteOrig,
		DstPath: localOrig,
		Status:  store.OpLogStatusOK,
		ErrMsg:  reason,
		TS:      cfg.now().Unix(),
	}})
	return cfg.Store.GetSyncConflict(ctx, conflict.ID)
}

func syncPushFile(ctx context.Context, cfg SyncEngineConfig, pairID, rel, localPath, remoteVFSPath, actionName string) error {
	if err := ensureVFSDirAll(ctx, cfg.VFS, stdpath.Dir(remoteVFSPath)); err != nil {
		return err
	}
	f, err := os.Open(localPath)
	if err != nil {
		return err
	}
	fi, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return err
	}
	var reader io.Reader = f
	if cfg.Engine != nil && cfg.Engine.throttle != nil {
		reader = cfg.Engine.throttle.WrapReader(ctx, f, DirectionUpload, "")
	}
	putErr := cfg.VFS.PutStream(ctx, remoteVFSPath, reader, fi.Size(), fi.ModTime(), true)
	_ = f.Close()
	if putErr != nil {
		return putErr
	}

	var remoteEnt driver.Entry
	stCtx, stCancel := context.WithTimeout(ctx, syncMetaTimeout)
	ent, stErr := cfg.VFS.Stat(stCtx, remoteVFSPath)
	stCancel()
	if stErr == nil {
		remoteEnt = ent
	} else {
		remoteEnt = driver.Entry{
			Size:    fi.Size(),
			ModTime: fi.ModTime(),
		}
	}

	if cfg.Store != nil && strings.TrimSpace(pairID) != "" {
		return upsertSyncFileStateFromNodes(
			ctx, cfg, pairID, rel, localPath,
			syncTreeNode{RelPath: rel, Size: fi.Size(), ModTime: fi.ModTime()},
			syncTreeNode{RelPath: rel, Size: remoteEnt.Size, ModTime: remoteEnt.ModTime, Hash: remoteEnt.Hash},
			actionName,
		)
	}
	return nil
}

func syncPullFile(ctx context.Context, cfg SyncEngineConfig, pairID, rel, remoteVFSPath, localPath, actionName string) error {
	stCtx, stCancel := context.WithTimeout(ctx, syncMetaTimeout)
	remoteEnt, stErr := cfg.VFS.Stat(stCtx, remoteVFSPath)
	stCancel()
	if stErr != nil {
		return stErr
	}
	if err := downloadVFSToLocalAtomically(ctx, cfg, remoteVFSPath, localPath); err != nil {
		return err
	}
	if !remoteEnt.ModTime.IsZero() {
		_ = os.Chtimes(localPath, remoteEnt.ModTime, remoteEnt.ModTime)
	}
	fi, err := os.Stat(localPath)
	if err != nil {
		return err
	}
	if cfg.Store != nil && strings.TrimSpace(pairID) != "" {
		return upsertSyncFileStateFromNodes(
			ctx, cfg, pairID, rel, localPath,
			syncTreeNode{RelPath: rel, Size: fi.Size(), ModTime: fi.ModTime()},
			syncTreeNode{RelPath: rel, Size: remoteEnt.Size, ModTime: remoteEnt.ModTime, Hash: remoteEnt.Hash},
			actionName,
		)
	}
	return nil
}

func downloadVFSToLocalAtomically(ctx context.Context, cfg SyncEngineConfig, remoteVFSPath, localPath string) error {
	if err := os.MkdirAll(filepath.Dir(localPath), 0o755); err != nil {
		return err
	}
	metaCtx, metaCancel := context.WithTimeout(ctx, syncMetaTimeout)
	lk, _, err := cfg.VFS.ResolveLink(metaCtx, remoteVFSPath, make(http.Header))
	metaCancel()
	if err != nil {
		return err
	}
	if lk.OpenRange == nil {
		return errs.WrapWithDetail(errs.ErrNotSupported, "xfer", "sync_pull", "open_range_unsupported", "远端文件链接不支持流式读取", nil)
	}

	streamCtx, streamCancel := context.WithCancel(ctx)
	defer streamCancel()

	rc, err := lk.OpenRange(streamCtx, 0, -1)
	if err != nil {
		return err
	}
	idleRC := guard.NewIdleTimeoutReadCloser(rc, streamCancel, "sync_pull", syncDefaultIdleTimeout)
	defer idleRC.Close()

	partPath := localPath + ".part"
	partFile, err := os.OpenFile(partPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	var src io.Reader = idleRC
	if cfg.Engine != nil && cfg.Engine.throttle != nil {
		src = cfg.Engine.throttle.WrapReader(streamCtx, idleRC, DirectionDownload, "")
	}
	if _, cpErr := io.Copy(partFile, src); cpErr != nil {
		_ = partFile.Close()
		_ = os.Remove(partPath)
		return cpErr
	}
	if clErr := partFile.Close(); clErr != nil {
		_ = os.Remove(partPath)
		return clErr
	}
	if rmErr := os.Remove(localPath); rmErr != nil && !os.IsNotExist(rmErr) {
		_ = os.Remove(partPath)
		return rmErr
	}
	if rnErr := os.Rename(partPath, localPath); rnErr != nil {
		_ = os.Remove(partPath)
		return rnErr
	}
	return nil
}

func executeKeepBothConflictCopy(
	ctx context.Context,
	cfg SyncEngineConfig,
	pair store.SyncPair,
	paths syncContextPaths,
	rel, localPath, remoteOrigPath, reason string,
) (string, error) {
	now := cfg.now()
	conflictRel := nextAvailableConflictRelPath(ctx, cfg.VFS, paths.realLocalRoot, paths.remoteRoot, rel, pair.DeviceID, now)
	conflictLocalPath := filepath.Join(paths.realLocalRoot, filepath.FromSlash(conflictRel))
	conflictRemotePath := stdpath.Join(paths.remoteRoot, conflictRel)

	// 1. 先拉取远端版本到临时 .part 并保留本地原文件，确保任一环节中断都不会丢失任何一方内容。
	stCtx, stCancel := context.WithTimeout(ctx, syncMetaTimeout)
	remoteEnt, stErr := cfg.VFS.Stat(stCtx, remoteOrigPath)
	stCancel()
	if stErr != nil {
		return "", stErr
	}

	if err := os.MkdirAll(filepath.Dir(conflictLocalPath), 0o755); err != nil {
		return "", err
	}

	// 将远端版本下载到独立暂存文件
	remoteStagePart := localPath + ".part"
	if err := downloadVFSToPartFile(ctx, cfg, remoteOrigPath, remoteStagePart); err != nil {
		return "", err
	}

	// 2. 将当前本地版本上传至远端冲突副本路径
	if err := uploadFileToVFS(ctx, cfg, localPath, conflictRemotePath); err != nil {
		_ = os.Remove(remoteStagePart)
		return "", err
	}

	// 3. 原子将本地原文件重命名为冲突副本，再把远端暂存文件原子落盘到原路径并恢复远端修改时间
	if err := os.Rename(localPath, conflictLocalPath); err != nil {
		_ = os.Remove(remoteStagePart)
		return "", err
	}
	if err := os.Rename(remoteStagePart, localPath); err != nil {
		// 若回退写入原路径失败，尽量恢复本地文件确保零丢失
		_ = os.Rename(conflictLocalPath, localPath)
		_ = os.Remove(remoteStagePart)
		return "", err
	}
	if !remoteEnt.ModTime.IsZero() {
		_ = os.Chtimes(localPath, remoteEnt.ModTime, remoteEnt.ModTime)
	}

	// 4. 登记 sync_conflict 台账并刷新原路径基线快照
	if cfg.Store != nil && strings.TrimSpace(pair.ID) != "" {
		if _, err := cfg.Store.InsertSyncConflict(ctx, store.SyncConflict{
			PairID:       pair.ID,
			RelPath:      rel,
			ConflictPath: conflictRel,
			Side:         store.SyncConflictSideBoth,
			Reason:       reason,
			Resolved:     false,
			CreatedAt:    now.Unix(),
		}); err != nil {
			return conflictRel, err
		}
		if fi, err := os.Stat(localPath); err == nil {
			_ = upsertSyncFileStateFromNodes(
				ctx, cfg, pair.ID, rel, localPath,
				syncTreeNode{RelPath: rel, Size: fi.Size(), ModTime: fi.ModTime()},
				syncTreeNode{RelPath: rel, Size: remoteEnt.Size, ModTime: remoteEnt.ModTime, Hash: remoteEnt.Hash},
				SyncActionConflictCopy,
			)
		}
	}
	return conflictRel, nil
}

func downloadVFSToPartFile(ctx context.Context, cfg SyncEngineConfig, remoteVFSPath, partPath string) error {
	if err := os.MkdirAll(filepath.Dir(partPath), 0o755); err != nil {
		return err
	}
	metaCtx, metaCancel := context.WithTimeout(ctx, syncMetaTimeout)
	lk, _, err := cfg.VFS.ResolveLink(metaCtx, remoteVFSPath, make(http.Header))
	metaCancel()
	if err != nil {
		return err
	}
	if lk.OpenRange == nil {
		return errs.WrapWithDetail(errs.ErrNotSupported, "xfer", "sync_conflict", "open_range_unsupported", "远端文件链接不支持流式读取", nil)
	}

	streamCtx, streamCancel := context.WithCancel(ctx)
	defer streamCancel()

	rc, err := lk.OpenRange(streamCtx, 0, -1)
	if err != nil {
		return err
	}
	idleRC := guard.NewIdleTimeoutReadCloser(rc, streamCancel, "sync_conflict", syncDefaultIdleTimeout)
	defer idleRC.Close()

	partFile, err := os.OpenFile(partPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	var src io.Reader = idleRC
	if cfg.Engine != nil && cfg.Engine.throttle != nil {
		src = cfg.Engine.throttle.WrapReader(streamCtx, idleRC, DirectionDownload, "")
	}
	if _, cpErr := io.Copy(partFile, src); cpErr != nil {
		_ = partFile.Close()
		_ = os.Remove(partPath)
		return cpErr
	}
	if clErr := partFile.Close(); clErr != nil {
		_ = os.Remove(partPath)
		return clErr
	}
	return nil
}

func uploadFileToVFS(ctx context.Context, cfg SyncEngineConfig, localPath, remoteVFSPath string) error {
	if err := ensureVFSDirAll(ctx, cfg.VFS, stdpath.Dir(remoteVFSPath)); err != nil {
		return err
	}
	f, err := os.Open(localPath)
	if err != nil {
		return err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return err
	}
	var reader io.Reader = f
	if cfg.Engine != nil && cfg.Engine.throttle != nil {
		reader = cfg.Engine.throttle.WrapReader(ctx, f, DirectionUpload, "")
	}
	return cfg.VFS.PutStream(ctx, remoteVFSPath, reader, fi.Size(), fi.ModTime(), true)
}

func copyFileAtomicallyViaPart(srcPath, dstPath string) error {
	if err := os.MkdirAll(filepath.Dir(dstPath), 0o755); err != nil {
		return err
	}
	src, err := os.Open(srcPath)
	if err != nil {
		return err
	}
	defer src.Close()
	fi, err := src.Stat()
	if err != nil {
		return err
	}

	partPath := dstPath + ".part"
	dst, err := os.OpenFile(partPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if _, cpErr := io.Copy(dst, src); cpErr != nil {
		_ = dst.Close()
		_ = os.Remove(partPath)
		return cpErr
	}
	if clErr := dst.Close(); clErr != nil {
		_ = os.Remove(partPath)
		return clErr
	}
	if rmErr := os.Remove(dstPath); rmErr != nil && !os.IsNotExist(rmErr) {
		_ = os.Remove(partPath)
		return rmErr
	}
	if rnErr := os.Rename(partPath, dstPath); rnErr != nil {
		_ = os.Remove(partPath)
		return rnErr
	}
	if !fi.ModTime().IsZero() {
		_ = os.Chtimes(dstPath, fi.ModTime(), fi.ModTime())
	}
	return nil
}

func sanitizeConflictDeviceID(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "local"
	}
	var b strings.Builder
	for _, r := range trimmed {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_':
			b.WriteRune(r)
		default:
			b.WriteByte('-')
		}
	}
	out := strings.Trim(b.String(), "-")
	if out == "" {
		return "local"
	}
	return out
}

func buildConflictRelName(relPath, deviceID string, now time.Time, seq int) string {
	dir := stdpath.Dir(relPath)
	base := stdpath.Base(relPath)
	ext := stdpath.Ext(base)
	stem := base
	if ext == base {
		ext = ""
	} else if ext != "" {
		stem = strings.TrimSuffix(base, ext)
	}
	dev := sanitizeConflictDeviceID(deviceID)
	ts := now.Format("20060102-150405")
	name := fmt.Sprintf("%s.conflict-%s-%s%s", stem, dev, ts, ext)
	if seq > 0 {
		name = fmt.Sprintf("%s.conflict-%s-%s-%d%s", stem, dev, ts, seq, ext)
	}
	if dir == "." || dir == "" {
		return name
	}
	return dir + "/" + name
}

func nextAvailableConflictRelPath(ctx context.Context, v *vfs.VFS, localRoot, remoteRoot, relPath, deviceID string, now time.Time) string {
	for seq := 0; seq < 100; seq++ {
		cand := buildConflictRelName(relPath, deviceID, now, seq)
		localCand := filepath.Join(localRoot, filepath.FromSlash(cand))
		if _, err := os.Stat(localCand); !os.IsNotExist(err) {
			continue
		}
		if v != nil {
			remoteCand := stdpath.Join(remoteRoot, cand)
			stCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
			_, rErr := v.Stat(stCtx, remoteCand)
			cancel()
			if !errors.Is(rErr, errs.ErrNotFound) {
				continue
			}
		}
		return cand
	}
	return buildConflictRelName(relPath, deviceID, now, int(now.UnixNano()%1000))
}

func moveLocalPathToTrash(localRoot, srcPath string, now time.Time) (string, error) {
	if _, err := os.Stat(srcPath); os.IsNotExist(err) {
		return "", nil
	}
	trashDir := filepath.Join(localRoot, vfs.TrashDirName)
	if err := os.MkdirAll(trashDir, 0o755); err != nil {
		return "", err
	}
	var rnd [3]byte
	_, _ = rand.Read(rnd[:])
	trashName := fmt.Sprintf("%s-%s__%s", now.Format("20060102-150405"), hex.EncodeToString(rnd[:]), filepath.Base(srcPath))
	dstPath := filepath.Join(trashDir, trashName)
	if err := os.Rename(srcPath, dstPath); err != nil {
		// 跨卷移动回退复制后移除
		if cpErr := copyFileAtomicallyViaPart(srcPath, dstPath); cpErr != nil {
			return dstPath, err
		}
		_ = os.Remove(srcPath)
	}
	return dstPath, nil
}

func softDeleteRemotePath(ctx context.Context, cfg SyncEngineConfig, remoteVFSPath string) (vfs.TrashItemView, error) {
	tm := cfg.trashManager()
	if tm == nil {
		return vfs.TrashItemView{}, errs.WrapWithDetail(errs.ErrNotSupported, "xfer", "sync_trash", "trash_unready", "回收站服务未初始化，无法执行软删除", nil)
	}
	return tm.SoftDelete(ctx, remoteVFSPath, vfs.DefaultTrashRetentionDays)
}

func ensureVFSDirAll(ctx context.Context, v *vfs.VFS, remoteDir string) error {
	cleanDir := cleanCloudVFSPath(remoteDir)
	if cleanDir == "/" {
		return nil
	}
	segs := strings.Split(strings.TrimPrefix(cleanDir, "/"), "/")
	if len(segs) <= 1 {
		return nil
	}
	cur := "/" + segs[0]
	for i := 1; i < len(segs); i++ {
		cur = cur + "/" + segs[i]
		stCtx, stCancel := context.WithTimeout(ctx, syncMetaTimeout)
		ent, err := v.Stat(stCtx, cur)
		stCancel()
		if err == nil {
			if !ent.IsDir {
				return errs.WrapWithDetail(errs.ErrNotDir, "xfer", "sync_mkdir", "parent_is_file", "远端父路径已被同名文件占用", nil)
			}
			continue
		}
		if !errors.Is(err, errs.ErrNotFound) {
			return err
		}
		mkCtx, mkCancel := context.WithTimeout(ctx, syncMetaTimeout)
		mkErr := v.MakeDir(mkCtx, cur)
		mkCancel()
		if mkErr != nil && !errors.Is(mkErr, errs.ErrAlreadyExists) {
			return mkErr
		}
	}
	return nil
}

func upsertSyncDirState(ctx context.Context, cfg SyncEngineConfig, pairID, rel, action string) error {
	if cfg.Store == nil || strings.TrimSpace(pairID) == "" || strings.TrimSpace(rel) == "" {
		return nil
	}
	return cfg.Store.UpsertSyncState(ctx, store.SyncStateEntry{
		PairID:     pairID,
		RelPath:    rel,
		IsDir:      true,
		LastAction: action,
		UpdatedAt:  cfg.now().Unix(),
	})
}

func upsertSyncFileStateFromNodes(
	ctx context.Context,
	cfg SyncEngineConfig,
	pairID, rel, localPath string,
	ln, rn syncTreeNode,
	action string,
) error {
	if cfg.Store == nil || strings.TrimSpace(pairID) == "" {
		return nil
	}
	baseHash := ""
	if isRecognizedSyncHash(rn.Hash) {
		baseHash = rn.Hash
	} else if localPath != "" {
		if hashes, err := computeLocalFileHashes(ctx, localPath, ""); err == nil {
			baseHash = hashes.sha256Prefixed()
		}
	}
	var localMTime, remoteMTime int64
	if !ln.ModTime.IsZero() {
		localMTime = ln.ModTime.Unix()
	}
	if !rn.ModTime.IsZero() {
		remoteMTime = rn.ModTime.Unix()
	}
	size := ln.Size
	if size == 0 && rn.Size > 0 {
		size = rn.Size
	}
	return cfg.Store.UpsertSyncState(ctx, store.SyncStateEntry{
		PairID:          pairID,
		RelPath:         rel,
		IsDir:           false,
		BaseSize:        size,
		BaseLocalMTime:  localMTime,
		BaseRemoteMTime: remoteMTime,
		BaseHash:        baseHash,
		LastAction:      action,
		UpdatedAt:       cfg.now().Unix(),
	})
}

func flushSyncOpLogs(ctx context.Context, st *store.Store, logs []store.OpLog) {
	if st == nil || len(logs) == 0 {
		return
	}
	logCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	_, _ = st.InsertOpLogs(logCtx, logs)
}
