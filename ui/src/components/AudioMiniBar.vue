<script setup lang="ts">
import type { AudioQueueItem } from '../api/p5'

// P5-00 预埋全局迷你音频播放条槽位（完整队列播放、进度条与循环控制由 P5-04 实现）。
withDefaults(
  defineProps<{
    queue?: AudioQueueItem[]
    currentIndex?: number
    playing?: boolean
  }>(),
  {
    queue: () => [],
    currentIndex: 0,
    playing: false
  }
)

const emit = defineEmits<{
  close: []
  togglePlay: []
  next: []
  prev: []
  select: [index: number]
}>()
</script>

<template>
  <aside
    v-if="queue.length > 0"
    class="rp-audio-mini"
    aria-label="迷你音频播放器"
  >
    <span class="rp-audio-mini__title">
      {{ queue[currentIndex]?.name || '音频队列' }}
    </span>
    <div class="rp-audio-mini__actions">
      <button type="button" class="rp-audio-mini__btn" @click="emit('togglePlay')">
        {{ playing ? '暂停' : '播放' }}
      </button>
      <button type="button" class="rp-audio-mini__btn" @click="emit('close')">
        关闭
      </button>
    </div>
  </aside>
</template>

<style scoped>
.rp-audio-mini {
  position: fixed;
  right: var(--space-4);
  bottom: calc(var(--space-4) + env(safe-area-inset-bottom, 0px));
  z-index: 40;
  display: flex;
  align-items: center;
  gap: var(--space-3);
  padding: var(--space-2) var(--space-3);
  background: var(--color-bg-tertiary);
  border: 1px solid var(--color-separator);
  border-radius: var(--radius-lg);
}

.rp-audio-mini__title {
  color: var(--color-text-primary);
  font-size: var(--text-footnote);
}

.rp-audio-mini__actions {
  display: flex;
  gap: var(--space-2);
}

.rp-audio-mini__btn {
  min-height: 36px;
  padding: 0 var(--space-3);
  border: 1px solid var(--color-separator);
  border-radius: var(--radius-md);
  background: var(--color-bg-secondary);
  color: var(--color-text-primary);
  font-size: var(--text-footnote);
  cursor: pointer;
}
</style>
