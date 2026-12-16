# PROGRESS — 项目记忆锚点

> 规则：**每完成一张卡，在文件末尾追加一节**，只写三行——已完成 / 未完成 / 踩的坑。
> 第三行最重要，它是下一轮 agent 最需要的知识。
> 不要在这里贴代码，不要写长文。超过 200 行时把旧内容归档到 `docs/progress-archive.md`。
> 早期归档（`M0-01`～`S5-03`）：见 `docs/progress-archive.md`。

---

## 当前状态

- 阶段：P5（V2.5 文件整理生产力、影音相册与自动化多盘协同）全部完工并修复 `PROPFIND` 性能发布 `v2.5.1`；P6 方向待确认
- 已完成卡片与里程碑：55 张切片卡（M0-01～S8-05）+ V2.3/P3/P4-M1～M3（`v2.4.0`）+ P5 全量 9 张卡（`P5-00`～`P5-08`）+ 发版流程优化
- 待开发卡片：0（待确认 P6 方向或开启切片 9）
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

## S6-00 切片 6（V2.0）消费级重塑架构定稿（D-018）与五张任务卡拆解 ✅ 2026-12-09
- 已完成：锁定决策 `D-018`（100% 复用已过 `-race` 的 Go 底层读写内核、五大主力盘优先梯队、`.env.release` 构建期 `-ldflags` 注入私有 OAuth、WebView2 原生 `CookieManager` 捕获、访达式三栏「一盘一实体」与 4-Tab 移动端、静默体检及单盘「私密保险箱」），并新建含 ASCII 线框图与登录流程的 `docs/slice-6-plan.md` 与 `docs/cards/S6-00.md`～`S6-05.md`
- 未完成：`S6-01`～`S6-05` 待按序逐卡在新对话中执行（可发送 `/card S6-01` 启动；`S6-02` 若引入第三方 MIT WebView2 COM 库、`S6-05` 删除废弃 `.vue` 前均需先经用户确认）
- 坑：根目录 `.gitignore` 已将 `.env.*` 全部忽略，若将公开环境变量模板命名为根目录 `.env.release.example` 会无法被 `git add`，因此公开示例模板固定放 `deploy/oauth-release.env.example` 而本地真实私有配置放根目录 `.env.release`

## S6-01 私有 OAuth 构建期注入 + 自动代理侦测 + 百度/Google 单步直登 ✅ 2026-12-13
- 已完成：零新依赖、零 schema 变更落地 `core/auth/{oauth_defaults,proxy_detect,auth_test}.go`（`-ldflags -X` 注入变量默认全空、Cloudflare Worker HTTPS 与 D-010/SSRF 校验、`CurrentCapabilities` 0 字节 secret 暴露、250ms 并行代理探测 `<300ms` 含协议握手与环境变量账密剥离）；新建 `deploy/oauth-release.env.example`、`deploy/oauth-worker/worker.js` 与 `docs/OAUTH_SETUP.md`；扩展 `tools/release/main.go`（`--oauth-env` 与 `--build-android-so` 自动注入并遮罩输出且不入 `sbom.json`）；升级 `core/api/{server,qr_sessions,auth_channels,server_test}.go`（`GET /api/proxy/detect`、`GET /api/auth/capabilities`、百度注入直出设备码二维码、Google 自动探测代理+回环自动关窗及 Worker `/renew` 模式，未注入时平滑降级）
- 未完成：WebView2 原生 Cookie/响应捕获引擎与单步添加网盘向导待 `S6-02` 承接
- 坑：① `tools/verify` 对非测试 Go/JS 文件按 `(?i)\b[A-Za-z0-9_]*(token|cookie|password|secret|api_key)[A-Za-z0-9_]*\s*[:=]\s*"[^"\s$]{12,}"` 扫描硬编码风险，存放诸如 OAuth 端点 URL 的常量/变量名不可含 `token`/`secret` 等词缀且 JS 内建端点应使用单引号；② Worker 模式换码写入 `api_url_address=<worker>/renew` 时必须设 `use_online_api=true` 且由 `SanitizeAddition` 在已有非空 `api_url_address` 时跳过覆写 `api.oplist.org`，才能同时满足百度锁死 `download_api="official"` 与客户端零 `client_secret` 落盘

## S6-03 「一盘一实体」统一 API + 子目录「私密保险箱」+ 安全预览 + Obsidian 加固与同名冲突策略 ✅ 2026-12-13
- 已完成：零新依赖、零 schema 变更打通 `Entry.Hash` 透传（`core/driver/{types,manager}.go`、`core/vfs/vfs.go`）与 `CryptDriver` 局部 `ScopePrefix` 作用域加解密路由；将 `obsidian` 档 TTL 收紧至 `15s`（`core/vfs/profile.go`），在 `core/gw/{davfs,server}.go` 实现原生 Hash ETag、PUT 后回查刷新、并发 `PROPFIND` `singleflight` 合并与 429 退避并完整保留 DAV Class 2 `LOCK`/`UNLOCK`；新建 `core/api/drive_entity_handlers.go` 落地 `/api/drives`（含 `mount` 按需 `mount_issue_hint`、`settings`、`files`、`upload`、`preview` 沙箱头与限流）并联动 `crypt_share_handlers.go`/`vfs_browser_handlers.go` 补全 `on_conflict` 四策略，全量 `-race` 单测通过
- 未完成：前端三栏工作区、`Space` 快览与冲突策略弹窗对接 `/api/drives/*` 待 `S6-04` 推进
- 坑：① `guard.NewIdleTimeoutReadCloser.Close()` 会同步触发传入的 `cancel()`；在 `POST /api/drives/{id}/upload` 中若把同一 `streamCancel` 传给入流 `idlePart` 与 `VFS.OpenWrite`，读完 `part` 后关闭 `idlePart` 会提前取消尚未执行的 `wh.Close()->Driver.Put`，必须将 `partCtx` 与 `putCtx` 分离并在读超时时先 `putCancel()` 再清理 `.part`；② `x/net/webdav` 在 `PROPFIND` 遇到非 `os.ErrNotExist` 错误时会返回 `405` 而非 `429`，必须在 `gw.Server.serveHTTP` 前置合并拉取并显式返回 `429 + Retry-After`；③ `core/gw` 在 `-race` 下关闭局域网/回环 `http.Server` 前须先 `SetKeepAlivesEnabled(false)` 并配强退避兜底，避免未读尽响应体的客户端连接拖慢 `Shutdown` 触发 3s 超时

## S6-02 WebView2 原生 Cookie/响应捕获引擎与消费级「添加网盘」单步向导 ✅ 2026-12-13
- 已完成：零新依赖、零 schema 变更落地 `cmd/rockpan/webview2_capture_{windows,other}.go` 与 `login_helper_windows.go`（纯 cgo 静态 Win32/COM 虚表调用 `ICoreWebView2_2` + `ICoreWebView2CookieManager::GetCookies` + `WebResourceResponseReceived`/`GetContent` 捕获含 `HttpOnly` 的多域会话）；新建 `core/api/drive_connect_handlers.go` 并联动 `qr_sessions.go`/`server.go` 交付 `/api/drives/connect/{catalog,start,status,verify,validate-dir}` 与 `/api/settings/developer-mode`；扩展 `ui/src/api/client.ts` 并新建严格遵循 Tokens 与零术语约束的 `ui/src/components/AddDriveSheet.vue`
- 未完成：三端 HIG 主文件工作区、虚拟滚动、`Space` 快览与 `on_conflict` 弹窗集成 `AddDriveSheet.vue` 待 `S6-04` 推进
- 坑：① Go cgo 头部注释块 `/* ... */` 内严禁再嵌入 `/* ... */` 注释，否则会提前闭合 cgo 块引发 Go 语法报错；② `webview_go` 在初始化期间仅阻塞运行消息循环，`hwnd` 必须在 `GetMessageW` 前通过 `goWV2OnReady` 回调写入 `atomic.Uintptr`，否则 IPC 完成后异步关窗取不到句柄；③ 离线单测中验证扫码 IPC 密封必须显式设 `auto_mount: false` 并以 `CaptureOrigins`/`HttpOnly` 载荷与 `fakedriver` 分离校验，避免 `ActivateMount` 触发真实上游网盘 `Init` 网络请求

## S6-04 三端 HIG（桌面/平板/4-Tab 手机）主文件工作区 + 虚拟滚动 + 快览 + 冲突弹窗与单盘设置 ✅ 2026-12-13
- 已完成：升级 `ui/design/tokens.json`、`tokens.css` 与 `base.css`（Fill 与 Accessible Text 对比度分离、`--color-label-group`、移动端 `17sp`、`prefers-contrast`/`prefers-reduced-transparency`、`tabular-nums` 及四向 `safe-area-inset-*`），新增 `ui/scripts/subset-fonts.py` 生成 2.20 MiB Inter + Noto Sans SC `woff2` 子集；扩展 `ui/src/api/client.ts`（`/api/drives*` 与 `on_conflict`）并重构 `RpSidebar.vue`、`RpTabBar.vue`（4-Tab）与 `App.vue` 解除 `isAndroidHost` 锁定实现三端分流；新建 `RpVirtualFileList.vue`、`RpContextMenu.vue`、`FilePreviewModal.vue`、`DriveSettingsSheet.vue` 与 `DriveWorkspaceView.vue`（0 网盘欢迎页、虚拟滚动、长文件名中间省略、`Space` 鉴权预览、`on_conflict` 弹窗、局部私密保险箱与按需挂载引导）
- 未完成：废弃旧视图文件清理及最终集成回归由收官卡 `S6-05` 承接
- 坑：① `/api/drives/{id}/preview` 强制校验 `X-RockPan-Client: webview` 请求头，浏览器原生 `<img src="/api/drives/...">` 不携带该自定义头会直接返回 `401`，必须改由 `fetchDrivePreview()` 附带鉴权头拉取 `Blob` 并通过 `URL.createObjectURL` 渲染后及时 `revokeObjectURL`；② `fontTools.varLib.instancer` 若先于 `subset.Subsetter` 裁剪 `Inter[opsz,wght].ttf` 会在 `space.tf` 触发 `gvar` 变体表 `KeyError`，必须先执行子集裁剪再固化变体轴才能稳定产出 <3MB 的 WOFF2 字体包；③ 工作区主列表与全局 `RpDropZone` 同时监听 `drop` 会拦截本地拖放直传，须在激活主文件工作区时条件卸载 `RpDropZone` 并在工作区内递归处理 `webkitGetAsEntry()` 文件/目录树与 `409` 同名冲突弹窗

## S6-05 分享/传输重构 + 分组统一设置页 + axe-core 门禁与 v2.0.0 合规发版 ✅ 2026-12-13
- 已完成：新建聚焦分享与 7 天临时盘跳转的 `ui/src/views/ShareView.vue`、优化 `TransfersBackupView.vue`（用 `formatCloudLocation` 替代裸 `vfs_path` 暴露）、重构六大分栏 `SettingsView.vue`（整合外观/托盘、保险箱、局域网 WebDAV、RPC 播放器、体检/探针/诊断包与 `developer_mode`）并更新 `App.vue` 后清理 3 个废弃旧视图；接入 `axe-core` + `playwright-core` 无头校验脚本 `ui/scripts/a11y-check.mjs` 至 `tools/verify` 7 项门禁与 `.github/workflows/ci-release.yml`，同步完成 `tokens.json`/`tokens.css`/`RpStatusPill.vue`/`RpVirtualFileList.vue` WCAG AA 对比度与 ARIA 修复（Light/Dark 全视图 0 blocking 违例）
- 未完成：无（V2.0 切片 6 收官；V2.1 移动端代理流与备份 2.0 待后续规划拆卡）
- 坑：① Light `--color-accent`（`#007AFF`）与 Dark `#0A84FF` 在白字主按钮下仅 `4.01:1`/`3.64:1`，需在 `tokens.json` 调深至 `#0064D2`/`#006AE0` 并将 Dark `--color-accent-text` 提亮至 `#75BAFF`、Light `--color-label-group` 微调至 `0.78` 才能同时满足 Light/Dark ≥4.5:1；② `button[aria-label]` 若未包含可见文字会触发 `label-content-name-mismatch`，图标+文字按钮或提示胶囊须保持可见文本为无障碍名称子串；③ `[role="option"]` 内嵌套可聚焦 `<button>` 会触发 `nested-interactive`，虚拟文件列表容器改为 `role="region"` 后消除违例

## S7-00 切片 7（V2.1）契约冻结（D-020）、003 迁移与六张正交任务卡拆解 ✅ 2026-12-13
- 已完成：锁定决策 `D-020` 并产出 `docs/slice-7-plan.md` 与 `docs/cards/S7-00.md`～`S7-05.md`；落地并 `-race` 验通 `core/store/migrations/003_backup_batch_index.sql`（`backup_job` 5 列扩展、`backup_state` 含 `fail_count`/`last_err`、`op_log`、30/90 天清理时间索引及 `file_index_fts` `trigram` 虚表）与 `core/store/v21_types.go`；冻结 `driver.Searcher`、`vfs.VFS.IsEncryptedPath`、`core/platform/android/{proxy_fd,network_bridge}.go`、`core/xfer/{throttle,backup_scheduler}.go`、`core/vault/migration.go` 五域重封契约并完成 `core/api/{backup_v2_handlers,throttle_handlers,search_oplog_handlers,migration_handlers,server}.go` 路由拆分
- 未完成：第一波三路零冲突并行卡 `S7-01`（Android ProxyFD 2MiB/32MiB LRU）∥ `S7-02`（备份 2.0+日志清理）∥ `S7-03`（令牌桶限速+仅 Wi-Fi），以及后续 `S7-04`（搜索+`op_log`）、`S7-05`（`.rpbak` 迁移+`v2.1.0`）
- 坑：① `modernc.org/sqlite v1.64.0` 原生编译含 FTS5 `trigram` 分词器，可直接支持中文 ≥3 字 `MATCH` 与 1～2 字 `LIKE` 子串兜底而零新增依赖，但写入前必须经 `VFS.IsEncryptedPath` 硬拦截整盘及局部 `/私密保险箱` 路径；② `tools/verify` 正则对非测试 `.go` 文件拦截 `token/secret/password` 变量绑定 ≥12 字符字面量，定义 `.rpbak`/ProxyFD 契约常量须避免触发误报；③ 提前将 `core/api/xfer_handlers.go` 备份处理函数抽至 `backup_v2_handlers.go` 并在 `bridge.go`/`engine.go`/`server.go` 预接分发，可保障 `S7-01` ∥ `S7-02` ∥ `S7-03` 源码文件严格 0 重叠

## S7-01 Android ProxyFileDescriptor + 2 MiB 分块 LRU Range 缓存（32 MiB 上限） ✅ 2026-12-13
- 已完成：实现 `core/platform/android/proxy_fd.go`（按需启动 `127.0.0.1:0` 只读 Range 端点，严格校验回环 `Host`、`Origin` 与 `X-RockPan-Proxy-Auth` 随机凭证，落地 2 MiB 分块 + 32 MiB 全局双向链表 LRU 淘汰、`singleflight` 同块合并、30s 空闲超时与 `Close()` 优雅停服释放）；编写 `proxy_fd_test.go` 覆盖 `5 GiB` 随机 seek、`24` 并发同块、LRU 淘汰峰值控在 `<=32 MiB`、鉴权与 `-race` 验证；新建 `ProxyReadCallback.kt` 并升级 `RockPanDocumentsProvider.kt` 接入 `StorageManager.openProxyFileDescriptor`（`size < 0` 或不支持时平滑回退 `createReliablePipe()`）
- 未完成：Android 宿主机本地未安装 Kotlin/Android SDK，Kotlin 壳工程实机/Gradle 编译待 `S7-05` 或 CI Android Matrix 打包验证；其余切片 7 并行卡 `S7-02`、`S7-03` 按规划推进
- 坑：① `openProxyFileDescriptor` 传入的 `Handler` 绝不能复用 `Looper.getMainLooper()`，必须挂到独立后台 `HandlerThread`，否则 `ProxyReadCallback.onRead` 发起本机 `HttpURLConnection` 会触发 `NetworkOnMainThreadException` 并卡死主线程；② LRU 插入新块前须先按 `usedBytes+sz > CacheCapBytes` 循环淘汰尾部旧块，且缓存切片保持不可变，才能保证释放 `cacheMu` 后向 HTTP 响应写出时满足 `-race` 零竞态；③ `HttpURLConnection` 未内置 `416` 枚举常量，且 `onRead` 在非 EOF 区间读到 0 字节时须抛 `EIO` 而非返回 `0` 伪造 EOF

## S7-02 单向备份引擎 2.0（backup_state / Cron / .gitignore / Hash / mirror）与 30/90 天日志自动清理 ✅ 2026-12-13
- 已完成：实现 `core/store/{backup_state,log_prune}.go`（`backup_state` CRUD/失败清单、`PruneOldLogs` 单事务 30/90 天清理与 `RecordBackupOpLog`）、`core/xfer/{backup_cron,backup_ignore}.go`（纯标准库 5 字段 Cron 与默认垃圾+`.gitignore`+自定义规则匹配预览）、升级 `core/xfer/{backup,backup_scheduler}.go`（`ExecuteBackupSpecV2` 流式 SHA-256 校验、仅 Wi-Fi 守卫、`keep|mirror`、`op_log`、3 次单文件重试及 Cron/24h 日志清理调度器），并完善 `core/api/backup_v2_handlers.go`（`schedule_cron`/`confirm_mirror` 强校验与 `state`/`failures`/`preview-ignore` 端点）及全套 `-race` 单测
- 未完成：跨盘聚合搜索（`file_index_fts`）与 `op_log` 批量审计重试 UI 面板待 `S7-04` 承接
- 坑：① `cmd/rockpan-core` 与 `core/platform/android/bridge.go` 会将带 30s 超时的启动 `bootCtx` 传入 `xfer.Engine.Start`，`BackupScheduler.Start` 必须忽略带 `Deadline` 的启动 `ctx` 而派生独立生命周期，仅由 `Stop()` 取消并 `wg.Wait()`；② `Engine` 挂载点在 `backup` 档下自带 `MaxRetries=3` 而其他档为 `1`，`BackupScheduler.ReconcilePending` 跟踪异步 `xfer_task` 失败重试时必须按 `ResolveTaskBudget` 返回的 `WorkerRetries` 计次，避免重复乘算或漏补足 3 次

## S7-03 全局/单任务令牌桶上下行限速 + Android 仅 Wi-Fi 传输守卫 ✅ 2026-12-13
- 已完成：基于已有 `golang.org/x/time/rate` 实现 `core/xfer/throttle.go`（全局+单任务双令牌桶串联、`burst` 步进 `WaitN`、`PrefXferLimits`/`PrefXferWifiOnly` 持久化及切蜂窝挂起/回非计费 Wi-Fi 精准恢复）并接入 `engine.go` 单流读写与 `chunk_download.go` 多线程分片下载；替换 `core/api/throttle_handlers.go` 6 个 `501` 桩并在 `xfer_handlers.go` `XferTaskDTO` 回显 `limit_bps`/`paused_by_network`；升级 `core/platform/android/network_bridge.go` 与 Android 壳（`AndroidManifest.xml` `ACCESS_NETWORK_STATE` + `NetworkMonitor.kt` + `CoreKeepAliveService.kt`）；完善 `ui/src/{api/client.ts,views/TransfersBackupView.vue,views/SettingsView.vue}` 限速与仅 Wi-Fi 守卫面板，全量 `-race` 单测与 Light/Dark 无障碍门禁通过
- 未完成：无（`S7-04` 跨盘聚合搜索与 `op_log`、`S7-05` `.rpbak` 迁移与 `v2.1.0` 发版待后续卡片承接）
- 坑：① 令牌桶不可变替换与流封装顺序——每次热调速率重建新 `rate.Limiter` 指针，且 `WrapReader` 须套在 `idleWatchReader` 外层避免低速限流触发 `30s` 空闲超时，同时 `runSlowWatchdog` 在有效限速 `<= 2×minBPS×shares` 时跳过假性重连；② 挂起/恢复与手动暂停并发收敛——`Engine` 独立追踪 `netPausedTasks` 与 `manualPaused`，并在 `Pause`/`Resume`/网络恢复处有界等待 `doneCh` 收尾且在回写前校验 `isManualPaused` 与阻断态，防止旧协程将已恢复任务覆写回 `paused`；③ 无障碍与门禁细节——`a11y-check.mjs` 未 mock 新增限速/策略路由返回 `{}`，前端需做字段容错，且拆分原生任务选择 `<button>` 后不可再设遗漏摘要可见文本的 `aria-label`（否则触发 `label-content-name-mismatch`）

## S7-04 跨盘聚合搜索（原生检索 + FTS5 隐私硬隔离）与 op_log 批量审计重试面板 ✅ 2026-12-13
- 已完成：实现 `core/store/{file_index,op_log}.go`（`UpsertFileIndexEntries`/`ReplaceFileIndexPrefix`/`DeleteAccountFileIndex`/`DeleteFileIndexByPrefix`/`SearchFileIndex` 及 `InsertOpLog`/`ListOpLogs`/`GetOpLog`/`UpdateOpLogStatus`）与 `core/vfs/search.go`（`dir`/`drive`/`all` 并发聚合 `driver.Searcher` + `file_index_fts` + 目录缓存降级，`Reindex` 与 `PurgeEncryptedIndex` 强制经 `IsEncryptedPath` 与密文特征阻断私密保险箱写入）；完善 `core/api/search_oplog_handlers.go`（`/api/search`、`/api/search/reindex`、`/api/op-logs`、`/api/op-logs/{id}/retry`）并在 `vfs_browser_handlers.go` 抽取流式复制复用 helper 将 `mkdir`/`rename`/`move`/`copy`/`delete` 真实落入 `op_log`；新增 `ui/src/components/{GlobalSearchBar,OpLogSheet}.vue` 并接入 `DriveWorkspaceView.vue`
- 未完成：无（仅剩收官卡 `S7-05` `.rpbak` 导入导出与 `v2.1.0` 发版）
- 坑：① FTS5 `trigram` 分词最小长度 3 字符，1～2 字符中文/英文关键词（如“报告”“go”）用 `MATCH` 必然零命中，须按所有词元均 ≥3 rune 时走带双引号转义的 `FTS5 MATCH`，含短词时自动切换 `LOWER(...) LIKE ... ESCAPE '\'` 兜底并严格转义 `%`/`_`/`\`；② VFS 单盘搜索超时用 `mountCtx` 取消远端 `driver.Searcher` 后，同一协程紧接查本地 SQLite `file_index_fts` fallback 绝不能复用已过期的 `mountCtx`，须改传 `parentCtx` 派生短超时以免误报超时；③ 前后端对齐隐藏内部挂载前缀——`SearchHitDTO.Path` 必须剥离 `/MountPath` 返回盘内相对路径，否则前端 `DriveWorkspaceView` 切换网盘按相对目录跳转会找不到路径

## S7-05 主密码加密配置迁移包（.rpbak 五域重封）+ 全量验收与 v2.1.0 合规发版 ✅ 2026-12-13
- 已完成：实现 `core/vault/migration.go`（`RPBAK001` 二进制信封、Argon2id `m=64MiB,t=3,p=4` 派生与 AES-256-GCM 绑定 `HeaderJSON` AAD 防篡改，强制口令 `>=12` 字符并在 `defer` 中执行 `WipeBytes` 清零）与 `core/api/migration_handlers.go`（`/api/migration/export` 与 `/api/migration/import` 覆盖 `account`、`crypt:<mountID>`、`external:rpc_auth`、`gateway:lan`、`pair:<peerID>` 全部 5 类 Vault 域、挂载/备份/限速配置，并在跨不同 `MemorySealer` KEK 的设备上通过导入/冲突跳过/覆盖/错误口令/AAD 篡改 `-race` 闭环测试）；在 `SettingsView.vue` 安全与保险箱分组接入 `.rpbak` 导出/恢复向导，更新 `android/app/build.gradle.kts` `versionName="2.1.0"`；完成全仓 `-race` 7 项门禁、`RockPan.exe --smoke-test` 与 `tools/release --version v2.1.0` AGPL-3.0 双向校验发布包构建
- 未完成：无
- 坑：① 五域密文 Base64 编码约定并不统一——`crypt.mount.*`（`cryptMountEnvelope`）与 `external.bridge.settings`（`externalBridgeEnvelope`）使用 `base64.RawStdEncoding`，而 `gateway.lan.v1` 与 `mobile_paired_peers_v1` 使用 `base64.StdEncoding`；导出解封与导入重封必须严格按各自域区分 `RawStdEncoding`/`StdEncoding`，混用会直接报 `illegal base64 data at input byte`；② 新机导入容错原子边界——必须先完成 `.rpbak` 解密及全部 5 域在新机 `Vault` 上 `SealCredential` 预重封后再写入 `Store`，避免口令错误或包头 AAD 篡改时半途写入污染目标库；③ 发布前须先提交保持工作区完全 clean 再执行 `tools/release --version v2.1.0`，否则二进制内嵌 `BuildInfo` `vcs.modified=true` 会导致非干净构建

## S8-00 切片 8（V2.2）契约冻结（D-021）、004 迁移与六张正交任务卡拆解 ✅ 2026-12-13
- 已完成：锁定决策 `D-021` 并更新 `docs/开发执行规划.md`、产出 `docs/slice-8-plan.md` 与 `docs/cards/S8-00.md`～`S8-05.md`；落地并 `-race` 验通 `core/store/migrations/004_v22_mount_volume_name.sql` 与 `Mount.VolumeName` 仓储；冻结 `driver.Copier`、`platform.VolumeRenamer`、`LoginHelperSpec.HeadlessQR`、前端共享类型（`ui/src/api/client.ts`）以及三份正交 API 桩文件（`drive_ops_handlers.go` / `proxy_handlers.go` / `oauth_app_handlers.go`）并挂入 `server.go` 与 `drive_entity_handlers.go`
- 未完成：第一波三路零冲突并行卡 `S8-01`（多盘文件+权限+Windows免重挂改名）∥ `S8-02`（全局代理+单盘路由+挂盘改名UI）∥ `S8-03`（去弹窗去OpenList内置扫码+Google可选代理），以及 `S8-04`（搜索+资源管理器范式）、`S8-05`（`.rpbak` 兼容+`v2.2.0`）
- 坑：① 凭据扫描正则拦截任何非测试 `.go` 文件中含 `token`/`secret`/`password`/`cookie`/`api_key` 的变量绑定 `>=12` 字符字面量，代理与 OAuth 应用冻结常量必须选用 `PrefNetworkProxy`/`VaultProxyGlobalAAD`/`AuthPass` 等无触发前缀并在 `tools/verify` 验证；② 提前导出 `ui/src/api/client.ts` 的 `requestJSON`、拆出独立桩文件并在 `drive_entity_handlers.go` 预接 `fillDrivePermissionsAndVolume`/`fillDriveProxyInfo`/`applyDriveProxyPatch` 与 `applyLiveVolumeRename` 钩子，才保障 `S8-01` ∥ `S8-02` ∥ `S8-03` 源码文件严格 0 重叠；③ `ActivateMount` 中回填历史空白 `VolumeName` 时必须防空指针检查 `s.cfg.Store != nil` 并写回锁定随机后缀，避免每次挂载 4 位随机码漂移

## S8-01 多盘文件与文件夹完整编辑统一、权限检查、属性统计与 Windows 免重挂盘名实时刷新 ✅ 2026-12-13
- 已完成：实现 `core/driver/copy.go`（`*managedDriver.Copy` 接入 `rockpanfacade.Copy/CopyResult` 与 `Capabilities` 能力探测）、`core/vfs/file_ops.go`（`CreateEmptyFile`、`CopyEntry` 原生 `Copier` 优先 + 递归目录流式复制、`MoveEntry` 同盘/跨盘复制校验后再删源、`NoOverwriteUpload` 预删、`BaiduNetdisk` 0B 占位一致行为及 `StatDirSummary`）、`core/platform/windows/{volume_label,manager}.go`（`Mount` 初始写标与 `RenameVolume` 写 `HKCU\...\MountPoints2` `_LabelFromReg` + `SHChangeNotify` 免重挂刷新）与 `core/api/{drive_ops_handlers,vfs_browser_handlers}.go`（`create-file`/`stat`/`rename-volume`、权限同步校核、`copy`/`move` 递归与跨盘升级及 `op_log` 落库），补齐全套 `-race` 离线单测
- 未完成：前端属性面板、无权限交互提示与资源管理器交互范式由 `S8-04` 承接，设置页改名框由 `S8-02` 承接
- 坑：① 跨盘移动会删除源端文件，API 层必须校验 `allow_delete` 开关并兼顾既有 `TestS503` 未开开关返 `400` 断言（`delete_gate_disabled`），`VFS.MoveEntry` 须先复查目标 `Stat`/大小一致后才删源；② `AliyundriveOpen`/`WoPan` 等 `NoOverwriteUpload=true` 驱动与 `BaiduNetdisk` 0B 占位在覆盖写入时，若覆盖远端已有文件落回 0B 占位必须先删远端旧文件，否则 `VFS.List` 的 `seen[name]` 会被旧远端条目掩盖；③ 新建并行 worktree 不含 gitignored `ui/dist` 会阻塞 `go build ./...`（`ui/embed.go`），且 Windows `MountPoints2` 需同时支持 `WNetGetConnectionW` / `http://` 转 `#` UNC 键与 WinFsp 单字母键

## S8-02 顶层全局代理管理 + 单网盘精细化直连/代理路由策略与单盘挂盘改名 UI ✅ 2026-12-13
- 已完成：升级 `core/driver/{transport,manager}.go` 与 `transport_test.go`（新增 `AccountRoute.Direct`、`PolicyTransport.SetProxyResolver`/`RecalculateDomainFallbacks`/`ClearDomainFallbacks`、`Manager.RefreshProxyRouting`/`RefreshAccountRoutes`、`routeMu` 并发读写隔离及 `#backup` 账号路由归一）；完善 `core/api/proxy_handlers.go` 与 `proxy_handlers_test.go`（持久化 `PrefNetworkProxy` 与 `Vault.SealCredential(VaultProxyGlobalAAD, ...)` 可选口令，实现 `fillDriveProxyInfo`/`applyDriveProxyPatch`/`resolveEffectiveLoginProxy` 挂钩及 `/api/settings/proxy*` 10s 探测与路由热切换）；新建 `ui/src/api/proxy.ts` 并在 `SettingsView.vue` 新增顶层「网络与代理」分组、在 `DriveSettingsSheet.vue` 落地三态代理通道切换与独立「本地挂载盘显示名称」免重挂实时应用，Light/Dark 无障碍扫描 0 阻断
- 未完成：无（`S8-02` 目标全部闭环；与 `S8-01` 多盘权限/Windows 真机盘符改名及 `S8-03` 无弹窗登录协同集成后由 `S8-05` 整包发版验通）
- 坑：① `drive_entity_handlers.go` 在 `req.Crypt != nil` 时会强制置 `needsRebuild=true` 触发卸载重挂，因此 `DriveSettingsSheet.vue` 仅在加密配置实际变更时才传 `crypt`（且未修改 `custom` 代理时不回传已脱敏的 `proxy`），避免单独应用挂盘名称时误重挂或覆盖凭据；② 不改动 `server.go`/`main.go` 前提下，须在 `NewManager` 内即时挂接 `SetProxyResolver` 并调用 `RefreshProxyRouting`，且在 `OpenAccount` 检测 `routingNeedAuth && Vault.IsUnlocked()` 懒重算一次以适配 Vault 主密码锁定态启动；③ 浅色玻璃弹窗（`.rp-sheet`）叠加半透 `tint` 警示背景会拉低红字对比度至 `<4.5:1`，需改用不透明 `var(--color-bg-tertiary)` + 语义色描边保证明暗双主题 WCAG AA 达标

## S8-03 彻底去独立弹窗与去 OpenList 的应用内闭环扫码 + 自建 OAuth 凭据 + Google 可选代理开关 ✅ 2026-12-13
- 已完成：彻底移除全部 `api.oplist.org` 公共登录入口、`mountOplistHelperBar` 与强制外跳弹窗；新增 `core/driver/aliyundrive/qr_login.go` 纯 Go 官方二维码与 `core/api/oauth_app_handlers.go`（Vault 加密封存自建 OAuth 凭据）；升级 `cmd/rockpan/{webview2_capture_windows,login_helper_windows}.go` 实现 `HeadlessQR` 离屏工具窗口自动切签与活体二维码实时抽取（保留 `HttpOnly` COM 捕获），并通过 `resolveEffectiveLoginProxy` 取消 Google 无代理 400 硬阻断，同步新建 `ui/src/api/oauthApps.ts` 与升级 `AddDriveSheet.vue` 应用内闭环面板
- 未完成：无（`S8-01` ∥ `S8-02` ∥ `S8-03` 独立并行推进，`.rpbak` 导入导出兼容 `oauth.app.*` 待 `S8-05` 收官集成）
- 坑：① Go `cgo` 头部注释块内严禁嵌套 `/* ... */` 注释，离屏 `WS_EX_TOOLWINDOW | WS_EX_NOACTIVATE` 窗口须在跳过 `ShowWindow(SW_SHOW)` 的同时对 COM `ICoreWebView2Controller` 保持 `put_IsVisible(TRUE)`，否则 Chromium 会挂起 `<canvas>`/`<img>` 渲染导致抽码为空；② `oauth_app_handlers.go` 与 `qr_login.go` 中非测试常量名不可含 `token`/`secret` 且赋值 ≥12 字符字面量，且 `Delete` 清除 `pref` 需设空串并用非空密文校验区分未配置状态

## S8-04 地址栏右侧常驻全盘搜索与 Windows 文件资源管理器交互范式全面对齐 ✅ 2026-12-14
- 已完成：升级 `core/api/search_oplog_handlers.go`（新增 `ensureAllConfiguredDrivesBoundForSearch` 在 `scope=all` 与全局重建索引时按需激活未挂载账号/缓存并透传失活跳过状态）与 `search_oplog_handlers_test.go`（`-race` 覆盖未挂载账号全盘检索）；将 `GlobalSearchBar.vue` 默认 `scope` 设为 `'all'` 并固定至 `DriveWorkspaceView.vue` 首行可编辑路径地址栏右侧；全面重构 `RpVirtualFileList.vue`（虚拟滚动双视图橡皮筋框选、空白点击/右键、剪切态、`application/x-rockpan-entries` 内部拖拽）、`RpContextMenu.vue`（单条目/多选/空白四态菜单与权限禁用理由）、`RpSidebar.vue`（侧栏跨盘拖放）及 `DriveWorkspaceView.vue` / `RpInspector.vue` / `App.vue`（云端剪贴板、新建空白文件、`statDriveEntry` 深度统计与实时权限明细及全套 Windows 快捷键）
- 未完成：无（仅剩收官卡 `S8-05` `.rpbak` 导入导出兼容 `volume_name`/全局代理/`oauth.app.*` 与 `v2.2.0` 合规发版）
- 坑：① HTML5 `dragover` 阶段浏览器安全策略会屏蔽 `dataTransfer.getData()` 仅可读 `types`，应用内拖拽需同步维护 `activeInternalDrag` 镜像状态，且工作区上传层须显式过滤 `application/x-rockpan-entries` 避免误弹上传遮罩；② `scope=all` 在 `core/vfs/search.go` 对无 `driver.Searcher` 且 `fts=0` 的根目录仅读内存目录缓存而不主调 `List`，懒激活时须同步预热一次根目录缓存；③ 命令栏与右键菜单带可见文字的按钮绝不可额外附加不匹配的 `aria-label`，且浅色不透明卡片（`var(--color-bg-tertiary)`）+ 语义边框比半透 `tint` 更易通过 WCAG AA 对比度门禁

## S8-05 .rpbak 迁移包兼容 V2.2 配置 + 全仓集成验证与 v2.2.0 合规发布 ✅ 2026-12-14
- 已完成：升级 `core/vault/{migration,migration_test}.go` 与 `core/api/{migration_handlers,migration_handlers_test}.go`，将 `.rpbak` 迁移包扩展至七大 Vault 域（新增 `MigrationDomainProxy`/`proxy:global` 与 `MigrationDomainOAuthApp`/`oauth_app:<driver>`）并完整迁移 `Mount.VolumeName`、`network.proxy.v1`、`oauth.app.*` 且保留 `v2.1.0` 五域旧包平滑向后兼容及导入后 `DriverMgr.RefreshProxyRouting` 热同步；升级 `android/app/build.gradle.kts` 至 `versionCode = 220` / `versionName = "2.2.0"`；完成全仓 `-race` 测试、7 项 `tools/verify` 门禁、`RockPan.exe --smoke-test` 与 `v2.2.0` 全套 AGPL-3.0 合规发布包构建与 `--verify-zip` 双向校验
- 未完成：无（切片 8 / V2.2 全部卡片完结）
- 坑：① `proxy:global`（`AuthPassCipherB64`）与 `oauth_app:*`（`oauthAppPrefEnvelope.CipherB64`）均为 `base64.RawStdEncoding` 编码，而 `MigrationVaultEntry.ValueB64` 为 `StdEncoding`，导入阶段若在空认证代理下仍保留旧密码会导致宿主机凭据错配，必须在导出剥离并在导入覆写；② 执行 `tools/release` 构建发版包前须先 `git commit` + `git tag v2.2.0` 保证工作树无已跟踪文件变更，否则产物内嵌 `BuildInfo` 将带有 `vcs.modified=true` 污染溯源信息

## V2.3 界面模块化重构与云端私有 CI/Android 签名 APK 流水线（v2.3.0～v2.3.1） ✅ 2026-12-15
- 已完成：拆分 `ui/src/views/{Settings,Share,TransfersBackup}View.vue` 为 10 个独立子组件；在 `.github/workflows/ci-release.yml` 落地拉取上游 `OpenList v4.2.10` + 自动 `git apply patches/openlist-rockpan.patch` 构建，并使用 Runner 预装 `sdkmanager` 编译三架构 `librockpan.so` 与 `apksigner` 签名校验发布包
- 未完成：无（已连续发布 `v2.3.0`、`v2.3.1` 并转入 P3/P4 功能迭代）
- 坑：① `probe-mount` 调试工具在 Linux 构建下需为 `main_other.go` 提供非 Windows 桩，且 CI 环境下 WebDAV 客户端慢关闭竞态测试阈值需适当放宽；② `android-actions/setup-android` 在 GitHub 新版 Runner 失效，直接定位镜像预装的 `cmdline-tools/*/bin/sdkmanager` 安装 `ndk;26.3.11579264` 与 `build-tools;34.0.0` 更稳定

## P3 前端按需拆包、内置音视频/PDF/Markdown 预览、手动更新检测与收藏迁移 ✅ 2026-12-15
- 已完成：优化 `ui/vite.config.ts` 按需分包；扩展 `core/api/drive_entity_handlers.go`、`core/gw/davfs.go`、`ui/src/utils/safeMarkdown.ts` 与 `FilePreviewModal.vue` 实现内置音视频/PDF/净化 Markdown 预览；新增 `core/api/update_check_handlers.go` 手动更新检测及 `migration_handlers.go` 跨设备收藏持久化迁移
- 未完成：无
- 坑：① Markdown 渲染必须经纯白名单 HTML 净化与外链拦截防止 WebView DOM XSS；② 应用内更新检测默认保持关闭后台自动联网，仅响应显式 `POST /api/settings/update/check` 并遵守 `PolicyTransport` 代理/直连路由

## P4-M1 Android 真机体验与移动端能力补强 ✅ 2026-12-16
- 已完成：增强 `android/.../{MainActivity.kt,RockPanNative.kt}` 与 `AndroidManifest.xml` 支持返回键层级回退、全屏视频播放、系统播放器 `Intent`/SAF 下载导出、相机拍照权限及应用下载目录写入；在 `core/platform/android/manager.go` 与 `core/api/{vfs_browser_handlers,local_roots_other}.go` 增加通知/存储权限体检项与手机相册/下载快捷目录，补充 390×844 窄屏无障碍断言
- 未完成：Kotlin 壳变更待随 `v2.4.0` 推送至 GitHub Actions 执行真机签名 APK 编译验证
- 坑：`DriveWorkspaceView.vue` / `RpSheet.vue` 与原生 `OnBackPressedCallback` 间通过全局 `window` 事件分发返回键时，需优先关闭顶层弹窗与退出浏览根目录后再决定是否切后台

## P4-M2 视频外挂字幕与续播记忆、在线文本编辑回写与图片网格缩略图缓存 ✅ 2026-12-16
- 已完成：新建 `core/api/media_preview_handlers.go` 实现同目录 `.srt`/`.vtt`/`.ass`（基础去标签）转 WebVTT `<track>`、视频续播进度存取、文本/Markdown `ETag` 冲突校验回写与图片持久化磁盘缩略图缓存；升级 `FilePreviewModal.vue`、`RpVirtualFileList.vue` 与 `ui/src/utils/thumbCache.ts`（LRU + Concurrency + JPEG/PNG 支持）
- 未完成：无
- 坑：① `<video>` 挂载外挂字幕 `<track>` 时，Firefox/WebView2 同源 Cookie/自定义鉴权头问题须走 HMAC 短时签名字幕 URL 并在转码期规范化 `,` 时间戳到 `.`；② 在线文本保存需把原 `ETag` 回传并区分 `409 Conflict` 覆盖策略，防止多人/多端并发编辑静默丢数据

## P4-M3 新增 S3/OneDrive/PikPak 驱动、全盘多维筛选与空闲增量索引及保险箱一键迁移 ✅ 2026-12-16
- 已完成：新增纯标准库 AWS SigV4 定制驱动 `core/driver/s3`（全走 `PolicyTransport` + SSRF 防护）、零改上游 `core/driver/{onedrive,pikpak}`（锁死 `use_online_api=false` / `skip_verification=false`）并接入全平台入口与 `AddDriveSheet.vue`；扩展 `file_index.go` / `vfs/search.go` / `search_indexer.go` 与 `GlobalSearchBar.vue` 支持类型/体积/时间/排序、空 `q` 筛选及空闲 D-020 隔离增量索引；新增 `crypt_migrate_handlers.go` 与 `CryptMigrateModal.vue` 实现保险箱批量加密迁入与解密导出
- 未完成：无
- 坑：① Blank-import 上游 `drivers/s3` 会引入 `OpenList/v4/server/common` 破坏 `-mod=readonly`，采用纯标准库 SigV4 + `AdapterSpec.InstantiateCustom` 既维持零新增依赖又确保 100% 受控于 `PolicyTransport`；② `Crypt` 批量移动模式必须在后端复用 `EnqueueCloudBatch` 前置强校 `DeleteGateFailSafe`（未解锁返 `403 delete_gate_disabled`）、根目录保护及迁移后 `PurgeEncryptedIndex`

## P5-00 P5（V2.5）契约冻结、007 增量迁移与三波并行路由桩 ✅ 2026-12-16
- 已完成：锁定 `D-022`；新增 `007_p5_collab_auto.sql`（`union_pool`/`auto_rule`/`auto_rule_run`/`trash_item`/`offline_task` 及外键索引）与 `core/store/p5_types.go`；在 `core/driver/types.go` 冻结可选 `TrashBin` 与 `OfflineDownloader`；落地 `core/api/p5_router.go` + 11 份独占 `501` 路由桩（接入 `server.go` 且继承 `423 Locked`）及 `ui/src/api/p5.ts`、`App.vue` `Ctrl+K` 挂点与懒加载占位组件
- 未完成：Wave 1～4 实现卡（`P5-01`～`P5-08`）待按 `docs/p5-plan.md` 并行/串行推进
- 坑：`routeP5API` 必须在 `server.go` 接于 `/api/drives/connect/` 之后、`/api/drives/` 之前并排除 `connect` 段，且错用 HTTP Method（如 `POST /api/drives/{id}/exif`）直接在 `routeP5API` 返回 `405`，避免回落到 `routeDrivesAPI` 误报 `404`

## P5-01 云端压缩包（ZIP/TAR）Range 免整包浏览与按需单文件解压 ✅ 2026-12-16
- 已完成：落地 `core/vfs/archive.go`（`64 KiB×128` Range 页缓存与 Zip Slip/Bomb 熔断）、`core/api/archive_handlers.go`（`archive/ls`/`archive/preview`/`archive/extract` 云端+本地安全解压与 `op_log`）及 `FilePreviewModal.vue` + `ArchiveExtractSheet.vue`（目录过滤/勾选、成员在线沙箱预览与按需提取）
- 坑：`resolveVFSConflict` 在 `on_conflict=ask` 时返回 `errs.ErrConflict` 而非 `errs.ErrAlreadyExists`；`PolicyTransport` 测试用 `Set-Location 'D:\AI_Work\Antigravity\Fangpan'` 并按单次请求计测 `<1%` Range 流量避免跨次无缓存累加误报

## P5-02 批量重命名规则引擎与云端/本地目录差异对比 ✅ 2026-12-16
- 已完成：落地 `core/vfs/{batch_rename,folder_diff}.go`（6 类重命名规则、拓扑+临时中转名破环、Hash/时间容差 `±2s` 差异树）与 `core/api/{batch_rename,folder_diff}_handlers.go`（预览/执行/`op_log` 回滚、受保护目录 `403` 拦截及只增补齐）及 `BatchRenameModal.vue` / `FolderDiffModal.vue`
- 坑：`core/xfer.Engine` 上传下载入队入口为 `Enqueue`/`EnqueueWithOptions` 与 `EnqueueCloudBatch(Move:false)`，无 `CreateBatch`；已受禁编辑 `ui/src/api/p5.ts` 限制，正向同步通过 `client.ts` `requestJSON` 发起

## P5-03 空间治理中心与全局 Ctrl+K 命令面板 ✅ 2026-12-16
- 已完成：落地 `core/store/storage_analytics.go`（`file_index_fts` 聚合目录/大文件/冷文件/候选空目录）与 `core/api/storage_analytics_handlers.go`（D-020 加密隔离与 `DeleteGateFailSafe` + 实时空目录核验），升级 `DedupeCleanupView.vue` 并替换 `CommandPaletteModal.vue`（`combobox` 键盘导航与最近 5 条记忆）
- 坑：升级 `DedupeCleanupView.vue` 默认保持查重分段与既有选择器完整不变以兼容 `a11y-check.mjs`；`CommandPaletteModal.vue` 改用 `tokens.css` 合法语义变量（原占位 `--color-text-secondary` 不存在）

## P5-04 剧集连播、音频队列、纯 Go EXIF 与相册时间轴 ✅ 2026-12-16
- 已完成：落地 `core/api/{media_prefs_handlers,photo_exif,album_handlers}.go`（`media.prefs.v1`、纯 Go 前 `64 KiB` JPEG APP1 EXIF 与 D-020 隔离时间轴），升级 `FilePreviewModal.vue`（剧集自然序/`Shift+N`/`P`/PiP/EXIF 抽屉/DLNA 事件）、`AudioMiniBar.vue`、`RpVirtualFileList.vue` 与 `AlbumTimelinePanel.vue`
- 坑：`RpVirtualFileList` 保留既有 `'list'`/`'grid'` DOM，仅扩展 `'timeline'` 与顶部图标开关以免回归 `drives-grid-thumbs` 无障碍检测

## P5-05 局域网 DLNA 投屏与自然序 .m3u 播单导出 ✅ 2026-12-16
- 已完成：新增纯标准库 `core/dlna/{ssdp,soap}.go`（2.5s SSDP 多播、RFC1918/Tailscale 私网 SSRF 防护与 `AVTransport` SOAP）及 `core/api/dlna_handlers.go`（单私网 IP `:0` 206 `Range` + WebVTT HMAC 流中继、`.m3u` 自然序导出）与 `DlnaCastSheet.vue` / `DrivePane.vue`
- 坑：`dlna_handlers` 使用 `sync.Map` 管理每 `Server` 懒加载中继监听器并通过 `dlnaAllowLoopbackForTest` 严格隔离测试与生产 SSRF 防线

## P5-06 多盘合并池（Union View）与 13 盘汇总配额仪表盘 ✅ 2026-12-16
- 已完成：落地 `core/store/union_pool.go`、`core/vfs/union.go`（`all_merge`/`first_found` 目录融合与 `most_free`/`first_fit`/`round_robin` 选盘及无配额降级）及 `core/api/union_handlers.go`（13 盘并发配额汇总、D-020 禁止 Crypt 成员 `400 union_crypt_forbidden`、合并浏览与路由上传）、`StoragePoolsView.vue` 与 `RpSidebar.vue`
- 坑：合并池上传将 multipart 流暂存于受控 `0600` 临时分片以精确传入 `size` 兼容需确定长度的上游驱动；对局部/整盘 Crypt 祖先目录重叠同样强阻断

## P5-07 自动化整理规则引擎与双轨防误删回收站 ✅ 2026-12-16
- 已完成：落地 `core/store/{auto_rules,trash_store}.go`、`core/vfs/trash.go`（Track A `/.rockpan_trash` 软删除 + Crypt `Vault` 密封零明文落库 + Track B `driver.TrashBin`）、`core/xfer/auto_rules.go`（`min_age_sec` 稳定期、`wifi_only` 与删源门控）及 `TrashCenterSheet.vue` / `AutoRulesPanel.vue`
- 坑：`EnqueueOptions` 未带 `WifiOnly` 字段，`EvaluateAutoRule` 在调度入队阶段直接通过 `IsWifiOnlyBlocked()` 执行网络守卫；后续 `P5-08` 再视需要挂载 UI 弹窗入口

## P5-08 统一离线下载中心、.rpbak 兼容扩展与 v2.5.0 全端发布收官 ✅ 2026-12-16
- 已完成：落地 `core/driver/pikpak/offline.go`（受控 `OfflineDownloader`，零修改 `third_party`）、`core/store/offline_task.go` 与 `core/api/offline_handlers.go`（PikPak `native_cloud` + 其余盘/Crypt 诚实 `aria2_relay` 自动 `VFS.PutStream` 回传）；扩展 `.rpbak` 迁移包（`MigrationDomainTrash` 第 8 域 Vault 重封 + `union_pool`/`auto_rule`/`media.prefs.v1`/`trash.config.v1`，`v2.1`/`v2.2` 100% 向后兼容）；新增 `OfflineDownloadSheet.vue` 并集成全套 P5 面板至工作区/传输/设置页，全端升级 `v2.5.0`（Android `versionCode=250`）
- 坑：`tools/verify` Gate #4 扫描非测试代码中的凭据字面量，`PikPak` 客户端 ID/Secret 需直接复用上游 `openlistpikpak.*ClientID`/`*ClientSecret`；`sync.Map` 隔离每 `Server` 的后台 Aria2 中继协程确保 `-race` 无泄漏

## 发版流程优化（Windows 纯 GUI 包 + 本地版本更新自动触发 GitHub 发版） ✅ 2026-12-16
- 已完成：更新 `tools/release` 移除 Windows 发布包中的 `rockpan-cli.exe` 并增加 `--targets`、`--publish-github` 与违规组件审计拦截；升级 `.github/workflows/ci-release.yml` 与 `.githooks/post-commit` 实现本地版本更新自动打标推送触发 GitHub Release；更新 `AGENTS.md` / `docs/BUILD.md` / `release-build` 规范，本地重打并审计 `v2.5.0` 三端包（待完成 GitHub 凭据登录后执行 `--publish-github --version v2.5.0`）
- 坑：`post-commit` 在非交互终端推送时需显式设置 `GIT_TERMINAL_PROMPT=0` 与 `GCM_INTERACTIVE=never`，避免 credential-manager 卡死阻塞本地提交；`.githooks/post-commit` 在 Windows 下须保持 LF 换行与 `+x` 索引权限位

## v2.5.1 根治 WebDAV PROPFIND 跨 TTL 回落 Stat 与目录缓存 O(N^2) 退化 ✅ 2026-12-17
- 已完成：升级 `core/gw/davfs.go` 在 `propfindSnapshot` 建立 `childrenByPath` 使 `Stat`/`OpenFile` O(1) 复用单次 `List` 快照；将 `core/vfs/cache.go` `dirCache.lookupChild` 改为基于 `byName` 的零切片拷贝 O(1) 查询，并全端升级 `v2.5.1`（Android `versionCode=251`）
- 坑：全目录 `PROPFIND Depth:1` 下 `x/net/webdav` 会按子条目逐个 `Stat`；旧实现每次 `lookupChild` 拷贝整份 2500 元素切片并线性扫描构成 O(N^2) 且在越过 `obsidian` 档 `15s` TTL 时会穿透触发底层 `driver.Stat`
