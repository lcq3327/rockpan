---
name: add-driver
description: 接入一个新网盘驱动，或重建已损坏的驱动。当用户要求"支持 XX 网盘"、驱动报错需要重写、或上游驱动接口变更需要同步时使用。
---

# 接入一个网盘驱动

## 前置判断（先做这一步，别急着写代码）

1. **上游有没有？** 在 `third_party/openlist/internal/driver/` 下找同名或近名目录。
   - 有 → 复制，走「路径 A」
   - 没有 → 走「路径 B 自研」，并先开一张调研卡评估接口复杂度
2. **这个盘需要什么凭据？** 账号密码 / Cookie / OAuth token / 扫码。
   - 决定 `core/vault` 里该账号的凭据结构体长什么样
3. **有没有硬门槛？** 开放平台资质、企业认证、付费额度。
   - 有门槛的（如阿里云盘），UI 上必须标注"实验性"，并允许用户跳过

## 路径 A：移植上游驱动

```
1. 读 third_party/openlist/internal/driver/<name>/*.go，先完整读一遍，不要跳读
2. 复制到 core/driver/<name>/
3. 把 import 路径从 github.com/OpenListTeam/... 改为本项目 module 路径
4. 删除上游里与注册表、全局配置耦合的部分（global.* 引用）
   - 改为通过构造函数注入配置
5. 实现 toRockErr(err) error，把错误归到四类
6. 在 core/driver/registry.go 注册
7. 生成补丁记录：patches/<name>-<YYYYMMDD>.patch
8. 在 NOTICE 追加 Modified 行
```

**移植时不要做的事**：
- 不要"顺手优化"上游代码（会让 patch 无法比对）
- 不要删掉你不理解的分支（多半是处理某个历史坑）
- 不要改变函数签名（除非为了解耦 global）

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

输出里必须能看到真实文件名。看不到就是没通，不许写"基本可用"。

## 收尾

- 更新 `docs/DRIVERS.md`：驱动名 / 凭据类型 / 支持的能力矩阵（List/Link/Put/Mkdir/Move/Delete/秒传）
- 在 `PROGRESS.md` 追加一节，**坑那一行写清这个盘的怪癖**
