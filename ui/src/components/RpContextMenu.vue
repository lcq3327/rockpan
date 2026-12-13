<script setup lang="ts">
import { computed, nextTick, onMounted, onUnmounted, ref, watch } from 'vue'
import {
  Copy,
  Download,
  Edit3,
  Eye,
  FolderInput,
  FolderOpen,
  Link2,
  Play,
  Radio,
  Send,
  Trash2
} from 'lucide-vue-next'
import type { DriveFileEntryDTO } from '../api/client'

export type ContextMenuAction =
  | 'open'
  | 'preview'
  | 'download'
  | 'stream_play'
  | 'external_player'
  | 'push_aria2'
  | 'copy_link'
  | 'rename'
  | 'move'
  | 'copy_to'
  | 'delete'

interface MenuItemSpec {
  action?: ContextMenuAction
  label?: string
  danger?: boolean
  divider?: boolean
}

const props = withDefaults(
  defineProps<{
    open: boolean
    x: number
    y: number
    entry: DriveFileEntryDTO | null
    readOnly?: boolean
    isTempShare?: boolean
  }>(),
  {
    readOnly: false,
    isTempShare: false
  }
)

const emit = defineEmits<{
  close: []
  action: [action: ContextMenuAction, entry: DriveFileEntryDTO]
}>()

const menuEl = ref<HTMLElement | null>(null)
const posLeft = ref(0)
const posTop = ref(0)
const focusedIdx = ref(0)

const isTextPreviewable = (name: string) =>
  /\.(txt|md|markdown|json|yaml|yml|toml|csv|tsv|log|ini|conf|sql|sh|ps1|py|go|ts)$/i.test(name)

const isImagePreviewable = (name: string) =>
  /\.(png|jpe?g|gif|webp|bmp|ico|avif)$/i.test(name)

const menuItems = computed<MenuItemSpec[]>(() => {
  const ent = props.entry
  if (!ent) return []
  const items: MenuItemSpec[] = []
  const canWrite = !props.readOnly && !props.isTempShare

  if (ent.is_dir) {
    items.push({ action: 'open', label: '打开文件夹' })
    items.push({ action: 'download', label: '批量下载当前层' })
    if (canWrite) {
      items.push({ divider: true })
      items.push({ action: 'rename', label: '重命名' })
      items.push({ action: 'move', label: '移动到…' })
      items.push({ divider: true })
      items.push({ action: 'delete', label: '安全删除', danger: true })
    }
    return items
  }

  if (isImagePreviewable(ent.name) || isTextPreviewable(ent.name)) {
    items.push({ action: 'preview', label: '快速预览' })
  }
  items.push({ action: 'download', label: '下载到本地' })
  if (ent.category === 'video' || ent.category === 'audio') {
    items.push({ action: 'stream_play', label: '边下边播' })
    items.push({ action: 'external_player', label: '用外部播放器播放' })
  }
  items.push({ action: 'push_aria2', label: '推送至 Aria2 / Motrix' })
  items.push({ action: 'copy_link', label: '复制网关直链' })
  items.push({ divider: true })
  if (canWrite) {
    items.push({ action: 'rename', label: '重命名' })
    items.push({ action: 'move', label: '移动到…' })
  }
  items.push({ action: 'copy_to', label: '跨盘复制到…' })
  if (canWrite) {
    items.push({ divider: true })
    items.push({ action: 'delete', label: '安全删除', danger: true })
  }
  return items
})

const actionIndices = computed(() =>
  menuItems.value
    .map((item, idx) => (!item.divider ? idx : -1))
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
  () => [props.open, props.x, props.y],
  async ([isOpen]) => {
    if (isOpen) {
      focusedIdx.value = actionIndices.value[0] ?? 0
      await adjustPosition()
    }
  }
)

function triggerAction(action?: ContextMenuAction) {
  if (!action || !props.entry) return
  emit('action', action, props.entry)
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
    if (item?.action) triggerAction(item.action)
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
              'rp-ctx-menu__item--focused': focusedIdx === idx
            }"
            @mouseenter="focusedIdx = idx"
            @click="triggerAction(item.action)"
          >
            <FolderOpen v-if="item.action === 'open'" :size="15" :stroke-width="1.6" />
            <Eye v-else-if="item.action === 'preview'" :size="15" :stroke-width="1.6" />
            <Download v-else-if="item.action === 'download'" :size="15" :stroke-width="1.6" />
            <Radio v-else-if="item.action === 'stream_play'" :size="15" :stroke-width="1.6" />
            <Play v-else-if="item.action === 'external_player'" :size="15" :stroke-width="1.6" />
            <Send v-else-if="item.action === 'push_aria2'" :size="15" :stroke-width="1.6" />
            <Link2 v-else-if="item.action === 'copy_link'" :size="15" :stroke-width="1.6" />
            <Edit3 v-else-if="item.action === 'rename'" :size="15" :stroke-width="1.6" />
            <FolderInput v-else-if="item.action === 'move'" :size="15" :stroke-width="1.6" />
            <Copy v-else-if="item.action === 'copy_to'" :size="15" :stroke-width="1.6" />
            <Trash2 v-else :size="15" :stroke-width="1.6" />
            <span>{{ item.label }}</span>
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
  min-width: 13.5rem;
  max-width: 17rem;
  padding: var(--space-1);
  border-radius: var(--radius-md);
  background-color: var(--color-material-glass);
  backdrop-filter: blur(20px) saturate(180%);
  border: 1px solid var(--color-separator);
  box-shadow: var(--shadow-sheet);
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
  min-height: 2.375rem;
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

.rp-ctx-menu__item--focused,
.rp-ctx-menu__item:hover {
  background-color: var(--color-accent-tint);
  color: var(--color-accent-text);
}

.rp-ctx-menu__item--danger {
  color: var(--color-red-text);
}

.rp-ctx-menu__item--danger.rp-ctx-menu__item--focused,
.rp-ctx-menu__item--danger:hover {
  background-color: var(--color-red-tint);
  color: var(--color-red-text);
}
</style>
