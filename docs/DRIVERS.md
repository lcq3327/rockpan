# RockPan 已接入网盘驱动能力与安全策略矩阵

> 依据 `AGENTS.md`、`DECISIONS.md`（D-002、D-010～D-015、D-020～D-023）与 `.agents/skills/add-driver/SKILL.md` 维护。
> **核心 9 大主流网盘 + 4 类扩展生态（WebDAV / S3 兼容对象存储 / Microsoft OneDrive / PikPak）共 13 套驱动（15 个适配规范）已全面接入**。除 S3 兼容对象存储采用纯 Go 标准库 SigV4 定制实现（`core/driver/s3`）以便 100% 经由 `PolicyTransport` 路由外，其余驱动均由 `third_party/openlist` submodule 原生提供（零修改上游驱动源码），并由 `core/driver/*` 适配层统一完成清洗、安全策略锁死、登录通道接入及四类错误映射。所有 15 个适配规范均受 `core/driver/all_drivers_contract_test.go` 统一契约测试护航。

---

## 1. 登录通道与双端默认策略

自 `v2.6.3` 起，客户端通过 `GET /api/drives/connect/catalog?client=desktop|android` 按设备形态动态下发默认登录优先级，彻底移除早期独立弹窗与 `api.oplist.org` 公共登录依赖：
- **桌面端**：优先应用内闭环原生二维码 / 浏览器 PKCE OAuth 授权（可复制授权链接），其次短信验证码 / 账号口令。
- **Android 端**：优先系统浏览器 OAuth（Chrome Custom Tabs）/ 应用内隔离官方 HTTPS WebView（`LoginWebViewActivity.kt`）/ 短信验证码 / 账号口令，避免“用手机扫自己屏幕”；二维码退为次选并附带「保存二维码到相册」与「打开对应网盘 App」快捷按钮。
- **全方式自由切换与手动兜底**：除默认连接方式外，所有受支持方式均可手动一键切换；`manual_token` 已解除开发者模式锁定，作为所有网盘的最后兜底方式常驻可用（支持直接粘贴 Token / Cookie 字符串或 JSON 对象）。

---

## 2. 九大网盘总表

| # | 网盘名称 | 上游驱动名 | 桌面端默认通道 | 安卓端默认通道 | `DefaultLinkPolicy` | 关键安全与怪癖约束 |
|---|---|---|---|---|---|---|
| 1 | **天翼云盘** | `189CloudPC`（主）<br>`189Cloud`（备） | 应用内原生二维码 | 短信验证码 / 应用内网页登录 | `LinkPreferProxy` | 默认 `no_use_ocr=true`；保留 `device_id` 防二次验证；主驱熔断降级备驱读；备驱 `189Cloud` 清洗自动兜底 `root_folder_id="-11"` |
| 2 | **中国移动云盘** | `139Yun` | 应用内扫码 / 短信 | 短信验证码 | `LinkAuto` | 默认 `personal_new` + `pc`；自动剥离 `Basic ` 前缀 |
| 3 | **中国联通云盘** | `WoPan` | 应用内原生二维码 | 短信验证码 | `LinkAuto` | 扫码使用官方 Web `clientId="1001000021"` 并携带 `X-YP-Access-Token`；清洗自动兜底 `root_folder_id="0"`；`access_token` 需 ≥16 字节，网页重登会单点互踢 `401` |
| 4 | **百度网盘** | `BaiduNetdisk` | 内置 OAuth 设备码 / 应用内扫码 | 浏览器 OAuth / 应用内网页登录 | `LinkPreferProxy` | **永久硬锁 `download_api="official"`** 与 `use_online_api=false`；清洗自动兜底 `root_folder_path="/"`；官方直链需网关补齐 `User-Agent`；禁止 0B 空文件直接上传 |
| 5 | **谷歌云盘** | `GoogleDrive` | 系统浏览器 PKCE OAuth（支持复制链接） | Chrome Custom Tabs 选号授权 | `LinkMustProxy` | 独立代理开关按需开启；支持直接导入 `client_secret_*.json` 自动填表及 `.rpbak` 跨端迁移；`FallbackDomains` 覆盖 `googleapis.com`/`google.com`；`Bearer` 头强制本机中继；`root_folder_id` 兜底 `"root"` |
| 6 | **夸克网盘** | `Quark` | 应用内原生二维码（`uop.quark.cn`） | 应用内网页登录 | `LinkMustProxy` | 严禁明文 HTTP 的 `QuarkTV`（D-010）；`HttpOnly __puus` 自动旋转并重加密入库；`root_folder_id` 兜底 `"0"`；直链含 `Cookie` 强制中继 |
| 7 | **UC 网盘** | `UC` | 应用内原生二维码（`api.open.uc.cn`） | 应用内网页登录 | `LinkMustProxy` | 严禁明文 HTTP 的 `UCTV`（D-010）；`__puus` 自动旋转加密入库；`root_folder_id` 兜底 `"0"`；强制附带客户端 `Referer`/`UA` 中继 |
| 8 | **阿里云盘**（实验性） | `AliyundriveOpen` | 应用内原生二维码 | 应用内网页登录 | `LinkMustProxy` | D-002 标“实验性”；默认锁死 `use_online_api=false`（D-010），仅支持官方自建开放平台应用或扫码授权；`root_folder_id` 兜底 `"root"`；内置 `callback_concurrency` 并发受控 `RangeReader`；日志脱敏拦截明文 JWT |
| 9 | **迅雷云盘** | `Thunder`（账密）<br>`ThunderExpert`（扫码/令牌） | 应用内扫码（`pan.xunlei.com`） | 账号密码登录 | `LinkPreferProxy` | 自动从 `wdi10.<32hex>` 提取标准 32 位十六进制设备 ID；下载直链需网关补齐客户端 `User-Agent` |

---

## 3. 文件系统能力矩阵

| 驱动名 | `List`（含 >100 自动翻页） | `Link` / Range 流播 | `Put` 上传 | `Mkdir` | `Move` / `Rename` | `Remove` | 旋转凭据自动入 Vault |
|---|---|---|---|---|---|---|---|
| `189CloudPC` / `189Cloud` | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ |
| `139Yun` | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ |
| `WoPan` | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ |
| `BaiduNetdisk` | ✅ | ✅ | ✅（非 0B） | ✅ | ✅ | ✅ | ✅ |
| `GoogleDrive` | ✅ | ✅（二进制文件） | ✅ | ✅ | ✅ | ✅ | ✅ |
| `Quark` | ✅（每页 100 循环拉全） | ✅ | ✅（MD5/SHA1 秒传探测） | ✅ | ✅ | ✅ | ✅（`__puus`） |
| `UC` | ✅（每页 100 循环拉全） | ✅ | ✅（MD5/SHA1 秒传探测） | ✅ | ✅ | ✅ | ✅（`__puus`） |
| `AliyundriveOpen` | ✅（`next_marker` 循环拉全） | ✅（受控并发 `RangeReader`） | ✅ | ✅ | ✅ | ✅（默认回收站） | ✅（`refresh_token`） |
| `Thunder` / `ThunderExpert` | ✅（`next_page_token` 循环拉全） | ✅ | ✅（GCID 秒传 + S3 分片） | ✅ | ✅ | ✅（回收站） | ✅（`captcha_token` / `device_id`） |
| `WebDav` | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ | 按配对/凭据配置保存 |
| `S3` | ✅（ListObjects V2/V1） | ✅（Stdlib SigV4 + Range） | ✅（PutObject） | ✅（目录占位符） | ✅（CopyObject + Delete） | ✅ | 静态 AK/SK 或 Vault 密封 |
| `Onedrive` | ✅（Graph 分页拉全） | ✅ | ✅（分片会话上传） | ✅ | ✅ | ✅ | ✅（`refresh_token`） |
| `PikPak` | ✅ | ✅ | ✅ | ✅ | ✅ | ✅（可选回收站） | ✅（`refresh_token`） |

---

## 4. 扩展网盘与对象存储驱动（WebDAV / S3 / OneDrive / PikPak）

| 驱动名 | 适配目录 | 接入/登录方式 | `DefaultLinkPolicy` | 关键安全与策略约束 |
|---|---|---|---|---|
| `WebDav` | `core/driver/webdav` | URL + 账号口令 / 配对二维码自动接入 | `LinkMustProxy` | 硬锁 `tls_insecure_skip_verify=false`；`root_folder_path` 兜底 `"/"`；禁止本地挂载口令明文泄漏 |
| `S3` | `core/driver/s3` | `s3_config`（Endpoint / Bucket / Region / AccessKey / SecretKey / PathStyle） | `LinkMustProxy` | 纯标准库 SigV4（`AWS4-HMAC-SHA256`）定制实现（零 `go.mod` 新增依赖）；强制 `enable_direct_upload=false` 与 `root_folder_path` 兜底 `"/"`；全部请求经 `deps.HTTPClient`（`PolicyTransport`）；内置 SSRF / Metadata / 非本机明文 HTTP 拦截与原生 `Copier` |
| `Onedrive` | `core/driver/onedrive` | `oauth_browser`（PKCE 授权 + `global`/`cn`/`us`/`de` 多区域选择，或 SharePoint / `refresh_token`） | `LinkMustProxy` | **强制锁定 `use_online_api=false`（D-010）**；支持 Cloudflare Worker 换码与续期（`onedrive_pr`/`onedrive_go`）；`FallbackDomains` 覆盖微软登录与 Graph 域名；`root_folder_path` 兜底 `"/"` |
| `PikPak` | `core/driver/pikpak` | 账密密码（`password`）+ 平台标识归一化 + 可选账号代理 | `LinkMustProxy` | **强制锁定 `skip_verification=false`**；PikPak 域名走 `FallbackDomains` 账号代理兜底；原生云端离线下载适配（`core/driver/pikpak/offline.go`） |
