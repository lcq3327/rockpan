// 统一封装对本机受保护核心桥接层（同源 /api/*）的请求，严禁直连任何外部网盘域名。

export interface PreflightItem {
  key: string
  title: string
  status: 'ok' | 'warn' | 'error' | 'info'
  current: string
  recommended: string
  message: string
  fix_powershell?: string
}

export interface PreflightResponse {
  os: string
  ready: boolean
  backend: string
  winfsp_installed: boolean
  is_elevated: boolean
  items: PreflightItem[]
  gateway_addr: string
  accounts_count: number
  active_mounts_count: number
}

export interface AccountItem {
  id: string
  driver: string
  label: string
  proxy: string
  primary_driver: string
  backup_driver: string
  status: string
  status_msg: string
  updated_at: number
}

export interface MountItem {
  id: string
  account_id: string
  account_label: string
  driver: string
  vfs_path: string
  letter: string
  profile: string
  link_mode: string
  read_only: boolean
  auto_mount: boolean
  active: boolean
  remote_unc?: string
}

export interface ProxyProbeResponse {
  reachable: boolean
  latency_ms: number
  status_code: number
}

export interface ScanLoginStatus {
  session_id: string
  mode: 'native_qr' | 'webview_scan'
  auth_url?: string
  qr_data_url?: string
  state: 'waiting' | 'scanned' | 'confirmed' | 'expired' | 'error'
  message: string
  account_id?: string
  mounted_letter?: string
}

export interface SmsLoginResponse {
  session_id?: string
  state: 'need_sms' | 'confirmed'
  message: string
  account_id?: string
  mounted_letter?: string
}

export interface OAuthLinkSession {
  session_id: string
  mode: 'local_oauth' | 'public_portal' | 'official_web'
  auth_url: string
  redirect_uri?: string
  qr_data_url?: string
  state: 'waiting' | 'confirmed' | 'expired' | 'error'
  message: string
  account_id?: string
  mounted_letter?: string
}

export interface XferTaskItem {
  id: string
  account_id: string
  direction: 'upload' | 'download'
  local_path: string
  vfs_path: string
  total_bytes: number
  done_bytes: number
  status: 'queued' | 'running' | 'paused' | 'done' | 'failed'
  err_msg: string
  created_at: number
  updated_at: number
}

export interface BackupJobItem {
  id: string
  account_id: string
  label: string
  local_dir: string
  remote_vfs_dir: string
  enabled: boolean
  last_run_at: number
  last_status: string
  created_at: number
}

export interface BackupSummary {
  job_id: string
  scanned_files: number
  enqueued_count: number
  skipped_count: number
  created_dirs: number
  message: string
}

async function requestJSON<T>(path: string, init?: RequestInit): Promise<T> {
  const headers = new Headers(init?.headers)
  headers.set('X-RockPan-Client', 'webview')
  if (init?.body && !headers.has('Content-Type')) {
    headers.set('Content-Type', 'application/json')
  }
  const resp = await fetch(path, {
    ...init,
    credentials: 'same-origin',
    headers
  })
  const payload = await resp.json().catch(() => ({}))
  if (!resp.ok) {
    const msg = typeof payload?.error === 'string' ? payload.error : `请求失败 (${resp.status})`
    throw new Error(msg)
  }
  return payload as T
}

export const api = {
  getPreflight(): Promise<PreflightResponse> {
    return requestJSON<PreflightResponse>('/api/preflight')
  },
  listAccounts(): Promise<{ accounts: AccountItem[]; free_letters: string[] }> {
    return requestJSON('/api/accounts')
  },
  createAccount(body: {
    driver: string
    label: string
    proxy: string
    use_online_api?: boolean
    backup_driver: string
    auto_mount?: boolean
    letter?: string
    profile?: string
    addition: Record<string, unknown>
  }): Promise<{ id: string; mounted_letter?: string }> {
    return requestJSON('/api/accounts', {
      method: 'POST',
      body: JSON.stringify(body)
    })
  },
  startScanLogin(body: {
    driver: string
    mode?: 'native_qr' | 'webview_scan' | 'device_qr'
    label: string
    proxy: string
    use_online_api: boolean
    enable_backup: boolean
    auto_mount: boolean
    letter: string
    profile: string
    yun139_type?: string
    client_id?: string
    client_secret?: string
  }): Promise<ScanLoginStatus> {
    return requestJSON('/api/scan-login/start', {
      method: 'POST',
      body: JSON.stringify(body)
    })
  },
  pollScanLogin(sessionId: string): Promise<ScanLoginStatus> {
    return requestJSON(`/api/scan-login/${encodeURIComponent(sessionId)}/status`)
  },
  startSmsLogin(body: {
    driver: string
    phone: string
    password: string
    label: string
    proxy: string
    enable_backup: boolean
    auto_mount: boolean
    letter: string
    profile: string
    yun139_type?: string
  }): Promise<SmsLoginResponse> {
    return requestJSON('/api/sms-login/start', {
      method: 'POST',
      body: JSON.stringify(body)
    })
  },
  verifySmsLogin(body: { session_id: string; sms_code: string }): Promise<SmsLoginResponse> {
    return requestJSON('/api/sms-login/verify', {
      method: 'POST',
      body: JSON.stringify(body)
    })
  },
  startOAuthLink(body: {
    driver: string
    label: string
    proxy: string
    use_online_api: boolean
    enable_backup: boolean
    auto_mount: boolean
    letter: string
    profile: string
    yun139_type?: string
    client_id?: string
    client_secret?: string
    open_browser?: boolean
  }): Promise<OAuthLinkSession> {
    return requestJSON('/api/oauth-link/start', {
      method: 'POST',
      body: JSON.stringify(body)
    })
  },
  pollOAuthLink(sessionId: string): Promise<OAuthLinkSession> {
    return requestJSON(`/api/oauth-link/${encodeURIComponent(sessionId)}/status`)
  },
  exchangeOAuthLink(body: {
    session_id: string
    pasted_input: string
  }): Promise<{
    state: string
    account_id?: string
    mounted_letter?: string
    message: string
  }> {
    return requestJSON('/api/oauth-link/exchange', {
      method: 'POST',
      body: JSON.stringify(body)
    })
  },
  openExternalURL(url: string): Promise<{ ok: boolean }> {
    return requestJSON('/api/open-url', {
      method: 'POST',
      body: JSON.stringify({ url })
    })
  },
  patchAccount(id: string, patch: Record<string, unknown>): Promise<{ ok: boolean }> {
    return requestJSON(`/api/accounts/${encodeURIComponent(id)}/patch`, {
      method: 'POST',
      body: JSON.stringify(patch)
    })
  },
  deleteAccount(id: string): Promise<{ ok: boolean }> {
    return requestJSON(`/api/accounts/${encodeURIComponent(id)}`, {
      method: 'DELETE'
    })
  },
  checkProxy(proxyURL: string): Promise<ProxyProbeResponse> {
    return requestJSON('/api/proxy-check', {
      method: 'POST',
      body: JSON.stringify({ proxy_url: proxyURL })
    })
  },
  startLocalOAuth(body: {
    provider: 'baidu' | 'gdrive'
    label: string
    proxy: string
    client_id: string
    client_secret: string
  }): Promise<{ id: string; label: string }> {
    return requestJSON('/api/oauth/start', {
      method: 'POST',
      body: JSON.stringify(body)
    })
  },
  listMounts(): Promise<{ mounts: MountItem[]; free_letters: string[] }> {
    return requestJSON('/api/mounts')
  },
  saveMount(body: {
    id?: string
    account_id: string
    letter: string
    profile: string
    link_mode: string
    read_only: boolean
    auto_mount: boolean
    mount_now: boolean
  }): Promise<{ id: string; active: boolean }> {
    return requestJSON('/api/mounts', {
      method: 'POST',
      body: JSON.stringify(body)
    })
  },
  toggleMount(id: string, enable: boolean): Promise<{ active: boolean; letter: string }> {
    return requestJSON(`/api/mounts/${encodeURIComponent(id)}/toggle`, {
      method: 'POST',
      body: JSON.stringify({ enable })
    })
  },
  deleteMount(id: string): Promise<{ ok: boolean }> {
    return requestJSON(`/api/mounts/${encodeURIComponent(id)}`, {
      method: 'DELETE'
    })
  },
  revealMount(id: string): Promise<{ ok: boolean }> {
    return requestJSON(`/api/mounts/${encodeURIComponent(id)}/reveal`, {
      method: 'POST'
    })
  },
  listXferTasks(): Promise<{ tasks: XferTaskItem[] }> {
    return requestJSON('/api/xfer/tasks')
  },
  createXferTask(body: {
    account_id: string
    direction: 'upload' | 'download'
    local_path: string
    vfs_path: string
  }): Promise<XferTaskItem> {
    return requestJSON('/api/xfer/tasks', {
      method: 'POST',
      body: JSON.stringify(body)
    })
  },
  pauseXferTask(id: string): Promise<{ ok: boolean }> {
    return requestJSON(`/api/xfer/tasks/${encodeURIComponent(id)}/pause`, {
      method: 'POST'
    })
  },
  resumeXferTask(id: string): Promise<{ ok: boolean }> {
    return requestJSON(`/api/xfer/tasks/${encodeURIComponent(id)}/resume`, {
      method: 'POST'
    })
  },
  deleteXferTask(id: string): Promise<{ ok: boolean }> {
    return requestJSON(`/api/xfer/tasks/${encodeURIComponent(id)}`, {
      method: 'DELETE'
    })
  },
  clearDoneXferTasks(): Promise<{ ok: boolean }> {
    return requestJSON('/api/xfer/clear-done', {
      method: 'POST'
    })
  },
  listBackupJobs(): Promise<{ jobs: BackupJobItem[] }> {
    return requestJSON('/api/backups')
  },
  saveBackupJob(body: {
    id?: string
    account_id: string
    label: string
    local_dir: string
    remote_vfs_dir: string
    enabled: boolean
    run_now: boolean
  }): Promise<{ id: string; summary?: BackupSummary }> {
    return requestJSON('/api/backups', {
      method: 'POST',
      body: JSON.stringify(body)
    })
  },
  runBackupJob(id: string): Promise<BackupSummary> {
    return requestJSON(`/api/backups/${encodeURIComponent(id)}/run`, {
      method: 'POST'
    })
  },
  deleteBackupJob(id: string): Promise<{ ok: boolean }> {
    return requestJSON(`/api/backups/${encodeURIComponent(id)}`, {
      method: 'DELETE'
    })
  }
}
