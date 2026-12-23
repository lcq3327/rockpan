<script setup lang="ts">
import { onMounted, onUnmounted, ref, watch } from 'vue'
import { X } from 'lucide-vue-next'
import { triggerHaptic } from '../utils/haptics'

const props = withDefaults(
  defineProps<{
    open: boolean
    title: string
    cancelLabel?: string
    confirmLabel?: string
    confirmDisabled?: boolean
    confirmBusy?: boolean
    dismissible?: boolean
  }>(),
  {
    cancelLabel: '取消',
    confirmLabel: '',
    confirmDisabled: false,
    confirmBusy: false,
    dismissible: true
  }
)

const emit = defineEmits<{
  close: []
  confirm: []
}>()

const sheetBodyEl = ref<HTMLElement | null>(null)
const dragOffsetY = ref(0)

let dragActive = false
let dragLocked = false
let startedFromChrome = false
let startX = 0
let startY = 0
let startTime = 0
let lastTime = 0

function resetDrag() {
  dragActive = false
  dragLocked = false
  startedFromChrome = false
  dragOffsetY.value = 0
}

watch(
  () => props.open,
  (isOpen) => {
    if (!isOpen) resetDrag()
  }
)

function onBackdropClick() {
  if (props.dismissible) {
    emit('close')
  }
}

function onTouchStart(ev: TouchEvent) {
  if (!props.open || !props.dismissible || ev.touches.length !== 1) return
  if (typeof window !== 'undefined' && window.innerWidth >= 768) return
  const touch = ev.touches[0]
  const target = ev.target as HTMLElement | null
  startedFromChrome = Boolean(target?.closest('.rp-sheet__grabber-wrap, .rp-sheet__header'))
  const atBodyTop = (sheetBodyEl.value?.scrollTop ?? 0) <= 0
  if (!startedFromChrome && !atBodyTop) {
    dragActive = false
    return
  }
  dragActive = true
  dragLocked = false
  startX = touch.clientX
  startY = touch.clientY
  startTime = performance.now()
  lastTime = startTime
}

function onTouchMove(ev: TouchEvent) {
  if (!dragActive || ev.touches.length !== 1) return
  const touch = ev.touches[0]
  const dx = touch.clientX - startX
  const dy = touch.clientY - startY

  if (!dragLocked) {
    if (dy <= 8) {
      if (dy < -8 || Math.abs(dx) > 12) {
        dragActive = false
      }
      return
    }
    if (!startedFromChrome && (sheetBodyEl.value?.scrollTop ?? 0) > 0) {
      dragActive = false
      return
    }
    if (dy <= Math.abs(dx) * 1.2) {
      return
    }
    dragLocked = true
  }

  if (ev.cancelable) ev.preventDefault()
  dragOffsetY.value = Math.max(0, dy)
  lastTime = performance.now()
}

function onTouchEnd() {
  if (!dragActive) return
  const moved = dragOffsetY.value
  const dt = Math.max(16, lastTime - startTime)
  const velocityY = moved / dt
  const shouldClose = dragLocked && (moved >= 100 || (moved >= 48 && velocityY >= 0.55))
  resetDrag()
  if (shouldClose) {
    triggerHaptic('light')
    emit('close')
  }
}

function onKeydown(e: KeyboardEvent) {
  if (props.open && props.dismissible && e.key === 'Escape') {
    emit('close')
  }
}

function onAndroidBack(e: Event) {
  if (!props.open) return
  e.preventDefault()
  if (props.dismissible) {
    emit('close')
  }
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
  <Transition name="rp-sheet-fade">
    <div v-if="open" class="rp-sheet-backdrop" @click.self="onBackdropClick">
      <div
        class="rp-sheet"
        role="dialog"
        aria-modal="true"
        :aria-label="title"
        :style="dragOffsetY > 0 ? { transform: `translateY(${dragOffsetY}px)`, transition: 'none' } : undefined"
        @touchstart.passive="onTouchStart"
        @touchmove="onTouchMove"
        @touchend="onTouchEnd"
        @touchcancel="resetDrag"
      >
        <div class="rp-sheet__grabber-wrap" aria-hidden="true">
          <span class="rp-sheet__grabber" />
        </div>

        <header class="rp-sheet__header">
          <div class="rp-sheet__header-left">
            <button
              v-if="dismissible"
              type="button"
              class="rp-sheet__mobile-cancel"
              @click="emit('close')"
            >
              {{ cancelLabel }}
            </button>
          </div>

          <h3 class="rp-sheet__title">{{ title }}</h3>

          <div class="rp-sheet__header-right">
            <slot name="trailing">
              <button
                v-if="confirmLabel"
                type="button"
                class="rp-sheet__mobile-confirm"
                :disabled="confirmDisabled || confirmBusy"
                @click="emit('confirm')"
              >
                {{ confirmBusy ? '处理中…' : confirmLabel }}
              </button>
            </slot>
            <button
              v-if="dismissible"
              type="button"
              class="rp-sheet__close"
              aria-label="关闭弹窗面板"
              @click="emit('close')"
            >
              <X :size="18" :stroke-width="1.5" />
            </button>
          </div>
        </header>

        <div ref="sheetBodyEl" class="rp-sheet__body">
          <slot />
        </div>

        <footer v-if="$slots.footer" class="rp-sheet__footer">
          <slot name="footer" />
        </footer>
      </div>
    </div>
  </Transition>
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
  -webkit-backdrop-filter: blur(20px) saturate(180%);
  box-shadow: var(--shadow-sheet);
  border: 1px solid var(--color-separator);
  overflow: hidden;
  transition: transform var(--dur-sheet) var(--ease-sheet),
    opacity var(--dur-normal) var(--ease-sheet);
}

.rp-sheet__grabber-wrap {
  display: none;
}

.rp-sheet__grabber {
  width: 2.25rem;
  height: 0.3125rem;
  border-radius: var(--radius-pill);
  background-color: var(--color-grabber);
}

.rp-sheet__header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-2);
  padding: var(--space-3) var(--space-4);
  border-bottom: 1px solid var(--color-separator);
}

.rp-sheet__header-left {
  display: none;
}

.rp-sheet__header-right {
  display: flex;
  align-items: center;
  justify-content: flex-end;
}

.rp-sheet__mobile-cancel,
.rp-sheet__mobile-confirm {
  display: none;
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
  .rp-sheet-fade-enter-active,
  .rp-sheet-fade-leave-active {
    transition: opacity var(--dur-normal) var(--ease-sheet);
  }

  .rp-sheet-fade-enter-from,
  .rp-sheet-fade-leave-to {
    opacity: 0;
  }

  .rp-sheet-fade-enter-active .rp-sheet,
  .rp-sheet-fade-leave-active .rp-sheet {
    transition: transform var(--dur-sheet) var(--ease-sheet);
  }
  .rp-sheet-backdrop {
    align-items: flex-end;
    padding: 0;
  }

  .rp-sheet {
    max-width: 100%;
    max-height: 92dvh;
    border-radius: var(--radius-lg) var(--radius-lg) 0 0;
    border-left: none;
    border-right: none;
    border-bottom: none;
    padding-bottom: var(--safe-bottom);
  }

  .rp-sheet__grabber-wrap {
    display: flex;
    align-items: center;
    justify-content: center;
    padding: var(--space-2) 0 var(--space-1);
    flex-shrink: 0;
  }

  .rp-sheet__header {
    display: grid;
    grid-template-columns: minmax(4rem, 1fr) minmax(0, auto) minmax(4rem, 1fr);
    align-items: center;
    min-height: 2.75rem;
    padding: 0 var(--space-2) var(--space-2);
  }

  .rp-sheet__header-left {
    display: flex;
    align-items: center;
    justify-content: flex-start;
  }

  .rp-sheet__title {
    font-size: var(--text-headline);
    font-weight: 600;
    text-align: center;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .rp-sheet__mobile-cancel,
  .rp-sheet__mobile-confirm {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    min-height: 2.75rem;
    padding: 0 var(--space-2);
    border: none;
    border-radius: var(--radius-xs);
    background: transparent;
    color: var(--color-accent-text);
    font-size: var(--text-body);
    font-weight: 400;
    white-space: nowrap;
    cursor: pointer;
  }

  .rp-sheet__mobile-confirm {
    font-weight: 600;
  }

  .rp-sheet__mobile-confirm:disabled {
    opacity: 0.4;
    cursor: not-allowed;
  }

  .rp-sheet__close {
    display: none;
  }

  .rp-sheet__body {
    padding: var(--space-3) var(--space-4);
    gap: var(--space-3);
    overscroll-behavior: contain;
  }

  .rp-sheet__footer {
    flex-wrap: wrap;
    padding: var(--space-3) var(--space-4);
  }

  .rp-sheet-fade-enter-from .rp-sheet,
  .rp-sheet-fade-leave-to .rp-sheet {
    opacity: 1;
    transform: translateY(100%);
  }
}
</style>
