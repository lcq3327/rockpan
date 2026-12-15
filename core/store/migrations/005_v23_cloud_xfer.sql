-- 005_v23_cloud_xfer.sql: Schema v5 跨网盘异步迁移任务支持（cloud_copy / cloud_move、源路径、冲突策略与批次标识）

CREATE TABLE xfer_chunk_bak AS
SELECT task_id, chunk_idx, offset_bytes, length_bytes, done FROM xfer_chunk;

DROP TABLE xfer_chunk;

CREATE TABLE xfer_task_v5 (
    id              TEXT    PRIMARY KEY,
    account_id      TEXT    NOT NULL REFERENCES account(id) ON DELETE CASCADE,
    direction       TEXT    NOT NULL CHECK (direction IN ('upload', 'download', 'cloud_copy', 'cloud_move')),
    local_path      TEXT    NOT NULL DEFAULT '',
    vfs_path        TEXT    NOT NULL,
    src_vfs_path    TEXT    NOT NULL DEFAULT '',
    conflict_policy TEXT    NOT NULL DEFAULT 'rename',
    batch_id        TEXT    NOT NULL DEFAULT '',
    total_bytes     INTEGER NOT NULL DEFAULT 0,
    done_bytes      INTEGER NOT NULL DEFAULT 0,
    status          TEXT    NOT NULL DEFAULT 'queued' CHECK (status IN ('queued', 'running', 'paused', 'done', 'failed')),
    err_msg         TEXT    NOT NULL DEFAULT '',
    created_at      INTEGER NOT NULL,
    updated_at      INTEGER NOT NULL
);

INSERT INTO xfer_task_v5 (
    id, account_id, direction, local_path, vfs_path,
    total_bytes, done_bytes, status, err_msg, created_at, updated_at
)
SELECT
    id, account_id, direction, local_path, vfs_path,
    total_bytes, done_bytes, status, err_msg, created_at, updated_at
FROM xfer_task;

DROP TABLE xfer_task;
ALTER TABLE xfer_task_v5 RENAME TO xfer_task;

CREATE INDEX idx_xfer_task_status_updated ON xfer_task(status, updated_at DESC);
CREATE INDEX idx_xfer_task_batch_id ON xfer_task(batch_id);

CREATE TABLE xfer_chunk (
    task_id      TEXT    NOT NULL REFERENCES xfer_task(id) ON DELETE CASCADE,
    chunk_idx    INTEGER NOT NULL,
    offset_bytes INTEGER NOT NULL,
    length_bytes INTEGER NOT NULL,
    done         INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (task_id, chunk_idx)
);

INSERT INTO xfer_chunk (task_id, chunk_idx, offset_bytes, length_bytes, done)
SELECT task_id, chunk_idx, offset_bytes, length_bytes, done FROM xfer_chunk_bak;

DROP TABLE xfer_chunk_bak;
