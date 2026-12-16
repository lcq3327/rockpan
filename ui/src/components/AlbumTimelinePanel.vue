<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, ref, watch } from 'vue'
import { Calendar, Check, Image as ImageIcon, Loader2, RefreshCw, ShieldCheck } from 'lucide-vue-next'
import { formatByteSize, type DriveFileEntryDTO } from '../api/client'
import { p5Api, type AlbumTimelineGroupDTO } from '../api/p5'
import { isAlbumImageEntry } from '../utils/mediaPrefs'
import {
  getCachedThumbURL,
  isThumbCandidate,
  requestThumbURL,
  thumbCacheKey
} from '../utils/thumbCache'

type TimelineItem = AlbumTimelineGroupDTO['items'][number]

const props = withDefaults(
  defineProps<{
    driveId: string
    currentPath?: string
    entries?: DriveFileEntryDTO[]
    selectedPaths?: string[]
  }>(),
  {
    currentPath: '/',
    entries: () => [],
    selectedPaths: () => []
  }
)

const emit = defineEmits<{
  preview: [entry: DriveFileEntryDTO]
  select: [entry: DriveFileEntryDTO]
}>()

const loading = ref(false)
const errorMessage = ref('')
const groups = ref<AlbumTimelineGroupDTO[]>([])
const encryptedIsolated = ref(false)
const thumbMap = ref<Record<string, string>>({})
const panelEl = ref<HTMLElement | null>(null)

let loadSeq = 0
let mountedActive = true
let observer: IntersectionObserver | null = null
const itemByPath = new Map<string, TimelineItem>()

const selectedSet = computed(() => new Set(props.selectedPaths))
const totalPhotoCount = computed(() =>
  groups.value.reduce((acc, g) => acc + g.items.length, 0)
)

function toDriveEntry(item: TimelineItem): DriveFileEntryDTO {
  return {
    name: item.name,
    path: item.path,
    size: item.size,
    mod_time: item.mtime || item.taken_at || 0,
    is_dir: false,
    category: 'image',
    in_crypt_scope: false
  }
}

function buildFallbackTimelineFromEntries(entries: DriveFileEntryDTO[]): {
  groups: AlbumTimelineGroupDTO[]
  encryptedIsolated: boolean
} {
  let hasCrypt = false
  const groupMap = new Map<string, AlbumTimelineGroupDTO>()

  for (const ent of entries) {
    if (ent.in_crypt_scope) {
      hasCrypt = true
      continue
    }
    if (!isAlbumImageEntry(ent)) continue

    const ts = ent.mod_time > 0 ? ent.mod_time : 0
    let dateKey = 'unknown'
    let label = '未知日期'
    if (ts > 0) {
      const dt = new Date(ts * 1000)
      const y = dt.getFullYear()
      const m = String(dt.getMonth() + 1).padStart(2, '0')
      const d = String(dt.getDate()).padStart(2, '0')
      dateKey = `${y}-${m}-${d}`
      label = `${y}年${dt.getMonth() + 1}月${dt.getDate()}日`
    }

    let grp = groupMap.get(dateKey)
    if (!grp) {
      grp = { date_key: dateKey, label, items: [] }
      groupMap.set(dateKey, grp)
    }
    grp.items.push({
      path: ent.path,
      name: ent.name,
      size: ent.size,
      mtime: ent.mod_time
    })
  }

  const out = Array.from(groupMap.values())
  for (const grp of out) {
    grp.items.sort((a, b) => {
      if (a.mtime !== b.mtime) return b.mtime - a.mtime
      return a.name.localeCompare(b.name, 'zh-CN', { numeric: true })
    })
  }
  out.sort((a, b) => {
    if (a.date_key === 'unknown') return 1
    if (b.date_key === 'unknown') return -1
    return b.date_key.localeCompare(a.date_key)
  })
  return { groups: out, encryptedIsolated: hasCrypt }
}

function requestItemThumb(item: TimelineItem) {
  if (!props.driveId) return
  const ent = toDriveEntry(item)
  if (!isThumbCandidate(ent)) return
  const key = thumbCacheKey(props.driveId, ent)
  const hit = thumbMap.value[key] || getCachedThumbURL(props.driveId, ent)
  if (hit) {
    if (!thumbMap.value[key]) {
      thumbMap.value = { ...thumbMap.value, [key]: hit }
    }
    return
  }
  void requestThumbURL(props.driveId, ent, 256).then((url) => {
    if (!mountedActive || !url) return
    if (thumbMap.value[key] !== url) {
      thumbMap.value = { ...thumbMap.value, [key]: url }
    }
  })
}

function thumbUrlFor(item: TimelineItem): string {
  if (!props.driveId) return ''
  const ent = toDriveEntry(item)
  const key = thumbCacheKey(props.driveId, ent)
  return thumbMap.value[key] || getCachedThumbURL(props.driveId, ent)
}

function setupIntersectionObserver() {
  observer?.disconnect()
  observer = null
  itemByPath.clear()
  for (const grp of groups.value) {
    for (const it of grp.items) {
      itemByPath.set(it.path, it)
    }
  }

  const root = panelEl.value
  if (!root) return
  const cards = root.querySelectorAll<HTMLElement>('[data-album-path]')
  if (typeof IntersectionObserver === 'undefined') {
    for (const grp of groups.value) {
      for (const it of grp.items.slice(0, 24)) {
        requestItemThumb(it)
      }
    }
    return
  }

  observer = new IntersectionObserver(
    (entries) => {
      for (const entry of entries) {
        if (!entry.isIntersecting) continue
        const target = entry.target as HTMLElement
        const p = target.dataset.albumPath
        if (!p) continue
        const item = itemByPath.get(p)
        if (item) {
          requestItemThumb(item)
        }
        observer?.unobserve(target)
      }
    },
    { root, rootMargin: '180px' }
  )

  cards.forEach((el) => observer?.observe(el))
}

async function fetchTimeline() {
  if (!props.driveId) {
    groups.value = []
    encryptedIsolated.value = false
    return
  }
  const seq = ++loadSeq
  loading.value = true
  errorMessage.value = ''

  try {
    const res = await p5Api.getAlbumTimeline(props.driveId, props.currentPath || '/')
    if (seq !== loadSeq) return
    if (res && Array.isArray(res.groups)) {
      groups.value = res.groups
      encryptedIsolated.value = Boolean(res.encrypted_isolated)
    } else {
      const fb = buildFallbackTimelineFromEntries(props.entries)
      groups.value = fb.groups
      encryptedIsolated.value = fb.encryptedIsolated
    }
  } catch (err) {
    if (seq !== loadSeq) return
    const fb = buildFallbackTimelineFromEntries(props.entries)
    if (fb.groups.length > 0 || fb.encryptedIsolated) {
      groups.value = fb.groups
      encryptedIsolated.value = fb.encryptedIsolated
      errorMessage.value = ''
    } else {
      groups.value = []
      errorMessage.value = err instanceof Error ? err.message : '加载相册时间轴失败'
    }
  } finally {
    if (seq === loadSeq) {
      loading.value = false
      await nextTick()
      setupIntersectionObserver()
    }
  }
}

function handleTileClick(item: TimelineItem, ev: MouseEvent) {
  const entry = toDriveEntry(item)
  if (ev.ctrlKey || ev.metaKey || ev.shiftKey) {
    emit('select', entry)
    return
  }
  emit('select', entry)
  emit('preview', entry)
}

watch(
  () => [props.driveId, props.currentPath, props.entries] as const,
  () => {
    void fetchTimeline()
  },
  { immediate: true }
)

onBeforeUnmount(() => {
  mountedActive = false
  observer?.disconnect()
  observer = null
})
</script>

<template>
  <section ref="panelEl" class="rp-album" aria-label="相册时间轴视图">
    <div v-if="encryptedIsolated" class="rp-album__shield" role="note">
      <ShieldCheck :size="15" :stroke-width="1.7" class="rp-album__shield-icon" />
      <span>私密保险箱加密内容已自动隔离，不参与相册时间轴聚合与缩略图缓存。</span>
    </div>

    <div v-if="loading && totalPhotoCount === 0" class="rp-album__state" aria-busy="true">
      <Loader2 :size="24" :stroke-width="1.6" class="rp-album__spin" />
      <p class="rp-album__state-desc">正在按拍摄日期整理相册时间轴…</p>
    </div>

    <div v-else-if="errorMessage && totalPhotoCount === 0" class="rp-album__state">
      <p class="rp-album__state-title">时间轴加载失败</p>
      <p class="rp-album__state-desc">{{ errorMessage }}</p>
      <button type="button" class="rp-btn rp-btn--secondary rp-btn--sm" @click="fetchTimeline">
        <RefreshCw :size="14" :stroke-width="1.6" />
        <span>重试</span>
      </button>
    </div>

    <div v-else-if="groups.length === 0" class="rp-album__state">
      <ImageIcon :size="32" :stroke-width="1.4" class="rp-album__empty-icon" />
      <p class="rp-album__state-title">当前目录下暂无可展示的明文照片</p>
      <p class="rp-album__state-desc">
        {{ encryptedIsolated ? '加密保险箱内的照片仅支持在目录中单张实时解密查看。' : '支持按日倒序浏览 JPG / PNG / WebP / HEIC 等图片文件。' }}
      </p>
    </div>

    <div v-else class="rp-album__groups">
      <section
        v-for="grp in groups"
        :key="grp.date_key"
        class="rp-album__group"
        :aria-label="`${grp.label}，共 ${grp.items.length} 张`"
      >
        <header class="rp-album__group-head">
          <span class="rp-album__group-date">
            <Calendar :size="14" :stroke-width="1.7" />
            <span>{{ grp.label }}</span>
          </span>
          <span class="rp-album__group-count rp-tabular">{{ grp.items.length }} 张</span>
        </header>

        <div class="rp-album__grid">
          <div
            v-for="item in grp.items"
            :key="item.path"
            :data-album-path="item.path"
            class="rp-album__tile"
            :class="{ 'rp-album__tile--selected': selectedSet.has(item.path) }"
          >
            <button
              type="button"
              class="rp-album__tile-btn"
              :aria-label="`预览照片 ${item.name}`"
              :title="`${item.name} · ${formatByteSize(item.size)}`"
              @click="handleTileClick(item, $event)"
            >
              <img
                v-if="thumbUrlFor(item)"
                :src="thumbUrlFor(item)"
                alt=""
                class="rp-album__thumb"
                decoding="async"
                loading="lazy"
              />
              <span v-else class="rp-album__placeholder">
                <ImageIcon :size="24" :stroke-width="1.4" />
              </span>
              <span class="rp-album__caption">{{ item.name }}</span>
            </button>

            <button
              type="button"
              class="rp-album__check-btn"
              :class="{ 'rp-album__check-btn--active': selectedSet.has(item.path) }"
              :aria-pressed="selectedSet.has(item.path)"
              :aria-label="`选择照片 ${item.name}`"
              @click.stop="emit('select', toDriveEntry(item))"
            >
              <Check :size="12" :stroke-width="2.2" />
            </button>
          </div>
        </div>
      </section>
    </div>
  </section>
</template>

<style scoped>
.rp-album {
  flex: 1 1 auto;
  min-height: 0;
  overflow-y: auto;
  overflow-x: hidden;
  padding: var(--space-3);
  display: flex;
  flex-direction: column;
  gap: var(--space-4);
  background-color: var(--color-bg-tertiary);
}

.rp-album__shield {
  display: flex;
  align-items: center;
  gap: var(--space-2);
  padding: var(--space-2) var(--space-3);
  border-radius: var(--radius-sm);
  background-color: var(--color-bg-secondary);
  border: 1px solid var(--color-separator);
  border-left: 3px solid var(--color-accent);
  color: var(--color-label-secondary);
  font-size: var(--text-footnote);
}

.rp-album__shield-icon {
  color: var(--color-accent-text);
  flex-shrink: 0;
}

.rp-album__state {
  flex: 1 1 auto;
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  text-align: center;
  padding: var(--space-8) var(--space-4);
  gap: var(--space-2);
}

.rp-album__empty-icon {
  color: var(--color-label-group);
}

.rp-album__state-title {
  margin: 0;
  font-size: var(--text-headline);
  font-weight: 600;
  color: var(--color-label-primary);
}

.rp-album__state-desc {
  margin: 0;
  max-width: 26rem;
  font-size: var(--text-footnote);
  color: var(--color-label-secondary);
}

.rp-album__spin {
  color: var(--color-accent-text);
  animation: rp-album-spin 1s linear infinite;
}

@keyframes rp-album-spin {
  from {
    transform: rotate(0deg);
  }
  to {
    transform: rotate(360deg);
  }
}

.rp-album__groups {
  display: flex;
  flex-direction: column;
  gap: var(--space-4);
}

.rp-album__group {
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
}

.rp-album__group-head {
  position: sticky;
  top: 0;
  z-index: 2;
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-2);
  padding: var(--space-1) var(--space-2);
  border-radius: var(--radius-xs);
  background-color: var(--color-bg-secondary);
  border: 1px solid var(--color-separator);
}

.rp-album__group-date {
  display: inline-flex;
  align-items: center;
  gap: var(--space-2);
  font-size: var(--text-subheadline);
  font-weight: 700;
  color: var(--color-label-primary);
}

.rp-album__group-count {
  font-size: var(--text-caption);
  font-weight: 600;
  color: var(--color-label-secondary);
}

.rp-album__grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(7.5rem, 1fr));
  gap: var(--space-2);
}

.rp-album__tile {
  position: relative;
  border-radius: var(--radius-sm);
  border: 1px solid var(--color-separator);
  background-color: var(--color-bg-secondary);
  overflow: hidden;
  transition: border-color var(--dur-fast) var(--ease-press),
    box-shadow var(--dur-fast) var(--ease-press);
}

.rp-album__tile:hover {
  border-color: var(--color-separator-strong);
}

.rp-album__tile--selected {
  border-color: var(--color-accent);
  box-shadow: 0 0 0 2px var(--color-accent-tint);
}

.rp-album__tile-btn {
  width: 100%;
  display: flex;
  flex-direction: column;
  padding: 0;
  border: none;
  background: transparent;
  cursor: pointer;
  text-align: left;
  color: var(--color-label-primary);
}

.rp-album__thumb,
.rp-album__placeholder {
  width: 100%;
  aspect-ratio: 1 / 1;
  display: flex;
  align-items: center;
  justify-content: center;
  background-color: var(--color-bg-subtle);
  color: var(--color-label-secondary);
}

.rp-album__thumb {
  object-fit: cover;
  display: block;
}

.rp-album__caption {
  padding: var(--space-1) var(--space-2);
  font-size: var(--text-caption);
  color: var(--color-label-primary);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
  background-color: var(--color-bg-secondary);
}

.rp-album__check-btn {
  position: absolute;
  top: var(--space-1);
  left: var(--space-1);
  width: 1.5rem;
  height: 1.5rem;
  border-radius: var(--radius-pill);
  border: 1px solid var(--color-separator-strong);
  background-color: var(--color-bg-tertiary);
  color: transparent;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  cursor: pointer;
  opacity: 0;
  transition: opacity var(--dur-fast) var(--ease-press),
    background-color var(--dur-fast) var(--ease-press);
}

.rp-album__tile:hover .rp-album__check-btn,
.rp-album__tile:focus-within .rp-album__check-btn,
.rp-album__check-btn--active {
  opacity: 1;
}

.rp-album__check-btn--active {
  border-color: var(--color-accent);
  background-color: var(--color-accent);
  color: var(--color-accent-contrast);
}

@media (max-width: 767px) {
  .rp-album {
    padding: var(--space-2);
  }

  .rp-album__grid {
    grid-template-columns: repeat(auto-fill, minmax(6.25rem, 1fr));
  }

  .rp-album__check-btn {
    opacity: 1;
  }
}
</style>
