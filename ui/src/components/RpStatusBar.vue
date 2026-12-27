<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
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
  Wrench
} from 'lucide-vue-next'
import type { DriveEntityDTO, XferEngineSummary } from '../api/client'

const props = withDefaults(
  defineProps<{
    xferSummary?: XferEngineSummary | null
    activeTransfersCount?: number
    mountedCount?: number
    totalDrivesCount?: number
    drives?: DriveEntityDTO[]
    mountBackend?: string
    probeAlertsCount?: number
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
  openDriveExplorer: [drive: DriveEntityDTO]
  mountAllDrives: []
  unmountAllDrives: []
  toggleMiniMode: []
  toggleAlwaysOnTop: []
  lockVault: []
}>()

const popoverOpen = ref(false)
const popoverWrapRef = ref<HTMLElement | null>(null)

const mountedDrives = computed(() =>
  props.drives.filter((d) => d.mounted && !d.is_union_pool)
)

const hasUnmountedRegular = computed(() =>
  props.drives.some((d) => !d.is_temp_share && !d.is_union_pool && !d.mounted)
)

function handleDrivesButtonClick() {
  if (props.totalDrivesCount === 0) {
    emit('openDrives')
    return
  }
  popoverOpen.value = !popoverOpen.value
}

function handleDocumentClick(ev: MouseEvent) {
  if (!popoverOpen.value) return
  const target = ev.target as Node | null
  if (popoverWrapRef.value && target && !popoverWrapRef.value.contains(target)) {
    popoverOpen.value = false
  }
}

function handleDocumentKeydown(ev: KeyboardEvent) {
  if (popoverOpen.value && ev.key === 'Escape') {
    popoverOpen.value = false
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

      <button
        v-if="probeAlertsCount > 0"
        type="button"
        class="rp-statusbar__btn rp-statusbar__btn--warn rp-tabular"
        title="点击处理连接异常网盘"
        @click="emit('openAlerts')"
      >
        <AlertTriangle :size="12" :stroke-width="1.75" />
        <span>{{ probeAlertsCount }} 异常账号</span>
      </button>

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
            <span>盘符快捷控制</span>
            <span class="rp-tabular">{{ mountedCount }} / {{ totalDrivesCount }}</span>
          </div>

          <div v-if="mountedDrives.length === 0" class="rp-statusbar__popover-empty">
            当前暂无已挂载盘符
          </div>
          <ul v-else class="rp-statusbar__popover-list">
            <li
              v-for="drv in mountedDrives"
              :key="drv.id"
              class="rp-statusbar__popover-item"
            >
              <span class="rp-statusbar__popover-letter rp-tabular">
                {{ drv.letter || '在线' }}
              </span>
              <span class="rp-statusbar__popover-name">
                {{ drv.name || drv.driver_title }}
              </span>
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
                <FolderOpen :size="13" :stroke-width="1.75" />
                <span>打开</span>
              </button>
            </li>
          </ul>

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
  width: 17.5rem;
  padding: var(--space-2);
  border-radius: var(--radius-md);
  border: 1px solid var(--color-separator-strong);
  background-color: var(--color-bg-elevated);
  box-shadow: var(--shadow-floating);
  color: var(--color-label-primary);
  z-index: 60;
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
