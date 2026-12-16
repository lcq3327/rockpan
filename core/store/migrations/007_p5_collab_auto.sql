-- 007_p5_collab_auto.sql: Schema v7 支持 P5 多盘合并池、自动化整理规则、双轨防误删回收站与统一离线队列

-- 1. 多盘合并池（禁止包含 Crypt 加密盘/子目录，由应用层与 API 强校验）
CREATE TABLE IF NOT EXISTS union_pool (
    id           TEXT    PRIMARY KEY,
    name         TEXT    NOT NULL,
    members_json TEXT    NOT NULL,
    write_policy TEXT    NOT NULL DEFAULT 'most_free' CHECK (write_policy IN ('most_free', 'first_fit', 'round_robin')),
    read_policy  TEXT    NOT NULL DEFAULT 'all_merge' CHECK (read_policy IN ('all_merge', 'first_found')),
    enabled      INTEGER NOT NULL DEFAULT 1,
    created_at   INTEGER NOT NULL,
    updated_at   INTEGER NOT NULL
);

-- 2. 本地/云端自动化整理规则
CREATE TABLE IF NOT EXISTS auto_rule (
    id                TEXT    PRIMARY KEY,
    name              TEXT    NOT NULL,
    source_kind       TEXT    NOT NULL CHECK (source_kind IN ('local', 'cloud')),
    source_account_id TEXT    NOT NULL DEFAULT '',
    source_dir        TEXT    NOT NULL,
    target_account_id TEXT    NOT NULL REFERENCES account(id) ON DELETE CASCADE,
    target_dir        TEXT    NOT NULL,
    action            TEXT    NOT NULL CHECK (action IN ('copy_to', 'move_to', 'encrypt_in')),
    match_ext_json    TEXT    NOT NULL DEFAULT '[]',
    match_regex       TEXT    NOT NULL DEFAULT '',
    min_bytes         INTEGER NOT NULL DEFAULT 0,
    max_bytes         INTEGER NOT NULL DEFAULT 0,
    min_age_sec       INTEGER NOT NULL DEFAULT 60,
    schedule_cron     TEXT    NOT NULL DEFAULT '*/30 * * * *',
    wifi_only         INTEGER NOT NULL DEFAULT 0,
    enabled           INTEGER NOT NULL DEFAULT 1,
    last_run_at       INTEGER NOT NULL DEFAULT 0,
    created_at        INTEGER NOT NULL,
    updated_at        INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS auto_rule_run (
    id            TEXT    PRIMARY KEY,
    rule_id       TEXT    NOT NULL REFERENCES auto_rule(id) ON DELETE CASCADE,
    started_at    INTEGER NOT NULL,
    finished_at   INTEGER NOT NULL DEFAULT 0,
    matched_count INTEGER NOT NULL DEFAULT 0,
    queued_count  INTEGER NOT NULL DEFAULT 0,
    skipped_count INTEGER NOT NULL DEFAULT 0,
    status        TEXT    NOT NULL CHECK (status IN ('running', 'ok', 'partial', 'failed', 'skipped_network')),
    summary_msg   TEXT    NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_auto_rule_run_rule_ts ON auto_rule_run(rule_id, started_at DESC);

-- 3. 双轨防误删回收站元数据（is_encrypted=1 时禁止明文落盘，orig_path_cipher 经 Vault 密封）
CREATE TABLE IF NOT EXISTS trash_item (
    id               TEXT    PRIMARY KEY,
    account_id       TEXT    NOT NULL REFERENCES account(id) ON DELETE CASCADE,
    track            TEXT    NOT NULL DEFAULT 'vfs_soft' CHECK (track IN ('vfs_soft', 'driver_native')),
    is_encrypted     INTEGER NOT NULL DEFAULT 0,
    display_name     TEXT    NOT NULL DEFAULT '',
    orig_vfs_path    TEXT    NOT NULL DEFAULT '',
    trash_vfs_path   TEXT    NOT NULL DEFAULT '',
    sealed_meta_b64  TEXT    NOT NULL DEFAULT '',
    size_bytes       INTEGER NOT NULL DEFAULT 0,
    is_dir           INTEGER NOT NULL DEFAULT 0,
    deleted_at       INTEGER NOT NULL,
    expires_at       INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_trash_item_account_del ON trash_item(account_id, deleted_at DESC);
CREATE INDEX IF NOT EXISTS idx_trash_item_expires ON trash_item(expires_at ASC);

-- 4. 统一离线下载任务表
CREATE TABLE IF NOT EXISTS offline_task (
    id              TEXT    PRIMARY KEY,
    account_id      TEXT    NOT NULL REFERENCES account(id) ON DELETE CASCADE,
    mode            TEXT    NOT NULL CHECK (mode IN ('native_cloud', 'aria2_relay')),
    source_url      TEXT    NOT NULL,
    target_vfs_dir  TEXT    NOT NULL,
    task_name       TEXT    NOT NULL DEFAULT '',
    remote_task_id  TEXT    NOT NULL DEFAULT '',
    xfer_task_id    TEXT    NOT NULL DEFAULT '',
    status          TEXT    NOT NULL DEFAULT 'queued' CHECK (status IN ('queued', 'running', 'uploading', 'done', 'failed', 'canceled')),
    progress_pct    INTEGER NOT NULL DEFAULT 0,
    total_bytes     INTEGER NOT NULL DEFAULT 0,
    err_msg         TEXT    NOT NULL DEFAULT '',
    created_at      INTEGER NOT NULL,
    updated_at      INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_offline_task_acc_status ON offline_task(account_id, status, updated_at DESC);
