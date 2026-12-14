<script setup lang="ts">
import { computed, nextTick, onMounted, onUnmounted, reactive, ref, watch } from 'vue'
import {
  ArrowDown,
  ArrowLeft,
  ArrowRight,
  ArrowUp,
  CheckCheck,
  ChevronDown,
  ChevronRight,
  ChevronUp,
  ClipboardPaste,
  Cloud,
  Copy,
  CornerLeftUp,
  Download,
  Edit3,
  ExternalLink,
  FilePlus,
  FolderInput,
  FolderPlus,
  HardDrive,
  History,
  Info,
  LayoutGrid,
  List,
  ListChecks,
  Lock,
  Menu,
  Plus,
  QrCode,
  RefreshCw,
  Scissors,
  Settings,
  ShieldAlert,
  Square,
  Trash2,
  Upload,
  Wrench
} from 'lucide-vue-next'
import {
  api,
  APIError,
  encodeVFSURLPath,
  formatByteSize,
  requestJSON,
  type ConflictPolicy,
  type DriveConnectCatalogResponse,
  type DriveEntityDTO,
  type DriveFileEntryDTO,
  type DrivePermissionsDTO,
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
import RpVirtualFileList, { type InternalDragPayload } from '../components/RpVirtualFileList.vue'

const ROCKPAN_DRAG_MIME = 'application/x-rockpan-entries'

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
    appVersion?: string
  }>(),
  {
    mountIssueHint: null,
    loadingDrives: false,
    appVersion: 'v2.2.3'
  }
)

const emit = defineEmits<{
  selectDrive: [driveId: string]
  openAddDrive: [driver?: string]
  openDriveSettings: [driveId: string]
  openDrawer: []
  reload: []
  selectFile: [payload: { drive: DriveEntityDTO; entry: DriveFileEntryDTO } | null]
  openProperties: [payload: { drive: DriveEntityDTO; entry: DriveFileEntryDTO }]
  internalDragChange: [payload: InternalDragPayload | null]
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
const parentPath = ref('/')
const breadcrumbs = ref<Array<{ label: string; path: string }>>([])
const rawEntries = ref<DriveFileEntryDTO[]>([])
const selectedPaths = ref<string[]>([])
const loadingFiles = ref(false)
const filesError = ref('')
const allowDelete = ref(false)
const workspaceMountBusy = ref(false)
let dirFetchSeq = 0

// 可编辑路径地址栏 & 面包屑拖拽高亮
const addressEditing = ref(false)
const addressInput = ref('/')
const addressInputEl = ref<HTMLInputElement | null>(null)
const hoverCrumbPath = ref('')
const hoverCrumbForbidden = ref(false)

// 云端剪贴板 & 应用内拖拽态
interface CloudClipboardState {
  mode: 'copy' | 'cut'
  driveId: string
  paths: string[]
  names: string[]
}
const clipboard = ref<CloudClipboardState | null>(null)
const internalDrag = ref<InternalDragPayload | null>(null)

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

// 右键菜单（支持单条目 / 多选 / 空白画布）
const ctxMenu = reactive<{
  open: boolean
  x: number
  y: number
  mode: 'entry' | 'multi' | 'blank'
  entry: DriveFileEntryDTO | null
}>({
  open: false,
  x: 0,
  y: 0,
  mode: 'entry',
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

// 新建文件夹 / 新建空白文件 / 重命名 / 安全删除弹窗
const showMkdirSheet = ref(false)
const mkdirName = ref('')
const mkdirInputEl = ref<HTMLInputElement | null>(null)
const showNewFileSheet = ref(false)
const newFileName = ref('')
const newFileInputEl = ref<HTMLInputElement | null>(null)
const opBusy = ref(false)

const showRenameSheet = ref(false)
const renameTarget = ref<DriveFileEntryDTO | null>(null)
const renameInput = ref('')
const renameInputEl = ref<HTMLInputElement | null>(null)

const deleteSheet = reactive<{
  open: boolean
  entries: DriveFileEntryDTO[]
  confirmInput: string
  enablingDelete: boolean
}>({
  open: false,
  entries: [],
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
  targetEntries: DriveFileEntryDTO[]
}>({
  open: false,
  purpose: 'download',
  source: 'local',
  initialPath: '',
  title: '',
  confirmLabel: '',
  targetEntry: null,
  targetEntries: []
})

const activeDrive = computed<DriveEntityDTO | null>(() => {
  if (props.drives.length === 0) return null
  return props.drives.find((d) => d.id === props.selectedDriveId) ?? props.drives[0]
})

const filesMountMeta = ref<{ driveId: string; mounted: boolean; letter: string } | null>(null)

function isDriveUnavailable(d: DriveEntityDTO): boolean {
  const st = (d.status || '').toLowerCase()
  const disconnected =
    st === 'need_relogin' ||
    st === 'error' ||
    st === 'disabled' ||
    st === 'offline' ||
    st === 'disconnected'
  return !d.mounted || disconnected
}

const activeMountRoot = computed<{ label: string; isWindowsDrive: boolean; prefix: string }>(() => {
  const drv = activeDrive.value
  const freshMeta = filesMountMeta.value && filesMountMeta.value.driveId === drv?.id ? filesMountMeta.value : null
  const isMounted = Boolean(drv?.mounted || freshMeta?.mounted)
  const rawLetter = (
    (drv?.mounted && drv?.letter ? drv.letter : '') ||
    (freshMeta?.mounted && freshMeta?.letter ? freshMeta.letter : '') ||
    (drv?.letter || '')
  ).trim()
  if (isMounted && rawLetter) {
    const clean = rawLetter.replace(/[\\/]+$/, '')
    if (/^[A-Za-z]:$/.test(clean)) {
      const upper = clean.toUpperCase()
      return { label: `${upper}\\`, isWindowsDrive: true, prefix: upper }
    }
    if (clean.startsWith('/')) {
      return { label: clean, isWindowsDrive: false, prefix: clean }
    }
  }
  const bc0 = breadcrumbs.value[0]
  if (bc0?.path === '/' && bc0.label) {
    const cleanBc = bc0.label.trim().replace(/[\\/]+$/, '')
    if (/^[A-Za-z]:$/.test(cleanBc)) {
      const upper = cleanBc.toUpperCase()
      return { label: `${upper}\\`, isWindowsDrive: true, prefix: upper }
    }
    if (cleanBc.startsWith('/') && cleanBc.length > 1) {
      return { label: cleanBc, isWindowsDrive: false, prefix: cleanBc }
    }
  }
  return { label: '/', isWindowsDrive: false, prefix: '' }
})

function formatAddressPath(relPath: string): string {
  const norm = relPath && relPath.startsWith('/') ? relPath : `/${relPath || ''}`
  const clean = norm === '/' ? '/' : norm.replace(/\/+$/, '') || '/'
  const root = activeMountRoot.value
  if (root.isWindowsDrive) {
    return clean === '/' ? root.label : `${root.prefix}${clean.replace(/\//g, '\\')}`
  }
  if (root.prefix) {
    return clean === '/' ? root.prefix : `${root.prefix}${clean}`
  }
  return clean
}

const displayBreadcrumbs = computed(() => {
  const rootLabel = activeMountRoot.value.label
  const raw = breadcrumbs.value
  if (!raw || raw.length === 0) {
    return [{ label: rootLabel, path: '/' }]
  }
  return raw.map((item, idx) =>
    idx === 0 && item.path === '/' ? { ...item, label: rootLabel } : item
  )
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
const canGoUp = computed(() => currentPath.value !== '/')

const drivePerms = computed<DrivePermissionsDTO | null>(() => activeDrive.value?.permissions ?? null)
const isHardReadOnly = computed(() =>
  Boolean(
    !activeDrive.value ||
      activeDrive.value.read_only ||
      activeDrive.value.is_temp_share ||
      drivePerms.value?.read_only_reason
  )
)

const canMkdir = computed(() => !isHardReadOnly.value && (drivePerms.value?.can_mkdir ?? true))
const canCreateFile = computed(() => !isHardReadOnly.value && (drivePerms.value?.can_create_file ?? true))
const canUpload = computed(() => !isHardReadOnly.value && (drivePerms.value?.can_upload ?? true))
const canRename = computed(() => !isHardReadOnly.value && (drivePerms.value?.can_rename ?? true))
const canMove = computed(() => !isHardReadOnly.value && (drivePerms.value?.can_move ?? true))
const canCopyHere = computed(
  () => !isHardReadOnly.value && ((drivePerms.value?.can_upload ?? true) || (drivePerms.value?.can_mkdir ?? true))
)
const canDeleteEntry = computed(() => {
  if (isHardReadOnly.value) return false
  const p = drivePerms.value
  if (!p) return true
  return p.delete_gate_enabled ? p.can_delete : true
})

function disabledReasonFor(op: 'mkdir' | 'create_file' | 'upload' | 'rename' | 'move' | 'delete' | 'paste'): string {
  const drv = activeDrive.value
  if (!drv) return '请先选择网盘'
  if (drv.is_temp_share) return '临时分享挂载仅支持只读浏览，无法新建、编辑或删除'
  if (drivePerms.value?.read_only_reason) return drivePerms.value.read_only_reason
  if (drv.read_only) return '当前网盘已启用只读模式，可在网盘设置关闭后修改'
  switch (op) {
    case 'mkdir':
      return '当前网盘不支持新建文件夹'
    case 'create_file':
      return '当前网盘不支持新建空白文件'
    case 'upload':
    case 'paste':
      return '当前网盘不支持写入文件'
    case 'rename':
      return '当前网盘不支持重命名'
    case 'move':
      return '当前网盘不支持移动操作'
    case 'delete':
      return '当前网盘驱动不支持删除操作'
  }
}

const selectedEntries = computed(() => {
  const s = new Set(selectedPaths.value)
  return filteredEntries.value.filter((e) => s.has(e.path))
})

const allVisibleSelected = computed(
  () =>
    filteredEntries.value.length > 0 &&
    selectedEntries.value.length === filteredEntries.value.length
)

const selectedFileTotalBytes = computed(() =>
  selectedEntries.value.reduce((acc, e) => acc + (e.is_dir ? 0 : Math.max(0, e.size)), 0)
)

const activeCutPaths = computed(() => {
  if (
    clipboard.value &&
    clipboard.value.mode === 'cut' &&
    clipboard.value.driveId === activeDrive.value?.id
  ) {
    return clipboard.value.paths
  }
  return []
})

const deleteConfirmExpected = computed(() => {
  if (deleteSheet.entries.length === 1) {
    return deleteSheet.entries[0].name
  }
  return '删除'
})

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

  const seq = ++dirFetchSeq
  loadingFiles.value = true
  filesError.value = ''
  selectedPaths.value = []
  addressEditing.value = false
  emit('selectFile', null)

  try {
    const res = await api.listDriveFiles(drv.id, {
      path: targetPath,
      sort_by: sortBy.value,
      order: sortOrder.value
    })
    if (seq !== dirFetchSeq || activeDrive.value?.id !== drv.id) return
    currentPath.value = res.path || '/'
    parentPath.value = res.parent_path || '/'
    if (typeof res.mounted === 'boolean') {
      const liveLetter = (res.letter || '').trim()
      filesMountMeta.value = { driveId: drv.id, mounted: res.mounted, letter: liveLetter }
      if (res.mounted !== drv.mounted || (liveLetter && liveLetter !== (drv.letter || '').trim())) {
        emit('reload')
      }
    }
    breadcrumbs.value = res.breadcrumbs ?? [{ label: activeMountRoot.value.label, path: '/' }]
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
    if (seq !== dirFetchSeq) return
    filesError.value = err instanceof Error ? err.message : '读取云端目录失败'
  } finally {
    if (seq === dirFetchSeq) {
      loadingFiles.value = false
    }
  }
}

watch(
  () => activeDrive.value?.id,
  (nextId, prevId) => {
    if (!nextId) {
      filesMountMeta.value = null
      rawEntries.value = []
      breadcrumbs.value = []
      selectedPaths.value = []
      return
    }
    if (nextId !== prevId) {
      filesMountMeta.value = null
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

function goUp() {
  if (!canGoUp.value) return
  const norm = currentPath.value.replace(/\/+$/, '')
  const idx = norm.lastIndexOf('/')
  const up = idx > 0 ? norm.slice(0, idx) : '/'
  navigateToPath(up || parentPath.value || '/')
}

function enterAddressEdit() {
  if (!activeDrive.value) return
  addressInput.value = formatAddressPath(currentPath.value || '/')
  addressEditing.value = true
  void nextTick(() => {
    addressInputEl.value?.focus()
    addressInputEl.value?.select()
  })
}

function cancelAddressEdit() {
  addressEditing.value = false
}

function commitAddressEdit() {
  if (!addressEditing.value) return
  let raw = addressInput.value.trim().replace(/\\/g, '/')
  if (!raw) {
    addressEditing.value = false
    return
  }
  const root = activeMountRoot.value
  const winDriveMatch = /^([A-Za-z]:)(\/.*)?$/.exec(raw)
  if (winDriveMatch) {
    const typedLetter = winDriveMatch[1].toUpperCase()
    if (root.isWindowsDrive && typedLetter === root.prefix) {
      raw = winDriveMatch[2] || '/'
    } else {
      emit(
        'notify',
        'warn',
        root.isWindowsDrive
          ? `当前网盘挂载路径为 ${root.label}，请输入 ${root.label} 或 / 开头的路径`
          : '当前网盘未挂载本地盘符，请输入以 / 开头的云端目录路径'
      )
      return
    }
  } else if (root.prefix && !root.isWindowsDrive) {
    if (raw === root.prefix) {
      raw = '/'
    } else if (raw.startsWith(`${root.prefix}/`)) {
      raw = raw.slice(root.prefix.length) || '/'
    }
  }
  const rawSegs = raw.split('/').filter(Boolean)
  if (rawSegs.some((s) => s === '..')) {
    emit('notify', 'warn', '路径不能包含越界上级目录符号 (..)')
    return
  }
  const cleanSegs = rawSegs.filter((s) => s !== '.')
  const normalized = cleanSegs.length === 0 ? '/' : `/${cleanSegs.join('/')}`
  addressEditing.value = false
  navigateToPath(normalized)
}

function handleAddressBarBackgroundClick(ev: MouseEvent) {
  if (addressEditing.value) return
  const target = ev.target as HTMLElement | null
  if (target?.closest('button, input')) return
  enterAddressEdit()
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
    const single = list.find((e) => e.path === selectedPaths.value[0]) ?? payload.entry
    emit('selectFile', { drive: drv, entry: single })
  } else {
    emit('selectFile', null)
  }
}

function handleEntrySelectSet(paths: string[]) {
  selectedPaths.value = paths
  const drv = activeDrive.value
  if (drv && paths.length === 1) {
    const single = filteredEntries.value.find((e) => e.path === paths[0])
    if (single) {
      emit('selectFile', { drive: drv, entry: single })
      return
    }
  }
  emit('selectFile', null)
}

function handleClearSelection() {
  if (selectedPaths.value.length === 0) return
  selectedPaths.value = []
  emit('selectFile', null)
}

function handleToggleItem(entry: DriveFileEntryDTO) {
  handleEntrySelect({ entry, multi: true, range: false })
}

function handleSelectAll() {
  if (filteredEntries.value.length === 0) return
  handleEntrySelectSet(filteredEntries.value.map((e) => e.path))
}

function handleToggleSelectAll() {
  if (allVisibleSelected.value) {
    handleClearSelection()
  } else {
    handleSelectAll()
  }
}

function handleInvertSelection() {
  if (filteredEntries.value.length === 0) return
  const cur = new Set(selectedPaths.value)
  const next = filteredEntries.value.filter((e) => !cur.has(e.path)).map((e) => e.path)
  handleEntrySelectSet(next)
}

function openDownloadForSelected() {
  if (selectedEntries.value.length === 0) return
  void handleMenuAction('download', selectedEntries.value[0])
}

function openMoveForSelected() {
  if (selectedEntries.value.length === 0) return
  void handleMenuAction('move', selectedEntries.value[0])
}

function openPropertiesForEntry(preferred?: DriveFileEntryDTO | null) {
  const drv = activeDrive.value
  if (!drv) return
  let target = preferred ?? null
  if (!target && selectedEntries.value.length > 0) {
    target = selectedEntries.value[0]
  }
  if (!target) {
    const rel = currentPath.value || '/'
    const leaf =
      rel === '/'
        ? drv.volume_name || drv.name || '根目录'
        : rel.split('/').filter(Boolean).pop() || rel
    target = {
      name: leaf,
      path: rel,
      size: 0,
      mod_time: 0,
      is_dir: true,
      category: 'folder',
      in_crypt_scope: isCurrentPathInCryptScope.value
    }
  }
  emit('openProperties', { drive: drv, entry: target })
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
  ctxMenu.mode = selectedPaths.value.length > 1 ? 'multi' : 'entry'
  ctxMenu.x = payload.x
  ctxMenu.y = payload.y
  ctxMenu.open = true
}

function openBlankContextMenu(payload: { x: number; y: number }) {
  ctxMenu.entry = null
  ctxMenu.mode = 'blank'
  ctxMenu.x = payload.x
  ctxMenu.y = payload.y
  ctxMenu.open = true
}

function openMkdirModal() {
  if (!canMkdir.value) {
    emit('notify', 'warn', disabledReasonFor('mkdir'))
    return
  }
  mkdirName.value = ''
  showMkdirSheet.value = true
  void nextTick(() => mkdirInputEl.value?.focus())
}

function openNewFileModal() {
  if (!canCreateFile.value) {
    emit('notify', 'warn', disabledReasonFor('create_file'))
    return
  }
  newFileName.value = ''
  showNewFileSheet.value = true
  void nextTick(() => newFileInputEl.value?.focus())
}

function openRenameForSelected() {
  if (selectedEntries.value.length !== 1) return
  if (!canRename.value) {
    emit('notify', 'warn', disabledReasonFor('rename'))
    return
  }
  renameTarget.value = selectedEntries.value[0]
  renameInput.value = selectedEntries.value[0].name
  showRenameSheet.value = true
  void nextTick(() => {
    renameInputEl.value?.focus()
    renameInputEl.value?.select()
  })
}

async function openDeleteForEntries(entries: DriveFileEntryDTO[]) {
  if (entries.length === 0) return
  if (isHardReadOnly.value || !canDeleteEntry.value) {
    emit('notify', 'warn', disabledReasonFor('delete'))
    return
  }
  deleteSheet.entries = entries
  deleteSheet.confirmInput = ''
  deleteSheet.open = true
  await nextTick()
  deleteCancelBtn.value?.focus()
}

function copySelectionToClipboard() {
  const drv = activeDrive.value
  if (!drv || selectedEntries.value.length === 0) return
  clipboard.value = {
    mode: 'copy',
    driveId: drv.id,
    paths: selectedEntries.value.map((e) => e.path),
    names: selectedEntries.value.map((e) => e.name)
  }
  emit('notify', 'info', `已复制 ${clipboard.value.paths.length} 个项目（Ctrl+V 可粘贴）`)
}

function cutSelectionToClipboard() {
  const drv = activeDrive.value
  if (!drv || selectedEntries.value.length === 0) return
  if (!canMove.value) {
    emit('notify', 'warn', disabledReasonFor('move'))
    return
  }
  clipboard.value = {
    mode: 'cut',
    driveId: drv.id,
    paths: selectedEntries.value.map((e) => e.path),
    names: selectedEntries.value.map((e) => e.name)
  }
  emit('notify', 'info', `已剪切 ${clipboard.value.paths.length} 个项目（Ctrl+V 移动至目标位置）`)
}

function handleDragStartEntries(payload: InternalDragPayload) {
  internalDrag.value = payload
  emit('internalDragChange', payload)
}

function handleDragEndEntries() {
  internalDrag.value = null
  hoverCrumbPath.value = ''
  hoverCrumbForbidden.value = false
  emit('internalDragChange', null)
}

function parentRelDir(p: string): string {
  const clean = p.replace(/\/+$/, '') || '/'
  if (clean === '/') return '/'
  const idx = clean.lastIndexOf('/')
  return idx > 0 ? clean.slice(0, idx) : '/'
}

function leafNameOf(p: string): string {
  const clean = p.replace(/\/+$/, '')
  const idx = clean.lastIndexOf('/')
  return idx >= 0 ? clean.slice(idx + 1) : clean
}

function isInternalDragEvent(ev: DragEvent): boolean {
  const types = Array.from(ev.dataTransfer?.types || [])
  return types.includes(ROCKPAN_DRAG_MIME) || internalDrag.value !== null
}

function parseInternalDragPayload(dt: DataTransfer | null): InternalDragPayload | null {
  if (dt) {
    const raw = dt.getData(ROCKPAN_DRAG_MIME)
    if (raw) {
      try {
        const parsed = JSON.parse(raw) as InternalDragPayload
        if (parsed && Array.isArray(parsed.paths) && parsed.paths.length > 0) {
          return parsed
        }
      } catch {
        // ignore
      }
    }
  }
  return internalDrag.value
}

function checkCrumbDropValidity(targetRelDir: string, payload: InternalDragPayload | null): { allowed: boolean; reason: string } {
  if (isHardReadOnly.value) {
    return { allowed: false, reason: disabledReasonFor('paste') }
  }
  if (payload && (!payload.driveId || payload.driveId === activeDrive.value?.id)) {
    for (const src of payload.paths) {
      if (targetRelDir === src || targetRelDir.startsWith(`${src}/`)) {
        return { allowed: false, reason: '不能将文件夹移动或复制到其自身或子目录中' }
      }
    }
  }
  return { allowed: true, reason: '' }
}

function handleCrumbDragOver(crumbPath: string, ev: DragEvent) {
  if (!isInternalDragEvent(ev)) return
  ev.preventDefault()
  ev.stopPropagation()
  const validity = checkCrumbDropValidity(crumbPath, internalDrag.value)
  hoverCrumbPath.value = crumbPath
  hoverCrumbForbidden.value = !validity.allowed
  if (ev.dataTransfer) {
    ev.dataTransfer.dropEffect = !validity.allowed ? 'none' : ev.ctrlKey ? 'copy' : 'move'
  }
}

function handleCrumbDragLeave(crumbPath: string, ev: DragEvent) {
  if (hoverCrumbPath.value !== crumbPath) return
  const rel = ev.relatedTarget as Node | null
  const cur = ev.currentTarget as HTMLElement | null
  if (cur && rel && cur.contains(rel)) return
  hoverCrumbPath.value = ''
  hoverCrumbForbidden.value = false
}

async function handleCrumbDrop(crumbPath: string, ev: DragEvent) {
  if (!isInternalDragEvent(ev) || !activeDrive.value) return
  ev.preventDefault()
  ev.stopPropagation()
  hoverCrumbPath.value = ''
  hoverCrumbForbidden.value = false

  const payload = parseInternalDragPayload(ev.dataTransfer)
  const validity = checkCrumbDropValidity(crumbPath, payload)
  if (!validity.allowed) {
    emit('notify', 'warn', validity.reason)
    return
  }
  if (!payload || payload.paths.length === 0) return
  await executeBatchTransfer({
    sourceDriveId: payload.driveId || activeDrive.value.id,
    paths: payload.paths,
    targetDrive: activeDrive.value,
    targetRelDir: crumbPath,
    mode: ev.ctrlKey ? 'copy' : 'move'
  })
}

async function handleDropOnFolder(payload: {
  targetFolder: DriveFileEntryDTO
  sourceDriveId: string
  paths: string[]
  copy: boolean
}) {
  if (!activeDrive.value) return
  await executeBatchTransfer({
    sourceDriveId: payload.sourceDriveId || activeDrive.value.id,
    paths: payload.paths,
    targetDrive: activeDrive.value,
    targetRelDir: payload.targetFolder.path,
    mode: payload.copy ? 'copy' : 'move'
  })
}

async function handleExternalDropToDrive(payload: {
  targetDrive: DriveEntityDTO
  sourceDriveId: string
  paths: string[]
  copy: boolean
}) {
  const srcDriveId = payload.sourceDriveId || activeDrive.value?.id || ''
  if (!srcDriveId) return
  await executeBatchTransfer({
    sourceDriveId: srcDriveId,
    paths: payload.paths,
    targetDrive: payload.targetDrive,
    targetRelDir: '/',
    mode: payload.copy || srcDriveId !== payload.targetDrive.id ? 'copy' : 'move'
  })
}

async function executeBatchTransfer(opts: {
  sourceDriveId: string
  paths: string[]
  targetDrive: DriveEntityDTO
  targetRelDir: string
  mode: 'move' | 'copy'
  explicitDstVFS?: string
  fromClipboardCut?: boolean
}) {
  if (opts.paths.length === 0) return
  const targetPerms = opts.targetDrive.permissions
  if (
    opts.targetDrive.is_temp_share ||
    opts.targetDrive.read_only ||
    Boolean(targetPerms?.read_only_reason) ||
    (targetPerms && !targetPerms.can_upload && !targetPerms.can_mkdir)
  ) {
    emit(
      'notify',
      'warn',
      targetPerms?.read_only_reason ||
        (opts.targetDrive.is_temp_share ? '临时分享挂载仅支持只读浏览，禁止写入' : '目标网盘为只读模式，禁止移动或复制至此')
    )
    return
  }

  const srcDrv = props.drives.find((d) => d.id === opts.sourceDriveId) ?? activeDrive.value
  if (!srcDrv) {
    emit('notify', 'error', '未能定位源网盘')
    return
  }
  if (opts.mode === 'move') {
    if (srcDrv.is_temp_share || srcDrv.read_only || Boolean(srcDrv.permissions?.read_only_reason)) {
      emit('notify', 'warn', srcDrv.permissions?.read_only_reason || '源网盘为只读模式，无法移动（可使用复制）')
      return
    }
  }

  let srcRootVFS = ''
  let dstDirVFS = ''
  try {
    srcRootVFS = await resolveDriveVFSRoot(srcDrv)
    if (opts.explicitDstVFS) {
      dstDirVFS = opts.explicitDstVFS
    } else {
      const dstRootVFS = await resolveDriveVFSRoot(opts.targetDrive)
      dstDirVFS = joinDriveVFSPath(dstRootVFS, opts.targetRelDir || '/')
    }
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '解析云端路径失败')
    return
  }

  let doneCount = 0
  let skippedCount = 0
  let failedCount = 0
  let cancelled = false
  let rememberedPolicy: ConflictPolicy | null = null
  let lastErrorMsg = ''

  for (const relPath of opts.paths) {
    if (cancelled) break
    const normSrcRel = relPath.startsWith('/') ? relPath : `/${relPath}`
    const srcVFS = joinDriveVFSPath(srcRootVFS, normSrcRel)
    const name = leafNameOf(normSrcRel)

    if (dstDirVFS === srcVFS || dstDirVFS.startsWith(`${srcVFS}/`)) {
      failedCount += 1
      lastErrorMsg = `不能将「${name}」移动或复制到其自身或子目录中`
      continue
    }
    if (
      opts.mode === 'move' &&
      !opts.explicitDstVFS &&
      srcDrv.id === opts.targetDrive.id &&
      parentRelDir(normSrcRel) === (opts.targetRelDir.replace(/\/+$/, '') || '/')
    ) {
      skippedCount += 1
      continue
    }

    let policy: ConflictPolicy = rememberedPolicy ?? 'ask'
    while (true) {
      try {
        if (opts.mode === 'move') {
          const mvRes = await api.vfsMove(srcVFS, dstDirVFS, policy)
          if (mvRes.skipped) skippedCount += 1
          else doneCount += 1
        } else {
          const cpRes = await api.vfsCopy({
            src_path: srcVFS,
            dst_dir: dstDirVFS,
            on_conflict: policy
          })
          if (cpRes.skipped) skippedCount += 1
          else doneCount += 1
        }
        break
      } catch (err) {
        if (err instanceof APIError && err.status === 409) {
          const conflictPath =
            typeof err.details?.conflict_path === 'string' ? err.details.conflict_path : name
          const suggested =
            typeof err.details?.suggested_name === 'string'
              ? err.details.suggested_name
              : `${name} (1)`
          const decision = await promptConflictDecision(conflictPath, suggested)
          if (decision.action === 'cancel') {
            cancelled = true
            break
          }
          policy = decision.action
          if (decision.applyAll) {
            rememberedPolicy = decision.action
          }
          continue
        }
        if (err instanceof APIError && err.code === 'delete_gate_disabled') {
          emit(
            'notify',
            'warn',
            err.message || '跨盘移动需要删除源文件，请先到设置或删除确认框开启「云端删除保护开关」'
          )
          return
        }
        failedCount += 1
        lastErrorMsg = err instanceof Error ? err.message : '传输操作失败'
        break
      }
    }
  }

  if (opts.fromClipboardCut && doneCount > 0 && failedCount === 0 && !cancelled) {
    clipboard.value = null
  }
  internalDrag.value = null
  emit('internalDragChange', null)

  const summaryParts: string[] = []
  const verb = opts.mode === 'move' ? '移动' : '复制'
  if (doneCount > 0) summaryParts.push(`成功${verb} ${doneCount} 项`)
  if (skippedCount > 0) summaryParts.push(`跳过 ${skippedCount} 项`)
  if (failedCount > 0) summaryParts.push(`失败 ${failedCount} 项`)
  if (cancelled) summaryParts.push('其余已取消')

  if (failedCount > 0) {
    emit('notify', doneCount > 0 ? 'warn' : 'error', `${summaryParts.join('，')}${lastErrorMsg ? `：${lastErrorMsg}` : ''}`)
  } else if (summaryParts.length > 0) {
    emit('notify', doneCount > 0 ? 'success' : 'info', summaryParts.join('，'))
  }

  if (activeDrive.value?.id === srcDrv.id || activeDrive.value?.id === opts.targetDrive.id) {
    await fetchDirectory(currentPath.value, false)
  }
}

async function pasteClipboardToDir(targetRelDir: string) {
  const cb = clipboard.value
  const drv = activeDrive.value
  if (!cb || cb.paths.length === 0 || !drv) return
  if (isHardReadOnly.value || !canCopyHere.value) {
    emit('notify', 'warn', disabledReasonFor('paste'))
    return
  }
  await executeBatchTransfer({
    sourceDriveId: cb.driveId,
    paths: cb.paths,
    targetDrive: drv,
    targetRelDir,
    mode: cb.mode === 'cut' ? 'move' : 'copy',
    fromClipboardCut: cb.mode === 'cut'
  })
}

defineExpose({ handleExternalDropToDrive })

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
  if (isInternalDragEvent(ev)) return
  if (!canUpload.value) return
  if (ev.dataTransfer?.types?.includes('Files')) {
    ev.preventDefault()
    workspaceDragDepth.value += 1
  }
}

function handleDragOver(ev: DragEvent) {
  if (isInternalDragEvent(ev)) return
  if (!canUpload.value) return
  if (ev.dataTransfer?.types?.includes('Files')) {
    ev.preventDefault()
  }
}

function handleDragLeave(ev: DragEvent) {
  if (isInternalDragEvent(ev)) return
  workspaceDragDepth.value = Math.max(0, workspaceDragDepth.value - 1)
}

async function handleWorkspaceDrop(ev: DragEvent) {
  if (isInternalDragEvent(ev)) return
  workspaceDragDepth.value = 0
  const drv = activeDrive.value
  if (!drv) return
  if (!canUpload.value) {
    emit('notify', 'warn', disabledReasonFor('upload'))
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
  if (!canUpload.value) {
    emit('notify', 'warn', disabledReasonFor('upload'))
    return
  }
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

// 右键 / 命令栏 / 预览触发的动作处理
async function handleMenuAction(action: ContextMenuAction, entry: DriveFileEntryDTO | null) {
  const drv = activeDrive.value
  if (!drv) return

  if (action === 'new_folder') {
    openMkdirModal()
    return
  }
  if (action === 'new_file') {
    openNewFileModal()
    return
  }
  if (action === 'upload') {
    triggerFileUploadInput()
    return
  }
  if (action === 'refresh') {
    await fetchDirectory(currentPath.value, false)
    return
  }
  if (action === 'paste_clipboard') {
    await pasteClipboardToDir(currentPath.value)
    return
  }
  if (action === 'paste_into_folder' && entry?.is_dir) {
    await pasteClipboardToDir(entry.path)
    return
  }
  if (action === 'copy_clipboard') {
    if (selectedEntries.value.length === 0 && entry) {
      selectedPaths.value = [entry.path]
    }
    copySelectionToClipboard()
    return
  }
  if (action === 'cut_clipboard') {
    if (selectedEntries.value.length === 0 && entry) {
      selectedPaths.value = [entry.path]
    }
    cutSelectionToClipboard()
    return
  }
  if (action === 'select_all') {
    handleSelectAll()
    return
  }
  if (action === 'clear_selection') {
    handleClearSelection()
    return
  }
  if (action === 'properties') {
    openPropertiesForEntry(entry)
    return
  }

  const batchTargets =
    selectedEntries.value.length > 1 && (!entry || selectedPaths.value.includes(entry.path))
      ? selectedEntries.value
      : entry
        ? [entry]
        : selectedEntries.value

  if (batchTargets.length === 0) return
  const primary = batchTargets[0]

  if (action === 'open') {
    navigateToPath(primary.path)
    return
  }
  if (action === 'preview') {
    openPreviewForEntry(primary)
    return
  }
  if (action === 'rename') {
    if (!canRename.value) {
      emit('notify', 'warn', disabledReasonFor('rename'))
      return
    }
    renameTarget.value = primary
    renameInput.value = primary.name
    showRenameSheet.value = true
    void nextTick(() => {
      renameInputEl.value?.focus()
      renameInputEl.value?.select()
    })
    return
  }
  if (action === 'delete') {
    await openDeleteForEntries(batchTargets)
    return
  }

  if (action === 'download') {
    pickerState.purpose = 'download'
    pickerState.source = 'local'
    pickerState.initialPath = localStorage.getItem('rockpan_last_dl_dir') || ''
    pickerState.title =
      batchTargets.length > 1
        ? `选择「${batchTargets.length} 个选中项」保存位置`
        : `选择「${primary.name}」保存位置`
    pickerState.confirmLabel = '开始下载到此目录'
    pickerState.targetEntry = primary
    pickerState.targetEntries = batchTargets
    pickerState.open = true
    return
  }
  if (action === 'stream_play') {
    pickerState.purpose = 'stream_play'
    pickerState.source = 'local'
    pickerState.initialPath = localStorage.getItem('rockpan_last_dl_dir') || ''
    pickerState.title = `选择「${primary.name}」边下边播缓存目录`
    pickerState.confirmLabel = '启动边下边播'
    pickerState.targetEntry = primary
    pickerState.targetEntries = [primary]
    pickerState.open = true
    return
  }

  let vfsPath = ''
  let rootVFS = ''
  try {
    rootVFS = await resolveDriveVFSRoot(drv)
    vfsPath = joinDriveVFSPath(rootVFS, primary.path)
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '无法解析云端路径')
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
      const res = await api.pushExternalRPC({ vfs_path: vfsPath, out: primary.name })
      emit('notify', 'success', `已推送「${primary.name}」至 Aria2 / Motrix (${res.endpoint})`)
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
    if (!canMove.value) {
      emit('notify', 'warn', disabledReasonFor('move'))
      return
    }
    pickerState.purpose = 'move'
    pickerState.source = 'vfs'
    pickerState.initialPath = rootVFS
    pickerState.title =
      batchTargets.length > 1 ? `将 ${batchTargets.length} 项移动到…` : `将「${primary.name}」移动到…`
    pickerState.confirmLabel = '移动到此处'
    pickerState.targetEntry = primary
    pickerState.targetEntries = batchTargets
    pickerState.open = true
    return
  }
  if (action === 'copy_to') {
    pickerState.purpose = 'copy_to'
    pickerState.source = 'vfs'
    pickerState.initialPath = '/'
    pickerState.title =
      batchTargets.length > 1
        ? `将 ${batchTargets.length} 项跨盘复制到…`
        : `将「${primary.name}」跨盘复制到…`
    pickerState.confirmLabel = '复制到此网盘目录'
    pickerState.targetEntry = primary
    pickerState.targetEntries = batchTargets
    pickerState.open = true
  }
}

async function handlePickerConfirm(res: BrowserSelectedResult) {
  pickerState.open = false
  const drv = activeDrive.value
  const targets =
    pickerState.targetEntries.length > 0
      ? pickerState.targetEntries
      : pickerState.targetEntry
        ? [pickerState.targetEntry]
        : []
  if (!drv || targets.length === 0) return

  let rootVFS = ''
  try {
    rootVFS = await resolveDriveVFSRoot(drv)
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '解析路径失败')
    return
  }

  if (pickerState.purpose === 'download') {
    const dir = res.currentPath || res.paths[0]
    if (!dir) return
    localStorage.setItem('rockpan_last_dl_dir', dir)
    try {
      const vfsPaths = targets.map((t) => joinDriveVFSPath(rootVFS, t.path))
      const batch = await api.createXferBatch({
        account_id: drv.id,
        direction: 'download',
        vfs_paths: vfsPaths,
        target_local_dir: dir
      })
      emit('notify', 'success', `已加入下载队列（${batch.enqueued_count} 项），正在极速传输`)
    } catch (err) {
      emit('notify', 'error', err instanceof Error ? err.message : '创建下载任务失败')
    }
    return
  }

  if (pickerState.purpose === 'stream_play') {
    const entry = targets[0]
    const vfsPath = joinDriveVFSPath(rootVFS, entry.path)
    const dir = res.currentPath || res.paths[0]
    if (!dir) return
    localStorage.setItem('rockpan_last_dl_dir', dir)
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
    // 根据 dstDir 反向识别目标网盘（若能匹配挂载根路径则准确做只读校验）
    let matchedTargetDrive: DriveEntityDTO = drv
    let matchedRelDir = '/'
    for (const cand of props.drives) {
      const mnt = cand.is_temp_share
        ? props.tempMounts.find((t) => t.id === cand.id)
        : props.mounts.find((m) => m.account_id === cand.id)
      const root = mnt?.vfs_path?.replace(/\/+$/, '') || ''
      if (root && (dstDir === root || dstDir.startsWith(`${root}/`))) {
        matchedTargetDrive = cand
        matchedRelDir = dstDir === root ? '/' : dstDir.slice(root.length) || '/'
        break
      }
    }
    await executeBatchTransfer({
      sourceDriveId: drv.id,
      paths: targets.map((t) => t.path),
      targetDrive: matchedTargetDrive,
      targetRelDir: matchedRelDir,
      explicitDstVFS: dstDir,
      mode: pickerState.purpose === 'move' ? 'move' : 'copy'
    })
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

async function handleCreateEmptyFile() {
  const drv = activeDrive.value
  const name = newFileName.value.trim()
  if (!drv || !name || opBusy.value) return
  if (name.includes('/') || name.includes('\\') || name === '.' || name === '..') {
    emit('notify', 'warn', '文件名不能包含路径分隔符或相对目录段')
    return
  }
  opBusy.value = true
  try {
    const rootVFS = await resolveDriveVFSRoot(drv)
    const relTarget = currentPath.value === '/' ? `/${name}` : `${currentPath.value}/${name}`
    const targetVFS = joinDriveVFSPath(rootVFS, relTarget)
    try {
      await api.createVFSFile({ path: targetVFS })
      showNewFileSheet.value = false
      newFileName.value = ''
      emit('notify', 'success', `已新建空白文件「${name}」`)
      await fetchDirectory(currentPath.value, false)
    } catch (err) {
      if (err instanceof APIError && err.status === 409) {
        const conflictPath =
          typeof err.details?.conflict_path === 'string' ? err.details.conflict_path : relTarget
        const suggested =
          typeof err.details?.suggested_name === 'string'
            ? err.details.suggested_name
            : `${name} (1)`
        const choice = await promptConflictDecision(conflictPath, suggested)
        if (choice.action === 'cancel') return
        const res = await requestJSON<{ ok: boolean; path: string; skipped?: boolean }>('/api/vfs/create-file', {
          method: 'POST',
          body: JSON.stringify({ path: targetVFS, on_conflict: choice.action })
        })
        showNewFileSheet.value = false
        newFileName.value = ''
        emit('notify', res.skipped ? 'info' : 'success', res.skipped ? '已跳过同名文件' : '已新建空白文件')
        await fetchDirectory(currentPath.value, false)
        return
      }
      throw err
    }
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '新建空白文件失败')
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
  const items = deleteSheet.entries
  if (!drv || items.length === 0 || opBusy.value) return
  if (deleteSheet.confirmInput.trim() !== deleteConfirmExpected.value) return
  opBusy.value = true
  let deleted = 0
  let lastErr = ''
  try {
    const rootVFS = await resolveDriveVFSRoot(drv)
    for (const ent of items) {
      try {
        const targetVFS = joinDriveVFSPath(rootVFS, ent.path)
        await api.vfsDelete(targetVFS, ent.name)
        deleted += 1
      } catch (err) {
        lastErr = err instanceof Error ? err.message : '删除失败'
      }
    }
    deleteSheet.open = false
    if (lastErr && deleted === 0) {
      emit('notify', 'error', lastErr)
    } else if (lastErr) {
      emit('notify', 'warn', `已删除 ${deleted}/${items.length} 项：${lastErr}`)
    } else {
      emit(
        'notify',
        'info',
        items.length === 1
          ? `已从云端永久删除「${items[0].name}」`
          : `已从云端永久删除 ${deleted} 个项目`
      )
    }
    await fetchDirectory(currentPath.value, false)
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

function isEditableInputEl(target: EventTarget | null): boolean {
  const active = (target instanceof HTMLElement ? target : document.activeElement) as HTMLElement | null
  if (!active) return false
  const tag = active.tagName
  if (tag === 'INPUT' || tag === 'TEXTAREA' || tag === 'SELECT') return true
  return Boolean(active.isContentEditable)
}

function hasBlockingModalOpen(): boolean {
  return Boolean(
    previewOpen.value ||
      ctxMenu.open ||
      conflictDialog.open ||
      showMkdirSheet.value ||
      showNewFileSheet.value ||
      showRenameSheet.value ||
      deleteSheet.open ||
      showMountHintSheet.value ||
      pickerState.open ||
      showImportPairSheet.value ||
      showOpLogSheet.value
  )
}

// 完整 Windows 文件资源管理器工作区快捷键
function handleGlobalKeydown(ev: KeyboardEvent) {
  if (props.drives.length === 0) return

  const key = ev.key.toLowerCase()
  const ctrlOrMeta = ev.ctrlKey || ev.metaKey
  const inInput = isEditableInputEl(ev.target)
  const modalOpen = hasBlockingModalOpen()

  if (ctrlOrMeta && key === 'f') {
    ev.preventDefault()
    globalSearchRef.value?.focus()
    return
  }
  if ((ev.altKey && key === 'd') || (ctrlOrMeta && key === 'l')) {
    if (!modalOpen) {
      ev.preventDefault()
      enterAddressEdit()
    }
    return
  }
  if (ev.key === 'Escape') {
    if (addressEditing.value) {
      ev.preventDefault()
      cancelAddressEdit()
      return
    }
    if (globalSearchRef.value?.closePopover()) {
      ev.preventDefault()
      return
    }
    if (!modalOpen && !inInput) {
      if (selectedPaths.value.length > 0) {
        ev.preventDefault()
        handleClearSelection()
        return
      }
      if (clipboard.value) {
        ev.preventDefault()
        clipboard.value = null
        emit('notify', 'info', '已清空云端剪贴板')
        return
      }
    }
    return
  }

  if (modalOpen) return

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
  if (ev.altKey && ev.key === 'ArrowUp') {
    ev.preventDefault()
    goUp()
    return
  }

  if (ctrlOrMeta && key === '1') {
    ev.preventDefault()
    viewMode.value = 'list'
    return
  }
  if (ctrlOrMeta && key === '2') {
    ev.preventDefault()
    viewMode.value = 'grid'
    return
  }

  if (inInput || addressEditing.value) return

  if (ev.key === 'F5' || (ctrlOrMeta && key === 'r')) {
    ev.preventDefault()
    void fetchDirectory(currentPath.value, false)
    return
  }
  if (ev.key === 'Backspace' && !ctrlOrMeta && !ev.altKey) {
    ev.preventDefault()
    goUp()
    return
  }
  if (ctrlOrMeta && ev.shiftKey && key === 'n') {
    ev.preventDefault()
    openMkdirModal()
    return
  }
  if (ctrlOrMeta && !ev.shiftKey && key === 'a') {
    ev.preventDefault()
    handleEntrySelectSet(filteredEntries.value.map((e) => e.path))
    return
  }
  if (ctrlOrMeta && !ev.shiftKey && key === 'c' && selectedEntries.value.length > 0) {
    ev.preventDefault()
    copySelectionToClipboard()
    return
  }
  if (ctrlOrMeta && !ev.shiftKey && key === 'x' && selectedEntries.value.length > 0) {
    ev.preventDefault()
    cutSelectionToClipboard()
    return
  }
  if (ctrlOrMeta && !ev.shiftKey && key === 'v' && clipboard.value && clipboard.value.paths.length > 0) {
    ev.preventDefault()
    void pasteClipboardToDir(currentPath.value)
    return
  }
  if (ev.key === 'F2' && !ctrlOrMeta && !ev.altKey && selectedEntries.value.length === 1) {
    ev.preventDefault()
    openRenameForSelected()
    return
  }
  if (ev.key === 'Delete' && !ctrlOrMeta && !ev.altKey && selectedEntries.value.length > 0) {
    ev.preventDefault()
    void openDeleteForEntries(selectedEntries.value)
    return
  }
  if (ev.altKey && ev.key === 'Enter') {
    ev.preventDefault()
    openPropertiesForEntry()
    return
  }

  const activeEl = document.activeElement as HTMLElement | null
  const tag = activeEl?.tagName || ''
  if (tag === 'BUTTON' || tag === 'A') return

  if (ev.key === 'Enter' && !ev.defaultPrevented && !ctrlOrMeta && !ev.altKey && selectedEntries.value.length === 1) {
    ev.preventDefault()
    handleEntryOpen(selectedEntries.value[0])
    return
  }
  if (ev.key === ' ' && !ev.defaultPrevented && !ctrlOrMeta && !ev.altKey && selectedEntries.value.length === 1) {
    const target = selectedEntries.value[0]
    if (!target.is_dir) {
      ev.preventDefault()
      openPreviewForEntry(target)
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
        <div class="rp-welcome__version">
          <span class="rp-welcome__version-pill rp-tabular" aria-label="当前版本">
            RockPan {{ appVersion }}
          </span>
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
          :class="{
            'rp-dw__phone-pill--active': drv.id === activeDrive.id,
            'rp-dw__phone-pill--unavailable': isDriveUnavailable(drv)
          }"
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

    <!-- 首行：Windows 资源管理器范式导航 [←/→/↑/↻] + 可编辑挂载路径地址栏 + 右侧固定常驻全盘搜索 -->
    <div class="rp-dw__address-row">
      <div class="rp-dw__nav-btns">
        <button
          v-if="layoutMode === 'tablet'"
          type="button"
          class="rp-dw__icon-btn"
          aria-label="打开网盘导航侧栏"
          title="打开网盘导航侧栏"
          @click="emit('openDrawer')"
        >
          <Menu :size="17" :stroke-width="1.6" />
        </button>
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
        <button
          type="button"
          class="rp-dw__icon-btn"
          :disabled="!canGoUp"
          aria-label="上级目录（Alt+↑ / Backspace）"
          title="上级目录 (Alt+↑ / Backspace)"
          @click="goUp"
        >
          <CornerLeftUp :size="16" :stroke-width="1.6" />
        </button>
        <button
          type="button"
          class="rp-dw__icon-btn"
          :disabled="loadingFiles"
          aria-label="刷新目录（F5）"
          title="刷新当前目录 (F5)"
          @click="fetchDirectory(currentPath, false)"
        >
          <RefreshCw :size="16" :stroke-width="1.6" :class="{ 'rp-dw__spin': loadingFiles }" />
        </button>
      </div>

      <div
        class="rp-dw__address-bar"
        :class="{ 'rp-dw__address-bar--editing': addressEditing }"
        @click="handleAddressBarBackgroundClick"
      >
        <input
          v-if="addressEditing"
          ref="addressInputEl"
          v-model="addressInput"
          type="text"
          class="rp-dw__address-input"
          aria-label="编辑目录路径（回车跳转，Esc 取消）"
          :placeholder="activeMountRoot.isWindowsDrive ? `${activeMountRoot.label}目录路径` : '/目录路径'"
          @keydown.enter.prevent="commitAddressEdit"
          @keydown.escape.prevent="cancelAddressEdit"
          @blur="cancelAddressEdit"
        />
        <template v-else>
          <nav class="rp-dw__breadcrumbs" aria-label="路径导航">
            <template v-for="(crumb, idx) in displayBreadcrumbs" :key="crumb.path">
              <ChevronRight v-if="idx > 0" :size="14" :stroke-width="1.6" class="rp-dw__crumb-sep" />
              <button
                type="button"
                class="rp-dw__crumb"
                :class="{
                  'rp-dw__crumb--root': idx === 0,
                  'rp-dw__crumb--current': idx === displayBreadcrumbs.length - 1,
                  'rp-dw__crumb--drop-target': hoverCrumbPath === crumb.path && !hoverCrumbForbidden,
                  'rp-dw__crumb--drop-forbidden': hoverCrumbPath === crumb.path && hoverCrumbForbidden
                }"
                :title="`打开「${formatAddressPath(crumb.path)}」（支持将条目拖放到此层级）`"
                @click="navigateToPath(crumb.path)"
                @dragover="handleCrumbDragOver(crumb.path, $event)"
                @dragleave="handleCrumbDragLeave(crumb.path, $event)"
                @drop="handleCrumbDrop(crumb.path, $event)"
              >
                {{ crumb.label }}
              </button>
            </template>
          </nav>
          <button
            type="button"
            class="rp-dw__addr-edit-btn"
            aria-label="编辑路径 (Ctrl+L)"
            title="点击或按 Ctrl+L 输入路径"
            @click.stop="enterAddressEdit"
          >
            <Edit3 :size="14" :stroke-width="1.6" />
          </button>
        </template>
      </div>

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
    </div>

    <!-- 次行：统一文件命令栏 + 排序/视图/操作记录 -->
    <div class="rp-dw__command-bar">
      <div class="rp-dw__cmd-group" role="toolbar" aria-label="文件命令栏">
        <button
          type="button"
          class="rp-btn rp-btn--ghost rp-dw__tool-btn"
          :disabled="!canMkdir"
          :title="canMkdir ? '新建文件夹 (Ctrl+Shift+N)' : disabledReasonFor('mkdir')"
          @click="openMkdirModal"
        >
          <FolderPlus :size="15" :stroke-width="1.6" />
          <span>新建文件夹</span>
        </button>

        <button
          type="button"
          class="rp-btn rp-btn--ghost rp-dw__tool-btn"
          :disabled="!canCreateFile"
          :title="canCreateFile ? '新建空白文件' : disabledReasonFor('create_file')"
          @click="openNewFileModal"
        >
          <FilePlus :size="15" :stroke-width="1.6" />
          <span>新建文件</span>
        </button>

        <button
          type="button"
          class="rp-btn rp-btn--primary rp-dw__tool-btn"
          :disabled="!canUpload"
          :title="canUpload ? '上传本地文件到当前目录' : disabledReasonFor('upload')"
          @click="triggerFileUploadInput"
        >
          <Upload :size="15" :stroke-width="1.6" />
          <span>上传</span>
        </button>

        <span class="rp-dw__cmd-sep" aria-hidden="true" />

        <button
          type="button"
          class="rp-btn rp-btn--ghost rp-dw__tool-btn"
          :disabled="filteredEntries.length === 0 || allVisibleSelected"
          title="全选当前目录 (Ctrl+A)"
          @click="handleSelectAll"
        >
          <CheckCheck :size="15" :stroke-width="1.6" />
          <span>全选</span>
        </button>

        <button
          type="button"
          class="rp-btn rp-btn--ghost rp-dw__tool-btn"
          :disabled="selectedEntries.length === 0"
          title="取消当前所选 (Esc)"
          @click="handleClearSelection"
        >
          <Square :size="15" :stroke-width="1.6" />
          <span>取消全选</span>
        </button>

        <button
          type="button"
          class="rp-btn rp-btn--ghost rp-dw__tool-btn"
          :disabled="filteredEntries.length === 0"
          title="反选当前目录项目"
          @click="handleInvertSelection"
        >
          <ListChecks :size="15" :stroke-width="1.6" />
          <span>反选</span>
        </button>

        <span class="rp-dw__cmd-sep" aria-hidden="true" />

        <button
          type="button"
          class="rp-btn rp-btn--ghost rp-dw__tool-btn"
          :disabled="selectedEntries.length === 0"
          title="下载选中项目到本地"
          @click="openDownloadForSelected"
        >
          <Download :size="15" :stroke-width="1.6" />
          <span>下载</span>
        </button>

        <button
          type="button"
          class="rp-btn rp-btn--ghost rp-dw__tool-btn"
          :disabled="selectedEntries.length === 0"
          title="复制选中项目 (Ctrl+C)"
          @click="copySelectionToClipboard"
        >
          <Copy :size="15" :stroke-width="1.6" />
          <span>复制</span>
        </button>

        <button
          type="button"
          class="rp-btn rp-btn--ghost rp-dw__tool-btn"
          :disabled="selectedEntries.length === 0 || !canMove"
          :title="canMove ? '剪切选中项目 (Ctrl+X)' : disabledReasonFor('move')"
          @click="cutSelectionToClipboard"
        >
          <Scissors :size="15" :stroke-width="1.6" />
          <span>剪切</span>
        </button>

        <button
          type="button"
          class="rp-btn rp-btn--ghost rp-dw__tool-btn"
          :disabled="selectedEntries.length === 0 || !canMove"
          :title="canMove ? '将选中项目移动到目标目录' : disabledReasonFor('move')"
          @click="openMoveForSelected"
        >
          <FolderInput :size="15" :stroke-width="1.6" />
          <span>移动</span>
        </button>

        <button
          type="button"
          class="rp-btn rp-btn--ghost rp-dw__tool-btn"
          :disabled="!clipboard || clipboard.paths.length === 0 || !canCopyHere"
          :title="
            !clipboard || clipboard.paths.length === 0
              ? '云端剪贴板为空'
              : canCopyHere
                ? '粘贴到当前目录 (Ctrl+V)'
                : disabledReasonFor('paste')
          "
          @click="pasteClipboardToDir(currentPath)"
        >
          <ClipboardPaste :size="15" :stroke-width="1.6" />
          <span>
            {{ clipboard && clipboard.paths.length > 0 ? `粘贴 (${clipboard.paths.length})` : '粘贴' }}
          </span>
        </button>

        <button
          type="button"
          class="rp-btn rp-btn--ghost rp-dw__tool-btn"
          :disabled="selectedEntries.length !== 1 || !canRename"
          :title="canRename ? '重命名所选项目 (F2)' : disabledReasonFor('rename')"
          @click="openRenameForSelected"
        >
          <Edit3 :size="15" :stroke-width="1.6" />
          <span>重命名</span>
        </button>

        <button
          type="button"
          class="rp-btn rp-btn--ghost rp-dw__tool-btn rp-dw__tool-btn--danger"
          :disabled="selectedEntries.length === 0 || isHardReadOnly || !canDeleteEntry"
          :title="isHardReadOnly || !canDeleteEntry ? disabledReasonFor('delete') : '安全删除所选项目 (Del)'"
          @click="openDeleteForEntries(selectedEntries)"
        >
          <Trash2 :size="15" :stroke-width="1.6" />
          <span>删除</span>
        </button>

        <button
          type="button"
          class="rp-btn rp-btn--ghost rp-dw__tool-btn"
          title="查看所选条目或当前目录详尽属性与权限 (Alt+Enter)"
          @click="openPropertiesForEntry()"
        >
          <Info :size="15" :stroke-width="1.6" />
          <span>属性</span>
        </button>
      </div>

      <div class="rp-dw__tools-group">
        <button
          type="button"
          class="rp-btn rp-btn--ghost rp-dw__tool-btn"
          @click="showOpLogSheet = true"
        >
          <History :size="15" :stroke-width="1.6" />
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
      </div>
    </div>

    <div v-if="isHardReadOnly" class="rp-dw__ro-banner" role="note">
      <ShieldAlert :size="15" :stroke-width="1.6" class="rp-dw__ro-icon" />
      <span>{{ drivePerms?.read_only_reason || '当前网盘为只读或临时分享模式，新建、重命名、移动、上传与删除已禁用（可复制导出到其他可写网盘）。' }}</span>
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

    <!-- 万级文件固定行高虚拟滚动区（支持框选与内部拖拽） -->
    <RpVirtualFileList
      ref="virtualListRef"
      :entries="filteredEntries"
      :view-mode="viewMode"
      :selected-paths="selectedPaths"
      :drive-id="activeDrive.id"
      :can-drag="true"
      :can-drop-into-folder="canCopyHere"
      :drop-forbidden-reason="disabledReasonFor('paste')"
      :cut-paths="activeCutPaths"
      :loading="loadingFiles"
      :error-message="filesError"
      :has-filter-query="Boolean(filterQuery.trim())"
      :is-coarse-pointer="isCoarsePointer || layoutMode !== 'desktop'"
      @select="handleEntrySelect"
      @select-set="handleEntrySelectSet"
      @toggle-item="handleToggleItem"
      @toggle-select-all="handleToggleSelectAll"
      @clear-selection="handleClearSelection"
      @open="handleEntryOpen"
      @preview="openPreviewForEntry"
      @contextmenu="openEntryContextMenu"
      @blank-contextmenu="openBlankContextMenu"
      @drag-start-entries="handleDragStartEntries"
      @drag-end-entries="handleDragEndEntries"
      @drop-on-folder="handleDropOnFolder"
      @drop-forbidden="(msg) => emit('notify', 'warn', msg)"
      @retry="fetchDirectory(currentPath, false)"
      @clear-filter="filterQuery = ''"
    />

    <!-- 底部状态栏（含精简容量/加密态与盘符挂载控制） -->
    <footer class="rp-dw__statusbar" aria-label="目录状态信息">
      <div class="rp-dw__status-left">
        <span class="rp-tabular">
          共 {{ rawEntries.length }} 个项目<template v-if="filterQuery.trim()">（已筛选 {{ filteredEntries.length }}）</template>
        </span>
        <span v-if="selectedEntries.length > 0" class="rp-dw__status-sep rp-tabular">
          已选中 {{ selectedEntries.length }} 项<template v-if="selectedFileTotalBytes > 0">（{{ formatByteSize(selectedFileTotalBytes) }}）</template>
        </span>
        <span v-if="clipboard && clipboard.paths.length > 0" class="rp-dw__status-clip">
          剪贴板：{{ clipboard.mode === 'cut' ? '已剪切' : '已复制' }} {{ clipboard.paths.length }} 项（Ctrl+V 粘贴 / Esc 清除）
        </span>
      </div>

      <div class="rp-dw__status-actions">
        <span v-if="activeDriveQuotaText" class="rp-dw__status-quota rp-tabular">
          已用 {{ activeDriveQuotaText }}
        </span>
        <span v-if="activeDrive.crypt?.enabled" class="rp-dw__status-crypt">
          <Lock :size="12" :stroke-width="1.7" />
          <span>{{ activeDrive.crypt.scope_prefix ? '局部保险箱' : '全盘加密' }}</span>
        </span>
        <button
          v-if="effectiveMountHint?.need_fix && !activeDrive.mounted"
          type="button"
          class="rp-dw__status-btn rp-dw__status-btn--warn"
          @click="showMountHintSheet = true"
        >
          <Wrench :size="13" :stroke-width="1.6" />
          <span>修复挂载</span>
        </button>
        <button
          type="button"
          class="rp-dw__status-btn"
          :class="activeDrive.mounted ? 'rp-dw__status-btn--mounted' : 'rp-dw__status-btn--primary'"
          :disabled="workspaceMountBusy"
          :title="activeDrive.mounted ? '点击断开本地盘符挂载' : '挂载为本地磁盘'"
          @click="handleToggleWorkspaceMount"
        >
          <HardDrive :size="13" :stroke-width="1.6" />
          <span class="rp-tabular">
            {{
              workspaceMountBusy
                ? '处理中…'
                : activeDrive.mounted
                  ? `已挂载 ${activeDrive.letter}`
                  : `挂载盘符 ${activeDrive.letter || '自动'}`
            }}
          </span>
        </button>
        <button
          v-if="layoutMode === 'desktop' && activeDrive.mounted"
          type="button"
          class="rp-dw__status-icon-btn"
          aria-label="在系统文件管理器打开盘符"
          title="在系统文件管理器打开"
          @click="handleRevealMountedDrive"
        >
          <ExternalLink :size="14" :stroke-width="1.6" />
        </button>
        <button
          type="button"
          class="rp-dw__status-icon-btn"
          aria-label="打开单盘设置"
          title="网盘设置"
          @click="emit('openDriveSettings', activeDrive.id)"
        >
          <Settings :size="14" :stroke-width="1.6" />
        </button>
      </div>
    </footer>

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
      :mode="ctxMenu.mode"
      :entry="ctxMenu.entry"
      :selected-count="selectedPaths.length"
      :read-only="activeDrive.read_only"
      :is-temp-share="activeDrive.is_temp_share"
      :permissions="drivePerms"
      :has-clipboard="Boolean(clipboard && clipboard.paths.length > 0)"
      :clipboard-mode="clipboard?.mode ?? null"
      :clipboard-count="clipboard?.paths.length ?? 0"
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
          ref="mkdirInputEl"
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

    <!-- 新建空白文件弹窗 -->
    <RpSheet :open="showNewFileSheet" title="新建云端空白文件" @close="showNewFileSheet = false">
      <div class="rp-dw__field">
        <label class="rp-label" for="new-file-name">文件名称（含扩展名）</label>
        <input
          id="new-file-name"
          ref="newFileInputEl"
          v-model="newFileName"
          class="rp-input"
          type="text"
          placeholder="例如 备忘录.md 或 notes.txt"
          @keydown.enter="handleCreateEmptyFile"
        />
      </div>
      <template #footer>
        <button type="button" class="rp-btn rp-btn--ghost" @click="showNewFileSheet = false">
          取消
        </button>
        <button
          type="button"
          class="rp-btn rp-btn--primary"
          :disabled="opBusy || !newFileName.trim()"
          @click="handleCreateEmptyFile"
        >
          {{ opBusy ? '创建中…' : '创建文件' }}
        </button>
      </template>
    </RpSheet>

    <!-- 重命名弹窗 -->
    <RpSheet :open="showRenameSheet" title="重命名" @close="showRenameSheet = false">
      <div class="rp-dw__field">
        <label class="rp-label" for="rename-input">新名称</label>
        <input
          id="rename-input"
          ref="renameInputEl"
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

    <!-- 安全删除二次确认弹窗（支持单选与多选，默认焦点落在取消） -->
    <RpSheet :open="deleteSheet.open" title="确认永久删除云端项目" @close="deleteSheet.open = false">
      <template v-if="deleteSheet.entries.length > 0">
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
        <template v-if="deleteSheet.entries.length === 1">
          <p class="rp-dw__sheet-desc">
            删除后将不可恢复。请在下方准确输入条目名称「<strong>{{ deleteSheet.entries[0].name }}</strong>」确认：
          </p>
        </template>
        <template v-else>
          <p class="rp-dw__sheet-desc">
            即将永久删除以下 {{ deleteSheet.entries.length }} 个项目（不可恢复）。请在下方输入「<strong>删除</strong>」确认：
          </p>
          <ul class="rp-dw__del-list">
            <li v-for="dItem in deleteSheet.entries.slice(0, 5)" :key="dItem.path">
              {{ dItem.name }}
            </li>
            <li v-if="deleteSheet.entries.length > 5">
              …等共 {{ deleteSheet.entries.length }} 项
            </li>
          </ul>
        </template>
        <div class="rp-dw__field">
          <label class="rp-label" for="del-confirm-name">输入确认口令以解锁删除</label>
          <input
            id="del-confirm-name"
            v-model="deleteSheet.confirmInput"
            class="rp-input"
            type="text"
            :placeholder="deleteConfirmExpected"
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
            deleteSheet.entries.length === 0 ||
            deleteSheet.confirmInput.trim() !== deleteConfirmExpected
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

.rp-welcome__version {
  display: flex;
  justify-content: center;
}

.rp-welcome__version-pill {
  display: inline-flex;
  align-items: center;
  padding: 0.125rem var(--space-3);
  border-radius: var(--radius-pill);
  background-color: var(--color-accent);
  color: var(--color-accent-contrast);
  font-size: var(--text-caption);
  font-weight: 700;
  line-height: 1.4;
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
  flex: 1;
  min-height: 0;
  height: 100%;
  display: flex;
  flex-direction: column;
  gap: var(--space-3);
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

.rp-dw__phone-pill--unavailable {
  color: var(--color-red-text);
  border-color: var(--color-red);
}

.rp-dw__phone-pill--unavailable.rp-dw__phone-pill--active {
  background-color: var(--color-red);
  border-color: var(--color-red);
  color: var(--color-accent-contrast);
}

.rp-dw__phone-letter {
  opacity: 0.85;
}

.rp-dw__address-row {
  display: flex;
  flex-wrap: nowrap;
  align-items: center;
  gap: var(--space-2);
}

.rp-dw__nav-btns {
  display: flex;
  align-items: center;
  gap: 0.125rem;
  flex-shrink: 0;
}

.rp-dw__address-bar {
  flex: 1;
  min-width: 11rem;
  min-height: 2.25rem;
  display: flex;
  align-items: center;
  gap: var(--space-1);
  padding: 0 var(--space-2);
  border-radius: var(--radius-sm);
  border: 1px solid var(--color-separator);
  background-color: var(--color-bg-tertiary);
  cursor: text;
}

.rp-dw__address-bar--editing {
  border-color: var(--color-accent);
  padding: 0;
}

.rp-dw__address-input {
  width: 100%;
  min-height: 2.125rem;
  padding: 0 var(--space-3);
  border: none;
  border-radius: var(--radius-sm);
  background: transparent;
  color: var(--color-label-primary);
  font-family: var(--font-mono);
  font-size: var(--text-footnote);
  outline: none;
}

.rp-dw__addr-edit-btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  min-width: 1.875rem;
  min-height: 1.875rem;
  border: none;
  border-radius: var(--radius-xs);
  background: transparent;
  color: var(--color-label-secondary);
  cursor: pointer;
  flex-shrink: 0;
}

.rp-dw__addr-edit-btn:hover {
  background-color: var(--color-bg-secondary);
  color: var(--color-label-primary);
}

.rp-dw__breadcrumbs {
  flex: 1;
  min-width: 0;
  display: flex;
  align-items: center;
  overflow-x: auto;
  padding: var(--space-1) 0;
}

.rp-dw__crumb-sep {
  color: var(--color-label-group);
  flex-shrink: 0;
}

.rp-dw__crumb {
  border: 1px solid transparent;
  background: transparent;
  color: var(--color-label-secondary);
  font-size: var(--text-footnote);
  font-weight: 500;
  padding: 0.125rem var(--space-2);
  border-radius: var(--radius-xs);
  white-space: nowrap;
  cursor: pointer;
}

.rp-dw__crumb:hover {
  background-color: var(--color-bg-secondary);
  color: var(--color-label-primary);
}

.rp-dw__crumb--root {
  font-family: var(--font-mono);
}

.rp-dw__crumb--current {
  color: var(--color-label-primary);
  font-weight: 700;
}

.rp-dw__crumb--drop-target {
  background-color: var(--color-accent-tint);
  border-color: var(--color-accent);
  color: var(--color-accent-text);
}

.rp-dw__crumb--drop-forbidden {
  background-color: var(--color-red-tint);
  border-color: var(--color-red);
  color: var(--color-red-text);
}

.rp-dw__command-bar {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-2);
}

.rp-dw__cmd-group {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--space-1);
}

.rp-dw__cmd-sep {
  width: 1px;
  height: 1.25rem;
  margin: 0 var(--space-1);
  background-color: var(--color-separator);
}

.rp-dw__tools-group {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--space-2);
}

.rp-dw__tool-btn--danger:not(:disabled) {
  color: var(--color-red-text);
}

.rp-dw__ro-banner {
  display: flex;
  align-items: center;
  gap: var(--space-2);
  padding: var(--space-2) var(--space-3);
  border-radius: var(--radius-sm);
  border: 1px solid var(--color-orange);
  background-color: var(--color-bg-tertiary);
  color: var(--color-orange-text);
  font-size: var(--text-footnote);
}

.rp-dw__ro-icon {
  flex-shrink: 0;
}

.rp-dw__statusbar {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-2) var(--space-3);
  padding: var(--space-1) var(--space-3);
  border-radius: var(--radius-sm);
  border: 1px solid var(--color-separator);
  background-color: var(--color-bg-tertiary);
  color: var(--color-label-secondary);
  font-size: var(--text-caption);
}

.rp-dw__status-left {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--space-3);
  min-width: 0;
}

.rp-dw__status-sep {
  color: var(--color-label-primary);
  font-weight: 600;
}

.rp-dw__status-clip {
  color: var(--color-accent-text);
  font-weight: 600;
}

.rp-dw__status-actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--space-2);
  margin-left: auto;
}

.rp-dw__status-quota {
  color: var(--color-label-secondary);
}

.rp-dw__status-crypt {
  display: inline-flex;
  align-items: center;
  gap: var(--space-1);
  padding: 0.125rem var(--space-2);
  border-radius: var(--radius-pill);
  background-color: var(--color-green-tint);
  color: var(--color-green-text);
  font-weight: 600;
}

.rp-dw__status-btn {
  display: inline-flex;
  align-items: center;
  gap: var(--space-1);
  min-height: 1.75rem;
  padding: 0 var(--space-2);
  border-radius: var(--radius-xs);
  border: 1px solid var(--color-separator);
  background-color: var(--color-bg-secondary);
  color: var(--color-label-primary);
  font-size: var(--text-caption);
  font-weight: 600;
  cursor: pointer;
  transition: background-color var(--dur-fast) var(--ease-press),
    border-color var(--dur-fast) var(--ease-press);
}

.rp-dw__status-btn:disabled {
  opacity: 0.45;
  cursor: not-allowed;
}

.rp-dw__status-btn--primary {
  background-color: var(--color-accent);
  border-color: var(--color-accent);
  color: var(--color-accent-contrast);
}

.rp-dw__status-btn--mounted {
  background-color: var(--color-bg-secondary);
  border-color: var(--color-separator);
  color: var(--color-label-primary);
}

.rp-dw__status-btn--warn {
  background-color: var(--color-orange-tint);
  border-color: var(--color-orange);
  color: var(--color-orange-text);
}

.rp-dw__status-icon-btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  min-width: 1.75rem;
  min-height: 1.75rem;
  border: 1px solid transparent;
  border-radius: var(--radius-xs);
  background: transparent;
  color: var(--color-label-secondary);
  cursor: pointer;
}

.rp-dw__status-icon-btn:hover {
  background-color: var(--color-bg-secondary);
  border-color: var(--color-separator);
  color: var(--color-label-primary);
}

.rp-dw__del-list {
  margin: 0;
  padding-left: var(--space-4);
  font-size: var(--text-footnote);
  color: var(--color-label-primary);
  display: flex;
  flex-direction: column;
  gap: 0.125rem;
}

@media (max-width: 767px) {
  .rp-dw__address-row {
    flex-wrap: wrap;
  }
  .rp-dw__address-bar {
    flex: 1 1 100%;
    order: 2;
  }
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
