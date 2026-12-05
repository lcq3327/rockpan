---
name: fix-webdav
description: WebDAV 挂载异常、资源管理器里看不到文件、大文件传不上、Obsidian 同步失败时使用。给出确定性的排查顺序，避免瞎试。
---

# WebDAV 排障

## 先分清是哪一层的病

```
客户端（资源管理器 / Obsidian / RaiDrive）
      ↓
WebDAV 协议层（PROPFIND / GET / PUT / LOCK）
      ↓
网关层（core/gw：302 还是中继）
      ↓
驱动层（直链签发是否成功）
      ↓
网盘服务端
```

**判断方法**：用 `curl` 直连网关。curl 通而客户端不通 → 客户端层；curl 也不通 → 往下查。

## 一、先用 curl 定位

```bash
# 1. 服务活着吗
curl -i http://127.0.0.1:8730/

# 2. 认证与列目录（Windows 资源管理器走的就是这个）
curl -i -X PROPFIND -H "Depth: 1" -u user:pass http://127.0.0.1:8730/dav/

# 3. 取单个文件的前 1KB（验证 302 还是中继）
curl -i -r 0-1023 -u user:pass http://127.0.0.1:8730/dav/%E6%B5%8B%E8%AF%95.mp4

# 4. 上传一个小文件
curl -i -T ./test.txt -u user:pass http://127.0.0.1:8730/dav/test.txt

# 5. 看 ETag（Obsidian 依赖它）
curl -I -u user:pass http://127.0.0.1:8730/dav/test.txt
```

看第 3 步：返回 `302` 说明走直链（快，但客户端要能跟跳转）；返回 `200` 说明走中继（慢，但兼容性好）。**跟跳转后失败**，基本是直链带了客户端不认的 Header，或直链过期。

## 二、Windows 资源管理器专用

Windows 的 WebDAV 客户端有一堆默认限制，**四项注册表必改**（管理员 PowerShell）：

```powershell
$p = "HKLM:\SYSTEM\CurrentControlSet\Services\WebClient\Parameters"

# 1. 单文件上限，默认 50MB → 改成 4GB-1
Set-ItemProperty $p -Name FileSizeLimitInBytes -Value 0xFFFFFFFF -Type DWord

# 2. 超时，默认 60 秒 → 30 分钟
Set-ItemProperty $p -Name TimeoutSeconds -Value 1800 -Type DWord

# 3. 允许 Basic 认证
Set-ItemProperty $p -Name BasicAuthLevel -Value 2 -Type DWord

# 4. 允许提升权限的程序访问映射盘（需重启）
Set-ItemProperty "HKLM:\SOFTWARE\Microsoft\Windows\CurrentVersion\Policies\System" `
  -Name EnableLinkedConnections -Value 1 -Type DWord

# 确认 WebClient 服务在跑
Get-Service WebClient | Start-Service
```

**4GB 是 WebDAV 协议本身的死限，改注册表也突破不了。** 超过 4GB 的文件，方案是：
- Windows：走盘符映射旁路（分片走原生 HTTP，不走 WebDAV）
- Linux：走 FUSE（没有这个限制）

**映射命令**：
```powershell
net use Z: \\127.0.0.1@8730\DavWWWRoot /user:user pass /persistent:yes
```

映射失败但 curl 正常时，试完整路径兜底：
```
\\127.0.0.1@8730\DavWWWRoot\<账号ID>\
```

## 三、Obsidian（Remotely Save）专用清单

Remotely Save 比资源管理器挑剔，下面每条都必须满足：

| 要求 | 说明 | 不满足的症状 |
|---|---|---|
| **ETag** | 每个文件返回稳定 ETag；内容变了 ETag 必须变 | 反复全量下载、判定无变化 |
| **If-Match** | PUT 时支持 `If-Match`，不匹配返回 412 | 覆盖冲突、数据丢失 |
| **PROPFIND Depth: 1** | 一次返回整层，不要分页 | 文件列表不全 |
| **>2000 文件的流式返回** | 不能一次性攒在内存里再吐 | 大库超时、内存爆 |
| **LOCK 返回 501** | 不要假装支持锁 | 卡在"正在锁定" |
| **Last-Modified 用 GMT** | RFC1123 格式 | 增量判断错乱 |
| **路径含中文/空格** | URL 编码正确，且能原样取回 | 文件名乱码、404 |

自测：
```bash
curl -i -X PROPFIND -H "Depth: 1" -u u:p http://127.0.0.1:8730/dav/notes/ | grep -i etag
curl -i -X PUT -H 'If-Match: "wrong-etag"' -T ./a.md -u u:p http://127.0.0.1:8730/dav/notes/a.md
# 期望：412 Precondition Failed
curl -i -X LOCK -u u:p http://127.0.0.1:8730/dav/notes/a.md
# 期望：501 Not Implemented
```

## 四、常见症状对照表

| 症状 | 最可能的原因 | 处置 |
|---|---|---|
| 资源管理器"无法访问" | WebClient 服务没起 / BasicAuthLevel 太低 | 见 §二 |
| 能看到文件夹，里面是空的 | PROPFIND 返回的 XML 命名空间不对 | 检查 `DAV:` 前缀与 `xmlns` |
| 文件名变乱码 | 响应头缺 `charset=utf-8` 或 XML 声明缺失 | 补 `<?xml version="1.0" encoding="utf-8"?>` |
| 传大文件到 50MB 就断 | FileSizeLimitInBytes | 见 §二 |
| 传完文件大小是 0 | PUT 时先收到 100-continue，服务端没回 | 正确处理 `Expect: 100-continue` |
| 播放视频卡顿/不能拖 | 走成了中继 | 切 `link_mode: redirect` |
| 每隔几分钟就失效 | 直链 TTL 太短，客户端缓存了旧 URL | 提高 TTL，或客户端不支持跳转时改 proxy |

## 收尾

修完必须：
1. 把根因写进 `PROGRESS.md` 的"坑"那一行
2. 如果是服务端实现缺陷，补一个回归测试
3. 如果只是客户端配置问题，写进 `docs/TROUBLESHOOTING.md`，不要改代码
