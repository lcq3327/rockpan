package store

import (
	"context"
	"strings"
	"time"
)

const secondsPerDay int64 = 86400

// PruneOldLogs 在单事务中按保留天数清理超期 probe_log（默认 30 天）与 op_log（默认 90 天）。
func (s *Store) PruneOldLogs(ctx context.Context, now time.Time, probeRetentionDays, opRetentionDays int) (PruneResult, error) {
	if now.IsZero() {
		now = time.Now()
	}
	if probeRetentionDays <= 0 {
		probeRetentionDays = DefaultProbeLogRetentionDays
	}
	if opRetentionDays <= 0 {
		opRetentionDays = DefaultOpLogRetentionDays
	}

	nowUnix := now.Unix()
	probeCutoff := nowUnix - int64(probeRetentionDays)*secondsPerDay
	opCutoff := nowUnix - int64(opRetentionDays)*secondsPerDay

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return PruneResult{}, err
	}
	defer func() { _ = tx.Rollback() }()

	probeRes, err := tx.ExecContext(ctx, `DELETE FROM probe_log WHERE ts < ?;`, probeCutoff)
	if err != nil {
		return PruneResult{}, err
	}
	probeDeleted, err := probeRes.RowsAffected()
	if err != nil {
		return PruneResult{}, err
	}

	opRes, err := tx.ExecContext(ctx, `DELETE FROM op_log WHERE ts < ?;`, opCutoff)
	if err != nil {
		return PruneResult{}, err
	}
	opDeleted, err := opRes.RowsAffected()
	if err != nil {
		return PruneResult{}, err
	}

	if err := tx.Commit(); err != nil {
		return PruneResult{}, err
	}
	return PruneResult{
		ProbeLogsDeleted: probeDeleted,
		OpLogsDeleted:    opDeleted,
	}, nil
}

// RecordBackupOpLog 写入一条备份操作审计记录到 op_log，并返回自增主键 ID。
func (s *Store) RecordBackupOpLog(ctx context.Context, entry OpLog) (int64, error) {
	if strings.TrimSpace(entry.OpType) == "" {
		entry.OpType = "backup"
	}
	if strings.TrimSpace(entry.Status) == "" {
		entry.Status = OpLogStatusOK
	}
	if entry.TS == 0 {
		entry.TS = time.Now().Unix()
	}

	res, err := s.db.ExecContext(ctx, `
		INSERT INTO op_log(batch_id, op_type, src_path, dst_path, status, err_msg, ts)
		VALUES (?, ?, ?, ?, ?, ?, ?);
	`, entry.BatchID, entry.OpType, entry.SrcPath, entry.DstPath, entry.Status, entry.ErrMsg, entry.TS)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// ListBackupOpLogs 按时间倒序查询 op_log 中的备份操作记录（batchID 非空时按批次过滤）。
func (s *Store) ListBackupOpLogs(ctx context.Context, batchID string, limit int) ([]OpLog, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	var (
		query string
		args  []any
	)
	if bid := strings.TrimSpace(batchID); bid != "" {
		query = `SELECT id, batch_id, op_type, src_path, dst_path, status, err_msg, ts
			FROM op_log WHERE op_type = 'backup' AND batch_id = ? ORDER BY ts DESC, id DESC LIMIT ?;`
		args = []any{bid, limit}
	} else {
		query = `SELECT id, batch_id, op_type, src_path, dst_path, status, err_msg, ts
			FROM op_log WHERE op_type = 'backup' ORDER BY ts DESC, id DESC LIMIT ?;`
		args = []any{limit}
	}

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []OpLog
	for rows.Next() {
		var item OpLog
		if err := rows.Scan(
			&item.ID, &item.BatchID, &item.OpType, &item.SrcPath, &item.DstPath, &item.Status, &item.ErrMsg, &item.TS,
		); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}
