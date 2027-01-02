# OpenList Fork 相对上游改动摘要（AGPL-3.0 §5 修改记录）

> 本文件由 `go run ./tools/release --sync-patch-summary` 从 `third_party/openlist` 分支 diff 自动生成。

## 1. 溯源基线

- **上游仓库**：https://github.com/OpenListTeam/OpenList
- **锁定稳定版本**：`v4.2.10`（commit `7c26f1012c2951441233dce4ef309753fc76165d`）
- **公开 Fork 仓库**：https://github.com/lcq3327/OpenList（分支 `rockpan`，当前 HEAD `7b1032564244b3038058fed015ceaf969fa0c93f`）
- **完整补丁文件**：`patches/openlist-rockpan.patch`（SHA256: `eed909816b247733a7cc1ae6f1c1e9e3d84d3899b1a4ec7d169e727099d2c6d5`）
- **变更规模统计**：`8 files changed, 664 insertions(+), 51 deletions(-)`

## 2. 增量提交记录

```text
7b10325 fix(rockpan): propagate ctx in baidu_netdisk and inject CheckRedirect in rockpanfacade
69fb772 feat(rockpan): S1-02 add storage/setting hooks and rockpanfacade package
```

## 3. 逐文件改动清单（严守驱动层源码零修改铁律）

| 状态 | 文件路径 | 变更类别 |
|---|---|---|
| `M` | `drivers/baidu_netdisk/driver.go` | 受控安全白名单（百度 HLS 防 SSRF 上下文透传） |
| `M` | `drivers/baidu_netdisk/util.go` | 受控安全白名单（百度 HLS 防 SSRF 上下文透传） |
| `M` | `internal/op/setting.go` | 凭据与设置拦截钩子 (Hook) |
| `M` | `internal/op/storage.go` | 凭据与设置拦截钩子 (Hook) |
| `A` | `rockpanfacade/drivers_slice1.go` | 导出门面层 (Facade) |
| `A` | `rockpanfacade/facade_test.go` | 导出门面层 (Facade) |
| `A` | `rockpanfacade/runtime.go` | 导出门面层 (Facade) |
| `A` | `rockpanfacade/types.go` | 导出门面层 (Facade) |
