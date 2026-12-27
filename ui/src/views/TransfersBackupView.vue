<script setup lang="ts">
import { computed, defineAsyncComponent, onMounted, onUnmounted, ref, watch } from 'vue'
import {
  AlertTriangle,
  ArrowDownToLine,
  ArrowLeftRight,
  ArrowUpFromLine,
  ChevronDown,
  ChevronUp,
  CloudDownload,
  FolderOpen,
  FolderSync,
  Plus,
  RefreshCw,
  RotateCcw,
  SlidersHorizontal,
  Trash2
} from 'lucide-vue-next'
import {
  api,
  type AccountItem,
  type BackupJobItem,
  type CloudConflictPolicy,
  type DriveEntityDTO,
  type MountItem,
  type NetworkPolicyDTO,
  type PerfTuningDTO,
  type XferEngineSummary,
  type XferSpeedTier,
  type XferTaskItem
} from '../api/client'
import { p5Api } from '../api/p5'
import { listSyncPairs } from '../api/p6'
import {
  computeLocalUploadPercent,
  useLocalUploadQueue,
  type LocalUploadTask
} from '../composables/useLocalUploadQueue'
import RpInsetList from '../components/RpInsetList.vue'
import RpProgressRing from '../components/RpProgressRing.vue'
import RpSegmented, { type SegmentedOption } from '../components/RpSegmented.vue'
import RpSheet from '../components/RpSheet.vue'
import BackupJobsPanel from '../components/transfers/BackupJobsPanel.vue'
import NewTransferTaskSheet from '../components/transfers/NewTransferTaskSheet.vue'
import TransferPolicyControls from '../components/transfers/TransferPolicyControls.vue'

const AutoRulesPanel = defineAsyncComponent(
  () => import('../components/transfers/AutoRulesPanel.vue')
)
const SyncPairsPanel = defineAsyncComponent(
  () => import('../components/SyncPairsPanel.vue')
)
const OfflineDownloadSheet = defineAsyncComponent(
  () => import('../components/OfflineDownloadSheet.vue')
)

const props = withDefaults(
  defineProps<{
    drives?: DriveEntityDTO[]
    accounts: AccountItem[]
    mounts: MountItem[]
    selectedTaskId?: string | null
    selectedLocalTaskId?: string | null
    refreshTick?: number
    layoutMode?: 'desktop' | 'tablet' | 'phone'
  }>(),
  {
    layoutMode: 'desktop'
  }
)

const emit = defineEmits<{
  notify: [tone: 'info' | 'success' | 'warn' | 'error', msg: string]
  activeCount: [count: number]
  telemetry: [payload: { tasks: XferTaskItem[]; summary: XferEngineSummary | null }]
  selectTask: [task: XferTaskItem]
  selectLocalTask: [task: LocalUploadTask]
  taskDeleted: [taskId: string]
  localTaskRemoved: [taskId: string]
  openDriveDir: [payload: { driveId: string; path: string }]
}>()

type TransferSegment = 'active' | 'done' | 'backup' | 'sync' | 'rules'

const activeSegment = ref<TransferSegment>('active')
const tasks = ref<XferTaskItem[]>([])
const backupJobs = ref<BackupJobItem[]>([])
const syncPairsCount = ref(0)
const autoRulesCount = ref(0)
const activeOfflineCount = ref(0)
const vfsAllowDelete = ref(false)
const showOfflineSheet = ref(false)
const loading = ref(false)
const busy = ref(false)

const speedTier = ref<XferSpeedTier>('normal')
const activeChunkWorkers = ref(0)
const tierBusy = ref(false)
const globalDownKBs = ref(0)
const globalUpKBs = ref(0)
const limitsBusy = ref(false)
const networkPolicy = ref<NetworkPolicyDTO>({
  wifi_only: false,
  network_type: 'unknown',
  metered: false,
  paused_by_network: false,
  blocked: false
})
const networkPolicyBusy = ref(false)
const cloudConflictPolicy = ref<CloudConflictPolicy>('rename')
const cloudConflictBusy = ref(false)
const perfTuning = ref<PerfTuningDTO | null>(null)
const perfBusy = ref(false)
const liveSummary = ref<XferEngineSummary | null>(null)

const limitTargetTask = ref<XferTaskItem | null>(null)
const taskLimitKBs = ref(0)
const taskLimitBusy = ref(false)
const deleteConfirmTask = ref<XferTaskItem | null>(null)
const showTaskSheet = ref(false)
const backupPanelRef = ref<InstanceType<typeof BackupJobsPanel> | null>(null)

const taskLimitPresets = [
  { label: '跟随全局 (0)', kbps: 0 },
  { label: '256 KB/s', kbps: 256 },
  { label: '512 KB/s', kbps: 512 },
  { label: '1 MB/s', kbps: 1024 },
  { label: '5 MB/s', kbps: 5120 },
  { label: '10 MB/s', kbps: 10240 }
]

let pollTimer: number | null = null

const localUploads = useLocalUploadQueue()
const expandedLocalIds = ref<Set<string>>(new Set())
const localFileFilters = ref<Record<string, 'all' | 'active' | 'failed' | 'done'>>({})
const localFileLimits = ref<Record<string, number>>({})
const FILE_PAGE_STEP = 50

const activeTasks = computed(() => tasks.value.filter((t) => t.status !== 'done'))
const doneTasks = computed(() => tasks.value.filter((t) => t.status === 'done'))
const displayedTasks = computed(() =>
  activeSegment.value === 'done' ? doneTasks.value : activeTasks.value
)
const displayedLocalTasks = computed(() =>
  activeSegment.value === 'done' ? localUploads.doneTasks.value : localUploads.activeTasks.value
)
const totalActiveCount = computed(
  () => activeTasks.value.length + localUploads.activeTasks.value.length
)
const totalDoneCount = computed(
  () => doneTasks.value.length + localUploads.doneTasks.value.length
)

const segmentOptions = computed<SegmentedOption[]>(() => [
  { value: 'active', label: '进行中', count: totalActiveCount.value },
  { value: 'done', label: '已完成', count: totalDoneCount.value },
  { value: 'backup', label: '自动备份', count: backupJobs.value.length },
  { value: 'sync', label: '双向同步', count: syncPairsCount.value },
  { value: 'rules', label: '自动整理', count: autoRulesCount.value }
])

const runningOrQueuedCount = computed(
  () => tasks.value.filter((t) => t.status === 'running' || t.status === 'queued').length
)
const hasDoneTasks = computed(
  () => doneTasks.value.length > 0 || localUploads.doneTasks.value.length > 0
)

const throughputSummaryText = computed(() => {
  const down = liveSummary.value?.total_download_bps ?? 0
  const up = (liveSummary.value?.total_upload_bps ?? 0) + localUploads.totalUploadBps.value
  if (down <= 0 && up <= 0) return '0 B/s'
  const parts: string[] = []
  if (down > 0) parts.push(`↓ ${formatSpeed(down)}`)
  if (up > 0) parts.push(`↑ ${formatSpeed(up)}`)
  return parts.join(' · ')
})

function localTaskStatusLabel(status: LocalUploadTask['status']): string {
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

function localTaskRingStatus(
  status: LocalUploadTask['status']
): 'queued' | 'running' | 'paused' | 'done' | 'failed' {
  switch (status) {
    case 'scanning':
      return 'queued'
    case 'uploading':
      return 'running'
    case 'paused':
      return 'paused'
    case 'done':
      return 'done'
    default:
      return 'failed'
  }
}

function localFileStatusLabel(status: LocalUploadTask['files'][number]['status']): string {
  switch (status) {
    case 'pending':
      return '排队'
    case 'uploading':
      return '上传中'
    case 'done':
      return '完成'
    case 'skipped':
      return '已跳过'
    case 'failed':
      return '失败'
    case 'cancelled':
      return '已取消'
  }
}

function toggleLocalExpanded(taskId: string) {
  const next = new Set(expandedLocalIds.value)
  if (next.has(taskId)) next.delete(taskId)
  else next.add(taskId)
  expandedLocalIds.value = next
}

function getLocalFileFilter(taskId: string): 'all' | 'active' | 'failed' | 'done' {
  return localFileFilters.value[taskId] || 'all'
}

function setLocalFileFilter(taskId: string, val: 'all' | 'active' | 'failed' | 'done') {
  localFileFilters.value = { ...localFileFilters.value, [taskId]: val }
}

function getLocalFilteredFiles(task: LocalUploadTask) {
  const flt = getLocalFileFilter(task.id)
  if (flt === 'all') return task.files
  if (flt === 'active') return task.files.filter((f) => f.status === 'pending' || f.status === 'uploading')
  if (flt === 'failed') return task.files.filter((f) => f.status === 'failed')
  return task.files.filter((f) => f.status === 'done' || f.status === 'skipped')
}

function getLocalVisibleFiles(task: LocalUploadTask) {
  const lim = localFileLimits.value[task.id] || FILE_PAGE_STEP
  return getLocalFilteredFiles(task).slice(0, lim)
}

function loadMoreLocalFiles(taskId: string) {
  const cur = localFileLimits.value[taskId] || FILE_PAGE_STEP
  localFileLimits.value = { ...localFileLimits.value, [taskId]: cur + FILE_PAGE_STEP }
}

function handleLocalRingToggle(task: LocalUploadTask) {
  if (task.status === 'scanning' || task.status === 'uploading') {
    localUploads.pauseTask(task.id)
  } else if (task.status === 'paused') {
    localUploads.resumeTask(task.id)
  } else if (task.status === 'partial_failed' || task.status === 'failed') {
    localUploads.retryFailedTask(task.id)
  }
}

function handleRemoveLocalTask(task: LocalUploadTask) {
  if (task.status === 'scanning' || task.status === 'uploading') {
    localUploads.cancelTask(task.id)
    return
  }
  localUploads.removeTask(task.id)
  emit('localTaskRemoved', task.id)
}

function readableDriveName(accId?: string, vfsPath?: string): string {
  let matchedAccId = accId || ''
  if (!matchedAccId && vfsPath) {
    const clean = vfsPath.replace(/\\/g, '/')
    const m = props.mounts.find(
      (item) => clean === item.vfs_path || clean.startsWith(item.vfs_path + '/')
    )
    if (m) matchedAccId = m.account_id
  }
  if (matchedAccId) {
    const drv = props.drives?.find((d) => !d.is_temp_share && !d.is_union_pool && d.id === matchedAccId)
    if (drv) return drv.name || drv.driver_title || '我的网盘'
    const acc = props.accounts.find((a) => a.id === matchedAccId)
    if (acc) return acc.label || acc.driver
  }
  return '我的网盘'
}

function bytesPerSecToKBs(bps?: number): number {
  if (!bps || bps <= 0) return 0
  return Math.round(bps / 1024)
}

function kbsToBytesPerSec(kbs: number): number {
  if (!Number.isFinite(kbs) || kbs <= 0) return 0
  return Math.round(kbs) * 1024
}

async function loadData(silent = false) {
  if (!silent) loading.value = true
  try {
    const [tRes, bRes, limRes, polRes, cloudRes, rulesRes, offRes, vfsSetRes, syncRes, perfRes] = await Promise.all([
      api.listXferTasks(),
      api.listBackupJobs(),
      api.getXferLimits().catch(() => null),
      api.getNetworkPolicy().catch(() => null),
      api.getCloudXferSettings().catch(() => null),
      p5Api.listAutoRules().catch(() => ({ rules: [] })),
      p5Api.listOfflineTasks().catch(() => ({ tasks: [] })),
      api.getVFSSettings().catch(() => ({ allow_delete: false })),
      listSyncPairs().catch(() => ({ pairs: [] })),
      api.getPerfTuning().catch(() => null)
    ])
    if (perfRes) {
      perfTuning.value = perfRes
    }
    const taskList = Array.isArray(tRes?.tasks) ? tRes.tasks : []
    const jobList = Array.isArray(bRes?.jobs) ? bRes.jobs : []
    tasks.value = taskList
    backupJobs.value = jobList
    syncPairsCount.value = Array.isArray(syncRes?.pairs) ? syncRes.pairs.length : 0
    autoRulesCount.value = Array.isArray(rulesRes?.rules) ? rulesRes.rules.length : 0
    activeOfflineCount.value = Array.isArray(offRes?.tasks)
      ? offRes.tasks.filter(
          (ot) => ot.status === 'queued' || ot.status === 'running' || ot.status === 'uploading'
        ).length
      : 0
    vfsAllowDelete.value = Boolean(vfsSetRes?.allow_delete)
    liveSummary.value = tRes?.summary ?? null
    if (tRes?.speed_tier) {
      speedTier.value = tRes.speed_tier
    }
    if (typeof tRes?.active_chunk_workers === 'number') {
      activeChunkWorkers.value = tRes.active_chunk_workers
    }
    if (limRes && typeof limRes.global_download_bps === 'number') {
      globalDownKBs.value = bytesPerSecToKBs(limRes.global_download_bps)
      globalUpKBs.value = bytesPerSecToKBs(limRes.global_upload_bps)
    }
    if (polRes && typeof polRes.wifi_only === 'boolean') {
      networkPolicy.value = {
        wifi_only: polRes.wifi_only,
        network_type: polRes.network_type || 'unknown',
        metered: Boolean(polRes.metered),
        paused_by_network: Boolean(polRes.paused_by_network),
        blocked: Boolean(polRes.blocked ?? polRes.paused_by_network)
      }
    }
    if (cloudRes?.default_conflict_policy) {
      cloudConflictPolicy.value = cloudRes.default_conflict_policy
    }
    emit('activeCount', runningOrQueuedCount.value)
    emit('telemetry', {
      tasks: taskList,
      summary: tRes?.summary ?? null
    })
  } catch (err) {
    if (!silent) {
      emit('notify', 'error', err instanceof Error ? err.message : '读取传输队列失败')
    }
  } finally {
    if (!silent) loading.value = false
  }
}

watch(
  () => props.refreshTick,
  () => {
    void loadData(true)
  }
)

onMounted(() => {
  void loadData()
  pollTimer = window.setInterval(() => {
    if (runningOrQueuedCount.value > 0) {
      void loadData(true)
    }
  }, 1500)
})

onUnmounted(() => {
  if (pollTimer !== null) {
    window.clearInterval(pollTimer)
    pollTimer = null
  }
})

async function handleChangeSpeedTier(val: string) {
  const next = val as XferSpeedTier
  if (tierBusy.value || next === speedTier.value) return
  tierBusy.value = true
  try {
    const res = await api.setXferSpeedTier(next)
    speedTier.value = res.tier
    activeChunkWorkers.value = res.active_chunk_workers
    if (res.tier === 'turbo') {
      emit('notify', 'warn', '已切换至超载 ×3.0（仅对单个活动大文件生效，请注意网盘限流风险）')
    } else if (res.tier === 'eco') {
      emit('notify', 'info', '已切换至省流 ×0.5，分片并发已降载')
    } else {
      emit('notify', 'success', '已恢复标准 ×1.0 分片并发调度')
    }
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '切换分片并发倍率失败')
  } finally {
    tierBusy.value = false
  }
}

async function handleSaveGlobalLimits() {
  if (limitsBusy.value) return
  limitsBusy.value = true
  try {
    const downBPS = kbsToBytesPerSec(globalDownKBs.value)
    const upBPS = kbsToBytesPerSec(globalUpKBs.value)
    const res = await api.setXferLimits({
      global_download_bps: downBPS,
      global_upload_bps: upBPS
    })
    globalDownKBs.value = bytesPerSecToKBs(res.global_download_bps)
    globalUpKBs.value = bytesPerSecToKBs(res.global_upload_bps)
    if (res.global_download_bps === 0 && res.global_upload_bps === 0) {
      emit('notify', 'info', '已取消全局上下行限速，恢复全速传输')
    } else {
      emit(
        'notify',
        'success',
        `全局限速已热更新：下载 ${res.global_download_bps > 0 ? formatSpeed(res.global_download_bps) : '不限速'} / 上传 ${res.global_upload_bps > 0 ? formatSpeed(res.global_upload_bps) : '不限速'}`
      )
    }
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '更新全局限速失败')
  } finally {
    limitsBusy.value = false
  }
}

async function applyGlobalLimitPreset(kbps: number) {
  globalDownKBs.value = kbps
  globalUpKBs.value = kbps
  await handleSaveGlobalLimits()
}

async function handleToggleWifiOnly(enabled: boolean) {
  if (networkPolicyBusy.value) return
  networkPolicyBusy.value = true
  try {
    const res = await api.setNetworkPolicy(enabled)
    networkPolicy.value = {
      wifi_only: res.wifi_only,
      network_type: res.network_type || 'unknown',
      metered: Boolean(res.metered),
      paused_by_network: Boolean(res.paused_by_network),
      blocked: Boolean(res.blocked ?? res.paused_by_network)
    }
    if (res.wifi_only) {
      emit(
        'notify',
        res.paused_by_network ? 'warn' : 'success',
        res.paused_by_network
          ? '已开启「仅 Wi-Fi」：当前处于计费或移动网络，已自动挂起队列'
          : '已开启「仅 Wi-Fi 自动传输与备份」守卫'
      )
    } else {
      emit('notify', 'info', '已关闭「仅 Wi-Fi」限制，恢复当前网络下自动传输')
    }
    await loadData(true)
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '切换仅 Wi-Fi 守卫失败')
  } finally {
    networkPolicyBusy.value = false
  }
}

async function handleChangeCloudConflictPolicy(val: string) {
  const next = val as CloudConflictPolicy
  if (cloudConflictBusy.value || next === cloudConflictPolicy.value) return
  cloudConflictBusy.value = true
  try {
    const res = await api.setCloudXferSettings(next)
    cloudConflictPolicy.value = res.default_conflict_policy
    const labelMap: Record<CloudConflictPolicy, string> = {
      rename: '自动重命名（保留双方文件）',
      skip: '自动跳过同名文件',
      overwrite: '覆盖已有目标文件'
    }
    emit('notify', 'success', `跨盘迁移默认冲突策略已设为：${labelMap[res.default_conflict_policy]}`)
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '更新跨盘冲突策略失败')
  } finally {
    cloudConflictBusy.value = false
  }
}

async function handleToggleAdaptive(enabled: boolean) {
  if (perfBusy.value) return
  perfBusy.value = true
  try {
    perfTuning.value = await api.updatePerfTuning({ adaptive_enabled: enabled })
    emit('notify', 'info', enabled ? '已开启自适应并发调度（AIMD）' : '已关闭自适应并发调度')
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '更新自适应并发开关失败')
  } finally {
    perfBusy.value = false
  }
}

async function handleToggleMediaYield(enabled: boolean) {
  if (perfBusy.value) return
  perfBusy.value = true
  try {
    perfTuning.value = await api.updatePerfTuning({ media_yield_enabled: enabled })
    emit('notify', 'info', enabled ? '已开启观影带宽让渡' : '已关闭观影带宽让渡')
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '更新观影带宽让渡失败')
  } finally {
    perfBusy.value = false
  }
}

async function handleChangeMediaYieldPreset(bps: number) {
  if (perfBusy.value) return
  perfBusy.value = true
  try {
    perfTuning.value = await api.updatePerfTuning({ media_yield_bps: bps })
    emit('notify', 'success', `已将观影期间后台传输上限设为 ${formatSpeed(bps)}`)
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '更新观影让渡上限失败')
  } finally {
    perfBusy.value = false
  }
}

function openTaskLimitSheet(t: XferTaskItem) {
  limitTargetTask.value = t
  taskLimitKBs.value = bytesPerSecToKBs(t.limit_bps)
}

async function handleSaveTaskLimit() {
  const t = limitTargetTask.value
  if (!t || taskLimitBusy.value) return
  taskLimitBusy.value = true
  try {
    const bps = kbsToBytesPerSec(taskLimitKBs.value)
    await api.setXferTaskLimit(t.id, bps)
    limitTargetTask.value = null
    emit(
      'notify',
      bps > 0 ? 'success' : 'info',
      bps > 0
        ? `已将「${taskTitle(t)}」限速设置为 ${formatSpeed(bps)}`
        : `已取消「${taskTitle(t)}」单任务限速，回退全局配额`
    )
    await loadData(true)
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '设置单任务限速失败')
  } finally {
    taskLimitBusy.value = false
  }
}

async function handlePauseTask(t: XferTaskItem) {
  try {
    await api.pauseXferTask(t.id)
    await loadData(true)
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '暂停任务失败')
  }
}

async function handleResumeTask(t: XferTaskItem) {
  try {
    await api.resumeXferTask(t.id)
    await loadData(true)
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '恢复续传失败')
  }
}

async function handleRingToggle(t: XferTaskItem) {
  if (t.status === 'running' || t.status === 'queued') {
    await handlePauseTask(t)
  } else if (t.status === 'paused' || t.status === 'failed') {
    await handleResumeTask(t)
  }
}

function handleRequestDeleteTask(t: XferTaskItem) {
  if (t.status === 'done') {
    void executeDeleteTask(t, false)
    return
  }
  deleteConfirmTask.value = t
}

async function executeDeleteTask(t: XferTaskItem, deleteTemp: boolean) {
  busy.value = true
  try {
    await api.deleteXferTask(t.id, deleteTemp)
    deleteConfirmTask.value = null
    emit('taskDeleted', t.id)
    emit(
      'notify',
      'info',
      !t.local_path && isCloudTransferTask(t)
        ? '已取消并移除跨盘传输任务'
        : deleteTemp
          ? '已删除任务并清理本地 .part 临时文件'
          : '已移除任务记录（保留本地 .part 断点）'
    )
    await loadData(true)
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '删除任务失败')
  } finally {
    busy.value = false
  }
}

async function handleClearDone() {
  busy.value = true
  try {
    localUploads.clearDoneTasks()
    if (doneTasks.value.length > 0) {
      await api.clearDoneXferTasks()
    }
    emit('notify', 'info', '已清理已完成传输记录')
    await loadData(true)
  } finally {
    busy.value = false
  }
}

function shortLeafName(p: string): string {
  const norm = p.replace(/\\/g, '/').replace(/\/+$/, '')
  const idx = norm.lastIndexOf('/')
  return idx >= 0 ? norm.slice(idx + 1) : norm
}

function formatBytes(bytes: number): string {
  if (bytes <= 0) return '0 B'
  const units = ['B', 'KiB', 'MiB', 'GiB', 'TiB']
  let idx = 0
  let val = bytes
  while (val >= 1024 && idx < units.length - 1) {
    val /= 1024
    idx++
  }
  return `${val.toFixed(idx === 0 ? 0 : 1)} ${units[idx]}`
}

function formatSpeed(bps?: number): string {
  if (!bps || bps <= 0) return ''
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
  if (!sec || sec <= 0) return ''
  if (sec < 60) return `剩余 ${sec}s`
  const min = Math.floor(sec / 60)
  const remSec = sec % 60
  if (min < 60) return `剩余 ${min}m${remSec > 0 ? remSec + 's' : ''}`
  const hrs = Math.floor(min / 60)
  return `剩余 ${hrs}h${min % 60}m`
}

function progressPercent(t: XferTaskItem): number {
  if (t.status === 'done') return 100
  if (t.total_bytes <= 0) return 0
  return Math.min(100, Math.round((t.done_bytes / t.total_bytes) * 100))
}

function isCloudTransferTask(t: XferTaskItem): boolean {
  return t.direction === 'cloud_copy' || t.direction === 'cloud_move'
}

function directionLabel(dir: XferTaskItem['direction']): string {
  switch (dir) {
    case 'upload':
      return '上传'
    case 'download':
      return '下载'
    case 'cloud_copy':
      return '跨盘复制'
    case 'cloud_move':
      return '跨盘移动'
  }
}

function cloudStageLabel(stage?: string): string {
  switch (stage) {
    case 'streaming':
      return '流式直通'
    case 'staging_download':
      return '暂存下载'
    case 'uploading':
      return '上传目标盘'
    case 'deleting_source':
      return '清理源文件'
    default:
      return '迁移中'
  }
}

function taskTitle(t: XferTaskItem): string {
  const raw = t.direction === 'upload' ? t.local_path : t.vfs_path
  return shortLeafName(raw) || raw || t.id
}

function taskSummaryLine(t: XferTaskItem): string {
  const pct = `${progressPercent(t)}%`
  const dstDrive = readableDriveName(t.account_id, t.vfs_path)
  const limitLabel = (t.limit_bps ?? 0) > 0 ? `限速 ${formatSpeed(t.limit_bps)}` : ''

  if (isCloudTransferTask(t)) {
    const srcDrive = t.src_vfs_path ? readableDriveName(undefined, t.src_vfs_path) : '源网盘'
    const route = `${directionLabel(t.direction)} · ${srcDrive} → ${dstDrive}`
    if (t.status === 'running') {
      const spd = formatSpeed(t.speed_bps)
      const eta = formatETA(t.eta_sec)
      const parts = [route, cloudStageLabel(t.stage), spd || `${pct}`]
      if (eta) parts.push(eta)
      if (limitLabel) parts.push(limitLabel)
      if ((t.active_chunks ?? 0) > 1) parts.push(`${t.active_chunks} 路分片`)
      return parts.join(' · ')
    }
    if (t.status === 'queued') {
      return limitLabel ? `${route} · ${pct} · 排队中 · ${limitLabel}` : `${route} · ${pct} · 排队中`
    }
    if (t.status === 'paused') {
      const base = t.paused_by_network
        ? `${route} · ${pct} · 仅 Wi-Fi 自动挂起`
        : `${route} · ${pct} · 已暂停`
      return limitLabel ? `${base} · ${limitLabel}` : base
    }
    if (t.status === 'done') return `${route} · ${formatBytes(t.total_bytes)} · 已完成`
    return `${route} · ${pct} · 失败（点此查看详情）`
  }

  const driveName = dstDrive
  if (t.status === 'running') {
    const spd = formatSpeed(t.speed_bps)
    const eta = formatETA(t.eta_sec)
    const parts = [driveName, spd || `${pct} · 传输中`]
    if (eta) parts.push(eta)
    if (limitLabel) parts.push(limitLabel)
    if ((t.active_chunks ?? 0) > 1) parts.push(`${t.active_chunks} 路分片`)
    if (t.direction === 'download' && t.playable) parts.push('边下边播就绪')
    return parts.join(' · ')
  }
  if (t.status === 'queued') {
    return limitLabel ? `${driveName} · ${pct} · 排队中 · ${limitLabel}` : `${driveName} · ${pct} · 排队中`
  }
  if (t.status === 'paused') {
    const base = t.paused_by_network
      ? `${driveName} · ${pct} · 仅 Wi-Fi 自动挂起`
      : `${driveName} · ${pct} · 已暂停`
    return limitLabel ? `${base} · ${limitLabel}` : base
  }
  if (t.status === 'done') return `${driveName} · ${formatBytes(t.total_bytes)} · 已完成`
  return `${driveName} · ${pct} · 失败（点此查看详情）`
}
</script>

<template>
  <div class="rp-view">
    <div v-if="layoutMode === 'phone'" class="rp-xfer-mobile-actions">
      <button type="button" class="rp-btn rp-btn--secondary rp-btn--sm" @click="showOfflineSheet = true">
        <CloudDownload :size="15" :stroke-width="1.6" />
        <span>{{ activeOfflineCount > 0 ? `离线下载 (${activeOfflineCount})` : '离线下载' }}</span>
      </button>
      <button type="button" class="rp-btn rp-btn--secondary rp-btn--sm" @click="showTaskSheet = true">
        <Plus :size="15" :stroke-width="1.6" />
        <span>新建传输</span>
      </button>
      <button
        type="button"
        class="rp-btn rp-btn--primary rp-btn--sm"
        @click="backupPanelRef?.openNewBackup()"
      >
        <FolderSync :size="15" :stroke-width="1.6" />
        <span>新建同步 / 备份</span>
      </button>
    </div>

    <header v-else class="rp-view__header">
      <div>
        <h1 class="rp-view__title">断点续传与跨盘自动同步</h1>
        <p class="rp-view__subtitle">
          &lt;50 MiB 跨盘内存流式直通 · ≥50 MiB .part 断点续传 · 支持本地/云端源盘自动增量同步与多盘冗余
        </p>
      </div>
      <div class="rp-view__actions">
        <button type="button" class="rp-btn rp-btn--secondary" @click="showOfflineSheet = true">
          <CloudDownload :size="16" :stroke-width="1.5" />
          <span>{{ activeOfflineCount > 0 ? `离线下载 (${activeOfflineCount})` : '离线下载' }}</span>
        </button>
        <button type="button" class="rp-btn rp-btn--secondary" @click="showTaskSheet = true">
          <Plus :size="16" :stroke-width="1.5" />
          <span>新建传输</span>
        </button>
        <button
          type="button"
          class="rp-btn rp-btn--primary"
          @click="backupPanelRef?.openNewBackup()"
        >
          <FolderSync :size="16" :stroke-width="1.5" />
          <span>新建同步 / 备份</span>
        </button>
      </div>
    </header>

    <!-- 极简 4 格队列总览 KPI Strip -->
    <section class="rp-xfer-kpis" aria-label="传输与同步运行总览">
      <article class="rp-xfer-kpi">
        <span class="rp-xfer-kpi__k">进行中任务</span>
        <strong class="rp-xfer-kpi__v rp-tabular">{{ totalActiveCount }}</strong>
      </article>
      <article class="rp-xfer-kpi">
        <span class="rp-xfer-kpi__k">已完成任务</span>
        <strong class="rp-xfer-kpi__v rp-tabular">{{ totalDoneCount }}</strong>
      </article>
      <article class="rp-xfer-kpi">
        <span class="rp-xfer-kpi__k">实时吞吐速率</span>
        <strong class="rp-xfer-kpi__v rp-tabular">{{ throughputSummaryText }}</strong>
      </article>
      <article class="rp-xfer-kpi">
        <span class="rp-xfer-kpi__k">自动同步规则</span>
        <strong class="rp-xfer-kpi__v rp-tabular">{{ backupJobs.length }}</strong>
      </article>
    </section>

    <div class="rp-section-bar">
      <RpSegmented
        :model-value="activeSegment"
        :options="segmentOptions"
        :full-width="layoutMode === 'phone'"
        aria-label="筛选传输或自动备份视图"
        @update:model-value="(val) => (activeSegment = val as TransferSegment)"
      />
      <div class="rp-section-bar__btns">
        <button type="button" class="rp-btn rp-btn--ghost" @click="loadData()">
          <RefreshCw :size="15" :stroke-width="1.5" />
          <span>刷新</span>
        </button>
        <button
          v-if="activeSegment === 'done' && hasDoneTasks"
          type="button"
          class="rp-btn rp-btn--ghost"
          :disabled="busy"
          @click="handleClearDone"
        >
          <span>清理已完成</span>
        </button>
      </div>
    </div>

    <TransferPolicyControls
      v-if="activeSegment === 'active' || activeSegment === 'done'"
      :speed-tier="speedTier"
      :active-chunk-workers="activeChunkWorkers"
      :tier-busy="tierBusy"
      :network-policy="networkPolicy"
      :network-policy-busy="networkPolicyBusy"
      :global-down-k-bs="globalDownKBs"
      :global-up-k-bs="globalUpKBs"
      :limits-busy="limitsBusy"
      :cloud-conflict-policy="cloudConflictPolicy"
      :cloud-conflict-busy="cloudConflictBusy"
      :perf-tuning="perfTuning"
      :perf-busy="perfBusy"
      @change-speed-tier="handleChangeSpeedTier"
      @toggle-wifi-only="handleToggleWifiOnly"
      @update:global-down-k-bs="globalDownKBs = $event"
      @update:global-up-k-bs="globalUpKBs = $event"
      @save-global-limits="handleSaveGlobalLimits"
      @apply-limit-preset="applyGlobalLimitPreset"
      @change-cloud-conflict-policy="handleChangeCloudConflictPolicy"
      @toggle-adaptive="handleToggleAdaptive"
      @toggle-media-yield="handleToggleMediaYield"
      @change-media-yield-preset="handleChangeMediaYieldPreset"
    />

    <!-- 本地 / 云盘 -> 目标云盘单向增量同步与多盘冗余面板（常驻挂载以确保编辑弹层任意切换可见） -->
    <BackupJobsPanel
      ref="backupPanelRef"
      :show-list="activeSegment === 'backup'"
      :jobs="backupJobs"
      :drives="drives"
      :accounts="accounts"
      :mounts="mounts"
      :loading="loading"
      @refresh="loadData(true)"
      @notify="(t, m) => emit('notify', t, m)"
    />

    <!-- P6 受控三方双向同步对与冲突副本面板 -->
    <SyncPairsPanel v-if="activeSegment === 'sync'" />

    <!-- P5 自动化文件整理规则面板 -->
    <AutoRulesPanel
      v-if="activeSegment === 'rules'"
      :drives="drives ?? []"
      :allow-delete="vfsAllowDelete"
      @notify="(t, m) => emit('notify', t, m)"
    />

    <!-- 分片断点传输队列（单行严格 ≤ 3 要素，详情收归 Inspector） -->
    <RpInsetList
      v-if="activeSegment === 'active' || activeSegment === 'done'"
      :loading="loading && displayedTasks.length === 0 && displayedLocalTasks.length === 0"
      :empty="displayedTasks.length === 0 && displayedLocalTasks.length === 0"
      :empty-text="
        activeSegment === 'done'
          ? '暂无已完成的传输记录'
          : '当前没有进行中的传输任务 — 点击「新建传输」或直接拖放文件/文件夹进窗口即可上传'
      "
      footer="点击任意传输行可在右侧详情栏查看实时速率、ETA、看门狗重连次数或本地文件夹明细。"
    >
      <div
        v-for="lt in displayedLocalTasks"
        :key="lt.id"
        class="rp-lu-item"
        :class="{ 'rp-lu-item--selected': selectedLocalTaskId === lt.id }"
      >
        <div class="rp-lu-item__row">
          <button
            type="button"
            class="rp-lu-item__main"
            @click="emit('selectLocalTask', lt)"
          >
            <div class="rp-task-item__lead" aria-hidden="true">
              <ArrowUpFromLine :size="18" :stroke-width="1.6" />
            </div>
            <div class="rp-lu-item__info">
              <div class="rp-lu-item__title-line">
                <span class="rp-task-item__name">{{ lt.sourceName }}</span>
                <span
                  class="rp-lu-badge"
                  :class="`rp-lu-badge--${lt.status}`"
                >
                  {{ localTaskStatusLabel(lt.status) }}
                </span>
                <span class="rp-lu-item__target">
                  {{ lt.driveName }} · {{ lt.targetDir }}
                </span>
              </div>
              <div
                class="rp-task-item__meta rp-tabular"
                :class="{ 'rp-task-item__meta--err': lt.status === 'failed' || lt.status === 'partial_failed' }"
              >
                <span>{{ lt.stageText }}</span>
                <span> · {{ lt.doneFiles }}/{{ lt.totalFiles }} 文件</span>
                <span v-if="lt.skippedFiles > 0">（跳过 {{ lt.skippedFiles }}）</span>
                <span v-if="lt.failedFiles > 0">（失败 {{ lt.failedFiles }}）</span>
                <span v-if="lt.totalDirs > 0">
                  · {{ lt.createdDirs }}/{{ lt.totalDirs }} 目录<template v-if="lt.emptyDirs > 0">（含 {{ lt.emptyDirs }} 空）</template>
                </span>
                <span v-if="lt.totalBytes > 0">
                  · {{ formatBytes(lt.doneBytes) }} / {{ formatBytes(lt.totalBytes) }}
                </span>
                <span v-if="lt.status === 'uploading' && lt.speedBps > 0">
                  · {{ formatSpeed(lt.speedBps) }}
                </span>
                <span v-if="lt.status === 'uploading' && lt.etaSec > 0">
                  · {{ formatETA(lt.etaSec) }}
                </span>
                <span> · {{ computeLocalUploadPercent(lt) }}%</span>
              </div>
              <div v-if="lt.currentFile" class="rp-lu-item__cur">
                当前：{{ lt.currentFile }}
              </div>
              <div
                v-if="(lt.status === 'failed' || lt.status === 'partial_failed') && lt.errMsg"
                class="rp-lu-item__err"
              >
                <AlertTriangle :size="12" :stroke-width="1.9" />
                <span>{{ lt.errMsg }}</span>
              </div>
              <div class="rp-task-item__bar" aria-hidden="true">
                <div
                  class="rp-task-item__bar-fill"
                  :class="[
                    `rp-task-item__bar-fill--${lt.status === 'partial_failed' ? 'failed' : lt.status}`,
                    { 'rp-lu-bar--pulse': lt.status === 'scanning' }
                  ]"
                  :style="{
                    width: lt.status === 'scanning' ? '35%' : `${computeLocalUploadPercent(lt)}%`
                  }"
                />
              </div>
            </div>
          </button>

          <div class="rp-task-item__actions">
            <button
              type="button"
              class="rp-task-item__tool"
              :aria-expanded="expandedLocalIds.has(lt.id)"
              :aria-label="expandedLocalIds.has(lt.id) ? `收起明细：${lt.sourceName}` : `展开明细：${lt.sourceName}`"
              :title="expandedLocalIds.has(lt.id) ? '收起传输明细' : '展开子目录与文件明细'"
              @click="toggleLocalExpanded(lt.id)"
            >
              <ChevronUp v-if="expandedLocalIds.has(lt.id)" :size="16" :stroke-width="1.7" />
              <ChevronDown v-else :size="16" :stroke-width="1.7" />
            </button>
            <button
              type="button"
              class="rp-task-item__tool"
              :aria-label="`打开目标目录：${lt.sourceName}`"
              title="打开目标网盘目录"
              @click="emit('openDriveDir', { driveId: lt.driveId, path: lt.targetDir })"
            >
              <FolderOpen :size="16" :stroke-width="1.6" />
            </button>
            <button
              v-if="lt.status === 'partial_failed' || lt.status === 'failed'"
              type="button"
              class="rp-task-item__tool"
              :aria-label="`重试失败项：${lt.sourceName}`"
              title="重试失败项"
              @click="localUploads.retryFailedTask(lt.id)"
            >
              <RotateCcw :size="16" :stroke-width="1.6" />
            </button>
            <RpProgressRing
              v-if="lt.status !== 'cancelled'"
              :percent="computeLocalUploadPercent(lt)"
              :status="localTaskRingStatus(lt.status)"
              @toggle="handleLocalRingToggle(lt)"
            />
            <button
              type="button"
              class="rp-task-item__del"
              :aria-label="
                lt.status === 'scanning' || lt.status === 'uploading'
                  ? `取消上传任务 ${lt.sourceName}`
                  : `移除任务记录 ${lt.sourceName}`
              "
              @click="handleRemoveLocalTask(lt)"
            >
              <Trash2 :size="16" :stroke-width="1.5" />
            </button>
          </div>
        </div>

        <div v-if="expandedLocalIds.has(lt.id)" class="rp-lu-detail">
          <div v-if="lt.dirPreview.length > 0" class="rp-lu-detail__dirs">
            <span class="rp-lu-detail__label">子目录（{{ lt.totalDirs }}）</span>
            <div class="rp-lu-chips">
              <span v-for="dp in lt.dirPreview.slice(0, 12)" :key="dp" class="rp-lu-chip">
                {{ dp }}
              </span>
              <span v-if="lt.totalDirs > 12" class="rp-lu-chip">
                +{{ lt.totalDirs - 12 }} 个目录
              </span>
            </div>
          </div>

          <div class="rp-lu-detail__head">
            <span class="rp-lu-detail__label">文件清单（{{ getLocalFilteredFiles(lt).length }}）</span>
            <div class="rp-lu-filters" role="group" aria-label="筛选传输明细文件状态">
              <button
                v-for="opt in [
                  { k: 'all', label: '全部' },
                  { k: 'active', label: '进行中' },
                  { k: 'failed', label: '失败' },
                  { k: 'done', label: '已完成' }
                ] as const"
                :key="opt.k"
                type="button"
                class="rp-lu-filter-btn"
                :class="{ 'rp-lu-filter-btn--active': getLocalFileFilter(lt.id) === opt.k }"
                @click="setLocalFileFilter(lt.id, opt.k)"
              >
                {{ opt.label }}
              </button>
            </div>
          </div>

          <div v-if="getLocalFilteredFiles(lt).length === 0" class="rp-lu-detail__empty">
            {{ lt.totalFiles === 0 && lt.totalDirs > 0 ? '此任务仅包含空目录结构' : '当前筛选下无文件' }}
          </div>
          <div v-else class="rp-lu-files">
            <div
              v-for="rec in getLocalVisibleFiles(lt)"
              :key="rec.id"
              class="rp-lu-file-row"
            >
              <span class="rp-lu-file-row__name" :title="rec.relPath">{{ rec.relPath }}</span>
              <span class="rp-lu-file-row__size rp-tabular">{{ formatBytes(rec.size) }}</span>
              <span
                class="rp-lu-file-row__status"
                :class="`rp-lu-file-row__status--${rec.status}`"
              >
                {{ localFileStatusLabel(rec.status) }}
              </span>
              <span v-if="rec.errMsg" class="rp-lu-file-row__err">{{ rec.errMsg }}</span>
            </div>
            <button
              v-if="getLocalFilteredFiles(lt).length > getLocalVisibleFiles(lt).length"
              type="button"
              class="rp-btn rp-btn--ghost rp-btn--sm"
              @click="loadMoreLocalFiles(lt.id)"
            >
              显示更多（剩余 {{ getLocalFilteredFiles(lt).length - getLocalVisibleFiles(lt).length }} 项）
            </button>
          </div>
        </div>
      </div>

      <div
        v-for="t in displayedTasks"
        :key="t.id"
        class="rp-task-item"
        :class="{ 'rp-task-item--selected': selectedTaskId === t.id }"
      >
        <button
          type="button"
          class="rp-task-item__select"
          @click="emit('selectTask', t)"
        >
          <div class="rp-task-item__lead" aria-hidden="true">
            <ArrowLeftRight
              v-if="isCloudTransferTask(t)"
              :size="18"
              :stroke-width="1.6"
              class="rp-task-item__icon"
            />
            <ArrowUpFromLine
              v-else-if="t.direction === 'upload'"
              :size="18"
              :stroke-width="1.6"
              class="rp-task-item__icon"
            />
            <ArrowDownToLine
              v-else
              :size="18"
              :stroke-width="1.6"
              class="rp-task-item__icon"
            />
          </div>

          <div class="rp-task-item__info">
            <div class="rp-task-item__name">{{ taskTitle(t) }}</div>
            <div
              class="rp-task-item__meta rp-tabular"
              :class="{ 'rp-task-item__meta--err': t.status === 'failed' }"
            >
              {{ taskSummaryLine(t) }}
            </div>
            <div
              v-if="layoutMode === 'phone' && t.status !== 'done'"
              class="rp-task-item__bar"
              aria-hidden="true"
            >
              <div
                class="rp-task-item__bar-fill"
                :class="`rp-task-item__bar-fill--${t.status}`"
                :style="{ width: `${progressPercent(t)}%` }"
              />
            </div>
          </div>
        </button>

        <div class="rp-task-item__actions">
          <button
            v-if="t.status !== 'done'"
            type="button"
            class="rp-task-item__tool"
            :class="{ 'rp-task-item__tool--active': (t.limit_bps ?? 0) > 0 }"
            :disabled="busy"
            :aria-label="`调节单任务限速：${taskTitle(t)}`"
            @click="openTaskLimitSheet(t)"
          >
            <SlidersHorizontal :size="16" :stroke-width="1.6" />
          </button>
          <RpProgressRing
            :percent="progressPercent(t)"
            :status="t.status"
            :disabled="busy"
            @toggle="handleRingToggle(t)"
          />
          <button
            type="button"
            class="rp-task-item__del"
            :disabled="busy"
            :aria-label="`移除或删除任务 ${taskTitle(t)}`"
            @click="handleRequestDeleteTask(t)"
          >
            <Trash2 :size="16" :stroke-width="1.5" />
          </button>
        </div>
      </div>
    </RpInsetList>

    <NewTransferTaskSheet
      :open="showTaskSheet"
      :drives="drives"
      :accounts="accounts"
      :mounts="mounts"
      @close="showTaskSheet = false"
      @created="loadData(true)"
      @notify="(t, m) => emit('notify', t, m)"
    />

    <OfflineDownloadSheet
      v-if="showOfflineSheet"
      :open="showOfflineSheet"
      :drives="drives ?? []"
      @close="showOfflineSheet = false"
      @submitted="loadData(true)"
      @notify="(t, m) => emit('notify', t, m)"
    />

    <!-- 双态取消/删除未完成传输确认 Sheet（隔离保留 .part 与彻底删除） -->
    <RpSheet
      :open="Boolean(deleteConfirmTask)"
      title="移除未完成传输任务"
      @close="deleteConfirmTask = null"
    >
      <template v-if="deleteConfirmTask">
        <p
          v-if="isCloudTransferTask(deleteConfirmTask) && !deleteConfirmTask.local_path"
          class="rp-del-sheet__desc"
        >
          跨盘迁移任务「{{ taskTitle(deleteConfirmTask) }}」尚未完成。确认取消并移除该任务记录吗？源网盘文件不会被删除。
        </p>
        <p v-else class="rp-del-sheet__desc">
          任务「{{ taskTitle(deleteConfirmTask) }}」尚未完成。您可以仅移除队列记录并保留本地
          <code>.part</code> 断点文件以备后续续传，或彻底清理本地临时文件释放磁盘空间。
        </p>
        <div class="rp-del-sheet__choices">
          <button
            v-if="!(isCloudTransferTask(deleteConfirmTask) && !deleteConfirmTask.local_path)"
            type="button"
            class="rp-btn rp-btn--ghost rp-del-sheet__btn"
            :disabled="busy"
            @click="executeDeleteTask(deleteConfirmTask, false)"
          >
            仅移除记录（保留 .part）
          </button>
          <div
            v-if="!(isCloudTransferTask(deleteConfirmTask) && !deleteConfirmTask.local_path)"
            class="rp-del-sheet__divider"
          />
          <button
            type="button"
            class="rp-btn rp-btn--danger-solid rp-del-sheet__btn"
            :disabled="busy"
            @click="executeDeleteTask(deleteConfirmTask, true)"
          >
            {{
              isCloudTransferTask(deleteConfirmTask) && !deleteConfirmTask.local_path
                ? '确认取消并移除任务'
                : '彻底删除任务及本地 .part 临时文件'
            }}
          </button>
        </div>
      </template>
      <template #footer>
        <button type="button" class="rp-btn rp-btn--ghost" @click="deleteConfirmTask = null">
          返回队列
        </button>
      </template>
    </RpSheet>

    <!-- 单任务令牌桶限速调整 Sheet -->
    <RpSheet
      :open="Boolean(limitTargetTask)"
      title="调整单任务传输限速"
      @close="limitTargetTask = null"
    >
      <template v-if="limitTargetTask">
        <p class="rp-del-sheet__desc">
          为「{{ taskTitle(limitTargetTask) }}」（{{
            directionLabel(limitTargetTask.direction)
          }}）设定独立速率上限。设为 0 时跟随全局限速，实际速率取单任务与全局中的较小值。
        </p>

        <div>
          <label class="rp-label" for="tk-single-limit-kb">单任务限速 (KB/s，0 表示跟随全局)</label>
          <input
            id="tk-single-limit-kb"
            v-model.number="taskLimitKBs"
            type="number"
            min="0"
            step="64"
            class="rp-input rp-tabular"
            :disabled="taskLimitBusy"
          />
        </div>

        <div class="rp-limit-presets" role="group" aria-label="单任务限速快捷预设">
          <button
            v-for="preset in taskLimitPresets"
            :key="preset.kbps"
            type="button"
            class="rp-limit-chip rp-tabular"
            :class="{ 'rp-limit-chip--active': taskLimitKBs === preset.kbps }"
            :disabled="taskLimitBusy"
            @click="taskLimitKBs = preset.kbps"
          >
            {{ preset.label }}
          </button>
        </div>
      </template>
      <template #footer>
        <button type="button" class="rp-btn rp-btn--ghost" @click="limitTargetTask = null">
          取消
        </button>
        <button
          type="button"
          class="rp-btn rp-btn--primary"
          :disabled="taskLimitBusy"
          @click="handleSaveTaskLimit"
        >
          保存单任务限速
        </button>
      </template>
    </RpSheet>
  </div>
</template>

<style scoped>
.rp-view__header {
  display: flex;
  flex-wrap: wrap;
  align-items: flex-start;
  justify-content: space-between;
  gap: var(--space-4);
  margin-bottom: var(--space-4);
}

.rp-view__title {
  margin: 0;
  font-size: var(--text-title-1);
  font-weight: 700;
}

.rp-view__subtitle {
  margin: var(--space-1) 0 0;
  font-size: var(--text-subheadline);
  color: var(--color-label-secondary);
}

.rp-view__actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--space-2);
}

.rp-xfer-kpis {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(11rem, 1fr));
  gap: var(--space-3);
  margin-bottom: var(--space-4);
}

.rp-xfer-kpi {
  display: flex;
  flex-direction: column;
  gap: var(--space-1);
  padding: var(--space-3) var(--space-4);
  border-radius: var(--radius-md);
  border: 1px solid var(--color-separator);
  background-color: var(--color-bg-tertiary);
  box-shadow: var(--shadow-card);
}

.rp-xfer-kpi__k {
  font-size: var(--text-caption);
  font-weight: 600;
  color: var(--color-label-secondary);
}

.rp-xfer-kpi__v {
  font-size: var(--text-title-3);
  font-weight: 700;
  color: var(--color-label-primary);
}

.rp-section-bar {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-3);
  margin: 0 0 var(--space-4);
}

.rp-section-bar__btns {
  display: flex;
  align-items: center;
  gap: var(--space-2);
}

.rp-task-item {
  display: flex;
  align-items: center;
  gap: var(--space-2);
  min-height: 4rem;
  padding: var(--space-2) var(--space-3);
  border-bottom: 1px solid var(--color-separator);
  transition: background-color var(--dur-fast) var(--ease-press);
}

.rp-task-item:last-child {
  border-bottom: none;
}

.rp-task-item:hover {
  background-color: var(--color-bg-secondary);
}

.rp-task-item--selected {
  background-color: var(--color-accent-tint);
}

.rp-task-item__select {
  flex: 1;
  min-width: 0;
  min-height: 3rem;
  display: flex;
  align-items: center;
  gap: var(--space-3);
  padding: var(--space-1);
  border: none;
  border-radius: var(--radius-sm);
  background: transparent;
  color: inherit;
  text-align: left;
  cursor: pointer;
}

.rp-task-item__select:focus-visible {
  outline: 2px solid var(--color-focus);
  outline-offset: -2px;
}

.rp-task-item__lead {
  display: flex;
  align-items: center;
  justify-content: center;
  width: 2.25rem;
  height: 2.25rem;
  border-radius: var(--radius-sm);
  background-color: var(--color-accent-tint);
  color: var(--color-accent-text);
  flex-shrink: 0;
}

.rp-task-item__info {
  flex: 1;
  min-width: 0;
}

.rp-task-item__name {
  font-size: var(--text-body);
  font-weight: 600;
  color: var(--color-label-primary);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.rp-task-item__meta {
  margin-top: var(--space-1);
  font-size: var(--text-footnote);
  color: var(--color-label-secondary);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.rp-task-item__meta--err {
  color: var(--color-red-text);
}

.rp-task-item__actions {
  display: flex;
  align-items: center;
  gap: var(--space-1);
  flex-shrink: 0;
}

.rp-task-item__del,
.rp-task-item__tool {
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
  transition: background-color var(--dur-fast) var(--ease-press),
    color var(--dur-fast) var(--ease-press);
}

.rp-task-item__tool:hover:not(:disabled),
.rp-task-item__tool--active {
  background-color: var(--color-accent-tint);
  color: var(--color-accent-text);
}

.rp-task-item__del:hover:not(:disabled) {
  background-color: var(--color-red-tint);
  color: var(--color-red-text);
}

.rp-task-item__del:disabled,
.rp-task-item__tool:disabled {
  opacity: 0.45;
  cursor: not-allowed;
}

.rp-del-sheet__desc {
  margin: 0;
  font-size: var(--text-body);
  color: var(--color-label-secondary);
  line-height: 1.5;
}

.rp-del-sheet__choices {
  display: flex;
  flex-direction: column;
  gap: var(--space-3);
}

.rp-del-sheet__divider {
  height: 1px;
  background-color: var(--color-separator);
  margin: var(--space-1) 0;
}

.rp-del-sheet__btn {
  width: 100%;
  justify-content: center;
}

.rp-btn--danger-solid {
  background-color: var(--color-red);
  color: var(--color-accent-contrast);
}

.rp-limit-presets {
  display: flex;
  flex-wrap: wrap;
  gap: var(--space-2);
}

.rp-limit-chip {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  min-height: 2.75rem;
  padding: 0 var(--space-3);
  border-radius: var(--radius-pill);
  border: 1px solid var(--color-separator);
  background-color: var(--color-bg-tertiary);
  color: var(--color-label-secondary);
  font-size: var(--text-footnote);
  font-weight: 500;
  cursor: pointer;
}

.rp-limit-chip--active {
  border-color: var(--color-accent);
  background-color: var(--color-accent-tint);
  color: var(--color-accent-text);
  font-weight: 600;
}

@media (prefers-reduced-motion: reduce) {
  .rp-task-item,
  .rp-task-item__del {
    transition: none;
  }
}

.rp-xfer-mobile-actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--space-2);
  margin-bottom: var(--space-3);
}

.rp-task-item__bar {
  margin-top: var(--space-1);
  width: 100%;
  height: 0.1875rem;
  border-radius: var(--radius-pill);
  background-color: var(--color-ring-track);
  overflow: hidden;
}

.rp-task-item__bar-fill {
  height: 100%;
  border-radius: var(--radius-pill);
  background-color: var(--color-accent);
  transition: width var(--dur-normal) var(--ease-sheet);
}

.rp-task-item__bar-fill--paused {
  background-color: var(--color-orange);
}

.rp-task-item__bar-fill--failed {
  background-color: var(--color-red);
}

.rp-lu-item {
  border-bottom: 1px solid var(--color-separator);
  transition: background-color var(--dur-fast) var(--ease-press);
}

.rp-lu-item:last-child {
  border-bottom: none;
}

.rp-lu-item--selected {
  background-color: var(--color-accent-tint);
}

.rp-lu-item__row {
  display: flex;
  align-items: center;
  gap: var(--space-2);
  padding: var(--space-2) var(--space-3);
}

.rp-lu-item__main {
  flex: 1;
  min-width: 0;
  display: flex;
  align-items: center;
  gap: var(--space-3);
  padding: var(--space-1);
  border: none;
  border-radius: var(--radius-sm);
  background: transparent;
  color: inherit;
  text-align: left;
  cursor: pointer;
}

.rp-lu-item__info {
  flex: 1;
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: 0.25rem;
}

.rp-lu-item__title-line {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--space-2);
  min-width: 0;
}

.rp-lu-item__target {
  font-size: var(--text-caption);
  color: var(--color-label-secondary);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.rp-lu-badge {
  display: inline-flex;
  align-items: center;
  padding: 0.0625rem var(--space-2);
  border-radius: var(--radius-pill);
  font-size: var(--text-caption);
  font-weight: 700;
  white-space: nowrap;
}

.rp-lu-badge--scanning,
.rp-lu-badge--uploading {
  background-color: var(--color-accent-tint);
  color: var(--color-accent-text);
}

.rp-lu-badge--paused {
  background-color: var(--color-orange-tint);
  color: var(--color-orange-text);
}

.rp-lu-badge--done {
  background-color: var(--color-green-tint);
  color: var(--color-green-text);
}

.rp-lu-badge--partial_failed,
.rp-lu-badge--failed {
  background-color: var(--color-red-tint);
  color: var(--color-red-text);
}

.rp-lu-badge--cancelled {
  background-color: var(--color-bg-subtle);
  color: var(--color-label-secondary);
}

.rp-lu-item__cur {
  font-size: var(--text-caption);
  color: var(--color-label-secondary);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.rp-lu-item__err {
  display: inline-flex;
  align-items: center;
  gap: 0.25rem;
  font-size: var(--text-caption);
  color: var(--color-red-text);
}

.rp-lu-bar--pulse {
  animation: rp-lu-pulse 1.2s ease-in-out infinite;
}

@keyframes rp-lu-pulse {
  0%,
  100% {
    opacity: 0.45;
  }
  50% {
    opacity: 1;
  }
}

.rp-lu-detail {
  padding: var(--space-2) var(--space-4) var(--space-3);
  border-top: 1px solid var(--color-separator);
  background-color: var(--color-bg-secondary);
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
}

.rp-lu-detail__dirs,
.rp-lu-detail__head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-2);
}

.rp-lu-detail__label {
  font-size: var(--text-caption);
  font-weight: 700;
  color: var(--color-label-secondary);
}

.rp-lu-chips {
  display: flex;
  flex-wrap: wrap;
  gap: var(--space-1);
}

.rp-lu-chip {
  padding: 0.0625rem var(--space-2);
  border-radius: var(--radius-pill);
  border: 1px solid var(--color-separator);
  background-color: var(--color-bg-tertiary);
  color: var(--color-label-primary);
  font-size: var(--text-caption);
}

.rp-lu-filters {
  display: inline-flex;
  gap: var(--space-1);
}

.rp-lu-filter-btn {
  min-height: 1.5rem;
  padding: 0 var(--space-2);
  border-radius: var(--radius-pill);
  border: 1px solid var(--color-separator);
  background-color: var(--color-bg-tertiary);
  color: var(--color-label-secondary);
  font-size: var(--text-caption);
  font-weight: 600;
  cursor: pointer;
}

.rp-lu-filter-btn--active {
  border-color: var(--color-accent);
  background-color: var(--color-accent-tint);
  color: var(--color-accent-text);
}

.rp-lu-detail__empty {
  font-size: var(--text-caption);
  color: var(--color-label-secondary);
}

.rp-lu-files {
  display: flex;
  flex-direction: column;
  gap: 0.25rem;
  max-height: 14rem;
  overflow-y: auto;
}

.rp-lu-file-row {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--space-2);
  padding: 0.25rem var(--space-2);
  border-radius: var(--radius-xs);
  background-color: var(--color-bg-tertiary);
  font-size: var(--text-caption);
}

.rp-lu-file-row__name {
  flex: 1;
  min-width: 10rem;
  color: var(--color-label-primary);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.rp-lu-file-row__size {
  color: var(--color-label-secondary);
  flex-shrink: 0;
}

.rp-lu-file-row__status {
  padding: 0 0.375rem;
  border-radius: var(--radius-pill);
  font-weight: 600;
  flex-shrink: 0;
}

.rp-lu-file-row__status--done {
  background-color: var(--color-green-tint);
  color: var(--color-green-text);
}

.rp-lu-file-row__status--uploading,
.rp-lu-file-row__status--pending {
  background-color: var(--color-accent-tint);
  color: var(--color-accent-text);
}

.rp-lu-file-row__status--failed {
  background-color: var(--color-red-tint);
  color: var(--color-red-text);
}

.rp-lu-file-row__status--skipped,
.rp-lu-file-row__status--cancelled {
  background-color: var(--color-bg-subtle);
  color: var(--color-label-secondary);
}

.rp-lu-file-row__err {
  width: 100%;
  color: var(--color-red-text);
}

.rp-task-item__bar-fill--done {
  background-color: var(--color-green);
}

.rp-task-item__bar-fill--cancelled {
  background-color: var(--color-gray);
}

@media (max-width: 767px) {
  .rp-xfer-kpis {
    grid-template-columns: repeat(2, minmax(0, 1fr));
    gap: var(--space-2);
    margin-bottom: var(--space-3);
  }

  .rp-xfer-kpi {
    padding: var(--space-2) var(--space-3);
    box-shadow: none;
  }

  .rp-section-bar {
    flex-direction: column;
    align-items: stretch;
    gap: var(--space-2);
    margin-bottom: var(--space-3);
  }

  .rp-section-bar__btns {
    justify-content: flex-end;
  }

  .rp-task-item {
    min-height: 3.75rem;
    padding: var(--space-2);
    gap: var(--space-1);
  }

  .rp-task-item__lead {
    width: 2rem;
    height: 2rem;
  }

  .rp-task-item__actions {
    gap: 0;
  }

  .rp-task-item__del,
  .rp-task-item__tool {
    min-width: 2.375rem;
    min-height: 2.5rem;
  }
}
</style>
