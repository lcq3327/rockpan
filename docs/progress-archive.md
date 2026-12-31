# PROGRESS 历史归档（M0-01 ～ v2.14.2）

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

## S8-00 切片 8（V2.2）契约冻结（D-021）、004 迁移与六张正交任务卡拆解 ✅ 2026-12-13
- 已完成：锁定决策 `D-021` 并更新 `docs/开发执行规划.md`、产出 `docs/slice-8-plan.md` 与 `docs/cards/S8-00.md`～`S8-05.md`；落地并 `-race` 验通 `core/store/migrations/004_v22_mount_volume_name.sql` 与 `Mount.VolumeName` 仓储；冻结 `driver.Copier`、`platform.VolumeRenamer`、`LoginHelperSpec.HeadlessQR`、前端共享类型（`ui/src/api/client.ts`）以及三份正交 API 桩文件（`drive_ops_handlers.go` / `proxy_handlers.go` / `oauth_app_handlers.go`）并挂入 `server.go` 与 `drive_entity_handlers.go`
- 未完成：第一波三路零冲突并行卡 `S8-01`（多盘文件+权限+Windows免重挂改名）∥ `S8-02`（全局代理+单盘路由+挂盘改名UI）∥ `S8-03`（去弹窗去OpenList内置扫码+Google可选代理），以及 `S8-04`（搜索+资源管理器范式）、`S8-05`（`.rpbak` 兼容+`v2.2.0`）
- 坑：① 凭据扫描正则拦截任何非测试 `.go` 文件中含 `token`/`secret`/`password`/`cookie`/`api_key` 的变量绑定 `>=12` 字符字面量，代理与 OAuth 应用冻结常量必须选用 `PrefNetworkProxy`/`VaultProxyGlobalAAD`/`AuthPass` 等无触发前缀并在 `tools/verify` 验证；② 提前导出 `ui/src/api/client.ts` 的 `requestJSON`、拆出独立桩文件并在 `drive_entity_handlers.go` 预接 `fillDrivePermissionsAndVolume`/`fillDriveProxyInfo`/`applyDriveProxyPatch` 与 `applyLiveVolumeRename` 钩子，才保障 `S8-01` ∥ `S8-02` ∥ `S8-03` 源码文件严格 0 重叠；③ `ActivateMount` 中回填历史空白 `VolumeName` 时必须防空指针检查 `s.cfg.Store != nil` 并写回锁定随机后缀，避免每次挂载 4 位随机码漂移

## S8-01 多盘文件与文件夹完整编辑统一、权限检查、属性统计与 Windows 免重挂盘名实时刷新 ✅ 2026-12-13
- 已完成：实现 `core/driver/copy.go`（`*managedDriver.Copy` 接入 `rockpanfacade.Copy/CopyResult` 与 `Capabilities` 能力探测）、`core/vfs/file_ops.go`（`CreateEmptyFile`、`CopyEntry` 原生 `Copier` 优先 + 递归目录流式复制、`MoveEntry` 同盘/跨盘复制校验后再删源、`NoOverwriteUpload` 预删、`BaiduNetdisk` 0B 占位一致行为及 `StatDirSummary`）、`core/platform/windows/{volume_label,manager}.go`（`Mount` 初始写标与 `RenameVolume` 写 `HKCU\...\MountPoints2` `_LabelFromReg` + `SHChangeNotify` 免重挂刷新）与 `core/api/{drive_ops_handlers,vfs_browser_handlers}.go`（`create-file`/`stat`/`rename-volume`、权限同步校核、`copy`/`move` 递归与跨盘升级及 `op_log` 落库），补齐全套 `-race` 离线单测
- 未完成：前端属性面板、无权限交互提示与资源管理器交互范式由 `S8-04` 承接，设置页改名框由 `S8-02` 承接
- 坑：① 跨盘移动会删除源端文件，API 层必须校验 `allow_delete` 开关并兼顾既有 `TestS503` 未开开关返 `400` 断言（`delete_gate_disabled`），`VFS.MoveEntry` 须先复查目标 `Stat`/大小一致后才删源；② `AliyundriveOpen`/`WoPan` 等 `NoOverwriteUpload=true` 驱动与 `BaiduNetdisk` 0B 占位在覆盖写入时，若覆盖远端已有文件落回 0B 占位必须先删远端旧文件，否则 `VFS.List` 的 `seen[name]` 会被旧远端条目掩盖；③ 新建并行 worktree 不含 gitignored `ui/dist` 会阻塞 `go build ./...`（`ui/embed.go`），且 Windows `MountPoints2` 需同时支持 `WNetGetConnectionW` / `http://` 转 `#` UNC 键与 WinFsp 单字母键

## S8-02 顶层全局代理管理 + 单网盘精细化直连/代理路由策略与单盘挂盘改名 UI ✅ 2026-12-13
- 已完成：升级 `core/driver/{transport,manager}.go` 与 `transport_test.go`（新增 `AccountRoute.Direct`、`PolicyTransport.SetProxyResolver`/`RecalculateDomainFallbacks`/`ClearDomainFallbacks`、`Manager.RefreshProxyRouting`/`RefreshAccountRoutes`、`routeMu` 并发读写隔离及 `#backup` 账号路由归一）；完善 `core/api/proxy_handlers.go` 与 `proxy_handlers_test.go`（持久化 `PrefNetworkProxy` 与 `Vault.SealCredential(VaultProxyGlobalAAD, ...)` 可选口令，实现 `fillDriveProxyInfo`/`applyDriveProxyPatch`/`resolveEffectiveLoginProxy` 挂钩及 `/api/settings/proxy*` 10s 探测与路由热切换）；新建 `ui/src/api/proxy.ts` 并在 `SettingsView.vue` 新增顶层「网络与代理」分组、在 `DriveSettingsSheet.vue` 落地三态代理通道切换与独立「本地挂载盘显示名称」免重挂实时应用，Light/Dark 无障碍扫描 0 阻断
- 未完成：无（`S8-02` 目标全部闭环；与 `S8-01` 多盘权限/Windows 真机盘符改名及 `S8-03` 无弹窗登录协同集成后由 `S8-05` 整包发版验通）
- 坑：① `drive_entity_handlers.go` 在 `req.Crypt != nil` 时会强制置 `needsRebuild=true` 触发卸载重挂，因此 `DriveSettingsSheet.vue` 仅在加密配置实际变更时才传 `crypt`（且未修改 `custom` 代理时不回传已脱敏的 `proxy`），避免单独应用挂盘名称时误重挂或覆盖凭据；② 不改动 `server.go`/`main.go` 前提下，须在 `NewManager` 内即时挂接 `SetProxyResolver` 并调用 `RefreshProxyRouting`，且在 `OpenAccount` 检测 `routingNeedAuth && Vault.IsUnlocked()` 懒重算一次以适配 Vault 主密码锁定态启动；③ 浅色玻璃弹窗（`.rp-sheet`）叠加半透 `tint` 警示背景会拉低红字对比度至 `<4.5:1`，需改用不透明 `var(--color-bg-tertiary)` + 语义色描边保证明暗双主题 WCAG AA 达标

## S8-03 彻底去独立弹窗与去 OpenList 的应用内闭环扫码 + 自建 OAuth 凭据 + Google 可选代理开关 ✅ 2026-12-13
- 已完成：彻底移除全部 `api.oplist.org` 公共登录入口、`mountOplistHelperBar` 与强制外跳弹窗；新增 `core/driver/aliyundrive/qr_login.go` 纯 Go 官方二维码与 `core/api/oauth_app_handlers.go`（Vault 加密封存自建 OAuth 凭据）；升级 `cmd/rockpan/{webview2_capture_windows,login_helper_windows}.go` 实现 `HeadlessQR` 离屏工具窗口自动切签与活体二维码实时抽取（保留 `HttpOnly` COM 捕获），并通过 `resolveEffectiveLoginProxy` 取消 Google 无代理 400 硬阻断，同步新建 `ui/src/api/oauthApps.ts` 与升级 `AddDriveSheet.vue` 应用内闭环面板
- 未完成：无（`S8-01` ∥ `S8-02` ∥ `S8-03` 独立并行推进，`.rpbak` 导入导出兼容 `oauth.app.*` 待 `S8-05` 收官集成）
- 坑：① Go `cgo` 头部注释块内严禁嵌套 `/* ... */` 注释，离屏 `WS_EX_TOOLWINDOW | WS_EX_NOACTIVATE` 窗口须在跳过 `ShowWindow(SW_SHOW)` 的同时对 COM `ICoreWebView2Controller` 保持 `put_IsVisible(TRUE)`，否则 Chromium 会挂起 `<canvas>`/`<img>` 渲染导致抽码为空；② `oauth_app_handlers.go` 与 `qr_login.go` 中非测试常量名不可含 `token`/`secret` 且赋值 ≥12 字符字面量，且 `Delete` 清除 `pref` 需设空串并用非空密文校验区分未配置状态

## S8-04 地址栏右侧常驻全盘搜索与 Windows 文件资源管理器交互范式全面对齐 ✅ 2026-12-14
- 已完成：升级 `core/api/search_oplog_handlers.go`（新增 `ensureAllConfiguredDrivesBoundForSearch` 在 `scope=all` 与全局重建索引时按需激活未挂载账号/缓存并透传失活跳过状态）与 `search_oplog_handlers_test.go`（`-race` 覆盖未挂载账号全盘检索）；将 `GlobalSearchBar.vue` 默认 `scope` 设为 `'all'` 并固定至 `DriveWorkspaceView.vue` 首行可编辑路径地址栏右侧；全面重构 `RpVirtualFileList.vue`（虚拟滚动双视图橡皮筋框选、空白点击/右键、剪切态、`application/x-rockpan-entries` 内部拖拽）、`RpContextMenu.vue`（单条目/多选/空白四态菜单与权限禁用理由）、`RpSidebar.vue`（侧栏跨盘拖放）及 `DriveWorkspaceView.vue` / `RpInspector.vue` / `App.vue`（云端剪贴板、新建空白文件、`statDriveEntry` 深度统计与实时权限明细及全套 Windows 快捷键）
- 未完成：无（仅剩收官卡 `S8-05` `.rpbak` 导入导出兼容 `volume_name`/全局代理/`oauth.app.*` 与 `v2.2.0` 合规发版）
- 坑：① HTML5 `dragover` 阶段浏览器安全策略会屏蔽 `dataTransfer.getData()` 仅可读 `types`，应用内拖拽需同步维护 `activeInternalDrag` 镜像状态，且工作区上传层须显式过滤 `application/x-rockpan-entries` 避免误弹上传遮罩；② `scope=all` 在 `core/vfs/search.go` 对无 `driver.Searcher` 且 `fts=0` 的根目录仅读内存目录缓存而不主调 `List`，懒激活时须同步预热一次根目录缓存；③ 命令栏与右键菜单带可见文字的按钮绝不可额外附加不匹配的 `aria-label`，且浅色不透明卡片（`var(--color-bg-tertiary)`）+ 语义边框比半透 `tint` 更易通过 WCAG AA 对比度门禁

## S8-05 .rpbak 迁移包兼容 V2.2 配置 + 全仓集成验证与 v2.2.0 合规发布 ✅ 2026-12-14
- 已完成：升级 `core/vault/{migration,migration_test}.go` 与 `core/api/{migration_handlers,migration_handlers_test}.go`，将 `.rpbak` 迁移包扩展至七大 Vault 域（新增 `MigrationDomainProxy`/`proxy:global` 与 `MigrationDomainOAuthApp`/`oauth_app:<driver>`）并完整迁移 `Mount.VolumeName`、`network.proxy.v1`、`oauth.app.*` 且保留 `v2.1.0` 五域旧包平滑向后兼容及导入后 `DriverMgr.RefreshProxyRouting` 热同步；升级 `android/app/build.gradle.kts` 至 `versionCode = 220` / `versionName = "2.2.0"`；完成全仓 `-race` 测试、7 项 `tools/verify` 门禁、`RockPan.exe --smoke-test` 与 `v2.2.0` 全套 AGPL-3.0 合规发布包构建与 `--verify-zip` 双向校验
- 未完成：无（切片 8 / V2.2 全部卡片完结）
- 坑：① `proxy:global`（`AuthPassCipherB64`）与 `oauth_app:*`（`oauthAppPrefEnvelope.CipherB64`）均为 `base64.RawStdEncoding` 编码，而 `MigrationVaultEntry.ValueB64` 为 `StdEncoding`，导入阶段若在空认证代理下仍保留旧密码会导致宿主机凭据错配，必须在导出剥离并在导入覆写；② 执行 `tools/release` 构建发版包前须先 `git commit` + `git tag v2.2.0` 保证工作树无已跟踪文件变更，否则产物内嵌 `BuildInfo` 将带有 `vcs.modified=true` 污染溯源信息

## V2.3 界面模块化重构与云端私有 CI/Android 签名 APK 流水线（v2.3.0～v2.3.1） ✅ 2026-12-15
- 已完成：拆分 `ui/src/views/{Settings,Share,TransfersBackup}View.vue` 为 10 个独立子组件；在 `.github/workflows/ci-release.yml` 落地拉取上游 `OpenList v4.2.10` + 自动 `git apply patches/openlist-rockpan.patch` 构建，并使用 Runner 预装 `sdkmanager` 编译三架构 `librockpan.so` 与 `apksigner` 签名校验发布包
- 未完成：无（已连续发布 `v2.3.0`、`v2.3.1` 并转入 P3/P4 功能迭代）
- 坑：① `probe-mount` 调试工具在 Linux 构建下需为 `main_other.go` 提供非 Windows 桩，且 CI 环境下 WebDAV 客户端慢关闭竞态测试阈值需适当放宽；② `android-actions/setup-android` 在 GitHub 新版 Runner 失效，直接定位镜像预装的 `cmdline-tools/*/bin/sdkmanager` 安装 `ndk;26.3.11579264` 与 `build-tools;34.0.0` 更稳定

## P3 前端按需拆包、内置音视频/PDF/Markdown 预览、手动更新检测与收藏迁移 ✅ 2026-12-15
- 已完成：优化 `ui/vite.config.ts` 按需分包；扩展 `core/api/drive_entity_handlers.go`、`core/gw/davfs.go`、`ui/src/utils/safeMarkdown.ts` 与 `FilePreviewModal.vue` 实现内置音视频/PDF/净化 Markdown 预览；新增 `core/api/update_check_handlers.go` 手动更新检测及 `migration_handlers.go` 跨设备收藏持久化迁移
- 未完成：无
- 坑：① Markdown 渲染必须经纯白名单 HTML 净化与外链拦截防止 WebView DOM XSS；② 应用内更新检测默认保持关闭后台自动联网，仅响应显式 `POST /api/settings/update/check` 并遵守 `PolicyTransport` 代理/直连路由

## P4-M1 Android 真机体验与移动端能力补强 ✅ 2026-12-16
- 已完成：增强 `android/.../{MainActivity.kt,RockPanNative.kt}` 与 `AndroidManifest.xml` 支持返回键层级回退、全屏视频播放、系统播放器 `Intent`/SAF 下载导出、相机拍照权限及应用下载目录写入；在 `core/platform/android/manager.go` 与 `core/api/{vfs_browser_handlers,local_roots_other}.go` 增加通知/存储权限体检项与手机相册/下载快捷目录，补充 390×844 窄屏无障碍断言
- 未完成：Kotlin 壳变更待随 `v2.4.0` 推送至 GitHub Actions 执行真机签名 APK 编译验证
- 坑：`DriveWorkspaceView.vue` / `RpSheet.vue` 与原生 `OnBackPressedCallback` 间通过全局 `window` 事件分发返回键时，需优先关闭顶层弹窗与退出浏览根目录后再决定是否切后台

## P4-M2 视频外挂字幕与续播记忆、在线文本编辑回写与图片网格缩略图缓存 ✅ 2026-12-16
- 已完成：新建 `core/api/media_preview_handlers.go` 实现同目录 `.srt`/`.vtt`/`.ass`（基础去标签）转 WebVTT `<track>`、视频续播进度存取、文本/Markdown `ETag` 冲突校验回写与图片持久化磁盘缩略图缓存；升级 `FilePreviewModal.vue`、`RpVirtualFileList.vue` 与 `ui/src/utils/thumbCache.ts`（LRU + Concurrency + JPEG/PNG 支持）
- 未完成：无
- 坑：① `<video>` 挂载外挂字幕 `<track>` 时，Firefox/WebView2 同源 Cookie/自定义鉴权头问题须走 HMAC 短时签名字幕 URL 并在转码期规范化 `,` 时间戳到 `.`；② 在线文本保存需把原 `ETag` 回传并区分 `409 Conflict` 覆盖策略，防止多人/多端并发编辑静默丢数据

## P4-M3 新增 S3/OneDrive/PikPak 驱动、全盘多维筛选与空闲增量索引及保险箱一键迁移 ✅ 2026-12-16
- 已完成：新增纯标准库 AWS SigV4 定制驱动 `core/driver/s3`（全走 `PolicyTransport` + SSRF 防护）、零改上游 `core/driver/{onedrive,pikpak}`（锁死 `use_online_api=false` / `skip_verification=false`）并接入全平台入口与 `AddDriveSheet.vue`；扩展 `file_index.go` / `vfs/search.go` / `search_indexer.go` 与 `GlobalSearchBar.vue` 支持类型/体积/时间/排序、空 `q` 筛选及空闲 D-020 隔离增量索引；新增 `crypt_migrate_handlers.go` 与 `CryptMigrateModal.vue` 实现保险箱批量加密迁入与解密导出
- 未完成：无
- 坑：① Blank-import 上游 `drivers/s3` 会引入 `OpenList/v4/server/common` 破坏 `-mod=readonly`，采用纯标准库 SigV4 + `AdapterSpec.InstantiateCustom` 既维持零新增依赖又确保 100% 受控于 `PolicyTransport`；② `Crypt` 批量移动模式必须在后端复用 `EnqueueCloudBatch` 前置强校 `DeleteGateFailSafe`（未解锁返 `403 delete_gate_disabled`）、根目录保护及迁移后 `PurgeEncryptedIndex`

## P5-00 P5（V2.5）契约冻结、007 增量迁移与三波并行路由桩 ✅ 2026-12-16
- 已完成：锁定 `D-022`；新增 `007_p5_collab_auto.sql`（`union_pool`/`auto_rule`/`auto_rule_run`/`trash_item`/`offline_task` 及外键索引）与 `core/store/p5_types.go`；在 `core/driver/types.go` 冻结可选 `TrashBin` 与 `OfflineDownloader`；落地 `core/api/p5_router.go` + 11 份独占 `501` 路由桩（接入 `server.go` 且继承 `423 Locked`）及 `ui/src/api/p5.ts`、`App.vue` `Ctrl+K` 挂点与懒加载占位组件
- 未完成：Wave 1～4 实现卡（`P5-01`～`P5-08`）待按 `docs/p5-plan.md` 并行/串行推进
- 坑：`routeP5API` 必须在 `server.go` 接于 `/api/drives/connect/` 之后、`/api/drives/` 之前并排除 `connect` 段，且错用 HTTP Method（如 `POST /api/drives/{id}/exif`）直接在 `routeP5API` 返回 `405`，避免回落到 `routeDrivesAPI` 误报 `404`

## P5-01 云端压缩包（ZIP/TAR）Range 免整包浏览与按需单文件解压 ✅ 2026-12-16
- 已完成：落地 `core/vfs/archive.go`（`64 KiB×128` Range 页缓存与 Zip Slip/Bomb 熔断）、`core/api/archive_handlers.go`（`archive/ls`/`archive/preview`/`archive/extract` 云端+本地安全解压与 `op_log`）及 `FilePreviewModal.vue` + `ArchiveExtractSheet.vue`（目录过滤/勾选、成员在线沙箱预览与按需提取）
- 坑：`resolveVFSConflict` 在 `on_conflict=ask` 时返回 `errs.ErrConflict` 而非 `errs.ErrAlreadyExists`；`PolicyTransport` 测试用 `Set-Location '<REPO_ROOT>'` 并按单次请求计测 `<1%` Range 流量避免跨次无缓存累加误报

## P5-02 批量重命名规则引擎与云端/本地目录差异对比 ✅ 2026-12-16
- 已完成：落地 `core/vfs/{batch_rename,folder_diff}.go`（6 类重命名规则、拓扑+临时中转名破环、Hash/时间容差 `±2s` 差异树）与 `core/api/{batch_rename,folder_diff}_handlers.go`（预览/执行/`op_log` 回滚、受保护目录 `403` 拦截及只增补齐）及 `BatchRenameModal.vue` / `FolderDiffModal.vue`
- 坑：`core/xfer.Engine` 上传下载入队入口为 `Enqueue`/`EnqueueWithOptions` 与 `EnqueueCloudBatch(Move:false)`，无 `CreateBatch`；已受禁编辑 `ui/src/api/p5.ts` 限制，正向同步通过 `client.ts` `requestJSON` 发起

## P5-03 空间治理中心与全局 Ctrl+K 命令面板 ✅ 2026-12-16
- 已完成：落地 `core/store/storage_analytics.go`（`file_index_fts` 聚合目录/大文件/冷文件/候选空目录）与 `core/api/storage_analytics_handlers.go`（D-020 加密隔离与 `DeleteGateFailSafe` + 实时空目录核验），升级 `DedupeCleanupView.vue` 并替换 `CommandPaletteModal.vue`（`combobox` 键盘导航与最近 5 条记忆）
- 坑：升级 `DedupeCleanupView.vue` 默认保持查重分段与既有选择器完整不变以兼容 `a11y-check.mjs`；`CommandPaletteModal.vue` 改用 `tokens.css` 合法语义变量（原占位 `--color-text-secondary` 不存在）

## P5-04 剧集连播、音频队列、纯 Go EXIF 与相册时间轴 ✅ 2026-12-16
- 已完成：落地 `core/api/{media_prefs_handlers,photo_exif,album_handlers}.go`（`media.prefs.v1`、纯 Go 前 `64 KiB` JPEG APP1 EXIF 与 D-020 隔离时间轴），升级 `FilePreviewModal.vue`（剧集自然序/`Shift+N`/`P`/PiP/EXIF 抽屉/DLNA 事件）、`AudioMiniBar.vue`、`RpVirtualFileList.vue` 与 `AlbumTimelinePanel.vue`
- 坑：`RpVirtualFileList` 保留既有 `'list'`/`'grid'` DOM，仅扩展 `'timeline'` 与顶部图标开关以免回归 `drives-grid-thumbs` 无障碍检测

## P5-05 局域网 DLNA 投屏与自然序 .m3u 播单导出 ✅ 2026-12-16
- 已完成：新增纯标准库 `core/dlna/{ssdp,soap}.go`（2.5s SSDP 多播、RFC1918/Tailscale 私网 SSRF 防护与 `AVTransport` SOAP）及 `core/api/dlna_handlers.go`（单私网 IP `:0` 206 `Range` + WebVTT HMAC 流中继、`.m3u` 自然序导出）与 `DlnaCastSheet.vue` / `DrivePane.vue`
- 坑：`dlna_handlers` 使用 `sync.Map` 管理每 `Server` 懒加载中继监听器并通过 `dlnaAllowLoopbackForTest` 严格隔离测试与生产 SSRF 防线

## P5-06 多盘合并池（Union View）与 13 盘汇总配额仪表盘 ✅ 2026-12-16
- 已完成：落地 `core/store/union_pool.go`、`core/vfs/union.go`（`all_merge`/`first_found` 目录融合与 `most_free`/`first_fit`/`round_robin` 选盘及无配额降级）及 `core/api/union_handlers.go`（13 盘并发配额汇总、D-020 禁止 Crypt 成员 `400 union_crypt_forbidden`、合并浏览与路由上传）、`StoragePoolsView.vue` 与 `RpSidebar.vue`
- 坑：合并池上传将 multipart 流暂存于受控 `0600` 临时分片以精确传入 `size` 兼容需确定长度的上游驱动；对局部/整盘 Crypt 祖先目录重叠同样强阻断

## P5-07 自动化整理规则引擎与双轨防误删回收站 ✅ 2026-12-16
- 已完成：落地 `core/store/{auto_rules,trash_store}.go`、`core/vfs/trash.go`（Track A `/.rockpan_trash` 软删除 + Crypt `Vault` 密封零明文落库 + Track B `driver.TrashBin`）、`core/xfer/auto_rules.go`（`min_age_sec` 稳定期、`wifi_only` 与删源门控）及 `TrashCenterSheet.vue` / `AutoRulesPanel.vue`
- 坑：`EnqueueOptions` 未带 `WifiOnly` 字段，`EvaluateAutoRule` 在调度入队阶段直接通过 `IsWifiOnlyBlocked()` 执行网络守卫；后续 `P5-08` 再视需要挂载 UI 弹窗入口

## P5-08 统一离线下载中心、.rpbak 兼容扩展与 v2.5.0 全端发布收官 ✅ 2026-12-16
- 已完成：落地 `core/driver/pikpak/offline.go`（受控 `OfflineDownloader`，零修改 `third_party`）、`core/store/offline_task.go` 与 `core/api/offline_handlers.go`（PikPak `native_cloud` + 其余盘/Crypt 诚实 `aria2_relay` 自动 `VFS.PutStream` 回传）；扩展 `.rpbak` 迁移包（`MigrationDomainTrash` 第 8 域 Vault 重封 + `union_pool`/`auto_rule`/`media.prefs.v1`/`trash.config.v1`，`v2.1`/`v2.2` 100% 向后兼容）；新增 `OfflineDownloadSheet.vue` 并集成全套 P5 面板至工作区/传输/设置页，全端升级 `v2.5.0`（Android `versionCode=250`）
- 坑：`tools/verify` Gate #4 扫描非测试代码中的凭据字面量，`PikPak` 客户端 ID/Secret 需直接复用上游 `openlistpikpak.*ClientID`/`*ClientSecret`；`sync.Map` 隔离每 `Server` 的后台 Aria2 中继协程确保 `-race` 无泄漏

## 发版流程优化（Windows 纯 GUI 包 + 本地版本更新自动触发 GitHub 发版） ✅ 2026-12-16
- 已完成：更新 `tools/release` 移除 Windows 发布包中的 `rockpan-cli.exe` 并增加 `--targets`、`--publish-github` 与违规组件审计拦截；升级 `.github/workflows/ci-release.yml` 与 `.githooks/post-commit` 实现本地版本更新自动打标推送触发 GitHub Release；更新 `AGENTS.md` / `docs/BUILD.md` / `release-build` 规范，本地重打并审计 `v2.5.0` 三端包（待完成 GitHub 凭据登录后执行 `--publish-github --version v2.5.0`）
- 坑：`post-commit` 在非交互终端推送时需显式设置 `GIT_TERMINAL_PROMPT=0` 与 `GCM_INTERACTIVE=never`，避免 credential-manager 卡死阻塞本地提交；`.githooks/post-commit` 在 Windows 下须保持 LF 换行与 `+x` 索引权限位

## v2.5.1 根治 WebDAV PROPFIND 跨 TTL 回落 Stat 与目录缓存 O(N^2) 退化 ✅ 2026-12-17
- 已完成：升级 `core/gw/davfs.go` 在 `propfindSnapshot` 建立 `childrenByPath` 使 `Stat`/`OpenFile` O(1) 复用单次 `List` 快照；将 `core/vfs/cache.go` `dirCache.lookupChild` 改为基于 `byName` 的零切片拷贝 O(1) 查询，并全端升级 `v2.5.1`（Android `versionCode=251`）
- 坑：全目录 `PROPFIND Depth:1` 下 `x/net/webdav` 会按子条目逐个 `Stat`；旧实现每次 `lookupChild` 拷贝整份 2500 元素切片并线性扫描构成 O(N^2) 且在越过 `obsidian` 档 `15s` TTL 时会穿透触发底层 `driver.Stat`

## P6-00 P6（V2.6 方向 B+D）契约冻结、008 增量迁移与三路正交路由桩 ✅ 2026-12-17
- 已完成：锁定决策 `D-023` 与产出 `docs/p6-plan.md`；新增 `core/store/migrations/008_p6_sync_mobile_nas.sql`（6 张新表：`sync_pair`/`sync_state`/`sync_conflict`/`offline_cache_item`/`mobile_photo_backup`/`console_share_link`）与 `core/store/p6_types.go`；落地 `core/api/p6_router.go`（挂入 `server.go` 继承 `423 Locked`）+ 4 份正交 `501` 桩与 `ui/src/api/p6.ts`
- 未完成：Wave 1 并行卡 `P6-01`（双向同步）∥ `P6-02`（Android 相册+离线缓存）∥ `P6-03`（NAS Web 控制台+外链）及 `P6-04` 收官发版
- 坑：① 凭据扫描正则对非测试 Go/TS 文件拦截含 `token/cookie/password/secret` 变量赋值 `>=12` 字符字面量，P6 常量与 DTO 命名须选用 `VaultConsoleAdminAAD`/`pass_code`/`share_key` 等安全命名；② `console_share_link` 外链必须严格防 Crypt 明文泄露并按 SHA-256/Argon2id 存储校验，禁止口令进 URL

## P6-01 方向 B 三方状态受控双向同步引擎与冲突副本面板 ✅ 2026-12-17
- 已完成：落地 `core/store/sync_repo.go`（`sync_pair`/`sync_state`/`sync_conflict`）、`core/xfer/sync_engine.go`（Dry-Run/三方比对/原子下载/默认 `keep_both` `.conflict-<dev>-<ts>` 与 `trash_only` 软删+`DeleteGateAllowed`+`wifi_only` 守卫）、`core/api/sync_handlers.go` 与 `ui/src/components/SyncPairsPanel.vue`
- 坑：扫描本地同步目录必须显式跳过 `.rockpan_trash`、`.part` 与 `.conflict-*` 副本避免冲突副本自身再触发循环同步；删除传播须复用 `isVFSDeleteAllowed` 双重核验防止越权删云端文件

## P6-02 方向 D1 Android 原生自动相册备份与星标文件 LRU 离线缓存 ✅ 2026-12-17
- 已完成：落地 `core/store/mobile_cache_repo.go`、`core/vfs/offline_cache.go`（D-020 加密禁落盘、`512 MiB` LRU 淘汰与 `.part` 原子切换）、`core/platform/android/photo_backup.go`（`set_power`/`photo_backup_tick` 复用 `backup_state` 去重）、Kotlin `PhotoBackupJobService.kt`（原生 `JobScheduler` 非计费/低电量/充电调度）、`core/api/{offline_cache,mobile_backup}_handlers.go` 与 `MobileOfflinePanel.vue`
- 坑：已缓存路径若后续被配置为局部 Crypt 加密目录，`OfflineCacheManager` 同步时必须主动清理旧明文副本再拒绝同步；移动端 `source_dirs` 数组与数据库 `source_dirs_json` 字符串须在 API DTO 层双向转换

## P6-03 方向 D2 NAS/Docker 无头 Web 控制台、只读外链与部署模板 ✅ 2026-12-17
- 已完成：落地 `core/store/console_share_repo.go`、`core/api/web_console.go`（Argon2id 口令/5 次 429 限流/`--allowed-hosts`/`--trusted-proxies` CIDR）、`console_share_handlers.go`（`/share/{key}` 只读防 Crypt 与次数/过期检查）、`cmd/rockpan-core/main.go`（`--web-console`/`--api-bind-private` 与启动信号早取消优雅退出）、`deploy/{Dockerfile,docker-compose.yml,Caddyfile.example,nginx-rockpan.conf}`、`docs/NAS_DOCKER.md` 与 `ConsoleSharesPanel.vue`
- 坑：`TestHeadlessCoreGracefulSignalExit` 在高并发 `-race` 下 250ms 信号可能在 `store.Open` 迁移中途抵达，须在 `runHeadless` 识别 `ctx.Err() != nil && errors.Is(err, context.Canceled)` 优雅收尾并返回 `nil`

## P6-04 .rpbak 迁移扩展、三面板全端集成与 v2.6.0 发布收官 ✅ 2026-12-17
- 已完成：扩展 `core/vault/migration.go`（`SyncPairsJSON`/`MobilePhotoBackupJSON`/`ConsoleSharesJSON`）与 `core/api/migration_handlers.go`（支持 P6 同步对、Android 相册策略、`offline.cache.v1` 与哈希态只读外链 `.rpbak` 跨机密文往返及 `skip`/`overwrite` 策略并兼容 `v2.1`～`v2.5` 旧包）；将 `SyncPairsPanel`、`MobileOfflinePanel` 与 `ConsoleSharesPanel` 懒加载挂入 `TransfersBackupView.vue` / `SettingsView.vue` 并升级 `a11y-check.mjs`；全端版本号升至 `v2.6.0`（Android `versionCode=260`）
- 未完成：无（P6 / V2.6 全阶段收官）
- 坑：`ConsoleShareLink` 库结构体把 `ShareKeyHash` 与 `PassHash` 标为 `json:"-"`，迁移必须经专有内部信封 `migrationConsoleShareRecord` 仅在 `.rpbak` AES-256-GCM 密文载荷内往返，并在 `overwrite` 导入时按 `ShareKeyHash` 查重清理旧记录防唯一键冲突；同时确认所有挂载到主视图的 P6 子组件在桌面与 390×844 窄屏 Light/Dark 均 0 溢出、0 对比度/ARIA 违例

## v2.6.1 修复云端 CI 并发竞态（DeleteTask 复活 .part 与双引擎测试争抢） ✅ 2026-12-17
- 已完成：在 `core/xfer/engine.go` 引入 `deletingTasks` 拦截集合与 `runningEntry.deleted` 标记，杜绝 `DeleteTask(ctx, id, true)` 取消协程后在删库间隙被 `pickAndExecuteOne` / `Resume` / 网络恢复协程回写 `queued` 并复活 `.part`；修复 `core/xfer/xfer_test.go` `TestMultiChunkSpeedTierConcurrencyAndFallback` 及时关闭共享 `store` 的临时第二引擎 `eng2`，新增 15 轮并发压测 `TestDeleteTaskWithDeleteTempNeverResurrectsPartFile` 并升版至 `v2.6.1`（Android `versionCode=261`）
- 坑：① `DeleteTask` 清空 `manualPaused` / `netPausedTasks` 并取消 `running` 后若不标记 `deletingTasks`，兄弟 worker 在 `DeleteXferTask` 落库前会把 `wasPaused` 任务误判为可恢复 `queued` 重启下载并重建 `.part`；② 同库持久化重启校验临时创建的 `eng2` 必须先显式 `Close()` 再入队后续并发测试，否则双引擎共享 SQLite 会争抢同一任务的 `.part` 重命名导致 `no such file or directory`

## v2.6.2 修复 Win11 家庭版 26H1 WebClient 挂盘故障、引入回环能力令牌与真 WinFsp 构建及版本统一治理 ✅ 2026-12-17
- 已完成：在 `core/gw/server.go` 新增仅限回环的随机 128-bit WebDAV 能力令牌路径 `/dav/<token>/...` 与无状态 `OPTIONS /` 探测以彻底绕开 Win11 `BasicAuthLevel=1` 门槛；重构 `core/platform/windows/{manager,volume_label,winfsp_host_*}.go` 精准区分 WebClient 缺失/禁用/`MRxDAV`/代理冲突/未重启 7 类错误并补全 `Restart-Service -Name WebClient -Force` 去重脚本，同时以 `rawRemotes` 隔离令牌不回显 `RemoteUNC` 且真实校验 `-tags winfsp`（配合 `.github/workflows/ci-release.yml` 安装 WinFsp SDK 与 `tools/release --require-winfsp`）；收敛前端 `APP_RELEASE_VERSION` 单一真相源、清理 `SettingsDiagnosticsPanel.vue` 重复版本行与 `'v2.5.0'` 残留并全端升级发版 `v2.6.2`（`versionCode=262`）
- 坑：① Windows `WebClient` 仅在服务启动时读取一次 `BasicAuthLevel` 等参数，运行中改注册表只跑 `Start-Service` 是空操作，所有修改脚本末尾必须合并去重一次 `Restart-Service -Name WebClient -Force`；② 桌面端因 WebView2 启用 `CGO_ENABLED=1`，`cgofuse` 会从纯 Go DLL 加载切入需 `fuse.h` 的 `host_cgo.go`，若未传入 `-tags winfsp` 即会静默回退 `winfsp_host_cgo_fallback.go`，不可仅凭本机存在 `winfsp-x64.dll` 误报 `WinFspInstalled=true`

## v2.6.3 双端登录优先级、安卓隔离网页登录、桌面顶底栏重构与 CHANGELOG 硬门禁 ✅ 2026-12-17
- 已完成：新增 `catalog?client=desktop|android` 动态登录顺序、解锁 `manual_token`、落地 `LoginWebViewActivity.kt`（`@Volatile pageUrlCache` 保线程安全）与 Google `client_secret_*.json` 导入/OneDrive Worker PKCE（`4fd36fd`）；清空桌面顶栏重叠文字与 Win32 图标并移入全宽底栏 `RpStatusBar.vue`（`50f4561`）；新增 `CHANGELOG.md` 及 `tools/release`/Hook/CI 硬校验与 Release Notes 拼接（`8c9213e`），全端升级 `v2.6.3`（`versionCode=263`）
- 未完成：无（本地无 Android SDK，`build-android-apk` 由 GitHub Actions 编译签名）
- 坑：① Vue 组件有可见文本时不可附加不包含可见文本的 `aria-label`，否则 `test:a11y` 报 `label-content-name-mismatch`（仅留 `title` 即可）；② Android 进程内多 `WebView` 共享 `CookieManager`，退场清理绝对不可 `removeAllCookies`，且 `@JavascriptInterface` 在后台线程回调时不可读取 `webView.url`；③ `.githooks/post-commit` 在 Windows 修改后须确保无 `\r` 且 PowerShell `[IO.File]` 需传绝对路径

## v2.6.4 根治传输暂停/恢复迟到覆写 paused 竞态并补发全平台正式 Release ✅ 2026-12-20
- 已完成：定位 `v2.6.3` Tag 流水线 `50007065651` 失败根因并在 `core/xfer/engine.go` 将 `delete(e.running)`/`close(doneCh)` 后移至最终 DB 状态落盘后、补全 `e.mu` 二次复查与 5s 等待超时；`cloud_transfer_test.go` 改 `atomic.Int64` 并新增 12 轮极速压测 `TestPauseResumeRapidLoopNeverSticksPaused`（`558a0ad`，15 轮 `-race` 全绿）；全端升版 `v2.6.4`（Android `versionCode=264`）携带 `ROCKPAN_OAUTH_WORKER_URL` + `ROCKPAN_BAIDU_CLIENT_ID` 正式发版
- 坑：worker 协程绝不能在最终 `UpdateXferStatus` 落盘前提前 `close(entry.doneCh)`，否则 `Pause` 返回后调用方立刻 `Resume` 写入 `queued`，迟到的旧 worker 仍会按旧 `isManualPaused=true` 快照将其覆写回 `paused` 导致任务永久卡死

## v2.6.5 稳态收口（联通/天翼/百度根路径修复、13 盘契约测试、Windows CI 护栏与文档补齐） ✅ 2026-12-23
- 已完成：合入联通扫码 `1001000021` 及 `WoPan`/`189Cloud` 备驱默认 `root_folder_id` 修复（`eb00793`，真机实测通过）；新增 `core/driver/all_drivers_contract_test.go` 覆盖全部 15 个适配规范并顺手捕获补齐 `BaiduNetdisk` 默认 `root_folder_path="/"`，同时在 `ci-release.yml` 为 `windows-latest` 补充 `-tags winfsp -race` 单测与解压 `--smoke-test`（`970f484`）；新建 `README.md`、校准 `docs/{DRIVERS,BUILD,OAUTH_SETUP}.md` 并归档 21 节历史进度至 `docs/progress-archive.md`（`70c514e`），清理本地 1.28 GiB 构建产物并升版 `v2.6.5`（`versionCode=265`）
- 未完成：无（已进入稳定维护态）
- 坑：① 上游 `BaiduNetdisk` 嵌入 `RootPath`（`DefaultRoot: "/"`）但 `Init()` 不回填空白 `RootFolderPath`，必须在 `baidu/adapter.go` 提前兜底；② `ResolveRootObj` 对 `139Yun`/`189CloudPC`/`Thunder`/`PikPak` 未显式设根时返回空串属上游原生约定（`139Yun`/`189CloudPC` 在 `Init()` 动态回填，`Thunder`/`PikPak` 原生空串代表根），契约测试应精准区分 `ID` 必填根、`Path` 根与原生空根

## mobile-hig 移动端四阶段界面重构与全三端回归验收 ✅ 2026-12-24
- 已完成：阶段 1～3 依次落地移动端语义令牌与沉浸式壳（`761db3b`）、内嵌分组网盘首页/推入式单行导航/左滑文件列表/`RpActionSheet`（`3c4caa0`）、二级推入设置与独立关于页/传输紧凑分段卡片/分享剪贴板卡片/分组添加向导（`7a8ccef`）；阶段 4 补齐 `MainActivity.kt` `onConfigurationChanged` 与 `O_MR1` 保护、`LoginWebViewActivity.kt` Edge-to-Edge/日夜自适应与安全区边距，并将 `ui/scripts/a11y-check.mjs` 扩展至桌面 `1280×840` + 平板 `820×1180` + 手机 `390×844` 全三端浅暗色回归（`tools/verify` 7 门全绿、`./cmd/...` + `./tools/...` `-race` 全绿、Linux `amd64` 交叉编译通过、Windows `--smoke-test` `EXIT=0`）
- 未完成：本宿主机未安装 Android SDK / NDK / JDK / Gradle，无法本地编译 APK，待 CI（`.github/workflows/ci-release.yml` `build-android-apk`）或具备 SDK 环境构建签名验证
- 坑：① API 26（`minSdk=26`）上 `View.SYSTEM_UI_FLAG_LIGHT_NAVIGATION_BAR` 属 API 27（`O_MR1`）新增常量，旧版路径须按版本判断保护；② 移动端主按钮悬停态与警示文本在暗色/浅色半透明叠层下易跌破 `4.5:1`，须通过 `ui/design/tokens.json` 调整 `mobile.color.*`（`accent: #005EC4`、`accent-hover: #004EA3`、`orange-text: #8A3D00`）并经 `gen-tokens.mjs` 重新生成

## v2.6.6 正式发版（默认下载路径、合并池置顶虚拟盘与移动端四阶段重构） ✅ 2026-12-24
- 已完成：同步升版至 `v2.6.6`（`ui/src/api/client.ts`、`android/app/build.gradle.kts` `versionCode=266`、`ui/scripts/a11y-check.mjs` mock 版本），补全 `CHANGELOG.md` `## [v2.6.6]` 变更记录与 `v2.6.5` 回退指引，纳入 `b12077c`、`af77a1d`、`761db3b`、`3c4caa0`、`7a8ccef`、`ebae32d` 并推送 `main` 与 `v2.6.6` 标签触发 GitHub Actions 全平台发布矩阵
- 未完成：安卓安装包编译与签名交由远端 `ci-release.yml`（`build-android-apk`）产出，后续可在安卓真机安装验证沉浸式状态栏、边缘手势与登录容器
- 坑：`.githooks/post-commit` 会自动创建带注释标签 `v2.6.6` 并尝试原子推送，提交后须用 `git ls-remote --heads --tags origin main v2.6.6` 核验远端双引用是否确实对齐本地 `HEAD`

## v2.6.7 正式发版（挂载盘名修复、文件夹拖放展示修复与按需实盘空目录扫描） ✅ 2026-12-24
- 已完成：纳入 `0daf2bb`（挂载盘名乱码修复）、`d7a41c3`（文件夹拖放传输展示修复）与 `16b7aba`（Schema v9 显式 `is_dir` 索引修正、`PathCacheInvalidator` 缓存穿透加固及按需云端实盘空目录扫描）；同步升版 `v2.6.7`（Android `versionCode=267`、`CHANGELOG.md`、`a11y-check.mjs`）并经完整 7 门禁、真后端 5 场景 E2E 与临时桌面端冒烟验证后发布
- 未完成：安卓 APK 构建与签名交由远端 `ci-release.yml` 完成
- 坑：SQLite FTS5 不支持 `ALTER TABLE ADD COLUMN`，迁移 `009` 采用建新虚表+拷数据+删旧表+重命名实现；此外 `file_index_fts` 仅属局部搜索缓存，空目录判定必须通过强制穿透缓存的实盘枚举完成且遵循「宁漏勿错」

## A0-00 安卓纯原生 Jetpack Compose + Material 3 基建与工程骨架 ✅ 2026-12-25
- 已完成：本机 Ubuntu 24.04 ARM64 补齐 Go `1.26.4`、OpenJDK `17`、Gradle `8.9`、Android SDK `34` + `build-tools;34.0.0`（跳过 NDK）与 `libc6-amd64-cross` / `QEMU_LD_PREFIX=/usr/x86_64-linux-gnu`；补录 `DECISIONS.md` `D-024`，更新 `AGENTS.md` §1 并新建 `docs/android-compose-plan.md`；Go 侧 `bridge.go`（内存返回 `api_token`）与 `server.go`（放行 `X-RockPan-Client: android-native`）落地并补充单测；Android 工程升级 Compose BOM `2024.09.03` / Material 3 / Coil 3 `3.0.4` / Media3 `1.4.1` / OkHttp `4.12.0` / SplashScreen `1.0.1`（全量 Apache-2.0、兼容 `compileSdk = 34`），移除 `MainActivity` 中的 WebView 并搭建四 Tab（首页/文件/传输/我的）纯原生壳、保险箱解锁页与双桶私有缩略图缓存（`thumbs_plain` / `thumbs_crypt`）；修复 `.gitignore`（`.gradle/` 与 `/data/` 锚定），不升版本号（维持 `v2.6.7` / `versionCode = 267`）
- 验收：`tools/verify --skip-ui` 全启用门禁 ✅ PASS（`go build & go vet` 0 error、`./tools/...` + `./core/...` `-race` 全绿、上游边界干净、安全扫描 0 命中）；`gradle -p android --no-daemon :app:testDebugUnitTest :app:assembleDebug :app:assembleRelease` `BUILD SUCCESSFUL`（6/6 JVM 单测通过、`lintVitalRelease` / R8 / 资源收缩全绿，产出 `app-release-unsigned.apk` `1.6M`）
- 未完成：本机未装 NDK，三架构 `librockpan.so` 与完整可装 APK 由 CI（`ci-release.yml`）产出 `v2.6.7-ci` 验证；下一阶段进入 **Phase 1（`A1-01` 首页与保险箱完整体验）**
- 坑：① `.gitignore` 原先未锚定的 `data/` 规则会静默忽略 `android/app/src/main/java/io/rockpan/app/data/` 源码包，必须锚定为 `/data/` 并补 `.gradle/`；② ARM64 Linux 运行 Google 官方 `x86_64` 版 `aapt2` 须安装 `libc6-amd64-cross` 并设置 `QEMU_LD_PREFIX=/usr/x86_64-linux-gnu`；③ `ui/embed.go` 嵌入 `all:dist`，新克隆仓执行 `go build`/`core/platform/android` 单测前须先 `pnpm --dir ui run build` 生成 `ui/dist`；④ Android 单元测桩 `android.jar` 不暴露 `com.sun.net.httpserver.HttpServer`，HTTP 测试桩改用纯 JDK `java.net.ServerSocket`

## A1-01 安卓纯原生保险箱与消费级多盘首页 ✅ 2026-12-25
- 已完成：零 Go 改动，复用既有 5 个回环 API（`/api/drives`、`/api/drives/{id}/mount`、`/api/quick-access`、`/api/xfer/tasks`、`/api/offline-cache`、`/api/probes/{summary,run}`）；扩展 `ApiModels.kt` / `RockPanApiClient.kt`（95s 巡检客户端）/ `Formatters.kt`（保留扩展名中间省略与相对时间），新增 `DriveBranding.kt`、`HomeDashboardCalculator.kt`（合并池置顶且严格排除合并池/临时分享防重复计容）、`HomeViewModel.kt`（并发隔离拉取）、精修 `VaultUnlockScreen.kt`（触感反馈+错误提示条）、消费级 `HomeScreen.kt`（下拉刷新、多色堆叠总容量卡、四宫格快捷入口、健康预警与活跃传输条、手机单列/平板双列网盘配额卡与一键挂卸载、最近访问/收藏分段列表）并接入 `RockPanApp.kt`（状态转场动效、`SnackbarHost` 与传输 Tab 实时角标）；版本维持 `v2.6.7` / `versionCode = 267`
- 验收：`go build ./... && go vet ./...` 退出码 `0`；`gradle -p android --no-daemon :app:testDebugUnitTest :app:assembleDebug :app:assembleRelease` `BUILD SUCCESSFUL in 2m 18s`（12/12 JVM 单测通过、`lintVitalRelease` / R8 / 资源收缩全绿，产出 `app-release-unsigned.apk` `1.7M`）；`A0-00`（`2811592`）GitHub Actions 全 5 构建任务（含 Android APK）已绿灯
- 未完成：下一卡进入 **A1-02（「文件」核心浏览与操作 + 跨盘全局搜索）**
- 坑：Kotlin `SharedFlow`（`replay = 0`）单测中若直接 `async { flow.first() }` 后立即触发 `tryEmit`，在单线程 `runBlocking` 下会因订阅晚于发射而永久挂起，必须改用 `async(start = CoroutineStart.UNDISPATCHED)` + `withTimeout`

## A1-02 安卓纯原生文件浏览器与跨盘全局搜索 ✅ 2026-12-25
- 已完成：零 Go 改动，复用既有 14 个回环接口；扩展 `ApiModels.kt` / `RockPanApiClient.kt`（流式 multipart 上传、缩略图 URL、挂载表、目录/文件 CRUD、搜索、收藏/最近访问）与 `AppPreferences.kt`（每目录视图模式记忆，上限 100 条）；新增 `AndroidFileBridge.kt`（`ContentResolver` 64 KiB 流式请求体、回环安全 `DownloadManager` 下载与外部播放器拉起）、`FileBrowserHelpers.kt`（合并池 `sourceDriveId`/`sourcePath` 真实 VFS 路径解析、媒体目录默认网格策略、文件名清洗）、`FileBrowserViewModel.kt`、`GlobalSearchViewModel.kt`、`FolderPickerSheet.kt`、`GlobalSearchScreen.kt`、`FilesScreen.kt`（平板 ≥840dp 双栏侧边栏、顶部搜索胶囊、横向面包屑、排序/网格切换、Coil 3 双桶私有缩略图、避让屏幕边缘的左滑快捷按钮、长按多选浮动批量操作栏、上传进度条、FAB 上传/新建、属性 Sheet 与显式动词删除确认弹窗）并接入 `RockPanApp.kt`（首页搜索/网盘直达联动）；版本维持 `v2.6.7` / `versionCode = 267`
- 验收：`go build ./... && go vet ./...` 退出码 `0`；`gradle -p android --no-daemon :app:testDebugUnitTest :app:assembleDebug :app:assembleRelease` `BUILD SUCCESSFUL in 3m 17s`（17/17 JVM 单测全绿、`lintVitalRelease` / R8 / 资源收缩全绿，产出 `app-release-unsigned.apk` `2.3M`）；`A1-01`（`100a44d`）CI `run #31` 绿灯通过
- 未完成：下一卡进入 **A1-03（全原生媒体预览与播放：Coil 双指缩放看图灯箱 + Media3 音视频播放器 + 文本/Markdown/PDF 预览）**，届时顺手替换 `FilesScreen.kt` 中 `NoteAdd` / `OpenInNew` 两个 `AutoMirrored` 图标提示
- 坑：合并池虚拟条目调用 `/api/vfs/{rename,move,copy,delete}` 时必须优先解析 `source_drive_id` + `source_path` 映射的真实挂载根路径；大文件上传必须走 `ContentUriRequestBody` 流式直传配合 `streamingHttpClient`（零短总超时），严禁整包读入内存

## A1-03 安卓纯原生媒体预览与音视频播放器 ✅ 2026-12-25
- 已完成：零 Go 改动，复用既有 8 个回环接口（`preview`/`save-text`/`stream-url`/`subtitles`/`subtitle`/`media/progress`/`media/prefs`）；更新 `AndroidManifest.xml`（`FOREGROUND_SERVICE_MEDIA_PLAYBACK`、`supportsPictureInPicture` 与 `RockPanMediaPlaybackService`）、`ApiModels.kt`、`RockPanApiClient.kt`（字幕、进度、偏好、2 MiB 文本预览与保存、64 MiB 流式临时文件下载及超限清理）与 `ThumbnailCacheManager.kt`（`pdf_preview/` 随保险箱锁定/清空缓存销毁）；新增 `MediaPreviewHelpers.kt`、`RockPanMediaPlaybackService.kt`、`AudioPlayerController.kt`、`ImageLightboxScreen.kt`（`HorizontalPager`+双指缩放/双击切换+双桶缓存隔离）、`VideoPlayerScreen.kt`（Media3 ExoPlayer、亮度/音量/进度手势、双击 ±10s、外挂 `.srt`/`.vtt` 字幕切换、倍速记忆、画中画、横竖屏、适应/铺满、外部播放器兜底且加密视频禁存断点）、`AudioPlayerComponents.kt`（迷你播放条+队列面板）及 `DocumentPreviewScreen.kt`（纯 Compose Markdown 排版+字号调节+在线编辑与 `409` 冲突确认+`PdfRenderer` 异步分页渲染并在关闭时删除临时文件）；接入 `MainActivity.kt`、`FilesScreen.kt`（点击直开预览、操作单置顶「预览 / 播放」并顺手修复 `NoteAdd`/`OpenInNew` `AutoMirrored` 图标）与 `RockPanApp.kt`；版本维持 `v2.6.7` / `versionCode = 267`
- 验收：`go build ./... && go vet ./...` 退出码 `0`；`gradle -p android --no-daemon :app:testDebugUnitTest :app:assembleDebug :app:assembleRelease` 零 Kotlin 告警通过（21/21 JVM 单测全绿、`lintVitalRelease` / R8 / 资源收缩全绿，产出 `app-release-unsigned.apk` `3.3M`）
- 未完成：下一卡进入 **A1-04（13 盘完整添加向导与扫码/网页/令牌登录联动）**
- 坑：Coil 3 的 `SubcomposeAsyncImageScope.painter.state` 是 `StateFlow<AsyncImagePainter.State>` 而非 Compose `State`，必须 `collectAsState()` 后再分支判断 `Loading`/`Error`，否则编译仅报 `always false` 告警且运行时永远不显示加载圈/错误占位；另外 `LocalLifecycleOwner` 应从 `androidx.lifecycle.compose` 导入

## A1-04 安卓纯原生 13 盘添加向导与多通道登录联动 ✅ 2026-12-25
- 已完成：零 Go 改动，复用既有 10 个回环接口（`connect/{catalog,start,validate-dir,status,verify}`、`settings/oauth-apps`、`proxy/detect`、`accounts`）；修复 `DriveBranding.kt` 的 `"Onedrive"` 大小写匹配；扩展 `ApiModels.kt`（动态 `addition: JsonObject?`）与 `RockPanApiClient.kt`（40s/45s 超时匹配 Go 端）；新增 `AndroidAuthBridge.kt`（纯 JDK `URI` 官方 HTTPS 校验并拦截 `oplist.org`/`extscreen.com`、Chrome Custom Tabs、`LoginWebViewActivity` 受控 Intent、`MediaStore` 原子存二维码与官方 App 包名唤起）、`AddDriveHelpers.kt`（拼装第 13 盘 WebDAV、OAuth 前置判定、Google `client_secret_*.json` 解析与 WebDAV 安全锁死 `tls_insecure_skip_verify = false`）、`AddDriveViewModel.kt`（1.2s 轮询、切换/关闭/锁箱清敏）与 `AddDriveScreen.kt`（主力 5 盘+折叠 8 盘、扫码/受控网页/OAuth/短信/账密/S3/OneDrive/WebDAV/手动 Token 全表单、深链 `rockpan://oauth-done` 与 `ON_RESUME` 即时复查）；接入 `MainActivity.kt`、`RockPanApp.kt` 与 `FilesScreen.kt`；版本维持 `v2.6.7` / `versionCode = 267`
- 验收：`go build ./... && go vet ./...` 退出码 `0`；`gradle -p android --no-daemon :app:testDebugUnitTest :app:assembleDebug :app:assembleRelease` 零 Kotlin 告警通过（29/29 JVM 单测全绿、`lintVitalRelease` / R8 / 资源收缩全绿，产出 `app-debug.apk` `23M` 与 `app-release-unsigned.apk` `3.4M`）
- 未完成：下一卡进入 **A1-05（「传输」中心与手机相册自动备份）**
- 坑：① Go 端 OneDrive 驱动名为 `"Onedrive"`（小写 `d`），WebDAV 键名为 `"address"` 且 `tls_insecure_skip_verify` 须恒为 `false`；② JVM 单测桩中 `android.net.Uri.parse` 返回 `null`，URL 安全校验辅助须使用纯 JDK `java.net.URI`；③ `ServerSocket` 单测桩读请求体须按原始字节而非 `CharArray` 计数，否则含中文 UTF-8 请求体（如 `label = "家里 NAS"`）会挂起超时

## A1-05 安卓纯原生传输中心与手机相册自动备份 ✅ 2026-12-25
- 已完成：零 Go 改动，复用既有 12 个回环接口（`xfer/tasks/{pause,resume,limit,delete}`、`clear-done`、`speed-tier`、`limits`、`network-policy`、`mobile/photo-backup` GET/PUT/run）；补全 `ApiModels.kt`（分片/限速/网络策略/相册配置 DTO）与 `RockPanApiClient.kt`（补齐 `PUT` 请求体与 310s 相册扫描超时客户端）；新增 `TransfersHelpers.kt`、`TransfersViewModel.kt`（自适应队列轮询、保存后自动调用 `PhotoBackupJobService.schedule/cancel` 同步系统 `JobScheduler`）与 `TransfersScreen.kt`（顶部分段「传输队列 / 相册备份」、实时速率与 `eco`/`normal`/`turbo` 档位、仅 Wi-Fi 暂停横幅、状态筛选、单任务暂停/恢复/限速/删除并可选删 `.part`、全局限速 Sheet、API 30+ `MANAGE_EXTERNAL_STORAGE` / 低版本 `READ_EXTERNAL_STORAGE` 权限引导、`DCIM/Camera` 等预设目录与自定义目录、电量/充电/周期策略及立即增量备份）；替换 `RockPanApp.kt` 中的 `TransfersStarterScreen`；版本维持 `v2.6.7` / `versionCode = 267`
- 验收：`go build ./... && go vet ./...` 退出码 `0`；`gradle -p android --no-daemon :app:testDebugUnitTest :app:assembleDebug :app:assembleRelease` 零 Kotlin 告警通过（34/34 JVM 单测全绿、`lintVitalRelease` / R8 / 资源收缩全绿，产出 `app-debug.apk` `23M` 与 `app-release-unsigned.apk` `3.5M`）
- 未完成：下一卡进入 **A1-06（「我的」基础中心：分享链接解析、星标离线缓存、主题/主密码保险箱/SAF/ROM 保活引导）**
- 坑：`PUT /api/mobile/photo-backup` 仅接受 `GET`/`PUT`（发 `POST` 返回 `405`），且 `POST /api/mobile/photo-backup/run` 后端超时为 5 分钟，客户端须派生 310s 超时防止首次大相册扫描被提前断开

## A1-06 安卓纯原生「我的」基础中心（分享解析、离线缓存、保险箱与保活） ✅ 2026-12-25
- 已完成：零 Go 改动，复用既有 12 个回环接口（`vault/master-password`、`share/{settings,parse,save,direct-link,temp-mounts}`、`offline-cache/{pin,sync,delete}`、`mobile/rom-guides`）；扩展 `ApiModels.kt`（`ShareNodeDto.modTime` 对齐 Go RFC3339 字符串、`SaveShareSettingsResponseDto`）与 `RockPanApiClient.kt`（50s 分享超时、310s 离线同步超时）；新增 `ProfileHelpers.kt`、`AndroidKeepAliveHelper.kt`（电池优化白名单与厂商自启动页安全跳转回落）、`ProfileViewModel.kt` 与 `ProfileScreen.kt`（总览状态卡、分享免转存解析/子目录浏览/转存/7 天临时挂载/ToS 风险确认提直链、512 MiB LRU 离线缓存同步与移除、主密码开启/修改/关闭/立即锁定 Sheet、7 大厂商 ROM 保活引导与实时权限检测、外观/动态取色/SAF/双桶缓存清理）；串联 `MainActivity.kt`（`onVaultStatusUpdated`）、`FilesScreen.kt`（非加密文件操作单新增「固定为离线缓存」）与 `RockPanApp.kt`（移除 `ProfileStarterScreen`）；版本维持 `v2.6.7` / `versionCode = 267`
- 验收：`go build ./... && go vet ./...` 退出码 `0`；`gradle -p android --no-daemon :app:testDebugUnitTest :app:assembleDebug :app:assembleRelease` 零新增 Kotlin 告警通过（38/38 JVM 单测全绿、`lintVitalRelease` / R8 / 资源收缩全绿，产出 `app-debug.apk` `23M` 与 `app-release-unsigned.apk` `3.5M`）
- 未完成：下一卡进入 Phase 1 收官 **A1-07（平板/折叠屏双栏自适应精修、预测返回手势、R8 规则校验、更新 `CHANGELOG.md` 升版 `v2.7.0` 发布正式 Release）**
- 坑：① Go `ShareNode.mod_time` 序列化为 RFC3339 字符串而非 Unix `Long`；② `POST /api/share/settings` 仅返回 `{"direct_link_opt_in":...}` 且开启直链强制校验 `confirm_tos_risk=true`；③ Kotlin 2.0 中 `viewModel(...).also { ... }` 会干扰类型参数推断，赋值给外部引用须拆成独立语句

## A1-07 平板双栏自适应精修、预测返回手势、R8 加固与 v2.7.0 正式发布 ✅ 2026-12-25
- 已完成：`TransfersScreen.kt` 宽屏改为队列+相册备份双栏（常驻轮询）；`ProfileScreen.kt` 宽屏改为 360dp 主列表+右侧详情双栏并隐藏无效返回键；`AddDriveScreen.kt` 宽屏详情表单居中限宽 `680.dp`；`RockPanApp.kt` 传入 `isWideLayout = isExpandedWidth` 并补根级 `BackHandler`；`AndroidManifest.xml` 开启 `enableOnBackInvokedCallback="true"` 并在 `LoginWebViewActivity.kt`（API 33+）注册/注销 `OnBackInvokedCallback`；`proguard-rules.pro` 增补属性与 4 大组件 `-keep` 规则；全端升版 `v2.7.0`（`versionCode = 270`），补写 `CHANGELOG.md` `## [v2.7.0]` 并重建本地 `ui/dist`
- 未完成：无（Phase 1 正式收官；远端 `ci-release.yml` 将自动构建签名 APK、创建 `v2.7.0` 标签并发布 Release；Phase 2 `A2-01`～`A2-04` 待按需规划）
- 坑：`LoginWebViewActivity` 继承原生 `android.app.Activity`，开启 `android:enableOnBackInvokedCallback="true"` 后 Android 13+ 不再回调 `onBackPressed()`，必须使用 `OnBackInvokedCallback` 并在 `onDestroy()` 注销（字段以 `Any?` 保存以免 API 26–32 类验证报错）

## v2.7.1 修复安卓真机启动迁移 009 触发 SQLite disk I/O error (6410) ✅ 2026-12-25
- 已完成：`core/store/db.go` 新增 `PRAGMA temp_store = MEMORY` 及 Android 私有可写 `PRAGMA temp_store_directory`（`setSQLiteTempStoreDir`）；`core/platform/android/bridge.go` 新增 `ensureProcessTempDir` 在 `store.Open` 前置 `TMPDIR`/`SQLITE_TMPDIR`；`RockPanNative.kt` 在首次加载 `librockpan.so` 前通过 `Os.setenv` 写入私有 `rockpan-tmp`；补齐 Go 回归单测 `TestOpenConfiguresMemoryTempStoreAndTempDirHelper` 与 `TestEnsureProcessTempDirSetsEnvWhenForced` 并全端升版 `v2.7.1`（`versionCode = 271`）
- 未完成：待远端 CI 构建并发布 `v2.7.1` 签名 APK 后由真机覆盖安装复验
- 坑：SQLite 扩展错误码 `6410` = `SQLITE_IOERR_GETTEMPPATH`；`modernc.org/libc` 在首次 `NewTLS()` 通过 `sync.Once` 冻结 `Xenviron = os.Environ()`，故必须在 `System.loadLibrary("rockpan")` 之前用 `Os.setenv` 预置 `TMPDIR` / `SQLITE_TMPDIR`；单测中不要在可写 Linux `/tmp` 上覆写全局 `TMPDIR` 指向结束后销毁的 `t.TempDir()`

## v2.7.2 修复安卓添加网盘网页失效与短信误导并新增 `.rpbak` 一键导入 ✅ 2026-12-26
- 已完成：`qr_sessions.go` 对 `android_webview_login` 未捕获正式凭据改为返回 `202` 保持 `waiting`；`drive_connect_handlers.go` 调整安卓默认方式（百度/移动/联通走 `android_webview_login`，天翼走 `native_qr`）并修正短信通道诚实文案；`LoginWebViewActivity.kt` 默认桌面 Chrome UA（可切换电脑/手机版）、接管弹窗、HTTP 自动升 HTTPS、拦截唤醒 Scheme、增补「我已登录」按钮及 `sessionStorage`/`cookie` 捕获；`AddDrive*` 修复 OneDrive `"cn"`、隐藏百度非 OAuth 配置卡、取消点选强弹 WebView、新增「一键存图并打开 App」与 `.rpbak` 一键导入；补齐 Go/Kotlin 单测并全端升版 `v2.7.2`（`versionCode = 272`）
- 未完成：待 CI 构建并发布 `v2.7.2` 签名 APK 后由真机实测各网盘登录与 `.rpbak` 导入
- 坑：① 夸克/UC 在默认 Android Mobile UA 下会 302 跳转下载推广页或 `http://` 链接；② `WebChromeClient.onCreateWindow` 的临时 `popupWebView` 须在 `mainHandler.post` 中销毁避免部分 WebView 回调内重入崩溃；③ 百度开放平台严格校验 `redirect_uri`，动态回环端口在安卓真机易报链接失效

## D-01 Windows 原生桌面壳基线 ✅ 2026-12-26
- 已完成：归档桌面端路线图 `docs/desktop-optimization-plan.md`；新增无依赖品牌图标/ICO/PE 清单包 `internal/brandicon/` 并接入 `tools/release/main.go`（`windres` 自动嵌入 `.syso`，`.gitignore` 忽略 `cmd/rockpan/*.syso`）；补齐单实例互斥锁与跨实例唤醒（`single_instance*.go`）、`PerMonitorV2` 高 DPI 与 `CreateIconIndirect` 图标回退/释放、深浅色标题栏同步（`shell_windows.go`）、任务栏非空标题与 `desktop_window_bounds_v1` 几何/最小尺寸/迷你窗恢复（`window_state.go`）、`--minimized` 与 `HKCU\...\Run` 开机自启及设置开关（`autostart*.go`、`App.vue`、`SettingsView.vue`）、动态托盘盘符菜单与 `WM_QUERYENDSESSION`/`WM_ENDSESSION`+信号优雅退出（`tray_windows.go`、`main.go`）、有界并发自动挂载（`automount.go`），并将 `./cmd/rockpan/... ./internal/brandicon/...` 纳入 Windows CI `-race` 校验
- 未完成：下一步执行 `D-02`（WinFsp 读写安全与性能），完成后升版 `v2.8.0` 发布正式 Release
- 坑：① `filepath.Clean` 在 Linux 下不识别 `\` 为路径分隔符，归一化 Windows 路径生成单实例互斥锁哈希须先将 `\` 替换为 `/` 再 `path.Clean`；② 桌面端保持非空 Win32 标题与 `document.title`（由 `WTNCA_NOCAPTION | WTNCA_NODRAWICON` 仅隐藏顶栏绘制），可同时兼顾干净顶栏与任务栏/Alt+Tab 识别；③ 本机无 MinGW/WebView2，`cmd/rockpan/*_windows.go` 必须经 GitHub Actions `windows-latest` `build-windows` 任务实编与 `-race` 验收

## D-02 WinFsp 读写安全、分块预读缓存与 v2.8.0 正式发布 ✅ 2026-12-26
- 已完成：优化 `core/vfs/staging.go`（移除冗余三重哈希，新增 `Abort()` / O(1) `DetachToFile()`）与 `core/vfs/cache.go`（2048 目录 / 100000 条目有界 LRU）；新增 `core/vfs/chunk_cache.go`（2 MiB 分块 / 64 MiB 上限 LRU + `singleflight` + 顺序预读 + 过期直链/提前 EOF 自动续期）并接入 `vfs.go`、`core/gw/davfs.go` 与双平台文件系统桥；修复 `core/platform/{windows,linux}` `O_RDWR` 误截断、`curSize > 0` 回写文件头失败、`Release()` 二次暂存拷贝，新增缓存 `Statfs` 配额、场景档缓存 TTL（`winfsp_options.go`）及注册表/ARM64 `detectWinFspFrom`；全端升版 `v2.8.0`（`versionCode = 280`）并补齐 `CHANGELOG.md`
- 未完成：待远端 CI 矩阵全绿并正式发布 GitHub Release `v2.8.0`；后续按需进入 P1（`D-03` / `D-04`）
- 坑：① `chunk_cache` 读取短返回响应（如测试桩仅返 4 KiB 或上游限长）时必须跳过 LRU 入库并在偏移未覆盖时回退精确偏移 Range，避免污染缓存或截断高偏移读取；② `O_RDWR` 无 `O_TRUNC` 打开未产生修改时必须保持 `dirty=false`，`Release()` 仅关闭句柄不得触发上传；③ `cgofuse` 的 `O_ACCMODE` 仅用于提取读/写/读写模式，`O_TRUNC` 与 `O_CREAT` 需独立判位

## P-01 / P-02 全网盘视频播放升级与 v2.9.0 正式发布 ✅ 2026-12-26
- 已完成：`core/driver/types.go` 新增 `VideoStreamVariant`/`VideoStreamProvider`/`VideoStreamSupportReporter` 与共享 `NewRedirectHeaderPreservingClient`；`core/driver/baidu/web_driver.go` 支持 `https` 优先多镜像回退、`Accept-Encoding: identity`、跨域名保留 `User-Agent`/`Cookie`（限 `.baidu.com`/`.baidupcs.com`）与 `/api/streaming` HLS；`core/driver/manager.go` 为 `managedDriver` 接入重定向头保留、百度 OAuth `xpan/file?method=streaming` 及通用 `ParseVideoPreviewVariants`（阿里云盘/移动云盘）；`core/vfs/vfs.go` 新增加密路径隔离的 `ResolveVideoStreams`/`SupportsCloudVideoStreams`；`core/gw/` 新增 `hls_proxy.go`（HMAC M3U8 改写、嵌套播放列表递归代理、4096 令牌表/90s 列表缓存）、`ffmpeg_remux.go`（自动探测 PATH/WinGet/自定义路径、copy/h264 会话池与严格分片名校验），并在 `server.go` 接入回环 CORS 与有界 `CachedFileReader` 复用池；`core/api/` 扩展 `external/settings`（`ffmpeg_path`/`detected_ffmpeg`）与向后兼容的 `stream-url` 清晰度契约；桌面端引入 `artplayer`/`hls.js`/`mpegts.js`，新增懒加载 `ArtVideoPlayer.vue` 与 `SettingsExternalPanel.vue` FFmpeg 设置项；安卓端升版 `versionCode = 290` / `2.9.0`，对齐 `compileSdk = 34` 采用 `Media3 1.3.1` + `media3-exoplayer-hls:1.3.1` + `org.jellyfin.media3:media3-ffmpeg-decoder:1.3.1+2`（启用 `coreLibraryDesugaring` 及 `desugar_jdk_libs:2.0.4`），同步 `proguard-rules.pro` `androidx.media3.decoder.ffmpeg.**` 保留规则、后台音频服务 FFmpeg 软解、12s 看门狗自动回退、清晰度与多音轨/内封字幕菜单；同步 `APP_RELEASE_VERSION`、`a11y-check.mjs`、`CHANGELOG.md`
- 未完成：待本轮全量单测/构建、推送 `origin main` 后确认远端 CI 6/6 全绿与 `v2.9.0` Release 发布
- 坑：① `artplayer@5.4.0` TypeScript 声明要求 `container` 为 `HTMLDivElement` 且 `customType` 回调参数为 `HTMLMediaElement`；② 后端 API 路由为 `/api/external/settings`（`GET`/`POST`）；③ `org.jellyfin.media3:media3-ffmpeg-decoder` 无 `1.4.x` 版本，且 `1.5.0+1` 要求 `minCompileSdk=35`，故对齐 `android-34` 选用 `1.3.1+2`（其类位于 `androidx.media3.decoder.ffmpeg.*` 且要求开启 `coreLibraryDesugaring`）

## TV-01 安卓 TV 独立客户端（客厅网盘影院）与 v2.10.0 发布 ✅ 2026-12-26
- 已完成：归档设计方案 `docs/android-tv-design.md`；Go 后端新增 `GET /api/media/progress/recent`（按时间倒序、过滤加密作用域与已移除网盘）及 `GET /api/tools/qr-png`（复用 `skip2/go-qrcode` 生成二维码 PNG，上限 512B）并补齐单测；Android 工程重构为 `:core` / `:app` / `:tv` 三模块（9 个共享 Kotlin 文件迁入 `:core` 保持包名不变，`jniLibs` 由 `:core` 单一声明避免重复打包 `librockpan.so`），`:core` 新增 `getRecentMediaProgress` / `fetchQrPngBytes` / `deleteAccount`；新建独立 `:tv` 应用（`io.rockpan.tv`，仅保留 `INTERNET`/`ACCESS_NETWORK_STATE`，Leanback 横幅与 `androidx.tv:tv-material:1.0.0` 深色左侧导航栏），实现首页（继续观看/常看目录/我的网盘）、视频过滤目录（隐藏全部加密目录与整盘加密盘，支持长按/按钮固定常看目录）、5 盘大屏原生扫码 + 临时 RFC1918 私网 `TvLanImportServer`（一次性 24B 令牌、5 分钟超时、内存擦除、严禁 `0.0.0.0`）、视频搜索、设置与完整 D-pad 遥控器播放器（大号描边字幕、15s/30s/60s 加速快进退、下键面板、自动回退、5s 连播、双击返回防误触、外部播放器）；补齐 `TvHelpersTest` 与 `TvLanImportServerTest`；同步 `v2.10.0` / `versionCode = 2100`、`tools/release`、`ci-release.yml` 与 `CHANGELOG.md`
- 未完成：待本轮全量校验、推送 `origin main` 后确认远端 CI 全绿与 `v2.10.0` Release 同步产出手机与 TV 签名 APK；后续按需进入 `TV-02`（搜索历史、可选数字 PIN 锁、字幕样式自定义与真机调优）
- 坑：① `:core` 与 `:app` 不能同时声明 `jniLibs.srcDirs("src/main/jniLibs")`，否则重复打包 `librockpan.so`；② `SearchResponseDto` 字段为 `hits` 而非 `results`，`ThumbnailCacheManager` 清理方法为 `clearAllCaches()`；③ `TvLanImportServer` 仅绑定具体私网 IPv4（或测试时 `127.0.0.1`），避开通配监听安全红线

## TV-02 安卓 TV 客厅细节打磨（海报墙/时长/常看排序/开机自动定位）与 v2.11.0 发布 ✅ 2026-12-27
- 已完成：Go 后端新增 `media.meta.v1` 持久化与 `GET /api/media/meta`（保留完播时长、`completed` 状态与非加密 `poster_path`，`handleSaveMediaProgress` 扩展可选 `poster_path` 并过滤加密作用域）、`PUT /api/quick-access/favorites/order`（支持重排可见项且完整保留隐藏加密/文件收藏）并补齐单测；Android `:core` 同步 DTO/客户端方法并修复 `saveMediaPrefs` 错用 `POST` 导致 HTTP 405 的 bug（单测锁定 `PUT`）；`:tv` 新增 `TvPrefsStore` 与 `naturalCompare`/`parseTvVideoTitle`/`findTvPosterForVideo`/`formatTvRemainingText`/排序与开机自动定位纯函数，升级首页「继续观看」16:9 海报卡片（完整选集拉取与长按菜单）及「常看目录」排序管理面板、网盘页海报网格/列表双视图与自动滚动高亮、播放器选集时长/已看百分比及自动连播开关、设置页「客厅体验偏好」与动态版本号；全端同步 `v2.11.0` / `versionCode = 2110` 与 `CHANGELOG.md`
- 未完成：待本轮本地校验、推送 `origin main` 后确认远端 CI 6/6 全绿与 `v2.11.0` Release 产物上线
- 坑：① `core/api/p5_router.go` 对 `/api/media/prefs` 仅接受 `GET`/`PUT`，历史 `:core` `saveMediaPrefs` 误调 `postJson` 导致电视与手机端倍速/连播偏好保存均会 405；② `PUT /api/quick-access/favorites/order` 必须按原顺序保留未在请求中出现的隐藏加密/文件收藏，避免客厅端重排误删手机/桌面端收藏

## TV-03 安卓 TV 分架构拆分打包（arm64-v8a / armeabi-v7a）与 v2.12.0 发布 ✅ 2026-12-27
- 已完成：`android/tv/build.gradle.kts` 移除 `ndk.abiFilters` 并启用 `splits.abi`（`arm64-v8a` / `armeabi-v7a`，`isUniversalApk = false`，保留默认 `useLegacyPackaging = false` 与统一 `versionCode = 2120`）；`.github/workflows/ci-release.yml` 独立对齐签名两个 TV APK、经 `unzip -l` 严格校验原生库零跨架构泄漏、按匹配 ABI `librockpan.so` 生成 AGPL-3.0 合规 `.zip` 并上传 4 份 TV 产物（`:app` 保持通用包不变）；`tools/release/main.go` `buildReadmeTxt` 区分 64 位/32 位 TV 选包指引并补单测；全端同步 `v2.12.0` / `versionCode = 2120`、`CHANGELOG.md`
- 未完成：待本轮本地校验、推送 `origin main` 后确认远端 CI 6/6 全绿与 `v2.12.0` 10 项 Release 产物上线
- 坑：AGP 8.x 禁止 `ndk.abiFilters` 与 `splits.abi.isEnable = true` 共存，必须移除 `defaultConfig.ndk`；两侧 TV 分包沿用统一 `versionCode = 2120`，避免多版本码与未来补丁版（`2121`）发生冲突

## D-03/D-04 Windows 桌面深度集成、多盘快捷栏、布局密度与 v2.13.0 发布 ✅ 2026-12-27
- 已完成：Go 后端新增 `POST /api/drives/mount-batch`（盘符防重顺序分配 + 有界并发 4 / 25s 超时批量挂载与卸载）；桌面壳落地 WebView2 数据目录隔离与防后台降频（`webview_env.go`）、免管理员 `HKCU\Software\Classes` 资源管理器右键「使用 RockPan 上传」与 `--upload` 单实例 `ipc_inbox` 传递（`shell_integration*.go`、`upload_ipc.go`、`single_instance*.go`）、主窗口始终置顶与动态托盘升级（传输队列/批量挂断/数据目录/实时速率提示）；前端补齐状态栏盘符快捷弹层与置顶开关、网盘总览批量挂断、紧凑/舒适布局密度、`Ctrl+1~5`/`Ctrl+B`/`Alt+M`/`Alt+T` 快捷键、升级版命令面板及资源管理器上传目标选择弹层；全端升版 `v2.13.0`（`versionCode = 2130`）并更新 `CHANGELOG.md` 与 `docs/desktop-optimization-plan.md`
- 未完成：远端 CI `#50` 已 6/6 全绿并发布 GitHub Release `v2.13.0`（10 项资产）
- 坑：① 跨实例右键上传不能只传命令行给新进程，须在 `acquireSingleInstance` 前落盘 `<dataDir>/ipc_inbox/upload-*.json`（`0o700`/`0o600`、10m TTL、去重）再发 `wmAppUpload` 唤醒主实例消费；② `cmd/rockpan/*_windows.go` 须经 GitHub Actions `windows-latest` `Build Windows Desktop` 实编与 `-race` 验收

## D-05 传输自适应并发、观影带宽让渡、缓存与播放器调优及 v2.14.0 发布 ✅ 2026-12-27
- 已完成：`core/xfer` 新增按挂载点 AIMD 自适应并发控制器（`adaptive.go`）与观影带宽让渡令牌桶（`throttle.go`），在限流/慢连接时乘性减半退避、冷却期优先调度健康盘、连成 3 块加性恢复；`core/vfs/chunk_cache.go` 新增线程安全热调 `Reconfigure`（16～512 MiB / 预读 0～8 块）与 `Clear`；`core/gw` 新增音视频流 15 秒活跃心跳、HLS 有界 LRU 分片缓存（默认 32 MiB）与 `N+1` 分片异步预取（完整保留 `Range` 透传）；`core/api/perf_handlers.go` 暴露 `GET/POST /api/perf/tuning` 与 `POST /api/perf/cache/clear`（`perf.tuning.v1` 持久化并在 `NewServer` 启动恢复）；前端补齐传输策略栏 AIMD 水位与让渡控制、设置页「缓存与媒体播放加速」三档预设与实时命中率/清理、状态栏「观影让渡」徽标、命令面板清理动作及 `ArtVideoPlayer` 缓冲预设与 1 次自动恢复；全端升版 `v2.14.0`（`versionCode = 2140`）
- 未完成：远端 CI `#51` 已 6/6 全绿并发布 GitHub Release `v2.14.0`（10 项资产）
- 坑：① `ChunkReadCache.put` 原先在锁外读取 `c.cfg.MaxBytes`，支持 `Reconfigure` 热调后必须移入 `c.mu` 内并改用 `atomic.Int32` 存 `prefetchAhead` 保证 `-race` 安全；② `gw.Server.MarkMediaStreamActive` 仅在 `video/*`、`audio/*` 与 HLS `GET` 触发，避免普通 WebDAV 文档/测试读写误启观影让渡

## v2.14.1 修复桌面端双击视频无法播放（Artplayer 参数崩溃与回退死锁） ✅ 2026-12-27
- 已完成：重构 `ui/src/components/ArtVideoPlayer.vue` 移除 `subtitle: undefined` / `theme: undefined` 显式属性（根治 Artplayer 5.4.0 `mergeDeep` + `validator` 在无字幕视频下抛 `[Type Error]` 导致画面空白）、拆分 `playerSeq` 与 `sourceSeq` 修复切换清晰度/回退后 `<video>` 事件监听死锁、切源前安全清空旧 `src` 并屏蔽瞬态错误、开启双击自动播放与 HEVC 黑屏（`videoWidth === 0`）1.5s 自动回退及原生 `<video>` 兜底容器；`core/vfs/chunk_cache.go` 新增 `EnsureSize` 并在 `core/gw/server.go` 零字节元数据代理流时主动补齐文件长度；`ui/scripts/a11y-check.mjs` 新增桌面端双击视频回归断言（校验 `.rp-art-stage video` 挂载且零 `pageerror`）；全端升版 `v2.14.1`（`versionCode = 2141`）
- 未完成：远端 CI `#52` 已 6/6 全绿并发布 GitHub Release `v2.14.1`（10 项资产）
- 坑：Artplayer 5.4.0 的 `mergeDeep` 会保留值为 `undefined` 的自有键覆盖默认值，严禁传入 `{ subtitle: cond ? obj : undefined }`；必须先判断再按需挂载可选属性

## v2.14.2 修复百度网盘配额探测连接重置阻断目录读取与报错重复 ✅ 2026-12-29
- 已完成：`core/driver/transport.go` 为直连及 HTTP/HTTPS 代理配置 `TCP KeepAlive=30s`、`MaxIdleConnsPerHost=16`、`IdleConnTimeout=30s`，并为只读幂等请求（`GET`/`HEAD`/`OPTIONS`）新增连接重置/EOF 自动新建连接重试（`clone.Close=true`，最多 2 次指数退避，非幂等/取消绝不重试）；`core/driver/baidu/web_driver.go` 在 `Init` 中放行启动期 `/api/quota` 的瞬态网络/限流错误（仍严格返回 `ErrNeedRelogin`）并补充中文连接中断提示；`core/errs/errs.go` 在 `Message` 包含或等于 `Cause` 时去重；补齐三处单测并全端升版 `v2.14.2`（`versionCode = 2142`）
- 未完成：远端 CI `#53` 已 6/6 全绿并发布 GitHub Release `v2.14.2`（10 项资产）
- 坑：Windows 上 VPN/TUN 或 CDN 边缘丢包常报 `wsarecv: An existing connection was forcibly closed by the remote host`，不匹配 POSIX `syscall.ECONNRESET` 常量，必须辅以小写错误文本匹配并强制 `clone.Close = true` 换新连接
