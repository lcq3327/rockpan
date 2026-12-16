// 统一定义 P6（V2.6 方向 B 受控双向同步 + 方向 D 深度移动化与 NAS 无头控制台）接口契约与辅助调用。
import { requestJSON } from './client'

export type SyncConflictPolicy = 'keep_both' | 'local_wins' | 'remote_wins'
export type SyncDeletePolicy = 'trash_only' | 'propagate_delete' | 'never_delete'
export type OfflineCacheStatus = 'pending' | 'cached' | 'stale' | 'error'

export interface SyncPairDTO {
  id: string
  name: string
  local_dir: string
  account_id: string
  remote_dir: string
  device_id: string
  conflict_policy: SyncConflictPolicy
  delete_policy: SyncDeletePolicy
  ignore_rules: string
  schedule_cron: string
  wifi_only: boolean
  enabled: boolean
  last_run_at: number
  last_status: string
  last_summary: string
  created_at: number
  updated_at: number
}

export interface SyncPairUpsertRequest {
  name: string
  local_dir: string
  account_id: string
  remote_dir: string
  device_id?: string
  conflict_policy?: SyncConflictPolicy
  delete_policy?: SyncDeletePolicy
  ignore_rules?: string
  schedule_cron?: string
  wifi_only?: boolean
  enabled?: boolean
}

export interface SyncPlanActionDTO {
  rel_path: string
  is_dir: boolean
  action: 'push' | 'pull' | 'mkdir_local' | 'mkdir_remote' | 'trash_local' | 'trash_remote' | 'delete_local' | 'delete_remote' | 'conflict_copy' | 'skip'
  reason?: string
  local_size?: number
  remote_size?: number
}

export interface SyncRunReportDTO {
  pair_id: string
  dry_run: boolean
  pushed: number
  pulled: number
  trashed: number
  deleted: number
  conflicts: number
  skipped: number
  actions: SyncPlanActionDTO[]
  started_at: number
  finished_at: number
}

export interface SyncConflictDTO {
  id: string
  pair_id: string
  rel_path: string
  conflict_path: string
  side: 'local' | 'remote' | 'both'
  reason: string
  resolved: boolean
  created_at: number
}

export interface OfflineCacheItemDTO {
  id: string
  account_id: string
  vfs_path: string
  local_cache_path: string
  size_bytes: number
  remote_mtime: number
  remote_hash: string
  status: OfflineCacheStatus
  pinned: boolean
  last_accessed_at: number
  updated_at: number
}

export interface OfflineCacheListResponse {
  cap_bytes: number
  used_bytes: number
  items: OfflineCacheItemDTO[]
}

export interface MobilePhotoBackupConfigDTO {
  id: string
  account_id: string
  target_dir: string
  source_dirs: string[]
  wifi_only: boolean
  charging_only: boolean
  battery_min_pct: number
  interval_min: number
  enabled: boolean
  last_scan_at: number
  uploaded_count: number
  skipped_count: number
  last_err: string
  updated_at: number
}

export interface ConsoleStatusDTO {
  headless: boolean
  web_console_enabled: boolean
  api_addr: string
  gateway_addr: string
  allowed_hosts: string[]
  trusted_proxies: string[]
  active_shares: number
}

export interface ConsoleShareLinkDTO {
  id: string
  account_id: string
  vfs_path: string
  title: string
  is_dir: boolean
  has_pass: boolean
  expires_at: number
  max_downloads: number
  download_count: number
  enabled: boolean
  created_at: number
}

export interface CreateConsoleShareRequest {
  account_id: string
  vfs_path: string
  title?: string
  pass_code?: string
  expires_hours?: number
  max_downloads?: number
}

export interface CreateConsoleShareResponse {
  share: ConsoleShareLinkDTO
  share_key: string
  share_url: string
}

export function listSyncPairs(): Promise<{ pairs: SyncPairDTO[] }> {
  return requestJSON('/api/sync-pairs')
}

export function createSyncPair(payload: SyncPairUpsertRequest): Promise<{ pair: SyncPairDTO }> {
  return requestJSON('/api/sync-pairs', {
    method: 'POST',
    body: JSON.stringify(payload)
  })
}

export function patchSyncPair(pairId: string, payload: Partial<SyncPairUpsertRequest>): Promise<{ pair: SyncPairDTO }> {
  return requestJSON(`/api/sync-pairs/${encodeURIComponent(pairId)}`, {
    method: 'PATCH',
    body: JSON.stringify(payload)
  })
}

export function deleteSyncPair(pairId: string): Promise<{ ok: boolean }> {
  return requestJSON(`/api/sync-pairs/${encodeURIComponent(pairId)}`, {
    method: 'DELETE'
  })
}

export function dryRunSyncPair(pairId: string): Promise<SyncRunReportDTO> {
  return requestJSON(`/api/sync-pairs/${encodeURIComponent(pairId)}/dry-run`, {
    method: 'POST'
  })
}

export function runSyncPair(pairId: string): Promise<SyncRunReportDTO> {
  return requestJSON(`/api/sync-pairs/${encodeURIComponent(pairId)}/run`, {
    method: 'POST'
  })
}

export function listSyncConflicts(pairId: string): Promise<{ conflicts: SyncConflictDTO[] }> {
  return requestJSON(`/api/sync-pairs/${encodeURIComponent(pairId)}/conflicts`)
}

export function resolveSyncConflict(
  pairId: string,
  conflictId: string,
  choice: 'keep_both' | 'use_local' | 'use_remote'
): Promise<{ conflict: SyncConflictDTO }> {
  return requestJSON(`/api/sync-pairs/${encodeURIComponent(pairId)}/conflicts/${encodeURIComponent(conflictId)}/resolve`, {
    method: 'POST',
    body: JSON.stringify({ choice })
  })
}

export function listOfflineCache(): Promise<OfflineCacheListResponse> {
  return requestJSON('/api/offline-cache')
}

export function pinOfflineCache(accountId: string, vfsPath: string): Promise<{ item: OfflineCacheItemDTO }> {
  return requestJSON('/api/offline-cache/pin', {
    method: 'POST',
    body: JSON.stringify({ account_id: accountId, vfs_path: vfsPath })
  })
}

export function syncOfflineCache(itemId?: string): Promise<{ synced: number; evicted: number; used_bytes: number }> {
  return requestJSON('/api/offline-cache/sync', {
    method: 'POST',
    body: JSON.stringify({ id: itemId || '' })
  })
}

export function removeOfflineCache(itemId: string): Promise<{ ok: boolean; used_bytes: number }> {
  return requestJSON(`/api/offline-cache/${encodeURIComponent(itemId)}`, {
    method: 'DELETE'
  })
}

export function getMobilePhotoBackup(): Promise<{ config: MobilePhotoBackupConfigDTO | null }> {
  return requestJSON('/api/mobile/photo-backup')
}

export function saveMobilePhotoBackup(payload: Partial<MobilePhotoBackupConfigDTO>): Promise<{ config: MobilePhotoBackupConfigDTO }> {
  return requestJSON('/api/mobile/photo-backup', {
    method: 'PUT',
    body: JSON.stringify(payload)
  })
}

export function runMobilePhotoBackup(): Promise<{ uploaded: number; skipped: number; err?: string }> {
  return requestJSON('/api/mobile/photo-backup/run', {
    method: 'POST'
  })
}

export function getConsoleStatus(): Promise<ConsoleStatusDTO> {
  return requestJSON('/api/console/status')
}

export function listConsoleShares(): Promise<{ shares: ConsoleShareLinkDTO[] }> {
  return requestJSON('/api/console/shares')
}

export function createConsoleShare(payload: CreateConsoleShareRequest): Promise<CreateConsoleShareResponse> {
  return requestJSON('/api/console/shares', {
    method: 'POST',
    body: JSON.stringify(payload)
  })
}

export function deleteConsoleShare(shareId: string): Promise<{ ok: boolean }> {
  return requestJSON(`/api/console/shares/${encodeURIComponent(shareId)}`, {
    method: 'DELETE'
  })
}
