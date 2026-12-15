-- 003_backup_batch_index.sql: Schema v3 备份 2.0 增量状态、批量操作审计日志与跨盘搜索明文全文索引（V2.1 / D-020）

-- 1. backup_job 扩展定时、删除策略、忽略规则、Hash 校验与仅 Wi-Fi 控制
ALTER TABLE backup_job ADD COLUMN schedule_cron TEXT    NOT NULL DEFAULT '';
ALTER TABLE backup_job ADD COLUMN delete_policy TEXT    NOT NULL DEFAULT 'keep';
ALTER TABLE backup_job ADD COLUMN ignore_rules  TEXT    NOT NULL DEFAULT '';
ALTER TABLE backup_job ADD COLUMN verify_hash   INTEGER NOT NULL DEFAULT 1;
ALTER TABLE backup_job ADD COLUMN wifi_only     INTEGER NOT NULL DEFAULT 0;

-- 2. 本地备份增量状态快照（支持变更校验与单文件 3 次重试失败明细）
CREATE TABLE IF NOT EXISTS backup_state (
    job_id      TEXT    NOT NULL REFERENCES backup_job(id) ON DELETE CASCADE,
    rel_path    TEXT    NOT NULL,
    size        INTEGER NOT NULL,
    mtime       INTEGER NOT NULL,
    hash        TEXT    NOT NULL DEFAULT '',
    synced_at   INTEGER NOT NULL,
    fail_count  INTEGER NOT NULL DEFAULT 0,
    last_err    TEXT    NOT NULL DEFAULT '',
    PRIMARY KEY (job_id, rel_path)
);
CREATE INDEX IF NOT EXISTS idx_backup_state_job_synced ON backup_state(job_id, synced_at DESC);

-- 3. 跨盘批量操作与备份删除审计日志（支持按 batch_id 查询与失败单条重试；90 天自动清理）
CREATE TABLE IF NOT EXISTS op_log (
    id       INTEGER PRIMARY KEY AUTOINCREMENT,
    batch_id TEXT    NOT NULL,
    op_type  TEXT    NOT NULL, -- copy | move | delete | rename | mkdir | backup
    src_path TEXT    NOT NULL,
    dst_path TEXT    NOT NULL DEFAULT '',
    status   TEXT    NOT NULL, -- ok | failed | skipped
    err_msg  TEXT    NOT NULL DEFAULT '',
    ts       INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_op_log_batch ON op_log(batch_id, ts DESC);
CREATE INDEX IF NOT EXISTS idx_op_log_ts    ON op_log(ts);

-- 3b. probe_log 补时间索引，加速 30 天定期自动清理
CREATE INDEX IF NOT EXISTS idx_probe_log_ts ON probe_log(ts);

-- 4. 可选本地非加密路径全文索引（trigram 分词原生支持中文子串检索；硬禁止写入私密保险箱加密路径）
CREATE VIRTUAL TABLE IF NOT EXISTS file_index_fts USING fts5(
    account_id UNINDEXED,
    vfs_path,
    name,
    ext UNINDEXED,
    size UNINDEXED,
    mtime UNINDEXED,
    tokenize = 'trigram'
);
