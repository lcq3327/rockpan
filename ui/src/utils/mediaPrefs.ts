import type { DriveFileEntryDTO } from '../api/client'
import { p5Api, type MediaPrefsDTO } from '../api/p5'

const MEDIA_PREFS_STORAGE_KEY = 'rockpan_media_prefs_v1'

export const DEFAULT_MEDIA_PREFS: MediaPrefsDTO = {
  playback_rate: 1.0,
  auto_play_next: true,
  subtitle_lang: 'zh',
  volume: 1.0
}

export const MEDIA_VIDEO_EXTS = new Set([
  '.mp4',
  '.m4v',
  '.webm',
  '.mov',
  '.mkv',
  '.avi',
  '.flv',
  '.ts',
  '.m2ts',
  '.wmv'
])

export const MEDIA_AUDIO_EXTS = new Set([
  '.mp3',
  '.wav',
  '.flac',
  '.aac',
  '.m4a',
  '.ogg',
  '.opus',
  '.wma'
])

export const ALBUM_IMAGE_EXTS = new Set([
  '.png',
  '.jpg',
  '.jpeg',
  '.jpe',
  '.gif',
  '.webp',
  '.bmp',
  '.heic',
  '.avif',
  '.tiff'
])

let cachedPrefs: MediaPrefsDTO | null = null
let inflightLoad: Promise<MediaPrefsDTO> | null = null

const naturalCollator =
  typeof Intl !== 'undefined' && typeof Intl.Collator === 'function'
    ? new Intl.Collator('zh-CN', { numeric: true, sensitivity: 'base' })
    : null

function clampNum(value: number, minVal: number, maxVal: number): number {
  if (!Number.isFinite(value)) return minVal
  if (value < minVal) return minVal
  if (value > maxVal) return maxVal
  return Math.round(value * 1000) / 1000
}

export function normalizeMediaPrefs(raw?: Partial<MediaPrefsDTO> | null): MediaPrefsDTO {
  const rate =
    typeof raw?.playback_rate === 'number' && Number.isFinite(raw.playback_rate)
      ? clampNum(raw.playback_rate, 0.5, 3.0)
      : DEFAULT_MEDIA_PREFS.playback_rate
  const autoPlayNext =
    typeof raw?.auto_play_next === 'boolean'
      ? raw.auto_play_next
      : DEFAULT_MEDIA_PREFS.auto_play_next
  const subtitleLang =
    typeof raw?.subtitle_lang === 'string'
      ? raw.subtitle_lang.trim().slice(0, 24)
      : DEFAULT_MEDIA_PREFS.subtitle_lang
  const volume =
    typeof raw?.volume === 'number' && Number.isFinite(raw.volume)
      ? clampNum(raw.volume, 0.0, 1.0)
      : DEFAULT_MEDIA_PREFS.volume

  return {
    playback_rate: rate,
    auto_play_next: autoPlayNext,
    subtitle_lang: subtitleLang,
    volume
  }
}

function readMirrorFromStorage(): MediaPrefsDTO | null {
  if (typeof localStorage === 'undefined') return null
  try {
    const raw = localStorage.getItem(MEDIA_PREFS_STORAGE_KEY)
    if (!raw) return null
    const parsed = JSON.parse(raw) as Partial<MediaPrefsDTO>
    if (!parsed || typeof parsed !== 'object') return null
    return normalizeMediaPrefs(parsed)
  } catch {
    return null
  }
}

function writeMirrorToStorage(prefs: MediaPrefsDTO): void {
  if (typeof localStorage === 'undefined') return
  try {
    localStorage.setItem(MEDIA_PREFS_STORAGE_KEY, JSON.stringify(prefs))
  } catch {
    // 忽略隐私模式或配额受限
  }
}

export function readCachedMediaPrefs(): MediaPrefsDTO {
  if (cachedPrefs) return cachedPrefs
  const mirror = readMirrorFromStorage()
  if (mirror) {
    cachedPrefs = mirror
    return mirror
  }
  return { ...DEFAULT_MEDIA_PREFS }
}

/** 从后端懒加载播放器偏好，若处于离线/Mock 返回空对象时自动降级本地镜像与默认值。 */
export async function loadMediaPrefs(force = false): Promise<MediaPrefsDTO> {
  if (!force && cachedPrefs) {
    return cachedPrefs
  }
  if (!force && inflightLoad) {
    return inflightLoad
  }
  inflightLoad = (async () => {
    try {
      const res = await p5Api.getMediaPrefs()
      if (res && typeof res.playback_rate === 'number') {
        const norm = normalizeMediaPrefs(res)
        cachedPrefs = norm
        writeMirrorToStorage(norm)
        return norm
      }
    } catch {
      // 网络失败或离线时平稳降级
    }
    const fallback = readMirrorFromStorage() ?? { ...DEFAULT_MEDIA_PREFS }
    cachedPrefs = fallback
    return fallback
  })().finally(() => {
    inflightLoad = null
  })
  return inflightLoad
}

/** 合并并持久化媒体偏好（同时即时刷新本地缓存与后端存储）。 */
export async function saveMediaPrefs(patch: Partial<MediaPrefsDTO>): Promise<MediaPrefsDTO> {
  const base = readCachedMediaPrefs()
  const merged = normalizeMediaPrefs({
    ...base,
    ...patch
  })
  cachedPrefs = merged
  writeMirrorToStorage(merged)
  try {
    const res = await p5Api.saveMediaPrefs(merged)
    if (res && typeof res.playback_rate === 'number') {
      const confirmed = normalizeMediaPrefs(res)
      cachedPrefs = confirmed
      writeMirrorToStorage(confirmed)
      return confirmed
    }
  } catch {
    // 保留本地镜像兜底
  }
  return merged
}

/** 自然文件名比较器，使 E02/第2集 排在 E10/第10集 之前。 */
export function compareNaturalName(a: string, b: string): number {
  if (a === b) return 0
  if (naturalCollator) {
    const cmp = naturalCollator.compare(a, b)
    if (cmp !== 0) return cmp
  }
  return a < b ? -1 : 1
}

export function fileExtensionLower(name: string): string {
  const clean = (name || '').trim()
  const idx = clean.lastIndexOf('.')
  if (idx <= 0 || idx === clean.length - 1) return ''
  return clean.slice(idx).toLowerCase()
}

export function getEntryMediaKind(entry: DriveFileEntryDTO): 'video' | 'audio' | 'other' {
  if (!entry || entry.is_dir) return 'other'
  const ext = fileExtensionLower(entry.name)
  if (MEDIA_AUDIO_EXTS.has(ext) || entry.category === 'audio') return 'audio'
  if (MEDIA_VIDEO_EXTS.has(ext) || entry.category === 'video') return 'video'
  return 'other'
}

export function isAlbumImageEntry(entry: DriveFileEntryDTO): boolean {
  if (!entry || entry.is_dir) return false
  const ext = fileExtensionLower(entry.name)
  if (ext === '.svg') return false
  return ALBUM_IMAGE_EXTS.has(ext) || entry.category === 'image'
}

/** 从同目录条目中筛选同类型（视频或音频）剧集并按自然文件名排序。 */
export function collectSiblingEpisodes(
  entries: DriveFileEntryDTO[],
  current: DriveFileEntryDTO
): DriveFileEntryDTO[] {
  const targetKind = getEntryMediaKind(current)
  if (targetKind === 'other') return [current]
  const seen = new Set<string>()
  const list: DriveFileEntryDTO[] = []
  for (const item of entries) {
    if (!item || item.is_dir) continue
    if (getEntryMediaKind(item) !== targetKind) continue
    if (seen.has(item.path)) continue
    seen.add(item.path)
    list.push(item)
  }
  if (!seen.has(current.path)) {
    list.push(current)
  }
  list.sort((a, b) => compareNaturalName(a.name, b.name))
  return list
}

export function collectSiblingImages(
  entries: DriveFileEntryDTO[],
  current: DriveFileEntryDTO
): DriveFileEntryDTO[] {
  const list: DriveFileEntryDTO[] = []
  const seen = new Set<string>()
  for (const item of entries) {
    if (!item || !isAlbumImageEntry(item) || seen.has(item.path)) continue
    seen.add(item.path)
    list.push(item)
  }
  if (isAlbumImageEntry(current) && !seen.has(current.path)) {
    list.push(current)
  }
  list.sort((a, b) => compareNaturalName(a.name, b.name))
  return list
}
