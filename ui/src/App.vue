<script setup lang="ts">
import { computed, onMounted, onUnmounted, reactive, ref, watch } from 'vue'
import {
  FolderOpen,
  Lock,
  Maximize2,
  Minimize2,
  Pause,
  Pin,
  Play,
  RefreshCw,
  Send,
  ShieldAlert,
  Trash2,
  Unlock
} from 'lucide-vue-next'
import {
  api,
  APIError,
  type AccountItem,
  type DesktopHostState,
  type MountItem,
  type PreflightResponse,
  type ProbeAccountSnapshot,
  type ProbesSummaryResponse,
  type ProfileSpecItem,
  type VaultStatusResponse,
  type XferEngineSummary,
  type XferTaskItem
} from './api/client'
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
import AccountsMountsView from './views/AccountsMountsView.vue'
import CryptShareView from './views/CryptShareView.vue'
import PreflightView from './views/PreflightView.vue'
import SettingsView, { type ThemeMode } from './views/SettingsView.vue'
import TransfersBackupView from './views/TransfersBackupView.vue'

const activeNav = ref<NavKey>('mounts')
const loading = ref(false)
const theme = ref<ThemeMode>((localStorage.getItem('rockpan_theme') as ThemeMode) || 'system')

const preflight = ref<PreflightResponse | null>(null)
const accounts = ref<AccountItem[]>([])
const mounts = ref<MountItem[]>([])
const profiles = ref<ProfileSpecItem[]>([])
const freeLetters = ref<string[]>([])

const liveTasks = ref<XferTaskItem[]>([])
const xferSummary = ref<XferEngineSummary | null>(null)
const activeTransfersCount = ref(0)
const xferRefreshTick = ref(0)
let lastTelemetryAt = 0
let telemetryTimer: number | null = null

// Vault 主密码锁定态与后台健康探针预警状态 (D-017)
const vaultStatus = ref<VaultStatusResponse | null>(null)
const vaultLocked = computed(() => Boolean(vaultStatus.value?.locked))
const unlockPassInput = ref('')
const unlockBusy = ref(false)
const unlockErrMsg = ref('')

const probeSummary = ref<ProbesSummaryResponse | null>(null)
const probeRunning = ref(false)
const probeAlerts = computed<ProbeAccountSnapshot[]>(() => probeSummary.value?.alerts ?? [])
let probePollTimer: number | null = null

export interface IncomingShareIntent extends ShareTriggerPayload {
  seq: number
}

const incomingShare = ref<IncomingShareIntent | null>(null)
let incomingShareSeq = 0

// 仅 error 级别保留持久横幅，其余瞬态反馈统一走顶栏灵动胶囊并在 3 秒后自动回缩
const banner = reactive<{
  tone: 'info' | 'success' | 'warn' | 'error'
  message: string
}>({
  tone: 'error',
  message: ''
})

const pillToast = ref<PillToastItem | null>(null)
let toastSeq = 0

const isAndroidHost = ref(Boolean(window.RockPanAndroid))
const isNarrowViewport = ref(typeof window !== 'undefined' ? window.innerWidth <= 896 : false)
const isWideDesktop = ref(typeof window !== 'undefined' ? window.innerWidth >= 1180 : true)
const mainScrolled = ref(false)
const mainEl = ref<HTMLElement | null>(null)

const desktopBridgeReady = ref(false)
const miniMode = ref(
  typeof window !== 'undefined'
    ? new URLSearchParams(window.location.search).get('mini') === '1'
    : false
)
const minimizeToTray = ref(false)

type InspectorSelection =
  | { kind: 'task'; id: string }
  | { kind: 'mount'; id: string }
  | null

const inspectorSelection = ref<InspectorSelection>(null)
const inspectorBusy = ref(false)
const inspectorDeleteConfirmTask = ref<XferTaskItem | null>(null)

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

const activeMountsCount = computed(() => mounts.value.filter((m) => m.active).length)

const useMobileParadigm = computed(
  () => isAndroidHost.value || preflight.value?.os === 'android' || isNarrowViewport.value
)

const effectiveWideDesktop = computed(() => !useMobileParadigm.value && isWideDesktop.value)

const currentLargeTitle = computed(() => {
  switch (activeNav.value) {
    case 'preflight':
      return '概览与环境体检'
    case 'mounts':
      return '网盘账号与挂载'
    case 'transfers':
      return '断点传输与备份'
    case 'cryptshare':
      return '加密视图与分享'
    default:
      return '偏好设置与安全'
  }
})

const inspectedTask = computed(() => {
  if (inspectorSelection.value?.kind !== 'task') return null
  return liveTasks.value.find((t) => t.id === inspectorSelection.value?.id) ?? null
})

const inspectedMount = computed(() => {
  if (inspectorSelection.value?.kind !== 'mount') return null
  return mounts.value.find((m) => m.id === inspectorSelection.value?.id) ?? null
})

const inspectedMountProfile = computed(() => {
  const m = inspectedMount.value
  if (!m) return null
  return profiles.value.find((p) => p.name === m.profile) ?? null
})

const inspectorOpen = computed(() => Boolean(inspectedTask.value || inspectedMount.value))

const inspectorTitle = computed(() => {
  if (inspectedTask.value) {
    const raw =
      inspectedTask.value.direction === 'upload'
        ? inspectedTask.value.local_path
        : inspectedTask.value.vfs_path
    return shortLeafName(raw) || inspectedTask.value.id
  }
  if (inspectedMount.value) {
    return `${inspectedMount.value.letter} ${inspectedMount.value.account_label || inspectedMount.value.driver}`
  }
  return ''
})

const inspectorSubtitle = computed(() => {
  if (inspectedTask.value) {
    return inspectedTask.value.direction === 'upload' ? '分片上传任务详情' : '断点下载任务详情'
  }
  if (inspectedMount.value) {
    return `${inspectedMount.value.driver} · ${inspectedMount.value.active ? '已挂载' : '未挂载'}`
  }
  return ''
})

function shortLeafName(p: string): string {
  const norm = p.replace(/\\/g, '/').replace(/\/+$/, '')
  const idx = norm.lastIndexOf('/')
  return idx >= 0 ? norm.slice(idx + 1) : norm
}

function formatBytes(bytes: number): string {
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

function handleWindowResize() {
  isNarrowViewport.value = window.innerWidth <= 896
  isWideDesktop.value = window.innerWidth >= 1180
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

function handleSelectTask(task: XferTaskItem) {
  if (inspectorSelection.value?.kind === 'task' && inspectorSelection.value.id === task.id) {
    inspectorSelection.value = null
    return
  }
  inspectorSelection.value = { kind: 'task', id: task.id }
}

function handleSelectMount(mount: MountItem) {
  if (inspectorSelection.value?.kind === 'mount' && inspectorSelection.value.id === mount.id) {
    inspectorSelection.value = null
    return
  }
  inspectorSelection.value = { kind: 'mount', id: mount.id }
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
        showBanner('info', `${res.message}（已复制 6 小时 HMAC 流地址到剪贴板）`)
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
    showBanner('success', `已通过本机 HMAC 流推送至 ${res.endpoint}`)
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

async function handleInspectorToggleMount(mount: MountItem) {
  inspectorBusy.value = true
  try {
    await api.toggleMount(mount.id, !mount.active)
    showBanner('success', !mount.active ? `盘符 ${mount.letter} 已挂载` : `盘符 ${mount.letter} 已卸载`)
    await loadAll()
  } catch (err) {
    showBanner('error', err instanceof Error ? err.message : '切换挂载失败')
  } finally {
    inspectorBusy.value = false
  }
}

async function handleInspectorRevealMount(mount: MountItem) {
  try {
    await api.revealMount(mount.id)
  } catch (err) {
    showBanner('error', err instanceof Error ? err.message : '打开资源管理器失败')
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
  selectNav('cryptshare')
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

  // 输入框内常规粘贴文字（含富文本附带位图快照的场景）绝不拦截，保证原生编辑零干扰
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

function clearUnlockedState() {
  accounts.value = []
  mounts.value = []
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

async function loadAll() {
  if (vaultLocked.value) return
  loading.value = true
  try {
    const [pf, accRes, mntRes] = await Promise.all([
      api.getPreflight(),
      api.listAccounts(),
      api.listMounts()
    ])
    preflight.value = pf
    accounts.value = accRes.accounts
    mounts.value = mntRes.mounts
    freeLetters.value = mntRes.free_letters
    profiles.value = mntRes.profiles ?? []
    void loadProbesSummary()
  } catch (err) {
    if (!syncLockedOn423(err)) {
      showBanner('error', err instanceof Error ? err.message : '加载核心状态失败')
    }
  } finally {
    loading.value = false
  }
}

async function bootstrapVaultState() {
  try {
    vaultStatus.value = await api.getVaultStatus()
  } catch {
    // 回落到常规 loadAll 报错展示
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
  window.addEventListener('resize', handleWindowResize)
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
  window.removeEventListener('resize', handleWindowResize)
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
})
</script>

<template>
  <!-- Vault 主密码双因子锁定遮罩 (D-017) -->
  <div v-if="vaultLocked" class="rp-lock-screen" role="main" aria-label="保险箱解锁">
    <form class="rp-lock-card" @submit.prevent="handleUnlockSubmit">
      <div class="rp-lock-card__badge" aria-hidden="true">
        <Lock :size="26" :stroke-width="1.6" />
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
        <span v-if="activeTransfersCount > 0" class="rp-mini-badge">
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
        <span class="rp-mini-metric__val">{{ formatRate(xferSummary?.total_download_bps) }}</span>
      </div>
      <div class="rp-mini-metric">
        <span class="rp-mini-metric__label">上传</span>
        <span class="rp-mini-metric__val">{{ formatRate(xferSummary?.total_upload_bps) }}</span>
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

  <!-- 主界面（桌面三栏 / 移动端 TabBar + Large Title） -->
  <div v-else class="rp-shell" :class="{ 'rp-shell--mobile': useMobileParadigm }">
    <RpSidebar
      v-if="!useMobileParadigm"
      :active="activeNav"
      :active-mounts-count="activeMountsCount"
      :active-transfers-count="activeTransfersCount"
      :ready="preflight?.ready ?? true"
      @select="selectNav"
    />
    <div class="rp-stage">
      <!-- 桌面顶栏导航栏：承载灵动状态胶囊与托盘/迷你窗控制 -->
      <header v-if="!useMobileParadigm" class="rp-toolbar">
        <div class="rp-toolbar__left">
          <span class="rp-toolbar__title">{{ currentLargeTitle }}</span>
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

        <div class="rp-toolbar__right">
          <button
            v-if="vaultStatus?.has_master_password"
            type="button"
            class="rp-toolbar__icon-btn"
            aria-label="立即锁定保险箱"
            title="锁定保险箱（清零内存密钥并卸载盘符）"
            @click="handleLockVault"
          >
            <Lock :size="16" :stroke-width="1.6" />
          </button>
          <template v-if="desktopBridgeReady">
            <button
              type="button"
              class="rp-toolbar__icon-btn"
              :class="{ 'rp-toolbar__icon-btn--active': minimizeToTray }"
              :aria-pressed="minimizeToTray"
              aria-label="关闭按钮最小化到系统托盘"
              :title="minimizeToTray ? '关闭时最小化到托盘（已开启）' : '关闭时直接退出（点击改为最小化到托盘）'"
              @click="toggleMinimizeToTray"
            >
              <Pin :size="16" :stroke-width="1.6" />
            </button>
            <button
              type="button"
              class="rp-toolbar__icon-btn"
              aria-label="切换为迷你网速悬浮窗"
              title="切换迷你网速窗"
              @click="toggleMiniMode(true)"
            >
              <Minimize2 :size="16" :stroke-width="1.6" />
            </button>
          </template>
        </div>
      </header>

      <!-- 移动端 iOS HIG 可折叠导航栏：滚动超过 44px 后由 Large Title 收拢为毛玻璃紧凑标题，同时挂载灵动胶囊 -->
      <header
        v-if="useMobileParadigm"
        class="rp-mobile-nav"
        :class="{ 'rp-mobile-nav--compact': mainScrolled }"
      >
        <span class="rp-mobile-nav__compact-title">{{ currentLargeTitle }}</span>
        <RpStatusPill
          :toast="pillToast"
          :summary="xferSummary"
          :active-count="activeTransfersCount"
          @open-transfers="selectNav('transfers')"
          @dismiss-toast="pillToast = null"
        />
      </header>

      <div class="rp-workspace">
        <main ref="mainEl" class="rp-main" @scroll.passive="handleMainScroll">
          <div class="rp-container">
            <div
              v-if="useMobileParadigm"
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
                    v-if="activeNav !== 'mounts'"
                    type="button"
                    class="rp-btn rp-btn--ghost"
                    @click="selectNav('mounts')"
                  >
                    前往账号处理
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
            <PreflightView
              v-if="activeNav === 'preflight'"
              :report="preflight"
              :loading="loading"
              @refresh="loadAll"
              @notify="showBanner"
            />
            <AccountsMountsView
              v-else-if="activeNav === 'mounts'"
              :accounts="accounts"
              :mounts="mounts"
              :free-letters="freeLetters"
              :loading="loading"
              :selected-mount-id="inspectedMount?.id ?? null"
              :probes="probeSummary?.items ?? []"
              @reload="loadAll"
              @notify="showBanner"
              @select-mount="handleSelectMount"
              @probes-updated="(s) => (probeSummary = s)"
            />
            <TransfersBackupView
              v-else-if="activeNav === 'transfers'"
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
            <CryptShareView
              v-else-if="activeNav === 'cryptshare'"
              :accounts="accounts"
              :mounts="mounts"
              :free-letters="freeLetters"
              :incoming-share="incomingShare"
              @consume-incoming-share="handleConsumeIncomingShare"
              @reload="loadAll"
              @notify="showBanner"
            />
            <SettingsView
              v-else
              v-model:theme="theme"
              :gateway-addr="preflight?.gateway_addr ?? '127.0.0.1:8730'"
              :vault-status="vaultStatus"
              @notify="showBanner"
              @vault-changed="handleVaultChanged"
            />
          </div>
        </main>

        <!-- 桌面宽屏三栏右侧 Inspector / 窄屏移动端自动降级为 RpSheet -->
        <RpInspector
          :open="inspectorOpen"
          :title="inspectorTitle"
          :subtitle="inspectorSubtitle"
          :wide-desktop="effectiveWideDesktop"
          @close="inspectorSelection = null"
        >
          <template v-if="inspectedTask">
            <div class="rp-insp-grid">
              <div class="rp-insp-kv">
                <span class="rp-insp-kv__k">当前状态</span>
                <span class="rp-insp-kv__v">{{ taskStatusLabel(inspectedTask.status) }}</span>
              </div>
              <div class="rp-insp-kv">
                <span class="rp-insp-kv__k">传输进度</span>
                <span class="rp-insp-kv__v">
                  {{ formatBytes(inspectedTask.done_bytes) }} /
                  {{ formatBytes(inspectedTask.total_bytes) }} ({{ taskPercent(inspectedTask) }}%)
                </span>
              </div>
              <div class="rp-insp-kv">
                <span class="rp-insp-kv__k">实时速率</span>
                <span class="rp-insp-kv__v">{{ formatRate(inspectedTask.speed_bps) }}</span>
              </div>
              <div class="rp-insp-kv">
                <span class="rp-insp-kv__k">预计剩余</span>
                <span class="rp-insp-kv__v">{{ formatETA(inspectedTask.eta_sec) }}</span>
              </div>
              <div class="rp-insp-kv">
                <span class="rp-insp-kv__k">看门狗重连</span>
                <span class="rp-insp-kv__v">{{ inspectedTask.reconnects ?? 0 }} 次</span>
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
              <div class="rp-insp-path__label">VFS 云端路径</div>
              <div class="rp-insp-path__val">{{ inspectedTask.vfs_path }}</div>
            </div>
            <div class="rp-insp-path">
              <div class="rp-insp-path__label">本地文件位置</div>
              <div class="rp-insp-path__val">{{ inspectedTask.local_path }}</div>
            </div>
            <div v-if="inspectedTask.err_msg" class="rp-insp-err">
              {{ inspectedTask.err_msg }}
            </div>
          </template>

          <template v-else-if="inspectedMount">
            <div class="rp-insp-grid">
              <div class="rp-insp-kv">
                <span class="rp-insp-kv__k">挂载盘符</span>
                <span class="rp-insp-kv__v">{{ inspectedMount.letter }}</span>
              </div>
              <div class="rp-insp-kv">
                <span class="rp-insp-kv__k">场景配置档</span>
                <span class="rp-insp-kv__v">
                  {{ inspectedMountProfile?.title || inspectedMount.profile }}
                </span>
              </div>
              <div class="rp-insp-kv">
                <span class="rp-insp-kv__k">直链策略</span>
                <span class="rp-insp-kv__v">
                  {{
                    inspectedMount.effective_link_mode === 'proxy'
                      ? '本机中继代理（保 ETag）'
                      : '智能直链 / 302 签发'
                  }}
                </span>
              </div>
              <div v-if="inspectedMountProfile" class="rp-insp-kv">
                <span class="rp-insp-kv__k">目录缓存 TTL</span>
                <span class="rp-insp-kv__v">
                  {{
                    inspectedMountProfile.dir_cache_ttl_sec === 0
                      ? '0 秒（实时直通）'
                      : `${inspectedMountProfile.dir_cache_ttl_sec} 秒`
                  }}
                </span>
              </div>
              <div v-if="inspectedMountProfile" class="rp-insp-kv">
                <span class="rp-insp-kv__k">并发 / 分片</span>
                <span class="rp-insp-kv__v">
                  {{ inspectedMountProfile.max_connections }} 路 ·
                  {{ formatBytes(inspectedMountProfile.chunk_bytes) }}
                </span>
              </div>
              <div class="rp-insp-kv">
                <span class="rp-insp-kv__k">安全属性</span>
                <span class="rp-insp-kv__v">
                  {{ inspectedMount.crypt_enabled ? '端到端加密' : '标准透明映射' }}
                  {{ inspectedMount.read_only ? ' · 只读' : '' }}
                </span>
              </div>
            </div>

            <div class="rp-insp-path">
              <div class="rp-insp-path__label">VFS 根路径</div>
              <div class="rp-insp-path__val">{{ inspectedMount.vfs_path }}</div>
            </div>
            <div v-if="inspectedMount.remote_unc" class="rp-insp-path">
              <div class="rp-insp-path__label">Windows UNC 映射</div>
              <div class="rp-insp-path__val">{{ inspectedMount.remote_unc }}</div>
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

            <template v-else-if="inspectedMount">
              <button
                v-if="inspectedMount.active"
                type="button"
                class="rp-btn rp-btn--secondary"
                :disabled="inspectorBusy"
                @click="handleInspectorRevealMount(inspectedMount)"
              >
                <FolderOpen :size="15" :stroke-width="1.5" />
                <span>打开资源管理器</span>
              </button>
              <button
                type="button"
                class="rp-btn"
                :class="inspectedMount.active ? 'rp-btn--ghost' : 'rp-btn--primary'"
                :disabled="inspectorBusy"
                @click="handleInspectorToggleMount(inspectedMount)"
              >
                <span>{{ inspectedMount.active ? '卸载盘符' : '立即挂载' }}</span>
              </button>
            </template>
          </template>
        </RpInspector>
      </div>

      <RpTabBar
        v-if="useMobileParadigm"
        :active="activeNav"
        :active-mounts-count="activeMountsCount"
        :active-transfers-count="activeTransfersCount"
        @select="selectNav"
      />
    </div>

    <!-- Inspector 内删除未完成任务的双态确认 Sheet -->
    <RpSheet
      :open="Boolean(inspectorDeleteConfirmTask)"
      title="移除未完成传输任务"
      @close="inspectorDeleteConfirmTask = null"
    >
      <template v-if="inspectorDeleteConfirmTask">
        <p class="rp-insp-del-desc">
          确定移除「{{ shortLeafName(inspectorDeleteConfirmTask.direction === 'upload' ? inspectorDeleteConfirmTask.local_path : inspectorDeleteConfirmTask.vfs_path) }}」？您可以保留本地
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

    <RpDropZone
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

.rp-shell--mobile {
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
  min-height: 3.5rem;
  padding: 0 var(--space-4);
  background-color: var(--color-material-glass);
  backdrop-filter: blur(20px) saturate(180%);
  border-bottom: 1px solid var(--color-separator);
  flex-shrink: 0;
}

.rp-toolbar__left {
  min-width: 0;
  flex: 1;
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

.rp-toolbar__icon-btn--active {
  background-color: var(--color-accent-tint);
  color: var(--color-accent);
}

.rp-toolbar__icon-btn:focus-visible {
  outline: 2px solid var(--color-focus);
  outline-offset: 2px;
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
  min-height: 3.25rem;
  padding: 0 var(--space-4);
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

.rp-mobile-nav__compact-title {
  font-size: var(--text-headline);
  font-weight: 600;
  color: var(--color-label-primary);
  opacity: 0;
  transform: translateY(var(--space-1));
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
  padding: var(--space-6) var(--space-8);
}

.rp-shell--mobile .rp-main {
  padding: var(--space-2) var(--space-4) var(--space-6);
}

.rp-container {
  max-width: 58rem;
  margin: 0 auto;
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
  color: var(--color-red);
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

.rp-btn--danger-solid {
  background-color: var(--color-red);
  color: var(--color-accent-contrast);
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
  color: var(--color-accent);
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
  color: var(--color-accent);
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
  color: var(--color-red);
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
  color: var(--color-orange);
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
