<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import {
  ChevronLeft,
  ChevronRight,
  Copy,
  Download,
  FileText,
  Film,
  Loader2,
  Play,
  Radio,
  WrapText,
  X
} from 'lucide-vue-next'
import { api, formatByteSize, formatTimestampSec, type DriveFileEntryDTO } from '../api/client'

const props = withDefaults(
  defineProps<{
    open: boolean
    driveId: string
    entry: DriveFileEntryDTO | null
    hasPrev?: boolean
    hasNext?: boolean
  }>(),
  {
    hasPrev: false,
    hasNext: false
  }
)

const emit = defineEmits<{
  close: []
  prev: []
  next: []
  download: [entry: DriveFileEntryDTO]
  playExternal: [entry: DriveFileEntryDTO]
  streamPlay: [entry: DriveFileEntryDTO]
  notify: [tone: 'info' | 'success' | 'warn' | 'error', msg: string]
}>()

const loading = ref(false)
const errMsg = ref('')
const previewKind = ref<'image' | 'text' | 'media' | 'unsupported'>('unsupported')
const imageUrl = ref('')
const textContent = ref('')
const wrapLines = ref(true)

const isImageExt = (name: string) => /\.(png|jpe?g|gif|webp|bmp|ico|avif)$/i.test(name)
const isTextExt = (name: string) =>
  /\.(txt|md|markdown|json|yaml|yml|toml|csv|tsv|log|ini|conf|sql|sh|ps1|py|go|ts)$/i.test(name)

const isMedia = computed(
  () => props.entry?.category === 'video' || props.entry?.category === 'audio'
)

function revokeObjectUrl() {
  if (imageUrl.value) {
    URL.revokeObjectURL(imageUrl.value)
    imageUrl.value = ''
  }
}

async function loadPreview() {
  revokeObjectUrl()
  textContent.value = ''
  errMsg.value = ''

  const ent = props.entry
  if (!props.open || !ent || !props.driveId) return

  if (isMedia.value) {
    previewKind.value = 'media'
    return
  }

  if (!isImageExt(ent.name) && !isTextExt(ent.name)) {
    previewKind.value = 'unsupported'
    return
  }

  loading.value = true
  try {
    // 严格通过带 X-RockPan-Client 鉴权头的 fetch 加载流式预览，禁止裸 img src 触发 401
    const res = await api.fetchDrivePreview(props.driveId, ent.path)
    if (!props.open || props.entry?.path !== ent.path) return
    if (res.kind === 'image' && res.blob) {
      previewKind.value = 'image'
      imageUrl.value = URL.createObjectURL(res.blob)
    } else {
      previewKind.value = 'text'
      textContent.value = res.text ?? ''
    }
  } catch (err) {
    previewKind.value = 'unsupported'
    errMsg.value = err instanceof Error ? err.message : '加载预览失败'
  } finally {
    loading.value = false
  }
}

watch(
  () => [props.open, props.driveId, props.entry?.path],
  ([isOpen]) => {
    if (isOpen) {
      void loadPreview()
    } else {
      revokeObjectUrl()
      textContent.value = ''
      errMsg.value = ''
    }
  },
  { immediate: true }
)

async function copyTextContent() {
  if (!textContent.value) return
  try {
    await navigator.clipboard.writeText(textContent.value)
    emit('notify', 'success', '已复制文本内容到剪贴板')
  } catch {
    emit('notify', 'warn', '剪贴板写入受限，请手动选择复制')
  }
}

function handleKeydown(ev: KeyboardEvent) {
  if (!props.open) return
  if (ev.key === 'Escape' || ev.key === ' ') {
    ev.preventDefault()
    emit('close')
  } else if (ev.key === 'ArrowLeft' && props.hasPrev) {
    ev.preventDefault()
    emit('prev')
  } else if (ev.key === 'ArrowRight' && props.hasNext) {
    ev.preventDefault()
    emit('next')
  }
}

onMounted(() => window.addEventListener('keydown', handleKeydown))
onUnmounted(() => {
  window.removeEventListener('keydown', handleKeydown)
  revokeObjectUrl()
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
              {{ formatByteSize(entry.size) }} · {{ formatTimestampSec(entry.mod_time) }}
            </span>
          </div>

          <div class="rp-preview__controls">
            <button
              type="button"
              class="rp-preview__icon-btn"
              :disabled="!hasPrev"
              aria-label="上一项"
              @click="emit('prev')"
            >
              <ChevronLeft :size="18" :stroke-width="1.6" />
            </button>
            <button
              type="button"
              class="rp-preview__icon-btn"
              :disabled="!hasNext"
              aria-label="下一项"
              @click="emit('next')"
            >
              <ChevronRight :size="18" :stroke-width="1.6" />
            </button>
            <button
              v-if="previewKind === 'text'"
              type="button"
              class="rp-preview__icon-btn"
              :aria-pressed="wrapLines"
              aria-label="切换自动换行"
              title="切换自动换行"
              @click="wrapLines = !wrapLines"
            >
              <WrapText :size="17" :stroke-width="1.6" />
            </button>
            <button
              v-if="previewKind === 'text' && textContent"
              type="button"
              class="rp-preview__icon-btn"
              aria-label="复制文本内容"
              title="复制全文"
              @click="copyTextContent"
            >
              <Copy :size="17" :stroke-width="1.6" />
            </button>
            <button
              type="button"
              class="rp-preview__icon-btn"
              aria-label="下载到本地"
              title="下载到本地"
              @click="emit('download', entry)"
            >
              <Download :size="17" :stroke-width="1.6" />
            </button>
            <button
              type="button"
              class="rp-preview__icon-btn"
              aria-label="关闭预览"
              @click="emit('close')"
            >
              <X :size="18" :stroke-width="1.6" />
            </button>
          </div>
        </header>

        <div class="rp-preview__body">
          <div v-if="loading" class="rp-preview__center">
            <Loader2 :size="28" :stroke-width="1.6" class="rp-preview__spin" />
            <p class="rp-preview__hint">正在通过安全沙箱通道载入预览…</p>
          </div>

          <div v-else-if="previewKind === 'image' && imageUrl" class="rp-preview__image-wrap">
            <img :src="imageUrl" :alt="entry.name" class="rp-preview__img" />
          </div>

          <div v-else-if="previewKind === 'text'" class="rp-preview__text-wrap">
            <pre
              class="rp-preview__pre"
              :class="{ 'rp-preview__pre--wrap': wrapLines }"
            >{{ textContent }}</pre>
          </div>

          <div v-else-if="previewKind === 'media'" class="rp-preview__center">
            <Film :size="44" :stroke-width="1.4" class="rp-preview__hero-icon" />
            <h4 class="rp-preview__media-title">{{ entry.name }}</h4>
            <p class="rp-preview__hint">
              音视频支持本机 6 小时签名流直连播放，或边下边播高速预取。
            </p>
            <div class="rp-preview__cta-row">
              <button
                type="button"
                class="rp-btn rp-btn--primary"
                @click="emit('playExternal', entry)"
              >
                <Play :size="16" :stroke-width="1.6" />
                <span>外部播放器播放</span>
              </button>
              <button
                type="button"
                class="rp-btn rp-btn--secondary"
                @click="emit('streamPlay', entry)"
              >
                <Radio :size="16" :stroke-width="1.6" />
                <span>边下边播</span>
              </button>
              <button
                type="button"
                class="rp-btn rp-btn--ghost"
                @click="emit('download', entry)"
              >
                <Download :size="16" :stroke-width="1.6" />
                <span>下载到本地</span>
              </button>
            </div>
          </div>

          <div v-else class="rp-preview__center">
            <FileText :size="40" :stroke-width="1.4" class="rp-preview__hero-icon" />
            <h4 class="rp-preview__media-title">{{ errMsg || '暂不支持在线预览此文件格式' }}</h4>
            <p class="rp-preview__hint">
              安全策略限制仅预览 10 MiB 内位图与 512 KiB 内纯文本，可执行 HTML / SVG 默认拦截。
            </p>
            <button
              type="button"
              class="rp-btn rp-btn--primary"
              @click="emit('download', entry)"
            >
              <Download :size="16" :stroke-width="1.6" />
              <span>下载到本地打开</span>
            </button>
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
  z-index: 65;
  display: flex;
  align-items: center;
  justify-content: center;
  padding: var(--space-4);
  background-color: var(--color-overlay-backdrop);
}

.rp-preview {
  width: 100%;
  max-width: 60rem;
  height: 84vh;
  max-height: 48rem;
  display: flex;
  flex-direction: column;
  border-radius: var(--radius-lg);
  background-color: var(--color-material-glass);
  backdrop-filter: blur(20px) saturate(180%);
  border: 1px solid var(--color-separator);
  box-shadow: var(--shadow-sheet);
  overflow: hidden;
}

.rp-preview__header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-3);
  padding: var(--space-3) var(--space-4);
  border-bottom: 1px solid var(--color-separator);
  flex-shrink: 0;
}

.rp-preview__title-wrap {
  min-width: 0;
  flex: 1;
}

.rp-preview__title {
  margin: 0;
  font-size: var(--text-headline);
  font-weight: 700;
  color: var(--color-label-primary);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.rp-preview__meta {
  font-size: var(--text-caption);
  color: var(--color-label-secondary);
}

.rp-preview__controls {
  display: flex;
  align-items: center;
  gap: var(--space-1);
  flex-shrink: 0;
}

.rp-preview__icon-btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  min-width: 2.75rem;
  min-height: 2.75rem;
  border: none;
  border-radius: var(--radius-xs);
  background: transparent;
  color: var(--color-label-primary);
  cursor: pointer;
}

.rp-preview__icon-btn:hover:not(:disabled) {
  background-color: var(--color-bg-secondary);
}

.rp-preview__icon-btn:disabled {
  opacity: 0.35;
  cursor: not-allowed;
}

.rp-preview__body {
  flex: 1;
  min-height: 0;
  overflow: auto;
  display: flex;
  flex-direction: column;
  background-color: var(--color-bg-secondary);
}

.rp-preview__image-wrap {
  flex: 1;
  min-height: 0;
  display: flex;
  align-items: center;
  justify-content: center;
  padding: var(--space-4);
}

.rp-preview__img {
  max-width: 100%;
  max-height: 100%;
  object-fit: contain;
  border-radius: var(--radius-sm);
}

.rp-preview__text-wrap {
  flex: 1;
  min-height: 0;
  padding: var(--space-4);
}

.rp-preview__pre {
  margin: 0;
  padding: var(--space-4);
  border-radius: var(--radius-sm);
  border: 1px solid var(--color-separator);
  background-color: var(--color-bg-tertiary);
  color: var(--color-label-primary);
  font-family: var(--font-mono);
  font-size: var(--text-footnote);
  line-height: 1.55;
  overflow-x: auto;
}

.rp-preview__pre--wrap {
  white-space: pre-wrap;
  word-break: break-word;
}

.rp-preview__center {
  flex: 1;
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  text-align: center;
  padding: var(--space-6);
  gap: var(--space-3);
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
  max-width: 28rem;
  font-size: var(--text-footnote);
  color: var(--color-label-secondary);
}

.rp-preview__cta-row {
  display: flex;
  flex-wrap: wrap;
  justify-content: center;
  gap: var(--space-2);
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
</style>
