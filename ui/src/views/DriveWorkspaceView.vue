<script setup lang="ts">
import { computed, nextTick, onMounted, onUnmounted, reactive, ref, watch } from 'vue'
import {
  ArrowDown,
  ArrowLeft,
  ArrowRight,
  ArrowUp,
  ChevronDown,
  ChevronRight,
  ChevronUp,
  Cloud,
  Copy,
  ExternalLink,
  FolderPlus,
  HardDrive,
  History,
  LayoutGrid,
  List,
  Lock,
  Plus,
  QrCode,
  RefreshCw,
  Settings,
  ShieldAlert,
  Upload,
  Wrench
} from 'lucide-vue-next'
import {
  api,
  APIError,
  encodeVFSURLPath,
  formatByteSize,
  type ConflictPolicy,
  type DriveConnectCatalogResponse,
  type DriveEntityDTO,
  type DriveFileEntryDTO,
  type MountIssueHintDTO,
  type MountItem,
  type SearchHitDTO,
  type TempShareMountItem
} from '../api/client'
import FilePreviewModal from '../components/FilePreviewModal.vue'
import GlobalSearchBar from '../components/GlobalSearchBar.vue'
import OpLogSheet from '../components/OpLogSheet.vue'
import RpContextMenu, { type ContextMenuAction } from '../components/RpContextMenu.vue'
import RpFileBrowserSheet, { type BrowserSelectedResult } from '../components/RpFileBrowserSheet.vue'
import RpSheet from '../components/RpSheet.vue'
import RpVirtualFileList from '../components/RpVirtualFileList.vue'

interface FallbackProviderCard {
  driver: string
  name: string
  tagline: string
  badge: string
}

const FALLBACK_PRIMARY_DRIVES: FallbackProviderCard[] = [
  { driver: 'Quark', name: '夸克网盘', tagline: '扫码极速接入，高清原画大空间', badge: '扫码直连' },
  { driver: 'UC', name: 'UC 网盘', tagline: '扫码登录，大文件高速稳态传输', badge: '扫码直连' },
  { driver: 'Aliyun', name: '阿里云盘', tagline: '官方认证授权，低延迟流畅观影', badge: '扫码 / 授权' },
  { driver: 'Baidu', name: '百度网盘', tagline: '一键登录挂载，兼容个人盘与加密区', badge: '一键授权' },
  { driver: 'GoogleDrive', name: 'Google Drive', tagline: '自动适配本机代理，安全只读/读写挂载', badge: '安全授权' }
]

const FALLBACK_EXTENDED_DRIVES: FallbackProviderCard[] = [
  { driver: 'PikPak', name: 'PikPak', tagline: '轻量云端存储，支持专属代理与加密', badge: '账号授权' },
  { driver: '123Pan', name: '123 云盘', tagline: '全速传输与免登录分享解析', badge: '密码 / 授权' },
  { driver: 'Yun139', name: '移动云盘', tagline: '运营商高稳接口与家庭云兼容', badge: '短信验证' },
  { driver: 'TianYi', name: '天翼云盘', tagline: '电信高带宽直连挂载与增量备份', badge: '扫码 / 密码' }
]

const props = withDefaults(
  defineProps<{
    drives: DriveEntityDTO[]
    selectedDriveId: string
    mounts: MountItem[]
    tempMounts: TempShareMountItem[]
    mountIssueHint?: MountIssueHintDTO | null
    gatewayAddr: string
    layoutMode: 'desktop' | 'tablet' | 'phone'
    loadingDrives?: boolean
  }>(),
  {
    mountIssueHint: null,
    loadingDrives: false
  }
)

const emit = defineEmits<{
  selectDrive: [driveId: string]
  openAddDrive: [driver?: string]
  openDriveSettings: [driveId: string]
  reload: []
  selectFile: [payload: { drive: DriveEntityDTO; entry: DriveFileEntryDTO } | null]
  navigateTransfers: []
  notify: [tone: 'info' | 'success' | 'warn' | 'error', msg: string]
}>()

// 欢迎页目录状态
const catalog = ref<DriveConnectCatalogResponse | null>(null)
const showExtendedWelcome = ref(false)
const showImportPairSheet = ref(false)
const pairURIInput = ref('')
const pairReadOnly = ref(true)
const pairBusy = ref(false)

// 当前工作区导航、列表、排序与视图模式状态
const currentPath = ref('/')
const breadcrumbs = ref<Array<{ label: string; path: string }>>([])
const rawEntries = ref<DriveFileEntryDTO[]>([])
const selectedPaths = ref<string[]>([])
const loadingFiles = ref(false)
const filesError = ref('')
const allowDelete = ref(false)
const workspaceMountBusy = ref(false)

const sortBy = ref<'name' | 'size' | 'mtime'>('name')
const sortOrder = ref<'asc' | 'desc'>('asc')
const viewMode = ref<'list' | 'grid'>(
  (localStorage.getItem('rockpan_file_view') as 'list' | 'grid') || 'list'
)
const filterQuery = ref('')

// 历史记录栈（支持 Alt+← / Alt+→）
const historyStack = ref<string[]>(['/'])
const historyIndex = ref(0)

// DOM Refs & 指针精度检测
const globalSearchRef = ref<InstanceType<typeof GlobalSearchBar> | null>(null)
const showOpLogSheet = ref(false)
const pendingSearchJump = ref<{ driveId: string; dir: string; selectPath: string } | null>(null)
const fileInputEl = ref<HTMLInputElement | null>(null)
const virtualListRef = ref<InstanceType<typeof RpVirtualFileList> | null>(null)
const isCoarsePointer = ref(
  typeof window !== 'undefined' ? window.matchMedia('(pointer: coarse)').matches : false
)

// 预览模态框
const previewOpen = ref(false)
const previewEntry = ref<DriveFileEntryDTO | null>(null)

// 右键菜单
const ctxMenu = reactive<{
  open: boolean
  x: number
  y: number
  entry: DriveFileEntryDTO | null
}>({
  open: false,
  x: 0,
  y: 0,
  entry: null
})

// 轻量 WinFsp / WebClient 挂载引导 Sheet
const showMountHintSheet = ref(false)
const mountHintDetail = ref<MountIssueHintDTO | null>(null)

// 拖拽上传状态与并发队列进度
const workspaceDragDepth = ref(0)
const isWorkspaceDragging = computed(() => workspaceDragDepth.value > 0)
const uploadProgress = reactive({
  active: false,
  done: 0,
  total: 0,
  currentName: ''
})

// 同名冲突决策弹窗
const conflictDialog = reactive<{
  open: boolean
  conflictPath: string
  suggestedName: string
  applyAll: boolean
}>({
  open: false,
  conflictPath: '',
  suggestedName: '',
  applyAll: false
})
const conflictCancelBtn = ref<HTMLButtonElement | null>(null)
let conflictResolver: ((res: { action: ConflictPolicy | 'cancel'; applyAll: boolean }) => void) | null = null

// 新建文件夹 / 重命名 / 安全删除弹窗
const showMkdirSheet = ref(false)
const mkdirName = ref('')
const opBusy = ref(false)

const showRenameSheet = ref(false)
const renameTarget = ref<DriveFileEntryDTO | null>(null)
const renameInput = ref('')

const deleteSheet = reactive<{
  open: boolean
  entry: DriveFileEntryDTO | null
  confirmInput: string
  enablingDelete: boolean
}>({
  open: false,
  entry: null,
  confirmInput: '',
  enablingDelete: false
})
const deleteCancelBtn = ref<HTMLButtonElement | null>(null)

// 路径选择器（用于下载保存目录 / 移动目标文件夹 / 跨盘复制目标文件夹）
const pickerState = reactive<{
  open: boolean
  purpose: 'download' | 'stream_play' | 'move' | 'copy_to'
  source: 'local' | 'vfs'
  initialPath: string
  title: string
  confirmLabel: string
  targetEntry: DriveFileEntryDTO | null
}>({
  open: false,
  purpose: 'download',
  source: 'local',
  initialPath: '',
  title: '',
  confirmLabel: '',
  targetEntry: null
})

const activeDrive = computed<DriveEntityDTO | null>(() => {
  if (props.drives.length === 0) return null
  return props.drives.find((d) => d.id === props.selectedDriveId) ?? props.drives[0]
})

const welcomePrimaryCards = computed<FallbackProviderCard[]>(() => {
  if (catalog.value?.primary?.length) {
    return catalog.value.primary.map((p) => ({
      driver: p.driver,
      name: p.name,
      tagline: p.tagline,
      badge: p.primary_label
    }))
  }
  return FALLBACK_PRIMARY_DRIVES
})

const welcomeExtendedCards = computed<FallbackProviderCard[]>(() => {
  if (catalog.value?.extended?.length) {
    return catalog.value.extended.map((p) => ({
      driver: p.driver,
      name: p.name,
      tagline: p.tagline,
      badge: p.primary_label
    }))
  }
  return FALLBACK_EXTENDED_DRIVES
})

const filteredEntries = computed(() => {
  const q = filterQuery.value.trim().toLowerCase()
  if (!q) return rawEntries.value
  return rawEntries.value.filter((ent) => ent.name.toLowerCase().includes(q))
})

const canGoBack = computed(() => historyIndex.value > 0)
const canGoForward = computed(() => historyIndex.value < historyStack.value.length - 1)

const activeDriveQuotaText = computed(() => {
  const d = activeDrive.value
  if (!d || !d.quota || d.quota.total <= 0) return ''
  return `${formatByteSize(d.quota.used)} / ${formatByteSize(d.quota.total)}`
})

const previewCandidates = computed(() => filteredEntries.value.filter((e) => !e.is_dir))
const previewIndex = computed(() => {
  if (!previewEntry.value) return -1
  return previewCandidates.value.findIndex((e) => e.path === previewEntry.value?.path)
})

const isCurrentPathInCryptScope = computed(() => {
  const drv = activeDrive.value
  if (!drv?.crypt?.enabled) return false
  const sp = (drv.crypt.scope_prefix || '').trim()
  if (!sp || sp === '/') return true
  return currentPath.value === sp || currentPath.value.startsWith(`${sp}/`)
})

const effectiveMountHint = computed(() => {
  return mountHintDetail.value || activeDrive.value?.mount_issue_hint || props.mountIssueHint || null
})

async function loadWelcomeCatalog() {
  if (catalog.value) return
  try {
    catalog.value = await api.getDriveConnectCatalog()
  } catch {
    // 使用内置稳态兜底卡片清单
  }
}

watch(
  () => props.drives.length,
  (len) => {
    if (len === 0) {
      void loadWelcomeCatalog()
    }
  },
  { immediate: true }
)

watch(viewMode, (m) => {
  localStorage.setItem('rockpan_file_view', m)
})

async function fetchDirectory(targetPath: string, pushHistory = false) {
  const drv = activeDrive.value
  if (!drv) return

  loadingFiles.value = true
  filesError.value = ''
  selectedPaths.value = []
  emit('selectFile', null)

  try {
    const res = await api.listDriveFiles(drv.id, {
      path: targetPath,
      sort_by: sortBy.value,
      order: sortOrder.value
    })
    if (activeDrive.value?.id !== drv.id) return
    currentPath.value = res.path || '/'
    breadcrumbs.value = res.breadcrumbs ?? [{ label: drv.name, path: '/' }]
    rawEntries.value = res.entries ?? []
    allowDelete.value = Boolean(res.allow_delete)

    if (pushHistory) {
      const next = historyStack.value.slice(0, historyIndex.value + 1)
      if (next[next.length - 1] !== currentPath.value) {
        next.push(currentPath.value)
        historyStack.value = next
        historyIndex.value = next.length - 1
      }
    }
    virtualListRef.value?.scrollToTop()
  } catch (err) {
    filesError.value = err instanceof Error ? err.message : '读取云端目录失败'
  } finally {
    loadingFiles.value = false
  }
}

watch(
  () => activeDrive.value?.id,
  (nextId, prevId) => {
    if (!nextId) {
      rawEntries.value = []
      breadcrumbs.value = []
      selectedPaths.value = []
      return
    }
    if (nextId !== prevId) {
      filterQuery.value = ''
      historyStack.value = ['/']
      historyIndex.value = 0
      previewOpen.value = false
      previewEntry.value = null
      const pending = pendingSearchJump.value
      if (pending && pending.driveId === nextId) {
        pendingSearchJump.value = null
        void fetchDirectory(pending.dir, false).then(() => {
          if (pending.selectPath && activeDrive.value?.id === nextId) {
            selectedPaths.value = [pending.selectPath]
          }
        })
      } else {
        void fetchDirectory('/', false)
      }
    }
  },
  { immediate: true }
)

watch([sortBy, sortOrder], () => {
  if (activeDrive.value) {
    void fetchDirectory(currentPath.value, false)
  }
})

function navigateToPath(targetPath: string) {
  const norm = targetPath.trim() || '/'
  if (norm === currentPath.value) {
    void fetchDirectory(norm, false)
    return
  }
  void fetchDirectory(norm, true)
}

function goBack() {
  if (!canGoBack.value) return
  historyIndex.value -= 1
  void fetchDirectory(historyStack.value[historyIndex.value], false)
}

function goForward() {
  if (!canGoForward.value) return
  historyIndex.value += 1
  void fetchDirectory(historyStack.value[historyIndex.value], false)
}

function toggleSortOrder() {
  sortOrder.value = sortOrder.value === 'asc' ? 'desc' : 'asc'
}

// 静默内部路径映射（向 UI 隐藏 vfs_path 仅驱动后端下载/改名/移动/复制/删除）
async function resolveDriveVFSRoot(drv: DriveEntityDTO): Promise<string> {
  if (drv.is_temp_share) {
    const hit = props.tempMounts.find((t) => t.id === drv.id)
    if (hit?.vfs_path) return hit.vfs_path
  } else {
    const hit = props.mounts.find((m) => m.account_id === drv.id)
    if (hit?.vfs_path) return hit.vfs_path
  }
  // 刚添加的新盘可能尚未刷新 mounts 映射，静默刷新一次
  try {
    const mRes = await api.listMounts()
    const fresh = mRes.mounts.find((m) => m.account_id === drv.id)
    if (fresh?.vfs_path) return fresh.vfs_path
  } catch {
    // 回退由下方报错处理
  }
  throw new Error('未能定位该网盘的内部路径，请刷新列表后重试')
}

function joinDriveVFSPath(mountRoot: string, relPath: string): string {
  const cleanRoot = mountRoot.replace(/\/+$/, '')
  const cleanRel = relPath.startsWith('/') ? relPath : `/${relPath}`
  if (cleanRel === '/') return cleanRoot || '/'
  return `${cleanRoot}${cleanRel}`
}

function handleEntrySelect(payload: { entry: DriveFileEntryDTO; multi: boolean; range: boolean }) {
  const drv = activeDrive.value
  const list = filteredEntries.value
  const p = payload.entry.path

  if (payload.range && selectedPaths.value.length > 0) {
    const last = selectedPaths.value[selectedPaths.value.length - 1]
    const i1 = list.findIndex((e) => e.path === last)
    const i2 = list.findIndex((e) => e.path === p)
    if (i1 >= 0 && i2 >= 0) {
      const [lo, hi] = i1 <= i2 ? [i1, i2] : [i2, i1]
      selectedPaths.value = list.slice(lo, hi + 1).map((e) => e.path)
    } else {
      selectedPaths.value = [p]
    }
  } else if (payload.multi) {
    const idx = selectedPaths.value.indexOf(p)
    if (idx >= 0) {
      selectedPaths.value = selectedPaths.value.filter((item) => item !== p)
    } else {
      selectedPaths.value = [...selectedPaths.value, p]
    }
  } else {
    selectedPaths.value = [p]
  }

  if (drv && selectedPaths.value.length === 1) {
    emit('selectFile', { drive: drv, entry: payload.entry })
  } else {
    emit('selectFile', null)
  }
}

function handleEntryOpen(entry: DriveFileEntryDTO) {
  if (entry.is_dir) {
    navigateToPath(entry.path)
  } else {
    openPreviewForEntry(entry)
  }
}

function openPreviewForEntry(entry: DriveFileEntryDTO) {
  if (entry.is_dir) return
  previewEntry.value = entry
  previewOpen.value = true
}

function stepPreview(delta: number) {
  const idx = previewIndex.value
  if (idx < 0) return
  const target = previewCandidates.value[idx + delta]
  if (target) {
    previewEntry.value = target
  }
}

function openEntryContextMenu(payload: { entry: DriveFileEntryDTO; x: number; y: number }) {
  ctxMenu.entry = payload.entry
  ctxMenu.x = payload.x
  ctxMenu.y = payload.y
  ctxMenu.open = true
}

async function handleToggleWorkspaceMount() {
  const drv = activeDrive.value
  if (!drv || workspaceMountBusy.value) return
  workspaceMountBusy.value = true
  const enable = !drv.mounted
  try {
    const res = await api.mountDrive(drv.id, { enable })
    emit(
      'notify',
      res.mounted ? 'success' : 'info',
      res.mounted ? `已挂载至本地盘符 ${res.letter}` : `已断开盘符 ${res.letter || drv.letter}`
    )
    emit('reload')
  } catch (err) {
    const hint = err instanceof APIError ? (err.details?.mount_issue_hint as MountIssueHintDTO | undefined) : undefined
    if (hint?.need_fix) {
      mountHintDetail.value = hint
      showMountHintSheet.value = true
    } else {
      emit('notify', 'error', err instanceof Error ? err.message : '切换盘符挂载失败')
    }
  } finally {
    workspaceMountBusy.value = false
  }
}

async function handleRevealMountedDrive() {
  const drv = activeDrive.value
  if (!drv || !drv.mounted) return
  const m = props.mounts.find((item) => item.account_id === drv.id)
  if (!m) {
    emit('notify', 'info', `当前网盘已挂载至 ${drv.letter} 盘，可直接在系统文件管理器中打开`)
    return
  }
  try {
    await api.revealMount(m.id)
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '打开挂载目录失败')
  }
}

async function copyHintCommand(cmd: string) {
  try {
    await navigator.clipboard.writeText(cmd)
    emit('notify', 'success', '修复命令已复制到剪贴板')
  } catch {
    emit('notify', 'warn', '请手动选中命令文本复制')
  }
}

// 冲突弹窗确认异步 Promise 协调器
async function promptConflictDecision(conflictPath: string, suggestedName: string) {
  conflictDialog.conflictPath = conflictPath
  conflictDialog.suggestedName = suggestedName
  conflictDialog.applyAll = false
  conflictDialog.open = true
  await nextTick()
  conflictCancelBtn.value?.focus()

  return new Promise<{ action: ConflictPolicy | 'cancel'; applyAll: boolean }>((resolve) => {
    conflictResolver = resolve
  })
}

function resolveConflictDialog(action: ConflictPolicy | 'cancel') {
  conflictDialog.open = false
  const resolver = conflictResolver
  conflictResolver = null
  resolver?.({ action, applyAll: conflictDialog.applyAll })
}

// 解析拖拽的文件与目录树（支持浏览器拖入文件夹）
interface DroppedUploadItem {
  relDir: string
  file: File
}

async function readAllDirectoryEntries(reader: FileSystemDirectoryReader): Promise<FileSystemEntry[]> {
  const out: FileSystemEntry[] = []
  const readBatch = (): Promise<FileSystemEntry[]> =>
    new Promise((resolve, reject) => reader.readEntries(resolve, reject))
  while (true) {
    const batch = await readBatch()
    if (!batch.length) break
    out.push(...batch)
  }
  return out
}

async function walkFileSystemEntry(
  fsEntry: FileSystemEntry,
  baseRelDir: string,
  dirsToCreate: Set<string>,
  uploads: DroppedUploadItem[]
) {
  if (fsEntry.isFile) {
    const file = await new Promise<File>((resolve, reject) =>
      (fsEntry as FileSystemFileEntry).file(resolve, reject)
    )
    uploads.push({ relDir: baseRelDir, file })
    return
  }
  if (fsEntry.isDirectory) {
    const subRel = baseRelDir === '/' ? `/${fsEntry.name}` : `${baseRelDir}/${fsEntry.name}`
    dirsToCreate.add(subRel)
    const children = await readAllDirectoryEntries((fsEntry as FileSystemDirectoryEntry).createReader())
    for (const child of children) {
      await walkFileSystemEntry(child, subRel, dirsToCreate, uploads)
    }
  }
}

async function ensureDirectoriesExist(drv: DriveEntityDTO, relDirs: string[]) {
  if (relDirs.length === 0) return
  const rootVFS = await resolveDriveVFSRoot(drv)
  const sorted = [...relDirs].sort((a, b) => a.length - b.length)
  for (const dirRel of sorted) {
    const segs = dirRel.split('/').filter(Boolean)
    const leaf = segs[segs.length - 1]
    if (!leaf) continue
    const parentRel = segs.length > 1 ? `/${segs.slice(0, -1).join('/')}` : '/'
    const parentVFS = joinDriveVFSPath(rootVFS, parentRel)
    try {
      await api.vfsMkdir(parentVFS, leaf)
    } catch {
      // 已存在时忽略
    }
  }
}

async function executeUploadQueue(items: DroppedUploadItem[], dirsToCreate: string[] = []) {
  const drv = activeDrive.value
  if (!drv || items.length === 0) return
  if (drv.is_temp_share || drv.read_only) {
    emit('notify', 'warn', '当前网盘为只读或临时分享模式，禁止上传')
    return
  }

  uploadProgress.active = true
  uploadProgress.done = 0
  uploadProgress.total = items.length
  uploadProgress.currentName = items[0].file.name

  let uploadedCount = 0
  let skippedCount = 0
  let rememberedPolicy: ConflictPolicy | null = null

  try {
    if (dirsToCreate.length > 0) {
      await ensureDirectoriesExist(drv, dirsToCreate)
    }

    for (const item of items) {
      uploadProgress.currentName = item.file.name
      let policy: ConflictPolicy = rememberedPolicy ?? 'ask'
      let completed = false

      while (!completed) {
        try {
          const res = await api.uploadDriveFile(drv.id, {
            dir: item.relDir,
            file: item.file,
            onConflict: policy
          })
          if (res.skipped) {
            skippedCount += 1
          } else {
            uploadedCount += 1
          }
          completed = true
        } catch (err) {
          if (err instanceof APIError && err.status === 409) {
            const conflictPath =
              typeof err.details?.conflict_path === 'string'
                ? err.details.conflict_path
                : `${item.relDir === '/' ? '' : item.relDir}/${item.file.name}`
            const suggested =
              typeof err.details?.suggested_name === 'string'
                ? err.details.suggested_name
                : `${item.file.name} (1)`
            const choice = await promptConflictDecision(conflictPath, suggested)
            if (choice.action === 'cancel') {
              emit(
                'notify',
                'info',
                `已取消后续上传（已传 ${uploadedCount} 个，跳过 ${skippedCount} 个）`
              )
              return
            }
            policy = choice.action
            if (choice.applyAll) {
              rememberedPolicy = choice.action
            }
            continue
          }
          throw err
        }
      }
      uploadProgress.done += 1
    }

    const parts: string[] = []
    if (uploadedCount > 0) parts.push(`成功上传 ${uploadedCount} 个文件`)
    if (skippedCount > 0) parts.push(`跳过 ${skippedCount} 个同名文件`)
    emit('notify', uploadedCount > 0 ? 'success' : 'info', parts.join('，') || '上传完成')
    await fetchDirectory(currentPath.value, false)
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '上传文件失败')
  } finally {
    uploadProgress.active = false
    uploadProgress.currentName = ''
  }
}

function handleDragEnter(ev: DragEvent) {
  if (!activeDrive.value || activeDrive.value.read_only || activeDrive.value.is_temp_share) return
  if (ev.dataTransfer?.types?.includes('Files')) {
    ev.preventDefault()
    workspaceDragDepth.value += 1
  }
}

function handleDragOver(ev: DragEvent) {
  if (!activeDrive.value || activeDrive.value.read_only || activeDrive.value.is_temp_share) return
  if (ev.dataTransfer?.types?.includes('Files')) {
    ev.preventDefault()
  }
}

function handleDragLeave() {
  workspaceDragDepth.value = Math.max(0, workspaceDragDepth.value - 1)
}

async function handleWorkspaceDrop(ev: DragEvent) {
  workspaceDragDepth.value = 0
  const drv = activeDrive.value
  if (!drv) return
  if (drv.is_temp_share || drv.read_only) {
    emit('notify', 'warn', '当前网盘处于只读状态，不能拖放上传')
    return
  }

  const dt = ev.dataTransfer
  if (!dt) return
  ev.preventDefault()

  const dirsToCreate = new Set<string>()
  const uploads: DroppedUploadItem[] = []
  const items = Array.from(dt.items || [])

  if (items.length > 0 && typeof items[0].webkitGetAsEntry === 'function') {
    for (const item of items) {
      if (item.kind !== 'file') continue
      const fsEntry = item.webkitGetAsEntry()
      if (fsEntry) {
        await walkFileSystemEntry(fsEntry, currentPath.value, dirsToCreate, uploads)
      }
    }
  } else {
    for (const f of Array.from(dt.files || [])) {
      uploads.push({ relDir: currentPath.value, file: f })
    }
  }

  if (uploads.length > 0) {
    await executeUploadQueue(uploads, Array.from(dirsToCreate))
  }
}

function triggerFileUploadInput() {
  fileInputEl.value?.click()
}

async function handleFileInputPicked(ev: Event) {
  const input = ev.target as HTMLInputElement
  const files = Array.from(input.files || [])
  input.value = ''
  if (files.length === 0) return
  await executeUploadQueue(
    files.map((file) => ({ relDir: currentPath.value, file })),
    []
  )
}

// 右键 / 预览触发的动作处理
async function handleMenuAction(action: ContextMenuAction, entry: DriveFileEntryDTO) {
  const drv = activeDrive.value
  if (!drv) return

  if (action === 'open') {
    navigateToPath(entry.path)
    return
  }
  if (action === 'preview') {
    openPreviewForEntry(entry)
    return
  }
  if (action === 'rename') {
    renameTarget.value = entry
    renameInput.value = entry.name
    showRenameSheet.value = true
    return
  }
  if (action === 'delete') {
    deleteSheet.entry = entry
    deleteSheet.confirmInput = ''
    deleteSheet.open = true
    await nextTick()
    deleteCancelBtn.value?.focus()
    return
  }

  let vfsPath = ''
  let rootVFS = ''
  try {
    rootVFS = await resolveDriveVFSRoot(drv)
    vfsPath = joinDriveVFSPath(rootVFS, entry.path)
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '无法解析云端路径')
    return
  }

  if (action === 'download') {
    pickerState.purpose = 'download'
    pickerState.source = 'local'
    pickerState.initialPath = ''
    pickerState.title = `选择「${entry.name}」保存位置`
    pickerState.confirmLabel = '开始下载到此目录'
    pickerState.targetEntry = entry
    pickerState.open = true
    return
  }
  if (action === 'stream_play') {
    pickerState.purpose = 'stream_play'
    pickerState.source = 'local'
    pickerState.initialPath = ''
    pickerState.title = `选择「${entry.name}」边下边播缓存目录`
    pickerState.confirmLabel = '启动边下边播'
    pickerState.targetEntry = entry
    pickerState.open = true
    return
  }
  if (action === 'external_player') {
    try {
      const res = await api.openExternalPlayer({ vfs_path: vfsPath })
      if (!res.launched && res.stream_url) {
        try {
          await navigator.clipboard.writeText(res.stream_url)
          emit('notify', 'info', `${res.message}（已复制 6 小时流地址到剪贴板）`)
        } catch {
          emit('notify', 'info', `${res.message}：${res.stream_url}`)
        }
      } else {
        emit('notify', 'success', res.message)
      }
    } catch (err) {
      emit('notify', 'error', err instanceof Error ? err.message : '唤起外部播放器失败')
    }
    return
  }
  if (action === 'push_aria2') {
    try {
      const res = await api.pushExternalRPC({ vfs_path: vfsPath, out: entry.name })
      emit('notify', 'success', `已推送「${entry.name}」至 Aria2 / Motrix (${res.endpoint})`)
    } catch (err) {
      emit('notify', 'error', err instanceof Error ? err.message : '推送 Aria2 / Motrix 失败')
    }
    return
  }
  if (action === 'copy_link') {
    const addr = props.gatewayAddr || '127.0.0.1:8730'
    const fullUrl = `http://${addr}${encodeVFSURLPath(vfsPath)}`
    try {
      await navigator.clipboard.writeText(fullUrl)
      emit('notify', 'success', '已复制本机网关直链到剪贴板')
    } catch {
      emit('notify', 'info', `网关地址：${fullUrl}`)
    }
    return
  }
  if (action === 'move') {
    pickerState.purpose = 'move'
    pickerState.source = 'vfs'
    pickerState.initialPath = rootVFS
    pickerState.title = `将「${entry.name}」移动到…`
    pickerState.confirmLabel = '移动到此处'
    pickerState.targetEntry = entry
    pickerState.open = true
    return
  }
  if (action === 'copy_to') {
    pickerState.purpose = 'copy_to'
    pickerState.source = 'vfs'
    pickerState.initialPath = '/'
    pickerState.title = `将「${entry.name}」跨盘复制到…`
    pickerState.confirmLabel = '复制到此网盘目录'
    pickerState.targetEntry = entry
    pickerState.open = true
  }
}

async function handlePickerConfirm(res: BrowserSelectedResult) {
  pickerState.open = false
  const drv = activeDrive.value
  const entry = pickerState.targetEntry
  if (!drv || !entry) return

  let vfsPath = ''
  try {
    const root = await resolveDriveVFSRoot(drv)
    vfsPath = joinDriveVFSPath(root, entry.path)
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '解析路径失败')
    return
  }

  if (pickerState.purpose === 'download') {
    const dir = res.currentPath || res.paths[0]
    if (!dir) return
    try {
      const batch = await api.createXferBatch({
        account_id: drv.id,
        direction: 'download',
        vfs_paths: [vfsPath],
        target_local_dir: dir
      })
      emit('notify', 'success', `已加入下载队列（${batch.enqueued_count} 项），正在极速传输`)
    } catch (err) {
      emit('notify', 'error', err instanceof Error ? err.message : '创建下载任务失败')
    }
    return
  }

  if (pickerState.purpose === 'stream_play') {
    const dir = res.currentPath || res.paths[0]
    if (!dir) return
    const sep = dir.includes('\\') ? '\\' : '/'
    const localFile = dir.endsWith(sep) ? `${dir}${entry.name}` : `${dir}${sep}${entry.name}`
    try {
      await api.createXferTask({
        account_id: drv.id,
        direction: 'download',
        local_path: localFile,
        vfs_path: vfsPath,
        sequential_play: true
      })
      emit('notify', 'success', `已启动「${entry.name}」边下边播，可在传输列表点击外部播放`)
      emit('navigateTransfers')
    } catch (err) {
      emit('notify', 'error', err instanceof Error ? err.message : '启动边下边播失败')
    }
    return
  }

  if (pickerState.purpose === 'move' || pickerState.purpose === 'copy_to') {
    const dstDir = res.currentPath || res.paths[0]
    if (!dstDir || dstDir === '/') {
      emit('notify', 'warn', '请选择具体网盘内的目标文件夹')
      return
    }
    let policy: ConflictPolicy = 'ask'
    while (true) {
      try {
        if (pickerState.purpose === 'move') {
          const mvRes = await api.vfsMove(vfsPath, dstDir, policy)
          emit('notify', mvRes.skipped ? 'info' : 'success', mvRes.skipped ? '已跳过同名文件' : '移动完成')
          await fetchDirectory(currentPath.value, false)
        } else {
          const cpRes = await api.vfsCopy({
            src_path: vfsPath,
            dst_dir: dstDir,
            on_conflict: policy
          })
          emit(
            'notify',
            cpRes.skipped ? 'info' : 'success',
            cpRes.skipped ? '目标目录已存在同名文件，已跳过' : `已复制到目标网盘（${formatByteSize(cpRes.bytes_copied)}）`
          )
        }
        return
      } catch (err) {
        if (err instanceof APIError && err.status === 409) {
          const conflictPath =
            typeof err.details?.conflict_path === 'string' ? err.details.conflict_path : entry.name
          const suggested =
            typeof err.details?.suggested_name === 'string'
              ? err.details.suggested_name
              : `${entry.name} (1)`
          const decision = await promptConflictDecision(conflictPath, suggested)
          if (decision.action === 'cancel') return
          policy = decision.action
          continue
        }
        emit('notify', 'error', err instanceof Error ? err.message : '操作失败')
        return
      }
    }
  }
}

async function handleCreateFolder() {
  const drv = activeDrive.value
  const name = mkdirName.value.trim()
  if (!drv || !name || opBusy.value) return
  opBusy.value = true
  try {
    const rootVFS = await resolveDriveVFSRoot(drv)
    const parentVFS = joinDriveVFSPath(rootVFS, currentPath.value)
    await api.vfsMkdir(parentVFS, name)
    showMkdirSheet.value = false
    mkdirName.value = ''
    emit('notify', 'success', `已创建文件夹「${name}」`)
    await fetchDirectory(currentPath.value, false)
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '新建文件夹失败')
  } finally {
    opBusy.value = false
  }
}

async function handleConfirmRename() {
  const drv = activeDrive.value
  const entry = renameTarget.value
  const nextName = renameInput.value.trim()
  if (!drv || !entry || !nextName || opBusy.value) return
  opBusy.value = true
  try {
    const rootVFS = await resolveDriveVFSRoot(drv)
    const targetVFS = joinDriveVFSPath(rootVFS, entry.path)
    await api.vfsRename(targetVFS, nextName)
    showRenameSheet.value = false
    emit('notify', 'success', `已重命名为「${nextName}」`)
    await fetchDirectory(currentPath.value, false)
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '重命名失败')
  } finally {
    opBusy.value = false
  }
}

async function handleEnableAllowDelete() {
  deleteSheet.enablingDelete = true
  try {
    const res = await api.setVFSSettings(true)
    allowDelete.value = res.allow_delete
    emit('notify', 'info', '已开启云端删除操作门控')
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '开启删除保护开关失败')
  } finally {
    deleteSheet.enablingDelete = false
  }
}

async function handleExecuteDelete() {
  const drv = activeDrive.value
  const entry = deleteSheet.entry
  if (!drv || !entry || opBusy.value) return
  if (deleteSheet.confirmInput.trim() !== entry.name) return
  opBusy.value = true
  try {
    const rootVFS = await resolveDriveVFSRoot(drv)
    const targetVFS = joinDriveVFSPath(rootVFS, entry.path)
    await api.vfsDelete(targetVFS, entry.name)
    deleteSheet.open = false
    emit('notify', 'info', `已从云端永久删除「${entry.name}」`)
    await fetchDirectory(currentPath.value, false)
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '删除失败')
  } finally {
    opBusy.value = false
  }
}

async function handleImportPairSubmit() {
  const raw = pairURIInput.value.trim()
  if (!raw || pairBusy.value) return
  pairBusy.value = true
  try {
    const res = await api.importPairQR(raw, pairReadOnly.value)
    showImportPairSheet.value = false
    pairURIInput.value = ''
    emit('notify', 'success', `已导入设备配对「${res.peer.label}」`)
    emit('reload')
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '导入设备配对失败')
  } finally {
    pairBusy.value = false
  }
}

// 工作区快捷键：Ctrl+F / Ctrl+1 / Ctrl+2 / Alt+← / Alt+→ / Space
function handleGlobalKeydown(ev: KeyboardEvent) {
  if (props.drives.length === 0) return

  if ((ev.ctrlKey || ev.metaKey) && ev.key.toLowerCase() === 'f') {
    ev.preventDefault()
    globalSearchRef.value?.focus()
    return
  }
  if ((ev.ctrlKey || ev.metaKey) && ev.key === '1') {
    ev.preventDefault()
    viewMode.value = 'list'
    return
  }
  if ((ev.ctrlKey || ev.metaKey) && ev.key === '2') {
    ev.preventDefault()
    viewMode.value = 'grid'
    return
  }
  if (ev.altKey && ev.key === 'ArrowLeft') {
    ev.preventDefault()
    goBack()
    return
  }
  if (ev.altKey && ev.key === 'ArrowRight') {
    ev.preventDefault()
    goForward()
    return
  }
  if (
    ev.key === ' ' &&
    !ev.defaultPrevented &&
    !ev.ctrlKey &&
    !ev.metaKey &&
    !ev.altKey &&
    !previewOpen.value &&
    !ctxMenu.open &&
    !conflictDialog.open &&
    !showMkdirSheet.value &&
    !showRenameSheet.value &&
    !deleteSheet.open &&
    !showMountHintSheet.value &&
    !pickerState.open &&
    !showImportPairSheet.value &&
    !showOpLogSheet.value
  ) {
    const activeEl = document.activeElement as HTMLElement | null
    const tag = activeEl?.tagName || ''
    if (
      tag !== 'INPUT' &&
      tag !== 'TEXTAREA' &&
      tag !== 'SELECT' &&
      tag !== 'BUTTON' &&
      tag !== 'A' &&
      !activeEl?.isContentEditable &&
      selectedPaths.value.length === 1
    ) {
      const target = filteredEntries.value.find((e) => e.path === selectedPaths.value[0])
      if (target && !target.is_dir) {
        ev.preventDefault()
        openPreviewForEntry(target)
      }
    }
  }
}

async function handleSearchJump(hit: SearchHitDTO) {
  const rawHitPath = hit.path.startsWith('/') ? hit.path : `/${hit.path}`
  const lastSlash = rawHitPath.lastIndexOf('/')
  const targetDir = hit.is_dir
    ? rawHitPath
    : lastSlash > 0
      ? rawHitPath.slice(0, lastSlash)
      : '/'
  const selectTarget = hit.is_dir ? '' : rawHitPath

  if (activeDrive.value?.id === hit.drive_id) {
    filterQuery.value = ''
    await fetchDirectory(targetDir, targetDir !== currentPath.value)
    if (selectTarget) {
      selectedPaths.value = [selectTarget]
      const matched = rawEntries.value.find((e) => e.path === selectTarget)
      if (matched && activeDrive.value) {
        emit('selectFile', { drive: activeDrive.value, entry: matched })
      }
    }
    return
  }

  pendingSearchJump.value = {
    driveId: hit.drive_id,
    dir: targetDir,
    selectPath: selectTarget
  }
  emit('selectDrive', hit.drive_id)
}

onMounted(() => window.addEventListener('keydown', handleGlobalKeydown))
onUnmounted(() => window.removeEventListener('keydown', handleGlobalKeydown))
</script>

<template>
  <!-- 一、零网盘新手引导欢迎页 -->
  <section v-if="drives.length === 0" class="rp-welcome" aria-label="欢迎添加网盘">
    <div class="rp-welcome__inner">
      <div class="rp-welcome__hero">
        <div class="rp-welcome__logo">
          <Cloud :size="30" :stroke-width="1.6" />
        </div>
        <h1 class="rp-welcome__title">添加您的第一个云端网盘</h1>
        <p class="rp-welcome__sub">
          选择常用网盘一键扫码或授权登录，所有账号统一管理，即刻浏览文件、流畅播放与离线下载。
        </p>
      </div>

      <div class="rp-welcome__grid">
        <button
          v-for="card in welcomePrimaryCards"
          :key="card.driver"
          type="button"
          class="rp-welcome__card"
          @click="emit('openAddDrive', card.driver)"
        >
          <div class="rp-welcome__card-top">
            <HardDrive :size="20" :stroke-width="1.6" class="rp-welcome__card-icon" />
            <span class="rp-welcome__card-badge">{{ card.badge }}</span>
          </div>
          <div class="rp-welcome__card-name">{{ card.name }}</div>
          <div class="rp-welcome__card-desc">{{ card.tagline }}</div>
        </button>
      </div>

      <div class="rp-welcome__extended">
        <button
          type="button"
          class="rp-btn rp-btn--ghost rp-welcome__ext-toggle"
          @click="showExtendedWelcome = !showExtendedWelcome"
        >
          <span>更多扩展网盘</span>
          <ChevronUp v-if="showExtendedWelcome" :size="16" :stroke-width="1.6" />
          <ChevronDown v-else :size="16" :stroke-width="1.6" />
        </button>

        <div v-if="showExtendedWelcome" class="rp-welcome__grid rp-welcome__grid--ext">
          <button
            v-for="card in welcomeExtendedCards"
            :key="card.driver"
            type="button"
            class="rp-welcome__card"
            @click="emit('openAddDrive', card.driver)"
          >
            <div class="rp-welcome__card-top">
              <HardDrive :size="20" :stroke-width="1.6" class="rp-welcome__card-icon" />
              <span class="rp-welcome__card-badge">{{ card.badge }}</span>
            </div>
            <div class="rp-welcome__card-name">{{ card.name }}</div>
            <div class="rp-welcome__card-desc">{{ card.tagline }}</div>
          </button>
        </div>
      </div>

      <div class="rp-welcome__pair">
        <button
          type="button"
          class="rp-btn rp-btn--secondary"
          @click="showImportPairSheet = true"
        >
          <QrCode :size="17" :stroke-width="1.6" />
          <span>从电脑扫码导入配对</span>
        </button>
      </div>
    </div>

    <RpSheet :open="showImportPairSheet" title="从电脑导入配对" @close="showImportPairSheet = false">
      <p class="rp-dw__sheet-desc">
        在已配对的电脑端 RockPan「设置 → 移动端安全配对」生成二维码或配对链接后，粘贴到下方即可接入全部共享网盘。
      </p>
      <div class="rp-dw__field">
        <label class="rp-label" for="welcome-pair-uri">配对链接或 JSON 文本</label>
        <textarea
          id="welcome-pair-uri"
          v-model="pairURIInput"
          rows="3"
          class="rp-input rp-dw__textarea"
          placeholder="粘贴 rockpan://pair?... 或扫描二维码解析文本"
        />
      </div>
      <label class="rp-dw__check-row">
        <input v-model="pairReadOnly" type="checkbox" />
        <span>以只读模式安全挂载对端网盘（推荐）</span>
      </label>
      <template #footer>
        <button type="button" class="rp-btn rp-btn--ghost" @click="showImportPairSheet = false">
          取消
        </button>
        <button
          type="button"
          class="rp-btn rp-btn--primary"
          :disabled="pairBusy || !pairURIInput.trim()"
          @click="handleImportPairSubmit"
        >
          {{ pairBusy ? '导入中…' : '确认导入配对' }}
        </button>
      </template>
    </RpSheet>
  </section>

  <!-- 二、核心文件工作区（桌面 / 平板 / 手机自适应） -->
  <section
    v-else-if="activeDrive"
    class="rp-dw"
    aria-label="网盘文件工作区"
    @dragenter="handleDragEnter"
    @dragover="handleDragOver"
    @dragleave="handleDragLeave"
    @drop="handleWorkspaceDrop"
  >
    <!-- 手机端无侧边栏时的顶部网盘切换胶囊条 -->
    <div v-if="layoutMode === 'phone'" class="rp-dw__phone-switcher">
      <div class="rp-dw__phone-pills">
        <button
          v-for="drv in drives"
          :key="drv.id"
          type="button"
          class="rp-dw__phone-pill"
          :class="{ 'rp-dw__phone-pill--active': drv.id === activeDrive.id }"
          @click="emit('selectDrive', drv.id)"
        >
          <span>{{ drv.name || drv.driver_title }}</span>
          <span v-if="drv.mounted && drv.letter" class="rp-dw__phone-letter rp-tabular">
            {{ drv.letter }}
          </span>
        </button>
      </div>
      <button
        type="button"
        class="rp-dw__icon-btn"
        aria-label="添加网盘"
        @click="emit('openAddDrive')"
      >
        <Plus :size="18" :stroke-width="1.7" />
      </button>
    </div>

    <!-- 网盘实体头栏：盘符挂载开关 + 设置 -->
    <header class="rp-dw__header">
      <div class="rp-dw__drive-meta">
        <div class="rp-dw__title-row">
          <h2 class="rp-dw__title">{{ activeDrive.name || activeDrive.driver_title }}</h2>
          <span class="rp-badge rp-badge--neutral">{{ activeDrive.driver_title }}</span>
          <span v-if="activeDrive.crypt?.enabled" class="rp-badge rp-badge--ok">
            <Lock :size="12" :stroke-width="1.8" />
            <span>{{ activeDrive.crypt.scope_prefix ? '局部保险箱' : '全盘加密' }}</span>
          </span>
          <span v-if="activeDrive.read_only" class="rp-badge rp-badge--warn">只读</span>
        </div>
        <div v-if="activeDriveQuotaText" class="rp-dw__quota rp-tabular">
          已用 {{ activeDriveQuotaText }}
        </div>
      </div>

      <div class="rp-dw__header-actions">
        <button
          v-if="effectiveMountHint?.need_fix && !activeDrive.mounted"
          type="button"
          class="rp-btn rp-btn--ghost rp-dw__hint-trigger"
          @click="showMountHintSheet = true"
        >
          <Wrench :size="15" :stroke-width="1.6" />
          <span>修复盘符挂载</span>
        </button>

        <button
          type="button"
          class="rp-btn"
          :class="activeDrive.mounted ? 'rp-btn--secondary' : 'rp-btn--primary'"
          :disabled="workspaceMountBusy"
          @click="handleToggleWorkspaceMount"
        >
          <HardDrive :size="16" :stroke-width="1.6" />
          <span class="rp-tabular">
            {{
              workspaceMountBusy
                ? '处理中…'
                : activeDrive.mounted
                  ? `已挂载 ${activeDrive.letter}（点击断开）`
                  : `挂载盘符 ${activeDrive.letter || '自动'}`
            }}
          </span>
        </button>

        <button
          v-if="layoutMode === 'desktop' && activeDrive.mounted"
          type="button"
          class="rp-dw__icon-btn"
          aria-label="在系统文件管理器打开盘符"
          title="在系统文件管理器打开"
          @click="handleRevealMountedDrive"
        >
          <ExternalLink :size="17" :stroke-width="1.6" />
        </button>

        <button
          type="button"
          class="rp-dw__icon-btn"
          aria-label="打开单盘设置"
          title="网盘设置"
          @click="emit('openDriveSettings', activeDrive.id)"
        >
          <Settings :size="18" :stroke-width="1.6" />
        </button>
      </div>
    </header>

    <!-- 工具栏：前进/后退 + 面包屑 + 搜索 + 排序 + 视图切换 + 新建/上传 -->
    <div class="rp-dw__toolbar">
      <div class="rp-dw__nav-group">
        <button
          type="button"
          class="rp-dw__icon-btn"
          :disabled="!canGoBack"
          aria-label="后退（Alt+←）"
          title="后退 (Alt+←)"
          @click="goBack"
        >
          <ArrowLeft :size="17" :stroke-width="1.6" />
        </button>
        <button
          type="button"
          class="rp-dw__icon-btn"
          :disabled="!canGoForward"
          aria-label="前进（Alt+→）"
          title="前进 (Alt+→)"
          @click="goForward"
        >
          <ArrowRight :size="17" :stroke-width="1.6" />
        </button>

        <nav class="rp-dw__breadcrumbs" aria-label="路径导航">
          <template v-for="(crumb, idx) in breadcrumbs" :key="crumb.path">
            <ChevronRight v-if="idx > 0" :size="14" :stroke-width="1.6" class="rp-dw__crumb-sep" />
            <button
              type="button"
              class="rp-dw__crumb"
              :class="{ 'rp-dw__crumb--current': idx === breadcrumbs.length - 1 }"
              @click="navigateToPath(crumb.path)"
            >
              {{ crumb.label }}
            </button>
          </template>
        </nav>

        <button
          type="button"
          class="rp-dw__icon-btn"
          :disabled="loadingFiles"
          aria-label="刷新目录"
          title="刷新当前目录"
          @click="fetchDirectory(currentPath, false)"
        >
          <RefreshCw :size="16" :stroke-width="1.6" :class="{ 'rp-dw__spin': loadingFiles }" />
        </button>
      </div>

      <div class="rp-dw__tools-group">
        <GlobalSearchBar
          ref="globalSearchRef"
          :active-drive-id="activeDrive.id"
          :active-drive-name="activeDrive.name"
          :current-path="currentPath"
          :filter-query="filterQuery"
          :crypt-enabled="Boolean(activeDrive.crypt?.enabled)"
          :in-crypt-scope="isCurrentPathInCryptScope"
          @update:filter-query="filterQuery = $event"
          @jump="handleSearchJump"
          @notify="(t, m) => emit('notify', t, m)"
        />

        <button
          type="button"
          class="rp-btn rp-btn--ghost rp-dw__tool-btn"
          @click="showOpLogSheet = true"
        >
          <History :size="16" :stroke-width="1.6" />
          <span>操作记录</span>
        </button>

        <select v-model="sortBy" class="rp-select rp-dw__sort-select" aria-label="排序字段">
          <option value="name">按名称</option>
          <option value="size">按大小</option>
          <option value="mtime">按修改时间</option>
        </select>

        <button
          type="button"
          class="rp-dw__icon-btn"
          :aria-label="sortOrder === 'asc' ? '切换为降序' : '切换为升序'"
          :title="sortOrder === 'asc' ? '当前升序，点击降序' : '当前降序，点击升序'"
          @click="toggleSortOrder"
        >
          <ArrowUp v-if="sortOrder === 'asc'" :size="16" :stroke-width="1.6" />
          <ArrowDown v-else :size="16" :stroke-width="1.6" />
        </button>

        <div class="rp-dw__view-toggle" role="group" aria-label="切换视图模式">
          <button
            type="button"
            class="rp-dw__view-btn"
            :class="{ 'rp-dw__view-btn--active': viewMode === 'list' }"
            aria-label="列表视图 (Ctrl+1)"
            title="列表视图 (Ctrl+1)"
            @click="viewMode = 'list'"
          >
            <List :size="16" :stroke-width="1.6" />
          </button>
          <button
            type="button"
            class="rp-dw__view-btn"
            :class="{ 'rp-dw__view-btn--active': viewMode === 'grid' }"
            aria-label="大图标视图 (Ctrl+2)"
            title="大图标视图 (Ctrl+2)"
            @click="viewMode = 'grid'"
          >
            <LayoutGrid :size="16" :stroke-width="1.6" />
          </button>
        </div>

        <template v-if="!activeDrive.read_only && !activeDrive.is_temp_share">
          <button
            type="button"
            class="rp-btn rp-btn--ghost rp-dw__tool-btn"
            @click="showMkdirSheet = true"
          >
            <FolderPlus :size="16" :stroke-width="1.6" />
            <span>新建文件夹</span>
          </button>
          <button
            type="button"
            class="rp-btn rp-btn--primary rp-dw__tool-btn"
            @click="triggerFileUploadInput"
          >
            <Upload :size="16" :stroke-width="1.6" />
            <span>上传</span>
          </button>
        </template>
      </div>
    </div>

    <input
      ref="fileInputEl"
      type="file"
      multiple
      class="rp-dw__hidden-input"
      @change="handleFileInputPicked"
    />

    <!-- 上传队列进度条 -->
    <div v-if="uploadProgress.active" class="rp-dw__upload-bar" role="status" aria-live="polite">
      <span>
        正在上传「{{ uploadProgress.currentName }}」
      </span>
      <span class="rp-tabular">{{ uploadProgress.done }} / {{ uploadProgress.total }}</span>
    </div>

    <!-- 万级文件固定行高虚拟滚动区 -->
    <RpVirtualFileList
      ref="virtualListRef"
      :entries="filteredEntries"
      :view-mode="viewMode"
      :selected-paths="selectedPaths"
      :loading="loadingFiles"
      :error-message="filesError"
      :has-filter-query="Boolean(filterQuery.trim())"
      :is-coarse-pointer="isCoarsePointer || layoutMode !== 'desktop'"
      @select="handleEntrySelect"
      @open="handleEntryOpen"
      @preview="openPreviewForEntry"
      @contextmenu="openEntryContextMenu"
      @retry="fetchDirectory(currentPath, false)"
      @clear-filter="filterQuery = ''"
    />

    <!-- 拖放上传高光提示层 -->
    <div v-if="isWorkspaceDragging" class="rp-dw__drop-overlay" aria-hidden="true">
      <div class="rp-dw__drop-card">
        <Upload :size="32" :stroke-width="1.6" />
        <p class="rp-dw__drop-title">松开即可上传到「{{ currentPath === '/' ? '根目录' : currentPath }}」</p>
        <p class="rp-dw__drop-sub">支持单文件或整个本地文件夹；遇到同名文件将询问处理策略。</p>
      </div>
    </div>

    <!-- 右键 / 长按上下文菜单 -->
    <RpContextMenu
      :open="ctxMenu.open"
      :x="ctxMenu.x"
      :y="ctxMenu.y"
      :entry="ctxMenu.entry"
      :read-only="activeDrive.read_only"
      :is-temp-share="activeDrive.is_temp_share"
      @close="ctxMenu.open = false"
      @action="handleMenuAction"
    />

    <!-- Space / 双击快速预览模态框 -->
    <FilePreviewModal
      :open="previewOpen"
      :drive-id="activeDrive.id"
      :entry="previewEntry"
      :has-prev="previewIndex > 0"
      :has-next="previewIndex >= 0 && previewIndex < previewCandidates.length - 1"
      @close="previewOpen = false"
      @prev="stepPreview(-1)"
      @next="stepPreview(1)"
      @download="(ent) => handleMenuAction('download', ent)"
      @play-external="(ent) => handleMenuAction('external_player', ent)"
      @stream-play="(ent) => handleMenuAction('stream_play', ent)"
      @notify="(tone, msg) => emit('notify', tone, msg)"
    />

    <!-- 目录选择器（下载保存地 / 移动目标 / 跨盘复制目标） -->
    <RpFileBrowserSheet
      :open="pickerState.open"
      :source="pickerState.source"
      mode="dir"
      :initial-path="pickerState.initialPath"
      :title="pickerState.title"
      :confirm-label="pickerState.confirmLabel"
      @close="pickerState.open = false"
      @confirm="handlePickerConfirm"
    />

    <!-- 按需 WinFsp / WebClient 轻量一步修复引导 Sheet -->
    <RpSheet
      :open="showMountHintSheet"
      :title="effectiveMountHint?.title || '本地盘符挂载环境引导'"
      @close="showMountHintSheet = false"
    >
      <p class="rp-dw__sheet-desc">
        {{
          effectiveMountHint?.summary ||
          '当前系统尚未启用 WinFsp 挂载驱动，但网页版浏览与文件传输均可正常使用。'
        }}
      </p>
      <div v-if="effectiveMountHint?.fix_powershell" class="rp-dw__cmd-box">
        <code class="rp-dw__cmd-code">{{ effectiveMountHint.fix_powershell }}</code>
        <button
          type="button"
          class="rp-btn rp-btn--secondary"
          @click="copyHintCommand(effectiveMountHint.fix_powershell)"
        >
          <Copy :size="15" :stroke-width="1.6" />
          <span>复制安装/修复命令</span>
        </button>
      </div>
      <template #footer>
        <button type="button" class="rp-btn rp-btn--ghost" @click="showMountHintSheet = false">
          暂不挂载（继续在线浏览）
        </button>
        <button
          type="button"
          class="rp-btn rp-btn--primary"
          @click="
            () => {
              showMountHintSheet = false
              void handleToggleWorkspaceMount()
            }
          "
        >
          重试挂载盘符
        </button>
      </template>
    </RpSheet>

    <!-- 同名文件冲突决策弹窗 -->
    <RpSheet
      :open="conflictDialog.open"
      title="目标位置已存在同名文件"
      @close="resolveConflictDialog('cancel')"
    >
      <p class="rp-dw__sheet-desc">
        路径 <code>{{ conflictDialog.conflictPath }}</code> 已存在同名项。请选择如何处理：
      </p>
      <label class="rp-dw__check-row">
        <input v-model="conflictDialog.applyAll" type="checkbox" />
        <span>对本次剩余所有同名冲突应用相同操作</span>
      </label>
      <template #footer>
        <button
          ref="conflictCancelBtn"
          type="button"
          class="rp-btn rp-btn--ghost"
          @click="resolveConflictDialog('cancel')"
        >
          取消
        </button>
        <button
          type="button"
          class="rp-btn rp-btn--ghost"
          @click="resolveConflictDialog('skip')"
        >
          跳过此文件
        </button>
        <button
          type="button"
          class="rp-btn rp-btn--secondary"
          @click="resolveConflictDialog('rename')"
        >
          自动重命名 ({{ conflictDialog.suggestedName }})
        </button>
        <button
          type="button"
          class="rp-btn rp-btn--danger-solid"
          @click="resolveConflictDialog('overwrite')"
        >
          覆盖现有文件
        </button>
      </template>
    </RpSheet>

    <!-- 新建文件夹弹窗 -->
    <RpSheet :open="showMkdirSheet" title="新建云端文件夹" @close="showMkdirSheet = false">
      <div class="rp-dw__field">
        <label class="rp-label" for="mkdir-name">文件夹名称</label>
        <input
          id="mkdir-name"
          v-model="mkdirName"
          class="rp-input"
          type="text"
          placeholder="例如 工作归档"
          @keydown.enter="handleCreateFolder"
        />
      </div>
      <template #footer>
        <button type="button" class="rp-btn rp-btn--ghost" @click="showMkdirSheet = false">
          取消
        </button>
        <button
          type="button"
          class="rp-btn rp-btn--primary"
          :disabled="opBusy || !mkdirName.trim()"
          @click="handleCreateFolder"
        >
          {{ opBusy ? '创建中…' : '创建文件夹' }}
        </button>
      </template>
    </RpSheet>

    <!-- 重命名弹窗 -->
    <RpSheet :open="showRenameSheet" title="重命名" @close="showRenameSheet = false">
      <div class="rp-dw__field">
        <label class="rp-label" for="rename-input">新名称</label>
        <input
          id="rename-input"
          v-model="renameInput"
          class="rp-input"
          type="text"
          @keydown.enter="handleConfirmRename"
        />
      </div>
      <template #footer>
        <button type="button" class="rp-btn rp-btn--ghost" @click="showRenameSheet = false">
          取消
        </button>
        <button
          type="button"
          class="rp-btn rp-btn--primary"
          :disabled="opBusy || !renameInput.trim()"
          @click="handleConfirmRename"
        >
          {{ opBusy ? '提交中…' : '应用重命名' }}
        </button>
      </template>
    </RpSheet>

    <!-- 安全删除二次确认弹窗（默认焦点落在取消，显式使用「永久删除」） -->
    <RpSheet :open="deleteSheet.open" title="确认永久删除云端文件" @close="deleteSheet.open = false">
      <template v-if="deleteSheet.entry">
        <div v-if="!allowDelete" class="rp-dw__warn-box">
          <ShieldAlert :size="17" :stroke-width="1.6" />
          <div class="rp-dw__warn-body">
            <span>全局「云端删除保护开关」当前已关闭（防误删机制）。如需继续删除，可点击下方按钮临时允许删除：</span>
            <button
              type="button"
              class="rp-btn rp-btn--secondary"
              :disabled="deleteSheet.enablingDelete"
              @click="handleEnableAllowDelete"
            >
              {{ deleteSheet.enablingDelete ? '开启中…' : '允许本次安全删除' }}
            </button>
          </div>
        </div>
        <p class="rp-dw__sheet-desc">
          删除后将不可恢复。请在下方准确输入条目名称「<strong>{{ deleteSheet.entry.name }}</strong>」确认：
        </p>
        <div class="rp-dw__field">
          <label class="rp-label" for="del-confirm-name">输入名称以解锁删除</label>
          <input
            id="del-confirm-name"
            v-model="deleteSheet.confirmInput"
            class="rp-input"
            type="text"
            :placeholder="deleteSheet.entry.name"
          />
        </div>
      </template>
      <template #footer>
        <button
          ref="deleteCancelBtn"
          type="button"
          class="rp-btn rp-btn--ghost"
          :disabled="opBusy"
          @click="deleteSheet.open = false"
        >
          取消
        </button>
        <button
          type="button"
          class="rp-btn rp-btn--danger-solid"
          :disabled="
            opBusy ||
            !allowDelete ||
            !deleteSheet.entry ||
            deleteSheet.confirmInput.trim() !== deleteSheet.entry.name
          "
          @click="handleExecuteDelete"
        >
          {{ opBusy ? '删除中…' : '永久删除' }}
        </button>
      </template>
    </RpSheet>

    <OpLogSheet
      :open="showOpLogSheet"
      @close="showOpLogSheet = false"
      @retried="fetchDirectory(currentPath, false)"
      @notify="(t, m) => emit('notify', t, m)"
    />
  </section>
</template>

<style scoped>
/* 欢迎页样式 */
.rp-welcome {
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  min-height: 100%;
  padding: var(--space-4) 0;
}

.rp-welcome__inner {
  width: 100%;
  max-width: 54rem;
  display: flex;
  flex-direction: column;
  gap: var(--space-6);
}

.rp-welcome__hero {
  text-align: center;
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: var(--space-2);
}

.rp-welcome__logo {
  width: 3.75rem;
  height: 3.75rem;
  border-radius: var(--radius-lg);
  background-color: var(--color-accent-tint);
  color: var(--color-accent-text);
  display: flex;
  align-items: center;
  justify-content: center;
}

.rp-welcome__title {
  margin: 0;
  font-size: var(--text-title-1);
  font-weight: 700;
  color: var(--color-label-primary);
}

.rp-welcome__sub {
  margin: 0;
  max-width: 34rem;
  font-size: var(--text-subheadline);
  color: var(--color-label-secondary);
}

.rp-welcome__grid {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(12.5rem, 1fr));
  gap: var(--space-3);
}

.rp-welcome__grid--ext {
  margin-top: var(--space-3);
}

.rp-welcome__card {
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  gap: var(--space-2);
  padding: var(--space-4);
  border-radius: var(--radius-md);
  border: 1px solid var(--color-separator);
  background-color: var(--color-bg-tertiary);
  box-shadow: var(--shadow-card);
  text-align: left;
  cursor: pointer;
  transition: transform var(--dur-fast) var(--ease-press),
    border-color var(--dur-fast) var(--ease-press);
}

.rp-welcome__card:hover {
  border-color: var(--color-accent);
  transform: translateY(-0.0625rem);
}

.rp-welcome__card-top {
  width: 100%;
  display: flex;
  align-items: center;
  justify-content: space-between;
}

.rp-welcome__card-icon {
  color: var(--color-accent-text);
}

.rp-welcome__card-badge {
  padding: 0.0625rem var(--space-2);
  border-radius: var(--radius-pill);
  background-color: var(--color-accent-tint);
  color: var(--color-accent-text);
  font-size: var(--text-caption);
  font-weight: 600;
}

.rp-welcome__card-name {
  font-size: var(--text-headline);
  font-weight: 700;
  color: var(--color-label-primary);
}

.rp-welcome__card-desc {
  font-size: var(--text-footnote);
  color: var(--color-label-secondary);
}

.rp-welcome__extended {
  display: flex;
  flex-direction: column;
  align-items: center;
}

.rp-welcome__ext-toggle {
  min-width: 12rem;
}

.rp-welcome__pair {
  display: flex;
  justify-content: center;
}

/* 工作区主体样式 */
.rp-dw {
  position: relative;
  display: flex;
  flex-direction: column;
  gap: var(--space-3);
  height: 100%;
  min-height: calc(100vh - 8.5rem);
}

.rp-dw__phone-switcher {
  display: flex;
  align-items: center;
  gap: var(--space-2);
}

.rp-dw__phone-pills {
  flex: 1;
  min-width: 0;
  display: flex;
  gap: var(--space-2);
  overflow-x: auto;
  padding: var(--space-1) 0;
}

.rp-dw__phone-pill {
  display: inline-flex;
  align-items: center;
  gap: var(--space-1);
  min-height: 2.375rem;
  padding: 0 var(--space-3);
  border-radius: var(--radius-pill);
  border: 1px solid var(--color-separator);
  background-color: var(--color-bg-tertiary);
  color: var(--color-label-primary);
  font-size: var(--text-footnote);
  font-weight: 600;
  white-space: nowrap;
  cursor: pointer;
}

.rp-dw__phone-pill--active {
  background-color: var(--color-accent);
  border-color: var(--color-accent);
  color: var(--color-accent-contrast);
}

.rp-dw__phone-letter {
  opacity: 0.85;
}

.rp-dw__header {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-3);
  padding: var(--space-3) var(--space-4);
  border-radius: var(--radius-md);
  border: 1px solid var(--color-separator);
  background-color: var(--color-bg-tertiary);
  box-shadow: var(--shadow-card);
}

.rp-dw__drive-meta {
  display: flex;
  flex-direction: column;
  gap: var(--space-1);
  min-width: 0;
}

.rp-dw__title-row {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--space-2);
}

.rp-dw__title {
  margin: 0;
  font-size: var(--text-title-2);
  font-weight: 700;
  color: var(--color-label-primary);
}

.rp-dw__quota {
  font-size: var(--text-caption);
  color: var(--color-label-secondary);
}

.rp-dw__header-actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--space-2);
}

.rp-dw__hint-trigger {
  color: var(--color-orange-text);
}

.rp-dw__toolbar {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-2);
}

.rp-dw__nav-group {
  display: flex;
  align-items: center;
  gap: var(--space-1);
  min-width: 0;
  flex: 1 1 18rem;
}

.rp-dw__breadcrumbs {
  flex: 1;
  min-width: 0;
  display: flex;
  align-items: center;
  overflow-x: auto;
  padding: var(--space-1) var(--space-2);
  border-radius: var(--radius-sm);
  background-color: var(--color-bg-tertiary);
  border: 1px solid var(--color-separator);
}

.rp-dw__crumb-sep {
  color: var(--color-label-group);
  flex-shrink: 0;
}

.rp-dw__crumb {
  border: none;
  background: transparent;
  color: var(--color-label-secondary);
  font-size: var(--text-footnote);
  font-weight: 500;
  padding: 0.125rem var(--space-1);
  border-radius: var(--radius-xs);
  white-space: nowrap;
  cursor: pointer;
}

.rp-dw__crumb:hover {
  color: var(--color-label-primary);
}

.rp-dw__crumb--current {
  color: var(--color-label-primary);
  font-weight: 700;
}

.rp-dw__tools-group {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--space-2);
}

.rp-dw__sort-select {
  width: auto;
  min-height: 2.375rem;
  font-size: var(--text-footnote);
}

.rp-dw__view-toggle {
  display: inline-flex;
  padding: 0.125rem;
  border-radius: var(--radius-sm);
  background-color: var(--color-segment-bg);
}

.rp-dw__view-btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  min-width: 2.25rem;
  min-height: 2.125rem;
  border: none;
  border-radius: var(--radius-xs);
  background: transparent;
  color: var(--color-label-secondary);
  cursor: pointer;
}

.rp-dw__view-btn--active {
  background-color: var(--color-segment-active);
  color: var(--color-label-primary);
  box-shadow: var(--shadow-card);
}

.rp-dw__tool-btn {
  min-height: 2.375rem;
  padding: 0 var(--space-3);
  font-size: var(--text-footnote);
}

.rp-dw__icon-btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  min-width: 2.375rem;
  min-height: 2.375rem;
  border: 1px solid transparent;
  border-radius: var(--radius-xs);
  background-color: transparent;
  color: var(--color-label-secondary);
  cursor: pointer;
  flex-shrink: 0;
}

.rp-dw__icon-btn:hover:not(:disabled) {
  background-color: var(--color-bg-tertiary);
  color: var(--color-label-primary);
  border-color: var(--color-separator);
}

.rp-dw__icon-btn:disabled {
  opacity: 0.35;
  cursor: not-allowed;
}

.rp-dw__spin {
  animation: rp-dw-rotate 1s linear infinite;
}

@keyframes rp-dw-rotate {
  from {
    transform: rotate(0deg);
  }
  to {
    transform: rotate(360deg);
  }
}

.rp-dw__hidden-input {
  display: none;
}

.rp-dw__upload-bar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: var(--space-2) var(--space-3);
  border-radius: var(--radius-sm);
  background-color: var(--color-accent-tint);
  color: var(--color-accent-text);
  font-size: var(--text-footnote);
  font-weight: 600;
}

.rp-dw__drop-overlay {
  position: absolute;
  inset: 0;
  z-index: 25;
  display: flex;
  align-items: center;
  justify-content: center;
  padding: var(--space-6);
  border-radius: var(--radius-md);
  border: 2px dashed var(--color-accent);
  background-color: var(--color-material-glass);
  pointer-events: none;
}

.rp-dw__drop-card {
  display: flex;
  flex-direction: column;
  align-items: center;
  text-align: center;
  gap: var(--space-2);
  color: var(--color-accent-text);
}

.rp-dw__drop-title {
  margin: 0;
  font-size: var(--text-headline);
  font-weight: 700;
  color: var(--color-label-primary);
}

.rp-dw__drop-sub {
  margin: 0;
  font-size: var(--text-footnote);
  color: var(--color-label-secondary);
}

.rp-dw__sheet-desc {
  margin: 0;
  font-size: var(--text-body);
  color: var(--color-label-secondary);
  line-height: 1.5;
}

.rp-dw__field {
  display: flex;
  flex-direction: column;
  gap: var(--space-1);
}

.rp-dw__textarea {
  padding: var(--space-2) var(--space-3);
  min-height: 5.5rem;
  resize: vertical;
}

.rp-dw__check-row {
  display: flex;
  align-items: center;
  gap: var(--space-2);
  font-size: var(--text-subheadline);
  color: var(--color-label-primary);
  cursor: pointer;
}

.rp-dw__cmd-box {
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
  padding: var(--space-3);
  border-radius: var(--radius-sm);
  background-color: var(--color-bg-secondary);
  border: 1px solid var(--color-separator);
}

.rp-dw__cmd-code {
  font-family: var(--font-mono);
  font-size: var(--text-caption);
  color: var(--color-label-primary);
  word-break: break-all;
}

.rp-dw__warn-box {
  display: flex;
  align-items: flex-start;
  gap: var(--space-2);
  padding: var(--space-3);
  border-radius: var(--radius-sm);
  background-color: var(--color-orange-tint);
  color: var(--color-orange-text);
  font-size: var(--text-footnote);
}

.rp-dw__warn-body {
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  gap: var(--space-2);
  color: var(--color-label-primary);
}
</style>
