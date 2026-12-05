---
id: M0-0X
title: <一句话标题>
status: todo
phase: M0
estimate: 1-2d
owner: "@go"
depends_on: []
---

# M0-0X｜<标题>

## 目标

<一句话。必须是可判定的——"能列出根目录"而不是"实现列表功能"。>

## 白名单

- `path/to/file.go`
- `path/to/dir/`

## 禁止

- `third_party/**`
- <其他需要明确圈出的>

## 要读的先看

- `<相关文件或技能>`

## 步骤

1.
2.
3.

## 验收

```bash
go build ./... && go vet ./...
<具体的验证命令>
```

**判定标准**：
- <可观察的结果 1>
- <可观察的结果 2>

## 交付

- 一个 commit：`feat(<scope>): <卡号> <一句话>`
- walkthrough（改了什么/为什么/验收输出/遗留/风险）
- `PROGRESS.md` 追加一节
