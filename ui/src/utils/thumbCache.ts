import { api, type DriveFileEntryDTO } from '../api/client'

const MAX_THUMB_ENTRIES = 180
const MAX_FAILED_KEYS = 300
const MAX_CONCURRENT_THUMBS = 4
const MAX_THUMB_SOURCE_BYTES = 20 * 1024 * 1024

const SAFE_THUMB_EXTS = new Set(['.png', '.jpg', '.jpeg', '.gif', '.webp', '.bmp', '.avif'])

const lruMap = new Map<string, string>()
const failedSet = new Set<string>()
const inflightMap = new Map<string, Promise<string | null>>()
const pendingQueue: Array<() => void> = []
let activeWorkers = 0

function fileExtensionLower(name: string): string {
  const idx = name.lastIndexOf('.')
  if (idx <= 0 || idx === name.length - 1) return ''
  return name.slice(idx).toLowerCase()
}

export function isThumbCandidate(entry: DriveFileEntryDTO): boolean {
  if (!entry || entry.is_dir) return false
  if (entry.size <= 0 || entry.size > MAX_THUMB_SOURCE_BYTES) return false
  const ext = fileExtensionLower(entry.name)
  return SAFE_THUMB_EXTS.has(ext)
}

export function thumbCacheKey(driveId: string, entry: DriveFileEntryDTO): string {
  return `${driveId}|${entry.path}|${entry.mod_time || 0}|${entry.size || 0}`
}

export function getCachedThumbURL(driveId: string, entry: DriveFileEntryDTO): string {
  const key = thumbCacheKey(driveId, entry)
  const hit = lruMap.get(key)
  if (!hit) return ''
  // 刷新为最近访问项
  lruMap.delete(key)
  lruMap.set(key, hit)
  return hit
}

function recordCacheURL(key: string, url: string) {
  const prev = lruMap.get(key)
  if (prev && prev !== url) {
    URL.revokeObjectURL(prev)
  }
  lruMap.delete(key)
  lruMap.set(key, url)
  while (lruMap.size > MAX_THUMB_ENTRIES) {
    const oldestKey = lruMap.keys().next().value
    if (!oldestKey) break
    const oldestUrl = lruMap.get(oldestKey)
    lruMap.delete(oldestKey)
    if (oldestUrl) {
      URL.revokeObjectURL(oldestUrl)
    }
  }
}

function recordFailedKey(key: string) {
  failedSet.add(key)
  if (failedSet.size > MAX_FAILED_KEYS) {
    const first = failedSet.values().next().value
    if (first) failedSet.delete(first)
  }
}

function enqueueSlot<T>(task: () => Promise<T>): Promise<T> {
  return new Promise<T>((resolve, reject) => {
    const run = () => {
      activeWorkers += 1
      void task()
        .then(resolve, reject)
        .finally(() => {
          activeWorkers = Math.max(0, activeWorkers - 1)
          const next = pendingQueue.shift()
          if (next) next()
        })
    }
    if (activeWorkers < MAX_CONCURRENT_THUMBS) {
      run()
    } else {
      pendingQueue.push(run)
    }
  })
}

/** 按有界 LRU 缓存与最多 4 路并发队列拉取图片缩略图 Blob URL。 */
export function requestThumbURL(
  driveId: string,
  entry: DriveFileEntryDTO,
  width = 256
): Promise<string | null> {
  if (!driveId || !isThumbCandidate(entry)) {
    return Promise.resolve(null)
  }
  const key = thumbCacheKey(driveId, entry)
  const cached = getCachedThumbURL(driveId, entry)
  if (cached) {
    return Promise.resolve(cached)
  }
  if (failedSet.has(key)) {
    return Promise.resolve(null)
  }
  const existingPromise = inflightMap.get(key)
  if (existingPromise) {
    return existingPromise
  }

  const p = enqueueSlot(async () => {
    try {
      const blob = await api.fetchDriveThumbnailBlob(driveId, entry.path, width)
      const objUrl = URL.createObjectURL(blob)
      recordCacheURL(key, objUrl)
      return objUrl
    } catch {
      recordFailedKey(key)
      return null
    } finally {
      inflightMap.delete(key)
    }
  })
  inflightMap.set(key, p)
  return p
}

export function clearThumbCache() {
  for (const url of lruMap.values()) {
    URL.revokeObjectURL(url)
  }
  lruMap.clear()
  failedSet.clear()
}
