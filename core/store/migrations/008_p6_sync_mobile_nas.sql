-- 008_p6_sync_mobile_nas.sql: Schema v8 支持 P6 受控双向同步、Android 离线缓存/自动相册备份与 NAS 无头只读外链分享

-- 1. 受控双向同步任务定义（方向 B）
CREATE TABLE IF NOT EXISTS sync_pair (
    id              TEXT    PRIMARY KEY,
    name            TEXT    NOT NULL,
    local_dir       TEXT    NOT NULL,
    account_id      TEXT    NOT NULL REFERENCES account(id) ON DELETE CASCADE,
    remote_dir      TEXT    NOT NULL,
    device_id       TEXT    NOT NULL DEFAULT '',
    conflict_policy TEXT    NOT NULL DEFAULT 'keep_both' CHECK (conflict_policy IN ('keep_both', 'local_wins', 'remote_wins')),
    delete_policy   TEXT    NOT NULL DEFAULT 'trash_only' CHECK (delete_policy IN ('trash_only', 'propagate_delete', 'never_delete')),
    ignore_rules    TEXT    NOT NULL DEFAULT '',
    schedule_cron   TEXT    NOT NULL DEFAULT '*/15 * * * *',
    wifi_only       INTEGER NOT NULL DEFAULT 0,
    enabled         INTEGER NOT NULL DEFAULT 1,
    last_run_at     INTEGER NOT NULL DEFAULT 0,
    last_status     TEXT    NOT NULL DEFAULT '',
    last_summary    TEXT    NOT NULL DEFAULT '',
    created_at      INTEGER NOT NULL,
    updated_at      INTEGER NOT NULL
);

-- 2. 三方状态双向同步基线表（Baseline = sync_state）
CREATE TABLE IF NOT EXISTS sync_state (
    pair_id           TEXT    NOT NULL REFERENCES sync_pair(id) ON DELETE CASCADE,
    rel_path          TEXT    NOT NULL,
    is_dir            INTEGER NOT NULL DEFAULT 0,
    base_size         INTEGER NOT NULL DEFAULT 0,
    base_local_mtime  INTEGER NOT NULL DEFAULT 0,
    base_remote_mtime INTEGER NOT NULL DEFAULT 0,
    base_hash         TEXT    NOT NULL DEFAULT '',
    last_action       TEXT    NOT NULL DEFAULT '',
    updated_at        INTEGER NOT NULL,
    PRIMARY KEY (pair_id, rel_path)
);

-- 3. 双向同步冲突副本与裁决记录表
CREATE TABLE IF NOT EXISTS sync_conflict (
    id            TEXT    PRIMARY KEY,
    pair_id       TEXT    NOT NULL REFERENCES sync_pair(id) ON DELETE CASCADE,
    rel_path      TEXT    NOT NULL,
    conflict_path TEXT    NOT NULL,
    side          TEXT    NOT NULL CHECK (side IN ('local', 'remote', 'both')),
    reason        TEXT    NOT NULL DEFAULT '',
    resolved      INTEGER NOT NULL DEFAULT 0,
    created_at    INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_sync_conflict_pair_ts ON sync_conflict(pair_id, resolved, created_at DESC);

-- 4. 星标文件离线缓存（默认 512 MiB 配额，LRU 淘汰；严格禁落盘 Crypt 明文）
CREATE TABLE IF NOT EXISTS offline_cache_item (
    id               TEXT    PRIMARY KEY,
    account_id       TEXT    NOT NULL REFERENCES account(id) ON DELETE CASCADE,
    vfs_path         TEXT    NOT NULL,
    local_cache_path TEXT    NOT NULL,
    size_bytes       INTEGER NOT NULL DEFAULT 0,
    remote_mtime     INTEGER NOT NULL DEFAULT 0,
    remote_hash      TEXT    NOT NULL DEFAULT '',
    status           TEXT    NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'cached', 'stale', 'error')),
    pinned           INTEGER NOT NULL DEFAULT 1,
    last_accessed_at INTEGER NOT NULL DEFAULT 0,
    updated_at       INTEGER NOT NULL,
    UNIQUE(account_id, vfs_path)
);
CREATE INDEX IF NOT EXISTS idx_offline_cache_lru ON offline_cache_item(pinned, last_accessed_at ASC);

-- 5. Android 后台自动相册增量备份配置
CREATE TABLE IF NOT EXISTS mobile_photo_backup (
    id               TEXT    PRIMARY KEY,
    account_id       TEXT    NOT NULL REFERENCES account(id) ON DELETE CASCADE,
    target_dir       TEXT    NOT NULL,
    source_dirs_json TEXT    NOT NULL DEFAULT '[]',
    wifi_only        INTEGER NOT NULL DEFAULT 1,
    charging_only    INTEGER NOT NULL DEFAULT 0,
    battery_min_pct  INTEGER NOT NULL DEFAULT 20,
    interval_min     INTEGER NOT NULL DEFAULT 30,
    enabled          INTEGER NOT NULL DEFAULT 0,
    last_scan_at     INTEGER NOT NULL DEFAULT 0,
    uploaded_count   INTEGER NOT NULL DEFAULT 0,
    skipped_count    INTEGER NOT NULL DEFAULT 0,
    last_err         TEXT    NOT NULL DEFAULT '',
    updated_at       INTEGER NOT NULL
);

-- 6. NAS 无头只读外链分享表（仅存 key SHA-256 哈希与可选提取码 Argon2id 哈希）
CREATE TABLE IF NOT EXISTS console_share_link (
    id             TEXT    PRIMARY KEY,
    share_key_hash TEXT    NOT NULL UNIQUE,
    account_id     TEXT    NOT NULL REFERENCES account(id) ON DELETE CASCADE,
    vfs_path       TEXT    NOT NULL,
    title          TEXT    NOT NULL DEFAULT '',
    is_dir         INTEGER NOT NULL DEFAULT 0,
    has_pass       INTEGER NOT NULL DEFAULT 0,
    pass_hash      TEXT    NOT NULL DEFAULT '',
    expires_at     INTEGER NOT NULL DEFAULT 0,
    max_downloads  INTEGER NOT NULL DEFAULT 0,
    download_count INTEGER NOT NULL DEFAULT 0,
    enabled        INTEGER NOT NULL DEFAULT 1,
    created_at     INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_console_share_acc ON console_share_link(account_id, created_at DESC);
