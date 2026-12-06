# HANDOFF — 会话交接快照

> 覆盖写，不追加。规则见 .agents/rules/handoff.md。

**更新时间**：2026-12-06 23:45
**当前卡**：S2-06  Linux 无头核心 cmd/rockpan-core 与 core/platform/linux 原生 FUSE 挂载
**交接原因**：按用户“每完成一步即 handoff out”节奏，已完成提交 `S2-05`（`57a453a`，VFS Crypt 透明加密视图与分享链接免转存），现交接进入切片 2 收官卡 `S2-06`

## 目标

在不引新依赖、不改数据库 schema 的前提下，补齐 `core/vault` Linux 无头平台密钥封装器、落地 `core/platform/linux` FUSE >4GB 原生挂载与 `/proc/mounts` 残留清理，以及 `cmd/rockpan-core` 无头守护进程与 `linux/amd64`、`linux/arm64` 静态交叉编译验证。

## 已完成（本轮）

- `core/vfs/{crypt.go,crypt_test.go}`：落地 Argon2id + BLAKE2b + 64KiB 分块 AES-256-GCM 透明加密层，支持任意 Range 随机寻址与尾块防截断认证（`57a453a`）
- `core/share/{share.go,quarkuc_share.go,share_test.go}`：落地九盘分享识别、夸克/UC 口令树解析、转存、知情同意门控免转存直链/`curl`/`aria2c` 及 7 天只读临时挂载（`57a453a`）
- `core/api/{crypt_share_handlers.go,server.go,server_test.go}`、`cmd/rockpan/main.go`、`ui/src/views/CryptShareView.vue`：打通桌面端“加密视图与分享免转存”HIG 页面并通过全套门禁与冒烟测试（`57a453a`）
- `docs/cards/S2-06.md`：已创建切片 2 收官卡 `S2-06` 与白名单（复用已有 `cgofuse`，无需引新依赖或改库表）

## 下一步（按顺序执行）

1. 先跑下方验证命令确认基线全绿，阅读 `core/vault/seal_other.go`、`core/platform/windows/winfsp_fs.go` 与 `docs/cards/S2-06.md`。
2. 新建 `core/vault/seal_linux.go` 并将 `core/vault/seal_other.go` 的 build tag 更新为 `//go:build !windows && !linux`：实现面向 Linux 无头环境（NAS/Docker/systemd）的 `0600` 本地密钥文件 AES-256-GCM 封装器，在 `core/vault/vault_test.go` 补齐跨平台测试。
3. 新建 `core/platform/linux/{manager.go,fuse_fs.go,fuse_host_cgo.go,fuse_host_nocgo.go,linux_test.go}`：实现 `/dev/fuse` 与 `fusermount3` 预检、`/proc/mounts` 崩溃残留扫描与 `fusermount3 -uz` 清理、基于 `cgofuse` 的 64 位 >4GB `VFS` FUSE 桥，确保 `CGO_ENABLED=0` 静态交叉编译零报错。
4. 新建 `cmd/rockpan-core/{main.go,main_test.go}` 与 `deploy/{Dockerfile,rockpan-core.service}`：集成九盘驱动、Vault、Store、VFS（含 Crypt 与临时分享恢复）、Xfer、鉴权 WebDAV 网关（默认仅绑定 `127.0.0.1`）与信号优雅卸载。
5. 执行 `S2-06.md` 验收命令验证 `linux/amd64`、`linux/arm64` 静态交叉编译与本机 `--smoke-test`，通过 `tools/verify` 后置 `S2-06.md` 为 `done`、更新 `PROGRESS.md`、重置 `HANDOFF.md` 为骨架并提交。

## 已知问题

- `core/vault/seal_other.go` 当前对所有 `!windows` 平台返回未实现错误，因此 `S2-06` 第 1 步必须先补齐 `seal_linux.go`，否则 `rockpan-core` 在 Linux 无头环境无法初始化 `Vault`。
- 在 Windows PowerShell 中测试交叉编译后，务必清除临时 `GOOS`/`GOARCH`/`CGO_ENABLED` 环境变量，再运行 `tools/verify`。

## 验证命令

```powershell
E:\Dev\go\bin\go.exe run ./tools/verify --whitelist "docs/cards/S2-06.md,HANDOFF.md"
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
| 6 | 白名单守门 | ✅ PASS | 2 个改动文件全部在白名单内 |
```

## 不要做什么

- 严禁修改 `third_party/openlist/**`
- 严禁在 `cmd/rockpan-core` 或 `deploy/` 中默认监听 `0.0.0.0`（会被安全门禁拦截且违反 D-013）
- 严禁未经用户确认引入新第三方依赖或修改数据库 schema
