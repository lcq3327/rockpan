<script setup lang="ts">
import { onMounted, onUnmounted } from 'vue'
import { X } from 'lucide-vue-next'

const props = defineProps<{
  open: boolean
  title: string
}>()

const emit = defineEmits<{
  close: []
}>()

function onKeydown(e: KeyboardEvent) {
  if (props.open && e.key === 'Escape') {
    emit('close')
  }
}

function onAndroidBack(e: Event) {
  if (!props.open) return
  e.preventDefault()
  emit('close')
}

onMounted(() => {
  window.addEventListener('keydown', onKeydown)
  window.addEventListener('rockpan:back', onAndroidBack)
})
onUnmounted(() => {
  window.removeEventListener('keydown', onKeydown)
  window.removeEventListener('rockpan:back', onAndroidBack)
})
</script>

<template>
  <div v-if="open" class="rp-sheet-backdrop" @click.self="emit('close')">
    <div class="rp-sheet" role="dialog" aria-modal="true" :aria-label="title">
      <header class="rp-sheet__header">
        <h3 class="rp-sheet__title">{{ title }}</h3>
        <button
          type="button"
          class="rp-sheet__close"
          aria-label="关闭弹窗面板"
          @click="emit('close')"
        >
          <X :size="18" :stroke-width="1.5" />
        </button>
      </header>
      <div class="rp-sheet__body">
        <slot />
      </div>
      <footer v-if="$slots.footer" class="rp-sheet__footer">
        <slot name="footer" />
      </footer>
    </div>
  </div>
</template>

<style scoped>
.rp-sheet-backdrop {
  position: fixed;
  inset: 0;
  z-index: 50;
  display: flex;
  align-items: center;
  justify-content: center;
  padding: var(--space-6);
  background-color: var(--color-overlay-backdrop);
}

.rp-sheet {
  width: 100%;
  max-width: 34rem;
  max-height: 88vh;
  display: flex;
  flex-direction: column;
  border-radius: var(--radius-lg);
  background-color: var(--color-material-glass);
  backdrop-filter: blur(20px) saturate(180%);
  box-shadow: var(--shadow-sheet);
  border: 1px solid var(--color-separator);
  overflow: hidden;
}

.rp-sheet__header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: var(--space-3) var(--space-4);
  border-bottom: 1px solid var(--color-separator);
}

.rp-sheet__title {
  margin: 0;
  font-size: var(--text-title-3);
  font-weight: 600;
  color: var(--color-label-primary);
}

.rp-sheet__close {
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
}

.rp-sheet__body {
  padding: var(--space-4);
  overflow-y: auto;
  display: flex;
  flex-direction: column;
  gap: var(--space-4);
}

.rp-sheet__footer {
  display: flex;
  align-items: center;
  justify-content: flex-end;
  gap: var(--space-3);
  padding: var(--space-3) var(--space-4);
  border-top: 1px solid var(--color-separator);
}

@media (max-width: 767px) {
  .rp-sheet-backdrop {
    align-items: flex-end;
    padding: 0;
  }

  .rp-sheet {
    max-width: 100%;
    max-height: 90dvh;
    border-radius: var(--radius-lg) var(--radius-lg) 0 0;
    border-bottom: none;
    padding-bottom: var(--safe-bottom);
  }

  .rp-sheet__body {
    padding: var(--space-3);
    gap: var(--space-3);
  }

  .rp-sheet__footer {
    flex-wrap: wrap;
    padding: var(--space-3);
  }
}
</style>
