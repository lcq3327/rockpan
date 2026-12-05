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

### D-010 （提议，待确认）OpenList 在线 Token 接口：默认禁用，按账号显式授权
- 日期：2026-12-06
- 状态：proposed —— 需在 M0-03 核实上游实际行为后转为 locked
- 决定：
  1. 全局默认**不使用**任何第三方托管的 token 刷新服务（含 OpenList 在线 API）。shim 中该地址默认为空。
  2. 能自建应用的盘自建：Google 用自己的 OAuth client；百度申请自己的开放平台应用。
  3. 阿里云盘（无资质期间）允许**按账号 opt-in**：首次启用弹确认页，写明“refresh_token 将发送至 <域名>，该服务由第三方运营，可能随时停止”，UI 标“实验性”。opt-in 优先于 Cookie 方案（更稳定）。
  4. `core/guard` 维护出站域名白名单；未授权账号访问该域名直接拒绝，并记录 `err_class`。
- 理由：refresh_token 经第三方服务器，与 vault“凭据不出本机”承诺冲突，且是不可控的外部可用性依赖；但对阿里云盘而言它是比 Cookie 更可靠的过渡方案。
- 影响：D-002 的“Cookie 占位”变为“opt-in 在线 API 优先，Cookie 兜底”。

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
- 风险：facade 方案是否可行由 M0-03 验证；若 hook 点过多（>10 处）需回到本条重议。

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
