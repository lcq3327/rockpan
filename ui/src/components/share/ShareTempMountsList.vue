<script setup lang="ts">
import { ArrowRight, Trash2 } from 'lucide-vue-next'
import type { TempShareMountItem } from '../../api/client'
import RpInsetList from '../RpInsetList.vue'
import RpRow from '../RpRow.vue'

defineProps<{
  tempMounts: TempShareMountItem[]
  busy: boolean
}>()

const emit = defineEmits<{
  openTempDrive: [driveId: string]
  deleteTempMount: [item: TempShareMountItem]
}>()

function friendlyProviderName(code: string): string {
  switch (code) {
    case 'quark':
    case 'Quark':
      return '夸克网盘'
    case 'uc':
    case 'UC':
      return 'UC 网盘'
    case 'baidu':
    case 'BaiduNetdisk':
      return '百度网盘'
    case 'aliyun':
    case 'AliyundriveOpen':
      return '阿里云盘'
    case '189':
    case '189CloudPC':
    case '189Cloud':
      return '天翼云盘'
    case '139':
    case '139Yun':
      return '移动云盘'
    case 'wopan':
    case 'WoPan':
      return '联通云盘'
    case 'google':
    case 'GoogleDrive':
      return 'Google 云盘'
    case 'xunlei':
    case 'Xunlei':
      return '迅雷云盘'
    default:
      return code || '网盘'
  }
}

function formatRemainDays(expiresAt: number): string {
  const diffSec = expiresAt - Math.floor(Date.now() / 1000)
  if (diffSec <= 0) return '即将到期清理'
  const days = Math.ceil(diffSec / 86400)
  return `剩余 ${days} 天自动清理`
}
</script>

<template>
  <RpInsetList
    title="7 天只读临时盘"
    footer="临时盘挂入后会自动出现在左侧「我的网盘」列表中，7 天到期后自动卸载清理，不占用个人云盘空间。"
    :empty="tempMounts.length === 0"
    empty-text="暂无临时分享盘 — 解析夸克或 UC 分享后点击「挂为 7 天临时盘」即可在左侧我的网盘直接浏览"
  >
    <RpRow
      v-for="tm in tempMounts"
      :key="tm.id"
      :title="`${tm.letter ? tm.letter + ' · ' : ''}${tm.title || tm.share_id}`"
      :subtitle="`${friendlyProviderName(tm.provider)} 只读临时盘 · ${formatRemainDays(tm.expires_at)}`"
      :status-dot="tm.active ? 'ok' : 'idle'"
    >
      <template #trailing>
        <span
          class="rp-tm-badge"
          :class="tm.active ? 'rp-tm-badge--ok' : 'rp-tm-badge--idle'"
        >
          {{ tm.active ? '已挂载' : '未激活' }}
        </span>
        <button
          type="button"
          class="rp-btn rp-btn--secondary"
          :disabled="busy"
          @click="emit('openTempDrive', tm.id)"
        >
          <ArrowRight :size="15" :stroke-width="1.5" />
          <span>在我的网盘中查看</span>
        </button>
        <button
          type="button"
          class="rp-btn rp-btn--danger-text"
          :disabled="busy"
          @click="emit('deleteTempMount', tm)"
        >
          <Trash2 :size="15" :stroke-width="1.5" />
          <span>卸载清理</span>
        </button>
      </template>
    </RpRow>
  </RpInsetList>
</template>

<style scoped>
.rp-tm-badge {
  padding: 0.125rem var(--space-2);
  border-radius: var(--radius-pill);
  font-size: var(--text-caption);
  font-weight: 600;
  white-space: nowrap;
}

.rp-tm-badge--ok {
  background-color: var(--color-green-tint);
  color: var(--color-green-text);
}

.rp-tm-badge--idle {
  background-color: var(--color-bg-subtle);
  color: var(--color-label-secondary);
}
</style>
