<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import {
  AlertTriangle,
  ArrowUpDown,
  FolderOpen,
  HardDrive,
  Lock,
  PictureInPicture2,
  Pin,
  Power,
  PowerOff,
  RefreshCw,
  ShieldAlert,
  SlidersHorizontal,
  Wrench
} from 'lucide-vue-next'
import type { DriveEntityDTO, ProbeAccountSnapshot, XferEngineSummary } from '../api/client'

const props = withDefaults(
  defineProps<{
    xferSummary?: XferEngineSummary | null
    activeTransfersCount?: number
    mountedCount?: number
    totalDrivesCount?: number
    drives?: DriveEntityDTO[]
    mountBackend?: string
    probeAlertsCount?: number
    probeExpiringCount?: number
    probeWarnings?: ProbeAccountSnapshot[]
    probeRunning?: boolean
    healingDriveId?: string
    mountingDriveId?: string
    healthPopoverTrigger?: number
    hasMountIssue?: boolean
    desktopBridgeReady?: boolean
    miniMode?: boolean
    alwaysOnTop?: boolean
    batchMountBusy?: boolean
    mediaYieldActive?: boolean
    vaultProtected?: boolean
  }>(),
  {
    xferSummary: null,
    activeTransfersCount: 0,
    mountedCount: 0,
    totalDrivesCount: 0,
    drives: () => [],
    mountBackend: '',
    probeAlertsCount: 0,
    probeExpiringCount: 0,
    probeWarnings: () => [],
    probeRunning: false,
    healingDriveId: '',
    mountingDriveId: '',
    healthPopoverTrigger: 0,
    hasMountIssue: false,
    desktopBridgeReady: false,
    miniMode: false,
    alwaysOnTop: false,
    batchMountBusy: false,
    mediaYieldActive: false,
    vaultProtected: false
  }
)

const emit = defineEmits<{
  openTransfers: []
  openAlerts: []
  openMountFix: []
  openDrives: []
  selectDrive: [driveId: string]
  openDriveInNewTab: [driveId: string]
  mountDrive: [driveId: string]
  openDriveExplorer: [drive: DriveEntityDTO]
  healDrive: [driveId: string]
  healAllDrives: []
  reloginDrive: [driver: string]
  openDriveSettings: [driveId: string]
  mountAllDrives: []
  unmountAllDrives: []
  toggleMiniMode: []
  toggleAlwaysOnTop: []
  lockVault: []
}>()

const popoverOpen = ref(false)
const popoverWrapRef = ref<HTMLElement | null>(null)
const healthPopoverOpen = ref(false)
const healthWrapRef = ref<HTMLElement | null>(null)

const hasHealthIssues = computed(
  () =>
    props.probeAlertsCount > 0 ||
    props.probeExpiringCount > 0 ||
    props.probeWarnings.length > 0
)

const healthButtonLabel = computed(() => {
  if (props.probeAlertsCount > 0 && props.probeExpiringCount > 0) {
    return `${props.probeAlertsCount} 异常 · ${props.probeExpiringCount} 快过期`
  }
  if (props.probeAlertsCount > 0) {
    return `${props.probeAlertsCount} 异常网盘`
  }
  if (props.probeExpiringCount > 0) {
    return `${props.probeExpiringCount} 盘快过期`
  }
  return `${props.probeWarnings.length} 项预警`
})

const regularDriveIndexMap = computed(() => {
  const map = new Map<string, number>()
  let idx = 0
  for (const d of props.drives) {
    if (!d.is_temp_share) {
      map.set(d.id, idx)
      idx += 1
    }
  }
  return map
})

const warningByAccountId = computed(() => {
  const map = new Map<string, ProbeAccountSnapshot>()
  for (const w of props.probeWarnings) {
    map.set(w.account_id, w)
  }
  return map
})

const mountedDrives = computed(() =>
  props.drives.filter((d) => d.mounted && !d.is_union_pool)
)

const otherDrives = computed(() =>
  props.drives.filter((d) => !d.mounted || d.is_union_pool)
)

const hasUnmountedRegular = computed(() =>
  props.drives.some((d) => !d.is_temp_share && !d.is_union_pool && !d.mounted)
)

function driveShortcutHint(drv: DriveEntityDTO): string {
  const idx = regularDriveIndexMap.value.get(drv.id)
  return !drv.is_temp_share && idx !== undefined && idx < 9 ? `Alt+${idx + 1}` : ''
}

function driveHealthDotClass(drv: DriveEntityDTO): string {
  const warn = warningByAccountId.value.get(drv.id)
  const st = (drv.status || '').toLowerCase()
  if (
    st === 'need_relogin' ||
    st === 'error' ||
    st === 'disabled' ||
    st === 'offline' ||
    (warn?.alert_active && !warn.backup_active) ||
    warn?.credential_health === 'expired'
  ) {
    return 'rp-statusbar__dot--err'
  }
  if (warn?.backup_active || warn?.credential_health === 'expiring_soon') {
    return 'rp-statusbar__dot--warn'
  }
  if (drv.mounted || drv.is_union_pool) {
    return 'rp-statusbar__dot--ok'
  }
  return 'rp-statusbar__dot--idle'
}

function warningBadgeText(item: ProbeAccountSnapshot): string {
  if (item.backup_active) return '备用降级'
  if (
    item.account_status === 'need_relogin' ||
    item.advice?.action === 'relogin' ||
    item.credential_health === 'expired'
  ) {
    return '需重登'
  }
  if (item.credential_health === 'expiring_soon') return '即将到期'
  return '连接异常'
}

function needsReloginAction(item: ProbeAccountSnapshot): boolean {
  return (
    item.account_status === 'need_relogin' ||
    item.advice?.action === 'relogin' ||
    item.credential_health === 'expiring_soon' ||
    item.credential_health === 'expired'
  )
}

function warningDetailText(item: ProbeAccountSnapshot): string {
  return (
    item.advice?.title ||
    item.credential_warning ||
    '建议先尝试一键自愈重连'
  )
}

function handleDrivesButtonClick() {
  if (props.totalDrivesCount === 0) {
    emit('openDrives')
    return
  }
  healthPopoverOpen.value = false
  popoverOpen.value = !popoverOpen.value
}

function handleHealthButtonClick() {
  if (props.probeWarnings.length === 0) {
    emit('openAlerts')
    return
  }
  popoverOpen.value = false
  healthPopoverOpen.value = !healthPopoverOpen.value
}

watch(
  () => props.healthPopoverTrigger,
  (val, prev) => {
    if (val && val !== prev) {
      popoverOpen.value = false
      healthPopoverOpen.value = true
    }
  }
)

function handleDocumentClick(ev: MouseEvent) {
  const target = ev.target as Node | null
  if (popoverOpen.value && popoverWrapRef.value && target && !popoverWrapRef.value.contains(target)) {
    popoverOpen.value = false
  }
  if (healthPopoverOpen.value && healthWrapRef.value && target && !healthWrapRef.value.contains(target)) {
    healthPopoverOpen.value = false
  }
}

function handleDocumentKeydown(ev: KeyboardEvent) {
  if (ev.key === 'Escape') {
    popoverOpen.value = false
    healthPopoverOpen.value = false
  }
}

onMounted(() => {
  window.addEventListener('click', handleDocumentClick)
  window.addEventListener('keydown', handleDocumentKeydown)
})

onUnmounted(() => {
  window.removeEventListener('click', handleDocumentClick)
  window.removeEventListener('keydown', handleDocumentKeydown)
})

function formatRate(bps?: number): string {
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

const backendLabel = computed(() => {
  const raw = props.mountBackend.trim().toLowerCase()
  if (!raw) return ''
  if (raw === 'winfsp') return 'WinFsp'
  if (raw === 'webdav') return 'WebDAV'
  if (raw === 'fuse') return 'FUSE'
  return props.mountBackend.trim()
})
</script>

<template>
  <footer class="rp-statusbar" aria-label="全局运行状态栏">
    <div class="rp-statusbar__group">
      <button
        type="button"
        class="rp-statusbar__btn rp-statusbar__speed rp-tabular"
        title="点击打开传输与备份队列"
        @click="emit('openTransfers')"
      >
        <ArrowUpDown :size="12" :stroke-width="1.75" />
        <span>↓ {{ formatRate(xferSummary?.total_download_bps) }}</span>
        <span class="rp-statusbar__sep" aria-hidden="true">·</span>
        <span>↑ {{ formatRate(xferSummary?.total_upload_bps) }}</span>
        <span v-if="activeTransfersCount > 0" class="rp-statusbar__badge">
          {{ activeTransfersCount }} 进行中
        </span>
        <span
          v-if="mediaYieldActive"
          class="rp-statusbar__badge"
          title="正在播放音视频，后台传输已自动让渡带宽"
        >
          观影让渡
        </span>
      </button>

      <div v-if="hasHealthIssues" ref="healthWrapRef" class="rp-statusbar__popover-wrap">
        <button
          type="button"
          class="rp-statusbar__btn rp-tabular"
          :class="probeAlertsCount > 0 ? 'rp-statusbar__btn--err' : 'rp-statusbar__btn--warn'"
          :aria-expanded="healthPopoverOpen"
          title="查看异常或即将到期网盘并一键处理"
          @click.stop="handleHealthButtonClick"
        >
          <ShieldAlert v-if="probeAlertsCount > 0" :size="12" :stroke-width="1.75" />
          <AlertTriangle v-else :size="12" :stroke-width="1.75" />
          <span>{{ healthButtonLabel }}</span>
        </button>

        <div
          v-if="healthPopoverOpen"
          class="rp-statusbar__popover rp-statusbar__popover--left rp-statusbar__popover--wide"
          role="dialog"
          aria-label="网盘健康与异常处理面板"
        >
          <div class="rp-statusbar__popover-head">
            <span>异常与续期快捷处理</span>
            <span class="rp-tabular">{{ probeWarnings.length }} 项</span>
          </div>

          <ul v-if="probeWarnings.length > 0" class="rp-statusbar__popover-list">
            <li
              v-for="item in probeWarnings"
              :key="item.account_id"
              class="rp-statusbar__health-item"
            >
              <div class="rp-statusbar__health-top">
                <span class="rp-statusbar__health-name">{{ item.label || item.driver }}</span>
                <span
                  class="rp-statusbar__health-tag"
                  :class="
                    item.alert_active && !item.backup_active
                      ? 'rp-statusbar__health-tag--err'
                      : 'rp-statusbar__health-tag--warn'
                  "
                >
                  {{ warningBadgeText(item) }}
                </span>
              </div>
              <p class="rp-statusbar__health-desc">{{ warningDetailText(item) }}</p>
              <div class="rp-statusbar__health-ops">
                <button
                  type="button"
                  class="rp-statusbar__popover-open"
                  :disabled="healingDriveId === item.account_id || probeRunning"
                  @click="emit('healDrive', item.account_id)"
                >
                  <RefreshCw :size="11" :stroke-width="1.75" />
                  <span>{{ healingDriveId === item.account_id ? '自愈中' : '自愈' }}</span>
                </button>
                <button
                  v-if="needsReloginAction(item)"
                  type="button"
                  class="rp-statusbar__popover-open rp-statusbar__popover-open--primary"
                  @click="
                    () => {
                      healthPopoverOpen = false
                      emit('reloginDrive', item.driver)
                    }
                  "
                >
                  <span>{{ item.credential_health === 'expiring_soon' ? '续期' : '重登' }}</span>
                </button>
                <button
                  type="button"
                  class="rp-statusbar__popover-open"
                  @click="
                    () => {
                      healthPopoverOpen = false
                      emit('openDriveSettings', item.account_id)
                    }
                  "
                >
                  <SlidersHorizontal :size="11" :stroke-width="1.75" />
                  <span>设置</span>
                </button>
              </div>
            </li>
          </ul>
          <div v-else class="rp-statusbar__popover-empty">
            当前暂无待处理的异常网盘
          </div>

          <div class="rp-statusbar__popover-actions">
            <button
              type="button"
              class="rp-statusbar__popover-act"
              :disabled="probeRunning"
              @click="emit('healAllDrives')"
            >
              <RefreshCw :size="12" :stroke-width="1.75" />
              <span>{{ probeRunning ? '巡检中…' : '全盘自愈巡检' }}</span>
            </button>
            <button
              type="button"
              class="rp-statusbar__popover-act"
              @click="
                () => {
                  healthPopoverOpen = false
                  emit('openDrives')
                }
              "
            >
              <HardDrive :size="12" :stroke-width="1.75" />
              <span>查看全部网盘</span>
            </button>
          </div>
        </div>
      </div>

      <button
        v-if="hasMountIssue"
        type="button"
        class="rp-statusbar__btn rp-statusbar__btn--warn"
        title="打开系统设置排查本地挂载驱动"
        @click="emit('openMountFix')"
      >
        <Wrench :size="12" :stroke-width="1.75" />
        <span>挂载环境待检查</span>
      </button>
    </div>

    <div class="rp-statusbar__group rp-statusbar__group--right">
      <div ref="popoverWrapRef" class="rp-statusbar__popover-wrap">
        <button
          type="button"
          class="rp-statusbar__btn rp-tabular"
          :class="{ 'rp-statusbar__btn--active': popoverOpen }"
          :aria-expanded="popoverOpen"
          title="查看已挂载盘符与快速批量操作"
          @click.stop="handleDrivesButtonClick"
        >
          <HardDrive :size="12" :stroke-width="1.75" />
          <span>已挂载 {{ mountedCount }} / {{ totalDrivesCount }} 盘</span>
        </button>

        <div
          v-if="popoverOpen"
          class="rp-statusbar__popover"
          role="dialog"
          aria-label="已挂载盘符快捷面板"
        >
          <div class="rp-statusbar__popover-head">
            <span>盘符与多盘快切</span>
            <span class="rp-tabular">{{ mountedCount }} / {{ totalDrivesCount }}</span>
          </div>

          <div v-if="mountedDrives.length === 0 && otherDrives.length === 0" class="rp-statusbar__popover-empty">
            当前暂无已添加网盘
          </div>
          <template v-else>
            <div v-if="mountedDrives.length > 0" class="rp-statusbar__popover-sec">已挂载盘符</div>
            <ul v-if="mountedDrives.length > 0" class="rp-statusbar__popover-list">
              <li
                v-for="drv in mountedDrives"
                :key="drv.id"
                class="rp-statusbar__popover-item"
              >
                <button
                  type="button"
                  class="rp-statusbar__popover-jump"
                  :title="`切换至 ${drv.name || drv.driver_title}（中键新标签打开）`"
                  @click="
                    () => {
                      popoverOpen = false
                      emit('selectDrive', drv.id)
                    }
                  "
                  @auxclick.middle.prevent="
                    () => {
                      popoverOpen = false
                      emit('openDriveInNewTab', drv.id)
                    }
                  "
                >
                  <span class="rp-statusbar__dot" :class="driveHealthDotClass(drv)" aria-hidden="true" />
                  <span class="rp-statusbar__popover-letter rp-tabular">
                    {{ drv.letter || '在线' }}
                  </span>
                  <span class="rp-statusbar__popover-name">
                    {{ drv.name || drv.driver_title }}
                  </span>
                  <span v-if="driveShortcutHint(drv)" class="rp-statusbar__kbd rp-tabular">
                    {{ driveShortcutHint(drv) }}
                  </span>
                </button>
                <button
                  type="button"
                  class="rp-statusbar__popover-open"
                  :title="`在文件管理器打开 ${drv.letter || drv.name}`"
                  @click="
                    () => {
                      popoverOpen = false
                      emit('openDriveExplorer', drv)
                    }
                  "
                >
                  <FolderOpen :size="12" :stroke-width="1.75" />
                  <span>打开</span>
                </button>
              </li>
            </ul>

            <div v-if="otherDrives.length > 0" class="rp-statusbar__popover-sec">其他在线网盘</div>
            <ul v-if="otherDrives.length > 0" class="rp-statusbar__popover-list">
              <li
                v-for="drv in otherDrives"
                :key="drv.id"
                class="rp-statusbar__popover-item"
              >
                <button
                  type="button"
                  class="rp-statusbar__popover-jump"
                  :title="`切换至 ${drv.name || drv.driver_title}（中键新标签打开）`"
                  @click="
                    () => {
                      popoverOpen = false
                      emit('selectDrive', drv.id)
                    }
                  "
                  @auxclick.middle.prevent="
                    () => {
                      popoverOpen = false
                      emit('openDriveInNewTab', drv.id)
                    }
                  "
                >
                  <span class="rp-statusbar__dot" :class="driveHealthDotClass(drv)" aria-hidden="true" />
                  <span class="rp-statusbar__popover-name">
                    {{ drv.name || drv.driver_title }}
                  </span>
                  <span v-if="driveShortcutHint(drv)" class="rp-statusbar__kbd rp-tabular">
                    {{ driveShortcutHint(drv) }}
                  </span>
                </button>
                <button
                  v-if="!drv.is_temp_share && !drv.is_union_pool"
                  type="button"
                  class="rp-statusbar__popover-open"
                  :disabled="mountingDriveId === drv.id || batchMountBusy"
                  @click="emit('mountDrive', drv.id)"
                >
                  <Power :size="11" :stroke-width="1.75" />
                  <span>{{ mountingDriveId === drv.id ? '挂载中' : '挂载' }}</span>
                </button>
              </li>
            </ul>
          </template>

          <div class="rp-statusbar__popover-actions">
            <button
              v-if="hasUnmountedRegular"
              type="button"
              class="rp-statusbar__popover-act"
              :disabled="batchMountBusy"
              @click="
                () => {
                  popoverOpen = false
                  emit('mountAllDrives')
                }
              "
            >
              <Power :size="12" :stroke-width="1.75" />
              <span>全部挂载</span>
            </button>
            <button
              v-if="mountedCount > 0"
              type="button"
              class="rp-statusbar__popover-act"
              :disabled="batchMountBusy"
              @click="
                () => {
                  popoverOpen = false
                  emit('unmountAllDrives')
                }
              "
            >
              <PowerOff :size="12" :stroke-width="1.75" />
              <span>全部断开</span>
            </button>
            <button
              type="button"
              class="rp-statusbar__popover-act"
              @click="
                () => {
                  popoverOpen = false
                  emit('openDrives')
                }
              "
            >
              <HardDrive :size="12" :stroke-width="1.75" />
              <span>网盘总览</span>
            </button>
          </div>
        </div>
      </div>

      <span
        v-if="backendLabel"
        class="rp-statusbar__chip"
        :title="`当前本地挂载驱动后端：${backendLabel}`"
      >
        {{ backendLabel }}
      </span>

      <button
        v-if="desktopBridgeReady"
        type="button"
        class="rp-statusbar__btn"
        :class="{ 'rp-statusbar__btn--active': alwaysOnTop }"
        :aria-pressed="alwaysOnTop"
        :title="alwaysOnTop ? '取消主窗口置顶 (Alt+T)' : '将主窗口保持在最前 (Alt+T)'"
        @click="emit('toggleAlwaysOnTop')"
      >
        <Pin :size="12" :stroke-width="1.75" />
        <span>{{ alwaysOnTop ? '已置顶' : '置顶' }}</span>
      </button>

      <button
        v-if="desktopBridgeReady"
        type="button"
        class="rp-statusbar__btn"
        :title="miniMode ? '恢复主窗口 (Alt+M)' : '切换为桌面迷你悬浮窗 (Alt+M)'"
        @click="emit('toggleMiniMode')"
      >
        <PictureInPicture2 :size="12" :stroke-width="1.75" />
        <span>{{ miniMode ? '恢复主窗' : '迷你窗' }}</span>
      </button>

      <button
        v-if="vaultProtected"
        type="button"
        class="rp-statusbar__btn"
        title="立即锁定保险箱（清零内存密钥并卸载盘符）"
        @click="emit('lockVault')"
      >
        <Lock :size="12" :stroke-width="1.75" />
        <span>锁定</span>
      </button>
    </div>
  </footer>
</template>

<style scoped>
.rp-statusbar {
  position: relative;
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-3);
  height: 1.75rem;
  min-height: 1.75rem;
  padding: 0 max(var(--space-3), var(--safe-right)) 0 max(var(--space-3), var(--safe-left));
  border-top: 1px solid var(--color-separator);
  background-color: var(--color-bg-secondary);
  color: var(--color-label-secondary);
  font-size: var(--text-caption);
  line-height: 1;
  flex-shrink: 0;
  user-select: none;
}

.rp-statusbar__group {
  display: flex;
  align-items: center;
  gap: var(--space-2);
  min-width: 0;
}

.rp-statusbar__group--right {
  flex-shrink: 0;
}

.rp-statusbar__popover-wrap {
  position: relative;
}

.rp-statusbar__btn {
  display: inline-flex;
  align-items: center;
  gap: 0.3125rem;
  height: 1.375rem;
  padding: 0 var(--space-2);
  border: none;
  border-radius: var(--radius-xs);
  background: transparent;
  color: var(--color-label-secondary);
  font-size: var(--text-caption);
  font-weight: 600;
  white-space: nowrap;
  cursor: pointer;
  transition:
    background-color var(--dur-fast) var(--ease-press),
    color var(--dur-fast) var(--ease-press);
}

.rp-statusbar__btn:hover {
  background-color: var(--color-bg-hover);
  color: var(--color-label-primary);
}

.rp-statusbar__btn--active {
  background-color: var(--color-accent-tint);
  color: var(--color-accent-text);
}

.rp-statusbar__popover {
  position: absolute;
  right: 0;
  bottom: calc(100% + 0.375rem);
  width: 20rem;
  padding: var(--space-2);
  border-radius: var(--radius-md);
  border: 1px solid var(--color-separator-strong);
  background-color: var(--color-bg-elevated);
  box-shadow: var(--shadow-floating);
  color: var(--color-label-primary);
  z-index: 60;
}

.rp-statusbar__popover--left {
  left: 0;
  right: auto;
}

.rp-statusbar__popover--wide {
  width: 22rem;
}

.rp-statusbar__popover-sec {
  padding: 0.25rem var(--space-2) 0.125rem;
  font-size: var(--text-caption);
  font-weight: 700;
  color: var(--color-label-group);
}

.rp-statusbar__popover-jump {
  flex: 1;
  min-width: 0;
  display: flex;
  align-items: center;
  gap: 0.375rem;
  padding: 0.1875rem 0;
  border: none;
  background: transparent;
  color: var(--color-label-primary);
  font-size: var(--text-footnote);
  text-align: left;
  cursor: pointer;
}

.rp-statusbar__dot {
  width: 0.4375rem;
  height: 0.4375rem;
  border-radius: var(--radius-pill);
  flex-shrink: 0;
}

.rp-statusbar__dot--ok {
  background-color: var(--color-green);
}

.rp-statusbar__dot--warn {
  background-color: var(--color-orange);
}

.rp-statusbar__dot--err {
  background-color: var(--color-red);
}

.rp-statusbar__dot--idle {
  background-color: var(--color-label-tertiary);
}

.rp-statusbar__kbd {
  padding: 0.0625rem 0.25rem;
  border-radius: var(--radius-xs);
  border: 1px solid var(--color-separator);
  background-color: var(--color-bg-subtle);
  color: var(--color-label-secondary);
  font-family: var(--font-mono);
  font-size: var(--text-caption);
  flex-shrink: 0;
}

.rp-statusbar__health-item {
  display: flex;
  flex-direction: column;
  gap: 0.25rem;
  padding: var(--space-2);
  border-radius: var(--radius-xs);
  background-color: var(--color-bg-secondary);
}

.rp-statusbar__health-top {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-2);
}

.rp-statusbar__health-name {
  flex: 1;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-size: var(--text-footnote);
  font-weight: 700;
  color: var(--color-label-primary);
}

.rp-statusbar__health-tag {
  padding: 0.0625rem 0.375rem;
  border-radius: var(--radius-pill);
  font-size: var(--text-caption);
  font-weight: 700;
  flex-shrink: 0;
}

.rp-statusbar__health-tag--err {
  background-color: var(--color-red-tint);
  color: var(--color-red-text);
}

.rp-statusbar__health-tag--warn {
  background-color: var(--color-orange-tint);
  color: var(--color-orange-text);
}

.rp-statusbar__health-desc {
  margin: 0;
  font-size: var(--text-caption);
  line-height: 1.4;
  color: var(--color-label-secondary);
}

.rp-statusbar__health-ops {
  display: flex;
  flex-wrap: wrap;
  gap: var(--space-1);
}

.rp-statusbar__popover-open--primary {
  background-color: var(--color-accent-tint);
  border-color: var(--color-accent);
  color: var(--color-accent-text);
}

.rp-statusbar__btn--err {
  background-color: var(--color-red-tint);
  color: var(--color-red-text);
}

.rp-statusbar__btn--err:hover {
  background-color: var(--color-red-tint);
  color: var(--color-red-text);
}

.rp-statusbar__popover-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: 0.125rem var(--space-2) var(--space-2);
  border-bottom: 1px solid var(--color-separator);
  font-size: var(--text-footnote);
  font-weight: 700;
  color: var(--color-label-secondary);
}

.rp-statusbar__popover-empty {
  padding: var(--space-3) var(--space-2);
  text-align: center;
  font-size: var(--text-footnote);
  color: var(--color-label-tertiary);
}

.rp-statusbar__popover-list {
  list-style: none;
  margin: var(--space-1) 0;
  padding: 0;
  max-height: 12.5rem;
  overflow-y: auto;
  display: flex;
  flex-direction: column;
  gap: 0.125rem;
}

.rp-statusbar__popover-item {
  display: flex;
  align-items: center;
  gap: var(--space-2);
  padding: 0.3125rem var(--space-2);
  border-radius: var(--radius-xs);
}

.rp-statusbar__popover-item:hover {
  background-color: var(--color-bg-hover);
}

.rp-statusbar__popover-letter {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  min-width: 1.75rem;
  padding: 0.125rem 0.25rem;
  border-radius: var(--radius-xs);
  background-color: var(--color-accent-tint);
  color: var(--color-accent-text);
  font-size: var(--text-caption);
  font-weight: 700;
}

.rp-statusbar__popover-name {
  flex: 1;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-size: var(--text-footnote);
  color: var(--color-label-primary);
}

.rp-statusbar__popover-open {
  display: inline-flex;
  align-items: center;
  gap: 0.25rem;
  padding: 0.1875rem var(--space-2);
  border: 1px solid var(--color-separator);
  border-radius: var(--radius-xs);
  background-color: var(--color-bg-tertiary);
  color: var(--color-label-primary);
  font-size: var(--text-caption);
  font-weight: 600;
  cursor: pointer;
}

.rp-statusbar__popover-open:hover {
  background-color: var(--color-bg-hover);
  border-color: var(--color-separator-strong);
}

.rp-statusbar__popover-actions {
  display: flex;
  flex-wrap: wrap;
  gap: var(--space-1);
  padding-top: var(--space-2);
  border-top: 1px solid var(--color-separator);
}

.rp-statusbar__popover-act {
  flex: 1;
  min-width: 4.5rem;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  gap: 0.25rem;
  padding: 0.3125rem var(--space-2);
  border: 1px solid var(--color-separator);
  border-radius: var(--radius-xs);
  background-color: var(--color-bg-tertiary);
  color: var(--color-label-primary);
  font-size: var(--text-caption);
  font-weight: 600;
  cursor: pointer;
}

.rp-statusbar__popover-act:hover:not(:disabled) {
  background-color: var(--color-bg-hover);
  border-color: var(--color-separator-strong);
}

.rp-statusbar__popover-act:disabled {
  opacity: 0.5;
  cursor: not-allowed;
}

.rp-statusbar__speed {
  font-family: var(--font-mono);
}

.rp-statusbar__sep {
  color: var(--color-label-group);
}

.rp-statusbar__badge {
  padding: 0.0625rem 0.375rem;
  border-radius: var(--radius-pill);
  background-color: var(--color-accent-tint);
  color: var(--color-accent-text);
  font-family: var(--font-sans);
  font-size: var(--text-caption);
  font-weight: 700;
}

.rp-statusbar__btn--warn {
  background-color: var(--color-orange-tint);
  color: var(--color-orange-text);
}

.rp-statusbar__btn--warn:hover {
  background-color: var(--color-orange-tint);
  color: var(--color-orange-text);
}

.rp-statusbar__chip {
  display: inline-flex;
  align-items: center;
  height: 1.25rem;
  padding: 0 var(--space-2);
  border-radius: var(--radius-xs);
  background-color: var(--color-bg-subtle);
  color: var(--color-label-secondary);
  font-size: var(--text-caption);
  font-weight: 600;
  white-space: nowrap;
}
</style>
