-- 006_v23_cloud_backup.sql: Schema v6 扩展 backup_job 支持云盘 → 云盘单向增量同步与多盘冗余备份

ALTER TABLE backup_job ADD COLUMN source_kind       TEXT NOT NULL DEFAULT 'local';
ALTER TABLE backup_job ADD COLUMN source_account_id TEXT NOT NULL DEFAULT '';
ALTER TABLE backup_job ADD COLUMN source_vfs_dir    TEXT NOT NULL DEFAULT '';
