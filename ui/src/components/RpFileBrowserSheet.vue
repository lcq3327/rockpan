<script setup lang="ts">
import { computed, nextTick, onMounted, onUnmounted, ref, shallowRef, watch } from 'vue'
import {
  Archive,
  ArrowUp,
  Check,
  ChevronRight,
  Copy,
  File,
  FileAudio,
  FileImage,
  FileText,
  FileVideo,
  Folder,
  FolderInput,
  FolderPlus,
  HardDrive,
  Home,
  Pencil,
  Play,
  RefreshCw,
  Search,
  Send,
  Trash2,
  X
} from 'lucide-vue-next'
import {
  api,
  type BrowserBreadcrumbItem,
  type BrowserMediaCategory,
  type LocalFSRootItem
} from '../api/client'

export interface BrowserSelectedResult {
  source: 'vfs' | 'local'
  mode: 'dir' | 'multi'
  currentPath: string
  paths: string[]
  accountId: string
}

interface UnifiedBrowserRow {
  name: string
  path: string
  size: number
  modTime: number
  isDir: boolean
  category: BrowserMediaCategory
  accountId?: string
  mountLabel?: string
  searchText: string
  metaText: string
}

const props = withDefaults(
  defineProps<{
    open: boolean
    source: 'vfs' | 'local'
    mode: 'dir' | 'multi'
    initialPath?: string
    title?: string
    confirmLabel?: string
  }>(),
  {
    initialPath: '',
    title: '',
    confirmLabel: ''
  }
)

const emit = defineEmits<{
  close: []
  confirm: [result: BrowserSelectedResult]
}>()

const currentPath = ref('')
const parentPath = ref('')
const isRootList = ref(false)
const resolvedAccountId = ref('')
const breadcrumbs = ref<BrowserBreadcrumbItem[]>([])
const localRoots = ref<LocalFSRootItem[]>([])
const rows = shallowRef<UnifiedBrowserRow[]>([])

const loading = ref(false)
const showSkeleton = ref(false)
const errorMsg = ref('')
const keyword = ref('')
const selectedSet = ref<Set<string>>(new Set())
const selectedAccountMap = ref<Record<string, string>>({})
const bridgeBusy = ref(false)
const bridgeBanner = ref<{ tone: 'info' | 'success' | 'error'; text: string } | null>(null)
const allowVFSDelete = ref(false)
const vfsMountRoots = ref<Array<{ label: string; path: string }>>([])

const listEl = ref<HTMLElement | null>(null)
const scrollTop = ref(0)
const containerHeight = ref(384)
const rowHeightPx = ref(56)
const VIRTUAL_OVERSCAN = 6

type MaintMode = 'mkdir' | 'rename' | 'move' | 'copy' | 'delete'
const maintOp = ref<{
  mode: MaintMode
  target?: UnifiedBrowserRow
  inputValue: string
  dstDir: string
  confirmName: string
} | null>(null)
const maintBusy = ref(false)

let fetchSeq = 0
let activeAbort: AbortController | null = null
let skeletonTimer: number | null = null
let scrollRafId: number | null = null
let listResizeObs: ResizeObserver | null = null

const computedTitle = computed(() => {
  if (props.title) return props.title
  if (props.source === 'vfs') {
    return props.mode === 'dir' ? '选择云端网盘目录' : '浏览并勾选云端文件'
  }
  return props.mode === 'dir' ? '选择本地文件夹' : '浏览并勾选本地文件'
})

const filteredRows = computed(() => {
  const kw = keyword.value.trim().toLowerCase()
  if (!kw) return rows.value
  return rows.value.filter((item) => item.searchText.includes(kw))
})

const totalVirtualHeight = computed(() => filteredRows.value.length * rowHeightPx.value)

const visibleStart = computed(() => {
  const rh = rowHeightPx.value || 56
  return Math.max(0, Math.floor(scrollTop.value / rh) - VIRTUAL_OVERSCAN)
})

const visibleEnd = computed(() => {
  const rh = rowHeightPx.value || 56
  const viewCount = Math.max(1, Math.ceil((containerHeight.value || 384) / rh))
  return Math.min(filteredRows.value.length, visibleStart.value + viewCount + VIRTUAL_OVERSCAN * 2)
})

const visibleRows = computed(() => filteredRows.value.slice(visibleStart.value, visibleEnd.value))

const virtualOffsetY = computed(() => visibleStart.value * (rowHeightPx.value || 56))

const canGoUp = computed(() => {
  if (props.source === 'vfs') {
    return currentPath.value !== '' && currentPath.value !== '/'
  }
  return !isRootList.value && currentPath.value !== ''
})

const canSelectCurrentDir = computed(() => {
  if (props.mode !== 'dir') return false
  if (props.source === 'vfs') {
    return currentPath.value !== '' && currentPath.value !== '/'
  }
  return !isRootList.value && currentPath.value !== ''
})

const selectedCount = computed(() => selectedSet.value.size)

const canConfirm = computed(() => {
  if (loading.value) return false
  if (props.mode === 'dir') {
    return canSelectCurrentDir.value
  }
  return selectedCount.value > 0
})

const computedConfirmText = computed(() => {
  if (props.confirmLabel) {
    return props.mode === 'multi' && selectedCount.value > 0
      ? `${props.confirmLabel} (${selectedCount.value})`
      : props.confirmLabel
  }
  if (props.mode === 'dir') {
    return '选择当前目录'
  }
  return selectedCount.value > 0 ? `确认选择 (${selectedCount.value} 项)` : '请勾选文件或目录'
})

function isRowSelectableInMulti(_row: UnifiedBrowserRow): boolean {
  if (props.mode !== 'multi') return false
  if (props.source === 'vfs' && currentPath.value === '/') {
    // 虚拟根下的顶层挂载盘符需先点击进入，避免误勾选整盘根。
    return false
  }
  if (props.source === 'local' && isRootList.value) {
    return false
  }
  return true
}

const selectableRowsInView = computed(() =>
  filteredRows.value.filter((row) => isRowSelectableInMulti(row))
)

const allInViewSelected = computed(() => {
  if (selectableRowsInView.value.length === 0) return false
  return selectableRowsInView.value.every((r) => selectedSet.value.has(r.path))
})

function clearSkeletonTimer() {
  if (skeletonTimer !== null) {
    window.clearTimeout(skeletonTimer)
    skeletonTimer = null
  }
}

function abortInFlight() {
  if (activeAbort) {
    activeAbort.abort()
    activeAbort = null
  }
}

function isAbortError(err: unknown): boolean {
  return err instanceof Error && err.name === 'AbortError'
}

function measureListMetrics() {
  if (typeof window !== 'undefined' && typeof document !== 'undefined') {
    const rootFS = parseFloat(window.getComputedStyle(document.documentElement).fontSize || '16')
    if (Number.isFinite(rootFS) && rootFS > 0) {
      rowHeightPx.value = Math.max(44, Math.round(rootFS * 3.5))
    }
  }
  if (listEl.value && listEl.value.clientHeight > 0) {
    containerHeight.value = listEl.value.clientHeight
  }
}

function resetListScroll() {
  scrollTop.value = 0
  if (listEl.value) {
    listEl.value.scrollTop = 0
  }
}

function handleListScroll() {
  if (scrollRafId !== null) return
  scrollRafId = window.requestAnimationFrame(() => {
    scrollRafId = null
    if (listEl.value) {
      scrollTop.value = listEl.value.scrollTop
    }
  })
}

function buildRowMetaText(
  isDir: boolean,
  size: number,
  modTime: number,
  path: string,
  mountLabel?: string
): string {
  if (mountLabel) return path
  const modStr = formatModTime(modTime)
  if (isDir) {
    return modStr ? `文件夹 · ${modStr}` : '文件夹'
  }
  return modStr ? `${formatBytes(size)} · ${modStr}` : formatBytes(size)
}

async function fetchDirectory(targetPath: string, opts?: { forceRefreshRoots?: boolean }) {
  const seq = ++fetchSeq
  abortInFlight()
  clearSkeletonTimer()

  const controller = new AbortController()
  activeAbort = controller

  loading.value = true
  errorMsg.value = ''
  keyword.value = ''

  skeletonTimer = window.setTimeout(() => {
    if (seq === fetchSeq && loading.value) {
      showSkeleton.value = true
    }
  }, 120)

  try {
    if (props.source === 'vfs') {
      const norm = targetPath.trim() || '/'
      const res = await api.listVFSDir(norm, controller.signal)
      if (seq !== fetchSeq) return
      currentPath.value = res.path
      parentPath.value = res.parent_path
      isRootList.value = res.path === '/'
      resolvedAccountId.value = res.account_id || ''
      allowVFSDelete.value = Boolean(res.allow_delete)
      breadcrumbs.value = res.breadcrumbs
      if (res.path === '/') {
        vfsMountRoots.value = res.entries.map((e) => ({
          label: e.mount_label || e.name,
          path: e.vfs_path
        }))
      } else if (vfsMountRoots.value.length === 0) {
        api
          .listVFSDir('/')
          .then((rootRes) => {
            vfsMountRoots.value = rootRes.entries.map((e) => ({
              label: e.mount_label || e.name,
              path: e.vfs_path
            }))
          })
          .catch(() => {})
      }
      rows.value = res.entries.map((e) => {
        const searchText = (e.mount_label ? `${e.name} ${e.mount_label}` : e.name).toLowerCase()
        return {
          name: e.name,
          path: e.vfs_path,
          size: e.size,
          modTime: e.mod_time,
          isDir: e.is_dir,
          category: e.category,
          accountId: e.account_id,
          mountLabel: e.mount_label,
          searchText,
          metaText: buildRowMetaText(e.is_dir, e.size, e.mod_time, e.vfs_path, e.mount_label)
        }
      })
      resetListScroll()
      void nextTick(measureListMetrics)
    } else {
      const trimmedTarget = targetPath.trim()
      const needRoots =
        Boolean(opts?.forceRefreshRoots) || trimmedTarget === '' || localRoots.value.length === 0
      const res = await api.listLocalFS(
        {
          path: trimmedTarget,
          include_files: props.mode === 'multi',
          include_roots: needRoots,
          refresh: Boolean(opts?.forceRefreshRoots)
        },
        controller.signal
      )
      if (seq !== fetchSeq) return
      currentPath.value = res.path
      parentPath.value = res.parent_path
      isRootList.value = res.is_root_list
      resolvedAccountId.value = ''
      breadcrumbs.value = res.breadcrumbs
      if (trimmedTarget === '' || (Array.isArray(res.roots) && res.roots.length > 0)) {
        localRoots.value = res.roots
      }
      rows.value = res.entries.map((e) => ({
        name: e.name,
        path: e.path,
        size: e.size,
        modTime: e.mod_time,
        isDir: e.is_dir,
        category: e.category,
        searchText: e.name.toLowerCase(),
        metaText: buildRowMetaText(e.is_dir, e.size, e.mod_time, e.path)
      }))
      resetListScroll()
      void nextTick(measureListMetrics)
    }
  } catch (err) {
    if (isAbortError(err) || seq !== fetchSeq) return
    // 若传入的预设初始路径尚未创建（如默认 /z-xxxx/Backup 或已删除的记忆下载目录），自动退回根目录便于点选。
    if (targetPath && targetPath !== '/' && rows.value.length === 0 && currentPath.value === '') {
      const fallback = props.source === 'vfs' ? fallbackVFSParent(targetPath) : ''
      if (fallback !== targetPath) {
        await fetchDirectory(fallback)
        return
      }
    }
    errorMsg.value = err instanceof Error ? err.message : '读取目录列表失败'
  } finally {
    if (seq === fetchSeq) {
      clearSkeletonTimer()
      showSkeleton.value = false
      loading.value = false
      if (activeAbort === controller) {
        activeAbort = null
      }
    }
  }
}

function fallbackVFSParent(p: string): string {
  const clean = p.replace(/\\/g, '/').replace(/\/+$/, '')
  const idx = clean.indexOf('/', 1)
  if (idx > 1) {
    return clean.slice(0, idx)
  }
  return '/'
}

function navigateTo(path: string) {
  fetchDirectory(path)
}

function goUp() {
  if (!canGoUp.value) return
  fetchDirectory(parentPath.value)
}

function toggleSelectRow(row: UnifiedBrowserRow) {
  if (!isRowSelectableInMulti(row)) return
  const next = new Set(selectedSet.value)
  if (next.has(row.path)) {
    next.delete(row.path)
  } else {
    next.add(row.path)
    if (row.accountId || resolvedAccountId.value) {
      selectedAccountMap.value[row.path] = row.accountId || resolvedAccountId.value
    }
  }
  selectedSet.value = next
}

function handleRowActivate(row: UnifiedBrowserRow) {
  if (row.isDir) {
    navigateTo(row.path)
    return
  }
  if (props.mode === 'multi') {
    toggleSelectRow(row)
  }
}

function toggleSelectAllInView() {
  const next = new Set(selectedSet.value)
  if (allInViewSelected.value) {
    for (const r of selectableRowsInView.value) {
      next.delete(r.path)
    }
  } else {
    for (const r of selectableRowsInView.value) {
      next.add(r.path)
      if (r.accountId || resolvedAccountId.value) {
        selectedAccountMap.value[r.path] = r.accountId || resolvedAccountId.value
      }
    }
  }
  selectedSet.value = next
}

function clearSelection() {
  selectedSet.value = new Set()
}

const showVFSExternalActions = computed(
  () => props.source === 'vfs' && currentPath.value !== '' && currentPath.value !== '/'
)

const currentMountRoot = computed(() => {
  if (props.source !== 'vfs' || !currentPath.value || currentPath.value === '/') return ''
  const idx = currentPath.value.indexOf('/', 1)
  return idx > 1 ? currentPath.value.slice(0, idx) : currentPath.value
})

const maintQuickDirs = computed(() => {
  if (!maintOp.value) return [] as Array<{ label: string; path: string }>
  const list: Array<{ label: string; path: string }> = []
  const seen = new Set<string>()
  const push = (label: string, path: string) => {
    if (!path || seen.has(path)) return
    seen.add(path)
    list.push({ label, path })
  }
  if (maintOp.value.mode === 'copy') {
    for (const m of vfsMountRoots.value) {
      push(m.label, m.path)
    }
  } else if (currentMountRoot.value) {
    push('本盘根目录', currentMountRoot.value)
  }
  if (parentPath.value && parentPath.value !== '/') {
    push('上级目录', parentPath.value)
  }
  for (const r of rows.value) {
    if (r.isDir && r.path !== maintOp.value.target?.path) {
      push(r.name, r.path)
    }
  }
  return list
})

function openMaintMkdir() {
  if (!showVFSExternalActions.value) return
  maintOp.value = {
    mode: 'mkdir',
    inputValue: '',
    dstDir: currentPath.value,
    confirmName: ''
  }
}

function openMaintRowAction(mode: Exclude<MaintMode, 'mkdir'>, row: UnifiedBrowserRow) {
  if (mode === 'delete' && !allowVFSDelete.value) {
    bridgeBanner.value = {
      tone: 'error',
      text: '云端删除默认关闭（防误删保护）——请先到「设置 → 云端文件维护保护」开启后再操作'
    }
    return
  }
  maintOp.value = {
    mode,
    target: row,
    inputValue: mode === 'rename' ? row.name : '',
    dstDir:
      mode === 'copy'
        ? vfsMountRoots.value.find((m) => m.path !== currentMountRoot.value)?.path ||
          currentPath.value
        : currentPath.value,
    confirmName: ''
  }
}

async function submitMaintAction() {
  const op = maintOp.value
  if (!op || maintBusy.value) return
  maintBusy.value = true
  bridgeBanner.value = null
  try {
    if (op.mode === 'mkdir') {
      const name = op.inputValue.trim()
      if (!name) throw new Error('请输入新文件夹名称')
      await api.vfsMkdir(currentPath.value, name)
      bridgeBanner.value = { tone: 'success', text: `已新建云端文件夹「${name}」` }
    } else if (op.mode === 'rename' && op.target) {
      const nextName = op.inputValue.trim()
      if (!nextName) throw new Error('请输入新的名称')
      await api.vfsRename(op.target.path, nextName)
      bridgeBanner.value = { tone: 'success', text: `已重命名为「${nextName}」` }
    } else if (op.mode === 'move' && op.target) {
      const dst = op.dstDir.trim()
      if (!dst) throw new Error('请输入目标同盘文件夹路径')
      await api.vfsMove(op.target.path, dst)
      bridgeBanner.value = { tone: 'success', text: `已将「${op.target.name}」移动至 ${dst}` }
    } else if (op.mode === 'copy' && op.target) {
      const dst = op.dstDir.trim()
      if (!dst) throw new Error('请输入目标网盘文件夹路径')
      const res = await api.vfsCopy({
        src_path: op.target.path,
        dst_dir: dst,
        new_name: op.inputValue.trim() || undefined
      })
      bridgeBanner.value = {
        tone: 'success',
        text: `已流式复制至 ${res.dst_path}（${formatBytes(res.bytes_copied)}）`
      }
    } else if (op.mode === 'delete' && op.target) {
      await api.vfsDelete(op.target.path, op.confirmName.trim())
      selectedSet.value.delete(op.target.path)
      bridgeBanner.value = { tone: 'info', text: `已永久删除云端条目「${op.target.name}」` }
    }
    maintOp.value = null
    await fetchDirectory(currentPath.value)
  } catch (err) {
    bridgeBanner.value = {
      tone: 'error',
      text: err instanceof Error ? err.message : '云端文件维护操作失败'
    }
  } finally {
    maintBusy.value = false
  }
}

const selectedVFSFilePaths = computed(() => {
  const byPath = new Map(rows.value.map((r) => [r.path, r]))
  const out: string[] = []
  for (const p of selectedSet.value) {
    const row = byPath.get(p)
    if (!row || !row.isDir) {
      out.push(p)
    }
  }
  return out
})

async function handlePushRowToRPC(row: UnifiedBrowserRow) {
  if (row.isDir || bridgeBusy.value) return
  bridgeBusy.value = true
  bridgeBanner.value = null
  try {
    const res = await api.pushExternalRPC({ vfs_path: row.path, out: row.name })
    bridgeBanner.value = {
      tone: 'success',
      text: `已推送「${row.name}」至 Aria2 / Motrix (${res.endpoint})`
    }
  } catch (err) {
    bridgeBanner.value = {
      tone: 'error',
      text: err instanceof Error ? err.message : '推送 Aria2 / Motrix RPC 失败'
    }
  } finally {
    bridgeBusy.value = false
  }
}

async function handlePushSelectedToRPC() {
  if (selectedVFSFilePaths.value.length === 0 || bridgeBusy.value) return
  bridgeBusy.value = true
  bridgeBanner.value = null
  try {
    const res = await api.pushExternalRPC({ vfs_paths: selectedVFSFilePaths.value })
    bridgeBanner.value = {
      tone: 'success',
      text: `已将 ${res.pushed_count} 个云端文件通过本机 HMAC 流推送至 Aria2 / Motrix`
    }
  } catch (err) {
    bridgeBanner.value = {
      tone: 'error',
      text: err instanceof Error ? err.message : '批量推送 Aria2 / Motrix 失败'
    }
  } finally {
    bridgeBusy.value = false
  }
}

async function handleOpenRowInPlayer(row: UnifiedBrowserRow) {
  if (row.isDir || bridgeBusy.value) return
  bridgeBusy.value = true
  bridgeBanner.value = null
  try {
    const res = await api.openExternalPlayer({ vfs_path: row.path })
    if (!res.launched && res.stream_url) {
      try {
        await navigator.clipboard.writeText(res.stream_url)
        bridgeBanner.value = {
          tone: 'info',
          text: `${res.message}（已复制 6 小时 HMAC 流地址到剪贴板）`
        }
      } catch {
        bridgeBanner.value = {
          tone: 'info',
          text: `${res.message}：${res.stream_url}`
        }
      }
    } else {
      bridgeBanner.value = {
        tone: 'success',
        text: res.message
      }
    }
  } catch (err) {
    bridgeBanner.value = {
      tone: 'error',
      text: err instanceof Error ? err.message : '唤起外部播放器失败'
    }
  } finally {
    bridgeBusy.value = false
  }
}

function handleConfirm() {
  if (!canConfirm.value) return
  if (props.mode === 'dir') {
    emit('confirm', {
      source: props.source,
      mode: 'dir',
      currentPath: currentPath.value,
      paths: [currentPath.value],
      accountId: resolvedAccountId.value
    })
    return
  }
  const paths = Array.from(selectedSet.value)
  let accId = resolvedAccountId.value
  if (!accId && paths.length > 0) {
    accId = selectedAccountMap.value[paths[0]] || ''
  }
  emit('confirm', {
    source: props.source,
    mode: 'multi',
    currentPath: currentPath.value,
    paths,
    accountId: accId
  })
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

function formatModTime(unixSec: number): string {
  if (!unixSec || unixSec <= 0) return ''
  const d = new Date(unixSec * 1000)
  const pad = (n: number) => String(n).padStart(2, '0')
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}`
}

function onKeydownCapture(e: KeyboardEvent) {
  if (props.open && e.key === 'Escape') {
    e.stopImmediatePropagation()
    if (maintOp.value) {
      maintOp.value = null
      return
    }
    emit('close')
  }
}

function onAndroidBackCapture(e: Event) {
  if (!props.open) return
  e.preventDefault()
  e.stopImmediatePropagation()
  if (maintOp.value) {
    maintOp.value = null
    return
  }
  emit('close')
}

watch(keyword, () => {
  resetListScroll()
})

watch(listEl, (el) => {
  listResizeObs?.disconnect()
  listResizeObs = null
  if (!el) return
  measureListMetrics()
  if (typeof ResizeObserver !== 'undefined') {
    listResizeObs = new ResizeObserver(() => measureListMetrics())
    listResizeObs.observe(el)
  }
})

watch(
  () => props.open,
  (isOpen) => {
    if (isOpen) {
      currentPath.value = ''
      parentPath.value = ''
      rows.value = []
      selectedSet.value = new Set()
      selectedAccountMap.value = {}
      bridgeBanner.value = null
      maintOp.value = null
      showSkeleton.value = false
      resetListScroll()
      const startPath = props.source === 'vfs' ? props.initialPath || '/' : props.initialPath || ''
      void fetchDirectory(startPath)
    } else {
      abortInFlight()
      clearSkeletonTimer()
      showSkeleton.value = false
      loading.value = false
    }
  },
  { immediate: true }
)

onMounted(() => {
  window.addEventListener('keydown', onKeydownCapture, true)
  window.addEventListener('rockpan:back', onAndroidBackCapture, true)
})
onUnmounted(() => {
  window.removeEventListener('keydown', onKeydownCapture, true)
  window.removeEventListener('rockpan:back', onAndroidBackCapture, true)
  abortInFlight()
  clearSkeletonTimer()
  listResizeObs?.disconnect()
  listResizeObs = null
  if (scrollRafId !== null) {
    window.cancelAnimationFrame(scrollRafId)
    scrollRafId = null
  }
})
</script>

<template>
  <div v-if="open" class="rp-fb-backdrop" @click.self="emit('close')">
    <div class="rp-fb-sheet" role="dialog" aria-modal="true" :aria-label="computedTitle">
      <!-- 顶部标题栏 -->
      <header class="rp-fb-header">
        <div class="rp-fb-header__titles">
          <h3 class="rp-fb-header__title">{{ computedTitle }}</h3>
          <span class="rp-fb-header__badge">
            {{ source === 'vfs' ? '云端轻维护视图' : '受保护本地选择器' }}
          </span>
        </div>
        <button
          type="button"
          class="rp-fb-icon-btn"
          aria-label="关闭文件浏览抽屉"
          @click="emit('close')"
        >
          <X :size="18" :stroke-width="1.5" />
        </button>
      </header>

      <!-- 面包屑导航与返回上级栏 -->
      <div class="rp-fb-nav">
        <button
          type="button"
          class="rp-fb-icon-btn"
          :disabled="!canGoUp || loading"
          aria-label="返回上级目录"
          @click="goUp"
        >
          <ArrowUp :size="16" :stroke-width="1.6" />
        </button>

        <nav class="rp-fb-crumbs" aria-label="目录层级路径">
          <template v-for="(crumb, idx) in breadcrumbs" :key="`${crumb.path}-${idx}`">
            <ChevronRight
              v-if="idx > 0"
              :size="14"
              :stroke-width="1.5"
              class="rp-fb-crumbs__sep"
            />
            <button
              type="button"
              class="rp-fb-crumbs__btn"
              :class="{ 'rp-fb-crumbs__btn--active': idx === breadcrumbs.length - 1 }"
              @click="navigateTo(crumb.path)"
            >
              {{ crumb.label }}
            </button>
          </template>
        </nav>

        <button
          type="button"
          class="rp-fb-icon-btn"
          :disabled="loading"
          aria-label="刷新当前目录"
          @click="fetchDirectory(currentPath, { forceRefreshRoots: source === 'local' })"
        >
          <RefreshCw :size="15" :stroke-width="1.5" />
        </button>
      </div>

      <!-- 本地快捷位置胶囊栏（仅本地模式展示） -->
      <div v-if="source === 'local' && localRoots.length > 0" class="rp-fb-roots">
        <button
          v-for="rt in localRoots"
          :key="rt.path"
          type="button"
          class="rp-fb-root-chip"
          :class="{ 'rp-fb-root-chip--active': currentPath === rt.path }"
          @click="navigateTo(rt.path)"
        >
          <Home v-if="rt.category === 'home'" :size="13" :stroke-width="1.6" />
          <HardDrive v-else-if="rt.category === 'drive'" :size="13" :stroke-width="1.6" />
          <Folder v-else :size="13" :stroke-width="1.6" />
          <span>{{ rt.label }}</span>
        </button>
      </div>

      <!-- 搜索过滤与多选快捷操作栏 -->
      <div class="rp-fb-toolbar">
        <div class="rp-fb-search">
          <Search :size="15" :stroke-width="1.5" class="rp-fb-search__icon" />
          <input
            v-model="keyword"
            type="search"
            class="rp-fb-search__input"
            placeholder="过滤当前页文件或文件夹名称…"
            aria-label="按关键字过滤当前目录条目"
          />
        </div>

        <div v-if="mode === 'multi' && selectableRowsInView.length > 0" class="rp-fb-multi-tools">
          <button type="button" class="rp-fb-mini-btn" @click="toggleSelectAllInView">
            {{ allInViewSelected ? '取消本页' : '全选本页' }}
          </button>
          <button
            v-if="selectedCount > 0"
            type="button"
            class="rp-fb-mini-btn"
            @click="clearSelection"
          >
            清空 ({{ selectedCount }})
          </button>
        </div>
        <button
          v-if="showVFSExternalActions"
          type="button"
          class="rp-fb-mini-btn rp-fb-mkdir-btn"
          :disabled="loading || maintBusy"
          aria-label="在当前云端目录新建文件夹"
          @click="openMaintMkdir"
        >
          <FolderPlus :size="14" :stroke-width="1.6" />
          <span>新建文件夹</span>
        </button>
      </div>

      <!-- 云端轻维护交互卡片（新建 / 重命名 / 移动 / 跨盘流式复制 / 双重确认删除） -->
      <form v-if="maintOp" class="rp-fb-maint" @submit.prevent="submitMaintAction">
        <div class="rp-fb-maint__head">
          <span class="rp-fb-maint__title">
            <template v-if="maintOp.mode === 'mkdir'">在 {{ currentPath }} 新建文件夹</template>
            <template v-else-if="maintOp.mode === 'rename'">
              重命名「{{ maintOp.target?.name }}」
            </template>
            <template v-else-if="maintOp.mode === 'move'">
              同盘移动「{{ maintOp.target?.name }}」
            </template>
            <template v-else-if="maintOp.mode === 'copy'">
              流式复制「{{ maintOp.target?.name }}」（支持跨网盘）
            </template>
            <template v-else>确认删除云端条目「{{ maintOp.target?.name }}」</template>
          </span>
          <button
            type="button"
            class="rp-fb-icon-btn"
            aria-label="关闭当前维护操作"
            @click="maintOp = null"
          >
            <X :size="15" :stroke-width="1.5" />
          </button>
        </div>

        <template v-if="maintOp.mode === 'mkdir' || maintOp.mode === 'rename'">
          <input
            v-model="maintOp.inputValue"
            class="rp-input"
            :placeholder="maintOp.mode === 'mkdir' ? '输入新文件夹名称' : '输入新名称'"
            :disabled="maintBusy"
          />
        </template>

        <template v-else-if="maintOp.mode === 'move' || maintOp.mode === 'copy'">
          <input
            v-model="maintOp.dstDir"
            class="rp-input rp-fb-maint__mono"
            :placeholder="
              maintOp.mode === 'copy'
                ? '目标挂载路径（如 /driveB/Backup，支持跨盘）'
                : '同一挂载内目标文件夹路径'
            "
            :disabled="maintBusy"
          />
          <div v-if="maintQuickDirs.length > 0" class="rp-fb-maint__chips">
            <button
              v-for="qd in maintQuickDirs"
              :key="qd.path"
              type="button"
              class="rp-fb-root-chip"
              :class="{ 'rp-fb-root-chip--active': maintOp.dstDir === qd.path }"
              @click="maintOp.dstDir = qd.path"
            >
              {{ qd.label }}
            </button>
          </div>
          <input
            v-if="maintOp.mode === 'copy'"
            v-model="maintOp.inputValue"
            class="rp-input"
            placeholder="可选：目标新文件名（留空保持原名，同目录自动加副本后缀）"
            :disabled="maintBusy"
          />
        </template>

        <template v-else-if="maintOp.mode === 'delete'">
          <p class="rp-fb-maint__warn">
            危险操作：将从对应网盘永久移除「{{ maintOp.target?.name }}」。请在下方完整输入目标名称以解锁删除按钮：
          </p>
          <input
            v-model="maintOp.confirmName"
            class="rp-input rp-fb-maint__mono"
            :placeholder="`请输入 ${maintOp.target?.name}`"
            :disabled="maintBusy"
          />
        </template>

        <div class="rp-fb-maint__btns">
          <button
            type="button"
            class="rp-btn rp-btn--ghost"
            :disabled="maintBusy"
            @click="maintOp = null"
          >
            取消
          </button>
          <button
            type="submit"
            class="rp-btn"
            :class="maintOp.mode === 'delete' ? 'rp-btn--danger-solid' : 'rp-btn--primary'"
            :disabled="
              maintBusy ||
              (maintOp.mode === 'delete' &&
                maintOp.confirmName.trim() !== (maintOp.target?.name || ''))
            "
          >
            {{
              maintOp.mode === 'mkdir'
                ? '创建'
                : maintOp.mode === 'rename'
                  ? '保存新名称'
                  : maintOp.mode === 'move'
                    ? '执行移动'
                    : maintOp.mode === 'copy'
                      ? '开始流式复制'
                      : '确认永久删除'
            }}
          </button>
        </div>
      </form>

      <!-- 主列表区：覆盖 Skeleton 加载态 / 错误态 / 空目录态 / 条目列表 -->
      <div
        v-if="bridgeBanner"
        class="rp-fb-banner"
        :class="`rp-fb-banner--${bridgeBanner.tone}`"
      >
        <span>{{ bridgeBanner.text }}</span>
        <button
          type="button"
          class="rp-fb-banner__close"
          aria-label="关闭外部联动提示"
          @click="bridgeBanner = null"
        >
          <X :size="14" :stroke-width="1.5" />
        </button>
      </div>

      <div
        ref="listEl"
        class="rp-fb-list"
        role="listbox"
        :aria-multiselectable="mode === 'multi'"
        @scroll.passive="handleListScroll"
      >
        <!-- 1. 延迟 Skeleton 加载态（>120ms 才展示，避免快切换闪烁） -->
        <div v-if="showSkeleton" class="rp-fb-skeleton" aria-busy="true" aria-label="正在加载目录">
          <div v-for="n in 5" :key="n" class="rp-fb-skeleton__row">
            <div class="rp-fb-skeleton__icon" />
            <div class="rp-fb-skeleton__lines">
              <div class="rp-fb-skeleton__title" />
              <div class="rp-fb-skeleton__sub" />
            </div>
          </div>
        </div>

        <!-- 2. 错误态 -->
        <div v-else-if="errorMsg" class="rp-fb-state">
          <p class="rp-fb-state__err">{{ errorMsg }}</p>
          <div class="rp-fb-state__actions">
            <button
              type="button"
              class="rp-btn rp-btn--secondary"
              @click="fetchDirectory(currentPath)"
            >
              <span>重试加载</span>
            </button>
            <button
              v-if="source === 'vfs' && currentPath !== '/'"
              type="button"
              class="rp-btn rp-btn--ghost"
              @click="navigateTo('/')"
            >
              <span>返回全部挂载根</span>
            </button>
          </div>
        </div>

        <!-- 3. 空态 -->
        <div v-else-if="!loading && filteredRows.length === 0" class="rp-fb-state">
          <p class="rp-fb-state__text">
            {{
              keyword.trim()
                ? '没有匹配当前过滤关键字的条目'
                : source === 'vfs' && currentPath === '/'
                  ? '当前尚无激活的网盘挂载点 — 请先开启任一网盘挂载'
                  : mode === 'dir'
                    ? '当前文件夹下没有子目录，可直接点击右下角「选择当前目录」'
                    : '此目录为空'
            }}
          </p>
        </div>

        <!-- 4. 固定行高虚拟滚动条目列表（O(1) DOM 节点，触控热区 >= 44px） -->
        <div
          v-else-if="filteredRows.length > 0"
          class="rp-fb-virtual-spacer"
          role="presentation"
          :style="{ height: `${totalVirtualHeight}px` }"
        >
          <div
            class="rp-fb-virtual-window"
            role="presentation"
            :style="{ transform: `translate3d(0, ${virtualOffsetY}px, 0)` }"
          >
            <div
              v-for="row in visibleRows"
              :key="row.path"
              class="rp-fb-row"
              :class="{ 'rp-fb-row--selected': selectedSet.has(row.path) }"
              role="option"
              :aria-selected="selectedSet.has(row.path)"
            >
              <!-- 多选勾选热区（>= 44x44px），支持勾选文件与单层文件夹 -->
              <button
                v-if="isRowSelectableInMulti(row)"
                type="button"
                class="rp-fb-check"
                :class="{ 'rp-fb-check--on': selectedSet.has(row.path) }"
                :aria-label="`${selectedSet.has(row.path) ? '取消勾选' : '勾选'} ${row.name}`"
                @click.stop="toggleSelectRow(row)"
              >
                <Check v-if="selectedSet.has(row.path)" :size="14" :stroke-width="2" />
              </button>

              <!-- 主行点击热区：文件夹点击进入下钻，文件点击切换勾选 -->
              <button
                type="button"
                class="rp-fb-row__main"
                :disabled="mode === 'dir' && !row.isDir"
                @click="handleRowActivate(row)"
              >
                <span class="rp-fb-row__icon" :class="{ 'rp-fb-row__icon--dir': row.isDir }">
                  <HardDrive v-if="row.category === 'drive'" :size="18" :stroke-width="1.5" />
                  <Home v-else-if="row.category === 'home'" :size="18" :stroke-width="1.5" />
                  <Folder v-else-if="row.isDir" :size="18" :stroke-width="1.5" />
                  <FileVideo v-else-if="row.category === 'video'" :size="18" :stroke-width="1.5" />
                  <FileAudio v-else-if="row.category === 'audio'" :size="18" :stroke-width="1.5" />
                  <FileImage v-else-if="row.category === 'image'" :size="18" :stroke-width="1.5" />
                  <FileText v-else-if="row.category === 'doc'" :size="18" :stroke-width="1.5" />
                  <Archive v-else-if="row.category === 'archive'" :size="18" :stroke-width="1.5" />
                  <File v-else :size="18" :stroke-width="1.5" />
                </span>

                <span class="rp-fb-row__text">
                  <span class="rp-fb-row__name">
                    {{ row.mountLabel || row.name }}
                  </span>
                  <span class="rp-fb-row__meta">
                    {{ row.metaText }}
                  </span>
                </span>

                <ChevronRight
                  v-if="row.isDir"
                  :size="16"
                  :stroke-width="1.5"
                  class="rp-fb-row__chevron"
                />
              </button>

              <div v-if="showVFSExternalActions" class="rp-fb-row__actions">
                <button
                  v-if="!row.isDir"
                  type="button"
                  class="rp-fb-icon-btn"
                  :disabled="bridgeBusy || maintBusy"
                  :aria-label="`用外部播放器播放 ${row.name}`"
                  title="外部播放器播放 (HMAC 流)"
                  @click.stop="handleOpenRowInPlayer(row)"
                >
                  <Play :size="15" :stroke-width="1.5" />
                </button>
                <button
                  v-if="!row.isDir"
                  type="button"
                  class="rp-fb-icon-btn"
                  :disabled="bridgeBusy || maintBusy"
                  :aria-label="`推送 ${row.name} 至 Aria2 / Motrix`"
                  title="推送至 Aria2 / Motrix"
                  @click.stop="handlePushRowToRPC(row)"
                >
                  <Send :size="15" :stroke-width="1.5" />
                </button>
                <button
                  type="button"
                  class="rp-fb-icon-btn"
                  :disabled="bridgeBusy || maintBusy"
                  :aria-label="`重命名 ${row.name}`"
                  title="重命名"
                  @click.stop="openMaintRowAction('rename', row)"
                >
                  <Pencil :size="15" :stroke-width="1.5" />
                </button>
                <button
                  type="button"
                  class="rp-fb-icon-btn"
                  :disabled="bridgeBusy || maintBusy"
                  :aria-label="`移动 ${row.name}`"
                  title="移动到（同盘）"
                  @click.stop="openMaintRowAction('move', row)"
                >
                  <FolderInput :size="15" :stroke-width="1.5" />
                </button>
                <button
                  v-if="!row.isDir"
                  type="button"
                  class="rp-fb-icon-btn"
                  :disabled="bridgeBusy || maintBusy"
                  :aria-label="`流式复制 ${row.name}`"
                  title="复制到（支持跨网盘）"
                  @click.stop="openMaintRowAction('copy', row)"
                >
                  <Copy :size="15" :stroke-width="1.5" />
                </button>
                <button
                  type="button"
                  class="rp-fb-icon-btn rp-fb-icon-btn--danger"
                  :disabled="bridgeBusy || maintBusy"
                  :aria-label="`删除 ${row.name}`"
                  :title="allowVFSDelete ? '删除（需输入名称确认）' : '云端删除默认关闭（请在设置页开启）'"
                  @click.stop="openMaintRowAction('delete', row)"
                >
                  <Trash2 :size="15" :stroke-width="1.5" />
                </button>
              </div>
            </div>
          </div>
        </div>
      </div>

      <!-- 底部状态提示与确认栏 -->
      <footer class="rp-fb-footer">
        <div class="rp-fb-footer__current">
          <span class="rp-fb-footer__label">
            {{ mode === 'dir' ? '当前位置：' : '当前浏览：' }}
          </span>
          <code class="rp-fb-footer__path">
            {{ currentPath || (source === 'local' ? '本机磁盘与快捷目录' : '/') }}
          </code>
        </div>
        <div class="rp-fb-footer__btns">
          <button
            v-if="showVFSExternalActions && mode === 'multi' && selectedVFSFilePaths.length > 0"
            type="button"
            class="rp-btn rp-btn--secondary"
            :disabled="bridgeBusy || loading"
            @click="handlePushSelectedToRPC"
          >
            <Send :size="14" :stroke-width="1.5" />
            <span>推送至 Aria2 ({{ selectedVFSFilePaths.length }})</span>
          </button>
          <button type="button" class="rp-btn rp-btn--ghost" @click="emit('close')">
            <span>取消</span>
          </button>
          <button
            type="button"
            class="rp-btn rp-btn--primary"
            :disabled="!canConfirm"
            @click="handleConfirm"
          >
            <span>{{ computedConfirmText }}</span>
          </button>
        </div>
      </footer>
    </div>
  </div>
</template>

<style scoped>
.rp-fb-backdrop {
  position: fixed;
  inset: 0;
  z-index: 60;
  display: flex;
  align-items: center;
  justify-content: center;
  padding: var(--space-4);
  background-color: var(--color-overlay-backdrop);
}

.rp-fb-sheet {
  width: 100%;
  max-width: 42rem;
  max-height: 86vh;
  display: flex;
  flex-direction: column;
  border-radius: var(--radius-lg);
  background-color: var(--color-material-solid);
  box-shadow: var(--shadow-sheet);
  border: 1px solid var(--color-separator);
  overflow: hidden;
}

.rp-fb-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-3);
  padding: var(--space-3) var(--space-4);
  border-bottom: 1px solid var(--color-separator);
}

.rp-fb-header__titles {
  display: flex;
  align-items: center;
  gap: var(--space-2);
  min-width: 0;
}

.rp-fb-header__title {
  margin: 0;
  font-size: var(--text-title-3);
  font-weight: 600;
  color: var(--color-label-primary);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.rp-fb-header__badge {
  flex-shrink: 0;
  padding: 0.125rem var(--space-2);
  border-radius: var(--radius-pill);
  background-color: var(--color-accent-tint);
  color: var(--color-accent);
  font-size: var(--text-caption);
  font-weight: 600;
}

.rp-fb-icon-btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  min-width: 2.75rem;
  min-height: 2.75rem;
  border: none;
  border-radius: var(--radius-xs);
  background-color: transparent;
  color: var(--color-label-secondary);
  cursor: pointer;
  flex-shrink: 0;
  transition: background-color var(--dur-fast) var(--ease-press),
    color var(--dur-fast) var(--ease-press);
}

.rp-fb-icon-btn:hover:not(:disabled) {
  background-color: var(--color-bg-secondary);
  color: var(--color-label-primary);
}

.rp-fb-icon-btn:disabled {
  opacity: 0.38;
  cursor: not-allowed;
}

.rp-fb-nav {
  display: flex;
  align-items: center;
  gap: var(--space-1);
  padding: var(--space-1) var(--space-3);
  border-bottom: 1px solid var(--color-separator);
  background-color: var(--color-bg-tertiary);
}

.rp-fb-crumbs {
  flex: 1;
  min-width: 0;
  display: flex;
  align-items: center;
  gap: var(--space-1);
  overflow-x: auto;
  scrollbar-width: thin;
}

.rp-fb-crumbs__sep {
  color: var(--color-label-tertiary);
  flex-shrink: 0;
}

.rp-fb-crumbs__btn {
  min-height: 2.25rem;
  padding: 0 var(--space-2);
  border: none;
  border-radius: var(--radius-xs);
  background-color: transparent;
  color: var(--color-label-secondary);
  font-size: var(--text-subheadline);
  font-weight: 500;
  white-space: nowrap;
  cursor: pointer;
}

.rp-fb-crumbs__btn:hover {
  background-color: var(--color-bg-secondary);
  color: var(--color-label-primary);
}

.rp-fb-crumbs__btn--active {
  color: var(--color-accent);
  font-weight: 600;
}

.rp-fb-roots {
  display: flex;
  align-items: center;
  gap: var(--space-2);
  padding: var(--space-2) var(--space-4);
  overflow-x: auto;
  border-bottom: 1px solid var(--color-separator);
}

.rp-fb-root-chip {
  display: inline-flex;
  align-items: center;
  gap: var(--space-1);
  min-height: 2.75rem;
  padding: 0 var(--space-3);
  border-radius: var(--radius-pill);
  border: 1px solid var(--color-separator);
  background-color: var(--color-bg-tertiary);
  color: var(--color-label-secondary);
  font-size: var(--text-footnote);
  font-weight: 500;
  white-space: nowrap;
  cursor: pointer;
  flex-shrink: 0;
  transition: background-color var(--dur-fast) var(--ease-press),
    border-color var(--dur-fast) var(--ease-press);
}

.rp-fb-root-chip--active {
  border-color: var(--color-accent);
  background-color: var(--color-accent-tint);
  color: var(--color-accent);
  font-weight: 600;
}

.rp-fb-toolbar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-2);
  padding: var(--space-2) var(--space-4);
  border-bottom: 1px solid var(--color-separator);
}

.rp-fb-search {
  flex: 1;
  min-width: 0;
  position: relative;
  display: flex;
  align-items: center;
}

.rp-fb-search__icon {
  position: absolute;
  left: var(--space-3);
  color: var(--color-label-tertiary);
  pointer-events: none;
}

.rp-fb-search__input {
  width: 100%;
  min-height: 2.75rem;
  padding: 0 var(--space-3) 0 var(--space-8);
  border-radius: var(--radius-sm);
  border: 1px solid var(--color-separator);
  background-color: var(--color-bg-tertiary);
  color: var(--color-label-primary);
  font-size: var(--text-subheadline);
}

.rp-fb-multi-tools {
  display: flex;
  align-items: center;
  gap: var(--space-2);
  flex-shrink: 0;
}

.rp-fb-mini-btn {
  min-height: 2.75rem;
  padding: 0 var(--space-3);
  border-radius: var(--radius-sm);
  border: 1px solid var(--color-separator);
  background-color: var(--color-bg-tertiary);
  color: var(--color-accent);
  font-size: var(--text-footnote);
  font-weight: 600;
  cursor: pointer;
}

.rp-fb-list {
  flex: 1;
  min-height: 15rem;
  max-height: 24rem;
  overflow-y: auto;
  contain: content;
  background-color: var(--color-bg-tertiary);
}

.rp-fb-virtual-spacer {
  position: relative;
  width: 100%;
}

.rp-fb-virtual-window {
  position: absolute;
  top: 0;
  left: 0;
  right: 0;
  will-change: transform;
}

.rp-fb-row {
  display: flex;
  align-items: center;
  height: 3.5rem;
  box-sizing: border-box;
  border-bottom: 1px solid var(--color-separator);
  transition: background-color var(--dur-fast) var(--ease-press);
}

.rp-fb-row:last-child {
  border-bottom: none;
}

.rp-fb-row--selected {
  background-color: var(--color-accent-tint);
}

.rp-fb-check {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  min-width: 2.75rem;
  height: 2.75rem;
  margin-left: var(--space-2);
  border: none;
  background: transparent;
  cursor: pointer;
  flex-shrink: 0;
}

.rp-fb-check::before {
  content: '';
  position: absolute;
  width: 1.25rem;
  height: 1.25rem;
  border-radius: var(--radius-xs);
  border: 1.5px solid var(--color-gray);
  background-color: var(--color-bg-base);
}

.rp-fb-check {
  position: relative;
  color: var(--color-accent-contrast);
}

.rp-fb-check--on::before {
  border-color: var(--color-accent);
  background-color: var(--color-accent);
}

.rp-fb-check :deep(svg) {
  position: relative;
  z-index: 1;
}

.rp-fb-row__main {
  flex: 1;
  min-width: 0;
  height: 100%;
  min-height: 2.75rem;
  display: flex;
  align-items: center;
  gap: var(--space-3);
  padding: var(--space-1) var(--space-4);
  border: none;
  background: transparent;
  text-align: left;
  cursor: pointer;
}

.rp-fb-row__main:hover:not(:disabled) {
  background-color: var(--color-bg-secondary);
}

.rp-fb-row__main:disabled {
  opacity: 0.45;
  cursor: not-allowed;
}

.rp-fb-row__icon {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  color: var(--color-label-secondary);
  flex-shrink: 0;
}

.rp-fb-row__icon--dir {
  color: var(--color-accent);
}

.rp-fb-row__text {
  flex: 1;
  min-width: 0;
  display: flex;
  flex-direction: column;
}

.rp-fb-row__name {
  font-size: var(--text-body);
  font-weight: 500;
  color: var(--color-label-primary);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.rp-fb-row__meta {
  font-size: var(--text-caption);
  color: var(--color-label-secondary);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.rp-fb-row__chevron {
  color: var(--color-label-tertiary);
  flex-shrink: 0;
}

.rp-fb-row__actions {
  display: flex;
  align-items: center;
  gap: var(--space-1);
  padding-right: var(--space-2);
  flex-shrink: 0;
}

.rp-fb-banner {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-2);
  padding: var(--space-2) var(--space-4);
  font-size: var(--text-footnote);
  border-bottom: 1px solid var(--color-separator);
}

.rp-fb-banner--success {
  background-color: var(--color-green-tint);
  color: var(--color-green);
}

.rp-fb-banner--info {
  background-color: var(--color-accent-tint);
  color: var(--color-accent);
}

.rp-fb-banner--error {
  background-color: var(--color-red-tint);
  color: var(--color-red);
}

.rp-fb-banner__close {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  min-width: 2rem;
  min-height: 2rem;
  border: none;
  background: transparent;
  color: inherit;
  cursor: pointer;
}

.rp-fb-skeleton {
  display: flex;
  flex-direction: column;
  gap: var(--space-3);
  padding: var(--space-4);
}

.rp-fb-skeleton__row {
  display: flex;
  align-items: center;
  gap: var(--space-3);
}

.rp-fb-skeleton__icon {
  width: 2rem;
  height: 2rem;
  border-radius: var(--radius-xs);
  background-color: var(--color-bg-secondary);
  flex-shrink: 0;
}

.rp-fb-skeleton__lines {
  flex: 1;
  display: flex;
  flex-direction: column;
  gap: var(--space-1);
}

.rp-fb-skeleton__title {
  width: 55%;
  height: 0.875rem;
  border-radius: var(--radius-xs);
  background-color: var(--color-bg-secondary);
}

.rp-fb-skeleton__sub {
  width: 32%;
  height: 0.6875rem;
  border-radius: var(--radius-xs);
  background-color: var(--color-bg-secondary);
}

.rp-fb-state {
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: var(--space-3);
  min-height: 14rem;
  padding: var(--space-6) var(--space-4);
  text-align: center;
}

.rp-fb-state__text {
  margin: 0;
  font-size: var(--text-body);
  color: var(--color-label-secondary);
}

.rp-fb-state__err {
  margin: 0;
  font-size: var(--text-body);
  color: var(--color-red);
}

.rp-fb-state__actions {
  display: flex;
  align-items: center;
  gap: var(--space-2);
}

.rp-fb-footer {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-3);
  padding: var(--space-3) var(--space-4);
  border-top: 1px solid var(--color-separator);
}

.rp-fb-footer__current {
  flex: 1;
  min-width: 12rem;
  display: flex;
  align-items: center;
  gap: var(--space-1);
  overflow: hidden;
}

.rp-fb-footer__label {
  font-size: var(--text-footnote);
  color: var(--color-label-secondary);
  flex-shrink: 0;
}

.rp-fb-footer__path {
  font-family: var(--font-mono);
  font-size: var(--text-footnote);
  color: var(--color-label-primary);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.rp-fb-footer__btns {
  display: flex;
  align-items: center;
  gap: var(--space-2);
  margin-left: auto;
}

@media (prefers-reduced-motion: reduce) {
  .rp-fb-icon-btn,
  .rp-fb-root-chip,
  .rp-fb-row {
    transition: none;
  }
}

.rp-fb-mkdir-btn {
  display: inline-flex;
  align-items: center;
  gap: var(--space-1);
  flex-shrink: 0;
}

.rp-fb-icon-btn--danger:hover:not(:disabled) {
  background-color: var(--color-red-tint);
  color: var(--color-red);
}

.rp-fb-maint {
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
  padding: var(--space-3) var(--space-4);
  border-bottom: 1px solid var(--color-separator);
  background-color: var(--color-bg-secondary);
}

.rp-fb-maint__head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-2);
}

.rp-fb-maint__title {
  font-size: var(--text-subheadline);
  font-weight: 600;
  color: var(--color-label-primary);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.rp-fb-maint__mono {
  font-family: var(--font-mono);
  font-size: var(--text-footnote);
}

.rp-fb-maint__chips {
  display: flex;
  flex-wrap: wrap;
  gap: var(--space-1);
}

.rp-fb-maint__warn {
  margin: 0;
  padding: var(--space-2) var(--space-3);
  border-radius: var(--radius-sm);
  background-color: var(--color-red-tint);
  color: var(--color-red);
  font-size: var(--text-caption);
  font-weight: 500;
}

.rp-fb-maint__btns {
  display: flex;
  justify-content: flex-end;
  gap: var(--space-2);
}

.rp-btn--danger-solid {
  background-color: var(--color-red);
  color: var(--color-accent-contrast);
}
</style>
