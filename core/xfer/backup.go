package xfer

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	stdpath "path"
	"path/filepath"
	"strings"
	"time"

	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/store"
)

// BackupSummary 汇总一次本地 → 网盘单向增量扫描的结果（遵循 D-003，绝不删除远端独有文件或改写本地文件）。
type BackupSummary struct {
	JobID         string `json:"job_id"`
	ScannedFiles  int    `json:"scanned_files"`
	EnqueuedCount int    `json:"enqueued_count"`
	SkippedCount  int    `json:"skipped_count"`
	CreatedDirs   int    `json:"created_dirs"`
	Message       string `json:"message"`
}

// RunBackupJob 执行指定单向增量备份任务：递归扫描本地文件夹，按（文件名 + 字节大小 + 修改时间）跳过未变文件，仅将新增或更新文件加入上传队列。
func (e *Engine) RunBackupJob(ctx context.Context, jobID string) (BackupSummary, error) {
	job, err := e.st.GetBackupJob(ctx, jobID)
	if err != nil {
		return BackupSummary{}, err
	}
	return e.ExecuteBackupSpec(ctx, job)
}

// ExecuteBackupSpec 对给定的 BackupJob 规则执行单向增量扫描并入队。
func (e *Engine) ExecuteBackupSpec(ctx context.Context, job store.BackupJob) (BackupSummary, error) {
	localRoot := filepath.Clean(strings.TrimSpace(job.LocalDir))
	info, err := os.Stat(localRoot)
	if err != nil || !info.IsDir() {
		return BackupSummary{}, errs.WrapWithDetail(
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
		return BackupSummary{}, errs.WrapWithDetail(
			errs.ErrNotSupported,
			"xfer",
			"backup_scan",
			"invalid_remote_dir",
			"网盘目标目录必须指向已挂载路径（例如 /quark/Backup）",
			nil,
		)
	}

	summary := BackupSummary{JobID: job.ID}
	ensuredDirs := make(map[string]map[string]driver.Entry)

	ensureRemoteDirAndIndex := func(remoteDir string) (map[string]driver.Entry, error) {
		if idx, ok := ensuredDirs[remoteDir]; ok {
			return idx, nil
		}
		metaCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
		entries, listErr := e.vfs.List(metaCtx, remoteDir)
		cancel()
		if listErr != nil {
			if errors.Is(listErr, errs.ErrNotFound) {
				if mkErr := e.mkdirAllVFS(ctx, remoteDir, &summary); mkErr != nil {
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

	walkErr := filepath.WalkDir(localRoot, func(currPath string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		name := d.Name()
		// 跳过符号链接、隐藏临时锁文件与未完成的 .part 文件
		if d.Type()&os.ModeSymlink != 0 {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasSuffix(strings.ToLower(name), ".part") || strings.HasPrefix(name, "~$") {
			return nil
		}
		if d.IsDir() {
			return nil
		}

		rel, relErr := filepath.Rel(localRoot, currPath)
		if relErr != nil {
			return relErr
		}
		relSlash := filepath.ToSlash(rel)
		targetVFSPath := stdpath.Join(remoteRoot, relSlash)
		targetVFSDir := stdpath.Dir(targetVFSPath)
		targetWinName := stdpath.Base(targetVFSPath)

		fi, statErr := d.Info()
		if statErr != nil {
			return nil
		}
		summary.ScannedFiles++

		remoteIdx, dirErr := ensureRemoteDirAndIndex(targetVFSDir)
		if dirErr != nil {
			return dirErr
		}

		if existing, exists := remoteIdx[targetWinName]; exists && !existing.IsDir {
			// 单向增量判据：字节大小完全一致，且本地修改时间未晚于远端记录时间（留 2s 文件系统时间戳容差）即跳过。
			sameSize := existing.Size == fi.Size()
			notNewer := existing.ModTime.IsZero() || !fi.ModTime().After(existing.ModTime.Add(2*time.Second))
			if sameSize && notNewer {
				summary.SkippedCount++
				return nil
			}
		}

		if _, enqErr := e.Enqueue(ctx, job.AccountID, "upload", currPath, targetVFSPath); enqErr != nil {
			return enqErr
		}
		summary.EnqueuedCount++
		return nil
	})

	if walkErr != nil {
		if job.ID != "" && e.st != nil {
			_ = e.st.UpdateBackupJobRun(ctx, job.ID, "扫描失败: "+walkErr.Error())
		}
		return summary, walkErr
	}

	summary.Message = fmt.Sprintf("扫描 %d 个文件：新增/更新入队 %d 个，未变更跳过 %d 个",
		summary.ScannedFiles, summary.EnqueuedCount, summary.SkippedCount)
	if job.ID != "" && e.st != nil {
		_ = e.st.UpdateBackupJobRun(ctx, job.ID, summary.Message)
	}
	return summary, nil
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
