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
		INSERT INTO file_index_fts(account_id, vfs_path, name, ext, size, mtime, is_dir)
		VALUES (?, ?, ?, ?, ?, ?, ?);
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
		if _, err := insStmt.ExecContext(ctx, entry.AccountID, entry.VFSPath, entry.Name, entry.Ext, entry.Size, entry.MTime, boolToInt(entry.IsDir)); err != nil {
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
			INSERT INTO file_index_fts(account_id, vfs_path, name, ext, size, mtime, is_dir)
			VALUES (?, ?, ?, ?, ?, ?, ?);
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
			if _, err := insStmt.ExecContext(ctx, entry.AccountID, entry.VFSPath, entry.Name, entry.Ext, entry.Size, entry.MTime, boolToInt(entry.IsDir)); err != nil {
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

// CountFileIndexGroupedByAccount 按账号聚合统计 file_index_fts 当前索引条目数。
func (s *Store) CountFileIndexGroupedByAccount(ctx context.Context) (map[string]int64, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT account_id, COUNT(*) FROM file_index_fts GROUP BY account_id;`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string]int64)
	for rows.Next() {
		var acc string
		var cnt int64
		if err := rows.Scan(&acc, &cnt); err != nil {
			return nil, err
		}
		out[acc] = cnt
	}
	return out, rows.Err()
}

// ReplaceFileIndexDirChildren 仅原子替换指定目录前缀的直接子项，完整保留更深层级子目录的既有索引。
func (s *Store) ReplaceFileIndexDirChildren(ctx context.Context, accountID, dirPrefix string, entries []FileIndexEntry) error {
	cleanPrefix := normalizeIndexVFSPath(dirPrefix)
	if cleanPrefix == "" {
		cleanPrefix = "/"
	}
	accountID = strings.TrimSpace(accountID)

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	var childPat, nestedPat string
	if cleanPrefix == "/" {
		childPat = "/%"
		nestedPat = "/%/%"
	} else {
		esc := escapeLikePattern(cleanPrefix)
		childPat = esc + "/%"
		nestedPat = esc + "/%/%"
	}

	var delConds []string
	var delArgs []any
	if accountID != "" {
		delConds = append(delConds, `account_id = ?`)
		delArgs = append(delArgs, accountID)
	}
	delConds = append(delConds, `vfs_path LIKE ? ESCAPE '\'`, `vfs_path NOT LIKE ? ESCAPE '\'`)
	delArgs = append(delArgs, childPat, nestedPat)

	if _, err := tx.ExecContext(ctx, `DELETE FROM file_index_fts WHERE `+strings.Join(delConds, ` AND `)+`;`, delArgs...); err != nil {
		return err
	}

	if len(entries) > 0 {
		insStmt, err := tx.PrepareContext(ctx, `
			INSERT INTO file_index_fts(account_id, vfs_path, name, ext, size, mtime, is_dir)
			VALUES (?, ?, ?, ?, ?, ?, ?);
		`)
		if err != nil {
			return err
		}
		defer insStmt.Close()

		seen := make(map[string]struct{}, len(entries))
		for _, raw := range entries {
			entry := normalizeFileIndexEntry(raw)
			if entry.VFSPath == "" || entry.Name == "" || entry.VFSPath == cleanPrefix {
				continue
			}
			if path.Dir(entry.VFSPath) != cleanPrefix {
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
			if _, err := insStmt.ExecContext(ctx, entry.AccountID, entry.VFSPath, entry.Name, entry.Ext, entry.Size, entry.MTime, boolToInt(entry.IsDir)); err != nil {
				return err
			}
		}
	}

	return tx.Commit()
}

var categoryExtGroups = map[string][]string{
	"video":   {"mp4", "mkv", "avi", "mov", "wmv", "flv", "webm", "ts", "m2ts", "rmvb", "m4v"},
	"audio":   {"mp3", "flac", "wav", "aac", "ogg", "m4a", "ape", "opus", "wma"},
	"image":   {"jpg", "jpeg", "png", "gif", "webp", "bmp", "svg", "heic", "avif", "tiff"},
	"doc":     {"pdf", "doc", "docx", "xls", "xlsx", "ppt", "pptx", "txt", "md", "csv", "json", "yaml", "yml", "epub"},
	"archive": {"zip", "rar", "7z", "tar", "gz", "bz2", "xz", "zst", "iso"},
}

func appendCategoryCondition(conds *[]string, args *[]any, rawCat string) {
	cat := strings.ToLower(strings.TrimSpace(rawCat))
	switch cat {
	case "":
		return
	case "folder", "dir":
		*conds = append(*conds, `((COALESCE(is_dir, 0) = 1) OR (is_dir IS NULL AND ext = '' AND size = 0))`)
	case "other":
		var placeholders []string
		for _, group := range []string{"video", "audio", "image", "doc", "archive"} {
			for _, ext := range categoryExtGroups[group] {
				placeholders = append(placeholders, `?`)
				*args = append(*args, ext)
			}
		}
		*conds = append(*conds, `NOT ((COALESCE(is_dir, 0) = 1) OR (is_dir IS NULL AND ext = '' AND size = 0)) AND ext NOT IN (`+strings.Join(placeholders, `,`)+`)`)
	default:
		exts, ok := categoryExtGroups[cat]
		if !ok || len(exts) == 0 {
			return
		}
		placeholders := make([]string, len(exts))
		for i, ext := range exts {
			placeholders[i] = `?`
			*args = append(*args, ext)
		}
		*conds = append(*conds, `COALESCE(is_dir, 0) = 0 AND ext IN (`+strings.Join(placeholders, `,`)+`)`)
	}
}

// SearchFileIndex 使用 FTS5 trigram（>=3 字符分词）或 LIKE 回退结合类型/体积/时间过滤条件检索本地明文索引。
func (s *Store) SearchFileIndex(ctx context.Context, q FileIndexQuery) ([]FileIndexEntry, error) {
	tokens := splitSearchTokens(q.Keyword)
	if len(tokens) == 0 && !q.HasFilters() {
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

	if len(tokens) > 0 {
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
	}

	if q.MinSize > 0 {
		conds = append(conds, `size >= ?`)
		args = append(args, q.MinSize)
	}
	if q.MaxSize > 0 {
		conds = append(conds, `size <= ?`)
		args = append(args, q.MaxSize)
	}
	if q.ModifiedAfter > 0 {
		conds = append(conds, `mtime >= ?`)
		args = append(args, q.ModifiedAfter)
	}
	if q.ModifiedBefore > 0 {
		conds = append(conds, `mtime <= ?`)
		args = append(args, q.ModifiedBefore)
	}
	appendCategoryCondition(&conds, &args, q.Category)

	whereSQL := ""
	if len(conds) > 0 {
		whereSQL = ` WHERE ` + strings.Join(conds, ` AND `)
	}

	orderSQL := ` ORDER BY mtime DESC, vfs_path ASC`
	switch strings.ToLower(strings.TrimSpace(q.SortBy)) {
	case "size":
		orderSQL = ` ORDER BY size DESC, mtime DESC, vfs_path ASC`
	case "name":
		orderSQL = ` ORDER BY LOWER(name) ASC, vfs_path ASC`
	}

	query := `SELECT account_id, vfs_path, name, ext, size, mtime, COALESCE(is_dir, CASE WHEN size = 0 AND ext = '' THEN 1 ELSE 0 END) FROM file_index_fts` +
		whereSQL + orderSQL + ` LIMIT ?;`
	args = append(args, limit)

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []FileIndexEntry
	for rows.Next() {
		var item FileIndexEntry
		var isDirInt int
		if err := rows.Scan(&item.AccountID, &item.VFSPath, &item.Name, &item.Ext, &item.Size, &item.MTime, &isDirInt); err != nil {
			return nil, err
		}
		item.IsDir = isDirInt != 0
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
	size := raw.Size
	ext := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(raw.Ext)), ".")
	if raw.IsDir {
		ext = ""
		size = 0
	} else if ext == "" && name != "" {
		ext = strings.TrimPrefix(strings.ToLower(filepath.Ext(name)), ".")
	}
	return FileIndexEntry{
		AccountID: strings.TrimSpace(raw.AccountID),
		VFSPath:   cleanPath,
		Name:      name,
		Ext:       ext,
		Size:      size,
		MTime:     raw.MTime,
		IsDir:     raw.IsDir,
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
