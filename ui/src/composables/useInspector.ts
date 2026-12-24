import { computed, ref, watch, type Ref } from 'vue'
import {
  api,
  type AccountItem,
  type DriveEntityDTO,
  type DriveEntryStatDTO,
  type DriveFileEntryDTO,
  type DrivePermissionsDTO,
  type XferTaskItem
} from '../api/client'
import { useLocalUploadQueue, type LocalUploadTask } from './useLocalUploadQueue'

export type InspectorSelection =
  | { kind: 'task'; id: string }
  | { kind: 'local_upload'; id: string }
  | { kind: 'file'; driveId: string; entry: DriveFileEntryDTO }
  | null

export function useInspector(options: {
  drives: Ref<DriveEntityDTO[]>
  accounts: Ref<AccountItem[]>
  liveTasks: Ref<XferTaskItem[]>
  onNotify: (tone: 'info' | 'success' | 'warn' | 'error', msg: string) => void
  onSyncLockedOn423: (err: unknown) => boolean
  onRefreshTelemetry: (force?: boolean) => Promise<void>
  onIncrementXferTick: () => void
}) {
  const localUploads = useLocalUploadQueue()
  const inspectorSelection = ref<InspectorSelection>(null)
  const inspectorBusy = ref(false)
  const inspectorDeleteConfirmTask = ref<XferTaskItem | null>(null)
  const inspectedFileStat = ref<DriveEntryStatDTO | null>(null)
  const inspectedFileStatLoading = ref(false)
  const inspectedFileDeepBusy = ref(false)
  const inspectedFileStatError = ref('')
  let fileStatSeq = 0

  const inspectedTask = computed(() => {
    const sel = inspectorSelection.value
    if (sel?.kind !== 'task') return null
    return options.liveTasks.value.find((t) => t.id === sel.id) ?? null
  })

  const inspectedLocalUpload = computed<LocalUploadTask | null>(() => {
    const sel = inspectorSelection.value
    if (sel?.kind !== 'local_upload') return null
    return localUploads.tasks.value.find((t) => t.id === sel.id) ?? null
  })

  const inspectedTaskDriveName = computed(() => {
    const t = inspectedTask.value
    if (!t) return ''
    const drv = options.drives.value.find((d) => !d.is_temp_share && !d.is_union_pool && d.id === t.account_id)
    if (drv) return drv.name || drv.driver_title || '我的网盘'
    const acc = options.accounts.value.find((a) => a.id === t.account_id)
    return acc?.label || acc?.driver || '我的网盘'
  })

  const inspectedFile = computed(() => {
    if (inspectorSelection.value?.kind !== 'file') return null
    return inspectorSelection.value
  })

  const inspectedFileDrive = computed(() => {
    const f = inspectedFile.value
    if (!f) return null
    return options.drives.value.find((d) => d.id === f.driveId) ?? null
  })

  const inspectorOpen = computed(() =>
    Boolean(inspectedTask.value || inspectedLocalUpload.value || inspectedFile.value)
  )

  const inspectedFilePermissions = computed<DrivePermissionsDTO | null>(
    () => inspectedFileStat.value?.permissions ?? inspectedFileDrive.value?.permissions ?? null
  )

  const inspectorBadge = computed(() => {
    if (inspectedLocalUpload.value) {
      if (inspectedLocalUpload.value.status === 'done') return '已完成'
      if (
        inspectedLocalUpload.value.status === 'failed' ||
        inspectedLocalUpload.value.status === 'partial_failed'
      ) {
        return '异常'
      }
      return inspectedLocalUpload.value.status === 'scanning' ? '扫描中' : '同步中'
    }
    if (inspectedFile.value) {
      if (inspectedFile.value.entry.in_crypt_scope || inspectedFileStat.value?.in_crypt_scope) {
        return '加密区'
      }
      if (inspectedFileDrive.value?.read_only || inspectedFilePermissions.value?.read_only_reason) {
        return '只读'
      }
    }
    return ''
  })

  const inspectedPermissionItems = computed(() => {
    const p = inspectedFilePermissions.value
    if (!p) return []
    return [
      { key: 'mkdir', label: '新建文件夹', allowed: p.can_mkdir, note: '' },
      { key: 'create_file', label: '新建空白文件', allowed: p.can_create_file, note: '' },
      { key: 'upload', label: '上传写入', allowed: p.can_upload, note: '' },
      { key: 'rename', label: '重命名', allowed: p.can_rename, note: '' },
      { key: 'move', label: '移动', allowed: p.can_move, note: '' },
      { key: 'copy', label: '复制', allowed: p.can_copy, note: '' },
      {
        key: 'delete',
        label: '安全删除',
        allowed: p.can_delete,
        note: !p.can_delete && !p.delete_gate_enabled && !p.read_only_reason ? '需开保护开关' : ''
      }
    ]
  })

  function shortLeafName(p: string): string {
    const norm = p.replace(/\\/g, '/').replace(/\/+$/, '')
    const idx = norm.lastIndexOf('/')
    return idx >= 0 ? norm.slice(idx + 1) : norm
  }

  const inspectorTitle = computed(() => {
    if (inspectedLocalUpload.value) {
      return inspectedLocalUpload.value.sourceName
    }
    if (inspectedTask.value) {
      const raw =
        inspectedTask.value.direction === 'upload'
          ? inspectedTask.value.local_path
          : inspectedTask.value.vfs_path
      return shortLeafName(raw) || inspectedTask.value.id
    }
    if (inspectedFile.value) {
      return inspectedFileStat.value?.name || inspectedFile.value.entry.name
    }
    return ''
  })

  const inspectorSubtitle = computed(() => {
    if (inspectedLocalUpload.value) {
      return inspectedLocalUpload.value.kind === 'folder'
        ? '本地文件夹实时上传详情'
        : '本地文件实时上传详情'
    }
    if (inspectedTask.value) {
      switch (inspectedTask.value.direction) {
        case 'upload':
          return '分片上传任务详情'
        case 'cloud_copy':
          return '跨盘复制任务详情'
        case 'cloud_move':
          return '跨盘移动任务详情'
        default:
          return '断点下载任务详情'
      }
    }
    if (inspectedFile.value) {
      const vol = inspectedFileDrive.value?.volume_name || inspectedFileDrive.value?.name || ''
      const kind = inspectedFile.value.entry.is_dir ? '云端文件夹' : '云端文件属性'
      return vol ? `${vol} · ${kind}` : kind
    }
    return ''
  })

  function closeInspector() {
    inspectorSelection.value = null
  }

  // 右侧属性面板默认收起，仅在已打开时跟随单选刷新，或通过 Alt+Enter / 属性按钮主动滑出
  function handleSelectFile(payload: { drive: DriveEntityDTO; entry: DriveFileEntryDTO } | null) {
    if (!payload) {
      if (inspectorSelection.value?.kind === 'file') {
        inspectorSelection.value = null
      }
      return
    }
    if (inspectorOpen.value) {
      inspectorSelection.value = {
        kind: 'file',
        driveId: payload.drive.id,
        entry: payload.entry
      }
    }
  }

  function handleOpenProperties(payload: { drive: DriveEntityDTO; entry: DriveFileEntryDTO }) {
    inspectorSelection.value = {
      kind: 'file',
      driveId: payload.drive.id,
      entry: payload.entry
    }
  }

  function handleSelectTask(task: XferTaskItem) {
    if (inspectorSelection.value?.kind === 'task' && inspectorSelection.value.id === task.id) {
      inspectorSelection.value = null
      return
    }
    inspectorSelection.value = { kind: 'task', id: task.id }
  }

  function handleSelectLocalUpload(task: LocalUploadTask) {
    if (inspectorSelection.value?.kind === 'local_upload' && inspectorSelection.value.id === task.id) {
      inspectorSelection.value = null
      return
    }
    inspectorSelection.value = { kind: 'local_upload', id: task.id }
  }

  function handleTaskDeleted(taskId: string) {
    if (inspectorSelection.value?.kind === 'task' && inspectorSelection.value.id === taskId) {
      inspectorSelection.value = null
    }
  }

  function handleLocalUploadRemoved(taskId: string) {
    if (inspectorSelection.value?.kind === 'local_upload' && inspectorSelection.value.id === taskId) {
      inspectorSelection.value = null
    }
  }

  async function loadInspectedFileStat(deep: boolean) {
    const f = inspectedFile.value
    if (!f) {
      inspectedFileStat.value = null
      inspectedFileStatError.value = ''
      inspectedFileStatLoading.value = false
      inspectedFileDeepBusy.value = false
      return
    }
    const seq = ++fileStatSeq
    if (deep) {
      inspectedFileDeepBusy.value = true
    } else {
      inspectedFileStatLoading.value = true
      inspectedFileStat.value = null
    }
    inspectedFileStatError.value = ''
    try {
      const res = await api.statDriveEntry(f.driveId, f.entry.path, deep)
      if (seq !== fileStatSeq) return
      if (res && typeof res.path === 'string') {
        inspectedFileStat.value = res
      }
    } catch (err) {
      if (seq !== fileStatSeq) return
      if (!options.onSyncLockedOn423(err)) {
        inspectedFileStatError.value = err instanceof Error ? err.message : '获取详细信息失败'
      }
    } finally {
      if (seq === fileStatSeq) {
        inspectedFileStatLoading.value = false
        inspectedFileDeepBusy.value = false
      }
    }
  }

  watch(
    () => (inspectedFile.value ? `${inspectedFile.value.driveId}::${inspectedFile.value.entry.path}` : ''),
    (key) => {
      fileStatSeq += 1
      if (!key) {
        inspectedFileStat.value = null
        inspectedFileStatError.value = ''
        inspectedFileStatLoading.value = false
        inspectedFileDeepBusy.value = false
        return
      }
      void loadInspectedFileStat(false)
    }
  )

  async function copyInspectedFilePath(path: string) {
    try {
      await navigator.clipboard.writeText(path)
      options.onNotify('success', '已复制云盘路径到剪贴板')
    } catch {
      options.onNotify('info', `云盘路径：${path}`)
    }
  }

  async function handleInspectorTogglePause(task: XferTaskItem) {
    inspectorBusy.value = true
    try {
      if (task.status === 'running' || task.status === 'queued') {
        await api.pauseXferTask(task.id)
        options.onNotify('info', '已暂停任务（保留断点）')
      } else {
        await api.resumeXferTask(task.id)
        options.onNotify('success', '已恢复断点续传')
      }
      await options.onRefreshTelemetry(true)
      options.onIncrementXferTick()
    } catch (err) {
      options.onNotify('error', err instanceof Error ? err.message : '切换任务状态失败')
    } finally {
      inspectorBusy.value = false
    }
  }

  async function handleInspectorPlayTask(task: XferTaskItem) {
    inspectorBusy.value = true
    try {
      const res = await api.openExternalPlayer({ xfer_task_id: task.id })
      if (!res.launched && res.stream_url) {
        try {
          await navigator.clipboard.writeText(res.stream_url)
          options.onNotify('info', `${res.message}（已复制 6 小时签名流地址到剪贴板）`)
        } catch {
          options.onNotify('info', `${res.message}：${res.stream_url}`)
        }
      } else {
        options.onNotify('success', res.message)
      }
    } catch (err) {
      options.onNotify('error', err instanceof Error ? err.message : '唤起外部播放器失败')
    } finally {
      inspectorBusy.value = false
    }
  }

  async function handleInspectorPushRPC(task: XferTaskItem) {
    if (!task.vfs_path) return
    inspectorBusy.value = true
    try {
      const res = await api.pushExternalRPC({ vfs_path: task.vfs_path })
      options.onNotify('success', `已通过本机签名流推送至 ${res.endpoint}`)
    } catch (err) {
      options.onNotify('error', err instanceof Error ? err.message : '推送 Aria2 / Motrix RPC 失败')
    } finally {
      inspectorBusy.value = false
    }
  }

  function handleInspectorRequestDelete(task: XferTaskItem) {
    if (task.status === 'done') {
      void executeInspectorDelete(task, false)
      return
    }
    inspectorDeleteConfirmTask.value = task
  }

  async function executeInspectorDelete(task: XferTaskItem, deleteTemp: boolean) {
    inspectorBusy.value = true
    try {
      await api.deleteXferTask(task.id, deleteTemp)
      inspectorDeleteConfirmTask.value = null
      if (inspectorSelection.value?.kind === 'task' && inspectorSelection.value.id === task.id) {
        inspectorSelection.value = null
      }
      options.onNotify(
        'info',
        deleteTemp ? '已删除任务并清理本地 .part 临时文件' : '已移除任务记录（保留本地 .part 断点）'
      )
      await options.onRefreshTelemetry(true)
      options.onIncrementXferTick()
    } catch (err) {
      options.onNotify('error', err instanceof Error ? err.message : '删除任务失败')
    } finally {
      inspectorBusy.value = false
    }
  }

  return {
    inspectorSelection,
    inspectorBusy,
    inspectorDeleteConfirmTask,
    inspectedTask,
    inspectedLocalUpload,
    inspectedTaskDriveName,
    inspectedFile,
    inspectedFileDrive,
    inspectedFileStat,
    inspectedFileStatLoading,
    inspectedFileDeepBusy,
    inspectedFileStatError,
    inspectorOpen,
    inspectorBadge,
    inspectedPermissionItems,
    inspectorTitle,
    inspectorSubtitle,
    shortLeafName,
    closeInspector,
    handleSelectFile,
    handleOpenProperties,
    handleSelectTask,
    handleSelectLocalUpload,
    handleTaskDeleted,
    handleLocalUploadRemoved,
    loadInspectedFileStat,
    copyInspectedFilePath,
    handleInspectorTogglePause,
    handleInspectorPlayTask,
    handleInspectorPushRPC,
    handleInspectorRequestDelete,
    executeInspectorDelete
  }
}
