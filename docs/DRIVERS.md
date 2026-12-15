# RockPan 已接入网盘驱动能力与安全策略矩阵

> 依据 `AGENTS.md`、`DECISIONS.md`（D-002、D-010～D-015、D-020）与 `.agents/skills/add-driver/SKILL.md` 维护。
> **核心 9 大主流网盘 + 4 类扩展生态（WebDAV / S3 兼容对象存储 / Microsoft OneDrive / PikPak）共 13 套驱动已全面接入**。除 S3 兼容对象存储采用纯 Go 标准库 SigV4 定制实现（`core/driver/s3`）以便 100% 经由 `PolicyTransport` 路由外，其余驱动均由 `third_party/openlist` submodule 原生提供（零修改上游驱动源码），并由 `core/driver/*` 适配层统一完成清洗、安全策略锁死、登录通道接入及四类错误映射。

---

## 1. 九大网盘总表

| # | 网盘名称 | 上游驱动名 | 主推登录通道 | 备选登录通道 | 直链策略 | 关键安全与怪癖约束 |
|---|---|---|---|---|---|---|
| 1 | **天翼云盘** | `189CloudPC`（主）<br>`189Cloud`（备） | 页内原生二维码 | 手机短信验证码、账号密码 | `LinkAuto` | 默认 `no_use_ocr=true`；保留 `device_id` 防频繁二次验证；主驱熔断自动降级备驱读 |
| 2 | **中国移动云盘** | `139Yun` | 独立隔离扫码弹窗 | 手机号+139邮箱密码+短信验证码、粘贴 `Authorization` | `LinkAuto` | 默认 `personal_new` + `pc`；自动剥离 `Basic ` 前缀 |
| 3 | **中国联通云盘** | `WoPan` | 独立隔离扫码弹窗 | 联通手机号+密码+官方短信验证码、手动填令牌 | `LinkAuto` | `access_token` 至少 16 字节（AES 密钥长度）；网页重登会触发单点互踢 `401` |
| 4 | **百度网盘** | `BaiduNetdisk` | 独立授权扫码窗 / 自建设备码二维码 | 复制认证链接 / 浏览器回调换码、手动填 `refresh_token` | `LinkPreferProxy` | **永久硬锁 `download_api="official"`**；官方直链要求 `User-Agent: pan.baidu.com` 由网关补齐；禁止 0B 空文件直接上传 |
| 5 | **谷歌云盘** | `GoogleDrive` | 复制认证链接 / 系统浏览器授权 | 独立代理弹窗授权、自建 PKCE 本地回调、手动填令牌 | `LinkMustProxy` | 账号级独立 HTTP/SOCKS5 代理（含无 `ctx` 刷新兜底）；`Bearer` 头强制本机中继防泄漏；原生在线文档映射 `ErrNotSupported` |
| 6 | **夸克网盘** | `Quark` | 页内原生二维码（`uop.quark.cn`） | 复制网页链接、手动填 `Cookie` | `LinkMustProxy` | 严禁明文 HTTP 的 `QuarkTV`（D-010）；`HttpOnly __puus` 随每次请求旋转并经钩子自动重加密入库；直链含 `Cookie` 强制中继 |
| 7 | **UC 网盘** | `UC` | 页内原生二维码（`api.open.uc.cn`） | 复制网页链接、手动填 `Cookie` | `LinkMustProxy` | 严禁明文 HTTP 的 `UCTV`（D-010）；`__puus` 自动旋转加密入库；强制附带客户端 `Referer`/`UA` 中继 |
| 8 | **阿里云盘**（实验性） | `AliyundriveOpen` | 独立授权扫码窗（需显式勾选知情同意） | 复制认证链接 / 浏览器授权、自建 OAuth 密钥 + `refresh_token` | `LinkMustProxy` | D-002 标“实验性”；D-010 默认禁用 `api.oplist.org`，仅用户显式同意后按账号放行；内置 `callback_concurrency` 并发受控 `RangeReader`；日志脱敏拦截明文 JWT |
| 9 | **迅雷云盘** | `ThunderExpert`（扫码/令牌）<br>`Thunder`（账密） | 独立隔离扫码弹窗（`pan.xunlei.com`） | 复制网页链接、手动填迅雷账号密码或 `refresh_token` | `LinkPreferProxy` | 自动从 `wdi10.<32hex>` 提取标准 32 位十六进制设备 ID；下载直链需网关补齐客户端 `User-Agent` |

---

## 2. 文件系统能力矩阵

| 驱动名 | `List`（含 >100 自动翻页） | `Link` / Range 流播 | `Put` 上传 | `Mkdir` | `Move` / `Rename` | `Remove` | 旋转凭据自动入 Vault |
|---|---|---|---|---|---|---|---|
| `189CloudPC` | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ |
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

## 3. 扩展网盘与对象存储驱动（WebDAV / S3 / OneDrive / PikPak）

| 驱动名 | 适配目录 | 接入/登录方式 | 直链策略 | 关键安全与策略约束 |
|---|---|---|---|---|
| `WebDav` | `core/driver/webdav` | URL + 账号口令 / 配对二维码自动接入 | `LinkMustProxy` | 硬锁 `tls_insecure_skip_verify=false`；禁止本地挂载口令明文泄漏 |
| `S3` | `core/driver/s3` | `s3_config`（Endpoint / Bucket / Region / AccessKey / SecretKey / PathStyle） | `LinkMustProxy` | 纯标准库 SigV4（`AWS4-HMAC-SHA256`）定制实现（零 `go.mod` 新增依赖）；全部请求经 `deps.HTTPClient`（`PolicyTransport`）；内置 SSRF / Metadata / 非本机明文 HTTP 拦截与原生 `Copier` |
| `Onedrive` | `core/driver/onedrive` | `onedrive_token`（Global / 世纪互联 China / SharePoint，`refresh_token` + 自建应用或 OAuth 授权） | `LinkPreferProxy` | **强制锁定 `use_online_api=false`（D-010）**；Microsoft/Graph 域名走 `FallbackDomains` 账号代理兜底；规范化 SharePoint SiteURL/Region 参数 |
| `PikPak` | `core/driver/pikpak` | 账密密码（`password`）+ 平台标识归一化 + 可选账号代理 | `LinkPreferProxy` | **强制锁定 `skip_verification=false`**；PikPak 域名走 `FallbackDomains` 账号代理兜底；不依赖任何第三方开放中转服务 |
