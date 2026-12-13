<script setup lang="ts">
import { computed, onMounted, onUnmounted, reactive, ref, watch } from 'vue'
import {
  Copy,
  File as FileIcon,
  Folder,
  Lock,
  Maximize2,
  Menu,
  Pause,
  Play,
  RefreshCw,
  Send,
  ShieldAlert,
  SlidersHorizontal,
  Trash2,
  Unlock
} from 'lucide-vue-next'
import {
  api,
  APIError,
  APP_RELEASE_VERSION,
  formatByteSize,
  formatTimestampSec,
  type AccountItem,
  type DesktopHostState,
  type DriveEntityDTO,
  type DriveEntryStatDTO,
  type DriveFileEntryDTO,
  type DrivePermissionsDTO,
  type MountIssueHintDTO,
  type MountItem,
  type PreflightResponse,
  type ProbeAccountSnapshot,
  type ProbesSummaryResponse,
  type ProfileSpecItem,
  type TempShareMountItem,
  type VaultStatusResponse,
  type XferEngineSummary,
  type XferTaskItem
} from './api/client'
import AddDriveSheet from './components/AddDriveSheet.vue'
import DriveSettingsSheet from './components/DriveSettingsSheet.vue'
import RpBanner from './components/RpBanner.vue'
import RpDropZone, {
  containsSupportedShareLink,
  type ShareTriggerPayload
} from './components/RpDropZone.vue'
import RpInspector from './components/RpInspector.vue'
import RpSheet from './components/RpSheet.vue'
import RpSidebar, { type NavKey } from './components/RpSidebar.vue'
import RpStatusPill, { type PillToastItem } from './components/RpStatusPill.vue'
import RpTabBar from './components/RpTabBar.vue'
import type { InternalDragPayload } from './components/RpVirtualFileList.vue'
import DriveWorkspaceView from './views/DriveWorkspaceView.vue'
import SettingsView, { type ThemeMode } from './views/SettingsView.vue'
import ShareView from './views/ShareView.vue'
import TransfersBackupView from './views/TransfersBackupView.vue'

export interface IncomingShareIntent extends ShareTriggerPayload {
  seq: number
}

type InspectorSelection =
  | { kind: 'task'; id: string }
  | { kind: 'file'; driveId: string; entry: DriveFileEntryDTO; forceOpen?: boolean }
  | null

const activeNav = ref<NavKey>('drives')
const loading = ref(false)
const theme = ref<ThemeMode>((localStorage.getItem('rockpan_theme') as ThemeMode) || 'system')

const drives = ref<DriveEntityDTO[]>([])
const selectedDriveId = ref<string>(localStorage.getItem('rockpan_selected_drive') || '')
const mountIssueHint = ref<MountIssueHintDTO | null>(null)

const preflight = ref<PreflightResponse | null>(null)
const accounts = ref<AccountItem[]>([])
const mounts = ref<MountItem[]>([])
const tempMounts = ref<TempShareMountItem[]>([])
const profiles = ref<ProfileSpecItem[]>([])
const freeLetters = ref<string[]>([])

const liveTasks = ref<XferTaskItem[]>([])
const xferSummary = ref<XferEngineSummary | null>(null)
const activeTransfersCount = ref(0)
const xferRefreshTick = ref(0)
let lastTelemetryAt = 0
let telemetryTimer: number | null = null

// 主密码双因子锁定状态 (D-017)
const vaultStatus = ref<VaultStatusResponse | null>(null)
const vaultLocked = computed(() => Boolean(vaultStatus.value?.locked))
const unlockPassInput = ref('')
const unlockBusy = ref(false)
const unlockErrMsg = ref('')

const probeSummary = ref<ProbesSummaryResponse | null>(null)
const probeRunning = ref(false)
const probeAlerts = computed<ProbeAccountSnapshot[]>(() => probeSummary.value?.alerts ?? [])
let probePollTimer: number | null = null
let autoMountPollTimer: number | null = null
let autoMountPollTicks = 0

const incomingShare = ref<IncomingShareIntent | null>(null)
let incomingShareSeq = 0

// 添加网盘 / 单盘设置 Sheet 状态
const addDriveOpen = ref(false)
const addDriveInitialDriver = ref('')
const driveSettingsOpen = ref(false)
const settingsDriveId = ref('')
const developerMode = ref(false)

// 仅 error 级别保留持久横幅，其余瞬态反馈走顶栏状态胶囊并在 3 秒后自动回缩
const banner = reactive<{
  tone: 'info' | 'success' | 'warn' | 'error'
  message: string
}>({
  tone: 'error',
  message: ''
})

const pillToast = ref<PillToastItem | null>(null)
let toastSeq = 0

// 三端响应式视口与指针判定：彻底解除 isAndroidHost 对 TabBar 的死锁
const viewportWidth = ref(typeof window !== 'undefined' ? window.innerWidth : 1280)
const isCoarsePointer = ref(
  typeof window !== 'undefined' ? window.matchMedia('(pointer: coarse)').matches : false
)
const sidebarCollapsed = ref(localStorage.getItem('rockpan_sidebar_collapsed') === '1')
const drawerOpen = ref(false)
const mainScrolled = ref(false)
const mainEl = ref<HTMLElement | null>(null)

const desktopBridgeReady = ref(false)
const miniMode = ref(
  typeof window !== 'undefined'
    ? new URLSearchParams(window.location.search).get('mini') === '1'
    : false
)
const minimizeToTray = ref(false)

const inspectorSelection = ref<InspectorSelection>(null)
const inspectorBusy = ref(false)
const inspectorDeleteConfirmTask = ref<XferTaskItem | null>(null)
const inspectedFileStat = ref<DriveEntryStatDTO | null>(null)
const inspectedFileStatLoading = ref(false)
const inspectedFileDeepBusy = ref(false)
const inspectedFileStatError = ref('')
let fileStatSeq = 0

const internalDragState = ref<InternalDragPayload | null>(null)
const driveWorkspaceRef = ref<InstanceType<typeof DriveWorkspaceView> | null>(null)

function applyTheme(mode: ThemeMode) {
  const root = document.documentElement
  if (mode === 'system') {
    root.removeAttribute('data-theme')
  } else {
    root.setAttribute('data-theme', mode)
  }
  localStorage.setItem('rockpan_theme', mode)
}

watch(theme, (val) => applyTheme(val), { immediate: true })

watch(sidebarCollapsed, (c) => {
  localStorage.setItem('rockpan_sidebar_collapsed', c ? '1' : '0')
})

watch(selectedDriveId, (id) => {
  if (id) localStorage.setItem('rockpan_selected_drive', id)
})

function showBanner(tone: 'info' | 'success' | 'warn' | 'error', msg: string) {
  if (!msg) return
  if (tone === 'error') {
    banner.tone = 'error'
    banner.message = msg
    return
  }
  toastSeq += 1
  pillToast.value = {
    tone,
    message: msg,
    seq: toastSeq
  }
}

const layoutMode = computed<'desktop' | 'tablet' | 'phone'>(() => {
  const w = viewportWidth.value
  if (w < 768) return 'phone'
  if (w < 960 || (w < 1180 && isCoarsePointer.value)) return 'tablet'
  return 'desktop'
})

const vaultProtected = computed(() => Boolean(vaultStatus.value?.has_master_password))
const rawAppVersion = computed(
  () => preflight.value?.app_version || vaultStatus.value?.app_version || ''
)
const displayVersion = computed(() => {
  const trimmed = rawAppVersion.value.trim()
  if (trimmed && trimmed !== 'dev') return trimmed
  return APP_RELEASE_VERSION
})
const displayCommit = computed(() => {
  const c = (preflight.value?.git_commit || vaultStatus.value?.git_commit || '').trim()
  return c && c !== 'unknown' ? c : ''
})

watch(
  displayVersion,
  (ver) => {
    if (typeof document !== 'undefined') {
      document.title = `RockPan ${ver} — 统一网盘挂载客户端`
    }
  },
  { immediate: true }
)

const isWideDesktop = computed(() => viewportWidth.value >= 1180 && layoutMode.value === 'desktop')
const isDriveWorkspace = computed(() => activeNav.value === 'drives' && drives.value.length > 0)
const showTabletToolbar = computed(() => layoutMode.value === 'tablet' && !isDriveWorkspace.value)

watch(layoutMode, (nextMode) => {
  if (nextMode !== 'tablet') {
    drawerOpen.value = false
  }
})

const activeDriveEntity = computed<DriveEntityDTO | null>(() => {
  if (drives.value.length === 0) return null
  return drives.value.find((d) => d.id === selectedDriveId.value) ?? drives.value[0]
})

const settingsTargetDrive = computed<DriveEntityDTO | null>(
  () => drives.value.find((d) => d.id === settingsDriveId.value) ?? null
)

const currentLargeTitle = computed(() => {
  switch (activeNav.value) {
    case 'drives':
      return activeDriveEntity.value
        ? activeDriveEntity.value.name || activeDriveEntity.value.driver_title
        : '我的网盘'
    case 'transfers':
      return '传输与备份'
    case 'share':
      return '分享解析'
    default:
      return '系统设置与安全'
  }
})

const inspectedTask = computed(() => {
  const sel = inspectorSelection.value
  if (sel?.kind !== 'task') return null
  return liveTasks.value.find((t) => t.id === sel.id) ?? null
})

const inspectedTaskDriveName = computed(() => {
  const t = inspectedTask.value
  if (!t) return ''
  const drv = drives.value.find((d) => !d.is_temp_share && d.id === t.account_id)
  if (drv) return drv.name || drv.driver_title || '我的网盘'
  const acc = accounts.value.find((a) => a.id === t.account_id)
  return acc?.label || acc?.driver || '我的网盘'
})

const inspectedFile = computed(() => {
  if (inspectorSelection.value?.kind !== 'file') return null
  return inspectorSelection.value
})

const inspectedFileDrive = computed(() => {
  const f = inspectedFile.value
  if (!f) return null
  return drives.value.find((d) => d.id === f.driveId) ?? null
})

const inspectorOpen = computed(() => Boolean(inspectedTask.value || inspectedFile.value))

const inspectedFilePermissions = computed<DrivePermissionsDTO | null>(
  () => inspectedFileStat.value?.permissions ?? inspectedFileDrive.value?.permissions ?? null
)

const inspectorBadge = computed(() => {
  if (inspectedFile.value) {
    if (inspectedFile.value.entry.in_crypt_scope || inspectedFileStat.value?.in_crypt_scope) {
      return '加密区'
    }
    if (inspectedFileDrive.value?.read_only || inspectedFilePermissions.value?.read_only_reason) {
      return '只读'
    }
  }
  return ''
})

const inspectedPermissionItems = computed(() => {
  const p = inspectedFilePermissions.value
  if (!p) return []
  return [
    { key: 'mkdir', label: '新建文件夹', allowed: p.can_mkdir, note: '' },
    { key: 'create_file', label: '新建空白文件', allowed: p.can_create_file, note: '' },
    { key: 'upload', label: '上传写入', allowed: p.can_upload, note: '' },
    { key: 'rename', label: '重命名', allowed: p.can_rename, note: '' },
    { key: 'move', label: '移动', allowed: p.can_move, note: '' },
    { key: 'copy', label: '复制', allowed: p.can_copy, note: '' },
    {
      key: 'delete',
      label: '安全删除',
      allowed: p.can_delete,
      note: !p.can_delete && !p.delete_gate_enabled && !p.read_only_reason ? '需开保护开关' : ''
    }
  ]
})

const inspectorTitle = computed(() => {
  if (inspectedTask.value) {
    const raw =
      inspectedTask.value.direction === 'upload'
        ? inspectedTask.value.local_path
        : inspectedTask.value.vfs_path
    return shortLeafName(raw) || inspectedTask.value.id
  }
  if (inspectedFile.value) {
    return inspectedFileStat.value?.name || inspectedFile.value.entry.name
  }
  return ''
})

const inspectorSubtitle = computed(() => {
  if (inspectedTask.value) {
    return inspectedTask.value.direction === 'upload' ? '分片上传任务详情' : '断点下载任务详情'
  }
  if (inspectedFile.value) {
    const vol = inspectedFileDrive.value?.volume_name || inspectedFileDrive.value?.name || ''
    const kind = inspectedFile.value.entry.is_dir ? '云端文件夹' : '云端文件属性'
    return vol ? `${vol} · ${kind}` : kind
  }
  return ''
})

function shortLeafName(p: string): string {
  const norm = p.replace(/\\/g, '/').replace(/\/+$/, '')
  const idx = norm.lastIndexOf('/')
  return idx >= 0 ? norm.slice(idx + 1) : norm
}

function formatRate(bps?: number): string {
  if (!bps || bps <= 0) return '0 B/s'
  const units = ['B/s', 'KB/s', 'MB/s', 'GB/s']
  let idx = 0
  let val = bps
  while (val >= 1024 && idx < units.length - 1) {
    val /= 1024
    idx++
  }
  return `${val.toFixed(idx <= 1 ? 0 : 1)} ${units[idx]}`
}

function formatETA(sec?: number): string {
  if (!sec || sec <= 0) return '--'
  if (sec < 60) return `${sec} 秒`
  const min = Math.floor(sec / 60)
  const rem = sec % 60
  if (min < 60) return `${min} 分 ${rem} 秒`
  const hrs = Math.floor(min / 60)
  return `${hrs} 小时 ${min % 60} 分`
}

function taskStatusLabel(status: XferTaskItem['status']): string {
  switch (status) {
    case 'running':
      return '传输中'
    case 'queued':
      return '排队中'
    case 'paused':
      return '已暂停（保留 .part）'
    case 'done':
      return '已完成'
    case 'failed':
      return '失败'
  }
}

function taskPercent(t: XferTaskItem): number {
  if (t.status === 'done') return 100
  if (t.total_bytes <= 0) return 0
  return Math.min(100, Math.round((t.done_bytes / t.total_bytes) * 100))
}

let coarseMql: MediaQueryList | null = null

function handleViewportUpdate() {
  viewportWidth.value = window.innerWidth
  if (coarseMql) {
    isCoarsePointer.value = coarseMql.matches
  }
}

function handleMainScroll(ev: Event) {
  const target = ev.target as HTMLElement | null
  mainScrolled.value = (target?.scrollTop ?? 0) > 44
}

function selectNav(k: NavKey) {
  activeNav.value = k
  inspectorSelection.value = null
  if (mainEl.value) {
    mainEl.value.scrollTop = 0
  }
  mainScrolled.value = false
}

function handleSelectDrive(driveId: string) {
  selectedDriveId.value = driveId
  inspectorSelection.value = null
  activeNav.value = 'drives'
}

function openAddDrive(driver = '') {
  addDriveInitialDriver.value = driver
  addDriveOpen.value = true
}

function openDriveSettings(driveId: string) {
  settingsDriveId.value = driveId
  driveSettingsOpen.value = true
}

async function handleDriveAdded(payload: {
  accountId: string
  driver: string
  mountedLetter?: string
}) {
  await loadAll()
  if (payload.accountId) {
    selectedDriveId.value = payload.accountId
  }
  selectNav('drives')
}

async function handleOpenTempDrive(tempDriveId: string) {
  await loadAll()
  if (tempDriveId) {
    selectedDriveId.value = tempDriveId
  }
  selectNav('drives')
}

function handleSelectFile(payload: { drive: DriveEntityDTO; entry: DriveFileEntryDTO } | null) {
  if (!payload) {
    if (inspectorSelection.value?.kind === 'file') {
      inspectorSelection.value = null
    }
    return
  }
  if (isWideDesktop.value || inspectorOpen.value) {
    inspectorSelection.value = {
      kind: 'file',
      driveId: payload.drive.id,
      entry: payload.entry
    }
  }
}

function handleOpenProperties(payload: { drive: DriveEntityDTO; entry: DriveFileEntryDTO }) {
  inspectorSelection.value = {
    kind: 'file',
    driveId: payload.drive.id,
    entry: payload.entry,
    forceOpen: true
  }
}

async function loadInspectedFileStat(deep: boolean) {
  const f = inspectedFile.value
  if (!f) {
    inspectedFileStat.value = null
    inspectedFileStatError.value = ''
    inspectedFileStatLoading.value = false
    inspectedFileDeepBusy.value = false
    return
  }
  const seq = ++fileStatSeq
  if (deep) {
    inspectedFileDeepBusy.value = true
  } else {
    inspectedFileStatLoading.value = true
    inspectedFileStat.value = null
  }
  inspectedFileStatError.value = ''
  try {
    const res = await api.statDriveEntry(f.driveId, f.entry.path, deep)
    if (seq !== fileStatSeq) return
    if (res && typeof res.path === 'string') {
      inspectedFileStat.value = res
    }
  } catch (err) {
    if (seq !== fileStatSeq) return
    if (!syncLockedOn423(err)) {
      inspectedFileStatError.value = err instanceof Error ? err.message : '获取详细信息失败'
    }
  } finally {
    if (seq === fileStatSeq) {
      inspectedFileStatLoading.value = false
      inspectedFileDeepBusy.value = false
    }
  }
}

watch(
  () => (inspectedFile.value ? `${inspectedFile.value.driveId}::${inspectedFile.value.entry.path}` : ''),
  (key) => {
    fileStatSeq += 1
    if (!key) {
      inspectedFileStat.value = null
      inspectedFileStatError.value = ''
      inspectedFileStatLoading.value = false
      inspectedFileDeepBusy.value = false
      return
    }
    void loadInspectedFileStat(false)
  }
)

async function copyInspectedFilePath(path: string) {
  try {
    await navigator.clipboard.writeText(path)
    showBanner('success', '已复制云盘路径到剪贴板')
  } catch {
    showBanner('info', `云盘路径：${path}`)
  }
}

function handleSidebarDropOnDrive(payload: {
  targetDrive: DriveEntityDTO
  sourceDriveId: string
  paths: string[]
  copy: boolean
}) {
  void driveWorkspaceRef.value?.handleExternalDropToDrive(payload)
}

function handleSelectTask(task: XferTaskItem) {
  if (inspectorSelection.value?.kind === 'task' && inspectorSelection.value.id === task.id) {
    inspectorSelection.value = null
    return
  }
  inspectorSelection.value = { kind: 'task', id: task.id }
}

function handleTaskDeleted(taskId: string) {
  if (inspectorSelection.value?.kind === 'task' && inspectorSelection.value.id === taskId) {
    inspectorSelection.value = null
  }
}

function handleTelemetryUpdate(payload: {
  tasks: XferTaskItem[]
  summary: XferEngineSummary | null
}) {
  liveTasks.value = payload.tasks
  xferSummary.value = payload.summary
  activeTransfersCount.value = payload.tasks.filter(
    (t) => t.status === 'running' || t.status === 'queued'
  ).length
  lastTelemetryAt = Date.now()
}

async function refreshTelemetry(force = false) {
  if (vaultLocked.value) return
  if (!force && Date.now() - lastTelemetryAt < 1400) return
  try {
    const res = await api.listXferTasks()
    handleTelemetryUpdate({
      tasks: res.tasks,
      summary: res.summary ?? null
    })
  } catch (err) {
    syncLockedOn423(err)
  }
}

async function handleInspectorTogglePause(task: XferTaskItem) {
  inspectorBusy.value = true
  try {
    if (task.status === 'running' || task.status === 'queued') {
      await api.pauseXferTask(task.id)
      showBanner('info', '已暂停任务（保留断点）')
    } else {
      await api.resumeXferTask(task.id)
      showBanner('success', '已恢复断点续传')
    }
    await refreshTelemetry(true)
    xferRefreshTick.value += 1
  } catch (err) {
    showBanner('error', err instanceof Error ? err.message : '切换任务状态失败')
  } finally {
    inspectorBusy.value = false
  }
}

async function handleInspectorPlayTask(task: XferTaskItem) {
  inspectorBusy.value = true
  try {
    const res = await api.openExternalPlayer({ xfer_task_id: task.id })
    if (!res.launched && res.stream_url) {
      try {
        await navigator.clipboard.writeText(res.stream_url)
        showBanner('info', `${res.message}（已复制 6 小时签名流地址到剪贴板）`)
      } catch {
        showBanner('info', `${res.message}：${res.stream_url}`)
      }
    } else {
      showBanner('success', res.message)
    }
  } catch (err) {
    showBanner('error', err instanceof Error ? err.message : '唤起外部播放器失败')
  } finally {
    inspectorBusy.value = false
  }
}

async function handleInspectorPushRPC(task: XferTaskItem) {
  if (!task.vfs_path) return
  inspectorBusy.value = true
  try {
    const res = await api.pushExternalRPC({ vfs_path: task.vfs_path })
    showBanner('success', `已通过本机签名流推送至 ${res.endpoint}`)
  } catch (err) {
    showBanner('error', err instanceof Error ? err.message : '推送 Aria2 / Motrix RPC 失败')
  } finally {
    inspectorBusy.value = false
  }
}

function handleInspectorRequestDelete(task: XferTaskItem) {
  if (task.status === 'done') {
    void executeInspectorDelete(task, false)
    return
  }
  inspectorDeleteConfirmTask.value = task
}

async function executeInspectorDelete(task: XferTaskItem, deleteTemp: boolean) {
  inspectorBusy.value = true
  try {
    await api.deleteXferTask(task.id, deleteTemp)
    inspectorDeleteConfirmTask.value = null
    if (inspectorSelection.value?.kind === 'task' && inspectorSelection.value.id === task.id) {
      inspectorSelection.value = null
    }
    showBanner(
      'info',
      deleteTemp ? '已删除任务并清理本地 .part 临时文件' : '已移除任务记录（保留本地 .part 断点）'
    )
    await refreshTelemetry(true)
    xferRefreshTick.value += 1
  } catch (err) {
    showBanner('error', err instanceof Error ? err.message : '删除任务失败')
  } finally {
    inspectorBusy.value = false
  }
}

function applyDesktopHostState(st: DesktopHostState) {
  desktopBridgeReady.value = true
  miniMode.value = Boolean(st.mini_mode)
  minimizeToTray.value = Boolean(st.minimize_to_tray)
}

function handleDesktopStateEvent(ev: Event) {
  const custom = ev as CustomEvent<DesktopHostState>
  if (custom.detail) {
    applyDesktopHostState(custom.detail)
  }
}

async function toggleMiniMode(enable: boolean) {
  if (!window.RockPanDesktop) {
    miniMode.value = enable
    return
  }
  try {
    const st = await window.RockPanDesktop.setMiniMode(enable)
    applyDesktopHostState(st)
  } catch (err) {
    showBanner('error', err instanceof Error ? err.message : '切换迷你网速窗失败')
  }
}

async function toggleMinimizeToTray() {
  if (!window.RockPanDesktop) return
  try {
    const st = await window.RockPanDesktop.setMinimizeToTray(!minimizeToTray.value)
    applyDesktopHostState(st)
    showBanner(
      'info',
      st.minimize_to_tray ? '已开启：点关闭按钮将最小化到系统托盘' : '已恢复：点关闭按钮直接退出'
    )
  } catch (err) {
    showBanner('error', err instanceof Error ? err.message : '保存托盘设置失败')
  }
}

function triggerIncomingShare(payload: ShareTriggerPayload) {
  incomingShareSeq += 1
  incomingShare.value = {
    seq: incomingShareSeq,
    ...payload
  }
  if (miniMode.value) {
    void toggleMiniMode(false)
  }
  selectNav('share')
}

function handleConsumeIncomingShare(seq: number) {
  if (incomingShare.value && incomingShare.value.seq === seq) {
    incomingShare.value = null
  }
}

function handleDropUploaded() {
  void refreshTelemetry(true)
  xferRefreshTick.value += 1
  if (!miniMode.value) {
    selectNav('transfers')
  }
}

function isEditableTarget(target: EventTarget | null): boolean {
  const el = (target instanceof HTMLElement ? target : document.activeElement) as HTMLElement | null
  if (!el) return false
  const tag = el.tagName
  if (tag === 'INPUT' || tag === 'TEXTAREA' || tag === 'SELECT') {
    return true
  }
  return Boolean(el.isContentEditable)
}

async function handleGlobalPaste(ev: ClipboardEvent) {
  if (vaultLocked.value) return
  const cb = ev.clipboardData
  if (!cb) return

  const inEditable = isEditableTarget(ev.target)
  const plainText = cb.getData('text/plain') || ''

  if (inEditable && plainText.trim().length > 0) {
    return
  }

  let imageFile: File | null = null
  const items = Array.from(cb.items || [])
  for (const item of items) {
    if (item.kind === 'file' && /^image\/(png|jpe?g|gif)$/i.test(item.type)) {
      const f = item.getAsFile()
      if (f && f.size > 0) {
        imageFile = f
        break
      }
    }
  }

  if (imageFile) {
    ev.preventDefault()
    showBanner('info', '正在本机内存识别剪贴板二维码图片…')
    try {
      const res = await api.decodeShareQR(imageFile)
      triggerIncomingShare({
        rawText: res.raw_text,
        passcode: res.detected.passcode || '',
        displayName: res.detected.display_name,
        source: 'paste'
      })
    } catch (err) {
      if (!inEditable && containsSupportedShareLink(plainText)) {
        triggerIncomingShare({
          rawText: plainText.trim(),
          passcode: '',
          source: 'paste'
        })
        return
      }
      showBanner(
        'warn',
        err instanceof Error ? err.message : '未在剪贴板图片中识别到受支持的网盘分享二维码'
      )
    }
    return
  }

  if (!inEditable && containsSupportedShareLink(plainText)) {
    ev.preventDefault()
    triggerIncomingShare({
      rawText: plainText.trim(),
      passcode: '',
      source: 'paste'
    })
  }
}

function stopAutoMountPoll() {
  if (autoMountPollTimer !== null) {
    window.clearTimeout(autoMountPollTimer)
    autoMountPollTimer = null
  }
  autoMountPollTicks = 0
}

function scheduleAutoMountPoll() {
  if (autoMountPollTimer !== null || vaultLocked.value) return
  if (autoMountPollTicks >= 25) {
    autoMountPollTicks = 0
    return
  }
  autoMountPollTicks += 1
  autoMountPollTimer = window.setTimeout(async () => {
    autoMountPollTimer = null
    if (vaultLocked.value) {
      autoMountPollTicks = 0
      return
    }
    try {
      const drvRes = await api.listDrives()
      drives.value = drvRes.drives ?? []
      freeLetters.value = drvRes.free_letters ?? []
      if (drvRes.profiles?.length) profiles.value = drvRes.profiles
      mountIssueHint.value = drvRes.mount_issue_hint ?? null
      if (drvRes.auto_mount_in_progress) {
        scheduleAutoMountPoll()
      } else {
        autoMountPollTicks = 0
        void api
          .listMounts()
          .then((mRes) => {
            mounts.value = mRes.mounts ?? []
          })
          .catch(() => {})
      }
    } catch (err) {
      if (!syncLockedOn423(err)) {
        autoMountPollTicks = 0
      }
    }
  }, 1200)
}

function clearUnlockedState() {
  stopAutoMountPoll()
  drives.value = []
  accounts.value = []
  mounts.value = []
  tempMounts.value = []
  liveTasks.value = []
  xferSummary.value = null
  activeTransfersCount.value = 0
  probeSummary.value = null
  inspectorSelection.value = null
}

function syncLockedOn423(err: unknown): boolean {
  if (err instanceof APIError && err.status === 423) {
    vaultStatus.value = {
      initialized: true,
      has_master_password: true,
      unlocked: false,
      locked: true,
      updated_at: Date.now()
    }
    clearUnlockedState()
    return true
  }
  return false
}

async function loadProbesSummary() {
  if (vaultLocked.value) return
  try {
    probeSummary.value = await api.getProbesSummary()
  } catch (err) {
    syncLockedOn423(err)
  }
}

async function handleRunProbesFromBanner() {
  probeRunning.value = true
  try {
    const res = await api.runProbes()
    probeSummary.value = res
    await loadAll()
    if (res.alert_count === 0) {
      showBanner('success', '全账号巡检通过，异常告警已解除')
    } else {
      showBanner('warn', `巡检完成：仍有 ${res.alert_count} 个账号存在异常`)
    }
  } catch (err) {
    if (!syncLockedOn423(err)) {
      showBanner('error', err instanceof Error ? err.message : '执行健康巡检失败')
    }
  } finally {
    probeRunning.value = false
  }
}

function handleFixAlertedDrive() {
  const first = probeAlerts.value[0]
  if (first?.account_id) {
    openDriveSettings(first.account_id)
  }
}

async function loadAll() {
  if (vaultLocked.value) return
  loading.value = true
  try {
    const [drvRes, accRes, mntRes, shareRes, pfRes, devRes] = await Promise.all([
      api.listDrives(),
      api.listAccounts(),
      api.listMounts(),
      api.getShareSettings().catch(() => ({ direct_link_opt_in: false, temp_mounts: [] })),
      api.getPreflight().catch(() => null),
      api.getDeveloperMode().catch(() => ({ enabled: false }))
    ])

    drives.value = drvRes.drives ?? []
    freeLetters.value = drvRes.free_letters ?? mntRes.free_letters ?? []
    profiles.value = drvRes.profiles?.length ? drvRes.profiles : (mntRes.profiles ?? [])
    mountIssueHint.value = drvRes.mount_issue_hint ?? null

    accounts.value = accRes.accounts ?? []
    mounts.value = mntRes.mounts ?? []
    tempMounts.value = shareRes.temp_mounts ?? []
    if (pfRes) preflight.value = pfRes
    developerMode.value = Boolean(devRes.enabled)

    if (
      drives.value.length > 0 &&
      !drives.value.some((d) => d.id === selectedDriveId.value)
    ) {
      selectedDriveId.value = drives.value[0].id
    } else if (drives.value.length === 0) {
      selectedDriveId.value = ''
    }

    void loadProbesSummary()
    if (drvRes.auto_mount_in_progress) {
      scheduleAutoMountPoll()
    } else {
      stopAutoMountPoll()
    }
  } catch (err) {
    if (!syncLockedOn423(err)) {
      showBanner('error', err instanceof Error ? err.message : '加载网盘状态失败')
    }
  } finally {
    loading.value = false
  }
}

async function bootstrapVaultState() {
  try {
    vaultStatus.value = await api.getVaultStatus()
  } catch {
    // 回落到常规加载
  }
  if (!vaultLocked.value) {
    await Promise.all([loadAll(), refreshTelemetry(true), loadProbesSummary()])
  }
}

async function handleUnlockSubmit() {
  if (unlockBusy.value) return
  unlockErrMsg.value = ''
  unlockBusy.value = true
  try {
    const st = await api.unlockVault(unlockPassInput.value)
    unlockPassInput.value = ''
    vaultStatus.value = st
    await Promise.all([loadAll(), refreshTelemetry(true), loadProbesSummary()])
    showBanner('success', '保险箱已解锁，正在后台恢复自动挂载')
  } catch (err) {
    unlockErrMsg.value = err instanceof Error ? err.message : '主密码验证失败，请重试'
  } finally {
    unlockBusy.value = false
  }
}

async function handleLockVault() {
  try {
    const st = await api.lockVault()
    vaultStatus.value = st
    unlockPassInput.value = ''
    unlockErrMsg.value = ''
    clearUnlockedState()
    if (miniMode.value) {
      await toggleMiniMode(false)
    }
  } catch (err) {
    showBanner('error', err instanceof Error ? err.message : '锁定保险箱失败')
  }
}

function handleVaultChanged(next: VaultStatusResponse) {
  vaultStatus.value = next
  if (next.locked) {
    clearUnlockedState()
  }
}

onMounted(() => {
  coarseMql = window.matchMedia('(pointer: coarse)')
  coarseMql.addEventListener?.('change', handleViewportUpdate)
  window.addEventListener('resize', handleViewportUpdate)
  window.addEventListener('paste', handleGlobalPaste)
  window.addEventListener('rockpan:desktop-state', handleDesktopStateEvent)

  if (window.RockPanDesktop) {
    void window.RockPanDesktop.getState()
      .then((st) => applyDesktopHostState(st))
      .catch(() => {})
  }
  if (new URLSearchParams(window.location.search).has('pair_uri')) {
    activeNav.value = 'settings'
  }
  void bootstrapVaultState()

  telemetryTimer = window.setInterval(() => {
    if (!vaultLocked.value) {
      void refreshTelemetry(false)
    }
  }, 1800)
  probePollTimer = window.setInterval(() => {
    if (!vaultLocked.value) {
      void loadProbesSummary()
    }
  }, 60000)
})

onUnmounted(() => {
  coarseMql?.removeEventListener?.('change', handleViewportUpdate)
  window.removeEventListener('resize', handleViewportUpdate)
  window.removeEventListener('paste', handleGlobalPaste)
  window.removeEventListener('rockpan:desktop-state', handleDesktopStateEvent)
  if (telemetryTimer !== null) {
    window.clearInterval(telemetryTimer)
    telemetryTimer = null
  }
  if (probePollTimer !== null) {
    window.clearInterval(probePollTimer)
    probePollTimer = null
  }
  stopAutoMountPoll()
})
</script>

<template>
  <!-- Vault 主密码双因子锁定遮罩 (D-017) -->
  <div v-if="vaultLocked" class="rp-lock-screen" role="main" aria-label="保险箱解锁">
    <form class="rp-lock-card" @submit.prevent="handleUnlockSubmit">
      <div class="rp-lock-card__badge" aria-hidden="true">
        <Lock :size="26" :stroke-width="1.6" />
      </div>
      <div class="rp-lock-card__ver-wrap">
        <span class="rp-version-pill rp-tabular" aria-label="当前版本">
          RockPan {{ displayVersion }}
        </span>
      </div>
      <h1 class="rp-lock-card__title">RockPan 保险箱已锁定</h1>
      <p class="rp-lock-card__desc">
        您已开启主密码双因子保护。请输入主密码解封本机加密密钥，解锁后将自动恢复已勾选的网盘挂载与后台探针。
      </p>

      <div class="rp-lock-card__field">
        <label class="rp-label" for="vault-unlock-pwd">主密码</label>
        <input
          id="vault-unlock-pwd"
          v-model="unlockPassInput"
          type="password"
          class="rp-input"
          autocomplete="current-password"
          placeholder="请输入保险箱主密码"
          :disabled="unlockBusy"
          autofocus
        />
      </div>

      <p v-if="unlockErrMsg" class="rp-lock-card__err" role="alert">
        {{ unlockErrMsg }}
      </p>

      <button
        type="submit"
        class="rp-btn rp-btn--primary rp-lock-card__submit"
        :disabled="unlockBusy || !unlockPassInput"
      >
        <Unlock :size="16" :stroke-width="1.6" />
        <span>{{ unlockBusy ? '正在验证并解封…' : '解锁保险箱' }}</span>
      </button>
    </form>
  </div>

  <!-- 桌面迷你网速悬浮窗模式 -->
  <div v-else-if="miniMode" class="rp-mini-shell">
    <header class="rp-mini-bar">
      <div class="rp-mini-bar__title">
        <span class="rp-mini-dot" :class="activeTransfersCount > 0 ? 'rp-mini-dot--active' : ''" />
        <span>RockPan</span>
        <span class="rp-version-pill rp-tabular">{{ displayVersion }}</span>
        <span v-if="activeTransfersCount > 0" class="rp-mini-badge rp-tabular">
          {{ activeTransfersCount }} 项
        </span>
      </div>
      <button
        type="button"
        class="rp-mini-restore"
        aria-label="还原主窗口"
        title="还原主窗口"
        @click="toggleMiniMode(false)"
      >
        <Maximize2 :size="15" :stroke-width="1.6" />
      </button>
    </header>

    <div class="rp-mini-speeds">
      <div class="rp-mini-metric">
        <span class="rp-mini-metric__label">下载</span>
        <span class="rp-mini-metric__val rp-tabular">{{ formatRate(xferSummary?.total_download_bps) }}</span>
      </div>
      <div class="rp-mini-metric">
        <span class="rp-mini-metric__label">上传</span>
        <span class="rp-mini-metric__val rp-tabular">{{ formatRate(xferSummary?.total_upload_bps) }}</span>
      </div>
    </div>

    <p class="rp-mini-hint">
      {{ pillToast?.message || '拖放文件极速上传 · Ctrl+V 粘贴分享二维码' }}
    </p>

    <RpDropZone
      :accounts="accounts"
      :mounts="mounts"
      @share-detected="triggerIncomingShare"
      @uploaded="handleDropUploaded"
      @notify="showBanner"
    />
  </div>

  <!-- 主界面：桌面常驻侧栏 / 平板折叠抽屉 / 手机四页底栏 -->
  <div v-else class="rp-shell" :class="`rp-shell--${layoutMode}`">
    <RpSidebar
      v-if="layoutMode !== 'phone'"
      :active="activeNav"
      :drives="drives"
      :selected-drive-id="selectedDriveId"
      :active-transfers-count="activeTransfersCount"
      :xfer-summary="xferSummary"
      :collapsed="sidebarCollapsed"
      :drawer-mode="layoutMode === 'tablet'"
      :drawer-open="drawerOpen"
      :internal-drag="internalDragState"
      :vault-protected="vaultProtected"
      :desktop-bridge-ready="desktopBridgeReady"
      :minimize-to-tray="minimizeToTray"
      :app-version="displayVersion"
      :app-commit="displayCommit"
      @select="selectNav"
      @select-drive="handleSelectDrive"
      @add-drive="openAddDrive()"
      @open-drive-settings="openDriveSettings"
      @toggle-collapse="sidebarCollapsed = !sidebarCollapsed"
      @close-drawer="drawerOpen = false"
      @lock-vault="handleLockVault"
      @toggle-minimize-to-tray="toggleMinimizeToTray"
      @enter-mini-mode="toggleMiniMode(true)"
      @drop-on-drive="handleSidebarDropOnDrive"
      @drop-forbidden="(msg) => showBanner('warn', msg)"
    />

    <div class="rp-stage">
      <!-- 平板非工作区顶栏导航（桌面端已去除顶部横幅，工作区平板抽屉入口集成至地址栏左侧） -->
      <header v-if="showTabletToolbar" class="rp-toolbar">
        <div class="rp-toolbar__left">
          <button
            type="button"
            class="rp-toolbar__icon-btn"
            aria-label="打开网盘导航侧栏"
            @click="drawerOpen = true"
          >
            <Menu :size="19" :stroke-width="1.6" />
          </button>
          <span class="rp-toolbar__title">{{ currentLargeTitle }}</span>
          <span class="rp-version-pill rp-tabular" aria-label="当前版本">{{ displayVersion }}</span>
        </div>

        <div class="rp-toolbar__center">
          <RpStatusPill
            :toast="pillToast"
            :summary="xferSummary"
            :active-count="activeTransfersCount"
            @open-transfers="selectNav('transfers')"
            @dismiss-toast="pillToast = null"
          />
        </div>

        <div class="rp-toolbar__right" aria-hidden="true" />
      </header>

      <!-- 无顶栏模式下仅在触发瞬态提示时浮现状态胶囊 -->
      <div
        v-if="layoutMode !== 'phone' && !showTabletToolbar && pillToast && pillToast.message"
        class="rp-floating-toast"
        role="status"
        aria-live="polite"
      >
        <RpStatusPill
          :toast="pillToast"
          :summary="xferSummary"
          :active-count="activeTransfersCount"
          @open-transfers="selectNav('transfers')"
          @dismiss-toast="pillToast = null"
        />
      </div>

      <!-- 手机竖屏可折叠大标题导航栏（适配顶部安全区） -->
      <header
        v-if="layoutMode === 'phone'"
        class="rp-mobile-nav"
        :class="{ 'rp-mobile-nav--compact': mainScrolled }"
      >
        <div class="rp-mobile-nav__left">
          <span class="rp-version-pill rp-tabular" aria-label="当前版本">
            RockPan {{ displayVersion }}
          </span>
          <span class="rp-mobile-nav__compact-title">{{ currentLargeTitle }}</span>
        </div>
        <RpStatusPill
          :toast="pillToast"
          :summary="xferSummary"
          :active-count="activeTransfersCount"
          @open-transfers="selectNav('transfers')"
          @dismiss-toast="pillToast = null"
        />
      </header>

      <div class="rp-workspace">
        <main
          ref="mainEl"
          class="rp-main"
          :class="{ 'rp-main--workspace': isDriveWorkspace && layoutMode !== 'phone' }"
          @scroll.passive="handleMainScroll"
        >
          <div
            class="rp-container"
            :class="{ 'rp-container--workspace': isDriveWorkspace }"
          >
            <div
              v-if="layoutMode === 'phone'"
              class="rp-large-title-bar"
              :class="{ 'rp-large-title-bar--collapsed': mainScrolled }"
            >
              <span class="rp-large-title-bar__text">{{ currentLargeTitle }}</span>
            </div>

            <RpBanner
              :tone="banner.tone"
              :message="banner.message"
              @dismiss="banner.message = ''"
            />

            <!-- 后台健康探针连续失败 / 切备预警卡片 -->
            <section
              v-if="probeAlerts.length > 0"
              class="rp-probe-alert"
              role="alert"
              aria-live="polite"
            >
              <div class="rp-probe-alert__head">
                <div class="rp-probe-alert__title-wrap">
                  <ShieldAlert :size="18" :stroke-width="1.6" class="rp-probe-alert__icon" />
                  <span class="rp-probe-alert__title">
                    账号健康预警（{{ probeAlerts.length }} 个网盘连接异常）
                  </span>
                </div>
                <div class="rp-probe-alert__actions">
                  <button
                    type="button"
                    class="rp-btn rp-btn--secondary"
                    :disabled="probeRunning"
                    @click="handleRunProbesFromBanner"
                  >
                    <RefreshCw :size="15" :stroke-width="1.5" />
                    <span>{{ probeRunning ? '巡检中…' : '一键重试巡检' }}</span>
                  </button>
                  <button
                    type="button"
                    class="rp-btn rp-btn--ghost"
                    @click="handleFixAlertedDrive"
                  >
                    <SlidersHorizontal :size="15" :stroke-width="1.5" />
                    <span>检查网盘设置</span>
                  </button>
                </div>
              </div>
              <div class="rp-probe-alert__list">
                <div
                  v-for="item in probeAlerts"
                  :key="item.account_id"
                  class="rp-probe-alert__item"
                >
                  <div class="rp-probe-alert__item-top">
                    <span class="rp-probe-alert__acc">{{ item.label || item.driver }}</span>
                    <span class="rp-badge rp-badge--warn">
                      {{ item.advice?.title }}
                    </span>
                  </div>
                  <ul v-if="item.advice?.reasons?.length" class="rp-probe-alert__reasons">
                    <li v-for="(reason, rIdx) in item.advice.reasons" :key="rIdx">
                      {{ reason }}
                    </li>
                  </ul>
                </div>
              </div>
            </section>

            <DriveWorkspaceView
              v-if="activeNav === 'drives'"
              ref="driveWorkspaceRef"
              :drives="drives"
              :selected-drive-id="selectedDriveId"
              :mounts="mounts"
              :temp-mounts="tempMounts"
              :mount-issue-hint="mountIssueHint"
              :gateway-addr="preflight?.gateway_addr ?? '127.0.0.1:8730'"
              :layout-mode="layoutMode"
              :loading-drives="loading"
              :app-version="displayVersion"
              @select-drive="handleSelectDrive"
              @open-add-drive="openAddDrive"
              @open-drive-settings="openDriveSettings"
              @open-drawer="drawerOpen = true"
              @reload="loadAll"
              @select-file="handleSelectFile"
              @open-properties="handleOpenProperties"
              @internal-drag-change="(p) => (internalDragState = p)"
              @navigate-transfers="selectNav('transfers')"
              @notify="showBanner"
            />
            <TransfersBackupView
              v-else-if="activeNav === 'transfers'"
              :drives="drives"
              :accounts="accounts"
              :mounts="mounts"
              :selected-task-id="inspectedTask?.id ?? null"
              :refresh-tick="xferRefreshTick"
              @notify="showBanner"
              @active-count="(n) => (activeTransfersCount = n)"
              @telemetry="handleTelemetryUpdate"
              @select-task="handleSelectTask"
              @task-deleted="handleTaskDeleted"
            />
            <ShareView
              v-else-if="activeNav === 'share'"
              :drives="drives"
              :accounts="accounts"
              :mounts="mounts"
              :free-letters="freeLetters"
              :incoming-share="incomingShare"
              @consume-incoming-share="handleConsumeIncomingShare"
              @open-temp-drive="handleOpenTempDrive"
              @reload="loadAll"
              @notify="showBanner"
            />
            <SettingsView
              v-else
              v-model:theme="theme"
              :gateway-addr="preflight?.gateway_addr ?? '127.0.0.1:8730'"
              :vault-status="vaultStatus"
              :preflight="preflight"
              :preflight-loading="loading"
              :probe-summary="probeSummary"
              :probe-running="probeRunning"
              :desktop-bridge-ready="desktopBridgeReady"
              :minimize-to-tray="minimizeToTray"
              :developer-mode="developerMode"
              :app-version="displayVersion"
              :app-commit="displayCommit"
              @update:developer-mode="(v) => (developerMode = v)"
              @toggle-minimize-to-tray="toggleMinimizeToTray"
              @refresh-preflight="loadAll"
              @run-probes="handleRunProbesFromBanner"
              @notify="showBanner"
              @vault-changed="handleVaultChanged"
            />
          </div>
        </main>

        <!-- 按需右侧属性面板 / 窄屏自动切换为抽屉弹窗 -->
        <RpInspector
          :open="inspectorOpen"
          :title="inspectorTitle"
          :subtitle="inspectorSubtitle"
          :badge="inspectorBadge"
          :loading="inspectedFileStatLoading"
          :wide-desktop="isWideDesktop"
          @close="inspectorSelection = null"
        >
          <template v-if="inspectedTask">
            <div class="rp-insp-grid">
              <div class="rp-insp-kv">
                <span class="rp-insp-kv__k">所属网盘</span>
                <span class="rp-insp-kv__v">{{ inspectedTaskDriveName }}</span>
              </div>
              <div class="rp-insp-kv">
                <span class="rp-insp-kv__k">当前状态</span>
                <span class="rp-insp-kv__v">{{ taskStatusLabel(inspectedTask.status) }}</span>
              </div>
              <div class="rp-insp-kv">
                <span class="rp-insp-kv__k">传输进度</span>
                <span class="rp-insp-kv__v rp-tabular">
                  {{ formatByteSize(inspectedTask.done_bytes) }} /
                  {{ formatByteSize(inspectedTask.total_bytes) }} ({{ taskPercent(inspectedTask) }}%)
                </span>
              </div>
              <div class="rp-insp-kv">
                <span class="rp-insp-kv__k">实时速率</span>
                <span class="rp-insp-kv__v rp-tabular">{{ formatRate(inspectedTask.speed_bps) }}</span>
              </div>
              <div class="rp-insp-kv">
                <span class="rp-insp-kv__k">预计剩余</span>
                <span class="rp-insp-kv__v rp-tabular">{{ formatETA(inspectedTask.eta_sec) }}</span>
              </div>
              <div class="rp-insp-kv">
                <span class="rp-insp-kv__k">看门狗重连</span>
                <span class="rp-insp-kv__v rp-tabular">{{ inspectedTask.reconnects ?? 0 }} 次</span>
              </div>
              <div v-if="inspectedTask.direction === 'download'" class="rp-insp-kv">
                <span class="rp-insp-kv__k">边下边播</span>
                <span class="rp-insp-kv__v">
                  {{
                    inspectedTask.playable
                      ? '已就绪（可直接调用外部播放器）'
                      : inspectedTask.sequential_play
                        ? '首尾预取缓冲中'
                        : '普通分片下载'
                  }}
                </span>
              </div>
            </div>

            <div class="rp-insp-path">
              <div class="rp-insp-path__label">云端文件名</div>
              <div class="rp-insp-path__val">{{ shortLeafName(inspectedTask.vfs_path) }}</div>
            </div>
            <div class="rp-insp-path">
              <div class="rp-insp-path__label">本地文件位置</div>
              <div class="rp-insp-path__val">{{ inspectedTask.local_path }}</div>
            </div>
            <div v-if="inspectedTask.err_msg" class="rp-insp-err">
              {{ inspectedTask.err_msg }}
            </div>
          </template>

          <template v-else-if="inspectedFile">
            <div class="rp-insp-file-hero">
              <Folder
                v-if="inspectedFile.entry.is_dir"
                :size="36"
                :stroke-width="1.4"
                class="rp-insp-file-icon"
              />
              <FileIcon v-else :size="36" :stroke-width="1.4" class="rp-insp-file-icon" />
            </div>

            <div
              v-if="inspectedFilePermissions?.read_only_reason"
              class="rp-insp-ro-banner"
              role="note"
            >
              <ShieldAlert :size="16" :stroke-width="1.6" class="rp-insp-ro-icon" />
              <span>{{ inspectedFilePermissions.read_only_reason }}</span>
            </div>

            <div class="rp-insp-grid">
              <div class="rp-insp-kv">
                <span class="rp-insp-kv__k">所属网盘</span>
                <span class="rp-insp-kv__v">
                  {{ inspectedFileStat?.drive_name || inspectedFileDrive?.name || '--' }}
                </span>
              </div>
              <div v-if="inspectedFileDrive?.volume_name" class="rp-insp-kv">
                <span class="rp-insp-kv__k">挂载盘名</span>
                <span class="rp-insp-kv__v">{{ inspectedFileDrive.volume_name }}</span>
              </div>
              <div class="rp-insp-kv">
                <span class="rp-insp-kv__k">类型</span>
                <span class="rp-insp-kv__v">
                  {{ inspectedFile.entry.is_dir ? '文件夹' : inspectedFile.entry.category }}
                </span>
              </div>
              <div v-if="!inspectedFile.entry.is_dir" class="rp-insp-kv">
                <span class="rp-insp-kv__k">大小</span>
                <span class="rp-insp-kv__v rp-tabular">
                  {{ formatByteSize(inspectedFileStat?.size ?? inspectedFile.entry.size) }}
                  <span class="rp-insp-bytes">
                    ({{ (inspectedFileStat?.size ?? inspectedFile.entry.size).toLocaleString() }} B)
                  </span>
                </span>
              </div>
              <template v-else>
                <div class="rp-insp-kv">
                  <span class="rp-insp-kv__k">包含项目</span>
                  <span class="rp-insp-kv__v rp-tabular">
                    <template v-if="inspectedFileStat">
                      {{ inspectedFileStat.item_count ?? 0 }} 项（{{ inspectedFileStat.folder_count ?? 0 }} 文件夹 /
                      {{ inspectedFileStat.file_count ?? 0 }} 文件）
                    </template>
                    <template v-else>{{ inspectedFileStatLoading ? '查询中…' : '--' }}</template>
                  </span>
                </div>
                <div v-if="inspectedFileStat?.deep_computed" class="rp-insp-kv">
                  <span class="rp-insp-kv__k">递归总大小</span>
                  <span class="rp-insp-kv__v rp-tabular">
                    {{ formatByteSize(inspectedFileStat.total_size ?? 0) }}
                  </span>
                </div>
              </template>
              <div class="rp-insp-kv">
                <span class="rp-insp-kv__k">修改时间</span>
                <span class="rp-insp-kv__v rp-tabular">
                  {{ formatTimestampSec(inspectedFileStat?.mod_time ?? inspectedFile.entry.mod_time) }}
                </span>
              </div>
              <div class="rp-insp-kv">
                <span class="rp-insp-kv__k">安全状态</span>
                <span class="rp-insp-kv__v">
                  {{
                    inspectedFileStat?.in_crypt_scope || inspectedFile.entry.in_crypt_scope
                      ? '私密保险箱加密'
                      : '标准透明访问'
                  }}
                </span>
              </div>
            </div>

            <button
              v-if="inspectedFile.entry.is_dir && !inspectedFileStat?.deep_computed"
              type="button"
              class="rp-btn rp-btn--secondary rp-insp-deep-btn"
              :disabled="inspectedFileDeepBusy || inspectedFileStatLoading"
              @click="loadInspectedFileStat(true)"
            >
              <RefreshCw
                :size="15"
                :stroke-width="1.6"
                :class="{ 'rp-insp-spin': inspectedFileDeepBusy }"
              />
              <span>{{ inspectedFileDeepBusy ? '正在统计子目录…' : '统计目录大小与项目数' }}</span>
            </button>

            <div class="rp-insp-path">
              <div class="rp-insp-path__label">网盘内路径</div>
              <div class="rp-insp-path__val">
                {{ inspectedFileStat?.path || inspectedFile.entry.path }}
              </div>
            </div>
            <div v-if="inspectedFileStat?.hash || inspectedFile.entry.hash" class="rp-insp-path">
              <div class="rp-insp-path__label">内容摘要指纹</div>
              <div class="rp-insp-path__val">
                {{ inspectedFileStat?.hash || inspectedFile.entry.hash }}
              </div>
            </div>

            <div v-if="inspectedPermissionItems.length > 0" class="rp-insp-perms">
              <div class="rp-insp-perms__title">实时操作权限明细</div>
              <div class="rp-insp-perms__grid">
                <div
                  v-for="perm in inspectedPermissionItems"
                  :key="perm.key"
                  class="rp-insp-perm-row"
                >
                  <span class="rp-insp-perm-row__name">{{ perm.label }}</span>
                  <span
                    class="rp-insp-perm-row__val"
                    :class="perm.allowed ? 'rp-insp-perm-row__val--ok' : 'rp-insp-perm-row__val--no'"
                  >
                    {{ perm.allowed ? '允许' : perm.note || '禁止' }}
                  </span>
                </div>
              </div>
            </div>

            <div v-if="inspectedFileStatError" class="rp-insp-err">
              {{ inspectedFileStatError }}
            </div>
          </template>

          <template #footer>
            <template v-if="inspectedTask">
              <button
                v-if="
                  inspectedTask.direction === 'download' &&
                  (inspectedTask.playable || inspectedTask.status === 'done')
                "
                type="button"
                class="rp-btn rp-btn--primary"
                :disabled="inspectorBusy"
                @click="handleInspectorPlayTask(inspectedTask)"
              >
                <Play :size="15" :stroke-width="1.6" />
                <span>外部播放</span>
              </button>
              <button
                v-if="inspectedTask.direction === 'download' && inspectedTask.vfs_path"
                type="button"
                class="rp-btn rp-btn--secondary"
                :disabled="inspectorBusy"
                @click="handleInspectorPushRPC(inspectedTask)"
              >
                <Send :size="15" :stroke-width="1.5" />
                <span>推送 RPC</span>
              </button>
              <button
                v-if="inspectedTask.status !== 'done'"
                type="button"
                class="rp-btn rp-btn--ghost"
                :disabled="inspectorBusy"
                @click="handleInspectorTogglePause(inspectedTask)"
              >
                <Pause
                  v-if="inspectedTask.status === 'running' || inspectedTask.status === 'queued'"
                  :size="15"
                  :stroke-width="1.6"
                />
                <Play v-else :size="15" :stroke-width="1.6" />
                <span>
                  {{
                    inspectedTask.status === 'running' || inspectedTask.status === 'queued'
                      ? '暂停'
                      : '续传'
                  }}
                </span>
              </button>
              <button
                type="button"
                class="rp-btn rp-btn--danger-text"
                :disabled="inspectorBusy"
                @click="handleInspectorRequestDelete(inspectedTask)"
              >
                <Trash2 :size="15" :stroke-width="1.5" />
                <span>移除</span>
              </button>
            </template>
            <template v-else-if="inspectedFile">
              <button
                type="button"
                class="rp-btn rp-btn--secondary"
                @click="copyInspectedFilePath(inspectedFileStat?.path || inspectedFile.entry.path)"
              >
                <Copy :size="15" :stroke-width="1.5" />
                <span>复制网盘路径</span>
              </button>
            </template>
          </template>
        </RpInspector>
      </div>

      <!-- 手机端严格 4 枚底部标签 -->
      <RpTabBar
        v-if="layoutMode === 'phone'"
        :active="activeNav"
        :drives-count="drives.length"
        :active-transfers-count="activeTransfersCount"
        @select="selectNav"
      />
    </div>

    <!-- 统一添加网盘登录向导 -->
    <AddDriveSheet
      :open="addDriveOpen"
      :initial-driver="addDriveInitialDriver"
      :developer-mode="developerMode"
      @close="addDriveOpen = false"
      @connected="handleDriveAdded"
      @notify="showBanner"
    />

    <!-- 统一单盘设置弹窗（盘符/开关/私密保险箱/场景/代理/移除） -->
    <DriveSettingsSheet
      :open="driveSettingsOpen"
      :drive="settingsTargetDrive"
      :free-letters="freeLetters"
      :profiles="profiles"
      @close="driveSettingsOpen = false"
      @saved="loadAll"
      @deleted="loadAll"
      @relogin="(drv) => openAddDrive(drv.driver)"
      @notify="showBanner"
    />

    <!-- Inspector 内删除未完成任务的确认弹窗 -->
    <RpSheet
      :open="Boolean(inspectorDeleteConfirmTask)"
      title="移除未完成传输任务"
      @close="inspectorDeleteConfirmTask = null"
    >
      <template v-if="inspectorDeleteConfirmTask">
        <p class="rp-insp-del-desc">
          确认移除「{{ shortLeafName(inspectorDeleteConfirmTask.direction === 'upload' ? inspectorDeleteConfirmTask.local_path : inspectorDeleteConfirmTask.vfs_path) }}」？您可以保留本地
          <code>.part</code> 断点文件，或彻底删除任务及临时文件。
        </p>
        <div class="rp-insp-del-choices">
          <button
            type="button"
            class="rp-btn rp-btn--ghost rp-insp-del-btn"
            :disabled="inspectorBusy"
            @click="executeInspectorDelete(inspectorDeleteConfirmTask, false)"
          >
            仅移除记录（保留 .part）
          </button>
          <button
            type="button"
            class="rp-btn rp-btn--danger-solid rp-insp-del-btn"
            :disabled="inspectorBusy"
            @click="executeInspectorDelete(inspectorDeleteConfirmTask, true)"
          >
            彻底删除任务及本地 .part 临时文件
          </button>
        </div>
      </template>
      <template #footer>
        <button type="button" class="rp-btn rp-btn--ghost" @click="inspectorDeleteConfirmTask = null">
          取消
        </button>
      </template>
    </RpSheet>

    <!-- 仅非工作区页面挂载全局拖拽监听，避免拦截网盘工作区内的直接文件拖放上传 -->
    <RpDropZone
      v-if="activeNav !== 'drives' || drives.length === 0"
      :accounts="accounts"
      :mounts="mounts"
      @share-detected="triggerIncomingShare"
      @uploaded="handleDropUploaded"
      @notify="showBanner"
    />
  </div>
</template>

<style scoped>
.rp-shell {
  display: flex;
  height: 100vh;
  width: 100vw;
  overflow: hidden;
  background-color: var(--color-bg-secondary);
}

.rp-shell--phone {
  flex-direction: column;
}

.rp-stage {
  flex: 1;
  min-width: 0;
  min-height: 0;
  display: flex;
  flex-direction: column;
}

.rp-toolbar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-3);
  min-height: calc(3.5rem + var(--safe-top));
  padding: var(--safe-top) max(var(--space-4), var(--safe-right)) 0
    max(var(--space-4), var(--safe-left));
  background-color: var(--color-material-glass);
  backdrop-filter: blur(20px) saturate(180%);
  border-bottom: 1px solid var(--color-separator);
  flex-shrink: 0;
}

.rp-toolbar__left {
  min-width: 0;
  flex: 1;
  display: flex;
  align-items: center;
  gap: var(--space-2);
}

.rp-toolbar__title {
  font-size: var(--text-headline);
  font-weight: 700;
  color: var(--color-label-primary);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.rp-toolbar__center {
  display: flex;
  align-items: center;
  justify-content: center;
  flex-shrink: 0;
}

.rp-toolbar__right {
  flex: 1;
  display: flex;
  align-items: center;
  justify-content: flex-end;
  gap: var(--space-1);
}

.rp-toolbar__icon-btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  min-width: 2.75rem;
  min-height: 2.75rem;
  border: 1px solid transparent;
  border-radius: var(--radius-xs);
  background: transparent;
  color: var(--color-label-secondary);
  cursor: pointer;
  transition: background-color var(--dur-fast) var(--ease-press),
    color var(--dur-fast) var(--ease-press);
}

.rp-toolbar__icon-btn:hover {
  background-color: var(--color-bg-secondary);
  color: var(--color-label-primary);
}

.rp-toolbar__icon-btn:focus-visible {
  outline: 2px solid var(--color-focus);
  outline-offset: 2px;
}

.rp-floating-toast {
  position: fixed;
  right: var(--space-6);
  bottom: var(--space-8);
  z-index: 60;
  pointer-events: auto;
}

.rp-workspace {
  flex: 1;
  min-height: 0;
  display: flex;
  overflow: hidden;
}

.rp-mobile-nav {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-2);
  min-height: calc(3.25rem + var(--safe-top));
  padding: var(--safe-top) max(var(--space-4), var(--safe-right)) 0
    max(var(--space-4), var(--safe-left));
  background-color: transparent;
  border-bottom: 1px solid transparent;
  transition: background-color var(--dur-normal) var(--ease-sheet),
    border-color var(--dur-normal) var(--ease-sheet);
}

.rp-mobile-nav--compact {
  background-color: var(--color-material-glass);
  backdrop-filter: blur(20px) saturate(180%);
  border-bottom-color: var(--color-separator);
}

.rp-mobile-nav__left {
  display: flex;
  align-items: center;
  gap: var(--space-2);
  min-width: 0;
  flex: 1;
}

.rp-version-pill {
  display: inline-flex;
  align-items: center;
  padding: 0.125rem var(--space-2);
  border-radius: var(--radius-pill);
  background-color: var(--color-accent);
  color: var(--color-accent-contrast);
  font-size: var(--text-caption);
  font-weight: 700;
  line-height: 1.35;
  white-space: nowrap;
  flex-shrink: 0;
}

.rp-mobile-nav__compact-title {
  font-size: var(--text-headline);
  font-weight: 600;
  color: var(--color-label-primary);
  opacity: 0;
  transform: translateY(var(--space-1));
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  transition: opacity var(--dur-fast) var(--ease-press),
    transform var(--dur-fast) var(--ease-press);
}

.rp-mobile-nav--compact .rp-mobile-nav__compact-title {
  opacity: 1;
  transform: translateY(0);
}

.rp-large-title-bar {
  margin-bottom: var(--space-3);
  transition: opacity var(--dur-fast) var(--ease-press);
}

.rp-large-title-bar--collapsed {
  opacity: 0;
}

.rp-large-title-bar__text {
  font-size: var(--text-large-title);
  font-weight: 700;
  color: var(--color-label-primary);
}

.rp-main {
  flex: 1;
  min-width: 0;
  overflow-y: auto;
  padding: var(--space-4) var(--space-6);
}

.rp-main--workspace {
  padding: var(--space-3) var(--space-4);
}

.rp-shell--phone .rp-main {
  padding: var(--space-2) max(var(--space-3), var(--safe-right)) var(--space-4)
    max(var(--space-3), var(--safe-left));
}

.rp-container {
  max-width: 58rem;
  margin: 0 auto;
}

.rp-container--workspace {
  max-width: none;
  height: 100%;
  display: flex;
  flex-direction: column;
}

.rp-insp-file-hero {
  display: flex;
  justify-content: center;
  padding: var(--space-3);
  border-radius: var(--radius-md);
  background-color: var(--color-bg-secondary);
}

.rp-insp-file-icon {
  color: var(--color-accent-text);
}

.rp-insp-grid {
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
  padding: var(--space-3);
  border-radius: var(--radius-md);
  background-color: var(--color-bg-secondary);
}

.rp-insp-kv {
  display: flex;
  align-items: baseline;
  justify-content: space-between;
  gap: var(--space-2);
  font-size: var(--text-footnote);
}

.rp-insp-kv__k {
  color: var(--color-label-secondary);
  flex-shrink: 0;
}

.rp-insp-kv__v {
  color: var(--color-label-primary);
  font-weight: 600;
  text-align: right;
  word-break: break-word;
}

.rp-insp-path {
  display: flex;
  flex-direction: column;
  gap: var(--space-1);
}

.rp-insp-path__label {
  font-size: var(--text-caption);
  font-weight: 600;
  color: var(--color-label-secondary);
}

.rp-insp-path__val {
  padding: var(--space-2) var(--space-3);
  border-radius: var(--radius-xs);
  background-color: var(--color-bg-secondary);
  font-family: var(--font-mono);
  font-size: var(--text-caption);
  color: var(--color-label-primary);
  word-break: break-all;
}

.rp-insp-err {
  padding: var(--space-2) var(--space-3);
  border-radius: var(--radius-xs);
  background-color: var(--color-red-tint);
  color: var(--color-red-text);
  font-size: var(--text-footnote);
  word-break: break-word;
}

.rp-insp-del-desc {
  margin: 0;
  font-size: var(--text-body);
  color: var(--color-label-secondary);
  line-height: 1.5;
}

.rp-insp-del-choices {
  display: flex;
  flex-direction: column;
  gap: var(--space-3);
}

.rp-insp-del-btn {
  width: 100%;
  justify-content: center;
}

.rp-insp-ro-banner {
  display: flex;
  align-items: flex-start;
  gap: var(--space-2);
  padding: var(--space-2) var(--space-3);
  border-radius: var(--radius-sm);
  border: 1px solid var(--color-orange);
  background-color: var(--color-bg-tertiary);
  color: var(--color-orange-text);
  font-size: var(--text-footnote);
  line-height: 1.45;
}

.rp-insp-ro-icon {
  flex-shrink: 0;
  margin-top: 0.125rem;
}

.rp-insp-bytes {
  font-weight: 400;
  color: var(--color-label-secondary);
}

.rp-insp-deep-btn {
  width: 100%;
  justify-content: center;
}

.rp-insp-spin {
  animation: rp-insp-rotate 1s linear infinite;
}

@keyframes rp-insp-rotate {
  from {
    transform: rotate(0deg);
  }
  to {
    transform: rotate(360deg);
  }
}

.rp-insp-perms {
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
  padding: var(--space-3);
  border-radius: var(--radius-md);
  background-color: var(--color-bg-secondary);
}

.rp-insp-perms__title {
  font-size: var(--text-caption);
  font-weight: 700;
  color: var(--color-label-secondary);
}

.rp-insp-perms__grid {
  display: flex;
  flex-direction: column;
  gap: var(--space-1);
}

.rp-insp-perm-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-2);
  font-size: var(--text-footnote);
}

.rp-insp-perm-row__name {
  color: var(--color-label-primary);
}

.rp-insp-perm-row__val {
  font-weight: 600;
}

.rp-insp-perm-row__val--ok {
  color: var(--color-green-text);
}

.rp-insp-perm-row__val--no {
  color: var(--color-red-text);
}

/* 迷你网速悬浮窗 */
.rp-mini-shell {
  display: flex;
  flex-direction: column;
  justify-content: space-between;
  height: 100vh;
  width: 100vw;
  padding: var(--space-2) var(--space-3);
  background-color: var(--color-bg-secondary);
  color: var(--color-label-primary);
  overflow: hidden;
}

.rp-mini-bar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-2);
}

.rp-mini-bar__title {
  display: flex;
  align-items: center;
  gap: var(--space-2);
  font-size: var(--text-subheadline);
  font-weight: 700;
}

.rp-mini-dot {
  width: 0.5rem;
  height: 0.5rem;
  border-radius: var(--radius-pill);
  background-color: var(--color-green);
}

.rp-mini-dot--active {
  background-color: var(--color-accent);
}

.rp-mini-badge {
  padding: 0 var(--space-2);
  border-radius: var(--radius-pill);
  background-color: var(--color-accent-tint);
  color: var(--color-accent-text);
  font-size: var(--text-caption);
  font-weight: 600;
}

.rp-mini-restore {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  min-width: 2.75rem;
  min-height: 2.75rem;
  border: none;
  border-radius: var(--radius-xs);
  background: transparent;
  color: var(--color-label-secondary);
  cursor: pointer;
}

.rp-mini-restore:hover {
  background-color: var(--color-bg-tertiary);
  color: var(--color-label-primary);
}

.rp-mini-speeds {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: var(--space-2);
}

.rp-mini-metric {
  display: flex;
  align-items: baseline;
  justify-content: space-between;
  padding: var(--space-2) var(--space-3);
  border-radius: var(--radius-sm);
  background-color: var(--color-bg-tertiary);
  box-shadow: var(--shadow-card);
}

.rp-mini-metric__label {
  font-size: var(--text-caption);
  color: var(--color-label-secondary);
}

.rp-mini-metric__val {
  font-family: var(--font-mono);
  font-size: var(--text-subheadline);
  font-weight: 700;
  color: var(--color-label-primary);
}

.rp-mini-hint {
  margin: 0;
  font-size: var(--text-caption);
  color: var(--color-label-secondary);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

@media (prefers-reduced-motion: reduce) {
  .rp-toolbar__icon-btn,
  .rp-mobile-nav,
  .rp-mobile-nav__compact-title,
  .rp-large-title-bar {
    transition: none;
  }
}

.rp-lock-screen {
  min-height: 100vh;
  width: 100vw;
  display: flex;
  align-items: center;
  justify-content: center;
  padding: var(--space-6);
  background-color: var(--color-bg-secondary);
}

.rp-lock-card {
  width: 100%;
  max-width: 26rem;
  display: flex;
  flex-direction: column;
  gap: var(--space-4);
  padding: var(--space-8) var(--space-6);
  border-radius: var(--radius-lg);
  background-color: var(--color-bg-tertiary);
  box-shadow: var(--shadow-sheet);
}

.rp-lock-card__badge {
  width: 3.5rem;
  height: 3.5rem;
  margin: 0 auto;
  display: flex;
  align-items: center;
  justify-content: center;
  border-radius: var(--radius-pill);
  background-color: var(--color-accent-tint);
  color: var(--color-accent-text);
}

.rp-lock-card__ver-wrap {
  display: flex;
  justify-content: center;
}

.rp-lock-card__title {
  margin: 0;
  text-align: center;
  font-size: var(--text-title-2);
  font-weight: 700;
  color: var(--color-label-primary);
}

.rp-lock-card__desc {
  margin: 0;
  text-align: center;
  font-size: var(--text-subheadline);
  color: var(--color-label-secondary);
}

.rp-lock-card__field {
  display: flex;
  flex-direction: column;
  gap: var(--space-1);
}

.rp-lock-card__err {
  margin: 0;
  padding: var(--space-2) var(--space-3);
  border-radius: var(--radius-sm);
  background-color: var(--color-red-tint);
  color: var(--color-red-text);
  font-size: var(--text-footnote);
  font-weight: 500;
}

.rp-lock-card__submit {
  width: 100%;
}

.rp-probe-alert {
  display: flex;
  flex-direction: column;
  gap: var(--space-3);
  margin-bottom: var(--space-4);
  padding: var(--space-4);
  border-radius: var(--radius-md);
  border: 1px solid var(--color-separator);
  background-color: var(--color-orange-tint);
}

.rp-probe-alert__head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-3);
}

.rp-probe-alert__title-wrap {
  display: flex;
  align-items: center;
  gap: var(--space-2);
}

.rp-probe-alert__icon {
  color: var(--color-orange-text);
  flex-shrink: 0;
}

.rp-probe-alert__title {
  font-size: var(--text-headline);
  font-weight: 700;
  color: var(--color-label-primary);
}

.rp-probe-alert__actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--space-2);
}

.rp-probe-alert__list {
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
}

.rp-probe-alert__item {
  padding: var(--space-3);
  border-radius: var(--radius-sm);
  background-color: var(--color-bg-tertiary);
  box-shadow: var(--shadow-card);
}

.rp-probe-alert__item-top {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-2);
  margin-bottom: var(--space-2);
}

.rp-probe-alert__acc {
  font-size: var(--text-subheadline);
  font-weight: 700;
  color: var(--color-label-primary);
}

.rp-probe-alert__reasons {
  margin: 0;
  padding-left: var(--space-4);
  display: flex;
  flex-direction: column;
  gap: var(--space-1);
  font-size: var(--text-footnote);
  color: var(--color-label-secondary);
}
</style>
