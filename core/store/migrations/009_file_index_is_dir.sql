-- 009_file_index_is_dir.sql: Schema v9 为 file_index_fts 补齐显式 is_dir 列，消除带点号目录与 0 字节无后缀文件的双向误判。

CREATE VIRTUAL TABLE IF NOT EXISTS file_index_fts_v9 USING fts5(
    account_id UNINDEXED,
    vfs_path,
    name,
    ext UNINDEXED,
    size UNINDEXED,
    mtime UNINDEXED,
    is_dir UNINDEXED,
    tokenize = 'trigram'
);

INSERT INTO file_index_fts_v9(account_id, vfs_path, name, ext, size, mtime, is_dir)
SELECT account_id, vfs_path, name, ext, size, mtime,
       CASE WHEN size = 0 AND ext = '' THEN 1 ELSE 0 END
FROM file_index_fts;

DROP TABLE file_index_fts;

ALTER TABLE file_index_fts_v9 RENAME TO file_index_fts;
