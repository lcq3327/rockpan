package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	stdpath "path"
	"strings"
	"time"

	"github.com/lcq3327/rockpan/core/errs"
)

const defaultMobilePhotoBackupID = "mobile-photo-default"

func normalizeOfflineVFSPath(raw string) (string, error) {
	s := strings.ReplaceAll(strings.TrimSpace(raw), "\\", "/")
	if strings.ContainsRune(s, 0) {
		return "", errors.New("store: offline_cache_item vfs_path 包含非法空字符")
	}
	for _, seg := range strings.Split(s, "/") {
		if seg == ".." {
			return "", errors.New("store: offline_cache_item vfs_path 禁止包含越界段 (..)")
		}
	}
	if s == "" || s == "/" || s == "." {
		return "", errors.New("store: offline_cache_item vfs_path 必须指向具体文件路径")
	}
	clean := stdpath.Clean("/" + strings.TrimPrefix(s, "/"))
	if clean == "/" || clean == "." {
		return "", errors.New("store: offline_cache_item vfs_path 必须指向具体文件路径")
	}
	return clean, nil
}

func isValidOfflineCacheStatus(status string) bool {
	switch status {
	case OfflineCacheStatusPending,
		OfflineCacheStatusCached,
		OfflineCacheStatusStale,
		OfflineCacheStatusError:
		return true
	default:
		return false
	}
}

func scanOfflineCacheItem(row interface {
	Scan(dest ...any) error
}) (OfflineCacheItem, error) {
	var item OfflineCacheItem
	var pinnedInt int
	err := row.Scan(
		&item.ID,
		&item.AccountID,
		&item.VFSPath,
		&item.LocalCachePath,
		&item.SizeBytes,
		&item.RemoteMTime,
		&item.RemoteHash,
		&item.Status,
		&pinnedInt,
		&item.LastAccessedAt,
		&item.UpdatedAt,
	)
	if err != nil {
		return OfflineCacheItem{}, err
	}
	item.Pinned = pinnedInt != 0
	return item, nil
}

func scanOfflineCacheRows(rows *sql.Rows) ([]OfflineCacheItem, error) {
	out := make([]OfflineCacheItem, 0)
	for rows.Next() {
		item, err := scanOfflineCacheItem(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

// ListOfflineCacheItems 返回全部星标离线缓存条目（固定优先，最近更新靠前）。
func (s *Store) ListOfflineCacheItems(ctx context.Context) ([]OfflineCacheItem, error) {
	const q = `SELECT id, account_id, vfs_path, local_cache_path, size_bytes, remote_mtime, remote_hash,
		status, pinned, last_accessed_at, updated_at
		FROM offline_cache_item
		ORDER BY pinned DESC, updated_at DESC, id ASC;`
	rows, err := s.db.QueryContext(ctx, q)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanOfflineCacheRows(rows)
}

// GetOfflineCacheItem 按 ID 查询单条星标离线缓存条目；不存在时返回 errs.ErrNotFound。
func (s *Store) GetOfflineCacheItem(ctx context.Context, id string) (OfflineCacheItem, error) {
	cleanID := strings.TrimSpace(id)
	if cleanID == "" {
		return OfflineCacheItem{}, errs.Wrap(errs.ErrNotFound, "store", "get_offline_cache_item", nil)
	}
	const q = `SELECT id, account_id, vfs_path, local_cache_path, size_bytes, remote_mtime, remote_hash,
		status, pinned, last_accessed_at, updated_at
		FROM offline_cache_item WHERE id = ?;`
	item, err := scanOfflineCacheItem(s.db.QueryRowContext(ctx, q, cleanID))
	if err != nil {
		return OfflineCacheItem{}, mapNotFound(err, "get_offline_cache_item")
	}
	return item, nil
}

// GetOfflineCacheItemByPath 按账号 ID 与规范化虚拟路径查询单条离线缓存条目。
func (s *Store) GetOfflineCacheItemByPath(ctx context.Context, accountID, vfsPath string) (OfflineCacheItem, error) {
	accID := strings.TrimSpace(accountID)
	cleanPath, err := normalizeOfflineVFSPath(vfsPath)
	if accID == "" || err != nil {
		return OfflineCacheItem{}, errs.Wrap(errs.ErrNotFound, "store", "get_offline_cache_item_by_path", err)
	}
	const q = `SELECT id, account_id, vfs_path, local_cache_path, size_bytes, remote_mtime, remote_hash,
		status, pinned, last_accessed_at, updated_at
		FROM offline_cache_item WHERE account_id = ? AND vfs_path = ?;`
	item, qErr := scanOfflineCacheItem(s.db.QueryRowContext(ctx, q, accID, cleanPath))
	if qErr != nil {
		return OfflineCacheItem{}, mapNotFound(qErr, "get_offline_cache_item_by_path")
	}
	return item, nil
}

// UpsertOfflineCacheItem 新增或更新星标离线缓存条目（按 id 或 account_id+vfs_path 唯一键幂等写回）。
func (s *Store) UpsertOfflineCacheItem(ctx context.Context, item OfflineCacheItem) (OfflineCacheItem, error) {
	item.ID = strings.TrimSpace(item.ID)
	item.AccountID = strings.TrimSpace(item.AccountID)
	if item.AccountID == "" {
		return OfflineCacheItem{}, errors.New("store: offline_cache_item account_id 不能为空")
	}
	cleanPath, err := normalizeOfflineVFSPath(item.VFSPath)
	if err != nil {
		return OfflineCacheItem{}, err
	}
	item.VFSPath = cleanPath
	item.LocalCachePath = strings.TrimSpace(item.LocalCachePath)
	if item.SizeBytes < 0 {
		item.SizeBytes = 0
	}
	item.RemoteHash = strings.TrimSpace(item.RemoteHash)
	item.Status = strings.ToLower(strings.TrimSpace(item.Status))
	if item.Status == "" {
		item.Status = OfflineCacheStatusPending
	}
	if !isValidOfflineCacheStatus(item.Status) {
		return OfflineCacheItem{}, fmt.Errorf("store: offline_cache_item status %q 非法", item.Status)
	}

	now := time.Now().Unix()
	if item.UpdatedAt <= 0 {
		item.UpdatedAt = now
	}
	if item.LastAccessedAt <= 0 {
		item.LastAccessedAt = item.UpdatedAt
	}

	if item.ID == "" {
		if existing, getErr := s.GetOfflineCacheItemByPath(ctx, item.AccountID, item.VFSPath); getErr == nil {
			item.ID = existing.ID
		} else {
			genID, idErr := newP5StoreID("oc")
			if idErr != nil {
				return OfflineCacheItem{}, idErr
			}
			item.ID = genID
		}
	} else {
		if item.ID == "." || item.ID == ".." || strings.ContainsAny(item.ID, `/\`) {
			return OfflineCacheItem{}, errors.New("store: offline_cache_item id 格式非法")
		}
		if existing, getErr := s.GetOfflineCacheItemByPath(ctx, item.AccountID, item.VFSPath); getErr == nil && existing.ID != item.ID {
			item.ID = existing.ID
		}
	}

	const q = `INSERT INTO offline_cache_item(
		id, account_id, vfs_path, local_cache_path, size_bytes, remote_mtime, remote_hash,
		status, pinned, last_accessed_at, updated_at
	) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	ON CONFLICT(id) DO UPDATE SET
		account_id       = excluded.account_id,
		vfs_path         = excluded.vfs_path,
		local_cache_path = excluded.local_cache_path,
		size_bytes       = excluded.size_bytes,
		remote_mtime     = excluded.remote_mtime,
		remote_hash      = excluded.remote_hash,
		status           = excluded.status,
		pinned           = excluded.pinned,
		last_accessed_at = excluded.last_accessed_at,
		updated_at       = excluded.updated_at;`

	if _, err := s.db.ExecContext(ctx, q,
		item.ID,
		item.AccountID,
		item.VFSPath,
		item.LocalCachePath,
		item.SizeBytes,
		item.RemoteMTime,
		item.RemoteHash,
		item.Status,
		boolToInt(item.Pinned),
		item.LastAccessedAt,
		item.UpdatedAt,
	); err != nil {
		return OfflineCacheItem{}, err
	}
	return s.GetOfflineCacheItem(ctx, item.ID)
}

// TouchOfflineCacheItem 刷新指定离线缓存条目的最近访问时间戳（供 LRU 淘汰排序使用）。
func (s *Store) TouchOfflineCacheItem(ctx context.Context, id string, accessedAt int64) error {
	cleanID := strings.TrimSpace(id)
	if cleanID == "" {
		return errs.Wrap(errs.ErrNotFound, "store", "touch_offline_cache_item", nil)
	}
	if accessedAt <= 0 {
		accessedAt = time.Now().Unix()
	}
	res, err := s.db.ExecContext(ctx, `UPDATE offline_cache_item SET last_accessed_at = ? WHERE id = ?;`, accessedAt, cleanID)
	if err != nil {
		return err
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		return mapNotFound(sql.ErrNoRows, "touch_offline_cache_item")
	}
	return nil
}

// DeleteOfflineCacheItem 删除指定 ID 的离线缓存元数据记录；不存在时返回 errs.ErrNotFound。
func (s *Store) DeleteOfflineCacheItem(ctx context.Context, id string) error {
	cleanID := strings.TrimSpace(id)
	if cleanID == "" {
		return errs.Wrap(errs.ErrNotFound, "store", "delete_offline_cache_item", nil)
	}
	res, err := s.db.ExecContext(ctx, `DELETE FROM offline_cache_item WHERE id = ?;`, cleanID)
	if err != nil {
		return err
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		return mapNotFound(sql.ErrNoRows, "delete_offline_cache_item")
	}
	return nil
}

// SumOfflineCacheBytes 统计当前离线缓存库表中占用的总字节数。
func (s *Store) SumOfflineCacheBytes(ctx context.Context) (int64, error) {
	var total int64
	err := s.db.QueryRowContext(ctx, `SELECT COALESCE(SUM(size_bytes), 0) FROM offline_cache_item;`).Scan(&total)
	return total, err
}

// ListEvictableCacheItems 按「非固定优先、最久未访问优先」的 LRU 顺序返回待淘汰候选列表。
func (s *Store) ListEvictableCacheItems(ctx context.Context) ([]OfflineCacheItem, error) {
	const q = `SELECT id, account_id, vfs_path, local_cache_path, size_bytes, remote_mtime, remote_hash,
		status, pinned, last_accessed_at, updated_at
		FROM offline_cache_item
		ORDER BY pinned ASC, last_accessed_at ASC, updated_at ASC, id ASC;`
	rows, err := s.db.QueryContext(ctx, q)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanOfflineCacheRows(rows)
}

func normalizeMobileTargetDir(raw string) (string, error) {
	s := strings.ReplaceAll(strings.TrimSpace(raw), "\\", "/")
	if strings.ContainsRune(s, 0) {
		return "", errors.New("store: mobile_photo_backup target_dir 包含非法空字符")
	}
	for _, seg := range strings.Split(s, "/") {
		if seg == ".." {
			return "", errors.New("store: mobile_photo_backup target_dir 禁止包含越界段 (..)")
		}
	}
	if s == "" || s == "/" || s == "." {
		return "", errors.New("store: mobile_photo_backup target_dir 必须指定网盘挂载子目录")
	}
	clean := stdpath.Clean("/" + strings.TrimPrefix(s, "/"))
	if clean == "/" || clean == "." {
		return "", errors.New("store: mobile_photo_backup target_dir 必须指定网盘挂载子目录")
	}
	return clean, nil
}

func normalizeSourceDirsJSON(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "[]", nil
	}
	var dirs []string
	if err := json.Unmarshal([]byte(trimmed), &dirs); err != nil {
		return "", fmt.Errorf("store: mobile_photo_backup source_dirs_json 解析失败: %w", err)
	}
	cleaned := make([]string, 0, len(dirs))
	for _, d := range dirs {
		s := strings.TrimSpace(d)
		if s == "" {
			continue
		}
		if strings.ContainsRune(s, 0) {
			return "", errors.New("store: mobile_photo_backup source_dirs 包含非法空字符")
		}
		cleaned = append(cleaned, s)
	}
	encoded, err := json.Marshal(cleaned)
	if err != nil {
		return "", err
	}
	return string(encoded), nil
}

func scanMobilePhotoBackup(row interface {
	Scan(dest ...any) error
}) (MobilePhotoBackupConfig, error) {
	var cfg MobilePhotoBackupConfig
	var wifiInt, chargingInt, enabledInt int
	err := row.Scan(
		&cfg.ID,
		&cfg.AccountID,
		&cfg.TargetDir,
		&cfg.SourceDirsJSON,
		&wifiInt,
		&chargingInt,
		&cfg.BatteryMinPct,
		&cfg.IntervalMin,
		&enabledInt,
		&cfg.LastScanAt,
		&cfg.UploadedCount,
		&cfg.SkippedCount,
		&cfg.LastErr,
		&cfg.UpdatedAt,
	)
	if err != nil {
		return MobilePhotoBackupConfig{}, err
	}
	cfg.WifiOnly = wifiInt != 0
	cfg.ChargingOnly = chargingInt != 0
	cfg.Enabled = enabledInt != 0
	return cfg, nil
}

// GetMobilePhotoBackup 查询当前 Android 自动相册增量备份配置；未配置时返回 errs.ErrNotFound。
func (s *Store) GetMobilePhotoBackup(ctx context.Context) (MobilePhotoBackupConfig, error) {
	const q = `SELECT id, account_id, target_dir, source_dirs_json, wifi_only, charging_only,
		battery_min_pct, interval_min, enabled, last_scan_at, uploaded_count, skipped_count, last_err, updated_at
		FROM mobile_photo_backup
		ORDER BY updated_at DESC, id ASC
		LIMIT 1;`
	cfg, err := scanMobilePhotoBackup(s.db.QueryRowContext(ctx, q))
	if err != nil {
		return MobilePhotoBackupConfig{}, mapNotFound(err, "get_mobile_photo_backup")
	}
	return cfg, nil
}

// SaveMobilePhotoBackup 新增或更新 Android 自动相册增量备份配置。
func (s *Store) SaveMobilePhotoBackup(ctx context.Context, cfg MobilePhotoBackupConfig) (MobilePhotoBackupConfig, error) {
	cfg.ID = strings.TrimSpace(cfg.ID)
	cfg.AccountID = strings.TrimSpace(cfg.AccountID)
	if cfg.AccountID == "" {
		return MobilePhotoBackupConfig{}, errors.New("store: mobile_photo_backup account_id 不能为空")
	}
	cleanTarget, err := normalizeMobileTargetDir(cfg.TargetDir)
	if err != nil {
		return MobilePhotoBackupConfig{}, err
	}
	cfg.TargetDir = cleanTarget

	srcJSON, err := normalizeSourceDirsJSON(cfg.SourceDirsJSON)
	if err != nil {
		return MobilePhotoBackupConfig{}, err
	}
	cfg.SourceDirsJSON = srcJSON

	if cfg.BatteryMinPct < 0 || cfg.BatteryMinPct > 100 {
		return MobilePhotoBackupConfig{}, errors.New("store: mobile_photo_backup battery_min_pct 必须在 0～100 之间")
	}
	if cfg.IntervalMin <= 0 {
		cfg.IntervalMin = 30
	}
	if cfg.ID == "" {
		if existing, getErr := s.GetMobilePhotoBackup(ctx); getErr == nil && existing.ID != "" {
			cfg.ID = existing.ID
		} else {
			cfg.ID = defaultMobilePhotoBackupID
		}
	} else if cfg.ID == "." || cfg.ID == ".." || strings.ContainsAny(cfg.ID, `/\`) {
		return MobilePhotoBackupConfig{}, errors.New("store: mobile_photo_backup id 格式非法")
	}

	now := time.Now().Unix()
	if cfg.UpdatedAt <= 0 {
		cfg.UpdatedAt = now
	}

	const q = `INSERT INTO mobile_photo_backup(
		id, account_id, target_dir, source_dirs_json, wifi_only, charging_only,
		battery_min_pct, interval_min, enabled, last_scan_at, uploaded_count, skipped_count, last_err, updated_at
	) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	ON CONFLICT(id) DO UPDATE SET
		account_id       = excluded.account_id,
		target_dir       = excluded.target_dir,
		source_dirs_json = excluded.source_dirs_json,
		wifi_only        = excluded.wifi_only,
		charging_only    = excluded.charging_only,
		battery_min_pct  = excluded.battery_min_pct,
		interval_min     = excluded.interval_min,
		enabled          = excluded.enabled,
		updated_at       = excluded.updated_at;`

	if _, err := s.db.ExecContext(ctx, q,
		cfg.ID,
		cfg.AccountID,
		cfg.TargetDir,
		cfg.SourceDirsJSON,
		boolToInt(cfg.WifiOnly),
		boolToInt(cfg.ChargingOnly),
		cfg.BatteryMinPct,
		cfg.IntervalMin,
		boolToInt(cfg.Enabled),
		cfg.LastScanAt,
		cfg.UploadedCount,
		cfg.SkippedCount,
		strings.TrimSpace(cfg.LastErr),
		cfg.UpdatedAt,
	); err != nil {
		return MobilePhotoBackupConfig{}, err
	}

	const getByID = `SELECT id, account_id, target_dir, source_dirs_json, wifi_only, charging_only,
		battery_min_pct, interval_min, enabled, last_scan_at, uploaded_count, skipped_count, last_err, updated_at
		FROM mobile_photo_backup WHERE id = ?;`
	saved, err := scanMobilePhotoBackup(s.db.QueryRowContext(ctx, getByID, cfg.ID))
	if err != nil {
		return MobilePhotoBackupConfig{}, mapNotFound(err, "save_mobile_photo_backup")
	}
	return saved, nil
}

// UpdateMobilePhotoBackupStats 更新最近一次相册扫描统计（上传数、跳过数与错误信息）。
func (s *Store) UpdateMobilePhotoBackupStats(
	ctx context.Context,
	id string,
	lastScanAt int64,
	uploadedCount int,
	skippedCount int,
	lastErr string,
) error {
	cleanID := strings.TrimSpace(id)
	if cleanID == "" {
		return errs.Wrap(errs.ErrNotFound, "store", "update_mobile_photo_backup_stats", nil)
	}
	now := time.Now().Unix()
	if lastScanAt <= 0 {
		lastScanAt = now
	}
	if uploadedCount < 0 {
		uploadedCount = 0
	}
	if skippedCount < 0 {
		skippedCount = 0
	}
	const q = `UPDATE mobile_photo_backup SET
		last_scan_at   = ?,
		uploaded_count = ?,
		skipped_count  = ?,
		last_err       = ?,
		updated_at     = ?
		WHERE id = ?;`
	res, err := s.db.ExecContext(ctx, q, lastScanAt, uploadedCount, skippedCount, strings.TrimSpace(lastErr), now, cleanID)
	if err != nil {
		return err
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		return mapNotFound(sql.ErrNoRows, "update_mobile_photo_backup_stats")
	}
	return nil
}
