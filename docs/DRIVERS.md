# RockPan 已接入网盘驱动能力与安全策略矩阵

> 依据 `AGENTS.md`、`DECISIONS.md`（D-010～D-015）与 `.agents/skills/add-driver/SKILL.md` 维护。
> 所有驱动实现均由 `third_party/openlist` submodule 原生提供（零修改上游驱动源码），由 `core/driver/*` 适配层完成清洗、安全策略锁死、页内/多通道登录及四类错误映射。

---

## 1. 已接入网盘总表（当前 7 盘，S2-02 完成后达 9 盘）

| 网盘名称 | 上游驱动名 | 主推登录通道 | 备选登录通道 | 直链策略 | 关键安全与怪癖约束 |
|---|---|---|---|---|---|
| **天翼云盘** | `189CloudPC`（主）<br>`189Cloud`（备） | 页内原生二维码 | 手机短信验证码、账号密码 | `LinkAuto` | 默认 `no_use_ocr=true`；保留 `device_id` 防频繁二次验证；主驱熔断自动降级备驱读 |
| **中国移动云盘** | `139Yun` | 独立隔离扫码弹窗 | 手机号+139邮箱密码+短信验证码、粘贴 `Authorization` | `LinkAuto` | 默认 `personal_new` + `pc`；自动剥离 `Basic ` 前缀 |
| **中国联通云盘** | `WoPan` | 独立隔离扫码弹窗 | 联通手机号+密码+官方短信验证码、手动填令牌 | `LinkAuto` | `access_token` 至少 16 字节（AES 密钥长度）；网页重登会触发单点互踢 `401` |
| **百度网盘** | `BaiduNetdisk` | 独立授权扫码窗 / 自建设备码二维码 | 复制认证链接 / 浏览器回调换码、手动填 `refresh_token` | `LinkPreferProxy` | **永久硬锁 `download_api="official"`**；官方直链要求 `User-Agent: pan.baidu.com` 由网关补齐；禁止 0B 空文件直接上传 |
| **谷歌云盘** | `GoogleDrive` | 复制认证链接 / 系统浏览器授权 | 独立代理弹窗授权、自建 PKCE 本地回调、手动填令牌 | `LinkMustProxy` | 账号级独立 HTTP/SOCKS5 代理（含无 `ctx` 刷新兜底）；`Bearer` 头强制本机中继防泄漏；原生在线文档映射 `ErrNotSupported` |
| **夸克网盘** | `Quark` | 页内原生二维码（`uop.quark.cn`） | 复制网页链接、手动填 `Cookie` | `LinkMustProxy` | 严禁明文 HTTP 的 `QuarkTV`（D-010）；`HttpOnly __puus` 随每次请求旋转并经钩子自动重加密入库；直链含 `Cookie` 强制中继 |
| **UC 网盘** | `UC` | 页内原生二维码（`api.open.uc.cn`） | 复制网页链接、手动填 `Cookie` | `LinkMustProxy` | 严禁明文 HTTP 的 `UCTV`（D-010）；`__puus` 自动旋转加密入库；强制附带客户端 `Referer`/`UA` 中继 |

---

## 2. 文件系统能力矩阵

| 驱动名 | `List`（含 >100 自动翻页） | `Link` / Range 流播 | `Put` 上传 | `Mkdir` | `Move` / `Rename` | `Remove` | 旋转凭据自动入 Vault |
|---|---|---|---|---|---|---|---|
| `189CloudPC` | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ |
| `139Yun` | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ |
| `WoPan` | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ |
| `BaiduNetdisk` | ✅ | ✅ | ✅（非 0B） | ✅ | ✅ | ✅ | ✅ |
| `GoogleDrive` | ✅ | ✅（二进制文件） | ✅ | ✅ | ✅ | ✅ | ✅ |
| `Quark` | ✅（每页 100 循环拉全） | ✅ | ✅（含 MD5/SHA1 秒传探测） | ✅ | ✅ | ✅ | ✅（`__puus`） |
| `UC` | ✅（每页 100 循环拉全） | ✅ | ✅（含 MD5/SHA1 秒传探测） | ✅ | ✅ | ✅ | ✅（`__puus`） |
