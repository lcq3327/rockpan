<script setup lang="ts">
import { type Component, computed, nextTick, onUnmounted, ref, watch } from 'vue'
import { Check } from 'lucide-vue-next'
import { triggerHaptic } from '../utils/haptics'

export interface ActionSheetItem {
  id: string
  label: string
  sublabel?: string
  icon?: Component
  danger?: boolean
  active?: boolean
  disabled?: boolean
  disabledReason?: string
  group?: string | number
}

const props = withDefaults(
  defineProps<{
    open: boolean
    title?: string
    subtitle?: string
    items: ActionSheetItem[]
    cancelLabel?: string
  }>(),
  {
    title: '',
    subtitle: '',
    cancelLabel: '取消'
  }
)

const emit = defineEmits<{
  close: []
  select: [item: ActionSheetItem]
}>()

const sheetEl = ref<HTMLElement | null>(null)
let prevFocus: HTMLElement | null = null

const groupedItems = computed(() => {
  const groups: ActionSheetItem[][] = []
  let current: ActionSheetItem[] = []
  let lastGroup: string | number | undefined = undefined
  for (const item of props.items) {
    if (current.length > 0 && item.group !== lastGroup) {
      groups.push(current)
      current = []
    }
    current.push(item)
    lastGroup = item.group
  }
  if (current.length > 0) {
    groups.push(current)
  }
  return groups
})

function handleKeydown(ev: KeyboardEvent) {
  if (!props.open) return
  if (ev.key === 'Escape') {
    ev.preventDefault()
    ev.stopPropagation()
    emit('close')
  }
}

function handleAndroidBack(ev: Event) {
  if (!props.open) return
  ev.preventDefault()
  emit('close')
}

function handleBackdropClick() {
  emit('close')
}

function handleCancelClick() {
  triggerHaptic('light')
  emit('close')
}

function handleItemClick(item: ActionSheetItem) {
  if (item.disabled) {
    triggerHaptic('reject')
    return
  }
  triggerHaptic(item.danger ? 'medium' : 'light')
  emit('select', item)
  emit('close')
}

watch(
  () => props.open,
  async (isOpen) => {
    if (isOpen) {
      prevFocus = document.activeElement as HTMLElement | null
      window.addEventListener('keydown', handleKeydown, true)
      window.addEventListener('rockpan:back', handleAndroidBack)
      await nextTick()
      sheetEl.value?.focus({ preventScroll: true })
    } else {
      window.removeEventListener('keydown', handleKeydown, true)
      window.removeEventListener('rockpan:back', handleAndroidBack)
      prevFocus?.focus?.()
      prevFocus = null
    }
  },
  { immediate: true }
)

onUnmounted(() => {
  window.removeEventListener('keydown', handleKeydown, true)
  window.removeEventListener('rockpan:back', handleAndroidBack)
})
</script>

<template>
  <Teleport to="body">
    <Transition name="rp-as-fade">
      <div
        v-if="open"
        class="rp-as-backdrop"
        @click.self="handleBackdropClick"
      >
        <div
          ref="sheetEl"
          class="rp-as"
          role="dialog"
          aria-modal="true"
          :aria-label="title || '操作菜单'"
          tabindex="-1"
        >
          <div class="rp-as__card">
            <div v-if="title || subtitle" class="rp-as__header">
              <div v-if="title" class="rp-as__title">{{ title }}</div>
              <div v-if="subtitle" class="rp-as__subtitle">{{ subtitle }}</div>
            </div>

            <div class="rp-as__groups">
              <div
                v-for="(group, gIdx) in groupedItems"
                :key="gIdx"
                class="rp-as__group"
                :class="{ 'rp-as__group--separated': gIdx > 0 }"
              >
                <button
                  v-for="item in group"
                  :key="item.id"
                  type="button"
                  class="rp-as__item"
                  :class="{
                    'rp-as__item--danger': item.danger && !item.disabled,
                    'rp-as__item--active': item.active && !item.disabled,
                    'rp-as__item--disabled': item.disabled
                  }"
                  :aria-disabled="item.disabled ? 'true' : undefined"
                  @click="handleItemClick(item)"
                >
                  <component
                    :is="item.icon"
                    v-if="item.icon"
                    :size="20"
                    :stroke-width="1.65"
                    class="rp-as__icon"
                    aria-hidden="true"
                  />
                  <span class="rp-as__text">
                    <span class="rp-as__label">{{ item.label }}</span>
                    <span
                      v-if="item.disabled && item.disabledReason"
                      class="rp-as__sublabel"
                    >
                      {{ item.disabledReason }}
                    </span>
                    <span v-else-if="item.sublabel" class="rp-as__sublabel">
                      {{ item.sublabel }}
                    </span>
                  </span>
                  <Check
                    v-if="item.active"
                    :size="18"
                    :stroke-width="2.1"
                    class="rp-as__check"
                    aria-hidden="true"
                  />
                </button>
              </div>
            </div>
          </div>

          <button
            type="button"
            class="rp-as__cancel"
            @click="handleCancelClick"
          >
            {{ cancelLabel }}
          </button>
        </div>
      </div>
    </Transition>
  </Teleport>
</template>

<style scoped>
.rp-as-backdrop {
  position: fixed;
  inset: 0;
  z-index: 1200;
  display: flex;
  align-items: flex-end;
  justify-content: center;
  padding:
    var(--space-3)
    calc(var(--space-2) + var(--safe-right))
    calc(var(--space-2) + var(--safe-bottom))
    calc(var(--space-2) + var(--safe-left));
  background-color: var(--color-overlay-backdrop);
}

.rp-as {
  width: 100%;
  max-width: 28rem;
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
  outline: none;
}

.rp-as__card {
  border-radius: var(--radius-lg);
  border: 1px solid var(--color-separator);
  background-color: var(--color-material-glass);
  backdrop-filter: blur(20px) saturate(180%);
  -webkit-backdrop-filter: blur(20px) saturate(180%);
  box-shadow: var(--shadow-sheet);
  overflow: hidden;
  max-height: 72dvh;
  display: flex;
  flex-direction: column;
}

.rp-as__header {
  padding: var(--space-3) var(--space-4);
  border-bottom: 1px solid var(--color-separator);
  text-align: center;
  flex-shrink: 0;
}

.rp-as__title {
  font-size: var(--text-footnote);
  font-weight: 600;
  color: var(--color-label-secondary);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.rp-as__subtitle {
  margin-top: 0.125rem;
  font-size: var(--text-caption);
  color: var(--color-label-secondary);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.rp-as__groups {
  overflow-y: auto;
  -webkit-overflow-scrolling: touch;
}

.rp-as__group--separated {
  border-top: 0.375rem solid var(--color-separator);
}

.rp-as__item {
  width: 100%;
  min-height: 3.25rem;
  display: flex;
  align-items: center;
  gap: var(--space-3);
  padding: var(--space-2) var(--space-4);
  border: none;
  border-bottom: 1px solid var(--color-separator);
  background: transparent;
  color: var(--color-label-primary);
  font-family: inherit;
  font-size: var(--text-body);
  font-weight: 500;
  text-align: left;
  cursor: pointer;
  transition: background-color var(--dur-fast) var(--ease-press);
}

.rp-as__group .rp-as__item:last-child {
  border-bottom: none;
}

.rp-as__item:active:not(.rp-as__item--disabled),
.rp-as__item:hover:not(.rp-as__item--disabled) {
  background-color: var(--color-bg-hover);
}

.rp-as__item:focus-visible {
  outline: 2px solid var(--color-focus);
  outline-offset: -2px;
}

.rp-as__item--danger {
  color: var(--color-red-text);
}

.rp-as__item--active {
  color: var(--color-accent-text);
}

.rp-as__item--disabled {
  color: var(--color-label-tertiary);
  cursor: not-allowed;
}

.rp-as__icon {
  flex-shrink: 0;
}

.rp-as__text {
  flex: 1;
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: 0.125rem;
}

.rp-as__label {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.rp-as__sublabel {
  font-size: var(--text-caption);
  font-weight: 400;
  color: var(--color-label-secondary);
  line-height: 1.3;
}

.rp-as__check {
  flex-shrink: 0;
  color: var(--color-accent-text);
}

.rp-as__cancel {
  width: 100%;
  min-height: 3.375rem;
  border: 1px solid var(--color-separator);
  border-radius: var(--radius-lg);
  background-color: var(--color-bg-tertiary);
  color: var(--color-accent-text);
  font-family: inherit;
  font-size: var(--text-headline);
  font-weight: 600;
  cursor: pointer;
  box-shadow: var(--shadow-card);
  transition: background-color var(--dur-fast) var(--ease-press);
}

.rp-as__cancel:active,
.rp-as__cancel:hover {
  background-color: var(--color-bg-hover);
}

.rp-as__cancel:focus-visible {
  outline: 2px solid var(--color-focus);
  outline-offset: -2px;
}

.rp-as-fade-enter-active,
.rp-as-fade-leave-active {
  transition: opacity var(--dur-sheet) var(--ease-sheet);
}

.rp-as-fade-enter-active .rp-as,
.rp-as-fade-leave-active .rp-as {
  transition: transform var(--dur-sheet) var(--ease-sheet);
}

.rp-as-fade-enter-from,
.rp-as-fade-leave-to {
  opacity: 0;
}

.rp-as-fade-enter-from .rp-as,
.rp-as-fade-leave-to .rp-as {
  transform: translate3d(0, 100%, 0);
}

@media (prefers-reduced-transparency: reduce) {
  .rp-as__card {
    background-color: var(--color-material-solid);
    backdrop-filter: none;
    -webkit-backdrop-filter: none;
  }
}

@media (prefers-reduced-motion: reduce) {
  .rp-as-fade-enter-active,
  .rp-as-fade-leave-active,
  .rp-as-fade-enter-active .rp-as,
  .rp-as-fade-leave-active .rp-as,
  .rp-as__item,
  .rp-as__cancel {
    transition: none;
  }
}

@media (prefers-contrast: more) {
  .rp-as__card,
  .rp-as__cancel {
    border-color: var(--color-separator-high);
  }
}
</style>
