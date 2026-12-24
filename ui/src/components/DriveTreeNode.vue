<script setup lang="ts">
import { computed, ref } from 'vue'
import { ChevronDown, ChevronRight, Folder, FolderOpen, RefreshCw } from 'lucide-vue-next'
import type { DriveEntityDTO, DriveFileEntryDTO } from '../api/client'
import { dirNodeKey, type DriveTreeController } from '../composables/useDriveTree'
import { ROCKPAN_DRAG_MIME } from '../composables/useFileOperations'
import {
  captureDroppedItems,
  hasLocalFileDrag,
  useLocalUploadQueue
} from '../composables/useLocalUploadQueue'
import { normalizeRelPath, type WorkspaceLocation } from '../composables/useWorkspaceNavigation'
import type { InternalDragPayload } from './RpVirtualFileList.vue'

export interface TreeDropTargetPayload {
  targetDrive: DriveEntityDTO
  targetRelDir: string
  sourceDriveId: string
  paths: string[]
  copy: boolean
}

defineOptions({ name: 'DriveTreeNode' })

const props = defineProps<{
  drive: DriveEntityDTO
  folder: DriveFileEntryDTO
  depth: number
  tree: DriveTreeController
  location: WorkspaceLocation
  isDrivesNav: boolean
  internalDrag: InternalDragPayload | null
}>()

const emit = defineEmits<{
  selectFolder: [payload: { driveId: string; path: string }]
  dropOnTarget: [payload: TreeDropTargetPayload]
  dropForbidden: [reason: string]
}>()

const localUploads = useLocalUploadQueue()
const dragOver = ref(false)
const dragForbidden = ref(false)

const normPath = computed(() => normalizeRelPath(props.folder.path))
const nodeSyncBadge = computed(() => localUploads.getTreeNodeSyncBadge(props.drive.id, normPath.value))
const nodeKey = computed(() => dirNodeKey(props.drive.id, normPath.value))
const expanded = computed(() => props.tree.isExpanded(nodeKey.value))
const loading = computed(() => props.tree.isLoading(nodeKey.value))
const errorMsg = computed(() => props.tree.getError(props.drive.id, normPath.value))
const subfolders = computed(() => props.tree.getFolders(props.drive.id, normPath.value))
const loaded = computed(() => props.tree.hasLoaded(props.drive.id, normPath.value))

const isActive = computed(
  () =>
    props.isDrivesNav &&
    props.location.kind === 'drive' &&
    props.location.driveId === props.drive.id &&
    normalizeRelPath(props.location.path) === normPath.value
)

const rowPaddingStyle = computed(() => {
  const clamped = Math.min(props.depth, 6)
  return { paddingLeft: `calc(var(--space-2) + ${clamped} * 0.875rem)` }
})

function isInternalDrag(ev: DragEvent): boolean {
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
        // ignore
      }
    }
  }
  return props.internalDrag ?? null
}

function checkDropValidity(payload: InternalDragPayload | null): { allowed: boolean; reason: string } {
  const drv = props.drive
  if (drv.is_temp_share) {
    return { allowed: false, reason: '临时分享挂载仅支持只读浏览，禁止拖入文件夹' }
  }
  if (drv.read_only || drv.permissions?.read_only_reason) {
    return {
      allowed: false,
      reason: drv.permissions?.read_only_reason || '目标网盘为只读模式，禁止拖入文件'
    }
  }
  if (drv.permissions && !drv.permissions.can_upload && !drv.permissions.can_mkdir) {
    return { allowed: false, reason: '目标网盘不支持写入，无法接受拖入文件' }
  }
  if (payload && (!payload.driveId || payload.driveId === drv.id)) {
    for (const src of payload.paths) {
      const cleanSrc = normalizeRelPath(src)
      if (normPath.value === cleanSrc || normPath.value.startsWith(`${cleanSrc}/`)) {
        return { allowed: false, reason: '不能将文件夹移动或复制到其自身或子目录中' }
      }
    }
  }
  return { allowed: true, reason: '' }
}

function handleDragOver(ev: DragEvent) {
  if (isInternalDrag(ev)) {
    ev.preventDefault()
    ev.stopPropagation()
    const validity = checkDropValidity(props.internalDrag)
    dragOver.value = true
    dragForbidden.value = !validity.allowed
    if (ev.dataTransfer) {
      if (!validity.allowed) {
        ev.dataTransfer.dropEffect = 'none'
      } else {
        const srcId = props.internalDrag?.driveId || ''
        const willCopy = Boolean(ev.ctrlKey || (srcId && srcId !== props.drive.id))
        ev.dataTransfer.dropEffect = willCopy ? 'copy' : 'move'
      }
    }
    return
  }
  if (hasLocalFileDrag(ev)) {
    ev.preventDefault()
    ev.stopPropagation()
    const validity = checkDropValidity(null)
    dragOver.value = true
    dragForbidden.value = !validity.allowed
    if (ev.dataTransfer) {
      ev.dataTransfer.dropEffect = validity.allowed ? 'copy' : 'none'
    }
  }
}

function handleDragLeave(ev: DragEvent) {
  const rel = ev.relatedTarget as Node | null
  const cur = ev.currentTarget as HTMLElement | null
  if (cur && rel && cur.contains(rel)) return
  dragOver.value = false
  dragForbidden.value = false
}

function handleDrop(ev: DragEvent) {
  if (isInternalDrag(ev)) {
    ev.preventDefault()
    ev.stopPropagation()
    dragOver.value = false
    dragForbidden.value = false

    const payload = parseDragPayload(ev.dataTransfer)
    const validity = checkDropValidity(payload)
    if (!validity.allowed) {
      emit('dropForbidden', validity.reason)
      return
    }
    if (!payload || payload.paths.length === 0) return
    emit('dropOnTarget', {
      targetDrive: props.drive,
      targetRelDir: normPath.value,
      sourceDriveId: payload.driveId || '',
      paths: payload.paths,
      copy: Boolean(ev.ctrlKey || (payload.driveId && payload.driveId !== props.drive.id))
    })
    return
  }
  if (hasLocalFileDrag(ev) && ev.dataTransfer) {
    ev.preventDefault()
    ev.stopPropagation()
    dragOver.value = false
    dragForbidden.value = false
    const validity = checkDropValidity(null)
    if (!validity.allowed) {
      emit('dropForbidden', validity.reason)
      return
    }
    const captured = captureDroppedItems(ev.dataTransfer)
    if (!captured) {
      emit('dropForbidden', '未能读取拖入的本地文件或文件夹，请重试')
      return
    }
    localUploads.enqueueCapturedUpload({
      drive: props.drive,
      targetDir: normPath.value,
      captured
    })
  }
}
</script>

<template>
  <li class="rp-tree-node">
    <div
      class="rp-tree-node__row"
      :class="{
        'rp-tree-node__row--active': isActive,
        'rp-tree-node__row--drop-target': dragOver && !dragForbidden,
        'rp-tree-node__row--drop-forbidden': dragOver && dragForbidden
      }"
      :style="rowPaddingStyle"
      @dragover="handleDragOver"
      @dragleave="handleDragLeave"
      @drop="handleDrop"
    >
      <button
        type="button"
        class="rp-tree-node__chevron"
        :aria-expanded="expanded"
        :aria-label="expanded ? `收起 ${folder.name}` : `展开 ${folder.name}`"
        @click.stop="tree.toggleFolderNode(drive.id, normPath)"
      >
        <RefreshCw v-if="loading" :size="12" :stroke-width="1.8" class="rp-tree-node__spin" />
        <ChevronDown v-else-if="expanded" :size="13" :stroke-width="1.8" />
        <ChevronRight v-else :size="13" :stroke-width="1.8" />
      </button>

      <button
        type="button"
        class="rp-tree-node__btn"
        :title="folder.name"
        @click="emit('selectFolder', { driveId: drive.id, path: normPath })"
      >
        <FolderOpen v-if="isActive || expanded" :size="14" :stroke-width="1.7" class="rp-tree-node__icon" />
        <Folder v-else :size="14" :stroke-width="1.7" class="rp-tree-node__icon" />
        <span class="rp-tree-node__name">{{ folder.name }}</span>
        <span
          v-if="nodeSyncBadge"
          class="rp-tree-node__sync-tag"
          :class="`rp-tree-node__sync-tag--${nodeSyncBadge.kind}`"
        >
          {{ nodeSyncBadge.kind === 'failed' ? '异常' : '同步中' }}
        </span>
      </button>
    </div>

    <ul v-if="expanded" class="rp-tree-node__children">
      <li v-if="loading && !loaded" class="rp-tree-node__status" :style="rowPaddingStyle">
        <span>正在读取子目录…</span>
      </li>
      <li v-else-if="errorMsg" class="rp-tree-node__status rp-tree-node__status--err" :style="rowPaddingStyle">
        <span class="rp-tree-node__err-text">{{ errorMsg }}</span>
        <button
          type="button"
          class="rp-tree-node__retry"
          @click.stop="tree.loadChildren(drive.id, normPath, true)"
        >
          重试
        </button>
      </li>
      <li v-else-if="loaded && subfolders.length === 0" class="rp-tree-node__status" :style="rowPaddingStyle">
        <span>无子文件夹</span>
      </li>
      <DriveTreeNode
        v-for="sub in subfolders"
        :key="sub.path"
        :drive="drive"
        :folder="sub"
        :depth="depth + 1"
        :tree="tree"
        :location="location"
        :is-drives-nav="isDrivesNav"
        :internal-drag="internalDrag"
        @select-folder="emit('selectFolder', $event)"
        @drop-on-target="emit('dropOnTarget', $event)"
        @drop-forbidden="emit('dropForbidden', $event)"
      />
    </ul>
  </li>
</template>

<style scoped>
.rp-tree-node {
  list-style: none;
  margin: 0;
  padding: 0;
}

.rp-tree-node__row {
  display: flex;
  align-items: center;
  gap: 0.125rem;
  min-height: 1.875rem;
  padding-right: var(--space-1);
  border-radius: var(--radius-xs);
  transition: background-color var(--dur-fast) var(--ease-press);
}

.rp-tree-node__row:hover {
  background-color: var(--color-bg-hover);
}

.rp-tree-node__row--active {
  background-color: var(--color-bg-active);
}

.rp-tree-node__row--drop-target {
  background-color: var(--color-accent-tint);
  outline: 2px dashed var(--color-accent);
  outline-offset: -2px;
}

.rp-tree-node__row--drop-forbidden {
  background-color: var(--color-red-tint);
  outline: 2px dashed var(--color-red);
  outline-offset: -2px;
}

.rp-tree-node__chevron {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 1.375rem;
  height: 1.375rem;
  border: none;
  border-radius: var(--radius-xs);
  background: transparent;
  color: var(--color-label-secondary);
  cursor: pointer;
  flex-shrink: 0;
}

.rp-tree-node__chevron:hover {
  background-color: var(--color-bg-hover);
  color: var(--color-label-primary);
}

.rp-tree-node__btn {
  flex: 1;
  min-width: 0;
  min-height: 1.75rem;
  display: flex;
  align-items: center;
  gap: 0.375rem;
  padding: 0 var(--space-1);
  border: none;
  border-radius: var(--radius-xs);
  background: transparent;
  color: var(--color-label-primary);
  font-size: var(--text-footnote);
  font-weight: 500;
  text-align: left;
  cursor: pointer;
}

.rp-tree-node__row--active .rp-tree-node__btn {
  color: var(--color-accent-text);
  font-weight: 600;
}

.rp-tree-node__icon {
  color: var(--color-label-secondary);
  flex-shrink: 0;
}

.rp-tree-node__row--active .rp-tree-node__icon {
  color: var(--color-accent-text);
}

.rp-tree-node__name {
  flex: 1;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.rp-tree-node__children {
  list-style: none;
  margin: 0.0625rem 0 0;
  padding: 0;
  display: flex;
  flex-direction: column;
  gap: 0.0625rem;
}

.rp-tree-node__status {
  display: flex;
  align-items: center;
  gap: var(--space-2);
  min-height: 1.5rem;
  padding-left: var(--space-8);
  padding-right: var(--space-2);
  font-size: var(--text-caption);
  color: var(--color-label-secondary);
}

.rp-tree-node__status--err {
  color: var(--color-red-text);
}

.rp-tree-node__err-text {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.rp-tree-node__retry {
  border: none;
  background: transparent;
  color: var(--color-accent-text);
  font-size: var(--text-caption);
  font-weight: 600;
  cursor: pointer;
  padding: 0;
  flex-shrink: 0;
}

.rp-tree-node__sync-tag {
  padding: 0 0.3125rem;
  border-radius: var(--radius-pill);
  font-size: var(--text-caption);
  font-weight: 700;
  line-height: 1.3;
  white-space: nowrap;
  flex-shrink: 0;
}

.rp-tree-node__sync-tag--scanning,
.rp-tree-node__sync-tag--syncing {
  background-color: var(--color-accent-tint);
  color: var(--color-accent-text);
}

.rp-tree-node__sync-tag--failed {
  background-color: var(--color-red-tint);
  color: var(--color-red-text);
}

.rp-tree-node__spin {
  animation: rp-tree-spin 0.9s linear infinite;
}

@keyframes rp-tree-spin {
  from {
    transform: rotate(0deg);
  }
  to {
    transform: rotate(360deg);
  }
}
</style>
