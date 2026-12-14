package xfer

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	stdpath "path"
	"path/filepath"
	"strings"
	"time"

	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/store"
	"github.com/lcq3327/rockpan/core/vfs"
)

const (
	// DirectionCloudCopy 与 DirectionCloudMove 标识异步跨网盘后台传输方向。
	DirectionCloudCopy = "cloud_copy"
	DirectionCloudMove = "cloud_move"

	// DefaultCloudStageThreshold 单文件达到该体积（50 MiB）时启用本地 .part 暂存以支持断点续传，低于该值走内存流式管道零落盘。
	DefaultCloudStageThreshold int64 = 50 * 1024 * 1024

	// PrefXferCloudConflictPolicy 持久化跨网盘后台传输默认同名冲突策略的 SQLite pref 键名。
	PrefXferCloudConflictPolicy = "xfer.cloud_conflict_policy.v1"

	// Stage* 标识异步跨网盘任务当前的细粒度运行阶段。
	StageStreaming       = "streaming"
	StageStagingDownload = "staging_download"
	StageUploading       = "uploading"
	StageDeletingSource  = "deleting_source"

	prefVFSAllowDelete     = "vfs.allow_delete.v1"
	maxCloudBatchTasks     = 2000
	maxCloudRecursiveDepth = 64
)

// CloudBatchOptions 描述跨网盘异步复制/移动入队参数。
type CloudBatchOptions struct {
	SrcPaths       []string
	DstDir         string
	Move           bool
	ConflictPolicy string // rename | skip | overwrite（空值读取默认配置 rename）
	AllowDelete    bool
}

// CloudBatchResult 汇总一次跨网盘异步入队的批次与任务清单。
type CloudBatchResult struct {
	BatchID        string           `json:"batch_id"`
	Mode           string           `json:"mode"`
	ConflictPolicy string           `json:"conflict_policy"`
	EnqueuedCount  int              `json:"enqueued_count"`
	CreatedDirs    int              `json:"created_dirs"`
	SkippedCount   int              `json:"skipped_count"`
	Tasks          []store.XferTask `json:"tasks"`
}

// CloudStageThreshold 返回当前引擎跨网盘大文件落地 .part 暂存的字节阈值。
func (e *Engine) CloudStageThreshold() int64 {
	if e == nil || e.cloudStageThreshold <= 0 {
		return DefaultCloudStageThreshold
	}
	return e.cloudStageThreshold
}

func (e *Engine) cloudStagingDirPath() string {
	if e != nil && strings.TrimSpace(e.cloudStagingDir) != "" {
		return e.cloudStagingDir
	}
	if e != nil && e.vfs != nil && strings.TrimSpace(e.vfs.StagingDir()) != "" {
		return filepath.Join(e.vfs.StagingDir(), "cloud-xfer")
	}
	return filepath.Join(os.TempDir(), "rockpan-cloud-xfer")
}

// NormalizeCloudConflictPolicy 校验并归一异步跨网盘同名冲突策略（仅允许 rename / skip / overwrite，默认 rename）。
func NormalizeCloudConflictPolicy(raw string) (string, bool) {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return string(vfs.ConflictRename), true
	}
	switch s {
	case string(vfs.ConflictRename), string(vfs.ConflictSkip), string(vfs.ConflictOverwrite):
		return s, true
	default:
		return string(vfs.ConflictRename), false
	}
}

// GetCloudConflictPolicy 读取当前持久化的异步跨网盘默认同名冲突策略。
func (e *Engine) GetCloudConflictPolicy(ctx context.Context) string {
	if e != nil && e.st != nil {
		if ctx == nil {
			var cancel context.CancelFunc
			ctx, cancel = context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
		}
		if raw, err := e.st.GetPref(ctx, PrefXferCloudConflictPolicy); err == nil {
			if norm, ok := NormalizeCloudConflictPolicy(raw); ok {
				return norm
			}
		}
	}
	return string(vfs.ConflictRename)
}

// SetCloudConflictPolicy 校验并持久化异步跨网盘默认同名冲突策略。
func (e *Engine) SetCloudConflictPolicy(ctx context.Context, raw string) (string, error) {
	norm, ok := NormalizeCloudConflictPolicy(raw)
	if !ok {
		return "", errs.WrapWithDetail(errs.ErrNotSupported, "xfer", "cloud_conflict_policy", "invalid_policy", "不支持的同名冲突策略，仅允许 rename / skip / overwrite", nil)
	}
	if e != nil && e.st != nil {
		if err := e.st.SetPref(ctx, PrefXferCloudConflictPolicy, norm); err != nil {
			return "", err
		}
	}
	return norm, nil
}

func (e *Engine) isDeleteGateEnabled(ctx context.Context) bool {
	if e == nil || e.st == nil {
		return false
	}
	if ctx == nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
	}
	v, err := e.st.GetPref(ctx, prefVFSAllowDelete)
	return err == nil && strings.TrimSpace(v) == "1"
}

func cleanCloudVFSPath(raw string) string {
	s := strings.ReplaceAll(strings.TrimSpace(raw), "\\", "/")
	if s == "" || s == "/" {
		return "/"
	}
	return stdpath.Clean("/" + strings.TrimPrefix(s, "/"))
}

// EnqueueCloudBatch 递归扫描跨网盘源条目、预建目标目录骨架并批量提交异步后台迁移任务。
func (e *Engine) EnqueueCloudBatch(ctx context.Context, opts CloudBatchOptions) (CloudBatchResult, error) {
	if e == nil || e.vfs == nil || e.st == nil {
		return CloudBatchResult{}, errs.WrapWithDetail(errs.ErrNotSupported, "xfer", "cloud_batch", "engine_unready", "传输引擎尚未就绪", nil)
	}
	if len(opts.SrcPaths) == 0 {
		return CloudBatchResult{}, errs.WrapWithDetail(errs.ErrNotSupported, "xfer", "cloud_batch", "empty_sources", "请至少选择一个源云端文件或文件夹", nil)
	}

	cleanDstDir := cleanCloudVFSPath(opts.DstDir)
	if cleanDstDir == "/" {
		return CloudBatchResult{}, errs.WrapWithDetail(errs.ErrPermission, "xfer", "cloud_batch", "root_forbidden", "不能直接写入虚拟根目录，请选择具体目标网盘", nil)
	}
	if opts.Move && !opts.AllowDelete {
		return CloudBatchResult{}, errs.WrapWithDetail(errs.ErrPermission, "xfer", "cloud_move", "delete_gate_disabled", "跨盘移动需要删除源文件，请先开启「云端删除保护开关」", nil)
	}

	var policy string
	if strings.TrimSpace(opts.ConflictPolicy) == "" {
		policy = e.GetCloudConflictPolicy(ctx)
	} else {
		var ok bool
		policy, ok = NormalizeCloudConflictPolicy(opts.ConflictPolicy)
		if !ok {
			return CloudBatchResult{}, errs.WrapWithDetail(errs.ErrNotSupported, "xfer", "cloud_batch", "invalid_policy", "不支持的同名冲突策略，仅允许 rename / skip / overwrite", nil)
		}
	}

	dstBind, _, err := e.vfs.Resolve(cleanDstDir)
	if err != nil {
		return CloudBatchResult{}, err
	}
	if dstBind.Mount.ReadOnly {
		return CloudBatchResult{}, errs.WrapWithDetail(errs.ErrPermission, dstBind.Driver.DriverName(), "cloud_batch", "read_only_mount", "目标网盘挂载点为只读模式，禁止写入", nil)
	}
	dstCaps := driver.InspectCapabilities(vfs.UnwrapDriver(dstBind.Driver), dstBind.Driver.DriverName())
	if !dstCaps.CanUpload && !dstCaps.CanMkdir {
		reason := strings.TrimSpace(dstCaps.ReadOnlyReason)
		if reason == "" {
			reason = "目标网盘驱动不支持写入操作"
		}
		return CloudBatchResult{}, errs.WrapWithDetail(errs.ErrNotSupported, dstBind.Driver.DriverName(), "cloud_batch", "dst_write_unsupported", reason, nil)
	}

	metaCtx, metaCancel := context.WithTimeout(ctx, 30*time.Second)
	defer metaCancel()

	dstEnt, err := e.vfs.Stat(metaCtx, cleanDstDir)
	if err != nil {
		return CloudBatchResult{}, err
	}
	if !dstEnt.IsDir {
		return CloudBatchResult{}, errs.WrapWithDetail(errs.ErrNotDir, "xfer", "cloud_batch", "dst_not_dir", "目标路径不是文件夹", nil)
	}

	direction := DirectionCloudCopy
	modeLabel := "copy"
	if opts.Move {
		direction = DirectionCloudMove
		modeLabel = "move"
	}
	batchID := newXferID("cb")
	res := CloudBatchResult{
		BatchID:        batchID,
		Mode:           modeLabel,
		ConflictPolicy: policy,
		Tasks:          []store.XferTask{},
	}

	appendTask := func(srcVFS, dstVFS string, size int64) error {
		if len(res.Tasks) >= maxCloudBatchTasks {
			return errs.WrapWithDetail(errs.ErrNotSupported, "xfer", "cloud_batch", "batch_limit_exceeded", fmt.Sprintf("单批次跨网盘迁移最多支持 %d 个文件", maxCloudBatchTasks), nil)
		}
		t, saveErr := e.enqueueCloudTask(ctx, direction, dstBind.Mount.AccountID, srcVFS, dstVFS, batchID, size, policy)
		if saveErr != nil {
			return saveErr
		}
		res.Tasks = append(res.Tasks, t)
		res.EnqueuedCount++
		return nil
	}

	ensureDir := func(dirVFS string) (created bool, err error) {
		ent, stErr := e.vfs.Stat(metaCtx, dirVFS)
		if stErr == nil {
			if !ent.IsDir {
				return false, errs.WrapWithDetail(errs.ErrNotDir, "xfer", "cloud_batch", "target_is_file", "目标同名路径已是文件，无法合并为文件夹", nil)
			}
			return false, nil
		}
		if !errors.Is(stErr, errs.ErrNotFound) {
			return false, stErr
		}
		if mkErr := e.vfs.MakeDir(metaCtx, dirVFS); mkErr != nil {
			if errors.Is(mkErr, errs.ErrAlreadyExists) {
				return false, nil
			}
			return false, mkErr
		}
		return true, nil
	}

	for _, rawSrc := range opts.SrcPaths {
		cleanSrc := cleanCloudVFSPath(rawSrc)
		if cleanSrc == "/" {
			return CloudBatchResult{}, errs.WrapWithDetail(errs.ErrPermission, "xfer", "cloud_batch", "root_forbidden", "不能直接迁移虚拟根目录", nil)
		}
		srcBind, _, resErr := e.vfs.Resolve(cleanSrc)
		if resErr != nil {
			return CloudBatchResult{}, resErr
		}
		if cleanSrc == srcBind.Mount.VFSPath {
			return CloudBatchResult{}, errs.WrapWithDetail(errs.ErrPermission, "xfer", "cloud_batch", "mount_root_forbidden", "不能直接迁移顶层网盘挂载点", nil)
		}
		if opts.Move {
			if srcBind.Mount.ReadOnly {
				return CloudBatchResult{}, errs.WrapWithDetail(errs.ErrPermission, srcBind.Driver.DriverName(), "cloud_move", "read_only_mount", "源网盘挂载点为只读模式，禁止移动（可使用复制）", nil)
			}
			srcCaps := driver.InspectCapabilities(vfs.UnwrapDriver(srcBind.Driver), srcBind.Driver.DriverName())
			if !srcCaps.CanDelete {
				return CloudBatchResult{}, errs.WrapWithDetail(errs.ErrNotSupported, srcBind.Driver.DriverName(), "cloud_move", "src_delete_unsupported", "源网盘驱动不支持删除操作，无法执行跨盘移动", nil)
			}
		}

		srcEnt, stErr := e.vfs.Stat(metaCtx, cleanSrc)
		if stErr != nil {
			return CloudBatchResult{}, stErr
		}
		if srcEnt.IsDir && (cleanDstDir == cleanSrc || strings.HasPrefix(cleanDstDir, cleanSrc+"/")) {
			return CloudBatchResult{}, errs.WrapWithDetail(errs.ErrNotSupported, "xfer", "cloud_batch", "copy_into_self", "不能将文件夹迁移到其自身或子目录内", nil)
		}

		leaf := stdpath.Base(cleanSrc)
		if !srcEnt.IsDir {
			dstPath := stdpath.Join(cleanDstDir, leaf)
			if dstPath == cleanSrc && opts.Move {
				res.SkippedCount++
				continue
			}
			if enqErr := appendTask(cleanSrc, dstPath, srcEnt.Size); enqErr != nil {
				return CloudBatchResult{}, enqErr
			}
			continue
		}

		_, dstRootDir, skipDir, _, cErr := e.vfs.ResolveConflict(metaCtx, cleanDstDir, leaf, vfs.ConflictPolicy(policy))
		if cErr != nil {
			return CloudBatchResult{}, cErr
		}
		if skipDir {
			res.SkippedCount++
			continue
		}
		createdRoot, mkErr := ensureDir(dstRootDir)
		if mkErr != nil {
			return CloudBatchResult{}, mkErr
		}
		if createdRoot {
			res.CreatedDirs++
		}

		type dirNode struct {
			srcDir string
			dstDir string
			depth  int
		}
		queue := []dirNode{{srcDir: cleanSrc, dstDir: dstRootDir, depth: 0}}
		filesInTree := 0

		for len(queue) > 0 {
			cur := queue[0]
			queue = queue[1:]
			if cur.depth > maxCloudRecursiveDepth {
				return CloudBatchResult{}, errs.WrapWithDetail(errs.ErrNotSupported, "xfer", "cloud_batch", "max_depth_exceeded", "目录嵌套层级超过 64 层上限", nil)
			}

			listCtx, listCancel := context.WithTimeout(ctx, 60*time.Second)
			children, lsErr := e.vfs.List(listCtx, cur.srcDir)
			listCancel()
			if lsErr != nil {
				return CloudBatchResult{}, lsErr
			}

			for _, ch := range children {
				chSrc := stdpath.Join(cur.srcDir, ch.Name)
				chDst := stdpath.Join(cur.dstDir, ch.Name)
				if ch.IsDir {
					targetSub := chDst
					if policy == string(vfs.ConflictRename) {
						_, resolvedSub, skipSub, _, scErr := e.vfs.ResolveConflict(metaCtx, cur.dstDir, ch.Name, vfs.ConflictRename)
						if scErr != nil {
							return CloudBatchResult{}, scErr
						}
						if skipSub {
							continue
						}
						targetSub = resolvedSub
					}
					createdSub, subErr := ensureDir(targetSub)
					if subErr != nil {
						return CloudBatchResult{}, subErr
					}
					if createdSub {
						res.CreatedDirs++
					}
					queue = append(queue, dirNode{srcDir: chSrc, dstDir: targetSub, depth: cur.depth + 1})
					continue
				}

				filesInTree++
				if enqErr := appendTask(chSrc, chDst, ch.Size); enqErr != nil {
					return CloudBatchResult{}, enqErr
				}
			}
		}

		if filesInTree == 0 && opts.Move && opts.AllowDelete {
			_ = e.vfs.Remove(metaCtx, cleanSrc)
		}
	}

	e.notifyWake()
	return res, nil
}

func (e *Engine) enqueueSingleCloudCopy(
	ctx context.Context,
	dstAccountID string,
	srcVFSPath string,
	dstVFSPath string,
	batchID string,
	size int64,
	conflictPolicy string,
) (store.XferTask, error) {
	t, err := e.enqueueCloudTask(ctx, DirectionCloudCopy, dstAccountID, srcVFSPath, dstVFSPath, batchID, size, conflictPolicy)
	if err != nil {
		return store.XferTask{}, err
	}
	e.notifyWake()
	return t, nil
}

func (e *Engine) enqueueCloudTask(
	ctx context.Context,
	direction string,
	dstAccountID string,
	srcVFSPath string,
	dstVFSPath string,
	batchID string,
	size int64,
	conflictPolicy string,
) (store.XferTask, error) {
	if e == nil || e.st == nil {
		return store.XferTask{}, errs.WrapWithDetail(errs.ErrNotSupported, "xfer", "cloud_enqueue", "engine_unready", "传输引擎尚未就绪", nil)
	}
	normPol, _ := NormalizeCloudConflictPolicy(conflictPolicy)
	taskID := newXferID("xf")
	localPath := ""
	if size >= e.CloudStageThreshold() {
		localPath = filepath.Join(e.cloudStagingDirPath(), taskID+".staged")
	}
	t := store.XferTask{
		ID:             taskID,
		AccountID:      dstAccountID,
		Direction:      direction,
		LocalPath:      localPath,
		VFSPath:        dstVFSPath,
		SrcVFSPath:     srcVFSPath,
		ConflictPolicy: normPol,
		BatchID:        batchID,
		TotalBytes:     size,
		DoneBytes:      0,
		Status:         "queued",
	}
	if err := e.st.SaveXferTask(ctx, t); err != nil {
		return store.XferTask{}, err
	}
	return t, nil
}

func (e *Engine) executeCloudTransfer(ctx context.Context, task store.XferTask, entry *runningEntry) error {
	if e.vfs == nil {
		return errs.WrapWithDetail(errs.ErrNotSupported, "xfer", "cloud_transfer", "vfs_unready", "虚拟文件系统尚未初始化", nil)
	}
	rt := e.markTaskActive(task.ID, task.Direction)
	defer e.markTaskInactive(task.ID)

	isPausedFn := func() bool {
		return e.checkTaskPaused(task.ID, entry)
	}
	if isPausedFn() {
		return errTaskPaused
	}

	if strings.TrimSpace(task.SrcVFSPath) == "" || strings.TrimSpace(task.VFSPath) == "" {
		return errs.WrapWithDetail(errs.ErrNotSupported, "xfer", "cloud_transfer", "empty_path", "源路径与目标路径均不能为空", nil)
	}

	policy, ok := NormalizeCloudConflictPolicy(task.ConflictPolicy)
	if !ok {
		policy = string(vfs.ConflictRename)
	}

	metaCtx, metaCancel := context.WithTimeout(ctx, 30*time.Second)
	srcEnt, err := e.vfs.Stat(metaCtx, task.SrcVFSPath)
	metaCancel()
	if err != nil {
		e.recordCloudOpLog(task.BatchID, task.Direction, task.SrcVFSPath, task.VFSPath, "failed", err.Error())
		return err
	}
	if srcEnt.IsDir {
		dirErr := errs.Wrap(errs.ErrIsDir, "xfer", "cloud_transfer", nil)
		e.recordCloudOpLog(task.BatchID, task.Direction, task.SrcVFSPath, task.VFSPath, "failed", dirErr.Error())
		return dirErr
	}

	total := task.TotalBytes
	if srcEnt.Size > 0 {
		total = srcEnt.Size
	}

	resCtx, resCancel := context.WithTimeout(ctx, 30*time.Second)
	_, finalDstVFS, skip, _, cErr := e.vfs.ResolveConflict(resCtx, stdpath.Dir(task.VFSPath), stdpath.Base(task.VFSPath), vfs.ConflictPolicy(policy))
	resCancel()
	if cErr != nil {
		e.recordCloudOpLog(task.BatchID, task.Direction, task.SrcVFSPath, task.VFSPath, "failed", cErr.Error())
		return cErr
	}
	if skip {
		e.persistTaskOnlyProgress(task.ID, total, total)
		e.recordCloudOpLog(task.BatchID, task.Direction, task.SrcVFSPath, finalDstVFS, "skipped", "")
		return nil
	}
	if finalDstVFS != "" && finalDstVFS != task.VFSPath {
		if e.st != nil {
			uCtx, uCancel := context.WithTimeout(ctx, 5*time.Second)
			_ = e.st.UpdateXferDestination(uCtx, task.ID, finalDstVFS)
			uCancel()
		}
		task.VFSPath = finalDstVFS
	}

	preDeleteOnOverwrite := policy == string(vfs.ConflictOverwrite)
	threshold := e.CloudStageThreshold()

	// 若 Stat 未返回文件长度且非 0B 占位，先探测链接 Content-Length 再决定直通还是暂存落盘。
	_, isPlaceholder := e.vfs.IsZeroBytePlaceholder(task.SrcVFSPath)
	var prefetchedLink *driver.ResolvedLink
	if !isPlaceholder && total == 0 {
		lCtx, lCancel := context.WithTimeout(ctx, 30*time.Second)
		lk, _, lErr := e.vfs.ResolveLink(lCtx, task.SrcVFSPath, make(http.Header))
		lCancel()
		if lErr != nil {
			e.recordCloudOpLog(task.BatchID, task.Direction, task.SrcVFSPath, task.VFSPath, "failed", lErr.Error())
			return lErr
		}
		prefetchedLink = lk
		if lk.ContentLength > 0 {
			total = lk.ContentLength
		}
	}

	var xferErr error
	if isPlaceholder || total < threshold {
		xferErr = e.streamCloudToCloud(ctx, task, srcEnt, total, isPlaceholder, prefetchedLink, preDeleteOnOverwrite, isPausedFn)
	} else {
		xferErr = e.stagedCloudToCloud(ctx, task, entry, rt, srcEnt, total, preDeleteOnOverwrite, isPausedFn)
	}
	if xferErr != nil {
		if !errors.Is(xferErr, errTaskPaused) {
			e.recordCloudOpLog(task.BatchID, task.Direction, task.SrcVFSPath, task.VFSPath, "failed", xferErr.Error())
		}
		return xferErr
	}

	// cloud_move 仅在确认目标写入完整成功后才执行源文件删除，失败绝不丢源。
	if task.Direction == DirectionCloudMove {
		e.setTaskStage(task.ID, StageDeletingSource)
		delCtx, delCancel := context.WithTimeout(ctx, 30*time.Second)
		allowed := e.isDeleteGateEnabled(delCtx)
		if !allowed {
			delCancel()
			gateErr := errs.WrapWithDetail(errs.ErrPermission, "xfer", "cloud_move", "delete_gate_disabled", "目标文件已写入完成，但「云端删除保护开关」当前关闭，已安全保留源文件", nil)
			e.recordCloudOpLog(task.BatchID, task.Direction, task.SrcVFSPath, task.VFSPath, "failed", gateErr.Error())
			return gateErr
		}
		rmErr := e.vfs.Remove(delCtx, task.SrcVFSPath)
		delCancel()
		if rmErr != nil {
			e.recordCloudOpLog(task.BatchID, task.Direction, task.SrcVFSPath, task.VFSPath, "failed", rmErr.Error())
			return rmErr
		}
	}

	e.persistTaskOnlyProgress(task.ID, total, total)
	e.recordCloudOpLog(task.BatchID, task.Direction, task.SrcVFSPath, task.VFSPath, "ok", "")
	return nil
}

func (e *Engine) streamCloudToCloud(
	ctx context.Context,
	task store.XferTask,
	srcEnt driver.Entry,
	total int64,
	isPlaceholder bool,
	prefetchedLink *driver.ResolvedLink,
	preDeleteOnOverwrite bool,
	isPausedFn func() bool,
) error {
	e.setTaskStage(task.ID, StageStreaming)

	if isPlaceholder {
		return e.vfs.PutStream(ctx, task.VFSPath, bytes.NewReader(nil), 0, srcEnt.ModTime, preDeleteOnOverwrite)
	}

	lk := prefetchedLink
	if lk == nil {
		mCtx, mCancel := context.WithTimeout(ctx, 30*time.Second)
		var lErr error
		lk, _, lErr = e.vfs.ResolveLink(mCtx, task.SrcVFSPath, make(http.Header))
		mCancel()
		if lErr != nil {
			return lErr
		}
	}
	if lk.ContentLength == 0 {
		return e.vfs.PutStream(ctx, task.VFSPath, bytes.NewReader(nil), 0, srcEnt.ModTime, preDeleteOnOverwrite)
	}
	if lk.ContentLength > 0 {
		total = lk.ContentLength
	}
	if lk.OpenRange == nil {
		return errs.WrapWithDetail(errs.ErrNotSupported, "xfer", "cloud_copy", "open_range_unsupported", "源文件链接不支持流式读取", nil)
	}

	streamCtx, streamCancel := context.WithCancel(ctx)
	defer streamCancel()

	rc, openErr := lk.OpenRange(streamCtx, 0, -1)
	if openErr != nil {
		if isPausedFn() {
			return errTaskPaused
		}
		return openErr
	}
	defer rc.Close()

	var reader io.Reader = newIdleWatchReader(streamCtx, rc, e.idleTimeout, isPausedFn)
	if e.throttle != nil {
		reader = e.throttle.WrapReader(streamCtx, reader, DirectionDownload, task.ID)
	}

	pr, pw := io.Pipe()
	pumpErrCh := make(chan error, 1)
	go func() {
		buf := make([]byte, 128*1024)
		var done int64
		lastFlush := time.Now()
		var copyErr error

		for {
			n, rErr := reader.Read(buf)
			if n > 0 {
				var idleTimer *time.Timer
				if e.idleTimeout > 0 {
					idleTimer = time.AfterFunc(e.idleTimeout, func() {
						_ = pr.CloseWithError(errs.WrapWithDetail(
							errs.ErrNetwork,
							"xfer",
							"cloud_pipe",
							"idle_timeout",
							fmt.Sprintf("跨网盘流式写入连续 %s 无进展，已安全中断", e.idleTimeout),
							context.DeadlineExceeded,
						))
						streamCancel()
					})
				}
				wn, wErr := pw.Write(buf[:n])
				if idleTimer != nil {
					idleTimer.Stop()
				}
				if wn > 0 {
					done += int64(wn)
					e.recordBytes(task.ID, int64(wn))
					if time.Since(lastFlush) >= 300*time.Millisecond {
						e.persistTaskOnlyProgress(task.ID, done, total)
						lastFlush = time.Now()
					}
				}
				if wErr != nil {
					copyErr = wErr
					break
				}
			}
			if rErr != nil {
				if !errors.Is(rErr, io.EOF) {
					copyErr = rErr
				}
				break
			}
		}

		if copyErr != nil {
			_ = pw.CloseWithError(copyErr)
		} else {
			_ = pw.Close()
		}
		pumpErrCh <- copyErr
	}()

	var uploadReader io.Reader = pr
	if e.throttle != nil {
		uploadReader = e.throttle.WrapReader(streamCtx, pr, DirectionUpload, task.ID)
	}
	putErr := e.vfs.PutStream(streamCtx, task.VFSPath, uploadReader, total, srcEnt.ModTime, preDeleteOnOverwrite)
	_ = pr.Close()
	streamCancel()
	_ = rc.Close()
	pumpErr := <-pumpErrCh

	if isPausedFn() || errors.Is(putErr, errTaskPaused) || errors.Is(pumpErr, errTaskPaused) {
		return errTaskPaused
	}
	if putErr != nil {
		if pumpErr != nil &&
			!errors.Is(pumpErr, io.ErrClosedPipe) &&
			!errors.Is(pumpErr, context.Canceled) &&
			!errors.Is(pumpErr, os.ErrClosed) &&
			(errors.Is(putErr, io.ErrClosedPipe) || errors.Is(putErr, context.Canceled)) {
			return pumpErr
		}
		return putErr
	}
	if pumpErr != nil {
		return pumpErr
	}
	e.persistTaskOnlyProgress(task.ID, total, total)
	return nil
}

type cloudUploadProgressReader struct {
	r         io.Reader
	engine    *Engine
	taskID    string
	baseDone  int64
	total     int64
	uploaded  int64
	lastFlush time.Time
}

func (r *cloudUploadProgressReader) Read(p []byte) (int, error) {
	n, err := r.r.Read(p)
	if n > 0 {
		r.uploaded += int64(n)
		r.engine.recordBytes(r.taskID, int64(n))
		if time.Since(r.lastFlush) >= 300*time.Millisecond {
			curDone := r.baseDone + r.uploaded/2
			if r.total > 0 && curDone > r.total {
				curDone = r.total
			}
			r.engine.persistTaskOnlyProgress(r.taskID, curDone, r.total)
			r.lastFlush = time.Now()
		}
	}
	return n, err
}

func (e *Engine) stagedCloudToCloud(
	ctx context.Context,
	task store.XferTask,
	entry *runningEntry,
	rt *taskRuntime,
	srcEnt driver.Entry,
	total int64,
	preDeleteOnOverwrite bool,
	isPausedFn func() bool,
) error {
	stagedPath := strings.TrimSpace(task.LocalPath)
	if stagedPath == "" {
		stagedPath = filepath.Join(e.cloudStagingDirPath(), task.ID+".staged")
		task.LocalPath = stagedPath
		if e.st != nil {
			uCtx, uCancel := context.WithTimeout(ctx, 5*time.Second)
			_ = e.st.UpdateXferLocalPath(uCtx, task.ID, stagedPath)
			uCancel()
		}
	}
	if err := os.MkdirAll(filepath.Dir(stagedPath), 0o700); err != nil {
		return err
	}

	alreadyStaged := false
	if fi, stErr := os.Stat(stagedPath); stErr == nil && !fi.IsDir() && total > 0 && fi.Size() == total {
		alreadyStaged = true
	}

	if !alreadyStaged {
		e.setTaskStage(task.ID, StageStagingDownload)
		dlTask := task
		dlTask.VFSPath = task.SrcVFSPath
		dlTask.LocalPath = stagedPath
		dlTask.TotalBytes = total

		dlErr := e.downloadToLocalFile(ctx, dlTask, entry, rt, func(d, tot int64) {
			scaled := d / 2
			if tot > 0 && scaled >= tot {
				scaled = tot - 1
			}
			e.persistTaskOnlyProgress(task.ID, scaled, tot)
		})
		if dlErr != nil {
			return dlErr
		}
	}

	if isPausedFn() {
		return errTaskPaused
	}

	e.setTaskStage(task.ID, StageUploading)
	if rt != nil {
		rt.win.reset(time.Now())
	}

	inFile, err := os.Open(stagedPath)
	if err != nil {
		return err
	}
	fi, stErr := inFile.Stat()
	if stErr != nil {
		_ = inFile.Close()
		return stErr
	}
	actualSize := fi.Size()
	if actualSize > 0 {
		total = actualSize
	}

	var reader io.Reader = newIdleWatchReader(ctx, inFile, e.idleTimeout, isPausedFn)
	if e.throttle != nil {
		reader = e.throttle.WrapReader(ctx, reader, DirectionUpload, task.ID)
	}
	progressR := &cloudUploadProgressReader{
		r:         reader,
		engine:    e,
		taskID:    task.ID,
		baseDone:  total / 2,
		total:     total,
		lastFlush: time.Now(),
	}

	putErr := e.vfs.PutStream(ctx, task.VFSPath, progressR, actualSize, srcEnt.ModTime, preDeleteOnOverwrite)
	_ = inFile.Close()
	if putErr != nil {
		if isPausedFn() {
			return errTaskPaused
		}
		return putErr
	}

	_ = os.Remove(stagedPath)
	_ = os.Remove(stagedPath + ".part")
	e.persistTaskOnlyProgress(task.ID, total, total)
	return nil
}

func (e *Engine) recordCloudOpLog(batchID, direction, srcPath, dstPath, status, errMsg string) {
	if e == nil || e.st == nil {
		return
	}
	bID := strings.TrimSpace(batchID)
	if bID == "" {
		bID = "cloud-xfer"
	}
	opType := "copy"
	if direction == DirectionCloudMove {
		opType = "move"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_, _ = e.st.InsertOpLog(ctx, store.OpLog{
		BatchID: bID,
		OpType:  opType,
		SrcPath: srcPath,
		DstPath: dstPath,
		Status:  status,
		ErrMsg:  errMsg,
		TS:      time.Now().Unix(),
	})
}
