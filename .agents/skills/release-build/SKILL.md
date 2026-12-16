---
name: release-build
description: 构建 Windows / Linux / Android 三端产物，并生成符合 AGPL-3.0 的分发包。用户要"出个包""打个版本""发给我朋友"时使用。
---

# 构建与发布

## 版本号

语义化：`v<主>.<次>.<补丁>`，写进 `core/version/version.go` 的 `Version` 变量（用 `-ldflags -X` 注入，不要手改硬编码）。

```bash
VERSION=$(git describe --tags --always --dirty)
```

## 一、Windows

**前置**：Go 1.23+、mingw-w64（cgo 需要）、WebView2 Runtime（Win10 1803+ 通常自带）

```powershell
$env:CGO_ENABLED = "1"
go build -trimpath -ldflags "-s -w -H windowsgui -X main.version=$VERSION" `
  -o dist\rockpan.exe .\cmd\rockpan
```

- `-H windowsgui` 去掉控制台黑窗，**必须加**
- `-s -w` 去符号，体积可减 30%
- 产物验证：双击能起、托盘有图标、关闭后进程退出干净（`Get-Process rockpan` 为空）
- Windows 正式分发包（`RockPan-<ver>-windows-amd64.zip`）**仅打包 `RockPan.exe` 与 7 项 AGPL-3.0 合规文档**，不包含 `rockpan-cli.exe` 等命令行工具（Linux 无头包保留 `rockpan-core` + `rockpan-cli`）

## 二、Linux

**前置**：`gcc`、`pkg-config`、`libwebkit2gtk-4.1-dev`（或 4.0，注意 Ubuntu 22.04 是 4.0，24.04 是 4.1）

```bash
CGO_ENABLED=1 go build -trimpath -ldflags "-s -w -X main.version=$VERSION" \
  -o dist/rockpan ./cmd/rockpan

# 无头版（不带 UI，只跑 WebDAV / FUSE）
CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o dist/rockpan-core ./cmd/rockpan-core
```

打包：
```bash
# AppImage 用 appimagetool，deb 用 nfpm
nfpm package --packager deb --target dist/
```

**WebKitGTK 版本碎片**是最大的坑：用 build tag 分离（`webkit2_41` / `webkit2_40`），或在启动时检测并给出明确提示。

## 三、Android

**前置**：Android NDK r26+、`gomobile`（可选）

```bash
export NDK=$HOME/Android/Sdk/ndk/26.1.10909125
export CC=$NDK/toolchains/llvm/prebuilt/linux-x86_64/bin/aarch64-linux-android26-clang

CGO_ENABLED=1 GOOS=android GOARCH=arm64 \
  go build -buildmode=c-shared -trimpath -ldflags "-s -w" \
  -o android/app/src/main/jniLibs/arm64-v8a/librockpan.so \
  ./cmd/rockpan-core
```

四个 ABI 都要出：`arm64-v8a`（主力）、`armeabi-v7a`、`x86_64`（模拟器）。产物约 25–35MB/ABI。

## 四、AGPL-3.0 合规包（**这一节不能跳**）

你分发二进制给任何人，就必须同时提供对应源码。发布包结构：

```
rockpan-v1.0.0-win64/
├── rockpan.exe
├── LICENSE                  # AGPL-3.0 全文
├── NOTICE                   # 上游 fork 声明 + 修改清单
├── SOURCE.txt               # 源码获取方式（见下）
├── SHA256SUMS.txt
├── sbom.json                # 依赖清单
└── README.txt               # 一段人话说明怎么用、怎么拿到源码
```

**`SOURCE.txt` 的最小内容**：
```
本程序基于 OpenListTeam/OpenList（commit <hash>）修改，依据 AGPL-3.0 分发。
完整对应源码：<仓库地址 或 随包提供的源码归档文件名>
源码归档 SHA256：<hash>
构建方式：见仓库 docs/BUILD.md
```

**`NOTICE` 必须包含**：
- fork 自 OpenListTeam/OpenList，原项目地址、许可证
- 本项目的修改清单（指向 `patches/`）
- 若参考了鸽子下载（AGPL-3.0）的算法思路，注明来源与许可证

**生成依赖清单**：
```bash
go version -m dist/rockpan.exe > sbom.txt        # 内置的模块信息
# 或
syft dist/rockpan.exe -o json > sbom.json
```

**校验和**：
```bash
sha256sum * > SHA256SUMS.txt
```

## 五、发布前检查清单

```
[ ] go build ./... && go vet ./... && go run ./tools/verify 全绿
[ ] git status 干净，没有未提交改动（-dirty 版本号不允许发布）
[ ] third_party/ 无改动（git diff --stat third_party/ 为空）
[ ] LICENSE / NOTICE / SOURCE.txt / SHA256SUMS.txt / sbom.json / README.txt / THIRD-PARTY-NOTICES.md 七项齐全
[ ] Windows 发布包仅含 RockPan.exe，不含 rockpan-cli.exe / rockpan-core.exe
[ ] 本地版本更新已配置 .githooks/post-commit 或通过 --publish-github 推送至 origin 触发 GitHub Release
[ ] 二进制在干净机器上能起（至少在一台没装过开发环境的机器上试一次）
[ ] 卸载/删除后无残留（注册表项、配置目录、挂载点）
```

## 六、不要做的事

- 不要在 Windows 发布包中打入 `rockpan-cli.exe` / `rockpan-core.exe` 等无头命令行二进制
- 不要用 `-buildvcs=false` 隐藏版本信息（会破坏 SBOM 可追溯性）
- 不要为了减小体积去掉 `NOTICE`（许可义务）
- 不要在 `-dirty` 状态下发版
- 不要把 `dist/` 提交进 git
- 不要只打本地 `v*` tag 而不推送至 `origin` 触发 GitHub Release

## 七、一键打包与触发 GitHub 发版

```powershell
# 1. 构建全平台合规发布包（Windows 仅含 RockPan.exe；Linux 保留 rockpan-core + rockpan-cli）
go run ./tools/release --sync-patch-summary --build-local-bundles --version v2.5.0 --out-dir dist

# 2. 启用本地版本更新自动触发 GitHub Release（首次克隆执行一次）
git config --local core.hooksPath .githooks

# 3. 手动推送 main 与标签触发 GitHub Actions Release（.github/workflows/ci-release.yml）
go run ./tools/release --publish-github --version v2.5.0
```
