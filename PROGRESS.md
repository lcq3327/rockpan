# PROGRESS — 项目记忆锚点

> 规则：**每完成一张卡，在文件末尾追加一节**，只写三行——已完成 / 未完成 / 踩的坑。
> 第三行最重要，它是下一轮 agent 最需要的知识。
> 不要在这里贴代码，不要写长文。超过 200 行时把旧内容归档到 `docs/progress-archive.md`。

---

## 当前状态

- 阶段：切片 1～3 已全量交付收官（九大网盘 + Windows/Linux/Android 三端 + 五档场景引擎 + AGPL-3.0 合规发布包全绿）
- 已完成卡片：27（M0-01～03, S1-00～14, S2-01～06, S3-01～04）
- 进行中：无
- 阻塞：无

---

## 模板（新条目照这个写）

```markdown
## <卡号> <卡片标题> ✅ YYYY-MM-DD
- 已完成：<一两句，具体到文件和函数>
- 未完成：<遗留项，并注明已开哪张卡承接>
- 坑：<实测发现的、文档里没写的、下次会再踩的>
```

---

## M0-01 规划评审与仓库骨架初始化 ✅ 2026-12-06
- 已完成：两份规划文档与种子包落入仓库（文档在 `docs/`）；补齐 `LICENSE`（AGPL-3.0）与 `NOTICE`；新增 D-008～D-011；AGENTS 铁律 1/8 与 driver-boundary 规则改为 fork 策略；M0-03 重写为“fork + hook + facade 可行性调研”；workflows 迁移为 skills（card/verify/standup）
- 未完成：设计方案与执行规划正文尚未按 D-008～D-011 和评审勘误修订；`tools/verify` 未写；rules 的 `trigger: glob` 格式未实测
- 坑：Go 禁止跨模块 import `internal/`，“复制上游驱动到主仓”的旧模式编译不过；GitHub 上公开仓库的 fork 不能设为私有

## M0-02 拉取上游 OpenList fork 并锁定版本 ✅ 2026-12-06
- 已完成：创建公开 fork `lcq3327/OpenList` 及 `rockpan` 分支，锁定最新稳定版 `v4.2.10`（commit `7c26f1012c2951441233dce4ef309753fc76165d`），以 submodule 接入 `third_party/openlist` 并写入 `docs/UPSTREAM.md`
- 未完成：上游驱动与 `internal/` 的耦合面及在线 Token API 列表待 M0-03 摸底
- 坑：上游存在 `beta`、`beta-media` 等预发布 tag，查询最新稳定版必须按 GitHub Releases `latest`（`prerelease=false`）过滤而非直接按时间排 tag

## M0-03 上游驱动依赖调研 ✅ 2026-12-06
- 已完成：核查 9 盘对应的 16 个上游驱动包 + `drivers/base` 的传递依赖闭包、凭据持久化与在线 Token 端点，产出 `docs/dependency-report.md` 与 `scripts/analyze-deps.ps1`
- 未完成：本机尚未安装 Go 1.26.4+，未跑真实 `go build`（待安装工具链后在 M0-04 首步补跑 `-TryGoBuild`）；D-010 与 `AGENTS.md` Go 版本待确认更新
- 坑：仅需 2 处 hook（`saveDriverStorage` 与 `GetSettingItemByKey`），但最大隐患有三处：① 上游 `go.mod` 要求 `go 1.26.4`；② `aliyundrive_open` 与 `quark_open` 用 `logrus.Infof` 明文打印 `RefreshToken`（必须重定向脱敏）；③ `QuarkTV`/`UCTV` 硬编码走明文 `http://api.extscreen.com` 换 token 且 `QuarkOpen` 无本地刷新实现

## S1-00 锁定规约基线并拆出切片 1 五盘任务卡 ✅ 2026-12-06
- 已完成：更新 `AGENTS.md`（Go 1.26.4+、元数据/数据流超时分层）与 `DECISIONS.md`（锁定 D-010，新增 D-012 五盘范围+账号独立代理、D-013 双层错误与本机鉴权）；新建 `docs/slice-1-plan.md` 与 `docs/cards/S1-01.md`～`S1-12.md` 共 12 张正交任务卡
- 未完成：Windows 系统 `PATH` 中暂未读到 `go.exe`（跑 `S1-01` 前需确认 Go `bin` 目录在 `PATH` 中并重启 IDE）
- 坑：`GoogleDrive` 内部的 `refreshToken()` 不接收 `ctx` 直接调全局 `base.RestyClient`，因此必须在 `rockpanfacade` 底层 `RoundTripper` 做“优先读 `ctx` 代理、同时为 Google 域名设兜底代理”双层路由，才能做到 Google 走代理且国内四盘直连

## S1-01 Go 模块初始化与跨平台门禁 tools/verify ✅ 2026-12-06
- 已完成：用 `E:\Dev\go\bin\go.exe`（`go1.27.4`）跑通上游 17 个目标驱动包 `-mod=readonly` 编译验证；新建主仓 `go.mod` 与纯标准库 `tools/verify`（含 6 项门禁及单测），更新 `.agents/skills/verify/SKILL.md`
- 未完成：本机尚未安装 MinGW `gcc`（当前 `tools/verify` 自动降级无 `-race` 跑单测，建议后续装 `gcc` 或把 `E:\Dev\go` 加入沙盒允许路径；fork 改造由 `S1-02` 承接）
- 坑：① 凭据扫描正则若写 `\btoken` 会漏掉 camelCase 变量名（如 `apiToken`、`refreshToken`），须匹配标识符后缀；② `git status --porcelain` 首行未暂存状态以空格开头（`" M "`），命令包装不可调 `strings.TrimSpace` 否则会吞掉路径首字符；③ 子进程 `PATH` 未刷新时通过 `runtime.GOROOT()` 兜底定位 `go.exe` 可保证子命令稳定执行

## S1-04 统一错误模型 core/errs 与脱敏日志 core/logx ✅ 2026-12-06
- 已完成：实现 `core/errs`（双层错误哨兵、`RockError`、`CountsForBreaker` 排除 404、`HTTPStatus`）与 `core/logx`（`slog` JSON 固定六字段、`SafePath` 层级深度脱敏、`LogrusBridgeWriter` 拦截上游明文 token），单测全绿
- 未完成：与 `rockpanfacade` 的 `logrus` 绑定将在 `S1-07` 接入
- 坑：Windows 传入反斜杠路径时 `path.Clean` 不会自动归一 `\`，必须在 `SafePath` 入口先统一替换为 `/` 再计算目录深度与 basename

## S1-05 凭据保险箱 core/vault ✅ 2026-12-06
- 已完成：实现 `core/vault`（Argon2id `m=64MB,t=3,p=4` + Windows 原生 DPAPI 双因子封装 32B DEK、AES-256-GCM 绑定 `account_id` AAD 凭据块加解密、`O(1)` 改密），四组核心单测（含跨账号密文篡改拒绝与本机 DPAPI 实测）全绿
- 未完成：与 SQLite `vault_meta`/`credential` 表的连接将在 `S1-06`/`S1-07` 打通
- 坑：`CryptUnprotectData` 由系统分配的明文缓冲在 `LocalFree` 前应先 `clear` 覆写清零，避免明文 DEK 残留在进程堆页中

## S1-06 SQLite 存储层 core/store ✅ 2026-12-06
- 已完成：基于纯 Go `modernc.org/sqlite` 实现 `core/store`（含 `001_init.sql` 嵌入幂等迁移、WAL 与外键约束、`vault_meta`/`account`/`credential`/`mount`/`probe_log`/`pref` 原子仓储），通过重复迁移、级联删除与 10 协程并发写测试
- 未完成：`xfer_task` / `xfer_chunk` 传输断点表留到后续分片传输扩展卡按迁移号 `002_` 追加
- 坑：`database/sql` 连接池新开连接默认不继承 `PRAGMA foreign_keys = ON`，客户端单进程本地库固定 `SetMaxOpenConns(1)` 既能保证连接级 PRAGMA 恒定生效，也能在根源上消除并发写 `SQLITE_BUSY`

## S1-02 Fork 落地 2 处 Hook 与 rockpanfacade 导出包 ✅ 2026-12-06
- 已完成：在 `third_party/openlist` 的 `rockpan` 分支提交 `69fb7723`（仅增改 `internal/op/{storage,setting}.go` 共 22 行 + 新增 `rockpanfacade/*`，0 行删除），导出 `patches/openlist-rockpan.patch` 并接入主仓 `go.mod` `replace`
- 未完成：远端 `git push origin rockpan` 待用户在终端用 `gh auth login` 鉴权后推送（本地 submodule 与 `go.mod` `replace` 已完整闭环，不阻塞后续全部开发）
- 坑：① Resty 客户端拥有独立于 `logrus` 的内置 Logger，重试失败请求时默认向 stderr 打印含 query 参数的完整 URL，必须在 `InitRuntime` 中同时调用 `SetLogger` + `SetDisableWarn(true)` 接管；② 修改上游文件必须保持 LF 行尾（`core.autocrlf=false`），否则整文件行尾变化会污染补丁与未来 `git merge`

## S1-07 驱动隔离守护 core/guard 与 core/driver 适配骨架 ✅ 2026-12-06
- 已完成：实现 `core/guard`（忽略 404 的三态熔断器、数据流 30s `IdleTimeoutReadCloser`、QPS 令牌桶、同协程 `recover()`）与 `core/driver`（`PolicyTransport` 拦截 `api.oplist.org`/`api.extscreen.com`/云元数据并支持账号独立代理、旋转凭据自动经 `vault` 加密落库、`FakeDriver`）
- 未完成：五盘具体错误码映射与配置清洗在 `S1-08`～`S1-10` 逐盘注册
- 坑：默认 `http.Transport` 若保留 `http.ProxyFromEnvironment`，宿主机系统代理变量会意外劫持国内四盘流量并触发风控，因此直连传输器必须显式设 `Proxy: nil`，仅对显式配置 `account.proxy` 的账号启用代理传输器

## S1-03 Windows 挂载双方案探针实测与选型定稿 ✅ 2026-12-06
- 已完成：实现 `cmd/probe-mount` 实测宿主机环境与四项硬指标（Office 两段式保存 `1.62ms`、5GiB 末尾 Range `68.75ms`、1 万文件 `PROPFIND` `118.6ms`、视频拖动 `0.30ms`），产出 `docs/mount-probe-report.md` 并在 `DECISIONS.md` 锁定 D-014
- 未完成：正式网关与 `net use` 盘符生命周期封装在 `S1-11` 落地
- 坑：`golang.org/x/net/webdav` 在 `PROPFIND Depth:1` 时若子文件扩展名不在系统 MIME 表且未实现 `ContentTyper`/`ETager`，会对每个子文件逐一调 `OpenFile` 读前 512B 嗅探类型（引发灾难性 N+1 下载请求），`S1-11` 必须实现静态 `ContentTyper`/`ETager` + 惰性 `OpenFile`

## S1-08 移动云盘(139Yun)与联通云盘(WoPan)适配及 rockpan-cli ✅ 2026-12-06
- 已完成：实现 `core/driver/yun139`（覆盖 139 邮箱短信二次验证 `sms_required`、个人/家庭/群组配置补全）与 `core/driver/wopan`（联通网页端单点互踢 `401` 精准映射、`access_token` 16 字节长度校验），落地 `cmd/rockpan-cli`（stdin 加密建号、列目录与 `link-probe`）
- 未完成：天翼主备双驱动在 `S1-09` 接入，百度与 Google 在 `S1-10` 接入
- 坑：联通 `wopan-sdk-go` 用 `access_token[:16]` 作为请求体 AES 密钥，空或短于 16 字节的 `access_token` 在无 `refresh_token` 时会报 `crypto/aes: invalid key size`，必须在 `SanitizeAddition` 前置拦截并映射为 `ErrNeedRelogin`

## S1-09 天翼云盘（189CloudPC 主 + 189Cloud 备）双驱动适配与故障降级 ✅ 2026-12-06
- 已完成：实现 `core/driver/cloud189`（默认 `no_use_ocr=true` 阻断未知外部 OCR、覆盖新设备短信二次验证/图形验证码/扫码过期错误映射）与 `FallbackDriver`（主驱动故障或熔断时自动切备驱动读并支持半开探测恢复），扩展 `rockpan-cli account update --merge-json-stdin`
- 未完成：百度网盘与谷歌云盘适配及独立代理验证在 `S1-10` 落地
- 坑：`189CloudPC` 的 `CheckStatus: true` 依赖登录成功后生成的 `device_id` 与 `user_finger` 写回存储配置，增量填入 `sms_code` 时必须先解密原凭据合并字段再重加密保存，不可整块覆盖丢失设备指纹

## S1-10 百度网盘（BaiduNetdisk）与谷歌云盘（GoogleDrive）适配 + 账号级独立代理验证 ✅ 2026-12-06
- 已完成：实现 `core/driver/baidu`（硬锁 `download_api="official"`、默认封禁 `api.oplist.org`、`LinkPreferProxy`）与 `core/driver/gdrive`（自建 OAuth2 PKCE、`LinkMustProxy`、5s `CheckProxy`、原生 Google Docs 映射 `ErrNotSupported`），扩展 `rockpan-cli` 的 `oauth` 回环授权与 `proxy-check`
- 未完成：VFS 目录缓存/写暂存、本机鉴权 WebDAV 网关与 Windows `net use` 盘符挂载由 `S1-11` 承接
- 坑：上游 `GoogleDrive.Init()` 调用的 `refreshToken()` 不接受 `ctx` 直接走全局 Resty 客户端，必须靠 `AdapterSpec.FallbackDomains`（`googleapis.com`、`google.com`）与 `PolicyTransport` 直连端 `Proxy: nil` 配合，才能在宿主机含系统代理环境变量时做到 Google 100% 走代理且国内盘 0 次误走代理

## S1-11 VFS 缓存/写入暂存、本机鉴权网关 core/gw 与 Windows 盘符挂载闭环 ✅ 2026-12-06
- 已完成：实现 `core/vfs`（挂载表、按 profile 的目录 TTL 缓存、全角+U+2060 非法字符无损转义、`.part` 暂存与 0B 占位兼容）、`core/gw`（`127.0.0.1:8730` 随机凭据 BasicAuth、防 DNS Rebinding Host 校验、零 N+1 DAV Class 2、1MiB 流式 Range 中继与 HMAC 直连流）与 `core/platform/windows`（只读预检 + `WNetAddConnection2W` 实盘挂载/卸载闭环，`Get-ChildItem W:\` 实测通过）
- 未完成：HIG 极简 UI 与 Windows WebView2 单文件桌面壳由 `S1-12` 承接
- 坑：① Windows 下已离线但设了持久化记忆的 SMB/网络盘符在 `GetLogicalDrives()` 位掩码中为 0，直接挂载会报 `ERROR_DEVICE_ALREADY_REMEMBERED(1202)`，空闲盘符枚举必须同时排除 `HKCU\Network\<Letter>`；② Windows 内核 WebDAV 重定向器 `mrxdav.sys` 在根目录枚举时会向 `os.ReadDir` 额外暴露 `.` 与 `..` 条目，上层遍历时需显式过滤

## S1-12 HIG 令牌最小集 + Windows WebView2 极简桌面壳 cmd/rockpan 端到端闭环 ✅ 2026-12-06
- 已完成：落地 `ui/`（`tokens.json` 自动生成浅/暗双态 `tokens.css`、0 字面色值/字号、4 个 HIG 组件与体检/五盘向导/挂载管理/设置视图）、`core/api`（`127.0.0.1` 随机启动码 + `HttpOnly SameSite=Strict` 会话 + `Host`/`Origin` 防护桥接）与单文件桌面程序 `build/RockPan.exe`（`webview_go` WebView2 内嵌）
- 未完成：切片 1 全部卡片已闭环；夸克/UC/阿里云盘/迅雷四盘、WinFsp >4GB 原生盘符后端与 Linux 无头 FUSE 留到切片 2 推进
- 坑：① pnpm v12 已废弃 `package.json` 内的 `pnpm.onlyBuiltDependencies` 字段，必须在 `pnpm-workspace.yaml` 用 `allowBuilds: { esbuild: true }` 放行构建脚本；② Go `//go:embed` 不允许跨 `..` 上级目录引用，在 `ui/embed.go` 导出 `DistFS()` 再由 `cmd/rockpan` 引入可避免复制构建产物

## S1-13 五盘扫码/内嵌一键登录与自动挂盘（手动填 Token 降为折叠备选） ✅ 2026-12-06
- 已完成：参考鸽子下载交互落地五盘一键扫码登录（天翼页内直出客户端二维码轮询、移动/联通/百度/谷歌独立隔离 WebView2 子窗口自动抓令牌关窗 + 扫码完自动挂载空闲盘符），手动填 Token 折叠为备选方案
- 未完成：切片 1 交互闭环完成，进入真实日常挂载体验验证
- 坑：Win32 下 `webview_go` 单进程主线程无法嵌套启动第二个 `w.Run()` 消息循环，且 WebView2 的 `--proxy-server` 启动参数仅在独立浏览器实例生效；采用 `RockPan.exe --login-helper` 子进程 + 独立临时 `WEBVIEW2_USER_DATA_FOLDER` + stdin JSON 传参可同时解决双窗口冲突、多账号 Cookie 串号与单账号代理隔离

## S1-14 修复四盘扫码子窗口冲突并补齐手机验证码与复制认证链接多通道登录 ✅ 2026-12-06
- 已完成：根治 `webview_go` 硬编码 `%APPDATA%\<exe名>` 导致的子窗口 `ERROR_INVALID_STATE` 空指针崩溃与 `-H=windowsgui` 无控制台句柄继承失败；新增联通/移动/天翼手机短信验证码直登、五盘一键复制认证链接/系统浏览器打开/认证链接二维码及手动粘贴回调链接或令牌换码挂盘四通道登录
- 未完成：切片 1 多通道登录体验已闭环，后续按规划推进切片 2 新驱动与 WinFsp 大文件写支持
- 坑：`webview_go` 的 `win32_edge_engine::embed` 完全忽略 `WEBVIEW2_USER_DATA_FOLDER` 环境变量而强制拼接 `GetModuleFileNameW` 文件名作为数据目录，子进程若与主进程同名且参数不同必触发 `ERROR_INVALID_STATE`；必须在父进程用同卷零拷贝硬链接 `.rockpan-scan-<随机ID>.exe` 派生并在 `Wait()` 后双清理硬链接与临时目录，同时显式绑定 `Stdout/Stderr = io.Discard`

## S2-01 夸克网盘(Quark)与 UC 网盘(UC)驱动适配及页内原生扫码登录 ✅ 2026-12-06
- 已完成：制定 `docs/slice-2-plan.md` 与 `docs/DRIVERS.md`；零修改 `third_party` 接入上游 `drivers/quark_uc`（`Quark` 与 `UC`），强制 `LinkMustProxy` 防下载直链泄漏 `Cookie`，实现 `uop.quark.cn` / `api.open.uc.cn` 页内二维码直登并打通桌面七盘一键挂盘
- 未完成：阿里云盘（`AliyundriveOpen`）与迅雷云盘（`Thunder`）在 `S2-02` 接入以集齐九盘
- 坑：夸克与 UC 服务端下发的 `__puus` 为 `HttpOnly` Cookie 且每次 API 调用均可能刷新，浏览器端 JS `document.cookie` 无法读取；必须在 Go 侧用原生 `http.CookieJar` 完成 `service_ticket` 交换并访问一次 `/1/clouddrive/config` 触发下发，同时配合 `SaveDriverStorageHook` 把后续旋转的 `__puus` 自动重加密回写 Vault

## S2-02 阿里云盘与迅雷云盘适配及多通道登录（集齐九大网盘） ✅ 2026-12-06
- 已完成：零修改 `third_party` 接入阿里云盘（`AliyundriveOpen`，UI 标“实验性”，执行 D-010 默认封禁在线接口 + 显式知情同意放行、`LinkMustProxy` 并发受控流播、单测验证 0 字节 JWT 日志泄漏）与迅雷云盘（`Thunder` 账密 + `ThunderExpert` 扫码捕获自动升级 + `wdi10.` 32 位设备 ID 归一），桌面端九大网盘多通道挂盘全集齐
- 未完成：Windows 可选 WinFsp 原生盘符后端（突破 `WebClient` 4GB 单文件上传限制）由 `S2-03` 承接
- 坑：上游 `drivers/thunder` 内部调用 `base.NewRestyClient()` 会新建独立的 `*http.Transport` 实例而非共享 `base.RestyClient`，且 `pan.xunlei.com` 网页端 `localStorage.deviceid` 带 `wdi10.` 前缀与冗余后缀，适配层必须提取中间标准 32 位十六进制串才能通过上游签名校验

## S2-03 Windows WinFsp 可插拔原生盘符后端（突破 WebClient 4GB 写入限制） ✅ 2026-12-06
- 已完成：引入 MIT 许可的 `cgofuse`（对齐 `rclone` 锁版本 `v1.6.1-0.20260126...` 避免传递降级），落地 `VFSFileSystem` 64 位原生文件系统桥（5GiB >4GB 寻址拖动、顺序流零额外拷贝与乱序稀疏写缓冲），实现已装 WinFsp 优先挂载、未装时零报错回退 `WNetAddConnection2W` WebDAV
- 未完成：分片断点传输与本地→网盘单向备份队列 `core/xfer`（含 `002_xfer.sql` 数据库迁移）由 `S2-04` 承接
- 坑：① `cgofuse` 在缺少 `winfsp-x64.dll` 时若直接调 `FileSystemHost.Mount` 会执行 `ExitProcess` 终止整个进程，且 Windows `cgo` 模式无 `WinFsp\inc\fuse` 头文件会阻断编译，必须前置 `detectWinFsp()` 守卫并用 `!cgo || winfsp` 条件分流；② `VFS.OpenWrite` 的上传回调在 `Release()->Close()` 才真正执行，传入的 `ctx` 生命周期必须延续至句柄关闭而不能在 `Create()` 返回时提前 `cancel`

## S2-04 分片断点传输与本地→网盘单向备份队列 core/xfer ✅ 2026-12-06
- 已完成：经用户确认新增 `002_xfer.sql`（`xfer_task`、`xfer_chunk`、`backup_job` 级联迁移），落地 `core/xfer` 并发预算池、`.part` Range 断点续传下载、30s 空闲超时流式传输（D-013）与本地目录→VFS 单向增量备份（D-003），并在桌面端新增“断点传输与备份”HIG 视图
- 未完成：VFS Crypt 客户端文件名/内容透明加密视图与分享链接免转存 `core/share` 由 `S2-05` 承接
- 坑：应用异常退出后数据库可能残留 `status='running'` 的传输记录，必须在引擎启动时执行 `ResetInterruptedXferTasks` 统一拨回 `queued` 重新入队，并结合本地 `.part` 已落盘字节发起 HTTP `Range: bytes=<offset>-` 续传；若服务端回退 `200 OK` 则必须截断 `.part` 从 0 重写防止文件错位损坏

## S2-05 VFS Crypt 客户端透明加密视图与分享链接免转存 core/share ✅ 2026-12-06
- 已完成：零库表变更、零新依赖落地 `core/vfs/crypt.go`（Argon2id + BLAKE2b 域分离密钥派生、确定性合成 IV 文件名加密、64KiB 分块 AES-256-GCM 任意 Range 寻址与防截断校验，口令经 Vault 加密存 `pref`）与 `core/share`（九盘分享文案识别、夸克/UC 口令树解析、转存、默认关闭须显式知情同意的自有账号免转存直链/`curl`/`aria2c`/断点队列投递及 7 天只读临时挂载），并接入桌面 HIG 管理视图
- 未完成：Linux 无头核心 `cmd/rockpan-core` 与 `core/platform/linux` 原生 FUSE 挂载由 `S2-06` 承接
- 坑：① 中文分享文案常把全角逗号紧贴在 URL 末尾（如 `https://pan.quark.cn/s/xxx，提取码：k9p2`），URL 提取正则必须严格限定 RFC3986 ASCII 字符集防止吃进中文后缀；② 分块流式加密若不在 AAD 绑定尾块标志 `isFinal`，攻击者沿 64KiB 帧边界截断文件尾部将无法被单块 GCM 标签察觉，采用 1 字节前瞻缓冲即可在常数内存下兼顾流式 `Put` 与防截断认证

## S2-06 Linux 无头核心 cmd/rockpan-core 与 core/platform/linux 原生 FUSE 挂载（切片 2 收官） ✅ 2026-12-07
- 已完成：补齐 `core/vault/seal_linux.go`（`0600` 本地密钥文件 + 可选 `/etc/machine-id` 绑定，兼容无状态 Docker/NAS 与主密码双因子），落地 `core/platform/linux`（`/dev/fuse` 与 `fusermount3` 预检、`/proc/mounts` 八进制转义解析与 `ENOTCONN` 崩溃残留清理、64 位 >4GB FUSE 桥及无 cgo 静态回退），交付 `cmd/rockpan-core` 无头守护进程与 `deploy/{Dockerfile,rockpan-core.service}`，通过 `linux/amd64`、`linux/arm64` 纯静态交叉编译与本机冒烟验证
- 未完成：切片 3（Android `c-shared` JNI 桥、`DocumentsProvider` SAF 接入、五个场景配置档与 AGPL-3.0 三端发布打包）待开卡推进
- 坑：① Go 构建系统中 `*_linux.go` 文件名后缀自带隐式 `linux` 编译约束，跨平台单测文件不能直接引用 `seal_linux.go` 私有符号，且 Linux 下 `cgofuse` 开启 cgo 时强依赖系统 `<fuse.h>` 头文件，必须以 `linux && cgo && fuse` 与 `!linux || !cgo || !fuse` 双分支隔离才能保证 `CGO_ENABLED=0` 静态交叉编译零报错；② 无状态容器重建会重置 `/root/.config` 与 `/etc/machine-id`，`rockpan-core` 默认须将 `0600` `vault.key` 锚定在持久化 `--data-dir` 卷内并把 `machine-id` 设为显式可选绑定

## S3-01 五档场景配置引擎（§23）免重挂热切换、Obsidian 兼容压测与一键脱敏诊断包 ✅ 2026-12-07
- 已完成：落地 `core/vfs/profile.go` 五档参数表（`stream`/`backup`/`transfer` 0 缓存/`docs`/`obsidian`）与运行期免重挂热切换 `UpdateMountProfile`，接入 `core/xfer` 动态分片/并发/重试预算；补齐 `core/gw` 的 `obsidian` 强制 `proxy` 保 `ETag`、`If-None-Match`、`PROPPATCH(501)` 与 2,500 小文件无 N+1 压测；实现 `/api/mounts/{id}/profile`、`/api/diagnostics/export` 零明文凭据 `.zip` 导出与桌面 HIG 场景选择器
- 未完成：Android 核心 JNI 桥 `cmd/rockpan-android`、`core/platform/android` 与 Keystore 封装器待 `S3-02` 推进
- 坑：① Go 标准库内置 MIME 表不含 `.md`/`.canvas`/`.yaml`，Windows 下 `mime.TypeByExtension` 遇到未注册扩展名会逐次查询 `HKCR` 注册表拖慢大目录 `PROPFIND`，必须在 `core/gw` 启动时预注册常见笔记与文档扩展名（2,500 文件生产态降至 `373ms`）；② 前端接口鉴权强制校验 `X-RockPan-Client: webview`，导出诊断包 `.zip` 不能用裸 `<a href>` 跳转，必须经同源 `fetch` 携带自定义头取 `Blob` 再触发下载

## S3-02 Android 核心 JNI 紧凑 JSON 桥 cmd/rockpan-android、core/platform/android 与 Keystore 封装器 ✅ 2026-12-07
- 已完成：落地 `core/vault/{keystore_bridge.go,seal_android.go}`（BLAKE2b 域分离 + AES-256-GCM 绑定 AAD 硬件密钥桥并严拒未初始化裸奔，修正 `seal_linux.go` 为 `linux && !android`）、`core/platform/android`（SAF `Platform`、小米/华为/荣耀/OPPO/vivo/三星分步保活向导、可信私网/Tailscale 配对校验与紧凑 JSON 调度器）及 `cmd/rockpan-android`（`-buildmode=c-shared` 导出层与 `jni_android.go` 原生绑定）
- 未完成：Android Kotlin 壳工程（`DocumentsProvider`、前台常驻服务、扫码配对）与移动端 iOS HIG TabBar 响应式布局由 `S3-03` 承接
- 坑：① Go 工具链编译 `GOOS=android` 时隐式同时满足 `linux` 编译标签，`seal_linux.go` 必须显式加 `&& !android` 否则与 `seal_android.go` 发生符号重定义；② 后台恢复挂载协程在 `Stop()` 关闭 SQLite 前必须经 `WaitGroup` 取消等待退出，且单测中 `t.TempDir()` 须先于 `t.Cleanup(rt.Stop)` 注册（LIFO 逆序），否则 Windows 下删除临时目录时数据库文件句柄尚未释放

## S3-03 Android Kotlin 壳工程（DocumentsProvider、前台服务、扫码配对）与移动端 iOS HIG TabBar 适配 ✅ 2026-12-07
- 已完成：新建 `android/` 标准 Gradle Kotlin 壳工程（`KeystoreManager.kt` 硬件 `AndroidKeyStore` 根密钥封装、`RockPanDocumentsProvider.kt` 完整 SAF 文件树读写与 >4GB 流管道、`CoreKeepAliveService.kt` 常驻通知 + 30s 断线自愈、`MainActivity.kt` 触感反馈与深链唤起）；落地 `core/api/android_pair_handlers.go`（可信局域网配对二维码签发与 Vault 加密导入、国产 ROM 保活指引）；实现移动端 iOS HIG `RpTabBar.vue`（5 项底部栏、无手势横线装饰）与可折叠 `Large Title` 响应式布局
- 未完成：三端 AGPL-3.0 合规打包器 `tools/release`、补丁摘要生成与 CI 构建矩阵由切片 3 收官卡 `S3-04` 承接
- 坑：① `core/platform/android` 已导入 `core/api` 拉起内嵌会话服务，`core/api` 绝不可反向 import `core/platform/android`，需保持单向依赖避免循环引用；② Android 相机扫 `rockpan://pair` 唤起 `/__launch/<code>?pair_uri=...` 时，服务端 302 跳转 `/` 必须显式透传 `pair_uri` 查询参数否则种完会话 Cookie 后深链载荷会丢失

## S3-04 三端 AGPL-3.0 合规打包器 tools/release、补丁摘要生成与 CI 构建矩阵（切片 3 收官） ✅ 2026-12-07
- 已完成：落地 `core/version` 统一版本注入（接入 `rockpan`/`rockpan-core`/`rockpan-cli`/诊断包）、`THIRD-PARTY-NOTICES.md`、`docs/BUILD.md`、纯标准库 `tools/release`（自动从 `third_party/openlist` 导出 `patches/SUMMARY.md` 并硬守 `drivers/` 零修改，基于 `debug/buildinfo` 生成 `sbom.json`，实跑产出并双向校验 `dist/RockPan-v0.3.0-{windows-amd64,linux-amd64-headless,linux-arm64-headless}.zip` 全套 7 项 AGPL-3.0 合规文件）与 `.github/workflows/ci-release.yml` 三端 CI 矩阵
- 未完成：V1 全部三个纵向切片已闭环；Linux 桌面版（WebKitGTK + 托盘 + deb/AppImage）按 D-008 留作 V1.x 按需演进
- 坑：① Go 标准库 `debug/buildinfo.ReadFile` 可直接跨平台解析 PE/ELF/c-shared `.so` 内嵌模块表生成 `sbom.json`，但一旦传入 `-buildvcs=false` 会丢失 VCS 溯源键值，必须在打包审计器中显式拦截；② Android APK 外壳为 ZIP 容器而非裸 ELF，CI 打包 Android 合规包时须通过 `--sbom-binary` 指向 `jniLibs/arm64-v8a/librockpan.so` 提取真实 Go 模块依赖树
