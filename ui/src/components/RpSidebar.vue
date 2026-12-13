<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import {
  ArrowUpDown,
  Clock,
  Cloud,
  HardDrive,
  Lock,
  Minimize2,
  PanelLeftClose,
  PanelLeftOpen,
  Pin,
  Plus,
  Settings,
  Share2,
  SlidersHorizontal,
  X
} from 'lucide-vue-next'
import type { DriveEntityDTO, XferEngineSummary } from '../api/client'
import type { InternalDragPayload } from './RpVirtualFileList.vue'

export type NavKey = 'drives' | 'transfers' | 'share' | 'settings'

const ROCKPAN_DRAG_MIME = 'application/x-rockpan-entries'

const props = withDefaults(
  defineProps<{
    active: NavKey
    drives: DriveEntityDTO[]
    selectedDriveId: string
    activeTransfersCount?: number
    xferSummary?: XferEngineSummary | null
    collapsed?: boolean
    drawerMode?: boolean
    drawerOpen?: boolean
    internalDrag?: InternalDragPayload | null
    vaultProtected?: boolean
    desktopBridgeReady?: boolean
    minimizeToTray?: boolean
  }>(),
  {
    activeTransfersCount: 0,
    xferSummary: null,
    collapsed: false,
    drawerMode: false,
    drawerOpen: false,
    internalDrag: null,
    vaultProtected: false,
    desktopBridgeReady: false,
    minimizeToTray: false
  }
)

const emit = defineEmits<{
  select: [key: NavKey]
  selectDrive: [driveId: string]
  addDrive: []
  openDriveSettings: [driveId: string]
  toggleCollapse: []
  closeDrawer: []
  lockVault: []
  toggleMinimizeToTray: []
  enterMiniMode: []
  dropOnDrive: [
    payload: {
      targetDrive: DriveEntityDTO
      sourceDriveId: string
      paths: string[]
      copy: boolean
    }
  ]
  dropForbidden: [reason: string]
}>()

const dropDriveId = ref('')
const dropDriveForbidden = ref(false)

const regularDrives = computed(() => props.drives.filter((d) => !d.is_temp_share))
const tempShareDrives = computed(() => props.drives.filter((d) => d.is_temp_share))

function statusDotClass(d: DriveEntityDTO): string {
  if (d.status === 'need_relogin' || d.status === 'error') {
    return 'rp-sidebar__dot--err'
  }
  if (d.probe?.alert_active || d.status === 'warn' || d.status === 'degraded') {
    return 'rp-sidebar__dot--warn'
  }
  if (d.mounted || d.status === 'ok' || d.status === 'ready') {
    return 'rp-sidebar__dot--ok'
  }
  return 'rp-sidebar__dot--idle'
}

function formatTempShareRemaining(expiresAt?: number): string {
  if (!expiresAt) return '临时 7天'
  const diffSec = expiresAt - Math.floor(Date.now() / 1000)
  if (diffSec <= 0) return '已过期'
  const hours = Math.ceil(diffSec / 3600)
  if (hours < 24) return `剩${hours}h`
  const days = Math.ceil(hours / 24)
  return `剩${days}天`
}

function formatCompactRate(bps?: number): string {
  if (!bps || bps <= 0) return '0 B/s'
  const units = ['B/s', 'KB/s', 'MB/s', 'GB/s']
  let idx = 0
  let val = bps
  while (val >= 1024 && idx < units.length - 1) {
    val /= 1024
    idx++
  }
  return `${val.toFixed(idx <= 1 ? 0 : 1)} ${units[idx]}`
}

function handleDriveClick(driveId: string) {
  emit('selectDrive', driveId)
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
  if (drv.read_only) {
    return {
      allowed: false,
      reason: drv.permissions?.read_only_reason || '目标网盘为只读模式，禁止拖入文件'
    }
  }
  if (drv.permissions?.read_only_reason) {
    return { allowed: false, reason: drv.permissions.read_only_reason }
  }
  if (drv.permissions && !drv.permissions.can_upload && !drv.permissions.can_mkdir) {
    return { allowed: false, reason: '目标网盘不支持写入，无法接受拖入文件' }
  }
  return { allowed: true, reason: '' }
}

function handleDriveDragOver(drv: DriveEntityDTO, ev: DragEvent) {
  if (!isInternalDrag(ev)) return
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
  if (!isInternalDrag(ev)) return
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
  emit('dropOnDrive', {
    targetDrive: drv,
    sourceDriveId: payload.driveId || '',
    paths: payload.paths,
    copy: Boolean(ev.ctrlKey || (payload.driveId && payload.driveId !== drv.id))
  })
}

onMounted(() => window.addEventListener('keydown', handleWindowKeydown))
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
      <div class="rp-sidebar__brand-main">
        <Cloud :size="20" :stroke-width="1.8" class="rp-sidebar__brand-icon" />
        <span v-if="drawerMode || !collapsed" class="rp-sidebar__title">RockPan</span>
      </div>
      <button
        v-if="drawerMode"
        type="button"
        class="rp-sidebar__icon-btn"
        aria-label="关闭侧栏"
        @click="emit('closeDrawer')"
      >
        <X :size="18" :stroke-width="1.6" />
      </button>
      <button
        v-else
        type="button"
        class="rp-sidebar__icon-btn"
        :aria-label="collapsed ? '展开侧边栏' : '收起侧边栏'"
        :title="collapsed ? '展开侧边栏' : '收起侧边栏'"
        @click="emit('toggleCollapse')"
      >
        <PanelLeftOpen v-if="collapsed" :size="17" :stroke-width="1.6" />
        <PanelLeftClose v-else :size="17" :stroke-width="1.6" />
      </button>
    </div>

    <div class="rp-sidebar__scroll">
      <div v-if="drawerMode || !collapsed" class="rp-sidebar__section-label">我的网盘</div>

      <nav class="rp-sidebar__nav" aria-label="网盘列表">
        <div
          v-for="drv in regularDrives"
          :key="drv.id"
          class="rp-sidebar__drive-row"
          :class="{
            'rp-sidebar__drive-row--active': active === 'drives' && selectedDriveId === drv.id,
            'rp-sidebar__drive-row--drop-target': dropDriveId === drv.id && !dropDriveForbidden,
            'rp-sidebar__drive-row--drop-forbidden': dropDriveId === drv.id && dropDriveForbidden
          }"
          @dragover="handleDriveDragOver(drv, $event)"
          @dragleave="handleDriveDragLeave(drv, $event)"
          @drop="handleDriveDrop(drv, $event)"
        >
          <button
            type="button"
            class="rp-sidebar__drive-btn"
            :title="drv.name || drv.driver_title"
            @click="handleDriveClick(drv.id)"
          >
            <span class="rp-sidebar__dot" :class="statusDotClass(drv)" />
            <template v-if="drawerMode || !collapsed">
              <span class="rp-sidebar__drive-name">{{ drv.name || drv.driver_title }}</span>
              <Lock
                v-if="drv.crypt?.enabled"
                :size="13"
                :stroke-width="1.7"
                class="rp-sidebar__crypt-icon"
                aria-label="已启用私密保险箱"
              />
              <span
                v-if="drv.letter && drv.mounted"
                class="rp-sidebar__letter rp-tabular"
                title="已挂载本地盘符"
              >
                {{ drv.letter }}
              </span>
            </template>
            <HardDrive v-else :size="16" :stroke-width="1.6" />
          </button>
          <button
            v-if="drawerMode || !collapsed"
            type="button"
            class="rp-sidebar__gear-btn"
            :aria-label="`${drv.name || drv.driver_title} 设置`"
            title="网盘设置"
            @click.stop="emit('openDriveSettings', drv.id)"
          >
            <SlidersHorizontal :size="14" :stroke-width="1.6" />
          </button>
        </div>

        <template v-if="tempShareDrives.length > 0">
          <div v-if="drawerMode || !collapsed" class="rp-sidebar__sub-label">临时分享挂载</div>
          <div
            v-for="ts in tempShareDrives"
            :key="ts.id"
            class="rp-sidebar__drive-row"
            :class="{
              'rp-sidebar__drive-row--active': active === 'drives' && selectedDriveId === ts.id,
              'rp-sidebar__drive-row--drop-target': dropDriveId === ts.id && !dropDriveForbidden,
              'rp-sidebar__drive-row--drop-forbidden': dropDriveId === ts.id && dropDriveForbidden
            }"
            @dragover="handleDriveDragOver(ts, $event)"
            @dragleave="handleDriveDragLeave(ts, $event)"
            @drop="handleDriveDrop(ts, $event)"
          >
            <button
              type="button"
              class="rp-sidebar__drive-btn"
              :title="ts.name"
              @click="handleDriveClick(ts.id)"
            >
              <Clock :size="15" :stroke-width="1.6" class="rp-sidebar__temp-icon" />
              <template v-if="drawerMode || !collapsed">
                <span class="rp-sidebar__drive-name">{{ ts.name }}</span>
                <span class="rp-sidebar__expiry rp-tabular">
                  {{ formatTempShareRemaining(ts.expires_at) }}
                </span>
              </template>
            </button>
            <button
              v-if="drawerMode || !collapsed"
              type="button"
              class="rp-sidebar__gear-btn"
              :aria-label="`${ts.name} 管理`"
              title="管理临时挂载"
              @click.stop="emit('openDriveSettings', ts.id)"
            >
              <SlidersHorizontal :size="14" :stroke-width="1.6" />
            </button>
          </div>
        </template>

        <button
          type="button"
          class="rp-sidebar__add-btn"
          :title="'添加网盘'"
          @click="emit('addDrive')"
        >
          <Plus :size="17" :stroke-width="1.8" />
          <span v-if="drawerMode || !collapsed">添加网盘</span>
        </button>
      </nav>

      <div v-if="drawerMode || !collapsed" class="rp-sidebar__section-label rp-sidebar__section-label--spaced">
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
          <ArrowUpDown :size="18" :stroke-width="1.6" />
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
          <Share2 :size="18" :stroke-width="1.6" />
          <span v-if="drawerMode || !collapsed" class="rp-sidebar__item-text">分享解析</span>
        </button>
      </nav>
    </div>

    <footer class="rp-sidebar__footer">
      <button
        type="button"
        class="rp-sidebar__speed-pill rp-tabular"
        title="点击查看实时传输详情"
        @click="handleNavClick('transfers')"
      >
        <template v-if="drawerMode || !collapsed">
          <span>↓ {{ formatCompactRate(xferSummary?.total_download_bps) }}</span>
          <span class="rp-sidebar__speed-sep">·</span>
          <span>↑ {{ formatCompactRate(xferSummary?.total_upload_bps) }}</span>
        </template>
        <ArrowUpDown v-else :size="16" :stroke-width="1.6" />
      </button>

      <button
        type="button"
        class="rp-sidebar__item"
        :class="{ 'rp-sidebar__item--active': active === 'settings' }"
        title="系统设置"
        @click="handleNavClick('settings')"
      >
        <Settings :size="18" :stroke-width="1.6" />
        <span v-if="drawerMode || !collapsed" class="rp-sidebar__item-text">设置</span>
      </button>

      <div v-if="vaultProtected || desktopBridgeReady" class="rp-sidebar__util-row">
        <button
          v-if="vaultProtected"
          type="button"
          class="rp-sidebar__util-btn"
          aria-label="立即锁定保险箱"
          title="锁定保险箱（清零内存密钥并卸载盘符）"
          @click="emit('lockVault')"
        >
          <Lock :size="15" :stroke-width="1.6" />
        </button>
        <template v-if="desktopBridgeReady">
          <button
            type="button"
            class="rp-sidebar__util-btn"
            :class="{ 'rp-sidebar__util-btn--active': minimizeToTray }"
            :aria-pressed="minimizeToTray"
            aria-label="关闭按钮最小化到系统托盘"
            :title="minimizeToTray ? '关闭时最小化到托盘（已开启）' : '关闭时直接退出（点击改为最小化到托盘）'"
            @click="emit('toggleMinimizeToTray')"
          >
            <Pin :size="15" :stroke-width="1.6" />
          </button>
          <button
            type="button"
            class="rp-sidebar__util-btn"
            aria-label="切换为迷你网速悬浮窗"
            title="切换迷你网速窗"
            @click="emit('enterMiniMode')"
          >
            <Minimize2 :size="15" :stroke-width="1.6" />
          </button>
        </template>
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
  width: 16rem;
  flex-shrink: 0;
  display: flex;
  flex-direction: column;
  padding: calc(var(--space-3) + var(--safe-top)) var(--space-3)
    calc(var(--space-3) + var(--safe-bottom)) calc(var(--space-3) + var(--safe-left));
  background-color: var(--color-material-glass);
  backdrop-filter: blur(20px) saturate(180%);
  border-right: 1px solid var(--color-separator);
  min-height: 0;
  transition: width var(--dur-normal) var(--ease-sheet);
}

.rp-sidebar--collapsed {
  width: 4.5rem;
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
  gap: var(--space-2);
  padding: var(--space-1) var(--space-1) var(--space-3);
}

.rp-sidebar__brand-main {
  display: flex;
  align-items: center;
  gap: var(--space-2);
  min-width: 0;
  padding-left: var(--space-1);
}

.rp-sidebar__brand-icon {
  color: var(--color-accent-text);
  flex-shrink: 0;
}

.rp-sidebar__title {
  font-size: var(--text-title-2);
  font-weight: 700;
  color: var(--color-label-primary);
  letter-spacing: -0.01em;
}

.rp-sidebar__icon-btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  min-width: 2.75rem;
  min-height: 2.75rem;
  border: none;
  border-radius: var(--radius-xs);
  background: transparent;
  color: var(--color-label-secondary);
  cursor: pointer;
}

.rp-sidebar__icon-btn:hover {
  background-color: var(--color-bg-secondary);
  color: var(--color-label-primary);
}

.rp-sidebar__scroll {
  flex: 1;
  min-height: 0;
  overflow-y: auto;
  display: flex;
  flex-direction: column;
}

.rp-sidebar__section-label {
  padding: var(--space-2) var(--space-2) var(--space-1);
  font-size: var(--text-caption);
  font-weight: 700;
  letter-spacing: 0.03em;
  color: var(--color-label-group);
}

.rp-sidebar__section-label--spaced {
  margin-top: var(--space-4);
}

.rp-sidebar__sub-label {
  padding: var(--space-2) var(--space-2) var(--space-1);
  font-size: var(--text-caption);
  font-weight: 600;
  color: var(--color-label-group);
}

.rp-sidebar__nav {
  display: flex;
  flex-direction: column;
  gap: var(--space-1);
}

.rp-sidebar__drive-row {
  display: flex;
  align-items: center;
  border-radius: var(--radius-sm);
  transition: background-color var(--dur-fast) var(--ease-press);
}

.rp-sidebar__drive-row:hover {
  background-color: var(--color-bg-secondary);
}

.rp-sidebar__drive-row--active {
  background-color: var(--color-accent-tint);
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
  min-height: 2.75rem;
  display: flex;
  align-items: center;
  gap: var(--space-2);
  padding: 0 var(--space-2);
  border: none;
  border-radius: var(--radius-sm);
  background: transparent;
  color: var(--color-label-primary);
  font-size: var(--text-body);
  font-weight: 500;
  text-align: left;
  cursor: pointer;
}

.rp-sidebar--collapsed .rp-sidebar__drive-btn,
.rp-sidebar--collapsed .rp-sidebar__add-btn,
.rp-sidebar--collapsed .rp-sidebar__item {
  justify-content: center;
  padding: 0;
}

.rp-sidebar__drive-row--active .rp-sidebar__drive-btn {
  color: var(--color-accent-text);
  font-weight: 600;
}

.rp-sidebar__drive-name {
  flex: 1;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.rp-sidebar__crypt-icon {
  color: var(--color-accent-text);
  flex-shrink: 0;
}

.rp-sidebar__temp-icon {
  color: var(--color-orange-text);
  flex-shrink: 0;
}

.rp-sidebar__letter {
  padding: 0.0625rem var(--space-2);
  border-radius: var(--radius-xs);
  background-color: var(--color-bg-tertiary);
  border: 1px solid var(--color-separator);
  color: var(--color-label-secondary);
  font-size: var(--text-caption);
  font-weight: 700;
  flex-shrink: 0;
}

.rp-sidebar__expiry {
  padding: 0.0625rem var(--space-2);
  border-radius: var(--radius-pill);
  background-color: var(--color-orange-tint);
  color: var(--color-orange-text);
  font-size: var(--text-caption);
  font-weight: 600;
  flex-shrink: 0;
}

.rp-sidebar__gear-btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  min-width: 2.75rem;
  min-height: 2.75rem;
  border: none;
  border-radius: var(--radius-sm);
  background: transparent;
  color: var(--color-label-secondary);
  cursor: pointer;
  flex-shrink: 0;
}

.rp-sidebar__gear-btn:hover {
  color: var(--color-label-primary);
}

.rp-sidebar__add-btn {
  display: flex;
  align-items: center;
  gap: var(--space-2);
  width: 100%;
  min-height: 2.75rem;
  padding: 0 var(--space-2);
  border: 1px dashed var(--color-separator);
  border-radius: var(--radius-sm);
  background: transparent;
  color: var(--color-accent-text);
  font-size: var(--text-subheadline);
  font-weight: 600;
  cursor: pointer;
  margin-top: var(--space-1);
}

.rp-sidebar__add-btn:hover {
  background-color: var(--color-accent-tint);
}

.rp-sidebar__item {
  display: flex;
  align-items: center;
  gap: var(--space-3);
  width: 100%;
  min-height: 2.75rem;
  padding: 0 var(--space-3);
  border: none;
  border-radius: var(--radius-sm);
  background-color: transparent;
  color: var(--color-label-primary);
  font-size: var(--text-body);
  font-weight: 500;
  text-align: left;
  cursor: pointer;
  transition: background-color var(--dur-fast) var(--ease-press),
    color var(--dur-fast) var(--ease-press);
}

.rp-sidebar__item:hover {
  background-color: var(--color-bg-secondary);
}

.rp-sidebar__item--active {
  background-color: var(--color-accent-tint);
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
  padding: 0.125rem var(--space-2);
  border-radius: var(--radius-pill);
  background-color: var(--color-accent);
  color: var(--color-accent-contrast);
  font-size: var(--text-caption);
  font-weight: 700;
}

.rp-sidebar__dot {
  width: 0.5rem;
  height: 0.5rem;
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
  background-color: var(--color-gray);
}

.rp-sidebar__footer {
  margin-top: auto;
  padding-top: var(--space-2);
  border-top: 1px solid var(--color-separator);
  display: flex;
  flex-direction: column;
  gap: var(--space-1);
}

.rp-sidebar__speed-pill {
  display: flex;
  align-items: center;
  justify-content: center;
  gap: var(--space-2);
  min-height: 2.25rem;
  padding: var(--space-1) var(--space-2);
  border: 1px solid var(--color-separator);
  border-radius: var(--radius-pill);
  background-color: var(--color-bg-tertiary);
  color: var(--color-label-secondary);
  font-size: var(--text-caption);
  font-weight: 600;
  cursor: pointer;
}

.rp-sidebar__speed-pill:hover {
  color: var(--color-label-primary);
  background-color: var(--color-bg-secondary);
}

.rp-sidebar__speed-sep {
  color: var(--color-label-group);
}

.rp-sidebar__util-row {
  display: flex;
  align-items: center;
  justify-content: center;
  gap: var(--space-1);
  padding-top: var(--space-1);
}

.rp-sidebar--collapsed .rp-sidebar__util-row {
  flex-direction: column;
}

.rp-sidebar__util-btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  min-width: 2.25rem;
  min-height: 2.25rem;
  border: 1px solid transparent;
  border-radius: var(--radius-xs);
  background: transparent;
  color: var(--color-label-secondary);
  cursor: pointer;
  transition: background-color var(--dur-fast) var(--ease-press),
    color var(--dur-fast) var(--ease-press);
}

.rp-sidebar__util-btn:hover {
  background-color: var(--color-bg-secondary);
  color: var(--color-label-primary);
}

.rp-sidebar__util-btn--active {
  background-color: var(--color-accent-tint);
  color: var(--color-accent-text);
}

.rp-sidebar__util-btn:focus-visible {
  outline: 2px solid var(--color-focus);
  outline-offset: 2px;
}
</style>
