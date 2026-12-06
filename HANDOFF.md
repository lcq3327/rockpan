# HANDOFF — 会话交接快照

> 覆盖写，不追加。规则见 .agents/rules/handoff.md。

**更新时间**：2026-12-06 23:03
**当前卡**：S2-05  VFS Crypt 客户端文件名/内容透明加密视图与分享链接免转存 core/share
**交接原因**：按用户“每完成一步即 handoff out”节奏，已完成提交 `S2-04`（`9d8bb68`，断点续传引擎与本地→网盘单向备份队列），现交接进入 `S2-05`

## 目标

在不改数据库 schema、不引新依赖的前提下，落地 `core/vfs` 客户端透明加密视图（Argon2id/BLAKE2b + 64KB 分块 AES-256-GCM Range 可寻址）与 `core/share` 分享链接解析、临时只读挂载及夸克/UC 知情同意免转存直链，并接入桌面 HIG 界面。

## 已完成（本轮）

- `core/store/{migrations/002_xfer.sql,xfer.go,store_test.go}`：落地 Schema v2 断点分片与单向备份仓储及级联删除单测（`9d8bb68`）
- `core/xfer/{engine.go,backup.go,xfer_test.go}`：落地并发预算池、`.part` Range 断点续传、30s 空闲超时流控与单向增量扫描引擎（`9d8bb68`）
- `core/api/{xfer_handlers.go,server.go,server_test.go}`、`cmd/rockpan/main.go`、`ui/src/views/TransfersBackupView.vue`：打通桌面端“断点传输与备份”视图并重编通过冒烟测试（`9d8bb68`）
- `docs/cards/S2-05.md`：已创建 `S2-05` 任务卡、白名单与验收标准（无需新增依赖或改库表）

## 下一步（按顺序执行）

1. 先跑下方验证命令确认基线全绿，阅读 `core/vfs/vfs.go`、`core/driver/quarkuc/` 与 `docs/cards/S2-05.md`。
2. 新建 `core/vfs/crypt.go` 与 `core/vfs/crypt_test.go`：用 `golang.org/x/crypto`（Argon2id + BLAKE2b）与 stdlib `AES-256-GCM` 实现 `CryptDriver`（包装任意 `driver.FSDriver`，加密文件名 + 64KB 分块 AEAD 内容流并支持任意偏移 `Range` 寻址读，挂载加密口令通过 `Vault.EncryptCredential` 以虚拟键 `crypt:<mount_id>` 密文保存，配置元数据存 `pref`）。
3. 新建 `core/share/{share.go,quarkuc_share.go,share_test.go}`：实现分享域名识别矩阵、夸克/UC 分享口令换 `stoken` 与文件树枚举、临时只读 VFS 挂载（7 天过期清理）、知情同意开关（`pref` 默认关闭）门控下的免转存直链 / `curl` / `aria2c` 导出及一键投递 `core/xfer`。
4. 新建 `core/api/crypt_share_handlers.go` 并在 `core/api/server.go`、`cmd/rockpan/main.go` 挂载启动恢复；新建 `ui/src/views/CryptShareView.vue` 接入 `RpSidebar.vue`、`App.vue` 与 `AccountsMountsView.vue`（保持 0 字面色值/字号）。
5. 运行 `S2-05.md` 验收命令重编 `build/RockPan.exe` 并跑隔离 `--smoke-test`，全绿后置 `S2-05.md` 为 `done`、更新 `PROGRESS.md`、重置 `HANDOFF.md` 为骨架并提交。

## 已知问题

- 免转存直链涉及网盘服务条款灰色地带（设计方案 §21.8 红线）：必须默认关闭，首次开启需用户在 UI 显式确认风险并仅限调用本机已登录自有夸克/UC 账号 Cookie，严禁内置任何公共账号或分享搜索聚合。
- 运行 `--smoke-test` 时请附带 `--gw-addr 127.0.0.1:0 --data-dir C:\Users\Peng\AppData\Local\Temp\rp-smoke-s205`，避免与宿主机运行实例冲突。

## 验证命令

```powershell
E:\Dev\go\bin\go.exe run ./tools/verify --whitelist "docs/cards/S2-05.md,HANDOFF.md"
```

## 上次运行结果

```
| # | 检查项 | 结果 | 备注 |
|---|---|---|---|
| 1 | go build & go vet | ✅ PASS | 0 error |
| 2 | go test | ✅ PASS | 通过 (./tools/..., ./core/...) [-race] |
| 3 | 上游边界 (third_party) | ✅ PASS | 无改动 |
| 4 | 凭据与安全扫描 | ✅ PASS | 0 命中（凭据/PAT/TLS/0.0.0.0） |
| 5 | 前端构建与 UI 规范 | ✅ PASS | pnpm build 通过，0 字面色值/字号 |
| 6 | 白名单守门 | ✅ PASS | 2 个改动文件全部在白名单内 |
```

## 不要做什么

- 严禁修改 `third_party/openlist/**`
- 严禁自造密码学原语或将加密挂载口令明文写入 SQLite / 日志
- 严禁在 `ui/src/**`（除 `tokens.css`）写入任何 `#xxx`、`rgb()`、`rgba()` 或 `px` 字号
