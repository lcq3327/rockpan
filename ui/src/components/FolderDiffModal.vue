<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import {
  AlertCircle,
  ArrowLeft,
  ArrowRight,
  CheckCircle2,
  Cloud,
  File,
  Folder,
  FolderOpen,
  HardDrive,
  Loader2,
  RefreshCw,
  ShieldCheck
} from 'lucide-vue-next'
import {
  api,
  formatByteSize,
  formatTimestampSec,
  requestJSON,
  type CloudConflictPolicy,
  type MountItem
} from '../api/client'
import { p5Api, type FolderDiffItemDTO } from '../api/p5'
import RpFileBrowserSheet, { type BrowserSelectedResult } from './RpFileBrowserSheet.vue'
import RpSheet from './RpSheet.vue'

type DiffCategoryFilter = 'all' | FolderDiffItemDTO['category']

interface FolderDiffSyncResponse {
  ok: boolean
  queued: number
  items: FolderDiffItemDTO[]
  truncated: boolean
}

const props = withDefaults(
  defineProps<{
    open: boolean
    initialLeftKind?: 'cloud' | 'local'
    initialLeftPath?: string
    initialRightKind?: 'cloud' | 'local'
    initialRightPath?: string
  }>(),
  {
    initialLeftKind: 'cloud',
    initialLeftPath: '',
    initialRightKind: 'local',
    initialRightPath: ''
  }
)

const emit = defineEmits<{
  close: []
  synced: [payload: { direction: 'left_to_right' | 'right_to_left'; queued: number }]
  notify: [tone: 'info' | 'success' | 'warn' | 'error', msg: string]
}>()

const mounts = ref<MountItem[]>([])
const mountsLoading = ref(false)

const leftKind = ref<'cloud' | 'local'>('cloud')
const leftPath = ref('')
const rightKind = ref<'cloud' | 'local'>('local')
const rightPath = ref('')
const maxDepth = ref(12)

const items = ref<FolderDiffItemDTO[]>([])
const truncated = ref(false)
const hasCompared = ref(false)
const diffLoading = ref(false)
const syncing = ref(false)
const errMsg = ref('')
const syncSuccessMsg = ref('')

const activeFilter = ref<DiffCategoryFilter>('all')
const selectedRelPaths = ref<Set<string>>(new Set())
const onConflict = ref<CloudConflictPolicy>('overwrite')

const pickerOpen = ref(false)
const pickerTarget = ref<'left' | 'right'>('left')

const pickerSource = computed<'vfs' | 'local'>(() => {
  const kind = pickerTarget.value === 'left' ? leftKind.value : rightKind.value
  return kind === 'cloud' ? 'vfs' : 'local'
})

const pickerInitialPath = computed(() =>
  pickerTarget.value === 'left' ? leftPath.value : rightPath.value
)

const counts = computed(() => {
  let onlyLeft = 0
  let onlyRight = 0
  let diff = 0
  let identical = 0
  for (const it of items.value) {
    if (it.category === 'only_left') onlyLeft++
    else if (it.category === 'only_right') onlyRight++
    else if (it.category === 'size_or_time_diff') diff++
    else if (it.category === 'identical') identical++
  }
  return {
    all: items.value.length,
    only_left: onlyLeft,
    only_right: onlyRight,
    size_or_time_diff: diff,
    identical
  }
})

const filteredItems = computed(() => {
  if (activeFilter.value === 'all') return items.value
  return items.value.filter((it) => it.category === activeFilter.value)
})

const selectedCount = computed(() => selectedRelPaths.value.size)

const allVisibleSelected = computed(() => {
  if (filteredItems.value.length === 0) return false
  return filteredItems.value.every((it) => selectedRelPaths.value.has(it.rel_path))
})

const canCompare = computed(
  () =>
    !diffLoading.value &&
    !syncing.value &&
    leftPath.value.trim().length > 0 &&
    rightPath.value.trim().length > 0
)

const canSyncLeftToRight = computed(() => {
  if (!hasCompared.value || diffLoading.value || syncing.value || selectedCount.value === 0) {
    return false
  }
  return items.value.some(
    (it) =>
      selectedRelPaths.value.has(it.rel_path) &&
      (it.category === 'only_left' || it.category === 'size_or_time_diff')
  )
})

const canSyncRightToLeft = computed(() => {
  if (!hasCompared.value || diffLoading.value || syncing.value || selectedCount.value === 0) {
    return false
  }
  return items.value.some(
    (it) =>
      selectedRelPaths.value.has(it.rel_path) &&
      (it.category === 'only_right' || it.category === 'size_or_time_diff')
  )
})

async function loadMounts() {
  mountsLoading.value = true
  try {
    const res = await api.listMounts()
    mounts.value = Array.isArray(res.mounts) ? res.mounts : []
    if (!leftPath.value && leftKind.value === 'cloud' && mounts.value.length > 0) {
      leftPath.value = mounts.value[0]?.vfs_path || ''
    }
    if (!rightPath.value && rightKind.value === 'cloud' && mounts.value.length > 1) {
      rightPath.value = mounts.value[1]?.vfs_path || ''
    }
  } catch {
    mounts.value = []
  } finally {
    mountsLoading.value = false
  }
}

watch(
  () => props.open,
  (isOpen) => {
    if (!isOpen) return
    errMsg.value = ''
    syncSuccessMsg.value = ''
    hasCompared.value = false
    items.value = []
    truncated.value = false
    selectedRelPaths.value = new Set()
    activeFilter.value = 'all'
    leftKind.value = props.initialLeftKind
    leftPath.value = props.initialLeftPath
    rightKind.value = props.initialRightKind
    rightPath.value = props.initialRightPath
    void loadMounts()
  },
  { immediate: true }
)

function setSideKind(side: 'left' | 'right', kind: 'cloud' | 'local') {
  errMsg.value = ''
  syncSuccessMsg.value = ''
  if (side === 'left') {
    if (leftKind.value === kind) return
    leftKind.value = kind
    leftPath.value = kind === 'cloud' ? mounts.value[0]?.vfs_path || '' : ''
  } else {
    if (rightKind.value === kind) return
    rightKind.value = kind
    rightPath.value = kind === 'cloud' ? mounts.value[0]?.vfs_path || '' : ''
  }
}

function onMountSelect(side: 'left' | 'right', ev: Event) {
  const val = (ev.target as HTMLSelectElement | null)?.value || ''
  if (side === 'left') {
    leftPath.value = val
  } else {
    rightPath.value = val
  }
}

function openDirPicker(side: 'left' | 'right') {
  pickerTarget.value = side
  pickerOpen.value = true
}

function onPickerConfirm(res: BrowserSelectedResult) {
  const chosen = res.currentPath || res.paths[0] || ''
  if (pickerTarget.value === 'left') {
    leftPath.value = chosen
  } else {
    rightPath.value = chosen
  }
  pickerOpen.value = false
}

function toggleSelectItem(relPath: string) {
  const next = new Set(selectedRelPaths.value)
  if (next.has(relPath)) {
    next.delete(relPath)
  } else {
    next.add(relPath)
  }
  selectedRelPaths.value = next
}

function toggleSelectAllVisible() {
  const next = new Set(selectedRelPaths.value)
  if (allVisibleSelected.value) {
    for (const it of filteredItems.value) {
      next.delete(it.rel_path)
    }
  } else {
    for (const it of filteredItems.value) {
      if (it.category !== 'identical') {
        next.add(it.rel_path)
      }
    }
  }
  selectedRelPaths.value = next
}

function clearSelection() {
  selectedRelPaths.value = new Set()
}

function categoryBadgeText(cat: FolderDiffItemDTO['category']): string {
  switch (cat) {
    case 'only_left':
      return '仅左侧有'
    case 'only_right':
      return '仅右侧有'
    case 'size_or_time_diff':
      return '大小或时间差异'
    case 'identical':
      return '完全一致'
    default:
      return cat
  }
}

function categoryBadgeClass(cat: FolderDiffItemDTO['category']): string {
  switch (cat) {
    case 'only_left':
      return 'rp-badge--neutral'
    case 'only_right':
      return 'rp-badge--warn'
    case 'size_or_time_diff':
      return 'rp-badge--err'
    case 'identical':
      return 'rp-badge--ok'
    default:
      return 'rp-badge--neutral'
  }
}

async function runDiff() {
  if (!canCompare.value) return
  diffLoading.value = true
  errMsg.value = ''
  syncSuccessMsg.value = ''
  try {
    const res = await p5Api.diffFolders({
      left_kind: leftKind.value,
      left_path: leftPath.value.trim(),
      right_kind: rightKind.value,
      right_path: rightPath.value.trim(),
      max_depth: maxDepth.value
    })
    items.value = Array.isArray(res.items) ? res.items : []
    truncated.value = Boolean(res.truncated)
    hasCompared.value = true
    selectedRelPaths.value = new Set()
  } catch (err) {
    errMsg.value = err instanceof Error ? err.message : '目录差异对比失败'
  } finally {
    diffLoading.value = false
  }
}

async function runAdditiveSync(direction: 'left_to_right' | 'right_to_left') {
  if (syncing.value || selectedCount.value === 0) return
  syncing.value = true
  errMsg.value = ''
  syncSuccessMsg.value = ''
  try {
    const res = await requestJSON<FolderDiffSyncResponse>('/api/vfs/diff', {
      method: 'POST',
      body: JSON.stringify({
        left_kind: leftKind.value,
        left_path: leftPath.value.trim(),
        right_kind: rightKind.value,
        right_path: rightPath.value.trim(),
        max_depth: maxDepth.value,
        sync_direction: direction,
        sync_paths: Array.from(selectedRelPaths.value),
        on_conflict: onConflict.value
      })
    })
    items.value = Array.isArray(res.items) ? res.items : items.value
    truncated.value = Boolean(res.truncated)
    const dirLabel = direction === 'left_to_right' ? '左 → 右' : '右 → 左'
    syncSuccessMsg.value = `已提交 ${dirLabel} 正向补齐（共入队 ${res.queued} 个文件，未删除任何已有文件）`
    emit('notify', 'success', syncSuccessMsg.value)
    emit('synced', { direction, queued: res.queued })
  } catch (err) {
    errMsg.value = err instanceof Error ? err.message : '提交正向同步任务失败'
  } finally {
    syncing.value = false
  }
}
</script>

<template>
  <RpSheet
    :open="open"
    title="目录差异对比与正向补齐"
    @close="!diffLoading && !syncing && emit('close')"
  >
    <div class="rp-diff">
      <div class="rp-diff__notice" role="note">
        <ShieldCheck :size="15" :stroke-width="1.8" class="rp-diff__notice-icon" />
        <span>
          优先比对内容摘要 Hash，其次按大小与修改时间（±2 秒容差）判定；同步仅执行正向补齐拷贝，绝不自动删除任一侧文件。
        </span>
      </div>

      <div class="rp-diff__sides">
        <section class="rp-diff__side-card" aria-label="左侧目录配置">
          <div class="rp-diff__side-head">
            <span class="rp-label rp-diff__side-title">左侧源/基准目录</span>
            <div class="rp-diff__seg" role="group" aria-label="左侧目录位置类型">
              <button
                type="button"
                class="rp-diff__seg-btn"
                :class="{ 'is-active': leftKind === 'cloud' }"
                :aria-pressed="leftKind === 'cloud'"
                @click="setSideKind('left', 'cloud')"
              >
                <Cloud :size="14" :stroke-width="1.7" />
                <span>网盘</span>
              </button>
              <button
                type="button"
                class="rp-diff__seg-btn"
                :class="{ 'is-active': leftKind === 'local' }"
                :aria-pressed="leftKind === 'local'"
                @click="setSideKind('left', 'local')"
              >
                <HardDrive :size="14" :stroke-width="1.7" />
                <span>本地</span>
              </button>
            </div>
          </div>

          <div v-if="leftKind === 'cloud' && mounts.length > 0" class="rp-diff__mount-row">
            <label class="rp-label" for="rp-diff-left-mount">快捷挂载点</label>
            <select
              id="rp-diff-left-mount"
              class="rp-select rp-diff__compact-select"
              :value="mounts.find((m) => leftPath.startsWith(m.vfs_path))?.vfs_path || ''"
              :disabled="mountsLoading"
              @change="onMountSelect('left', $event)"
            >
              <option value="">选择已挂载网盘根路径…</option>
              <option v-for="m in mounts" :key="m.id" :value="m.vfs_path">
                {{ m.account_label || m.driver }} ({{ m.vfs_path }})
              </option>
            </select>
          </div>

          <div class="rp-diff__path-row">
            <div class="rp-diff__path-input-wrap">
              <label class="rp-label" for="rp-diff-left-path">
                {{ leftKind === 'cloud' ? '左侧网盘路径' : '左侧本地目录' }}
              </label>
              <input
                id="rp-diff-left-path"
                v-model="leftPath"
                type="text"
                class="rp-input rp-diff__mono"
                :placeholder="leftKind === 'cloud' ? '/挂载网盘/目录' : '输入本地绝对路径'"
              />
            </div>
            <button
              type="button"
              class="rp-btn rp-btn--subtle rp-btn--sm rp-diff__browse-btn"
              @click="openDirPicker('left')"
            >
              <FolderOpen :size="14" :stroke-width="1.7" />
              <span>浏览</span>
            </button>
          </div>
        </section>

        <section class="rp-diff__side-card" aria-label="右侧目录配置">
          <div class="rp-diff__side-head">
            <span class="rp-label rp-diff__side-title">右侧对比/目标目录</span>
            <div class="rp-diff__seg" role="group" aria-label="右侧目录位置类型">
              <button
                type="button"
                class="rp-diff__seg-btn"
                :class="{ 'is-active': rightKind === 'cloud' }"
                :aria-pressed="rightKind === 'cloud'"
                @click="setSideKind('right', 'cloud')"
              >
                <Cloud :size="14" :stroke-width="1.7" />
                <span>网盘</span>
              </button>
              <button
                type="button"
                class="rp-diff__seg-btn"
                :class="{ 'is-active': rightKind === 'local' }"
                :aria-pressed="rightKind === 'local'"
                @click="setSideKind('right', 'local')"
              >
                <HardDrive :size="14" :stroke-width="1.7" />
                <span>本地</span>
              </button>
            </div>
          </div>

          <div v-if="rightKind === 'cloud' && mounts.length > 0" class="rp-diff__mount-row">
            <label class="rp-label" for="rp-diff-right-mount">快捷挂载点</label>
            <select
              id="rp-diff-right-mount"
              class="rp-select rp-diff__compact-select"
              :value="mounts.find((m) => rightPath.startsWith(m.vfs_path))?.vfs_path || ''"
              :disabled="mountsLoading"
              @change="onMountSelect('right', $event)"
            >
              <option value="">选择已挂载网盘根路径…</option>
              <option v-for="m in mounts" :key="m.id" :value="m.vfs_path">
                {{ m.account_label || m.driver }} ({{ m.vfs_path }})
              </option>
            </select>
          </div>

          <div class="rp-diff__path-row">
            <div class="rp-diff__path-input-wrap">
              <label class="rp-label" for="rp-diff-right-path">
                {{ rightKind === 'cloud' ? '右侧网盘路径' : '右侧本地目录' }}
              </label>
              <input
                id="rp-diff-right-path"
                v-model="rightPath"
                type="text"
                class="rp-input rp-diff__mono"
                :placeholder="rightKind === 'cloud' ? '/挂载网盘/目录' : '输入本地绝对路径'"
              />
            </div>
            <button
              type="button"
              class="rp-btn rp-btn--subtle rp-btn--sm rp-diff__browse-btn"
              @click="openDirPicker('right')"
            >
              <FolderOpen :size="14" :stroke-width="1.7" />
              <span>浏览</span>
            </button>
          </div>
        </section>
      </div>

      <div class="rp-diff__run-bar">
        <div class="rp-diff__depth-wrap">
          <label class="rp-label rp-diff__inline-label" for="rp-diff-depth">扫描深度</label>
          <select id="rp-diff-depth" v-model.number="maxDepth" class="rp-select rp-diff__depth-select">
            <option :value="6">6 层</option>
            <option :value="12">12 层（默认）</option>
            <option :value="24">24 层</option>
            <option :value="32">32 层（上限）</option>
          </select>
        </div>

        <button
          type="button"
          class="rp-btn rp-btn--primary"
          :disabled="!canCompare"
          @click="runDiff"
        >
          <Loader2 v-if="diffLoading" :size="15" class="rp-diff__spin" />
          <RefreshCw v-else :size="15" :stroke-width="1.8" />
          <span>{{ diffLoading ? '正在对比目录…' : '开始差异对比' }}</span>
        </button>
      </div>

      <div v-if="truncated" class="rp-diff__banner rp-diff__banner--warn" role="status">
        <AlertCircle :size="15" :stroke-width="1.8" />
        <span>扫描达到深度或单边 50,000 条目上限，结果已截断显示。</span>
      </div>

      <div v-if="syncSuccessMsg" class="rp-diff__banner rp-diff__banner--ok" role="status">
        <CheckCircle2 :size="15" :stroke-width="1.8" />
        <span>{{ syncSuccessMsg }}</span>
      </div>

      <div v-if="errMsg" class="rp-diff__banner rp-diff__banner--err" role="alert">
        <AlertCircle :size="15" :stroke-width="1.8" />
        <span>{{ errMsg }}</span>
      </div>

      <template v-if="hasCompared">
        <div class="rp-diff__filters" role="group" aria-label="差异分类筛选">
          <button
            type="button"
            :aria-pressed="activeFilter === 'all'"
            class="rp-btn rp-btn--sm"
            :class="activeFilter === 'all' ? 'rp-btn--secondary' : 'rp-btn--ghost'"
            @click="activeFilter = 'all'"
          >
            全部 ({{ counts.all }})
          </button>
          <button
            type="button"
            :aria-pressed="activeFilter === 'only_left'"
            class="rp-btn rp-btn--sm"
            :class="activeFilter === 'only_left' ? 'rp-btn--secondary' : 'rp-btn--ghost'"
            @click="activeFilter = 'only_left'"
          >
            仅左侧 ({{ counts.only_left }})
          </button>
          <button
            type="button"
            :aria-pressed="activeFilter === 'only_right'"
            class="rp-btn rp-btn--sm"
            :class="activeFilter === 'only_right' ? 'rp-btn--secondary' : 'rp-btn--ghost'"
            @click="activeFilter = 'only_right'"
          >
            仅右侧 ({{ counts.only_right }})
          </button>
          <button
            type="button"
            :aria-pressed="activeFilter === 'size_or_time_diff'"
            class="rp-btn rp-btn--sm"
            :class="activeFilter === 'size_or_time_diff' ? 'rp-btn--secondary' : 'rp-btn--ghost'"
            @click="activeFilter = 'size_or_time_diff'"
          >
            大小/时间差异 ({{ counts.size_or_time_diff }})
          </button>
          <button
            type="button"
            :aria-pressed="activeFilter === 'identical'"
            class="rp-btn rp-btn--sm"
            :class="activeFilter === 'identical' ? 'rp-btn--secondary' : 'rp-btn--ghost'"
            @click="activeFilter = 'identical'"
          >
            一致 ({{ counts.identical }})
          </button>
        </div>

        <div class="rp-diff__select-bar">
          <div class="rp-diff__select-actions">
            <button
              type="button"
              class="rp-btn rp-btn--ghost rp-btn--sm"
              :disabled="filteredItems.length === 0"
              @click="toggleSelectAllVisible"
            >
              {{ allVisibleSelected ? '取消全选当前项' : '勾选当前差异项' }}
            </button>
            <button
              type="button"
              class="rp-btn rp-btn--ghost rp-btn--sm"
              :disabled="selectedCount === 0"
              @click="clearSelection"
            >
              清空已选 ({{ selectedCount }})
            </button>
          </div>
          <div class="rp-diff__conflict-wrap">
            <label class="rp-label rp-diff__inline-label" for="rp-diff-conflict">同名处理</label>
            <select
              id="rp-diff-conflict"
              v-model="onConflict"
              class="rp-select rp-diff__compact-select"
            >
              <option value="overwrite">覆盖目标差异项</option>
              <option value="rename">自动重命名保留双方</option>
              <option value="skip">跳过目标已有文件</option>
            </select>
          </div>
        </div>

        <div v-if="filteredItems.length === 0" class="rp-diff__empty">
          当前筛选分类下暂无条目。
        </div>

        <ul v-else class="rp-diff__list" aria-label="目录对比结果列表">
          <li
            v-for="item in filteredItems"
            :key="item.rel_path"
            class="rp-diff__row"
            :class="{ 'is-selected': selectedRelPaths.has(item.rel_path) }"
          >
            <label class="rp-diff__row-check">
              <input
                type="checkbox"
                :checked="selectedRelPaths.has(item.rel_path)"
                :aria-label="`勾选 ${item.rel_path}`"
                @change="toggleSelectItem(item.rel_path)"
              />
              <Folder v-if="item.is_dir" :size="15" :stroke-width="1.7" class="rp-diff__icon" />
              <File v-else :size="15" :stroke-width="1.7" class="rp-diff__icon" />
              <span class="rp-diff__rel-path" :title="item.rel_path">{{ item.rel_path }}</span>
            </label>

            <div class="rp-diff__row-details">
              <span class="rp-badge" :class="categoryBadgeClass(item.category)">
                {{ categoryBadgeText(item.category) }}
              </span>
              <span class="rp-diff__meta rp-tabular">
                左: {{ item.is_dir ? '目录' : formatByteSize(item.left_size) }} ·
                {{ formatTimestampSec(item.left_mtime) }}
              </span>
              <span class="rp-diff__meta rp-tabular">
                右: {{ item.is_dir ? '目录' : formatByteSize(item.right_size) }} ·
                {{ formatTimestampSec(item.right_mtime) }}
              </span>
            </div>
          </li>
        </ul>

        <div class="rp-diff__sync-bar">
          <button
            type="button"
            class="rp-btn rp-btn--secondary"
            :disabled="!canSyncLeftToRight"
            @click="runAdditiveSync('left_to_right')"
          >
            <Loader2 v-if="syncing" :size="14" class="rp-diff__spin" />
            <ArrowRight v-else :size="14" :stroke-width="1.8" />
            <span>正向补齐：左 → 右</span>
          </button>
          <button
            type="button"
            class="rp-btn rp-btn--secondary"
            :disabled="!canSyncRightToLeft"
            @click="runAdditiveSync('right_to_left')"
          >
            <Loader2 v-if="syncing" :size="14" class="rp-diff__spin" />
            <ArrowLeft v-else :size="14" :stroke-width="1.8" />
            <span>正向补齐：右 → 左</span>
          </button>
        </div>
      </template>
    </div>

    <template #footer>
      <button
        type="button"
        class="rp-btn rp-btn--subtle"
        :disabled="diffLoading || syncing"
        @click="emit('close')"
      >
        关闭
      </button>
    </template>

    <RpFileBrowserSheet
      :open="pickerOpen"
      :source="pickerSource"
      mode="dir"
      :initial-path="pickerInitialPath"
      :title="pickerTarget === 'left' ? '选择左侧目录' : '选择右侧目录'"
      confirm-label="选择此目录"
      @close="pickerOpen = false"
      @confirm="onPickerConfirm"
    />
  </RpSheet>
</template>

<style scoped>
.rp-diff {
  display: flex;
  flex-direction: column;
  gap: var(--space-3);
}

.rp-diff__notice {
  display: flex;
  align-items: flex-start;
  gap: var(--space-2);
  padding: var(--space-2) var(--space-3);
  border-radius: var(--radius-sm);
  background-color: var(--color-accent-tint);
  color: var(--color-accent-text);
  font-size: var(--text-footnote);
  line-height: 1.5;
}

.rp-diff__notice-icon {
  flex-shrink: 0;
  margin-top: 0.125rem;
}

.rp-diff__sides {
  display: flex;
  flex-direction: column;
  gap: var(--space-3);
}

.rp-diff__side-card {
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
  padding: var(--space-3);
  border-radius: var(--radius-sm);
  border: 1px solid var(--color-separator);
  background-color: var(--color-bg-secondary);
}

.rp-diff__side-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-2);
}

.rp-diff__side-title {
  margin-bottom: 0;
}

.rp-diff__seg {
  display: inline-grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: var(--space-1);
  padding: var(--space-1);
  border-radius: var(--radius-sm);
  background-color: var(--color-segment-bg);
}

.rp-diff__seg-btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  gap: var(--space-1);
  min-height: 1.875rem;
  padding: 0 var(--space-2);
  border: none;
  border-radius: var(--radius-xs);
  background: transparent;
  color: var(--color-label-secondary);
  font-size: var(--text-footnote);
  font-weight: 600;
  cursor: pointer;
}

.rp-diff__seg-btn.is-active {
  background-color: var(--color-segment-active);
  color: var(--color-label-primary);
  box-shadow: var(--shadow-xs);
}

.rp-diff__mount-row {
  display: flex;
  flex-direction: column;
  gap: var(--space-1);
}

.rp-diff__path-row {
  display: flex;
  align-items: flex-end;
  gap: var(--space-2);
}

.rp-diff__path-input-wrap {
  flex: 1;
  min-width: 0;
}

.rp-diff__browse-btn {
  min-height: 2.5rem;
  flex-shrink: 0;
}

.rp-diff__mono {
  font-family: var(--font-mono);
  font-size: var(--text-footnote);
}

.rp-diff__compact-select {
  min-height: 2rem;
  font-size: var(--text-footnote);
}

.rp-diff__run-bar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: var(--space-2);
}

.rp-diff__depth-wrap {
  display: flex;
  align-items: center;
  gap: var(--space-2);
}

.rp-diff__inline-label {
  margin-bottom: 0;
  white-space: nowrap;
}

.rp-diff__depth-select {
  width: auto;
  min-height: 2rem;
  font-size: var(--text-footnote);
}

.rp-diff__banner {
  display: flex;
  align-items: center;
  gap: var(--space-2);
  padding: var(--space-2) var(--space-3);
  border-radius: var(--radius-sm);
  font-size: var(--text-footnote);
}

.rp-diff__banner--warn {
  background-color: var(--color-orange-tint);
  color: var(--color-orange-text);
}

.rp-diff__banner--ok {
  background-color: var(--color-green-tint);
  color: var(--color-green-text);
}

.rp-diff__banner--err {
  background-color: var(--color-red-tint);
  color: var(--color-red-text);
}

.rp-diff__filters {
  display: flex;
  flex-wrap: wrap;
  gap: var(--space-1);
}

.rp-diff__select-bar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: var(--space-2);
}

.rp-diff__select-actions {
  display: flex;
  align-items: center;
  gap: var(--space-1);
}

.rp-diff__conflict-wrap {
  display: flex;
  align-items: center;
  gap: var(--space-2);
}

.rp-diff__list {
  margin: 0;
  padding: 0;
  list-style: none;
  max-height: 15rem;
  overflow-y: auto;
  border: 1px solid var(--color-separator);
  border-radius: var(--radius-sm);
  background-color: var(--color-bg-secondary);
}

.rp-diff__row {
  display: flex;
  flex-direction: column;
  gap: var(--space-1);
  padding: var(--space-2) var(--space-3);
  border-bottom: 1px solid var(--color-separator);
}

.rp-diff__row:last-child {
  border-bottom: none;
}

.rp-diff__row.is-selected {
  background-color: var(--color-bg-active);
}

.rp-diff__row-check {
  display: flex;
  align-items: center;
  gap: var(--space-2);
  cursor: pointer;
}

.rp-diff__icon {
  flex-shrink: 0;
  color: var(--color-label-secondary);
}

.rp-diff__rel-path {
  min-width: 0;
  word-break: break-all;
  font-family: var(--font-mono);
  font-size: var(--text-footnote);
  font-weight: 600;
  color: var(--color-label-primary);
}

.rp-diff__row-details {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: var(--space-2);
  padding-left: var(--space-6);
}

.rp-diff__meta {
  font-size: var(--text-caption);
  color: var(--color-label-secondary);
}

.rp-diff__sync-bar {
  display: flex;
  align-items: center;
  justify-content: flex-end;
  flex-wrap: wrap;
  gap: var(--space-2);
}

.rp-diff__empty {
  padding: var(--space-4);
  text-align: center;
  font-size: var(--text-footnote);
  color: var(--color-label-secondary);
  border: 1px solid var(--color-separator);
  border-radius: var(--radius-sm);
  background-color: var(--color-bg-secondary);
}

.rp-diff__spin {
  animation: rp-diff-spin 1s linear infinite;
}

@keyframes rp-diff-spin {
  from {
    transform: rotate(0deg);
  }
  to {
    transform: rotate(360deg);
  }
}
</style>
