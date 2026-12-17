<script setup lang="ts">
import { computed } from 'vue'
import {
  AlertTriangle,
  ArrowUpDown,
  HardDrive,
  Lock,
  PictureInPicture2,
  Wrench
} from 'lucide-vue-next'
import type { XferEngineSummary } from '../api/client'

const props = withDefaults(
  defineProps<{
    xferSummary?: XferEngineSummary | null
    activeTransfersCount?: number
    mountedCount?: number
    totalDrivesCount?: number
    mountBackend?: string
    probeAlertsCount?: number
    hasMountIssue?: boolean
    desktopBridgeReady?: boolean
    miniMode?: boolean
    vaultProtected?: boolean
  }>(),
  {
    xferSummary: null,
    activeTransfersCount: 0,
    mountedCount: 0,
    totalDrivesCount: 0,
    mountBackend: '',
    probeAlertsCount: 0,
    hasMountIssue: false,
    desktopBridgeReady: false,
    miniMode: false,
    vaultProtected: false
  }
)

const emit = defineEmits<{
  openTransfers: []
  openAlerts: []
  openMountFix: []
  openDrives: []
  toggleMiniMode: []
  lockVault: []
}>()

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
      <button
        type="button"
        class="rp-statusbar__btn rp-tabular"
        title="返回全部网盘总览"
        @click="emit('openDrives')"
      >
        <HardDrive :size="12" :stroke-width="1.75" />
        <span>已挂载 {{ mountedCount }} / {{ totalDrivesCount }} 盘</span>
      </button>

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
        :title="miniMode ? '恢复主窗口' : '切换为桌面迷你悬浮窗'"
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
  overflow: hidden;
}

.rp-statusbar__group--right {
  flex-shrink: 0;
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
