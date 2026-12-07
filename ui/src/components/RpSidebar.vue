<script setup lang="ts">
import { ArrowUpDown, HardDrive, Lock, Settings, ShieldCheck } from 'lucide-vue-next'

export type NavKey = 'preflight' | 'mounts' | 'transfers' | 'cryptshare' | 'settings'

defineProps<{
  active: NavKey
  activeMountsCount: number
  activeTransfersCount?: number
  ready: boolean
}>()

const emit = defineEmits<{
  select: [key: NavKey]
}>()

const navItems: Array<{ key: NavKey; label: string }> = [
  { key: 'preflight', label: '概览与环境体检' },
  { key: 'mounts', label: '网盘账号与挂载' },
  { key: 'transfers', label: '断点传输与备份' },
  { key: 'cryptshare', label: '加密视图与分享' },
  { key: 'settings', label: '偏好设置与安全' }
]
</script>

<template>
  <aside class="rp-sidebar" aria-label="主导航">
    <div class="rp-sidebar__brand">
      <span class="rp-sidebar__title">RockPan</span>
      <span class="rp-sidebar__sub">统一本地挂载引擎</span>
    </div>

    <div class="rp-sidebar__section-label">工作台</div>
    <nav class="rp-sidebar__nav">
      <button
        v-for="item in navItems"
        :key="item.key"
        type="button"
        class="rp-sidebar__item"
        :class="{ 'rp-sidebar__item--active': active === item.key }"
        @click="emit('select', item.key)"
      >
        <ShieldCheck v-if="item.key === 'preflight'" :size="18" :stroke-width="1.5" />
        <HardDrive v-else-if="item.key === 'mounts'" :size="18" :stroke-width="1.5" />
        <ArrowUpDown v-else-if="item.key === 'transfers'" :size="18" :stroke-width="1.5" />
        <Lock v-else-if="item.key === 'cryptshare'" :size="18" :stroke-width="1.5" />
        <Settings v-else :size="18" :stroke-width="1.5" />
        <span class="rp-sidebar__item-text">{{ item.label }}</span>
        <span
          v-if="item.key === 'mounts' && activeMountsCount > 0"
          class="rp-sidebar__counter"
        >
          {{ activeMountsCount }}
        </span>
        <span
          v-if="item.key === 'transfers' && (activeTransfersCount ?? 0) > 0"
          class="rp-sidebar__counter"
        >
          {{ activeTransfersCount }}
        </span>
      </button>
    </nav>

    <div class="rp-sidebar__footer">
      <span
        class="rp-sidebar__dot"
        :class="ready ? 'rp-sidebar__dot--ok' : 'rp-sidebar__dot--warn'"
      />
      <span class="rp-sidebar__footer-text">
        {{ ready ? '系统挂载环境就绪' : '待完成环境体检项' }}
      </span>
    </div>
  </aside>
</template>

<style scoped>
.rp-sidebar {
  width: 15.5rem;
  flex-shrink: 0;
  display: flex;
  flex-direction: column;
  padding: var(--space-4) var(--space-3);
  background-color: var(--color-material-glass);
  backdrop-filter: blur(20px) saturate(180%);
  border-right: 1px solid var(--color-separator);
}

.rp-sidebar__brand {
  display: flex;
  flex-direction: column;
  padding: var(--space-2) var(--space-3) var(--space-4);
}

.rp-sidebar__title {
  font-size: var(--text-title-2);
  font-weight: 700;
  color: var(--color-label-primary);
}

.rp-sidebar__sub {
  font-size: var(--text-footnote);
  color: var(--color-label-secondary);
}

.rp-sidebar__section-label {
  padding: var(--space-2) var(--space-3);
  font-size: var(--text-caption);
  font-weight: 600;
  letter-spacing: 0.03em;
  color: var(--color-label-tertiary);
}

.rp-sidebar__nav {
  display: flex;
  flex-direction: column;
  gap: var(--space-1);
}

.rp-sidebar__item {
  display: flex;
  align-items: center;
  gap: var(--space-3);
  width: 100%;
  min-height: 2.75rem;
  padding: 0 var(--space-3);
  border: none;
  border-radius: var(--radius-sm);
  background-color: transparent;
  color: var(--color-label-primary);
  font-size: var(--text-body);
  font-weight: 500;
  text-align: left;
  cursor: pointer;
  transition: background-color var(--dur-fast) var(--ease-press),
    color var(--dur-fast) var(--ease-press);
}

.rp-sidebar__item:hover {
  background-color: var(--color-bg-secondary);
}

.rp-sidebar__item--active {
  background-color: var(--color-accent-tint);
  color: var(--color-accent);
  font-weight: 600;
}

.rp-sidebar__item-text {
  flex: 1;
}

.rp-sidebar__counter {
  padding: 0.125rem var(--space-2);
  border-radius: var(--radius-pill);
  background-color: var(--color-accent);
  color: var(--color-accent-contrast);
  font-size: var(--text-caption);
  font-weight: 600;
}

.rp-sidebar__footer {
  margin-top: auto;
  display: flex;
  align-items: center;
  gap: var(--space-2);
  padding: var(--space-3);
  border-top: 1px solid var(--color-separator);
  font-size: var(--text-footnote);
  color: var(--color-label-secondary);
}

.rp-sidebar__dot {
  width: 0.5rem;
  height: 0.5rem;
  border-radius: var(--radius-pill);
}

.rp-sidebar__dot--ok {
  background-color: var(--color-green);
}

.rp-sidebar__dot--warn {
  background-color: var(--color-orange);
}

@media (max-width: 56rem) {
  .rp-sidebar {
    display: none;
  }
}
</style>
