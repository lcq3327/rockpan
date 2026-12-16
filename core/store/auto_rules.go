package store

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"strings"
	"time"

	"github.com/lcq3327/rockpan/core/errs"
)

const (
	defaultAutoRuleCron  = "*/30 * * * *"
	defaultAutoRuleLimit = 50
	maxAutoRuleRunLimit  = 200
)

func newP5StoreID(prefix string) (string, error) {
	var b [6]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return prefix + "-" + hex.EncodeToString(b[:]), nil
}

func normalizeAutoRuleInput(r AutoRule) (AutoRule, error) {
	r.ID = strings.TrimSpace(r.ID)
	r.Name = strings.TrimSpace(r.Name)
	if r.Name == "" {
		return AutoRule{}, errors.New("store: auto_rule name 不能为空")
	}
	r.SourceKind = strings.ToLower(strings.TrimSpace(r.SourceKind))
	if r.SourceKind != AutoRuleSourceLocal && r.SourceKind != AutoRuleSourceCloud {
		return AutoRule{}, errors.New("store: auto_rule source_kind 必须为 local 或 cloud")
	}
	r.SourceAccountID = strings.TrimSpace(r.SourceAccountID)
	r.SourceDir = strings.TrimSpace(r.SourceDir)
	if r.SourceDir == "" {
		return AutoRule{}, errors.New("store: auto_rule source_dir 不能为空")
	}
	r.TargetAccountID = strings.TrimSpace(r.TargetAccountID)
	if r.TargetAccountID == "" {
		return AutoRule{}, errors.New("store: auto_rule target_account_id 不能为空")
	}
	r.TargetDir = strings.TrimSpace(r.TargetDir)
	if r.TargetDir == "" {
		return AutoRule{}, errors.New("store: auto_rule target_dir 不能为空")
	}
	r.Action = strings.ToLower(strings.TrimSpace(r.Action))
	switch r.Action {
	case AutoRuleActionCopy, AutoRuleActionMove, AutoRuleActionEncryptIn:
	default:
		return AutoRule{}, errors.New("store: auto_rule action 必须为 copy_to、move_to 或 encrypt_in")
	}
	r.MatchExtJSON = strings.TrimSpace(r.MatchExtJSON)
	if r.MatchExtJSON == "" {
		r.MatchExtJSON = "[]"
	}
	r.MatchRegex = strings.TrimSpace(r.MatchRegex)
	if r.MinBytes < 0 || r.MaxBytes < 0 {
		return AutoRule{}, errors.New("store: auto_rule 体积限制不能为负数")
	}
	if r.MaxBytes > 0 && r.MaxBytes < r.MinBytes {
		return AutoRule{}, errors.New("store: auto_rule max_bytes 不能小于 min_bytes")
	}
	if r.MinAgeSec < 0 {
		return AutoRule{}, errors.New("store: auto_rule min_age_sec 不能为负数")
	}
	r.ScheduleCron = strings.TrimSpace(r.ScheduleCron)
	if r.ScheduleCron == "" {
		r.ScheduleCron = defaultAutoRuleCron
	}
	return r, nil
}

// ListAutoRules 按创建时间倒序返回全部自动化整理规则。
func (s *Store) ListAutoRules(ctx context.Context) ([]AutoRule, error) {
	const q = `SELECT id, name, source_kind, source_account_id, source_dir, target_account_id, target_dir,
		action, match_ext_json, match_regex, min_bytes, max_bytes, min_age_sec, schedule_cron,
		wifi_only, enabled, last_run_at, created_at, updated_at
		FROM auto_rule ORDER BY created_at DESC, id ASC;`
	rows, err := s.db.QueryContext(ctx, q)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []AutoRule
	for rows.Next() {
		var r AutoRule
		var wifiInt, enabledInt int
		if err := rows.Scan(
			&r.ID, &r.Name, &r.SourceKind, &r.SourceAccountID, &r.SourceDir, &r.TargetAccountID, &r.TargetDir,
			&r.Action, &r.MatchExtJSON, &r.MatchRegex, &r.MinBytes, &r.MaxBytes, &r.MinAgeSec, &r.ScheduleCron,
			&wifiInt, &enabledInt, &r.LastRunAt, &r.CreatedAt, &r.UpdatedAt,
		); err != nil {
			return nil, err
		}
		r.WifiOnly = wifiInt != 0
		r.Enabled = enabledInt != 0
		out = append(out, r)
	}
	return out, rows.Err()
}

// GetAutoRule 按 ID 查询单条自动化整理规则；不存在时返回 errs.ErrNotFound。
func (s *Store) GetAutoRule(ctx context.Context, id string) (AutoRule, error) {
	cleanID := strings.TrimSpace(id)
	if cleanID == "" {
		return AutoRule{}, errs.Wrap(errs.ErrNotFound, "store", "get_auto_rule", nil)
	}
	const q = `SELECT id, name, source_kind, source_account_id, source_dir, target_account_id, target_dir,
		action, match_ext_json, match_regex, min_bytes, max_bytes, min_age_sec, schedule_cron,
		wifi_only, enabled, last_run_at, created_at, updated_at
		FROM auto_rule WHERE id = ?;`
	var r AutoRule
	var wifiInt, enabledInt int
	err := s.db.QueryRowContext(ctx, q, cleanID).Scan(
		&r.ID, &r.Name, &r.SourceKind, &r.SourceAccountID, &r.SourceDir, &r.TargetAccountID, &r.TargetDir,
		&r.Action, &r.MatchExtJSON, &r.MatchRegex, &r.MinBytes, &r.MaxBytes, &r.MinAgeSec, &r.ScheduleCron,
		&wifiInt, &enabledInt, &r.LastRunAt, &r.CreatedAt, &r.UpdatedAt,
	)
	if err != nil {
		return AutoRule{}, mapNotFound(err, "get_auto_rule")
	}
	r.WifiOnly = wifiInt != 0
	r.Enabled = enabledInt != 0
	return r, nil
}

// CreateAutoRule 创建一条新的自动化整理规则并持久化入库。
func (s *Store) CreateAutoRule(ctx context.Context, r AutoRule) (AutoRule, error) {
	norm, err := normalizeAutoRuleInput(r)
	if err != nil {
		return AutoRule{}, err
	}
	if norm.ID == "" {
		id, idErr := newP5StoreID("ar")
		if idErr != nil {
			return AutoRule{}, idErr
		}
		norm.ID = id
	}
	now := time.Now().Unix()
	if norm.CreatedAt <= 0 {
		norm.CreatedAt = now
	}
	norm.UpdatedAt = now

	const q = `INSERT INTO auto_rule(
		id, name, source_kind, source_account_id, source_dir, target_account_id, target_dir,
		action, match_ext_json, match_regex, min_bytes, max_bytes, min_age_sec, schedule_cron,
		wifi_only, enabled, last_run_at, created_at, updated_at
	) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?);`
	if _, err := s.db.ExecContext(ctx, q,
		norm.ID, norm.Name, norm.SourceKind, norm.SourceAccountID, norm.SourceDir, norm.TargetAccountID, norm.TargetDir,
		norm.Action, norm.MatchExtJSON, norm.MatchRegex, norm.MinBytes, norm.MaxBytes, norm.MinAgeSec, norm.ScheduleCron,
		boolToInt(norm.WifiOnly), boolToInt(norm.Enabled), norm.LastRunAt, norm.CreatedAt, norm.UpdatedAt,
	); err != nil {
		return AutoRule{}, err
	}
	return norm, nil
}

// UpdateAutoRule 更新已存在的自动化整理规则，未命中时返回 errs.ErrNotFound。
func (s *Store) UpdateAutoRule(ctx context.Context, r AutoRule) (AutoRule, error) {
	norm, err := normalizeAutoRuleInput(r)
	if err != nil {
		return AutoRule{}, err
	}
	if norm.ID == "" {
		return AutoRule{}, errors.New("store: auto_rule id 不能为空")
	}
	norm.UpdatedAt = time.Now().Unix()

	const q = `UPDATE auto_rule SET
		name              = ?,
		source_kind       = ?,
		source_account_id = ?,
		source_dir        = ?,
		target_account_id = ?,
		target_dir        = ?,
		action            = ?,
		match_ext_json    = ?,
		match_regex       = ?,
		min_bytes         = ?,
		max_bytes         = ?,
		min_age_sec       = ?,
		schedule_cron     = ?,
		wifi_only         = ?,
		enabled           = ?,
		updated_at        = ?
		WHERE id = ?;`
	res, err := s.db.ExecContext(ctx, q,
		norm.Name, norm.SourceKind, norm.SourceAccountID, norm.SourceDir, norm.TargetAccountID, norm.TargetDir,
		norm.Action, norm.MatchExtJSON, norm.MatchRegex, norm.MinBytes, norm.MaxBytes, norm.MinAgeSec, norm.ScheduleCron,
		boolToInt(norm.WifiOnly), boolToInt(norm.Enabled), norm.UpdatedAt, norm.ID,
	)
	if err != nil {
		return AutoRule{}, err
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return AutoRule{}, err
	}
	if affected == 0 {
		return AutoRule{}, mapNotFound(sqlErrNoRows, "update_auto_rule")
	}
	return s.GetAutoRule(ctx, norm.ID)
}

// DeleteAutoRule 按 ID 删除自动化整理规则（级联删除关联执行历史）。
func (s *Store) DeleteAutoRule(ctx context.Context, id string) error {
	cleanID := strings.TrimSpace(id)
	if cleanID == "" {
		return errs.Wrap(errs.ErrNotFound, "store", "delete_auto_rule", nil)
	}
	res, err := s.db.ExecContext(ctx, `DELETE FROM auto_rule WHERE id = ?;`, cleanID)
	if err != nil {
		return err
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		return mapNotFound(sqlErrNoRows, "delete_auto_rule")
	}
	return nil
}

// TouchAutoRuleLastRun 更新规则最近一次执行时间戳。
func (s *Store) TouchAutoRuleLastRun(ctx context.Context, id string, ts int64) error {
	cleanID := strings.TrimSpace(id)
	if cleanID == "" {
		return errs.Wrap(errs.ErrNotFound, "store", "touch_auto_rule_last_run", nil)
	}
	if ts <= 0 {
		ts = time.Now().Unix()
	}
	res, err := s.db.ExecContext(ctx, `
		UPDATE auto_rule SET last_run_at = ?, updated_at = ? WHERE id = ?;
	`, ts, time.Now().Unix(), cleanID)
	if err != nil {
		return err
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		return mapNotFound(sqlErrNoRows, "touch_auto_rule_last_run")
	}
	return nil
}

// InsertAutoRuleRun 写入一条自动化规则执行记录。
func (s *Store) InsertAutoRuleRun(ctx context.Context, run AutoRuleRun) (AutoRuleRun, error) {
	run.ID = strings.TrimSpace(run.ID)
	run.RuleID = strings.TrimSpace(run.RuleID)
	if run.RuleID == "" {
		return AutoRuleRun{}, errors.New("store: auto_rule_run rule_id 不能为空")
	}
	if run.ID == "" {
		id, idErr := newP5StoreID("arr")
		if idErr != nil {
			return AutoRuleRun{}, idErr
		}
		run.ID = id
	}
	if run.StartedAt <= 0 {
		run.StartedAt = time.Now().Unix()
	}
	run.Status = strings.ToLower(strings.TrimSpace(run.Status))
	if run.Status == "" {
		run.Status = AutoRuleRunRunning
	}

	const q = `INSERT INTO auto_rule_run(
		id, rule_id, started_at, finished_at, matched_count, queued_count, skipped_count, status, summary_msg
	) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?);`
	if _, err := s.db.ExecContext(ctx, q,
		run.ID, run.RuleID, run.StartedAt, run.FinishedAt, run.MatchedCount, run.QueuedCount, run.SkippedCount, run.Status, run.SummaryMsg,
	); err != nil {
		return AutoRuleRun{}, err
	}
	return run, nil
}

// FinishAutoRuleRun 更新指定执行记录的完成状态与统计计数。
func (s *Store) FinishAutoRuleRun(ctx context.Context, id, status string, matched, queued, skipped int, summaryMsg string, finishedAt int64) error {
	cleanID := strings.TrimSpace(id)
	if cleanID == "" {
		return errs.Wrap(errs.ErrNotFound, "store", "finish_auto_rule_run", nil)
	}
	normStatus := strings.ToLower(strings.TrimSpace(status))
	if normStatus == "" {
		normStatus = AutoRuleRunOK
	}
	if finishedAt <= 0 {
		finishedAt = time.Now().Unix()
	}

	const q = `UPDATE auto_rule_run SET
		finished_at   = ?,
		matched_count = ?,
		queued_count  = ?,
		skipped_count = ?,
		status        = ?,
		summary_msg   = ?
		WHERE id = ?;`
	res, err := s.db.ExecContext(ctx, q,
		finishedAt, matched, queued, skipped, normStatus, strings.TrimSpace(summaryMsg), cleanID,
	)
	if err != nil {
		return err
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		return mapNotFound(sqlErrNoRows, "finish_auto_rule_run")
	}
	return nil
}

// ListAutoRuleRuns 按开始时间倒序查询规则执行历史（ruleID 为空时返回全局最近记录）。
func (s *Store) ListAutoRuleRuns(ctx context.Context, ruleID string, limit int) ([]AutoRuleRun, error) {
	if limit <= 0 {
		limit = defaultAutoRuleLimit
	} else if limit > maxAutoRuleRunLimit {
		limit = maxAutoRuleRunLimit
	}
	var (
		query string
		args  []any
	)
	if rid := strings.TrimSpace(ruleID); rid != "" {
		query = `SELECT id, rule_id, started_at, finished_at, matched_count, queued_count, skipped_count, status, summary_msg
			FROM auto_rule_run WHERE rule_id = ? ORDER BY started_at DESC, id DESC LIMIT ?;`
		args = []any{rid, limit}
	} else {
		query = `SELECT id, rule_id, started_at, finished_at, matched_count, queued_count, skipped_count, status, summary_msg
			FROM auto_rule_run ORDER BY started_at DESC, id DESC LIMIT ?;`
		args = []any{limit}
	}
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []AutoRuleRun
	for rows.Next() {
		var run AutoRuleRun
		if err := rows.Scan(
			&run.ID, &run.RuleID, &run.StartedAt, &run.FinishedAt, &run.MatchedCount, &run.QueuedCount, &run.SkippedCount, &run.Status, &run.SummaryMsg,
		); err != nil {
			return nil, err
		}
		out = append(out, run)
	}
	return out, rows.Err()
}

// PruneOldAutoRuleRuns 在单事务中清理早于 olderThanUnix 的规则执行历史记录。
func (s *Store) PruneOldAutoRuleRuns(ctx context.Context, olderThanUnix int64) (int64, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()

	res, err := tx.ExecContext(ctx, `DELETE FROM auto_rule_run WHERE started_at < ?;`, olderThanUnix)
	if err != nil {
		return 0, err
	}
	deleted, err := res.RowsAffected()
	if err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return deleted, nil
}
