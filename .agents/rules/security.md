---
description: 涉及凭据、密钥、日志、网络请求时生效。
trigger: glob
globs: "core/vault/**,core/guard/**,core/store/**,core/gw/**"
---

# 安全规则

## 凭据的生命周期

```
用户输入（主密码）
   │
   ├─ Argon2id（m=64MB, t=3, p=4）──▶ KEK
   │
   ├─ KEK 交给 DPAPI（Windows）/ Keystore（Android）封装 ──▶ 落盘
   │
   └─ KEK 解开 DEK ──▶ AES-256-GCM 加解密凭据块
                        AAD = account_id（必须！）
```

**AAD 绑 `account_id` 是硬要求**：这样把 A 账号的密文复制到 B 账号下，解密必然失败。这是防止"配置被拷贝后用错账号"的最后一道闸。

## 硬约束

1. **凭据只在内存与 vault 加密块中出现。** 禁止出现在：日志、配置文件明文、SQLite 明文字段、崩溃转储、URL query。
2. **日志必须脱敏**：任何结构体进日志前过 `vault.Redact()`。token 只留前 4 后 2 位。
3. **禁止把 token 拼进 URL**。需要时用 Header 或 POST body。
4. **禁止 `InsecureSkipVerify: true`**。调试时可以临时加 `// DEBUG-ONLY` 注释并开卡记录，不许进主干。
5. **禁止在异常信息里回显请求体**（可能含凭据）。
6. **重定向只允许同源**。302 签发出去的直链必须校验 host 在白名单内，防 SSRF。
7. **WebDAV 只监听 `127.0.0.1`**，默认不监听 `0.0.0.0`。要给局域网用时，必须显式配置 + 强密码 + 明确提示风险。
8. **文件落盘走"临时文件 + 原子 rename"**，禁止边下边写目标路径（断点续传靠 `.part` 文件 + 元数据）。

## 提交前自查

```bash
# 疑似硬编码凭据
grep -rnE "(token|cookie|password|secret)\s*[:=]\s*\"[^\"]{12,}\"" --include="*.go" --include="*.ts" .
# 危险配置
grep -rn "InsecureSkipVerify" --include="*.go" .
# 明文监听
grep -rn "0.0.0.0" --include="*.go" core/
```

三条都应为空（或只在测试文件里出现）。
