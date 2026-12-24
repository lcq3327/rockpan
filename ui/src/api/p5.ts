// 统一定义 P5（V2.5）文件整理与生产力、影音相册、自动化与多盘协同接口契约与辅助调用。
import { requestJSON, type CloudConflictPolicy } from './client'

export interface ArchiveEntryDTO {
  name: string
  path: string
  size: number
  compressed_size: number
  is_dir: boolean
  mod_time: number
}

export interface ArchiveListResponse {
  drive_id: string
  archive_path: string
  format: 'zip' | 'tar' | 'tar.gz'
  truncated: boolean
  entries: ArchiveEntryDTO[]
}

export type BatchRenameRuleType =
  | 'replace'
  | 'affix'
  | 'trim'
  | 'sequence'
  | 'episode'
  | 'case'

export interface BatchRenameRuleDTO {
  type: BatchRenameRuleType
  find?: string
  replace?: string
  use_regex?: boolean
  ignore_case?: boolean
  prefix?: string
  suffix?: string
  start?: number
  step?: number
  pad_width?: number
  case_mode?: 'lower' | 'upper' | 'title' | 'ext_lower'
}

export interface BatchRenamePreviewItemDTO {
  src_path: string
  dst_path: string
  src_name: string
  dst_name: string
  status: 'ok' | 'unchanged' | 'conflict_existing' | 'conflict_duplicate' | 'invalid_char'
  reason?: string
}

export interface FolderDiffItemDTO {
  rel_path: string
  is_dir: boolean
  category: 'only_left' | 'only_right' | 'size_or_time_diff' | 'identical'
  left_size: number
  right_size: number
  left_mtime: number
  right_mtime: number
}

export interface StorageAnalyticsResponse {
  total_indexed_bytes: number
  by_account: Array<{
    account_id: string
    label: string
    total_bytes: number
    file_count: number
  }>
  top_files: Array<{
    account_id: string
    vfs_path: string
    name: string
    size: number
    mtime: number
  }>
  cold_files: Array<{
    account_id: string
    vfs_path: string
    name: string
    size: number
    mtime: number
  }>
  empty_dirs: Array<{
    account_id: string
    vfs_path: string
  }>
}

export interface EmptyDirScanRequest {
  drive_ids?: string[]
  max_depth?: number
  max_dirs?: number
}

export interface EmptyDirDriveStatusDTO {
  drive_id: string
  drive_name: string
  drive_title: string
  status: 'pending' | 'scanning' | 'done' | 'skipped' | 'error'
  scanned_dirs: number
  skipped_dirs: number
  empty_count: number
  reason?: string
}

export interface EmptyDirItemDTO {
  account_id: string
  drive_id: string
  drive_name: string
  drive_title: string
  drive_letter?: string
  mounted: boolean
  vfs_path: string
  path: string
  name: string
  depth: number
  kind: 'leaf_empty' | 'nested_empty'
  empty_subdir_count: number
  can_delete: boolean
  delete_disabled_reason?: string
  verified_at: number
}

export interface EmptyDirScanDTO {
  id: string
  status: 'idle' | 'running' | 'completed' | 'cancelled' | 'failed'
  started_at: number
  finished_at: number
  total_drives: number
  scanned_drives: number
  scanned_dirs: number
  skipped_dirs: number
  empty_count: number
  leaf_empty_count: number
  nested_empty_count: number
  current_drive: string
  current_path: string
  truncated: boolean
  drive_statuses: EmptyDirDriveStatusDTO[]
  items: EmptyDirItemDTO[]
}

export interface CleanEmptyDirsResponse {
  ok: boolean
  batch_id?: string
  deleted: number
  skipped?: number
  errors?: string[]
}

export interface MediaPrefsDTO {
  playback_rate: number
  auto_play_next: boolean
  subtitle_lang: string
  volume: number
}

export interface AudioQueueItem {
  id: string
  drive_id: string
  path: string
  name: string
  stream_url: string
  size?: number
}

export interface PhotoExifDTO {
  make?: string
  model?: string
  date_time_original?: string
  orientation?: number
  focal_length?: string
  f_number?: string
  iso?: number
}

export interface AlbumTimelineGroupDTO {
  date_key: string
  label: string
  items: Array<{
    path: string
    name: string
    size: number
    mtime: number
    taken_at?: number
  }>
}

export interface DlnaDeviceDTO {
  udn: string
  friendly_name: string
  control_url: string
  host_ip: string
}

export interface StorageQuotaItemDTO {
  account_id: string
  driver: string
  label: string
  quota_supported: boolean
  total_bytes: number
  used_bytes: number
  free_bytes: number
  indexed_bytes: number
  err_msg?: string
}

export interface UnionMemberDTO {
  account_id: string
  root_path: string
  priority: number
  read_only: boolean
}

export interface UnionPoolDTO {
  id: string
  name: string
  members: UnionMemberDTO[]
  write_policy: 'most_free' | 'first_fit' | 'round_robin'
  read_policy: 'all_merge' | 'first_found'
  enabled: boolean
  created_at: number
  updated_at: number
}

export interface AutoRuleDTO {
  id: string
  name: string
  source_kind: 'local' | 'cloud'
  source_account_id: string
  source_dir: string
  target_account_id: string
  target_dir: string
  action: 'copy_to' | 'move_to' | 'encrypt_in'
  match_exts: string[]
  match_regex: string
  min_bytes: number
  max_bytes: number
  min_age_sec: number
  schedule_cron: string
  wifi_only: boolean
  enabled: boolean
  last_run_at: number
}

export interface TrashItemDTO {
  id: string
  account_id: string
  track: 'vfs_soft' | 'driver_native'
  is_encrypted: boolean
  display_name: string
  orig_vfs_path: string
  trash_vfs_path: string
  size_bytes: number
  is_dir: boolean
  deleted_at: number
  expires_at: number
}

export interface OfflineTaskDTO {
  id: string
  account_id: string
  mode: 'native_cloud' | 'aria2_relay'
  source_url: string
  target_vfs_dir: string
  task_name: string
  remote_task_id: string
  xfer_task_id: string
  status: 'queued' | 'running' | 'uploading' | 'done' | 'failed' | 'canceled'
  progress_pct: number
  total_bytes: number
  err_msg: string
  created_at: number
  updated_at: number
}

export const p5Api = {
  listArchiveEntries(driveId: string, path: string): Promise<ArchiveListResponse> {
    const q = new URLSearchParams({ path })
    return requestJSON<ArchiveListResponse>(
      `/api/drives/${encodeURIComponent(driveId)}/archive/ls?${q.toString()}`
    )
  },
  extractArchiveEntries(
    driveId: string,
    body: {
      archive_path: string
      entries: string[]
      target_kind: 'cloud' | 'local'
      target_drive_id?: string
      target_dir: string
      on_conflict?: CloudConflictPolicy
    }
  ): Promise<{ ok: boolean; extracted: number; skipped: number }> {
    return requestJSON(`/api/drives/${encodeURIComponent(driveId)}/archive/extract`, {
      method: 'POST',
      body: JSON.stringify(body)
    })
  },
  previewBatchRename(
    driveId: string,
    body: { paths: string[]; rules: BatchRenameRuleDTO[] }
  ): Promise<{ items: BatchRenamePreviewItemDTO[]; has_conflict: boolean }> {
    return requestJSON(`/api/drives/${encodeURIComponent(driveId)}/batch-rename/preview`, {
      method: 'POST',
      body: JSON.stringify(body)
    })
  },
  executeBatchRename(
    driveId: string,
    body: { paths: string[]; rules: BatchRenameRuleDTO[] }
  ): Promise<{ ok: boolean; batch_id: string; renamed_count: number }> {
    return requestJSON(`/api/drives/${encodeURIComponent(driveId)}/batch-rename/execute`, {
      method: 'POST',
      body: JSON.stringify(body)
    })
  },
  rollbackBatchRename(
    driveId: string,
    batchId: string
  ): Promise<{ ok: boolean; restored_count: number }> {
    return requestJSON(`/api/drives/${encodeURIComponent(driveId)}/batch-rename/rollback`, {
      method: 'POST',
      body: JSON.stringify({ batch_id: batchId })
    })
  },
  diffFolders(body: {
    left_kind: 'cloud' | 'local'
    left_path: string
    right_kind: 'cloud' | 'local'
    right_path: string
    max_depth?: number
  }): Promise<{ items: FolderDiffItemDTO[]; truncated: boolean }> {
    return requestJSON('/api/vfs/diff', {
      method: 'POST',
      body: JSON.stringify(body)
    })
  },
  getStorageAnalytics(coldDays = 180): Promise<StorageAnalyticsResponse> {
    return requestJSON(`/api/storage/analytics?cold_days=${encodeURIComponent(String(coldDays))}`)
  },
  startEmptyDirScan(body: EmptyDirScanRequest = {}): Promise<EmptyDirScanDTO> {
    return requestJSON('/api/storage/empty-dirs/scans', {
      method: 'POST',
      body: JSON.stringify(body)
    })
  },
  getLatestEmptyDirScan(): Promise<EmptyDirScanDTO> {
    return requestJSON('/api/storage/empty-dirs/scans/latest')
  },
  getEmptyDirScan(scanId: string): Promise<EmptyDirScanDTO> {
    return requestJSON(`/api/storage/empty-dirs/scans/${encodeURIComponent(scanId)}`)
  },
  cancelEmptyDirScan(scanId: string): Promise<EmptyDirScanDTO> {
    return requestJSON(`/api/storage/empty-dirs/scans/${encodeURIComponent(scanId)}/cancel`, {
      method: 'POST'
    })
  },
  cleanEmptyDirs(vfsPaths: string[]): Promise<CleanEmptyDirsResponse> {
    return requestJSON('/api/storage/clean-empty-dirs', {
      method: 'POST',
      body: JSON.stringify({ vfs_paths: vfsPaths })
    })
  },
  getMediaPrefs(): Promise<MediaPrefsDTO> {
    return requestJSON('/api/media/prefs')
  },
  saveMediaPrefs(prefs: MediaPrefsDTO): Promise<MediaPrefsDTO> {
    return requestJSON('/api/media/prefs', {
      method: 'PUT',
      body: JSON.stringify(prefs)
    })
  },
  getPhotoExif(driveId: string, path: string): Promise<{ exif: PhotoExifDTO; supported: boolean }> {
    const q = new URLSearchParams({ path })
    return requestJSON(`/api/drives/${encodeURIComponent(driveId)}/exif?${q.toString()}`)
  },
  getAlbumTimeline(
    driveId: string,
    dir = '/'
  ): Promise<{ groups: AlbumTimelineGroupDTO[]; encrypted_isolated: boolean }> {
    const q = new URLSearchParams({ dir })
    return requestJSON(
      `/api/drives/${encodeURIComponent(driveId)}/album-timeline?${q.toString()}`
    )
  },
  listDlnaDevices(): Promise<{ devices: DlnaDeviceDTO[] }> {
    return requestJSON('/api/dlna/devices')
  },
  castToDlna(body: {
    control_url: string
    drive_id: string
    path: string
    subtitle_path?: string
  }): Promise<{ ok: boolean; stream_url: string }> {
    return requestJSON('/api/dlna/cast', {
      method: 'POST',
      body: JSON.stringify(body)
    })
  },
  controlDlna(body: {
    control_url: string
    action: 'play' | 'pause' | 'stop' | 'seek'
    position_sec?: number
  }): Promise<{ ok: boolean }> {
    return requestJSON('/api/dlna/control', {
      method: 'POST',
      body: JSON.stringify(body)
    })
  },
  getStorageQuotas(): Promise<{ items: StorageQuotaItemDTO[] }> {
    return requestJSON('/api/storage/quotas')
  },
  listUnionPools(): Promise<{ pools: UnionPoolDTO[] }> {
    return requestJSON('/api/unions')
  },
  createUnionPool(body: Omit<UnionPoolDTO, 'id' | 'created_at' | 'updated_at'>): Promise<UnionPoolDTO> {
    return requestJSON('/api/unions', {
      method: 'POST',
      body: JSON.stringify(body)
    })
  },
  listAutoRules(): Promise<{ rules: AutoRuleDTO[] }> {
    return requestJSON('/api/auto-rules')
  },
  listTrash(accountId = ''): Promise<{ items: TrashItemDTO[] }> {
    const suffix = accountId ? `?account_id=${encodeURIComponent(accountId)}` : ''
    return requestJSON(`/api/trash${suffix}`)
  },
  restoreTrash(ids: string[], onConflict: CloudConflictPolicy = 'rename'): Promise<{ restored: number }> {
    return requestJSON('/api/trash/restore', {
      method: 'POST',
      body: JSON.stringify({ ids, on_conflict: onConflict })
    })
  },
  purgeTrash(ids: string[]): Promise<{ purged: number }> {
    return requestJSON('/api/trash/purge', {
      method: 'POST',
      body: JSON.stringify({ ids })
    })
  },
  listOfflineTasks(accountId = ''): Promise<{ tasks: OfflineTaskDTO[] }> {
    const suffix = accountId ? `?account_id=${encodeURIComponent(accountId)}` : ''
    return requestJSON(`/api/offline-tasks${suffix}`)
  },
  createOfflineTask(body: {
    account_id: string
    source_url: string
    target_vfs_dir: string
    task_name?: string
  }): Promise<OfflineTaskDTO> {
    return requestJSON('/api/offline-tasks', {
      method: 'POST',
      body: JSON.stringify(body)
    })
  },
  cancelOfflineTask(taskId: string): Promise<{ ok: boolean }> {
    return requestJSON(`/api/offline-tasks/${encodeURIComponent(taskId)}/cancel`, {
      method: 'POST',
      body: JSON.stringify({})
    })
  }
}
