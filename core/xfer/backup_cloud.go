package xfer

import (
	"context"
	"errors"
	stdpath "path"
	"sort"
	"strings"
	"time"

	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/store"
	"github.com/lcq3327/rockpan/core/vfs"
)

func normalizeEntryHash(raw string) (algo, hexVal string) {
	pAlgo, pHex := parseRemoteHash(raw)
	if pHex == "" {
		return "", ""
	}
	if pAlgo != "" {
		return pAlgo, pHex
	}
	switch len(pHex) {
	case 64:
		return "sha256", pHex
	case 40:
		return "sha1", pHex
	case 32:
		return "md5", pHex
	default:
		return "", ""
	}
}

// cloudHashesComparable 仅在两端均提供了非空且同一算法（sha256/sha1/md5）的内容摘要时才允许直接比对，避免不同网盘哈希算法混用造成误判。
func cloudHashesComparable(rawA, rawB string) (comparable bool, equal bool) {
	algoA, hexA := normalizeEntryHash(rawA)
	algoB, hexB := normalizeEntryHash(rawB)
	if algoA == "" || algoB == "" || algoA != algoB {
		return false, false
	}
	return true, hexA == hexB
}

func (e *Engine) executeCloudBackupSpecV2(ctx context.Context, job store.BackupJob) (BackupRunReport, error) {
	srcRoot := cleanCloudVFSPath(job.SourceVFSDir)
	dstRoot := cleanCloudVFSPath(job.RemoteVFSDir)
	if srcRoot == "/" || dstRoot == "/" {
		return BackupRunReport{}, errs.WrapWithDetail(
			errs.ErrNotSupported,
			"xfer",
			"cloud_backup_scan",
			"invalid_vfs_dir",
			"云端同步源目录和目标目录均必须指向已挂载网盘内的路径",
			nil,
		)
	}
	if dstRoot == srcRoot || strings.HasPrefix(dstRoot, srcRoot+"/") || strings.HasPrefix(srcRoot, dstRoot+"/") {
		return BackupRunReport{}, errs.WrapWithDetail(
			errs.ErrNotSupported,
			"xfer",
			"cloud_backup_scan",
			"sync_path_overlap",
			"源云端目录与目标云端目录不能相同或互为父子目录",
			nil,
		)
	}

	metaCtx, metaCancel := context.WithTimeout(ctx, 30*time.Second)
	srcStat, err := e.vfs.Stat(metaCtx, srcRoot)
	metaCancel()
	if err != nil {
		return BackupRunReport{}, err
	}
	if !srcStat.IsDir {
		return BackupRunReport{}, errs.WrapWithDetail(
			errs.ErrNotDir,
			"xfer",
			"cloud_backup_scan",
			"invalid_src_dir",
			"云盘同步源路径不是文件夹",
			nil,
		)
	}

	dstBind, _, err := e.vfs.Resolve(dstRoot)
	if err != nil {
		return BackupRunReport{}, err
	}
	if dstBind.Mount.ReadOnly {
		return BackupRunReport{}, errs.WrapWithDetail(errs.ErrPermission, dstBind.Driver.DriverName(), "cloud_backup_scan", "read_only_mount", "目标网盘挂载点为只读模式，禁止写入同步备份", nil)
	}
	dstCaps := driver.InspectCapabilities(vfs.UnwrapDriver(dstBind.Driver), dstBind.Driver.DriverName())
	if !dstCaps.CanUpload && !dstCaps.CanMkdir {
		reason := strings.TrimSpace(dstCaps.ReadOnlyReason)
		if reason == "" {
			reason = "目标网盘驱动不支持写入或新建目录操作"
		}
		return BackupRunReport{}, errs.WrapWithDetail(errs.ErrNotSupported, dstBind.Driver.DriverName(), "cloud_backup_scan", "dst_write_unsupported", reason, nil)
	}

	dstAccountID := strings.TrimSpace(job.AccountID)
	if dstAccountID == "" {
		dstAccountID = dstBind.Mount.AccountID
	}

	persistState := e.isBackupJobPersisted(ctx, job.ID)
	report := BackupRunReport{
		BackupSummary: BackupSummary{JobID: job.ID},
	}

	if e.isBackupWifiBlocked(job) {
		report.SkippedByNetwork = true
		report.Message = "当前非 Wi-Fi 网络，已按仅 Wi-Fi 策略跳过本次云盘同步"
		if persistState {
			_ = e.st.UpdateBackupJobRun(ctx, job.ID, report.Message)
		}
		return report, nil
	}

	if e.backupSched != nil {
		e.backupSched.ReconcilePending(ctx)
	}

	// 跨网盘同步开始前先刷新源/目标目录子树缓存，避免高 TTL 档位缓存掩盖外部网盘端的新增或修改。
	e.vfs.InvalidatePath(srcRoot)
	e.vfs.InvalidatePath(dstRoot)

	stateMap := make(map[string]store.BackupState)
	if persistState {
		if states, sErr := e.st.ListBackupStatesByJob(ctx, job.ID); sErr == nil {
			for _, st := range states {
				stateMap[st.RelPath] = st
			}
		}
	}

	matcher := NewBackupIgnoreMatcher(job.IgnoreRules)
	ensuredDirs := make(map[string]map[string]driver.Entry)
	seenSourceFiles := make(map[string]struct{})
	seenSourceDirs := make(map[string]struct{})
	ignoredSourceFiles := make(map[string]struct{})
	ignoredSourceDirs := make(map[string]struct{})
	schedRunning := e.backupSched != nil && e.backupSched.IsRunning()
	runBatchID := newXferID("csync")

	ensureRemoteDirAndIndex := func(remoteDir string) (map[string]driver.Entry, error) {
		if idx, ok := ensuredDirs[remoteDir]; ok {
			return idx, nil
		}
		lCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
		entries, listErr := e.vfs.List(lCtx, remoteDir)
		cancel()
		if listErr != nil {
			if errors.Is(listErr, errs.ErrNotFound) {
				if mkErr := e.mkdirAllVFS(ctx, remoteDir, &report.BackupSummary); mkErr != nil {
					return nil, mkErr
				}
				entries = nil
			} else {
				return nil, listErr
			}
		}
		idx := make(map[string]driver.Entry, len(entries))
		for _, ent := range entries {
			idx[ent.Name] = ent
		}
		ensuredDirs[remoteDir] = idx
		return idx, nil
	}

	recordFileFailure := func(relSlash string, size, mtime int64, hashStr string, failErr error) {
		nowTS := time.Now().Unix()
		errMsg := failErr.Error()
		if persistState {
			_ = e.st.UpsertBackupState(ctx, store.BackupState{
				JobID:     job.ID,
				RelPath:   relSlash,
				Size:      size,
				MTime:     mtime,
				Hash:      hashStr,
				SyncedAt:  nowTS,
				FailCount: backupMaxFileRetries,
				LastErr:   errMsg,
			})
		}
		report.FailedCount++
		report.Failures = append(report.Failures, BackupFailureItem{
			RelPath:   relSlash,
			FailCount: backupMaxFileRetries,
			LastErr:   errMsg,
			UpdatedAt: nowTS,
		})
	}

	if _, err := ensureRemoteDirAndIndex(dstRoot); err != nil {
		if persistState {
			_ = e.st.UpdateBackupJobRun(ctx, job.ID, "目标目录不可用: "+err.Error())
		}
		return report, err
	}

	type cloudWalkNode struct {
		srcDir string
		relDir string
		depth  int
	}
	queue := []cloudWalkNode{{srcDir: srcRoot, relDir: "", depth: 0}}

	for len(queue) > 0 {
		if ctx.Err() != nil {
			if persistState {
				_ = e.st.UpdateBackupJobRun(ctx, job.ID, "扫描已取消: "+ctx.Err().Error())
			}
			return report, ctx.Err()
		}

		cur := queue[0]
		queue = queue[1:]
		if cur.depth > maxCloudRecursiveDepth {
			recordFileFailure(cur.relDir, 0, 0, "", errs.WrapWithDetail(errs.ErrNotSupported, "xfer", "cloud_backup_scan", "max_depth_exceeded", "目录嵌套层级超过 64 层上限", nil))
			continue
		}

		var entries []driver.Entry
		listErr := retryBackupStep(ctx, backupMaxFileRetries, func() error {
			lCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
			defer cancel()
			var lErr error
			entries, lErr = e.vfs.List(lCtx, cur.srcDir)
			return lErr
		})
		if listErr != nil {
			if cur.relDir == "" {
				if persistState {
					_ = e.st.UpdateBackupJobRun(ctx, job.ID, "扫描源目录失败: "+listErr.Error())
				}
				return report, listErr
			}
			recordFileFailure(cur.relDir, 0, 0, "", listErr)
			continue
		}

		sort.Slice(entries, func(i, j int) bool {
			return entries[i].Name < entries[j].Name
		})

		for _, srcEnt := range entries {
			if ctx.Err() != nil {
				return report, ctx.Err()
			}
			relSlash := srcEnt.Name
			if cur.relDir != "" {
				relSlash = cur.relDir + "/" + srcEnt.Name
			}
			srcEntryVFS := stdpath.Join(cur.srcDir, srcEnt.Name)
			targetVFSPath := stdpath.Join(dstRoot, relSlash)

			if srcEnt.IsDir {
				if matcher.IsIgnored(relSlash, true) {
					report.IgnoredCount++
					ignoredSourceDirs[relSlash] = struct{}{}
					continue
				}
				seenSourceDirs[relSlash] = struct{}{}
				_ = retryBackupStep(ctx, backupMaxFileRetries, func() error {
					_, dErr := ensureRemoteDirAndIndex(targetVFSPath)
					return dErr
				})
				queue = append(queue, cloudWalkNode{
					srcDir: srcEntryVFS,
					relDir: relSlash,
					depth:  cur.depth + 1,
				})
				continue
			}

			if matcher.IsIgnored(relSlash, false) {
				report.IgnoredCount++
				ignoredSourceFiles[relSlash] = struct{}{}
				continue
			}

			seenSourceFiles[relSlash] = struct{}{}
			report.ScannedFiles++

			srcSize := srcEnt.Size
			srcMTime := srcEnt.ModTime.Unix()
			srcHash := strings.TrimSpace(srcEnt.Hash)
			targetVFSDir := stdpath.Dir(targetVFSPath)
			targetRemoteName := stdpath.Base(targetVFSPath)

			var remoteIdx map[string]driver.Entry
			dirErr := retryBackupStep(ctx, backupMaxFileRetries, func() error {
				var idxErr error
				remoteIdx, idxErr = ensureRemoteDirAndIndex(targetVFSDir)
				return idxErr
			})
			if dirErr != nil {
				recordFileFailure(relSlash, srcSize, srcMTime, srcHash, dirErr)
				continue
			}

			existing, existsRemote := remoteIdx[targetRemoteName]
			isRemoteFile := existsRemote && !existing.IsDir
			dstHash := strings.TrimSpace(existing.Hash)

			prevState, hasPrev := stateMap[relSlash]
			hasValidBaseline := hasPrev && prevState.FailCount == 0
			inFlight := schedRunning && e.backupSched.IsPathPending(job.ID, relSlash)

			srcPrevComp, srcPrevEq := cloudHashesComparable(srcHash, prevState.Hash)
			srcDstComp, srcDstEq := cloudHashesComparable(srcHash, dstHash)

			// 1. 基线命中（大小与源端修改时间未变且同算法 Hash 未发生变更，目标存在且非在途传输）直接跳过。
			if !inFlight && hasValidBaseline && isRemoteFile &&
				prevState.Size == srcSize && prevState.MTime == srcMTime && existing.Size == srcSize &&
				!(job.VerifyHash && srcPrevComp && !srcPrevEq) {
				report.SkippedCount++
				continue
			}

			sameSize := isRemoteFile && existing.Size == srcSize
			notNewer := isRemoteFile && (existing.ModTime.IsZero() || srcEnt.ModTime.IsZero() || !srcEnt.ModTime.After(existing.ModTime.Add(2*time.Second)))

			// 2. 零下载同算法 Hash 摘要比对：仅对比两端远端或上次快照返回的 metadata Hash，绝不下载文件本体做 Hash。
			if job.VerifyHash && sameSize {
				if srcDstComp && srcDstEq {
					report.SkippedCount++
					report.HashSkippedCount++
					if persistState && !inFlight {
						_ = e.st.UpsertBackupState(ctx, store.BackupState{
							JobID:     job.ID,
							RelPath:   relSlash,
							Size:      srcSize,
							MTime:     srcMTime,
							Hash:      srcHash,
							SyncedAt:  time.Now().Unix(),
							FailCount: 0,
						})
					}
					continue
				}
				if !inFlight && hasValidBaseline && !srcDstComp && srcPrevComp && srcPrevEq {
					report.SkippedCount++
					report.HashSkippedCount++
					if persistState {
						_ = e.st.UpsertBackupState(ctx, store.BackupState{
							JobID:     job.ID,
							RelPath:   relSlash,
							Size:      srcSize,
							MTime:     srcMTime,
							Hash:      srcHash,
							SyncedAt:  time.Now().Unix(),
							FailCount: 0,
						})
					}
					continue
				}
			}

			// 3. size + mtime 兜底增量跳过（若两盘给出了同算法不同 Hash 且启用 VerifyHash，则不允许误跳过）。
			if sameSize && notNewer && !(job.VerifyHash && srcDstComp && !srcDstEq) && !(hasPrev && prevState.FailCount > 0) {
				report.SkippedCount++
				if persistState && !inFlight {
					recordedHash := srcHash
					if recordedHash == "" {
						recordedHash = prevState.Hash
					}
					_ = e.st.UpsertBackupState(ctx, store.BackupState{
						JobID:     job.ID,
						RelPath:   relSlash,
						Size:      srcSize,
						MTime:     srcMTime,
						Hash:      recordedHash,
						SyncedAt:  time.Now().Unix(),
						FailCount: 0,
					})
				}
				continue
			}

			// 4. 复用第一批异步 cloud_copy 队列执行跨盘冗余复制（支持覆盖目标与 3 次重试）。
			var task store.XferTask
			enqErr := retryBackupStep(ctx, backupMaxFileRetries, func() error {
				var cErr error
				task, cErr = e.enqueueSingleCloudCopy(ctx, dstAccountID, srcEntryVFS, targetVFSPath, runBatchID, srcSize, string(vfs.ConflictOverwrite))
				return cErr
			})
			if enqErr != nil {
				recordFileFailure(relSlash, srcSize, srcMTime, srcHash, enqErr)
				continue
			}

			report.EnqueuedCount++
			if schedRunning && persistState {
				_, _, workerRetries, _ := e.ResolveTaskBudget(targetVFSPath)
				e.backupSched.registerPending(&pendingBackupUpload{
					TaskID:        task.ID,
					JobID:         job.ID,
					RelPath:       relSlash,
					Size:          srcSize,
					MTime:         srcMTime,
					Hash:          srcHash,
					WorkerRetries: workerRetries,
				})
			} else if persistState {
				_ = e.st.UpsertBackupState(ctx, store.BackupState{
					JobID:     job.ID,
					RelPath:   relSlash,
					Size:      srcSize,
					MTime:     srcMTime,
					Hash:      srcHash,
					SyncedAt:  time.Now().Unix(),
					FailCount: 0,
				})
			}
		}
	}

	// 5. delete_policy == "mirror"：清理目标云盘存在但源云盘已删除的条目（忽略项若仍在源盘则保护不删）。
	if strings.EqualFold(strings.TrimSpace(job.DeletePolicy), store.BackupDeleteMirror) && ctx.Err() == nil {
		e.applyCloudBackupMirrorDelete(ctx, job, srcRoot, dstRoot, seenSourceFiles, seenSourceDirs, ignoredSourceFiles, ignoredSourceDirs, persistState, &report)
	}

	report.Message = formatBackupSummaryMessage(report)
	if persistState {
		_ = e.st.UpdateBackupJobRun(ctx, job.ID, report.Message)
	}
	return report, nil
}

func isUnderIgnoredDir(relPath string, ignoredDirs map[string]struct{}) bool {
	if len(ignoredDirs) == 0 {
		return false
	}
	for d := stdpath.Dir(relPath); d != "." && d != ""; d = stdpath.Dir(d) {
		if _, ok := ignoredDirs[d]; ok {
			return true
		}
	}
	return false
}

func (e *Engine) applyCloudBackupMirrorDelete(
	ctx context.Context,
	job store.BackupJob,
	srcRoot, dstRoot string,
	seenSourceFiles, seenSourceDirs, ignoredSourceFiles, ignoredSourceDirs map[string]struct{},
	persistState bool,
	report *BackupRunReport,
) {
	dstFiles, dstDirs, listFailures := e.walkRemoteBackupTree(ctx, dstRoot)
	for _, lf := range listFailures {
		report.FailedCount++
		report.Failures = append(report.Failures, lf)
	}

	batchID := newXferID("cbdel")
	failedDirs := make(map[string]bool)

	for _, rf := range dstFiles {
		if ctx.Err() != nil {
			return
		}
		if _, inSeen := seenSourceFiles[rf.relPath]; inSeen {
			continue
		}
		if _, inIgnored := ignoredSourceFiles[rf.relPath]; inIgnored || isUnderIgnoredDir(rf.relPath, ignoredSourceDirs) {
			continue
		}
		// 再次 Stat 源云端路径确认文件真的已从源盘消失（保护被规则忽略但仍留在源盘的文件）。
		sCtx, sCancel := context.WithTimeout(ctx, 20*time.Second)
		_, srcStErr := e.vfs.Stat(sCtx, stdpath.Join(srcRoot, rf.relPath))
		sCancel()
		if srcStErr == nil || !errors.Is(srcStErr, errs.ErrNotFound) {
			continue
		}

		rmErr := retryBackupStep(ctx, backupMaxFileRetries, func() error {
			rmCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
			err := e.vfs.Remove(rmCtx, rf.vfsPath)
			cancel()
			if errors.Is(err, errs.ErrNotFound) {
				return nil
			}
			return err
		})
		nowTS := time.Now().Unix()
		if rmErr != nil {
			errMsg := rmErr.Error()
			report.FailedCount++
			report.Failures = append(report.Failures, BackupFailureItem{
				RelPath:   rf.relPath,
				FailCount: backupMaxFileRetries,
				LastErr:   errMsg,
				UpdatedAt: nowTS,
			})
			if persistState {
				_ = e.st.UpsertBackupState(ctx, store.BackupState{
					JobID:     job.ID,
					RelPath:   rf.relPath,
					SyncedAt:  nowTS,
					FailCount: backupMaxFileRetries,
					LastErr:   errMsg,
				})
			}
			if e.st != nil {
				_, _ = e.st.RecordBackupOpLog(ctx, store.OpLog{
					BatchID: batchID,
					OpType:  "backup",
					SrcPath: rf.vfsPath,
					Status:  store.OpLogStatusFailed,
					ErrMsg:  errMsg,
					TS:      nowTS,
				})
			}
			for d := stdpath.Dir(rf.relPath); d != "." && d != ""; d = stdpath.Dir(d) {
				failedDirs[d] = true
			}
			continue
		}

		report.DeletedCount++
		if persistState {
			_ = e.st.DeleteBackupState(ctx, job.ID, rf.relPath)
		}
		if e.st != nil {
			_, _ = e.st.RecordBackupOpLog(ctx, store.OpLog{
				BatchID: batchID,
				OpType:  "backup",
				SrcPath: rf.vfsPath,
				Status:  store.OpLogStatusOK,
				TS:      nowTS,
			})
		}
	}

	sort.Slice(dstDirs, func(i, j int) bool {
		di := strings.Count(dstDirs[i].relPath, "/")
		dj := strings.Count(dstDirs[j].relPath, "/")
		if di != dj {
			return di > dj
		}
		return dstDirs[i].relPath > dstDirs[j].relPath
	})
	for _, rd := range dstDirs {
		if ctx.Err() != nil || failedDirs[rd.relPath] {
			continue
		}
		if _, inSeenDir := seenSourceDirs[rd.relPath]; inSeenDir {
			continue
		}
		if _, inIgnDir := ignoredSourceDirs[rd.relPath]; inIgnDir || isUnderIgnoredDir(rd.relPath, ignoredSourceDirs) {
			continue
		}
		sCtx, sCancel := context.WithTimeout(ctx, 20*time.Second)
		_, srcStErr := e.vfs.Stat(sCtx, stdpath.Join(srcRoot, rd.relPath))
		sCancel()
		if !errors.Is(srcStErr, errs.ErrNotFound) {
			continue
		}

		lCtx, lCancel := context.WithTimeout(ctx, 20*time.Second)
		remChildren, lErr := e.vfs.List(lCtx, rd.vfsPath)
		lCancel()
		if lErr == nil && len(remChildren) == 0 {
			rmCtx, rCancel := context.WithTimeout(ctx, 20*time.Second)
			_ = e.vfs.Remove(rmCtx, rd.vfsPath)
			rCancel()
		}
	}
}
