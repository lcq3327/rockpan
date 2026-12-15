-- 002_xfer.sql: Schema v2 分片断点传输队列与本地→网盘单向增量备份任务（遵循 D-003，无明文凭据）

CREATE TABLE IF NOT EXISTS xfer_task (
    id          TEXT    PRIMARY KEY,
    account_id  TEXT    NOT NULL REFERENCES account(id) ON DELETE CASCADE,
    direction   TEXT    NOT NULL CHECK (direction IN ('upload', 'download')),
    local_path  TEXT    NOT NULL,
    vfs_path    TEXT    NOT NULL,
    total_bytes INTEGER NOT NULL DEFAULT 0,
    done_bytes  INTEGER NOT NULL DEFAULT 0,
    status      TEXT    NOT NULL DEFAULT 'queued',
    err_msg     TEXT    NOT NULL DEFAULT '',
    created_at  INTEGER NOT NULL,
    updated_at  INTEGER NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_xfer_task_status_updated ON xfer_task(status, updated_at DESC);

CREATE TABLE IF NOT EXISTS xfer_chunk (
    task_id      TEXT    NOT NULL REFERENCES xfer_task(id) ON DELETE CASCADE,
    chunk_idx    INTEGER NOT NULL,
    offset_bytes INTEGER NOT NULL,
    length_bytes INTEGER NOT NULL,
    done         INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (task_id, chunk_idx)
);

CREATE TABLE IF NOT EXISTS backup_job (
    id             TEXT    PRIMARY KEY,
    account_id     TEXT    NOT NULL REFERENCES account(id) ON DELETE CASCADE,
    label          TEXT    NOT NULL,
    local_dir      TEXT    NOT NULL,
    remote_vfs_dir TEXT    NOT NULL,
    enabled        INTEGER NOT NULL DEFAULT 1,
    last_run_at    INTEGER NOT NULL DEFAULT 0,
    last_status    TEXT    NOT NULL DEFAULT '',
    created_at     INTEGER NOT NULL
);
