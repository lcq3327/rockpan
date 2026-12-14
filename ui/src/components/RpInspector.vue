<script setup lang="ts">
import { X } from 'lucide-vue-next'
import RpSheet from './RpSheet.vue'

defineProps<{
  open: boolean
  title: string
  subtitle?: string
  badge?: string
  loading?: boolean
  wideDesktop: boolean
}>()

const emit = defineEmits<{
  close: []
}>()
</script>

<template>
  <aside
    v-if="wideDesktop && open"
    class="rp-inspector"
    aria-label="属性详情面板"
  >
    <header class="rp-inspector__header">
      <div class="rp-inspector__heading">
        <div class="rp-inspector__title-row">
          <h2 class="rp-inspector__title">{{ title }}</h2>
          <span v-if="badge" class="rp-inspector__badge">{{ badge }}</span>
        </div>
        <p v-if="subtitle" class="rp-inspector__subtitle">{{ subtitle }}</p>
      </div>
      <button
        type="button"
        class="rp-inspector__close"
        aria-label="关闭详情面板"
        @click="emit('close')"
      >
        <X :size="18" :stroke-width="1.5" />
      </button>
    </header>

    <div class="rp-inspector__body" :aria-busy="loading || undefined">
      <slot />
    </div>

    <footer v-if="$slots.footer" class="rp-inspector__footer">
      <slot name="footer" />
    </footer>
  </aside>

  <RpSheet
    v-else-if="!wideDesktop"
    :open="open"
    :title="title"
    @close="emit('close')"
  >
    <p v-if="subtitle" class="rp-inspector__sheet-sub">{{ subtitle }}</p>
    <slot />
    <template v-if="$slots.footer" #footer>
      <slot name="footer" />
    </template>
  </RpSheet>
</template>

<style scoped>
.rp-inspector {
  width: 21rem;
  flex-shrink: 0;
  display: flex;
  flex-direction: column;
  background-color: var(--color-bg-tertiary);
  border-left: 1px solid var(--color-separator);
  min-height: 0;
  box-shadow: var(--shadow-xs);
}

.rp-inspector__header {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: var(--space-2);
  padding: var(--space-4) var(--space-4) var(--space-3);
  border-bottom: 1px solid var(--color-separator);
}

.rp-inspector__heading {
  min-width: 0;
  flex: 1;
}

.rp-inspector__title-row {
  display: flex;
  align-items: center;
  gap: var(--space-2);
  min-width: 0;
}

.rp-inspector__title {
  margin: 0;
  font-size: var(--text-title-3);
  font-weight: 700;
  color: var(--color-label-primary);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.rp-inspector__badge {
  padding: 0.0625rem var(--space-2);
  border-radius: var(--radius-pill);
  border: 1px solid var(--color-separator);
  background-color: var(--color-bg-secondary);
  color: var(--color-accent-text);
  font-size: var(--text-caption);
  font-weight: 600;
  flex-shrink: 0;
}

.rp-inspector__subtitle {
  margin: var(--space-1) 0 0;
  font-size: var(--text-footnote);
  color: var(--color-label-secondary);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.rp-inspector__sheet-sub {
  margin: 0;
  font-size: var(--text-footnote);
  color: var(--color-label-secondary);
}

.rp-inspector__close {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  min-width: 2.75rem;
  min-height: 2.75rem;
  border: none;
  border-radius: var(--radius-xs);
  background: transparent;
  color: var(--color-label-secondary);
  cursor: pointer;
  flex-shrink: 0;
}

.rp-inspector__close:hover {
  background-color: var(--color-bg-hover);
  color: var(--color-label-primary);
}

.rp-inspector__close:focus-visible {
  outline: 2px solid var(--color-focus);
  outline-offset: 2px;
}

.rp-inspector__body {
  flex: 1;
  min-height: 0;
  overflow-y: auto;
  padding: var(--space-4);
  display: flex;
  flex-direction: column;
  gap: var(--space-3);
}

.rp-inspector__footer {
  display: flex;
  flex-wrap: wrap;
  gap: var(--space-2);
  padding: var(--space-3) var(--space-4);
  border-top: 1px solid var(--color-separator);
}
</style>
