import { computed, reactive, ref, type Ref } from 'vue'
import {
  api,
  APIError,
  requestJSON,
  type ConflictPolicy,
  type DriveEntityDTO,
  type DriveFileEntryDTO,
  type MountIssueHintDTO,
  type MountItem,
  type TempShareMountItem
} from '../api/client'
import type { BrowserSelectedResult } from '../components/RpFileBrowserSheet.vue'
import type { InternalDragPayload } from '../components/RpVirtualFileList.vue'
import { rememberLastDownloadDir } from '../utils/downloadPath'
import { parentRelPath } from './useWorkspaceNavigation'

export interface CloudClipboardState {
  mode: 'copy' | 'cut'
  driveId: string
  paths: string[]
  names: string[]
  entries?: DriveFileEntryDTO[]
}

export interface DroppedUploadItem {
  relDir: string
  file: File
}

export const ROCKPAN_DRAG_MIME = 'application/x-rockpan-entries'

export function joinDriveVFSPath(mountRoot: string, relPath: string): string {
  const cleanRoot = mountRoot.replace(/\/+$/, '')
  const cleanRel = relPath.startsWith('/') ? relPath : `/${relPath}`
  if (cleanRel === '/') return cleanRoot || '/'
  return `${cleanRoot}${cleanRel}`
}

export function leafNameOf(p: string): string {
  const clean = p.replace(/\/+$/, '')
  const idx = clean.lastIndexOf('/')
  return idx >= 0 ? clean.slice(idx + 1) : clean
}

export function useFileOperations(options: {
  drives: Ref<DriveEntityDTO[]>
  mounts: Ref<MountItem[]>
  tempMounts: Ref<TempShareMountItem[]>
  activeDrive: Ref<DriveEntityDTO | null>
  currentPath: Ref<string>
  allowDelete: Ref<boolean>
  sharedClipboard?: Ref<CloudClipboardState | null>
  sharedInternalDrag?: Ref<InternalDragPayload | null>
  onReload: () => void
  onRefreshDirectory: (path: string, pushHistory?: boolean) => Promise<void>
  onTreeMutated: (driveId: string, dirPath?: string) => void
  onTransferCompleted?: (info: {
    sourceDriveId: string
    targetDriveId: string
    targetRelDir: string
    mode: 'move' | 'copy'
    asyncCloud: boolean
  }) => void
  onNotify: (tone: 'info' | 'success' | 'warn' | 'error', msg: string) => void
  onNavigateTransfers: () => void
  onCloudEnqueued?: () => void
  onInternalDragChange: (payload: InternalDragPayload | null) => void
}) {
  const clipboard = options.sharedClipboard ?? ref<CloudClipboardState | null>(null)
  const internalDrag = options.sharedInternalDrag ?? ref<InternalDragPayload | null>(null)
  const opBusy = ref(false)
  const mountBusyIds = ref<Set<string>>(new Set())

  const uploadProgress = reactive({
    active: false,
    done: 0,
    total: 0,
    currentName: ''
  })

  const conflictDialog = reactive<{
    open: boolean
    conflictPath: string
    suggestedName: string
    applyAll: boolean
  }>({
    open: false,
    conflictPath: '',
    suggestedName: '',
    applyAll: false
  })
  let conflictResolver:
    | ((res: { action: ConflictPolicy | 'cancel'; applyAll: boolean }) => void)
    | null = null

  const pickerState = reactive<{
    open: boolean
    purpose: 'download' | 'stream_play' | 'move' | 'copy_to'
    source: 'local' | 'vfs'
    initialPath: string
    title: string
    confirmLabel: string
    targetEntry: DriveFileEntryDTO | null
    targetEntries: DriveFileEntryDTO[]
  }>({
    open: false,
    purpose: 'download',
    source: 'local',
    initialPath: '',
    title: '',
    confirmLabel: '',
    targetEntry: null,
    targetEntries: []
  })

  const showMountHintSheet = ref(false)
  const mountHintDetail = ref<MountIssueHintDTO | null>(null)

  const activeCutPaths = computed(() => {
    if (
      clipboard.value &&
      clipboard.value.mode === 'cut' &&
      clipboard.value.driveId === options.activeDrive.value?.id
    ) {
      return clipboard.value.paths
    }
    return []
  })

  function isMountBusy(driveId: string): boolean {
    return mountBusyIds.value.has(driveId)
  }

  async function resolveDriveVFSRoot(drv: DriveEntityDTO): Promise<string> {
    if (drv.is_temp_share) {
      const hit = options.tempMounts.value.find((t) => t.id === drv.id)
      if (hit?.vfs_path) return hit.vfs_path
    } else {
      const hit = options.mounts.value.find((m) => m.account_id === drv.id)
      if (hit?.vfs_path) return hit.vfs_path
    }
    try {
      const mRes = await api.listMounts()
      const fresh = mRes.mounts.find((m) => m.account_id === drv.id)
      if (fresh?.vfs_path) return fresh.vfs_path
    } catch {
      // ignore and throw below
    }
    throw new Error('未能定位该网盘的内部路径，请刷新列表后重试')
  }

  async function promptConflictDecision(conflictPath: string, suggestedName: string) {
    conflictDialog.conflictPath = conflictPath
    conflictDialog.suggestedName = suggestedName
    conflictDialog.applyAll = false
    conflictDialog.open = true

    return new Promise<{ action: ConflictPolicy | 'cancel'; applyAll: boolean }>((resolve) => {
      conflictResolver = resolve
    })
  }

  function resolveConflictDialog(action: ConflictPolicy | 'cancel') {
    conflictDialog.open = false
    const resolver = conflictResolver
    conflictResolver = null
    resolver?.({ action, applyAll: conflictDialog.applyAll })
  }

  function isInternalDragEvent(ev: DragEvent): boolean {
    const types = Array.from(ev.dataTransfer?.types || [])
    return types.includes(ROCKPAN_DRAG_MIME) || internalDrag.value !== null
  }

  function parseInternalDragPayload(dt: DataTransfer | null): InternalDragPayload | null {
    if (dt) {
      const raw = dt.getData(ROCKPAN_DRAG_MIME)
      if (raw) {
        try {
          const parsed = JSON.parse(raw) as InternalDragPayload
          if (parsed && Array.isArray(parsed.paths) && parsed.paths.length > 0) {
            return parsed
          }
        } catch {
          // ignore
        }
      }
    }
    return internalDrag.value
  }

  async function resolveEntryVFSContext(
    drv: DriveEntityDTO,
    entry: DriveFileEntryDTO
  ): Promise<{ accountId: string; vfsPath: string }> {
    if (drv.is_union_pool) {
      if (!entry.source_drive_id || !entry.source_path) {
        throw new Error('未能定位合并池条目的来源网盘，请刷新目录后重试')
      }
      const srcDrv =
        options.drives.value.find((d) => d.id === entry.source_drive_id) ??
        ({ id: entry.source_drive_id, is_temp_share: false } as DriveEntityDTO)
      const rootVFS = await resolveDriveVFSRoot(srcDrv)
      return {
        accountId: entry.source_drive_id,
        vfsPath: joinDriveVFSPath(rootVFS, entry.source_path)
      }
    }
    const rootVFS = await resolveDriveVFSRoot(drv)
    return {
      accountId: drv.id,
      vfsPath: joinDriveVFSPath(rootVFS, entry.path)
    }
  }

  async function resolveUnionEntryByPath(
    unionDrive: DriveEntityDTO,
    relPath: string,
    hints?: DriveFileEntryDTO[]
  ): Promise<DriveFileEntryDTO | null> {
    const norm = relPath.startsWith('/') ? relPath : `/${relPath}`
    const hinted = hints?.find((e) => (e.path.startsWith('/') ? e.path : `/${e.path}`) === norm)
    if (hinted?.source_drive_id && hinted?.source_path) {
      return hinted
    }
    try {
      const res = await api.listDriveFiles(unionDrive.id, { path: parentRelPath(norm) })
      return res.entries.find((e) => (e.path.startsWith('/') ? e.path : `/${e.path}`) === norm) ?? null
    } catch {
      return null
    }
  }

  async function executeBatchTransfer(opts: {
    sourceDriveId: string
    paths: string[]
    sourceEntries?: DriveFileEntryDTO[]
    targetDrive: DriveEntityDTO
    targetRelDir: string
    mode: 'move' | 'copy'
    explicitDstVFS?: string
    fromClipboardCut?: boolean
  }) {
    if (opts.paths.length === 0) return
    const targetPerms = opts.targetDrive.permissions
    if (
      opts.targetDrive.is_temp_share ||
      opts.targetDrive.read_only ||
      Boolean(targetPerms?.read_only_reason) ||
      (targetPerms && !targetPerms.can_upload && !targetPerms.can_mkdir)
    ) {
      options.onNotify(
        'warn',
        targetPerms?.read_only_reason ||
          (opts.targetDrive.is_temp_share
            ? '临时分享挂载仅支持只读浏览，禁止写入'
            : '目标网盘为只读模式，禁止移动或复制至此')
      )
      return
    }

    const srcDrv =
      options.drives.value.find((d) => d.id === opts.sourceDriveId) ?? options.activeDrive.value
    if (!srcDrv) {
      options.onNotify('error', '未能定位源网盘')
      return
    }
    if (opts.mode === 'move') {
      if (srcDrv.is_temp_share || srcDrv.read_only || Boolean(srcDrv.permissions?.read_only_reason)) {
        options.onNotify(
          'warn',
          srcDrv.permissions?.read_only_reason || '源网盘为只读模式，无法移动（可使用复制）'
        )
        return
      }
    }

    let srcRootVFS = ''
    let dstDirVFS = ''
    try {
      if (!srcDrv.is_union_pool) {
        srcRootVFS = await resolveDriveVFSRoot(srcDrv)
      }
      if (opts.explicitDstVFS) {
        dstDirVFS = opts.explicitDstVFS
      } else if (opts.targetDrive.is_union_pool) {
        const wt = await api.resolveDriveWriteTarget(opts.targetDrive.id, opts.targetRelDir || '/')
        dstDirVFS = wt.target_vfs_dir
      } else {
        const dstRootVFS = await resolveDriveVFSRoot(opts.targetDrive)
        dstDirVFS = joinDriveVFSPath(dstRootVFS, opts.targetRelDir || '/')
      }
    } catch (err) {
      options.onNotify('error', err instanceof Error ? err.message : '解析云端路径失败')
      return
    }

    // 跨网盘或涉及多盘合并池的复制/移动统一切入后台异步迁移队列，避免大文件或海量目录操作阻塞界面。
    if (srcDrv.id !== opts.targetDrive.id || srcDrv.is_union_pool || opts.targetDrive.is_union_pool) {
      const srcVFSPaths: string[] = []
      for (const relPath of opts.paths) {
        const normSrcRel = relPath.startsWith('/') ? relPath : `/${relPath}`
        let srcVFS = ''
        if (srcDrv.is_union_pool) {
          const ent = await resolveUnionEntryByPath(srcDrv, normSrcRel, opts.sourceEntries)
          if (!ent) {
            options.onNotify('error', `未能定位合并池条目「${leafNameOf(normSrcRel)}」的来源网盘`)
            return
          }
          if (opts.mode === 'move' && ent.is_dir && (ent.source_count ?? 1) > 1) {
            options.onNotify('warn', `「${ent.name}」为跨盘融合目录，请逐个移动其中文件或先在来源网盘操作`)
            return
          }
          try {
            srcVFS = (await resolveEntryVFSContext(srcDrv, ent)).vfsPath
          } catch (err) {
            options.onNotify('error', err instanceof Error ? err.message : '解析合并池源路径失败')
            return
          }
        } else {
          srcVFS = joinDriveVFSPath(srcRootVFS, normSrcRel)
        }
        if (dstDirVFS === srcVFS || dstDirVFS.startsWith(`${srcVFS}/`)) {
          options.onNotify(
            'error',
            `不能将「${leafNameOf(normSrcRel)}」移动或复制到其自身或子目录中`
          )
          return
        }
        srcVFSPaths.push(srcVFS)
      }

      try {
        const batchRes = await api.createCloudXferBatch({
          src_paths: srcVFSPaths,
          dst_dir: dstDirVFS,
          mode: opts.mode
        })
        if (opts.fromClipboardCut) {
          clipboard.value = null
        }
        internalDrag.value = null
        options.onInternalDragChange(null)

        if (batchRes.created_dirs > 0) {
          options.onTreeMutated(opts.targetDrive.id, opts.targetRelDir || '/')
        }
        options.onCloudEnqueued?.()
        options.onTransferCompleted?.({
          sourceDriveId: srcDrv.id,
          targetDriveId: opts.targetDrive.id,
          targetRelDir: opts.targetRelDir || '/',
          mode: opts.mode,
          asyncCloud: true
        })

        const verb = opts.mode === 'move' ? '移动' : '复制'
        if (batchRes.enqueued_count > 0) {
          options.onNotify(
            'success',
            `已将 ${batchRes.enqueued_count} 个文件加入后台跨盘${verb}队列，可在「传输与备份」查看进度`
          )
        } else if (batchRes.created_dirs > 0) {
          options.onNotify('success', `已完成 ${batchRes.created_dirs} 个跨盘文件夹${verb}`)
        } else if (batchRes.skipped_count > 0) {
          options.onNotify('info', `已跳过 ${batchRes.skipped_count} 项同名条目`)
        } else {
          options.onNotify('info', `跨盘${verb}请求已提交`)
        }

        if (
          batchRes.created_dirs > 0 &&
          (options.activeDrive.value?.id === srcDrv.id ||
            options.activeDrive.value?.id === opts.targetDrive.id)
        ) {
          await options.onRefreshDirectory(options.currentPath.value, false)
        }
      } catch (err) {
        if (err instanceof APIError && err.code === 'delete_gate_disabled') {
          options.onNotify(
            'warn',
            err.message || '跨盘移动需要删除源文件，请先到设置或删除确认框开启「云端删除保护开关」'
          )
          return
        }
        options.onNotify('error', err instanceof Error ? err.message : '提交跨盘迁移任务失败')
      }
      return
    }

    let doneCount = 0
    let skippedCount = 0
    let failedCount = 0
    let cancelled = false
    let rememberedPolicy: ConflictPolicy | null = null
    let lastErrorMsg = ''

    for (const relPath of opts.paths) {
      if (cancelled) break
      const normSrcRel = relPath.startsWith('/') ? relPath : `/${relPath}`
      const srcVFS = joinDriveVFSPath(srcRootVFS, normSrcRel)
      const name = leafNameOf(normSrcRel)

      if (dstDirVFS === srcVFS || dstDirVFS.startsWith(`${srcVFS}/`)) {
        failedCount += 1
        lastErrorMsg = `不能将「${name}」移动或复制到其自身或子目录中`
        continue
      }
      if (
        opts.mode === 'move' &&
        !opts.explicitDstVFS &&
        srcDrv.id === opts.targetDrive.id &&
        parentRelPath(normSrcRel) === (opts.targetRelDir.replace(/\/+$/, '') || '/')
      ) {
        skippedCount += 1
        continue
      }

      let policy: ConflictPolicy = rememberedPolicy ?? 'ask'
      while (true) {
        try {
          if (opts.mode === 'move') {
            const mvRes = await api.vfsMove(srcVFS, dstDirVFS, policy)
            if (mvRes.skipped) skippedCount += 1
            else doneCount += 1
          } else {
            const cpRes = await api.vfsCopy({
              src_path: srcVFS,
              dst_dir: dstDirVFS,
              on_conflict: policy
            })
            if (cpRes.skipped) skippedCount += 1
            else doneCount += 1
          }
          break
        } catch (err) {
          if (err instanceof APIError && err.status === 409) {
            const conflictPath =
              typeof err.details?.conflict_path === 'string' ? err.details.conflict_path : name
            const suggested =
              typeof err.details?.suggested_name === 'string'
                ? err.details.suggested_name
                : `${name} (1)`
            const decision = await promptConflictDecision(conflictPath, suggested)
            if (decision.action === 'cancel') {
              cancelled = true
              break
            }
            policy = decision.action
            if (decision.applyAll) {
              rememberedPolicy = decision.action
            }
            continue
          }
          if (err instanceof APIError && err.code === 'delete_gate_disabled') {
            options.onNotify(
              'warn',
              err.message || '跨盘移动需要删除源文件，请先到设置或删除确认框开启「云端删除保护开关」'
            )
            return
          }
          failedCount += 1
          lastErrorMsg = err instanceof Error ? err.message : '传输操作失败'
          break
        }
      }
    }

    if (opts.fromClipboardCut && doneCount > 0 && failedCount === 0 && !cancelled) {
      clipboard.value = null
    }
    internalDrag.value = null
    options.onInternalDragChange(null)

    const summaryParts: string[] = []
    const verb = opts.mode === 'move' ? '移动' : '复制'
    if (doneCount > 0) summaryParts.push(`成功${verb} ${doneCount} 项`)
    if (skippedCount > 0) summaryParts.push(`跳过 ${skippedCount} 项`)
    if (failedCount > 0) summaryParts.push(`失败 ${failedCount} 项`)
    if (cancelled) summaryParts.push('其余已取消')

    if (failedCount > 0) {
      options.onNotify(
        doneCount > 0 ? 'warn' : 'error',
        `${summaryParts.join('，')}${lastErrorMsg ? `：${lastErrorMsg}` : ''}`
      )
    } else if (summaryParts.length > 0) {
      options.onNotify(doneCount > 0 ? 'success' : 'info', summaryParts.join('，'))
    }

    if (doneCount > 0) {
      options.onTreeMutated(opts.targetDrive.id, opts.targetRelDir || '/')
      if (opts.mode === 'move') {
        options.onTreeMutated(srcDrv.id)
      }
      options.onTransferCompleted?.({
        sourceDriveId: srcDrv.id,
        targetDriveId: opts.targetDrive.id,
        targetRelDir: opts.targetRelDir || '/',
        mode: opts.mode,
        asyncCloud: false
      })
    }

    if (
      options.activeDrive.value?.id === srcDrv.id ||
      options.activeDrive.value?.id === opts.targetDrive.id
    ) {
      await options.onRefreshDirectory(options.currentPath.value, false)
    }
  }

  async function readAllDirectoryEntries(reader: FileSystemDirectoryReader): Promise<FileSystemEntry[]> {
    const out: FileSystemEntry[] = []
    const readBatch = (): Promise<FileSystemEntry[]> =>
      new Promise((resolve, reject) => reader.readEntries(resolve, reject))
    while (true) {
      const batch = await readBatch()
      if (!batch.length) break
      out.push(...batch)
    }
    return out
  }

  async function walkFileSystemEntry(
    fsEntry: FileSystemEntry,
    baseRelDir: string,
    dirsToCreate: Set<string>,
    uploads: DroppedUploadItem[]
  ) {
    if (fsEntry.isFile) {
      const file = await new Promise<File>((resolve, reject) =>
        (fsEntry as FileSystemFileEntry).file(resolve, reject)
      )
      uploads.push({ relDir: baseRelDir, file })
      return
    }
    if (fsEntry.isDirectory) {
      const subRel = baseRelDir === '/' ? `/${fsEntry.name}` : `${baseRelDir}/${fsEntry.name}`
      dirsToCreate.add(subRel)
      const children = await readAllDirectoryEntries(
        (fsEntry as FileSystemDirectoryEntry).createReader()
      )
      for (const child of children) {
        await walkFileSystemEntry(child, subRel, dirsToCreate, uploads)
      }
    }
  }

  async function ensureDirectoriesExist(drv: DriveEntityDTO, relDirs: string[]) {
    if (relDirs.length === 0) return
    const sorted = [...relDirs].sort((a, b) => a.length - b.length)
    if (drv.is_union_pool) {
      for (const dirRel of sorted) {
        const segs = dirRel.split('/').filter(Boolean)
        const leaf = segs[segs.length - 1]
        if (!leaf) continue
        const parentRel = segs.length > 1 ? `/${segs.slice(0, -1).join('/')}` : '/'
        try {
          await api.driveMkdir(drv.id, parentRel, leaf)
        } catch {
          // 已存在时忽略
        }
      }
      return
    }
    const rootVFS = await resolveDriveVFSRoot(drv)
    for (const dirRel of sorted) {
      const segs = dirRel.split('/').filter(Boolean)
      const leaf = segs[segs.length - 1]
      if (!leaf) continue
      const parentRel = segs.length > 1 ? `/${segs.slice(0, -1).join('/')}` : '/'
      const parentVFS = joinDriveVFSPath(rootVFS, parentRel)
      try {
        await api.vfsMkdir(parentVFS, leaf)
      } catch {
        // 已存在时忽略
      }
    }
  }

  async function executeUploadQueue(items: DroppedUploadItem[], dirsToCreate: string[] = []) {
    const drv = options.activeDrive.value
    if (!drv || items.length === 0) return
    if (drv.is_temp_share || drv.read_only) {
      options.onNotify('warn', '当前网盘为只读或临时分享模式，禁止上传')
      return
    }

    uploadProgress.active = true
    uploadProgress.done = 0
    uploadProgress.total = items.length
    uploadProgress.currentName = items[0].file.name

    let uploadedCount = 0
    let skippedCount = 0
    let rememberedPolicy: ConflictPolicy | null = null

    try {
      if (dirsToCreate.length > 0) {
        await ensureDirectoriesExist(drv, dirsToCreate)
        options.onTreeMutated(drv.id, options.currentPath.value)
      }

      for (const item of items) {
        uploadProgress.currentName = item.file.name
        let policy: ConflictPolicy = rememberedPolicy ?? 'ask'
        let completed = false

        while (!completed) {
          try {
            const res = await api.uploadDriveFile(drv.id, {
              dir: item.relDir,
              file: item.file,
              onConflict: policy
            })
            if (res.skipped) {
              skippedCount += 1
            } else {
              uploadedCount += 1
            }
            completed = true
          } catch (err) {
            if (err instanceof APIError && err.status === 409) {
              const conflictPath =
                typeof err.details?.conflict_path === 'string'
                  ? err.details.conflict_path
                  : `${item.relDir === '/' ? '' : item.relDir}/${item.file.name}`
              const suggested =
                typeof err.details?.suggested_name === 'string'
                  ? err.details.suggested_name
                  : `${item.file.name} (1)`
              const choice = await promptConflictDecision(conflictPath, suggested)
              if (choice.action === 'cancel') {
                options.onNotify(
                  'info',
                  `已取消后续上传（已传 ${uploadedCount} 个，跳过 ${skippedCount} 个）`
                )
                return
              }
              policy = choice.action
              if (choice.applyAll) {
                rememberedPolicy = choice.action
              }
              continue
            }
            throw err
          }
        }
        uploadProgress.done += 1
      }

      const parts: string[] = []
      if (uploadedCount > 0) parts.push(`成功上传 ${uploadedCount} 个文件`)
      if (skippedCount > 0) parts.push(`跳过 ${skippedCount} 个同名文件`)
      options.onNotify(uploadedCount > 0 ? 'success' : 'info', parts.join('，') || '上传完成')
      await options.onRefreshDirectory(options.currentPath.value, false)
    } catch (err) {
      options.onNotify('error', err instanceof Error ? err.message : '上传文件失败')
    } finally {
      uploadProgress.active = false
      uploadProgress.currentName = ''
    }
  }

  async function collectDroppedLocalFiles(dt: DataTransfer, baseRelDir: string) {
    const dirsToCreate = new Set<string>()
    const uploads: DroppedUploadItem[] = []
    const items = Array.from(dt.items || [])

    if (items.length > 0 && typeof items[0].webkitGetAsEntry === 'function') {
      for (const item of items) {
        if (item.kind !== 'file') continue
        const fsEntry = item.webkitGetAsEntry()
        if (fsEntry) {
          await walkFileSystemEntry(fsEntry, baseRelDir, dirsToCreate, uploads)
        }
      }
    } else {
      for (const f of Array.from(dt.files || [])) {
        uploads.push({ relDir: baseRelDir, file: f })
      }
    }
    return { uploads, dirsToCreate: Array.from(dirsToCreate) }
  }

  async function enqueueDirectDownload(targets: DriveFileEntryDTO[], targetDir: string) {
    const drv = options.activeDrive.value
    const dir = targetDir.trim()
    if (!drv || targets.length === 0 || !dir) return
    const vfsPaths: string[] = []
    try {
      for (const t of targets) {
        vfsPaths.push((await resolveEntryVFSContext(drv, t)).vfsPath)
      }
    } catch (err) {
      options.onNotify('error', err instanceof Error ? err.message : '解析路径失败')
      return
    }
    rememberLastDownloadDir(dir)
    try {
      const batch = await api.createXferBatch({
        account_id: drv.is_union_pool ? '' : drv.id,
        direction: 'download',
        vfs_paths: vfsPaths,
        target_local_dir: dir
      })
      options.onNotify('success', `已加入下载队列（${batch.enqueued_count} 项），保存至：${batch.target_local_dir || dir}`)
    } catch (err) {
      options.onNotify('error', err instanceof Error ? err.message : '创建下载任务失败')
    }
  }

  async function enqueueDirectStreamPlay(entry: DriveFileEntryDTO, targetDir: string) {
    const drv = options.activeDrive.value
    const dir = targetDir.trim()
    if (!drv || !dir) return
    let ctxInfo: { accountId: string; vfsPath: string }
    try {
      ctxInfo = await resolveEntryVFSContext(drv, entry)
    } catch (err) {
      options.onNotify('error', err instanceof Error ? err.message : '解析路径失败')
      return
    }
    rememberLastDownloadDir(dir)
    const sep = dir.includes('\\') || /^[A-Za-z]:/.test(dir) ? '\\' : '/'
    const localFile = dir.endsWith(sep) ? `${dir}${entry.name}` : `${dir}${sep}${entry.name}`
    try {
      await api.createXferTask({
        account_id: ctxInfo.accountId,
        direction: 'download',
        local_path: localFile,
        vfs_path: ctxInfo.vfsPath,
        sequential_play: true
      })
      options.onNotify('success', `已启动「${entry.name}」边下边播（缓存至 ${dir}），可在传输列表点击外部播放`)
      options.onNavigateTransfers()
    } catch (err) {
      options.onNotify('error', err instanceof Error ? err.message : '启动边下边播失败')
    }
  }

  async function handlePickerConfirm(res: BrowserSelectedResult) {
    pickerState.open = false
    const drv = options.activeDrive.value
    const targets =
      pickerState.targetEntries.length > 0
        ? pickerState.targetEntries
        : pickerState.targetEntry
          ? [pickerState.targetEntry]
          : []
    if (!drv || targets.length === 0) return

    if (pickerState.purpose === 'download') {
      const dir = res.currentPath || res.paths[0]
      if (!dir) return
      await enqueueDirectDownload(targets, dir)
      return
    }

    if (pickerState.purpose === 'stream_play') {
      const dir = res.currentPath || res.paths[0]
      if (!dir) return
      await enqueueDirectStreamPlay(targets[0], dir)
      return
    }

    if (pickerState.purpose === 'move' || pickerState.purpose === 'copy_to') {
      const dstDir = res.currentPath || res.paths[0]
      if (!dstDir || dstDir === '/') {
        options.onNotify('warn', '请选择具体网盘内的目标文件夹')
        return
      }
      let matchedTargetDrive: DriveEntityDTO = drv
      let matchedRelDir = '/'
      for (const cand of options.drives.value) {
        const mnt = cand.is_temp_share
          ? options.tempMounts.value.find((t) => t.id === cand.id)
          : options.mounts.value.find((m) => m.account_id === cand.id)
        const root = mnt?.vfs_path?.replace(/\/+$/, '') || ''
        if (root && (dstDir === root || dstDir.startsWith(`${root}/`))) {
          matchedTargetDrive = cand
          matchedRelDir = dstDir === root ? '/' : dstDir.slice(root.length) || '/'
          break
        }
      }
      await executeBatchTransfer({
        sourceDriveId: drv.id,
        paths: targets.map((t) => t.path),
        sourceEntries: targets,
        targetDrive: matchedTargetDrive,
        targetRelDir: matchedRelDir,
        explicitDstVFS: dstDir,
        mode: pickerState.purpose === 'move' ? 'move' : 'copy'
      })
    }
  }

  async function createFolder(name: string): Promise<boolean> {
    const drv = options.activeDrive.value
    const trimmed = name.trim()
    if (!drv || !trimmed || opBusy.value) return false
    opBusy.value = true
    try {
      if (drv.is_union_pool) {
        await api.driveMkdir(drv.id, options.currentPath.value, trimmed)
      } else {
        const rootVFS = await resolveDriveVFSRoot(drv)
        const parentVFS = joinDriveVFSPath(rootVFS, options.currentPath.value)
        await api.vfsMkdir(parentVFS, trimmed)
      }
      options.onNotify('success', `已创建文件夹「${trimmed}」`)
      options.onTreeMutated(drv.id, options.currentPath.value)
      await options.onRefreshDirectory(options.currentPath.value, false)
      return true
    } catch (err) {
      options.onNotify('error', err instanceof Error ? err.message : '新建文件夹失败')
      return false
    } finally {
      opBusy.value = false
    }
  }

  async function createEmptyFile(name: string): Promise<boolean> {
    const drv = options.activeDrive.value
    const trimmed = name.trim()
    if (!drv || !trimmed || opBusy.value) return false
    if (trimmed.includes('/') || trimmed.includes('\\') || trimmed === '.' || trimmed === '..') {
      options.onNotify('warn', '文件名不能包含路径分隔符或相对目录段')
      return false
    }
    opBusy.value = true
    try {
      const relTarget =
        options.currentPath.value === '/' ? `/${trimmed}` : `${options.currentPath.value}/${trimmed}`
      if (drv.is_union_pool) {
        try {
          await api.driveCreateFile(drv.id, { parent_path: options.currentPath.value, name: trimmed })
          options.onNotify('success', `已新建空白文件「${trimmed}」`)
          await options.onRefreshDirectory(options.currentPath.value, false)
          return true
        } catch (err) {
          if (err instanceof APIError && err.status === 409) {
            const conflictPath =
              typeof err.details?.conflict_path === 'string' ? err.details.conflict_path : relTarget
            const suggested =
              typeof err.details?.suggested_name === 'string'
                ? err.details.suggested_name
                : `${trimmed} (1)`
            const choice = await promptConflictDecision(conflictPath, suggested)
            if (choice.action === 'cancel') return false
            const res = await api.driveCreateFile(drv.id, {
              parent_path: options.currentPath.value,
              name: trimmed,
              on_conflict: choice.action
            })
            options.onNotify(
              res.skipped ? 'info' : 'success',
              res.skipped ? '已跳过同名文件' : '已新建空白文件'
            )
            await options.onRefreshDirectory(options.currentPath.value, false)
            return true
          }
          throw err
        }
      }
      const rootVFS = await resolveDriveVFSRoot(drv)
      const targetVFS = joinDriveVFSPath(rootVFS, relTarget)
      try {
        await api.createVFSFile({ path: targetVFS })
        options.onNotify('success', `已新建空白文件「${trimmed}」`)
        await options.onRefreshDirectory(options.currentPath.value, false)
        return true
      } catch (err) {
        if (err instanceof APIError && err.status === 409) {
          const conflictPath =
            typeof err.details?.conflict_path === 'string' ? err.details.conflict_path : relTarget
          const suggested =
            typeof err.details?.suggested_name === 'string'
              ? err.details.suggested_name
              : `${trimmed} (1)`
          const choice = await promptConflictDecision(conflictPath, suggested)
          if (choice.action === 'cancel') return false
          const res = await requestJSON<{ ok: boolean; path: string; skipped?: boolean }>(
            '/api/vfs/create-file',
            {
              method: 'POST',
              body: JSON.stringify({ path: targetVFS, on_conflict: choice.action })
            }
          )
          options.onNotify(
            res.skipped ? 'info' : 'success',
            res.skipped ? '已跳过同名文件' : '已新建空白文件'
          )
          await options.onRefreshDirectory(options.currentPath.value, false)
          return true
        }
        throw err
      }
    } catch (err) {
      options.onNotify('error', err instanceof Error ? err.message : '新建空白文件失败')
      return false
    } finally {
      opBusy.value = false
    }
  }

  async function confirmRename(entry: DriveFileEntryDTO | null, nextNameRaw: string): Promise<boolean> {
    const drv = options.activeDrive.value
    const nextName = nextNameRaw.trim()
    if (!drv || !entry || !nextName || opBusy.value) return false
    if (drv.is_union_pool && entry.is_dir && (entry.source_count ?? 1) > 1) {
      options.onNotify('warn', `「${entry.name}」为跨盘融合目录，暂不支持在合并池直接重命名`)
      return false
    }
    opBusy.value = true
    try {
      const { vfsPath: targetVFS } = await resolveEntryVFSContext(drv, entry)
      await api.vfsRename(targetVFS, nextName)
      options.onNotify('success', `已重命名为「${nextName}」`)
      if (entry.is_dir) {
        options.onTreeMutated(drv.id, options.currentPath.value)
      }
      await options.onRefreshDirectory(options.currentPath.value, false)
      return true
    } catch (err) {
      options.onNotify('error', err instanceof Error ? err.message : '重命名失败')
      return false
    } finally {
      opBusy.value = false
    }
  }

  async function enableAllowDelete(): Promise<boolean> {
    try {
      const res = await api.setVFSSettings(true)
      options.allowDelete.value = res.allow_delete
      options.onNotify('info', '已开启云端删除操作门控')
      return true
    } catch (err) {
      options.onNotify('error', err instanceof Error ? err.message : '开启删除保护开关失败')
      return false
    }
  }

  async function executeDelete(items: DriveFileEntryDTO[]): Promise<boolean> {
    const drv = options.activeDrive.value
    if (!drv || items.length === 0 || opBusy.value) return false
    opBusy.value = true
    let deleted = 0
    let lastErr = ''
    try {
      for (const ent of items) {
        if (drv.is_union_pool && ent.is_dir && (ent.source_count ?? 1) > 1) {
          lastErr = `「${ent.name}」为跨盘融合目录，请先进入该目录或前往来源网盘删除`
          continue
        }
        try {
          const { vfsPath: targetVFS } = await resolveEntryVFSContext(drv, ent)
          await api.vfsDelete(targetVFS, ent.name)
          deleted += 1
        } catch (err) {
          lastErr = err instanceof Error ? err.message : '删除失败'
        }
      }
      if (lastErr && deleted === 0) {
        options.onNotify('error', lastErr)
        return false
      }
      if (lastErr) {
        options.onNotify('warn', `已删除 ${deleted}/${items.length} 项：${lastErr}`)
      } else {
        options.onNotify(
          'info',
          items.length === 1
            ? `已从云端永久删除「${items[0].name}」`
            : `已从云端永久删除 ${deleted} 个项目`
        )
      }
      if (items.some((i) => i.is_dir)) {
        options.onTreeMutated(drv.id)
      }
      await options.onRefreshDirectory(options.currentPath.value, false)
      return true
    } finally {
      opBusy.value = false
    }
  }

  async function toggleMount(drv: DriveEntityDTO) {
    if (mountBusyIds.value.has(drv.id)) return
    const nextBusy = new Set(mountBusyIds.value)
    nextBusy.add(drv.id)
    mountBusyIds.value = nextBusy
    const enable = !drv.mounted
    try {
      const res = await api.mountDrive(drv.id, { enable })
      options.onNotify(
        res.mounted ? 'success' : 'info',
        res.mounted ? `已挂载至本地盘符 ${res.letter}` : `已断开盘符 ${res.letter || drv.letter}`
      )
      options.onReload()
    } catch (err) {
      const hint =
        err instanceof APIError
          ? (err.details?.mount_issue_hint as MountIssueHintDTO | undefined)
          : undefined
      if (hint?.need_fix) {
        mountHintDetail.value = hint
        showMountHintSheet.value = true
      } else {
        options.onNotify('error', err instanceof Error ? err.message : '切换盘符挂载失败')
      }
    } finally {
      const after = new Set(mountBusyIds.value)
      after.delete(drv.id)
      mountBusyIds.value = after
    }
  }

  async function revealMount(drv: DriveEntityDTO) {
    if (!drv.mounted) return
    const m = options.mounts.value.find((item) => item.account_id === drv.id)
    if (!m) {
      options.onNotify('info', `当前网盘已挂载至 ${drv.letter} 盘，可直接在系统文件管理器中打开`)
      return
    }
    try {
      await api.revealMount(m.id)
    } catch (err) {
      options.onNotify('error', err instanceof Error ? err.message : '打开挂载目录失败')
    }
  }

  return {
    clipboard,
    internalDrag,
    opBusy,
    mountBusyIds,
    isMountBusy,
    uploadProgress,
    conflictDialog,
    pickerState,
    showMountHintSheet,
    mountHintDetail,
    activeCutPaths,
    resolveDriveVFSRoot,
    resolveEntryVFSContext,
    isInternalDragEvent,
    parseInternalDragPayload,
    promptConflictDecision,
    resolveConflictDialog,
    executeBatchTransfer,
    executeUploadQueue,
    collectDroppedLocalFiles,
    enqueueDirectDownload,
    enqueueDirectStreamPlay,
    handlePickerConfirm,
    createFolder,
    createEmptyFile,
    confirmRename,
    enableAllowDelete,
    executeDelete,
    toggleMount,
    revealMount
  }
}
