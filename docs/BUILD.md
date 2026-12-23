# RockPan 三端可重现构建指南（BUILD.md）

本文档说明如何从完整源码独立构建 RockPan 的 **Windows 桌面版**、**Linux 无头版（含原生 FUSE）**、**Android 动态库与 APK**，以及如何使用 `tools/release` 生成符合 **GNU AGPL-3.0** 义务的分发包。

---

## 1. 通用前置环境

- **Git**（需拉取 `third_party/openlist` 子模块）：
  ```bash
  git clone --recurse-submodules https://github.com/lcq3327/rockpan.git
  cd rockpan
  ```
- **Go 1.26.4+**（与上游 `OpenList v4.2.10` `go.mod` 基线一致）
- **Node.js 20+ 与 pnpm 9+**（构建内嵌 Vue 3 + HIG 设计令牌静态资源）

先构建前端静态产物（供 Go `//go:embed` 嵌入单二进制）：

```bash
pnpm --dir ui install --frozen-lockfile
pnpm --dir ui run build
```

---

## 2. Windows 桌面单文件版（`RockPan.exe`）

**附加前置**：MinGW-w64 `gcc`（`webview_go` 需要 `CGO_ENABLED=1`）、Windows 10 1803+ 自带 Edge WebView2 Runtime。推荐安装 WinFsp Developer SDK（含 `inc/fuse/fuse.h`）并通过 `-tags winfsp` 启用原生 64 位盘符直写；未传 `-tags winfsp` 且开启 `CGO_ENABLED=1` 时会回退为 WebDAV 兼容模式。

```powershell
$VERSION = "v2.6.5"
$COMMIT  = (git rev-parse --short=12 HEAD)
$BUILT   = (Get-Date).ToUniversalTime().ToString("yyyy-MM-ddTHH:mm:ssZ")

$env:CGO_ENABLED = "1"
go build -tags winfsp -trimpath `
  -ldflags "-s -w -H=windowsgui -X github.com/lcq3327/rockpan/core/version.Version=$VERSION -X github.com/lcq3327/rockpan/core/version.Commit=$COMMIT -X github.com/lcq3327/rockpan/core/version.BuildTime=$BUILT" `
  -o build/RockPan.exe ./cmd/rockpan

# 无窗口全栈自检
.\build\RockPan.exe --smoke-test --gw-addr 127.0.0.1:0 --data-dir "$env:TEMP\rp-smoke"
```

---

## 3. Linux 无头守护进程与 Docker 镜像（`rockpan-core`）

### 3.1 纯静态交叉编译（无需 cgo，任意系统一条命令）

```bash
VERSION=v2.6.5
COMMIT=$(git rev-parse --short=12 HEAD)
BUILT=$(date -u +"%Y-%m-%dT%H:%M:%SZ")

for ARCH in amd64 arm64; do
  CGO_ENABLED=0 GOOS=linux GOARCH=$ARCH \
    go build -trimpath \
    -ldflags "-s -w -X github.com/lcq3327/rockpan/core/version.Version=$VERSION -X github.com/lcq3327/rockpan/core/version.Commit=$COMMIT -X github.com/lcq3327/rockpan/core/version.BuildTime=$BUILT" \
    -o build/rockpan-core-linux-$ARCH ./cmd/rockpan-core
done
```

### 3.2 启用 Linux 原生 FUSE 直连后端（绕开 WebDAV 4GB 限制）

在安装了 `gcc` 与 `libfuse-dev` / `fuse3` 的 Linux 机器上启用 `cgo` + `fuse` 编译标签：

```bash
sudo apt-get update && sudo apt-get install -y build-essential libfuse-dev fuse3
CGO_ENABLED=1 GOOS=linux tags="fuse" \
  go build -tags fuse -trimpath -ldflags "-s -w" \
  -o build/rockpan-core ./cmd/rockpan-core
```

容器部署可直接参见 `deploy/Dockerfile` 与 `deploy/rockpan-core.service`。

---

## 4. Android 核心动态库（`librockpan.so`）与 APK

**附加前置**：Android SDK Platform 34、Android NDK r26+、JDK 17。

```bash
export ANDROID_NDK_HOME=$HOME/Android/Sdk/ndk/26.3.11579264
TOOLCHAIN=$ANDROID_NDK_HOME/toolchains/llvm/prebuilt/linux-x86_64/bin

# 1. arm64-v8a（主力真机）
CC=$TOOLCHAIN/aarch64-linux-android26-clang \
CGO_ENABLED=1 GOOS=android GOARCH=arm64 \
  go build -buildmode=c-shared -trimpath -ldflags "-s -w" \
  -o android/app/src/main/jniLibs/arm64-v8a/librockpan.so ./cmd/rockpan-android

# 2. armeabi-v7a（32 位兼容）
CC=$TOOLCHAIN/armv7a-linux-androideabi26-clang \
CGO_ENABLED=1 GOOS=android GOARCH=arm GOARM=7 \
  go build -buildmode=c-shared -trimpath -ldflags "-s -w" \
  -o android/app/src/main/jniLibs/armeabi-v7a/librockpan.so ./cmd/rockpan-android

# 3. x86_64（模拟器）
CC=$TOOLCHAIN/x86_64-linux-android26-clang \
CGO_ENABLED=1 GOOS=android GOARCH=amd64 \
  go build -buildmode=c-shared -trimpath -ldflags "-s -w" \
  -o android/app/src/main/jniLibs/x86_64/librockpan.so ./cmd/rockpan-android

# 4. 构建 Android APK
cd android && gradle assembleRelease
```

---

## 5. 一键生成 AGPL-3.0 合规分发包与全量验收

发布给任何用户的二进制归档都必须通过 `tools/release` 自动附带 `LICENSE`、`NOTICE`、`THIRD-PARTY-NOTICES.md`、`SOURCE.txt`、`README.txt`、`sbom.json` 与 `SHA256SUMS.txt`：

```powershell
# 校验 CHANGELOG.md 包含当前待发布版本的非空变更记录
go run ./tools/release --check-changelog --version v2.6.5

# 同步 patches/SUMMARY.md 并在 dist/ 生成并校验合规发布包（Windows 仅打包 RockPan.exe，不含 rockpan-cli.exe；Linux 含 rockpan-core + rockpan-cli）
go run ./tools/release --sync-patch-summary --build-local-bundles --version v2.6.5 --out-dir dist

# 按平台筛选构建（如仅构建 Windows 桌面端；加 --require-winfsp 强制校验存在 fuse.h）
go run ./tools/release --sync-patch-summary --build-local-bundles --targets windows --require-winfsp --version v2.6.5 --out-dir dist

# 运行跨平台七项门禁验收
go run ./tools/verify
```

## 6. 本地版本更新自动触发 GitHub Release

仓库内置 `.githooks/post-commit` 与 GitHub Actions（`.github/workflows/ci-release.yml`）联动机制：

1. **首次克隆后在本机启用仓库 Git Hook**（只需执行一次）：
   ```bash
   git config --local core.hooksPath .githooks
   ```
2. **发版前变更记录硬门禁**：自 `v2.6.3` 起，`tools/release`（`ValidateChangelogEntry`）、`.githooks/post-commit` 与 `ci-release.yml` 均强制校验根目录 `CHANGELOG.md` 已包含目标版本节（`## [vX.Y.Z]`），缺漏将直接阻断自动打标与 Release 发布。同时 `ci-release.yml` 的 `publish-release` 会通过 `--extract-changelog` 自动拼接 `CHANGELOG.md` 对应节与 `patches/SUMMARY.md` 作为 GitHub Release Notes；`build-windows-desktop` 会在 `windows-latest` 上安装 WinFsp SDK，实跑 `-tags winfsp -race` 单测与解压后 `RockPan.exe --smoke-test`。
3. **本地版本更新即自动发版**：当在 `main` 分支提交升级 `ui/src/api/client.ts`（`APP_RELEASE_VERSION`）、`android/app/build.gradle.kts`（`versionName`/`versionCode`）与 `CHANGELOG.md` 的 commit 时，`post-commit` 会自动校验一致性、创建对应 `vX.Y.Z` 附注标签并将 `main` 与标签原子推送至 `origin`，直接触发 GitHub Release 全平台构建与发布。
4. **手动补推或按需发版**（如离线提交后补推，或首次发布已有版本）：
   ```bash
   go run ./tools/release --publish-github --version v2.6.5
   ```
   > `.github/workflows/ci-release.yml` 同时支持在仅推送包含未发布版本号的 `main` 提交或推送 `v*` 标签时自动完成 `publish-release`。
