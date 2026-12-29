# RockPan 安卓 TV 版设计方案（客厅网盘影院）

> 状态：已确认（2026-12-26），当前实施阶段：**`TV-04`（`v2.16.0`）**

## 1. 已确认决策

| 维度 | 方案 |
|---|---|
| 打包形态 | 独立 TV 专属 APK（`io.rockpan.tv`，Gradle `:tv` 模块），与手机端 `io.rockpan.app` 可并存 |
| 模块复用 | 抽取 `:core` Android Library 共享模块（保留 `io.rockpan.app.core.RockPanNative` 原生 JNI 包名与 `librockpan.so`） |
| 系统与依赖 | Android TV 8.0+（`minSdk = 26`，`compileSdk = 34`），新增 `androidx.tv:tv-material:1.0.0`（Apache-2.0） |
| 产品定位 | 客厅网盘影院（深色影院主题、5% 过扫描安全区、左侧可折叠 `NavigationDrawer`：首页 / 网盘 / 搜索 / 设置） |
| 账号接入 | 5 大免配置大屏原生扫码（百度 / 天翼 / 夸克 / UC / 联通）+ 临时局域网手机传 `.rpbak` 兜底导入 |
| 隐私隔离 | 默认免密码直进；TV 端直接隐藏所有加密作用域目录，严禁写入继续观看与搜索记录 |
| 发版产物 | GitHub Release 同步产出独立签名 `RockPan-vX.Y.Z-android-tv.apk` 与合规 `.zip` |

## 2. 架构示意

```mermaid
flowchart LR
    CORE[":core 共享库<br/>Go JNI · API Client · Models · Media3 Helpers"]
    APP[":app 手机/平板端<br/>io.rockpan.app"]
    TV[":tv 安卓 TV 端<br/>io.rockpan.tv"]
    GO["Go 内核 librockpan.so<br/>127.0.0.1 回环"]
    PHONE["手机浏览器 (同局域网)<br/>临时一次性令牌 · 5分钟"]

    APP --> CORE
    TV --> CORE
    CORE --> GO
    PHONE -. "上传 .rpbak" .-> TV
```

## 3. 核心界面与遥控器按键映射

- **左侧导航栏**：首页 / 网盘 / 搜索 / 设置，焦点进入内容区自动收起。
- **首页**：继续观看（带进度条）→ 常看目录（复用收藏夹）→ 我的网盘（末尾「+ 添加网盘」）。
- **网盘浏览**：默认仅看文件夹与视频（可切「显示全部」），自动过滤隐藏加密目录，支持固定/取消固定目录到首页。
- **添加网盘**：
  - 5 大原生扫码盘：大屏展示二维码并 2s 轮询状态，自动挂载。
  - 局域网手机导入 `.rpbak`：仅进入页面时绑定具体 RFC1918 私网 IPv4（禁止 `0.0.0.0`），一次性 24B 随机令牌，5 分钟超时或成功后立即销毁。
- **TV 客厅播放器**（继承 `Media3 1.3.1` + HLS + Jellyfin FFmpeg 软解）：
  - `左 / 右`：短按快退/快进 15 秒，长按加速（30s / 60s）
  - `OK / 确定 / 播放暂停`：暂停/播放并显示状态浮层
  - `下键 / 菜单键`：呼出底部面板（选集 / 清晰度 / 音轨 / 字幕 / 倍速与外部播放器）
  - `返回键`：优先收起浮层；播放态双击返回（2 秒内）退出防误触
  - 大号描边字幕（`CaptionStyleCompat` 轮廓 + 0.065 相对字号）、12 秒起播看门狗与报错自动回退、片尾 5 秒倒计时自动连播、外部播放器兜底（Kodi / Nova / VLC）

## 4. 里程碑

- **`TV-01`（`v2.10.0`）**：后端补齐 `GET /api/media/progress/recent` 与 `GET /api/tools/qr-png`；抽离 `:core`；新建独立 `:tv` 模块与全链路功能；补齐单测与 CI 独立产出 TV APK。
- **`TV-02`（`v2.11.0`）**：海报墙、时长与完播标记、常看目录排序管理、开机自动定位上次观看目录。
- **`TV-03`（`v2.12.0`）**：分架构拆分打包（`arm64-v8a` / `armeabi-v7a`）。
- **`TV-04`（`v2.16.0`）**：字幕外观（字号/描边/颜色/底色）与外挂字幕时间轴偏移、搜索历史、可选 4～6 位加盐哈希数字 PIN 锁及 ABI 匹配更新提醒二维码。
