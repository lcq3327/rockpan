<script setup lang="ts">
import { computed, onMounted, onUnmounted, reactive, ref, watch } from 'vue'
import {
  ArrowDownToLine,
  ArrowLeftRight,
  ArrowUpFromLine,
  FolderOpen,
  FolderSync,
  Gauge,
  Plus,
  RefreshCw,
  ShieldAlert,
  SlidersHorizontal,
  Trash2,
  Wifi,
  X
} from 'lucide-vue-next'
import {
  api,
  type AccountItem,
  type BackupFailureDTO,
  type BackupJobItem,
  type BackupStateResponse,
  type CloudConflictPolicy,
  type DriveEntityDTO,
  type MountItem,
  type NetworkPolicyDTO,
  type XferEngineSummary,
  type XferSpeedTier,
  type XferTaskItem
} from '../api/client'
import RpFileBrowserSheet, {
  type BrowserSelectedResult
} from '../components/RpFileBrowserSheet.vue'
import RpInsetList from '../components/RpInsetList.vue'
import RpProgressRing from '../components/RpProgressRing.vue'
import RpRow from '../components/RpRow.vue'
import RpSegmented, { type SegmentedOption } from '../components/RpSegmented.vue'
import RpSheet from '../components/RpSheet.vue'
import RpSwitch from '../components/RpSwitch.vue'

const props = defineProps<{
  drives?: DriveEntityDTO[]
  accounts: AccountItem[]
  mounts: MountItem[]
  selectedTaskId?: string | null
  refreshTick?: number
}>()

const emit = defineEmits<{
  notify: [tone: 'info' | 'success' | 'warn' | 'error', msg: string]
  activeCount: [count: number]
  telemetry: [payload: { tasks: XferTaskItem[]; summary: XferEngineSummary | null }]
  selectTask: [task: XferTaskItem]
  taskDeleted: [taskId: string]
}>()

type TransferSegment = 'active' | 'done' | 'backup'

const activeSegment = ref<TransferSegment>('active')
const tasks = ref<XferTaskItem[]>([])
const backupJobs = ref<BackupJobItem[]>([])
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
const limitTargetTask = ref<XferTaskItem | null>(null)
const taskLimitKBs = ref(0)
const taskLimitBusy = ref(false)

const cloudConflictOptions: SegmentedOption[] = [
  { value: 'rename', label: '自动重命名' },
  { value: 'skip', label: '跳过同名' },
  { value: 'overwrite', label: '覆盖目标' }
]

const speedTierOptions: SegmentedOption[] = [
  { value: 'eco', label: '省流 ×0.5' },
  { value: 'normal', label: '标准 ×1.0' },
  { value: 'turbo', label: '超载 ×3.0' }
]

const globalLimitPresets = [
  { label: '不限速', kbps: 0 },
  { label: '512 KB/s', kbps: 512 },
  { label: '2 MB/s', kbps: 2048 },
  { label: '10 MB/s', kbps: 10240 },
  { label: '50 MB/s', kbps: 51200 }
]

const taskLimitPresets = [
  { label: '跟随全局 (0)', kbps: 0 },
  { label: '256 KB/s', kbps: 256 },
  { label: '512 KB/s', kbps: 512 },
  { label: '1 MB/s', kbps: 1024 },
  { label: '5 MB/s', kbps: 5120 },
  { label: '10 MB/s', kbps: 10240 }
]

const showBackupSheet = ref(false)
const showTaskSheet = ref(false)
const deleteConfirmTask = ref<XferTaskItem | null>(null)
const backupInspectJob = ref<BackupJobItem | null>(null)
const backupInspectLoading = ref(false)
const backupInspectState = ref<BackupStateResponse | null>(null)
const backupInspectFailures = ref<BackupFailureDTO[]>([])

const backupSourceKindOptions: SegmentedOption[] = [
  { value: 'local', label: '本地 → 网盘' },
  { value: 'cloud', label: '网盘 → 网盘' }
]

const backupDeletePolicyOptions: SegmentedOption[] = [
  { value: 'keep', label: '保留目标独有' },
  { value: 'mirror', label: '镜像严格一致' }
]

const backupSchedulePresets = [
  { value: '', label: '仅手动执行' },
  { value: '0 * * * *', label: '每小时整点 (0 * * * *)' },
  { value: '0 */6 * * *', label: '每 6 小时 (0 */6 * * *)' },
  { value: '0 2 * * *', label: '每天凌晨 2 点 (0 2 * * *)' },
  { value: 'custom', label: '自定义 Cron 表达式' }
]

const backupForm = reactive({
  id: '',
  sourceKind: 'local' as 'local' | 'cloud',
  sourceAccountId: '',
  sourceVFSDir: '',
  accountId: '',
  label: '',
  localDir: '',
  remoteVFSDir: '',
  extraSubdir: '',
  schedulePreset: '',
  scheduleCron: '',
  deletePolicy: 'keep' as 'keep' | 'mirror',
  confirmMirror: '',
  ignoreRules: '',
  verifyHash: true,
  wifiOnly: false,
  enabled: true,
  runNow: true
})

const taskForm = reactive({
  accountId: '',
  direction: 'download' as 'upload' | 'download',
  localPath: '',
  vfsPath: '',
  sequentialPlay: false
})

const taskBatchPaths = ref<string[]>([])
const taskPickedDirMode = ref(false)

type PickerTarget =
  | 'backup-local-dir'
  | 'backup-source-cloud-dir'
  | 'backup-remote-dir'
  | 'task-dl-vfs-multi'
  | 'task-dl-local-dir'
  | 'task-up-local-multi'
  | 'task-up-vfs-dir'

const pickerState = reactive<{
  open: boolean
  target: PickerTarget
  source: 'vfs' | 'local'
  mode: 'dir' | 'multi'
  initialPath: string
  title: string
  confirmLabel: string
}>({
  open: false,
  target: 'backup-local-dir',
  source: 'local',
  mode: 'dir',
  initialPath: '',
  title: '',
  confirmLabel: ''
})

let pollTimer: number | null = null

const activeTasks = computed(() => tasks.value.filter((t) => t.status !== 'done'))
const doneTasks = computed(() => tasks.value.filter((t) => t.status === 'done'))
const displayedTasks = computed(() =>
  activeSegment.value === 'done' ? doneTasks.value : activeTasks.value
)

const segmentOptions = computed<SegmentedOption[]>(() => [
  { value: 'active', label: '进行中', count: activeTasks.value.length },
  { value: 'done', label: '已完成', count: doneTasks.value.length },
  { value: 'backup', label: '自动备份', count: backupJobs.value.length }
])

const runningOrQueuedCount = computed(
  () => tasks.value.filter((t) => t.status === 'running' || t.status === 'queued').length
)

const hasDoneTasks = computed(() => doneTasks.value.length > 0)

const backupCloudOptions = computed(() => {
  const seen = new Set<string>()
  const list: Array<{ accountId: string; displayName: string }> = []
  for (const d of props.drives ?? []) {
    if (d.is_temp_share || !d.id || seen.has(d.id)) continue
    seen.add(d.id)
    list.push({
      accountId: d.id,
      displayName: d.name || d.driver_title || d.driver
    })
  }
  for (const a of props.accounts) {
    if (seen.has(a.id)) continue
    seen.add(a.id)
    list.push({
      accountId: a.id,
      displayName: `${a.label} (${a.driver})`
    })
  }
  return list
})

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
    const drv = props.drives?.find((d) => !d.is_temp_share && d.id === matchedAccId)
    if (drv) return drv.name || drv.driver_title || '我的网盘'
    const acc = props.accounts.find((a) => a.id === matchedAccId)
    if (acc) return acc.label || acc.driver
  }
  return '我的网盘'
}

function formatCloudLocation(vfsPath: string, accId?: string): string {
  const raw = (vfsPath || '').replace(/\\/g, '/').trim()
  const driveName = readableDriveName(accId, raw)
  if (!raw || raw === '/') {
    return `${driveName} / 根目录`
  }
  const sortedMounts = [...props.mounts].sort((a, b) => b.vfs_path.length - a.vfs_path.length)
  for (const m of sortedMounts) {
    const base = m.vfs_path.replace(/\/+$/, '')
    if (!base) continue
    if (raw === base) {
      return `${readableDriveName(m.account_id || accId)} / 根目录`
    }
    if (raw.startsWith(base + '/')) {
      const rel = raw.slice(base.length + 1)
      return `${readableDriveName(m.account_id || accId)} / ${rel}`
    }
  }
  const stripped = raw.replace(/^\/+/, '')
  return stripped ? `${driveName} / ${stripped}` : `${driveName} / 根目录`
}

function mountRootForAccount(accId: string): string {
  const m = props.mounts.find((item) => item.account_id === accId && item.active)
  if (m) return m.vfs_path
  const anyM = props.mounts.find((item) => item.account_id === accId)
  return anyM ? anyM.vfs_path : '/'
}

function defaultMountPrefixForAccount(accId: string): string {
  const m = props.mounts.find((item) => item.account_id === accId)
  if (m) return m.vfs_path
  return '/'
}

function bytesPerSecToKBs(bps?: number): number {
  if (!bps || bps <= 0) return 0
  return Math.round(bps / 1024)
}

function kbsToBytesPerSec(kbs: number): number {
  if (!Number.isFinite(kbs) || kbs <= 0) return 0
  return Math.round(kbs) * 1024
}

function formatNetworkStatusLabel(pol: NetworkPolicyDTO): string {
  const typeMap: Record<string, string> = {
    wifi: 'Wi-Fi',
    cellular: '蜂窝移动网络',
    ethernet: '有线网络',
    none: '无网络连接',
    unknown: '常规网络'
  }
  const base = typeMap[pol.network_type] || '常规网络'
  return pol.metered ? `${base}（计费）` : base
}

async function loadData(silent = false) {
  if (!silent) loading.value = true
  try {
    const [tRes, bRes, limRes, polRes, cloudRes] = await Promise.all([
      api.listXferTasks(),
      api.listBackupJobs(),
      api.getXferLimits().catch(() => null),
      api.getNetworkPolicy().catch(() => null),
      api.getCloudXferSettings().catch(() => null)
    ])
    const taskList = Array.isArray(tRes?.tasks) ? tRes.tasks : []
    const jobList = Array.isArray(bRes?.jobs) ? bRes.jobs : []
    tasks.value = taskList
    backupJobs.value = jobList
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
    loadData(true)
  }
)

onMounted(() => {
  loadData()
  pollTimer = window.setInterval(() => {
    if (runningOrQueuedCount.value > 0) {
      loadData(true)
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

function openNewBackup() {
  const firstAcc = props.mounts[0]?.account_id || props.accounts[0]?.id || ''
  const secondAcc =
    backupCloudOptions.value.find((o) => o.accountId !== firstAcc)?.accountId || firstAcc
  backupForm.id = ''
  backupForm.sourceKind = 'local'
  backupForm.sourceAccountId = firstAcc
  backupForm.sourceVFSDir = defaultMountPrefixForAccount(firstAcc)
  backupForm.accountId = secondAcc
  backupForm.label = ''
  backupForm.localDir = ''
  backupForm.remoteVFSDir = defaultMountPrefixForAccount(secondAcc)
  backupForm.extraSubdir = 'Backup'
  backupForm.schedulePreset = ''
  backupForm.scheduleCron = ''
  backupForm.deletePolicy = 'keep'
  backupForm.confirmMirror = ''
  backupForm.ignoreRules = ''
  backupForm.verifyHash = true
  backupForm.wifiOnly = false
  backupForm.enabled = true
  backupForm.runNow = true
  showBackupSheet.value = true
}

function openEditBackup(job: BackupJobItem) {
  const srcKind = job.source_kind === 'cloud' ? 'cloud' : 'local'
  const knownPresets = ['', '0 * * * *', '0 */6 * * *', '0 2 * * *']
  const cron = job.schedule_cron || ''
  backupForm.id = job.id
  backupForm.sourceKind = srcKind
  backupForm.sourceAccountId =
    job.source_account_id || props.mounts[0]?.account_id || props.accounts[0]?.id || ''
  backupForm.sourceVFSDir =
    job.source_vfs_dir || defaultMountPrefixForAccount(backupForm.sourceAccountId)
  backupForm.accountId = job.account_id
  backupForm.label = job.label
  backupForm.localDir = job.local_dir
  backupForm.remoteVFSDir = job.remote_vfs_dir
  backupForm.extraSubdir = ''
  backupForm.schedulePreset = knownPresets.includes(cron) ? cron : 'custom'
  backupForm.scheduleCron = cron
  backupForm.deletePolicy = job.delete_policy === 'mirror' ? 'mirror' : 'keep'
  backupForm.confirmMirror = ''
  backupForm.ignoreRules = job.ignore_rules || ''
  backupForm.verifyHash = job.verify_hash !== false
  backupForm.wifiOnly = Boolean(job.wifi_only)
  backupForm.enabled = job.enabled !== false
  backupForm.runNow = false
  showBackupSheet.value = true
}

function handleBackupSourceKindChange(val: string) {
  const next = val === 'cloud' ? 'cloud' : 'local'
  backupForm.sourceKind = next
  if (next === 'cloud') {
    if (!backupForm.sourceAccountId) {
      backupForm.sourceAccountId = props.mounts[0]?.account_id || props.accounts[0]?.id || ''
    }
    if (!backupForm.sourceVFSDir || backupForm.sourceVFSDir === '/') {
      backupForm.sourceVFSDir = defaultMountPrefixForAccount(backupForm.sourceAccountId)
    }
    if (backupForm.accountId === backupForm.sourceAccountId) {
      const alt = backupCloudOptions.value.find(
        (o) => o.accountId !== backupForm.sourceAccountId
      )?.accountId
      if (alt) {
        backupForm.accountId = alt
        backupForm.remoteVFSDir = defaultMountPrefixForAccount(alt)
      }
    }
  }
}

function handleBackupSchedulePresetChange() {
  if (backupForm.schedulePreset !== 'custom') {
    backupForm.scheduleCron = backupForm.schedulePreset
  }
}

async function openBackupDetails(job: BackupJobItem) {
  backupInspectJob.value = job
  backupInspectLoading.value = true
  backupInspectState.value = null
  backupInspectFailures.value = []
  try {
    const [stRes, failRes] = await Promise.all([
      api.getBackupState(job.id).catch(() => null),
      api.listBackupFailures(job.id).catch(() => null)
    ])
    backupInspectState.value = stRes
    backupInspectFailures.value = failRes?.failures ?? []
  } finally {
    backupInspectLoading.value = false
  }
}

function backupJobSubtitle(job: BackupJobItem): string {
  const isCloud = job.source_kind === 'cloud'
  const srcPart = isCloud
    ? `[云盘同步] ${formatCloudLocation(job.source_vfs_dir || '/', job.source_account_id)}`
    : `[本地备份] ${job.local_dir || '--'}`
  const dstPart = formatCloudLocation(job.remote_vfs_dir, job.account_id)
  const tags: string[] = []
  if (!job.enabled) tags.push('已停用')
  if (job.schedule_cron) tags.push(`定时 ${job.schedule_cron}`)
  if (job.delete_policy === 'mirror') tags.push('镜像一致')
  if (job.wifi_only) tags.push('仅 Wi-Fi')
  if (job.last_status) tags.push(job.last_status)
  return `${srcPart}  →  ${dstPart}${tags.length > 0 ? ' · ' + tags.join(' · ') : ''}`
}

function openNewTask() {
  const firstAcc = props.mounts[0]?.account_id || props.accounts[0]?.id || ''
  const rootVFS = mountRootForAccount(firstAcc)
  taskForm.accountId = firstAcc
  taskForm.direction = 'download'
  taskForm.localPath = localStorage.getItem('rockpan_last_dl_dir') || ''
  taskForm.vfsPath = rootVFS !== '/' ? rootVFS : '/'
  taskForm.sequentialPlay = false
  taskBatchPaths.value = []
  taskPickedDirMode.value = Boolean(taskForm.localPath)
  showTaskSheet.value = true
}

function handleTaskDirectionChange() {
  taskBatchPaths.value = []
  taskForm.sequentialPlay = false
  if (taskForm.direction === 'download') {
    taskForm.localPath = localStorage.getItem('rockpan_last_dl_dir') || ''
    taskForm.vfsPath = mountRootForAccount(taskForm.accountId)
    taskPickedDirMode.value = Boolean(taskForm.localPath)
  } else {
    taskForm.localPath = ''
    taskForm.vfsPath = mountRootForAccount(taskForm.accountId)
    taskPickedDirMode.value = taskForm.vfsPath !== '/'
  }
}

function clearTaskBatchSelection() {
  taskBatchPaths.value = []
}

function openPicker(target: PickerTarget) {
  pickerState.target = target
  switch (target) {
    case 'backup-local-dir':
      pickerState.source = 'local'
      pickerState.mode = 'dir'
      pickerState.initialPath = backupForm.localDir.trim()
      pickerState.title = '选择本地待备份源文件夹'
      pickerState.confirmLabel = '使用此本地目录'
      break
    case 'backup-source-cloud-dir':
      pickerState.source = 'vfs'
      pickerState.mode = 'dir'
      pickerState.initialPath =
        backupForm.sourceVFSDir.trim() || mountRootForAccount(backupForm.sourceAccountId)
      pickerState.title = '选择同步源网盘目录'
      pickerState.confirmLabel = '以此目录为同步源'
      break
    case 'backup-remote-dir':
      pickerState.source = 'vfs'
      pickerState.mode = 'dir'
      pickerState.initialPath =
        backupForm.remoteVFSDir.trim() || mountRootForAccount(backupForm.accountId)
      pickerState.title = '选择云端备份目标目录'
      pickerState.confirmLabel = '使用此云端目录'
      break
    case 'task-dl-vfs-multi':
      pickerState.source = 'vfs'
      pickerState.mode = 'multi'
      pickerState.initialPath = mountRootForAccount(taskForm.accountId)
      pickerState.title = '勾选待下载的云端文件或单层目录'
      pickerState.confirmLabel = '确认加入待下载列表'
      break
    case 'task-dl-local-dir':
      pickerState.source = 'local'
      pickerState.mode = 'dir'
      pickerState.initialPath =
        taskForm.localPath.trim() || localStorage.getItem('rockpan_last_dl_dir') || ''
      pickerState.title = '选择本地下载保存目录'
      pickerState.confirmLabel = '保存到此目录'
      break
    case 'task-up-local-multi':
      pickerState.source = 'local'
      pickerState.mode = 'multi'
      pickerState.initialPath = localStorage.getItem('rockpan_last_up_dir') || ''
      pickerState.title = '勾选待上传的本地文件或单层目录'
      pickerState.confirmLabel = '确认加入待上传列表'
      break
    case 'task-up-vfs-dir':
      pickerState.source = 'vfs'
      pickerState.mode = 'dir'
      pickerState.initialPath =
        taskForm.vfsPath.trim() || mountRootForAccount(taskForm.accountId)
      pickerState.title = '选择云端上传目标目录'
      pickerState.confirmLabel = '上传到此云端目录'
      break
  }
  pickerState.open = true
}

function handlePickerConfirm(res: BrowserSelectedResult) {
  pickerState.open = false
  switch (pickerState.target) {
    case 'backup-local-dir':
      backupForm.localDir = res.currentPath
      break
    case 'backup-source-cloud-dir':
      backupForm.sourceVFSDir = res.currentPath
      if (res.accountId) {
        backupForm.sourceAccountId = res.accountId
      }
      break
    case 'backup-remote-dir':
      backupForm.remoteVFSDir = res.currentPath
      if (res.accountId) {
        backupForm.accountId = res.accountId
      }
      break
    case 'task-dl-vfs-multi':
      taskBatchPaths.value = res.paths
      if (res.paths.length === 1) {
        taskForm.vfsPath = res.paths[0]
      }
      if (res.accountId) {
        taskForm.accountId = res.accountId
      }
      break
    case 'task-dl-local-dir':
      taskForm.localPath = res.currentPath
      taskPickedDirMode.value = true
      localStorage.setItem('rockpan_last_dl_dir', res.currentPath)
      break
    case 'task-up-local-multi':
      taskBatchPaths.value = res.paths
      if (res.paths.length === 1) {
        taskForm.localPath = res.paths[0]
      }
      if (res.currentPath) {
        localStorage.setItem('rockpan_last_up_dir', res.currentPath)
      }
      break
    case 'task-up-vfs-dir':
      taskForm.vfsPath = res.currentPath
      taskPickedDirMode.value = true
      if (res.accountId) {
        taskForm.accountId = res.accountId
      }
      break
  }
}

function shortLeafName(p: string): string {
  const norm = p.replace(/\\/g, '/').replace(/\/+$/, '')
  const idx = norm.lastIndexOf('/')
  return idx >= 0 ? norm.slice(idx + 1) : norm
}

async function handleSaveBackup() {
  const baseRemote = backupForm.remoteVFSDir.trim().replace(/\/+$/, '') || '/'
  const sub = backupForm.extraSubdir.trim().replace(/^[\\/]+|[\\/]+$/g, '')
  const targetRemoteDir = sub ? (baseRemote === '/' ? `/${sub}` : `${baseRemote}/${sub}`) : baseRemote
  if (!backupForm.accountId || !targetRemoteDir || targetRemoteDir === '/') {
    emit('notify', 'warn', '请选择目标网盘与目标存储目录')
    return
  }
  if (backupForm.sourceKind === 'cloud') {
    const cleanSrc = backupForm.sourceVFSDir.trim().replace(/\/+$/, '') || '/'
    if (cleanSrc === '/') {
      emit('notify', 'warn', '请选择具体的源云端同步文件夹')
      return
    }
    if (
      targetRemoteDir === cleanSrc ||
      targetRemoteDir.startsWith(`${cleanSrc}/`) ||
      cleanSrc.startsWith(`${targetRemoteDir}/`)
    ) {
      emit('notify', 'warn', '源云端目录与目标云端目录不能相同或互为父子目录')
      return
    }
  } else if (!backupForm.localDir.trim()) {
    emit('notify', 'warn', '请选择待备份的本地源文件夹')
    return
  }
  if (backupForm.deletePolicy === 'mirror') {
    if (!backupForm.label.trim()) {
      emit('notify', 'warn', '启用镜像删除模式必须先填写规则名称')
      return
    }
    if (backupForm.confirmMirror.trim() !== backupForm.label.trim()) {
      emit('notify', 'warn', '请准确输入上方规则名称以确认开启镜像删除模式')
      return
    }
  }

  busy.value = true
  try {
    const cronVal =
      backupForm.schedulePreset === 'custom'
        ? backupForm.scheduleCron.trim()
        : backupForm.schedulePreset
    const res = await api.saveBackupJob({
      id: backupForm.id || undefined,
      source_kind: backupForm.sourceKind,
      source_account_id: backupForm.sourceKind === 'cloud' ? backupForm.sourceAccountId : '',
      source_vfs_dir: backupForm.sourceKind === 'cloud' ? backupForm.sourceVFSDir.trim() : '',
      account_id: backupForm.accountId,
      label: backupForm.label.trim(),
      local_dir: backupForm.sourceKind === 'local' ? backupForm.localDir.trim() : '',
      remote_vfs_dir: targetRemoteDir,
      schedule_cron: cronVal,
      delete_policy: backupForm.deletePolicy,
      confirm_mirror: backupForm.deletePolicy === 'mirror' ? backupForm.confirmMirror.trim() : '',
      ignore_rules: backupForm.ignoreRules,
      verify_hash: backupForm.verifyHash,
      wifi_only: backupForm.wifiOnly,
      enabled: backupForm.enabled,
      run_now: backupForm.runNow
    })
    showBackupSheet.value = false
    const kindWord = backupForm.sourceKind === 'cloud' ? '跨盘同步规则' : '本地备份规则'
    emit(
      'notify',
      'success',
      res.summary ? `${kindWord}已启动：${res.summary.message}` : `${kindWord}已保存`
    )
    await loadData(true)
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '保存同步规则失败')
  } finally {
    busy.value = false
  }
}

async function handleTriggerBackup(job: BackupJobItem) {
  busy.value = true
  try {
    const sum = await api.runBackupJob(job.id)
    emit('notify', 'success', sum.message)
    await loadData(true)
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '执行增量扫描失败')
  } finally {
    busy.value = false
  }
}

async function handleDeleteBackup(job: BackupJobItem) {
  busy.value = true
  try {
    await api.deleteBackupJob(job.id)
    emit('notify', 'info', `已移除备份规则「${job.label}」`)
    await loadData(true)
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '删除备份规则失败')
  } finally {
    busy.value = false
  }
}

async function handleCreateTask() {
  if (!taskForm.accountId) {
    emit('notify', 'warn', '请先选择所属网盘账号')
    return
  }
  const cleanLocal = taskForm.localPath.trim()
  const cleanVFS = taskForm.vfsPath.trim()

  if (taskForm.direction === 'download') {
    const sources = taskBatchPaths.value.length > 0 ? taskBatchPaths.value : cleanVFS ? [cleanVFS] : []
    if (sources.length === 0 || !cleanLocal) {
      emit('notify', 'warn', '请浏览勾选待下载的云端文件，并指定本地保存目录')
      return
    }
    busy.value = true
    try {
      if (taskBatchPaths.value.length > 0 || taskPickedDirMode.value) {
        const res = await api.createXferBatch({
          account_id: taskForm.accountId,
          direction: 'download',
          vfs_paths: sources,
          target_local_dir: cleanLocal
        })
        localStorage.setItem('rockpan_last_dl_dir', cleanLocal)
        showTaskSheet.value = false
        emit('notify', 'success', `已批量加入 ${res.enqueued_count} 条断点下载任务`)
      } else {
        await api.createXferTask({
          account_id: taskForm.accountId,
          direction: 'download',
          local_path: cleanLocal,
          vfs_path: cleanVFS,
          sequential_play: taskForm.sequentialPlay || undefined
        })
        showTaskSheet.value = false
        emit('notify', 'success', '断点下载任务已加入队列')
      }
      await loadData(true)
    } catch (err) {
      emit('notify', 'error', err instanceof Error ? err.message : '创建下载任务失败')
    } finally {
      busy.value = false
    }
    return
  }

  // 上传方向：支持多选本地文件/单层目录批量上传到目标云端目录，也保留单文件精确路径上传。
  const localSources =
    taskBatchPaths.value.length > 0 ? taskBatchPaths.value : cleanLocal ? [cleanLocal] : []
  if (localSources.length === 0 || !cleanVFS) {
    emit('notify', 'warn', '请浏览勾选待上传的本地文件，并指定网盘目标目录')
    return
  }
  busy.value = true
  try {
    if (taskBatchPaths.value.length > 0 || taskPickedDirMode.value || cleanVFS.endsWith('/')) {
      const res = await api.createXferBatch({
        account_id: taskForm.accountId,
        direction: 'upload',
        local_paths: localSources,
        target_vfs_dir: cleanVFS
      })
      showTaskSheet.value = false
      emit('notify', 'success', `已批量加入 ${res.enqueued_count} 条分片上传任务`)
    } else {
      await api.createXferTask({
        account_id: taskForm.accountId,
        direction: 'upload',
        local_path: cleanLocal,
        vfs_path: cleanVFS
      })
      showTaskSheet.value = false
      emit('notify', 'success', '分片上传任务已加入队列')
    }
    await loadData(true)
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '创建上传任务失败')
  } finally {
    busy.value = false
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
    await api.clearDoneXferTasks()
    emit('notify', 'info', '已清理已完成传输记录')
    await loadData(true)
  } finally {
    busy.value = false
  }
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
    <header class="rp-view__header">
      <div>
        <h1 class="rp-view__title">断点续传与跨盘自动同步</h1>
        <p class="rp-view__subtitle">
          &lt;50 MiB 跨盘内存流式直通 · ≥50 MiB .part 断点续传 · 支持本地/云端源盘自动增量同步与多盘冗余
        </p>
      </div>
      <div class="rp-view__actions">
        <button type="button" class="rp-btn rp-btn--secondary" @click="openNewTask">
          <Plus :size="16" :stroke-width="1.5" />
          <span>新建传输</span>
        </button>
        <button type="button" class="rp-btn rp-btn--primary" @click="openNewBackup">
          <FolderSync :size="16" :stroke-width="1.5" />
          <span>新建同步 / 备份</span>
        </button>
      </div>
    </header>

    <div class="rp-section-bar">
      <RpSegmented
        :model-value="activeSegment"
        :options="segmentOptions"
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

    <!-- S5-03：多线程分片下载并发倍率切换与活跃并发实时指示 -->
    <div v-if="activeSegment !== 'backup'" class="rp-speed-tier-card">
      <div class="rp-speed-tier-card__row">
        <div class="rp-speed-tier-card__info">
          <div class="rp-speed-tier-card__title">
            <Gauge :size="16" :stroke-width="1.6" class="rp-speed-tier-card__icon" />
            <span>大文件多线程分片倍率</span>
            <span class="rp-speed-tier-card__badge">
              活跃分片并发：{{ activeChunkWorkers }} 路
            </span>
          </div>
          <p class="rp-speed-tier-card__desc">
            仅对 ≥16 MiB 非边下边播且支持 Range 的下载启用多线程分片共写，分片进度自动持久化支持断点续传。
          </p>
        </div>
        <RpSegmented
          :model-value="speedTier"
          :options="speedTierOptions"
          :disabled="tierBusy"
          aria-label="选择大文件多线程分片速度倍率"
          @update:model-value="handleChangeSpeedTier"
        />
      </div>
      <div v-if="speedTier === 'turbo'" class="rp-speed-tier-card__warn" role="status">
        <ShieldAlert :size="15" :stroke-width="1.6" />
        <span>
          超载 ×3.0 风险提示：同时仅对 1 个大文件放宽 3 倍分片连接预算，部分网盘高并发可能触发临时限流或风控降速。
        </span>
      </div>
    </div>

    <!-- S7-03：全局上下行令牌桶限速与仅 Wi-Fi 网络守卫 -->
    <section v-if="activeSegment !== 'backup'" class="rp-throttle-card" aria-label="全局限速与仅 Wi-Fi 传输守卫">
      <div v-if="networkPolicy.paused_by_network" class="rp-throttle-card__alert" role="status">
        <ShieldAlert :size="15" :stroke-width="1.6" />
        <span>
          已自动挂起传输与备份队列：当前处于{{ formatNetworkStatusLabel(networkPolicy) }}，连回非计费 Wi-Fi 后将自动恢复。
        </span>
      </div>

      <div class="rp-throttle-card__top">
        <div class="rp-throttle-card__wifi">
          <div class="rp-throttle-card__title">
            <Wifi :size="16" :stroke-width="1.6" class="rp-speed-tier-card__icon" />
            <span>仅 Wi-Fi 自动传输与备份</span>
            <span
              class="rp-throttle-card__net-badge rp-tabular"
              :class="{ 'rp-throttle-card__net-badge--blocked': networkPolicy.paused_by_network }"
            >
              {{ formatNetworkStatusLabel(networkPolicy) }}
            </span>
          </div>
          <p class="rp-speed-tier-card__desc">
            开启后，检测到蜂窝移动网络或计费连接时自动暂停在途队列，连回非计费 Wi-Fi 仅恢复网络挂起任务。
          </p>
        </div>
        <RpSwitch
          :model-value="networkPolicy.wifi_only"
          :disabled="networkPolicyBusy"
          label="仅 Wi-Fi 自动传输与备份"
          @update:model-value="handleToggleWifiOnly"
        />
      </div>

      <div class="rp-throttle-card__limits">
        <div class="rp-throttle-card__inputs">
          <div class="rp-throttle-card__field">
            <label class="rp-label" for="xfer-global-down-kb">全局下载限速 (KB/s，0 不限速)</label>
            <input
              id="xfer-global-down-kb"
              v-model.number="globalDownKBs"
              type="number"
              min="0"
              step="64"
              class="rp-input rp-tabular"
              :disabled="limitsBusy"
            />
          </div>
          <div class="rp-throttle-card__field">
            <label class="rp-label" for="xfer-global-up-kb">全局上传限速 (KB/s，0 不限速)</label>
            <input
              id="xfer-global-up-kb"
              v-model.number="globalUpKBs"
              type="number"
              min="0"
              step="64"
              class="rp-input rp-tabular"
              :disabled="limitsBusy"
            />
          </div>
          <div class="rp-throttle-card__apply">
            <button
              type="button"
              class="rp-btn rp-btn--primary"
              :disabled="limitsBusy"
              @click="handleSaveGlobalLimits"
            >
              应用限速
            </button>
          </div>
        </div>

        <div class="rp-throttle-card__presets" role="group" aria-label="全局上下行限速预设">
          <button
            v-for="preset in globalLimitPresets"
            :key="preset.kbps"
            type="button"
            class="rp-limit-chip rp-tabular"
            :class="{
              'rp-limit-chip--active':
                globalDownKBs === preset.kbps && globalUpKBs === preset.kbps
            }"
            :disabled="limitsBusy"
            @click="applyGlobalLimitPreset(preset.kbps)"
          >
            {{ preset.label }}
          </button>
        </div>
      </div>

      <div class="rp-throttle-card__cloud">
        <div class="rp-throttle-card__wifi">
          <div class="rp-throttle-card__title">
            <ArrowLeftRight :size="16" :stroke-width="1.6" class="rp-speed-tier-card__icon" />
            <span>跨盘迁移默认冲突策略</span>
          </div>
          <p class="rp-speed-tier-card__desc">
            &lt;50 MiB 文件内存流式直通零落盘，≥50 MiB 自动分片暂存支持断点续传；后台遇到同名目标默认按此处策略处理。
          </p>
        </div>
        <RpSegmented
          :model-value="cloudConflictPolicy"
          :options="cloudConflictOptions"
          :disabled="cloudConflictBusy"
          aria-label="选择跨盘迁移默认同名冲突策略"
          @update:model-value="handleChangeCloudConflictPolicy"
        />
      </div>
    </section>

    <!-- 本地 / 云盘 -> 目标云盘单向增量同步与多盘冗余规则 -->
    <RpInsetList
      v-if="activeSegment === 'backup'"
      title="自动增量同步与多盘冗余规则"
      :loading="loading && backupJobs.length === 0"
      :empty="backupJobs.length === 0"
      empty-text="尚未配置同步规则 — 点击右上角「新建同步 / 备份」支持本地文件夹备份或网盘→网盘多盘冗余同步"
      footer="支持零下载元数据/Hash 差异比对、Cron 定时触发、忽略规则过滤与单文件 3 次失败重试，默认仅增量追加不删除目标文件。"
    >
      <RpRow
        v-for="job in backupJobs"
        :key="job.id"
        :title="job.label"
        :subtitle="backupJobSubtitle(job)"
        :status-dot="job.enabled ? 'ok' : undefined"
      >
        <template #trailing>
          <button
            type="button"
            class="rp-btn rp-btn--primary"
            :disabled="busy"
            @click="handleTriggerBackup(job)"
          >
            <RefreshCw :size="15" :stroke-width="1.5" />
            <span>立即同步</span>
          </button>
          <button
            type="button"
            class="rp-btn rp-btn--secondary"
            :disabled="busy"
            @click="openBackupDetails(job)"
          >
            <span>明细</span>
          </button>
          <button
            type="button"
            class="rp-btn rp-btn--ghost"
            :disabled="busy"
            @click="openEditBackup(job)"
          >
            <span>编辑</span>
          </button>
          <button
            type="button"
            class="rp-btn rp-btn--danger-text"
            :disabled="busy"
            @click="handleDeleteBackup(job)"
          >
            <span>移除</span>
          </button>
        </template>
      </RpRow>
    </RpInsetList>

    <!-- 分片断点传输队列（单行严格 ≤ 3 要素，详情收归 Inspector） -->
    <RpInsetList
      v-else
      :loading="loading && displayedTasks.length === 0"
      :empty="displayedTasks.length === 0"
      :empty-text="
        activeSegment === 'done'
          ? '暂无已完成的传输记录'
          : '当前没有进行中的传输任务 — 点击「新建传输」或直接拖放文件进窗口即可上传'
      "
      footer="点击任意传输行可在右侧详情栏查看实时速率、ETA、看门狗重连次数与边下边播/外部推送操作。"
    >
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

    <!-- 新建 / 编辑增量同步与多盘冗余备份规则 Sheet -->
    <RpSheet
      :open="showBackupSheet"
      :title="backupForm.id ? '编辑自动增量同步规则' : '新建自动增量同步 / 冗余备份'"
      @close="showBackupSheet = false"
    >
      <div>
        <div class="rp-label">同步源类型</div>
        <RpSegmented
          :model-value="backupForm.sourceKind"
          :options="backupSourceKindOptions"
          aria-label="选择同步源类型"
          @update:model-value="handleBackupSourceKindChange"
        />
      </div>

      <div>
        <label class="rp-label" for="bk-label">规则名称{{ backupForm.deletePolicy === 'mirror' ? '（镜像模式必填）' : '（可选）' }}</label>
        <input
          id="bk-label"
          v-model="backupForm.label"
          class="rp-input"
          :placeholder="backupForm.sourceKind === 'cloud' ? '例如：百度盘工作目录冗余同步至夸克盘' : '例如：工作文档每日备份'"
        />
      </div>

      <template v-if="backupForm.sourceKind === 'cloud'">
        <div>
          <label class="rp-label" for="bk-src-acc">同步源网盘</label>
          <select
            id="bk-src-acc"
            v-model="backupForm.sourceAccountId"
            class="rp-select"
            @change="backupForm.sourceVFSDir = defaultMountPrefixForAccount(backupForm.sourceAccountId)"
          >
            <option v-for="opt in backupCloudOptions" :key="opt.accountId" :value="opt.accountId">
              {{ opt.displayName }}
            </option>
          </select>
        </div>

        <div>
          <label class="rp-label" for="bk-src-vfs">源云端文件夹</label>
          <div class="rp-picker-field">
            <div id="bk-src-vfs" class="rp-location-pill" role="status">
              {{ formatCloudLocation(backupForm.sourceVFSDir, backupForm.sourceAccountId) }}
            </div>
            <button
              type="button"
              class="rp-btn rp-btn--secondary rp-picker-field__btn"
              @click="openPicker('backup-source-cloud-dir')"
            >
              <FolderOpen :size="15" :stroke-width="1.5" />
              <span>浏览源目录…</span>
            </button>
          </div>
        </div>
      </template>

      <div v-else>
        <label class="rp-label" for="bk-local">本地源文件夹路径</label>
        <div class="rp-picker-field">
          <input
            id="bk-local"
            v-model="backupForm.localDir"
            class="rp-input"
            placeholder="点击右侧浏览选择，或手动输入本地绝对路径"
          />
          <button
            type="button"
            class="rp-btn rp-btn--secondary rp-picker-field__btn"
            @click="openPicker('backup-local-dir')"
          >
            <FolderOpen :size="15" :stroke-width="1.5" />
            <span>浏览选择…</span>
          </button>
        </div>
      </div>

      <div>
        <label class="rp-label" for="bk-acc">目标冗余网盘</label>
        <select
          id="bk-acc"
          v-model="backupForm.accountId"
          class="rp-select"
          @change="backupForm.remoteVFSDir = defaultMountPrefixForAccount(backupForm.accountId)"
        >
          <option v-for="opt in backupCloudOptions" :key="opt.accountId" :value="opt.accountId">
            {{ opt.displayName }}
          </option>
        </select>
      </div>

      <div>
        <label class="rp-label" for="bk-remote">目标云端文件夹（可选附加子目录）</label>
        <div class="rp-picker-field">
          <div id="bk-remote" class="rp-location-pill" role="status">
            {{ formatCloudLocation(backupForm.remoteVFSDir, backupForm.accountId) }}
          </div>
          <button
            type="button"
            class="rp-btn rp-btn--secondary rp-picker-field__btn"
            @click="openPicker('backup-remote-dir')"
          >
            <FolderOpen :size="15" :stroke-width="1.5" />
            <span>浏览目标…</span>
          </button>
        </div>
        <div class="rp-subdir-row">
          <label class="rp-label" for="bk-subdir">新建或指定子目录名（可选，留空直接存入所选目录）</label>
          <input
            id="bk-subdir"
            v-model="backupForm.extraSubdir"
            class="rp-input"
            placeholder="例如：BackupNotes（留空则直接使用上方目录）"
          />
        </div>
      </div>

      <div>
        <label class="rp-label" for="bk-cron-preset">自动定时调度（Cron）</label>
        <select
          id="bk-cron-preset"
          v-model="backupForm.schedulePreset"
          class="rp-select"
          @change="handleBackupSchedulePresetChange"
        >
          <option v-for="p in backupSchedulePresets" :key="p.value" :value="p.value">
            {{ p.label }}
          </option>
        </select>
        <div v-if="backupForm.schedulePreset === 'custom'" class="rp-subdir-row">
          <label class="rp-label" for="bk-cron-custom">自定义 Cron 表达式（5 段：分 时 日 月 周）</label>
          <input
            id="bk-cron-custom"
            v-model="backupForm.scheduleCron"
            class="rp-input rp-tabular"
            placeholder="例如：*/30 * * * * 或 0 3 * * 1-5"
          />
        </div>
      </div>

      <div>
        <div class="rp-label">源端已删除文件处理策略</div>
        <RpSegmented
          :model-value="backupForm.deletePolicy"
          :options="backupDeletePolicyOptions"
          aria-label="选择源端删除处理策略"
          @update:model-value="(val) => (backupForm.deletePolicy = val as 'keep' | 'mirror')"
        />
        <div v-if="backupForm.deletePolicy === 'mirror'" class="rp-backup-warn-box">
          <div class="rp-backup-warn-box__msg">
            <ShieldAlert :size="15" :stroke-width="1.6" />
            <span>
              警告：镜像一致模式下，源端删除的文件也会在目标网盘删除！为防止误操作，请完整输入上方规则名称确认。
            </span>
          </div>
          <label class="rp-label" for="bk-confirm-mirror">二次确认规则名称</label>
          <input
            id="bk-confirm-mirror"
            v-model="backupForm.confirmMirror"
            class="rp-input"
            :placeholder="`请输入「${backupForm.label.trim() || '规则名称'}」`"
          />
        </div>
      </div>

      <div>
        <label class="rp-label" for="bk-ignore">忽略规则（支持通配符与目录斜杠，一行一条）</label>
        <textarea
          id="bk-ignore"
          v-model="backupForm.ignoreRules"
          rows="3"
          class="rp-input rp-textarea"
          placeholder="例如：&#10;*.tmp&#10;node_modules/&#10;.git/"
        />
      </div>

      <div class="rp-inline-toggle">
        <div>
          <div class="rp-label">
            {{ backupForm.sourceKind === 'cloud' ? '零下载元数据与同算法 Hash 校验' : '启用 Hash 内容校验' }}
          </div>
          <div class="rp-hint">
            {{
              backupForm.sourceKind === 'cloud'
                ? '仅对比大小/修改时间与两盘返回的同算法摘要，绝不耗费流量下载源文件算哈希'
                : '当文件大小或时间戳变更时对比本地与云端哈希，避免内容相同重复上传'
            }}
          </div>
        </div>
        <RpSwitch v-model="backupForm.verifyHash" label="启用摘要比对" />
      </div>

      <div class="rp-inline-toggle">
        <div>
          <div class="rp-label">仅在非计费 Wi-Fi 下自动运行</div>
          <div class="rp-hint">处于蜂窝网络或计费连接时自动跳过本次自动扫描与传输</div>
        </div>
        <RpSwitch v-model="backupForm.wifiOnly" label="仅 Wi-Fi 运行" />
      </div>

      <div class="rp-inline-toggle">
        <div>
          <div class="rp-label">启用规则</div>
          <div class="rp-hint">关闭后将暂停该规则的 Cron 定时触发，仍可手动点立即同步</div>
        </div>
        <RpSwitch v-model="backupForm.enabled" label="启用同步规则" />
      </div>

      <div class="rp-inline-toggle">
        <div>
          <div class="rp-label">保存后立即执行一次增量扫描</div>
          <div class="rp-hint">自动对比差异并把新增/变更文件推入后台异步迁移队列</div>
        </div>
        <RpSwitch v-model="backupForm.runNow" label="保存后立即扫描" />
      </div>

      <template #footer>
        <button type="button" class="rp-btn rp-btn--ghost" @click="showBackupSheet = false">
          取消
        </button>
        <button
          type="button"
          class="rp-btn rp-btn--primary"
          :disabled="busy"
          @click="handleSaveBackup"
        >
          {{ backupForm.id ? '保存修改' : '保存规则' }}
        </button>
      </template>
    </RpSheet>

    <!-- 同步状态与单文件 3 次重试失败明细 Sheet -->
    <RpSheet
      :open="Boolean(backupInspectJob)"
      :title="backupInspectJob ? `同步明细 · ${backupInspectJob.label}` : '同步明细'"
      @close="backupInspectJob = null"
    >
      <template v-if="backupInspectJob">
        <div class="rp-backup-detail-meta">
          <div>{{ backupJobSubtitle(backupInspectJob) }}</div>
          <div v-if="backupInspectState" class="rp-backup-detail-stats rp-tabular">
            已记录基线 {{ backupInspectState.total }} 项 · 成功 {{ backupInspectState.synced_count }} 项 ·
            失败 {{ backupInspectState.failed_count }} 项
          </div>
        </div>

        <div v-if="backupInspectLoading" class="rp-hint">正在读取同步状态与失败明细…</div>
        <div v-else-if="backupInspectFailures.length === 0" class="rp-hint">
          当前同步规则暂无单文件失败记录。
        </div>
        <div v-else class="rp-backup-fail-list">
          <div
            v-for="item in backupInspectFailures"
            :key="item.rel_path"
            class="rp-backup-fail-item"
          >
            <div class="rp-backup-fail-item__top">
              <span class="rp-backup-fail-item__path">{{ item.rel_path }}</span>
              <span class="rp-backup-fail-item__badge rp-tabular">失败 {{ item.fail_count }} 次</span>
            </div>
            <div class="rp-backup-fail-item__err">{{ item.last_err }}</div>
          </div>
        </div>
      </template>
      <template #footer>
        <button type="button" class="rp-btn rp-btn--primary" @click="backupInspectJob = null">
          关闭
        </button>
      </template>
    </RpSheet>

    <!-- 新建批量/单文件上传与断点下载 Sheet -->
    <RpSheet :open="showTaskSheet" title="新建批量或大文件断点传输" @close="showTaskSheet = false">
      <div>
        <label class="rp-label" for="tk-dir">传输方向</label>
        <select
          id="tk-dir"
          v-model="taskForm.direction"
          class="rp-select"
          @change="handleTaskDirectionChange"
        >
          <option value="download">批量/断点下载（云端挂载文件 → 本地目录 .part 续传）</option>
          <option value="upload">批量/分片上传（本地文件或单层目录 → 云端挂载目录）</option>
        </select>
      </div>

      <div>
        <label class="rp-label" for="tk-acc">所属网盘</label>
        <select id="tk-acc" v-model="taskForm.accountId" class="rp-select">
          <option v-for="opt in backupCloudOptions" :key="opt.accountId" :value="opt.accountId">
            {{ opt.displayName }}
          </option>
        </select>
      </div>

      <template v-if="taskForm.direction === 'download'">
        <div>
          <label class="rp-label" for="tk-vfs-dl">待下载的云端文件或目录</label>
          <div v-if="taskBatchPaths.length > 0" class="rp-picked-summary">
            <div class="rp-picked-summary__top">
              <span class="rp-picked-summary__count">
                已勾选 {{ taskBatchPaths.length }} 项云端条目
              </span>
              <div class="rp-picked-summary__actions">
                <button
                  type="button"
                  class="rp-btn rp-btn--secondary"
                  @click="openPicker('task-dl-vfs-multi')"
                >
                  <FolderOpen :size="14" :stroke-width="1.5" />
                  <span>重新勾选…</span>
                </button>
                <button
                  type="button"
                  class="rp-btn rp-btn--ghost"
                  aria-label="清空已选云端条目"
                  @click="clearTaskBatchSelection"
                >
                  <X :size="14" :stroke-width="1.5" />
                </button>
              </div>
            </div>
            <div class="rp-picked-summary__chips">
              <span
                v-for="p in taskBatchPaths.slice(0, 4)"
                :key="p"
                class="rp-picked-chip"
              >
                {{ shortLeafName(p) }}
              </span>
              <span v-if="taskBatchPaths.length > 4" class="rp-picked-chip">
                +{{ taskBatchPaths.length - 4 }} 项
              </span>
            </div>
          </div>
          <div v-else class="rp-picker-field">
            <div id="tk-vfs-dl" class="rp-location-pill" role="status">
              {{ formatCloudLocation(taskForm.vfsPath, taskForm.accountId) }}
            </div>
            <button
              type="button"
              class="rp-btn rp-btn--secondary rp-picker-field__btn"
              @click="openPicker('task-dl-vfs-multi')"
            >
              <FolderOpen :size="15" :stroke-width="1.5" />
              <span>浏览勾选…</span>
            </button>
          </div>
        </div>

        <div>
          <label class="rp-label" for="tk-local-dl">本地保存目录</label>
          <div class="rp-picker-field">
            <input
              id="tk-local-dl"
              v-model="taskForm.localPath"
              class="rp-input"
              placeholder="点击右侧选择本地保存文件夹"
              @input="taskPickedDirMode = false"
            />
            <button
              type="button"
              class="rp-btn rp-btn--secondary rp-picker-field__btn"
              @click="openPicker('task-dl-local-dir')"
            >
              <FolderOpen :size="15" :stroke-width="1.5" />
              <span>浏览选择…</span>
            </button>
          </div>
        </div>

        <div
          v-if="taskBatchPaths.length === 0 && !taskPickedDirMode"
          class="rp-inline-toggle"
        >
          <div>
            <div class="rp-label">边下边播优先模式</div>
            <div class="rp-hint">优先顺序拉取文件首部并预取尾部 1 MiB 索引，就绪后可立即调用外部播放器</div>
          </div>
          <RpSwitch v-model="taskForm.sequentialPlay" label="开启边下边播优先模式" />
        </div>
      </template>

      <template v-else>
        <div>
          <label class="rp-label" for="tk-local-up">待上传的本地文件或单层目录</label>
          <div v-if="taskBatchPaths.length > 0" class="rp-picked-summary">
            <div class="rp-picked-summary__top">
              <span class="rp-picked-summary__count">
                已勾选 {{ taskBatchPaths.length }} 项本地条目
              </span>
              <div class="rp-picked-summary__actions">
                <button
                  type="button"
                  class="rp-btn rp-btn--secondary"
                  @click="openPicker('task-up-local-multi')"
                >
                  <FolderOpen :size="14" :stroke-width="1.5" />
                  <span>重新勾选…</span>
                </button>
                <button
                  type="button"
                  class="rp-btn rp-btn--ghost"
                  aria-label="清空已选本地条目并改回手动输入"
                  @click="clearTaskBatchSelection"
                >
                  <X :size="14" :stroke-width="1.5" />
                </button>
              </div>
            </div>
            <div class="rp-picked-summary__chips">
              <span
                v-for="p in taskBatchPaths.slice(0, 4)"
                :key="p"
                class="rp-picked-chip"
              >
                {{ shortLeafName(p) }}
              </span>
              <span v-if="taskBatchPaths.length > 4" class="rp-picked-chip">
                +{{ taskBatchPaths.length - 4 }} 项
              </span>
            </div>
          </div>
          <div v-else class="rp-picker-field">
            <input
              id="tk-local-up"
              v-model="taskForm.localPath"
              class="rp-input"
              placeholder="点击右侧浏览多选本地文件，或手动输入绝对路径"
            />
            <button
              type="button"
              class="rp-btn rp-btn--secondary rp-picker-field__btn"
              @click="openPicker('task-up-local-multi')"
            >
              <FolderOpen :size="15" :stroke-width="1.5" />
              <span>浏览勾选…</span>
            </button>
          </div>
        </div>

        <div>
          <label class="rp-label" for="tk-vfs-up">网盘上传目标目录</label>
          <div class="rp-picker-field">
            <div id="tk-vfs-up" class="rp-location-pill" role="status">
              {{ formatCloudLocation(taskForm.vfsPath, taskForm.accountId) }}
            </div>
            <button
              type="button"
              class="rp-btn rp-btn--secondary rp-picker-field__btn"
              @click="openPicker('task-up-vfs-dir')"
            >
              <FolderOpen :size="15" :stroke-width="1.5" />
              <span>浏览云端…</span>
            </button>
          </div>
        </div>
      </template>

      <template #footer>
        <button type="button" class="rp-btn rp-btn--ghost" @click="showTaskSheet = false">
          取消
        </button>
        <button
          type="button"
          class="rp-btn rp-btn--primary"
          :disabled="busy"
          @click="handleCreateTask"
        >
          {{
            taskBatchPaths.length > 1
              ? `批量入队 (${taskBatchPaths.length} 项)`
              : '加入传输队列'
          }}
        </button>
      </template>
    </RpSheet>

    <!-- 双态取消/删除未完成传输确认 Sheet（隔离保留 .part 与彻底删除） -->
    <RpSheet
      :open="Boolean(deleteConfirmTask)"
      title="移除未完成传输任务"
      @close="deleteConfirmTask = null"
    >
      <template v-if="deleteConfirmTask">
        <p v-if="isCloudTransferTask(deleteConfirmTask) && !deleteConfirmTask.local_path" class="rp-del-sheet__desc">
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

        <div class="rp-throttle-card__presets" role="group" aria-label="单任务限速快捷预设">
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

    <!-- 可复用云端 / 本地安全目录与多文件选择器 Sheet -->
    <RpFileBrowserSheet
      :open="pickerState.open"
      :source="pickerState.source"
      :mode="pickerState.mode"
      :initial-path="pickerState.initialPath"
      :title="pickerState.title"
      :confirm-label="pickerState.confirmLabel"
      @close="pickerState.open = false"
      @confirm="handlePickerConfirm"
    />
  </div>
</template>

<style scoped>
.rp-view__header {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: var(--space-4);
  margin-bottom: var(--space-6);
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
  align-items: center;
  gap: var(--space-2);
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

@media (prefers-reduced-motion: reduce) {
  .rp-task-item,
  .rp-task-item__del {
    transition: none;
  }
}

.rp-inline-toggle {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-4);
}

.rp-picker-field {
  display: flex;
  align-items: center;
  gap: var(--space-2);
}

.rp-picker-field__btn {
  flex-shrink: 0;
  white-space: nowrap;
}

.rp-picked-summary {
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
  padding: var(--space-3);
  border-radius: var(--radius-sm);
  border: 1px solid var(--color-separator);
  background-color: var(--color-bg-secondary);
}

.rp-picked-summary__top {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-2);
}

.rp-picked-summary__count {
  font-size: var(--text-subheadline);
  font-weight: 600;
  color: var(--color-accent-text);
}

.rp-location-pill {
  flex: 1;
  min-width: 0;
  min-height: 2.75rem;
  display: flex;
  align-items: center;
  padding: 0 var(--space-3);
  border-radius: var(--radius-sm);
  border: 1px solid var(--color-separator);
  background-color: var(--color-bg-secondary);
  color: var(--color-label-primary);
  font-size: var(--text-callout);
  font-weight: 500;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.rp-subdir-row {
  margin-top: var(--space-2);
}

.rp-picked-summary__actions {
  display: flex;
  align-items: center;
  gap: var(--space-2);
}

.rp-picked-summary__chips {
  display: flex;
  flex-wrap: wrap;
  gap: var(--space-1);
}

.rp-picked-chip {
  padding: 0.125rem var(--space-2);
  border-radius: var(--radius-pill);
  background-color: var(--color-bg-tertiary);
  border: 1px solid var(--color-separator);
  font-size: var(--text-caption);
  color: var(--color-label-primary);
  max-width: 14rem;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.rp-playable-badge {
  flex-shrink: 0;
  padding: 0.125rem var(--space-2);
  border-radius: var(--radius-pill);
  background-color: var(--color-green-tint);
  color: var(--color-green-text);
  font-size: var(--text-caption);
  font-weight: 600;
}

.rp-speed-tier-card {
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
  margin: 0 0 var(--space-4);
  padding: var(--space-3) var(--space-4);
  border-radius: var(--radius-md);
  border: 1px solid var(--color-separator);
  background-color: var(--color-bg-secondary);
}

.rp-speed-tier-card__row {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-3);
}

.rp-speed-tier-card__info {
  flex: 1;
  min-width: 15rem;
}

.rp-speed-tier-card__title {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--space-2);
  font-size: var(--text-subheadline);
  font-weight: 600;
  color: var(--color-label-primary);
}

.rp-speed-tier-card__icon {
  color: var(--color-accent-text);
  flex-shrink: 0;
}

.rp-speed-tier-card__badge {
  padding: 0.125rem var(--space-2);
  border-radius: var(--radius-pill);
  background-color: var(--color-accent-tint);
  color: var(--color-accent-text);
  font-size: var(--text-caption);
  font-weight: 600;
}

.rp-speed-tier-card__desc {
  margin: var(--space-1) 0 0;
  font-size: var(--text-caption);
  color: var(--color-label-secondary);
}

.rp-speed-tier-card__warn {
  display: flex;
  align-items: center;
  gap: var(--space-2);
  padding: var(--space-2) var(--space-3);
  border-radius: var(--radius-sm);
  background-color: var(--color-orange-tint);
  color: var(--color-orange-text);
  font-size: var(--text-caption);
  font-weight: 500;
}

.rp-throttle-card {
  display: flex;
  flex-direction: column;
  gap: var(--space-3);
  margin: 0 0 var(--space-4);
  padding: var(--space-3) var(--space-4);
  border-radius: var(--radius-md);
  border: 1px solid var(--color-separator);
  background-color: var(--color-bg-secondary);
}

.rp-throttle-card__alert {
  display: flex;
  align-items: center;
  gap: var(--space-2);
  padding: var(--space-2) var(--space-3);
  border-radius: var(--radius-sm);
  background-color: var(--color-orange-tint);
  color: var(--color-orange-text);
  font-size: var(--text-caption);
  font-weight: 600;
}

.rp-throttle-card__top {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-3);
}

.rp-throttle-card__wifi {
  flex: 1;
  min-width: 15rem;
}

.rp-throttle-card__title {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--space-2);
  font-size: var(--text-subheadline);
  font-weight: 600;
  color: var(--color-label-primary);
}

.rp-throttle-card__net-badge {
  padding: 0.125rem var(--space-2);
  border-radius: var(--radius-pill);
  background-color: var(--color-accent-tint);
  color: var(--color-accent-text);
  font-size: var(--text-caption);
  font-weight: 600;
}

.rp-throttle-card__net-badge--blocked {
  background-color: var(--color-orange-tint);
  color: var(--color-orange-text);
}

.rp-throttle-card__limits {
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
  padding-top: var(--space-2);
  border-top: 1px solid var(--color-separator);
}

.rp-throttle-card__cloud {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-3);
  padding-top: var(--space-2);
  border-top: 1px solid var(--color-separator);
}

.rp-throttle-card__inputs {
  display: flex;
  flex-wrap: wrap;
  align-items: flex-end;
  gap: var(--space-3);
}

.rp-throttle-card__field {
  flex: 1;
  min-width: 12rem;
}

.rp-throttle-card__apply {
  display: flex;
  align-items: flex-end;
}

.rp-throttle-card__presets {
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

.rp-textarea {
  min-height: 4.5rem;
  resize: vertical;
  font-family: var(--font-mono);
  font-size: var(--text-caption);
  line-height: 1.45;
  padding-top: var(--space-2);
  padding-bottom: var(--space-2);
}

.rp-backup-warn-box {
  margin-top: var(--space-2);
  padding: var(--space-3);
  border-radius: var(--radius-sm);
  background-color: var(--color-orange-tint);
  color: var(--color-orange-text);
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
}

.rp-backup-warn-box__msg {
  display: flex;
  align-items: flex-start;
  gap: var(--space-2);
  font-size: var(--text-caption);
  font-weight: 600;
  line-height: 1.4;
}

.rp-backup-detail-meta {
  display: flex;
  flex-direction: column;
  gap: var(--space-1);
  padding: var(--space-3);
  border-radius: var(--radius-sm);
  background-color: var(--color-bg-secondary);
  border: 1px solid var(--color-separator);
  font-size: var(--text-footnote);
  color: var(--color-label-secondary);
}

.rp-backup-detail-stats {
  font-weight: 600;
  color: var(--color-label-primary);
}

.rp-backup-fail-list {
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
  max-height: 18rem;
  overflow-y: auto;
}

.rp-backup-fail-item {
  padding: var(--space-2) var(--space-3);
  border-radius: var(--radius-sm);
  background-color: var(--color-red-tint);
  border: 1px solid var(--color-separator);
}

.rp-backup-fail-item__top {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-2);
}

.rp-backup-fail-item__path {
  font-size: var(--text-footnote);
  font-weight: 600;
  color: var(--color-label-primary);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.rp-backup-fail-item__badge {
  flex-shrink: 0;
  font-size: var(--text-caption);
  font-weight: 600;
  color: var(--color-red-text);
}

.rp-backup-fail-item__err {
  margin-top: var(--space-1);
  font-size: var(--text-caption);
  color: var(--color-red-text);
}
</style>
