// Package store 基于纯 Go modernc.org/sqlite 提供带幂等迁移的 SQLite 仓储层。
package store

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/lcq3327/rockpan/core/errs"
	_ "modernc.org/sqlite"
)

//go:embed migrations/*.sql
var migrationFS embed.FS

// Store 封装 SQLite 数据库连接与各领域仓储操作。
type Store struct {
	db *sql.DB
}

// Open 打开或创建指定路径的 SQLite 数据库（支持 ":memory:"），开启 WAL 与外键约束并自动执行幂等迁移。
func Open(ctx context.Context, dbPath string) (*Store, error) {
	if dbPath == "" {
		return nil, errors.New("store: 数据库文件路径不能为空")
	}
	if dbPath != ":memory:" && !strings.HasPrefix(dbPath, "file:") {
		if err := os.MkdirAll(filepath.Dir(dbPath), 0o700); err != nil {
			return nil, fmt.Errorf("store: 创建数据目录失败: %w", err)
		}
	}

	dsn := buildDSN(dbPath)
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("store: 打开 SQLite 失败: %w", err)
	}
	// 客户端单进程本地库固定单连接串行化事务，彻底消除并发写 SQLITE_BUSY，同时保证连接级 PRAGMA 恒定生效。
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)

	s := &Store{db: db}
	if err := s.initPragmas(ctx, dbPath); err != nil {
		_ = db.Close()
		return nil, err
	}
	if err := s.Migrate(ctx); err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

func buildDSN(dbPath string) string {
	if dbPath == ":memory:" {
		return "file::memory:?cache=shared"
	}
	return dbPath
}

func (s *Store) initPragmas(ctx context.Context, dbPath string) error {
	pragmas := []string{
		"PRAGMA foreign_keys = ON;",
		"PRAGMA journal_mode = WAL;",
		"PRAGMA synchronous = NORMAL;",
		"PRAGMA busy_timeout = 5000;",
		"PRAGMA temp_store = MEMORY;",
	}
	for _, p := range pragmas {
		if _, err := s.db.ExecContext(ctx, p); err != nil {
			return fmt.Errorf("store: 执行 %s 失败: %w", p, err)
		}
	}
	if runtime.GOOS == "android" && dbPath != ":memory:" && !strings.HasPrefix(dbPath, "file:") {
		tmpDir := filepath.Join(filepath.Dir(dbPath), "tmp")
		if err := setSQLiteTempStoreDir(ctx, s.db, tmpDir); err != nil {
			return err
		}
	}
	return nil
}

// setSQLiteTempStoreDir 配置 SQLite 进程级临时目录（覆盖 Android 沙盒下 /tmp 不可写导致的 6410 错误）。
func setSQLiteTempStoreDir(ctx context.Context, db *sql.DB, dir string) error {
	if dir != "" {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return fmt.Errorf("store: 创建 SQLite 临时目录失败: %w", err)
		}
	}
	escaped := strings.ReplaceAll(dir, "'", "''")
	if _, err := db.ExecContext(ctx, fmt.Sprintf("PRAGMA temp_store_directory = '%s';", escaped)); err != nil {
		return fmt.Errorf("store: 设置 temp_store_directory 失败: %w", err)
	}
	return nil
}

// Migrate 按版本号升序幂等应用 migrations/*.sql，已应用版本自动跳过。
func (s *Store) Migrate(ctx context.Context) error {
	const bootstrapTable = `CREATE TABLE IF NOT EXISTS schema_version (
		version INTEGER PRIMARY KEY,
		applied_at INTEGER NOT NULL
	);`
	if _, err := s.db.ExecContext(ctx, bootstrapTable); err != nil {
		return fmt.Errorf("store: 初始化 schema_version 表失败: %w", err)
	}

	entries, err := migrationFS.ReadDir("migrations")
	if err != nil {
		return fmt.Errorf("store: 读取内嵌迁移目录失败: %w", err)
	}

	type migItem struct {
		ver  int
		name string
	}
	var items []migItem
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".sql") {
			continue
		}
		prefix, _, ok := strings.Cut(e.Name(), "_")
		if !ok {
			continue
		}
		ver, convErr := strconv.Atoi(prefix)
		if convErr != nil {
			return fmt.Errorf("store: 非法迁移文件名前缀 %s: %w", e.Name(), convErr)
		}
		items = append(items, migItem{ver: ver, name: e.Name()})
	}
	sort.Slice(items, func(i, j int) bool { return items[i].ver < items[j].ver })

	for _, it := range items {
		var exists int
		err := s.db.QueryRowContext(ctx, `SELECT 1 FROM schema_version WHERE version = ?`, it.ver).Scan(&exists)
		if err == nil {
			continue
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("store: 查询迁移版本 %d 失败: %w", it.ver, err)
		}

		sqlBytes, err := migrationFS.ReadFile("migrations/" + it.name)
		if err != nil {
			return err
		}
		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, string(sqlBytes)); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("store: 执行迁移 %s 失败: %w", it.name, err)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO schema_version(version, applied_at) VALUES(?, ?)`, it.ver, time.Now().Unix()); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("store: 记录迁移版本 %d 失败: %w", it.ver, err)
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}

// Close 关闭底层数据库连接。
func (s *Store) Close() error {
	if s == nil || s.db == nil {
		return nil
	}
	return s.db.Close()
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func mapNotFound(err error, op string) error {
	if errors.Is(err, sql.ErrNoRows) {
		return errs.Wrap(errs.ErrNotFound, "store", op, err)
	}
	return err
}
