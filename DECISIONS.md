# DECISIONS — 决策台账

> 记录**已经拍板、不再讨论**的决定，防止 agent 每轮重新论证一遍。
> 只追加，不删除；推翻旧决定时新增一条并标注 `supersedes: D-00X`。

---

## 已锁定决策

### D-001 驱动层来源：fork OpenList，不重写
- 日期：2026-12-05
- 决定：直接复用 OpenListTeam/OpenList 的驱动实现，锁最新稳定 tag（2026-12-06 已锁定 `v4.2.10`，commit `7c26f1012c2951441233dce4ef309753fc76165d`）。
- 理由：81 个驱动自研不现实，且上游持续维护接口变更。
- 影响：全仓 AGPL-3.0；需履行源码开放义务。
- 备选与否决原因：自研驱动层（v0.1 方案）→ 工期翻倍，已废弃。

### D-002 阿里云盘：Cookie 占位，不阻塞主线
- 日期：2026-12-05
- 决定：官方开放平台资质尚未取得，先用 Cookie 方式接入，UI 上标注"实验性"。
- 理由：不能因为一个盘拖住其他八个。
- 待办：资质申请入口尚未核实（阿里云 PDS ≠ 阿里云盘个人云开放平台，勿混淆）。

### D-003 同步策略：V1 单向备份，V2 再谈双向
- 日期：2026-12-05
- 决定：V1 只做"本地 → 网盘"单向备份；双向同步不进 V1；Obsidian 场景交给 Remotely Save，不自研同步引擎。
- 理由：双向同步的冲突解决是无底洞，且 Obsidian 已有成熟方案。
- 影响：`core/xfer` 不实现冲突检测与合并。

### D-004 三端全做，Linux 出桌面版
- 日期：2026-12-05
- 决定：Windows / Linux（无头 + 桌面）/ Android 三条线都做。
- 理由：Linux 的 FUSE 能绕开 WebDAV 4GB 死限，是三端里体验最好的，值得做。
- 影响：cgo 使交叉编译失效，必须用 CI matrix 分平台构建。

### D-005 分发范围：私有分发，不买签名证书
- 日期：2026-12-05
- 决定：只发给自己和几个熟人，不做公开商店上架，不购买代码签名证书。
- 但：AGPL-3.0 的义务不因此减少——每个收到二进制的人都必须能拿到对应源码。
- 影响：发布包必须包含 `SOURCE.txt`（指向源码仓库或归档）。

### D-006 UI 规范：只借视觉与交互，不借素材
- 日期：2026-12-05
- 决定：遵循 Apple HIG 的布局范式、间距、动效曲线；但**不使用** SF Pro 字体与 SF Symbols 图标（授权不允许打包分发）。
- 替代：Inter（拉丁）+ Noto Sans SC（中文子集化）+ Lucide（图标，stroke-width 1.5）。
- 影响：Windows 上不画交通灯（用系统原生按钮）；Android 上不画 iOS 返回手势条。

### D-007 WebDAV 默认端口 8730
- 日期：2026-12-05
- 决定：WebDAV 监听 `127.0.0.1:8730`，核心内部 API 监听 `127.0.0.1:8731`，均可在配置中修改。
- 理由：避开 OpenList 默认的 5244，防止本机同时跑两个实例时冲突。
- 影响：`net use` 映射与 Obsidian 配置都以 8730 为准。

### D-008 里程碑改为纵向切片；Linux 桌面版推迟到 V1.x
- 日期：2026-12-06
- supersedes: D-004（部分：Linux 桌面版的时间点）
- 决定：先做切片 1（Windows + 139/百度/夸克 + 挂载 + 极简 UI，约 4–5 周），自己真实使用 2 周后再横向扩展。设计系统只先做 tokens + 3–4 个基础组件，其余组件放到切片 2。Linux 先做无头版 + `rockpan mount`（FUSE，CLI），桌面 GUI（WebKitGTK/托盘/deb）推迟到 V1.x。
- 理由：最大风险（驱动剥离、Windows 挂载、直链 Header）应最先验证；原 22 周排期实际加总 23 周且无缓冲。FUSE 不依赖 GUI，无头 + CLI 已拿到 Linux 端大部分价值。
- 影响：`docs/开发执行规划.md` 的 §5–§7、§11 需按切片重排（待开卡）。

### D-009 Windows 挂载引入 WinFsp 作为候选；修正许可铁律
- 日期：2026-12-06
- 决定：Windows 挂载在 WebClient(WebDAV) 与 WinFsp 之间二选一，由“探针 2”实测（Office 保存、>4GB 文件、1 万文件目录、视频拖动）后定稿。WebDAV 服务端无论如何都要实现 LOCK（DAV class 2）。
- 许可：铁律第 8 条由“禁止 GPL”改为“禁止与 AGPL-3.0 不兼容的许可（如 GPLv2-only、许可不明、专有）”。GPLv3 / LGPLv3 与 AGPLv3 兼容，可用。
- 待核实：WinFsp 当前许可条款（GPLv3 + FLOSS 例外）与 cgofuse 许可，在探针 2 报告中写明。

### D-010 OpenList 在线 Token 接口：默认禁用，传输层硬拦截
- 日期：2026-12-06（经 M0-03 源码核实后锁定）
- 状态：locked
- 决定：
  1. 全局默认**禁用**一切第三方托管的 token 刷新服务：适配层强制设 `use_online_api = false`、`api_url_address = ""`。
  2. 能自建应用的盘一律自建：`GoogleDrive` 使用用户自建 Google Cloud OAuth 客户端；`BaiduNetdisk` 优先使用自建百度开放平台应用（仅在用户显式弹窗确认风险后允许按账号 opt-in）。同时 `BaiduNetdisk` 强制锁死 `DownloadAPI = "official"`（严守不做破解红线）。
  3. 阿里云盘（`AliyundriveOpen`，切片 2 接入）无资质期间允许**按账号 opt-in**，首次启用弹确认页写明 `refresh_token` 将发往 `api.oplist.org`，UI 标“实验性”。
  4. **默认禁用** `QuarkTV` / `UCTV`（M0-03 查明其硬编码走无 TLS 明文 `http://api.extscreen.com` 传输 `refresh_token` 且不支持上传），默认隐藏无本地刷新实现的 `QuarkOpen`；后续接入夸克/UC 统一走 `drivers/quark_uc`。
  5. 在 `rockpanfacade` 底层 `http.RoundTripper` 挂载出站域名守卫：未显式 opt-in 的账号一旦向 `api.oplist.org` / `api.extscreen.com` 发起请求，直接在传输层阻断。
- 理由：M0-03 已查明全部 6 个涉及第三方令牌服务的驱动及明文 HTTP 风险；传输层拦截比单纯靠配置字段更防回归。
- 影响：D-002 修正为“opt-in 在线 API 优先，Cookie 兜底”；`rockpanfacade.InitRuntime` 必须接管 `logrus` 输出并经 `vault.Redact()` 脱敏（拦截 `aliyundrive_open` 与 `quark_open` 的明文 token 日志）。

### D-011 上游同步：维护 OpenList fork 分支，驱动代码不改
- 日期：2026-12-06
- supersedes: AGENTS.md 铁律 1 原“复制到 core/driver 再改 + patches”模式
- 决定：在 GitHub 维护 OpenList 的 fork（`rockpan` 分支），同步上游 = 对锁定 tag 做 `git merge`。fork 内只允许三类**增量**改动：
  1. **hook**：在驱动持久化凭据（如 `op.MustSaveDriverStorage`）、读取 setting 等处加可注入的钩子，默认行为与上游一致；
  2. **facade 包**：新增非 internal 的导出包，用类型别名（`type Driver = driver.Driver`）暴露 RockPan 需要的类型与注册表；
  3. 删除/裁剪**不做**——Go 只编译被 import 的包，`server/`、前端不 import 即不进二进制，保留它们可避免每次 merge 的 modify/delete 冲突。
- RockPan 主仓通过 `go.mod` 依赖 fork（本地开发用 `replace` 指向 `third_party/openlist`）。
- 理由：Go 禁止跨模块 import `internal/` 包，复制驱动文件到主仓必须改写 import，导致上游修复无法直接打回。fork + facade 让驱动代码保持原样，cherry-pick / merge 几乎无冲突。
- 可见性：已确认采用公开 fork `https://github.com/lcq3327/OpenList`（`rockpan` 分支基于 `v4.2.10` 创建），满足 AGPL-3.0 源码可得义务且同步上游最简。
- 风险：M0-03 已验证可行，仅需 2 处 hook（`internal/op/storage.go` 与 `internal/op/setting.go`）+ 1 个 `rockpanfacade` 导出包。

### D-012 切片 1 目标网盘调整为五盘，并内置账号级独立代理
- 日期：2026-12-06
- supersedes: D-008（仅替换切片 1 的网盘列表，纵向切片节奏与推迟 Linux 桌面版不变）
- 决定：
  1. 切片 1 优先贯通 **5 个网盘**：**百度网盘（`BaiduNetdisk`）、谷歌云盘（`GoogleDrive`）、天翼云盘（`189CloudPC` 主 + `189Cloud` 备）、联通云盘（`WoPan`）、移动云盘（`139Yun`）**。夸克、UC、阿里云盘、迅雷放到切片 2。
  2. 切片 1 必须在 `rockpanfacade` / `core/driver` 传输层支持**账号级独立代理（HTTP / SOCKS5）**：`GoogleDrive`（含其内部无 `ctx` 的 `refreshToken` 请求）按账号配置的代理出站，而国内四盘保持直连，严禁全局代理互相拖累。
- 理由：这五盘均无需手工抓浏览器 Cookie，且一次性覆盖“直链 302（139/联通）、特定 UA 中继（百度）、Bearer 头纯中继+跨境代理（Google）、设备指纹+双驱动降级（天翼）”四种核心技术形态，验证价值最高。
- 影响：切片 1 任务卡按 `S1-01`～`S1-12` 编排（见 `docs/slice-1-plan.md`）。

### D-013 错误模型双层映射与流式空闲超时
- 日期：2026-12-06
- 决定：
  1. **错误双层结构**：`AGENTS.md` §4 的四类错误（`ErrTokenExpired`、`ErrRateLimited`、`ErrNotSupported`、`ErrNeedRelogin`）作为面向用户与账号状态机的顶层归宿；同时 `core/errs` 提供面向 WebDAV / WinFsp / FUSE 的精确协议态错误码（`ErrNotFound`、`ErrAlreadyExists`、`ErrConflict`、`ErrQuotaExceeded`、`ErrNetwork`、`ErrCircuitOpen`、`ErrCanceled`）。**熔断器只统计 `ErrNetwork`、`ErrRateLimited` 与驱动 panic**，`ErrNotFound`（404）等正常文件系统探针结果绝不计入失败次数。
  2. **超时分层**：元数据接口（`List`/`Get`/`Link`/`Mkdir`/`Move`/`Rename`/`Remove`）使用显式总超时（30s，列表 60s）；数据流传输（中继下载、分片上传）使用 **Idle Timeout（默认 30s 无字节进展才中断）**，防止大文件传输被固定总超时误杀。
  3. **本机服务鉴权**：`127.0.0.1:8730`（WebDAV）与本机 UI 桥接接口均必须启用启动时随机生成的凭据/Token 鉴权并校验 `Host`/`Origin`，防本机进程越权与浏览器 DNS rebinding / CSRF。
- 理由：解决评审报告 §1.5～§1.7 指出的正常 404 误触发熔断、大文件 30s 断流及本机回环裸奔三项阻塞问题。
- 影响：`core/errs`、`core/guard`、`core/gw` 按本条实现。

### D-014 Windows 挂载定稿：切片 1 默认内置 DAV Class 2 (LOCK) + net use，预留 WinFsp 可插拔后端
- 日期：2026-12-06（经 S1-03 探针实测定稿）
- supersedes: D-009（终结二选一悬念）
- 决定：
  1. 切片 1 默认采用 **内置鉴权 DAV Class 2（含 `LOCK`/`UNLOCK`、`ETag`、惰性流打开）+ Windows `net use`** 映射本地盘符，保证零外部驱动安装、单文件 `RockPan.exe` 开箱即用（实测宿主机未装 WinFsp，但 WebClient 四项注册表已全部就绪；两段式 Office 保存 `1.62ms`、1 万文件 `PROPFIND` `118.6ms`、视频拖动 `0.30ms`）。
  2. 为规避 `golang.org/x/net/webdav` 在 `PROPFIND Depth:1` 时的 N+1 嗅探陷阱，`core/gw` 的 `FileInfo` 必须实现 `ETager` 与 `ContentTyper`，且只读 `OpenFile` 延迟到首次 `Read` 才调用底层网盘 `ResolveLink`。
  3. 针对 Windows `WebClient` 4GB 协议死限，网关额外提供带 HMAC 临时签名的本机直连流 URL（供 PotPlayer/VLC 直接播放 >4GB 视频），并在 `core/platform/windows` 保持挂载后端接口化，供切片 2 接入可选 WinFsp（GPLv3+FLOSS Exception / `cgofuse` MIT，已核实与 AGPL-3.0 完全兼容）。

### D-015 五盘主推扫码/内嵌一键登录，手动填 Token 降为备选折叠项
- 日期：2026-12-06
- 决定：
  1. 借鉴 `GeZi-downloader`（鸽子下载）的低门槛登录交互：所有网盘主入口统一为**扫码登录 / 内嵌窗口一键授权**，并在登录成功后默认自动分配空闲盘符完成挂载，消除手工 F12 抓包与二次表单配置；手动输入 Token / 密钥折叠在面板底部作为备选方案。
  2. 各盘扫码通道：
     - **天翼云盘（`189CloudPC`）**：页内直接渲染客户端协议二维码并轮询换取持久会话与设备指纹；
     - **移动云盘（`139Yun`）与联通云盘（`WoPan`）**：弹出独立 WebView2 内嵌扫码小窗加载官方登录页（`yun.139.com` / `pan.wo.cn`），扫码成功后自动捕获会话令牌入库并自动关窗；
     - **百度网盘（`BaiduNetdisk`）与谷歌云盘（`GoogleDrive`）**：在保持全局默认禁用第三方在线 API（D-010）的前提下，允许用户在向导中显式勾选知情同意后按账号启用 OpenList 官方公共授权通道（`api.oplist.org`）完成免开发者账号扫码/网页授权并自动捕获 `refresh_token`（百度仍强制锁死 `DownloadAPI = "official"`）；同时对自建应用支持百度原生 `device/code` 页内二维码与本机回环 OAuth。
- 理由：手工抓 Token 与注册开放平台应用对日常自用门槛过高；内嵌官方扫码页与页内原生二维码兼顾了零手工粘贴体验、官方风控兼容性与本机 `vault` 加密闭环。

### D-016 切片 4（V1.1）下载与交互增强边界：本机 HMAC 流桥接、二维码解码选型与 HIG 容器约束
- 日期：2026-12-07
- 决定：
  1. **应用内文件浏览与移动端导航上限**：新增只读 VFS 目录浏览与本地安全路径选择（消灭传输/备份手敲路径），但严格遵守 `.agents/rules/ui-tokens.md` 的 **Android `RpTabBar` ≤ 5 项硬约束**——通过可复用浏览 Sheet（`RpFileBrowserSheet`）及挂载/传输页内下钻入口承载，不在移动端底部栏增加第 6 个 Tab。
  2. **分享二维码截图解码选型**：采用纯 Go、零 cgo 的 `github.com/makiuchi-d/gozxing`（已核实为 **MIT OR Apache-2.0** 双许可证，与 AGPL-3.0 完全兼容且不破坏三端交叉编译）；在 `S4-02` 实际修改 `go.mod` 前须按 `GEMINI.md` 经用户确认并同步写入 `THIRD-PARTY-NOTICES.md`。
  3. **外部下载器与播放器联动走本机网关 HMAC 流**：针对夸克/UC/百度/阿里原始直链绑定动态 `Cookie`/`Referer`/`User-Agent` 导致外部下载器易报 `403` 的痛点，一键推送 Aria2/Motrix JSON-RPC 与唤起本地播放器（PotPlayer/VLC/MPV/Android `ACTION_VIEW`）默认投递 `core/gw` 签发的 `127.0.0.1` 6 小时 HMAC 免密流 URL（`SignStreamURL`），由 RockPan 内核统一代持鉴权头、限流退避与令牌自动续期。
  4. **HIG 材质与交互红线**：顶栏「灵动状态胶囊」必须挂载于顶部导航栏容器内（遵守 `backdrop-filter` 仅限 Sidebar/导航栏/Sheet/右键菜单四处的规则）；传输行严格保持单行 ≤ 3 类信息锚点，详细分片与速率信息收归宽屏右侧 `RpInspector`（Android 端为底部 `RpSheet`）；桌面端禁用滚轮/按键拟物音效（§20.6）；严守 D-010 不做任何非官方限速破解、不做全网资源搜索聚合、不注入系统抓包根证书。
- 理由：在吸收 `GeZi-downloader` 与 RE 系下载工具高频交互优点的同时，守住 RockPan 零信任安全边界、三端编译一致性与 Apple HIG 视觉克制性。
- 影响：切片 4 任务卡按 `S4-01`～`S4-05` 正交拆解（见 `docs/slice-4-plan.md`），全部 5 张卡保持零破坏性数据库 schema 变更。

### D-017 切片 5（V1.2）真链路闭环边界：局域网共享隔离、保险箱锁定态启动与分片/写维护护栏
- 日期：2026-12-08
- 决定：
  1. **局域网 WebDAV 动态启停与配对挂入 VFS**：
     - 桌面端默认仍严格仅监听 `127.0.0.1:8730`（守住 D-013）；仅当用户在设置页显式开启「可信局域网 WebDAV 共享」时，才允许动态按选定的私网 IP（RFC1918 或 Tailscale `100.64.0.0/10`，严禁裸绑 `0.0.0.0`）启动独立局域网网关监听或热切换监听地址，并要求 ≥12 位强 BasicAuth 凭据，同时在局域网 WebDAV 根目录自动注入只读虚拟文件 `SOURCE-CODE.txt`（满足 AGPL-3.0 §13 与设计方案 §2.2）。
     - 客户端/Android 导入 `rockpan://pair` 配对节点后，复用上游已有 `third_party/openlist/drivers/webdav` 经新建 `core/driver/webdav` 适配器（锁死 `TlsInsecureSkipVerify = false`、校验可信私网或 HTTPS）以只读优先/可配方式自动挂载至本机 `VFS`（`/peer-<id>`），使其直接出现在 Android SAF `DocumentsProvider` 与应用内文件浏览器中，零新增第三方依赖。
  2. **Vault 主密码锁定态启动生命周期**：
     - 当 SQLite `vault_meta.has_master_pwd = 1` 且环境变量 `ROCKPAN_MASTER_PASSWORD` 为空时，桌面端 `cmd/rockpan` 不再启动即报错退出，而是以**锁定态（Locked Mode）**拉起本机回环 `apiSrv` 与 WebView2 窗口（延迟激活 `AutoMount`、临时分享挂载与后台探针），前端展示全屏 Apple HIG 主密码解锁遮罩；经 `POST /api/vault/unlock` 验证解封 DEK 后再触发自动挂载并立即 `vault.WipeBytes` 清零明文口令。
     - 设置/修改/关闭主密码调用已有 `Vault.ChangeMasterPassword`（O(1) 重封装 DEK，不重加密账号凭据），严禁将主密码写入日志、诊断包或任何配置文件。
  3. **后台健康探针频率与告警门槛**：
     - 激活已有 `probe_log` 表，后台巡检协程仅对已解锁且状态非 `disabled` 的账号按温和周期（默认启动延迟 2 分钟首次轻检，之后每 6 小时或每日一次，单账号间隔错峰）调用带 30s `ctx` 的 `List("/")` 轻量探活；连续失败达到阈值（默认 3 次）时写 `status=degraded/need_relogin` 并通过顶栏状态胶囊/横幅给出“三条人话”引导与一键重试/重登入口，绝不因高频轮询触发网盘风控。
  4. **单大文件多线程分片下载与云端轻维护写护栏**：
     - 激活已有 `xfer_chunk` 表，仅在非 `sequential_play`（边下边播保持首尾顺序流）且目标文件 ≥ 16 MiB、服务端确认支持 `206 Partial Content` 时启用多线程分片共写同一 `.part` 文件 `WriteAt` 偏移，并提供省流（×0.5）/标准（×1.0）/超载（×3.0，仅限单任务且 UI 显式风险提示）三档倍率。
     - 云端文件浏览器（`RpFileBrowserSheet`）升级轻维护能力（新建目录、改名、同盘移动、跨盘流式复制），**云端删除/批量删除默认关闭**（需在设置页显式开启且执行前必须输入目标名称二次确认，遵守设计方案 §23.5 防误删红线），不引入新数据库表（审计记录写入 `RecordAuditEvent` 脱敏诊断环）。
- 理由：打通设置页跨端扫码配对的真链路断点、激活仓库中已就绪但未接入 UI 的主密码双因子与探针表，并在严守 AGPL-3.0 §13 与防误删红线的前提下补全大文件多线程分片与轻维护闭环。
- 影响：切片 5 任务卡按 `S5-01`～`S5-03` 正交拆解（见 `docs/slice-5-plan.md`），全部 3 张实现卡保持零新增依赖、零数据库 schema 变更。

### D-018 切片 6（V2.0）消费级重塑：访达式三栏、「一盘一实体」与去 AList 化消费级登录引擎
- 日期：2026-12-09
- supersedes: D-015（升级消费级登录引擎与界面信息架构；不改变 D-001/D-010/D-011/D-013 安全与合规底线）
- 决定：
  1. **内核复用 + 上层重塑**：100% 复用已通过 `-race` 验证的 Go 底层读写驱动（OpenList fork 零改驱动）、`vault`、`store`、`guard`、`vfs`、`crypt`、`gw`、`winfsp`、`xfer`、`share` 与 Android JNI/SAF 底座，彻底剥离 AList 配置式交互，重写消费级登录引擎与前端壳层。
  2. **网盘主次梯队**：五大主力网盘（**百度网盘、天翼云盘、移动云盘、联通云盘、谷歌云盘**）作为一级体验重点打磨；其余四盘（夸克、UC、阿里云盘、迅雷）收归「更多网盘（扩展）」，阿里云盘无个人开放平台资质时走内嵌官方网页原生抓 Cookie 兜底。
  3. **私有 OAuth 构建期注入与零密钥入库**：百度与 Google 采用私有 OAuth 应用凭据，通过本地被 `.gitignore` 忽略的 `.env.release` 在构建期以 `-ldflags` 注入 `core/auth`（配套公开模板 `deploy/oauth-release.env.example` 与可选 Cloudflare Worker 换码脚本 `deploy/oauth-worker/worker.js`）；公开源码仓 0 密钥泄漏，私有构建包开箱零配置直登，未注入凭据时自动平滑降级为个人凭据或内嵌网页兜底。
  4. **WebView2 原生捕获替代脆弱纯 JS 抓包**：移动 139、联通云盘（及阿里云盘兜底）升级为 Windows WebView2 原生 COM 捕获（`ICoreWebView2CookieManager` + 网络响应拦截，完整提取 `HttpOnly` Cookie、`Authorization` 与 `refresh_token`），登录弹窗收敛为单步直达（主方式 + 单行小字备选切换），手动 Token 彻底隐藏至「开发者模式」。
  5. **访达式三栏与「一盘一实体」收敛**：左栏直列「我的网盘（含临时分享盘）+ 添加网盘 + 传输与备份 + 分享解析 + 底部设置」，中栏直接呈现全功能主文件工作区（列表/网格、排序搜索、整窗拖拽上传、右键菜单、图片灯箱/文本预览、视频一键播、顶栏盘符一键开关与网盘设置齿轮），右栏按需显隐 Inspector；Android 同步精简为 **4 个底部 Tab**（网盘 / 传输 / 分享 / 设置）。底层复用 `account`+`mount` 表，界面彻底隐藏 `VFS Path`；客户端透明加密收归单盘「网盘设置 → 私密保险箱」（支持整盘或指定子目录如 `/私密保险箱` 局部加密）。
  6. **首启零术语与按需静默体检**：移除「概览与环境体检」一级菜单；0 网盘首启展示五大主力盘一键欢迎页；环境体检与诊断包收归「设置 → 系统与诊断」，仅在用户开启盘符挂载却缺失 WinFsp 或 WebClient 注册表异常时按需弹出一步式引导。
- 理由：彻底根治“继承自 OpenList/AList 的配置割裂、多 Tab 工程术语繁杂、纯 JS 抓不到 HttpOnly Cookie 以及文件浏览藏在二级弹窗”等消费级产品体验痛点，在不推翻稳定 Go 内核的前提下完成 V2.0 产品形态跃迁。
- 影响：切片 6 任务卡按 `S6-01`～`S6-05` 拆解（见 `docs/slice-6-plan.md`），零破坏性数据库 schema 变更；若 `S6-02` 采用第三方 MIT WebView2 COM 库则开工前先征求用户确认。

### D-019 设计基线升级至 v0.9 / 执行规划 v2.0、Apple 三端 HIG 补全与 V2.0/V2.1/V2.2 演进边界
- 日期：2026-12-12
- supersedes: v0.8/v1.1 外部草稿中的冲突假设（部分吸收、部分否决）
- 决定：
  1. **仓库真实基线与轻量化技术栈锁定**：`网盘统一客户端设计方案.md` 升级至 **v0.9**，`开发执行规划-Antigravity.md` 升级至 **v2.0**（均同步至 `docs/`），锚定 `D-001`～`D-018`、切片 1～5 已完工 38 张卡及切片 6（V2.0）重塑架构。坚持 **`github.com/webview/webview_go` + 本地回环随机端口 Token 服务 + 零外部 UI 框架自研 Vue3 组件 + 纯 CSS Tokens**，否决切换至 Wails 与 Tailwind/Reka UI。
  2. **明确否决的安全与协议倒退项**：永久封禁明文 HTTP 的 `QuarkTV`/`UCTV`（不作备驱动）；WebDAV 网关必须保留 DAV Class 2 `LOCK`/`UNLOCK`（保障 Windows Office/WPS 保存，仅 `PROPPATCH` 返回 `501`）；采用 `Go 1.26.4+`、2 处 Hook + `rockpanfacade` 及 `docs/DRIVERS.md` 真实驱动注册名与直链策略。
  3. **Apple 三端 HIG（macOS/iOS/iPadOS）与法务/无障碍补全（合入 `S6-04`/`S6-05`）**：解锁 Android 平板/折叠屏（≥768px）走 iPadOS 可折叠侧栏/双栏范式（不再按 `isAndroidHost` 一刀切锁死为手机 TabBar）；区分布局 Fill 色与 WCAG AA Accessible Text 色；补充 `prefers-contrast: more`、`prefers-reduced-transparency: reduce`、移动端 `17sp` 阶梯、字体子集化脚本、`tabular-nums`、长文件名中间省略、Android 15 顶部安全区、桌面 `Space` Quick Look 快览，以及在 `tools/verify` 接入 `@axe-core/cli` 门禁；对外 UI 文案严禁使用 Apple/Finder/访达/iCloud/macOS/iOS 等注册商标。
  4. **高价值内核强化与消费级功能分期排期**：
     - **立即合入 V2.0（切片 6，零 schema 变更）**：`obsidian` 档目录 TTL 收紧至 `0~15s`+写后即失效、优先原生内容 Hash 生成 ETag+PUT 回查刷新、`PROPFIND` `singleflight` 抗 429（`S6-03`）；同名文件冲突策略 `on_conflict`（`overwrite`/`skip`/`rename`/`ask`+应用到全部）与大目录虚拟滚动（`S6-03`/`S6-04`）。
     - **排入 V2.1（切片 7，`003_backup_batch_index.sql` 迁移，9.5 人日）**：Android `DocumentsProvider` 升级 `openProxyFileDescriptor` + 2 MiB 分块 LRU Range 缓存（32 MiB 上限）；单向备份引擎 2.0（`backup_state` / Cron / `.gitignore` / Hash / `keep|mirror`）与 30/90 天 `probe_log`/`op_log` 自动清理；全局/单任务上下行限速 + Android 仅 Wi-Fi 开关；跨盘聚合搜索（硬隔离私密保险箱加密路径）；主密码加密配置迁移包 `.rpbak`。
     - **保留 V2.2（切片 8，按需独立模块，10～12 人日）**：Linux 桌面端（Secret Service KEK + WebKitGTK 4.0/4.1 双构建 + GNOME 托盘降级 + FUSE 暂存写回队列 + CI Matrix）。
  5. **研发治理升级**：强制执行“契约冻结卡（Contract Card）先行”、`git worktree` 物理隔离（≤3 并发）与测试分层（默认 `go test` 仅离线单测+`httptest`，真网盘测例标注 `//go:build integration`）。
- 理由：在充分吸收外部评审对安全、协议、无障碍和移动端随机读的高价值洞察的同时，防止脱离现有代码基线引发架构撕裂、协议回归与法务风险。
- 影响：同步更新 `AGENTS.md`、`.agents/rules/ui-tokens.md`、`docs/slice-6-plan.md` 及 `docs/cards/S6-03.md`～`S6-05.md`；V2.0 切片 6 总工期调整为 10.5 人日（剩余 5 实现卡 10 人日）。

### D-020 切片 7（V2.1）深度增强契约边界：Android ProxyFD LRU、备份 2.0、限速/仅 Wi-Fi、搜索隐私硬隔离与 .rpbak 五域重封
- 日期：2026-12-13
- 状态：locked
- 决定：
  1. **Android `openProxyFileDescriptor` + 2 MiB/32 MiB LRU Range 缓存（`S7-01`）**：Android 壳（`minSdk = 26`）只读 `openDocument` 对已知长度文件启用 `StorageManager.openProxyFileDescriptor`；Go 侧 `core/platform/android/proxy_fd.go` 提供固定 **2 MiB 分块、32 MiB 全局 LRU 容量上限**与单块 `singleflight` 合并读，经独立本机 `127.0.0.1:0` 随机令牌鉴权二进制 Range 端点向 `ProxyFileDescriptorCallback.onRead` 流式交付（零 Base64 JSON 拷贝），未知长度流或不支持的调用平滑回退旧 reliable pipe。
  2. **单向备份引擎 2.0 与 30/90 天日志自动清理（`S7-02`）**：执行用户已批准的 `003_backup_batch_index.sql` 迁移（扩展 `backup_job` 5 列 + 新增含 `fail_count`/`last_err` 的 `backup_state` + `op_log` + `probe_log(ts)` 清理索引）；内置纯 Go 5 字段 Cron 调度器（不依赖易漏事件的跨平台 `fsnotify`）、默认垃圾忽略模板 + 自定义 `.gitignore`、变更后 Hash 校验、`delete_policy: keep|mirror`（启用 `mirror` 需前端输入规则名称或确认串二次确认）、单文件 3 次重试失败明细及启动与每 24 小时自动清理 30 天前 `probe_log` 与 90 天前 `op_log`。
  3. **全局/单任务令牌桶限速与 Android 仅 Wi-Fi 守卫（`S7-03`）**：复用已有 `golang.org/x/time/rate` 在 `core/xfer` 接入可热调上下行全局与单任务令牌桶限速（实际速率误差 < 15%，`0` 表示不限速）；Android `AndroidManifest.xml` 补 `ACCESS_NETWORK_STATE` 权限，`CoreKeepAliveService` 通过 `ConnectivityManager` 监听网络并经 `set_network` 桥接指令通知 Go 核心，在开启 `wifi_only` 后切入蜂窝计费网络自动挂起队列、连回 Wi-Fi 后自动恢复。
  4. **跨盘聚合搜索与私密保险箱硬隔离（`S7-04`）**：冻结 `driver.Searcher` 可选原生关键词检索接口与 `vfs.VFS.IsEncryptedPath(vfsPath)` 硬守卫；`file_index_fts` 采用 `modernc.org/sqlite` 原生编译的 FTS5 `tokenize = 'trigram'`（零外部中文分词依赖，≥3 字走 FTS5 匹配、1～2 字无缝走 `LIKE` 子串兜底）。**任何写入 `file_index_fts` 的路径在入库前必须校验 `IsEncryptedPath == false`，整盘加密与局部 `/私密保险箱` 加密作用域均保持 0 条明文文件名/路径落入索引。**
  5. **`.rpbak` 加密迁移包与五域 Vault 重封装（`S7-05`）**：迁移文件采用魔数 `RPBAK001` + `HeaderJSON` 绑定为 AEAD `AAD` + 强制 ≥12 位一次性迁移口令 + `Argon2id(m=64MB, t=3, p=4)` + `AES-256-GCM` 整体加密；导出时解封并打包全仓全部 **5 类 Vault 封存域**（`account` 账号凭据、`crypt` 单盘 `crypt:<mountID>` 保险箱口令、`external_rpc` 下载器密钥、`lan_gateway` 局域网 WebDAV 凭据、`paired_peer` 配对节点凭据），新设备导入验证解密后由目标机 Vault KEK 逐域重封装入库并立即调用 `vault.WipeBytes` 清零内存缓冲。
- 理由：在保持切片 7 零新增第三方依赖（不改 `go.mod`）、零改动 `third_party/` 的前提下，提前在 `S7-00` 冻结数据库 Schema、Go 跨域接口、Android 桥接命令、`core/api/server.go` 路由与独占文件拆分，确保 `S7-01` ∥ `S7-02` ∥ `S7-03` 可在 3 个 `git worktree` 中以 0 文件冲突高效率并行实施。
- 影响：新增 `003_backup_batch_index.sql`、`core/store/v21_types.go` 及 `core/api/{backup_v2_handlers,throttle_handlers,search_oplog_handlers,migration_handlers}.go`、`core/platform/android/{proxy_fd,network_bridge}.go`、`core/xfer/{throttle,backup_scheduler}.go`、`core/vault/migration.go` 冻结骨架与 `docs/slice-7-plan.md`、`docs/cards/S7-00.md`～`S7-05.md`。

### D-021 切片 8（V2.2）多盘文件管理、免重挂改名、内置扫码去 OpenList、代理路由与资源管理器范式契约边界
- 日期：2026-12-13
- 状态：locked
- 决定：
  1. **多盘文件/文件夹完整编辑、行为统一与同步权限检查（`S8-01`）**：
     - 在 `core/driver/types.go` 冻结可选 `driver.Copier` 接口并接入上游 `rockpanfacade.Copy`；由 `core/vfs` 统一补全单文件/递归文件夹同盘与跨盘复制/移动、新建空白文件（`POST /api/vfs/create-file`）、对 `AliyundriveOpen`/`WoPan` 等 `NoOverwriteUpload=true` 驱动统一解决覆写冲突以及 `BaiduNetdisk` 0 字节文件适配，确保九盘行为一致；
     - 在 `DriveEntityDTO` 冻结 `DrivePermissionsDTO`（`can_mkdir`/`can_create_file`/`can_rename`/`can_move`/`can_copy`/`can_delete`/`can_upload`/`delete_gate_enabled`/`read_only_reason`）与属性详情接口 `GET /api/drives/{id}/stat`（含文件/目录项数与大小统计），前后端对无权限、只读挂载或未开删除开关操作给出明确原因拦截与提示。
  2. **本地挂载盘默认名称与免重挂实时改名（`S8-01`/`S8-02`）**：
     - 执行用户已批准的 `004_v22_mount_volume_name.sql` 迁移（为 `mount` 表增加 `volume_name TEXT NOT NULL DEFAULT ''`）；所有新建本地挂载默认命名锁定为 `「<友好网盘名> - <4位大写随机码>」`（如 `天翼云盘 - A3F9`），彻底规避同名磁盘冲突；
     - 在 `core/platform/platform.go` 冻结可选 `VolumeRenamer` 接口；Windows 端通过 `HKCU\Software\Microsoft\Windows\CurrentVersion\Explorer\MountPoints2\<escapedRemote>` 写入 `_LabelFromReg` 并调用 `shell32.dll!SHChangeNotify` 刷新，实现 `PATCH /api/drives/{id}/settings` 或 `POST /api/drives/{id}/rename-volume` 修改盘名后**实时在系统资源管理器生效且无需卸载重挂**。
  3. **扫码登录内置化彻底移除独立弹窗与 OpenList 验证页（`S8-03`）**：
     - 彻底移除所有引导跳转 `https://api.oplist.org/` 的公开认证通道、助记条与白名单源，不再弹出独立外部浏览器窗口完成扫码/OAuth 登录；
     - 分盘闭环方案：`189CloudPC`/`Quark`/`UC`/`BaiduNetdisk`（Device QR）/`AliyundriveOpen`（接入官方 `openapi.alipan.com/oauth/authorize/qrcode`）纯 Go 原生生成二维码并在应用内 `AddDriveSheet` 面板展示轮询；`139Yun`/`WoPan`/`Thunder` 通过 `LoginHelperSpec.HeadlessQR` 启动后台离屏无可见窗口 WebView2 仅加载厂商官方登录页，提取实时二维码 `DataURL` 至应用内面板同时原生捕获 `HttpOnly` Cookie/`Authorization`/`refresh_token`；`GoogleDrive` 使用内置 `.env.release` 或应用内 Vault 加密保存的自建 OAuth 应用凭据（`oauth_app:<driver>`）直接生成官方 `accounts.google.com` 授权链接与二维码，全程在应用内闭环呈现。
  4. **Google 网盘登录代理独立可选（`S8-03`）**：
     - 取消 `GoogleDrive` 登录前校验中强制要求本地/显式代理的 HTTP 400 硬阻断，改为独立可选开关 `use_proxy`（默认不强制，由用户按需开启或跟随全局代理策略）。
  5. **全局代理管理 + 单网盘精细化直连/代理路由（`S8-02`）**：
     - 设置页新增顶层「网络与代理」模块（配置持久化于 `pref` `network.proxy.v1`，可选认证口令加密存入 Vault `proxy:global`），支持 `http`/`https`/`socks5`/`socks5h`、代理端口/凭据测试（`POST /api/settings/proxy/test`）以及按网盘精细化路由（`direct` 直连 / `global` 跟随全局代理 / `custom` 独立代理）；
     - 升级 `driver.PolicyTransport` 增加动态 `ProxyResolver` 与 `RecalculateDomainFallbacks`，在单盘选定代理时精确路由（其余直连），并支持热切换立即生效而不重启应用。
  6. **聚合搜索固定位于路径地址栏右侧且默认全盘检索（`S8-04`）**：
     - `GlobalSearchBar` 常驻固定在工作区路径地址栏右侧，默认作用域锁定为 `'all'`（覆盖全部已挂载网盘），并修复 `handleCrossDriveSearch` 自动挂载纳管已保存但尚未点开的网盘以保证全盘覆盖无遗漏。
  7. **工作区交互范式全面对齐 Windows 文件资源管理器（`S8-04`）**：
     - 全面补齐空白处点击取消选中、虚拟滚动列表/网格内橡皮筋框选（支持 `Ctrl` 加选）、应用内拖放（文件/多选拖拽至文件夹/面包屑/侧边栏网盘，同盘默认移动、`Ctrl+拖拽`/跨盘默认复制、只读禁放视觉提示）、条目/多选/空白区完整右键菜单、云端剪贴板（`Ctrl+C`/`Ctrl+X`/`Ctrl+V`）、可编辑地址栏与完整 Windows 快捷键（`Enter`/`Backspace`/`Alt+↑`/`Alt+←/→`/`F2`/`Delete`/`F5`/`Ctrl+A`/`Ctrl+Shift+N`/`Alt+Enter`/`Esc`/`Ctrl+F`）。
- 理由：响应 `v2.1.0` 桌面实机试跑后的 7 项核心体验与架构反馈，在不破坏内核稳定层（`third_party/openlist` 只读、零新增依赖、Vault 零明文落盘）的前提下，用契约先行与三路并行零冲突方式快速交付 V2.2。
- 影响：新增 `004_v22_mount_volume_name.sql`、`core/api/{drive_ops_handlers,proxy_handlers,oauth_app_handlers}.go`、`docs/slice-8-plan.md` 与 `docs/cards/S8-00.md`～`S8-05.md`；Linux 桌面版按需顺延至切片 9（V2.3）。

### D-022 P5 阶段（V2.5）文件整理与生产力、影音相册体验与自动化多盘协同架构契约
- 日期：2026-12-16
- 状态：locked（已于 P5-00 锁定 007 增量迁移与跨层契约）
- 决定：
  1. **零新增第三方依赖 & 严守 `third_party/openlist/` 只读边界**：P5 全部 12 项新能力（`P5-00`～`P5-08`）继续不改动 `go.mod`/`go.sum`、`ui/package.json` 与 `third_party/openlist/`：
     - **云端压缩包**：基于 Go 标准库 `archive/zip`、`archive/tar`、`compress/gzip` + 自研受控 Range `io.ReaderAt`（优先复用 `FSDriver.ResolveLink().OpenRange`）实现 ZIP 中央目录精确偏移拉取与单文件按需流式解压，严禁在浏览阶段下载整包。
     - **轻量 EXIF 与相册时间轴**：基于纯 Go 手写 JPEG APP1（TIFF IFD0/ExifIFD）最小解析器提取拍摄时间（`DateTimeOriginal`）、相机型号与旋转方向（`Orientation`），无需引入 C 库或第三方 EXIF 包；若网络/文件无 EXIF 则回退文件系统 `ModTime`。
     - **局域网 DLNA 投屏**：基于 Go 标准库 `net` UDP 多播（`239.255.255.250:1900` SSDP `M-SEARCH`）与最小 XML/SOAP（`AVTransport:1` `SetAVTransportURI` / `Play` / `Pause` / `Stop` / `Seek`）实现。
     - **PikPak 离线下载**：在已有 `core/driver/pikpak` 内利用 `CustomDriverDeps` / 私有受控 REST 调用封装，不修改 `third_party/openlist/drivers/pikpak`。
  2. **数据库增量迁移 `007_p5_collab_auto.sql`（严格只增不改）**：仅追加 5 张 P5 专属表及外键/清理索引——`union_pool`（合并池定义）、`auto_rule`（自动化整理规则）、`auto_rule_run`（规则执行历史与 90 天清理）、`trash_item`（双轨回收站元数据）、`offline_task`（统一离线下载队列）——零修改 `001`～`006` 既有表结构。
  3. **压缩包、批量重命名、差异对比与空目录清理安全红线**：
     - **防 Zip Bomb / Zip Slip**：在线浏览 ZIP/TAR 目录条目上限 `50,000` 项；单文件解压体积上限 `512 MiB`、压缩膨胀比硬上限 `100:1`（超限立即中止流读）、目录树解析单次超时 `30s`；所有成员路径经 `path.Clean` 拦截 `..`、绝对路径与驱动器前缀，并走目标盘已有文件名合法转义。
     - **批量重命名强制三段式**：必须先调用预览接口生成逐行对照表与冲突检查（拒绝目标同目录重名覆盖与拓扑成环自改），执行阶段按依赖逆序逐条调用 `VFS.Rename` 并整体关联同批 `op_log` ID 支持逆序一键回滚。
     - **目录差异对比 & 空目录清理**：Folder Diff 默认「仅展示差异、按勾选正向补齐缺失/较新文件」，不自动删除对侧文件；空间治理中心的一键清理空目录严格复查 `DeleteGateFailSafe`（全局及每盘删除开关未开时返回 `403 delete_gate_disabled`）且绝不清理挂载根或 `.rockpan_trash` 保留目录。
  4. **局域网 DLNA 投屏与相册/时间轴隐私隔离（对齐 D-017 & D-020）**：
     - DLNA 发现与控制接口仅允许向符合 `ValidateLANListenAddr` 标准的 RFC1918 私网 / Tailscale（`100.64.0.0/10`）渲染器发送 SSDP/SOAP，**严禁向公网 IP、回环管理端口自身或云厂商元数据地址转发控制指令（阻断 SSRF）**。
     - 投屏媒体流必须经本机随机端口 HTTP 服务或网关 **选定私网 IP** 监听并通过短时效（默认 `6h`）HMAC 签名 URL（复用 `gw.Server.SignStreamURL`）提供字节切片/Range 拉取，严禁监听全网卡通配地址；关闭投屏或超时后立即撤销对应会话。
     - 图片 EXIF 提取与时间轴聚合严格遵守 **D-020**：任何处于 Crypt 加密作用域内的目录（整盘加密或 `/私密保险箱`）**禁止写入任何明文 EXIF、缩略图缓存落盘、目录空间统计明细或时间轴索引**，仅支持实时内存解密单图灯箱查看。
  5. **多盘合并池、双轨防误删回收站与诚实离线能力矩阵**：
     - **Union View 加密隔离与写策略**：禁止把启用 Crypt 的网盘/子目录与明文网盘混编进同一个 `union_pool`；支持 `most_free`（优先剩余配额最多，对不返回配额的 `139Yun`/`WebDav`/`S3` 视作未知并放在有明确配额盘之后按兜底序选择）、`first_fit` 与 `round_robin` 写入路由；读取合并目录同名冲突支持显式优先级策略与来源标签。
     - **双轨防误删回收站（`TrashBin` + `/.rockpan_trash/`）**：所有删前操作默认迁入「轨道 A：同盘隐藏目录 `/.rockpan_trash/<id>__<name>`」实现全 13 盘统一可撤回（可配合可选接口 `driver.TrashBin` 在轨道 B 查看/还原云盘原生回收站）；若操作处于 Crypt 加密作用域内，软件回收站落入 `<CryptScopeRoot>/.rockpan_trash`（保持密文），且 `trash_item` 数据库表不保存明文文件名与明文路径，仅存 Vault 封装信封与脱敏摘要；`trash_item` 保留期（默认 30 天）支持自动物理清理与手动清空。
     - **统一离线下载诚实分流**：在 `core/driver/types.go` 冻结可选 `driver.OfflineDownloader` 接口。首期仅原生支持的驱动（`PikPak`）直连云端离线 API 提交与轮询状态；其余无官方离线接口的网盘诚实展示能力标识，并可选「代理离线模式」（通过已有 Aria2/Motrix RPC 下载到本地暂存后再自动上传目标网盘）。
- 理由：在 `v2.4.0` 已打通 13 套驱动、三端挂载、传输/备份 2.0、查重与跨盘迁移的稳固底座上，补齐高感知的整理效率、大屏投屏观影、相册时间轴与自动化协同能力；同时严守零新依赖、零改 `third_party/openlist/`、零明文泄漏与隐私隔离铁律。
- 影响：产出 [docs/p5-plan.md](docs/p5-plan.md)、`docs/cards/P5-00.md`～`P5-08.md`、`docs/网盘统一客户端设计方案.md`（升至 v1.0 新增 §26～§28）与 `docs/开发执行规划.md`（升至 v2.2 新增 §7.5/§8.5）；总预估 **18.5 人日**（`P5-00` 契约冻结 + 三波零冲突 `git worktree` 并行）。

### D-023 P6 阶段（V2.6）方向 B 受控双向同步 + 方向 D Android 深度移动化与 NAS/Docker 无头控制台架构契约
- 日期：2026-12-17
- 状态：locked（已于 `P6-00` 锁定 `008` 增量迁移与跨层接口契约）
- supersedes: D-003（部分：在保留单向备份 2.0 基础上新增可选、严格冲突保护的受控三方双向同步）
- 决定：
  1. **零新增三端依赖 & 只读 `third_party/openlist/`**：不修改 `go.mod`、`go.sum`、`ui/package.json` 与 `android/app/build.gradle.kts` 外部依赖，严守 `third_party/openlist/` 只读。Android 后台定时相册备份直接采用 Android API 26+ 原生 `android.app.job.JobScheduler` / `JobService`（系统原生支持 `NETWORK_TYPE_UNMETERED` 非计费 Wi-Fi、充电与低电量约束，无需引入 WorkManager）。
  2. **数据库增量迁移 `008_p6_sync_mobile_nas.sql`（严格只追加 6 张表）**：新增 `sync_pair`、`sync_state`、`sync_conflict`、`offline_cache_item`、`mobile_photo_backup`、`console_share_link` 及必要外键/LRU 索引，零修改 `001`～`007` 既有表结构。
  3. **方向 B：三方状态受控双向同步（`P6-01`）**：
     - 基于 `(Baseline=sync_state, Local, Remote)` 三方状态比对，优先比较内容 Hash，次选 `Size + ModTime ±2s` 容差，复用 `backup_ignore.go` 规则、Cron 调度器与 `wifi_only` 网络守卫；
     - **冲突绝不静默覆盖**：默认 `conflict_policy='keep_both'`，检测到双端自上次基线后均变更时自动保留 `.conflict-<device>-<YYYYMMDD-HHMMSS><ext>` 冲突副本，写回 `sync_conflict` 冲突表与 `op_log` 供人工裁决；本地落盘严格先写临时 `.part` 再原子 `os.Rename`；
     - **删除传播门控**：默认 `delete_policy='trash_only'`（对侧移入 `/.rockpan_trash` 或本地 `.rockpan_trash` 软删），仅当规则显式设为 `propagate_delete` 且全局/单盘 `DeleteGateFailSafe` 同时开启时才执行物理删除；支持 `never_delete` 只增不删。
  4. **方向 D1：Android 自动相册备份与星标文件离线缓存（`P6-02`）**：
     - Android 原生 `PhotoBackupJobService` 按用户配置的周期、仅 Wi-Fi 与电量阈值唤醒 `CoreBridge` 执行 `photo_backup_tick`，复用现有 `backup_state` 完成拍照/截图目录去重上传；
     - 应用内星标文件离线缓存（`offline_cache_item`）支持可配置磁盘上限（默认 `512 MiB`）与最近最少使用（LRU）淘汰及一键触发预缓存/清理；严守 **D-020**：严禁将 Crypt 加密作用域内的文件以明文落盘至离线缓存目录。
  5. **方向 D2：NAS/Docker 无头 Web 控制台、只读外链分享与部署模板（`P6-03`）**：
     - 桌面与 Android 端继续严格锁定 `127.0.0.1` 回环；仅无头 `rockpan-core` 支持显式开启 `--web-console`、配置 `ROCKPAN_ADMIN_PASSWORD`（≥12 位，经 Argon2id 校验，禁止通过命令行参数暴露给 `ps`）、`--allowed-hosts` 白名单与 `--trusted-proxies`（仅当来源 IP 命中受信任 CIDR 时才采信 `X-Forwarded-*`）；登录失败实施滑动窗口限流（5 次/5 分钟返回 `429`），会话 Cookie 固定 `HttpOnly; SameSite=Lax`（HTTPS 下附加 `Secure`）；
     - 新增 `--api-bind-private` 自动绑定容器/NAS 首个 RFC1918 私网 IP，经 `gw.ValidateLANListenAddr` 强校验，严禁绑定通配未指定地址；
     - 外链只读分享（`/share/{key}`）：仅保存分享键 SHA-256 哈希与可选提取码 Argon2id 哈希（禁止口令明文落库及 URL 传参），严格禁止分享 Crypt 加密作用域路径（D-020），支持过期时间戳与下载次数上限且严格零写权限；配套完善多平台 `deploy/` 容器镜像与反代指南。
  6. **`.rpbak` 向后兼容与 `v2.6.0` 收官（`P6-04`）**：扩展 `.rpbak` 迁移包导出/导入 `sync_pair`、`mobile_photo_backup` 与脱敏分享规则元数据，100% 兼容 `v2.1`～`v2.5` 旧包并全端升级发布 `v2.6.0`。
- 理由：在 `v2.5.1` 已完成全端自动化与高并发 `PROPFIND` 加固的基础上，一次性补全双向工作区同步（方向 B）与移动端自动相册+离线缓存+NAS Web 管理台（方向 D），兼顾多端生产力与私有自托管易用性。
- 影响：产出 [docs/p6-plan.md](docs/p6-plan.md)、`core/store/migrations/008_p6_sync_mobile_nas.sql`、`core/store/p6_types.go`、`core/api/p6_router.go` 与 `ui/src/api/p6.ts`。

---

### D-024 安卓端全面转向纯原生 Jetpack Compose + Material 3 架构与缓存策略修订
- 日期：2026-12-25
- 状态：locked
- supersedes: D-019（安卓端 WebView UI 部分）、D-023（安卓端零新增 Gradle 依赖条款）、D-020（安卓端缩略图磁盘缓存作用域条款）
- 决定：
  1. **纯原生 Jetpack Compose + Material 3 彻底替代主界面 WebView**：`android/app` 全面采用 Kotlin + Jetpack Compose + Material 3 重写主界面，移除 `MainActivity` 中的 WebView；仅保留 `LoginWebViewActivity` 作为受控第三方网盘官方网页登录容器，并继续直接复用现有 Go JNI 核心（`librockpan.so`）、`CoreBridge`、`RockPanDocumentsProvider`（SAF 系统挂载）、`CoreKeepAliveService`、`NetworkMonitor`、`PhotoBackupJobService` 与 `KeystoreManager`。桌面端与无头 Web 控制台（`ui/` Vue 3）保持不变。
  2. **本机回环 HTTP API 原生鉴权桥接**：`core/platform/android/bridge.go` 的 `endpointsSnapshotLocked()` 仅在内存中向 Kotlin 额外暴露 `api_token`（严禁落盘或入日志）；`core/api/server.go` 的 `checkAPIAuth()` 在保留 `Authorization: Bearer <authKey>` 与严格回环/同源校验的前提下，允许 `X-RockPan-Client: android-native` 与 `webview` 并行访问全部 50+ 个本机 `/api/*` 接口，避免重写任何核心业务逻辑。
  3. **安卓依赖与 AGPL-3.0 许可合规（对齐 D-009）**：新增依赖（Compose BOM、Material 3、Material Icons Extended、WindowSizeClass、Navigation Compose、Lifecycle、Core SplashScreen、OkHttp、Kotlinx Serialization/Coroutines、Coil 3、AndroidX Media3）均为 **Apache-2.0** 许可，与 AGPL-3.0 完全兼容；全量依赖锁定兼容 `compileSdk = 34` 以对齐 CI。
  4. **视觉气质、导航架构与媒体栈**：采用 Material 3 与消费级网盘视觉融合（RockPan 品牌蓝主色，设置中可选开启 Android 12+ 动态取色，支持浅/暗/跟随系统与全屏 Edge-to-Edge）；一级导航重组为 4 项 **「首页 / 文件 / 传输 / 我的」**，手机端用底部 `NavigationBar`、平板/折叠屏（`≥600dp`/`≥840dp`）自动切换侧边 `NavigationRail` + 双栏布局；音视频统一接入 AndroidX Media3（保留外部播放器出口），图片使用 Coil 原生加载与缩放滑屏浏览。
  5. **D-020 安卓端缩略图磁盘缓存修订**：允许全部目录缩略图缓存落盘至应用私有 `context.cacheDir`（其他 App 不可读）以保障流畅浏览；Crypt 加密作用域缩略图必须隔离存于独立子目录 `thumbs_crypt`，且在**保险箱锁定**或**手动清理缓存**时立即自动清空。
  6. **分阶段交付与发版节奏**：直推 `main` 分阶段小卡迭代，开发期内不升版本号（借助 CI 产出 `v2.6.7-ci` 测试包验机），每阶段收官时统一升版触发正式 GitHub Release：
     - **Phase 0（`A0-00`）**：轻量 ARM64 本地编译链（Go 1.26.4 + JDK 17 + Android SDK 34 + Gradle 8.9，跳过 NDK）、`D-024` 契约、Go 鉴权桥接与 Compose 四 Tab 骨架；
     - **Phase 1（`v2.7.0` / `versionCode=270`）**：纯原生可用闭环（保险箱+首页+文件+跨盘搜索+Media3/Coil 媒体预览播放+13 盘添加向导+传输与相册备份+我的基础中心）；
     - **Phase 2（`v2.8.0`）**：消费级进阶（相册时间轴+DLNA 投屏+回收站+在线解压+扫码配对+单盘设置/代理+操作日志）；
     - **Phase 3**：桌面重运维工具按需补齐（去重/Diff/批量重命名/双向同步/自动规则/存储池编排/`.rpbak` 迁移）。
- 理由：彻底消除 WebView 套壳质感、转场生硬、媒体预览受限与手势冲突等移动体验痛点，同时最大化复用既有 Go 核心与 SAF/保活基础层。
- 影响：更新 `AGENTS.md` §1、新增 [docs/android-compose-plan.md](docs/android-compose-plan.md)，改动 `core/platform/android/bridge.go`、`core/api/server.go` 与 `android/` 工程；`third_party/openlist/` 与 `ui/` 保持不动。

### D-025 内置零依赖 MCP 服务端（Streamable HTTP + stdio 桥接）与四大安全红线
- 日期：2026-12-30
- 状态：locked
- 决定：
  1. **纯 Go 标准库零新依赖引擎**：新增 `core/mcp/` 实现 JSON-RPC 2.0 MCP `2025-03-26` Streamable HTTP（兼容 `2024-11-05`）与 stdio 桥接，保持 AGPL-3.0 零许可风险且零新增 Go/npm/Gradle 依赖。
  2. **单文件分发不破约束**：`RockPan.exe --mcp-stdio` 直接复用桌面主入口（单实例锁与 DB 初始化前短路退出），Windows 发布包保持纯 GUI 单 `.exe`；无头核心 `rockpan-core --mcp-stdio` 与 `rockpan-cli mcp` 共享同一桥接实现。
  3. **独立密钥与迁移域 #9**：默认关闭、默认 `127.0.0.1:8732`（可选 RFC1918 私网 IP，严禁通配绑定），Bearer 密钥 `rpmcp_<64hex>` 封存于 Vault（`mcp:auth`）并纳入 `.rpbak` 迁移域 `MigrationDomainMCP = "mcp"`。
  4. **不可覆盖的四大安全红线**：① D-020 Crypt 永久隔离不可见且直连拒绝 `-32003`；② 永久禁止 `purge_trash`、`mirror` 备份与 `encrypt_in` 规则；③ Vault 锁定拒绝全部调用 `-32001`；④ 网盘 + 本地目录双重白名单（本地默认空=拒绝读写，叠加 `validateAutoRuleLocalSafePath` 与软链接逃逸防护）。
- 理由：在安全可控前提下让第三方 AI Agent 直接复用 RockPan 多网盘能力与既有 API 校验逻辑。
- 影响：新增 `core/mcp/`、`core/api/mcp_*.go`、`docs/MCP.md`、`ui/src/components/settings/SettingsMcpPanel.vue`，更新 `core/vault/migration.go`、`core/api/{server,migration_handlers}.go`、`cmd/{rockpan,rockpan-core,rockpan-cli}/main.go` 与 `SettingsView.vue`。

### D-026 桌面端 → 移动端扫码同步挂载（离线 PIN 直传为主、局域网 E2EE 拉取为备）
- 日期：2026-12-30
- 状态：locked
- 决定：
  1. **主/备双模式传输**：主模式采用离线 `RPSM1` 二进制信封（`flate` + `Argon2id(6位随机PIN)` + `AES-256-GCM`，`AAD` 绑定明文头），单码 `≤950B` 走 `rockpan://sync-mount?v=1&m=off&d=...`，超限自动切分 RFC 9285 Base45 动态分片轮播（`RPSM1:<idx>/<total>:<JTI8>:<base45>`）；备选模式采用局域网一次性加密拉取（HKDF-SHA256 三正交子密钥、原子 `pending→claimed(30s宽限)→consumed`、临时私网端口严禁通配绑定、5 次错签吊销）。
  2. **强制 6 位数字 PIN 与 Crypt 显式勾选**：离线模式强制要求输入屏幕独立展示的 6 位随机数字口令（绝不写入二维码）；透明加密（Crypt）网盘默认不勾选，仅允许用户手动勾选并经端到端密文同步至目标端硬件 Vault 重封。
  3. **Android 扫码依赖**：引入 Apache-2.0 许可的 `androidx.camera:camera-{core,camera2,lifecycle,view}:1.3.4` 与 `com.google.zxing:core:3.5.3`（兼容 `compileSdk=34`，零 Google Play Services），并保留相册识码（复用 `core/share` `DecodeQRText`）、剪贴板粘贴与系统相机 `rockpan://sync-mount` 深链。
  4. **v2.22.0 补充 — TV / 对端推送接收协议（`m=push`）**：支持接收端（Android TV 等）在临时私网端口创建一次性接收会话并展示 `rockpan://sync-mount?v=1&m=push&...` 二维码与 6 位数字口令；发送端支持 `qr_pin`（扫码+口令双因子 HKDF）与 `pin`（手动私网 `IP:端口`+口令）两种正交子密钥模式，强制校验私网/CGNAT/回环地址防 SSRF，接收端 `allow_crypt=false`（TV 默认锁死）在服务端与发送端双重硬拦截加密盘，响应 200 落盘刷新后再异步关闭临时端口。
- 理由：彻底摆脱局域网/防火墙限制，让绝大多数网盘扫码即同步，同时在跨多机强阅后即焚场景提供局域网一次性通道。
- 影响：新增 `core/syncmount/`、`core/api/sync_mount_{handlers,test}.go`、`ui/src/components/SyncMountToMobileModal.vue`、`android/app/src/main/java/io/rockpan/app/ui/screens/syncmount/*`，更新 `core/share/qrcode.go`、`core/api/server.go`、`SettingsLanPanel.vue`、`DriveWorkspaceView.vue` 与 Android 导航/权限配置。

---

### D-027 零依赖本地影视库解析引擎（`core/medialib/`）与 TV-05 隐私边界
- 日期：2026-12-30
- 状态：locked
- 决定：
  1. **纯 Go 标准库零新依赖解析**：新增 `core/medialib/` 负责中英文片名/季集识别、Kodi/Emby 本地 XML `.nfo`（限 `128 KiB`，容错剥离 BOM/控制字符/尾部刮削链接）解析、海报/背景图优先级匹配及跨网盘剧集聚合。
  2. **无新表增量持久化**：影视库源目录与扫描索引经 `media.library.{sources,index}.v1` 写入现有 `store.prefs`，零 SQLite Schema 变更、零新增第三方依赖与 Android 权限。
  3. **Crypt 隐私隔离与单盘播放队列契约**：源目录添加、递归扫描及读取阶段均双重拦截加密盘与局部 Crypt 目录；跨盘剧集在详情页完整合并多季，播放时自动收敛为当前点击剧集所属网盘的同季队列以复用既有 Media3 播放器。
- 理由：零成本为客厅 TV 端带来海报墙、评分简介与跨盘自动追剧体验，同时严守 D-020 与 AGPL-3.0 零风险边界。
- 影响：新增 `core/medialib/`、`core/api/media_library_{handlers,test}.go`、`android/tv/.../TvMediaLibraryScreen.kt`，更新 `core/api/server.go`、`android/core/` DTO 与客户端、`TvApp.kt`、`TvHomeScreen.kt`、`TvDrivesScreen.kt`。

---

## 新增格式

```markdown
### D-0XX <一句话结论>
- 日期：YYYY-MM-DD
- 决定：
- 理由：
- 影响：
- 备选与否决原因：（可选）
```
