package store

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/lcq3327/rockpan/core/errs"
)

// XferTask 表示单条传输任务持久化模型（含本地上传/断点下载及跨网盘异步复制/移动）。
type XferTask struct {
	ID             string `json:"id"`
	AccountID      string `json:"account_id"`
	Direction      string `json:"direction"` // upload | download | cloud_copy | cloud_move
	LocalPath      string `json:"local_path"`
	VFSPath        string `json:"vfs_path"`
	SrcVFSPath     string `json:"src_vfs_path,omitempty"`
	ConflictPolicy string `json:"conflict_policy,omitempty"`
	BatchID        string `json:"batch_id,omitempty"`
	TotalBytes     int64  `json:"total_bytes"`
	DoneBytes      int64  `json:"done_bytes"`
	Status         string `json:"status"` // queued | running | paused | done | failed
	ErrMsg         string `json:"err_msg"`
	CreatedAt      int64  `json:"created_at"`
	UpdatedAt      int64  `json:"updated_at"`
}

// XferChunk 表示大文件分片断点状态记录。
type XferChunk struct {
	TaskID      string `json:"task_id"`
	ChunkIdx    int    `json:"chunk_idx"`
	OffsetBytes int64  `json:"offset_bytes"`
	LengthBytes int64  `json:"length_bytes"`
	Done        bool   `json:"done"`
}

// BackupJob 表示本地/云端 → 网盘挂载目录单向增量同步与备份规则（D-003 / D-020 / V2.3）。
type BackupJob struct {
	ID              string `json:"id"`
	AccountID       string `json:"account_id"`
	Label           string `json:"label"`
	LocalDir        string `json:"local_dir"`
	RemoteVFSDir    string `json:"remote_vfs_dir"`
	SourceKind      string `json:"source_kind"`                 // local | cloud
	SourceAccountID string `json:"source_account_id,omitempty"` // cloud 同步源账号 ID
	SourceVFSDir    string `json:"source_vfs_dir,omitempty"`    // cloud 同步源 VFS 目录
	Enabled         bool   `json:"enabled"`
	LastRunAt       int64  `json:"last_run_at"`
	LastStatus      string `json:"last_status"`
	CreatedAt       int64  `json:"created_at"`
	ScheduleCron    string `json:"schedule_cron"`
	DeletePolicy    string `json:"delete_policy"` // keep | mirror
	IgnoreRules     string `json:"ignore_rules"`
	VerifyHash      bool   `json:"verify_hash"`
	WifiOnly        bool   `json:"wifi_only"`
}

// SaveXferTask 新增或更新传输任务。
func (s *Store) SaveXferTask(ctx context.Context, t XferTask) error {
	now := time.Now().Unix()
	if t.CreatedAt == 0 {
		t.CreatedAt = now
	}
	t.UpdatedAt = now
	if t.Status == "" {
		t.Status = "queued"
	}
	if t.ConflictPolicy == "" {
		t.ConflictPolicy = "rename"
	}

	const q = `INSERT INTO xfer_task (
		id, account_id, direction, local_path, vfs_path, src_vfs_path, conflict_policy, batch_id, total_bytes, done_bytes, status, err_msg, created_at, updated_at
	) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	ON CONFLICT(id) DO UPDATE SET
		local_path      = excluded.local_path,
		vfs_path        = excluded.vfs_path,
		src_vfs_path    = excluded.src_vfs_path,
		conflict_policy = excluded.conflict_policy,
		batch_id        = excluded.batch_id,
		total_bytes     = excluded.total_bytes,
		done_bytes      = excluded.done_bytes,
		status          = excluded.status,
		err_msg         = excluded.err_msg,
		updated_at      = excluded.updated_at;`

	_, err := s.db.ExecContext(ctx, q,
		t.ID, t.AccountID, t.Direction, t.LocalPath, t.VFSPath,
		t.SrcVFSPath, t.ConflictPolicy, t.BatchID,
		t.TotalBytes, t.DoneBytes, t.Status, t.ErrMsg, t.CreatedAt, t.UpdatedAt,
	)
	return err
}

// GetXferTask 按 ID 查询单条传输任务。
func (s *Store) GetXferTask(ctx context.Context, id string) (XferTask, error) {
	const q = `SELECT id, account_id, direction, local_path, vfs_path, src_vfs_path, conflict_policy, batch_id, total_bytes, done_bytes, status, err_msg, created_at, updated_at
		FROM xfer_task WHERE id = ?;`
	var t XferTask
	err := s.db.QueryRowContext(ctx, q, id).Scan(
		&t.ID, &t.AccountID, &t.Direction, &t.LocalPath, &t.VFSPath,
		&t.SrcVFSPath, &t.ConflictPolicy, &t.BatchID,
		&t.TotalBytes, &t.DoneBytes, &t.Status, &t.ErrMsg, &t.CreatedAt, &t.UpdatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return XferTask{}, errs.Wrap(errs.ErrNotFound, "store", "get_xfer_task", err)
	}
	return t, err
}

// ListXferTasks 按最近创建时间逆序列出传输任务。
func (s *Store) ListXferTasks(ctx context.Context, limit int) ([]XferTask, error) {
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	const q = `SELECT id, account_id, direction, local_path, vfs_path, src_vfs_path, conflict_policy, batch_id, total_bytes, done_bytes, status, err_msg, created_at, updated_at
		FROM xfer_task ORDER BY created_at DESC, id DESC LIMIT ?;`
	rows, err := s.db.QueryContext(ctx, q, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []XferTask
	for rows.Next() {
		var t XferTask
		if err := rows.Scan(
			&t.ID, &t.AccountID, &t.Direction, &t.LocalPath, &t.VFSPath,
			&t.SrcVFSPath, &t.ConflictPolicy, &t.BatchID,
			&t.TotalBytes, &t.DoneBytes, &t.Status, &t.ErrMsg, &t.CreatedAt, &t.UpdatedAt,
		); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// UpdateXferProgress 更新任务已完成字节数与总字节数。
func (s *Store) UpdateXferProgress(ctx context.Context, id string, doneBytes, totalBytes int64) error {
	const q = `UPDATE xfer_task SET done_bytes = ?, total_bytes = CASE WHEN ? > 0 THEN ? ELSE total_bytes END, updated_at = ? WHERE id = ?;`
	_, err := s.db.ExecContext(ctx, q, doneBytes, totalBytes, totalBytes, time.Now().Unix(), id)
	return err
}

// UpdateXferDestination 更新任务最终目标网盘路径（例如自动重命名冲突解决后更新最终路径）。
func (s *Store) UpdateXferDestination(ctx context.Context, id, vfsPath string) error {
	const q = `UPDATE xfer_task SET vfs_path = ?, updated_at = ? WHERE id = ?;`
	_, err := s.db.ExecContext(ctx, q, vfsPath, time.Now().Unix(), id)
	return err
}

// UpdateXferLocalPath 更新任务本地暂存路径。
func (s *Store) UpdateXferLocalPath(ctx context.Context, id, localPath string) error {
	const q = `UPDATE xfer_task SET local_path = ?, updated_at = ? WHERE id = ?;`
	_, err := s.db.ExecContext(ctx, q, localPath, time.Now().Unix(), id)
	return err
}

// UpdateXferStatus 更新任务状态与错误提示。
func (s *Store) UpdateXferStatus(ctx context.Context, id, status, errMsg string) error {
	const q = `UPDATE xfer_task SET status = ?, err_msg = ?, updated_at = ? WHERE id = ?;`
	_, err := s.db.ExecContext(ctx, q, status, errMsg, time.Now().Unix(), id)
	return err
}

// ResetInterruptedXferTasks 在引擎启动时将上次未正常退出的 running 任务重置为 queued 以便自动续传。
func (s *Store) ResetInterruptedXferTasks(ctx context.Context) error {
	const q = `UPDATE xfer_task SET status = 'queued', updated_at = ? WHERE status = 'running';`
	_, err := s.db.ExecContext(ctx, q, time.Now().Unix())
	return err
}

// DeleteXferTask 删除指定任务及其分片记录。
func (s *Store) DeleteXferTask(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM xfer_task WHERE id = ?;`, id)
	return err
}

// ClearFinishedXferTasks 清理全部已完成（done）的历史任务记录。
func (s *Store) ClearFinishedXferTasks(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM xfer_task WHERE status = 'done';`)
	return err
}

// SaveXferChunks 批量保存任务分片计划。
func (s *Store) SaveXferChunks(ctx context.Context, chunks []XferChunk) error {
	if len(chunks) == 0 {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	stmt, err := tx.PrepareContext(ctx, `INSERT INTO xfer_chunk (task_id, chunk_idx, offset_bytes, length_bytes, done)
		VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(task_id, chunk_idx) DO UPDATE SET done = excluded.done;`)
	if err != nil {
		return err
	}
	defer stmt.Close()

	for _, c := range chunks {
		doneInt := 0
		if c.Done {
			doneInt = 1
		}
		if _, err := stmt.ExecContext(ctx, c.TaskID, c.ChunkIdx, c.OffsetBytes, c.LengthBytes, doneInt); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// MarkXferChunkDone 标记指定偏移以前的分片为已完成。
func (s *Store) MarkXferChunkDone(ctx context.Context, taskID string, completedBytes int64) error {
	const q = `UPDATE xfer_chunk SET done = 1 WHERE task_id = ? AND (offset_bytes + length_bytes) <= ?;`
	_, err := s.db.ExecContext(ctx, q, taskID, completedBytes)
	return err
}

// ListXferChunks 查询指定任务的分片列表。
func (s *Store) ListXferChunks(ctx context.Context, taskID string) ([]XferChunk, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT task_id, chunk_idx, offset_bytes, length_bytes, done FROM xfer_chunk WHERE task_id = ? ORDER BY chunk_idx ASC;`, taskID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []XferChunk
	for rows.Next() {
		var c XferChunk
		var doneInt int
		if err := rows.Scan(&c.TaskID, &c.ChunkIdx, &c.OffsetBytes, &c.LengthBytes, &doneInt); err != nil {
			return nil, err
		}
		c.Done = doneInt != 0
		out = append(out, c)
	}
	return out, rows.Err()
}

// SaveBackupJob 新增或更新单向增量备份与云盘同步规则（含 V2.1/V2.3 源类型/Cron/删除策略/忽略规则/Hash/仅 Wi-Fi 列）。
func (s *Store) SaveBackupJob(ctx context.Context, job BackupJob) error {
	now := time.Now().Unix()
	if job.CreatedAt == 0 {
		job.CreatedAt = now
	}
	if job.DeletePolicy == "" {
		job.DeletePolicy = BackupDeleteKeep
	}
	if job.SourceKind == "" {
		job.SourceKind = BackupSourceLocal
	}
	const q = `INSERT INTO backup_job (
		id, account_id, label, local_dir, remote_vfs_dir, enabled, last_run_at, last_status, created_at,
		schedule_cron, delete_policy, ignore_rules, verify_hash, wifi_only,
		source_kind, source_account_id, source_vfs_dir
	) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	ON CONFLICT(id) DO UPDATE SET
		label             = excluded.label,
		local_dir         = excluded.local_dir,
		remote_vfs_dir    = excluded.remote_vfs_dir,
		enabled           = excluded.enabled,
		schedule_cron     = excluded.schedule_cron,
		delete_policy     = excluded.delete_policy,
		ignore_rules      = excluded.ignore_rules,
		verify_hash       = excluded.verify_hash,
		wifi_only         = excluded.wifi_only,
		source_kind       = excluded.source_kind,
		source_account_id = excluded.source_account_id,
		source_vfs_dir    = excluded.source_vfs_dir;`
	_, err := s.db.ExecContext(ctx, q,
		job.ID, job.AccountID, job.Label, job.LocalDir, job.RemoteVFSDir,
		boolToInt(job.Enabled), job.LastRunAt, job.LastStatus, job.CreatedAt,
		job.ScheduleCron, job.DeletePolicy, job.IgnoreRules, boolToInt(job.VerifyHash), boolToInt(job.WifiOnly),
		job.SourceKind, job.SourceAccountID, job.SourceVFSDir,
	)
	return err
}

// GetBackupJob 按 ID 查询单条备份或云盘同步规则。
func (s *Store) GetBackupJob(ctx context.Context, id string) (BackupJob, error) {
	const q = `SELECT id, account_id, label, local_dir, remote_vfs_dir, enabled, last_run_at, last_status, created_at,
		schedule_cron, delete_policy, ignore_rules, verify_hash, wifi_only,
		source_kind, source_account_id, source_vfs_dir
		FROM backup_job WHERE id = ?;`
	var j BackupJob
	var en, verifyInt, wifiInt int
	err := s.db.QueryRowContext(ctx, q, id).Scan(
		&j.ID, &j.AccountID, &j.Label, &j.LocalDir, &j.RemoteVFSDir,
		&en, &j.LastRunAt, &j.LastStatus, &j.CreatedAt,
		&j.ScheduleCron, &j.DeletePolicy, &j.IgnoreRules, &verifyInt, &wifiInt,
		&j.SourceKind, &j.SourceAccountID, &j.SourceVFSDir,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return BackupJob{}, errs.Wrap(errs.ErrNotFound, "store", "get_backup_job", err)
	}
	j.Enabled = en != 0
	j.VerifyHash = verifyInt != 0
	j.WifiOnly = wifiInt != 0
	if j.SourceKind == "" {
		j.SourceKind = BackupSourceLocal
	}
	return j, err
}

// ListBackupJobs 列出全部单向增量备份与云盘同步规则。
func (s *Store) ListBackupJobs(ctx context.Context) ([]BackupJob, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, account_id, label, local_dir, remote_vfs_dir, enabled, last_run_at, last_status, created_at,
		schedule_cron, delete_policy, ignore_rules, verify_hash, wifi_only,
		source_kind, source_account_id, source_vfs_dir
		FROM backup_job ORDER BY created_at DESC;`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []BackupJob
	for rows.Next() {
		var j BackupJob
		var en, verifyInt, wifiInt int
		if err := rows.Scan(
			&j.ID, &j.AccountID, &j.Label, &j.LocalDir, &j.RemoteVFSDir,
			&en, &j.LastRunAt, &j.LastStatus, &j.CreatedAt,
			&j.ScheduleCron, &j.DeletePolicy, &j.IgnoreRules, &verifyInt, &wifiInt,
			&j.SourceKind, &j.SourceAccountID, &j.SourceVFSDir,
		); err != nil {
			return nil, err
		}
		j.Enabled = en != 0
		j.VerifyHash = verifyInt != 0
		j.WifiOnly = wifiInt != 0
		if j.SourceKind == "" {
			j.SourceKind = BackupSourceLocal
		}
		out = append(out, j)
	}
	return out, rows.Err()
}

// UpdateBackupJobRun 更新单向备份最近一次扫描结果。
func (s *Store) UpdateBackupJobRun(ctx context.Context, id, lastStatus string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE backup_job SET last_run_at = ?, last_status = ? WHERE id = ?;`, time.Now().Unix(), lastStatus, id)
	return err
}

// DeleteBackupJob 删除单向备份规则。
func (s *Store) DeleteBackupJob(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM backup_job WHERE id = ?;`, id)
	return err
}
