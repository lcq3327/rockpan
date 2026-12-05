# 切片 1 执行总览（Windows + 五盘 + 挂载 + 极简桌面壳）

- **基线决策**：D-008、D-009、D-010、D-011、D-012、D-013
- **交付定义（Definition of Done）**：双击单文件 `RockPan.exe` 启动，添加并加密保存 **移动云盘（`139Yun`）、联通云盘（`WoPan`）、天翼云盘（`189CloudPC`/`189Cloud`）、百度网盘（`BaiduNetdisk`）、谷歌云盘（`GoogleDrive`，走独立代理）** 五个账号，一键挂为本地盘符，资源管理器可浏览读写、播放器可拖动播放 >1GB 视频，任一驱动故障熔断不影响其余四盘。

---

## 1. 卡片总表（12 张卡，粒度 0.5～2 天）

| 卡号 | 波次 | 角色 | 工期 | 标题 | 核心白名单 | 前置依赖 |
|---|---|---|---|---|---|---|
| **S1-01** | W1 | `@go` | 0.5-1d | Go 模块初始化与跨平台门禁 `tools/verify` | `go.mod`, `tools/verify/**`, `.agents/skills/verify/SKILL.md` | M0-03 |
| **S1-02** | W1 | `@go` | 1-1.5d | Fork 落地 2 处 Hook 与 `rockpanfacade` 导出包 | `third_party/openlist`（指针）, `patches/**`, `NOTICE`, `docs/UPSTREAM.md`, `go.mod` | S1-01 |
| **S1-03** | W1 | `@arch`/`@go` | 1-1.5d | Windows 挂载双方案探针（WebClient+LOCK vs WinFsp） | `cmd/probe-mount/**`, `docs/mount-probe-report.md`, `DECISIONS.md` | S1-01 |
| **S1-04** | W2 | `@go` | 0.5-1d | 统一错误模型 `core/errs` 与日志脱敏基座 `core/logx` | `core/errs/**`, `core/logx/**` | S1-01 |
| **S1-05** | W2 | `@go` | 1-1.5d | 凭据保险箱 `core/vault`（Argon2id + DPAPI + GCM AAD） | `core/vault/**`, `go.mod` | S1-04 |
| **S1-06** | W2 | `@go` | 1-1.5d | SQLite 存储层 `core/store`（纯 Go `modernc` + 迁移器） | `core/store/**`, `go.mod` | S1-04 |
| **S1-07** | W3 | `@go` | 1.5d | 驱动隔离守护 `core/guard` 与 `core/driver` 适配骨架 | `core/guard/**`, `core/driver/*`（根包与 `fakedriver`） | S1-02, S1-05, S1-06 |
| **S1-08** | W3 | `@go` | 1.5d | 移动云盘（`139Yun`）与联通云盘（`WoPan`）适配 + CLI | `core/driver/yun139/**`, `core/driver/wopan/**`, `cmd/rockpan-cli/**` | S1-07 |
| **S1-09** | W3 | `@go` | 1.5d | 天翼云盘（`189CloudPC` 主 + `189Cloud` 备）双驱动适配 | `core/driver/cloud189/**`, `cmd/rockpan-cli/**` | S1-08 |
| **S1-10** | W3 | `@go` | 1.5-2d | 百度网盘与谷歌云盘适配 + 账号级独立代理验证 | `core/driver/baidu/**`, `core/driver/gdrive/**`, `cmd/rockpan-cli/**` | S1-08 |
| **S1-11** | W4 | `@go` | 2d | VFS 缓存/暂存、本机鉴权网关 `core/gw` 与 Windows 挂载闭环 | `core/vfs/**`, `core/gw/**`, `core/platform/**` | S1-03, S1-07 |
| **S1-12** | W4 | `@ui`+`@go` | 2d | HIG 令牌最小集 + Windows WebView2 极简桌面壳 | `ui/**`, `core/api/**`, `cmd/rockpan/**` | S1-09, S1-10, S1-11 |

---

## 2. 依赖拓扑与并行建议

```mermaid
flowchart LR
  S101["S1-01<br/>go.mod + tools/verify"] --> S102["S1-02<br/>Fork Hook + Facade"]
  S101 --> S103["S1-03<br/>Windows 挂载探针"]
  S101 --> S104["S1-04<br/>core/errs + logx"]
  S104 --> S105["S1-05<br/>core/vault"]
  S104 --> S106["S1-06<br/>core/store"]
  S102 --> S107["S1-07<br/>core/guard + driver 骨架"]
  S105 --> S107
  S106 --> S107
  S107 --> S108["S1-08<br/>139Yun + WoPan + CLI"]
  S108 --> S109["S1-09<br/>天翼主备双驱动"]
  S108 --> S110["S1-10<br/>百度 + Google(独立代理)"]
  S103 --> S111["S1-11<br/>VFS + 鉴权网关 + Win 挂载"]
  S107 --> S111
  S109 --> S112["S1-12<br/>Tokens + WebView2 桌面壳"]
  S110 --> S112
  S111 --> S112
```

### 安全并行组合（遵守“最多 3 个 agent、白名单零重叠”硬规矩）

1. **并行组 A（S1-01 完成后）**：`S1-02`（改 fork 与 submodule） ∥ `S1-04`（只写 `core/errs`、`core/logx`） ∥ `S1-03`（如不改 `go.mod` 可用独立 `cmd/probe-mount/go.mod` 并行）
2. **并行组 B（S1-04 完成后，若单线程做 `go get` 则串行加依赖后再并行实现）**：`S1-05`（`core/vault`） ∥ `S1-06`（`core/store`）
3. **并行组 C（S1-07 完成后）**：`S1-08`（五盘 CLI 线） ∥ `S1-11`（VFS + WebDAV/WinFsp 挂载线，基于 `FakeDriver` 开发，不依赖真实网盘账号！）

---

## 3. 开工前必做检查

1. 终端确认 `go version` 输出 **≥ `go1.26.4`**，且 `pwsh -NoProfile -File .\scripts\analyze-deps.ps1 -TryGoBuild` 全绿。
2. 本机终端完成 `gh auth status`（供 `S1-02` 向 `lcq3327/OpenList` 的 `rockpan` 分支推送 2 处 hook 与 `rockpanfacade`）。
3. 准备测试凭据文件（放在 `.gitignore` 忽略的 `.env.local` 中，绝不入库）。
