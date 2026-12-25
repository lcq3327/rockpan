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
data class XferTasksResponseDto(
    val tasks: List<XferTaskItemDto> = emptyList(),
    val summary: XferEngineSummaryDto? = null
)
