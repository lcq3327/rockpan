package store

import (
	"context"
	"path"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

const defaultFileIndexLimit = 200
const maxFileIndexLimit = 1000

// UpsertFileIndexEntries 以事务方式幂等写入或更新 file_index_fts 全文索引条目。
func (s *Store) UpsertFileIndexEntries(ctx context.Context, entries []FileIndexEntry) error {
	if len(entries) == 0 {
		return nil
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	delStmt, err := tx.PrepareContext(ctx, `DELETE FROM file_index_fts WHERE account_id = ? AND vfs_path = ?;`)
	if err != nil {
		return err
	}
	defer delStmt.Close()

	insStmt, err := tx.PrepareContext(ctx, `
		INSERT INTO file_index_fts(account_id, vfs_path, name, ext, size, mtime)
		VALUES (?, ?, ?, ?, ?, ?);
	`)
	if err != nil {
		return err
	}
	defer insStmt.Close()

	for _, raw := range entries {
		entry := normalizeFileIndexEntry(raw)
		if entry.VFSPath == "" || entry.Name == "" {
			continue
		}
		if _, err := delStmt.ExecContext(ctx, entry.AccountID, entry.VFSPath); err != nil {
			return err
		}
		if _, err := insStmt.ExecContext(ctx, entry.AccountID, entry.VFSPath, entry.Name, entry.Ext, entry.Size, entry.MTime); err != nil {
			return err
		}
	}

	return tx.Commit()
}

// ReplaceFileIndexPrefix 在单事务内替换指定账号与 VFS 路径前缀下的全部索引条目。
func (s *Store) ReplaceFileIndexPrefix(ctx context.Context, accountID, prefix string, entries []FileIndexEntry) error {
	cleanPrefix := normalizeIndexVFSPath(prefix)
	accountID = strings.TrimSpace(accountID)

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	delQuery, delArgs := buildPrefixDeleteSQL(accountID, cleanPrefix)
	if _, err := tx.ExecContext(ctx, delQuery, delArgs...); err != nil {
		return err
	}

	if len(entries) > 0 {
		insStmt, err := tx.PrepareContext(ctx, `
			INSERT INTO file_index_fts(account_id, vfs_path, name, ext, size, mtime)
			VALUES (?, ?, ?, ?, ?, ?);
		`)
		if err != nil {
			return err
		}
		defer insStmt.Close()

		seen := make(map[string]struct{}, len(entries))
		for _, raw := range entries {
			entry := normalizeFileIndexEntry(raw)
			if entry.VFSPath == "" || entry.Name == "" {
				continue
			}
			if accountID != "" && entry.AccountID == "" {
				entry.AccountID = accountID
			}
			key := entry.AccountID + "\x00" + entry.VFSPath
			if _, ok := seen[key]; ok {
				continue
			}
			seen[key] = struct{}{}
			if _, err := insStmt.ExecContext(ctx, entry.AccountID, entry.VFSPath, entry.Name, entry.Ext, entry.Size, entry.MTime); err != nil {
				return err
			}
		}
	}

	return tx.Commit()
}

// DeleteAccountFileIndex 清除指定账号下的全部全文索引条目，返回删除行数。
func (s *Store) DeleteAccountFileIndex(ctx context.Context, accountID string) (int64, error) {
	accountID = strings.TrimSpace(accountID)
	if accountID == "" {
		return 0, nil
	}
	res, err := s.db.ExecContext(ctx, `DELETE FROM file_index_fts WHERE account_id = ?;`, accountID)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// DeleteFileIndexByPrefix 清除指定 VFS 路径前缀（含精确自身与子孙路径）的所有全文索引条目。
func (s *Store) DeleteFileIndexByPrefix(ctx context.Context, prefix string) (int64, error) {
	cleanPrefix := normalizeIndexVFSPath(prefix)
	if cleanPrefix == "" {
		return 0, nil
	}
	query, args := buildPrefixDeleteSQL("", cleanPrefix)
	res, err := s.db.ExecContext(ctx, query, args...)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// CountFileIndexByAccount 统计指定账号当前索引的文件总数；accountID 为空时统计全表。
func (s *Store) CountFileIndexByAccount(ctx context.Context, accountID string) (int64, error) {
	var count int64
	if strings.TrimSpace(accountID) == "" {
		if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM file_index_fts;`).Scan(&count); err != nil {
			return 0, err
		}
		return count, nil
	}
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM file_index_fts WHERE account_id = ?;`, strings.TrimSpace(accountID)).Scan(&count); err != nil {
		return 0, err
	}
	return count, nil
}

// SearchFileIndex 使用 FTS5 trigram（>=3 字符分词）或大小写不敏感 LIKE 回退（1~2 字符短词）检索本地明文索引。
func (s *Store) SearchFileIndex(ctx context.Context, q FileIndexQuery) ([]FileIndexEntry, error) {
	tokens := splitSearchTokens(q.Keyword)
	if len(tokens) == 0 {
		return nil, nil
	}

	limit := q.Limit
	if limit <= 0 {
		limit = defaultFileIndexLimit
	} else if limit > maxFileIndexLimit {
		limit = maxFileIndexLimit
	}

	var conds []string
	var args []any

	if acc := strings.TrimSpace(q.AccountID); acc != "" {
		conds = append(conds, `account_id = ?`)
		args = append(args, acc)
	}
	if prefix := normalizeIndexVFSPath(q.Prefix); prefix != "" && prefix != "/" {
		conds = append(conds, `(vfs_path = ? OR vfs_path LIKE ? ESCAPE '\')`)
		args = append(args, prefix, escapeLikePattern(prefix)+`/%`)
	}

	if allTokensAtLeast3Runes(tokens) {
		ftsExpr := buildFTS5MatchExpr(tokens)
		conds = append(conds, `file_index_fts MATCH ?`)
		args = append(args, ftsExpr)
	} else {
		for _, tok := range tokens {
			pat := `%` + escapeLikePattern(strings.ToLower(tok)) + `%`
			conds = append(conds, `(LOWER(name) LIKE ? ESCAPE '\' OR LOWER(vfs_path) LIKE ? ESCAPE '\')`)
			args = append(args, pat, pat)
		}
	}

	query := `SELECT account_id, vfs_path, name, ext, size, mtime FROM file_index_fts WHERE ` +
		strings.Join(conds, ` AND `) + ` ORDER BY mtime DESC, vfs_path ASC LIMIT ?;`
	args = append(args, limit)

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []FileIndexEntry
	for rows.Next() {
		var item FileIndexEntry
		if err := rows.Scan(&item.AccountID, &item.VFSPath, &item.Name, &item.Ext, &item.Size, &item.MTime); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func normalizeFileIndexEntry(raw FileIndexEntry) FileIndexEntry {
	cleanPath := normalizeIndexVFSPath(raw.VFSPath)
	name := strings.TrimSpace(raw.Name)
	if name == "" && cleanPath != "" {
		name = path.Base(cleanPath)
	}
	ext := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(raw.Ext)), ".")
	if ext == "" && name != "" {
		ext = strings.TrimPrefix(strings.ToLower(filepath.Ext(name)), ".")
	}
	return FileIndexEntry{
		AccountID: strings.TrimSpace(raw.AccountID),
		VFSPath:   cleanPath,
		Name:      name,
		Ext:       ext,
		Size:      raw.Size,
		MTime:     raw.MTime,
	}
}

func normalizeIndexVFSPath(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	if !strings.HasPrefix(trimmed, "/") {
		trimmed = "/" + trimmed
	}
	return path.Clean(trimmed)
}

func buildPrefixDeleteSQL(accountID, cleanPrefix string) (string, []any) {
	var conds []string
	var args []any
	if accountID != "" {
		conds = append(conds, `account_id = ?`)
		args = append(args, accountID)
	}
	if cleanPrefix == "" || cleanPrefix == "/" {
		conds = append(conds, `vfs_path LIKE '/%'`)
	} else {
		conds = append(conds, `(vfs_path = ? OR vfs_path LIKE ? ESCAPE '\')`)
		args = append(args, cleanPrefix, escapeLikePattern(cleanPrefix)+`/%`)
	}
	return `DELETE FROM file_index_fts WHERE ` + strings.Join(conds, ` AND `) + `;`, args
}

func splitSearchTokens(keyword string) []string {
	fields := strings.Fields(strings.TrimSpace(keyword))
	if len(fields) == 0 {
		return nil
	}
	out := make([]string, 0, len(fields))
	for _, f := range fields {
		if f != "" {
			out = append(out, f)
		}
	}
	return out
}

func allTokensAtLeast3Runes(tokens []string) bool {
	if len(tokens) == 0 {
		return false
	}
	for _, tok := range tokens {
		if utf8.RuneCountInString(tok) < 3 {
			return false
		}
	}
	return true
}

func buildFTS5MatchExpr(tokens []string) string {
	quoted := make([]string, 0, len(tokens))
	for _, tok := range tokens {
		escaped := strings.ReplaceAll(tok, `"`, `""`)
		quoted = append(quoted, `"`+escaped+`"`)
	}
	return strings.Join(quoted, ` `)
}

func escapeLikePattern(s string) string {
	replacer := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return replacer.Replace(s)
}
