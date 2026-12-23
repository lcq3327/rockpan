<script setup lang="ts">
import { computed, defineAsyncComponent, onMounted, onUnmounted, ref, watch } from 'vue'
import {
  Cast,
  Copy,
  ExternalLink,
  FolderInput,
  HardDrive,
  Lock,
  Settings,
  ShieldAlert,
  Upload,
  Wrench
} from 'lucide-vue-next'
import {
  api,
  encodeVFSURLPath,
  formatByteSize,
  type CryptMigrateResponse,
  type DriveEntityDTO,
  type DriveFileEntryDTO,
  type DrivePermissionsDTO,
  type MountIssueHintDTO,
  type MountItem,
  type QuickAccessItemDTO,
  type SearchHitDTO,
  type TempShareMountItem
} from '../../api/client'
import type { DriveTreeController } from '../../composables/useDriveTree'
import type { QuickAccessController } from '../../composables/useQuickAccess'
import {
  useFileOperations,
  type CloudClipboardState
} from '../../composables/useFileOperations'
import {
  downloadPathState,
  loadDownloadPathSettings,
  resolveEffectiveDownloadDir
} from '../../utils/downloadPath'
import { useFileSelection } from '../../composables/useFileSelection'
import {
  normalizeRelPath,
  parentRelPath,
  type ActiveMountRootInfo,
  type UnifiedBreadcrumbItem,
  type WorkspaceLocation
} from '../../composables/useWorkspaceNavigation'
import type { PaneSide, WorkspaceTab } from '../../composables/useWorkspaceTabs'
const FilePreviewModal = defineAsyncComponent(() => import('../FilePreviewModal.vue'))
const OpLogSheet = defineAsyncComponent(() => import('../OpLogSheet.vue'))
const CryptMigrateModal = defineAsyncComponent(() => import('../CryptMigrateModal.vue'))
const DlnaCastSheet = defineAsyncComponent(() => import('../DlnaCastSheet.vue'))
import RpContextMenu, { type ContextMenuAction } from '../RpContextMenu.vue'
import RpFileBrowserSheet from '../RpFileBrowserSheet.vue'
import RpVirtualFileList, { type InternalDragPayload } from '../RpVirtualFileList.vue'
import UnifiedRootView from './UnifiedRootView.vue'
import WorkspaceActionBar from './WorkspaceActionBar.vue'
import WorkspaceDialogs from './WorkspaceDialogs.vue'
import WorkspaceTopBar from './WorkspaceTopBar.vue'

const props = withDefaults(
  defineProps<{
    paneId: PaneSide
    tab: WorkspaceTab
    canGoBack: boolean
    canGoForward: boolean
    canGoUp: boolean
    isSplit: boolean
    isFocused: boolean
    drives: DriveEntityDTO[]
    tree: DriveTreeController
    quickAccess: QuickAccessController
    mounts: MountItem[]
    tempMounts: TempShareMountItem[]
    mountIssueHint?: MountIssueHintDTO | null
    gatewayAddr: string
    layoutMode: 'desktop' | 'tablet' | 'phone'
    loadingDrives?: boolean
    clipboard: CloudClipboardState | null
    internalDrag: InternalDragPayload | null
  }>(),
  {
    mountIssueHint: null,
    loadingDrives: false
  }
)

const emit = defineEmits<{
  focusPane: []
  navigate: [loc: WorkspaceLocation]
  goBack: []
  goForward: []
  goUp: []
  updateSortBy: [val: 'name' | 'size' | 'mtime']
  toggleSortOrder: []
  updateViewMode: [val: 'list' | 'grid']
  updateFilterQuery: [val: string]
  openAddDrive: [driver?: string]
  openDriveSettings: [driveId: string]
  openDedupe: []
  openDrawer: []
  reload: []
  selectFile: [payload: { drive: DriveEntityDTO; entry: DriveFileEntryDTO } | null]
  openProperties: [payload: { drive: DriveEntityDTO; entry: DriveFileEntryDTO }]
  'update:clipboard': [payload: CloudClipboardState | null]
  internalDragChange: [payload: InternalDragPayload | null]
  transferCompleted: [
    info: {
      sourceDriveId: string
      targetDriveId: string
      targetRelDir: string
      mode: 'move' | 'copy'
      asyncCloud: boolean
    }
  ]
  driveMutated: [driveId: string]
  navigateTransfers: []
  cloudEnqueued: []
  notify: [tone: 'info' | 'success' | 'warn' | 'error', msg: string]
}>()

// 当前目录数据与视图设置
const parentPath = ref('/')
const breadcrumbs = ref<Array<{ label: string; path: string }>>([])
const rawEntries = ref<DriveFileEntryDTO[]>([])
const loadingFiles = ref(false)
const filesError = ref('')
const allowDelete = ref(false)
const filesMountMeta = ref<{ driveId: string; mounted: boolean; letter: string } | null>(null)
let dirFetchSeq = 0
let lastLoadedTabDriveKey = ''
let lastRecordedDirKey = ''

const pendingSearchJump = ref<{ driveId: string; dir: string; selectPath: string } | null>(null)

// DOM Refs & 指针精度检测
const topBarRef = ref<InstanceType<typeof WorkspaceTopBar> | null>(null)
const virtualListRef = ref<InstanceType<typeof RpVirtualFileList> | null>(null)
const fileInputEl = ref<HTMLInputElement | null>(null)
const showOpLogSheet = ref(false)
const showCryptMigrateModal = ref(false)
const cryptMigrateDirection = ref<'encrypt_in' | 'decrypt_out'>('encrypt_in')
const showDlnaSheet = ref(false)
const dlnaEntry = ref<DriveFileEntryDTO | null>(null)
const workspaceDragDepth = ref(0)
const internalDropState = ref<'idle' | 'active' | 'forbidden'>('idle')
const internalDropMode = ref<'copy' | 'move'>('copy')
const internalDropReason = ref('')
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

const locationRef = computed(() => props.tab.location)
const activeDrive = computed<DriveEntityDTO | null>(() => {
  const loc = props.tab.location
  if (loc.kind !== 'drive') return null
  return props.drives.find((d) => d.id === loc.driveId) ?? null
})
const currentPath = computed(() =>
  props.tab.location.kind === 'drive' ? normalizeRelPath(props.tab.location.path) : '/'
)

const sortBy = computed<'name' | 'size' | 'mtime'>({
  get: () => props.tab.sortBy,
  set: (v) => emit('updateSortBy', v)
})
const sortOrder = computed(() => props.tab.sortOrder)
const viewMode = computed<'list' | 'grid'>({
  get: () => props.tab.viewMode,
  set: (v) => emit('updateViewMode', v)
})
const filterQuery = computed<string>({
  get: () => props.tab.filterQuery,
  set: (v) => emit('updateFilterQuery', v)
})

const sharedClipboard = computed<CloudClipboardState | null>({
  get: () => props.clipboard,
  set: (v) => emit('update:clipboard', v)
})
const sharedInternalDrag = computed<InternalDragPayload | null>({
  get: () => props.internalDrag,
  set: (v) => emit('internalDragChange', v)
})

const paneTag = computed(() => (props.isSplit ? (props.paneId === 'left' ? '左栏' : '右栏') : ''))
const paneLabelPrefix = computed(() =>
  props.isSplit ? (props.paneId === 'left' ? '左栏 · ' : '右栏 · ') : ''
)
const paneAriaLabel = computed(() =>
  props.isSplit ? (props.paneId === 'left' ? '左栏网盘工作区' : '右栏网盘工作区') : '网盘工作区'
)
const listAriaLabel = computed(() =>
  props.isSplit ? (props.paneId === 'left' ? '左栏文件列表' : '右栏文件列表') : '文件列表'
)
const statusbarAriaLabel = computed(() =>
  props.isSplit ? (props.paneId === 'left' ? '左栏目录状态信息' : '右栏目录状态信息') : '目录状态信息'
)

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
  sharedClipboard,
  sharedInternalDrag,
  onReload: () => emit('reload'),
  onRefreshDirectory: async (targetPath) => {
    await fetchDirectory(targetPath)
  },
  onTreeMutated: (driveId, dirPath) => {
    void props.tree.invalidatePath(driveId, dirPath)
  },
  onTransferCompleted: (info) => emit('transferCompleted', info),
  onNotify: (t, m) => emit('notify', t, m),
  onNavigateTransfers: () => emit('navigateTransfers'),
  onCloudEnqueued: () => emit('cloudEnqueued'),
  onInternalDragChange: (p) => emit('internalDragChange', p)
})

const isWorkspaceDragging = computed(() => workspaceDragDepth.value > 0)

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

const dlnaMediaEntries = computed(() =>
  rawEntries.value.filter(
    (e) =>
      !e.is_dir &&
      (e.category === 'video' ||
        e.category === 'audio' ||
        /\.(mp4|m4v|webm|mov|mkv|avi|wmv|flv|ts|m2ts|mp3|m4a|flac|ogg|opus|wav|aac|wma|ape)$/i.test(
          e.name
        ))
  )
)

function openDlnaCastSheet(preferred?: DriveFileEntryDTO | null) {
  if (!activeDrive.value) return
  let target = preferred ?? null
  if (!target && sel.selectedEntries.value.length > 0) {
    target = sel.selectedEntries.value.find((e) => !e.is_dir) ?? null
  }
  dlnaEntry.value = target
  showDlnaSheet.value = true
}

function handleDlnaCastEvent(ev: Event) {
  if (props.tab.location.kind !== 'drive' || !activeDrive.value) return
  const detail = (
    ev as CustomEvent<{
      driveId?: string
      drive_id?: string
      entry?: DriveFileEntryDTO | null
      path?: string
    }>
  ).detail
  const targetDriveId = detail?.driveId || detail?.drive_id || ''
  if (targetDriveId) {
    if (activeDrive.value.id !== targetDriveId) return
    if (props.isSplit && !props.isFocused) return
  } else if (!props.isFocused) {
    return
  }
  let targetEntry = detail?.entry ?? null
  if (!targetEntry && detail?.path) {
    const norm = normalizeRelPath(detail.path)
    targetEntry = rawEntries.value.find((e) => normalizeRelPath(e.path) === norm) ?? null
  }
  openDlnaCastSheet(targetEntry)
}

const isCurrentPathInCryptScope = computed(() => {
  const drv = activeDrive.value
  if (!drv?.crypt?.enabled) return false
  const sp = (drv.crypt.scope_prefix || '').trim()
  if (!sp || sp === '/') return true
  return currentPath.value === sp || currentPath.value.startsWith(`${sp}/`)
})

function isRelPathScopeRootOrAncestor(scopePrefix: string, relPath: string): boolean {
  const normScope = normalizeRelPath(scopePrefix)
  const normRel = normalizeRelPath(relPath)
  if (!normScope || normScope === '/') return false
  return normRel === normScope || normScope.startsWith(`${normRel === '/' ? '' : normRel}/`)
}

const cryptMigrateAction = computed<'encrypt_in' | 'decrypt_out' | ''>(() => {
  const drv = activeDrive.value
  const list = sel.selectedEntries.value
  if (!drv || drv.is_temp_share || !drv.crypt?.enabled || list.length === 0) return ''
  const scopePrefix = (drv.crypt.scope_prefix || '').trim()
  const allInCrypt = list.every((e) => Boolean(e.in_crypt_scope))
  if (allInCrypt) {
    return 'decrypt_out'
  }
  const allPlain = list.every((e) => !e.in_crypt_scope)
  if (allPlain && scopePrefix) {
    const hitsScope = list.some((e) => isRelPathScopeRootOrAncestor(scopePrefix, e.path))
    if (!hitsScope) {
      return 'encrypt_in'
    }
  }
  return ''
})

function openCryptMigrateModal() {
  const act = cryptMigrateAction.value
  if (!act) return
  cryptMigrateDirection.value = act
  showCryptMigrateModal.value = true
}

function handleCryptMigrateSubmitted(_res: CryptMigrateResponse) {
  showCryptMigrateModal.value = false
  sel.handleClearSelection()
  void fetchDirectory(currentPath.value)
  if (activeDrive.value) {
    emit('driveMutated', activeDrive.value.id)
  }
}

const isCurrentDirFavorited = computed(() =>
  Boolean(activeDrive.value && props.quickAccess.isFavorited(activeDrive.value.id, currentPath.value))
)

const ctxMenuIsFavorited = computed(() => {
  const drv = activeDrive.value
  if (!drv) return false
  if (ctxMenu.value.mode === 'blank') {
    return isCurrentDirFavorited.value
  }
  if (ctxMenu.value.entry) {
    return props.quickAccess.isFavorited(drv.id, ctxMenu.value.entry.path)
  }
  return false
})

function toggleFavoriteCurrentDir() {
  const drv = activeDrive.value
  if (!drv) return
  const rel = currentPath.value || '/'
  const leaf =
    rel === '/'
      ? drv.name || drv.driver_title || drv.driver
      : rel.split('/').filter(Boolean).pop() || rel
  void props.quickAccess.toggleFavorite({
    drive_id: drv.id,
    path: rel,
    name: leaf,
    is_dir: true,
    category: 'folder',
    in_crypt_scope: isCurrentPathInCryptScope.value
  })
}

const effectiveMountHint = computed(() => {
  return (
    ops.mountHintDetail.value ||
    activeDrive.value?.mount_issue_hint ||
    props.mountIssueHint ||
    null
  )
})

watch(
  () => props.internalDrag,
  (drag) => {
    if (!drag) {
      internalDropState.value = 'idle'
      internalDropReason.value = ''
    }
  }
)

async function fetchDirectory(targetPath: string) {
  const drv = activeDrive.value
  if (!drv) return

  const seq = ++dirFetchSeq
  loadingFiles.value = true
  filesError.value = ''
  sel.selectedPaths.value = []
  topBarRef.value?.cancelAddressEdit()
  if (props.isFocused) {
    emit('selectFile', null)
  }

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

    const normDir = normalizeRelPath(targetPath)
    if (normDir !== '/') {
      const recKey = `${drv.id}::${normDir}`
      if (recKey !== lastRecordedDirKey) {
        lastRecordedDirKey = recKey
        const leaf = normDir.split('/').filter(Boolean).pop() || normDir
        void props.quickAccess.recordVisit({
          drive_id: drv.id,
          path: normDir,
          name: leaf,
          is_dir: true,
          category: 'folder',
          in_crypt_scope: isCurrentPathInCryptScope.value
        })
      }
    }

    const pending = pendingSearchJump.value
    if (
      pending &&
      pending.driveId === drv.id &&
      normalizeRelPath(pending.dir) === normalizeRelPath(targetPath)
    ) {
      pendingSearchJump.value = null
      if (pending.selectPath) {
        sel.selectedPaths.value = [pending.selectPath]
        const matched = rawEntries.value.find((e) => e.path === pending.selectPath)
        if (matched && props.isFocused) {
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
    () => props.tab.id,
    () => props.tab.location.kind,
    () => (props.tab.location.kind === 'drive' ? props.tab.location.driveId : ''),
    () => (props.tab.location.kind === 'drive' ? normalizeRelPath(props.tab.location.path) : '/'),
    () => Boolean(activeDrive.value)
  ],
  ([tabId, kind, driveId, path, hasDrive]) => {
    if (kind !== 'drive' || !driveId || !hasDrive) {
      dirFetchSeq += 1
      lastLoadedTabDriveKey = ''
      filesMountMeta.value = null
      rawEntries.value = []
      breadcrumbs.value = []
      sel.selectedPaths.value = []
      previewOpen.value = false
      previewEntry.value = null
      showDlnaSheet.value = false
      dlnaEntry.value = null
      if (props.isFocused) {
        emit('selectFile', null)
      }
      return
    }
    const key = `${tabId}::${driveId}`
    if (key !== lastLoadedTabDriveKey) {
      lastLoadedTabDriveKey = key
      filesMountMeta.value = null
      previewOpen.value = false
      previewEntry.value = null
      showDlnaSheet.value = false
      dlnaEntry.value = null
    }
    void fetchDirectory(path)
  },
  { immediate: true }
)

watch(
  [() => props.tab.sortBy, () => props.tab.sortOrder],
  () => {
    if (props.tab.location.kind === 'drive' && activeDrive.value) {
      void fetchDirectory(currentPath.value)
    }
  }
)

function handleRefresh() {
  if (props.tab.location.kind === 'root') {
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
    openPreviewForEntry(entry)
  }
}

function openPreviewForEntry(entry: DriveFileEntryDTO) {
  if (entry.is_dir) return
  if (activeDrive.value) {
    void props.quickAccess.recordVisit({
      drive_id: activeDrive.value.id,
      path: normalizeRelPath(entry.path),
      name: entry.name,
      is_dir: false,
      category: entry.category,
      size: entry.size,
      in_crypt_scope: entry.in_crypt_scope
    })
  }
  previewEntry.value = entry
  previewOpen.value = true
}

function stepPreview(delta: number) {
  const idx = previewIndex.value
  if (idx < 0) return
  const target = previewCandidates.value[idx + delta]
  if (target) previewEntry.value = target
}

function handlePreviewTextSaved(payload: { path: string; size: number; mod_time: number }) {
  const normSaved = normalizeRelPath(payload.path)
  rawEntries.value = rawEntries.value.map((it) =>
    normalizeRelPath(it.path) === normSaved
      ? { ...it, size: payload.size, mod_time: payload.mod_time }
      : it
  )
  if (previewEntry.value && normalizeRelPath(previewEntry.value.path) === normSaved) {
    previewEntry.value = {
      ...previewEntry.value,
      size: payload.size,
      mod_time: payload.mod_time
    }
  }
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
  const target =
    preferred ?? (sel.selectedEntries.value.length === 1 ? sel.selectedEntries.value[0] : null)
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
  sharedClipboard.value = {
    mode: 'copy',
    driveId: drv.id,
    paths: sel.selectedEntries.value.map((e) => e.path),
    names: sel.selectedEntries.value.map((e) => e.name),
    entries: drv.is_union_pool ? [...sel.selectedEntries.value] : undefined
  }
  emit('notify', 'info', `已复制 ${sharedClipboard.value.paths.length} 个项目（Ctrl+V 可粘贴）`)
}

function cutSelectionToClipboard() {
  const drv = activeDrive.value
  if (!drv || sel.selectedEntries.value.length === 0) return
  if (!canMove.value) {
    emit('notify', 'warn', disabledReasonFor('move'))
    return
  }
  sharedClipboard.value = {
    mode: 'cut',
    driveId: drv.id,
    paths: sel.selectedEntries.value.map((e) => e.path),
    names: sel.selectedEntries.value.map((e) => e.name),
    entries: drv.is_union_pool ? [...sel.selectedEntries.value] : undefined
  }
  emit('notify', 'info', `已剪切 ${sharedClipboard.value.paths.length} 个项目（Ctrl+V 移动至目标位置）`)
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
    sourceEntries: cb.entries,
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
    mode: payload.copy ? 'copy' : 'move'
  })
}

function refreshIfShowingDrives(driveIds: string[]) {
  if (props.tab.location.kind === 'drive' && activeDrive.value && driveIds.includes(activeDrive.value.id)) {
    void fetchDirectory(currentPath.value)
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
  await ops.executeUploadQueue(
    files.map((file) => ({ relDir: currentPath.value, file })),
    []
  )
  if (activeDrive.value) {
    emit('driveMutated', activeDrive.value.id)
  }
}

function resolvePaneInternalMode(
  payload: InternalDragPayload | null,
  targetDrive: DriveEntityDTO,
  ev: DragEvent
): 'copy' | 'move' {
  if (ev.ctrlKey) return 'copy'
  if (ev.shiftKey) return 'move'
  if (payload?.driveId && payload.driveId !== targetDrive.id) return 'copy'
  return 'move'
}

function validatePaneInternalDrop(
  payload: InternalDragPayload | null,
  ev: DragEvent
): {
  ignore?: boolean
  allowed: boolean
  mode: 'copy' | 'move'
  reason: string
} {
  if (props.tab.location.kind !== 'drive' || !activeDrive.value) {
    return { ignore: true, allowed: false, mode: 'copy', reason: '' }
  }
  if (payload?.sourcePane && payload.sourcePane === props.paneId) {
    return { ignore: true, allowed: false, mode: 'move', reason: '' }
  }
  const targetDrv = activeDrive.value
  const mode = resolvePaneInternalMode(payload, targetDrv, ev)
  if (!canCopyHere.value) {
    return { allowed: false, mode, reason: disabledReasonFor('paste') }
  }
  if (payload && (!payload.driveId || payload.driveId === targetDrv.id)) {
    for (const src of payload.paths) {
      const normSrc = normalizeRelPath(src)
      if (currentPath.value === normSrc || currentPath.value.startsWith(`${normSrc}/`)) {
        return {
          allowed: false,
          mode,
          reason: '不能将文件夹移动或复制到其自身或子目录中'
        }
      }
      if (mode === 'move' && parentRelPath(normSrc) === currentPath.value) {
        return {
          allowed: false,
          mode,
          reason: '条目已位于当前目录；按住 Ctrl 可在此处创建副本'
        }
      }
    }
    if (
      mode === 'move' &&
      payload.sourceDir &&
      normalizeRelPath(payload.sourceDir) === currentPath.value
    ) {
      return {
        allowed: false,
        mode,
        reason: '条目已位于当前目录；按住 Ctrl 可在此处创建副本'
      }
    }
  }
  return { allowed: true, mode, reason: '' }
}

function handlePaneDragOverCapture(ev: DragEvent) {
  if (!ops.isInternalDragEvent(ev)) return
  const target = ev.target as HTMLElement | null
  if (target?.closest('.rp-top__crumb, .rp-root__card, [data-is-dir="true"]')) {
    internalDropState.value = 'idle'
    internalDropReason.value = ''
  }
}

function handleDragEnter(ev: DragEvent) {
  if (props.tab.location.kind !== 'drive' || !activeDrive.value) return
  if (ops.isInternalDragEvent(ev) || !canUpload.value) return
  if (ev.dataTransfer?.types?.includes('Files')) {
    ev.preventDefault()
    workspaceDragDepth.value += 1
  }
}

function handleDragOver(ev: DragEvent) {
  if (props.tab.location.kind !== 'drive' || !activeDrive.value) return
  if (ops.isInternalDragEvent(ev)) {
    const target = ev.target as HTMLElement | null
    if (target?.closest('.rp-top__crumb, .rp-root__card, [data-is-dir="true"]')) {
      internalDropState.value = 'idle'
      return
    }
    const payload = props.internalDrag
    const res = validatePaneInternalDrop(payload, ev)
    if (res.ignore) return
    ev.preventDefault()
    internalDropMode.value = res.mode
    internalDropReason.value = res.reason
    internalDropState.value = res.allowed ? 'active' : 'forbidden'
    if (ev.dataTransfer) {
      ev.dataTransfer.dropEffect = res.allowed ? res.mode : 'none'
    }
    return
  }
  if (!canUpload.value) return
  if (ev.dataTransfer?.types?.includes('Files')) {
    ev.preventDefault()
  }
}

function handleDragLeave(ev: DragEvent) {
  const rel = ev.relatedTarget as Node | null
  const cur = ev.currentTarget as HTMLElement | null
  if (cur && rel && cur.contains(rel)) return
  internalDropState.value = 'idle'
  internalDropReason.value = ''
  if (props.tab.location.kind !== 'drive' || ops.isInternalDragEvent(ev)) return
  workspaceDragDepth.value = Math.max(0, workspaceDragDepth.value - 1)
}

async function handleWorkspaceDrop(ev: DragEvent) {
  if (props.tab.location.kind !== 'drive' || !activeDrive.value) return
  if (ops.isInternalDragEvent(ev)) {
    internalDropState.value = 'idle'
    internalDropReason.value = ''
    workspaceDragDepth.value = 0

    const payload = ops.parseInternalDragPayload(ev.dataTransfer)
    if (!payload || payload.paths.length === 0 || payload.sourcePane === props.paneId) {
      return
    }
    const res = validatePaneInternalDrop(payload, ev)
    if (res.ignore) return
    ev.preventDefault()
    ev.stopPropagation()
    if (!res.allowed) {
      if (res.reason) emit('notify', 'warn', res.reason)
      return
    }
    await ops.executeBatchTransfer({
      sourceDriveId: payload.driveId || activeDrive.value.id,
      paths: payload.paths,
      targetDrive: activeDrive.value,
      targetRelDir: currentPath.value,
      mode: res.mode
    })
    return
  }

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
    if (activeDrive.value) {
      emit('driveMutated', activeDrive.value.id)
    }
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
  if (action === 'toggle_favorite') {
    if (ctxMenu.value.mode === 'blank' || !entry) {
      toggleFavoriteCurrentDir()
      return
    }
    void props.quickAccess.toggleFavorite({
      drive_id: drv.id,
      path: normalizeRelPath(entry.path),
      name: entry.name,
      is_dir: entry.is_dir,
      category: entry.category,
      size: entry.size,
      in_crypt_scope: entry.in_crypt_scope
    })
    return
  }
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
    await loadDownloadPathSettings()
    const effDir = resolveEffectiveDownloadDir()
    if (effDir) {
      await ops.enqueueDirectDownload(batchTargets, effDir)
      return
    }
    Object.assign(ops.pickerState, {
      purpose: 'download',
      source: 'local',
      initialPath: downloadPathState.last_download_dir || '',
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

  if (action === 'download_to') {
    await loadDownloadPathSettings()
    Object.assign(ops.pickerState, {
      purpose: 'download',
      source: 'local',
      initialPath: resolveEffectiveDownloadDir() || downloadPathState.last_download_dir || '',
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
    await loadDownloadPathSettings()
    const effDir = resolveEffectiveDownloadDir()
    if (effDir) {
      await ops.enqueueDirectStreamPlay(primary, effDir)
      return
    }
    Object.assign(ops.pickerState, {
      purpose: 'stream_play',
      source: 'local',
      initialPath: downloadPathState.last_download_dir || '',
      title: `选择「${primary.name}」边下边播缓存目录`,
      confirmLabel: '启动边下边播',
      targetEntry: primary,
      targetEntries: [primary],
      open: true
    })
    return
  }

  if (action === 'move') {
    if (!canMove.value) {
      emit('notify', 'warn', disabledReasonFor('move'))
      return
    }
    let initMovePath = '/'
    if (!drv.is_union_pool) {
      try {
        initMovePath = await ops.resolveDriveVFSRoot(drv)
      } catch (err) {
        emit('notify', 'error', err instanceof Error ? err.message : '无法解析云端路径')
        return
      }
    }
    Object.assign(ops.pickerState, {
      purpose: 'move',
      source: 'vfs',
      initialPath: initMovePath,
      title:
        batchTargets.length > 1
          ? `将 ${batchTargets.length} 项移动到…`
          : `将「${primary.name}」移动到…`,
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
    return
  }

  let vfsPath = ''
  try {
    vfsPath = (await ops.resolveEntryVFSContext(drv, primary)).vfsPath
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
}

async function handleCreateFolderSubmit() {
  if (await ops.createFolder(mkdirName.value)) {
    showMkdirSheet.value = false
    mkdirName.value = ''
    if (activeDrive.value) emit('driveMutated', activeDrive.value.id)
  }
}

async function handleCreateFileSubmit() {
  if (await ops.createEmptyFile(newFileName.value)) {
    showNewFileSheet.value = false
    newFileName.value = ''
    if (activeDrive.value) emit('driveMutated', activeDrive.value.id)
  }
}

async function handleRenameSubmit() {
  if (await ops.confirmRename(renameTarget.value, renameInput.value)) {
    showRenameSheet.value = false
    if (activeDrive.value) emit('driveMutated', activeDrive.value.id)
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
    if (activeDrive.value) emit('driveMutated', activeDrive.value.id)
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

  if (
    props.tab.location.kind === 'drive' &&
    activeDrive.value?.id === hit.drive_id &&
    normalizeRelPath(targetDir) === currentPath.value
  ) {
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

async function jumpToQuickAccess(item: QuickAccessItemDTO) {
  const normPath = normalizeRelPath(item.path)
  if (item.is_dir) {
    if (
      props.tab.location.kind === 'drive' &&
      activeDrive.value?.id === item.drive_id &&
      currentPath.value === normPath
    ) {
      filterQuery.value = ''
      await fetchDirectory(normPath)
      return
    }
    emit('navigate', { kind: 'drive', driveId: item.drive_id, path: normPath })
    return
  }

  const targetDir = parentRelPath(normPath)
  if (
    props.tab.location.kind === 'drive' &&
    activeDrive.value?.id === item.drive_id &&
    currentPath.value === targetDir
  ) {
    filterQuery.value = ''
    await fetchDirectory(targetDir)
    sel.selectedPaths.value = [normPath]
    const matched = rawEntries.value.find((e) => e.path === normPath)
    if (matched && activeDrive.value) {
      emit('selectFile', { drive: activeDrive.value, entry: matched })
    }
    return
  }

  pendingSearchJump.value = {
    driveId: item.drive_id,
    dir: targetDir,
    selectPath: normPath
  }
  emit('navigate', { kind: 'drive', driveId: item.drive_id, path: targetDir })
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
      showOpLogSheet.value ||
      showCryptMigrateModal.value ||
      showDlnaSheet.value
  )
}

function handlePaneKeydown(ev: KeyboardEvent) {
  if (!props.isFocused || props.drives.length === 0) return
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
      if (sharedClipboard.value) {
        ev.preventDefault()
        sharedClipboard.value = null
        emit('notify', 'info', '已清空云端剪贴板')
        return
      }
    }
    return
  }

  if (modalOpen) return

  if (ev.altKey && ev.key === 'ArrowLeft') {
    ev.preventDefault()
    emit('goBack')
    return
  }
  if (ev.altKey && ev.key === 'ArrowRight') {
    ev.preventDefault()
    emit('goForward')
    return
  }
  if (ev.altKey && ev.key === 'ArrowUp') {
    ev.preventDefault()
    emit('goUp')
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
    emit('goUp')
    return
  }

  if (props.tab.location.kind !== 'drive' || !activeDrive.value) return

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
  if (ctrlOrMeta && !ev.shiftKey && key === 'v' && sharedClipboard.value?.paths.length) {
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

  if (
    ev.key === 'Enter' &&
    !ev.defaultPrevented &&
    !ctrlOrMeta &&
    !ev.altKey &&
    sel.selectedEntries.value.length === 1
  ) {
    ev.preventDefault()
    handleEntryOpen(sel.selectedEntries.value[0])
    return
  }
  if (
    ev.key === ' ' &&
    !ev.defaultPrevented &&
    !ctrlOrMeta &&
    !ev.altKey &&
    sel.selectedEntries.value.length === 1
  ) {
    const target = sel.selectedEntries.value[0]
    if (!target.is_dir) {
      ev.preventDefault()
      openPreviewForEntry(target)
    }
  }
}

defineExpose({
  handleExternalDropToDrive,
  refreshIfShowingDrives,
  hasBlockingModalOpen,
  jumpToQuickAccess
})

function handlePaneAndroidBack(ev: Event) {
  if (showDlnaSheet.value) {
    showDlnaSheet.value = false
    ev.preventDefault()
    return
  }
  if (showCryptMigrateModal.value) {
    showCryptMigrateModal.value = false
    ev.preventDefault()
    return
  }
  if (ctxMenu.value.open) {
    ctxMenu.value.open = false
    ev.preventDefault()
    return
  }
  if (sel.selectedPaths.value.length > 0) {
    sel.handleClearSelection()
    ev.preventDefault()
  }
}

onMounted(() => {
  window.addEventListener('keydown', handlePaneKeydown)
  window.addEventListener('rockpan:back', handlePaneAndroidBack)
  window.addEventListener('rockpan:dlna-cast', handleDlnaCastEvent)
})
onUnmounted(() => {
  window.removeEventListener('keydown', handlePaneKeydown)
  window.removeEventListener('rockpan:back', handlePaneAndroidBack)
  window.removeEventListener('rockpan:dlna-cast', handleDlnaCastEvent)
})
</script>

<template>
  <section
    class="rp-pane"
    :class="{
      'rp-pane--split': isSplit,
      'rp-pane--focused': isSplit && isFocused
    }"
    :aria-label="paneAriaLabel"
    @mousedown.capture="emit('focusPane')"
    @focusin="emit('focusPane')"
    @dragover.capture="handlePaneDragOverCapture"
    @dragenter="handleDragEnter"
    @dragover="handleDragOver"
    @dragleave="handleDragLeave"
    @drop="handleWorkspaceDrop"
  >
    <WorkspaceTopBar
      ref="topBarRef"
      :layout-mode="layoutMode"
      :location="locationRef"
      :drives="drives"
      :active-drive="activeDrive"
      :active-mount-root="activeMountRoot"
      :can-go-back="canGoBack"
      :can-go-forward="canGoForward"
      :can-go-up="canGoUp"
      :loading="locationRef.kind === 'root' ? loadingDrives : loadingFiles"
      :filter-query="filterQuery"
      :is-current-path-in-crypt-scope="isCurrentPathInCryptScope"
      :can-copy-here="canCopyHere"
      :disabled-paste-reason="disabledReasonFor('paste')"
      :internal-drag="ops.internalDrag.value"
      :compact="isSplit"
      :pane-tag="paneTag"
      :pane-focused="isFocused"
      :is-current-favorited="isCurrentDirFavorited"
      @open-drawer="emit('openDrawer')"
      @go-back="emit('goBack')"
      @go-forward="emit('goForward')"
      @go-up="emit('goUp')"
      @refresh="handleRefresh"
      @navigate="emit('navigate', $event)"
      @toggle-favorite-current="toggleFavoriteCurrentDir"
      @drop-on-breadcrumb="handleBreadcrumbDrop"
      @update:filter-query="filterQuery = $event"
      @search-jump="handleSearchJump"
      @notify="(t, m) => emit('notify', t, m)"
    />

    <UnifiedRootView
      v-if="locationRef.kind === 'root' || !activeDrive"
      :drives="drives"
      :layout-mode="layoutMode"
      :internal-drag="ops.internalDrag.value"
      :is-mount-busy="ops.isMountBusy"
      :loading="loadingDrives"
      :pane-label="paneLabelPrefix"
      :favorites="quickAccess.favorites.value"
      :recents="quickAccess.recents.value"
      @open-drive="(id) => emit('navigate', { kind: 'drive', driveId: id, path: '/' })"
      @open-add-drive="emit('openAddDrive')"
      @open-drive-settings="(id) => emit('openDriveSettings', id)"
      @open-dedupe="emit('openDedupe')"
      @open-quick-access="jumpToQuickAccess"
      @remove-favorite="(it) => quickAccess.removeFavorite(it.drive_id, it.path)"
      @remove-recent="(it) => quickAccess.removeRecent(it.drive_id, it.path)"
      @clear-recents="quickAccess.clearRecents()"
      @toggle-mount="ops.toggleMount"
      @reveal-mount="ops.revealMount"
      @reload="emit('reload')"
      @drop-on-drive="handleExternalDropToDrive"
      @drop-forbidden="(m) => emit('notify', 'warn', m)"
    />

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
        :crypt-migrate-action="cryptMigrateAction"
        :toolbar-label-prefix="paneLabelPrefix"
        @upload="triggerFileUploadInput"
        @new-folder="openMkdirModal"
        @new-file="openNewFileModal"
        @paste="pasteClipboardToDir(currentPath)"
        @select-all="sel.handleSelectAll"
        @clear-selection="sel.handleClearSelection"
        @invert-selection="sel.handleInvertSelection"
        @download="
          sel.selectedEntries.value.length > 0 && handleMenuAction('download', sel.selectedEntries.value[0])
        "
        @copy="copySelectionToClipboard"
        @cut="cutSelectionToClipboard"
        @move="
          sel.selectedEntries.value.length > 0 && handleMenuAction('move', sel.selectedEntries.value[0])
        "
        @crypt-migrate="openCryptMigrateModal"
        @rename="openRenameForSelected()"
        @delete="openDeleteForEntries(sel.selectedEntries.value)"
        @properties="openPropertiesForEntry()"
        @open-op-log="showOpLogSheet = true"
        @open-drive-settings="emit('openDriveSettings', activeDrive.id)"
        @update:sort-by="sortBy = $event"
        @toggle-sort-order="emit('toggleSortOrder')"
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
        :pane-id="paneId"
        :current-path="currentPath"
        :external-drag="internalDrag"
        :compact="isSplit"
        :list-aria-label="listAriaLabel"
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

      <footer class="rp-dw__statusbar" :aria-label="statusbarAriaLabel">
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
            type="button"
            class="rp-dw__status-btn"
            title="局域网 DLNA 投屏与 .m3u 播单导出"
            @click="openDlnaCastSheet()"
          >
            <Cast :size="13" :stroke-width="1.6" />
            <span>投屏 / .m3u</span>
          </button>
          <button
            v-if="!activeDrive.is_union_pool && effectiveMountHint?.need_fix && !activeDrive.mounted"
            type="button"
            class="rp-dw__status-btn rp-dw__status-btn--warn"
            @click="ops.showMountHintSheet.value = true"
          >
            <Wrench :size="13" :stroke-width="1.6" />
            <span>修复挂载</span>
          </button>
          <button
            v-if="!activeDrive.is_union_pool"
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
            v-if="layoutMode === 'desktop' && activeDrive.mounted && !activeDrive.is_union_pool"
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

      <div
        v-else-if="internalDropState !== 'idle'"
        class="rp-dw__drop-overlay"
        :class="{ 'rp-dw__drop-overlay--forbidden': internalDropState === 'forbidden' }"
        aria-hidden="true"
      >
        <div
          class="rp-dw__drop-card"
          :class="{ 'rp-dw__drop-card--forbidden': internalDropState === 'forbidden' }"
        >
          <ShieldAlert v-if="internalDropState === 'forbidden'" :size="30" :stroke-width="1.6" />
          <Copy v-else-if="internalDropMode === 'copy'" :size="30" :stroke-width="1.6" />
          <FolderInput v-else :size="30" :stroke-width="1.6" />
          <p class="rp-dw__drop-title">
            {{
              internalDropState === 'forbidden'
                ? '不可投放到此位置'
                : internalDropMode === 'copy'
                  ? `松开复制到「${activeDrive.name} · ${currentPath === '/' ? '根目录' : currentPath}」`
                  : `松开移动到「${activeDrive.name} · ${currentPath === '/' ? '根目录' : currentPath}」`
            }}
          </p>
          <p class="rp-dw__drop-sub">
            {{
              internalDropState === 'forbidden'
                ? internalDropReason
                : internalDropMode === 'copy'
                  ? '跨盘或按住 Ctrl 将提交后台异步复制队列，不阻塞当前浏览'
                  : '同盘移动即时完成（按住 Ctrl 可改为复制，Shift 可强制移动）'
            }}
          </p>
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
        :is-favorited="ctxMenuIsFavorited"
        @close="ctxMenu.open = false"
        @action="handleMenuAction"
      />

      <FilePreviewModal
        v-if="previewOpen"
        :open="previewOpen"
        :drive-id="activeDrive.id"
        :entry="previewEntry"
        :has-prev="previewIndex > 0"
        :has-next="previewIndex >= 0 && previewIndex < previewCandidates.length - 1"
        :read-only="!canCreateFile"
        @close="previewOpen = false"
        @prev="stepPreview(-1)"
        @next="stepPreview(1)"
        @saved="handlePreviewTextSaved"
        @download="(ent) => handleMenuAction('download', ent)"
        @play-external="(ent) => handleMenuAction('external_player', ent)"
        @stream-play="(ent) => handleMenuAction('stream_play', ent)"
        @notify="(tone, msg) => emit('notify', tone, msg)"
      />

      <RpFileBrowserSheet
        v-if="ops.pickerState.open"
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
        v-if="showOpLogSheet"
        :open="showOpLogSheet"
        @close="showOpLogSheet = false"
        @retried="
          () => {
            void fetchDirectory(currentPath)
            if (activeDrive) emit('driveMutated', activeDrive.id)
          }
        "
        @notify="(t, m) => emit('notify', t, m)"
      />

      <CryptMigrateModal
        v-if="showCryptMigrateModal"
        :open="showCryptMigrateModal"
        :direction="cryptMigrateDirection"
        :source-drive="activeDrive"
        :source-paths="sel.selectedEntries.value.map((e) => e.path)"
        :drives="drives"
        :allow-delete="allowDelete"
        @close="showCryptMigrateModal = false"
        @submitted="handleCryptMigrateSubmitted"
        @notify="(t, m) => emit('notify', t, m)"
      />

      <DlnaCastSheet
        v-if="showDlnaSheet"
        :open="showDlnaSheet"
        :drive-id="activeDrive.id"
        :entry="dlnaEntry"
        :current-dir="currentPath"
        :media-entries="dlnaMediaEntries"
        @close="showDlnaSheet = false"
        @notify="(t, m) => emit('notify', t, m)"
      />
    </template>

    <WorkspaceDialogs
      :id-prefix="`pane-${paneId}`"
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
.rp-pane {
  position: relative;
  flex: 1;
  min-width: 0;
  min-height: 0;
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
}

.rp-pane--split {
  padding: var(--space-2);
  border-radius: var(--radius-md);
  border: 1px solid var(--color-separator);
  background-color: var(--color-bg-secondary);
  overflow: hidden;
  transition: border-color var(--dur-fast) var(--ease-press),
    box-shadow var(--dur-fast) var(--ease-press);
}

.rp-pane--focused {
  border-color: var(--color-accent);
  box-shadow: 0 0 0 1px var(--color-accent-tint);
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
  gap: var(--space-1) var(--space-3);
  padding: var(--space-1) var(--space-2) 0;
  border-top: 1px solid var(--color-separator);
  background-color: transparent;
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

.rp-dw__drop-overlay--forbidden {
  border-color: var(--color-red);
}

.rp-dw__drop-card {
  display: flex;
  flex-direction: column;
  align-items: center;
  text-align: center;
  gap: var(--space-2);
  color: var(--color-accent-text);
}

.rp-dw__drop-card--forbidden {
  color: var(--color-red-text);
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
</style>
