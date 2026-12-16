<script setup lang="ts">
import { computed, nextTick, onMounted, ref, watch } from 'vue'
import {
  ChevronDown,
  ChevronUp,
  ListMusic,
  Music,
  Pause,
  Play,
  Repeat,
  Repeat1,
  Shuffle,
  SkipBack,
  SkipForward,
  X
} from 'lucide-vue-next'
import { formatByteSize } from '../api/client'
import type { AudioQueueItem } from '../api/p5'
import { loadMediaPrefs, readCachedMediaPrefs } from '../utils/mediaPrefs'

type LoopMode = 'list' | 'one' | 'shuffle'

const props = withDefaults(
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

const audioRef = ref<HTMLAudioElement | null>(null)
const currentTimeSec = ref(0)
const durationSec = ref(0)
const isSeeking = ref(false)
const seekDraftSec = ref(0)
const loopMode = ref<LoopMode>('list')
const queueOpen = ref(false)
const audioError = ref('')
const prefsRate = ref(readCachedMediaPrefs().playback_rate)
const prefsVolume = ref(readCachedMediaPrefs().volume)

const safeIndex = computed(() => {
  if (props.queue.length === 0) return 0
  return Math.max(0, Math.min(props.queue.length - 1, props.currentIndex))
})

const currentTrack = computed<AudioQueueItem | null>(() => {
  if (props.queue.length === 0) return null
  return props.queue[safeIndex.value] ?? null
})

const displayedTimeSec = computed(() => (isSeeking.value ? seekDraftSec.value : currentTimeSec.value))

const loopLabel = computed(() => {
  if (loopMode.value === 'one') return '单曲循环'
  if (loopMode.value === 'shuffle') return '随机播放'
  return '列表循环'
})

function formatClock(sec: number): string {
  if (!Number.isFinite(sec) || sec < 0) return '00:00'
  const total = Math.floor(sec)
  const hh = Math.floor(total / 3600)
  const mm = Math.floor((total % 3600) / 60)
  const ss = total % 60
  const pad = (n: number) => String(n).padStart(2, '0')
  return hh > 0 ? `${hh}:${pad(mm)}:${pad(ss)}` : `${pad(mm)}:${pad(ss)}`
}

function cycleLoopMode() {
  if (loopMode.value === 'list') {
    loopMode.value = 'one'
  } else if (loopMode.value === 'one') {
    loopMode.value = 'shuffle'
  } else {
    loopMode.value = 'list'
  }
}

function pickRandomIndex(): number {
  const len = props.queue.length
  if (len <= 1) return 0
  let candidate = safeIndex.value
  let guard = 0
  while (candidate === safeIndex.value && guard < 8) {
    candidate = Math.floor(Math.random() * len)
    guard += 1
  }
  if (candidate === safeIndex.value) {
    candidate = (safeIndex.value + 1) % len
  }
  return candidate
}

function handlePrevClick() {
  if (props.queue.length <= 1) return
  if (safeIndex.value > 0) {
    emit('prev')
  } else {
    emit('select', props.queue.length - 1)
  }
}

function handleNextClick() {
  if (props.queue.length <= 1) return
  if (loopMode.value === 'shuffle') {
    emit('select', pickRandomIndex())
    return
  }
  if (safeIndex.value < props.queue.length - 1) {
    emit('next')
  } else {
    emit('select', 0)
  }
}

async function syncAudioPlayback() {
  await nextTick()
  const el = audioRef.value
  if (!el) return
  el.playbackRate = prefsRate.value
  el.volume = prefsVolume.value
  if (!currentTrack.value?.stream_url) {
    el.pause()
    return
  }
  if (props.playing) {
    try {
      await el.play()
      audioError.value = ''
    } catch {
      // 浏览器自动播放限制或流暂不可用时保持控制条可交互
    }
  } else {
    el.pause()
  }
}

function handleLoadedMetadata() {
  const el = audioRef.value
  if (!el) return
  el.playbackRate = prefsRate.value
  el.volume = prefsVolume.value
  durationSec.value = Number.isFinite(el.duration) ? el.duration : 0
  if (props.playing) {
    void el.play().catch(() => {})
  }
}

function handleTimeUpdate() {
  const el = audioRef.value
  if (!el || isSeeking.value) return
  currentTimeSec.value = Number.isFinite(el.currentTime) ? el.currentTime : 0
  if (Number.isFinite(el.duration) && el.duration > 0) {
    durationSec.value = el.duration
  }
}

function handleSeekInput(ev: Event) {
  const val = Number((ev.target as HTMLInputElement).value)
  if (!Number.isFinite(val)) return
  isSeeking.value = true
  seekDraftSec.value = val
}

function handleSeekCommit(ev: Event) {
  const val = Number((ev.target as HTMLInputElement).value)
  isSeeking.value = false
  if (!Number.isFinite(val)) return
  currentTimeSec.value = val
  if (audioRef.value) {
    audioRef.value.currentTime = val
  }
}

function handleAudioEnded() {
  const el = audioRef.value
  if (loopMode.value === 'one' && el) {
    el.currentTime = 0
    void el.play().catch(() => {})
    return
  }
  if (loopMode.value === 'shuffle' && props.queue.length > 1) {
    emit('select', pickRandomIndex())
    return
  }
  if (safeIndex.value < props.queue.length - 1) {
    emit('next')
    return
  }
  if (props.queue.length > 1) {
    emit('select', 0)
    return
  }
  if (props.playing) {
    emit('togglePlay')
  }
}

function handleAudioError() {
  if (currentTrack.value?.stream_url) {
    audioError.value = '音频流加载失败，可切换下一首重试'
  }
}

watch(
  () => currentTrack.value?.stream_url,
  () => {
    currentTimeSec.value = 0
    durationSec.value = 0
    isSeeking.value = false
    audioError.value = ''
    void syncAudioPlayback()
  },
  { immediate: true }
)

watch(
  () => props.playing,
  () => {
    void syncAudioPlayback()
  }
)

watch(
  () => props.queue.length,
  (len) => {
    if (len === 0) {
      queueOpen.value = false
      currentTimeSec.value = 0
      durationSec.value = 0
    }
  }
)

onMounted(() => {
  void loadMediaPrefs().then((prefs) => {
    prefsRate.value = prefs.playback_rate
    prefsVolume.value = prefs.volume
    if (audioRef.value) {
      audioRef.value.playbackRate = prefs.playback_rate
      audioRef.value.volume = prefs.volume
    }
  })
})
</script>

<template>
  <aside
    v-if="queue.length > 0 && currentTrack"
    class="rp-audio-mini"
    aria-label="迷你音频播放器"
  >
    <audio
      ref="audioRef"
      :src="currentTrack.stream_url"
      preload="metadata"
      class="rp-audio-mini__native"
      @loadedmetadata="handleLoadedMetadata"
      @timeupdate="handleTimeUpdate"
      @ended="handleAudioEnded"
      @error="handleAudioError"
    />

    <div v-if="queueOpen" class="rp-audio-mini__drawer" role="region" aria-label="音频播放队列">
      <div class="rp-audio-mini__drawer-head">
        <span class="rp-audio-mini__drawer-title">播放队列（{{ queue.length }}）</span>
        <button
          type="button"
          class="rp-audio-mini__icon-btn"
          aria-label="收起播放队列"
          @click="queueOpen = false"
        >
          <ChevronDown :size="15" :stroke-width="1.7" />
        </button>
      </div>
      <ul class="rp-audio-mini__queue-list">
        <li
          v-for="(item, idx) in queue"
          :key="item.id || `${item.drive_id}:${item.path}:${idx}`"
          class="rp-audio-mini__queue-item"
        >
          <button
            type="button"
            class="rp-audio-mini__queue-btn"
            :class="{ 'rp-audio-mini__queue-btn--active': idx === safeIndex }"
            :aria-current="idx === safeIndex ? 'true' : undefined"
            @click="emit('select', idx)"
          >
            <span class="rp-audio-mini__queue-idx rp-tabular">{{ idx + 1 }}</span>
            <span class="rp-audio-mini__queue-name" :title="item.name">{{ item.name }}</span>
            <span v-if="item.size" class="rp-audio-mini__queue-size rp-tabular">
              {{ formatByteSize(item.size) }}
            </span>
          </button>
        </li>
      </ul>
    </div>

    <div class="rp-audio-mini__bar">
      <div class="rp-audio-mini__top">
        <div class="rp-audio-mini__track">
          <span class="rp-audio-mini__cover" aria-hidden="true">
            <Music :size="16" :stroke-width="1.6" />
          </span>
          <div class="rp-audio-mini__info">
            <p class="rp-audio-mini__title" :title="currentTrack.name">
              {{ currentTrack.name || '音频队列' }}
            </p>
            <p v-if="audioError" class="rp-audio-mini__error">{{ audioError }}</p>
            <p v-else class="rp-audio-mini__sub rp-tabular">
              第 {{ safeIndex + 1 }} / {{ queue.length }} 首 · {{ formatClock(displayedTimeSec) }} / {{ formatClock(durationSec) }}
            </p>
          </div>
        </div>

        <div class="rp-audio-mini__actions">
          <button
            type="button"
            class="rp-audio-mini__icon-btn"
            :aria-label="`切换循环模式，当前为${loopLabel}`"
            :title="loopLabel"
            @click="cycleLoopMode"
          >
            <Repeat1 v-if="loopMode === 'one'" :size="15" :stroke-width="1.7" />
            <Shuffle v-else-if="loopMode === 'shuffle'" :size="15" :stroke-width="1.7" />
            <Repeat v-else :size="15" :stroke-width="1.7" />
          </button>

          <button
            type="button"
            class="rp-audio-mini__icon-btn"
            :disabled="queue.length <= 1"
            aria-label="上一首"
            title="上一首"
            @click="handlePrevClick"
          >
            <SkipBack :size="15" :stroke-width="1.7" />
          </button>

          <button
            type="button"
            class="rp-audio-mini__play-btn"
            :aria-label="playing ? '暂停音频' : '播放音频'"
            :title="playing ? '暂停' : '播放'"
            @click="emit('togglePlay')"
          >
            <Pause v-if="playing" :size="16" :stroke-width="1.8" />
            <Play v-else :size="16" :stroke-width="1.8" />
          </button>

          <button
            type="button"
            class="rp-audio-mini__icon-btn"
            :disabled="queue.length <= 1"
            aria-label="下一首"
            title="下一首"
            @click="handleNextClick"
          >
            <SkipForward :size="15" :stroke-width="1.7" />
          </button>

          <button
            type="button"
            class="rp-audio-mini__icon-btn"
            :aria-expanded="queueOpen"
            aria-label="展开或收起音频播放队列"
            title="播放队列"
            @click="queueOpen = !queueOpen"
          >
            <ListMusic v-if="!queueOpen" :size="15" :stroke-width="1.7" />
            <ChevronUp v-else :size="15" :stroke-width="1.7" />
          </button>

          <button
            type="button"
            class="rp-audio-mini__icon-btn"
            aria-label="关闭迷你音频播放器"
            title="关闭"
            @click="emit('close')"
          >
            <X :size="15" :stroke-width="1.7" />
          </button>
        </div>
      </div>

      <div class="rp-audio-mini__progress-row">
        <input
          type="range"
          min="0"
          :max="durationSec > 0 ? durationSec : 1"
          step="0.5"
          :value="displayedTimeSec"
          :disabled="durationSec <= 0"
          class="rp-audio-mini__range"
          aria-label="音频播放进度"
          @input="handleSeekInput"
          @change="handleSeekCommit"
        />
      </div>
    </div>
  </aside>
</template>

<style scoped>
.rp-audio-mini {
  position: fixed;
  right: var(--space-4);
  bottom: calc(var(--space-4) + env(safe-area-inset-bottom, 0px));
  z-index: 40;
  width: min(26rem, calc(100vw - var(--space-8)));
  max-width: calc(100vw - var(--space-4));
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
}

.rp-audio-mini__native {
  display: none;
}

.rp-audio-mini__bar,
.rp-audio-mini__drawer {
  background-color: var(--color-material-glass);
  backdrop-filter: blur(20px) saturate(180%);
  -webkit-backdrop-filter: blur(20px) saturate(180%);
  border: 1px solid var(--color-separator-strong);
  border-radius: var(--radius-lg);
  box-shadow: var(--shadow-floating);
  color: var(--color-label-primary);
}

.rp-audio-mini__bar {
  padding: var(--space-2) var(--space-3);
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
}

.rp-audio-mini__top {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-2);
  min-width: 0;
}

.rp-audio-mini__track {
  flex: 1 1 auto;
  min-width: 0;
  display: flex;
  align-items: center;
  gap: var(--space-2);
}

.rp-audio-mini__cover {
  width: 2rem;
  height: 2rem;
  border-radius: var(--radius-sm);
  background-color: var(--color-accent-tint);
  color: var(--color-accent-text);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  flex-shrink: 0;
}

.rp-audio-mini__info {
  min-width: 0;
  flex: 1 1 auto;
}

.rp-audio-mini__title {
  margin: 0;
  color: var(--color-label-primary);
  font-size: var(--text-footnote);
  font-weight: 600;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.rp-audio-mini__sub {
  margin: 0;
  color: var(--color-label-secondary);
  font-size: var(--text-caption);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.rp-audio-mini__error {
  margin: 0;
  color: var(--color-red-text);
  font-size: var(--text-caption);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.rp-audio-mini__actions {
  display: inline-flex;
  align-items: center;
  gap: var(--space-1);
  flex-shrink: 0;
}

.rp-audio-mini__icon-btn,
.rp-audio-mini__play-btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  min-width: 2rem;
  min-height: 2rem;
  padding: 0;
  border-radius: var(--radius-sm);
  border: 1px solid var(--color-separator);
  background-color: var(--color-bg-tertiary);
  color: var(--color-label-primary);
  cursor: pointer;
  transition: background-color var(--dur-fast) var(--ease-press),
    border-color var(--dur-fast) var(--ease-press);
}

.rp-audio-mini__icon-btn:hover:not(:disabled) {
  background-color: var(--color-bg-hover);
  border-color: var(--color-separator-strong);
}

.rp-audio-mini__icon-btn:disabled {
  opacity: 0.45;
  cursor: not-allowed;
}

.rp-audio-mini__play-btn {
  border-color: var(--color-accent);
  background-color: var(--color-accent);
  color: var(--color-accent-contrast);
}

.rp-audio-mini__play-btn:hover:not(:disabled) {
  background-color: var(--color-accent-hover);
}

.rp-audio-mini__progress-row {
  display: flex;
  align-items: center;
}

.rp-audio-mini__range {
  width: 100%;
  margin: 0;
  accent-color: var(--color-accent);
  cursor: pointer;
}

.rp-audio-mini__drawer {
  padding: var(--space-2) var(--space-3);
  max-height: 15rem;
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
}

.rp-audio-mini__drawer-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-2);
}

.rp-audio-mini__drawer-title {
  font-size: var(--text-caption);
  font-weight: 700;
  color: var(--color-label-group);
}

.rp-audio-mini__queue-list {
  margin: 0;
  padding: 0;
  list-style: none;
  overflow-y: auto;
  display: flex;
  flex-direction: column;
  gap: var(--space-1);
}

.rp-audio-mini__queue-item {
  min-width: 0;
}

.rp-audio-mini__queue-btn {
  width: 100%;
  display: flex;
  align-items: center;
  gap: var(--space-2);
  padding: var(--space-1) var(--space-2);
  border-radius: var(--radius-xs);
  border: 1px solid transparent;
  background: transparent;
  color: var(--color-label-primary);
  font-size: var(--text-footnote);
  text-align: left;
  cursor: pointer;
}

.rp-audio-mini__queue-btn:hover {
  background-color: var(--color-bg-hover);
}

.rp-audio-mini__queue-btn--active {
  background-color: var(--color-bg-active);
  border-color: var(--color-accent);
  color: var(--color-accent-text);
  font-weight: 600;
}

.rp-audio-mini__queue-idx {
  width: 1.5rem;
  color: var(--color-label-secondary);
  font-size: var(--text-caption);
  flex-shrink: 0;
}

.rp-audio-mini__queue-name {
  flex: 1 1 auto;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.rp-audio-mini__queue-size {
  color: var(--color-label-secondary);
  font-size: var(--text-caption);
  flex-shrink: 0;
}

@media (prefers-reduced-transparency: reduce) {
  .rp-audio-mini__bar,
  .rp-audio-mini__drawer {
    backdrop-filter: none;
    -webkit-backdrop-filter: none;
    background-color: var(--color-material-solid);
  }
}

@media (max-width: 767px) {
  .rp-audio-mini {
    left: var(--space-2);
    right: var(--space-2);
    bottom: calc(4.25rem + env(safe-area-inset-bottom, 0px));
    width: auto;
    max-width: none;
  }

  .rp-audio-mini__top {
    flex-wrap: wrap;
  }

  .rp-audio-mini__track {
    flex-basis: 100%;
  }

  .rp-audio-mini__actions {
    width: 100%;
    justify-content: flex-end;
  }

  .rp-audio-mini__icon-btn,
  .rp-audio-mini__play-btn {
    min-width: 2.5rem;
    min-height: 2.5rem;
  }
}
</style>
