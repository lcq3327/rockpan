<script setup lang="ts">
import { computed, onUnmounted, ref, watch } from 'vue'
import {
  CheckCircle2,
  ChevronLeft,
  ChevronRight,
  Copy,
  Pause,
  Play,
  QrCode,
  RefreshCw,
  ShieldCheck,
  Smartphone,
  Tv,
  Upload,
  Wifi
} from 'lucide-vue-next'
import {
  api,
  type DriveEntityDTO,
  type SyncMountApplyResponseDTO,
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

// ---- Tab 1：同步到手机（发送二维码） ----
const selectedIds = ref<string[]>([])
const mode = ref<'offline' | 'lan'>('offline')
const ttlSeconds = ref(180)
const busy = ref(false)
const session = ref<SyncMountSessionCreateDTO | null>(null)
const lanSnapshot = ref<SyncMountSessionSnapshotDTO | null>(null)
const nowUnix = ref(Math.floor(Date.now() / 1000))
const activeFrameIdx = ref(0)
const autoCycle = ref(true)
const frameIntervalMs = ref<CycleSpeedMs>(450)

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
const importConflictPolicy = ref<'skip' | 'overwrite' | 'keep_new'>('skip')
const importAutoMount = ref(true)
const importResult = ref<SyncMountApplyResponseDTO | null>(null)
const importBusy = ref(false)
const importRetryingIds = ref<string[]>([])
const importFileRef = ref<HTMLInputElement | null>(null)

let tickTimer: number | null = null
let cycleTimer: number | null = null
let pollTimer: number | null = null

const syncableDrives = computed(() =>
  props.drives.filter((d) => !d.is_temp_share && !d.is_union_pool)
)

const selectedHasCrypt = computed(() =>
  props.drives.some((d) => selectedIds.value.includes(d.id) && Boolean(d.crypt?.enabled))
)

const remainingSec = computed(() => {
  if (!session.value) return 0
  return Math.max(0, session.value.expires_at - nowUnix.value)
})

const currentFrame = computed(() => {
  const s = session.value
  if (!s || !s.frames || s.frames.length === 0) return null
  return s.frames[activeFrameIdx.value % s.frames.length]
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
      return mode.value === 'offline'
        ? '请使用手机 RockPan 扫描二维码并输入下方 6 位数字口令'
        : '等待手机扫码连接局域网临时端口…'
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
}

function startSessionTimers() {
  stopTimers()
  nowUnix.value = Math.floor(Date.now() / 1000)
  tickTimer = window.setInterval(() => {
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
      try {
        const snap = await api.getSyncMountSession(sid)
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
        // 会话结束或已被清理时停止轮询
      }
    }, 1500)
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
  session.value = null
  lanSnapshot.value = null
  activeFrameIdx.value = 0
}

function switchTab(next: SyncModalTab) {
  if (activeTab.value === next) return
  if (activeTab.value === 'send_mobile' && session.value) {
    void revokeCurrentSession(true)
  }
  activeTab.value = next
}

async function handleGenerate() {
  if (selectedIds.value.length === 0) {
    emit('notify', 'warn', '请至少选择一个需要同步的网盘')
    return
  }
  busy.value = true
  try {
    if (session.value) {
      await revokeCurrentSession(true)
    }
    const res = await api.createSyncMountSession({
      drive_ids: selectedIds.value,
      mode: mode.value,
      ttl_seconds: ttlSeconds.value,
      include_crypt: selectedHasCrypt.value
    })
    session.value = res
    lanSnapshot.value = null
    activeFrameIdx.value = 0
    autoCycle.value = true
    startSessionTimers()
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '生成同步二维码失败')
  } finally {
    busy.value = false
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
      auto_mount: importAutoMount.value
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
      initSelection()
      resetTvPush()
      resetImport()
    } else {
      void revokeCurrentSession(true)
    }
  },
  { immediate: true }
)

onUnmounted(() => {
  void revokeCurrentSession(true)
})
</script>

<template>
  <RpSheet :open="open" title="多端网盘同步（手机 / 电视）" @close="handleClose">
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

      <!-- Tab 1：同步到手机（发送二维码） -->
      <template v-if="activeTab === 'send_mobile'">
        <template v-if="!session">
          <p class="rp-sm-desc">
            将当前桌面端已挂载的网盘配置与访问凭证安全加密后生成二维码；手机扫码后脱离电脑独立直连并自动挂载。
          </p>

          <div class="rp-sm-mode-row" role="radiogroup" aria-label="同步传输模式">
            <button
              type="button"
              class="rp-sm-mode-card"
              :class="{ 'rp-sm-mode-card--active': mode === 'offline' }"
              @click="mode = 'offline'"
            >
              <QrCode :size="18" :stroke-width="1.7" />
              <div class="rp-sm-mode-text">
                <strong>离线二维码直传（推荐）</strong>
                <span>免局域网，大载荷自动分片轮播 + 6 位数字 PIN</span>
              </div>
            </button>
            <button
              type="button"
              class="rp-sm-mode-card"
              :class="{ 'rp-sm-mode-card--active': mode === 'lan' }"
              @click="mode = 'lan'"
            >
              <Wifi :size="18" :stroke-width="1.7" />
              <div class="rp-sm-mode-text">
                <strong>局域网一次性同步（备选）</strong>
                <span>同 Wi-Fi 单码直拉，服务端阅后即焚并回显进度</span>
              </div>
            </button>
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
              <p v-if="syncableDrives.length === 0" class="rp-sm-empty">
                暂无可同步的已挂载网盘，请先添加网盘后再试。
              </p>
            </div>
          </div>

          <div class="rp-sm-footer">
            <button type="button" class="rp-btn rp-btn--ghost" @click="handleClose">取消</button>
            <button
              type="button"
              class="rp-btn rp-btn--primary"
              :disabled="busy || selectedIds.length === 0"
              @click="handleGenerate"
            >
              <Smartphone :size="15" :stroke-width="1.7" />
              <span>{{ busy ? '正在加密生成…' : '生成同步二维码' }}</span>
            </button>
          </div>
        </template>

        <template v-else>
          <div class="rp-sm-status-bar" :class="{ 'rp-sm-status-bar--ok': lanSnapshot?.status === 'consumed' }">
            <CheckCircle2 v-if="lanSnapshot?.status === 'consumed'" :size="16" :stroke-width="2" />
            <span>{{ statusLabel }}</span>
            <span v-if="lanSnapshot?.status !== 'consumed' && remainingSec > 0" class="rp-sm-countdown rp-tabular">
              {{ Math.floor(remainingSec / 60) }}:{{ String(remainingSec % 60).padStart(2, '0') }}
            </span>
          </div>

          <div v-if="lanSnapshot?.status !== 'consumed' && remainingSec > 0" class="rp-sm-qr-stage">
            <img
              v-if="currentFrame"
              :src="currentFrame.qr_data_url"
              alt="RockPan 网盘同步二维码"
              class="rp-sm-qr-img"
            />

            <div v-if="session.frame_count > 1" class="rp-sm-frame-block">
              <div class="rp-sm-frame-ctrl">
                <button type="button" class="rp-btn rp-btn--secondary rp-btn--sm" @click="stepFrame(-1)">
                  <ChevronLeft :size="14" />
                </button>
                <span class="rp-sm-frame-label rp-tabular">
                  动态分片 {{ activeFrameIdx + 1 }} / {{ session.frame_count }}
                </span>
                <button type="button" class="rp-btn rp-btn--secondary rp-btn--sm" @click="stepFrame(1)">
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
              <div class="rp-sm-pin-hint">6 位临时同步口令（PIN 不会写入二维码，请在手机端输入）</div>
              <div class="rp-sm-pin-row">
                <strong class="rp-sm-pin-val rp-tabular">{{ session.pin }}</strong>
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

            <div v-if="session.mode === 'lan' && session.endpoints?.length" class="rp-sm-lan-info">
              监听地址：{{ session.endpoints.join(' · ') }}（临时端到端加密端口，完成即关）
            </div>
          </div>

          <div class="rp-sm-footer">
            <button
              v-if="session.mode === 'offline' && session.qr_uri"
              type="button"
              class="rp-btn rp-btn--ghost"
              @click="handleCopyText(session.qr_uri || '', '已复制离线同步链接')"
            >
              <Copy :size="14" />
              <span>复制链接</span>
            </button>
            <button type="button" class="rp-btn rp-btn--secondary" :disabled="busy" @click="handleGenerate">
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
            支持上传手机端「分享本机网盘」生成的二维码截图，或粘贴其离线 / 局域网同步链接，快速将手机网盘同步到本机桌面端。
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
  padding: 0.25rem;
  border-radius: var(--radius-sm);
  background-color: var(--color-bg-secondary);
  border: 1px solid var(--color-separator);
}

.rp-sm-tab {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  gap: 0.375rem;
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
  gap: 0.125rem;
  font-size: var(--text-caption);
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
  font-size: var(--text-subheadline);
  font-weight: 600;
}

.rp-sm-ttl {
  min-width: 9rem;
}

.rp-sm-drive-list {
  display: flex;
  flex-direction: column;
  gap: var(--space-1);
  max-height: 14rem;
  overflow-y: auto;
  padding: var(--space-2);
  border-radius: var(--radius-sm);
  border: 1px solid var(--color-separator);
  background-color: var(--color-bg-secondary);
}

.rp-sm-drive-item,
.rp-sm-result-row {
  display: flex;
  align-items: center;
  gap: var(--space-2);
  padding: var(--space-2);
  border-radius: var(--radius-sm);
  font-size: var(--text-subheadline);
}

.rp-sm-drive-item {
  cursor: pointer;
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
  gap: 0.25rem;
  padding: 0.125rem var(--space-2);
  border-radius: var(--radius-sm);
  background-color: var(--color-orange-tint);
  color: var(--color-orange-text);
  font-size: var(--text-caption);
}

.rp-sm-empty {
  margin: 0;
  padding: var(--space-3);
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

.rp-sm-qr-img {
  width: 17.5rem;
  height: 17.5rem;
  border-radius: var(--radius-md);
  border: 1px solid var(--color-separator);
  background-color: var(--color-bg-tertiary);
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
  font-size: var(--text-title-1);
  letter-spacing: 0.25rem;
  color: var(--color-label-primary);
}

.rp-sm-lan-info {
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
}
</style>
