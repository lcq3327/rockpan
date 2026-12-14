<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import {
  ChevronDown,
  ChevronUp,
  Cloud,
  ExternalLink,
  HardDrive,
  Lock,
  Plus,
  QrCode,
  Settings,
  ShieldAlert,
  Upload,
  Wrench
} from 'lucide-vue-next'
import {
  api,
  encodeVFSURLPath,
  formatByteSize,
  type DriveConnectCatalogResponse,
  type DriveEntityDTO,
  type DriveFileEntryDTO,
  type DrivePermissionsDTO,
  type MountIssueHintDTO,
  type MountItem,
  type SearchHitDTO,
  type TempShareMountItem
} from '../api/client'
import type { DriveTreeController } from '../composables/useDriveTree'
import { joinDriveVFSPath, useFileOperations } from '../composables/useFileOperations'
import { useFileSelection } from '../composables/useFileSelection'
import {
  normalizeRelPath,
  useWorkspaceNavigation,
  type ActiveMountRootInfo,
  type UnifiedBreadcrumbItem,
  type WorkspaceLocation
} from '../composables/useWorkspaceNavigation'
import FilePreviewModal from '../components/FilePreviewModal.vue'
import OpLogSheet from '../components/OpLogSheet.vue'
import RpContextMenu, { type ContextMenuAction } from '../components/RpContextMenu.vue'
import RpFileBrowserSheet from '../components/RpFileBrowserSheet.vue'
import RpSheet from '../components/RpSheet.vue'
import RpVirtualFileList, { type InternalDragPayload } from '../components/RpVirtualFileList.vue'
import UnifiedRootView from '../components/workspace/UnifiedRootView.vue'
import WorkspaceActionBar from '../components/workspace/WorkspaceActionBar.vue'
import WorkspaceDialogs from '../components/workspace/WorkspaceDialogs.vue'
import WorkspaceTopBar from '../components/workspace/WorkspaceTopBar.vue'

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
    location: WorkspaceLocation
    tree: DriveTreeController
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
  navigate: [loc: WorkspaceLocation]
  openAddDrive: [driver?: string]
  openDriveSettings: [driveId: string]
  openDrawer: []
  reload: []
  selectFile: [payload: { drive: DriveEntityDTO; entry: DriveFileEntryDTO } | null]
  openProperties: [payload: { drive: DriveEntityDTO; entry: DriveFileEntryDTO }]
  internalDragChange: [payload: InternalDragPayload | null]
  navigateTransfers: []
  cloudEnqueued: []
  notify: [tone: 'info' | 'success' | 'warn' | 'error', msg: string]
}>()

// 欢迎页目录与导入状态
const catalog = ref<DriveConnectCatalogResponse | null>(null)
const showExtendedWelcome = ref(false)
const showImportPairSheet = ref(false)
const pairURIInput = ref('')
const pairReadOnly = ref(true)
const pairBusy = ref(false)

// 当前目录数据与视图设置
const parentPath = ref('/')
const breadcrumbs = ref<Array<{ label: string; path: string }>>([])
const rawEntries = ref<DriveFileEntryDTO[]>([])
const loadingFiles = ref(false)
const filesError = ref('')
const allowDelete = ref(false)
const filesMountMeta = ref<{ driveId: string; mounted: boolean; letter: string } | null>(null)
let dirFetchSeq = 0
let lastLoadedDriveId = ''

const sortBy = ref<'name' | 'size' | 'mtime'>('name')
const sortOrder = ref<'asc' | 'desc'>('asc')
const viewMode = ref<'list' | 'grid'>(
  (localStorage.getItem('rockpan_file_view') as 'list' | 'grid') || 'list'
)
const filterQuery = ref('')
const pendingSearchJump = ref<{ driveId: string; dir: string; selectPath: string } | null>(null)

// DOM Refs & 指针精度检测
const topBarRef = ref<InstanceType<typeof WorkspaceTopBar> | null>(null)
const virtualListRef = ref<InstanceType<typeof RpVirtualFileList> | null>(null)
const fileInputEl = ref<HTMLInputElement | null>(null)
const showOpLogSheet = ref(false)
const workspaceDragDepth = ref(0)
const isCoarsePointer = ref(
  typeof window !== 'undefined' ? window.matchMedia('(pointer: coarse)').matches : false
)

// 预览弹窗 & 右键菜单
const previewOpen = ref(false)
const previewEntry = ref<DriveFileEntryDTO | null>(null)
const ctxMenu = ref<{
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

// 新建 / 重命名 / 删除弹窗状态
const showMkdirSheet = ref(false)
const mkdirName = ref('')
const showNewFileSheet = ref(false)
const newFileName = ref('')
const showRenameSheet = ref(false)
const renameTarget = ref<DriveFileEntryDTO | null>(null)
const renameInput = ref('')
const deleteSheet = ref<{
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

const locationRef = computed(() => props.location)
const activeDrive = computed<DriveEntityDTO | null>(() => {
  const loc = props.location
  if (loc.kind !== 'drive') return null
  return props.drives.find((d) => d.id === loc.driveId) ?? null
})
const currentPath = computed(() =>
  props.location.kind === 'drive' ? normalizeRelPath(props.location.path) : '/'
)

const nav = useWorkspaceNavigation(locationRef, (nextLoc) => emit('navigate', nextLoc))

const filteredEntries = computed(() => {
  const q = filterQuery.value.trim().toLowerCase()
  if (!q) return rawEntries.value
  return rawEntries.value.filter((ent) => ent.name.toLowerCase().includes(q))
})

const sel = useFileSelection({
  filteredEntries,
  activeDrive,
  onSelectFile: (p) => emit('selectFile', p)
})

const ops = useFileOperations({
  drives: computed(() => props.drives),
  mounts: computed(() => props.mounts),
  tempMounts: computed(() => props.tempMounts),
  activeDrive,
  currentPath,
  allowDelete,
  onReload: () => emit('reload'),
  onRefreshDirectory: async (targetPath) => {
    await fetchDirectory(targetPath)
  },
  onTreeMutated: (driveId, dirPath) => {
    void props.tree.invalidatePath(driveId, dirPath)
  },
  onNotify: (t, m) => emit('notify', t, m),
  onNavigateTransfers: () => emit('navigateTransfers'),
  onCloudEnqueued: () => emit('cloudEnqueued'),
  onInternalDragChange: (p) => emit('internalDragChange', p)
})

const isWorkspaceDragging = computed(() => workspaceDragDepth.value > 0)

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

const activeMountRoot = computed<ActiveMountRootInfo>(() => {
  const drv = activeDrive.value
  const freshMeta =
    filesMountMeta.value && filesMountMeta.value.driveId === drv?.id ? filesMountMeta.value : null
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
const canCreateFile = computed(
  () => !isHardReadOnly.value && (drivePerms.value?.can_create_file ?? true)
)
const canUpload = computed(() => !isHardReadOnly.value && (drivePerms.value?.can_upload ?? true))
const canRename = computed(() => !isHardReadOnly.value && (drivePerms.value?.can_rename ?? true))
const canMove = computed(() => !isHardReadOnly.value && (drivePerms.value?.can_move ?? true))
const canCopyHere = computed(
  () =>
    !isHardReadOnly.value &&
    ((drivePerms.value?.can_upload ?? true) || (drivePerms.value?.can_mkdir ?? true))
)
const canDeleteEntry = computed(() => {
  if (isHardReadOnly.value) return false
  const p = drivePerms.value
  if (!p) return true
  return p.delete_gate_enabled ? p.can_delete : true
})

function disabledReasonFor(
  op: 'mkdir' | 'create_file' | 'upload' | 'rename' | 'move' | 'delete' | 'paste'
): string {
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
  return (
    ops.mountHintDetail.value ||
    activeDrive.value?.mount_issue_hint ||
    props.mountIssueHint ||
    null
  )
})

async function loadWelcomeCatalog() {
  if (catalog.value) return
  try {
    catalog.value = await api.getDriveConnectCatalog()
  } catch {
    // fallback cards already provided
  }
}

watch(
  () => props.drives.length,
  (len) => {
    if (len === 0) void loadWelcomeCatalog()
  },
  { immediate: true }
)

watch(viewMode, (m) => {
  localStorage.setItem('rockpan_file_view', m)
})

async function fetchDirectory(targetPath: string) {
  const drv = activeDrive.value
  if (!drv) return

  const seq = ++dirFetchSeq
  loadingFiles.value = true
  filesError.value = ''
  sel.selectedPaths.value = []
  topBarRef.value?.cancelAddressEdit()
  emit('selectFile', null)

  try {
    const res = await api.listDriveFiles(drv.id, {
      path: normalizeRelPath(targetPath),
      sort_by: sortBy.value,
      order: sortOrder.value
    })
    if (seq !== dirFetchSeq || activeDrive.value?.id !== drv.id) return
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

    const pending = pendingSearchJump.value
    if (pending && pending.driveId === drv.id && normalizeRelPath(pending.dir) === normalizeRelPath(targetPath)) {
      pendingSearchJump.value = null
      if (pending.selectPath) {
        sel.selectedPaths.value = [pending.selectPath]
        const matched = rawEntries.value.find((e) => e.path === pending.selectPath)
        if (matched) {
          emit('selectFile', { drive: drv, entry: matched })
        }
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
  [
    () => props.location.kind,
    () => (props.location.kind === 'drive' ? props.location.driveId : ''),
    () => (props.location.kind === 'drive' ? normalizeRelPath(props.location.path) : '/'),
    () => Boolean(activeDrive.value)
  ],
  ([kind, driveId, path, hasDrive]) => {
    if (kind !== 'drive' || !driveId || !hasDrive) {
      dirFetchSeq += 1
      lastLoadedDriveId = ''
      filesMountMeta.value = null
      rawEntries.value = []
      breadcrumbs.value = []
      sel.selectedPaths.value = []
      previewOpen.value = false
      previewEntry.value = null
      emit('selectFile', null)
      return
    }
    if (driveId !== lastLoadedDriveId) {
      lastLoadedDriveId = driveId
      filesMountMeta.value = null
      filterQuery.value = ''
      previewOpen.value = false
      previewEntry.value = null
    }
    void fetchDirectory(path)
  },
  { immediate: true }
)

watch([sortBy, sortOrder], () => {
  if (props.location.kind === 'drive' && activeDrive.value) {
    void fetchDirectory(currentPath.value)
  }
})

function handleRefresh() {
  if (props.location.kind === 'root') {
    emit('reload')
    return
  }
  if (activeDrive.value) {
    void props.tree.invalidatePath(activeDrive.value.id, currentPath.value)
    void fetchDirectory(currentPath.value)
  }
}

function handleEntryOpen(entry: DriveFileEntryDTO) {
  if (!activeDrive.value) return
  if (entry.is_dir) {
    emit('navigate', {
      kind: 'drive',
      driveId: activeDrive.value.id,
      path: normalizeRelPath(entry.path)
    })
  } else {
    previewEntry.value = entry
    previewOpen.value = true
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
  if (target) previewEntry.value = target
}

function openPropertiesForEntry(preferred?: DriveFileEntryDTO | null) {
  const drv = activeDrive.value
  if (!drv) return
  let target = preferred ?? null
  if (!target && sel.selectedEntries.value.length > 0) {
    target = sel.selectedEntries.value[0]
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

function openMkdirModal() {
  if (!canMkdir.value) {
    emit('notify', 'warn', disabledReasonFor('mkdir'))
    return
  }
  mkdirName.value = ''
  showMkdirSheet.value = true
}

function openNewFileModal() {
  if (!canCreateFile.value) {
    emit('notify', 'warn', disabledReasonFor('create_file'))
    return
  }
  newFileName.value = ''
  showNewFileSheet.value = true
}

function openRenameForSelected(preferred?: DriveFileEntryDTO | null) {
  const target = preferred ?? (sel.selectedEntries.value.length === 1 ? sel.selectedEntries.value[0] : null)
  if (!target) return
  if (!canRename.value) {
    emit('notify', 'warn', disabledReasonFor('rename'))
    return
  }
  renameTarget.value = target
  renameInput.value = target.name
  showRenameSheet.value = true
}

function openDeleteForEntries(entries: DriveFileEntryDTO[]) {
  if (entries.length === 0) return
  if (isHardReadOnly.value || !canDeleteEntry.value) {
    emit('notify', 'warn', disabledReasonFor('delete'))
    return
  }
  deleteSheet.value = {
    open: true,
    entries,
    confirmInput: '',
    enablingDelete: false
  }
}

function copySelectionToClipboard() {
  const drv = activeDrive.value
  if (!drv || sel.selectedEntries.value.length === 0) return
  ops.clipboard.value = {
    mode: 'copy',
    driveId: drv.id,
    paths: sel.selectedEntries.value.map((e) => e.path),
    names: sel.selectedEntries.value.map((e) => e.name)
  }
  emit('notify', 'info', `已复制 ${ops.clipboard.value.paths.length} 个项目（Ctrl+V 可粘贴）`)
}

function cutSelectionToClipboard() {
  const drv = activeDrive.value
  if (!drv || sel.selectedEntries.value.length === 0) return
  if (!canMove.value) {
    emit('notify', 'warn', disabledReasonFor('move'))
    return
  }
  ops.clipboard.value = {
    mode: 'cut',
    driveId: drv.id,
    paths: sel.selectedEntries.value.map((e) => e.path),
    names: sel.selectedEntries.value.map((e) => e.name)
  }
  emit('notify', 'info', `已剪切 ${ops.clipboard.value.paths.length} 个项目（Ctrl+V 移动至目标位置）`)
}

async function pasteClipboardToDir(targetRelDir: string) {
  const cb = ops.clipboard.value
  const drv = activeDrive.value
  if (!cb || cb.paths.length === 0 || !drv) return
  if (isHardReadOnly.value || !canCopyHere.value) {
    emit('notify', 'warn', disabledReasonFor('paste'))
    return
  }
  await ops.executeBatchTransfer({
    sourceDriveId: cb.driveId,
    paths: cb.paths,
    targetDrive: drv,
    targetRelDir,
    mode: cb.mode === 'cut' ? 'move' : 'copy',
    fromClipboardCut: cb.mode === 'cut'
  })
}

async function handleBreadcrumbDrop(payload: {
  crumb: UnifiedBreadcrumbItem
  sourceDriveId: string
  paths: string[]
  copy: boolean
}) {
  const targetDrv = props.drives.find((d) => d.id === payload.crumb.driveId)
  if (!targetDrv) return
  await ops.executeBatchTransfer({
    sourceDriveId: payload.sourceDriveId,
    paths: payload.paths,
    targetDrive: targetDrv,
    targetRelDir: payload.crumb.path,
    mode: payload.copy ? 'copy' : 'move'
  })
}

async function handleDropOnFolder(payload: {
  targetFolder: DriveFileEntryDTO
  sourceDriveId: string
  paths: string[]
  copy: boolean
}) {
  if (!activeDrive.value) return
  await ops.executeBatchTransfer({
    sourceDriveId: payload.sourceDriveId || activeDrive.value.id,
    paths: payload.paths,
    targetDrive: activeDrive.value,
    targetRelDir: payload.targetFolder.path,
    mode: payload.copy ? 'copy' : 'move'
  })
}

async function handleExternalDropToDrive(payload: {
  targetDrive: DriveEntityDTO
  targetRelDir?: string
  sourceDriveId: string
  paths: string[]
  copy: boolean
}) {
  const srcDriveId = payload.sourceDriveId || activeDrive.value?.id || ''
  if (!srcDriveId) return
  await ops.executeBatchTransfer({
    sourceDriveId: srcDriveId,
    paths: payload.paths,
    targetDrive: payload.targetDrive,
    targetRelDir: payload.targetRelDir || '/',
    mode: payload.copy || srcDriveId !== payload.targetDrive.id ? 'copy' : 'move'
  })
}

defineExpose({ handleExternalDropToDrive })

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
  await ops.executeUploadQueue(
    files.map((file) => ({ relDir: currentPath.value, file })),
    []
  )
}

function handleDragEnter(ev: DragEvent) {
  if (props.location.kind !== 'drive' || !activeDrive.value) return
  if (ops.isInternalDragEvent(ev) || !canUpload.value) return
  if (ev.dataTransfer?.types?.includes('Files')) {
    ev.preventDefault()
    workspaceDragDepth.value += 1
  }
}

function handleDragOver(ev: DragEvent) {
  if (props.location.kind !== 'drive' || !activeDrive.value) return
  if (ops.isInternalDragEvent(ev) || !canUpload.value) return
  if (ev.dataTransfer?.types?.includes('Files')) {
    ev.preventDefault()
  }
}

function handleDragLeave(ev: DragEvent) {
  if (props.location.kind !== 'drive' || ops.isInternalDragEvent(ev)) return
  workspaceDragDepth.value = Math.max(0, workspaceDragDepth.value - 1)
}

async function handleWorkspaceDrop(ev: DragEvent) {
  if (props.location.kind !== 'drive' || !activeDrive.value) return
  if (ops.isInternalDragEvent(ev)) return
  workspaceDragDepth.value = 0
  if (!canUpload.value) {
    emit('notify', 'warn', disabledReasonFor('upload'))
    return
  }
  const dt = ev.dataTransfer
  if (!dt) return
  ev.preventDefault()
  const collected = await ops.collectDroppedLocalFiles(dt, currentPath.value)
  if (collected.uploads.length > 0) {
    await ops.executeUploadQueue(collected.uploads, collected.dirsToCreate)
  }
}

async function handleMenuAction(action: ContextMenuAction, entry: DriveFileEntryDTO | null) {
  const drv = activeDrive.value
  if (!drv) return

  if (action === 'new_folder') return openMkdirModal()
  if (action === 'new_file') return openNewFileModal()
  if (action === 'upload') return triggerFileUploadInput()
  if (action === 'refresh') return void fetchDirectory(currentPath.value)
  if (action === 'paste_clipboard') return void pasteClipboardToDir(currentPath.value)
  if (action === 'paste_into_folder' && entry?.is_dir) return void pasteClipboardToDir(entry.path)
  if (action === 'select_all') return sel.handleSelectAll()
  if (action === 'clear_selection') return sel.handleClearSelection()
  if (action === 'properties') return openPropertiesForEntry(entry)
  if (action === 'copy_clipboard') {
    if (sel.selectedEntries.value.length === 0 && entry) {
      sel.selectedPaths.value = [entry.path]
    }
    return copySelectionToClipboard()
  }
  if (action === 'cut_clipboard') {
    if (sel.selectedEntries.value.length === 0 && entry) {
      sel.selectedPaths.value = [entry.path]
    }
    return cutSelectionToClipboard()
  }

  const batchTargets =
    sel.selectedEntries.value.length > 1 && (!entry || sel.selectedPaths.value.includes(entry.path))
      ? sel.selectedEntries.value
      : entry
        ? [entry]
        : sel.selectedEntries.value
  if (batchTargets.length === 0) return
  const primary = batchTargets[0]

  if (action === 'open') {
    emit('navigate', { kind: 'drive', driveId: drv.id, path: normalizeRelPath(primary.path) })
    return
  }
  if (action === 'preview') return openPreviewForEntry(primary)
  if (action === 'rename') return openRenameForSelected(primary)
  if (action === 'delete') return openDeleteForEntries(batchTargets)

  if (action === 'download') {
    Object.assign(ops.pickerState, {
      purpose: 'download',
      source: 'local',
      initialPath: localStorage.getItem('rockpan_last_dl_dir') || '',
      title:
        batchTargets.length > 1
          ? `选择「${batchTargets.length} 个选中项」保存位置`
          : `选择「${primary.name}」保存位置`,
      confirmLabel: '开始下载到此目录',
      targetEntry: primary,
      targetEntries: batchTargets,
      open: true
    })
    return
  }

  if (action === 'stream_play') {
    Object.assign(ops.pickerState, {
      purpose: 'stream_play',
      source: 'local',
      initialPath: localStorage.getItem('rockpan_last_dl_dir') || '',
      title: `选择「${primary.name}」边下边播缓存目录`,
      confirmLabel: '启动边下边播',
      targetEntry: primary,
      targetEntries: [primary],
      open: true
    })
    return
  }

  let rootVFS = ''
  let vfsPath = ''
  try {
    rootVFS = await ops.resolveDriveVFSRoot(drv)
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
    Object.assign(ops.pickerState, {
      purpose: 'move',
      source: 'vfs',
      initialPath: rootVFS,
      title:
        batchTargets.length > 1 ? `将 ${batchTargets.length} 项移动到…` : `将「${primary.name}」移动到…`,
      confirmLabel: '移动到此处',
      targetEntry: primary,
      targetEntries: batchTargets,
      open: true
    })
    return
  }

  if (action === 'copy_to') {
    Object.assign(ops.pickerState, {
      purpose: 'copy_to',
      source: 'vfs',
      initialPath: '/',
      title:
        batchTargets.length > 1
          ? `将 ${batchTargets.length} 项跨盘复制到…`
          : `将「${primary.name}」跨盘复制到…`,
      confirmLabel: '复制到此网盘目录',
      targetEntry: primary,
      targetEntries: batchTargets,
      open: true
    })
  }
}

async function handleCreateFolderSubmit() {
  if (await ops.createFolder(mkdirName.value)) {
    showMkdirSheet.value = false
    mkdirName.value = ''
  }
}

async function handleCreateFileSubmit() {
  if (await ops.createEmptyFile(newFileName.value)) {
    showNewFileSheet.value = false
    newFileName.value = ''
  }
}

async function handleRenameSubmit() {
  if (await ops.confirmRename(renameTarget.value, renameInput.value)) {
    showRenameSheet.value = false
  }
}

async function handleEnableDeleteGate() {
  deleteSheet.value.enablingDelete = true
  try {
    await ops.enableAllowDelete()
  } finally {
    deleteSheet.value.enablingDelete = false
  }
}

async function handleDeleteSubmit() {
  if (await ops.executeDelete(deleteSheet.value.entries)) {
    deleteSheet.value.open = false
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

async function copyHintCommand(cmd: string) {
  try {
    await navigator.clipboard.writeText(cmd)
    emit('notify', 'success', '修复命令已复制到剪贴板')
  } catch {
    emit('notify', 'warn', '请手动选中命令文本复制')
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

  if (props.location.kind === 'drive' && activeDrive.value?.id === hit.drive_id && normalizeRelPath(targetDir) === currentPath.value) {
    filterQuery.value = ''
    await fetchDirectory(targetDir)
    if (selectTarget) {
      sel.selectedPaths.value = [selectTarget]
      const matched = rawEntries.value.find((e) => e.path === selectTarget)
      if (matched && activeDrive.value) {
        emit('selectFile', { drive: activeDrive.value, entry: matched })
      }
    }
    return
  }

  pendingSearchJump.value = {
    driveId: hit.drive_id,
    dir: normalizeRelPath(targetDir),
    selectPath: selectTarget
  }
  emit('navigate', { kind: 'drive', driveId: hit.drive_id, path: normalizeRelPath(targetDir) })
}

function isEditableInputEl(target: EventTarget | null): boolean {
  const active = (target instanceof HTMLElement ? target : document.activeElement) as HTMLElement | null
  if (!active) return false
  const tag = active.tagName
  return tag === 'INPUT' || tag === 'TEXTAREA' || tag === 'SELECT' || Boolean(active.isContentEditable)
}

function hasBlockingModalOpen(): boolean {
  return Boolean(
    previewOpen.value ||
      ctxMenu.value.open ||
      ops.conflictDialog.open ||
      showMkdirSheet.value ||
      showNewFileSheet.value ||
      showRenameSheet.value ||
      deleteSheet.value.open ||
      ops.showMountHintSheet.value ||
      ops.pickerState.open ||
      showImportPairSheet.value ||
      showOpLogSheet.value
  )
}

function handleGlobalKeydown(ev: KeyboardEvent) {
  if (props.drives.length === 0) return
  const key = ev.key.toLowerCase()
  const ctrlOrMeta = ev.ctrlKey || ev.metaKey
  const inInput = isEditableInputEl(ev.target)
  const modalOpen = hasBlockingModalOpen()

  if (ctrlOrMeta && key === 'f') {
    ev.preventDefault()
    topBarRef.value?.focusSearch()
    return
  }
  if ((ev.altKey && key === 'd') || (ctrlOrMeta && key === 'l')) {
    if (!modalOpen) {
      ev.preventDefault()
      topBarRef.value?.enterAddressEdit()
    }
    return
  }
  if (ev.key === 'Escape') {
    if (topBarRef.value?.addressEditing) {
      ev.preventDefault()
      topBarRef.value.cancelAddressEdit()
      return
    }
    if (topBarRef.value?.closeSearchPopover()) {
      ev.preventDefault()
      return
    }
    if (!modalOpen && !inInput) {
      if (sel.selectedPaths.value.length > 0) {
        ev.preventDefault()
        sel.handleClearSelection()
        return
      }
      if (ops.clipboard.value) {
        ev.preventDefault()
        ops.clipboard.value = null
        emit('notify', 'info', '已清空云端剪贴板')
        return
      }
    }
    return
  }

  if (modalOpen) return

  if (ev.altKey && ev.key === 'ArrowLeft') {
    ev.preventDefault()
    nav.goBack()
    return
  }
  if (ev.altKey && ev.key === 'ArrowRight') {
    ev.preventDefault()
    nav.goForward()
    return
  }
  if (ev.altKey && ev.key === 'ArrowUp') {
    ev.preventDefault()
    nav.goUp()
    return
  }

  if (inInput || topBarRef.value?.addressEditing) return

  if (ev.key === 'F5' || (ctrlOrMeta && key === 'r')) {
    ev.preventDefault()
    handleRefresh()
    return
  }
  if (ev.key === 'Backspace' && !ctrlOrMeta && !ev.altKey) {
    ev.preventDefault()
    nav.goUp()
    return
  }

  if (props.location.kind !== 'drive' || !activeDrive.value) return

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
  if (ctrlOrMeta && ev.shiftKey && key === 'n') {
    ev.preventDefault()
    openMkdirModal()
    return
  }
  if (ctrlOrMeta && !ev.shiftKey && key === 'a') {
    ev.preventDefault()
    sel.handleSelectAll()
    return
  }
  if (ctrlOrMeta && !ev.shiftKey && key === 'c' && sel.selectedEntries.value.length > 0) {
    ev.preventDefault()
    copySelectionToClipboard()
    return
  }
  if (ctrlOrMeta && !ev.shiftKey && key === 'x' && sel.selectedEntries.value.length > 0) {
    ev.preventDefault()
    cutSelectionToClipboard()
    return
  }
  if (ctrlOrMeta && !ev.shiftKey && key === 'v' && ops.clipboard.value?.paths.length) {
    ev.preventDefault()
    void pasteClipboardToDir(currentPath.value)
    return
  }
  if (ev.key === 'F2' && !ctrlOrMeta && !ev.altKey && sel.selectedEntries.value.length === 1) {
    ev.preventDefault()
    openRenameForSelected()
    return
  }
  if (ev.key === 'Delete' && !ctrlOrMeta && !ev.altKey && sel.selectedEntries.value.length > 0) {
    ev.preventDefault()
    openDeleteForEntries(sel.selectedEntries.value)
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

  if (ev.key === 'Enter' && !ev.defaultPrevented && !ctrlOrMeta && !ev.altKey && sel.selectedEntries.value.length === 1) {
    ev.preventDefault()
    handleEntryOpen(sel.selectedEntries.value[0])
    return
  }
  if (ev.key === ' ' && !ev.defaultPrevented && !ctrlOrMeta && !ev.altKey && sel.selectedEntries.value.length === 1) {
    const target = sel.selectedEntries.value[0]
    if (!target.is_dir) {
      ev.preventDefault()
      openPreviewForEntry(target)
    }
  }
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
          <Cloud :size="28" :stroke-width="1.6" />
        </div>
        <div class="rp-welcome__version">
          <span class="rp-welcome__version-pill rp-tabular" aria-label="当前版本">
            RockPan {{ appVersion }}
          </span>
        </div>
        <h1 class="rp-welcome__title">连接您的第一个云端网盘</h1>
        <p class="rp-welcome__sub">
          选择一个常用网盘扫码或浏览器一键授权，随后即可在「全部网盘」统一目录树中跨盘浏览、搜索与拖放整理。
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
            <HardDrive :size="18" :stroke-width="1.6" class="rp-welcome__card-icon" />
            <span class="rp-welcome__card-badge">{{ card.badge }}</span>
          </div>
          <div class="rp-welcome__card-name">{{ card.name }}</div>
          <div class="rp-welcome__card-desc">{{ card.tagline }}</div>
        </button>
      </div>

      <div class="rp-welcome__extended">
        <button
          type="button"
          class="rp-btn rp-btn--ghost rp-btn--sm rp-welcome__ext-toggle"
          @click="showExtendedWelcome = !showExtendedWelcome"
        >
          <span>更多扩展网盘</span>
          <ChevronUp v-if="showExtendedWelcome" :size="15" :stroke-width="1.6" />
          <ChevronDown v-else :size="15" :stroke-width="1.6" />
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
              <HardDrive :size="18" :stroke-width="1.6" class="rp-welcome__card-icon" />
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
          <QrCode :size="16" :stroke-width="1.6" />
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

  <!-- 二、虚拟统一网盘工作区（全部网盘聚合根 + 单盘文件管理） -->
  <section
    v-else
    class="rp-dw"
    aria-label="网盘聚合工作区"
    @dragenter="handleDragEnter"
    @dragover="handleDragOver"
    @dragleave="handleDragLeave"
    @drop="handleWorkspaceDrop"
  >
    <!-- 手机端无侧边栏时的顶部快速切换条（包含全部网盘与各盘胶囊） -->
    <div v-if="layoutMode === 'phone'" class="rp-dw__phone-switcher">
      <div class="rp-dw__phone-pills">
        <button
          type="button"
          class="rp-dw__phone-pill"
          :class="{ 'rp-dw__phone-pill--active': location.kind === 'root' }"
          @click="emit('navigate', { kind: 'root' })"
        >
          <span>全部网盘</span>
        </button>
        <button
          v-for="drv in drives"
          :key="drv.id"
          type="button"
          class="rp-dw__phone-pill"
          :class="{
            'rp-dw__phone-pill--active': location.kind === 'drive' && activeDrive?.id === drv.id,
            'rp-dw__phone-pill--unavailable': isDriveUnavailable(drv)
          }"
          @click="emit('navigate', { kind: 'drive', driveId: drv.id, path: '/' })"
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
        <Plus :size="17" :stroke-width="1.7" />
      </button>
    </div>

    <!-- 统一路径顶栏与右侧固定全盘搜索 -->
    <WorkspaceTopBar
      ref="topBarRef"
      :layout-mode="layoutMode"
      :location="location"
      :drives="drives"
      :active-drive="activeDrive"
      :active-mount-root="activeMountRoot"
      :can-go-back="nav.canGoBack.value"
      :can-go-forward="nav.canGoForward.value"
      :can-go-up="nav.canGoUp.value"
      :loading="location.kind === 'root' ? loadingDrives : loadingFiles"
      :filter-query="filterQuery"
      :is-current-path-in-crypt-scope="isCurrentPathInCryptScope"
      :can-copy-here="canCopyHere"
      :disabled-paste-reason="disabledReasonFor('paste')"
      :internal-drag="ops.internalDrag.value"
      @open-drawer="emit('openDrawer')"
      @go-back="nav.goBack"
      @go-forward="nav.goForward"
      @go-up="nav.goUp"
      @refresh="handleRefresh"
      @navigate="emit('navigate', $event)"
      @drop-on-breadcrumb="handleBreadcrumbDrop"
      @update:filter-query="filterQuery = $event"
      @search-jump="handleSearchJump"
      @notify="(t, m) => emit('notify', t, m)"
    />

    <!-- A. 「全部网盘」聚合根视图 -->
    <UnifiedRootView
      v-if="location.kind === 'root' || !activeDrive"
      :drives="drives"
      :layout-mode="layoutMode"
      :internal-drag="ops.internalDrag.value"
      :is-mount-busy="ops.isMountBusy"
      :loading="loadingDrives"
      @open-drive="(id) => emit('navigate', { kind: 'drive', driveId: id, path: '/' })"
      @open-add-drive="emit('openAddDrive')"
      @open-drive-settings="(id) => emit('openDriveSettings', id)"
      @toggle-mount="ops.toggleMount"
      @reveal-mount="ops.revealMount"
      @reload="emit('reload')"
      @drop-on-drive="handleExternalDropToDrive"
      @drop-forbidden="(m) => emit('notify', 'warn', m)"
    />

    <!-- B. 单盘虚拟滚动文件管理工作区 -->
    <template v-else>
      <WorkspaceActionBar
        :total-count="filteredEntries.length"
        :selected-count="sel.selectedEntries.value.length"
        :selected-bytes="sel.selectedFileTotalBytes.value"
        :all-selected="sel.allVisibleSelected.value"
        :clipboard="ops.clipboard.value"
        :sort-by="sortBy"
        :sort-order="sortOrder"
        :view-mode="viewMode"
        :can-upload="canUpload"
        :can-mkdir="canMkdir"
        :can-create-file="canCreateFile"
        :can-rename="canRename"
        :can-move="canMove"
        :can-copy-here="canCopyHere"
        :can-delete="!isHardReadOnly && canDeleteEntry"
        :disabled-reason-for="disabledReasonFor"
        @upload="triggerFileUploadInput"
        @new-folder="openMkdirModal"
        @new-file="openNewFileModal"
        @paste="pasteClipboardToDir(currentPath)"
        @select-all="sel.handleSelectAll"
        @clear-selection="sel.handleClearSelection"
        @invert-selection="sel.handleInvertSelection"
        @download="sel.selectedEntries.value.length > 0 && handleMenuAction('download', sel.selectedEntries.value[0])"
        @copy="copySelectionToClipboard"
        @cut="cutSelectionToClipboard"
        @move="sel.selectedEntries.value.length > 0 && handleMenuAction('move', sel.selectedEntries.value[0])"
        @rename="openRenameForSelected()"
        @delete="openDeleteForEntries(sel.selectedEntries.value)"
        @properties="openPropertiesForEntry()"
        @open-op-log="showOpLogSheet = true"
        @open-drive-settings="emit('openDriveSettings', activeDrive.id)"
        @update:sort-by="sortBy = $event"
        @toggle-sort-order="sortOrder = sortOrder === 'asc' ? 'desc' : 'asc'"
        @update:view-mode="viewMode = $event"
      />

      <div v-if="isHardReadOnly" class="rp-dw__ro-banner" role="note">
        <ShieldAlert :size="15" :stroke-width="1.6" class="rp-dw__ro-icon" />
        <span>
          {{
            drivePerms?.read_only_reason ||
            '当前网盘为只读或临时分享模式，新建、重命名、移动、上传与删除已禁用（可复制导出到其他可写网盘）。'
          }}
        </span>
      </div>

      <input
        ref="fileInputEl"
        type="file"
        multiple
        class="rp-dw__hidden-input"
        @change="handleFileInputPicked"
      />

      <div v-if="ops.uploadProgress.active" class="rp-dw__upload-bar" role="status" aria-live="polite">
        <span>正在上传「{{ ops.uploadProgress.currentName }}」</span>
        <span class="rp-tabular">{{ ops.uploadProgress.done }} / {{ ops.uploadProgress.total }}</span>
      </div>

      <RpVirtualFileList
        ref="virtualListRef"
        :entries="filteredEntries"
        :view-mode="viewMode"
        :selected-paths="sel.selectedPaths.value"
        :drive-id="activeDrive.id"
        :can-drag="true"
        :can-drop-into-folder="canCopyHere"
        :drop-forbidden-reason="disabledReasonFor('paste')"
        :cut-paths="ops.activeCutPaths.value"
        :loading="loadingFiles"
        :error-message="filesError"
        :has-filter-query="Boolean(filterQuery.trim())"
        :is-coarse-pointer="isCoarsePointer || layoutMode !== 'desktop'"
        @select="sel.handleEntrySelect"
        @select-set="sel.handleEntrySelectSet"
        @toggle-item="sel.handleToggleItem"
        @toggle-select-all="sel.handleToggleSelectAll"
        @clear-selection="sel.handleClearSelection"
        @open="handleEntryOpen"
        @preview="openPreviewForEntry"
        @contextmenu="
          (p) =>
            (ctxMenu = {
              open: true,
              x: p.x,
              y: p.y,
              mode: sel.selectedPaths.value.length > 1 ? 'multi' : 'entry',
              entry: p.entry
            })
        "
        @blank-contextmenu="
          (p) => (ctxMenu = { open: true, x: p.x, y: p.y, mode: 'blank', entry: null })
        "
        @drag-start-entries="
          (p) => {
            ops.internalDrag.value = p
            emit('internalDragChange', p)
          }
        "
        @drag-end-entries="
          () => {
            ops.internalDrag.value = null
            emit('internalDragChange', null)
          }
        "
        @drop-on-folder="handleDropOnFolder"
        @drop-forbidden="(msg) => emit('notify', 'warn', msg)"
        @retry="fetchDirectory(currentPath)"
        @clear-filter="filterQuery = ''"
      />

      <footer class="rp-dw__statusbar" aria-label="目录状态信息">
        <div class="rp-dw__status-left">
          <span class="rp-tabular">
            共 {{ rawEntries.length }} 项<template v-if="filterQuery.trim()">（已筛选 {{ filteredEntries.length }}）</template>
          </span>
          <span v-if="sel.selectedEntries.value.length > 0" class="rp-dw__status-sep rp-tabular">
            已选 {{ sel.selectedEntries.value.length }} 项<template v-if="sel.selectedFileTotalBytes.value > 0">（{{ formatByteSize(sel.selectedFileTotalBytes.value) }}）</template>
          </span>
          <span v-if="ops.clipboard.value && ops.clipboard.value.paths.length > 0" class="rp-dw__status-clip">
            剪贴板：{{ ops.clipboard.value.mode === 'cut' ? '已剪切' : '已复制' }} {{ ops.clipboard.value.paths.length }} 项（Ctrl+V 粘贴 / Esc 清除）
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
            @click="ops.showMountHintSheet.value = true"
          >
            <Wrench :size="13" :stroke-width="1.6" />
            <span>修复挂载</span>
          </button>
          <button
            type="button"
            class="rp-dw__status-btn"
            :class="activeDrive.mounted ? 'rp-dw__status-btn--mounted' : 'rp-dw__status-btn--primary'"
            :disabled="ops.isMountBusy(activeDrive.id)"
            :title="activeDrive.mounted ? '点击断开本地盘符挂载' : '挂载为本地磁盘'"
            @click="ops.toggleMount(activeDrive)"
          >
            <HardDrive :size="13" :stroke-width="1.6" />
            <span class="rp-tabular">
              {{
                ops.isMountBusy(activeDrive.id)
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
            @click="ops.revealMount(activeDrive)"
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

      <div v-if="isWorkspaceDragging" class="rp-dw__drop-overlay" aria-hidden="true">
        <div class="rp-dw__drop-card">
          <Upload :size="30" :stroke-width="1.6" />
          <p class="rp-dw__drop-title">松开即可上传到「{{ currentPath === '/' ? '根目录' : currentPath }}」</p>
          <p class="rp-dw__drop-sub">支持单文件或整个本地文件夹；遇到同名文件将询问处理策略。</p>
        </div>
      </div>

      <RpContextMenu
        :open="ctxMenu.open"
        :x="ctxMenu.x"
        :y="ctxMenu.y"
        :mode="ctxMenu.mode"
        :entry="ctxMenu.entry"
        :selected-count="sel.selectedPaths.value.length"
        :read-only="activeDrive.read_only"
        :is-temp-share="activeDrive.is_temp_share"
        :permissions="drivePerms"
        :has-clipboard="Boolean(ops.clipboard.value && ops.clipboard.value.paths.length > 0)"
        :clipboard-mode="ops.clipboard.value?.mode ?? null"
        :clipboard-count="ops.clipboard.value?.paths.length ?? 0"
        @close="ctxMenu.open = false"
        @action="handleMenuAction"
      />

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

      <RpFileBrowserSheet
        :open="ops.pickerState.open"
        :source="ops.pickerState.source"
        mode="dir"
        :initial-path="ops.pickerState.initialPath"
        :title="ops.pickerState.title"
        :confirm-label="ops.pickerState.confirmLabel"
        @close="ops.pickerState.open = false"
        @confirm="ops.handlePickerConfirm"
      />

      <OpLogSheet
        :open="showOpLogSheet"
        @close="showOpLogSheet = false"
        @retried="fetchDirectory(currentPath)"
        @notify="(t, m) => emit('notify', t, m)"
      />
    </template>

    <!-- 共享工作区弹窗（含根节点下的挂载引导 & 单盘内所有文件操作弹窗） -->
    <WorkspaceDialogs
      :show-mkdir-sheet="showMkdirSheet"
      :mkdir-name="mkdirName"
      :show-new-file-sheet="showNewFileSheet"
      :new-file-name="newFileName"
      :show-rename-sheet="showRenameSheet"
      :rename-input="renameInput"
      :delete-open="deleteSheet.open"
      :delete-entries="deleteSheet.entries"
      :delete-confirm-input="deleteSheet.confirmInput"
      :allow-delete="allowDelete"
      :enabling-delete="deleteSheet.enablingDelete"
      :conflict-open="ops.conflictDialog.open"
      :conflict-path="ops.conflictDialog.conflictPath"
      :conflict-suggested-name="ops.conflictDialog.suggestedName"
      :conflict-apply-all="ops.conflictDialog.applyAll"
      :show-mount-hint-sheet="ops.showMountHintSheet.value"
      :mount-hint="effectiveMountHint"
      :op-busy="ops.opBusy.value"
      @update:show-mkdir-sheet="showMkdirSheet = $event"
      @update:mkdir-name="mkdirName = $event"
      @update:show-new-file-sheet="showNewFileSheet = $event"
      @update:new-file-name="newFileName = $event"
      @update:show-rename-sheet="showRenameSheet = $event"
      @update:rename-input="renameInput = $event"
      @update:delete-open="deleteSheet.open = $event"
      @update:delete-confirm-input="deleteSheet.confirmInput = $event"
      @update:conflict-apply-all="ops.conflictDialog.applyAll = $event"
      @update:show-mount-hint-sheet="ops.showMountHintSheet.value = $event"
      @create-folder="handleCreateFolderSubmit"
      @create-file="handleCreateFileSubmit"
      @confirm-rename="handleRenameSubmit"
      @enable-allow-delete="handleEnableDeleteGate"
      @execute-delete="handleDeleteSubmit"
      @resolve-conflict="ops.resolveConflictDialog"
      @copy-hint-command="copyHintCommand"
      @retry-mount="activeDrive && ops.toggleMount(activeDrive)"
    />
  </section>
</template>

<style scoped>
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
  max-width: 52rem;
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
  width: 3.5rem;
  height: 3.5rem;
  border-radius: var(--radius-lg);
  background-color: var(--color-bg-active);
  color: var(--color-accent-text);
  border: 1px solid var(--color-accent-tint);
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
    border-color var(--dur-fast) var(--ease-press),
    box-shadow var(--dur-fast) var(--ease-press);
}

.rp-welcome__card:hover {
  border-color: var(--color-accent);
  box-shadow: var(--shadow-elevated);
  transform: translateY(-1px);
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
  min-width: 11rem;
}

.rp-welcome__pair {
  display: flex;
  justify-content: center;
}

.rp-dw {
  position: relative;
  flex: 1;
  min-height: 0;
  height: 100%;
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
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
  min-height: 2.125rem;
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
  opacity: 0.9;
}

.rp-dw__icon-btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 2.125rem;
  height: 2.125rem;
  border: 1px solid var(--color-separator);
  border-radius: var(--radius-xs);
  background-color: var(--color-bg-tertiary);
  color: var(--color-label-primary);
  cursor: pointer;
  flex-shrink: 0;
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

.rp-dw__hidden-input {
  display: none;
}

.rp-dw__upload-bar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: var(--space-2) var(--space-3);
  border-radius: var(--radius-sm);
  background-color: var(--color-bg-active);
  color: var(--color-accent-text);
  font-size: var(--text-footnote);
  font-weight: 600;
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
  flex-shrink: 0;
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
  gap: 0.25rem;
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
  width: 1.75rem;
  height: 1.75rem;
  border: 1px solid transparent;
  border-radius: var(--radius-xs);
  background: transparent;
  color: var(--color-label-secondary);
  cursor: pointer;
}

.rp-dw__status-icon-btn:hover {
  background-color: var(--color-bg-hover);
  border-color: var(--color-separator);
  color: var(--color-label-primary);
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
</style>
