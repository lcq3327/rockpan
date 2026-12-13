package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"
)

var sqlErrNoRows = sql.ErrNoRows

// Mount 表示将某个网盘账号绑定到 VFS 路径及可选本地盘符的挂载配置。
type Mount struct {
	ID         string
	AccountID  string
	VFSPath    string
	RootID     string
	Letter     string
	Profile    string
	ReadOnly   bool
	AutoMount  bool
	LinkMode   string
	VolumeName string
	CreatedAt  int64
}

// SaveMount 新增或更新一条挂载记录。
func (s *Store) SaveMount(ctx context.Context, m Mount) error {
	if m.ID == "" || m.AccountID == "" || m.VFSPath == "" {
		return fmt.Errorf("store: mount.id、account_id 与 vfs_path 不能为空")
	}
	if !strings.HasPrefix(m.VFSPath, "/") {
		m.VFSPath = "/" + m.VFSPath
	}
	if m.Profile == "" {
		m.Profile = "stream"
	}
	if m.LinkMode == "" {
		m.LinkMode = "auto"
	}
	if m.CreatedAt == 0 {
		m.CreatedAt = time.Now().Unix()
	}

	_, err := s.db.ExecContext(ctx, `
		INSERT INTO mount(id, account_id, vfs_path, root_id, letter, profile, read_only, auto_mount, link_mode, volume_name, created_at)
		VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			account_id  = excluded.account_id,
			vfs_path    = excluded.vfs_path,
			root_id     = excluded.root_id,
			letter      = excluded.letter,
			profile     = excluded.profile,
			read_only   = excluded.read_only,
			auto_mount  = excluded.auto_mount,
			link_mode   = excluded.link_mode,
			volume_name = excluded.volume_name
	`, m.ID, m.AccountID, m.VFSPath, m.RootID, m.Letter, m.Profile,
		boolToInt(m.ReadOnly), boolToInt(m.AutoMount), m.LinkMode, m.VolumeName, m.CreatedAt)
	return err
}

// GetMount 按挂载 ID 查询。
func (s *Store) GetMount(ctx context.Context, id string) (Mount, error) {
	return s.scanOneMount(s.db.QueryRowContext(ctx, `
		SELECT id, account_id, vfs_path, root_id, letter, profile, read_only, auto_mount, link_mode, volume_name, created_at
		FROM mount WHERE id = ?
	`, id), "get_mount")
}

// GetMountByPath 按 VFS 挂载路径查询。
func (s *Store) GetMountByPath(ctx context.Context, vfsPath string) (Mount, error) {
	return s.scanOneMount(s.db.QueryRowContext(ctx, `
		SELECT id, account_id, vfs_path, root_id, letter, profile, read_only, auto_mount, link_mode, volume_name, created_at
		FROM mount WHERE vfs_path = ?
	`, vfsPath), "get_mount_by_path")
}

func (s *Store) scanOneMount(row *sql.Row, op string) (Mount, error) {
	var m Mount
	var ro, auto int
	err := row.Scan(
		&m.ID, &m.AccountID, &m.VFSPath, &m.RootID, &m.Letter,
		&m.Profile, &ro, &auto, &m.LinkMode, &m.VolumeName, &m.CreatedAt,
	)
	if err != nil {
		return Mount{}, mapNotFound(err, op)
	}
	m.ReadOnly = ro != 0
	m.AutoMount = auto != 0
	return m, nil
}

// ListMounts 列出全部挂载配置。
func (s *Store) ListMounts(ctx context.Context) ([]Mount, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, account_id, vfs_path, root_id, letter, profile, read_only, auto_mount, link_mode, volume_name, created_at
		FROM mount ORDER BY vfs_path ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []Mount
	for rows.Next() {
		var m Mount
		var ro, auto int
		if err := rows.Scan(
			&m.ID, &m.AccountID, &m.VFSPath, &m.RootID, &m.Letter,
			&m.Profile, &ro, &auto, &m.LinkMode, &m.VolumeName, &m.CreatedAt,
		); err != nil {
			return nil, err
		}
		m.ReadOnly = ro != 0
		m.AutoMount = auto != 0
		out = append(out, m)
	}
	return out, rows.Err()
}

// DeleteMount 删除指定挂载配置。
func (s *Store) DeleteMount(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM mount WHERE id = ?`, id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return mapNotFound(sqlErrNoRows, "delete_mount")
	}
	return nil
}
