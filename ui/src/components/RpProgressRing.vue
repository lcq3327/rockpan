<script setup lang="ts">
import { computed } from 'vue'
import { Check, Pause, Play } from 'lucide-vue-next'

const props = defineProps<{
  percent: number
  status: 'queued' | 'running' | 'paused' | 'done' | 'failed'
  disabled?: boolean
  ariaLabel?: string
}>()

const emit = defineEmits<{
  toggle: []
}>()

const RADIUS = 15
const CIRCUMFERENCE = 2 * Math.PI * RADIUS

const clampedPercent = computed(() => {
  if (props.status === 'done') return 100
  if (!Number.isFinite(props.percent)) return 0
  return Math.max(0, Math.min(100, Math.round(props.percent)))
})

const dashOffset = computed(() => {
  const ratio = clampedPercent.value / 100
  return CIRCUMFERENCE * (1 - ratio)
})

const computedAriaLabel = computed(() => {
  if (props.ariaLabel) return props.ariaLabel
  if (props.status === 'done') return `已完成 ${clampedPercent.value}%`
  if (props.status === 'running' || props.status === 'queued') {
    return `暂停任务（已完成 ${clampedPercent.value}%）`
  }
  return `继续传输任务（已完成 ${clampedPercent.value}%）`
})

const isInteractive = computed(() => props.status !== 'done' && !props.disabled)

function handleClick() {
  if (!isInteractive.value) return
  emit('toggle')
}
</script>

<template>
  <button
    type="button"
    class="rp-ring-btn"
    :class="[
      `rp-ring-btn--${status}`,
      { 'rp-ring-btn--disabled': disabled && status !== 'done' }
    ]"
    :disabled="!isInteractive"
    :aria-label="computedAriaLabel"
    @click="handleClick"
  >
    <svg
      class="rp-ring-btn__svg"
      viewBox="0 0 36 36"
      width="34"
      height="34"
      aria-hidden="true"
    >
      <circle class="rp-ring-btn__track" cx="18" cy="18" :r="RADIUS" />
      <circle
        class="rp-ring-btn__arc"
        cx="18"
        cy="18"
        :r="RADIUS"
        :stroke-dasharray="CIRCUMFERENCE"
        :stroke-dashoffset="dashOffset"
      />
    </svg>
    <span class="rp-ring-btn__icon" aria-hidden="true">
      <Check v-if="status === 'done'" :size="14" :stroke-width="1.8" />
      <Pause v-else-if="status === 'running' || status === 'queued'" :size="14" :stroke-width="1.8" />
      <Play v-else :size="14" :stroke-width="1.8" />
    </span>
  </button>
</template>

<style scoped>
.rp-ring-btn {
  position: relative;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 2.75rem;
  height: 2.75rem;
  min-width: 2.75rem;
  min-height: 2.75rem;
  padding: 0;
  border: none;
  border-radius: var(--radius-pill);
  background-color: transparent;
  color: var(--color-accent);
  cursor: pointer;
  flex-shrink: 0;
  transition: transform var(--dur-fast) var(--ease-press),
    background-color var(--dur-fast) var(--ease-press);
}

.rp-ring-btn:hover:not(:disabled) {
  background-color: var(--color-bg-secondary);
}

.rp-ring-btn:active:not(:disabled) {
  transform: scale(0.94);
}

.rp-ring-btn:focus-visible {
  outline: 2px solid var(--color-focus);
  outline-offset: 2px;
}

.rp-ring-btn--done {
  color: var(--color-green);
  cursor: default;
}

.rp-ring-btn--paused {
  color: var(--color-orange);
}

.rp-ring-btn--failed {
  color: var(--color-red);
}

.rp-ring-btn--disabled {
  opacity: 0.45;
  cursor: not-allowed;
}

.rp-ring-btn__svg {
  transform: rotate(-90deg);
}

.rp-ring-btn__track {
  fill: none;
  stroke: var(--color-ring-track);
  stroke-width: 2.75;
}

.rp-ring-btn__arc {
  fill: none;
  stroke: currentColor;
  stroke-width: 2.75;
  stroke-linecap: round;
  transition: stroke-dashoffset var(--dur-normal) var(--ease-press);
}

.rp-ring-btn__icon {
  position: absolute;
  inset: 0;
  display: flex;
  align-items: center;
  justify-content: center;
  pointer-events: none;
}

@media (prefers-reduced-motion: reduce) {
  .rp-ring-btn,
  .rp-ring-btn__arc {
    transition: none;
  }
}
</style>
