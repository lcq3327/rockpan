<script setup lang="ts">
defineProps<{
  title?: string
  footer?: string
  loading?: boolean
  empty?: boolean
  emptyText?: string
}>()
</script>

<template>
  <section class="rp-list-group">
    <header v-if="title || $slots.action" class="rp-list-group__header">
      <h2 v-if="title" class="rp-list-group__title">{{ title }}</h2>
      <div v-if="$slots.action" class="rp-list-group__action">
        <slot name="action" />
      </div>
    </header>

    <div class="rp-list-group__card">
      <div v-if="loading" class="rp-list-group__skeleton" aria-busy="true">
        <div class="rp-list-group__skeleton-bar" />
        <div class="rp-list-group__skeleton-bar" />
      </div>
      <div v-else-if="empty" class="rp-list-group__empty">
        <p class="rp-list-group__empty-text">{{ emptyText || '暂无条目' }}</p>
        <slot name="emptyAction" />
      </div>
      <div v-else class="rp-list-group__rows">
        <slot />
      </div>
    </div>

    <p v-if="footer" class="rp-list-group__footer">{{ footer }}</p>
  </section>
</template>

<style scoped>
.rp-list-group {
  margin-bottom: var(--space-6);
}

.rp-list-group__header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: 0 var(--space-2) var(--space-2);
}

.rp-list-group__title {
  margin: 0;
  font-size: var(--text-subheadline);
  font-weight: 600;
  color: var(--color-label-secondary);
}

.rp-list-group__card {
  background-color: var(--color-bg-tertiary);
  border-radius: var(--radius-md);
  box-shadow: var(--shadow-card);
  overflow: hidden;
}

.rp-list-group__rows :deep(.rp-row + .rp-row) {
  border-top: 1px solid var(--color-separator);
}

.rp-list-group__skeleton {
  display: flex;
  flex-direction: column;
  gap: var(--space-3);
  padding: var(--space-4);
}

.rp-list-group__skeleton-bar {
  height: 1.25rem;
  border-radius: var(--radius-xs);
  background-color: var(--color-bg-secondary);
}

.rp-list-group__empty {
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: var(--space-3);
  padding: var(--space-8) var(--space-4);
  text-align: center;
}

.rp-list-group__empty-text {
  margin: 0;
  font-size: var(--text-body);
  color: var(--color-label-secondary);
}

.rp-list-group__footer {
  margin: var(--space-2) var(--space-2) 0;
  font-size: var(--text-footnote);
  color: var(--color-label-secondary);
}

@media (max-width: 767px) {
  .rp-list-group {
    margin-bottom: var(--space-4);
  }

  .rp-list-group__header {
    padding: 0 var(--space-3) var(--space-2);
  }

  .rp-list-group__title {
    font-size: var(--text-footnote);
    color: var(--color-label-group);
  }

  .rp-list-group__card {
    border-radius: var(--radius-lg);
    border: 1px solid var(--color-separator);
    box-shadow: none;
  }

  .rp-list-group__footer {
    margin: var(--space-2) var(--space-3) 0;
  }
}
</style>
