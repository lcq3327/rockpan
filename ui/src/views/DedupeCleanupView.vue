<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import {
  Check,
  Clock,
  Copy,
  Database,
  File as FileIcon,
  Folder,
  FolderOpen,
  HardDrive,
  Lock,
  Play,
  RefreshCw,
  ShieldAlert,
  ShieldCheck,
  SlidersHorizontal,
  Trash2,
  X
} from 'lucide-vue-next'
import {
  api,
  formatByteSize,
  formatTimestampSec,
  type DedupeCleanResponse,
  type DedupeDriveStatusDTO,
  type DedupeFileDTO,
  type DedupeGroupDTO,
  type DedupeMatchMode,
  type DedupeScanDTO,
  type DriveEntityDTO,
  type QuickAccessItemDTO
} from '../api/client'
import {
  p5Api,
  type CleanEmptyDirsResponse,
  type EmptyDirDriveStatusDTO,
  type EmptyDirItemDTO,
  type EmptyDirScanDTO,
  type StorageAnalyticsResponse
} from '../api/p5'
import RpSegmented, { type SegmentedOption } from '../components/RpSegmented.vue'
import RpSheet from '../components/RpSheet.vue'
import RpSwitch from '../components/RpSwitch.vue'

type GovernanceTab = 'dedupe' | 'analytics' | 'empty_dirs'
type GroupFilterKey = 'all' | 'exact' | 'likely' | 'cross_drive'
type SmartKeepPreset = 'keep_newest' | 'keep_oldest' | 'keep_shortest_path'

interface StorageCategoryItem {
  category: 'video' | 'image' | 'doc' | 'archive' | 'audio' | 'other' | string
  total_bytes: number
  file_count: number
}

interface StorageDirItem {
  account_id: string
  vfs_path: string
  total_bytes: number
  file_count: number
}

interface ExtendedStorageAnalyticsResponse extends StorageAnalyticsResponse {
  by_category?: StorageCategoryItem[]
  top_dirs?: StorageDirItem[]
  cold_days?: number
  encrypted_isolated?: boolean
}

type CleanEmptyDirsResult = CleanEmptyDirsResponse

const props = defineProps<{
  drives: DriveEntityDTO[]
  allowDelete: boolean
}>()

const emit = defineEmits<{
  notify: [tone: 'info' | 'success' | 'warn' | 'error', msg: string]
  jumpToFile: [item: QuickAccessItemDTO]
  openSecuritySettings: []
  cleaned: []
}>()

const activeTab = ref<GovernanceTab>('dedupe')

// 空间分布与空目录清理状态（按需懒加载，保证默认查重视图零额外请求）
const analytics = ref<ExtendedStorageAnalyticsResponse | null>(null)
const analyticsLoaded = ref(false)
const analyticsLoading = ref(false)
const analyticsError = ref('')
const coldDays = ref<90 | 180 | 365>(180)
const topFileFilter = ref('')
const coldFileFilter = ref('')

const emptyScan = ref<EmptyDirScanDTO | null>(null)
const emptyScanLoaded = ref(false)
const loadingEmptyLatest = ref(false)
const startingEmptyScan = ref(false)
const cancellingEmptyScan = ref(false)
const selectedEmptyMap = ref<Record<string, boolean>>({})
const emptyConfirmSheetOpen = ref(false)
const cleaningEmptyBusy = ref(false)
const lastEmptyCleanReport = ref<CleanEmptyDirsResult | null>(null)

const coldDaysPresets: Array<{ days: 90 | 180 | 365; label: string }> = [
  { days: 90, label: '超过 90 天' },
  { days: 180, label: '超过 180 天（默认）' },
  { days: 365, label: '超过 365 天' }
]

const scan = ref<DedupeScanDTO | null>(null)
const loadingLatest = ref(false)
const startingScan = ref(false)
const cancellingScan = ref(false)

const governanceTabOptions = computed<SegmentedOption[]>(() => [
  {
    value: 'dedupe',
    label: '重复文件',
    count: scan.value?.group_count ? scan.value.group_count : undefined
  },
  {
    value: 'analytics',
    label: '空间分布与冷数据'
  },
  {
    value: 'empty_dirs',
    label: '空目录清理',
    count: emptyScan.value?.empty_count ? emptyScan.value.empty_count : undefined
  }
])

// 扫描配置参数
const selectedDriveIds = ref<string[]>([])
const hasTouchedDrives = ref(false)
const matchMode = ref<DedupeMatchMode>('smart')
const minSizeBytes = ref<number>(1024 * 1024)
const includeEncrypted = ref(false)

const matchModeOptions: SegmentedOption[] = [
  { value: 'smart', label: '智能精准（摘要优先）' },
  { value: 'hash_only', label: '仅摘要完全一致' },
  { value: 'name_size', label: '同名同大小' }
]

const sizePresets: Array<{ label: string; bytes: number }> = [
  { label: '≥ 1 MiB（推荐）', bytes: 1024 * 1024 },
  { label: '≥ 100 KiB', bytes: 100 * 1024 },
  { label: '≥ 10 MiB', bytes: 10 * 1024 * 1024 },
  { label: '≥ 100 MiB', bytes: 100 * 1024 * 1024 },
  { label: '全部非空文件', bytes: 0 }
]

// 分组筛选与勾选集合
const groupFilter = ref<GroupFilterKey>('all')
const selectedKeys = ref<Record<string, boolean>>({})
const preferredKeepDriveId = ref('')

// 清理确认弹窗状态
const confirmSheetOpen = ref(false)
const confirmText = ref('')
const cleaningBusy = ref(false)
const lastCleanReport = ref<DedupeCleanResponse | null>(null)

let pollTimer: number | null = null
let emptyPollTimer: number | null = null

watch(
  () => props.drives,
  (list) => {
    const validIds = new Set(list.map((d) => d.id))
    const preserved = selectedDriveIds.value.filter((id) => validIds.has(id))
    if (!hasTouchedDrives.value) {
      selectedDriveIds.value = list.filter((d) => !d.is_temp_share && !d.is_union_pool).map((d) => d.id)
    } else {
      selectedDriveIds.value = preserved
    }
    if (preferredKeepDriveId.value && !validIds.has(preferredKeepDriveId.value)) {
      preferredKeepDriveId.value = ''
    }
  },
  { immediate: true }
)

watch(activeTab, (tab) => {
  if (tab === 'analytics' && !analyticsLoaded.value && !analyticsLoading.value) {
    void loadStorageAnalytics(false)
  } else if (tab === 'empty_dirs' && !emptyScanLoaded.value && !loadingEmptyLatest.value) {
    void fetchLatestEmptyDirScan()
  }
})

const isRunning = computed(() => scan.value?.status === 'running')

const scanProgressPercent = computed(() => {
  const s = scan.value
  if (!s) return 0
  if (s.status === 'completed') return 100
  if (s.total_drives <= 0) return 0
  return Math.min(96, Math.max(6, Math.round((s.scanned_drives / s.total_drives) * 100)))
})

const scanStatusLabel = computed(() => {
  switch (scan.value?.status) {
    case 'running':
      return '扫描中'
    case 'completed':
      return '已完成'
    case 'cancelled':
      return '已停止'
    case 'failed':
      return '扫描异常'
    default:
      return '未开始'
  }
})

function fileKey(driveId: string, relPath: string): string {
  return `${driveId}::${relPath}`
}

function isFileSelected(file: DedupeFileDTO): boolean {
  return Boolean(selectedKeys.value[fileKey(file.drive_id, file.path)])
}

function toggleFileSelect(file: DedupeFileDTO) {
  if (!file.can_delete) return
  const k = fileKey(file.drive_id, file.path)
  const next = { ...selectedKeys.value }
  if (next[k]) {
    delete next[k]
  } else {
    next[k] = true
  }
  selectedKeys.value = next
}

function toggleDriveSelection(driveId: string) {
  hasTouchedDrives.value = true
  if (selectedDriveIds.value.includes(driveId)) {
    selectedDriveIds.value = selectedDriveIds.value.filter((id) => id !== driveId)
  } else {
    selectedDriveIds.value = [...selectedDriveIds.value, driveId]
  }
}

function selectAllRegularDrives() {
  hasTouchedDrives.value = true
  selectedDriveIds.value = props.drives.filter((d) => !d.is_temp_share && !d.is_union_pool).map((d) => d.id)
}

function pruneSelectionAgainstScan(nextScan: DedupeScanDTO | null) {
  if (!nextScan || nextScan.groups.length === 0) {
    selectedKeys.value = {}
    return
  }
  const deletable = new Set<string>()
  for (const grp of nextScan.groups) {
    for (const f of grp.files) {
      if (f.can_delete) {
        deletable.add(fileKey(f.drive_id, f.path))
      }
    }
  }
  const next: Record<string, boolean> = {}
  for (const k of Object.keys(selectedKeys.value)) {
    if (selectedKeys.value[k] && deletable.has(k)) {
      next[k] = true
    }
  }
  selectedKeys.value = next
}

const allGroups = computed<DedupeGroupDTO[]>(() => scan.value?.groups ?? [])

const crossDriveGroupCount = computed(() =>
  allGroups.value.filter((g) => g.cross_drive).length
)

const visibleGroups = computed<DedupeGroupDTO[]>(() => {
  switch (groupFilter.value) {
    case 'exact':
      return allGroups.value.filter((g) => g.confidence === 'exact')
    case 'likely':
      return allGroups.value.filter((g) => g.confidence !== 'exact')
    case 'cross_drive':
      return allGroups.value.filter((g) => g.cross_drive)
    default:
      return allGroups.value
  }
})

function isGroupAllSelected(grp: DedupeGroupDTO): boolean {
  if (grp.files.length === 0) return false
  return grp.files.every((f) => isFileSelected(f))
}

const hasAllCopiesSelectedGroup = computed(() =>
  allGroups.value.some((grp) => isGroupAllSelected(grp))
)

const selectedFilesList = computed<DedupeFileDTO[]>(() => {
  const seen = new Set<string>()
  const out: DedupeFileDTO[] = []
  for (const grp of allGroups.value) {
    for (const f of grp.files) {
      const k = fileKey(f.drive_id, f.path)
      if (selectedKeys.value[k] && !seen.has(k)) {
        seen.add(k)
        out.push(f)
      }
    }
  }
  return out
})

const selectedCount = computed(() => selectedFilesList.value.length)
const selectedBytes = computed(() =>
  selectedFilesList.value.reduce((acc, f) => acc + Math.max(0, f.size), 0)
)

const selectedDriveBreakdown = computed(() => {
  const map = new Map<string, { driveId: string; driveName: string; count: number; bytes: number }>()
  for (const f of selectedFilesList.value) {
    const existing = map.get(f.drive_id)
    if (existing) {
      existing.count += 1
      existing.bytes += Math.max(0, f.size)
    } else {
      map.set(f.drive_id, {
        driveId: f.drive_id,
        driveName: f.drive_name,
        count: 1,
        bytes: Math.max(0, f.size)
      })
    }
  }
  return Array.from(map.values())
})

const confirmTextReady = computed(
  () => confirmText.value.trim().toUpperCase() === 'DELETE'
)

function pathDepthScore(p: string): number {
  const trimmed = p.replace(/^\/+|\/+$/g, '')
  if (!trimmed) return 0
  return trimmed.split('/').length
}

function chooseKeepFile(files: DedupeFileDTO[], preset: SmartKeepPreset, driveId = ''): DedupeFileDTO | null {
  if (files.length === 0) return null
  // 若组内存在不可删除副本（例如只读盘/临时分享），天然将其作为保留副本，避免误留全部可删副本或浪费空间。
  const immutable = files.find((f) => !f.can_delete)
  if (immutable) return immutable

  const candidates =
    driveId && files.some((f) => f.drive_id === driveId)
      ? files.filter((f) => f.drive_id === driveId)
      : [...files]

  candidates.sort((a, b) => {
    if (preset === 'keep_newest') {
      if (a.mod_time !== b.mod_time) return b.mod_time - a.mod_time
      return a.path.length - b.path.length
    }
    if (preset === 'keep_oldest') {
      const am = a.mod_time > 0 ? a.mod_time : Number.MAX_SAFE_INTEGER
      const bm = b.mod_time > 0 ? b.mod_time : Number.MAX_SAFE_INTEGER
      if (am !== bm) return am - bm
      return a.path.length - b.path.length
    }
    // keep_shortest_path
    const da = pathDepthScore(a.path)
    const db = pathDepthScore(b.path)
    if (da !== db) return da - db
    if (a.path.length !== b.path.length) return a.path.length - b.path.length
    return b.mod_time - a.mod_time
  })
  return candidates[0] ?? null
}

function applySmartSelect(preset: SmartKeepPreset, driveId = '') {
  const targetGroups = visibleGroups.value
  if (targetGroups.length === 0) {
    emit('notify', 'info', '当前筛选视图暂无可勾选的重复文件组')
    return
  }
  const next: Record<string, boolean> = { ...selectedKeys.value }
  let marked = 0
  for (const grp of targetGroups) {
    if (grp.files.length < 2) continue
    const keep = chooseKeepFile(grp.files, preset, driveId)
    const keepKey = keep ? fileKey(keep.drive_id, keep.path) : ''
    for (const f of grp.files) {
      const k = fileKey(f.drive_id, f.path)
      delete next[k]
      if (f.can_delete && k !== keepKey) {
        next[k] = true
        marked += 1
      }
    }
  }
  selectedKeys.value = next
  if (marked === 0) {
    emit('notify', 'info', '当前重复组中的冗余副本均为只读或受限状态，未勾选任何文件')
  }
}

function handlePreferredDriveChange(ev: Event) {
  const val = (ev.target as HTMLSelectElement).value
  preferredKeepDriveId.value = val
  if (val) {
    applySmartSelect('keep_newest', val)
  }
}

function clearSelection() {
  selectedKeys.value = {}
  preferredKeepDriveId.value = ''
}

function stopPolling() {
  if (pollTimer !== null) {
    window.clearTimeout(pollTimer)
    pollTimer = null
  }
}

function schedulePoll(scanId: string) {
  stopPolling()
  pollTimer = window.setTimeout(async () => {
    pollTimer = null
    try {
      const latest = await api.getDedupeScan(scanId)
      scan.value = latest
      pruneSelectionAgainstScan(latest)
      if (latest.status === 'running') {
        schedulePoll(scanId)
      }
    } catch {
      // 忽略单次轮询失败，交由用户手动重试或重启扫描
    }
  }, 700)
}

async function fetchLatestScan() {
  loadingLatest.value = true
  try {
    const res = await api.getLatestDedupeScan()
    scan.value = res
    pruneSelectionAgainstScan(res)
    if (res.status === 'running' && res.id) {
      schedulePoll(res.id)
    }
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '读取查重扫描状态失败')
  } finally {
    loadingLatest.value = false
  }
}

async function handleStartScan() {
  if (startingScan.value || isRunning.value) return
  if (props.drives.length === 0) {
    emit('notify', 'warn', '请先添加至少一个网盘后再执行跨盘查重')
    return
  }
  if (selectedDriveIds.value.length === 0) {
    emit('notify', 'warn', '请至少选择一个要扫描的网盘')
    return
  }
  startingScan.value = true
  lastCleanReport.value = null
  selectedKeys.value = {}
  try {
    const res = await api.startDedupeScan({
      drive_ids: selectedDriveIds.value,
      min_size_bytes: minSizeBytes.value,
      match_mode: matchMode.value,
      include_encrypted: includeEncrypted.value
    })
    scan.value = res
    if (res.status === 'running' && res.id) {
      schedulePoll(res.id)
    }
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '启动跨盘查重扫描失败')
  } finally {
    startingScan.value = false
  }
}

async function handleCancelScan() {
  if (!scan.value?.id || cancellingScan.value) return
  cancellingScan.value = true
  try {
    stopPolling()
    const res = await api.cancelDedupeScan(scan.value.id)
    scan.value = res
    emit('notify', 'info', '已停止当前查重扫描')
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '停止扫描失败')
  } finally {
    cancellingScan.value = false
  }
}

function openCleanConfirm() {
  if (selectedCount.value === 0 || hasAllCopiesSelectedGroup.value) return
  confirmText.value = ''
  confirmSheetOpen.value = true
}

function applyFallbackCleanedScan(cleanedItems: Array<{ drive_id: string; path: string }>) {
  if (!scan.value) return
  const removed = new Set(cleanedItems.map((it) => fileKey(it.drive_id, it.path)))
  const nextGroups: DedupeGroupDTO[] = []
  let exactCount = 0
  let likelyCount = 0
  let dupFiles = 0
  let reclaimable = 0
  for (const grp of scan.value.groups) {
    const remFiles = grp.files.filter((f) => !removed.has(fileKey(f.drive_id, f.path)))
    if (remFiles.length < 2) continue
    const groupReclaim = grp.size > 0 ? grp.size * (remFiles.length - 1) : 0
    const driveSet = new Set(remFiles.map((f) => f.drive_id))
    const nextGrp: DedupeGroupDTO = {
      ...grp,
      files: remFiles,
      cross_drive: driveSet.size >= 2,
      deletable_count: remFiles.filter((f) => f.can_delete).length,
      reclaimable_bytes: groupReclaim
    }
    nextGroups.push(nextGrp)
    if (nextGrp.confidence === 'exact') exactCount += 1
    else likelyCount += 1
    dupFiles += remFiles.length - 1
    reclaimable += groupReclaim
  }
  scan.value = {
    ...scan.value,
    groups: nextGroups,
    group_count: nextGroups.length,
    exact_group_count: exactCount,
    likely_group_count: likelyCount,
    duplicate_file_count: dupFiles,
    reclaimable_bytes: reclaimable
  }
}

async function handleCleanSubmit() {
  if (cleaningBusy.value || !props.allowDelete || !confirmTextReady.value) return
  const items = selectedFilesList.value.map((f) => ({
    drive_id: f.drive_id,
    path: f.path
  }))
  if (items.length === 0) return

  cleaningBusy.value = true
  try {
    const res = await api.cleanDuplicates({
      scan_id: scan.value?.id || '',
      items,
      confirm_count: items.length,
      confirm_text: confirmText.value.trim(),
      allow_delete_all_in_group: false
    })
    lastCleanReport.value = res
    if (res.scan) {
      scan.value = res.scan
    } else if (res.deleted.length > 0) {
      applyFallbackCleanedScan(res.deleted)
    }
    pruneSelectionAgainstScan(scan.value)
    confirmSheetOpen.value = false
    confirmText.value = ''

    if (res.failed_count > 0) {
      emit(
        'notify',
        'warn',
        `已清理 ${res.deleted_count} 个副本释放 ${formatByteSize(res.freed_bytes)}，另有 ${res.failed_count} 项清理失败`
      )
    } else {
      emit(
        'notify',
        'success',
        `已安全清理 ${res.deleted_count} 个冗余副本，释放 ${formatByteSize(res.freed_bytes)} 空间`
      )
    }
    emit('cleaned')
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '批量清理失败')
  } finally {
    cleaningBusy.value = false
  }
}

function handleJumpFile(f: DedupeFileDTO) {
  emit('jumpToFile', {
    drive_id: f.drive_id,
    path: f.path,
    name: f.name,
    is_dir: false,
    category: f.category,
    size: f.size,
    in_crypt_scope: f.in_crypt_scope,
    timestamp: f.mod_time,
    drive_name: f.drive_name,
    drive_title: f.drive_title,
    drive_letter: f.drive_letter,
    mounted: f.mounted
  })
}

function driveStatusText(st: DedupeDriveStatusDTO): string {
  switch (st.status) {
    case 'scanning':
      return '扫描中'
    case 'done':
      return `${st.scanned_files} 文件`
    case 'skipped':
      return st.reason || '已跳过'
    case 'error':
      return st.reason || '扫描失败'
    default:
      return '等待中'
  }
}

function shortSignature(sig: string): string {
  if (!sig) return ''
  if (sig.length <= 24) return sig
  return `${sig.slice(0, 18)}…${sig.slice(-6)}`
}

// ---------- 空间分布分析 & 冷文件 & 按需实盘空目录扫描治理 ----------
function pruneEmptyDirSelection(nextScan: EmptyDirScanDTO | null) {
  const valid = new Set(
    (nextScan?.items ?? []).filter((d) => d.can_delete).map((d) => d.vfs_path)
  )
  const next: Record<string, boolean> = {}
  for (const k of Object.keys(selectedEmptyMap.value)) {
    if (selectedEmptyMap.value[k] && valid.has(k)) {
      next[k] = true
    }
  }
  selectedEmptyMap.value = next
}

async function loadStorageAnalytics(forceNotifyError = true) {
  if (analyticsLoading.value) return
  analyticsLoading.value = true
  analyticsError.value = ''
  try {
    const res = (await p5Api.getStorageAnalytics(coldDays.value)) as ExtendedStorageAnalyticsResponse
    analytics.value = {
      ...res,
      by_account: res.by_account ?? [],
      by_category: res.by_category ?? [],
      top_dirs: res.top_dirs ?? [],
      top_files: res.top_files ?? [],
      cold_files: res.cold_files ?? [],
      empty_dirs: res.empty_dirs ?? [],
      cold_days: res.cold_days ?? coldDays.value,
      encrypted_isolated: res.encrypted_isolated !== false
    }
    analyticsLoaded.value = true
  } catch (err) {
    const msg = err instanceof Error ? err.message : '读取全盘空间分析失败'
    analyticsError.value = msg
    if (forceNotifyError) {
      emit('notify', 'error', msg)
    }
  } finally {
    analyticsLoading.value = false
  }
}

function handleColdDaysChange(days: 90 | 180 | 365) {
  if (coldDays.value === days && analyticsLoaded.value) return
  coldDays.value = days
  void loadStorageAnalytics(true)
}

const accountLabelMap = computed(() => {
  const m = new Map<string, string>()
  for (const d of props.drives) {
    m.set(d.id, d.name || d.driver_title || d.driver)
  }
  for (const acc of analytics.value?.by_account ?? []) {
    if (acc.label) {
      m.set(acc.account_id, acc.label)
    }
  }
  return m
})

function resolveAccountLabel(accountId: string): string {
  return accountLabelMap.value.get(accountId) || accountId || '云盘'
}

function stripMountPrefix(vfsPath: string): string {
  const clean = (vfsPath || '').replace(/\/+$/, '')
  if (!clean || clean === '/') return '/'
  const parts = clean.split('/').filter(Boolean)
  if (parts.length <= 1) return '/'
  return '/' + parts.slice(1).join('/')
}

function vfsLeafName(vfsPath: string): string {
  const clean = (vfsPath || '').replace(/\/+$/, '')
  const idx = clean.lastIndexOf('/')
  if (idx < 0 || idx === clean.length - 1) return clean || '/'
  return clean.slice(idx + 1)
}

function jumpToAnalyticsEntry(
  accountId: string,
  vfsPath: string,
  name: string,
  isDir: boolean,
  size = 0,
  mtime = 0
) {
  const drv = props.drives.find((d) => d.id === accountId)
  emit('jumpToFile', {
    drive_id: accountId,
    path: stripMountPrefix(vfsPath),
    name: name || vfsLeafName(vfsPath),
    is_dir: isDir,
    size,
    timestamp: mtime,
    drive_name: drv?.name || resolveAccountLabel(accountId),
    drive_title: drv?.driver_title || '',
    drive_letter: drv?.letter || '',
    mounted: Boolean(drv?.mounted)
  })
}

const categoryItems = computed<StorageCategoryItem[]>(() => analytics.value?.by_category ?? [])

function categoryLabel(cat: string): string {
  switch (cat) {
    case 'video':
      return '视频'
    case 'image':
      return '图片'
    case 'doc':
      return '文档'
    case 'archive':
      return '压缩包'
    case 'audio':
      return '音频'
    default:
      return '其他'
  }
}

function categoryBarClass(cat: string): string {
  switch (cat) {
    case 'video':
      return 'rp-gov-bar__fill--video'
    case 'image':
      return 'rp-gov-bar__fill--image'
    case 'doc':
      return 'rp-gov-bar__fill--doc'
    case 'archive':
      return 'rp-gov-bar__fill--archive'
    case 'audio':
      return 'rp-gov-bar__fill--audio'
    default:
      return 'rp-gov-bar__fill--other'
  }
}

function barPercentWidth(part: number, total: number): string {
  if (!total || total <= 0 || !part || part <= 0) return '0%'
  const pct = (part / total) * 100
  return `${Math.min(100, Math.max(2, pct)).toFixed(1)}%`
}

function sharePercentText(part: number, total: number): string {
  if (!total || total <= 0 || !part || part <= 0) return '0.0%'
  return `${((part / total) * 100).toFixed(1)}%`
}

const topDirItems = computed(() => analytics.value?.top_dirs ?? [])
const maxTopDirBytes = computed(() =>
  topDirItems.value.reduce((mx, d) => Math.max(mx, d.total_bytes), 0)
)

const topFileItems = computed(() => analytics.value?.top_files ?? [])
const filteredTopFiles = computed(() => {
  const q = topFileFilter.value.trim().toLowerCase()
  if (!q) return topFileItems.value
  return topFileItems.value.filter(
    (f) =>
      f.name.toLowerCase().includes(q) ||
      f.vfs_path.toLowerCase().includes(q) ||
      resolveAccountLabel(f.account_id).toLowerCase().includes(q)
  )
})
const topFilesTotalBytes = computed(() =>
  topFileItems.value.reduce((acc, f) => acc + Math.max(0, f.size), 0)
)

const coldFileItems = computed(() => analytics.value?.cold_files ?? [])
const filteredColdFiles = computed(() => {
  const q = coldFileFilter.value.trim().toLowerCase()
  if (!q) return coldFileItems.value
  return coldFileItems.value.filter(
    (f) =>
      f.name.toLowerCase().includes(q) ||
      f.vfs_path.toLowerCase().includes(q) ||
      resolveAccountLabel(f.account_id).toLowerCase().includes(q)
  )
})
const coldFilesTotalBytes = computed(() =>
  coldFileItems.value.reduce((acc, f) => acc + Math.max(0, f.size), 0)
)

function formatColdAge(mtime: number): string {
  if (!mtime || mtime <= 0) return '--'
  const diffDays = Math.max(1, Math.floor((Date.now() / 1000 - mtime) / 86400))
  return `${diffDays} 天未改`
}

const emptyScanRunning = computed(() => emptyScan.value?.status === 'running')

const emptyScanProgressPercent = computed(() => {
  const s = emptyScan.value
  if (!s) return 0
  if (s.status === 'completed') return 100
  if (s.total_drives <= 0) return 0
  return Math.min(96, Math.max(6, Math.round((s.scanned_drives / s.total_drives) * 100)))
})

const emptyScanStatusLabel = computed(() => {
  switch (emptyScan.value?.status) {
    case 'running':
      return '实盘扫描中'
    case 'completed':
      return '已完成'
    case 'cancelled':
      return '已停止'
    case 'failed':
      return '扫描异常'
    default:
      return '未开始'
  }
})

function emptyDriveStatusText(st: EmptyDirDriveStatusDTO): string {
  switch (st.status) {
    case 'scanning':
      return `扫描中（${st.scanned_dirs} 目录）`
    case 'done':
      return `${st.scanned_dirs} 目录 · ${st.empty_count} 空目录`
    case 'skipped':
      return st.reason || '已跳过'
    case 'error':
      return st.reason || '扫描失败'
    default:
      return '等待中'
  }
}

function stopEmptyPolling() {
  if (emptyPollTimer !== null) {
    window.clearTimeout(emptyPollTimer)
    emptyPollTimer = null
  }
}

function scheduleEmptyPoll(scanId: string) {
  stopEmptyPolling()
  emptyPollTimer = window.setTimeout(async () => {
    emptyPollTimer = null
    try {
      const latest = await p5Api.getEmptyDirScan(scanId)
      emptyScan.value = latest
      pruneEmptyDirSelection(latest)
      if (latest.status === 'running') {
        scheduleEmptyPoll(scanId)
      }
    } catch {
      // 忽略单次轮询失败，交由用户手动重试或重新扫描
    }
  }, 900)
}

async function fetchLatestEmptyDirScan() {
  loadingEmptyLatest.value = true
  try {
    const res = await p5Api.getLatestEmptyDirScan()
    emptyScan.value = res
    emptyScanLoaded.value = true
    pruneEmptyDirSelection(res)
    if (res.status === 'running' && res.id) {
      scheduleEmptyPoll(res.id)
    }
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '读取空目录扫描状态失败')
  } finally {
    loadingEmptyLatest.value = false
  }
}

async function handleStartEmptyDirScan() {
  if (startingEmptyScan.value || emptyScanRunning.value) return
  if (props.drives.length === 0) {
    emit('notify', 'warn', '请先添加至少一个网盘后再执行空目录扫描')
    return
  }
  if (selectedDriveIds.value.length === 0) {
    emit('notify', 'warn', '请至少选择一个要扫描的网盘')
    return
  }
  startingEmptyScan.value = true
  lastEmptyCleanReport.value = null
  selectedEmptyMap.value = {}
  try {
    const res = await p5Api.startEmptyDirScan({
      drive_ids: selectedDriveIds.value
    })
    emptyScan.value = res
    emptyScanLoaded.value = true
    if (res.status === 'running' && res.id) {
      scheduleEmptyPoll(res.id)
    }
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '启动实盘空目录扫描失败')
  } finally {
    startingEmptyScan.value = false
  }
}

async function handleCancelEmptyDirScan() {
  if (!emptyScan.value?.id || cancellingEmptyScan.value) return
  cancellingEmptyScan.value = true
  try {
    stopEmptyPolling()
    const res = await p5Api.cancelEmptyDirScan(emptyScan.value.id)
    emptyScan.value = res
    emit('notify', 'info', '已停止当前空目录扫描')
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '停止空目录扫描失败')
  } finally {
    cancellingEmptyScan.value = false
  }
}

const emptyDirItems = computed<EmptyDirItemDTO[]>(() => emptyScan.value?.items ?? [])
const deletableEmptyDirItems = computed<EmptyDirItemDTO[]>(() =>
  emptyDirItems.value.filter((d) => d.can_delete)
)
const selectedEmptyPaths = computed(() =>
  deletableEmptyDirItems.value
    .map((d) => d.vfs_path)
    .filter((p) => Boolean(selectedEmptyMap.value[p]))
)
const selectedEmptyCount = computed(() => selectedEmptyPaths.value.length)
const allEmptySelected = computed(
  () =>
    deletableEmptyDirItems.value.length > 0 &&
    selectedEmptyCount.value === deletableEmptyDirItems.value.length
)

function isEmptyDirSelected(vfsPath: string): boolean {
  return Boolean(selectedEmptyMap.value[vfsPath])
}

function toggleEmptyDirSelect(dir: EmptyDirItemDTO) {
  if (!dir.can_delete) return
  const next = { ...selectedEmptyMap.value }
  if (next[dir.vfs_path]) {
    delete next[dir.vfs_path]
  } else {
    next[dir.vfs_path] = true
  }
  selectedEmptyMap.value = next
}

function toggleSelectAllEmptyDirs() {
  if (allEmptySelected.value) {
    selectedEmptyMap.value = {}
    return
  }
  const next: Record<string, boolean> = {}
  for (const d of deletableEmptyDirItems.value) {
    next[d.vfs_path] = true
  }
  selectedEmptyMap.value = next
}

function selectLeafEmptyDirsOnly() {
  const next: Record<string, boolean> = {}
  for (const d of deletableEmptyDirItems.value) {
    if (d.kind === 'leaf_empty') {
      next[d.vfs_path] = true
    }
  }
  selectedEmptyMap.value = next
  if (Object.keys(next).length === 0) {
    emit('notify', 'info', '当前结果中暂无可清理的底层纯空目录')
  }
}

function openEmptyCleanConfirm() {
  if (!props.allowDelete || selectedEmptyCount.value === 0 || emptyScanRunning.value) return
  emptyConfirmSheetOpen.value = true
}

async function handleEmptyCleanSubmit() {
  if (cleaningEmptyBusy.value || !props.allowDelete || selectedEmptyCount.value === 0) return
  cleaningEmptyBusy.value = true
  try {
    const res = await p5Api.cleanEmptyDirs(selectedEmptyPaths.value)
    lastEmptyCleanReport.value = {
      ok: Boolean(res.ok),
      batch_id: res.batch_id,
      deleted: res.deleted ?? 0,
      skipped: res.skipped ?? 0,
      errors: res.errors ?? []
    }
    emptyConfirmSheetOpen.value = false
    selectedEmptyMap.value = {}

    const errCount = lastEmptyCleanReport.value.errors?.length ?? 0
    const skippedCount = lastEmptyCleanReport.value.skipped ?? 0
    if (errCount > 0) {
      emit(
        'notify',
        'warn',
        `空目录清理完成：已删 ${lastEmptyCleanReport.value.deleted} 个，跳过 ${skippedCount} 个，${errCount} 项失败`
      )
    } else if (skippedCount > 0) {
      emit(
        'notify',
        'success',
        `已清理 ${lastEmptyCleanReport.value.deleted} 个空目录（另安全跳过 ${skippedCount} 个非空或已变更目录）`
      )
    } else {
      emit('notify', 'success', `已安全清理 ${lastEmptyCleanReport.value.deleted} 个空目录`)
    }
    await fetchLatestEmptyDirScan()
    if (analyticsLoaded.value) {
      await loadStorageAnalytics(false)
    }
    emit('cleaned')
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '空目录清理失败')
  } finally {
    cleaningEmptyBusy.value = false
  }
}

onMounted(() => {
  void fetchLatestScan()
  void fetchLatestEmptyDirScan()
})

onUnmounted(() => {
  stopPolling()
  stopEmptyPolling()
})
</script>

<template>
  <div class="rp-view rp-dedupe">
    <header class="rp-view__header rp-dedupe__header">
      <div>
        <h1 class="rp-view__title">空间治理中心</h1>
        <p class="rp-view__subtitle">
          跨盘重复文件查重、全盘空间分布洞察、长期冷数据雷达与门控安全空目录清理
        </p>
      </div>
      <div class="rp-dedupe__header-actions">
        <template v-if="activeTab === 'dedupe'">
          <button
            v-if="!isRunning"
            type="button"
            class="rp-btn rp-btn--primary"
            :disabled="startingScan || drives.length === 0"
            @click="handleStartScan"
          >
            <Play :size="15" :stroke-width="1.8" />
            <span>{{ startingScan ? '正在启动…' : scan?.status === 'completed' ? '重新扫描' : '开始查重扫描' }}</span>
          </button>
          <button
            v-else
            type="button"
            class="rp-btn rp-btn--danger"
            :disabled="cancellingScan"
            @click="handleCancelScan"
          >
            <X :size="15" :stroke-width="1.8" />
            <span>{{ cancellingScan ? '正在停止…' : '停止扫描' }}</span>
          </button>
        </template>
        <template v-else-if="activeTab === 'empty_dirs'">
          <button
            v-if="!emptyScanRunning"
            type="button"
            class="rp-btn rp-btn--primary"
            :disabled="startingEmptyScan || drives.length === 0"
            @click="handleStartEmptyDirScan"
          >
            <Play :size="15" :stroke-width="1.8" />
            <span>{{ startingEmptyScan ? '正在启动…' : emptyScan?.status === 'completed' ? '重新扫描' : '开始扫描空目录' }}</span>
          </button>
          <button
            v-else
            type="button"
            class="rp-btn rp-btn--danger"
            :disabled="cancellingEmptyScan"
            @click="handleCancelEmptyDirScan"
          >
            <X :size="15" :stroke-width="1.8" />
            <span>{{ cancellingEmptyScan ? '正在停止…' : '停止扫描' }}</span>
          </button>
        </template>
        <button
          v-else
          type="button"
          class="rp-btn rp-btn--secondary"
          :disabled="analyticsLoading"
          @click="loadStorageAnalytics(true)"
        >
          <RefreshCw
            :size="15"
            :stroke-width="1.8"
            :class="{ 'rp-dedupe__spin': analyticsLoading }"
          />
          <span>{{ analyticsLoading ? '正在分析…' : '刷新空间分析' }}</span>
        </button>
      </div>
    </header>

    <div class="rp-gov__tabs">
      <RpSegmented
        :model-value="activeTab"
        :options="governanceTabOptions"
        aria-label="空间治理功能切换"
        @update:model-value="(v) => (activeTab = v as GovernanceTab)"
      />
    </div>

    <!-- 删除保护全局开关提醒 -->
    <section
      v-if="!allowDelete && (activeTab === 'dedupe' || activeTab === 'empty_dirs')"
      class="rp-dedupe__gate-banner"
      role="status"
      aria-label="云端防误删保护提示"
    >
      <div class="rp-dedupe__gate-body">
        <ShieldAlert :size="18" :stroke-width="1.7" class="rp-dedupe__gate-icon" />
        <div>
          <p class="rp-dedupe__gate-title">云端删除保护开关当前已关闭（仅可查重、分析与预选）</p>
          <p class="rp-dedupe__gate-desc">
            您仍可自由扫描重复文件或预选待清理空目录；正式执行删除前请先前往「设置 → 安全与保险箱」开启云端删除保护开关。
          </p>
        </div>
      </div>
      <button
        type="button"
        class="rp-btn rp-btn--secondary rp-btn--sm"
        @click="emit('openSecuritySettings')"
      >
        <SlidersHorizontal :size="14" :stroke-width="1.7" />
        <span>前往安全设置开启</span>
      </button>
    </section>

    <!-- ==================== 分段 1：重复文件查重（默认激活） ==================== -->
    <template v-if="activeTab === 'dedupe'">
      <!-- 上次清理战报 -->
      <section
        v-if="lastCleanReport"
        class="rp-dedupe__clean-banner"
        aria-label="最近一次清理结果"
      >
        <div class="rp-dedupe__gate-body">
          <ShieldCheck :size="18" :stroke-width="1.7" class="rp-dedupe__ok-icon" />
          <div>
            <p class="rp-dedupe__gate-title">
              清理完成：已移除 {{ lastCleanReport.deleted_count }} 个冗余副本，释放
              <span class="rp-tabular">{{ formatByteSize(lastCleanReport.freed_bytes) }}</span>
              <template v-if="lastCleanReport.failed_count > 0">
                （{{ lastCleanReport.failed_count }} 项失败）
              </template>
            </p>
            <p class="rp-dedupe__gate-desc">
              批次号 <span class="rp-mono">{{ lastCleanReport.batch_id }}</span> 已写入系统操作审计日志。
            </p>
          </div>
        </div>
        <button
          type="button"
          class="rp-dedupe__dismiss-btn"
          aria-label="关闭清理结果提示"
          @click="lastCleanReport = null"
        >
          <X :size="15" :stroke-width="1.7" />
        </button>
      </section>

      <!-- 扫描范围与匹配规则配置卡 -->
      <section class="rp-dedupe__card" aria-labelledby="dedupe-config-heading">
        <div class="rp-dedupe__card-head">
          <h2 id="dedupe-config-heading" class="rp-dedupe__section-title">扫描范围与匹配策略</h2>
          <button
            type="button"
            class="rp-dedupe__text-btn"
            :disabled="isRunning || drives.length === 0"
            @click="selectAllRegularDrives"
          >
            全选常规网盘
          </button>
        </div>

        <div class="rp-dedupe__drive-pills" role="group" aria-label="选择参与查重的网盘">
          <button
            v-for="drv in drives"
            :key="drv.id"
            type="button"
            class="rp-dedupe__drive-pill"
            :class="{ 'rp-dedupe__drive-pill--active': selectedDriveIds.includes(drv.id) }"
            :aria-pressed="selectedDriveIds.includes(drv.id)"
            :disabled="isRunning"
            @click="toggleDriveSelection(drv.id)"
          >
            <HardDrive :size="13" :stroke-width="1.7" />
            <span>{{ drv.name || drv.driver_title }}</span>
            <span v-if="drv.letter && drv.mounted" class="rp-dedupe__pill-tag rp-tabular">
              {{ drv.letter }}
            </span>
            <span v-else-if="drv.is_temp_share" class="rp-dedupe__pill-tag">只读分享</span>
          </button>
          <span v-if="drives.length === 0" class="rp-dedupe__hint">尚未添加任何网盘</span>
        </div>

        <div class="rp-dedupe__config-grid">
          <div class="rp-dedupe__field">
            <span class="rp-dedupe__field-label">判重方式</span>
            <RpSegmented
              :model-value="matchMode"
              :options="matchModeOptions"
              aria-label="查重匹配策略"
              :disabled="isRunning"
              @update:model-value="(v) => (matchMode = v as DedupeMatchMode)"
            />
          </div>

          <div class="rp-dedupe__field">
            <span class="rp-dedupe__field-label">最小文件体积门槛</span>
            <div class="rp-dedupe__size-pills" role="group" aria-label="最小文件体积筛选">
              <button
                v-for="preset in sizePresets"
                :key="preset.bytes"
                type="button"
                class="rp-dedupe__size-pill"
                :class="{ 'rp-dedupe__size-pill--active': minSizeBytes === preset.bytes }"
                :aria-pressed="minSizeBytes === preset.bytes"
                :disabled="isRunning"
                @click="minSizeBytes = preset.bytes"
              >
                {{ preset.label }}
              </button>
            </div>
          </div>

          <div class="rp-dedupe__field rp-dedupe__field--switch">
            <div>
              <span class="rp-dedupe__field-label">扫描已解锁的加密保险箱目录</span>
              <p class="rp-dedupe__field-help">默认关闭，仅当保险箱已解锁且主动勾选时纳入学录</p>
            </div>
            <RpSwitch
              v-model="includeEncrypted"
              :disabled="isRunning"
              label="扫描已解锁的加密保险箱目录"
            />
          </div>
        </div>
      </section>

      <!-- 实时扫描进度卡 -->
      <section
        v-if="scan && (isRunning || scan.status === 'cancelled' || scan.status === 'failed')"
        class="rp-dedupe__card rp-dedupe__progress-card"
        aria-labelledby="dedupe-progress-heading"
      >
        <div class="rp-dedupe__card-head">
          <h2 id="dedupe-progress-heading" class="rp-dedupe__section-title">
            <RefreshCw
              v-if="isRunning"
              :size="15"
              :stroke-width="1.8"
              class="rp-dedupe__spin"
            />
            <span>扫描状态：{{ scanStatusLabel }}</span>
          </h2>
          <span class="rp-dedupe__hint rp-tabular">
            已完成 {{ scan.scanned_drives }} / {{ scan.total_drives }} 个网盘 ·
            {{ scan.scanned_dirs }} 目录 · {{ scan.scanned_files }} 文件（{{ formatByteSize(scan.scanned_bytes) }}）
          </span>
        </div>

        <div class="rp-dedupe__progress-track" aria-hidden="true">
          <div class="rp-dedupe__progress-fill" :style="{ width: `${scanProgressPercent}%` }" />
        </div>

        <p v-if="scan.current_drive" class="rp-dedupe__current-path">
          正在枚举：{{ scan.current_drive }} · <span class="rp-mono">{{ scan.current_path || '/' }}</span>
        </p>

        <div v-if="scan.drive_statuses.length > 0" class="rp-dedupe__drive-status-list">
          <div
            v-for="ds in scan.drive_statuses"
            :key="ds.drive_id"
            class="rp-dedupe__drive-status-chip"
          >
            <span class="rp-dedupe__drive-status-name">{{ ds.drive_name }}</span>
            <span class="rp-dedupe__drive-status-meta rp-tabular">{{ driveStatusText(ds) }}</span>
          </div>
        </div>
      </section>

      <!-- 汇总 KPI 指标卡 -->
      <section class="rp-dedupe__kpi-grid" aria-label="重复文件空间统计">
        <article class="rp-dedupe__kpi">
          <span class="rp-dedupe__kpi-label">预计可释放空间</span>
          <strong class="rp-dedupe__kpi-value rp-tabular">
            {{ formatByteSize(scan?.reclaimable_bytes ?? 0) }}
          </strong>
          <span class="rp-dedupe__kpi-sub">每组至少保留 1 个副本</span>
        </article>
        <article class="rp-dedupe__kpi">
          <span class="rp-dedupe__kpi-label">重复文件组</span>
          <strong class="rp-dedupe__kpi-value rp-tabular">{{ scan?.group_count ?? 0 }}</strong>
          <span class="rp-dedupe__kpi-sub rp-tabular">
            摘要一致 {{ scan?.exact_group_count ?? 0 }} · 同名同大小 {{ scan?.likely_group_count ?? 0 }}
          </span>
        </article>
        <article class="rp-dedupe__kpi">
          <span class="rp-dedupe__kpi-label">冗余副本数</span>
          <strong class="rp-dedupe__kpi-value rp-tabular">{{ scan?.duplicate_file_count ?? 0 }}</strong>
          <span class="rp-dedupe__kpi-sub rp-tabular">
            总计扫描 {{ scan?.scanned_files ?? 0 }} 文件
          </span>
        </article>
        <article class="rp-dedupe__kpi">
          <span class="rp-dedupe__kpi-label">已勾选待清理</span>
          <strong class="rp-dedupe__kpi-value rp-dedupe__kpi-value--danger rp-tabular">
            {{ formatByteSize(selectedBytes) }}
          </strong>
          <span class="rp-dedupe__kpi-sub rp-tabular">已选中 {{ selectedCount }} 个副本</span>
        </article>
      </section>

      <!-- 重复文件分组与智能选留工具条 -->
      <section class="rp-dedupe__card rp-dedupe__results" aria-labelledby="dedupe-results-heading">
        <div class="rp-dedupe__toolbar">
          <div class="rp-dedupe__toolbar-left">
            <h2 id="dedupe-results-heading" class="rp-dedupe__section-title">重复文件清理清单</h2>
            <div class="rp-dedupe__filter-pills" role="group" aria-label="按匹配可信度筛选重复组">
              <button
                type="button"
                class="rp-dedupe__filter-pill"
                :class="{ 'rp-dedupe__filter-pill--active': groupFilter === 'all' }"
                :aria-pressed="groupFilter === 'all'"
                @click="groupFilter = 'all'"
              >
                全部 ({{ allGroups.length }})
              </button>
              <button
                type="button"
                class="rp-dedupe__filter-pill"
                :class="{ 'rp-dedupe__filter-pill--active': groupFilter === 'exact' }"
                :aria-pressed="groupFilter === 'exact'"
                @click="groupFilter = 'exact'"
              >
                摘要完全一致 ({{ scan?.exact_group_count ?? 0 }})
              </button>
              <button
                type="button"
                class="rp-dedupe__filter-pill"
                :class="{ 'rp-dedupe__filter-pill--active': groupFilter === 'likely' }"
                :aria-pressed="groupFilter === 'likely'"
                @click="groupFilter = 'likely'"
              >
                同名同大小 ({{ scan?.likely_group_count ?? 0 }})
              </button>
              <button
                type="button"
                class="rp-dedupe__filter-pill"
                :class="{ 'rp-dedupe__filter-pill--active': groupFilter === 'cross_drive' }"
                :aria-pressed="groupFilter === 'cross_drive'"
                @click="groupFilter = 'cross_drive'"
              >
                跨网盘重复 ({{ crossDriveGroupCount }})
              </button>
            </div>
          </div>

          <div class="rp-dedupe__toolbar-right">
            <div class="rp-dedupe__preset-group" role="group" aria-label="智能保留规则">
              <button
                type="button"
                class="rp-btn rp-btn--secondary rp-btn--sm"
                :disabled="visibleGroups.length === 0 || isRunning"
                @click="applySmartSelect('keep_newest')"
              >
                保留最新
              </button>
              <button
                type="button"
                class="rp-btn rp-btn--secondary rp-btn--sm"
                :disabled="visibleGroups.length === 0 || isRunning"
                @click="applySmartSelect('keep_oldest')"
              >
                保留最早
              </button>
              <button
                type="button"
                class="rp-btn rp-btn--secondary rp-btn--sm"
                :disabled="visibleGroups.length === 0 || isRunning"
                @click="applySmartSelect('keep_shortest_path')"
              >
                保留最浅路径
              </button>
              <select
                v-if="drives.length >= 2"
                class="rp-dedupe__drive-select"
                aria-label="优先保留指定网盘副本"
                :value="preferredKeepDriveId"
                :disabled="visibleGroups.length === 0 || isRunning"
                @change="handlePreferredDriveChange"
              >
                <option value="">优先保留某网盘…</option>
                <option v-for="d in drives" :key="d.id" :value="d.id">
                  优先保留「{{ d.name || d.driver_title }}」
                </option>
              </select>
              <button
                v-if="selectedCount > 0"
                type="button"
                class="rp-btn rp-btn--ghost rp-btn--sm"
                @click="clearSelection"
              >
                清空勾选
              </button>
            </div>

            <button
              type="button"
              class="rp-btn rp-btn--danger rp-dedupe__clean-btn"
              :disabled="selectedCount === 0 || hasAllCopiesSelectedGroup || isRunning"
              @click="openCleanConfirm"
            >
              <Trash2 :size="15" :stroke-width="1.7" />
              <span class="rp-tabular">
                清理已选副本 ({{ selectedCount }} 项 · {{ formatByteSize(selectedBytes) }})
              </span>
            </button>
          </div>
        </div>

        <p v-if="scan?.truncated" class="rp-dedupe__truncate-note" role="note">
          已达到单次扫描上限（目录深度或文件数保护），仅展示已收集范围内的重复组。
        </p>

        <!-- 空态提示 -->
        <div v-if="loadingLatest && !scan" class="rp-dedupe__empty">
          <RefreshCw :size="24" :stroke-width="1.6" class="rp-dedupe__spin" />
          <p>正在加载最近一次查重结果…</p>
        </div>
        <div v-else-if="allGroups.length === 0" class="rp-dedupe__empty">
          <Copy :size="28" :stroke-width="1.5" />
          <p v-if="!scan || scan.status === 'idle'">
            点击上方「开始查重扫描」检查所有选定网盘的云端摘要与同名同大小文件
          </p>
          <p v-else-if="isRunning">正在逐目录扫描各网盘元数据，完成后将自动汇总重复组…</p>
          <p v-else>未发现符合当前体积与匹配规则的重复文件</p>
        </div>
        <div v-else-if="visibleGroups.length === 0" class="rp-dedupe__empty">
          <Copy :size="26" :stroke-width="1.5" />
          <p>当前筛选分类下暂无重复文件组，请切换「全部」查看</p>
        </div>

        <!-- 重复文件组列表 -->
        <div v-else class="rp-dedupe__groups">
          <article
            v-for="grp in visibleGroups"
            :key="grp.id"
            class="rp-dedupe__group"
          >
            <header class="rp-dedupe__group-head">
              <div class="rp-dedupe__group-title-wrap">
                <FileIcon :size="16" :stroke-width="1.6" class="rp-dedupe__file-icon" />
                <h3 class="rp-dedupe__group-name">{{ grp.name }}</h3>
                <span
                  class="rp-dedupe__badge"
                  :class="grp.confidence === 'exact' ? 'rp-dedupe__badge--exact' : 'rp-dedupe__badge--likely'"
                >
                  {{ grp.confidence === 'exact' ? '摘要完全一致' : '同名同大小' }}
                </span>
                <span v-if="grp.cross_drive" class="rp-dedupe__badge rp-dedupe__badge--cross">
                  跨网盘
                </span>
              </div>

              <div class="rp-dedupe__group-meta rp-tabular">
                <span>单文件 {{ formatByteSize(grp.size) }}</span>
                <span>{{ grp.files.length }} 份副本</span>
                <span class="rp-dedupe__reclaim">可释放 {{ formatByteSize(grp.reclaimable_bytes) }}</span>
                <span v-if="grp.signature" class="rp-dedupe__sig rp-mono">{{ shortSignature(grp.signature) }}</span>
              </div>
            </header>

            <p
              v-if="isGroupAllSelected(grp)"
              class="rp-dedupe__group-warn"
              role="alert"
            >
              警告：当前已勾选该文件组的全部 {{ grp.files.length }} 个副本，请至少取消勾选 1 个副本以保留数据。
            </p>

            <ul class="rp-dedupe__file-list">
              <li
                v-for="file in grp.files"
                :key="fileKey(file.drive_id, file.path)"
                class="rp-dedupe__file-row"
                :class="{ 'rp-dedupe__file-row--selected': isFileSelected(file) }"
              >
                <label class="rp-dedupe__check-label">
                  <input
                    type="checkbox"
                    class="rp-dedupe__checkbox"
                    :checked="isFileSelected(file)"
                    :disabled="!file.can_delete || isRunning"
                    :aria-label="`选择清理 ${file.drive_name} 中的 ${file.path}`"
                    @change="toggleFileSelect(file)"
                  />
                  <span
                    class="rp-dedupe__state-pill"
                    :class="
                      !file.can_delete
                        ? 'rp-dedupe__state-pill--ro'
                        : isFileSelected(file)
                          ? 'rp-dedupe__state-pill--del'
                          : 'rp-dedupe__state-pill--keep'
                    "
                  >
                    {{ !file.can_delete ? '只读保留' : isFileSelected(file) ? '待清理' : '保留' }}
                  </span>
                </label>

                <span class="rp-dedupe__drive-tag">
                  {{ file.drive_name }}
                  <template v-if="file.drive_letter && file.mounted"> {{ file.drive_letter }}</template>
                </span>

                <div class="rp-dedupe__file-path-col">
                  <span class="rp-dedupe__file-path rp-mono" :title="file.path">{{ file.path }}</span>
                  <span v-if="!file.can_delete && file.delete_disabled_reason" class="rp-dedupe__ro-reason">
                    {{ file.delete_disabled_reason }}
                  </span>
                </div>

                <span class="rp-dedupe__file-time rp-tabular">
                  {{ formatTimestampSec(file.mod_time) }}
                </span>

                <button
                  type="button"
                  class="rp-dedupe__jump-btn"
                  :aria-label="`定位目录：${file.drive_name} ${file.path}`"
                  @click="handleJumpFile(file)"
                >
                  <FolderOpen :size="13" :stroke-width="1.7" />
                  <span>定位目录</span>
                </button>
              </li>
            </ul>
          </article>
        </div>
      </section>
    </template>

    <!-- ==================== 分段 2：空间分布与冷数据雷达 ==================== -->
    <template v-else-if="activeTab === 'analytics'">
      <section class="rp-gov__isolation-banner" role="note" aria-label="私密保险箱隔离保护说明">
        <Lock :size="17" :stroke-width="1.7" class="rp-gov__isolation-icon" />
        <div class="rp-dedupe__gate-body">
          <div>
            <p class="rp-dedupe__gate-title">
              私密保险箱隔离保护已生效（D-020 ·
              {{ analytics?.encrypted_isolated !== false ? '0 条加密数据混入' : '隔离中' }}）
            </p>
            <p class="rp-dedupe__gate-desc">
              整盘加密网盘与局部私密保险箱子目录已从明文索引与空间统计中彻底隔离，仅针对明文路径生成空间分布与冷数据清单。
            </p>
          </div>
        </div>
      </section>

      <div v-if="analyticsLoading && !analytics" class="rp-dedupe__card rp-dedupe__empty">
        <RefreshCw :size="24" :stroke-width="1.6" class="rp-dedupe__spin" />
        <p>正在聚合全盘索引空间统计与冷文件清单…</p>
      </div>

      <div v-else-if="analyticsError && !analytics" class="rp-dedupe__card rp-dedupe__empty" role="alert">
        <ShieldAlert :size="26" :stroke-width="1.6" />
        <p>{{ analyticsError }}</p>
        <button type="button" class="rp-btn rp-btn--secondary rp-btn--sm" @click="loadStorageAnalytics(true)">
          重试加载
        </button>
      </div>

      <template v-else-if="analytics">
        <section class="rp-dedupe__kpi-grid" aria-label="全盘空间分析总览">
          <article class="rp-dedupe__kpi">
            <span class="rp-dedupe__kpi-label">已索引明文总占用</span>
            <strong class="rp-dedupe__kpi-value rp-tabular">
              {{ formatByteSize(analytics.total_indexed_bytes) }}
            </strong>
            <span class="rp-dedupe__kpi-sub rp-tabular">
              覆盖 {{ analytics.by_account.length }} 个明文网盘
            </span>
          </article>
          <article class="rp-dedupe__kpi">
            <span class="rp-dedupe__kpi-label">热门占用目录</span>
            <strong class="rp-dedupe__kpi-value rp-tabular">{{ topDirItems.length }}</strong>
            <span class="rp-dedupe__kpi-sub">按递归体积排行（Top 30）</span>
          </article>
          <article class="rp-dedupe__kpi">
            <span class="rp-dedupe__kpi-label">大文件榜单</span>
            <strong class="rp-dedupe__kpi-value rp-tabular">{{ topFileItems.length }}</strong>
            <span class="rp-dedupe__kpi-sub rp-tabular">
              合计 {{ formatByteSize(topFilesTotalBytes) }}
            </span>
          </article>
          <article class="rp-dedupe__kpi">
            <span class="rp-dedupe__kpi-label">冷数据（>{{ analytics.cold_days ?? coldDays }} 天）</span>
            <strong class="rp-dedupe__kpi-value rp-tabular">{{ coldFileItems.length }}</strong>
            <span class="rp-dedupe__kpi-sub rp-tabular">
              可归档/清理 {{ formatByteSize(coldFilesTotalBytes) }}
            </span>
          </article>
        </section>

        <!-- 纯 Tokens 条形图表：网盘分布 & 文件分类 -->
        <div class="rp-gov__charts-grid">
          <section class="rp-dedupe__card" aria-labelledby="gov-account-dist-heading">
            <div class="rp-dedupe__card-head">
              <h2 id="gov-account-dist-heading" class="rp-dedupe__section-title">
                <Database :size="16" :stroke-width="1.7" />
                <span>各网盘占用分布</span>
              </h2>
              <span class="rp-dedupe__hint rp-tabular">{{ analytics.by_account.length }} 个盘</span>
            </div>

            <div v-if="analytics.by_account.length === 0" class="rp-gov__empty-mini">
              暂无已索引的明文网盘数据（浏览网盘目录或触发搜索重建索引后自动汇总）
            </div>
            <ul v-else class="rp-gov-bars">
              <li v-for="acc in analytics.by_account" :key="acc.account_id" class="rp-gov-bar-item">
                <div class="rp-gov-bar-item__head">
                  <span class="rp-gov-bar-item__name">{{ acc.label || resolveAccountLabel(acc.account_id) }}</span>
                  <span class="rp-gov-bar-item__meta rp-tabular">
                    {{ acc.file_count }} 文件 · {{ formatByteSize(acc.total_bytes) }}
                    ({{ sharePercentText(acc.total_bytes, analytics.total_indexed_bytes) }})
                  </span>
                </div>
                <div class="rp-gov-bar__track" aria-hidden="true">
                  <div
                    class="rp-gov-bar__fill rp-gov-bar__fill--account"
                    :style="{ width: barPercentWidth(acc.total_bytes, analytics.total_indexed_bytes) }"
                  />
                </div>
              </li>
            </ul>
          </section>

          <section class="rp-dedupe__card" aria-labelledby="gov-category-dist-heading">
            <div class="rp-dedupe__card-head">
              <h2 id="gov-category-dist-heading" class="rp-dedupe__section-title">
                <HardDrive :size="16" :stroke-width="1.7" />
                <span>文件类型占比</span>
              </h2>
              <span class="rp-dedupe__hint">视频 / 图片 / 文档 / 压缩包 / 音频 / 其他</span>
            </div>

            <div v-if="analytics.total_indexed_bytes === 0" class="rp-gov__empty-mini">
              暂无已索引文件体积统计
            </div>
            <ul v-else class="rp-gov-bars">
              <li v-for="cat in categoryItems" :key="cat.category" class="rp-gov-bar-item">
                <div class="rp-gov-bar-item__head">
                  <span class="rp-gov-bar-item__name">{{ categoryLabel(cat.category) }}</span>
                  <span class="rp-gov-bar-item__meta rp-tabular">
                    {{ cat.file_count }} 项 · {{ formatByteSize(cat.total_bytes) }}
                    ({{ sharePercentText(cat.total_bytes, analytics.total_indexed_bytes) }})
                  </span>
                </div>
                <div class="rp-gov-bar__track" aria-hidden="true">
                  <div
                    class="rp-gov-bar__fill"
                    :class="categoryBarClass(cat.category)"
                    :style="{ width: barPercentWidth(cat.total_bytes, analytics.total_indexed_bytes) }"
                  />
                </div>
              </li>
            </ul>
          </section>
        </div>

        <!-- Top 30 目录体积排行 -->
        <section class="rp-dedupe__card" aria-labelledby="gov-top-dirs-heading">
          <div class="rp-dedupe__card-head">
            <h2 id="gov-top-dirs-heading" class="rp-dedupe__section-title">
              <Folder :size="16" :stroke-width="1.7" />
              <span>目录体积排行（Top 30）</span>
            </h2>
            <span class="rp-dedupe__hint">不含挂载根与加密保险箱作用域</span>
          </div>

          <div v-if="topDirItems.length === 0" class="rp-gov__empty-mini">
            当前暂无子目录体积排行数据
          </div>
          <ul v-else class="rp-gov__list rp-gov__list--scroll">
            <li
              v-for="dir in topDirItems"
              :key="`${dir.account_id}::${dir.vfs_path}`"
              class="rp-gov__row"
            >
              <span class="rp-dedupe__drive-tag">{{ resolveAccountLabel(dir.account_id) }}</span>
              <div class="rp-gov__row-main">
                <span class="rp-dedupe__file-path rp-mono" :title="dir.vfs_path">
                  {{ stripMountPrefix(dir.vfs_path) }}
                </span>
                <div class="rp-gov-bar__track rp-gov-bar__track--slim" aria-hidden="true">
                  <div
                    class="rp-gov-bar__fill rp-gov-bar__fill--account"
                    :style="{ width: barPercentWidth(dir.total_bytes, maxTopDirBytes) }"
                  />
                </div>
              </div>
              <span class="rp-gov__row-size rp-tabular">
                {{ formatByteSize(dir.total_bytes) }} · {{ dir.file_count }} 项
              </span>
              <button
                type="button"
                class="rp-dedupe__jump-btn"
                :aria-label="`定位目录：${resolveAccountLabel(dir.account_id)} ${stripMountPrefix(dir.vfs_path)}`"
                @click="jumpToAnalyticsEntry(dir.account_id, dir.vfs_path, vfsLeafName(dir.vfs_path), true, dir.total_bytes, 0)"
              >
                <FolderOpen :size="13" :stroke-width="1.7" />
                <span>定位目录</span>
              </button>
            </li>
          </ul>
        </section>

        <!-- Top 200 大文件榜单 -->
        <section class="rp-dedupe__card" aria-labelledby="gov-top-files-heading">
          <div class="rp-dedupe__card-head">
            <h2 id="gov-top-files-heading" class="rp-dedupe__section-title">
              <FileIcon :size="16" :stroke-width="1.7" />
              <span>大文件排行榜（Top 200）</span>
            </h2>
            <div class="rp-gov__inline-filter">
              <input
                v-model="topFileFilter"
                type="search"
                class="rp-input rp-gov__filter-input"
                placeholder="筛选大文件名或路径…"
                aria-label="筛选大文件列表"
              />
            </div>
          </div>

          <div v-if="filteredTopFiles.length === 0" class="rp-gov__empty-mini">
            {{ topFileItems.length === 0 ? '暂无已索引的大文件记录' : '没有匹配当前筛选词的大文件' }}
          </div>
          <ul v-else class="rp-gov__list rp-gov__list--scroll">
            <li
              v-for="item in filteredTopFiles"
              :key="`${item.account_id}::${item.vfs_path}`"
              class="rp-gov__row"
            >
              <span class="rp-dedupe__drive-tag">{{ resolveAccountLabel(item.account_id) }}</span>
              <div class="rp-gov__row-main">
                <span class="rp-gov__row-name">{{ item.name }}</span>
                <span class="rp-dedupe__file-path rp-mono" :title="item.vfs_path">
                  {{ stripMountPrefix(item.vfs_path) }}
                </span>
              </div>
              <span class="rp-gov__row-size rp-tabular">{{ formatByteSize(item.size) }}</span>
              <span class="rp-dedupe__file-time rp-tabular">{{ formatTimestampSec(item.mtime) }}</span>
              <button
                type="button"
                class="rp-dedupe__jump-btn"
                :aria-label="`定位大文件：${item.name}`"
                @click="jumpToAnalyticsEntry(item.account_id, item.vfs_path, item.name, false, item.size, item.mtime)"
              >
                <FolderOpen :size="13" :stroke-width="1.7" />
                <span>定位目录</span>
              </button>
            </li>
          </ul>
        </section>

        <!-- 长期未修改冷文件雷达 -->
        <section class="rp-dedupe__card" aria-labelledby="gov-cold-files-heading">
          <div class="rp-dedupe__card-head">
            <div>
              <h2 id="gov-cold-files-heading" class="rp-dedupe__section-title">
                <Clock :size="16" :stroke-width="1.7" />
                <span>长期未修改冷文件雷达</span>
              </h2>
              <p class="rp-dedupe__field-help">
                按最后修改时间筛选久未访问的冷数据（当前共 {{ coldFileItems.length }} 项 · {{ formatByteSize(coldFilesTotalBytes) }}）
              </p>
            </div>
            <div class="rp-gov__cold-controls">
              <div class="rp-dedupe__size-pills" role="group" aria-label="冷文件天数阈值">
                <button
                  v-for="preset in coldDaysPresets"
                  :key="preset.days"
                  type="button"
                  class="rp-dedupe__size-pill"
                  :class="{ 'rp-dedupe__size-pill--active': coldDays === preset.days }"
                  :aria-pressed="coldDays === preset.days"
                  :disabled="analyticsLoading"
                  @click="handleColdDaysChange(preset.days)"
                >
                  {{ preset.label }}
                </button>
              </div>
              <input
                v-model="coldFileFilter"
                type="search"
                class="rp-input rp-gov__filter-input"
                placeholder="筛选冷文件名…"
                aria-label="筛选冷文件列表"
              />
            </div>
          </div>

          <div v-if="filteredColdFiles.length === 0" class="rp-gov__empty-mini">
            {{ coldFileItems.length === 0 ? `未发现超过 ${coldDays} 天未修改的冷文件` : '没有匹配当前筛选词的冷文件' }}
          </div>
          <ul v-else class="rp-gov__list rp-gov__list--scroll">
            <li
              v-for="item in filteredColdFiles"
              :key="`${item.account_id}::${item.vfs_path}`"
              class="rp-gov__row"
            >
              <span class="rp-dedupe__drive-tag">{{ resolveAccountLabel(item.account_id) }}</span>
              <div class="rp-gov__row-main">
                <span class="rp-gov__row-name">{{ item.name }}</span>
                <span class="rp-dedupe__file-path rp-mono" :title="item.vfs_path">
                  {{ stripMountPrefix(item.vfs_path) }}
                </span>
              </div>
              <span class="rp-gov__row-size rp-tabular">{{ formatByteSize(item.size) }}</span>
              <span class="rp-dedupe__badge rp-dedupe__badge--likely rp-tabular">
                {{ formatColdAge(item.mtime) }}
              </span>
              <button
                type="button"
                class="rp-dedupe__jump-btn"
                :aria-label="`定位冷文件：${item.name}`"
                @click="jumpToAnalyticsEntry(item.account_id, item.vfs_path, item.name, false, item.size, item.mtime)"
              >
                <FolderOpen :size="13" :stroke-width="1.7" />
                <span>定位目录</span>
              </button>
            </li>
          </ul>
        </section>
      </template>
    </template>

    <!-- ==================== 分段 3：按需云端实盘空目录扫描与安全门控清理 ==================== -->
    <template v-else>
      <section
        v-if="lastEmptyCleanReport"
        class="rp-dedupe__clean-banner"
        aria-label="最近一次空目录清理结果"
      >
        <div class="rp-dedupe__gate-body">
          <ShieldCheck :size="18" :stroke-width="1.7" class="rp-dedupe__ok-icon" />
          <div>
            <p class="rp-dedupe__gate-title">
              空目录清理完成：已移除 <span class="rp-tabular">{{ lastEmptyCleanReport.deleted }}</span> 个空目录
              <template v-if="(lastEmptyCleanReport.skipped ?? 0) > 0">
                ，安全跳过 <span class="rp-tabular">{{ lastEmptyCleanReport.skipped }}</span> 个非空或已变更目录
              </template>
              <template v-if="(lastEmptyCleanReport.errors?.length ?? 0) > 0">
                （{{ lastEmptyCleanReport.errors?.length }} 项异常）
              </template>
            </p>
            <p v-if="lastEmptyCleanReport.batch_id" class="rp-dedupe__gate-desc">
              批次号 <span class="rp-mono">{{ lastEmptyCleanReport.batch_id }}</span> 已写入系统操作审计日志。
            </p>
          </div>
        </div>
        <button
          type="button"
          class="rp-dedupe__dismiss-btn"
          aria-label="关闭空目录清理结果提示"
          @click="lastEmptyCleanReport = null"
        >
          <X :size="15" :stroke-width="1.7" />
        </button>
      </section>

      <!-- 扫描范围配置卡 -->
      <section class="rp-dedupe__card" aria-labelledby="empty-scan-config-heading">
        <div class="rp-dedupe__card-head">
          <h2 id="empty-scan-config-heading" class="rp-dedupe__section-title">实盘空目录扫描范围</h2>
          <button
            type="button"
            class="rp-dedupe__text-btn"
            :disabled="emptyScanRunning || drives.length === 0"
            @click="selectAllRegularDrives"
          >
            全选常规网盘
          </button>
        </div>

        <div class="rp-dedupe__drive-pills" role="group" aria-label="选择参与空目录扫描的网盘">
          <button
            v-for="drv in drives"
            :key="drv.id"
            type="button"
            class="rp-dedupe__drive-pill"
            :class="{ 'rp-dedupe__drive-pill--active': selectedDriveIds.includes(drv.id) }"
            :aria-pressed="selectedDriveIds.includes(drv.id)"
            :disabled="emptyScanRunning"
            @click="toggleDriveSelection(drv.id)"
          >
            <HardDrive :size="13" :stroke-width="1.7" />
            <span>{{ drv.name || drv.driver_title }}</span>
            <span v-if="drv.letter && drv.mounted" class="rp-dedupe__pill-tag rp-tabular">
              {{ drv.letter }}
            </span>
            <span v-else-if="drv.is_temp_share" class="rp-dedupe__pill-tag">只读分享</span>
          </button>
          <span v-if="drives.length === 0" class="rp-dedupe__hint">尚未添加任何网盘</span>
        </div>

        <p class="rp-dedupe__field-help">
          按需强制穿透缓存逐目录实时枚举云端内容，遵循「宁漏勿错」原则；自动隔离加密保险箱与 <span class="rp-mono">.rockpan_trash</span> 保留目录，未枚举或拉取失败的目录绝不入榜。
        </p>
      </section>

      <!-- 实时扫描进度卡 -->
      <section
        v-if="emptyScan && (emptyScanRunning || emptyScan.status === 'cancelled' || emptyScan.status === 'failed')"
        class="rp-dedupe__card rp-dedupe__progress-card"
        aria-labelledby="empty-progress-heading"
      >
        <div class="rp-dedupe__card-head">
          <h2 id="empty-progress-heading" class="rp-dedupe__section-title">
            <RefreshCw
              v-if="emptyScanRunning"
              :size="15"
              :stroke-width="1.8"
              class="rp-dedupe__spin"
            />
            <span>扫描状态：{{ emptyScanStatusLabel }}</span>
          </h2>
          <span class="rp-dedupe__hint rp-tabular">
            已完成 {{ emptyScan.scanned_drives }} / {{ emptyScan.total_drives }} 个网盘 ·
            已核验 {{ emptyScan.scanned_dirs }} 目录 · 跳过 {{ emptyScan.skipped_dirs }} 目录
          </span>
        </div>

        <div class="rp-dedupe__progress-track" aria-hidden="true">
          <div class="rp-dedupe__progress-fill" :style="{ width: `${emptyScanProgressPercent}%` }" />
        </div>

        <p v-if="emptyScan.current_drive" class="rp-dedupe__current-path">
          正在核验：{{ emptyScan.current_drive }} · <span class="rp-mono">{{ emptyScan.current_path || '/' }}</span>
        </p>

        <div v-if="emptyScan.drive_statuses.length > 0" class="rp-dedupe__drive-status-list">
          <div
            v-for="ds in emptyScan.drive_statuses"
            :key="ds.drive_id"
            class="rp-dedupe__drive-status-chip"
          >
            <span class="rp-dedupe__drive-status-name">{{ ds.drive_name }}</span>
            <span class="rp-dedupe__drive-status-meta rp-tabular">{{ emptyDriveStatusText(ds) }}</span>
          </div>
        </div>
      </section>

      <!-- 汇总 KPI 卡 -->
      <section class="rp-dedupe__kpi-grid" aria-label="空目录实盘扫描统计">
        <article class="rp-dedupe__kpi">
          <span class="rp-dedupe__kpi-label">已确认空目录</span>
          <strong class="rp-dedupe__kpi-value rp-tabular">{{ emptyScan?.empty_count ?? 0 }}</strong>
          <span class="rp-dedupe__kpi-sub rp-tabular">
            已实盘核验 {{ emptyScan?.scanned_dirs ?? 0 }} 个目录
          </span>
        </article>
        <article class="rp-dedupe__kpi">
          <span class="rp-dedupe__kpi-label">底层纯空目录</span>
          <strong class="rp-dedupe__kpi-value rp-tabular">{{ emptyScan?.leaf_empty_count ?? 0 }}</strong>
          <span class="rp-dedupe__kpi-sub">自身无任何文件与子目录</span>
        </article>
        <article class="rp-dedupe__kpi">
          <span class="rp-dedupe__kpi-label">级联空父目录</span>
          <strong class="rp-dedupe__kpi-value rp-tabular">{{ emptyScan?.nested_empty_count ?? 0 }}</strong>
          <span class="rp-dedupe__kpi-sub">仅含已确认空子目录</span>
        </article>
        <article class="rp-dedupe__kpi">
          <span class="rp-dedupe__kpi-label">已勾选待清理</span>
          <strong class="rp-dedupe__kpi-value rp-dedupe__kpi-value--danger rp-tabular">{{ selectedEmptyCount }}</strong>
          <span class="rp-dedupe__kpi-sub rp-tabular">可清理 {{ deletableEmptyDirItems.length }} 个目录</span>
        </article>
      </section>

      <section class="rp-dedupe__card" aria-labelledby="gov-empty-dirs-heading">
        <div class="rp-dedupe__toolbar">
          <div class="rp-dedupe__toolbar-left">
            <h2 id="gov-empty-dirs-heading" class="rp-dedupe__section-title">
              已确认空目录清理清单 ({{ emptyDirItems.length }})
            </h2>
            <p class="rp-dedupe__field-help">
              仅展示经云端实时枚举确认空无一物的目录；删除前再次穿透缓存复核，非空自动跳过并同步更新索引。
            </p>
          </div>

          <div class="rp-dedupe__toolbar-right">
            <button
              type="button"
              class="rp-btn rp-btn--secondary rp-btn--sm"
              :disabled="deletableEmptyDirItems.length === 0 || cleaningEmptyBusy || emptyScanRunning"
              @click="selectLeafEmptyDirsOnly"
            >
              仅选纯空目录
            </button>
            <button
              type="button"
              class="rp-btn rp-btn--secondary rp-btn--sm"
              :disabled="deletableEmptyDirItems.length === 0 || cleaningEmptyBusy || emptyScanRunning"
              @click="toggleSelectAllEmptyDirs"
            >
              {{ allEmptySelected ? '取消全选' : '全选可清理空目录' }}
            </button>
            <button
              type="button"
              class="rp-btn rp-btn--danger"
              :disabled="!allowDelete || selectedEmptyCount === 0 || cleaningEmptyBusy || emptyScanRunning"
              @click="openEmptyCleanConfirm"
            >
              <Trash2 :size="15" :stroke-width="1.7" />
              <span class="rp-tabular">安全清理已选 ({{ selectedEmptyCount }})</span>
            </button>
          </div>
        </div>

        <p v-if="emptyScan?.truncated" class="rp-dedupe__truncate-note" role="note">
          已达到单次目录数或深度保护上限：未完整枚举的目录均未纳入清单，确保零误报。
        </p>

        <div v-if="emptyScan && emptyScan.status === 'completed' && emptyScan.drive_statuses.length > 0" class="rp-dedupe__drive-status-list">
          <div
            v-for="ds in emptyScan.drive_statuses"
            :key="ds.drive_id"
            class="rp-dedupe__drive-status-chip"
          >
            <span class="rp-dedupe__drive-status-name">{{ ds.drive_name }}</span>
            <span class="rp-dedupe__drive-status-meta rp-tabular">{{ emptyDriveStatusText(ds) }}</span>
          </div>
        </div>

        <div v-if="loadingEmptyLatest && !emptyScan" class="rp-dedupe__empty">
          <RefreshCw :size="24" :stroke-width="1.6" class="rp-dedupe__spin" />
          <p>正在加载最近一次空目录扫描结果…</p>
        </div>
        <div v-else-if="emptyDirItems.length === 0" class="rp-dedupe__empty">
          <Folder :size="28" :stroke-width="1.5" />
          <p v-if="!emptyScan || emptyScan.status === 'idle'">
            点击上方「开始扫描空目录」实时遍历选定网盘并确认真实空目录
          </p>
          <p v-else-if="emptyScanRunning">正在逐目录穿透缓存核验云端内容，完成后将展示已确认空目录…</p>
          <p v-else>未发现符合条件的真实空目录</p>
        </div>
        <ul v-else class="rp-dedupe__file-list">
          <li
            v-for="dir in emptyDirItems"
            :key="dir.vfs_path"
            class="rp-dedupe__file-row"
            :class="{ 'rp-dedupe__file-row--selected': isEmptyDirSelected(dir.vfs_path) }"
          >
            <label class="rp-dedupe__check-label">
              <input
                type="checkbox"
                class="rp-dedupe__checkbox"
                :checked="isEmptyDirSelected(dir.vfs_path)"
                :disabled="!dir.can_delete || cleaningEmptyBusy || emptyScanRunning"
                :aria-label="`选择空目录 ${dir.drive_name} ${dir.path}`"
                @change="toggleEmptyDirSelect(dir)"
              />
              <span
                class="rp-dedupe__state-pill"
                :class="
                  !dir.can_delete
                    ? 'rp-dedupe__state-pill--ro'
                    : isEmptyDirSelected(dir.vfs_path)
                      ? 'rp-dedupe__state-pill--del'
                      : 'rp-dedupe__state-pill--keep'
                "
              >
                {{ !dir.can_delete ? '只读保留' : isEmptyDirSelected(dir.vfs_path) ? '待清理' : '保留' }}
              </span>
            </label>

            <span class="rp-dedupe__drive-tag">
              {{ dir.drive_name }}
              <template v-if="dir.drive_letter && dir.mounted"> {{ dir.drive_letter }}</template>
            </span>

            <span
              class="rp-dedupe__badge"
              :class="dir.kind === 'nested_empty' ? 'rp-dedupe__badge--likely' : 'rp-dedupe__badge--exact'"
            >
              {{ dir.kind === 'nested_empty' ? `级联空目录 · 含 ${dir.empty_subdir_count} 个空子目录` : '纯空目录' }}
            </span>

            <div class="rp-dedupe__file-path-col">
              <span class="rp-dedupe__file-path rp-mono" :title="dir.vfs_path">
                {{ dir.path }}
              </span>
              <span v-if="!dir.can_delete && dir.delete_disabled_reason" class="rp-dedupe__ro-reason">
                {{ dir.delete_disabled_reason }}
              </span>
            </div>

            <span class="rp-dedupe__file-time rp-tabular">
              {{ formatTimestampSec(dir.verified_at) }}
            </span>

            <button
              type="button"
              class="rp-dedupe__jump-btn"
              :aria-label="`定位空目录：${dir.drive_name} ${dir.path}`"
              @click="jumpToAnalyticsEntry(dir.drive_id, dir.vfs_path, dir.name, true, 0, dir.verified_at)"
            >
              <FolderOpen :size="13" :stroke-width="1.7" />
              <span>定位目录</span>
            </button>
          </li>
        </ul>
      </section>
    </template>

    <!-- 不可逆清理强二次确认抽屉（重复文件） -->
    <RpSheet
      :open="confirmSheetOpen"
      title="确认永久清理重复文件副本"
      @close="confirmSheetOpen = false"
    >
      <div class="rp-dedupe__confirm-body">
        <div class="rp-dedupe__confirm-summary">
          <div class="rp-dedupe__confirm-stat">
            <span class="rp-dedupe__confirm-k">待删除副本数</span>
            <strong class="rp-dedupe__confirm-v rp-tabular">{{ selectedCount }} 个文件</strong>
          </div>
          <div class="rp-dedupe__confirm-stat">
            <span class="rp-dedupe__confirm-k">预计释放空间</span>
            <strong class="rp-dedupe__confirm-v rp-tabular">{{ formatByteSize(selectedBytes) }}</strong>
          </div>
        </div>

        <ul class="rp-dedupe__breakdown">
          <li v-for="row in selectedDriveBreakdown" :key="row.driveId" class="rp-dedupe__breakdown-row">
            <span>{{ row.driveName }}</span>
            <span class="rp-tabular">{{ row.count }} 项 · {{ formatByteSize(row.bytes) }}</span>
          </li>
        </ul>

        <p class="rp-dedupe__confirm-warn" role="note">
          不可逆删除警告：清理操作将直接调用各网盘删除接口并同步更新本地文件索引，所选冗余副本将从对应网盘删除。
        </p>

        <div v-if="!allowDelete" class="rp-dedupe__confirm-locked" role="alert">
          <p>当前未开启云端删除保护开关，确认清理按钮已锁定。</p>
          <button
            type="button"
            class="rp-btn rp-btn--secondary rp-btn--sm"
            @click="
              () => {
                confirmSheetOpen = false
                emit('openSecuritySettings')
              }
            "
          >
            前往安全设置开启
          </button>
        </div>

        <div v-else class="rp-dedupe__confirm-input-wrap">
          <label class="rp-label" for="dedupe-confirm-delete-input">
            请输入 <strong>DELETE</strong> 以确认删除以上 {{ selectedCount }} 个冗余副本
          </label>
          <input
            id="dedupe-confirm-delete-input"
            v-model="confirmText"
            type="text"
            class="rp-input rp-mono"
            placeholder="输入 DELETE"
            autocomplete="off"
            :disabled="cleaningBusy"
          />
        </div>
      </div>

      <template #footer>
        <button
          type="button"
          class="rp-btn rp-btn--ghost"
          :disabled="cleaningBusy"
          @click="confirmSheetOpen = false"
        >
          取消
        </button>
        <button
          type="button"
          class="rp-btn rp-btn--danger"
          :disabled="cleaningBusy || !allowDelete || !confirmTextReady || selectedCount === 0"
          @click="handleCleanSubmit"
        >
          <Check :size="15" :stroke-width="1.8" />
          <span>{{ cleaningBusy ? '正在安全清理…' : '确认永久清理' }}</span>
        </button>
      </template>
    </RpSheet>

    <!-- 空目录清理确认抽屉 -->
    <RpSheet
      :open="emptyConfirmSheetOpen"
      title="确认安全清理已选空目录"
      @close="emptyConfirmSheetOpen = false"
    >
      <div class="rp-dedupe__confirm-body">
        <div class="rp-dedupe__confirm-summary">
          <div class="rp-dedupe__confirm-stat">
            <span class="rp-dedupe__confirm-k">待核验并清理目录</span>
            <strong class="rp-dedupe__confirm-v rp-tabular">{{ selectedEmptyCount }} 个目录</strong>
          </div>
          <div class="rp-dedupe__confirm-stat">
            <span class="rp-dedupe__confirm-k">实时防误删机制</span>
            <strong class="rp-dedupe__confirm-v">非空自动跳过</strong>
          </div>
        </div>

        <ul class="rp-dedupe__breakdown">
          <li
            v-for="p in selectedEmptyPaths.slice(0, 8)"
            :key="p"
            class="rp-dedupe__breakdown-row"
          >
            <span class="rp-mono rp-gov__confirm-path">{{ stripMountPrefix(p) }}</span>
          </li>
          <li v-if="selectedEmptyPaths.length > 8" class="rp-dedupe__breakdown-row">
            <span class="rp-dedupe__hint">其余 {{ selectedEmptyPaths.length - 8 }} 个目录已省略展示…</span>
          </li>
        </ul>

        <p class="rp-dedupe__confirm-warn" role="note">
          安全说明：系统将从最深层子目录开始逐一实时拉取云端目录内容，若发现任何文件或子目录将立即跳过；删除操作全程记录审计日志。
        </p>

        <div v-if="!allowDelete" class="rp-dedupe__confirm-locked" role="alert">
          <p>当前未开启云端删除保护开关，清理操作已锁定。</p>
          <button
            type="button"
            class="rp-btn rp-btn--secondary rp-btn--sm"
            @click="
              () => {
                emptyConfirmSheetOpen = false
                emit('openSecuritySettings')
              }
            "
          >
            前往安全设置开启
          </button>
        </div>
      </div>

      <template #footer>
        <button
          type="button"
          class="rp-btn rp-btn--ghost"
          :disabled="cleaningEmptyBusy"
          @click="emptyConfirmSheetOpen = false"
        >
          取消
        </button>
        <button
          type="button"
          class="rp-btn rp-btn--danger"
          :disabled="cleaningEmptyBusy || !allowDelete || selectedEmptyCount === 0"
          @click="handleEmptyCleanSubmit"
        >
          <Check :size="15" :stroke-width="1.8" />
          <span>{{ cleaningEmptyBusy ? '正在核验并清理…' : '确认清理空目录' }}</span>
        </button>
      </template>
    </RpSheet>
  </div>
</template>

<style scoped>
.rp-dedupe {
  display: flex;
  flex-direction: column;
  gap: var(--space-4);
}

.rp-dedupe__header {
  display: flex;
  flex-wrap: wrap;
  align-items: flex-start;
  justify-content: space-between;
  gap: var(--space-3);
}

.rp-view__title {
  margin: 0;
  font-size: var(--text-title-1);
  font-weight: 700;
  color: var(--color-label-primary);
}

.rp-view__subtitle {
  margin: var(--space-1) 0 0;
  font-size: var(--text-subheadline);
  color: var(--color-label-secondary);
}

.rp-dedupe__header-actions {
  display: flex;
  align-items: center;
  gap: var(--space-2);
}

.rp-gov__tabs {
  display: flex;
  align-items: center;
  max-width: 100%;
}

.rp-dedupe__gate-banner,
.rp-dedupe__clean-banner,
.rp-gov__isolation-banner {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-3);
  padding: var(--space-3) var(--space-4);
  border-radius: var(--radius-md);
  border: 1px solid var(--color-separator-strong);
  background-color: var(--color-bg-tertiary);
}

.rp-dedupe__gate-banner {
  border-color: var(--color-orange);
  background-color: var(--color-orange-tint);
}

.rp-dedupe__clean-banner {
  border-color: var(--color-green);
  background-color: var(--color-green-tint);
}

.rp-gov__isolation-banner {
  border-color: var(--color-accent);
  background-color: var(--color-accent-tint);
  justify-content: flex-start;
}

.rp-dedupe__gate-body {
  display: flex;
  align-items: flex-start;
  gap: var(--space-2);
  min-width: 0;
  flex: 1;
}

.rp-dedupe__gate-icon {
  color: var(--color-orange-text);
  flex-shrink: 0;
  margin-top: 0.125rem;
}

.rp-dedupe__ok-icon {
  color: var(--color-green-text);
  flex-shrink: 0;
  margin-top: 0.125rem;
}

.rp-gov__isolation-icon {
  color: var(--color-accent-text);
  flex-shrink: 0;
  margin-top: 0.125rem;
}

.rp-dedupe__gate-title {
  margin: 0;
  font-size: var(--text-callout);
  font-weight: 600;
  color: var(--color-label-primary);
}

.rp-dedupe__gate-desc {
  margin: 0.1875rem 0 0;
  font-size: var(--text-footnote);
  color: var(--color-label-secondary);
}

.rp-dedupe__dismiss-btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 1.75rem;
  height: 1.75rem;
  border: none;
  border-radius: var(--radius-xs);
  background: transparent;
  color: var(--color-label-secondary);
  cursor: pointer;
}

.rp-dedupe__dismiss-btn:hover {
  background-color: var(--color-bg-hover);
  color: var(--color-label-primary);
}

.rp-dedupe__card {
  display: flex;
  flex-direction: column;
  gap: var(--space-3);
  padding: var(--space-4);
  border-radius: var(--radius-md);
  border: 1px solid var(--color-separator);
  background-color: var(--color-bg-tertiary);
  box-shadow: var(--shadow-card);
  min-width: 0;
}

.rp-dedupe__card-head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-2);
}

.rp-dedupe__section-title {
  margin: 0;
  display: inline-flex;
  align-items: center;
  gap: var(--space-2);
  font-size: var(--text-title-3);
  font-weight: 600;
  color: var(--color-label-primary);
}

.rp-dedupe__text-btn {
  border: none;
  background: transparent;
  padding: var(--space-1) var(--space-2);
  border-radius: var(--radius-xs);
  color: var(--color-accent-text);
  font-size: var(--text-footnote);
  font-weight: 600;
  cursor: pointer;
}

.rp-dedupe__text-btn:hover:not(:disabled) {
  background-color: var(--color-bg-hover);
}

.rp-dedupe__text-btn:disabled {
  opacity: 0.5;
  cursor: not-allowed;
}

.rp-dedupe__drive-pills,
.rp-dedupe__size-pills,
.rp-dedupe__filter-pills {
  display: flex;
  flex-wrap: wrap;
  gap: var(--space-2);
}

.rp-dedupe__drive-pill,
.rp-dedupe__size-pill,
.rp-dedupe__filter-pill {
  display: inline-flex;
  align-items: center;
  gap: var(--space-1);
  min-height: 2rem;
  padding: 0 var(--space-3);
  border-radius: var(--radius-pill);
  border: 1px solid var(--color-separator-strong);
  background-color: var(--color-bg-secondary);
  color: var(--color-label-secondary);
  font-size: var(--text-footnote);
  font-weight: 500;
  cursor: pointer;
  transition: background-color var(--dur-fast) var(--ease-press),
    border-color var(--dur-fast) var(--ease-press),
    color var(--dur-fast) var(--ease-press);
}

.rp-dedupe__drive-pill--active,
.rp-dedupe__size-pill--active,
.rp-dedupe__filter-pill--active {
  border-color: var(--color-accent);
  background-color: var(--color-bg-active);
  color: var(--color-accent-text);
  font-weight: 600;
}

.rp-dedupe__pill-tag {
  padding: 0 0.375rem;
  border-radius: var(--radius-pill);
  background-color: var(--color-bg-subtle);
  color: var(--color-label-primary);
  font-size: var(--text-caption);
  font-weight: 600;
}

.rp-dedupe__config-grid {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(16rem, 1fr));
  gap: var(--space-3);
  align-items: start;
}

.rp-dedupe__field {
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
  min-width: 0;
}

.rp-dedupe__field--switch {
  flex-direction: row;
  align-items: center;
  justify-content: space-between;
  padding: var(--space-2) var(--space-3);
  border-radius: var(--radius-sm);
  border: 1px solid var(--color-separator);
  background-color: var(--color-bg-secondary);
}

.rp-dedupe__field-label {
  font-size: var(--text-footnote);
  font-weight: 600;
  color: var(--color-label-primary);
}

.rp-dedupe__field-help,
.rp-dedupe__hint {
  margin: 0;
  font-size: var(--text-caption);
  color: var(--color-label-secondary);
}

.rp-dedupe__progress-track {
  height: 0.5rem;
  border-radius: var(--radius-pill);
  background-color: var(--color-bg-subtle);
  overflow: hidden;
}

.rp-dedupe__progress-fill {
  height: 100%;
  border-radius: var(--radius-pill);
  background-color: var(--color-accent);
  transition: width var(--dur-normal) var(--ease-press);
}

.rp-dedupe__current-path {
  margin: 0;
  font-size: var(--text-footnote);
  color: var(--color-label-secondary);
  word-break: break-all;
}

.rp-dedupe__drive-status-list {
  display: flex;
  flex-wrap: wrap;
  gap: var(--space-2);
}

.rp-dedupe__drive-status-chip {
  display: inline-flex;
  align-items: center;
  gap: var(--space-2);
  padding: var(--space-1) var(--space-2);
  border-radius: var(--radius-xs);
  background-color: var(--color-bg-secondary);
  border: 1px solid var(--color-separator);
  font-size: var(--text-caption);
}

.rp-dedupe__drive-status-name {
  font-weight: 600;
  color: var(--color-label-primary);
}

.rp-dedupe__drive-status-meta {
  color: var(--color-label-secondary);
}

.rp-dedupe__kpi-grid {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(11rem, 1fr));
  gap: var(--space-3);
}

.rp-dedupe__kpi {
  display: flex;
  flex-direction: column;
  gap: var(--space-1);
  padding: var(--space-3) var(--space-4);
  border-radius: var(--radius-md);
  border: 1px solid var(--color-separator);
  background-color: var(--color-bg-tertiary);
  box-shadow: var(--shadow-card);
  min-width: 0;
}

.rp-dedupe__kpi-label {
  font-size: var(--text-caption);
  font-weight: 600;
  color: var(--color-label-secondary);
}

.rp-dedupe__kpi-value {
  font-size: var(--text-title-2);
  font-weight: 700;
  color: var(--color-label-primary);
}

.rp-dedupe__kpi-value--danger {
  color: var(--color-red-text);
}

.rp-dedupe__kpi-sub {
  font-size: var(--text-caption);
  color: var(--color-label-secondary);
}

.rp-dedupe__toolbar {
  display: flex;
  flex-wrap: wrap;
  align-items: flex-start;
  justify-content: space-between;
  gap: var(--space-3);
}

.rp-dedupe__toolbar-left {
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
  min-width: 0;
  flex: 1;
}

.rp-dedupe__toolbar-right {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--space-2);
}

.rp-dedupe__preset-group {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--space-2);
}

.rp-dedupe__drive-select {
  min-height: 2rem;
  padding: 0 var(--space-2);
  border-radius: var(--radius-sm);
  border: 1px solid var(--color-separator-strong);
  background-color: var(--color-bg-secondary);
  color: var(--color-label-primary);
  font-size: var(--text-footnote);
}

.rp-dedupe__truncate-note {
  margin: 0;
  padding: var(--space-2) var(--space-3);
  border-radius: var(--radius-sm);
  background-color: var(--color-orange-tint);
  color: var(--color-orange-text);
  font-size: var(--text-footnote);
}

.rp-dedupe__empty {
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: var(--space-2);
  padding: var(--space-8) var(--space-4);
  color: var(--color-label-secondary);
  text-align: center;
  font-size: var(--text-callout);
}

.rp-dedupe__groups {
  display: flex;
  flex-direction: column;
  gap: var(--space-3);
}

.rp-dedupe__group {
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
  padding: var(--space-3);
  border-radius: var(--radius-md);
  border: 1px solid var(--color-separator);
  background-color: var(--color-bg-secondary);
}

.rp-dedupe__group-head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-2);
}

.rp-dedupe__group-title-wrap {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--space-2);
  min-width: 0;
}

.rp-dedupe__file-icon {
  color: var(--color-accent-text);
  flex-shrink: 0;
}

.rp-dedupe__group-name {
  margin: 0;
  font-size: var(--text-headline);
  font-weight: 600;
  color: var(--color-label-primary);
  word-break: break-all;
}

.rp-dedupe__badge {
  display: inline-flex;
  align-items: center;
  padding: 0.125rem var(--space-2);
  border-radius: var(--radius-pill);
  font-size: var(--text-caption);
  font-weight: 600;
}

.rp-dedupe__badge--exact {
  background-color: var(--color-green-tint);
  color: var(--color-green-text);
}

.rp-dedupe__badge--likely {
  background-color: var(--color-orange-tint);
  color: var(--color-orange-text);
}

.rp-dedupe__badge--cross {
  background-color: var(--color-accent-tint);
  color: var(--color-accent-text);
}

.rp-dedupe__group-meta {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--space-3);
  font-size: var(--text-footnote);
  color: var(--color-label-secondary);
}

.rp-dedupe__reclaim {
  font-weight: 600;
  color: var(--color-green-text);
}

.rp-dedupe__sig {
  font-size: var(--text-caption);
  color: var(--color-label-secondary);
}

.rp-dedupe__group-warn {
  margin: 0;
  padding: var(--space-2) var(--space-3);
  border-radius: var(--radius-sm);
  background-color: var(--color-red-tint);
  color: var(--color-red-text);
  font-size: var(--text-footnote);
  font-weight: 600;
}

.rp-dedupe__file-list,
.rp-gov__list {
  list-style: none;
  margin: 0;
  padding: 0;
  display: flex;
  flex-direction: column;
  gap: var(--space-1);
}

.rp-gov__list--scroll {
  max-height: 24rem;
  overflow-y: auto;
  padding-right: var(--space-1);
}

.rp-dedupe__file-row,
.rp-gov__row {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--space-2);
  padding: var(--space-2) var(--space-3);
  border-radius: var(--radius-sm);
  border: 1px solid var(--color-separator);
  background-color: var(--color-bg-tertiary);
}

.rp-gov__row {
  background-color: var(--color-bg-secondary);
}

.rp-dedupe__file-row--selected {
  border-color: var(--color-red);
  background-color: var(--color-red-tint);
}

.rp-dedupe__check-label {
  display: inline-flex;
  align-items: center;
  gap: var(--space-2);
  cursor: pointer;
}

.rp-dedupe__checkbox {
  width: 1rem;
  height: 1rem;
  accent-color: var(--color-red);
  cursor: pointer;
}

.rp-dedupe__checkbox:disabled {
  cursor: not-allowed;
}

.rp-dedupe__state-pill {
  display: inline-flex;
  align-items: center;
  padding: 0.125rem var(--space-2);
  border-radius: var(--radius-pill);
  font-size: var(--text-caption);
  font-weight: 600;
}

.rp-dedupe__state-pill--keep {
  background-color: var(--color-bg-subtle);
  color: var(--color-label-primary);
}

.rp-dedupe__state-pill--del {
  background-color: var(--color-red);
  color: var(--color-accent-contrast);
}

.rp-dedupe__state-pill--ro {
  background-color: var(--color-bg-subtle);
  color: var(--color-label-secondary);
}

.rp-dedupe__drive-tag {
  padding: 0.125rem var(--space-2);
  border-radius: var(--radius-xs);
  background-color: var(--color-bg-secondary);
  border: 1px solid var(--color-separator);
  font-size: var(--text-caption);
  font-weight: 600;
  color: var(--color-label-primary);
  white-space: nowrap;
}

.rp-dedupe__file-path-col,
.rp-gov__row-main {
  flex: 1;
  min-width: 10rem;
  display: flex;
  flex-direction: column;
  gap: 0.125rem;
}

.rp-gov__row-name {
  font-size: var(--text-footnote);
  font-weight: 600;
  color: var(--color-label-primary);
  word-break: break-all;
}

.rp-dedupe__file-path {
  font-size: var(--text-footnote);
  color: var(--color-label-primary);
  word-break: break-all;
}

.rp-gov__row-size {
  font-size: var(--text-footnote);
  font-weight: 600;
  color: var(--color-label-primary);
  white-space: nowrap;
}

.rp-dedupe__ro-reason {
  font-size: var(--text-caption);
  color: var(--color-orange-text);
}

.rp-dedupe__file-time {
  font-size: var(--text-caption);
  color: var(--color-label-secondary);
  white-space: nowrap;
}

.rp-dedupe__jump-btn {
  display: inline-flex;
  align-items: center;
  gap: var(--space-1);
  min-height: 2rem;
  padding: 0 var(--space-2);
  border-radius: var(--radius-xs);
  border: 1px solid var(--color-separator-strong);
  background-color: var(--color-bg-secondary);
  color: var(--color-label-primary);
  font-size: var(--text-caption);
  font-weight: 600;
  cursor: pointer;
}

.rp-dedupe__jump-btn:hover {
  background-color: var(--color-bg-hover);
  border-color: var(--color-accent);
  color: var(--color-accent-text);
}

.rp-gov__charts-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: var(--space-4);
}

.rp-gov__empty-mini {
  padding: var(--space-4) var(--space-2);
  font-size: var(--text-footnote);
  color: var(--color-label-secondary);
  text-align: center;
}

.rp-gov-bars {
  list-style: none;
  margin: 0;
  padding: 0;
  display: flex;
  flex-direction: column;
  gap: var(--space-3);
}

.rp-gov-bar-item {
  display: flex;
  flex-direction: column;
  gap: var(--space-1);
}

.rp-gov-bar-item__head {
  display: flex;
  flex-wrap: wrap;
  align-items: baseline;
  justify-content: space-between;
  gap: var(--space-2);
}

.rp-gov-bar-item__name {
  font-size: var(--text-footnote);
  font-weight: 600;
  color: var(--color-label-primary);
}

.rp-gov-bar-item__meta {
  font-size: var(--text-caption);
  color: var(--color-label-secondary);
}

.rp-gov-bar__track {
  width: 100%;
  height: 0.5rem;
  border-radius: var(--radius-pill);
  background-color: var(--color-bg-subtle);
  overflow: hidden;
}

.rp-gov-bar__track--slim {
  height: 0.3125rem;
  margin-top: 0.25rem;
}

.rp-gov-bar__fill {
  height: 100%;
  border-radius: var(--radius-pill);
  background-color: var(--color-accent);
  transition: width var(--dur-normal) var(--ease-press);
}

.rp-gov-bar__fill--account,
.rp-gov-bar__fill--video {
  background-color: var(--color-accent);
}

.rp-gov-bar__fill--image {
  background-color: var(--color-green);
}

.rp-gov-bar__fill--doc {
  background-color: var(--color-orange);
}

.rp-gov-bar__fill--archive {
  background-color: var(--color-red);
}

.rp-gov-bar__fill--audio {
  background-color: var(--color-accent-hover);
}

.rp-gov-bar__fill--other {
  background-color: var(--color-gray);
}

.rp-gov__inline-filter,
.rp-gov__cold-controls {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--space-2);
}

.rp-gov__filter-input {
  width: 14rem;
  min-height: 2rem;
  font-size: var(--text-footnote);
}

.rp-gov__confirm-path {
  font-size: var(--text-footnote);
  word-break: break-all;
}

.rp-dedupe__confirm-body {
  display: flex;
  flex-direction: column;
  gap: var(--space-3);
}

.rp-dedupe__confirm-summary {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: var(--space-3);
}

.rp-dedupe__confirm-stat {
  display: flex;
  flex-direction: column;
  gap: var(--space-1);
  padding: var(--space-3);
  border-radius: var(--radius-sm);
  border: 1px solid var(--color-separator);
  background-color: var(--color-bg-secondary);
}

.rp-dedupe__confirm-k {
  font-size: var(--text-caption);
  color: var(--color-label-secondary);
}

.rp-dedupe__confirm-v {
  font-size: var(--text-title-3);
  font-weight: 700;
  color: var(--color-label-primary);
}

.rp-dedupe__breakdown {
  list-style: none;
  margin: 0;
  padding: 0;
  display: flex;
  flex-direction: column;
  gap: var(--space-1);
}

.rp-dedupe__breakdown-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: var(--space-2) var(--space-3);
  border-radius: var(--radius-xs);
  background-color: var(--color-bg-secondary);
  font-size: var(--text-footnote);
  color: var(--color-label-primary);
}

.rp-dedupe__confirm-warn {
  margin: 0;
  padding: var(--space-2) var(--space-3);
  border-radius: var(--radius-sm);
  background-color: var(--color-red-tint);
  color: var(--color-red-text);
  font-size: var(--text-footnote);
  font-weight: 500;
}

.rp-dedupe__confirm-locked {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-2);
  padding: var(--space-3);
  border-radius: var(--radius-sm);
  background-color: var(--color-orange-tint);
  color: var(--color-orange-text);
  font-size: var(--text-footnote);
  font-weight: 600;
}

.rp-dedupe__confirm-locked p {
  margin: 0;
}

.rp-dedupe__confirm-input-wrap {
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
}

.rp-btn--danger {
  background-color: var(--color-red);
  color: var(--color-accent-contrast);
  border: 1px solid var(--color-red);
}

.rp-btn--danger:hover:not(:disabled) {
  filter: brightness(0.94);
}

.rp-btn--danger:disabled {
  opacity: 0.45;
  cursor: not-allowed;
}

.rp-dedupe__spin {
  animation: rp-dedupe-spin 1s linear infinite;
}

@keyframes rp-dedupe-spin {
  from {
    transform: rotate(0deg);
  }
  to {
    transform: rotate(360deg);
  }
}

.rp-mono {
  font-family: var(--font-mono);
}

@media (max-width: 767px) {
  .rp-gov__charts-grid {
    grid-template-columns: minmax(0, 1fr);
  }
  .rp-dedupe__kpi-grid {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
  .rp-gov__filter-input {
    width: 100%;
  }
  .rp-dedupe__file-path-col,
  .rp-gov__row-main {
    min-width: 100%;
  }
}
</style>
