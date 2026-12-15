# RockPan 私有 OAuth 配置与打包指南（5 分钟开箱直登）

RockPan 源码仓严格遵守**零密钥入库**红线：公开代码与公开 CI 包中不包含任何百度网盘或 Google Drive 的 `client_id` / `client_secret`。
通过本指南配置本地 `.env.release`（已被 `.gitignore` 忽略），可在构建私有安装包时通过 Go `-ldflags "-X ..."` 自动注入私有 OAuth 凭据，实现：
- **百度网盘**：无需手填开发者参数，直接生成设备二维码，手机百度网盘 App 扫码即刻挂盘（仍严格锁死 `download_api = "official"`）。
- **Google Drive**：自动并行探测本机代理（`7897` / `7890` / `10808` / `10809` / `20171` / `1080` 及 `HTTP_PROXY`/`HTTPS_PROXY`），250ms 内自动填入，一键拉起系统浏览器回环授权并自动关窗挂盘。
- **平滑降级**：使用公开源码直接编译的二进制未注入上述变量时，自动退回个人凭据模式或内嵌网页模式，不影响编译与已有功能。

---

## 第一步：申请个人私有 OAuth 应用（仅需一次）

| 网盘 | 开放平台入口 | 应用类型与关键设置 | 获取字段 |
|---|---|---|---|
| **百度网盘** | [百度网盘开放平台](https://pan.baidu.com/union) | 创建「软件/桌面」应用，开通 `basic` 与 `netdisk` 权限，回调地址填 `http://127.0.0.1` | `AppKey` (`CLIENT_ID`)、`SecretKey` (`CLIENT_SECRET`) |
| **Google Drive** | [Google Cloud Console](https://console.cloud.google.com/apis/credentials) | 启用 **Google Drive API**；在 OAuth 同意屏幕点击 **Publish App（发布生产）**（小范围自用/亲友 ≤100 人免付费审核，仅首次提示「未验证应用 → 高级 → 继续」，不发布则 `refresh_token` 仅 7 天有效）；创建「**桌面应用（Desktop app）**」OAuth 2.0 客户端 ID（天然放行动态端口 `http://127.0.0.1:<port>/callback`） | `客户端 ID`、`客户端密钥` |

### 统一三端网页授权与安卓拉回体验

- **Windows / Linux 桌面端**：在添加向导点击「在浏览器中打开 谷歌云盘 授权」，即通过系统原生默认浏览器完成 Google 登录（支持自动或按需开启本机代理），回调 `http://127.0.0.1:<port>/callback` 后自动 PKCE 换码、加密入库并关闭标签页/完成挂盘。
- **Android 端**：通过零闭源依赖的 **Chrome Custom Tabs** 拉起系统浏览器，天然复用手机 Chrome 已登录的 Google 账号选号授权（免重新输密码）；回调页自动触发 `rockpan://oauth-done` 深链把 RockPan 拉回前台并即时刷新授权结果。

---

## 第二步：选择注入模式并创建 `.env.release`

先将模板复制到仓库根目录（该文件匹配根目录 `.gitignore` 中的 `.env.*`，不会被 `git add`）：

```powershell
# PowerShell（仓库根目录执行）
Copy-Item deploy\oauth-release.env.example .env.release
```

```bash
# bash（Linux / macOS）
cp deploy/oauth-release.env.example .env.release
```

| 方案 | 适用场景 | `.env.release` 填写项 | 说明 |
|---|---|---|---|
| **模式 A：直连私有注入** | 个人自用 / 信任熟人内部分发 | 填写 `ROCKPAN_BAIDU_CLIENT_ID`、`ROCKPAN_BAIDU_CLIENT_SECRET`、`ROCKPAN_GOOGLE_CLIENT_ID`、`ROCKPAN_GOOGLE_CLIENT_SECRET`，`ROCKPAN_OAUTH_WORKER_URL` 留空 | 零外部服务器依赖；百度优先走原生设备扫码，Google 走本地 PKCE 回环换码 |
| **模式 B：Cloudflare Worker 云端换码** | 需向更多亲友分发且不想让二进制携带 `client_secret` | 仅填写 `ROCKPAN_BAIDU_CLIENT_ID`、`ROCKPAN_GOOGLE_CLIENT_ID` 与 `ROCKPAN_OAUTH_WORKER_URL=https://你的域名.workers.dev`，两个 `*_SECRET` 留空 | `client_secret` 仅存放在 Cloudflare Workers 加密环境变量，本地二进制零私钥 |

### 若选用模式 B：3 步部署 Cloudflare Worker

1. 在 Cloudflare Dashboard 创建新 Worker（或使用 `wrangler init`），将 [deploy/oauth-worker/worker.js](../deploy/oauth-worker/worker.js) 内容粘贴部署。
2. 在 Worker **Settings → Variables and Secrets** 中添加 4 个 Secret：
   `BAIDU_CLIENT_ID`、`BAIDU_CLIENT_SECRET`、`GOOGLE_CLIENT_ID`、`GOOGLE_CLIENT_SECRET`。
3. 在本地访问 `https://<你的Worker域名>/health`，确认返回 `{"ok":true,"baidu":true,"google":true}` 后，将域名填入 `.env.release` 的 `ROCKPAN_OAUTH_WORKER_URL`。

---

## 第三步：一键构建私有安装包（不打印任何密钥）

`tools/release` 默认会自动检查仓库根目录的 `.env.release`（也可用 `--oauth-env` 显式指定路径）：

```powershell
# Windows 桌面端 + Linux 无头端全套 AGPL-3.0 合规包（自动注入 .env.release）
E:\Dev\go\bin\go.exe run ./tools/release --sync-patch-summary --build-local-bundles --version v2.0.0 --out-dir dist

# 如需显式指定自定义配置路径：
E:\Dev\go\bin\go.exe run ./tools/release --oauth-env C:\secure\rockpan-oauth.env --build-local-bundles --version v2.0.0 --out-dir dist
```

```bash
# Linux / NDK 环境构建 Android 动态库 librockpan.so（同样自动注入私有 OAuth）
go run ./tools/release --oauth-env .env.release --build-android-so --android-arch arm64 --android-cc "$ANDROID_NDK_HOME/toolchains/llvm/prebuilt/linux-x86_64/bin/aarch64-linux-android26-clang" --version v2.0.0
```

> [!IMPORTANT]
> **安全红线提醒**
> - `tools/release` 在构建日志与报错回显中会自动遮罩所有注入密钥，且 `sbom.json` 不记录 `-ldflags`。
> - 启动后可通过 `GET /api/auth/capabilities`（需 WebView 同源会话头）核验注入是否生效；该接口仅返回布尔可用性与遮罩标签，**绝不返回**任何 `client_secret` 或完整凭据。
