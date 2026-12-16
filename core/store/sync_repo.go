package store

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/lcq3327/rockpan/core/errs"
)

const defaultSyncPairCron = "*/15 * * * *"

// IsValidSyncConflictPolicy 判断冲突解决策略是否为受支持的枚举值。
func IsValidSyncConflictPolicy(policy string) bool {
	switch strings.ToLower(strings.TrimSpace(policy)) {
	case SyncConflictPolicyKeepBoth, SyncConflictPolicyLocalWins, SyncConflictPolicyRemoteWins:
		return true
	default:
		return false
	}
}

// IsValidSyncDeletePolicy 判断双向删除传播策略是否为受支持的枚举值。
func IsValidSyncDeletePolicy(policy string) bool {
	switch strings.ToLower(strings.TrimSpace(policy)) {
	case SyncDeletePolicyTrashOnly, SyncDeletePolicyPropagateDelete, SyncDeletePolicyNeverDelete:
		return true
	default:
		return false
	}
}

// IsValidSyncConflictSide 判断冲突来源侧标识是否合法。
func IsValidSyncConflictSide(side string) bool {
	switch strings.ToLower(strings.TrimSpace(side)) {
	case SyncConflictSideLocal, SyncConflictSideRemote, SyncConflictSideBoth:
		return true
	default:
		return false
	}
}

func normalizeSyncPairInput(p SyncPair) (SyncPair, error) {
	p.ID = strings.TrimSpace(p.ID)
	if p.ID == "." || p.ID == ".." || strings.ContainsAny(p.ID, `/\`) || strings.ContainsRune(p.ID, 0) {
		return SyncPair{}, errors.New("store: sync_pair id 格式非法")
	}
	p.Name = strings.TrimSpace(p.Name)
	if p.Name == "" {
		return SyncPair{}, errors.New("store: sync_pair name 不能为空")
	}
	p.LocalDir = strings.TrimSpace(p.LocalDir)
	if p.LocalDir == "" {
		return SyncPair{}, errors.New("store: sync_pair local_dir 不能为空")
	}
	p.AccountID = strings.TrimSpace(p.AccountID)
	if p.AccountID == "" {
		return SyncPair{}, errors.New("store: sync_pair account_id 不能为空")
	}
	p.RemoteDir = strings.TrimSpace(p.RemoteDir)
	if p.RemoteDir == "" {
		return SyncPair{}, errors.New("store: sync_pair remote_dir 不能为空")
	}
	p.DeviceID = strings.TrimSpace(p.DeviceID)

	p.ConflictPolicy = strings.ToLower(strings.TrimSpace(p.ConflictPolicy))
	if p.ConflictPolicy == "" {
		p.ConflictPolicy = SyncConflictPolicyKeepBoth
	}
	if !IsValidSyncConflictPolicy(p.ConflictPolicy) {
		return SyncPair{}, fmt.Errorf("store: sync_pair conflict_policy %q 非法，仅支持 keep_both、local_wins 或 remote_wins", p.ConflictPolicy)
	}

	p.DeletePolicy = strings.ToLower(strings.TrimSpace(p.DeletePolicy))
	if p.DeletePolicy == "" {
		p.DeletePolicy = SyncDeletePolicyTrashOnly
	}
	if !IsValidSyncDeletePolicy(p.DeletePolicy) {
		return SyncPair{}, fmt.Errorf("store: sync_pair delete_policy %q 非法，仅支持 trash_only、propagate_delete 或 never_delete", p.DeletePolicy)
	}

	p.ScheduleCron = strings.TrimSpace(p.ScheduleCron)
	if p.ScheduleCron == "" {
		p.ScheduleCron = defaultSyncPairCron
	}
	p.LastStatus = strings.TrimSpace(p.LastStatus)
	p.LastSummary = strings.TrimSpace(p.LastSummary)
	return p, nil
}

// ListSyncPairs 按创建时间倒序返回全部受控双向同步配置。
func (s *Store) ListSyncPairs(ctx context.Context) ([]SyncPair, error) {
	const q = `SELECT id, name, local_dir, account_id, remote_dir, device_id,
		conflict_policy, delete_policy, ignore_rules, schedule_cron,
		wifi_only, enabled, last_run_at, last_status, last_summary, created_at, updated_at
		FROM sync_pair ORDER BY created_at DESC, id ASC;`
	rows, err := s.db.QueryContext(ctx, q)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]SyncPair, 0)
	for rows.Next() {
		var p SyncPair
		var wifiInt, enabledInt int
		if err := rows.Scan(
			&p.ID, &p.Name, &p.LocalDir, &p.AccountID, &p.RemoteDir, &p.DeviceID,
			&p.ConflictPolicy, &p.DeletePolicy, &p.IgnoreRules, &p.ScheduleCron,
			&wifiInt, &enabledInt, &p.LastRunAt, &p.LastStatus, &p.LastSummary, &p.CreatedAt, &p.UpdatedAt,
		); err != nil {
			return nil, err
		}
		p.WifiOnly = wifiInt != 0
		p.Enabled = enabledInt != 0
		out = append(out, p)
	}
	return out, rows.Err()
}

// GetSyncPair 按 ID 查询单条双向同步配置；不存在时返回 errs.ErrNotFound。
func (s *Store) GetSyncPair(ctx context.Context, id string) (SyncPair, error) {
	cleanID := strings.TrimSpace(id)
	if cleanID == "" {
		return SyncPair{}, errs.Wrap(errs.ErrNotFound, "store", "get_sync_pair", nil)
	}
	const q = `SELECT id, name, local_dir, account_id, remote_dir, device_id,
		conflict_policy, delete_policy, ignore_rules, schedule_cron,
		wifi_only, enabled, last_run_at, last_status, last_summary, created_at, updated_at
		FROM sync_pair WHERE id = ?;`
	var p SyncPair
	var wifiInt, enabledInt int
	err := s.db.QueryRowContext(ctx, q, cleanID).Scan(
		&p.ID, &p.Name, &p.LocalDir, &p.AccountID, &p.RemoteDir, &p.DeviceID,
		&p.ConflictPolicy, &p.DeletePolicy, &p.IgnoreRules, &p.ScheduleCron,
		&wifiInt, &enabledInt, &p.LastRunAt, &p.LastStatus, &p.LastSummary, &p.CreatedAt, &p.UpdatedAt,
	)
	if err != nil {
		return SyncPair{}, mapNotFound(err, "get_sync_pair")
	}
	p.WifiOnly = wifiInt != 0
	p.Enabled = enabledInt != 0
	return p, nil
}

// SaveSyncPair 新增或更新一条受控双向同步配置（校验冲突/删除策略枚举）。
func (s *Store) SaveSyncPair(ctx context.Context, p SyncPair) (SyncPair, error) {
	norm, err := normalizeSyncPairInput(p)
	if err != nil {
		return SyncPair{}, err
	}
	if norm.ID == "" {
		id, idErr := newP5StoreID("sp")
		if idErr != nil {
			return SyncPair{}, idErr
		}
		norm.ID = id
	}
	now := time.Now().Unix()
	if norm.CreatedAt <= 0 {
		norm.CreatedAt = now
	}
	norm.UpdatedAt = now

	const q = `INSERT INTO sync_pair(
		id, name, local_dir, account_id, remote_dir, device_id,
		conflict_policy, delete_policy, ignore_rules, schedule_cron,
		wifi_only, enabled, last_run_at, last_status, last_summary, created_at, updated_at
	) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	ON CONFLICT(id) DO UPDATE SET
		name            = excluded.name,
		local_dir       = excluded.local_dir,
		account_id      = excluded.account_id,
		remote_dir      = excluded.remote_dir,
		device_id       = excluded.device_id,
		conflict_policy = excluded.conflict_policy,
		delete_policy   = excluded.delete_policy,
		ignore_rules    = excluded.ignore_rules,
		schedule_cron   = excluded.schedule_cron,
		wifi_only       = excluded.wifi_only,
		enabled         = excluded.enabled,
		updated_at      = excluded.updated_at;`

	if _, err := s.db.ExecContext(ctx, q,
		norm.ID, norm.Name, norm.LocalDir, norm.AccountID, norm.RemoteDir, norm.DeviceID,
		norm.ConflictPolicy, norm.DeletePolicy, norm.IgnoreRules, norm.ScheduleCron,
		boolToInt(norm.WifiOnly), boolToInt(norm.Enabled),
		norm.LastRunAt, norm.LastStatus, norm.LastSummary, norm.CreatedAt, norm.UpdatedAt,
	); err != nil {
		return SyncPair{}, err
	}
	return s.GetSyncPair(ctx, norm.ID)
}

// DeleteSyncPair 按 ID 删除双向同步配置（级联清理 sync_state 与 sync_conflict）。
func (s *Store) DeleteSyncPair(ctx context.Context, id string) error {
	cleanID := strings.TrimSpace(id)
	if cleanID == "" {
		return errs.Wrap(errs.ErrNotFound, "store", "delete_sync_pair", nil)
	}
	res, err := s.db.ExecContext(ctx, `DELETE FROM sync_pair WHERE id = ?;`, cleanID)
	if err != nil {
		return err
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		return mapNotFound(sqlErrNoRows, "delete_sync_pair")
	}
	return nil
}

// UpdateSyncPairRunStatus 更新同步对最近一次执行时间、状态与摘要信息。
func (s *Store) UpdateSyncPairRunStatus(ctx context.Context, pairID string, lastRunAt int64, lastStatus, lastSummary string) error {
	cleanID := strings.TrimSpace(pairID)
	if cleanID == "" {
		return errs.Wrap(errs.ErrNotFound, "store", "update_sync_pair_run_status", nil)
	}
	now := time.Now().Unix()
	if lastRunAt <= 0 {
		lastRunAt = now
	}
	res, err := s.db.ExecContext(ctx, `
		UPDATE sync_pair SET
			last_run_at  = ?,
			last_status  = ?,
			last_summary = ?,
			updated_at   = ?
		WHERE id = ?;
	`, lastRunAt, strings.TrimSpace(lastStatus), strings.TrimSpace(lastSummary), now, cleanID)
	if err != nil {
		return err
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		return mapNotFound(sqlErrNoRows, "update_sync_pair_run_status")
	}
	return nil
}

// ListSyncStates 按相对路径升序返回指定同步对的三方基线快照列表。
func (s *Store) ListSyncStates(ctx context.Context, pairID string) ([]SyncStateEntry, error) {
	cleanID := strings.TrimSpace(pairID)
	if cleanID == "" {
		return []SyncStateEntry{}, nil
	}
	const q = `SELECT pair_id, rel_path, is_dir, base_size, base_local_mtime, base_remote_mtime,
		base_hash, last_action, updated_at
		FROM sync_state WHERE pair_id = ? ORDER BY rel_path ASC;`
	rows, err := s.db.QueryContext(ctx, q, cleanID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]SyncStateEntry, 0)
	for rows.Next() {
		var e SyncStateEntry
		var dirInt int
		if err := rows.Scan(
			&e.PairID, &e.RelPath, &dirInt, &e.BaseSize, &e.BaseLocalMTime, &e.BaseRemoteMTime,
			&e.BaseHash, &e.LastAction, &e.UpdatedAt,
		); err != nil {
			return nil, err
		}
		e.IsDir = dirInt != 0
		out = append(out, e)
	}
	return out, rows.Err()
}

// UpsertSyncState 新增或覆盖更新单条三方同步基线快照。
func (s *Store) UpsertSyncState(ctx context.Context, entry SyncStateEntry) error {
	pairID := strings.TrimSpace(entry.PairID)
	relPath := normalizeBackupRelPath(entry.RelPath)
	if pairID == "" || relPath == "" {
		return errors.New("store: sync_state pair_id 与 rel_path 不能为空")
	}
	for _, seg := range strings.Split(relPath, "/") {
		if seg == ".." {
			return errors.New("store: sync_state rel_path 禁止包含越界段 (..)")
		}
	}
	updatedAt := entry.UpdatedAt
	if updatedAt <= 0 {
		updatedAt = time.Now().Unix()
	}

	const q = `INSERT INTO sync_state(
		pair_id, rel_path, is_dir, base_size, base_local_mtime, base_remote_mtime,
		base_hash, last_action, updated_at
	) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
	ON CONFLICT(pair_id, rel_path) DO UPDATE SET
		is_dir            = excluded.is_dir,
		base_size         = excluded.base_size,
		base_local_mtime  = excluded.base_local_mtime,
		base_remote_mtime = excluded.base_remote_mtime,
		base_hash         = excluded.base_hash,
		last_action       = excluded.last_action,
		updated_at        = excluded.updated_at;`

	_, err := s.db.ExecContext(ctx, q,
		pairID, relPath, boolToInt(entry.IsDir),
		entry.BaseSize, entry.BaseLocalMTime, entry.BaseRemoteMTime,
		strings.TrimSpace(entry.BaseHash), strings.TrimSpace(entry.LastAction), updatedAt,
	)
	return err
}

// DeleteSyncState 移除指定同步对中某个相对路径的基线快照。
func (s *Store) DeleteSyncState(ctx context.Context, pairID, relPath string) error {
	cleanID := strings.TrimSpace(pairID)
	normPath := normalizeBackupRelPath(relPath)
	if cleanID == "" || normPath == "" {
		return nil
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM sync_state WHERE pair_id = ? AND rel_path = ?;`, cleanID, normPath)
	return err
}

// ListSyncConflicts 查询指定同步对的冲突保留副本与裁决台账（按创建时间倒序）。
func (s *Store) ListSyncConflicts(ctx context.Context, pairID string, includeResolved bool) ([]SyncConflict, error) {
	var conds []string
	var args []any

	if cleanID := strings.TrimSpace(pairID); cleanID != "" {
		conds = append(conds, `pair_id = ?`)
		args = append(args, cleanID)
	}
	if !includeResolved {
		conds = append(conds, `resolved = 0`)
	}
	whereClause := ""
	if len(conds) > 0 {
		whereClause = ` WHERE ` + strings.Join(conds, ` AND `)
	}

	q := `SELECT id, pair_id, rel_path, conflict_path, side, reason, resolved, created_at
		FROM sync_conflict` + whereClause + ` ORDER BY created_at DESC, id DESC;`

	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]SyncConflict, 0)
	for rows.Next() {
		var c SyncConflict
		var resolvedInt int
		if err := rows.Scan(
			&c.ID, &c.PairID, &c.RelPath, &c.ConflictPath, &c.Side, &c.Reason, &resolvedInt, &c.CreatedAt,
		); err != nil {
			return nil, err
		}
		c.Resolved = resolvedInt != 0
		out = append(out, c)
	}
	return out, rows.Err()
}

// InsertSyncConflict 写入一条双向同步冲突保留副本记录。
func (s *Store) InsertSyncConflict(ctx context.Context, item SyncConflict) (SyncConflict, error) {
	item.ID = strings.TrimSpace(item.ID)
	if item.ID == "." || item.ID == ".." || strings.ContainsAny(item.ID, `/\`) || strings.ContainsRune(item.ID, 0) {
		return SyncConflict{}, errors.New("store: sync_conflict id 格式非法")
	}
	if item.ID == "" {
		id, err := newP5StoreID("sc")
		if err != nil {
			return SyncConflict{}, err
		}
		item.ID = id
	}
	item.PairID = strings.TrimSpace(item.PairID)
	if item.PairID == "" {
		return SyncConflict{}, errors.New("store: sync_conflict pair_id 不能为空")
	}
	item.RelPath = normalizeBackupRelPath(item.RelPath)
	if item.RelPath == "" {
		return SyncConflict{}, errors.New("store: sync_conflict rel_path 不能为空")
	}
	item.ConflictPath = normalizeBackupRelPath(item.ConflictPath)
	if item.ConflictPath == "" {
		return SyncConflict{}, errors.New("store: sync_conflict conflict_path 不能为空")
	}
	item.Side = strings.ToLower(strings.TrimSpace(item.Side))
	if item.Side == "" {
		item.Side = SyncConflictSideBoth
	}
	if !IsValidSyncConflictSide(item.Side) {
		return SyncConflict{}, fmt.Errorf("store: sync_conflict side %q 非法，仅支持 local、remote 或 both", item.Side)
	}
	item.Reason = strings.TrimSpace(item.Reason)
	if item.CreatedAt <= 0 {
		item.CreatedAt = time.Now().Unix()
	}

	const q = `INSERT INTO sync_conflict(
		id, pair_id, rel_path, conflict_path, side, reason, resolved, created_at
	) VALUES (?, ?, ?, ?, ?, ?, ?, ?);`
	if _, err := s.db.ExecContext(ctx, q,
		item.ID, item.PairID, item.RelPath, item.ConflictPath,
		item.Side, item.Reason, boolToInt(item.Resolved), item.CreatedAt,
	); err != nil {
		return SyncConflict{}, err
	}
	return item, nil
}

// GetSyncConflict 按 ID 查询单条同步冲突记录；不存在时返回 errs.ErrNotFound。
func (s *Store) GetSyncConflict(ctx context.Context, conflictID string) (SyncConflict, error) {
	cleanID := strings.TrimSpace(conflictID)
	if cleanID == "" {
		return SyncConflict{}, errs.Wrap(errs.ErrNotFound, "store", "get_sync_conflict", nil)
	}
	const q = `SELECT id, pair_id, rel_path, conflict_path, side, reason, resolved, created_at
		FROM sync_conflict WHERE id = ?;`
	var c SyncConflict
	var resolvedInt int
	err := s.db.QueryRowContext(ctx, q, cleanID).Scan(
		&c.ID, &c.PairID, &c.RelPath, &c.ConflictPath, &c.Side, &c.Reason, &resolvedInt, &c.CreatedAt,
	)
	if err != nil {
		return SyncConflict{}, mapNotFound(err, "get_sync_conflict")
	}
	c.Resolved = resolvedInt != 0
	return c, nil
}

// ResolveSyncConflict 将指定冲突记录标记为已解决，并按需更新裁决原因说明。
func (s *Store) ResolveSyncConflict(ctx context.Context, conflictID, reason string) error {
	cleanID := strings.TrimSpace(conflictID)
	if cleanID == "" {
		return errs.Wrap(errs.ErrNotFound, "store", "resolve_sync_conflict", nil)
	}
	cleanReason := strings.TrimSpace(reason)
	res, err := s.db.ExecContext(ctx, `
		UPDATE sync_conflict
		SET resolved = 1,
		    reason   = CASE WHEN ? <> '' THEN ? ELSE reason END
		WHERE id = ?;
	`, cleanReason, cleanReason, cleanID)
	if err != nil {
		return err
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		return mapNotFound(sqlErrNoRows, "resolve_sync_conflict")
	}
	return nil
}
