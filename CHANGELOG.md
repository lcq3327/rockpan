# RockPan 变更记录（Changelog）

本文件按 [Keep a Changelog](https://keepachangelog.com/zh-CN/1.1.0/) 规范维护，作为每次正式发版前的**硬性门禁校验依据**（由 `tools/release`、`.githooks/post-commit` 与 GitHub Actions `ci-release.yml` 强制核验）与 GitHub Release Notes 正文来源。

> **快速回退指引**
> - 查看已发布标签：`git tag -l --sort=-v:refname`
> - 回退到指定版本（新建安全回退分支或检出源码）：`git checkout <tag>`
> - 在 `main` 上撤销某次版本提交（保留历史可追溯）：`git revert --no-commit <bad-commit>..HEAD && git commit -m "revert: rollback to <tag>"`
> - 二进制直接回退：前往对应版本的 GitHub Release（`https://github.com/lcq3327/rockpan/releases/tag/<tag>`）下载上一稳定版本归档并核对 `SHA256SUMS.txt`；数据库升级均为向后兼容增量迁移，跨大版本降级前请优先导出 `.rpbak` 安全备份。

---

## [v2.6.5] - 2026-12-23

- **关联提交**：`eb00793`（联通扫码与默认根 ID 修复，已真机实测通过）、`970f484`（13 盘统一契约测试、百度默认根路径兜底与 Windows CI 验证）、`70c514e`（新增 `README.md`、校准文档与归档 `PROGRESS.md`）。
- **影响范围**：联通/天翼备用/百度驱动适配（`core/driver/{wopan,cloud189,baidu}`）、连接向导提示文案（`core/api/{qr_sessions,drive_connect_handlers}.go`）、全驱动契约测试（`core/driver/all_drivers_contract_test.go`）、CI 流水线（`.github/workflows/ci-release.yml`）、项目与用户文档（`README.md`、`docs/{DRIVERS,BUILD,OAUTH_SETUP,progress-archive}.md`、`PROGRESS.md`）。

### Fixed
- **修复联通云盘扫码后手机 App 闪退与挂载空目录（`eb00793`）**：
  - 将 `core/driver/wopan/qr_login.go` 的 `woPanQRClientID` 修正为 `pan.wo.cn` 官方 Web/PC 端 `"1001000021"` 并补充 `X-YP-Access-Token` 请求头，同步更新向导扫码提示。
  - 在 `core/driver/wopan/adapter.go` 将空白或 `"/"` 的 `root_folder_id` 兜底归一化为 `"0"`；在 `core/driver/cloud189/adapter.go` 的 `SanitizeBackup` 中将 `189Cloud` 备用驱动默认 `root_folder_id` 兜底归一化为 `"-11"`（保留 `189CloudPC` 家庭云原逻辑）。
- **补齐百度网盘默认 `root_folder_path = "/"` 兜底（`970f484`）**：由 13 盘统一契约测试发现上游 `BaiduNetdisk` 的 `Init()` 不会回填空白 `RootFolderPath`，已在 `core/driver/baidu/adapter.go` 对缺省/空白路径统一归一化为 `"/"`（并对显式子目录做 `stdpath.Clean("/" + ...)` 规范化，OAuth 与 `web_cookie` 双模式通用）。

### Added
- **全 13 盘（15 个适配规范）统一驱动契约回归测试（`970f484`）**：新增 `core/driver/all_drivers_contract_test.go`，统一校验 `LookupAdapter`、`DefaultLinkPolicy`、`FallbackDomains`、非法 JSON/空对象拦截、安全硬锁（`download_api="official"`、`use_online_api=false`、`skip_verification=false`、`tls_insecure_skip_verify=false`、`enable_direct_upload=false`）、默认根目录与 `ResolveRootObj` 及错误映射。
- **补齐 Windows CI 真实测试与冒烟验签（`970f484`）**：`.github/workflows/ci-release.yml` 的 `build-windows-desktop` job 新增 `-tags winfsp -race` 定向单测（`./core/platform/windows/... ./core/gw/...`）以及解压发布包执行 `RockPan.exe --smoke-test`（核验 `EXIT=0`、`RockPan SmokeOK` 与 `GatewayReady=true`）。
- **项目门面文档补齐（`70c514e`）**：新增根目录 `README.md`；校准 `docs/DRIVERS.md`（同步真实 `DefaultLinkPolicy`、双端登录优先级与安全兜底）、`docs/BUILD.md` 与 `docs/OAUTH_SETUP.md`（补齐 OneDrive 与 GitHub Actions Secrets 自动注入），并将 `PROGRESS.md` 早期 21 节记录归档至 `docs/progress-archive.md`。

### 兼容性与回退指引
- 数据与凭据格式完全兼容 `v2.6.4`，无需数据库迁移；旧联通/百度账号重启或重新挂载时将自动通过 `SanitizeAddition` 补齐默认根目录。
- 源码回退：`git checkout v2.6.4`（上一稳定发布基线 `0812084`）。
- 产物回退：前往 `https://github.com/lcq3327/rockpan/releases/tag/v2.6.4` 下载对应平台归档包。

---

## [v2.6.4] - 2026-12-20

- **关联修复提交**：`558a0ad`（同时完整包含 `v2.6.3` 全部 6 项真机体验优化及 Cloudflare Worker 百度 OAuth 注入构建）。
- **影响范围**：传输调度引擎（`core/xfer/engine.go`）、跨盘大文件暂停恢复测试（`core/xfer/cloud_transfer_test.go`）、发布版本元数据（`ui/src/api/client.ts`、`android/app/build.gradle.kts`、`ui/scripts/a11y-check.mjs`）。

### Fixed
- **根治传输任务暂停/恢复并发竞态（修复 `v2.6.3` Tag 发布流水线 `50007065651` 失败根因）**：
  - `core/xfer/engine.go`：将 `entry` 从 `e.running` 移除与 `close(entry.doneCh)` 后移至 worker 最终 SQLite 状态落盘完成之后；在启动置 `running` 前、收尾决定目标状态前与 `Pause` 等待返回后均在 `e.mu` 下复查最新的 `manualPaused` / `netPausedTasks` / `deletingTasks` 状态，并将 `Pause` / `Resume` 等待 `doneCh` 超时统一放宽至 `5s`，彻底消除旧协程迟到将 `"queued"` 覆写回 `"paused"` 导致任务卡死的隐患。
  - `core/xfer/cloud_transfer_test.go`：将 `slowDownloadDriver.delayNanos` 改为 `atomic.Int64` 消除测试数据竞态，并新增 12 轮串行与并发交错暂停/恢复压测 `TestPauseResumeRapidLoopNeverSticksPaused`。

### Added
- **正式发布 `v2.6.3` 累积改进 + Cloudflare Worker 私有 OAuth 构建**：本版为 `v2.6.2` 之后首个全平台正式 Release，统一携带 `v2.6.3` 的双端动态登录优先级、安卓隔离官方网页登录、Google/OneDrive 易用化改造、桌面顶底栏重构、`CHANGELOG.md` 硬门禁，以及仓库新配置的 `ROCKPAN_OAUTH_WORKER_URL`（`https://rock.5500.ltd`）+ `ROCKPAN_BAIDU_CLIENT_ID` 零私钥云端换码注入。

### 兼容性与回退指引
- 数据与凭据格式完全兼容 `v2.6.2` / `v2.6.3`，无需数据库迁移。
- 源码回退：`git checkout v2.6.2`（前一已发布全绿正式 Release：`fe6a7ba`）；或仅回退本次修复提交：`git revert 558a0ad`。
- 产物回退：前往 `https://github.com/lcq3327/rockpan/releases/tag/v2.6.2` 下载对应平台归档包。

---

## [v2.6.3] - 2026-12-17

- **关联模块提交**：Module 1 `4fd36fd`、Module 2 `50f4561`、Module 3 `8c9213e`
- **影响范围**：双端连接引导与 OAuth 架构（`core/auth`、`core/driver/onedrive`、`core/api`、`deploy/oauth-worker`、`ui/src/api/client.ts`、`AddDriveSheet.vue`）、Android 原生 WebView 登录与相册/App 桥（`MainActivity.kt`、`LoginWebViewActivity.kt`、`AndroidManifest.xml`）、桌面窗口边框与全局底栏（`cmd/rockpan/{main,webview_windows}.go`、`ui/src/App.vue`、`RpSidebar.vue`、`RpStatusBar.vue`、`DrivePane.vue`）、发版与变更记录门禁（`CHANGELOG.md`、`tools/release`、`.githooks/post-commit`、`.github/workflows/ci-release.yml`）。

### Added
- **双端差异化默认登录优先级与全方式切换**：`GET /api/drives/connect/catalog?client=desktop|android` 按设备形态排序连接方式（桌面端默认扫码/网页授权，手机端默认浏览器 OAuth / 应用内隔离官方 HTTPS WebView 登录 / 短信密码，其次扫码与手动凭据），并解除 `manual_token` 的开发者模式锁定，全端支持粘贴 Token/Cookie 或 JSON 兜底及所有可用方式一键切换。
- **安卓隔离官方网页登录与扫码辅助**：新增 `LoginWebViewActivity.kt` 在应用内隔离沙箱中加载网盘官方 HTTPS 登录页并在登录完成后自动捕获回传凭据；扫码页在安卓端新增「保存二维码到相册」与「打开对应网盘 App」快捷按钮。
- **Google Drive & OneDrive 易用化改造**：
  - 扩充 Cloudflare Worker 与构建期私有 OAuth 注入支持 OneDrive（含 `global`/`cn`/`us`/`de` 区域选择，Zero-Secret 源码策略）。
  - 手机/桌面添盘界面支持直接选取导入 Google `client_secret_*.json` 自动填表，并提供 `.rpbak` 备份/设备配对跨端一键迁移引导，降低无电脑操作门槛。
- **全宽底部全局状态栏**：新增 `RpStatusBar.vue`，将原侧栏左下角悬浮网速胶囊搬迁至桌面/平板窗口底部全宽状态栏，集中展示实时上下行速率、活跃任务数、健康预警、挂载环境诊断、已挂载盘数、驱动后端（WinFsp/WebDAV/FUSE）、迷你悬浮窗切换与保险箱锁（手机端保持底部 4 Tab 导航）。
- **发版前变更记录硬门禁**：新增 `CHANGELOG.md` 并在 `tools/release`（`ValidateChangelogEntry` / `--check-changelog` / `--extract-changelog`）、`.githooks/post-commit` 与 GitHub Actions `ci-release.yml`（同时自动拼接 `CHANGELOG.md + patches/SUMMARY.md` 至 GitHub Release 正文）中强制拦截缺漏记录的发版。

### Changed
- **清理桌面顶边框重复标题**：桌面主窗口传入空标题并调用 Win32 `uxtheme!SetWindowThemeAttribute`（`WTNCA_NODRAWCAPTION | WTNCA_NODRAWICON`），移除顶边框内与侧栏 `RockPan + 版本号` 重叠的标题文字与图标，完整保留原生窗口边框、系统托盘版本提示及常规浏览器标签页标题；同时将 `DrivePane.vue` 单栏状态条样式轻量化以适配分屏与全局底栏协同视觉。

### 兼容性与回退指引
- 数据与凭据格式完全兼容 `v2.6.2`，无需数据库迁移；若需快速回退至上一稳定版 `v2.6.2`（提交 `fe6a7ba`）：
  - 源码回退：`git checkout v2.6.2`（或 `git revert --no-commit fe6a7ba..HEAD` 后重新提交）
  - 产物回退：前往 `https://github.com/lcq3327/rockpan/releases/tag/v2.6.2` 下载对应平台归档包。

---

## [v2.6.2] - 2026-12-17

- **基线提交**：`fe6a7ba`
- **影响范围**：Windows 桌面端挂载引擎（`core/platform/windows`）、本地 WebDAV 网关（`core/gw`）、UI 版本治理与诊断面板（`ui/src/api/client.ts`、`SettingsDiagnosticsPanel.vue`）、发版工具与 CI 流水线（`tools/release`、`.github/workflows/ci-release.yml`）。

### Fixed
- 修复 Windows 11 家庭版（26H1）环境下执行 `Start-Service WebClient` 后仍无法挂载本地盘符的问题：
  - 在 `core/gw/server.go` 引入仅限本机回环的随机 128-bit 能力令牌路径 `/dav/<token>/...` 与无状态 `OPTIONS /` 快速探活，彻底绕过 Win11 家庭版 `BasicAuthLevel=1` 对未认证 HTTP 基本认证挂载的拦截，并用 `rawRemotes` 隔离映射命令，避免令牌泄露到回显 `RemoteUNC`。
  - 重构 `core/platform/windows/{manager,volume_label,winfsp_host_*}.go`，精准识别 `WebClient` 缺失/禁用、`MRxDAV` 异常、代理冲突、参数修改未重启服务等 7 类故障，修复修改注册表后未重启服务的失效脚本（合并去重执行 `Restart-Service -Name WebClient -Force`）。
- 修正 CI 与本地桌面端构建中的 `WinFsp` CGO 条件编译漏传问题：桌面端启用 `-tags winfsp` 真实链接 `fuse.h`，`.github/workflows/ci-release.yml` 自动安装 WinFsp SDK 并通过 `tools/release --require-winfsp` 强校验。
- 收敛前端版本常量至单一真相源 `APP_RELEASE_VERSION`，清理诊断面板中的重复版本展示与 `'v2.5.0'` 残留字样。

### 回退指引
- 若 `v2.6.2` 在特定环境存在兼容问题，可回退至上一版本 `v2.6.1`（提交 `111d824`）：
  `git checkout v2.6.1` 或访问 `https://github.com/lcq3327/rockpan/releases/tag/v2.6.1`

---

## [v2.6.1] - 2026-12-17

- **基线提交**：`111d824`
- **影响范围**：传输调度引擎（`core/xfer/engine.go`）与并发单测套件（`core/xfer/xfer_test.go`）。

### Fixed
- 修复 `DeleteTask(ctx, id, true)` 在取消传输协程与删除数据库记录的窗口期内，被兄弟调度器或网络恢复协程误判为可恢复任务从而回写 `queued` 并复活 `.part` 临时文件的竞态缺陷（新增 `deletingTasks` 拦截集合与 `runningEntry.deleted` 状态标记）。
- 修复 `TestMultiChunkSpeedTierConcurrencyAndFallback` 中临时恢复引擎 `eng2` 未先关闭导致双引擎争抢同一 SQLite 任务与 `.part` 重命名报错的测试缺陷，并补充 15 轮并发删除压测 `TestDeleteTaskWithDeleteTempNeverResurrectsPartFile`。

### 回退指引
- 回退至 `v2.6.0`（提交 `0878d8a`）：`git checkout v2.6.0`

---

## [v2.6.0] - 2026-12-17

- **基线提交**：`0878d8a`
- **影响范围**：核心存储与迁移（`008_p6_sync_mobile_nas.sql`、`.rpbak` 迁移包）、双向同步引擎（`core/xfer/sync_engine.go`）、Android 壳与后台相册备份（`PhotoBackupJobService.kt`、`core/vfs/offline_cache.go`）、无头 NAS/Docker 控制台与外链（`cmd/rockpan-core`、`core/api/web_console.go`、`deploy/`）、UI 三大协同面板。

### Added
- **方向 B 三方受控双向同步**：新增增量同步引擎、Dry-Run 预检与冲突副本面板（`SyncPairsPanel.vue`），支持 `.conflict-<dev>-<ts>` 双保留与受控软删回收站联动。
- **方向 D1 Android 自动相册备份与离线缓存**：新增 `JobScheduler` Wi-Fi / 充电后台相册去重备份，及 `512 MiB` 星标文件有界 LRU 离线缓存（遵循 `D-020` 加密目录禁明文落盘）。
- **方向 D2 NAS/Docker 无头 Web 控制台与只读外链**：新增 `--web-console`、`--allowed-hosts`、`--trusted-proxies`（CIDR）、Argon2id 密码与次数限流外链 `/share/{key}` 及 Docker/Nginx/Caddy 部署模板。
- **跨端迁移与全端集成**：`.rpbak` 迁移包全面支持 P6 同步对、相册备份、离线缓存策略与哈希态只读外链，并完成桌面/窄屏全量 Light/Dark 无障碍验收。

### 回退指引
- 回退至 `v2.5.1`（提交 `2cb6c15`）：`git checkout v2.5.1`
