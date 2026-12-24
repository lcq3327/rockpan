<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import {
  AlertTriangle,
  Archive,
  ArrowDown,
  Calendar,
  Check,
  Download,
  File,
  FileText,
  Film,
  Folder,
  FolderOpen,
  Image,
  Lock,
  MoreHorizontal,
  MoreVertical,
  Music,
  RefreshCw,
  Trash2
} from 'lucide-vue-next'
import { formatByteSize, formatTimestampSec, type DriveFileEntryDTO } from '../api/client'
import { hasLocalFileDrag, type EntrySyncBadge } from '../composables/useLocalUploadQueue'
import { triggerHaptic } from '../utils/haptics'
import AlbumTimelinePanel from './AlbumTimelinePanel.vue'
import { isAlbumImageEntry } from '../utils/mediaPrefs'
import {
  getCachedThumbURL,
  isThumbCandidate,
  requestThumbURL,
  thumbCacheKey
} from '../utils/thumbCache'

const ROCKPAN_DRAG_MIME = 'application/x-rockpan-entries'

export interface InternalDragPayload {
  driveId: string
  paths: string[]
  names: string[]
  sourcePane?: 'left' | 'right'
  sourceDir?: string
}

const props = withDefaults(
  defineProps<{
    entries: DriveFileEntryDTO[]
    viewMode: 'list' | 'grid' | 'timeline'
    selectedPaths: string[]
    driveId?: string
    canDrag?: boolean
    canDropIntoFolder?: boolean
    dropForbiddenReason?: string
    cutPaths?: string[]
    loading?: boolean
    errorMessage?: string
    hasFilterQuery?: boolean
    isCoarsePointer?: boolean
    emptyHint?: string
    externalDrag?: InternalDragPayload | null
    paneId?: 'left' | 'right'
    currentPath?: string
    compact?: boolean
    listAriaLabel?: string
    isPhone?: boolean
    mobileSelectionMode?: boolean
    canDelete?: boolean
    footerSummary?: string
    refreshing?: boolean
    syncBadges?: Record<string, EntrySyncBadge>
  }>(),
  {
    driveId: '',
    canDrag: true,
    canDropIntoFolder: true,
    dropForbiddenReason: '当前网盘为只读模式，禁止投放至此文件夹',
    cutPaths: () => [],
    loading: false,
    errorMessage: '',
    hasFilterQuery: false,
    isCoarsePointer: false,
    emptyHint: '此文件夹为空，可直接拖入本地文件或点击上方「上传」',
    externalDrag: null,
    paneId: undefined,
    currentPath: '/',
    compact: false,
    listAriaLabel: '文件列表',
    isPhone: false,
    mobileSelectionMode: false,
    canDelete: true,
    footerSummary: '',
    refreshing: false,
    syncBadges: () => ({})
  }
)

const emit = defineEmits<{
  select: [payload: { entry: DriveFileEntryDTO; multi: boolean; range: boolean }]
  selectSet: [paths: string[]]
  toggleItem: [entry: DriveFileEntryDTO]
  toggleSelectAll: []
  clearSelection: []
  open: [entry: DriveFileEntryDTO]
  preview: [entry: DriveFileEntryDTO]
  contextmenu: [payload: { entry: DriveFileEntryDTO; x: number; y: number }]
  blankContextmenu: [payload: { x: number; y: number }]
  dragStartEntries: [payload: InternalDragPayload]
  dragEndEntries: []
  dropOnFolder: [
    payload: {
      targetFolder: DriveFileEntryDTO
      sourceDriveId: string
      paths: string[]
      copy: boolean
    }
  ]
  dropLocalOnFolder: [
    payload: {
      targetFolder: DriveFileEntryDTO
      dataTransfer: DataTransfer
    }
  ]
  dropForbidden: [reason: string]
  retry: []
  clearFilter: []
  quickDownload: [entry: DriveFileEntryDTO]
  quickDelete: [entry: DriveFileEntryDTO]
  pullRefresh: []
  scrollCollapseChange: [collapsed: boolean]
}>()

const viewportEl = ref<HTMLElement | null>(null)
const canvasEl = ref<HTMLElement | null>(null)
const scrollTop = ref(0)
const viewportHeight = ref(480)
const viewportWidth = ref(800)
const showSkeleton = ref(false)
const focusedIndex = ref(0)
const timelineActive = ref(false)
const isTimelineMode = computed(() => props.viewMode === 'timeline' || timelineActive.value)
const hasImagesInDir = computed(() =>
  props.entries.some((e) => !e.in_crypt_scope && isAlbumImageEntry(e))
)

watch(
  () => [props.driveId, props.currentPath, props.viewMode] as const,
  () => {
    timelineActive.value = false
  }
)

function handleTimelineSelect(entry: DriveFileEntryDTO) {
  emit('select', { entry, multi: false, range: false })
}

// 应用内拖拽状态
const activeDrag = ref<InternalDragPayload | null>(null)
const effectiveDrag = computed(() => activeDrag.value ?? props.externalDrag ?? null)
const hoverDropPath = ref('')
const hoverDropForbidden = ref(false)

const isMobileSelectionActive = computed(() =>
  Boolean(props.isPhone && (props.mobileSelectionMode || props.selectedPaths.length > 0))
)

// 移动端左滑快捷操作状态
const SWIPE_BTN_WIDTH = 72
const swipedPath = ref('')
const swipeOffset = ref(0)
const swipeDragging = ref(false)
const swipeMaxWidth = computed(() => (props.canDelete ? SWIPE_BTN_WIDTH * 2 : SWIPE_BTN_WIDTH))
let swipeStartX = 0
let swipeStartY = 0
let swipeStartPath = ''
let swipeBaseOffset = 0
let swipeLocked: 'none' | 'h' | 'v' = 'none'
let swipeWasOpen = false

// 移动端下拉刷新状态
const pullDistance = ref(0)
const pullReady = ref(false)
let pullActive = false
let pullEngaged = false
let pullStartX = 0
let pullStartY = 0
let lastCollapsed = false

function closeSwipe() {
  swipedPath.value = ''
  swipeOffset.value = 0
  swipeDragging.value = false
  swipeLocked = 'none'
}

watch(isMobileSelectionActive, (active) => {
  if (active) closeSwipe()
})

watch(
  () => [props.driveId, props.currentPath] as const,
  () => {
    closeSwipe()
    lastCollapsed = false
    emit('scrollCollapseChange', false)
  }
)

function toggleTimeline() {
  if (!hasImagesInDir.value && !timelineActive.value) return
  timelineActive.value = !timelineActive.value
}

// 虚拟滚动橡皮筋框选状态
const marquee = ref({
  active: false,
  left: 0,
  top: 0,
  width: 0,
  height: 0
})

let marqueeOrigin = { x: 0, y: 0, clientX: 0, clientY: 0 }
let marqueeLatestClient = { x: 0, y: 0 }
let marqueeAdditive = false
let marqueeBasePaths: string[] = []
let marqueeListening = false
let marqueeAutoScrollRaf: number | null = null

let skeletonTimer: number | null = null
let rafId: number | null = null
let resizeObs: ResizeObserver | null = null
let longPressTimer: number | null = null
let pressStart = { x: 0, y: 0 }
let suppressClick = false

watch(
  () => props.loading,
  (isLoading) => {
    if (skeletonTimer !== null) {
      window.clearTimeout(skeletonTimer)
      skeletonTimer = null
    }
    if (!isLoading) {
      showSkeleton.value = false
      return
    }
    skeletonTimer = window.setTimeout(() => {
      if (props.loading) {
        showSkeleton.value = true
      }
    }, 300)
  },
  { immediate: true }
)

watch(
  () => props.entries.length,
  (len) => {
    if (focusedIndex.value >= len) {
      focusedIndex.value = Math.max(0, len - 1)
    }
  }
)

watch(
  () => props.selectedPaths,
  (paths) => {
    if (paths.length === 1) {
      const idx = props.entries.findIndex((e) => e.path === paths[0])
      if (idx >= 0) {
        focusedIndex.value = idx
      }
    }
  }
)

const selectedSet = computed(() => new Set(props.selectedPaths))
const cutSet = computed(() => new Set(props.cutPaths))
const allSelected = computed(
  () => props.entries.length > 0 && props.entries.every((e) => selectedSet.value.has(e.path))
)
const someSelected = computed(() => props.entries.some((e) => selectedSet.value.has(e.path)))

const listRowHeight = computed(() => (props.isPhone ? 60 : props.isCoarsePointer ? 52 : 44))
const gridRowHeight = computed(() => (props.isPhone ? 136 : 156))
const gridMinColWidth = computed(() => (props.isPhone ? 104 : 148))
const overscanRows = 4
const bottomBlankHeight = computed(() => (props.isPhone ? (props.footerSummary ? 88 : 56) : 72))

const gridCols = computed(() => {
  if (props.viewMode !== 'grid' || isTimelineMode.value) return 1
  const usable = Math.max(280, viewportWidth.value - 16)
  return Math.max(
    props.isPhone ? 3 : 2,
    Math.floor((usable + 12) / (gridMinColWidth.value + 12))
  )
})

const rowHeight = computed(() =>
  props.viewMode === 'grid' && !isTimelineMode.value ? gridRowHeight.value : listRowHeight.value
)

const totalRows = computed(() => {
  if (props.entries.length === 0) return 0
  return Math.ceil(props.entries.length / gridCols.value)
})

const totalCanvasHeight = computed(() => totalRows.value * rowHeight.value + bottomBlankHeight.value)

const startRow = computed(() => {
  if (totalRows.value === 0) return 0
  return Math.max(0, Math.floor(scrollTop.value / rowHeight.value) - overscanRows)
})

const endRow = computed(() => {
  if (totalRows.value === 0) return 0
  const visible = Math.ceil(viewportHeight.value / rowHeight.value)
  return Math.min(totalRows.value, startRow.value + visible + overscanRows * 2)
})

const offsetY = computed(() => startRow.value * rowHeight.value)

const visibleRows = computed(() => {
  const cols = gridCols.value
  const out: Array<{ rowIndex: number; items: DriveFileEntryDTO[] }> = []
  for (let r = startRow.value; r < endRow.value; r++) {
    const startIdx = r * cols
    out.push({
      rowIndex: r,
      items: props.entries.slice(startIdx, startIdx + cols)
    })
  }
  return out
})

function splitMiddleFilename(name: string): { head: string; tail: string } {
  const dot = name.lastIndexOf('.')
  if (dot > 0 && dot < name.length - 1 && name.length - dot <= 10) {
    const stemTailLen = Math.min(dot - 1, 2)
    return {
      head: name.slice(0, dot - stemTailLen),
      tail: name.slice(dot - stemTailLen)
    }
  }
  if (name.length > 14) {
    return {
      head: name.slice(0, -4),
      tail: name.slice(-4)
    }
  }
  return { head: name, tail: '' }
}

function handleScroll() {
  if (swipedPath.value && swipeLocked !== 'h') {
    closeSwipe()
  }
  if (rafId !== null) return
  rafId = window.requestAnimationFrame(() => {
    rafId = null
    if (viewportEl.value) {
      const top = viewportEl.value.scrollTop
      scrollTop.value = top
      const collapsed = top > 36
      if (collapsed !== lastCollapsed) {
        lastCollapsed = collapsed
        emit('scrollCollapseChange', collapsed)
      }
    }
  })
}

function updateViewportMetrics() {
  if (!viewportEl.value) return
  viewportHeight.value = viewportEl.value.clientHeight || 480
  viewportWidth.value = viewportEl.value.clientWidth || 800
}

function scrollToTop() {
  if (viewportEl.value) {
    viewportEl.value.scrollTop = 0
  }
  scrollTop.value = 0
  if (lastCollapsed) {
    lastCollapsed = false
    emit('scrollCollapseChange', false)
  }
}

function focusIndex(idx: number) {
  if (props.entries.length === 0) return
  const clamped = Math.max(0, Math.min(props.entries.length - 1, idx))
  focusedIndex.value = clamped
  const target = props.entries[clamped]
  if (target) {
    emit('select', { entry: target, multi: false, range: false })
  }
  const el = viewportEl.value
  if (!el) return
  const rowIdx = Math.floor(clamped / gridCols.value)
  const top = rowIdx * rowHeight.value
  const bottom = top + rowHeight.value
  if (top < el.scrollTop) {
    el.scrollTop = top
  } else if (bottom > el.scrollTop + el.clientHeight) {
    el.scrollTop = bottom - el.clientHeight
  }
}

function handleItemClick(entry: DriveFileEntryDTO, idx: number, ev: MouseEvent) {
  if (suppressClick) {
    suppressClick = false
    return
  }
  if (props.isPhone && swipedPath.value) {
    closeSwipe()
    return
  }
  focusedIndex.value = idx
  if ((props.isCoarsePointer || props.isPhone) && !ev.ctrlKey && !ev.metaKey && !ev.shiftKey) {
    if (isMobileSelectionActive.value || props.selectedPaths.length > 0) {
      emit('toggleItem', entry)
    } else {
      handleItemDblClick(entry)
    }
    return
  }
  emit('select', {
    entry,
    multi: ev.ctrlKey || ev.metaKey,
    range: ev.shiftKey
  })
}

function handleMobileRowTouchStart(entry: DriveFileEntryDTO, ev: TouchEvent) {
  if (!props.isPhone || isMobileSelectionActive.value || ev.touches.length !== 1) return
  const touch = ev.touches[0]
  // 留出系统边缘侧滑返回安全区（左右各 24px）
  if (touch.clientX < 24 || touch.clientX > window.innerWidth - 24) return
  if (swipedPath.value && swipedPath.value !== entry.path) {
    closeSwipe()
  }
  swipeStartX = touch.clientX
  swipeStartY = touch.clientY
  swipeStartPath = entry.path
  swipeBaseOffset = swipedPath.value === entry.path ? -swipeMaxWidth.value : 0
  swipeWasOpen = swipedPath.value === entry.path
  swipeLocked = 'none'
  swipeDragging.value = false
}

function handleMobileRowTouchMove(entry: DriveFileEntryDTO, ev: TouchEvent) {
  if (!props.isPhone || swipeStartPath !== entry.path || ev.touches.length !== 1) return
  const touch = ev.touches[0]
  const dx = touch.clientX - swipeStartX
  const dy = touch.clientY - swipeStartY
  if (swipeLocked === 'none') {
    if (Math.abs(dx) > 12 && Math.abs(dx) > Math.abs(dy) * 1.4) {
      if (dx > 0 && !swipeWasOpen) {
        swipeLocked = 'v'
        return
      }
      swipeLocked = 'h'
      swipeDragging.value = true
      cancelLongPress()
      swipedPath.value = entry.path
    } else if (Math.abs(dy) > 10 && Math.abs(dy) > Math.abs(dx)) {
      swipeLocked = 'v'
      return
    } else {
      return
    }
  }
  if (swipeLocked === 'h') {
    ev.preventDefault()
    ev.stopPropagation()
    const raw = swipeBaseOffset + dx
    swipeOffset.value = Math.max(-swipeMaxWidth.value - 12, Math.min(0, raw))
  }
}

function handleMobileRowTouchEnd(entry: DriveFileEntryDTO) {
  if (!props.isPhone || swipeStartPath !== entry.path) return
  if (swipeLocked === 'h') {
    suppressClick = true
    const shouldOpen = -swipeOffset.value >= 48
    swipeDragging.value = false
    if (shouldOpen) {
      if (!swipeWasOpen) triggerHaptic('light')
      swipedPath.value = entry.path
      swipeOffset.value = -swipeMaxWidth.value
    } else {
      closeSwipe()
    }
  }
  swipeStartPath = ''
  swipeLocked = 'none'
}

function handleQuickDownload(entry: DriveFileEntryDTO) {
  triggerHaptic('light')
  closeSwipe()
  emit('quickDownload', entry)
}

function handleQuickDelete(entry: DriveFileEntryDTO) {
  triggerHaptic('medium')
  closeSwipe()
  emit('quickDelete', entry)
}

function handleViewportTouchStart(ev: TouchEvent) {
  if (!props.isPhone || props.refreshing || isTimelineMode.value || ev.touches.length !== 1) return
  const vp = viewportEl.value
  if (!vp || vp.scrollTop > 0 || swipedPath.value) return
  const touch = ev.touches[0]
  pullActive = true
  pullEngaged = false
  pullStartX = touch.clientX
  pullStartY = touch.clientY
}

function handleViewportTouchMove(ev: TouchEvent) {
  if (!pullActive || ev.touches.length !== 1) return
  const vp = viewportEl.value
  if (!vp || vp.scrollTop > 0 || swipeLocked === 'h') {
    pullActive = false
    pullEngaged = false
    pullDistance.value = 0
    pullReady.value = false
    return
  }
  const touch = ev.touches[0]
  const dx = touch.clientX - pullStartX
  const dy = touch.clientY - pullStartY
  if (!pullEngaged) {
    if (dy > 16 && dy > Math.abs(dx) * 1.4) {
      pullEngaged = true
      cancelLongPress()
    } else if (Math.abs(dx) > 12 || dy < -8) {
      pullActive = false
      return
    } else {
      return
    }
  }
  ev.preventDefault()
  const dist = Math.min(84, Math.max(0, (dy - 16) * 0.52))
  pullDistance.value = dist
  const nextReady = dist >= 56
  if (nextReady && !pullReady.value) {
    triggerHaptic('light')
  }
  pullReady.value = nextReady
}

function handleViewportTouchEnd() {
  if (!pullActive) return
  const shouldRefresh = pullEngaged && pullReady.value && !props.refreshing
  pullActive = false
  pullEngaged = false
  pullDistance.value = 0
  pullReady.value = false
  if (shouldRefresh) {
    emit('pullRefresh')
  }
}

function mobileRowMeta(entry: DriveFileEntryDTO): string {
  const timeText = entry.mod_time > 0 ? formatTimestampSec(entry.mod_time) : ''
  const sizeText = entry.is_dir ? '文件夹' : formatByteSize(entry.size)
  return timeText ? `${timeText} · ${sizeText}` : sizeText
}

function handleCheckboxToggle(entry: DriveFileEntryDTO, idx: number) {
  focusedIndex.value = idx
  emit('toggleItem', entry)
}

function handleItemDblClick(entry: DriveFileEntryDTO) {
  if (entry.is_dir) {
    emit('open', entry)
  } else {
    emit('preview', entry)
  }
}

function handleContextMenu(entry: DriveFileEntryDTO, ev: MouseEvent) {
  ev.preventDefault()
  ev.stopPropagation()
  if (!selectedSet.value.has(entry.path)) {
    emit('select', { entry, multi: false, range: false })
  }
  emit('contextmenu', { entry, x: ev.clientX, y: ev.clientY })
}

function handleViewportContextMenu(ev: MouseEvent) {
  const target = ev.target as HTMLElement | null
  if (
    target?.closest('.rp-vfl__row, .rp-vfl__card, .rp-vfl__check-cell, .rp-vfl__card-check, button, input, label')
  ) {
    return
  }
  ev.preventDefault()
  emit('blankContextmenu', { x: ev.clientX, y: ev.clientY })
}

function handleEmptyContextMenu(ev: MouseEvent) {
  ev.preventDefault()
  emit('blankContextmenu', { x: ev.clientX, y: ev.clientY })
}

function clientToCanvasPoint(clientX: number, clientY: number): { x: number; y: number } | null {
  const canvas = canvasEl.value
  if (!canvas) return null
  const rect = canvas.getBoundingClientRect()
  const maxW = Math.max(rect.width, 1)
  const maxH = Math.max(totalCanvasHeight.value, canvas.clientHeight, 1)
  return {
    x: Math.max(0, Math.min(maxW, clientX - rect.left)),
    y: Math.max(0, Math.min(maxH, clientY - rect.top))
  }
}

function updateMarqueeSelection(curClientX: number, curClientY: number) {
  const pt = clientToCanvasPoint(curClientX, curClientY)
  if (!pt) return

  const x1 = Math.min(marqueeOrigin.x, pt.x)
  const y1 = Math.min(marqueeOrigin.y, pt.y)
  const x2 = Math.max(marqueeOrigin.x, pt.x)
  const y2 = Math.max(marqueeOrigin.y, pt.y)

  marquee.value = {
    active: true,
    left: x1,
    top: y1,
    width: Math.max(1, x2 - x1),
    height: Math.max(1, y2 - y1)
  }

  const canvas = canvasEl.value
  const canvasW = Math.max(canvas?.clientWidth || viewportWidth.value - 16, 1)
  const rootFont = canvas ? parseFloat(getComputedStyle(canvas).fontSize || '16') || 16 : 16
  const hitPaths: string[] = []

  if (props.viewMode === 'list') {
    const rh = listRowHeight.value
    for (let i = 0; i < props.entries.length; i++) {
      const top = i * rh
      const bottom = top + rh
      if (x1 < canvasW && x2 > 0 && y1 < bottom && y2 > top) {
        hitPaths.push(props.entries[i].path)
      }
    }
  } else {
    const cols = gridCols.value
    const gapPx = rootFont * 0.75
    const rowPadY = rootFont * 0.25
    const colW = Math.max(1, (canvasW - gapPx * (cols - 1)) / cols)
    for (let i = 0; i < props.entries.length; i++) {
      const r = Math.floor(i / cols)
      const c = i % cols
      const left = c * (colW + gapPx)
      const right = left + colW
      const top = r * gridRowHeight.value + rowPadY
      const bottom = (r + 1) * gridRowHeight.value - rowPadY
      if (x1 < right && x2 > left && y1 < bottom && y2 > top) {
        hitPaths.push(props.entries[i].path)
      }
    }
  }

  if (marqueeAdditive) {
    const merged = new Set(marqueeBasePaths)
    for (const p of hitPaths) merged.add(p)
    emit('selectSet', Array.from(merged))
  } else {
    emit('selectSet', hitPaths)
  }
}

function stepMarqueeAutoScroll() {
  marqueeAutoScrollRaf = null
  if (!marquee.value.active || !viewportEl.value) return
  const vp = viewportEl.value
  const rect = vp.getBoundingClientRect()
  const edge = 36
  let delta = 0
  if (marqueeLatestClient.y < rect.top + edge) {
    delta = -Math.ceil(((rect.top + edge - marqueeLatestClient.y) / edge) * 14)
  } else if (marqueeLatestClient.y > rect.bottom - edge) {
    delta = Math.ceil(((marqueeLatestClient.y - (rect.bottom - edge)) / edge) * 14)
  }
  if (delta !== 0) {
    const nextTop = Math.max(0, Math.min(vp.scrollHeight - vp.clientHeight, vp.scrollTop + delta))
    if (nextTop !== vp.scrollTop) {
      vp.scrollTop = nextTop
      scrollTop.value = nextTop
      updateMarqueeSelection(marqueeLatestClient.x, marqueeLatestClient.y)
    }
  }
  if (marquee.value.active) {
    marqueeAutoScrollRaf = window.requestAnimationFrame(stepMarqueeAutoScroll)
  }
}

function handleMarqueeMouseMove(ev: MouseEvent) {
  marqueeLatestClient = { x: ev.clientX, y: ev.clientY }
  if (!marquee.value.active) {
    if (Math.hypot(ev.clientX - marqueeOrigin.clientX, ev.clientY - marqueeOrigin.clientY) < 4) {
      return
    }
    marquee.value.active = true
    if (marqueeAutoScrollRaf === null) {
      marqueeAutoScrollRaf = window.requestAnimationFrame(stepMarqueeAutoScroll)
    }
  }
  updateMarqueeSelection(ev.clientX, ev.clientY)
}

function stopMarqueeListeners() {
  if (marqueeListening) {
    window.removeEventListener('mousemove', handleMarqueeMouseMove)
    window.removeEventListener('mouseup', handleMarqueeMouseUp)
    marqueeListening = false
  }
  if (marqueeAutoScrollRaf !== null) {
    window.cancelAnimationFrame(marqueeAutoScrollRaf)
    marqueeAutoScrollRaf = null
  }
}

function handleMarqueeMouseUp() {
  const wasActive = marquee.value.active
  stopMarqueeListeners()
  marquee.value = { active: false, left: 0, top: 0, width: 0, height: 0 }
  if (!wasActive && !marqueeAdditive) {
    emit('clearSelection')
  }
}

function handleViewportMouseDown(ev: MouseEvent) {
  if (ev.button !== 0) return
  const target = ev.target as HTMLElement | null
  if (
    target?.closest('.rp-vfl__row, .rp-vfl__card, .rp-vfl__check-cell, .rp-vfl__card-check, button, input, label')
  ) {
    return
  }
  const vp = viewportEl.value
  if (!vp) return
  const vpRect = vp.getBoundingClientRect()
  // 忽略点击在原生滚动条上的事件
  if (ev.clientX > vpRect.left + vp.clientWidth || ev.clientY > vpRect.top + vp.clientHeight) {
    return
  }
  const pt = clientToCanvasPoint(ev.clientX, ev.clientY)
  if (!pt) return
  vp.focus({ preventScroll: true })
  marqueeOrigin = { x: pt.x, y: pt.y, clientX: ev.clientX, clientY: ev.clientY }
  marqueeLatestClient = { x: ev.clientX, y: ev.clientY }
  marqueeAdditive = Boolean(ev.ctrlKey || ev.metaKey)
  marqueeBasePaths = [...props.selectedPaths]
  if (!marqueeListening) {
    window.addEventListener('mousemove', handleMarqueeMouseMove)
    window.addEventListener('mouseup', handleMarqueeMouseUp)
    marqueeListening = true
  }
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
        // 忽略损坏载荷
      }
    }
  }
  return effectiveDrag.value
}

function isInternalDragEvent(ev: DragEvent): boolean {
  const types = Array.from(ev.dataTransfer?.types || [])
  return types.includes(ROCKPAN_DRAG_MIME) || effectiveDrag.value !== null
}

function checkFolderDropValidity(
  targetFolder: DriveFileEntryDTO,
  payload: InternalDragPayload | null
): { allowed: boolean; reason: string } {
  if (!targetFolder.is_dir) return { allowed: false, reason: '' }
  if (!props.canDropIntoFolder) {
    return {
      allowed: false,
      reason: props.dropForbiddenReason || '当前网盘为只读模式，禁止投放至此文件夹'
    }
  }
  if (payload && (!payload.driveId || payload.driveId === props.driveId)) {
    for (const src of payload.paths) {
      if (targetFolder.path === src || targetFolder.path.startsWith(`${src}/`)) {
        return { allowed: false, reason: '不能将文件夹移动或复制到其自身或子目录中' }
      }
    }
  }
  return { allowed: true, reason: '' }
}

function handleEntryDragStart(entry: DriveFileEntryDTO, ev: DragEvent) {
  if (!props.canDrag || props.isCoarsePointer) {
    ev.preventDefault()
    return
  }
  let paths = props.selectedPaths
  let names: string[]
  if (!selectedSet.value.has(entry.path)) {
    emit('select', { entry, multi: false, range: false })
    paths = [entry.path]
    names = [entry.name]
  } else {
    const pathSet = new Set(paths)
    const matched = props.entries.filter((e) => pathSet.has(e.path))
    paths = matched.length > 0 ? matched.map((e) => e.path) : [entry.path]
    names = matched.length > 0 ? matched.map((e) => e.name) : [entry.name]
  }
  const payload: InternalDragPayload = {
    driveId: props.driveId,
    paths,
    names,
    sourcePane: props.paneId,
    sourceDir: props.currentPath
  }
  activeDrag.value = payload
  if (ev.dataTransfer) {
    ev.dataTransfer.effectAllowed = 'copyMove'
    ev.dataTransfer.setData(ROCKPAN_DRAG_MIME, JSON.stringify(payload))
    ev.dataTransfer.setData('text/plain', names.join('\n'))
  }
  emit('dragStartEntries', payload)
}

function handleEntryDragEnd() {
  activeDrag.value = null
  hoverDropPath.value = ''
  hoverDropForbidden.value = false
  emit('dragEndEntries')
}

function resolveFolderDropCopyMode(
  payload: InternalDragPayload | null,
  ev: DragEvent
): boolean {
  if (ev.ctrlKey) return true
  if (ev.shiftKey) return false
  return Boolean(payload?.driveId && props.driveId && payload.driveId !== props.driveId)
}

function handleFolderDragOver(entry: DriveFileEntryDTO, ev: DragEvent) {
  if (!entry.is_dir) return
  if (isInternalDragEvent(ev)) {
    ev.preventDefault()
    ev.stopPropagation()
    const drag = effectiveDrag.value
    const validity = checkFolderDropValidity(entry, drag)
    hoverDropPath.value = entry.path
    hoverDropForbidden.value = !validity.allowed
    if (ev.dataTransfer) {
      ev.dataTransfer.dropEffect = !validity.allowed
        ? 'none'
        : resolveFolderDropCopyMode(drag, ev)
          ? 'copy'
          : 'move'
    }
    return
  }
  if (hasLocalFileDrag(ev)) {
    ev.preventDefault()
    ev.stopPropagation()
    hoverDropPath.value = entry.path
    hoverDropForbidden.value = !props.canDropIntoFolder
    if (ev.dataTransfer) {
      ev.dataTransfer.dropEffect = props.canDropIntoFolder ? 'copy' : 'none'
    }
  }
}

function handleFolderDragLeave(entry: DriveFileEntryDTO, ev: DragEvent) {
  if (!entry.is_dir || hoverDropPath.value !== entry.path) return
  const rel = ev.relatedTarget as Node | null
  const cur = ev.currentTarget as HTMLElement | null
  if (cur && rel && cur.contains(rel)) return
  hoverDropPath.value = ''
  hoverDropForbidden.value = false
}

function handleFolderDrop(entry: DriveFileEntryDTO, ev: DragEvent) {
  if (!entry.is_dir) return
  if (isInternalDragEvent(ev)) {
    ev.preventDefault()
    ev.stopPropagation()
    hoverDropPath.value = ''
    hoverDropForbidden.value = false

    const payload = parseInternalDragPayload(ev.dataTransfer)
    const validity = checkFolderDropValidity(entry, payload)
    if (!validity.allowed) {
      if (validity.reason) emit('dropForbidden', validity.reason)
      return
    }
    if (!payload || payload.paths.length === 0) return
    emit('dropOnFolder', {
      targetFolder: entry,
      sourceDriveId: payload.driveId || props.driveId,
      paths: payload.paths,
      copy: resolveFolderDropCopyMode(payload, ev)
    })
    return
  }
  if (hasLocalFileDrag(ev) && ev.dataTransfer) {
    ev.preventDefault()
    ev.stopPropagation()
    hoverDropPath.value = ''
    hoverDropForbidden.value = false
    if (!props.canDropIntoFolder) {
      emit('dropForbidden', props.dropForbiddenReason || '当前网盘为只读模式，禁止投放至此文件夹')
      return
    }
    emit('dropLocalOnFolder', {
      targetFolder: entry,
      dataTransfer: ev.dataTransfer
    })
  }
}

function openMoreMenu(entry: DriveFileEntryDTO, ev: MouseEvent) {
  const rect = (ev.currentTarget as HTMLElement).getBoundingClientRect()
  if (!props.isPhone && !selectedSet.value.has(entry.path)) {
    emit('select', { entry, multi: false, range: false })
  }
  emit('contextmenu', { entry, x: rect.right, y: rect.bottom })
}

function cancelLongPress() {
  if (longPressTimer !== null) {
    window.clearTimeout(longPressTimer)
    longPressTimer = null
  }
}

function handlePointerDown(entry: DriveFileEntryDTO, ev: PointerEvent) {
  if (ev.pointerType === 'mouse') return
  cancelLongPress()
  pressStart = { x: ev.clientX, y: ev.clientY }
  longPressTimer = window.setTimeout(() => {
    longPressTimer = null
    suppressClick = true
    triggerHaptic('medium')
    if (!props.isPhone && !selectedSet.value.has(entry.path)) {
      emit('select', { entry, multi: false, range: false })
    }
    emit('contextmenu', { entry, x: pressStart.x, y: pressStart.y })
  }, 480)
}

function handlePointerMove(ev: PointerEvent) {
  if (longPressTimer === null) return
  if (Math.hypot(ev.clientX - pressStart.x, ev.clientY - pressStart.y) > 8) {
    cancelLongPress()
  }
}

function handleKeydown(ev: KeyboardEvent) {
  if (isTimelineMode.value || props.entries.length === 0) return
  const step = props.viewMode === 'grid' ? gridCols.value : 1
  if (ev.key === 'ArrowDown') {
    ev.preventDefault()
    focusIndex(focusedIndex.value + step)
  } else if (ev.key === 'ArrowUp') {
    ev.preventDefault()
    focusIndex(focusedIndex.value - step)
  } else if (ev.key === 'ArrowRight' && props.viewMode === 'grid') {
    ev.preventDefault()
    focusIndex(focusedIndex.value + 1)
  } else if (ev.key === 'ArrowLeft' && props.viewMode === 'grid') {
    ev.preventDefault()
    focusIndex(focusedIndex.value - 1)
  } else if (ev.key === 'Enter') {
    const item = props.entries[focusedIndex.value]
    if (item) {
      ev.preventDefault()
      handleItemDblClick(item)
    }
  } else if (ev.key === 'Home') {
    ev.preventDefault()
    focusIndex(0)
  } else if (ev.key === 'End') {
    ev.preventDefault()
    focusIndex(props.entries.length - 1)
  } else if (ev.key === ' ') {
    const item = props.entries[focusedIndex.value]
    if (item && !item.is_dir) {
      ev.preventDefault()
      emit('preview', item)
    }
  }
}

defineExpose({ scrollToTop, toggleTimeline, hasImagesInDir })

let mountedActive = true
const thumbUrlMap = ref<Record<string, string>>({})

function shouldLoadThumbs(): boolean {
  if (!props.driveId || isTimelineMode.value) return false
  return props.viewMode === 'grid' || (Boolean(props.isPhone) && props.viewMode === 'list')
}

function thumbUrlFor(entry: DriveFileEntryDTO): string {
  const drvId = props.driveId || ''
  if (!shouldLoadThumbs() || !isThumbCandidate(entry)) {
    return ''
  }
  const key = thumbCacheKey(drvId, entry)
  return thumbUrlMap.value[key] || getCachedThumbURL(drvId, entry)
}

function scheduleVisibleThumbnails() {
  const drvId = props.driveId || ''
  if (!shouldLoadThumbs()) return
  const reqSize = props.isPhone && props.viewMode === 'list' ? 96 : 256
  for (const row of visibleRows.value) {
    for (const item of row.items) {
      if (!isThumbCandidate(item)) continue
      const key = thumbCacheKey(drvId, item)
      const hit = thumbUrlMap.value[key] || getCachedThumbURL(drvId, item)
      if (hit) {
        if (!thumbUrlMap.value[key]) {
          thumbUrlMap.value = { ...thumbUrlMap.value, [key]: hit }
        }
        continue
      }
      void requestThumbURL(drvId, item, reqSize).then((url) => {
        if (!mountedActive || !url) return
        if (thumbUrlMap.value[key] !== url) {
          thumbUrlMap.value = { ...thumbUrlMap.value, [key]: url }
        }
      })
    }
  }
}

watch(
  [() => props.viewMode, () => props.driveId, () => props.isPhone, isTimelineMode, visibleRows],
  () => scheduleVisibleThumbnails(),
  { immediate: true }
)

onMounted(() => {
  updateViewportMetrics()
  if (typeof ResizeObserver !== 'undefined' && viewportEl.value) {
    resizeObs = new ResizeObserver(() => updateViewportMetrics())
    resizeObs.observe(viewportEl.value)
  }
})

onUnmounted(() => {
  mountedActive = false
  cancelLongPress()
  stopMarqueeListeners()
  if (skeletonTimer !== null) window.clearTimeout(skeletonTimer)
  if (rafId !== null) window.cancelAnimationFrame(rafId)
  resizeObs?.disconnect()
})
</script>

<template>
  <div
    class="rp-vfl"
    :class="{
      'rp-vfl--has-selection': selectedPaths.length > 0,
      'rp-vfl--touch': isCoarsePointer,
      'rp-vfl--compact': compact,
      'rp-vfl--phone': isPhone
    }"
  >
    <div v-if="errorMessage && entries.length === 0" class="rp-vfl__state">
      <p class="rp-vfl__state-title">读取目录失败</p>
      <p class="rp-vfl__state-desc">{{ errorMessage }}</p>
      <button type="button" class="rp-btn rp-btn--secondary" @click="emit('retry')">
        <RefreshCw :size="15" :stroke-width="1.6" />
        <span>重试加载</span>
      </button>
    </div>

    <div v-else-if="showSkeleton && entries.length === 0" class="rp-vfl__skeleton" aria-busy="true">
      <div v-for="n in 8" :key="n" class="rp-vfl__skeleton-row" />
    </div>

    <div
      v-else-if="!loading && entries.length === 0 && viewMode !== 'timeline'"
      class="rp-vfl__state"
      @contextmenu="handleEmptyContextMenu"
    >
      <FolderOpen :size="36" :stroke-width="1.4" class="rp-vfl__empty-icon" />
      <p class="rp-vfl__state-title">
        {{ hasFilterQuery ? '没有匹配当前筛选条件的文件' : '此目录暂无文件' }}
      </p>
      <p class="rp-vfl__state-desc">
        {{ hasFilterQuery ? '请调整筛选关键词或清除搜索条件。' : emptyHint }}
      </p>
      <button
        v-if="hasFilterQuery"
        type="button"
        class="rp-btn rp-btn--ghost"
        @click="emit('clearFilter')"
      >
        清除筛选
      </button>
    </div>

    <template v-else>
      <div
        v-if="(entries.length > 0 || isTimelineMode) && (!isPhone || isTimelineMode)"
        class="rp-vfl__header"
        :class="viewMode === 'list' && !isTimelineMode ? 'rp-vfl__header--list' : 'rp-vfl__header--grid'"
      >
        <label class="rp-vfl__check-cell rp-vfl__check-cell--header" @click.stop>
          <input
            type="checkbox"
            class="rp-vfl__checkbox"
            :checked="allSelected"
            :indeterminate="someSelected && !allSelected"
            :aria-label="allSelected ? '取消全选当前目录' : '全选当前目录'"
            @change="emit('toggleSelectAll')"
          />
        </label>
        <template v-if="isTimelineMode">
          <span class="rp-vfl__header-name">
            相册时间轴
            <span v-if="selectedPaths.length > 0" class="rp-vfl__header-count rp-tabular">
              （已选 {{ selectedPaths.length }}）
            </span>
          </span>
        </template>
        <template v-else-if="viewMode === 'list'">
          <span class="rp-vfl__header-name">
            名称
            <span v-if="selectedPaths.length > 0" class="rp-vfl__header-count rp-tabular">
              （已选 {{ selectedPaths.length }} / {{ entries.length }}）
            </span>
          </span>
          <span class="rp-vfl__size rp-vfl__header-col">大小</span>
          <span class="rp-vfl__mtime rp-vfl__header-col">修改时间</span>
          <span
            v-if="!(hasImagesInDir || timelineActive)"
            class="rp-vfl__header-action-spacer"
            aria-hidden="true"
          />
        </template>
        <template v-else>
          <span class="rp-vfl__header-name">
            {{ allSelected ? '取消全选' : '全选' }}
            <span class="rp-vfl__header-count rp-tabular">
              （已选 {{ selectedPaths.length }} / {{ entries.length }} 项）
            </span>
          </span>
        </template>

        <button
          v-if="viewMode !== 'timeline' && (hasImagesInDir || timelineActive)"
          type="button"
          class="rp-vfl__timeline-btn"
          :class="{ 'rp-vfl__timeline-btn--active': timelineActive }"
          :aria-pressed="timelineActive"
          aria-label="切换相册时间轴视图"
          @click.stop="timelineActive = !timelineActive"
        >
          <Calendar :size="13" :stroke-width="1.7" />
          <span>{{ timelineActive ? '返回文件' : '时间轴' }}</span>
        </button>
      </div>

      <AlbumTimelinePanel
        v-if="isTimelineMode"
        :drive-id="driveId || ''"
        :current-path="currentPath || '/'"
        :entries="entries"
        :selected-paths="selectedPaths"
        @preview="emit('preview', $event)"
        @select="handleTimelineSelect"
      />

      <div
        v-else
        ref="viewportEl"
        class="rp-vfl__viewport"
        tabindex="0"
        role="region"
        :aria-label="listAriaLabel"
        @scroll.passive="handleScroll"
        @keydown="handleKeydown"
        @mousedown="handleViewportMouseDown"
        @contextmenu="handleViewportContextMenu"
        @touchstart.passive="handleViewportTouchStart"
        @touchmove="handleViewportTouchMove"
        @touchend="handleViewportTouchEnd"
        @touchcancel="handleViewportTouchEnd"
      >
        <div
          v-if="isPhone && (pullDistance > 0 || refreshing)"
          class="rp-vfl__ptr"
          role="status"
          aria-live="polite"
          :style="{ height: `${refreshing ? 42 : pullDistance}px` }"
        >
          <RefreshCw
            v-if="refreshing"
            :size="16"
            :stroke-width="1.8"
            class="rp-vfl__spin"
            aria-hidden="true"
          />
          <ArrowDown
            v-else
            :size="16"
            :stroke-width="1.8"
            class="rp-vfl__ptr-arrow"
            :class="{ 'rp-vfl__ptr-arrow--ready': pullReady }"
            aria-hidden="true"
          />
          <span>{{ refreshing ? '正在刷新…' : pullReady ? '松开刷新目录' : '下拉刷新' }}</span>
        </div>

        <div
          ref="canvasEl"
          class="rp-vfl__canvas"
          :style="{ minHeight: '100%', height: `${totalCanvasHeight}px` }"
        >
          <div
            v-if="marquee.active"
            class="rp-vfl__marquee"
            aria-hidden="true"
            :style="{
              left: `${marquee.left}px`,
              top: `${marquee.top}px`,
              width: `${marquee.width}px`,
              height: `${marquee.height}px`
            }"
          />
          <div
            class="rp-vfl__window"
            :style="{ transform: `translate3d(0, ${offsetY}px, 0)` }"
          >
            <template v-if="viewMode === 'list' && isPhone">
              <div
                v-for="row in visibleRows"
                :key="row.rowIndex"
                class="rp-vfl__m-row"
                :class="{
                  'rp-vfl__m-row--selected': selectedSet.has(row.items[0].path),
                  'rp-vfl__m-row--last': row.rowIndex === entries.length - 1
                }"
                :style="{ height: `${listRowHeight}px` }"
                :data-selected="selectedSet.has(row.items[0].path)"
                :data-is-dir="row.items[0].is_dir ? 'true' : undefined"
              >
                <div
                  v-if="swipedPath === row.items[0].path"
                  class="rp-vfl__m-actions"
                  :style="{ width: `${swipeMaxWidth}px` }"
                >
                  <button
                    type="button"
                    class="rp-vfl__m-act rp-vfl__m-act--download"
                    @click.stop="handleQuickDownload(row.items[0])"
                  >
                    <Download :size="16" :stroke-width="1.8" aria-hidden="true" />
                    <span>下载</span>
                  </button>
                  <button
                    v-if="canDelete"
                    type="button"
                    class="rp-vfl__m-act rp-vfl__m-act--delete"
                    @click.stop="handleQuickDelete(row.items[0])"
                  >
                    <Trash2 :size="16" :stroke-width="1.8" aria-hidden="true" />
                    <span>删除</span>
                  </button>
                </div>

                <div
                  class="rp-vfl__m-row-fg"
                  :class="{
                    'rp-vfl__m-row-fg--dragging': swipeDragging && swipedPath === row.items[0].path,
                    'rp-vfl__m-row-fg--selected': selectedSet.has(row.items[0].path),
                    'rp-vfl__m-row-fg--cut': cutSet.has(row.items[0].path)
                  }"
                  :style="{
                    transform:
                      swipedPath === row.items[0].path
                        ? `translate3d(${swipeOffset}px, 0, 0)`
                        : 'translate3d(0, 0, 0)'
                  }"
                  @click="handleItemClick(row.items[0], row.rowIndex, $event)"
                  @touchstart.passive="handleMobileRowTouchStart(row.items[0], $event)"
                  @touchmove="handleMobileRowTouchMove(row.items[0], $event)"
                  @touchend="handleMobileRowTouchEnd(row.items[0])"
                  @touchcancel="handleMobileRowTouchEnd(row.items[0])"
                  @pointerdown="handlePointerDown(row.items[0], $event)"
                  @pointermove="handlePointerMove"
                  @pointerup="cancelLongPress"
                  @pointercancel="cancelLongPress"
                >
                  <span
                    v-if="isMobileSelectionActive"
                    class="rp-vfl__m-check"
                    :class="{ 'rp-vfl__m-check--on': selectedSet.has(row.items[0].path) }"
                    aria-hidden="true"
                  >
                    <Check v-if="selectedSet.has(row.items[0].path)" :size="13" :stroke-width="2.6" />
                  </span>

                  <div class="rp-vfl__m-thumb" aria-hidden="true">
                    <img
                      v-if="thumbUrlFor(row.items[0])"
                      :src="thumbUrlFor(row.items[0])"
                      alt=""
                      class="rp-vfl__m-thumb-img"
                      decoding="async"
                    />
                    <Folder
                      v-else-if="row.items[0].is_dir"
                      :size="22"
                      :stroke-width="1.6"
                      class="rp-vfl__glyph rp-vfl__glyph--folder"
                    />
                    <Film
                      v-else-if="row.items[0].category === 'video'"
                      :size="22"
                      :stroke-width="1.6"
                      class="rp-vfl__glyph rp-vfl__glyph--video"
                    />
                    <Music
                      v-else-if="row.items[0].category === 'audio'"
                      :size="22"
                      :stroke-width="1.6"
                      class="rp-vfl__glyph rp-vfl__glyph--audio"
                    />
                    <Image
                      v-else-if="row.items[0].category === 'image'"
                      :size="22"
                      :stroke-width="1.6"
                      class="rp-vfl__glyph rp-vfl__glyph--image"
                    />
                    <FileText
                      v-else-if="row.items[0].category === 'doc'"
                      :size="22"
                      :stroke-width="1.6"
                      class="rp-vfl__glyph rp-vfl__glyph--doc"
                    />
                    <Archive
                      v-else-if="row.items[0].category === 'archive'"
                      :size="22"
                      :stroke-width="1.6"
                      class="rp-vfl__glyph"
                    />
                    <File v-else :size="22" :stroke-width="1.6" class="rp-vfl__glyph" />
                  </div>

                  <div class="rp-vfl__m-body">
                    <div class="rp-vfl__m-name" :title="row.items[0].name">
                      <span class="rp-vfl__name-head">{{ splitMiddleFilename(row.items[0].name).head }}</span>
                      <span
                        v-if="splitMiddleFilename(row.items[0].name).tail"
                        class="rp-vfl__name-tail"
                      >
                        {{ splitMiddleFilename(row.items[0].name).tail }}
                      </span>
                      <span
                        v-if="row.items[0].in_crypt_scope"
                        class="rp-vfl__crypt-badge"
                        title="私密保险箱加密区域"
                      >
                        <Lock :size="12" :stroke-width="1.8" />
                      </span>
                    </div>
                    <div class="rp-vfl__m-meta rp-tabular">
                      {{ mobileRowMeta(row.items[0]) }}
                      <span
                        v-if="syncBadges?.[row.items[0].path]"
                        class="rp-vfl__sync-badge"
                        :class="`rp-vfl__sync-badge--${syncBadges[row.items[0].path].kind}`"
                      >
                        <AlertTriangle
                          v-if="syncBadges[row.items[0].path].kind === 'failed'"
                          :size="11"
                          :stroke-width="1.9"
                        />
                        <RefreshCw
                          v-else
                          :size="11"
                          :stroke-width="1.9"
                          class="rp-vfl__spin"
                        />
                        <span>{{ syncBadges[row.items[0].path].label }}</span>
                      </span>
                    </div>
                  </div>

                  <button
                    v-if="!isMobileSelectionActive"
                    type="button"
                    class="rp-vfl__m-more"
                    aria-label="更多文件操作"
                    @click.stop="openMoreMenu(row.items[0], $event)"
                  >
                    <MoreHorizontal :size="18" :stroke-width="1.7" />
                  </button>
                </div>
              </div>
            </template>

            <template v-else-if="viewMode === 'list'">
              <div
                v-for="row in visibleRows"
                :key="row.rowIndex"
                class="rp-vfl__row"
                :class="{
                  'rp-vfl__row--selected': selectedSet.has(row.items[0].path),
                  'rp-vfl__row--cut': cutSet.has(row.items[0].path),
                  'rp-vfl__row--drop-target':
                    row.items[0].is_dir && hoverDropPath === row.items[0].path && !hoverDropForbidden,
                  'rp-vfl__row--drop-forbidden':
                    row.items[0].is_dir && hoverDropPath === row.items[0].path && hoverDropForbidden,
                  'rp-vfl__row--touch': isCoarsePointer
                }"
                :style="{ height: `${listRowHeight}px` }"
                :data-selected="selectedSet.has(row.items[0].path)"
                :data-is-dir="row.items[0].is_dir ? 'true' : undefined"
                :draggable="canDrag && !isCoarsePointer"
                @click="handleItemClick(row.items[0], row.rowIndex, $event)"
                @dblclick="handleItemDblClick(row.items[0])"
                @contextmenu="handleContextMenu(row.items[0], $event)"
                @dragstart="handleEntryDragStart(row.items[0], $event)"
                @dragend="handleEntryDragEnd"
                @dragover="handleFolderDragOver(row.items[0], $event)"
                @dragleave="handleFolderDragLeave(row.items[0], $event)"
                @drop="handleFolderDrop(row.items[0], $event)"
                @pointerdown="handlePointerDown(row.items[0], $event)"
                @pointermove="handlePointerMove"
                @pointerup="cancelLongPress"
                @pointercancel="cancelLongPress"
              >
                <label
                  class="rp-vfl__check-cell"
                  @click.stop
                  @dblclick.stop
                  @mousedown.stop
                  @pointerdown.stop
                >
                  <input
                    type="checkbox"
                    class="rp-vfl__checkbox"
                    :checked="selectedSet.has(row.items[0].path)"
                    :aria-label="`选择 ${row.items[0].name}`"
                    @change="handleCheckboxToggle(row.items[0], row.rowIndex)"
                  />
                </label>

                <div class="rp-vfl__icon-cell">
                  <Folder
                    v-if="row.items[0].is_dir"
                    :size="18"
                    :stroke-width="1.6"
                    class="rp-vfl__glyph rp-vfl__glyph--folder"
                  />
                  <Film
                    v-else-if="row.items[0].category === 'video'"
                    :size="18"
                    :stroke-width="1.6"
                    class="rp-vfl__glyph rp-vfl__glyph--video"
                  />
                  <Music
                    v-else-if="row.items[0].category === 'audio'"
                    :size="18"
                    :stroke-width="1.6"
                    class="rp-vfl__glyph rp-vfl__glyph--audio"
                  />
                  <Image
                    v-else-if="row.items[0].category === 'image'"
                    :size="18"
                    :stroke-width="1.6"
                    class="rp-vfl__glyph rp-vfl__glyph--image"
                  />
                  <FileText
                    v-else-if="row.items[0].category === 'doc'"
                    :size="18"
                    :stroke-width="1.6"
                    class="rp-vfl__glyph rp-vfl__glyph--doc"
                  />
                  <Archive
                    v-else-if="row.items[0].category === 'archive'"
                    :size="18"
                    :stroke-width="1.6"
                    class="rp-vfl__glyph"
                  />
                  <File v-else :size="18" :stroke-width="1.6" class="rp-vfl__glyph" />
                </div>

                <div class="rp-vfl__name-cell" :title="row.items[0].name">
                  <span class="rp-vfl__name-head">{{ splitMiddleFilename(row.items[0].name).head }}</span>
                  <span
                    v-if="splitMiddleFilename(row.items[0].name).tail"
                    class="rp-vfl__name-tail"
                  >
                    {{ splitMiddleFilename(row.items[0].name).tail }}
                  </span>
                  <span
                    v-if="row.items[0].in_crypt_scope"
                    class="rp-vfl__crypt-badge"
                    title="私密保险箱加密区域"
                  >
                    <Lock :size="13" :stroke-width="1.7" />
                  </span>
                  <span
                    v-if="syncBadges?.[row.items[0].path]"
                    class="rp-vfl__sync-badge"
                    :class="`rp-vfl__sync-badge--${syncBadges[row.items[0].path].kind}`"
                    :title="syncBadges[row.items[0].path].label"
                  >
                    <AlertTriangle
                      v-if="syncBadges[row.items[0].path].kind === 'failed'"
                      :size="11"
                      :stroke-width="1.9"
                    />
                    <RefreshCw
                      v-else
                      :size="11"
                      :stroke-width="1.9"
                      class="rp-vfl__spin"
                    />
                    <span>{{ syncBadges[row.items[0].path].label }}</span>
                  </span>
                </div>

                <span class="rp-vfl__size rp-tabular">
                  {{ row.items[0].is_dir ? '--' : formatByteSize(row.items[0].size) }}
                </span>

                <span class="rp-vfl__mtime rp-tabular">
                  {{ formatTimestampSec(row.items[0].mod_time) }}
                </span>

                <button
                  type="button"
                  class="rp-vfl__more-btn"
                  aria-label="更多文件操作"
                  @click.stop="openMoreMenu(row.items[0], $event)"
                >
                  <MoreVertical :size="16" :stroke-width="1.6" />
                </button>
              </div>
            </template>

            <template v-else>
              <div
                v-for="row in visibleRows"
                :key="row.rowIndex"
                class="rp-vfl__grid-row"
                :style="{
                  height: `${gridRowHeight}px`,
                  gridTemplateColumns: `repeat(${gridCols}, minmax(0, 1fr))`
                }"
              >
                <div
                  v-for="(item, colIdx) in row.items"
                  :key="item.path"
                  class="rp-vfl__card"
                  :class="{
                    'rp-vfl__card--phone': isPhone,
                    'rp-vfl__card--selected': selectedSet.has(item.path),
                    'rp-vfl__card--cut': cutSet.has(item.path),
                    'rp-vfl__card--drop-target':
                      item.is_dir && hoverDropPath === item.path && !hoverDropForbidden,
                    'rp-vfl__card--drop-forbidden':
                      item.is_dir && hoverDropPath === item.path && hoverDropForbidden
                  }"
                  :data-selected="selectedSet.has(item.path)"
                  :data-is-dir="item.is_dir ? 'true' : undefined"
                  :draggable="canDrag && !isCoarsePointer"
                  @click="handleItemClick(item, row.rowIndex * gridCols + colIdx, $event)"
                  @dblclick="handleItemDblClick(item)"
                  @contextmenu="handleContextMenu(item, $event)"
                  @dragstart="handleEntryDragStart(item, $event)"
                  @dragend="handleEntryDragEnd"
                  @dragover="handleFolderDragOver(item, $event)"
                  @dragleave="handleFolderDragLeave(item, $event)"
                  @drop="handleFolderDrop(item, $event)"
                  @pointerdown="handlePointerDown(item, $event)"
                  @pointermove="handlePointerMove"
                  @pointerup="cancelLongPress"
                  @pointercancel="cancelLongPress"
                >
                  <label
                    v-if="!isPhone || isMobileSelectionActive"
                    class="rp-vfl__card-check"
                    :class="{ 'rp-vfl__card-check--checked': selectedSet.has(item.path) }"
                    @click.stop
                    @dblclick.stop
                    @mousedown.stop
                    @pointerdown.stop
                  >
                    <input
                      type="checkbox"
                      class="rp-vfl__checkbox"
                      :checked="selectedSet.has(item.path)"
                      :aria-label="`选择 ${item.name}`"
                      @change="handleCheckboxToggle(item, row.rowIndex * gridCols + colIdx)"
                    />
                  </label>
                  <button
                    v-if="!isMobileSelectionActive"
                    type="button"
                    class="rp-vfl__card-more"
                    aria-label="更多操作"
                    @click.stop="openMoreMenu(item, $event)"
                  >
                    <MoreVertical :size="15" :stroke-width="1.6" />
                  </button>
                  <div class="rp-vfl__card-icon">
                    <div v-if="thumbUrlFor(item)" class="rp-vfl__thumb-frame">
                      <img
                        :src="thumbUrlFor(item)"
                        alt=""
                        class="rp-vfl__thumb-img"
                        decoding="async"
                      />
                    </div>
                    <Folder
                      v-else-if="item.is_dir"
                      :size="34"
                      :stroke-width="1.4"
                      class="rp-vfl__glyph rp-vfl__glyph--folder"
                    />
                    <Film
                      v-else-if="item.category === 'video'"
                      :size="34"
                      :stroke-width="1.4"
                      class="rp-vfl__glyph rp-vfl__glyph--video"
                    />
                    <Music
                      v-else-if="item.category === 'audio'"
                      :size="34"
                      :stroke-width="1.4"
                      class="rp-vfl__glyph rp-vfl__glyph--audio"
                    />
                    <Image
                      v-else-if="item.category === 'image'"
                      :size="34"
                      :stroke-width="1.4"
                      class="rp-vfl__glyph rp-vfl__glyph--image"
                    />
                    <FileText
                      v-else-if="item.category === 'doc'"
                      :size="34"
                      :stroke-width="1.4"
                      class="rp-vfl__glyph rp-vfl__glyph--doc"
                    />
                    <Archive v-else-if="item.category === 'archive'" :size="34" :stroke-width="1.4" />
                    <File v-else :size="34" :stroke-width="1.4" class="rp-vfl__glyph" />
                    <span
                      v-if="item.in_crypt_scope"
                      class="rp-vfl__card-lock"
                      title="私密保险箱加密区域"
                    >
                      <Lock :size="12" :stroke-width="1.8" />
                    </span>
                  </div>
                  <div class="rp-vfl__card-name" :title="item.name">
                    <span class="rp-vfl__name-head">{{ splitMiddleFilename(item.name).head }}</span>
                    <span
                      v-if="splitMiddleFilename(item.name).tail"
                      class="rp-vfl__name-tail"
                    >
                      {{ splitMiddleFilename(item.name).tail }}
                    </span>
                  </div>
                  <span
                    v-if="syncBadges?.[item.path]"
                    class="rp-vfl__sync-badge rp-vfl__sync-badge--card"
                    :class="`rp-vfl__sync-badge--${syncBadges[item.path].kind}`"
                    :title="syncBadges[item.path].label"
                  >
                    <AlertTriangle
                      v-if="syncBadges[item.path].kind === 'failed'"
                      :size="10"
                      :stroke-width="1.9"
                    />
                    <RefreshCw
                      v-else
                      :size="10"
                      :stroke-width="1.9"
                      class="rp-vfl__spin"
                    />
                    <span>{{ syncBadges[item.path].label }}</span>
                  </span>
                  <span v-else class="rp-vfl__card-meta rp-tabular">
                    {{ item.is_dir ? '文件夹' : formatByteSize(item.size) }}
                  </span>
                </div>
              </div>
            </template>
          </div>

          <div
            v-if="isPhone && footerSummary"
            class="rp-vfl__m-footer rp-tabular"
            :style="{ top: `${totalRows * rowHeight}px` }"
          >
            {{ footerSummary }}
          </div>
        </div>
      </div>
    </template>
  </div>
</template>

<style scoped>
.rp-vfl {
  flex: 1;
  min-height: 16rem;
  display: flex;
  flex-direction: column;
  background-color: var(--color-bg-tertiary);
  border: 1px solid var(--color-separator);
  border-radius: var(--radius-md);
  overflow: hidden;
  box-shadow: var(--shadow-xs);
}

.rp-vfl__header {
  display: flex;
  align-items: center;
  gap: var(--space-3);
  min-height: 2.25rem;
  padding: 0 var(--space-4);
  border-bottom: 1px solid var(--color-separator);
  background-color: var(--color-bg-secondary);
  color: var(--color-label-secondary);
  font-size: var(--text-caption);
  font-weight: 700;
  flex-shrink: 0;
  user-select: none;
}

.rp-vfl__header-name {
  flex: 1;
  min-width: 0;
  display: flex;
  align-items: center;
  gap: var(--space-1);
}

.rp-vfl__header-count {
  color: var(--color-accent-text);
  font-weight: 600;
}

.rp-vfl__header-col {
  color: var(--color-label-secondary);
  font-size: var(--text-caption);
}

.rp-vfl__header-action-spacer {
  width: 2.75rem;
  flex-shrink: 0;
}

.rp-vfl__timeline-btn {
  display: inline-flex;
  align-items: center;
  gap: var(--space-1);
  min-height: 1.625rem;
  padding: 0 var(--space-2);
  border-radius: var(--radius-pill);
  border: 1px solid var(--color-separator-strong);
  background-color: var(--color-bg-tertiary);
  color: var(--color-label-primary);
  font-size: var(--text-caption);
  font-weight: 600;
  white-space: nowrap;
  flex-shrink: 0;
  cursor: pointer;
  transition: background-color var(--dur-fast) var(--ease-press),
    border-color var(--dur-fast) var(--ease-press),
    color var(--dur-fast) var(--ease-press);
}

.rp-vfl__timeline-btn:hover {
  background-color: var(--color-bg-hover);
}

.rp-vfl__timeline-btn--active {
  background-color: var(--color-accent);
  border-color: var(--color-accent);
  color: var(--color-accent-contrast);
}

.rp-vfl__timeline-btn--active:hover {
  background-color: var(--color-accent-hover);
}

.rp-vfl__check-cell {
  width: 1.75rem;
  height: 1.75rem;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  flex-shrink: 0;
  cursor: pointer;
}

.rp-vfl__check-cell--header {
  opacity: 0.78;
  transition: opacity var(--dur-fast) var(--ease-press);
}

.rp-vfl__check-cell--header:hover,
.rp-vfl__check-cell--header:focus-within,
.rp-vfl--has-selection .rp-vfl__check-cell--header {
  opacity: 1;
}

.rp-vfl__row .rp-vfl__check-cell {
  opacity: 0;
  transition: opacity var(--dur-fast) var(--ease-press);
}

.rp-vfl--touch .rp-vfl__row .rp-vfl__check-cell,
.rp-vfl--has-selection .rp-vfl__row .rp-vfl__check-cell,
.rp-vfl__row:hover .rp-vfl__check-cell,
.rp-vfl__row:focus-within .rp-vfl__check-cell,
.rp-vfl__row--selected .rp-vfl__check-cell {
  opacity: 1;
}

.rp-vfl__checkbox {
  width: 1rem;
  height: 1rem;
  margin: 0;
  accent-color: var(--color-accent);
  cursor: pointer;
}

.rp-vfl__checkbox:focus-visible {
  outline: 2px solid var(--color-focus);
  outline-offset: 2px;
}

.rp-vfl__viewport {
  flex: 1;
  min-height: 0;
  overflow-y: auto;
  overflow-x: hidden;
  padding: var(--space-1) var(--space-2);
  outline: none;
}

.rp-vfl__viewport:focus-visible {
  outline: 2px solid var(--color-focus);
  outline-offset: -2px;
}

.rp-vfl__canvas {
  position: relative;
  width: 100%;
}

.rp-vfl__marquee {
  position: absolute;
  z-index: 6;
  border: 1px solid var(--color-accent);
  background-color: var(--color-accent-tint);
  border-radius: var(--radius-xs);
  pointer-events: none;
}

.rp-vfl__window {
  position: absolute;
  top: 0;
  left: 0;
  right: 0;
  will-change: transform;
}

.rp-vfl__row {
  display: flex;
  align-items: center;
  gap: var(--space-3);
  padding: 0 var(--space-2);
  border-radius: var(--radius-xs);
  cursor: pointer;
  user-select: none;
  transition: background-color var(--dur-fast) var(--ease-press);
}

.rp-vfl__row:hover {
  background-color: var(--color-bg-hover);
}

.rp-vfl__row--selected {
  background-color: var(--color-bg-active);
}

.rp-vfl__row--selected:hover {
  background-color: var(--color-bg-active);
}

.rp-vfl__row--cut {
  opacity: 0.55;
  border: 1px dashed var(--color-separator-high);
}

.rp-vfl__row--drop-target {
  background-color: var(--color-accent-tint);
  outline: 2px dashed var(--color-accent);
  outline-offset: -2px;
}

.rp-vfl__row--drop-forbidden {
  background-color: var(--color-red-tint);
  outline: 2px dashed var(--color-red);
  outline-offset: -2px;
  cursor: not-allowed;
}

.rp-vfl__icon-cell {
  width: 1.5rem;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  flex-shrink: 0;
}

.rp-vfl__glyph {
  color: var(--color-label-secondary);
}

.rp-vfl__glyph--folder {
  color: var(--color-accent-text);
}

.rp-vfl__glyph--video {
  color: var(--color-orange-text);
}

.rp-vfl__glyph--audio {
  color: var(--color-green-text);
}

.rp-vfl__glyph--image {
  color: var(--color-accent-text);
}

.rp-vfl__glyph--doc {
  color: var(--color-label-primary);
}

.rp-vfl__name-cell {
  flex: 1;
  min-width: 0;
  display: flex;
  align-items: center;
  font-size: var(--text-body);
  font-weight: 500;
  color: var(--color-label-primary);
}

.rp-vfl__name-head {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.rp-vfl__name-tail {
  flex-shrink: 0;
  white-space: nowrap;
}

.rp-vfl__crypt-badge {
  margin-left: var(--space-2);
  color: var(--color-accent-text);
  flex-shrink: 0;
}

.rp-vfl__size {
  width: 5.5rem;
  text-align: right;
  font-size: var(--text-footnote);
  color: var(--color-label-secondary);
  flex-shrink: 0;
}

.rp-vfl__mtime {
  width: 8.5rem;
  text-align: right;
  font-size: var(--text-footnote);
  color: var(--color-label-secondary);
  flex-shrink: 0;
}

.rp-vfl__more-btn {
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
  flex-shrink: 0;
}

.rp-vfl__more-btn:hover {
  background-color: var(--color-bg-hover);
  color: var(--color-label-primary);
}

.rp-vfl__grid-row {
  display: grid;
  gap: var(--space-3);
  padding: var(--space-1) 0;
}

.rp-vfl__card {
  position: relative;
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: var(--space-2);
  padding: var(--space-3) var(--space-2);
  border-radius: var(--radius-sm);
  border: 1px solid var(--color-separator);
  background-color: var(--color-bg-secondary);
  cursor: pointer;
  user-select: none;
  min-width: 0;
  transition: background-color var(--dur-fast) var(--ease-press),
    border-color var(--dur-fast) var(--ease-press),
    box-shadow var(--dur-fast) var(--ease-press);
}

.rp-vfl__card:hover {
  border-color: var(--color-separator-strong);
  background-color: var(--color-bg-hover);
}

.rp-vfl__card--selected {
  background-color: var(--color-bg-active);
  border-color: var(--color-accent);
}

.rp-vfl__card--cut {
  opacity: 0.55;
  border-style: dashed;
  border-color: var(--color-separator-high);
}

.rp-vfl__card--drop-target {
  background-color: var(--color-accent-tint);
  border: 2px dashed var(--color-accent);
}

.rp-vfl__card--drop-forbidden {
  background-color: var(--color-red-tint);
  border: 2px dashed var(--color-red);
  cursor: not-allowed;
}

.rp-vfl__card-more {
  position: absolute;
  top: var(--space-1);
  right: var(--space-1);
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
  opacity: 0;
  transition: opacity var(--dur-fast) var(--ease-press);
}

.rp-vfl--touch .rp-vfl__card-more,
.rp-vfl__card:hover .rp-vfl__card-more,
.rp-vfl__card:focus-within .rp-vfl__card-more {
  opacity: 1;
}

.rp-vfl__card-check {
  position: absolute;
  top: var(--space-1);
  left: var(--space-1);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  min-width: 1.875rem;
  min-height: 1.875rem;
  border-radius: var(--radius-xs);
  opacity: 0;
  cursor: pointer;
  transition: opacity var(--dur-fast) var(--ease-press);
}

.rp-vfl--touch .rp-vfl__card-check,
.rp-vfl--has-selection .rp-vfl__card-check,
.rp-vfl__card:hover .rp-vfl__card-check,
.rp-vfl__card:focus-within .rp-vfl__card-check,
.rp-vfl__card-check--checked {
  opacity: 1;
}

.rp-vfl__card-icon {
  position: relative;
  display: inline-flex;
  align-items: center;
  justify-content: center;
}

.rp-vfl__thumb-frame {
  width: 4.5rem;
  height: 4.25rem;
  border-radius: var(--radius-xs);
  overflow: hidden;
  border: 1px solid var(--color-separator);
  background-color: var(--color-bg-tertiary);
  display: flex;
  align-items: center;
  justify-content: center;
}

.rp-vfl__thumb-img {
  width: 100%;
  height: 100%;
  object-fit: cover;
  display: block;
}

.rp-vfl__card-lock {
  position: absolute;
  bottom: -0.125rem;
  right: -0.25rem;
  color: var(--color-accent-text);
  background-color: var(--color-bg-tertiary);
  border-radius: var(--radius-pill);
}

.rp-vfl__card-name {
  width: 100%;
  display: flex;
  justify-content: center;
  font-size: var(--text-subheadline);
  font-weight: 500;
  color: var(--color-label-primary);
}

.rp-vfl__card-meta {
  font-size: var(--text-caption);
  color: var(--color-label-secondary);
}

.rp-vfl__state {
  flex: 1;
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  text-align: center;
  padding: var(--space-8) var(--space-4);
  gap: var(--space-2);
}

.rp-vfl__empty-icon {
  color: var(--color-label-group);
}

.rp-vfl__state-title {
  margin: 0;
  font-size: var(--text-headline);
  font-weight: 600;
  color: var(--color-label-primary);
}

.rp-vfl__state-desc {
  margin: 0;
  max-width: 26rem;
  font-size: var(--text-footnote);
  color: var(--color-label-secondary);
}

.rp-vfl__skeleton {
  padding: var(--space-3);
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
}

.rp-vfl__skeleton-row {
  height: 2.75rem;
  border-radius: var(--radius-xs);
  background-color: var(--color-bg-secondary);
  animation: rp-vfl-pulse 1.2s ease-in-out infinite;
}

@keyframes rp-vfl-pulse {
  0%,
  100% {
    opacity: 0.55;
  }
  50% {
    opacity: 0.9;
  }
}

.rp-vfl--compact {
  min-height: 10rem;
}

.rp-vfl--compact .rp-vfl__header {
  gap: var(--space-2);
  padding: 0 var(--space-3);
}

.rp-vfl--compact .rp-vfl__row {
  gap: var(--space-2);
}

.rp-vfl--compact .rp-vfl__mtime {
  display: none;
}

.rp-vfl--compact .rp-vfl__size {
  width: 4.5rem;
}

@media (max-width: 767px) {
  .rp-vfl__mtime {
    display: none;
  }
  .rp-vfl__size {
    width: 4.5rem;
  }
}

.rp-vfl--phone {
  border: none;
  border-radius: 0;
  box-shadow: none;
  background-color: var(--color-bg-tertiary);
}

.rp-vfl--phone .rp-vfl__viewport {
  padding: 0;
  -webkit-overflow-scrolling: touch;
}

.rp-vfl__ptr {
  display: flex;
  align-items: center;
  justify-content: center;
  gap: var(--space-2);
  overflow: hidden;
  font-size: var(--text-footnote);
  font-weight: 500;
  color: var(--color-label-secondary);
  background-color: var(--color-bg-secondary);
}

.rp-vfl__ptr-arrow {
  transition: transform var(--dur-fast) var(--ease-press);
}

.rp-vfl__ptr-arrow--ready {
  transform: rotate(180deg);
}

.rp-vfl__spin {
  animation: rp-vfl-spin 0.9s linear infinite;
}

@keyframes rp-vfl-spin {
  from {
    transform: rotate(0deg);
  }
  to {
    transform: rotate(360deg);
  }
}

.rp-vfl__m-row {
  position: relative;
  overflow: hidden;
  background-color: var(--color-bg-tertiary);
}

.rp-vfl__m-row::after {
  content: '';
  position: absolute;
  left: 4.125rem;
  right: 0;
  bottom: 0;
  height: 1px;
  background-color: var(--color-separator);
  pointer-events: none;
}

.rp-vfl__m-row--last::after,
.rp-vfl__m-row--selected::after {
  display: none;
}

.rp-vfl__m-actions {
  position: absolute;
  top: 0;
  right: 0;
  bottom: 0;
  display: flex;
  align-items: stretch;
  z-index: 1;
}

.rp-vfl__m-act {
  flex: 1;
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 0.1875rem;
  border: none;
  color: var(--color-accent-contrast);
  font-family: inherit;
  font-size: var(--text-caption);
  font-weight: 600;
  cursor: pointer;
}

.rp-vfl__m-act--download {
  background-color: var(--color-accent);
}

.rp-vfl__m-act--delete {
  background-color: var(--color-red);
}

.rp-vfl__m-row-fg {
  position: relative;
  z-index: 2;
  height: 100%;
  display: flex;
  align-items: center;
  gap: var(--space-3);
  padding: 0 var(--space-1) 0 var(--space-4);
  background-color: var(--color-bg-tertiary);
  transition: transform var(--dur-normal) var(--ease-sheet),
    background-color var(--dur-fast) var(--ease-press);
  user-select: none;
  -webkit-user-select: none;
  touch-action: pan-y;
}

.rp-vfl__m-row-fg--dragging {
  transition: none;
}

.rp-vfl__m-row-fg--selected {
  background-color: var(--color-bg-active);
}

.rp-vfl__m-row-fg--cut {
  opacity: 0.55;
}

.rp-vfl__m-check {
  width: 1.375rem;
  height: 1.375rem;
  border-radius: var(--radius-pill);
  border: 1.5px solid var(--color-separator-strong);
  background-color: transparent;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  flex-shrink: 0;
  color: var(--color-accent-contrast);
}

.rp-vfl__m-check--on {
  border-color: var(--color-accent);
  background-color: var(--color-accent);
}

.rp-vfl__m-thumb {
  width: 2.375rem;
  height: 2.375rem;
  border-radius: var(--radius-xs);
  background-color: var(--color-bg-subtle);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  overflow: hidden;
  flex-shrink: 0;
}

.rp-vfl__m-thumb-img {
  width: 100%;
  height: 100%;
  object-fit: cover;
  display: block;
}

.rp-vfl__m-body {
  flex: 1;
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: 0.125rem;
}

.rp-vfl__m-name {
  display: flex;
  align-items: center;
  font-size: var(--text-callout);
  font-weight: 500;
  color: var(--color-label-primary);
  line-height: 1.25;
}

.rp-vfl__m-meta {
  font-size: var(--text-caption);
  color: var(--color-label-secondary);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.rp-vfl__m-more {
  width: 2.75rem;
  height: 2.75rem;
  border: none;
  border-radius: var(--radius-pill);
  background: transparent;
  color: var(--color-label-secondary);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  flex-shrink: 0;
  cursor: pointer;
}

.rp-vfl__m-more:active {
  background-color: var(--color-bg-hover);
}

.rp-vfl__m-footer {
  position: absolute;
  left: 0;
  right: 0;
  padding: var(--space-4) var(--space-4) var(--space-6);
  text-align: center;
  font-size: var(--text-footnote);
  color: var(--color-label-secondary);
}

.rp-vfl__card--phone {
  gap: var(--space-1);
  padding: var(--space-2) var(--space-1);
  border: none;
  background-color: transparent;
}

.rp-vfl__card--phone.rp-vfl__card--selected {
  background-color: var(--color-bg-active);
}

.rp-vfl__card--phone .rp-vfl__card-name {
  font-size: var(--text-caption);
  line-height: 1.25;
}

.rp-vfl__sync-badge {
  display: inline-flex;
  align-items: center;
  gap: 0.25rem;
  margin-left: var(--space-2);
  padding: 0.0625rem var(--space-2);
  border-radius: var(--radius-pill);
  font-size: var(--text-caption);
  font-weight: 600;
  line-height: 1.3;
  white-space: nowrap;
  flex-shrink: 0;
}

.rp-vfl__sync-badge--scanning,
.rp-vfl__sync-badge--syncing {
  background-color: var(--color-accent-tint);
  color: var(--color-accent-text);
}

.rp-vfl__sync-badge--failed {
  background-color: var(--color-red-tint);
  color: var(--color-red-text);
}

.rp-vfl__sync-badge--card {
  margin-left: 0;
  max-width: 100%;
  overflow: hidden;
  text-overflow: ellipsis;
}

@media (prefers-reduced-motion: reduce) {
  .rp-vfl__m-row-fg,
  .rp-vfl__ptr-arrow {
    transition: none;
  }
}
</style>
