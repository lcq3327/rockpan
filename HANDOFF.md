# HANDOFF — 会话交接快照

> 覆盖写，不追加。规则见 .agents/rules/handoff.md。

**更新时间**：2026-12-07 00:58
**当前卡**：S3-01  五档场景配置引擎（§23）免重挂热切换、Obsidian 兼容压测与一键脱敏诊断包
**交接原因**：按用户“每完成一步即 handoff out”节奏，已完成切片 2 收官卡 `S2-06`（`e241e24`，Linux 无头核心与原生 FUSE 挂载），现规划切片 3 并交接进入首卡 `S3-01`

## 目标

在不引新依赖、不改数据库 schema（复用 `mount.profile` 与 `mount.link_mode` 已有列）的前提下，按设计方案 §23 落地五档场景参数引擎（`stream`/`backup`/`transfer`/`docs`/`obsidian`）及运行期免重挂热切换、补齐 Obsidian 2,500 小文件 `PROPFIND` 与 `If-Match`/`If-None-Match` 压测，并交付一键导出零明文凭据脱敏诊断包 `.zip` 与桌面 HIG 交互。

## 已完成（本轮）

- `core/vault/{seal_linux.go,seal_other.go,vault_test.go}`：落地 Linux 无头 `0600` 平台密钥文件与可选 `/etc/machine-id` 绑定封装器（`e241e24`）
- `core/platform/platform.go`、`core/platform/linux/{manager.go,fuse_fs.go,fuse_host_cgo.go,fuse_host_nocgo.go,linux_test.go}`：落地 `/dev/fuse` 预检、`/proc/mounts` 崩溃残留清理、64 位 >4GB FUSE 桥与无 cgo 静态编译回退（`e241e24`）
- `cmd/rockpan-core/{main.go,main_test.go}`、`deploy/{Dockerfile,rockpan-core.service}`：交付无头核心守护进程，通过 `linux/amd64`、`linux/arm64` 静态交叉编译与本机冒烟验证（`e241e24`）
- `docs/slice-3-plan.md`、`docs/cards/S3-01.md`：已完成切片 3 四卡编排与首卡 `S3-01` 白名单定义

## 下一步（按顺序执行）

1. 先跑下方验证命令确认基线全绿，阅读 `core/vfs/cache.go`、`core/vfs/vfs.go`、`core/gw/server.go` 与 `docs/cards/S3-01.md`。
2. 新建 `core/vfs/profile.go` 并更新 `core/vfs/{cache.go,vfs.go,vfs_test.go}`：补齐 `stream`/`backup`/`transfer`/`docs`/`obsidian` 五档参数表（含 `transfer` 0 缓存、`backup` 5min、`docs` 10min）与运行期免重挂热切换方法 `UpdateMountProfile`。
3. 更新 `core/gw/{server.go,server_test.go}`：`obsidian` 档自动强制 `proxy` 确保携带 `ETag`，补齐 `If-None-Match` 条件判断与 `PROPPATCH` 优雅返回 `501`，新增 2,500 个小文件 `PROPFIND Depth:1` 无 N+1 性能压测单测。
4. 新建 `core/api/diagnostics.go` 并更新 `core/api/{server.go,server_test.go}`、`ui/src/api/client.ts`、`ui/src/views/AccountsMountsView.vue`：实现 `/api/mounts/{id}/profile` 即时切档、`/api/diagnostics/export` 零凭据脱敏诊断包 `.zip` 下载与桌面端 HIG 场景档选择器。
5. 执行 `S3-01.md` 验收命令与 `tools/verify`，通过后置 `S3-01.md` 为 `done`、更新 `PROGRESS.md`、提交并创建 `S3-02` 执行下一次 `handoff out`。

## 已知问题

- `core/vfs/cache.go` 的 `ProfileTTL` 目前将 `backup` 与 `docs` 合并为 `10min`，且尚未对 `transfer` 返回 `0`（不缓存），需在 `S3-01` 按设计方案 §23.2 精确对齐。
- 宿主机 `GOPATH`/`GOCACHE`/`pnpm` 位于沙盒外磁盘（`E:\Dev`），运行 `go` / `pnpm` / `git commit` 时若遇沙盒拒绝访问需申请宿主机执行。

## 验证命令

```powershell
E:\Dev\go\bin\go.exe run ./tools/verify --whitelist "docs/slice-3-plan.md,docs/cards/S3-01.md,HANDOFF.md"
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
| 6 | 白名单守门 | ✅ PASS | 3 个改动文件全部在白名单内 |
```

## 不要做什么

- 严禁修改 `third_party/openlist/**`
- 严禁在诊断包中导出 `credential`、`vault_meta` 或任何未经 `vault.Redact()` 脱敏的敏感字段
- 严禁在 UI 中使用 `#xxx`、`rgb()`、`rgba()` 字面色值或字面 `px` 字号
