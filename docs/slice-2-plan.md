# 切片 2 执行总览（补齐四盘集齐九盘 + WinFsp 大文件写 + 分片备份 + Linux 无头 FUSE）

- **前置里程碑**：切片 1（`M0-01`～`S1-14`）已全部验收闭环，五盘多通道登录与 Windows 本地盘符挂载可用。
- **基线决策**：D-002、D-003、D-008、D-009、D-010、D-011、D-012、D-013、D-014、D-015
- **切片 2 核心目标**：
  1. 横向补齐剩余四个国内主力网盘：**夸克网盘（`Quark`）、UC 网盘（`UC`）、阿里云盘（`AliyundriveOpen`）、迅雷云盘（`Thunder`）**，达成设计方案承诺的 **9 大网盘全集齐**；
  2. 为 Windows 提供可选 **WinFsp 原生文件系统后端**（突破 `WebClient` 4GB 单文件上传协议上限）；
  3. 落地分片上传/单向备份引擎 `core/xfer`、分享免转存/透明加密视图（`core/share` + VFS Crypt）以及 Linux 无头守护进程 + 原生 `FUSE` 挂载。

---

## 卡片总表（6 张卡，粒度 1～2 天）

| 卡号 | 角色 | 工期 | 标题 | 核心白名单 | 前置依赖 |
|---|---|---|---|---|---|
| **S2-01** | `@go`+`@ui` | 1.5d | 夸克网盘（`Quark`）与 UC 网盘（`UC`）适配、页内原生扫码登录与七盘桌面闭环 | `core/driver/quarkuc/**`, `core/api/**`, `cmd/rockpan/**`, `cmd/rockpan-cli/**`, `ui/src/views/AccountsMountsView.vue`, `docs/DRIVERS.md` | S1-14 |
| **S2-02** | `@go`+`@ui` | 1.5d | 阿里云盘（`AliyundriveOpen` 实验性 opt-in）与迅雷云盘（`Thunder`）适配，集齐九大网盘 | `core/driver/aliyundrive/**`, `core/driver/thunder/**`, `core/api/**`, `cmd/rockpan/**`, `cmd/rockpan-cli/**`, `ui/src/views/AccountsMountsView.vue`, `docs/DRIVERS.md` | S2-01 |
| **S2-03** | `@go` | 1.5d | Windows WinFsp 可插拔原生盘符后端（自动探测优先启用，突破 >4GB 写入限制） | `core/platform/windows/**`, `core/vfs/**`, `go.mod` | S2-01 |
| **S2-04** | `@go`+`@ui` | 2d | 分片断点传输与本地→网盘单向备份队列 `core/xfer`（含 `002_xfer.sql` 迁移） | `core/xfer/**`, `core/store/**`, `core/api/**`, `ui/src/**` | S2-02 |
| **S2-05** | `@go`+`@ui` | 1.5d | VFS Crypt 客户端文件名/内容透明加密视图与分享链接免转存 `core/share` | `core/vfs/**`, `core/share/**`, `core/api/**`, `ui/src/**` | S2-02 |
| **S2-06** | `@go` | 1.5d | Linux 无头核心 `cmd/rockpan-core` 与 `core/platform/linux` 原生 FUSE 挂载 | `cmd/rockpan-core/**`, `core/platform/linux/**`, `Makefile` | S2-03 |
