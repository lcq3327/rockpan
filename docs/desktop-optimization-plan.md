# RockPan 桌面端优化路线图（D-01 ～ D-06）

> **架构原则**：维持轻量 Go + Vue 3 WebView2 单可执行文件方案（参见 `DECISIONS.md` `D-019`），不引入 Wails/Tailwind 或与 AGPL-3.0 冲突的依赖（`D-009`）。`third_party/openlist/` 严格保持只读。

## P0（当前迭代 → 发布 `v2.8.0`）

### D-01 Windows 原生桌面壳基线
- 单实例命名互斥锁（按 `dataDir` 隔离哈希）与二次启动唤醒已有窗口。
- `PerMonitorV2` 高 DPI 感知（进程启动 API + PE 清单双保险）、品牌图标（PE 内嵌 `.ico` + 运行时 RGBA `CreateIconIndirect` 回退 + `DestroyIcon` 释放）与资源版本信息。
- 深浅色原生标题栏随前端主题及系统主题实时同步（`DwmSetWindowAttribute` 20/19）。
- 保留 `WTNCA_NOCAPTION | WTNCA_NODRAWICON` 干净顶栏的同时，恢复任务栏、Alt+Tab 与任务管理器的非空窗口标题（`RockPan` / `RockPan <ver>`）。
- 窗口几何位置与最大化状态持久化（`desktop_window_bounds_v1`），按当前显示器工作区裁剪防止离屏丢失；增加最小尺寸限制（`860×560`）；完善迷你网速窗进出时的位置/尺寸恢复。
- 支持 `--minimized` 静默托盘启动参数与 `HKCU\...\Run` 开机自启注册表项，在设置页提供开关。
- 动态系统托盘菜单（已挂载盘符列表一键在资源管理器打开、实时盘符计数悬停提示、迷你窗/关闭进托盘/开机自启开关）及 `WM_QUERYENDSESSION`/`WM_ENDSESSION` + `SIGINT`/`SIGTERM` 优雅退出。
- 启动期自动挂载改为有界并发（并发上限 4、单挂载 25s 超时、失败仅记警告），避免单盘离线阻塞其余盘符。

### D-02 WinFsp 读写安全与性能
- 修复 `Open` 将 `O_RDWR` 错路由至 `Create()` 导致无 `O_TRUNC` 清空已有文件的问题。
- 修复 `promoteToRandomFileLocked` 在 `curSize > 0` 时返回 `fuseEIO`（影响 Office/ZIP/MP4 写头）。
- `randFile` `Release()` 改为直接通过 `VFS.PutStream` 流式上传，消除二次 `.part` 临时拷贝放大。
- 移除 `core/vfs/staging.go` 中未被消费的 MD5+SHA1+SHA256 三重哈希开销。
- 将分块 LRU + `singleflight` 预读缓存下沉至 `core/vfs`，统一服务 WinFsp/FUSE/WebDAV，并支持直链 401/403/EOF 自动刷新。
- 为 `core/vfs/cache.go` 增加有界 LRU 容量上限并减少不必要的深拷贝。
- 改进 `detectWinFsp()`（注册表 `InstallDir` 与 `winfsp-a64.dll`）、`Statfs` 真实配额报告及按挂载 `Profile` 调优 WinFsp 缓存 TTL。

## P1（已完成 → 发布 `v2.13.0`）

### D-03 Windows 资源管理器与桌面深度集成 ✅
- 资源管理器右键菜单（`HKCU` 免管理员「使用 RockPan 上传」）、`--upload` 单实例 `ipc_inbox` 传递与快捷上传目标选择弹层。
- 动态系统托盘升级（传输队列、一键挂载/断开全部网盘、打开本地数据目录、主窗口始终置顶与实时上下行速率提示）及 WebView2 用户数据目录与防后台降频参数治理。

### D-04 桌面端界面与交互打磨 ✅
- 桌面宽屏紧凑/舒适布局密度、扩充快捷键体系（`Ctrl+1~5`/`Ctrl+B`/`Alt+M`/`Alt+T` 与升级版 `Ctrl+K` 命令面板）、底部状态栏盘符快捷操作弹层/置顶按钮及网盘总览批量挂断控制。

## P2（已完成：`D-05`、`D-06` ✅ → 发布 `v2.15.0`）

### D-05 传输、缓存与媒体播放加速 ✅
- 按挂载点 AIMD 自适应并发调度（限流/慢连接退避与冷却优先调度健康盘）、观影带宽让渡（音视频活跃 15s 内自动限速后台传输）。
- VFS 分块读缓存与本机 HLS 分片 LRU + 下一分片预取缓存热调优、三档缓冲预设（`low_mem` / `balanced` / `cinema`）、实时命中率展示与一键释放，以及内置播放器缓冲对齐与单次自动恢复。

### D-06 分发、自更新与诊断体验 ✅
- WinFsp 三步安装向导（自动检测 `winget` / 官方 MSI 下载并支持代理与复检，挂载引导弹窗与体检页直达）。
- Windows 便携版 `.exe` 应用内自更新（双重 SHA-256 校验、退出后自动替换并同步合规文件、异常自动回滚旧版）。
- 脱敏诊断包升级至 `schema 1.1`（新增可读 `summary.txt` 与 `perf_runtime.json`），支持页面预览与一键复制脱敏摘要。
