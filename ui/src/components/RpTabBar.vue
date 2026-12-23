<script setup lang="ts">
import { ArrowUpDown, HardDrive, Settings, Share2 } from 'lucide-vue-next'
import type { NavKey } from './RpSidebar.vue'
import { triggerHaptic } from '../utils/haptics'

defineProps<{
  active: NavKey
  drivesCount?: number
  activeTransfersCount?: number
}>()

const emit = defineEmits<{
  select: [key: NavKey]
}>()

const tabs: Array<{ key: NavKey; shortLabel: string; ariaLabel: string }> = [
  { key: 'drives', shortLabel: '网盘', ariaLabel: '我的网盘与文件工作区' },
  { key: 'transfers', shortLabel: '传输', ariaLabel: '断点传输与备份' },
  { key: 'share', shortLabel: '分享', ariaLabel: '分享免转存解析' },
  { key: 'settings', shortLabel: '设置', ariaLabel: '系统设置与安全' }
]

function handleTap(key: NavKey) {
  triggerHaptic('light')
  emit('select', key)
}
</script>

<template>
  <!-- 严格保留 4 枚底部核心标签，触控目标 >=44px，四向安全区自适应，绝不自绘系统手势横线 -->
  <nav class="rp-tabbar" aria-label="移动端主导航">
    <button
      v-for="tab in tabs"
      :key="tab.key"
      type="button"
      class="rp-tabbar__item"
      :class="{ 'rp-tabbar__item--active': active === tab.key }"
      :title="tab.ariaLabel"
      :aria-current="active === tab.key ? 'page' : undefined"
      @click="handleTap(tab.key)"
    >
      <span class="rp-tabbar__icon-wrap">
        <HardDrive
          v-if="tab.key === 'drives'"
          :size="23"
          :stroke-width="active === tab.key ? 2.1 : 1.6"
        />
        <ArrowUpDown
          v-else-if="tab.key === 'transfers'"
          :size="23"
          :stroke-width="active === tab.key ? 2.1 : 1.6"
        />
        <Share2
          v-else-if="tab.key === 'share'"
          :size="23"
          :stroke-width="active === tab.key ? 2.1 : 1.6"
        />
        <Settings v-else :size="23" :stroke-width="active === tab.key ? 2.1 : 1.6" />
        <span
          v-if="tab.key === 'transfers' && (activeTransfersCount ?? 0) > 0"
          class="rp-tabbar__badge rp-tabular"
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
  grid-template-columns: repeat(4, minmax(0, 1fr));
  align-items: center;
  min-height: 3.125rem;
  padding: var(--space-1) max(var(--space-2), var(--safe-right))
    max(var(--space-1), var(--safe-bottom)) max(var(--space-2), var(--safe-left));
  background-color: var(--color-material-glass);
  backdrop-filter: blur(20px) saturate(180%);
  -webkit-backdrop-filter: blur(20px) saturate(180%);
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
  color: var(--color-accent-text);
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
  background-color: var(--color-red);
  color: var(--color-accent-contrast);
  font-size: var(--text-caption);
  font-weight: 700;
  line-height: 1.25;
}

.rp-tabbar__label {
  line-height: 1.1;
}
</style>
