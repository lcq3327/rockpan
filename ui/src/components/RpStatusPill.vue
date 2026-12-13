<script setup lang="ts">
import { computed, onUnmounted, watch } from 'vue'
import { AlertTriangle, Check, Info, X } from 'lucide-vue-next'
import type { XferEngineSummary } from '../api/client'

export interface PillToastItem {
  tone: 'info' | 'success' | 'warn' | 'error'
  message: string
  seq: number
}

const props = defineProps<{
  toast: PillToastItem | null
  summary: XferEngineSummary | null
  activeCount: number
  disabled?: boolean
}>()

const emit = defineEmits<{
  openTransfers: []
  dismissToast: []
}>()

let retractTimer: number | null = null

function clearRetractTimer() {
  if (retractTimer !== null) {
    window.clearTimeout(retractTimer)
    retractTimer = null
  }
}

watch(
  () => props.toast?.seq,
  (seq) => {
    clearRetractTimer()
    if (seq && props.toast?.message) {
      retractTimer = window.setTimeout(() => {
        retractTimer = null
        emit('dismissToast')
      }, 3000)
    }
  },
  { immediate: true }
)

onUnmounted(() => {
  clearRetractTimer()
})

function formatRate(bps: number): string {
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

const hasToast = computed(() => Boolean(props.toast && props.toast.message.trim().length > 0))

const isTransferring = computed(() => {
  const down = props.summary?.total_download_bps ?? 0
  const up = props.summary?.total_upload_bps ?? 0
  return props.activeCount > 0 || down > 0 || up > 0
})

const liveRateLabel = computed(() => {
  const down = props.summary?.total_download_bps ?? 0
  const up = props.summary?.total_upload_bps ?? 0
  const parts: string[] = []
  if (down > 0) parts.push(`↓ ${formatRate(down)}`)
  if (up > 0) parts.push(`↑ ${formatRate(up)}`)
  if (parts.length === 0) {
    return props.activeCount > 0 ? `传输排队 · ${props.activeCount} 项` : '传输引擎就绪'
  }
  return props.activeCount > 0 ? `${parts.join(' ')} · ${props.activeCount} 项` : parts.join(' ')
})

function handlePillClick() {
  if (props.disabled) return
  if (hasToast.value) {
    clearRetractTimer()
    emit('dismissToast')
    return
  }
  emit('openTransfers')
}
</script>

<template>
  <button
    type="button"
    class="rp-pill"
    :class="[
      hasToast && toast ? `rp-pill--toast-${toast.tone}` : isTransferring ? 'rp-pill--active' : 'rp-pill--idle',
      { 'rp-pill--disabled': disabled }
    ]"
    :disabled="disabled"
    :aria-label="hasToast && toast ? `${toast.message}（点击收起）` : `${liveRateLabel}（点击查看传输队列）`"
    @click="handlePillClick"
  >
    <template v-if="hasToast && toast">
      <Check v-if="toast.tone === 'success'" :size="15" :stroke-width="1.8" class="rp-pill__icon" />
      <AlertTriangle
        v-else-if="toast.tone === 'warn' || toast.tone === 'error'"
        :size="15"
        :stroke-width="1.8"
        class="rp-pill__icon"
      />
      <Info v-else :size="15" :stroke-width="1.8" class="rp-pill__icon" />
      <span class="rp-pill__text">{{ toast.message }}</span>
      <X :size="13" :stroke-width="1.6" class="rp-pill__close" aria-hidden="true" />
    </template>
    <template v-else>
      <span
        class="rp-pill__dot"
        :class="isTransferring ? 'rp-pill__dot--active' : 'rp-pill__dot--ok'"
        aria-hidden="true"
      />
      <span class="rp-pill__text">{{ liveRateLabel }}</span>
    </template>
  </button>
</template>

<style scoped>
.rp-pill {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  gap: var(--space-2);
  min-width: 2.75rem;
  min-height: 2.75rem;
  max-width: 26rem;
  padding: 0 var(--space-3);
  border: 1px solid var(--color-separator);
  border-radius: var(--radius-pill);
  background-color: var(--color-bg-tertiary);
  color: var(--color-label-primary);
  font-size: var(--text-footnote);
  font-weight: 600;
  cursor: pointer;
  box-shadow: var(--shadow-card);
  transition: background-color var(--dur-fast) var(--ease-press),
    border-color var(--dur-fast) var(--ease-press),
    color var(--dur-fast) var(--ease-press),
    transform var(--dur-fast) var(--ease-press);
}

.rp-pill:active:not(:disabled) {
  transform: scale(0.97);
}

.rp-pill:focus-visible {
  outline: 2px solid var(--color-focus);
  outline-offset: 2px;
}

.rp-pill--disabled {
  opacity: 0.45;
  cursor: not-allowed;
}

.rp-pill--active {
  background-color: var(--color-accent-tint);
  border-color: var(--color-accent);
  color: var(--color-accent-text);
}

.rp-pill--toast-info {
  background-color: var(--color-accent-tint);
  border-color: var(--color-accent);
  color: var(--color-accent-text);
}

.rp-pill--toast-success {
  background-color: var(--color-green-tint);
  border-color: var(--color-green);
  color: var(--color-green-text);
}

.rp-pill--toast-warn {
  background-color: var(--color-orange-tint);
  border-color: var(--color-orange);
  color: var(--color-orange-text);
}

.rp-pill--toast-error {
  background-color: var(--color-red-tint);
  border-color: var(--color-red);
  color: var(--color-red-text);
}

.rp-pill__dot {
  width: 0.5rem;
  height: 0.5rem;
  border-radius: var(--radius-pill);
  flex-shrink: 0;
}

.rp-pill__dot--ok {
  background-color: var(--color-green);
}

.rp-pill__dot--active {
  background-color: var(--color-accent);
}

.rp-pill__icon,
.rp-pill__close {
  flex-shrink: 0;
}

.rp-pill__text {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

@media (prefers-reduced-motion: reduce) {
  .rp-pill {
    transition: none;
  }
}
</style>
