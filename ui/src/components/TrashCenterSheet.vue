<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import {
  File as FileIcon,
  Folder,
  Lock,
  RefreshCw,
  RotateCcw,
  ShieldAlert,
  Trash2
} from 'lucide-vue-next'
import {
  formatByteSize,
  formatTimestampSec,
  requestJSON,
  type CloudConflictPolicy,
  type DriveEntityDTO
} from '../api/client'
import { p5Api, type TrashItemDTO } from '../api/p5'
import RpSegmented, { type SegmentedOption } from './RpSegmented.vue'
import RpSheet from './RpSheet.vue'

interface TrashViewRow extends TrashItemDTO {
  locked?: boolean
}

interface TrashListPayload {
  items: TrashViewRow[]
  allow_delete?: boolean
}

const props = defineProps<{
  open: boolean
  drives?: DriveEntityDTO[]
  allowDelete?: boolean
}>()

const emit = defineEmits<{
  close: []
  restored: []
  notify: [tone: 'info' | 'success' | 'warn' | 'error', msg: string]
}>()

const loading = ref(false)
const busy = ref(false)
const errorText = ref('')
const items = ref<TrashViewRow[]>([])
const serverAllowDelete = ref(false)
const trackFilter = ref<'all' | 'vfs_soft' | 'driver_native'>('all')
const accountFilter = ref('')
const selectedIds = ref<string[]>([])
const onConflict = ref<CloudConflictPolicy>('rename')
const confirmPurgeOpen = ref(false)

const effectiveAllowDelete = computed(() =>
  typeof props.allowDelete === 'boolean' ? props.allowDelete : serverAllowDelete.value
)

const writableDrives = computed(() => (props.drives ?? []).filter((d) => !d.is_temp_share && !d.is_union_pool))

const softCount = computed(() => items.value.filter((it) => it.track === 'vfs_soft').length)
const nativeCount = computed(() => items.value.filter((it) => it.track === 'driver_native').length)

const trackOptions = computed<SegmentedOption[]>(() => [
  { value: 'all', label: '全部轨道', count: items.value.length },
  { value: 'vfs_soft', label: '通用软删除', count: softCount.value },
  { value: 'driver_native', label: '云盘原生', count: nativeCount.value }
])

const visibleItems = computed(() => {
  if (trackFilter.value === 'all') return items.value
  return items.value.filter((it) => it.track === trackFilter.value)
})

const selectedSet = computed(() => new Set(selectedIds.value))

const allVisibleSelected = computed(
  () =>
    visibleItems.value.length > 0 &&
    visibleItems.value.every((it) => selectedSet.value.has(it.id))
)

watch(
  () => props.open,
  (isOpen) => {
    if (isOpen) {
      confirmPurgeOpen.value = false
      void loadTrash()
    }
  },
  { immediate: true }
)

watch(accountFilter, () => {
  if (props.open) {
    selectedIds.value = []
    confirmPurgeOpen.value = false
    void loadTrash()
  }
})

function driveDisplayName(accountId: string): string {
  const matched = (props.drives ?? []).find((d) => d.id === accountId)
  if (matched) return matched.name || matched.driver_title || matched.driver
  return accountId || '未知网盘'
}

async function loadTrash() {
  loading.value = true
  errorText.value = ''
  try {
    const suffix = accountFilter.value
      ? `?account_id=${encodeURIComponent(accountFilter.value)}`
      : ''
    const res = await requestJSON<TrashListPayload>(`/api/trash${suffix}`)
    const rows = Array.isArray(res?.items) ? res.items : []
    items.value = rows
    if (typeof res?.allow_delete === 'boolean') {
      serverAllowDelete.value = res.allow_delete
    }
    const validIds = new Set(rows.map((r) => r.id))
    selectedIds.value = selectedIds.value.filter((id) => validIds.has(id))
  } catch (err) {
    items.value = []
    errorText.value = err instanceof Error ? err.message : '读取回收站列表失败'
  } finally {
    loading.value = false
  }
}

function toggleItem(id: string) {
  const next = new Set(selectedIds.value)
  if (next.has(id)) {
    next.delete(id)
  } else {
    next.add(id)
  }
  selectedIds.value = Array.from(next)
  confirmPurgeOpen.value = false
}

function toggleSelectAll() {
  if (allVisibleSelected.value) {
    const vis = new Set(visibleItems.value.map((it) => it.id))
    selectedIds.value = selectedIds.value.filter((id) => !vis.has(id))
  } else {
    const next = new Set(selectedIds.value)
    for (const it of visibleItems.value) {
      next.add(it.id)
    }
    selectedIds.value = Array.from(next)
  }
  confirmPurgeOpen.value = false
}

async function restoreIds(ids: string[]) {
  if (ids.length === 0 || busy.value) return
  busy.value = true
  try {
    const res = await p5Api.restoreTrash(ids, onConflict.value)
    emit('notify', 'success', `已成功原位还原 ${res.restored} 个项目`)
    emit('restored')
    selectedIds.value = selectedIds.value.filter((id) => !ids.includes(id))
    await loadTrash()
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '原位还原失败')
  } finally {
    busy.value = false
  }
}

function requestPurgeConfirm() {
  if (selectedIds.value.length === 0 || busy.value) return
  if (!effectiveAllowDelete.value) {
    emit('notify', 'warn', '彻底清空回收站属于不可逆操作，请先在设置页开启云端删除保护开关')
    return
  }
  confirmPurgeOpen.value = true
}

async function executePurgeSelected() {
  if (selectedIds.value.length === 0 || busy.value || !effectiveAllowDelete.value) return
  busy.value = true
  try {
    const ids = [...selectedIds.value]
    const res = await p5Api.purgeTrash(ids)
    confirmPurgeOpen.value = false
    selectedIds.value = []
    emit('notify', 'info', `已彻底清空 ${res.purged} 个回收站项目`)
    await loadTrash()
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '彻底清空失败')
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <RpSheet :open="open" title="双轨防误删回收站" @close="emit('close')">
    <div class="rp-trash">
      <div class="rp-trash__notice" role="note">
        <span>
          轨道 A 将删除项安全移至同盘隐藏目录（默认保留 30 天，加密区路径与文件名经保险箱密封、零明文落盘）；轨道 B 同步展示支持原生回收站的云盘条目。
        </span>
      </div>

      <div class="rp-trash__controls">
        <RpSegmented
          :model-value="trackFilter"
          :options="trackOptions"
          aria-label="切换回收站轨道视图"
          @update:model-value="
            (v) => {
              trackFilter = v as 'all' | 'vfs_soft' | 'driver_native'
              confirmPurgeOpen = false
            }
          "
        />

        <div class="rp-trash__filter-row">
          <select
            v-model="accountFilter"
            class="rp-select rp-trash__select"
            aria-label="按网盘筛选回收站条目"
          >
            <option value="">全部网盘</option>
            <option v-for="d in writableDrives" :key="d.id" :value="d.id">
              {{ d.name || d.driver_title || d.driver }}
            </option>
          </select>

          <button
            type="button"
            class="rp-btn rp-btn--ghost rp-btn--sm"
            :disabled="loading || busy"
            @click="loadTrash"
          >
            <RefreshCw :size="14" :stroke-width="1.5" :class="{ 'rp-trash__spin': loading }" />
            <span>刷新</span>
          </button>
        </div>
      </div>

      <div v-if="visibleItems.length > 0" class="rp-trash__toolbar">
        <label class="rp-trash__check-all">
          <input
            type="checkbox"
            :checked="allVisibleSelected"
            @change="toggleSelectAll"
          />
          <span>全选当前 ({{ selectedIds.length }}/{{ visibleItems.length }})</span>
        </label>

        <div class="rp-trash__toolbar-actions">
          <select
            v-model="onConflict"
            class="rp-select rp-trash__conflict-select"
            aria-label="还原同名冲突处理策略"
          >
            <option value="rename">冲突时自动重命名</option>
            <option value="overwrite">冲突时覆盖原文件</option>
            <option value="skip">冲突时跳过</option>
          </select>

          <button
            type="button"
            class="rp-btn rp-btn--primary rp-btn--sm"
            :disabled="selectedIds.length === 0 || busy"
            @click="restoreIds(selectedIds)"
          >
            <RotateCcw :size="14" :stroke-width="1.5" />
            <span>原位还原</span>
          </button>

          <button
            type="button"
            class="rp-btn rp-btn--danger-text rp-btn--sm"
            :disabled="selectedIds.length === 0 || !effectiveAllowDelete || busy"
            @click="requestPurgeConfirm"
          >
            <Trash2 :size="14" :stroke-width="1.5" />
            <span>彻底清空</span>
          </button>
        </div>
      </div>

      <div v-if="!effectiveAllowDelete" class="rp-trash__gate-hint" role="status">
        <ShieldAlert :size="15" :stroke-width="1.5" />
        <span>
          当前「云端删除保护开关」处于关闭状态：可随时原位还原，但彻底清空不可逆删除操作已被安全锁定。
        </span>
      </div>

      <div v-if="confirmPurgeOpen" class="rp-trash__confirm-box" role="alertdialog" aria-label="确认彻底清空回收站">
        <div class="rp-trash__confirm-text">
          <ShieldAlert :size="16" :stroke-width="1.5" />
          <span>
            确认永久删除选中的 {{ selectedIds.length }} 个回收站项目吗？物理删除后将无法恢复。
          </span>
        </div>
        <div class="rp-trash__confirm-btns">
          <button
            type="button"
            class="rp-btn rp-btn--ghost rp-btn--sm"
            :disabled="busy"
            @click="confirmPurgeOpen = false"
          >
            取消
          </button>
          <button
            type="button"
            class="rp-btn rp-btn--danger-solid rp-btn--sm"
            :disabled="busy"
            @click="executePurgeSelected"
          >
            确认彻底清空
          </button>
        </div>
      </div>

      <div v-if="errorText" class="rp-trash__error" role="alert">
        {{ errorText }}
      </div>

      <div v-else-if="loading && items.length === 0" class="rp-trash__empty">
        正在加载双轨回收站记录…
      </div>

      <div v-else-if="visibleItems.length === 0" class="rp-trash__empty">
        当前筛选条件下回收站为空。
      </div>

      <div v-else class="rp-trash__list">
        <article
          v-for="item in visibleItems"
          :key="item.id"
          class="rp-trash__row"
          :class="{ 'rp-trash__row--selected': selectedSet.has(item.id) }"
        >
          <input
            type="checkbox"
            class="rp-trash__checkbox"
            :checked="selectedSet.has(item.id)"
            :aria-label="`选择回收站条目 ${item.display_name || item.id}`"
            @change="toggleItem(item.id)"
          />

          <div class="rp-trash__icon" aria-hidden="true">
            <Folder v-if="item.is_dir" :size="18" :stroke-width="1.5" />
            <FileIcon v-else :size="18" :stroke-width="1.5" />
          </div>

          <div class="rp-trash__info">
            <div class="rp-trash__title-row">
              <span class="rp-trash__name">{{ item.display_name || item.id }}</span>
              <span
                class="rp-badge"
                :class="item.track === 'driver_native' ? 'rp-badge--neutral' : 'rp-badge--ok'"
              >
                {{ item.track === 'driver_native' ? '原生回收站' : '通用软删' }}
              </span>
              <span v-if="item.is_encrypted" class="rp-badge rp-badge--warn">
                <Lock :size="11" :stroke-width="1.5" />
                <span>{{ item.locked ? '锁定密文' : '加密区隔离' }}</span>
              </span>
            </div>

            <div class="rp-trash__meta rp-tabular">
              <span>{{ driveDisplayName(item.account_id) }}</span>
              <span>·</span>
              <span>{{ item.is_dir ? '文件夹' : formatByteSize(item.size_bytes) }}</span>
              <span>·</span>
              <span>删除于 {{ formatTimestampSec(item.deleted_at) }}</span>
              <span v-if="item.expires_at > 0">· 到期 {{ formatTimestampSec(item.expires_at) }}</span>
            </div>

            <div class="rp-trash__orig">
              原路径：{{ item.locked ? '需解锁主保险箱后查看' : item.orig_vfs_path || '--' }}
            </div>
          </div>

          <button
            type="button"
            class="rp-btn rp-btn--secondary rp-btn--sm rp-trash__row-restore"
            :disabled="busy || Boolean(item.locked)"
            @click="restoreIds([item.id])"
          >
            <RotateCcw :size="13" :stroke-width="1.5" />
            <span>原位还原</span>
          </button>
        </article>
      </div>
    </div>

    <template #footer>
      <button type="button" class="rp-btn rp-btn--ghost" @click="emit('close')">
        关闭
      </button>
    </template>
  </RpSheet>
</template>

<style scoped>
.rp-trash {
  display: flex;
  flex-direction: column;
  gap: var(--space-3);
}

.rp-trash__notice {
  padding: var(--space-2) var(--space-3);
  border-radius: var(--radius-sm);
  border: 1px solid var(--color-separator);
  background-color: var(--color-bg-secondary);
  color: var(--color-label-secondary);
  font-size: var(--text-caption);
  line-height: 1.5;
}

.rp-trash__controls {
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
}

.rp-trash__filter-row {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--space-2);
}

.rp-trash__select {
  flex: 1 1 12rem;
  min-height: 2.25rem;
  font-size: var(--text-footnote);
}

.rp-trash__toolbar {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-2);
  padding: var(--space-2) var(--space-3);
  border-radius: var(--radius-sm);
  background-color: var(--color-bg-secondary);
  border: 1px solid var(--color-separator);
}

.rp-trash__check-all {
  display: inline-flex;
  align-items: center;
  gap: var(--space-2);
  font-size: var(--text-footnote);
  font-weight: 600;
  color: var(--color-label-primary);
  cursor: pointer;
}

.rp-trash__toolbar-actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--space-2);
}

.rp-trash__conflict-select {
  width: auto;
  min-height: 2rem;
  font-size: var(--text-footnote);
}

.rp-trash__gate-hint {
  display: flex;
  align-items: flex-start;
  gap: var(--space-2);
  padding: var(--space-2) var(--space-3);
  border-radius: var(--radius-sm);
  background-color: var(--color-orange-tint);
  color: var(--color-orange-text);
  font-size: var(--text-caption);
  line-height: 1.45;
}

.rp-trash__confirm-box {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-2);
  padding: var(--space-3);
  border-radius: var(--radius-sm);
  background-color: var(--color-red-tint);
  border: 1px solid var(--color-red);
}

.rp-trash__confirm-text {
  display: flex;
  align-items: center;
  gap: var(--space-2);
  color: var(--color-red-text);
  font-size: var(--text-footnote);
  font-weight: 600;
}

.rp-trash__confirm-btns {
  display: flex;
  align-items: center;
  gap: var(--space-2);
}

.rp-trash__error {
  padding: var(--space-3);
  border-radius: var(--radius-sm);
  background-color: var(--color-red-tint);
  color: var(--color-red-text);
  font-size: var(--text-footnote);
}

.rp-trash__empty {
  padding: var(--space-6) var(--space-3);
  text-align: center;
  color: var(--color-label-secondary);
  font-size: var(--text-footnote);
}

.rp-trash__list {
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
  max-height: 24rem;
  overflow-y: auto;
}

.rp-trash__row {
  display: flex;
  align-items: center;
  gap: var(--space-3);
  padding: var(--space-2) var(--space-3);
  border-radius: var(--radius-sm);
  border: 1px solid var(--color-separator);
  background-color: var(--color-bg-tertiary);
}

.rp-trash__row--selected {
  border-color: var(--color-accent);
  background-color: var(--color-bg-active);
}

.rp-trash__checkbox {
  flex-shrink: 0;
  width: 1.125rem;
  height: 1.125rem;
  cursor: pointer;
}

.rp-trash__icon {
  flex-shrink: 0;
  color: var(--color-accent-text);
}

.rp-trash__info {
  flex: 1 1 auto;
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: 0.2rem;
}

.rp-trash__title-row {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--space-2);
}

.rp-trash__name {
  font-size: var(--text-subheadline);
  font-weight: 600;
  color: var(--color-label-primary);
  word-break: break-word;
}

.rp-trash__meta {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--space-1);
  font-size: var(--text-caption);
  color: var(--color-label-secondary);
}

.rp-trash__orig {
  font-family: var(--font-mono);
  font-size: var(--text-caption);
  color: var(--color-label-secondary);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.rp-trash__row-restore {
  flex-shrink: 0;
}

.rp-trash__spin {
  animation: rp-trash-rotate 1s linear infinite;
}

@keyframes rp-trash-rotate {
  from {
    transform: rotate(0deg);
  }
  to {
    transform: rotate(360deg);
  }
}

@media (max-width: 767px) {
  .rp-trash__row {
    flex-wrap: wrap;
  }

  .rp-trash__row-restore {
    width: 100%;
  }
}
</style>
