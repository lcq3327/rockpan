package store

import (
	"context"
	"time"
)

// ProbeLog 记录驱动健康探针的单次耗时与错误码。
type ProbeLog struct {
	ID        int64
	AccountID string
	TS        int64
	OK        bool
	LatencyMs int64
	ErrCode   string
}

// AppendProbeLog 追加一条探针记录。
func (s *Store) AppendProbeLog(ctx context.Context, p ProbeLog) error {
	if p.TS == 0 {
		p.TS = time.Now().Unix()
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO probe_log(account_id, ts, ok, latency_ms, err_code)
		VALUES(?, ?, ?, ?, ?)
	`, p.AccountID, p.TS, boolToInt(p.OK), p.LatencyMs, p.ErrCode)
	return err
}

// ListRecentProbes 按时间倒序返回指定账号最近 limit 条探针日志。
func (s *Store) ListRecentProbes(ctx context.Context, accountID string, limit int) ([]ProbeLog, error) {
	if limit <= 0 {
		limit = 20
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, account_id, ts, ok, latency_ms, err_code
		FROM probe_log WHERE account_id = ?
		ORDER BY ts DESC, id DESC LIMIT ?
	`, accountID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []ProbeLog
	for rows.Next() {
		var p ProbeLog
		var okInt int
		if err := rows.Scan(&p.ID, &p.AccountID, &p.TS, &okInt, &p.LatencyMs, &p.ErrCode); err != nil {
			return nil, err
		}
		p.OK = okInt != 0
		out = append(out, p)
	}
	return out, rows.Err()
}

// SetPref 写入或覆盖应用偏好设置键值。
func (s *Store) SetPref(ctx context.Context, key, val string) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO pref(k, v) VALUES(?, ?)
		ON CONFLICT(k) DO UPDATE SET v = excluded.v
	`, key, val)
	return err
}

// GetPref 读取偏好设置；不存在时返回 errs.ErrNotFound。
func (s *Store) GetPref(ctx context.Context, key string) (string, error) {
	var v string
	err := s.db.QueryRowContext(ctx, `SELECT v FROM pref WHERE k = ?`, key).Scan(&v)
	if err != nil {
		return "", mapNotFound(err, "get_pref")
	}
	return v, nil
}
