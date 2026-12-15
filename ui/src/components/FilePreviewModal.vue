<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import {
  AlertTriangle,
  ChevronLeft,
  ChevronRight,
  Code2,
  Download,
  ExternalLink,
  Eye,
  FileText,
  Film,
  Loader2,
  Music,
  Play,
  RotateCcw,
  RotateCw,
  WrapText,
  X,
  ZoomIn,
  ZoomOut
} from 'lucide-vue-next'
import {
  api,
  formatByteSize,
  type DriveFileEntryDTO,
  type DriveStreamURLResponse
} from '../api/client'
import { renderSafeMarkdown } from '../utils/safeMarkdown'

const props = defineProps<{
  open: boolean
  driveId: string
  entry: DriveFileEntryDTO | null
  hasPrev?: boolean
  hasNext?: boolean
}>()

const emit = defineEmits<{
  (e: 'close'): void
  (e: 'prev'): void
  (e: 'next'): void
  (e: 'download', entry: DriveFileEntryDTO): void
  (e: 'playExternal', entry: DriveFileEntryDTO): void
  (e: 'streamPlay', entry: DriveFileEntryDTO): void
  (e: 'notify', type: 'info' | 'success' | 'error', msg: string): void
}>()

const IMAGE_EXTS = new Set(['.png', '.jpg', '.jpeg', '.gif', '.webp', '.bmp', '.ico', '.avif'])
const MARKDOWN_EXTS = new Set(['.md', '.markdown', '.mdx'])
const TEXT_EXTS = new Set([
  '.txt',
  '.md',
  '.markdown',
  '.mdx',
  '.json',
  '.yaml',
  '.yml',
  '.xml',
  '.csv',
  '.log',
  '.ini',
  '.conf',
  '.toml',
  '.env',
  '.sh',
  '.ps1',
  '.py',
  '.go',
  '.ts',
  '.tsx',
  '.js',
  '.jsx',
  '.vue',
  '.css',
  '.scss',
  '.html',
  '.htm',
  '.sql',
  '.rs',
  '.java',
  '.kt',
  '.c',
  '.cpp',
  '.h',
  '.hpp'
])
const VIDEO_EXTS = new Set(['.mp4', '.m4v', '.webm', '.mov', '.mkv', '.avi', '.flv', '.ts', '.m2ts', '.wmv'])
const AUDIO_EXTS = new Set(['.mp3', '.wav', '.flac', '.aac', '.m4a', '.ogg', '.opus', '.wma'])
const PLAYBACK_RATES = [0.75, 1, 1.25, 1.5, 2]

const loading = ref(false)
const errMsg = ref('')
const imageUrl = ref('')
const pdfUrl = ref('')
const textContent = ref('')
const wrapLines = ref(true)
const mdRawMode = ref(false)
const jsonRawMode = ref(false)
const imageZoom = ref(1)
const imageRotation = ref(0)

const streamInfo = ref<DriveStreamURLResponse | null>(null)
const forceInlineMedia = ref(false)
const mediaPlayError = ref('')
const playbackRate = ref(1)
const mediaElRef = ref<HTMLMediaElement | null>(null)

let loadSeq = 0

const fileExt = computed(() => {
  const name = props.entry?.name || ''
  const idx = name.lastIndexOf('.')
  if (idx <= 0 || idx === name.length - 1) return ''
  return name.slice(idx).toLowerCase()
})

type PreviewKind = 'image' | 'pdf' | 'markdown' | 'json' | 'text' | 'media' | 'unsupported'

const previewKind = computed<PreviewKind>(() => {
  const ent = props.entry
  if (!ent) return 'unsupported'
  const ext = fileExt.value
  if (ext === '.pdf') return 'pdf'
  if (MARKDOWN_EXTS.has(ext)) return 'markdown'
  if (ext === '.json') return 'json'
  if (IMAGE_EXTS.has(ext)) return 'image'
  if (TEXT_EXTS.has(ext)) return 'text'
  if (VIDEO_EXTS.has(ext) || AUDIO_EXTS.has(ext) || ent.category === 'video' || ent.category === 'audio') {
    return 'media'
  }
  if (ent.category === 'image' && ext !== '.svg') return 'image'
  return 'unsupported'
})

const renderedMarkdown = computed(() => {
  if (previewKind.value !== 'markdown') return ''
  return renderSafeMarkdown(textContent.value)
})

const jsonFormatResult = computed(() => {
  if (previewKind.value !== 'json') return { formatted: textContent.value, invalid: false }
  if (!textContent.value.trim()) return { formatted: '', invalid: false }
  try {
    const parsed = JSON.parse(textContent.value)
    return { formatted: JSON.stringify(parsed, null, 2), invalid: false }
  } catch {
    return { formatted: textContent.value, invalid: true }
  }
})

const displayedTextContent = computed(() => {
  if (previewKind.value === 'json' && !jsonRawMode.value) {
    return jsonFormatResult.value.formatted
  }
  return textContent.value
})

const imageTransformStyle = computed(() => ({
  transform: `scale(${imageZoom.value}) rotate(${imageRotation.value}deg)`
}))

const mediaKindLabel = computed(() => {
  if (streamInfo.value?.media_kind === 'audio' || AUDIO_EXTS.has(fileExt.value) || props.entry?.category === 'audio') {
    return 'audio'
  }
  return 'video'
})

function revokeBlobUrls() {
  if (imageUrl.value) {
    URL.revokeObjectURL(imageUrl.value)
    imageUrl.value = ''
  }
  if (pdfUrl.value) {
    URL.revokeObjectURL(pdfUrl.value)
    pdfUrl.value = ''
  }
}

function resetPerEntryState() {
  revokeBlobUrls()
  errMsg.value = ''
  textContent.value = ''
  streamInfo.value = null
  forceInlineMedia.value = false
  mediaPlayError.value = ''
  playbackRate.value = 1
  imageZoom.value = 1
  imageRotation.value = 0
  mdRawMode.value = false
  jsonRawMode.value = false
}

function adjustImageZoom(delta: number) {
  const next = Math.round((imageZoom.value + delta) * 100) / 100
  imageZoom.value = Math.min(3, Math.max(0.5, next))
}

function rotateImage90() {
  imageRotation.value = (imageRotation.value + 90) % 360
}

function resetImageView() {
  imageZoom.value = 1
  imageRotation.value = 0
}

function handleImageWheel(event: WheelEvent) {
  if (previewKind.value !== 'image' || !imageUrl.value) return
  const step = event.deltaY < 0 ? 0.15 : -0.15
  adjustImageZoom(step)
}

function setMediaPlaybackRate(rate: number) {
  playbackRate.value = rate
  if (mediaElRef.value) {
    mediaElRef.value.playbackRate = rate
  }
}

function syncMediaPlaybackRate() {
  if (mediaElRef.value) {
    mediaElRef.value.playbackRate = playbackRate.value
  }
}

function onMediaPlaybackError() {
  mediaPlayError.value =
    '当前内置播放器不支持此文件封装或编码，可点击下方「使用系统播放器播放」或「边下边播」继续观看。'
}

async function loadPreview() {
  const seq = ++loadSeq
  resetPerEntryState()

  if (!props.open || !props.entry || !props.driveId) {
    loading.value = false
    return
  }

  const kind = previewKind.value
  if (kind === 'unsupported') {
    loading.value = false
    return
  }

  if (kind === 'media') {
    loading.value = true
    try {
      const info = await api.getDriveStreamURL(props.driveId, props.entry.path)
      if (seq !== loadSeq) return
      streamInfo.value = info
    } catch (err) {
      if (seq !== loadSeq) return
      errMsg.value = err instanceof Error ? err.message : '获取媒体在线播放流地址失败'
    } finally {
      if (seq === loadSeq) {
        loading.value = false
      }
    }
    return
  }

  loading.value = true
  try {
    const res = await api.fetchDrivePreview(props.driveId, props.entry.path)
    if (seq !== loadSeq) return
    if (res.kind === 'image' && res.blob) {
      imageUrl.value = URL.createObjectURL(res.blob)
    } else if (res.kind === 'pdf' && res.blob) {
      pdfUrl.value = URL.createObjectURL(res.blob)
    } else {
      textContent.value = res.text || ''
    }
  } catch (err) {
    if (seq !== loadSeq) return
    errMsg.value = err instanceof Error ? err.message : '安全预览加载失败'
  } finally {
    if (seq === loadSeq) {
      loading.value = false
    }
  }
}

watch(
  () => [props.open, props.driveId, props.entry?.path] as const,
  ([isOpen]) => {
    if (!isOpen) {
      loadSeq += 1
      loading.value = false
      resetPerEntryState()
      return
    }
    void loadPreview()
  },
  { immediate: true }
)

function handleKeydown(event: KeyboardEvent) {
  if (!props.open) return
  if (event.key === 'Escape') {
    event.preventDefault()
    emit('close')
    return
  }
  const activeTag = (document.activeElement?.tagName || '').toLowerCase()
  const insideControl = activeTag === 'input' || activeTag === 'textarea' || activeTag === 'select'
  if (insideControl) return

  if (event.key === ' ' && previewKind.value === 'media' && mediaElRef.value) {
    if (activeTag === 'button' || activeTag === 'a') return
    event.preventDefault()
    if (mediaElRef.value.paused) {
      void mediaElRef.value.play().catch(() => {
        onMediaPlaybackError()
      })
    } else {
      mediaElRef.value.pause()
    }
    return
  }
  if (event.key === 'ArrowLeft' && props.hasPrev) {
    event.preventDefault()
    emit('prev')
  } else if (event.key === 'ArrowRight' && props.hasNext) {
    event.preventDefault()
    emit('next')
  }
}

function handleAndroidBack(event: Event) {
  if (!props.open) return
  event.preventDefault()
  emit('close')
}

onMounted(() => {
  window.addEventListener('keydown', handleKeydown)
  window.addEventListener('rockpan:back', handleAndroidBack)
})
onBeforeUnmount(() => {
  window.removeEventListener('keydown', handleKeydown)
  window.removeEventListener('rockpan:back', handleAndroidBack)
  loadSeq += 1
  revokeBlobUrls()
})
</script>

<template>
  <Teleport to="body">
    <div v-if="open && entry" class="rp-preview-backdrop" @click.self="emit('close')">
      <section class="rp-preview" role="dialog" aria-modal="true" :aria-label="`快速预览 ${entry.name}`">
        <header class="rp-preview__header">
          <div class="rp-preview__title-wrap">
            <h3 class="rp-preview__title" :title="entry.name">{{ entry.name }}</h3>
            <span class="rp-preview__meta rp-tabular">
              {{ formatByteSize(entry.size) }} · {{ entry.path }}
            </span>
          </div>
          <div class="rp-preview__controls">
            <button
              type="button"
              class="rp-preview__icon-btn"
              :disabled="!hasPrev"
              aria-label="上一项"
              title="上一项 (←)"
              @click="emit('prev')"
            >
              <ChevronLeft :size="18" :stroke-width="1.7" />
            </button>
            <button
              type="button"
              class="rp-preview__icon-btn"
              :disabled="!hasNext"
              aria-label="下一项"
              title="下一项 (→)"
              @click="emit('next')"
            >
              <ChevronRight :size="18" :stroke-width="1.7" />
            </button>

            <template v-if="previewKind === 'image' && imageUrl">
              <button
                type="button"
                class="rp-preview__icon-btn"
                :disabled="imageZoom <= 0.5"
                aria-label="缩小图片"
                title="缩小图片"
                @click="adjustImageZoom(-0.25)"
              >
                <ZoomOut :size="16" :stroke-width="1.6" />
              </button>
              <span class="rp-preview__zoom-badge rp-tabular">{{ Math.round(imageZoom * 100) }}%</span>
              <button
                type="button"
                class="rp-preview__icon-btn"
                :disabled="imageZoom >= 3"
                aria-label="放大图片"
                title="放大图片"
                @click="adjustImageZoom(0.25)"
              >
                <ZoomIn :size="16" :stroke-width="1.6" />
              </button>
              <button
                type="button"
                class="rp-preview__icon-btn"
                aria-label="顺时针旋转 90 度"
                title="旋转 90°"
                @click="rotateImage90"
              >
                <RotateCw :size="16" :stroke-width="1.6" />
              </button>
              <button
                v-if="imageZoom !== 1 || imageRotation !== 0"
                type="button"
                class="rp-preview__icon-btn"
                aria-label="重置图片缩放与旋转"
                title="重置视图"
                @click="resetImageView"
              >
                <RotateCcw :size="16" :stroke-width="1.6" />
              </button>
            </template>

            <div v-if="previewKind === 'markdown'" class="rp-preview__seg" role="group" aria-label="Markdown 预览模式切换">
              <button
                type="button"
                class="rp-preview__seg-btn"
                :class="{ 'rp-preview__seg-btn--active': !mdRawMode }"
                :aria-pressed="!mdRawMode"
                @click="mdRawMode = false"
              >
                <Eye :size="14" :stroke-width="1.7" />
                <span>渲染</span>
              </button>
              <button
                type="button"
                class="rp-preview__seg-btn"
                :class="{ 'rp-preview__seg-btn--active': mdRawMode }"
                :aria-pressed="mdRawMode"
                @click="mdRawMode = true"
              >
                <Code2 :size="14" :stroke-width="1.7" />
                <span>源码</span>
              </button>
            </div>

            <div v-if="previewKind === 'json'" class="rp-preview__seg" role="group" aria-label="JSON 视图切换">
              <button
                type="button"
                class="rp-preview__seg-btn"
                :class="{ 'rp-preview__seg-btn--active': !jsonRawMode }"
                :aria-pressed="!jsonRawMode"
                @click="jsonRawMode = false"
              >
                <span>格式化</span>
              </button>
              <button
                type="button"
                class="rp-preview__seg-btn"
                :class="{ 'rp-preview__seg-btn--active': jsonRawMode }"
                :aria-pressed="jsonRawMode"
                @click="jsonRawMode = true"
              >
                <span>原文</span>
              </button>
            </div>

            <button
              v-if="previewKind === 'text' || previewKind === 'json' || (previewKind === 'markdown' && mdRawMode)"
              type="button"
              class="rp-preview__icon-btn"
              :aria-pressed="wrapLines"
              aria-label="切换自动换行"
              title="切换自动换行"
              @click="wrapLines = !wrapLines"
            >
              <WrapText :size="16" :stroke-width="1.6" />
            </button>

            <button
              type="button"
              class="rp-btn rp-btn--secondary rp-btn--sm"
              @click="emit('download', entry)"
            >
              <Download :size="15" :stroke-width="1.6" />
              <span>下载</span>
            </button>
            <button
              type="button"
              class="rp-preview__icon-btn"
              aria-label="关闭快速预览"
              title="关闭 (Esc)"
              @click="emit('close')"
            >
              <X :size="18" :stroke-width="1.7" />
            </button>
          </div>
        </header>

        <div class="rp-preview__body">
          <div v-if="loading" class="rp-preview__center">
            <Loader2 :size="28" :stroke-width="1.6" class="rp-preview__spin" />
            <p class="rp-preview__hint">正在通过安全沙箱通道载入预览…</p>
          </div>

          <div
            v-else-if="previewKind === 'image' && imageUrl"
            class="rp-preview__image-wrap"
            @wheel.prevent="handleImageWheel"
          >
            <img
              :src="imageUrl"
              :alt="entry.name"
              class="rp-preview__img"
              :style="imageTransformStyle"
            />
          </div>

          <div v-else-if="previewKind === 'pdf' && pdfUrl" class="rp-preview__pdf-wrap">
            <iframe
              :src="pdfUrl"
              class="rp-preview__pdf"
              :title="`PDF 文档预览: ${entry.name}`"
            />
          </div>

          <div v-else-if="previewKind === 'markdown' && !mdRawMode && !errMsg" class="rp-preview__md-wrap">
            <article class="rp-preview__markdown rp-md" v-html="renderedMarkdown" />
          </div>

          <div
            v-else-if="(previewKind === 'text' || previewKind === 'json' || (previewKind === 'markdown' && mdRawMode)) && !errMsg"
            class="rp-preview__text-wrap"
          >
            <p
              v-if="previewKind === 'json' && !jsonRawMode && jsonFormatResult.invalid"
              class="rp-preview__inline-warn"
              role="status"
            >
              <AlertTriangle :size="14" :stroke-width="1.7" />
              <span>当前内容不是有效 JSON，已自动按原文展示。</span>
            </p>
            <pre
              class="rp-preview__pre"
              :class="{ 'rp-preview__pre--wrap': wrapLines }"
            ><code>{{ displayedTextContent }}</code></pre>
          </div>

          <div v-else-if="previewKind === 'media' && streamInfo" class="rp-preview__media-wrap">
            <template v-if="streamInfo.inline_supported || forceInlineMedia">
              <div v-if="mediaKindLabel === 'audio'" class="rp-preview__audio-card">
                <div class="rp-preview__audio-head">
                  <Music :size="36" :stroke-width="1.5" class="rp-preview__hero-icon" />
                  <div class="rp-preview__audio-meta">
                    <h4 class="rp-preview__media-title">{{ entry.name }}</h4>
                    <p class="rp-preview__hint rp-tabular">
                      {{ streamInfo.mime_type }} · {{ formatByteSize(entry.size) }}
                    </p>
                  </div>
                </div>
                <audio
                  ref="mediaElRef"
                  :src="streamInfo.stream_url"
                  controls
                  preload="metadata"
                  class="rp-preview__audio"
                  :aria-label="`内置音频播放器: ${entry.name}`"
                  @loadedmetadata="syncMediaPlaybackRate"
                  @error="onMediaPlaybackError"
                />
              </div>

              <div v-else class="rp-preview__video-stage">
                <video
                  ref="mediaElRef"
                  :src="streamInfo.stream_url"
                  controls
                  playsinline
                  preload="metadata"
                  class="rp-preview__video"
                  :aria-label="`内置视频播放器: ${entry.name}`"
                  @loadedmetadata="syncMediaPlaybackRate"
                  @error="onMediaPlaybackError"
                />
              </div>

              <div class="rp-preview__media-toolbar">
                <div class="rp-preview__speed-group" role="group" aria-label="播放倍速选择">
                  <span class="rp-preview__speed-label">倍速</span>
                  <button
                    v-for="rate in PLAYBACK_RATES"
                    :key="rate"
                    type="button"
                    class="rp-preview__seg-btn rp-tabular"
                    :class="{ 'rp-preview__seg-btn--active': playbackRate === rate }"
                    :aria-pressed="playbackRate === rate"
                    @click="setMediaPlaybackRate(rate)"
                  >
                    {{ rate }}x
                  </button>
                </div>
                <div class="rp-preview__cta-row">
                  <button
                    type="button"
                    class="rp-btn rp-btn--secondary rp-btn--sm"
                    @click="emit('playExternal', entry)"
                  >
                    <ExternalLink :size="15" :stroke-width="1.6" />
                    <span>系统播放器</span>
                  </button>
                  <button
                    type="button"
                    class="rp-btn rp-btn--secondary rp-btn--sm"
                    @click="emit('streamPlay', entry)"
                  >
                    <Play :size="15" :stroke-width="1.6" />
                    <span>边下边播</span>
                  </button>
                </div>
              </div>

              <div v-if="mediaPlayError" class="rp-preview__media-alert" role="alert">
                <AlertTriangle :size="16" :stroke-width="1.7" />
                <span>{{ mediaPlayError }}</span>
              </div>
            </template>

            <div v-else class="rp-preview__center">
              <Film :size="44" :stroke-width="1.4" class="rp-preview__hero-icon" />
              <h4 class="rp-preview__media-title">{{ entry.name }}</h4>
              <p class="rp-preview__hint">
                当前封装格式（{{ fileExt || streamInfo.mime_type }}）无法在所有内置 WebView2 / 浏览器解码器下保证流畅播放，推荐使用本机播放器或尝试实验性内置播放。
              </p>
              <div class="rp-preview__cta-row">
                <button
                  type="button"
                  class="rp-btn rp-btn--primary"
                  @click="emit('playExternal', entry)"
                >
                  <ExternalLink :size="16" :stroke-width="1.6" />
                  <span>使用系统播放器播放</span>
                </button>
                <button
                  type="button"
                  class="rp-btn rp-btn--secondary"
                  @click="forceInlineMedia = true"
                >
                  <Play :size="16" :stroke-width="1.6" />
                  <span>尝试内置播放</span>
                </button>
                <button
                  type="button"
                  class="rp-btn rp-btn--secondary"
                  @click="emit('streamPlay', entry)"
                >
                  <Play :size="16" :stroke-width="1.6" />
                  <span>下载并顺序边播</span>
                </button>
                <button
                  type="button"
                  class="rp-btn rp-btn--secondary"
                  @click="emit('download', entry)"
                >
                  <Download :size="16" :stroke-width="1.6" />
                  <span>下载到本地</span>
                </button>
              </div>
            </div>
          </div>

          <div v-else class="rp-preview__center">
            <FileText :size="40" :stroke-width="1.4" class="rp-preview__hero-icon" />
            <h4 class="rp-preview__media-title">{{ errMsg || '暂不支持在线预览此文件格式' }}</h4>
            <p class="rp-preview__hint">
              安全策略限制（最大支持 25 MiB PDF / 1 MiB 文本与脚本过滤），可直接下载或交给外部程序打开。
            </p>
            <div class="rp-preview__cta-row">
              <button
                type="button"
                class="rp-btn rp-btn--primary"
                @click="emit('download', entry)"
              >
                <Download :size="16" :stroke-width="1.6" />
                <span>下载此文件</span>
              </button>
              <button
                v-if="previewKind === 'media'"
                type="button"
                class="rp-btn rp-btn--secondary"
                @click="emit('playExternal', entry)"
              >
                <ExternalLink :size="16" :stroke-width="1.6" />
                <span>使用系统播放器</span>
              </button>
            </div>
          </div>
        </div>
      </section>
    </div>
  </Teleport>
</template>

<style scoped>
.rp-preview-backdrop {
  position: fixed;
  inset: 0;
  z-index: 95;
  background-color: var(--color-overlay-backdrop);
  backdrop-filter: blur(8px);
  display: flex;
  align-items: center;
  justify-content: center;
  padding: var(--space-4);
}

.rp-preview {
  width: min(72rem, 100%);
  height: min(88vh, 54rem);
  border-radius: var(--radius-lg);
  background-color: var(--color-bg-tertiary);
  border: 1px solid var(--color-separator-strong);
  box-shadow: var(--shadow-sheet);
  display: flex;
  flex-direction: column;
  overflow: hidden;
  color: var(--color-label-primary);
}

.rp-preview__header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-3);
  padding: var(--space-3) var(--space-4);
  border-bottom: 1px solid var(--color-separator);
  background-color: var(--color-bg-secondary);
  flex-wrap: wrap;
}

.rp-preview__title-wrap {
  min-width: 0;
  flex: 1 1 16rem;
}

.rp-preview__title {
  margin: 0;
  font-size: var(--text-headline);
  font-weight: 700;
  color: var(--color-label-primary);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.rp-preview__meta {
  display: block;
  font-size: var(--text-caption);
  color: var(--color-label-secondary);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.rp-preview__controls {
  display: flex;
  align-items: center;
  gap: var(--space-2);
  flex-wrap: wrap;
}

.rp-preview__icon-btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 2rem;
  height: 2rem;
  border: 1px solid var(--color-separator);
  border-radius: var(--radius-xs);
  background-color: var(--color-bg-tertiary);
  color: var(--color-label-primary);
  cursor: pointer;
  transition: background-color var(--dur-fast) var(--ease-press),
    border-color var(--dur-fast) var(--ease-press);
}

.rp-preview__icon-btn:hover:not(:disabled) {
  background-color: var(--color-bg-hover);
  border-color: var(--color-separator-strong);
}

.rp-preview__icon-btn:disabled {
  opacity: 0.45;
  cursor: not-allowed;
}

.rp-preview__zoom-badge {
  min-width: 3rem;
  text-align: center;
  font-size: var(--text-caption);
  font-weight: 600;
  color: var(--color-label-secondary);
}

.rp-preview__seg {
  display: inline-flex;
  align-items: center;
  gap: 0.125rem;
  padding: 0.125rem;
  border-radius: var(--radius-xs);
  background-color: var(--color-segment-bg);
  border: 1px solid var(--color-separator);
}

.rp-preview__seg-btn {
  display: inline-flex;
  align-items: center;
  gap: var(--space-1);
  padding: 0.25rem var(--space-2);
  border: none;
  border-radius: var(--radius-xs);
  background: transparent;
  color: var(--color-label-secondary);
  font-size: var(--text-caption);
  font-weight: 600;
  cursor: pointer;
  transition: background-color var(--dur-fast) var(--ease-press),
    color var(--dur-fast) var(--ease-press);
}

.rp-preview__seg-btn:hover {
  color: var(--color-label-primary);
}

.rp-preview__seg-btn--active {
  background-color: var(--color-segment-active);
  color: var(--color-label-primary);
  box-shadow: var(--shadow-xs);
}

.rp-preview__body {
  flex: 1 1 auto;
  min-height: 0;
  display: flex;
  flex-direction: column;
  background-color: var(--color-bg-base);
}

.rp-preview__image-wrap {
  flex: 1 1 auto;
  display: flex;
  align-items: center;
  justify-content: center;
  padding: var(--space-4);
  overflow: auto;
  background-color: var(--color-bg-secondary);
}

.rp-preview__img {
  max-width: 100%;
  max-height: 100%;
  object-fit: contain;
  border-radius: var(--radius-sm);
  box-shadow: var(--shadow-elevated);
  transition: transform var(--dur-fast) var(--ease-press);
  transform-origin: center center;
}

.rp-preview__pdf-wrap {
  flex: 1 1 auto;
  min-height: 0;
  display: flex;
  padding: var(--space-2);
  background-color: var(--color-bg-secondary);
}

.rp-preview__pdf {
  width: 100%;
  height: 100%;
  border: 1px solid var(--color-separator);
  border-radius: var(--radius-sm);
  background-color: var(--color-bg-base);
}

.rp-preview__md-wrap,
.rp-preview__text-wrap {
  flex: 1 1 auto;
  overflow: auto;
  padding: var(--space-4);
  background-color: var(--color-bg-base);
}

.rp-preview__inline-warn {
  margin: 0 0 var(--space-3);
  padding: var(--space-2) var(--space-3);
  border-radius: var(--radius-xs);
  border: 1px solid var(--color-separator-strong);
  background-color: var(--color-bg-secondary);
  color: var(--color-orange-text);
  font-size: var(--text-footnote);
  display: flex;
  align-items: center;
  gap: var(--space-2);
}

.rp-preview__pre {
  margin: 0;
  font-family: var(--font-mono);
  font-size: var(--text-footnote);
  line-height: 1.65;
  color: var(--color-label-primary);
  white-space: pre;
  overflow-x: auto;
  padding: var(--space-3);
  border-radius: var(--radius-sm);
  background-color: var(--color-bg-secondary);
  border: 1px solid var(--color-separator);
}

.rp-preview__pre--wrap {
  white-space: pre-wrap;
  word-break: break-word;
}

/* 安全 Markdown 文档排版（全 Token 化） */
.rp-md {
  max-width: 56rem;
  margin: 0 auto;
  font-size: var(--text-body);
  line-height: 1.7;
  color: var(--color-label-primary);
}

.rp-md :deep(.rp-md__h1) {
  font-size: var(--text-title-1);
  font-weight: 700;
  margin: 0 0 var(--space-3);
  padding-bottom: var(--space-2);
  border-bottom: 1px solid var(--color-separator);
}

.rp-md :deep(.rp-md__h2) {
  font-size: var(--text-title-2);
  font-weight: 700;
  margin: var(--space-4) 0 var(--space-2);
}

.rp-md :deep(.rp-md__h3) {
  font-size: var(--text-title-3);
  font-weight: 700;
  margin: var(--space-4) 0 var(--space-2);
}

.rp-md :deep(.rp-md__h4),
.rp-md :deep(.rp-md__h5),
.rp-md :deep(.rp-md__h6) {
  font-size: var(--text-headline);
  font-weight: 700;
  margin: var(--space-3) 0 var(--space-1);
}

.rp-md :deep(.rp-md__p) {
  margin: 0 0 var(--space-3);
}

.rp-md :deep(.rp-md__empty) {
  margin: 0;
  color: var(--color-label-secondary);
}

.rp-md :deep(.rp-md__list) {
  margin: 0 0 var(--space-3);
  padding-left: var(--space-6);
}

.rp-md :deep(.rp-md__li) {
  margin: var(--space-1) 0;
}

.rp-md :deep(.rp-md__blockquote) {
  margin: 0 0 var(--space-3);
  padding: var(--space-2) var(--space-3);
  border-left: 3px solid var(--color-accent);
  background-color: var(--color-bg-secondary);
  color: var(--color-label-secondary);
  border-radius: 0 var(--radius-xs) var(--radius-xs) 0;
}

.rp-md :deep(.rp-md__hr) {
  border: 0;
  border-top: 1px solid var(--color-separator);
  margin: var(--space-4) 0;
}

.rp-md :deep(.rp-md__inline-code) {
  font-family: var(--font-mono);
  font-size: var(--text-footnote);
  padding: 0.125rem var(--space-1);
  border-radius: var(--radius-xs);
  background-color: var(--color-bg-subtle);
  border: 1px solid var(--color-separator);
  color: var(--color-label-primary);
}

.rp-md :deep(.rp-md__code-block) {
  margin: 0 0 var(--space-3);
  border: 1px solid var(--color-separator);
  border-radius: var(--radius-sm);
  background-color: var(--color-bg-secondary);
  overflow: hidden;
}

.rp-md :deep(.rp-md__code-lang) {
  padding: var(--space-1) var(--space-3);
  border-bottom: 1px solid var(--color-separator);
  background-color: var(--color-bg-subtle);
  color: var(--color-label-secondary);
  font-family: var(--font-mono);
  font-size: var(--text-caption);
  font-weight: 600;
}

.rp-md :deep(.rp-md__pre) {
  margin: 0;
  padding: var(--space-3);
  overflow-x: auto;
  font-family: var(--font-mono);
  font-size: var(--text-footnote);
  line-height: 1.6;
}

.rp-md :deep(.rp-md__link) {
  color: var(--color-accent-text);
  text-decoration: underline;
  text-underline-offset: 0.15em;
}

.rp-md :deep(.rp-md__blocked-link) {
  color: var(--color-label-secondary);
}

.rp-md :deep(.rp-md__table-wrap) {
  overflow-x: auto;
  margin: 0 0 var(--space-3);
}

.rp-md :deep(.rp-md__table) {
  width: 100%;
  border-collapse: collapse;
  font-size: var(--text-subheadline);
}

.rp-md :deep(.rp-md__table th),
.rp-md :deep(.rp-md__table td) {
  border: 1px solid var(--color-separator);
  padding: var(--space-2) var(--space-3);
  text-align: left;
}

.rp-md :deep(.rp-md__table th) {
  background-color: var(--color-bg-secondary);
  font-weight: 600;
}

/* 音视频内置播放面板 */
.rp-preview__media-wrap {
  flex: 1 1 auto;
  min-height: 0;
  display: flex;
  flex-direction: column;
  padding: var(--space-4);
  gap: var(--space-3);
  background-color: var(--color-bg-secondary);
  overflow: auto;
}

.rp-preview__video-stage {
  flex: 1 1 auto;
  min-height: 16rem;
  display: flex;
  align-items: center;
  justify-content: center;
  border-radius: var(--radius-md);
  background-color: var(--color-bg-base);
  border: 1px solid var(--color-separator);
  overflow: hidden;
}

.rp-preview__video {
  width: 100%;
  height: 100%;
  max-height: 62vh;
  object-fit: contain;
}

.rp-preview__audio-card {
  margin: auto;
  width: min(38rem, 100%);
  padding: var(--space-6);
  border-radius: var(--radius-md);
  background-color: var(--color-bg-tertiary);
  border: 1px solid var(--color-separator);
  box-shadow: var(--shadow-card);
  display: flex;
  flex-direction: column;
  gap: var(--space-4);
}

.rp-preview__audio-head {
  display: flex;
  align-items: center;
  gap: var(--space-4);
}

.rp-preview__audio-meta {
  min-width: 0;
  flex: 1 1 auto;
}

.rp-preview__audio {
  width: 100%;
}

.rp-preview__media-toolbar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-3);
  flex-wrap: wrap;
}

.rp-preview__speed-group {
  display: inline-flex;
  align-items: center;
  gap: var(--space-1);
  padding: var(--space-1);
  border-radius: var(--radius-sm);
  background-color: var(--color-bg-tertiary);
  border: 1px solid var(--color-separator);
}

.rp-preview__speed-label {
  padding: 0 var(--space-2);
  font-size: var(--text-caption);
  font-weight: 600;
  color: var(--color-label-secondary);
}

.rp-preview__media-alert {
  display: flex;
  align-items: center;
  gap: var(--space-2);
  padding: var(--space-2) var(--space-3);
  border-radius: var(--radius-sm);
  background-color: var(--color-bg-tertiary);
  border: 1px solid var(--color-separator-strong);
  color: var(--color-red-text);
  font-size: var(--text-footnote);
}

.rp-preview__center {
  flex: 1 1 auto;
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  padding: var(--space-6);
  text-align: center;
  gap: var(--space-2);
}

.rp-preview__hero-icon {
  color: var(--color-accent-text);
}

.rp-preview__media-title {
  margin: 0;
  font-size: var(--text-title-3);
  font-weight: 700;
  color: var(--color-label-primary);
  word-break: break-word;
}

.rp-preview__hint {
  margin: 0;
  max-width: 34rem;
  font-size: var(--text-subheadline);
  color: var(--color-label-secondary);
}

.rp-preview__cta-row {
  margin-top: var(--space-2);
  display: flex;
  flex-wrap: wrap;
  gap: var(--space-2);
  justify-content: center;
}

.rp-preview__spin {
  color: var(--color-accent-text);
  animation: rp-preview-rotate 1s linear infinite;
}

@keyframes rp-preview-rotate {
  from {
    transform: rotate(0deg);
  }
  to {
    transform: rotate(360deg);
  }
}

@media (max-width: 767px) {
  .rp-preview-backdrop {
    padding: 0;
  }

  .rp-preview {
    width: 100%;
    height: 100dvh;
    max-height: 100dvh;
    border-radius: 0;
    border: none;
  }

  .rp-preview__header {
    padding: max(var(--space-2), var(--safe-top)) max(var(--space-3), var(--safe-right)) var(--space-2) max(var(--space-3), var(--safe-left));
    gap: var(--space-2);
  }

  .rp-preview__controls {
    width: 100%;
    justify-content: flex-end;
    gap: var(--space-1);
  }

  .rp-preview__icon-btn {
    min-width: 2.75rem;
    min-height: 2.75rem;
    width: 2.75rem;
    height: 2.75rem;
  }

  .rp-preview__body {
    padding-bottom: var(--safe-bottom);
  }

  .rp-preview__md-wrap,
  .rp-preview__text-wrap,
  .rp-preview__media-wrap {
    padding: var(--space-3);
  }
}
</style>
