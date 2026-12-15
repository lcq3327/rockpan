<script setup lang="ts">
import { onMounted, onUnmounted, ref } from 'vue'
import {
  ArrowDown,
  ArrowUp,
  CheckCheck,
  ChevronDown,
  ClipboardPaste,
  Copy,
  Download,
  Edit3,
  FilePlus,
  FolderInput,
  FolderPlus,
  History,
  Info,
  LayoutGrid,
  List,
  ListChecks,
  Lock,
  MoreHorizontal,
  Plus,
  Scissors,
  Settings,
  Square,
  Trash2,
  Unlock,
  Upload,
  X
} from 'lucide-vue-next'
import { formatByteSize } from '../../api/client'
import type { CloudClipboardState } from '../../composables/useFileOperations'

withDefaults(
  defineProps<{
    totalCount: number
    selectedCount: number
    selectedBytes: number
    allSelected: boolean
    clipboard: CloudClipboardState | null
    sortBy: 'name' | 'size' | 'mtime'
    sortOrder: 'asc' | 'desc'
    viewMode: 'list' | 'grid'
    canUpload: boolean
    canMkdir: boolean
    canCreateFile: boolean
    canRename: boolean
    canMove: boolean
    canCopyHere: boolean
    canDelete: boolean
    disabledReasonFor: (
      op: 'mkdir' | 'create_file' | 'upload' | 'rename' | 'move' | 'delete' | 'paste'
    ) => string
    cryptMigrateAction?: 'encrypt_in' | 'decrypt_out' | ''
    toolbarLabelPrefix?: string
  }>(),
  {
    cryptMigrateAction: '',
    toolbarLabelPrefix: ''
  }
)

const emit = defineEmits<{
  upload: []
  newFolder: []
  newFile: []
  paste: []
  selectAll: []
  clearSelection: []
  invertSelection: []
  download: []
  copy: []
  cut: []
  move: []
  cryptMigrate: []
  rename: []
  delete: []
  properties: []
  openOpLog: []
  openDriveSettings: []
  'update:sortBy': [val: 'name' | 'size' | 'mtime']
  toggleSortOrder: []
  'update:viewMode': [val: 'list' | 'grid']
}>()

const newMenuOpen = ref(false)
const moreMenuOpen = ref(false)
const newWrapEl = ref<HTMLElement | null>(null)
const moreWrapEl = ref<HTMLElement | null>(null)

function handleDocumentMouseDown(ev: MouseEvent) {
  const target = ev.target as Node | null
  if (newMenuOpen.value && target && newWrapEl.value && !newWrapEl.value.contains(target)) {
    newMenuOpen.value = false
  }
  if (moreMenuOpen.value && target && moreWrapEl.value && !moreWrapEl.value.contains(target)) {
    moreMenuOpen.value = false
  }
}

function handleKeydown(ev: KeyboardEvent) {
  if (ev.key === 'Escape') {
    newMenuOpen.value = false
    moreMenuOpen.value = false
  }
}

onMounted(() => {
  document.addEventListener('mousedown', handleDocumentMouseDown)
  window.addEventListener('keydown', handleKeydown)
})

onUnmounted(() => {
  document.removeEventListener('mousedown', handleDocumentMouseDown)
  window.removeEventListener('keydown', handleKeydown)
})
</script>

<template>
  <!-- 一、多选激活态：上下文批量操作条 -->
  <div
    v-if="selectedCount > 0"
    class="rp-bar rp-bar--selection"
    role="toolbar"
    :aria-label="`${toolbarLabelPrefix}已选文件批量操作栏`"
  >
    <div class="rp-bar__group">
      <span class="rp-bar__sel-pill rp-tabular">
        已选 {{ selectedCount }} 项
        <template v-if="selectedBytes > 0"> · {{ formatByteSize(selectedBytes) }}</template>
      </span>

      <button
        type="button"
        class="rp-btn rp-btn--ghost rp-btn--sm"
        :disabled="totalCount === 0 || allSelected"
        title="全选当前目录 (Ctrl+A)"
        @click="emit('selectAll')"
      >
        <CheckCheck :size="14" :stroke-width="1.7" />
        <span>全选</span>
      </button>

      <button
        type="button"
        class="rp-btn rp-btn--ghost rp-btn--sm"
        title="反选当前目录"
        @click="emit('invertSelection')"
      >
        <ListChecks :size="14" :stroke-width="1.7" />
        <span>反选</span>
      </button>

      <button
        type="button"
        class="rp-btn rp-btn--ghost rp-btn--sm"
        title="取消当前所选 (Esc)"
        @click="emit('clearSelection')"
      >
        <Square :size="14" :stroke-width="1.7" />
        <span>取消全选</span>
      </button>
    </div>

    <div class="rp-bar__group">
      <button
        type="button"
        class="rp-btn rp-btn--primary rp-btn--sm"
        title="下载选中项目到本地"
        @click="emit('download')"
      >
        <Download :size="14" :stroke-width="1.7" />
        <span>下载</span>
      </button>

      <button
        type="button"
        class="rp-btn rp-btn--ghost rp-btn--sm"
        title="复制选中项目 (Ctrl+C)"
        @click="emit('copy')"
      >
        <Copy :size="14" :stroke-width="1.7" />
        <span>复制</span>
      </button>

      <button
        type="button"
        class="rp-btn rp-btn--ghost rp-btn--sm"
        :disabled="!canMove"
        :title="canMove ? '剪切选中项目 (Ctrl+X)' : disabledReasonFor('move')"
        @click="emit('cut')"
      >
        <Scissors :size="14" :stroke-width="1.7" />
        <span>剪切</span>
      </button>

      <button
        type="button"
        class="rp-btn rp-btn--ghost rp-btn--sm"
        :disabled="!canMove"
        :title="canMove ? '移动到其他目录' : disabledReasonFor('move')"
        @click="emit('move')"
      >
        <FolderInput :size="14" :stroke-width="1.7" />
        <span>移动</span>
      </button>

      <button
        v-if="cryptMigrateAction"
        type="button"
        class="rp-btn rp-btn--ghost rp-btn--sm"
        :title="
          cryptMigrateAction === 'encrypt_in'
            ? '将所选明文加密迁入私密保险箱'
            : '从私密保险箱解密导出到明文目录'
        "
        @click="emit('cryptMigrate')"
      >
        <Lock v-if="cryptMigrateAction === 'encrypt_in'" :size="14" :stroke-width="1.7" />
        <Unlock v-else :size="14" :stroke-width="1.7" />
        <span>{{ cryptMigrateAction === 'encrypt_in' ? '迁入保险箱' : '解密导出' }}</span>
      </button>

      <button
        v-if="selectedCount === 1"
        type="button"
        class="rp-btn rp-btn--ghost rp-btn--sm"
        :disabled="!canRename"
        :title="canRename ? '重命名所选项目 (F2)' : disabledReasonFor('rename')"
        @click="emit('rename')"
      >
        <Edit3 :size="14" :stroke-width="1.7" />
        <span>重命名</span>
      </button>

      <button
        type="button"
        class="rp-btn rp-btn--ghost rp-btn--sm rp-bar__danger-btn"
        :disabled="!canDelete"
        :title="canDelete ? '安全删除所选项目 (Del)' : disabledReasonFor('delete')"
        @click="emit('delete')"
      >
        <Trash2 :size="14" :stroke-width="1.7" />
        <span>删除</span>
      </button>

      <button
        type="button"
        class="rp-btn rp-btn--ghost rp-btn--sm"
        title="查看属性详情与实时权限 (Alt+Enter)"
        @click="emit('properties')"
      >
        <Info :size="14" :stroke-width="1.7" />
        <span>属性</span>
      </button>

      <button
        type="button"
        class="rp-bar__icon-btn"
        aria-label="退出多选模式 (Esc)"
        title="退出多选 (Esc)"
        @click="emit('clearSelection')"
      >
        <X :size="15" :stroke-width="1.7" />
      </button>
    </div>
  </div>

  <!-- 二、常态：高信噪比极简工具栏 -->
  <div v-else class="rp-bar" role="toolbar" :aria-label="`${toolbarLabelPrefix}文件工作区工具栏`">
    <div class="rp-bar__group">
      <button
        type="button"
        class="rp-btn rp-btn--primary rp-btn--sm"
        :disabled="!canUpload"
        :title="canUpload ? '上传本地文件到当前目录' : disabledReasonFor('upload')"
        @click="emit('upload')"
      >
        <Upload :size="14" :stroke-width="1.7" />
        <span>上传</span>
      </button>

      <div ref="newWrapEl" class="rp-bar__dropdown-wrap">
        <button
          type="button"
          class="rp-btn rp-btn--subtle rp-btn--sm"
          :disabled="!canMkdir && !canCreateFile"
          :aria-expanded="newMenuOpen"
          aria-haspopup="menu"
          @click="newMenuOpen = !newMenuOpen"
        >
          <Plus :size="14" :stroke-width="1.8" />
          <span>新建</span>
          <ChevronDown :size="13" :stroke-width="1.7" />
        </button>

        <div v-if="newMenuOpen" class="rp-bar__popover" role="menu" aria-label="新建云端项目">
          <button
            type="button"
            role="menuitem"
            class="rp-bar__pop-item"
            :disabled="!canMkdir"
            :title="canMkdir ? '新建文件夹 (Ctrl+Shift+N)' : disabledReasonFor('mkdir')"
            @click="
              () => {
                newMenuOpen = false
                emit('newFolder')
              }
            "
          >
            <FolderPlus :size="14" :stroke-width="1.6" />
            <span class="rp-bar__pop-label">新建文件夹</span>
            <span class="rp-bar__pop-key">Ctrl+Shift+N</span>
          </button>
          <button
            type="button"
            role="menuitem"
            class="rp-bar__pop-item"
            :disabled="!canCreateFile"
            :title="canCreateFile ? '新建空白文件' : disabledReasonFor('create_file')"
            @click="
              () => {
                newMenuOpen = false
                emit('newFile')
              }
            "
          >
            <FilePlus :size="14" :stroke-width="1.6" />
            <span class="rp-bar__pop-label">新建空白文件</span>
          </button>
        </div>
      </div>

      <button
        v-if="clipboard && clipboard.paths.length > 0"
        type="button"
        class="rp-btn rp-btn--secondary rp-btn--sm"
        :disabled="!canCopyHere"
        :title="canCopyHere ? '粘贴到当前目录 (Ctrl+V)' : disabledReasonFor('paste')"
        @click="emit('paste')"
      >
        <ClipboardPaste :size="14" :stroke-width="1.7" />
        <span>
          粘贴 ({{ clipboard.mode === 'cut' ? '移动' : '复制' }} {{ clipboard.paths.length }} 项)
        </span>
      </button>
    </div>

    <div class="rp-bar__group">
      <button
        type="button"
        class="rp-btn rp-btn--ghost rp-btn--sm"
        @click="emit('openOpLog')"
      >
        <History :size="14" :stroke-width="1.7" />
        <span>操作记录</span>
      </button>

      <select
        :value="sortBy"
        class="rp-select rp-bar__sort-select"
        aria-label="排序字段"
        @change="
          emit('update:sortBy', ($event.target as HTMLSelectElement).value as 'name' | 'size' | 'mtime')
        "
      >
        <option value="name">按名称</option>
        <option value="size">按大小</option>
        <option value="mtime">按修改时间</option>
      </select>

      <button
        type="button"
        class="rp-bar__icon-btn"
        :aria-label="sortOrder === 'asc' ? '切换为降序' : '切换为升序'"
        :title="sortOrder === 'asc' ? '当前升序，点击降序' : '当前降序，点击升序'"
        @click="emit('toggleSortOrder')"
      >
        <ArrowUp v-if="sortOrder === 'asc'" :size="15" :stroke-width="1.7" />
        <ArrowDown v-else :size="15" :stroke-width="1.7" />
      </button>

      <div class="rp-bar__view-toggle" role="group" aria-label="切换文件视图模式">
        <button
          type="button"
          class="rp-bar__view-btn"
          :class="{ 'rp-bar__view-btn--active': viewMode === 'list' }"
          aria-label="列表视图 (Ctrl+1)"
          title="列表视图 (Ctrl+1)"
          @click="emit('update:viewMode', 'list')"
        >
          <List :size="15" :stroke-width="1.7" />
        </button>
        <button
          type="button"
          class="rp-bar__view-btn"
          :class="{ 'rp-bar__view-btn--active': viewMode === 'grid' }"
          aria-label="大图标视图 (Ctrl+2)"
          title="大图标视图 (Ctrl+2)"
          @click="emit('update:viewMode', 'grid')"
        >
          <LayoutGrid :size="15" :stroke-width="1.7" />
        </button>
      </div>

      <div ref="moreWrapEl" class="rp-bar__dropdown-wrap">
        <button
          type="button"
          class="rp-bar__icon-btn"
          aria-label="更多目录操作"
          title="更多目录操作"
          :aria-expanded="moreMenuOpen"
          aria-haspopup="menu"
          @click="moreMenuOpen = !moreMenuOpen"
        >
          <MoreHorizontal :size="16" :stroke-width="1.7" />
        </button>

        <div
          v-if="moreMenuOpen"
          class="rp-bar__popover rp-bar__popover--right"
          role="menu"
          aria-label="更多目录操作菜单"
        >
          <button
            type="button"
            role="menuitem"
            class="rp-bar__pop-item"
            :disabled="totalCount === 0"
            @click="
              () => {
                moreMenuOpen = false
                emit('selectAll')
              }
            "
          >
            <CheckCheck :size="14" :stroke-width="1.6" />
            <span class="rp-bar__pop-label">全选当前目录</span>
            <span class="rp-bar__pop-key">Ctrl+A</span>
          </button>
          <button
            type="button"
            role="menuitem"
            class="rp-bar__pop-item"
            @click="
              () => {
                moreMenuOpen = false
                emit('properties')
              }
            "
          >
            <Info :size="14" :stroke-width="1.6" />
            <span class="rp-bar__pop-label">当前目录属性与权限</span>
            <span class="rp-bar__pop-key">Alt+Enter</span>
          </button>
          <button
            type="button"
            role="menuitem"
            class="rp-bar__pop-item"
            @click="
              () => {
                moreMenuOpen = false
                emit('openDriveSettings')
              }
            "
          >
            <Settings :size="14" :stroke-width="1.6" />
            <span class="rp-bar__pop-label">网盘设置与路由</span>
          </button>
        </div>
      </div>
    </div>
  </div>
</template>

<style scoped>
.rp-bar {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-2);
  padding: 0.25rem 0;
  flex-shrink: 0;
}

.rp-bar--selection {
  padding: var(--space-1) var(--space-3);
  border-radius: var(--radius-sm);
  border: 1px solid var(--color-accent-tint);
  background-color: var(--color-bg-active);
}

.rp-bar__group {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 0.375rem;
}

.rp-bar__sel-pill {
  display: inline-flex;
  align-items: center;
  padding: 0.1875rem var(--space-2);
  border-radius: var(--radius-pill);
  background-color: var(--color-accent);
  color: var(--color-accent-contrast);
  font-size: var(--text-caption);
  font-weight: 700;
}

.rp-bar__danger-btn:not(:disabled) {
  color: var(--color-red-text);
}

.rp-bar__danger-btn:not(:disabled):hover {
  background-color: var(--color-red-tint);
  border-color: var(--color-red);
}

.rp-bar__sort-select {
  width: auto;
  min-height: 2rem;
  font-size: var(--text-footnote);
}

.rp-bar__icon-btn {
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
}

.rp-bar__icon-btn:hover {
  background-color: var(--color-bg-tertiary);
  border-color: var(--color-separator);
  color: var(--color-label-primary);
}

.rp-bar__view-toggle {
  display: inline-flex;
  padding: 0.125rem;
  border-radius: var(--radius-sm);
  background-color: var(--color-segment-bg);
}

.rp-bar__view-btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  min-width: 2rem;
  min-height: 1.75rem;
  border: none;
  border-radius: var(--radius-xs);
  background: transparent;
  color: var(--color-label-secondary);
  cursor: pointer;
}

.rp-bar__view-btn--active {
  background-color: var(--color-segment-active);
  color: var(--color-label-primary);
  box-shadow: var(--shadow-xs);
}

.rp-bar__dropdown-wrap {
  position: relative;
}

.rp-bar__popover {
  position: absolute;
  top: calc(100% + 0.375rem);
  left: 0;
  z-index: 35;
  min-width: 14rem;
  padding: var(--space-1);
  border-radius: var(--radius-md);
  border: 1px solid var(--color-separator);
  background-color: var(--color-bg-elevated);
  box-shadow: var(--shadow-elevated);
  display: flex;
  flex-direction: column;
  gap: 0.125rem;
}

.rp-bar__popover--right {
  left: auto;
  right: 0;
}

.rp-bar__pop-item {
  display: flex;
  align-items: center;
  gap: var(--space-2);
  width: 100%;
  min-height: 2.125rem;
  padding: 0 var(--space-2);
  border: none;
  border-radius: var(--radius-xs);
  background: transparent;
  color: var(--color-label-primary);
  font-size: var(--text-footnote);
  font-weight: 500;
  text-align: left;
  cursor: pointer;
}

.rp-bar__pop-item:hover:not(:disabled) {
  background-color: var(--color-bg-hover);
  color: var(--color-accent-text);
}

.rp-bar__pop-item:disabled {
  color: var(--color-label-tertiary);
  cursor: not-allowed;
}

.rp-bar__pop-label {
  flex: 1;
}

.rp-bar__pop-key {
  font-family: var(--font-mono);
  font-size: var(--text-caption);
  color: var(--color-label-secondary);
}
</style>
