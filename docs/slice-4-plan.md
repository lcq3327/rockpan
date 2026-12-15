# 切片 4（V1.1）执行总览（消费级交互升级 + 免敲路径文件浏览 + 二维码直贴 + 本机流 RPC/边下边播）

- **前置里程碑**：
  - 切片 1（`M0-01`～`S1-14`）：五盘多通道登录、Vault 加密保险箱、DAV Class 2 鉴权网关与 Windows 桌面壳闭环；
  - 切片 2（`S2-01`～`S2-06`）：九大网盘全集齐、WinFsp >4GB 原生盘符后端、`core/xfer` 断点续传与单向备份、VFS Crypt 透明加密与分享免转存、Linux 无头守护进程与原生 FUSE 挂载闭环；
  - 切片 3（`S3-01`～`S3-04`）：五档场景配置免重挂热切换、Android SAF `DocumentsProvider` 壳工程与三端 AGPL-3.0 合规发布包全绿（V1 核心闭环）。
- **基线决策**：D-001～D-016（重点遵循 **D-010** 官方接口红线、**D-013** 流式 30s 空闲超时与 **D-016** 本机 HMAC 流桥接及 HIG 容器边界）
- **切片 4 核心目标**：
  1. **消灭手敲路径门槛**：落地应用内只读云端目录树浏览与本地安全目录点选器（`RpFileBrowserSheet`），未装 WinFsp 或临时拉取文件时可直接在页内勾选批量下载/上传；移动端严守 `RpTabBar` ≤ 5 项硬约束；
  2. **剪贴板与二维码即贴即用**：借鉴 `GeZi-downloader`，支持窗口全局 `Ctrl+V` 粘贴分享二维码截图/口令文案及全局拖拽文件进窗自动分流至分享解析或快速上传；
  3. **传输可观测性与边下边播**：补齐实时滑动窗口速率（`speed_bps` / `eta_sec`）、入队前磁盘剩余空间检查、慢连接看门狗自动换连（§9.2）与首尾优先分片「边下边播」模式；
  4. **本机 HMAC 免密流外部生态协同**：利用 `core/gw` 6 小时 HMAC 免密回环流地址一键 JSON-RPC 推送 Aria2 / Motrix 或唤起本地播放器（PotPlayer / VLC / MPV / Android 播放器），根治网盘裸直链缺 `Cookie`/`UA` 报 `403` 的痛点；
  5. **Apple HIG 视觉克制化升级与桌面驻留**：顶栏非打断「灵动状态胶囊」、宽屏三栏 `RpInspector` 详情面板、单行 ≤ 3 要素的 `RpProgressRing` 传输行、取消任务保留/删 `.part` 双态确认及 Windows 原生托盘/迷你网速窗。

---

## 卡片总表（1 张架构拆卡 + 5 张实现卡，粒度 1～1.5 天/卡）

| 卡号 | 角色 | 工期 | 标题 | 核心白名单 | 前置依赖 | 审批提示 |
|---|---|---|---|---|---|---|
| **S4-00** | `@arch` | 0.5d | 切片 4（V1.1）架构边界锁定与五张正交任务卡拆解 | `DECISIONS.md`, `docs/slice-4-plan.md`, `docs/cards/S4-0*.md`, `docs/progress-archive.md`, `PROGRESS.md` | S3-04 | 无代码/依赖变更 |
| **S4-01** | `@go`+`@ui` | 1.5d | 应用内云端文件浏览器、本地安全目录选择器与批量入队 | `core/api/vfs_browser_handlers.go`, `core/api/server*.go`, `ui/src/components/RpFileBrowserSheet.vue`, `ui/src/views/{TransfersBackupView,AccountsMountsView}.vue` | S4-00 | 零新依赖、零 schema 变更 |
| **S4-02** | `@go`+`@ui` | 1d | 分享二维码截图粘贴识别与全局拖拽投放区（Drop Zone） | `go.mod`, `THIRD-PARTY-NOTICES.md`, `core/share/qrcode*.go`, `core/api/crypt_share_handlers.go`, `ui/src/components/RpDropZone.vue`, `ui/src/App.vue`, `ui/src/views/CryptShareView.vue` | S4-01 | **开工前须向用户确认新增 `gozxing`（MIT/Apache-2.0）** |
| **S4-03** | `@go` | 1.5d | 传输引擎实时速率、磁盘空间预检、慢连接看门狗与边下边播调度 | `core/xfer/{metrics,diskspace_windows,diskspace_unix,engine,xfer_test}.go`, `core/api/xfer_handlers.go`, `core/api/server_test.go` | S4-00 | 零新依赖、零破坏性 schema 变更 |
| **S4-04** | `@go`+`@ui` | 1.5d | 本机网关 HMAC 流一键推送 Aria2/Motrix RPC 与外部播放器调起 | `core/api/external_bridge_handlers.go`, `core/api/server*.go`, `ui/src/api/client.ts`, `ui/src/views/{CryptShareView,TransfersBackupView,SettingsView}.vue`, `ui/src/components/RpFileBrowserSheet.vue` | S4-01, S4-03 | 零新依赖；RPC 密钥须入 Vault 脱敏 |
| **S4-05** | `@ui`+`@go` | 1.5d | Apple HIG 交互升级（顶栏灵动胶囊、宽屏 Inspector、环形进度）与桌面托盘驻留 | `ui/design/tokens.*`, `ui/src/components/{RpStatusPill,RpInspector,RpProgressRing,RpSegmented,RpBanner}.vue`, `ui/src/App.vue`, `ui/src/views/{TransfersBackupView,AccountsMountsView}.vue`, `cmd/rockpan/*` | S4-02, S4-03, S4-04 | 严守 `tokens.json` 与 `backdrop-filter` 四处容器限制 |

---

## 推荐开发顺序（一卡一对话）

```text
S4-01（免敲路径浏览选择器） ──▶ S4-02（二维码贴图 + 全局拖拽） ──┐
                                                                ├──▶ S4-05（HIG 灵动胶囊 + Inspector + 环形进度 + 托盘驻留）
S4-03（速率/看门狗/边下边播内核） ──▶ S4-04（HMAC 流 RPC + 播放器） ─┘
```

> 每一张卡建议在**独立的新建对话**中输入 `/card S4-0X` 启动；若单卡中途配额不足，执行 `/handoff out` 落盘后再切新对话 `/handoff in` 续接。
