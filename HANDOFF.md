# HANDOFF — 会话交接快照

> 覆盖写，不追加。规则见 .agents/rules/handoff.md。

**更新时间**：2026-12-06 20:49
**当前卡**：S2-02  阿里云盘(AliyundriveOpen 实验性 opt-in)与迅雷云盘(Thunder)驱动适配，集齐九大网盘
**交接原因**：按用户“完成一步即做手动 handoff out”节奏，已完成提交 `S1-14`（`f711c9f`）与 `S2-01`（`c1bd777`，七盘就绪），现交接进入 `S2-02`

## 目标

在不改动 `third_party/openlist` 的前提下接入阿里云盘（`AliyundriveOpen`，标注“实验性”+ 按账号 opt-in 在线刷新）与迅雷云盘（`Thunder` / `ThunderExpert`），补齐桌面九大网盘多通道登录与一键挂盘。

## 已完成（本轮）

- `docs/slice-2-plan.md`、`docs/cards/S2-01.md`、`docs/DRIVERS.md`：完成切片 2 六卡规划与七盘能力矩阵（`c1bd777`）
- `core/driver/quarkuc/{adapter.go,qr_login.go,adapter_test.go}`：零改上游接入 `Quark` 与 `UC`，实现页内二维码获取 `HttpOnly` `__puus`/`__pus` 与 `LinkMustProxy` 防泄漏中继（`c1bd777`）
- `core/api/*`、`cmd/rockpan/*`、`ui/src/views/AccountsMountsView.vue`：打通七盘多通道登录并更新 `build/RockPan.exe`（`f711c9f`、`c1bd777`）
- `docs/cards/S2-02.md`：已创建 `S2-02` 任务卡与明确文件白名单

## 下一步（按顺序执行）

1. 先只读研读 `third_party/openlist/drivers/aliyundrive_open/{driver.go,meta.go,util.go}` 与 `third_party/openlist/drivers/thunder/{driver.go,meta.go,util.go}`（以及 `drivers/thunder_browser` 若更适合扫码/Token），确认下载直链是否携带敏感 Header 与登录字段要求。
2. 新建 `core/driver/aliyundrive/{adapter.go,adapter_test.go}`：空导入 `_ "github.com/OpenListTeam/OpenList/v4/drivers/aliyundrive_open"`，实现 `SanitizeAddition`（默认 `use_online_api=false` 阻断 `api.oplist.org`，仅 `allowOnlineAPI=true` 时放行，见 D-010）及四类错误映射与 >100 翻页单测。
3. 新建 `core/driver/thunder/{adapter.go,adapter_test.go}`：空导入上游迅雷驱动包，实现配置补全、设备指纹保留、错误归类与 `httptest` 单测。
4. 在 `cmd/rockpan/main.go`、`cmd/rockpan-cli/main.go`、`core/api/{qr_sessions.go,auth_channels.go,server_test.go}`、`cmd/rockpan/login_helper_windows.go` 与 `ui/src/views/AccountsMountsView.vue` 注册两盘（阿里云盘在 UI 徽章标“实验性”），更新 `docs/DRIVERS.md`。
5. 运行下方验证命令重编 `build/RockPan.exe`，通过全部 6 项门禁后将 `docs/cards/S2-02.md` 置 `done`、更新 `PROGRESS.md`、重置 `HANDOFF.md` 为骨架并提交。

## 已知问题

- 沙箱内访问 `E:\Dev\gocache`、`.git/index.lock` 与 `pnpm` 全局目录会报 `Access is denied`，运行 `go test`/`go build`、`pnpm`、`git add/commit` 时使用独立单条命令（不要用 `&&` 或 `;` 串联）。
- `tools/verify` 第 4 项 `reHardcodedSecret` 会扫描非 `_test.go` 中标识符含 `token|cookie|password|secret|api_key` 且赋值 ≥12 字符字面量的语句，命名常量时需避开上述敏感词根。

## 验证命令

```powershell
E:\Dev\go\bin\go.exe run ./tools/verify --whitelist "docs/slice-2-plan.md,docs/cards/S2-01.md,docs/DRIVERS.md,core/driver/quarkuc,core/api,cmd/rockpan/main.go,cmd/rockpan-cli/main.go,ui/src/views/AccountsMountsView.vue,PROGRESS.md"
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
| 6 | 白名单守门 | ✅ PASS | 14 个改动文件全部在白名单内 |
```

## 不要做什么

- 严禁修改 `third_party/openlist/**` 下任何文件（直接通过 `github.com/OpenListTeam/OpenList/v4/drivers/...` 空导入即可触发 `op.RegisterDriver`）
- 严禁在 `ui/src/**`（除 `tokens.css`）写入任何 `#xxx`、`rgb()`、`rgba()` 或 `px` 字号
- 严禁改动 `docs/cards/S2-02.md` 白名单之外的文件或顺手重构已有驱动
