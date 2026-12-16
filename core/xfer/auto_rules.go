package xfer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	stdpath "path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/store"
	"github.com/lcq3327/rockpan/core/vfs"
)

// AutoRuleExecOptions 控制自动化整理规则的执行模式、安全守卫与时钟源。
type AutoRuleExecOptions struct {
	DryRun         bool
	AllowDelete    bool
	Now            time.Time
	LocalPathGuard func(string) error
}

// AutoRuleMatchItem 描述单条文件在规则评估或执行中的命中/跳过/入队结果。
type AutoRuleMatchItem struct {
	Name       string `json:"name"`
	SourcePath string `json:"source_path"`
	TargetPath string `json:"target_path,omitempty"`
	Size       int64  `json:"size"`
	ModTime    int64  `json:"mod_time"`
	AgeSec     int64  `json:"age_sec"`
	Matched    bool   `json:"matched"`
	Queued     bool   `json:"queued"`
	Skipped    bool   `json:"skipped"`
	SkipReason string `json:"skip_reason,omitempty"`
	TaskID     string `json:"task_id,omitempty"`
}

// AutoRuleRunResult 汇总一次自动化整理规则预演（Dry-Run）或实盘执行的统计与明细。
type AutoRuleRunResult struct {
	RuleID       string              `json:"rule_id"`
	RunID        string              `json:"run_id,omitempty"`
	DryRun       bool                `json:"dry_run"`
	Status       string              `json:"status"`
	MatchedCount int                 `json:"matched_count"`
	QueuedCount  int                 `json:"queued_count"`
	SkippedCount int                 `json:"skipped_count"`
	BatchID      string              `json:"batch_id,omitempty"`
	SummaryMsg   string              `json:"summary_msg"`
	Items        []AutoRuleMatchItem `json:"items"`
}

func hasPathDotDotSegment(raw string) bool {
	s := strings.ReplaceAll(strings.TrimSpace(raw), "\\", "/")
	for _, seg := range strings.Split(s, "/") {
		if seg == ".." {
			return true
		}
	}
	return false
}

// ValidateAutoRule 校验自动化整理规则的全部字段、Cron 表达式、正则与数值边界。
func ValidateAutoRule(r store.AutoRule) error {
	if strings.TrimSpace(r.Name) == "" {
		return errors.New("规则名称不能为空")
	}
	srcKind := strings.ToLower(strings.TrimSpace(r.SourceKind))
	if srcKind != store.AutoRuleSourceLocal && srcKind != store.AutoRuleSourceCloud {
		return errors.New("源类型仅支持 local 或 cloud")
	}
	srcDir := strings.TrimSpace(r.SourceDir)
	if srcDir == "" {
		return errors.New("源目录不能为空")
	}
	if hasPathDotDotSegment(srcDir) {
		return errors.New("源目录包含非法越界段 (..)")
	}
	if srcKind == store.AutoRuleSourceCloud && cleanCloudVFSPath(srcDir) == "/" {
		return errors.New("云端源目录不能为虚拟根目录 /")
	}

	if strings.TrimSpace(r.TargetAccountID) == "" {
		return errors.New("目标网盘账号不能为空")
	}
	dstDir := strings.TrimSpace(r.TargetDir)
	if dstDir == "" {
		return errors.New("目标目录不能为空")
	}
	if hasPathDotDotSegment(dstDir) {
		return errors.New("目标目录包含非法越界段 (..)")
	}
	cleanDst := cleanCloudVFSPath(dstDir)
	if cleanDst == "/" {
		return errors.New("目标云端目录不能为虚拟根目录 /")
	}
	if srcKind == store.AutoRuleSourceCloud && cleanCloudVFSPath(srcDir) == cleanDst {
		return errors.New("云端源目录与目标目录不能相同")
	}

	action := strings.ToLower(strings.TrimSpace(r.Action))
	switch action {
	case store.AutoRuleActionCopy, store.AutoRuleActionMove, store.AutoRuleActionEncryptIn:
	default:
		return errors.New("执行动作仅支持 copy_to、move_to 或 encrypt_in")
	}

	if err := ValidateCron(r.ScheduleCron); err != nil {
		return fmt.Errorf("定时调度 Cron 非法: %w", err)
	}

	extRaw := strings.TrimSpace(r.MatchExtJSON)
	if extRaw != "" {
		var exts []string
		if err := json.Unmarshal([]byte(extRaw), &exts); err != nil {
			return fmt.Errorf("扩展名过滤列表格式非法: %w", err)
		}
	}

	if reStr := strings.TrimSpace(r.MatchRegex); reStr != "" {
		if _, err := regexp.Compile(reStr); err != nil {
			return fmt.Errorf("正则匹配表达式非法: %w", err)
		}
	}

	if r.MinAgeSec < 0 {
		return errors.New("文件稳定驻留时间 min_age_sec 不能为负数")
	}
	if r.MinBytes < 0 || r.MaxBytes < 0 {
		return errors.New("体积过滤下限或上限不能为负数")
	}
	if r.MaxBytes > 0 && r.MaxBytes < r.MinBytes {
		return errors.New("体积上限 max_bytes 不能小于下限 min_bytes")
	}
	return nil
}

// IsAutoRuleDue 判断已启用的规则在 now 时刻是否到达 Cron 调度触发点。
func IsAutoRuleDue(r store.AutoRule, now time.Time) (bool, error) {
	if !r.Enabled {
		return false, nil
	}
	sched, err := ParseCron(r.ScheduleCron)
	if err != nil {
		return false, err
	}
	var lastRun time.Time
	if r.LastRunAt > 0 {
		lastRun = time.Unix(r.LastRunAt, 0).In(now.Location())
	}
	return sched.IsDue(lastRun, now), nil
}

func isAutoRuleWifiBlocked(eng *Engine) bool {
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

func parseAutoRuleExts(raw string) map[string]struct{} {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil
	}
	var list []string
	if err := json.Unmarshal([]byte(trimmed), &list); err != nil {
		return nil
	}
	out := make(map[string]struct{}, len(list))
	for _, item := range list {
		ext := strings.ToLower(strings.TrimSpace(item))
		if ext == "" {
			continue
		}
		if !strings.HasPrefix(ext, ".") {
			ext = "." + ext
		}
		out[ext] = struct{}{}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func isAutoRuleTempOrTrashEntry(name string) bool {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return true
	}
	if trimmed == vfs.TrashDirName {
		return true
	}
	lower := strings.ToLower(trimmed)
	return strings.HasSuffix(lower, ".part") ||
		strings.HasSuffix(lower, ".tmp") ||
		strings.HasSuffix(lower, ".crdownload") ||
		strings.HasSuffix(lower, "."+vfs.TrashDirName)
}

func isInsideAutoRuleTrashPath(cleanVFS string) bool {
	for _, seg := range strings.Split(strings.TrimPrefix(cleanVFS, "/"), "/") {
		if seg == vfs.TrashDirName {
			return true
		}
	}
	return false
}

type autoRuleCandidate struct {
	name       string
	sourcePath string
	size       int64
	modTime    time.Time
}

// EvaluateAutoRule 扫描源目录并按扩展名/正则/体积/驻留稳定期过滤命中条目，支持 Dry-Run 预演及实盘投递至 xfer.Engine。
func EvaluateAutoRule(ctx context.Context, eng *Engine, rule store.AutoRule, opts AutoRuleExecOptions) (AutoRuleRunResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ValidateAutoRule(rule); err != nil {
		return AutoRuleRunResult{}, errs.WrapWithDetail(errs.ErrNotSupported, "xfer", "auto_rule", "invalid_rule", err.Error(), err)
	}

	now := opts.Now
	if now.IsZero() {
		now = time.Now()
	}

	res := AutoRuleRunResult{
		RuleID: rule.ID,
		DryRun: opts.DryRun,
		Status: store.AutoRuleRunOK,
		Items:  []AutoRuleMatchItem{},
	}

	persistRun := false
	if eng != nil && eng.st != nil && strings.TrimSpace(rule.ID) != "" {
		if _, err := eng.st.GetAutoRule(ctx, rule.ID); err == nil {
			persistRun = true
		}
	}

	// 1. 仅 Wi-Fi 守卫：处于移动/计费/离线网络时安全跳过实盘执行并记录 skipped_network
	if !opts.DryRun && rule.WifiOnly && eng != nil && isAutoRuleWifiBlocked(eng) {
		res.Status = store.AutoRuleRunSkippedNetwork
		res.SummaryMsg = "当前非 Wi-Fi 网络，已按仅 Wi-Fi 策略跳过本次规则执行"
		if persistRun {
			if run, insErr := eng.st.InsertAutoRuleRun(ctx, store.AutoRuleRun{
				RuleID:    rule.ID,
				StartedAt: now.Unix(),
				Status:    store.AutoRuleRunSkippedNetwork,
			}); insErr == nil {
				res.RunID = run.ID
				_ = eng.st.FinishAutoRuleRun(ctx, run.ID, store.AutoRuleRunSkippedNetwork, 0, 0, 0, res.SummaryMsg, now.Unix())
			}
		}
		return res, nil
	}

	// 2. move_to 破坏性删除门槛：实盘移动必须显式开启全局云端删除保护开关
	action := strings.ToLower(strings.TrimSpace(rule.Action))
	if !opts.DryRun && action == store.AutoRuleActionMove && !opts.AllowDelete {
		return AutoRuleRunResult{}, errs.WrapWithDetail(
			errs.ErrPermission,
			"xfer",
			"auto_rule",
			"delete_gate_disabled",
			"move_to 规则需要开启云端删除保护开关",
			nil,
		)
	}

	cleanTargetDir := cleanCloudVFSPath(rule.TargetDir)
	if isInsideAutoRuleTrashPath(cleanTargetDir) {
		return AutoRuleRunResult{}, errs.WrapWithDetail(errs.ErrPermission, "xfer", "auto_rule", "trash_target_forbidden", "不能将自动化规则目标目录指向回收站", nil)
	}

	if eng != nil && eng.vfs != nil {
		if action == store.AutoRuleActionEncryptIn && !eng.vfs.IsEncryptedPath(cleanTargetDir) {
			return AutoRuleRunResult{}, errs.WrapWithDetail(
				errs.ErrPermission,
				"xfer",
				"auto_rule",
				"target_not_encrypted",
				"encrypt_in 规则的目标目录必须处于私密保险箱加密作用域内",
				nil,
			)
		}
		if !opts.DryRun {
			if dstBind, _, rErr := eng.vfs.Resolve(cleanTargetDir); rErr == nil && dstBind.Mount.ReadOnly {
				return AutoRuleRunResult{}, errs.WrapWithDetail(
					errs.ErrPermission,
					dstBind.Driver.DriverName(),
					"auto_rule",
					"read_only_mount",
					"目标网盘挂载点为只读模式，禁止写入",
					nil,
				)
			}
		}
	}

	extSet := parseAutoRuleExts(rule.MatchExtJSON)
	var nameRe *regexp.Regexp
	if reStr := strings.TrimSpace(rule.MatchRegex); reStr != "" {
		nameRe = regexp.MustCompile(reStr)
	}

	srcKind := strings.ToLower(strings.TrimSpace(rule.SourceKind))
	var candidates []autoRuleCandidate

	if srcKind == store.AutoRuleSourceLocal {
		if opts.LocalPathGuard != nil {
			if gErr := opts.LocalPathGuard(rule.SourceDir); gErr != nil {
				return AutoRuleRunResult{}, gErr
			}
		}
		cleanLocalDir := filepath.Clean(strings.TrimSpace(rule.SourceDir))
		dirEntries, err := os.ReadDir(cleanLocalDir)
		if err != nil {
			if os.IsNotExist(err) {
				return AutoRuleRunResult{}, errs.WrapWithDetail(errs.ErrNotFound, "xfer", "auto_rule", "local_dir_not_found", "本地源目录不存在", err)
			}
			if os.IsPermission(err) {
				return AutoRuleRunResult{}, errs.WrapWithDetail(errs.ErrPermission, "xfer", "auto_rule", "local_dir_permission", "无权读取本地源目录", err)
			}
			return AutoRuleRunResult{}, err
		}
		for _, de := range dirEntries {
			if de.IsDir() || de.Type()&os.ModeSymlink != 0 {
				continue
			}
			name := de.Name()
			if isAutoRuleTempOrTrashEntry(name) {
				continue
			}
			fullPath := filepath.Join(cleanLocalDir, name)
			if opts.LocalPathGuard != nil {
				if gErr := opts.LocalPathGuard(fullPath); gErr != nil {
					continue
				}
			}
			fi, iErr := de.Info()
			if iErr != nil || fi.IsDir() {
				continue
			}
			candidates = append(candidates, autoRuleCandidate{
				name:       name,
				sourcePath: fullPath,
				size:       fi.Size(),
				modTime:    fi.ModTime(),
			})
		}
	} else {
		if eng == nil || eng.vfs == nil {
			return AutoRuleRunResult{}, errs.WrapWithDetail(errs.ErrNotSupported, "xfer", "auto_rule", "vfs_unready", "虚拟文件系统尚未初始化", nil)
		}
		cleanSrcDir := cleanCloudVFSPath(rule.SourceDir)
		if isInsideAutoRuleTrashPath(cleanSrcDir) {
			return AutoRuleRunResult{}, errs.WrapWithDetail(errs.ErrPermission, "xfer", "auto_rule", "trash_source_forbidden", "不能扫描回收站隐藏目录", nil)
		}
		if !opts.DryRun && action == store.AutoRuleActionMove {
			if srcBind, _, rErr := eng.vfs.Resolve(cleanSrcDir); rErr == nil && srcBind.Mount.ReadOnly {
				return AutoRuleRunResult{}, errs.WrapWithDetail(errs.ErrPermission, srcBind.Driver.DriverName(), "auto_rule", "read_only_mount", "源网盘挂载点为只读模式，禁止移动", nil)
			}
		}
		eng.vfs.InvalidatePath(cleanSrcDir)
		listCtx, listCancel := context.WithTimeout(ctx, 60*time.Second)
		entries, err := eng.vfs.List(listCtx, cleanSrcDir)
		listCancel()
		if err != nil {
			return AutoRuleRunResult{}, err
		}
		for _, ent := range entries {
			if ent.IsDir || isAutoRuleTempOrTrashEntry(ent.Name) {
				continue
			}
			candidates = append(candidates, autoRuleCandidate{
				name:       ent.Name,
				sourcePath: ent.Path,
				size:       ent.Size,
				modTime:    ent.ModTime,
			})
		}
	}

	sort.Slice(candidates, func(i, j int) bool { return candidates[i].name < candidates[j].name })

	minAgeDur := time.Duration(rule.MinAgeSec) * time.Second
	var readyIndices []int

	for _, cand := range candidates {
		if len(extSet) > 0 {
			ext := strings.ToLower(stdpath.Ext(cand.name))
			if _, ok := extSet[ext]; !ok {
				continue
			}
		}
		if nameRe != nil && !nameRe.MatchString(cand.name) {
			continue
		}
		if rule.MinBytes > 0 && cand.size < rule.MinBytes {
			continue
		}
		if rule.MaxBytes > 0 && cand.size > rule.MaxBytes {
			continue
		}

		ageDur := now.Sub(cand.modTime)
		ageSec := int64(ageDur.Seconds())
		item := AutoRuleMatchItem{
			Name:       cand.name,
			SourcePath: cand.sourcePath,
			TargetPath: stdpath.Join(cleanTargetDir, vfs.ToWindowsName(cand.name)),
			Size:       cand.size,
			ModTime:    cand.modTime.Unix(),
			AgeSec:     ageSec,
			Matched:    true,
		}
		res.MatchedCount++

		// 硬性稳定期守卫：修改后不足 min_age_sec 的文件在预演与实盘中均强制跳过，防止抢搬未写完文件
		if rule.MinAgeSec > 0 && ageDur < minAgeDur {
			item.Skipped = true
			item.SkipReason = "min_age_not_reached"
			res.SkippedCount++
			res.Items = append(res.Items, item)
			continue
		}

		readyIndices = append(readyIndices, len(res.Items))
		res.Items = append(res.Items, item)
	}

	if opts.DryRun {
		readyCount := res.MatchedCount - res.SkippedCount
		res.SummaryMsg = fmt.Sprintf("预演命中 %d 个文件（待处理 %d 个，跳过 %d 个）", res.MatchedCount, readyCount, res.SkippedCount)
		return res, nil
	}

	var runID string
	if persistRun {
		if runRec, insErr := eng.st.InsertAutoRuleRun(ctx, store.AutoRuleRun{
			RuleID:    rule.ID,
			StartedAt: now.Unix(),
			Status:    store.AutoRuleRunRunning,
		}); insErr == nil {
			runID = runRec.ID
			res.RunID = runID
		}
	}

	finishRun := func(status, summary string) {
		res.Status = status
		res.SummaryMsg = summary
		if persistRun && runID != "" {
			_ = eng.st.FinishAutoRuleRun(ctx, runID, status, res.MatchedCount, res.QueuedCount, res.SkippedCount, summary, time.Now().Unix())
		}
		if persistRun && (status == store.AutoRuleRunOK || status == store.AutoRuleRunPartial) {
			_ = eng.st.TouchAutoRuleLastRun(ctx, rule.ID, now.Unix())
		}
	}

	if len(readyIndices) == 0 {
		finishRun(store.AutoRuleRunOK, fmt.Sprintf("命中 %d 个文件，已入队 0 个，跳过 %d 个", res.MatchedCount, res.SkippedCount))
		return res, nil
	}

	if eng == nil || eng.vfs == nil || eng.st == nil {
		err := errs.WrapWithDetail(errs.ErrNotSupported, "xfer", "auto_rule", "engine_unready", "传输引擎尚未就绪", nil)
		finishRun(store.AutoRuleRunFailed, err.Error())
		return res, err
	}

	if mkErr := eng.mkdirAllVFS(ctx, cleanTargetDir, nil); mkErr != nil {
		finishRun(store.AutoRuleRunFailed, mkErr.Error())
		return res, mkErr
	}

	if srcKind == store.AutoRuleSourceCloud {
		srcPaths := make([]string, 0, len(readyIndices))
		idxBySrc := make(map[string]int, len(readyIndices))
		for _, idx := range readyIndices {
			sp := res.Items[idx].SourcePath
			srcPaths = append(srcPaths, sp)
			idxBySrc[sp] = idx
		}
		batchRes, bErr := eng.EnqueueCloudBatch(ctx, CloudBatchOptions{
			SrcPaths:       srcPaths,
			DstDir:         cleanTargetDir,
			Move:           action == store.AutoRuleActionMove,
			ConflictPolicy: string(vfs.ConflictRename),
			AllowDelete:    opts.AllowDelete,
		})
		if bErr != nil {
			finishRun(store.AutoRuleRunFailed, bErr.Error())
			return res, bErr
		}
		res.BatchID = batchRes.BatchID
		res.QueuedCount = batchRes.EnqueuedCount
		res.SkippedCount += batchRes.SkippedCount
		for _, tk := range batchRes.Tasks {
			if idx, ok := idxBySrc[tk.SrcVFSPath]; ok {
				res.Items[idx].Queued = true
				res.Items[idx].TaskID = tk.ID
				res.Items[idx].TargetPath = tk.VFSPath
			}
		}
	} else {
		targetAccountID := strings.TrimSpace(rule.TargetAccountID)
		if b, _, rErr := eng.vfs.Resolve(cleanTargetDir); rErr == nil && targetAccountID == "" {
			targetAccountID = b.Mount.AccountID
		}
		var failedLocal int
		for _, idx := range readyIndices {
			it := &res.Items[idx]
			metaCtx, metaCancel := context.WithTimeout(ctx, 30*time.Second)
			_, dstVFS, skip, _, cErr := eng.vfs.ResolveConflict(metaCtx, cleanTargetDir, vfs.ToWindowsName(it.Name), vfs.ConflictRename)
			metaCancel()
			if cErr != nil {
				it.Skipped = true
				it.SkipReason = cErr.Error()
				res.SkippedCount++
				failedLocal++
				continue
			}
			if skip {
				it.Skipped = true
				it.SkipReason = "conflict_skip"
				res.SkippedCount++
				continue
			}
			tk, enqErr := eng.EnqueueWithOptions(ctx, EnqueueOptions{
				AccountID: targetAccountID,
				Direction: DirectionUpload,
				LocalPath: it.SourcePath,
				VFSPath:   dstVFS,
			})
			if enqErr != nil {
				it.Skipped = true
				it.SkipReason = enqErr.Error()
				res.SkippedCount++
				failedLocal++
				continue
			}
			it.Queued = true
			it.TaskID = tk.ID
			it.TargetPath = dstVFS
			res.QueuedCount++
		}
		if failedLocal > 0 && res.QueuedCount == 0 {
			finishRun(store.AutoRuleRunFailed, fmt.Sprintf("命中 %d 个文件，入队全部失败（跳过 %d 个）", res.MatchedCount, res.SkippedCount))
			return res, errs.WrapWithDetail(errs.ErrNotSupported, "xfer", "auto_rule", "enqueue_all_failed", res.SummaryMsg, nil)
		}
	}

	status := store.AutoRuleRunOK
	if res.QueuedCount > 0 && res.QueuedCount < len(readyIndices) {
		status = store.AutoRuleRunPartial
	}
	summary := fmt.Sprintf("命中 %d 个文件，已入队 %d 个，跳过 %d 个", res.MatchedCount, res.QueuedCount, res.SkippedCount)
	finishRun(status, summary)
	return res, nil
}
