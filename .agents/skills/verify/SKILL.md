---
name: verify
description: 跑全套验收门禁（编译、测试、上游边界、凭据泄漏、前端、UI 规范、白名单），输出检查表。用法 /verify
---

# /verify

> **Windows 注意**：下面的命令是 bash 语法，需在 Git Bash 中执行；`-race` 需要 cgo + gcc（MinGW）。
> 待 `tools/verify`（Go 版跨平台门禁）落地后，本 skill 改为只调用 `go run ./tools/verify`。

逐项执行，**每项都贴真实输出**（成功贴一行摘要，失败贴完整错误）。不要因为前面失败就跳过后面——全部跑完再汇总。

## 门禁清单

### 1. 编译

```bash
go build ./...
go vet ./...
```

### 2. 测试

```bash
go test ./core/... -race -count=1
```

`-race` 不能省。并发 bug 只在 race detector 下暴露。

### 3. 上游边界

```bash
git diff --stat third_party/          # 必须为空
git status --porcelain third_party/   # 必须为空
```

### 4. 凭据泄漏

```bash
grep -rnE "(token|cookie|password|secret)\s*[:=]\s*\"[^\"]{12,}\"" \
  --include="*.go" --include="*.ts" --exclude-dir=testdata .
grep -rn "InsecureSkipVerify" --include="*.go" .
grep -rn "0\.0\.0\.0" --include="*.go" core/
```

三条都应为空（测试文件命中需人工判定）。

### 5. 前端

```bash
cd ui && pnpm build
```

### 6. UI 规范

```bash
# 字面色值（tokens 文件本身除外）
grep -rnE "#[0-9a-fA-F]{3,8}\b|rgba?\(" ui/src --include="*.vue" --include="*.css" \
  | grep -v "tokens.css" | grep -v "var(--"

# 字面字号
grep -rnE "font-size:\s*[0-9]+px" ui/src --include="*.vue"
```

都应为空。有命中就说明绕过了 tokens。

### 7. 白名单守门（本次改动是否越界）

```bash
git diff --stat
```

对照当前卡片的**白名单**，逐条核对文件路径。越界的文件列出来，判定是"顺手改"还是"必要改动"。

## 输出格式

```
| # | 检查项 | 结果 | 备注 |
|---|---|---|---|
| 1 | go build | ✅ | 0 error |
| 2 | go test -race | ❌ | core/xfer 2 个用例失败 |
| 3 | 上游边界 | ✅ | 无改动 |
...
```

## 失败时的处置

- **编译/测试失败** → 直接修，修完重跑，不要留到下一卡
- **越界改动** → 报告我，说明为什么不得不改，等我决定是回滚还是放宽白名单
- **凭据泄漏** → 立刻停下来，把命中行贴出来，**不要自动"脱敏"后继续**
- **UI 规范** → 给出文件名与行号，说明该用哪个 token

## 禁止

- 为了让检查通过而修改检查命令
- 注释掉失败的测试
- 在报告里写"其余正常"而不列具体项
