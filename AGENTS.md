# RockPan — Agent 工作约定

> 这是本项目**唯一的常驻上下文**。每个 agent 每一轮都会读到这里。
> 只放长期有效的约定。路径相关的细节放 `.agents/rules/`，多步流程放 `.agents/skills/`。
> 本文件**无 frontmatter、始终生效**；与 `GEMINI.md` 冲突时以本文件为准。

---

## 0. 项目一句话

把 9 个国内网盘统一挂成本地文件系统（Windows 盘符 / Linux FUSE / Android SAF）。
内核是 Go 单进程，界面是 Vue3 内嵌 WebView，视觉遵循 Apple HIG。

设计依据：`docs/网盘统一客户端设计方案.md`（v0.9）。执行计划：`docs/开发执行规划.md`（v2.0）。
**二者与 `DECISIONS.md` 冲突时，以 `DECISIONS.md` 为准**（D-001～D-019 已锁定当前及 V2.0/V2.1 演进边界）。

## 1. 技术栈（不得擅自更换）

| 层 | 选型 | 约束 |
|---|---|---|
| 核心 | Go 1.26.4+ | 单一静态二进制；对齐上游 `OpenList/v4` `go.mod` 基线；Windows/Linux 启用 cgo（WebView 需要） |
| 前端 | Vue 3 + TypeScript + Vite | Composition API + `<script setup>`，禁止 Options API |
| 样式 | 自研纯 CSS Tokens + 零外部框架自研 Vue3 组件 | 见 `.agents/rules/ui-tokens.md` |
| 桌面壳 | `github.com/webview/webview_go` | Windows 走 WebView2，Linux 走 WebKitGTK |
| 安卓壳 | Kotlin + Jetpack Compose + Material 3 + JNI（`-buildmode=c-shared`） | 核心编译为 `.so`，纯原生 Compose UI 经本机 `127.0.0.1` HTTP API 复用全部核心逻辑（仅第三方网盘登录保留 `LoginWebViewActivity`，见 D-024） |
| 存储 | SQLite（`modernc.org/sqlite`，纯 Go） | 禁止 cgo 版 sqlite3 |
| 加密 | `golang.org/x/crypto`（Argon2id/BLAKE2b）+ stdlib AES-GCM | 禁止自造密码学 |
| 日志 | `log/slog` + JSON handler | 结构化，字段名统一见 §7 |

## 2. 铁律（违反即回滚该次提交）

1. **`third_party/openlist/` 在主仓内只读。** 它是 OpenList fork（见 D-011）的 submodule。需要改上游时，到 fork 仓库的 `rockpan` 分支单独提交，且只允许 hook / facade 两类增量改动，**不得修改驱动实现本身**（唯一例外：经用户批准的最小化安全补丁白名单仅放行 `drivers/baidu_netdisk/driver.go` 与 `drivers/baidu_netdisk/util.go` 用于百度 HLS 防 SSRF 上下文透传，其余一切 `drivers/` 文件仍严格禁止修改，由 `tools/release` 硬拦截）；主仓再更新 submodule 指针。禁止把上游文件复制进主仓。
2. **每次交付前必须 `go build ./... && go vet ./...` 通过。** 编译不过的代码不算完成。
3. **只改任务卡白名单内的文件。** 白名单外哪怕只差一行标注，也先说明再动。
4. **所有网络请求必须带 `context.Context` 与超时控制（区分元数据与数据流，见 D-013）。** 元数据操作用显式总超时（默认 30s，列表 60s）；大文件上传/下载数据流用空闲超时（Idle Timeout 30s，无字节读写才断），严禁用短总超时掐断正常大文件传输。禁止裸 `http.Get`、禁止 `context.Background()` 直接发起外部请求。
5. **所有驱动调用必须经 `core/guard` 包装**（超时、熔断、panic recover、限速）。
6. **凭据禁止明文落盘、禁止进日志、禁止进 commit。** 只允许存在于 vault 加密块与内存中。
7. **UI 禁止字面颜色值与字面字号**，一律用 tokens 变量（`var(--color-bg)`、`var(--text-body)`）。
8. **新增第三方依赖必须写明理由与许可证**，且不得引入与 AGPL-3.0 不兼容的库（GPLv2-only、许可不明、专有）。GPLv3 / LGPLv3 / MIT / BSD / Apache-2.0 / ISC / MPL-2.0 可用（见 D-009）。
9. **不得粘贴从网上或别的项目找来的代码片段。** 需要参考时，注释注明来源 URL，并确认许可兼容。
10. **不得自行升级 Go 版本、不得跨大版本升级依赖。**
11. **标识符用英文，注释与 UI 文案用中文。** 注释解释"为什么"，不解释"是什么"。
12. **提交信息用 Conventional Commits**，且必须带卡号。
13. **测试分层与并发隔离（D-019）**：默认 `go test` 仅运行离线单测与 `httptest` 模拟桩，严禁访问真实网盘；真实网盘集成测试统一加 `//go:build integration` 标签。多卡并行必须在契约冻结卡合入后使用独立 `git worktree`（最多 3 并发），禁止白名单重叠。

## 3. 目录职责

```
cmd/            入口：rockpan（桌面）、rockpan-cli（调试）、rockpan-core（无头）
core/driver/    驱动适配层：经 fork 的 facade 包接入上游驱动，做错误归类与 hook 注入（不放驱动实现）
core/guard/     超时、熔断、panic 隔离、错误归类
core/vfs/       挂载表、路径解析、Crypt 加密视图
core/gw/        WebDAV 服务端、302 签发、中继代理
core/xfer/      分片传输、断点续传、连接预算、落盘策略
core/vault/     主密码、DEK、凭据加解密
core/store/     SQLite schema 与仓储层
core/platform/  三端适配（windows / linux / android）
core/share/     分享链接解析、免转存
ui/             tokens、组件、视图
android/        Kotlin 壳、JNI 桥、DocumentsProvider
third_party/    OpenList fork 的 submodule，主仓内只读
patches/        fork 相对上游的改动摘要（由脚本从 fork 分支 diff 生成，用于 NOTICE/Release 说明）
docs/           设计文档、卡片、运维手册
```

**三个禁区**：
- `third_party/**` — 只读，改了就是事故
- `ui/dist/**`、`build/**`、`*.pb.go` — 生成物，手改会被下次构建覆盖
- `vendor/**` — 由 `go mod vendor` 管理

## 4. 错误模型（全项目统一）

任何驱动错误最终必须归到这四类之一，不允许裸抛 HTTP 错误或第三方 SDK 错误：

| 错误 | 含义 | 用户可见行为 |
|---|---|---|
| `ErrTokenExpired` | token 过期，可静默刷新 | 后台刷新后重试一次 |
| `ErrRateLimited` | 被限流 | 指数退避 + 显示"稍后重试" |
| `ErrNotSupported` | 该盘不支持此操作（如 4GB 以上 PUT） | 降级或明确提示不支持 |
| `ErrNeedRelogin` | 凭据彻底失效（被踢、Cookie 失效） | 弹出重新登录，暂停该账号的所有任务 |

新增驱动时必须提供这四类的映射函数：`toRockErr(err error) error`。

## 5. 提交与交付

**提交信息格式**
```
feat(core): M1-04 WebDAV PROPFIND 支持 Depth:1
fix(ui): M0.5-03 Switch 暗色态对比度不足
chore: 更新 go.sum
docs: 补充 M2 卡片清单
```

**一次交付 = 一个 commit + 一段效果导向回显（聊天与归档分离）**：
- **后台归档**（`PROGRESS.md`、`CHANGELOG.md`、`HANDOFF.md`、commit message）继续保留完整技术细节（文件、函数、坑、命令结论），供后续 Agent 接手与问题回溯。
- **用户聊天回显**聚焦产品效果，正文禁止逐文件、逐类名、逐函数、逐组件展开实现细节；必须真实执行验证后，按以下固定骨架回复（纯问答/调研/排障按「结论 → 核心依据 → 下一步建议」处理）：

```markdown
**做了什么与达成效果**
<用户/产品视角说明完成了什么、解决了什么问题、达到了什么目的>

**怎么体验 / 验收**
<给出可见变化与操作路径；能出可视化预览或图表时顺手展示；无法本地运行真机时列出真机体验要点>

**风险 / 注意事项**（按需出现：确有限制、风险或遗留时写 1～2 句，无则直接省略）

**下一步建议**
1. **（推荐）<优先动作>** — <预期收益>
2. <备选动作>
3. <备选动作>

---
`验证：<构建/单测通过数与产物指标；仅失败、有风险或追问时展开原始日志>`
`提交：<短哈希 (分支)> · CI：<状态与链接（如有）>`
```

**发版约定（长期生效）**
- **Windows 发布包纯 GUI**：`RockPan-<ver>-windows-amd64.zip` 仅打包桌面端 `RockPan.exe` 与 7 项 AGPL-3.0 合规文档，严禁包含无头或命令行组件（`rockpan-cli.exe` / `rockpan-core.exe`）；Linux 无头包保留 `rockpan-core` + `rockpan-cli`。
- **GitHub Release 发布说明极简原则**：GitHub Release 正文仅输出面向用户的更新内容（新增 / 修复 / 优化要点），严禁拼接 `patches/SUMMARY.md`、关联提交哈希、逐文件影响范围或冗长回退模板；`CHANGELOG.md` 新增版本条目亦以精简用户视角要点为主，具体文件/函数/排障细节统一归档到 `PROGRESS.md` 与 commit message。
- **本地版本更新自动触发 GitHub 发版**：每次在 `main` 升级 `APP_RELEASE_VERSION` 与 Android `versionName`/`versionCode` 并提交后，必须通过 `.githooks/post-commit`（`git config --local core.hooksPath .githooks`）或执行 `go run ./tools/release --publish-github --version vX.Y.Z` 原子推送 `main` 与 `vX.Y.Z` 标签至 `origin`，由 `.github/workflows/ci-release.yml` 自动构建三端产物并发布 GitHub Release（严禁仅停留在本地标签）。
- **推送后免等远端 GitHub 构建**：本地验证通过并推送至远端 GitHub 触发编译/发版流水线后即完成交付回显，不再等待或定时轮询远端 GitHub Actions 构建结果；仅在用户主动要求排查或复查远端流水线时再查询。

## 6. 每次开工的固定动作

第 1～4 步为**开工前内部核对**；目标明确且不涉及高风险操作（删文件、改 `third_party/`、跨白名单改动、新增依赖、改数据库 schema）时直接开工，不再向用户输出白名单清单或停等确认：

1. **读 `HANDOFF.md`**（若存在且非空骨架）。它是上一个会话（可能是另一个账号/模型）留下的半截活，按其中"下一步"第 1 条开始；与 `git log` 冲突时以 git 实际状态为准
2. 读 `PROGRESS.md` 的**最后一节**（这是上下文被压缩后唯一的记忆锚点）
3. 读 `DECISIONS.md` 里与本卡相关的条目
4. 读任务卡 `docs/cards/<卡号>.md`，核对目标、白名单与验收命令
5. 执行期极简免打扰：通过步骤清单反馈进度，构建/测试小错先静默自修；仅在无法自修、超范围或需拍板时中断，按「卡在哪（影响）→ 原因与已尝试 → 需选哪一项」汇报
6. 收尾：真实跑通验收命令 → 更新 `PROGRESS.md`（保留技术细节）→ 重置 `HANDOFF.md` 为骨架 → 一个 commit → 按 §5 效果导向模板回复用户

**中断前必做**：配额将满、要换账号/模型、上下文快压缩时，先跑 `/handoff out` 把进度写进 `HANDOFF.md` 并提交（规则见 `.agents/rules/handoff.md`）。

## 7. 日志与脱敏

- 字段名固定：`account_id`、`driver`、`op`、`path`、`dur_ms`、`err_class`
- 路径只记 basename + 层级深度，不记完整路径（保护隐私）
- 任何 token/cookie/password 字段**必须**经过 `vault.Redact()` 再入日志
- 日志级别：`Info` 只记状态变化，`Debug` 记请求细节，`Error` 记需要人介入的

## 8. 绝对不要做的事

- 在驱动里 `recover()`（交给 guard）
- 在 UI 里 `fetch('http://...')` 直连外部网盘（必须走核心）
- 把 `context.Background()` 传给驱动
- 用 `panic` 做错误处理
- 顺手重构与本卡无关的代码（哪怕你觉得难看不改就难受）
- 未经真实执行验收就声称"已通过"（必须真实执行验证；正常通过时在文末用 1～2 行汇总关键指标，失败或存在风险时再展开报错与日志）
- 修改 `third_party/` 下任何文件
