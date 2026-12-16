# P5 阶段（V2.5 文件整理生产力、影音相册体验与自动化多盘协同）开发方案与执行总览

- **前置基线**：`v2.4.0`（commit `070c5fb` 已推送 `origin/main` 并打通 GitHub Actions 全平台 6/6 Job 含 Android 正式签名 APK 发布）。
- **设计基线**：[网盘统一客户端设计方案.md](网盘统一客户端设计方案.md)（v1.0，§26～§28）、[开发执行规划.md](开发执行规划.md)（v2.2，§8.5）及 [DECISIONS.md](../DECISIONS.md)（`D-001`～**`D-022`**）。
- **合规红线**：整个 P5 阶段（`P5-00`～`P5-08`）**零新增第三方依赖**（严禁修改 `go.mod`/`go.sum`/`ui/package.json`）、**零改动 `third_party/openlist/`**、UI 代码严守零字面颜色/px 字号/Apple 商标与 Android 4-Tab 约束，数据库仅做增量只追加迁移 `007_p5_collab_auto.sql`。

---

## 1. 12 项功能需求 → 9 张任务卡映射与三波并行排期（共 18.5 人日）

| 能力域 | 需求项 | 核心技术交付 | 承接卡片 |
|---|---|---|---|
| **P5-M1<br>文件整理与生产力** | **1. 云端压缩包免整包浏览 & 单文件解压** | `RangeReaderAt` + Go 标准库 `archive/zip` / `tar` + 64 KiB 分页缓存 + Zip Bomb（100:1 / 512 MiB）/ Zip Slip 防护 + `FilePreviewModal` 归档树视图 | `P5-01` |
| **P5-M1** | **2. 批量重命名规则引擎 & 回滚** | 查找替换/正则/编号/剧集规范化/大小写 5 类规则、两阶段预览对照、拓扑逆序防环、`op_log` 一键回滚与 `BatchRenameModal` | `P5-02` |
| **P5-M1** | **3. 云端 / 本地目录差异对比（Folder Diff）** | 双向深度树对比（Hash/`Size+ModTime` 优先）、白名单本地安全校验、只增安全补齐与 `FolderDiffModal` | `P5-02` |
| **P5-M1** | **4. 全盘空间分析 & 空目录清理** | `file_index_fts` 目录排行/大文件/冷文件（90/180/365 天）/后缀占比、`DeleteGateFailSafe` 空目录清理与升级版空间治理中心 | `P5-03` |
| **P5-M1** | **5. 全局键盘命令面板（`Ctrl+K`）** | `CommandPaletteModal`（切盘/收藏直达/高频动作/最近 5 条命令/纯键盘 `combobox` 无障碍） | `P5-03` |
| **P5-M2<br>影音与相册体验** | **6. 剧集连播、倍速记忆、PiP 与迷你音频队列** | 自然序集数面板（`Shift+N`/`P`、5s 倒计时连播）、`media.prefs.v1` 持久化、`requestPictureInPicture` 与全局 `AudioMiniBar` | `P5-04` |
| **P5-M2** | **7. 图片灯箱缩放旋转 & EXIF 时间轴相册** | 自由缩放旋转/原图切换/预加载、纯 Go 前 64 KiB JPEG APP1 EXIF 提取、D-020 加密隔离与相册时间轴视图 | `P5-04` |
| **P5-M2** | **8. 局域网 DLNA 投屏 & `.m3u` 聚合播单** | 纯标准库 SSDP `M-SEARCH` + SOAP `AVTransport`、私网 SSRF 阻断、选定私网 IP 短时 HMAC 流与 `.m3u` 导出 | `P5-05` |
| **P5-M3<br>自动化与多盘协同** | **9. 多盘合并池（Union View）& 13 盘汇总配额** | `union_pool` 表、`most_free`/`first_fit`/`round_robin` 路由（诚实排序无配额盘）、禁止混入加密盘、`GET /api/storage/quotas` 与 `StoragePoolsView` | `P5-06` |
| **P5-M3** | **10. 本地 / 云端自动化整理规则引擎** | `auto_rule`/`auto_rule_run`、复用 `backup_cron.go` + `wifi_only` + `min_age_sec`、`copy_to`/`move_to`/`encrypt_in` 与规则预演 | `P5-07` |
| **P5-M3** | **11. 双轨防误删回收站（通用软删 + 原生适配）** | `trash_item` + 轨道 A `/.rockpan_trash/`（13 盘通用 + Crypt Vault 密文封装）+ 轨道 B `driver.TrashBin`、一键还原与 30 天自动清理 | `P5-07` |
| **P5-M3** | **12. 统一离线下载中心 & `.rpbak` 收官兼容** | 冻结 `driver.OfflineDownloader`（`PikPak` 原生提交/轮询 + 其余盘诚实标识并串联 Aria2/Motrix 回传）、`.rpbak` 扩展导出与 `v2.5.0` 发版 | `P5-08` |

```text
           ┌──▶ P5-01（ZIP/TAR Range 免整包 2.5d）──────┐
           ├──▶ P5-02（批量重命名 + 目录 Diff 2.5d）───┼── Wave 1 ──┐
           ├──▶ P5-03（空间分析 + 空目录 + Ctrl+K 2d）──┘            │
P5-00 ─────┼──▶ P5-04（连播 + PiP + EXIF + 时间轴 2.5d）┐            ├──▶ P5-08（离线中心 + .rpbak + v2.5.0 2d）
  (1.0d)   ├──▶ P5-05（DLNA 投屏 + .m3u 播单 2.0d）─────┴── Wave 2 ──┤
           ├──▶ P5-06（Union View 合并池 + 配额 2.5d）──┐            │
           └──▶ P5-07（AutoRules + 双轨回收站 2.5d）─────┴── Wave 3 ──┘
```

---

## 2. 三波零冲突 `git worktree` 白名单矩阵

为杜绝多 Agent 并行冲突，`P5-00` 必须先行合入 `main`，提前在共享文件（`007_p5_collab_auto.sql`、`core/driver/types.go`、`core/store/p5_types.go`、`core/api/server.go`、`core/api/p5_router.go`、各卡独立 `501` 路由桩、`ui/src/api/p5.ts`、`ui/src/App.vue`）完成迁移、接口、路由注册与可插拔前端槽位拆分：

| 波次 / 卡号 | 工期 | Go 后端独占白名单 | 前端 UI / 脚本独占白名单 | 隔离注意 |
|---|---|---|---|---|
| **Wave 0: P5-00** | 1.0d | `DECISIONS.md`（lock）、`core/store/migrations/007_p5_collab_auto.sql`、`core/store/p5_types.go`、`core/driver/types.go`、`core/api/{server,p5_router,p5_router_test}.go` + 11 个独占 `501` 桩 | `ui/src/api/p5.ts`、`ui/src/App.vue`、`ui/src/components/{CommandPaletteModal,AudioMiniBar}.vue`（懒加载预埋） | 合入 `main` 后再创建 Wave 1～3 worktree |
| **Wave 1: P5-01** | 2.5d | `core/vfs/archive{,_test}.go`、`core/api/archive_handlers{,_test}.go` | `ui/src/components/FilePreviewModal.vue`（Archive Tab 扩展）、`ui/src/components/ArchiveExtractSheet.vue` | 不修改 `server.go`、`client.ts`、`media_preview_handlers.go` |
| **Wave 1: P5-02** | 2.5d | `core/vfs/{batch_rename,folder_diff,batch_rename_test,folder_diff_test}.go`、`core/api/{batch_rename_handlers,folder_diff_handlers,p5_rename_diff_test}.go` | `ui/src/components/BatchRenameModal.vue`、`ui/src/components/FolderDiffModal.vue` | 复用 `vfs_browser_handlers.go` 导出辅助，不私改之 |
| **Wave 1: P5-03** | 2.0d | `core/store/storage_analytics{,_test}.go`、`core/api/storage_analytics_handlers{,_test}.go` | `ui/src/views/DedupeCleanupView.vue`、`ui/src/components/CommandPaletteModal.vue` | 独立新文件避免触碰 `dedupe_handlers.go`；严格 D-020 与删除门控 |
| **Wave 2: P5-04** | 2.5d | `core/api/{photo_exif,album_handlers,media_prefs_handlers,p5_media_album_test}.go` | `ui/src/utils/mediaPrefs.ts`、`ui/src/components/{AudioMiniBar,AlbumTimelinePanel}.vue`、`ui/src/components/RpVirtualFileList.vue` | 需在 `P5-01` 合入后再改 `FilePreviewModal.vue`（或 `P5-01` 仅调用独立子组件，Wave 2 避免同文件冲突） |
| **Wave 2: P5-05** | 2.0d | `core/dlna/{ssdp,soap,dlna_test}.go`、`core/api/dlna_handlers{,_test}.go` | `ui/src/components/DlnaCastSheet.vue`、`ui/src/components/workspace/DrivePane.vue` | 经 `DrivePane` 与 `FilePreviewModal` 事件总线调用 `DlnaCastSheet` |
| **Wave 3: P5-06** | 2.5d | `core/store/union_pool{,_test}.go`、`core/vfs/union{,_test}.go`、`core/api/union_handlers{,_test}.go` | `ui/src/views/StoragePoolsView.vue`、`ui/src/components/RpSidebar.vue` | 不在合并池中写入任何 Crypt 盘路径 |
| **Wave 3: P5-07** | 2.5d | `core/store/{auto_rules,trash_store,p5_store_test}.go`、`core/vfs/trash{,_test}.go`、`core/xfer/auto_rules{,_test}.go`、`core/api/{auto_rules_handlers,trash_handlers,p5_auto_trash_test}.go` | `ui/src/components/TrashCenterSheet.vue`、`ui/src/components/transfers/AutoRulesPanel.vue` | 仅修改 `core/vfs/trash.go` 与挂入 `P5-00` 冻结的软删除钩子 |
| **Wave 4: P5-08** | 2.0d | `core/driver/pikpak/offline{,_test}.go`、`core/store/offline_task{,_test}.go`、`core/api/offline_handlers{,_test}.go`、`core/vault/migration{,_test}.go`、`core/api/migration_handlers{,_test}.go` | `ui/src/components/OfflineDownloadSheet.vue`、`ui/src/views/{DriveWorkspaceView,TransfersBackupView,SettingsView}.vue`、`ui/scripts/a11y-check.mjs`、`PROGRESS.md` | 全量 `tools/verify`、`--smoke-test` 与 `v2.5.0` 发布集成 |

> **并行排期提醒**：因 `FilePreviewModal.vue` 同时涉足 `P5-01`（压缩包树）与 `P5-04`（剧集/EXIF 灯箱），故 `P5-04` 置于 **Wave 2**、`P5-01` 置于 **Wave 1**，彻底避免同文件交叉合并冲突。

---

## 3. 数据库增量迁移草案：`core/store/migrations/007_p5_collab_auto.sql`

> 严守 `001`～`006` 历史结构零修改；连接层延续 `SetMaxOpenConns(1)` 与 `PRAGMA foreign_keys = ON`。

```sql
-- 007_p5_collab_auto.sql: Schema v7 支持 P5 多盘合并池、自动化整理规则、双轨防误删回收站与统一离线队列

-- 1. 多盘合并池（禁止包含 Crypt 加密盘/子目录，由应用层与 API 强校验）
CREATE TABLE IF NOT EXISTS union_pool (
    id           TEXT    PRIMARY KEY,
    name         TEXT    NOT NULL,
    members_json TEXT    NOT NULL, -- JSON array: [{account_id, root_path, priority, read_only}]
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
    display_name     TEXT    NOT NULL DEFAULT '', -- 加密区固定存脱敏占位，不存明文名
    orig_vfs_path    TEXT    NOT NULL DEFAULT '', -- 加密区强制置空，改存 sealed_meta_b64
    trash_vfs_path   TEXT    NOT NULL DEFAULT '', -- /.rockpan_trash/<id>__<name> 或原生 item ID
    sealed_meta_b64  TEXT    NOT NULL DEFAULT '', -- Vault(account/crypt) 密封 JSON: {orig_vfs_path, trash_vfs_path, name}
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
```

---

## 4. 跨层技术契约冻结清单（由 `P5-00` 锁定）

### 4.1 Go 核心可选接口（`core/driver/types.go`）与 `pref` 配置键

- **`driver.TrashBin`（可选原生回收站接口）**：
  - `ListTrash(ctx context.Context) ([]TrashEntry, error)`
  - `RestoreTrash(ctx context.Context, trashID string) error`
  - `PurgeTrash(ctx context.Context, trashID string) error`
- **`driver.OfflineDownloader`（可选云端离线下载接口，当前由 `PikPak` 原生实现）**：
  - `SubmitOfflineTask(ctx context.Context, parentDir, rawURL, name string) (OfflineJob, error)`
  - `ListOfflineTasks(ctx context.Context, cursor string) ([]OfflineJob, error)`
  - `CancelOfflineTask(ctx context.Context, remoteTaskID string) error`
- **`vfs.RangeReaderAt`（`core/vfs/archive.go`）**：基于 `OpenRange` + `64 KiB × 128`（`8 MiB`）有界 LRU 页块缓存封装 `io.ReaderAt`。
- **新增 `pref` 键**：`media.prefs.v1`（连播/倍速/默认字幕语言/音量）、`trash.config.v1`（默认启用软件回收站、默认保留 `30` 天）。

### 4.2 REST API 路由契约

| 归属卡 | Method & Path | 核心职责与安全守卫 |
|---|---|---|
| `P5-01` | `GET /api/drives/{id}/archive/ls` | Range 拉取 ZIP 中央目录 / TAR 头部树（限 `50,000` 项 + Zip Slip 校验） |
| `P5-01` | `GET /api/drives/{id}/archive/preview` | 按需流式预览压缩包单文件（限膨胀比 `100:1` + 沙箱头） |
| `P5-01` | `POST /api/drives/{id}/archive/extract` | 按需解压选中项到指定网盘/本地目录（支持 `on_conflict`） |
| `P5-02` | `POST /api/drives/{id}/batch-rename/preview` | 纯内存计算 5 类重命名规则对照表与拓扑冲突检测 |
| `P5-02` | `POST /api/drives/{id}/batch-rename/execute` | 拓扑逆序 / 临时名破环重命名，整批写入 `op_log` |
| `P5-02` | `POST /api/drives/{id}/batch-rename/rollback` | 按 `op_log` `batch_id` 逆序安全还原原名 |
| `P5-02` | `POST /api/vfs/diff` | 网盘↔网盘 或 白名单本地目录↔网盘 差异比对 + 差异补齐 |
| `P5-03` | `GET /api/storage/analytics` | 目录体积排行、Top 200 大文件、冷文件雷达、空目录树（严格 D-020 隔离） |
| `P5-03` | `POST /api/storage/clean-empty-dirs` | 安全清理空目录（严格校验 `DeleteGateFailSafe` 并写 `op_log`） |
| `P5-04` | `GET / PUT /api/media/prefs` | 读写 `media.prefs.v1` 播放倍速与连播偏好 |
| `P5-04` | `GET /api/drives/{id}/exif` | 仅拉取前 `64 KiB` 纯 Go 解析 JPEG EXIF（Crypt 作用域禁落盘） |
| `P5-04` | `GET /api/drives/{id}/album-timeline` | 按天/月聚合图片时间轴视图（复用缩略图磁盘缓存） |
| `P5-05` | `GET /api/dlna/devices` | 2.5s SSDP 局域网发现媒体渲染器（仅放行 RFC1918 / Tailscale） |
| `P5-05` | `POST /api/dlna/cast` & `POST /api/dlna/control` | SOAP 下发选定私网 IP 短时 HMAC 流与字幕/播放控制 |
| `P5-05` | `GET /api/drives/{id}/playlist.m3u` | 生成自然序 `#EXTM3U` 聚合播单（回环或局域网接口 HMAC URL） |
| `P5-06` | `GET /api/storage/quotas` | 13 盘并发配额聚合仪表盘（支持标注 + 不限/未知诚实展示） |
| `P5-06` | `GET / POST / PATCH / DELETE /api/unions` & `/api/unions/{id}/ls` | 多盘合并池增删改查、联合列表与多策略写入路由 |
| `P5-07` | `GET / POST / PATCH / DELETE /api/auto-rules` + `dry-run` / `run` | 自动化整理规则管理、Cron 调度、`wifi_only` 守卫与预演 |
| `P5-07` | `GET /api/trash` + `POST /api/trash/restore` + `POST /api/trash/purge` | 双轨回收站浏览、原位恢复、手动清空与过期清理（加密元数据 Vault 封存） |
| `P5-08` | `GET / POST /api/offline-tasks` + `POST /api/offline-tasks/{id}/cancel` | 统一离线任务提交与轮询（`native_cloud` vs `aria2_relay` 诚实展示） |

### 4.3 前端导航与 Apple 三端 HIG 合规落位

- **严守 Android `RpTabBar` ≤ 4 Tab 红线**：不向手机底部栏新增第 5 个 Tab；所有新功能遵循「工作区直达 + 工具中心集成 + 全局面板」收敛布局：
  - **工作区顶栏 / 右键菜单 / 选择栏**：触发「压缩包打开」「批量重命名」「差异对比」「投屏 / `.m3u`」「移至回收站」「提交离线任务」，并在列表/网格旁切换「相册时间轴」视图；
  - **左栏「工具」与「空间」**：将「重复文件清理」升级为「空间治理中心」（含重复清理 / 空间分析 / 空目录清理）；在「我的网盘」下方按需列出已建「合并池」，在工具区集成「回收站」与「自动化整理 / 离线中心」；
  - **全局模态与悬浮条**：`CommandPaletteModal`（`Ctrl+K`）与 `AudioMiniBar`（有队列时底部紧凑显隐，严格尊重移动端 `safe-area-inset-bottom`）；
  - **对比度与无障碍**：全部新面板/弹窗使用不透明或合规 `tokens.css` 语义色阶，零字面颜色、零字面 px 字号，保持 `ui/scripts/a11y-check.mjs` Desktop + `390×844` Light/Dark `0 blocking` 违例。

---

## 5. 关键风险、安全边界与防退化对策

| 风险点 | 防线与硬约束 |
|---|---|
| **Zip Bomb / Zip Slip / 顺序 TAR 超时** | 条目上限 `50,000`，单文件解压上限 `512 MiB`，压缩比 `>100:1` 立即中止；`path.Clean` 严拒穿越路径；大 `.tar.gz` 明示无中央索引并设 `30s` 上限 |
| **DLNA 局域网 SSRF 与投屏流泄密** | 控制端点限制 RFC1918 私网 & `100.64/10` Tailscale 网段；投屏媒体流绑定本机选定私网 IP + `6h` HMAC URL，严禁暴露网盘原生 Cookie/Token 与通配端口监听 |
| **Crypt 加密作用域明文泄漏** | D-020 统一守卫延伸至空间分析、EXIF/时间轴、Union 合并池（禁止混编加密盘）、软件回收站（密文目录隔离 + `trash_item` Vault 封装，明文列留空） |
| **批量改名互换/空目录误删** | 重命名先 Dry-Run 校验再按拓扑/临时名避环且写 `op_log` 可回滚；空目录清理与彻底删除必须同时校验全局与单盘 `DeleteGateFailSafe` |
| **无原生配额或离线接口的网盘失真** | `Quota` 返 `ErrNotSupported`（如 `139Yun`/`WebDav`/`S3`）与无官方离线接口的网盘一律在 API 与 UI 诚实标明能力，仅 `PikPak` 等走云端原生，其余明确提示走 Aria2/Motrix 本机回传 |

---

## 6. 标准验收门禁与发版清单

1. **每张单卡收尾**：
   ```powershell
   $env:GOFLAGS = "-p=2"
   go run ./tools/verify -whitelist "<卡片白名单逗号分隔>"
   ```
2. **全量集成与无障碍回归（`P5-08` 收官必跑）**：
   - `go test -mod=readonly -race -count=1 ./...`
   - `GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -mod=readonly ./... && go vet -mod=readonly ./...`
   - `pnpm --dir ui run build` & `pnpm --dir ui run test:a11y`（Desktop + Phone `390×844` Light/Dark 0 违例）
   - `.\build\RockPan-smoke.exe --smoke-test --gw-addr 127.0.0.1:0`
   - `go run ./tools/release --sync-patch-summary --build-local-bundles --version v2.5.0 --out-dir dist`
3. **人工真机/实测清单（不可由自动化替代）**：
   - 实测数 GB 百度/天翼 ZIP 在 2 秒内秒开内部目录与按需抽取单个文档；
   - 实测局域网智能电视 / Kodi 对 4K 视频（含外挂 WebVTT 字幕）的 DLNA 投屏播放与进度拖动；
   - 实测 `PikPak` 原生离线提交与 Aria2 回传非原生盘全流程；
   - 实测软件回收站对加密保险箱与普通目录的删除/原位还原，及旧版 `.rpbak` 导入兼容性。
