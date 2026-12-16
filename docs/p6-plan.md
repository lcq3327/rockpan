# P6 阶段（V2.6 方向 B 受控双向同步 + 方向 D 深度移动化与 NAS/Docker 无头控制台）开发方案与执行总览

- **前置基线**：`v2.5.1`（commit `2cb6c15`，已完成 P5 全部 9 卡、Windows 纯 GUI 合规打包、本地提交自动触发 GitHub Release 与 WebDAV `PROPFIND` $O(1)$ 性能优化）。
- **设计基线**：[开发执行规划.md](开发执行规划.md)（§8.6）及 [DECISIONS.md](../DECISIONS.md)（`D-001`～**`D-023`**）。
- **合规红线**：整个 P6 阶段（`P6-00`～`P6-04`）**零新增三端外部依赖**（不修改 `go.mod`/`go.sum`/`ui/package.json` 及 `android/app/build.gradle.kts` 依赖）、**零改动 `third_party/openlist/`**、Android 定时相册备份复用原生 `JobScheduler`（API 26+）、UI 严守零字面颜色/px 字号，数据库严格采用只追加迁移 `008_p6_sync_mobile_nas.sql`。

---

## 1. 功能能力拆解与两波三路零冲突排期（共 14.0 人日）

| 能力域 | 需求项 | 核心技术交付 | 承接卡片 |
|---|---|---|---|
| **方向 B<br>受控双向同步** | **三方状态双向同步引擎 & 冲突副本** | `core/xfer/sync_engine.go`（`Baseline=sync_state`/`Local`/`Remote` 三方比对、Hash 优先 + `±2s` 容差、`.conflict-<dev>-<ts>` 永不静默覆盖、`.rockpan_trash` 软删与 `DeleteGateFailSafe`）、`core/store/sync_repo.go`、`core/api/sync_handlers.go` 与 `SyncPairsPanel.vue` | `P6-01` |
| **方向 D1<br>Android 深度移动化** | **后台自动相册备份（`JobScheduler`）** | Android 原生 `PhotoBackupJobService`（非计费 Wi-Fi / 充电 / 低电量守卫唤醒 `CoreBridge` `photo_backup_tick`）、`core/store/mobile_cache_repo.go`、`core/api/mobile_backup_handlers.go` 与 `MobilePhotoBackupPanel.vue` | `P6-02` |
| **方向 D1** | **星标文件离线缓存（LRU + 加密隔离）** | `offline_cache_item`（默认 512 MiB 配额与 LRU 淘汰）、`core/vfs/offline_cache.go`（D-020 禁落盘 Crypt 明文）、`core/api/offline_cache_handlers.go` 与 `OfflineCachePanel.vue` | `P6-02` |
| **方向 D2<br>NAS / Docker 无头控制台** | **无头 Web 控制台鉴权 & 只读分享 & Compose 部署** | `cmd/rockpan-core/web_console.go`（`--web-console` / `ROCKPAN_ADMIN_PASSWORD` Argon2id / `--allowed-hosts` / `--trusted-proxies` / `--api-bind-private` / 5 次爆破 429 限流 / `/share/{key}` 只读防 Crypt 泄露）、`core/api/console_share_handlers.go`、`ConsoleSharesPanel.vue` 与 `deploy/docker-compose.yml` | `P6-03` |
| **收官集成** | **`.rpbak` 迁移扩展 & 全局回归发布** | `core/vault/migration.go` 扩展同步对/相册备份/分享配置导出导入、导航工作区挂接、`ui/scripts/a11y-check.mjs` 与 `v2.6.0` 全端发版 | `P6-04` |

```text
           ┌──▶ P6-01（方向 B：三方受控双向同步 4.0d）───────────┐
P6-00 ─────┼──▶ P6-02（方向 D1：Android 相册备份 + 离线缓存 3.5d）┼──▶ P6-04（.rpbak + 集成 + v2.6.0 2.0d）
  (1.0d)   └──▶ P6-03（方向 D2：NAS Web 控制台 + 外链 + Compose 3.5d）┘
```

---

## 2. 正交 `git worktree` 文件白名单矩阵

为杜绝并行冲突，`P6-00` 已提前完成迁移、类型、`server.go` 路由分流、`p6_router.go`、4 份正交实现桩文件与前端 `ui/src/api/p6.ts`，确保 Wave 1 三路（`P6-01` ∥ `P6-02` ∥ `P6-03`）严格零文件重叠：

| 波次 / 卡号 | Go 后端独占白名单 | Android / Deploy 独占白名单 | 前端 UI 独占白名单 |
|---|---|---|---|
| **Wave 0: P6-00** | `DECISIONS.md`、`core/store/migrations/008_p6_sync_mobile_nas.sql`、`core/store/{p6_types,store_test}.go`、`core/api/{server,p6_router,p6_router_test,sync_handlers,offline_cache_handlers,mobile_backup_handlers,console_share_handlers}.go` | — | `ui/src/api/p6.ts`、`PROGRESS.md` |
| **Wave 1: P6-01** | `core/store/sync_repo{,_test}.go`、`core/xfer/sync_engine{,_test}.go`、`core/api/sync_handlers{,_test}.go` | — | `ui/src/components/SyncPairsPanel.vue` |
| **Wave 1: P6-02** | `core/store/mobile_cache_repo{,_test}.go`、`core/vfs/offline_cache{,_test}.go`、`core/platform/android/{photo_backup,bridge,android_test}.go`、`core/api/{offline_cache_handlers,mobile_backup_handlers,p6_mobile_test}.go` | `android/app/src/main/java/io/rockpan/app/service/PhotoBackupJobService.kt`、`android/app/src/main/AndroidManifest.xml` | `ui/src/components/MobileOfflinePanel.vue` |
| **Wave 1: P6-03** | `core/store/console_share_repo{,_test}.go`、`core/api/console_share_handlers{,_test}.go`、`cmd/rockpan-core/{main,web_console,web_console_test}.go` | `deploy/docker-compose.yml`、`deploy/Caddyfile.example` | `ui/src/components/ConsoleSharesPanel.vue` |
| **Wave 2: P6-04** | `core/vault/migration{,_test}.go`、`core/api/migration_handlers{,_test}.go` | — | `ui/src/views/{TransfersBackupView,SettingsView}.vue`、`ui/src/components/RpSidebar.vue`、`ui/scripts/a11y-check.mjs` |

---

## 3. 数据库增量迁移：`core/store/migrations/008_p6_sync_mobile_nas.sql`

> 严守 `001`～`007` 既有表零修改；连接层沿用 `SetMaxOpenConns(1)` 与 `PRAGMA foreign_keys = ON`。

- **`sync_pair`**：双向同步任务定义（本地/远端目录、设备标识、`conflict_policy`: `keep_both`/`local_wins`/`remote_wins`、`delete_policy`: `trash_only`/`propagate_delete`/`never_delete`、忽略规则、Cron 周期、`wifi_only`）。
- **`sync_state`**：双向同步三方基线快照（`PRIMARY KEY (pair_id, rel_path)`，记录基线大小、双端修改时间、Hash 与最近动作）。
- **`sync_conflict`**：冲突审计台账（冲突文件相对路径、保留副本路径、归因侧与解决状态）。
- **`offline_cache_item`**：星标文件离线缓存记录（`UNIQUE(account_id, vfs_path)`，按 `pinned + last_accessed_at` 驱动磁盘上限 LRU 淘汰）。
- **`mobile_photo_backup`**：Android 后台相册备份策略与统计（目标云盘目录、手机相册源列表 JSON、Wi-Fi/充电/最低电量门槛、周期分钟数）。
- **`console_share_link`**：NAS 无头只读外链（仅存 `share_key_hash` SHA-256 与可选 `pass_hash` Argon2id，支持过期时间、次数限制与启用开关）。

---

## 4. REST API 路由契约（已由 `P6-00` 冻结于 `core/api/p6_router.go`）

| 归属卡 | Method & Path | 核心职责与安全守卫 |
|---|---|---|
| `P6-01` | `GET / POST /api/sync-pairs` & `PATCH / DELETE /api/sync-pairs/{id}` | 管理受控双向同步对（拒绝根目录覆盖、校验合法策略枚举） |
| `P6-01` | `POST /api/sync-pairs/{id}/dry-run` & `POST /api/sync-pairs/{id}/run` | 三方状态预演差异与执行原子双向同步（尊重 `DeleteGateFailSafe`） |
| `P6-01` | `GET /api/sync-pairs/{id}/conflicts` & `POST /api/sync-pairs/{id}/conflicts/{cid}/resolve` | 查看与裁决同步冲突记录 |
| `P6-02` | `GET /api/offline-cache` & `POST /api/offline-cache/pin` & `POST /api/offline-cache/sync` | 查看离线缓存占用/列表、固定星标文件、增量同步（阻断 Crypt 明文落盘） |
| `P6-02` | `DELETE /api/offline-cache/{id}` & `GET /api/offline-cache/{id}/file` | 清理单条缓存并按需淘汰磁盘文件；安全读取离线缓存内容 |
| `P6-02` | `GET / PUT /api/mobile/photo-backup` & `POST /api/mobile/photo-backup/run` | 配置并触发 Android 相册后台增量备份策略 |
| `P6-03` | `GET /api/console/status` & `GET / POST /api/console/shares` & `DELETE /api/console/shares/{id}` | 无头控制台运行态、只读外链签发（禁分享 Crypt 路径）与吊销 |

> 注：`P6-03` 对外匿名只读页面路由（`GET/POST /console/login` 与 `GET /share/{key}`）仅挂载在无头 `cmd/rockpan-core` 显式启用 `--web-console` 时，不暴露给默认桌面回环端。

---

## 5. 关键风险与硬防线

| 风险点 | 防线与硬约束 |
|---|---|
| **双向同步误删或互相覆盖** | `keep_both` 默认生成带设备标识与时间戳的冲突副本，先写 `.part` 再原子 `Rename`；`trash_only` 先移入 `.rockpan_trash`，`propagate_delete` 必须同时通过 `DeleteGateFailSafe` 双门控 |
| **Android 缓存泄露保险箱明文** | 任何归属于 `VFS.IsEncryptedPath` 作用域的文件拒绝写入明文离线缓存目录（返回 `403`） |
| **NAS Web 控制台公网暴露风险** | 默认严格回环；启用 `--web-console` 强校验 ≥12 位 Argon2id 管理口令（禁止明文入参/日志）、`Host` 白名单、`--trusted-proxies` CIDR 才信 `X-Forwarded-*`、登录 5 次失败限流 `429`，并禁止裸绑全网卡未指定地址 |
| **只读外链越权或泄漏密文** | 外链仅存 SHA-256 key 哈希，零写操作，支持口令/过期/次数限制，且创建前硬检 `!IsEncryptedPath` |

---

## 6. 验收清单

1. **P6-00 冻结检查**：`go test -mod=readonly -race -count=1 ./core/store/... ./core/api/...`、`pnpm --dir ui run build`、`go run ./tools/verify` 全绿；
2. **Wave 1 并行合入检查**：各卡独立 `worktree` 内通过专项 `-race` 对抗测试（双向同步双改冲突保留与删源门控、Android 缓存 512 MiB LRU 与 Crypt 禁存、无头控制台登录爆破 429 与未授权拦截）后再合入 `main`；
3. **P6-04 收官发版**：全量 `-race` 7 项门禁 + Desktop/Phone 无障碍门禁 + `.rpbak` 导入导出测试通过后，升级全端版本号至 `v2.6.0` 提交并自动触发 GitHub Actions 发布。
