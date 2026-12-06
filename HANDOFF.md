# HANDOFF — 会话交接快照

> 覆盖写，不追加。规则见 .agents/rules/handoff.md。

**更新时间**：2026-12-06 22:14
**当前卡**：S2-04  分片断点传输与本地→网盘单向备份队列 core/xfer（含 002_xfer.sql 迁移）
**交接原因**：按用户“每完成一步即 handoff out”节奏，已完成提交 `S2-03`（`6b8e38b`，WinFsp 64 位原生盘符后端与无驱动自动回退），现交接进入 `S2-04`

## 目标

新增 SQLite `002_xfer.sql` 迁移并落地 `core/xfer` 并发预算受控的断点传输引擎与本地→网盘单向增量备份队列（D-003 / D-013），接入桌面 UI 任务与备份管理页。

## 已完成（本轮）

- `core/platform/windows/{winfsp_fs.go,winfsp_host_fuse.go,winfsp_host_cgo_fallback.go,manager.go}`：落地 64 位 >4GB 原生文件系统桥、`cgofuse` 挂载宿主与无 WinFsp 机器零报错回退 WebDAV（`6b8e38b`）
- `core/platform/windows/windows_test.go`：通过 5GiB（4.5GiB 高偏移随机读）、顺序/乱序写、本机 `W:` 实盘挂载及纯 Go `CGO_ENABLED=0` 双模式单测（`6b8e38b`）
- `NOTICE`、`go.mod`、`go.sum`、`build/RockPan.exe`：登记 `cgofuse` MIT 许可并重编单文件程序（`6b8e38b`）
- `docs/cards/S2-04.md`：已创建 `S2-04` 任务卡与白名单

## 下一步（按顺序执行）

1. 先只读查看 `core/store/` 现有迁移加载代码（确认 `migrations/*.sql` 自动按版本号顺序执行机制），并在回复中按 `GEMINI.md` 审批规则向用户确认新增数据库迁移 `002_xfer.sql`（`xfer_task`、`xfer_chunk`、`backup_job` 三张表）。
2. 用户确认后新建 `core/store/migrations/002_xfer.sql` 与 `core/store/xfer.go`，补齐 `core/store/store_test.go` 幂等迁移与 `account` 外键级联删除测试。
3. 新建 `core/xfer/{engine.go,backup.go,xfer_test.go}`：实现连接并发预算控制、下载 Range `.part` 断点续传、大文件上传（Idle Timeout 30s，不设短总超时）以及本地目录 → VFS 挂载路径单向增量备份（对比大小与修改时间跳过未变文件，绝不做双向合并）。
4. 新建 `core/api/xfer_handlers.go` 并在 `core/api/server.go`、`cmd/rockpan/main.go` 挂载；新建 `ui/src/views/TransfersBackupView.vue` 接入 `RpSidebar.vue` 与 `App.vue`（保持 0 字面色值/字号）。
5. 运行验证命令重编 `build/RockPan.exe` 并跑隔离 `--smoke-test`，全绿后置 `S2-04.md` 为 `done`、更新 `PROGRESS.md`、重置 `HANDOFF.md` 为骨架并提交。

## 已知问题

- 按 `GEMINI.md` 审批要求，新增数据库 schema（`002_xfer.sql`）必须先经用户确认后再动代码。
- 运行 `--smoke-test` 时请附带 `--gw-addr 127.0.0.1:0 --data-dir <临时目录>`，避免与宿主机可能正在打开的 `RockPan.exe` 抢占 `8730` 端口或生产库锁。

## 验证命令

```powershell
E:\Dev\go\bin\go.exe run ./tools/verify --whitelist "docs/cards/S2-03.md,NOTICE,go.mod,go.sum,core/platform/platform.go,core/platform/windows,core/api/server.go,core/api/qr_sessions.go,PROGRESS.md,HANDOFF.md"
```

## 上次运行结果

```
| # | 检查项 | 结果 | 备注 |
|---|---|---|---|
| 1 | go build & go vet | ✅ PASS | 0 error |
| 2 | go test | ✅ PASS | 通过 (./tools/..., ./core/...) [-race] |
| 3 | 上游边界 (third_party) | ✅ PASS | 无改动 |
| 4 | 凭据与安全扫描 | ✅ PASS | 0 命中（凭据/PAT/TLS/0.0.0.0） |
| 5 | 前端构建与 UI 规范 | ✅ PASS | pnpm build 通过，0 字面色值/字号 |
| 6 | 白名单守门 | ✅ PASS | 13 个改动文件全部在白名单内 |
```

## 不要做什么

- 严禁修改 `third_party/openlist/**`
- 严禁在 `core/xfer` 实现双向同步或冲突合并（违反 D-003）
- 严禁在 `ui/src/**`（除 `tokens.css`）写入任何 `#xxx`、`rgb()`、`rgba()` 或 `px` 字号
