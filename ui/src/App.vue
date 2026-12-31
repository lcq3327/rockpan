<script setup lang="ts">
import { computed, defineAsyncComponent, nextTick, onMounted, onUnmounted, reactive, ref, watch } from 'vue'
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
  type MediaBufferProfile,
  type MountIssueHintDTO,
  type MountItem,
  type PerfTuningDTO,
  type PreflightResponse,
  type ProbeAccountSnapshot,
  type ProbesSummaryResponse,
  type ProfileSpecItem,
  type QuickAccessItemDTO,
  type TempShareMountItem,
  type VaultStatusResponse,
  type XferEngineSummary,
  type XferTaskItem
} from './api/client'
import { useDriveTree } from './composables/useDriveTree'
import type { CloudClipboardState } from './composables/useFileOperations'
import { useInspector } from './composables/useInspector'
import {
  computeLocalUploadPercent,
  useLocalUploadQueue,
  type LocalUploadTask
} from './composables/useLocalUploadQueue'
import { useQuickAccess } from './composables/useQuickAccess'
import { type WorkspaceLocation } from './composables/useWorkspaceNavigation'
import { useWorkspaceTabs } from './composables/useWorkspaceTabs'
import { syncAndroidSystemBars } from './utils/haptics'
import { type AudioQueueItem, type UnionPoolDTO } from './api/p5'
const AddDriveSheet = defineAsyncComponent(() => import('./components/AddDriveSheet.vue'))
const AudioMiniBar = defineAsyncComponent(() => import('./components/AudioMiniBar.vue'))
const CommandPaletteModal = defineAsyncComponent(() => import('./components/CommandPaletteModal.vue'))
const DriveSettingsSheet = defineAsyncComponent(() => import('./components/DriveSettingsSheet.vue'))
const StoragePoolsView = defineAsyncComponent(() => import('./views/StoragePoolsView.vue'))
import type { TreeDropTargetPayload } from './components/DriveTreeNode.vue'
import RpBanner from './components/RpBanner.vue'
import RpDropZone, {
  containsSupportedShareLink,
  type ShareTriggerPayload
} from './components/RpDropZone.vue'
import RpInspector from './components/RpInspector.vue'
import RpSheet from './components/RpSheet.vue'
import RpSidebar, { type NavKey } from './components/RpSidebar.vue'
import RpStatusBar from './components/RpStatusBar.vue'
import RpStatusPill, { type PillToastItem } from './components/RpStatusPill.vue'
import RpTabBar from './components/RpTabBar.vue'
import type { InternalDragPayload } from './components/RpVirtualFileList.vue'
const DedupeCleanupView = defineAsyncComponent(() => import('./views/DedupeCleanupView.vue'))
import DriveWorkspaceView from './views/DriveWorkspaceView.vue'
import type { DensityMode, SettingsGroupKey, ThemeMode } from './views/SettingsView.vue'
const SettingsView = defineAsyncComponent(() => import('./views/SettingsView.vue'))
const ShareView = defineAsyncComponent(() => import('./views/ShareView.vue'))
const TransfersBackupView = defineAsyncComponent(() => import('./views/TransfersBackupView.vue'))

export interface IncomingShareIntent extends ShareTriggerPayload {
  seq: number
}

const activeNav = ref<NavKey>('drives')
const loading = ref(false)
const theme = ref<ThemeMode>((localStorage.getItem('rockpan_theme') as ThemeMode) || 'system')
const density = ref<DensityMode>(
  localStorage.getItem('rockpan_density') === 'compact' ? 'compact' : 'comfortable'
)

const drives = ref<DriveEntityDTO[]>([])
const driveTree = useDriveTree()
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
const localUploads = useLocalUploadQueue()
const localConflictApplyAll = ref(false)
let unsubscribeLocalNotify: (() => void) | null = null
let unsubscribeLocalDirty: (() => void) | null = null
let lastTelemetryAt = 0
let telemetryTimer: number | null = null

const totalActiveTransfersCount = computed(
  () => activeTransfersCount.value + localUploads.activeCount.value
)

const combinedXferSummary = computed<XferEngineSummary>(() => ({
  total_download_bps: xferSummary.value?.total_download_bps ?? 0,
  total_upload_bps:
    (xferSummary.value?.total_upload_bps ?? 0) + localUploads.totalUploadBps.value,
  active_downloads: xferSummary.value?.active_downloads ?? 0,
  active_uploads: (xferSummary.value?.active_uploads ?? 0) + localUploads.uploadingCount.value
}))

watch(
  () => localUploads.pendingConflict.value?.conflictPath,
  () => {
    localConflictApplyAll.value = false
  }
)

function localUploadStatusLabel(status: LocalUploadTask['status']): string {
  switch (status) {
    case 'scanning':
      return '扫描中'
    case 'uploading':
      return '上传中'
    case 'paused':
      return '已暂停'
    case 'done':
      return '已完成'
    case 'partial_failed':
      return '部分失败'
    case 'failed':
      return '失败'
    case 'cancelled':
      return '已取消'
  }
}

function handleOpenDriveDirFromTransfer(payload: { driveId: string; path: string }) {
  if (!payload.driveId) return
  navigateWorkspace({
    kind: 'drive',
    driveId: payload.driveId,
    path: payload.path || '/'
  })
}

const vaultStatus = ref<VaultStatusResponse | null>(null)
const vaultLocked = computed(() => Boolean(vaultStatus.value?.locked))
const unlockPassInput = ref('')
const unlockBusy = ref(false)
const unlockErrMsg = ref('')

const probeSummary = ref<ProbesSummaryResponse | null>(null)
const probeRunning = ref(false)
const healingDriveId = ref('')
const mountingDriveId = ref('')
const statusBarHealthTrigger = ref(0)
const probeAlerts = computed<ProbeAccountSnapshot[]>(() => probeSummary.value?.alerts ?? [])
const probeWarnings = computed<ProbeAccountSnapshot[]>(() =>
  probeSummary.value?.warnings?.length ? probeSummary.value.warnings : probeAlerts.value
)
let probePollTimer: number | null = null
let autoMountPollTimer: number | null = null
let autoMountPollTicks = 0

const incomingShare = ref<IncomingShareIntent | null>(null)
let incomingShareSeq = 0

const addDriveOpen = ref(false)
const addDriveInitialDriver = ref('')
const driveSettingsOpen = ref(false)
const settingsDriveId = ref('')
const storagePoolsOpen = ref(false)
const storagePoolsInitialId = ref('')
let initialDefaultLocationApplied = false
const developerMode = ref(false)
const commandPaletteOpen = ref(false)
const audioMiniQueue = ref<AudioQueueItem[]>([])
const audioMiniIndex = ref(0)
const audioMiniPlaying = ref(false)

const banner = reactive<{
  tone: 'info' | 'success' | 'warn' | 'error'
  message: string
}>({
  tone: 'error',
  message: ''
})

const pillToast = ref<PillToastItem | null>(null)
let toastSeq = 0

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
const autoStart = ref(false)
const alwaysOnTop = ref(false)
const explorerContextMenu = ref(false)
const batchMountBusy = ref(false)
const mediaBufferProfile = ref<MediaBufferProfile>('balanced')
const mediaYieldActive = ref(false)

const desktopUploadPaths = ref<string[]>([])
const desktopUploadDriveId = ref('')
const desktopUploadDir = ref('/')
const desktopUploadConflict = ref<'rename' | 'skip' | 'overwrite'>('rename')
const desktopUploadBusy = ref(false)

const internalDragState = ref<InternalDragPayload | null>(null)
const driveWorkspaceRef = ref<InstanceType<typeof DriveWorkspaceView> | null>(null)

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

const insp = useInspector({
  drives,
  accounts,
  liveTasks,
  onNotify: showBanner,
  onSyncLockedOn423: syncLockedOn423,
  onRefreshTelemetry: refreshTelemetry,
  onIncrementXferTick: () => {
    xferRefreshTick.value += 1
  }
})

const darkMql: MediaQueryList | null =
  typeof window !== 'undefined' ? window.matchMedia('(prefers-color-scheme: dark)') : null

function syncDesktopTheme(dark: boolean) {
  void window.RockPanDesktop?.setThemeDark?.(dark)
}

function applyTheme(mode: ThemeMode) {
  const root = document.documentElement
  if (mode === 'system') {
    root.removeAttribute('data-theme')
  } else {
    root.setAttribute('data-theme', mode)
  }
  localStorage.setItem('rockpan_theme', mode)
  const effectiveDark = mode === 'dark' || (mode === 'system' && Boolean(darkMql?.matches))
  syncAndroidSystemBars(effectiveDark)
  syncDesktopTheme(effectiveDark)
}

function handleSystemDarkChange() {
  if (theme.value === 'system') {
    const effectiveDark = Boolean(darkMql?.matches)
    syncAndroidSystemBars(effectiveDark)
    syncDesktopTheme(effectiveDark)
  }
}

watch(theme, (val) => applyTheme(val), { immediate: true })

watch(
  density,
  (mode) => {
    if (typeof document !== 'undefined') {
      document.documentElement.setAttribute('data-density', mode)
    }
    localStorage.setItem('rockpan_density', mode)
  },
  { immediate: true }
)

watch(sidebarCollapsed, (c) => {
  localStorage.setItem('rockpan_sidebar_collapsed', c ? '1' : '0')
})

const layoutMode = computed<'desktop' | 'tablet' | 'phone'>(() => {
  const w = viewportWidth.value
  if (w < 768) return 'phone'
  if (w < 960 || (w < 1180 && isCoarsePointer.value)) return 'tablet'
  return 'desktop'
})

// 多标签页与可切换左右双栏分屏控制器（启动默认落在「全部网盘」聚合根视图）
const workspaceTabs = useWorkspaceTabs({
  drives,
  layoutMode,
  onNotify: showBanner
})
const workspaceLocation = workspaceTabs.focusedLocation
const workspaceClipboard = ref<CloudClipboardState | null>(null)
const quickAccess = useQuickAccess({ onNotify: showBanner })
const vfsAllowDelete = ref(false)
const settingsInitialGroup = ref<SettingsGroupKey>('general')
const settingsInitialGroupTick = ref(0)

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

const mountedDrivesCount = computed(() => drives.value.filter((d) => d.mounted).length)

watch(
  [displayVersion, desktopBridgeReady],
  ([ver]) => {
    if (typeof document !== 'undefined') {
      const hasDesktop =
        desktopBridgeReady.value || Boolean((window as Window).RockPanDesktop)
      document.title = hasDesktop ? 'RockPan' : `RockPan ${ver} — 统一网盘挂载客户端`
    }
  },
  { immediate: true }
)

const isWideDesktop = computed(() => viewportWidth.value >= 1180 && layoutMode.value === 'desktop')
const isDriveWorkspace = computed(() => activeNav.value === 'drives' && drives.value.length > 0)
const hasOwnPhoneHeader = computed(
  () => layoutMode.value === 'phone' && (isDriveWorkspace.value || activeNav.value === 'settings')
)
const mobileSelectionActive = ref(false)
const showTabletToolbar = computed(() => layoutMode.value === 'tablet' && !isDriveWorkspace.value)

watch(activeNav, (nav) => {
  if (nav !== 'drives') {
    mobileSelectionActive.value = false
  }
})

watch(layoutMode, (nextMode) => {
  if (nextMode !== 'tablet') {
    drawerOpen.value = false
  }
})

const activeDriveEntity = computed<DriveEntityDTO | null>(() => {
  const loc = workspaceLocation.value
  if (loc.kind !== 'drive') return null
  return drives.value.find((d) => d.id === loc.driveId) ?? null
})

const settingsTargetDrive = computed<DriveEntityDTO | null>(
  () => drives.value.find((d) => d.id === settingsDriveId.value) ?? null
)

const currentLargeTitle = computed(() => {
  switch (activeNav.value) {
    case 'drives':
      if (workspaceLocation.value.kind === 'root') return '全部网盘'
      return activeDriveEntity.value
        ? activeDriveEntity.value.name || activeDriveEntity.value.driver_title
        : '全部网盘'
    case 'transfers':
      return '传输与备份'
    case 'share':
      return '分享解析'
    case 'dedupe':
      return '重复清理'
    default:
      return '系统设置与安全'
  }
})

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
      return '已暂停（保留断点）'
    case 'done':
      return '已完成'
    case 'failed':
      return '失败'
  }
}

function taskStageLabel(stage?: string): string {
  switch (stage) {
    case 'streaming':
      return '内存流式直通（零落盘）'
    case 'staging_download':
      return '大文件分片暂存下载中'
    case 'uploading':
      return '上传写入目标网盘中'
    case 'deleting_source':
      return '校验通过，安全清理源文件中'
    default:
      return '--'
  }
}

function cloudConflictLabel(policy?: string): string {
  switch (policy) {
    case 'skip':
      return '跳过同名'
    case 'overwrite':
      return '覆盖目标'
    default:
      return '自动重命名'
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
  if (k === 'settings') {
    settingsInitialGroup.value = 'general'
  } else if (k === 'dedupe' && !vaultLocked.value) {
    void api
      .getVFSSettings()
      .then((res) => {
        vfsAllowDelete.value = Boolean(res.allow_delete)
      })
      .catch(() => {})
  }
  activeNav.value = k
  insp.closeInspector()
  if (mainEl.value) {
    mainEl.value.scrollTop = 0
  }
  mainScrolled.value = false
}

function handleOpenSecuritySettings() {
  handleOpenSettingsGroup('security')
}

function handleOpenSettingsGroup(group: SettingsGroupKey) {
  settingsInitialGroup.value = group
  settingsInitialGroupTick.value += 1
  activeNav.value = 'settings'
  insp.closeInspector()
  if (mainEl.value) {
    mainEl.value.scrollTop = 0
  }
  mainScrolled.value = false
}

function navigateWorkspace(nextLoc: WorkspaceLocation) {
  workspaceTabs.navigateFocused(nextLoc)
  insp.closeInspector()
  activeNav.value = 'drives'
}

function handleSelectRoot() {
  navigateWorkspace({ kind: 'root' })
}

function handleSelectDrive(driveId: string) {
  navigateWorkspace({ kind: 'drive', driveId, path: '/' })
}

function handleOpenDriveInNewTab(driveId: string) {
  if (!driveId) return
  insp.closeInspector()
  activeNav.value = 'drives'
  workspaceTabs.openNewTab({ kind: 'drive', driveId, path: '/' })
}

async function handleMountSingleDrive(driveId: string) {
  if (!driveId || mountingDriveId.value || vaultLocked.value) return
  mountingDriveId.value = driveId
  try {
    const res = await api.mountDrive(driveId, { enable: true })
    await loadAll()
    showBanner(
      'success',
      res.letter ? `已成功挂载到盘符 ${res.letter}` : '已完成网盘挂载'
    )
  } catch (err) {
    if (!syncLockedOn423(err)) {
      showBanner('error', err instanceof Error ? err.message : '挂载网盘失败')
    }
  } finally {
    mountingDriveId.value = ''
  }
}

function handleSelectFolder(payload: { driveId: string; path: string }) {
  navigateWorkspace({ kind: 'drive', driveId: payload.driveId, path: payload.path })
}

async function handleSelectQuickAccess(item: QuickAccessItemDTO) {
  const wasDrives = activeNav.value === 'drives'
  insp.closeInspector()
  activeNav.value = 'drives'
  if (!wasDrives) {
    await nextTick()
  }
  await driveWorkspaceRef.value?.jumpToQuickAccess(item)
}

function openAddDrive(driver = '') {
  addDriveInitialDriver.value = driver
  addDriveOpen.value = true
}

function openStoragePools(poolId = '') {
  storagePoolsInitialId.value = poolId
  storagePoolsOpen.value = true
}

function openDriveSettings(driveId: string) {
  const target = drives.value.find((d) => d.id === driveId)
  if (target?.is_union_pool) {
    openStoragePools(driveId)
    return
  }
  settingsDriveId.value = driveId
  driveSettingsOpen.value = true
}

async function handlePoolCreated(pool: UnionPoolDTO) {
  storagePoolsOpen.value = false
  await loadAll()
  if (pool.enabled && drives.value.some((d) => d.id === pool.id)) {
    void driveTree.invalidatePath(pool.id)
    navigateWorkspace({ kind: 'drive', driveId: pool.id, path: '/' })
    showBanner('success', `已创建合并池「${pool.name}」并设为默认打开目录`)
  }
}

async function handleDriveAdded(payload: {
  accountId: string
  driver: string
  mountedLetter?: string
}) {
  await loadAll()
  if (payload.accountId) {
    void driveTree.invalidatePath(payload.accountId)
    navigateWorkspace({ kind: 'drive', driveId: payload.accountId, path: '/' })
  } else {
    navigateWorkspace({ kind: 'root' })
  }
}

async function handleOpenTempDrive(tempDriveId: string) {
  await loadAll()
  if (tempDriveId) {
    void driveTree.invalidatePath(tempDriveId)
    navigateWorkspace({ kind: 'drive', driveId: tempDriveId, path: '/' })
  } else {
    navigateWorkspace({ kind: 'root' })
  }
}

function handleSidebarDropOnTreeTarget(payload: TreeDropTargetPayload) {
  void driveWorkspaceRef.value?.handleExternalDropToDrive(payload)
}

function handleCloudXferEnqueued() {
  xferRefreshTick.value += 1
  void refreshTelemetry(true)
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

function applyDesktopHostState(st: DesktopHostState) {
  desktopBridgeReady.value = true
  miniMode.value = Boolean(st.mini_mode)
  minimizeToTray.value = Boolean(st.minimize_to_tray)
  if (typeof st.auto_start === 'boolean') {
    autoStart.value = st.auto_start
  }
  if (typeof st.always_on_top === 'boolean') {
    alwaysOnTop.value = st.always_on_top
  }
  if (typeof st.explorer_context_menu === 'boolean') {
    explorerContextMenu.value = st.explorer_context_menu
  }
}

function handleDesktopStateEvent(ev: Event) {
  const custom = ev as CustomEvent<DesktopHostState>
  if (custom.detail) {
    applyDesktopHostState(custom.detail)
  }
}

function handleDesktopNavigateEvent(ev: Event) {
  const custom = ev as CustomEvent<{ nav?: string }>
  const nav = custom.detail?.nav
  if (
    nav === 'drives' ||
    nav === 'transfers' ||
    nav === 'share' ||
    nav === 'dedupe' ||
    nav === 'settings'
  ) {
    selectNav(nav)
  }
}

function handleDesktopDrivesChangedEvent() {
  void loadAll()
}

function handleDesktopActionEvent(ev: Event) {
  const custom = ev as CustomEvent<{ action?: string }>
  if (custom.detail?.action === 'open-health') {
    if (miniMode.value) {
      void toggleMiniMode(false)
    }
    selectNav('drives')
    void loadProbesSummary()
    if (layoutMode.value === 'phone') {
      handleFixAlertedDrive()
    } else {
      statusBarHealthTrigger.value += 1
    }
  }
}

function openDesktopUploadSheet(paths: string[]) {
  const cleaned = paths.map((p) => p.trim()).filter(Boolean)
  if (cleaned.length === 0) return
  if (miniMode.value) {
    void toggleMiniMode(false)
  }
  const merged = Array.from(new Set([...desktopUploadPaths.value, ...cleaned]))
  desktopUploadPaths.value = merged
  const writable = drives.value.filter((d) => !d.is_temp_share && !d.read_only)
  if (!desktopUploadDriveId.value || !writable.some((d) => d.id === desktopUploadDriveId.value)) {
    const loc = workspaceLocation.value
    const preferred =
      loc.kind === 'drive' && writable.some((d) => d.id === loc.driveId)
        ? loc.driveId
        : writable[0]?.id || ''
    desktopUploadDriveId.value = preferred
    desktopUploadDir.value = loc.kind === 'drive' && loc.driveId === preferred ? loc.path || '/' : '/'
  }
}

watch(drives, (list) => {
  if (desktopUploadPaths.value.length === 0) return
  const writable = list.filter((d) => !d.is_temp_share && !d.read_only)
  if (!desktopUploadDriveId.value || !writable.some((d) => d.id === desktopUploadDriveId.value)) {
    const loc = workspaceLocation.value
    const preferred =
      loc.kind === 'drive' && writable.some((d) => d.id === loc.driveId)
        ? loc.driveId
        : writable[0]?.id || ''
    desktopUploadDriveId.value = preferred
    if (preferred) {
      desktopUploadDir.value = loc.kind === 'drive' && loc.driveId === preferred ? loc.path || '/' : '/'
    }
  }
})

function handleDesktopUploadPathsEvent(ev: Event) {
  const custom = ev as CustomEvent<{ paths?: string[] }>
  if (Array.isArray(custom.detail?.paths)) {
    openDesktopUploadSheet(custom.detail.paths)
  }
}

async function consumePendingDesktopUploads() {
  if (!window.RockPanDesktop?.consumePendingUploads) return
  try {
    const paths = await window.RockPanDesktop.consumePendingUploads()
    if (Array.isArray(paths) && paths.length > 0) {
      openDesktopUploadSheet(paths)
    }
  } catch {
    // 忽略非桌面环境消费失败
  }
}

async function handleConfirmDesktopUpload() {
  if (desktopUploadBusy.value || desktopUploadPaths.value.length === 0) return
  const targetDriveId = desktopUploadDriveId.value
  if (!targetDriveId) {
    showBanner('warn', '请先选择目标网盘')
    return
  }
  desktopUploadBusy.value = true
  try {
    const relDir = (desktopUploadDir.value || '/').trim() || '/'
    const target = await api.resolveDriveWriteTarget(targetDriveId, relDir)
    const batch = await api.createXferBatch({
      account_id: target.target_account_id,
      direction: 'upload',
      local_paths: desktopUploadPaths.value,
      target_vfs_dir: target.target_vfs_dir,
      on_conflict: desktopUploadConflict.value
    })
    desktopUploadPaths.value = []
    showBanner('success', `已创建 ${batch.enqueued_count ?? 1} 项上传任务，正在队列中传输`)
    xferRefreshTick.value += 1
    void refreshTelemetry(true)
    selectNav('transfers')
  } catch (err) {
    if (!syncLockedOn423(err)) {
      showBanner('error', err instanceof Error ? err.message : '创建右键快速上传任务失败')
    }
  } finally {
    desktopUploadBusy.value = false
  }
}

async function refreshPerfTuning() {
  if (vaultLocked.value) return
  try {
    const res = await api.getPerfTuning()
    mediaBufferProfile.value = res.media_buffer_profile || 'balanced'
    mediaYieldActive.value = Boolean(res.media_stream_active && res.media_yield_enabled)
  } catch {
    // 忽略非解锁态或旧接口暂未就绪
  }
}

function handlePerfTuningChanged(tuning: PerfTuningDTO) {
  mediaBufferProfile.value = tuning.media_buffer_profile || 'balanced'
  mediaYieldActive.value = Boolean(tuning.media_stream_active && tuning.media_yield_enabled)
}

async function handleClearPerfCacheFromPalette() {
  try {
    const res = await api.clearPerfCache()
    showBanner('success', `已释放 ${formatByteSize(res.cleared_bytes)} 媒体与分块内存缓存`)
    void refreshPerfTuning()
  } catch (err) {
    if (!syncLockedOn423(err)) {
      showBanner('error', err instanceof Error ? err.message : '释放内存缓存失败')
    }
  }
}

async function handleBatchMount(action: 'mount_all' | 'unmount_all') {
  if (batchMountBusy.value || vaultLocked.value) return
  batchMountBusy.value = true
  try {
    const res = await api.batchMountDrives({ action })
    await loadAll()
    if (action === 'mount_all') {
      if (res.failed > 0) {
        showBanner('warn', `批量挂载完成：成功 ${res.succeeded}、跳过 ${res.skipped}、失败 ${res.failed}`)
      } else {
        showBanner('success', `已挂载 ${res.succeeded} 个网盘${res.skipped > 0 ? `（跳过 ${res.skipped}）` : ''}`)
      }
    } else {
      showBanner('info', `已安全断开 ${res.succeeded} 个盘符`)
    }
  } catch (err) {
    if (!syncLockedOn423(err)) {
      showBanner('error', err instanceof Error ? err.message : '批量挂载操作失败')
    }
  } finally {
    batchMountBusy.value = false
  }
}

async function openDriveExplorerFromStatusBar(drv: DriveEntityDTO) {
  if (window.RockPanDesktop?.openDriveLetter && drv.letter) {
    try {
      await window.RockPanDesktop.openDriveLetter(drv.letter)
      return
    } catch {
      // 回落后端 revealMount
    }
  }
  const m = mounts.value.find((it) => it.account_id === drv.id)
  if (m) {
    try {
      await api.revealMount(m.id)
    } catch (err) {
      showBanner('error', err instanceof Error ? err.message : '打开挂载盘符失败')
    }
  } else {
    handleSelectDrive(drv.id)
  }
}

async function toggleAlwaysOnTop() {
  if (!window.RockPanDesktop?.setAlwaysOnTop) return
  try {
    const st = await window.RockPanDesktop.setAlwaysOnTop(!alwaysOnTop.value)
    applyDesktopHostState(st)
    showBanner('info', st.always_on_top ? '已开启主窗口始终置顶' : '已取消主窗口置顶')
  } catch (err) {
    showBanner('error', err instanceof Error ? err.message : '切换置顶失败')
  }
}

async function toggleExplorerContextMenu() {
  if (!window.RockPanDesktop?.setExplorerContextMenu) return
  try {
    const st = await window.RockPanDesktop.setExplorerContextMenu(!explorerContextMenu.value)
    applyDesktopHostState(st)
    showBanner(
      'success',
      st.explorer_context_menu
        ? '已注册资源管理器右键「使用 RockPan 上传」'
        : '已移除资源管理器右键上传菜单'
    )
  } catch (err) {
    showBanner('error', err instanceof Error ? err.message : '更新资源管理器右键菜单失败')
  }
}

async function handleOpenDataDir() {
  try {
    await window.RockPanDesktop?.openDataDir?.()
  } catch (err) {
    showBanner('error', err instanceof Error ? err.message : '打开本地数据目录失败')
  }
}

function toggleDensity() {
  density.value = density.value === 'compact' ? 'comfortable' : 'compact'
  showBanner('info', density.value === 'compact' ? '已切换为紧凑高密度视图' : '已切换为标准舒适视图')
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

async function toggleAutoStart() {
  if (!window.RockPanDesktop?.setAutoStart) return
  try {
    const st = await window.RockPanDesktop.setAutoStart(!autoStart.value)
    applyDesktopHostState(st)
    showBanner(
      'info',
      st.auto_start ? '已开启开机自动启动（登录静默驻留托盘）' : '已关闭开机自动启动'
    )
  } catch (err) {
    showBanner('error', err instanceof Error ? err.message : '保存开机自启设置失败')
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
  return tag === 'INPUT' || tag === 'TEXTAREA' || tag === 'SELECT' || Boolean(el.isContentEditable)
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
  localUploads.clearAllTasks()
  drives.value = []
  accounts.value = []
  mounts.value = []
  tempMounts.value = []
  liveTasks.value = []
  xferSummary.value = null
  activeTransfersCount.value = 0
  probeSummary.value = null
  workspaceTabs.resetAll()
  workspaceClipboard.value = null
  driveTree.clearAll()
  quickAccess.clearLocal()
  vfsAllowDelete.value = false
  mobileSelectionActive.value = false
  initialDefaultLocationApplied = false
  insp.closeInspector()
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
    const res = await api.healAllDrives()
    probeSummary.value = res
    await loadAll()
    const soon = res.expiring_soon_count ?? 0
    if (res.alert_count === 0 && soon === 0) {
      showBanner('success', '已完成连接池重置与全盘巡检，全部网盘运行正常')
    } else if (res.alert_count === 0) {
      showBanner('warn', `连接正常，另有 ${soon} 个网盘凭据即将到期，建议提前续期`)
    } else {
      showBanner('warn', `巡检完成：仍有 ${res.alert_count} 个账号异常${soon > 0 ? `，${soon} 个即将到期` : ''}`)
    }
  } catch (err) {
    if (!syncLockedOn423(err)) {
      showBanner('error', err instanceof Error ? err.message : '执行断线自愈巡检失败')
    }
  } finally {
    probeRunning.value = false
  }
}

async function handleHealDrive(accountId: string) {
  if (!accountId || healingDriveId.value) return
  healingDriveId.value = accountId
  try {
    const res = await api.healDrive(accountId)
    await Promise.all([loadProbesSummary(), loadAll()])
    if (res.ok && !res.need_relogin) {
      showBanner('success', res.message || '自愈重连成功')
    } else if (res.need_relogin) {
      showBanner('warn', res.message || '凭据已过期，请重新登录')
    } else {
      showBanner('warn', res.message || '上游网络仍不稳定，请稍后重试')
    }
  } catch (err) {
    if (!syncLockedOn423(err)) {
      showBanner('error', err instanceof Error ? err.message : '执行单盘自愈失败')
    }
  } finally {
    healingDriveId.value = ''
  }
}

function handleFixAlertedDrive() {
  const first = probeWarnings.value[0]
  if (first?.account_id) {
    openDriveSettings(first.account_id)
  }
}

async function loadAll() {
  if (vaultLocked.value) return
  loading.value = true
  try {
    const [drvRes, accRes, mntRes, shareRes, pfRes, devRes, vfsSetRes] = await Promise.all([
      api.listDrives(),
      api.listAccounts(),
      api.listMounts(),
      api.getShareSettings().catch(() => ({ direct_link_opt_in: false, temp_mounts: [] })),
      api.getPreflight().catch(() => null),
      api.getDeveloperMode().catch(() => ({ enabled: false })),
      api.getVFSSettings().catch(() => ({ allow_delete: false }))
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
    vfsAllowDelete.value = Boolean(vfsSetRes.allow_delete)

    workspaceTabs.reconcileDrives(drives.value)

    if (!initialDefaultLocationApplied) {
      initialDefaultLocationApplied = true
      const defLoc = drvRes.default_location
      const curTab = workspaceTabs.focusedTab.value
      if (
        defLoc?.kind === 'drive' &&
        defLoc.drive_id &&
        drives.value.some((d) => d.id === defLoc.drive_id) &&
        workspaceTabs.tabs.value.length === 1 &&
        curTab.location.kind === 'root' &&
        !workspaceTabs.canGoBack(curTab.id)
      ) {
        workspaceTabs.setInitialLocation({
          kind: 'drive',
          driveId: defLoc.drive_id,
          path: defLoc.path || '/'
        })
      }
    }

    void quickAccess.refresh()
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
    void refreshPerfTuning()
    void consumePendingDesktopUploads()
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

function handleAndroidBack(): boolean {
  const ev = new CustomEvent('rockpan:back', { cancelable: true })
  window.dispatchEvent(ev)
  if (ev.defaultPrevented) {
    return true
  }
  if (insp.inspectorDeleteConfirmTask.value) {
    insp.inspectorDeleteConfirmTask.value = null
    return true
  }
  if (insp.inspectorOpen.value) {
    insp.closeInspector()
    return true
  }
  if (drawerOpen.value) {
    drawerOpen.value = false
    return true
  }
  if (addDriveOpen.value) {
    addDriveOpen.value = false
    return true
  }
  if (driveSettingsOpen.value) {
    driveSettingsOpen.value = false
    return true
  }
  if (commandPaletteOpen.value) {
    commandPaletteOpen.value = false
    return true
  }
  if (activeNav.value !== 'drives') {
    selectNav('drives')
    return true
  }
  const tab = workspaceTabs.focusedTab.value
  if (tab && workspaceTabs.canGoUp(tab.id)) {
    workspaceTabs.goUpTab(tab.id)
    return true
  }
  if (tab && tab.location.kind === 'drive') {
    workspaceTabs.navigateFocused({ kind: 'root' })
    return true
  }
  return false
}

function handleGlobalKeydown(ev: KeyboardEvent) {
  if (vaultLocked.value) return
  const ctrlOrMeta = ev.ctrlKey || ev.metaKey
  const key = ev.key.toLowerCase()

  if (ctrlOrMeta && !ev.altKey && key === 'k') {
    ev.preventDefault()
    commandPaletteOpen.value = !commandPaletteOpen.value
    return
  }
  if (ctrlOrMeta && !ev.altKey && ev.key === ',') {
    ev.preventDefault()
    selectNav('settings')
    return
  }
  if (ev.altKey && !ctrlOrMeta && desktopBridgeReady.value && key === 'm') {
    ev.preventDefault()
    void toggleMiniMode(!miniMode.value)
    return
  }
  if (ev.altKey && !ctrlOrMeta && desktopBridgeReady.value && key === 't') {
    ev.preventDefault()
    void toggleAlwaysOnTop()
    return
  }
  if (isEditableTarget(ev.target)) return

  if (ev.altKey && !ctrlOrMeta && !ev.shiftKey && ev.key === '0') {
    ev.preventDefault()
    handleSelectRoot()
    return
  }
  if (ev.altKey && !ctrlOrMeta && /^[1-9]$/.test(ev.key)) {
    const idx = Number(ev.key) - 1
    const regulars = drives.value.filter((d) => !d.is_temp_share)
    const target = regulars[idx]
    if (target) {
      ev.preventDefault()
      if (ev.shiftKey) {
        handleOpenDriveInNewTab(target.id)
      } else {
        handleSelectDrive(target.id)
      }
      return
    }
  }
  if (ctrlOrMeta && !ev.altKey && !ev.shiftKey && key === 'b' && layoutMode.value === 'desktop') {
    ev.preventDefault()
    sidebarCollapsed.value = !sidebarCollapsed.value
    return
  }
  if (ctrlOrMeta && !ev.altKey && !ev.shiftKey) {
    const navMap: Record<string, NavKey> = {
      '1': 'drives',
      '2': 'transfers',
      '3': 'share',
      '4': 'dedupe',
      '5': 'settings'
    }
    const targetNav = navMap[ev.key]
    if (targetNav) {
      ev.preventDefault()
      selectNav(targetNav)
    }
  }
}

onMounted(() => {
  window.__rockpanHandleBack = handleAndroidBack
  coarseMql = window.matchMedia('(pointer: coarse)')
  coarseMql.addEventListener?.('change', handleViewportUpdate)
  darkMql?.addEventListener?.('change', handleSystemDarkChange)
  window.addEventListener('resize', handleViewportUpdate)
  window.addEventListener('paste', handleGlobalPaste)
  window.addEventListener('keydown', handleGlobalKeydown)
  window.addEventListener('rockpan:desktop-state', handleDesktopStateEvent)
  window.addEventListener('rockpan:desktop-navigate', handleDesktopNavigateEvent)
  window.addEventListener('rockpan:desktop-drives-changed', handleDesktopDrivesChangedEvent)
  window.addEventListener('rockpan:desktop-action', handleDesktopActionEvent)
  window.addEventListener('rockpan:desktop-upload-paths', handleDesktopUploadPathsEvent)

  if (window.RockPanDesktop) {
    void window.RockPanDesktop.getState()
      .then((st) => {
        applyDesktopHostState(st)
        const effectiveDark =
          theme.value === 'dark' || (theme.value === 'system' && Boolean(darkMql?.matches))
        syncDesktopTheme(effectiveDark)
        if (!vaultLocked.value) {
          void consumePendingDesktopUploads()
        }
      })
      .catch(() => {})
  }
  if (new URLSearchParams(window.location.search).has('pair_uri')) {
    activeNav.value = 'settings'
  }
  unsubscribeLocalNotify = localUploads.subscribeNotify((tone, msg) => showBanner(tone, msg))
  void refreshPerfTuning()
  unsubscribeLocalDirty = localUploads.subscribeDriveDirDirty((driveId, affectedDirs) => {
    const uniqueDirs = Array.from(new Set(affectedDirs))
    for (const dir of uniqueDirs) {
      if (driveTree.hasLoaded(driveId, dir)) {
        void driveTree.invalidatePath(driveId, dir)
      }
      const idx = dir.lastIndexOf('/')
      const parent = idx > 0 ? dir.slice(0, idx) : '/'
      if (parent !== dir && driveTree.hasLoaded(driveId, parent)) {
        void driveTree.invalidatePath(driveId, parent)
      }
    }
  })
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
  if (window.__rockpanHandleBack === handleAndroidBack) {
    delete window.__rockpanHandleBack
  }
  coarseMql?.removeEventListener?.('change', handleViewportUpdate)
  darkMql?.removeEventListener?.('change', handleSystemDarkChange)
  window.removeEventListener('resize', handleViewportUpdate)
  window.removeEventListener('paste', handleGlobalPaste)
  window.removeEventListener('keydown', handleGlobalKeydown)
  window.removeEventListener('rockpan:desktop-state', handleDesktopStateEvent)
  window.removeEventListener('rockpan:desktop-navigate', handleDesktopNavigateEvent)
  window.removeEventListener('rockpan:desktop-drives-changed', handleDesktopDrivesChangedEvent)
  window.removeEventListener('rockpan:desktop-action', handleDesktopActionEvent)
  window.removeEventListener('rockpan:desktop-upload-paths', handleDesktopUploadPathsEvent)
  unsubscribeLocalNotify?.()
  unsubscribeLocalNotify = null
  unsubscribeLocalDirty?.()
  unsubscribeLocalDirty = null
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
  <!-- Vault 主密码双因子锁定遮罩 -->
  <div v-if="vaultLocked" class="rp-lock-screen" role="main" aria-label="保险箱解锁">
    <form class="rp-lock-card" @submit.prevent="handleUnlockSubmit">
      <div class="rp-lock-card__badge" aria-hidden="true">
        <Lock :size="24" :stroke-width="1.6" />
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
        <span class="rp-mini-dot" :class="totalActiveTransfersCount > 0 ? 'rp-mini-dot--active' : ''" />
        <span>RockPan</span>
        <span class="rp-version-pill rp-tabular">{{ displayVersion }}</span>
        <span v-if="totalActiveTransfersCount > 0" class="rp-mini-badge rp-tabular">
          {{ totalActiveTransfersCount }} 项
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
        <span class="rp-mini-metric__val rp-tabular">{{ formatRate(combinedXferSummary.total_download_bps) }}</span>
      </div>
      <div class="rp-mini-metric">
        <span class="rp-mini-metric__label">上传</span>
        <span class="rp-mini-metric__val rp-tabular">{{ formatRate(combinedXferSummary.total_upload_bps) }}</span>
      </div>
    </div>

    <p class="rp-mini-hint">
      {{ pillToast?.message || '拖放文件极速上传 · Ctrl+V 粘贴分享二维码' }}
    </p>

    <RpDropZone
      :accounts="accounts"
      :mounts="mounts"
      :drives="drives"
      @share-detected="triggerIncomingShare"
      @uploaded="handleDropUploaded"
      @notify="showBanner"
    />
  </div>

  <!-- 主界面：桌面/平板上下结构（上：侧栏+主工作区；下：全宽全局状态栏） / 手机底栏 -->
  <div v-else class="rp-app-frame">
    <div class="rp-shell" :class="`rp-shell--${layoutMode}`">
      <RpSidebar
        v-if="layoutMode !== 'phone'"
        :active="activeNav"
        :drives="drives"
        :location="workspaceLocation"
        :tree="driveTree"
        :active-transfers-count="totalActiveTransfersCount"
        :collapsed="sidebarCollapsed"
      :drawer-mode="layoutMode === 'tablet'"
      :drawer-open="drawerOpen"
      :internal-drag="internalDragState"
      :favorites="quickAccess.favorites.value"
      :vault-protected="vaultProtected"
      :app-version="displayVersion"
      :app-commit="displayCommit"
      :probe-items="probeSummary?.items ?? []"
      :healing-drive-id="healingDriveId"
      :probe-running="probeRunning"
      @select="selectNav"
      @select-root="handleSelectRoot"
      @select-drive="handleSelectDrive"
      @open-drive-in-new-tab="handleOpenDriveInNewTab"
      @select-folder="handleSelectFolder"
      @select-quick-access="handleSelectQuickAccess"
      @remove-favorite="(it) => quickAccess.removeFavorite(it.drive_id, it.path)"
      @heal-drive="handleHealDrive"
      @relogin-drive="(drv) => openAddDrive(drv.driver)"
      @open-drive-settings="openDriveSettings"
      @add-drive="openAddDrive()"
      @open-storage-pools="openStoragePools('')"
      @toggle-collapse="sidebarCollapsed = !sidebarCollapsed"
      @close-drawer="drawerOpen = false"
      @lock-vault="handleLockVault"
      @drop-on-tree-target="handleSidebarDropOnTreeTarget"
      @drop-forbidden="(msg) => showBanner('warn', msg)"
    />

    <div class="rp-stage">
      <header v-if="showTabletToolbar" class="rp-toolbar">
        <div class="rp-toolbar__left">
          <button
            type="button"
            class="rp-toolbar__icon-btn"
            aria-label="打开网盘导航侧栏"
            @click="drawerOpen = true"
          >
            <Menu :size="18" :stroke-width="1.6" />
          </button>
          <span class="rp-toolbar__title">{{ currentLargeTitle }}</span>
          <span class="rp-version-pill rp-tabular" aria-label="当前版本">{{ displayVersion }}</span>
        </div>

        <div class="rp-toolbar__center">
          <RpStatusPill
            :toast="pillToast"
            :summary="combinedXferSummary"
            :active-count="totalActiveTransfersCount"
            @open-transfers="selectNav('transfers')"
            @dismiss-toast="pillToast = null"
          />
        </div>

        <div class="rp-toolbar__right" aria-hidden="true" />
      </header>

      <div
        v-if="layoutMode !== 'phone' && !showTabletToolbar && pillToast && pillToast.message"
        class="rp-floating-toast"
        role="status"
        aria-live="polite"
      >
        <RpStatusPill
          :toast="pillToast"
          :summary="combinedXferSummary"
          :active-count="totalActiveTransfersCount"
          @open-transfers="selectNav('transfers')"
          @dismiss-toast="pillToast = null"
        />
      </div>

      <header
        v-if="layoutMode === 'phone' && !hasOwnPhoneHeader"
        class="rp-mobile-nav"
        :class="{ 'rp-mobile-nav--compact': mainScrolled }"
      >
        <span class="rp-mobile-nav__compact-title">{{ currentLargeTitle }}</span>
      </header>

      <div
        v-if="layoutMode === 'phone' && pillToast && pillToast.message"
        class="rp-mobile-toast"
        role="status"
        aria-live="polite"
      >
        <RpStatusPill
          :toast="pillToast"
          :summary="combinedXferSummary"
          :active-count="totalActiveTransfersCount"
          @open-transfers="selectNav('transfers')"
          @dismiss-toast="pillToast = null"
        />
      </div>

      <div class="rp-workspace">
        <main
          ref="mainEl"
          class="rp-main"
          :class="{
            'rp-main--workspace': isDriveWorkspace && layoutMode !== 'phone',
            'rp-main--phone-workspace': hasOwnPhoneHeader
          }"
          @scroll.passive="handleMainScroll"
        >
          <div
            class="rp-container"
            :class="{
              'rp-container--workspace': isDriveWorkspace,
              'rp-container--phone-workspace': hasOwnPhoneHeader
            }"
          >
            <div
              v-if="layoutMode === 'phone' && !hasOwnPhoneHeader"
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

            <section
              v-if="probeWarnings.length > 0"
              class="rp-probe-alert"
              role="alert"
              aria-live="polite"
            >
              <div class="rp-probe-alert__head">
                <div class="rp-probe-alert__title-wrap">
                  <ShieldAlert :size="18" :stroke-width="1.6" class="rp-probe-alert__icon" />
                  <span class="rp-probe-alert__title">
                    {{
                      probeAlerts.length > 0
                        ? `账号健康预警（${probeAlerts.length} 个连接异常${(probeSummary?.expiring_soon_count ?? 0) > 0 ? ` · ${probeSummary?.expiring_soon_count} 个即将到期` : ''}）`
                        : `凭据到期提醒（${probeWarnings.length} 个网盘建议提前续期）`
                    }}
                  </span>
                </div>
                <div class="rp-probe-alert__actions">
                  <button
                    type="button"
                    class="rp-btn rp-btn--secondary rp-btn--sm"
                    :disabled="probeRunning"
                    @click="handleRunProbesFromBanner"
                  >
                    <RefreshCw :size="14" :stroke-width="1.6" />
                    <span>{{ probeRunning ? '自愈巡检中…' : '全盘自愈巡检' }}</span>
                  </button>
                  <button
                    type="button"
                    class="rp-btn rp-btn--ghost rp-btn--sm"
                    @click="handleFixAlertedDrive"
                  >
                    <SlidersHorizontal :size="14" :stroke-width="1.6" />
                    <span>检查网盘设置</span>
                  </button>
                </div>
              </div>
              <div class="rp-probe-alert__list">
                <div
                  v-for="item in probeWarnings"
                  :key="item.account_id"
                  class="rp-probe-alert__item"
                >
                  <div class="rp-probe-alert__item-top">
                    <span class="rp-probe-alert__acc">{{ item.label || item.driver }}</span>
                    <div class="rp-probe-alert__item-ops">
                      <span class="rp-badge rp-badge--warn">
                        {{ item.advice?.title || item.credential_warning }}
                      </span>
                      <button
                        type="button"
                        class="rp-btn rp-btn--secondary rp-btn--sm"
                        :disabled="healingDriveId === item.account_id || probeRunning"
                        @click="handleHealDrive(item.account_id)"
                      >
                        <span>{{ healingDriveId === item.account_id ? '自愈中…' : '一键自愈' }}</span>
                      </button>
                      <button
                        v-if="
                          item.advice?.action === 'relogin' ||
                          item.credential_health === 'expiring_soon' ||
                          item.credential_health === 'expired'
                        "
                        type="button"
                        class="rp-btn rp-btn--primary rp-btn--sm"
                        @click="openAddDrive(item.driver)"
                      >
                        <span>去续期 / 重登</span>
                      </button>
                    </div>
                  </div>
                  <p
                    v-if="item.credential_warning && item.credential_warning !== item.advice?.title"
                    class="rp-probe-alert__cred-tip"
                  >
                    {{ item.credential_warning }}
                  </p>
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
              :tabs="workspaceTabs"
              :tree="driveTree"
              :quick-access="quickAccess"
              :mounts="mounts"
              :temp-mounts="tempMounts"
              :mount-issue-hint="mountIssueHint"
              :gateway-addr="preflight?.gateway_addr ?? '127.0.0.1:8730'"
              :layout-mode="layoutMode"
              :loading-drives="loading"
              :batch-mount-busy="batchMountBusy"
              :media-buffer-profile="mediaBufferProfile"
              :app-version="displayVersion"
              :clipboard="workspaceClipboard"
              :internal-drag="internalDragState"
              @open-add-drive="openAddDrive"
              @open-drive-settings="openDriveSettings"
              @open-dedupe="selectNav('dedupe')"
              @mount-all="handleBatchMount('mount_all')"
              @unmount-all="handleBatchMount('unmount_all')"
              @mobile-selection-change="(v) => (mobileSelectionActive = v)"
              @open-drawer="drawerOpen = true"
              @reload="loadAll"
              @pool-created="handlePoolCreated"
              @select-file="insp.handleSelectFile"
              @open-properties="insp.handleOpenProperties"
              @update:clipboard="(v) => (workspaceClipboard = v)"
              @internal-drag-change="(p) => (internalDragState = p)"
              @navigate-transfers="selectNav('transfers')"
              @cloud-enqueued="handleCloudXferEnqueued"
              @notify="showBanner"
            />
            <TransfersBackupView
              v-else-if="activeNav === 'transfers'"
              :drives="drives"
              :accounts="accounts"
              :mounts="mounts"
              :selected-task-id="insp.inspectedTask.value?.id ?? null"
              :selected-local-task-id="insp.inspectedLocalUpload.value?.id ?? null"
              :refresh-tick="xferRefreshTick"
              :layout-mode="layoutMode"
              @notify="showBanner"
              @active-count="(n) => (activeTransfersCount = n)"
              @telemetry="handleTelemetryUpdate"
              @select-task="insp.handleSelectTask"
              @select-local-task="insp.handleSelectLocalUpload"
              @task-deleted="insp.handleTaskDeleted"
              @local-task-removed="insp.handleLocalUploadRemoved"
              @open-drive-dir="handleOpenDriveDirFromTransfer"
            />
            <ShareView
              v-else-if="activeNav === 'share'"
              :drives="drives"
              :accounts="accounts"
              :mounts="mounts"
              :free-letters="freeLetters"
              :incoming-share="incomingShare"
              :layout-mode="layoutMode"
              @consume-incoming-share="handleConsumeIncomingShare"
              @open-temp-drive="handleOpenTempDrive"
              @reload="loadAll"
              @notify="showBanner"
            />
            <DedupeCleanupView
              v-else-if="activeNav === 'dedupe'"
              :drives="drives"
              :allow-delete="vfsAllowDelete"
              @notify="showBanner"
              @jump-to-file="handleSelectQuickAccess"
              @open-security-settings="handleOpenSecuritySettings"
              @cleaned="loadAll"
            />
            <SettingsView
              v-else
              v-model:theme="theme"
              v-model:density="density"
              :gateway-addr="preflight?.gateway_addr ?? '127.0.0.1:8730'"
              :vault-status="vaultStatus"
              :preflight="preflight"
              :preflight-loading="loading"
              :probe-summary="probeSummary"
              :probe-running="probeRunning"
              :desktop-bridge-ready="desktopBridgeReady"
              :minimize-to-tray="minimizeToTray"
              :auto-start="autoStart"
              :always-on-top="alwaysOnTop"
              :explorer-context-menu="explorerContextMenu"
              :developer-mode="developerMode"
              :initial-group="settingsInitialGroup"
              :initial-group-tick="settingsInitialGroupTick"
              :app-version="displayVersion"
              :app-commit="displayCommit"
              :layout-mode="layoutMode"
              @update:developer-mode="(v) => (developerMode = v)"
              @toggle-minimize-to-tray="toggleMinimizeToTray"
              @toggle-auto-start="toggleAutoStart"
              @toggle-always-on-top="toggleAlwaysOnTop"
              @toggle-explorer-context-menu="toggleExplorerContextMenu"
              @open-data-dir="handleOpenDataDir"
              @perf-tuning-changed="handlePerfTuningChanged"
              @refresh-preflight="loadAll"
              @run-probes="handleRunProbesFromBanner"
              @notify="showBanner"
              @vault-changed="handleVaultChanged"
            />
          </div>
        </main>

        <!-- 按需右侧属性面板（默认收起，Alt+Enter / 点击属性滑出） -->
        <RpInspector
          :open="insp.inspectorOpen.value"
          :title="insp.inspectorTitle.value"
          :subtitle="insp.inspectorSubtitle.value"
          :badge="insp.inspectorBadge.value"
          :loading="insp.inspectedFileStatLoading.value"
          :wide-desktop="isWideDesktop"
          @close="insp.closeInspector"
        >
          <template v-if="insp.inspectedLocalUpload.value">
            <div class="rp-insp-grid">
              <div class="rp-insp-kv">
                <span class="rp-insp-kv__k">目标网盘</span>
                <span class="rp-insp-kv__v">{{ insp.inspectedLocalUpload.value.driveName }}</span>
              </div>
              <div class="rp-insp-kv">
                <span class="rp-insp-kv__k">目标目录</span>
                <span class="rp-insp-kv__v">{{ insp.inspectedLocalUpload.value.targetDir }}</span>
              </div>
              <div class="rp-insp-kv">
                <span class="rp-insp-kv__k">当前状态</span>
                <span class="rp-insp-kv__v">
                  {{ localUploadStatusLabel(insp.inspectedLocalUpload.value.status) }}
                </span>
              </div>
              <div class="rp-insp-kv">
                <span class="rp-insp-kv__k">阶段说明</span>
                <span class="rp-insp-kv__v">{{ insp.inspectedLocalUpload.value.stageText }}</span>
              </div>
              <div class="rp-insp-kv">
                <span class="rp-insp-kv__k">文件进度</span>
                <span class="rp-insp-kv__v rp-tabular">
                  {{ insp.inspectedLocalUpload.value.doneFiles }} /
                  {{ insp.inspectedLocalUpload.value.totalFiles }}
                  <template v-if="insp.inspectedLocalUpload.value.skippedFiles > 0">
                    （跳过 {{ insp.inspectedLocalUpload.value.skippedFiles }}）
                  </template>
                  <template v-if="insp.inspectedLocalUpload.value.failedFiles > 0">
                    （失败 {{ insp.inspectedLocalUpload.value.failedFiles }}）
                  </template>
                </span>
              </div>
              <div class="rp-insp-kv">
                <span class="rp-insp-kv__k">目录进度</span>
                <span class="rp-insp-kv__v rp-tabular">
                  {{ insp.inspectedLocalUpload.value.createdDirs }} /
                  {{ insp.inspectedLocalUpload.value.totalDirs }}
                  <template v-if="insp.inspectedLocalUpload.value.emptyDirs > 0">
                    （含 {{ insp.inspectedLocalUpload.value.emptyDirs }} 空）
                  </template>
                </span>
              </div>
              <div class="rp-insp-kv">
                <span class="rp-insp-kv__k">数据进度</span>
                <span class="rp-insp-kv__v rp-tabular">
                  {{ formatByteSize(insp.inspectedLocalUpload.value.doneBytes) }} /
                  {{ formatByteSize(insp.inspectedLocalUpload.value.totalBytes) }} ({{
                    computeLocalUploadPercent(insp.inspectedLocalUpload.value)
                  }}%)
                </span>
              </div>
              <div class="rp-insp-kv">
                <span class="rp-insp-kv__k">实时速率</span>
                <span class="rp-insp-kv__v rp-tabular">
                  {{ formatRate(insp.inspectedLocalUpload.value.speedBps) }}
                </span>
              </div>
              <div class="rp-insp-kv">
                <span class="rp-insp-kv__k">预计剩余</span>
                <span class="rp-insp-kv__v rp-tabular">
                  {{ formatETA(insp.inspectedLocalUpload.value.etaSec) }}
                </span>
              </div>
            </div>
            <div v-if="insp.inspectedLocalUpload.value.currentFile" class="rp-insp-path">
              <div class="rp-insp-path__label">当前条目</div>
              <div class="rp-insp-path__val">{{ insp.inspectedLocalUpload.value.currentFile }}</div>
            </div>
            <div v-if="insp.inspectedLocalUpload.value.errMsg" class="rp-insp-err">
              {{ insp.inspectedLocalUpload.value.errMsg }}
            </div>
          </template>

          <template v-else-if="insp.inspectedTask.value">
            <div class="rp-insp-grid">
              <div
                v-if="
                  insp.inspectedTask.value.direction === 'cloud_copy' ||
                  insp.inspectedTask.value.direction === 'cloud_move'
                "
                class="rp-insp-kv"
              >
                <span class="rp-insp-kv__k">迁移类型</span>
                <span class="rp-insp-kv__v">
                  {{ insp.inspectedTask.value.direction === 'cloud_move' ? '跨盘移动' : '跨盘复制' }}
                </span>
              </div>
              <div v-else class="rp-insp-kv">
                <span class="rp-insp-kv__k">所属网盘</span>
                <span class="rp-insp-kv__v">{{ insp.inspectedTaskDriveName.value }}</span>
              </div>
              <div class="rp-insp-kv">
                <span class="rp-insp-kv__k">当前状态</span>
                <span class="rp-insp-kv__v">{{ taskStatusLabel(insp.inspectedTask.value.status) }}</span>
              </div>
              <div
                v-if="
                  insp.inspectedTask.value.direction === 'cloud_copy' ||
                  insp.inspectedTask.value.direction === 'cloud_move'
                "
                class="rp-insp-kv"
              >
                <span class="rp-insp-kv__k">执行阶段</span>
                <span class="rp-insp-kv__v">{{ taskStageLabel(insp.inspectedTask.value.stage) }}</span>
              </div>
              <div
                v-if="
                  insp.inspectedTask.value.direction === 'cloud_copy' ||
                  insp.inspectedTask.value.direction === 'cloud_move'
                "
                class="rp-insp-kv"
              >
                <span class="rp-insp-kv__k">冲突策略</span>
                <span class="rp-insp-kv__v">
                  {{ cloudConflictLabel(insp.inspectedTask.value.conflict_policy) }}
                </span>
              </div>
              <div class="rp-insp-kv">
                <span class="rp-insp-kv__k">传输进度</span>
                <span class="rp-insp-kv__v rp-tabular">
                  {{ formatByteSize(insp.inspectedTask.value.done_bytes) }} /
                  {{ formatByteSize(insp.inspectedTask.value.total_bytes) }} ({{
                    taskPercent(insp.inspectedTask.value)
                  }}%)
                </span>
              </div>
              <div class="rp-insp-kv">
                <span class="rp-insp-kv__k">实时速率</span>
                <span class="rp-insp-kv__v rp-tabular">
                  {{ formatRate(insp.inspectedTask.value.speed_bps) }}
                </span>
              </div>
              <div class="rp-insp-kv">
                <span class="rp-insp-kv__k">预计剩余</span>
                <span class="rp-insp-kv__v rp-tabular">
                  {{ formatETA(insp.inspectedTask.value.eta_sec) }}
                </span>
              </div>
              <div class="rp-insp-kv">
                <span class="rp-insp-kv__k">看门狗重连</span>
                <span class="rp-insp-kv__v rp-tabular">
                  {{ insp.inspectedTask.value.reconnects ?? 0 }} 次
                </span>
              </div>
              <div v-if="insp.inspectedTask.value.direction === 'download'" class="rp-insp-kv">
                <span class="rp-insp-kv__k">边下边播</span>
                <span class="rp-insp-kv__v">
                  {{
                    insp.inspectedTask.value.playable
                      ? '已就绪（可直接调用外部播放器）'
                      : insp.inspectedTask.value.sequential_play
                        ? '首尾预取缓冲中'
                        : '普通分片下载'
                  }}
                </span>
              </div>
            </div>

            <div
              v-if="insp.inspectedTask.value.src_vfs_path"
              class="rp-insp-path"
            >
              <div class="rp-insp-path__label">源云盘路径</div>
              <div class="rp-insp-path__val">
                {{ insp.inspectedTask.value.src_vfs_path }}
              </div>
            </div>
            <div class="rp-insp-path">
              <div class="rp-insp-path__label">
                {{
                  insp.inspectedTask.value.direction === 'cloud_copy' ||
                  insp.inspectedTask.value.direction === 'cloud_move'
                    ? '目标云盘路径'
                    : '云端文件名'
                }}
              </div>
              <div class="rp-insp-path__val">
                {{
                  insp.inspectedTask.value.direction === 'cloud_copy' ||
                  insp.inspectedTask.value.direction === 'cloud_move'
                    ? insp.inspectedTask.value.vfs_path
                    : insp.shortLeafName(insp.inspectedTask.value.vfs_path)
                }}
              </div>
            </div>
            <div v-if="insp.inspectedTask.value.local_path" class="rp-insp-path">
              <div class="rp-insp-path__label">
                {{
                  insp.inspectedTask.value.direction === 'cloud_copy' ||
                  insp.inspectedTask.value.direction === 'cloud_move'
                    ? '本地暂存路径'
                    : '本地文件位置'
                }}
              </div>
              <div class="rp-insp-path__val">{{ insp.inspectedTask.value.local_path }}</div>
            </div>
            <div v-if="insp.inspectedTask.value.err_msg" class="rp-insp-err">
              {{ insp.inspectedTask.value.err_msg }}
            </div>
          </template>

          <template v-else-if="insp.inspectedFile.value">
            <div class="rp-insp-file-hero">
              <Folder
                v-if="insp.inspectedFile.value.entry.is_dir"
                :size="34"
                :stroke-width="1.5"
                class="rp-insp-file-icon"
              />
              <FileIcon v-else :size="34" :stroke-width="1.5" class="rp-insp-file-icon" />
            </div>

            <div
              v-if="insp.inspectedFile.value && (insp.inspectedFileStat.value?.permissions?.read_only_reason || insp.inspectedFileDrive.value?.permissions?.read_only_reason)"
              class="rp-insp-ro-banner"
              role="note"
            >
              <ShieldAlert :size="16" :stroke-width="1.6" class="rp-insp-ro-icon" />
              <span>
                {{
                  insp.inspectedFileStat.value?.permissions?.read_only_reason ||
                  insp.inspectedFileDrive.value?.permissions?.read_only_reason
                }}
              </span>
            </div>

            <div class="rp-insp-grid">
              <div class="rp-insp-kv">
                <span class="rp-insp-kv__k">所属网盘</span>
                <span class="rp-insp-kv__v">
                  {{
                    insp.inspectedFileStat.value?.drive_name ||
                    insp.inspectedFileDrive.value?.name ||
                    '--'
                  }}
                </span>
              </div>
              <div v-if="insp.inspectedFileDrive.value?.volume_name" class="rp-insp-kv">
                <span class="rp-insp-kv__k">挂载盘名</span>
                <span class="rp-insp-kv__v">{{ insp.inspectedFileDrive.value.volume_name }}</span>
              </div>
              <div class="rp-insp-kv">
                <span class="rp-insp-kv__k">类型</span>
                <span class="rp-insp-kv__v">
                  {{
                    insp.inspectedFile.value.entry.is_dir
                      ? '文件夹'
                      : insp.inspectedFile.value.entry.category
                  }}
                </span>
              </div>
              <div v-if="!insp.inspectedFile.value.entry.is_dir" class="rp-insp-kv">
                <span class="rp-insp-kv__k">大小</span>
                <span class="rp-insp-kv__v rp-tabular">
                  {{
                    formatByteSize(
                      insp.inspectedFileStat.value?.size ?? insp.inspectedFile.value.entry.size
                    )
                  }}
                  <span class="rp-insp-bytes">
                    ({{
                      (
                        insp.inspectedFileStat.value?.size ?? insp.inspectedFile.value.entry.size
                      ).toLocaleString()
                    }}
                    B)
                  </span>
                </span>
              </div>
              <template v-else>
                <div class="rp-insp-kv">
                  <span class="rp-insp-kv__k">包含项目</span>
                  <span class="rp-insp-kv__v rp-tabular">
                    <template v-if="insp.inspectedFileStat.value">
                      {{ insp.inspectedFileStat.value.item_count ?? 0 }} 项（{{
                        insp.inspectedFileStat.value.folder_count ?? 0
                      }}
                      文件夹 / {{ insp.inspectedFileStat.value.file_count ?? 0 }} 文件）
                    </template>
                    <template v-else>
                      {{ insp.inspectedFileStatLoading.value ? '查询中…' : '--' }}
                    </template>
                  </span>
                </div>
                <div v-if="insp.inspectedFileStat.value?.deep_computed" class="rp-insp-kv">
                  <span class="rp-insp-kv__k">递归总大小</span>
                  <span class="rp-insp-kv__v rp-tabular">
                    {{ formatByteSize(insp.inspectedFileStat.value.total_size ?? 0) }}
                  </span>
                </div>
              </template>
              <div class="rp-insp-kv">
                <span class="rp-insp-kv__k">修改时间</span>
                <span class="rp-insp-kv__v rp-tabular">
                  {{
                    formatTimestampSec(
                      insp.inspectedFileStat.value?.mod_time ??
                        insp.inspectedFile.value.entry.mod_time
                    )
                  }}
                </span>
              </div>
              <div class="rp-insp-kv">
                <span class="rp-insp-kv__k">安全状态</span>
                <span class="rp-insp-kv__v">
                  {{
                    insp.inspectedFileStat.value?.in_crypt_scope ||
                    insp.inspectedFile.value.entry.in_crypt_scope
                      ? '私密保险箱加密'
                      : '标准透明访问'
                  }}
                </span>
              </div>
            </div>

            <button
              v-if="insp.inspectedFile.value.entry.is_dir && !insp.inspectedFileStat.value?.deep_computed"
              type="button"
              class="rp-btn rp-btn--secondary rp-insp-deep-btn"
              :disabled="insp.inspectedFileDeepBusy.value || insp.inspectedFileStatLoading.value"
              @click="insp.loadInspectedFileStat(true)"
            >
              <RefreshCw
                :size="15"
                :stroke-width="1.6"
                :class="{ 'rp-insp-spin': insp.inspectedFileDeepBusy.value }"
              />
              <span>
                {{ insp.inspectedFileDeepBusy.value ? '正在统计子目录…' : '统计目录大小与项目数' }}
              </span>
            </button>

            <div class="rp-insp-path">
              <div class="rp-insp-path__label">网盘内路径</div>
              <div class="rp-insp-path__val">
                {{ insp.inspectedFileStat.value?.path || insp.inspectedFile.value.entry.path }}
              </div>
            </div>
            <div
              v-if="insp.inspectedFileStat.value?.hash || insp.inspectedFile.value.entry.hash"
              class="rp-insp-path"
            >
              <div class="rp-insp-path__label">内容摘要指纹</div>
              <div class="rp-insp-path__val">
                {{ insp.inspectedFileStat.value?.hash || insp.inspectedFile.value.entry.hash }}
              </div>
            </div>

            <div v-if="insp.inspectedPermissionItems.value.length > 0" class="rp-insp-perms">
              <div class="rp-insp-perms__title">实时操作权限明细</div>
              <div class="rp-insp-perms__grid">
                <div
                  v-for="perm in insp.inspectedPermissionItems.value"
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

            <div v-if="insp.inspectedFileStatError.value" class="rp-insp-err">
              {{ insp.inspectedFileStatError.value }}
            </div>
          </template>

          <template #footer>
            <template v-if="insp.inspectedLocalUpload.value">
              <button
                type="button"
                class="rp-btn rp-btn--secondary"
                @click="
                  handleOpenDriveDirFromTransfer({
                    driveId: insp.inspectedLocalUpload.value.driveId,
                    path: insp.inspectedLocalUpload.value.targetDir
                  })
                "
              >
                <Folder :size="15" :stroke-width="1.6" />
                <span>打开目标目录</span>
              </button>
              <button
                v-if="
                  insp.inspectedLocalUpload.value.status === 'scanning' ||
                  insp.inspectedLocalUpload.value.status === 'uploading'
                "
                type="button"
                class="rp-btn rp-btn--ghost"
                @click="localUploads.pauseTask(insp.inspectedLocalUpload.value.id)"
              >
                <Pause :size="15" :stroke-width="1.6" />
                <span>暂停</span>
              </button>
              <button
                v-else-if="insp.inspectedLocalUpload.value.status === 'paused'"
                type="button"
                class="rp-btn rp-btn--primary"
                @click="localUploads.resumeTask(insp.inspectedLocalUpload.value.id)"
              >
                <Play :size="15" :stroke-width="1.6" />
                <span>继续</span>
              </button>
              <button
                v-else-if="
                  insp.inspectedLocalUpload.value.status === 'partial_failed' ||
                  insp.inspectedLocalUpload.value.status === 'failed'
                "
                type="button"
                class="rp-btn rp-btn--primary"
                @click="localUploads.retryFailedTask(insp.inspectedLocalUpload.value.id)"
              >
                <RefreshCw :size="15" :stroke-width="1.6" />
                <span>重试失败项</span>
              </button>
              <button
                type="button"
                class="rp-btn rp-btn--danger-text"
                @click="
                  () => {
                    const lu = insp.inspectedLocalUpload.value
                    if (!lu) return
                    if (lu.status === 'scanning' || lu.status === 'uploading') {
                      localUploads.cancelTask(lu.id)
                    } else {
                      localUploads.removeTask(lu.id)
                      insp.handleLocalUploadRemoved(lu.id)
                    }
                  }
                "
              >
                <Trash2 :size="15" :stroke-width="1.5" />
                <span>{{
                  insp.inspectedLocalUpload.value.status === 'scanning' ||
                  insp.inspectedLocalUpload.value.status === 'uploading'
                    ? '取消'
                    : '移除'
                }}</span>
              </button>
            </template>
            <template v-else-if="insp.inspectedTask.value">
              <button
                v-if="
                  insp.inspectedTask.value.direction === 'download' &&
                  (insp.inspectedTask.value.playable || insp.inspectedTask.value.status === 'done')
                "
                type="button"
                class="rp-btn rp-btn--primary"
                :disabled="insp.inspectorBusy.value"
                @click="insp.handleInspectorPlayTask(insp.inspectedTask.value)"
              >
                <Play :size="15" :stroke-width="1.6" />
                <span>外部播放</span>
              </button>
              <button
                v-if="insp.inspectedTask.value.direction === 'download' && insp.inspectedTask.value.vfs_path"
                type="button"
                class="rp-btn rp-btn--secondary"
                :disabled="insp.inspectorBusy.value"
                @click="insp.handleInspectorPushRPC(insp.inspectedTask.value)"
              >
                <Send :size="15" :stroke-width="1.5" />
                <span>推送 RPC</span>
              </button>
              <button
                v-if="insp.inspectedTask.value.status !== 'done'"
                type="button"
                class="rp-btn rp-btn--ghost"
                :disabled="insp.inspectorBusy.value"
                @click="insp.handleInspectorTogglePause(insp.inspectedTask.value)"
              >
                <Pause
                  v-if="
                    insp.inspectedTask.value.status === 'running' ||
                    insp.inspectedTask.value.status === 'queued'
                  "
                  :size="15"
                  :stroke-width="1.6"
                />
                <Play v-else :size="15" :stroke-width="1.6" />
                <span>
                  {{
                    insp.inspectedTask.value.status === 'running' ||
                    insp.inspectedTask.value.status === 'queued'
                      ? '暂停'
                      : '续传'
                  }}
                </span>
              </button>
              <button
                type="button"
                class="rp-btn rp-btn--danger-text"
                :disabled="insp.inspectorBusy.value"
                @click="insp.handleInspectorRequestDelete(insp.inspectedTask.value)"
              >
                <Trash2 :size="15" :stroke-width="1.5" />
                <span>移除</span>
              </button>
            </template>
            <template v-else-if="insp.inspectedFile.value">
              <button
                type="button"
                class="rp-btn rp-btn--secondary"
                @click="
                  insp.copyInspectedFilePath(
                    insp.inspectedFileStat.value?.path || insp.inspectedFile.value.entry.path
                  )
                "
              >
                <Copy :size="15" :stroke-width="1.5" />
                <span>复制网盘路径</span>
              </button>
            </template>
          </template>
        </RpInspector>
      </div>

      <RpTabBar
        v-if="layoutMode === 'phone' && !(mobileSelectionActive && activeNav === 'drives')"
        :active="activeNav"
        :active-transfers-count="totalActiveTransfersCount"
        @select="selectNav"
      />
    </div>
    </div>

    <RpStatusBar
      v-if="layoutMode !== 'phone'"
      :xfer-summary="combinedXferSummary"
      :active-transfers-count="totalActiveTransfersCount"
      :mounted-count="mountedDrivesCount"
      :total-drives-count="drives.length"
      :drives="drives"
      :mount-backend="preflight?.backend || ''"
      :probe-alerts-count="probeAlerts.length"
      :probe-expiring-count="probeSummary?.expiring_soon_count ?? 0"
      :probe-warnings="probeWarnings"
      :probe-running="probeRunning"
      :healing-drive-id="healingDriveId"
      :mounting-drive-id="mountingDriveId"
      :health-popover-trigger="statusBarHealthTrigger"
      :has-mount-issue="Boolean(mountIssueHint?.need_fix)"
      :desktop-bridge-ready="desktopBridgeReady"
      :mini-mode="miniMode"
      :always-on-top="alwaysOnTop"
      :batch-mount-busy="batchMountBusy"
      :media-yield-active="mediaYieldActive"
      :vault-protected="vaultProtected"
      @open-transfers="selectNav('transfers')"
      @open-alerts="handleFixAlertedDrive"
      @open-mount-fix="selectNav('settings')"
      @open-drives="handleSelectRoot"
      @select-drive="handleSelectDrive"
      @open-drive-in-new-tab="handleOpenDriveInNewTab"
      @mount-drive="handleMountSingleDrive"
      @open-drive-explorer="openDriveExplorerFromStatusBar"
      @heal-drive="handleHealDrive"
      @heal-all-drives="handleRunProbesFromBanner"
      @relogin-drive="(driver) => openAddDrive(driver)"
      @open-drive-settings="openDriveSettings"
      @mount-all-drives="handleBatchMount('mount_all')"
      @unmount-all-drives="handleBatchMount('unmount_all')"
      @toggle-mini-mode="toggleMiniMode(!miniMode)"
      @toggle-always-on-top="toggleAlwaysOnTop"
      @lock-vault="handleLockVault"
    />

    <AddDriveSheet
      v-if="addDriveOpen"
      :open="addDriveOpen"
      :initial-driver="addDriveInitialDriver"
      :developer-mode="developerMode"
      :layout-mode="layoutMode"
      @close="addDriveOpen = false"
      @connected="handleDriveAdded"
      @notify="showBanner"
    />

    <DriveSettingsSheet
      v-if="driveSettingsOpen"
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

    <CommandPaletteModal
      v-if="commandPaletteOpen"
      :open="commandPaletteOpen"
      :drives="drives"
      :favorites="quickAccess.favorites.value"
      :probe-items="probeSummary?.items ?? []"
      :probe-warnings="probeWarnings"
      :desktop-bridge-ready="desktopBridgeReady"
      :mini-mode="miniMode"
      :always-on-top="alwaysOnTop"
      :density="density"
      :sidebar-collapsed="sidebarCollapsed"
      @close="commandPaletteOpen = false"
      @select-drive="handleSelectDrive"
      @open-drive-in-new-tab="handleOpenDriveInNewTab"
      @select-nav="selectNav"
      @open-settings-group="handleOpenSettingsGroup"
      @open-quick-access="handleSelectQuickAccess"
      @heal-all-drives="handleRunProbesFromBanner"
      @heal-drive="handleHealDrive"
      @relogin-drive="(driver) => openAddDrive(driver)"
      @open-drive-settings="openDriveSettings"
      @mount-all-drives="handleBatchMount('mount_all')"
      @unmount-all-drives="handleBatchMount('unmount_all')"
      @toggle-mini-mode="toggleMiniMode(!miniMode)"
      @toggle-always-on-top="toggleAlwaysOnTop"
      @toggle-density="toggleDensity"
      @toggle-sidebar="sidebarCollapsed = !sidebarCollapsed"
      @open-data-dir="handleOpenDataDir"
      @clear-perf-cache="handleClearPerfCacheFromPalette"
      @notify="showBanner"
    />

    <RpSheet
      :open="desktopUploadPaths.length > 0 && !vaultLocked"
      title="快速上传到网盘（资源管理器右键）"
      @close="desktopUploadPaths = []"
    >
      <p class="rp-insp-del-desc">
        已接收 {{ desktopUploadPaths.length }} 项本地路径，请选择目标网盘与云端目录：
      </p>
      <div class="rp-lock-card__field">
        <label class="rp-label" for="desktop-upload-drive">目标网盘</label>
        <select
          id="desktop-upload-drive"
          v-model="desktopUploadDriveId"
          class="rp-input"
          :disabled="desktopUploadBusy"
        >
          <option
            v-for="drv in drives.filter((d) => !d.is_temp_share && !d.read_only)"
            :key="drv.id"
            :value="drv.id"
          >
            {{ drv.name || drv.driver_title }}{{ drv.letter ? ` (${drv.letter})` : '' }}
          </option>
        </select>
      </div>
      <div class="rp-lock-card__field">
        <label class="rp-label" for="desktop-upload-dir">目标目录</label>
        <input
          id="desktop-upload-dir"
          v-model="desktopUploadDir"
          type="text"
          class="rp-input"
          placeholder="/"
          :disabled="desktopUploadBusy"
        />
      </div>
      <div class="rp-lock-card__field">
        <label class="rp-label" for="desktop-upload-conflict">同名文件策略</label>
        <select
          id="desktop-upload-conflict"
          v-model="desktopUploadConflict"
          class="rp-input"
          :disabled="desktopUploadBusy"
        >
          <option value="rename">自动重命名（安全推荐）</option>
          <option value="skip">跳过同名文件</option>
          <option value="overwrite">覆盖已有文件</option>
        </select>
      </div>
      <template #footer>
        <button
          type="button"
          class="rp-btn rp-btn--ghost"
          :disabled="desktopUploadBusy"
          @click="desktopUploadPaths = []"
        >
          取消
        </button>
        <button
          type="button"
          class="rp-btn rp-btn--primary"
          :disabled="desktopUploadBusy || !desktopUploadDriveId"
          @click="handleConfirmDesktopUpload"
        >
          {{ desktopUploadBusy ? '正在创建任务…' : '开始上传' }}
        </button>
      </template>
    </RpSheet>

    <Teleport to="body">
      <RpSheet
        v-if="storagePoolsOpen"
        :open="storagePoolsOpen"
        title="多盘合并池与配额总览"
        @close="storagePoolsOpen = false"
      >
        <StoragePoolsView
          :drives="drives"
          :initial-pool-id="storagePoolsInitialId"
          @pools-changed="loadAll"
          @pool-created="handlePoolCreated"
          @notify="showBanner"
        />
      </RpSheet>
    </Teleport>

    <AudioMiniBar
      v-if="audioMiniQueue.length > 0"
      :queue="audioMiniQueue"
      :current-index="audioMiniIndex"
      :playing="audioMiniPlaying"
      @toggle-play="audioMiniPlaying = !audioMiniPlaying"
      @next="audioMiniIndex = Math.min(audioMiniQueue.length - 1, audioMiniIndex + 1)"
      @prev="audioMiniIndex = Math.max(0, audioMiniIndex - 1)"
      @select="(idx) => (audioMiniIndex = idx)"
      @close="audioMiniQueue = []"
    />

    <RpSheet
      :open="Boolean(insp.inspectorDeleteConfirmTask.value)"
      title="移除未完成传输任务"
      @close="insp.inspectorDeleteConfirmTask.value = null"
    >
      <template v-if="insp.inspectorDeleteConfirmTask.value">
        <p class="rp-insp-del-desc">
          确认移除「{{
            insp.shortLeafName(
              insp.inspectorDeleteConfirmTask.value.direction === 'upload'
                ? insp.inspectorDeleteConfirmTask.value.local_path
                : insp.inspectorDeleteConfirmTask.value.vfs_path
            )
          }}」？您可以保留本地 <code>.part</code> 断点文件，或彻底删除任务及临时文件。
        </p>
        <div class="rp-insp-del-choices">
          <button
            type="button"
            class="rp-btn rp-btn--ghost rp-insp-del-btn"
            :disabled="insp.inspectorBusy.value"
            @click="insp.executeInspectorDelete(insp.inspectorDeleteConfirmTask.value, false)"
          >
            仅移除记录（保留 .part）
          </button>
          <button
            type="button"
            class="rp-btn rp-btn--danger-solid rp-insp-del-btn"
            :disabled="insp.inspectorBusy.value"
            @click="insp.executeInspectorDelete(insp.inspectorDeleteConfirmTask.value, true)"
          >
            彻底删除任务及本地 .part 临时文件
          </button>
        </div>
      </template>
      <template #footer>
        <button
          type="button"
          class="rp-btn rp-btn--ghost"
          @click="insp.inspectorDeleteConfirmTask.value = null"
        >
          取消
        </button>
      </template>
    </RpSheet>

    <!-- 全局本地文件夹上传同名冲突确认弹窗（切页期间也可响应） -->
    <RpSheet
      :open="Boolean(localUploads.pendingConflict.value)"
      title="检测到云端同名文件"
      @close="localUploads.resolvePendingConflict('cancel', false)"
    >
      <template v-if="localUploads.pendingConflict.value">
        <p class="rp-insp-del-desc">
          上传任务「{{ localUploads.pendingConflict.value.taskName }}」遇到同名文件：
          <code>{{ localUploads.pendingConflict.value.conflictPath }}</code>
          。建议重命名为 <code>{{ localUploads.pendingConflict.value.suggestedName }}</code>。
        </p>
        <label class="rp-lu-conflict-check">
          <input v-model="localConflictApplyAll" type="checkbox" />
          <span>将本次选择应用到当前批次剩余冲突文件</span>
        </label>
      </template>
      <template #footer>
        <button
          type="button"
          class="rp-btn rp-btn--ghost"
          @click="localUploads.resolvePendingConflict('cancel', localConflictApplyAll)"
        >
          取消上传
        </button>
        <button
          type="button"
          class="rp-btn rp-btn--secondary"
          @click="localUploads.resolvePendingConflict('skip', localConflictApplyAll)"
        >
          跳过
        </button>
        <button
          type="button"
          class="rp-btn rp-btn--secondary"
          @click="localUploads.resolvePendingConflict('rename', localConflictApplyAll)"
        >
          自动重命名
        </button>
        <button
          type="button"
          class="rp-btn rp-btn--primary"
          @click="localUploads.resolvePendingConflict('overwrite', localConflictApplyAll)"
        >
          覆盖已有文件
        </button>
      </template>
    </RpSheet>

    <!-- 仅在全部网盘根视图或非工作区页面挂载全局拖拽监听，避免拦截单盘内直接上传 -->
    <RpDropZone
      v-if="activeNav !== 'drives' || drives.length === 0 || !workspaceTabs.hasVisibleDrivePane.value"
      :accounts="accounts"
      :mounts="mounts"
      :drives="drives"
      @share-detected="triggerIncomingShare"
      @uploaded="handleDropUploaded"
      @notify="showBanner"
    />
  </div>
</template>

<style scoped>
.rp-app-frame {
  display: flex;
  flex-direction: column;
  height: 100vh;
  width: 100vw;
  overflow: hidden;
  background-color: var(--color-bg-base);
}

.rp-shell {
  display: flex;
  flex: 1;
  min-height: 0;
  width: 100%;
  overflow: hidden;
  background-color: var(--color-bg-base);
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
  min-height: calc(3.25rem + var(--safe-top));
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
  min-width: 2.5rem;
  min-height: 2.5rem;
  border: 1px solid transparent;
  border-radius: var(--radius-xs);
  background: transparent;
  color: var(--color-label-secondary);
  cursor: pointer;
}

.rp-toolbar__icon-btn:hover {
  background-color: var(--color-bg-hover);
  color: var(--color-label-primary);
}

.rp-floating-toast {
  position: fixed;
  right: var(--space-6);
  bottom: var(--space-12);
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
  justify-content: center;
  min-height: calc(2.75rem + var(--safe-top));
  padding: var(--safe-top) max(var(--space-4), var(--safe-right)) 0
    max(var(--space-4), var(--safe-left));
  background-color: transparent;
  border-bottom: 1px solid transparent;
  flex-shrink: 0;
  transition: background-color var(--dur-normal) var(--ease-sheet),
    border-color var(--dur-normal) var(--ease-sheet);
}

.rp-mobile-nav--compact {
  background-color: var(--color-material-glass);
  backdrop-filter: blur(20px) saturate(180%);
  -webkit-backdrop-filter: blur(20px) saturate(180%);
  border-bottom-color: var(--color-separator);
}

.rp-mobile-toast {
  position: fixed;
  top: calc(var(--safe-top) + var(--space-2));
  left: 50%;
  transform: translateX(-50%);
  z-index: 60;
  max-width: calc(100vw - var(--space-6));
  pointer-events: auto;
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
  text-align: center;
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
  padding: var(--space-1) var(--space-1) 0;
  transition: opacity var(--dur-fast) var(--ease-press);
}

.rp-large-title-bar--collapsed {
  opacity: 0;
}

.rp-large-title-bar__text {
  font-size: var(--text-large-title);
  font-weight: 700;
  line-height: 1.15;
  letter-spacing: -0.02em;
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
  background-color: var(--color-bg-base);
}

.rp-shell--phone .rp-main {
  padding: var(--space-2) max(var(--space-3), var(--safe-right)) var(--space-4)
    max(var(--space-3), var(--safe-left));
}

.rp-shell--phone .rp-main--phone-workspace {
  padding: 0;
  overflow: hidden;
  display: flex;
  flex-direction: column;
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

.rp-container--phone-workspace {
  flex: 1;
  min-height: 0;
  width: 100%;
}

.rp-container--phone-workspace > .rp-probe-alert {
  margin: var(--space-2) var(--space-3);
  flex-shrink: 0;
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
  min-width: 2.5rem;
  min-height: 2.5rem;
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
  border: 1px solid var(--color-separator);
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
  background-color: var(--color-bg-active);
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

.rp-lu-conflict-check {
  display: inline-flex;
  align-items: center;
  gap: var(--space-2);
  font-size: var(--text-footnote);
  color: var(--color-label-secondary);
  cursor: pointer;
}

.rp-probe-alert__item-ops {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--space-2);
}

.rp-probe-alert__cred-tip {
  margin: 0 0 var(--space-2);
  font-size: var(--text-footnote);
  color: var(--color-orange-text);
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
