<script setup lang="ts">
export interface SegmentedOption {
  value: string
  label: string
  count?: number
}

const props = defineProps<{
  modelValue: string
  options: SegmentedOption[]
  ariaLabel?: string
  disabled?: boolean
}>()

const emit = defineEmits<{
  'update:modelValue': [value: string]
}>()

function selectOption(value: string) {
  if (props.disabled || value === props.modelValue) return
  emit('update:modelValue', value)
}
</script>

<template>
  <div
    class="rp-seg"
    :class="{ 'rp-seg--disabled': disabled }"
    role="tablist"
    :aria-label="ariaLabel || '分段切换'"
  >
    <button
      v-for="opt in options"
      :key="opt.value"
      type="button"
      role="tab"
      class="rp-seg__item"
      :class="{ 'rp-seg__item--active': modelValue === opt.value }"
      :aria-selected="modelValue === opt.value"
      :disabled="disabled"
      @click="selectOption(opt.value)"
    >
      <span class="rp-seg__label">{{ opt.label }}</span>
      <span v-if="typeof opt.count === 'number' && opt.count > 0" class="rp-seg__badge">
        {{ opt.count }}
      </span>
    </button>
  </div>
</template>

<style scoped>
.rp-seg {
  display: inline-flex;
  align-items: center;
  gap: var(--space-1);
  padding: var(--space-1);
  border-radius: var(--radius-sm);
  background-color: var(--color-segment-bg);
  max-width: 100%;
  overflow-x: auto;
}

.rp-seg--disabled {
  opacity: 0.45;
  cursor: not-allowed;
}

.rp-seg__item {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  gap: var(--space-1);
  min-width: 2.75rem;
  min-height: 2.75rem;
  padding: 0 var(--space-3);
  border: none;
  border-radius: var(--radius-xs);
  background-color: transparent;
  color: var(--color-label-secondary);
  font-size: var(--text-subheadline);
  font-weight: 600;
  white-space: nowrap;
  cursor: pointer;
  transition: background-color var(--dur-fast) var(--ease-press),
    color var(--dur-fast) var(--ease-press),
    box-shadow var(--dur-fast) var(--ease-press);
}

.rp-seg__item:disabled {
  cursor: not-allowed;
}

.rp-seg__item--active {
  background-color: var(--color-segment-active);
  color: var(--color-label-primary);
  box-shadow: var(--shadow-knob);
}

.rp-seg__item:focus-visible {
  outline: 2px solid var(--color-focus);
  outline-offset: 2px;
}

.rp-seg__badge {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  min-width: 1.25rem;
  padding: 0 var(--space-1);
  border-radius: var(--radius-pill);
  background-color: var(--color-accent-tint);
  color: var(--color-accent);
  font-size: var(--text-caption);
  font-weight: 600;
}

@media (prefers-reduced-motion: reduce) {
  .rp-seg__item {
    transition: none;
  }
}
</style>
