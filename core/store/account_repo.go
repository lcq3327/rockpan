package store

import (
	"context"
	"fmt"
	"time"
)

// VaultMeta 对应 vault_meta 单例表中的加密 DEK 信封。
type VaultMeta struct {
	HasMasterPwd bool
	WrappedDEK   []byte
	Nonce        []byte
	Salt         []byte
	UpdatedAt    int64
}

// Account 表示网盘账号元数据（不含任何敏感凭据）。
type Account struct {
	ID            string
	Driver        string
	Label         string
	QuotaTotal    int64
	QuotaUsed     int64
	Proxy         string
	UseOnlineAPI  bool
	ExtraJSON     string
	PrimaryDriver string
	BackupDriver  string
	Status        string
	CreatedAt     int64
	UpdatedAt     int64
}

// Credential 仅保存经 core/vault AES-256-GCM(AAD=account_id) 密封后的密文块。
type Credential struct {
	AccountID string
	Cipher    []byte
	Nonce     []byte
	UpdatedAt int64
}

// SaveVaultMeta 写入或覆盖单例 DEK 信封。
func (s *Store) SaveVaultMeta(ctx context.Context, vm VaultMeta) error {
	now := time.Now().Unix()
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO vault_meta(id, has_master_pwd, wrapped_dek, nonce, salt, updated_at)
		VALUES(1, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			has_master_pwd = excluded.has_master_pwd,
			wrapped_dek    = excluded.wrapped_dek,
			nonce          = excluded.nonce,
			salt           = excluded.salt,
			updated_at     = excluded.updated_at
	`, boolToInt(vm.HasMasterPwd), vm.WrappedDEK, vm.Nonce, vm.Salt, now)
	return err
}

// GetVaultMeta 读取已初始化的 DEK 信封；未初始化时返回 errs.ErrNotFound。
func (s *Store) GetVaultMeta(ctx context.Context) (VaultMeta, error) {
	var vm VaultMeta
	var hasPwd int
	err := s.db.QueryRowContext(ctx, `
		SELECT has_master_pwd, wrapped_dek, nonce, salt, updated_at
		FROM vault_meta WHERE id = 1
	`).Scan(&hasPwd, &vm.WrappedDEK, &vm.Nonce, &vm.Salt, &vm.UpdatedAt)
	if err != nil {
		return VaultMeta{}, mapNotFound(err, "get_vault_meta")
	}
	vm.HasMasterPwd = hasPwd != 0
	return vm, nil
}

// SaveAccountWithCredential 在单个事务内原子写入账号元数据与加密凭据块。
func (s *Store) SaveAccountWithCredential(ctx context.Context, acc Account, cred Credential) error {
	if acc.ID == "" {
		return fmt.Errorf("store: account.id 不能为空")
	}
	if len(cred.Cipher) == 0 || len(cred.Nonce) == 0 {
		return fmt.Errorf("store: credential 密文与 nonce 不能为空")
	}
	now := time.Now().Unix()
	if acc.CreatedAt == 0 {
		acc.CreatedAt = now
	}
	acc.UpdatedAt = now
	if acc.Status == "" {
		acc.Status = "ok"
	}
	if acc.PrimaryDriver == "" {
		acc.PrimaryDriver = acc.Driver
	}
	if acc.ExtraJSON == "" {
		acc.ExtraJSON = "{}"
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `
		INSERT INTO account(
			id, driver, label, quota_total, quota_used, proxy, use_online_api,
			extra_json, primary_driver, backup_driver, status, created_at, updated_at
		) VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			driver         = excluded.driver,
			label          = excluded.label,
			quota_total    = excluded.quota_total,
			quota_used     = excluded.quota_used,
			proxy          = excluded.proxy,
			use_online_api = excluded.use_online_api,
			extra_json     = excluded.extra_json,
			primary_driver = excluded.primary_driver,
			backup_driver  = excluded.backup_driver,
			status         = excluded.status,
			updated_at     = excluded.updated_at
	`, acc.ID, acc.Driver, acc.Label, acc.QuotaTotal, acc.QuotaUsed, acc.Proxy,
		boolToInt(acc.UseOnlineAPI), acc.ExtraJSON, acc.PrimaryDriver, acc.BackupDriver,
		acc.Status, acc.CreatedAt, acc.UpdatedAt)
	if err != nil {
		_ = tx.Rollback()
		return err
	}

	_, err = tx.ExecContext(ctx, `
		INSERT INTO credential(account_id, cipher, nonce, updated_at)
		VALUES(?, ?, ?, ?)
		ON CONFLICT(account_id) DO UPDATE SET
			cipher     = excluded.cipher,
			nonce      = excluded.nonce,
			updated_at = excluded.updated_at
	`, acc.ID, cred.Cipher, cred.Nonce, now)
	if err != nil {
		_ = tx.Rollback()
		return err
	}
	return tx.Commit()
}

// UpdateCredential 供驱动旋转刷新 token 时原子覆盖密文与 nonce。
func (s *Store) UpdateCredential(ctx context.Context, accountID string, cipherBlob, nonce []byte) error {
	now := time.Now().Unix()
	res, err := s.db.ExecContext(ctx, `
		UPDATE credential SET cipher = ?, nonce = ?, updated_at = ? WHERE account_id = ?
	`, cipherBlob, nonce, now, accountID)
	if err != nil {
		return err
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		return mapNotFound(fmt.Errorf("account %s: %w", accountID, errNoRowSentinel()), "update_credential")
	}
	return nil
}

func errNoRowSentinel() error { return sqlErrNoRows }

// GetAccount 查询单个账号元数据。
func (s *Store) GetAccount(ctx context.Context, id string) (Account, error) {
	var a Account
	var useOnline int
	err := s.db.QueryRowContext(ctx, `
		SELECT id, driver, label, quota_total, quota_used, proxy, use_online_api,
		       extra_json, primary_driver, backup_driver, status, created_at, updated_at
		FROM account WHERE id = ?
	`, id).Scan(
		&a.ID, &a.Driver, &a.Label, &a.QuotaTotal, &a.QuotaUsed, &a.Proxy, &useOnline,
		&a.ExtraJSON, &a.PrimaryDriver, &a.BackupDriver, &a.Status, &a.CreatedAt, &a.UpdatedAt,
	)
	if err != nil {
		return Account{}, mapNotFound(err, "get_account")
	}
	a.UseOnlineAPI = useOnline != 0
	return a, nil
}

// GetCredential 查询指定账号的凭据密文。
func (s *Store) GetCredential(ctx context.Context, accountID string) (Credential, error) {
	var c Credential
	err := s.db.QueryRowContext(ctx, `
		SELECT account_id, cipher, nonce, updated_at FROM credential WHERE account_id = ?
	`, accountID).Scan(&c.AccountID, &c.Cipher, &c.Nonce, &c.UpdatedAt)
	if err != nil {
		return Credential{}, mapNotFound(err, "get_credential")
	}
	return c, nil
}

// ListAccounts 按创建时间升序列出全部账号。
func (s *Store) ListAccounts(ctx context.Context) ([]Account, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, driver, label, quota_total, quota_used, proxy, use_online_api,
		       extra_json, primary_driver, backup_driver, status, created_at, updated_at
		FROM account ORDER BY created_at ASC, id ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []Account
	for rows.Next() {
		var a Account
		var useOnline int
		if err := rows.Scan(
			&a.ID, &a.Driver, &a.Label, &a.QuotaTotal, &a.QuotaUsed, &a.Proxy, &useOnline,
			&a.ExtraJSON, &a.PrimaryDriver, &a.BackupDriver, &a.Status, &a.CreatedAt, &a.UpdatedAt,
		); err != nil {
			return nil, err
		}
		a.UseOnlineAPI = useOnline != 0
		out = append(out, a)
	}
	return out, rows.Err()
}

// UpdateAccountStatus 更新账号运行状态（ok / degraded / need_relogin / disabled）。
func (s *Store) UpdateAccountStatus(ctx context.Context, id, status string) error {
	res, err := s.db.ExecContext(ctx, `
		UPDATE account SET status = ?, updated_at = ? WHERE id = ?
	`, status, time.Now().Unix(), id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return mapNotFound(sqlErrNoRows, "update_account_status")
	}
	return nil
}

// DeleteAccount 删除账号，并通过数据库 ON DELETE CASCADE 同步移除其 credential、mount 与 probe_log。
func (s *Store) DeleteAccount(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM account WHERE id = ?`, id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return mapNotFound(sqlErrNoRows, "delete_account")
	}
	return nil
}
