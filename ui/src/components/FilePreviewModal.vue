<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import {
  AlertTriangle,
  ChevronLeft,
  ChevronRight,
  Code2,
  Columns2,
  Download,
  Edit3,
  ExternalLink,
  Eye,
  FileText,
  Film,
  Loader2,
  Music,
  Play,
  RotateCcw,
  RotateCw,
  Save,
  Subtitles,
  WrapText,
  X,
  ZoomIn,
  ZoomOut
} from 'lucide-vue-next'
import {
  APIError,
  api,
  formatByteSize,
  type DriveFileEntryDTO,
  type DriveStreamURLResponse,
  type DriveSubtitleTrackDTO
} from '../api/client'
import { p5Api, type ArchiveEntryDTO, type ArchiveListResponse } from '../api/p5'
import { renderSafeMarkdown } from '../utils/safeMarkdown'
import ArchiveExtractSheet from './ArchiveExtractSheet.vue'
import {
  Archive as RpArxIcon,
  ArrowLeft as RpArxBackIcon,
  CheckSquare as RpArxCheckedIcon,
  Eye as RpArxEyeIcon,
  FileText as RpArxFileIcon,
  Folder as RpArxFolderIcon,
  FolderOutput as RpArxExtractIcon,
  Search as RpArxSearchIcon,
  Square as RpArxUncheckedIcon
} from 'lucide-vue-next'

const props = defineProps<{
  open: boolean
  driveId: string
  entry: DriveFileEntryDTO | null
  hasPrev?: boolean
  hasNext?: boolean
  readOnly?: boolean
}>()

const emit = defineEmits<{
  (e: 'close'): void
  (e: 'prev'): void
  (e: 'next'): void
  (e: 'saved', payload: { path: string; size: number; mod_time: number }): void
  (e: 'download', entry: DriveFileEntryDTO): void
  (e: 'playExternal', entry: DriveFileEntryDTO): void
  (e: 'streamPlay', entry: DriveFileEntryDTO): void
  (e: 'notify', type: 'info' | 'success' | 'error', msg: string): void
}>()

const IMAGE_EXTS = new Set(['.png', '.jpg', '.jpeg', '.gif', '.webp', '.bmp', '.ico', '.avif'])
const MARKDOWN_EXTS = new Set(['.md', '.markdown', '.mdx'])
const WRITABLE_TEXT_EXTS = new Set([
  '.txt',
  '.md',
  '.markdown',
  '.json',
  '.yaml',
  '.yml',
  '.toml',
  '.csv',
  '.tsv',
  '.log',
  '.ini',
  '.conf',
  '.sql',
  '.sh',
  '.ps1',
  '.py',
  '.go',
  '.ts'
])
const TEXT_EXTS = new Set([
  ...WRITABLE_TEXT_EXTS,
  '.mdx',
  '.xml',
  '.env',
  '.tsx',
  '.js',
  '.jsx',
  '.vue',
  '.css',
  '.scss',
  '.html',
  '.htm',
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
const loadedModTime = ref<number | undefined>(undefined)
const loadedSize = ref<number | undefined>(undefined)
const wrapLines = ref(true)
const mdRawMode = ref(false)
const jsonRawMode = ref(false)
const imageZoom = ref(1)
const imageRotation = ref(0)

// 在线编辑与并发冲突保护状态
const editMode = ref(false)
const editDraft = ref('')
const editSplitPreview = ref(true)
const savingText = ref(false)
const saveConflict = ref<{ message: string; currentModTime?: number; currentSize?: number } | null>(null)
const pendingDiscardAction = ref<'close' | 'prev' | 'next' | null>(null)

// 音视频流、字幕轨与续播进度状态
const streamInfo = ref<DriveStreamURLResponse | null>(null)
const forceInlineMedia = ref(false)
const mediaPlayError = ref('')
const playbackRate = ref(1)
const mediaElRef = ref<HTMLMediaElement | null>(null)
const subTracks = ref<DriveSubtitleTrackDTO[]>([])
const activeSubPath = ref('')
const activeSubUrl = ref('')
const activeSubLabel = ref('')
const activeSubLang = ref('und')
const savedResumeSec = ref(0)
const resumedNotice = ref(false)
const appliedResumeSec = ref(0)

let loadSeq = 0
let lastProgressSavedAt = 0
let lastSavedProgressPos = -1

const fileExt = computed(() => {
  const name = props.entry?.name || ''
  const idx = name.lastIndexOf('.')
  if (idx <= 0 || idx === name.length - 1) return ''
  return name.slice(idx).toLowerCase()
})

type PreviewKind = 'image' | 'pdf' | 'markdown' | 'json' | 'text' | 'media' | 'archive' | 'unsupported'

const ARCHIVE_PREVIEWABLE_EXTS = new Set([
  '.txt',
  '.md',
  '.markdown',
  '.json',
  '.log',
  '.yaml',
  '.yml',
  '.xml',
  '.csv',
  '.ini',
  '.conf',
  '.toml',
  '.png',
  '.jpg',
  '.jpeg',
  '.gif',
  '.webp',
  '.bmp',
  '.pdf'
])

function isArchiveFileName(name: string): boolean {
  const lower = name.trim().toLowerCase()
  return (
    lower.endsWith('.zip') ||
    lower.endsWith('.tar') ||
    lower.endsWith('.tar.gz') ||
    lower.endsWith('.tgz')
  )
}

function memberExtension(path: string): string {
  const idx = path.lastIndexOf('.')
  return idx >= 0 ? path.slice(idx).toLowerCase() : ''
}

const previewKind = computed<PreviewKind>(() => {
  const ent = props.entry
  if (!ent) return 'unsupported'
  if (isArchiveFileName(ent.name || ent.path)) return 'archive'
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

const archiveFormat = ref<ArchiveListResponse['format'] | ''>('')
const archiveTruncated = ref(false)
const archiveEntries = ref<ArchiveEntryDTO[]>([])
const archiveFilter = ref('')
const archiveSelected = ref<Set<string>>(new Set())
const extractSheetOpen = ref(false)
const extractSheetEntries = ref<string[]>([])
const extractNotice = ref('')

const archivePreviewEntry = ref<ArchiveEntryDTO | null>(null)
const archivePreviewLoading = ref(false)
const archivePreviewError = ref('')
const archivePreviewKind = ref<'image' | 'pdf' | 'markdown' | 'text' | ''>('')
const archivePreviewText = ref('')
const archivePreviewBlobUrl = ref('')

const filteredArchiveEntries = computed(() => {
  const q = archiveFilter.value.trim().toLowerCase()
  if (!q) return archiveEntries.value
  return archiveEntries.value.filter(
    (item) => item.path.toLowerCase().includes(q) || item.name.toLowerCase().includes(q)
  )
})

const archiveStats = computed(() => {
  let fileCount = 0
  let totalSize = 0
  let totalCompressed = 0
  for (const item of archiveEntries.value) {
    if (item.is_dir) continue
    fileCount += 1
    totalSize += Math.max(0, item.size)
    totalCompressed += Math.max(0, item.compressed_size)
  }
  const ratioPct =
    totalSize > 0 ? Math.min(100, Math.max(0, Math.round((totalCompressed / totalSize) * 100))) : 100
  return { fileCount, totalSize, totalCompressed, ratioPct }
})

const archiveSelectedList = computed(() => Array.from(archiveSelected.value))

const renderedArchiveMemberMarkdown = computed(() =>
  archivePreviewKind.value === 'markdown' ? renderSafeMarkdown(archivePreviewText.value) : ''
)

function canPreviewArchiveMember(item: ArchiveEntryDTO): boolean {
  if (item.is_dir) return false
  return ARCHIVE_PREVIEWABLE_EXTS.has(memberExtension(item.name || item.path))
}

function archiveMemberRatioText(item: ArchiveEntryDTO): string {
  if (item.is_dir) return '目录'
  if (item.size <= 0) return formatByteSize(0)
  const pct = Math.min(100, Math.max(0, Math.round((item.compressed_size / item.size) * 100)))
  return `原 ${formatByteSize(item.size)} · 压 ${formatByteSize(item.compressed_size)} (${pct}%)`
}

function toggleArchiveSelection(path: string) {
  const next = new Set(archiveSelected.value)
  if (next.has(path)) {
    next.delete(path)
  } else {
    next.add(path)
  }
  archiveSelected.value = next
}

function selectAllFilteredArchive() {
  const next = new Set(archiveSelected.value)
  for (const item of filteredArchiveEntries.value) {
    next.add(item.path)
  }
  archiveSelected.value = next
}

function clearArchiveSelection() {
  archiveSelected.value = new Set()
}

function openExtractFor(entries: string[]) {
  if (entries.length === 0) return
  extractNotice.value = ''
  extractSheetEntries.value = entries
  extractSheetOpen.value = true
}

function revokeArchiveMemberUrl() {
  if (archivePreviewBlobUrl.value) {
    URL.revokeObjectURL(archivePreviewBlobUrl.value)
    archivePreviewBlobUrl.value = ''
  }
}

function closeArchiveMemberPreview() {
  revokeArchiveMemberUrl()
  archivePreviewEntry.value = null
  archivePreviewLoading.value = false
  archivePreviewError.value = ''
  archivePreviewKind.value = ''
  archivePreviewText.value = ''
}

async function openArchiveMemberPreview(item: ArchiveEntryDTO) {
  if (!props.entry || !props.driveId || !canPreviewArchiveMember(item)) return
  const seq = loadSeq
  revokeArchiveMemberUrl()
  archivePreviewEntry.value = item
  archivePreviewLoading.value = true
  archivePreviewError.value = ''
  archivePreviewKind.value = ''
  archivePreviewText.value = ''
  try {
    const q = new URLSearchParams({
      path: props.entry.path,
      entry: item.path
    })
    const resp = await fetch(
      `/api/drives/${encodeURIComponent(props.driveId)}/archive/preview?${q.toString()}`,
      {
        method: 'GET',
        credentials: 'same-origin',
        headers: {
          'X-RockPan-Client': 'webview'
        }
      }
    )
    if (seq !== loadSeq || archivePreviewEntry.value?.path !== item.path) return
    if (!resp.ok) {
      const payload = await resp.json().catch(() => ({}))
      const msg = typeof payload?.error === 'string' ? payload.error : `预览压缩包文件失败 (${resp.status})`
      throw new Error(msg)
    }
    const contentType = (resp.headers.get('Content-Type') || '').toLowerCase()
    if (contentType.startsWith('image/')) {
      const blob = await resp.blob()
      if (seq !== loadSeq || archivePreviewEntry.value?.path !== item.path) return
      archivePreviewBlobUrl.value = URL.createObjectURL(blob)
      archivePreviewKind.value = 'image'
      return
    }
    if (contentType === 'application/pdf' || contentType.startsWith('application/pdf;')) {
      const blob = await resp.blob()
      if (seq !== loadSeq || archivePreviewEntry.value?.path !== item.path) return
      archivePreviewBlobUrl.value = URL.createObjectURL(blob)
      archivePreviewKind.value = 'pdf'
      return
    }
    const txt = await resp.text()
    if (seq !== loadSeq || archivePreviewEntry.value?.path !== item.path) return
    const ext = memberExtension(item.name || item.path)
    archivePreviewText.value = txt
    archivePreviewKind.value = ext === '.md' || ext === '.markdown' ? 'markdown' : 'text'
  } catch (err) {
    if (seq !== loadSeq || archivePreviewEntry.value?.path !== item.path) return
    archivePreviewError.value = err instanceof Error ? err.message : '预览压缩包成员文件失败'
  } finally {
    if (seq === loadSeq && archivePreviewEntry.value?.path === item.path) {
      archivePreviewLoading.value = false
    }
  }
}

function handleArchiveExtracted(payload: {
  extracted: number
  skipped: number
  targetKind: 'cloud' | 'local'
  targetDir: string
}) {
  const destLabel = payload.targetKind === 'cloud' ? `网盘目录 ${payload.targetDir}` : `本地目录 ${payload.targetDir}`
  if (payload.skipped > 0) {
    extractNotice.value = `按需解压完成：已提取 ${payload.extracted} 个文件，跳过 ${payload.skipped} 个同名文件（目标：${destLabel}）。`
  } else {
    extractNotice.value = `按需解压完成：已成功提取 ${payload.extracted} 个文件至${destLabel}。`
  }
  clearArchiveSelection()
}

const canEditCurrent = computed(() => {
  if (props.readOnly || loading.value || Boolean(errMsg.value)) return false
  return WRITABLE_TEXT_EXTS.has(fileExt.value)
})

const isDirty = computed(() => editMode.value && editDraft.value !== textContent.value)

const editStats = computed(() => {
  const txt = editDraft.value
  const lines = txt ? txt.split('\n').length : 0
  return { lines, chars: txt.length }
})

const renderedMarkdown = computed(() => {
  if (previewKind.value !== 'markdown') return ''
  return renderSafeMarkdown(textContent.value)
})

const renderedDraftMarkdown = computed(() => {
  if (previewKind.value !== 'markdown' || !editMode.value) return ''
  return renderSafeMarkdown(editDraft.value)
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

function formatTimeSec(sec: number): string {
  const s = Math.max(0, Math.floor(sec))
  const hh = Math.floor(s / 3600)
  const mm = Math.floor((s % 3600) / 60)
  const ss = s % 60
  const pad = (n: number) => String(n).padStart(2, '0')
  return hh > 0 ? `${hh}:${pad(mm)}:${pad(ss)}` : `${pad(mm)}:${pad(ss)}`
}

function revokeSubtitleUrl() {
  if (activeSubUrl.value) {
    URL.revokeObjectURL(activeSubUrl.value)
    activeSubUrl.value = ''
  }
}

function revokeBlobUrls() {
  if (imageUrl.value) {
    URL.revokeObjectURL(imageUrl.value)
    imageUrl.value = ''
  }
  if (pdfUrl.value) {
    URL.revokeObjectURL(pdfUrl.value)
    pdfUrl.value = ''
  }
  revokeSubtitleUrl()
  revokeArchiveMemberUrl()
}

function resetPerEntryState() {
  revokeBlobUrls()
  errMsg.value = ''
  archiveFormat.value = ''
  archiveTruncated.value = false
  archiveEntries.value = []
  archiveFilter.value = ''
  archiveSelected.value = new Set()
  extractSheetOpen.value = false
  extractSheetEntries.value = []
  extractNotice.value = ''
  closeArchiveMemberPreview()
  textContent.value = ''
  loadedModTime.value = undefined
  loadedSize.value = undefined
  editMode.value = false
  editDraft.value = ''
  savingText.value = false
  saveConflict.value = null
  pendingDiscardAction.value = null
  streamInfo.value = null
  forceInlineMedia.value = false
  mediaPlayError.value = ''
  playbackRate.value = 1
  subTracks.value = []
  activeSubPath.value = ''
  activeSubLabel.value = ''
  activeSubLang.value = 'und'
  savedResumeSec.value = 0
  resumedNotice.value = false
  appliedResumeSec.value = 0
  lastProgressSavedAt = 0
  lastSavedProgressPos = -1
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

async function selectSubtitleTrack(subPath: string, seqSnap = loadSeq) {
  revokeSubtitleUrl()
  activeSubPath.value = subPath
  if (!subPath || !props.driveId) {
    activeSubLabel.value = ''
    activeSubLang.value = 'und'
    return
  }
  const track = subTracks.value.find((t) => t.path === subPath)
  activeSubLabel.value = track?.label || track?.name || '外挂字幕'
  activeSubLang.value = track?.lang || 'und'
  try {
    const vtt = await api.fetchDriveSubtitleVTT(props.driveId, subPath)
    if (seqSnap !== loadSeq || activeSubPath.value !== subPath) return
    const blob = new Blob([vtt], { type: 'text/vtt; charset=utf-8' })
    activeSubUrl.value = URL.createObjectURL(blob)
  } catch (err) {
    if (seqSnap !== loadSeq) return
    activeSubPath.value = ''
    emit('notify', 'error', err instanceof Error ? err.message : '外挂字幕加载失败')
  }
}

function handleMediaLoadedMetadata() {
  const el = mediaElRef.value
  if (!el) return
  el.playbackRate = playbackRate.value
  const resumeAt = savedResumeSec.value
  const dur = Number.isFinite(el.duration) ? el.duration : 0
  if (resumeAt >= 5 && (dur <= 0 || resumeAt < dur - 5)) {
    el.currentTime = resumeAt
    appliedResumeSec.value = resumeAt
    resumedNotice.value = true
  }
}

function handleMediaTimeUpdate() {
  void flushMediaProgress(false)
}

function handleMediaEnded() {
  const el = mediaElRef.value
  if (!el || !props.driveId || !props.entry || !streamInfo.value) return
  const dur = Number.isFinite(el.duration) ? el.duration : el.currentTime
  resumedNotice.value = false
  savedResumeSec.value = 0
  lastProgressSavedAt = Date.now()
  lastSavedProgressPos = dur
  void api
    .saveMediaProgress({
      drive_id: props.driveId,
      path: props.entry.path,
      position_sec: dur,
      duration_sec: dur
    })
    .catch(() => {})
}

function restartMediaFromZero() {
  const el = mediaElRef.value
  resumedNotice.value = false
  savedResumeSec.value = 0
  if (el) {
    el.currentTime = 0
  }
  if (props.driveId && props.entry) {
    const dur = el && Number.isFinite(el.duration) ? el.duration : 0
    void api
      .saveMediaProgress({
        drive_id: props.driveId,
        path: props.entry.path,
        position_sec: 0,
        duration_sec: dur
      })
      .catch(() => {})
  }
}

async function flushMediaProgress(force: boolean) {
  const el = mediaElRef.value
  const drvId = props.driveId
  const entPath = props.entry?.path
  if (previewKind.value !== 'media' || !streamInfo.value || !el || !drvId || !entPath) {
    return
  }
  const pos = el.currentTime
  const dur = Number.isFinite(el.duration) ? el.duration : 0
  if (!Number.isFinite(pos) || pos < 0) return

  if (!force) {
    const now = Date.now()
    if (now - lastProgressSavedAt < 8000 || Math.abs(pos - lastSavedProgressPos) < 3) {
      return
    }
  }
  lastProgressSavedAt = Date.now()
  lastSavedProgressPos = pos
  try {
    await api.saveMediaProgress({
      drive_id: drvId,
      path: entPath,
      position_sec: pos,
      duration_sec: dur
    })
  } catch {
    // 非阻断记忆持久化
  }
}

function onMediaPlaybackError() {
  mediaPlayError.value =
    '当前内置播放器不支持此文件封装或编码，可点击下方「使用系统播放器播放」或「边下边播」继续观看。'
}

function enterEditMode() {
  if (!canEditCurrent.value) return
  editDraft.value = textContent.value
  saveConflict.value = null
  pendingDiscardAction.value = null
  editMode.value = true
}

function requestCancelEdit() {
  if (!editMode.value) return
  if (!isDirty.value) {
    editMode.value = false
    saveConflict.value = null
    return
  }
  pendingDiscardAction.value = 'close'
}

function formatJsonInEditor() {
  try {
    const parsed = JSON.parse(editDraft.value)
    editDraft.value = JSON.stringify(parsed, null, 2)
  } catch {
    emit('notify', 'error', '当前 JSON 语法有误，无法自动格式化')
  }
}

async function handleSaveText(force = false) {
  if (!props.driveId || !props.entry || savingText.value) return
  savingText.value = true
  saveConflict.value = null
  try {
    const res = await api.saveDriveTextFile(props.driveId, {
      path: props.entry.path,
      content: editDraft.value,
      expected_mod_time: loadedModTime.value,
      expected_size: loadedSize.value,
      force
    })
    textContent.value = editDraft.value
    loadedModTime.value = res.mod_time
    loadedSize.value = res.size
    editMode.value = false
    pendingDiscardAction.value = null
    emit('saved', { path: props.entry.path, size: res.size, mod_time: res.mod_time })
    emit('notify', 'success', `已保存「${props.entry.name}」`)
  } catch (err) {
    if (err instanceof APIError && (err.status === 409 || err.code === 'conflict')) {
      saveConflict.value = {
        message: err.message,
        currentModTime:
          typeof err.details?.current_mod_time === 'number' ? err.details.current_mod_time : undefined,
        currentSize:
          typeof err.details?.current_size === 'number' ? err.details.current_size : undefined
      }
      return
    }
    emit('notify', 'error', err instanceof Error ? err.message : '保存文件失败')
  } finally {
    savingText.value = false
  }
}

function requestActionWithGuard(action: 'close' | 'prev' | 'next') {
  if (isDirty.value) {
    pendingDiscardAction.value = action
    return
  }
  if (previewKind.value === 'media') {
    void flushMediaProgress(true)
  }
  if (action === 'close') {
    emit('close')
  } else if (action === 'prev') {
    emit('prev')
  } else {
    emit('next')
  }
}

function confirmDiscardAndProceed() {
  const act = pendingDiscardAction.value
  editMode.value = false
  editDraft.value = textContent.value
  saveConflict.value = null
  pendingDiscardAction.value = null
  if (act === 'prev') {
    emit('prev')
  } else if (act === 'next') {
    emit('next')
  } else if (act === 'close') {
    emit('close')
  }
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

  if (kind === 'archive') {
    loading.value = true
    try {
      const res = await p5Api.listArchiveEntries(props.driveId, props.entry.path)
      if (seq !== loadSeq) return
      archiveFormat.value = res.format
      archiveTruncated.value = Boolean(res.truncated)
      archiveEntries.value = Array.isArray(res.entries) ? res.entries : []
    } catch (err) {
      if (seq !== loadSeq) return
      errMsg.value = err instanceof Error ? err.message : '读取压缩包目录失败，源网盘可能不支持分片读取'
    } finally {
      if (seq === loadSeq) {
        loading.value = false
      }
    }
    return
  }

  if (kind === 'media') {
    loading.value = true
    try {
      const [info, progressRes, subsRes] = await Promise.all([
        api.getDriveStreamURL(props.driveId, props.entry.path),
        api.getMediaProgress(props.driveId, props.entry.path).catch(() => null),
        AUDIO_EXTS.has(fileExt.value) || props.entry.category === 'audio'
          ? Promise.resolve({ ok: true, tracks: [] as DriveSubtitleTrackDTO[] })
          : api.listDriveSubtitles(props.driveId, props.entry.path).catch(() => ({ ok: true, tracks: [] as DriveSubtitleTrackDTO[] }))
      ])
      if (seq !== loadSeq) return
      streamInfo.value = info
      if (progressRes && progressRes.position_sec >= 5) {
        savedResumeSec.value = progressRes.position_sec
      }
      subTracks.value = subsRes.tracks || []
      if (subTracks.value.length > 0) {
        void selectSubtitleTrack(subTracks.value[0].path, seq)
      }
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
    loadedModTime.value = res.modTime ?? (props.entry.mod_time > 0 ? props.entry.mod_time : undefined)
    loadedSize.value = res.size ?? props.entry.size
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
  if (extractSheetOpen.value) return
  if ((event.ctrlKey || event.metaKey) && event.key.toLowerCase() === 's' && editMode.value) {
    event.preventDefault()
    void handleSaveText(false)
    return
  }
  if (event.key === 'Escape') {
    event.preventDefault()
    if (archivePreviewEntry.value) {
      closeArchiveMemberPreview()
      return
    }
    requestActionWithGuard('close')
    return
  }
  const activeTag = (document.activeElement?.tagName || '').toLowerCase()
  const insideControl = activeTag === 'input' || activeTag === 'textarea' || activeTag === 'select'
  if (insideControl || editMode.value) return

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
    requestActionWithGuard('prev')
  } else if (event.key === 'ArrowRight' && props.hasNext) {
    event.preventDefault()
    requestActionWithGuard('next')
  }
}

function handleAndroidBack(event: Event) {
  if (!props.open) return
  if (extractSheetOpen.value) return
  event.preventDefault()
  if (archivePreviewEntry.value) {
    closeArchiveMemberPreview()
    return
  }
  requestActionWithGuard('close')
}

onMounted(() => {
  window.addEventListener('keydown', handleKeydown)
  window.addEventListener('rockpan:back', handleAndroidBack)
})
onBeforeUnmount(() => {
  if (props.open && previewKind.value === 'media') {
    void flushMediaProgress(true)
  }
  window.removeEventListener('keydown', handleKeydown)
  window.removeEventListener('rockpan:back', handleAndroidBack)
  loadSeq += 1
  revokeBlobUrls()
})
</script>

<template>
  <Teleport to="body">
    <div v-if="open && entry" class="rp-preview-backdrop" @click.self="requestActionWithGuard('close')">
      <section class="rp-preview" role="dialog" aria-modal="true" :aria-label="`快速预览 ${entry.name}`">
        <header class="rp-preview__header">
          <div class="rp-preview__title-wrap">
            <h3 class="rp-preview__title" :title="entry.name">{{ entry.name }}</h3>
            <span class="rp-preview__meta rp-tabular">
              {{ formatByteSize(loadedSize ?? entry.size) }} · {{ entry.path }}
            </span>
          </div>
          <div class="rp-preview__controls">
            <button
              type="button"
              class="rp-preview__icon-btn"
              :disabled="!hasPrev || editMode"
              aria-label="上一项"
              title="上一项 (←)"
              @click="requestActionWithGuard('prev')"
            >
              <ChevronLeft :size="18" :stroke-width="1.7" />
            </button>
            <button
              type="button"
              class="rp-preview__icon-btn"
              :disabled="!hasNext || editMode"
              aria-label="下一项"
              title="下一项 (→)"
              @click="requestActionWithGuard('next')"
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

            <div v-if="previewKind === 'markdown' && !editMode" class="rp-preview__seg" role="group" aria-label="Markdown 预览模式切换">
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

            <div v-if="previewKind === 'json' && !editMode" class="rp-preview__seg" role="group" aria-label="JSON 视图切换">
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
              v-if="!editMode && (previewKind === 'text' || previewKind === 'json' || (previewKind === 'markdown' && mdRawMode))"
              type="button"
              class="rp-preview__icon-btn"
              :aria-pressed="wrapLines"
              aria-label="切换自动换行"
              title="切换自动换行"
              @click="wrapLines = !wrapLines"
            >
              <WrapText :size="16" :stroke-width="1.6" />
            </button>

            <template v-if="canEditCurrent">
              <button
                v-if="!editMode"
                type="button"
                class="rp-btn rp-btn--secondary rp-btn--sm"
                @click="enterEditMode"
              >
                <Edit3 :size="15" :stroke-width="1.6" />
                <span>编辑</span>
              </button>
              <template v-else>
                <button
                  type="button"
                  class="rp-btn rp-btn--primary rp-btn--sm rp-preview__save-btn"
                  :disabled="savingText || !isDirty"
                  @click="handleSaveText(false)"
                >
                  <Save :size="15" :stroke-width="1.6" />
                  <span>{{ savingText ? '保存中…' : '保存' }}</span>
                </button>
                <button
                  type="button"
                  class="rp-btn rp-btn--secondary rp-btn--sm"
                  :disabled="savingText"
                  @click="requestCancelEdit"
                >
                  <span>退出编辑</span>
                </button>
              </template>
            </template>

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
              @click="requestActionWithGuard('close')"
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

          <div v-else-if="editMode" class="rp-preview__edit-wrap">
            <div class="rp-preview__edit-bar">
              <div class="rp-preview__edit-meta">
                <span class="rp-preview__edit-pill" :class="{ 'rp-preview__edit-pill--dirty': isDirty }">
                  {{ isDirty ? '有未保存修改' : '已与云盘同步' }}
                </span>
                <span class="rp-preview__edit-stats rp-tabular">
                  {{ editStats.lines }} 行 · {{ editStats.chars }} 字符
                </span>
              </div>
              <div class="rp-preview__edit-tools">
                <button
                  v-if="previewKind === 'json'"
                  type="button"
                  class="rp-btn rp-btn--secondary rp-btn--sm"
                  @click="formatJsonInEditor"
                >
                  <span>格式化 JSON</span>
                </button>
                <button
                  v-if="previewKind === 'markdown'"
                  type="button"
                  class="rp-btn rp-btn--secondary rp-btn--sm"
                  :aria-pressed="editSplitPreview"
                  @click="editSplitPreview = !editSplitPreview"
                >
                  <Columns2 :size="14" :stroke-width="1.6" />
                  <span>{{ editSplitPreview ? '仅编辑源码' : '双栏预览' }}</span>
                </button>
              </div>
            </div>

            <div v-if="pendingDiscardAction !== null" class="rp-preview__guard-bar" role="alert">
              <span>当前文档尚有未保存修改，确定放弃修改并继续吗？</span>
              <div class="rp-preview__cta-row">
                <button
                  type="button"
                  class="rp-btn rp-btn--secondary rp-btn--sm"
                  @click="pendingDiscardAction = null"
                >
                  继续编辑
                </button>
                <button
                  type="button"
                  class="rp-btn rp-btn--secondary rp-btn--sm"
                  @click="confirmDiscardAndProceed"
                >
                  放弃修改
                </button>
              </div>
            </div>

            <div v-if="saveConflict" class="rp-preview__guard-bar" role="alert">
              <span>{{ saveConflict.message }}</span>
              <div class="rp-preview__cta-row">
                <button
                  type="button"
                  class="rp-btn rp-btn--secondary rp-btn--sm"
                  @click="loadPreview()"
                >
                  加载云端最新
                </button>
                <button
                  type="button"
                  class="rp-btn rp-btn--primary rp-btn--sm rp-preview__save-btn"
                  :disabled="savingText"
                  @click="handleSaveText(true)"
                >
                  强制覆盖保存
                </button>
              </div>
            </div>

            <div
              class="rp-preview__edit-grid"
              :class="{ 'rp-preview__edit-grid--split': previewKind === 'markdown' && editSplitPreview }"
            >
              <textarea
                v-model="editDraft"
                class="rp-preview__editor"
                spellcheck="false"
                :aria-label="`编辑文本内容：${entry.name}`"
              />
              <div
                v-if="previewKind === 'markdown' && editSplitPreview"
                class="rp-preview__split-pane rp-md"
                aria-label="Markdown 实时安全预览"
                v-html="renderedDraftMarkdown"
              />
            </div>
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
              <div v-if="resumedNotice" class="rp-preview__resume-bar" role="status">
                <span class="rp-tabular">已从上次播放位置 {{ formatTimeSec(appliedResumeSec) }} 续播</span>
                <button
                  type="button"
                  class="rp-btn rp-btn--secondary rp-btn--sm"
                  @click="restartMediaFromZero"
                >
                  <RotateCcw :size="14" :stroke-width="1.6" />
                  <span>从头播放</span>
                </button>
              </div>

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
                  @loadedmetadata="handleMediaLoadedMetadata"
                  @timeupdate="handleMediaTimeUpdate"
                  @pause="flushMediaProgress(true)"
                  @ended="handleMediaEnded"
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
                  @loadedmetadata="handleMediaLoadedMetadata"
                  @timeupdate="handleMediaTimeUpdate"
                  @pause="flushMediaProgress(true)"
                  @ended="handleMediaEnded"
                  @error="onMediaPlaybackError"
                >
                  <track
                    v-if="activeSubUrl"
                    :key="activeSubPath"
                    kind="subtitles"
                    :src="activeSubUrl"
                    :label="activeSubLabel || '外挂字幕'"
                    :srclang="activeSubLang || 'zh'"
                    default
                  />
                </video>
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

                <div v-if="mediaKindLabel === 'video' && subTracks.length > 0" class="rp-preview__sub-group">
                  <Subtitles :size="15" :stroke-width="1.6" />
                  <select
                    class="rp-select rp-preview__sub-select"
                    aria-label="选择外挂字幕"
                    :value="activeSubPath"
                    @change="selectSubtitleTrack(($event.target as HTMLSelectElement).value)"
                  >
                    <option value="">关闭字幕</option>
                    <option v-for="tr in subTracks" :key="tr.path" :value="tr.path">
                      {{ tr.label }}
                    </option>
                  </select>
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
                当前封装格式（{{ fileExt || streamInfo.mime_type }}）无法在所有内置解码器下保证流畅播放，推荐使用本机播放器或尝试实验性内置播放。
              </p>
              <div class="rp-preview__cta-row">
                <button
                  type="button"
                  class="rp-btn rp-btn--primary rp-preview__save-btn"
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

          <div v-else-if="previewKind === 'archive' && !errMsg" class="rp-preview__archive">
            <template v-if="archivePreviewEntry">
              <div class="rp-preview__arx-member-bar">
                <button
                  type="button"
                  class="rp-btn rp-btn--subtle rp-btn--sm"
                  @click="closeArchiveMemberPreview"
                >
                  <RpArxBackIcon :size="14" :stroke-width="1.7" />
                  <span>返回压缩包目录</span>
                </button>
                <span class="rp-preview__arx-member-path" :title="archivePreviewEntry.path">
                  {{ archivePreviewEntry.path }}
                </span>
                <button
                  type="button"
                  class="rp-btn rp-btn--primary rp-btn--sm"
                  @click="openExtractFor([archivePreviewEntry.path])"
                >
                  <RpArxExtractIcon :size="14" :stroke-width="1.7" />
                  <span>解压此文件</span>
                </button>
              </div>

              <div v-if="archivePreviewLoading" class="rp-preview__center">
                <Loader2 :size="28" class="rp-preview__spinner" />
                <p class="rp-preview__hint">正在按需分片解压并读取成员内容...</p>
              </div>
              <div v-else-if="archivePreviewError" class="rp-preview__center">
                <AlertTriangle :size="36" :stroke-width="1.5" class="rp-preview__hero-icon" />
                <p class="rp-preview__hint">{{ archivePreviewError }}</p>
              </div>
              <div
                v-else-if="archivePreviewKind === 'image' && archivePreviewBlobUrl"
                class="rp-preview__image-wrap"
              >
                <img
                  :src="archivePreviewBlobUrl"
                  :alt="archivePreviewEntry.name"
                  class="rp-preview__img"
                />
              </div>
              <div
                v-else-if="archivePreviewKind === 'pdf' && archivePreviewBlobUrl"
                class="rp-preview__pdf-wrap"
              >
                <iframe
                  :src="archivePreviewBlobUrl"
                  sandbox=""
                  class="rp-preview__pdf"
                  :title="`压缩包内 PDF 预览: ${archivePreviewEntry.name}`"
                />
              </div>
              <div v-else-if="archivePreviewKind === 'markdown'" class="rp-preview__md-wrap">
                <article class="rp-preview__markdown rp-md" v-html="renderedArchiveMemberMarkdown" />
              </div>
              <div v-else class="rp-preview__text-wrap">
                <pre class="rp-preview__pre rp-preview__pre--wrap"><code>{{ archivePreviewText }}</code></pre>
              </div>
            </template>

            <template v-else>
              <div class="rp-preview__arx-toolbar">
                <div class="rp-preview__arx-summary">
                  <span class="rp-badge rp-badge--neutral">
                    {{ (archiveFormat || 'archive').toUpperCase() }} 免整包浏览
                  </span>
                  <span class="rp-preview__arx-stat rp-tabular">
                    {{ archiveStats.fileCount }} 个文件 · 原大小 {{ formatByteSize(archiveStats.totalSize) }} · 压缩占比 {{ archiveStats.ratioPct }}%
                  </span>
                  <span v-if="archiveTruncated" class="rp-badge rp-badge--warn">
                    归档条目超出 50,000 上限或浏览超时，仅展示前段目录
                  </span>
                </div>

                <div class="rp-preview__arx-controls">
                  <div class="rp-preview__arx-search">
                    <RpArxSearchIcon :size="14" :stroke-width="1.7" />
                    <input
                      v-model="archiveFilter"
                      type="text"
                      class="rp-preview__arx-input"
                      placeholder="按文件名或内部路径过滤..."
                      aria-label="筛选压缩包内文件路径"
                    />
                  </div>
                  <button
                    type="button"
                    class="rp-btn rp-btn--subtle rp-btn--sm"
                    :disabled="filteredArchiveEntries.length === 0"
                    @click="selectAllFilteredArchive"
                  >
                    全选当前
                  </button>
                  <button
                    type="button"
                    class="rp-btn rp-btn--ghost rp-btn--sm"
                    :disabled="archiveSelectedList.length === 0"
                    @click="clearArchiveSelection"
                  >
                    清空 ({{ archiveSelectedList.length }})
                  </button>
                  <button
                    type="button"
                    class="rp-btn rp-btn--primary rp-btn--sm"
                    :disabled="archiveSelectedList.length === 0"
                    @click="openExtractFor(archiveSelectedList)"
                  >
                    <RpArxExtractIcon :size="14" :stroke-width="1.7" />
                    <span>按需解压已选 ({{ archiveSelectedList.length }})</span>
                  </button>
                </div>
              </div>

              <div v-if="extractNotice" class="rp-preview__arx-notice" role="status">
                <span>{{ extractNotice }}</span>
              </div>

              <div v-if="filteredArchiveEntries.length === 0" class="rp-preview__center">
                <RpArxIcon :size="36" :stroke-width="1.4" class="rp-preview__hero-icon" />
                <p class="rp-preview__hint">
                  {{ archiveEntries.length === 0 ? '该压缩包暂无常规条目。' : '未匹配到符合条件的成员路径。' }}
                </p>
              </div>
              <div v-else class="rp-preview__arx-list">
                <div
                  v-for="item in filteredArchiveEntries"
                  :key="item.path"
                  class="rp-preview__arx-row"
                  :class="{ 'is-selected': archiveSelected.has(item.path) }"
                >
                  <button
                    type="button"
                    class="rp-preview__arx-check"
                    :aria-pressed="archiveSelected.has(item.path)"
                    :aria-label="`选择条目 ${item.path}`"
                    @click="toggleArchiveSelection(item.path)"
                  >
                    <RpArxCheckedIcon v-if="archiveSelected.has(item.path)" :size="16" :stroke-width="1.8" />
                    <RpArxUncheckedIcon v-else :size="16" :stroke-width="1.6" />
                  </button>
                  <div class="rp-preview__arx-icon">
                    <RpArxFolderIcon v-if="item.is_dir" :size="16" :stroke-width="1.7" />
                    <RpArxFileIcon v-else :size="16" :stroke-width="1.7" />
                  </div>
                  <div class="rp-preview__arx-main">
                    <span class="rp-preview__arx-path" :title="item.path">{{ item.path }}</span>
                    <span class="rp-preview__arx-meta rp-tabular">
                      {{ archiveMemberRatioText(item) }}
                    </span>
                  </div>
                  <div class="rp-preview__arx-actions">
                    <button
                      v-if="canPreviewArchiveMember(item)"
                      type="button"
                      class="rp-btn rp-btn--secondary rp-btn--sm"
                      @click="openArchiveMemberPreview(item)"
                    >
                      <RpArxEyeIcon :size="13" :stroke-width="1.7" />
                      <span>预览</span>
                    </button>
                    <button
                      type="button"
                      class="rp-btn rp-btn--subtle rp-btn--sm"
                      @click="openExtractFor([item.path])"
                    >
                      <RpArxExtractIcon :size="13" :stroke-width="1.7" />
                      <span>解压</span>
                    </button>
                  </div>
                </div>
              </div>
            </template>
          </div>

          <div v-else class="rp-preview__center">
            <FileText :size="40" :stroke-width="1.4" class="rp-preview__hero-icon" />
            <h4 class="rp-preview__media-title">{{ errMsg || '暂不支持在线预览此文件格式' }}</h4>
            <p class="rp-preview__hint">
              安全策略限制（最大支持 25 MiB PDF / 512 KiB 文本与脚本过滤），可直接下载或交给外部程序打开。
            </p>
            <div class="rp-preview__cta-row">
              <button
                type="button"
                class="rp-btn rp-btn--primary rp-preview__save-btn"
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

    <ArchiveExtractSheet
      v-if="entry"
      :open="extractSheetOpen"
      :drive-id="driveId"
      :archive-path="entry.path"
      :archive-name="entry.name"
      :selected-entries="extractSheetEntries"
      @close="extractSheetOpen = false"
      @extracted="handleArchiveExtracted"
    />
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

.rp-preview__save-btn:hover:not(:disabled) {
  background-color: var(--color-accent);
  box-shadow: var(--shadow-card);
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

.rp-preview__edit-wrap {
  flex: 1 1 auto;
  min-height: 0;
  display: flex;
  flex-direction: column;
  padding: var(--space-3);
  gap: var(--space-2);
  background-color: var(--color-bg-base);
}

.rp-preview__edit-bar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-2);
  flex-wrap: wrap;
}

.rp-preview__edit-meta,
.rp-preview__edit-tools {
  display: flex;
  align-items: center;
  gap: var(--space-2);
  flex-wrap: wrap;
}

.rp-preview__edit-pill {
  display: inline-flex;
  align-items: center;
  padding: 0.125rem var(--space-2);
  border-radius: var(--radius-pill);
  background-color: var(--color-bg-secondary);
  border: 1px solid var(--color-separator);
  color: var(--color-green-text);
  font-size: var(--text-caption);
  font-weight: 600;
}

.rp-preview__edit-pill--dirty {
  border-color: var(--color-orange);
  color: var(--color-orange-text);
}

.rp-preview__edit-stats {
  font-size: var(--text-caption);
  color: var(--color-label-secondary);
}

.rp-preview__guard-bar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-2);
  flex-wrap: wrap;
  padding: var(--space-2) var(--space-3);
  border-radius: var(--radius-sm);
  background-color: var(--color-bg-secondary);
  border: 1px solid var(--color-separator-strong);
  border-left: 3px solid var(--color-orange);
  color: var(--color-label-primary);
  font-size: var(--text-footnote);
}

.rp-preview__edit-grid {
  flex: 1 1 auto;
  min-height: 0;
  display: grid;
  grid-template-columns: minmax(0, 1fr);
  gap: var(--space-3);
}

.rp-preview__edit-grid--split {
  grid-template-columns: minmax(0, 1fr) minmax(0, 1fr);
}

.rp-preview__editor {
  width: 100%;
  height: 100%;
  min-height: 14rem;
  resize: none;
  padding: var(--space-3);
  border-radius: var(--radius-sm);
  border: 1px solid var(--color-separator-strong);
  background-color: var(--color-bg-secondary);
  color: var(--color-label-primary);
  font-family: var(--font-mono);
  font-size: var(--text-footnote);
  line-height: 1.6;
}

.rp-preview__editor:focus-visible {
  outline: 2px solid var(--color-focus);
  outline-offset: -1px;
}

.rp-preview__split-pane {
  overflow: auto;
  padding: var(--space-3);
  border-radius: var(--radius-sm);
  border: 1px solid var(--color-separator);
  background-color: var(--color-bg-tertiary);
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

.rp-preview__resume-bar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-2);
  padding: var(--space-2) var(--space-3);
  border-radius: var(--radius-sm);
  background-color: var(--color-bg-tertiary);
  border: 1px solid var(--color-separator);
  border-left: 3px solid var(--color-accent);
  color: var(--color-label-primary);
  font-size: var(--text-footnote);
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

.rp-preview__speed-group,
.rp-preview__sub-group {
  display: inline-flex;
  align-items: center;
  gap: var(--space-1);
  padding: var(--space-1);
  border-radius: var(--radius-sm);
  background-color: var(--color-bg-tertiary);
  border: 1px solid var(--color-separator);
  color: var(--color-label-primary);
}

.rp-preview__sub-select {
  min-height: 1.75rem;
  font-size: var(--text-caption);
  padding: 0.125rem var(--space-2);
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

  .rp-preview__edit-grid--split {
    grid-template-columns: minmax(0, 1fr);
  }

  .rp-preview__split-pane {
    max-height: 36vh;
  }

  .rp-preview__md-wrap,
  .rp-preview__text-wrap,
  .rp-preview__media-wrap {
    padding: var(--space-3);
  }
}

.rp-preview__archive {
  flex: 1 1 auto;
  min-height: 0;
  display: flex;
  flex-direction: column;
  background-color: var(--color-bg-base);
}

.rp-preview__arx-toolbar,
.rp-preview__arx-member-bar {
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
  padding: var(--space-3) var(--space-4);
  border-bottom: 1px solid var(--color-separator);
  background-color: var(--color-bg-secondary);
}

.rp-preview__arx-member-bar {
  flex-direction: row;
  align-items: center;
  flex-wrap: wrap;
}

.rp-preview__arx-member-path {
  flex: 1 1 12rem;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-family: var(--font-mono);
  font-size: var(--text-footnote);
  color: var(--color-label-primary);
}

.rp-preview__arx-summary {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: var(--space-2);
}

.rp-preview__arx-stat {
  font-size: var(--text-footnote);
  color: var(--color-label-secondary);
}

.rp-preview__arx-controls {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: var(--space-2);
}

.rp-preview__arx-search {
  flex: 1 1 14rem;
  display: flex;
  align-items: center;
  gap: var(--space-2);
  min-height: 2rem;
  padding: 0 var(--space-2);
  border-radius: var(--radius-sm);
  border: 1px solid var(--color-separator);
  background-color: var(--color-bg-tertiary);
  color: var(--color-label-secondary);
}

.rp-preview__arx-search:focus-within {
  border-color: var(--color-accent);
  box-shadow: 0 0 0 2px var(--color-accent-tint);
}

.rp-preview__arx-input {
  width: 100%;
  border: none;
  background: transparent;
  color: var(--color-label-primary);
  font-size: var(--text-footnote);
  outline: none;
}

.rp-preview__arx-notice {
  margin: var(--space-2) var(--space-4) 0;
  padding: var(--space-2) var(--space-3);
  border-radius: var(--radius-sm);
  background-color: var(--color-green-tint);
  color: var(--color-green-text);
  font-size: var(--text-footnote);
}

.rp-preview__arx-list {
  flex: 1 1 auto;
  min-height: 0;
  overflow-y: auto;
  padding: var(--space-2) var(--space-4) var(--space-4);
  display: flex;
  flex-direction: column;
  gap: var(--space-1);
}

.rp-preview__arx-row {
  display: flex;
  align-items: center;
  gap: var(--space-2);
  padding: var(--space-2) var(--space-3);
  border-radius: var(--radius-sm);
  border: 1px solid var(--color-separator);
  background-color: var(--color-bg-tertiary);
}

.rp-preview__arx-row.is-selected {
  border-color: var(--color-accent);
  background-color: var(--color-bg-active);
}

.rp-preview__arx-check {
  width: 2rem;
  height: 2rem;
  border: none;
  border-radius: var(--radius-xs);
  background: transparent;
  color: var(--color-accent-text);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  cursor: pointer;
  flex-shrink: 0;
}

.rp-preview__arx-check:hover {
  background-color: var(--color-bg-hover);
}

.rp-preview__arx-icon {
  color: var(--color-label-secondary);
  display: inline-flex;
  align-items: center;
  flex-shrink: 0;
}

.rp-preview__arx-main {
  flex: 1 1 auto;
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: 0.125rem;
}

.rp-preview__arx-path {
  font-family: var(--font-mono);
  font-size: var(--text-footnote);
  font-weight: 600;
  color: var(--color-label-primary);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.rp-preview__arx-meta {
  font-size: var(--text-caption);
  color: var(--color-label-secondary);
}

.rp-preview__arx-actions {
  display: inline-flex;
  align-items: center;
  gap: var(--space-1);
  flex-shrink: 0;
}
</style>
