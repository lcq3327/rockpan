# HANDOFF — 会话交接快照

> 覆盖写，不追加。规则见 .agents/rules/handoff.md。

**更新时间**：2026-12-06 21:18
**当前卡**：S2-03  Windows WinFsp 可插拔原生盘符后端（自动探测启用，突破 WebClient 4GB 写入限制）
**交接原因**：按用户“完成一步即做手动 handoff out”节奏，已完成提交 `S2-02`（`836394e`，九大网盘全量集齐），现交接进入 `S2-03`

## 目标

引入 MIT 许可的 `github.com/winfsp/cgofuse` 实现 Windows 可插拔 WinFsp 原生盘符后端（已装 WinFsp 时支持 >4GB 原生读写，未装时零报错无缝使用默认 WebDAV 后端）。

## 已完成（本轮）

- `core/driver/aliyundrive/{adapter.go,adapter_test.go}`：接入阿里云盘 `AliyundriveOpen`，执行 D-010 在线刷新门控与日志 JWT 脱敏单测（`836394e`）
- `core/driver/thunder/{adapter.go,adapter_test.go}`：接入迅雷云盘 `Thunder` 与 `ThunderExpert`，支持扫码捕获自动升级与 32 位设备 ID 归一（`836394e`）
- `core/api/*`、`cmd/rockpan/*`、`ui/src/views/AccountsMountsView.vue`、`docs/DRIVERS.md`：桌面九大网盘多通道挂盘集齐并重编 `build/RockPan.exe`（`836394e`）
- `docs/cards/S2-03.md`：已创建 `S2-03` 任务卡与白名单（含新增依赖许可说明）

## 下一步（按顺序执行）

1. 先核实 `github.com/winfsp/cgofuse` 在 Windows 下无 `winfsp-x64.dll` 时的运行时加载机制（`cgofuse` 在 Windows 默认通过 `LoadLibraryW` 动态寻找注册表 `HKLM\SOFTWARE\WOW6432Node\WinFsp\InstallDir`，不会静态链接 DLL 导致启动报错——拉包后读源码确认，并在未装 WinFsp 的当前宿主机实跑 `--smoke-test` 验证！）。注：`GEMINI.md` 规定新增第三方依赖前需在 `/handoff in` 回复中向用户确认。
2. 执行 `E:\Dev\go\bin\go.exe get github.com/winfsp/cgofuse/fuse@latest`，并在 `NOTICE` 补充 `cgofuse`（MIT License）声明。
3. 扩展 `core/platform/platform.go` 的 `MountRequest`（传入只读/读写文件系统接口或 `*vfs.VFS` 适配接口及 `PreferredBackend`），新建 `core/platform/windows/winfsp_fs.go` 将 FUSE `Getattr`/`Readdir`/`Open`/`Read`/`Create`/`Write`/`Release`/`Unlink`/`Rename`/`Mkdir`/`Rmdir` 映射到 `core/vfs.VFS`。
4. 更新 `core/platform/windows/manager.go`：当 `detectWinFsp()` 为真且提供 VFS 桥时优先启动 `fuse.FileSystemHost` 挂载盘符，未安装时自动走现有 `WNetAddConnection2W` WebDAV 挂载；补齐 `core/platform/windows/windows_test.go` 离线单测（直接调用 `winfsp_fs` 方法测试 >4GB 64 位偏移读写与属性映射，不强依赖宿主机安装 WinFsp）。
5. 运行验证命令与 `.\build\RockPan.exe --smoke-test`，全绿后置 `S2-03.md` 为 `done`、追加 `PROGRESS.md`、重置 `HANDOFF.md` 为骨架并提交。

## 已知问题

- 当前宿主机尚未安装 WinFsp（见 `S1-03` 探针报告），因此 `RockPan.exe` 必须在无 `winfsp-x64.dll` 环境下 100% 正常启动并回退 WebDAV 挂载，绝不能引入编译期硬绑定 DLL。
- 沙箱内访问 `E:\Dev\gocache`、`.git/index.lock` 与 `pnpm` 受限，相关命令用独立单条方式执行。

## 验证命令

```powershell
E:\Dev\go\bin\go.exe run ./tools/verify --whitelist "docs/cards/S2-02.md,docs/DRIVERS.md,core/driver/aliyundrive,core/driver/thunder,core/api/qr_sessions.go,core/api/auth_channels.go,core/api/server_test.go,cmd/rockpan/login_helper_windows.go,cmd/rockpan/main.go,cmd/rockpan-cli/main.go,ui/src/views/AccountsMountsView.vue,PROGRESS.md,HANDOFF.md"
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
| 6 | 白名单守门 | ✅ PASS | 15 个改动文件全部在白名单内 |
```

## 不要做什么

- 严禁修改 `third_party/openlist/**`
- 未经用户在 `/handoff in` 确认前不要直接执行 `go get` 引入新依赖（遵守 `GEMINI.md` 审批约定）
- 严禁破坏现有未装 WinFsp 机器上的默认 WebDAV 挂载闭环
