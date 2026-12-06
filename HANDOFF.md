# HANDOFF — 会话交接快照

> 覆盖写，不追加。规则见 `.agents/rules/handoff.md`，操作见 `.agents/skills/handoff/SKILL.md`。

**更新时间**：2026-12-06 17:30
**当前卡**：S1-10 百度网盘与谷歌云盘适配 + 账号级独立代理验证
**交接原因**：切换模型/会话（服务重启后接续）

## 目标

完成 `BaiduNetdisk`（锁死 `download_api=official`、UA 透传、`LinkPreferProxy`）与 `GoogleDrive`（自建 OAuth2、`LinkMustProxy`、账号级独立代理）适配，并以单测证明 Google 走代理、国内盘直连。

## 已完成（本轮）

- `main` 最新卡提交：`b4521f3` S1-09（天翼主备双驱动）已提交
- `core/driver/baidu/adapter.go`：`Spec`（`LinkPreferProxy`）、`SanitizeAddition`（无条件覆写 `download_api=official`；未 opt-in 清空 `use_online_api`/`api_url_address`；缺 `client_id`/`client_secret` 拒绝）、`BuildAuthorizeURL`、`ExchangeAuthCode`、`toRockErr`（errno 111/20016/20017→TokenExpired，-6/invalid_grant→NeedRelogin，31034/31045/31326→RateLimited，-9→NotFound，-8→AlreadyExists，-10→Quota，空文件→NotSupported）
- `core/driver/baidu/adapter_test.go`：crack/crack_video 洗白、`api.oplist.org` 拦截、错误映射三组单测（**编译失败，见已知问题**）
- `core/driver/gdrive/adapter.go`：`Spec`（`LinkMustProxy` + `FallbackDomains` googleapis.com/google.com）、`SanitizeAddition`、`GeneratePKCE`、`BuildAuthorizeURL`、`ExchangeAuthCode`（经账号代理）、`toRockErr`（含 Google Docs 原生文档→NotSupported）
- `core/driver/gdrive/proxy_check.go`：`CheckProxy` / `CheckProxyTarget`（5s 硬超时）
- `core/driver/gdrive/adapter_test.go`：独立代理隔离单测 `TestPerAccountProxyIsolation`（**PASS**）
- 以上 5 个文件均未提交，本次 handoff commit 一并入库

## 下一步（按顺序执行）

1. 修 `core/driver/baidu/adapter_test.go` 第 48 行：标准库没有 `http.RoundTripperFunc`，在测试文件内自定义 `type rtFunc func(*http.Request) (*http.Response, error)` 并实现 `RoundTrip`，再跑：
   `E:\Dev\go\bin\go.exe test ./core/driver/baidu/... ./core/driver/gdrive/... -v -count=1`
2. `cmd/rockpan-cli/main.go`：`registerAdapters()` 增加 `baidu.Register()`、`gdrive.Register()`（注册入口在这里，`core/driver/registry_slice1.go` 只放标记，无需改）
3. `cmd/rockpan-cli/main.go`：新增 `proxy-check <proxy_url>` 子命令（调 `gdrive.CheckProxy`）与 `oauth <baidu|gdrive> --client-id ... --redirect-port 0` 本地回环助手（client_secret 从 stdin 读，换到的 token 直接 `vault.SealCredential` 落库，不打印）
4. 跑下方三条验证命令，全部通过
5. `docs/cards/S1-10.md` 置 `status: done`，`PROGRESS.md` 追加 S1-10 一节并把完成数改为 13，`HANDOFF.md` 重置骨架，提交 `feat(driver): S1-10 适配百度网盘与谷歌云盘并验证账号级独立代理`

后续：S1-11（VFS + 鉴权 WebDAV 网关 + `net use` 挂载，注意 x/net/webdav `PROPFIND` N+1 陷阱，FileInfo 须实现 `ETag`/`ContentType`）、S1-12（UI + 桌面壳；本机无 gcc，`webview_go` 需 cgo，需先评估纯 Go 方案或标阻塞）。

## 已知问题

- `baidu` 测试包编译失败：`undefined: http.RoundTripperFunc`
- Go 在 `E:\Dev\go\bin\go.exe`（go1.27.4），不在 PATH；沙盒内拒绝访问，需 `BypassSandbox`，且仅 `run/test/build/get` 子命令已获批，勿调用 `go doc`/`go mod`
- 本机无 gcc：`tools/verify` 自动降级去掉 `-race`
- fork `rockpan` 分支尚未 push 到 `lcq3327/OpenList`（需用户 `gh auth login`），不阻塞

## 验证命令

```powershell
E:\Dev\go\bin\go.exe test ./core/driver/baidu/... ./core/driver/gdrive/... -v -count=1
E:\Dev\go\bin\go.exe build -o build/rockpan-cli.exe ./cmd/rockpan-cli
E:\Dev\go\bin\go.exe run ./tools/verify --whitelist "core/driver/baidu,core/driver/gdrive,core/driver/registry_slice1.go,cmd/rockpan-cli,PROGRESS.md,docs/cards/S1-10.md"
```

## 上次运行结果

```
# github.com/lcq3327/rockpan/core/driver/baidu [github.com/lcq3327/rockpan/core/driver/baidu.test]
core\driver\baidu\adapter_test.go:48:39: undefined: http.RoundTripperFunc
FAIL	github.com/lcq3327/rockpan/core/driver/baidu [build failed]
ok  	github.com/lcq3327/rockpan/core/driver/gdrive	2.228s
FAIL
```

## 不要做什么

- 不改 `third_party/**`，不复制上游驱动代码进主仓
- 不放行百度 `"crack"` / `"crack_video"`；不默认启用 `api.oplist.org`（D-010）
- 不改 `core/driver/manager.go`、`transport.go`、`core/guard` 等白名单外文件
- 不动 `ui/**`；不在日志/输出中打印 refresh_token、client_secret
- 不声称"已测试通过"而不贴真实输出
