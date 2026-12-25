package io.rockpan.app.data.model

import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable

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
    @SerialName("total_bytes") val totalBytes: Long = 0L,
    @SerialName("done_bytes") val doneBytes: Long = 0L,
    val status: String = "",
    @SerialName("err_msg") val errMsg: String = "",
    @SerialName("speed_bps") val speedBps: Long = 0L,
    @SerialName("eta_sec") val etaSec: Long = 0L,
    @SerialName("paused_by_network") val pausedByNetwork: Boolean = false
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
data class ProbeAccountSnapshotDto(
    @SerialName("account_id") val accountId: String = "",
    val driver: String = "",
    val label: String = "",
    @SerialName("alert_active") val alertActive: Boolean = false,
    @SerialName("last_ok") val lastOk: Boolean = true,
    @SerialName("last_err_code") val lastErrCode: String = "",
    val advice: ProbeAdviceDto? = null
)

@Serializable
data class ProbesSummaryResponseDto(
    @SerialName("total_accounts") val totalAccounts: Int = 0,
    @SerialName("alert_count") val alertCount: Int = 0,
    @SerialName("degraded_count") val degradedCount: Int = 0,
    @SerialName("need_relogin_count") val needReloginCount: Int = 0,
    val alerts: List<ProbeAccountSnapshotDto> = emptyList()
)

@Serializable
data class OfflineCacheItemDto(
    val id: String = "",
    @SerialName("account_id") val accountId: String = "",
    @SerialName("vfs_path") val vfsPath: String = "",
    @SerialName("size_bytes") val sizeBytes: Long = 0L,
    val status: String = "",
    val pinned: Boolean = false,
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
data class DriveStreamUrlResponseDto(
    val ok: Boolean = false,
    @SerialName("stream_url") val streamUrl: String = "",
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
    @SerialName("duration_sec") val durationSec: Double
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
