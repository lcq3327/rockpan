# PROGRESS — 项目记忆锚点

> 规则：**每完成一张卡，在文件末尾追加一节**，只写三行——已完成 / 未完成 / 踩的坑。
> 第三行最重要，它是下一轮 agent 最需要的知识。
> 不要在这里贴代码，不要写长文。超过 200 行时把旧内容归档到 `docs/progress-archive.md`。

---

## 当前状态

- 阶段：M0 地基（按 D-008 纵向切片重排中）
- 已完成卡片：3（M0-01, M0-02, M0-03）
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
