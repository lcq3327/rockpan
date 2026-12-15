---
description: 修改网盘驱动或上游补丁时生效。定义与上游 OpenList 的边界。
trigger: glob
globs: "core/driver/**,patches/**"
---

# 驱动边界规则

## 来源

驱动实现来自 **OpenListTeam/OpenList**（AGPL-3.0），通过我们维护的 **fork 仓库 `rockpan` 分支**接入（D-011），在主仓以 submodule 形式出现在 `third_party/openlist/`。锁定的上游 tag 与 fork commit 见 `docs/UPSTREAM.md`。

`core/driver/**` 只是**适配层**：通过 fork 的 facade 包拿到驱动，做错误归类、hook 注入（凭据写回 vault、setting 供给），不放驱动实现。

## 硬约束

1. **`third_party/openlist/**` 在主仓内一律只读。** 不修改、不格式化、不"顺便修个 typo"，也不把其中文件复制到主仓。
2. 确需改上游时，只能在 fork 的 `rockpan` 分支做以下**增量**改动，每次单独开卡、单独 commit：
   - **hook**：可注入的函数变量，默认行为与上游一致（例如凭据持久化、setting 读取）
   - **facade**：非 internal 的导出包，用类型别名暴露所需类型与注册表
   - **禁止**修改 `drivers/**` 下的驱动实现；驱动 bug 优先等上游修复后 merge，紧急情况先开卡并写进 `DECISIONS.md`
   - 被修改的上游文件顶部加 `// Modified by RockPan, <日期>: <改了什么>`（AGPL §5a），`NOTICE` 同步追加一行
3. 驱动层**只做协议转换**，不做业务判断：
   - 限速、重试、熔断、连接预算 → 属于 `core/guard`
   - 缓存 → 属于 `core/vfs`
   - 用户提示 → 属于 `ui`
4. 驱动内部**禁止 `recover()`**。panic 由 `core/guard` 统一兜住并转成 `ErrNotSupported` 或上报。
5. 驱动内部**禁止发起无超时请求**。ctx 由调用方传入，驱动不得自己造 `context.Background()`。
6. 每个驱动必须实现 `toRockErr(err error) error`，把上游错误归到四类（见 `AGENTS.md` §4）。

## 上游同步

- 每月检查一次上游 release（写进日历，**不由 agent 自行决定升级**）
- 同步方式：在 fork 中把新的上游 tag `git merge` 进 `rockpan` 分支（不 rebase，保留历史），解决冲突后跑全量构建，再更新主仓 submodule 指针
- 单个驱动的紧急修复可 `cherry-pick` 上游对应 commit
- 每次同步后用脚本从 fork diff 重新生成 `patches/` 摘要，并更新 `docs/UPSTREAM.md`

## 驱动实现的最小要求

```
List      必选
Link      必选（返回直链，供 302 或中继）
Mkdir     若上游有则保留
Put       若上游有则保留；大文件走 core/xfer 的暂存 + 分片路径，不经 WebDAV
```

未实现的可选接口一律返回 `ErrNotSupported`，**不要返回 `nil, nil`**（会被上层当成成功）。
