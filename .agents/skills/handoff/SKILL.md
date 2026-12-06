---
name: handoff
description: 会话交接。`/handoff out` 把当前未完成的开发进度写成 HANDOFF.md 并提交；`/handoff in` 接手上一轮留下的半截工作。用于额度将满、切换账号或模型、上下文压缩前。
---

# /handoff

跨账号、跨模型、跨会话传递开发进度。规则见 `.agents/rules/handoff.md`，本文件只讲操作。

## /handoff out — 交出进度

触发后按顺序做，**不要询问是否要写，直接写**：

1. 跑一遍验证命令，把真实输出记下来（失败也要如实记，失败是新 agent 的起点信息）
2. 按下面模板**覆盖**写 `HANDOFF.md`
3. `git add -A && git commit -m "chore(handoff): <卡号> <一句话状态>"`
4. 回复用户三行：当前卡号、下一步第一条、commit 短哈希

### 模板

```markdown
# HANDOFF — 会话交接快照

> 覆盖写，不追加。规则见 .agents/rules/handoff.md。

**更新时间**：YYYY-MM-DD HH:mm
**当前卡**：<卡号>  <卡片标题>
**交接原因**：<配额耗尽 / 换账号 / 上下文压缩 / 收工>

## 目标

<一句话，说清这张卡要交付什么>

## 已完成（本轮）

- `路径/文件.go`：新增 `符号名`，实现 xxx
- （文件级的改动，不写过程）

## 下一步（按顺序执行）

1. <第一个动作，可直接执行，含完整命令>
2. …
（最多 5 条，超出的放"后续"并注明卡号）

## 已知问题

- <失败的测试 / 临时绕过 / 环境缺失>

## 验证命令

```powershell
<可直接复制执行的命令>
```

## 上次运行结果

```
<原样贴最后几行输出>
```

## 不要做什么

- <拦住新 agent 的越界动作：白名单外文件、third_party/**、顺手重构>
```

### 自检（写完对照，任一条不满足就重写）

- 行数 ≤ 120
- 每条"下一步"都带文件路径或完整命令
- 没有任何 token / cookie / client_secret / refresh_token
- "上次运行结果"是复制来的真实输出，不是"已通过"
- 已经 commit，`git status` 干净

## /handoff in — 接手

1. 依次读：`HANDOFF.md` → `AGENTS.md` → `docs/cards/<当前卡>.md` → `DECISIONS.md` 里 `related` 列出的条目
2. 看 `git log --oneline -10`，再看 `HANDOFF.md` 里那个 commit 的 `git show --stat`
3. **先跑"验证命令"，确认基线状态**——上一轮的红灯不能当成本轮的新 bug 来查
4. 按下面的格式回复，**等用户确认后再动手**：

```
接手 <卡号>。
基线：验证命令 <通过/失败 N 项，失败的是 xxx>
计划：1. … 2. … 3. …
将改动：<文件清单，必须在卡片白名单内>
需要你确认：<只列真正需要人拍板的，没有就写"无">
```

5. 用户确认后按计划执行，收尾时照 `AGENTS.md` §5 写 walkthrough、追加 `PROGRESS.md`、把卡片置 `done`，最后把 `HANDOFF.md` 重置成骨架并 commit

## 注意

- 接手时**不要**重新探索整个代码库，HANDOFF 里已经写了该看哪里
- 如果发现 `HANDOFF.md` 与 `git log` 不一致（比如声称已完成但没提交），以 git 为准，并把这个偏差写进回复
- 同一个 `HANDOFF.md` 不要连续覆盖两次而不 commit，否则第一轮的进度就丢了