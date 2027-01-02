# RockPan 变更记录（Changelog）

本文件按 [Keep a Changelog](https://keepachangelog.com/zh-CN/1.1.0/) 规范维护，作为每次正式发版前的**硬性门禁校验依据**（由 `tools/release`、`.githooks/post-commit` 与 GitHub Actions `ci-release.yml` 强制核验）；新增版本条目保持精简，GitHub Release 仅经 `tools/release --extract-release-notes` 自动提取面向用户的更新内容（不再拼接源码补丁摘要或内部元数据）。

> **快速回退指引**
> - 查看已发布标签：`git tag -l --sort=-v:refname`
> - 回退到指定版本（新建安全回退分支或检出源码）：`git checkout <tag>`
> - 在 `main` 上撤销某次版本提交（保留历史可追溯）：`git revert --no-commit <bad-commit>..HEAD && git commit -m "revert: rollback to <tag>"`
> - 二进制直接回退：前往对应版本的 GitHub Release（`https://github.com/lcq3327/rockpan/releases/tag/<tag>`）下载上一稳定版本归档并核对 `SHA256SUMS.txt`；数据库升级均为向后兼容增量迁移，跨大版本降级前请优先导出 `.rpbak` 安全备份。

---

## [v2.31.2] - 2027-01-02

### 修复
- **对齐安全更新构建与全平台正式发布**：承接 `v2.31.1` 的安全加固内容，对齐云端构建与补丁还原流程（完整包含重定向安全拦截与百度网盘视频流防私网探测上下文透传），并统一输出桌面端、无头端及手机/电视端全平台正式安装包。

---

## [v2.31.1] - 2027-01-01

### 修复与安全加固
- **主密码冷启动、锁箱清理与探活生命周期加固**：支持设定主密码后锁定态启动并在解锁时安全激活传输与自动挂载；锁箱流程先有界取消并等待自动挂载与探活任务排空，遇到未退出或清理失败时中止锁箱并保留解锁态以便重试，同时封堵关停后延迟创建或替换后台探活调度器的竞态窗口。
- **视频播放流防 SSRF、公开分享页与自更新安全加固**：为 HLS 播放列表与百度视频流前置元数据请求全链路启用地址、拨号与重定向三重私网拦截并按可信源剥离敏感请求头（同步上游网盘适配层）；公开只读分享页改用安全节点渲染杜绝脚本注入；无头控制台写操作与登录限流前强制执行同源与客户端头校验；便携版自更新仅接受受控检查候选并在同一临界区消除并发下载冲突。
- **主备驱动并发复用与防双层包装**：区分保险箱锁定与解锁态下的并发主备驱动替换，并发打开同一天翼网盘账号时平滑复用已就绪的主备驱动并释放多余备用连接（消除误报锁定错误），顺序重复打开时直接复用既有包装器避免双层嵌套。
- **跨端扫码同步安全性与一致性全面强化**：局域网同步与推送客户端全面禁用自动跟随重定向，修复并发预览与暂存读写竞态，收紧虚拟网卡排序降权与二维码失败帧处理并释放相机资源；新增一次性同步票据原子占位与防重放保护（杜绝慢预览或并发提交二次导入）；超长账号 ID 在「保留新建」策略下改用摘要防截断碰撞并在发生无关冲突时自动生成全新挂载 ID；保留本地代理端点与密码的同时增量合并新导入网盘的代理路由，并提前登记重命名映射确保挂载失败时不丢失关联。

---

## [v2.31.0] - 2026-12-31

### 优化与新增
- **Android TV「影视库即首页」与悬浮顶部胶囊导航**：合并原首页与影视库为统一客厅影院首屏，升级为 4 项半透明悬浮顶部胶囊导航（影视库 / 网盘 / 搜索 / 设置），顶部配备动态高清剧照 Hero（支持方向键焦点停留防抖与平滑渐隐切换），下方衔接「继续观看」横轨与 5 列纯净无框 2:3 高清海报墙。
- **沉浸详情页与 16:9 横向选集剧照卡**：详情页元信息自动换行防裁切，剧集选集升级为 16:9 横向剧照卡并展示清洗后的片名、时长与观看进度条，进入详情页自动聚焦主播放按钮。
- **轻重双层客厅播放器 OSD 与双栏设置页**：暂停与左右快进快退呼出轻态进度条（播放 3 秒自动隐藏），下键/菜单键展开半透明底部重态控制面板（选集剧照、画质、音轨、字幕与倍速外播）；设置页重构为左侧分类导航 + 右侧配置卡片双栏布局，网盘页整合「常看目录」与排序管理。

### 修复
- **播放器浮层遥控器交互与多集切集状态**：放行播放错误、断线重连与片尾自动连播倒计时浮层的遥控器按键并自动聚焦主按钮，确保方向键、确定键与返回键可正常触发自愈重连、外部播放与取消连播；修复连续切换多集后退出播放时进度误写入初始集及片尾连播判断偏差的问题。
- **页面返回滚动定位与焦点恢复**：打开影片详情、全屏播放器、目录管理或添加网盘后返回时保留原列表/海报墙滚动位置，并自动恢复遥控器焦点至来源卡片，避免回到顶部或丢失焦点。
- **跨盘剧集季封面与背景图精准匹配**：为剧集海报、背景图与季封面记录独立来源网盘标识，彻底杜绝跨盘剧集拿错误网盘请求图片导致的加载失败；缺失来源标识且无法确认同盘时优雅回退本地渐变占位。

---

## [v2.30.0] - 2026-12-31

### 优化与新增
- **安卓手机/平板极简通透消费风重塑**：重构全端色彩层级、圆角比例与语义化文件分类色标，瘦身首页高频入口与「我的」菜单（将专业同步/整理/运维工具统一收纳至「高级工具箱」），折叠本地挂载中心高级参数，合并底部挂载条与后台音频条为单个悬浮胶囊，彻底消除二级页双顶栏与多层底部叠压；媒体预览与播放条升级为通透悬浮样式。
- **视频网格封面代理与平滑占位**：非加密网盘视频自动通过本机安全代理展示云端封面或同目录海报（附带格式徽标与内存 LRU 缓存），无封面或加密目录严格呈现胶片占位，不触发原视频下载并严守加密隔离。
- **硬件绑定指纹 / 面容解锁保险箱**：安卓手机端支持经系统强生物识别安全封存并快速解锁主密码保险箱，指纹/面容变更或修改关闭主密码时自动失效并平滑回退主密码输入（零明文落盘，零 GMS 依赖）。

### 修复
- **安全加固（WebP 像素上限与主密码防爆破）**：新增纯标准库 WebP 容器头尺寸校验，拦截动画 WebP 与超分辨率图片炸弹；为主密码解锁、校验、修改与关闭接口增加共享失败限流保护（连续 5 次错误临时锁定 60 秒并记录脱敏审计日志）；生物识别解密后的敏感字节在协程取消或异常路径下均确定性清零。
- **平板导航与交互细节打磨**：修复平板双栏下系统返回键跳过「我的」子页直接回首页的问题，跨页跳转保留完整返回层级；挂载告警期间支持临时切换至后台音频条并保留醒目告警角标一键切回；本地挂载高级配置保存失败时在折叠标题栏常驻告警与一键展开/重试入口，并补齐关键按钮 48dp 触控热区。

---

## [v2.29.0] - 2026-12-31

### 优化与新增
- **桌面↔手机扫码默认局域网单码秒传**：打开桌面「扫码同步」弹窗即自动生成局域网低密单码（零多余点击），自动按物理局域网 / Tailscale / 虚拟网卡智能排序并过滤无效 link-local 地址；未检测到私网时自动回退离线二维码直传，同机重扫支持宽限复用防误报已失效。
- **支持 5 项可选附加配置一并同步**：扫码同步新增勾选携带全局代理配置、自建 OAuth 开放平台凭据、多盘合并池、收藏夹目录与媒体播放偏好，全程端到端加密并在接收端自动重封入本地保险箱（电视端严格隔离代理口令与 OAuth 密钥）。
- **离线喷泉码抗漏帧与高对比大码升级**：离线模式升级紧凑信封与系统性优先 LT 喷泉码，任意漏帧靠冗余液滴级联瞬时补齐（完整兼容历史分片码）；桌面二维码升级至 15% 容错整数像素渲染与独立纯白 16px 光学静区，并放大分组展示 6 位临时口令。
- **安卓端 `zxing-cpp` 扫码引擎与光学控制升级**：扫码内核升级为多架构原生 `zxing-cpp`，支持 1080p 高清取景、中心区域低延迟识别、点按对焦、双指捏合与 1x / 1.5x / 2x 变焦档位、暗室拍亮屏曝光补偿、手电筒与分片触觉进度条，并在手机端添加网盘首屏增设扫码入口。

### 修复
- **并发自动挂载与敏感内存安全加固**：多盘并发自动挂载前先串行预分配并预留唯一盘符或 Linux 挂载目录，避免并发挂载拿到同一槽位互相覆盖，且整体超时后不再启动排队挂载任务；同步打包出错时立即擦除已解封敏感明文。
- **桌面弹窗异步防竞态与安卓扫码防死循环**：桌面同步弹窗关闭、切标签或重新生成时自动取消在途请求并即时吊销过期服务端会话端口；安卓喷泉码与历史分片收集器改为按会话 ID 精准暂停锁定并增加单帧长度与总帧数上限保护，彻底杜绝失败后反复提交死循环。

---

## [v2.28.0] - 2026-12-31

### 优化与新增
- **按盘自定义挂载子目录名**：手机端「本地挂载中心」支持修改每个普通网盘的挂载目录名（带一键按网盘名填充与实时路径预览），拦截非法字符、保留名与重名冲突，已挂载网盘热切换后同步生效于 FUSE、本机 WebDAV 与局域网共享。
- **手机端集成局域网 WebDAV 共享开关**：新增同 Wi-Fi 直连卡片，支持选择内网/Tailscale IP 与端口、复制或重置 32 位强口令（默认避开本机 WebDAV 端口），并在根目录自动暴露只读 `SOURCE-CODE.txt` 声明。
- **全局挂载与待重传状态浮条**：非挂载中心页面与非全屏预览时，底部自动显示轻量状态条，汇总当前通道与挂载盘数；存在待重传暂存文件时切换告警样式并置顶提醒，点击直达处理。
- **安全联动关停**：锁定保险箱、一键「断开全部」或点击通知栏「一键断开全部」时，同步关闭局域网 WebDAV 共享监听与通知状态。

---

## [v2.27.0] - 2026-12-31

### 优化与新增
- **安卓端新增「本地挂载中心」双模三通道**：保持原有 4 个底部导航不变，在「首页」快捷区与「我的」主菜单各增设入口，支持一键全部挂载/断开（加密盘默认不勾可手动勾选）、单盘全读写/只读锁定与保险箱锁定自动全盘卸载。
- **免 Root 系统级 SAF 与本机固定 WebDAV**：增强系统文件选择器即时刷新，并新增仅监听本机回环 `127.0.0.1` 的固定端口（默认 `8730`）与加密持久化固定账密 WebDAV 服务，方便 MT 管理器、MixPlorer、Solid Explorer、Kodi、Nova 等长期稳定接入。
- **Root 进阶纯 Go `/dev/fuse` 真本地磁盘挂载**：手机端内置零外部依赖的 FUSE 守护组件（支持 Magisk / KernelSU / APatch 全局命名空间挂载到 `/storage/emulated/0/RockPan`，默认注入虚拟 `.nomedia` 防相册扫描），实现小文件同步直写（`≤16 MB`）、大文件异步入队（`>16 MB`）、断网暂存一键重试、启动自动清理僵死挂载及通知栏「一键断开全部」按钮。

---

## [v2.26.0] - 2026-12-31

### 优化与新增
- **Windows 系统托盘状态摘要与一键自愈**：托盘悬停提示与右键菜单顶部实时展示挂载盘数、传输速度、异常/需重登/即将到期数量及保险箱锁定态，新增「一键全盘断线自愈」与「处理异常 / 即将到期网盘」快捷直达入口。
- **多盘切换效率升级**：新增全局 `Alt+0` 返回全部网盘、`Alt+1`～`Alt+9` 直达常规网盘（`Alt+Shift+1`～`9` 新标签打开）；侧栏与状态栏支持中键新标签打开，网盘达到 4 个及以上时提供侧栏实时筛选；状态栏盘符浮层支持一键切换工作区网盘与单盘挂载。
- **异常与到期网盘快捷处理入口**：侧栏区分在线未挂载、即将到期/降级与连接异常状态，并在异常行直接提供「自愈 / 重登 / 续期」按钮；状态栏点击异常或到期提示可展开快捷处理浮层；命令面板置顶展示异常修复命令并支持 `Shift+Enter` 新标签打开网盘。

---

## [v2.25.0] - 2026-12-31

### 优化与新增
- **Android TV 遥控器焦点动效与海报墙聚光灯**：升级卡片与主按钮的焦点缩放、柔光边框与层级提升，避免焦点边缘被相邻卡片遮挡；影视库海报墙新增固定高度聚光灯预览条并高亮当前片名，进入详情页自动聚焦主播放按钮。
- **按剧集/目录记忆音轨与字幕**：自动记忆非加密目录下选择的音轨、外挂/内封字幕及字幕时间轴偏移，支持在设置中配置全局默认优先音轨、默认优先字幕与一键清除记忆；加密目录严格跳过记忆。
- **播放错误自动重连与分级恢复**：区分网络/直链波动、解码器不支持与登录授权失效；断流时自动执行多级退避重连与直链刷新，失败后提供清晰的「自愈重连 / 外部播放器打开」引导，并新增遥控器上键查看当前画质、音轨与字幕状态。

---

## [v2.24.0] - 2026-12-30

### 优化与修复
- **凭据过期预警与即时重登提醒**：在本地内存中主动评估各网盘会话有效期与使用时长（零凭据透出），在过期前提前提醒续期；检测到授权失效时首次探活即刻预警，无需再等待多轮巡检。
- **直链与视频流断线自愈加固**：扩大底层连接重置、TLS 握手超时与 HTTP/2 断流自动重试覆盖；修复百度网盘下载临时直链返回 403/410 被误判为账号失效的问题；新增新签直链瞬时重试、分块中途断开无缝续传与 HLS 分片自动重连，并将自愈统计纳入诊断面板。
- **一键自愈重连与登录通道稳定性提示**：桌面端与 Android 端新增「一键自愈 / 全盘自愈巡检」，可一键重置空闲连接池、刷新全盘直链缓存并重建异常会话；添加网盘时清晰展示各盘会话稳定性与续期建议，并补充天翼/移动/联通错误归类。

---

## [v2.23.0] - 2026-12-30

### 新增
- **Android TV 客厅影视库海报墙（TV-05）**：新增独立「影视库」导航与首页精选海报栏，支持将非加密网盘目录（或现有常看目录）一键加入影视库并扫描生成 2:3 海报墙，按全部 / 剧集 / 电影与网盘筛选。
- **季集自动分组、本地 `.nfo` 与海报解析**：零外部依赖解析 Kodi/Emby 风格 `.nfo` 简介、评分、年份、类型与主演信息，自动匹配同目录与剧集海报/背景图及 4K/HDR/DV/Atmos 标签，并将分散在不同网盘的同一剧集自动合并为多季详情页。
- **跨盘续播与「下一集待看」**：观看进度与完播状态自动叠加至剧集各季各集；看完某一集后自动合成「下一集待看」卡片，跨网盘也能一键直达下一集。

---

## [v2.22.0] - 2026-12-30

### 新增
- **Android TV 一键加密接收网盘**：TV 端「添加网盘」默认展示「手机 / 电脑一键同步」，生成一次性配对二维码与 6 位数字口令；手机扫码或桌面端输入局域网地址与口令即可免遥控器打字推送普通网盘并自动挂载，电视端严格跳过透明加密盘（Crypt）以守住客厅隐私边界。
- **桌面 ↔ 手机双向网盘互传**：手机端新增「分享本机网盘」，支持将本机网盘生成离线 PIN 加密二维码（或局域网一次性同步码）分享给另一台手机或桌面端；桌面端多端同步弹窗新增「推送到电视」与「从手机导入」标签页。
- **扫码结果页失败单盘原地重挂与分片调速**：手机与桌面端同步结果页对暂未自动挂载成功的网盘提供单盘「重试挂载」与「全部重试挂载」；动态分片二维码支持快（250ms）/ 适中（450ms）/ 慢（700ms）三档轮播速率切换。

---

## [v2.21.0] - 2026-12-30

### 新增
- **桌面端 → 移动端扫码同步挂载网盘**：桌面端「设置 → 跨端与局域网」与工作区工具栏新增「同步到手机」，支持勾选已挂载网盘并生成加密二维码；手机端扫码后自动导入凭证并挂载至本机与系统文件（SAF），脱离电脑即可独立直连云盘。
- **离线 PIN 直传主模式 + 局域网一次性同步备选**：默认采用离线二维码直传（免局域网、零防火墙依赖），载荷自动 `flate` 压缩并以 `Argon2id + AES-256-GCM` 加密，屏幕独立显示必填的 **6 位临时数字 PIN**；凭证较大时自动升级为 Base45 动态分片轮播（`1/N`～`N/N`）。同时提供局域网一次性加密拉取备选模式（HKDF 三子密钥 + 阅后即焚状态机 + 5 次错签自动吊销）。
- **透明加密盘（Crypt）安全opt-in**：桌面发码默认不勾选透明加密网盘并显示标识，仅在用户显式勾选时经端到端密文同步并在手机端硬件保险箱重封。
- **Android 原生相机实时扫码**：集成 CameraX 与 ZXing（Apache-2.0），支持实时单码与动态分片收集、手电筒开关、相册识码、粘贴链接与系统相机 `rockpan://sync-mount` 深链直达；首页顶栏与「我的」中心均提供入口。

---

## [v2.20.0] - 2026-12-30

### 新增
- **MCP 第三方 AI Agent 网盘管理支持**：桌面端与无头核心新增纯 Go 标准库零依赖 MCP 服务（兼容 `2025-03-26` Streamable HTTP 与 `--mcp-stdio` / `rockpan-cli mcp` 桥接），默认关闭并仅监听 `127.0.0.1:8732`（可选明确私网 IP），供 Claude Desktop、Cursor 等客户端安全调用。
- **独立密钥、三级权限与四大安全红线**：提供独立 `rpmcp_` Bearer 密钥（Vault 加密封存并随 `.rpbak` 迁移重封）、`read_only`（默认）/ `read_write` / `full` 三级权限、网盘与本地目录双重白名单（本地默认空=拒绝读写）；永久隔离 Crypt 加密区、永久禁止彻底清空回收站、保险箱锁定时拒绝全部调用（`-32001`）。
- **41 项网盘管理工具与 4 类只读资源**：覆盖浏览检索、文本读写（上限 256 KiB）、新建/重命名/移动/复制、上传下载、跨盘传输、批量重命名与回滚、目录差异对比、查重与空目录扫描清理、软删/还原回收站、分享解析转存、备份/同步/自动规则触发与审计日志查询，以及 `rockpan://drives` / `quotas` / `transfers` / `op-logs` 资源。
- **「AI / MCP 接入」设置面板与文档**：设置页新增开关、运行状态统计、监听地址与 LAN 控制、权限档位、密钥显示/复制/轮换、双重白名单配置及四大客户端一键接入片段，并附带 `docs/MCP.md` 使用指南。

---

## [v2.19.0] - 2026-12-30

### 新增
- **安卓跨盘去重与空目录清理**：支持零下载跨盘重复文件扫描、实时进度与取消、智能保留最新一份并输入 `DELETE` 二次确认清理，同时支持穿透缓存的实盘空目录扫描与安全清理。
- **安卓批量重命名与一键回滚**：在文件页多选操作栏新增「重命名」，支持查找替换（含正则）、前后缀、序号重排、剧集规范化、大小写转换与空格清理的多规则串联预览、冲突阻断执行，以及执行后一键撤销回滚。
- **安卓自动化整理规则**：支持配置本机或云端源目录到目标云盘的复制、移动或加密入箱规则，可按扩展名、正则、文件体积、驻留时间、Cron 周期与仅 Wi-Fi 过滤，并提供预演与立即执行。
- **安卓多盘合并池编排**：支持查看、新建、编辑、启用停用及删除多盘合并池，灵活配置成员网盘根目录、优先级、只读标志与读写分配策略（自动排除整盘加密与临时分享）。
- **安卓 `.rpbak` 加密配置迁移**：通过系统文档选择器零额外权限导出与导入 Argon2id + AES-256-GCM 强加密迁移包，支持跳过或覆盖冲突策略并完整展示恢复汇总。

---

## [v2.18.0] - 2026-12-29

### 新增
- **安卓目录差异对比与正向补齐**：支持在文件页工具栏或「我的」中心发起云端↔云端、本机↔云端、本机↔本机递归对比，按差异类型筛选、一键全选差异项并按冲突策略正向补齐（绝不删除目标端多余文件）。
- **安卓受控三方双向同步**：支持新建与编辑本机↔云盘双向同步规则（排除整盘加密与只读盘），配置冲突策略、删除传播策略、定时 Cron、忽略规则与仅 Wi-Fi 开关；支持先「试运行」预览动作计划、实盘执行报告及逐条冲突裁决（保留双方 / 本地为准 / 云端为准）。
- **安卓单向增量备份中心**：支持「本机 → 云盘」与「云盘 → 云盘」增量备份，内置 `.gitignore` 忽略规则预设与效果预览、摘要校验、定时周期、仅 Wi-Fi 开关、失败明细查看及镜像删除二次输入确认；传输页同步增加直达入口。

---

## [v2.17.0] - 2026-12-29

### 新增
- **安卓云端相册时间轴与拍摄参数查看**：首页和文件页新增「云端相册」入口，支持按天 / 按月聚合浏览明文照片并自动隔离加密目录；看图灯箱新增图片信息面板，可纯内存解析并查看 JPEG EXIF 拍摄参数（不落盘）。
- **安卓局域网 DLNA 投屏与遥控**：支持从视频播放器及文件操作菜单一键扫描局域网电视 / 投影仪并推送媒体（自动匹配外挂字幕），内置播放、暂停、快进快退、进度拖动与停止投屏遥控面板。
- **安卓防误删回收站与云端压缩包在线浏览**：新增双轨回收站（VFS 软删 / 网盘原生），支持筛选、冲突策略还原及受全局删除保护门控的彻底清空；新增 `.zip` / `.tar` / `.tar.gz` / `.tgz` 免整包目录浏览、安全文本 / 图片预览与勾选按需解压至云端目录。
- **安卓跨端配对、高级代理设置、操作日志与版本更新**：「我的」中心新增局域网 `rockpan://pair` 配对（支持深链直达、链接导入与生成二维码）、全局与单盘独立代理路由、单盘场景预设与只读/自动挂载配置、全局云端删除保护开关、操作日志分页筛选与失败一键重试，以及版本更新检查入口。

---

## [v2.16.0] - 2026-12-29

### 新增
- **安卓 TV 字幕外观与时间轴微调**：支持在播放器字幕面板和设置页实时调整字幕字号（小 / 中 / 大 / 特大）、描边（黑色描边 / 柔和阴影 / 无）、颜色（纯白 / 影院黄 / 青白）与背景底色（透明 / 半黑底 / 深黑底），并支持外挂 `.srt` / `.vtt` 字幕 `±0.5s` / `±1.0s` 时间轴偏移与一键归零。
- **安卓 TV 搜索历史**：视频搜索页自动记录最近 12 条去重搜索词，支持遥控器一键重搜、长按删除单条及一键清空历史。
- **安卓 TV 客厅数字 PIN 锁**：设置页支持启用 4～6 位数字 PIN 锁（本机仅保存随机盐与迭代 SHA-256 哈希，零明文存储），可分别控制「启动应用验证」与「设置与网盘管理保护」，并提供「立即锁定」与 5 次输错冷却防误触。
- **安卓 TV 版本更新提醒与扫码下载**：设置页新增版本检测与按电视架构（`arm64-v8a` / `armeabi-v7a`）自动匹配下载二维码，首页发现新版时显示轻量横幅提示（支持忽略指定版本，默认关闭开机自动联网检测）。

---

## [v2.15.0] - 2026-12-29

### 新增
- **WinFsp 挂载驱动一键安装向导**：在「系统体检与诊断」及挂载环境引导弹窗中内置三步安装向导，自动检测本机驱动与 WinGet 环境，支持一键拉起 WinGet 安装或自动下载官方 MSI 安装包，并提供代理开关、复制命令与安装后复检入口。
- **便携版应用内自更新**：桌面端检查更新发现新版本后，支持直接下载官方便携包、执行双重 SHA-256 校验（外部校验清单与压缩包内校验文件）及退出后自动替换重启；若替换过程异常会自动回滚旧版本。
- **脱敏诊断摘要预览与运行态快照**：系统体检页新增「预览摘要」与「复制脱敏摘要」，诊断包新增运行态性能与缓存命中率信息及可读文本摘要，严格过滤所有密钥、代理凭据和完整本地路径。

### 优化
- **命令面板快捷入口**：`Ctrl+K` 命令面板新增直达「检查客户端更新 / 应用内升级」与「系统体检、WinFsp 向导与脱敏诊断」的快捷操作。

---

## [v2.14.2] - 2026-12-29

### 修复
- **修复百度网盘读取目录时因配额探测连接被重置而报错的问题**：启动期配额接口偶发网络抖动或限流时不再阻断打开网盘和浏览目录（登录失效仍会立即提示重新登录）；同时移除报错信息中完全重复的底层错误文本并优化为更清晰的中文提示。

### 优化
- **增强连接中断自动重试与保活稳定性**：为所有只读幂等请求（如目录列表、配额与文件属性查询）新增连接被远端强制重置或意外断开时的自动新建连接重试（最多 2 次），并收紧空闲连接存活时间与启用 TCP 保活探测，降低代理/VPN 或运营商 NAT 丢包导致的偶发报错。

---

## [v2.14.1] - 2026-12-27

### 修复
- **修复 Windows 桌面端双击视频无法播放的问题**：修复内置播放器在视频无外挂字幕或未读取到主题色时因参数校验异常导致播放画面空白的故障，同时修复切换清晰度与自动回退通道后播放器事件失效及零字节元数据流直连代理报错的问题。

### 优化
- **双击即播、编码黑屏自动切换与原生兜底**：双击视频后自动开始播放；遇到 H.265/HEVC 等桌面端内核仅有声音无画面的编码时自动切换至云端流畅或兼容转码通道；即使第三方播放器容器异常也会自动启用原生视频控件兜底播放。

---

## [v2.14.0] - 2026-12-27

### 新增
- **自适应并发调度（AIMD）**：多线程分片下载遇到网盘限流或慢连接看门狗触发时，自动减半并发度并进入冷却避让；连续稳定完成后逐步恢复至上限，多盘同时传输时优先调度健康网盘，并可在传输策略栏实时查看各盘并发水位与退避状态。
- **观影带宽让渡**：内置播放器或本机流代理播放音视频时，自动将后台下载与上传收束至预设上限（512 KB/s、2 MB/s 或 5 MB/s），停止播放 15 秒后自动恢复全速；底部状态栏与传输策略栏同步展示「观影让渡」状态。
- **缓存与播放缓冲预设及实时命中率**：设置页新增「低内存省流 / 均衡推荐 / 4K 影院高缓冲」三档预设，支持动态调整 VFS 分块读缓存上限（32～512 MB）与顺序预读深度（1～6 块），实时展示 VFS 分块与 HLS 分片缓存占用及命中率，并提供一键释放内存缓存（同步接入 `Ctrl+K` 命令面板）。

### 优化
- **本机 HLS 分片预取与播放器自愈**：本机 HLS 代理新增有界 LRU 分片缓存与下一分片自动预取，大幅降低拖动与连播卡顿；内置播放器随缓冲预设动态调整缓冲深度，并在偶发网络或解码异常时自动尝试一次恢复后再回退备用通道。

---

## [v2.13.0] - 2026-12-27

### 新增
- **Windows 资源管理器右键快捷上传**：在设置中一键开启（无需管理员权限），支持对任意文件或文件夹右键选择「使用 RockPan 上传」，自动唤起已有主窗口并选择目标网盘与目录快速入队。
- **主窗口始终置顶与 WebView2 数据隔离**：底部状态栏与系统托盘均提供「主窗口始终置顶」一键切换（自动记忆状态）；WebView2 浏览器缓存独立收敛至应用数据目录并禁止后台降频，保障长时传输与托盘后台响应。
- **批量挂载与状态栏盘符快捷栏**：桌面端网盘总览与底部状态栏新增「全部挂载 / 全部断开」及盘符快捷弹层，可一键在资源管理器打开任意已挂载盘符。

### 优化
- **系统托盘动态菜单与实时速率**：右键托盘支持直达传输队列、一键挂载/断开全部网盘、打开本地数据目录及切换窗口置顶；悬停托盘实时显示当前上下行速率与活跃任务数。
- **桌面布局密度与快捷键体系**：新增「紧凑 / 舒适」显示密度切换（自动记忆），扩充 `Ctrl+1~5`、`Ctrl+B`、`Alt+M`、`Alt+T` 快捷键并升级 `Ctrl+K` 命令面板，直达挂载、密度切换与数据目录等高频操作。

---

## [v2.12.0] - 2026-12-27

### 优化
- **安卓 TV 按架构拆分安装包，下载体积大幅降低 60% 以上**：将电视端独立包拆分为 `arm64-v8a`（64 位 ARM，推荐绝大多数现代电视/盒子）与 `armeabi-v7a`（32 位 ARM，兼容老款 32 位盒子/电视棒，也可在 64 位电视上运行）两个安装包，剔除多余架构的内核与软解库，节省电视存储与下载耗时；手机端仍保留通用包不变。

---

## [v2.11.0] - 2026-12-27

### 新增
- **TV 剧集海报墙与观看进度**：首页「继续观看」与网盘目录默认升级为 16:9 海报网格（支持与列表视图一键切换），自动匹配同目录同名/封面海报并提炼集数与画质标签；卡片与播放器选集栏同步显示总时长、已看进度、剩余时长与「已看完」标记，剧集按自然顺序排列（第 2 集排在第 10 集前）。
- **TV 常看目录排序管理**：首页「常看目录」支持遥控器「排序管理」，可上移、下移、置顶、按名称排序、按网盘分组或移除，并自动同步持久化（不丢失未在电视端展示的收藏项）。
- **TV 开机自动定位上次观看目录**：默认重启后直达上次观看目录并滚动定位到上次观看的视频（首页右上角提供「回到上次目录」快捷键，设置页支持开关与清除记忆）。
- **继续观看增强**：点击「继续观看」自动加载同目录完整选集支持连播，长按可选择打开所在目录或从继续观看移除；播放面板与设置页新增自动连播开关。

### 修复
- **修复安卓端播放偏好保存失败**：修正播放倍速与自动连播开关保存请求方法，使电视端与手机端偏好设置均可正常持久化。

---

## [v2.10.0] - 2026-12-26

### 新增
- **全新独立安卓 TV 客户端（`RockPan TV`）**：专为电视与盒子打造的深色客厅网盘影院，独立安装包（`RockPan-v2.10.0-android-tv.apk`）可与手机端并存，支持电视桌面横幅图标与左侧可折叠导航栏。
- **免遥控器打字登录**：支持百度网盘、天翼云盘、夸克网盘、UC 网盘与联通云盘大屏原生扫码直登；同时提供临时局域网手机扫码上传 `.rpbak` 备份包入口，方便一键导入阿里云盘、移动云盘及 WebDAV 等全部账号。
- **客厅看片首页与隐私保护**：首页提供「继续观看」（带播放进度条）、「常看目录」与「我的网盘」；目录默认仅显示文件夹与视频，并自动隐藏私密加密目录及加密观看记录。
- **遥控器原生播放器**：继承全网盘分块缓存、云端 HLS 与 FFmpeg 软解能力，支持左右键快进退（短按 15 秒、长按加速）、确定键暂停、下键呼出选集/清晰度/音轨/字幕/倍速与外部播放器（Kodi / VLC / Nova）面板、大号描边字幕、自动连播及双击返回防误触。

---

## [v2.9.0] - 2026-12-26

### 新增
- **全网盘视频播放引擎升级**：桌面端内置播放器升级为支持 HLS / FLV / TS 流式播放与画质切换；安卓端新增 HLS 播放与软解扩展，原生支持 MKV、AC3、EAC3、DTS 等常见编码。
- **多清晰度与智能回退**：百度网盘（含扫码与开放平台账号）、阿里云盘及移动云盘支持云端转码清晰度切换；原画加载失败或超时时自动无缝切换云端流或本机兼容模式，并保留当前播放进度。
- **桌面端可选 FFmpeg 兼容封装**：自动探测本机 FFmpeg，并在「设置 → 外部联动」新增自定义路径配置，可将 MKV/AVI 等封装无损重封装为浏览器可播流。
- **安卓端音轨与内封字幕切换**：播放控制条新增清晰度、多音轨及内封/外挂字幕统一菜单。

### 修复
- **修复百度及其他网盘视频无法播放、跳转失效与频繁限流**：代理直连流接入统一分块预读缓存，避免每次拖拽重复解析直链；跨域名重定向保留必要请求头并自动轮询备用镜像节点，补全本机跨域播放头。

---

## [v2.8.0] - 2026-12-26

### 新增
- **Windows 原生桌面壳升级**：单实例防重开并自动唤起已有窗口；高分屏清晰显示与统一品牌图标；原生标题栏随浅色/暗色主题实时同步；恢复任务栏与 Alt+Tab 窗口标题显示。
- **窗口记忆与便捷托盘**：记住窗口位置、尺寸与最大化状态（多屏断开自动回主屏），限制最小窗口尺寸并恢复迷你网速窗形态；新增「设置 → 常规」开机自启（静默驻留托盘）；托盘右键可直接一键打开已挂载盘符并显示实时挂载数量；系统关机/注销时优雅卸载，启动自动挂载改为并发执行。
- **跨协议分块预读缓存与真实空间显示**：WinFsp / FUSE / WebDAV 共享 2 MiB 分块预读缓存，支持并发去重与直链过期自动续期；盘符直接显示网盘真实空间配额，并按挂载场景档自动匹配缓存刷新策略；支持自定义安装目录与 ARM64 版 WinFsp 检测。

### 修复
- **修复盘符读写模式误清空文件**：以读写方式打开已有文件且未截断时不再误清空原内容，只读不写关闭时不再触发无效重传。
- **修复 Office / 压缩包 / 视频边写边改文件头失败**：支持顺序写入中途回跳修改文件头，消除随机写入的二次临时拷贝与多余哈希计算开销，提升大文件读写速度。
- **限制目录缓存内存上限**：防止长期遍历海量目录导致内存持续增长。

---

## [v2.7.2] - 2026-12-26

- **关联提交**：`v2.7.2` 安卓添加网盘与登录体验专项修复。
- **影响范围**：Go 登录会话与安卓目录策略（`core/api/qr_sessions.go`、`core/api/drive_connect_handlers.go`、`core/api/drive_connect_handlers_test.go`）、安卓受控网页登录容器（`android/app/src/main/java/io/rockpan/app/LoginWebViewActivity.kt`）、安卓添加网盘向导与 `.rpbak` 导入（`ApiModels.kt`、`RockPanApiClient.kt`、`AddDriveHelpers.kt`、`AddDriveViewModel.kt`、`AddDriveScreen.kt`、`RockPanApp.kt`、`AddDriveHelpersTest.kt`、`RockPanApiClientTest.kt`）及全端版本同步。`third_party/openlist/` 未做任何修改。
- **回退锚点**：如需回退至上一版本，请检出标签 `v2.7.1`；本次升级不涉及数据库结构变更。

### Fixed
- **修复安卓网页登录刚打开即被判死失效的问题**：`handleScanIPCDeliver` 在 `android_webview_login` 尚未抓到正式会话凭据（仅上报登录前匿名 Cookie）时不再标为 `error`，改为返回 `HTTP 202 Accepted` 并保持会话 `waiting` 持续等待登录完成。
- **修复手机 UA 打开夸克/UC 等网盘被重定向至下载推广页或 `http://` 死链的问题**：`LoginWebViewActivity` 默认启用桌面 Chrome UA（支持一键切换电脑/手机版、页面缩放、刷新与「我已登录」手动检测），自动将合法官方 `http://` 跳转升级为 `https://`，静默拦截唤醒 App Scheme，接管 `window.open`/`target="_blank"` 弹窗，并扩展 `localStorage`/`sessionStorage` 及请求头捕获覆盖。
- **修正百度回调失效与三大运营商“短信登录”误导文案**：安卓端百度首选统一走应用内官方网页登录（不再因开放平台动态回调端口不匹配报错）；天翼默认首选二维码扫码，移动/联通默认首选官方网页免密登录，原「账密 + 短信验证」如实说明需同时填写密码并提供一键切换免密登录入口。
- **修复 OneDrive 世纪互联区域参数错配**：前端传参由 `"china"` 修正为 Go 端识别的 `"cn"`，并在配置拼装层做归一化兜底。

### Added
- **新增「从电脑端一键导入（.rpbak）」快捷入口**：选盘页顶部可直接选择电脑端导出的加密备份包并输入密码，一次恢复全部已登录网盘账号与挂载配置。
- **优化扫码与选盘交互便捷性**：二维码页新增「一键存图并打开 XX App」合流按钮；进入网页登录方式时不再强行弹窗打断选择，百度选网页/扫码时自动隐藏无关的开放平台 OAuth 开发者配置卡。

---

## [v2.7.1] - 2026-12-25

- **关联提交**：`v2.7.1` 热修复提交。
- **影响范围**：SQLite 连接初始化与临时目录保护（`core/store/db.go`、`core/store/store_test.go`）、Android 核心桥临时环境变量兜底（`core/platform/android/bridge.go`、`core/platform/android/android_test.go`、`android/app/src/main/java/io/rockpan/app/core/RockPanNative.kt`）与全端版本同步（`ui/src/api/client.ts`、`android/app/build.gradle.kts`、`ui/scripts/a11y-check.mjs`、`android/app/src/test/java/io/rockpan/app/RockPanApiClientTest.kt`）。`third_party/openlist/` 未做任何修改。
- **回退锚点**：如需回退至上一版本，请检出标签 `v2.7.0`；本次热修复不涉及数据库结构变更，已受影响设备可直接覆盖安装，原数据完整无损。

### Fixed
- **修复安卓真机启动迁移 `009_file_index_is_dir.sql` 触发 SQLite `disk I/O error (6410)`（`SQLITE_IOERR_GETTEMPPATH`）**：
  - `modernc.org/sqlite` 默认将临时文件落盘并探测 `/var/tmp`、`/usr/tmp`、`/tmp` 与 `.`，在 Android 应用沙盒下均不可写，导致需要临时存储的 FTS5 迁移 `009` 启动失败。
  - 落地三层纵深防护：全平台连接启用 `PRAGMA temp_store = MEMORY`；Android 文件库额外指定私有可写目录 `PRAGMA temp_store_directory`；并在 Kotlin 首次加载 `librockpan.so` 前与 Go 启动数据库前预置进程级 `TMPDIR` / `SQLITE_TMPDIR` 指向应用私有缓存目录。

---

## [v2.7.0] - 2026-12-25

- **关联提交**：`2811592`（`A0-00` Compose + M3 骨架与鉴权桥接）、`100a44d`（`A1-01` 保险箱解锁与消费级多盘首页）、`f2bfb02`（`A1-02` 文件浏览器、批量操作与跨盘全局搜索）、`fc2da53`（`A1-03` 看图灯箱、Media3 音视频播放与文档预览）、`4cff246`（`A1-04` 13 盘添加向导与多通道登录联动）、`d788cc4`（`A1-05` 传输队列、限速守卫与相册自动备份）、`a9f6f61`（`A1-06` 我的中心、分享免转存解析、离线缓存与主密码/保活）及本提交（`A1-07` 平板双栏自适应精修、预测返回手势、R8 规则加固与正式升版）。
- **影响范围**：Android 纯原生客户端（`android/app/src/main/java/io/rockpan/app/**`、`android/app/src/test/java/io/rockpan/app/**`、`android/app/src/main/AndroidManifest.xml`、`android/app/proguard-rules.pro`、`android/app/build.gradle.kts`）、Go 本机桥接鉴权契约（`core/platform/android/bridge.go`、`core/api/server.go`）、版本真相源与校验脚本（`ui/src/api/client.ts`、`ui/scripts/a11y-check.mjs`）、文档与决策记录（`DECISIONS.md` `D-024`、`AGENTS.md`、`docs/android-compose-plan.md`、`CHANGELOG.md`、`PROGRESS.md`）。`third_party/openlist/` 未做任何修改。
- **回退锚点**：如需回退至上一稳定版本（WebView 壳安卓端），请检出标签 `v2.6.7` 或前往 Release `v2.6.7` 下载对应平台归档并核对 `SHA256SUMS.txt`；数据库结构未发生变更。

### Added
- **安卓端 100% 纯原生 Jetpack Compose + Material 3 重构（Phase 0 + Phase 1 收官，`D-024`）**：
  - **基建与安全桥接（`2811592`）**：移除 `MainActivity` 中的 WebView（仅保留受控 `LoginWebViewActivity.kt` 用于第三方官方网页登录），接入 SplashScreen / Edge-to-Edge / Compose BOM `2024.09.03` / Material 3 / Coil 3 / Media3 / OkHttp，复用 Go JNI 内核、`RockPanDocumentsProvider` 与后台保活服务；落地 `api_token` + `X-RockPan-Client: android-native` 本机回环鉴权契约及普通/加密双桶私有缩略图缓存（`thumbs_plain` 128 MiB / `thumbs_crypt` 64 MiB）。
  - **保险箱与多盘首页（`100a44d`）**：纯原生 `VaultUnlockScreen`（触感反馈与错误提示）与消费级 `HomeScreen`（多色堆叠总容量卡、四宫格快捷入口、健康预警与活跃传输条、手机单列/平板双列网盘配额卡、一键挂卸载与收藏/最近访问分段列表）。
  - **文件浏览器与跨盘全局搜索（`f2bfb02`）**：`FilesScreen`、`GlobalSearchScreen`、`FolderPickerSheet` 与 `AndroidFileBridge`（64 KiB 流式 multipart 上传与回环安全下载），支持平板侧边栏、缩略图网格/列表记忆、左滑快捷操作、长按多选批量操作、合并池 `sourceDriveId`/`sourcePath` 真实路径解析与删除确认弹窗。
  - **全原生媒体预览与播放（`fc2da53`）**：Coil 3 双指缩放看图灯箱 `ImageLightboxScreen`、Media3 ExoPlayer 视频播放器 `VideoPlayerScreen`（亮度/音量/进度手势、外挂 `.srt`/`.vtt` 字幕、倍速记忆、画中画、横竖屏，加密视频禁存断点）、后台音频服务 `RockPanMediaPlaybackService` 与迷你条/队列面板，以及纯 Compose Markdown/文本在线编辑（含 `409` 冲突确认）与 `PdfRenderer` 临时分页预览（锁箱/清空缓存自动销毁 `pdf_preview/`）。
  - **13 盘完整添加向导（`4cff246`）**：涵盖主力 5 盘与折叠 8 个扩展/自建存储（含 WebDAV 强制 TLS 校验），打通原生二维码保存相册与唤起官方 App、受控 `LoginWebViewActivity`、Chrome Custom Tabs OAuth（`rockpan://oauth-done` 深链与 `ON_RESUME` 复查）、短信/账密/S3/OneDrive/Google `client_secret_*.json` 导入与手动 Token。
  - **传输中心与相册自动备份（`d788cc4`）**：自适应轮询（1.5s/5s）队列管理、`eco`/`normal`/`turbo` 速度档位、仅 Wi-Fi 守卫横幅、单任务与全局限速、删除可选清理 `.part`，以及联动 `PhotoBackupJobService` 的自动相册增量备份与 API 30+/低版本存储权限引导。
  - **「我的」基础中心（`a9f6f61`）**：分享链接免转存解析（ToS 风险确认提直链与 7 天临时挂载）、512 MiB LRU 星标离线缓存（加密目录禁落盘）、Argon2id 主密码开启/修改/关闭/立即锁定、7 大厂商 ROM 后台保活引导、主题/动态取色、SAF 系统文件入口与双桶缓存清理。
- **平板/折叠屏双栏自适应精修与预测返回手势（`A1-07`）**：
  - `TransfersScreen` 在 `Expanded` 宽屏下切换为队列 + 相册备份双栏并排（队列持续自适应轮询）；`ProfileScreen` 切换为 360dp 主列表 + 右侧详情双栏；`AddDriveScreen` 详情表单居中限宽 `680.dp`。
  - `RockPanApp` 增加根级 `BackHandler` 返回首页；`AndroidManifest.xml` 开启 `android:enableOnBackInvokedCallback="true"`，并在 `LoginWebViewActivity`（API 33+）注册/注销 `OnBackInvokedCallback`。

### Changed
- **R8 混淆规则加固与全端版本号统一升至 `v2.7.0`（`A1-07`）**：
  - 在 `android/app/proguard-rules.pro` 增补 `Signature`、`RuntimeVisibleAnnotations`、`AnnotationDefault` 属性及 `RockPanMediaPlaybackService`、`CoreKeepAliveService`、`PhotoBackupJobService`、`RockPanDocumentsProvider` 显式 `-keep` 规则。
  - 同步升级 `APP_RELEASE_VERSION = 'v2.7.0'`、`android/app/build.gradle.kts`（`versionCode = 270`、`versionName = "2.7.0"`）与相关测试桩版本断言。

### Fixed
- **修正 `OneDrive` 品牌映射大小写与多字节 UTF-8 测试桩挂起等细节**（详见 `A1-03`～`A1-06` 记录）：包括 `DriveBranding.kt` 匹配 `"Onedrive"`、Coil 3 `painter.state` 使用 `collectAsState()`、以及 `RockPanApiClientTest` 改为按字节流读取请求体。

---

## [v2.6.7] - 2026-12-24

- **关联提交**：`0daf2bb`（本地挂载磁盘名称乱码与边界处理修复）、`d7a41c3`（手动拖入本地文件夹传输展示与同步中状态修复）、`16b7aba`（按需云端实盘空目录扫描、索引显式 `is_dir` 与清理缓存穿透加固）。
- **影响范围**：跨平台卷标编码与 Windows `MountPoints2` / WinFsp（`core/platform/{volume_name,volume_name_windows,volume_name_other}.go`、`core/platform/windows/{volume_label,manager,winfsp_options,winfsp_host_fuse}.go`、`core/api/{drive_ops_handlers,server,crypt_share_handlers}.go`、`ui/src/components/DriveSettingsSheet.vue`）、本地文件夹拖放上传与进度状态（`core/api/drive_entity_handlers.go`、`ui/src/composables/useLocalUploadQueue.ts` 及相关工作区/传输组件）、Schema v9 索引目录标识与实盘空目录扫描（`core/store/migrations/009_file_index_is_dir.sql`、`core/store/{v21_types,file_index,storage_analytics}.go`、`core/driver/{types,manager}.go`、`core/driver/cloud189/fallback.go`、`core/vfs/{vfs,search}.go`、`core/api/{empty_dir_scan_handlers,p5_router,storage_analytics_handlers,server}.go`、`ui/src/api/p5.ts`、`ui/src/views/DedupeCleanupView.vue`、`ui/scripts/a11y-check.mjs`）。
- **回退锚点**：如需回退至上一稳定版本，请检出标签 `v2.6.6` 或前往 Release `v2.6.6` 下载对应平台归档并核对校验文件；Schema v9 为向后兼容增量迁移，回退前建议导出 `.rpbak` 备份。

### Fixed
- **修复本地挂载磁盘名称乱码与非法/超长边界问题（`0daf2bb`）**：
  - 修正 Windows `MountPoints2` 主键（去掉 `#DavWWWRoot#`）并在连接前预写卷标、卸载/失败时安全清理临时能力令牌键；新增跨平台 `EnsureUTF8VolumeText`（Windows 优先按 GB18030/CP_ACP 还原）、`SanitizeMountVolumeName` 与 `FormatWinFspVolumeLabel`（英文逗号转全角、UTF-16 代理对边界截断 <= 32 码元）；统一前后端卷标校验与 API 兜底清洗，覆盖空串、控制符、零宽/BiDi 不可见符与 `U+FFFD`。
- **修复手动拖入本地文件夹到网盘时的传输展示与目录同步中状态异常（`d7a41c3`）**：
  - 拖入后立即创建传输任务并持续展示源文件夹、文件与子目录进度、总大小、当前文件及扫描/上传/完成/失败状态；预创建目录与文件显式标注同步中并在完成后及时刷新云端目录，覆盖大文件夹、多层子目录与空目录场景。
- **根治空间治理中心空目录清理高误报问题（`16b7aba`）**：
  - 彻底解耦空目录发现与局部 `file_index_fts` 搜索索引（`ComputeStorageAnalytics` 不再从可能未展开或截断的索引猜测空目录，修正 `hasDescendant` 按账号隔离）。
  - 新增 Schema v9（`009_file_index_is_dir.sql`）为 `file_index_fts` 补齐显式 `is_dir` 列，消除带点号目录名误算文件数与 0 字节无后缀文件误判目录的问题。
  - 加固 `handleCleanEmptyDirs`：新增 `driver.PathCacheInvalidator` 与 `VFS.InvalidatePathWithParent`，清理前穿透目标与父目录双层缓存；批量清理超时提升至 10 分钟；实盘 `List` 跳过非空目录时自动回写索引并同步更新最新扫描快照。

### Added
- **按需云端实盘空目录扫描（`16b7aba`）**：
  - 新增异步实盘空目录扫描接口（`POST /api/storage/empty-dirs/scans`、`GET .../latest`、`GET .../{id}`、`POST .../{id}/cancel`），每次枚举前强制穿透缓存实时拉取云端目录，严格遵循「宁漏勿错」并隔离加密保险箱与 `.rockpan_trash`。
  - 支持自底向上识别底层纯空目录（`leaf_empty`）与级联空父目录（`nested_empty`）；前端「空间治理中心 → 空目录清理」升级为选盘、进度条、KPI、只读区分、仅选纯空目录与门控安全清理完整交互。

---

## [v2.6.6] - 2026-12-24

- **关联提交**：`b12077c`（默认下载路径与下载到上一次路径）、`af77a1d`（多盘合并池设为默认打开目录并作为置顶虚拟网盘）、`761db3b` / `3c4caa0` / `7a8ccef` / `ebae32d`（移动端四阶段界面重构、安卓沉浸式壳与全三端回归验收）。
- **影响范围**：下载路径设置（`core/api/download_path_handlers.go`、`core/api/download_path_handlers_test.go`、`core/api/{crypt_share_handlers,migration_handlers,server,vfs_browser_handlers,xfer_handlers}.go`、`ui/src/utils/downloadPath.ts`、`ui/src/components/settings/SettingsExternalPanel.vue`、`ui/src/components/share/ShareExportSheet.vue`、`ui/src/components/transfers/NewTransferTaskSheet.vue`、`ui/src/components/RpContextMenu.vue`、`ui/src/composables/useFileOperations.ts`）、多盘合并池虚拟盘桥接与默认打开目录（`core/api/{union_drive_bridge,union_drive_bridge_test,workspace_default_handlers,drive_entity_handlers,drive_ops_handlers,media_preview_handlers,quick_access_handlers,union_handlers}.go`、`ui/src/components/RpSidebar.vue`、`ui/src/composables/{useInspector,useWorkspaceTabs}.ts`、`ui/src/views/StoragePoolsView.vue`）、移动端设计令牌与全视图重构（`ui/design/tokens.json`、`ui/src/styles/{tokens,base}.css`、`ui/src/utils/haptics.ts`、`ui/src/components/{RpActionSheet,RpSheet,RpTabBar,RpSegmented,RpInsetList,RpSwitch,RpVirtualFileList,GlobalSearchBar,AddDriveSheet}.vue`、`ui/src/components/workspace/{UnifiedRootView,DrivePane}.vue`、`ui/src/views/{DriveWorkspaceView,SettingsView,TransfersBackupView,ShareView}.vue`、`ui/src/App.vue`）、安卓沉浸式壳（`android/app/src/main/java/io/rockpan/app/{MainActivity,LoginWebViewActivity}.kt`）与全三端无障碍校验（`ui/scripts/a11y-check.mjs`）。

### Added
- **支持默认下载路径与下载到上一次路径（`b12077c`）**：
  - 新增下载路径配置接口与前端工具（`download_path_handlers.go`、`downloadPath.ts`），支持在「设置 → 下载与播放」配置默认下载目录与是否自动复用上一次下载路径，并打通文件列表右键菜单（「下载 / 下载到指定目录…」）、分享导出弹窗与新建传输弹窗。
- **多盘合并池设为默认打开目录并作为置顶虚拟网盘接入网盘列表（`af77a1d`）**：
  - 新增 `union_drive_bridge.go` 与 `workspace_default_handlers.go`，合并池创建成功后自动设为默认打开目录，并以独立虚拟网盘形式置顶展示在所有已连接网盘上方，保持与普通网盘一致的入口层级、列表样式与浏览/管理交互。
- **移动端底部操作表单与多级触感反馈（`761db3b`、`3c4caa0`）**：
  - 新增 `RpActionSheet.vue`（支持分组分隔、危险项语义色、禁用原因提示、毛玻璃卡片与独立「取消」底卡，响应 `Escape` 与 `rockpan:back`）与 `ui/src/utils/haptics.ts` 多级触感封装（`light` / `medium` / `confirm` / `reject`）。
- **全三端无障碍与无溢出回归校验（`ebae32d`）**：
  - 扩展 `ui/scripts/a11y-check.mjs` 覆盖桌面（`1280×840`）、平板（`820×1180`，验证安卓宿主宽屏不误锁手机底栏）与手机（`390×844`）浅暗色全部关键页面与交互链路，全量 0 serious/critical 违例、0 横向溢出。

### Changed
- **移动端四阶段界面与交互深度重构（`761db3b`、`3c4caa0`、`7a8ccef`、`ebae32d`）**：
  - **设计令牌与导航弹窗骨架**：在 `ui/design/tokens.json` 新增移动端专有高对比浅色与纯黑暗色语义令牌（`mobile.color.*`）及彩色图标徽章令牌；精简手机端顶栏（移除常驻版本号徽章与状态胶囊）并改为顶部悬浮提示；`RpTabBar` 保持 4 项精简毛玻璃底栏；`RpSheet` 补齐手机端顶部抓手条与下拉关闭手势（保留桌面端无过渡即时响应）。
  - **网盘首页、推入式导航与文件列表**：`UnifiedRootView` 手机端改为内嵌分组首页（位置 / 快捷访问 / 实用工具 6 项）；`DrivePane` 手机端采用单行推入式导航栏与可折叠圆角搜索栏，移除旧胶囊切换条与顶部工具横条；`RpVirtualFileList` 移除手机端常驻复选框，新增左滑快捷操作（下载 / 删除，保留 `24px` 边缘手势死区）、3 列缩略图网格、下拉刷新及 4 等分底部多选操作栏。
  - **次级视图与核心表单**：`SettingsView` 手机端升级为二级推入分组列表并分离独立「关于 RockPan」与版本更新检测页；`TransfersBackupView` 改为 2×2 紧凑总览、全宽分段控制与任务细线性进度条；`ShareView` 新增「剪贴板智能识别」卡片与单列触控布局；`AddDriveSheet` 手机端改为内嵌分组列表与全宽多方式分段切换器；桌面端与平板端结构保持不变。
- **安卓原生壳沉浸式与日夜自适应对齐（`761db3b`、`ebae32d`）**：
  - `MainActivity.kt` 与 `LoginWebViewActivity.kt` 统一启用无标题栏与边缘到边缘（Edge-to-Edge）透明状态栏/导航栏，注入 `--rp-android-safe-*` 四向安全区变量并同步系统深浅色图标外观；补齐 API 26 兼容的 `Build.VERSION_CODES.O_MR1` 保护及 `MainActivity.onConfigurationChanged` 运行期主题与安全区刷新。

### Fixed
- **修复移动端单行操作表单误触多选模式（`3c4caa0`）**：手机端点击文件行 `···` 或长按触发底部操作表单、以及单行复制/剪切时，不再提前写入选中态误隐藏底部 `RpTabBar`。
- **修复移动端暗色主按钮悬停态与浅色警示文本对比度（`3c4caa0`、`7a8ccef`）**：调整 `mobile.color.light.orange-text` 至 `#8A3D00`、`mobile.color.dark.accent` 至 `#005EC4`、`mobile.color.dark.accent-hover` 至 `#004EA3`，确保浅暗色叠层均满足 WCAG AA `4.5:1` 对比度门禁。

### 兼容性与回退指引
- 数据与凭据格式完全兼容 `v2.6.5`，无需数据库迁移；旧数据升级后直接可用，跨大版本降级前建议先导出 `.rpbak` 安全备份。
- 源码回退：`git checkout v2.6.5`（上一稳定发布基线 `d42fb70`）。
- 产物回退：前往 `https://github.com/lcq3327/rockpan/releases/tag/v2.6.5` 下载对应平台归档包。

---

## [v2.6.5] - 2026-12-23

- **关联提交**：`eb00793`（联通扫码与默认根 ID 修复，已真机实测通过）、`970f484`（13 盘统一契约测试、百度默认根路径兜底与 Windows CI 验证）、`70c514e`（新增 `README.md`、校准文档与归档 `PROGRESS.md`）。
- **影响范围**：联通/天翼备用/百度驱动适配（`core/driver/{wopan,cloud189,baidu}`）、连接向导提示文案（`core/api/{qr_sessions,drive_connect_handlers}.go`）、全驱动契约测试（`core/driver/all_drivers_contract_test.go`）、CI 流水线（`.github/workflows/ci-release.yml`）、项目与用户文档（`README.md`、`docs/{DRIVERS,BUILD,OAUTH_SETUP,progress-archive}.md`、`PROGRESS.md`）。

### Fixed
- **修复联通云盘扫码后手机 App 闪退与挂载空目录（`eb00793`）**：
  - 将 `core/driver/wopan/qr_login.go` 的 `woPanQRClientID` 修正为 `pan.wo.cn` 官方 Web/PC 端 `"1001000021"` 并补充 `X-YP-Access-Token` 请求头，同步更新向导扫码提示。
  - 在 `core/driver/wopan/adapter.go` 将空白或 `"/"` 的 `root_folder_id` 兜底归一化为 `"0"`；在 `core/driver/cloud189/adapter.go` 的 `SanitizeBackup` 中将 `189Cloud` 备用驱动默认 `root_folder_id` 兜底归一化为 `"-11"`（保留 `189CloudPC` 家庭云原逻辑）。
- **补齐百度网盘默认 `root_folder_path = "/"` 兜底（`970f484`）**：由 13 盘统一契约测试发现上游 `BaiduNetdisk` 的 `Init()` 不会回填空白 `RootFolderPath`，已在 `core/driver/baidu/adapter.go` 对缺省/空白路径统一归一化为 `"/"`（并对显式子目录做 `stdpath.Clean("/" + ...)` 规范化，OAuth 与 `web_cookie` 双模式通用）。

### Added
- **全 13 盘（15 个适配规范）统一驱动契约回归测试（`970f484`）**：新增 `core/driver/all_drivers_contract_test.go`，统一校验 `LookupAdapter`、`DefaultLinkPolicy`、`FallbackDomains`、非法 JSON/空对象拦截、安全硬锁（`download_api="official"`、`use_online_api=false`、`skip_verification=false`、`tls_insecure_skip_verify=false`、`enable_direct_upload=false`）、默认根目录与 `ResolveRootObj` 及错误映射。
- **补齐 Windows CI 真实测试与冒烟验签（`970f484`）**：`.github/workflows/ci-release.yml` 的 `build-windows-desktop` job 新增 `-tags winfsp -race` 定向单测（`./core/platform/windows/... ./core/gw/...`）以及解压发布包执行 `RockPan.exe --smoke-test`（核验 `EXIT=0`、`RockPan SmokeOK` 与 `GatewayReady=true`）。
- **项目门面文档补齐（`70c514e`）**：新增根目录 `README.md`；校准 `docs/DRIVERS.md`（同步真实 `DefaultLinkPolicy`、双端登录优先级与安全兜底）、`docs/BUILD.md` 与 `docs/OAUTH_SETUP.md`（补齐 OneDrive 与 GitHub Actions Secrets 自动注入），并将 `PROGRESS.md` 早期 21 节记录归档至 `docs/progress-archive.md`。

### 兼容性与回退指引
- 数据与凭据格式完全兼容 `v2.6.4`，无需数据库迁移；旧联通/百度账号重启或重新挂载时将自动通过 `SanitizeAddition` 补齐默认根目录。
- 源码回退：`git checkout v2.6.4`（上一稳定发布基线 `0812084`）。
- 产物回退：前往 `https://github.com/lcq3327/rockpan/releases/tag/v2.6.4` 下载对应平台归档包。

---

## [v2.6.4] - 2026-12-20

- **关联修复提交**：`558a0ad`（同时完整包含 `v2.6.3` 全部 6 项真机体验优化及 Cloudflare Worker 百度 OAuth 注入构建）。
- **影响范围**：传输调度引擎（`core/xfer/engine.go`）、跨盘大文件暂停恢复测试（`core/xfer/cloud_transfer_test.go`）、发布版本元数据（`ui/src/api/client.ts`、`android/app/build.gradle.kts`、`ui/scripts/a11y-check.mjs`）。

### Fixed
- **根治传输任务暂停/恢复并发竞态（修复 `v2.6.3` Tag 发布流水线 `50007065651` 失败根因）**：
  - `core/xfer/engine.go`：将 `entry` 从 `e.running` 移除与 `close(entry.doneCh)` 后移至 worker 最终 SQLite 状态落盘完成之后；在启动置 `running` 前、收尾决定目标状态前与 `Pause` 等待返回后均在 `e.mu` 下复查最新的 `manualPaused` / `netPausedTasks` / `deletingTasks` 状态，并将 `Pause` / `Resume` 等待 `doneCh` 超时统一放宽至 `5s`，彻底消除旧协程迟到将 `"queued"` 覆写回 `"paused"` 导致任务卡死的隐患。
  - `core/xfer/cloud_transfer_test.go`：将 `slowDownloadDriver.delayNanos` 改为 `atomic.Int64` 消除测试数据竞态，并新增 12 轮串行与并发交错暂停/恢复压测 `TestPauseResumeRapidLoopNeverSticksPaused`。

### Added
- **正式发布 `v2.6.3` 累积改进 + Cloudflare Worker 私有 OAuth 构建**：本版为 `v2.6.2` 之后首个全平台正式 Release，统一携带 `v2.6.3` 的双端动态登录优先级、安卓隔离官方网页登录、Google/OneDrive 易用化改造、桌面顶底栏重构、`CHANGELOG.md` 硬门禁，以及仓库新配置的 `ROCKPAN_OAUTH_WORKER_URL`（私有 Cloudflare Worker HTTPS 端点）+ `ROCKPAN_BAIDU_CLIENT_ID` 零私钥云端换码注入。

### 兼容性与回退指引
- 数据与凭据格式完全兼容 `v2.6.2` / `v2.6.3`，无需数据库迁移。
- 源码回退：`git checkout v2.6.2`（前一已发布全绿正式 Release：`fe6a7ba`）；或仅回退本次修复提交：`git revert 558a0ad`。
- 产物回退：前往 `https://github.com/lcq3327/rockpan/releases/tag/v2.6.2` 下载对应平台归档包。

---

## [v2.6.3] - 2026-12-17

- **关联模块提交**：Module 1 `4fd36fd`、Module 2 `50f4561`、Module 3 `8c9213e`
- **影响范围**：双端连接引导与 OAuth 架构（`core/auth`、`core/driver/onedrive`、`core/api`、`deploy/oauth-worker`、`ui/src/api/client.ts`、`AddDriveSheet.vue`）、Android 原生 WebView 登录与相册/App 桥（`MainActivity.kt`、`LoginWebViewActivity.kt`、`AndroidManifest.xml`）、桌面窗口边框与全局底栏（`cmd/rockpan/{main,webview_windows}.go`、`ui/src/App.vue`、`RpSidebar.vue`、`RpStatusBar.vue`、`DrivePane.vue`）、发版与变更记录门禁（`CHANGELOG.md`、`tools/release`、`.githooks/post-commit`、`.github/workflows/ci-release.yml`）。

### Added
- **双端差异化默认登录优先级与全方式切换**：`GET /api/drives/connect/catalog?client=desktop|android` 按设备形态排序连接方式（桌面端默认扫码/网页授权，手机端默认浏览器 OAuth / 应用内隔离官方 HTTPS WebView 登录 / 短信密码，其次扫码与手动凭据），并解除 `manual_token` 的开发者模式锁定，全端支持粘贴 Token/Cookie 或 JSON 兜底及所有可用方式一键切换。
- **安卓隔离官方网页登录与扫码辅助**：新增 `LoginWebViewActivity.kt` 在应用内隔离沙箱中加载网盘官方 HTTPS 登录页并在登录完成后自动捕获回传凭据；扫码页在安卓端新增「保存二维码到相册」与「打开对应网盘 App」快捷按钮。
- **Google Drive & OneDrive 易用化改造**：
  - 扩充 Cloudflare Worker 与构建期私有 OAuth 注入支持 OneDrive（含 `global`/`cn`/`us`/`de` 区域选择，Zero-Secret 源码策略）。
  - 手机/桌面添盘界面支持直接选取导入 Google `client_secret_*.json` 自动填表，并提供 `.rpbak` 备份/设备配对跨端一键迁移引导，降低无电脑操作门槛。
- **全宽底部全局状态栏**：新增 `RpStatusBar.vue`，将原侧栏左下角悬浮网速胶囊搬迁至桌面/平板窗口底部全宽状态栏，集中展示实时上下行速率、活跃任务数、健康预警、挂载环境诊断、已挂载盘数、驱动后端（WinFsp/WebDAV/FUSE）、迷你悬浮窗切换与保险箱锁（手机端保持底部 4 Tab 导航）。
- **发版前变更记录硬门禁**：新增 `CHANGELOG.md` 并在 `tools/release`（`ValidateChangelogEntry` / `--check-changelog` / `--extract-changelog`）、`.githooks/post-commit` 与 GitHub Actions `ci-release.yml`（同时自动拼接 `CHANGELOG.md + patches/SUMMARY.md` 至 GitHub Release 正文）中强制拦截缺漏记录的发版。

### Changed
- **清理桌面顶边框重复标题**：桌面主窗口传入空标题并调用 Win32 `uxtheme!SetWindowThemeAttribute`（`WTNCA_NODRAWCAPTION | WTNCA_NODRAWICON`），移除顶边框内与侧栏 `RockPan + 版本号` 重叠的标题文字与图标，完整保留原生窗口边框、系统托盘版本提示及常规浏览器标签页标题；同时将 `DrivePane.vue` 单栏状态条样式轻量化以适配分屏与全局底栏协同视觉。

### 兼容性与回退指引
- 数据与凭据格式完全兼容 `v2.6.2`，无需数据库迁移；若需快速回退至上一稳定版 `v2.6.2`（提交 `fe6a7ba`）：
  - 源码回退：`git checkout v2.6.2`（或 `git revert --no-commit fe6a7ba..HEAD` 后重新提交）
  - 产物回退：前往 `https://github.com/lcq3327/rockpan/releases/tag/v2.6.2` 下载对应平台归档包。

---

## [v2.6.2] - 2026-12-17

- **基线提交**：`fe6a7ba`
- **影响范围**：Windows 桌面端挂载引擎（`core/platform/windows`）、本地 WebDAV 网关（`core/gw`）、UI 版本治理与诊断面板（`ui/src/api/client.ts`、`SettingsDiagnosticsPanel.vue`）、发版工具与 CI 流水线（`tools/release`、`.github/workflows/ci-release.yml`）。

### Fixed
- 修复 Windows 11 家庭版（26H1）环境下执行 `Start-Service WebClient` 后仍无法挂载本地盘符的问题：
  - 在 `core/gw/server.go` 引入仅限本机回环的随机 128-bit 能力令牌路径 `/dav/<token>/...` 与无状态 `OPTIONS /` 快速探活，彻底绕过 Win11 家庭版 `BasicAuthLevel=1` 对未认证 HTTP 基本认证挂载的拦截，并用 `rawRemotes` 隔离映射命令，避免令牌泄露到回显 `RemoteUNC`。
  - 重构 `core/platform/windows/{manager,volume_label,winfsp_host_*}.go`，精准识别 `WebClient` 缺失/禁用、`MRxDAV` 异常、代理冲突、参数修改未重启服务等 7 类故障，修复修改注册表后未重启服务的失效脚本（合并去重执行 `Restart-Service -Name WebClient -Force`）。
- 修正 CI 与本地桌面端构建中的 `WinFsp` CGO 条件编译漏传问题：桌面端启用 `-tags winfsp` 真实链接 `fuse.h`，`.github/workflows/ci-release.yml` 自动安装 WinFsp SDK 并通过 `tools/release --require-winfsp` 强校验。
- 收敛前端版本常量至单一真相源 `APP_RELEASE_VERSION`，清理诊断面板中的重复版本展示与 `'v2.5.0'` 残留字样。

### 回退指引
- 若 `v2.6.2` 在特定环境存在兼容问题，可回退至上一版本 `v2.6.1`（提交 `111d824`）：
  `git checkout v2.6.1` 或访问 `https://github.com/lcq3327/rockpan/releases/tag/v2.6.1`

---

## [v2.6.1] - 2026-12-17

- **基线提交**：`111d824`
- **影响范围**：传输调度引擎（`core/xfer/engine.go`）与并发单测套件（`core/xfer/xfer_test.go`）。

### Fixed
- 修复 `DeleteTask(ctx, id, true)` 在取消传输协程与删除数据库记录的窗口期内，被兄弟调度器或网络恢复协程误判为可恢复任务从而回写 `queued` 并复活 `.part` 临时文件的竞态缺陷（新增 `deletingTasks` 拦截集合与 `runningEntry.deleted` 状态标记）。
- 修复 `TestMultiChunkSpeedTierConcurrencyAndFallback` 中临时恢复引擎 `eng2` 未先关闭导致双引擎争抢同一 SQLite 任务与 `.part` 重命名报错的测试缺陷，并补充 15 轮并发删除压测 `TestDeleteTaskWithDeleteTempNeverResurrectsPartFile`。

### 回退指引
- 回退至 `v2.6.0`（提交 `0878d8a`）：`git checkout v2.6.0`

---

## [v2.6.0] - 2026-12-17

- **基线提交**：`0878d8a`
- **影响范围**：核心存储与迁移（`008_p6_sync_mobile_nas.sql`、`.rpbak` 迁移包）、双向同步引擎（`core/xfer/sync_engine.go`）、Android 壳与后台相册备份（`PhotoBackupJobService.kt`、`core/vfs/offline_cache.go`）、无头 NAS/Docker 控制台与外链（`cmd/rockpan-core`、`core/api/web_console.go`、`deploy/`）、UI 三大协同面板。

### Added
- **方向 B 三方受控双向同步**：新增增量同步引擎、Dry-Run 预检与冲突副本面板（`SyncPairsPanel.vue`），支持 `.conflict-<dev>-<ts>` 双保留与受控软删回收站联动。
- **方向 D1 Android 自动相册备份与离线缓存**：新增 `JobScheduler` Wi-Fi / 充电后台相册去重备份，及 `512 MiB` 星标文件有界 LRU 离线缓存（遵循 `D-020` 加密目录禁明文落盘）。
- **方向 D2 NAS/Docker 无头 Web 控制台与只读外链**：新增 `--web-console`、`--allowed-hosts`、`--trusted-proxies`（CIDR）、Argon2id 密码与次数限流外链 `/share/{key}` 及 Docker/Nginx/Caddy 部署模板。
- **跨端迁移与全端集成**：`.rpbak` 迁移包全面支持 P6 同步对、相册备份、离线缓存策略与哈希态只读外链，并完成桌面/窄屏全量 Light/Dark 无障碍验收。

### 回退指引
- 回退至 `v2.5.1`（提交 `2cb6c15`）：`git checkout v2.5.1`
