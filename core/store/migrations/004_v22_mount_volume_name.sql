-- 004_v22_mount_volume_name.sql: Schema v4 挂载盘自定义显示卷标名称（V2.2 / D-021）

ALTER TABLE mount ADD COLUMN volume_name TEXT NOT NULL DEFAULT '';
