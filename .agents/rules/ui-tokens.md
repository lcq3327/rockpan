---
description: 修改 ui/ 目录下任何文件时生效。定义设计令牌与 HIG 落地规则。
trigger: glob
globs: "ui/**"
---

# UI 令牌与 Apple 三端 HIG 规则

## 唯一真源

`ui/design/tokens.json` 是唯一真源，`ui/src/styles/tokens.css` 由脚本生成。**不要手改 `tokens.css`**。

```
ui/design/tokens.json  ──(pnpm --dir ui run gen:tokens)──▶  ui/src/styles/tokens.css
```

## 硬约束

1. **禁止字面颜色值**：不写 `#fff`、`#1C1C1E`、`rgb(...)`、`hsl(...)`。只用 `var(--color-*)`。
2. **禁止字面字号**：不写 `font-size: 17px`。只用 `var(--text-body)` 等 `rem` 语义令牌。
3. **禁止字面间距**（可选严格）：优先 `var(--space-4)` 而非 `padding: 16px`。
4. **禁止 SF Pro / SF Symbols 与苹果注册商标**：授权不允许打包分发 SF 资产；字体用 Inter + Noto Sans SC（woff2 子集 < 3MB），图标用 Lucide（stroke-width 1.5）。**对外 UI 文案严禁出现 Apple、Finder / 访达、iCloud、macOS、iOS、iPadOS 等商标**（如统一用“桌面文件工作区”“三栏文件管家”）。
5. **禁止引入外部 UI 框架样式**：保持零外部 UI 框架自研 Vue3 组件与纯 CSS Tokens。
6. **区分 Fill 色与 Accessible Text 色**：分组标题、次要状态文字与文本链接禁止使用 0.30 低透明色，须使用对比度 ≥ 4.5:1 的文本色令牌（如 `--color-label-group`、`--color-accent-text`、`--color-green-text`）。
7. **数字等宽与中间省略**：速率、文件大小、倒计时启用 `font-variant-numeric: tabular-nums`；长文件名采用中间省略以保留扩展名。

## 三端范式（桌面 / 平板 / 手机不得错配）

> 禁止用 `isAndroidHost` 将宽屏平板锁死在手机底部 TabBar；应按视口宽度与指针精度自适应三端。

| | 桌面端（macOS 范式，`≥960px`） | 平板/折叠屏（iPadOS 范式，`768px–1179px`） | 手机竖屏（iOS 范式，`<768px`） |
|---|---|---|---|
| 导航 | Sidebar（220–260px）+ Toolbar + 按需 Inspector | 可折叠/浮层侧栏 + 顶部导航栏 | 底部 Tab Bar（**4 项**，上限 ≤ 5）+ Large Title |
| 返回/手势 | 面包屑 + `Alt+←/→` + `Space` 快览 | 触控 + 外接键盘快捷键 | 底部 Sheet + 系统手势（适配四向 `safe-area-inset-*`） |
| 窗口/手势装饰 | **不画红黄绿交通灯**，用系统原生按钮 | 不适用 | **不画** iOS 底部返回手势横线 |
| 正文基准 | `14px`（`0.875rem`） | `15–17px` 触控友好 | `17sp`（`1.0625rem`） |

## 数值基线

- 间距：4 / 8 / 12 / 16 / 24 / 32 / 48（8pt 栅格）
- 圆角：6（小控件）/ 10（输入）/ 12（卡片）/ 16（面板）/ 999（胶囊）
- 动效：反馈 160ms，状态 220ms，面板 320ms，曲线 `cubic-bezier(0.32, 0.72, 0, 1)`
- 触控目标：≥44×44px（Android 推荐 48dp）
- 正文对比度：≥4.5:1（大字/图标 ≥3:1）
- 材质：`backdrop-filter: blur(20px) saturate(180%)` **只允许**用在 Sidebar / 导航栏 / Sheet / ContextMenu 四处

## 必须处理的完整状态与无障碍

- 每个组件至少支持：**浅色、暗色、高对比度（`prefers-contrast: more`）、禁用**；列表类须有 **空态、加载态（Skeleton >300ms）、错误态**。
- `prefers-reduced-motion: reduce` 时所有动效归零；`prefers-reduced-transparency: reduce` 时毛玻璃退化为实色底。
- 破坏性确认弹窗禁用模糊“确定”文案，必须写明确动词，且默认焦点落在「取消」。
- 所有图标按钮必须有 `aria-label`；焦点环可见且用 `--color-focus`；`@axe-core/cli` 校验 0 违例。
