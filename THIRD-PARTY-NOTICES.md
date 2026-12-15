# Third-Party Notices & License Compatibility Manifest

RockPan is distributed under the **GNU Affero General Public License v3.0 (AGPL-3.0)**.
Every third-party library linked or bundled across the Go core, Vue 3 UI, and Android Kotlin shell has been audited for compatibility with AGPL-3.0 (per `DECISIONS.md` D-006, D-009, D-011).

---

## 1. Go Core Direct Dependencies (`go.mod`)

| Module | Version | License | AGPL-3.0 Compatibility | Role in RockPan |
|---|---|---|---|---|
| `github.com/OpenListTeam/OpenList/v4` | `v4.2.10` (fork `lcq3327/OpenList@rockpan`, upstream base `7c26f1012c2951441233dce4ef309753fc76165d`) | AGPL-3.0 | Same License | Upstream cloud storage driver implementations (mounted read-only via submodule + 2 hooks + `rockpanfacade`; see `NOTICE` & `patches/SUMMARY.md`) |
| `github.com/OpenListTeam/wopan-sdk-go` | `v0.1.5` | MIT | Compatible | China Unicom WoPan protocol SDK |
| `github.com/go-resty/resty/v2` | `v2.17.2` | MIT | Compatible | HTTP client used by upstream drivers |
| `github.com/makiuchi-d/gozxing` | `v0.1.1` | MIT OR Apache-2.0 | Compatible | Pure-Go local in-memory QR code image decoding for share screenshots (zero cgo, D-016) |
| `github.com/skip2/go-qrcode` | `v0.0.0-20200617195104-da1b6568686e` | MIT | Compatible | Local in-memory QR PNG encoding for scan login & LAN pairing |
| `github.com/webview/webview_go` | `v0.0.0-20240831120633-6173450d4dd6` | MIT | Compatible | Embedded desktop WebView wrapper (Windows WebView2 / Linux WebKitGTK) |
| `github.com/winfsp/cgofuse` | `v1.6.1-0.20260126094232-f2c4fccdb286` | MIT | Compatible | Cross-platform user-mode file system bindings (WinFsp & FUSE) |
| `modernc.org/sqlite` | `v1.64.0` | BSD-3-Clause | Compatible | Pure-Go SQLite database engine (zero cgo sqlite3 dependency) |
| `golang.org/x/crypto` | `v0.57.0` | BSD-3-Clause | Compatible | Argon2id KDF and BLAKE2b cryptographic primitives |
| `golang.org/x/net` | `v0.60.0` | BSD-3-Clause | Compatible | WebDAV Class 2 protocol handler |
| `golang.org/x/sys` | `v0.50.0` | BSD-3-Clause | Compatible | Windows DPAPI / WNet / Registry & POSIX system calls |
| `golang.org/x/time` | `v0.15.0` | BSD-3-Clause | Compatible | Per-driver token-bucket rate limiter |

### Optional Host Runtime Components (Not Bundled in Binary)

- **WinFsp** (`https://winfsp.dev/`) — Copyright (C) Bill Zissimopoulos, licensed under **GPL-3.0 with FLOSS Exception** (compatible with AGPL-3.0). Optional on Windows: when installed on the user's machine, RockPan dynamically uses WinFsp to lift the 4 GiB WebClient upload limit; when absent, RockPan automatically falls back to built-in WebDAV + `WNetAddConnection2W`.
- **Microsoft Edge WebView2 Runtime** / **WebKitGTK** — Operating system runtime components invoked dynamically on desktop platforms.

---

## 2. Embedded Frontend (`ui/package.json`)

| Package | Version | License | Notes |
|---|---|---|---|
| `vue` | `^3.5.13` | MIT | Reactive UI view layer |
| `lucide-vue-next` | `^0.475.0` | ISC | Open-source stroke icons (`stroke-width: 1.5`); no Apple SF Symbols or SF Pro fonts are used or distributed (D-006) |

Build-time only devDependencies (`vite`, `@vitejs/plugin-vue`, `typescript`, `vue-tsc`) are MIT / Apache-2.0 licensed and are not distributed in compiled binaries.

---

## 3. Android Shell (`android/app/build.gradle.kts`)

| Artifact | Version | License | Notes |
|---|---|---|---|
| `androidx.webkit:webkit` | `1.11.0` | Apache-2.0 | Android Jetpack WebView dark-mode & security configuration |

---

## 4. Design & Workflow Acknowledgments

- **OpenList** (`https://github.com/OpenListTeam/OpenList`, AGPL-3.0) — Upstream driver ecosystem. Exact delta between upstream `v4.2.10` and our `rockpan` branch is archived in `patches/openlist-rockpan.patch` and `patches/SUMMARY.md`.
- **GeZi-downloader** (`https://github.com/huaotem-bot/GeZi-downloader`, AGPL-3.0) — Referenced for user-experience inspiration around low-friction QR scan login, share-link parsing workflow, and connection budget concepts (re-implemented from scratch in Go and Vue 3; zero C#/WPF code copied).

For machine-readable transitive module versions embedded in a specific release artifact, inspect `sbom.json` included alongside the binary in every official release archive.
