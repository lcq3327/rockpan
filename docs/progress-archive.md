# PROGRESS 历史归档（M0 ～ 切片 5：M0-01 ～ S5-03）

> 由 `PROGRESS.md` 按 200 行阈值规则归档，完整保留早期踩坑记录备查。当前活跃进度见根目录 `PROGRESS.md`。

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
- 未完成：V1 全部三个纵向切片已闭环；转入切片 4（V1.1 体验与下载增强）推进
- 坑：① Go 标准库 `debug/buildinfo.ReadFile` 可直接跨平台解析 PE/ELF/c-shared `.so` 内嵌模块表生成 `sbom.json`，但一旦传入 `-buildvcs=false` 会丢失 VCS 溯源键值，必须在打包审计器中显式拦截；② Android APK 外壳为 ZIP 容器而非裸 ELF，CI 打包 Android 合规包时须通过 `--sbom-binary` 指向 `jniLibs/arm64-v8a/librockpan.so` 提取真实 Go 模块依赖树

## S4-00 切片 4（V1.1）架构边界锁定与五张正交任务卡拆解 ✅ 2026-12-07
- 已完成：对标 `GeZi-downloader` 与 RE 系下载工具锁定决策 `D-016`（页内 VFS/本地安全路径浏览、纯 Go `gozxing` MIT/Apache-2.0 二维码解码预审、本机 `SignStreamURL` HMAC 免密流桥接外部 Aria2/Motrix/播放器防 403、HIG 容器边界），产出 `docs/slice-4-plan.md` 与 `docs/cards/S4-01.md`～`S4-05.md`，并将 `M0-01`～`S1-14` 归档至 `docs/progress-archive.md`
- 未完成：`S4-01`～`S4-05` 待在独立新建对话中按 `/card <卡号>` 逐卡实施（其中 `S4-02` 动手改 `go.mod` 前须经用户确认新增 `gozxing` 依赖）
- 坑：① `.agents/rules/ui-tokens.md` 硬约束 Android `RpTabBar` ≤ 5 项且 `backdrop-filter` 仅允许用于 Sidebar/导航栏/Sheet/右键菜单四处，故云端文件浏览器须走 Sheet/下钻入口而非新增第 6 个底部 Tab，顶栏灵动胶囊须挂载于顶部导航栏容器内；② 网盘原始直链常强校验动态 `Cookie`/`UA`，推给外部下载器必须投递 `127.0.0.1` HMAC 免密中继流而非裸上游 URL

## S4-01 应用内云端文件浏览器、本地安全目录选择器与批量入队 ✅ 2026-12-08
- 已完成：落地 `core/api/vfs_browser_handlers.go`（`GET /api/vfs/ls` 60s `ctx` 列表超时与 Crypt 透明逻辑视图、`GET /api/fs/local-list` 盘符/快捷目录枚举与 `rockpan.db*`/`vault.key` 黑名单拦截、`POST /api/xfer/batch` 多文件与单层目录批量上传/下载入队）及安全单测；新建 HIG `RpFileBrowserSheet.vue`（面包屑导航、关键字过滤、`Skeleton`/空态/错误态、单选目录与多选文件双模式）并接入 `TransfersBackupView.vue` 与 `AccountsMountsView.vue`，保持 Android `RpTabBar` 5 项不膨胀
- 未完成：分享链接增强（二维码图片解码、剪切板智能感知、递归多选批量转存/拉取）待 `S4-02` 推进
- 坑：① `RpFileBrowserSheet` 作为二级抽屉叠在新建传输/备份 `RpSheet` 之上时，必须在 `keydown` 捕获阶段拦截 `Escape` 并 `stopImmediatePropagation()`，否则按一次 `Esc` 会把底层表单抽屉一并误关丢失已填内容；② 本地目录枚举除过滤 `rockpan.db*`/`vault.key` 文件名外，还需对符号链接做 `filepath.EvalSymlinks` 校验防止软链绕过黑名单

## S4-02 分享二维码截图粘贴识别与全局拖拽投放区（Drop Zone） ✅ 2026-12-08
- 已完成：经用户确认引入纯 Go 二维码解码库 `github.com/makiuchi-d/gozxing v0.1.1`（MIT OR Apache-2.0）并登记至 `THIRD-PARTY-NOTICES.md`；落地 `core/share/qrcode.go`（`≤10MiB` 输入限流、`image.DecodeConfig` `≤4096×4096` 解压炸弹前置拦截、PNG/JPEG/GIF 与暗色反色二维码解码及九盘 `DetectShareLink` 闭环）与 `POST /api/share/decode-qr` 纯内存流式接口；新建 HIG `RpDropZone.vue` 并接入 `App.vue` 全局智能粘贴（`Ctrl+V`）与拖拽分流及 `CryptShareView.vue` 页内选图识别
- 未完成：传输引擎实时速率、磁盘空间预检、慢连接看门狗与边下边播调度待 `S4-03` 推进
- 坑：① `gozxing` 的 `HybridBinarizer`（8×8 局部块平滑）在 `280px` 非整倍模块尺寸或紧贴黑边裁掉静区的数字截图上可能漏检定位框，须级联 `GlobalHistgramBinarizer` + `PURE_BARCODE` + 24px 白色静区补边兜底；② 部分桌面应用复制富文本时同时写入 `text/plain` 与位图，全局 `paste` 在输入框聚焦且含非空纯文本时必须放行，且 `/api/share/decode-qr` 须用 `r.MultipartReader()` 替代 `ParseMultipartForm` 保持纯内存零落盘

## S4-03 传输引擎实时速率、磁盘空间预检、慢连接看门狗与边下边播调度 ✅ 2026-12-08
- 已完成：零新依赖、零 schema 变更落地 `core/xfer/metrics.go`（20 桶 5s 滑动窗口速率、`ETA` 与引擎级上下行汇总）、`core/xfer/diskspace_{windows,unix}.go`（`GetDiskFreeSpaceEx` / `unix.Statfs` 预留 32MiB 下载前空间拦截）、`core/xfer/engine.go`（Range 慢连接看门狗自动换连续传、`sequential_play` 尾部 1MiB 稀疏预取 + 首部顺序就绪 `playable` 及 `DeleteTask` 双态 `.part` 控制）与 `core/api/xfer_handlers.go` 遥测/汇总/`?delete_temp=0|1` 接口
- 未完成：本机网关 HMAC 流一键推送 Aria2/Motrix RPC 与外部播放器调起待 `S4-04` 推进
- 坑：① 开启 `sequential_play` 先稀疏写 `.part` 尾部 1MiB 后文件 `st.Size()` 会立即跳至总大小，暂停恢复时绝不能再用 `os.Stat` 尺寸作为 `Range` 续传起点，必须从内存 `seqOffset` 恢复并统一用 `WriteAt` 替代 `O_APPEND`；② `DeleteTask` 取消运行中任务后必须等待 `runningEntry.doneCh` 关闭本地 `.part` 句柄再执行 `os.Remove`，否则 Windows 文件锁会导致 `?delete_temp=1` 删除失败

## S4-04 本机网关 HMAC 流一键推送 Aria2/Motrix RPC 与外部播放器调起 ✅ 2026-12-08
- 已完成：零新依赖、零 schema 变更落地 `core/api/external_bridge_handlers.go`（Vault 加密存储 `rpc_secret`、10s `ctx` Aria2/Motrix JSON-RPC 2.0 握手与推送 6h `127.0.0.1` HMAC 免密流、无 shell `exec.Command` 外部播放器自动探测调起及 `/__part_stream/` 边下边播 `.part` HMAC Range 流），接线 `core/api/server.go` 与 `cmd/rockpan/main.go`，并在 `SettingsView.vue`、`RpFileBrowserSheet.vue`、`CryptShareView.vue` 与 `TransfersBackupView.vue` 新增联动入口
- 未完成：切片 4 收官卡 `S4-05`（顶栏灵动状态胶囊与宽屏 `RpInspector` 传输详情面板）待推进
- 坑：① `core/errs.HTTPStatus(errs.ErrConflict)` 统一映射为 WebDAV `412 Precondition Failed`，外部播放器的“边下边播未就绪”拦截须在桥接层显式转为 `409 Conflict`；② `sequential_play` 开启后 `.part` 稀疏尾部预取会直接撑大 `os.Stat` 体积，`/__part_stream/` 端点必须在签名校验后二次核验 `Playable` 状态才能交由 `http.ServeContent` 响应 64 位 `Range` 拖动

## S4-05 Apple HIG 交互升级（顶栏灵动胶囊、宽屏 Inspector、环形进度）与桌面托盘驻留 ✅ 2026-12-08
- 已完成：经用户确认修正白名单后更新 `ui/design/tokens.json` 与生成 `ui/src/styles/tokens.css`、`ui/src/api/client.ts`（`?delete_temp=0|1` 与 `RockPanDesktop` 桥接），零新依赖落地 `RpSegmented.vue`、`RpProgressRing.vue`、`RpStatusPill.vue`、`RpInspector.vue` 并升级 `App.vue`、`RpBanner.vue`、`TransfersBackupView.vue`、`AccountsMountsView.vue`（顶栏毛玻璃灵动胶囊 3 秒自动回缩仅 `error` 持久横幅、宽屏 `≥1180px` 三栏 Inspector / 窄屏回退 `RpSheet`、传输单行 ≤ 3 要素与保留/删除 `.part` 双态确认、迷你网速窗）；实现 `cmd/rockpan/tray_windows.go` 纯标准库 Win32 `Shell_NotifyIconW` 托盘常驻、右键菜单与 `WM_CLOSE` 最小化持久化及 `tray_other.go` 非 Windows 桩，通过 `--smoke-test` 与全量门禁
- 未完成：切片 4 全部 6 张卡（`S4-00`～`S4-05`）已收官，无遗留代码卡；桌面托盘右键交互与迷你悬浮窗的真实 Win32 GUI 视觉效果需在桌面窗口手动双击验证
- 坑：① `tools/verify` 对 `ui/src/` 非注释行全局扫描字面色值与 `font-size: Npx`，SVG 环形进度轨道与状态描边必须走 CSS `currentColor` / `var(--color-ring-track)` 而非内联字面值，且 `.vue` 注释中也不可残留十六进制示例；② `cmd/rockpan/tray_windows.go` 使用 `syscall.NewCallback` 挂载主窗 `GWLP_WNDPROC` 与隐藏托盘窗口回调时，必须在包级 `sync.Once` 中只注册一次并在 `Close()` 时恢复原窗口过程与投递 `WM_APP+2` 销毁隐藏窗口，同时保持 `--smoke-test` 完全绕过托盘初始化以免阻塞无头冒烟退出

## S5-00 切片 5（V1.2）架构边界锁定与三张正交任务卡拆解 ✅ 2026-12-08
- 已完成：基于切片 4 收官后的全仓代码审计与原设计方案（v0.7）缺口核查，锁定决策 `D-017`（局域网 WebDAV 动态私网监听与 AGPL `SOURCE-CODE.txt`、配对节点经上游 `drivers/webdav` 自动挂入 VFS、Vault 锁定态安全启动、后台探针温和错峰阈值、多线程分片 `WriteAt` 与默认关闭的删除二次确认护栏），并产出 `docs/slice-5-plan.md` 与 `docs/cards/S5-00.md`～`S5-03.md`
- 未完成：`S5-01`～`S5-03` 待按推荐顺序一卡一新对话实施（推荐先用 `v0.4.0` 做一轮真机体验验收后再开 `S5-01`）
- 坑：局域网 WebDAV 网关切为 `AllowLAN` 时严禁裸绑全网卡通配地址，必须绑定已校私网 IP 且同步暴露根目录虚拟 `SOURCE-CODE.txt`；`Vault` 启用主密码双因子时，桌面端若直接把解封失败当致命退出会导致用户无法在 GUI 内输口令解锁，必须以锁定态拉起回环 UI 并在解锁后触发延迟 `AutoMount`

## S5-01 局域网 WebDAV 动态开关、AGPL 虚拟 SOURCE-CODE.txt 与配对节点挂入 VFS ✅ 2026-12-08
- 已完成：扩展 `core/gw/{server,davfs}.go` 实现局域网动态监听（`EnableLAN`/`DisableLAN`/`ValidateLANListenAddr` 仅放行私网/Tailscale `100.64/10`/回环 IP 且 ≥12 位强 BasicAuth）及根目录只读 AGPL-3.0 §13 虚拟文件 `/SOURCE-CODE.txt`；零修改 `third_party` 新建 `core/driver/webdav/adapter.go`（硬锁 `tls_insecure_skip_verify=false` 与 `LinkMustProxy`）并在 `cmd/rockpan`、`core/platform/android` 注册；打通 `GET/POST /api/gateway/lan` 与配对导入/重启自动挂入 `VFS` `/peer-<id>` 及 `SettingsView.vue` HIG 开关与固定合规提示栏
- 未完成：Vault 主密码锁定态启动与后台错峰探针（`S5-02`）、多线程分片下载与云端轻维护（`S5-03`）待按序推进
- 坑：① `tools/verify` 对非测试 Go 文件全局扫描字面 `"0.0.0.0"` 与 `InsecureSkipVerify: true`，局域网通配拦截必须走 `netip.Addr.IsUnspecified()` 而非字面串；② 切换局域网口令或端口热重启监听时必须先优雅关闭旧 `lanSrv` 再 `net.Listen`，且 `handleImportPairQR` 替换同 URL 旧节点时要先卸载旧 `/peer-*` 并调用 `DriverMgr.CloseAccount` 释放上游 `WebDav` 12 小时刷新协程

## S5-02 Vault 主密码锁定态启动/改密 UI 与后台定时健康探针预警（激活 probe_log） ✅ 2026-12-08
- 已完成：改造 `cmd/rockpan/main.go` 与 `core/api/{server,vault_probe_handlers}.go` 实现 `has_master_pwd=1` 无环境变量时以锁定态拉起本机回环 UI（敏感 `/api/*` 拦截返回 `423 Locked`、解锁后唤醒自动挂载/局域网与配对恢复/后台探针、`Vault.ChangeMasterPassword` O(1) 改密与 `WipeBytes` 清零）；新建 `core/driver/probe_scheduler.go` 激活 `probe_log` 实现温和错峰探活（延迟 2m / 每 6h）与连续 3 次失败/天翼切备“三条人话”预警；在 `App.vue`、`SettingsView.vue`、`AccountsMountsView.vue` 落地全屏 HIG 解锁遮罩、主密码双因子开关改密、顶栏锁定与一键巡检告警视图
- 未完成：单大文件多线程分片下载（`xfer_chunk`）与云端轻维护（新建/改名/移动/跨盘复制/防误删护栏）待 `S5-03` 收官切片 5
- 坑：① 探针调度器在 `core/driver` 包内通过局部 `IsDegraded() bool` 接口检测天翼主备包装器降级状态，避免 `core/driver` 反向 import `core/driver/cloud189` 引发循环依赖；② `handlePatchAccount` 重新登录或账号移除后必须调用 `ProbeScheduler.ResetAccount` 清理内存连续失败计数，防止旧 `probe_log` 失败记录在重登后继续触发误报

## S5-03 单大文件多线程分片下载（激活 xfer_chunk + 倍率）与云端轻维护（新建/改名/跨盘复制） ✅ 2026-12-08
- 已完成：零新依赖、零 schema 变更激活 `xfer_chunk` 落地 `core/xfer/chunk_download.go` 与 `engine.go`（≥16 MiB 非 `sequential_play` 先探 1 字节确认真 `206` 后并发拉取并用 `WriteAt` 共写同一 `.part`、分片完成原子落盘跳过、慢连接看门狗重连与 `eco ×0.5`/`normal ×1.0`/`turbo ×3.0` 单任务超载倍率持久化）；扩展 `core/api/{xfer_handlers,vfs_browser_handlers,server}.go` 提供倍率切换与 VFS `mkdir`/`rename`/`move`/`copy`（跨盘 `ResolveLink -> Put` 30s 空闲超时流管道）/默认关闭+输入准确目标名二次确认+审计环记录的 `delete`；升级 `TransfersBackupView.vue`、`SettingsView.vue`、`RpFileBrowserSheet.vue`（含 `status-dot` 类型修复与 `Esc` 分层关闭）并通过全量验收
- 未完成：切片 5（V1.2）全部卡片（`S5-00`～`S5-03`）已收官，无遗留开发卡
- 坑：① 并发多线程分片下载中各分片按乱序完成，绝不能在节流进度刷盘时调用基于连续偏移的 `MarkXferChunkDone(completedBytes)`，必须先在内存保留 `completedBytes` 与在途 `inFlightBytes` 仅更新 `UpdateXferProgress`，仅在单分片完整写满后通过 `SaveXferChunks` 原子标记该 `chunk_idx` 为 `done=1`；② `RpRow` 的 `status-dot` 仅支持 `'ok' | 'error' | 'degraded' | 'idle'`，开关警告态应传 `'degraded'` 而非 `'warn'`

## S6-00 切片 6（V2.0）消费级重塑架构定稿（D-018）与五张任务卡拆解 ✅ 2026-12-09
- 已完成：锁定决策 `D-018`（100% 复用已过 `-race` 的 Go 底层读写内核、五大主力盘优先梯队、`.env.release` 构建期 `-ldflags` 注入私有 OAuth、WebView2 原生 `CookieManager` 捕获、访达式三栏「一盘一实体」与 4-Tab 移动端、静默体检及单盘「私密保险箱」），并新建含 ASCII 线框图与登录流程的 `docs/slice-6-plan.md` 与 `docs/cards/S6-00.md`～`S6-05.md`
- 未完成：`S6-01`～`S6-05` 待按序逐卡在新对话中执行（可发送 `/card S6-01` 启动；`S6-02` 若引入第三方 MIT WebView2 COM 库、`S6-05` 删除废弃 `.vue` 前均需先经用户确认）
- 坑：根目录 `.gitignore` 已将 `.env.*` 全部忽略，若将公开环境变量模板命名为根目录 `.env.release.example` 会无法被 `git add`，因此公开示例模板固定放 `deploy/oauth-release.env.example` 而本地真实私有配置放根目录 `.env.release`

## S6-01 私有 OAuth 构建期注入 + 自动代理侦测 + 百度/Google 单步直登 ✅ 2026-12-13
- 已完成：零新依赖、零 schema 变更落地 `core/auth/{oauth_defaults,proxy_detect,auth_test}.go`（`-ldflags -X` 注入变量默认全空、Cloudflare Worker HTTPS 与 D-010/SSRF 校验、`CurrentCapabilities` 0 字节 secret 暴露、250ms 并行代理探测 `<300ms` 含协议握手与环境变量账密剥离）；新建 `deploy/oauth-release.env.example`、`deploy/oauth-worker/worker.js` 与 `docs/OAUTH_SETUP.md`；扩展 `tools/release/main.go`（`--oauth-env` 与 `--build-android-so` 自动注入并遮罩输出且不入 `sbom.json`）；升级 `core/api/{server,qr_sessions,auth_channels,server_test}.go`（`GET /api/proxy/detect`、`GET /api/auth/capabilities`、百度注入直出设备码二维码、Google 自动探测代理+回环自动关窗及 Worker `/renew` 模式，未注入时平滑降级）
- 未完成：WebView2 原生 Cookie/响应捕获引擎与单步添加网盘向导待 `S6-02` 承接
- 坑：① `tools/verify` 对非测试 Go/JS 文件按 `(?i)\b[A-Za-z0-9_]*(token|cookie|password|secret|api_key)[A-Za-z0-9_]*\s*[:=]\s*"[^"\s$]{12,}"` 扫描硬编码风险，存放诸如 OAuth 端点 URL 的常量/变量名不可含 `token`/`secret` 等词缀且 JS 内建端点应使用单引号；② Worker 模式换码写入 `api_url_address=<worker>/renew` 时必须设 `use_online_api=true` 且由 `SanitizeAddition` 在已有非空 `api_url_address` 时跳过覆写 `api.oplist.org`，才能同时满足百度锁死 `download_api="official"` 与客户端零 `client_secret` 落盘

## S6-03 「一盘一实体」统一 API + 子目录「私密保险箱」+ 安全预览 + Obsidian 加固与同名冲突策略 ✅ 2026-12-13
- 已完成：零新依赖、零 schema 变更打通 `Entry.Hash` 透传（`core/driver/{types,manager}.go`、`core/vfs/vfs.go`）与 `CryptDriver` 局部 `ScopePrefix` 作用域加解密路由；将 `obsidian` 档 TTL 收紧至 `15s`（`core/vfs/profile.go`），在 `core/gw/{davfs,server}.go` 实现原生 Hash ETag、PUT 后回查刷新、并发 `PROPFIND` `singleflight` 合并与 429 退避并完整保留 DAV Class 2 `LOCK`/`UNLOCK`；新建 `core/api/drive_entity_handlers.go` 落地 `/api/drives`（含 `mount` 按需 `mount_issue_hint`、`settings`、`files`、`upload`、`preview` 沙箱头与限流）并联动 `crypt_share_handlers.go`/`vfs_browser_handlers.go` 补全 `on_conflict` 四策略，全量 `-race` 单测通过
- 未完成：前端三栏工作区、`Space` 快览与冲突策略弹窗对接 `/api/drives/*` 待 `S6-04` 推进
- 坑：① `guard.NewIdleTimeoutReadCloser.Close()` 会同步触发传入的 `cancel()`；在 `POST /api/drives/{id}/upload` 中若把同一 `streamCancel` 传给入流 `idlePart` 与 `VFS.OpenWrite`，读完 `part` 后关闭 `idlePart` 会提前取消尚未执行的 `wh.Close()->Driver.Put`，必须将 `partCtx` 与 `putCtx` 分离并在读超时时先 `putCancel()` 再清理 `.part`；② `x/net/webdav` 在 `PROPFIND` 遇到非 `os.ErrNotExist` 错误时会返回 `405` 而非 `429`，必须在 `gw.Server.serveHTTP` 前置合并拉取并显式返回 `429 + Retry-After`；③ `core/gw` 在 `-race` 下关闭局域网/回环 `http.Server` 前须先 `SetKeepAlivesEnabled(false)` 并配强退避兜底，避免未读尽响应体的客户端连接拖慢 `Shutdown` 触发 3s 超时

## S6-02 WebView2 原生 Cookie/响应捕获引擎与消费级「添加网盘」单步向导 ✅ 2026-12-13
- 已完成：零新依赖、零 schema 变更落地 `cmd/rockpan/webview2_capture_{windows,other}.go` 与 `login_helper_windows.go`（纯 cgo 静态 Win32/COM 虚表调用 `ICoreWebView2_2` + `ICoreWebView2CookieManager::GetCookies` + `WebResourceResponseReceived`/`GetContent` 捕获含 `HttpOnly` 的多域会话）；新建 `core/api/drive_connect_handlers.go` 并联动 `qr_sessions.go`/`server.go` 交付 `/api/drives/connect/{catalog,start,status,verify,validate-dir}` 与 `/api/settings/developer-mode`；扩展 `ui/src/api/client.ts` 并新建严格遵循 Tokens 与零术语约束的 `ui/src/components/AddDriveSheet.vue`
- 未完成：三端 HIG 主文件工作区、虚拟滚动、`Space` 快览与 `on_conflict` 弹窗集成 `AddDriveSheet.vue` 待 `S6-04` 推进
- 坑：① Go cgo 头部注释块 `/* ... */` 内严禁再嵌入 `/* ... */` 注释，否则会提前闭合 cgo 块引发 Go 语法报错；② `webview_go` 在初始化期间仅阻塞运行消息循环，`hwnd` 必须在 `GetMessageW` 前通过 `goWV2OnReady` 回调写入 `atomic.Uintptr`，否则 IPC 完成后异步关窗取不到句柄；③ 离线单测中验证扫码 IPC 密封必须显式设 `auto_mount: false` 并以 `CaptureOrigins`/`HttpOnly` 载荷与 `fakedriver` 分离校验，避免 `ActivateMount` 触发真实上游网盘 `Init` 网络请求

## S6-04 三端 HIG（桌面/平板/4-Tab 手机）主文件工作区 + 虚拟滚动 + 快览 + 冲突弹窗与单盘设置 ✅ 2026-12-13
- 已完成：升级 `ui/design/tokens.json`、`tokens.css` 与 `base.css`（Fill 与 Accessible Text 对比度分离、`--color-label-group`、移动端 `17sp`、`prefers-contrast`/`prefers-reduced-transparency`、`tabular-nums` 及四向 `safe-area-inset-*`），新增 `ui/scripts/subset-fonts.py` 生成 2.20 MiB Inter + Noto Sans SC `woff2` 子集；扩展 `ui/src/api/client.ts`（`/api/drives*` 与 `on_conflict`）并重构 `RpSidebar.vue`、`RpTabBar.vue`（4-Tab）与 `App.vue` 解除 `isAndroidHost` 锁定实现三端分流；新建 `RpVirtualFileList.vue`、`RpContextMenu.vue`、`FilePreviewModal.vue`、`DriveSettingsSheet.vue` 与 `DriveWorkspaceView.vue`（0 网盘欢迎页、虚拟滚动、长文件名中间省略、`Space` 鉴权预览、`on_conflict` 弹窗、局部私密保险箱与按需挂载引导）
- 未完成：废弃旧视图文件清理及最终集成回归由收官卡 `S6-05` 承接
- 坑：① `/api/drives/{id}/preview` 强制校验 `X-RockPan-Client: webview` 请求头，浏览器原生 `<img src="/api/drives/...">` 不携带该自定义头会直接返回 `401`，必须改由 `fetchDrivePreview()` 附带鉴权头拉取 `Blob` 并通过 `URL.createObjectURL` 渲染后及时 `revokeObjectURL`；② `fontTools.varLib.instancer` 若先于 `subset.Subsetter` 裁剪 `Inter[opsz,wght].ttf` 会在 `space.tf` 触发 `gvar` 变体表 `KeyError`，必须先执行子集裁剪再固化变体轴才能稳定产出 <3MB 的 WOFF2 字体包；③ 工作区主列表与全局 `RpDropZone` 同时监听 `drop` 会拦截本地拖放直传，须在激活主文件工作区时条件卸载 `RpDropZone` 并在工作区内递归处理 `webkitGetAsEntry()` 文件/目录树与 `409` 同名冲突弹窗

## S6-05 分享/传输重构 + 分组统一设置页 + axe-core 门禁与 v2.0.0 合规发版 ✅ 2026-12-13
- 已完成：新建聚焦分享与 7 天临时盘跳转的 `ui/src/views/ShareView.vue`、优化 `TransfersBackupView.vue`（用 `formatCloudLocation` 替代裸 `vfs_path` 暴露）、重构六大分栏 `SettingsView.vue`（整合外观/托盘、保险箱、局域网 WebDAV、RPC 播放器、体检/探针/诊断包与 `developer_mode`）并更新 `App.vue` 后清理 3 个废弃旧视图；接入 `axe-core` + `playwright-core` 无头校验脚本 `ui/scripts/a11y-check.mjs` 至 `tools/verify` 7 项门禁与 `.github/workflows/ci-release.yml`，同步完成 `tokens.json`/`tokens.css`/`RpStatusPill.vue`/`RpVirtualFileList.vue` WCAG AA 对比度与 ARIA 修复（Light/Dark 全视图 0 blocking 违例）
- 未完成：无（V2.0 切片 6 收官；V2.1 移动端代理流与备份 2.0 待后续规划拆卡）
- 坑：① Light `--color-accent`（`#007AFF`）与 Dark `#0A84FF` 在白字主按钮下仅 `4.01:1`/`3.64:1`，需在 `tokens.json` 调深至 `#0064D2`/`#006AE0` 并将 Dark `--color-accent-text` 提亮至 `#75BAFF`、Light `--color-label-group` 微调至 `0.78` 才能同时满足 Light/Dark ≥4.5:1；② `button[aria-label]` 若未包含可见文字会触发 `label-content-name-mismatch`，图标+文字按钮或提示胶囊须保持可见文本为无障碍名称子串；③ `[role="option"]` 内嵌套可聚焦 `<button>` 会触发 `nested-interactive`，虚拟文件列表容器改为 `role="region"` 后消除违例

## S7-00 切片 7（V2.1）契约冻结（D-020）、003 迁移与六张正交任务卡拆解 ✅ 2026-12-13
- 已完成：锁定决策 `D-020` 并产出 `docs/slice-7-plan.md` 与 `docs/cards/S7-00.md`～`S7-05.md`；落地并 `-race` 验通 `core/store/migrations/003_backup_batch_index.sql`（`backup_job` 5 列扩展、`backup_state` 含 `fail_count`/`last_err`、`op_log`、30/90 天清理时间索引及 `file_index_fts` `trigram` 虚表）与 `core/store/v21_types.go`；冻结 `driver.Searcher`、`vfs.VFS.IsEncryptedPath`、`core/platform/android/{proxy_fd,network_bridge}.go`、`core/xfer/{throttle,backup_scheduler}.go`、`core/vault/migration.go` 五域重封契约并完成 `core/api/{backup_v2_handlers,throttle_handlers,search_oplog_handlers,migration_handlers,server}.go` 路由拆分
- 未完成：第一波三路零冲突并行卡 `S7-01`（Android ProxyFD 2MiB/32MiB LRU）∥ `S7-02`（备份 2.0+日志清理）∥ `S7-03`（令牌桶限速+仅 Wi-Fi），以及后续 `S7-04`（搜索+`op_log`）、`S7-05`（`.rpbak` 迁移+`v2.1.0`）
- 坑：① `modernc.org/sqlite v1.64.0` 原生编译含 FTS5 `trigram` 分词器，可直接支持中文 ≥3 字 `MATCH` 与 1～2 字 `LIKE` 子串兜底而零新增依赖，但写入前必须经 `VFS.IsEncryptedPath` 硬拦截整盘及局部 `/私密保险箱` 路径；② `tools/verify` 正则对非测试 `.go` 文件拦截 `token/secret/password` 变量绑定 ≥12 字符字面量，定义 `.rpbak`/ProxyFD 契约常量须避免触发误报；③ 提前将 `core/api/xfer_handlers.go` 备份处理函数抽至 `backup_v2_handlers.go` 并在 `bridge.go`/`engine.go`/`server.go` 预接分发，可保障 `S7-01` ∥ `S7-02` ∥ `S7-03` 源码文件严格 0 重叠

## S7-01 Android ProxyFileDescriptor + 2 MiB 分块 LRU Range 缓存（32 MiB 上限） ✅ 2026-12-13
- 已完成：实现 `core/platform/android/proxy_fd.go`（按需启动 `127.0.0.1:0` 只读 Range 端点，严格校验回环 `Host`、`Origin` 与 `X-RockPan-Proxy-Auth` 随机凭证，落地 2 MiB 分块 + 32 MiB 全局双向链表 LRU 淘汰、`singleflight` 同块合并、30s 空闲超时与 `Close()` 优雅停服释放）；编写 `proxy_fd_test.go` 覆盖 `5 GiB` 随机 seek、`24` 并发同块、LRU 淘汰峰值控在 `<=32 MiB`、鉴权与 `-race` 验证；新建 `ProxyReadCallback.kt` 并升级 `RockPanDocumentsProvider.kt` 接入 `StorageManager.openProxyFileDescriptor`（`size < 0` 或不支持时平滑回退 `createReliablePipe()`）
- 未完成：Android 宿主机本地未安装 Kotlin/Android SDK，Kotlin 壳工程实机/Gradle 编译待 `S7-05` 或 CI Android Matrix 打包验证；其余切片 7 并行卡 `S7-02`、`S7-03` 按规划推进
- 坑：① `openProxyFileDescriptor` 传入的 `Handler` 绝不能复用 `Looper.getMainLooper()`，必须挂到独立后台 `HandlerThread`，否则 `ProxyReadCallback.onRead` 发起本机 `HttpURLConnection` 会触发 `NetworkOnMainThreadException` 并卡死主线程；② LRU 插入新块前须先按 `usedBytes+sz > CacheCapBytes` 循环淘汰尾部旧块，且缓存切片保持不可变，才能保证释放 `cacheMu` 后向 HTTP 响应写出时满足 `-race` 零竞态；③ `HttpURLConnection` 未内置 `416` 枚举常量，且 `onRead` 在非 EOF 区间读到 0 字节时须抛 `EIO` 而非返回 `0` 伪造 EOF

## S7-02 单向备份引擎 2.0（backup_state / Cron / .gitignore / Hash / mirror）与 30/90 天日志自动清理 ✅ 2026-12-13
- 已完成：实现 `core/store/{backup_state,log_prune}.go`（`backup_state` CRUD/失败清单、`PruneOldLogs` 单事务 30/90 天清理与 `RecordBackupOpLog`）、`core/xfer/{backup_cron,backup_ignore}.go`（纯标准库 5 字段 Cron 与默认垃圾+`.gitignore`+自定义规则匹配预览）、升级 `core/xfer/{backup,backup_scheduler}.go`（`ExecuteBackupSpecV2` 流式 SHA-256 校验、仅 Wi-Fi 守卫、`keep|mirror`、`op_log`、3 次单文件重试及 Cron/24h 日志清理调度器），并完善 `core/api/backup_v2_handlers.go`（`schedule_cron`/`confirm_mirror` 强校验与 `state`/`failures`/`preview-ignore` 端点）及全套 `-race` 单测
- 未完成：跨盘聚合搜索（`file_index_fts`）与 `op_log` 批量审计重试 UI 面板待 `S7-04` 承接
- 坑：① `cmd/rockpan-core` 与 `core/platform/android/bridge.go` 会将带 30s 超时的启动 `bootCtx` 传入 `xfer.Engine.Start`，`BackupScheduler.Start` 必须忽略带 `Deadline` 的启动 `ctx` 而派生独立生命周期，仅由 `Stop()` 取消并 `wg.Wait()`；② `Engine` 挂载点在 `backup` 档下自带 `MaxRetries=3` 而其他档为 `1`，`BackupScheduler.ReconcilePending` 跟踪异步 `xfer_task` 失败重试时必须按 `ResolveTaskBudget` 返回的 `WorkerRetries` 计次，避免重复乘算或漏补足 3 次

## S7-03 全局/单任务令牌桶上下行限速 + Android 仅 Wi-Fi 传输守卫 ✅ 2026-12-13
- 已完成：基于已有 `golang.org/x/time/rate` 实现 `core/xfer/throttle.go`（全局+单任务双令牌桶串联、`burst` 步进 `WaitN`、`PrefXferLimits`/`PrefXferWifiOnly` 持久化及切蜂窝挂起/回非计费 Wi-Fi 精准恢复）并接入 `engine.go` 单流读写与 `chunk_download.go` 多线程分片下载；替换 `core/api/throttle_handlers.go` 6 个 `501` 桩并在 `xfer_handlers.go` `XferTaskDTO` 回显 `limit_bps`/`paused_by_network`；升级 `core/platform/android/network_bridge.go` 与 Android 壳（`AndroidManifest.xml` `ACCESS_NETWORK_STATE` + `NetworkMonitor.kt` + `CoreKeepAliveService.kt`）；完善 `ui/src/{api/client.ts,views/TransfersBackupView.vue,views/SettingsView.vue}` 限速与仅 Wi-Fi 守卫面板，全量 `-race` 单测与 Light/Dark 无障碍门禁通过
- 未完成：无（`S7-04` 跨盘聚合搜索与 `op_log`、`S7-05` `.rpbak` 迁移与 `v2.1.0` 发版待后续卡片承接）
- 坑：① 令牌桶不可变替换与流封装顺序——每次热调速率重建新 `rate.Limiter` 指针，且 `WrapReader` 须套在 `idleWatchReader` 外层避免低速限流触发 `30s` 空闲超时，同时 `runSlowWatchdog` 在有效限速 `<= 2×minBPS×shares` 时跳过假性重连；② 挂起/恢复与手动暂停并发收敛——`Engine` 独立追踪 `netPausedTasks` 与 `manualPaused`，并在 `Pause`/`Resume`/网络恢复处有界等待 `doneCh` 收尾且在回写前校验 `isManualPaused` 与阻断态，防止旧协程将已恢复任务覆写回 `paused`；③ 无障碍与门禁细节——`a11y-check.mjs` 未 mock 新增限速/策略路由返回 `{}`，前端需做字段容错，且拆分原生任务选择 `<button>` 后不可再设遗漏摘要可见文本的 `aria-label`（否则触发 `label-content-name-mismatch`）

## S7-04 跨盘聚合搜索（原生检索 + FTS5 隐私硬隔离）与 op_log 批量审计重试面板 ✅ 2026-12-13
- 已完成：实现 `core/store/{file_index,op_log}.go`（`UpsertFileIndexEntries`/`ReplaceFileIndexPrefix`/`DeleteAccountFileIndex`/`DeleteFileIndexByPrefix`/`SearchFileIndex` 及 `InsertOpLog`/`ListOpLogs`/`GetOpLog`/`UpdateOpLogStatus`）与 `core/vfs/search.go`（`dir`/`drive`/`all` 并发聚合 `driver.Searcher` + `file_index_fts` + 目录缓存降级，`Reindex` 与 `PurgeEncryptedIndex` 强制经 `IsEncryptedPath` 与密文特征阻断私密保险箱写入）；完善 `core/api/search_oplog_handlers.go`（`/api/search`、`/api/search/reindex`、`/api/op-logs`、`/api/op-logs/{id}/retry`）并在 `vfs_browser_handlers.go` 抽取流式复制复用 helper 将 `mkdir`/`rename`/`move`/`copy`/`delete` 真实落入 `op_log`；新增 `ui/src/components/{GlobalSearchBar,OpLogSheet}.vue` 并接入 `DriveWorkspaceView.vue`
- 未完成：无（仅剩收官卡 `S7-05` `.rpbak` 导入导出与 `v2.1.0` 发版）
- 坑：① FTS5 `trigram` 分词最小长度 3 字符，1～2 字符中文/英文关键词（如“报告”“go”）用 `MATCH` 必然零命中，须按所有词元均 ≥3 rune 时走带双引号转义的 `FTS5 MATCH`，含短词时自动切换 `LOWER(...) LIKE ... ESCAPE '\'` 兜底并严格转义 `%`/`_`/`\`；② VFS 单盘搜索超时用 `mountCtx` 取消远端 `driver.Searcher` 后，同一协程紧接查本地 SQLite `file_index_fts` fallback 绝不能复用已过期的 `mountCtx`，须改传 `parentCtx` 派生短超时以免误报超时；③ 前后端对齐隐藏内部挂载前缀——`SearchHitDTO.Path` 必须剥离 `/MountPath` 返回盘内相对路径，否则前端 `DriveWorkspaceView` 切换网盘按相对目录跳转会找不到路径

## S7-05 主密码加密配置迁移包（.rpbak 五域重封）+ 全量验收与 v2.1.0 合规发版 ✅ 2026-12-13
- 已完成：实现 `core/vault/migration.go`（`RPBAK001` 二进制信封、Argon2id `m=64MiB,t=3,p=4` 派生与 AES-256-GCM 绑定 `HeaderJSON` AAD 防篡改，强制口令 `>=12` 字符并在 `defer` 中执行 `WipeBytes` 清零）与 `core/api/migration_handlers.go`（`/api/migration/export` 与 `/api/migration/import` 覆盖 `account`、`crypt:<mountID>`、`external:rpc_auth`、`gateway:lan`、`pair:<peerID>` 全部 5 类 Vault 域、挂载/备份/限速配置，并在跨不同 `MemorySealer` KEK 的设备上通过导入/冲突跳过/覆盖/错误口令/AAD 篡改 `-race` 闭环测试）；在 `SettingsView.vue` 安全与保险箱分组接入 `.rpbak` 导出/恢复向导，更新 `android/app/build.gradle.kts` `versionName="2.1.0"`；完成全仓 `-race` 7 项门禁、`RockPan.exe --smoke-test` 与 `tools/release --version v2.1.0` AGPL-3.0 双向校验发布包构建
- 未完成：无
- 坑：① 五域密文 Base64 编码约定并不统一——`crypt.mount.*`（`cryptMountEnvelope`）与 `external.bridge.settings`（`externalBridgeEnvelope`）使用 `base64.RawStdEncoding`，而 `gateway.lan.v1` 与 `mobile_paired_peers_v1` 使用 `base64.StdEncoding`；导出解封与导入重封必须严格按各自域区分 `RawStdEncoding`/`StdEncoding`，混用会直接报 `illegal base64 data at input byte`；② 新机导入容错原子边界——必须先完成 `.rpbak` 解密及全部 5 域在新机 `Vault` 上 `SealCredential` 预重封后再写入 `Store`，避免口令错误或包头 AAD 篡改时半途写入污染目标库；③ 发布前须先提交保持工作区完全 clean 再执行 `tools/release --version v2.1.0`，否则二进制内嵌 `BuildInfo` `vcs.modified=true` 会导致非干净构建
