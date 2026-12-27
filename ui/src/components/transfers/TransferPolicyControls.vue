<script setup lang="ts">
import { computed, ref } from 'vue'
import {
  ArrowLeftRight,
  ChevronDown,
  ChevronRight,
  Gauge,
  ShieldAlert,
  SlidersHorizontal,
  Wifi
} from 'lucide-vue-next'
import type {
  CloudConflictPolicy,
  NetworkPolicyDTO,
  PerfTuningDTO,
  XferSpeedTier
} from '../../api/client'
import RpSegmented, { type SegmentedOption } from '../RpSegmented.vue'
import RpSwitch from '../RpSwitch.vue'

const props = defineProps<{
  speedTier: XferSpeedTier
  activeChunkWorkers: number
  tierBusy: boolean
  networkPolicy: NetworkPolicyDTO
  networkPolicyBusy: boolean
  globalDownKBs: number
  globalUpKBs: number
  limitsBusy: boolean
  cloudConflictPolicy: CloudConflictPolicy
  cloudConflictBusy: boolean
  perfTuning?: PerfTuningDTO | null
  perfBusy?: boolean
}>()

const emit = defineEmits<{
  changeSpeedTier: [val: string]
  toggleWifiOnly: [enabled: boolean]
  'update:globalDownKBs': [val: number]
  'update:globalUpKBs': [val: number]
  saveGlobalLimits: []
  applyLimitPreset: [kbps: number]
  changeCloudConflictPolicy: [val: string]
  toggleAdaptive: [enabled: boolean]
  toggleMediaYield: [enabled: boolean]
  changeMediaYieldPreset: [bps: number]
}>()

const expanded = ref(false)

const speedTierOptions: SegmentedOption[] = [
  { value: 'eco', label: '省流 ×0.5' },
  { value: 'normal', label: '标准 ×1.0' },
  { value: 'turbo', label: '超载 ×3.0' }
]

const cloudConflictOptions: SegmentedOption[] = [
  { value: 'rename', label: '自动重命名' },
  { value: 'skip', label: '跳过同名' },
  { value: 'overwrite', label: '覆盖目标' }
]

const globalLimitPresets = [
  { label: '不限速', kbps: 0 },
  { label: '512 KB/s', kbps: 512 },
  { label: '2 MB/s', kbps: 2048 },
  { label: '10 MB/s', kbps: 10240 },
  { label: '50 MB/s', kbps: 51200 }
]

const mediaYieldPresets = [
  { label: '512 KB/s', bps: 512 * 1024 },
  { label: '2 MB/s', bps: 2 * 1024 * 1024 },
  { label: '5 MB/s', bps: 5 * 1024 * 1024 }
]

const hasBackingOffMount = computed(() =>
  Boolean(props.perfTuning?.adaptive_mounts?.some((m) => m.state === 'backing_off'))
)

const isMediaYieldLive = computed(
  () => Boolean(props.perfTuning?.media_stream_active && props.perfTuning?.media_yield_enabled)
)

const tierLabel = computed(() => {
  switch (props.speedTier) {
    case 'eco':
      return '分片 ×0.5'
    case 'turbo':
      return '超载 ×3.0'
    default:
      return '标准 ×1.0'
  }
})

const limitSummaryLabel = computed(() => {
  if (props.globalDownKBs <= 0 && props.globalUpKBs <= 0) {
    return '不限速'
  }
  const fmt = (kbs: number) =>
    kbs <= 0 ? '不限' : kbs >= 1024 ? `${(kbs / 1024).toFixed(1)} MB/s` : `${kbs} KB/s`
  return `↓${fmt(props.globalDownKBs)} · ↑${fmt(props.globalUpKBs)}`
})

const conflictSummaryLabel = computed(() => {
  switch (props.cloudConflictPolicy) {
    case 'skip':
      return '同名跳过'
    case 'overwrite':
      return '同名覆盖'
    default:
      return '自动重命名'
  }
})

function formatNetworkStatusLabel(pol: NetworkPolicyDTO): string {
  const typeMap: Record<string, string> = {
    wifi: 'Wi-Fi',
    cellular: '蜂窝移动网络',
    ethernet: '有线网络',
    none: '无网络连接',
    unknown: '常规网络'
  }
  const base = typeMap[pol.network_type] || '常规网络'
  return pol.metered ? `${base}（计费）` : base
}

function handleDownInput(ev: Event) {
  const n = Number((ev.target as HTMLInputElement).value)
  emit('update:globalDownKBs', Number.isFinite(n) && n >= 0 ? n : 0)
}

function handleUpInput(ev: Event) {
  const n = Number((ev.target as HTMLInputElement).value)
  emit('update:globalUpKBs', Number.isFinite(n) && n >= 0 ? n : 0)
}
</script>

<template>
  <section class="rp-policy-bar" aria-label="传输策略与限速控制">
    <div v-if="networkPolicy.paused_by_network" class="rp-policy-bar__alert" role="status">
      <ShieldAlert :size="15" :stroke-width="1.6" />
      <span>
        已自动挂起传输与备份队列：当前处于{{ formatNetworkStatusLabel(networkPolicy) }}，连回非计费 Wi-Fi 后将自动恢复。
      </span>
    </div>

    <div class="rp-policy-bar__head">
      <button
        type="button"
        class="rp-policy-bar__toggle"
        :aria-expanded="expanded"
        aria-controls="transfers-policy-panel"
        @click="expanded = !expanded"
      >
        <SlidersHorizontal :size="15" :stroke-width="1.7" class="rp-policy-bar__icon" />
        <span class="rp-policy-bar__title">传输策略与限速</span>
        <ChevronDown v-if="expanded" :size="15" :stroke-width="1.7" />
        <ChevronRight v-else :size="15" :stroke-width="1.7" />
      </button>

      <div class="rp-policy-bar__chips rp-tabular">
        <span class="rp-policy-chip">{{ tierLabel }}</span>
        <span class="rp-policy-chip">活跃 {{ activeChunkWorkers }} 路分片</span>
        <span class="rp-policy-chip">{{ limitSummaryLabel }}</span>
        <span class="rp-policy-chip">{{ conflictSummaryLabel }}</span>
        <span
          v-if="perfTuning?.adaptive_enabled"
          class="rp-policy-chip"
          :class="{ 'rp-policy-chip--warn': hasBackingOffMount }"
        >
          {{ hasBackingOffMount ? '限流退避中' : '自适应并发' }}
        </span>
        <span v-if="isMediaYieldLive" class="rp-policy-chip rp-policy-chip--accent">
          观影让渡中
        </span>
        <span v-if="networkPolicy.wifi_only" class="rp-policy-chip rp-policy-chip--accent">
          仅 Wi-Fi
        </span>
      </div>
    </div>

    <div v-if="expanded" id="transfers-policy-panel" class="rp-policy-bar__body">
      <div class="rp-policy-panel__block">
        <div class="rp-policy-panel__row">
          <div class="rp-policy-panel__info">
            <div class="rp-policy-panel__title">
              <Gauge :size="16" :stroke-width="1.6" class="rp-policy-bar__icon" />
              <span>大文件多线程分片倍率</span>
            </div>
            <p class="rp-policy-panel__desc">
              仅对 ≥16 MiB 非边下边播且支持 Range 的下载启用多线程分片共写，分片进度自动持久化支持断点续传。
            </p>
          </div>
          <RpSegmented
            :model-value="speedTier"
            :options="speedTierOptions"
            :disabled="tierBusy"
            aria-label="选择大文件多线程分片速度倍率"
            @update:model-value="emit('changeSpeedTier', $event)"
          />
        </div>
        <div v-if="speedTier === 'turbo'" class="rp-policy-panel__warn" role="status">
          <ShieldAlert :size="15" :stroke-width="1.6" />
          <span>
            超载 ×3.0 风险提示：同时仅对 1 个大文件放宽 3 倍分片连接预算，部分网盘高并发可能触发临时限流或风控降速。
          </span>
        </div>
      </div>

      <div class="rp-policy-panel__block rp-policy-panel__divider">
        <div class="rp-policy-panel__row">
          <div class="rp-policy-panel__info">
            <div class="rp-policy-panel__title">
              <Wifi :size="16" :stroke-width="1.6" class="rp-policy-bar__icon" />
              <span>仅 Wi-Fi 自动传输与备份</span>
              <span
                class="rp-policy-chip rp-tabular"
                :class="{ 'rp-policy-chip--warn': networkPolicy.paused_by_network }"
              >
                {{ formatNetworkStatusLabel(networkPolicy) }}
              </span>
            </div>
            <p class="rp-policy-panel__desc">
              开启后，检测到蜂窝移动网络或计费连接时自动暂停在途队列，连回非计费 Wi-Fi 仅恢复网络挂起任务。
            </p>
          </div>
          <RpSwitch
            :model-value="networkPolicy.wifi_only"
            :disabled="networkPolicyBusy"
            label="仅 Wi-Fi 自动传输与备份"
            @update:model-value="emit('toggleWifiOnly', $event)"
          />
        </div>
      </div>

      <div class="rp-policy-panel__block rp-policy-panel__divider">
        <div class="rp-policy-panel__inputs">
          <div class="rp-policy-panel__field">
            <label class="rp-label" for="xfer-global-down-kb">全局下载限速 (KB/s，0 不限速)</label>
            <input
              id="xfer-global-down-kb"
              :value="globalDownKBs"
              type="number"
              min="0"
              step="64"
              class="rp-input rp-tabular"
              :disabled="limitsBusy"
              @input="handleDownInput"
            />
          </div>
          <div class="rp-policy-panel__field">
            <label class="rp-label" for="xfer-global-up-kb">全局上传限速 (KB/s，0 不限速)</label>
            <input
              id="xfer-global-up-kb"
              :value="globalUpKBs"
              type="number"
              min="0"
              step="64"
              class="rp-input rp-tabular"
              :disabled="limitsBusy"
              @input="handleUpInput"
            />
          </div>
          <div class="rp-policy-panel__apply">
            <button
              type="button"
              class="rp-btn rp-btn--primary"
              :disabled="limitsBusy"
              @click="emit('saveGlobalLimits')"
            >
              应用限速
            </button>
          </div>
        </div>

        <div class="rp-policy-panel__presets" role="group" aria-label="全局上下行限速预设">
          <button
            v-for="preset in globalLimitPresets"
            :key="preset.kbps"
            type="button"
            class="rp-limit-chip rp-tabular"
            :class="{
              'rp-limit-chip--active':
                globalDownKBs === preset.kbps && globalUpKBs === preset.kbps
            }"
            :disabled="limitsBusy"
            @click="emit('applyLimitPreset', preset.kbps)"
          >
            {{ preset.label }}
          </button>
        </div>
      </div>

      <div v-if="perfTuning" class="rp-policy-panel__block rp-policy-panel__divider">
        <div class="rp-policy-panel__row">
          <div class="rp-policy-panel__info">
            <div class="rp-policy-panel__title">
              <Gauge :size="16" :stroke-width="1.6" class="rp-policy-bar__icon" />
              <span>自适应并发调度（AIMD）</span>
            </div>
            <p class="rp-policy-panel__desc">
              遭遇网盘限流或持续慢连接时自动减半并发并进入冷却避让，连续稳定完成后逐步恢复上限。
            </p>
          </div>
          <RpSwitch
            :model-value="perfTuning.adaptive_enabled"
            :disabled="perfBusy"
            label="切换自适应并发调度"
            @update:model-value="emit('toggleAdaptive', $event)"
          />
        </div>
        <div
          v-if="perfTuning.adaptive_mounts && perfTuning.adaptive_mounts.length > 0"
          class="rp-policy-panel__presets rp-tabular"
          aria-label="各挂载点实时并发水位"
        >
          <span
            v-for="m in perfTuning.adaptive_mounts"
            :key="m.mount_prefix"
            class="rp-policy-chip"
            :class="{
              'rp-policy-chip--warn': m.state === 'backing_off',
              'rp-policy-chip--accent': m.state === 'recovering'
            }"
          >
            {{ m.mount_prefix }}：{{ m.current_concurrency }}/{{ m.ceiling_concurrency }} 路
            <template v-if="m.state === 'backing_off'"> · 冷却 {{ m.cooldown_sec }}s</template>
            <template v-else-if="m.state === 'recovering'"> · 恢复中</template>
          </span>
        </div>
      </div>

      <div v-if="perfTuning" class="rp-policy-panel__block rp-policy-panel__divider">
        <div class="rp-policy-panel__row">
          <div class="rp-policy-panel__info">
            <div class="rp-policy-panel__title">
              <Wifi :size="16" :stroke-width="1.6" class="rp-policy-bar__icon" />
              <span>观影带宽让渡</span>
              <span v-if="isMediaYieldLive" class="rp-policy-chip rp-policy-chip--accent">
                正在让渡
              </span>
            </div>
            <p class="rp-policy-panel__desc">
              内置播放器或本机流代理播放音视频时，自动将后台下载/上传收束至预设上限，播放结束 15 秒后自动恢复全速。
            </p>
          </div>
          <RpSwitch
            :model-value="perfTuning.media_yield_enabled"
            :disabled="perfBusy"
            label="切换观影带宽让渡"
            @update:model-value="emit('toggleMediaYield', $event)"
          />
        </div>
        <div class="rp-policy-panel__presets" role="group" aria-label="观影期间后台传输限速上限">
          <button
            v-for="preset in mediaYieldPresets"
            :key="preset.bps"
            type="button"
            class="rp-limit-chip rp-tabular"
            :class="{ 'rp-limit-chip--active': perfTuning.media_yield_bps === preset.bps }"
            :disabled="perfBusy || !perfTuning.media_yield_enabled"
            @click="emit('changeMediaYieldPreset', preset.bps)"
          >
            {{ preset.label }}
          </button>
        </div>
      </div>

      <div class="rp-policy-panel__block rp-policy-panel__divider">
        <div class="rp-policy-panel__row">
          <div class="rp-policy-panel__info">
            <div class="rp-policy-panel__title">
              <ArrowLeftRight :size="16" :stroke-width="1.6" class="rp-policy-bar__icon" />
              <span>跨盘迁移默认冲突策略</span>
            </div>
            <p class="rp-policy-panel__desc">
              &lt;50 MiB 文件内存流式直通零落盘，≥50 MiB 自动分片暂存支持断点续传；后台遇到同名目标默认按此处策略处理。
            </p>
          </div>
          <RpSegmented
            :model-value="cloudConflictPolicy"
            :options="cloudConflictOptions"
            :disabled="cloudConflictBusy"
            aria-label="选择跨盘迁移默认同名冲突策略"
            @update:model-value="emit('changeCloudConflictPolicy', $event)"
          />
        </div>
      </div>
    </div>
  </section>
</template>

<style scoped>
.rp-policy-bar {
  display: flex;
  flex-direction: column;
  gap: var(--space-3);
  margin: 0 0 var(--space-4);
  padding: var(--space-3) var(--space-4);
  border-radius: var(--radius-md);
  border: 1px solid var(--color-separator);
  background-color: var(--color-bg-tertiary);
  box-shadow: var(--shadow-card);
}

.rp-policy-bar__alert {
  display: flex;
  align-items: center;
  gap: var(--space-2);
  padding: var(--space-2) var(--space-3);
  border-radius: var(--radius-sm);
  background-color: var(--color-orange-tint);
  color: var(--color-orange-text);
  font-size: var(--text-caption);
  font-weight: 600;
}

.rp-policy-bar__head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-2);
}

.rp-policy-bar__toggle {
  display: inline-flex;
  align-items: center;
  gap: var(--space-2);
  min-height: 2.25rem;
  padding: var(--space-1) var(--space-2);
  margin-left: calc(var(--space-2) * -1);
  border: none;
  border-radius: var(--radius-sm);
  background: transparent;
  color: var(--color-label-primary);
  font-size: var(--text-subheadline);
  font-weight: 600;
  cursor: pointer;
  transition: background-color var(--dur-fast) var(--ease-press);
}

.rp-policy-bar__toggle:hover {
  background-color: var(--color-bg-hover);
}

.rp-policy-bar__toggle:focus-visible {
  outline: 2px solid var(--color-focus);
  outline-offset: 2px;
}

.rp-policy-bar__icon {
  color: var(--color-accent-text);
  flex-shrink: 0;
}

.rp-policy-bar__chips {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--space-1);
}

.rp-policy-chip {
  padding: 0.125rem var(--space-2);
  border-radius: var(--radius-pill);
  border: 1px solid var(--color-separator);
  background-color: var(--color-bg-secondary);
  color: var(--color-label-secondary);
  font-size: var(--text-caption);
  font-weight: 600;
}

.rp-policy-chip--accent {
  border-color: var(--color-accent-tint);
  background-color: var(--color-accent-tint);
  color: var(--color-accent-text);
}

.rp-policy-chip--warn {
  background-color: var(--color-orange-tint);
  color: var(--color-orange-text);
}

.rp-policy-bar__body {
  display: flex;
  flex-direction: column;
  gap: var(--space-3);
  padding-top: var(--space-2);
  border-top: 1px solid var(--color-separator);
}

.rp-policy-panel__block {
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
}

.rp-policy-panel__divider {
  padding-top: var(--space-3);
  border-top: 1px solid var(--color-separator);
}

.rp-policy-panel__row {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-3);
}

.rp-policy-panel__info {
  flex: 1;
  min-width: 15rem;
}

.rp-policy-panel__title {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--space-2);
  font-size: var(--text-subheadline);
  font-weight: 600;
  color: var(--color-label-primary);
}

.rp-policy-panel__desc {
  margin: var(--space-1) 0 0;
  font-size: var(--text-caption);
  color: var(--color-label-secondary);
}

.rp-policy-panel__warn {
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

.rp-policy-panel__inputs {
  display: flex;
  flex-wrap: wrap;
  align-items: flex-end;
  gap: var(--space-3);
}

.rp-policy-panel__field {
  flex: 1;
  min-width: 12rem;
}

.rp-policy-panel__apply {
  display: flex;
  align-items: flex-end;
}

.rp-policy-panel__presets {
  display: flex;
  flex-wrap: wrap;
  gap: var(--space-2);
}

.rp-limit-chip {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  min-height: 2.25rem;
  padding: 0 var(--space-3);
  border-radius: var(--radius-pill);
  border: 1px solid var(--color-separator);
  background-color: var(--color-bg-secondary);
  color: var(--color-label-secondary);
  font-size: var(--text-footnote);
  font-weight: 500;
  cursor: pointer;
}

.rp-limit-chip--active {
  border-color: var(--color-accent);
  background-color: var(--color-accent-tint);
  color: var(--color-accent-text);
  font-weight: 600;
}
</style>
