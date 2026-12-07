# HANDOFF — 会话交接快照

> 覆盖写，不追加。规则见 .agents/rules/handoff.md。

**更新时间**：2026-12-07 09:06
**当前卡**：S3-03  Android Kotlin 壳工程（DocumentsProvider、前台服务、扫码配对）与移动端 iOS HIG TabBar 适配
**交接原因**：按用户“完成一步即 handoff out”指令，本轮已连续交付 `S3-01`（`022d771`）与 `S3-02`（`3e1d509`），现创建 `S3-03` 并交接

## 目标

基于 `S3-02` 已落地的 `cmd/rockpan-android` 紧凑 JSON 核心桥，新建 `android/` Kotlin 壳工程（硬件 `AndroidKeyStore` 根材料保护、`DocumentsProvider` 系统存储入口、常驻前台服务 + 30s 断线自愈），补齐 PC ↔ 手机可信局域网配对二维码接口，并完成移动端 iOS HIG 底部 `TabBar` + `Large Title` 响应式布局适配。

## 已完成（本轮）

- `core/vfs/profile.go`、`core/gw/server.go`、`core/api/diagnostics.go`、`ui/src/views/AccountsMountsView.vue`：落地五档场景参数免重挂热切换、Obsidian 2,500 小文件无 N+1 压测与一键零凭据脱敏诊断包 `.zip`（`022d771`）
- `core/vault/{keystore_bridge.go,seal_android.go,seal_linux.go}`：落地 Android Keystore 硬件根密钥桥接封装器，隔离 `linux && !android` 编译标签并完成竞态单测（`3e1d509`）
- `core/platform/android/{manager.go,rom_guide.go,pairing.go,bridge.go}`、`cmd/rockpan-android/{main.go,main_nocgo.go,jni_android.go}`：落地紧凑 JSON SAF 调度器、国产 ROM 保活分步向导、私网配对安全校验与 `c-shared` JNI 原生绑定（`3e1d509`）
- `docs/cards/S3-03.md`：已定义 `S3-03` 目标、白名单与验收命令

## 下一步（按顺序执行）

1. 先执行下方验证命令确认基线全绿，阅读 `docs/cards/S3-03.md`、`core/platform/android/bridge.go`、`cmd/rockpan-android/jni_android.go` 与 `ui/src/App.vue`。
2. 新建 `android/` Gradle Kotlin 壳工程（`AndroidManifest.xml`、`RockPanNative.kt`、`KeystoreManager.kt`、`RockPanDocumentsProvider.kt`、`CoreKeepAliveService.kt`、`MainActivity.kt`），精确对接 `Java_io_rockpan_app_core_RockPanNative_*` 与紧凑 JSON 协议。
3. 新建 `core/api/android_pair_handlers.go` 并更新 `core/api/{server.go,server_test.go}`：暴露桌面端生成可信局域网配对二维码、配对码校验与国产 ROM 分步保活指引接口。
4. 新建 `ui/src/components/RpTabBar.vue` 并更新 `ui/src/{App.vue,api/client.ts}`、`ui/src/components/RpSidebar.vue`、`ui/src/views/{PreflightView.vue,SettingsView.vue}`：实现窄屏/Android 自动切换底部 `TabBar` + `Large Title`、展示 ROM 保活分步引导与局域网配对二维码。
5. 运行 `docs/cards/S3-03.md` 全部验收命令与 `tools/verify`，通过后置 `S3-03.md` 为 `done`、更新 `PROGRESS.md`、提交并推进收官卡 `S3-04`。

## 已知问题

- 本机 Windows 开发环境未预装 Android Studio / Gradle SDK，`android/` Kotlin 工程需保持标准 AGP 8 + Kotlin DSL 结构与完整源码供 `S3-04` CI Matrix NDK/Gradle 镜像编译，本机重点跑通 Go 侧配对 API 单测、UI 构建与桌面冒烟。
- 宿主机 `GOPATH`/`GOCACHE`/`pnpm` 位于 `E:\Dev`，执行 `go`、`pnpm`、`git commit` 时需申请宿主机权限。

## 验证命令

```powershell
E:\Dev\go\bin\go.exe run ./tools/verify --whitelist "docs/cards/S3-03.md,HANDOFF.md"
```

## 上次运行结果

```
| # | 检查项 | 结果 | 备注 |
|---|---|---|---|
| 1 | go build & go vet | ✅ PASS | 0 error |
| 2 | go test | ✅ PASS | 通过 (./tools/..., ./core/...) [-race] |
| 3 | 上游边界 (third_party) | ✅ PASS | 无改动 |
| 4 | 凭据与安全扫描 | ✅ PASS | 0 命中（凭据/PAT/TLS/0.0.0.0） |
| 5 | 前端构建与 UI 规范 | ✅ PASS | pnpm build 通过，0 字面色值/字号 |
| 6 | 白名单守门 | ✅ PASS | 2 个改动文件全部在白名单内 |
```

## 不要做什么

- 严禁修改 `third_party/openlist/**`
- 严禁在 UI 中使用 `#xxx`、`rgb()`、`rgba()` 字面色值或字面 `px` 字号
- 严禁在 Android 界面底部绘制 iOS 返回手势横条或在 Windows 左上角绘制红黄绿交通灯
