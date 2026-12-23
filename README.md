# RockPan — 三端统一网盘聚合挂载客户端

RockPan 是一款基于 **Go + Vue 3 + Kotlin（Android）** 构建的本地优先、零密钥入库的多网盘统一聚合挂载客户端，遵循 **GNU AGPL-3.0** 协议开源。核心驱动层隔离封装自上游 `OpenList v4.2.10`（零修改上游驱动源码）并结合原生安全适配层，实现统一盘符/SAF 挂载、高并发断点续传、跨盘聚合搜索、加密保险箱与跨端迁移。

---

## 核心特性

- **三端原生挂载体验**
  - **Windows 桌面端（`RockPan.exe`）**：基于 WebView2 单文件 GUI，支持 **WinFsp 原生盘符**（突破 WebDAV 4GB 单文件限制）与 **WebDAV 回环能力令牌挂载**（`/dav/<token>/...`，免绕开 Win11 家庭版 `BasicAuthLevel=1`），支持免重挂实时修改显示盘名。
  - **Android 真机端**：内嵌 Go `c-shared` 动态库 `librockpan.so` 与原生 `DocumentsProvider`（SAF 系统文件管理接入），提供应用内隔离官方 HTTPS 登录页（`LoginWebViewActivity`）、扫码存相册辅助、全屏视频播放、`JobScheduler` 相册自动备份与 `512 MiB` 星标文件有界 LRU 离线缓存。
  - **Linux / NAS 无头端（`rockpan-core`）**：支持纯静态无依赖交叉编译及原生 FUSE 挂载，内置可选 `--web-console` Web 管理面板、Argon2id 口令限流及只读外链分享 `/share/{key}`（见 [NAS_DOCKER.md](docs/NAS_DOCKER.md)）。
- **双端智能登录优先级**：通过 `/api/drives/connect/catalog?client=desktop|android` 按设备形态排序连接方式（桌面端优先二维码/网页授权；安卓端优先浏览器 OAuth / 应用内隔离网页登录 / 短信口令，扫码次选），全端开放所有可用方式及末尾 `manual_token` 兜底自由切换。
- **高效传输与协作**：多块并发传输引擎、断点续传、限速档位与仅 Wi-Fi 守卫、三方状态受控双向同步（默认双保留冲突副本）、多盘合并池（Union View）、空间治理与批量重命名/目录差异对比、自动化整理规则与双轨防误删回收站、统一离线下载中心。
- **媒体预览与跨盘检索**：内置净化 Markdown / PDF / 音视频预览（外挂 `.srt`/`.vtt` 字幕转 WebVTT 与断点续播记忆）、在线文本编辑并发冲突保护、图片缩略图缓存、纯 Go EXIF 相册时间轴、局域网 DLNA 投屏与自然序 `.m3u` 导出、SQLite FTS5 `trigram` 跨盘聚合检索。
- **安全删除门控与可追溯运维**：默认拦截破坏性删除操作，完整记录 `op_log` 操作审计与回滚支持；提供全局底部状态栏（`RpStatusBar`）实时监控上下行速率、挂载盘数、驱动后端与健康预警。

---

## 已接入网盘与协议（13 套 / 15 个适配规范）

| 分类 | 网盘 / 协议 | 驱动标识 |
|---|---|---|
| 主流网盘（9 大） | 百度网盘、天翼云盘（含主/备双线路）、移动云盘、联通云盘、谷歌云盘、夸克网盘、UC 网盘、阿里云盘（实验性）、迅雷云盘（含标准/高级模式） | `BaiduNetdisk`、`189CloudPC`/`189Cloud`、`139Yun`、`WoPan`、`GoogleDrive`、`Quark`、`UC`、`AliyundriveOpen`、`Thunder`/`ThunderExpert` |
| 扩展生态（4 类） | WebDAV、S3 兼容对象存储（R2 / MinIO / OSS / AWS S3）、Microsoft OneDrive（Global / 世纪互联 / US / DE）、PikPak | `WebDav`、`S3`、`Onedrive`、`PikPak` |

各驱动的能力矩阵、安全硬锁与默认直链策略详见 [docs/DRIVERS.md](docs/DRIVERS.md)。

---

## 隐私与安全承诺

- **本地零明文落盘**：所有网盘凭据、代理口令、自建 OAuth 应用密钥均经 **Argon2id + 系统硬件密钥（DPAPI / Android Keystore / `0600` Keyfile）+ AES-256-GCM（AAD 域隔离）** 加密存入本地 SQLite；支持整盘或局部 `/私密保险箱` 端到端加密（强制与搜索索引、相册时间轴、离线缓存与合并池物理隔离）。
- **零密钥源码仓**：公开代码库不含任何网盘 `client_id` / `client_secret`；百度/Google/OneDrive 一键登录支持通过私有 `.env.release`、Cloudflare Worker 或 GitHub Actions Secrets 在发版期按需注入。
- **默认禁用第三方在线刷新**：除用户显式同意的通道外，强制锁死 `use_online_api=false`、`download_api="official"`、`tls_insecure_skip_verify=false` 与 `skip_verification=false`。
- **加密迁移备份（`.rpbak`）**：支持导出主密码保护的 `.rpbak` 跨设备全量迁移包，在新机预重封后原子导入。

---

## 安装与从源码构建

- **直接下载**：前往 [GitHub Releases](https://github.com/lcq3327/rockpan/releases) 下载对应平台归档（Windows `windows-amd64`、Android `android-universal`、Linux `amd64`/`arm64` headless），建议核对同页 `SHA256SUMS.txt`。
- **快速源码构建**：
  ```bash
  git clone --recurse-submodules https://github.com/lcq3327/rockpan.git
  cd rockpan
  pnpm --dir ui install --frozen-lockfile && pnpm --dir ui run build
  go test -mod=readonly -race -count=1 ./...
  go run ./tools/verify
  ```
  详细跨平台构建（含 WinFsp `-tags winfsp`、Linux FUSE、Android `librockpan.so` 与发版打包）见 [docs/BUILD.md](docs/BUILD.md)。

---

## 文档索引

| 文档 | 说明 |
|---|---|
| [CHANGELOG.md](CHANGELOG.md) | 变更记录与按版本标签快速回退指引（发版硬校验依据） |
| [docs/DRIVERS.md](docs/DRIVERS.md) | 13 套网盘驱动能力矩阵、双端登录方式与安全硬锁 |
| [docs/BUILD.md](docs/BUILD.md) | Windows / Linux / Android 可重现构建与发版流程 |
| [docs/OAUTH_SETUP.md](docs/OAUTH_SETUP.md) | 百度 / Google / OneDrive 私有 OAuth、Cloudflare Worker 与 CI Secrets 配置 |
| [docs/NAS_DOCKER.md](docs/NAS_DOCKER.md) | NAS / Docker 无头控制台与反向代理部署指南 |
| [docs/UPSTREAM.md](docs/UPSTREAM.md) | 上游 `OpenList v4.2.10` 隔离策略与补丁溯源 |
| [DECISIONS.md](DECISIONS.md) | 关键架构与安全决策记录 |

---

## 开源协议与上游声明

本项目遵循 **GNU Affero General Public License v3.0（AGPL-3.0）** 分发，完整协议文本见 [LICENSE](LICENSE)，第三方声明与修改摘要分别见 [NOTICE](NOTICE)、[THIRD-PARTY-NOTICES.md](THIRD-PARTY-NOTICES.md) 与 `patches/SUMMARY.md`。所有通过 `tools/release` 产出的官方归档均内置 `sbom.json` 与 `SHA256SUMS.txt`。
