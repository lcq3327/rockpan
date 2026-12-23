<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import { Database, File, Folder, Lock, RefreshCw, Search, ShieldAlert, X } from 'lucide-vue-next'
import {
  api,
  formatByteSize,
  type SearchHitDTO,
  type SearchIndexStatusDTO,
  type SearchScope,
  type SearchSortBy,
  type SearchSourceStatusDTO
} from '../api/client'

const props = withDefaults(
  defineProps<{
    activeDriveId: string
    activeDriveName: string
    currentPath: string
    filterQuery: string
    cryptEnabled?: boolean
    inCryptScope?: boolean
    compact?: boolean
    mobile?: boolean
  }>(),
  {
    cryptEnabled: false,
    inCryptScope: false,
    compact: false,
    mobile: false
  }
)

const emit = defineEmits<{
  'update:filterQuery': [value: string]
  jump: [hit: SearchHitDTO]
  notify: [tone: 'info' | 'success' | 'warn' | 'error', msg: string]
}>()

const scope = ref<SearchScope>('all')
const queryText = ref(props.filterQuery)
const filterCategory = ref('')
const filterSizePreset = ref<'' | '10m' | '100m' | '1g'>('')
const filterTimePreset = ref<'' | '7d' | '30d' | '365d'>('')
const sortBy = ref<SearchSortBy>('mtime')
const indexStatus = ref<SearchIndexStatusDTO | null>(null)
const togglingIndex = ref(false)
const searching = ref(false)
const reindexing = ref(false)
const errorText = ref('')
const popoverOpen = ref(false)
const hits = ref<SearchHitDTO[]>([])
const sources = ref<SearchSourceStatusDTO[]>([])

const hasActiveFilters = computed(
  () =>
    Boolean(filterCategory.value) ||
    Boolean(filterSizePreset.value) ||
    Boolean(filterTimePreset.value) ||
    sortBy.value !== 'mtime'
)

const rootEl = ref<HTMLElement | null>(null)
const inputEl = ref<HTMLInputElement | null>(null)

let debounceTimer: ReturnType<typeof setTimeout> | null = null
let activeSeq = 0

const isRemoteScope = computed(() => !props.activeDriveId || scope.value === 'drive' || scope.value === 'all')

const showPrivacyBanner = computed(() => {
  if (props.inCryptScope || props.cryptEnabled) return true
  return sources.value.some((s) => s.skipped)
})

const placeholderText = computed(() => {
  const hint = props.mobile ? '' : ' (Ctrl+F)'
  if (!props.activeDriveId || scope.value === 'all') return `搜索全部已添加网盘${hint}`
  if (scope.value === 'drive') return `搜索「${props.activeDriveName || '当前网盘'}」${hint}`
  return `筛选当前目录${hint}`
})

watch(
  () => props.activeDriveId,
  (id) => {
    if (!id && scope.value !== 'all') {
      scope.value = 'all'
    }
  }
)

watch(
  () => props.filterQuery,
  (val) => {
    if (scope.value === 'dir' && val !== queryText.value) {
      queryText.value = val
    }
  }
)

watch(scope, (nextScope) => {
  errorText.value = ''
  if (nextScope === 'dir') {
    popoverOpen.value = false
    hits.value = []
    sources.value = []
    emit('update:filterQuery', queryText.value)
    return
  }
  emit('update:filterQuery', '')
  if (queryText.value.trim() || hasActiveFilters.value) {
    void executeRemoteSearch(true)
  } else {
    popoverOpen.value = true
    void refreshIndexStatus()
  }
})

watch([() => props.activeDriveId, () => props.currentPath], () => {
  if (scope.value === 'dir') return
  if (popoverOpen.value && (queryText.value.trim() || hasActiveFilters.value)) {
    scheduleRemoteSearch()
  }
})

watch(popoverOpen, (open) => {
  if (open) {
    void refreshIndexStatus()
  }
})

async function refreshIndexStatus() {
  try {
    indexStatus.value = await api.getSearchIndexStatus()
  } catch {
    // 静默忽略后台索引状态读取失败，不影响实时检索
  }
}

async function handleToggleAutoIndex() {
  if (togglingIndex.value) return
  togglingIndex.value = true
  const nextEnabled = !(indexStatus.value?.config?.enabled ?? true)
  try {
    indexStatus.value = await api.updateSearchIndexConfig({ enabled: nextEnabled })
    emit(
      'notify',
      'info',
      nextEnabled ? '已开启空闲增量索引（仅针对明文网盘目录）' : '已暂停后台空闲增量索引'
    )
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '更新自动索引配置失败')
  } finally {
    togglingIndex.value = false
  }
}

function resetFilters() {
  filterCategory.value = ''
  filterSizePreset.value = ''
  filterTimePreset.value = ''
  sortBy.value = 'mtime'
  if (queryText.value.trim()) {
    void executeRemoteSearch(true)
  } else {
    hits.value = []
    sources.value = []
    errorText.value = ''
  }
}

function handleFilterChanged() {
  if (isRemoteScope.value) {
    if (queryText.value.trim() || hasActiveFilters.value) {
      void executeRemoteSearch(true)
    } else {
      hits.value = []
      sources.value = []
    }
  }
}

function sourceLabel(src: string): string {
  switch (src) {
    case 'native':
      return '原生搜索'
    case 'index':
      return '本地索引'
    case 'cache':
      return '目录缓存'
    default:
      return src || '索引'
  }
}

function sourceStatusText(st: SearchSourceStatusDTO): string {
  if (st.skipped) {
    if (st.reason === 'vault_locked') return '未解锁已跳过'
    if (st.reason === 'encrypted_vault') return '私密保险箱已隔离'
    if (st.reason === 'need_relogin') return '授权失效已跳过'
    if (st.reason === 'account_disabled') return '账号已停用'
    return st.reason ? '暂不可用已跳过' : '已跳过'
  }
  if (st.degraded) {
    return `${sourceLabel(st.source)}降级`
  }
  return sourceLabel(st.source)
}

function handleInput() {
  if (scope.value === 'dir') {
    emit('update:filterQuery', queryText.value)
    return
  }
  scheduleRemoteSearch()
}

function scheduleRemoteSearch() {
  if (debounceTimer) {
    clearTimeout(debounceTimer)
    debounceTimer = null
  }
  const q = queryText.value.trim()
  if (!q && !hasActiveFilters.value) {
    hits.value = []
    sources.value = []
    errorText.value = ''
    return
  }
  debounceTimer = setTimeout(() => {
    void executeRemoteSearch(true)
  }, 260)
}

function resolveFilterBounds(): { min_size?: number; modified_after?: number } {
  let min_size: number | undefined
  if (filterSizePreset.value === '10m') min_size = 10 * 1024 * 1024
  else if (filterSizePreset.value === '100m') min_size = 100 * 1024 * 1024
  else if (filterSizePreset.value === '1g') min_size = 1024 * 1024 * 1024

  let modified_after: number | undefined
  const nowSec = Math.floor(Date.now() / 1000)
  if (filterTimePreset.value === '7d') modified_after = nowSec - 7 * 86400
  else if (filterTimePreset.value === '30d') modified_after = nowSec - 30 * 86400
  else if (filterTimePreset.value === '365d') modified_after = nowSec - 365 * 86400

  return { min_size, modified_after }
}

async function executeRemoteSearch(openAfter = true) {
  if (!isRemoteScope.value) return
  const q = queryText.value.trim()
  if (!q && !hasActiveFilters.value) {
    hits.value = []
    sources.value = []
    errorText.value = ''
    return
  }
  const seq = ++activeSeq
  searching.value = true
  errorText.value = ''
  if (openAfter) popoverOpen.value = true
  try {
    const bounds = resolveFilterBounds()
    const res = await api.searchFiles({
      q,
      scope: scope.value,
      drive_id: scope.value === 'drive' ? props.activeDriveId : undefined,
      path: scope.value === 'drive' ? props.currentPath : undefined,
      category: filterCategory.value || undefined,
      min_size: bounds.min_size,
      modified_after: bounds.modified_after,
      sort_by: sortBy.value,
      limit: 80
    })
    if (seq !== activeSeq) return
    hits.value = Array.isArray(res?.hits) ? res.hits : []
    sources.value = Array.isArray(res?.sources) ? res.sources : []
  } catch (err) {
    if (seq !== activeSeq) return
    hits.value = []
    sources.value = []
    errorText.value = err instanceof Error ? err.message : '搜索请求失败'
  } finally {
    if (seq === activeSeq) {
      searching.value = false
    }
  }
}

async function handleReindex() {
  if (reindexing.value) return
  reindexing.value = true
  try {
    const res = await api.reindexSearch(
      scope.value === 'drive' && props.activeDriveId
        ? { drive_id: props.activeDriveId }
        : {}
    )
    const count = typeof res?.indexed_count === 'number' ? res.indexed_count : 0
    const skipped = typeof res?.skipped_vaults === 'number' ? res.skipped_vaults : 0
    emit(
      'notify',
      'success',
      `索引更新完成：已索引 ${count} 项，已硬隔离跳过 ${skipped} 处密区`
    )
    if (queryText.value.trim() && isRemoteScope.value) {
      void executeRemoteSearch(true)
    }
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '重建搜索索引失败')
  } finally {
    reindexing.value = false
  }
}

function handleClear() {
  queryText.value = ''
  hits.value = []
  sources.value = []
  errorText.value = ''
  if (scope.value === 'dir') {
    emit('update:filterQuery', '')
  } else {
    popoverOpen.value = false
  }
  inputEl.value?.focus()
}

function handleHitClick(hit: SearchHitDTO) {
  popoverOpen.value = false
  emit('jump', hit)
}

function handleFocus() {
  if (isRemoteScope.value) {
    popoverOpen.value = true
    if (queryText.value.trim() || hasActiveFilters.value) {
      scheduleRemoteSearch()
    }
  }
}

function handleEnter() {
  if (scope.value === 'dir') return
  if (debounceTimer) {
    clearTimeout(debounceTimer)
    debounceTimer = null
  }
  void executeRemoteSearch(true)
}

function handleDocumentMouseDown(ev: MouseEvent) {
  if (!popoverOpen.value) return
  const target = ev.target as Node | null
  if (target && rootEl.value && !rootEl.value.contains(target)) {
    popoverOpen.value = false
  }
}

function focus() {
  inputEl.value?.focus()
  inputEl.value?.select()
}

function closePopover(): boolean {
  if (!popoverOpen.value) return false
  popoverOpen.value = false
  return true
}

defineExpose({ focus, closePopover })

onMounted(() => document.addEventListener('mousedown', handleDocumentMouseDown))
onUnmounted(() => {
  document.removeEventListener('mousedown', handleDocumentMouseDown)
  if (debounceTimer) clearTimeout(debounceTimer)
})
</script>

<template>
  <div ref="rootEl" class="rp-gsb" :class="{ 'rp-gsb--compact': compact, 'rp-gsb--mobile': mobile }">
    <div class="rp-gsb__bar">
      <select v-model="scope" class="rp-select rp-gsb__scope" aria-label="搜索范围">
        <option value="all">全部网盘</option>
        <option v-if="activeDriveId" value="drive">当前网盘</option>
        <option v-if="activeDriveId" value="dir">当前目录</option>
      </select>

      <div class="rp-gsb__input-wrap">
        <Search :size="15" :stroke-width="1.6" class="rp-gsb__icon" aria-hidden="true" />
        <input
          ref="inputEl"
          v-model="queryText"
          type="search"
          class="rp-gsb__input"
          :placeholder="placeholderText"
          aria-label="搜索文件关键词"
          @input="handleInput"
          @focus="handleFocus"
          @keydown.enter.prevent="handleEnter"
          @keydown.escape="popoverOpen = false"
        />
        <button
          v-if="queryText"
          type="button"
          class="rp-gsb__clear"
          aria-label="清除搜索关键词"
          @click="handleClear"
        >
          <X :size="14" :stroke-width="1.6" />
        </button>
      </div>
    </div>

    <div
      v-if="isRemoteScope && popoverOpen"
      class="rp-gsb__popover"
      role="region"
      aria-label="跨盘聚合搜索结果"
    >
      <div class="rp-gsb__pop-head">
        <span class="rp-gsb__pop-title">
          {{ searching ? '正在并发检索网盘…' : `匹配 ${hits.length} 条结果` }}
        </span>
        <div class="rp-gsb__head-actions">
          <button
            v-if="indexStatus"
            type="button"
            class="rp-btn rp-btn--ghost rp-gsb__reindex-btn"
            :disabled="togglingIndex"
            :title="`累计已索引 ${indexStatus.total_indexed} 项，点击切换后台空闲增量索引`"
            @click="handleToggleAutoIndex"
          >
            <span>
              {{
                indexStatus.config?.enabled
                  ? `自动索引:开 (${indexStatus.total_indexed})`
                  : '自动索引:关'
              }}
            </span>
          </button>
          <button
            type="button"
            class="rp-btn rp-btn--ghost rp-gsb__reindex-btn"
            :disabled="reindexing"
            @click="handleReindex"
          >
            <Database :size="14" :stroke-width="1.6" />
            <span>{{ reindexing ? '索引构建中…' : '更新本地索引' }}</span>
          </button>
        </div>
      </div>

      <div class="rp-gsb__filters" role="group" aria-label="高级多维筛选与排序">
        <select
          v-model="filterCategory"
          class="rp-select rp-gsb__filter-select"
          aria-label="按类型筛选"
          @change="handleFilterChanged"
        >
          <option value="">全部类型</option>
          <option value="video">视频</option>
          <option value="image">图片</option>
          <option value="doc">文档</option>
          <option value="audio">音频</option>
          <option value="archive">压缩包</option>
          <option value="folder">文件夹</option>
        </select>

        <select
          v-model="filterSizePreset"
          class="rp-select rp-gsb__filter-select"
          aria-label="按体积筛选"
          @change="handleFilterChanged"
        >
          <option value="">任意大小</option>
          <option value="10m">≥ 10 MiB</option>
          <option value="100m">≥ 100 MiB</option>
          <option value="1g">≥ 1 GiB</option>
        </select>

        <select
          v-model="filterTimePreset"
          class="rp-select rp-gsb__filter-select"
          aria-label="按时间筛选"
          @change="handleFilterChanged"
        >
          <option value="">不限时间</option>
          <option value="7d">近 7 天</option>
          <option value="30d">近 30 天</option>
          <option value="365d">近一年</option>
        </select>

        <select
          v-model="sortBy"
          class="rp-select rp-gsb__filter-select"
          aria-label="排序方式"
          @change="handleFilterChanged"
        >
          <option value="mtime">最新修改</option>
          <option value="size">体积优先</option>
          <option value="name">名称排序</option>
        </select>

        <button
          v-if="hasActiveFilters"
          type="button"
          class="rp-btn rp-btn--ghost rp-gsb__filter-reset"
          @click="resetFilters"
        >
          重置
        </button>
      </div>

      <div v-if="showPrivacyBanner" class="rp-gsb__privacy-note" role="status">
        <Lock :size="14" :stroke-width="1.6" class="rp-gsb__privacy-icon" />
        <span>私密保险箱加密区受隐私硬隔离保护，密区内容绝不写入本地搜索索引。</span>
      </div>

      <div v-if="sources.length > 0" class="rp-gsb__sources">
        <span
          v-for="st in sources"
          :key="`${st.drive_id}-${st.source}`"
          class="rp-gsb__src-pill"
          :class="{
            'rp-gsb__src-pill--warn': st.degraded,
            'rp-gsb__src-pill--skip': st.skipped
          }"
          :title="st.reason || sourceStatusText(st)"
        >
          {{ st.drive_name }} · {{ sourceStatusText(st) }}
        </span>
      </div>

      <div v-if="errorText" class="rp-gsb__error" role="alert">
        <ShieldAlert :size="15" :stroke-width="1.6" />
        <span>{{ errorText }}</span>
      </div>

      <div v-else-if="!queryText.trim() && !hasActiveFilters" class="rp-gsb__empty">
        输入关键词或直接选择上方类型 / 体积 / 时间条件，在{{ scope === 'all' ? '全部已配置网盘' : '当前网盘' }}聚合筛选。
      </div>

      <div v-else-if="searching && hits.length === 0" class="rp-gsb__empty">
        <RefreshCw :size="15" :stroke-width="1.6" class="rp-gsb__spin" />
        <span>正在请求原生检索与安全本地索引…</span>
      </div>

      <div v-else-if="hits.length === 0" class="rp-gsb__empty">
        未找到匹配「{{ queryText.trim() }}」的明文文件或目录。若网盘不支持原生搜索，可点击右上角「更新本地索引」加速检索。
      </div>

      <div v-else class="rp-gsb__list">
        <button
          v-for="hit in hits"
          :key="`${hit.drive_id}::${hit.path}`"
          type="button"
          class="rp-gsb__hit"
          @click="handleHitClick(hit)"
        >
          <span class="rp-gsb__hit-icon" aria-hidden="true">
            <Folder v-if="hit.is_dir" :size="16" :stroke-width="1.6" />
            <File v-else :size="16" :stroke-width="1.6" />
          </span>
          <span class="rp-gsb__hit-main">
            <span class="rp-gsb__hit-name">{{ hit.name }}</span>
            <span class="rp-gsb__hit-path">{{ hit.drive_name }} · {{ hit.path }}</span>
          </span>
          <span class="rp-gsb__hit-meta">
            <span class="rp-gsb__hit-src">{{ sourceLabel(hit.source) }}</span>
            <span class="rp-gsb__hit-size rp-tabular">
              {{ hit.is_dir ? '文件夹' : formatByteSize(hit.size) }}
            </span>
          </span>
        </button>
      </div>
    </div>
  </div>
</template>

<style scoped>
.rp-gsb {
  position: relative;
  display: flex;
  flex-direction: column;
  flex-shrink: 0;
}

.rp-gsb__bar {
  display: flex;
  align-items: center;
  gap: var(--space-1);
}

.rp-gsb__scope {
  width: auto;
  min-height: 2.125rem;
  max-width: 6.75rem;
  font-size: var(--text-footnote);
}

.rp-gsb__input-wrap {
  position: relative;
  display: flex;
  align-items: center;
  width: 14.5rem;
  min-width: 11rem;
}

.rp-gsb__icon {
  position: absolute;
  left: var(--space-2);
  color: var(--color-label-secondary);
  pointer-events: none;
}

.rp-gsb__input {
  width: 100%;
  min-height: 2.125rem;
  padding: var(--space-1) 2rem var(--space-1) 1.85rem;
  border-radius: var(--radius-sm);
  border: 1px solid var(--color-separator);
  background-color: var(--color-bg-tertiary);
  color: var(--color-label-primary);
  font-size: var(--text-footnote);
  box-shadow: var(--shadow-xs);
}

.rp-gsb--compact {
  flex: 1 1 100%;
  order: 2;
  width: 100%;
}

.rp-gsb--compact .rp-gsb__input-wrap {
  width: auto;
  min-width: 0;
  flex: 1;
}

.rp-gsb--compact .rp-gsb__popover {
  width: min(30rem, 100%);
  right: 0;
}

.rp-gsb--mobile {
  width: 100%;
}

.rp-gsb--mobile .rp-gsb__bar {
  gap: var(--space-2);
}

.rp-gsb--mobile .rp-gsb__scope {
  min-height: 2.375rem;
  max-width: 6.25rem;
  border-radius: var(--radius-md);
  border-color: transparent;
  background-color: var(--color-bg-subtle);
  box-shadow: none;
  font-size: var(--text-subheadline);
  font-weight: 500;
  color: var(--color-label-primary);
  padding: 0 var(--space-2);
}

.rp-gsb--mobile .rp-gsb__input-wrap {
  width: auto;
  min-width: 0;
  flex: 1;
}

.rp-gsb--mobile .rp-gsb__input {
  min-height: 2.375rem;
  border-radius: var(--radius-md);
  border-color: transparent;
  background-color: var(--color-bg-subtle);
  box-shadow: none;
  font-size: var(--text-callout);
  padding: var(--space-1) 2.25rem var(--space-1) 2.125rem;
}

.rp-gsb--mobile .rp-gsb__input:focus-visible {
  border-color: var(--color-focus);
  outline: 2px solid var(--color-focus);
  outline-offset: -1px;
}

.rp-gsb--mobile .rp-gsb__clear {
  min-width: 2rem;
  min-height: 2rem;
}

.rp-gsb--mobile .rp-gsb__popover {
  left: 0;
  right: 0;
  width: 100%;
  max-height: 60dvh;
}

@media (max-width: 767px) {
  .rp-gsb {
    width: 100%;
  }
  .rp-gsb__input-wrap {
    width: auto;
    min-width: 0;
    flex: 1;
  }
}

.rp-gsb__clear {
  position: absolute;
  right: var(--space-1);
  border: none;
  background: transparent;
  color: var(--color-label-secondary);
  cursor: pointer;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  padding: var(--space-1);
}

.rp-gsb__popover {
  position: absolute;
  top: calc(100% + var(--space-2));
  right: 0;
  z-index: 40;
  width: min(36rem, 90vw);
  max-height: 70vh;
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
  padding: var(--space-3);
  border-radius: var(--radius-lg);
  border: 1px solid var(--color-separator);
  background-color: var(--color-bg-elevated);
  box-shadow: var(--shadow-elevated);
  overflow: hidden;
}

.rp-gsb__pop-head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-2);
}

.rp-gsb__head-actions {
  display: inline-flex;
  align-items: center;
  gap: var(--space-1);
}

.rp-gsb__filters {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--space-1);
}

.rp-gsb__filter-select {
  width: auto;
  min-width: 0;
  min-height: 2rem;
  font-size: var(--text-caption);
  padding: 0 var(--space-2);
}

.rp-gsb__filter-reset {
  min-height: 2rem;
  padding: 0 var(--space-2);
  font-size: var(--text-caption);
}

.rp-gsb__pop-title {
  font-size: var(--text-footnote);
  font-weight: 600;
  color: var(--color-label-primary);
}

.rp-gsb__reindex-btn {
  min-height: 2rem;
  padding: 0 var(--space-2);
  font-size: var(--text-footnote);
}

.rp-gsb__privacy-note {
  display: flex;
  align-items: center;
  gap: var(--space-2);
  padding: var(--space-2) var(--space-3);
  border-radius: var(--radius-sm);
  background-color: var(--color-orange-tint);
  color: var(--color-orange-text);
  font-size: var(--text-caption);
  font-weight: 500;
}

.rp-gsb__privacy-icon {
  flex-shrink: 0;
}

.rp-gsb__sources {
  display: flex;
  flex-wrap: wrap;
  gap: var(--space-1);
}

.rp-gsb__src-pill {
  padding: 0.125rem var(--space-2);
  border-radius: var(--radius-pill);
  border: 1px solid var(--color-separator);
  background-color: var(--color-bg-secondary);
  color: var(--color-label-secondary-high);
  font-size: var(--text-caption);
}

.rp-gsb__src-pill--warn {
  background-color: var(--color-orange-tint);
  color: var(--color-orange-text);
  border-color: var(--color-orange);
}

.rp-gsb__src-pill--skip {
  background-color: var(--color-red-tint);
  color: var(--color-red-text);
  border-color: var(--color-red);
}

.rp-gsb__error {
  display: flex;
  align-items: center;
  gap: var(--space-2);
  padding: var(--space-2) var(--space-3);
  border-radius: var(--radius-sm);
  background-color: var(--color-red-tint);
  color: var(--color-red-text);
  font-size: var(--text-footnote);
}

.rp-gsb__empty {
  display: flex;
  align-items: center;
  justify-content: center;
  gap: var(--space-2);
  padding: var(--space-4) var(--space-3);
  text-align: center;
  color: var(--color-label-secondary);
  font-size: var(--text-footnote);
}

.rp-gsb__list {
  display: flex;
  flex-direction: column;
  gap: var(--space-1);
  overflow-y: auto;
  max-height: 24rem;
}

.rp-gsb__hit {
  display: flex;
  align-items: center;
  gap: var(--space-2);
  width: 100%;
  padding: var(--space-2) var(--space-3);
  border-radius: var(--radius-sm);
  border: 1px solid transparent;
  background-color: var(--color-bg-secondary);
  color: var(--color-label-primary);
  text-align: left;
  cursor: pointer;
}

.rp-gsb__hit:hover,
.rp-gsb__hit:focus-visible {
  border-color: var(--color-accent);
  background-color: var(--color-bg-active);
}

.rp-gsb__hit-icon {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  color: var(--color-accent-text);
  flex-shrink: 0;
}

.rp-gsb__hit-main {
  flex: 1;
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: 0.125rem;
}

.rp-gsb__hit-name {
  font-size: var(--text-body);
  font-weight: 500;
  color: var(--color-label-primary);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.rp-gsb__hit-path {
  font-size: var(--text-caption);
  color: var(--color-label-secondary-high);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.rp-gsb__hit-meta {
  display: flex;
  flex-direction: column;
  align-items: flex-end;
  gap: 0.125rem;
  flex-shrink: 0;
}

.rp-gsb__hit-src {
  font-size: var(--text-caption);
  color: var(--color-accent-text);
}

.rp-gsb__hit-size {
  font-size: var(--text-caption);
  color: var(--color-label-secondary);
}

.rp-gsb__spin {
  animation: rp-gsb-rotate 1s linear infinite;
}

@keyframes rp-gsb-rotate {
  from {
    transform: rotate(0deg);
  }
  to {
    transform: rotate(360deg);
  }
}
</style>
