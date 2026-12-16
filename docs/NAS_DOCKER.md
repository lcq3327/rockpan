# RockPan NAS / Docker 无头控制台与只读外链部署指南

本文档说明如何在 Linux 服务器、家庭 NAS 与 Docker 容器环境中运行 `rockpan-core` 无头 Web 控制台（`--web-console`）与只读外链分享服务，同时满足默认回环隔离、Argon2id 强口令、可信代理校验及 Vault 私密保险箱（Crypt）硬隔离等安全边界（参见 `D-013`、`D-020`、`D-023`）。

---

## 1. 安全边界与运行机制

1. **默认安全基线不变**：不开启 `--web-console` 时，`rockpan-core` 仅绑定 `127.0.0.1:8731` 回环地址，并要求桌面/本机随机会话，不暴露登录页与分享外链。
2. **强管理员口令（Argon2id）**：启用 `--web-console` 时，管理员口令**严禁**通过命令行参数传入（防止 `ps` 进程表泄露），仅读取环境变量 `ROCKPAN_ADMIN_PASSWORD` 且长度必须 **≥ 12 位**；启动时立即派生 Argon2id（`m=64MiB, t=3, p=4`）加盐哈希并将明文缓冲清零（`vault.WipeBytes`）。
3. **拒绝通配绑定，自动私网绑定**：
   - 严禁绑定全网卡未指定地址（如 `::` 或任意通配地址）；
   - 开启 `--api-bind-private` 时自动扫描宿主机/容器首个有效非回环 **RFC1918 私网 IPv4** 构造监听地址，并经 `gw.ValidateLANListenAddr` 二次校验；
   - 或通过 `--api-allow-lan --api-addr <私网IP>:8731` 显式指定目标私网/Tailscale IP。
4. **防爆破限流与可信代理校验**：
   - `POST /api/console/login` 对每个客户端来源 IP 启用滑动窗口限流：**5 分钟内最多允许 5 次失败**，超限返回 `429 Too Many Requests` + `Retry-After`；
   - 仅当真实 TCP 对端 `RemoteAddr` 命中 `--trusted-proxies`（`ROCKPAN_TRUSTED_PROXIES`）配置的 CIDR/IP 时，才采信 `X-Forwarded-For`、`X-Forwarded-Proto` 与 `X-Forwarded-Host`，彻底防止来源 IP 与 HTTPS 标记伪造；
   - 登录成功后签发随机会话 Cookie（`HttpOnly; Path=/; SameSite=Lax`，在直连 TLS 或可信代理 `X-Forwarded-Proto: https` 下自动附加 `Secure`）。
5. **Host 白名单与 CSRF 校验**：除回环地址与自身监听地址外，仅放行匹配 `--allowed-hosts`（`ROCKPAN_ALLOWED_HOSTS`）的 `Host` 与同源 `Origin`。
6. **只读外链分享安全守卫（`/share/{key}`）**：
   - 生成 24 字节高熵随机 `share_key`，数据库仅持久化 `SHA-256` 哈希（`share_key_hash`），创建接口仅返回一次明文链接，后续列表绝不回传明文或哈希；
   - 可选提取码经 Argon2id 哈希存储，禁止通过 URL 查询参数传递提取码；验证通过后签发受 HMAC 保护的 `HttpOnly` 作用域 Cookie；
   - 支持有效期（`expires_at`）、最大下载次数上限（`max_downloads` 原子计数）与路径穿越拦截（`..`），下载经 `VFS.ResolveLink` 流式只读代理且强制零写入接口；
   - **私密保险箱硬隔离（D-020）**：任何处于 `Crypt` 加密作用域内的路径在创建外链与对外访问（`ls` / `download`）前均会强制拦截并返回 `403 Forbidden`。

---

## 2. Docker Compose 快速部署

### 2.1 准备环境变量与持久化目录

```bash
mkdir -p deploy/data && chmod 0700 deploy/data
export ROCKPAN_ADMIN_PASSWORD="请替换为至少12位的强随机管理员口令"
export ROCKPAN_ALLOWED_HOSTS="nas.example.com"
```

### 2.2 构建镜像并启动（推荐搭配 Caddy 自动 HTTPS）

```bash
# 仅启动无头核心（由宿主机既有反向代理访问 127.0.0.1:8731）
docker compose -f deploy/docker-compose.yml up -d --build

# 或同时启动内置 Caddy 自动 HTTPS 网关（先修改 deploy/Caddyfile.example 中的域名）
docker compose -f deploy/docker-compose.yml --profile caddy up -d --build
```

单独构建多阶段镜像（Node 22 + `pnpm build` 前端内嵌 → Go 1.26 纯静态编译 → Alpine 3.21 运行时）：

```bash
docker build -f deploy/Dockerfile -t rockpan-core:latest .
```

---

## 3. 反向代理配置

- **Caddy**：参考 [Caddyfile.example](../deploy/Caddyfile.example)，原生支持自动 HTTPS、长连接流式传输与标准转发头。
- **Nginx**：参考 [nginx-rockpan.conf](../deploy/nginx-rockpan.conf)，已关闭 `proxy_buffering` 与 `proxy_request_buffering` 以支持大文件只读流式下载与 Range 断点续传。

> **重要提示**：使用 Nginx / Caddy 暴露外网域名时，务必同时设置：
> - `ROCKPAN_ALLOWED_HOSTS=<你的域名>`（例如 `nas.example.com`）；
> - `ROCKPAN_TRUSTED_PROXIES=<反代来源IP或CIDR>`（例如宿主机反代填 `127.0.0.1/32`，同 Compose 桥接网段填 `172.16.0.0/12`）。

---

## 4. systemd 原生守护进程部署

仓库已提供 [rockpan-core.service](../deploy/rockpan-core.service)。如需在原生 Linux 主机开启无头 Web 控制台，可通过 systemd drop-in 覆写环境变量与启动参数：

```bash
sudo mkdir -p /etc/systemd/system/rockpan-core.service.d
sudo tee /etc/systemd/system/rockpan-core.service.d/web-console.conf >/dev/null <<'EOF'
[Service]
Environment="ROCKPAN_ADMIN_PASSWORD=请替换为至少12位的强随机管理员口令"
Environment="ROCKPAN_ALLOWED_HOSTS=nas.example.com"
Environment="ROCKPAN_TRUSTED_PROXIES=127.0.0.1/32"
ExecStart=
ExecStart=/usr/local/bin/rockpan-core \
    --data-dir /var/lib/rockpan \
    --gw-addr 127.0.0.1:8730 \
    --api-addr 127.0.0.1:8731 \
    --web-console \
    --cleanup-stale
EOF

sudo chmod 0600 /etc/systemd/system/rockpan-core.service.d/web-console.conf
sudo systemctl daemon-reload
sudo systemctl enable --now rockpan-core
```

---

## 5. CLI 参数与环境变量速查表

| CLI 参数 | 环境变量 | 默认值 | 说明 |
|---|---|---|---|
| `--web-console` | `ROCKPAN_WEB_CONSOLE` | `false` | 启用无头 Web 控制台登录与只读分享外链服务 |
| —（仅环境变量） | `ROCKPAN_ADMIN_PASSWORD` | 空 | 管理员口令（启用控制台时强制 **≥ 12 位**） |
| `--api-allow-lan` | `ROCKPAN_API_ALLOW_LAN` | `false` | 允许 Web 控制台绑定明确指定的 RFC1918 / ULA / Tailscale 私网 IP |
| `--api-bind-private` | `ROCKPAN_API_BIND_PRIVATE` | `false` | 自动扫描首个有效 RFC1918 私网 IPv4 并绑定控制台端口 |
| `--allowed-hosts` | `ROCKPAN_ALLOWED_HOSTS` | 空 | 逗号分隔的额外允许 `Host` 白名单 |
| `--trusted-proxies` | `ROCKPAN_TRUSTED_PROXIES` | 空 | 逗号分隔的可信反向代理 IP / CIDR 列表 |
| `--allow-lan` | — | `false` | 显式允许 WebDAV 网关监听私网网卡（开启后根目录自动提供 AGPL-3.0 `/SOURCE-CODE.txt`） |
| — | `ROCKPAN_WEBDAV_USER` / `ROCKPAN_WEBDAV_KEY` | `rockpan` / 随机 | 局域网 WebDAV BasicAuth 用户名与 ≥12 位强凭据 |
| `--data-dir` | `ROCKPAN_DATA_DIR` | `~/.local/share/rockpan` | SQLite 数据库、`vault.key` 与临时暂存目录 |
| — | `ROCKPAN_MASTER_PASSWORD` | 空 | 可选 Vault 主密码（用于自动解封双因子加密保险箱） |
| `--smoke-test` | — | `false` | 执行 Store / Vault / WebDAV / API 全栈自检后立即退出 |
