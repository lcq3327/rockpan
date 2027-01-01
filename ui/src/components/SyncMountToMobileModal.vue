<script setup lang="ts">
import { computed, onUnmounted, ref, watch } from 'vue'
import {
  AlertTriangle,
  CheckCircle2,
  ChevronDown,
  ChevronLeft,
  ChevronRight,
  ChevronUp,
  Copy,
  Pause,
  Play,
  QrCode,
  RefreshCw,
  ShieldCheck,
  SlidersHorizontal,
  Smartphone,
  Tv,
  Upload,
  Wifi
} from 'lucide-vue-next'
import {
  api,
  type DriveEntityDTO,
  type SyncMountApplyResponseDTO,
  type SyncMountExtrasAvailabilityDTO,
  type SyncMountExtrasSelectionDTO,
  type SyncMountLANInterfaceDTO,
  type SyncMountPreviewResponseDTO,
  type SyncMountPushProbeResponseDTO,
  type SyncMountPushResponseDTO,
  type SyncMountSessionCreateDTO,
  type SyncMountSessionSnapshotDTO
} from '../api/client'
import RpSheet from './RpSheet.vue'

type SyncModalTab = 'send_mobile' | 'push_tv' | 'import_mobile'
type CycleSpeedMs = 250 | 450 | 700

const SPEED_OPTIONS: Array<{ label: string; ms: CycleSpeedMs }> = [
  { label: '快 (250ms)', ms: 250 },
  { label: '适中 (450ms)', ms: 450 },
  { label: '慢 (700ms)', ms: 700 }
]

const EXTRA_LABEL_MAP: Record<string, string> = {
  global_proxy: '全局代理配置',
  oauth_apps: '自建 OAuth 凭据',
  union_pools: '多盘合并池',
  favorites: '收藏夹目录',
  media_prefs: '媒体播放偏好'
}

const props = defineProps<{
  open: boolean
  drives: DriveEntityDTO[]
}>()

const emit = defineEmits<{
  close: []
  synced: []
  notify: [tone: 'info' | 'success' | 'warn' | 'error', msg: string]
}>()

const activeTab = ref<SyncModalTab>('send_mobile')

// ---- Tab 1：同步到手机（默认 LAN 单码秒传，无私网自动回退离线码） ----
const selectedIds = ref<string[]>([])
const mode = ref<'lan' | 'offline'>('lan')
const ttlSeconds = ref(180)
const busy = ref(false)
const session = ref<SyncMountSessionCreateDTO | null>(null)
const lanSnapshot = ref<SyncMountSessionSnapshotDTO | null>(null)
const nowUnix = ref(Math.floor(Date.now() / 1000))
const activeFrameIdx = ref(0)
const autoCycle = ref(true)
const frameIntervalMs = ref<CycleSpeedMs>(450)
const showConfigDrawer = ref(false)

const lanInterfaces = ref<SyncMountLANInterfaceDTO[]>([])
const selectedBindIPs = ref<string[]>([])
const firewallHint = ref(
  '若手机无法连接局域网，请确认处于同一 Wi-Fi、在 Windows 防火墙放行 RockPan 专用网络访问，或一键切换离线二维码。'
)
const extrasSummary = ref<SyncMountExtrasAvailabilityDTO>({
  has_global_proxy: false,
  global_proxy_active: false,
  oauth_app_drivers: [],
  union_pool_count: 0,
  favorite_count: 0,
  has_media_prefs: false
})
const extrasSelection = ref<SyncMountExtrasSelectionDTO>({
  global_proxy: false,
  oauth_apps: false,
  union_pools: false,
  favorites: false,
  media_prefs: false
})
const userTouchedOAuthExtra = ref(false)

// ---- Tab 2：推送到电视（TV 一键接收） ----
const tvTargetInput = ref('')
const tvPinInput = ref('')
const tvSelectedIds = ref<string[]>([])
const tvProbe = ref<SyncMountPushProbeResponseDTO | null>(null)
const tvPushResult = ref<SyncMountPushResponseDTO | null>(null)
const tvBusy = ref(false)

// ---- Tab 3：从手机导入（双向互传） ----
const importInput = ref('')
const importPin = ref('')
const importStep = ref<'input' | 'pin' | 'preview' | 'result'>('input')
const importPreview = ref<SyncMountPreviewResponseDTO | null>(null)
const importSelectedIds = ref<string[]>([])
const importSelectedExtras = ref<SyncMountExtrasSelectionDTO>({
  global_proxy: false,
  oauth_apps: false,
  union_pools: false,
  favorites: false,
  media_prefs: false
})
const importConflictPolicy = ref<'skip' | 'overwrite' | 'keep_new'>('skip')
const importAutoMount = ref(true)
const importResult = ref<SyncMountApplyResponseDTO | null>(null)
const importBusy = ref(false)
const importRetryingIds = ref<string[]>([])
const importFileRef = ref<HTMLInputElement | null>(null)

let tickTimer: number | null = null
let cycleTimer: number | null = null
let pollTimer: number | null = null
let sendGen = 0
let sendAbortController: AbortController | null = null
let pollAbortController: AbortController | null = null

function isAbortError(err: unknown): boolean {
  return err instanceof DOMException && err.name === 'AbortError'
}

function invalidateSendRequests(): number {
  sendGen += 1
  if (sendAbortController) {
    sendAbortController.abort()
    sendAbortController = null
  }
  if (pollAbortController) {
    pollAbortController.abort()
    pollAbortController = null
  }
  return sendGen
}

function isSendGenerationActive(gen: number): boolean {
  return gen === sendGen && props.open && activeTab.value === 'send_mobile'
}

const syncableDrives = computed(() =>
  props.drives.filter((d) => !d.is_temp_share && !d.is_union_pool)
)

const selectedHasCrypt = computed(() =>
  props.drives.some((d) => selectedIds.value.includes(d.id) && Boolean(d.crypt?.enabled))
)

const hasAnyAvailableExtra = computed(() => {
  const s = extrasSummary.value
  return (
    s.has_global_proxy ||
    s.oauth_app_drivers.length > 0 ||
    s.union_pool_count > 0 ||
    s.favorite_count > 0 ||
    s.has_media_prefs
  )
})

const hasImportExtras = computed(() => {
  const ex = importPreview.value?.extras
  if (!ex) return false
  return Boolean(
    ex.has_global_proxy ||
      (ex.oauth_app_drivers && ex.oauth_app_drivers.length > 0) ||
      (ex.union_pool_count && ex.union_pool_count > 0) ||
      (ex.favorite_count && ex.favorite_count > 0) ||
      ex.has_media_prefs
  )
})

const remainingSec = computed(() => {
  if (!session.value) return 0
  return Math.max(0, session.value.expires_at - nowUnix.value)
})

const currentFrame = computed(() => {
  const s = session.value
  if (!s || !s.frames || s.frames.length === 0) return null
  return s.frames[activeFrameIdx.value % s.frames.length]
})

const formattedPin = computed(() => {
  const raw = (session.value?.pin || '').replace(/\D/g, '')
  if (raw.length === 6) {
    return `${raw.slice(0, 3)} ${raw.slice(3, 6)}`
  }
  return session.value?.pin || ''
})

const statusLabel = computed(() => {
  const st = lanSnapshot.value?.status || session.value?.status || 'pending'
  switch (st) {
    case 'claimed':
      return '手机已连接并正在拉取加密配置…'
    case 'consumed':
      return `已成功同步 ${lanSnapshot.value?.synced_count ?? session.value?.drive_count ?? 0} 个网盘，票据已自动销毁`
    case 'expired':
      return '同步二维码已过期，请点击刷新重新生成'
    case 'revoked':
      return '同步会话已销毁'
    default:
      return session.value?.mode === 'offline'
        ? '请使用手机 RockPan 扫描二维码并输入下方 6 位数字口令'
        : '同 Wi-Fi 单码直连已就绪，手机扫码后即可一键预览并挂载'
  }
})

const tvTargetPayload = computed(() => {
  const raw = tvTargetInput.value.trim()
  if (!raw) return {}
  if (raw.toLowerCase().startsWith('rockpan://')) {
    return { qr_uri: raw }
  }
  return { endpoint: raw }
})

const hasPendingImportMounts = computed(() =>
  Boolean(importResult.value?.results.some((r) => r.status === 'synced_pending'))
)

function formatExtraNames(keys?: string[]): string {
  if (!keys || keys.length === 0) return ''
  return keys.map((k) => EXTRA_LABEL_MAP[k] || k).join(' · ')
}

function formatIfaceKind(kind: SyncMountLANInterfaceDTO['kind']): string {
  switch (kind) {
    case 'lan':
      return '物理局域网'
    case 'cgnat':
      return 'Tailscale'
    default:
      return '虚拟网卡'
  }
}

function stopCycleTimer() {
  if (cycleTimer !== null) {
    window.clearInterval(cycleTimer)
    cycleTimer = null
  }
}

function startCycleTimer() {
  stopCycleTimer()
  if (session.value && session.value.frame_count > 1) {
    cycleTimer = window.setInterval(() => {
      if (autoCycle.value && session.value && session.value.frames.length > 1) {
        activeFrameIdx.value = (activeFrameIdx.value + 1) % session.value.frames.length
      }
    }, frameIntervalMs.value)
  }
}

function stopTimers() {
  if (tickTimer !== null) {
    window.clearInterval(tickTimer)
    tickTimer = null
  }
  stopCycleTimer()
  if (pollTimer !== null) {
    window.clearInterval(pollTimer)
    pollTimer = null
  }
  if (pollAbortController) {
    pollAbortController.abort()
    pollAbortController = null
  }
}

function startSessionTimers(gen: number) {
  stopTimers()
  nowUnix.value = Math.floor(Date.now() / 1000)
  tickTimer = window.setInterval(() => {
    if (!isSendGenerationActive(gen)) {
      stopTimers()
      return
    }
    nowUnix.value = Math.floor(Date.now() / 1000)
    if (session.value && nowUnix.value >= session.value.expires_at) {
      if (lanSnapshot.value && lanSnapshot.value.status === 'pending') {
        lanSnapshot.value = { ...lanSnapshot.value, status: 'expired' }
      }
      stopTimers()
    }
  }, 1000)

  startCycleTimer()

  if (session.value?.mode === 'lan') {
    const sid = session.value.session_id
    pollTimer = window.setInterval(async () => {
      if (!isSendGenerationActive(gen) || session.value?.session_id !== sid) {
        if (pollTimer !== null) {
          window.clearInterval(pollTimer)
          pollTimer = null
        }
        return
      }
      if (pollAbortController) {
        pollAbortController.abort()
      }
      const pCtrl = new AbortController()
      pollAbortController = pCtrl
      try {
        const snap = await api.getSyncMountSession(sid, pCtrl.signal)
        if (!isSendGenerationActive(gen) || session.value?.session_id !== sid) {
          return
        }
        lanSnapshot.value = snap
        if (snap.status === 'consumed' || snap.status === 'expired' || snap.status === 'revoked') {
          if (pollTimer !== null) {
            window.clearInterval(pollTimer)
            pollTimer = null
          }
          if (snap.status === 'consumed') {
            emit('notify', 'success', `手机端已成功同步 ${snap.synced_count} 个网盘，临时票据已自动销毁`)
          }
        }
      } catch {
        // 会话结束、被取消或已被清理时静默忽略
      } finally {
        if (pollAbortController === pCtrl) {
          pollAbortController = null
        }
      }
    }, 1500)
  }
}

function computeOAuthSmartDefault(): boolean {
  const oauthDrivers = extrasSummary.value.oauth_app_drivers
  if (!oauthDrivers || oauthDrivers.length === 0) return false
  const selectedDriverSet = new Set(
    props.drives
      .filter((d) => selectedIds.value.includes(d.id))
      .map((d) => d.driver.toLowerCase())
  )
  return oauthDrivers.some((drv) => selectedDriverSet.has(drv.toLowerCase()))
}

function applySmartExtrasDefaults() {
  userTouchedOAuthExtra.value = false
  extrasSelection.value = {
    global_proxy: Boolean(extrasSummary.value.global_proxy_active),
    oauth_apps: computeOAuthSmartDefault(),
    union_pools: false,
    favorites: false,
    media_prefs: false
  }
}

function initSelection() {
  // 默认勾选全部非 Crypt 网盘，Crypt 网盘在手机模式默认不勾选但允许手动勾选，在 TV 模式严格禁止。
  const nonCrypt = syncableDrives.value.filter((d) => !d.crypt?.enabled).map((d) => d.id)
  selectedIds.value = [...nonCrypt]
  tvSelectedIds.value = [...nonCrypt]
}

function toggleDrive(id: string) {
  const idx = selectedIds.value.indexOf(id)
  if (idx >= 0) {
    selectedIds.value.splice(idx, 1)
  } else {
    selectedIds.value.push(id)
  }
  if (!userTouchedOAuthExtra.value) {
    extrasSelection.value.oauth_apps = computeOAuthSmartDefault()
  }
}

function toggleBindIP(ip: string) {
  const idx = selectedBindIPs.value.indexOf(ip)
  if (idx >= 0) {
    selectedBindIPs.value.splice(idx, 1)
  } else if (selectedBindIPs.value.length < 3) {
    selectedBindIPs.value.push(ip)
  } else {
    emit('notify', 'warn', '最多同时监听 3 个局域网网卡地址')
  }
}

function toggleTvDrive(d: DriveEntityDTO) {
  if (d.crypt?.enabled) return
  const idx = tvSelectedIds.value.indexOf(d.id)
  if (idx >= 0) {
    tvSelectedIds.value.splice(idx, 1)
  } else {
    tvSelectedIds.value.push(d.id)
  }
}

function toggleImportDrive(id: string) {
  const idx = importSelectedIds.value.indexOf(id)
  if (idx >= 0) {
    importSelectedIds.value.splice(idx, 1)
  } else {
    importSelectedIds.value.push(id)
  }
}

async function revokeCurrentSession(silent = true) {
  const sid = session.value?.session_id
  stopTimers()
  session.value = null
  lanSnapshot.value = null
  activeFrameIdx.value = 0
  if (sid) {
    try {
      await api.revokeSyncMountSession(sid)
      if (!silent) {
        emit('notify', 'info', '已销毁当前同步二维码会话并关闭临时端口')
      }
    } catch {
      // 忽略已过期或已销毁会话
    }
  }
}

function switchTab(next: SyncModalTab) {
  if (activeTab.value === next) return
  if (activeTab.value === 'send_mobile') {
    invalidateSendRequests()
    busy.value = false
    void revokeCurrentSession(true)
  }
  activeTab.value = next
}

async function handleGenerate(overrideMode?: 'lan' | 'offline') {
  if (selectedIds.value.length === 0) {
    emit('notify', 'warn', '请至少选择一个需要同步的网盘')
    return
  }
  const gen = invalidateSendRequests()
  const ctrl = new AbortController()
  sendAbortController = ctrl
  const targetMode = overrideMode || mode.value
  mode.value = targetMode
  busy.value = true
  try {
    if (session.value) {
      await revokeCurrentSession(true)
      if (!isSendGenerationActive(gen)) {
        return
      }
    }
    const res = await api.createSyncMountSession(
      {
        drive_ids: selectedIds.value,
        mode: targetMode,
        ttl_seconds: ttlSeconds.value,
        include_crypt: selectedHasCrypt.value,
        bind_ips:
          targetMode === 'lan' && selectedBindIPs.value.length > 0
            ? selectedBindIPs.value
            : undefined,
        extras: { ...extrasSelection.value }
      },
      ctrl.signal
    )
    if (!isSendGenerationActive(gen)) {
      // 请求已落服务端但弹窗关闭/切标签/代际作废，立即补做吊销关闭残留临时端口。
      if (res?.session_id) {
        void api.revokeSyncMountSession(res.session_id).catch(() => {})
      }
      return
    }
    session.value = res
    mode.value = res.mode
    lanSnapshot.value = null
    activeFrameIdx.value = 0
    autoCycle.value = true
    startSessionTimers(gen)
  } catch (err) {
    if (isAbortError(err) || !isSendGenerationActive(gen)) {
      return
    }
    emit('notify', 'error', err instanceof Error ? err.message : '生成同步二维码失败')
  } finally {
    if (sendAbortController === ctrl) {
      sendAbortController = null
    }
    if (gen === sendGen) {
      busy.value = false
    }
  }
}

async function bootstrapOnOpen() {
  const gen = invalidateSendRequests()
  initSelection()
  resetTvPush()
  resetImport()
  showConfigDrawer.value = false
  mode.value = 'lan'

  const ctrl = new AbortController()
  sendAbortController = ctrl
  try {
    const info = await api.getSyncMountLANIPs(ctrl.signal)
    if (!isSendGenerationActive(gen)) {
      return
    }
    lanInterfaces.value = info.interfaces || []
    selectedBindIPs.value = [...(info.recommended_ips || [])]
    if (info.firewall_hint) {
      firewallHint.value = info.firewall_hint
    }
    if (info.extras_summary) {
      extrasSummary.value = info.extras_summary
    }
    applySmartExtrasDefaults()
    if (selectedBindIPs.value.length === 0) {
      mode.value = 'offline'
    }
  } catch (err) {
    if (isAbortError(err) || !isSendGenerationActive(gen)) {
      return
    }
    lanInterfaces.value = []
    selectedBindIPs.value = []
    applySmartExtrasDefaults()
  } finally {
    if (sendAbortController === ctrl) {
      sendAbortController = null
    }
  }

  // 打开弹窗后立即自动生成局域网单码（或无私网时自动回退离线码），零多余点击。
  if (isSendGenerationActive(gen) && selectedIds.value.length > 0) {
    await handleGenerate(mode.value)
  }
}

async function handleProbeTv() {
  const raw = tvTargetInput.value.trim()
  if (!raw) {
    emit('notify', 'warn', '请先输入电视屏幕上的局域网 IP:端口 或配对链接')
    return
  }
  tvBusy.value = true
  tvProbe.value = null
  try {
    const res = await api.probeSyncMountPush(tvTargetPayload.value)
    tvProbe.value = res
    emit('notify', 'success', `已连接「${res.target_device}」（${res.endpoint}）`)
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '连接目标电视失败')
  } finally {
    tvBusy.value = false
  }
}

async function handlePushToTv() {
  const raw = tvTargetInput.value.trim()
  const pin = tvPinInput.value.replace(/\D/g, '').slice(0, 6)
  if (!raw) {
    emit('notify', 'warn', '请输入电视屏幕上的局域网 IP:端口 或配对链接')
    return
  }
  if (pin.length !== 6) {
    emit('notify', 'warn', '请输入电视屏幕显示的 6 位临时配对口令')
    return
  }
  if (tvSelectedIds.value.length === 0) {
    emit('notify', 'warn', '请至少选择一个普通网盘推送到电视')
    return
  }
  tvBusy.value = true
  try {
    const res = await api.pushSyncMountToPeer({
      ...tvTargetPayload.value,
      pin,
      drive_ids: tvSelectedIds.value,
      include_crypt: false
    })
    tvPushResult.value = res
    emit('notify', 'success', `已向电视同步 ${res.synced_count} 个网盘（已挂载 ${res.mounted_count} 个）`)
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '推送网盘到电视失败')
  } finally {
    tvBusy.value = false
  }
}

function resetTvPush() {
  tvPushResult.value = null
  tvProbe.value = null
  tvPinInput.value = ''
}

function resetImport() {
  importStep.value = 'input'
  importPreview.value = null
  importResult.value = null
  importSelectedIds.value = []
  importSelectedExtras.value = {
    global_proxy: false,
    oauth_apps: false,
    union_pools: false,
    favorites: false,
    media_prefs: false
  }
  importPin.value = ''
}

async function handleImportPreview(withPin?: string) {
  const raw = importInput.value.trim()
  if (!raw) {
    emit('notify', 'warn', '请先粘贴同步链接或上传二维码图片')
    return
  }
  importBusy.value = true
  try {
    const res = await api.previewSyncMount({
      qr_uri: raw,
      pin: withPin?.trim() || undefined
    })
    importPreview.value = res
    if (res.needs_pin) {
      importStep.value = 'pin'
    } else {
      importSelectedIds.value = res.drives.map((d) => d.account_id)
      const ex = res.extras
      importSelectedExtras.value = {
        global_proxy: Boolean(ex?.has_global_proxy),
        oauth_apps: Boolean(ex?.oauth_app_drivers && ex.oauth_app_drivers.length > 0),
        union_pools: Boolean(ex?.union_pool_count && ex.union_pool_count > 0),
        favorites: Boolean(ex?.favorite_count && ex.favorite_count > 0),
        media_prefs: Boolean(ex?.has_media_prefs)
      }
      importStep.value = 'preview'
    }
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '解析同步二维码失败')
  } finally {
    importBusy.value = false
  }
}

async function handleImportImageSelected(ev: Event) {
  const input = ev.target as HTMLInputElement
  const file = input.files?.[0]
  input.value = ''
  if (!file) return
  importBusy.value = true
  try {
    const decoded = await api.decodeSyncMountImage(file)
    importInput.value = decoded.raw_text
    await handleImportPreview()
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '识别二维码图片失败')
    importBusy.value = false
  }
}

async function handleImportApply() {
  const stagingId = importPreview.value?.staging_id
  if (!stagingId || importSelectedIds.value.length === 0) return
  importBusy.value = true
  try {
    const res = await api.applySyncMount({
      staging_id: stagingId,
      selected_account_ids: importSelectedIds.value,
      conflict_policy: importConflictPolicy.value,
      auto_mount: importAutoMount.value,
      selected_extras: hasImportExtras.value ? { ...importSelectedExtras.value } : undefined
    })
    importResult.value = res
    importStep.value = 'result'
    emit('synced')
    emit('notify', 'success', `已导入 ${res.synced_count} 个网盘（已挂载 ${res.mounted_count}）`)
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '导入网盘失败')
  } finally {
    importBusy.value = false
  }
}

async function handleRetryMount(accountId: string) {
  if (!importResult.value || importRetryingIds.value.includes(accountId)) return
  importRetryingIds.value = [...importRetryingIds.value, accountId]
  try {
    await api.mountDrive(accountId, { enable: true })
    const updated = importResult.value.results.map((r) =>
      r.account_id === accountId
        ? { ...r, status: 'synced_mounted' as const, mount_error: '', message: '重试挂载成功，已就绪' }
        : r
    )
    importResult.value = {
      ...importResult.value,
      results: updated,
      mounted_count: updated.filter((r) => r.status === 'synced_mounted').length,
      failed_mount_count: updated.filter(
        (r) => r.status === 'failed' || (r.status === 'synced_pending' && Boolean(r.mount_error))
      ).length
    }
    emit('synced')
    emit('notify', 'success', '重试挂载成功')
  } catch (err) {
    const msg = err instanceof Error ? err.message : '挂载重试失败'
    const updated = importResult.value.results.map((r) =>
      r.account_id === accountId ? { ...r, mount_error: msg } : r
    )
    importResult.value = { ...importResult.value, results: updated }
    emit('notify', 'error', msg)
  } finally {
    importRetryingIds.value = importRetryingIds.value.filter((id) => id !== accountId)
  }
}

async function handleRetryAllMounts() {
  if (!importResult.value) return
  const pendingIds = importResult.value.results
    .filter((r) => r.status === 'synced_pending')
    .map((r) => r.account_id)
  for (const id of pendingIds) {
    await handleRetryMount(id)
  }
}

async function handleCopyText(text: string, okMsg: string) {
  if (!text) return
  try {
    await navigator.clipboard.writeText(text)
    emit('notify', 'success', okMsg)
  } catch {
    emit('notify', 'warn', '剪贴板不可用，请手动核对屏幕显示')
  }
}

async function handleClose() {
  invalidateSendRequests()
  busy.value = false
  await revokeCurrentSession(true)
  emit('close')
}

function stepFrame(delta: number) {
  const n = session.value?.frames.length ?? 0
  if (n <= 1) return
  activeFrameIdx.value = (activeFrameIdx.value + delta + n) % n
}

watch(frameIntervalMs, () => {
  if (session.value && session.value.frame_count > 1) {
    startCycleTimer()
  }
})

watch(
  () => props.open,
  (isOpen) => {
    if (isOpen) {
      activeTab.value = 'send_mobile'
      void bootstrapOnOpen()
    } else {
      invalidateSendRequests()
      busy.value = false
      void revokeCurrentSession(true)
    }
  },
  { immediate: true }
)

onUnmounted(() => {
  invalidateSendRequests()
  busy.value = false
  void revokeCurrentSession(true)
})
</script>

<template>
  <RpSheet :open="open" title="扫码同步（手机 / 电视）" @close="handleClose">
    <div class="rp-sm-wrap">
      <div class="rp-sm-tabs" role="tablist" aria-label="多端同步方向">
        <button
          type="button"
          role="tab"
          :aria-selected="activeTab === 'send_mobile'"
          class="rp-sm-tab"
          :class="{ 'rp-sm-tab--active': activeTab === 'send_mobile' }"
          @click="switchTab('send_mobile')"
        >
          <Smartphone :size="15" :stroke-width="1.7" />
          <span>同步到手机</span>
        </button>
        <button
          type="button"
          role="tab"
          :aria-selected="activeTab === 'push_tv'"
          class="rp-sm-tab"
          :class="{ 'rp-sm-tab--active': activeTab === 'push_tv' }"
          @click="switchTab('push_tv')"
        >
          <Tv :size="15" :stroke-width="1.7" />
          <span>推送到电视</span>
        </button>
        <button
          type="button"
          role="tab"
          :aria-selected="activeTab === 'import_mobile'"
          class="rp-sm-tab"
          :class="{ 'rp-sm-tab--active': activeTab === 'import_mobile' }"
          @click="switchTab('import_mobile')"
        >
          <Upload :size="15" :stroke-width="1.7" />
          <span>从手机导入</span>
        </button>
      </div>

      <!-- Tab 1：同步到手机（默认 LAN 单码秒传，打开即出码） -->
      <template v-if="activeTab === 'send_mobile'">
        <div v-if="syncableDrives.length === 0" class="rp-sm-empty">
          暂无可同步的已挂载网盘，请先添加网盘后再试。
        </div>

        <template v-else>
          <div v-if="session?.fallback_reason" class="rp-sm-notice rp-sm-notice--warn">
            <AlertTriangle :size="15" :stroke-width="1.8" />
            <span>{{ session.fallback_reason }}</span>
          </div>

          <div
            v-if="session"
            class="rp-sm-status-bar"
            :class="{ 'rp-sm-status-bar--ok': lanSnapshot?.status === 'consumed' }"
          >
            <CheckCircle2 v-if="lanSnapshot?.status === 'consumed'" :size="16" :stroke-width="2" />
            <Wifi v-else-if="session.mode === 'lan'" :size="16" :stroke-width="1.8" />
            <QrCode v-else :size="16" :stroke-width="1.8" />
            <span class="rp-sm-status-text">{{ statusLabel }}</span>
            <span
              v-if="lanSnapshot?.status !== 'consumed' && remainingSec > 0"
              class="rp-sm-countdown rp-tabular"
            >
              {{ Math.floor(remainingSec / 60) }}:{{ String(remainingSec % 60).padStart(2, '0') }}
            </span>
          </div>

          <div v-if="busy && !session" class="rp-sm-loading">
            正在自动生成{{ mode === 'lan' ? '局域网单码' : '离线同步二维码' }}…
          </div>

          <div
            v-if="session && lanSnapshot?.status !== 'consumed' && remainingSec > 0"
            class="rp-sm-qr-stage"
          >
            <!-- 独立纯白高对比光学静区容器：深浅色主题均保持纯白底与 16px 静区，二维码 img 严禁圆角裁切 -->
            <div class="rp-sm-qr-frame">
              <img
                v-if="currentFrame"
                :src="currentFrame.qr_data_url"
                alt="RockPan 网盘同步二维码"
                class="rp-sm-qr-img"
              />
            </div>

            <div class="rp-sm-mode-switch-bar">
              <button
                type="button"
                class="rp-btn rp-btn--secondary rp-btn--sm"
                :disabled="busy"
                @click="handleGenerate(session.mode === 'lan' ? 'offline' : 'lan')"
              >
                <QrCode v-if="session.mode === 'lan'" :size="14" />
                <Wifi v-else :size="14" />
                <span>{{ session.mode === 'lan' ? '切换离线二维码' : '切回局域网单码' }}</span>
              </button>
              <button
                type="button"
                class="rp-btn rp-btn--ghost rp-btn--sm"
                @click="showConfigDrawer = !showConfigDrawer"
              >
                <SlidersHorizontal :size="14" />
                <span>调整网盘 / 网卡 / 附加配置（{{ selectedIds.length }} 盘）</span>
                <ChevronUp v-if="showConfigDrawer" :size="14" />
                <ChevronDown v-else :size="14" />
              </button>
            </div>

            <div v-if="session.extras_included?.length" class="rp-sm-extras-badge-row">
              <span>已包含附加配置：{{ formatExtraNames(session.extras_included) }}</span>
            </div>

            <div v-if="session.frame_count > 1" class="rp-sm-frame-block">
              <div class="rp-sm-frame-ctrl">
                <button type="button" class="rp-btn rp-btn--secondary rp-btn--sm" aria-label="上一帧" @click="stepFrame(-1)">
                  <ChevronLeft :size="14" />
                </button>
                <span class="rp-sm-frame-label rp-tabular">
                  喷泉码帧 {{ activeFrameIdx + 1 }} / {{ session.frame_count }}
                  <template v-if="session.source_blocks">
                    （{{ session.source_blocks }} 源块 + {{ session.redundant_frames || 0 }} 冗余帧）
                  </template>
                </span>
                <button type="button" class="rp-btn rp-btn--secondary rp-btn--sm" aria-label="下一帧" @click="stepFrame(1)">
                  <ChevronRight :size="14" />
                </button>
                <button
                  type="button"
                  class="rp-btn rp-btn--ghost rp-btn--sm"
                  @click="autoCycle = !autoCycle"
                >
                  <Pause v-if="autoCycle" :size="14" />
                  <Play v-else :size="14" />
                  <span>{{ autoCycle ? '暂停' : '继续' }}</span>
                </button>
              </div>
              <div class="rp-sm-speed-row">
                <span class="rp-sm-speed-label">轮播速率：</span>
                <button
                  v-for="opt in SPEED_OPTIONS"
                  :key="opt.ms"
                  type="button"
                  class="rp-btn rp-btn--sm"
                  :class="frameIntervalMs === opt.ms ? 'rp-btn--primary' : 'rp-btn--ghost'"
                  @click="frameIntervalMs = opt.ms"
                >
                  {{ opt.label }}
                </button>
              </div>
            </div>

            <div v-if="session.mode === 'offline' && session.pin" class="rp-sm-pin-box">
              <div class="rp-sm-pin-hint">6 位临时同步口令（PIN 不写入二维码，请在手机端输入）</div>
              <div class="rp-sm-pin-row">
                <strong class="rp-sm-pin-val rp-tabular">{{ formattedPin }}</strong>
                <button
                  type="button"
                  class="rp-btn rp-btn--secondary rp-btn--sm"
                  @click="handleCopyText(session.pin || '', '已复制 6 位临时口令')"
                >
                  <Copy :size="14" />
                  <span>复制</span>
                </button>
              </div>
            </div>

            <div v-if="session.mode === 'lan'" class="rp-sm-lan-box">
              <div v-if="session.endpoints?.length" class="rp-sm-lan-info rp-tabular">
                监听地址：{{ session.endpoints.join(' · ') }}
              </div>
              <div class="rp-sm-lan-hint">{{ firewallHint }}</div>
            </div>
          </div>

          <!-- 可展开配置区：网盘、网卡选择、附加配置扩展、有效期 -->
          <div v-if="showConfigDrawer || !session" class="rp-sm-config-panel">
            <div class="rp-sm-mode-row" role="radiogroup" aria-label="同步传输模式">
              <button
                type="button"
                class="rp-sm-mode-card"
                :class="{ 'rp-sm-mode-card--active': mode === 'lan' }"
                @click="mode = 'lan'"
              >
                <Wifi :size="18" :stroke-width="1.7" />
                <div class="rp-sm-mode-text">
                  <strong>局域网单码秒传（推荐）</strong>
                  <span>同 Wi-Fi 单张低密二维码直拉，阅后即焚</span>
                </div>
              </button>
              <button
                type="button"
                class="rp-sm-mode-card"
                :class="{ 'rp-sm-mode-card--active': mode === 'offline' }"
                @click="mode = 'offline'"
              >
                <QrCode :size="18" :stroke-width="1.7" />
                <div class="rp-sm-mode-text">
                  <strong>离线二维码直传（免局域网）</strong>
                  <span>跨网可用，RPSF2 喷泉码抗漏帧 + 6 位数字 PIN</span>
                </div>
              </button>
            </div>

            <div v-if="mode === 'lan' && lanInterfaces.length > 0" class="rp-sm-section">
              <div class="rp-sm-section-head">
                <span>选择局域网监听网卡（最多 3 个，已选 {{ selectedBindIPs.length }}）</span>
              </div>
              <div class="rp-sm-nic-list">
                <label
                  v-for="ifc in lanInterfaces"
                  :key="ifc.ip"
                  class="rp-sm-nic-item"
                  :class="{ 'rp-sm-nic-item--virtual': ifc.kind === 'virtual' }"
                >
                  <input
                    type="checkbox"
                    :checked="selectedBindIPs.includes(ifc.ip)"
                    @change="toggleBindIP(ifc.ip)"
                  />
                  <span class="rp-sm-nic-ip rp-tabular">{{ ifc.ip }}</span>
                  <span class="rp-sm-nic-name">{{ ifc.name || ifc.label }}</span>
                  <span class="rp-sm-nic-tag">{{ formatIfaceKind(ifc.kind) }}</span>
                </label>
              </div>
            </div>

            <div class="rp-sm-section">
              <div class="rp-sm-section-head">
                <span>选择要同步的网盘（已选 {{ selectedIds.length }}）</span>
                <select v-model.number="ttlSeconds" class="rp-select rp-sm-ttl" aria-label="二维码有效期">
                  <option :value="60">有效 1 分钟</option>
                  <option :value="180">有效 3 分钟（推荐）</option>
                  <option :value="300">有效 5 分钟</option>
                </select>
              </div>
              <div class="rp-sm-drive-list">
                <label v-for="d in syncableDrives" :key="d.id" class="rp-sm-drive-item">
                  <input
                    type="checkbox"
                    :checked="selectedIds.includes(d.id)"
                    @change="toggleDrive(d.id)"
                  />
                  <span class="rp-sm-drive-main">
                    <span class="rp-sm-drive-name">{{ d.name }}</span>
                    <span class="rp-sm-drive-meta">{{ d.driver_title || d.driver }}</span>
                  </span>
                  <span v-if="d.crypt?.enabled" class="rp-sm-crypt-badge">
                    <ShieldCheck :size="12" :stroke-width="2" />
                    <span>透明加密 · 默认不选</span>
                  </span>
                </label>
              </div>
            </div>

            <div v-if="hasAnyAvailableExtra" class="rp-sm-section">
              <div class="rp-sm-section-head">
                <span>同步附加配置（端到端加密传输，对端自动重封入 Vault）</span>
              </div>
              <div class="rp-sm-extras-list">
                <label v-if="extrasSummary.has_global_proxy" class="rp-sm-extra-item">
                  <input v-model="extrasSelection.global_proxy" type="checkbox" />
                  <span class="rp-sm-drive-main">
                    <span class="rp-sm-drive-name">全局代理配置</span>
                    <span class="rp-sm-drive-meta">
                      {{ extrasSummary.global_proxy_label || '代理路由与认证配置' }}
                      {{ extrasSummary.global_proxy_active ? '（已启用 · 智能勾选）' : '（当前未启用）' }}
                    </span>
                  </span>
                </label>
                <label v-if="extrasSummary.oauth_app_drivers.length > 0" class="rp-sm-extra-item">
                  <input
                    v-model="extrasSelection.oauth_apps"
                    type="checkbox"
                    @change="userTouchedOAuthExtra = true"
                  />
                  <span class="rp-sm-drive-main">
                    <span class="rp-sm-drive-name">自建 OAuth 开放平台凭据</span>
                    <span class="rp-sm-drive-meta">
                      已配置：{{ extrasSummary.oauth_app_drivers.join('、') }}
                    </span>
                  </span>
                </label>
                <label v-if="extrasSummary.union_pool_count > 0" class="rp-sm-extra-item">
                  <input v-model="extrasSelection.union_pools" type="checkbox" />
                  <span class="rp-sm-drive-main">
                    <span class="rp-sm-drive-name">多盘合并池配置</span>
                    <span class="rp-sm-drive-meta">共 {{ extrasSummary.union_pool_count }} 个合并池</span>
                  </span>
                </label>
                <label v-if="extrasSummary.favorite_count > 0" class="rp-sm-extra-item">
                  <input v-model="extrasSelection.favorites" type="checkbox" />
                  <span class="rp-sm-drive-main">
                    <span class="rp-sm-drive-name">收藏 / 常看目录</span>
                    <span class="rp-sm-drive-meta">共 {{ extrasSummary.favorite_count }} 条收藏路径</span>
                  </span>
                </label>
                <label v-if="extrasSummary.has_media_prefs" class="rp-sm-extra-item">
                  <input v-model="extrasSelection.media_prefs" type="checkbox" />
                  <span class="rp-sm-drive-main">
                    <span class="rp-sm-drive-name">媒体播放偏好</span>
                    <span class="rp-sm-drive-meta">倍速、字幕语言与自动连播设置</span>
                  </span>
                </label>
              </div>
            </div>

            <div class="rp-sm-config-actions">
              <button
                type="button"
                class="rp-btn rp-btn--primary"
                :disabled="busy || selectedIds.length === 0"
                @click="handleGenerate()"
              >
                <RefreshCw :size="14" />
                <span>{{ busy ? '正在重新生成…' : '应用配置并刷新二维码' }}</span>
              </button>
            </div>
          </div>

          <div class="rp-sm-footer">
            <button
              v-if="session?.mode === 'offline' && session?.qr_uri"
              type="button"
              class="rp-btn rp-btn--ghost"
              @click="handleCopyText(session.qr_uri || '', '已复制离线同步链接')"
            >
              <Copy :size="14" />
              <span>复制链接</span>
            </button>
            <button
              type="button"
              class="rp-btn rp-btn--secondary"
              :disabled="busy || selectedIds.length === 0"
              @click="handleGenerate()"
            >
              <RefreshCw :size="14" />
              <span>刷新二维码</span>
            </button>
            <button type="button" class="rp-btn rp-btn--primary" @click="handleClose">
              {{ lanSnapshot?.status === 'consumed' ? '完成' : '立即销毁并关闭' }}
            </button>
          </div>
        </template>
      </template>

      <!-- Tab 2：推送到电视（TV 一键接收） -->
      <template v-else-if="activeTab === 'push_tv'">
        <template v-if="!tvPushResult">
          <p class="rp-sm-desc">
            打开电视端「添加网盘 → 手机 / 电脑一键同步」，输入电视屏幕上显示的局域网地址（或配对链接）与 6 位数字口令即可免密推送。
          </p>

          <div class="rp-sm-field">
            <label class="rp-sm-label" for="rp-tv-target">电视局域网地址或配对链接</label>
            <div class="rp-sm-inline-row">
              <input
                id="rp-tv-target"
                v-model="tvTargetInput"
                type="text"
                class="rp-input"
                placeholder="例如 192.168.1.50:54321 或 rockpan://sync-mount?..."
              />
              <button
                type="button"
                class="rp-btn rp-btn--secondary"
                :disabled="tvBusy || !tvTargetInput.trim()"
                @click="handleProbeTv"
              >
                测试连接
              </button>
            </div>
            <p v-if="tvProbe" class="rp-sm-probe-ok">
              已连接：{{ tvProbe.target_device }}（{{ tvProbe.endpoint }} · 仅接收普通网盘）
            </p>
          </div>

          <div class="rp-sm-field">
            <label class="rp-sm-label" for="rp-tv-pin">电视屏幕显示的 6 位配对口令</label>
            <input
              id="rp-tv-pin"
              v-model="tvPinInput"
              type="text"
              inputmode="numeric"
              maxlength="6"
              class="rp-input rp-sm-pin-input rp-tabular"
              placeholder="输入 6 位数字 PIN"
            />
          </div>

          <div class="rp-sm-section">
            <div class="rp-sm-section-head">
              <span>选择推送到电视的网盘（已选 {{ tvSelectedIds.length }}）</span>
            </div>
            <div class="rp-sm-drive-list">
              <label
                v-for="d in syncableDrives"
                :key="d.id"
                class="rp-sm-drive-item"
                :class="{ 'rp-sm-drive-item--disabled': Boolean(d.crypt?.enabled) }"
              >
                <input
                  type="checkbox"
                  :disabled="Boolean(d.crypt?.enabled)"
                  :checked="!d.crypt?.enabled && tvSelectedIds.includes(d.id)"
                  @change="toggleTvDrive(d)"
                />
                <span class="rp-sm-drive-main">
                  <span class="rp-sm-drive-name">{{ d.name }}</span>
                  <span class="rp-sm-drive-meta">{{ d.driver_title || d.driver }}</span>
                </span>
                <span v-if="d.crypt?.enabled" class="rp-sm-crypt-badge">
                  <ShieldCheck :size="12" :stroke-width="2" />
                  <span>电视端隐私隔离 · 不同步</span>
                </span>
              </label>
            </div>
          </div>

          <div class="rp-sm-footer">
            <button type="button" class="rp-btn rp-btn--ghost" @click="handleClose">取消</button>
            <button
              type="button"
              class="rp-btn rp-btn--primary"
              :disabled="tvBusy || tvSelectedIds.length === 0"
              @click="handlePushToTv"
            >
              <Tv :size="15" :stroke-width="1.7" />
              <span>{{ tvBusy ? '正在加密推送…' : '一键加密推送到电视' }}</span>
            </button>
          </div>
        </template>

        <template v-else>
          <div class="rp-sm-status-bar rp-sm-status-bar--ok">
            <CheckCircle2 :size="16" :stroke-width="2" />
            <span>
              已向「{{ tvPushResult.target_device || 'RockPan TV' }}」同步 {{ tvPushResult.synced_count }} 个网盘（已自动挂载 {{ tvPushResult.mounted_count }}，跳过 {{ tvPushResult.skipped_count }}）
            </span>
          </div>
          <div class="rp-sm-drive-list">
            <div v-for="r in tvPushResult.results" :key="r.account_id + r.vfs_path" class="rp-sm-result-row">
              <div class="rp-sm-drive-main">
                <span class="rp-sm-drive-name">{{ r.label }}（{{ r.vfs_path }}）</span>
                <span class="rp-sm-drive-meta">{{ r.mount_error || r.message || r.status }}</span>
              </div>
            </div>
          </div>
          <div class="rp-sm-footer">
            <button type="button" class="rp-btn rp-btn--secondary" @click="resetTvPush">继续推送其他电视</button>
            <button type="button" class="rp-btn rp-btn--primary" @click="handleClose">完成</button>
          </div>
        </template>
      </template>

      <!-- Tab 3：从手机导入（双向互传） -->
      <template v-else>
        <input
          ref="importFileRef"
          type="file"
          accept="image/*"
          class="rp-sm-hidden-file"
          @change="handleImportImageSelected"
        />

        <template v-if="importStep === 'input'">
          <p class="rp-sm-desc">
            支持上传手机端「分享本机网盘」生成的二维码截图，或粘贴其局域网 / 离线同步链接，快速将手机网盘与配置同步到本机桌面端。
          </p>
          <div class="rp-sm-field">
            <label class="rp-sm-label" for="rp-import-uri">同步链接</label>
            <input
              id="rp-import-uri"
              v-model="importInput"
              type="text"
              class="rp-input"
              placeholder="粘贴 rockpan://sync-mount?... 同步链接"
            />
          </div>
          <div class="rp-sm-footer">
            <button
              type="button"
              class="rp-btn rp-btn--secondary"
              :disabled="importBusy"
              @click="importFileRef?.click()"
            >
              <Upload :size="14" />
              <span>上传二维码截图</span>
            </button>
            <button
              type="button"
              class="rp-btn rp-btn--primary"
              :disabled="importBusy || !importInput.trim()"
              @click="handleImportPreview()"
            >
              {{ importBusy ? '正在解析…' : '解析同步信息' }}
            </button>
          </div>
        </template>

        <template v-else-if="importStep === 'pin'">
          <p class="rp-sm-desc">
            已识别到 {{ importPreview?.drive_count ?? 0 }} 个网盘的离线加密包，请输入手机端显示的 6 位临时数字口令。
          </p>
          <div class="rp-sm-field">
            <label class="rp-sm-label" for="rp-import-pin">6 位数字同步口令</label>
            <input
              id="rp-import-pin"
              v-model="importPin"
              type="text"
              inputmode="numeric"
              maxlength="6"
              class="rp-input rp-sm-pin-input rp-tabular"
              placeholder="输入 6 位数字 PIN"
            />
          </div>
          <div class="rp-sm-footer">
            <button type="button" class="rp-btn rp-btn--ghost" @click="resetImport">返回重填</button>
            <button
              type="button"
              class="rp-btn rp-btn--primary"
              :disabled="importBusy || importPin.replace(/\D/g, '').length !== 6"
              @click="handleImportPreview(importPin)"
            >
              {{ importBusy ? '验证中…' : '验证并预览网盘' }}
            </button>
          </div>
        </template>

        <template v-else-if="importStep === 'preview' && importPreview">
          <div class="rp-sm-status-bar">
            <span>来源：{{ importPreview.source_device || '移动端 RockPan' }}（仅展示脱敏信息）</span>
          </div>
          <div class="rp-sm-drive-list">
            <label v-for="d in importPreview.drives" :key="d.account_id" class="rp-sm-drive-item">
              <input
                type="checkbox"
                :checked="importSelectedIds.includes(d.account_id)"
                @change="toggleImportDrive(d.account_id)"
              />
              <span class="rp-sm-drive-main">
                <span class="rp-sm-drive-name">{{ d.label }}</span>
                <span class="rp-sm-drive-meta">{{ d.driver }} · {{ d.vfs_path }}</span>
              </span>
              <span v-if="d.has_crypt" class="rp-sm-crypt-badge">
                <ShieldCheck :size="12" :stroke-width="2" />
                <span>透明加密</span>
              </span>
            </label>
          </div>

          <div v-if="hasImportExtras && importPreview.extras" class="rp-sm-section">
            <div class="rp-sm-section-head">
              <span>携带的附加配置（可按需勾选导入）</span>
            </div>
            <div class="rp-sm-extras-list">
              <label v-if="importPreview.extras.has_global_proxy" class="rp-sm-extra-item">
                <input v-model="importSelectedExtras.global_proxy" type="checkbox" />
                <span class="rp-sm-drive-main">
                  <span class="rp-sm-drive-name">全局代理配置</span>
                  <span class="rp-sm-drive-meta">{{ importPreview.extras.global_proxy_label || '自动重封入本机 Vault' }}</span>
                </span>
              </label>
              <label v-if="importPreview.extras.oauth_app_drivers?.length" class="rp-sm-extra-item">
                <input v-model="importSelectedExtras.oauth_apps" type="checkbox" />
                <span class="rp-sm-drive-main">
                  <span class="rp-sm-drive-name">自建 OAuth 凭据</span>
                  <span class="rp-sm-drive-meta">{{ importPreview.extras.oauth_app_drivers.join('、') }}</span>
                </span>
              </label>
              <label v-if="importPreview.extras.union_pool_count" class="rp-sm-extra-item">
                <input v-model="importSelectedExtras.union_pools" type="checkbox" />
                <span class="rp-sm-drive-main">
                  <span class="rp-sm-drive-name">多盘合并池</span>
                  <span class="rp-sm-drive-meta">共 {{ importPreview.extras.union_pool_count }} 个</span>
                </span>
              </label>
              <label v-if="importPreview.extras.favorite_count" class="rp-sm-extra-item">
                <input v-model="importSelectedExtras.favorites" type="checkbox" />
                <span class="rp-sm-drive-main">
                  <span class="rp-sm-drive-name">收藏夹目录</span>
                  <span class="rp-sm-drive-meta">共 {{ importPreview.extras.favorite_count }} 条</span>
                </span>
              </label>
              <label v-if="importPreview.extras.has_media_prefs" class="rp-sm-extra-item">
                <input v-model="importSelectedExtras.media_prefs" type="checkbox" />
                <span class="rp-sm-drive-main">
                  <span class="rp-sm-drive-name">媒体播放偏好</span>
                  <span class="rp-sm-drive-meta">倍速、字幕语言与连播设置</span>
                </span>
              </label>
            </div>
          </div>

          <div class="rp-sm-inline-row rp-sm-inline-row--between">
            <select v-model="importConflictPolicy" class="rp-select" aria-label="同名冲突策略">
              <option value="skip">冲突策略：跳过已有</option>
              <option value="overwrite">冲突策略：覆盖更新</option>
              <option value="keep_new">冲突策略：保留并新增</option>
            </select>
            <label class="rp-sm-check-inline">
              <input v-model="importAutoMount" type="checkbox" />
              <span>导入后自动挂载</span>
            </label>
          </div>
          <div class="rp-sm-footer">
            <button type="button" class="rp-btn rp-btn--ghost" @click="resetImport">取消</button>
            <button
              type="button"
              class="rp-btn rp-btn--primary"
              :disabled="importBusy || importSelectedIds.length === 0"
              @click="handleImportApply"
            >
              {{ importBusy ? '正在导入…' : `确认导入（${importSelectedIds.length}）` }}
            </button>
          </div>
        </template>

        <template v-else-if="importStep === 'result' && importResult">
          <div class="rp-sm-status-bar rp-sm-status-bar--ok">
            <CheckCircle2 :size="16" :stroke-width="2" />
            <span>
              已同步 {{ importResult.synced_count }} · 已挂载 {{ importResult.mounted_count }} · 跳过 {{ importResult.skipped_count }} · 待重试 {{ importResult.failed_mount_count }}
              <template v-if="importResult.extras_applied?.length">
                · 附加配置：{{ formatExtraNames(importResult.extras_applied) }}
              </template>
            </span>
            <button
              v-if="hasPendingImportMounts"
              type="button"
              class="rp-btn rp-btn--secondary rp-btn--sm"
              @click="handleRetryAllMounts"
            >
              全部重试挂载
            </button>
          </div>
          <div class="rp-sm-drive-list">
            <div v-for="r in importResult.results" :key="r.account_id + r.vfs_path" class="rp-sm-result-row">
              <div class="rp-sm-drive-main">
                <span class="rp-sm-drive-name">{{ r.label }}（{{ r.vfs_path }}）</span>
                <span class="rp-sm-drive-meta">{{ r.mount_error || r.message || r.status }}</span>
              </div>
              <button
                v-if="r.status === 'synced_pending'"
                type="button"
                class="rp-btn rp-btn--secondary rp-btn--sm"
                :disabled="importRetryingIds.includes(r.account_id)"
                @click="handleRetryMount(r.account_id)"
              >
                <RefreshCw :size="13" />
                <span>{{ importRetryingIds.includes(r.account_id) ? '挂载中…' : '重试挂载' }}</span>
              </button>
            </div>
          </div>
          <div class="rp-sm-footer">
            <button type="button" class="rp-btn rp-btn--secondary" @click="resetImport">继续导入</button>
            <button type="button" class="rp-btn rp-btn--primary" @click="handleClose">完成</button>
          </div>
        </template>
      </template>
    </div>
  </RpSheet>
</template>

<style scoped>
.rp-sm-wrap {
  display: flex;
  flex-direction: column;
  gap: var(--space-4);
}

.rp-sm-tabs {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: var(--space-1);
  padding: var(--space-1);
  border-radius: var(--radius-sm);
  background-color: var(--color-bg-secondary);
  border: 1px solid var(--color-separator);
}

.rp-sm-tab {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  gap: var(--space-1);
  padding: var(--space-2);
  border: 0;
  border-radius: var(--radius-sm);
  background-color: transparent;
  color: var(--color-label-secondary);
  font-size: var(--text-caption);
  font-weight: 600;
  cursor: pointer;
}

.rp-sm-tab--active {
  background-color: var(--color-accent-tint);
  color: var(--color-accent-text);
}

.rp-sm-desc {
  margin: 0;
  font-size: var(--text-caption);
  color: var(--color-label-secondary);
}

.rp-sm-notice {
  display: flex;
  align-items: center;
  gap: var(--space-2);
  padding: var(--space-2) var(--space-3);
  border-radius: var(--radius-sm);
  font-size: var(--text-caption);
}

.rp-sm-notice--warn {
  background-color: var(--color-orange-tint);
  color: var(--color-orange-text);
}

.rp-sm-loading {
  padding: var(--space-8) var(--space-4);
  text-align: center;
  font-size: var(--text-subheadline);
  color: var(--color-label-secondary);
}

.rp-sm-mode-row {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: var(--space-2);
}

.rp-sm-mode-card {
  display: flex;
  align-items: flex-start;
  gap: var(--space-2);
  padding: var(--space-3);
  border: 1px solid var(--color-separator);
  border-radius: var(--radius-sm);
  background-color: var(--color-bg-secondary);
  color: var(--color-label-primary);
  text-align: left;
  cursor: pointer;
}

.rp-sm-mode-card--active {
  border-color: var(--color-accent);
  background-color: var(--color-accent-tint);
  color: var(--color-accent-text);
}

.rp-sm-mode-text {
  display: flex;
  flex-direction: column;
  gap: var(--space-1);
  font-size: var(--text-caption);
}

.rp-sm-config-panel {
  display: flex;
  flex-direction: column;
  gap: var(--space-3);
  padding: var(--space-3);
  border-radius: var(--radius-sm);
  border: 1px solid var(--color-separator);
  background-color: var(--color-bg-secondary);
}

.rp-sm-config-actions {
  display: flex;
  justify-content: flex-end;
}

.rp-sm-section,
.rp-sm-field {
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
}

.rp-sm-label {
  font-size: var(--text-subheadline);
  font-weight: 600;
  color: var(--color-label-primary);
}

.rp-sm-inline-row {
  display: flex;
  align-items: center;
  gap: var(--space-2);
}

.rp-sm-inline-row .rp-input {
  flex: 1;
}

.rp-sm-inline-row--between {
  justify-content: space-between;
  flex-wrap: wrap;
}

.rp-sm-check-inline {
  display: inline-flex;
  align-items: center;
  gap: var(--space-2);
  font-size: var(--text-caption);
  color: var(--color-label-primary);
}

.rp-sm-probe-ok {
  margin: 0;
  font-size: var(--text-caption);
  color: var(--color-green-text, var(--color-accent-text));
}

.rp-sm-pin-input {
  letter-spacing: 0.25rem;
  font-weight: 600;
}

.rp-sm-section-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-2);
  font-size: var(--text-subheadline);
  font-weight: 600;
  color: var(--color-label-primary);
}

.rp-sm-ttl {
  min-width: 9rem;
}

.rp-sm-drive-list,
.rp-sm-extras-list,
.rp-sm-nic-list {
  display: flex;
  flex-direction: column;
  gap: var(--space-1);
  max-height: 13rem;
  overflow-y: auto;
  padding: var(--space-2);
  border-radius: var(--radius-sm);
  border: 1px solid var(--color-separator);
  background-color: var(--color-bg-base);
}

.rp-sm-drive-item,
.rp-sm-extra-item,
.rp-sm-nic-item,
.rp-sm-result-row {
  display: flex;
  align-items: center;
  gap: var(--space-2);
  padding: var(--space-2);
  border-radius: var(--radius-sm);
  font-size: var(--text-subheadline);
}

.rp-sm-drive-item,
.rp-sm-extra-item,
.rp-sm-nic-item {
  cursor: pointer;
}

.rp-sm-nic-item--virtual {
  opacity: 0.75;
}

.rp-sm-nic-ip {
  font-family: var(--font-mono);
  font-weight: 600;
  color: var(--color-label-primary);
}

.rp-sm-nic-name {
  flex: 1;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-size: var(--text-caption);
  color: var(--color-label-secondary);
}

.rp-sm-nic-tag {
  padding: var(--space-1) var(--space-2);
  border-radius: var(--radius-xs);
  background-color: var(--color-bg-subtle);
  color: var(--color-label-secondary);
  font-size: var(--text-caption);
}

.rp-sm-drive-item--disabled {
  opacity: 0.65;
  cursor: not-allowed;
}

.rp-sm-drive-main {
  display: flex;
  flex-direction: column;
  flex: 1;
  min-width: 0;
}

.rp-sm-drive-name {
  font-weight: 600;
  color: var(--color-label-primary);
}

.rp-sm-drive-meta {
  font-size: var(--text-caption);
  color: var(--color-label-secondary);
}

.rp-sm-crypt-badge {
  display: inline-flex;
  align-items: center;
  gap: var(--space-1);
  padding: var(--space-1) var(--space-2);
  border-radius: var(--radius-sm);
  background-color: var(--color-orange-tint);
  color: var(--color-orange-text);
  font-size: var(--text-caption);
}

.rp-sm-empty {
  margin: 0;
  padding: var(--space-4);
  text-align: center;
  font-size: var(--text-caption);
  color: var(--color-label-secondary);
}

.rp-sm-status-bar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: var(--space-2);
  padding: var(--space-2) var(--space-3);
  border-radius: var(--radius-sm);
  background-color: var(--color-accent-tint);
  color: var(--color-accent-text);
  font-size: var(--text-caption);
}

.rp-sm-status-text {
  flex: 1;
  min-width: 0;
}

.rp-sm-status-bar--ok {
  background-color: var(--color-green-tint, var(--color-accent-tint));
  color: var(--color-green-text, var(--color-accent-text));
}

.rp-sm-countdown {
  font-weight: 700;
}

.rp-sm-qr-stage {
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: var(--space-3);
}

/* 独立纯白光学静区：无论深浅色主题，始终保持纯白底色与 16px 静区 */
.rp-sm-qr-frame {
  padding: var(--space-4);
  background-color: var(--color-accent-contrast);
  border-radius: var(--radius-md);
  border: 1px solid var(--color-separator-strong);
  box-shadow: var(--shadow-card);
  display: inline-flex;
  align-items: center;
  justify-content: center;
}

/* 二维码图像本体严禁 border-radius 裁切，保持 >= 360px 且像素锐利 */
.rp-sm-qr-img {
  display: block;
  width: 22.5rem;
  height: auto;
  max-width: 100%;
  aspect-ratio: 1 / 1;
  border-radius: 0;
  image-rendering: pixelated;
}

.rp-sm-mode-switch-bar {
  display: flex;
  align-items: center;
  justify-content: center;
  flex-wrap: wrap;
  gap: var(--space-2);
}

.rp-sm-extras-badge-row {
  font-size: var(--text-caption);
  color: var(--color-accent-text);
  background-color: var(--color-accent-tint);
  padding: var(--space-1) var(--space-3);
  border-radius: var(--radius-pill);
  text-align: center;
}

.rp-sm-frame-block {
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: var(--space-2);
}

.rp-sm-frame-ctrl,
.rp-sm-speed-row {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  justify-content: center;
  gap: var(--space-2);
}

.rp-sm-frame-label,
.rp-sm-speed-label {
  font-size: var(--text-caption);
  font-weight: 600;
  color: var(--color-label-secondary);
}

.rp-sm-pin-box {
  width: 100%;
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: var(--space-1);
  padding: var(--space-3);
  border-radius: var(--radius-sm);
  background-color: var(--color-bg-secondary);
  border: 1px solid var(--color-separator);
}

.rp-sm-pin-hint {
  font-size: var(--text-caption);
  color: var(--color-label-secondary);
}

.rp-sm-pin-row {
  display: flex;
  align-items: center;
  gap: var(--space-3);
}

.rp-sm-pin-val {
  font-family: var(--font-mono);
  font-size: var(--text-large-title);
  font-weight: 700;
  letter-spacing: 0.2em;
  color: var(--color-label-primary);
}

.rp-sm-lan-box {
  width: 100%;
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: var(--space-1);
  padding: var(--space-2) var(--space-3);
  border-radius: var(--radius-sm);
  background-color: var(--color-bg-secondary);
  border: 1px solid var(--color-separator);
}

.rp-sm-lan-info {
  font-family: var(--font-mono);
  font-size: var(--text-caption);
  color: var(--color-label-primary);
  text-align: center;
}

.rp-sm-lan-hint {
  font-size: var(--text-caption);
  color: var(--color-label-secondary);
  text-align: center;
}

.rp-sm-hidden-file {
  display: none;
}

.rp-sm-footer {
  display: flex;
  justify-content: flex-end;
  flex-wrap: wrap;
  gap: var(--space-2);
}

@media (max-width: 600px) {
  .rp-sm-mode-row,
  .rp-sm-tabs {
    grid-template-columns: minmax(0, 1fr);
  }
  .rp-sm-qr-img {
    width: 18rem;
    height: auto;
  }
}
</style>
