# 切片 3 执行总览（五档场景引擎 + Android SAF DocumentsProvider + 三端 AGPL 发布包）

- **前置里程碑**：
  - 切片 1（`M0-01`～`S1-14`）：五盘多通道登录、Vault 加密保险箱、DAV Class 2 鉴权网关与 Windows 桌面壳闭环；
  - 切片 2（`S2-01`～`S2-06`）：九大网盘全集齐、WinFsp >4GB 原生盘符后端、`core/xfer` 断点续传与单向备份、VFS Crypt 透明加密与分享免转存、Linux 无头守护进程 `cmd/rockpan-core` 与原生 FUSE 挂载闭环。
- **基线决策**：D-001～D-015
- **切片 3 核心目标**：
  1. 落地设计方案 §23 **五档场景配置引擎**（`stream`/`backup`/`transfer`/`docs`/`obsidian`）免重挂热切换、Obsidian 2500+ 小文件与 `If-Match`/`If-None-Match` 完整兼容压测，以及 Windows 开机自启与一键脱敏诊断包导出；
  2. 落地设计方案 §11 **Android 端核心 JNI 桥与 Kotlin 壳**（`librockpan.so` `-buildmode=c-shared`、Android Keystore 平台密钥封装、`DocumentsProvider` 系统文件入口、前台常驻服务、国产 ROM 保活向导、二维码配对及移动端 iOS HIG TabBar 响应式布局）；
  3. 落地设计方案 §13 / §22.8 **三端 AGPL-3.0 合规发布器 `tools/release` 与 CI Matrix**（自动生成 `LICENSE`、`NOTICE`、`THIRD-PARTY-NOTICES.md`、`SOURCE.txt`、`SHA256SUMS.txt`、`sbom.json` 齐全的发布包）。

---

## 卡片总表（4 张卡，粒度 1～2 天）

| 卡号 | 角色 | 工期 | 标题 | 核心白名单 | 前置依赖 |
|---|---|---|---|---|---|
| **S3-01** | `@go`+`@ui` | 1.5d | 五档场景配置引擎（§23）免重挂热切换、Obsidian 压测与一键脱敏诊断包 | `core/vfs/**`, `core/gw/**`, `core/xfer/**`, `core/api/**`, `ui/src/**` | S2-06 |
| **S3-02** | `@go` | 1.5d | Android 核心 JNI 紧凑 JSON 桥 `cmd/rockpan-android`、`core/platform/android` 与 Keystore 封装器 | `core/vault/seal_android.go`, `core/vault/seal_other.go`, `core/platform/android/**`, `cmd/rockpan-android/**` | S2-06 |
| **S3-03** | `@go`+`@ui` | 2d | Android Kotlin 壳工程（`DocumentsProvider`、前台服务、扫码配对）与移动端 iOS HIG TabBar 适配 | `android/**`, `core/api/**`, `ui/src/**` | S3-01, S3-02 |
| **S3-04** | `@release`+`@go` | 1.5d | 三端 AGPL-3.0 合规打包器 `tools/release`、补丁摘要生成与 CI 构建矩阵 | `tools/release/**`, `patches/**`, `.github/workflows/**`, `Makefile`, `THIRD-PARTY-NOTICES.md` | S3-01, S3-02, S3-03 |
