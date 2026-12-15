# 切片 8（V2.2 实测体验优化、内置扫码、代理路由与资源管理器范式）执行总览

- **前置里程碑**：切片 7（V2.1 深度增强，`S7-00`～`S7-05`，`v2.1.0` `8a5ba92`/`c3701af`）已全量收官，全仓 49 张卡通过 `-race`、7 项自动化门禁及 AGPL-3.0 合规打包校验。
- **需求来源**：`v2.1.0` 桌面实机试跑后用户提出的 7 项 V2.2 核心优化需求。
- **基线决策**：`D-001`～`D-021`（重点遵循 **D-021** 切片 8 契约边界）。
- **合规约束**：整个切片 8（`S8-00`～`S8-05`）**零新增第三方依赖**（不改 `go.mod`/`package.json`）、**零改动 `third_party/`**、UI 代码严守零字面色值/px 字号与零商标违例。

---

## 1. 7 项需求 → 6 张任务卡映射与工期编排（共 11.0 人日）

| 需求项 | 对应核心内容 | 承接卡片 |
|---|---|---|
| **1. 网盘文件夹与文件管理优化** | `driver.Copier` 原生复制 + 递归文件夹复制/跨盘移动 + 空白文件创建 + `DrivePermissionsDTO` 同步权限检查 + `GET /api/drives/{id}/stat` 属性统计 + 属性/无权限阻断展示 | `S8-01`（后端）+ `S8-04`（前端属性面板与拦截提示） |
| **2. 本地挂载盘名称自定义优化** | `004_v22_mount_volume_name.sql`（`mount.volume_name`）+ 默认 `「XX 网盘 - 4位随机码」` + Windows `MountPoints2` `_LabelFromReg` & `SHChangeNotify` **免重挂实时改名** + 单盘设置页独立改名框 | `S8-00`（契约）+ `S8-01`（Windows/API）+ `S8-02`（设置 UI） |
| **3. 扫码登录内置化改造** | 彻底移除独立登录弹窗与 OpenList（`api.oplist.org`）认证页：`189`/`Quark`/`UC`/`Baidu`/`AliyundriveOpen` 纯 Go 原生二维码，`139`/`WoPan`/`Thunder` 后台无可见窗口 WebView2 抓取官方二维码至应用内面板，`GoogleDrive` 自建或 `.env.release` 应用凭据闭环 | `S8-03` |
| **4. Google 网盘代理配置细化** | 取消 Google 登录强制代理 400 拦截，转为独立可选 `use_proxy` 开关 | `S8-03` |
| **5. 全局代理 + 单网盘代理路由策略** | 顶层「网络与代理」模块（`http`/`https`/`socks5`/`socks5h`、认证凭据 Vault 封存、连通测试、精细化单盘 `direct`/`global`/`custom` 路由、热刷新生效） | `S8-02` |
| **6. 聚合搜索入口布局调整** | `GlobalSearchBar` 固定至可编辑路径地址栏右侧常驻，默认 `scope='all'` 全网盘覆盖 + 后端自动补全未点击网盘搜索 | `S8-04` |
| **7. 交互范式对齐 Windows 文件资源管理器** | 空白点击取消选、虚拟列表/网格橡皮筋框选、应用内拖拽移动/复制、完整上下文右键菜单、`Ctrl+C/X/V` 剪贴板、`Enter`/`F2`/`Del`/`Backspace`/`Alt+↑`/`F5`/`Ctrl+A`/`Ctrl+Shift+N`/`Alt+Enter` 快捷键 | `S8-04` |
| *收官与迁移兼容* | `.rpbak` 五域迁移兼容 V2.2 新增 `volume_name`、`network.proxy.v1`、`proxy:global` 与 `oauth.app.*` + 7 项门禁 + `v2.2.0` 发版 | `S8-05` |

| 卡号 | 状态 | 角色 | 工期 | 核心交付 | 依赖 |
|---|---|---|---|---|---|
| **S8-00** | ✅ `done` | `@arch` | 0.5d | 契约冻结：`D-021`、`004` 迁移、`Copier`/`VolumeRenamer` Go 接口、3 份正交 API 桩与 6 张任务卡拆解 | `S7-05` |
| **S8-01** | 📋 `todo` | `@go` | 2d | 需求 1+2 后端：跨盘/同盘文件与目录完整编辑、`NoOverwriteUpload` 统一、权限 DTO、`stat` 属性统计、Windows `MountPoints2` 免重挂改名 | `S8-00` |
| **S8-02** | 📋 `todo` | `@go`+`@ui` | 2d | 需求 2 UI + 需求 5：顶层「网络与代理」管理与单盘路由、`PolicyTransport` 动态路由热切、`DriveSettingsSheet` 改名与代理切换 | `S8-00` |
| **S8-03** | 📋 `todo` | `@go`+`@ui` | 2.5d | 需求 3+4：彻底移除外部登录弹窗与 `api.oplist.org`、阿里云盘原生扫码、离屏 `HeadlessQR` 抓码、OAuth 应用凭据与 Google 可选代理开关 | `S8-00` |
| **S8-04** | 📋 `todo` | `@go`+`@ui` | 2.5d | 需求 6+7：固定地址栏右侧跨盘搜索 + Windows 资源管理器全套交互范式与属性/权限提示 UI | `S8-00`, `S8-01` |
| **S8-05** | 📋 `todo` | `@go`+`@ui`+`@release` | 1.5d | `.rpbak` 兼容 V2.2 新配置 + 全量 7 项门禁 + 桌面端冒烟 + `v2.2.0` 合规打包 | `S8-01`..`S8-04` |

```text
           ┌──▶ S8-01（多盘文件+权限+Windows免重挂改名 2d）──▶ S8-04（搜索固定右侧+资源管理器交互 2.5d）──┐
S8-00 ✅ ──┼──▶ S8-02（全局代理+单盘路由+挂盘改名UI 2d）─────────────────────────────────────────────────┼──▶ S8-05（.rpbak兼容+v2.2.0 1.5d）
           └──▶ S8-03（去弹窗去OpenList内置扫码+Google可选代理 2.5d）───────────────────────────────────┘
```

---

## 2. 三路并行零冲突白名单矩阵（`S8-01` ∥ `S8-02` ∥ `S8-03`）

`S8-00` 已提前完成所有共享枢纽文件（`core/api/server.go`、`core/api/drive_entity_handlers.go`、`ui/src/api/client.ts`）的路由、DTO 与挂钩拆分，确保第一波 3 个并行 worktree **源码白名单 0 文件重叠**：

| 并行卡 | Go / C 后端独占文件 | 前端 UI 独占文件 | 隔离边界注意事项 |
|---|---|---|---|
| **S8-01** | `core/driver/copy.go`<br>`core/vfs/file_ops{,_test}.go`<br>`core/platform/windows/{manager,volume_label,volume_label_test}.go`<br>`core/api/drive_ops_handlers{,_test}.go`<br>`core/api/vfs_browser_handlers.go` | *（纯 Go 后端卡）* | 通过 `server.go` 预挂的 `fillDrivePermissionsAndVolume` 与 `applyLiveVolumeRename` 生效；不改 `transport.go`/`qr_sessions.go`/`ui/` |
| **S8-02** | `core/driver/{transport,manager,transport_test}.go`<br>`core/api/proxy_handlers{,_test}.go` | `ui/src/api/proxy.ts`<br>`ui/src/views/SettingsView.vue`<br>`ui/src/components/DriveSettingsSheet.vue` | 直接 `import { requestJSON } from './client'`，不改 `client.ts`/`App.vue`/`AddDriveSheet.vue` |
| **S8-03** | `core/driver/aliyundrive/qr_login{,_test}.go`<br>`core/api/oauth_app_handlers{,_test}.go`<br>`core/api/{qr_sessions,auth_channels,drive_connect_handlers,drive_connect_handlers_test}.go`<br>`cmd/rockpan/{webview2_capture_windows,login_helper_windows}.go` | `ui/src/api/oauthApps.ts`<br>`ui/src/components/AddDriveSheet.vue` | 不触碰 `server.go`/`drive_entity_handlers.go`/`client.ts`（通过已有 `LoginHelperSpec.HeadlessQR` 与 `resolveEffectiveLoginProxy` 挂钩协作） |

> 说明：`PROGRESS.md` 仅在各卡合并回 `main` 时按顺序追加末尾三行摘要，源码与卡片文件严格正交无任何冲突。

---

## 3. 数据库增量迁移 `004_v22_mount_volume_name.sql`

- **`mount` 表扩展 1 列**：`volume_name TEXT NOT NULL DEFAULT ''`，用于持久化每个挂载盘独立自定义的本地磁盘显示名称。
- **默认生成策略**：首次建盘或激活尚未命名挂载盘时自动生成并持久化 `「<友好网盘名> - <4位大写随机码>」`（如 `天翼云盘 - A3F9`）；已有旧库历史记录首次激活时一次性补全随机后缀并落盘锁定不漂移。

---

## 4. `S8-00` 已冻结的关键跨层契约

### 4.1 REST API 路由（已全部挂入 `core/api/server.go` 与 `drive_entity_handlers.go`，实现前返回 `501`）

| 归属卡 | Method & Path | 处理器函数（独占文件） |
|---|---|---|
| `S8-01` | `POST /api/vfs/create-file` | `drive_ops_handlers.go#handleVFSCreateFile` |
| `S8-01` | `GET /api/drives/{id}/stat` | `drive_ops_handlers.go#handleStatDriveEntry` |
| `S8-01` | `POST /api/drives/{id}/rename-volume` | `drive_ops_handlers.go#handleRenameDriveVolume` |
| `S8-02` | `GET /api/settings/proxy` | `proxy_handlers.go#handleGetProxySettings` |
| `S8-02` | `POST /api/settings/proxy` | `proxy_handlers.go#handleSaveProxySettings` |
| `S8-02` | `POST /api/settings/proxy/test` | `proxy_handlers.go#handleTestProxySettings` |
| `S8-03` | `GET /api/settings/oauth-apps` | `oauth_app_handlers.go#handleListOAuthApps` |
| `S8-03` | `POST /api/settings/oauth-apps` | `oauth_app_handlers.go#handleSaveOAuthApp` |
| `S8-03` | `DELETE /api/settings/oauth-apps/{driver}` | `oauth_app_handlers.go#handleDeleteOAuthApp` |

### 4.2 关键 Go 可选接口与前端导出契约

- `driver.Copier`（`core/driver/types.go`）：`Copy(ctx context.Context, srcPath, dstDirPath string) error`。
- `platform.VolumeRenamer`（`core/platform/platform.go`）：`RenameVolume(ctx context.Context, letter, newLabel string) error`。
- `api.LoginHelperSpec.HeadlessQR`（`core/api/qr_sessions.go`）：启用后台离屏无窗口二维码抓码模式。
- `ui/src/api/client.ts`：导出 `requestJSON<T>`、`DriveProxyMode`、`DrivePermissionsDTO`、`DriveEntryStatDTO` 及 `createVFSFile` / `statDriveEntry` / `renameDriveVolume`。

---

## 5. 标准验收命令模板

```powershell
# 并行 worktree（例如 S8-01 / S8-02 / S8-03）初始化子模块与前端依赖后执行单卡验证：
$env:PATH = "E:\Dev\go\bin;$env:PATH"
$env:GOFLAGS = "-p=2"
E:\Dev\go\bin\go.exe run ./tools/verify --whitelist "<当前卡片白名单>"
```
