package store

import (
	"context"
	"database/sql"
	"errors"
	stdpath "path"
	"strings"
	"time"

	"github.com/lcq3327/rockpan/core/errs"
)

func normalizeConsoleSharePath(raw string) (string, error) {
	s := strings.ReplaceAll(strings.TrimSpace(raw), "\\", "/")
	if s == "" || strings.ContainsRune(s, 0) {
		return "", errors.New("store: console_share_link vfs_path 不能为空或包含非法空字符")
	}
	for _, seg := range strings.Split(s, "/") {
		if seg == ".." {
			return "", errors.New("store: console_share_link vfs_path 禁止包含越界段 (..)")
		}
	}
	clean := stdpath.Clean("/" + strings.TrimPrefix(s, "/"))
	if clean == "" || clean == "/" || clean == "." {
		return "", errors.New("store: console_share_link vfs_path 不能为根目录")
	}
	return clean, nil
}

func normalizeConsoleShareInput(link ConsoleShareLink) (ConsoleShareLink, error) {
	link.ID = strings.TrimSpace(link.ID)
	if link.ID != "" {
		if link.ID == "." || link.ID == ".." || strings.ContainsAny(link.ID, `/\`) {
			return ConsoleShareLink{}, errors.New("store: console_share_link id 格式非法")
		}
	}
	link.ShareKeyHash = strings.ToLower(strings.TrimSpace(link.ShareKeyHash))
	if link.ShareKeyHash == "" {
		return ConsoleShareLink{}, errors.New("store: console_share_link share_key_hash 不能为空")
	}
	link.AccountID = strings.TrimSpace(link.AccountID)
	if link.AccountID == "" || strings.ContainsRune(link.AccountID, 0) || strings.ContainsAny(link.AccountID, `/\`) {
		return ConsoleShareLink{}, errors.New("store: console_share_link account_id 非法")
	}
	cleanPath, err := normalizeConsoleSharePath(link.VFSPath)
	if err != nil {
		return ConsoleShareLink{}, err
	}
	link.VFSPath = cleanPath
	link.Title = strings.TrimSpace(link.Title)
	if link.Title == "" {
		link.Title = stdpath.Base(cleanPath)
	}
	link.PassHash = strings.TrimSpace(link.PassHash)
	if link.PassHash != "" {
		link.HasPass = true
	} else if link.HasPass {
		return ConsoleShareLink{}, errors.New("store: console_share_link has_pass 为 true 时 pass_hash 不能为空")
	}
	if link.ExpiresAt < 0 {
		return ConsoleShareLink{}, errors.New("store: console_share_link expires_at 不能为负数")
	}
	if link.MaxDownloads < 0 {
		return ConsoleShareLink{}, errors.New("store: console_share_link max_downloads 不能为负数")
	}
	if link.DownloadCount < 0 {
		link.DownloadCount = 0
	}
	if link.CreatedAt <= 0 {
		link.CreatedAt = time.Now().Unix()
	}
	return link, nil
}

const consoleShareSelectColumns = `id, share_key_hash, account_id, vfs_path, title, is_dir, has_pass, pass_hash,
	expires_at, max_downloads, download_count, enabled, created_at`

func scanConsoleShareLinkRow(scanner interface{ Scan(dest ...any) error }) (ConsoleShareLink, error) {
	var (
		l          ConsoleShareLink
		isDirInt   int
		hasPassInt int
		enabledInt int
	)
	err := scanner.Scan(
		&l.ID, &l.ShareKeyHash, &l.AccountID, &l.VFSPath, &l.Title,
		&isDirInt, &hasPassInt, &l.PassHash, &l.ExpiresAt,
		&l.MaxDownloads, &l.DownloadCount, &enabledInt, &l.CreatedAt,
	)
	if err != nil {
		return ConsoleShareLink{}, err
	}
	l.IsDir = isDirInt != 0
	l.HasPass = hasPassInt != 0
	l.Enabled = enabledInt != 0
	return l, nil
}

// ListConsoleShareLinks 按创建时间倒序返回全部无头只读分享外链元数据。
func (s *Store) ListConsoleShareLinks(ctx context.Context) ([]ConsoleShareLink, error) {
	const q = `SELECT ` + consoleShareSelectColumns + ` FROM console_share_link ORDER BY created_at DESC, id ASC;`
	rows, err := s.db.QueryContext(ctx, q)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]ConsoleShareLink, 0)
	for rows.Next() {
		l, scanErr := scanConsoleShareLinkRow(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

// GetConsoleShareLinkByID 按 ID 查询单条分享外链记录；不存在时返回 errs.ErrNotFound。
func (s *Store) GetConsoleShareLinkByID(ctx context.Context, id string) (ConsoleShareLink, error) {
	cleanID := strings.TrimSpace(id)
	if cleanID == "" {
		return ConsoleShareLink{}, errs.Wrap(errs.ErrNotFound, "store", "get_console_share_by_id", nil)
	}
	const q = `SELECT ` + consoleShareSelectColumns + ` FROM console_share_link WHERE id = ?;`
	l, err := scanConsoleShareLinkRow(s.db.QueryRowContext(ctx, q, cleanID))
	if err != nil {
		return ConsoleShareLink{}, mapNotFound(err, "get_console_share_by_id")
	}
	return l, nil
}

// GetConsoleShareLinkByKeyHash 按分享键 SHA-256 哈希查询单条分享外链记录；不存在时返回 errs.ErrNotFound。
func (s *Store) GetConsoleShareLinkByKeyHash(ctx context.Context, keyHash string) (ConsoleShareLink, error) {
	cleanHash := strings.ToLower(strings.TrimSpace(keyHash))
	if cleanHash == "" {
		return ConsoleShareLink{}, errs.Wrap(errs.ErrNotFound, "store", "get_console_share_by_key_hash", nil)
	}
	const q = `SELECT ` + consoleShareSelectColumns + ` FROM console_share_link WHERE share_key_hash = ?;`
	l, err := scanConsoleShareLinkRow(s.db.QueryRowContext(ctx, q, cleanHash))
	if err != nil {
		return ConsoleShareLink{}, mapNotFound(err, "get_console_share_by_key_hash")
	}
	return l, nil
}

// SaveConsoleShareLink 校验并写入或更新无头只读分享外链（库内仅持久化 key SHA-256 哈希与口令哈希）。
func (s *Store) SaveConsoleShareLink(ctx context.Context, link ConsoleShareLink) (ConsoleShareLink, error) {
	norm, err := normalizeConsoleShareInput(link)
	if err != nil {
		return ConsoleShareLink{}, err
	}
	if norm.ID == "" {
		id, idErr := newP5StoreID("csl")
		if idErr != nil {
			return ConsoleShareLink{}, idErr
		}
		norm.ID = id
	}

	const q = `INSERT INTO console_share_link(
		id, share_key_hash, account_id, vfs_path, title, is_dir, has_pass, pass_hash,
		expires_at, max_downloads, download_count, enabled, created_at
	) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	ON CONFLICT(id) DO UPDATE SET
		share_key_hash = excluded.share_key_hash,
		account_id     = excluded.account_id,
		vfs_path       = excluded.vfs_path,
		title          = excluded.title,
		is_dir         = excluded.is_dir,
		has_pass       = excluded.has_pass,
		pass_hash      = excluded.pass_hash,
		expires_at     = excluded.expires_at,
		max_downloads  = excluded.max_downloads,
		download_count = excluded.download_count,
		enabled        = excluded.enabled;`
	if _, err := s.db.ExecContext(ctx, q,
		norm.ID, norm.ShareKeyHash, norm.AccountID, norm.VFSPath, norm.Title,
		boolToInt(norm.IsDir), boolToInt(norm.HasPass), norm.PassHash,
		norm.ExpiresAt, norm.MaxDownloads, norm.DownloadCount, boolToInt(norm.Enabled), norm.CreatedAt,
	); err != nil {
		return ConsoleShareLink{}, err
	}
	return norm, nil
}

// DeleteConsoleShareLink 按 ID 吊销并删除分享外链；不存在时返回 errs.ErrNotFound。
func (s *Store) DeleteConsoleShareLink(ctx context.Context, id string) error {
	cleanID := strings.TrimSpace(id)
	if cleanID == "" {
		return errs.Wrap(errs.ErrNotFound, "store", "delete_console_share", nil)
	}
	res, err := s.db.ExecContext(ctx, `DELETE FROM console_share_link WHERE id = ?;`, cleanID)
	if err != nil {
		return err
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		return errs.Wrap(errs.ErrNotFound, "store", "delete_console_share", sql.ErrNoRows)
	}
	return nil
}

// IncrementConsoleShareDownload 在启用、未过期且未达下载次数上限的前提下原子递增 download_count。
func (s *Store) IncrementConsoleShareDownload(ctx context.Context, id string, nowUnix int64) (ConsoleShareLink, error) {
	cleanID := strings.TrimSpace(id)
	if cleanID == "" {
		return ConsoleShareLink{}, errs.Wrap(errs.ErrNotFound, "store", "increment_console_share_download", nil)
	}
	if nowUnix <= 0 {
		nowUnix = time.Now().Unix()
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return ConsoleShareLink{}, err
	}
	defer func() { _ = tx.Rollback() }()

	res, err := tx.ExecContext(ctx, `
		UPDATE console_share_link
		SET download_count = download_count + 1
		WHERE id = ?
		  AND enabled = 1
		  AND (expires_at = 0 OR expires_at > ?)
		  AND (max_downloads = 0 OR download_count < max_downloads);
	`, cleanID, nowUnix)
	if err != nil {
		return ConsoleShareLink{}, err
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return ConsoleShareLink{}, err
	}
	if affected == 0 {
		var exists int
		chkErr := tx.QueryRowContext(ctx, `SELECT 1 FROM console_share_link WHERE id = ?;`, cleanID).Scan(&exists)
		if chkErr != nil {
			return ConsoleShareLink{}, mapNotFound(chkErr, "increment_console_share_download")
		}
		return ConsoleShareLink{}, errs.WrapWithDetail(
			errs.ErrPermission,
			"store",
			"increment_console_share_download",
			"share_unavailable",
			"分享外链已停用、已过期或已达到最大下载次数",
			nil,
		)
	}

	const selQ = `SELECT ` + consoleShareSelectColumns + ` FROM console_share_link WHERE id = ?;`
	updated, err := scanConsoleShareLinkRow(tx.QueryRowContext(ctx, selQ, cleanID))
	if err != nil {
		return ConsoleShareLink{}, mapNotFound(err, "increment_console_share_download")
	}
	if err := tx.Commit(); err != nil {
		return ConsoleShareLink{}, err
	}
	return updated, nil
}

// CountActiveConsoleShareLinks 统计当前处于启用状态、未过期且未达下载上限的有效分享外链数。
func (s *Store) CountActiveConsoleShareLinks(ctx context.Context, nowUnix int64) (int, error) {
	if nowUnix <= 0 {
		nowUnix = time.Now().Unix()
	}
	var cnt int
	err := s.db.QueryRowContext(ctx, `
		SELECT COUNT(1)
		FROM console_share_link
		WHERE enabled = 1
		  AND (expires_at = 0 OR expires_at > ?)
		  AND (max_downloads = 0 OR download_count < max_downloads);
	`, nowUnix).Scan(&cnt)
	if err != nil {
		return 0, err
	}
	return cnt, nil
}
