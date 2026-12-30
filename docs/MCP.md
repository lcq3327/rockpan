# RockPan MCP 接入指南（v2.20.0）

RockPan 内置零第三方依赖的 MCP（Model Context Protocol `2025-03-26`）服务端，支持 **Streamable HTTP** 与 **stdio 桥接** 两种模式，供 Claude Desktop、Cursor 或任意第三方 AI Agent 安全管理网盘。

## 1. 安全边界（不可覆盖）

1. **默认关闭、默认回环**：默认不监听端口；开启后默认绑定 `127.0.0.1:8732`，如需局域网访问须显式开启 `allow_lan` 并填写具体 RFC1918 私网 IP（严禁通配监听地址）。
2. **独立 Bearer 密钥**：格式 `rpmcp_<64hex>`，经 Vault 加密保存（`.rpbak` 迁移域 #9 `mcp`）；支持 UI 显隐、复制与一键轮换；连续鉴权失败触发滑动窗口 `429` 限流。
3. **永久隔离加密区（D-020 Crypt）**：整盘加密账号及加密子目录在列表、搜索、回收站、扫描与日志中自动隐藏，直接访问返回 `-32003`。
4. **永久禁止不可逆清空回收站**：不注册 `purge_trash`，仅提供软删除 `delete_to_trash`（需 `full` + 全局删除开关）与 `restore_trash`；`run_backup` 拒绝 `mirror` 删除策略；`run_auto_rule` 拒绝 `encrypt_in`。
5. **保险箱锁定联动**：Vault 锁定时拒绝全部 MCP 调用并返回 `-32001`。
6. **双重白名单**：可选限制允许访问的非加密网盘 ID；本地目录白名单默认为空（拒绝所有本地磁盘读写），并始终叠加屏蔽 RockPan 数据库与保险箱密钥目录及符号链接逃逸。

## 2. 权限档位

| 档位 | 允许能力 |
| --- | --- |
| `read_only`（默认） | 浏览、配额、搜索、读取文本（≤256 KiB）、传输与日志查询、批量重命名预览、目录对比、查重/空目录扫描、回收站列表、分享解析、只读资源 |
| `read_write` | 增加建目录、写文本（≤256 KiB）、重命名/移动/复制、上传下载、跨盘复制、传输控制、批量重命名执行与回滚、回收站还原、分享转存 |
| `full` | 增加 `delete_to_trash`、`dedupe_clean`（需 `confirm=true` + `confirm_text="DELETE"`）、`empty_dirs_clean`（需 `confirm=true`）、跨盘 `move`、`run_backup`（禁 `mirror`）、`run_sync_pair`、`run_auto_rule`（禁 `encrypt_in`）；删除类操作同时受全局「云端删除保护开关」控制 |

## 3. 接入方式

### Streamable HTTP（推荐直连）
端点：`http://127.0.0.1:8732/mcp`（需携带 `Authorization: Bearer <ROCKPAN_MCP_TOKEN>`）。

### stdio 桥接（适合 Claude Desktop 等仅支持本地命令的客户端）
- Windows 桌面版（无额外 exe）：`RockPan.exe --mcp-stdio --mcp-url http://127.0.0.1:8732/mcp`（密钥经环境变量 `ROCKPAN_MCP_TOKEN` 传入）
- 无头核心：`rockpan-core --mcp-stdio --mcp-url http://127.0.0.1:8732/mcp`
- CLI 子命令：`rockpan-cli mcp --url http://127.0.0.1:8732/mcp [--token-file <path>]`

### 无头核心环境变量 / CLI 覆盖
| 参数 / 环境变量 | 说明 |
| --- | --- |
| `--mcp-enable` / `ROCKPAN_MCP_ENABLE` | 启用或关闭 MCP 服务 |
| `--mcp-addr` / `ROCKPAN_MCP_ADDR` | 覆盖监听地址（默认 `127.0.0.1:8732`） |
| `--mcp-allow-lan` / `ROCKPAN_MCP_ALLOW_LAN` | 允许绑定具体私网 IP |
| `--mcp-mode` / `ROCKPAN_MCP_MODE` | 覆盖权限档位（`read_only` / `read_write` / `full`） |
| `ROCKPAN_MCP_TOKEN` | 运行期内存注入 Bearer 密钥（不落盘） |

## 4. 只读资源（Resources）
- `rockpan://drives`
- `rockpan://quotas`
- `rockpan://transfers`
- `rockpan://op-logs`

## 5. 审计
所有 MCP 写操作与清理动作均会写入操作日志（`op_type` 前缀 `mcp-`），可在桌面/安卓操作日志或 `list_op_logs` 中追溯。
