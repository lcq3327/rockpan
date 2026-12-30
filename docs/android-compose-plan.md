# RockPan 安卓纯原生 Jetpack Compose + Material 3 重构规划

> 架构决策真源：`DECISIONS.md` **D-024**（修订 D-019 安卓 WebView UI、D-023 安卓零依赖与 D-020 安卓缩略图磁盘缓存条款）。
> 主仓库基线：`v2.6.7`（`versionCode = 267`）。`third_party/openlist/` 与 `ui/`（桌面端/Web 控制台）保持不动。

---

## 1. 目标架构

```text
┌────────────────────────────────────────────────────────────────┐
│                  android/app (纯原生 Compose UI)                │
│  MainActivity (SplashScreen + Edge-to-Edge + Compose 4-Tab)    │
│    ├── ui/theme/        M3 品牌蓝 + 可选 Android 12+ 动态取色    │
│    ├── ui/screens/      首页 / 文件 / 传输 / 我的 / 保险箱解锁    │
│    ├── data/api/        OkHttp 回环 API 客户端 (Bearer Token)   │
│    ├── data/cache/      Coil 3 双桶私有缓存 (plain / crypt)     │
│    └── data/prefs/      主题 / 动态取色 / 视图偏好               │
│                                                                │
│  保留复用既有原生基础层：                                         │
│    ├── LoginWebViewActivity (仅第三方网盘官方网页授权登录)        │
│    ├── CoreBridge (JNI librockpan.so)                          │
│    ├── RockPanDocumentsProvider + ProxyReadCallback (SAF 挂载) │
│    ├── CoreKeepAliveService / NetworkMonitor / PhotoBackupJob  │
│    └── KeystoreManager                                         │
└──────────────────────────┬─────────────────────────────────────┘
                           │ 127.0.0.1:<port>
                           │ Authorization: Bearer <api_token>
                           │ X-RockPan-Client: android-native
┌──────────────────────────▼─────────────────────────────────────┐
│          Go 核心 (librockpan.so, 50+ 既有 /api/* 接口)           │
│  bridge.go: endpointsSnapshotLocked() 内存返回 api_token        │
│  server.go: checkAPIAuth() 放行 android-native + webview       │
└────────────────────────────────────────────────────────────────┘
```

### 安全与缓存约束
- `api_token` 仅在内存中通过 JNI 传递给 Kotlin，严禁写入 SharedPreferences、磁盘文件或日志。
- `RockPanApiClient` 强制校验目标 Host 为 `127.0.0.1` 或 `localhost`；元数据接口设总超时（连接 10s / 读写 30s），数据流客户端使用 30s 空闲超时且不设短总超时（对齐 D-013）。
- 缩略图缓存落盘于应用私有 `context.cacheDir`：普通目录使用 `thumbs_plain/`（128 MiB），Crypt 加密作用域使用 `thumbs_crypt/`（64 MiB）；一旦收到 HTTP `423` 或触发保险箱锁定/手动清缓存，立即清空 `thumbs_crypt/`。

---

## 2. 安卓依赖与许可证清单（全部 Apache-2.0，兼容 AGPL-3.0 与 compileSdk = 34）

| 依赖 | 版本 | 用途 | 许可证 |
|---|---|---|---|
| `androidx.compose:compose-bom` | `2024.09.03` | Compose 版本矩阵统一 | Apache-2.0 |
| `androidx.compose.material3:material3` | BOM | Material 3 组件库 | Apache-2.0 |
| `androidx.compose.material3:material3-window-size-class` | BOM | 手机/平板自适应断点 | Apache-2.0 |
| `androidx.compose.material:material-icons-extended` | BOM | 图标集 | Apache-2.0 |
| `androidx.navigation:navigation-compose` | `2.8.3` | Compose 路由导航 | Apache-2.0 |
| `androidx.lifecycle:lifecycle-*-compose` | `2.8.6` | 生命周期与 ViewModel | Apache-2.0 |
| `androidx.activity:activity-compose` | `1.9.3` | Edge-to-Edge 与 Activity 集成 | Apache-2.0 |
| `androidx.core:core-ktx` | `1.13.1` | Kotlin 扩展 | Apache-2.0 |
| `androidx.core:core-splashscreen` | `1.0.1` | 消除冷启动闪白 | Apache-2.0 |
| `org.jetbrains.kotlinx:kotlinx-coroutines-android` | `1.9.0` | 异步协程 | Apache-2.0 |
| `org.jetbrains.kotlinx:kotlinx-serialization-json` | `1.7.3` | JSON 序列化 | Apache-2.0 |
| `com.squareup.okhttp3:okhttp` | `4.12.0` | 回环 HTTP 与流客户端 | Apache-2.0 |
| `io.coil-kt.coil3:coil-compose` / `coil-network-okhttp` | `3.0.4` | 缩略图与双桶缓存 | Apache-2.0 |
| `androidx.media3:media3-{exoplayer,ui,session,datasource-okhttp}` | `1.4.1` | 原生音视频播放与后台音频 | Apache-2.0 |
| `androidx.webkit:webkit` | `1.11.0` | 保留既有网页登录容器兼容 | Apache-2.0 |

---

## 3. 分阶段实施路线

### Phase 0：`A0-00` 基建与纯原生骨架（当前，不升版本号，CI 产出 `v2.6.7-ci`）
- 本机安装 ARM64 工具链：Go 1.26.4、JDK 17、Gradle 8.9、Android SDK 34 + build-tools 34.0.0（跳过 NDK）。
- 补录 `D-024`，更新 `AGENTS.md` §1。
- 落地 Go 侧最小鉴权桥接（`bridge.go` 返回 `api_token`、`server.go` 放行 `android-native`）及双端单测。
- 完成 `MainActivity` 去 WebView 化、SplashScreen、Edge-to-Edge、M3 主题、`RockPanApiClient`、`ThumbnailCacheManager`、保险箱解锁页与四 Tab（首页/文件/传输/我的）初始壳。

### Phase 1：纯原生可用闭环 → 发布 `v2.7.0`（`versionCode = 270`）
- **A1-01**：保险箱解锁/锁定 + **「首页」**（多盘总容量与单盘配额卡片、最近文件、离线/相册快捷入口）。
- **A1-02**：**「文件」** 核心浏览与操作（全部网盘与合并池、列表/网格切换记忆、排序、新建/改名/移动/复制/删除、多选批量、右侧「⋯」`ModalBottomSheet` + 避让边缘手势区的左滑快捷操作、顶部可折叠搜索栏 + 横向面包屑 + 下拉刷新 + 主 FAB、上传与系统下载）+ 跨盘全局搜索。
- **A1-03**：全原生媒体预览与播放（Coil 缩略图与双指缩放滑屏看图、Media3 视频/音频倍速/手势亮度音量进度/后台音频通知栏/画中画/外部播放器、文本/Markdown/`PdfRenderer` PDF 预览、加密缩略图分桶与锁屏清理）。
- **A1-04**：13 盘完整添加向导（原生扫码+存图+拉起官方 App、`LoginWebViewActivity`、Custom Tabs OAuth `rockpan://oauth-done`、短信/Token 兜底）。
- **A1-05**：**「传输」** 中心与手机相册备份（实时速度/断点暂停恢复、仅 Wi-Fi 与限速开关、自动相册备份配置与一键触发）。
- **A1-06**：**「我的」** 基础中心（分享链接免转存解析与保存、星标离线缓存管理、主题/动态取色、主密码保险箱、SAF 系统文件打开、ROM 保活引导）。
- **A1-07**：平板/折叠屏双栏自适应精修、预测返回手势、R8 规则校验、更新 `CHANGELOG.md` 升版 `v2.7.0` 发布正式 Release。

### Phase 2：消费级进阶 → 发布 `v2.17.0`（已完成 ✅）
- **A2-01**：云端相册时间轴（按月/日照片墙 + 纯内存 EXIF，严格 D-020 加密隔离）。
- **A2-02**：局域网 DLNA 投屏控制（SSDP 发现 + 自动外挂字幕推送 + 进度遥控）。
- **A2-03**：双轨回收站 + 云端压缩包免整包浏览、安全预览与按需解压。
- **A2-04**：手机-桌面扫码配对（`rockpan://pair`）+ 单盘高级设置/独立代理 + 操作日志重试 + 版本更新检查。

### Phase 3：桌面重运维工具按需补齐（已完成 ✅）
- **`A3-01`～`A3-03`（`v2.18.0` 已完成 ✅）**：目录差异对比与正向补齐、受控三方双向同步（试运行/冲突裁决）、单向增量备份（本机/云盘源、忽略预览、镜像删除二次确认）。
- **`A3-04`～`A3-08`（`v2.19.0` 已完成 ✅）**：去重清理与实盘空目录扫描、批量重命名与一键回滚、自动化整理规则、多盘合并池编排、`.rpbak` 加密配置迁移导出与导入。
- 后续按需项：离线 RPC 下载任务中心。

---

## 4. 本地与 CI 验收门禁
- Go：`go build ./... && go vet ./... && go test -race -count=1 ./core/api/... ./core/platform/android/... ./tools/... && go run ./tools/verify --skip-ui`
- Android：`gradle -p android :app:testDebugUnitTest :app:assembleDebug :app:compileReleaseKotlin`
- CI（`.github/workflows/ci-release.yml`）：NDK r26 编译三架构 `librockpan.so`、打包并签名 universal APK（Phase 0 产出 `v2.6.7-ci` artifact）。
