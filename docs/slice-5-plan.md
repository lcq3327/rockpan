# 切片 5（V1.2）执行总览（跨端局域网真链路 + 安全探针双闭环 + 多线程分片与轻维护）

- **前置里程碑**：
  - 切片 1～4（`M0-01`～`S4-05`，共 33 张卡）已全量收官，九大网盘、`WinFsp`/WebDAV/FUSE/Android SAF、桌面端 HIG 交互升级与 `v0.4.0` AGPL-3.0 三端发布包均已验证打包。
- **基线决策**：`D-001`～`D-017`（重点遵循 **D-005/§2.2** 局域网 `SOURCE-CODE.txt` 合规、**D-013** 本机回环与可信私网边界、**D-017** 锁定态启动/探针错峰/删除默认关闭护栏）。
- **切片 5 核心目标**：
  1. **跨端局域网 WebDAV 真链路闭环**：桌面端支持一键按私网/Tailscale IP 动态启停可信局域网 WebDAV（根目录自动挂出只读虚拟文件 `SOURCE-CODE.txt`），手机/客户端导入 `rockpan://pair` 后经 `core/driver/webdav` 自动挂入 `VFS`（`/peer-<id>`）直达 SAF 与文件浏览器；
  2. **Vault 主密码与后台探针双安全闭环**：桌面端支持锁定态启动与 HIG 解锁遮罩、设置页启用/改密双因子主密码；激活 `probe_log` 后台错峰巡检协程与连续 3 次失败顶栏预警及天翼自动切备；
  3. **大文件多线程分片与云端轻维护**：激活 `xfer_chunk` 实现 ≥16 MiB 大文件多线程分片 `WriteAt` 共写续传与三档速度倍率，并为 `RpFileBrowserSheet` 补齐新建目录/改名/移动/跨盘复制与默认关闭且需输入确认的删除护栏。

---

## 卡片总表（1 张架构拆卡 + 3 张正交实现卡，零新依赖、零 schema 变更）

| 卡号 | 角色 | 工期 | 标题 | 核心白名单 | 前置依赖 | 审批提示 |
|---|---|---|---|---|---|---|
| **S5-00** | `@arch` | 0.5d | 切片 5（V1.2）架构边界锁定与三张正交任务卡拆解 | `DECISIONS.md`, `docs/slice-5-plan.md`, `docs/cards/S5-0*.md`, `PROGRESS.md` | S4-05 | 无代码/依赖/schema 变更 |
| **S5-01** | `@go`+`@ui` | 1.5d | 局域网 WebDAV 动态开关、AGPL 虚拟 `SOURCE-CODE.txt` 与配对节点挂入 VFS | `core/gw/*`, `core/driver/webdav/*`, `core/api/android_pair_handlers.go`, `core/api/server*.go`, `cmd/rockpan/main.go`, `core/platform/android/bridge.go`, `ui/src/{api/client.ts,views/SettingsView.vue}` | S5-00 | 零新依赖、零 schema 变更；严禁绑定 `0.0.0.0` |
| **S5-02** | `@go`+`@ui` | 1.5d | Vault 主密码锁定态启动/改密 UI 与后台定时健康探针预警（激活 `probe_log`） | `core/driver/probe_scheduler*.go`, `core/api/vault_probe_handlers.go`, `core/api/server*.go`, `cmd/rockpan/main.go`, `ui/src/{api/client.ts,App.vue,views/SettingsView.vue,views/AccountsMountsView.vue}` | S5-00 | 零新依赖、零 schema 变更；明文口令用后即 `WipeBytes` |
| **S5-03** | `@go`+`@ui` | 1.5d | 单大文件多线程分片下载（激活 `xfer_chunk` + 倍率）与云端轻维护（新建/改名/跨盘复制） | `core/xfer/{chunk_download,engine,xfer_test}.go`, `core/api/{xfer_handlers,vfs_browser_handlers,server,server_test}.go`, `ui/src/{api/client.ts,components/RpFileBrowserSheet.vue,views/TransfersBackupView.vue,views/SettingsView.vue}` | S5-00 | 零新依赖、零 schema 变更；云端删除默认关闭 |

---

## 推荐开发顺序与真机验证建议

```text
          ┌──▶ S5-01（局域网 WebDAV 动态开关 + SOURCE-CODE.txt + 配对挂入 VFS）
S5-00 ────┼──▶ S5-02（Vault 锁定态启动/改密 UI + 后台健康探针预警）
          └──▶ S5-03（多线程分片下载 xfer_chunk + 倍率 + 云端轻维护）
```

> - **真机体验前置建议**：开工 `S5-01` 前建议先解压 `dist/RockPan-v0.4.0-windows-amd64.zip` 实测托盘、WinFsp/WebDAV 挂载、边下边播与扫码登录，将真实反馈直接并入对应实现卡或修复卡。
> - **开发纪律**：三张实现卡后端模块正交（仅共用 `core/api/server.go`、`ui/src/api/client.ts` 与 `SettingsView.vue`），推荐**一卡一新对话**顺序执行 `/card S5-0X`，每完成一卡即跑 `tools/verify` 门禁、提交 commit 并手动执行 `/handoff out`。
