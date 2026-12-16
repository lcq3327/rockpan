package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	stdpath "path"
	"strings"
	"time"

	"github.com/lcq3327/rockpan/core/errs"
)

const (
	defaultOfflineTaskListLimit = 100
	maxOfflineTaskListLimit     = 500
)

func isValidOfflineMode(mode string) bool {
	return mode == OfflineModeNativeCloud || mode == OfflineModeAria2Relay
}

func isValidOfflineStatus(status string) bool {
	switch status {
	case OfflineStatusQueued,
		OfflineStatusRunning,
		OfflineStatusUploading,
		OfflineStatusDone,
		OfflineStatusFailed,
		OfflineStatusCanceled:
		return true
	default:
		return false
	}
}

func normalizeOfflineTargetVFSDir(raw string) (string, error) {
	s := strings.ReplaceAll(strings.TrimSpace(raw), "\\", "/")
	if strings.ContainsRune(s, 0) {
		return "", errors.New("store: offline_task target_vfs_dir 包含非法空字符")
	}
	for _, seg := range strings.Split(s, "/") {
		if seg == ".." {
			return "", errors.New("store: offline_task target_vfs_dir 禁止包含越界段 (..)")
		}
	}
	if s == "" || s == "/" || s == "." {
		return "/", nil
	}
	clean := stdpath.Clean("/" + strings.TrimPrefix(s, "/"))
	if clean == "." || clean == "" {
		return "/", nil
	}
	return clean, nil
}

func clampOfflineProgress(status string, pct int) int {
	if pct < 0 {
		pct = 0
	} else if pct > 100 {
		pct = 100
	}
	if status == OfflineStatusDone {
		return 100
	}
	return pct
}

func normalizeOfflineTaskInput(t OfflineTask) (OfflineTask, error) {
	t.ID = strings.TrimSpace(t.ID)
	t.AccountID = strings.TrimSpace(t.AccountID)
	if t.AccountID == "" {
		return OfflineTask{}, errors.New("store: offline_task account_id 不能为空")
	}
	t.Mode = strings.ToLower(strings.TrimSpace(t.Mode))
	if !isValidOfflineMode(t.Mode) {
		return OfflineTask{}, fmt.Errorf("store: offline_task mode %q 非法", t.Mode)
	}
	t.SourceURL = strings.TrimSpace(t.SourceURL)
	if t.SourceURL == "" || strings.ContainsAny(t.SourceURL, "\r\n\x00") {
		return OfflineTask{}, errors.New("store: offline_task source_url 不能为空或包含非法字符")
	}
	cleanDir, err := normalizeOfflineTargetVFSDir(t.TargetVFSDir)
	if err != nil {
		return OfflineTask{}, err
	}
	t.TargetVFSDir = cleanDir
	t.TaskName = strings.TrimSpace(t.TaskName)
	t.RemoteTaskID = strings.TrimSpace(t.RemoteTaskID)
	t.XferTaskID = strings.TrimSpace(t.XferTaskID)
	t.Status = strings.ToLower(strings.TrimSpace(t.Status))
	if t.Status == "" {
		t.Status = OfflineStatusQueued
	}
	if !isValidOfflineStatus(t.Status) {
		return OfflineTask{}, fmt.Errorf("store: offline_task status %q 非法", t.Status)
	}
	t.ProgressPct = clampOfflineProgress(t.Status, t.ProgressPct)
	if t.TotalBytes < 0 {
		t.TotalBytes = 0
	}
	t.ErrMsg = strings.TrimSpace(t.ErrMsg)
	return t, nil
}

// CreateOfflineTask 校验并写入一条统一离线下载任务记录。
func (s *Store) CreateOfflineTask(ctx context.Context, t OfflineTask) (OfflineTask, error) {
	norm, err := normalizeOfflineTaskInput(t)
	if err != nil {
		return OfflineTask{}, err
	}
	if norm.ID == "" {
		id, idErr := newP5StoreID("off")
		if idErr != nil {
			return OfflineTask{}, idErr
		}
		norm.ID = id
	} else if norm.ID == "." || norm.ID == ".." || strings.ContainsAny(norm.ID, `/\`) {
		return OfflineTask{}, errors.New("store: offline_task id 格式非法")
	}

	now := time.Now().Unix()
	if norm.CreatedAt <= 0 {
		norm.CreatedAt = now
	}
	if norm.UpdatedAt <= 0 {
		norm.UpdatedAt = now
	}

	const q = `INSERT INTO offline_task(
		id, account_id, mode, source_url, target_vfs_dir, task_name,
		remote_task_id, xfer_task_id, status, progress_pct, total_bytes, err_msg,
		created_at, updated_at
	) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?);`
	if _, err := s.db.ExecContext(ctx, q,
		norm.ID, norm.AccountID, norm.Mode, norm.SourceURL, norm.TargetVFSDir, norm.TaskName,
		norm.RemoteTaskID, norm.XferTaskID, norm.Status, norm.ProgressPct, norm.TotalBytes, norm.ErrMsg,
		norm.CreatedAt, norm.UpdatedAt,
	); err != nil {
		return OfflineTask{}, err
	}
	return norm, nil
}

// GetOfflineTask 按 ID 查询单条离线下载任务；不存在时返回 errs.ErrNotFound。
func (s *Store) GetOfflineTask(ctx context.Context, id string) (OfflineTask, error) {
	cleanID := strings.TrimSpace(id)
	if cleanID == "" {
		return OfflineTask{}, errs.Wrap(errs.ErrNotFound, "store", "get_offline_task", nil)
	}
	const q = `SELECT id, account_id, mode, source_url, target_vfs_dir, task_name,
		remote_task_id, xfer_task_id, status, progress_pct, total_bytes, err_msg,
		created_at, updated_at
		FROM offline_task WHERE id = ?;`
	var t OfflineTask
	err := s.db.QueryRowContext(ctx, q, cleanID).Scan(
		&t.ID, &t.AccountID, &t.Mode, &t.SourceURL, &t.TargetVFSDir, &t.TaskName,
		&t.RemoteTaskID, &t.XferTaskID, &t.Status, &t.ProgressPct, &t.TotalBytes, &t.ErrMsg,
		&t.CreatedAt, &t.UpdatedAt,
	)
	if err != nil {
		return OfflineTask{}, mapNotFound(err, "get_offline_task")
	}
	return t, nil
}

// ListOfflineTasks 按创建时间倒序查询统一离线任务列表（accountID 非空时按账号过滤）。
func (s *Store) ListOfflineTasks(ctx context.Context, accountID string, limit int) ([]OfflineTask, error) {
	if limit <= 0 {
		limit = defaultOfflineTaskListLimit
	} else if limit > maxOfflineTaskListLimit {
		limit = maxOfflineTaskListLimit
	}

	var (
		q    string
		args []any
	)
	if acc := strings.TrimSpace(accountID); acc != "" {
		q = `SELECT id, account_id, mode, source_url, target_vfs_dir, task_name,
			remote_task_id, xfer_task_id, status, progress_pct, total_bytes, err_msg,
			created_at, updated_at
			FROM offline_task WHERE account_id = ?
			ORDER BY created_at DESC, id DESC LIMIT ?;`
		args = []any{acc, limit}
	} else {
		q = `SELECT id, account_id, mode, source_url, target_vfs_dir, task_name,
			remote_task_id, xfer_task_id, status, progress_pct, total_bytes, err_msg,
			created_at, updated_at
			FROM offline_task
			ORDER BY created_at DESC, id DESC LIMIT ?;`
		args = []any{limit}
	}

	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]OfflineTask, 0)
	for rows.Next() {
		var t OfflineTask
		if err := rows.Scan(
			&t.ID, &t.AccountID, &t.Mode, &t.SourceURL, &t.TargetVFSDir, &t.TaskName,
			&t.RemoteTaskID, &t.XferTaskID, &t.Status, &t.ProgressPct, &t.TotalBytes, &t.ErrMsg,
			&t.CreatedAt, &t.UpdatedAt,
		); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// UpdateOfflineTaskProgress 原子更新离线任务的运行状态、进度、体积、关联任务标识与错误信息。
func (s *Store) UpdateOfflineTaskProgress(
	ctx context.Context,
	id string,
	status string,
	progressPct int,
	totalBytes int64,
	remoteTaskID string,
	xferTaskID string,
	taskName string,
	errMsg string,
) (OfflineTask, error) {
	cleanID := strings.TrimSpace(id)
	if cleanID == "" {
		return OfflineTask{}, errs.Wrap(errs.ErrNotFound, "store", "update_offline_task", nil)
	}
	cur, err := s.GetOfflineTask(ctx, cleanID)
	if err != nil {
		return OfflineTask{}, err
	}

	nextStatus := strings.ToLower(strings.TrimSpace(status))
	if nextStatus == "" {
		nextStatus = cur.Status
	}
	if !isValidOfflineStatus(nextStatus) {
		return OfflineTask{}, fmt.Errorf("store: offline_task status %q 非法", nextStatus)
	}
	nextPct := clampOfflineProgress(nextStatus, progressPct)
	nextTotal := cur.TotalBytes
	if totalBytes >= 0 {
		nextTotal = totalBytes
	}
	if strings.TrimSpace(remoteTaskID) != "" {
		cur.RemoteTaskID = strings.TrimSpace(remoteTaskID)
	}
	if strings.TrimSpace(xferTaskID) != "" {
		cur.XferTaskID = strings.TrimSpace(xferTaskID)
	}
	if strings.TrimSpace(taskName) != "" {
		cur.TaskName = strings.TrimSpace(taskName)
	}
	nextErr := strings.TrimSpace(errMsg)
	if nextStatus != OfflineStatusFailed && nextStatus != OfflineStatusCanceled {
		nextErr = ""
	}

	now := time.Now().Unix()
	const q = `UPDATE offline_task SET
		status         = ?,
		progress_pct   = ?,
		total_bytes    = ?,
		remote_task_id = ?,
		xfer_task_id   = ?,
		task_name      = ?,
		err_msg        = ?,
		updated_at     = ?
		WHERE id = ?;`
	res, err := s.db.ExecContext(ctx, q,
		nextStatus, nextPct, nextTotal, cur.RemoteTaskID, cur.XferTaskID, cur.TaskName, nextErr, now, cleanID,
	)
	if err != nil {
		return OfflineTask{}, err
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return OfflineTask{}, err
	}
	if affected == 0 {
		return OfflineTask{}, mapNotFound(sql.ErrNoRows, "update_offline_task")
	}
	return s.GetOfflineTask(ctx, cleanID)
}

// DeleteOfflineTask 按 ID 删除离线下载任务；不存在时返回 errs.ErrNotFound。
func (s *Store) DeleteOfflineTask(ctx context.Context, id string) error {
	cleanID := strings.TrimSpace(id)
	if cleanID == "" {
		return errs.Wrap(errs.ErrNotFound, "store", "delete_offline_task", nil)
	}
	res, err := s.db.ExecContext(ctx, `DELETE FROM offline_task WHERE id = ?;`, cleanID)
	if err != nil {
		return err
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		return mapNotFound(sql.ErrNoRows, "delete_offline_task")
	}
	return nil
}
