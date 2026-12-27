<script setup lang="ts">
import { computed, onMounted, onUnmounted, reactive, ref, watch } from 'vue'
import {
  ChevronRight,
  Clock,
  Cloud,
  CloudDownload,
  Copy,
  Database,
  ExternalLink,
  File as FileIcon,
  FileEdit,
  Folder,
  FolderOpen,
  GitCompareArrows,
  HardDrive,
  Layers,
  LayoutGrid,
  List,
  Lock,
  MoreHorizontal,
  Plus,
  RefreshCw,
  Settings,
  Share2,
  SlidersHorizontal,
  Star,
  Trash2,
  X
} from 'lucide-vue-next'
import {
  formatByteSize,
  type DriveEntityDTO,
  type QuickAccessItemDTO,
  type SearchHitDTO
} from '../../api/client'
import { ROCKPAN_DRAG_MIME } from '../../composables/useFileOperations'
import {
  captureDroppedItems,
  hasLocalFileDrag,
  useLocalUploadQueue
} from '../../composables/useLocalUploadQueue'
import { triggerHaptic } from '../../utils/haptics'
import GlobalSearchBar from '../GlobalSearchBar.vue'
import RpActionSheet, { type ActionSheetItem } from '../RpActionSheet.vue'
import type { InternalDragPayload } from '../RpVirtualFileList.vue'

type RootFilter = 'all' | 'mounted' | 'share' | 'attention'

const props = withDefaults(
  defineProps<{
    drives: DriveEntityDTO[]
    layoutMode: 'desktop' | 'tablet' | 'phone'
    internalDrag?: InternalDragPayload | null
    isMountBusy: (driveId: string) => boolean
    loading?: boolean
    batchMountBusy?: boolean
    paneLabel?: string
    favorites?: QuickAccessItemDTO[]
    recents?: QuickAccessItemDTO[]
  }>(),
  {
    internalDrag: null,
    loading: false,
    batchMountBusy: false,
    paneLabel: '',
    favorites: () => [],
    recents: () => []
  }
)

const emit = defineEmits<{
  openDrive: [driveId: string]
  openAddDrive: []
  openDriveSettings: [driveId: string]
  openDedupe: []
  openOffline: []
  openPools: []
  openFolderDiff: []
  openBatchRename: []
  openTrash: []
  mountAll: []
  unmountAll: []
  searchJump: [hit: SearchHitDTO]
  notify: [tone: 'info' | 'success' | 'warn' | 'error', msg: string]
  openQuickAccess: [item: QuickAccessItemDTO]
  removeFavorite: [item: QuickAccessItemDTO]
  removeRecent: [item: QuickAccessItemDTO]
  clearRecents: []
  toggleMount: [drive: DriveEntityDTO]
  revealMount: [drive: DriveEntityDTO]
  reload: []
  dropOnDrive: [
    payload: {
      targetDrive: DriveEntityDTO
      targetRelDir: string
      sourceDriveId: string
      paths: string[]
      copy: boolean
    }
  ]
  dropForbidden: [reason: string]
}>()

const localUploads = useLocalUploadQueue()
const filter = ref<RootFilter>('all')
const viewMode = ref<'grid' | 'list'>(
  (localStorage.getItem('rockpan_root_view') as 'grid' | 'list') === 'list' ? 'list' : 'grid'
)
const dropDriveId = ref('')
const dropForbidden = ref(false)
const quickTab = ref<'favorites' | 'recents'>('favorites')
const quickExpanded = ref(false)

watch(
  [() => props.favorites.length, () => props.recents.length],
  ([favLen, recLen]) => {
    if (quickTab.value === 'favorites' && favLen === 0 && recLen > 0) {
      quickTab.value = 'recents'
    } else if (quickTab.value === 'recents' && recLen === 0 && favLen > 0) {
      quickTab.value = 'favorites'
    }
  },
  { immediate: true }
)

const activeQuickItems = computed(() =>
  quickTab.value === 'favorites' ? props.favorites : props.recents
)
const visibleQuickItems = computed(() =>
  quickExpanded.value ? activeQuickItems.value : activeQuickItems.value.slice(0, 8)
)
const mobileVisibleQuickItems = computed(() =>
  quickExpanded.value ? activeQuickItems.value : activeQuickItems.value.slice(0, 4)
)
const mobileScrolled = ref(false)
const mobileMoreOpen = ref(false)

function handleMobileScroll(ev: Event) {
  const el = ev.target as HTMLElement | null
  mobileScrolled.value = (el?.scrollTop ?? 0) > 32
}

const mobileMoreItems = computed<ActionSheetItem[]>(() => [
  { id: 'add', label: '添加网盘', icon: Plus, group: 1 },
  { id: 'refresh', label: '刷新网盘列表', icon: RefreshCw, group: 1 },
  { id: 'pools', label: '多盘合并池与配额', icon: Database, group: 2 },
  { id: 'dedupe', label: '重复文件清理', icon: Copy, group: 2 }
])

function handleMobileMoreSelect(item: ActionSheetItem) {
  if (item.id === 'add') emit('openAddDrive')
  else if (item.id === 'refresh') emit('reload')
  else if (item.id === 'pools') emit('openPools')
  else if (item.id === 'dedupe') emit('openDedupe')
}

function mobileDriveBadgeClass(d: DriveEntityDTO): string {
  if (d.is_union_pool) return 'rp-root-ios__badge--indigo'
  if (d.is_temp_share) return 'rp-root-ios__badge--orange'
  if (isDriveUnavailable(d)) return 'rp-root-ios__badge--red'
  return 'rp-root-ios__badge--blue'
}

function mobileDriveSubtext(d: DriveEntityDTO): string {
  if (!d.is_temp_share && d.quota && d.quota.total > 0) {
    return `${formatByteSize(d.quota.used)} / ${formatByteSize(d.quota.total)}`
  }
  return driveStatusLabel(d)
}

function handleMobileOpenDrive(driveId: string) {
  triggerHaptic('light')
  emit('openDrive', driveId)
}

const cardMenu = reactive<{
  open: boolean
  x: number
  y: number
  drive: DriveEntityDTO | null
}>({
  open: false,
  x: 0,
  y: 0,
  drive: null
})

watch(viewMode, (v) => {
  localStorage.setItem('rockpan_root_view', v)
})

function isDriveUnavailable(d: DriveEntityDTO): boolean {
  const st = (d.status || '').toLowerCase()
  const disconnected =
    st === 'need_relogin' ||
    st === 'error' ||
    st === 'disabled' ||
    st === 'offline' ||
    st === 'disconnected'
  return !d.mounted || disconnected
}

function driveStatusLabel(d: DriveEntityDTO): string {
  const st = (d.status || '').toLowerCase()
  if (st === 'need_relogin') return '需重新授权'
  if (st === 'error' || st === 'disconnected' || st === 'offline') return '连接异常'
  if (st === 'disabled') return '已停用'
  if (d.is_temp_share) return d.mounted ? '临时分享 · 已挂载' : '临时分享'
  if (d.mounted && d.letter) return `已挂载 ${d.letter}`
  if (d.mounted) return '已挂载'
  return '未挂载盘符'
}

const stats = computed(() => {
  let totalQuota = 0
  let usedQuota = 0
  let mountedCount = 0
  let onlineCount = 0
  let shareCount = 0
  let attentionCount = 0

  for (const d of props.drives) {
    if (d.mounted) mountedCount += 1
    if (d.is_temp_share) shareCount += 1
    const unavail = isDriveUnavailable(d)
    if (!unavail) onlineCount += 1
    if (unavail) attentionCount += 1
    if (!d.is_temp_share && !d.is_union_pool && d.quota && d.quota.total > 0) {
      totalQuota += d.quota.total
      usedQuota += Math.max(0, Math.min(d.quota.used, d.quota.total))
    }
  }
  const percent = totalQuota > 0 ? Math.min(100, Math.round((usedQuota / totalQuota) * 100)) : 0
  return {
    totalQuota,
    usedQuota,
    percent,
    mountedCount,
    onlineCount,
    shareCount,
    attentionCount
  }
})

const filteredDrives = computed(() => {
  switch (filter.value) {
    case 'mounted':
      return props.drives.filter((d) => d.mounted)
    case 'share':
      return props.drives.filter((d) => d.is_temp_share)
    case 'attention':
      return props.drives.filter((d) => isDriveUnavailable(d))
    default:
      return props.drives
  }
})

function quotaPercent(d: DriveEntityDTO): number {
  if (!d.quota || d.quota.total <= 0) return 0
  return Math.min(100, Math.round((Math.max(0, d.quota.used) / d.quota.total) * 100))
}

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

function checkDropValidity(drv: DriveEntityDTO): { allowed: boolean; reason: string } {
  if (drv.is_temp_share) {
    return { allowed: false, reason: '临时分享挂载仅支持只读浏览，禁止拖入文件' }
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
  return { allowed: true, reason: '' }
}

function resolveCardCopyMode(drv: DriveEntityDTO, payload: InternalDragPayload | null, ev: DragEvent): boolean {
  if (ev.ctrlKey) return true
  if (ev.shiftKey) return false
  const srcId = payload?.driveId || ''
  return Boolean(srcId && srcId !== drv.id)
}

function handleCardDragOver(drv: DriveEntityDTO, ev: DragEvent) {
  if (isInternalDrag(ev)) {
    ev.preventDefault()
    ev.stopPropagation()
    const validity = checkDropValidity(drv)
    dropDriveId.value = drv.id
    dropForbidden.value = !validity.allowed
    if (ev.dataTransfer) {
      if (!validity.allowed) {
        ev.dataTransfer.dropEffect = 'none'
      } else {
        ev.dataTransfer.dropEffect = resolveCardCopyMode(drv, props.internalDrag, ev) ? 'copy' : 'move'
      }
    }
    return
  }
  if (hasLocalFileDrag(ev)) {
    ev.preventDefault()
    ev.stopPropagation()
    const validity = checkDropValidity(drv)
    dropDriveId.value = drv.id
    dropForbidden.value = !validity.allowed
    if (ev.dataTransfer) {
      ev.dataTransfer.dropEffect = validity.allowed ? 'copy' : 'none'
    }
  }
}

function handleCardDragLeave(drv: DriveEntityDTO, ev: DragEvent) {
  if (dropDriveId.value !== drv.id) return
  const rel = ev.relatedTarget as Node | null
  const cur = ev.currentTarget as HTMLElement | null
  if (cur && rel && cur.contains(rel)) return
  dropDriveId.value = ''
  dropForbidden.value = false
}

function handleCardDrop(drv: DriveEntityDTO, ev: DragEvent) {
  if (isInternalDrag(ev)) {
    ev.preventDefault()
    ev.stopPropagation()
    dropDriveId.value = ''
    dropForbidden.value = false

    const validity = checkDropValidity(drv)
    if (!validity.allowed) {
      emit('dropForbidden', validity.reason)
      return
    }
    const payload = parseDragPayload(ev.dataTransfer)
    if (!payload || payload.paths.length === 0) return
    emit('dropOnDrive', {
      targetDrive: drv,
      targetRelDir: '/',
      sourceDriveId: payload.driveId || '',
      paths: payload.paths,
      copy: resolveCardCopyMode(drv, payload, ev)
    })
    return
  }
  if (hasLocalFileDrag(ev) && ev.dataTransfer) {
    ev.preventDefault()
    ev.stopPropagation()
    dropDriveId.value = ''
    dropForbidden.value = false

    const validity = checkDropValidity(drv)
    if (!validity.allowed) {
      emit('dropForbidden', validity.reason)
      return
    }
    const captured = captureDroppedItems(ev.dataTransfer)
    if (!captured) {
      emit('notify', 'warn', '未能读取拖入的本地文件或文件夹，请重试')
      return
    }
    localUploads.enqueueCapturedUpload({
      drive: drv,
      targetDir: '/',
      captured
    })
  }
}

function openCardContextMenu(drv: DriveEntityDTO, ev: MouseEvent) {
  ev.preventDefault()
  const pad = 8
  const menuW = 196
  const menuH = 172
  cardMenu.drive = drv
  cardMenu.x = Math.max(pad, Math.min(ev.clientX, window.innerWidth - menuW - pad))
  cardMenu.y = Math.max(pad, Math.min(ev.clientY, window.innerHeight - menuH - pad))
  cardMenu.open = true
}

function handleWindowKeydown(ev: KeyboardEvent) {
  if (cardMenu.open && ev.key === 'Escape') {
    cardMenu.open = false
  }
}

onMounted(() => window.addEventListener('keydown', handleWindowKeydown))
onUnmounted(() => window.removeEventListener('keydown', handleWindowKeydown))
</script>

<template>
  <!-- 手机端原生质感内嵌分组首页 -->
  <div v-if="layoutMode === 'phone'" class="rp-root-ios">
    <header
      class="rp-root-ios__nav"
      :class="{ 'rp-root-ios__nav--scrolled': mobileScrolled }"
    >
      <div class="rp-root-ios__nav-left" aria-hidden="true" />
      <span class="rp-root-ios__nav-title">网盘</span>
      <div class="rp-root-ios__nav-right">
        <button
          type="button"
          class="rp-root-ios__nav-btn"
          aria-label="添加网盘"
          @click="emit('openAddDrive')"
        >
          <Plus :size="21" :stroke-width="2" />
        </button>
        <button
          type="button"
          class="rp-root-ios__nav-btn"
          aria-label="更多网盘操作"
          @click="mobileMoreOpen = true"
        >
          <MoreHorizontal :size="21" :stroke-width="2" />
        </button>
      </div>
    </header>

    <div class="rp-root-ios__scroll" @scroll.passive="handleMobileScroll">
      <h1 class="rp-root-ios__large-title">网盘</h1>

      <div class="rp-root-ios__search">
        <GlobalSearchBar
          active-drive-id=""
          active-drive-name=""
          current-path="/"
          filter-query=""
          :mobile="true"
          @jump="(h) => emit('searchJump', h)"
          @notify="(t, m) => emit('notify', t, m)"
        />
      </div>

      <!-- 分组 1：位置（顺序完全对齐后端接口：合并池 -> 常规网盘 -> 临时分享） -->
      <section class="rp-root-ios__section" aria-label="网盘位置">
        <div class="rp-root-ios__section-label">位置</div>
        <div class="rp-root-ios__card">
          <div
            v-for="(drv, idx) in drives"
            :key="drv.id"
            class="rp-root__ios-row"
            :class="{ 'rp-root__ios-row--last': idx === drives.length - 1 }"
          >
            <button
              type="button"
              class="rp-root__ios-row-main"
              @click="handleMobileOpenDrive(drv.id)"
            >
              <span
                class="rp-root-ios__badge"
                :class="mobileDriveBadgeClass(drv)"
                aria-hidden="true"
              >
                <Layers v-if="drv.is_union_pool" :size="16" :stroke-width="1.9" />
                <Share2 v-else-if="drv.is_temp_share" :size="16" :stroke-width="1.9" />
                <HardDrive v-else :size="16" :stroke-width="1.9" />
              </span>
              <span class="rp-root__ios-row-body">
                <span
                  class="rp-root__ios-row-name"
                  :class="{ 'rp-root__ios-row-name--err': isDriveUnavailable(drv) }"
                >
                  {{ drv.name || drv.driver_title }}
                </span>
                <span class="rp-root__ios-row-sub rp-tabular">
                  {{ mobileDriveSubtext(drv) }}
                  <span
                    v-if="localUploads.getDriveSyncBadge(drv.id)"
                    class="rp-root__sync-chip"
                    :class="`rp-root__sync-chip--${localUploads.getDriveSyncBadge(drv.id)!.kind}`"
                  >
                    {{ localUploads.getDriveSyncBadge(drv.id)!.label }}
                  </span>
                </span>
              </span>
              <span
                class="rp-root-ios__dot"
                :class="
                  isDriveUnavailable(drv)
                    ? 'rp-root-ios__dot--err'
                    : drv.is_temp_share
                      ? 'rp-root-ios__dot--warn'
                      : 'rp-root-ios__dot--ok'
                "
                aria-hidden="true"
              />
              <ChevronRight :size="17" :stroke-width="2" class="rp-root-ios__chev" aria-hidden="true" />
            </button>

            <button
              type="button"
              class="rp-root__ios-gear"
              :aria-label="`设置 ${drv.name || drv.driver_title}`"
              @click="emit('openDriveSettings', drv.id)"
            >
              <Settings :size="16" :stroke-width="1.7" />
            </button>
          </div>
        </div>
      </section>

      <!-- 分组 2：快捷访问（保持 .rp-root__quick 语义类名） -->
      <section
        v-if="favorites.length > 0 || recents.length > 0"
        class="rp-root-ios__section rp-root__quick"
        aria-label="快捷访问"
      >
        <div class="rp-root-ios__quick-head">
          <div class="rp-root-ios__seg" role="group" aria-label="切换快捷访问分类">
            <button
              type="button"
              class="rp-root-ios__seg-btn"
              :class="{ 'rp-root-ios__seg-btn--active': quickTab === 'favorites' }"
              :aria-pressed="quickTab === 'favorites'"
              @click="quickTab = 'favorites'"
            >
              快捷收藏 ({{ favorites.length }})
            </button>
            <button
              type="button"
              class="rp-root-ios__seg-btn"
              :class="{ 'rp-root-ios__seg-btn--active': quickTab === 'recents' }"
              :aria-pressed="quickTab === 'recents'"
              @click="quickTab = 'recents'"
            >
              最近访问 ({{ recents.length }})
            </button>
          </div>

          <button
            v-if="activeQuickItems.length > 4"
            type="button"
            class="rp-root-ios__text-btn"
            @click="quickExpanded = !quickExpanded"
          >
            {{ quickExpanded ? '收起' : `全部 (${activeQuickItems.length})` }}
          </button>
        </div>

        <div v-if="mobileVisibleQuickItems.length === 0" class="rp-root-ios__card rp-root-ios__empty-card">
          {{ quickTab === 'favorites' ? '暂无收藏条目' : '暂无最近访问记录' }}
        </div>

        <div v-else class="rp-root-ios__card">
          <div
            v-for="(item, idx) in mobileVisibleQuickItems"
            :key="`${item.drive_id}::${item.path}`"
            class="rp-root__ios-row"
            :class="{ 'rp-root__ios-row--last': idx === mobileVisibleQuickItems.length - 1 }"
          >
            <button
              type="button"
              class="rp-root__ios-row-main"
              @click="emit('openQuickAccess', item)"
            >
              <span class="rp-root-ios__badge rp-root-ios__badge--gray" aria-hidden="true">
                <Folder v-if="item.is_dir" :size="15" :stroke-width="1.9" />
                <FileIcon v-else :size="15" :stroke-width="1.9" />
              </span>
              <span class="rp-root__ios-row-body">
                <span class="rp-root__ios-row-name">{{ item.name }}</span>
                <span class="rp-root__ios-row-sub">
                  {{ item.drive_name || item.drive_title }} · {{ item.path }}
                </span>
              </span>
              <ChevronRight :size="17" :stroke-width="2" class="rp-root-ios__chev" aria-hidden="true" />
            </button>
          </div>
        </div>
      </section>

      <!-- 分组 3：实用工具 -->
      <section class="rp-root-ios__section" aria-label="实用工具">
        <div class="rp-root-ios__section-label">实用工具</div>
        <div class="rp-root-ios__card">
          <button type="button" class="rp-root__ios-tool" @click="emit('openOffline')">
            <span class="rp-root-ios__badge rp-root-ios__badge--blue" aria-hidden="true">
              <CloudDownload :size="16" :stroke-width="1.9" />
            </span>
            <span class="rp-root__ios-tool-label">离线下载</span>
            <ChevronRight :size="17" :stroke-width="2" class="rp-root-ios__chev" aria-hidden="true" />
          </button>
          <button type="button" class="rp-root__ios-tool" @click="emit('openPools')">
            <span class="rp-root-ios__badge rp-root-ios__badge--indigo" aria-hidden="true">
              <Database :size="16" :stroke-width="1.9" />
            </span>
            <span class="rp-root__ios-tool-label">合并池与配额</span>
            <ChevronRight :size="17" :stroke-width="2" class="rp-root-ios__chev" aria-hidden="true" />
          </button>
          <button type="button" class="rp-root__ios-tool" @click="emit('openFolderDiff')">
            <span class="rp-root-ios__badge rp-root-ios__badge--green" aria-hidden="true">
              <GitCompareArrows :size="16" :stroke-width="1.9" />
            </span>
            <span class="rp-root__ios-tool-label">目录对比</span>
            <ChevronRight :size="17" :stroke-width="2" class="rp-root-ios__chev" aria-hidden="true" />
          </button>
          <button type="button" class="rp-root__ios-tool" @click="emit('openBatchRename')">
            <span class="rp-root-ios__badge rp-root-ios__badge--orange" aria-hidden="true">
              <FileEdit :size="16" :stroke-width="1.9" />
            </span>
            <span class="rp-root__ios-tool-label">批量重命名</span>
            <ChevronRight :size="17" :stroke-width="2" class="rp-root-ios__chev" aria-hidden="true" />
          </button>
          <button type="button" class="rp-root__ios-tool" @click="emit('openDedupe')">
            <span class="rp-root-ios__badge rp-root-ios__badge--gray" aria-hidden="true">
              <Copy :size="16" :stroke-width="1.9" />
            </span>
            <span class="rp-root__ios-tool-label">重复清理</span>
            <ChevronRight :size="17" :stroke-width="2" class="rp-root-ios__chev" aria-hidden="true" />
          </button>
          <button
            type="button"
            class="rp-root__ios-tool rp-root__ios-tool--last"
            @click="emit('openTrash')"
          >
            <span class="rp-root-ios__badge rp-root-ios__badge--red" aria-hidden="true">
              <Trash2 :size="16" :stroke-width="1.9" />
            </span>
            <span class="rp-root__ios-tool-label">回收站</span>
            <ChevronRight :size="17" :stroke-width="2" class="rp-root-ios__chev" aria-hidden="true" />
          </button>
        </div>
      </section>

      <p class="rp-root-ios__footer rp-tabular">
        共 {{ drives.length }} 个网盘
        <template v-if="stats.totalQuota > 0">
          · 总已用 {{ formatByteSize(stats.usedQuota) }} / {{ formatByteSize(stats.totalQuota) }} ({{ stats.percent }}%)
        </template>
        <template v-else>
          · 正常 {{ stats.onlineCount }} 个
        </template>
      </p>
    </div>

    <RpActionSheet
      :open="mobileMoreOpen"
      title="网盘操作"
      :items="mobileMoreItems"
      @close="mobileMoreOpen = false"
      @select="handleMobileMoreSelect"
    />
  </div>

  <div v-else class="rp-root">
    <!-- 顶部精简全盘总览条 -->
    <section
      class="rp-root__overview"
      :aria-label="paneLabel ? `${paneLabel}全部网盘总览` : '全部网盘总览'"
    >
      <div class="rp-root__summary">
        <div class="rp-root__summary-metrics">
          <span class="rp-root__summary-title">全部网盘</span>
          <span class="rp-root__metric rp-tabular">
            <span class="rp-root__metric-dot rp-root__metric-dot--ok" aria-hidden="true" />
            正常 {{ stats.onlineCount }} / {{ drives.length }}
          </span>
          <span class="rp-root__metric rp-tabular">
            已挂载 {{ stats.mountedCount }}
          </span>
          <span v-if="stats.totalQuota > 0" class="rp-root__metric rp-tabular">
            总已用 {{ formatByteSize(stats.usedQuota) }} / {{ formatByteSize(stats.totalQuota) }} ({{ stats.percent }}%)
          </span>
        </div>

        <div v-if="stats.totalQuota > 0" class="rp-root__total-track" aria-hidden="true">
          <div class="rp-root__total-fill" :style="{ width: `${stats.percent}%` }" />
        </div>
      </div>

      <div class="rp-root__controls">
        <div class="rp-root__filters" role="group" aria-label="筛选网盘状态">
          <button
            type="button"
            class="rp-root__filter-pill"
            :class="{ 'rp-root__filter-pill--active': filter === 'all' }"
            :aria-pressed="filter === 'all'"
            @click="filter = 'all'"
          >
            全部 ({{ drives.length }})
          </button>
          <button
            type="button"
            class="rp-root__filter-pill"
            :class="{ 'rp-root__filter-pill--active': filter === 'mounted' }"
            :aria-pressed="filter === 'mounted'"
            @click="filter = 'mounted'"
          >
            已挂载 ({{ stats.mountedCount }})
          </button>
          <button
            v-if="stats.shareCount > 0"
            type="button"
            class="rp-root__filter-pill"
            :class="{ 'rp-root__filter-pill--active': filter === 'share' }"
            :aria-pressed="filter === 'share'"
            @click="filter = 'share'"
          >
            临时分享 ({{ stats.shareCount }})
          </button>
          <button
            v-if="stats.attentionCount > 0"
            type="button"
            class="rp-root__filter-pill rp-root__filter-pill--warn"
            :class="{ 'rp-root__filter-pill--active': filter === 'attention' }"
            :aria-pressed="filter === 'attention'"
            @click="filter = 'attention'"
          >
            待处理 ({{ stats.attentionCount }})
          </button>
        </div>

        <div class="rp-root__right-tools">
          <div class="rp-root__view-toggle" role="group" aria-label="切换网盘展示形态">
            <button
              type="button"
              class="rp-root__view-btn"
              :class="{ 'rp-root__view-btn--active': viewMode === 'grid' }"
              aria-label="网格卡片视图"
              title="网格卡片"
              @click="viewMode = 'grid'"
            >
              <LayoutGrid :size="15" :stroke-width="1.6" />
            </button>
            <button
              type="button"
              class="rp-root__view-btn"
              :class="{ 'rp-root__view-btn--active': viewMode === 'list' }"
              aria-label="紧凑列表视图"
              title="紧凑列表"
              @click="viewMode = 'list'"
            >
              <List :size="15" :stroke-width="1.6" />
            </button>
          </div>

          <button
            v-if="drives.some((d) => !d.is_temp_share && !d.is_union_pool && !d.mounted)"
            type="button"
            class="rp-btn rp-btn--secondary rp-btn--sm"
            :disabled="batchMountBusy"
            @click="emit('mountAll')"
          >
            <span>全部挂载</span>
          </button>

          <button
            v-if="stats.mountedCount > 0"
            type="button"
            class="rp-btn rp-btn--secondary rp-btn--sm"
            :disabled="batchMountBusy"
            @click="emit('unmountAll')"
          >
            <span>全部断开</span>
          </button>

          <button
            type="button"
            class="rp-btn rp-btn--secondary rp-btn--sm"
            aria-label="重复清理：打开跨盘重复文件查重与空间清理"
            @click="emit('openDedupe')"
          >
            <Copy :size="14" :stroke-width="1.7" />
            <span>重复清理</span>
          </button>

          <button
            type="button"
            class="rp-btn rp-btn--primary rp-btn--sm"
            @click="emit('openAddDrive')"
          >
            <Plus :size="14" :stroke-width="1.9" />
            <span>添加网盘</span>
          </button>
        </div>
      </div>
    </section>

    <!-- 跨盘快捷访问（快捷收藏 + 最近访问） -->
    <section
      v-if="favorites.length > 0 || recents.length > 0"
      class="rp-root__quick"
      :aria-label="paneLabel ? `${paneLabel}快捷访问` : '快捷访问'"
    >
      <div class="rp-root__quick-head">
        <div class="rp-root__quick-tabs" role="group" aria-label="切换快捷访问分类">
          <button
            type="button"
            class="rp-root__quick-tab"
            :class="{ 'rp-root__quick-tab--active': quickTab === 'favorites' }"
            :aria-pressed="quickTab === 'favorites'"
            @click="quickTab = 'favorites'"
          >
            <Star :size="13" :stroke-width="1.7" />
            <span>快捷收藏 ({{ favorites.length }})</span>
          </button>
          <button
            type="button"
            class="rp-root__quick-tab"
            :class="{ 'rp-root__quick-tab--active': quickTab === 'recents' }"
            :aria-pressed="quickTab === 'recents'"
            @click="quickTab = 'recents'"
          >
            <Clock :size="13" :stroke-width="1.7" />
            <span>最近访问 ({{ recents.length }})</span>
          </button>
        </div>

        <div class="rp-root__quick-actions">
          <button
            v-if="activeQuickItems.length > 8"
            type="button"
            class="rp-root__quick-link"
            @click="quickExpanded = !quickExpanded"
          >
            {{ quickExpanded ? '收起' : `展开全部 (${activeQuickItems.length})` }}
          </button>
          <button
            v-if="quickTab === 'recents' && recents.length > 0"
            type="button"
            class="rp-root__quick-link rp-root__quick-link--danger"
            @click="emit('clearRecents')"
          >
            <Trash2 :size="12" :stroke-width="1.7" />
            <span>清空记录</span>
          </button>
        </div>
      </div>

      <div v-if="visibleQuickItems.length === 0" class="rp-root__quick-empty">
        {{
          quickTab === 'favorites'
            ? '暂无收藏条目，可在任意网盘目录点击地址栏星标或右键添加收藏'
            : '暂无最近访问记录，打开任意子目录或文件后将自动出现在这里'
        }}
      </div>

      <div v-else class="rp-root__quick-grid">
        <div
          v-for="item in visibleQuickItems"
          :key="`${item.drive_id}::${item.path}`"
          class="rp-root__quick-card"
        >
          <button
            type="button"
            class="rp-root__quick-main"
            :title="`${item.drive_name || item.drive_title} · ${item.path}`"
            @click="emit('openQuickAccess', item)"
          >
            <span class="rp-root__quick-icon" aria-hidden="true">
              <Folder v-if="item.is_dir" :size="15" :stroke-width="1.7" />
              <FileIcon v-else :size="15" :stroke-width="1.7" />
            </span>
            <span class="rp-root__quick-body">
              <span class="rp-root__quick-name">
                <span class="rp-root__quick-name-text">{{ item.name }}</span>
                <Lock
                  v-if="item.in_crypt_scope"
                  :size="11"
                  :stroke-width="1.8"
                  class="rp-root__quick-lock"
                  aria-label="加密区条目"
                />
              </span>
              <span class="rp-root__quick-meta">
                {{ item.drive_name || item.drive_title }} · {{ item.path }}
              </span>
            </span>
          </button>

          <button
            type="button"
            class="rp-root__quick-remove"
            :aria-label="quickTab === 'favorites' ? `取消收藏 ${item.name}` : `移除最近访问 ${item.name}`"
            :title="quickTab === 'favorites' ? '取消收藏' : '从最近访问移除'"
            @click.stop="quickTab === 'favorites' ? emit('removeFavorite', item) : emit('removeRecent', item)"
          >
            <X :size="13" :stroke-width="1.8" />
          </button>
        </div>
      </div>
    </section>

    <!-- 筛选空态 -->
    <div v-if="filteredDrives.length === 0" class="rp-root__empty">
      <Cloud :size="34" :stroke-width="1.4" class="rp-root__empty-icon" />
      <p class="rp-root__empty-title">当前筛选条件下没有网盘</p>
      <button type="button" class="rp-btn rp-btn--ghost rp-btn--sm" @click="filter = 'all'">
        查看全部网盘
      </button>
    </div>

    <!-- 网格卡片视图（默认） -->
    <div v-else-if="viewMode === 'grid'" class="rp-root__grid">
      <article
        v-for="drv in filteredDrives"
        :key="drv.id"
        class="rp-root__card"
        :class="{
          'rp-root__card--unavailable': isDriveUnavailable(drv),
          'rp-root__card--drop-target': dropDriveId === drv.id && !dropForbidden,
          'rp-root__card--drop-forbidden': dropDriveId === drv.id && dropForbidden
        }"
        @dragover="handleCardDragOver(drv, $event)"
        @dragleave="handleCardDragLeave(drv, $event)"
        @drop="handleCardDrop(drv, $event)"
        @contextmenu="openCardContextMenu(drv, $event)"
      >
        <button
          type="button"
          class="rp-root__card-main"
          @click="emit('openDrive', drv.id)"
        >
          <div class="rp-root__card-head">
            <span class="rp-root__card-icon" aria-hidden="true">
              <Share2 v-if="drv.is_temp_share" :size="17" :stroke-width="1.7" />
              <HardDrive v-else :size="17" :stroke-width="1.7" />
            </span>

            <div class="rp-root__card-titles">
              <div class="rp-root__card-name">{{ drv.name || drv.driver_title }}</div>
              <div class="rp-root__card-sub">
                <span>{{ drv.driver_title || drv.driver }}</span>
                <template v-if="drv.volume_name && drv.volume_name !== drv.name">
                  <span>·</span>
                  <span>卷标 {{ drv.volume_name }}</span>
                </template>
                <span
                  v-if="localUploads.getDriveSyncBadge(drv.id)"
                  class="rp-root__sync-chip"
                  :class="`rp-root__sync-chip--${localUploads.getDriveSyncBadge(drv.id)!.kind}`"
                >
                  {{ localUploads.getDriveSyncBadge(drv.id)!.label }}
                </span>
              </div>
            </div>

            <span
              class="rp-root__status-chip rp-tabular"
              :class="
                isDriveUnavailable(drv)
                  ? 'rp-root__status-chip--err'
                  : drv.is_temp_share
                    ? 'rp-root__status-chip--warn'
                    : 'rp-root__status-chip--ok'
              "
            >
              <span class="rp-root__chip-dot" aria-hidden="true" />
              <span>{{ drv.mounted && drv.letter ? drv.letter : driveStatusLabel(drv) }}</span>
            </span>
          </div>

          <div class="rp-root__card-quota">
            <template v-if="!drv.is_temp_share && drv.quota && drv.quota.total > 0">
              <div class="rp-root__quota-row rp-tabular">
                <span>
                  {{ formatByteSize(drv.quota.used) }} / {{ formatByteSize(drv.quota.total) }}
                </span>
                <span>{{ quotaPercent(drv) }}%</span>
              </div>
              <div class="rp-root__quota-track" aria-hidden="true">
                <div class="rp-root__quota-fill" :style="{ width: `${quotaPercent(drv)}%` }" />
              </div>
            </template>
            <div v-else class="rp-root__quota-row rp-root__quota-row--muted">
              <span>{{ drv.is_temp_share ? '临时分享只读挂载' : driveStatusLabel(drv) }}</span>
              <span v-if="drv.crypt?.enabled" class="rp-root__crypt-tag">
                <Lock :size="11" :stroke-width="1.8" />
                <span>加密区</span>
              </span>
            </div>
          </div>
        </button>

        <footer class="rp-root__card-actions">
          <button
            type="button"
            class="rp-root__act-btn rp-root__act-btn--primary"
            @click="emit('openDrive', drv.id)"
          >
            <FolderOpen :size="14" :stroke-width="1.6" />
            <span>浏览</span>
          </button>

          <button
            v-if="!drv.is_temp_share && !drv.is_union_pool"
            type="button"
            class="rp-root__act-btn"
            :disabled="isMountBusy(drv.id)"
            @click="emit('toggleMount', drv)"
          >
            <RefreshCw
              v-if="isMountBusy(drv.id)"
              :size="13"
              :stroke-width="1.7"
              class="rp-root__spin"
            />
            <HardDrive v-else :size="13" :stroke-width="1.6" />
            <span>{{ drv.mounted ? '卸载' : '挂载' }}</span>
          </button>

          <button
            v-if="layoutMode === 'desktop' && drv.mounted && !drv.is_union_pool"
            type="button"
            class="rp-root__act-btn"
            aria-label="在系统文件管理器打开"
            title="在系统文件管理器打开"
            @click="emit('revealMount', drv)"
          >
            <ExternalLink :size="13" :stroke-width="1.6" />
          </button>

          <button
            type="button"
            class="rp-root__act-btn rp-root__act-btn--end"
            :aria-label="`设置 ${drv.name || drv.driver_title}`"
            title="网盘设置"
            @click="emit('openDriveSettings', drv.id)"
          >
            <Settings :size="13" :stroke-width="1.6" />
          </button>
        </footer>
      </article>
    </div>

    <!-- 紧凑列表视图 -->
    <div v-else class="rp-root__list">
      <div class="rp-root__list-head">
        <span class="rp-root__list-col-name">网盘名称</span>
        <span class="rp-root__list-col-status">状态与盘符</span>
        <span class="rp-root__list-col-quota">容量使用</span>
        <span class="rp-root__list-col-ops">快捷操作</span>
      </div>

      <div class="rp-root__list-body">
        <div
          v-for="drv in filteredDrives"
          :key="drv.id"
          class="rp-root__list-row"
          :class="{
            'rp-root__list-row--unavailable': isDriveUnavailable(drv),
            'rp-root__list-row--drop-target': dropDriveId === drv.id && !dropForbidden,
            'rp-root__list-row--drop-forbidden': dropDriveId === drv.id && dropForbidden
          }"
          @dragover="handleCardDragOver(drv, $event)"
          @dragleave="handleCardDragLeave(drv, $event)"
          @drop="handleCardDrop(drv, $event)"
          @contextmenu="openCardContextMenu(drv, $event)"
        >
          <button
            type="button"
            class="rp-root__row-main"
            @click="emit('openDrive', drv.id)"
          >
            <span class="rp-root__row-icon" aria-hidden="true">
              <Share2 v-if="drv.is_temp_share" :size="16" :stroke-width="1.6" />
              <HardDrive v-else :size="16" :stroke-width="1.6" />
            </span>
            <span class="rp-root__row-name">{{ drv.name || drv.driver_title }}</span>
            <span class="rp-root__row-driver">{{ drv.driver_title || drv.driver }}</span>
            <span
              v-if="localUploads.getDriveSyncBadge(drv.id)"
              class="rp-root__sync-chip"
              :class="`rp-root__sync-chip--${localUploads.getDriveSyncBadge(drv.id)!.kind}`"
            >
              {{ localUploads.getDriveSyncBadge(drv.id)!.label }}
            </span>
          </button>

          <span
            class="rp-root__list-col-status rp-root__row-status rp-tabular"
            :class="{ 'rp-root__row-status--err': isDriveUnavailable(drv) }"
          >
            {{ driveStatusLabel(drv) }}
          </span>

          <div class="rp-root__list-col-quota rp-root__row-quota rp-tabular">
            <template v-if="!drv.is_temp_share && drv.quota && drv.quota.total > 0">
              <span>{{ formatByteSize(drv.quota.used) }} / {{ formatByteSize(drv.quota.total) }}</span>
              <div class="rp-root__quota-track rp-root__quota-track--sm" aria-hidden="true">
                <div class="rp-root__quota-fill" :style="{ width: `${quotaPercent(drv)}%` }" />
              </div>
            </template>
            <span v-else class="rp-root__row-muted">
              {{ drv.is_temp_share ? '只读分享' : '--' }}
            </span>
          </div>

          <div class="rp-root__list-col-ops rp-root__row-actions">
            <button
              type="button"
              class="rp-root__act-btn rp-root__act-btn--primary"
              @click="emit('openDrive', drv.id)"
            >
              浏览
            </button>
            <button
              v-if="!drv.is_temp_share && !drv.is_union_pool"
              type="button"
              class="rp-root__act-btn"
              :disabled="isMountBusy(drv.id)"
              @click="emit('toggleMount', drv)"
            >
              {{ drv.mounted ? '卸载' : '挂载' }}
            </button>
            <button
              type="button"
              class="rp-root__act-btn"
              :aria-label="`设置 ${drv.name || drv.driver_title}`"
              @click="emit('openDriveSettings', drv.id)"
            >
              <SlidersHorizontal :size="13" :stroke-width="1.6" />
            </button>
          </div>
        </div>
      </div>
    </div>

    <!-- 网盘卡片轻量右键菜单 -->
    <Teleport to="body">
      <div
        v-if="cardMenu.open && cardMenu.drive"
        class="rp-root__menu-backdrop"
        @click="cardMenu.open = false"
        @contextmenu.prevent="cardMenu.open = false"
      >
        <div
          class="rp-root__menu"
          role="menu"
          :style="{ left: `${cardMenu.x}px`, top: `${cardMenu.y}px` }"
          @click.stop
        >
          <button
            type="button"
            role="menuitem"
            class="rp-root__menu-item"
            @click="
              () => {
                const id = cardMenu.drive?.id
                cardMenu.open = false
                if (id) emit('openDrive', id)
              }
            "
          >
            <FolderOpen :size="14" :stroke-width="1.6" />
            <span>打开网盘目录</span>
          </button>
          <button
            v-if="!cardMenu.drive.is_temp_share && !cardMenu.drive.is_union_pool"
            type="button"
            role="menuitem"
            class="rp-root__menu-item"
            @click="
              () => {
                const d = cardMenu.drive
                cardMenu.open = false
                if (d) emit('toggleMount', d)
              }
            "
          >
            <HardDrive :size="14" :stroke-width="1.6" />
            <span>{{ cardMenu.drive.mounted ? '断开本地盘符' : '挂载为本地磁盘' }}</span>
          </button>
          <button
            v-if="layoutMode === 'desktop' && cardMenu.drive.mounted && !cardMenu.drive.is_union_pool"
            type="button"
            role="menuitem"
            class="rp-root__menu-item"
            @click="
              () => {
                const d = cardMenu.drive
                cardMenu.open = false
                if (d) emit('revealMount', d)
              }
            "
          >
            <ExternalLink :size="14" :stroke-width="1.6" />
            <span>在系统资源管理器打开</span>
          </button>
          <button
            type="button"
            role="menuitem"
            class="rp-root__menu-item"
            @click="
              () => {
                const id = cardMenu.drive?.id
                cardMenu.open = false
                if (id) emit('openDriveSettings', id)
              }
            "
          >
            <Settings :size="14" :stroke-width="1.6" />
            <span>网盘设置与路由</span>
          </button>
        </div>
      </div>
    </Teleport>
  </div>
</template>

<style scoped>
.rp-root {
  flex: 1;
  min-height: 0;
  display: flex;
  flex-direction: column;
  gap: var(--space-3);
  overflow-y: auto;
}

.rp-root__overview {
  display: flex;
  flex-direction: column;
  gap: var(--space-3);
  padding: var(--space-3) var(--space-4);
  border-radius: var(--radius-md);
  border: 1px solid var(--color-separator);
  background-color: var(--color-bg-tertiary);
  box-shadow: var(--shadow-xs);
  flex-shrink: 0;
}

.rp-root__quick {
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
  padding: var(--space-3) var(--space-4);
  border-radius: var(--radius-md);
  border: 1px solid var(--color-separator);
  background-color: var(--color-bg-tertiary);
  box-shadow: var(--shadow-xs);
  flex-shrink: 0;
}

.rp-root__quick-head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-2);
}

.rp-root__quick-tabs {
  display: inline-flex;
  align-items: center;
  gap: 0.25rem;
  padding: 0.125rem;
  border-radius: var(--radius-sm);
  background-color: var(--color-segment-bg);
}

.rp-root__quick-tab {
  display: inline-flex;
  align-items: center;
  gap: 0.3125rem;
  min-height: 1.75rem;
  padding: 0 var(--space-2);
  border: none;
  border-radius: var(--radius-xs);
  background: transparent;
  color: var(--color-label-secondary);
  font-size: var(--text-caption);
  font-weight: 600;
  cursor: pointer;
  transition: background-color var(--dur-fast) var(--ease-press),
    color var(--dur-fast) var(--ease-press);
}

.rp-root__quick-tab:hover {
  color: var(--color-label-primary);
}

.rp-root__quick-tab--active {
  background-color: var(--color-segment-active);
  color: var(--color-label-primary);
  box-shadow: var(--shadow-xs);
}

.rp-root__quick-actions {
  display: flex;
  align-items: center;
  gap: var(--space-2);
}

.rp-root__quick-link {
  display: inline-flex;
  align-items: center;
  gap: 0.25rem;
  min-height: 1.625rem;
  padding: 0 var(--space-2);
  border: 1px solid var(--color-separator);
  border-radius: var(--radius-xs);
  background-color: var(--color-bg-secondary);
  color: var(--color-label-secondary);
  font-size: var(--text-caption);
  font-weight: 600;
  cursor: pointer;
}

.rp-root__quick-link:hover {
  background-color: var(--color-bg-hover);
  color: var(--color-label-primary);
}

.rp-root__quick-link--danger:hover {
  color: var(--color-red-text);
  border-color: var(--color-red);
}

.rp-root__quick-empty {
  padding: var(--space-2) 0;
  font-size: var(--text-footnote);
  color: var(--color-label-secondary);
}

.rp-root__quick-grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(14.5rem, 1fr));
  gap: var(--space-2);
}

.rp-root__quick-card {
  display: flex;
  align-items: center;
  gap: 0.25rem;
  padding: 0.25rem 0.25rem 0.25rem 0.375rem;
  border-radius: var(--radius-sm);
  border: 1px solid var(--color-separator);
  background-color: var(--color-bg-secondary);
  transition: border-color var(--dur-fast) var(--ease-press),
    background-color var(--dur-fast) var(--ease-press);
}

.rp-root__quick-card:hover {
  border-color: var(--color-separator-strong);
  background-color: var(--color-bg-hover);
}

.rp-root__quick-main {
  flex: 1;
  min-width: 0;
  display: flex;
  align-items: center;
  gap: var(--space-2);
  padding: 0.25rem;
  border: none;
  border-radius: var(--radius-xs);
  background: transparent;
  text-align: left;
  cursor: pointer;
}

.rp-root__quick-icon {
  width: 1.875rem;
  height: 1.875rem;
  border-radius: var(--radius-xs);
  background-color: var(--color-bg-tertiary);
  border: 1px solid var(--color-separator);
  color: var(--color-accent-text);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  flex-shrink: 0;
}

.rp-root__quick-body {
  flex: 1;
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: 0.0625rem;
}

.rp-root__quick-name {
  display: flex;
  align-items: center;
  gap: 0.25rem;
  font-size: var(--text-footnote);
  font-weight: 600;
  color: var(--color-label-primary);
}

.rp-root__quick-name-text {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.rp-root__quick-lock {
  color: var(--color-green-text);
  flex-shrink: 0;
}

.rp-root__quick-meta {
  font-size: var(--text-caption);
  color: var(--color-label-secondary);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.rp-root__quick-remove {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 1.625rem;
  height: 1.625rem;
  border: none;
  border-radius: var(--radius-xs);
  background: transparent;
  color: var(--color-label-secondary);
  cursor: pointer;
  flex-shrink: 0;
}

.rp-root__quick-remove:hover {
  background-color: var(--color-bg-tertiary);
  color: var(--color-red-text);
}

.rp-root__summary {
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
}

.rp-root__summary-metrics {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--space-2) var(--space-4);
}

.rp-root__summary-title {
  font-size: var(--text-headline);
  font-weight: 700;
  color: var(--color-label-primary);
}

.rp-root__metric {
  display: inline-flex;
  align-items: center;
  gap: 0.375rem;
  font-size: var(--text-footnote);
  color: var(--color-label-secondary);
}

.rp-root__metric-dot {
  width: 0.4375rem;
  height: 0.4375rem;
  border-radius: var(--radius-pill);
}

.rp-root__metric-dot--ok {
  background-color: var(--color-green);
}

.rp-root__total-track {
  width: 100%;
  height: 0.3125rem;
  border-radius: var(--radius-pill);
  background-color: var(--color-bg-subtle);
  overflow: hidden;
}

.rp-root__total-fill {
  height: 100%;
  border-radius: var(--radius-pill);
  background-color: var(--color-accent);
  transition: width var(--dur-normal) var(--ease-sheet);
}

.rp-root__controls {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-2);
}

.rp-root__filters {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 0.375rem;
}

.rp-root__filter-pill {
  min-height: 1.875rem;
  padding: 0 var(--space-3);
  border-radius: var(--radius-pill);
  border: 1px solid var(--color-separator);
  background-color: var(--color-bg-secondary);
  color: var(--color-label-secondary);
  font-size: var(--text-footnote);
  font-weight: 600;
  cursor: pointer;
  transition: background-color var(--dur-fast) var(--ease-press),
    border-color var(--dur-fast) var(--ease-press),
    color var(--dur-fast) var(--ease-press);
}

.rp-root__filter-pill:hover {
  background-color: var(--color-bg-hover);
  color: var(--color-label-primary);
}

.rp-root__filter-pill--active {
  background-color: var(--color-bg-active);
  border-color: var(--color-accent);
  color: var(--color-accent-text);
}

.rp-root__filter-pill--warn {
  color: var(--color-red-text);
}

.rp-root__filter-pill--warn.rp-root__filter-pill--active {
  background-color: var(--color-red-tint);
  border-color: var(--color-red);
  color: var(--color-red-text);
}

.rp-root__right-tools {
  display: flex;
  align-items: center;
  gap: var(--space-2);
}

.rp-root__view-toggle {
  display: inline-flex;
  padding: 0.125rem;
  border-radius: var(--radius-sm);
  background-color: var(--color-segment-bg);
}

.rp-root__view-btn {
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

.rp-root__view-btn--active {
  background-color: var(--color-segment-active);
  color: var(--color-label-primary);
  box-shadow: var(--shadow-xs);
}

.rp-root__grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(17.5rem, 1fr));
  gap: var(--space-3);
  padding-bottom: var(--space-2);
}

.rp-root__card {
  display: flex;
  flex-direction: column;
  border-radius: var(--radius-md);
  border: 1px solid var(--color-separator);
  background-color: var(--color-bg-tertiary);
  box-shadow: var(--shadow-card);
  overflow: hidden;
  transition: border-color var(--dur-fast) var(--ease-press),
    box-shadow var(--dur-fast) var(--ease-press),
    transform var(--dur-fast) var(--ease-press);
}

.rp-root__card:hover {
  border-color: var(--color-separator-strong);
  box-shadow: var(--shadow-elevated);
  transform: translateY(-1px);
}

.rp-root__card--unavailable {
  border-color: var(--color-red-tint);
}

.rp-root__card--drop-target {
  border: 2px dashed var(--color-accent);
  background-color: var(--color-accent-tint);
}

.rp-root__card--drop-forbidden {
  border: 2px dashed var(--color-red);
  background-color: var(--color-red-tint);
}

.rp-root__card-main {
  display: flex;
  flex-direction: column;
  gap: var(--space-3);
  width: 100%;
  padding: var(--space-4) var(--space-4) var(--space-3);
  border: none;
  background: transparent;
  text-align: left;
  cursor: pointer;
}

.rp-root__card-head {
  display: flex;
  align-items: flex-start;
  gap: var(--space-2);
  width: 100%;
}

.rp-root__card-icon {
  width: 2.125rem;
  height: 2.125rem;
  border-radius: var(--radius-sm);
  background-color: var(--color-bg-subtle);
  border: 1px solid var(--color-separator);
  color: var(--color-accent-text);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  flex-shrink: 0;
}

.rp-root__card--unavailable .rp-root__card-icon {
  background-color: var(--color-red-tint);
  color: var(--color-red-text);
  border-color: var(--color-red-tint);
}

.rp-root__card-titles {
  flex: 1;
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: 0.125rem;
}

.rp-root__card-name {
  font-size: var(--text-headline);
  font-weight: 700;
  color: var(--color-label-primary);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.rp-root__card--unavailable .rp-root__card-name {
  color: var(--color-red-text);
}

.rp-root__card-sub {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--space-1);
  font-size: var(--text-caption);
  color: var(--color-label-secondary);
}

.rp-root__status-chip {
  display: inline-flex;
  align-items: center;
  gap: 0.3125rem;
  padding: 0.125rem var(--space-2);
  border-radius: var(--radius-pill);
  font-size: var(--text-caption);
  font-weight: 700;
  flex-shrink: 0;
}

.rp-root__chip-dot {
  width: 0.375rem;
  height: 0.375rem;
  border-radius: var(--radius-pill);
  background-color: currentColor;
}

.rp-root__status-chip--ok {
  background-color: var(--color-green-tint);
  color: var(--color-green-text);
}

.rp-root__status-chip--warn {
  background-color: var(--color-orange-tint);
  color: var(--color-orange-text);
}

.rp-root__status-chip--err {
  background-color: var(--color-red-tint);
  color: var(--color-red-text);
}

.rp-root__card-quota {
  width: 100%;
  display: flex;
  flex-direction: column;
  gap: 0.375rem;
}

.rp-root__quota-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-2);
  font-size: var(--text-caption);
  color: var(--color-label-secondary);
}

.rp-root__quota-row--muted {
  color: var(--color-label-secondary);
}

.rp-root__crypt-tag {
  display: inline-flex;
  align-items: center;
  gap: 0.1875rem;
  color: var(--color-green-text);
  font-weight: 600;
}

.rp-root__quota-track {
  width: 100%;
  height: 0.3125rem;
  border-radius: var(--radius-pill);
  background-color: var(--color-bg-subtle);
  overflow: hidden;
}

.rp-root__quota-track--sm {
  width: 6.5rem;
}

.rp-root__quota-fill {
  height: 100%;
  border-radius: var(--radius-pill);
  background-color: var(--color-accent);
}

.rp-root__card-actions {
  display: flex;
  align-items: center;
  gap: var(--space-1);
  padding: var(--space-2) var(--space-3);
  border-top: 1px solid var(--color-separator);
  background-color: var(--color-bg-secondary);
}

.rp-root__act-btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  gap: 0.25rem;
  min-height: 1.875rem;
  padding: 0 var(--space-2);
  border-radius: var(--radius-xs);
  border: 1px solid var(--color-separator);
  background-color: var(--color-bg-tertiary);
  color: var(--color-label-primary);
  font-size: var(--text-caption);
  font-weight: 600;
  cursor: pointer;
  transition: background-color var(--dur-fast) var(--ease-press),
    border-color var(--dur-fast) var(--ease-press);
}

.rp-root__act-btn:hover:not(:disabled) {
  background-color: var(--color-bg-hover);
  border-color: var(--color-separator-strong);
}

.rp-root__act-btn:disabled {
  opacity: 0.5;
  cursor: not-allowed;
}

.rp-root__act-btn--primary {
  background-color: var(--color-bg-active);
  border-color: var(--color-accent-tint);
  color: var(--color-accent-text);
}

.rp-root__act-btn--primary:hover:not(:disabled) {
  border-color: var(--color-accent);
}

.rp-root__act-btn--end {
  margin-left: auto;
}

.rp-root__list {
  display: flex;
  flex-direction: column;
  border-radius: var(--radius-md);
  border: 1px solid var(--color-separator);
  background-color: var(--color-bg-tertiary);
  box-shadow: var(--shadow-card);
  overflow: hidden;
}

.rp-root__list-head {
  display: flex;
  align-items: center;
  gap: var(--space-3);
  padding: var(--space-2) var(--space-4);
  border-bottom: 1px solid var(--color-separator);
  background-color: var(--color-bg-secondary);
  font-size: var(--text-caption);
  font-weight: 700;
  color: var(--color-label-secondary);
}

.rp-root__list-col-name {
  flex: 1;
  min-width: 0;
}

.rp-root__list-col-status {
  width: 8.5rem;
  flex-shrink: 0;
}

.rp-root__list-col-quota {
  width: 11.5rem;
  flex-shrink: 0;
}

.rp-root__list-col-ops {
  width: 10rem;
  flex-shrink: 0;
  text-align: right;
}

.rp-root__list-body {
  display: flex;
  flex-direction: column;
}

.rp-root__list-row {
  display: flex;
  align-items: center;
  gap: var(--space-3);
  padding: var(--space-2) var(--space-4);
  border-bottom: 1px solid var(--color-separator);
  transition: background-color var(--dur-fast) var(--ease-press);
}

.rp-root__list-row:last-child {
  border-bottom: none;
}

.rp-root__list-row:hover {
  background-color: var(--color-bg-hover);
}

.rp-root__list-row--drop-target {
  background-color: var(--color-accent-tint);
  outline: 2px dashed var(--color-accent);
  outline-offset: -2px;
}

.rp-root__list-row--drop-forbidden {
  background-color: var(--color-red-tint);
  outline: 2px dashed var(--color-red);
  outline-offset: -2px;
}

.rp-root__row-main {
  flex: 1;
  min-width: 0;
  display: flex;
  align-items: center;
  gap: var(--space-2);
  border: none;
  background: transparent;
  padding: 0.25rem 0;
  text-align: left;
  cursor: pointer;
}

.rp-root__row-icon {
  color: var(--color-accent-text);
  flex-shrink: 0;
}

.rp-root__list-row--unavailable .rp-root__row-icon,
.rp-root__list-row--unavailable .rp-root__row-name {
  color: var(--color-red-text);
}

.rp-root__row-name {
  font-size: var(--text-subheadline);
  font-weight: 600;
  color: var(--color-label-primary);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.rp-root__row-driver {
  font-size: var(--text-caption);
  color: var(--color-label-secondary);
  flex-shrink: 0;
}

.rp-root__row-status {
  font-size: var(--text-footnote);
  font-weight: 600;
  color: var(--color-label-primary);
}

.rp-root__row-status--err {
  color: var(--color-red-text);
}

.rp-root__row-quota {
  display: flex;
  flex-direction: column;
  gap: 0.25rem;
  font-size: var(--text-caption);
  color: var(--color-label-secondary);
}

.rp-root__row-muted {
  color: var(--color-label-secondary);
}

.rp-root__row-actions {
  display: flex;
  align-items: center;
  justify-content: flex-end;
  gap: var(--space-1);
}

.rp-root__empty {
  flex: 1;
  min-height: 14rem;
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: var(--space-2);
  padding: var(--space-8);
  border-radius: var(--radius-md);
  border: 1px solid var(--color-separator);
  background-color: var(--color-bg-tertiary);
}

.rp-root__empty-icon {
  color: var(--color-label-secondary);
}

.rp-root__empty-title {
  margin: 0;
  font-size: var(--text-subheadline);
  color: var(--color-label-secondary);
}

.rp-root__menu-backdrop {
  position: fixed;
  inset: 0;
  z-index: 70;
}

.rp-root__menu {
  position: fixed;
  min-width: 12.25rem;
  padding: var(--space-1);
  border-radius: var(--radius-md);
  border: 1px solid var(--color-separator);
  background-color: var(--color-bg-elevated);
  box-shadow: var(--shadow-elevated);
  display: flex;
  flex-direction: column;
  gap: 0.125rem;
}

.rp-root__menu-item {
  display: flex;
  align-items: center;
  gap: var(--space-2);
  width: 100%;
  min-height: 2.125rem;
  padding: 0 var(--space-3);
  border: none;
  border-radius: var(--radius-xs);
  background: transparent;
  color: var(--color-label-primary);
  font-size: var(--text-footnote);
  font-weight: 500;
  text-align: left;
  cursor: pointer;
}

.rp-root__menu-item:hover {
  background-color: var(--color-bg-hover);
  color: var(--color-accent-text);
}

.rp-root__spin {
  animation: rp-root-spin 0.9s linear infinite;
}

@keyframes rp-root-spin {
  from {
    transform: rotate(0deg);
  }
  to {
    transform: rotate(360deg);
  }
}

@media (max-width: 767px) {
  .rp-root__list-col-quota,
  .rp-root__list-col-status {
    display: none;
  }
}

.rp-root-ios {
  flex: 1;
  min-height: 0;
  display: flex;
  flex-direction: column;
  background-color: var(--color-bg-secondary);
}

.rp-root-ios__nav {
  display: grid;
  grid-template-columns: 5.5rem 1fr 5.5rem;
  align-items: center;
  min-height: calc(2.75rem + var(--safe-top));
  padding: var(--safe-top) max(var(--space-2), var(--safe-right)) 0
    max(var(--space-2), var(--safe-left));
  background-color: transparent;
  border-bottom: 1px solid transparent;
  flex-shrink: 0;
  transition: background-color var(--dur-normal) var(--ease-sheet),
    border-color var(--dur-normal) var(--ease-sheet);
}

.rp-root-ios__nav--scrolled {
  background-color: var(--color-material-glass);
  backdrop-filter: blur(20px) saturate(180%);
  -webkit-backdrop-filter: blur(20px) saturate(180%);
  border-bottom-color: var(--color-separator);
}

.rp-root-ios__nav-title {
  text-align: center;
  font-size: var(--text-headline);
  font-weight: 600;
  color: var(--color-label-primary);
  opacity: 0;
  transition: opacity var(--dur-fast) var(--ease-press);
}

.rp-root-ios__nav--scrolled .rp-root-ios__nav-title {
  opacity: 1;
}

.rp-root-ios__nav-right {
  display: flex;
  align-items: center;
  justify-content: flex-end;
}

.rp-root-ios__nav-btn {
  width: 2.75rem;
  height: 2.75rem;
  border: none;
  border-radius: var(--radius-pill);
  background: transparent;
  color: var(--color-accent-text);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  cursor: pointer;
}

.rp-root-ios__nav-btn:active {
  background-color: var(--color-bg-hover);
}

.rp-root-ios__scroll {
  flex: 1;
  min-height: 0;
  overflow-y: auto;
  -webkit-overflow-scrolling: touch;
  padding: 0 max(var(--space-4), var(--safe-right)) var(--space-8)
    max(var(--space-4), var(--safe-left));
  display: flex;
  flex-direction: column;
  gap: var(--space-4);
}

.rp-root-ios__large-title {
  margin: 0;
  padding: var(--space-1) 0 0;
  font-size: var(--text-large-title);
  font-weight: 700;
  line-height: 1.15;
  letter-spacing: -0.02em;
  color: var(--color-label-primary);
}

.rp-root-ios__search {
  width: 100%;
}

.rp-root-ios__section {
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
}

.rp-root-ios__section-label {
  padding: 0 var(--space-3);
  font-size: var(--text-footnote);
  font-weight: 600;
  color: var(--color-label-group);
}

.rp-root-ios__card {
  border-radius: var(--radius-lg);
  background-color: var(--color-bg-tertiary);
  overflow: hidden;
  border: 1px solid var(--color-separator);
}

.rp-root-ios__empty-card {
  padding: var(--space-4);
  text-align: center;
  font-size: var(--text-footnote);
  color: var(--color-label-secondary);
}

.rp-root__ios-row {
  position: relative;
  display: flex;
  align-items: center;
  min-height: 3.375rem;
}

.rp-root__ios-row::after {
  content: '';
  position: absolute;
  left: 3.5rem;
  right: 0;
  bottom: 0;
  height: 1px;
  background-color: var(--color-separator);
  pointer-events: none;
}

.rp-root__ios-row--last::after {
  display: none;
}

.rp-root__ios-row-main {
  flex: 1;
  min-width: 0;
  min-height: 3.375rem;
  display: flex;
  align-items: center;
  gap: var(--space-3);
  padding: var(--space-2) var(--space-2) var(--space-2) var(--space-4);
  border: none;
  background: transparent;
  text-align: left;
  cursor: pointer;
}

.rp-root__ios-row-main:active {
  background-color: var(--color-bg-hover);
}

.rp-root__ios-row-body {
  flex: 1;
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: 0.0625rem;
}

.rp-root__ios-row-name {
  font-size: var(--text-callout);
  font-weight: 500;
  color: var(--color-label-primary);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.rp-root__ios-row-name--err {
  color: var(--color-red-text);
}

.rp-root__ios-row-sub {
  font-size: var(--text-caption);
  color: var(--color-label-secondary);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.rp-root__ios-gear {
  width: 2.75rem;
  height: 2.75rem;
  margin-right: var(--space-1);
  border: none;
  border-radius: var(--radius-pill);
  background: transparent;
  color: var(--color-label-secondary);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  flex-shrink: 0;
  cursor: pointer;
}

.rp-root__ios-gear:active {
  background-color: var(--color-bg-hover);
}

.rp-root-ios__badge {
  width: 1.75rem;
  height: 1.75rem;
  border-radius: var(--radius-xs);
  color: var(--color-accent-contrast);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  flex-shrink: 0;
}

.rp-root-ios__badge--blue {
  background-color: var(--color-badge-blue);
}

.rp-root-ios__badge--indigo {
  background-color: var(--color-badge-indigo);
}

.rp-root-ios__badge--green {
  background-color: var(--color-badge-green);
}

.rp-root-ios__badge--orange {
  background-color: var(--color-badge-orange);
}

.rp-root-ios__badge--red {
  background-color: var(--color-badge-red);
}

.rp-root-ios__badge--gray {
  background-color: var(--color-badge-gray);
}

.rp-root-ios__dot {
  width: 0.4375rem;
  height: 0.4375rem;
  border-radius: var(--radius-pill);
  flex-shrink: 0;
}

.rp-root-ios__dot--ok {
  background-color: var(--color-green);
}

.rp-root-ios__dot--warn {
  background-color: var(--color-orange);
}

.rp-root-ios__dot--err {
  background-color: var(--color-red);
}

.rp-root-ios__chev {
  color: var(--color-label-tertiary);
  flex-shrink: 0;
}

.rp-root-ios__quick-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-2);
}

.rp-root-ios__seg {
  display: inline-flex;
  padding: 0.125rem;
  border-radius: var(--radius-sm);
  background-color: var(--color-segment-bg);
}

.rp-root-ios__seg-btn {
  min-height: 1.875rem;
  padding: 0 var(--space-3);
  border: none;
  border-radius: var(--radius-xs);
  background: transparent;
  color: var(--color-label-secondary);
  font-family: inherit;
  font-size: var(--text-caption);
  font-weight: 600;
  cursor: pointer;
}

.rp-root-ios__seg-btn--active {
  background-color: var(--color-segment-active);
  color: var(--color-label-primary);
  box-shadow: var(--shadow-xs);
}

.rp-root-ios__text-btn {
  min-height: 2rem;
  padding: 0 var(--space-2);
  border: none;
  background: transparent;
  color: var(--color-accent-text);
  font-family: inherit;
  font-size: var(--text-footnote);
  font-weight: 500;
  cursor: pointer;
}

.rp-root__ios-tool {
  position: relative;
  width: 100%;
  min-height: 3.125rem;
  display: flex;
  align-items: center;
  gap: var(--space-3);
  padding: 0 var(--space-4);
  border: none;
  background: transparent;
  text-align: left;
  cursor: pointer;
}

.rp-root__ios-tool::after {
  content: '';
  position: absolute;
  left: 3.5rem;
  right: 0;
  bottom: 0;
  height: 1px;
  background-color: var(--color-separator);
  pointer-events: none;
}

.rp-root__ios-tool--last::after {
  display: none;
}

.rp-root__ios-tool:active {
  background-color: var(--color-bg-hover);
}

.rp-root__ios-tool-label {
  flex: 1;
  min-width: 0;
  font-size: var(--text-callout);
  font-weight: 500;
  color: var(--color-label-primary);
}

.rp-root-ios__footer {
  margin: 0;
  padding: var(--space-1) var(--space-2) var(--space-4);
  text-align: center;
  font-size: var(--text-footnote);
  color: var(--color-label-secondary);
}

@media (prefers-reduced-transparency: reduce) {
  .rp-root-ios__nav--scrolled {
    background-color: var(--color-material-solid);
    backdrop-filter: none;
    -webkit-backdrop-filter: none;
  }
}

.rp-root__sync-chip {
  display: inline-flex;
  align-items: center;
  padding: 0.0625rem var(--space-2);
  border-radius: var(--radius-pill);
  font-size: var(--text-caption);
  font-weight: 700;
  white-space: nowrap;
  flex-shrink: 0;
}

.rp-root__sync-chip--scanning,
.rp-root__sync-chip--syncing {
  background-color: var(--color-accent-tint);
  color: var(--color-accent-text);
}

.rp-root__sync-chip--failed {
  background-color: var(--color-red-tint);
  color: var(--color-red-text);
}

@media (prefers-reduced-motion: reduce) {
  .rp-root-ios__nav,
  .rp-root-ios__nav-title {
    transition: none;
  }
}
</style>
