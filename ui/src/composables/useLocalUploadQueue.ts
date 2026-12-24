import { computed, markRaw, reactive, ref } from 'vue'
import {
  api,
  APIError,
  type BrowserMediaCategory,
  type ConflictPolicy,
  type DriveEntityDTO,
  type DriveFileEntryDTO
} from '../api/client'
import { normalizeRelPath, parentRelPath } from './useWorkspaceNavigation'

export type LocalUploadTaskStatus =
  | 'scanning'
  | 'uploading'
  | 'paused'
  | 'done'
  | 'partial_failed'
  | 'failed'
  | 'cancelled'

export type LocalUploadFileStatus =
  | 'pending'
  | 'uploading'
  | 'done'
  | 'skipped'
  | 'failed'
  | 'cancelled'

export interface LocalUploadFileRecord {
  id: string
  relPath: string
  relDir: string
  name: string
  size: number
  loadedBytes: number
  status: LocalUploadFileStatus
  errMsg: string
  file?: File
}

export interface LocalUploadTask {
  id: string
  kind: 'folder' | 'files'
  sourceName: string
  sourceRoots: string[]
  driveId: string
  driveName: string
  targetDir: string
  syncingDirPaths: string[]
  allDirPaths: string[]
  emptyDirPaths: string[]
  createdDirPaths: string[]
  failedDirPaths: string[]
  status: LocalUploadTaskStatus
  stageText: string
  createdAt: number
  updatedAt: number
  finishedAt: number
  totalDirs: number
  createdDirs: number
  emptyDirs: number
  totalFiles: number
  doneFiles: number
  skippedFiles: number
  failedFiles: number
  totalBytes: number
  doneBytes: number
  speedBps: number
  etaSec: number
  currentFile: string
  dirPreview: string[]
  files: LocalUploadFileRecord[]
  errMsg: string
}

export interface CapturedDropPayload {
  rootEntries: FileSystemEntry[]
  fallbackFiles: File[]
  sourceRoots: string[]
  hasDirectory: boolean
  summaryName: string
  totalKnownBytes: number
}

export interface EntrySyncBadge {
  kind: 'scanning' | 'syncing' | 'failed'
  label: string
  percent?: number
  taskId: string
}

export interface PendingUploadConflict {
  taskId: string
  taskName: string
  conflictPath: string
  suggestedName: string
  applyAll: boolean
}

type DirtyListener = (driveId: string, affectedDirs: string[]) => void
type NotifyListener = (tone: 'info' | 'success' | 'warn' | 'error', msg: string) => void

interface SpeedSampleBucket {
  idx: number
  bytes: number
}

interface TaskControllerRuntime {
  paused: boolean
  cancelled: boolean
  scanCompleted: boolean
  uploadRunning: boolean
  rememberedPolicy: ConflictPolicy | null
  abortControllers: Set<AbortController>
  resumeWaiters: Array<() => void>
  speedStartedAt: number
  buckets: SpeedSampleBucket[]
  lastDirtyEmitAt: number
  lastScanFlushAt: number
  lastProgressFlushAt: number
  initialKnownBytes: number
  initialKnownFiles: number
  initialKnownDirs: number
  allDirSet: Set<string>
  createdDirSet: Set<string>
  emptyDirSet: Set<string>
  failedDirSet: Set<string>
  dirPreviewSet: Set<string>
}

const ROCKPAN_INTERNAL_DRAG_MIME = 'application/x-rockpan-entries'
const MAX_DIR_PREVIEW = 100
const MAX_SCAN_DEPTH = 64
const UPLOAD_CONCURRENCY = 2
const SCAN_YIELD_EVERY = 40
const SCAN_FLUSH_MS = 100
const PROGRESS_FLUSH_MS = 120
const DIRTY_REFRESH_THROTTLE_MS = 4000
const SPEED_WINDOW_MS = 5000
const SPEED_BUCKET_MS = 250
const SPEED_BUCKET_COUNT = SPEED_WINDOW_MS / SPEED_BUCKET_MS

const tasks = ref<LocalUploadTask[]>([])
const pendingConflict = ref<PendingUploadConflict | null>(null)
let conflictQueue: Array<{
  item: PendingUploadConflict
  resolve: (res: { action: ConflictPolicy | 'cancel'; applyAll: boolean }) => void
}> = []
let activeConflictResolver:
  | ((res: { action: ConflictPolicy | 'cancel'; applyAll: boolean }) => void)
  | null = null

const runtimes = new Map<string, TaskControllerRuntime>()
const dirtyListeners = new Set<DirtyListener>()
const notifyListeners = new Set<NotifyListener>()
let taskSeq = 0
let fileSeq = 0

function makeTaskId(): string {
  taskSeq += 1
  return `lu-${Date.now().toString(36)}-${taskSeq}`
}

function makeFileId(): string {
  fileSeq += 1
  return `lf-${fileSeq}`
}

/**
 * 判断拖拽事件是否来自操作系统本地文件或文件夹（排除应用内条目拖拽）。
 */
export function hasLocalFileDrag(ev: DragEvent): boolean {
  const types = Array.from(ev.dataTransfer?.types || [])
  return types.includes('Files') && !types.includes(ROCKPAN_INTERNAL_DRAG_MIME)
}

/**
 * 计算本地上传任务整体百分比进度，涵盖字节、0 字节文件与纯空目录树场景。
 */
export function computeLocalUploadPercent(task: LocalUploadTask): number {
  if (task.status === 'done') return 100
  if (task.status === 'scanning') return 0

  const allFilesSettled =
    task.totalFiles > 0 &&
    task.doneFiles + task.skippedFiles === task.totalFiles &&
    task.failedFiles === 0 &&
    task.failedDirPaths.length === 0

  if (task.totalBytes > 0) {
    if (allFilesSettled) return 100
    return Math.min(99, Math.max(0, Math.round((task.doneBytes / task.totalBytes) * 100)))
  }
  if (task.totalFiles > 0) {
    if (allFilesSettled) return 100
    return Math.min(99, Math.max(0, Math.round(((task.doneFiles + task.skippedFiles) / task.totalFiles) * 100)))
  }
  if (task.totalDirs > 0) {
    if (task.createdDirs >= task.totalDirs && task.failedDirPaths.length === 0) return 99
    return Math.min(99, Math.max(0, Math.round((task.createdDirs / task.totalDirs) * 100)))
  }
  return 0
}

function isSensitiveLocalFileName(name: string): boolean {
  const lower = (name || '').trim().toLowerCase()
  if (!lower) return false
  if (lower === 'rockpan.db' || lower.startsWith('rockpan.db-') || lower.startsWith('rockpan.db.')) {
    return true
  }
  if (lower === 'vault.key' || lower === '.rockpan-machine.key') {
    return true
  }
  if (lower.startsWith('vault') && lower.endsWith('.key')) {
    return true
  }
  return false
}

function joinRel(baseDir: string, leaf: string): string {
  const cleanBase = normalizeRelPath(baseDir)
  const cleanLeaf = leaf.replace(/^[\\/]+|[\\/]+$/g, '')
  if (!cleanLeaf) return cleanBase
  return cleanBase === '/' ? `/${cleanLeaf}` : `${cleanBase}/${cleanLeaf}`
}

function splitDirAndLeaf(relPath: string): { parent: string; name: string } {
  const norm = normalizeRelPath(relPath)
  const segs = norm.split('/').filter(Boolean)
  if (segs.length === 0) return { parent: '/', name: '' }
  const name = segs[segs.length - 1]
  const parent = segs.length > 1 ? `/${segs.slice(0, -1).join('/')}` : '/'
  return { parent, name }
}

function isSameOrDescendantPath(candidate: string, ancestor: string): boolean {
  const normCand = normalizeRelPath(candidate)
  const normAnc = normalizeRelPath(ancestor)
  if (normAnc === '/') return true
  return normCand === normAnc || normCand.startsWith(`${normAnc}/`)
}

function inferCategoryFromName(name: string, isDir: boolean): BrowserMediaCategory {
  if (isDir) return 'folder'
  const dot = name.lastIndexOf('.')
  const ext = dot >= 0 ? name.slice(dot).toLowerCase() : ''
  if (['.mp4', '.mkv', '.avi', '.mov', '.wmv', '.flv', '.webm', '.ts', '.m2ts', '.m4v'].includes(ext)) return 'video'
  if (['.mp3', '.flac', '.wav', '.aac', '.ogg', '.m4a', '.opus', '.wma', '.ape'].includes(ext)) return 'audio'
  if (['.jpg', '.jpeg', '.png', '.gif', '.webp', '.bmp', '.svg', '.heic', '.avif'].includes(ext)) return 'image'
  if (['.pdf', '.doc', '.docx', '.xls', '.xlsx', '.ppt', '.pptx', '.txt', '.md', '.csv', '.json'].includes(ext)) return 'doc'
  if (['.zip', '.rar', '.7z', '.tar', '.gz', '.bz2', '.xz', '.iso'].includes(ext)) return 'archive'
  return 'other'
}

function emitNotify(tone: 'info' | 'success' | 'warn' | 'error', msg: string) {
  for (const fn of notifyListeners) {
    try {
      fn(tone, msg)
    } catch {
      // ignore
    }
  }
}

function emitDriveDirDirty(driveId: string, affectedDirs: string[]) {
  const unique = Array.from(new Set(affectedDirs.map((d) => normalizeRelPath(d))))
  if (!driveId || unique.length === 0) return
  for (const fn of dirtyListeners) {
    try {
      fn(driveId, unique)
    } catch {
      // ignore
    }
  }
}

function createRuntime(opts?: {
  initialKnownBytes?: number
  initialKnownFiles?: number
  initialKnownDirs?: number
}): TaskControllerRuntime {
  return {
    paused: false,
    cancelled: false,
    scanCompleted: false,
    uploadRunning: false,
    rememberedPolicy: null,
    abortControllers: new Set(),
    resumeWaiters: [],
    speedStartedAt: 0,
    buckets: Array.from({ length: SPEED_BUCKET_COUNT }, () => ({ idx: 0, bytes: 0 })),
    lastDirtyEmitAt: 0,
    lastScanFlushAt: 0,
    lastProgressFlushAt: 0,
    initialKnownBytes: Math.max(0, opts?.initialKnownBytes ?? 0),
    initialKnownFiles: Math.max(0, opts?.initialKnownFiles ?? 0),
    initialKnownDirs: Math.max(0, opts?.initialKnownDirs ?? 0),
    allDirSet: new Set(),
    createdDirSet: new Set(),
    emptyDirSet: new Set(),
    failedDirSet: new Set(),
    dirPreviewSet: new Set()
  }
}

function wakeResumeWaiters(rt: TaskControllerRuntime) {
  if (rt.resumeWaiters.length === 0) return
  const waiters = rt.resumeWaiters.splice(0, rt.resumeWaiters.length)
  for (const w of waiters) {
    w()
  }
}

function waitIfPaused(rt: TaskControllerRuntime): Promise<void> {
  if (!rt.paused || rt.cancelled) return Promise.resolve()
  return new Promise((resolve) => {
    rt.resumeWaiters.push(resolve)
  })
}

function addAllDir(task: LocalUploadTask, rt: TaskControllerRuntime, absDir: string) {
  if (rt.allDirSet.has(absDir)) return
  rt.allDirSet.add(absDir)
  task.allDirPaths.push(absDir)
}

function addEmptyDir(task: LocalUploadTask, rt: TaskControllerRuntime, absDir: string) {
  if (rt.emptyDirSet.has(absDir)) return
  rt.emptyDirSet.add(absDir)
  task.emptyDirPaths.push(absDir)
  task.emptyDirs = task.emptyDirPaths.length
}

function addCreatedDir(task: LocalUploadTask, rt: TaskControllerRuntime, absDir: string) {
  if (!rt.createdDirSet.has(absDir)) {
    rt.createdDirSet.add(absDir)
    task.createdDirPaths.push(absDir)
    task.createdDirs = task.createdDirPaths.length
  }
  if (rt.failedDirSet.has(absDir)) {
    rt.failedDirSet.delete(absDir)
    task.failedDirPaths = task.failedDirPaths.filter((p) => p !== absDir)
  }
}

function addFailedDir(task: LocalUploadTask, rt: TaskControllerRuntime, absDir: string) {
  if (rt.failedDirSet.has(absDir)) return
  rt.failedDirSet.add(absDir)
  task.failedDirPaths.push(absDir)
}

function markDirAncestorsCreated(task: LocalUploadTask, rt: TaskControllerRuntime, dirAbs: string) {
  const normTarget = normalizeRelPath(task.targetDir)
  let cur = normalizeRelPath(dirAbs)
  while (cur && cur !== normTarget) {
    if (rt.allDirSet.has(cur) || task.syncingDirPaths.includes(cur)) {
      addCreatedDir(task, rt, cur)
    }
    const parent = parentRelPath(cur)
    if (parent === cur) break
    cur = parent
  }
}

function recordSpeedBytes(rt: TaskControllerRuntime, delta: number) {
  if (delta <= 0) return
  const now = Date.now()
  if (rt.speedStartedAt === 0) rt.speedStartedAt = now
  const idx = Math.floor(now / SPEED_BUCKET_MS)
  const slot = idx % SPEED_BUCKET_COUNT
  if (rt.buckets[slot].idx === idx) {
    rt.buckets[slot].bytes += delta
  } else {
    rt.buckets[slot] = { idx, bytes: delta }
  }
}

function computeSpeedBps(rt: TaskControllerRuntime): number {
  if (rt.speedStartedAt === 0) return 0
  const now = Date.now()
  const curIdx = Math.floor(now / SPEED_BUCKET_MS)
  const minIdx = curIdx - SPEED_BUCKET_COUNT
  let sum = 0
  for (const b of rt.buckets) {
    if (b.idx > minIdx && b.idx <= curIdx && b.bytes > 0) {
      sum += b.bytes
    }
  }
  if (sum <= 0) return 0
  const elapsedMs = Math.max(SPEED_BUCKET_MS, Math.min(SPEED_WINDOW_MS, now - rt.speedStartedAt))
  return Math.round((sum * 1000) / elapsedMs)
}

function resetSpeedWindow(rt: TaskControllerRuntime) {
  rt.speedStartedAt = 0
  for (let i = 0; i < rt.buckets.length; i++) {
    rt.buckets[i] = { idx: 0, bytes: 0 }
  }
}

function updateTaskAggregateStats(task: LocalUploadTask, rt?: TaskControllerRuntime) {
  let doneFiles = 0
  let skippedFiles = 0
  let failedFiles = 0
  let doneBytes = 0
  let totalBytes = 0
  let uploadingName = ''

  for (const f of task.files) {
    totalBytes += Math.max(0, f.size)
    if (f.status === 'done' || f.status === 'skipped') {
      doneBytes += Math.max(0, f.size)
      if (f.status === 'done') doneFiles += 1
      else skippedFiles += 1
    } else if (f.status === 'uploading') {
      doneBytes += Math.max(0, Math.min(f.size, f.loadedBytes))
      if (!uploadingName) uploadingName = f.relPath
    } else if (f.status === 'failed') {
      failedFiles += 1
    }
  }

  task.doneFiles = doneFiles
  task.skippedFiles = skippedFiles
  task.failedFiles = failedFiles
  if (rt?.scanCompleted) {
    task.totalFiles = task.files.length
    task.totalBytes = totalBytes
  } else if (rt) {
    task.totalFiles = Math.max(rt.initialKnownFiles, task.files.length)
    task.totalBytes = Math.max(rt.initialKnownBytes, totalBytes)
  } else if (totalBytes > task.totalBytes) {
    task.totalBytes = totalBytes
  }
  task.doneBytes = Math.min(Math.max(doneBytes, 0), Math.max(task.totalBytes, doneBytes))
  if (uploadingName && task.status === 'uploading') {
    task.currentFile = uploadingName
  }
  if (rt && task.status === 'uploading') {
    const spd = computeSpeedBps(rt)
    task.speedBps = spd
    const remain = Math.max(0, task.totalBytes - task.doneBytes)
    task.etaSec = spd > 0 && remain > 0 ? Math.ceil(remain / spd) : 0
  } else {
    task.speedBps = 0
    task.etaSec = 0
  }
  task.updatedAt = Math.floor(Date.now() / 1000)
}

function pumpConflictQueue() {
  if (pendingConflict.value || conflictQueue.length === 0) return
  const next = conflictQueue.shift()!
  activeConflictResolver = next.resolve
  pendingConflict.value = next.item
}

function askConflictDecision(
  task: LocalUploadTask,
  conflictPath: string,
  suggestedName: string
): Promise<{ action: ConflictPolicy | 'cancel'; applyAll: boolean }> {
  return new Promise((resolve) => {
    conflictQueue.push({
      item: {
        taskId: task.id,
        taskName: task.sourceName,
        conflictPath,
        suggestedName,
        applyAll: false
      },
      resolve
    })
    pumpConflictQueue()
  })
}

function resolvePendingConflict(action: ConflictPolicy | 'cancel', applyAll = false) {
  const resolver = activeConflictResolver
  activeConflictResolver = null
  pendingConflict.value = null
  resolver?.({ action, applyAll })
  pumpConflictQueue()
}

function cancelQueuedConflictsForTask(taskId: string) {
  const keep: typeof conflictQueue = []
  const toCancel: typeof conflictQueue = []
  for (const entry of conflictQueue) {
    if (entry.item.taskId === taskId) {
      toCancel.push(entry)
    } else {
      keep.push(entry)
    }
  }
  conflictQueue = keep
  for (const entry of toCancel) {
    entry.resolve({ action: 'cancel', applyAll: false })
  }
  if (pendingConflict.value?.taskId === taskId) {
    resolvePendingConflict('cancel', false)
  }
}

function readAllDirectoryEntries(reader: FileSystemDirectoryReader): Promise<FileSystemEntry[]> {
  return new Promise((resolve, reject) => {
    const out: FileSystemEntry[] = []
    const step = () => {
      reader.readEntries(
        (batch) => {
          if (!batch || batch.length === 0) {
            resolve(out)
            return
          }
          out.push(...batch)
          step()
        },
        (err) => reject(err)
      )
    }
    step()
  })
}

function readEntryFile(entry: FileSystemFileEntry): Promise<File> {
  return new Promise((resolve, reject) => {
    entry.file(resolve, reject)
  })
}

function yieldMainThread(): Promise<void> {
  return new Promise((resolve) => window.setTimeout(resolve, 0))
}

function isFatalDriveError(err: unknown): boolean {
  if (!(err instanceof APIError)) return false
  if (err.status === 401 || err.status === 423 || err.status === 507) return true
  if (err.status === 403 && /只读|临时分享|锁定|禁止上传/.test(err.message)) return true
  return false
}

/**
 * 必须在 drop 事件处理器任何 await 之前同步调用，避免浏览器回收 DataTransferItemList。
 */
export function captureDroppedItems(dt: DataTransfer | null): CapturedDropPayload | null {
  if (!dt) return null
  const rootEntries: FileSystemEntry[] = []
  const fallbackFiles: File[] = []
  const sourceRoots: string[] = []
  let hasDirectory = false
  let totalKnownBytes = 0

  const items = Array.from(dt.items || [])
  if (items.length > 0 && typeof items[0].webkitGetAsEntry === 'function') {
    for (const item of items) {
      if (item.kind !== 'file') continue
      let fsEntry: FileSystemEntry | null = null
      try {
        fsEntry = item.webkitGetAsEntry()
      } catch {
        fsEntry = null
      }
      if (fsEntry) {
        rootEntries.push(fsEntry)
        sourceRoots.push(fsEntry.name)
        if (fsEntry.isDirectory) {
          hasDirectory = true
        } else {
          const maybeFile = item.getAsFile()
          if (maybeFile && maybeFile.size > 0) {
            totalKnownBytes += maybeFile.size
          }
        }
      } else {
        const f = item.getAsFile()
        if (f) {
          fallbackFiles.push(f)
          sourceRoots.push(f.name)
          totalKnownBytes += Math.max(0, f.size)
        }
      }
    }
  } else {
    for (const f of Array.from(dt.files || [])) {
      fallbackFiles.push(f)
      sourceRoots.push(f.name)
      totalKnownBytes += Math.max(0, f.size)
    }
  }

  if (rootEntries.length === 0 && fallbackFiles.length === 0) {
    return null
  }

  const summaryName =
    sourceRoots.length === 1
      ? sourceRoots[0]
      : `${sourceRoots[0]} 等 ${sourceRoots.length} 项`

  return {
    rootEntries,
    fallbackFiles,
    sourceRoots,
    hasDirectory,
    summaryName,
    totalKnownBytes
  }
}

function capturePickedFiles(files: File[]): CapturedDropPayload | null {
  if (!files.length) return null
  const sourceRoots = files.map((f) => f.name)
  const totalKnownBytes = files.reduce((acc, f) => acc + Math.max(0, f.size), 0)
  return {
    rootEntries: [],
    fallbackFiles: files,
    sourceRoots,
    hasDirectory: false,
    summaryName:
      sourceRoots.length === 1 ? sourceRoots[0] : `${sourceRoots[0]} 等 ${sourceRoots.length} 个文件`,
    totalKnownBytes
  }
}

function checkDriveWritable(drive: DriveEntityDTO): string {
  if (drive.is_temp_share) {
    return '临时分享挂载仅支持只读浏览，无法上传文件或文件夹'
  }
  if (drive.permissions?.read_only_reason) {
    return drive.permissions.read_only_reason
  }
  if (drive.read_only) {
    return '当前网盘已启用只读模式，请在网盘设置关闭后再上传'
  }
  if (drive.permissions && drive.permissions.can_upload === false && drive.permissions.can_mkdir === false) {
    return '当前网盘不支持上传或新建文件夹'
  }
  return ''
}

function maybeEmitThrottledDirty(task: LocalUploadTask, rt: TaskControllerRuntime, dirs: string[], force = false) {
  const now = Date.now()
  if (!force && now - rt.lastDirtyEmitAt < DIRTY_REFRESH_THROTTLE_MS) {
    return
  }
  rt.lastDirtyEmitAt = now
  emitDriveDirDirty(task.driveId, dirs)
}

function affectedDirsForTask(task: LocalUploadTask): string[] {
  return [task.targetDir, ...task.syncingDirPaths, ...task.allDirPaths]
}

async function ensureSingleDir(
  task: LocalUploadTask,
  rt: TaskControllerRuntime,
  absDirPath: string
): Promise<'created' | 'exists' | 'failed'> {
  if (rt.createdDirSet.has(absDirPath)) {
    return 'exists'
  }
  const { parent, name } = splitDirAndLeaf(absDirPath)
  if (!name) return 'exists'
  try {
    const res = await api.driveMkdir(task.driveId, parent, name, {
      recursive: true,
      ensureExisting: true
    })
    markDirAncestorsCreated(task, rt, absDirPath)
    addCreatedDir(task, rt, absDirPath)
    return res.already_exists ? 'exists' : 'created'
  } catch (err) {
    addFailedDir(task, rt, absDirPath)
    if (!task.errMsg) {
      task.errMsg = err instanceof Error ? err.message : `创建目录「${absDirPath}」失败`
    }
    return 'failed'
  }
}

async function runScanPhase(
  task: LocalUploadTask,
  rt: TaskControllerRuntime,
  captured: CapturedDropPayload
) {
  let processed = 0
  let scannedBytes = 0

  const syncScanTotals = () => {
    task.totalFiles = Math.max(rt.initialKnownFiles, task.files.length)
    task.totalDirs = Math.max(rt.initialKnownDirs, task.allDirPaths.length)
    task.totalBytes = Math.max(rt.initialKnownBytes, scannedBytes)
  }

  const flushScanStats = (force = false) => {
    const now = Date.now()
    if (!force && now - rt.lastScanFlushAt < SCAN_FLUSH_MS) return
    rt.lastScanFlushAt = now
    syncScanTotals()
    task.updatedAt = Math.floor(now / 1000)
  }

  const pushDirPreview = (relDirDisplay: string) => {
    if (task.dirPreview.length < MAX_DIR_PREVIEW && !rt.dirPreviewSet.has(relDirDisplay)) {
      rt.dirPreviewSet.add(relDirDisplay)
      task.dirPreview.push(relDirDisplay)
    }
  }

  const walkEntry = async (
    entry: FileSystemEntry,
    parentRelDisplay: string,
    targetParentAbs: string,
    depth: number
  ) => {
    if (rt.cancelled) return
    if (rt.paused) {
      flushScanStats(true)
      await waitIfPaused(rt)
      if (rt.cancelled) return
    }

    processed += 1
    if (processed % SCAN_YIELD_EVERY === 0) {
      flushScanStats(true)
      await yieldMainThread()
      if (rt.cancelled) return
      if (rt.paused) {
        await waitIfPaused(rt)
        if (rt.cancelled) return
      }
    }

    if (entry.isFile) {
      if (isSensitiveLocalFileName(entry.name)) return
      const relDisplay = parentRelDisplay ? `${parentRelDisplay}/${entry.name}` : entry.name
      task.currentFile = relDisplay
      try {
        const file = await readEntryFile(entry as FileSystemFileEntry)
        if (rt.cancelled) return
        const fSize = Math.max(0, file.size)
        task.files.push({
          id: makeFileId(),
          relPath: relDisplay,
          relDir: targetParentAbs,
          name: entry.name,
          size: fSize,
          loadedBytes: 0,
          status: 'pending',
          errMsg: '',
          file: markRaw(file)
        })
        scannedBytes += fSize
      } catch (err) {
        const msg = err instanceof Error ? err.message : '读取本地文件失败（可能无权限或已被移动）'
        task.files.push({
          id: makeFileId(),
          relPath: relDisplay,
          relDir: targetParentAbs,
          name: entry.name,
          size: 0,
          loadedBytes: 0,
          status: 'failed',
          errMsg: msg
        })
        task.failedFiles += 1
        if (!task.errMsg) task.errMsg = msg
      }
      flushScanStats(false)
      return
    }

    if (entry.isDirectory) {
      const dirAbs = joinRel(targetParentAbs, entry.name)
      const relDisplay = parentRelDisplay ? `${parentRelDisplay}/${entry.name}` : entry.name
      addAllDir(task, rt, dirAbs)
      pushDirPreview(relDisplay)
      task.currentFile = `扫描目录：${relDisplay}`
      flushScanStats(false)

      if (depth >= MAX_SCAN_DEPTH) {
        const msg = `目录「${relDisplay}」嵌套层级超过 ${MAX_SCAN_DEPTH} 层上限`
        addFailedDir(task, rt, dirAbs)
        if (!task.errMsg) task.errMsg = msg
        return
      }

      let children: FileSystemEntry[] = []
      try {
        children = await readAllDirectoryEntries((entry as FileSystemDirectoryEntry).createReader())
      } catch (err) {
        const msg = err instanceof Error ? err.message : `读取目录「${relDisplay}」失败`
        addFailedDir(task, rt, dirAbs)
        if (!task.errMsg) task.errMsg = msg
        return
      }

      if (rt.cancelled) return

      const visibleChildren = children.filter(
        (c) => c.isDirectory || !isSensitiveLocalFileName(c.name)
      )
      if (visibleChildren.length === 0) {
        addEmptyDir(task, rt, dirAbs)
        return
      }

      for (const ch of visibleChildren) {
        await walkEntry(ch, relDisplay, dirAbs, depth + 1)
        if (rt.cancelled) return
      }
    }
  }

  for (const rootEntry of captured.rootEntries) {
    await walkEntry(rootEntry, '', task.targetDir, 0)
    if (rt.cancelled) break
  }

  for (const f of captured.fallbackFiles) {
    if (rt.cancelled) break
    if (rt.paused) {
      flushScanStats(true)
      await waitIfPaused(rt)
      if (rt.cancelled) break
    }
    if (isSensitiveLocalFileName(f.name)) continue
    const fSize = Math.max(0, f.size)
    task.files.push({
      id: makeFileId(),
      relPath: f.name,
      relDir: task.targetDir,
      name: f.name,
      size: fSize,
      loadedBytes: 0,
      status: 'pending',
      errMsg: '',
      file: markRaw(f)
    })
    scannedBytes += fSize
    task.currentFile = f.name
    flushScanStats(false)
  }

  rt.scanCompleted = true
  task.allDirPaths.sort((a, b) => a.length - b.length)
  task.emptyDirPaths.sort((a, b) => a.length - b.length)
  task.totalDirs = task.allDirPaths.length
  task.emptyDirs = task.emptyDirPaths.length
  updateTaskAggregateStats(task, rt)
}

async function runUploadPhase(task: LocalUploadTask, rt: TaskControllerRuntime) {
  if (rt.uploadRunning) return
  rt.uploadRunning = true
  try {
    if (rt.cancelled) {
      finalizeCancelled(task, rt)
      return
    }
    if (rt.paused) {
      task.status = 'paused'
      task.stageText = '已暂停'
      updateTaskAggregateStats(task, rt)
      return
    }

    task.status = 'uploading'
    resetSpeedWindow(rt)

    // 1. 纯空目录或含多层空目录：按深度升序创建全部目录
    if (task.totalFiles === 0 && task.allDirPaths.length > 0) {
      task.stageText = '正在创建云端目录结构…'
      for (const dirAbs of task.allDirPaths) {
        if (rt.cancelled) {
          finalizeCancelled(task, rt)
          return
        }
        if (rt.paused) {
          task.status = 'paused'
          task.stageText = '已暂停'
          updateTaskAggregateStats(task, rt)
          emitDriveDirDirty(task.driveId, affectedDirsForTask(task))
          return
        }
        task.currentFile = dirAbs
        await ensureSingleDir(task, rt, dirAbs)
        maybeEmitThrottledDirty(task, rt, [parentRelPath(dirAbs), dirAbs], false)
      }
      finalizeTaskStatus(task, rt)
      return
    }

    // 2. 预建顶层源文件夹（立即带「同步中」标记通知网盘侧刷新）及空子目录
    if (task.syncingDirPaths.length > 0) {
      task.stageText = '正在准备目标目录（同步中）…'
      for (const topDir of task.syncingDirPaths) {
        if (rt.cancelled) {
          finalizeCancelled(task, rt)
          return
        }
        if (rt.paused) {
          task.status = 'paused'
          task.stageText = '已暂停'
          updateTaskAggregateStats(task, rt)
          emitDriveDirDirty(task.driveId, affectedDirsForTask(task))
          return
        }
        await ensureSingleDir(task, rt, topDir)
      }
      maybeEmitThrottledDirty(task, rt, [task.targetDir, ...task.syncingDirPaths], true)
    }

    if (task.emptyDirPaths.length > 0) {
      task.stageText = '正在创建空子目录…'
      for (const emptyDir of task.emptyDirPaths) {
        if (rt.cancelled) {
          finalizeCancelled(task, rt)
          return
        }
        if (rt.paused) {
          task.status = 'paused'
          task.stageText = '已暂停'
          updateTaskAggregateStats(task, rt)
          emitDriveDirDirty(task.driveId, affectedDirsForTask(task))
          return
        }
        task.currentFile = emptyDir
        await ensureSingleDir(task, rt, emptyDir)
      }
    }

    // 3. 并发度 = 2 上传全部待传文件（单文件 ensure_dir=1 自动补齐嵌套目录链）
    const pendingIndices: number[] = []
    for (let i = 0; i < task.files.length; i++) {
      if (task.files[i].status === 'pending' && task.files[i].file) {
        pendingIndices.push(i)
      }
    }

    if (pendingIndices.length === 0) {
      finalizeTaskStatus(task, rt)
      return
    }

    task.stageText =
      task.kind === 'folder' ? '同步中 · 正在上传文件夹内容' : '正在上传文件…'

    let cursor = 0
    let fatalStop = false

    const worker = async () => {
      while (true) {
        if (rt.cancelled || rt.paused || fatalStop) return
        const pos = cursor
        cursor += 1
        if (pos >= pendingIndices.length) return
        const rec = task.files[pendingIndices[pos]]
        if (!rec || rec.status !== 'pending' || !rec.file) continue

        const uploadFile = rec.file
        if (!uploadFile) continue
        rec.status = 'uploading'
        rec.loadedBytes = 0
        rec.errMsg = ''
        task.currentFile = rec.relPath
        updateTaskAggregateStats(task, rt)

        let prevLoaded = 0
        let policy: ConflictPolicy = rt.rememberedPolicy ?? 'ask'
        let completed = false

        while (!completed) {
          if (rt.cancelled || rt.paused || fatalStop) {
            if (rec.status === 'uploading') {
              rec.status = 'pending'
              rec.loadedBytes = 0
            }
            return
          }
          const ac = new AbortController()
          rt.abortControllers.add(ac)
          try {
            const res = await api.uploadDriveFileWithProgress(task.driveId, {
              dir: rec.relDir,
              file: uploadFile,
              onConflict: policy,
              ensureDir: true,
              signal: ac.signal,
              onProgress: (loaded) => {
                const delta = Math.max(0, loaded - prevLoaded)
                prevLoaded = loaded
                rec.loadedBytes = loaded
                recordSpeedBytes(rt, delta)
                const now = Date.now()
                if (loaded >= rec.size || now - rt.lastProgressFlushAt >= PROGRESS_FLUSH_MS) {
                  rt.lastProgressFlushAt = now
                  updateTaskAggregateStats(task, rt)
                }
              }
            })
            rt.abortControllers.delete(ac)
            rec.loadedBytes = rec.size
            rec.status = res.skipped ? 'skipped' : 'done'
            rec.errMsg = ''
            // 释放已完成的 File 句柄引用，避免大文件夹上传期间常驻过多对象
            rec.file = undefined
            completed = true
            markDirAncestorsCreated(task, rt, rec.relDir)
            updateTaskAggregateStats(task, rt)
            maybeEmitThrottledDirty(task, rt, [task.targetDir, ...task.syncingDirPaths, rec.relDir], false)
          } catch (err) {
            rt.abortControllers.delete(ac)
            if (rt.cancelled || rt.paused || (err instanceof DOMException && err.name === 'AbortError')) {
              rec.status = 'pending'
              rec.loadedBytes = 0
              return
            }
            if (err instanceof APIError && err.status === 409) {
              const conflictPath =
                typeof err.details?.conflict_path === 'string'
                  ? err.details.conflict_path
                  : joinRel(rec.relDir, rec.name)
              const suggested =
                typeof err.details?.suggested_name === 'string'
                  ? err.details.suggested_name
                  : `${rec.name} (1)`
              const choice = await askConflictDecision(task, conflictPath, suggested)
              if (choice.action === 'cancel') {
                rt.cancelled = true
                rec.status = 'cancelled'
                rec.loadedBytes = 0
                return
              }
              policy = choice.action
              if (choice.applyAll) {
                rt.rememberedPolicy = choice.action
              }
              prevLoaded = 0
              rec.loadedBytes = 0
              continue
            }
            const msg = err instanceof Error ? err.message : '上传文件失败'
            rec.status = 'failed'
            rec.loadedBytes = 0
            rec.errMsg = msg
            if (!task.errMsg) task.errMsg = msg
            completed = true
            updateTaskAggregateStats(task, rt)

            if (isFatalDriveError(err)) {
              fatalStop = true
              for (const other of task.files) {
                if (other.status === 'pending') {
                  other.status = 'failed'
                  other.errMsg = msg
                }
              }
              updateTaskAggregateStats(task, rt)
              return
            }
          }
        }
      }
    }

    const count = Math.min(UPLOAD_CONCURRENCY, pendingIndices.length)
    await Promise.all(Array.from({ length: count }, () => worker()))

    if (rt.cancelled) {
      finalizeCancelled(task, rt)
      return
    }
    if (rt.paused) {
      task.status = 'paused'
      task.stageText = '已暂停'
      updateTaskAggregateStats(task, rt)
      emitDriveDirDirty(task.driveId, affectedDirsForTask(task))
      return
    }
    finalizeTaskStatus(task, rt)
  } finally {
    rt.uploadRunning = false
  }
}

function finalizeCancelled(task: LocalUploadTask, rt: TaskControllerRuntime) {
  for (const f of task.files) {
    if (f.status === 'pending' || f.status === 'uploading') {
      f.status = 'cancelled'
      f.loadedBytes = 0
      f.file = undefined
    }
  }
  task.status = 'cancelled'
  task.stageText = '已取消上传'
  task.finishedAt = Math.floor(Date.now() / 1000)
  task.currentFile = ''
  updateTaskAggregateStats(task, rt)
  emitDriveDirDirty(task.driveId, affectedDirsForTask(task))
  emitNotify('info', `已取消上传「${task.sourceName}」`)
}

function finalizeTaskStatus(task: LocalUploadTask, rt: TaskControllerRuntime) {
  updateTaskAggregateStats(task, rt)
  task.finishedAt = Math.floor(Date.now() / 1000)
  task.currentFile = ''

  const hasFailures = task.failedFiles > 0 || task.failedDirPaths.length > 0
  const hasSuccess = task.doneFiles > 0 || task.skippedFiles > 0 || task.createdDirs > 0

  if (task.totalFiles === 0 && task.totalDirs === 0) {
    task.status = 'failed'
    task.stageText = '未发现可上传的文件或目录'
    if (!task.errMsg) task.errMsg = '所选内容为空或仅包含受保护的内部文件'
    emitNotify('warn', `「${task.sourceName}」未发现可上传内容`)
  } else if (!hasFailures) {
    task.status = 'done'
    task.errMsg = ''
    if (task.totalFiles === 0) {
      task.stageText = `已完成（创建 ${task.createdDirs} 个目录）`
      emitNotify('success', `已创建空目录「${task.sourceName}」（共 ${task.totalDirs} 个目录）`)
    } else {
      const parts = [`已完成 ${task.doneFiles}/${task.totalFiles} 个文件`]
      if (task.skippedFiles > 0) parts.push(`跳过 ${task.skippedFiles}`)
      if (task.totalDirs > 0) parts.push(`${task.totalDirs} 个目录`)
      task.stageText = parts.join(' · ')
      emitNotify('success', `「${task.sourceName}」上传完成（${parts.join('，')}）`)
    }
  } else if (hasSuccess) {
    task.status = 'partial_failed'
    task.stageText = `部分失败（成功 ${task.doneFiles} / 失败 ${task.failedFiles}${
      task.failedDirPaths.length > 0 ? ` / 目录失败 ${task.failedDirPaths.length}` : ''
    }）`
    emitNotify(
      'warn',
      `「${task.sourceName}」部分上传失败（成功 ${task.doneFiles}，失败 ${task.failedFiles}），可在传输列表一键重试`
    )
  } else {
    task.status = 'failed'
    task.stageText = '上传失败'
    emitNotify('error', `「${task.sourceName}」上传失败：${task.errMsg || '请检查网络与网盘权限'}`)
  }

  emitDriveDirDirty(task.driveId, affectedDirsForTask(task))
}

async function startTaskLifecycle(
  task: LocalUploadTask,
  rt: TaskControllerRuntime,
  captured?: CapturedDropPayload
) {
  if (captured) {
    await runScanPhase(task, rt, captured)
    if (rt.cancelled) {
      finalizeCancelled(task, rt)
      return
    }
  }
  await runUploadPhase(task, rt)
}

function enqueueCapturedUpload(opts: {
  drive: DriveEntityDTO
  targetDir: string
  captured: CapturedDropPayload
}): LocalUploadTask | null {
  const errReason = checkDriveWritable(opts.drive)
  if (errReason) {
    emitNotify('warn', errReason)
    return null
  }
  const cleanTarget = normalizeRelPath(opts.targetDir || '/')
  const isFolder = opts.captured.hasDirectory
  const syncingDirPaths = isFolder
    ? Array.from(
        new Set(
          opts.captured.rootEntries
            .filter((e) => e.isDirectory)
            .map((e) => joinRel(cleanTarget, e.name))
        )
      )
    : []
  const initialKnownFiles = isFolder
    ? 0
    : opts.captured.fallbackFiles.length + opts.captured.rootEntries.length

  const nowSec = Math.floor(Date.now() / 1000)
  const task = reactive<LocalUploadTask>({
    id: makeTaskId(),
    kind: isFolder ? 'folder' : 'files',
    sourceName: opts.captured.summaryName,
    sourceRoots: [...opts.captured.sourceRoots],
    driveId: opts.drive.id,
    driveName: opts.drive.name || opts.drive.driver_title || opts.drive.driver,
    targetDir: cleanTarget,
    syncingDirPaths,
    allDirPaths: [],
    emptyDirPaths: [],
    createdDirPaths: [],
    failedDirPaths: [],
    status: 'scanning',
    stageText: isFolder ? '正在扫描本地文件夹…' : '正在准备上传队列…',
    createdAt: nowSec,
    updatedAt: nowSec,
    finishedAt: 0,
    totalDirs: syncingDirPaths.length,
    createdDirs: 0,
    emptyDirs: 0,
    totalFiles: initialKnownFiles,
    doneFiles: 0,
    skippedFiles: 0,
    failedFiles: 0,
    totalBytes: opts.captured.totalKnownBytes,
    doneBytes: 0,
    speedBps: 0,
    etaSec: 0,
    currentFile: opts.captured.sourceRoots[0] || '',
    dirPreview: [],
    files: [],
    errMsg: ''
  })

  const rt = createRuntime({
    initialKnownBytes: opts.captured.totalKnownBytes,
    initialKnownFiles,
    initialKnownDirs: syncingDirPaths.length
  })
  runtimes.set(task.id, rt)
  // 0ms 同步插入队列头部，立即驱动传输列表、网盘「同步中」占位、侧栏角标与底部状态栏
  tasks.value.unshift(task)
  emitNotify('info', `已开始${isFolder ? '扫描并上传文件夹' : '上传'}「${task.sourceName}」`)

  void startTaskLifecycle(task, rt, opts.captured)
  return task
}

function enqueuePickedFiles(opts: {
  drive: DriveEntityDTO
  targetDir: string
  files: File[]
}): LocalUploadTask | null {
  const captured = capturePickedFiles(opts.files)
  if (!captured) return null
  return enqueueCapturedUpload({
    drive: opts.drive,
    targetDir: opts.targetDir,
    captured
  })
}

function pauseTask(taskId: string) {
  const task = tasks.value.find((t) => t.id === taskId)
  const rt = runtimes.get(taskId)
  if (!task || !rt) return
  if (task.status !== 'scanning' && task.status !== 'uploading') return
  rt.paused = true
  for (const ac of rt.abortControllers) {
    try {
      ac.abort()
    } catch {
      // ignore
    }
  }
  rt.abortControllers.clear()
  task.status = 'paused'
  task.stageText = '已暂停'
  updateTaskAggregateStats(task, rt)
  emitNotify('info', `已暂停「${task.sourceName}」`)
}

function resumeTask(taskId: string) {
  const task = tasks.value.find((t) => t.id === taskId)
  const rt = runtimes.get(taskId)
  if (!task || !rt) return
  if (task.status !== 'paused') return
  rt.paused = false
  rt.cancelled = false
  task.status = rt.scanCompleted ? 'uploading' : 'scanning'
  task.stageText = rt.scanCompleted ? '正在继续上传…' : '正在继续扫描…'
  wakeResumeWaiters(rt)
  if (rt.scanCompleted && !rt.uploadRunning) {
    void runUploadPhase(task, rt)
  }
}

function retryFailedTask(taskId: string) {
  const task = tasks.value.find((t) => t.id === taskId)
  if (!task) return
  if (task.status !== 'partial_failed' && task.status !== 'failed') return
  const rt = runtimes.get(taskId) ?? createRuntime()
  if (!runtimes.has(taskId)) {
    for (const d of task.allDirPaths) rt.allDirSet.add(d)
    for (const d of task.createdDirPaths) rt.createdDirSet.add(d)
    for (const d of task.emptyDirPaths) rt.emptyDirSet.add(d)
    runtimes.set(taskId, rt)
  }

  let retryable = 0
  for (const f of task.files) {
    if (f.status === 'failed' && f.file) {
      f.status = 'pending'
      f.loadedBytes = 0
      f.errMsg = ''
      retryable += 1
    }
  }
  const failedDirs = [...task.failedDirPaths]
  rt.failedDirSet.clear()
  task.failedDirPaths = []
  task.errMsg = ''
  if (retryable === 0 && failedDirs.length === 0) {
    emitNotify('warn', '没有可重试的失败项（本地文件句柄已失效，请重新拖入上传）')
    return
  }

  rt.paused = false
  rt.cancelled = false
  rt.scanCompleted = true
  task.status = 'uploading'
  task.stageText = retryable > 0 ? `正在重试 ${retryable} 个失败文件…` : `正在重试 ${failedDirs.length} 个目录…`
  updateTaskAggregateStats(task, rt)
  void (async () => {
    for (const d of failedDirs) {
      if (rt.cancelled || rt.paused) break
      await ensureSingleDir(task, rt, d)
    }
    await runUploadPhase(task, rt)
  })()
}

function cancelTask(taskId: string) {
  const task = tasks.value.find((t) => t.id === taskId)
  const rt = runtimes.get(taskId)
  if (!task) return
  if (rt) {
    rt.cancelled = true
    rt.paused = false
    wakeResumeWaiters(rt)
    for (const ac of rt.abortControllers) {
      try {
        ac.abort()
      } catch {
        // ignore
      }
    }
    rt.abortControllers.clear()
  }
  cancelQueuedConflictsForTask(taskId)
  if (task.status === 'paused' || task.status === 'partial_failed' || task.status === 'failed') {
    const useRt = rt ?? createRuntime()
    finalizeCancelled(task, useRt)
  }
}

function removeTask(taskId: string) {
  const task = tasks.value.find((t) => t.id === taskId)
  if (!task) return
  if (task.status === 'scanning' || task.status === 'uploading') {
    cancelTask(taskId)
  } else {
    cancelQueuedConflictsForTask(taskId)
  }
  runtimes.delete(taskId)
  tasks.value = tasks.value.filter((t) => t.id !== taskId)
}

function clearDoneTasks() {
  const removedIds = new Set<string>()
  tasks.value = tasks.value.filter((t) => {
    if (t.status === 'done' || t.status === 'cancelled') {
      removedIds.add(t.id)
      return false
    }
    return true
  })
  for (const id of removedIds) {
    runtimes.delete(id)
  }
}

function clearAllTasks() {
  for (const [id, rt] of runtimes.entries()) {
    rt.cancelled = true
    rt.paused = false
    wakeResumeWaiters(rt)
    for (const ac of rt.abortControllers) {
      try {
        ac.abort()
      } catch {
        // ignore
      }
    }
    rt.abortControllers.clear()
    cancelQueuedConflictsForTask(id)
  }
  conflictQueue = []
  activeConflictResolver = null
  pendingConflict.value = null
  runtimes.clear()
  tasks.value = []
}

function formatPct(done: number, total: number): number {
  if (total <= 0) return 0
  return Math.min(100, Math.round((done / total) * 100))
}

function isPathActivelySyncing(driveId: string, dirPath: string): boolean {
  if (!driveId) return false
  const norm = normalizeRelPath(dirPath)
  for (const task of tasks.value) {
    if (task.driveId !== driveId) continue
    if (task.status === 'done' || task.status === 'cancelled') continue
    if (
      task.syncingDirPaths.some((p) => isSameOrDescendantPath(p, norm) || isSameOrDescendantPath(norm, p)) ||
      task.allDirPaths.some((p) => isSameOrDescendantPath(p, norm) || isSameOrDescendantPath(norm, p))
    ) {
      return true
    }
  }
  return false
}

function getDriveSyncBadge(driveId: string): EntrySyncBadge | null {
  if (!driveId) return null
  let activeTaskCount = 0
  let scanningTask: LocalUploadTask | null = null
  let failedTask: LocalUploadTask | null = null
  let uploadingTask: LocalUploadTask | null = null

  for (const task of tasks.value) {
    if (task.driveId !== driveId) continue
    if (task.status === 'done' || task.status === 'cancelled') continue
    if (task.status === 'partial_failed' || task.status === 'failed') {
      if (!failedTask) failedTask = task
      continue
    }
    activeTaskCount += 1
    if (task.status === 'scanning' && !scanningTask) scanningTask = task
    if ((task.status === 'uploading' || task.status === 'paused') && !uploadingTask) {
      uploadingTask = task
    }
  }

  if (uploadingTask) {
    const pct = computeLocalUploadPercent(uploadingTask)
    return {
      kind: 'syncing',
      label: activeTaskCount > 1 ? `同步中 · ${activeTaskCount} 项` : `同步中 · ${pct}%`,
      percent: pct,
      taskId: uploadingTask.id
    }
  }
  if (scanningTask) {
    return {
      kind: 'scanning',
      label: activeTaskCount > 1 ? `扫描中 · ${activeTaskCount} 项` : '扫描中…',
      taskId: scanningTask.id
    }
  }
  if (failedTask) {
    return {
      kind: 'failed',
      label: '同步异常',
      taskId: failedTask.id
    }
  }
  return null
}

function computeSubtreeBadge(task: LocalUploadTask, dirAbs: string): EntrySyncBadge | null {
  const isTopSyncing = task.syncingDirPaths.includes(dirAbs)
  if (isTopSyncing) {
    if (task.status === 'partial_failed' || task.status === 'failed') {
      return {
        kind: 'failed',
        label: task.failedFiles > 0 ? `同步异常 · ${task.failedFiles} 项失败` : '同步失败',
        percent: computeLocalUploadPercent(task),
        taskId: task.id
      }
    }
    if (task.status === 'scanning') {
      return {
        kind: 'scanning',
        label: task.totalFiles > 0 ? `同步中 · 扫描 ${task.totalFiles} 项` : '同步中 · 扫描中…',
        taskId: task.id
      }
    }
    const pct = computeLocalUploadPercent(task)
    if (task.status === 'paused') {
      return {
        kind: 'syncing',
        label: `同步已暂停 · ${pct}%`,
        percent: pct,
        taskId: task.id
      }
    }
    const countLabel =
      task.totalFiles > 0
        ? `${task.doneFiles + task.skippedFiles}/${task.totalFiles} · ${pct}%`
        : `建目录 ${task.createdDirs}/${task.totalDirs}`
    return {
      kind: 'syncing',
      label: `同步中 · ${countLabel}`,
      percent: pct,
      taskId: task.id
    }
  }

  let subTotalFiles = 0
  let subDoneFiles = 0
  let subFailedFiles = 0
  let subTotalBytes = 0
  let subDoneBytes = 0
  let hasActiveFile = false

  for (const f of task.files) {
    if (!isSameOrDescendantPath(f.relDir, dirAbs)) continue
    subTotalFiles += 1
    subTotalBytes += Math.max(0, f.size)
    if (f.status === 'done' || f.status === 'skipped') {
      subDoneFiles += 1
      subDoneBytes += Math.max(0, f.size)
    } else if (f.status === 'failed') {
      subFailedFiles += 1
    } else if (f.status === 'uploading') {
      hasActiveFile = true
      subDoneBytes += Math.max(0, Math.min(f.size, f.loadedBytes))
    } else if (f.status === 'pending') {
      hasActiveFile = true
    }
  }

  const subDirsFailed = task.failedDirPaths.some((p) => isSameOrDescendantPath(p, dirAbs))
  const subDirsAll = task.allDirPaths.filter((p) => isSameOrDescendantPath(p, dirAbs))
  const subDirsCreated = subDirsAll.filter((p) => task.createdDirPaths.includes(p)).length

  if (subFailedFiles > 0 || subDirsFailed) {
    return {
      kind: 'failed',
      label: subFailedFiles > 0 ? `同步异常 · ${subFailedFiles} 项失败` : '创建目录失败',
      percent: formatPct(subDoneBytes, subTotalBytes),
      taskId: task.id
    }
  }

  if (task.status === 'scanning') {
    return {
      kind: 'scanning',
      label: subTotalFiles > 0 ? `同步中 · 扫描 ${subTotalFiles} 项` : '同步中 · 扫描中…',
      taskId: task.id
    }
  }

  if (!hasActiveFile && subTotalFiles > 0 && subDoneFiles === subTotalFiles) {
    return null
  }

  if (subTotalFiles === 0) {
    if (subDirsCreated >= subDirsAll.length && subDirsAll.length > 0) {
      return null
    }
    return {
      kind: 'syncing',
      label: `同步中 · 建目录 ${subDirsCreated}/${Math.max(1, subDirsAll.length)}`,
      percent: formatPct(subDirsCreated, Math.max(1, subDirsAll.length)),
      taskId: task.id
    }
  }

  const pct =
    subTotalBytes > 0
      ? Math.min(99, formatPct(subDoneBytes, subTotalBytes))
      : Math.min(99, formatPct(subDoneFiles, subTotalFiles))
  return {
    kind: 'syncing',
    label:
      task.status === 'paused'
        ? `同步已暂停 · ${pct}%`
        : `同步中 · ${subDoneFiles}/${subTotalFiles} · ${pct}%`,
    percent: pct,
    taskId: task.id
  }
}

function getSyncBadgesForDir(driveId: string, dirPath: string): Record<string, EntrySyncBadge> {
  const out: Record<string, EntrySyncBadge> = {}
  if (!driveId) return out
  const normDir = normalizeRelPath(dirPath)

  for (const task of tasks.value) {
    if (task.driveId !== driveId) continue
    if (task.status === 'done' || task.status === 'cancelled') continue

    const isPaused = task.status === 'paused'
    const isScanning = task.status === 'scanning'

    // 标注顶层及嵌套子目录
    const dirCandidates = new Set<string>([...task.syncingDirPaths, ...task.allDirPaths])
    for (const dAbs of dirCandidates) {
      if (parentRelPath(dAbs) !== normDir) continue
      const badge = computeSubtreeBadge(task, dAbs)
      if (!badge) continue
      const existing = out[dAbs]
      if (!existing || badge.kind === 'failed' || existing.kind !== 'failed') {
        out[dAbs] = badge
      }
    }

    // 标注当前目录下的直属文件
    for (const f of task.files) {
      if (normalizeRelPath(f.relDir) !== normDir) continue
      const fAbs = joinRel(f.relDir, f.name)
      if (f.status === 'done' || f.status === 'skipped' || f.status === 'cancelled') continue
      if (f.status === 'failed') {
        out[fAbs] = {
          kind: 'failed',
          label: '上传失败',
          taskId: task.id
        }
      } else if (f.status === 'uploading') {
        const fpct = f.size > 0 ? Math.min(99, formatPct(f.loadedBytes, f.size)) : 0
        out[fAbs] = {
          kind: 'syncing',
          label: `同步中 · ${fpct}%`,
          percent: fpct,
          taskId: task.id
        }
      } else if (isScanning || f.status === 'pending') {
        if (!out[fAbs]) {
          out[fAbs] = {
            kind: isScanning ? 'scanning' : 'syncing',
            label: isPaused ? '同步已暂停' : '同步中 · 排队',
            taskId: task.id
          }
        }
      }
    }
  }
  return out
}

function getSyntheticEntriesForDir(
  driveId: string,
  dirPath: string,
  existingPaths: Set<string>
): DriveFileEntryDTO[] {
  const synth: DriveFileEntryDTO[] = []
  if (!driveId) return synth
  const normDir = normalizeRelPath(dirPath)
  const seen = new Set<string>(existingPaths)

  for (const task of tasks.value) {
    if (task.driveId !== driveId) continue
    if (task.status === 'done' || task.status === 'cancelled') continue

    const dirCandidates = new Set<string>([...task.syncingDirPaths, ...task.allDirPaths])
    for (const dAbs of dirCandidates) {
      if (parentRelPath(dAbs) !== normDir) continue
      if (seen.has(dAbs)) continue
      seen.add(dAbs)
      const { name } = splitDirAndLeaf(dAbs)
      synth.push({
        name,
        path: dAbs,
        size: 0,
        mod_time: task.updatedAt,
        is_dir: true,
        category: 'folder',
        in_crypt_scope: false
      })
    }

    for (const f of task.files) {
      if (normalizeRelPath(f.relDir) !== normDir) continue
      if (f.status === 'done' || f.status === 'skipped' || f.status === 'cancelled') continue
      const fAbs = joinRel(f.relDir, f.name)
      if (seen.has(fAbs)) continue
      seen.add(fAbs)
      synth.push({
        name: f.name,
        path: fAbs,
        size: f.size,
        mod_time: task.updatedAt,
        is_dir: false,
        category: inferCategoryFromName(f.name, false),
        in_crypt_scope: false
      })
    }
  }
  return synth
}

function getTreeNodeSyncBadge(driveId: string, folderPath: string): EntrySyncBadge | null {
  if (!driveId) return null
  const norm = normalizeRelPath(folderPath)
  for (const task of tasks.value) {
    if (task.driveId !== driveId) continue
    if (task.status === 'done' || task.status === 'cancelled') continue
    const matches =
      task.syncingDirPaths.some((p) => isSameOrDescendantPath(p, norm)) ||
      task.allDirPaths.some((p) => isSameOrDescendantPath(p, norm))
    if (!matches) continue
    if (task.status === 'partial_failed' || task.status === 'failed') {
      return { kind: 'failed', label: '同步异常', taskId: task.id }
    }
    return {
      kind: task.status === 'scanning' ? 'scanning' : 'syncing',
      label: '同步中',
      percent: computeLocalUploadPercent(task),
      taskId: task.id
    }
  }
  return null
}

function getActiveTasksForDrive(driveId: string): LocalUploadTask[] {
  return tasks.value.filter(
    (t) => t.driveId === driveId && (t.status === 'scanning' || t.status === 'uploading' || t.status === 'paused')
  )
}

function subscribeDriveDirDirty(fn: DirtyListener): () => void {
  dirtyListeners.add(fn)
  return () => dirtyListeners.delete(fn)
}

function subscribeNotify(fn: NotifyListener): () => void {
  notifyListeners.add(fn)
  return () => notifyListeners.delete(fn)
}

const activeTasks = computed(() =>
  tasks.value.filter((t) => t.status !== 'done' && t.status !== 'cancelled')
)
const doneTasks = computed(() =>
  tasks.value.filter((t) => t.status === 'done' || t.status === 'cancelled')
)
const activeCount = computed(
  () => tasks.value.filter((t) => t.status === 'scanning' || t.status === 'uploading').length
)
const uploadingCount = computed(() => tasks.value.filter((t) => t.status === 'uploading').length)
const totalUploadBps = computed(() =>
  tasks.value
    .filter((t) => t.status === 'uploading')
    .reduce((acc, t) => acc + Math.max(0, t.speedBps), 0)
)

export function useLocalUploadQueue() {
  return {
    tasks,
    activeTasks,
    doneTasks,
    activeCount,
    uploadingCount,
    totalUploadBps,
    pendingConflict,
    hasLocalFileDrag,
    computeLocalUploadPercent,
    captureDroppedItems,
    enqueueCapturedUpload,
    enqueuePickedFiles,
    pauseTask,
    resumeTask,
    retryFailedTask,
    cancelTask,
    removeTask,
    clearDoneTasks,
    clearAllTasks,
    resolvePendingConflict,
    isPathActivelySyncing,
    getDriveSyncBadge,
    getSyncBadgesForDir,
    getSyntheticEntriesForDir,
    getTreeNodeSyncBadge,
    getActiveTasksForDrive,
    subscribeDriveDirDirty,
    subscribeNotify
  }
}
