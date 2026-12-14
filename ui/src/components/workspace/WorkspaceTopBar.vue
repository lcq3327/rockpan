<script setup lang="ts">
import { computed, nextTick, ref } from 'vue'
import {
  ArrowLeft,
  ArrowRight,
  ChevronRight,
  CornerLeftUp,
  Edit3,
  Layers,
  Menu,
  RefreshCw,
  Star
} from 'lucide-vue-next'
import type { DriveEntityDTO, SearchHitDTO } from '../../api/client'
import { ROCKPAN_DRAG_MIME } from '../../composables/useFileOperations'
import {
  buildUnifiedBreadcrumbs,
  parseAddressInput,
  type ActiveMountRootInfo,
  type UnifiedBreadcrumbItem,
  type WorkspaceLocation
} from '../../composables/useWorkspaceNavigation'
import GlobalSearchBar from '../GlobalSearchBar.vue'
import type { InternalDragPayload } from '../RpVirtualFileList.vue'

const props = withDefaults(
  defineProps<{
    layoutMode: 'desktop' | 'tablet' | 'phone'
    location: WorkspaceLocation
    drives: DriveEntityDTO[]
    activeDrive: DriveEntityDTO | null
    activeMountRoot: ActiveMountRootInfo
    canGoBack: boolean
    canGoForward: boolean
    canGoUp: boolean
    loading?: boolean
    filterQuery: string
    isCurrentPathInCryptScope?: boolean
    canCopyHere?: boolean
    disabledPasteReason?: string
    internalDrag?: InternalDragPayload | null
    compact?: boolean
    paneTag?: string
    paneFocused?: boolean
    isCurrentFavorited?: boolean
  }>(),
  {
    loading: false,
    isCurrentPathInCryptScope: false,
    canCopyHere: true,
    disabledPasteReason: '当前位置禁止写入',
    internalDrag: null,
    compact: false,
    paneTag: '',
    paneFocused: true,
    isCurrentFavorited: false
  }
)

const emit = defineEmits<{
  openDrawer: []
  goBack: []
  goForward: []
  goUp: []
  refresh: []
  navigate: [loc: WorkspaceLocation]
  toggleFavoriteCurrent: []
  dropOnBreadcrumb: [
    payload: {
      crumb: UnifiedBreadcrumbItem
      sourceDriveId: string
      paths: string[]
      copy: boolean
    }
  ]
  'update:filterQuery': [value: string]
  searchJump: [hit: SearchHitDTO]
  notify: [tone: 'info' | 'success' | 'warn' | 'error', msg: string]
}>()

const addressEditing = ref(false)
const addressInput = ref('')
const addressInputEl = ref<HTMLInputElement | null>(null)
const globalSearchRef = ref<InstanceType<typeof GlobalSearchBar> | null>(null)

const hoverCrumbKey = ref('')
const hoverCrumbForbidden = ref(false)

const displayBreadcrumbs = computed(() =>
  buildUnifiedBreadcrumbs(props.location, props.activeDrive)
)

function formatEditablePath(): string {
  if (props.location.kind === 'root' || !props.activeDrive) {
    return '全部网盘'
  }
  const clean = props.location.path === '/' ? '/' : props.location.path.replace(/\/+$/, '') || '/'
  const root = props.activeMountRoot
  if (root.isWindowsDrive) {
    return clean === '/' ? root.label : `${root.prefix}${clean.replace(/\//g, '\\')}`
  }
  if (root.prefix) {
    return clean === '/' ? root.prefix : `${root.prefix}${clean}`
  }
  return clean
}

function crumbTooltip(crumb: UnifiedBreadcrumbItem): string {
  if (crumb.kind === 'root') return '返回「全部网盘」聚合根视图'
  return `打开「${crumb.label}」（支持将条目拖放到此层级）`
}

function enterAddressEdit() {
  addressInput.value = formatEditablePath()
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
  const res = parseAddressInput(addressInput.value, {
    location: props.location,
    drives: props.drives,
    activeDrive: props.activeDrive,
    activeMountRoot: props.activeMountRoot
  })
  if (!res.ok) {
    if (res.cancelOnly) {
      addressEditing.value = false
      return
    }
    if (res.message) {
      emit('notify', 'warn', res.message)
    }
    return
  }
  addressEditing.value = false
  emit('navigate', res.location)
}

function handleAddressBarBackgroundClick(ev: MouseEvent) {
  if (addressEditing.value) return
  const target = ev.target as HTMLElement | null
  if (target?.closest('button, input')) return
  enterAddressEdit()
}

function handleCrumbClick(crumb: UnifiedBreadcrumbItem) {
  if (crumb.kind === 'root') {
    emit('navigate', { kind: 'root' })
    return
  }
  emit('navigate', { kind: 'drive', driveId: crumb.driveId, path: crumb.path })
}

function isInternalDragEvent(ev: DragEvent): boolean {
  const types = Array.from(ev.dataTransfer?.types || [])
  return types.includes(ROCKPAN_DRAG_MIME) || Boolean(props.internalDrag)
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
  return props.internalDrag ?? null
}

function checkCrumbDropValidity(
  crumb: UnifiedBreadcrumbItem,
  payload: InternalDragPayload | null
): { allowed: boolean; reason: string } {
  if (crumb.kind === 'root') {
    return { allowed: false, reason: '请拖放到具体网盘或文件夹，不能直接投放到「全部网盘」根容器' }
  }
  if (!props.canCopyHere) {
    return { allowed: false, reason: props.disabledPasteReason }
  }
  if (payload && (!payload.driveId || payload.driveId === crumb.driveId)) {
    for (const src of payload.paths) {
      if (crumb.path === src || crumb.path.startsWith(`${src}/`)) {
        return { allowed: false, reason: '不能将文件夹移动或复制到其自身或子目录中' }
      }
    }
  }
  return { allowed: true, reason: '' }
}

function resolveCrumbCopyMode(
  crumb: UnifiedBreadcrumbItem,
  payload: InternalDragPayload | null,
  ev: DragEvent
): boolean {
  if (ev.ctrlKey) return true
  if (ev.shiftKey) return false
  return Boolean(payload?.driveId && payload.driveId !== crumb.driveId)
}

function handleCrumbDragOver(crumb: UnifiedBreadcrumbItem, ev: DragEvent) {
  if (!isInternalDragEvent(ev)) return
  ev.preventDefault()
  ev.stopPropagation()
  const validity = checkCrumbDropValidity(crumb, props.internalDrag)
  hoverCrumbKey.value = crumb.key
  hoverCrumbForbidden.value = !validity.allowed
  if (ev.dataTransfer) {
    ev.dataTransfer.dropEffect = !validity.allowed
      ? 'none'
      : resolveCrumbCopyMode(crumb, props.internalDrag, ev)
        ? 'copy'
        : 'move'
  }
}

function handleCrumbDragLeave(crumb: UnifiedBreadcrumbItem, ev: DragEvent) {
  if (hoverCrumbKey.value !== crumb.key) return
  const rel = ev.relatedTarget as Node | null
  const cur = ev.currentTarget as HTMLElement | null
  if (cur && rel && cur.contains(rel)) return
  hoverCrumbKey.value = ''
  hoverCrumbForbidden.value = false
}

function handleCrumbDrop(crumb: UnifiedBreadcrumbItem, ev: DragEvent) {
  if (!isInternalDragEvent(ev)) return
  ev.preventDefault()
  ev.stopPropagation()
  hoverCrumbKey.value = ''
  hoverCrumbForbidden.value = false

  const payload = parseInternalDragPayload(ev.dataTransfer)
  const validity = checkCrumbDropValidity(crumb, payload)
  if (!validity.allowed) {
    emit('notify', 'warn', validity.reason)
    return
  }
  if (!payload || payload.paths.length === 0) return
  emit('dropOnBreadcrumb', {
    crumb,
    sourceDriveId: payload.driveId || crumb.driveId,
    paths: payload.paths,
    copy: resolveCrumbCopyMode(crumb, payload, ev)
  })
}

function focusSearch() {
  globalSearchRef.value?.focus()
}

function closeSearchPopover(): boolean {
  return Boolean(globalSearchRef.value?.closePopover())
}

defineExpose({
  addressEditing,
  enterAddressEdit,
  cancelAddressEdit,
  focusSearch,
  closeSearchPopover
})
</script>

<template>
  <header class="rp-top" :class="{ 'rp-top--compact': compact }">
    <div class="rp-top__nav">
      <span
        v-if="paneTag"
        class="rp-top__pane-tag"
        :class="{ 'rp-top__pane-tag--focused': paneFocused }"
      >
        {{ paneTag }}
      </span>
      <button
        v-if="layoutMode === 'tablet'"
        type="button"
        class="rp-top__icon-btn"
        aria-label="打开网盘导航侧栏"
        title="打开网盘导航侧栏"
        @click="emit('openDrawer')"
      >
        <Menu :size="16" :stroke-width="1.7" />
      </button>
      <button
        type="button"
        class="rp-top__icon-btn"
        :disabled="!canGoBack"
        aria-label="后退（Alt+←）"
        title="后退 (Alt+←)"
        @click="emit('goBack')"
      >
        <ArrowLeft :size="16" :stroke-width="1.7" />
      </button>
      <button
        type="button"
        class="rp-top__icon-btn"
        :disabled="!canGoForward"
        aria-label="前进（Alt+→）"
        title="前进 (Alt+→)"
        @click="emit('goForward')"
      >
        <ArrowRight :size="16" :stroke-width="1.7" />
      </button>
      <button
        type="button"
        class="rp-top__icon-btn"
        :disabled="!canGoUp"
        aria-label="上级目录（Alt+↑ / Backspace）"
        title="上级目录 / 返回全部网盘 (Alt+↑ / Backspace)"
        @click="emit('goUp')"
      >
        <CornerLeftUp :size="15" :stroke-width="1.7" />
      </button>
      <button
        type="button"
        class="rp-top__icon-btn"
        :disabled="loading"
        aria-label="刷新（F5）"
        title="刷新当前视图 (F5)"
        @click="emit('refresh')"
      >
        <RefreshCw :size="15" :stroke-width="1.7" :class="{ 'rp-top__spin': loading }" />
      </button>
    </div>

    <div
      class="rp-top__address"
      :class="{ 'rp-top__address--editing': addressEditing }"
      @click="handleAddressBarBackgroundClick"
    >
      <input
        v-if="addressEditing"
        ref="addressInputEl"
        v-model="addressInput"
        type="text"
        class="rp-top__address-input"
        aria-label="编辑路径（支持 R:\\路径、/路径 或 全部网盘，回车跳转）"
        placeholder="输入 全部网盘、盘符路径 (R:\...) 或 /目录路径"
        @keydown.enter.prevent="commitAddressEdit"
        @keydown.escape.prevent="cancelAddressEdit"
        @blur="cancelAddressEdit"
      />
      <template v-else>
        <nav
          class="rp-top__breadcrumbs"
          :aria-label="paneTag ? `${paneTag}统一路径导航` : '统一路径导航'"
        >
          <template v-for="(crumb, idx) in displayBreadcrumbs" :key="crumb.key">
            <ChevronRight
              v-if="idx > 0"
              :size="13"
              :stroke-width="1.7"
              class="rp-top__crumb-sep"
            />
            <button
              type="button"
              class="rp-top__crumb"
              :class="{
                'rp-top__crumb--root': crumb.kind === 'root',
                'rp-top__crumb--current': idx === displayBreadcrumbs.length - 1,
                'rp-top__crumb--drop-target': hoverCrumbKey === crumb.key && !hoverCrumbForbidden,
                'rp-top__crumb--drop-forbidden': hoverCrumbKey === crumb.key && hoverCrumbForbidden
              }"
              :title="crumbTooltip(crumb)"
              @click="handleCrumbClick(crumb)"
              @dragover="handleCrumbDragOver(crumb, $event)"
              @dragleave="handleCrumbDragLeave(crumb, $event)"
              @drop="handleCrumbDrop(crumb, $event)"
            >
              <Layers
                v-if="crumb.kind === 'root'"
                :size="13"
                :stroke-width="1.7"
                class="rp-top__crumb-icon"
              />
              <span>{{ crumb.label }}</span>
            </button>
          </template>
        </nav>
        <button
          v-if="location.kind === 'drive' && activeDrive"
          type="button"
          class="rp-top__star-btn"
          :class="{ 'rp-top__star-btn--active': isCurrentFavorited }"
          :aria-pressed="isCurrentFavorited"
          :aria-label="isCurrentFavorited ? '取消收藏当前目录' : '收藏当前目录'"
          :title="isCurrentFavorited ? '已收藏当前目录（点击取消）' : '收藏当前目录到快捷访问'"
          @click.stop="emit('toggleFavoriteCurrent')"
        >
          <Star :size="14" :stroke-width="1.7" :fill="isCurrentFavorited ? 'currentColor' : 'none'" />
        </button>
        <button
          type="button"
          class="rp-top__edit-btn"
          aria-label="编辑路径 (Ctrl+L)"
          title="点击或按 Ctrl+L 输入路径"
          @click.stop="enterAddressEdit"
        >
          <Edit3 :size="13" :stroke-width="1.7" />
        </button>
      </template>
    </div>

    <GlobalSearchBar
      ref="globalSearchRef"
      :active-drive-id="activeDrive?.id || ''"
      :active-drive-name="activeDrive?.name || '全部网盘'"
      :current-path="location.kind === 'drive' ? location.path : '/'"
      :filter-query="filterQuery"
      :crypt-enabled="Boolean(activeDrive?.crypt?.enabled)"
      :in-crypt-scope="isCurrentPathInCryptScope"
      :compact="compact"
      @update:filter-query="emit('update:filterQuery', $event)"
      @jump="emit('searchJump', $event)"
      @notify="(t, m) => emit('notify', t, m)"
    />
  </header>
</template>

<style scoped>
.rp-top {
  display: flex;
  flex-wrap: nowrap;
  align-items: center;
  gap: var(--space-2);
  flex-shrink: 0;
}

.rp-top__nav {
  display: flex;
  align-items: center;
  gap: 0.125rem;
  flex-shrink: 0;
}

.rp-top__icon-btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 2rem;
  height: 2rem;
  border: 1px solid transparent;
  border-radius: var(--radius-xs);
  background: transparent;
  color: var(--color-label-secondary);
  cursor: pointer;
  transition: background-color var(--dur-fast) var(--ease-press),
    border-color var(--dur-fast) var(--ease-press),
    color var(--dur-fast) var(--ease-press);
}

.rp-top__icon-btn:hover:not(:disabled) {
  background-color: var(--color-bg-tertiary);
  border-color: var(--color-separator);
  color: var(--color-label-primary);
}

.rp-top__icon-btn:disabled {
  opacity: 0.35;
  cursor: not-allowed;
}

.rp-top__address {
  flex: 1;
  min-width: 11rem;
  min-height: 2.125rem;
  display: flex;
  align-items: center;
  gap: var(--space-1);
  padding: 0 var(--space-2);
  border-radius: var(--radius-sm);
  border: 1px solid var(--color-separator);
  background-color: var(--color-bg-tertiary);
  box-shadow: var(--shadow-xs);
  cursor: text;
}

.rp-top__address--editing {
  border-color: var(--color-accent);
  box-shadow: 0 0 0 2px var(--color-accent-tint);
  padding: 0;
}

.rp-top__address-input {
  width: 100%;
  min-height: 2rem;
  padding: 0 var(--space-3);
  border: none;
  border-radius: var(--radius-sm);
  background: transparent;
  color: var(--color-label-primary);
  font-family: var(--font-mono);
  font-size: var(--text-footnote);
  outline: none;
}

.rp-top__breadcrumbs {
  flex: 1;
  min-width: 0;
  display: flex;
  align-items: center;
  overflow-x: auto;
  padding: 0.125rem 0;
}

.rp-top__crumb-sep {
  color: var(--color-label-group);
  flex-shrink: 0;
}

.rp-top__crumb {
  display: inline-flex;
  align-items: center;
  gap: 0.25rem;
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

.rp-top__crumb:hover {
  background-color: var(--color-bg-hover);
  color: var(--color-label-primary);
}

.rp-top__crumb--root {
  color: var(--color-accent-text);
  font-weight: 600;
}

.rp-top__crumb--current {
  color: var(--color-label-primary);
  font-weight: 700;
}

.rp-top__crumb--drop-target {
  background-color: var(--color-accent-tint);
  border-color: var(--color-accent);
  color: var(--color-accent-text);
}

.rp-top__crumb--drop-forbidden {
  background-color: var(--color-red-tint);
  border-color: var(--color-red);
  color: var(--color-red-text);
}

.rp-top__crumb-icon {
  flex-shrink: 0;
}

.rp-top__star-btn,
.rp-top__edit-btn {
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
  flex-shrink: 0;
}

.rp-top__star-btn:hover,
.rp-top__edit-btn:hover {
  background-color: var(--color-bg-hover);
  color: var(--color-label-primary);
}

.rp-top__star-btn--active {
  background-color: var(--color-orange-tint);
  color: var(--color-orange-text);
}

.rp-top__star-btn--active:hover {
  background-color: var(--color-orange-tint);
  color: var(--color-orange-text);
}

.rp-top__spin {
  animation: rp-top-rotate 0.9s linear infinite;
}

@keyframes rp-top-rotate {
  from {
    transform: rotate(0deg);
  }
  to {
    transform: rotate(360deg);
  }
}

.rp-top__pane-tag {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  padding: 0 var(--space-2);
  height: 1.5rem;
  margin-right: var(--space-1);
  border-radius: var(--radius-pill);
  border: 1px solid var(--color-separator-strong);
  background-color: var(--color-bg-secondary);
  color: var(--color-label-primary);
  font-size: var(--text-caption);
  font-weight: 700;
  white-space: nowrap;
  flex-shrink: 0;
}

.rp-top__pane-tag--focused {
  border-color: var(--color-accent);
  background-color: var(--color-accent);
  color: var(--color-accent-contrast);
}

.rp-top--compact {
  flex-wrap: wrap;
}

.rp-top--compact .rp-top__address {
  min-width: 8rem;
}

@media (max-width: 767px) {
  .rp-top {
    flex-wrap: wrap;
  }
  .rp-top__address {
    flex: 1 1 100%;
    order: 2;
  }
}
</style>
