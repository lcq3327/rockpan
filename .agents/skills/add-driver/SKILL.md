---
name: add-driver
description: 接入一个新网盘驱动，或重建已损坏的驱动。当用户要求"支持 XX 网盘"、驱动报错需要重写、或上游驱动接口变更需要同步时使用。
---

# 接入一个网盘驱动

## 前置判断（先做这一步，别急着写代码）

1. **上游有没有？** 在 `third_party/openlist/drivers/` 下只读查找同名或近名驱动目录（**严禁复制进主仓**）。
   - 有 → 走「路径 A：通过 OpenList Fork 接入上游驱动」
   - 没有 → 走「路径 B：自研驱动」，并先开一张调研卡评估接口复杂度
2. **这个盘需要什么凭据？** 账号密码 / Cookie / OAuth token / 扫码。
   - 决定 `core/vault` 里该账号的凭据结构体长什么样
3. **有没有硬门槛？** 开放平台资质、企业认证、付费额度。
   - 有门槛的（如阿里云盘），UI 上必须标注"实验性"，并允许用户跳过

## 路径 A：通过 OpenList Fork 接入上游驱动（D-011）

> **红线**：`third_party/openlist/` 在主仓内**严格只读**，严禁将其中的驱动文件复制到主仓，也严禁在主仓内直接修改或格式化其文件（见 `AGENTS.md` §2 第 1 条、`.agents/rules/driver-boundary.md`、`docs/UPSTREAM.md`）。

1. **只读调研上游驱动**：完整阅读 `third_party/openlist/drivers/<name>/*.go`，确认上游注册名（注意大小写）、所需 `Addition` 凭据字段、令牌刷新方式、是否涉及第三方在线 API（须遵守 D-010 默认禁用与传输层拦截）及直链 Header 策略。
2. **按需在 OpenList Fork 提交增量改动**：
   - 若 `third_party/openlist/rockpanfacade` 已导出目标驱动且既有 hook 已覆盖凭据写回与配置注入，则**无需改动上游 fork**；
   - 若确需新增导出或 hook，必须到公开 fork 仓库 `https://github.com/lcq3327/OpenList` 的 `rockpan` 分支单独开卡、单独提交，**仅允许 hook / facade 两类增量改动，严禁修改 `drivers/**` 下的驱动实现**（唯一例外为 `AGENTS.md` §2 第 1 条登记的受控安全补丁白名单）；被改动的上游文件顶部须加 `// Modified by RockPan, YYYY-MM-DD: <改动说明>`（AGPL-3.0 §5a），提交后再由独立同步卡推进主仓 submodule 指针。
3. **在主仓 `core/driver/<name>/` 仅编写适配层**（不放驱动实现）：
   - 实现凭据/设置 hook 注入、配置清洗（`SanitizeAddition`）与账号级代理策略，禁止耦合上游全局状态；
   - 实现 `toRockErr` 错误映射，将上游错误统一归类到四类顶层错误（`ErrTokenExpired`、`ErrRateLimited`、`ErrNotSupported`、`ErrNeedRelogin`）及 `core/errs` 协议态错误码；
   - 通过 `driver.RegisterAdapter(Spec())` 注册到 `core/driver` 全局驱动注册表，并补齐驱动初始化入口与 `core/driver/all_drivers_contract_test.go` 契约测试。
4. **生成补丁摘要与更新合规文档**：
   - 若涉及 fork 增量改动，运行 `go run ./tools/release --sync-patch-summary` 更新 `patches/SUMMARY.md`（及补丁序列），同步更新 `NOTICE` 与 `docs/UPSTREAM.md`。

**接入时不要做的事**：
- 严禁把 `third_party/openlist/` 下的驱动文件复制到 `core/driver/` 再改 import
- 严禁修改 `third_party/openlist/drivers/**` 下的驱动实现（驱动 bug 优先等上游修复后 `git merge` 或 `cherry-pick`）
- 严禁在适配层内部自行 `recover()` 或用 `context.Background()` 直接发起外部请求（交由 `core/guard` 与调用方 `ctx` 统一管控）

## 路径 B：自研驱动

必须实现的最小接口：

```go
type Driver interface {
    Init(ctx context.Context) error
    Drop(ctx context.Context) error
    List(ctx context.Context, dir string) ([]Obj, error)
    Link(ctx context.Context, path string) (Link, error)
}
```

- `Obj`：`Name / Size / IsDir / Modified / ID`（ID 用于秒传与增量，拿不到就留空）
- `Link`：`URL / Header / ExpiresAt`（`ExpiresAt` 用于判断 302 是否还新鲜）

可选接口一律返回 `ErrNotSupported`，**不要返回 nil**。

## 必须写的测试

| 测试 | 断言 |
|---|---|
| `TestList_Root` | 根目录能列出，中文不乱码，emoji 不乱码 |
| `TestList_Pagination` | >100 项时能翻完（这是最容易漏的坑） |
| `TestToRockErr` | 401→ErrNeedRelogin，429→ErrRateLimited，403→ErrTokenExpired，其余→ErrNotSupported |
| `TestLink_Expiry` | 直链带过期时间，过期后重新签发 |

用 `httptest` 打桩，**不要在单测里打真实接口**（会封号、会慢、会不稳定）。真实接口放到 `cmd/rockpan-cli` 手工验证。

## 验收

```bash
go build ./... && go vet ./...
go test ./core/driver/<name>/... -v
go run ./cmd/rockpan-cli list --driver <name> --limit 20
```

输出里必须看到真实文件列表才算打通。

## 收尾

- 更新 `docs/DRIVERS.md`：驱动名 / 凭据类型 / 支持的能力矩阵（List/Link/Put/Mkdir/Move/Delete/秒传）
- 在 `PROGRESS.md` 追加一节，**坑那一行写清这个盘的怪癖**
