import fs from 'node:fs'
import http from 'node:http'
import path from 'node:path'
import { createRequire } from 'node:module'
import { fileURLToPath } from 'node:url'
import { chromium } from 'playwright-core'

const __dirname = path.dirname(fileURLToPath(import.meta.url))
const uiRoot = path.resolve(__dirname, '..')
const distDir = path.join(uiRoot, 'dist')
const require = createRequire(import.meta.url)
const axeScriptPath = require.resolve('axe-core/axe.min.js')

const MIME_TYPES = {
  '.html': 'text/html; charset=utf-8',
  '.js': 'text/javascript; charset=utf-8',
  '.mjs': 'text/javascript; charset=utf-8',
  '.css': 'text/css; charset=utf-8',
  '.json': 'application/json; charset=utf-8',
  '.svg': 'image/svg+xml',
  '.png': 'image/png',
  '.woff2': 'font/woff2',
  '.txt': 'text/plain; charset=utf-8'
}

function findBrowserExecutable() {
  const envPath = process.env.ROCKPAN_A11Y_BROWSER || process.env.CHROME_PATH
  if (envPath && fs.existsSync(envPath)) {
    return envPath
  }

  const candidates = []
  if (process.platform === 'win32') {
    const localAppData = process.env.LOCALAPPDATA || ''
    candidates.push(
      'C:\\Program Files (x86)\\Microsoft\\Edge\\Application\\msedge.exe',
      'C:\\Program Files\\Microsoft\\Edge\\Application\\msedge.exe',
      'C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe',
      'C:\\Program Files (x86)\\Google\\Chrome\\Application\\chrome.exe',
      path.join(localAppData, 'Google', 'Chrome', 'Application', 'chrome.exe'),
      path.join(localAppData, 'Microsoft', 'Edge', 'Application', 'msedge.exe')
    )
  } else if (process.platform === 'darwin') {
    candidates.push(
      '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome',
      '/Applications/Microsoft Edge.app/Contents/MacOS/Microsoft Edge'
    )
  } else {
    candidates.push(
      '/usr/bin/google-chrome',
      '/usr/bin/google-chrome-stable',
      '/usr/bin/chromium',
      '/usr/bin/chromium-browser',
      '/usr/bin/microsoft-edge'
    )
  }

  for (const p of candidates) {
    if (p && fs.existsSync(p)) {
      return p
    }
  }
  return ''
}

function startStaticServer() {
  if (!fs.existsSync(path.join(distDir, 'index.html'))) {
    throw new Error(`未找到前端构建产物: ${distDir}，请先执行 pnpm --dir ui run build`)
  }
  return new Promise((resolve, reject) => {
    const server = http.createServer((req, res) => {
      const reqUrl = new URL(req.url || '/', 'http://127.0.0.1')
      let rel = decodeURIComponent(reqUrl.pathname).replace(/^\/+/, '')
      if (!rel) rel = 'index.html'
      let target = path.resolve(distDir, rel)
      if (!target.startsWith(distDir) || !fs.existsSync(target) || fs.statSync(target).isDirectory()) {
        target = path.join(distDir, 'index.html')
      }
      const ext = path.extname(target).toLowerCase()
      res.writeHead(200, { 'Content-Type': MIME_TYPES[ext] || 'application/octet-stream' })
      fs.createReadStream(target).pipe(res)
    })
    server.on('error', reject)
    server.listen(0, '127.0.0.1', () => {
      const addr = server.address()
      resolve({ server, baseUrl: `http://127.0.0.1:${addr.port}` })
    })
  })
}

function buildApiMockPayload(pathname, opts = {}) {
  const isAndroidMock = opts.os === 'android'
  const nowSec = Math.floor(Date.now() / 1000)
  const drives = [
    {
      id: 'union-demo-1',
      name: '工作合并池',
      volume_name: '工作合并池',
      driver: 'UnionPool',
      driver_title: '多盘合并池',
      status: 'ok',
      status_msg: '',
      is_temp_share: false,
      is_union_pool: true,
      union_member_count: 2,
      union_write_policy: 'most_free',
      union_read_policy: 'all_merge',
      letter: '',
      mounted: true,
      auto_mount: true,
      read_only: false,
      profile: 'stream',
      link_mode: 'auto',
      effective_link_mode: 'auto',
      proxy: '',
      proxy_mode: 'direct',
      quota: { total: 3298534883328, used: 536870912000 },
      crypt: { enabled: false, encrypt_names: false, scope_prefix: '', has_passphrase: false },
      permissions: {
        can_mkdir: true,
        can_create_file: true,
        can_rename: true,
        can_move: true,
        can_copy: true,
        can_delete: false,
        can_upload: true,
        delete_gate_enabled: false
      },
      updated_at: nowSec
    },
    {
      id: 'acc-baidu-1',
      name: '工作文档',
      volume_name: '百度网盘 - WORK',
      driver: 'BaiduNetdisk',
      driver_title: '百度网盘',
      status: 'ok',
      status_msg: '已连接',
      is_temp_share: false,
      letter: 'R:',
      mounted: true,
      auto_mount: true,
      read_only: false,
      profile: 'stream',
      link_mode: 'auto',
      effective_link_mode: 'proxy',
      proxy: '',
      quota: { total: 2199023255552, used: 429496729600 },
      crypt: { enabled: false, encrypt_names: true, scope_prefix: '/私密保险箱', has_passphrase: false },
      permissions: {
        can_mkdir: true,
        can_create_file: true,
        can_rename: true,
        can_move: true,
        can_copy: true,
        can_delete: false,
        can_upload: true,
        delete_gate_enabled: false
      },
      updated_at: nowSec
    },
    {
      id: 'acc-quark-1',
      name: '个人资料',
      driver: 'Quark',
      driver_title: '夸克网盘',
      status: 'ok',
      status_msg: '已连接',
      is_temp_share: false,
      letter: '',
      mounted: false,
      auto_mount: false,
      read_only: false,
      profile: 'transfer',
      link_mode: 'auto',
      effective_link_mode: 'direct',
      proxy: '',
      quota: { total: 1099511627776, used: 107374182400 },
      crypt: { enabled: true, encrypt_names: true, scope_prefix: '/私密保险箱', has_passphrase: true },
      permissions: {
        can_mkdir: true,
        can_create_file: true,
        can_rename: true,
        can_move: true,
        can_copy: true,
        can_delete: false,
        can_upload: true,
        delete_gate_enabled: false
      },
      updated_at: nowSec
    },
    {
      id: 'shmnt-demo1',
      name: '公开技术合集',
      driver: 'quark',
      driver_title: '夸克网盘',
      status: 'ok',
      is_temp_share: true,
      expires_at: nowSec + 86400 * 6,
      letter: '',
      mounted: true,
      auto_mount: false,
      read_only: true,
      profile: 'transfer',
      link_mode: 'proxy',
      effective_link_mode: 'proxy',
      proxy: '',
      quota: { total: 0, used: 0 },
      crypt: { enabled: false, encrypt_names: false, scope_prefix: '', has_passphrase: false },
      permissions: {
        can_mkdir: false,
        can_create_file: false,
        can_rename: false,
        can_move: false,
        can_copy: true,
        can_delete: false,
        can_upload: false,
        delete_gate_enabled: false,
        read_only_reason: '临时分享挂载仅支持只读浏览'
      },
      updated_at: nowSec
    }
  ]

  if (pathname === '/api/vault/status') {
    return {
      initialized: true,
      has_master_password: false,
      unlocked: true,
      locked: false,
      updated_at: nowSec,
      app_version: 'v2.23.0',
      git_commit: 'release-check'
    }
  }
  if (pathname === '/api/drives') {
    return {
      drives,
      free_letters: ['Y:', 'Z:'],
      profiles: [
        { name: 'stream', title: '流畅影音', description: '适合大视频直连播', dir_cache_ttl_sec: 120, default_link_mode: 'auto', force_proxy: false, max_connections: 4, chunk_bytes: 4194304, skip_post_verify: false, verify_each_file: false, max_retries: 3 },
        { name: 'obsidian', title: '笔记强一致', description: '适合笔记与代码仓高频小文件', dir_cache_ttl_sec: 15, default_link_mode: 'proxy', force_proxy: true, max_connections: 2, chunk_bytes: 1048576, skip_post_verify: false, verify_each_file: true, max_retries: 4 }
      ],
      mount_issue_hint: null
    }
  }
  if (pathname.startsWith('/api/drives/') && pathname.endsWith('/files')) {
    const segs = pathname.split('/').filter(Boolean)
    const driveId = segs[2] || 'acc-baidu-1'
    if (driveId === 'union-demo-1') {
      return {
        drive_id: 'union-demo-1',
        path: '/',
        parent_path: '',
        sort_by: 'name',
        order: 'asc',
        query: '',
        mounted: true,
        letter: '',
        read_only: false,
        allow_delete: false,
        crypt_enabled: false,
        crypt_scope_prefix: '',
        breadcrumbs: [{ label: '/', path: '/' }],
        entries: [
          { name: '跨盘融合目录', path: '/跨盘融合目录', size: 0, mod_time: nowSec, is_dir: true, category: 'dir', in_crypt_scope: false, source_drive_id: 'acc-baidu-1', source_path: '/跨盘融合目录', source_count: 2 },
          { name: '示例合集.mkv', path: '/示例合集.mkv', size: 1073741824, mod_time: nowSec - 600, is_dir: false, category: 'video', in_crypt_scope: false, source_drive_id: 'acc-baidu-1', source_path: '/视频/示例合集.mkv', source_count: 1 }
        ],
        member_errors: []
      }
    }
    if (driveId === 'acc-quark-1') {
      return {
        drive_id: 'acc-quark-1',
        path: '/',
        parent_path: '/',
        sort_by: 'name',
        order: 'asc',
        query: '',
        read_only: false,
        allow_delete: false,
        crypt_enabled: false,
        crypt_scope_prefix: '/私密保险箱',
        breadcrumbs: [{ label: '根目录', path: '/' }],
        entries: [
          { name: '云端归档资料', path: '/云端归档资料', size: 0, mod_time: nowSec, is_dir: true, category: 'dir', in_crypt_scope: false },
          { name: '备份说明.md', path: '/备份说明.md', size: 2048, mod_time: nowSec - 600, is_dir: false, category: 'doc', in_crypt_scope: false },
          { name: '示例封面图.png', path: '/示例封面图.png', size: 16384, mod_time: nowSec - 900, is_dir: false, category: 'image', in_crypt_scope: false }
        ]
      }
    }
    return {
      drive_id: 'acc-baidu-1',
      path: '/',
      parent_path: '/',
      sort_by: 'name',
      order: 'asc',
      query: '',
      read_only: false,
      allow_delete: false,
      crypt_enabled: false,
      crypt_scope_prefix: '/私密保险箱',
      breadcrumbs: [{ label: '根目录', path: '/' }],
      entries: [
        { name: '私密保险箱', path: '/私密保险箱', size: 0, mod_time: nowSec, is_dir: true, category: 'dir', in_crypt_scope: true },
        { name: '项目设计与规范文档.pdf', path: '/项目设计与规范文档.pdf', size: 4280320, mod_time: nowSec - 1200, is_dir: false, category: 'doc', hash: 'sha256:demo', in_crypt_scope: false },
        { name: '示例宣传短片.mp4', path: '/示例宣传短片.mp4', size: 536870912, mod_time: nowSec - 3600, is_dir: false, category: 'video', in_crypt_scope: false }
      ]
    }
  }
  if (pathname === '/api/accounts') {
    return {
      accounts: [
        { id: 'acc-baidu-1', driver: 'BaiduNetdisk', label: '工作文档', proxy: '', primary_driver: 'BaiduNetdisk', backup_driver: '', status: 'ok', status_msg: '', updated_at: nowSec },
        { id: 'acc-quark-1', driver: 'Quark', label: '个人资料', proxy: '', primary_driver: 'Quark', backup_driver: '', status: 'ok', status_msg: '', updated_at: nowSec }
      ],
      free_letters: ['Y:', 'Z:']
    }
  }
  if (pathname === '/api/mounts') {
    return {
      mounts: [
        { id: 'mnt-1', account_id: 'acc-baidu-1', account_label: '工作文档', driver: 'BaiduNetdisk', vfs_path: '/baidu-1', letter: 'R:', profile: 'stream', link_mode: 'auto', effective_link_mode: 'proxy', read_only: false, auto_mount: true, active: true },
        { id: 'mnt-2', account_id: 'acc-quark-1', account_label: '个人资料', driver: 'Quark', vfs_path: '/quark-1', letter: '', profile: 'transfer', link_mode: 'auto', effective_link_mode: 'direct', read_only: false, auto_mount: false, active: false }
      ],
      free_letters: ['Y:', 'Z:'],
      profiles: []
    }
  }
  if (pathname === '/api/share/settings') {
    return {
      direct_link_opt_in: false,
      temp_mounts: [
        { id: 'shmnt-demo1', account_id: 'acc-quark-1', provider: 'quark', share_id: 'demo1', clean_url: 'https://pan.quark.cn/s/demo1', title: '公开技术合集', vfs_path: '/share-demo1', created_at: nowSec - 3600, expires_at: nowSec + 86400 * 6, active: true }
      ]
    }
  }
  if (pathname === '/api/preflight') {
    if (isAndroidMock) {
      return {
        os: 'android',
        ready: true,
        backend: 'saf',
        winfsp_installed: false,
        is_elevated: false,
        gateway_addr: '127.0.0.1:8730',
        accounts_count: 2,
        active_mounts_count: 1,
        app_version: 'v2.23.0',
        git_commit: 'release-check',
        items: [
          { key: 'android_saf_provider', title: '系统级 DocumentsProvider 存储入口', status: 'ok', current: 'content://io.rockpan.documents', recommended: '已启用', message: '已挂载网盘已注册至系统文件菜单' },
          { key: 'android_notifications', title: '常驻保活与传输通知权限', status: 'warn', current: '未授予通知权限', recommended: '允许常驻通知', message: 'Android 13+ 需允许通知权限' },
          { key: 'android_local_storage', title: '手机相册与本地目录自动备份权限', status: 'warn', current: '未开启所有文件访问', recommended: '仅备份时按需授权', message: '可通过上方按钮一键授权相册目录访问' }
        ]
      }
    }
    return {
      os: 'windows',
      ready: true,
      backend: 'webdav',
      winfsp_installed: false,
      winfsp_compiled: false,
      is_elevated: false,
      gateway_addr: '127.0.0.1:8730',
      accounts_count: 2,
      active_mounts_count: 1,
      app_version: 'v2.23.0',
      git_commit: 'release-check',
      items: [
        { key: 'webclient_service', title: 'WebClient 系统服务', status: 'ok', current: 'Running', recommended: 'Running', message: '盘符挂载通道就绪' },
        { key: 'winfsp_runtime', title: 'WinFsp 内核扩展（可选）', status: 'warn', current: '未安装', recommended: '推荐安装', message: '如需挂载超 4GB 大文件写入建议安装', fix_powershell: 'winget install WinFsp.WinFsp' }
      ]
    }
  }
  if (pathname === '/api/system/winfsp/status') {
    return {
      os: isAndroidMock ? 'android' : 'windows',
      arch: 'amd64',
      supported: !isAndroidMock,
      installed: false,
      dll_present: false,
      compiled_in: !isAndroidMock,
      winget_available: !isAndroidMock,
      release_page_url: 'https://github.com/winfsp/winfsp/releases/latest',
      winget_command: 'winget install --id WinFsp.WinFsp -e --accept-source-agreements --accept-package-agreements',
      recommended_method: isAndroidMock ? 'manual' : 'winget',
      installer_state: 'idle',
      message: isAndroidMock ? '当前环境非 Windows 桌面端' : '尚未安装 WinFsp 挂载驱动'
    }
  }
  if (pathname === '/api/settings/update/status') {
    return {
      self_update_supported: !isAndroidMock,
      update_task: { status: 'idle', downloaded_bytes: 0, total_bytes: 0 },
      staged_update: null
    }
  }
  if (pathname === '/api/diagnostics/summary') {
    return {
      generated_at: new Date().toISOString(),
      schema_version: '1.1',
      summary_text: 'RockPan 脱敏诊断摘要 (schema 1.1)\n版本: v2.23.0 (release-check) | 挂载状态: ready=true',
      included_files: ['summary.txt', 'manifest.json', 'preflight.json', 'mounts.json', 'drivers_health.json', 'xfer_summary.json', 'perf_runtime.json', 'recent_logs.jsonl'],
      log_count: 12,
      alert_count: 0,
      redaction_policy: 'strict-zero-credential-vault-redact'
    }
  }
  if (pathname === '/api/settings/developer-mode') {
    return { enabled: false }
  }
  if (pathname === '/api/settings/mcp' || pathname === '/api/settings/mcp/rotate') {
    return {
      enabled: false,
      running: false,
      listen_addr: '127.0.0.1:8732',
      actual_addr: '',
      endpoint_url: 'http://127.0.0.1:8732/mcp',
      allow_lan: false,
      mode: 'read_only',
      restrict_drives: false,
      allowed_drive_ids: [],
      allowed_local_dirs: [],
      auth_configured: false,
      auth_key_masked: '',
      auth_from_env: false,
      tool_count: 41,
      resource_count: 4,
      vault_locked: false,
      request_count: 0,
      last_call_at: 0,
      active_sessions: 0,
      updated_at: 0,
      client_snippets: {
        streamable_http: '{}',
        claude_desktop: '{}',
        cursor: '{}',
        stdio_command: 'RockPan.exe --mcp-stdio'
      }
    }
  }
  if (pathname === '/api/settings/update') {
    return {
      current_version: 'v2.23.0',
      git_commit: 'release-check',
      release_api_url: '',
      effective_url: 'https://api.github.com/repos/lcq3327/rockpan/releases/latest',
      use_proxy: false,
      self_update_supported: !isAndroidMock
    }
  }
  if (pathname === '/api/storage/quotas') {
    return {
      items: [
        { account_id: 'acc-baidu-1', driver: 'BaiduNetdisk', label: '工作文档', quota_supported: true, total_bytes: 2199023255552, used_bytes: 429496729600, free_bytes: 1769526525952, indexed_bytes: 21474836480 },
        { account_id: 'acc-quark-1', driver: 'Quark', label: '个人资料', quota_supported: true, total_bytes: 1099511627776, used_bytes: 107374182400, free_bytes: 992137445376, indexed_bytes: 10737418240 }
      ]
    }
  }
  if (pathname === '/api/unions') {
    return {
      pools: [
        {
          id: 'union-a11y-1',
          name: '常用影音融合池',
          members: [
            { account_id: 'acc-baidu-1', root_path: '/视频', priority: 1, read_only: false },
            { account_id: 'acc-quark-1', root_path: '/Media', priority: 2, read_only: false }
          ],
          write_policy: 'most_free',
          read_policy: 'all_merge',
          enabled: true,
          created_at: nowSec - 3600,
          updated_at: nowSec
        }
      ]
    }
  }
  if (pathname.startsWith('/api/unions/') && pathname.endsWith('/ls')) {
    return {
      ok: true,
      pool_id: 'union-a11y-1',
      path: '/',
      entries: [
        { name: '示例合集.mkv', path: '/示例合集.mkv', size: 1073741824, mod_time: nowSec - 600, is_dir: false, source_account_id: 'acc-baidu-1', source_vfs_path: '/baidu-1/视频/示例合集.mkv', source_count: 1 }
      ],
      member_errors: []
    }
  }
  if (pathname.startsWith('/api/drives/') && pathname.endsWith('/batch-rename/preview')) {
    return {
      has_conflict: false,
      items: [
        { src_path: '/项目设计与规范文档.pdf', dst_path: '/[归档]_项目设计与规范文档.pdf', src_name: '项目设计与规范文档.pdf', dst_name: '[归档]_项目设计与规范文档.pdf', status: 'ok' }
      ]
    }
  }
  if (pathname.startsWith('/api/drives/') && pathname.endsWith('/batch-rename/execute')) {
    return { ok: true, batch_id: 'br-a11y-1', renamed_count: 1 }
  }
  if (pathname.startsWith('/api/drives/') && pathname.endsWith('/batch-rename/rollback')) {
    return { ok: true, restored_count: 1 }
  }
  if (pathname === '/api/vfs/diff') {
    return {
      truncated: false,
      items: [
        { rel_path: '新增报告.pdf', is_dir: false, category: 'only_left', left_size: 1048576, right_size: 0, left_mtime: nowSec - 120, right_mtime: 0 },
        { rel_path: '草稿.md', is_dir: false, category: 'size_or_time_diff', left_size: 4096, right_size: 2048, left_mtime: nowSec - 60, right_mtime: nowSec - 300 }
      ]
    }
  }
  if (pathname === '/api/trash') {
    return {
      allow_delete: false,
      items: [
        { id: 'tr-a11y-1', account_id: 'acc-baidu-1', track: 'vfs_soft', is_encrypted: false, display_name: '旧版会议纪要.docx', orig_vfs_path: '/baidu-1/会议/旧版会议纪要.docx', trash_vfs_path: '/baidu-1/.rockpan_trash/tr-1', size_bytes: 524288, is_dir: false, deleted_at: nowSec - 3600, expires_at: nowSec + 86400 * 29 }
      ]
    }
  }
  if (pathname === '/api/trash/restore') {
    return { ok: true, restored: 1 }
  }
  if (pathname === '/api/trash/purge') {
    return { ok: true, purged: 0 }
  }
  if (pathname === '/api/auto-rules') {
    return {
      rules: [
        { id: 'ar-a11y-1', name: '摄影照片自动备份', source_kind: 'local', source_account_id: '', source_dir: 'D:\\Photos', target_account_id: 'acc-baidu-1', target_dir: '/baidu-1/相册备份', action: 'copy_to', match_exts: ['.jpg', '.png'], match_regex: '', min_bytes: 0, max_bytes: 0, min_age_sec: 60, schedule_cron: '*/30 * * * *', wifi_only: false, enabled: true, last_run_at: nowSec - 1800 }
      ]
    }
  }
  if (pathname === '/api/offline-tasks') {
    return {
      tasks: [
        { id: 'off-a11y-1', account_id: 'acc-baidu-1', mode: 'aria2_relay', source_url: 'https://example.com/debian.iso', target_vfs_dir: '/baidu-1/Downloads', task_name: 'debian.iso', remote_task_id: 'gid-1', xfer_task_id: '', status: 'running', progress_pct: 48, total_bytes: 671088640, err_msg: '', created_at: nowSec - 300, updated_at: nowSec - 10 },
        { id: 'off-a11y-2', account_id: 'acc-quark-1', mode: 'native_cloud', source_url: 'magnet:?xt=urn:btih:demo', target_vfs_dir: '/quark-1', task_name: 'opensource-dataset.tar', remote_task_id: 'pp-1', xfer_task_id: '', status: 'done', progress_pct: 100, total_bytes: 1073741824, err_msg: '', created_at: nowSec - 900, updated_at: nowSec - 60 }
      ],
      capabilities: { 'acc-baidu-1': 'aria2_relay', 'acc-quark-1': 'aria2_relay' },
      aria2_endpoint: 'http://127.0.0.1:16800/jsonrpc'
    }
  }
  if (pathname === '/api/media/prefs') {
    return { playback_rate: 1, auto_play_next: true, subtitle_lang: 'zh', volume: 1 }
  }
  if (pathname === '/api/storage/analytics') {
    return {
      total_indexed_bytes: 536870912,
      by_account: [],
      top_files: [],
      cold_files: [],
      empty_dirs: []
    }
  }
  if (pathname.startsWith('/api/drives/') && pathname.endsWith('/stream-url')) {
    return {
      ok: true,
      stream_url: '/s/a11y-demo-stream',
      proxy_stream_url: '/s/a11y-demo-stream?proxy=1',
      mime_type: 'video/mp4',
      file_name: '示例宣传短片.mp4',
      size: 536870912,
      media_kind: 'video',
      inline_supported: true,
      qualities: [
        { id: 'original', label: '原画', url: '/s/a11y-demo-stream?proxy=1', type: 'native', is_default: true },
        { id: 'auto', label: '云端自动', url: '/s-hls/a11y-demo/index.m3u8', type: 'hls' }
      ]
    }
  }
  if (pathname === '/api/settings/proxy') {
    return {
      enabled: false,
      type: 'http',
      host: '',
      port: 7890,
      username: '',
      has_auth_pass: false,
      proxied_drive_ids: [],
      effective_url: '',
      drives: [
        { drive_id: 'acc-baidu-1', name: '工作文档', driver: 'BaiduNetdisk', driver_title: '百度网盘', proxy_mode: 'direct', use_proxy: false },
        { drive_id: 'acc-quark-1', name: '个人资料', driver: 'Quark', driver_title: '夸克网盘', proxy_mode: 'direct', use_proxy: false },
      ],
    }
  }
  if (pathname === '/api/probes/summary') {
    return { total: 2, alert_count: 0, running: false, items: [], alerts: [] }
  }
  if (pathname === '/api/xfer/tasks') {
    return {
      tasks: [
        { id: 'xf-1', account_id: 'acc-baidu-1', direction: 'download', local_path: 'D:\\Downloads\\示例视频.mp4', vfs_path: '/baidu-1/示例宣传短片.mp4', total_bytes: 536870912, done_bytes: 268435456, status: 'running', err_msg: '', speed_bps: 10485760, eta_sec: 25, reconnects: 0, playable: true, sequential_play: true, active_chunks: 4, updated_at: nowSec },
        { id: 'xf-3', account_id: 'acc-quark-1', direction: 'cloud_copy', local_path: '', src_vfs_path: '/baidu-1/设计方案.zip', vfs_path: '/quark-1/设计方案.zip', conflict_policy: 'rename', batch_id: 'cb-demo1', stage: 'streaming', total_bytes: 20971520, done_bytes: 10485760, status: 'running', err_msg: '', speed_bps: 5242880, eta_sec: 2, updated_at: nowSec },
        { id: 'xf-2', account_id: 'acc-quark-1', direction: 'upload', local_path: 'D:\\Docs\\设计规范.pdf', vfs_path: '/quark-1/设计规范.pdf', total_bytes: 4280320, done_bytes: 4280320, status: 'done', err_msg: '', updated_at: nowSec - 600 }
      ],
      summary: { total_download_bps: 15728640, total_upload_bps: 5242880, active_downloads: 2, active_uploads: 1 },
      speed_tier: 'normal',
      active_chunk_workers: 4
    }
  }
  if (pathname === '/api/xfer/cloud-settings') {
    return { default_conflict_policy: 'rename', stage_threshold_bytes: 52428800 }
  }
  if (pathname === '/api/xfer/cloud-batch') {
    return {
      batch_id: 'cb-drag-1',
      mode: 'copy',
      enqueued_count: 1,
      created_dirs: 0,
      skipped_count: 0,
      tasks: []
    }
  }
  if (pathname === '/api/backups' || pathname === '/api/backup/jobs') {
    return {
      jobs: [
        { id: 'bk-cloud-1', source_kind: 'cloud', source_account_id: 'acc-baidu-1', source_vfs_dir: '/baidu-1/工作文档', account_id: 'acc-quark-1', label: '工作文档多盘冗余同步', local_dir: '', remote_vfs_dir: '/quark-1/冗余备份', enabled: true, schedule_cron: '0 */6 * * *', delete_policy: 'keep', verify_hash: true, wifi_only: false, last_run_at: nowSec - 900, last_status: '扫描 18 个文件：新增/更新入队 1 个，未变更跳过 17 个', created_at: nowSec - 86400 },
        { id: 'bk-1', source_kind: 'local', account_id: 'acc-baidu-1', label: '工作文档本地备份', local_dir: 'D:\\WorkDocs', remote_vfs_dir: '/baidu-1/Backup', enabled: true, delete_policy: 'keep', verify_hash: true, wifi_only: false, last_run_at: nowSec - 1800, last_status: '已同步 12 个文件', created_at: nowSec - 172800 }
      ]
    }
  }
  if (pathname.startsWith('/api/backups/') && pathname.endsWith('/state')) {
    return { job_id: 'bk-cloud-1', total: 18, synced_count: 18, failed_count: 0, states: [] }
  }
  if (pathname.startsWith('/api/backups/') && pathname.endsWith('/failures')) {
    return { job_id: 'bk-cloud-1', count: 0, failures: [] }
  }
  if (pathname === '/api/gateway/lan') {
    return { enabled: false, active: false, bind_ip: '192.168.1.10', port: 8730, base_url: '', basic_user: 'rockpan', has_credential: true, candidate_ips: ['192.168.1.10'], source_code_path: '/SOURCE-CODE.txt', source_code_notice: '开启后将在根目录暴露只读 /SOURCE-CODE.txt。' }
  }
  if (pathname === '/api/mobile/lan-candidates') {
    return { gateway_addr: '127.0.0.1:8730', candidates: ['http://192.168.1.10:8730/'], lan_notice: '仅限可信局域网访问' }
  }
  if (pathname === '/api/mobile/pair/peers') {
    return { peers: [] }
  }
  if (pathname === '/api/settings/download-path') {
    return {
      default_download_dir: isAndroidMock ? '/storage/emulated/0/Download' : 'D:\\Downloads',
      use_last_download_dir: true,
      last_download_dir: isAndroidMock ? '/storage/emulated/0/Download/RockPan' : 'D:\\Downloads\\RockPan',
      effective_dir: isAndroidMock ? '/storage/emulated/0/Download/RockPan' : 'D:\\Downloads\\RockPan',
      updated_at: nowSec
    }
  }
  if (pathname === '/api/external/settings') {
    return {
      rpc_endpoint: 'http://127.0.0.1:16800/jsonrpc',
      has_rpc_secret: true,
      default_dir: 'D:\\Downloads',
      player_path: '',
      detected_players: [{ name: 'PotPlayer', path: 'C:\\Program Files\\DAUM\\PotPlayer\\PotPlayerMini64.exe' }],
      presets: [
        { id: 'motrix', label: 'Motrix 默认 (16800)', rpc_endpoint: 'http://127.0.0.1:16800/jsonrpc' },
        { id: 'aria2', label: 'Aria2 默认 (6800)', rpc_endpoint: 'http://127.0.0.1:6800/jsonrpc' }
      ],
      os: isAndroidMock ? 'android' : 'windows'
    }
  }
  if (pathname === '/api/vfs/settings') {
    return { allow_delete: false }
  }
  if (pathname === '/api/drives/connect/catalog') {
    return {
      primary: [
        {
          driver: 'BaiduNetdisk',
          name: '百度网盘',
          tier: 'primary',
          tagline: '高速直链下载与官方分片上传',
          primary_method: 'native_qr',
          primary_label: '手机扫码直登',
          primary_hint: '手机扫码绑定',
          fallback_methods: isAndroidMock
            ? [
                {
                  method: 'manual_token',
                  label: '手动凭据',
                  hint: '粘贴 Token 或 Cookie 凭据'
                }
              ]
            : [],
          needs_proxy: false,
          requires_online_opt_in: false,
          supports_root_dir: true,
          supports_backup_driver: false
        }
      ],
      extended: [
        {
          driver: 'Quark',
          name: '夸克网盘',
          tier: 'extended',
          tagline: '高清音视频流畅中继',
          primary_method: 'native_qr',
          primary_label: '手机扫码直登',
          primary_hint: '扫码绑定',
          fallback_methods: [],
          needs_proxy: false,
          requires_online_opt_in: false,
          supports_root_dir: true,
          supports_backup_driver: false
        },
        {
          driver: 'Onedrive',
          name: 'OneDrive',
          tier: 'extended',
          tagline: '支持 Microsoft OneDrive 国际版与世纪互联',
          primary_method: 'onedrive_token',
          primary_label: 'OAuth 凭据接入',
          primary_hint: '填写自建应用凭据',
          fallback_methods: [],
          needs_proxy: true,
          requires_online_opt_in: false,
          supports_root_dir: true,
          supports_backup_driver: false
        },
        {
          driver: 'PikPak',
          name: 'PikPak 云盘',
          tier: 'extended',
          tagline: '海外高速云存储，支持独立代理通道',
          primary_method: 'password',
          primary_label: '账号密码登录',
          primary_hint: '输入账号密码登录',
          fallback_methods: [],
          needs_proxy: true,
          requires_online_opt_in: false,
          supports_root_dir: true,
          supports_backup_driver: false
        },
        {
          driver: 'S3',
          name: 'S3 对象存储',
          tier: 'extended',
          tagline: '兼容 Cloudflare R2 / MinIO / 阿里云 OSS / AWS S3',
          primary_method: 's3_config',
          primary_label: '密钥配置接入',
          primary_hint: '填写 Endpoint、Bucket 与密钥',
          fallback_methods: [],
          needs_proxy: false,
          requires_online_opt_in: false,
          supports_root_dir: true,
          supports_backup_driver: false
        }
      ],
      capabilities: { baidu: { mode: 'official' }, aliyun: { mode: 'official' } },
      free_letters: ['S:', 'T:'],
      developer_mode: false
    }
  }
  if (pathname === '/api/mobile/rom-guides') {
    return {
      matched: { vendor_key: 'xiaomi', display_name: '小米 / HyperOS', primary_intent: '', vendor_component: '', summary: '关闭神隐模式限制', steps: ['允许自启动', '省电策略选无限制'] },
      guides: [{ vendor_key: 'xiaomi', display_name: '小米 / HyperOS', primary_intent: '', vendor_component: '', summary: '关闭神隐模式限制', steps: ['允许自启动', '省电策略选无限制'] }]
    }
  }
  if (pathname === '/api/sync-pairs') {
    return {
      pairs: [
        {
          id: 'sp-a11y-1',
          name: '工作笔记本双向同步',
          local_dir: 'D:\\SyncNotes',
          account_id: 'acc-baidu-1',
          remote_dir: '/baidu-1/Notes',
          device_id: 'desktop-main',
          conflict_policy: 'keep_both',
          delete_policy: 'trash_only',
          ignore_rules: '*.tmp\n*.part',
          schedule_cron: '*/15 * * * *',
          wifi_only: false,
          enabled: true,
          last_run_at: nowSec - 600,
          last_status: 'ok',
          last_summary: '推送 1 个，跳过 12 个',
          created_at: nowSec - 86400,
          updated_at: nowSec - 600
        }
      ]
    }
  }
  if (pathname.startsWith('/api/sync-pairs/') && pathname.endsWith('/conflicts')) {
    return { conflicts: [] }
  }
  if (pathname === '/api/offline-cache') {
    return {
      cap_bytes: 536870912,
      used_bytes: 4280320,
      items: [
        {
          id: 'oc-a11y-1',
          account_id: 'acc-baidu-1',
          vfs_path: '/baidu-1/项目设计与规范文档.pdf',
          local_cache_path: 'offline_cache/oc-a11y-1.pdf',
          size_bytes: 4280320,
          remote_mtime: nowSec - 1200,
          remote_hash: 'sha256:demo',
          status: 'cached',
          pinned: true,
          last_accessed_at: nowSec - 300,
          updated_at: nowSec - 300
        }
      ]
    }
  }
  if (pathname === '/api/mobile/photo-backup') {
    return {
      config: {
        id: 'mobile-photo-default',
        account_id: 'acc-baidu-1',
        target_dir: '/baidu-1/手机相册备份',
        source_dirs: ['/storage/emulated/0/DCIM/Camera', '/storage/emulated/0/Pictures'],
        wifi_only: true,
        charging_only: false,
        battery_min_pct: 20,
        interval_min: 30,
        enabled: true,
        last_scan_at: nowSec - 1800,
        uploaded_count: 14,
        skipped_count: 120,
        last_err: '',
        updated_at: nowSec - 1800
      }
    }
  }
  if (pathname === '/api/console/status') {
    return {
      headless: false,
      web_console_enabled: false,
      api_addr: '127.0.0.1:8731',
      gateway_addr: '127.0.0.1:8730',
      allowed_hosts: [],
      trusted_proxies: [],
      active_shares: 1
    }
  }
  if (pathname === '/api/console/shares') {
    return {
      shares: [
        {
          id: 'csl-a11y-1',
          account_id: 'acc-baidu-1',
          vfs_path: '/baidu-1/项目设计与规范文档.pdf',
          title: '技术架构设计分享',
          is_dir: false,
          has_pass: true,
          expires_at: nowSec + 86400 * 7,
          max_downloads: 50,
          download_count: 2,
          enabled: true,
          created_at: nowSec - 3600
        }
      ]
    }
  }
  return {}
}

async function runAxeAudit(page, axeContent, label) {
  await page.evaluate(() => {
    window.__rockpanRunAxe = async () => {
      return await window.axe.run(document, {
        runOnly: { type: 'tag', values: ['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa'] }
      })
    }
  })
  const res = await page.evaluate(async () => await window.__rockpanRunAxe())
  const blocking = res.violations.filter((v) => v.impact === 'serious' || v.impact === 'critical')
  const minor = res.violations.length - blocking.length
  console.log(`[a11y] ${label}: blocking=${blocking.length}, other=${minor}, passes=${res.passes.length}`)
  if (blocking.length > 0) {
    for (const v of blocking) {
      console.error(`  [${v.impact}] ${v.id}: ${v.help} (${v.helpUrl})`)
      for (const node of v.nodes) {
        console.error(`    target: ${node.target.join(' ')}`)
        console.error(`    summary: ${node.failureSummary}`)
      }
    }
  }
  return { label, blocking }
}

async function assertNoHorizontalOverflow(page, label) {
  const info = await page.evaluate(() => ({
    scrollWidth: document.documentElement.scrollWidth,
    innerWidth: window.innerWidth
  }))
  if (info.scrollWidth > info.innerWidth + 1) {
    throw new Error(`[a11y] ${label} 存在横向溢出: scrollWidth=${info.scrollWidth} > innerWidth=${info.innerWidth}`)
  }
}

async function attachMockApiRouter(page, opts = {}) {
  const cloudBatchCalls = opts.cloudBatchCalls ?? []
  const quickNow = Math.floor(Date.now() / 1000)
  const quickDriveMeta = {
    'acc-baidu-1': { drive_name: '工作文档', drive_title: '百度网盘', drive_letter: 'R:', mounted: true },
    'acc-quark-1': { drive_name: '个人资料', drive_title: '夸克网盘', drive_letter: '', mounted: false },
    'shmnt-demo1': { drive_name: '公开技术合集', drive_title: '夸克网盘', drive_letter: '', mounted: true, is_temp_share: true }
  }
  const normQuickPath = (p) => {
    const s = String(p || '/').trim().replaceAll('\\', '/')
    if (!s || s === '/') return '/'
    const trimmed = s.replace(/^\/+|\/+$/g, '')
    return trimmed ? `/${trimmed}` : '/'
  }
  let quickFavorites = [
    {
      drive_id: 'acc-baidu-1',
      path: '/私密保险箱',
      name: '私密保险箱',
      is_dir: true,
      category: '',
      size: 0,
      in_crypt_scope: true,
      timestamp: quickNow - 120,
      drive_name: '工作文档',
      drive_title: '百度网盘',
      drive_letter: 'R:',
      mounted: true
    }
  ]
  let quickRecents = [
    {
      drive_id: 'acc-baidu-1',
      path: '/项目设计与规范文档.pdf',
      name: '项目设计与规范文档.pdf',
      is_dir: false,
      category: 'doc',
      size: 2457600,
      in_crypt_scope: false,
      timestamp: quickNow - 45,
      drive_name: '工作文档',
      drive_title: '百度网盘',
      drive_letter: 'R:',
      mounted: true
    }
  ]
  let emptyDirScanState = {
    id: 'emptys-a11y-1',
    status: 'completed',
    started_at: quickNow - 120,
    finished_at: quickNow - 90,
    total_drives: 2,
    scanned_drives: 2,
    scanned_dirs: 28,
    skipped_dirs: 0,
    empty_count: 2,
    leaf_empty_count: 1,
    nested_empty_count: 1,
    current_drive: '',
    current_path: '',
    truncated: false,
    drive_statuses: [
      { drive_id: 'acc-baidu-1', drive_name: '工作文档', drive_title: '百度网盘', status: 'done', scanned_dirs: 18, skipped_dirs: 0, empty_count: 2 },
      { drive_id: 'acc-quark-1', drive_name: '个人资料', drive_title: '夸克网盘', status: 'done', scanned_dirs: 10, skipped_dirs: 0, empty_count: 0 }
    ],
    items: [
      {
        account_id: 'acc-baidu-1',
        drive_id: 'acc-baidu-1',
        drive_name: '工作文档',
        drive_title: '百度网盘',
        drive_letter: 'U:',
        mounted: true,
        vfs_path: '/baidu-1/归档空目录/空子层',
        path: '/归档空目录/空子层',
        name: '空子层',
        depth: 2,
        kind: 'leaf_empty',
        empty_subdir_count: 0,
        can_delete: true,
        verified_at: quickNow - 90
      },
      {
        account_id: 'acc-baidu-1',
        drive_id: 'acc-baidu-1',
        drive_name: '工作文档',
        drive_title: '百度网盘',
        drive_letter: 'U:',
        mounted: true,
        vfs_path: '/baidu-1/归档空目录',
        path: '/归档空目录',
        name: '归档空目录',
        depth: 1,
        kind: 'nested_empty',
        empty_subdir_count: 1,
        can_delete: true,
        verified_at: quickNow - 90
      }
    ]
  }
  let dedupeScanState = {
    id: 'dedupe-a11y-1',
    status: 'completed',
    match_mode: 'smart',
    min_size_bytes: 1048576,
    include_encrypted: false,
    started_at: quickNow - 30,
    finished_at: quickNow - 18,
    total_drives: 2,
    scanned_drives: 2,
    scanned_dirs: 18,
    scanned_files: 128,
    scanned_bytes: 536870912,
    current_drive: '',
    current_path: '',
    truncated: false,
    group_count: 2,
    exact_group_count: 1,
    likely_group_count: 1,
    duplicate_file_count: 2,
    reclaimable_bytes: 62914560,
    drive_statuses: [
      { drive_id: 'acc-baidu-1', drive_name: '工作文档', drive_title: '百度网盘', status: 'done', scanned_dirs: 10, scanned_files: 76, scanned_bytes: 335544320 },
      { drive_id: 'acc-quark-1', drive_name: '个人资料', drive_title: '夸克网盘', status: 'done', scanned_dirs: 8, scanned_files: 52, scanned_bytes: 201326592 }
    ],
    groups: [
      {
        id: 'grp-exact-1',
        match_type: 'hash',
        confidence: 'exact',
        signature: 'sha256:4f9a8c12e01b77c9082b44e8c9d01a3f229b6f00d31a',
        name: '设计原稿.psd',
        category: 'image',
        size: 52428800,
        reclaimable_bytes: 52428800,
        cross_drive: true,
        deletable_count: 2,
        files: [
          {
            drive_id: 'acc-baidu-1',
            drive_name: '工作文档',
            drive_title: '百度网盘',
            drive_letter: 'R:',
            mounted: true,
            path: '/项目归档/设计原稿.psd',
            name: '设计原稿.psd',
            size: 52428800,
            mod_time: quickNow - 600,
            category: 'image',
            hash: 'sha256:4f9a8c12e01b77c9082b44e8c9d01a3f229b6f00d31a',
            in_crypt_scope: false,
            can_delete: true
          },
          {
            drive_id: 'acc-quark-1',
            drive_name: '个人资料',
            drive_title: '夸克网盘',
            drive_letter: '',
            mounted: false,
            path: '/备份/设计原稿.psd',
            name: '设计原稿.psd',
            size: 52428800,
            mod_time: quickNow - 7200,
            category: 'image',
            hash: 'sha256:4f9a8c12e01b77c9082b44e8c9d01a3f229b6f00d31a',
            in_crypt_scope: false,
            can_delete: true
          }
        ]
      },
      {
        id: 'grp-likely-1',
        match_type: 'name_size',
        confidence: 'likely',
        signature: 'name_size:技术手册.pdf:10485760',
        name: '技术手册.pdf',
        category: 'doc',
        size: 10485760,
        reclaimable_bytes: 10485760,
        cross_drive: true,
        deletable_count: 1,
        files: [
          {
            drive_id: 'acc-baidu-1',
            drive_name: '工作文档',
            drive_title: '百度网盘',
            drive_letter: 'R:',
            mounted: true,
            path: '/技术手册.pdf',
            name: '技术手册.pdf',
            size: 10485760,
            mod_time: quickNow - 1800,
            category: 'doc',
            in_crypt_scope: false,
            can_delete: true
          },
          {
            drive_id: 'shmnt-demo1',
            drive_name: '公开技术合集',
            drive_title: '夸克网盘',
            drive_letter: '',
            mounted: true,
            path: '/技术手册.pdf',
            name: '技术手册.pdf',
            size: 10485760,
            mod_time: quickNow - 3600,
            category: 'doc',
            in_crypt_scope: false,
            can_delete: false,
            delete_disabled_reason: '临时分享挂载仅支持只读浏览'
          }
        ]
      }
    ]
  }

  let mockMarkdownText =
    '# 备份说明\n\n> 安全沙箱 Markdown 预览\n\n- 支持标题、列表与代码块\n- 自动拦截危险协议：[安全外链](https://example.com) / [危险链接](javascript:alert(1))\n\n```sh\nrockpan --verify\n```\n'
  let mockMarkdownModTime = quickNow - 600
  const mockMediaProgress = new Map()
  const mockThumbPng = Buffer.from(
    'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+X2dIAAAAASUVORK5CYII=',
    'base64'
  )

  let mockAutoIndexEnabled = true
  const mockSearchPool = [
    {
      drive_id: 'acc-baidu-1',
      drive_name: '工作文档',
      name: '示例宣传短片.mp4',
      path: '/示例宣传短片.mp4',
      size: 536870912,
      mod_time: quickNow - 3600,
      is_dir: false,
      category: 'video',
      source: 'index'
    },
    {
      drive_id: 'acc-quark-1',
      drive_name: '个人资料',
      name: '备份说明.md',
      path: '/备份说明.md',
      size: 2048,
      mod_time: quickNow - 600,
      is_dir: false,
      category: 'doc',
      source: 'index'
    }
  ]

  await page.route('**/api/**', async (route) => {
    const u = new URL(route.request().url())
    const method = route.request().method()
    if (
      u.pathname === '/api/quick-access' ||
      u.pathname === '/api/quick-access/favorites' ||
      u.pathname === '/api/quick-access/recents'
    ) {
      const parseBody = () => {
        try {
          return JSON.parse(route.request().postData() || '{}')
        } catch {
          return {}
        }
      }
      if (u.pathname === '/api/quick-access/favorites' && method === 'POST') {
        const body = parseBody()
        const p = normQuickPath(body.path)
        const dm = quickDriveMeta[body.drive_id] || quickDriveMeta['acc-baidu-1']
        const entry = {
          drive_id: body.drive_id,
          path: p,
          name: body.name || dm.drive_name,
          is_dir: Boolean(body.is_dir),
          category: body.category || '',
          size: Number(body.size || 0),
          in_crypt_scope: Boolean(body.in_crypt_scope),
          timestamp: Math.floor(Date.now() / 1000),
          ...dm
        }
        quickFavorites = [
          entry,
          ...quickFavorites.filter((it) => !(it.drive_id === entry.drive_id && normQuickPath(it.path) === p))
        ]
      } else if (u.pathname === '/api/quick-access/favorites' && method === 'DELETE') {
        const body = parseBody()
        const did = u.searchParams.get('drive_id') || body.drive_id || ''
        const p = normQuickPath(u.searchParams.get('path') || body.path || '/')
        quickFavorites = quickFavorites.filter((it) => !(it.drive_id === did && normQuickPath(it.path) === p))
      } else if (u.pathname === '/api/quick-access/recents' && method === 'POST') {
        const body = parseBody()
        const p = normQuickPath(body.path)
        const dm = quickDriveMeta[body.drive_id] || quickDriveMeta['acc-baidu-1']
        const entry = {
          drive_id: body.drive_id,
          path: p,
          name: body.name || dm.drive_name,
          is_dir: Boolean(body.is_dir),
          category: body.category || '',
          size: Number(body.size || 0),
          in_crypt_scope: Boolean(body.in_crypt_scope),
          timestamp: Math.floor(Date.now() / 1000),
          ...dm
        }
        quickRecents = [
          entry,
          ...quickRecents.filter((it) => !(it.drive_id === entry.drive_id && normQuickPath(it.path) === p))
        ].slice(0, 20)
      } else if (u.pathname === '/api/quick-access/recents' && method === 'DELETE') {
        const clearAll = u.searchParams.get('clear') === '1'
        const body = parseBody()
        const did = u.searchParams.get('drive_id') || body.drive_id || ''
        if (clearAll || !did) {
          quickRecents = []
        } else {
          const p = normQuickPath(u.searchParams.get('path') || body.path || '/')
          quickRecents = quickRecents.filter((it) => !(it.drive_id === did && normQuickPath(it.path) === p))
        }
      }
      await route.fulfill({
        status: 200,
        contentType: 'application/json; charset=utf-8',
        body: JSON.stringify({ ok: true, favorites: quickFavorites, recents: quickRecents })
      })
      return
    }
    if (u.pathname === '/api/dedupe/scans/latest' || (u.pathname.startsWith('/api/dedupe/scans/') && method === 'GET')) {
      await route.fulfill({
        status: 200,
        contentType: 'application/json; charset=utf-8',
        body: JSON.stringify(dedupeScanState)
      })
      return
    }
    if (u.pathname === '/api/dedupe/scans' && method === 'POST') {
      dedupeScanState = { ...dedupeScanState, id: 'dedupe-a11y-1', status: 'completed' }
      await route.fulfill({
        status: 200,
        contentType: 'application/json; charset=utf-8',
        body: JSON.stringify(dedupeScanState)
      })
      return
    }
    if (u.pathname.startsWith('/api/dedupe/scans/') && u.pathname.endsWith('/cancel') && method === 'POST') {
      dedupeScanState = { ...dedupeScanState, status: 'cancelled' }
      await route.fulfill({
        status: 200,
        contentType: 'application/json; charset=utf-8',
        body: JSON.stringify(dedupeScanState)
      })
      return
    }
    if (u.pathname === '/api/storage/empty-dirs/scans/latest' || (u.pathname.startsWith('/api/storage/empty-dirs/scans/') && method === 'GET')) {
      await route.fulfill({
        status: 200,
        contentType: 'application/json; charset=utf-8',
        body: JSON.stringify(emptyDirScanState)
      })
      return
    }
    if (u.pathname === '/api/storage/empty-dirs/scans' && method === 'POST') {
      emptyDirScanState = { ...emptyDirScanState, id: 'emptys-a11y-1', status: 'completed' }
      await route.fulfill({
        status: 200,
        contentType: 'application/json; charset=utf-8',
        body: JSON.stringify(emptyDirScanState)
      })
      return
    }
    if (u.pathname.startsWith('/api/storage/empty-dirs/scans/') && u.pathname.endsWith('/cancel') && method === 'POST') {
      emptyDirScanState = { ...emptyDirScanState, status: 'cancelled' }
      await route.fulfill({
        status: 200,
        contentType: 'application/json; charset=utf-8',
        body: JSON.stringify(emptyDirScanState)
      })
      return
    }
    if (u.pathname === '/api/storage/clean-empty-dirs' && method === 'POST') {
      await route.fulfill({
        status: 200,
        contentType: 'application/json; charset=utf-8',
        body: JSON.stringify({
          ok: true,
          batch_id: 'empty-a11y-clean',
          deleted: 0,
          skipped: 0,
          errors: []
        })
      })
      return
    }
    if (u.pathname === '/api/dedupe/clean' && method === 'POST') {
      await route.fulfill({
        status: 200,
        contentType: 'application/json; charset=utf-8',
        body: JSON.stringify({
          ok: true,
          batch_id: 'dedupe-a11y-clean',
          deleted_count: 0,
          failed_count: 0,
          freed_bytes: 0,
          deleted: [],
          failed: [],
          scan: dedupeScanState
        })
      })
      return
    }
    if (u.pathname === '/api/search/index-status') {
      await route.fulfill({
        status: 200,
        contentType: 'application/json; charset=utf-8',
        body: JSON.stringify({
          config: { enabled: mockAutoIndexEnabled, interval_minutes: 30, max_depth: 4, max_entries_per_drive: 2500 },
          total_indexed: 128,
          running: false,
          last_run_at: quickNow - 300,
          drives: []
        })
      })
      return
    }
    if (u.pathname === '/api/search/index-config' && method === 'POST') {
      let body = {}
      try {
        body = JSON.parse(route.request().postData() || '{}')
      } catch {
        body = {}
      }
      if (typeof body.enabled === 'boolean') {
        mockAutoIndexEnabled = body.enabled
      }
      await route.fulfill({
        status: 200,
        contentType: 'application/json; charset=utf-8',
        body: JSON.stringify({
          config: { enabled: mockAutoIndexEnabled, interval_minutes: 30, max_depth: 4, max_entries_per_drive: 2500 },
          total_indexed: 128,
          running: false,
          last_run_at: quickNow - 300,
          drives: []
        })
      })
      return
    }
    if (u.pathname === '/api/search' && method === 'GET') {
      const kw = (u.searchParams.get('q') || '').trim().toLowerCase()
      const cat = (u.searchParams.get('category') || '').trim().toLowerCase()
      const minSize = Number(u.searchParams.get('min_size') || 0)
      const filteredHits = mockSearchPool.filter((h) => {
        if (kw && !h.name.toLowerCase().includes(kw)) return false
        if (cat && h.category !== cat) return false
        if (minSize > 0 && h.size < minSize) return false
        return true
      })
      await route.fulfill({
        status: 200,
        contentType: 'application/json; charset=utf-8',
        body: JSON.stringify({
          query: kw,
          scope: u.searchParams.get('scope') || 'all',
          hits: filteredHits,
          sources: [
            { drive_id: 'acc-baidu-1', drive_name: '工作文档', source: 'index', degraded: false, skipped: false },
            { drive_id: 'acc-quark-1', drive_name: '个人资料', source: 'index', degraded: false, skipped: false }
          ]
        })
      })
      return
    }
    if (u.pathname === '/api/crypt/migrate' && method === 'POST') {
      let body = {}
      try {
        body = JSON.parse(route.request().postData() || '{}')
      } catch {
        body = {}
      }
      await route.fulfill({
        status: 200,
        contentType: 'application/json; charset=utf-8',
        body: JSON.stringify({
          ok: true,
          direction: body.direction || 'encrypt_in',
          batch_id: 'cb-crypt-a11y',
          mode: body.delete_source ? 'move' : 'copy',
          conflict_policy: body.on_conflict || 'rename',
          source_drive_id: body.source_drive_id || 'acc-quark-1',
          target_drive_id: body.target_drive_id || 'acc-quark-1',
          target_dir: body.target_dir || '/私密保险箱',
          enqueued_count: Array.isArray(body.source_paths) ? body.source_paths.length : 1,
          created_dirs: 0,
          skipped_count: 0,
          tasks: []
        })
      })
      return
    }
    if (u.pathname.startsWith('/api/drives/') && u.pathname.endsWith('/thumb')) {
      await route.fulfill({
        status: 200,
        contentType: 'image/png',
        body: mockThumbPng
      })
      return
    }
    if (u.pathname.startsWith('/api/drives/') && u.pathname.endsWith('/subtitles')) {
      const segs = u.pathname.split('/').filter(Boolean)
      const driveId = segs[2] || 'acc-baidu-1'
      const reqPath = u.searchParams.get('path') || '/示例宣传短片.mp4'
      await route.fulfill({
        status: 200,
        contentType: 'application/json; charset=utf-8',
        body: JSON.stringify({
          drive_id: driveId,
          path: reqPath,
          tracks: [
            {
              path: '/示例宣传短片.zh.srt',
              name: '示例宣传短片.zh.srt',
              label: '中文',
              lang: 'zh',
              format: 'srt'
            }
          ]
        })
      })
      return
    }
    if (u.pathname.startsWith('/api/drives/') && u.pathname.endsWith('/subtitle')) {
      await route.fulfill({
        status: 200,
        contentType: 'text/vtt; charset=utf-8',
        body: 'WEBVTT\n\n00:00:01.000 --> 00:00:03.000\n你好 RockPan\n'
      })
      return
    }
    if (u.pathname === '/api/media/progress') {
      if (method === 'POST') {
        let body = {}
        try {
          body = JSON.parse(route.request().postData() || '{}')
        } catch {
          body = {}
        }
        const key = `${body.drive_id || ''}:${body.path || ''}`
        const rec = {
          drive_id: body.drive_id || '',
          path: body.path || '',
          position_sec: Number(body.position_sec || 0),
          duration_sec: Number(body.duration_sec || 0),
          updated_at: quickNow
        }
        if (rec.position_sec > 0) {
          mockMediaProgress.set(key, rec)
        } else {
          mockMediaProgress.delete(key)
        }
        await route.fulfill({
          status: 200,
          contentType: 'application/json; charset=utf-8',
          body: JSON.stringify(rec)
        })
        return
      }
      const did = u.searchParams.get('drive_id') || ''
      const p = u.searchParams.get('path') || ''
      const existing = mockMediaProgress.get(`${did}:${p}`) || {
        drive_id: did,
        path: p,
        position_sec: 0,
        duration_sec: 0,
        updated_at: 0
      }
      await route.fulfill({
        status: 200,
        contentType: 'application/json; charset=utf-8',
        body: JSON.stringify(existing)
      })
      return
    }
    if (u.pathname.startsWith('/api/drives/') && u.pathname.endsWith('/save-text') && method === 'POST') {
      let body = {}
      try {
        body = JSON.parse(route.request().postData() || '{}')
      } catch {
        body = {}
      }
      mockMarkdownText = String(body.content ?? '')
      mockMarkdownModTime += 1
      await route.fulfill({
        status: 200,
        contentType: 'application/json; charset=utf-8',
        body: JSON.stringify({
          ok: true,
          path: body.path || '/备份说明.md',
          size: Buffer.byteLength(mockMarkdownText, 'utf8'),
          mod_time: mockMarkdownModTime
        })
      })
      return
    }
    if (u.pathname.startsWith('/api/drives/') && u.pathname.endsWith('/preview')) {
      const reqPath = (u.searchParams.get('path') || '').toLowerCase()
      if (reqPath.endsWith('.md')) {
        await route.fulfill({
          status: 200,
          headers: {
            'X-RockPan-Mod-Time': String(mockMarkdownModTime),
            'X-RockPan-Size': String(Buffer.byteLength(mockMarkdownText, 'utf8'))
          },
          contentType: 'text/markdown; charset=utf-8',
          body: mockMarkdownText
        })
        return
      }
      await route.fulfill({
        status: 200,
        contentType: 'text/plain; charset=utf-8',
        body: 'mock preview content'
      })
      return
    }
    if (u.pathname === '/api/perf/tuning' && method === 'GET') {
      await route.fulfill({
        status: 200,
        contentType: 'application/json; charset=utf-8',
        body: JSON.stringify({
          adaptive_enabled: true,
          media_yield_enabled: true,
          media_yield_bps: 2097152,
          read_cache_max_mb: 64,
          read_cache_prefetch_ahead: 3,
          media_buffer_profile: 'balanced',
          media_stream_active: false,
          read_cache_stats: {
            chunk_size: 2097152,
            max_bytes: 67108864,
            used_bytes: 8388608,
            prefetch_ahead: 3,
            hits: 24,
            misses: 6,
            evictions: 0,
            prefetches: 10,
            hit_rate: 0.8
          },
          hls_cache_stats: {
            max_bytes: 33554432,
            used_bytes: 4194304,
            hits: 12,
            misses: 3,
            prefetches: 4,
            hit_rate: 0.8
          },
          adaptive_mounts: [
            {
              mount_prefix: '/baidu',
              current_concurrency: 4,
              ceiling_concurrency: 4,
              throttle_events: 0,
              state: 'optimal',
              cooldown_sec: 0
            }
          ]
        })
      })
      return
    }
    if (u.pathname === '/api/perf/tuning' && method === 'POST') {
      await route.fulfill({
        status: 200,
        contentType: 'application/json; charset=utf-8',
        body: JSON.stringify({
          adaptive_enabled: true,
          media_yield_enabled: true,
          media_yield_bps: 2097152,
          read_cache_max_mb: 64,
          read_cache_prefetch_ahead: 3,
          media_buffer_profile: 'balanced',
          media_stream_active: false,
          read_cache_stats: {
            chunk_size: 2097152,
            max_bytes: 67108864,
            used_bytes: 8388608,
            prefetch_ahead: 3,
            hits: 24,
            misses: 6,
            evictions: 0,
            prefetches: 10,
            hit_rate: 0.8
          },
          hls_cache_stats: {
            max_bytes: 33554432,
            used_bytes: 4194304,
            hits: 12,
            misses: 3,
            prefetches: 4,
            hit_rate: 0.8
          },
          adaptive_mounts: []
        })
      })
      return
    }
    if (u.pathname === '/api/perf/cache/clear' && method === 'POST') {
      await route.fulfill({
        status: 200,
        contentType: 'application/json; charset=utf-8',
        body: JSON.stringify({ ok: true, cleared_bytes: 12582912 })
      })
      return
    }
    if (u.pathname === '/api/drives/mount-batch' && method === 'POST') {
      await route.fulfill({
        status: 200,
        contentType: 'application/json; charset=utf-8',
        body: JSON.stringify({
          ok: true,
          action: 'mount_all',
          succeeded: 1,
          skipped: 1,
          failed: 0,
          errors: []
        })
      })
      return
    }
    if (u.pathname === '/api/settings/update/config' && method === 'POST') {
      const raw = route.request().postData() || '{}'
      const body = JSON.parse(raw)
      await route.fulfill({
        status: 200,
        contentType: 'application/json; charset=utf-8',
        body: JSON.stringify({
          current_version: 'v2.23.0',
          git_commit: 'release-check',
          release_api_url: body.release_api_url || '',
          effective_url:
            body.release_api_url || 'https://api.github.com/repos/lcq3327/rockpan/releases/latest',
          use_proxy: Boolean(body.use_proxy),
          self_update_supported: true
        })
      })
      return
    }
    if (u.pathname === '/api/settings/update/check' && method === 'POST') {
      await route.fulfill({
        status: 200,
        contentType: 'application/json; charset=utf-8',
        body: JSON.stringify({
          status: 'update_available',
          current_version: 'v2.23.0',
          latest_version: 'v2.24.0',
          has_update: true,
          release_url: 'https://github.com/lcq3327/rockpan/releases/tag/v2.24.0',
          release_notes: '- WinFsp 一键安装向导与便携版应用内自更新\n- 脱敏诊断包升级与摘要预览',
          published_at: '2026-12-29T12:00:00Z',
          checked_at: quickNow,
          effective_url: 'https://api.github.com/repos/lcq3327/rockpan/releases/latest',
          message: '发现可用新版本 v2.24.0（当前 v2.23.0）',
          can_self_update: true,
          asset_name: 'RockPan-v2.24.0-windows-amd64.zip',
          asset_url: 'https://github.com/lcq3327/rockpan/releases/download/v2.24.0/RockPan-v2.24.0-windows-amd64.zip',
          asset_size: 16800000
        })
      })
      return
    }
    if (u.pathname === '/api/sync-mount/push-probe' && method === 'POST') {
      await route.fulfill({
        status: 200,
        contentType: 'application/json; charset=utf-8',
        body: JSON.stringify({
          ok: true,
          mode: 'pin',
          sid: 'tv-sid-1',
          endpoint: '192.168.1.50:54321',
          target_device: 'RockPan TV',
          allow_crypt: false,
          expires_at: quickNow + 180
        })
      })
      return
    }
    if (u.pathname === '/api/sync-mount/push' && method === 'POST') {
      await route.fulfill({
        status: 200,
        contentType: 'application/json; charset=utf-8',
        body: JSON.stringify({
          ok: true,
          target_device: 'RockPan TV',
          synced_count: 1,
          mounted_count: 1,
          skipped_count: 0,
          failed_mount_count: 0,
          results: [{ account_id: 'd1', label: '演示网盘', vfs_path: '/demo', status: 'synced_mounted', message: '已同步并自动挂载就绪' }]
        })
      })
      return
    }
    if (u.pathname === '/api/xfer/cloud-batch' && method === 'POST') {
      cloudBatchCalls.push(route.request().postData() || '')
    }
    const payload = buildApiMockPayload(u.pathname, opts)
    await route.fulfill({
      status: 200,
      contentType: 'application/json; charset=utf-8',
      body: JSON.stringify(payload)
    })
  })
}

async function runPhoneAudit(browser, baseUrl, axeContent, failures) {
  const phoneCtx = await browser.newContext({
    viewport: { width: 390, height: 844 },
    isMobile: true,
    hasTouch: true
  })
  await phoneCtx.addInitScript(() => {
    window.RockPanAndroid = {
      hapticTick: () => {},
      hapticFeedback: () => {},
      setSystemBarAppearance: () => {},
      getDeviceInfo: () =>
        JSON.stringify({
          manufacturer: 'Xiaomi',
          brand: 'Redmi',
          sdk_int: 34,
          battery_unrestricted: false,
          foreground_service: true,
          notifications_granted: false,
          storage_all_files_granted: false,
          authority: 'io.rockpan.documents'
        }),
      openKeepAliveSettings: () => true,
      openExternalUrl: () => true,
      openMediaStream: () => true,
      saveExportBase64: (name) => JSON.stringify({ ok: true, display_path: `Download/RockPan/${name}` }),
      openStoragePermissionSettings: () => true,
      requestNotificationPermission: () => true,
      openSystemFilesApp: () => true
    }
  })

  try {
    const phonePage = await phoneCtx.newPage()
    await attachMockApiRouter(phonePage, { os: 'android' })
    await phonePage.goto(baseUrl, { waitUntil: 'networkidle' })
    await phonePage.addScriptTag({ content: axeContent })

    const themes = ['light', 'dark']
    for (const theme of themes) {
      await phonePage.emulateMedia({ colorScheme: theme })
      await phonePage.evaluate((mode) => {
        document.documentElement.setAttribute('data-theme', mode)
      }, theme)
      await phonePage.waitForTimeout(160)

      // 1. 手机端首页「网盘」内嵌分组视图 + 底部 RpTabBar（4 项）
      await phonePage.locator('.rp-root__quick').first().waitFor({ state: 'visible', timeout: 5000 })
      const tabCount = await phonePage.locator('.rp-tabbar__item').count()
      if (tabCount !== 4) {
        throw new Error(`[phone-${theme}] 移动端 RpTabBar 应固定 4 项，实际为 ${tabCount}`)
      }
      if ((await phonePage.locator('.rp-mobile-nav .rp-version-pill').count()) > 0) {
        throw new Error(`[phone-${theme}] 手机端顶部导航栏不应再常驻版本号徽章`)
      }
      if ((await phonePage.locator('.rp-dw__phone-switcher').count()) > 0) {
        throw new Error(`[phone-${theme}] 手机端不应再渲染旧顶部胶囊切换条 .rp-dw__phone-switcher`)
      }
      if ((await phonePage.locator('.rp-dw__tools-bar').count()) > 0) {
        throw new Error(`[phone-${theme}] 手机端不应再渲染顶部工具横条 .rp-dw__tools-bar`)
      }
      const firstIosRowText = await phonePage.locator('.rp-root__ios-row').first().innerText()
      if (!firstIosRowText.includes('工作合并池')) {
        throw new Error(`[phone-${theme}] 手机端首页「位置」首项应为多盘合并池，实际=${firstIosRowText}`)
      }
      await assertNoHorizontalOverflow(phonePage, `phone-${theme} / unified-root`)
      const rRoot = await runAxeAudit(phonePage, axeContent, `phone-${theme} / unified-root`)
      if (rRoot.blocking.length > 0) failures.push(rRoot)

      // 1a. 手机端添加网盘向导（分组列表 + 百度多方式分段 + 扩展网盘 S3 表单）
      await phonePage.locator('button[aria-label="添加网盘"]').first().click()
      await phonePage.locator('.add-drive__expand-btn').first().waitFor({ state: 'visible', timeout: 5000 })
      await phonePage.waitForTimeout(320)
      if (!(await phonePage.locator('.rp-sheet__grabber').first().isVisible())) {
        throw new Error(`[phone-${theme}] 手机端 AddDriveSheet 顶部抓手条未显示`)
      }
      await phonePage.locator('.add-drive__card', { hasText: '百度网盘' }).first().click()
      await phonePage.locator('.rp-seg--full').first().waitFor({ state: 'visible', timeout: 5000 })
      await phonePage.waitForTimeout(320)
      await assertNoHorizontalOverflow(phonePage, `phone-${theme} / add-drive-baidu-seg`)
      const rPhoneAddBaidu = await runAxeAudit(phonePage, axeContent, `phone-${theme} / add-drive-baidu-seg`)
      if (rPhoneAddBaidu.blocking.length > 0) failures.push(rPhoneAddBaidu)
      await phonePage.locator('.add-drive__back-btn').first().click()
      await phonePage.locator('.add-drive__expand-btn').first().waitFor({ state: 'visible', timeout: 5000 })
      await phonePage.locator('.add-drive__expand-btn').first().click()
      await phonePage.locator('.add-drive__card', { hasText: 'S3 对象存储' }).first().click()
      await phonePage.locator('#add-s3-endpoint').waitFor({ state: 'visible', timeout: 5000 })
      await phonePage.waitForTimeout(320)
      await assertNoHorizontalOverflow(phonePage, `phone-${theme} / add-drive-s3`)
      const rPhoneAddS3 = await runAxeAudit(phonePage, axeContent, `phone-${theme} / add-drive-s3`)
      if (rPhoneAddS3.blocking.length > 0) failures.push(rPhoneAddS3)
      await phonePage.evaluate(() => window.__rockpanHandleBack?.())
      await phonePage.locator('#add-s3-endpoint').waitFor({ state: 'hidden', timeout: 5000 })

      // 1a-2. 手机端单盘设置抽屉（DriveSettingsSheet）
      await phonePage.locator('.rp-root__ios-row', { hasText: '工作文档' }).locator('.rp-root__ios-gear').first().click()
      await phonePage.locator('.rp-sheet__grabber').first().waitFor({ state: 'visible', timeout: 5000 })
      await phonePage.waitForTimeout(320)
      await assertNoHorizontalOverflow(phonePage, `phone-${theme} / drive-settings-sheet`)
      const rPhoneDriveSet = await runAxeAudit(phonePage, axeContent, `phone-${theme} / drive-settings-sheet`)
      if (rPhoneDriveSet.blocking.length > 0) failures.push(rPhoneDriveSet)
      await phonePage.evaluate(() => window.__rockpanHandleBack?.())
      await phonePage.locator('.rp-sheet__grabber').waitFor({ state: 'hidden', timeout: 5000 })

      // 1a-3. 手机端实用工具 -> 重复清理（DedupeCleanupView）
      await phonePage.locator('.rp-root__ios-tool', { hasText: '重复清理' }).first().click()
      await phonePage.locator('.rp-dedupe__group').first().waitFor({ state: 'visible', timeout: 5000 })
      await phonePage.waitForTimeout(220)
      await assertNoHorizontalOverflow(phonePage, `phone-${theme} / dedupe`)
      const rPhoneDedupe = await runAxeAudit(phonePage, axeContent, `phone-${theme} / dedupe`)
      if (rPhoneDedupe.blocking.length > 0) failures.push(rPhoneDedupe)
      await phonePage.evaluate(() => window.__rockpanHandleBack?.())
      await phonePage.locator('.rp-root__quick').first().waitFor({ state: 'visible', timeout: 5000 })

      // 1b. 从手机端「实用工具」打开离线下载与回收站抽屉校验
      await phonePage.locator('.rp-root__ios-tool', { hasText: '离线下载' }).first().click()
      await phonePage.locator('[role="dialog"][aria-label="统一离线下载中心"]').waitFor({ state: 'visible', timeout: 5000 })
      await phonePage.waitForTimeout(320)
      if (!(await phonePage.locator('.rp-sheet__grabber').first().isVisible())) {
        throw new Error(`[phone-${theme}] 手机端 Bottom Sheet 顶部抓手条未显示`)
      }
      await assertNoHorizontalOverflow(phonePage, `phone-${theme} / offline-download-sheet`)
      const rPhoneOffline = await runAxeAudit(phonePage, axeContent, `phone-${theme} / offline-download-sheet`)
      if (rPhoneOffline.blocking.length > 0) failures.push(rPhoneOffline)
      await phonePage.evaluate(() => window.__rockpanHandleBack?.())
      await phonePage.locator('[role="dialog"][aria-label="统一离线下载中心"]').waitFor({ state: 'hidden', timeout: 5000 })

      await phonePage.locator('.rp-root__ios-tool', { hasText: '回收站' }).first().click()
      await phonePage.locator('[role="dialog"][aria-label="双轨防误删回收站"]').waitFor({ state: 'visible', timeout: 5000 })
      await phonePage.waitForTimeout(320)
      await assertNoHorizontalOverflow(phonePage, `phone-${theme} / trash-center-sheet`)
      const rPhoneTrash = await runAxeAudit(phonePage, axeContent, `phone-${theme} / trash-center-sheet`)
      if (rPhoneTrash.blocking.length > 0) failures.push(rPhoneTrash)
      await phonePage.evaluate(() => window.__rockpanHandleBack?.())
      await phonePage.locator('[role="dialog"][aria-label="双轨防误删回收站"]').waitFor({ state: 'hidden', timeout: 5000 })

      // 2. 推入式进入「工作文档」验证单行导航、无常驻复选框、底部操作表单与多选底栏
      await phonePage.locator('.rp-root__ios-row', { hasText: '工作文档' }).locator('.rp-root__ios-row-main').first().click()
      await phonePage.locator('.rp-dw__mobile-nav').first().waitFor({ state: 'visible', timeout: 5000 })
      await phonePage.locator('.rp-vfl__m-row').first().waitFor({ state: 'visible', timeout: 5000 })
      if ((await phonePage.locator('.rp-vfl__checkbox').count()) > 0) {
        throw new Error(`[phone-${theme}] 手机端列表态不应显示常驻复选框`)
      }
      await assertNoHorizontalOverflow(phonePage, `phone-${theme} / drives`)
      const rDrives = await runAxeAudit(phonePage, axeContent, `phone-${theme} / drives`)
      if (rDrives.blocking.length > 0) failures.push(rDrives)

      // 2b. 文件行 ··· 打开底部 Action Sheet 并验证返回关闭且不误进多选模式
      await phonePage.locator('.rp-vfl__m-row button[aria-label="更多文件操作"]').first().click()
      await phonePage.locator('.rp-as[role="dialog"]').waitFor({ state: 'visible', timeout: 5000 })
      await phonePage.waitForTimeout(320)
      await assertNoHorizontalOverflow(phonePage, `phone-${theme} / action-sheet`)
      const rActionSheet = await runAxeAudit(phonePage, axeContent, `phone-${theme} / action-sheet`)
      if (rActionSheet.blocking.length > 0) failures.push(rActionSheet)
      await phonePage.evaluate(() => window.__rockpanHandleBack?.())
      await phonePage.locator('.rp-as[role="dialog"]').waitFor({ state: 'hidden', timeout: 5000 })
      if (!(await phonePage.locator('.rp-tabbar').first().isVisible())) {
        throw new Error(`[phone-${theme}] 关闭单行操作表单后底部 TabBar 应保持可见`)
      }

      // 2c. 顶部 ··· -> 选择项目 -> 多选底栏替换 TabBar -> 返回键退出恢复 TabBar
      await phonePage.locator('.rp-dw__mobile-nav button[aria-label="目录操作与排序"]').first().click()
      await phonePage.locator('.rp-as[role="dialog"] button', { hasText: '选择项目' }).first().click()
      await phonePage.locator('.rp-dw__mobile-selbar').waitFor({ state: 'visible', timeout: 5000 })
      if ((await phonePage.locator('.rp-tabbar').count()) > 0) {
        throw new Error(`[phone-${theme}] 多选模式下底部多选操作栏应替换 RpTabBar`)
      }
      await assertNoHorizontalOverflow(phonePage, `phone-${theme} / selection-bar`)
      const rSelBar = await runAxeAudit(phonePage, axeContent, `phone-${theme} / selection-bar`)
      if (rSelBar.blocking.length > 0) failures.push(rSelBar)
      await phonePage.evaluate(() => window.__rockpanHandleBack?.())
      await phonePage.locator('.rp-dw__mobile-selbar').waitFor({ state: 'hidden', timeout: 5000 })
      await phonePage.locator('.rp-tabbar').first().waitFor({ state: 'visible', timeout: 5000 })

      // 2d. 返回根视图
      await phonePage.locator('.rp-dw__m-back').first().click()
      await phonePage.locator('.rp-root__quick').first().waitFor({ state: 'visible', timeout: 5000 })

      // 3. 手机端全屏安全 Markdown 预览 + 返回键协议关闭浮层验证（单次点击直接预览）
      await phonePage.locator('.rp-root__ios-row', { hasText: '个人资料' }).locator('.rp-root__ios-row-main').first().click()
      const mdRow = phonePage.locator('.rp-vfl__m-row', { hasText: '备份说明.md' }).first()
      await mdRow.waitFor({ state: 'visible', timeout: 5000 })
      await mdRow.click()
      await phonePage.locator('.rp-preview[role="dialog"]').waitFor({ state: 'visible', timeout: 5000 })
      await phonePage.locator('.rp-md__h1').waitFor({ state: 'visible', timeout: 5000 })
      await assertNoHorizontalOverflow(phonePage, `phone-${theme} / preview-markdown`)
      const rPreview = await runAxeAudit(phonePage, axeContent, `phone-${theme} / preview-markdown`)
      if (rPreview.blocking.length > 0) failures.push(rPreview)

      const handledPreviewBack = await phonePage.evaluate(() => window.__rockpanHandleBack?.() === true)
      if (!handledPreviewBack) {
        throw new Error(`[phone-${theme}] 按下返回键应优先关闭预览弹窗`)
      }
      await phonePage.locator('.rp-preview[role="dialog"]').waitFor({ state: 'hidden', timeout: 5000 })

      // 4. 手机端传输与自动备份 + 手机相册快捷目录、Wi-Fi 默认守卫与底部 Sheet 返回关闭验证
      await phonePage.locator('.rp-tabbar__item', { hasText: '传输' }).first().click()
      await phonePage.locator('button[aria-controls="transfers-policy-panel"]').first().waitFor({ state: 'visible', timeout: 5000 })
      await phonePage.waitForTimeout(220)
      if ((await phonePage.locator('.rp-xfer-kpi').count()) < 4) {
        throw new Error(`[phone-${theme}] 手机端传输页应展示 4 格紧凑 KPI 卡片`)
      }
      if (!(await phonePage.locator('.rp-seg--full').first().isVisible())) {
        throw new Error(`[phone-${theme}] 手机端传输页分段控制应为全宽模式`)
      }
      await assertNoHorizontalOverflow(phonePage, `phone-${theme} / transfers`)
      const rXfer = await runAxeAudit(phonePage, axeContent, `phone-${theme} / transfers`)
      if (rXfer.blocking.length > 0) failures.push(rXfer)

      const backupTab = phonePage.locator('button', { hasText: '自动备份' }).first()
      await backupTab.click()
      await phonePage.waitForTimeout(150)
      await assertNoHorizontalOverflow(phonePage, `phone-${theme} / transfers-backup`)
      const rBackup = await runAxeAudit(phonePage, axeContent, `phone-${theme} / transfers-backup`)
      if (rBackup.blocking.length > 0) failures.push(rBackup)

      const newBackupBtn = phonePage.locator('button', { hasText: '新建同步 / 备份' }).first()
      await newBackupBtn.waitFor({ state: 'visible', timeout: 5000 })
      await newBackupBtn.click()
      const albumBtn = phonePage.locator('button', { hasText: '手机相册 (DCIM/Camera)' }).first()
      await albumBtn.waitFor({ state: 'visible', timeout: 5000 })
      await albumBtn.click()
      await phonePage.waitForTimeout(160)
      const localInputVal = await phonePage.locator('#bk-local').inputValue()
      if (localInputVal !== '/storage/emulated/0/DCIM/Camera') {
        throw new Error(`[phone-${theme}] 点击手机相册快捷按钮后路径应填为 DCIM/Camera，实际=${localInputVal}`)
      }
      await assertNoHorizontalOverflow(phonePage, `phone-${theme} / backup-sheet`)
      const rBackupSheet = await runAxeAudit(phonePage, axeContent, `phone-${theme} / backup-sheet`)
      if (rBackupSheet.blocking.length > 0) failures.push(rBackupSheet)
      const handledSheetBack = await phonePage.evaluate(() => window.__rockpanHandleBack?.() === true)
      if (!handledSheetBack) {
        throw new Error(`[phone-${theme}] 按下返回键应关闭底部备份抽屉`)
      }
      await albumBtn.waitFor({ state: 'hidden', timeout: 5000 })

      const syncTabPhone = phonePage.locator('button[role="tab"]', { hasText: '双向同步' }).first()
      await syncTabPhone.click()
      await phonePage.locator('.sync-panel').first().waitFor({ state: 'visible', timeout: 5000 })
      await phonePage.waitForTimeout(180)
      await assertNoHorizontalOverflow(phonePage, `phone-${theme} / transfers-sync-pairs`)
      const rPhoneSync = await runAxeAudit(phonePage, axeContent, `phone-${theme} / transfers-sync-pairs`)
      if (rPhoneSync.blocking.length > 0) failures.push(rPhoneSync)

      const rulesTabPhone = phonePage.locator('button[role="tab"]', { hasText: '自动整理' }).first()
      await rulesTabPhone.click()
      await phonePage.waitForTimeout(160)
      await assertNoHorizontalOverflow(phonePage, `phone-${theme} / transfers-auto-rules`)
      const rPhoneRules = await runAxeAudit(phonePage, axeContent, `phone-${theme} / transfers-auto-rules`)
      if (rPhoneRules.blocking.length > 0) failures.push(rPhoneRules)

      // 5. 手机端分享解析（剪贴板智能识别卡片 + 单列分组表单）
      await phonePage.locator('.rp-tabbar__item', { hasText: '分享' }).first().click()
      await phonePage.locator('.rp-share-clip').first().waitFor({ state: 'visible', timeout: 5000 })
      await phonePage.locator('#sh-raw').waitFor({ state: 'visible', timeout: 5000 })
      await phonePage.waitForTimeout(220)
      await assertNoHorizontalOverflow(phonePage, `phone-${theme} / share`)
      const rShare = await runAxeAudit(phonePage, axeContent, `phone-${theme} / share`)
      if (rShare.blocking.length > 0) failures.push(rShare)

      // 6. 手机端设置（二级推入分组列表 + 独立关于与更新页 + Android 诊断入口）
      await phonePage.locator('.rp-tabbar__item', { hasText: '设置' }).first().click()
      await phonePage.locator('.rp-set-ios__large-title').waitFor({ state: 'visible', timeout: 5000 })
      if ((await phonePage.locator('#settings-tab-general').count()) > 0) {
        throw new Error(`[phone-${theme}] 手机端设置首页不应再渲染桌面横向 tab #settings-tab-general`)
      }
      await phonePage.locator('#settings-mobile-row-about').waitFor({ state: 'visible', timeout: 5000 })
      await phonePage.waitForTimeout(220)
      await assertNoHorizontalOverflow(phonePage, `phone-${theme} / settings:root`)
      const rSetRoot = await runAxeAudit(phonePage, axeContent, `phone-${theme} / settings:root`)
      if (rSetRoot.blocking.length > 0) failures.push(rSetRoot)

      await phonePage.locator('#settings-mobile-row-general').click()
      await phonePage.locator('.rp-set-ios__back').waitFor({ state: 'visible', timeout: 5000 })
      await phonePage.waitForTimeout(220)
      await assertNoHorizontalOverflow(phonePage, `phone-${theme} / settings:general`)
      const rSetGen = await runAxeAudit(phonePage, axeContent, `phone-${theme} / settings:general`)
      if (rSetGen.blocking.length > 0) failures.push(rSetGen)
      await phonePage.evaluate(() => window.__rockpanHandleBack?.())
      await phonePage.locator('.rp-set-ios__large-title').waitFor({ state: 'visible', timeout: 5000 })

      await phonePage.locator('#settings-mobile-row-about').click()
      await phonePage.locator('button', { hasText: '更新源配置' }).first().waitFor({ state: 'visible', timeout: 5000 })
      await phonePage.locator('button', { hasText: '更新源配置' }).first().click()
      await phonePage.locator('button', { hasText: '检查更新' }).first().click()
      await phonePage.locator('.rp-update-banner').first().waitFor({ state: 'visible', timeout: 5000 })
      await phonePage.waitForTimeout(220)
      await assertNoHorizontalOverflow(phonePage, `phone-${theme} / settings:about-update`)
      const rSetUpd = await runAxeAudit(phonePage, axeContent, `phone-${theme} / settings:about-update`)
      if (rSetUpd.blocking.length > 0) failures.push(rSetUpd)
      await phonePage.locator('button', { hasText: '收起配置' }).first().click()
      await phonePage.evaluate(() => window.__rockpanHandleBack?.())
      await phonePage.locator('.rp-set-ios__large-title').waitFor({ state: 'visible', timeout: 5000 })

      await phonePage.locator('#settings-mobile-row-lan').click()
      await phonePage.locator('.rp-mobile-panel').first().waitFor({ state: 'visible', timeout: 5000 })
      await phonePage.locator('.cs-panel').first().waitFor({ state: 'visible', timeout: 5000 })
      await phonePage.waitForTimeout(220)
      await assertNoHorizontalOverflow(phonePage, `phone-${theme} / settings:lan`)
      const rPhoneLan = await runAxeAudit(phonePage, axeContent, `phone-${theme} / settings:lan`)
      if (rPhoneLan.blocking.length > 0) failures.push(rPhoneLan)
      await phonePage.evaluate(() => window.__rockpanHandleBack?.())
      await phonePage.locator('.rp-set-ios__large-title').waitFor({ state: 'visible', timeout: 5000 })

      await phonePage.locator('#settings-mobile-row-diagnostics').click()
      await phonePage.locator('button', { hasText: '打开系统文件' }).first().waitFor({ state: 'visible', timeout: 5000 })
      await phonePage.waitForTimeout(220)
      await assertNoHorizontalOverflow(phonePage, `phone-${theme} / settings:diagnostics`)
      const rDiag = await runAxeAudit(phonePage, axeContent, `phone-${theme} / settings:diagnostics`)
      if (rDiag.blocking.length > 0) failures.push(rDiag)
      await phonePage.evaluate(() => window.__rockpanHandleBack?.())
      await phonePage.locator('.rp-set-ios__large-title').waitFor({ state: 'visible', timeout: 5000 })

      for (const extraSec of ['security', 'network', 'external', 'advanced']) {
        await phonePage.locator(`#settings-mobile-row-${extraSec}`).click()
        await phonePage.locator('#settings-active-panel > *').first().waitFor({ state: 'visible', timeout: 5000 })
        await phonePage.waitForTimeout(220)
        await assertNoHorizontalOverflow(phonePage, `phone-${theme} / settings:${extraSec}`)
        const rExtra = await runAxeAudit(phonePage, axeContent, `phone-${theme} / settings:${extraSec}`)
        if (rExtra.blocking.length > 0) failures.push(rExtra)
        await phonePage.evaluate(() => window.__rockpanHandleBack?.())
        await phonePage.locator('.rp-set-ios__large-title').waitFor({ state: 'visible', timeout: 5000 })
      }

      // 7. 返回键分级链路：设置 -> 网盘工作区(个人资料) -> 全部网盘根视图 -> 返回 false 允许二次按退出后台
      const backFromSettings = await phonePage.evaluate(() => window.__rockpanHandleBack?.() === true)
      if (!backFromSettings) {
        throw new Error(`[phone-${theme}] 设置页按返回键应回到网盘页`)
      }
      await phonePage.locator('.rp-dw__mobile-nav').waitFor({ state: 'visible', timeout: 5000 })
      const backToRoot = await phonePage.evaluate(() => window.__rockpanHandleBack?.() === true)
      if (!backToRoot) {
        throw new Error(`[phone-${theme}] 单盘根目录按返回键应退回「全部网盘」根视图`)
      }
      await phonePage.locator('.rp-root__quick').first().waitFor({ state: 'visible', timeout: 5000 })
      const backAtRoot = await phonePage.evaluate(() => window.__rockpanHandleBack?.() === false)
      if (!backAtRoot) {
        throw new Error(`[phone-${theme}] 在首页根视图且无浮层时返回键应交由宿主触发二次确认退后台`)
      }
    }
  } finally {
    await phoneCtx.close().catch(() => {})
  }
}

async function runTabletAudit(browser, baseUrl, axeContent, failures) {
  const tabletCtx = await browser.newContext({
    viewport: { width: 820, height: 1180 },
    isMobile: false,
    hasTouch: true
  })
  await tabletCtx.addInitScript(() => {
    window.RockPanAndroid = {
      hapticTick: () => {},
      hapticFeedback: () => {},
      setSystemBarAppearance: () => {},
      getDeviceInfo: () =>
        JSON.stringify({
          manufacturer: 'Xiaomi',
          brand: 'Redmi',
          sdk_int: 34,
          battery_unrestricted: true,
          foreground_service: true,
          notifications_granted: true,
          storage_all_files_granted: true,
          authority: 'io.rockpan.documents'
        }),
      openKeepAliveSettings: () => true,
      openExternalUrl: () => true,
      openMediaStream: () => true,
      saveExportBase64: (name) => JSON.stringify({ ok: true, display_path: `Download/RockPan/${name}` }),
      openStoragePermissionSettings: () => true,
      requestNotificationPermission: () => true,
      openSystemFilesApp: () => true
    }
  })

  try {
    const tabletPage = await tabletCtx.newPage()
    await attachMockApiRouter(tabletPage, { os: 'android' })
    await tabletPage.goto(baseUrl, { waitUntil: 'networkidle' })
    await tabletPage.addScriptTag({ content: axeContent })

    const themes = ['light', 'dark']
    for (const theme of themes) {
      await tabletPage.emulateMedia({ colorScheme: theme })
      await tabletPage.evaluate((mode) => {
        document.documentElement.setAttribute('data-theme', mode)
      }, theme)
      await tabletPage.waitForTimeout(180)

      if ((await tabletPage.locator('.rp-shell--tablet').count()) !== 1) {
        throw new Error(`[tablet-${theme}] 820x1180 平板视口应进入 .rp-shell--tablet 抽屉模式`)
      }
      if ((await tabletPage.locator('.rp-tabbar').count()) !== 0) {
        throw new Error(`[tablet-${theme}] 安卓宿主宽屏平板不应锁定在手机底部 .rp-tabbar`)
      }

      // 1. 平板根视图「全部网盘」
      await tabletPage.locator('.rp-root__quick').first().waitFor({ state: 'visible', timeout: 5000 })
      await assertNoHorizontalOverflow(tabletPage, `tablet-${theme} / unified-root`)
      const rRoot = await runAxeAudit(tabletPage, axeContent, `tablet-${theme} / unified-root`)
      if (rRoot.blocking.length > 0) failures.push(rRoot)

      // 2. 抽屉切入单盘「工作文档」
      await tabletPage.locator('button[aria-label="打开网盘导航侧栏"]').first().click()
      await tabletPage.locator('aside .rp-sidebar__drive-btn', { hasText: '工作文档' }).first().click()
      await tabletPage.locator('.rp-vfl__row').first().waitFor({ state: 'visible', timeout: 5000 })
      await tabletPage.waitForTimeout(180)
      await assertNoHorizontalOverflow(tabletPage, `tablet-${theme} / drives`)
      const rDrives = await runAxeAudit(tabletPage, axeContent, `tablet-${theme} / drives`)
      if (rDrives.blocking.length > 0) failures.push(rDrives)

      // 3. 抽屉切入「传输与备份」
      await tabletPage.locator('button[aria-label="打开网盘导航侧栏"]').first().click()
      await tabletPage.locator('aside .rp-sidebar__item[title="传输与备份"]').first().click()
      await tabletPage.locator('.rp-toolbar').first().waitFor({ state: 'visible', timeout: 5000 })
      await tabletPage.waitForTimeout(200)
      await assertNoHorizontalOverflow(tabletPage, `tablet-${theme} / transfers`)
      const rXfer = await runAxeAudit(tabletPage, axeContent, `tablet-${theme} / transfers`)
      if (rXfer.blocking.length > 0) failures.push(rXfer)

      // 4. 抽屉切入「分享解析」
      await tabletPage.locator('button[aria-label="打开网盘导航侧栏"]').first().click()
      await tabletPage.locator('aside .rp-sidebar__item[title="分享解析"]').first().click()
      await tabletPage.locator('.rp-view__title').first().waitFor({ state: 'visible', timeout: 5000 })
      await tabletPage.waitForTimeout(200)
      await assertNoHorizontalOverflow(tabletPage, `tablet-${theme} / share`)
      const rShare = await runAxeAudit(tabletPage, axeContent, `tablet-${theme} / share`)
      if (rShare.blocking.length > 0) failures.push(rShare)

      // 5. 抽屉切入「系统设置」
      await tabletPage.locator('button[aria-label="打开网盘导航侧栏"]').first().click()
      await tabletPage.locator('aside .rp-sidebar__item[title="系统设置"]').first().click()
      await tabletPage.locator('#settings-tab-general').waitFor({ state: 'visible', timeout: 5000 })
      if ((await tabletPage.locator('.rp-set-ios__large-title').count()) !== 0) {
        throw new Error(`[tablet-${theme}] 平板设置页不应误渲染手机端大标题列表`)
      }
      await tabletPage.waitForTimeout(200)
      await assertNoHorizontalOverflow(tabletPage, `tablet-${theme} / settings:general`)
      const rSet = await runAxeAudit(tabletPage, axeContent, `tablet-${theme} / settings:general`)
      if (rSet.blocking.length > 0) failures.push(rSet)

      // 切回根视图供下一主题轮次复用
      await tabletPage.locator('button[aria-label="打开网盘导航侧栏"]').first().click()
      await tabletPage.locator('aside .rp-sidebar__root-btn').first().click()
      await tabletPage.locator('.rp-root__quick').first().waitFor({ state: 'visible', timeout: 5000 })
    }
  } finally {
    await tabletCtx.close().catch(() => {})
  }
}

async function main() {
  const browserExec = findBrowserExecutable()
  if (!browserExec) {
    throw new Error('未找到可用的 Chromium / Edge / Chrome 无头浏览器，可通过 ROCKPAN_A11Y_BROWSER 指定路径')
  }

  const { server, baseUrl } = await startStaticServer()
  let browser = null
  const failures = []

  try {
    browser = await chromium.launch({
      executablePath: browserExec,
      headless: true,
      args: ['--no-sandbox', '--disable-gpu', '--disable-dev-shm-usage']
    })

    const axeContent = fs.readFileSync(axeScriptPath, 'utf-8')
    const context = await browser.newContext({ viewport: { width: 1280, height: 840 } })
    const page = await context.newPage()
    const cloudBatchCalls = []
    await attachMockApiRouter(page, { cloudBatchCalls, os: 'windows' })

    await page.goto(baseUrl, { waitUntil: 'networkidle' })
    await page.addScriptTag({ content: axeContent })

    const themes = ['light', 'dark']
    for (const theme of themes) {
      await page.emulateMedia({ colorScheme: theme })
      await page.evaluate((mode) => {
        document.documentElement.setAttribute('data-theme', mode)
      }, theme)
      await page.waitForTimeout(180)

      // 0. 虚拟统一根目录「全部网盘」聚合根视图（含跨盘快捷收藏与最近访问）
      await page.locator('aside .rp-sidebar__root-btn').first().click()
      await page.waitForTimeout(150)
      const expandBtn = page.locator('aside button[aria-label="展开 工作文档 子目录"]')
      if ((await expandBtn.count()) > 0) {
        await expandBtn.first().click()
        await page.waitForTimeout(150)
      }
      if (!(await page.locator('aside .rp-sidebar__favs').first().isVisible())) {
        throw new Error(`[${theme}] 侧栏快捷收藏区未展示`)
      }
      if (!(await page.locator('.rp-root__quick').first().isVisible())) {
        throw new Error(`[${theme}] 聚合首页快速访问面板未展示`)
      }
      if ((await page.locator('aside .rp-sidebar__pool-row').count()) > 0) {
        throw new Error(`[${theme}] 侧栏不应再渲染独立的旧 .rp-sidebar__pool-row 合并池子区`)
      }
      const firstDriveText = await page.locator('aside .rp-sidebar__drive-btn').first().innerText()
      if (!firstDriveText.includes('工作合并池')) {
        throw new Error(`[${theme}] 多盘合并池未置顶显示在所有已连接网盘上方，实际首项: ${firstDriveText}`)
      }
      const rRoot = await runAxeAudit(page, axeContent, `${theme} / unified-root`)
      if (rRoot.blocking.length > 0) failures.push(rRoot)

      await page.locator('aside .rp-sidebar__drive-btn', { hasText: '工作合并池' }).first().click()
      await page.locator('.rp-vfl__row', { hasText: '示例合集.mkv' }).first().waitFor({ state: 'visible', timeout: 5000 })
      const rUnionDrive = await runAxeAudit(page, axeContent, `${theme} / union-virtual-drive`)
      if (rUnionDrive.blocking.length > 0) failures.push(rUnionDrive)
      await page.locator('aside .rp-sidebar__root-btn').first().click()
      await page.waitForTimeout(120)

      await page.locator('.rp-root__quick-tabs button', { hasText: '最近访问' }).first().click()
      await page.waitForTimeout(120)
      const quickSectionText = await page.locator('.rp-root__quick').first().innerText()
      if (!quickSectionText.includes('项目设计与规范文档.pdf')) {
        throw new Error(`[${theme}] 最近访问标签未渲染预期文件: ${quickSectionText}`)
      }
      const rRootRecents = await runAxeAudit(page, axeContent, `${theme} / unified-root-recents`)
      if (rRootRecents.blocking.length > 0) failures.push(rRootRecents)
      await page.locator('.rp-root__quick-tabs button', { hasText: '快捷收藏' }).first().click()
      await page.waitForTimeout(80)

      // 1. 单盘文件工作区（常态）+ 全局底部状态栏 + 地址栏收藏切换验证
      await page.locator('aside .rp-sidebar__drive-btn', { hasText: '工作文档' }).first().click()
      await page.waitForTimeout(150)
      if (!(await page.locator('.rp-statusbar').first().isVisible())) {
        throw new Error(`[${theme}] 桌面底部全局状态栏 .rp-statusbar 未渲染`)
      }
      if ((await page.locator('aside .rp-sidebar__speed-pill').count()) > 0) {
        throw new Error(`[${theme}] 侧栏左下方仍残留旧网速胶囊 .rp-sidebar__speed-pill`)
      }
      const rDrives = await runAxeAudit(page, axeContent, `${theme} / drives`)
      if (rDrives.blocking.length > 0) failures.push(rDrives)
      const favAddBtn = page.locator('button[aria-label="收藏当前目录"]').first()
      await favAddBtn.waitFor({ state: 'visible', timeout: 5000 })
      await favAddBtn.click()
      const favRemoveBtn = page.locator('button[aria-label="取消收藏当前目录"]').first()
      await favRemoveBtn.waitFor({ state: 'visible', timeout: 5000 })
      const pressedOn = await favRemoveBtn.getAttribute('aria-pressed')
      if (pressedOn !== 'true') {
        throw new Error(`[${theme}] 地址栏收藏按钮状态未变为 aria-pressed="true": ${pressedOn}`)
      }
      await favRemoveBtn.click()
      await favAddBtn.waitFor({ state: 'visible', timeout: 5000 })
      const pressedOff = await favAddBtn.getAttribute('aria-pressed')
      if (pressedOff !== 'false') {
        throw new Error(`[${theme}] 地址栏取消收藏按钮状态未恢复 aria-pressed="false": ${pressedOff}`)
      }

      // 1b. 单盘文件工作区（勾选态批量操作栏）+ P5 协同面板无障碍审计
      const firstRow = page.locator('.rp-vfl__row').first()
      if ((await firstRow.count()) > 0) {
        await firstRow.click()
        await page.waitForTimeout(120)
        const rDrivesSel = await runAxeAudit(page, axeContent, `${theme} / drives-selection`)
        if (rDrivesSel.blocking.length > 0) failures.push(rDrivesSel)
      }

      // 1b-2. P5 批量重命名 / 目录差异对比 / 统一离线下载 / 回收站 / 多盘合并池无障碍审计
      await page.locator('.rp-dw__tools-bar button', { hasText: '批量重命名' }).first().click()
      await page.locator('[role="dialog"][aria-label="批量重命名规则引擎"]').waitFor({ state: 'visible', timeout: 5000 })
      await page.waitForTimeout(150)
      const rBatchRename = await runAxeAudit(page, axeContent, `${theme} / p5-batch-rename`)
      if (rBatchRename.blocking.length > 0) failures.push(rBatchRename)
      await page.locator('[role="dialog"][aria-label="批量重命名规则引擎"] button[aria-label="关闭弹窗面板"]').first().click()
      await page.locator('[role="dialog"][aria-label="批量重命名规则引擎"]').waitFor({ state: 'hidden', timeout: 5000 })

      await page.locator('.rp-dw__tools-bar button', { hasText: '目录对比' }).first().click()
      await page.locator('[role="dialog"][aria-label="目录差异对比与正向补齐"]').waitFor({ state: 'visible', timeout: 5000 })
      await page.waitForTimeout(150)
      const rFolderDiff = await runAxeAudit(page, axeContent, `${theme} / p5-folder-diff`)
      if (rFolderDiff.blocking.length > 0) failures.push(rFolderDiff)
      await page.locator('[role="dialog"][aria-label="目录差异对比与正向补齐"] button[aria-label="关闭弹窗面板"]').first().click()
      await page.locator('[role="dialog"][aria-label="目录差异对比与正向补齐"]').waitFor({ state: 'hidden', timeout: 5000 })

      await page.locator('.rp-dw__tools-bar button', { hasText: '离线下载' }).first().click()
      await page.locator('[role="dialog"][aria-label="统一离线下载中心"]').waitFor({ state: 'visible', timeout: 5000 })
      await page.waitForTimeout(150)
      const rOfflineSheet = await runAxeAudit(page, axeContent, `${theme} / p5-offline-download`)
      if (rOfflineSheet.blocking.length > 0) failures.push(rOfflineSheet)
      await page.locator('[role="dialog"][aria-label="统一离线下载中心"] button[aria-label="关闭弹窗面板"]').first().click()
      await page.locator('[role="dialog"][aria-label="统一离线下载中心"]').waitFor({ state: 'hidden', timeout: 5000 })

      await page.locator('.rp-dw__tools-bar button', { hasText: '回收站' }).first().click()
      await page.locator('[role="dialog"][aria-label="双轨防误删回收站"]').waitFor({ state: 'visible', timeout: 5000 })
      await page.waitForTimeout(150)
      const rTrashSheet = await runAxeAudit(page, axeContent, `${theme} / p5-trash-center`)
      if (rTrashSheet.blocking.length > 0) failures.push(rTrashSheet)
      await page.locator('[role="dialog"][aria-label="双轨防误删回收站"] button[aria-label="关闭弹窗面板"]').first().click()
      await page.locator('[role="dialog"][aria-label="双轨防误删回收站"]').waitFor({ state: 'hidden', timeout: 5000 })

      await page.locator('aside button', { hasText: '合并池与配额' }).first().click()
      await page.locator('[role="dialog"][aria-label="多盘合并池与配额总览"]').waitFor({ state: 'visible', timeout: 5000 })
      await page.waitForTimeout(180)
      const rPoolsSheet = await runAxeAudit(page, axeContent, `${theme} / p5-storage-pools`)
      if (rPoolsSheet.blocking.length > 0) failures.push(rPoolsSheet)
      await page.locator('[role="dialog"][aria-label="多盘合并池与配额总览"] button[aria-label="关闭弹窗面板"]').first().click()
      await page.locator('[role="dialog"][aria-label="多盘合并池与配额总览"]').waitFor({ state: 'hidden', timeout: 5000 })

      // 1c. 顶部多标签页工作区（新开第二个标签并切到不同网盘）
      await page.locator('button[aria-label^="新建工作区标签页"]').click()
      await page.waitForTimeout(120)
      const tabCountAfterNew = await page.locator('.rp-tabs__item').count()
      if (tabCountAfterNew !== 2) {
        throw new Error(`[${theme}] 新建标签页后应为 2 个标签，实际为 ${tabCountAfterNew}`)
      }
      await page.locator('aside .rp-sidebar__drive-btn', { hasText: '个人资料' }).first().click()
      await page.waitForTimeout(150)
      const rMultiTab = await runAxeAudit(page, axeContent, `${theme} / drives-multitab`)
      if (rMultiTab.blocking.length > 0) failures.push(rMultiTab)

      // 1c-1b. 大图标网格视图缩略图加载与无障碍审计
      await page.locator('button[aria-label="大图标视图 (Ctrl+2)"]').first().click()
      await page.locator('.rp-vfl__thumb-img').first().waitFor({ state: 'visible', timeout: 5000 })
      await page.waitForTimeout(120)
      const rGridThumbs = await runAxeAudit(page, axeContent, `${theme} / drives-grid-thumbs`)
      if (rGridThumbs.blocking.length > 0) failures.push(rGridThumbs)
      await page.locator('button[aria-label="列表视图 (Ctrl+1)"]').first().click()
      await page.locator('.rp-vfl__row', { hasText: '备份说明.md' }).first().waitFor({ state: 'visible', timeout: 5000 })

      // 1c-2. 懒加载快速预览浮层：验证安全 Markdown 渲染、危险协议链接拦截及在线编辑写回
      const mdRow = page.locator('.rp-vfl__row', { hasText: '备份说明.md' }).first()
      await mdRow.waitFor({ state: 'visible', timeout: 5000 })
      await mdRow.dblclick()
      await page.locator('.rp-preview[role="dialog"]').waitFor({ state: 'visible', timeout: 5000 })
      await page.locator('.rp-md__h1').waitFor({ state: 'visible', timeout: 5000 })
      const mdSanitizedBlocked = await page.locator('.rp-md__blocked-link').count()
      if (mdSanitizedBlocked < 1) {
        throw new Error(`[${theme}] Markdown 预览应拦截 javascript: 危险链接`)
      }
      const rMdPreview = await runAxeAudit(page, axeContent, `${theme} / preview-markdown`)
      if (rMdPreview.blocking.length > 0) failures.push(rMdPreview)
      await page.locator('.rp-preview button', { hasText: '编辑' }).first().click()
      await page.locator('.rp-preview__editor').waitFor({ state: 'visible', timeout: 5000 })
      const rMdEditor = await runAxeAudit(page, axeContent, `${theme} / preview-editor`)
      if (rMdEditor.blocking.length > 0) failures.push(rMdEditor)
      await page
        .locator('.rp-preview__editor')
        .fill(
          `# 已在线编辑保存 (${theme})\n\n- 更新时间测试\n- 持续拦截危险链接：[危险链接](javascript:alert(1))\n`
        )
      await page.locator('button.rp-preview__save-btn').first().click()
      await page.locator('.rp-preview__editor').waitFor({ state: 'hidden', timeout: 5000 })
      await page.locator('.rp-md__h1').waitFor({ state: 'visible', timeout: 5000 })
      const savedHeading = await page.locator('.rp-md__h1').first().innerText()
      if (!savedHeading.includes(`已在线编辑保存 (${theme})`)) {
        throw new Error(`[${theme}] 在线编辑保存后标题未更新，实际为: ${savedHeading}`)
      }
      await page.locator('button[aria-label="关闭快速预览"]').click()
      await page.locator('.rp-preview[role="dialog"]').waitFor({ state: 'hidden', timeout: 5000 })

      // 1c-2b. 桌面端双击视频回归校验：确保 Artplayer 在无外挂字幕时正常挂载 <video> 且零未捕获异常
      const videoPageErrors = []
      const onVideoPageErr = (err) => videoPageErrors.push(String(err))
      page.on('pageerror', onVideoPageErr)
      await page.route('**/s/a11y-demo-stream**', (route) =>
        route.fulfill({ status: 200, contentType: 'video/mp4', body: '' })
      )
      await page.locator('aside .rp-sidebar__drive-btn', { hasText: '工作文档' }).first().click()
      const videoRow = page.locator('.rp-vfl__row', { hasText: '示例宣传短片.mp4' }).first()
      await videoRow.waitFor({ state: 'visible', timeout: 5000 })
      await videoRow.dblclick()
      await page.locator('.rp-preview[role="dialog"]').waitFor({ state: 'visible', timeout: 5000 })
      await page.locator('.rp-art-stage video').first().waitFor({ state: 'attached', timeout: 5000 })
      await page.waitForTimeout(150)
      page.off('pageerror', onVideoPageErr)
      if (videoPageErrors.length > 0) {
        throw new Error(`[${theme}] 双击视频播放触发未捕获异常: ${videoPageErrors.join('; ')}`)
      }
      await page.locator('button[aria-label="关闭快速预览"]').click()
      await page.locator('.rp-preview[role="dialog"]').waitFor({ state: 'hidden', timeout: 5000 })
      await page.unroute('**/s/a11y-demo-stream**')
      await page.locator('aside .rp-sidebar__drive-btn', { hasText: '个人资料' }).first().click()
      await mdRow.waitFor({ state: 'visible', timeout: 5000 })

      // 1c-3. 全局搜索多维筛选与自动空闲增量索引开关无障碍审计
      const searchInput = page.locator('input[aria-label="搜索文件关键词"]').first()
      await searchInput.click()
      await page.locator('.rp-gsb__popover').first().waitFor({ state: 'visible', timeout: 5000 })
      await page.locator('select[aria-label="按类型筛选"]').first().selectOption('video')
      await page.locator('.rp-gsb__hit', { hasText: '示例宣传短片.mp4' }).first().waitFor({ state: 'visible', timeout: 5000 })
      const rSearchFilter = await runAxeAudit(page, axeContent, `${theme} / search-filters`)
      if (rSearchFilter.blocking.length > 0) failures.push(rSearchFilter)
      const resetFilterBtn = page.locator('.rp-gsb__filter-reset').first()
      if ((await resetFilterBtn.count()) > 0) {
        await resetFilterBtn.click()
      }
      await searchInput.press('Escape')
      await page.locator('.rp-gsb__popover').waitFor({ state: 'hidden', timeout: 5000 })

      // 1c-4. 私密保险箱一键加密迁入弹窗无障碍审计（选择非密区文件 -> 迁入保险箱 -> 提交并关闭）
      await mdRow.click()
      const cryptMigBtn = page.locator('button', { hasText: '迁入保险箱' }).first()
      await cryptMigBtn.waitFor({ state: 'visible', timeout: 5000 })
      await cryptMigBtn.click()
      await page.locator('.rp-crypt-mig[role="dialog"]').waitFor({ state: 'visible', timeout: 5000 })
      const rCryptMig = await runAxeAudit(page, axeContent, `${theme} / crypt-migrate-modal`)
      if (rCryptMig.blocking.length > 0) failures.push(rCryptMig)
      await page.locator('button.rp-crypt-mig__submit-btn').first().click()
      await page.locator('.rp-crypt-mig[role="dialog"]').waitFor({ state: 'hidden', timeout: 5000 })

      // 1c-5. 添加网盘向导：展开扩展存储列表并检验 S3 兼容对象存储表单无障碍规范
      await page.locator('aside button[aria-label="添加网盘"]').first().click()
      await page.locator('.add-drive__expand-btn').first().waitFor({ state: 'visible', timeout: 5000 })
      await page.locator('.add-drive__expand-btn').first().click()
      await page.locator('.add-drive__card', { hasText: 'S3 对象存储' }).first().click()
      await page.locator('#add-s3-endpoint').waitFor({ state: 'visible', timeout: 5000 })
      const rAddS3 = await runAxeAudit(page, axeContent, `${theme} / add-drive-s3`)
      if (rAddS3.blocking.length > 0) failures.push(rAddS3)
      await page.locator('button[aria-label="关闭弹窗面板"]').first().click()
      await page.locator('#add-s3-endpoint').waitFor({ state: 'hidden', timeout: 5000 })

      // 1d. 左右双栏分屏工作区 + 聚焦切换 + 交换分栏 + 跨栏拖放异步入队验证
      await page.locator('button[aria-label^="开启双栏分屏"]').click()
      await page.waitForTimeout(200)
      const splitPaneCount = await page.locator('.rp-pane').count()
      if (splitPaneCount !== 2) {
        throw new Error(`[${theme}] 开启双栏后应渲染 2 个分栏，实际为 ${splitPaneCount}`)
      }
      const splitOverflow = await page.evaluate(
        () => document.documentElement.scrollWidth > window.innerWidth + 1
      )
      if (splitOverflow) {
        throw new Error(`[${theme}] 双栏分屏存在横向溢出`)
      }
      const rSplit = await runAxeAudit(page, axeContent, `${theme} / drives-split`)
      if (rSplit.blocking.length > 0) failures.push(rSplit)

      // 测试左右聚焦切换与交换分栏
      await page.locator('.rp-pane').nth(0).click({ position: { x: 12, y: 12 } })
      await page.waitForTimeout(80)
      if (!(await page.locator('.rp-pane').nth(0).evaluate((el) => el.classList.contains('rp-pane--focused')))) {
        throw new Error(`[${theme}] 点击左栏后应获得焦点样式`)
      }
      await page.locator('.rp-pane').nth(1).click({ position: { x: 12, y: 12 } })
      await page.waitForTimeout(80)
      if (!(await page.locator('.rp-pane').nth(1).evaluate((el) => el.classList.contains('rp-pane--focused')))) {
        throw new Error(`[${theme}] 点击右栏后应获得焦点样式`)
      }
      await page.locator('button[aria-label="交换左右分栏"]').click()
      await page.waitForTimeout(150)

      // 模拟从左栏向右栏空白视口拖放文件并验证提交至跨盘异步迁移队列
      const prevBatchCount = cloudBatchCalls.length
      const dragDiag = await page.evaluate(() => {
        const panes = document.querySelectorAll('.rp-pane')
        if (panes.length < 2) throw new Error('expected 2 panes for drag test')
        const leftPane = panes[0]
        const rightPane = panes[1]
        const leftHasBaidu = (leftPane.textContent || '').includes('项目设计与规范文档.pdf')
        const srcDriveId = leftHasBaidu ? 'acc-baidu-1' : 'acc-quark-1'
        const srcPath = leftHasBaidu ? '/项目设计与规范文档.pdf' : '/备份说明.md'
        const payload = {
          driveId: srcDriveId,
          paths: [srcPath],
          names: [srcPath.slice(1)],
          sourcePane: 'left',
          sourceDir: '/'
        }
        const dt = new DataTransfer()
        dt.setData('application/x-rockpan-entries', JSON.stringify(payload))
        const targetEl = rightPane.querySelector('.rp-vfl__viewport') || rightPane
        const overDispatched = targetEl.dispatchEvent(
          new DragEvent('dragover', { bubbles: true, cancelable: true, dataTransfer: dt })
        )
        const dropDispatched = targetEl.dispatchEvent(
          new DragEvent('drop', { bubbles: true, cancelable: true, dataTransfer: dt })
        )
        return {
          leftHasBaidu,
          srcDriveId,
          srcPath,
          dtGet: dt.getData('application/x-rockpan-entries'),
          dtTypes: Array.from(dt.types || []),
          overDispatched,
          dropDispatched
        }
      })
      await page.waitForTimeout(200)
      if (cloudBatchCalls.length !== prevBatchCount + 1) {
        const toastText = await page.evaluate(() => document.body.innerText.slice(0, 600))
        throw new Error(
          `[${theme}] 跨栏拖放应触发 POST /api/xfer/cloud-batch，实际调用=${cloudBatchCalls.length - prevBatchCount}, diag=${JSON.stringify(dragDiag)}, page=${toastText}`
        )
      }

      // 退出双栏并关闭多余标签恢复单标签洁净态
      await page.locator('button[aria-label^="退出双栏分屏"]').click()
      await page.waitForTimeout(120)
      const afterExitCount = await page.locator('.rp-pane').count()
      if (afterExitCount !== 1) {
        throw new Error(`[${theme}] 退出双栏后应恢复 1 个分栏，实际为 ${afterExitCount}`)
      }
      while ((await page.locator('.rp-tabs__close').count()) > 0) {
        await page.locator('.rp-tabs__close').first().click()
        await page.waitForTimeout(100)
      }
      const dragToastBtn = page.locator('.rp-floating-toast .rp-pill')
      if ((await dragToastBtn.count()) > 0) {
        await dragToastBtn.first().click()
        await page.waitForTimeout(60)
      }

      // 2. 传输与备份（排队视图 + 自动增量同步与多盘冗余子页）
      await page.locator('aside .rp-sidebar__item[title="传输与备份"]').first().click()
      const policyToggleBtn = page.locator('button[aria-controls="transfers-policy-panel"]').first()
      await policyToggleBtn.waitFor({ state: 'visible', timeout: 5000 })
      await page.waitForTimeout(120)
      const rTransfers = await runAxeAudit(page, axeContent, `${theme} / transfers`)
      if (rTransfers.blocking.length > 0) failures.push(rTransfers)
      await policyToggleBtn.click()
      await page.waitForTimeout(120)
      const rTransfersPolicy = await runAxeAudit(page, axeContent, `${theme} / transfers-policy`)
      if (rTransfersPolicy.blocking.length > 0) failures.push(rTransfersPolicy)
      await policyToggleBtn.click()
      await page.waitForTimeout(80)
      const backupTabBtn = page.locator('button', { hasText: '自动备份' }).first()
      if ((await backupTabBtn.count()) > 0) {
        await backupTabBtn.click()
        await page.waitForTimeout(150)
        const rTransfersBackup = await runAxeAudit(page, axeContent, `${theme} / transfers-backup`)
        if (rTransfersBackup.blocking.length > 0) failures.push(rTransfersBackup)
      }
      const syncTabBtn = page.locator('button[role="tab"]', { hasText: '双向同步' }).first()
      if ((await syncTabBtn.count()) > 0) {
        await syncTabBtn.click()
        await page.locator('.sync-panel').first().waitFor({ state: 'visible', timeout: 5000 })
        await page.waitForTimeout(180)
        const rTransfersSync = await runAxeAudit(page, axeContent, `${theme} / transfers-sync-pairs`)
        if (rTransfersSync.blocking.length > 0) failures.push(rTransfersSync)
      }
      const rulesTabBtn = page.locator('button[role="tab"]', { hasText: '自动整理' }).first()
      if ((await rulesTabBtn.count()) > 0) {
        await rulesTabBtn.click()
        await page.waitForTimeout(150)
        const rTransfersRules = await runAxeAudit(page, axeContent, `${theme} / transfers-auto-rules`)
        if (rTransfersRules.blocking.length > 0) failures.push(rTransfersRules)
      }

      // 3. 分享解析
      await page.locator('aside .rp-sidebar__item[title="分享解析"]').first().click()
      await page.locator('.rp-view__title').first().waitFor({ state: 'visible', timeout: 5000 })
      await page.waitForTimeout(120)
      const rShare = await runAxeAudit(page, axeContent, `${theme} / share`)
      if (rShare.blocking.length > 0) failures.push(rShare)

      // 3b. 跨盘重复文件查重与空间清理（智能保留 + 二次确认弹层）
      await page.locator('aside .rp-sidebar__item[title="重复清理"]').first().click()
      await page.locator('.rp-dedupe__group').first().waitFor({ state: 'visible', timeout: 5000 })
      await page.waitForTimeout(120)
      const dedupeGroupsCount = await page.locator('.rp-dedupe__group').count()
      if (dedupeGroupsCount < 2) {
        throw new Error(`[${theme}] 重复清理页面应展示 2 个示例重复组，实际为 ${dedupeGroupsCount}`)
      }
      const rDedupe = await runAxeAudit(page, axeContent, `${theme} / dedupe`)
      if (rDedupe.blocking.length > 0) failures.push(rDedupe)

      await page.locator('.rp-dedupe__preset-group button', { hasText: '保留最新' }).first().click()
      await page.waitForTimeout(100)
      const cleanBtn = page.locator('.rp-dedupe__clean-btn').first()
      if (await cleanBtn.isDisabled()) {
        throw new Error(`[${theme}] 点击「保留最新」后清理按钮应启用`)
      }
      const cleanBtnText = await cleanBtn.innerText()
      if (!cleanBtnText.includes('2 项')) {
        throw new Error(`[${theme}] 点击「保留最新」后应选中 2 个待清理副本，实际按钮文案=${cleanBtnText}`)
      }
      await cleanBtn.click()
      await page.waitForTimeout(120)
      const rDedupeConfirm = await runAxeAudit(page, axeContent, `${theme} / dedupe-confirm`)
      if (rDedupeConfirm.blocking.length > 0) failures.push(rDedupeConfirm)
      await page.locator('button[aria-label="关闭弹窗面板"]').first().click()
      await page.waitForTimeout(100)

      // 3c. 空间治理中心 → 按需实盘空目录扫描分段
      await page.locator('.rp-gov__tabs button[role="tab"]', { hasText: '空目录清理' }).first().click()
      await page.locator('#gov-empty-dirs-heading').waitFor({ state: 'visible', timeout: 5000 })
      await page.waitForTimeout(120)
      const rEmptyDirs = await runAxeAudit(page, axeContent, `${theme} / empty-dirs`)
      if (rEmptyDirs.blocking.length > 0) failures.push(rEmptyDirs)

      // 4. 分组统一设置页（遍历全部 7 大分组 + 更新检测面板无障碍验证）
      await page.locator('aside .rp-sidebar__item[title="系统设置"]').first().click()
      await page.locator('#settings-tab-general').waitFor({ state: 'visible', timeout: 5000 })
      await page.waitForTimeout(120)
      const tabs = ['general', 'security', 'network', 'lan', 'external', 'diagnostics', 'advanced']
      for (const tabKey of tabs) {
        await page.locator(`#settings-tab-${tabKey}`).click()
        await page.locator('#settings-active-panel > *').first().waitFor({ state: 'visible', timeout: 5000 })
        if (tabKey === 'lan') {
          await page.locator('.rp-mobile-panel').first().waitFor({ state: 'visible', timeout: 5000 })
          await page.locator('.cs-panel').first().waitFor({ state: 'visible', timeout: 5000 })
        }
        if (tabKey === 'external') {
          await page.locator('#set-default-download-dir').waitFor({ state: 'visible', timeout: 5000 })
        }
        await page.waitForTimeout(150)
        const rTab = await runAxeAudit(page, axeContent, `${theme} / settings:${tabKey}`)
        if (rTab.blocking.length > 0) failures.push(rTab)
        if (tabKey === 'general') {
          await page.locator('button', { hasText: '更新源配置' }).first().click()
          await page.locator('button', { hasText: '检查更新' }).first().click()
          await page.locator('.rp-update-banner').first().waitFor({ state: 'visible', timeout: 5000 })
          await page.waitForTimeout(100)
          const rUpdate = await runAxeAudit(page, axeContent, `${theme} / settings:general-update`)
          if (rUpdate.blocking.length > 0) failures.push(rUpdate)
          await page.locator('button', { hasText: '收起配置' }).first().click()
        }
      }
    }

    await context.close().catch(() => {})
    await runPhoneAudit(browser, baseUrl, axeContent, failures)
    await runTabletAudit(browser, baseUrl, axeContent, failures)

    if (failures.length > 0) {
      console.error('\n发现阻断性无障碍对比度/ARIA 违例 (serious / critical):')
      for (const f of failures) {
        console.error(`\n--- ${f.label} ---`)
        for (const v of f.blocking) {
          console.error(`  [${v.impact}] ${v.id}: ${v.help} (${v.helpUrl})`)
          for (const node of v.nodes) {
            console.error(`    target: ${node.target.join(' ')}`)
            console.error(`    summary: ${node.failureSummary}`)
          }
        }
      }
      process.exitCode = 1
      return
    }
    console.log('\n[a11y] 桌面端(1280x840)、平板端(820x1180)与手机端(390x844) Light/Dark 全视图、Android 权限/预览/返回键链路校验通过，0 serious/critical 违例')
  } finally {
    if (browser) await browser.close().catch(() => {})
    await new Promise((r) => server.close(r))
  }
}

main().catch((err) => {
  console.error('[a11y] 执行失败:', err)
  process.exit(1)
})
