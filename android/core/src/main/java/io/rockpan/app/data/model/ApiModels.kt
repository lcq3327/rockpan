package io.rockpan.app.data.model

import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable
import kotlinx.serialization.json.JsonObject

@Serializable
data class ApiErrorBody(
    val error: String = "",
    val code: String = "",
    val locked: Boolean = false
)

@Serializable
data class VaultStatusDto(
    val initialized: Boolean = false,
    @SerialName("has_master_password") val hasMasterPassword: Boolean = false,
    val unlocked: Boolean = false,
    val locked: Boolean = false,
    @SerialName("updated_at") val updatedAt: Long = 0L,
    @SerialName("app_version") val appVersion: String = "",
    @SerialName("git_commit") val gitCommit: String = ""
)

@Serializable
data class VaultUnlockRequest(
    val password: String
)

@Serializable
data class DriveQuotaDto(
    val total: Long = 0L,
    val used: Long = 0L
)

@Serializable
data class DriveCryptDto(
    val enabled: Boolean = false,
    @SerialName("encrypt_names") val encryptNames: Boolean = false,
    @SerialName("scope_prefix") val scopePrefix: String = "",
    @SerialName("has_passphrase") val hasPassphrase: Boolean = false
)

@Serializable
data class DrivePermissionsDto(
    @SerialName("can_mkdir") val canMkdir: Boolean = false,
    @SerialName("can_create_file") val canCreateFile: Boolean = false,
    @SerialName("can_rename") val canRename: Boolean = false,
    @SerialName("can_move") val canMove: Boolean = false,
    @SerialName("can_copy") val canCopy: Boolean = false,
    @SerialName("can_delete") val canDelete: Boolean = false,
    @SerialName("can_upload") val canUpload: Boolean = false,
    @SerialName("delete_gate_enabled") val deleteGateEnabled: Boolean = false,
    @SerialName("read_only_reason") val readOnlyReason: String = ""
)

@Serializable
data class DriveEntityDto(
    val id: String = "",
    val name: String = "",
    @SerialName("volume_name") val volumeName: String = "",
    val driver: String = "",
    @SerialName("driver_title") val driverTitle: String = "",
    val status: String = "",
    @SerialName("status_msg") val statusMsg: String = "",
    @SerialName("is_temp_share") val isTempShare: Boolean = false,
    @SerialName("is_union_pool") val isUnionPool: Boolean = false,
    val mounted: Boolean = false,
    @SerialName("auto_mount") val autoMount: Boolean = false,
    @SerialName("read_only") val readOnly: Boolean = false,
    val profile: String = "",
    @SerialName("link_mode") val linkMode: String = "",
    @SerialName("effective_link_mode") val effectiveLinkMode: String = "",
    val proxy: String = "",
    @SerialName("proxy_mode") val proxyMode: String = "",
    @SerialName("effective_proxy") val effectiveProxy: String = "",
    val quota: DriveQuotaDto = DriveQuotaDto(),
    val crypt: DriveCryptDto = DriveCryptDto(),
    val permissions: DrivePermissionsDto? = null,
    @SerialName("updated_at") val updatedAt: Long = 0L
)

@Serializable
data class ListDrivesResponseDto(
    val drives: List<DriveEntityDto> = emptyList(),
    @SerialName("auto_mount_in_progress") val autoMountInProgress: Boolean = false
)

@Serializable
data class PreflightResponseDto(
    val os: String = "",
    val ready: Boolean = false,
    val backend: String = "",
    @SerialName("gateway_addr") val gatewayAddr: String = "",
    @SerialName("accounts_count") val accountsCount: Int = 0,
    @SerialName("active_mounts_count") val activeMountsCount: Int = 0,
    @SerialName("app_version") val appVersion: String = "",
    @SerialName("git_commit") val gitCommit: String = ""
)

@Serializable
data class QuickAccessItemDto(
    @SerialName("drive_id") val driveId: String = "",
    val path: String = "",
    val name: String = "",
    @SerialName("is_dir") val isDir: Boolean = false,
    val category: String = "",
    val size: Long = 0L,
    @SerialName("in_crypt_scope") val inCryptScope: Boolean = false,
    val timestamp: Long = 0L,
    @SerialName("drive_name") val driveName: String = "",
    @SerialName("drive_title") val driveTitle: String = "",
    val mounted: Boolean = false
)

@Serializable
data class QuickAccessResponseDto(
    val favorites: List<QuickAccessItemDto> = emptyList(),
    val recents: List<QuickAccessItemDto> = emptyList()
)

@Serializable
data class XferEngineSummaryDto(
    @SerialName("total_download_bps") val totalDownloadBps: Long = 0L,
    @SerialName("total_upload_bps") val totalUploadBps: Long = 0L,
    @SerialName("active_downloads") val activeDownloads: Int = 0,
    @SerialName("active_uploads") val activeUploads: Int = 0
)

@Serializable
data class XferTaskItemDto(
    val id: String = "",
    @SerialName("account_id") val accountId: String = "",
    val direction: String = "",
    @SerialName("local_path") val localPath: String = "",
    @SerialName("vfs_path") val vfsPath: String = "",
    @SerialName("src_vfs_path") val srcVfsPath: String = "",
    @SerialName("total_bytes") val totalBytes: Long = 0L,
    @SerialName("done_bytes") val doneBytes: Long = 0L,
    val status: String = "",
    @SerialName("err_msg") val errMsg: String = "",
    @SerialName("created_at") val createdAt: Long = 0L,
    @SerialName("updated_at") val updatedAt: Long = 0L,
    @SerialName("speed_bps") val speedBps: Long = 0L,
    @SerialName("eta_sec") val etaSec: Long = 0L,
    val reconnects: Int = 0,
    @SerialName("active_chunks") val activeChunks: Int = 0,
    @SerialName("done_chunks") val doneChunks: Int = 0,
    @SerialName("total_chunks") val totalChunks: Int = 0,
    @SerialName("limit_bps") val limitBps: Long = 0L,
    @SerialName("paused_by_network") val pausedByNetwork: Boolean = false,
    val stage: String = ""
)

@Serializable
data class DriveMountRequest(
    val enable: Boolean
)

@Serializable
data class DriveMountResponseDto(
    val ok: Boolean = false,
    val id: String = "",
    val mounted: Boolean = false,
    val letter: String = ""
)

@Serializable
data class ProbeAdviceDto(
    val title: String = "",
    val reasons: List<String> = emptyList(),
    val action: String = "none"
)

@Serializable
data class StreamHealStatsDto(
    @SerialName("transport_retries") val transportRetries: Long = 0L,
    @SerialName("idle_conn_resets") val idleConnResets: Long = 0L,
    @SerialName("link_refreshes") val linkRefreshes: Long = 0L,
    @SerialName("chunk_retries") val chunkRetries: Long = 0L,
    @SerialName("partial_resumes") val partialResumes: Long = 0L,
    @SerialName("hls_retries") val hlsRetries: Long = 0L
)

@Serializable
data class ProbeAccountSnapshotDto(
    @SerialName("account_id") val accountId: String = "",
    val driver: String = "",
    val label: String = "",
    @SerialName("account_status") val accountStatus: String = "",
    @SerialName("alert_active") val alertActive: Boolean = false,
    @SerialName("last_ok") val lastOk: Boolean = true,
    @SerialName("last_err_code") val lastErrCode: String = "",
    @SerialName("credential_health") val credentialHealth: String = "",
    @SerialName("credential_mode") val credentialMode: String = "",
    @SerialName("credential_age_days") val credentialAgeDays: Int = 0,
    @SerialName("credential_expires_at") val credentialExpiresAt: Long = 0L,
    @SerialName("credential_warning") val credentialWarning: String = "",
    val advice: ProbeAdviceDto? = null
)

@Serializable
data class DriveHealResultDto(
    val ok: Boolean = false,
    @SerialName("drive_id") val driveId: String = "",
    @SerialName("need_relogin") val needRelogin: Boolean = false,
    val message: String = "",
    @SerialName("actions_taken") val actionsTaken: List<String> = emptyList(),
    val probe: ProbeAccountSnapshotDto? = null,
    @SerialName("stream_heal") val streamHeal: StreamHealStatsDto? = null
)

@Serializable
data class ProbesSummaryResponseDto(
    @SerialName("total_accounts") val totalAccounts: Int = 0,
    @SerialName("alert_count") val alertCount: Int = 0,
    @SerialName("degraded_count") val degradedCount: Int = 0,
    @SerialName("need_relogin_count") val needReloginCount: Int = 0,
    @SerialName("expiring_soon_count") val expiringSoonCount: Int = 0,
    val items: List<ProbeAccountSnapshotDto> = emptyList(),
    val alerts: List<ProbeAccountSnapshotDto> = emptyList(),
    val warnings: List<ProbeAccountSnapshotDto> = emptyList(),
    @SerialName("stream_heal") val streamHeal: StreamHealStatsDto? = null
)

@Serializable
data class OfflineCacheItemDto(
    val id: String = "",
    @SerialName("account_id") val accountId: String = "",
    @SerialName("vfs_path") val vfsPath: String = "",
    @SerialName("local_cache_path") val localCachePath: String = "",
    @SerialName("size_bytes") val sizeBytes: Long = 0L,
    @SerialName("remote_mtime") val remoteMtime: Long = 0L,
    val status: String = "",
    val pinned: Boolean = false,
    @SerialName("last_accessed_at") val lastAccessedAt: Long = 0L,
    @SerialName("updated_at") val updatedAt: Long = 0L
)

@Serializable
data class OfflineCacheListResponseDto(
    @SerialName("cap_bytes") val capBytes: Long = 0L,
    @SerialName("used_bytes") val usedBytes: Long = 0L,
    val items: List<OfflineCacheItemDto> = emptyList()
)

@Serializable
data class XferTasksResponseDto(
    val tasks: List<XferTaskItemDto> = emptyList(),
    val summary: XferEngineSummaryDto? = null,
    @SerialName("speed_tier") val speedTier: String = "normal",
    @SerialName("active_chunk_workers") val activeChunkWorkers: Int = 0
)

@Serializable
data class MountItemDto(
    val id: String = "",
    @SerialName("account_id") val accountId: String = "",
    @SerialName("account_label") val accountLabel: String = "",
    val driver: String = "",
    @SerialName("vfs_path") val vfsPath: String = "",
    val letter: String = "",
    @SerialName("read_only") val readOnly: Boolean = false,
    @SerialName("crypt_enabled") val cryptEnabled: Boolean = false,
    @SerialName("crypt_scope_prefix") val cryptScopePrefix: String = ""
)

@Serializable
data class ListMountsResponseDto(
    val mounts: List<MountItemDto> = emptyList()
)

@Serializable
data class BreadcrumbDto(
    val label: String = "",
    val path: String = "/"
)

@Serializable
data class DriveFileEntryDto(
    val name: String = "",
    val path: String = "",
    val size: Long = 0L,
    @SerialName("mod_time") val modTime: Long = 0L,
    @SerialName("is_dir") val isDir: Boolean = false,
    val category: String = "other",
    val hash: String = "",
    @SerialName("in_crypt_scope") val inCryptScope: Boolean = false,
    @SerialName("source_drive_id") val sourceDriveId: String = "",
    @SerialName("source_path") val sourcePath: String = "",
    @SerialName("source_count") val sourceCount: Int = 0
)

@Serializable
data class DriveFilesResponseDto(
    @SerialName("drive_id") val driveId: String = "",
    val path: String = "/",
    @SerialName("parent_path") val parentPath: String = "",
    @SerialName("sort_by") val sortBy: String = "name",
    val order: String = "asc",
    val query: String = "",
    val mounted: Boolean = false,
    @SerialName("read_only") val readOnly: Boolean = false,
    @SerialName("allow_delete") val allowDelete: Boolean = false,
    @SerialName("crypt_enabled") val cryptEnabled: Boolean = false,
    @SerialName("crypt_scope_prefix") val cryptScopePrefix: String = "",
    val breadcrumbs: List<BreadcrumbDto> = emptyList(),
    val entries: List<DriveFileEntryDto> = emptyList()
)

@Serializable
data class DriveEntryStatDto(
    @SerialName("drive_id") val driveId: String = "",
    @SerialName("drive_name") val driveName: String = "",
    val name: String = "",
    val path: String = "",
    val size: Long = 0L,
    @SerialName("mod_time") val modTime: Long = 0L,
    @SerialName("is_dir") val isDir: Boolean = false,
    val category: String = "other",
    val hash: String = "",
    @SerialName("in_crypt_scope") val inCryptScope: Boolean = false,
    @SerialName("item_count") val itemCount: Int = 0,
    @SerialName("folder_count") val folderCount: Int = 0,
    @SerialName("file_count") val fileCount: Int = 0,
    @SerialName("total_size") val totalSize: Long = 0L,
    @SerialName("deep_computed") val deepComputed: Boolean = false,
    val permissions: DrivePermissionsDto = DrivePermissionsDto()
)

@Serializable
data class VideoQualityOptionDto(
    val id: String = "",
    val label: String = "",
    val url: String = "",
    val type: String = "native",
    @SerialName("is_default") val isDefault: Boolean = false
)

@Serializable
data class DriveStreamUrlResponseDto(
    val ok: Boolean = false,
    @SerialName("stream_url") val streamUrl: String = "",
    @SerialName("proxy_stream_url") val proxyStreamUrl: String = "",
    val driver: String = "",
    @SerialName("hls_auto_url") val hlsAutoUrl: String = "",
    @SerialName("remux_hls_url") val remuxHlsUrl: String = "",
    @SerialName("ffmpeg_available") val ffmpegAvailable: Boolean = false,
    val qualities: List<VideoQualityOptionDto> = emptyList(),
    @SerialName("mime_type") val mimeType: String = "",
    @SerialName("file_name") val fileName: String = "",
    val size: Long = 0L,
    @SerialName("media_kind") val mediaKind: String = "",
    @SerialName("inline_supported") val inlineSupported: Boolean = false
)

@Serializable
data class DriveWriteTargetResponseDto(
    val ok: Boolean = false,
    @SerialName("pool_id") val poolId: String = "",
    @SerialName("target_account_id") val targetAccountId: String = "",
    @SerialName("target_vfs_dir") val targetVfsDir: String = ""
)

@Serializable
data class DriveMkdirRequest(
    @SerialName("parent_path") val parentPath: String,
    val name: String,
    val recursive: Boolean = false,
    @SerialName("ensure_existing") val ensureExisting: Boolean = false
)

@Serializable
data class DriveCreateFileRequest(
    @SerialName("parent_path") val parentPath: String,
    val name: String,
    @SerialName("on_conflict") val onConflict: String = "rename"
)

@Serializable
data class VfsRenameRequest(
    val path: String,
    @SerialName("new_name") val newName: String
)

@Serializable
data class VfsMoveRequest(
    @SerialName("src_path") val srcPath: String,
    @SerialName("dst_dir") val dstDir: String,
    @SerialName("on_conflict") val onConflict: String = "rename"
)

@Serializable
data class VfsCopyRequest(
    @SerialName("src_path") val srcPath: String,
    @SerialName("dst_dir") val dstDir: String,
    @SerialName("on_conflict") val onConflict: String = "rename"
)

@Serializable
data class VfsDeleteRequest(
    val path: String,
    @SerialName("confirm_name") val confirmName: String
)

@Serializable
data class QuickAccessUpsertRequestDto(
    @SerialName("drive_id") val driveId: String,
    val path: String,
    val name: String,
    @SerialName("is_dir") val isDir: Boolean,
    val category: String = "other",
    val size: Long = 0L,
    @SerialName("in_crypt_scope") val inCryptScope: Boolean = false
)

@Serializable
data class SearchHitDto(
    @SerialName("drive_id") val driveId: String = "",
    val drive: String = "",
    val name: String = "",
    val path: String = "",
    val size: Long = 0L,
    @SerialName("mod_time") val modTime: Long = 0L,
    @SerialName("is_dir") val isDir: Boolean = false,
    val category: String = "other",
    val source: String = ""
)

@Serializable
data class SearchSourceStatusDto(
    @SerialName("drive_id") val driveId: String = "",
    val drive: String = "",
    val source: String = "",
    val degraded: Boolean = false,
    val skipped: Boolean = false,
    val reason: String = ""
)

@Serializable
data class SearchResponseDto(
    val query: String = "",
    val scope: String = "all",
    val hits: List<SearchHitDto> = emptyList(),
    val sources: List<SearchSourceStatusDto> = emptyList()
)

@Serializable
data class DriveSubtitleTrackDto(
    val name: String = "",
    val path: String = "",
    val ext: String = "",
    val label: String = "",
    val lang: String = "und"
)

@Serializable
data class DriveSubtitlesResponseDto(
    val ok: Boolean = false,
    val tracks: List<DriveSubtitleTrackDto> = emptyList()
)

@Serializable
data class MediaProgressDto(
    val ok: Boolean = false,
    @SerialName("drive_id") val driveId: String = "",
    val path: String = "",
    @SerialName("position_sec") val positionSec: Double = 0.0,
    @SerialName("duration_sec") val durationSec: Double = 0.0,
    @SerialName("updated_at") val updatedAt: Long = 0L
)

@Serializable
data class SaveMediaProgressRequest(
    @SerialName("drive_id") val driveId: String,
    val path: String,
    @SerialName("position_sec") val positionSec: Double,
    @SerialName("duration_sec") val durationSec: Double,
    @SerialName("poster_path") val posterPath: String = ""
)

@Serializable
data class MediaPrefsDto(
    @SerialName("playback_rate") val playbackRate: Double = 1.0,
    @SerialName("auto_play_next") val autoPlayNext: Boolean = true,
    @SerialName("subtitle_lang") val subtitleLang: String = "zh",
    val volume: Double = 1.0
)

@Serializable
data class SaveDriveTextRequest(
    val path: String,
    val content: String,
    @SerialName("expected_mod_time") val expectedModTime: Long = 0L,
    @SerialName("expected_size") val expectedSize: Long? = null,
    val force: Boolean = false
)

@Serializable
data class SaveDriveTextResponseDto(
    val ok: Boolean = false,
    val path: String = "",
    val size: Long = 0L,
    @SerialName("mod_time") val modTime: Long = 0L
)

@Serializable
data class DriveConnectMethodOptionDto(
    val method: String = "",
    val label: String = "",
    val hint: String = "",
    @SerialName("stability_note") val stabilityNote: String = ""
)

@Serializable
data class DriveConnectProviderDto(
    val driver: String = "",
    val name: String = "",
    val tier: String = "extended",
    val tagline: String = "",
    val experimental: Boolean = false,
    @SerialName("stability_tier") val stabilityTier: String = "",
    @SerialName("credential_tip") val credentialTip: String = "",
    @SerialName("primary_method") val primaryMethod: String = "",
    @SerialName("primary_label") val primaryLabel: String = "",
    @SerialName("primary_hint") val primaryHint: String = "",
    @SerialName("fallback_methods") val fallbackMethods: List<DriveConnectMethodOptionDto> = emptyList(),
    @SerialName("needs_proxy") val needsProxy: Boolean = false,
    @SerialName("requires_online_opt_in") val requiresOnlineOptIn: Boolean = false,
    @SerialName("supports_root_dir") val supportsRootDir: Boolean = true,
    @SerialName("supports_backup_driver") val supportsBackupDriver: Boolean = false
)

@Serializable
data class DriveConnectCatalogResponseDto(
    @SerialName("client_platform") val clientPlatform: String = "android",
    val primary: List<DriveConnectProviderDto> = emptyList(),
    val extended: List<DriveConnectProviderDto> = emptyList(),
    @SerialName("free_letters") val freeLetters: List<String> = emptyList(),
    @SerialName("developer_mode") val developerMode: Boolean = false
)

@Serializable
data class DriveConnectSessionDto(
    @SerialName("connect_id") val connectId: String = "",
    val kind: String = "",
    @SerialName("session_id") val sessionId: String = "",
    val driver: String = "",
    val method: String = "",
    val state: String = "",
    val message: String = "",
    @SerialName("qr_data_url") val qrDataUrl: String = "",
    @SerialName("auth_url") val authUrl: String = "",
    @SerialName("redirect_uri") val redirectUri: String = "",
    @SerialName("deliver_url") val deliverUrl: String = "",
    @SerialName("ipc_key") val ipcKey: String = "",
    @SerialName("capture_origins") val captureOrigins: List<String> = emptyList(),
    @SerialName("proxy_url") val proxyUrl: String = "",
    @SerialName("proxy_auto_detected") val proxyAutoDetected: Boolean = false,
    @SerialName("used_private_oauth") val usedPrivateOAuth: Boolean = false,
    @SerialName("root_dir") val rootDir: String = "/",
    @SerialName("account_id") val accountId: String = "",
    @SerialName("mounted_letter") val mountedLetter: String = ""
)

@Serializable
data class DriveConnectStartRequest(
    val driver: String,
    val method: String,
    val label: String? = null,
    @SerialName("root_dir") val rootDir: String = "/",
    val proxy: String? = null,
    @SerialName("use_proxy") val useProxy: Boolean? = null,
    @SerialName("use_online_api") val useOnlineApi: Boolean = false,
    @SerialName("use_web_fallback") val useWebFallback: Boolean = false,
    @SerialName("headless_qr") val headlessQr: Boolean? = null,
    @SerialName("enable_backup") val enableBackup: Boolean? = null,
    @SerialName("auto_mount") val autoMount: Boolean = true,
    val profile: String = "stream",
    val region: String? = null,
    @SerialName("yun139_type") val yun139Type: String? = null,
    val phone: String? = null,
    val username: String? = null,
    val password: String? = null,
    @SerialName("open_browser") val openBrowser: Boolean = false,
    @SerialName("pasted_input") val pastedInput: String? = null,
    val addition: JsonObject? = null
)

@Serializable
data class DriveConnectVerifyRequest(
    @SerialName("sms_code") val smsCode: String? = null,
    @SerialName("pasted_input") val pastedInput: String? = null
)

@Serializable
data class ValidatePresetDirRequest(
    val driver: String,
    @SerialName("root_dir") val rootDir: String
)

@Serializable
data class ValidatePresetDirResponseDto(
    val valid: Boolean = false,
    @SerialName("normalized_path") val normalizedPath: String = "/",
    val exists: Boolean = false,
    @SerialName("is_dir") val isDir: Boolean = false,
    val message: String = ""
)

@Serializable
data class OAuthAppStatusDto(
    val driver: String = "",
    @SerialName("driver_title") val driverTitle: String = "",
    val configured: Boolean = false,
    @SerialName("built_in") val builtIn: Boolean = false,
    @SerialName("client_id_mask") val clientIdMask: String = "",
    @SerialName("updated_at") val updatedAt: Long = 0L
)

@Serializable
data class OAuthAppsListResponseDto(
    val apps: List<OAuthAppStatusDto> = emptyList()
)

@Serializable
data class OAuthAppSaveRequest(
    val driver: String,
    @SerialName("client_id") val clientId: String,
    @SerialName("client_secret") val clientSecret: String
)

@Serializable
data class OAuthAppMutationResponseDto(
    val ok: Boolean = false,
    val app: OAuthAppStatusDto = OAuthAppStatusDto()
)

@Serializable
data class ProxyDetectResponseDto(
    val found: Boolean = false,
    val recommended: String = "",
    @SerialName("latency_ms") val latencyMs: Long = 0L,
    @SerialName("elapsed_ms") val elapsedMs: Long = 0L
)

@Serializable
data class CreateAccountRequest(
    val driver: String,
    val label: String = "",
    val proxy: String = "",
    @SerialName("auto_mount") val autoMount: Boolean = true,
    val profile: String = "stream",
    val addition: JsonObject
)

@Serializable
data class CreateAccountResponseDto(
    val id: String = "",
    @SerialName("mounted_letter") val mountedLetter: String = ""
)

@Serializable
data class XferSpeedTierRequest(
    val tier: String
)

@Serializable
data class XferSpeedTierResponseDto(
    val tier: String = "normal",
    val multiplier: Double = 1.0,
    @SerialName("active_chunk_workers") val activeChunkWorkers: Int = 0
)

@Serializable
data class XferRateLimitsDto(
    @SerialName("global_upload_bps") val globalUploadBps: Long = 0L,
    @SerialName("global_download_bps") val globalDownloadBps: Long = 0L,
    @SerialName("task_limits") val taskLimits: Map<String, Long> = emptyMap()
)

@Serializable
data class SetXferRateLimitsRequest(
    @SerialName("global_upload_bps") val globalUploadBps: Long? = null,
    @SerialName("global_download_bps") val globalDownloadBps: Long? = null
)

@Serializable
data class SetXferTaskLimitRequest(
    @SerialName("limit_bps") val limitBps: Long
)

@Serializable
data class XferNetworkPolicyDto(
    @SerialName("wifi_only") val wifiOnly: Boolean = false,
    @SerialName("network_type") val networkType: String = "unknown",
    val metered: Boolean = false,
    @SerialName("paused_by_network") val pausedByNetwork: Boolean = false,
    val blocked: Boolean = false
)

@Serializable
data class SetXferNetworkPolicyRequest(
    @SerialName("wifi_only") val wifiOnly: Boolean
)

@Serializable
data class MobilePhotoBackupConfigDto(
    val id: String = "",
    @SerialName("account_id") val accountId: String = "",
    @SerialName("target_dir") val targetDir: String = "",
    @SerialName("source_dirs") val sourceDirs: List<String> = emptyList(),
    @SerialName("wifi_only") val wifiOnly: Boolean = true,
    @SerialName("charging_only") val chargingOnly: Boolean = false,
    @SerialName("battery_min_pct") val batteryMinPct: Int = 20,
    @SerialName("interval_min") val intervalMin: Int = 30,
    val enabled: Boolean = false,
    @SerialName("last_scan_at") val lastScanAt: Long = 0L,
    @SerialName("uploaded_count") val uploadedCount: Int = 0,
    @SerialName("skipped_count") val skippedCount: Int = 0,
    @SerialName("last_err") val lastErr: String = "",
    @SerialName("updated_at") val updatedAt: Long = 0L
)

@Serializable
data class MobilePhotoBackupResponseDto(
    val config: MobilePhotoBackupConfigDto? = null
)

@Serializable
data class SaveMobilePhotoBackupRequest(
    val id: String = "",
    @SerialName("account_id") val accountId: String,
    @SerialName("target_dir") val targetDir: String,
    @SerialName("source_dirs") val sourceDirs: List<String>,
    @SerialName("wifi_only") val wifiOnly: Boolean,
    @SerialName("charging_only") val chargingOnly: Boolean,
    @SerialName("battery_min_pct") val batteryMinPct: Int,
    @SerialName("interval_min") val intervalMin: Int,
    val enabled: Boolean
)

@Serializable
data class RunMobilePhotoBackupRequest(
    @SerialName("source_dirs") val sourceDirs: List<String>? = null
)

@Serializable
data class RunMobilePhotoBackupResponseDto(
    val uploaded: Int = 0,
    val skipped: Int = 0,
    val err: String = "",
    @SerialName("blocked_reason") val blockedReason: String = ""
)

@Serializable
data class VaultMasterPasswordRequest(
    val action: String,
    @SerialName("current_password") val currentPassword: String = "",
    @SerialName("new_password") val newPassword: String = ""
)

@Serializable
data class DetectedShareDto(
    val provider: String = "",
    @SerialName("driver_name") val driverName: String = "",
    @SerialName("display_name") val displayName: String = "",
    @SerialName("share_id") val shareId: String = "",
    @SerialName("clean_url") val cleanUrl: String = "",
    val passcode: String = "",
    @SerialName("supports_parse") val supportsParse: Boolean = false,
    @SerialName("supports_direct_link") val supportsDirectLink: Boolean = false,
    @SerialName("supports_temp_mount") val supportsTempMount: Boolean = false,
    @SerialName("supports_save_to_cloud") val supportsSaveToCloud: Boolean = false,
    val notice: String = ""
)

@Serializable
data class ShareNodeDto(
    val fid: String = "",
    @SerialName("share_fid_token") val shareFidToken: String = "",
    val name: String = "",
    val size: Long = 0L,
    @SerialName("is_dir") val isDir: Boolean = false,
    @SerialName("mod_time") val modTime: String = ""
)

@Serializable
data class ShareParseRequest(
    @SerialName("session_id") val sessionId: String = "",
    @SerialName("raw_text") val rawText: String = "",
    val passcode: String = "",
    @SerialName("account_id") val accountId: String = "",
    @SerialName("parent_fid") val parentFid: String = "",
    @SerialName("parent_dir") val parentDir: String = "/"
)

@Serializable
data class ShareParseResponseDto(
    val detected: DetectedShareDto? = null,
    val supported: Boolean = false,
    @SerialName("session_id") val sessionId: String = "",
    val title: String = "",
    val author: String = "",
    val entries: List<ShareNodeDto> = emptyList()
)

@Serializable
data class ShareSaveRequest(
    @SerialName("session_id") val sessionId: String,
    @SerialName("account_id") val accountId: String,
    @SerialName("to_pdir_fid") val toPdirFid: String = "0",
    val fids: List<String>
)

@Serializable
data class ShareSaveResponseDto(
    val ok: Boolean = false,
    @SerialName("task_id") val taskId: String = ""
)

@Serializable
data class ShareDirectLinkRequest(
    @SerialName("session_id") val sessionId: String,
    @SerialName("account_id") val accountId: String,
    val fid: String
)

@Serializable
data class ShareExportBundleDto(
    val url: String = "",
    @SerialName("file_name") val fileName: String = "",
    @SerialName("curl_command") val curlCommand: String = ""
)

@Serializable
data class ShareDirectLinkResponseDto(
    val export: ShareExportBundleDto = ShareExportBundleDto()
)

@Serializable
data class TempShareMountDto(
    val id: String = "",
    @SerialName("account_id") val accountId: String = "",
    val provider: String = "",
    @SerialName("share_id") val shareId: String = "",
    @SerialName("clean_url") val cleanUrl: String = "",
    val passcode: String = "",
    val title: String = "",
    @SerialName("vfs_path") val vfsPath: String = "",
    val letter: String = "",
    @SerialName("created_at") val createdAt: Long = 0L,
    @SerialName("expires_at") val expiresAt: Long = 0L,
    val active: Boolean = false
)

@Serializable
data class ShareSettingsResponseDto(
    @SerialName("direct_link_opt_in") val directLinkOptIn: Boolean = false,
    @SerialName("temp_mounts") val tempMounts: List<TempShareMountDto> = emptyList()
)

@Serializable
data class SaveShareSettingsRequest(
    @SerialName("direct_link_opt_in") val directLinkOptIn: Boolean,
    @SerialName("confirm_tos_risk") val confirmTosRisk: Boolean
)

@Serializable
data class SaveShareSettingsResponseDto(
    @SerialName("direct_link_opt_in") val directLinkOptIn: Boolean = false
)

@Serializable
data class CreateTempShareMountRequest(
    @SerialName("session_id") val sessionId: String = "",
    @SerialName("raw_text") val rawText: String = "",
    val passcode: String = "",
    @SerialName("account_id") val accountId: String
)

@Serializable
data class PinOfflineCacheRequest(
    @SerialName("account_id") val accountId: String,
    @SerialName("vfs_path") val vfsPath: String
)

@Serializable
data class PinOfflineCacheResponseDto(
    val item: OfflineCacheItemDto = OfflineCacheItemDto()
)

@Serializable
data class SyncOfflineCacheRequest(
    val id: String = ""
)

@Serializable
data class SyncOfflineCacheResponseDto(
    val synced: Int = 0,
    val evicted: Int = 0,
    @SerialName("used_bytes") val usedBytes: Long = 0L
)

@Serializable
data class DeleteOfflineCacheResponseDto(
    val ok: Boolean = false,
    @SerialName("used_bytes") val usedBytes: Long = 0L
)

@Serializable
data class RomGuideDto(
    @SerialName("vendor_key") val vendorKey: String = "",
    @SerialName("display_name") val displayName: String = "",
    val summary: String = "",
    @SerialName("primary_intent") val primaryIntent: String = "",
    @SerialName("vendor_component") val vendorComponent: String = "",
    val steps: List<String> = emptyList()
)

@Serializable
data class RomGuidesResponseDto(
    val matched: RomGuideDto = RomGuideDto(),
    val guides: List<RomGuideDto> = emptyList()
)

@Serializable
data class MigrationExportRequest(
    val passphrase: String
)

@Serializable
data class MigrationImportSummaryDto(
    @SerialName("conflict_policy") val conflictPolicy: String = "skip",
    @SerialName("accounts_restored") val accountsRestored: Int = 0,
    @SerialName("accounts_skipped") val accountsSkipped: Int = 0,
    @SerialName("mounts_restored") val mountsRestored: Int = 0,
    @SerialName("backups_restored") val backupsRestored: Int = 0,
    @SerialName("union_pools_restored") val unionPoolsRestored: Int = 0,
    @SerialName("auto_rules_restored") val autoRulesRestored: Int = 0,
    @SerialName("trash_items_restored") val trashItemsRestored: Int = 0,
    @SerialName("sync_pairs_restored") val syncPairsRestored: Int = 0,
    @SerialName("mobile_photo_backup_restored") val mobilePhotoBackupRestored: Boolean = false,
    @SerialName("console_shares_restored") val consoleSharesRestored: Int = 0,
    @SerialName("prefs_restored") val prefsRestored: Int = 0,
    @SerialName("vault_domains_sealed") val vaultDomainsSealed: List<String> = emptyList()
)

@Serializable
data class RecentMediaProgressItemDto(
    @SerialName("drive_id") val driveId: String = "",
    @SerialName("drive_label") val driveLabel: String = "",
    val path: String = "",
    @SerialName("file_name") val fileName: String = "",
    @SerialName("position_sec") val positionSec: Double = 0.0,
    @SerialName("duration_sec") val durationSec: Double = 0.0,
    @SerialName("poster_path") val posterPath: String = "",
    @SerialName("updated_at") val updatedAt: Long = 0L
)

@Serializable
data class RecentMediaProgressResponseDto(
    val ok: Boolean = false,
    val items: List<RecentMediaProgressItemDto> = emptyList()
)

@Serializable
data class MediaMetaItemDto(
    @SerialName("drive_id") val driveId: String = "",
    val path: String = "",
    @SerialName("position_sec") val positionSec: Double = 0.0,
    @SerialName("duration_sec") val durationSec: Double = 0.0,
    val completed: Boolean = false,
    @SerialName("poster_path") val posterPath: String = "",
    @SerialName("updated_at") val updatedAt: Long = 0L
)

@Serializable
data class MediaMetaResponseDto(
    val ok: Boolean = false,
    val items: List<MediaMetaItemDto> = emptyList()
)

@Serializable
data class QuickAccessOrderKeyDto(
    @SerialName("drive_id") val driveId: String,
    val path: String
)

@Serializable
data class QuickAccessReorderRequestDto(
    val items: List<QuickAccessOrderKeyDto>
)

@Serializable
data class UpdateSettingsDto(
    @SerialName("current_version") val currentVersion: String = "",
    @SerialName("git_commit") val gitCommit: String = "",
    @SerialName("release_api_url") val releaseApiUrl: String = "",
    @SerialName("effective_url") val effectiveUrl: String = "",
    @SerialName("use_proxy") val useProxy: Boolean = false,
    @SerialName("last_checked_at") val lastCheckedAt: Long = 0L,
    @SerialName("last_status") val lastStatus: String = "",
    @SerialName("last_latest_version") val lastLatestVersion: String = "",
    @SerialName("last_release_url") val lastReleaseUrl: String = "",
    @SerialName("last_message") val lastMessage: String = ""
)

@Serializable
data class UpdateCheckResultDto(
    val status: String = "",
    @SerialName("current_version") val currentVersion: String = "",
    @SerialName("latest_version") val latestVersion: String = "",
    @SerialName("has_update") val hasUpdate: Boolean = false,
    @SerialName("release_url") val releaseUrl: String = "",
    @SerialName("release_notes") val releaseNotes: String = "",
    @SerialName("published_at") val publishedAt: String = "",
    @SerialName("checked_at") val checkedAt: Long = 0L,
    @SerialName("effective_url") val effectiveUrl: String = "",
    val message: String = "",
    @SerialName("android_tv_arm64_url") val androidTvArm64Url: String = "",
    @SerialName("android_tv_armeabi_url") val androidTvArmeabiUrl: String = ""
)

// ---- A2-01 云端相册时间轴与纯内存 EXIF ----

@Serializable
data class AlbumTimelineItemDto(
    val path: String = "",
    val name: String = "",
    val size: Long = 0L,
    val mtime: Long = 0L,
    @SerialName("taken_at") val takenAt: Long = 0L
)

@Serializable
data class AlbumTimelineGroupDto(
    @SerialName("date_key") val dateKey: String = "",
    val label: String = "",
    val items: List<AlbumTimelineItemDto> = emptyList()
)

@Serializable
data class AlbumTimelineResponseDto(
    val groups: List<AlbumTimelineGroupDto> = emptyList(),
    @SerialName("encrypted_isolated") val encryptedIsolated: Boolean = false
)

@Serializable
data class PhotoExifDto(
    val make: String = "",
    val model: String = "",
    @SerialName("date_time_original") val dateTimeOriginal: String = "",
    val orientation: Int = 0,
    @SerialName("focal_length") val focalLength: String = "",
    @SerialName("f_number") val fNumber: String = "",
    val iso: Int = 0
)

@Serializable
data class PhotoExifResponseDto(
    val exif: PhotoExifDto = PhotoExifDto(),
    val supported: Boolean = false
)

// ---- A2-02 局域网 DLNA 投屏 ----

@Serializable
data class DlnaDeviceDto(
    val udn: String = "",
    @SerialName("friendly_name") val friendlyName: String = "",
    @SerialName("control_url") val controlUrl: String = "",
    @SerialName("host_ip") val hostIp: String = ""
)

@Serializable
data class DlnaDevicesResponseDto(
    val devices: List<DlnaDeviceDto> = emptyList()
)

@Serializable
data class DlnaCastRequest(
    @SerialName("control_url") val controlUrl: String,
    @SerialName("drive_id") val driveId: String,
    val path: String,
    @SerialName("subtitle_path") val subtitlePath: String = ""
)

@Serializable
data class DlnaCastResponseDto(
    val ok: Boolean = false,
    @SerialName("stream_url") val streamUrl: String = "",
    @SerialName("subtitle_url") val subtitleUrl: String = ""
)

@Serializable
data class DlnaControlRequest(
    @SerialName("control_url") val controlUrl: String,
    val action: String,
    @SerialName("position_sec") val positionSec: Int? = null
)

@Serializable
data class DlnaControlResponseDto(
    val ok: Boolean = false,
    @SerialName("duration_sec") val durationSec: Int = 0,
    @SerialName("position_sec") val positionSec: Int = 0
)

// ---- A2-03 双轨回收站、删除门控与云端压缩包 ----

@Serializable
data class TrashItemDto(
    val id: String = "",
    @SerialName("account_id") val accountId: String = "",
    val track: String = "",
    @SerialName("is_encrypted") val isEncrypted: Boolean = false,
    val locked: Boolean = false,
    @SerialName("display_name") val displayName: String = "",
    @SerialName("orig_vfs_path") val origVfsPath: String = "",
    @SerialName("trash_vfs_path") val trashVfsPath: String = "",
    @SerialName("size_bytes") val sizeBytes: Long = 0L,
    @SerialName("is_dir") val isDir: Boolean = false,
    @SerialName("deleted_at") val deletedAt: Long = 0L,
    @SerialName("expires_at") val expiresAt: Long = 0L
)

@Serializable
data class TrashListResponseDto(
    val items: List<TrashItemDto> = emptyList(),
    @SerialName("allow_delete") val allowDelete: Boolean = false
)

@Serializable
data class TrashRestoreRequest(
    val ids: List<String>,
    @SerialName("on_conflict") val onConflict: String = "rename"
)

@Serializable
data class TrashRestoreResponseDto(
    val ok: Boolean = false,
    val restored: Int = 0,
    @SerialName("restored_paths") val restoredPaths: List<String> = emptyList()
)

@Serializable
data class TrashPurgeRequest(
    val ids: List<String>
)

@Serializable
data class TrashPurgeResponseDto(
    val ok: Boolean = false,
    val purged: Int = 0
)

@Serializable
data class VfsSettingsDto(
    @SerialName("allow_delete") val allowDelete: Boolean = false
)

@Serializable
data class ArchiveEntryDto(
    val name: String = "",
    val path: String = "",
    val size: Long = 0L,
    @SerialName("compressed_size") val compressedSize: Long = 0L,
    @SerialName("is_dir") val isDir: Boolean = false,
    @SerialName("mod_time") val modTime: Long = 0L
)

@Serializable
data class ArchiveListResponseDto(
    val ok: Boolean = false,
    @SerialName("drive_id") val driveId: String = "",
    @SerialName("archive_path") val archivePath: String = "",
    val format: String = "",
    val truncated: Boolean = false,
    val entries: List<ArchiveEntryDto> = emptyList(),
    @SerialName("bytes_read") val bytesRead: Long = 0L,
    @SerialName("range_calls") val rangeCalls: Long = 0L
)

@Serializable
data class ArchiveExtractRequest(
    @SerialName("archive_path") val archivePath: String,
    val entries: List<String>,
    @SerialName("target_kind") val targetKind: String = "cloud",
    @SerialName("target_drive_id") val targetDriveId: String = "",
    @SerialName("target_dir") val targetDir: String = "/",
    @SerialName("on_conflict") val onConflict: String = "rename"
)

@Serializable
data class ArchiveExtractResponseDto(
    val ok: Boolean = false,
    @SerialName("batch_id") val batchId: String = "",
    val extracted: Int = 0,
    val skipped: Int = 0,
    @SerialName("target_dir") val targetDir: String = ""
)

// ---- A2-04 局域网配对、全局/单盘代理设置、操作日志 ----

@Serializable
data class LanCandidatesResponseDto(
    @SerialName("gateway_addr") val gatewayAddr: String = "",
    val candidates: List<String> = emptyList(),
    @SerialName("lan_notice") val lanNotice: String = "",
    @SerialName("lan_enabled") val lanEnabled: Boolean = false,
    @SerialName("lan_base_url") val lanBaseUrl: String = "",
    @SerialName("source_code_path") val sourceCodePath: String = ""
)

@Serializable
data class CreatePairQrRequest(
    @SerialName("target_url") val targetUrl: String = "",
    val label: String = "",
    @SerialName("ttl_minutes") val ttlMinutes: Int = 15,
    @SerialName("read_only") val readOnly: Boolean = true
)

@Serializable
data class CreatePairQrResponseDto(
    @SerialName("pair_uri") val pairUri: String = "",
    @SerialName("qr_data_url") val qrDataUrl: String = "",
    @SerialName("dav_url") val davUrl: String = "",
    val label: String = "",
    @SerialName("expires_at") val expiresAt: Long = 0L,
    @SerialName("lan_notice") val lanNotice: String = "",
    @SerialName("lan_enabled") val lanEnabled: Boolean = false,
    @SerialName("read_only") val readOnly: Boolean = true,
    @SerialName("source_code_path") val sourceCodePath: String = ""
)

@Serializable
data class ImportPairQrRequest(
    @SerialName("qr_text") val qrText: String,
    @SerialName("read_only") val readOnly: Boolean? = null
)

@Serializable
data class PairedPeerDto(
    val id: String = "",
    val label: String = "",
    @SerialName("dav_url") val davUrl: String = "",
    val user: String = "",
    @SerialName("vfs_path") val vfsPath: String = "",
    @SerialName("read_only") val readOnly: Boolean = true,
    val mounted: Boolean = false,
    @SerialName("mount_error") val mountError: String = "",
    @SerialName("paired_at") val pairedAt: Long = 0L,
    @SerialName("lan_notice") val lanNotice: String = ""
)

@Serializable
data class ImportPairQrResponseDto(
    val peer: PairedPeerDto = PairedPeerDto()
)

@Serializable
data class PairedPeersResponseDto(
    val peers: List<PairedPeerDto> = emptyList()
)

@Serializable
data class DriveProxyRouteDto(
    @SerialName("drive_id") val driveId: String = "",
    val name: String = "",
    val driver: String = "",
    @SerialName("driver_title") val driverTitle: String = "",
    @SerialName("proxy_mode") val proxyMode: String = "direct",
    @SerialName("custom_proxy") val customProxy: String = "",
    @SerialName("effective_proxy") val effectiveProxy: String = "",
    @SerialName("use_proxy") val useProxy: Boolean = false
)

@Serializable
data class GlobalProxySettingsDto(
    val enabled: Boolean = false,
    val type: String = "http",
    val host: String = "",
    val port: Int = 0,
    val username: String = "",
    @SerialName("has_auth_pass") val hasAuthPass: Boolean = false,
    @SerialName("proxied_drive_ids") val proxiedDriveIds: List<String> = emptyList(),
    @SerialName("effective_url") val effectiveUrl: String = "",
    val drives: List<DriveProxyRouteDto> = emptyList()
)

@Serializable
data class GlobalProxyUpdateRequest(
    val enabled: Boolean,
    val type: String = "http",
    val host: String = "",
    val port: Int = 0,
    val username: String = "",
    @SerialName("auth_pass") val authPass: String = "",
    @SerialName("clear_auth_pass") val clearAuthPass: Boolean = false,
    @SerialName("proxied_drive_ids") val proxiedDriveIds: List<String>? = null,
    @SerialName("drive_modes") val driveModes: Map<String, String>? = null
)

@Serializable
data class ProxyTestRequest(
    @SerialName("proxy_url") val proxyUrl: String = "",
    val type: String = "",
    val host: String = "",
    val port: Int = 0,
    val username: String = "",
    @SerialName("auth_pass") val authPass: String = "",
    @SerialName("target_url") val targetUrl: String = ""
)

@Serializable
data class ProxyTestResponseDto(
    val reachable: Boolean = false,
    @SerialName("latency_ms") val latencyMs: Long = 0L,
    @SerialName("status_code") val statusCode: Int = 0,
    @SerialName("target_url") val targetUrl: String = "",
    val message: String = ""
)

@Serializable
data class PatchDriveSettingsRequest(
    val name: String? = null,
    @SerialName("volume_name") val volumeName: String? = null,
    @SerialName("auto_mount") val autoMount: Boolean? = null,
    @SerialName("read_only") val readOnly: Boolean? = null,
    val profile: String? = null,
    @SerialName("link_mode") val linkMode: String? = null,
    val proxy: String? = null,
    @SerialName("proxy_mode") val proxyMode: String? = null
)

@Serializable
data class PatchDriveSettingsResponseDto(
    val ok: Boolean = false,
    val drive: DriveEntityDto = DriveEntityDto()
)

@Serializable
data class OpLogItemDto(
    val id: Long = 0L,
    @SerialName("batch_id") val batchId: String = "",
    @SerialName("op_type") val opType: String = "",
    @SerialName("src_path") val srcPath: String = "",
    @SerialName("dst_path") val dstPath: String = "",
    val status: String = "",
    @SerialName("err_msg") val errMsg: String = "",
    val ts: Long = 0L
)

@Serializable
data class OpLogListResponseDto(
    val items: List<OpLogItemDto> = emptyList(),
    val total: Int = 0
)

@Serializable
data class OpLogRetryResponseDto(
    val ok: Boolean = false,
    val error: String = "",
    val item: OpLogItemDto = OpLogItemDto()
)

// ---- A3-01 目录差异对比 ----

@Serializable
data class FolderDiffRequest(
    @SerialName("left_kind") val leftKind: String,
    @SerialName("left_path") val leftPath: String,
    @SerialName("right_kind") val rightKind: String,
    @SerialName("right_path") val rightPath: String,
    @SerialName("max_depth") val maxDepth: Int = 12,
    @SerialName("sync_direction") val syncDirection: String = "",
    @SerialName("sync_paths") val syncPaths: List<String> = emptyList(),
    @SerialName("on_conflict") val onConflict: String = ""
)

@Serializable
data class FolderDiffItemDto(
    @SerialName("rel_path") val relPath: String = "",
    @SerialName("is_dir") val isDir: Boolean = false,
    val category: String = "",
    @SerialName("left_size") val leftSize: Long = 0L,
    @SerialName("right_size") val rightSize: Long = 0L,
    @SerialName("left_mtime") val leftMtime: Long = 0L,
    @SerialName("right_mtime") val rightMtime: Long = 0L
)

@Serializable
data class FolderDiffResponseDto(
    val ok: Boolean = false,
    val queued: Int = 0,
    val items: List<FolderDiffItemDto> = emptyList(),
    val truncated: Boolean = false
)

// ---- A3-02 受控三方双向同步 ----

@Serializable
data class SyncPairDto(
    val id: String = "",
    val name: String = "",
    @SerialName("local_dir") val localDir: String = "",
    @SerialName("account_id") val accountId: String = "",
    @SerialName("remote_dir") val remoteDir: String = "",
    @SerialName("device_id") val deviceId: String = "",
    @SerialName("conflict_policy") val conflictPolicy: String = "keep_both",
    @SerialName("delete_policy") val deletePolicy: String = "trash_only",
    @SerialName("ignore_rules") val ignoreRules: String = "",
    @SerialName("schedule_cron") val scheduleCron: String = "*/15 * * * *",
    @SerialName("wifi_only") val wifiOnly: Boolean = false,
    val enabled: Boolean = true,
    @SerialName("last_run_at") val lastRunAt: Long = 0L,
    @SerialName("last_status") val lastStatus: String = "",
    @SerialName("last_summary") val lastSummary: String = "",
    @SerialName("created_at") val createdAt: Long = 0L,
    @SerialName("updated_at") val updatedAt: Long = 0L
)

@Serializable
data class SyncPairsListResponseDto(
    val pairs: List<SyncPairDto> = emptyList()
)

@Serializable
data class SyncPairMutationResponseDto(
    val pair: SyncPairDto = SyncPairDto()
)

@Serializable
data class SyncPairUpsertRequest(
    val name: String? = null,
    @SerialName("local_dir") val localDir: String? = null,
    @SerialName("account_id") val accountId: String? = null,
    @SerialName("remote_dir") val remoteDir: String? = null,
    @SerialName("device_id") val deviceId: String? = null,
    @SerialName("conflict_policy") val conflictPolicy: String? = null,
    @SerialName("delete_policy") val deletePolicy: String? = null,
    @SerialName("ignore_rules") val ignoreRules: String? = null,
    @SerialName("schedule_cron") val scheduleCron: String? = null,
    @SerialName("wifi_only") val wifiOnly: Boolean? = null,
    val enabled: Boolean? = null
)

@Serializable
data class SyncPlanActionDto(
    @SerialName("rel_path") val relPath: String = "",
    @SerialName("is_dir") val isDir: Boolean = false,
    val action: String = "",
    val reason: String = "",
    @SerialName("local_size") val localSize: Long = 0L,
    @SerialName("remote_size") val remoteSize: Long = 0L
)

@Serializable
data class SyncRunReportDto(
    @SerialName("pair_id") val pairId: String = "",
    @SerialName("dry_run") val dryRun: Boolean = false,
    val pushed: Int = 0,
    val pulled: Int = 0,
    val trashed: Int = 0,
    val deleted: Int = 0,
    val conflicts: Int = 0,
    val skipped: Int = 0,
    @SerialName("skipped_network") val skippedNetwork: Boolean = false,
    val status: String = "",
    val summary: String = "",
    val actions: List<SyncPlanActionDto> = emptyList(),
    @SerialName("started_at") val startedAt: Long = 0L,
    @SerialName("finished_at") val finishedAt: Long = 0L
)

@Serializable
data class SyncConflictDto(
    val id: String = "",
    @SerialName("pair_id") val pairId: String = "",
    @SerialName("rel_path") val relPath: String = "",
    @SerialName("conflict_path") val conflictPath: String = "",
    val side: String = "",
    val reason: String = "",
    val resolved: Boolean = false,
    @SerialName("created_at") val createdAt: Long = 0L
)

@Serializable
data class SyncConflictsListResponseDto(
    val conflicts: List<SyncConflictDto> = emptyList()
)

@Serializable
data class SyncConflictResolveResponseDto(
    val conflict: SyncConflictDto = SyncConflictDto()
)

// ---- A3-03 单向增量备份 ----

@Serializable
data class BackupJobDto(
    val id: String = "",
    @SerialName("account_id") val accountId: String = "",
    val label: String = "",
    @SerialName("local_dir") val localDir: String = "",
    @SerialName("remote_vfs_dir") val remoteVfsDir: String = "",
    @SerialName("source_kind") val sourceKind: String = "local",
    @SerialName("source_account_id") val sourceAccountId: String = "",
    @SerialName("source_vfs_dir") val sourceVfsDir: String = "",
    val enabled: Boolean = true,
    @SerialName("last_run_at") val lastRunAt: Long = 0L,
    @SerialName("last_status") val lastStatus: String = "",
    @SerialName("created_at") val createdAt: Long = 0L,
    @SerialName("schedule_cron") val scheduleCron: String = "",
    @SerialName("delete_policy") val deletePolicy: String = "keep",
    @SerialName("ignore_rules") val ignoreRules: String = "",
    @SerialName("verify_hash") val verifyHash: Boolean = true,
    @SerialName("wifi_only") val wifiOnly: Boolean = false
)

@Serializable
data class BackupJobsListResponseDto(
    val jobs: List<BackupJobDto> = emptyList()
)

@Serializable
data class SaveBackupJobRequest(
    val id: String = "",
    @SerialName("account_id") val accountId: String,
    val label: String,
    @SerialName("local_dir") val localDir: String = "",
    @SerialName("remote_vfs_dir") val remoteVfsDir: String,
    @SerialName("source_kind") val sourceKind: String = "local",
    @SerialName("source_account_id") val sourceAccountId: String = "",
    @SerialName("source_vfs_dir") val sourceVfsDir: String = "",
    val enabled: Boolean = true,
    @SerialName("run_now") val runNow: Boolean = false,
    @SerialName("schedule_cron") val scheduleCron: String = "",
    @SerialName("delete_policy") val deletePolicy: String = "keep",
    @SerialName("confirm_mirror") val confirmMirror: String = "",
    @SerialName("ignore_rules") val ignoreRules: String = "",
    @SerialName("verify_hash") val verifyHash: Boolean = true,
    @SerialName("wifi_only") val wifiOnly: Boolean = false
)

@Serializable
data class BackupFailureItemDto(
    @SerialName("rel_path") val relPath: String = "",
    @SerialName("fail_count") val failCount: Int = 0,
    @SerialName("last_err") val lastErr: String = "",
    @SerialName("synced_at") val syncedAt: Long = 0L,
    @SerialName("updated_at") val updatedAt: Long = 0L
)

@Serializable
data class BackupRunReportDto(
    @SerialName("job_id") val jobId: String = "",
    @SerialName("scanned_files") val scannedFiles: Int = 0,
    @SerialName("enqueued_count") val enqueuedCount: Int = 0,
    @SerialName("skipped_count") val skippedCount: Int = 0,
    @SerialName("created_dirs") val createdDirs: Int = 0,
    val message: String = "",
    @SerialName("ignored_count") val ignoredCount: Int = 0,
    @SerialName("hash_skipped_count") val hashSkippedCount: Int = 0,
    @SerialName("deleted_count") val deletedCount: Int = 0,
    @SerialName("failed_count") val failedCount: Int = 0,
    @SerialName("skipped_by_network") val skippedByNetwork: Boolean = false,
    val failures: List<BackupFailureItemDto> = emptyList()
)

@Serializable
data class SaveBackupJobResponseDto(
    val id: String = "",
    val summary: BackupRunReportDto? = null
)

@Serializable
data class BackupStateItemDto(
    @SerialName("job_id") val jobId: String = "",
    @SerialName("rel_path") val relPath: String = "",
    val size: Long = 0L,
    val mtime: Long = 0L,
    val hash: String = "",
    @SerialName("synced_at") val syncedAt: Long = 0L,
    @SerialName("fail_count") val failCount: Int = 0,
    @SerialName("last_err") val lastErr: String = ""
)

@Serializable
data class BackupJobStateResponseDto(
    @SerialName("job_id") val jobId: String = "",
    val total: Int = 0,
    @SerialName("synced_count") val syncedCount: Int = 0,
    @SerialName("failed_count") val failedCount: Int = 0,
    val states: List<BackupStateItemDto> = emptyList()
)

@Serializable
data class BackupFailuresResponseDto(
    @SerialName("job_id") val jobId: String = "",
    val count: Int = 0,
    val failures: List<BackupFailureItemDto> = emptyList()
)

@Serializable
data class BackupIgnorePreviewRequest(
    @SerialName("local_dir") val localDir: String = "",
    @SerialName("ignore_rules") val ignoreRules: String = "",
    @SerialName("sample_limit") val sampleLimit: Int = 20,
    val paths: List<String> = emptyList()
)

@Serializable
data class BackupIgnorePreviewDto(
    @SerialName("included_count") val includedCount: Int = 0,
    @SerialName("ignored_count") val ignoredCount: Int = 0,
    @SerialName("ignored_sample") val ignoredSample: List<String> = emptyList()
)

// ---- A3-04 跨盘查重与实盘空目录清理 ----

@Serializable
data class DedupeScanRequest(
    @SerialName("drive_ids") val driveIds: List<String> = emptyList(),
    @SerialName("min_size_bytes") val minSizeBytes: Long = 1024L * 1024L,
    @SerialName("include_empty") val includeEmpty: Boolean = false,
    @SerialName("match_mode") val matchMode: String = "smart",
    @SerialName("include_encrypted") val includeEncrypted: Boolean = false,
    @SerialName("max_depth") val maxDepth: Int = 32,
    @SerialName("max_files") val maxFiles: Int = 50000
)

@Serializable
data class DedupeDriveStatusDto(
    @SerialName("drive_id") val driveId: String = "",
    @SerialName("drive_name") val driveName: String = "",
    @SerialName("drive_title") val driveTitle: String = "",
    val status: String = "",
    @SerialName("scanned_dirs") val scannedDirs: Int = 0,
    @SerialName("scanned_files") val scannedFiles: Int = 0,
    @SerialName("scanned_bytes") val scannedBytes: Long = 0L,
    val reason: String = ""
)

@Serializable
data class DedupeFileDto(
    @SerialName("drive_id") val driveId: String = "",
    @SerialName("drive_name") val driveName: String = "",
    @SerialName("drive_title") val driveTitle: String = "",
    @SerialName("drive_letter") val driveLetter: String = "",
    val mounted: Boolean = false,
    val path: String = "",
    val name: String = "",
    val size: Long = 0L,
    @SerialName("mod_time") val modTime: Long = 0L,
    val category: String = "",
    val hash: String = "",
    @SerialName("in_crypt_scope") val inCryptScope: Boolean = false,
    @SerialName("can_delete") val canDelete: Boolean = false,
    @SerialName("delete_disabled_reason") val deleteDisabledReason: String = ""
)

@Serializable
data class DedupeGroupDto(
    val id: String = "",
    @SerialName("match_type") val matchType: String = "",
    val confidence: String = "",
    val signature: String = "",
    val name: String = "",
    val category: String = "",
    val size: Long = 0L,
    @SerialName("reclaimable_bytes") val reclaimableBytes: Long = 0L,
    @SerialName("cross_drive") val crossDrive: Boolean = false,
    @SerialName("deletable_count") val deletableCount: Int = 0,
    val files: List<DedupeFileDto> = emptyList()
)

@Serializable
data class DedupeScanDto(
    val id: String = "",
    val status: String = "idle",
    @SerialName("match_mode") val matchMode: String = "smart",
    @SerialName("min_size_bytes") val minSizeBytes: Long = 1024L * 1024L,
    @SerialName("include_encrypted") val includeEncrypted: Boolean = false,
    @SerialName("started_at") val startedAt: Long = 0L,
    @SerialName("finished_at") val finishedAt: Long = 0L,
    @SerialName("total_drives") val totalDrives: Int = 0,
    @SerialName("scanned_drives") val scannedDrives: Int = 0,
    @SerialName("scanned_dirs") val scannedDirs: Int = 0,
    @SerialName("scanned_files") val scannedFiles: Int = 0,
    @SerialName("scanned_bytes") val scannedBytes: Long = 0L,
    @SerialName("current_drive") val currentDrive: String = "",
    @SerialName("current_path") val currentPath: String = "",
    val truncated: Boolean = false,
    @SerialName("group_count") val groupCount: Int = 0,
    @SerialName("exact_group_count") val exactGroupCount: Int = 0,
    @SerialName("likely_group_count") val likelyGroupCount: Int = 0,
    @SerialName("duplicate_file_count") val duplicateFileCount: Int = 0,
    @SerialName("reclaimable_bytes") val reclaimableBytes: Long = 0L,
    val error: String = "",
    @SerialName("drive_statuses") val driveStatuses: List<DedupeDriveStatusDto> = emptyList(),
    val groups: List<DedupeGroupDto> = emptyList()
)

@Serializable
data class DedupeCleanTargetDto(
    @SerialName("drive_id") val driveId: String,
    val path: String
)

@Serializable
data class DedupeCleanRequest(
    @SerialName("scan_id") val scanId: String,
    val items: List<DedupeCleanTargetDto>,
    @SerialName("confirm_count") val confirmCount: Int,
    @SerialName("confirm_text") val confirmText: String,
    @SerialName("allow_delete_all_in_group") val allowDeleteAllInGroup: Boolean = false
)

@Serializable
data class DedupeCleanItemResultDto(
    @SerialName("drive_id") val driveId: String = "",
    @SerialName("drive_name") val driveName: String = "",
    val path: String = "",
    val size: Long = 0L,
    val ok: Boolean = false,
    val error: String = "",
    val code: String = ""
)

@Serializable
data class DedupeCleanResponseDto(
    val ok: Boolean = false,
    @SerialName("batch_id") val batchId: String = "",
    @SerialName("deleted_count") val deletedCount: Int = 0,
    @SerialName("failed_count") val failedCount: Int = 0,
    @SerialName("freed_bytes") val freedBytes: Long = 0L,
    val deleted: List<DedupeCleanItemResultDto> = emptyList(),
    val failed: List<DedupeCleanItemResultDto> = emptyList(),
    val scan: DedupeScanDto? = null
)

@Serializable
data class EmptyDirScanRequest(
    @SerialName("drive_ids") val driveIds: List<String> = emptyList(),
    @SerialName("max_depth") val maxDepth: Int = 16,
    @SerialName("max_dirs") val maxDirs: Int = 2000
)

@Serializable
data class EmptyDirDriveStatusDto(
    @SerialName("drive_id") val driveId: String = "",
    @SerialName("drive_name") val driveName: String = "",
    @SerialName("drive_title") val driveTitle: String = "",
    val status: String = "",
    @SerialName("scanned_dirs") val scannedDirs: Int = 0,
    @SerialName("skipped_dirs") val skippedDirs: Int = 0,
    @SerialName("empty_count") val emptyCount: Int = 0,
    val reason: String = ""
)

@Serializable
data class EmptyDirItemDto(
    @SerialName("account_id") val accountId: String = "",
    @SerialName("drive_id") val driveId: String = "",
    @SerialName("drive_name") val driveName: String = "",
    @SerialName("drive_title") val driveTitle: String = "",
    @SerialName("drive_letter") val driveLetter: String = "",
    val mounted: Boolean = false,
    @SerialName("vfs_path") val vfsPath: String = "",
    val path: String = "",
    val name: String = "",
    val depth: Int = 0,
    val kind: String = "leaf_empty",
    @SerialName("empty_subdir_count") val emptySubdirCount: Int = 0,
    @SerialName("can_delete") val canDelete: Boolean = false,
    @SerialName("delete_disabled_reason") val deleteDisabledReason: String = "",
    @SerialName("verified_at") val verifiedAt: Long = 0L
)

@Serializable
data class EmptyDirScanDto(
    val id: String = "",
    val status: String = "idle",
    @SerialName("started_at") val startedAt: Long = 0L,
    @SerialName("finished_at") val finishedAt: Long = 0L,
    @SerialName("total_drives") val totalDrives: Int = 0,
    @SerialName("scanned_drives") val scannedDrives: Int = 0,
    @SerialName("scanned_dirs") val scannedDirs: Int = 0,
    @SerialName("skipped_dirs") val skippedDirs: Int = 0,
    @SerialName("empty_count") val emptyCount: Int = 0,
    @SerialName("leaf_empty_count") val leafEmptyCount: Int = 0,
    @SerialName("nested_empty_count") val nestedEmptyCount: Int = 0,
    @SerialName("current_drive") val currentDrive: String = "",
    @SerialName("current_path") val currentPath: String = "",
    val truncated: Boolean = false,
    @SerialName("drive_statuses") val driveStatuses: List<EmptyDirDriveStatusDto> = emptyList(),
    val items: List<EmptyDirItemDto> = emptyList()
)

@Serializable
data class CleanEmptyDirsRequest(
    @SerialName("vfs_paths") val vfsPaths: List<String>
)

@Serializable
data class CleanEmptyDirsResponseDto(
    val ok: Boolean = false,
    @SerialName("batch_id") val batchId: String = "",
    val deleted: Int = 0,
    val skipped: Int = 0,
    val errors: List<String> = emptyList()
)

// ---- A3-05 批量重命名 ----

@Serializable
data class BatchRenameRuleDto(
    val type: String,
    val find: String = "",
    val replace: String = "",
    @SerialName("use_regex") val useRegex: Boolean = false,
    @SerialName("ignore_case") val ignoreCase: Boolean = false,
    val prefix: String = "",
    val suffix: String = "",
    val start: Int = 1,
    val step: Int = 1,
    @SerialName("pad_width") val padWidth: Int = 2,
    @SerialName("case_mode") val caseMode: String = ""
)

@Serializable
data class BatchRenameRequest(
    val paths: List<String>,
    val rules: List<BatchRenameRuleDto>
)

@Serializable
data class BatchRenamePreviewItemDto(
    @SerialName("src_path") val srcPath: String = "",
    @SerialName("dst_path") val dstPath: String = "",
    @SerialName("src_name") val srcName: String = "",
    @SerialName("dst_name") val dstName: String = "",
    val status: String = "",
    val reason: String = ""
)

@Serializable
data class BatchRenamePreviewResponseDto(
    val items: List<BatchRenamePreviewItemDto> = emptyList(),
    @SerialName("has_conflict") val hasConflict: Boolean = false
)

@Serializable
data class BatchRenameExecuteResponseDto(
    val ok: Boolean = false,
    @SerialName("batch_id") val batchId: String = "",
    @SerialName("renamed_count") val renamedCount: Int = 0
)

@Serializable
data class BatchRenameRollbackRequest(
    @SerialName("batch_id") val batchId: String
)

@Serializable
data class BatchRenameRollbackResponseDto(
    val ok: Boolean = false,
    @SerialName("restored_count") val restoredCount: Int = 0
)

// ---- A3-06 自动化整理规则 ----

@Serializable
data class AutoRuleDto(
    val id: String = "",
    val name: String = "",
    @SerialName("source_kind") val sourceKind: String = "local",
    @SerialName("source_account_id") val sourceAccountId: String = "",
    @SerialName("source_dir") val sourceDir: String = "",
    @SerialName("target_account_id") val targetAccountId: String = "",
    @SerialName("target_dir") val targetDir: String = "",
    val action: String = "copy_to",
    @SerialName("match_exts") val matchExts: List<String> = emptyList(),
    @SerialName("match_regex") val matchRegex: String = "",
    @SerialName("min_bytes") val minBytes: Long = 0L,
    @SerialName("max_bytes") val maxBytes: Long = 0L,
    @SerialName("min_age_sec") val minAgeSec: Long = 60L,
    @SerialName("schedule_cron") val scheduleCron: String = "*/30 * * * *",
    @SerialName("wifi_only") val wifiOnly: Boolean = false,
    val enabled: Boolean = true,
    @SerialName("last_run_at") val lastRunAt: Long = 0L,
    @SerialName("created_at") val createdAt: Long = 0L,
    @SerialName("updated_at") val updatedAt: Long = 0L
)

@Serializable
data class AutoRulesListResponseDto(
    val rules: List<AutoRuleDto> = emptyList()
)

@Serializable
data class AutoRuleUpsertRequest(
    val name: String,
    @SerialName("source_kind") val sourceKind: String,
    @SerialName("source_account_id") val sourceAccountId: String = "",
    @SerialName("source_dir") val sourceDir: String,
    @SerialName("target_account_id") val targetAccountId: String,
    @SerialName("target_dir") val targetDir: String,
    val action: String,
    @SerialName("match_exts") val matchExts: List<String> = emptyList(),
    @SerialName("match_regex") val matchRegex: String = "",
    @SerialName("min_bytes") val minBytes: Long = 0L,
    @SerialName("max_bytes") val maxBytes: Long = 0L,
    @SerialName("min_age_sec") val minAgeSec: Long = 60L,
    @SerialName("schedule_cron") val scheduleCron: String = "*/30 * * * *",
    @SerialName("wifi_only") val wifiOnly: Boolean = false,
    val enabled: Boolean = true
)

@Serializable
data class AutoRuleToggleRequest(
    val enabled: Boolean
)

@Serializable
data class AutoRuleMutationResponseDto(
    val ok: Boolean = false,
    val rule: AutoRuleDto = AutoRuleDto()
)

@Serializable
data class AutoRuleMatchItemDto(
    val name: String = "",
    @SerialName("source_path") val sourcePath: String = "",
    @SerialName("target_path") val targetPath: String = "",
    val size: Long = 0L,
    @SerialName("mod_time") val modTime: Long = 0L,
    @SerialName("age_sec") val ageSec: Long = 0L,
    val matched: Boolean = false,
    val queued: Boolean = false,
    val skipped: Boolean = false,
    @SerialName("skip_reason") val skipReason: String = "",
    @SerialName("task_id") val taskId: String = ""
)

@Serializable
data class AutoRuleRunResultDto(
    @SerialName("rule_id") val ruleId: String = "",
    @SerialName("run_id") val runId: String = "",
    @SerialName("dry_run") val dryRun: Boolean = false,
    val status: String = "",
    @SerialName("matched_count") val matchedCount: Int = 0,
    @SerialName("queued_count") val queuedCount: Int = 0,
    @SerialName("skipped_count") val skippedCount: Int = 0,
    @SerialName("batch_id") val batchId: String = "",
    @SerialName("summary_msg") val summaryMsg: String = "",
    val items: List<AutoRuleMatchItemDto> = emptyList()
)

// ---- A3-07 多盘合并池编排 ----

@Serializable
data class UnionMemberDto(
    @SerialName("account_id") val accountId: String = "",
    @SerialName("root_path") val rootPath: String = "/",
    val priority: Int = 0,
    @SerialName("read_only") val readOnly: Boolean = false
)

@Serializable
data class UnionPoolDto(
    val id: String = "",
    val name: String = "",
    val members: List<UnionMemberDto> = emptyList(),
    @SerialName("write_policy") val writePolicy: String = "most_free",
    @SerialName("read_policy") val readPolicy: String = "all_merge",
    val enabled: Boolean = true,
    @SerialName("created_at") val createdAt: Long = 0L,
    @SerialName("updated_at") val updatedAt: Long = 0L
)

@Serializable
data class UnionPoolsListResponseDto(
    val pools: List<UnionPoolDto> = emptyList()
)

@Serializable
data class UnionPoolUpsertRequest(
    val name: String,
    val members: List<UnionMemberDto>,
    @SerialName("write_policy") val writePolicy: String = "most_free",
    @SerialName("read_policy") val readPolicy: String = "all_merge",
    val enabled: Boolean = true
)

@Serializable
data class UnionPoolToggleRequest(
    val enabled: Boolean
)

@Serializable
data class SyncMountPreviewRequest(
    @SerialName("qr_uri") val qrUri: String? = null,
    val frames: List<String>? = null,
    val pin: String? = null
)

@Serializable
data class SyncMountDrivePreviewDto(
    @SerialName("account_id") val accountId: String = "",
    val driver: String = "",
    val label: String = "",
    @SerialName("volume_name") val volumeName: String = "",
    @SerialName("vfs_path") val vfsPath: String = "",
    val profile: String = "",
    @SerialName("read_only") val readOnly: Boolean = false,
    @SerialName("auto_mount") val autoMount: Boolean = true,
    @SerialName("has_crypt") val hasCrypt: Boolean = false,
    val conflict: String = "none",
    @SerialName("existing_label") val existingLabel: String = ""
)

@Serializable
data class SyncMountExtrasSelection(
    @SerialName("global_proxy") val globalProxy: Boolean = false,
    @SerialName("oauth_apps") val oauthApps: Boolean = false,
    @SerialName("union_pools") val unionPools: Boolean = false,
    val favorites: Boolean = false,
    @SerialName("media_prefs") val mediaPrefs: Boolean = false
)

@Serializable
data class SyncMountExtrasAvailabilityDto(
    @SerialName("has_global_proxy") val hasGlobalProxy: Boolean = false,
    @SerialName("global_proxy_active") val globalProxyActive: Boolean = false,
    @SerialName("global_proxy_label") val globalProxyLabel: String = "",
    @SerialName("oauth_app_drivers") val oauthAppDrivers: List<String> = emptyList(),
    @SerialName("union_pool_count") val unionPoolCount: Int = 0,
    @SerialName("favorite_count") val favoriteCount: Int = 0,
    @SerialName("has_media_prefs") val hasMediaPrefs: Boolean = false
)

@Serializable
data class SyncMountExtrasPreviewDto(
    @SerialName("has_global_proxy") val hasGlobalProxy: Boolean = false,
    @SerialName("global_proxy_label") val globalProxyLabel: String = "",
    @SerialName("oauth_app_drivers") val oauthAppDrivers: List<String> = emptyList(),
    @SerialName("union_pool_count") val unionPoolCount: Int = 0,
    @SerialName("favorite_count") val favoriteCount: Int = 0,
    @SerialName("has_media_prefs") val hasMediaPrefs: Boolean = false
) {
    fun hasAny(): Boolean =
        hasGlobalProxy || oauthAppDrivers.isNotEmpty() || unionPoolCount > 0 || favoriteCount > 0 || hasMediaPrefs
}

@Serializable
data class SyncMountLanInterfaceDto(
    val ip: String = "",
    val name: String = "",
    val kind: String = "lan",
    val label: String = "",
    val preferred: Boolean = false
)

@Serializable
data class SyncMountLanIpsResponseDto(
    val interfaces: List<SyncMountLanInterfaceDto> = emptyList(),
    @SerialName("recommended_ips") val recommendedIps: List<String> = emptyList(),
    @SerialName("has_physical_lan") val hasPhysicalLan: Boolean = false,
    @SerialName("firewall_hint") val firewallHint: String = "",
    @SerialName("extras_summary") val extrasSummary: SyncMountExtrasAvailabilityDto = SyncMountExtrasAvailabilityDto()
)

@Serializable
data class SyncMountPreviewResponseDto(
    @SerialName("needs_pin") val needsPin: Boolean = false,
    @SerialName("staging_id") val stagingId: String = "",
    @SerialName("ticket_id") val ticketId: String = "",
    val mode: String = "offline",
    @SerialName("source_device") val sourceDevice: String = "",
    @SerialName("expires_at") val expiresAt: Long = 0L,
    @SerialName("drive_count") val driveCount: Int = 0,
    val drives: List<SyncMountDrivePreviewDto> = emptyList(),
    val extras: SyncMountExtrasPreviewDto? = null
)

@Serializable
data class SyncMountApplyRequest(
    @SerialName("staging_id") val stagingId: String,
    @SerialName("selected_account_ids") val selectedAccountIds: List<String> = emptyList(),
    @SerialName("conflict_policy") val conflictPolicy: String = "skip",
    @SerialName("auto_mount") val autoMount: Boolean = true,
    @SerialName("selected_extras") val selectedExtras: SyncMountExtrasSelection? = null
)

@Serializable
data class SyncMountApplyDriveResultDto(
    @SerialName("account_id") val accountId: String = "",
    val label: String = "",
    @SerialName("vfs_path") val vfsPath: String = "",
    val status: String = "",
    @SerialName("mount_error") val mountError: String = "",
    val message: String = ""
)

@Serializable
data class SyncMountApplyResponseDto(
    val ok: Boolean = false,
    @SerialName("synced_count") val syncedCount: Int = 0,
    @SerialName("mounted_count") val mountedCount: Int = 0,
    @SerialName("skipped_count") val skippedCount: Int = 0,
    @SerialName("failed_mount_count") val failedMountCount: Int = 0,
    val results: List<SyncMountApplyDriveResultDto> = emptyList(),
    @SerialName("extras_applied") val extrasApplied: List<String> = emptyList()
)

@Serializable
data class SyncMountDecodeImageResponseDto(
    @SerialName("raw_text") val rawText: String = ""
)

@Serializable
data class SyncMountCreateSessionRequest(
    @SerialName("drive_ids") val driveIds: List<String>,
    val mode: String = "lan",
    @SerialName("ttl_seconds") val ttlSeconds: Int = 180,
    @SerialName("include_crypt") val includeCrypt: Boolean = false,
    @SerialName("bind_ips") val bindIps: List<String> = emptyList(),
    val extras: SyncMountExtrasSelection? = null
)

@Serializable
data class SyncMountQRFrameDto(
    val index: Int = 1,
    val total: Int = 1,
    @SerialName("raw_text") val rawText: String = "",
    @SerialName("qr_data_url") val qrDataUrl: String = ""
)

@Serializable
data class SyncMountSessionCreateDto(
    @SerialName("session_id") val sessionId: String = "",
    val mode: String = "lan",
    val status: String = "pending",
    val pin: String = "",
    @SerialName("expires_at") val expiresAt: Long = 0L,
    @SerialName("drive_count") val driveCount: Int = 0,
    @SerialName("frame_count") val frameCount: Int = 1,
    @SerialName("source_blocks") val sourceBlocks: Int = 0,
    @SerialName("redundant_frames") val redundantFrames: Int = 0,
    val frames: List<SyncMountQRFrameDto> = emptyList(),
    @SerialName("qr_uri") val qrUri: String = "",
    @SerialName("qr_data_url") val qrDataUrl: String = "",
    val endpoints: List<String> = emptyList(),
    @SerialName("size_bytes") val sizeBytes: Int = 0,
    @SerialName("fallback_from") val fallbackFrom: String = "",
    @SerialName("fallback_reason") val fallbackReason: String = "",
    @SerialName("extras_included") val extrasIncluded: List<String> = emptyList()
)

@Serializable
data class SyncMountSessionSnapshotDto(
    @SerialName("session_id") val sessionId: String = "",
    val mode: String = "offline",
    val status: String = "pending",
    @SerialName("drive_count") val driveCount: Int = 0,
    val endpoints: List<String> = emptyList(),
    @SerialName("expires_at") val expiresAt: Long = 0L,
    @SerialName("synced_count") val syncedCount: Int = 0,
    @SerialName("client_info") val clientInfo: String = "",
    @SerialName("fail_count") val failCount: Int = 0
)

@Serializable
data class SyncMountReceiveCreateRequest(
    @SerialName("ttl_seconds") val ttlSeconds: Int = 180,
    @SerialName("allow_crypt") val allowCrypt: Boolean = false,
    @SerialName("conflict_policy") val conflictPolicy: String = "skip",
    @SerialName("bind_ips") val bindIps: List<String> = emptyList(),
    @SerialName("target_device") val targetDevice: String = "RockPan TV"
)

@Serializable
data class SyncMountReceiveCreateDto(
    @SerialName("session_id") val sessionId: String = "",
    val mode: String = "push",
    val status: String = "pending",
    val pin: String = "",
    @SerialName("expires_at") val expiresAt: Long = 0L,
    @SerialName("allow_crypt") val allowCrypt: Boolean = false,
    @SerialName("target_device") val targetDevice: String = "",
    val endpoints: List<String> = emptyList(),
    @SerialName("qr_uri") val qrUri: String = "",
    @SerialName("qr_data_url") val qrDataUrl: String = ""
)

@Serializable
data class SyncMountReceiveSnapshotDto(
    @SerialName("session_id") val sessionId: String = "",
    val mode: String = "push",
    val status: String = "pending",
    @SerialName("drive_count") val driveCount: Int = 0,
    val endpoints: List<String> = emptyList(),
    @SerialName("expires_at") val expiresAt: Long = 0L,
    @SerialName("synced_count") val syncedCount: Int = 0,
    @SerialName("mounted_count") val mountedCount: Int = 0,
    @SerialName("skipped_count") val skippedCount: Int = 0,
    @SerialName("failed_mount_count") val failedMountCount: Int = 0,
    @SerialName("source_device") val sourceDevice: String = "",
    @SerialName("fail_count") val failCount: Int = 0,
    @SerialName("allow_crypt") val allowCrypt: Boolean = false,
    @SerialName("target_device") val targetDevice: String = "",
    val results: List<SyncMountApplyDriveResultDto> = emptyList()
)

@Serializable
data class SyncMountPushProbeRequest(
    @SerialName("qr_uri") val qrUri: String? = null,
    val endpoint: String? = null
)

@Serializable
data class SyncMountPushProbeResponseDto(
    val ok: Boolean = false,
    val mode: String = "pin",
    val sid: String = "",
    val endpoint: String = "",
    @SerialName("target_device") val targetDevice: String = "",
    @SerialName("allow_crypt") val allowCrypt: Boolean = false,
    @SerialName("expires_at") val expiresAt: Long = 0L
)

@Serializable
data class SyncMountPushRequest(
    @SerialName("qr_uri") val qrUri: String? = null,
    val endpoint: String? = null,
    val pin: String,
    @SerialName("drive_ids") val driveIds: List<String>,
    @SerialName("include_crypt") val includeCrypt: Boolean = false
)

@Serializable
data class SyncMountPushResponseDto(
    val ok: Boolean = false,
    @SerialName("target_device") val targetDevice: String = "",
    @SerialName("synced_count") val syncedCount: Int = 0,
    @SerialName("mounted_count") val mountedCount: Int = 0,
    @SerialName("skipped_count") val skippedCount: Int = 0,
    @SerialName("failed_mount_count") val failedMountCount: Int = 0,
    val results: List<SyncMountApplyDriveResultDto> = emptyList()
)

// ---- TV-05 客厅影视库（海报墙 / 季集分组 / 本地 NFO / 跨盘续播） ----

@Serializable
data class MediaLibrarySourceDto(
    val id: String = "",
    @SerialName("drive_id") val driveId: String = "",
    @SerialName("drive_label") val driveLabel: String = "",
    val path: String = "/",
    val name: String = "",
    val kind: String = "auto",
    @SerialName("created_at") val createdAt: Long = 0L
)

@Serializable
data class MediaLibrarySourceCreateRequest(
    @SerialName("drive_id") val driveId: String,
    val path: String = "/",
    val name: String = "",
    val kind: String = "auto"
)

@Serializable
data class MediaLibrarySourcesResponseDto(
    val ok: Boolean = false,
    val sources: List<MediaLibrarySourceDto> = emptyList()
)

@Serializable
data class MediaLibrarySourceAddResponseDto(
    val ok: Boolean = false,
    val source: MediaLibrarySourceDto = MediaLibrarySourceDto()
)

@Serializable
data class MediaLibraryEpisodeDto(
    @SerialName("drive_id") val driveId: String = "",
    @SerialName("drive_label") val driveLabel: String = "",
    val path: String = "",
    @SerialName("file_name") val fileName: String = "",
    val title: String = "",
    val season: Int = 1,
    val episode: Int = 0,
    val size: Long = 0L,
    @SerialName("mod_time") val modTime: Long = 0L,
    @SerialName("poster_path") val posterPath: String = "",
    @SerialName("poster_drive_id") val posterDriveId: String = "",
    @SerialName("backdrop_path") val backdropPath: String = "",
    @SerialName("backdrop_drive_id") val backdropDriveId: String = "",
    val plot: String = "",
    val rating: Double = 0.0,
    @SerialName("quality_tags") val qualityTags: List<String> = emptyList(),
    @SerialName("audio_tags") val audioTags: List<String> = emptyList(),
    @SerialName("position_sec") val positionSec: Double = 0.0,
    @SerialName("duration_sec") val durationSec: Double = 0.0,
    val completed: Boolean = false,
    @SerialName("updated_at") val updatedAt: Long = 0L
)

@Serializable
data class MediaLibrarySeasonDto(
    val season: Int = 1,
    val label: String = "",
    @SerialName("poster_path") val posterPath: String = "",
    @SerialName("poster_drive_id") val posterDriveId: String = "",
    val episodes: List<MediaLibraryEpisodeDto> = emptyList()
)

@Serializable
data class MediaLibraryItemDto(
    val id: String = "",
    val kind: String = "movie",
    @SerialName("group_key") val groupKey: String = "",
    val title: String = "",
    @SerialName("original_title") val originalTitle: String = "",
    val year: Int = 0,
    val rating: Double = 0.0,
    val plot: String = "",
    val genres: List<String> = emptyList(),
    val actors: List<String> = emptyList(),
    @SerialName("quality_tags") val qualityTags: List<String> = emptyList(),
    @SerialName("audio_tags") val audioTags: List<String> = emptyList(),
    @SerialName("poster_path") val posterPath: String = "",
    @SerialName("poster_drive_id") val posterDriveId: String = "",
    @SerialName("backdrop_path") val backdropPath: String = "",
    @SerialName("backdrop_drive_id") val backdropDriveId: String = "",
    @SerialName("drive_id") val driveId: String = "",
    @SerialName("drive_label") val driveLabel: String = "",
    @SerialName("drive_ids") val driveIds: List<String> = emptyList(),
    @SerialName("dir_path") val dirPath: String = "/",
    @SerialName("video_path") val videoPath: String = "",
    @SerialName("file_name") val fileName: String = "",
    val size: Long = 0L,
    @SerialName("mod_time") val modTime: Long = 0L,
    @SerialName("position_sec") val positionSec: Double = 0.0,
    @SerialName("duration_sec") val durationSec: Double = 0.0,
    val completed: Boolean = false,
    @SerialName("total_episodes") val totalEpisodes: Int = 0,
    @SerialName("watched_episodes") val watchedEpisodes: Int = 0,
    val seasons: List<MediaLibrarySeasonDto> = emptyList(),
    @SerialName("source_ids") val sourceIds: List<String> = emptyList(),
    @SerialName("updated_at") val updatedAt: Long = 0L
)

@Serializable
data class MediaContinueWatchingDto(
    val key: String = "",
    val kind: String = "movie",
    @SerialName("is_up_next") val isUpNext: Boolean = false,
    @SerialName("library_item_id") val libraryItemId: String = "",
    val title: String = "",
    val subtitle: String = "",
    @SerialName("episode_badge") val episodeBadge: String = "",
    @SerialName("drive_id") val driveId: String = "",
    @SerialName("drive_label") val driveLabel: String = "",
    val path: String = "",
    @SerialName("file_name") val fileName: String = "",
    @SerialName("poster_path") val posterPath: String = "",
    @SerialName("poster_drive_id") val posterDriveId: String = "",
    @SerialName("backdrop_path") val backdropPath: String = "",
    @SerialName("backdrop_drive_id") val backdropDriveId: String = "",
    val season: Int = 0,
    val episode: Int = 0,
    @SerialName("position_sec") val positionSec: Double = 0.0,
    @SerialName("duration_sec") val durationSec: Double = 0.0,
    @SerialName("quality_tags") val qualityTags: List<String> = emptyList(),
    @SerialName("updated_at") val updatedAt: Long = 0L
)

@Serializable
data class MediaLibraryResponseDto(
    val ok: Boolean = false,
    @SerialName("scanned_at") val scannedAt: Long = 0L,
    @SerialName("total_movies") val totalMovies: Int = 0,
    @SerialName("total_series") val totalSeries: Int = 0,
    @SerialName("total_episodes") val totalEpisodes: Int = 0,
    val sources: List<MediaLibrarySourceDto> = emptyList(),
    @SerialName("continue_watching") val continueWatching: List<MediaContinueWatchingDto> = emptyList(),
    @SerialName("movies") val movies: List<MediaLibraryItemDto> = emptyList(),
    @SerialName("series") val series: List<MediaLibraryItemDto> = emptyList()
)

@Serializable
data class LocalWebDavStatusDto(
    val enabled: Boolean = false,
    @SerialName("listen_addr") val listenAddr: String = "",
    val port: Int = 8730,
    @SerialName("base_url") val baseUrl: String = "",
    @SerialName("dav_root_url") val davRootUrl: String = "",
    @SerialName("basic_user") val basicUser: String = "",
    @SerialName("basic_key") val basicKey: String = ""
)

@Serializable
data class LocalLanWebDavStatusDto(
    val enabled: Boolean = false,
    val active: Boolean = false,
    @SerialName("bind_ip") val bindIp: String = "",
    val port: Int = 8730,
    @SerialName("listen_addr") val listenAddr: String = "",
    @SerialName("base_url") val baseUrl: String = "",
    @SerialName("basic_user") val basicUser: String = "rockpan",
    @SerialName("basic_key") val basicKey: String = "",
    @SerialName("has_credential") val hasCredential: Boolean = false,
    @SerialName("candidate_ips") val candidateIps: List<String> = emptyList(),
    @SerialName("source_code_path") val sourceCodePath: String = "/SOURCE-CODE.txt",
    @SerialName("source_code_notice") val sourceCodeNotice: String = "",
    @SerialName("lan_notice") val lanNotice: String = ""
)

@Serializable
data class GatewayLanUpdateRequest(
    val enabled: Boolean,
    @SerialName("bind_ip") val bindIp: String? = null,
    val port: Int? = null,
    @SerialName("basic_user") val basicUser: String? = null,
    val passphrase: String? = null,
    @SerialName("rotate_credential") val rotateCredential: Boolean = false
)

@Serializable
data class LocalFuseConfigDto(
    @SerialName("root_dir") val rootDir: String = "/storage/emulated/0/RockPan",
    val nomedia: Boolean = true,
    @SerialName("write_cache_mb") val writeCacheMb: Int = 1024,
    @SerialName("sync_threshold_mb") val syncThresholdMb: Int = 16
)

@Serializable
data class LocalMountDriveItemDto(
    @SerialName("drive_id") val driveId: String = "",
    val name: String = "",
    val driver: String = "",
    @SerialName("driver_title") val driverTitle: String = "",
    val mounted: Boolean = false,
    @SerialName("read_only") val readOnly: Boolean = false,
    @SerialName("is_crypt") val isCrypt: Boolean = false,
    @SerialName("is_temp_share") val isTempShare: Boolean = false,
    @SerialName("vfs_path") val vfsPath: String = "",
    @SerialName("webdav_url") val webdavUrl: String = "",
    @SerialName("lan_webdav_url") val lanWebdavUrl: String = "",
    @SerialName("saf_uri") val safUri: String = "",
    @SerialName("fuse_subdir") val fuseSubdir: String = ""
)

@Serializable
data class LocalMountStatusDto(
    val webdav: LocalWebDavStatusDto = LocalWebDavStatusDto(),
    val lan: LocalLanWebDavStatusDto = LocalLanWebDavStatusDto(),
    val fuse: LocalFuseConfigDto = LocalFuseConfigDto(),
    @SerialName("saf_authority") val safAuthority: String = "io.rockpan.documents",
    @SerialName("mounted_count") val mountedCount: Int = 0,
    @SerialName("total_count") val totalCount: Int = 0,
    val drives: List<LocalMountDriveItemDto> = emptyList()
)

@Serializable
data class LocalMountConfigRequest(
    @SerialName("webdav_enabled") val webdavEnabled: Boolean? = null,
    @SerialName("webdav_port") val webdavPort: Int? = null,
    @SerialName("webdav_user") val webdavUser: String? = null,
    @SerialName("rotate_webdav_key") val rotateWebdavKey: Boolean = false,
    @SerialName("fuse_root_dir") val fuseRootDir: String? = null,
    @SerialName("fuse_nomedia") val fuseNomedia: Boolean? = null,
    @SerialName("fuse_write_cache_mb") val fuseWriteCacheMb: Int? = null,
    @SerialName("fuse_sync_threshold_mb") val fuseSyncThresholdMb: Int? = null
)

@Serializable
data class LocalMountDriveModeRequest(
    @SerialName("drive_id") val driveId: String,
    val mounted: Boolean? = null,
    @SerialName("read_only") val readOnly: Boolean? = null,
    @SerialName("mount_subdir") val mountSubdir: String? = null
)

@Serializable
data class LocalMountBatchRequest(
    val action: String,
    @SerialName("include_crypt") val includeCrypt: Boolean = false
)

@Serializable
data class LocalMountBatchResponseDto(
    val ok: Boolean = false,
    val action: String = "",
    val succeeded: Int = 0,
    val skipped: Int = 0,
    @SerialName("skipped_crypt") val skippedCrypt: Int = 0,
    val failed: Int = 0,
    val errors: List<String> = emptyList(),
    val status: LocalMountStatusDto = LocalMountStatusDto()
)

@Serializable
data class CommitStageRequest(
    @SerialName("vfs_path") val vfsPath: String,
    @SerialName("stage_file") val stageFile: String,
    val async: Boolean = false,
    @SerialName("delete_stage") val deleteStage: Boolean = true
)

@Serializable
data class CommitStageResponseDto(
    val ok: Boolean = false,
    val mode: String = "",
    @SerialName("task_id") val taskId: String = "",
    @SerialName("vfs_path") val vfsPath: String = "",
    val size: Long = 0L
)
