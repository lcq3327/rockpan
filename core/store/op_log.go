package store

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/lcq3327/rockpan/core/errs"
)

const defaultOpLogLimit = 50
const maxOpLogLimit = 200

// InsertOpLog 向 op_log 写入单条批量操作或单次文件操作审计记录，并返回带自增 ID 的完整记录。
func (s *Store) InsertOpLog(ctx context.Context, entry OpLog) (OpLog, error) {
	normalized, err := normalizeOpLogEntry(entry)
	if err != nil {
		return OpLog{}, err
	}

	res, err := s.db.ExecContext(ctx, `
		INSERT INTO op_log(batch_id, op_type, src_path, dst_path, status, err_msg, ts)
		VALUES (?, ?, ?, ?, ?, ?, ?);
	`, normalized.BatchID, normalized.OpType, normalized.SrcPath, normalized.DstPath, normalized.Status, normalized.ErrMsg, normalized.TS)
	if err != nil {
		return OpLog{}, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return OpLog{}, err
	}
	normalized.ID = id
	return normalized, nil
}

// InsertOpLogs 在单事务中批量写入多条 op_log 记录，返回回填自增 ID 后的记录切片。
func (s *Store) InsertOpLogs(ctx context.Context, entries []OpLog) ([]OpLog, error) {
	if len(entries) == 0 {
		return nil, nil
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	stmt, err := tx.PrepareContext(ctx, `
		INSERT INTO op_log(batch_id, op_type, src_path, dst_path, status, err_msg, ts)
		VALUES (?, ?, ?, ?, ?, ?, ?);
	`)
	if err != nil {
		return nil, err
	}
	defer stmt.Close()

	out := make([]OpLog, 0, len(entries))
	for _, raw := range entries {
		normalized, err := normalizeOpLogEntry(raw)
		if err != nil {
			return nil, err
		}
		res, err := stmt.ExecContext(ctx, normalized.BatchID, normalized.OpType, normalized.SrcPath, normalized.DstPath, normalized.Status, normalized.ErrMsg, normalized.TS)
		if err != nil {
			return nil, err
		}
		id, err := res.LastInsertId()
		if err != nil {
			return nil, err
		}
		normalized.ID = id
		out = append(out, normalized)
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return out, nil
}

// GetOpLog 按主键 ID 查询单条操作审计记录。
func (s *Store) GetOpLog(ctx context.Context, id int64) (OpLog, error) {
	if id <= 0 {
		return OpLog{}, errors.New("store: op_log id 必须为正整数")
	}

	var item OpLog
	err := s.db.QueryRowContext(ctx, `
		SELECT id, batch_id, op_type, src_path, dst_path, status, err_msg, ts
		FROM op_log
		WHERE id = ?;
	`, id).Scan(
		&item.ID, &item.BatchID, &item.OpType, &item.SrcPath, &item.DstPath, &item.Status, &item.ErrMsg, &item.TS,
	)
	if err != nil {
		return OpLog{}, mapNotFound(err, "查询操作审计记录")
	}
	return item, nil
}

// ListOpLogs 按条件分页倒序查询 op_log 记录，并同时返回符合条件的总条数。
func (s *Store) ListOpLogs(ctx context.Context, filter OpLogFilter) ([]OpLog, int, error) {
	limit := filter.Limit
	if limit <= 0 {
		limit = defaultOpLogLimit
	} else if limit > maxOpLogLimit {
		limit = maxOpLogLimit
	}
	offset := filter.Offset
	if offset < 0 {
		offset = 0
	}

	var conds []string
	var args []any

	if batchID := strings.TrimSpace(filter.BatchID); batchID != "" {
		conds = append(conds, `batch_id = ?`)
		args = append(args, batchID)
	}
	if status := strings.TrimSpace(filter.Status); status != "" {
		conds = append(conds, `status = ?`)
		args = append(args, status)
	}
	if opType := strings.TrimSpace(filter.OpType); opType != "" {
		conds = append(conds, `op_type = ?`)
		args = append(args, opType)
	}

	whereClause := ""
	if len(conds) > 0 {
		whereClause = ` WHERE ` + strings.Join(conds, ` AND `)
	}

	var total int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM op_log`+whereClause+`;`, args...).Scan(&total); err != nil {
		return nil, 0, err
	}

	query := `SELECT id, batch_id, op_type, src_path, dst_path, status, err_msg, ts FROM op_log` +
		whereClause + ` ORDER BY ts DESC, id DESC LIMIT ? OFFSET ?;`
	queryArgs := append(append([]any{}, args...), limit, offset)

	rows, err := s.db.QueryContext(ctx, query, queryArgs...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	var items []OpLog
	for rows.Next() {
		var item OpLog
		if err := rows.Scan(
			&item.ID, &item.BatchID, &item.OpType, &item.SrcPath, &item.DstPath, &item.Status, &item.ErrMsg, &item.TS,
		); err != nil {
			return nil, 0, err
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	return items, total, nil
}

// UpdateOpLogStatus 在单条重试等场景下更新已有 op_log 记录的状态、错误信息与时间戳。
func (s *Store) UpdateOpLogStatus(ctx context.Context, id int64, status, errMsg string, ts int64) (OpLog, error) {
	if id <= 0 {
		return OpLog{}, errors.New("store: op_log id 必须为正整数")
	}
	status = strings.TrimSpace(status)
	if status == "" {
		status = OpLogStatusOK
	}
	if ts <= 0 {
		ts = time.Now().Unix()
	}

	res, err := s.db.ExecContext(ctx, `
		UPDATE op_log
		SET status = ?, err_msg = ?, ts = ?
		WHERE id = ?;
	`, status, strings.TrimSpace(errMsg), ts, id)
	if err != nil {
		return OpLog{}, err
	}
	rows, err := res.RowsAffected()
	if err != nil {
		return OpLog{}, err
	}
	if rows == 0 {
		return OpLog{}, errs.WrapWithDetail(errs.ErrNotFound, "store", "op_log", "not_found", "未找到对应操作审计记录", nil)
	}
	return s.GetOpLog(ctx, id)
}

func normalizeOpLogEntry(entry OpLog) (OpLog, error) {
	entry.BatchID = strings.TrimSpace(entry.BatchID)
	if entry.BatchID == "" {
		entry.BatchID = "single"
	}
	entry.OpType = strings.ToLower(strings.TrimSpace(entry.OpType))
	if entry.OpType == "" {
		return OpLog{}, errors.New("store: op_log op_type 不能为空")
	}
	entry.SrcPath = strings.TrimSpace(entry.SrcPath)
	entry.DstPath = strings.TrimSpace(entry.DstPath)
	entry.Status = strings.ToLower(strings.TrimSpace(entry.Status))
	if entry.Status == "" {
		entry.Status = OpLogStatusOK
	}
	entry.ErrMsg = strings.TrimSpace(entry.ErrMsg)
	if entry.TS <= 0 {
		entry.TS = time.Now().Unix()
	}
	return entry, nil
}
