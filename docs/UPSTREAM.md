# UPSTREAM — 上游与 Fork 版本记录

## 当前锁定基线

| 项 | 值 |
|---|---|
| 上游仓库 | `https://github.com/OpenListTeam/OpenList` |
| Fork 仓库（公开） | `https://github.com/lcq3327/OpenList` |
| Fork 分支 | `rockpan` |
| Submodule 路径 | `third_party/openlist`（主仓内**只读**） |
| 锁定 Release Tag | `v4.2.10`（发布于 `2026-11-19T03:27:44Z`） |
| 上游基准 Commit | `7c26f1012c2951441233dce4ef309753fc76165d` |
| 当前 Fork Commit（`rockpan` 分支） | `69fb77238273e2104fd9453ab5c31a124f50f5fc`（+2 处 Hook + `rockpanfacade`，见 `patches/openlist-rockpan.patch`） |
| 许可证 | `AGPL-3.0` |

## 选版时近期 Release 对照（2026-12-06 查询）

| Tag | 发布时间（UTC） | 预发布 | 结论 |
|---|---|---|---|
| `v4.2.10` | 2026-11-19 03:27:44 | 否 | **当前锁定**（最新稳定版） |
| `v4.2.9` | 2026-10-25 05:28:47 | 否 | 备选回退点 |
| `v4.2.8` | 2026-10-24 10:35:20 | 否 | 历史版本 |
| `beta-media` | 2026-03-25 09:55:35 | 是 | 跳过预发布版 |
| `beta` | 2025-11-11 13:59:34 | 是 | 跳过预发布版 |

## 改动与同步规程（见 D-011）

1. `third_party/openlist/` 在 RockPan 主仓内**绝对只读**，禁止直接修改文件或运行 `go mod tidy` / `gofmt`。
2. 确需修改上游时，单独在 `lcq3327/OpenList` 的 `rockpan` 分支提交：
   - 只允许两类增量改动：**hook**（凭据写回、配置注入等函数钩子）与 **facade**（导出所需类型的非 `internal` 包）；
   - **禁止修改 `drivers/**` 驱动实现代码**；
   - 被修改文件顶部须加 `// Modified by RockPan, YYYY-MM-DD: <改动说明>`（AGPL-3.0 §5a），并同步更新主仓 `NOTICE`。
3. 同步上游新版本时：在 fork 仓库将新稳定 tag `git merge` 进 `rockpan` 分支（禁止 rebase），编译验证通过后更新主仓 submodule 指针与本文件。
