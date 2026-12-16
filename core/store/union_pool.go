package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	stdpath "path"
	"strings"
	"time"
)

// NormalizeUnionRootPath 校验并规范化合并池成员的盘内作用域根路径，禁止包含越界段 (..)。
func NormalizeUnionRootPath(raw string) (string, error) {
	s := strings.ReplaceAll(strings.TrimSpace(raw), "\\", "/")
	if strings.ContainsRune(s, 0) {
		return "", errors.New("store: 合并池成员 root_path 包含非法空字符")
	}
	for _, seg := range strings.Split(s, "/") {
		if seg == ".." {
			return "", errors.New("store: 合并池成员 root_path 禁止包含越界段 (..)")
		}
	}
	if s == "" || s == "/" || s == "." {
		return "/", nil
	}
	clean := stdpath.Clean("/" + strings.TrimPrefix(s, "/"))
	if clean == "." || clean == "" {
		return "/", nil
	}
	return clean, nil
}

// ParseUnionMembers 解析并校验 members_json，返回规范化后的成员列表。
func ParseUnionMembers(rawJSON string) ([]UnionMember, error) {
	trimmed := strings.TrimSpace(rawJSON)
	if trimmed == "" {
		return nil, errors.New("store: 合并池 members_json 不能为空")
	}
	var members []UnionMember
	if err := json.Unmarshal([]byte(trimmed), &members); err != nil {
		return nil, fmt.Errorf("store: 解析合并池 members_json 失败: %w", err)
	}
	return normalizeAndValidateUnionMembers(members)
}

// MarshalUnionMembers 校验并序列化合并池成员列表为规范化 JSON 字符串。
func MarshalUnionMembers(members []UnionMember) (string, error) {
	cleaned, err := normalizeAndValidateUnionMembers(members)
	if err != nil {
		return "", err
	}
	raw, err := json.Marshal(cleaned)
	if err != nil {
		return "", fmt.Errorf("store: 序列化合并池成员失败: %w", err)
	}
	return string(raw), nil
}

func normalizeAndValidateUnionMembers(members []UnionMember) ([]UnionMember, error) {
	if len(members) == 0 {
		return nil, errors.New("store: 合并池至少需要包含 1 个成员网盘")
	}
	seen := make(map[string]bool, len(members))
	cleaned := make([]UnionMember, 0, len(members))
	for _, m := range members {
		accID := strings.TrimSpace(m.AccountID)
		if accID == "" {
			return nil, errors.New("store: 合并池成员 account_id 不能为空")
		}
		if strings.ContainsRune(accID, 0) || strings.ContainsAny(accID, `/\`) {
			return nil, fmt.Errorf("store: 合并池成员 account_id 非法: %q", m.AccountID)
		}
		rootPath, err := NormalizeUnionRootPath(m.RootPath)
		if err != nil {
			return nil, err
		}
		dupKey := accID + "\x00" + rootPath
		if seen[dupKey] {
			return nil, fmt.Errorf("store: 合并池存在重复成员 (%s, %s)", accID, rootPath)
		}
		seen[dupKey] = true
		cleaned = append(cleaned, UnionMember{
			AccountID: accID,
			RootPath:  rootPath,
			Priority:  m.Priority,
			ReadOnly:  m.ReadOnly,
		})
	}
	return cleaned, nil
}

func validateUnionWritePolicy(raw string) (string, error) {
	p := strings.ToLower(strings.TrimSpace(raw))
	if p == "" {
		return UnionWriteMostFree, nil
	}
	switch p {
	case UnionWriteMostFree, UnionWriteFirstFit, UnionWriteRoundRobin:
		return p, nil
	default:
		return "", fmt.Errorf("store: 不支持的合并池写入策略 %q", raw)
	}
}

func validateUnionReadPolicy(raw string) (string, error) {
	p := strings.ToLower(strings.TrimSpace(raw))
	if p == "" {
		return UnionReadAllMerge, nil
	}
	switch p {
	case UnionReadAllMerge, UnionReadFirstFound:
		return p, nil
	default:
		return "", fmt.Errorf("store: 不支持的合并池读取策略 %q", raw)
	}
}

func normalizeUnionPoolForWrite(pool UnionPool) (UnionPool, error) {
	pool.Name = strings.TrimSpace(pool.Name)
	if pool.Name == "" {
		return UnionPool{}, errors.New("store: 合并池名称不能为空")
	}
	wp, err := validateUnionWritePolicy(pool.WritePolicy)
	if err != nil {
		return UnionPool{}, err
	}
	pool.WritePolicy = wp

	rp, err := validateUnionReadPolicy(pool.ReadPolicy)
	if err != nil {
		return UnionPool{}, err
	}
	pool.ReadPolicy = rp

	members, err := ParseUnionMembers(pool.MembersJSON)
	if err != nil {
		return UnionPool{}, err
	}
	canonicalJSON, err := MarshalUnionMembers(members)
	if err != nil {
		return UnionPool{}, err
	}
	pool.MembersJSON = canonicalJSON
	return pool, nil
}

func generateUnionPoolID() (string, error) {
	var buf [8]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", err
	}
	return "union-" + hex.EncodeToString(buf[:]), nil
}

// ListUnionPools 按创建时间升序列出全部多盘合并池配置。
func (s *Store) ListUnionPools(ctx context.Context) ([]UnionPool, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, name, members_json, write_policy, read_policy, enabled, created_at, updated_at
		FROM union_pool
		ORDER BY created_at ASC, id ASC;
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]UnionPool, 0)
	for rows.Next() {
		var p UnionPool
		var enInt int
		if err := rows.Scan(
			&p.ID, &p.Name, &p.MembersJSON, &p.WritePolicy, &p.ReadPolicy, &enInt, &p.CreatedAt, &p.UpdatedAt,
		); err != nil {
			return nil, err
		}
		p.Enabled = enInt != 0
		out = append(out, p)
	}
	return out, rows.Err()
}

// GetUnionPool 按 ID 查询单个合并池配置；不存在时返回 errs.ErrNotFound。
func (s *Store) GetUnionPool(ctx context.Context, id string) (UnionPool, error) {
	cleanID := strings.TrimSpace(id)
	if cleanID == "" {
		return UnionPool{}, mapNotFound(sql.ErrNoRows, "get_union_pool")
	}
	var p UnionPool
	var enInt int
	err := s.db.QueryRowContext(ctx, `
		SELECT id, name, members_json, write_policy, read_policy, enabled, created_at, updated_at
		FROM union_pool WHERE id = ?;
	`, cleanID).Scan(
		&p.ID, &p.Name, &p.MembersJSON, &p.WritePolicy, &p.ReadPolicy, &enInt, &p.CreatedAt, &p.UpdatedAt,
	)
	if err != nil {
		return UnionPool{}, mapNotFound(err, "get_union_pool")
	}
	p.Enabled = enInt != 0
	return p, nil
}

// CreateUnionPool 校验并创建新的多盘合并池配置。
func (s *Store) CreateUnionPool(ctx context.Context, pool UnionPool) (UnionPool, error) {
	cleanID := strings.TrimSpace(pool.ID)
	if cleanID == "" {
		var err error
		cleanID, err = generateUnionPoolID()
		if err != nil {
			return UnionPool{}, err
		}
	} else if cleanID == "." || cleanID == ".." || strings.ContainsAny(cleanID, `/\`) {
		return UnionPool{}, errors.New("store: 合并池 ID 格式非法")
	}
	pool.ID = cleanID

	norm, err := normalizeUnionPoolForWrite(pool)
	if err != nil {
		return UnionPool{}, err
	}

	now := time.Now().Unix()
	if norm.CreatedAt <= 0 {
		norm.CreatedAt = now
	}
	norm.UpdatedAt = now

	_, err = s.db.ExecContext(ctx, `
		INSERT INTO union_pool(
			id, name, members_json, write_policy, read_policy, enabled, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?);
	`, norm.ID, norm.Name, norm.MembersJSON, norm.WritePolicy, norm.ReadPolicy, boolToInt(norm.Enabled), norm.CreatedAt, norm.UpdatedAt)
	if err != nil {
		return UnionPool{}, err
	}
	return norm, nil
}

// UpdateUnionPool 校验并更新既有合并池配置；目标不存在时返回 errs.ErrNotFound。
func (s *Store) UpdateUnionPool(ctx context.Context, pool UnionPool) (UnionPool, error) {
	cleanID := strings.TrimSpace(pool.ID)
	if cleanID == "" {
		return UnionPool{}, errors.New("store: 更新合并池时 id 不能为空")
	}
	pool.ID = cleanID

	norm, err := normalizeUnionPoolForWrite(pool)
	if err != nil {
		return UnionPool{}, err
	}
	now := time.Now().Unix()

	res, err := s.db.ExecContext(ctx, `
		UPDATE union_pool
		SET name = ?, members_json = ?, write_policy = ?, read_policy = ?, enabled = ?, updated_at = ?
		WHERE id = ?;
	`, norm.Name, norm.MembersJSON, norm.WritePolicy, norm.ReadPolicy, boolToInt(norm.Enabled), now, norm.ID)
	if err != nil {
		return UnionPool{}, err
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return UnionPool{}, err
	}
	if affected == 0 {
		return UnionPool{}, mapNotFound(sql.ErrNoRows, "update_union_pool")
	}
	return s.GetUnionPool(ctx, norm.ID)
}

// DeleteUnionPool 删除指定合并池配置；目标不存在时返回 errs.ErrNotFound。
func (s *Store) DeleteUnionPool(ctx context.Context, id string) error {
	cleanID := strings.TrimSpace(id)
	if cleanID == "" {
		return mapNotFound(sql.ErrNoRows, "delete_union_pool")
	}
	res, err := s.db.ExecContext(ctx, `DELETE FROM union_pool WHERE id = ?;`, cleanID)
	if err != nil {
		return err
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		return mapNotFound(sql.ErrNoRows, "delete_union_pool")
	}
	return nil
}
