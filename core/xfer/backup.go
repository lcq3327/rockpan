package xfer

import (
	"context"
	"crypto/md5"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"io/fs"
	"os"
	stdpath "path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/store"
)

// BackupSummary 汇总一次本地 → 网盘单向增量扫描的结果。
type BackupSummary struct {
	JobID         string `json:"job_id"`
	ScannedFiles  int    `json:"scanned_files"`
	EnqueuedCount int    `json:"enqueued_count"`
	SkippedCount  int    `json:"skipped_count"`
	CreatedDirs   int    `json:"created_dirs"`
	Message       string `json:"message"`
}

// RunBackupJob 执行指定单向增量备份任务（兼容 V1 返回结构）。
func (e *Engine) RunBackupJob(ctx context.Context, jobID string) (BackupSummary, error) {
	rep, err := e.RunBackupJobV2(ctx, jobID)
	return rep.BackupSummary, err
}

// RunBackupJobV2 执行指定单向增量备份任务并返回备份 2.0 完整报告。
func (e *Engine) RunBackupJobV2(ctx context.Context, jobID string) (BackupRunReport, error) {
	job, err := e.st.GetBackupJob(ctx, jobID)
	if err != nil {
		return BackupRunReport{}, err
	}
	return e.ExecuteBackupSpecV2(ctx, job)
}

// ExecuteBackupSpec 对给定的 BackupJob 规则执行单向增量扫描并入队（兼容 V1 返回结构）。
func (e *Engine) ExecuteBackupSpec(ctx context.Context, job store.BackupJob) (BackupSummary, error) {
	rep, err := e.ExecuteBackupSpecV2(ctx, job)
	return rep.BackupSummary, err
}

// ExecuteBackupSpecV2 执行备份 2.0 扫描：支持 local → cloud 与 cloud → cloud（零下载元数据/摘要差异比对 + 异步 cloud_copy 入队）、忽略过滤、仅 Wi-Fi 守卫、keep|mirror 删除策略及 3 次失败重试。
func (e *Engine) ExecuteBackupSpecV2(ctx context.Context, job store.BackupJob) (BackupRunReport, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if e == nil || e.vfs == nil {
		return BackupRunReport{}, errs.WrapWithDetail(errs.ErrNotSupported, "xfer", "backup_scan", "nil_vfs", "虚拟文件系统未就绪", nil)
	}
	if strings.EqualFold(strings.TrimSpace(job.SourceKind), store.BackupSourceCloud) {
		return e.executeCloudBackupSpecV2(ctx, job)
	}

	localRoot := filepath.Clean(strings.TrimSpace(job.LocalDir))
	info, err := os.Stat(localRoot)
	if err != nil || !info.IsDir() {
		return BackupRunReport{}, errs.WrapWithDetail(
			errs.ErrNotFound,
			"xfer",
			"backup_scan",
			"invalid_local_dir",
			"本地备份源文件夹不存在或不是目录",
			err,
		)
	}

	remoteRoot := "/" + strings.Trim(strings.ReplaceAll(strings.TrimSpace(job.RemoteVFSDir), "\\", "/"), "/")
	if remoteRoot == "/" || strings.Count(remoteRoot, "/") < 1 {
		return BackupRunReport{}, errs.WrapWithDetail(
			errs.ErrNotSupported,
			"xfer",
			"backup_scan",
			"invalid_remote_dir",
			"网盘目标目录必须指向已挂载路径（例如 /quark/Backup）",
			nil,
		)
	}

	persistState := e.isBackupJobPersisted(ctx, job.ID)
	report := BackupRunReport{
		BackupSummary: BackupSummary{JobID: job.ID},
	}

	// 仅 Wi-Fi 策略开启且宿主处于蜂窝/计费/断网状态时优雅跳过本次扫描。
	if e.isBackupWifiBlocked(job) {
		report.SkippedByNetwork = true
		report.Message = "当前非 Wi-Fi 网络，已按仅 Wi-Fi 策略跳过本次备份"
		if persistState {
			_ = e.st.UpdateBackupJobRun(ctx, job.ID, report.Message)
		}
		return report, nil
	}

	if e.backupSched != nil {
		e.backupSched.ReconcilePending(ctx)
	}

	stateMap := make(map[string]store.BackupState)
	if persistState {
		if states, sErr := e.st.ListBackupStatesByJob(ctx, job.ID); sErr == nil {
			for _, st := range states {
				stateMap[st.RelPath] = st
			}
		}
	}

	matcher := NewBackupIgnoreMatcherForDir(localRoot, job.IgnoreRules)
	ensuredDirs := make(map[string]map[string]driver.Entry)
	seenLocalFiles := make(map[string]struct{})
	schedRunning := e.backupSched != nil && e.backupSched.IsRunning()

	ensureRemoteDirAndIndex := func(remoteDir string) (map[string]driver.Entry, error) {
		if idx, ok := ensuredDirs[remoteDir]; ok {
			return idx, nil
		}
		metaCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
		entries, listErr := e.vfs.List(metaCtx, remoteDir)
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

	walkErr := filepath.WalkDir(localRoot, func(currPath string, d fs.DirEntry, wErr error) error {
		if wErr != nil {
			return wErr
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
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
		relSlash := filepath.ToSlash(rel)

		if d.IsDir() {
			if relSlash != "." && matcher.IsIgnored(relSlash, true) {
				report.IgnoredCount++
				return filepath.SkipDir
			}
			if relSlash != "." {
				matcher.LoadDirGitignore(localRoot, relSlash)
			}
			return nil
		}

		if matcher.IsIgnored(relSlash, false) {
			report.IgnoredCount++
			return nil
		}

		seenLocalFiles[relSlash] = struct{}{}
		fi, statErr := d.Info()
		if statErr != nil {
			return nil
		}
		report.ScannedFiles++

		localSize := fi.Size()
		localMTime := fi.ModTime().Unix()
		targetVFSPath := stdpath.Join(remoteRoot, relSlash)
		targetVFSDir := stdpath.Dir(targetVFSPath)
		targetRemoteName := stdpath.Base(targetVFSPath)

		var remoteIdx map[string]driver.Entry
		dirErr := retryBackupStep(ctx, backupMaxFileRetries, func() error {
			var idxErr error
			remoteIdx, idxErr = ensureRemoteDirAndIndex(targetVFSDir)
			return idxErr
		})
		if dirErr != nil {
			recordFileFailure(relSlash, localSize, localMTime, "", dirErr)
			return nil
		}

		existing, existsRemote := remoteIdx[targetRemoteName]
		isRemoteFile := existsRemote && !existing.IsDir
		prevState, hasPrev := stateMap[relSlash]
		hasValidBaseline := hasPrev && prevState.FailCount == 0
		inFlight := schedRunning && e.backupSched.IsPathPending(job.ID, relSlash)

		// 1. 本地基线命中（大小与修改时间未变，且云端文件存在且非在途上传）直接跳过。
		if !inFlight && hasValidBaseline && isRemoteFile &&
			prevState.Size == localSize && prevState.MTime == localMTime && existing.Size == localSize {
			report.SkippedCount++
			return nil
		}

		sameSize := isRemoteFile && existing.Size == localSize
		notNewer := isRemoteFile && (existing.ModTime.IsZero() || !fi.ModTime().After(existing.ModTime.Add(2*time.Second)))

		// 2. V1 兼容快速跳过：远端已存在同大小不更新文件，且无需/无法按云端 Hash 二次核验。
		if sameSize && notNewer && ((!hasValidBaseline && (!job.VerifyHash || existing.Hash == "")) || !job.VerifyHash) {
			report.SkippedCount++
			if persistState && !inFlight {
				_ = e.st.UpsertBackupState(ctx, store.BackupState{
					JobID:     job.ID,
					RelPath:   relSlash,
					Size:      localSize,
					MTime:     localMTime,
					Hash:      prevState.Hash,
					SyncedAt:  time.Now().Unix(),
					FailCount: 0,
				})
			}
			return nil
		}

		// 3. 变更后流式 Hash 校验：与云端 Entry.Hash 或上次已同步快照 Hash 一致则跳过上传。
		var localHashStr string
		if job.VerifyHash {
			var hashes localFileHashes
			hErr := retryBackupStep(ctx, backupMaxFileRetries, func() error {
				var err error
				hashes, err = computeLocalFileHashes(ctx, currPath, existing.Hash)
				return err
			})
			if hErr != nil {
				recordFileFailure(relSlash, localSize, localMTime, "", hErr)
				return nil
			}
			localHashStr = hashes.sha256Prefixed()

			if sameSize && existing.Hash != "" && hashesMatchRemote(hashes, existing.Hash) {
				report.SkippedCount++
				report.HashSkippedCount++
				if persistState {
					_ = e.st.UpsertBackupState(ctx, store.BackupState{
						JobID:     job.ID,
						RelPath:   relSlash,
						Size:      localSize,
						MTime:     localMTime,
						Hash:      localHashStr,
						SyncedAt:  time.Now().Unix(),
						FailCount: 0,
					})
				}
				return nil
			}

			if !inFlight && hasValidBaseline && sameSize && existing.Hash == "" && prevState.Hash != "" && prevState.Hash == localHashStr {
				report.SkippedCount++
				report.HashSkippedCount++
				if persistState {
					_ = e.st.UpsertBackupState(ctx, store.BackupState{
						JobID:     job.ID,
						RelPath:   relSlash,
						Size:      localSize,
						MTime:     localMTime,
						Hash:      localHashStr,
						SyncedAt:  time.Now().Unix(),
						FailCount: 0,
					})
				}
				return nil
			}
		}

		// 4. 入队上传（单文件入队失败最多重试 3 次，不阻断同批其余文件）。
		var task store.XferTask
		enqErr := retryBackupStep(ctx, backupMaxFileRetries, func() error {
			var err error
			task, err = e.Enqueue(ctx, job.AccountID, "upload", currPath, targetVFSPath)
			return err
		})
		if enqErr != nil {
			recordFileFailure(relSlash, localSize, localMTime, localHashStr, enqErr)
			return nil
		}

		report.EnqueuedCount++
		if schedRunning && persistState {
			_, _, workerRetries, _ := e.ResolveTaskBudget(targetVFSPath)
			e.backupSched.registerPending(&pendingBackupUpload{
				TaskID:        task.ID,
				JobID:         job.ID,
				RelPath:       relSlash,
				Size:          localSize,
				MTime:         localMTime,
				Hash:          localHashStr,
				WorkerRetries: workerRetries,
			})
		} else if persistState {
			_ = e.st.UpsertBackupState(ctx, store.BackupState{
				JobID:     job.ID,
				RelPath:   relSlash,
				Size:      localSize,
				MTime:     localMTime,
				Hash:      localHashStr,
				SyncedAt:  time.Now().Unix(),
				FailCount: 0,
			})
		}
		return nil
	})

	if walkErr != nil {
		if persistState {
			_ = e.st.UpdateBackupJobRun(ctx, job.ID, "扫描失败: "+walkErr.Error())
		}
		return report, walkErr
	}

	// 5. delete_policy == "mirror"：清理云端存在但本地已删除的文件并记录 op_log（op_type="backup"）。
	if strings.EqualFold(strings.TrimSpace(job.DeletePolicy), store.BackupDeleteMirror) && ctx.Err() == nil {
		e.applyBackupMirrorDelete(ctx, job, localRoot, remoteRoot, seenLocalFiles, persistState, &report)
	}

	report.Message = formatBackupSummaryMessage(report)
	if persistState {
		_ = e.st.UpdateBackupJobRun(ctx, job.ID, report.Message)
	}
	return report, nil
}

func (e *Engine) applyBackupMirrorDelete(
	ctx context.Context,
	job store.BackupJob,
	localRoot, remoteRoot string,
	seenLocalFiles map[string]struct{},
	persistState bool,
	report *BackupRunReport,
) {
	remoteFiles, remoteDirs, listFailures := e.walkRemoteBackupTree(ctx, remoteRoot)
	for _, lf := range listFailures {
		report.FailedCount++
		report.Failures = append(report.Failures, lf)
	}

	batchID := newXferID("bkdel")
	failedDirs := make(map[string]bool)

	for _, rf := range remoteFiles {
		if ctx.Err() != nil {
			return
		}
		if _, existsInScan := seenLocalFiles[rf.relPath]; existsInScan {
			continue
		}
		// 若本地磁盘仍存在该文件（仅被忽略规则排除），绝不执行镜像删除。
		localCandidate := filepath.Join(localRoot, filepath.FromSlash(rf.relPath))
		if _, stErr := os.Stat(localCandidate); !errors.Is(stErr, os.ErrNotExist) {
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

	// 按路径深度倒序清理本地已不存在且已空置的远端目录。
	sort.Slice(remoteDirs, func(i, j int) bool {
		di := strings.Count(remoteDirs[i].relPath, "/")
		dj := strings.Count(remoteDirs[j].relPath, "/")
		if di != dj {
			return di > dj
		}
		return remoteDirs[i].relPath > remoteDirs[j].relPath
	})
	for _, rd := range remoteDirs {
		if ctx.Err() != nil || failedDirs[rd.relPath] {
			continue
		}
		localDirPath := filepath.Join(localRoot, filepath.FromSlash(rd.relPath))
		if _, stErr := os.Stat(localDirPath); !errors.Is(stErr, os.ErrNotExist) {
			continue
		}
		listCtx, lCancel := context.WithTimeout(ctx, 30*time.Second)
		remChildren, lErr := e.vfs.List(listCtx, rd.vfsPath)
		lCancel()
		if lErr == nil && len(remChildren) == 0 {
			rmCtx, rCancel := context.WithTimeout(ctx, 30*time.Second)
			_ = e.vfs.Remove(rmCtx, rd.vfsPath)
			rCancel()
		}
	}
}

type remoteTreeNode struct {
	relPath string
	vfsPath string
}

func (e *Engine) walkRemoteBackupTree(ctx context.Context, remoteRoot string) (files []remoteTreeNode, dirs []remoteTreeNode, failures []BackupFailureItem) {
	queue := []remoteTreeNode{{relPath: "", vfsPath: remoteRoot}}
	for len(queue) > 0 {
		if ctx.Err() != nil {
			return files, dirs, failures
		}
		cur := queue[0]
		queue = queue[1:]

		var entries []driver.Entry
		listErr := retryBackupStep(ctx, backupMaxFileRetries, func() error {
			lCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
			defer cancel()
			var err error
			entries, err = e.vfs.List(lCtx, cur.vfsPath)
			return err
		})
		if listErr != nil {
			if errors.Is(listErr, errs.ErrNotFound) {
				continue
			}
			failures = append(failures, BackupFailureItem{
				RelPath:   cur.relPath,
				FailCount: backupMaxFileRetries,
				LastErr:   listErr.Error(),
				UpdatedAt: time.Now().Unix(),
			})
			continue
		}

		for _, ent := range entries {
			rel := ent.Name
			if cur.relPath != "" {
				rel = cur.relPath + "/" + ent.Name
			}
			vfsP := stdpath.Join(cur.vfsPath, ent.Name)
			node := remoteTreeNode{relPath: rel, vfsPath: vfsP}
			if ent.IsDir {
				dirs = append(dirs, node)
				queue = append(queue, node)
			} else {
				files = append(files, node)
			}
		}
	}
	return files, dirs, failures
}

func (e *Engine) isBackupJobPersisted(ctx context.Context, jobID string) bool {
	if e == nil || e.st == nil || strings.TrimSpace(jobID) == "" {
		return false
	}
	_, err := e.st.GetBackupJob(ctx, jobID)
	return err == nil
}

func (e *Engine) isBackupWifiBlocked(job store.BackupJob) bool {
	if !job.WifiOnly {
		return false
	}
	if e.IsWifiOnlyBlocked() {
		return true
	}
	pol := e.GetNetworkPolicy()
	if pol.PausedByNetwork || pol.Metered {
		return true
	}
	nt := strings.ToLower(strings.TrimSpace(pol.NetworkType))
	return nt == "cellular" || nt == "mobile" || nt == "none" || nt == "offline"
}

func retryBackupStep(ctx context.Context, maxAttempts int, fn func() error) error {
	if maxAttempts < 1 {
		maxAttempts = 1
	}
	var lastErr error
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		lastErr = fn()
		if lastErr == nil {
			return nil
		}
		if attempt < maxAttempts {
			backoff := time.Duration(attempt) * 15 * time.Millisecond
			t := time.NewTimer(backoff)
			select {
			case <-ctx.Done():
				t.Stop()
				return ctx.Err()
			case <-t.C:
			}
		}
	}
	return lastErr
}

type localFileHashes struct {
	sha256Hex string
	sha1Hex   string
	md5Hex    string
}

func (h localFileHashes) sha256Prefixed() string {
	if h.sha256Hex == "" {
		return ""
	}
	return "sha256:" + h.sha256Hex
}

func computeLocalFileHashes(ctx context.Context, localPath, remoteHint string) (localFileHashes, error) {
	f, err := os.Open(localPath)
	if err != nil {
		return localFileHashes{}, err
	}
	defer f.Close()

	algo, hexHint := parseRemoteHash(remoteHint)
	needMD5 := algo == "md5" || (algo == "" && len(hexHint) == 32)
	needSHA1 := algo == "sha1" || (algo == "" && len(hexHint) == 40)

	sha256H := sha256.New()
	writers := []io.Writer{sha256H}
	var sha1H, md5H hash.Hash
	if needSHA1 {
		sha1H = sha1.New()
		writers = append(writers, sha1H)
	}
	if needMD5 {
		md5H = md5.New()
		writers = append(writers, md5H)
	}
	mw := io.MultiWriter(writers...)

	buf := make([]byte, 128*1024)
	for {
		if ctx.Err() != nil {
			return localFileHashes{}, ctx.Err()
		}
		n, rErr := f.Read(buf)
		if n > 0 {
			if _, wErr := mw.Write(buf[:n]); wErr != nil {
				return localFileHashes{}, wErr
			}
		}
		if rErr != nil {
			if errors.Is(rErr, io.EOF) {
				break
			}
			return localFileHashes{}, rErr
		}
	}

	out := localFileHashes{
		sha256Hex: hex.EncodeToString(sha256H.Sum(nil)),
	}
	if sha1H != nil {
		out.sha1Hex = hex.EncodeToString(sha1H.Sum(nil))
	}
	if md5H != nil {
		out.md5Hex = hex.EncodeToString(md5H.Sum(nil))
	}
	return out, nil
}

func parseRemoteHash(raw string) (algo, hexVal string) {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return "", ""
	}
	if prefix, rest, ok := strings.Cut(s, ":"); ok {
		return strings.TrimSpace(prefix), strings.TrimSpace(rest)
	}
	return "", s
}

func hashesMatchRemote(local localFileHashes, remoteRaw string) bool {
	algo, hexVal := parseRemoteHash(remoteRaw)
	if hexVal == "" {
		return false
	}
	switch algo {
	case "sha256":
		return local.sha256Hex != "" && local.sha256Hex == hexVal
	case "sha1":
		return local.sha1Hex != "" && local.sha1Hex == hexVal
	case "md5":
		return local.md5Hex != "" && local.md5Hex == hexVal
	case "":
		switch len(hexVal) {
		case 64:
			return local.sha256Hex == hexVal
		case 40:
			return local.sha1Hex == hexVal
		case 32:
			return local.md5Hex == hexVal
		}
	}
	return false
}

func formatBackupSummaryMessage(rep BackupRunReport) string {
	msg := fmt.Sprintf("扫描 %d 个文件：新增/更新入队 %d 个，未变更跳过 %d 个",
		rep.ScannedFiles, rep.EnqueuedCount, rep.SkippedCount)
	if rep.HashSkippedCount > 0 {
		msg += fmt.Sprintf("（含摘要命中 %d 个）", rep.HashSkippedCount)
	}
	if rep.IgnoredCount > 0 {
		msg += fmt.Sprintf("，忽略 %d 项", rep.IgnoredCount)
	}
	if rep.DeletedCount > 0 {
		msg += fmt.Sprintf("，镜像删除 %d 个", rep.DeletedCount)
	}
	if rep.FailedCount > 0 {
		msg += fmt.Sprintf("，失败 %d 项", rep.FailedCount)
	}
	return msg
}

func (e *Engine) mkdirAllVFS(ctx context.Context, remoteDir string, summary *BackupSummary) error {
	cleanDir := "/" + strings.Trim(remoteDir, "/")
	segs := strings.Split(strings.TrimPrefix(cleanDir, "/"), "/")
	if len(segs) <= 1 {
		// 一级路径为挂载根（如 "/quark"），无需 Mkdir
		return nil
	}
	cur := "/" + segs[0]
	for i := 1; i < len(segs); i++ {
		cur = cur + "/" + segs[i]
		mCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		_, statErr := e.vfs.Stat(mCtx, cur)
		cancel()
		if statErr == nil {
			continue
		}
		mkCtx, mkCancel := context.WithTimeout(ctx, 30*time.Second)
		mkErr := e.vfs.MakeDir(mkCtx, cur)
		mkCancel()
		if mkErr != nil && !errors.Is(mkErr, errs.ErrAlreadyExists) {
			return mkErr
		}
		if mkErr == nil && summary != nil {
			summary.CreatedDirs++
		}
	}
	return nil
}
