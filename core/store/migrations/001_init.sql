-- 001_init.sql: RockPan 核心持久化 Schema v1（严禁存放任何明文凭据）

CREATE TABLE IF NOT EXISTS schema_version (
    version    INTEGER PRIMARY KEY,
    applied_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS vault_meta (
    id             INTEGER PRIMARY KEY CHECK (id = 1),
    has_master_pwd INTEGER NOT NULL DEFAULT 0,
    wrapped_dek    BLOB    NOT NULL,
    nonce          BLOB,
    salt           BLOB,
    updated_at     INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS account (
    id             TEXT    PRIMARY KEY,
    driver         TEXT    NOT NULL,
    label          TEXT    NOT NULL,
    quota_total    INTEGER NOT NULL DEFAULT 0,
    quota_used     INTEGER NOT NULL DEFAULT 0,
    proxy          TEXT    NOT NULL DEFAULT '',
    use_online_api INTEGER NOT NULL DEFAULT 0,
    extra_json     TEXT    NOT NULL DEFAULT '{}',
    primary_driver TEXT    NOT NULL,
    backup_driver  TEXT    NOT NULL DEFAULT '',
    status         TEXT    NOT NULL DEFAULT 'ok',
    created_at     INTEGER NOT NULL,
    updated_at     INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS credential (
    account_id TEXT    PRIMARY KEY REFERENCES account(id) ON DELETE CASCADE,
    cipher     BLOB    NOT NULL,
    nonce      BLOB    NOT NULL,
    updated_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS mount (
    id         TEXT    PRIMARY KEY,
    account_id TEXT    NOT NULL REFERENCES account(id) ON DELETE CASCADE,
    vfs_path   TEXT    NOT NULL UNIQUE,
    root_id    TEXT    NOT NULL DEFAULT '',
    letter     TEXT    NOT NULL DEFAULT '',
    profile    TEXT    NOT NULL DEFAULT 'stream',
    read_only  INTEGER NOT NULL DEFAULT 0,
    auto_mount INTEGER NOT NULL DEFAULT 1,
    link_mode  TEXT    NOT NULL DEFAULT 'auto',
    created_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS probe_log (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    account_id TEXT    NOT NULL REFERENCES account(id) ON DELETE CASCADE,
    ts         INTEGER NOT NULL,
    ok         INTEGER NOT NULL,
    latency_ms INTEGER NOT NULL,
    err_code   TEXT    NOT NULL DEFAULT ''
);

CREATE INDEX IF NOT EXISTS idx_probe_log_account_ts ON probe_log(account_id, ts DESC);

CREATE TABLE IF NOT EXISTS pref (
    k TEXT PRIMARY KEY,
    v TEXT NOT NULL
);
