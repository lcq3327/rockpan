<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import {
  Archive,
  File,
  FileText,
  Film,
  Folder,
  FolderOpen,
  Image,
  Lock,
  MoreVertical,
  Music,
  RefreshCw
} from 'lucide-vue-next'
import { formatByteSize, formatTimestampSec, type DriveFileEntryDTO } from '../api/client'

const props = withDefaults(
  defineProps<{
    entries: DriveFileEntryDTO[]
    viewMode: 'list' | 'grid'
    selectedPaths: string[]
    loading?: boolean
    errorMessage?: string
    hasFilterQuery?: boolean
    isCoarsePointer?: boolean
    emptyHint?: string
  }>(),
  {
    loading: false,
    errorMessage: '',
    hasFilterQuery: false,
    isCoarsePointer: false,
    emptyHint: '此文件夹为空，可直接拖入本地文件或点击上方「上传」'
  }
)

const emit = defineEmits<{
  select: [payload: { entry: DriveFileEntryDTO; multi: boolean; range: boolean }]
  open: [entry: DriveFileEntryDTO]
  preview: [entry: DriveFileEntryDTO]
  contextmenu: [payload: { entry: DriveFileEntryDTO; x: number; y: number }]
  retry: []
  clearFilter: []
}>()

const viewportEl = ref<HTMLElement | null>(null)
const scrollTop = ref(0)
const viewportHeight = ref(480)
const viewportWidth = ref(800)
const showSkeleton = ref(false)
const focusedIndex = ref(0)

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

const selectedSet = computed(() => new Set(props.selectedPaths))

const listRowHeight = computed(() => (props.isCoarsePointer ? 56 : 48))
const gridRowHeight = 148
const gridMinColWidth = 148
const overscanRows = 4

const gridCols = computed(() => {
  if (props.viewMode !== 'grid') return 1
  const usable = Math.max(280, viewportWidth.value - 16)
  return Math.max(2, Math.floor((usable + 12) / (gridMinColWidth + 12)))
})

const rowHeight = computed(() => (props.viewMode === 'grid' ? gridRowHeight : listRowHeight.value))

const totalRows = computed(() => {
  if (props.entries.length === 0) return 0
  return Math.ceil(props.entries.length / gridCols.value)
})

const totalCanvasHeight = computed(() => totalRows.value * rowHeight.value)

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
  if (rafId !== null) return
  rafId = window.requestAnimationFrame(() => {
    rafId = null
    if (viewportEl.value) {
      scrollTop.value = viewportEl.value.scrollTop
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
  focusedIndex.value = idx
  emit('select', {
    entry,
    multi: ev.ctrlKey || ev.metaKey,
    range: ev.shiftKey
  })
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
  if (!selectedSet.value.has(entry.path)) {
    emit('select', { entry, multi: false, range: false })
  }
  emit('contextmenu', { entry, x: ev.clientX, y: ev.clientY })
}

function openMoreMenu(entry: DriveFileEntryDTO, ev: MouseEvent) {
  const rect = (ev.currentTarget as HTMLElement).getBoundingClientRect()
  if (!selectedSet.value.has(entry.path)) {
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
    window.RockPanAndroid?.hapticTick?.()
    if (!selectedSet.value.has(entry.path)) {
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
  if (props.entries.length === 0) return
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
  } else if (ev.key === ' ') {
    const item = props.entries[focusedIndex.value]
    if (item && !item.is_dir) {
      ev.preventDefault()
      emit('preview', item)
    }
  }
}

defineExpose({ scrollToTop })

onMounted(() => {
  updateViewportMetrics()
  if (typeof ResizeObserver !== 'undefined' && viewportEl.value) {
    resizeObs = new ResizeObserver(() => updateViewportMetrics())
    resizeObs.observe(viewportEl.value)
  }
})

onUnmounted(() => {
  cancelLongPress()
  if (skeletonTimer !== null) window.clearTimeout(skeletonTimer)
  if (rafId !== null) window.cancelAnimationFrame(rafId)
  resizeObs?.disconnect()
})
</script>

<template>
  <div class="rp-vfl">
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

    <div v-else-if="!loading && entries.length === 0" class="rp-vfl__state">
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

    <div
      v-else
      ref="viewportEl"
      class="rp-vfl__viewport"
      tabindex="0"
      role="listbox"
      aria-label="文件列表"
      @scroll.passive="handleScroll"
      @keydown="handleKeydown"
    >
      <div class="rp-vfl__canvas" :style="{ height: `${totalCanvasHeight}px` }">
        <div
          class="rp-vfl__window"
          :style="{ transform: `translate3d(0, ${offsetY}px, 0)` }"
        >
          <template v-if="viewMode === 'list'">
            <div
              v-for="row in visibleRows"
              :key="row.rowIndex"
              class="rp-vfl__row"
              :class="{
                'rp-vfl__row--selected': selectedSet.has(row.items[0].path),
                'rp-vfl__row--touch': isCoarsePointer
              }"
              :style="{ height: `${listRowHeight}px` }"
              role="option"
              :aria-selected="selectedSet.has(row.items[0].path)"
              @click="handleItemClick(row.items[0], row.rowIndex, $event)"
              @dblclick="handleItemDblClick(row.items[0])"
              @contextmenu="handleContextMenu(row.items[0], $event)"
              @pointerdown="handlePointerDown(row.items[0], $event)"
              @pointermove="handlePointerMove"
              @pointerup="cancelLongPress"
              @pointercancel="cancelLongPress"
            >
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
                :class="{ 'rp-vfl__card--selected': selectedSet.has(item.path) }"
                role="option"
                :aria-selected="selectedSet.has(item.path)"
                @click="handleItemClick(item, row.rowIndex * gridCols + colIdx, $event)"
                @dblclick="handleItemDblClick(item)"
                @contextmenu="handleContextMenu(item, $event)"
                @pointerdown="handlePointerDown(item, $event)"
                @pointermove="handlePointerMove"
                @pointerup="cancelLongPress"
                @pointercancel="cancelLongPress"
              >
                <button
                  type="button"
                  class="rp-vfl__card-more"
                  aria-label="更多操作"
                  @click.stop="openMoreMenu(item, $event)"
                >
                  <MoreVertical :size="15" :stroke-width="1.6" />
                </button>
                <div class="rp-vfl__card-icon">
                  <Folder
                    v-if="item.is_dir"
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
                <span class="rp-vfl__card-meta rp-tabular">
                  {{ item.is_dir ? '文件夹' : formatByteSize(item.size) }}
                </span>
              </div>
            </div>
          </template>
        </div>
      </div>
    </div>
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
  box-shadow: var(--shadow-card);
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
  background-color: var(--color-bg-secondary);
}

.rp-vfl__row--selected {
  background-color: var(--color-accent-tint);
}

.rp-vfl__row--selected:hover {
  background-color: var(--color-accent-tint);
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
  background-color: var(--color-bg-secondary);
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
  border: 1px solid transparent;
  background-color: var(--color-bg-secondary);
  cursor: pointer;
  user-select: none;
  min-width: 0;
  transition: background-color var(--dur-fast) var(--ease-press),
    border-color var(--dur-fast) var(--ease-press);
}

.rp-vfl__card:hover {
  border-color: var(--color-separator);
}

.rp-vfl__card--selected {
  background-color: var(--color-accent-tint);
  border-color: var(--color-accent);
}

.rp-vfl__card-more {
  position: absolute;
  top: var(--space-1);
  right: var(--space-1);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  min-width: 2rem;
  min-height: 2rem;
  border: none;
  border-radius: var(--radius-xs);
  background: transparent;
  color: var(--color-label-secondary);
  cursor: pointer;
}

.rp-vfl__card-icon {
  position: relative;
  display: inline-flex;
  align-items: center;
  justify-content: center;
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

@media (max-width: 767px) {
  .rp-vfl__mtime {
    display: none;
  }
  .rp-vfl__size {
    width: 4.5rem;
  }
}
</style>
