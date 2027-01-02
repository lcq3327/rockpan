---
name: verify
description: 跑全套验收门禁（编译、测试、上游边界、凭据泄漏、前端、UI 规范、白名单），输出检查表。用法 /verify
---

# /verify

使用跨平台纯 Go 门禁工具 `tools/verify` 执行全套检查，**必须真实执行全部 6 项检查**（禁止未经真实执行即声称“已通过”）。工具会完整跑完所有检查项后再统一汇总退出码，不会因某一项失败而跳过后续检查。

**输出与归档规则（对齐 `AGENTS.md` §5 与 `GEMINI.md`）**：
- **正常全绿**：仅在聊天回复文末用 1～2 行汇总关键指标（编译/测试/门禁通过结论），完整检查输出记录在 `PROGRESS.md`。
- **失败、存在风险或用户追问**：在聊天回复中完整展开原始命令输出与失败详情。

## 执行命令（Windows PowerShell / Linux bash 通用）

```powershell
# 常规任务卡验收（传入当前卡片声明的白名单，逗号分隔）
go run ./tools/verify --whitelist "core/foo,docs/cards/S1-XX.md,PROGRESS.md"

# 全仓随时自检（不限定白名单）
go run ./tools/verify

# 仅限推进 third_party/openlist submodule 指针的同步卡（如 S1-02）
go run ./tools/verify --allow-third-party-pointer --whitelist "..."
```

> 若当前终端尚未刷新 `PATH`，在 Windows 上可直接将 `go` 替换为本机 `go.exe` 绝对路径（如 `E:\Dev\go\bin\go.exe`）。

## 6 项门禁内容

1. **`go build & go vet`**：全仓编译与静态分析（`./...`）零错误。
2. **`go test`**：自动执行 `./tools/...` 与 `./core/...` 单元测试（`-count=1`；若本机检测到 `gcc` 自动开启 `-race`，否则在备注中显式提示降级）。
3. **上游边界（`third_party`）**：校验 `third_party/openlist` 工作区零未提交改动，且在未传 `--allow-third-party-pointer` 时禁止 gitlink 指针漂移。
4. **凭据与安全扫描**：扫描全仓硬编码 `token/cookie/password/secret/api_key`、GitHub PAT、`InsecureSkipVerify: true` 以及 `core/`、`cmd/` 下监听 `0.0.0.0`。
5. **前端构建与 UI 规范**：当 `ui/` 存在时扫描 `ui/src` 下除 `tokens.css` 外的字面色值（`#xxx`、`rgb()`）与字面 `px` 字号，并执行 `pnpm build`（配置了 `test:a11y` 脚本时 `tools/verify` 还会执行无障碍对比度与 ARIA 校验，可用 `--skip-ui` / `--skip-a11y` 控制）。
6. **白名单守门**：核对 `git status --porcelain -uall` 全部改动文件是否均落在 `--whitelist` 范围内。

## 失败时的处置

- **编译/测试失败** → 直接修复并重跑，不留到下一张卡。
- **越界改动** → 停止提交，列出越界文件并说明原因，等待用户决定回滚还是放宽白名单。
- **凭据泄漏** → 立即停止并贴出命中位置，**禁止自动静默掩盖后继续**。
- **UI 规范违规** → 给出文件名与行号，替换为对应 `var(--...)` 设计令牌。

## 禁止

- 为了让门禁通过而篡改或弱化 `tools/verify` 规则
- 注释掉失败的测试
- 未经真实执行门禁就声称“已通过”或笼统写“其余正常”；出现失败、风险或用户追问时禁止省略原始命令输出
