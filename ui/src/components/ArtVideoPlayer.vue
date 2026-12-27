<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import type Artplayer from 'artplayer'
import type Hls from 'hls.js'
import type mpegts from 'mpegts.js'
import type { MediaBufferProfile, VideoQualityOption } from '../api/client'

const props = defineProps<{
  fileName: string
  mimeType: string
  streamUrl: string
  qualities?: VideoQualityOption[]
  bufferProfile?: MediaBufferProfile
  playbackRate: number
  volume: number
  subtitleUrl?: string
  subtitleLabel?: string
  subtitleLang?: string
}>()

const emit = defineEmits<{
  (e: 'loadedmetadata'): void
  (e: 'timeupdate'): void
  (e: 'volumechange'): void
  (e: 'pause'): void
  (e: 'ended'): void
  (e: 'error', msg: string): void
  (e: 'pip-change', active: boolean): void
  (e: 'fallback', info: { fromId: string; toId: string; label: string }): void
}>()

const containerRef = ref<HTMLDivElement | null>(null)
const activeQualityId = ref('')
const switchingTip = ref('')

let art: Artplayer | null = null
let fallbackVideoEl: HTMLVideoElement | null = null
let hlsInst: Hls | null = null
let mpegtsInst: mpegts.Player | null = null
let watchdogTimer: number | null = null
let videoTrackCheckTimer: number | null = null
let mounted = true
let playerSeq = 0
let sourceSeq = 0
let switchingSource = false
let attemptedIds = new Set<string>()
let pendingSeekSec = 0
let pendingAutoPlay = true

const effectiveQualities = computed<VideoQualityOption[]>(() => {
  if (props.qualities && props.qualities.length > 0) {
    return props.qualities
  }
  return [
    {
      id: 'original',
      label: '原画',
      url: props.streamUrl,
      type: props.streamUrl.toLowerCase().includes('.m3u8') ? 'hls' : 'native',
      is_default: true
    }
  ]
})

const currentQuality = computed<VideoQualityOption | null>(() => {
  return (
    effectiveQualities.value.find((q) => q.id === activeQualityId.value) ??
    effectiveQualities.value.find((q) => q.is_default) ??
    effectiveQualities.value[0] ??
    null
  )
})

function detectStreamKind(opt: VideoQualityOption): 'm3u8' | 'flv' | 'ts' | '' {
  if (opt.type === 'hls') return 'm3u8'
  const lowerUrl = opt.url.toLowerCase()
  const lowerName = props.fileName.toLowerCase()
  if (lowerUrl.includes('.m3u8')) return 'm3u8'
  if (lowerName.endsWith('.flv')) return 'flv'
  if (lowerName.endsWith('.ts') || lowerName.endsWith('.m2ts')) return 'ts'
  return ''
}

function clearWatchdog() {
  if (watchdogTimer !== null) {
    window.clearTimeout(watchdogTimer)
    watchdogTimer = null
  }
}

function clearVideoTrackCheck() {
  if (videoTrackCheckTimer !== null) {
    window.clearTimeout(videoTrackCheckTimer)
    videoTrackCheckTimer = null
  }
}

function destroySubPlayers() {
  clearWatchdog()
  clearVideoTrackCheck()
  if (hlsInst) {
    try {
      hlsInst.destroy()
    } catch {
      // ignore
    }
    hlsInst = null
  }
  if (mpegtsInst) {
    try {
      mpegtsInst.pause()
      mpegtsInst.unload()
      mpegtsInst.detachMediaElement()
      mpegtsInst.destroy()
    } catch {
      // ignore
    }
    mpegtsInst = null
  }
}

function destroyPlayer() {
  destroySubPlayers()
  if (fallbackVideoEl) {
    try {
      fallbackVideoEl.pause()
      fallbackVideoEl.removeAttribute('src')
      fallbackVideoEl.load()
      fallbackVideoEl.remove()
    } catch {
      // ignore
    }
    fallbackVideoEl = null
  }
  if (art) {
    try {
      art.destroy(false)
    } catch {
      // ignore
    }
    art = null
  }
}

function getActiveVideo(): HTMLVideoElement | null {
  return art?.video ?? fallbackVideoEl ?? null
}

function pickNextFallback(currentId: string): VideoQualityOption | null {
  const priority = ['original', 'auto', 'remux', 'remux_h264', '1080p', '720p', '480p']
  const list = effectiveQualities.value
  const candidates = [
    ...priority
      .map((id) => list.find((q) => q.id === id))
      .filter((q): q is VideoQualityOption => Boolean(q)),
    ...list
  ]
  for (const cand of candidates) {
    if (cand.id === currentId) continue
    if (attemptedIds.has(cand.id)) continue
    return cand
  }
  return null
}

function triggerFallback(reason?: string) {
  const curId = activeQualityId.value
  if (!curId || !mounted) return
  attemptedIds.add(curId)
  const next = pickNextFallback(curId)
  if (!next) {
    clearWatchdog()
    switchingTip.value = ''
    emit(
      'error',
      reason ||
        '当前内置播放器无法解码此视频，可点击「系统播放器」或配置本机 FFmpeg 后重试。'
    )
    return
  }
  const curVideo = getActiveVideo()
  if (curVideo && Number.isFinite(curVideo.currentTime) && curVideo.currentTime > 1) {
    pendingSeekSec = curVideo.currentTime
  }
  pendingAutoPlay = true
  switchingTip.value = `正在自动切换至「${next.label}」模式…`
  emit('fallback', { fromId: curId, toId: next.id, label: next.label })
  activeQualityId.value = next.id
  void switchArtSource(next)
}

function armStartupWatchdog(sSeq: number) {
  clearWatchdog()
  watchdogTimer = window.setTimeout(() => {
    if (!mounted || sSeq !== sourceSeq) return
    const v = getActiveVideo()
    if (!v || v.readyState >= 2) return
    triggerFallback('视频加载超时，已尝试所有内置播放通道')
  }, 12000)
}

function armVideoTrackCheck(v: HTMLVideoElement, sSeq: number) {
  clearVideoTrackCheck()
  if (activeQualityId.value !== 'original') return
  if (v.videoWidth > 0 && v.videoHeight > 0) return
  if (!pickNextFallback('original')) return
  videoTrackCheckTimer = window.setTimeout(() => {
    if (!mounted || sSeq !== sourceSeq) return
    const cur = getActiveVideo()
    if (!cur || activeQualityId.value !== 'original') return
    if (cur.videoWidth === 0 && cur.videoHeight === 0 && pickNextFallback('original')) {
      triggerFallback('当前视频编码不受内置内核原生解码，正在切换云端/转码通道…')
    }
  }, 1500)
}

async function attachCustomStream(
  video: HTMLVideoElement,
  url: string,
  kind: 'm3u8' | 'flv' | 'ts',
  sSeq: number
) {
  destroySubPlayers()
  armStartupWatchdog(sSeq)

  if (kind === 'm3u8') {
    const HlsMod = (await import('hls.js')).default
    if (!mounted || sSeq !== sourceSeq) return
    if (HlsMod.isSupported()) {
      const bp = props.bufferProfile || 'balanced'
      const hlsCfg =
        bp === 'low_mem'
          ? { maxBufferLength: 20, maxMaxBufferLength: 40, backBufferLength: 15, fragLoadingMaxRetry: 4 }
          : bp === 'cinema'
            ? { maxBufferLength: 90, maxMaxBufferLength: 180, backBufferLength: 60, fragLoadingMaxRetry: 6 }
            : { maxBufferLength: 45, maxMaxBufferLength: 90, backBufferLength: 30, fragLoadingMaxRetry: 5 }
      const hls = new HlsMod({
        enableWorker: true,
        lowLatencyMode: false,
        ...hlsCfg
      })
      let netRecoveries = 0
      let mediaRecoveries = 0
      hlsInst = hls
      hls.loadSource(url)
      hls.attachMedia(video)
      hls.on(HlsMod.Events.MANIFEST_PARSED, () => {
        if (!mounted || sSeq !== sourceSeq) return
        if (pendingSeekSec > 1) {
          try {
            video.currentTime = pendingSeekSec
          } catch {
            // ignore
          }
          pendingSeekSec = 0
        }
        if (pendingAutoPlay) {
          pendingAutoPlay = false
          void video.play().catch(() => {})
        }
      })
      hls.on(HlsMod.Events.ERROR, (_ev, data) => {
        if (!mounted || sSeq !== sourceSeq) return
        if (data?.fatal) {
          if (data.type === HlsMod.ErrorTypes.NETWORK_ERROR && netRecoveries < 1) {
            netRecoveries++
            hls.startLoad()
            return
          }
          if (data.type === HlsMod.ErrorTypes.MEDIA_ERROR && mediaRecoveries < 1) {
            mediaRecoveries++
            hls.recoverMediaError()
            return
          }
          triggerFallback('HLS 流解码或拉取失败，已尝试全部内置方案')
        }
      })
      return
    }
    if (video.canPlayType('application/vnd.apple.mpegurl')) {
      video.src = url
      if (pendingAutoPlay) {
        pendingAutoPlay = false
        void video.play().catch(() => {})
      }
      return
    }
    triggerFallback('当前浏览器内核不支持 HLS 播放')
    return
  }

  const mpegtsMod = (await import('mpegts.js')).default
  if (!mounted || sSeq !== sourceSeq) return
  if (mpegtsMod.isSupported()) {
    const bp = props.bufferProfile || 'balanced'
    const lazyLoadMaxDuration = bp === 'low_mem' ? 60 : bp === 'cinema' ? 240 : 120
    const player = mpegtsMod.createPlayer(
      {
        type: kind === 'flv' ? 'flv' : 'mpegts',
        url,
        isLive: false
      },
      {
        enableWorker: true,
        lazyLoad: true,
        lazyLoadMaxDuration
      }
    )
    mpegtsInst = player
    player.attachMediaElement(video)
    player.load()
    player.on(mpegtsMod.Events.ERROR, () => {
      if (!mounted || sSeq !== sourceSeq) return
      triggerFallback('流封装解复用失败，已尝试全部内置方案')
    })
    if (pendingAutoPlay) {
      pendingAutoPlay = false
      void video.play().catch(() => {})
    }
    return
  }
  video.src = url
  if (pendingAutoPlay) {
    pendingAutoPlay = false
    void video.play().catch(() => {})
  }
}

function bindVideoListeners(v: HTMLVideoElement, pSeq: number) {
  v.setAttribute('aria-label', `内置视频播放器: ${props.fileName}`)
  v.playbackRate = props.playbackRate

  v.addEventListener('loadedmetadata', () => {
    if (!mounted || pSeq !== playerSeq) return
    clearWatchdog()
    switchingTip.value = ''
    v.playbackRate = props.playbackRate
    if (pendingSeekSec > 1) {
      try {
        v.currentTime = pendingSeekSec
      } catch {
        // ignore
      }
      pendingSeekSec = 0
    }
    if (pendingAutoPlay) {
      pendingAutoPlay = false
      void v.play().catch(() => {})
    }
    if (v.videoWidth > 0 && v.videoHeight > 0) {
      clearVideoTrackCheck()
    } else {
      armVideoTrackCheck(v, sourceSeq)
    }
    emit('loadedmetadata')
  })
  v.addEventListener('loadeddata', () => {
    if (!mounted || pSeq !== playerSeq) return
    clearWatchdog()
    switchingTip.value = ''
    if (v.videoWidth > 0 && v.videoHeight > 0) {
      clearVideoTrackCheck()
    }
  })
  v.addEventListener('canplay', () => {
    if (!mounted || pSeq !== playerSeq) return
    clearWatchdog()
    switchingTip.value = ''
    if (v.videoWidth > 0 && v.videoHeight > 0) {
      clearVideoTrackCheck()
    }
    if (pendingAutoPlay) {
      pendingAutoPlay = false
      void v.play().catch(() => {})
    }
  })
  v.addEventListener('timeupdate', () => {
    if (!mounted || pSeq !== playerSeq) return
    emit('timeupdate')
  })
  v.addEventListener('volumechange', () => {
    if (!mounted || pSeq !== playerSeq) return
    emit('volumechange')
  })
  v.addEventListener('pause', () => {
    if (!mounted || pSeq !== playerSeq) return
    emit('pause')
  })
  v.addEventListener('ended', () => {
    if (!mounted || pSeq !== playerSeq) return
    emit('ended')
  })
  v.addEventListener('enterpictureinpicture', () => {
    if (!mounted || pSeq !== playerSeq) return
    emit('pip-change', true)
  })
  v.addEventListener('leavepictureinpicture', () => {
    if (!mounted || pSeq !== playerSeq) return
    emit('pip-change', false)
  })
  v.addEventListener('error', () => {
    if (!mounted || pSeq !== playerSeq || switchingSource) return
    triggerFallback()
  })
}

async function mountNativeFallback(opt: VideoQualityOption, pSeq: number, sSeq: number) {
  if (!containerRef.value || !mounted || pSeq !== playerSeq) return
  containerRef.value.innerHTML = ''
  const v = document.createElement('video')
  v.className = 'rp-art-fallback-video'
  v.controls = true
  v.autoplay = true
  v.playsInline = true
  v.volume = Math.min(1, Math.max(0, props.volume))
  containerRef.value.appendChild(v)
  fallbackVideoEl = v
  bindVideoListeners(v, pSeq)
  armStartupWatchdog(sSeq)

  const kind = detectStreamKind(opt)
  if (kind) {
    await attachCustomStream(v, opt.url, kind, sSeq)
  } else {
    v.src = opt.url
    v.load()
    void v.play().catch(() => {})
  }
}

async function switchArtSource(opt: VideoQualityOption) {
  const v = getActiveVideo()
  if (!v) {
    await initPlayer(opt)
    return
  }
  const sSeq = ++sourceSeq
  destroySubPlayers()
  const kind = detectStreamKind(opt)
  armStartupWatchdog(sSeq)

  switchingSource = true
  try {
    v.pause()
    v.removeAttribute('src')
    v.load()
  } catch {
    // ignore reset errors
  } finally {
    switchingSource = false
  }

  if (kind) {
    await attachCustomStream(v, opt.url, kind, sSeq)
  } else {
    v.src = opt.url
    v.load()
    if (pendingAutoPlay) {
      pendingAutoPlay = false
      void v.play().catch(() => {})
    }
  }
}

async function initPlayer(targetOpt?: VideoQualityOption) {
  if (!containerRef.value || !mounted) return
  const opt = targetOpt ?? currentQuality.value
  if (!opt) return
  const pSeq = ++playerSeq
  const sSeq = ++sourceSeq
  destroyPlayer()
  activeQualityId.value = opt.id
  attemptedIds = new Set()
  switchingTip.value = ''
  pendingAutoPlay = true

  let ArtplayerCtor: typeof Artplayer
  try {
    ArtplayerCtor = (await import('artplayer')).default
  } catch {
    await mountNativeFallback(opt, pSeq, sSeq)
    return
  }
  if (!mounted || pSeq !== playerSeq || !containerRef.value) return

  const kind = detectStreamKind(opt)
  const themeVal =
    typeof document !== 'undefined'
      ? getComputedStyle(document.documentElement).getPropertyValue('--color-accent').trim()
      : ''

  // Artplayer 5.4.0 的 mergeDeep 会保留值为 undefined 的自有键并覆盖默认值，严禁传入 undefined。
  const artOpts: Record<string, unknown> = {
    container: containerRef.value,
    url: opt.url,
    type: kind,
    volume: Math.min(1, Math.max(0, props.volume)),
    autoplay: true,
    playbackRate: true,
    pip: true,
    fullscreen: true,
    fullscreenWeb: false,
    setting: true,
    hotkey: false,
    autoSize: false,
    playsInline: true,
    lang: 'zh-cn',
    customType: {
      m3u8: (video: HTMLMediaElement, url: string) => {
        void attachCustomStream(video as HTMLVideoElement, url, 'm3u8', sourceSeq)
      },
      flv: (video: HTMLMediaElement, url: string) => {
        void attachCustomStream(video as HTMLVideoElement, url, 'flv', sourceSeq)
      },
      ts: (video: HTMLMediaElement, url: string) => {
        void attachCustomStream(video as HTMLVideoElement, url, 'ts', sourceSeq)
      }
    }
  }
  if (themeVal) {
    artOpts.theme = themeVal
  }
  if (props.subtitleUrl) {
    artOpts.subtitle = {
      url: props.subtitleUrl,
      type: 'vtt',
      encoding: 'utf-8',
      escape: true
    }
  }

  let inst: Artplayer
  try {
    inst = new ArtplayerCtor(artOpts as unknown as ConstructorParameters<typeof Artplayer>[0])
  } catch {
    await mountNativeFallback(opt, pSeq, sSeq)
    return
  }
  art = inst

  bindVideoListeners(inst.video, pSeq)
  armStartupWatchdog(sSeq)
}

function selectQuality(opt: VideoQualityOption) {
  if (opt.id === activeQualityId.value) return
  attemptedIds.delete(opt.id)
  const v = getActiveVideo()
  if (v && Number.isFinite(v.currentTime) && v.currentTime > 1) {
    pendingSeekSec = v.currentTime
  }
  pendingAutoPlay = true
  switchingTip.value = `正在切换至「${opt.label}」…`
  activeQualityId.value = opt.id
  void switchArtSource(opt)
}

watch(
  () => [props.streamUrl, props.fileName],
  () => {
    pendingSeekSec = 0
    pendingAutoPlay = true
    void initPlayer()
  }
)

watch(
  () => props.playbackRate,
  (rate) => {
    const v = getActiveVideo()
    if (v) {
      v.playbackRate = rate
    }
  }
)

watch(
  () => [props.subtitleUrl, props.subtitleLabel],
  ([url, label]) => {
    if (!art) return
    if (url) {
      void art.subtitle
        .switch(url, {
          type: 'vtt',
          name: label || '外挂字幕',
          escape: true
        })
        .catch(() => {})
      art.subtitle.show = true
    } else {
      art.subtitle.show = false
    }
  }
)

onMounted(() => {
  mounted = true
  void initPlayer()
})

onBeforeUnmount(() => {
  mounted = false
  playerSeq++
  sourceSeq++
  destroyPlayer()
})

function getVideoEl(): HTMLVideoElement | null {
  return getActiveVideo()
}

function setPlaybackRate(rate: number) {
  const v = getActiveVideo()
  if (v) {
    v.playbackRate = rate
  }
}

function seekTo(sec: number) {
  const v = getActiveVideo()
  if (v && Number.isFinite(sec)) {
    v.currentTime = Math.max(0, sec)
  }
}

async function togglePiP() {
  const vid = getActiveVideo()
  if (!vid) return
  if (typeof document !== 'undefined' && document.pictureInPictureElement === vid) {
    await document.exitPictureInPicture()
  } else if (typeof vid.requestPictureInPicture === 'function') {
    await vid.requestPictureInPicture()
  }
}

defineExpose({
  getVideoEl,
  setPlaybackRate,
  seekTo,
  togglePiP
})
</script>

<template>
  <div class="rp-art-wrap">
    <div ref="containerRef" class="rp-art-stage" />
    <div v-if="effectiveQualities.length > 1 || switchingTip" class="rp-art-bar">
      <div v-if="effectiveQualities.length > 1" class="rp-art-qualities" role="group" aria-label="清晰度与解码模式切换">
        <span class="rp-art-label">画质 / 模式</span>
        <button
          v-for="q in effectiveQualities"
          :key="q.id"
          type="button"
          class="rp-art-qbtn"
          :class="{ 'rp-art-qbtn--active': activeQualityId === q.id }"
          :aria-pressed="activeQualityId === q.id"
          @click="selectQuality(q)"
        >
          {{ q.label }}
        </button>
      </div>
      <span v-if="switchingTip" class="rp-art-tip" role="status">{{ switchingTip }}</span>
    </div>
  </div>
</template>

<style scoped>
.rp-art-wrap {
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
  width: 100%;
}

.rp-art-stage {
  width: 100%;
  height: clamp(20rem, 56vh, 38rem);
  min-height: 20rem;
  border-radius: var(--radius-md);
  overflow: hidden;
  background-color: var(--color-bg-base);
}

.rp-art-bar {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-2);
}

.rp-art-qualities {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--space-1);
}

.rp-art-label {
  font-size: var(--text-caption);
  font-weight: 600;
  color: var(--color-label-secondary);
  margin-right: var(--space-1);
}

.rp-art-qbtn {
  min-height: 1.875rem;
  padding: 0 var(--space-2);
  border-radius: var(--radius-pill);
  border: 1px solid var(--color-separator);
  background-color: var(--color-bg-tertiary);
  color: var(--color-label-secondary);
  font-size: var(--text-caption);
  font-weight: 500;
  cursor: pointer;
}

.rp-art-qbtn--active {
  border-color: var(--color-accent);
  background-color: var(--color-accent-tint);
  color: var(--color-accent-text);
  font-weight: 600;
}

.rp-art-tip {
  font-size: var(--text-caption);
  color: var(--color-accent-text);
}

.rp-art-stage :deep(.rp-art-fallback-video) {
  width: 100%;
  height: 100%;
  object-fit: contain;
  background-color: var(--color-bg-base);
}
</style>
