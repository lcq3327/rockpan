// 统一封装对本机受保护核心桥接层（同源 /api/*）的请求，严禁直连任何外部网盘域名。

export const APP_RELEASE_VERSION = 'v2.29.0'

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
  winfsp_compiled?: boolean
  is_elevated: boolean
  items: PreflightItem[]
  gateway_addr: string
  accounts_count: number
  active_mounts_count: number
  app_version?: string
  git_commit?: string
  build_time?: string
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

export interface ProfileSpecItem {
  name: string
  title: string
  description: string
  dir_cache_ttl_sec: number
  default_link_mode: string
  force_proxy: boolean
  max_connections: number
  chunk_bytes: number
  skip_post_verify: boolean
  verify_each_file: boolean
  max_retries: number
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
  effective_link_mode?: string
  read_only: boolean
  auto_mount: boolean
  active: boolean
  remote_unc?: string
  crypt_enabled?: boolean
  crypt_encrypt_names?: boolean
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

export type CloudConflictPolicy = 'rename' | 'skip' | 'overwrite'

export type XferTaskStage =
  | 'streaming'
  | 'staging_download'
  | 'uploading'
  | 'deleting_source'
  | ''

export interface XferTaskItem {
  id: string
  account_id: string
  direction: 'upload' | 'download' | 'cloud_copy' | 'cloud_move'
  local_path: string
  vfs_path: string
  src_vfs_path?: string
  conflict_policy?: CloudConflictPolicy
  batch_id?: string
  total_bytes: number
  done_bytes: number
  status: 'queued' | 'running' | 'paused' | 'done' | 'failed'
  err_msg: string
  created_at: number
  updated_at: number
  speed_bps?: number
  eta_sec?: number
  reconnects?: number
  sequential_play?: boolean
  playable?: boolean
  playable_bytes?: number
  tail_prefetched?: boolean
  active_chunks?: number
  done_chunks?: number
  total_chunks?: number
  limit_bps?: number
  paused_by_network?: boolean
  stage?: XferTaskStage
}

export type XferSpeedTier = 'eco' | 'normal' | 'turbo'

export interface XferSpeedTierOptionItem {
  value: XferSpeedTier
  label: string
  description: string
  multiplier: number
  risk_notice?: string
}

export interface XferSpeedTierResponse {
  tier: XferSpeedTier
  multiplier: number
  active_chunk_workers: number
  options: XferSpeedTierOptionItem[]
}

export interface XferEngineSummary {
  total_download_bps: number
  total_upload_bps: number
  active_downloads: number
  active_uploads: number
}

export interface RateLimitsDTO {
  global_upload_bps: number
  global_download_bps: number
  task_limits?: Record<string, number>
}

export interface NetworkPolicyDTO {
  wifi_only: boolean
  network_type: string
  metered: boolean
  paused_by_network: boolean
  blocked?: boolean
}

export interface BackupJobItem {
  id: string
  account_id: string
  label: string
  local_dir: string
  remote_vfs_dir: string
  source_kind?: 'local' | 'cloud'
  source_account_id?: string
  source_vfs_dir?: string
  enabled: boolean
  last_run_at: number
  last_status: string
  created_at: number
  schedule_cron?: string
  delete_policy?: 'keep' | 'mirror'
  ignore_rules?: string
  verify_hash?: boolean
  wifi_only?: boolean
}

export interface BackupFailureDTO {
  rel_path: string
  fail_count: number
  last_err: string
  synced_at: number
}

export interface BackupFailuresResponse {
  job_id: string
  count: number
  failures: BackupFailureDTO[]
}

export interface BackupStateItemDTO {
  job_id: string
  rel_path: string
  size: number
  mtime: number
  hash: string
  synced_at: number
  fail_count: number
  last_err: string
}

export interface BackupStateResponse {
  job_id: string
  total: number
  synced_count: number
  failed_count: number
  states: BackupStateItemDTO[]
}

export interface BackupSummary {
  job_id: string
  scanned_files: number
  enqueued_count: number
  skipped_count: number
  created_dirs: number
  message: string
  ignored_count?: number
  hash_skipped_count?: number
  deleted_count?: number
  failed_count?: number
  skipped_by_network?: boolean
}

export interface DetectedShare {
  provider: string
  driver_name: string
  display_name: string
  share_id: string
  clean_url: string
  passcode: string
  supports_parse: boolean
  supports_direct_link: boolean
  supports_temp_mount: boolean
  supports_save_to_cloud: boolean
  notice: string
}

export interface ShareNodeItem {
  fid: string
  share_fid_token: string
  name: string
  size: number
  is_dir: boolean
  mod_time: string
}

export interface ShareParseResponse {
  detected?: DetectedShare
  supported: boolean
  session_id?: string
  title?: string
  author?: string
  entries: ShareNodeItem[]
}

export interface DecodedShareQRResponse {
  raw_text: string
  format: string
  width: number
  height: number
  detected: DetectedShare
}

export interface ExportBundle {
  url: string
  file_name: string
  curl_command: string
  aria2c_command: string
  contains_auth_header: boolean
}

export interface TempShareMountItem {
  id: string
  account_id: string
  provider: string
  share_id: string
  clean_url: string
  passcode: string
  title: string
  vfs_path: string
  letter: string
  created_at: number
  expires_at: number
  active?: boolean
}

export interface ROMGuideItem {
  vendor_key: string
  display_name: string
  summary: string
  primary_intent: string
  vendor_component?: string
  steps: string[]
}

export interface PairQRCreateResponse {
  pair_uri: string
  qr_data_url: string
  dav_url: string
  label: string
  expires_at: number
  lan_notice: string
  lan_enabled?: boolean
  read_only?: boolean
  source_code_path?: string
}

export interface PairedPeerItem {
  id: string
  label: string
  dav_url: string
  user: string
  vfs_path?: string
  read_only?: boolean
  mounted?: boolean
  mount_error?: string
  paired_at: number
  lan_notice: string
}

export interface LANGatewayStatus {
  enabled: boolean
  active: boolean
  bind_ip: string
  port: number
  listen_addr: string
  base_url: string
  basic_user: string
  has_credential: boolean
  candidate_ips: string[]
  source_code_path: string
  source_code_notice: string
  lan_notice: string
}

export interface BrowserBreadcrumbItem {
  label: string
  path: string
}

export type BrowserMediaCategory =
  | 'folder'
  | 'drive'
  | 'home'
  | 'downloads'
  | 'docs'
  | 'video'
  | 'audio'
  | 'image'
  | 'doc'
  | 'archive'
  | 'other'

export interface VFSBrowserEntryItem {
  name: string
  vfs_path: string
  size: number
  mod_time: number
  is_dir: boolean
  category: BrowserMediaCategory
  account_id?: string
  mount_label?: string
}

export interface VFSDirListResponse {
  path: string
  parent_path: string
  account_id: string
  allow_delete?: boolean
  breadcrumbs: BrowserBreadcrumbItem[]
  entries: VFSBrowserEntryItem[]
}

export interface LocalFSRootItem {
  label: string
  path: string
  category: BrowserMediaCategory
}

export interface LocalFSEntryItem {
  name: string
  path: string
  size: number
  mod_time: number
  is_dir: boolean
  category: BrowserMediaCategory
}

export interface LocalFSListResponse {
  path: string
  parent_path: string
  is_root_list: boolean
  roots: LocalFSRootItem[]
  breadcrumbs: BrowserBreadcrumbItem[]
  entries: LocalFSEntryItem[]
}

export interface XferBatchResponse {
  ok?: boolean
  batch_id?: string
  tasks: XferTaskItem[]
  enqueued_count: number
  created_dirs?: number
  total_files?: number
  total_dirs?: number
  total_bytes?: number
  skipped_dirs: number
  skipped_conflicts?: number
  target_local_dir?: string
}

export interface CloudXferBatchResponse {
  ok: boolean
  batch_id: string
  mode: 'copy' | 'move'
  conflict_policy: CloudConflictPolicy
  enqueued_count: number
  created_dirs: number
  skipped_count: number
  tasks: XferTaskItem[]
}

export interface CloudXferSettingsDTO {
  default_conflict_policy: CloudConflictPolicy
  stage_threshold_bytes: number
}

export interface DetectedPlayerItem {
  id: string
  name: string
  path: string
}

export interface ExternalRPCPresetItem {
  id: string
  label: string
  rpc_endpoint: string
}

export interface DownloadPathSettingsDTO {
  default_download_dir: string
  use_last_download_dir: boolean
  last_download_dir: string
  effective_dir: string
  updated_at: number
}

export interface ExternalBridgeSettings {
  rpc_endpoint: string
  has_rpc_secret: boolean
  default_dir: string
  player_path: string
  ffmpeg_path?: string
  detected_ffmpeg?: string
  detected_players: DetectedPlayerItem[]
  presets: ExternalRPCPresetItem[]
  os: string
}

export interface ExternalRPCTestResponse {
  ok: boolean
  endpoint: string
  version: string
  enabled_features?: string[]
}

export interface ExternalPushRPCResponse {
  ok: boolean
  pushed_count: number
  endpoint: string
  items: Array<{
    file_name: string
    stream_url: string
    gid: string
  }>
}

export interface ExternalOpenPlayerResponse {
  ok: boolean
  mode: 'desktop_exec' | 'stream_url'
  launched: boolean
  player_path?: string
  stream_url: string
  file_name: string
  message: string
}

export interface VaultStatusResponse {
  initialized: boolean
  has_master_password: boolean
  unlocked: boolean
  locked: boolean
  updated_at: number
  app_version?: string
  git_commit?: string
  build_time?: string
}

export interface ProbeAdviceItem {
  title: string
  reasons?: string[]
  action: 'relogin' | 'retry' | 'check_proxy' | 'backup_active' | 'none'
}

export interface StreamHealStatsDTO {
  transport_retries: number
  idle_conn_resets: number
  link_refreshes: number
  chunk_retries: number
  partial_resumes: number
  hls_retries: number
}

export interface DriveHealResultDTO {
  ok: boolean
  drive_id: string
  need_relogin: boolean
  message: string
  actions_taken: string[]
  probe: ProbeAccountSnapshot
  stream_heal: StreamHealStatsDTO
}

export interface ProbeAccountSnapshot {
  account_id: string
  driver: string
  label: string
  primary_driver: string
  backup_driver: string
  account_status: string
  consecutive_failures: number
  alert_active: boolean
  backup_active: boolean
  last_probe_ts: number
  last_ok: boolean
  last_latency_ms: number
  last_err_code: string
  credential_health?: 'healthy' | 'expiring_soon' | 'expired' | 'unknown'
  credential_mode?: string
  credential_updated_at?: number
  credential_expires_at?: number
  credential_age_days?: number
  credential_warning?: string
  advice: ProbeAdviceItem
}

export interface ProbesSummaryResponse {
  total_accounts: number
  alert_count: number
  degraded_count: number
  need_relogin_count: number
  expiring_soon_count?: number
  items: ProbeAccountSnapshot[]
  alerts: ProbeAccountSnapshot[]
  warnings?: ProbeAccountSnapshot[]
  stream_heal?: StreamHealStatsDTO
}

export class APIError extends Error {
  status: number
  code?: string
  details?: Record<string, unknown>

  constructor(message: string, status: number, code?: string, details?: Record<string, unknown>) {
    super(message)
    this.name = 'APIError'
    this.status = status
    this.code = code
    this.details = details
  }
}

export interface AndroidHostBridge {
  hapticTick?: () => void
  hapticFeedback?: (kind: 'light' | 'medium' | 'confirm' | 'reject') => void
  setSystemBarAppearance?: (isDark: boolean) => void
  openKeepAliveSettings?: (intentAction: string, vendorComponent?: string) => boolean
  openExternalUrl?: (url: string) => boolean
  openInAppLogin?: (
    provider: string,
    title: string,
    targetUrl: string,
    deliverUrl: string,
    ipcKey: string,
    captureOriginsJson: string
  ) => boolean
  saveQRImageToGallery?: (base64DataUrl: string, filename?: string) => string
  launchCloudApp?: (driverName: string) => boolean
  openMediaStream?: (streamUrl: string, mimeType?: string, title?: string) => boolean
  saveExportBase64?: (filename: string, mimeType: string, base64Data: string) => string
  openStoragePermissionSettings?: () => boolean
  requestNotificationPermission?: () => boolean
  openSystemFilesApp?: () => boolean
  getDeviceInfo?: () => string
}

export interface DesktopHostState {
  mini_mode: boolean
  minimize_to_tray: boolean
  auto_start?: boolean
  always_on_top?: boolean
  explorer_context_menu?: boolean
  tray_ready: boolean
}

export interface DesktopHostBridge {
  getState: () => Promise<DesktopHostState>
  setMiniMode: (enable: boolean) => Promise<DesktopHostState>
  setMinimizeToTray: (enable: boolean) => Promise<DesktopHostState>
  setAutoStart?: (enable: boolean) => Promise<DesktopHostState>
  setAlwaysOnTop?: (enable: boolean) => Promise<DesktopHostState>
  setExplorerContextMenu?: (enable: boolean) => Promise<DesktopHostState>
  openDataDir?: () => Promise<void>
  openDriveLetter?: (letter: string) => Promise<void>
  consumePendingUploads?: () => Promise<string[]>
  setThemeDark?: (dark: boolean) => Promise<void>
  hideToTray: () => Promise<void>
  quit: () => Promise<void>
}

export interface BatchMountResponse {
  ok: boolean
  action: 'mount_all' | 'unmount_all'
  succeeded: number
  skipped: number
  failed: number
  errors?: string[]
  mount_issue_hint?: MountIssueHintDTO | null
}

declare global {
  interface Window {
    RockPanAndroid?: AndroidHostBridge
    RockPanDesktop?: DesktopHostBridge
    __rockpanHandleBack?: () => boolean
  }
}

function inferMediaMimeFromFilename(name?: string): string {
  const lower = (name || '').toLowerCase()
  const idx = lower.lastIndexOf('.')
  const ext = idx > 0 ? lower.slice(idx) : ''
  switch (ext) {
    case '.mp4':
    case '.m4v':
      return 'video/mp4'
    case '.mkv':
      return 'video/x-matroska'
    case '.webm':
      return 'video/webm'
    case '.mov':
      return 'video/quicktime'
    case '.avi':
      return 'video/x-msvideo'
    case '.flv':
      return 'video/x-flv'
    case '.ts':
    case '.m2ts':
      return 'video/mp2t'
    case '.mp3':
      return 'audio/mpeg'
    case '.flac':
      return 'audio/flac'
    case '.wav':
      return 'audio/wav'
    case '.m4a':
    case '.aac':
      return 'audio/mp4'
    case '.ogg':
    case '.opus':
      return 'audio/ogg'
    default:
      return 'video/*'
  }
}

const MAX_ANDROID_EXPORT_BRIDGE_BYTES = 32 * 1024 * 1024

function blobToBase64Payload(blob: Blob): Promise<string> {
  return new Promise((resolve, reject) => {
    const reader = new FileReader()
    reader.onload = () => {
      const result = typeof reader.result === 'string' ? reader.result : ''
      const commaIdx = result.indexOf(',')
      if (commaIdx < 0) {
        reject(new Error('编码导出数据失败'))
        return
      }
      resolve(result.slice(commaIdx + 1))
    }
    reader.onerror = () => reject(new Error('读取导出数据失败'))
    reader.readAsDataURL(blob)
  })
}

async function saveBlobToHostOrBrowser(blob: Blob, filename: string, mimeType: string): Promise<string> {
  const androidBridge = typeof window !== 'undefined' ? window.RockPanAndroid : undefined
  if (
    typeof androidBridge?.saveExportBase64 === 'function' &&
    blob.size > 0 &&
    blob.size <= MAX_ANDROID_EXPORT_BRIDGE_BYTES
  ) {
    const b64 = await blobToBase64Payload(blob)
    const rawResp = androidBridge.saveExportBase64(filename, mimeType, b64)
    try {
      const parsed = JSON.parse(rawResp) as { ok?: boolean; display_path?: string; error?: string }
      if (parsed.ok) {
        return parsed.display_path || filename
      }
      throw new Error(parsed.error || 'Android 保存导出文件失败')
    } catch (err) {
      if (err instanceof SyntaxError) {
        return filename
      }
      throw err
    }
  }

  const objURL = URL.createObjectURL(blob)
  try {
    const a = document.createElement('a')
    a.href = objURL
    a.download = filename
    a.style.display = 'none'
    document.body.appendChild(a)
    a.click()
    document.body.removeChild(a)
  } finally {
    window.setTimeout(() => URL.revokeObjectURL(objURL), 3000)
  }
  return filename
}

export async function requestJSON<T>(path: string, init?: RequestInit): Promise<T> {
  const headers = new Headers(init?.headers)
  headers.set('X-RockPan-Client', 'webview')
  const isFormData = typeof FormData !== 'undefined' && init?.body instanceof FormData
  if (init?.body && !isFormData && !headers.has('Content-Type')) {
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
    const code = typeof payload?.code === 'string' ? payload.code : undefined
    const details =
      payload && typeof payload === 'object' ? (payload as Record<string, unknown>) : undefined
    throw new APIError(msg, resp.status, code, details)
  }
  return payload as T
}

export const api = {
  getVaultStatus(): Promise<VaultStatusResponse> {
    return requestJSON<VaultStatusResponse>('/api/vault/status')
  },
  unlockVault(password: string): Promise<VaultStatusResponse> {
    return requestJSON<VaultStatusResponse>('/api/vault/unlock', {
      method: 'POST',
      body: JSON.stringify({ password })
    })
  },
  updateMasterPassword(body: {
    action: 'enable' | 'change' | 'disable'
    current_password?: string
    new_password?: string
  }): Promise<VaultStatusResponse> {
    return requestJSON<VaultStatusResponse>('/api/vault/master-password', {
      method: 'POST',
      body: JSON.stringify(body)
    })
  },
  lockVault(): Promise<VaultStatusResponse> {
    return requestJSON<VaultStatusResponse>('/api/vault/lock', {
      method: 'POST'
    })
  },
  getProbesSummary(): Promise<ProbesSummaryResponse> {
    return requestJSON<ProbesSummaryResponse>('/api/probes/summary')
  },
  runProbes(accountId?: string): Promise<ProbesSummaryResponse> {
    return requestJSON<ProbesSummaryResponse>('/api/probes/run', {
      method: 'POST',
      body: JSON.stringify(accountId ? { account_id: accountId } : {})
    })
  },
  healAllDrives(accountId?: string): Promise<ProbesSummaryResponse> {
    return requestJSON<ProbesSummaryResponse>('/api/probes/heal', {
      method: 'POST',
      body: JSON.stringify(accountId ? { account_id: accountId } : {})
    })
  },
  healDrive(driveId: string): Promise<DriveHealResultDTO> {
    return requestJSON<DriveHealResultDTO>(`/api/drives/${encodeURIComponent(driveId)}/heal`, {
      method: 'POST',
      body: JSON.stringify({})
    })
  },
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
  listMounts(): Promise<{
    mounts: MountItem[]
    free_letters: string[]
    profiles?: ProfileSpecItem[]
  }> {
    return requestJSON('/api/mounts')
  },
  updateMountProfile(
    id: string,
    body: { profile: string; link_mode?: string }
  ): Promise<{
    id: string
    profile: string
    link_mode: string
    effective_link_mode: string
    hot_applied: boolean
  }> {
    return requestJSON(`/api/mounts/${encodeURIComponent(id)}/profile`, {
      method: 'POST',
      body: JSON.stringify(body)
    })
  },
  async exportDiagnosticsZip(): Promise<{ filename: string; size_bytes: number }> {
    const resp = await fetch('/api/diagnostics/export', {
      method: 'GET',
      credentials: 'same-origin',
      headers: {
        'X-RockPan-Client': 'webview'
      }
    })
    if (!resp.ok) {
      const errBody = await resp.json().catch(() => ({}))
      const msg =
        typeof errBody?.error === 'string' ? errBody.error : `导出诊断包失败 (${resp.status})`
      throw new Error(msg)
    }
    const blob = await resp.blob()
    const disp = resp.headers.get('Content-Disposition') || ''
    const match = /filename="?([^";]+)"?/i.exec(disp)
    const rawName = match?.[1] || `rockpan-diagnostics-${Date.now()}.zip`
    const savedName = await saveBlobToHostOrBrowser(blob, rawName, 'application/zip')
    return { filename: savedName, size_bytes: blob.size }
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
  listXferTasks(): Promise<{
    tasks: XferTaskItem[]
    summary?: XferEngineSummary
    speed_tier?: XferSpeedTier
    active_chunk_workers?: number
  }> {
    return requestJSON('/api/xfer/tasks')
  },
  getXferSpeedTier(): Promise<XferSpeedTierResponse> {
    return requestJSON('/api/xfer/speed-tier')
  },
  setXferSpeedTier(tier: XferSpeedTier): Promise<XferSpeedTierResponse> {
    return requestJSON('/api/xfer/speed-tier', {
      method: 'POST',
      body: JSON.stringify({ tier })
    })
  },
  getXferLimits(): Promise<RateLimitsDTO> {
    return requestJSON('/api/xfer/limits')
  },
  setXferLimits(body: {
    global_upload_bps?: number
    global_download_bps?: number
  }): Promise<RateLimitsDTO> {
    return requestJSON('/api/xfer/limits', {
      method: 'POST',
      body: JSON.stringify(body)
    })
  },
  setXferTaskLimit(
    id: string,
    limitBPS: number
  ): Promise<{ ok: boolean; task_id: string; limit_bps: number; limits: RateLimitsDTO }> {
    return requestJSON(`/api/xfer/tasks/${encodeURIComponent(id)}/limit`, {
      method: 'POST',
      body: JSON.stringify({ limit_bps: limitBPS })
    })
  },
  getNetworkPolicy(): Promise<NetworkPolicyDTO> {
    return requestJSON('/api/xfer/network-policy')
  },
  setNetworkPolicy(wifiOnly: boolean): Promise<NetworkPolicyDTO> {
    return requestJSON('/api/xfer/network-policy', {
      method: 'POST',
      body: JSON.stringify({ wifi_only: wifiOnly })
    })
  },
  reportNetworkState(body: {
    network_type: string
    metered?: boolean
  }): Promise<NetworkPolicyDTO> {
    return requestJSON('/api/xfer/network-state', {
      method: 'POST',
      body: JSON.stringify(body)
    })
  },
  createXferTask(body: {
    account_id: string
    direction: 'upload' | 'download'
    local_path: string
    vfs_path: string
    sequential_play?: boolean
  }): Promise<XferTaskItem> {
    return requestJSON('/api/xfer/tasks', {
      method: 'POST',
      body: JSON.stringify(body)
    })
  },
  listVFSDir(path = '/', signal?: AbortSignal): Promise<VFSDirListResponse> {
    const q = new URLSearchParams({ path })
    return requestJSON(`/api/vfs/ls?${q.toString()}`, signal ? { signal } : undefined)
  },
  getVFSSettings(): Promise<{ allow_delete: boolean }> {
    return requestJSON('/api/vfs/settings')
  },
  setVFSSettings(allowDelete: boolean): Promise<{ allow_delete: boolean }> {
    return requestJSON('/api/vfs/settings', {
      method: 'POST',
      body: JSON.stringify({ allow_delete: allowDelete })
    })
  },
  vfsMkdir(parentPath: string, name: string): Promise<{ ok: boolean; path: string }> {
    return requestJSON('/api/vfs/mkdir', {
      method: 'POST',
      body: JSON.stringify({ parent_path: parentPath, name })
    })
  },
  createVFSFile(body: {
    path: string
    batch_id?: string
  }): Promise<{ ok: boolean; path: string }> {
    return requestJSON('/api/vfs/create-file', {
      method: 'POST',
      body: JSON.stringify(body)
    })
  },
  vfsRename(path: string, newName: string): Promise<{ ok: boolean; old_path?: string; path: string }> {
    return requestJSON('/api/vfs/rename', {
      method: 'POST',
      body: JSON.stringify({ path, new_name: newName })
    })
  },
  vfsMove(
    srcPath: string,
    dstDir: string,
    onConflict?: ConflictPolicy
  ): Promise<{
    ok: boolean
    src_path?: string
    path: string
    skipped?: boolean
    conflict_action?: ConflictPolicy
  }> {
    return requestJSON('/api/vfs/move', {
      method: 'POST',
      body: JSON.stringify({
        src_path: srcPath,
        dst_dir: dstDir,
        ...(onConflict ? { on_conflict: onConflict } : {})
      })
    })
  },
  vfsCopy(body: {
    src_path: string
    dst_dir: string
    new_name?: string
    on_conflict?: ConflictPolicy
  }): Promise<{
    ok: boolean
    src_path: string
    dst_path: string
    bytes_copied: number
    skipped?: boolean
    conflict_action?: ConflictPolicy
  }> {
    return requestJSON('/api/vfs/copy', {
      method: 'POST',
      body: JSON.stringify(body)
    })
  },
  vfsDelete(path: string, confirmName: string): Promise<{ ok: boolean; deleted_path: string }> {
    return requestJSON('/api/vfs/delete', {
      method: 'POST',
      body: JSON.stringify({ path, confirm_name: confirmName })
    })
  },
  listLocalFS(
    params?: { path?: string; include_files?: boolean; include_roots?: boolean; refresh?: boolean },
    signal?: AbortSignal
  ): Promise<LocalFSListResponse> {
    const q = new URLSearchParams()
    if (params?.path) q.set('path', params.path)
    q.set('include_files', params?.include_files ? '1' : '0')
    if (params?.include_roots === false) {
      q.set('include_roots', '0')
    }
    if (params?.refresh) {
      q.set('refresh', '1')
    }
    return requestJSON(`/api/fs/local-list?${q.toString()}`, signal ? { signal } : undefined)
  },
  createXferBatch(body: {
    account_id?: string
    direction: 'download' | 'upload'
    vfs_paths?: string[]
    target_local_dir?: string
    local_paths?: string[]
    target_vfs_dir?: string
    on_conflict?: ConflictPolicy
  }): Promise<XferBatchResponse> {
    return requestJSON('/api/xfer/batch', {
      method: 'POST',
      body: JSON.stringify(body)
    })
  },
  createCloudXferBatch(body: {
    src_paths: string[]
    dst_dir: string
    mode: 'copy' | 'move'
    on_conflict?: CloudConflictPolicy
  }): Promise<CloudXferBatchResponse> {
    return requestJSON('/api/xfer/cloud-batch', {
      method: 'POST',
      body: JSON.stringify(body)
    })
  },
  getCloudXferSettings(): Promise<CloudXferSettingsDTO> {
    return requestJSON('/api/xfer/cloud-settings')
  },
  setCloudXferSettings(
    defaultConflictPolicy: CloudConflictPolicy
  ): Promise<CloudXferSettingsDTO> {
    return requestJSON('/api/xfer/cloud-settings', {
      method: 'POST',
      body: JSON.stringify({ default_conflict_policy: defaultConflictPolicy })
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
  deleteXferTask(
    id: string,
    deleteTemp?: boolean
  ): Promise<{ ok: boolean; delete_temp?: boolean }> {
    const qs =
      typeof deleteTemp === 'boolean' ? `?delete_temp=${deleteTemp ? '1' : '0'}` : ''
    return requestJSON(`/api/xfer/tasks/${encodeURIComponent(id)}${qs}`, {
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
    local_dir?: string
    remote_vfs_dir: string
    source_kind?: 'local' | 'cloud'
    source_account_id?: string
    source_vfs_dir?: string
    enabled: boolean
    run_now: boolean
    schedule_cron?: string
    delete_policy?: 'keep' | 'mirror'
    confirm_mirror?: string
    ignore_rules?: string
    verify_hash?: boolean
    wifi_only?: boolean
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
  getBackupState(id: string): Promise<BackupStateResponse> {
    return requestJSON(`/api/backups/${encodeURIComponent(id)}/state`)
  },
  listBackupFailures(id: string): Promise<BackupFailuresResponse> {
    return requestJSON(`/api/backups/${encodeURIComponent(id)}/failures`)
  },
  deleteBackupJob(id: string): Promise<{ ok: boolean }> {
    return requestJSON(`/api/backups/${encodeURIComponent(id)}`, {
      method: 'DELETE'
    })
  },
  configureMountCrypt(
    mountId: string,
    body: {
      enabled: boolean
      passphrase?: string
      encrypt_names: boolean
    }
  ): Promise<{ ok: boolean; crypt_enabled: boolean; crypt_encrypt_names: boolean }> {
    return requestJSON(`/api/crypt/mounts/${encodeURIComponent(mountId)}`, {
      method: 'POST',
      body: JSON.stringify(body)
    })
  },
  getShareSettings(): Promise<{
    direct_link_opt_in: boolean
    temp_mounts: TempShareMountItem[]
  }> {
    return requestJSON('/api/share/settings')
  },
  saveShareSettings(body: {
    direct_link_opt_in: boolean
    confirm_tos_risk: boolean
  }): Promise<{ direct_link_opt_in: boolean }> {
    return requestJSON('/api/share/settings', {
      method: 'POST',
      body: JSON.stringify(body)
    })
  },
  decodeShareQR(file: Blob, passcode?: string): Promise<DecodedShareQRResponse> {
    const form = new FormData()
    const fileName = file instanceof File && file.name ? file.name : 'qrcode.png'
    form.append('file', file, fileName)
    if (passcode && passcode.trim()) {
      form.append('passcode', passcode.trim())
    }
    return requestJSON<DecodedShareQRResponse>('/api/share/decode-qr', {
      method: 'POST',
      body: form
    })
  },
  parseShare(body: {
    session_id?: string
    raw_text?: string
    passcode?: string
    account_id?: string
    parent_fid?: string
    parent_dir?: string
  }): Promise<ShareParseResponse> {
    return requestJSON('/api/share/parse', {
      method: 'POST',
      body: JSON.stringify(body)
    })
  },
  saveShareToCloud(body: {
    session_id: string
    account_id: string
    to_pdir_fid?: string
    fids: string[]
  }): Promise<{ ok: boolean; task_id: string }> {
    return requestJSON('/api/share/save', {
      method: 'POST',
      body: JSON.stringify(body)
    })
  },
  resolveShareDirectLink(body: {
    session_id: string
    account_id: string
    fid: string
    enqueue_local_path?: string
  }): Promise<{ export: ExportBundle; xfer_task?: XferTaskItem }> {
    return requestJSON('/api/share/direct-link', {
      method: 'POST',
      body: JSON.stringify(body)
    })
  },
  createTempShareMount(body: {
    session_id?: string
    raw_text?: string
    passcode?: string
    account_id: string
    letter?: string
  }): Promise<TempShareMountItem> {
    return requestJSON('/api/share/temp-mounts', {
      method: 'POST',
      body: JSON.stringify(body)
    })
  },
  deleteTempShareMount(id: string): Promise<{ ok: boolean }> {
    return requestJSON(`/api/share/temp-mounts/${encodeURIComponent(id)}`, {
      method: 'DELETE'
    })
  },
  getROMGuides(params?: {
    manufacturer?: string
    brand?: string
  }): Promise<{ matched: ROMGuideItem; guides: ROMGuideItem[] }> {
    const q = new URLSearchParams()
    if (params?.manufacturer) q.set('manufacturer', params.manufacturer)
    if (params?.brand) q.set('brand', params.brand)
    const qs = q.toString()
    return requestJSON(`/api/mobile/rom-guides${qs ? '?' + qs : ''}`)
  },
  getGatewayLAN(): Promise<LANGatewayStatus> {
    return requestJSON('/api/gateway/lan')
  },
  setGatewayLAN(body: {
    enabled: boolean
    bind_ip?: string
    port?: number
    basic_user?: string
    passphrase?: string
    rotate_credential?: boolean
  }): Promise<LANGatewayStatus> {
    return requestJSON('/api/gateway/lan', {
      method: 'POST',
      body: JSON.stringify(body)
    })
  },
  getLANCandidates(): Promise<{
    gateway_addr: string
    candidates: string[]
    lan_notice: string
    lan_enabled?: boolean
    lan_base_url?: string
    source_code_path?: string
  }> {
    return requestJSON('/api/mobile/lan-candidates')
  },
  createPairQR(body: {
    target_url?: string
    label?: string
    ttl_minutes?: number
    read_only?: boolean
  }): Promise<PairQRCreateResponse> {
    return requestJSON('/api/mobile/pair/create', {
      method: 'POST',
      body: JSON.stringify(body)
    })
  },
  importPairQR(qrText: string, readOnly?: boolean): Promise<{ peer: PairedPeerItem }> {
    return requestJSON('/api/mobile/pair/import', {
      method: 'POST',
      body: JSON.stringify({
        qr_text: qrText,
        ...(typeof readOnly === 'boolean' ? { read_only: readOnly } : {})
      })
    })
  },
  listPairedPeers(): Promise<{ peers: PairedPeerItem[] }> {
    return requestJSON('/api/mobile/pair/peers')
  },
  deletePairedPeer(id: string): Promise<{ ok: boolean }> {
    return requestJSON(`/api/mobile/pair/peers/${encodeURIComponent(id)}`, {
      method: 'DELETE'
    })
  },
  getDownloadPathSettings(): Promise<DownloadPathSettingsDTO> {
    return requestJSON('/api/settings/download-path')
  },
  saveDownloadPathSettings(body: {
    default_download_dir?: string
    use_last_download_dir?: boolean
    last_download_dir?: string
    clear_last_download_dir?: boolean
  }): Promise<DownloadPathSettingsDTO> {
    return requestJSON('/api/settings/download-path', {
      method: 'POST',
      body: JSON.stringify(body)
    })
  },
  getExternalSettings(): Promise<ExternalBridgeSettings> {
    return requestJSON('/api/external/settings')
  },
  saveExternalSettings(body: {
    rpc_endpoint: string
    rpc_secret?: string
    clear_rpc_secret?: boolean
    default_dir?: string
    player_path?: string
    ffmpeg_path?: string
  }): Promise<ExternalBridgeSettings> {
    return requestJSON('/api/external/settings', {
      method: 'POST',
      body: JSON.stringify(body)
    })
  },
  testExternalRPC(body?: {
    rpc_endpoint?: string
    rpc_secret?: string
  }): Promise<ExternalRPCTestResponse> {
    return requestJSON('/api/external/test-rpc', {
      method: 'POST',
      body: JSON.stringify(body ?? {})
    })
  },
  pushExternalRPC(body: {
    vfs_path?: string
    vfs_paths?: string[]
    share_session_id?: string
    share_account_id?: string
    share_fid?: string
    dir?: string
    out?: string
    rpc_endpoint?: string
    rpc_secret?: string
  }): Promise<ExternalPushRPCResponse> {
    return requestJSON('/api/external/push-rpc', {
      method: 'POST',
      body: JSON.stringify(body)
    })
  },
  async openExternalPlayer(body: {
    vfs_path?: string
    xfer_task_id?: string
    share_session_id?: string
    share_account_id?: string
    share_fid?: string
    player_path?: string
  }): Promise<ExternalOpenPlayerResponse> {
    const res = await requestJSON<ExternalOpenPlayerResponse>('/api/external/open-player', {
      method: 'POST',
      body: JSON.stringify(body)
    })
    const androidBridge = typeof window !== 'undefined' ? window.RockPanAndroid : undefined
    if (
      !res.launched &&
      res.stream_url &&
      typeof androidBridge?.openMediaStream === 'function' &&
      androidBridge.openMediaStream(
        res.stream_url,
        inferMediaMimeFromFilename(res.file_name),
        res.file_name || ''
      )
    ) {
      return {
        ...res,
        launched: true,
        message: `已唤起手机外部播放器打开「${res.file_name || '媒体文件'}」`
      }
    }
    return res
  },
  getAuthCapabilities(): Promise<AuthCapabilitiesResponse> {
    return requestJSON('/api/auth/capabilities')
  },
  detectLocalProxies(): Promise<ProxyDetectResponse> {
    return requestJSON('/api/proxy/detect')
  },
  getDeveloperMode(): Promise<{ enabled: boolean }> {
    return requestJSON('/api/settings/developer-mode')
  },
  setDeveloperMode(enabled: boolean): Promise<{ enabled: boolean }> {
    return requestJSON('/api/settings/developer-mode', {
      method: 'POST',
      body: JSON.stringify({ enabled })
    })
  },
  getDriveConnectCatalog(clientPlatform?: 'desktop' | 'android'): Promise<DriveConnectCatalogResponse> {
    const plat =
      clientPlatform ||
      (typeof window !== 'undefined' && window.RockPanAndroid ? 'android' : 'desktop')
    return requestJSON(`/api/drives/connect/catalog?client=${encodeURIComponent(plat)}`)
  },
  startDriveConnect(body: DriveConnectStartRequest): Promise<DriveConnectSessionDTO> {
    return requestJSON('/api/drives/connect/start', {
      method: 'POST',
      body: JSON.stringify(body)
    })
  },
  pollDriveConnect(connectId: string): Promise<DriveConnectSessionDTO> {
    return requestJSON(`/api/drives/connect/${encodeURIComponent(connectId)}/status`)
  },
  verifyDriveConnect(
    connectId: string,
    body: { sms_code?: string; pasted_input?: string }
  ): Promise<DriveConnectSessionDTO> {
    return requestJSON(`/api/drives/connect/${encodeURIComponent(connectId)}/verify`, {
      method: 'POST',
      body: JSON.stringify(body)
    })
  },
  validatePresetDir(body: {
    driver?: string
    root_dir: string
    account_id?: string
  }): Promise<ValidatePresetDirResponse> {
    return requestJSON('/api/drives/connect/validate-dir', {
      method: 'POST',
      body: JSON.stringify(body)
    })
  },
  listDrives(): Promise<ListDrivesResponse> {
    return requestJSON('/api/drives')
  },
  mountDrive(
    id: string,
    body?: { enable?: boolean; letter?: string }
  ): Promise<DriveMountResponse> {
    return requestJSON(`/api/drives/${encodeURIComponent(id)}/mount`, {
      method: 'POST',
      body: JSON.stringify(body ?? {})
    })
  },
  batchMountDrives(body: {
    action: 'mount_all' | 'unmount_all'
    only_auto_mount?: boolean
  }): Promise<BatchMountResponse> {
    return requestJSON('/api/drives/mount-batch', {
      method: 'POST',
      body: JSON.stringify(body)
    })
  },
  getPerfTuning(): Promise<PerfTuningDTO> {
    return requestJSON('/api/perf/tuning')
  },
  updatePerfTuning(body: PerfTuningUpdatePayload): Promise<PerfTuningDTO> {
    return requestJSON('/api/perf/tuning', {
      method: 'POST',
      body: JSON.stringify(body)
    })
  },
  clearPerfCache(): Promise<{ ok: boolean; cleared_bytes: number }> {
    return requestJSON('/api/perf/cache/clear', {
      method: 'POST'
    })
  },
  patchDriveSettings(
    id: string,
    body: DriveSettingsPatchRequest
  ): Promise<{ ok: boolean; drive: DriveEntityDTO }> {
    return requestJSON(`/api/drives/${encodeURIComponent(id)}/settings`, {
      method: 'PATCH',
      body: JSON.stringify(body)
    })
  },
  renameDriveVolume(
    id: string,
    volumeName: string
  ): Promise<{ ok: boolean; volume_name: string }> {
    return requestJSON(`/api/drives/${encodeURIComponent(id)}/rename-volume`, {
      method: 'POST',
      body: JSON.stringify({ volume_name: volumeName })
    })
  },
  statDriveEntry(id: string, path: string, deep?: boolean): Promise<DriveEntryStatDTO> {
    const q = new URLSearchParams({ path })
    if (deep) q.set('deep', '1')
    return requestJSON(`/api/drives/${encodeURIComponent(id)}/stat?${q.toString()}`)
  },
  deleteDrive(id: string): Promise<{ ok: boolean; id: string; is_temp_share?: boolean }> {
    return requestJSON(`/api/drives/${encodeURIComponent(id)}`, {
      method: 'DELETE'
    })
  },
  listDriveFiles(
    id: string,
    params?: {
      path?: string
      sort_by?: 'name' | 'size' | 'mtime'
      order?: 'asc' | 'desc'
      q?: string
    }
  ): Promise<DriveFilesResponse> {
    const q = new URLSearchParams()
    if (params?.path) q.set('path', params.path)
    if (params?.sort_by) q.set('sort_by', params.sort_by)
    if (params?.order) q.set('order', params.order)
    if (params?.q) q.set('q', params.q)
    const qs = q.toString()
    return requestJSON(`/api/drives/${encodeURIComponent(id)}/files${qs ? '?' + qs : ''}`)
  },
  getDefaultLocation(): Promise<WorkspaceDefaultLocationDTO> {
    return requestJSON('/api/settings/default-location')
  },
  saveDefaultLocation(body: WorkspaceDefaultLocationDTO): Promise<WorkspaceDefaultLocationDTO> {
    return requestJSON('/api/settings/default-location', {
      method: 'POST',
      body: JSON.stringify(body)
    })
  },
  driveMkdir(
    id: string,
    parentPath: string,
    name: string,
    opts?: { recursive?: boolean; ensureExisting?: boolean }
  ): Promise<{
    ok: boolean
    already_exists?: boolean
    path: string
    name: string
    pool_id?: string
    target_account_id?: string
  }> {
    return requestJSON(`/api/drives/${encodeURIComponent(id)}/mkdir`, {
      method: 'POST',
      body: JSON.stringify({
        parent_path: parentPath,
        name,
        recursive: opts?.recursive || undefined,
        ensure_existing: opts?.ensureExisting || undefined
      })
    })
  },
  driveCreateFile(
    id: string,
    body: { parent_path: string; name: string; on_conflict?: ConflictPolicy }
  ): Promise<{
    ok: boolean
    path: string
    name: string
    skipped?: boolean
    conflict_action?: string
    pool_id?: string
    target_account_id?: string
  }> {
    return requestJSON(`/api/drives/${encodeURIComponent(id)}/create-file`, {
      method: 'POST',
      body: JSON.stringify(body)
    })
  },
  resolveDriveWriteTarget(
    id: string,
    dir: string
  ): Promise<{ ok: boolean; pool_id?: string; target_account_id: string; target_vfs_dir: string }> {
    const q = new URLSearchParams({ dir: dir || '/' })
    return requestJSON(`/api/drives/${encodeURIComponent(id)}/write-target?${q.toString()}`)
  },
  uploadDriveFile(
    id: string,
    params: { dir: string; file: File; onConflict?: ConflictPolicy; ensureDir?: boolean }
  ): Promise<DriveUploadResponse> {
    const form = new FormData()
    form.append('dir', params.dir || '/')
    form.append('on_conflict', params.onConflict ?? 'ask')
    if (params.ensureDir) {
      form.append('ensure_dir', '1')
    }
    form.append('file', params.file, params.file.name)
    return requestJSON<DriveUploadResponse>(`/api/drives/${encodeURIComponent(id)}/upload`, {
      method: 'POST',
      body: form
    })
  },
  uploadDriveFileWithProgress(
    id: string,
    params: {
      dir: string
      file: File
      onConflict?: ConflictPolicy
      ensureDir?: boolean
      signal?: AbortSignal
      onProgress?: (loaded: number, total: number) => void
    }
  ): Promise<DriveUploadResponse> {
    return new Promise((resolve, reject) => {
      if (params.signal?.aborted) {
        reject(new DOMException('Aborted', 'AbortError'))
        return
      }
      const xhr = new XMLHttpRequest()
      xhr.open('POST', `/api/drives/${encodeURIComponent(id)}/upload`, true)
      xhr.withCredentials = true
      xhr.setRequestHeader('X-RockPan-Client', 'webview')

      const totalSize = Number.isFinite(params.file.size) && params.file.size >= 0 ? params.file.size : 0
      const cleanup = () => {
        if (params.signal) {
          params.signal.removeEventListener('abort', onAbort)
        }
      }
      const onAbort = () => {
        try {
          xhr.abort()
        } catch {
          // ignore
        }
        cleanup()
        reject(new DOMException('Aborted', 'AbortError'))
      }
      if (params.signal) {
        params.signal.addEventListener('abort', onAbort, { once: true })
      }

      xhr.upload.onprogress = (ev) => {
        if (!params.onProgress) return
        const denom = totalSize > 0 ? totalSize : ev.total > 0 ? ev.total : 0
        const loaded = denom > 0 ? Math.max(0, Math.min(denom, ev.loaded)) : Math.max(0, ev.loaded)
        params.onProgress(loaded, denom)
      }

      xhr.onerror = () => {
        cleanup()
        reject(new APIError('上传网络连接中断', 0, 'network_error'))
      }
      xhr.onabort = () => {
        cleanup()
        reject(new DOMException('Aborted', 'AbortError'))
      }
      xhr.onload = () => {
        cleanup()
        let payload: Record<string, unknown> = {}
        try {
          payload = JSON.parse(xhr.responseText || '{}') as Record<string, unknown>
        } catch {
          payload = {}
        }
        if (xhr.status >= 200 && xhr.status < 300) {
          params.onProgress?.(totalSize, totalSize)
          resolve(payload as unknown as DriveUploadResponse)
          return
        }
        const msg =
          typeof payload.error === 'string' && payload.error
            ? payload.error
            : `上传请求失败 (${xhr.status})`
        const code = typeof payload.code === 'string' ? payload.code : undefined
        reject(new APIError(msg, xhr.status, code, payload))
      }

      const form = new FormData()
      form.append('dir', params.dir || '/')
      form.append('on_conflict', params.onConflict ?? 'ask')
      if (params.ensureDir) {
        form.append('ensure_dir', '1')
      }
      form.append('file', params.file, params.file.name)
      xhr.send(form)
    })
  },
  async fetchDrivePreview(id: string, path: string): Promise<DrivePreviewResult> {
    const q = new URLSearchParams({ path })
    const resp = await fetch(`/api/drives/${encodeURIComponent(id)}/preview?${q.toString()}`, {
      method: 'GET',
      credentials: 'same-origin',
      headers: {
        'X-RockPan-Client': 'webview'
      }
    })
    if (!resp.ok) {
      const payload = await resp.json().catch(() => ({}))
      const msg =
        typeof payload?.error === 'string' ? payload.error : `预览请求失败 (${resp.status})`
      const code = typeof payload?.code === 'string' ? payload.code : undefined
      const details =
        payload && typeof payload === 'object' ? (payload as Record<string, unknown>) : undefined
      throw new APIError(msg, resp.status, code, details)
    }
    const rawMod = Number(resp.headers.get('X-RockPan-Mod-Time') || '')
    const rawSize = Number(resp.headers.get('X-RockPan-Size') || '')
    const modTime = Number.isFinite(rawMod) && rawMod > 0 ? rawMod : undefined
    const size = Number.isFinite(rawSize) && rawSize >= 0 ? rawSize : undefined
    const contentType = (resp.headers.get('Content-Type') || '').toLowerCase()
    if (contentType.startsWith('image/')) {
      const blob = await resp.blob()
      return {
        kind: 'image',
        contentType,
        blob,
        modTime,
        size
      }
    }
    if (contentType === 'application/pdf' || contentType.startsWith('application/pdf;')) {
      const blob = await resp.blob()
      return {
        kind: 'pdf',
        contentType,
        blob,
        modTime,
        size
      }
    }
    const text = await resp.text()
    return {
      kind: 'text',
      contentType: contentType || 'text/plain; charset=utf-8',
      text,
      modTime,
      size
    }
  },
  searchFiles(params: SearchFilesParams): Promise<SearchResponseDTO> {
    const q = new URLSearchParams()
    if (params.q && params.q.trim()) q.set('q', params.q.trim())
    if (params.scope) q.set('scope', params.scope)
    if (params.drive_id) q.set('drive_id', params.drive_id)
    if (params.path) q.set('path', params.path)
    if (params.category) q.set('category', params.category)
    if (params.min_size && params.min_size > 0) q.set('min_size', String(params.min_size))
    if (params.max_size && params.max_size > 0) q.set('max_size', String(params.max_size))
    if (params.modified_after && params.modified_after > 0) {
      q.set('modified_after', String(params.modified_after))
    }
    if (params.modified_before && params.modified_before > 0) {
      q.set('modified_before', String(params.modified_before))
    }
    if (params.sort_by) q.set('sort_by', params.sort_by)
    if (params.limit && params.limit > 0) q.set('limit', String(params.limit))
    return requestJSON(`/api/search?${q.toString()}`)
  },
  reindexSearch(body?: {
    drive_id?: string
    path?: string
    max_depth?: number
  }): Promise<SearchReindexResponse> {
    return requestJSON('/api/search/reindex', {
      method: 'POST',
      body: JSON.stringify(body ?? {})
    })
  },
  getSearchIndexStatus(): Promise<SearchIndexStatusDTO> {
    return requestJSON('/api/search/index-status')
  },
  updateSearchIndexConfig(body: {
    enabled?: boolean
    interval_minutes?: number
    max_depth?: number
    max_entries_per_drive?: number
  }): Promise<SearchIndexStatusDTO> {
    return requestJSON('/api/search/index-config', {
      method: 'POST',
      body: JSON.stringify(body)
    })
  },
  migrateCryptVault(body: CryptMigrateRequest): Promise<CryptMigrateResponse> {
    return requestJSON('/api/crypt/migrate', {
      method: 'POST',
      body: JSON.stringify(body)
    })
  },
  getQuickAccess(): Promise<QuickAccessResponse> {
    return requestJSON('/api/quick-access')
  },
  addFavorite(body: QuickAccessUpsertRequest): Promise<QuickAccessResponse & { ok: boolean }> {
    return requestJSON('/api/quick-access/favorites', {
      method: 'POST',
      body: JSON.stringify(body)
    })
  },
  removeFavorite(driveId: string, path: string): Promise<QuickAccessResponse & { ok: boolean }> {
    const q = new URLSearchParams({ drive_id: driveId, path })
    return requestJSON(`/api/quick-access/favorites?${q.toString()}`, {
      method: 'DELETE'
    })
  },
  recordRecent(body: QuickAccessUpsertRequest): Promise<QuickAccessResponse & { ok: boolean }> {
    return requestJSON('/api/quick-access/recents', {
      method: 'POST',
      body: JSON.stringify(body)
    })
  },
  removeRecent(driveId?: string, path?: string): Promise<QuickAccessResponse & { ok: boolean }> {
    if (driveId) {
      const q = new URLSearchParams({ drive_id: driveId, path: path || '/' })
      return requestJSON(`/api/quick-access/recents?${q.toString()}`, {
        method: 'DELETE'
      })
    }
    return requestJSON('/api/quick-access/recents', {
      method: 'DELETE'
    })
  },
  startDedupeScan(body?: DedupeScanRequest): Promise<DedupeScanDTO> {
    return requestJSON('/api/dedupe/scans', {
      method: 'POST',
      body: JSON.stringify(body ?? {})
    })
  },
  getLatestDedupeScan(): Promise<DedupeScanDTO> {
    return requestJSON('/api/dedupe/scans/latest')
  },
  getDedupeScan(id: string): Promise<DedupeScanDTO> {
    return requestJSON(`/api/dedupe/scans/${encodeURIComponent(id)}`)
  },
  cancelDedupeScan(id: string): Promise<DedupeScanDTO> {
    return requestJSON(`/api/dedupe/scans/${encodeURIComponent(id)}/cancel`, {
      method: 'POST'
    })
  },
  cleanDuplicates(body: DedupeCleanRequest): Promise<DedupeCleanResponse> {
    return requestJSON('/api/dedupe/clean', {
      method: 'POST',
      body: JSON.stringify(body)
    })
  },
  listOpLogs(params?: {
    batch_id?: string
    status?: string
    op_type?: string
    limit?: number
    offset?: number
  }): Promise<OpLogListDTO> {
    const q = new URLSearchParams()
    if (params?.batch_id) q.set('batch_id', params.batch_id)
    if (params?.status) q.set('status', params.status)
    if (params?.op_type) q.set('op_type', params.op_type)
    if (params?.limit && params.limit > 0) q.set('limit', String(params.limit))
    if (typeof params?.offset === 'number' && params.offset >= 0) {
      q.set('offset', String(params.offset))
    }
    const qs = q.toString()
    return requestJSON(`/api/op-logs${qs ? '?' + qs : ''}`)
  },
  retryOpLog(id: number): Promise<OpLogRetryResponse> {
    return requestJSON(`/api/op-logs/${encodeURIComponent(String(id))}/retry`, {
      method: 'POST'
    })
  },
  async exportMigrationBundle(
    passphrase: string
  ): Promise<{ filename: string; size_bytes: number }> {
    const resp = await fetch('/api/migration/export', {
      method: 'POST',
      credentials: 'same-origin',
      headers: {
        'Content-Type': 'application/json',
        'X-RockPan-Client': 'webview'
      },
      body: JSON.stringify({ passphrase })
    })
    if (!resp.ok) {
      const errBody = await resp.json().catch(() => ({}))
      const msg =
        typeof errBody?.error === 'string'
          ? errBody.error
          : `导出 .rpbak 迁移包失败 (${resp.status})`
      throw new Error(msg)
    }
    const blob = await resp.blob()
    const disp = resp.headers.get('Content-Disposition') || ''
    const match = /filename="?([^";]+)"?/i.exec(disp)
    const rawName = match?.[1] || `rockpan-backup-${Date.now()}.rpbak`
    const savedName = await saveBlobToHostOrBrowser(blob, rawName, 'application/octet-stream')
    return { filename: savedName, size_bytes: blob.size }
  },
  importMigrationBundle(params: {
    file: File
    passphrase: string
    conflictPolicy?: 'skip' | 'overwrite'
  }): Promise<MigrationImportSummaryDTO> {
    const form = new FormData()
    form.append('file', params.file, params.file.name)
    form.append('passphrase', params.passphrase)
    form.append('conflict_policy', params.conflictPolicy ?? 'skip')
    return requestJSON<MigrationImportSummaryDTO>('/api/migration/import', {
      method: 'POST',
      body: form
    })
  },

  async getDriveStreamURL(driveId: string, path: string): Promise<DriveStreamURLResponse> {
    const query = new URLSearchParams({ path })
    return requestJSON<DriveStreamURLResponse>(
      `/api/drives/${encodeURIComponent(driveId)}/stream-url?${query.toString()}`
    )
  },

  async getUpdateSettings(): Promise<UpdateSettingsDTO> {
    return requestJSON<UpdateSettingsDTO>('/api/settings/update')
  },

  async saveUpdateConfig(payload: {
    release_api_url: string
    use_proxy: boolean
  }): Promise<UpdateSettingsDTO> {
    return requestJSON<UpdateSettingsDTO>('/api/settings/update/config', {
      method: 'POST',
      body: JSON.stringify(payload)
    })
  },

  async checkForUpdates(payload?: {
    release_api_url?: string
    use_proxy?: boolean
  }): Promise<UpdateCheckResultDTO> {
    return requestJSON<UpdateCheckResultDTO>('/api/settings/update/check', {
      method: 'POST',
      body: JSON.stringify(payload ?? {})
    })
  },

  async getSelfUpdateStatus(): Promise<{
    self_update_supported: boolean
    update_task: SelfUpdateStateDTO
    staged_update?: StagedUpdateDTO | null
  }> {
    return requestJSON('/api/settings/update/status')
  },

  async getMCPSettings(reveal = false): Promise<MCPSettingsDTO> {
    const suffix = reveal ? '?reveal=1' : ''
    return requestJSON<MCPSettingsDTO>(`/api/settings/mcp${suffix}`)
  },

  async saveMCPSettings(payload: MCPSettingsUpdatePayload): Promise<MCPSettingsDTO> {
    return requestJSON<MCPSettingsDTO>('/api/settings/mcp', {
      method: 'POST',
      body: JSON.stringify(payload)
    })
  },

  async rotateMCPAuth(): Promise<MCPSettingsDTO> {
    return requestJSON<MCPSettingsDTO>('/api/settings/mcp/rotate', {
      method: 'POST'
    })
  },

  async getSyncMountLANIPs(signal?: AbortSignal): Promise<SyncMountLANIPsResponseDTO> {
    return requestJSON<SyncMountLANIPsResponseDTO>('/api/sync-mount/lan-ips', { signal })
  },

  async createSyncMountSession(
    payload: {
      drive_ids: string[]
      mode?: 'offline' | 'lan'
      ttl_seconds?: number
      include_crypt?: boolean
      bind_ips?: string[]
      extras?: SyncMountExtrasSelectionDTO
    },
    signal?: AbortSignal
  ): Promise<SyncMountSessionCreateDTO> {
    return requestJSON<SyncMountSessionCreateDTO>('/api/sync-mount/sessions', {
      method: 'POST',
      body: JSON.stringify(payload),
      signal
    })
  },

  async getSyncMountSession(
    id: string,
    signal?: AbortSignal
  ): Promise<SyncMountSessionSnapshotDTO> {
    return requestJSON<SyncMountSessionSnapshotDTO>(
      `/api/sync-mount/sessions/${encodeURIComponent(id)}`,
      { signal }
    )
  },

  async revokeSyncMountSession(id: string): Promise<{ ok: boolean; status: string }> {
    return requestJSON<{ ok: boolean; status: string }>(
      `/api/sync-mount/sessions/${encodeURIComponent(id)}`,
      { method: 'DELETE' }
    )
  },

  async previewSyncMount(payload: {
    qr_uri?: string
    frames?: string[]
    pin?: string
  }): Promise<SyncMountPreviewResponseDTO> {
    return requestJSON<SyncMountPreviewResponseDTO>('/api/sync-mount/preview', {
      method: 'POST',
      body: JSON.stringify(payload)
    })
  },

  async applySyncMount(payload: {
    staging_id: string
    selected_account_ids?: string[]
    conflict_policy?: 'skip' | 'overwrite' | 'keep_new'
    auto_mount?: boolean
    selected_extras?: SyncMountExtrasSelectionDTO
  }): Promise<SyncMountApplyResponseDTO> {
    return requestJSON<SyncMountApplyResponseDTO>('/api/sync-mount/apply', {
      method: 'POST',
      body: JSON.stringify(payload)
    })
  },

  async decodeSyncMountImage(file: Blob): Promise<{ raw_text: string }> {
    const form = new FormData()
    const fileName = file instanceof File && file.name ? file.name : 'sync_qr.png'
    form.append('file', file, fileName)
    return requestJSON<{ raw_text: string }>('/api/sync-mount/decode-image', {
      method: 'POST',
      body: form
    })
  },

  async probeSyncMountPush(payload: {
    qr_uri?: string
    endpoint?: string
  }): Promise<SyncMountPushProbeResponseDTO> {
    return requestJSON<SyncMountPushProbeResponseDTO>('/api/sync-mount/push-probe', {
      method: 'POST',
      body: JSON.stringify(payload)
    })
  },

  async pushSyncMountToPeer(payload: {
    qr_uri?: string
    endpoint?: string
    pin: string
    drive_ids: string[]
    include_crypt?: boolean
    extras?: SyncMountExtrasSelectionDTO
  }): Promise<SyncMountPushResponseDTO> {
    return requestJSON<SyncMountPushResponseDTO>('/api/sync-mount/push', {
      method: 'POST',
      body: JSON.stringify(payload)
    })
  },

  async downloadSelfUpdate(payload?: {
    target_version?: string
    asset_name?: string
    asset_url?: string
    asset_sha256?: string
    checksums_url?: string
    use_proxy?: boolean
  }): Promise<SelfUpdateStateDTO> {
    return requestJSON<SelfUpdateStateDTO>('/api/settings/update/download', {
      method: 'POST',
      body: JSON.stringify(payload ?? {})
    })
  },

  async applySelfUpdate(): Promise<{
    ok: boolean
    status: string
    target_version: string
    message: string
  }> {
    return requestJSON('/api/settings/update/apply', {
      method: 'POST',
      body: '{}'
    })
  },

  async getWinFspStatus(): Promise<WinFspWizardStatusDTO> {
    return requestJSON<WinFspWizardStatusDTO>('/api/system/winfsp/status')
  },

  async startWinFspInstall(payload: {
    method: 'auto' | 'winget' | 'msi' | 'open_release'
    use_proxy?: boolean
  }): Promise<WinFspInstallResponseDTO> {
    return requestJSON<WinFspInstallResponseDTO>('/api/system/winfsp/install', {
      method: 'POST',
      body: JSON.stringify(payload)
    })
  },

  async getDiagnosticsSummary(): Promise<DiagnosticsSummaryDTO> {
    return requestJSON<DiagnosticsSummaryDTO>('/api/diagnostics/summary')
  },

  async listDriveSubtitles(
    driveId: string,
    path: string
  ): Promise<{ ok: boolean; tracks: DriveSubtitleTrackDTO[] }> {
    const q = new URLSearchParams({ path })
    return requestJSON(`/api/drives/${encodeURIComponent(driveId)}/subtitles?${q.toString()}`)
  },

  async fetchDriveSubtitleVTT(driveId: string, path: string): Promise<string> {
    const q = new URLSearchParams({ path })
    const resp = await fetch(
      `/api/drives/${encodeURIComponent(driveId)}/subtitle?${q.toString()}`,
      {
        method: 'GET',
        credentials: 'same-origin',
        headers: {
          'X-RockPan-Client': 'webview'
        }
      }
    )
    if (!resp.ok) {
      const payload = await resp.json().catch(() => ({}))
      const msg =
        typeof payload?.error === 'string' ? payload.error : `字幕加载失败 (${resp.status})`
      throw new APIError(msg, resp.status)
    }
    return await resp.text()
  },

  async getMediaProgress(driveId: string, path: string): Promise<MediaProgressDTO> {
    const q = new URLSearchParams({ drive_id: driveId, path })
    return requestJSON<MediaProgressDTO>(`/api/media/progress?${q.toString()}`)
  },

  async saveMediaProgress(body: {
    drive_id: string
    path: string
    position_sec: number
    duration_sec: number
  }): Promise<MediaProgressDTO> {
    return requestJSON<MediaProgressDTO>('/api/media/progress', {
      method: 'POST',
      body: JSON.stringify(body)
    })
  },

  async saveDriveTextFile(
    driveId: string,
    body: {
      path: string
      content: string
      expected_mod_time?: number
      expected_size?: number
      force?: boolean
    }
  ): Promise<SaveDriveTextResponse> {
    return requestJSON<SaveDriveTextResponse>(
      `/api/drives/${encodeURIComponent(driveId)}/save-text`,
      {
        method: 'POST',
        body: JSON.stringify(body)
      }
    )
  },

  async fetchDriveThumbnailBlob(
    driveId: string,
    path: string,
    width = 256,
    signal?: AbortSignal
  ): Promise<Blob> {
    const q = new URLSearchParams({ path, w: String(width) })
    const resp = await fetch(`/api/drives/${encodeURIComponent(driveId)}/thumb?${q.toString()}`, {
      method: 'GET',
      credentials: 'same-origin',
      signal,
      headers: {
        'X-RockPan-Client': 'webview'
      }
    })
    if (!resp.ok) {
      throw new APIError(`缩略图加载失败 (${resp.status})`, resp.status)
    }
    return await resp.blob()
  }
}

export interface AuthProviderCapability {
  driver: string
  private_oauth_ready: boolean
  direct_secret_ready: boolean
  worker_ready: boolean
  one_click_supported: boolean
  recommended_channel: string
  mode: 'private_direct' | 'private_worker' | 'manual'
  client_id_mask: string
  worker_host_mask?: string
  label: string
}

export interface AuthCapabilitiesResponse {
  private_oauth_injected: boolean
  worker_configured: boolean
  worker_host_mask?: string
  baidu: AuthProviderCapability
  google: AuthProviderCapability
}

export interface DetectedProxyItem {
  url: string
  scheme: string
  port: number
  source: string
  label: string
  latency_ms: number
}

export interface ProxyDetectResponse {
  found: boolean
  recommended: string
  latency_ms: number
  proxies: DetectedProxyItem[]
  elapsed_ms: number
}

export type DriveConnectMethodKey =
  | 'native_qr'
  | 'webview_scan'
  | 'android_webview_login'
  | 'oauth_browser'
  | 'sms'
  | 'password'
  | 's3_config'
  | 'onedrive_token'
  | 'manual_token'

export interface DriveConnectMethodOption {
  method: DriveConnectMethodKey
  label: string
  hint: string
  stability_note?: string
}

export interface DriveConnectProviderDTO {
  driver: string
  name: string
  tier: 'primary' | 'extended'
  tagline: string
  experimental?: boolean
  stability_tier?: 'stable' | 'watch' | 'volatile'
  credential_tip?: string
  primary_method: DriveConnectMethodKey
  primary_label: string
  primary_hint: string
  fallback_methods: DriveConnectMethodOption[]
  needs_proxy: boolean
  requires_online_opt_in: boolean
  supports_root_dir: boolean
  supports_backup_driver: boolean
}

export interface DriveConnectCatalogResponse {
  client_platform?: 'desktop' | 'android'
  primary: DriveConnectProviderDTO[]
  extended: DriveConnectProviderDTO[]
  capabilities: AuthCapabilitiesResponse
  free_letters: string[]
  developer_mode: boolean
}

export interface DriveConnectStartRequest {
  driver: string
  method?: DriveConnectMethodKey
  label?: string
  root_dir?: string
  proxy?: string
  use_online_api?: boolean
  use_web_fallback?: boolean
  enable_backup?: boolean
  auto_mount?: boolean
  letter?: string
  profile?: string
  region?: string
  yun139_type?: string
  phone?: string
  username?: string
  password?: string
  client_id?: string
  client_secret?: string
  open_browser?: boolean
  use_proxy?: boolean
  headless_qr?: boolean
  pasted_input?: string
  addition?: Record<string, unknown>
}

export interface DriveConnectSessionDTO {
  connect_id: string
  kind: 'scan' | 'oauth' | 'sms' | 'direct'
  session_id?: string
  driver: string
  method: string
  state: 'waiting' | 'scanned' | 'need_sms' | 'confirmed' | 'expired' | 'error'
  message: string
  qr_data_url?: string
  auth_url?: string
  redirect_uri?: string
  deliver_url?: string
  ipc_key?: string
  capture_origins?: string[]
  proxy_url?: string
  proxy_auto_detected?: boolean
  used_private_oauth?: boolean
  root_dir?: string
  account_id?: string
  mounted_letter?: string
}

export interface ValidatePresetDirResponse {
  valid: boolean
  normalized_path: string
  exists?: boolean
  is_dir?: boolean
  message: string
}

export type ConflictPolicy = 'overwrite' | 'skip' | 'rename' | 'ask'

export interface MountIssueHintDTO {
  need_fix: boolean
  title: string
  summary: string
  fix_powershell?: string
  items?: PreflightItem[]
}

export interface DriveQuotaDTO {
  total: number
  used: number
}

export interface DriveCryptDTO {
  enabled: boolean
  encrypt_names: boolean
  scope_prefix: string
  has_passphrase: boolean
}

export interface DriveProbeDTO {
  last_probe_ts: number
  last_ok: boolean
  last_latency_ms: number
  last_err_code: string
  alert_active: boolean
  backup_active: boolean
  credential_health?: 'healthy' | 'expiring_soon' | 'expired' | 'unknown'
  credential_mode?: string
  credential_updated_at?: number
  credential_expires_at?: number
  credential_age_days?: number
  credential_warning?: string
  advice: ProbeAdviceItem
}

export type DriveProxyMode = 'direct' | 'global' | 'custom'

export interface DrivePermissionsDTO {
  can_mkdir: boolean
  can_create_file: boolean
  can_rename: boolean
  can_move: boolean
  can_copy: boolean
  can_delete: boolean
  can_upload: boolean
  delete_gate_enabled: boolean
  read_only_reason?: string
}

export interface DriveEntryStatDTO {
  drive_id: string
  drive_name: string
  name: string
  path: string
  size: number
  mod_time: number
  is_dir: boolean
  category: BrowserMediaCategory
  hash?: string
  in_crypt_scope: boolean
  item_count?: number
  folder_count?: number
  file_count?: number
  total_size?: number
  deep_computed: boolean
  permissions: DrivePermissionsDTO
}

export interface WorkspaceDefaultLocationDTO {
  kind: 'root' | 'drive'
  drive_id?: string
  path?: string
  updated_at?: number
}

export interface DriveEntityDTO {
  id: string
  name: string
  volume_name?: string
  driver: string
  driver_title: string
  status: string
  status_msg?: string
  is_temp_share: boolean
  is_union_pool?: boolean
  union_member_count?: number
  union_write_policy?: string
  union_read_policy?: string
  expires_at?: number
  letter: string
  mounted: boolean
  auto_mount: boolean
  read_only: boolean
  profile: string
  link_mode: string
  effective_link_mode: string
  proxy: string
  proxy_mode?: DriveProxyMode
  effective_proxy?: string
  quota: DriveQuotaDTO
  crypt: DriveCryptDTO
  permissions?: DrivePermissionsDTO
  probe?: DriveProbeDTO
  mount_issue_hint?: MountIssueHintDTO
  updated_at: number
}

export interface ListDrivesResponse {
  drives: DriveEntityDTO[]
  default_location?: WorkspaceDefaultLocationDTO
  free_letters: string[]
  profiles: ProfileSpecItem[]
  mount_issue_hint?: MountIssueHintDTO | null
  auto_mount_in_progress?: boolean
}

export interface DriveMountResponse {
  ok: boolean
  id: string
  mounted: boolean
  letter: string
  mount_issue_hint?: MountIssueHintDTO | null
}

export interface DriveSettingsPatchRequest {
  name?: string
  volume_name?: string
  letter?: string
  auto_mount?: boolean
  read_only?: boolean
  profile?: string
  link_mode?: string
  proxy?: string
  proxy_mode?: DriveProxyMode
  crypt?: {
    enabled?: boolean
    encrypt_names?: boolean
    scope_prefix?: string
    passphrase?: string
  }
}

export interface DriveFileEntryDTO {
  name: string
  path: string
  size: number
  mod_time: number
  is_dir: boolean
  category: BrowserMediaCategory
  hash?: string
  in_crypt_scope: boolean
  source_drive_id?: string
  source_path?: string
  source_count?: number
}

export interface DriveFilesResponse {
  drive_id: string
  path: string
  parent_path: string
  sort_by: 'name' | 'size' | 'mtime'
  order: 'asc' | 'desc'
  query: string
  mounted?: boolean
  letter?: string
  read_only: boolean
  allow_delete: boolean
  crypt_enabled: boolean
  crypt_scope_prefix: string
  breadcrumbs: BrowserBreadcrumbItem[]
  entries: DriveFileEntryDTO[]
}

export interface DriveUploadResponse {
  ok: boolean
  skipped?: boolean
  conflict_action: ConflictPolicy
  name: string
  path: string
  size?: number
}

export interface DrivePreviewResult {
  kind: 'image' | 'text' | 'pdf'
  contentType: string
  blob?: Blob
  text?: string
  modTime?: number
  size?: number
}

export interface DriveSubtitleTrackDTO {
  name: string
  path: string
  ext: string
  label: string
  lang: string
}

export interface MediaProgressDTO {
  ok: boolean
  cleared?: boolean
  drive_id: string
  path: string
  position_sec: number
  duration_sec: number
  updated_at: number
}

export interface SaveDriveTextResponse {
  ok: boolean
  path: string
  size: number
  mod_time: number
}

export interface VideoQualityOption {
  id: string
  label: string
  url: string
  type: 'native' | 'hls'
  is_default?: boolean
}

export interface DriveStreamURLResponse {
  ok: boolean
  stream_url: string
  proxy_stream_url?: string
  driver?: string
  hls_auto_url?: string
  remux_hls_url?: string
  ffmpeg_available?: boolean
  qualities?: VideoQualityOption[]
  mime_type: string
  file_name: string
  size: number
  media_kind: 'video' | 'audio' | 'other'
  inline_supported: boolean
}

export interface StagedUpdateDTO {
  target_version: string
  asset_name: string
  zip_sha256: string
  exe_sha256: string
  staged_at: number
  verified: boolean
  checksum_source: 'release_sha256sums' | 'manifest_sha256' | 'bundle_sha256sums' | string
}

export interface SelfUpdateStateDTO {
  status: 'idle' | 'downloading' | 'verifying' | 'ready' | 'applying' | 'error'
  target_version?: string
  asset_name?: string
  downloaded_bytes: number
  total_bytes: number
  verified_sha256?: string
  message?: string
  error?: string
  updated_at?: number
}

export interface WinFspWizardStatusDTO {
  os: string
  arch: string
  supported: boolean
  installed: boolean
  dll_present: boolean
  compiled_in: boolean
  winget_available: boolean
  release_page_url: string
  winget_command: string
  recommended_method: 'already_ready' | 'winget' | 'msi' | 'manual'
  installer_state: 'idle' | 'running' | 'launched' | 'installed' | 'error'
  method?: string
  msi_name?: string
  msi_version?: string
  message?: string
  last_error?: string
  updated_at?: number
}

export interface WinFspInstallResponseDTO {
  ok: boolean
  status: WinFspWizardStatusDTO
}

export interface DiagnosticsSummaryDTO {
  generated_at: string
  schema_version: string
  summary_text: string
  included_files: string[]
  log_count: number
  alert_count: number
  redaction_policy: string
}

export interface UpdateSettingsDTO {
  current_version: string
  git_commit: string
  release_api_url: string
  effective_url: string
  use_proxy: boolean
  last_checked_at?: number
  last_status?: string
  last_latest_version?: string
  last_release_url?: string
  last_message?: string
  self_update_supported?: boolean
  staged_update?: StagedUpdateDTO | null
  update_task?: SelfUpdateStateDTO | null
}

export interface UpdateCheckResultDTO {
  status: 'up_to_date' | 'update_available' | 'unreachable_private' | 'error'
  current_version: string
  latest_version?: string
  has_update: boolean
  release_url?: string
  release_notes?: string
  published_at?: string
  checked_at: number
  effective_url: string
  message: string
  can_self_update?: boolean
  asset_name?: string
  asset_url?: string
  asset_size?: number
  asset_sha256?: string
  checksums_url?: string
}

export type SearchScope = 'dir' | 'drive' | 'all'
export type SearchSource = 'native' | 'index' | 'cache'

export interface SearchHitDTO {
  drive_id: string
  drive_name: string
  name: string
  path: string
  size: number
  mod_time: number
  is_dir: boolean
  category: BrowserMediaCategory
  source: SearchSource
}

export interface SearchSourceStatusDTO {
  drive_id: string
  drive_name: string
  source: SearchSource
  degraded: boolean
  skipped: boolean
  reason?: string
}

export interface SearchResponseDTO {
  query: string
  scope: SearchScope
  hits: SearchHitDTO[]
  sources: SearchSourceStatusDTO[]
}

export interface SearchReindexResponse {
  ok: boolean
  path: string
  indexed_count: number
  skipped_vaults: number
  purged_rows: number
}

export interface QuickAccessUpsertRequest {
  drive_id: string
  path: string
  name: string
  is_dir: boolean
  category?: BrowserMediaCategory | string
  size?: number
  in_crypt_scope?: boolean
}

export interface QuickAccessItemDTO extends QuickAccessUpsertRequest {
  timestamp: number
  drive_name: string
  drive_title: string
  drive_letter?: string
  mounted: boolean
  is_temp_share?: boolean
}

export interface QuickAccessResponse {
  favorites: QuickAccessItemDTO[]
  recents: QuickAccessItemDTO[]
}

export type DedupeMatchMode = 'smart' | 'hash_only' | 'name_size'

export interface DedupeScanRequest {
  drive_ids?: string[]
  min_size_bytes?: number
  include_empty?: boolean
  match_mode?: DedupeMatchMode
  include_encrypted?: boolean
  max_depth?: number
  max_files?: number
}

export interface DedupeDriveStatusDTO {
  drive_id: string
  drive_name: string
  drive_title: string
  status: 'pending' | 'scanning' | 'done' | 'skipped' | 'error' | string
  scanned_dirs: number
  scanned_files: number
  scanned_bytes: number
  reason?: string
}

export interface DedupeFileDTO {
  drive_id: string
  drive_name: string
  drive_title: string
  drive_letter?: string
  mounted: boolean
  path: string
  name: string
  size: number
  mod_time: number
  category: string
  hash?: string
  in_crypt_scope: boolean
  can_delete: boolean
  delete_disabled_reason?: string
}

export interface DedupeGroupDTO {
  id: string
  match_type: 'hash' | 'name_size' | string
  confidence: 'exact' | 'likely' | string
  signature: string
  name: string
  category: string
  size: number
  reclaimable_bytes: number
  cross_drive: boolean
  deletable_count: number
  files: DedupeFileDTO[]
}

export interface DedupeScanDTO {
  id: string
  status: 'idle' | 'running' | 'completed' | 'cancelled' | 'failed' | string
  match_mode: DedupeMatchMode | string
  min_size_bytes: number
  include_encrypted: boolean
  started_at: number
  finished_at: number
  total_drives: number
  scanned_drives: number
  scanned_dirs: number
  scanned_files: number
  scanned_bytes: number
  current_drive: string
  current_path: string
  truncated: boolean
  group_count: number
  exact_group_count: number
  likely_group_count: number
  duplicate_file_count: number
  reclaimable_bytes: number
  error?: string
  drive_statuses: DedupeDriveStatusDTO[]
  groups: DedupeGroupDTO[]
}

export interface DedupeCleanTarget {
  drive_id: string
  path: string
}

export interface DedupeCleanRequest {
  scan_id?: string
  items: DedupeCleanTarget[]
  confirm_count: number
  confirm_text: string
  allow_delete_all_in_group?: boolean
}

export interface DedupeCleanItemResult {
  drive_id: string
  drive_name: string
  path: string
  size: number
  ok: boolean
  error?: string
  code?: string
}

export interface DedupeCleanResponse {
  ok: boolean
  batch_id: string
  deleted_count: number
  failed_count: number
  freed_bytes: number
  deleted: DedupeCleanItemResult[]
  failed: DedupeCleanItemResult[]
  scan?: DedupeScanDTO
}

export interface OpLogItem {
  id: number
  batch_id: string
  op_type: 'copy' | 'move' | 'delete' | 'rename' | 'mkdir' | 'backup' | string
  src_path: string
  dst_path: string
  status: 'ok' | 'failed' | 'skipped' | string
  err_msg: string
  ts: number
}

export interface OpLogListDTO {
  items: OpLogItem[]
  total: number
}

export interface OpLogRetryResponse {
  ok: boolean
  error?: string
  item?: OpLogItem
}

export interface MigrationImportSummaryDTO {
  conflict_policy: 'skip' | 'overwrite'
  accounts_restored: number
  accounts_skipped: number
  mounts_restored: number
  backups_restored: number
  prefs_restored: number
  vault_domains_sealed: string[]
}

export type SearchSortBy = 'mtime' | 'size' | 'name'

export interface SearchFilesParams {
  q?: string
  scope?: SearchScope
  drive_id?: string
  path?: string
  category?: string
  min_size?: number
  max_size?: number
  modified_after?: number
  modified_before?: number
  sort_by?: SearchSortBy
  limit?: number
}

export interface SearchAutoIndexConfigDTO {
  enabled: boolean
  interval_minutes: number
  max_depth: number
  max_entries_per_drive: number
}

export interface SearchIndexDriveStatusDTO {
  drive_id: string
  drive_name: string
  indexed_count: number
  last_indexed_at: number
  encrypted_skip: boolean
  status: string
}

export interface SearchIndexStatusDTO {
  config: SearchAutoIndexConfigDTO
  total_indexed: number
  running: boolean
  last_run_at: number
  last_error?: string
  drives: SearchIndexDriveStatusDTO[]
}

export interface CryptMigrateRequest {
  source_drive_id: string
  source_paths: string[]
  target_drive_id?: string
  target_dir?: string
  direction: 'encrypt_in' | 'decrypt_out'
  delete_source?: boolean
  on_conflict?: 'rename' | 'skip' | 'overwrite'
}

export interface CryptMigrateResponse {
  ok: boolean
  direction: 'encrypt_in' | 'decrypt_out'
  batch_id: string
  mode: string
  conflict_policy: string
  source_drive_id: string
  target_drive_id: string
  target_dir: string
  enqueued_count: number
  created_dirs: number
  skipped_count: number
}

export type MediaBufferProfile = 'low_mem' | 'balanced' | 'cinema'

export type MCPMode = 'read_only' | 'read_write' | 'full'

export interface MCPClientSnippetsDTO {
  streamable_http: string
  claude_desktop: string
  cursor: string
  stdio_command: string
}

export interface MCPSettingsDTO {
  enabled: boolean
  running: boolean
  listen_addr: string
  actual_addr: string
  endpoint_url: string
  allow_lan: boolean
  mode: MCPMode
  restrict_drives: boolean
  allowed_drive_ids: string[]
  allowed_local_dirs: string[]
  auth_configured: boolean
  auth_key_masked: string
  auth_key?: string
  auth_from_env: boolean
  tool_count: number
  resource_count: number
  vault_locked: boolean
  request_count: number
  last_call_at: number
  last_tool?: string
  active_sessions: number
  last_error?: string
  updated_at: number
  client_snippets: MCPClientSnippetsDTO
}

export interface MCPSettingsUpdatePayload {
  enabled?: boolean
  listen_addr?: string
  allow_lan?: boolean
  mode?: MCPMode
  restrict_drives?: boolean
  allowed_drive_ids?: string[]
  allowed_local_dirs?: string[]
}

export interface SyncMountQRFrameDTO {
  index: number
  total: number
  raw_text: string
  qr_data_url: string
}

export interface SyncMountLANInterfaceDTO {
  ip: string
  name: string
  kind: 'lan' | 'cgnat' | 'virtual'
  label: string
  preferred: boolean
}

export interface SyncMountExtrasSelectionDTO {
  global_proxy: boolean
  oauth_apps: boolean
  union_pools: boolean
  favorites: boolean
  media_prefs: boolean
}

export interface SyncMountExtrasAvailabilityDTO {
  has_global_proxy: boolean
  global_proxy_active: boolean
  global_proxy_label?: string
  oauth_app_drivers: string[]
  union_pool_count: number
  favorite_count: number
  has_media_prefs: boolean
}

export interface SyncMountExtrasPreviewDTO {
  has_global_proxy?: boolean
  global_proxy_label?: string
  oauth_app_drivers?: string[]
  union_pool_count?: number
  favorite_count?: number
  has_media_prefs?: boolean
}

export interface SyncMountLANIPsResponseDTO {
  interfaces: SyncMountLANInterfaceDTO[]
  recommended_ips: string[]
  has_physical_lan: boolean
  firewall_hint: string
  extras_summary: SyncMountExtrasAvailabilityDTO
}

export interface SyncMountSessionCreateDTO {
  session_id: string
  mode: 'offline' | 'lan'
  status: string
  pin?: string
  expires_at: number
  drive_count: number
  frame_count: number
  source_blocks?: number
  redundant_frames?: number
  frames: SyncMountQRFrameDTO[]
  qr_uri?: string
  qr_data_url?: string
  endpoints?: string[]
  size_bytes: number
  fallback_from?: string
  fallback_reason?: string
  extras_included?: string[]
}

export interface SyncMountSessionSnapshotDTO {
  session_id: string
  mode: 'offline' | 'lan' | 'push'
  status: 'pending' | 'claimed' | 'receiving' | 'consumed' | 'expired' | 'revoked'
  drive_count: number
  endpoints?: string[]
  expires_at: number
  synced_count: number
  client_info?: string
  fail_count: number
}

export interface SyncMountDrivePreviewDTO {
  account_id: string
  driver: string
  label: string
  volume_name: string
  vfs_path: string
  profile: string
  read_only: boolean
  auto_mount: boolean
  has_crypt: boolean
  conflict: 'none' | 'account_exists' | 'path_exists'
  existing_label?: string
}

export interface SyncMountPreviewResponseDTO {
  needs_pin?: boolean
  staging_id?: string
  ticket_id: string
  mode: 'offline' | 'lan'
  source_device?: string
  expires_at: number
  drive_count: number
  drives: SyncMountDrivePreviewDTO[]
  extras?: SyncMountExtrasPreviewDTO
}

export interface SyncMountApplyDriveResultDTO {
  account_id: string
  label: string
  vfs_path: string
  status: 'synced_mounted' | 'synced_pending' | 'skipped' | 'failed'
  mount_error?: string
  message?: string
}

export interface SyncMountApplyResponseDTO {
  ok: boolean
  synced_count: number
  mounted_count: number
  skipped_count: number
  failed_mount_count: number
  results: SyncMountApplyDriveResultDTO[]
  extras_applied?: string[]
}

export interface SyncMountPushProbeResponseDTO {
  ok: boolean
  mode: 'qr_pin' | 'pin'
  sid: string
  endpoint: string
  target_device: string
  allow_crypt: boolean
  expires_at: number
}

export interface SyncMountPushResponseDTO {
  ok: boolean
  target_device?: string
  synced_count: number
  mounted_count: number
  skipped_count: number
  failed_mount_count: number
  results: SyncMountApplyDriveResultDTO[]
}

export interface AdaptiveMountSnapshot {
  mount_prefix: string
  current_concurrency: number
  ceiling_concurrency: number
  throttle_events: number
  state: 'optimal' | 'backing_off' | 'recovering'
  cooldown_sec: number
  last_event?: string
}

export interface ReadCacheStatsDTO {
  chunk_size: number
  max_bytes: number
  used_bytes: number
  prefetch_ahead: number
  hits: number
  misses: number
  evictions: number
  prefetches: number
  hit_rate: number
}

export interface HLSCacheStatsDTO {
  max_bytes: number
  used_bytes: number
  hits: number
  misses: number
  prefetches: number
  hit_rate: number
}

export interface PerfTuningDTO {
  adaptive_enabled: boolean
  media_yield_enabled: boolean
  media_yield_bps: number
  read_cache_max_mb: number
  read_cache_prefetch_ahead: number
  media_buffer_profile: MediaBufferProfile
  media_stream_active: boolean
  read_cache_stats: ReadCacheStatsDTO
  hls_cache_stats: HLSCacheStatsDTO
  adaptive_mounts: AdaptiveMountSnapshot[]
}

export interface PerfTuningUpdatePayload {
  preset?: MediaBufferProfile
  adaptive_enabled?: boolean
  media_yield_enabled?: boolean
  media_yield_bps?: number
  read_cache_max_mb?: number
  read_cache_prefetch_ahead?: number
  media_buffer_profile?: MediaBufferProfile
}

export function formatByteSize(bytes?: number): string {
  if (!bytes || bytes <= 0) return '0 B'
  const units = ['B', 'KiB', 'MiB', 'GiB', 'TiB']
  let idx = 0
  let val = bytes
  while (val >= 1024 && idx < units.length - 1) {
    val /= 1024
    idx++
  }
  return `${val.toFixed(idx === 0 ? 0 : 1)} ${units[idx]}`
}

export function formatTimestampSec(unixSec?: number): string {
  if (!unixSec || unixSec <= 0) return '--'
  const d = new Date(unixSec * 1000)
  const pad = (n: number) => String(n).padStart(2, '0')
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}`
}

export function encodeVFSURLPath(vfsPath: string): string {
  const clean = vfsPath.startsWith('/') ? vfsPath : `/${vfsPath}`
  return clean
    .split('/')
    .map((seg) => encodeURIComponent(seg))
    .join('/')
}
