<script setup lang="ts">
import { AlertTriangle, Check, X } from 'lucide-vue-next'

defineProps<{
  tone: 'info' | 'success' | 'warn' | 'error'
  message: string
}>()

const emit = defineEmits<{
  dismiss: []
}>()
</script>

<template>
  <div
    v-if="message"
    class="rp-banner"
    :class="`rp-banner--${tone}`"
    :role="tone === 'error' || tone === 'warn' ? 'alert' : 'status'"
    :aria-live="tone === 'error' ? 'assertive' : 'polite'"
  >
    <Check v-if="tone === 'success'" :size="18" :stroke-width="1.5" />
    <AlertTriangle v-else :size="18" :stroke-width="1.5" />
    <span class="rp-banner__text">{{ message }}</span>
    <button
      type="button"
      class="rp-banner__close"
      aria-label="关闭通知横幅"
      @click="emit('dismiss')"
    >
      <X :size="16" :stroke-width="1.5" />
    </button>
  </div>
</template>

<style scoped>
.rp-banner {
  display: flex;
  align-items: center;
  gap: var(--space-3);
  padding: var(--space-3) var(--space-4);
  margin-bottom: var(--space-4);
  border-radius: var(--radius-md);
  font-size: var(--text-body);
  font-weight: 500;
}

.rp-banner--info {
  background-color: var(--color-accent-tint);
  color: var(--color-accent);
}

.rp-banner--success {
  background-color: var(--color-green-tint);
  color: var(--color-green);
}

.rp-banner--warn {
  background-color: var(--color-orange-tint);
  color: var(--color-orange);
}

.rp-banner--error {
  background-color: var(--color-red-tint);
  color: var(--color-red);
}

.rp-banner__text {
  flex: 1;
}

.rp-banner__close {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  min-width: 2.75rem;
  min-height: 2.75rem;
  border: none;
  border-radius: var(--radius-xs);
  background: transparent;
  color: inherit;
  cursor: pointer;
}
</style>
