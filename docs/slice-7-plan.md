# 切片 7（V2.1 深度增强与效率进阶）执行总览

- **前置里程碑**：切片 6（V2.0 消费级重塑，`S6-00`～`S6-05`，`v2.0.0` `fec3ccb`）已全量收官，全仓 43 张卡通过 `-race`、7 项自动化门禁（含 `@axe-core/cli` WCAG AA 无障碍校验）及 AGPL-3.0 合规打包校验。
- **基线决策**：`D-001`～`D-020`（重点遵循 **D-020** 切片 7 深度增强契约边界，配套 [网盘统一客户端设计方案.md](../网盘统一客户端设计方案.md) v0.9 §9.4、§11.2、§12.2、§25）。
- **合规约束**：整个切片 7（`S7-00`～`S7-05`）**零新增第三方依赖**（不改 `go.mod`）、**零改动 `third_party/`**、UI 代码严守零字面色值/px 字号与零 Apple/Finder/iCloud/macOS/iOS 商标。

---

## 1. 核心交付与工期编排（6 张卡，共 9.5 人日）

| 卡号 | 状态 | 角色 | 工期 | 核心交付 | 依赖 |
|---|---|---|---|---|---|
| **S7-00** | ✅ `done` | `@arch` | 0.5d | 契约冻结：`D-020`、`003_backup_batch_index.sql`、`v21_types.go`、ProxyFD / Searcher / Throttle / `.rpbak` Go 接口与 API 路由/桩文件拆解 | `S6-05` |
| **S7-01** | 📋 `todo` | `@go`+`@android` | 2d | Android `RockPanDocumentsProvider` 升级 `StorageManager.openProxyFileDescriptor` + 2 MiB 分块 LRU Range 缓存（32 MiB 上限，支持 >2GB 随机 seek） | `S7-00` |
| **S7-02** | 📋 `todo` | `@go` | 2d | 单向备份引擎 2.0（`backup_state` 状态表 + 内置 Cron + `.gitignore` 规则 + Hash 校验 + `keep\|mirror` 二次确认 + 失败重试清单）与 30/90 天 `probe_log`/`op_log` 自动清理 | `S7-00` |
| **S7-03** | 📋 `todo` | `@go`+`@ui` | 1.5d | 全局/单任务令牌桶上下行限速（误差 <15%）+ Android 仅 Wi-Fi 守卫（切蜂窝自动挂起、回 Wi-Fi 续传）与前端控制面板 | `S7-00` |
| **S7-04** | 📋 `todo` | `@go`+`@ui` | 2d | 跨盘聚合搜索（当前目录/单盘/全盘；原生 `Searcher` + FTS5 `trigram` `file_index_fts` 严格硬隔离私密保险箱）+ `op_log` 批量审计与单条重试面板 | `S7-00`, `S7-02` |
| **S7-05** | 📋 `todo` | `@go`+`@ui`+`@release` | 1.5d | 主密码加密配置迁移包 `.rpbak`（Argon2id + AES-256-GCM 封装与 5 域 Vault 重封）+ 全量门禁 + `v2.1.0` AGPL-3.0 合规发版 | `S7-01`..`S7-04` |

```text
           ┌──▶ S7-01（Android ProxyFD LRU 2d）──────────────┐
S7-00 ✅ ──┼──▶ S7-02（备份 2.0 + 日志清理 2d）──▶ S7-04（跨盘搜索 + op_log 2d）──┼──▶ S7-05（.rpbak 迁移 + v2.1.0 1.5d）
           └──▶ S7-03（限速 + 仅 Wi-Fi 1.5d）────────────────┘
```

---

## 2. 三路并行零冲突白名单矩阵（`S7-01` ∥ `S7-02` ∥ `S7-03`）

`S7-00` 已提前完成所有共享枢纽文件（`core/api/server.go`、`core/platform/android/bridge.go`、`core/xfer/engine.go`）的路由与接口拆分，确保第一波 3 个并行 worktree **代码白名单 0 文件重叠**：

| 并行卡 | Go 后端独占文件 | Android / UI 独占文件 | 注意事项 |
|---|---|---|---|
| **S7-01** | `core/platform/android/proxy_fd.go`<br>`core/platform/android/proxy_fd_test.go` | `android/.../provider/RockPanDocumentsProvider.kt`<br>`android/.../provider/ProxyReadCallback.kt` | 不触碰 `bridge.go` 与 `service/`；可与 `S7-02`、`S7-03` 同时开 3 个 worktree |
| **S7-02** | `core/store/{backup_state,log_prune,backup_state_test}.go`<br>`core/xfer/{backup,backup_scheduler,backup_cron,backup_ignore,backup_v2_test}.go`<br>`core/api/backup_v2_handlers{,_test}.go` | *（纯 Go 核心卡）* | 复用 `engine.go` 预埋的 `backupSched.Start/Stop` 钩子；不触碰 `xfer_handlers.go` 与 `server.go` |
| **S7-03** | `core/xfer/{throttle,throttle_test,engine,chunk_download}.go`<br>`core/api/{throttle_handlers,throttle_handlers_test,xfer_handlers}.go`<br>`core/platform/android/network_bridge{,_test}.go` | `android/.../AndroidManifest.xml`<br>`android/.../service/{NetworkMonitor,CoreKeepAliveService}.kt`<br>`ui/src/{api/client.ts,views/TransfersBackupView.vue,views/SettingsView.vue}` | 通过 `bridge.go` 预接的 `set_network` 与 `throttle.go` 契约工作；**`S7-03` 合入 `main` 后再依次启动 `S7-04` 与 `S7-05`** |

> 说明：`PROGRESS.md` 为收尾汇总文件，并行卡片同时合并回 `main` 时仅 `PROGRESS.md` 需按各自末尾追加行顺序做轻微人工合入，其余源码文件保持严格正交。

---

## 3. 数据库增量迁移 `003_backup_batch_index.sql`

- **`backup_job` 扩展 5 列**：`schedule_cron`、`delete_policy`（`keep` | `mirror`）、`ignore_rules`、`verify_hash`（默认 `1`）、`wifi_only`（默认 `0`）。
- **`backup_state` 表**：按 `(job_id, rel_path)` 持久化本地备份文件快照（`size`/`mtime`/`hash`/`synced_at`）及单文件重试状态（`fail_count`/`last_err`），外键 `ON DELETE CASCADE`。
- **`op_log` 表**：持久化批量维护与备份操作日志（`batch_id`/`op_type`/`src_path`/`dst_path`/`status`/`err_msg`/`ts`），含 `idx_op_log_batch` 与 `idx_op_log_ts`。
- **`probe_log` 清理索引**：`idx_probe_log_ts(ts)`，支撑 30 天（`probe_log`）/ 90 天（`op_log`）自动清理。
- **`file_index_fts` 虚拟表**：FTS5 `tokenize = 'trigram'`（原生支持中文子串索引），写入前硬校验 `VFS.IsEncryptedPath(vfsPath) == false`，严禁加密目录明文入库。

---

## 4. `S7-00` 已冻结的关键跨层契约

### 4.1 REST API 路由（已统一挂入 `core/api/server.go`，未实现卡前返回 `501 Not Implemented`）

| 归属卡 | Method & Path | 处理器函数（独占文件） |
|---|---|---|
| `S7-02` | `GET /api/backups/{id}/state` | `backup_v2_handlers.go#handleGetBackupState` |
| `S7-02` | `GET /api/backups/{id}/failures` | `backup_v2_handlers.go#handleListBackupFailures` |
| `S7-02` | `POST /api/backups/preview-ignore` | `backup_v2_handlers.go#handlePreviewBackupIgnore` |
| `S7-03` | `GET/POST /api/xfer/limits` | `throttle_handlers.go#handleGetXferLimits` / `handleSetXferLimits` |
| `S7-03` | `POST /api/xfer/tasks/{id}/limit` | `throttle_handlers.go#handleSetXferTaskLimit` |
| `S7-03` | `GET/POST /api/xfer/network-policy` | `throttle_handlers.go#handleGetNetworkPolicy` / `handleSetNetworkPolicy` |
| `S7-03` | `POST /api/xfer/network-state` | `throttle_handlers.go#handleReportNetworkState` |
| `S7-04` | `GET /api/search` | `search_oplog_handlers.go#handleCrossDriveSearch` |
| `S7-04` | `POST /api/search/reindex` | `search_oplog_handlers.go#handleSearchReindex` |
| `S7-04` | `GET /api/op-logs` | `search_oplog_handlers.go#handleListOpLogs` |
| `S7-04` | `POST /api/op-logs/{id}/retry` | `search_oplog_handlers.go#handleRetryOpLog` |
| `S7-05` | `POST /api/migration/export` | `migration_handlers.go#handleMigrationExport` |
| `S7-05` | `POST /api/migration/import` | `migration_handlers.go#handleMigrationImport` |

### 4.2 Android JNI 紧凑 JSON 桥（已挂入 `core/platform/android/bridge.go`）

- **`proxy_open`**（`id`）：分配只读 ProxyFD 会话并返回 `handle_id`、回环只读二进制 Range URL、认证头与 `sz`/`m`/`n`。
- **`proxy_release`**（`hid`）：释放句柄引用计数，必要时释放关联缓存状态。
- **`proxy_stats`**（无参）：返回当前块大小、LRU 上限、已占用字节、句柄数与命中/未命中统计。
- **`set_network`**（`net`, `metered`）：推送网络类型变更事件并联动 `xfer.Engine.SetNetworkState`。

### 4.3 `.rpbak` 迁移包需重封的 5 类 Vault 域（`core/vault/migration.go`）

1. `account`：账号凭据表 `credential(account_id)`
2. `crypt`：单盘「私密保险箱」口令信封（`crypt:<mountID>`）
3. `external_rpc`：Aria2 / Motrix JSON-RPC 密钥（`external:rpc_auth`）
4. `lan_gateway`：局域网 WebDAV BasicAuth 凭据
5. `paired_peer`：移动端扫码配对节点凭据（`peer:<peerID>`）

---

## 5. 标准验收命令模板

```powershell
# 并行 worktree（例如 S7-01 / S7-02 / S7-03）初始化子模块后执行单卡验证：
$env:PATH = "E:\Dev\go\bin;$env:PATH"
E:\Dev\go\bin\go.exe run ./tools/verify --whitelist "<当前卡片白名单>"
```
