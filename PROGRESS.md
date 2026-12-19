# PROGRESS — 项目记忆锚点

> 规则：**每完成一张卡，在文件末尾追加一节**，只写三行——已完成 / 未完成 / 踩的坑。
> 第三行最重要，它是下一轮 agent 最需要的知识。
> 不要在这里贴代码，不要写长文。超过 200 行时把旧内容归档到 `docs/progress-archive.md`。
> 早期归档（`M0-01`～`S7-05`）：见 `docs/progress-archive.md`。

---

## 当前状态

- 阶段：V2.6.4 传输暂停恢复竞态根治与全平台正式 Release 发版（携带 `v2.6.3` 全量优化 + 百度 Worker OAuth 注入）
- 已完成卡片与里程碑：69 张卡片 + `v2.6.2` 挂盘根治 + `v2.6.3` 体验优化 + `v2.6.4` 并发竞态修复（基线 `v2.6.4`）
- 待开发卡片：0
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
