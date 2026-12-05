---
description: 修改 ui/ 目录下任何文件时生效。定义设计令牌与 HIG 落地规则。
trigger: glob
globs: "ui/**"
---

# UI 令牌规则

## 唯一真源

`ui/design/tokens.json` 是唯一真源，`tokens.css` 由脚本生成。**不要手改 `tokens.css`**。

```
ui/design/tokens.json  ──(pnpm gen:tokens)──▶  ui/design/tokens.css
```

## 硬约束

1. **禁止字面颜色值**：不写 `#fff`、`#1C1C1E`、`rgb(...)`、`hsl(...)`。只用 `var(--color-*)`。
2. **禁止字面字号**：不写 `font-size: 17px`。只用 `var(--text-body)` 这类语义令牌。
3. **禁止字面间距**（可选严格）：优先 `var(--space-4)` 而非 `padding: 16px`。
4. **禁止 SF Pro / SF Symbols**：授权不允许打包分发。字体用 Inter + Noto Sans SC，图标用 Lucide。
5. **禁止引入 UI 框架的默认皮肤**。Element Plus / Naive UI 只能借逻辑（虚拟滚动、下拉定位），样式必须重写。

## 平台范式（不能混）

| | Windows | Android |
|---|---|---|
| 导航 | Sidebar（240–280px）+ Toolbar + Inspector | Tab Bar（≤5）+ Large Title |
| 返回 | 左上返回箭头或系统按钮 | 底部 Sheet + 系统返回键 |
| 窗口按钮 | **不画交通灯**，用系统原生按钮（右上） | 无窗口概念 |
| 手势条 | 无 | **不画** iOS 那条横线 |
| 正文 | 14px | 17sp |

## 数值基线

- 间距：4 / 8 / 16 / 24 / 32 / 48（8pt 栅格，4 为半格）
- 圆角：6（小控件）/ 10（输入）/ 12（卡片）/ 16（面板）/ 999（胶囊）
- 动效：反馈 150–200ms，转场 300–350ms，曲线 `cubic-bezier(0.32, 0.72, 0, 1)`
- 触控目标：≥44×44px
- 正文对比度：≥4.5:1
- 材质：`backdrop-filter: blur(20px) saturate(180%)` **只允许**用在 Sidebar / 导航栏 / Sheet / 右键菜单四处

## 必须处理的三种状态

每个组件至少要有：**浅色、暗色、禁用**。列表类还要有 **空态、加载态（Skeleton）、错误态**。

## 无障碍

- `prefers-reduced-motion: reduce` 时所有动效归零（不是变快，是关掉）
- 所有图标按钮必须有 `aria-label`
- 焦点环可见，且用 `--color-focus` 而不是浏览器默认
