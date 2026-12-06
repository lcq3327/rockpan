<script setup lang="ts">
defineProps<{
  title: string
  subtitle?: string
  statusDot?: 'ok' | 'degraded' | 'error' | 'idle'
}>()
</script>

<template>
  <div class="rp-row">
    <span
      v-if="statusDot"
      class="rp-row__dot"
      :class="`rp-row__dot--${statusDot}`"
      aria-hidden="true"
    />
    <div v-if="$slots.icon" class="rp-row__icon">
      <slot name="icon" />
    </div>
    <div class="rp-row__main">
      <div class="rp-row__title">{{ title }}</div>
      <div v-if="subtitle" class="rp-row__subtitle">{{ subtitle }}</div>
      <slot name="extra" />
    </div>
    <div v-if="$slots.trailing" class="rp-row__trailing">
      <slot name="trailing" />
    </div>
  </div>
</template>

<style scoped>
.rp-row {
  display: flex;
  align-items: center;
  gap: var(--space-3);
  min-height: 3.5rem;
  padding: var(--space-3) var(--space-4);
}

.rp-row__dot {
  width: 0.625rem;
  height: 0.625rem;
  border-radius: var(--radius-pill);
  flex-shrink: 0;
}

.rp-row__dot--ok {
  background-color: var(--color-green);
}

.rp-row__dot--degraded {
  background-color: var(--color-orange);
}

.rp-row__dot--error {
  background-color: var(--color-red);
}

.rp-row__dot--idle {
  background-color: var(--color-gray);
}

.rp-row__icon {
  display: flex;
  align-items: center;
  justify-content: center;
  color: var(--color-accent);
  flex-shrink: 0;
}

.rp-row__main {
  flex: 1;
  min-width: 0;
}

.rp-row__title {
  font-size: var(--text-headline);
  font-weight: 600;
  color: var(--color-label-primary);
}

.rp-row__subtitle {
  margin-top: 0.125rem;
  font-size: var(--text-subheadline);
  color: var(--color-label-secondary);
  word-break: break-word;
}

.rp-row__trailing {
  display: flex;
  align-items: center;
  gap: var(--space-2);
  flex-shrink: 0;
}
</style>
