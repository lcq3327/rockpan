package store

import (
	"context"
	stdpath "path"
	"strings"
	"time"

	"github.com/lcq3327/rockpan/core/errs"
)

func normalizeBackupRelPath(p string) string {
	s := strings.ReplaceAll(strings.TrimSpace(p), "\\", "/")
	if s == "" {
		return ""
	}
	s = stdpath.Clean(s)
	s = strings.TrimPrefix(s, "/")
	if s == "." {
		return ""
	}
	return s
}

// UpsertBackupState 新增或更新单条备份文件的本地状态快照与失败重试计数。
func (s *Store) UpsertBackupState(ctx context.Context, st BackupState) error {
	jobID := strings.TrimSpace(st.JobID)
	relPath := normalizeBackupRelPath(st.RelPath)
	if jobID == "" || relPath == "" {
		return errs.WrapWithDetail(errs.ErrNotSupported, "store", "upsert_backup_state", "empty_key", "job_id 与 rel_path 不能为空", nil)
	}
	syncedAt := st.SyncedAt
	if syncedAt == 0 {
		syncedAt = time.Now().Unix()
	}

	const q = `INSERT INTO backup_state(
		job_id, rel_path, size, mtime, hash, synced_at, fail_count, last_err
	) VALUES (?, ?, ?, ?, ?, ?, ?, ?)
	ON CONFLICT(job_id, rel_path) DO UPDATE SET
		size       = excluded.size,
		mtime      = excluded.mtime,
		hash       = excluded.hash,
		synced_at  = excluded.synced_at,
		fail_count = excluded.fail_count,
		last_err   = excluded.last_err;`

	_, err := s.db.ExecContext(ctx, q,
		jobID, relPath, st.Size, st.MTime, st.Hash, syncedAt, st.FailCount, st.LastErr,
	)
	return err
}

// GetBackupState 按规则 ID 与相对路径查询单条备份基线状态；不存在时返回 errs.ErrNotFound。
func (s *Store) GetBackupState(ctx context.Context, jobID, relPath string) (BackupState, error) {
	normPath := normalizeBackupRelPath(relPath)
	const q = `SELECT job_id, rel_path, size, mtime, hash, synced_at, fail_count, last_err
		FROM backup_state WHERE job_id = ? AND rel_path = ?;`
	var st BackupState
	err := s.db.QueryRowContext(ctx, q, strings.TrimSpace(jobID), normPath).Scan(
		&st.JobID, &st.RelPath, &st.Size, &st.MTime, &st.Hash, &st.SyncedAt, &st.FailCount, &st.LastErr,
	)
	if err != nil {
		return BackupState{}, mapNotFound(err, "get_backup_state")
	}
	return st, nil
}

// ListBackupStatesByJob 返回指定备份规则下的全部文件基线状态（按相对路径升序）。
func (s *Store) ListBackupStatesByJob(ctx context.Context, jobID string) ([]BackupState, error) {
	const q = `SELECT job_id, rel_path, size, mtime, hash, synced_at, fail_count, last_err
		FROM backup_state WHERE job_id = ? ORDER BY rel_path ASC;`
	return s.queryBackupStates(ctx, q, strings.TrimSpace(jobID))
}

// ListBackupFailures 返回指定备份规则下 fail_count > 0 的失败文件明细（按更新时间倒序）。
func (s *Store) ListBackupFailures(ctx context.Context, jobID string) ([]BackupState, error) {
	const q = `SELECT job_id, rel_path, size, mtime, hash, synced_at, fail_count, last_err
		FROM backup_state WHERE job_id = ? AND fail_count > 0 ORDER BY synced_at DESC, rel_path ASC;`
	return s.queryBackupStates(ctx, q, strings.TrimSpace(jobID))
}

func (s *Store) queryBackupStates(ctx context.Context, query string, args ...any) ([]BackupState, error) {
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []BackupState
	for rows.Next() {
		var st BackupState
		if err := rows.Scan(
			&st.JobID, &st.RelPath, &st.Size, &st.MTime, &st.Hash, &st.SyncedAt, &st.FailCount, &st.LastErr,
		); err != nil {
			return nil, err
		}
		out = append(out, st)
	}
	return out, rows.Err()
}

// DeleteBackupState 删除指定规则与相对路径的备份状态快照。
func (s *Store) DeleteBackupState(ctx context.Context, jobID, relPath string) error {
	normPath := normalizeBackupRelPath(relPath)
	_, err := s.db.ExecContext(ctx, `DELETE FROM backup_state WHERE job_id = ? AND rel_path = ?;`, strings.TrimSpace(jobID), normPath)
	return err
}
