# M0-03 上游驱动依赖调研报告

- **调研基线**：`lcq3327/OpenList` 分支 `rockpan`（锁定 `OpenListTeam/OpenList` `v4.2.10`，commit `7c26f1012c2951441233dce4ef309753fc76165d`）
- **调研日期**：2026-12-06
- **关联决策**：D-001、D-002、D-010、D-011

---

## 结论

**可行**（且侵入度远低于警戒线）：fork 的 `rockpan` 分支只需 **2 处增量 hook（共改 2 个文件，远低于 D-011 设定的 10 处阈值）+ 1 个新增非 `internal` 的 `rockpanfacade` 导出包**，即可在**不改任何 `drivers/**` 代码、不启动上游 `db`、不编译 `server/` 与重型依赖**的前提下接入全部 9 个目标网盘，并将旋转凭据 100% 改道写入 RockPan `vault`。

---

## 与旧假设的差异

| 维度 | 旧假设（规划 v1.0 / 设计方案 v0.7） | 上游 `v4.2.10` 源码实况 | 对项目的影响 |
|---|---|---|---|
| 模块路径与 Go 版本 | 模块未带 `/v4`；技术栈写 `Go 1.23+` | `module github.com/OpenListTeam/OpenList/v4`，要求 **`go 1.26.4`（`toolchain go1.27.3`）** | 写 Go 代码前须安装 Go 1.26.4+，并同步更新 `AGENTS.md` §1 |
| 目录布局 | 拟剥离 `internal/api`、`internal/server`；驱动在 `internal/driver/` | **`internal/api` 与 `internal/server` 均不存在**；服务在顶层 `server/`，89 个驱动子目录在顶层 `drivers/`，`internal/driver/` 仅 6 个接口定义文件 | 无需删目录；Go 编译器按 import 图自动剪除 `server/` 及另外 13 个未引用的 `internal/*` 包 |
| 驱动注册名 | `Yun139`、`Yun139Family`、`Wopan` | 139 注册名为 **`139Yun`**（无独立 `Yun139Family`，家庭云/共享群通过 `Addition.Type = "family"\|"group"` 切换）；联通注册名为 **`WoPan`** | 修正设计方案 §6.2 双驱动表与 §21.2 驱动清单 |
| 302 直链能力 | 百度、Google 标为可裸 `302` | `GoogleDrive`、`UC`、`QuarkOpen` 均设 `OnlyProxy: true`；`BaiduNetdisk` 设 `PreferProxy: true` | 修正设计方案 §8.1；中继代理与分块读缓存必须作为核心路径建设 |
| 上游日志安全 | 未预期上游驱动直接打明文凭据 | `aliyundrive_open/util.go:134` 与 `quark_open/util.go:432` 用 `logrus.Infof` **明文打印新旧 `RefreshToken`** | 初始化时必须接管 `logrus.StandardLogger()` 输出并经 `vault.Redact()` 脱敏，否则违反铁律第 6 条 |
| 夸克接入分支 | 假设 `QuarkOpen` 可本地刷新、`QuarkTV` 普通 Cookie | `QuarkOpen` **未实现本地刷新**（关在线 API 必报错）；`QuarkTV`/`UCTV` 硬编码走明文 `http://api.extscreen.com` 换 token 且 `NoUpload: true` | 切片 1 夸克应首选 `drivers/quark_uc`（注册名 `Quark`，PC Cookie，支持上传且无第三方刷新） |

---

## 九盘驱动清单

全部 9 个目标网盘在上游 `drivers/` 中均有现成实现（共涉及 **16 个驱动包 + 1 个共用 `drivers/base`，20 个注册名**）：

| 目标网盘 | 包路径（`drivers/*`） | 注册名（`Config.Name`） | 存在 | 认证方式 | 直链/代理约束 | 是否用在线 Token API |
|---|---|---|---|---|---|---|
| 百度网盘 | `baidu_netdisk` | `BaiduNetdisk` | ✅ | OAuth `refresh_token` | `PreferProxy: true`（注：`DownloadAPI` 须锁死 `"official"`） | 默认开（可关，填自建 `client_id`/`secret`） |
| 天翼云盘（主） | `189pc` | `189CloudPC` | ✅ | 账密 / 二维码 / Token + 设备指纹 | 可直链或中继；`CheckStatus: true` | 否（注：可选调 `setting` 中的 `ocr_api`） |
| 天翼云盘（备） | `189` / `189_tv` | `189Cloud` / `189CloudTV` | ✅ | Web 账密 / TV 端 Token | 需 `Referer` | 否 |
| 139 移动云盘 | `139` | **`139Yun`** | ✅ | `Authorization` / 139 邮箱账密+短信 / Cookie（`type` 含 `personal_new,family,group,share`） | `ProxyRangeOption: true`（默认开启） | 否 |
| 联通云盘 | `wopan` | **`WoPan`** | ✅ | `refresh_token` / `access_token`（基于 `wopan-sdk-go`） | 默认可直链 | 否 |
| Google Drive | `google_drive` | `GoogleDrive` | ✅ | OAuth2 `refresh_token` 或 Service Account | **`OnlyProxy: true`** | 默认开（可关，填自建 `client_id`/`secret`） |
| 夸克网盘 | `quark_uc` | `Quark` | ✅ | PC 端 Cookie | 默认中继（开转码直链可 302） | **否**（切片 1 推荐） |
| 夸克（备选） | `quark_open` / `quark_uc_tv` | `QuarkOpen` / `QuarkTV` | ✅ | Open 刷新令牌 / TV 扫码 | `QuarkOpen` 为 `OnlyProxy: true`；`QuarkTV` 为 `NoUpload: true` | **强绑定**（见下表） |
| UC 网盘 | `quark_uc` / `quark_uc_tv` | `UC` / `UCTV` | ✅ | PC 端 Cookie / TV 扫码 | `UC` 为 **`OnlyProxy: true`**；`UCTV` 为 `NoUpload: true` | `UC` 否；`UCTV` 强绑定 `api.extscreen.com` |
| 阿里云盘 | `aliyundrive_open` | `AliyundriveOpen` | ✅ | OAuth `refresh_token` | `RangeReader` 流式回调限流 | 默认开（无资质可 opt-in；有资质可关） |
| 阿里云盘（备） | `aliyundrive` / `aliyundrive_share` | `Aliyundrive` / `AliyundriveShare` | ✅ | Web `refresh_token` | 需 `Referer: https://www.alipan.com/` | 否 |
| 迅雷云盘 | `thunder` / `thunderx` / `thunder_browser` | `Thunder` / `ThunderX` / `ThunderBrowser`（及各自 `*Expert`） | ✅ | 账密 / `refresh_token` + `captcha_token` + 设备签名 | 需特定 `DownloadUserAgent` / `Referer` | 否 |

---

## 依赖矩阵

从上述 17 个驱动目录（16 个网盘包 + `drivers/base`）出发，精确解析非测试 `.go` 文件的 `import` 块，传递闭包仅触及 **13 个 `internal/*` 子包**（上游共 26 个，自动剪除 `fs`、`search`、`offline_download`、`sharing`、`authn`、`bootstrap`、`media`、`task`、`transcode` 等 13 个包）与 **11 个 `pkg/*` 子包**，**完全不触及 `server/` 与 `cmd/`**：

| `internal` 子包 | 直接依赖的驱动包数（/17） | 传递引入来源 | 在驱动中的实际用途 | 处理方式 |
|---|---|---|---|---|
| `internal/driver` | 17 | 直接 | `Driver`、`Meta`、`Reader`、`Put`、`Config` 等核心接口 | 由 `rockpanfacade` 用类型别名原样导出 |
| `internal/op` | 16 | 直接（除 `base` 外全部） | `init()` 中 `op.RegisterDriver`；凭据旋转时 `op.MustSaveDriverStorage`（59 处）；`189pc`/`189` 调 `op.Cache.DeleteDirectory`；`aliyundrive_open` 去重调 `op.List` | **加 Hook #1 + Hook #2**；`op.Cache` 已自带内存实例无需改 |
| `internal/model` | 16 | 直接 | `Obj`、`Object`、`Link`、`Storage`、`FileStreamer`、`ListArgs`、`LinkArgs` | 由 `rockpanfacade` 用类型别名导出 |
| `internal/errs` | 14 | 直接 | `NotImplement`、`NotSupport`、`ObjectNotFound`、`EmptyToken` 等哨兵错误 | 由 `rockpanfacade` 导出供 `toRockErr` 归类映射 |
| `internal/stream` | 12 | 直接 | 上传流 `FileStream`、分片读取、哈希预计算、限速包装器 | 运行时初始化 4 个全局 `Limiter`（默认 `rate.Inf`），免改代码 |
| `internal/conf` | 5 | `base`, `baidu_netdisk`, `189pc`, `aliyundrive`, `aliyundrive_open` | 读 `conf.Conf.TlsInsecureSkipVerify`、`conf.Conf.TempDir`、`conf.Conf.ProxyAddress`、`conf.OcrApi` 键名 | 运行时设 `conf.Conf = conf.DefaultConfig(dataDir)`，免改代码 |
| `internal/net` | 3 | `base`, `baidu_netdisk`, `aliyundrive_open` | `NewHttpClient`、代理配置、并发 Range 下载器 `DefaultConcurrencyLimit` | 运行时初始化 `DefaultConcurrencyLimit`，免改代码 |
| `internal/setting` | 1 | `189pc`（`189` 中已注释） | `189pc/utils.go:818` 调 `setting.GetStr(conf.OcrApi)` 识别图形验证码 | 经 `internal/op/setting.go` 的 **Hook #2** 拦截返回空串或配置值 |
| `internal/db` | 0（传递） | 被 `internal/op` import | `var db *gorm.DB`（**无 `init()` 副作用**，仅引纯 Go `gorm.io/gorm` 接口，不引 C 版 sqlite） | Hook #1/#2 生效后永不被调用，保持 `nil` 安全休眠 |
| `internal/cache` | 0（传递） | 被 `internal/op` import | 纯内存泛型缓存（`op.Cache` 底层） | 无需处理（唯一含 `init()` 的包，仅初始化内部 map） |
| `internal/hybrid_cache` | 0（传递） | 被 `stream`/`net` import | 流式上传/下载的内存-临时文件混合缓冲 | 依赖 `conf.Conf.TempDir`，随 `conf` 初始化就绪 |
| `internal/mem` | 0（传递） | 被 `hybrid_cache` import | 内存块分配器 | 无需处理 |
| `internal/archive/tool` | 0（传递） | 被 `internal/op/archive.go` import | 压缩包工具接口定义 | 不调用归档接口即零开销，无需处理 |

**外部第三方包计数**：整个传递闭包仅引用 **33 个外部 Go 包**（归属 28 个 module，含 `resty/v2`、`golang.org/x/{oauth2,time,crypto,sys}`、`wopan-sdk-go`、`aliyun-oss-go-sdk`、`aws-sdk-go`、`gorm.io/gorm`、`logrus` 等），**全部为纯 Go，零 `cgo` 依赖**，与 AGPL-3.0 完全兼容。

---

## hook 清单（fork 中需要的增量改动）

合计仅需 **2 处 hook**（远低于 D-011 规定的 10 处重议阈值）：

| # | 文件与行号 | 现有上游逻辑 | 增量 Hook 形态 | 默认行为（Hook 为 `nil` 时） |
|---|---|---|---|---|
| **1** | `internal/op/storage.go:333` `saveDriverStorage` | 将 `driver.GetAddition()` 序列化写入 `storage.Addition`，再调 `updateStorageWithRetry(storage)` → `db.UpdateStorage`（若未调 `db.Init` 必空指针 panic） | 新增包级变量 `var SaveDriverStorageHook func(d driver.Driver, additionJSON string) error`；在 `MarshalToString` 成功后若该 hook 非 `nil`，直接 `return SaveDriverStorageHook(driver, str)` | 保持原 `updateStorageWithRetry(storage)` 逻辑不变 |
| **2** | `internal/op/setting.go:86` `GetSettingItemByKey` | 先查 `Cache.GetSetting(key)`（1 小时 TTL），未命中调 `db.GetSettingItemByKey(key)`（未调 `db.Init` 时必空指针 panic） | 新增包级变量 `var SettingGetterHook func(key string) (string, bool)`；若非 `nil` 则优先取值返回 `&model.SettingItem{Key: key, Value: v}`；若 `db.GetDb() == nil` 直接返回 `nil, errs.ObjectNotFound` | `db` 已初始化时保持原查询与缓存逻辑不变 |

> **为什么一处 Hook #1 就能覆盖全部驱动**：扫描确认 16 个目标驱动包中全部 **59 处**凭据刷新/设备指纹写回均统一调用 `op.MustSaveDriverStorage(d)` → `saveDriverStorage(d)`，无任何驱动直接调用 `db.*`。

---

## facade 设计草案

在 fork 的 `rockpan` 分支根目录新增包 `rockpanfacade/`（模块路径 `github.com/OpenListTeam/OpenList/v4/rockpanfacade`），不写业务逻辑，只做**类型别名导出 + 一次性无 DB 运行时初始化 + 驱动生命周期封装**：

1. **类型别名导出（零拷贝、零包装开销，主仓可直接实现或断言可选接口）**
   - `internal/driver`：`Driver`、`Meta`、`Reader`、`GetRooter`、`Getter`、`Mkdir`、`MkdirResult`、`Move`、`MoveResult`、`Rename`、`RenameResult`、`Copy`、`CopyResult`、`Remove`、`Put`、`PutResult`、`WithDetails`、`SeedRapidUploader`、`SeedRapidUploadRequest`、`Config`、`Info`、`Item`、`Additional`、`UpdateProgress`
   - `internal/model`：`Obj`、`Object`、`Storage`、`StorageDetails`、`Link`、`LinkArgs`、`ListArgs`、`FileStreamer`、`File`、`RangeReaderIF`
   - `internal/stream`：`FileStream`
   - `internal/errs`：导出 `NotImplement`、`NotSupport`、`ObjectNotFound`、`ObjectAlreadyExists`、`NotFolder`、`NotFile`、`StorageNotInit`、`EmptyToken`、`DailyFlowLimitExceeded` 及 `IsNotFoundError` / `IsNotSupportError` / `IsNotImplementError`
2. **运行时初始化函数 `InitRuntime(cfg RuntimeConfig)`（不碰 `internal/db`）**
   - 设置 `conf.DataDir` 与 `conf.Conf = conf.DefaultConfig(cfg.DataDir)`，覆盖 `TempDir = cfg.TempDir`、`TlsInsecureSkipVerify = false`；
   - 初始化 `net.DefaultConcurrencyLimit` 与 `stream.{ClientDownloadLimit,ClientUploadLimit,ServerDownloadLimit,ServerUploadLimit}` 为无限制 `rate.NewLimiter(rate.Inf, 0)`（防 `driver.ServerUploadLimitWaitN` 空指针）；
   - 调用 `base.InitClient()` 初始化 `RestyClient` / `NoRedirectClient` / `HttpClient`，并在底层 `http.RoundTripper` 挂载可选的 `OutboundGuard func(req *http.Request) error`（在传输层硬性拦截未授权第三方域名，落地 D-010）；
   - 将 `logrus.StandardLogger()` 重定向到 `cfg.LogSink`（由主仓先过 `vault.Redact()` 再转入 `slog`）；
   - 注册 `op.SaveDriverStorageHook` 与 `op.SettingGetterHook`。
3. **驱动注册与单实例生命周期（不经 `op.CreateStorage` 的 DB 路径）**
   - 按需空白导入目标驱动包（如 `_ ".../drivers/139"`），触发各包 `init()` 向 `op.RegisterDriver` 注册构造器；
   - `NewDriverInstance(ctx, driverName, accountID, additionJSON)`：`op.GetDriver(driverName)` → `d := ctor()` → `d.SetStorage(model.Storage{MountPath: "/" + accountID, Driver: driverName, Addition: additionJSON, Status: op.WORK})` → 反序列化 `additionJSON` 到 `d.GetAddition()` → `d.Init(ctx)` → 成功后置 `Status = op.WORK`（满足 `189pc` 的 `CheckStatus: true` 与 `aliyundrive_open` 内部 `op.List` 检查）。

---

## 在线 Token API 调查（供 D-010 定稿）

扫描全部 17 个驱动包后，共发现 **2 类第三方令牌服务（6 个注册驱动受影响）**，其余驱动均直连各网盘官方域名：

| 注册驱动名 | 包路径 | 默认第三方端点 | 默认启用 | 能否关闭及关闭后行为 | 建议策略（供 D-010 锁定） |
|---|---|---|---|---|---|
| `BaiduNetdisk` | `drivers/baidu_netdisk` | `https://api.oplist.org/baiduyun/renewapi` | **是**（`use_online_api:"true"`） | **可关**：设 `use_online_api=false` 并填自建 `client_id` + `client_secret`，直连 `openapi.baidu.com` | 默认强制 `use_online_api=false`；引导填自建应用凭据，或由用户显式 opt-in |
| `GoogleDrive` | `drivers/google_drive` | `https://api.oplist.org/googleui/renewapi` | **是**（`use_online_api:"true"`） | **可关**：设 `use_online_api=false` 并填自建 Google Cloud OAuth `client_id` + `client_secret`，直连 `googleapis.com` | **禁止在线 API**，一律走自建 OAuth 客户端 |
| `AliyundriveOpen` | `drivers/aliyundrive_open` | `https://api.oplist.org/alicloud/renewapi` | **是**（`use_online_api:"true"`） | **有资质可关**（直连 `openapi.alipan.com`）；无开放平台资质时关闭即报 `empty ClientID or ClientSecret` | 无资质期间作为推荐过渡路径，**须按账号弹确认页 opt-in** |
| `QuarkOpen` | `drivers/quark_open` | `https://api.oplist.org/quarkyun/renewapi` | **是**（`use_online_api:"true"`） | **不可关**：`util.go:463` 本地刷新为 `TODO`，关闭直接报错 | 默认不向用户暴露 `QuarkOpen`；夸克改用纯本地 Cookie 驱动 `Quark` |
| `QuarkTV` / `UCTV` | `drivers/quark_uc_tv` | **`http://api.extscreen.com/quarkdrive`** 及 **`/ucdrive`** | **硬编码**（无开关） | **不可关**，且使用**明文 HTTP（无 TLS）**传输 `refresh_token`，同时 `NoUpload: true` | **默认禁用**（违反安全规则“凭据加密传输”底线）；夸克/UC 统一走 `drivers/quark_uc` |

---

## 数据复现命令

在仓库根目录下的 PowerShell 7 中执行：

```powershell
# 一键复现本报告全部目录、注册名、直接依赖、传递闭包、外部包计数与 Hook 调用点统计
pwsh -NoProfile -File .\scripts\analyze-deps.ps1

# 安装 Go 1.26.4+ 后附加执行只读编译验证（不修改 third_party/openlist）
pwsh -NoProfile -File .\scripts\analyze-deps.ps1 -TryGoBuild
```

单点核查命令（PowerShell）：

```powershell
# 核查上游明文打印 RefreshToken 的两处位置
Select-String -Path .\third_party\openlist\drivers\*\*.go -Pattern 'token exchange:'

# 核查 QuarkTV / UCTV 明文 HTTP 刷新地址
Select-String -Path .\third_party\openlist\drivers\quark_uc_tv\meta.go -Pattern 'codeApi'

# 核查 QuarkOpen 未实现本地刷新的源码位置
Get-Content .\third_party\openlist\drivers\quark_open\util.go | Select-Object -Index (437..464)
```

---

## 风险与未决

1. **本机尚未安装 Go 工具链（未执行真实 `go build`）**：本机实测 `go` 命令不存在，且上游 `go.mod` 要求 **`go 1.26.4`（`toolchain go1.27.3`）**。静态语法树/import 闭包已确认零循环依赖、零 `server/` 耦合，但在开工写 M0-04 代码前，需先在本机安装 Go 1.26.4+ 并重跑 `.\scripts\analyze-deps.ps1 -TryGoBuild` 完成真实编译确认。
2. **`AGENTS.md` §1 Go 版本约束需同步更新**：原表写 `Go 1.23+` 且铁律第 10 条规定“不得自行升级 Go 版本”，需你批准将基线更新为 `Go 1.26.4+`。
3. **D-010 可正式锁定**：基于本报告数据，建议将 D-010 从 `proposed` 转为 `locked`，并明确禁用 `QuarkTV`/`UCTV`（明文 HTTP）与默认隐藏 `QuarkOpen`。
4. **百度 `DownloadAPI` 合规锁死**：`BaiduNetdisk` 的 `Addition.DownloadAPI` 含 `crack` / `crack_video` 选项，RockPan 适配层必须在反序列化后强制覆写为 `"official"`，守住设计方案 §17 红线第 2 条。
