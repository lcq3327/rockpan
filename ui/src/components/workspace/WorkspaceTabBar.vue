<script setup lang="ts">
import { ref } from 'vue'
import { ArrowLeftRight, Columns2, HardDrive, Layers, Plus, X } from 'lucide-vue-next'
import type { DriveEntityDTO } from '../../api/client'
import { ROCKPAN_DRAG_MIME } from '../../composables/useFileOperations'
import { normalizeRelPath } from '../../composables/useWorkspaceNavigation'
import {
  getTabDisplayMeta,
  MAX_WORKSPACE_TABS,
  type PaneSide,
  type TabDisplayMeta,
  type WorkspaceTab
} from '../../composables/useWorkspaceTabs'
import type { InternalDragPayload } from '../RpVirtualFileList.vue'

const props = withDefaults(
  defineProps<{
    tabs: WorkspaceTab[]
    drives: DriveEntityDTO[]
    leftTabId: string
    rightTabId: string
    focusedPane: PaneSide
    splitEnabled: boolean
    canSplit: boolean
    maxTabs?: number
    internalDrag?: InternalDragPayload | null
  }>(),
  {
    maxTabs: MAX_WORKSPACE_TABS,
    internalDrag: null
  }
)

const emit = defineEmits<{
  selectTab: [tabId: string]
  newTab: []
  closeTab: [tabId: string]
  toggleSplit: []
  swapPanes: []
  dropOnTab: [
    payload: {
      tab: WorkspaceTab
      sourceDriveId: string
      paths: string[]
      copy: boolean
    }
  ]
  notify: [tone: 'info' | 'success' | 'warn' | 'error', msg: string]
}>()

const hoverDropTabId = ref('')
const hoverDropForbidden = ref(false)

function meta(tab: WorkspaceTab): TabDisplayMeta {
  return getTabDisplayMeta(tab, props.drives)
}

function paneTagFor(tabId: string): string {
  if (!props.splitEnabled) return ''
  if (tabId === props.leftTabId) return '左'
  if (tabId === props.rightTabId) return '右'
  return ''
}

function isTabVisible(tabId: string): boolean {
  if (tabId === props.leftTabId) return true
  return props.splitEnabled && tabId === props.rightTabId
}

function isTabFocused(tabId: string): boolean {
  if (!props.splitEnabled) return tabId === props.leftTabId
  return props.focusedPane === 'right' ? tabId === props.rightTabId : tabId === props.leftTabId
}

function tabItemClasses(tab: WorkspaceTab) {
  const m = meta(tab)
  return {
    'rp-tabs__item--visible': isTabVisible(tab.id),
    'rp-tabs__item--focused': isTabFocused(tab.id),
    'rp-tabs__item--unavailable': m.driveUnavailable,
    'rp-tabs__item--drop-target': hoverDropTabId.value === tab.id && !hoverDropForbidden.value,
    'rp-tabs__item--drop-forbidden': hoverDropTabId.value === tab.id && hoverDropForbidden.value
  }
}

function isInternalDragEvent(ev: DragEvent): boolean {
  const types = Array.from(ev.dataTransfer?.types || [])
  return types.includes(ROCKPAN_DRAG_MIME) || Boolean(props.internalDrag)
}

function parseDragPayload(dt: DataTransfer | null): InternalDragPayload | null {
  if (dt) {
    const raw = dt.getData(ROCKPAN_DRAG_MIME)
    if (raw) {
      try {
        const parsed = JSON.parse(raw) as InternalDragPayload
        if (parsed && Array.isArray(parsed.paths) && parsed.paths.length > 0) {
          return parsed
        }
      } catch {
        // ignore invalid drag payload
      }
    }
  }
  return props.internalDrag ?? null
}

function validateTabDrop(
  tab: WorkspaceTab,
  payload: InternalDragPayload | null
): { allowed: boolean; reason: string } {
  const loc = tab.location
  if (loc.kind !== 'drive') {
    return { allowed: false, reason: '请拖放到具体网盘标签页或文件夹中' }
  }
  const targetDrv = props.drives.find((d) => d.id === loc.driveId)
  if (!targetDrv) {
    return { allowed: false, reason: '目标网盘不存在或已被移除' }
  }
  if (targetDrv.is_temp_share) {
    return { allowed: false, reason: '临时分享挂载仅支持只读浏览，禁止写入' }
  }
  if (targetDrv.read_only || targetDrv.permissions?.read_only_reason) {
    return {
      allowed: false,
      reason: targetDrv.permissions?.read_only_reason || '目标网盘为只读模式，禁止投放到此标签页'
    }
  }
  if (targetDrv.permissions && !targetDrv.permissions.can_upload && !targetDrv.permissions.can_mkdir) {
    return { allowed: false, reason: '目标网盘不支持写入，无法接受投放' }
  }

  const targetDir = normalizeRelPath(loc.path)
  if (payload && (!payload.driveId || payload.driveId === targetDrv.id)) {
    for (const src of payload.paths) {
      const normSrc = normalizeRelPath(src)
      if (targetDir === normSrc || targetDir.startsWith(`${normSrc}/`)) {
        return { allowed: false, reason: '不能将文件夹移动或复制到其自身或子目录中' }
      }
    }
  }
  return { allowed: true, reason: '' }
}

function resolveDropCopyMode(
  tab: WorkspaceTab,
  payload: InternalDragPayload | null,
  ev: DragEvent
): boolean {
  if (ev.ctrlKey) return true
  if (ev.shiftKey) return false
  const targetDriveId = tab.location.kind === 'drive' ? tab.location.driveId : ''
  return Boolean(payload?.driveId && targetDriveId && payload.driveId !== targetDriveId)
}

function handleTabDragOver(tab: WorkspaceTab, ev: DragEvent) {
  if (!isInternalDragEvent(ev)) return
  ev.preventDefault()
  ev.stopPropagation()
  const validity = validateTabDrop(tab, props.internalDrag)
  hoverDropTabId.value = tab.id
  hoverDropForbidden.value = !validity.allowed
  if (ev.dataTransfer) {
    ev.dataTransfer.dropEffect = !validity.allowed
      ? 'none'
      : resolveDropCopyMode(tab, props.internalDrag, ev)
        ? 'copy'
        : 'move'
  }
}

function handleTabDragLeave(tab: WorkspaceTab, ev: DragEvent) {
  if (hoverDropTabId.value !== tab.id) return
  const rel = ev.relatedTarget as Node | null
  const cur = ev.currentTarget as HTMLElement | null
  if (cur && rel && cur.contains(rel)) return
  hoverDropTabId.value = ''
  hoverDropForbidden.value = false
}

function handleTabDrop(tab: WorkspaceTab, ev: DragEvent) {
  if (!isInternalDragEvent(ev)) return
  ev.preventDefault()
  ev.stopPropagation()
  hoverDropTabId.value = ''
  hoverDropForbidden.value = false

  const payload = parseDragPayload(ev.dataTransfer)
  const validity = validateTabDrop(tab, payload)
  if (!validity.allowed) {
    emit('notify', 'warn', validity.reason)
    return
  }
  if (!payload || payload.paths.length === 0 || tab.location.kind !== 'drive') return
  emit('dropOnTab', {
    tab,
    sourceDriveId: payload.driveId || tab.location.driveId,
    paths: payload.paths,
    copy: resolveDropCopyMode(tab, payload, ev)
  })
}
</script>

<template>
  <div class="rp-tabs" role="toolbar" aria-label="工作区标签页与分屏控制">
    <div class="rp-tabs__strip">
      <div
        v-for="tab in tabs"
        :key="tab.id"
        class="rp-tabs__item"
        :class="tabItemClasses(tab)"
        @dragover="handleTabDragOver(tab, $event)"
        @dragleave="handleTabDragLeave(tab, $event)"
        @drop="handleTabDrop(tab, $event)"
      >
        <button
          type="button"
          class="rp-tabs__btn"
          :aria-current="isTabFocused(tab.id) ? 'page' : undefined"
          :title="meta(tab).tooltip"
          @click="emit('selectTab', tab.id)"
          @auxclick.middle.prevent="emit('closeTab', tab.id)"
        >
          <Layers
            v-if="meta(tab).isRoot"
            :size="13"
            :stroke-width="1.7"
            class="rp-tabs__icon"
          />
          <HardDrive v-else :size="13" :stroke-width="1.7" class="rp-tabs__icon" />
          <span
            v-if="splitEnabled && paneTagFor(tab.id)"
            class="rp-tabs__pane-badge"
            :class="{ 'rp-tabs__pane-badge--focused': isTabFocused(tab.id) }"
          >
            {{ paneTagFor(tab.id) }}
          </span>
          <span class="rp-tabs__label">{{ meta(tab).label }}</span>
        </button>

        <button
          v-if="tabs.length > 1"
          type="button"
          class="rp-tabs__close"
          :aria-label="`关闭标签页 ${meta(tab).label}`"
          title="关闭标签页 (Ctrl+W / 中键)"
          @click.stop="emit('closeTab', tab.id)"
        >
          <X :size="12" :stroke-width="1.8" />
        </button>
      </div>

      <button
        type="button"
        class="rp-tabs__add"
        aria-label="新建工作区标签页 (Ctrl+T)"
        title="新建标签页 (Ctrl+T)"
        :disabled="tabs.length >= maxTabs"
        @click="emit('newTab')"
      >
        <Plus :size="14" :stroke-width="1.8" />
      </button>
    </div>

    <div v-if="canSplit" class="rp-tabs__actions">
      <button
        v-if="splitEnabled"
        type="button"
        class="rp-tabs__action-btn"
        aria-label="交换左右分栏"
        title="交换左右分栏内容"
        @click="emit('swapPanes')"
      >
        <ArrowLeftRight :size="14" :stroke-width="1.7" />
      </button>
      <button
        type="button"
        class="rp-tabs__split-btn"
        :class="{ 'rp-tabs__split-btn--active': splitEnabled }"
        :aria-pressed="splitEnabled"
        :aria-label="splitEnabled ? '退出双栏分屏 (Ctrl+\\)' : '开启双栏分屏 (Ctrl+\\)'"
        :title="splitEnabled ? '退出双栏分屏 (Ctrl+\\)' : '左右双栏分屏整理 (Ctrl+\\)'"
        @click="emit('toggleSplit')"
      >
        <Columns2 :size="14" :stroke-width="1.7" />
        <span>{{ splitEnabled ? '退出双栏' : '双栏分屏' }}</span>
      </button>
    </div>
  </div>
</template>

<style scoped>
.rp-tabs {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-2);
  min-height: 2.375rem;
  padding: 0 var(--space-1) var(--space-1);
  border-bottom: 1px solid var(--color-separator);
  flex-shrink: 0;
}

.rp-tabs__strip {
  flex: 1;
  min-width: 0;
  display: flex;
  align-items: center;
  gap: var(--space-1);
  overflow-x: auto;
  scrollbar-width: thin;
}

.rp-tabs__item {
  display: inline-flex;
  align-items: center;
  max-width: 15.5rem;
  min-width: 5.5rem;
  height: 2rem;
  border-radius: var(--radius-sm);
  border: 1px solid transparent;
  background-color: var(--color-bg-secondary);
  transition: background-color var(--dur-fast) var(--ease-press),
    border-color var(--dur-fast) var(--ease-press),
    box-shadow var(--dur-fast) var(--ease-press);
  flex-shrink: 0;
}

.rp-tabs__item:hover {
  background-color: var(--color-bg-hover);
  border-color: var(--color-separator);
}

.rp-tabs__item--visible {
  background-color: var(--color-bg-tertiary);
  border-color: var(--color-separator-strong);
  box-shadow: var(--shadow-xs);
}

.rp-tabs__item--focused {
  background-color: var(--color-bg-active);
  border-color: var(--color-accent);
}

.rp-tabs__item--unavailable {
  border-color: var(--color-red-tint);
}

.rp-tabs__item--drop-target {
  background-color: var(--color-accent-tint);
  border: 1px dashed var(--color-accent);
}

.rp-tabs__item--drop-forbidden {
  background-color: var(--color-red-tint);
  border: 1px dashed var(--color-red);
}

.rp-tabs__btn {
  flex: 1;
  min-width: 0;
  height: 100%;
  display: inline-flex;
  align-items: center;
  gap: 0.375rem;
  padding: 0 var(--space-2);
  border: none;
  border-radius: var(--radius-sm);
  background: transparent;
  color: var(--color-label-secondary);
  font-size: var(--text-footnote);
  font-weight: 500;
  cursor: pointer;
  text-align: left;
}

.rp-tabs__item--visible .rp-tabs__btn {
  color: var(--color-label-primary);
  font-weight: 600;
}

.rp-tabs__item--focused .rp-tabs__btn {
  color: var(--color-accent-text);
  font-weight: 700;
}

.rp-tabs__item--unavailable .rp-tabs__btn {
  color: var(--color-red-text);
}

.rp-tabs__btn:focus-visible {
  outline: 2px solid var(--color-focus);
  outline-offset: -2px;
}

.rp-tabs__icon {
  flex-shrink: 0;
}

.rp-tabs__pane-badge {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  padding: 0 0.25rem;
  height: 1.0625rem;
  border-radius: var(--radius-xs);
  border: 1px solid var(--color-separator-strong);
  background-color: var(--color-bg-secondary);
  color: var(--color-label-primary);
  font-size: var(--text-caption);
  font-weight: 700;
  line-height: 1;
  flex-shrink: 0;
}

.rp-tabs__pane-badge--focused {
  border-color: var(--color-accent);
  background-color: var(--color-accent);
  color: var(--color-accent-contrast);
}

.rp-tabs__label {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.rp-tabs__close {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 1.375rem;
  height: 1.375rem;
  margin-right: 0.1875rem;
  border: none;
  border-radius: var(--radius-xs);
  background: transparent;
  color: var(--color-label-secondary);
  cursor: pointer;
  flex-shrink: 0;
  transition: background-color var(--dur-fast) var(--ease-press),
    color var(--dur-fast) var(--ease-press);
}

.rp-tabs__close:hover {
  background-color: var(--color-bg-hover);
  color: var(--color-label-primary);
}

.rp-tabs__add {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 2rem;
  height: 2rem;
  border: 1px solid transparent;
  border-radius: var(--radius-sm);
  background: transparent;
  color: var(--color-label-secondary);
  cursor: pointer;
  flex-shrink: 0;
  transition: background-color var(--dur-fast) var(--ease-press),
    border-color var(--dur-fast) var(--ease-press),
    color var(--dur-fast) var(--ease-press);
}

.rp-tabs__add:hover:not(:disabled) {
  background-color: var(--color-bg-tertiary);
  border-color: var(--color-separator);
  color: var(--color-label-primary);
}

.rp-tabs__add:disabled {
  opacity: 0.4;
  cursor: not-allowed;
}

.rp-tabs__actions {
  display: flex;
  align-items: center;
  gap: var(--space-1);
  flex-shrink: 0;
}

.rp-tabs__action-btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 2rem;
  height: 2rem;
  border: 1px solid var(--color-separator);
  border-radius: var(--radius-sm);
  background-color: var(--color-bg-tertiary);
  color: var(--color-label-secondary);
  cursor: pointer;
  transition: background-color var(--dur-fast) var(--ease-press),
    border-color var(--dur-fast) var(--ease-press),
    color var(--dur-fast) var(--ease-press);
}

.rp-tabs__action-btn:hover {
  background-color: var(--color-bg-hover);
  border-color: var(--color-separator-strong);
  color: var(--color-label-primary);
}

.rp-tabs__split-btn {
  display: inline-flex;
  align-items: center;
  gap: 0.375rem;
  height: 2rem;
  padding: 0 var(--space-3);
  border: 1px solid var(--color-separator);
  border-radius: var(--radius-sm);
  background-color: var(--color-bg-tertiary);
  color: var(--color-label-primary);
  font-size: var(--text-footnote);
  font-weight: 600;
  cursor: pointer;
  white-space: nowrap;
  transition: background-color var(--dur-fast) var(--ease-press),
    border-color var(--dur-fast) var(--ease-press),
    color var(--dur-fast) var(--ease-press);
}

.rp-tabs__split-btn:hover {
  background-color: var(--color-bg-hover);
  border-color: var(--color-separator-strong);
}

.rp-tabs__split-btn--active {
  background-color: var(--color-bg-active);
  border-color: var(--color-accent);
  color: var(--color-accent-text);
  font-weight: 700;
}

.rp-tabs__split-btn--active:hover {
  background-color: var(--color-accent-tint);
  border-color: var(--color-accent);
  color: var(--color-accent-text);
}
</style>
