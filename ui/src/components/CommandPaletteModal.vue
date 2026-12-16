<script setup lang="ts">
import type { DriveEntityDTO, QuickAccessItemDTO } from '../api/client'
import type { NavKey } from './RpSidebar.vue'
import RpSheet from './RpSheet.vue'

// P5-00 预埋全局命令面板槽位（完整过滤、快捷动作与最近命令记忆由 P5-03 实现）。
withDefaults(
  defineProps<{
    open: boolean
    drives?: DriveEntityDTO[]
    favorites?: QuickAccessItemDTO[]
  }>(),
  {
    drives: () => [],
    favorites: () => []
  }
)

const emit = defineEmits<{
  close: []
  selectDrive: [driveId: string]
  selectNav: [key: NavKey]
  openQuickAccess: [item: QuickAccessItemDTO]
  notify: [tone: 'info' | 'success' | 'warn' | 'error', msg: string]
}>()
</script>

<template>
  <RpSheet
    :open="open"
    title="快速命令面板"
    subtitle="即将于 P5-03 接入全盘跳转与键盘快捷指令（Ctrl+K）"
    @close="emit('close')"
  >
    <p class="rp-cmd-placeholder">
      已连接 {{ drives.length }} 个网盘、{{ favorites.length }} 个收藏目录。完整命令索引正在 P5-03 卡片建设中。
    </p>
  </RpSheet>
</template>

<style scoped>
.rp-cmd-placeholder {
  margin: 0;
  color: var(--color-text-secondary);
  font-size: var(--text-subhead);
  line-height: 1.5;
}
</style>
