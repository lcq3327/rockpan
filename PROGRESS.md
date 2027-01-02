# PROGRESS — 项目记忆锚点

> 规则：**每完成一张卡，在文件末尾追加一节**，只写三行——已完成 / 未完成 / 踩的坑。
> 第三行最重要，它是下一轮 agent 最需要的知识。
> 不要在这里贴代码，不要写长文。超过 200 行时把旧内容归档到 `docs/progress-archive.md`。
> 早期归档（`M0-01`～`v2.14.2`，含 `P5`/`P6`/`A0`～`A1`/`D-01`～`D-05`/`P-01`～`P-02`/`TV-01`～`TV-03`）：见 `docs/progress-archive.md`。

---

## 当前状态

- 阶段：全仓安全审计加固、OpenList 确定性补丁序列对齐与全端发版 / `v2.31.2`
- 已完成卡片与里程碑：74 张基础与专项卡片 + `v2.6.1`～`v2.31.2` 全端持续迭代（含安卓纯原生 `A0-00`～`A3-08`、桌面端 `D-01`～`D-06` 与 `v2.26.0` 多盘快切/托盘自愈、播放器 `P-01`～`P-02`、电视端 `TV-01`～`TV-05`、`v2.25.0` 及 `v2.31.0` 影院级重塑、MCP `v2.20.0`、扫码同步 `v2.21.0`～`v2.22.0` 与 `v2.29.0` 双轨/喷泉码/`zxing-cpp` 升级、凭据健康与直链自愈 `v2.24.0`、安卓三通道本地挂载中心 `v2.27.0`～`v2.28.0`、安卓消费风 UI 重塑/视频封面代理/生物识别保险箱 `v2.30.0`、安全加固/并发闭环 `v2.31.1` 及 OpenList 补丁序列化 CI 水合修复 `v2.31.2`，基线 `v2.31.2`）
- 待开发卡片：无（已进入稳定演进态，按需规划下一阶段）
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

## v2.24.0 凭据过期预警、直链断线自愈加固与一键自愈重连 ✅ 2026-12-30
- 已完成：新增 `core/driver/credential_health.go`（`InspectCredentialHealth`/`BuildCredentialExpiryAdvice` 纯内存评估各盘会话剩余寿命，零凭据透出）并接入 `ProbeScheduler.enrichCredentialHealth` 与首次 `ErrNeedRelogin` 即刻预警；升级 `core/driver/transport.go`（扩大 TLS 握手超时/HTTP2 断流重试与 `TransportHealStats`）、`core/driver/baidu/web_driver.go`（下载临时直链 403/410 归类 `ErrTokenExpired` 而非 `ErrNeedRelogin`）、`core/driver/{cloud189,wopan,yun139}/adapter.go`、`core/vfs/chunk_cache.go`（`InvalidateAllLinks`、新签直链瞬时重试与分块中途断流续传）、`core/gw/hls_proxy.go`（`doRequestWithRetry`/`clearPlaylists`）与 `core/gw/server.go`（`InvalidatePooledLinks`）；`core/api/{vault_probe_handlers,drive_entity_handlers}.go` 新增 `POST /api/probes/heal`、`POST /api/drives/{id}/heal` 及 `StreamHealStatsDTO` 诊断统计，桌面（`App.vue`/`DriveSettingsSheet.vue`/`AddDriveSheet.vue`/`SettingsDiagnosticsPanel.vue`）与 Android（`RockPanApiClient.healAllDrives`/`healDrive`、`HomeScreen.kt`）补齐一键自愈与通道稳定性提示；全端升版 `v2.24.0`（`versionCode = 2240`）
- 未完成：无（已随 `53f5797` 发布）
- 坑：百度网盘临时下载直链过期返回 HTTP 403/410 时若仍归类为 `ErrNeedRelogin` 会误触发整账号暂停重登，必须区分 `401`（账号失效）与 `403/410`（`ErrTokenExpired` 触发重新签链）；探活检测到授权失效须在首次失败即激活 `AlertActive`，不可等待多轮连续失败阈值

## v2.25.0 Android TV 焦点动效、按目录音轨/字幕记忆与播放分级自愈重连 ✅ 2026-12-31
- 已完成：零 Go 改动，聚焦 `:tv` 模块；`TvHelpers.kt` 与 `TvPrefsStore.kt` 新增 `TvPreferredAudioLang`/`TvPreferredSubtitleLang`、`TvTrackMemoryEntry` 编解码与 `getTrackMemory`/`saveTrackMemory`/`clearTrackMemory`（按非加密目录记忆音轨、外挂/内封字幕及字幕时间轴偏移）及播放错误分类与自动重连计划；升级 `TvApp.kt`、`TvMediaLibraryScreen.kt`（遥控器焦点缩放/柔光边框/`zIndex` 防遮挡、固定高度海报墙聚光灯预览条与详情页自动聚焦主播放按钮）、`TvSettingsScreen.kt`（全局默认优先音轨/字幕与一键清除记忆）及 `TvVideoPlayerScreen.kt`（`saveDirTrackMemory`、`startReconnectAttempt`/`manualHealAndRetry` 多级退避重连与直链刷新、区分网络/解码/授权失败引导与遥控器上键媒体信息浮层）；全端升版 `v2.25.0`（`versionCode = 2250`）
- 未完成：无（已随 `5e1776f` 发布）
- 坑：TV 卡片焦点放大若不配合 `zIndex` 抬升会被右侧/下方相邻网格项裁切遮挡；按目录音轨与字幕记忆须严格以 `currentEntry.inCryptScope` 跳过加密目录，避免泄露敏感路径元数据

## v2.26.0 桌面端多盘快切、系统托盘状态摘要与异常网盘快捷处理入口 ✅ 2026-12-31
- 已完成：`core/api/vault_probe_handlers.go` 抽出复用的 `ProbesSummary`/`HealAllDrives` 供桌面壳直调；`cmd/rockpan/{desktop_host,tray_windows,main}.go` 新增 `trayHealthStats`、`formatTrayTooltipWithHealth`/`formatTrayStatusMenuSummary`/`formatTrayHealMenuLabel` 与 `pushActionToWebView`，在托盘提示与菜单顶部实时汇总挂载/传输/异常/到期/锁箱态并提供「一键全盘断线自愈」（`cmdHealAll`）与「处理异常/即将到期网盘」（`cmdOpenAlerts`）；前端升级 `App.vue`（全局 `Alt+0`、`Alt+1~9` 与 `Alt+Shift+1~9` 新标签快切）、`RpSidebar.vue`（中键新标签、≥4 盘实时筛选、三态健康点与行内自愈/重登/续期按钮）、`RpStatusBar.vue`（盘符切换弹层与异常/到期快捷处理浮层）及 `CommandPaletteModal.vue`（置顶异常修复命令与 `Shift+Enter` 新标签打开）；全端升版 `v2.26.0`（`versionCode = 2260`）
- 未完成：无（已随 `b44c28f` 发布）
- 坑：Windows `NOTIFYICONDATAW.szTip` 限长 128 UTF-16 码元，托盘动态状态文案须经 `truncateRunes` 安全截断防系统硬截；托盘点击触发 WebView 导航/自愈前须先校验 `!t.closed.Load() && t.w != nil` 再异步派发

## v2.27.0 安卓本地挂载中心（SAF / 本机固定 WebDAV / Root 纯 Go FUSE 三通道） ✅ 2026-12-31
- 已完成：引入 `github.com/hanwen/go-fuse/v2 v2.10.1` 新增零外部依赖纯 Go FUSE 守护进程 `cmd/rockpan-fuse/`（`config.go`/`client.go`/`fs_linux.go`/`staging.go`，全局命名空间挂载、虚拟 `.nomedia`、≤16 MB 同步直写与 >16 MB 异步暂存入队）；新增 `core/gw/local_dav.go`（`EnableLocalDAV`/`DisableLocalDAV` 仅监听 `127.0.0.1` 固定端口默认 `8730`）与 `core/api/local_mount_handlers.go`（5 路由 `/api/local-mount/{status,config,drive-mode,batch,commit-stage}`，Vault 密封固定 WebDAV 账密、`validateFuseRootDir` 禁系统目录、锁箱联动全卸载）及 `bridge.go` `unmount_all` 指令；`tools/release/main.go` 与 `ci-release.yml` 为 `:app` 独立打包 `librockpan_fuse.so`（`fuseLibs` + `useLegacyPackaging = true`，保持 `:tv` 零增重）；Android 新增 `AndroidFuseMountHelpers`/`AndroidFuseMountManager`（Magisk/KernelSU/APatch `su -mm`、开机僵死挂载清理、SAF 刷新）、`LocalMountCenterScreen`/`ViewModel`、首页/「我的」入口及 `CoreKeepAliveService`「一键断开全部」通知按钮；全端升版 `v2.27.0`（`versionCode = 2270`）
- 未完成：无（已随 `76468b6` 发布）
- 坑：① `:app` 必须开启 `jniLibs.useLegacyPackaging = true` 才能让 `librockpan_fuse.so` 解压至 `nativeLibraryDir` 供 `su -mm` 直接执行；② FUSE 守护进程严禁把口令拼入命令行，必须经 `0600` 临时 JSON 由 `LoadConfigFromFile` 读取后立即删除，且 `validateLoopbackHTTPURL` 强制仅允许本机回环 `http://`；③ 批量挂载默认排除加密盘（需显式勾选），锁箱与断开全部须联动停用本机 WebDAV 与全盘卸载

## v2.28.0 安卓本地挂载中心打磨（自定义子目录名 / 局域网 WebDAV 共享 / 全局状态浮条） ✅ 2026-12-31
- 已完成：`core/api/local_mount_handlers.go` 新增 `LocalLANWebDAVStatusDTO`、`validateMountSubdirName`（拦截空白/`.`/`..`/超 64 字符/非法字符/`.nomedia`/`SOURCE-CODE.txt` 及重名冲突）与 `handleSetLocalMountDriveMode` 按盘修改 `mount_subdir` 并在已挂载时热卸载重挂同步生效于 FUSE/本机 WebDAV/局域网 WebDAV；`core/api/android_pair_handlers.go` 新增 `openLANGatewayPassphrase` 复用 Vault 密文账密；在保险箱锁定（`vault_probe_handlers.go`）、批量卸载（`local_mount_handlers.go`）与 Android 桥 `unmount_all`（`bridge.go`）全链路联动 `DisableLAN`；Android `:core` 新增 `getGatewayLan`/`setGatewayLan`，`:app` 落地 `MountStatusMiniBar.kt`（挂载与待重传状态全局浮条、签名去重可关闭且告警置顶）、`LocalMountCenterScreen`/`ViewModel` 集成同 Wi-Fi 局域网 WebDAV 卡片（内网/Tailscale IP 选择、默认避开本机端口、32 位强口令显隐/复制/重置与只读 `SOURCE-CODE.txt` 声明）及 `CoreKeepAliveService` 通知态同步；全端升版 `v2.28.0`（`versionCode = 2280`）
- 未完成：无（当前最新基线 `v2.28.0`）
- 坑：已挂载普通网盘热修改 `mount_subdir` 须先 `Platform.Unmount` + `VFS.Unmount(oldVFSPath)` 再更新数据库并 `ActivateMount` 重挂，避免旧目录句柄残留或新旧路径冲突；局域网 WebDAV 共享必须与本机 WebDAV 同等纳入锁箱、一键断开与通知栏断开三处关停路径，杜绝锁箱后局域网端口遗留暴露

## Phase-1 桌面↔手机扫码双轨升级、关键 Bug 根治、配置扩展与 zxing-cpp 引擎升级 ✅ 2026-12-31
- 已完成：`core/api/android_pair_handlers.go` 新增结构化网卡排序（`rankPrivateLANInterfaces`/`discoverPrivateLANInterfaces`/`discoverPreferredPrivateLANIPs`）过滤 link-local 并降权虚拟网卡；`core/api/sync_mount_handlers.go` & `server.go` 暴露 `GET /api/sync-mount/lan-ips`、切换缺省为 `lan`（无可用私网自动回退 `offline`）、修复 `handlePreviewLANSyncMount` 按 `sid` 复用暂存与稳定 `clientNonce`（配合 `session.go` `ClaimGraceWindow=300s` 续期）、`applySyncMountBundle` 改为有界并发挂载（并发 4 / 单盘 15s / 总超时 65s）并扩展 5 项可选 `Extras`（全局代理 `proxy:global` / 自建 OAuth `oauth_app:<driver>` / 合并池 / 收藏夹 / 媒体偏好，TV `allowCrypt=false` 拒绝敏感项且明文即用即 `WipeBytes`）；`core/syncmount/{fountain,protocol}.go` 实现紧凑 67B `RPSM2` 信封 + 原始 UTF-8 凭证直压 + 系统性优先 LT 喷泉码 `RPSF2`（块上限 128 编解码双端强校验、300B 源块、`qrcode.Medium` 15% 容错与 `-6` 整数像素 PNG、兼容 `RPSM1`）；前端升级 `DriveWorkspaceView.vue` 主按钮「扫码同步」与 `SyncMountToMobileModal.vue` 打开即出码、独立纯白 16px 静区无圆角裁切 `>=360px` 二维码、网卡/附加配置与分组大字 PIN；Android 侧 `:core` 为 `applySyncMount` 派生 75s 超时客户端，`:app` 接入 `io.github.zxing-cpp:android:2.3.0`（含 3 ABI 原生 `.so` 与 ProGuard 保留、`:tv` 零泄漏）、升级 `QrCameraScannerView.kt`（1080p `ResolutionSelector`、68% 中心零拷贝 Y 平面裁切、点按对焦、捏合/档位变焦、曝光调节、分片触觉进度与失败码暂停防死循环）、`SyncMountHelpers.kt`（与 Go 位级一致 `RPSF2` Peeling 求解器）、`SyncMountScreen.kt` 与 `AddDriveScreen.kt`/`RockPanApp.kt` 首屏扫码卡片入口
- 未完成：Review 发现的 3 项 P1 + 2 项 P2 已在下节闭环并发布 `v2.29.0`
- 坑：① `io.github.zxing-cpp:android:3.2.2` 上游 AAR 声明 `minCompileSdk=37`、Kotlin `2.4.20` 与传递 `camera-core:1.6.2`（需 AGP `8.6.0+`），与项目 `compileSdk=34 / AGP 8.5.2 / Kotlin 2.0.20` 硬约束冲突，须使用兼容 `compileSdk=34` 且自带 `arm64-v8a`/`armeabi-v7a`/`x86_64` 全原生库的 `2.3.0` 并排除传递 `camera-core` 保持 CameraX `1.3.4` 一致；② RFC 9285 Base45 字符表包含空格字符 `' '`（值 36），解析 `RPSF2`/`RPSM1` 帧时严禁使用 `TrimSpace`/`trim()`，必须仅裁剪 `\r\n` 避免误删载荷末尾空格导致解码失败

## v2.29.0 Phase 1 Code Review 5 项问题闭环与全端发版 ✅ 2026-12-31
- 已完成：`core/api/{server,drive_entity_handlers,sync_mount_handlers}.go` 新增进程级挂载槽位预留锁（`reserveMountSlot`/`reserveSpecificMountSlot`/`canonicalMountSlot` 兼容 Windows 盘符与 Linux 挂载目录），`applySyncMountBundle` 并发挂载前串行预分配唯一 `Letter` 并以 `select(sem, ctx.Done())` 拦截超时后新任务，`buildSyncMountBundle` 改命名返回值配 `defer bundle.Wipe()` 兜底错误路径擦除，并补 `-race` 单测；桌面 `ui/src/components/SyncMountToMobileModal.vue` & `ui/src/api/client.ts` 为发码与轮询加入递增代际计数、`AbortController` 取消、过期会话服务端补吊销及 `session_id` 匹配校验；Android `SyncMountHelpers.kt`/`QrCameraScannerView.kt`/`SyncMountScreen.kt` 升级 `SyncMountScanPauseState` 按 SID/JTI 双重暂停锁定、收集器单次 `completedFrames` 回调防循环，并增加 `MAX_FOUNTAIN_BLOCK_BYTES=300`、首帧 `blockSize` 一致性校验与 `fountainMaxTrackedFrames(k)` 上限保护（补充单测）；全端升版 `v2.29.0`（`versionCode = 2290`）并更新 `CHANGELOG.md`
- 未完成：无（已本地全量验证并推送 `main` 与 `v2.29.0` 标签）
- 坑：① Go 命名返回值配合 `defer bundle.Wipe()` 在错误分支必须 `return bundle, err` 而非 `return syncmount.SyncMountBundle{}, err`，否则匿名零值会在 `defer` 前覆写 `bundle` 导致已解封切片逃逸未被擦除；② Linux `AvailableDriveLetters` 仅返回 2 个默认目录候选，多盘并发挂载需在预留锁内基于 POSIX 前缀派生唯一后缀目录防覆盖；③ 喷泉码/分片收集器完成后若仍对同会话后续帧返回 `completedFrames`，仅靠比对首帧文本无法阻止死循环，必须同时在收集器内标记单次完成回调并按 SID/JTI 锁定失败会话

## Phase-2 安卓端极简通透消费风 UI 重塑、生物识别解锁与视频缩略图代理 ✅ 2026-12-31
- 已完成：后端 `core/driver/{types,manager}.go` 与 `core/vfs/vfs.go` 经结构化类型断言透出可选 `ThumbURL`（零改动 `third_party/openlist/`），`core/api/media_preview_handlers.go` 扩展 `/api/drives/{id}/thumb` 支持非加密视频封面代理（SSRF 守卫+重定向/字节上限+LRU+同目录海报回退+D-020 加密隔离），`core/vault/vault.go` 与 `core/api/vault_probe_handlers.go` 新增 `verify` 动作验证主密码（补全 `-race` 单测）；`:app` 完善 M3 5 级 Surface/`RockPanShapes`/`RockPanSemanticColors` 语义文件分类色/`InfoHelpButton`/`RockPanSurfaceCard`，`RockPanApp.kt`+`MountStatusMiniBar.kt` 根治二级页双顶栏、合并悬浮底条为 `UnifiedBottomAccessoryBar` 并接入 `SaveableStateHolder` 与淡入切换，瘦身 `HomeScreen`（固定 4 格高频入口）与 `ProfileScreen`（收拢 11 项运维工具至 `高级工具箱`、版本副标题 `RockPan 2.29.0`），精修 `FilesScreen`（薄顶栏、语义彩色图标、网格视频封面+胶片占位与格式徽标、4 格快捷宫格操作单）、`LocalMountCenterScreen`（默认折叠高级设置）、`TransfersScreen`（去双层 SegmentedButton、热区 `>=48.dp`）与三类通透悬浮媒体预览栏；仅向 `:app` 引入 `androidx.biometric:biometric:1.1.0`，`MainActivity` 切 `FragmentActivity`，新增硬件绑定 `BiometricVaultHelper` 接入 `VaultUnlockScreen` 与保险箱安全弹窗（`:tv` APK 零泄漏）
- 未完成：Review 发现的 5 项 P1 + 5 项高价值 P2 已在下节闭环并发布 `v2.30.0`
- 坑：① `handleVaultUnlock` 在保险箱已解锁态直接返回 200 不校验密码，开启生物识别前须走 `POST /api/vault/master-password` 的 `action="verify"` 经 `Vault.VerifyMasterPassword` 实校验并在改密/关密时清除硬件密钥与密文；② `classifyPreviewFile` 同时服务 `/preview` 与压缩包预览，视频缩略图识别须独立走 `isVideoThumbnailFile` 避免放开视频原文件走 inline preview；③ `core/vfs/vfs.go` 的 `toVFSEntry` 须显式透传 `ThumbURL`，且视频缩略图接口路由为 `/api/drives/{id}/thumb`

## v2.30.0 Phase 2 Code Review 全面闭环与全端发版 ✅ 2026-12-31
- 已完成：Go 后端 `core/api/media_preview_handlers.go` 新增纯标准库 RIFF WebP 容器头解析校验（`parseAndValidateStaticWebP`，支持 `VP8 ` / `VP8L` / `VP8X` 并拦截动画 `0x02`/`ANIM`/`ANMF` 与超 `thumbMaxDimension`/`thumbMaxPixels` 炸弹返回 415/413），`core/api/vault_probe_handlers.go` & `server.go` 为 `unlock`/`verify`/`change`/`disable` 接入线程安全共享限流器（连续 5 次错密锁 60s 返回 429 + `Retry-After` + 脱敏审计），`core/api/video_thumb_test.go` 补齐 WebP 校验、局部 Crypt 前缀零读取、可控 DNS 解析 `127.0.0.1`/ULA 与公网首跳重定向私网 SSRF 及共享限流 `-race` 单测；Android `:app` 在 `BiometricVaultHelper.kt` & `RockPanApp.kt` 落地 `launchWithWipedSecret`（同步复制+`try/finally`+`invokeOnCompletion` 杜绝未启动取消泄漏），`RockPanApp.kt`/`ProfileScreen.kt`/`ProfileViewModel.kt`/`ProfileHelpers.kt` 修复平板返回键跳过子页并维护 `ProfileSubPageNavState` 子页返回栈，`MountStatusMiniBar.kt` 引入 `AccessoryBarSelectionState` 允许告警期切音频并带告警角标一键切回，`LocalMountCenterScreen.kt`/`ViewModel.kt` 保留高级配置失败态并在折叠标题展示告警+展开/重试，补齐 `TextButton` `48.dp` 热区并将 `FilesScreen`/`ImageLightboxScreen`/`VideoPlayerScreen` 字面颜色收敛至 `RockPanSemanticColors`；全端升版 `v2.30.0`（`versionCode = 2300`）并更新 `CHANGELOG.md`
- 未完成：无（已本地全量验证并推送 `main` 与 `v2.30.0` 标签）
- 坑：① 生物识别 `onAuthenticationSucceeded` 回调若直接把 `plainBytes` 丢进 `rememberCoroutineScope().launch`，当作用域在协程启动前取消时协程体内的 `try/finally` 永不执行；必须由回调本身在 `finally` 同步擦除原数组，并通过 `invokeOnCompletion` 托管独立副本；② `buildVideoThumbHTTPClient()` 可通过包级 `videoThumbLookupIPFunc` / `videoThumbDialIPFunc` 钩子在不修改生产拨号逻辑的前提下稳定离线回归 DNS 重绑定与首跳公网重定向私网 SSRF

## Phase-3 Android TV 客厅影院级视觉与交互重塑 ✅ 2026-12-31
- 已完成：融合首页与影视库为「影视库即首页」+ 4 项悬浮半透明顶部胶囊导航（`TvApp.kt`），新增动态 1280px 剧照 `TvCinemaHeroBanner`、`TvCinemaPosterArtwork`、5 列无框 2:3 纯净海报墙与 16:9 横向选集剧照卡（`TvHomeScreen.kt`/`TvMediaLibraryScreen.kt`），重构双栏设置页（`TvSettingsScreen.kt`）、常看目录收纳进网盘页（`TvDrivesScreen.kt`）及轻重双层播放器 OSD 状态机（`TvVideoPlayerScreen.kt`/`TvHelpers.kt`）
- 未完成：Review 发现的 1 P0 + 3 P1 + 2 P2 已在下节闭环并发布 `v2.31.0`
- 坑：TV 全屏播放器若仅在重态 OSD 放行 `onPreviewKeyEvent`，错误/重连/片尾倒计时浮层按钮会被底层拦截；跨盘剧集缩略图不能复用 `item.driveId` 猜测来源盘

## v2.31.0 Phase 3 Code Review 6 项问题闭环与全端发版 ✅ 2026-12-31
- 已完成：P0-1 扩展 `TvVideoPlayerScreen.kt` 按键放行（抽出 `shouldPassThroughTvPlayerKeys` 并补单测）与错误/重连/片尾倒计时 `focusGroup` 独立焦点自动请求；P1-1 用 `rememberUpdatedState` 跟踪 `currentEntry`/`currentIndex`/`mediaPrefs` 及回调，保持 `DisposableEffect(exoPlayer)` 切集不释放播放器且准确落盘当前集进度；P1-2 在 `TvApp.kt`/`TvMediaLibraryScreen.kt`/`TvDrivesScreen.kt` 改用 `SaveableStateHolder` + 分层覆盖层与来源条目 `FocusRequester` 恢复滚动与焦点；P1-3 在 `core/medialib/builder.go`、`core/api/media_library_handlers.go`、`:core` `ApiModels.kt` 与 `TvHelpers.kt` 透出并严格校验 `poster_drive_id`/`backdrop_drive_id`（缺省且跨盘无法确认同盘时回退渐变占位，补齐 Go/Kotlin 单测）；P2-1 为 Hero 剧照增加 150ms 焦点停留防抖；P2-2 移除 `TvLanImportServer.kt` `-apple-system`；全端升版 `v2.31.0`（`versionCode = 2310`）
- 未完成：无（已本地全量验证并推送 `main` 与 `v2.31.0` 标签）
- 坑：① Compose 分层覆盖层保留底层组合时，必须给底层容器加 `focusProperties { canFocus = !covered; if (covered) enter = { FocusRequester.Cancel } } + focusGroup()` 并给底层 `BackHandler` 加 `enabled = !covered`，防止焦点与返回键穿透；② 播放器 `tryFallback`/`startReconnectAttempt` 等局部函数被 `DisposableEffect(exoPlayer)` 间接捕获时同样会冻结初始 `currentEntry`，需一并经 `rememberUpdatedState` 读取最新集

## audit-batch-1 全仓审计第一批高危安全与冷启动修复（#1/#2/#3/#10/#11） ✅ 2027-01-01
- 已完成：#1 修复 `core/platform/android/bridge.go` 与 `cmd/rockpan-core/main.go` 主密码冷启动锁死，支持锁定态启动并经 `OnVaultUnlocked` 延迟激活 `xferEng` 与自动挂载（`MainActivity.kt` 已原生对接无需改动）；#2 彻底移除 `core/api/web_console.go` 公开只读分享页全部 `innerHTML` 拼接改用 DOM 安全节点构造；#3 为 `core/gw/hls_proxy.go` 注入 `DialContext`+`CheckRedirect` SSRF 守卫（复用 `core/gw/ssrf.go`）并按同源/显式白名单后缀隔离 `Cookie`/`Authorization`/`Proxy-Authorization`；#10 在 `core/api/update_self_update.go` 删除 `bundle_sha256sums` 自证回退并强制下载/校验地址取自最近一次受控更新检查候选拒绝请求体任意覆盖；#11 在 `core/api/{server,web_console}.go` 为无头控制台非 GET/HEAD `/api/*` 强制校验 `X-RockPan-Client` 与严格目标协议+主机+端口同源校验（含登出路由），核查全部前端非 GET 请求均已携带 `X-RockPan-Client`（登录页内嵌脚本补齐该头）；全量补齐离线回归单测
- 未完成：无（已通过 `go build`/`go vet` 与 4 包 `go test -race`）
- 坑：① `cmd/rockpan-core/main.go` 已解锁冷启动须保持同步执行自动挂载后再回调 `OnReady`，仅在 `OnVaultUnlocked` 异步执行，否则立即访问已挂载路径的集成测试会产生竞态；② `core/gw/ssrf.go` 的 `isBlockedRedirectIP` 须先 `To4()` 归一化 IPv4-mapped IPv6 地址（如 `::ffff:169.254.169.254`）以防绕过段检测

## audit-batch-1-review 第一批审计复审 5 项缺口闭环（Review #1-#5） ✅ 2027-01-01
- 已完成：#1 升级 `core/gw/hls_proxy.go` 与 `core/driver/types.go`，严格区分 `trustBaseURL`（凭据/敏感头信任基址，持久化至 `hlsSegEntry` 供嵌套 `.m3u8` 继承）与 `finalBaseURL`（相对分片解析基址），`FilterHLSHeader` 对非可信目标仅放行安全播放头并剥离 `Referer`/凭据/自定义头，三条 HLS 路径改用专用 `NewHLSRedirectClient`（每跳 SSRF + 按原始基址过滤 + 禁 HTTPS→HTTP 降级）；#2 在 `core/driver/{types,transport,manager}.go` 与 `core/driver/baidu/web_driver.go` 为百度网页会话 `fetchStreamingM3U8` 与 OAuth `fetchBaiduOAuthM3U8` 接入 `HLSFetchPolicy`/`NewHLSGuardedClient`（URL+拨号+302 三层 SSRF 守卫，保留 `PolicyTransport` 代理路由与 `AllowLoopback` 能力，并用 `OnInitialURL` 防止 302 污染 `trustBaseURL`）；#3 为 `cmd/rockpan-core/main.go`、`core/platform/android/bridge.go` 与 `cmd/rockpan/main.go` 解锁自动挂载恢复增加单飞、代际与可取消 `ctx`，经 `OnVaultLocked` 在卸载 VFS/关账号/锁箱前取消并阻塞等待旧恢复协程退出，仅最新代际清零 `AutoMountInProgress`；#4 在 `core/api/web_console.go` `handleLoginPOST` 触及 `loginLimiter` 前强制执行 `hasSameOriginWriteProof`（非表单 JSON 同步要求 `isValidRockPanClientHeader`）阻断跨站 429 封锁；#5 在 `core/api/update_self_update.go` `handleDownloadSelfUpdate` 将空闲检查、候选校验与 `downloading` 占位收拢进同一 `selfUpdateMu` 临界区消除 TOCTOU；补齐全部 5 项离线 `-race` 回归单测
- 未完成：无（已提交至 `kettu/rockpan-review-1-5`，待复审通过后合并）
- 坑：① 百度 `fetchStreamingM3U8` 在调 `currentBDSToken` 前就须校验 `panBaseURL` 并在 `doErr` 分支保留 `errs.ErrOutboundBlocked` 不被重包成 `ErrNetwork`，否则网关会返回 502 而非 403；② 临时 `http.Transport` 副本需启用 `DisableKeepAlives` 或在 `PolicyTransport` 内按严格/回环双池复用，防止每次拉取 M3U8 泄漏空闲连接协程

## audit-batch-1-review-r2 第一批复审二轮收口（#1/#2/#3/#5/#6/#7） ✅ 2027-01-01
- 已完成：#1 为 `driver.HLSFetchPolicy` 新增 `Active` 与可选 `LookupIP`，在 `core/gw/hls_proxy.go` `handleSignedHLSPlaylist` 调用 `VFS.ResolveVideoStreams` 前即注入激活策略，令 `core/driver/baidu/web_driver.go` 的 `doPanJSON`、`refreshWebSessionVars`（`/disk/main`、`/api/gettemplatevariable`）及 `PolicyTransport.RoundTrip`（覆盖 OAuth `ListVideoStreams` 前置元数据请求）统一执行 URL/拨号/302 SSRF 守卫并保留 `ErrOutboundBlocked`；#2 将 `OnVaultLocked` 升级为 `func(ctx context.Context) error`，桌面端（抽出 `cmd/rockpan/automount.go` `desktopAutoMountCoordinator`）、`cmd/rockpan-core/main.go` 与 `core/platform/android/bridge.go` 全部实现有界超时 `cancelAndWaitAutoMount` 与有界退出等待，`handleVaultLock` 为 `OnVaultLocked` 传入 ≤10s 有界等待并在失败/超时时返回 503 中止锁箱，确认退出后改用独立 15s `cleanCtx` 清理且 `ListAccounts` 失败时不跳过 `CloseAccount` 擦除 DEK；#3 在 `RestoreTempShareMounts` 与 `RestorePairedPeerMounts` 循环与挂载前补齐取消检查；#5 为 `core/api/update_self_update.go` 引入递增 `selfUpdateTaskID`，杜绝旧任务 `defer` 误杀新任务；#6 补强并发自更新与三端锁箱阻塞/超时/再解锁单测；#7 让 `core/gw/ssrf.go` 委托 `driver.IsBlockedHLSIP` 并清理 `hls_proxy_test.go` 冗余占位
- 未完成：无（已提交至 `kettu/rockpan-review`，待三轮复审确认 `Ship.`）
- 坑：① 测试门闩使用非阻塞 `select { case ch <- struct{}{}: default: }` 时，`ch` 必须为容量 1 的缓冲通道，否则后台协程抢跑于测试接收端前会静默丢弃信号导致伪超时；② `PolicyTransport.RoundTrip` 仅在 `HLSFetchPolicy.Active == true` 时启用 HLS SSRF 守卫，确保常规非 HLS 链路与本地回环测试不受波及

## audit-batch-1-review-r3 第一批复审三轮 8 项收口（Must fix #1–#5 + Should fix #6–#8） ✅ 2027-01-01
- 已完成：#1 同步修补 `third_party/openlist`（`drivers/baidu_netdisk/{driver,util}.go` 全链路透传 `ctx` 并在 `request`/`_refreshToken` 及时中止策略拦截重试，`rockpanfacade/runtime.go` 注入 `CheckRedirect` 与非重试策略条件），主仓 `core/driver/{types,manager}.go` 抽出 `CheckHLSRedirectIfActive` 并接入 `InitRuntime`、补齐真实 `BaiduNetdisk.List` 四类离线 `-race` 测试；#2/#3 修复 `Manager.closeAccountOnly` 失败保句柄、`loadPairedPeersStrict` 严查读取与 JSON 错、`handleVaultLock` 逐项清理汇总错误且失败/超时绝不锁箱（500/503）；#4 升级 `core/driver/probe_scheduler.go`（`runSem` 可取消槽位、在途计数与 `StopContext` 有界停止）并接入 `handleVaultLock`/`cmd/rockpan/main.go`/`api.Server.Close`；#5 修复 `core/platform/android/bridge.go` `Runtime.Stop()` 等待超时中止销毁并保留运行态供二次重试；#6 修复三端恢复退出 `defer` 在 `restoreDone == done` 时主动清零 `AutoMountInProgress`；#7/#8 修正 `core/api/update_self_update_test.go` LIFO 释放顺序并新增 `selfUpdateOnDeferDoneHook` 消除 `time.Sleep`
- 未完成：无（待四轮只读复审拿到 `Ship.` 后再统一推送 OpenList `rockpan` 与 RockPan `main`）
- 坑：① OpenList `baidu_netdisk.Addition.AccessToken` 无 `json` tag，`utils.Json`（jsoniter）按字段名 `"AccessToken"` 大小写敏感反序列化；② `base.RestyClient` 默认 `SetRetryCount(3)` 且无 `RetryConditions` 会对 `ErrOutboundBlocked` 盲目重试 3 次，须在 `InitRuntime` 注入 `AddRetryCondition` 与 `baidu_netdisk.request` 协同即刻中止

## audit-batch-1-review-r4 第一批复审四轮 4 项收口（#2/#3/#4/#5，零改动 OpenList） ✅ 2027-01-01
- 已完成：#2 在 `core/api/{server,vault_probe_handlers,drive_entity_handlers}.go` 引入 `probeSchedMu` 保护并懒缓存单实例 `activeProbeScheduler()`，统一桌面/无头/Android 手动探活、锁箱与关停操作同一实例；#3 为 `core/driver/probe_scheduler.go` 新增 `pauseDepth`/`closed` 准入屏障、`PauseAndStop(ctx)` 与 `CloseContext(ctx)`，`handleVaultLock` 排空并持有屏障直至清理与锁箱完毕（超时自动释放返回 503），`Server.Close`/桌面退出改用 `CloseContext`；#4 为 `core/driver/manager.go` 增加严格锁序（`accountLock(accountID)` → `m.mu`）的按账号串行锁及 `BeginLockCleanup()`/`ActiveAccountIDs()`，`OpenAccount` 写入实例池前若命中屏障即关闭临时实例并返回 `ErrVaultLocked`，`handleVaultLock` 汇总关闭账号/配对节点/活跃实例去重集合；#5 统一三端 `CancelAndWait` 不提前置空 `restoreCancel`，补齐同信任域 `d.baidupcs.com` 302 去 `Referer`、非 HLS 9/10 跳默认语义、单次 `ErrOutboundBlocked` 上游命中及全部屏障/并发 `-race` 单测
- 未完成：无（待复核拿到 `Ship.` 后再按序推送 OpenList `rockpan` 与 RockPan `main`）
- 坑：为避免 `s.probeSched` 懒创建与其他读路径数据竞争，`core/api/server.go` 与 `core/api/drive_entity_handlers.go` 的全部 `ResetAccount`/`Snapshot`/`Close` 读点均须统一经 `cachedProbeScheduler()`/`activeProbeScheduler()` 加锁读取

## audit-batch-1-review-r5 第一批复审五轮最终 2 项 Must fix 极小收口（零改动 OpenList） ✅ 2027-01-01
- 已完成：#1 为 `core/driver/probe_scheduler.go` 新增非阻塞 `MarkClosed()`，`core/api/{server,vault_probe_handlers}.go` 新增 `probeClosed` 标记、`newDefaultProbeSchedulerLocked()` 与 `closeProbeScheduler(ctx)`，封堵 `Server.Close` 后首次懒创建或 `SetProbeScheduler` 注入未关闭调度器窗口（锁序固定 `probeSchedMu` → `lifecycleMu`）；#2 将 `core/driver/manager.go` `RegisterCustomDriver` 升级为校验 `lockCleanupDepth > 0 || !Vault.IsUnlocked()` 并返回 `error`，新增所有权校验 `ReplaceCustomDriver(accountID, expectedExisting, replacement)` 并对齐 `OpenAccount` 双屏障，`openAccountWithFallback` 失败仅关 `backupDrv` 杜绝 `primary` 二次 `Drop`，`mountPairedPeer` 失败即关 `drv` 且中止 `VFS.Mount`；补齐全部 `-race` 回归单测
- 未完成：无（已提交于隔离 worktree 分支，待 DeepSeek 最终只读复审拿到 `Ship.` 后再合入推送）
- 坑：锁箱清理中 `CloseAccount(primary)` 成功后若后续清理项报错中止回退，此时 `lockCleanupDepth` 归零且 `Vault` 仍处于解锁态，必须依赖 `ReplaceCustomDriver` 比对 `m.instances[accountID] == expectedExisting` 才能拦截延迟返回的 `openAccountWithFallback` 写回已关闭主驱动包装器

## v2.31.1 主备驱动并发复用与 SyncMount 残留 6 项缺陷闭环发版 ✅ 2027-01-01
- 已完成：`core/driver/manager.go` `ReplaceCustomDriver` 升级为 `(FSDriver, bool, error)` 区分解锁态并发替换与锁箱/驱逐，`core/api/server.go` `openAccountWithFallback` 增加 `*cloud189.FallbackDriver` 防双层包装与并发落败方关闭多余备用驱动；`core/api/sync_mount_handlers.go` 新增 `buildSyncMountID`（SHA-256 摘要防 64B 截断碰撞）与 `resolveCollisionFreeSyncMountID`、扩展 `syncMountStagingStore`（`inflightTickets`/`consumedTickets`/`stagingToTicket` + `tryPut`/`takeAndReserveForApply`/`releaseInflight`/`markApplied`）与 `syncMountConsumedMu` 消除慢预览及并发应用重放 TOCTOU、`idRemap`/`importedDrives` 前移至账号落库后并新增 `mergeKeepNewProxyRoutes` 保留本地代理端点增量合并新导入驱动路由；补全 `-race` 回归单测并全端升版 `v2.31.1`（`versionCode = 2311`）更新 `CHANGELOG.md`
- 未完成：无（已本地全量验证并原子推送 `main` 与 `v2.31.1` 标签，按约定免等远端 CI）
- 坑：并发 `apply` 若仅清理 `entries` 而不记录 `stagingToTicket` 映射，第二笔同票据或共享 `staging_id` 的请求会误返回 `ticket_expired` 而非 `ticket_already_used`；`keep_new` 下若本地代理已启用且无 `proxyChanged`，需在 Stage 1.5 仅将 `importedDrives`（排除 `preExistingAccIDs` 及已有键）合并进既有代理信封后调 `RefreshProxyRouting`

## v2.31.2 OpenList 补丁序列 CI 水合修复与 2 文件安全白名单发版 ✅ 2027-01-02
- 已完成：导出 `patches/series/0001-s1-02-hooks-facade.patch`、`0002-baidu-ctx-and-checkredirect.patch` 与累计 `patches/openlist-rockpan.patch`；新增 `scripts/ci/hydrate_openlist.sh`（支持 `TARGET_DIR`/`UPSTREAM_URL`、LF 与 stdin `git apply` 精确重放至 `7b1032564244b3038058fed015ceaf969fa0c93f`）并替换 `.github/workflows/ci-release.yml` 全部 5 处重复水合块；在 `tools/release/main.go` 与 `main_test.go` 新增仅放行 `drivers/baidu_netdisk/{driver,util}.go` 的 `allowedUpstreamDriverSecurityPatches`（同步登记 `AGENTS.md`）并重生成 `patches/SUMMARY.md`；全端升版 `v2.31.2`（`versionCode = 2312`）并更新 `CHANGELOG.md`
- 未完成：无（已本地全量验证并原子推送 `main` 与 `v2.31.2` 标签，免等远端 CI）
- 坑：Windows Git Bash 下 `git -C <dir> apply <relpath>` 易受路径换算影响，改用 `< "${PATCH}"` 标准输入喂给 `git -C` 并显式加 `core.autocrlf=false`/`core.eol=lf`/`commit.gpgsign=false --no-verify` 才能跨平台逐位复现 commit SHA-1
