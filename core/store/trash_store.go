package store

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/lcq3327/rockpan/core/errs"
)

const defaultTrashRetentionDays = 30

// InsertTrashItem 写入一条回收站条目；当 IsEncrypted 为 true 时强制校验零明文落盘约束（D-020）。
func (s *Store) InsertTrashItem(ctx context.Context, item TrashItem) (TrashItem, error) {
	item.ID = strings.TrimSpace(item.ID)
	if item.ID == "" {
		id, err := newP5StoreID("tr")
		if err != nil {
			return TrashItem{}, err
		}
		item.ID = id
	}
	item.AccountID = strings.TrimSpace(item.AccountID)
	if item.AccountID == "" {
		return TrashItem{}, errors.New("store: trash_item account_id 不能为空")
	}
	item.Track = strings.ToLower(strings.TrimSpace(item.Track))
	if item.Track == "" {
		item.Track = TrashTrackVFSSoft
	}
	if item.Track != TrashTrackVFSSoft && item.Track != TrashTrackDriverNative {
		return TrashItem{}, errors.New("store: trash_item track 必须为 vfs_soft 或 driver_native")
	}

	if item.IsEncrypted {
		// 硬性零明文规则：加密区回收站条目禁止在明文列留存文件名或路径，必须经 Vault 密封后写入 sealed_meta_b64。
		if item.DisplayName != "" || item.OrigVFSPath != "" || item.TrashVFSPath != "" {
			return TrashItem{}, errs.WrapWithDetail(errs.ErrPermission, "store", "insert_trash_item", "plaintext_forbidden", "加密区回收站条目禁止在明文列保存文件名或路径", nil)
		}
		if strings.TrimSpace(item.SealedMetaB64) == "" {
			return TrashItem{}, errors.New("store: 加密区回收站条目缺少 sealed_meta_b64 密封载荷")
		}
	}

	if item.DeletedAt <= 0 {
		item.DeletedAt = time.Now().Unix()
	}
	if item.ExpiresAt <= 0 {
		item.ExpiresAt = item.DeletedAt + int64(defaultTrashRetentionDays)*secondsPerDay
	}

	const q = `INSERT INTO trash_item(
		id, account_id, track, is_encrypted, display_name, orig_vfs_path, trash_vfs_path,
		sealed_meta_b64, size_bytes, is_dir, deleted_at, expires_at
	) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?);`
	if _, err := s.db.ExecContext(ctx, q,
		item.ID, item.AccountID, item.Track, boolToInt(item.IsEncrypted),
		item.DisplayName, item.OrigVFSPath, item.TrashVFSPath, item.SealedMetaB64,
		item.SizeBytes, boolToInt(item.IsDir), item.DeletedAt, item.ExpiresAt,
	); err != nil {
		return TrashItem{}, err
	}
	return item, nil
}

// GetTrashItem 按 ID 查询单条回收站元数据；不存在时返回 errs.ErrNotFound。
func (s *Store) GetTrashItem(ctx context.Context, id string) (TrashItem, error) {
	cleanID := strings.TrimSpace(id)
	if cleanID == "" {
		return TrashItem{}, errs.Wrap(errs.ErrNotFound, "store", "get_trash_item", nil)
	}
	const q = `SELECT id, account_id, track, is_encrypted, display_name, orig_vfs_path, trash_vfs_path,
		sealed_meta_b64, size_bytes, is_dir, deleted_at, expires_at
		FROM trash_item WHERE id = ?;`
	var item TrashItem
	var encInt, dirInt int
	err := s.db.QueryRowContext(ctx, q, cleanID).Scan(
		&item.ID, &item.AccountID, &item.Track, &encInt, &item.DisplayName, &item.OrigVFSPath, &item.TrashVFSPath,
		&item.SealedMetaB64, &item.SizeBytes, &dirInt, &item.DeletedAt, &item.ExpiresAt,
	)
	if err != nil {
		return TrashItem{}, mapNotFound(err, "get_trash_item")
	}
	item.IsEncrypted = encInt != 0
	item.IsDir = dirInt != 0
	return item, nil
}

// ListTrashItems 按删除时间倒序查询回收站条目（accountID 非空时按账号过滤）。
func (s *Store) ListTrashItems(ctx context.Context, accountID string) ([]TrashItem, error) {
	var (
		query string
		args  []any
	)
	if acc := strings.TrimSpace(accountID); acc != "" {
		query = `SELECT id, account_id, track, is_encrypted, display_name, orig_vfs_path, trash_vfs_path,
			sealed_meta_b64, size_bytes, is_dir, deleted_at, expires_at
			FROM trash_item WHERE account_id = ? ORDER BY deleted_at DESC, id DESC;`
		args = []any{acc}
	} else {
		query = `SELECT id, account_id, track, is_encrypted, display_name, orig_vfs_path, trash_vfs_path,
			sealed_meta_b64, size_bytes, is_dir, deleted_at, expires_at
			FROM trash_item ORDER BY deleted_at DESC, id DESC;`
	}
	return s.queryTrashItems(ctx, query, args...)
}

// DeleteTrashItem 按 ID 删除回收站元数据记录；未命中时返回 errs.ErrNotFound。
func (s *Store) DeleteTrashItem(ctx context.Context, id string) error {
	cleanID := strings.TrimSpace(id)
	if cleanID == "" {
		return errs.Wrap(errs.ErrNotFound, "store", "delete_trash_item", nil)
	}
	res, err := s.db.ExecContext(ctx, `DELETE FROM trash_item WHERE id = ?;`, cleanID)
	if err != nil {
		return err
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		return mapNotFound(sqlErrNoRows, "delete_trash_item")
	}
	return nil
}

// ListExpiredTrashItems 返回到期时间不晚于 nowUnix 的全部回收站条目（按过期时间升序）。
func (s *Store) ListExpiredTrashItems(ctx context.Context, nowUnix int64) ([]TrashItem, error) {
	if nowUnix <= 0 {
		nowUnix = time.Now().Unix()
	}
	const q = `SELECT id, account_id, track, is_encrypted, display_name, orig_vfs_path, trash_vfs_path,
		sealed_meta_b64, size_bytes, is_dir, deleted_at, expires_at
		FROM trash_item WHERE expires_at > 0 AND expires_at <= ? ORDER BY expires_at ASC, id ASC;`
	return s.queryTrashItems(ctx, q, nowUnix)
}

func (s *Store) queryTrashItems(ctx context.Context, query string, args ...any) ([]TrashItem, error) {
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []TrashItem
	for rows.Next() {
		var item TrashItem
		var encInt, dirInt int
		if err := rows.Scan(
			&item.ID, &item.AccountID, &item.Track, &encInt, &item.DisplayName, &item.OrigVFSPath, &item.TrashVFSPath,
			&item.SealedMetaB64, &item.SizeBytes, &dirInt, &item.DeletedAt, &item.ExpiresAt,
		); err != nil {
			return nil, err
		}
		item.IsEncrypted = encInt != 0
		item.IsDir = dirInt != 0
		out = append(out, item)
	}
	return out, rows.Err()
}
