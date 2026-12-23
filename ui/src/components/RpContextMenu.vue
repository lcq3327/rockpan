<script setup lang="ts">
import { computed, nextTick, onMounted, onUnmounted, ref, watch } from 'vue'
import {
  CheckCheck,
  ClipboardPaste,
  Copy,
  Download,
  Edit3,
  Eye,
  FilePlus,
  FolderInput,
  FolderOpen,
  FolderPlus,
  Info,
  Link2,
  Play,
  Radio,
  RefreshCw,
  Scissors,
  Send,
  Square,
  Star,
  Trash2,
  Upload
} from 'lucide-vue-next'
import type { DriveFileEntryDTO, DrivePermissionsDTO } from '../api/client'

export type ContextMenuAction =
  | 'open'
  | 'preview'
  | 'download'
  | 'download_to'
  | 'stream_play'
  | 'external_player'
  | 'push_aria2'
  | 'copy_link'
  | 'copy_clipboard'
  | 'cut_clipboard'
  | 'paste_clipboard'
  | 'paste_into_folder'
  | 'new_folder'
  | 'new_file'
  | 'upload'
  | 'refresh'
  | 'rename'
  | 'move'
  | 'copy_to'
  | 'delete'
  | 'select_all'
  | 'clear_selection'
  | 'toggle_favorite'
  | 'properties'

interface MenuItemSpec {
  action?: ContextMenuAction
  label?: string
  shortcut?: string
  danger?: boolean
  divider?: boolean
  disabled?: boolean
  disabledReason?: string
}

const props = withDefaults(
  defineProps<{
    open: boolean
    x: number
    y: number
    mode?: 'entry' | 'multi' | 'blank'
    entry: DriveFileEntryDTO | null
    selectedCount?: number
    readOnly?: boolean
    isTempShare?: boolean
    permissions?: DrivePermissionsDTO | null
    hasClipboard?: boolean
    clipboardMode?: 'copy' | 'cut' | null
    clipboardCount?: number
    isFavorited?: boolean
  }>(),
  {
    mode: 'entry',
    selectedCount: 0,
    readOnly: false,
    isTempShare: false,
    permissions: null,
    hasClipboard: false,
    clipboardMode: null,
    clipboardCount: 0,
    isFavorited: false
  }
)

const emit = defineEmits<{
  close: []
  action: [action: ContextMenuAction, entry: DriveFileEntryDTO | null]
}>()

const menuEl = ref<HTMLElement | null>(null)
const posLeft = ref(0)
const posTop = ref(0)
const focusedIdx = ref(0)

const isTextPreviewable = (name: string) =>
  /\.(txt|md|markdown|json|yaml|yml|toml|csv|tsv|log|ini|conf|sql|sh|ps1|py|go|ts)$/i.test(name)

const isImagePreviewable = (name: string) =>
  /\.(png|jpe?g|gif|webp|bmp|ico|avif)$/i.test(name)

function permState(allowed: boolean | undefined, fallbackReason: string): { disabled: boolean; reason: string } {
  if (props.isTempShare) {
    return { disabled: true, reason: '临时分享挂载仅支持只读浏览，无法修改或写入' }
  }
  if (props.readOnly) {
    return { disabled: true, reason: props.permissions?.read_only_reason || '当前网盘已启用只读模式，可在网盘设置关闭后修改' }
  }
  if (props.permissions?.read_only_reason) {
    return { disabled: true, reason: props.permissions.read_only_reason }
  }
  if (allowed === false) {
    return { disabled: true, reason: fallbackReason }
  }
  return { disabled: false, reason: '' }
}

const menuItems = computed<MenuItemSpec[]>(() => {
  const items: MenuItemSpec[] = []
  const p = props.permissions
  const mkdirPerm = permState(p ? p.can_mkdir : true, '当前网盘不支持新建文件夹')
  const createFilePerm = permState(p ? p.can_create_file : true, '当前网盘不支持新建空白文件')
  const uploadPerm = permState(p ? p.can_upload : true, '当前网盘不支持上传或粘贴写入')
  const renamePerm = permState(p ? p.can_rename : true, '当前网盘不支持重命名')
  const movePerm = permState(p ? p.can_move : true, '当前网盘不支持移动操作')
  // 注：全局云端删除开关关闭时仍允许打开安全删除弹窗以触发一键解锁，但若驱动/挂载本身只读则禁用
  const hardReadOnly = props.isTempShare || props.readOnly || Boolean(p?.read_only_reason)
  const deletePerm = hardReadOnly
    ? permState(false, '当前网盘为只读模式')
    : !p || p.can_delete || !p.delete_gate_enabled
      ? {
          disabled: false,
          reason: p && !p.delete_gate_enabled ? '将在确认弹窗中引导开启安全删除开关' : ''
        }
      : { disabled: true, reason: '当前网盘驱动不支持删除操作' }

  if (props.mode === 'blank') {
    items.push({
      action: 'new_folder',
      label: '新建文件夹',
      shortcut: 'Ctrl+Shift+N',
      disabled: mkdirPerm.disabled,
      disabledReason: mkdirPerm.reason
    })
    items.push({
      action: 'new_file',
      label: '新建空白文件',
      disabled: createFilePerm.disabled,
      disabledReason: createFilePerm.reason
    })
    items.push({ divider: true })
    const pasteTarget = props.hasClipboard
    const pasteDis = !pasteTarget || uploadPerm.disabled
    const pasteReason = !pasteTarget ? '云端剪贴板为空，请先复制或剪切条目' : uploadPerm.reason
    items.push({
      action: 'paste_clipboard',
      label:
        props.hasClipboard && props.clipboardCount > 0
          ? `粘贴（${props.clipboardMode === 'cut' ? '移动' : '复制'} ${props.clipboardCount} 项）`
          : '粘贴到当前目录',
      shortcut: 'Ctrl+V',
      disabled: pasteDis,
      disabledReason: pasteReason
    })
    items.push({
      action: 'upload',
      label: '上传本地文件…',
      disabled: uploadPerm.disabled,
      disabledReason: uploadPerm.reason
    })
    items.push({ action: 'refresh', label: '刷新当前目录', shortcut: 'F5' })
    items.push({ action: 'select_all', label: '全选当前目录', shortcut: 'Ctrl+A' })
    if ((props.selectedCount || 0) > 0) {
      items.push({ action: 'clear_selection', label: '取消全选', shortcut: 'Esc' })
    }
    items.push({ divider: true })
    items.push({
      action: 'toggle_favorite',
      label: props.isFavorited ? '取消收藏当前目录' : '收藏当前目录'
    })
    items.push({ action: 'properties', label: '当前目录属性', shortcut: 'Alt+Enter' })
    return items
  }

  if (props.mode === 'multi') {
    const cnt = Math.max(2, props.selectedCount || 0)
    items.push({ action: 'download', label: `批量下载所选 (${cnt} 项)` })
    items.push({ action: 'download_to', label: '下载到指定目录…' })
    items.push({ action: 'clear_selection', label: '取消全选', shortcut: 'Esc' })
    items.push({ divider: true })
    items.push({ action: 'copy_clipboard', label: `复制 (${cnt} 项)`, shortcut: 'Ctrl+C' })
    items.push({
      action: 'cut_clipboard',
      label: `剪切 (${cnt} 项)`,
      shortcut: 'Ctrl+X',
      disabled: movePerm.disabled,
      disabledReason: movePerm.reason
    })
    items.push({
      action: 'move',
      label: `移动到 (${cnt} 项)…`,
      disabled: movePerm.disabled,
      disabledReason: movePerm.reason
    })
    items.push({ action: 'copy_to', label: `跨盘复制到 (${cnt} 项)…` })
    items.push({ divider: true })
    items.push({
      action: 'delete',
      label: `安全删除 (${cnt} 项)`,
      shortcut: 'Del',
      danger: true,
      disabled: deletePerm.disabled,
      disabledReason: deletePerm.reason
    })
    items.push({
      action: 'toggle_favorite',
      label: props.isFavorited ? '取消快捷收藏' : '添加到快捷收藏'
    })
    items.push({ action: 'properties', label: '属性详情', shortcut: 'Alt+Enter' })
    return items
  }

  const ent = props.entry
  if (!ent) return []

  if (ent.is_dir) {
    items.push({ action: 'open', label: '打开文件夹', shortcut: 'Enter' })
    items.push({ action: 'download', label: '批量下载当前层' })
    items.push({ action: 'download_to', label: '下载到指定目录…' })
    items.push({ divider: true })
    items.push({ action: 'copy_clipboard', label: '复制', shortcut: 'Ctrl+C' })
    items.push({
      action: 'cut_clipboard',
      label: '剪切',
      shortcut: 'Ctrl+X',
      disabled: movePerm.disabled,
      disabledReason: movePerm.reason
    })
    if (props.hasClipboard) {
      items.push({
        action: 'paste_into_folder',
        label: `粘贴到此文件夹 (${props.clipboardCount || 1} 项)`,
        shortcut: 'Ctrl+V',
        disabled: uploadPerm.disabled,
        disabledReason: uploadPerm.reason
      })
    }
    items.push({ divider: true })
    items.push({
      action: 'rename',
      label: '重命名',
      shortcut: 'F2',
      disabled: renamePerm.disabled,
      disabledReason: renamePerm.reason
    })
    items.push({
      action: 'move',
      label: '移动到…',
      disabled: movePerm.disabled,
      disabledReason: movePerm.reason
    })
    items.push({ action: 'copy_to', label: '跨盘复制到…' })
    items.push({ divider: true })
    items.push({
      action: 'delete',
      label: '安全删除',
      shortcut: 'Del',
      danger: true,
      disabled: deletePerm.disabled,
      disabledReason: deletePerm.reason
    })
    items.push({
      action: 'toggle_favorite',
      label: props.isFavorited ? '取消快捷收藏' : '添加到快捷收藏'
    })
    items.push({ action: 'properties', label: '属性详情', shortcut: 'Alt+Enter' })
    return items
  }

  if (isImagePreviewable(ent.name) || isTextPreviewable(ent.name)) {
    items.push({ action: 'preview', label: '快速预览', shortcut: 'Space' })
  }
  items.push({ action: 'download', label: '下载到本地' })
  items.push({ action: 'download_to', label: '下载到指定目录…' })
  if (ent.category === 'video' || ent.category === 'audio') {
    items.push({ action: 'stream_play', label: '边下边播' })
    items.push({ action: 'external_player', label: '用外部播放器播放' })
  }
  items.push({ action: 'push_aria2', label: '推送至 Aria2 / Motrix' })
  items.push({ action: 'copy_link', label: '复制网关直链' })
  items.push({ divider: true })
  items.push({ action: 'copy_clipboard', label: '复制', shortcut: 'Ctrl+C' })
  items.push({
    action: 'cut_clipboard',
    label: '剪切',
    shortcut: 'Ctrl+X',
    disabled: movePerm.disabled,
    disabledReason: movePerm.reason
  })
  items.push({
    action: 'rename',
    label: '重命名',
    shortcut: 'F2',
    disabled: renamePerm.disabled,
    disabledReason: renamePerm.reason
  })
  items.push({
    action: 'move',
    label: '移动到…',
    disabled: movePerm.disabled,
    disabledReason: movePerm.reason
  })
  items.push({ action: 'copy_to', label: '跨盘复制到…' })
  items.push({ divider: true })
  items.push({
    action: 'delete',
    label: '安全删除',
    shortcut: 'Del',
    danger: true,
    disabled: deletePerm.disabled,
    disabledReason: deletePerm.reason
  })
  items.push({
    action: 'toggle_favorite',
    label: props.isFavorited ? '取消快捷收藏' : '添加到快捷收藏'
  })
  items.push({ action: 'properties', label: '属性详情', shortcut: 'Alt+Enter' })
  return items
})

const actionIndices = computed(() =>
  menuItems.value
    .map((item, idx) => (!item.divider && !item.disabled ? idx : -1))
    .filter((idx) => idx >= 0)
)

async function adjustPosition() {
  posLeft.value = props.x
  posTop.value = props.y
  await nextTick()
  const el = menuEl.value
  if (!el) return
  const rect = el.getBoundingClientRect()
  const vw = window.innerWidth
  const vh = window.innerHeight
  const pad = 8
  posLeft.value = Math.max(pad, Math.min(props.x, vw - rect.width - pad))
  posTop.value = Math.max(pad, Math.min(props.y, vh - rect.height - pad))
}

watch(
  () => [props.open, props.x, props.y, props.mode],
  async ([isOpen]) => {
    if (isOpen) {
      focusedIdx.value = actionIndices.value[0] ?? 0
      await adjustPosition()
    }
  }
)

function triggerAction(item: MenuItemSpec) {
  if (!item.action || item.disabled) return
  emit('action', item.action, props.entry)
  emit('close')
}

function handleWindowKeydown(ev: KeyboardEvent) {
  if (!props.open) return
  const valid = actionIndices.value
  if (ev.key === 'Escape') {
    ev.preventDefault()
    emit('close')
    return
  }
  if (valid.length === 0) return
  if (ev.key === 'ArrowDown') {
    ev.preventDefault()
    const curPos = valid.indexOf(focusedIdx.value)
    focusedIdx.value = valid[(curPos + 1) % valid.length]
  } else if (ev.key === 'ArrowUp') {
    ev.preventDefault()
    const curPos = valid.indexOf(focusedIdx.value)
    focusedIdx.value = valid[(curPos - 1 + valid.length) % valid.length]
  } else if (ev.key === 'Enter') {
    ev.preventDefault()
    const item = menuItems.value[focusedIdx.value]
    if (item) triggerAction(item)
  }
}

onMounted(() => window.addEventListener('keydown', handleWindowKeydown))
onUnmounted(() => window.removeEventListener('keydown', handleWindowKeydown))
</script>

<template>
  <Teleport to="body">
    <div v-if="open" class="rp-ctx-backdrop" @click="emit('close')" @contextmenu.prevent="emit('close')">
      <div
        ref="menuEl"
        class="rp-ctx-menu"
        role="menu"
        :style="{ left: `${posLeft}px`, top: `${posTop}px` }"
        @click.stop
      >
        <template v-for="(item, idx) in menuItems" :key="idx">
          <div v-if="item.divider" class="rp-ctx-menu__divider" role="separator" />
          <button
            v-else
            type="button"
            role="menuitem"
            class="rp-ctx-menu__item"
            :class="{
              'rp-ctx-menu__item--danger': item.danger,
              'rp-ctx-menu__item--focused': focusedIdx === idx && !item.disabled,
              'rp-ctx-menu__item--disabled': item.disabled
            }"
            :disabled="item.disabled"
            :title="item.disabled ? item.disabledReason || '无权限操作' : item.disabledReason || item.label"
            @mouseenter="!item.disabled && (focusedIdx = idx)"
            @click="triggerAction(item)"
          >
            <FolderOpen v-if="item.action === 'open'" :size="15" :stroke-width="1.6" />
            <Eye v-else-if="item.action === 'preview'" :size="15" :stroke-width="1.6" />
            <Download v-else-if="item.action === 'download'" :size="15" :stroke-width="1.6" />
            <FolderOpen v-else-if="item.action === 'download_to'" :size="15" :stroke-width="1.6" />
            <Radio v-else-if="item.action === 'stream_play'" :size="15" :stroke-width="1.6" />
            <Play v-else-if="item.action === 'external_player'" :size="15" :stroke-width="1.6" />
            <Send v-else-if="item.action === 'push_aria2'" :size="15" :stroke-width="1.6" />
            <Link2 v-else-if="item.action === 'copy_link'" :size="15" :stroke-width="1.6" />
            <Copy v-else-if="item.action === 'copy_clipboard' || item.action === 'copy_to'" :size="15" :stroke-width="1.6" />
            <Scissors v-else-if="item.action === 'cut_clipboard'" :size="15" :stroke-width="1.6" />
            <ClipboardPaste v-else-if="item.action === 'paste_clipboard' || item.action === 'paste_into_folder'" :size="15" :stroke-width="1.6" />
            <FolderPlus v-else-if="item.action === 'new_folder'" :size="15" :stroke-width="1.6" />
            <FilePlus v-else-if="item.action === 'new_file'" :size="15" :stroke-width="1.6" />
            <Upload v-else-if="item.action === 'upload'" :size="15" :stroke-width="1.6" />
            <RefreshCw v-else-if="item.action === 'refresh'" :size="15" :stroke-width="1.6" />
            <Edit3 v-else-if="item.action === 'rename'" :size="15" :stroke-width="1.6" />
            <FolderInput v-else-if="item.action === 'move'" :size="15" :stroke-width="1.6" />
            <CheckCheck v-else-if="item.action === 'select_all'" :size="15" :stroke-width="1.6" />
            <Square v-else-if="item.action === 'clear_selection'" :size="15" :stroke-width="1.6" />
            <Star
              v-else-if="item.action === 'toggle_favorite'"
              :size="15"
              :stroke-width="1.6"
              :fill="isFavorited ? 'currentColor' : 'none'"
            />
            <Info v-else-if="item.action === 'properties'" :size="15" :stroke-width="1.6" />
            <Trash2 v-else :size="15" :stroke-width="1.6" />
            <span class="rp-ctx-menu__label">{{ item.label }}</span>
            <span v-if="item.shortcut" class="rp-ctx-menu__shortcut">{{ item.shortcut }}</span>
          </button>
        </template>
      </div>
    </div>
  </Teleport>
</template>

<style scoped>
.rp-ctx-backdrop {
  position: fixed;
  inset: 0;
  z-index: 70;
}

.rp-ctx-menu {
  position: fixed;
  min-width: 15.5rem;
  max-width: 20rem;
  padding: var(--space-1);
  border-radius: var(--radius-md);
  background-color: var(--color-bg-elevated);
  border: 1px solid var(--color-separator);
  box-shadow: var(--shadow-elevated);
  display: flex;
  flex-direction: column;
  gap: 0.125rem;
}

.rp-ctx-menu__divider {
  height: 1px;
  margin: var(--space-1) var(--space-2);
  background-color: var(--color-separator);
}

.rp-ctx-menu__item {
  display: flex;
  align-items: center;
  gap: var(--space-2);
  width: 100%;
  min-height: 2.25rem;
  padding: 0 var(--space-3);
  border: none;
  border-radius: var(--radius-xs);
  background: transparent;
  color: var(--color-label-primary);
  font-size: var(--text-subheadline);
  font-weight: 500;
  text-align: left;
  cursor: pointer;
}

.rp-ctx-menu__label {
  flex: 1;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.rp-ctx-menu__shortcut {
  margin-left: var(--space-3);
  font-family: var(--font-mono);
  font-size: var(--text-caption);
  color: var(--color-label-secondary);
  flex-shrink: 0;
}

.rp-ctx-menu__item--focused,
.rp-ctx-menu__item:hover:not(:disabled) {
  background-color: var(--color-bg-active);
  color: var(--color-accent-text);
}

.rp-ctx-menu__item--focused .rp-ctx-menu__shortcut,
.rp-ctx-menu__item:hover:not(:disabled) .rp-ctx-menu__shortcut {
  color: var(--color-accent-text);
}

.rp-ctx-menu__item--danger {
  color: var(--color-red-text);
}

.rp-ctx-menu__item--danger.rp-ctx-menu__item--focused,
.rp-ctx-menu__item--danger:hover:not(:disabled) {
  background-color: var(--color-red-tint);
  color: var(--color-red-text);
}

.rp-ctx-menu__item--disabled,
.rp-ctx-menu__item:disabled {
  color: var(--color-label-tertiary);
  cursor: not-allowed;
}
</style>
