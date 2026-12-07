<script setup lang="ts">
import { ArrowUpDown, HardDrive, Lock, Settings, ShieldCheck } from 'lucide-vue-next'
import type { NavKey } from './RpSidebar.vue'

defineProps<{
  active: NavKey
  activeMountsCount: number
  activeTransfersCount?: number
}>()

const emit = defineEmits<{
  select: [key: NavKey]
}>()

const tabs: Array<{ key: NavKey; shortLabel: string; ariaLabel: string }> = [
  { key: 'preflight', shortLabel: '体检', ariaLabel: '概览与环境体检' },
  { key: 'mounts', shortLabel: '挂载', ariaLabel: '网盘账号与挂载' },
  { key: 'transfers', shortLabel: '传输', ariaLabel: '断点传输与备份' },
  { key: 'cryptshare', shortLabel: '加密分享', ariaLabel: '加密视图与分享' },
  { key: 'settings', shortLabel: '设置', ariaLabel: '偏好设置与安全' }
]

function handleTap(key: NavKey) {
  window.RockPanAndroid?.hapticTick?.()
  emit('select', key)
}
</script>

<template>
  <!-- 严格遵循 D-006 与 §20.3/§20.8：最多 5 项底部导航，触控目标 >=44px，绝不绘制 iOS 底部返回手势横线 -->
  <nav class="rp-tabbar" aria-label="移动端主导航">
    <button
      v-for="tab in tabs"
      :key="tab.key"
      type="button"
      class="rp-tabbar__item"
      :class="{ 'rp-tabbar__item--active': active === tab.key }"
      :aria-label="tab.ariaLabel"
      :aria-current="active === tab.key ? 'page' : undefined"
      @click="handleTap(tab.key)"
    >
      <span class="rp-tabbar__icon-wrap">
        <ShieldCheck v-if="tab.key === 'preflight'" :size="22" :stroke-width="1.5" />
        <HardDrive v-else-if="tab.key === 'mounts'" :size="22" :stroke-width="1.5" />
        <ArrowUpDown v-else-if="tab.key === 'transfers'" :size="22" :stroke-width="1.5" />
        <Lock v-else-if="tab.key === 'cryptshare'" :size="22" :stroke-width="1.5" />
        <Settings v-else :size="22" :stroke-width="1.5" />
        <span
          v-if="tab.key === 'mounts' && activeMountsCount > 0"
          class="rp-tabbar__badge"
        >
          {{ activeMountsCount }}
        </span>
        <span
          v-if="tab.key === 'transfers' && (activeTransfersCount ?? 0) > 0"
          class="rp-tabbar__badge"
        >
          {{ activeTransfersCount }}
        </span>
      </span>
      <span class="rp-tabbar__label">{{ tab.shortLabel }}</span>
    </button>
  </nav>
</template>

<style scoped>
.rp-tabbar {
  display: grid;
  grid-template-columns: repeat(5, minmax(0, 1fr));
  align-items: center;
  min-height: 3.25rem;
  padding: var(--space-1) var(--space-2) calc(var(--space-1) + env(safe-area-inset-bottom, 0px));
  background-color: var(--color-material-glass);
  backdrop-filter: blur(20px) saturate(180%);
  border-top: 1px solid var(--color-separator);
  flex-shrink: 0;
}

.rp-tabbar__item {
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 0.125rem;
  min-height: 2.75rem;
  min-width: 2.75rem;
  padding: var(--space-1);
  border: none;
  border-radius: var(--radius-xs);
  background: transparent;
  color: var(--color-label-secondary);
  font-size: var(--text-caption);
  font-weight: 500;
  cursor: pointer;
  transition: color var(--dur-fast) var(--ease-press),
    transform var(--dur-fast) var(--ease-press);
}

.rp-tabbar__item:active {
  transform: scale(0.95);
}

.rp-tabbar__item:focus-visible {
  outline: 2px solid var(--color-focus);
  outline-offset: -2px;
}

.rp-tabbar__item--active {
  color: var(--color-accent);
  font-weight: 600;
}

.rp-tabbar__icon-wrap {
  position: relative;
  display: inline-flex;
  align-items: center;
  justify-content: center;
}

.rp-tabbar__badge {
  position: absolute;
  top: -0.25rem;
  right: -0.625rem;
  min-width: 1rem;
  padding: 0 var(--space-1);
  border-radius: var(--radius-pill);
  background-color: var(--color-accent);
  color: var(--color-accent-contrast);
  font-size: var(--text-caption);
  font-weight: 700;
  line-height: 1.2;
}

.rp-tabbar__label {
  line-height: 1.1;
}
</style>
