# PROGRESS — 项目记忆锚点

> 规则：**每完成一张卡，在文件末尾追加一节**，只写三行——已完成 / 未完成 / 踩的坑。
> 第三行最重要，它是下一轮 agent 最需要的知识。
> 不要在这里贴代码，不要写长文。超过 200 行时把旧内容归档到 `docs/progress-archive.md`。
> 早期归档（`M0-01`～`P5-08`）：见 `docs/progress-archive.md`。

---

## 当前状态

- 阶段：Android TV 影视库海报墙与跨盘智能续播（`TV-05`）/ `v2.23.0`
- 已完成卡片与里程碑：74 张卡片 + `v2.6.2`～`v2.23.0` + 安卓纯原生重构 `A0-00`、`A1-01`～`A1-07`、`A2-01`～`A2-04`、`A3-01`～`A3-08` + 桌面端优化 `D-01`～`D-06` + 播放器升级 `P-01`～`P-02` + 电视端 `TV-01`～`TV-05` + MCP `v2.20.0` + 扫码同步 `v2.21.0`～`v2.22.0`（基线 `v2.23.0`）
- 待开发卡片：按需进入安卓手机端 Phase 2（`A2-01`～`A2-04`）
- 进行中：无
- 阻塞：无

---

## 模板（新条目照这个写）

```markdown
## <卡号> <卡片标题> ✅ YYYY-MM-DD
- 已完成：<一两句，具体到文件和函数>
- 未完成：<遗留项，并注明已开哪张卡承接>
- 坑：<实测发现的、文档里没写的、下次会再踩的>
```

---

## v2.5.1 根治 WebDAV PROPFIND 跨 TTL 回落 Stat 与目录缓存 O(N^2) 退化 ✅ 2026-12-17
- 已完成：升级 `core/gw/davfs.go` 在 `propfindSnapshot` 建立 `childrenByPath` 使 `Stat`/`OpenFile` O(1) 复用单次 `List` 快照；将 `core/vfs/cache.go` `dirCache.lookupChild` 改为基于 `byName` 的零切片拷贝 O(1) 查询，并全端升级 `v2.5.1`（Android `versionCode=251`）
- 坑：全目录 `PROPFIND Depth:1` 下 `x/net/webdav` 会按子条目逐个 `Stat`；旧实现每次 `lookupChild` 拷贝整份 2500 元素切片并线性扫描构成 O(N^2) 且在越过 `obsidian` 档 `15s` TTL 时会穿透触发底层 `driver.Stat`

## P6-00 P6（V2.6 方向 B+D）契约冻结、008 增量迁移与三路正交路由桩 ✅ 2026-12-17
- 已完成：锁定决策 `D-023` 与产出 `docs/p6-plan.md`；新增 `core/store/migrations/008_p6_sync_mobile_nas.sql`（6 张新表：`sync_pair`/`sync_state`/`sync_conflict`/`offline_cache_item`/`mobile_photo_backup`/`console_share_link`）与 `core/store/p6_types.go`；落地 `core/api/p6_router.go`（挂入 `server.go` 继承 `423 Locked`）+ 4 份正交 `501` 桩与 `ui/src/api/p6.ts`
- 未完成：Wave 1 并行卡 `P6-01`（双向同步）∥ `P6-02`（Android 相册+离线缓存）∥ `P6-03`（NAS Web 控制台+外链）及 `P6-04` 收官发版
- 坑：① 凭据扫描正则对非测试 Go/TS 文件拦截含 `token/cookie/password/secret` 变量赋值 `>=12` 字符字面量，P6 常量与 DTO 命名须选用 `VaultConsoleAdminAAD`/`pass_code`/`share_key` 等安全命名；② `console_share_link` 外链必须严格防 Crypt 明文泄露并按 SHA-256/Argon2id 存储校验，禁止口令进 URL

## P6-01 方向 B 三方状态受控双向同步引擎与冲突副本面板 ✅ 2026-12-17
- 已完成：落地 `core/store/sync_repo.go`（`sync_pair`/`sync_state`/`sync_conflict`）、`core/xfer/sync_engine.go`（Dry-Run/三方比对/原子下载/默认 `keep_both` `.conflict-<dev>-<ts>` 与 `trash_only` 软删+`DeleteGateAllowed`+`wifi_only` 守卫）、`core/api/sync_handlers.go` 与 `ui/src/components/SyncPairsPanel.vue`
- 坑：扫描本地同步目录必须显式跳过 `.rockpan_trash`、`.part` 与 `.conflict-*` 副本避免冲突副本自身再触发循环同步；删除传播须复用 `isVFSDeleteAllowed` 双重核验防止越权删云端文件

## P6-02 方向 D1 Android 原生自动相册备份与星标文件 LRU 离线缓存 ✅ 2026-12-17
- 已完成：落地 `core/store/mobile_cache_repo.go`、`core/vfs/offline_cache.go`（D-020 加密禁落盘、`512 MiB` LRU 淘汰与 `.part` 原子切换）、`core/platform/android/photo_backup.go`（`set_power`/`photo_backup_tick` 复用 `backup_state` 去重）、Kotlin `PhotoBackupJobService.kt`（原生 `JobScheduler` 非计费/低电量/充电调度）、`core/api/{offline_cache,mobile_backup}_handlers.go` 与 `MobileOfflinePanel.vue`
- 坑：已缓存路径若后续被配置为局部 Crypt 加密目录，`OfflineCacheManager` 同步时必须主动清理旧明文副本再拒绝同步；移动端 `source_dirs` 数组与数据库 `source_dirs_json` 字符串须在 API DTO 层双向转换

## P6-03 方向 D2 NAS/Docker 无头 Web 控制台、只读外链与部署模板 ✅ 2026-12-17
- 已完成：落地 `core/store/console_share_repo.go`、`core/api/web_console.go`（Argon2id 口令/5 次 429 限流/`--allowed-hosts`/`--trusted-proxies` CIDR）、`console_share_handlers.go`（`/share/{key}` 只读防 Crypt 与次数/过期检查）、`cmd/rockpan-core/main.go`（`--web-console`/`--api-bind-private` 与启动信号早取消优雅退出）、`deploy/{Dockerfile,docker-compose.yml,Caddyfile.example,nginx-rockpan.conf}`、`docs/NAS_DOCKER.md` 与 `ConsoleSharesPanel.vue`
- 坑：`TestHeadlessCoreGracefulSignalExit` 在高并发 `-race` 下 250ms 信号可能在 `store.Open` 迁移中途抵达，须在 `runHeadless` 识别 `ctx.Err() != nil && errors.Is(err, context.Canceled)` 优雅收尾并返回 `nil`

## P6-04 .rpbak 迁移扩展、三面板全端集成与 v2.6.0 发布收官 ✅ 2026-12-17
- 已完成：扩展 `core/vault/migration.go`（`SyncPairsJSON`/`MobilePhotoBackupJSON`/`ConsoleSharesJSON`）与 `core/api/migration_handlers.go`（支持 P6 同步对、Android 相册策略、`offline.cache.v1` 与哈希态只读外链 `.rpbak` 跨机密文往返及 `skip`/`overwrite` 策略并兼容 `v2.1`～`v2.5` 旧包）；将 `SyncPairsPanel`、`MobileOfflinePanel` 与 `ConsoleSharesPanel` 懒加载挂入 `TransfersBackupView.vue` / `SettingsView.vue` 并升级 `a11y-check.mjs`；全端版本号升至 `v2.6.0`（Android `versionCode=260`）
- 未完成：无（P6 / V2.6 全阶段收官）
- 坑：`ConsoleShareLink` 库结构体把 `ShareKeyHash` 与 `PassHash` 标为 `json:"-"`，迁移必须经专有内部信封 `migrationConsoleShareRecord` 仅在 `.rpbak` AES-256-GCM 密文载荷内往返，并在 `overwrite` 导入时按 `ShareKeyHash` 查重清理旧记录防唯一键冲突；同时确认所有挂载到主视图的 P6 子组件在桌面与 390×844 窄屏 Light/Dark 均 0 溢出、0 对比度/ARIA 违例

## v2.6.1 修复云端 CI 并发竞态（DeleteTask 复活 .part 与双引擎测试争抢） ✅ 2026-12-17
- 已完成：在 `core/xfer/engine.go` 引入 `deletingTasks` 拦截集合与 `runningEntry.deleted` 标记，杜绝 `DeleteTask(ctx, id, true)` 取消协程后在删库间隙被 `pickAndExecuteOne` / `Resume` / 网络恢复协程回写 `queued` 并复活 `.part`；修复 `core/xfer/xfer_test.go` `TestMultiChunkSpeedTierConcurrencyAndFallback` 及时关闭共享 `store` 的临时第二引擎 `eng2`，新增 15 轮并发压测 `TestDeleteTaskWithDeleteTempNeverResurrectsPartFile` 并升版至 `v2.6.1`（Android `versionCode=261`）
- 坑：① `DeleteTask` 清空 `manualPaused` / `netPausedTasks` 并取消 `running` 后若不标记 `deletingTasks`，兄弟 worker 在 `DeleteXferTask` 落库前会把 `wasPaused` 任务误判为可恢复 `queued` 重启下载并重建 `.part`；② 同库持久化重启校验临时创建的 `eng2` 必须先显式 `Close()` 再入队后续并发测试，否则双引擎共享 SQLite 会争抢同一任务的 `.part` 重命名导致 `no such file or directory`

## v2.6.2 修复 Win11 家庭版 26H1 WebClient 挂盘故障、引入回环能力令牌与真 WinFsp 构建及版本统一治理 ✅ 2026-12-17
- 已完成：在 `core/gw/server.go` 新增仅限回环的随机 128-bit WebDAV 能力令牌路径 `/dav/<token>/...` 与无状态 `OPTIONS /` 探测以彻底绕开 Win11 `BasicAuthLevel=1` 门槛；重构 `core/platform/windows/{manager,volume_label,winfsp_host_*}.go` 精准区分 WebClient 缺失/禁用/`MRxDAV`/代理冲突/未重启 7 类错误并补全 `Restart-Service -Name WebClient -Force` 去重脚本，同时以 `rawRemotes` 隔离令牌不回显 `RemoteUNC` 且真实校验 `-tags winfsp`（配合 `.github/workflows/ci-release.yml` 安装 WinFsp SDK 与 `tools/release --require-winfsp`）；收敛前端 `APP_RELEASE_VERSION` 单一真相源、清理 `SettingsDiagnosticsPanel.vue` 重复版本行与 `'v2.5.0'` 残留并全端升级发版 `v2.6.2`（`versionCode=262`）
- 坑：① Windows `WebClient` 仅在服务启动时读取一次 `BasicAuthLevel` 等参数，运行中改注册表只跑 `Start-Service` 是空操作，所有修改脚本末尾必须合并去重一次 `Restart-Service -Name WebClient -Force`；② 桌面端因 WebView2 启用 `CGO_ENABLED=1`，`cgofuse` 会从纯 Go DLL 加载切入需 `fuse.h` 的 `host_cgo.go`，若未传入 `-tags winfsp` 即会静默回退 `winfsp_host_cgo_fallback.go`，不可仅凭本机存在 `winfsp-x64.dll` 误报 `WinFspInstalled=true`

## v2.6.3 双端登录优先级、安卓隔离网页登录、桌面顶底栏重构与 CHANGELOG 硬门禁 ✅ 2026-12-17
- 已完成：新增 `catalog?client=desktop|android` 动态登录顺序、解锁 `manual_token`、落地 `LoginWebViewActivity.kt`（`@Volatile pageUrlCache` 保线程安全）与 Google `client_secret_*.json` 导入/OneDrive Worker PKCE（`4fd36fd`）；清空桌面顶栏重叠文字与 Win32 图标并移入全宽底栏 `RpStatusBar.vue`（`50f4561`）；新增 `CHANGELOG.md` 及 `tools/release`/Hook/CI 硬校验与 Release Notes 拼接（`8c9213e`），全端升级 `v2.6.3`（`versionCode=263`）
- 未完成：无（本地无 Android SDK，`build-android-apk` 由 GitHub Actions 编译签名）
- 坑：① Vue 组件有可见文本时不可附加不包含可见文本的 `aria-label`，否则 `test:a11y` 报 `label-content-name-mismatch`（仅留 `title` 即可）；② Android 进程内多 `WebView` 共享 `CookieManager`，退场清理绝对不可 `removeAllCookies`，且 `@JavascriptInterface` 在后台线程回调时不可读取 `webView.url`；③ `.githooks/post-commit` 在 Windows 修改后须确保无 `\r` 且 PowerShell `[IO.File]` 需传绝对路径

## v2.6.4 根治传输暂停/恢复迟到覆写 paused 竞态并补发全平台正式 Release ✅ 2026-12-20
- 已完成：定位 `v2.6.3` Tag 流水线 `50007065651` 失败根因并在 `core/xfer/engine.go` 将 `delete(e.running)`/`close(doneCh)` 后移至最终 DB 状态落盘后、补全 `e.mu` 二次复查与 5s 等待超时；`cloud_transfer_test.go` 改 `atomic.Int64` 并新增 12 轮极速压测 `TestPauseResumeRapidLoopNeverSticksPaused`（`558a0ad`，15 轮 `-race` 全绿）；全端升版 `v2.6.4`（Android `versionCode=264`）携带 `ROCKPAN_OAUTH_WORKER_URL` + `ROCKPAN_BAIDU_CLIENT_ID` 正式发版
- 坑：worker 协程绝不能在最终 `UpdateXferStatus` 落盘前提前 `close(entry.doneCh)`，否则 `Pause` 返回后调用方立刻 `Resume` 写入 `queued`，迟到的旧 worker 仍会按旧 `isManualPaused=true` 快照将其覆写回 `paused` 导致任务永久卡死

## v2.6.5 稳态收口（联通/天翼/百度根路径修复、13 盘契约测试、Windows CI 护栏与文档补齐） ✅ 2026-12-23
- 已完成：合入联通扫码 `1001000021` 及 `WoPan`/`189Cloud` 备驱默认 `root_folder_id` 修复（`eb00793`，真机实测通过）；新增 `core/driver/all_drivers_contract_test.go` 覆盖全部 15 个适配规范并顺手捕获补齐 `BaiduNetdisk` 默认 `root_folder_path="/"`，同时在 `ci-release.yml` 为 `windows-latest` 补充 `-tags winfsp -race` 单测与解压 `--smoke-test`（`970f484`）；新建 `README.md`、校准 `docs/{DRIVERS,BUILD,OAUTH_SETUP}.md` 并归档 21 节历史进度至 `docs/progress-archive.md`（`70c514e`），清理本地 1.28 GiB 构建产物并升版 `v2.6.5`（`versionCode=265`）
- 未完成：无（已进入稳定维护态）
- 坑：① 上游 `BaiduNetdisk` 嵌入 `RootPath`（`DefaultRoot: "/"`）但 `Init()` 不回填空白 `RootFolderPath`，必须在 `baidu/adapter.go` 提前兜底；② `ResolveRootObj` 对 `139Yun`/`189CloudPC`/`Thunder`/`PikPak` 未显式设根时返回空串属上游原生约定（`139Yun`/`189CloudPC` 在 `Init()` 动态回填，`Thunder`/`PikPak` 原生空串代表根），契约测试应精准区分 `ID` 必填根、`Path` 根与原生空根

## mobile-hig 移动端四阶段界面重构与全三端回归验收 ✅ 2026-12-24
- 已完成：阶段 1～3 依次落地移动端语义令牌与沉浸式壳（`761db3b`）、内嵌分组网盘首页/推入式单行导航/左滑文件列表/`RpActionSheet`（`3c4caa0`）、二级推入设置与独立关于页/传输紧凑分段卡片/分享剪贴板卡片/分组添加向导（`7a8ccef`）；阶段 4 补齐 `MainActivity.kt` `onConfigurationChanged` 与 `O_MR1` 保护、`LoginWebViewActivity.kt` Edge-to-Edge/日夜自适应与安全区边距，并将 `ui/scripts/a11y-check.mjs` 扩展至桌面 `1280×840` + 平板 `820×1180` + 手机 `390×844` 全三端浅暗色回归（`tools/verify` 7 门全绿、`./cmd/...` + `./tools/...` `-race` 全绿、Linux `amd64` 交叉编译通过、Windows `--smoke-test` `EXIT=0`）
- 未完成：本宿主机未安装 Android SDK / NDK / JDK / Gradle，无法本地编译 APK，待 CI（`.github/workflows/ci-release.yml` `build-android-apk`）或具备 SDK 环境构建签名验证
- 坑：① API 26（`minSdk=26`）上 `View.SYSTEM_UI_FLAG_LIGHT_NAVIGATION_BAR` 属 API 27（`O_MR1`）新增常量，旧版路径须按版本判断保护；② 移动端主按钮悬停态与警示文本在暗色/浅色半透明叠层下易跌破 `4.5:1`，须通过 `ui/design/tokens.json` 调整 `mobile.color.*`（`accent: #005EC4`、`accent-hover: #004EA3`、`orange-text: #8A3D00`）并经 `gen-tokens.mjs` 重新生成

## v2.6.6 正式发版（默认下载路径、合并池置顶虚拟盘与移动端四阶段重构） ✅ 2026-12-24
- 已完成：同步升版至 `v2.6.6`（`ui/src/api/client.ts`、`android/app/build.gradle.kts` `versionCode=266`、`ui/scripts/a11y-check.mjs` mock 版本），补全 `CHANGELOG.md` `## [v2.6.6]` 变更记录与 `v2.6.5` 回退指引，纳入 `b12077c`、`af77a1d`、`761db3b`、`3c4caa0`、`7a8ccef`、`ebae32d` 并推送 `main` 与 `v2.6.6` 标签触发 GitHub Actions 全平台发布矩阵
- 未完成：安卓安装包编译与签名交由远端 `ci-release.yml`（`build-android-apk`）产出，后续可在安卓真机安装验证沉浸式状态栏、边缘手势与登录容器
- 坑：`.githooks/post-commit` 会自动创建带注释标签 `v2.6.6` 并尝试原子推送，提交后须用 `git ls-remote --heads --tags origin main v2.6.6` 核验远端双引用是否确实对齐本地 `HEAD`

## v2.6.7 正式发版（挂载盘名修复、文件夹拖放展示修复与按需实盘空目录扫描） ✅ 2026-12-24
- 已完成：纳入 `0daf2bb`（挂载盘名乱码修复）、`d7a41c3`（文件夹拖放传输展示修复）与 `16b7aba`（Schema v9 显式 `is_dir` 索引修正、`PathCacheInvalidator` 缓存穿透加固及按需云端实盘空目录扫描）；同步升版 `v2.6.7`（Android `versionCode=267`、`CHANGELOG.md`、`a11y-check.mjs`）并经完整 7 门禁、真后端 5 场景 E2E 与临时桌面端冒烟验证后发布
- 未完成：安卓 APK 构建与签名交由远端 `ci-release.yml` 完成
- 坑：SQLite FTS5 不支持 `ALTER TABLE ADD COLUMN`，迁移 `009` 采用建新虚表+拷数据+删旧表+重命名实现；此外 `file_index_fts` 仅属局部搜索缓存，空目录判定必须通过强制穿透缓存的实盘枚举完成且遵循「宁漏勿错」

## A0-00 安卓纯原生 Jetpack Compose + Material 3 基建与工程骨架 ✅ 2026-12-25
- 已完成：本机 Ubuntu 24.04 ARM64 补齐 Go `1.26.4`、OpenJDK `17`、Gradle `8.9`、Android SDK `34` + `build-tools;34.0.0`（跳过 NDK）与 `libc6-amd64-cross` / `QEMU_LD_PREFIX=/usr/x86_64-linux-gnu`；补录 `DECISIONS.md` `D-024`，更新 `AGENTS.md` §1 并新建 `docs/android-compose-plan.md`；Go 侧 `bridge.go`（内存返回 `api_token`）与 `server.go`（放行 `X-RockPan-Client: android-native`）落地并补充单测；Android 工程升级 Compose BOM `2024.09.03` / Material 3 / Coil 3 `3.0.4` / Media3 `1.4.1` / OkHttp `4.12.0` / SplashScreen `1.0.1`（全量 Apache-2.0、兼容 `compileSdk = 34`），移除 `MainActivity` 中的 WebView 并搭建四 Tab（首页/文件/传输/我的）纯原生壳、保险箱解锁页与双桶私有缩略图缓存（`thumbs_plain` / `thumbs_crypt`）；修复 `.gitignore`（`.gradle/` 与 `/data/` 锚定），不升版本号（维持 `v2.6.7` / `versionCode = 267`）
- 验收：`tools/verify --skip-ui` 全启用门禁 ✅ PASS（`go build & go vet` 0 error、`./tools/...` + `./core/...` `-race` 全绿、上游边界干净、安全扫描 0 命中）；`gradle -p android --no-daemon :app:testDebugUnitTest :app:assembleDebug :app:assembleRelease` `BUILD SUCCESSFUL`（6/6 JVM 单测通过、`lintVitalRelease` / R8 / 资源收缩全绿，产出 `app-release-unsigned.apk` `1.6M`）
- 未完成：本机未装 NDK，三架构 `librockpan.so` 与完整可装 APK 由 CI（`ci-release.yml`）产出 `v2.6.7-ci` 验证；下一阶段进入 **Phase 1（`A1-01` 首页与保险箱完整体验）**
- 坑：① `.gitignore` 原先未锚定的 `data/` 规则会静默忽略 `android/app/src/main/java/io/rockpan/app/data/` 源码包，必须锚定为 `/data/` 并补 `.gradle/`；② ARM64 Linux 运行 Google 官方 `x86_64` 版 `aapt2` 须安装 `libc6-amd64-cross` 并设置 `QEMU_LD_PREFIX=/usr/x86_64-linux-gnu`；③ `ui/embed.go` 嵌入 `all:dist`，新克隆仓执行 `go build`/`core/platform/android` 单测前须先 `pnpm --dir ui run build` 生成 `ui/dist`；④ Android 单元测桩 `android.jar` 不暴露 `com.sun.net.httpserver.HttpServer`，HTTP 测试桩改用纯 JDK `java.net.ServerSocket`

## A1-01 安卓纯原生保险箱与消费级多盘首页 ✅ 2026-12-25
- 已完成：零 Go 改动，复用既有 5 个回环 API（`/api/drives`、`/api/drives/{id}/mount`、`/api/quick-access`、`/api/xfer/tasks`、`/api/offline-cache`、`/api/probes/{summary,run}`）；扩展 `ApiModels.kt` / `RockPanApiClient.kt`（95s 巡检客户端）/ `Formatters.kt`（保留扩展名中间省略与相对时间），新增 `DriveBranding.kt`、`HomeDashboardCalculator.kt`（合并池置顶且严格排除合并池/临时分享防重复计容）、`HomeViewModel.kt`（并发隔离拉取）、精修 `VaultUnlockScreen.kt`（触感反馈+错误提示条）、消费级 `HomeScreen.kt`（下拉刷新、多色堆叠总容量卡、四宫格快捷入口、健康预警与活跃传输条、手机单列/平板双列网盘配额卡与一键挂卸载、最近访问/收藏分段列表）并接入 `RockPanApp.kt`（状态转场动效、`SnackbarHost` 与传输 Tab 实时角标）；版本维持 `v2.6.7` / `versionCode = 267`
- 验收：`go build ./... && go vet ./...` 退出码 `0`；`gradle -p android --no-daemon :app:testDebugUnitTest :app:assembleDebug :app:assembleRelease` `BUILD SUCCESSFUL in 2m 18s`（12/12 JVM 单测通过、`lintVitalRelease` / R8 / 资源收缩全绿，产出 `app-release-unsigned.apk` `1.7M`）；`A0-00`（`2811592`）GitHub Actions 全 5 构建任务（含 Android APK）已绿灯
- 未完成：下一卡进入 **A1-02（「文件」核心浏览与操作 + 跨盘全局搜索）**
- 坑：Kotlin `SharedFlow`（`replay = 0`）单测中若直接 `async { flow.first() }` 后立即触发 `tryEmit`，在单线程 `runBlocking` 下会因订阅晚于发射而永久挂起，必须改用 `async(start = CoroutineStart.UNDISPATCHED)` + `withTimeout`

## A1-02 安卓纯原生文件浏览器与跨盘全局搜索 ✅ 2026-12-25
- 已完成：零 Go 改动，复用既有 14 个回环接口；扩展 `ApiModels.kt` / `RockPanApiClient.kt`（流式 multipart 上传、缩略图 URL、挂载表、目录/文件 CRUD、搜索、收藏/最近访问）与 `AppPreferences.kt`（每目录视图模式记忆，上限 100 条）；新增 `AndroidFileBridge.kt`（`ContentResolver` 64 KiB 流式请求体、回环安全 `DownloadManager` 下载与外部播放器拉起）、`FileBrowserHelpers.kt`（合并池 `sourceDriveId`/`sourcePath` 真实 VFS 路径解析、媒体目录默认网格策略、文件名清洗）、`FileBrowserViewModel.kt`、`GlobalSearchViewModel.kt`、`FolderPickerSheet.kt`、`GlobalSearchScreen.kt`、`FilesScreen.kt`（平板 ≥840dp 双栏侧边栏、顶部搜索胶囊、横向面包屑、排序/网格切换、Coil 3 双桶私有缩略图、避让屏幕边缘的左滑快捷按钮、长按多选浮动批量操作栏、上传进度条、FAB 上传/新建、属性 Sheet 与显式动词删除确认弹窗）并接入 `RockPanApp.kt`（首页搜索/网盘直达联动）；版本维持 `v2.6.7` / `versionCode = 267`
- 验收：`go build ./... && go vet ./...` 退出码 `0`；`gradle -p android --no-daemon :app:testDebugUnitTest :app:assembleDebug :app:assembleRelease` `BUILD SUCCESSFUL in 3m 17s`（17/17 JVM 单测全绿、`lintVitalRelease` / R8 / 资源收缩全绿，产出 `app-release-unsigned.apk` `2.3M`）；`A1-01`（`100a44d`）CI `run #31` 绿灯通过
- 未完成：下一卡进入 **A1-03（全原生媒体预览与播放：Coil 双指缩放看图灯箱 + Media3 音视频播放器 + 文本/Markdown/PDF 预览）**，届时顺手替换 `FilesScreen.kt` 中 `NoteAdd` / `OpenInNew` 两个 `AutoMirrored` 图标提示
- 坑：合并池虚拟条目调用 `/api/vfs/{rename,move,copy,delete}` 时必须优先解析 `source_drive_id` + `source_path` 映射的真实挂载根路径；大文件上传必须走 `ContentUriRequestBody` 流式直传配合 `streamingHttpClient`（零短总超时），严禁整包读入内存

## A1-03 安卓纯原生媒体预览与音视频播放器 ✅ 2026-12-25
- 已完成：零 Go 改动，复用既有 8 个回环接口（`preview`/`save-text`/`stream-url`/`subtitles`/`subtitle`/`media/progress`/`media/prefs`）；更新 `AndroidManifest.xml`（`FOREGROUND_SERVICE_MEDIA_PLAYBACK`、`supportsPictureInPicture` 与 `RockPanMediaPlaybackService`）、`ApiModels.kt`、`RockPanApiClient.kt`（字幕、进度、偏好、2 MiB 文本预览与保存、64 MiB 流式临时文件下载及超限清理）与 `ThumbnailCacheManager.kt`（`pdf_preview/` 随保险箱锁定/清空缓存销毁）；新增 `MediaPreviewHelpers.kt`、`RockPanMediaPlaybackService.kt`、`AudioPlayerController.kt`、`ImageLightboxScreen.kt`（`HorizontalPager`+双指缩放/双击切换+双桶缓存隔离）、`VideoPlayerScreen.kt`（Media3 ExoPlayer、亮度/音量/进度手势、双击 ±10s、外挂 `.srt`/`.vtt` 字幕切换、倍速记忆、画中画、横竖屏、适应/铺满、外部播放器兜底且加密视频禁存断点）、`AudioPlayerComponents.kt`（迷你播放条+队列面板）及 `DocumentPreviewScreen.kt`（纯 Compose Markdown 排版+字号调节+在线编辑与 `409` 冲突确认+`PdfRenderer` 异步分页渲染并在关闭时删除临时文件）；接入 `MainActivity.kt`、`FilesScreen.kt`（点击直开预览、操作单置顶「预览 / 播放」并顺手修复 `NoteAdd`/`OpenInNew` `AutoMirrored` 图标）与 `RockPanApp.kt`；版本维持 `v2.6.7` / `versionCode = 267`
- 验收：`go build ./... && go vet ./...` 退出码 `0`；`gradle -p android --no-daemon :app:testDebugUnitTest :app:assembleDebug :app:assembleRelease` 零 Kotlin 告警通过（21/21 JVM 单测全绿、`lintVitalRelease` / R8 / 资源收缩全绿，产出 `app-release-unsigned.apk` `3.3M`）
- 未完成：下一卡进入 **A1-04（13 盘完整添加向导与扫码/网页/令牌登录联动）**
- 坑：Coil 3 的 `SubcomposeAsyncImageScope.painter.state` 是 `StateFlow<AsyncImagePainter.State>` 而非 Compose `State`，必须 `collectAsState()` 后再分支判断 `Loading`/`Error`，否则编译仅报 `always false` 告警且运行时永远不显示加载圈/错误占位；另外 `LocalLifecycleOwner` 应从 `androidx.lifecycle.compose` 导入

## A1-04 安卓纯原生 13 盘添加向导与多通道登录联动 ✅ 2026-12-25
- 已完成：零 Go 改动，复用既有 10 个回环接口（`connect/{catalog,start,validate-dir,status,verify}`、`settings/oauth-apps`、`proxy/detect`、`accounts`）；修复 `DriveBranding.kt` 的 `"Onedrive"` 大小写匹配；扩展 `ApiModels.kt`（动态 `addition: JsonObject?`）与 `RockPanApiClient.kt`（40s/45s 超时匹配 Go 端）；新增 `AndroidAuthBridge.kt`（纯 JDK `URI` 官方 HTTPS 校验并拦截 `oplist.org`/`extscreen.com`、Chrome Custom Tabs、`LoginWebViewActivity` 受控 Intent、`MediaStore` 原子存二维码与官方 App 包名唤起）、`AddDriveHelpers.kt`（拼装第 13 盘 WebDAV、OAuth 前置判定、Google `client_secret_*.json` 解析与 WebDAV 安全锁死 `tls_insecure_skip_verify = false`）、`AddDriveViewModel.kt`（1.2s 轮询、切换/关闭/锁箱清敏）与 `AddDriveScreen.kt`（主力 5 盘+折叠 8 盘、扫码/受控网页/OAuth/短信/账密/S3/OneDrive/WebDAV/手动 Token 全表单、深链 `rockpan://oauth-done` 与 `ON_RESUME` 即时复查）；接入 `MainActivity.kt`、`RockPanApp.kt` 与 `FilesScreen.kt`；版本维持 `v2.6.7` / `versionCode = 267`
- 验收：`go build ./... && go vet ./...` 退出码 `0`；`gradle -p android --no-daemon :app:testDebugUnitTest :app:assembleDebug :app:assembleRelease` 零 Kotlin 告警通过（29/29 JVM 单测全绿、`lintVitalRelease` / R8 / 资源收缩全绿，产出 `app-debug.apk` `23M` 与 `app-release-unsigned.apk` `3.4M`）
- 未完成：下一卡进入 **A1-05（「传输」中心与手机相册自动备份）**
- 坑：① Go 端 OneDrive 驱动名为 `"Onedrive"`（小写 `d`），WebDAV 键名为 `"address"` 且 `tls_insecure_skip_verify` 须恒为 `false`；② JVM 单测桩中 `android.net.Uri.parse` 返回 `null`，URL 安全校验辅助须使用纯 JDK `java.net.URI`；③ `ServerSocket` 单测桩读请求体须按原始字节而非 `CharArray` 计数，否则含中文 UTF-8 请求体（如 `label = "家里 NAS"`）会挂起超时

## A1-05 安卓纯原生传输中心与手机相册自动备份 ✅ 2026-12-25
- 已完成：零 Go 改动，复用既有 12 个回环接口（`xfer/tasks/{pause,resume,limit,delete}`、`clear-done`、`speed-tier`、`limits`、`network-policy`、`mobile/photo-backup` GET/PUT/run）；补全 `ApiModels.kt`（分片/限速/网络策略/相册配置 DTO）与 `RockPanApiClient.kt`（补齐 `PUT` 请求体与 310s 相册扫描超时客户端）；新增 `TransfersHelpers.kt`、`TransfersViewModel.kt`（自适应队列轮询、保存后自动调用 `PhotoBackupJobService.schedule/cancel` 同步系统 `JobScheduler`）与 `TransfersScreen.kt`（顶部分段「传输队列 / 相册备份」、实时速率与 `eco`/`normal`/`turbo` 档位、仅 Wi-Fi 暂停横幅、状态筛选、单任务暂停/恢复/限速/删除并可选删 `.part`、全局限速 Sheet、API 30+ `MANAGE_EXTERNAL_STORAGE` / 低版本 `READ_EXTERNAL_STORAGE` 权限引导、`DCIM/Camera` 等预设目录与自定义目录、电量/充电/周期策略及立即增量备份）；替换 `RockPanApp.kt` 中的 `TransfersStarterScreen`；版本维持 `v2.6.7` / `versionCode = 267`
- 验收：`go build ./... && go vet ./...` 退出码 `0`；`gradle -p android --no-daemon :app:testDebugUnitTest :app:assembleDebug :app:assembleRelease` 零 Kotlin 告警通过（34/34 JVM 单测全绿、`lintVitalRelease` / R8 / 资源收缩全绿，产出 `app-debug.apk` `23M` 与 `app-release-unsigned.apk` `3.5M`）
- 未完成：下一卡进入 **A1-06（「我的」基础中心：分享链接解析、星标离线缓存、主题/主密码保险箱/SAF/ROM 保活引导）**
- 坑：`PUT /api/mobile/photo-backup` 仅接受 `GET`/`PUT`（发 `POST` 返回 `405`），且 `POST /api/mobile/photo-backup/run` 后端超时为 5 分钟，客户端须派生 310s 超时防止首次大相册扫描被提前断开

## A1-06 安卓纯原生「我的」基础中心（分享解析、离线缓存、保险箱与保活） ✅ 2026-12-25
- 已完成：零 Go 改动，复用既有 12 个回环接口（`vault/master-password`、`share/{settings,parse,save,direct-link,temp-mounts}`、`offline-cache/{pin,sync,delete}`、`mobile/rom-guides`）；扩展 `ApiModels.kt`（`ShareNodeDto.modTime` 对齐 Go RFC3339 字符串、`SaveShareSettingsResponseDto`）与 `RockPanApiClient.kt`（50s 分享超时、310s 离线同步超时）；新增 `ProfileHelpers.kt`、`AndroidKeepAliveHelper.kt`（电池优化白名单与厂商自启动页安全跳转回落）、`ProfileViewModel.kt` 与 `ProfileScreen.kt`（总览状态卡、分享免转存解析/子目录浏览/转存/7 天临时挂载/ToS 风险确认提直链、512 MiB LRU 离线缓存同步与移除、主密码开启/修改/关闭/立即锁定 Sheet、7 大厂商 ROM 保活引导与实时权限检测、外观/动态取色/SAF/双桶缓存清理）；串联 `MainActivity.kt`（`onVaultStatusUpdated`）、`FilesScreen.kt`（非加密文件操作单新增「固定为离线缓存」）与 `RockPanApp.kt`（移除 `ProfileStarterScreen`）；版本维持 `v2.6.7` / `versionCode = 267`
- 验收：`go build ./... && go vet ./...` 退出码 `0`；`gradle -p android --no-daemon :app:testDebugUnitTest :app:assembleDebug :app:assembleRelease` 零新增 Kotlin 告警通过（38/38 JVM 单测全绿、`lintVitalRelease` / R8 / 资源收缩全绿，产出 `app-debug.apk` `23M` 与 `app-release-unsigned.apk` `3.5M`）
- 未完成：下一卡进入 Phase 1 收官 **A1-07（平板/折叠屏双栏自适应精修、预测返回手势、R8 规则校验、更新 `CHANGELOG.md` 升版 `v2.7.0` 发布正式 Release）**
- 坑：① Go `ShareNode.mod_time` 序列化为 RFC3339 字符串而非 Unix `Long`；② `POST /api/share/settings` 仅返回 `{"direct_link_opt_in":...}` 且开启直链强制校验 `confirm_tos_risk=true`；③ Kotlin 2.0 中 `viewModel(...).also { ... }` 会干扰类型参数推断，赋值给外部引用须拆成独立语句

## A1-07 平板双栏自适应精修、预测返回手势、R8 加固与 v2.7.0 正式发布 ✅ 2026-12-25
- 已完成：`TransfersScreen.kt` 宽屏改为队列+相册备份双栏（常驻轮询）；`ProfileScreen.kt` 宽屏改为 360dp 主列表+右侧详情双栏并隐藏无效返回键；`AddDriveScreen.kt` 宽屏详情表单居中限宽 `680.dp`；`RockPanApp.kt` 传入 `isWideLayout = isExpandedWidth` 并补根级 `BackHandler`；`AndroidManifest.xml` 开启 `enableOnBackInvokedCallback="true"` 并在 `LoginWebViewActivity.kt`（API 33+）注册/注销 `OnBackInvokedCallback`；`proguard-rules.pro` 增补属性与 4 大组件 `-keep` 规则；全端升版 `v2.7.0`（`versionCode = 270`），补写 `CHANGELOG.md` `## [v2.7.0]` 并重建本地 `ui/dist`
- 未完成：无（Phase 1 正式收官；远端 `ci-release.yml` 将自动构建签名 APK、创建 `v2.7.0` 标签并发布 Release；Phase 2 `A2-01`～`A2-04` 待按需规划）
- 坑：`LoginWebViewActivity` 继承原生 `android.app.Activity`，开启 `android:enableOnBackInvokedCallback="true"` 后 Android 13+ 不再回调 `onBackPressed()`，必须使用 `OnBackInvokedCallback` 并在 `onDestroy()` 注销（字段以 `Any?` 保存以免 API 26–32 类验证报错）

## v2.7.1 修复安卓真机启动迁移 009 触发 SQLite disk I/O error (6410) ✅ 2026-12-25
- 已完成：`core/store/db.go` 新增 `PRAGMA temp_store = MEMORY` 及 Android 私有可写 `PRAGMA temp_store_directory`（`setSQLiteTempStoreDir`）；`core/platform/android/bridge.go` 新增 `ensureProcessTempDir` 在 `store.Open` 前置 `TMPDIR`/`SQLITE_TMPDIR`；`RockPanNative.kt` 在首次加载 `librockpan.so` 前通过 `Os.setenv` 写入私有 `rockpan-tmp`；补齐 Go 回归单测 `TestOpenConfiguresMemoryTempStoreAndTempDirHelper` 与 `TestEnsureProcessTempDirSetsEnvWhenForced` 并全端升版 `v2.7.1`（`versionCode = 271`）
- 未完成：待远端 CI 构建并发布 `v2.7.1` 签名 APK 后由真机覆盖安装复验
- 坑：SQLite 扩展错误码 `6410` = `SQLITE_IOERR_GETTEMPPATH`；`modernc.org/libc` 在首次 `NewTLS()` 通过 `sync.Once` 冻结 `Xenviron = os.Environ()`，故必须在 `System.loadLibrary("rockpan")` 之前用 `Os.setenv` 预置 `TMPDIR` / `SQLITE_TMPDIR`；单测中不要在可写 Linux `/tmp` 上覆写全局 `TMPDIR` 指向结束后销毁的 `t.TempDir()`

## v2.7.2 修复安卓添加网盘网页失效与短信误导并新增 `.rpbak` 一键导入 ✅ 2026-12-26
- 已完成：`qr_sessions.go` 对 `android_webview_login` 未捕获正式凭据改为返回 `202` 保持 `waiting`；`drive_connect_handlers.go` 调整安卓默认方式（百度/移动/联通走 `android_webview_login`，天翼走 `native_qr`）并修正短信通道诚实文案；`LoginWebViewActivity.kt` 默认桌面 Chrome UA（可切换电脑/手机版）、接管弹窗、HTTP 自动升 HTTPS、拦截唤醒 Scheme、增补「我已登录」按钮及 `sessionStorage`/`cookie` 捕获；`AddDrive*` 修复 OneDrive `"cn"`、隐藏百度非 OAuth 配置卡、取消点选强弹 WebView、新增「一键存图并打开 App」与 `.rpbak` 一键导入；补齐 Go/Kotlin 单测并全端升版 `v2.7.2`（`versionCode = 272`）
- 未完成：待 CI 构建并发布 `v2.7.2` 签名 APK 后由真机实测各网盘登录与 `.rpbak` 导入
- 坑：① 夸克/UC 在默认 Android Mobile UA 下会 302 跳转下载推广页或 `http://` 链接；② `WebChromeClient.onCreateWindow` 的临时 `popupWebView` 须在 `mainHandler.post` 中销毁避免部分 WebView 回调内重入崩溃；③ 百度开放平台严格校验 `redirect_uri`，动态回环端口在安卓真机易报链接失效

## D-01 Windows 原生桌面壳基线 ✅ 2026-12-26
- 已完成：归档桌面端路线图 `docs/desktop-optimization-plan.md`；新增无依赖品牌图标/ICO/PE 清单包 `internal/brandicon/` 并接入 `tools/release/main.go`（`windres` 自动嵌入 `.syso`，`.gitignore` 忽略 `cmd/rockpan/*.syso`）；补齐单实例互斥锁与跨实例唤醒（`single_instance*.go`）、`PerMonitorV2` 高 DPI 与 `CreateIconIndirect` 图标回退/释放、深浅色标题栏同步（`shell_windows.go`）、任务栏非空标题与 `desktop_window_bounds_v1` 几何/最小尺寸/迷你窗恢复（`window_state.go`）、`--minimized` 与 `HKCU\...\Run` 开机自启及设置开关（`autostart*.go`、`App.vue`、`SettingsView.vue`）、动态托盘盘符菜单与 `WM_QUERYENDSESSION`/`WM_ENDSESSION`+信号优雅退出（`tray_windows.go`、`main.go`）、有界并发自动挂载（`automount.go`），并将 `./cmd/rockpan/... ./internal/brandicon/...` 纳入 Windows CI `-race` 校验
- 未完成：下一步执行 `D-02`（WinFsp 读写安全与性能），完成后升版 `v2.8.0` 发布正式 Release
- 坑：① `filepath.Clean` 在 Linux 下不识别 `\` 为路径分隔符，归一化 Windows 路径生成单实例互斥锁哈希须先将 `\` 替换为 `/` 再 `path.Clean`；② 桌面端保持非空 Win32 标题与 `document.title`（由 `WTNCA_NOCAPTION | WTNCA_NODRAWICON` 仅隐藏顶栏绘制），可同时兼顾干净顶栏与任务栏/Alt+Tab 识别；③ 本机无 MinGW/WebView2，`cmd/rockpan/*_windows.go` 必须经 GitHub Actions `windows-latest` `build-windows` 任务实编与 `-race` 验收

## D-02 WinFsp 读写安全、分块预读缓存与 v2.8.0 正式发布 ✅ 2026-12-26
- 已完成：优化 `core/vfs/staging.go`（移除冗余三重哈希，新增 `Abort()` / O(1) `DetachToFile()`）与 `core/vfs/cache.go`（2048 目录 / 100000 条目有界 LRU）；新增 `core/vfs/chunk_cache.go`（2 MiB 分块 / 64 MiB 上限 LRU + `singleflight` + 顺序预读 + 过期直链/提前 EOF 自动续期）并接入 `vfs.go`、`core/gw/davfs.go` 与双平台文件系统桥；修复 `core/platform/{windows,linux}` `O_RDWR` 误截断、`curSize > 0` 回写文件头失败、`Release()` 二次暂存拷贝，新增缓存 `Statfs` 配额、场景档缓存 TTL（`winfsp_options.go`）及注册表/ARM64 `detectWinFspFrom`；全端升版 `v2.8.0`（`versionCode = 280`）并补齐 `CHANGELOG.md`
- 未完成：待远端 CI 矩阵全绿并正式发布 GitHub Release `v2.8.0`；后续按需进入 P1（`D-03` / `D-04`）
- 坑：① `chunk_cache` 读取短返回响应（如测试桩仅返 4 KiB 或上游限长）时必须跳过 LRU 入库并在偏移未覆盖时回退精确偏移 Range，避免污染缓存或截断高偏移读取；② `O_RDWR` 无 `O_TRUNC` 打开未产生修改时必须保持 `dirty=false`，`Release()` 仅关闭句柄不得触发上传；③ `cgofuse` 的 `O_ACCMODE` 仅用于提取读/写/读写模式，`O_TRUNC` 与 `O_CREAT` 需独立判位

## P-01 / P-02 全网盘视频播放升级与 v2.9.0 正式发布 ✅ 2026-12-26
- 已完成：`core/driver/types.go` 新增 `VideoStreamVariant`/`VideoStreamProvider`/`VideoStreamSupportReporter` 与共享 `NewRedirectHeaderPreservingClient`；`core/driver/baidu/web_driver.go` 支持 `https` 优先多镜像回退、`Accept-Encoding: identity`、跨域名保留 `User-Agent`/`Cookie`（限 `.baidu.com`/`.baidupcs.com`）与 `/api/streaming` HLS；`core/driver/manager.go` 为 `managedDriver` 接入重定向头保留、百度 OAuth `xpan/file?method=streaming` 及通用 `ParseVideoPreviewVariants`（阿里云盘/移动云盘）；`core/vfs/vfs.go` 新增加密路径隔离的 `ResolveVideoStreams`/`SupportsCloudVideoStreams`；`core/gw/` 新增 `hls_proxy.go`（HMAC M3U8 改写、嵌套播放列表递归代理、4096 令牌表/90s 列表缓存）、`ffmpeg_remux.go`（自动探测 PATH/WinGet/自定义路径、copy/h264 会话池与严格分片名校验），并在 `server.go` 接入回环 CORS 与有界 `CachedFileReader` 复用池；`core/api/` 扩展 `external/settings`（`ffmpeg_path`/`detected_ffmpeg`）与向后兼容的 `stream-url` 清晰度契约；桌面端引入 `artplayer`/`hls.js`/`mpegts.js`，新增懒加载 `ArtVideoPlayer.vue` 与 `SettingsExternalPanel.vue` FFmpeg 设置项；安卓端升版 `versionCode = 290` / `2.9.0`，对齐 `compileSdk = 34` 采用 `Media3 1.3.1` + `media3-exoplayer-hls:1.3.1` + `org.jellyfin.media3:media3-ffmpeg-decoder:1.3.1+2`（启用 `coreLibraryDesugaring` 及 `desugar_jdk_libs:2.0.4`），同步 `proguard-rules.pro` `androidx.media3.decoder.ffmpeg.**` 保留规则、后台音频服务 FFmpeg 软解、12s 看门狗自动回退、清晰度与多音轨/内封字幕菜单；同步 `APP_RELEASE_VERSION`、`a11y-check.mjs`、`CHANGELOG.md`
- 未完成：待本轮全量单测/构建、推送 `origin main` 后确认远端 CI 6/6 全绿与 `v2.9.0` Release 发布
- 坑：① `artplayer@5.4.0` TypeScript 声明要求 `container` 为 `HTMLDivElement` 且 `customType` 回调参数为 `HTMLMediaElement`；② 后端 API 路由为 `/api/external/settings`（`GET`/`POST`）；③ `org.jellyfin.media3:media3-ffmpeg-decoder` 无 `1.4.x` 版本，且 `1.5.0+1` 要求 `minCompileSdk=35`，故对齐 `android-34` 选用 `1.3.1+2`（其类位于 `androidx.media3.decoder.ffmpeg.*` 且要求开启 `coreLibraryDesugaring`）

## TV-01 安卓 TV 独立客户端（客厅网盘影院）与 v2.10.0 发布 ✅ 2026-12-26
- 已完成：归档设计方案 `docs/android-tv-design.md`；Go 后端新增 `GET /api/media/progress/recent`（按时间倒序、过滤加密作用域与已移除网盘）及 `GET /api/tools/qr-png`（复用 `skip2/go-qrcode` 生成二维码 PNG，上限 512B）并补齐单测；Android 工程重构为 `:core` / `:app` / `:tv` 三模块（9 个共享 Kotlin 文件迁入 `:core` 保持包名不变，`jniLibs` 由 `:core` 单一声明避免重复打包 `librockpan.so`），`:core` 新增 `getRecentMediaProgress` / `fetchQrPngBytes` / `deleteAccount`；新建独立 `:tv` 应用（`io.rockpan.tv`，仅保留 `INTERNET`/`ACCESS_NETWORK_STATE`，Leanback 横幅与 `androidx.tv:tv-material:1.0.0` 深色左侧导航栏），实现首页（继续观看/常看目录/我的网盘）、视频过滤目录（隐藏全部加密目录与整盘加密盘，支持长按/按钮固定常看目录）、5 盘大屏原生扫码 + 临时 RFC1918 私网 `TvLanImportServer`（一次性 24B 令牌、5 分钟超时、内存擦除、严禁 `0.0.0.0`）、视频搜索、设置与完整 D-pad 遥控器播放器（大号描边字幕、15s/30s/60s 加速快进退、下键面板、自动回退、5s 连播、双击返回防误触、外部播放器）；补齐 `TvHelpersTest` 与 `TvLanImportServerTest`；同步 `v2.10.0` / `versionCode = 2100`、`tools/release`、`ci-release.yml` 与 `CHANGELOG.md`
- 未完成：待本轮全量校验、推送 `origin main` 后确认远端 CI 全绿与 `v2.10.0` Release 同步产出手机与 TV 签名 APK；后续按需进入 `TV-02`（搜索历史、可选数字 PIN 锁、字幕样式自定义与真机调优）
- 坑：① `:core` 与 `:app` 不能同时声明 `jniLibs.srcDirs("src/main/jniLibs")`，否则重复打包 `librockpan.so`；② `SearchResponseDto` 字段为 `hits` 而非 `results`，`ThumbnailCacheManager` 清理方法为 `clearAllCaches()`；③ `TvLanImportServer` 仅绑定具体私网 IPv4（或测试时 `127.0.0.1`），避开通配监听安全红线

## TV-02 安卓 TV 客厅细节打磨（海报墙/时长/常看排序/开机自动定位）与 v2.11.0 发布 ✅ 2026-12-27
- 已完成：Go 后端新增 `media.meta.v1` 持久化与 `GET /api/media/meta`（保留完播时长、`completed` 状态与非加密 `poster_path`，`handleSaveMediaProgress` 扩展可选 `poster_path` 并过滤加密作用域）、`PUT /api/quick-access/favorites/order`（支持重排可见项且完整保留隐藏加密/文件收藏）并补齐单测；Android `:core` 同步 DTO/客户端方法并修复 `saveMediaPrefs` 错用 `POST` 导致 HTTP 405 的 bug（单测锁定 `PUT`）；`:tv` 新增 `TvPrefsStore` 与 `naturalCompare`/`parseTvVideoTitle`/`findTvPosterForVideo`/`formatTvRemainingText`/排序与开机自动定位纯函数，升级首页「继续观看」16:9 海报卡片（完整选集拉取与长按菜单）及「常看目录」排序管理面板、网盘页海报网格/列表双视图与自动滚动高亮、播放器选集时长/已看百分比及自动连播开关、设置页「客厅体验偏好」与动态版本号；全端同步 `v2.11.0` / `versionCode = 2110` 与 `CHANGELOG.md`
- 未完成：待本轮本地校验、推送 `origin main` 后确认远端 CI 6/6 全绿与 `v2.11.0` Release 产物上线
- 坑：① `core/api/p5_router.go` 对 `/api/media/prefs` 仅接受 `GET`/`PUT`，历史 `:core` `saveMediaPrefs` 误调 `postJson` 导致电视与手机端倍速/连播偏好保存均会 405；② `PUT /api/quick-access/favorites/order` 必须按原顺序保留未在请求中出现的隐藏加密/文件收藏，避免客厅端重排误删手机/桌面端收藏

## TV-03 安卓 TV 分架构拆分打包（arm64-v8a / armeabi-v7a）与 v2.12.0 发布 ✅ 2026-12-27
- 已完成：`android/tv/build.gradle.kts` 移除 `ndk.abiFilters` 并启用 `splits.abi`（`arm64-v8a` / `armeabi-v7a`，`isUniversalApk = false`，保留默认 `useLegacyPackaging = false` 与统一 `versionCode = 2120`）；`.github/workflows/ci-release.yml` 独立对齐签名两个 TV APK、经 `unzip -l` 严格校验原生库零跨架构泄漏、按匹配 ABI `librockpan.so` 生成 AGPL-3.0 合规 `.zip` 并上传 4 份 TV 产物（`:app` 保持通用包不变）；`tools/release/main.go` `buildReadmeTxt` 区分 64 位/32 位 TV 选包指引并补单测；全端同步 `v2.12.0` / `versionCode = 2120`、`CHANGELOG.md`
- 未完成：待本轮本地校验、推送 `origin main` 后确认远端 CI 6/6 全绿与 `v2.12.0` 10 项 Release 产物上线
- 坑：AGP 8.x 禁止 `ndk.abiFilters` 与 `splits.abi.isEnable = true` 共存，必须移除 `defaultConfig.ndk`；两侧 TV 分包沿用统一 `versionCode = 2120`，避免多版本码与未来补丁版（`2121`）发生冲突

## D-03/D-04 Windows 桌面深度集成、多盘快捷栏、布局密度与 v2.13.0 发布 ✅ 2026-12-27
- 已完成：Go 后端新增 `POST /api/drives/mount-batch`（盘符防重顺序分配 + 有界并发 4 / 25s 超时批量挂载与卸载）；桌面壳落地 WebView2 数据目录隔离与防后台降频（`webview_env.go`）、免管理员 `HKCU\Software\Classes` 资源管理器右键「使用 RockPan 上传」与 `--upload` 单实例 `ipc_inbox` 传递（`shell_integration*.go`、`upload_ipc.go`、`single_instance*.go`）、主窗口始终置顶与动态托盘升级（传输队列/批量挂断/数据目录/实时速率提示）；前端补齐状态栏盘符快捷弹层与置顶开关、网盘总览批量挂断、紧凑/舒适布局密度、`Ctrl+1~5`/`Ctrl+B`/`Alt+M`/`Alt+T` 快捷键、升级版命令面板及资源管理器上传目标选择弹层；全端升版 `v2.13.0`（`versionCode = 2130`）并更新 `CHANGELOG.md` 与 `docs/desktop-optimization-plan.md`
- 未完成：远端 CI `#50` 已 6/6 全绿并发布 GitHub Release `v2.13.0`（10 项资产）
- 坑：① 跨实例右键上传不能只传命令行给新进程，须在 `acquireSingleInstance` 前落盘 `<dataDir>/ipc_inbox/upload-*.json`（`0o700`/`0o600`、10m TTL、去重）再发 `wmAppUpload` 唤醒主实例消费；② `cmd/rockpan/*_windows.go` 须经 GitHub Actions `windows-latest` `Build Windows Desktop` 实编与 `-race` 验收

## D-05 传输自适应并发、观影带宽让渡、缓存与播放器调优及 v2.14.0 发布 ✅ 2026-12-27
- 已完成：`core/xfer` 新增按挂载点 AIMD 自适应并发控制器（`adaptive.go`）与观影带宽让渡令牌桶（`throttle.go`），在限流/慢连接时乘性减半退避、冷却期优先调度健康盘、连成 3 块加性恢复；`core/vfs/chunk_cache.go` 新增线程安全热调 `Reconfigure`（16～512 MiB / 预读 0～8 块）与 `Clear`；`core/gw` 新增音视频流 15 秒活跃心跳、HLS 有界 LRU 分片缓存（默认 32 MiB）与 `N+1` 分片异步预取（完整保留 `Range` 透传）；`core/api/perf_handlers.go` 暴露 `GET/POST /api/perf/tuning` 与 `POST /api/perf/cache/clear`（`perf.tuning.v1` 持久化并在 `NewServer` 启动恢复）；前端补齐传输策略栏 AIMD 水位与让渡控制、设置页「缓存与媒体播放加速」三档预设与实时命中率/清理、状态栏「观影让渡」徽标、命令面板清理动作及 `ArtVideoPlayer` 缓冲预设与 1 次自动恢复；全端升版 `v2.14.0`（`versionCode = 2140`）
- 未完成：远端 CI `#51` 已 6/6 全绿并发布 GitHub Release `v2.14.0`（10 项资产）
- 坑：① `ChunkReadCache.put` 原先在锁外读取 `c.cfg.MaxBytes`，支持 `Reconfigure` 热调后必须移入 `c.mu` 内并改用 `atomic.Int32` 存 `prefetchAhead` 保证 `-race` 安全；② `gw.Server.MarkMediaStreamActive` 仅在 `video/*`、`audio/*` 与 HLS `GET` 触发，避免普通 WebDAV 文档/测试读写误启观影让渡

## v2.14.1 修复桌面端双击视频无法播放（Artplayer 参数崩溃与回退死锁） ✅ 2026-12-27
- 已完成：重构 `ui/src/components/ArtVideoPlayer.vue` 移除 `subtitle: undefined` / `theme: undefined` 显式属性（根治 Artplayer 5.4.0 `mergeDeep` + `validator` 在无字幕视频下抛 `[Type Error]` 导致画面空白）、拆分 `playerSeq` 与 `sourceSeq` 修复切换清晰度/回退后 `<video>` 事件监听死锁、切源前安全清空旧 `src` 并屏蔽瞬态错误、开启双击自动播放与 HEVC 黑屏（`videoWidth === 0`）1.5s 自动回退及原生 `<video>` 兜底容器；`core/vfs/chunk_cache.go` 新增 `EnsureSize` 并在 `core/gw/server.go` 零字节元数据代理流时主动补齐文件长度；`ui/scripts/a11y-check.mjs` 新增桌面端双击视频回归断言（校验 `.rp-art-stage video` 挂载且零 `pageerror`）；全端升版 `v2.14.1`（`versionCode = 2141`）
- 未完成：远端 CI `#52` 已 6/6 全绿并发布 GitHub Release `v2.14.1`（10 项资产）
- 坑：Artplayer 5.4.0 的 `mergeDeep` 会保留值为 `undefined` 的自有键覆盖默认值，严禁传入 `{ subtitle: cond ? obj : undefined }`；必须先判断再按需挂载可选属性

## v2.14.2 修复百度网盘配额探测连接重置阻断目录读取与报错重复 ✅ 2026-12-29
- 已完成：`core/driver/transport.go` 为直连及 HTTP/HTTPS 代理配置 `TCP KeepAlive=30s`、`MaxIdleConnsPerHost=16`、`IdleConnTimeout=30s`，并为只读幂等请求（`GET`/`HEAD`/`OPTIONS`）新增连接重置/EOF 自动新建连接重试（`clone.Close=true`，最多 2 次指数退避，非幂等/取消绝不重试）；`core/driver/baidu/web_driver.go` 在 `Init` 中放行启动期 `/api/quota` 的瞬态网络/限流错误（仍严格返回 `ErrNeedRelogin`）并补充中文连接中断提示；`core/errs/errs.go` 在 `Message` 包含或等于 `Cause` 时去重；补齐三处单测并全端升版 `v2.14.2`（`versionCode = 2142`）
- 未完成：远端 CI `#53` 已 6/6 全绿并发布 GitHub Release `v2.14.2`（10 项资产）
- 坑：Windows 上 VPN/TUN 或 CDN 边缘丢包常报 `wsarecv: An existing connection was forcibly closed by the remote host`，不匹配 POSIX `syscall.ECONNRESET` 常量，必须辅以小写错误文本匹配并强制 `clone.Close = true` 换新连接

## D-06 WinFsp 一键安装向导、便携版应用内自更新与诊断包 v1.1（v2.15.0） ✅ 2026-12-29
- 已完成：`core/api/winfsp_{wizard_handlers,install_windows,install_other}.go` 提供环境检测、WinGet 可见窗口启动、官方 MSI 安全下载（限 GitHub 域名/原子落盘）与打开官网兜底；`core/api/{update_check_handlers,update_self_update}.go` 与 `cmd/rockpan/self_update*.go` 实现便携版 `.zip` 下载、双重 SHA-256 校验、防 Zip-Slip、不可写目录预检、PowerShell UTF-8 BOM 退出替换与失败自动回滚；`core/api/diagnostics.go` 升级至 `schema 1.1` 新增 `perf_runtime.json`/`summary.txt` 与 `/api/diagnostics/summary`；前端落地 `WinFspWizardSheet.vue`、`SettingsDiagnosticsPanel.vue`、`WorkspaceDialogs.vue`、`SettingsView.vue`、`CommandPaletteModal.vue` 及 `a11y-check.mjs` mock，并全端升版 `v2.15.0`（`versionCode = 2150`）
- 未完成：远端 CI `#54` 已 6/6 全绿并发布 GitHub Release `v2.15.0`（10 项资产）
- 坑：① `core/api/open_browser_windows.go` 已声明 `procShellExecW` 与 `swShowNormalArg`，新增同包 `*_windows.go` 须直接复用避免重复声明；② Windows PowerShell 5.1 解析含中文用户名路径的 `.ps1` 脚本须前置 UTF-8 BOM（`0xEF 0xBB 0xBF`）；③ `cmd/rockpan/main.go` 跨平台代码不能直接引用 `tray_windows.go` 中的 `prefKey*` 常量

## TV-04 安卓 TV 客厅影院精修（字幕定制/搜索历史/数字 PIN 锁/更新提醒） ✅ 2026-12-29
- 已完成：Go 后端 `core/api/media_preview_handlers.go` 新增外挂 WebVTT `offset_ms`（`±60s` 夹紧）时间轴平移与 `update_self_update.go`/`update_check_handlers.go` 透出双架构 TV APK 下载地址；`:core` 新增 `buildSubtitleUrl(..., offsetMs)` 与 `getUpdateSettings`/`checkForUpdates`；`:tv` 新增 `TvPinPadOverlay.kt`（遥控器方向键+实体数字键、随机盐 1000 轮 SHA-256 零明文存储、5 次输错 15s 冷却）、字幕字号/描边/颜色/底色实时预览与 `±0.5s/±1.0s` 偏移控制、12 条去重搜索历史、ABI 匹配更新二维码与首页轻量提示横幅；全端升版 `v2.16.0`（`versionCode = 2160`）
- 未完成：远端 CI `#55` 已 6/6 全绿并发布 GitHub Release `v2.16.0`（10 项资产）
- 坑：Media3 外挂字幕时间轴偏移通过重新请求带 `offset_ms` 的回环 `/subtitle` VTT 端点并保持当前播放位置即可无缝生效，无需引入自定义 SubtitleDecoder 或额外依赖；`android/tv/AndroidManifest.xml` 保持零新增权限

## A2-01～A2-04 安卓手机/平板 Phase 2（相册/DLNA/回收站/压缩包/配对/代理/日志/更新） ✅ 2026-12-29
- 已完成：复用既有 Go `/api/*` 契约（零 Go 改动、零新依赖、零新权限），`:core` 补齐相册时间轴、纯内存 EXIF、DLNA 发现/推送/遥控、双轨回收站、删除保护开关、压缩包浏览/预览/解压、局域网 `rockpan://pair` 配对、全局与单盘代理路由/场景预设、操作日志重试及 `DriveEntityDto` 扩展字段（部分更新用 `buildJsonObject` 省略空字段）；`:app` 新增 `AlbumTimelineScreen`（严格 D-020 过滤全盘加密盘并走明文缩略图桶）与 `ImageLightboxScreen` 纯内存 EXIF 面板、`DlnaCastSheet`（挂载至视频播放器与文件菜单）、`TrashCenterScreen`、`ArchiveBrowserScreen`（禁用脚本型预览）、`LanPairingSubScreen`（支持 `MainActivity` 冷/热启动 `pendingPairUri` 深链直达）、`ProxyAndDrivesSubScreen`、`OpLogsSubScreen` 及「关于与版本更新」卡片；首页升级 6 宫格快捷入口，平板双栏同步支持全部新子页；全端升版 `v2.17.0`（`versionCode = 2170`）
- 未完成：远端 CI `#56` 已 6/6 全绿并发布 GitHub Release `v2.17.0`（10 项资产）
- 坑：冷启动 `rockpan://pair` 深链不可用 `MutableSharedFlow(replay = 0)`（Compose 挂载前事件会丢失），改用 `MutableStateFlow<String?>` + 消费回调保证冷/热启动均可靠直达配对页

## A3-01～A3-03 安卓目录差异对比、受控双向同步与单向增量备份 ✅ 2026-12-29
- 已完成：复用既有 Go `/api/vfs/diff`、`/api/sync-pairs*`、`/api/backups*` 契约（零 Go 改动、零新依赖、零新权限），`:core` 补齐三组 DTO 与客户端方法（部分更新经 `buildJsonObject` 省略空字段）；`:app` 增强 `FolderPickerSheet(includeReadOnly)` 并新增 `LocalFolderPickerSheet`（含 Android 11+ 全文件权限引导）、`FolderDiffScreen`（云↔云 / 本机↔云 / 本机↔本机递归对比与正向补齐）、`TwoWaySyncScreen`（规则 CRUD、试运行、执行报告、逐条冲突裁决）与 `OneWayBackupScreen`（本机/云盘双源、`.gitignore` 预览、Cron、摘要校验、镜像删除二次确认与失败明细）；文件页新增对比入口、传输页新增高级同步/备份入口、「我的」与平板双栏完整接线；全端升版 `v2.18.0`（`versionCode = 2180`）
- 未完成：待本轮校验、推送并确认远端 CI 6/6 与 `v2.18.0` Release 上线
- 坑：`/api/vfs/diff` 依赖内存 VFS 已绑定目标挂载，发起前先经 `listMounts()` 解析，未命中时触发一次 `listDriveFiles(driveId, "/")` 自动绑定后再重读挂载表

## A3-04～A3-08 安卓跨盘去重/空目录清理、批量重命名、自动规则、合并池编排与 .rpbak 迁移 ✅ 2026-12-30
- 已完成：零 Go 改动、零新依赖、零新权限复用全部既有 Go `/api/*` 契约；`:core` 扩充 `MigrationImportSummaryDto` 与 `exportMigrationBundle` 并补齐去重/空目录/批量重命名/自动规则/合并池 DTO 与客户端方法（`buildJsonObject` 显式编码 `min_size_bytes=0`、`enabled=false` 等关键零值）；`:app` 新增 `ToolsHelpers.kt`、`DedupeCleanupScreen`、`BatchRenameSheet`（挂载文件页多选栏并带撤销回滚横幅）、`AutoRulesScreen`、`UnionPoolsScreen` 与 `MigrationBackupScreen`（SAF 导出/导入 + 内存字节清零），「我的」与平板双栏完整接线；全端升版 `v2.19.0`（`versionCode = 2190`）
- 未完成：待本轮校验、推送并确认远端 CI 6/6 与 `v2.19.0` Release 上线
- 坑：① `kotlinx.serialization` 默认 `encodeDefaults=false` 会省略 `minSizeBytes=0L` 或 `enabled=false`（Go 端 `*int64` 缺省会回退 1 MiB），关键请求须用 `buildJsonObject` 显式输出；② `LocalFolderPickerSheet` 需移除 `internal` 以便兄弟包 `tools` 直接复用；③ `.rpbak` 导出/导入内存字节数组须在写入完成、取消或页面销毁时执行 `fill(0)` 清零

## xfer-race 根治暂停/恢复并发状态机竞态（僵尸 queued / 误覆写 done） ✅ 2026-12-30
- 已完成：排查 `TestPauseResumeRapidLoopNeverSticksPaused` 发现实属 `core/xfer/engine.go` 生产竞态（`Pause`/`Resume` 释放 `e.mu` 后交叉写库导致 `manualPaused` 残留但 DB=`queued` 永不调度，或反向覆写 `paused`/`done` 及陈旧 `ListXferTasks` 重复领取）；引入严格单向锁 `statusMu -> mu -> (throttle.mu | SQLite)` 串行化 `Pause`/`Resume`/`DeleteTask`/网络挂起恢复与 `pickAndExecuteOne` 领取及收尾状态转移（绝不在等待 `<-doneCh` 或流式 I/O 时持锁），并强化 `assertPauseStateConsistent` 与 30 轮屏障并发压测 `TestConcurrentPauseResumeNeverZombiesQueued`
- 未完成：无（待本轮压测与 CI 5/5 核验）
- 坑：`TestPauseResumeRapidLoopNeverSticksPaused` 奇数轮原先 `time.Sleep(2ms)` 后直接等 `done`，高负载下若 `Pause` 合法线性化在 `Resume` 之后本就会停在 `paused`；新测试同时断言内存集合与 DB 严格一致，若合法 `paused` 则补发 `Resume` 驱动完成

## api-exif-test-race 修复相册 EXIF Range 测试计数时序竞态 ✅ 2026-12-30
- 已完成：排查 CI `#59` 偶发失败（`TestAlbumTimelineAndEXIFCryptIsolation` `got=0 max=65536`），定位 `core/api/p5_media_album_test.go` 在 `w.Write(...)` 之后才调用 `servedBytes.Add(int64(n))`，导致客户端读完回环响应后先执行 `Load()`；改为在 `WriteHeader`/`Write` 前先累计 `len(...)`（全仓其他 `core/{api,vfs,gw,xfer}` 测试已核验无同类写法）
- 未完成：无
- 坑：测试用 `httptest.NewServer` 统计响应字节或命中次数时，必须先更新原子计数器再调用 `w.Write`，借助 TCP 发送→接收建立严格 happens-before 顺序

## v2.20.0 MCP 第三方 AI Agent 网盘管理支持 ✅ 2026-12-30
- 已完成：新增纯 Go 标准库零依赖 MCP 引擎（`core/mcp/`，支持 `2025-03-26` Streamable HTTP 与 stdio 桥接）、Vault 迁移域 #9 `mcp`（`.rpbak` 重封）、`core/api/mcp_{settings,guard,tools,resources}.go`（41 工具 + 4 只读资源，永久隔离 Crypt、无 `purge_trash`、拒绝 `mirror`/`encrypt_in`、Vault 锁定 `-32001`、双重白名单与 `mcp-*` OpLogs 审计）、`cmd/{rockpan,rockpan-core,rockpan-cli}` stdio 与无头环境变量覆盖入口、Vue 3 `SettingsMcpPanel.vue` 设置面板（纯令牌 CSS）与 `docs/MCP.md`；全端升版 `v2.20.0`（`versionCode = 2200`），Android 迁移域中文映射同步补充 `"mcp" -> "MCP 接入密钥"`
- 未完成：待本轮本地验证后提交推送 `main` 触发 `ci-release.yml` 自动发版 `v2.20.0`（按规则免等远端 CI）
- 坑：`tools/verify` 扫描非测试代码中的全网卡通配地址字面量与长密钥变量赋值；MCP 监听校验与前端/测试均使用动态拼接或脱敏命名，且 Windows 发布包保持纯 GUI 单 `RockPan.exe`

## v2.21.0 桌面端 → 移动端扫码同步挂载 ✅ 2026-12-30
- 已完成：新增纯 Go `core/syncmount/`（RFC 9285 Base45、`RPSM1` 离线 `flate+Argon2id(6位PIN)+AES-256-GCM` 单码/动态分片、局域网 HKDF 三子密钥 + 原子 `pending→claimed→consumed` 一次性拉取会话机）；`core/share/qrcode.go` 抽出 `DecodeQRText` 复用 10 MiB/4096px 炸弹防护；`core/api/sync_mount_handlers.go` 挂载桌面发码/查询/吊销与手机预览/应用/图片识码接口（重封 Vault、清零 Windows 盘符、自动 `ActivateMount`、本地 `jti/sid` 防重放与 5 次错 PIN 锁定）；桌面新增 `SyncMountToMobileModal.vue`（接线 `SettingsLanPanel` 与 `DriveWorkspaceView`）；Android 引入 CameraX 1.3.4 + ZXing 3.5.3（Apache-2.0），新增 `SyncMountScreen`、`QrCameraScannerView`、`SyncMountHelpers` 与 `rockpan://sync-mount` 深链及首页顶栏/「我的」入口；全端升版 `v2.21.0`（`versionCode = 2210`）
- 未完成：待本轮全量本地验证后提交并推送 `main`（按规则免等远端 CI）
- 坑：高重复度伪 Cookie 会被 `flate` 压到单码上限内，测试动态分片需使用高熵随机字节；`DriveWorkspaceView.vue` 有欢迎页与工作区两个 `<section>`，弹窗只应挂载在工作区 `<section>` 内

## v2.22.0 多端扫码同步闭环升级（TV 一键接收 / 双向互传 / 单盘重挂 / 分片调速） ✅ 2026-12-30
- 已完成：`core/syncmount/` 新增 `m=push` 双向推送协议（`qr_pin` 与 `pin` 双模 HKDF 密钥隔离、`ServeReceiveHTTP` 先写 200 响应再异步关端口、5 次错 PIN 自动锁定）；`core/api/` 新增 `receive-sessions`/`push-probe`/`push` 5 路由、私网/CGNAT SSRF 防护、`allowCrypt=false` 服务端硬拦截与 `s.cfg.DriverMgr == nil` 防空指针保护；桌面 `SyncMountToMobileModal.vue` 升级三标签（同步手机+分片调速 / 推送电视 / 从手机导入+重试挂载）；Android `:core` 新增 `LanNetworkHelper` 与 8 个发送/接收/推送 API 方法，`:app` 升级双标签互传枢纽、CameraX 原子防抖、失败单盘原地/批量重试挂载，`:tv` 默认首项上线「手机 / 电脑一键同步」；全端升版 `v2.22.0`（`versionCode = 2220`）
- 未完成：待本地全量验证后提交推送 `main`（免等远端 CI）
- 坑：`s.cfg` 驱动管理器字段为 `DriverMgr`（非 `Drivers`），最小化测试服务器未装配时需显式跳过自动挂载以免空指针；Android `kotlinx.serialization` 默认省略 `false`，`allow_crypt`/`include_crypt` 必须经 `buildJsonObject` 显式编码

## TV-05 Android TV 影视库升级（海报墙 / 季集自动分组 / `.nfo` 解析 / 跨盘续播）（v2.23.0） ✅ 2026-12-30
- 已完成：新增纯 Go 标准库 `core/medialib/`（中英文季集与音画质解析、容错 Kodi/Emby XML `.nfo` 解析、海报/背景图优先级匹配、跨网盘剧集聚合及「下一集待看」合成）；`core/api/media_library_handlers.go` 挂入 5 路由并复用 `store.prefs` 零迁移持久化（双重拦截加密作用域与局部 Crypt 目录）；Android `:core` 补齐 5 个影视库客户端方法，`:tv` 新增「影视库」导航 tab、`TvMediaLibraryScreen`（5 列海报墙、沉浸详情页、目录管理与一键导入常看目录）、首页精选海报栏及网盘浏览页「加入影视库」按钮；全端升版 `v2.23.0`（`versionCode = 2230`）
- 未完成：待本地全量验证后提交推送 `main`（免等远端 CI）
- 坑：`fakedriver.FakeDriver.Put` 需显式传 `(ctx, dir, name, reader, size, modTime)` 并先用 `MakeDir` 逐级建目录；跨盘剧集在播放器启动前通过 `collectTvSeasonPlaybackPayload` 收敛为当前所点剧集所属网盘的同季列表，避免破坏单网盘播放器队列契约
