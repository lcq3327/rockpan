<script setup lang="ts">
import { triggerHaptic } from '../utils/haptics'

const props = defineProps<{
  modelValue: boolean
  disabled?: boolean
  label: string
}>()

const emit = defineEmits<{
  'update:modelValue': [value: boolean]
}>()

function onToggle() {
  if (props.disabled) return
  triggerHaptic('light')
  emit('update:modelValue', !props.modelValue)
}
</script>

<template>
  <button
    type="button"
    role="switch"
    class="rp-switch-hit"
    :aria-checked="modelValue"
    :aria-label="label"
    :disabled="disabled"
    @click="onToggle"
  >
    <span class="rp-switch" :class="{ 'rp-switch--on': modelValue }">
      <span class="rp-switch__knob" />
    </span>
  </button>
</template>

<style scoped>
.rp-switch-hit {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  min-width: 3.25rem;
  min-height: 2.75rem;
  padding: 0;
  border: none;
  background: transparent;
  cursor: pointer;
}

.rp-switch-hit:disabled {
  opacity: 0.45;
  cursor: not-allowed;
}

.rp-switch {
  position: relative;
  width: 3.1875rem;
  height: 1.9375rem;
  border-radius: var(--radius-pill);
  background-color: var(--color-switch-track);
  transition: background-color var(--dur-normal) var(--ease-sheet);
}

.rp-switch--on {
  background-color: var(--color-green);
}

.rp-switch__knob {
  position: absolute;
  top: 0.125rem;
  left: 0.125rem;
  width: 1.6875rem;
  height: 1.6875rem;
  border-radius: var(--radius-pill);
  background-color: var(--color-switch-knob);
  box-shadow: var(--shadow-knob);
  transition: transform var(--dur-normal) var(--ease-sheet);
}

.rp-switch--on .rp-switch__knob {
  transform: translateX(1.25rem);
}

.rp-switch-hit:active:not(:disabled) .rp-switch__knob {
  transform: scale(1.05);
}

.rp-switch-hit:active:not(:disabled) .rp-switch--on .rp-switch__knob {
  transform: translateX(1.25rem) scale(1.05);
}
</style>
