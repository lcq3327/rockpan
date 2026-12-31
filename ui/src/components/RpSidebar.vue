<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import {
  ArrowUpDown,
  ChevronDown,
  ChevronRight,
  Cloud,
  Copy,
  Database,
  File as FileIcon,
  Folder,
  HardDrive,
  Layers,
  Lock,
  PanelLeftClose,
  PanelLeftOpen,
  Plus,
  RefreshCw,
  Search,
  Settings,
  Share2,
  Star,
  X
} from 'lucide-vue-next'
import {
  APP_RELEASE_VERSION,
  type DriveEntityDTO,
  type ProbeAccountSnapshot,
  type QuickAccessItemDTO
} from '../api/client'
import { driveNodeKey, type DriveTreeController } from '../composables/useDriveTree'
import { ROCKPAN_DRAG_MIME } from '../composables/useFileOperations'
import {
  captureDroppedItems,
  hasLocalFileDrag,
  useLocalUploadQueue
} from '../composables/useLocalUploadQueue'
import { normalizeRelPath, type WorkspaceLocation } from '../composables/useWorkspaceNavigation'
import DriveTreeNode, { type TreeDropTargetPayload } from './DriveTreeNode.vue'
import type { InternalDragPayload } from './RpVirtualFileList.vue'

export type NavKey = 'drives' | 'transfers' | 'share' | 'dedupe' | 'settings'

const props = withDefaults(
  defineProps<{
    active: NavKey
    drives: DriveEntityDTO[]
    location: WorkspaceLocation
    tree: DriveTreeController
    activeTransfersCount?: number
    collapsed?: boolean
    drawerMode?: boolean
    drawerOpen?: boolean
    internalDrag?: InternalDragPayload | null
    favorites?: QuickAccessItemDTO[]
    vaultProtected?: boolean
    appVersion?: string
    appCommit?: string
    probeItems?: ProbeAccountSnapshot[]
    healingDriveId?: string
    probeRunning?: boolean
  }>(),
  {
    activeTransfersCount: 0,
    collapsed: false,
    drawerMode: false,
    drawerOpen: false,
    internalDrag: null,
    favorites: () => [],
    vaultProtected: false,
    appVersion: APP_RELEASE_VERSION,
    appCommit: '',
    probeItems: () => [],
    healingDriveId: '',
    probeRunning: false
  }
)

const emit = defineEmits<{
  select: [key: NavKey]
  selectRoot: []
  selectDrive: [driveId: string]
  openDriveInNewTab: [driveId: string]
  selectFolder: [payload: { driveId: string; path: string }]
  selectQuickAccess: [item: QuickAccessItemDTO]
  removeFavorite: [item: QuickAccessItemDTO]
  healDrive: [driveId: string]
  reloginDrive: [drive: DriveEntityDTO]
  openDriveSettings: [driveId: string]
  addDrive: []
  openStoragePools: []
  toggleCollapse: []
  closeDrawer: []
  lockVault: []
  dropOnTreeTarget: [payload: TreeDropTargetPayload]
  dropForbidden: [reason: string]
}>()

const localUploads = useLocalUploadQueue()
const dropDriveId = ref('')
const dropDriveForbidden = ref(false)
const dropFavKey = ref('')
const dropFavForbidden = ref(false)
const favExpanded = ref(localStorage.getItem('rockpan_fav_expanded') !== '0')
const driveFilterQuery = ref('')

const regularDrives = computed(() => props.drives.filter((d) => !d.is_temp_share))
const tempShareDrives = computed(() => props.drives.filter((d) => d.is_temp_share))

const probeByAccountId = computed(() => {
  const map = new Map<string, ProbeAccountSnapshot>()
  for (const item of props.probeItems) {
    if (item.account_id) {
      map.set(item.account_id, item)
    }
  }
  return map
})

const regularDriveIndexMap = computed(() => {
  const map = new Map<string, number>()
  regularDrives.value.forEach((d, idx) => {
    map.set(d.id, idx)
  })
  return map
})

interface DriveHealthMeta {
  state: 'ok' | 'warn' | 'err' | 'idle'
  actionKind: '' | 'relogin' | 'renew' | 'heal'
  badge: string
  reason: string
}

function getDriveHealth(d: DriveEntityDTO): DriveHealthMeta {
  if (d.is_temp_share) {
    const st = (d.status || '').toLowerCase()
    if (st === 'error' || st === 'offline' || st === 'disconnected') {
      return { state: 'err', actionKind: '', badge: '', reason: '临时分享连接异常' }
    }
    if (!d.mounted) {
      return { state: 'idle', actionKind: '', badge: '', reason: '未挂载本地盘符' }
    }
    return { state: 'ok', actionKind: '', badge: '', reason: '' }
  }

  if (d.is_union_pool) {
    return { state: 'ok', actionKind: '', badge: '', reason: '' }
  }

  const st = (d.status || '').toLowerCase()
  const probe = probeByAccountId.value.get(d.id)
  const isErrStatus =
    st === 'need_relogin' ||
    st === 'error' ||
    st === 'disabled' ||
    st === 'offline' ||
    st === 'disconnected'
  const isExpired = probe?.credential_health === 'expired'
  const isAlertErr = Boolean(probe?.alert_active && !probe.backup_active)

  if (isErrStatus || isExpired || isAlertErr) {
    const needRelogin =
      st === 'need_relogin' ||
      probe?.advice?.action === 'relogin' ||
      isExpired
    return {
      state: 'err',
      actionKind: needRelogin ? 'relogin' : 'heal',
      badge: needRelogin ? '重登' : '自愈',
      reason:
        probe?.advice?.title ||
        probe?.credential_warning ||
        (needRelogin ? '授权已失效，需要重新登录' : '连接异常，点击自愈重连')
    }
  }

  if (probe?.backup_active) {
    return {
      state: 'warn',
      actionKind: 'heal',
      badge: '自愈',
      reason: probe.advice?.title || '主通道降级，当前走备用通道'
    }
  }

  if (probe?.credential_health === 'expiring_soon') {
    return {
      state: 'warn',
      actionKind: 'renew',
      badge: '续期',
      reason: probe.credential_warning || '登录凭据即将到期，建议续期'
    }
  }

  if (!d.mounted) {
    return { state: 'idle', actionKind: '', badge: '', reason: '云端在线（未挂载本地磁盘）' }
  }
  return { state: 'ok', actionKind: '', badge: '', reason: '' }
}

const showDriveFilter = computed(
  () => (props.drawerMode || !props.collapsed) && regularDrives.value.length >= 4
)

const filteredRegularDrives = computed(() => {
  const q = driveFilterQuery.value.trim().toLowerCase()
  if (!q) return regularDrives.value
  return regularDrives.value.filter((d) => {
    const h = getDriveHealth(d)
    const tokens = [
      d.name || '',
      d.driver_title || '',
      d.driver || '',
      d.letter || '',
      d.volume_name || '',
      d.mounted ? '已挂载' : '未挂载',
      h.state === 'err' ? '异常 断开 故障' : '',
      h.actionKind === 'relogin' ? '重登 过期' : '',
      h.actionKind === 'renew' ? '到期 续期 快过期' : '',
      h.state === 'warn' ? '预警 降级 到期' : ''
    ]
    return tokens.join(' ').toLowerCase().includes(q)
  })
})

function handleDriveQuickAction(drv: DriveEntityDTO) {
  const h = getDriveHealth(drv)
  if (h.actionKind === 'relogin' || h.actionKind === 'renew') {
    emit('reloginDrive', drv)
    return
  }
  if (h.actionKind === 'heal') {
    emit('healDrive', drv.id)
  }
}

const isRootActive = computed(
  () => props.active === 'drives' && props.location.kind === 'root'
)

function isDriveRootActive(d: DriveEntityDTO): boolean {
  return (
    props.active === 'drives' &&
    props.location.kind === 'drive' &&
    props.location.driveId === d.id &&
    normalizeRelPath(props.location.path) === '/'
  )
}

function isDriveSelectedAnyDepth(d: DriveEntityDTO): boolean {
  return (
    props.active === 'drives' &&
    props.location.kind === 'drive' &&
    props.location.driveId === d.id
  )
}

function isDriveUnavailable(d: DriveEntityDTO): boolean {
  return getDriveHealth(d).state === 'err'
}

function driveTooltip(d: DriveEntityDTO): string {
  const base = d.name || d.driver_title || d.driver
  const idx = regularDriveIndexMap.value.get(d.id)
  const shortcut = !d.is_temp_share && idx !== undefined && idx < 9 ? ` · Alt+${idx + 1}` : ''
  const h = getDriveHealth(d)
  if (h.state === 'err' || h.state === 'warn') {
    return `${base}（${h.reason}）${shortcut}`
  }
  if (h.state === 'idle') {
    return `${base}（未挂载本地磁盘）${shortcut}`
  }
  return d.letter ? `${base} (${d.letter})${shortcut}` : `${base}${shortcut}`
}

function handleRootClick() {
  emit('selectRoot')
  if (props.drawerMode) {
    emit('closeDrawer')
  }
}

function handleDriveClick(driveId: string) {
  emit('selectDrive', driveId)
  if (props.drawerMode) {
    emit('closeDrawer')
  }
}

function handleFolderClick(payload: { driveId: string; path: string }) {
  emit('selectFolder', payload)
  if (props.drawerMode) {
    emit('closeDrawer')
  }
}

function handleNavClick(key: NavKey) {
  emit('select', key)
  if (props.drawerMode) {
    emit('closeDrawer')
  }
}

function toggleFavSection() {
  favExpanded.value = !favExpanded.value
  localStorage.setItem('rockpan_fav_expanded', favExpanded.value ? '1' : '0')
}

function favItemKey(item: QuickAccessItemDTO): string {
  return `${item.drive_id}::${normalizeRelPath(item.path)}`
}

function isFavActive(item: QuickAccessItemDTO): boolean {
  return (
    props.active === 'drives' &&
    props.location.kind === 'drive' &&
    props.location.driveId === item.drive_id &&
    normalizeRelPath(props.location.path) === normalizeRelPath(item.path)
  )
}

function handleFavoriteClick(item: QuickAccessItemDTO) {
  emit('selectQuickAccess', item)
  if (props.drawerMode) {
    emit('closeDrawer')
  }
}

function checkFavDropValidity(
  item: QuickAccessItemDTO,
  payload: InternalDragPayload | null
): { allowed: boolean; reason: string; targetDrive: DriveEntityDTO | null } {
  if (!item.is_dir) {
    return { allowed: false, reason: '仅支持将条目拖放到已收藏的文件夹中', targetDrive: null }
  }
  const drv = props.drives.find((d) => d.id === item.drive_id) ?? null
  if (!drv) {
    return { allowed: false, reason: '未能定位该收藏对应的网盘', targetDrive: null }
  }
  const base = checkDriveDropValidity(drv)
  if (!base.allowed) {
    return { ...base, targetDrive: drv }
  }
  const targetRel = normalizeRelPath(item.path)
  if (payload && (!payload.driveId || payload.driveId === drv.id)) {
    for (const rawSrc of payload.paths) {
      const src = normalizeRelPath(rawSrc)
      if (targetRel === src || targetRel.startsWith(`${src === '/' ? '' : src}/`)) {
        return { allowed: false, reason: '不能将文件夹移动或复制到其自身或子目录中', targetDrive: drv }
      }
    }
  }
  return { allowed: true, reason: '', targetDrive: drv }
}

function handleFavDragOver(item: QuickAccessItemDTO, ev: DragEvent) {
  if (!item.is_dir) return
  if (isInternalDrag(ev)) {
    ev.preventDefault()
    ev.stopPropagation()
    const key = favItemKey(item)
    const check = checkFavDropValidity(item, props.internalDrag)
    dropFavKey.value = key
    dropFavForbidden.value = !check.allowed
    if (ev.dataTransfer) {
      if (!check.allowed) {
        ev.dataTransfer.dropEffect = 'none'
      } else {
        const srcDriveId = props.internalDrag?.driveId || ''
        const willCopy = Boolean(ev.ctrlKey || (srcDriveId && srcDriveId !== item.drive_id))
        ev.dataTransfer.dropEffect = willCopy ? 'copy' : 'move'
      }
    }
    return
  }
  if (hasLocalFileDrag(ev)) {
    ev.preventDefault()
    ev.stopPropagation()
    const key = favItemKey(item)
    const check = checkFavDropValidity(item, null)
    dropFavKey.value = key
    dropFavForbidden.value = !check.allowed
    if (ev.dataTransfer) {
      ev.dataTransfer.dropEffect = check.allowed ? 'copy' : 'none'
    }
  }
}

function handleFavDragLeave(item: QuickAccessItemDTO, ev: DragEvent) {
  const key = favItemKey(item)
  if (dropFavKey.value !== key) return
  const rel = ev.relatedTarget as Node | null
  const cur = ev.currentTarget as HTMLElement | null
  if (cur && rel && cur.contains(rel)) return
  dropFavKey.value = ''
  dropFavForbidden.value = false
}

function handleFavDrop(item: QuickAccessItemDTO, ev: DragEvent) {
  if (!item.is_dir) return
  if (isInternalDrag(ev)) {
    ev.preventDefault()
    ev.stopPropagation()
    dropFavKey.value = ''
    dropFavForbidden.value = false

    const payload = parseDragPayload(ev.dataTransfer)
    const check = checkFavDropValidity(item, payload)
    if (!check.allowed || !check.targetDrive) {
      emit('dropForbidden', check.reason)
      return
    }
    if (!payload || payload.paths.length === 0) return
    emit('dropOnTreeTarget', {
      targetDrive: check.targetDrive,
      targetRelDir: normalizeRelPath(item.path),
      sourceDriveId: payload.driveId || '',
      paths: payload.paths,
      copy: Boolean(ev.ctrlKey || (payload.driveId && payload.driveId !== check.targetDrive.id))
    })
    return
  }
  if (hasLocalFileDrag(ev) && ev.dataTransfer) {
    ev.preventDefault()
    ev.stopPropagation()
    dropFavKey.value = ''
    dropFavForbidden.value = false
    const check = checkFavDropValidity(item, null)
    if (!check.allowed || !check.targetDrive) {
      emit('dropForbidden', check.reason)
      return
    }
    const captured = captureDroppedItems(ev.dataTransfer)
    if (!captured) {
      emit('dropForbidden', '未能读取拖入的本地文件或文件夹，请重试')
      return
    }
    localUploads.enqueueCapturedUpload({
      drive: check.targetDrive,
      targetDir: normalizeRelPath(item.path),
      captured
    })
  }
}

function handleWindowKeydown(ev: KeyboardEvent) {
  if (props.drawerMode && props.drawerOpen && ev.key === 'Escape') {
    emit('closeDrawer')
  }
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

function checkDriveDropValidity(drv: DriveEntityDTO): { allowed: boolean; reason: string } {
  if (drv.is_temp_share) {
    return { allowed: false, reason: '临时分享挂载仅支持只读浏览，禁止拖入文件或文件夹' }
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

function handleDriveDragOver(drv: DriveEntityDTO, ev: DragEvent) {
  if (isInternalDrag(ev)) {
    ev.preventDefault()
    ev.stopPropagation()
    const validity = checkDriveDropValidity(drv)
    dropDriveId.value = drv.id
    dropDriveForbidden.value = !validity.allowed
    if (ev.dataTransfer) {
      if (!validity.allowed) {
        ev.dataTransfer.dropEffect = 'none'
      } else {
        const srcDriveId = props.internalDrag?.driveId || ''
        const willCopy = Boolean(ev.ctrlKey || (srcDriveId && srcDriveId !== drv.id))
        ev.dataTransfer.dropEffect = willCopy ? 'copy' : 'move'
      }
    }
    return
  }
  if (hasLocalFileDrag(ev)) {
    ev.preventDefault()
    ev.stopPropagation()
    const validity = checkDriveDropValidity(drv)
    dropDriveId.value = drv.id
    dropDriveForbidden.value = !validity.allowed
    if (ev.dataTransfer) {
      ev.dataTransfer.dropEffect = validity.allowed ? 'copy' : 'none'
    }
  }
}

function handleDriveDragLeave(drv: DriveEntityDTO, ev: DragEvent) {
  if (dropDriveId.value !== drv.id) return
  const rel = ev.relatedTarget as Node | null
  const cur = ev.currentTarget as HTMLElement | null
  if (cur && rel && cur.contains(rel)) return
  dropDriveId.value = ''
  dropDriveForbidden.value = false
}

function handleDriveDrop(drv: DriveEntityDTO, ev: DragEvent) {
  if (isInternalDrag(ev)) {
    ev.preventDefault()
    ev.stopPropagation()
    dropDriveId.value = ''
    dropDriveForbidden.value = false

    const validity = checkDriveDropValidity(drv)
    if (!validity.allowed) {
      emit('dropForbidden', validity.reason)
      return
    }
    const payload = parseDragPayload(ev.dataTransfer)
    if (!payload || payload.paths.length === 0) return
    emit('dropOnTreeTarget', {
      targetDrive: drv,
      targetRelDir: '/',
      sourceDriveId: payload.driveId || '',
      paths: payload.paths,
      copy: Boolean(ev.ctrlKey || (payload.driveId && payload.driveId !== drv.id))
    })
    return
  }
  if (hasLocalFileDrag(ev) && ev.dataTransfer) {
    ev.preventDefault()
    ev.stopPropagation()
    dropDriveId.value = ''
    dropDriveForbidden.value = false
    const validity = checkDriveDropValidity(drv)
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
      drive: drv,
      targetDir: '/',
      captured
    })
  }
}

function openStoragePoolsSheet() {
  emit('openStoragePools')
  if (props.drawerMode) {
    emit('closeDrawer')
  }
}

onMounted(() => {
  window.addEventListener('keydown', handleWindowKeydown)
})
onUnmounted(() => window.removeEventListener('keydown', handleWindowKeydown))
</script>

<template>
  <Teleport to="body" :disabled="!drawerMode">
    <div
      v-if="drawerMode && drawerOpen"
      class="rp-sidebar-backdrop"
      aria-hidden="true"
      @click="emit('closeDrawer')"
    />
  </Teleport>

  <aside
    v-if="!drawerMode || drawerOpen"
    class="rp-sidebar"
    :class="{
      'rp-sidebar--collapsed': !drawerMode && collapsed,
      'rp-sidebar--drawer': drawerMode
    }"
    aria-label="主导航侧栏"
  >
    <div class="rp-sidebar__brand">
      <div
        class="rp-sidebar__brand-main"
        :title="appCommit ? `RockPan ${appVersion} (${appCommit})` : `RockPan ${appVersion}`"
      >
        <span class="rp-sidebar__brand-badge">
          <Cloud :size="16" :stroke-width="1.9" />
        </span>
        <span v-if="drawerMode || !collapsed" class="rp-sidebar__title">RockPan</span>
        <span
          v-if="drawerMode || !collapsed"
          class="rp-sidebar__version rp-tabular"
          aria-label="当前版本"
        >
          {{ appVersion }}
        </span>
      </div>
      <button
        v-if="drawerMode"
        type="button"
        class="rp-sidebar__icon-btn"
        aria-label="关闭侧栏"
        @click="emit('closeDrawer')"
      >
        <X :size="17" :stroke-width="1.6" />
      </button>
      <button
        v-else
        type="button"
        class="rp-sidebar__icon-btn"
        :aria-label="collapsed ? '展开侧边栏' : '收起侧边栏'"
        :title="collapsed ? '展开侧边栏' : '收起侧边栏'"
        @click="emit('toggleCollapse')"
      >
        <PanelLeftOpen v-if="collapsed" :size="16" :stroke-width="1.6" />
        <PanelLeftClose v-else :size="16" :stroke-width="1.6" />
      </button>
    </div>

    <div
      v-if="!drawerMode && collapsed"
      class="rp-sidebar__collapsed-ver rp-tabular"
      :title="appCommit ? `RockPan ${appVersion} (${appCommit})` : `RockPan ${appVersion}`"
      aria-label="当前版本"
    >
      {{ appVersion }}
    </div>

    <div class="rp-sidebar__scroll">
      <section
        v-if="(drawerMode || !collapsed) && favorites.length > 0"
        class="rp-sidebar__favs"
        aria-label="快捷收藏"
      >
        <button
          type="button"
          class="rp-sidebar__fav-header"
          :aria-expanded="favExpanded"
          @click="toggleFavSection"
        >
          <ChevronDown v-if="favExpanded" :size="13" :stroke-width="1.8" />
          <ChevronRight v-else :size="13" :stroke-width="1.8" />
          <Star :size="13" :stroke-width="1.8" class="rp-sidebar__fav-star" />
          <span class="rp-sidebar__fav-title">快捷收藏</span>
          <span class="rp-sidebar__fav-count rp-tabular">{{ favorites.length }}</span>
        </button>

        <ul v-if="favExpanded" class="rp-sidebar__fav-list">
          <li v-for="fav in favorites" :key="favItemKey(fav)" class="rp-sidebar__fav-item">
            <div
              class="rp-sidebar__fav-row"
              :class="{
                'rp-sidebar__fav-row--active': isFavActive(fav),
                'rp-sidebar__fav-row--drop-target': dropFavKey === favItemKey(fav) && !dropFavForbidden,
                'rp-sidebar__fav-row--drop-forbidden': dropFavKey === favItemKey(fav) && dropFavForbidden
              }"
              @dragover="handleFavDragOver(fav, $event)"
              @dragleave="handleFavDragLeave(fav, $event)"
              @drop="handleFavDrop(fav, $event)"
            >
              <button
                type="button"
                class="rp-sidebar__fav-btn"
                :title="`${fav.name}（${fav.drive_name || fav.drive_title} · ${fav.path}）`"
                @click="handleFavoriteClick(fav)"
              >
                <Folder v-if="fav.is_dir" :size="14" :stroke-width="1.7" class="rp-sidebar__fav-icon" />
                <FileIcon v-else :size="14" :stroke-width="1.7" class="rp-sidebar__fav-icon" />
                <span class="rp-sidebar__fav-name">{{ fav.name }}</span>
                <span class="rp-sidebar__fav-drive">{{ fav.drive_name || fav.drive_title }}</span>
              </button>
              <button
                type="button"
                class="rp-sidebar__fav-unpin"
                :aria-label="`取消收藏 ${fav.name}`"
                title="取消收藏"
                @click.stop="emit('removeFavorite', fav)"
              >
                <X :size="12" :stroke-width="1.8" />
              </button>
            </div>
          </li>
        </ul>
      </section>

      <nav class="rp-sidebar__nav" aria-label="网盘目录树">
        <!-- 虚拟统一目录树根节点：全部网盘 -->
        <div
          class="rp-sidebar__root-row"
          :class="{ 'rp-sidebar__root-row--active': isRootActive }"
        >
          <button
            v-if="drawerMode || !collapsed"
            type="button"
            class="rp-sidebar__chevron"
            :aria-expanded="tree.rootExpanded.value"
            :aria-label="tree.rootExpanded.value ? '收起全部网盘列表' : '展开全部网盘列表'"
            @click.stop="tree.toggleRoot()"
          >
            <ChevronDown v-if="tree.rootExpanded.value" :size="14" :stroke-width="1.8" />
            <ChevronRight v-else :size="14" :stroke-width="1.8" />
          </button>
          <button
            type="button"
            class="rp-sidebar__root-btn"
            title="全部网盘总览"
            @click="handleRootClick"
          >
            <Layers :size="16" :stroke-width="1.7" class="rp-sidebar__root-icon" />
            <span v-if="drawerMode || !collapsed" class="rp-sidebar__root-text">全部网盘</span>
            <span
              v-if="(drawerMode || !collapsed) && drives.length > 0"
              class="rp-sidebar__root-count rp-tabular"
            >
              {{ drives.length }}
            </span>
          </button>
        </div>

        <!-- 已展开的网盘与子目录列表 -->
        <div
          v-if="showDriveFilter && tree.rootExpanded.value"
          class="rp-sidebar__filter"
        >
          <Search :size="13" :stroke-width="1.7" class="rp-sidebar__filter-icon" aria-hidden="true" />
          <input
            v-model="driveFilterQuery"
            type="text"
            class="rp-sidebar__filter-input"
            aria-label="筛选已添加网盘"
            placeholder="筛选网盘 / 异常 / 盘符…"
            autocomplete="off"
            spellcheck="false"
            @keydown.escape="driveFilterQuery = ''"
          />
          <button
            v-if="driveFilterQuery"
            type="button"
            class="rp-sidebar__filter-clear"
            aria-label="清空网盘筛选"
            @click="driveFilterQuery = ''"
          >
            <X :size="12" :stroke-width="1.8" />
          </button>
        </div>

        <ul
          v-if="collapsed && !drawerMode ? true : tree.rootExpanded.value"
          class="rp-sidebar__tree-list"
        >
          <li
            v-if="showDriveFilter && filteredRegularDrives.length === 0"
            class="rp-sidebar__tree-status"
          >
            <span>无匹配网盘</span>
            <button
              type="button"
              class="rp-sidebar__tree-retry"
              @click="driveFilterQuery = ''"
            >
              清空
            </button>
          </li>

          <li v-for="drv in filteredRegularDrives" :key="drv.id" class="rp-sidebar__tree-item">
            <div
              class="rp-sidebar__drive-row"
              :class="{
                'rp-sidebar__drive-row--active': isDriveRootActive(drv),
                'rp-sidebar__drive-row--branch': isDriveSelectedAnyDepth(drv) && !isDriveRootActive(drv),
                'rp-sidebar__drive-row--unavailable': getDriveHealth(drv).state === 'err',
                'rp-sidebar__drive-row--warn': getDriveHealth(drv).state === 'warn',
                'rp-sidebar__drive-row--drop-target': dropDriveId === drv.id && !dropDriveForbidden,
                'rp-sidebar__drive-row--drop-forbidden': dropDriveId === drv.id && dropDriveForbidden
              }"
              @dragover="handleDriveDragOver(drv, $event)"
              @dragleave="handleDriveDragLeave(drv, $event)"
              @drop="handleDriveDrop(drv, $event)"
            >
              <button
                v-if="drawerMode || !collapsed"
                type="button"
                class="rp-sidebar__chevron"
                :aria-expanded="tree.isExpanded(driveNodeKey(drv.id))"
                :aria-label="
                  tree.isExpanded(driveNodeKey(drv.id))
                    ? `收起 ${drv.name || drv.driver_title} 子目录`
                    : `展开 ${drv.name || drv.driver_title} 子目录`
                "
                @click.stop="tree.toggleDriveNode(drv.id)"
              >
                <RefreshCw
                  v-if="tree.isLoading(driveNodeKey(drv.id))"
                  :size="12"
                  :stroke-width="1.8"
                  class="rp-sidebar__spin"
                />
                <ChevronDown
                  v-else-if="tree.isExpanded(driveNodeKey(drv.id))"
                  :size="13"
                  :stroke-width="1.8"
                />
                <ChevronRight v-else :size="13" :stroke-width="1.8" />
              </button>

              <button
                type="button"
                class="rp-sidebar__drive-btn"
                :title="driveTooltip(drv)"
                @click="handleDriveClick(drv.id)"
                @auxclick.middle.prevent="emit('openDriveInNewTab', drv.id)"
              >
                <span
                  v-if="drawerMode || !collapsed"
                  class="rp-sidebar__dot"
                  :class="`rp-sidebar__dot--${getDriveHealth(drv).state}`"
                  aria-hidden="true"
                />
                <template v-if="drawerMode || !collapsed">
                  <span class="rp-sidebar__drive-name">{{ drv.name || drv.driver_title }}</span>
                  <span
                    v-if="localUploads.getDriveSyncBadge(drv.id)"
                    class="rp-sidebar__sync-tag"
                    :class="`rp-sidebar__sync-tag--${localUploads.getDriveSyncBadge(drv.id)!.kind}`"
                  >
                    {{ localUploads.getDriveSyncBadge(drv.id)!.kind === 'failed' ? '异常' : '同步中' }}
                  </span>
                  <span
                    v-else-if="drv.letter && drv.mounted && getDriveHealth(drv).state === 'ok'"
                    class="rp-sidebar__letter rp-tabular"
                  >
                    {{ drv.letter }}
                  </span>
                </template>
                <span v-else class="rp-sidebar__collapsed-drive-icon">
                  <HardDrive :size="16" :stroke-width="1.6" />
                  <span
                    v-if="getDriveHealth(drv).state === 'err' || getDriveHealth(drv).state === 'warn'"
                    class="rp-sidebar__collapsed-dot"
                    :class="`rp-sidebar__dot--${getDriveHealth(drv).state}`"
                    aria-hidden="true"
                  />
                </span>
              </button>

              <button
                v-if="(drawerMode || !collapsed) && getDriveHealth(drv).actionKind"
                type="button"
                class="rp-sidebar__quick-fix"
                :class="`rp-sidebar__quick-fix--${getDriveHealth(drv).state}`"
                :disabled="getDriveHealth(drv).actionKind === 'heal' && (healingDriveId === drv.id || probeRunning)"
                :title="getDriveHealth(drv).reason"
                @click.stop="handleDriveQuickAction(drv)"
              >
                {{
                  getDriveHealth(drv).actionKind === 'heal' && healingDriveId === drv.id
                    ? '自愈中'
                    : getDriveHealth(drv).badge
                }}
              </button>
            </div>

            <ul
              v-if="(drawerMode || !collapsed) && tree.isExpanded(driveNodeKey(drv.id))"
              class="rp-sidebar__subtree"
            >
              <li
                v-if="tree.isLoading(driveNodeKey(drv.id)) && !tree.hasLoaded(drv.id, '/')"
                class="rp-sidebar__tree-status"
              >
                正在读取目录…
              </li>
              <li
                v-else-if="tree.getError(drv.id, '/')"
                class="rp-sidebar__tree-status rp-sidebar__tree-status--err"
              >
                <span>{{ tree.getError(drv.id, '/') }}</span>
                <button
                  type="button"
                  class="rp-sidebar__tree-retry"
                  @click.stop="tree.loadChildren(drv.id, '/', true)"
                >
                  重试
                </button>
              </li>
              <li
                v-else-if="tree.hasLoaded(drv.id, '/') && tree.getFolders(drv.id, '/').length === 0"
                class="rp-sidebar__tree-status"
              >
                暂无子文件夹
              </li>
              <DriveTreeNode
                v-for="sub in tree.getFolders(drv.id, '/')"
                :key="sub.path"
                :drive="drv"
                :folder="sub"
                :depth="1"
                :tree="tree"
                :location="location"
                :is-drives-nav="active === 'drives'"
                :internal-drag="internalDrag ?? null"
                @select-folder="handleFolderClick"
                @drop-on-target="emit('dropOnTreeTarget', $event)"
                @drop-forbidden="emit('dropForbidden', $event)"
              />
            </ul>
          </li>

          <template v-if="tempShareDrives.length > 0">
            <li v-if="drawerMode || !collapsed" class="rp-sidebar__sub-label">临时分享</li>
            <li v-for="ts in tempShareDrives" :key="ts.id" class="rp-sidebar__tree-item">
              <div
                class="rp-sidebar__drive-row"
                :class="{
                  'rp-sidebar__drive-row--active': isDriveRootActive(ts),
                  'rp-sidebar__drive-row--branch': isDriveSelectedAnyDepth(ts) && !isDriveRootActive(ts),
                  'rp-sidebar__drive-row--unavailable': isDriveUnavailable(ts),
                  'rp-sidebar__drive-row--drop-target': dropDriveId === ts.id && !dropDriveForbidden,
                  'rp-sidebar__drive-row--drop-forbidden': dropDriveId === ts.id && dropDriveForbidden
                }"
                @dragover="handleDriveDragOver(ts, $event)"
                @dragleave="handleDriveDragLeave(ts, $event)"
                @drop="handleDriveDrop(ts, $event)"
              >
                <button
                  v-if="drawerMode || !collapsed"
                  type="button"
                  class="rp-sidebar__chevron"
                  :aria-expanded="tree.isExpanded(driveNodeKey(ts.id))"
                  :aria-label="
                    tree.isExpanded(driveNodeKey(ts.id))
                      ? `收起 ${ts.name} 子目录`
                      : `展开 ${ts.name} 子目录`
                  "
                  @click.stop="tree.toggleDriveNode(ts.id)"
                >
                  <RefreshCw
                    v-if="tree.isLoading(driveNodeKey(ts.id))"
                    :size="12"
                    :stroke-width="1.8"
                    class="rp-sidebar__spin"
                  />
                  <ChevronDown
                    v-else-if="tree.isExpanded(driveNodeKey(ts.id))"
                    :size="13"
                    :stroke-width="1.8"
                  />
                  <ChevronRight v-else :size="13" :stroke-width="1.8" />
                </button>

                <button
                  type="button"
                  class="rp-sidebar__drive-btn"
                  :title="driveTooltip(ts)"
                  @click="handleDriveClick(ts.id)"
                >
                  <span
                    v-if="drawerMode || !collapsed"
                    class="rp-sidebar__dot"
                    :class="isDriveUnavailable(ts) ? 'rp-sidebar__dot--err' : 'rp-sidebar__dot--ok'"
                    aria-hidden="true"
                  />
                  <template v-if="drawerMode || !collapsed">
                    <span class="rp-sidebar__drive-name">{{ ts.name }}</span>
                    <span
                      v-if="ts.letter && ts.mounted"
                      class="rp-sidebar__letter rp-tabular"
                    >
                      {{ ts.letter }}
                    </span>
                  </template>
                  <HardDrive v-else :size="16" :stroke-width="1.6" />
                </button>
              </div>

              <ul
                v-if="(drawerMode || !collapsed) && tree.isExpanded(driveNodeKey(ts.id))"
                class="rp-sidebar__subtree"
              >
                <li
                  v-if="tree.isLoading(driveNodeKey(ts.id)) && !tree.hasLoaded(ts.id, '/')"
                  class="rp-sidebar__tree-status"
                >
                  正在读取目录…
                </li>
                <li
                  v-else-if="tree.getError(ts.id, '/')"
                  class="rp-sidebar__tree-status rp-sidebar__tree-status--err"
                >
                  <span>{{ tree.getError(ts.id, '/') }}</span>
                  <button
                    type="button"
                    class="rp-sidebar__tree-retry"
                    @click.stop="tree.loadChildren(ts.id, '/', true)"
                  >
                    重试
                  </button>
                </li>
                <li
                  v-else-if="tree.hasLoaded(ts.id, '/') && tree.getFolders(ts.id, '/').length === 0"
                  class="rp-sidebar__tree-status"
                >
                  暂无子文件夹
                </li>
                <DriveTreeNode
                  v-for="sub in tree.getFolders(ts.id, '/')"
                  :key="sub.path"
                  :drive="ts"
                  :folder="sub"
                  :depth="1"
                  :tree="tree"
                  :location="location"
                  :is-drives-nav="active === 'drives'"
                  :internal-drag="internalDrag ?? null"
                  @select-folder="handleFolderClick"
                  @drop-on-target="emit('dropOnTreeTarget', $event)"
                  @drop-forbidden="emit('dropForbidden', $event)"
                />
              </ul>
            </li>
          </template>
        </ul>

        <button
          type="button"
          class="rp-sidebar__add-btn"
          title="添加网盘"
          aria-label="添加网盘"
          @click="emit('addDrive')"
        >
          <Plus :size="15" :stroke-width="1.8" />
          <span v-if="drawerMode || !collapsed">添加网盘</span>
        </button>

        <button
          type="button"
          class="rp-sidebar__add-btn rp-sidebar__pools-btn"
          title="合并池与配额"
          :aria-label="!drawerMode && collapsed ? '合并池与配额' : undefined"
          @click="openStoragePoolsSheet()"
        >
          <Database :size="15" :stroke-width="1.8" />
          <span v-if="drawerMode || !collapsed">合并池与配额</span>
        </button>
      </nav>

      <div
        v-if="drawerMode || !collapsed"
        class="rp-sidebar__section-label rp-sidebar__section-label--spaced"
      >
        工具
      </div>

      <nav class="rp-sidebar__nav" aria-label="工具模块">
        <button
          type="button"
          class="rp-sidebar__item"
          :class="{ 'rp-sidebar__item--active': active === 'transfers' }"
          title="传输与备份"
          @click="handleNavClick('transfers')"
        >
          <ArrowUpDown :size="16" :stroke-width="1.6" />
          <span v-if="drawerMode || !collapsed" class="rp-sidebar__item-text">传输与备份</span>
          <span
            v-if="(drawerMode || !collapsed) && activeTransfersCount > 0"
            class="rp-sidebar__counter rp-tabular"
          >
            {{ activeTransfersCount }}
          </span>
        </button>

        <button
          type="button"
          class="rp-sidebar__item"
          :class="{ 'rp-sidebar__item--active': active === 'share' }"
          title="分享解析"
          @click="handleNavClick('share')"
        >
          <Share2 :size="16" :stroke-width="1.6" />
          <span v-if="drawerMode || !collapsed" class="rp-sidebar__item-text">分享解析</span>
        </button>

        <button
          type="button"
          class="rp-sidebar__item"
          :class="{ 'rp-sidebar__item--active': active === 'dedupe' }"
          title="重复清理"
          @click="handleNavClick('dedupe')"
        >
          <Copy :size="16" :stroke-width="1.6" />
          <span v-if="drawerMode || !collapsed" class="rp-sidebar__item-text">重复清理</span>
        </button>
      </nav>
    </div>

    <footer class="rp-sidebar__footer">
      <button
        type="button"
        class="rp-sidebar__item"
        :class="{ 'rp-sidebar__item--active': active === 'settings' }"
        title="系统设置"
        @click="handleNavClick('settings')"
      >
        <Settings :size="16" :stroke-width="1.6" />
        <span v-if="drawerMode || !collapsed" class="rp-sidebar__item-text">设置</span>
      </button>

      <div v-if="vaultProtected" class="rp-sidebar__util-row">
        <button
          type="button"
          class="rp-sidebar__util-btn"
          aria-label="立即锁定保险箱"
          title="锁定保险箱（清零内存密钥并卸载盘符）"
          @click="emit('lockVault')"
        >
          <Lock :size="15" :stroke-width="1.6" />
        </button>
      </div>
    </footer>
  </aside>
</template>

<style scoped>
.rp-sidebar-backdrop {
  position: fixed;
  inset: 0;
  z-index: 44;
  background-color: var(--color-overlay-backdrop);
}

.rp-sidebar {
  width: 15.75rem;
  flex-shrink: 0;
  display: flex;
  flex-direction: column;
  padding: calc(var(--space-3) + var(--safe-top)) var(--space-2)
    calc(var(--space-3) + var(--safe-bottom)) calc(var(--space-2) + var(--safe-left));
  background-color: var(--color-material-sidebar-solid);
  border-right: 1px solid var(--color-separator);
  min-height: 0;
  transition: width var(--dur-normal) var(--ease-sheet);
}

.rp-sidebar--collapsed {
  width: 4.25rem;
  padding-left: var(--space-2);
  padding-right: var(--space-2);
}

.rp-sidebar--drawer {
  position: fixed;
  top: 0;
  bottom: 0;
  left: 0;
  z-index: 45;
  width: 17.5rem;
  max-width: 82vw;
  box-shadow: var(--shadow-sheet);
}

.rp-sidebar__brand {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-1);
  padding: 0 var(--space-1) var(--space-2);
}

.rp-sidebar__brand-main {
  display: flex;
  align-items: center;
  gap: 0.4375rem;
  min-width: 0;
  padding-left: var(--space-1);
}

.rp-sidebar__brand-badge {
  width: 1.625rem;
  height: 1.625rem;
  border-radius: var(--radius-xs);
  background-color: var(--color-accent);
  color: var(--color-accent-contrast);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  flex-shrink: 0;
}

.rp-sidebar__title {
  font-size: var(--text-title-3);
  font-weight: 700;
  color: var(--color-label-primary);
  letter-spacing: -0.015em;
}

.rp-sidebar__version {
  display: inline-flex;
  align-items: center;
  padding: 0.0625rem var(--space-2);
  border-radius: var(--radius-pill);
  background-color: var(--color-accent);
  color: var(--color-accent-contrast);
  font-size: var(--text-caption);
  font-weight: 700;
  line-height: 1.35;
  white-space: nowrap;
  flex-shrink: 0;
}

.rp-sidebar__collapsed-ver {
  align-self: center;
  margin-bottom: var(--space-2);
  padding: 0.0625rem var(--space-1);
  border-radius: var(--radius-pill);
  background-color: var(--color-accent);
  color: var(--color-accent-contrast);
  font-size: var(--text-caption);
  font-weight: 700;
  line-height: 1.3;
  white-space: nowrap;
  text-align: center;
}

.rp-sidebar__icon-btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  min-width: 2rem;
  min-height: 2rem;
  border: none;
  border-radius: var(--radius-xs);
  background: transparent;
  color: var(--color-label-secondary);
  cursor: pointer;
}

.rp-sidebar__icon-btn:hover {
  background-color: var(--color-bg-hover);
  color: var(--color-label-primary);
}

.rp-sidebar__scroll {
  flex: 1;
  min-height: 0;
  overflow-y: auto;
  display: flex;
  flex-direction: column;
  padding-right: 0.125rem;
}

.rp-sidebar__favs {
  display: flex;
  flex-direction: column;
  gap: 0.125rem;
  margin-bottom: var(--space-2);
  padding-bottom: var(--space-2);
  border-bottom: 1px solid var(--color-separator);
}

.rp-sidebar__fav-header {
  display: flex;
  align-items: center;
  gap: var(--space-1);
  width: 100%;
  min-height: 1.75rem;
  padding: 0 var(--space-1);
  border: none;
  border-radius: var(--radius-xs);
  background: transparent;
  color: var(--color-label-group);
  font-size: var(--text-caption);
  font-weight: 700;
  letter-spacing: 0.03em;
  text-align: left;
  cursor: pointer;
}

.rp-sidebar__fav-header:hover {
  background-color: var(--color-bg-hover);
  color: var(--color-label-primary);
}

.rp-sidebar__fav-star {
  color: var(--color-orange-text);
  flex-shrink: 0;
}

.rp-sidebar__fav-title {
  flex: 1;
  min-width: 0;
}

.rp-sidebar__fav-count {
  padding: 0 0.375rem;
  border-radius: var(--radius-pill);
  background-color: var(--color-bg-subtle);
  border: 1px solid var(--color-separator);
  color: var(--color-label-secondary);
  font-size: var(--text-caption);
  font-weight: 600;
}

.rp-sidebar__fav-list {
  list-style: none;
  margin: 0;
  padding: 0;
  display: flex;
  flex-direction: column;
  gap: 0.125rem;
}

.rp-sidebar__fav-item {
  list-style: none;
}

.rp-sidebar__fav-row {
  display: flex;
  align-items: center;
  gap: 0.125rem;
  border-radius: var(--radius-xs);
  padding: 0 0.125rem;
  transition: background-color var(--dur-fast) var(--ease-press);
}

.rp-sidebar__fav-row:hover {
  background-color: var(--color-bg-hover);
}

.rp-sidebar__fav-row--active {
  background-color: var(--color-bg-active);
}

.rp-sidebar__fav-row--drop-target {
  background-color: var(--color-accent-tint);
  outline: 2px dashed var(--color-accent);
  outline-offset: -2px;
}

.rp-sidebar__fav-row--drop-forbidden {
  background-color: var(--color-red-tint);
  outline: 2px dashed var(--color-red);
  outline-offset: -2px;
}

.rp-sidebar__fav-btn {
  flex: 1;
  min-width: 0;
  min-height: 1.875rem;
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

.rp-sidebar__fav-row--active .rp-sidebar__fav-btn {
  color: var(--color-accent-text);
  font-weight: 600;
}

.rp-sidebar__fav-icon {
  color: var(--color-accent-text);
  flex-shrink: 0;
}

.rp-sidebar__fav-name {
  flex: 1;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.rp-sidebar__fav-drive {
  max-width: 4.5rem;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-size: var(--text-caption);
  color: var(--color-label-secondary);
  flex-shrink: 0;
}

.rp-sidebar__fav-unpin {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 1.5rem;
  height: 1.5rem;
  border: none;
  border-radius: var(--radius-xs);
  background: transparent;
  color: var(--color-label-secondary);
  cursor: pointer;
  flex-shrink: 0;
}

.rp-sidebar__fav-unpin:hover {
  background-color: var(--color-bg-subtle);
  color: var(--color-red-text);
}

.rp-sidebar__section-label {
  padding: var(--space-2) var(--space-2) var(--space-1);
  font-size: var(--text-caption);
  font-weight: 700;
  letter-spacing: 0.04em;
  color: var(--color-label-group);
}

.rp-sidebar__section-label--spaced {
  margin-top: var(--space-3);
}

.rp-sidebar__sub-label {
  list-style: none;
  padding: var(--space-2) var(--space-2) var(--space-1);
  font-size: var(--text-caption);
  font-weight: 600;
  color: var(--color-label-group);
}

.rp-sidebar__nav {
  display: flex;
  flex-direction: column;
  gap: 0.125rem;
}

.rp-sidebar__root-row {
  display: flex;
  align-items: center;
  gap: 0.125rem;
  border-radius: var(--radius-xs);
  padding: 0 0.125rem;
  transition: background-color var(--dur-fast) var(--ease-press);
}

.rp-sidebar__root-row:hover {
  background-color: var(--color-bg-hover);
}

.rp-sidebar__root-row--active {
  background-color: var(--color-bg-active);
}

.rp-sidebar__root-btn {
  flex: 1;
  min-width: 0;
  min-height: 2.125rem;
  display: flex;
  align-items: center;
  gap: var(--space-2);
  padding: 0 var(--space-1);
  border: none;
  border-radius: var(--radius-xs);
  background: transparent;
  color: var(--color-label-primary);
  font-size: var(--text-subheadline);
  font-weight: 600;
  text-align: left;
  cursor: pointer;
}

.rp-sidebar__root-row--active .rp-sidebar__root-btn {
  color: var(--color-accent-text);
}

.rp-sidebar__root-icon {
  color: var(--color-accent-text);
  flex-shrink: 0;
}

.rp-sidebar__root-text {
  flex: 1;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.rp-sidebar__root-count {
  padding: 0 0.375rem;
  border-radius: var(--radius-pill);
  background-color: var(--color-bg-subtle);
  border: 1px solid var(--color-separator);
  color: var(--color-label-secondary);
  font-size: var(--text-caption);
  font-weight: 600;
}

.rp-sidebar__tree-list {
  list-style: none;
  margin: 0.125rem 0 0;
  padding: 0 0 0 var(--space-1);
  display: flex;
  flex-direction: column;
  gap: 0.125rem;
}

.rp-sidebar--collapsed .rp-sidebar__tree-list {
  padding-left: 0;
}

.rp-sidebar__tree-item {
  list-style: none;
  margin: 0;
  padding: 0;
}

.rp-sidebar__chevron {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 1.375rem;
  height: 1.5rem;
  border: none;
  border-radius: var(--radius-xs);
  background: transparent;
  color: var(--color-label-secondary);
  cursor: pointer;
  flex-shrink: 0;
}

.rp-sidebar__chevron:hover {
  background-color: var(--color-bg-hover);
  color: var(--color-label-primary);
}

.rp-sidebar__drive-row {
  display: flex;
  align-items: center;
  gap: 0.125rem;
  padding: 0 0.125rem;
  border-radius: var(--radius-xs);
  transition: background-color var(--dur-fast) var(--ease-press);
}

.rp-sidebar__drive-row:hover {
  background-color: var(--color-bg-hover);
}

.rp-sidebar__drive-row--active {
  background-color: var(--color-bg-active);
}

.rp-sidebar__drive-row--branch {
  background-color: var(--color-bg-subtle);
}

.rp-sidebar__drive-row--drop-target {
  background-color: var(--color-accent-tint);
  outline: 2px dashed var(--color-accent);
  outline-offset: -2px;
}

.rp-sidebar__drive-row--drop-forbidden {
  background-color: var(--color-red-tint);
  outline: 2px dashed var(--color-red);
  outline-offset: -2px;
}

.rp-sidebar__drive-btn {
  flex: 1;
  min-width: 0;
  min-height: 2.125rem;
  display: flex;
  align-items: center;
  gap: 0.4375rem;
  padding: 0 var(--space-1);
  border: none;
  border-radius: var(--radius-xs);
  background: transparent;
  color: var(--color-label-primary);
  font-size: var(--text-subheadline);
  font-weight: 500;
  text-align: left;
  cursor: pointer;
}

.rp-sidebar--collapsed .rp-sidebar__root-btn,
.rp-sidebar--collapsed .rp-sidebar__drive-btn,
.rp-sidebar--collapsed .rp-sidebar__add-btn,
.rp-sidebar--collapsed .rp-sidebar__item {
  justify-content: center;
  padding: 0;
  min-height: 2.375rem;
}

.rp-sidebar__drive-row--active .rp-sidebar__drive-btn {
  color: var(--color-accent-text);
  font-weight: 600;
}

.rp-sidebar__drive-row--unavailable .rp-sidebar__drive-btn {
  color: var(--color-red-text);
}

.rp-sidebar__drive-row--unavailable.rp-sidebar__drive-row--active {
  background-color: var(--color-red-tint);
}

.rp-sidebar__drive-row--unavailable.rp-sidebar__drive-row--active .rp-sidebar__drive-btn {
  color: var(--color-red-text);
  font-weight: 600;
}

.rp-sidebar__drive-row--unavailable .rp-sidebar__letter {
  color: var(--color-red-text);
  border-color: var(--color-red);
}

.rp-sidebar__drive-name {
  flex: 1;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.rp-sidebar__letter {
  padding: 0.0625rem 0.375rem;
  border-radius: var(--radius-xs);
  background-color: var(--color-bg-tertiary);
  border: 1px solid var(--color-separator);
  color: var(--color-label-secondary);
  font-family: var(--font-mono);
  font-size: var(--text-caption);
  font-weight: 700;
  flex-shrink: 0;
}

.rp-sidebar__subtree {
  list-style: none;
  margin: 0.125rem 0 0.25rem 0.6875rem;
  padding: 0 0 0 0.25rem;
  border-left: 1px solid var(--color-tree-guide);
  display: flex;
  flex-direction: column;
  gap: 0.0625rem;
}

.rp-sidebar__tree-status {
  list-style: none;
  display: flex;
  align-items: center;
  gap: var(--space-2);
  padding: 0.1875rem var(--space-2);
  font-size: var(--text-caption);
  color: var(--color-label-secondary);
}

.rp-sidebar__tree-status--err {
  color: var(--color-red-text);
}

.rp-sidebar__tree-retry {
  border: none;
  background: transparent;
  color: var(--color-accent-text);
  font-size: var(--text-caption);
  font-weight: 600;
  cursor: pointer;
  padding: 0;
}

.rp-sidebar__add-btn {
  display: flex;
  align-items: center;
  gap: var(--space-2);
  width: 100%;
  min-height: 2.125rem;
  padding: 0 var(--space-2);
  border: 1px dashed var(--color-separator-strong);
  border-radius: var(--radius-xs);
  background: transparent;
  color: var(--color-accent-text);
  font-size: var(--text-footnote);
  font-weight: 600;
  cursor: pointer;
  margin-top: var(--space-2);
  transition: background-color var(--dur-fast) var(--ease-press),
    border-color var(--dur-fast) var(--ease-press);
}

.rp-sidebar__add-btn:hover {
  background-color: var(--color-accent-tint);
  border-color: var(--color-accent);
}

.rp-sidebar__pools-btn {
  margin-top: var(--space-1);
  border-style: solid;
  border-color: var(--color-separator);
  background-color: var(--color-bg-tertiary);
  color: var(--color-label-primary);
}

.rp-sidebar__pools-btn:hover {
  background-color: var(--color-bg-hover);
  border-color: var(--color-separator-strong);
}

.rp-sidebar__item {
  display: flex;
  align-items: center;
  gap: var(--space-2);
  width: 100%;
  min-height: 2.125rem;
  padding: 0 var(--space-2);
  border: none;
  border-radius: var(--radius-xs);
  background-color: transparent;
  color: var(--color-label-primary);
  font-size: var(--text-subheadline);
  font-weight: 500;
  text-align: left;
  cursor: pointer;
  transition: background-color var(--dur-fast) var(--ease-press),
    color var(--dur-fast) var(--ease-press);
}

.rp-sidebar__item:hover {
  background-color: var(--color-bg-hover);
}

.rp-sidebar__item--active {
  background-color: var(--color-bg-active);
  color: var(--color-accent-text);
  font-weight: 600;
}

.rp-sidebar__item-text {
  flex: 1;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.rp-sidebar__counter {
  padding: 0.0625rem var(--space-2);
  border-radius: var(--radius-pill);
  background-color: var(--color-accent);
  color: var(--color-accent-contrast);
  font-size: var(--text-caption);
  font-weight: 700;
}

.rp-sidebar__dot {
  width: 0.4375rem;
  height: 0.4375rem;
  border-radius: var(--radius-pill);
  flex-shrink: 0;
}

.rp-sidebar__dot--ok {
  background-color: var(--color-green);
}

.rp-sidebar__dot--warn {
  background-color: var(--color-orange);
}

.rp-sidebar__dot--err {
  background-color: var(--color-red);
}

.rp-sidebar__dot--idle {
  background-color: var(--color-label-tertiary);
}

.rp-sidebar__filter {
  display: flex;
  align-items: center;
  gap: 0.25rem;
  margin: var(--space-1) 0 0;
  padding: 0 var(--space-2);
  min-height: 1.75rem;
  border-radius: var(--radius-xs);
  border: 1px solid var(--color-separator);
  background-color: var(--color-bg-tertiary);
}

.rp-sidebar__filter:focus-within {
  border-color: var(--color-accent);
}

.rp-sidebar__filter-icon {
  color: var(--color-label-tertiary);
  flex-shrink: 0;
}

.rp-sidebar__filter-input {
  flex: 1;
  min-width: 0;
  border: none;
  background: transparent;
  color: var(--color-label-primary);
  font-size: var(--text-caption);
  outline: none;
  padding: 0.1875rem 0;
}

.rp-sidebar__filter-input::placeholder {
  color: var(--color-label-tertiary);
}

.rp-sidebar__filter-clear {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 1.25rem;
  height: 1.25rem;
  border: none;
  border-radius: var(--radius-xs);
  background: transparent;
  color: var(--color-label-secondary);
  cursor: pointer;
  flex-shrink: 0;
}

.rp-sidebar__filter-clear:hover {
  background-color: var(--color-bg-hover);
  color: var(--color-label-primary);
}

.rp-sidebar__drive-row--warn .rp-sidebar__drive-btn {
  color: var(--color-orange-text);
}

.rp-sidebar__collapsed-drive-icon {
  position: relative;
  display: inline-flex;
  align-items: center;
  justify-content: center;
}

.rp-sidebar__collapsed-dot {
  position: absolute;
  top: -0.1875rem;
  right: -0.25rem;
  width: 0.4375rem;
  height: 0.4375rem;
  border-radius: var(--radius-pill);
  border: 1px solid var(--color-material-sidebar-solid);
}

.rp-sidebar__quick-fix {
  flex-shrink: 0;
  height: 1.25rem;
  padding: 0 0.375rem;
  border: none;
  border-radius: var(--radius-pill);
  font-size: var(--text-caption);
  font-weight: 700;
  line-height: 1;
  white-space: nowrap;
  cursor: pointer;
}

.rp-sidebar__quick-fix:disabled {
  opacity: 0.55;
  cursor: not-allowed;
}

.rp-sidebar__quick-fix--err {
  background-color: var(--color-red-tint);
  color: var(--color-red-text);
}

.rp-sidebar__quick-fix--warn {
  background-color: var(--color-orange-tint);
  color: var(--color-orange-text);
}

.rp-sidebar__footer {
  margin-top: auto;
  padding-top: var(--space-2);
  border-top: 1px solid var(--color-separator);
  display: flex;
  flex-direction: column;
  gap: 0.25rem;
}

.rp-sidebar__util-row {
  display: flex;
  align-items: center;
  justify-content: center;
  gap: var(--space-1);
  padding-top: 0.125rem;
}

.rp-sidebar--collapsed .rp-sidebar__util-row {
  flex-direction: column;
}

.rp-sidebar__util-btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  min-width: 2rem;
  min-height: 2rem;
  border: 1px solid transparent;
  border-radius: var(--radius-xs);
  background: transparent;
  color: var(--color-label-secondary);
  cursor: pointer;
  transition: background-color var(--dur-fast) var(--ease-press),
    color var(--dur-fast) var(--ease-press);
}

.rp-sidebar__util-btn:hover {
  background-color: var(--color-bg-hover);
  color: var(--color-label-primary);
}

.rp-sidebar__util-btn--active {
  background-color: var(--color-bg-active);
  color: var(--color-accent-text);
}

.rp-sidebar__sync-tag {
  padding: 0 0.3125rem;
  border-radius: var(--radius-pill);
  font-size: var(--text-caption);
  font-weight: 700;
  line-height: 1.3;
  white-space: nowrap;
  flex-shrink: 0;
}

.rp-sidebar__sync-tag--scanning,
.rp-sidebar__sync-tag--syncing {
  background-color: var(--color-accent-tint);
  color: var(--color-accent-text);
}

.rp-sidebar__sync-tag--failed {
  background-color: var(--color-red-tint);
  color: var(--color-red-text);
}

.rp-sidebar__spin {
  animation: rp-sidebar-rotate 0.9s linear infinite;
}

@keyframes rp-sidebar-rotate {
  from {
    transform: rotate(0deg);
  }
  to {
    transform: rotate(360deg);
  }
}
</style>
