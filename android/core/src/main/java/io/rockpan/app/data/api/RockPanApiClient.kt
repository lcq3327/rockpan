package io.rockpan.app.data.api

import io.rockpan.app.data.model.AlbumTimelineResponseDto
import io.rockpan.app.data.model.ApiErrorBody
import io.rockpan.app.data.model.ArchiveExtractRequest
import io.rockpan.app.data.model.ArchiveExtractResponseDto
import io.rockpan.app.data.model.ArchiveListResponseDto
import io.rockpan.app.data.model.AutoRuleMutationResponseDto
import io.rockpan.app.data.model.AutoRuleRunResultDto
import io.rockpan.app.data.model.AutoRuleToggleRequest
import io.rockpan.app.data.model.AutoRuleUpsertRequest
import io.rockpan.app.data.model.AutoRulesListResponseDto
import io.rockpan.app.data.model.BackupFailuresResponseDto
import io.rockpan.app.data.model.BackupIgnorePreviewDto
import io.rockpan.app.data.model.BackupIgnorePreviewRequest
import io.rockpan.app.data.model.BackupJobStateResponseDto
import io.rockpan.app.data.model.BackupJobsListResponseDto
import io.rockpan.app.data.model.BackupRunReportDto
import io.rockpan.app.data.model.BatchRenameExecuteResponseDto
import io.rockpan.app.data.model.BatchRenamePreviewResponseDto
import io.rockpan.app.data.model.BatchRenameRequest
import io.rockpan.app.data.model.BatchRenameRollbackRequest
import io.rockpan.app.data.model.BatchRenameRollbackResponseDto
import io.rockpan.app.data.model.BatchRenameRuleDto
import io.rockpan.app.data.model.CleanEmptyDirsRequest
import io.rockpan.app.data.model.CleanEmptyDirsResponseDto
import io.rockpan.app.data.model.CreateAccountRequest
import io.rockpan.app.data.model.CreateAccountResponseDto
import io.rockpan.app.data.model.CreatePairQrRequest
import io.rockpan.app.data.model.CreatePairQrResponseDto
import io.rockpan.app.data.model.CreateTempShareMountRequest
import io.rockpan.app.data.model.DedupeCleanRequest
import io.rockpan.app.data.model.DedupeCleanResponseDto
import io.rockpan.app.data.model.DedupeScanDto
import io.rockpan.app.data.model.DedupeScanRequest
import io.rockpan.app.data.model.DeleteOfflineCacheResponseDto
import io.rockpan.app.data.model.DlnaCastRequest
import io.rockpan.app.data.model.DlnaCastResponseDto
import io.rockpan.app.data.model.DlnaControlRequest
import io.rockpan.app.data.model.DlnaControlResponseDto
import io.rockpan.app.data.model.DlnaDevicesResponseDto
import io.rockpan.app.data.model.DriveConnectCatalogResponseDto
import io.rockpan.app.data.model.DriveConnectSessionDto
import io.rockpan.app.data.model.DriveConnectStartRequest
import io.rockpan.app.data.model.DriveConnectVerifyRequest
import io.rockpan.app.data.model.DriveCreateFileRequest
import io.rockpan.app.data.model.DriveEntryStatDto
import io.rockpan.app.data.model.DriveFilesResponseDto
import io.rockpan.app.data.model.DriveHealResultDto
import io.rockpan.app.data.model.DriveMkdirRequest
import io.rockpan.app.data.model.DriveMountRequest
import io.rockpan.app.data.model.DriveMountResponseDto
import io.rockpan.app.data.model.DriveStreamUrlResponseDto
import io.rockpan.app.data.model.DriveSubtitlesResponseDto
import io.rockpan.app.data.model.DriveWriteTargetResponseDto
import io.rockpan.app.data.model.EmptyDirScanDto
import io.rockpan.app.data.model.EmptyDirScanRequest
import io.rockpan.app.data.model.FolderDiffRequest
import io.rockpan.app.data.model.FolderDiffResponseDto
import io.rockpan.app.data.model.GlobalProxySettingsDto
import io.rockpan.app.data.model.GlobalProxyUpdateRequest
import io.rockpan.app.data.model.ImportPairQrRequest
import io.rockpan.app.data.model.ImportPairQrResponseDto
import io.rockpan.app.data.model.LanCandidatesResponseDto
import io.rockpan.app.data.model.ListDrivesResponseDto
import io.rockpan.app.data.model.ListMountsResponseDto
import io.rockpan.app.data.model.CommitStageRequest
import io.rockpan.app.data.model.CommitStageResponseDto
import io.rockpan.app.data.model.GatewayLanUpdateRequest
import io.rockpan.app.data.model.LocalLanWebDavStatusDto
import io.rockpan.app.data.model.LocalMountBatchRequest
import io.rockpan.app.data.model.LocalMountBatchResponseDto
import io.rockpan.app.data.model.LocalMountConfigRequest
import io.rockpan.app.data.model.LocalMountDriveModeRequest
import io.rockpan.app.data.model.LocalMountStatusDto
import io.rockpan.app.data.model.MediaLibraryResponseDto
import io.rockpan.app.data.model.MediaLibrarySourceAddResponseDto
import io.rockpan.app.data.model.MediaLibrarySourceCreateRequest
import io.rockpan.app.data.model.MediaLibrarySourceDto
import io.rockpan.app.data.model.MediaLibrarySourcesResponseDto
import io.rockpan.app.data.model.MediaMetaResponseDto
import io.rockpan.app.data.model.MediaPrefsDto
import io.rockpan.app.data.model.MediaProgressDto
import io.rockpan.app.data.model.MigrationExportRequest
import io.rockpan.app.data.model.MigrationImportSummaryDto
import io.rockpan.app.data.model.OpLogListResponseDto
import io.rockpan.app.data.model.OpLogRetryResponseDto
import io.rockpan.app.data.model.PairedPeersResponseDto
import io.rockpan.app.data.model.PatchDriveSettingsRequest
import io.rockpan.app.data.model.PatchDriveSettingsResponseDto
import io.rockpan.app.data.model.PhotoExifResponseDto
import io.rockpan.app.data.model.ProxyTestRequest
import io.rockpan.app.data.model.ProxyTestResponseDto
import io.rockpan.app.data.model.SaveBackupJobRequest
import io.rockpan.app.data.model.SaveBackupJobResponseDto
import io.rockpan.app.data.model.SyncConflictResolveResponseDto
import io.rockpan.app.data.model.SyncConflictsListResponseDto
import io.rockpan.app.data.model.SyncMountCreateSessionRequest
import io.rockpan.app.data.model.SyncMountLanIpsResponseDto
import io.rockpan.app.data.model.SyncMountPushProbeRequest
import io.rockpan.app.data.model.SyncMountPushProbeResponseDto
import io.rockpan.app.data.model.SyncMountPushRequest
import io.rockpan.app.data.model.SyncMountPushResponseDto
import io.rockpan.app.data.model.SyncMountReceiveCreateDto
import io.rockpan.app.data.model.SyncMountReceiveCreateRequest
import io.rockpan.app.data.model.SyncMountReceiveSnapshotDto
import io.rockpan.app.data.model.SyncMountSessionCreateDto
import io.rockpan.app.data.model.SyncMountSessionSnapshotDto
import io.rockpan.app.data.model.SyncPairMutationResponseDto
import io.rockpan.app.data.model.SyncPairUpsertRequest
import io.rockpan.app.data.model.SyncPairsListResponseDto
import io.rockpan.app.data.model.SyncRunReportDto
import io.rockpan.app.data.model.TrashListResponseDto
import io.rockpan.app.data.model.TrashPurgeRequest
import io.rockpan.app.data.model.TrashPurgeResponseDto
import io.rockpan.app.data.model.TrashRestoreRequest
import io.rockpan.app.data.model.TrashRestoreResponseDto
import io.rockpan.app.data.model.UnionPoolDto
import io.rockpan.app.data.model.UnionPoolToggleRequest
import io.rockpan.app.data.model.UnionPoolUpsertRequest
import io.rockpan.app.data.model.UnionPoolsListResponseDto
import io.rockpan.app.data.model.VfsSettingsDto
import io.rockpan.app.data.model.QuickAccessOrderKeyDto
import io.rockpan.app.data.model.QuickAccessReorderRequestDto
import io.rockpan.app.data.model.RecentMediaProgressResponseDto
import io.rockpan.app.data.model.MobilePhotoBackupResponseDto
import io.rockpan.app.data.model.OAuthAppMutationResponseDto
import io.rockpan.app.data.model.OAuthAppSaveRequest
import io.rockpan.app.data.model.OAuthAppsListResponseDto
import io.rockpan.app.data.model.OfflineCacheListResponseDto
import io.rockpan.app.data.model.PinOfflineCacheRequest
import io.rockpan.app.data.model.PinOfflineCacheResponseDto
import io.rockpan.app.data.model.PreflightResponseDto
import io.rockpan.app.data.model.ProbesSummaryResponseDto
import io.rockpan.app.data.model.ProxyDetectResponseDto
import io.rockpan.app.data.model.QuickAccessResponseDto
import io.rockpan.app.data.model.QuickAccessUpsertRequestDto
import io.rockpan.app.data.model.RomGuidesResponseDto
import io.rockpan.app.data.model.RunMobilePhotoBackupRequest
import io.rockpan.app.data.model.RunMobilePhotoBackupResponseDto
import io.rockpan.app.data.model.SaveDriveTextRequest
import io.rockpan.app.data.model.SaveDriveTextResponseDto
import io.rockpan.app.data.model.SaveMediaProgressRequest
import io.rockpan.app.data.model.SaveMobilePhotoBackupRequest
import io.rockpan.app.data.model.SaveShareSettingsRequest
import io.rockpan.app.data.model.SaveShareSettingsResponseDto
import io.rockpan.app.data.model.SearchResponseDto
import io.rockpan.app.data.model.SetXferNetworkPolicyRequest
import io.rockpan.app.data.model.SetXferRateLimitsRequest
import io.rockpan.app.data.model.SetXferTaskLimitRequest
import io.rockpan.app.data.model.ShareDirectLinkRequest
import io.rockpan.app.data.model.ShareDirectLinkResponseDto
import io.rockpan.app.data.model.ShareParseRequest
import io.rockpan.app.data.model.ShareParseResponseDto
import io.rockpan.app.data.model.ShareSaveRequest
import io.rockpan.app.data.model.ShareSaveResponseDto
import io.rockpan.app.data.model.ShareSettingsResponseDto
import io.rockpan.app.data.model.SyncMountApplyRequest
import io.rockpan.app.data.model.SyncMountApplyResponseDto
import io.rockpan.app.data.model.SyncMountDecodeImageResponseDto
import io.rockpan.app.data.model.SyncMountPreviewRequest
import io.rockpan.app.data.model.SyncMountPreviewResponseDto
import io.rockpan.app.data.model.SyncOfflineCacheRequest
import io.rockpan.app.data.model.SyncOfflineCacheResponseDto
import io.rockpan.app.data.model.TempShareMountDto
import io.rockpan.app.data.model.UpdateCheckResultDto
import io.rockpan.app.data.model.UpdateSettingsDto
import io.rockpan.app.data.model.ValidatePresetDirRequest
import io.rockpan.app.data.model.ValidatePresetDirResponseDto
import io.rockpan.app.data.model.VaultMasterPasswordRequest
import io.rockpan.app.data.model.VaultStatusDto
import io.rockpan.app.data.model.VaultUnlockRequest
import io.rockpan.app.data.model.VfsCopyRequest
import io.rockpan.app.data.model.VfsDeleteRequest
import io.rockpan.app.data.model.VfsMoveRequest
import io.rockpan.app.data.model.VfsRenameRequest
import io.rockpan.app.data.model.XferNetworkPolicyDto
import io.rockpan.app.data.model.XferRateLimitsDto
import io.rockpan.app.data.model.XferSpeedTierRequest
import io.rockpan.app.data.model.XferSpeedTierResponseDto
import io.rockpan.app.data.model.XferTasksResponseDto
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.flow.MutableSharedFlow
import kotlinx.coroutines.flow.SharedFlow
import kotlinx.coroutines.flow.asSharedFlow
import kotlinx.coroutines.withContext
import kotlinx.serialization.encodeToString
import kotlinx.serialization.json.Json
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.buildJsonArray
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.put
import okhttp3.HttpUrl.Companion.toHttpUrlOrNull
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.MultipartBody
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.RequestBody
import okhttp3.RequestBody.Companion.toRequestBody
import java.io.File
import java.io.FileOutputStream
import java.io.IOException
import java.net.URLEncoder
import java.util.concurrent.TimeUnit

class RockPanApiException(
    val statusCode: Int,
    val errorCode: String?,
    override val message: String
) : IOException(message) {
    val isVaultLocked: Boolean
        get() = statusCode == HTTP_LOCKED

    companion object {
        const val HTTP_LOCKED = 423
    }
}

/**
 * 面向本机 Go 核心（127.0.0.1）的纯原生 HTTP 客户端。
 * 强制校验回环地址并区分元数据总超时与大文件数据流空闲超时（对齐 D-013 / D-024）。
 */
class RockPanApiClient(
    baseUrl: String,
    private val apiToken: String,
    val json: Json = defaultJson
) {
    val normalizedBaseUrl: String = validateLoopbackBaseUrl(baseUrl)

    private val _vaultLockedEvents = MutableSharedFlow<Unit>(extraBufferCapacity = 4)
    val vaultLockedEvents: SharedFlow<Unit> = _vaultLockedEvents.asSharedFlow()

    val metadataHttpClient: OkHttpClient = OkHttpClient.Builder()
        .connectTimeout(10, TimeUnit.SECONDS)
        .readTimeout(30, TimeUnit.SECONDS)
        .writeTimeout(30, TimeUnit.SECONDS)
        .callTimeout(60, TimeUnit.SECONDS)
        .addInterceptor { chain ->
            val original = chain.request()
            ensureLoopbackUrl(original.url.toString())
            val req = original.newBuilder()
                .header(HEADER_AUTH, "Bearer $apiToken")
                .header(HEADER_CLIENT, CLIENT_HEADER_VALUE)
                .build()
            chain.proceed(req)
        }
        .build()

    /**
     * 供大文件传输、Coil 图片流与 Media3 音视频流使用：不设短总超时，仅依赖空闲读写超时断开死连接。
     */
    val streamingHttpClient: OkHttpClient = metadataHttpClient.newBuilder()
        .readTimeout(30, TimeUnit.SECONDS)
        .writeTimeout(30, TimeUnit.SECONDS)
        .callTimeout(0, TimeUnit.SECONDS)
        .build()

    fun authorizedHeaders(): Map<String, String> = mapOf(
        HEADER_AUTH to "Bearer $apiToken",
        HEADER_CLIENT to CLIENT_HEADER_VALUE
    )

    fun buildAuthRequest(path: String): Request {
        val url = resolveUrl(path)
        return Request.Builder()
            .url(url)
            .header(HEADER_AUTH, "Bearer $apiToken")
            .header(HEADER_CLIENT, CLIENT_HEADER_VALUE)
            .build()
    }

    suspend fun getVaultStatus(): VaultStatusDto {
        val body = getJson("/api/vault/status")
        return json.decodeFromString(body)
    }

    suspend fun unlockVault(password: String): VaultStatusDto {
        val payload = json.encodeToString(VaultUnlockRequest(password = password))
        val body = postJson("/api/vault/unlock", payload)
        return json.decodeFromString(body)
    }

    suspend fun lockVault(): VaultStatusDto {
        val body = postJson("/api/vault/lock", "{}")
        return json.decodeFromString(body)
    }

    suspend fun listDrives(): ListDrivesResponseDto {
        val body = getJson("/api/drives")
        return json.decodeFromString(body)
    }

    suspend fun getQuickAccess(): QuickAccessResponseDto {
        val body = getJson("/api/quick-access")
        return json.decodeFromString(body)
    }

    suspend fun getPreflight(): PreflightResponseDto {
        val body = getJson("/api/preflight")
        return json.decodeFromString(body)
    }

    suspend fun toggleDriveMount(driveId: String, enable: Boolean): DriveMountResponseDto {
        val encodedId = URLEncoder.encode(driveId, "UTF-8").replace("+", "%20")
        val payload = json.encodeToString(DriveMountRequest(enable = enable))
        val body = postJson("/api/drives/$encodedId/mount", payload)
        return json.decodeFromString(body)
    }

    suspend fun listXferTasks(): XferTasksResponseDto {
        val body = getJson("/api/xfer/tasks")
        return json.decodeFromString(body)
    }

    suspend fun pauseXferTask(taskId: String) {
        postJson("/api/xfer/tasks/${encodePathSegment(taskId)}/pause", "{}")
    }

    suspend fun resumeXferTask(taskId: String) {
        postJson("/api/xfer/tasks/${encodePathSegment(taskId)}/resume", "{}")
    }

    suspend fun deleteXferTask(taskId: String, deleteTemp: Boolean = true) {
        val flag = if (deleteTemp) "1" else "0"
        deleteJson("/api/xfer/tasks/${encodePathSegment(taskId)}?delete_temp=$flag")
    }

    suspend fun clearDoneXferTasks() {
        postJson("/api/xfer/clear-done", "{}")
    }

    suspend fun getXferSpeedTier(): XferSpeedTierResponseDto {
        val body = getJson("/api/xfer/speed-tier")
        return json.decodeFromString(body)
    }

    suspend fun setXferSpeedTier(tier: String): XferSpeedTierResponseDto {
        val payload = json.encodeToString(XferSpeedTierRequest(tier = tier))
        val body = postJson("/api/xfer/speed-tier", payload)
        return json.decodeFromString(body)
    }

    suspend fun getXferLimits(): XferRateLimitsDto {
        val body = getJson("/api/xfer/limits")
        return json.decodeFromString(body)
    }

    suspend fun setXferLimits(uploadBps: Long? = null, downloadBps: Long? = null): XferRateLimitsDto {
        val payload = json.encodeToString(
            SetXferRateLimitsRequest(globalUploadBps = uploadBps, globalDownloadBps = downloadBps)
        )
        val body = postJson("/api/xfer/limits", payload)
        return json.decodeFromString(body)
    }

    suspend fun setXferTaskLimit(taskId: String, limitBps: Long) {
        val payload = json.encodeToString(SetXferTaskLimitRequest(limitBps = limitBps))
        postJson("/api/xfer/tasks/${encodePathSegment(taskId)}/limit", payload)
    }

    suspend fun getXferNetworkPolicy(): XferNetworkPolicyDto {
        val body = getJson("/api/xfer/network-policy")
        return json.decodeFromString(body)
    }

    suspend fun setXferNetworkPolicy(wifiOnly: Boolean): XferNetworkPolicyDto {
        val payload = json.encodeToString(SetXferNetworkPolicyRequest(wifiOnly = wifiOnly))
        val body = postJson("/api/xfer/network-policy", payload)
        return json.decodeFromString(body)
    }

    suspend fun getMobilePhotoBackup(): MobilePhotoBackupResponseDto {
        val body = getJson("/api/mobile/photo-backup")
        return json.decodeFromString(body)
    }

    suspend fun saveMobilePhotoBackup(req: SaveMobilePhotoBackupRequest): MobilePhotoBackupResponseDto {
        val payload = json.encodeToString(req)
        val body = putJson("/api/mobile/photo-backup", payload)
        return json.decodeFromString(body)
    }

    suspend fun runMobilePhotoBackup(sourceDirs: List<String>? = null): RunMobilePhotoBackupResponseDto {
        // Go 端 handleRunMobilePhotoBackup 扫描超时为 5 分钟，派生 310s 客户端避免提前断开
        val backupClient = metadataHttpClient.newBuilder()
            .readTimeout(310, TimeUnit.SECONDS)
            .callTimeout(310, TimeUnit.SECONDS)
            .build()
        val payload = json.encodeToString(RunMobilePhotoBackupRequest(sourceDirs = sourceDirs))
        val body = executeJson("POST", "/api/mobile/photo-backup/run", payload, backupClient)
        return json.decodeFromString(body)
    }

    suspend fun listOfflineCache(): OfflineCacheListResponseDto {
        val body = getJson("/api/offline-cache")
        return json.decodeFromString(body)
    }

    suspend fun pinOfflineCache(accountId: String, vfsPath: String): PinOfflineCacheResponseDto {
        val payload = json.encodeToString(PinOfflineCacheRequest(accountId = accountId, vfsPath = vfsPath))
        val body = postJson("/api/offline-cache/pin", payload)
        return json.decodeFromString(body)
    }

    suspend fun syncOfflineCache(itemId: String? = null): SyncOfflineCacheResponseDto {
        // Go 端 handleSyncOfflineCache 同步超时为 5 分钟，派生 310s 客户端
        val syncClient = metadataHttpClient.newBuilder()
            .readTimeout(310, TimeUnit.SECONDS)
            .callTimeout(310, TimeUnit.SECONDS)
            .build()
        val payload = json.encodeToString(SyncOfflineCacheRequest(id = itemId.orEmpty()))
        val body = executeJson("POST", "/api/offline-cache/sync", payload, syncClient)
        return json.decodeFromString(body)
    }

    suspend fun deleteOfflineCache(itemId: String): DeleteOfflineCacheResponseDto {
        val body = deleteJson("/api/offline-cache/${encodePathSegment(itemId)}")
        return json.decodeFromString(body)
    }

    fun buildOfflineCacheFileUrl(itemId: String): String {
        return "$normalizedBaseUrl/api/offline-cache/${encodePathSegment(itemId)}/file"
    }

    suspend fun updateVaultMasterPassword(req: VaultMasterPasswordRequest): VaultStatusDto {
        val payload = json.encodeToString(req)
        val body = postJson("/api/vault/master-password", payload)
        return json.decodeFromString(body)
    }

    suspend fun getShareSettings(): ShareSettingsResponseDto {
        val body = getJson("/api/share/settings")
        return json.decodeFromString(body)
    }

    suspend fun saveShareSettings(
        directLinkOptIn: Boolean,
        confirmTosRisk: Boolean
    ): SaveShareSettingsResponseDto {
        val payload = json.encodeToString(
            SaveShareSettingsRequest(
                directLinkOptIn = directLinkOptIn,
                confirmTosRisk = confirmTosRisk
            )
        )
        val body = postJson("/api/share/settings", payload)
        return json.decodeFromString(body)
    }

    suspend fun parseShareLink(req: ShareParseRequest): ShareParseResponseDto {
        val shareClient = metadataHttpClient.newBuilder()
            .readTimeout(50, TimeUnit.SECONDS)
            .callTimeout(50, TimeUnit.SECONDS)
            .build()
        val payload = json.encodeToString(req)
        val body = executeJson("POST", "/api/share/parse", payload, shareClient)
        return json.decodeFromString(body)
    }

    suspend fun saveShareToCloud(req: ShareSaveRequest): ShareSaveResponseDto {
        val shareClient = metadataHttpClient.newBuilder()
            .readTimeout(50, TimeUnit.SECONDS)
            .callTimeout(50, TimeUnit.SECONDS)
            .build()
        val payload = json.encodeToString(req)
        val body = executeJson("POST", "/api/share/save", payload, shareClient)
        return json.decodeFromString(body)
    }

    suspend fun getShareDirectLink(req: ShareDirectLinkRequest): ShareDirectLinkResponseDto {
        val shareClient = metadataHttpClient.newBuilder()
            .readTimeout(50, TimeUnit.SECONDS)
            .callTimeout(50, TimeUnit.SECONDS)
            .build()
        val payload = json.encodeToString(req)
        val body = executeJson("POST", "/api/share/direct-link", payload, shareClient)
        return json.decodeFromString(body)
    }

    suspend fun createTempShareMount(req: CreateTempShareMountRequest): TempShareMountDto {
        val shareClient = metadataHttpClient.newBuilder()
            .readTimeout(50, TimeUnit.SECONDS)
            .callTimeout(50, TimeUnit.SECONDS)
            .build()
        val payload = json.encodeToString(req)
        val body = executeJson("POST", "/api/share/temp-mounts", payload, shareClient)
        return json.decodeFromString(body)
    }

    suspend fun deleteTempShareMount(id: String) {
        deleteJson("/api/share/temp-mounts/${encodePathSegment(id)}")
    }

    suspend fun getRomGuides(manufacturer: String, brand: String): RomGuidesResponseDto {
        val qs = "manufacturer=${encodeQueryValue(manufacturer)}&brand=${encodeQueryValue(brand)}"
        val body = getJson("/api/mobile/rom-guides?$qs")
        return json.decodeFromString(body)
    }

    suspend fun getProbesSummary(): ProbesSummaryResponseDto {
        val body = getJson("/api/probes/summary")
        return json.decodeFromString(body)
    }

    suspend fun runProbes(): ProbesSummaryResponseDto {
        // Go 端 handleProbesRun 总超时为 90s，派生 95s 客户端避免提前掐断巡检结果
        val probeClient = metadataHttpClient.newBuilder()
            .readTimeout(95, TimeUnit.SECONDS)
            .callTimeout(95, TimeUnit.SECONDS)
            .build()
        val body = executeJson("POST", "/api/probes/run", "{}", probeClient)
        return json.decodeFromString(body)
    }

    suspend fun healAllDrives(accountId: String? = null): ProbesSummaryResponseDto {
        val healClient = metadataHttpClient.newBuilder()
            .readTimeout(95, TimeUnit.SECONDS)
            .callTimeout(95, TimeUnit.SECONDS)
            .build()
        val payload = if (accountId.isNullOrBlank()) {
            "{}"
        } else {
            json.encodeToString(mapOf("account_id" to accountId))
        }
        val body = executeJson("POST", "/api/probes/heal", payload, healClient)
        return json.decodeFromString(body)
    }

    suspend fun healDrive(driveId: String): DriveHealResultDto {
        val healClient = metadataHttpClient.newBuilder()
            .readTimeout(60, TimeUnit.SECONDS)
            .callTimeout(60, TimeUnit.SECONDS)
            .build()
        val body = executeJson("POST", "/api/drives/${encodePathSegment(driveId)}/heal", "{}", healClient)
        return json.decodeFromString(body)
    }

    fun buildThumbnailUrl(driveId: String, relPath: String, widthPx: Int = 320): String {
        val encId = encodePathSegment(driveId)
        val encPath = encodeQueryValue(relPath)
        return "$normalizedBaseUrl/api/drives/$encId/thumb?path=$encPath&w=$widthPx"
    }

    fun buildPreviewUrl(driveId: String, relPath: String): String {
        val encId = encodePathSegment(driveId)
        val encPath = encodeQueryValue(relPath)
        return "$normalizedBaseUrl/api/drives/$encId/preview?path=$encPath"
    }

    fun buildSubtitleUrl(driveId: String, relPath: String, offsetMs: Int = 0): String {
        val encId = encodePathSegment(driveId)
        val encPath = encodeQueryValue(relPath)
        val clamped = offsetMs.coerceIn(-60_000, 60_000)
        val offsetSuffix = if (clamped != 0) "&offset_ms=$clamped" else ""
        return "$normalizedBaseUrl/api/drives/$encId/subtitle?path=$encPath$offsetSuffix"
    }

    suspend fun getUpdateSettings(): UpdateSettingsDto {
        val body = getJson("/api/settings/update")
        return json.decodeFromString(body)
    }

    suspend fun checkForUpdates(): UpdateCheckResultDto {
        val checkClient = metadataHttpClient.newBuilder()
            .readTimeout(20, TimeUnit.SECONDS)
            .callTimeout(20, TimeUnit.SECONDS)
            .build()
        val body = executeJson("POST", "/api/settings/update/check", "{}", checkClient)
        return json.decodeFromString(body)
    }

    // ---- A2-01 云端相册时间轴与纯内存 EXIF ----

    suspend fun getDriveAlbumTimeline(driveId: String, dir: String = "/"): AlbumTimelineResponseDto {
        val encId = encodePathSegment(driveId)
        val cleanDir = dir.ifBlank { "/" }
        val timelineClient = metadataHttpClient.newBuilder()
            .readTimeout(45, TimeUnit.SECONDS)
            .callTimeout(60, TimeUnit.SECONDS)
            .build()
        val body = executeJson(
            method = "GET",
            path = "/api/drives/$encId/album-timeline?dir=${encodeQueryValue(cleanDir)}",
            jsonBody = null,
            client = timelineClient
        )
        return json.decodeFromString(body)
    }

    suspend fun getDrivePhotoExif(driveId: String, relPath: String): PhotoExifResponseDto {
        val encId = encodePathSegment(driveId)
        val body = getJson("/api/drives/$encId/exif?path=${encodeQueryValue(relPath)}")
        return json.decodeFromString(body)
    }

    // ---- A2-02 局域网 DLNA 投屏 ----

    suspend fun listDlnaDevices(): DlnaDevicesResponseDto {
        val body = getJson("/api/dlna/devices")
        return json.decodeFromString(body)
    }

    suspend fun castToDlna(req: DlnaCastRequest): DlnaCastResponseDto {
        val payload = json.encodeToString(req)
        val body = postJson("/api/dlna/cast", payload)
        return json.decodeFromString(body)
    }

    suspend fun controlDlna(req: DlnaControlRequest): DlnaControlResponseDto {
        val payload = buildJsonObject {
            put("control_url", req.controlUrl)
            put("action", req.action)
            if (req.positionSec != null) {
                put("position_sec", req.positionSec)
            }
        }.toString()
        val body = postJson("/api/dlna/control", payload)
        return json.decodeFromString(body)
    }

    // ---- A2-03 双轨回收站、全局删除门控与云端压缩包 ----

    suspend fun listTrash(accountId: String = "", track: String = "all"): TrashListResponseDto {
        val params = buildList {
            if (accountId.isNotBlank()) add("account_id=${encodeQueryValue(accountId.trim())}")
            if (track.isNotBlank()) add("track=${encodeQueryValue(track.trim())}")
        }
        val qs = if (params.isNotEmpty()) "?${params.joinToString("&")}" else ""
        val body = getJson("/api/trash$qs")
        return json.decodeFromString(body)
    }

    suspend fun restoreTrash(req: TrashRestoreRequest): TrashRestoreResponseDto {
        val payload = json.encodeToString(req)
        val body = postJson("/api/trash/restore", payload)
        return json.decodeFromString(body)
    }

    suspend fun purgeTrash(req: TrashPurgeRequest): TrashPurgeResponseDto {
        val payload = json.encodeToString(req)
        val body = postJson("/api/trash/purge", payload)
        return json.decodeFromString(body)
    }

    suspend fun getVfsSettings(): VfsSettingsDto {
        val body = getJson("/api/vfs/settings")
        return json.decodeFromString(body)
    }

    suspend fun setVfsSettings(allowDelete: Boolean): VfsSettingsDto {
        val payload = buildJsonObject { put("allow_delete", allowDelete) }.toString()
        val body = postJson("/api/vfs/settings", payload)
        return json.decodeFromString(body)
    }

    suspend fun listArchiveEntries(driveId: String, archivePath: String): ArchiveListResponseDto {
        val encId = encodePathSegment(driveId)
        val archiveClient = metadataHttpClient.newBuilder()
            .readTimeout(60, TimeUnit.SECONDS)
            .callTimeout(90, TimeUnit.SECONDS)
            .build()
        val body = executeJson(
            method = "GET",
            path = "/api/drives/$encId/archive/ls?path=${encodeQueryValue(archivePath)}",
            jsonBody = null,
            client = archiveClient
        )
        return json.decodeFromString(body)
    }

    fun buildArchivePreviewUrl(driveId: String, archivePath: String, entryPath: String): String {
        val encId = encodePathSegment(driveId)
        return resolveUrl(
            "/api/drives/$encId/archive/preview?path=${encodeQueryValue(archivePath)}&entry=${encodeQueryValue(entryPath)}"
        )
    }

    suspend fun fetchArchivePreviewText(
        driveId: String,
        archivePath: String,
        entryPath: String,
        maxBytes: Int = DEFAULT_PREVIEW_TEXT_MAX_BYTES
    ): String = withContext(Dispatchers.IO) {
        val url = buildArchivePreviewUrl(driveId, archivePath, entryPath)
        val req = Request.Builder().url(url).get().build()
        metadataHttpClient.newCall(req).execute().use { resp ->
            if (!resp.isSuccessful) {
                throw parseApiFailure(resp.code, resp.body?.string().orEmpty())
            }
            val stream = resp.body?.byteStream() ?: return@withContext ""
            val buf = ByteArray(8192)
            val out = java.io.ByteArrayOutputStream()
            while (out.size() < maxBytes) {
                val remain = maxBytes - out.size()
                val n = stream.read(buf, 0, minOf(buf.size, remain))
                if (n <= 0) break
                out.write(buf, 0, n)
            }
            out.toString(Charsets.UTF_8.name())
        }
    }

    suspend fun extractArchiveEntries(
        driveId: String,
        req: ArchiveExtractRequest
    ): ArchiveExtractResponseDto {
        val encId = encodePathSegment(driveId)
        val payload = json.encodeToString(req)
        val body = executeJson(
            method = "POST",
            path = "/api/drives/$encId/archive/extract",
            jsonBody = payload,
            client = streamingHttpClient
        )
        return json.decodeFromString(body)
    }

    // ---- A2-04 跨端局域网配对、全局/单盘代理设置与操作日志 ----

    suspend fun listLanCandidates(): LanCandidatesResponseDto {
        val body = getJson("/api/mobile/lan-candidates")
        return json.decodeFromString(body)
    }

    suspend fun createPairQr(req: CreatePairQrRequest): CreatePairQrResponseDto {
        val payload = json.encodeToString(req)
        val body = postJson("/api/mobile/pair/create", payload)
        return json.decodeFromString(body)
    }

    suspend fun importPairQr(req: ImportPairQrRequest): ImportPairQrResponseDto {
        val payload = buildJsonObject {
            put("qr_text", req.qrText)
            if (req.readOnly != null) {
                put("read_only", req.readOnly)
            }
        }.toString()
        val body = postJson("/api/mobile/pair/import", payload)
        return json.decodeFromString(body)
    }

    suspend fun listPairedPeers(): PairedPeersResponseDto {
        val body = getJson("/api/mobile/pair/peers")
        return json.decodeFromString(body)
    }

    suspend fun deletePairedPeer(id: String) {
        deleteJson("/api/mobile/pair/peers/${encodePathSegment(id)}")
    }

    suspend fun getGlobalProxySettings(): GlobalProxySettingsDto {
        val body = getJson("/api/settings/proxy")
        return json.decodeFromString(body)
    }

    suspend fun saveGlobalProxySettings(req: GlobalProxyUpdateRequest): GlobalProxySettingsDto {
        val payload = buildJsonObject {
            put("enabled", req.enabled)
            put("type", req.type)
            put("host", req.host)
            put("port", req.port)
            put("username", req.username)
            put("auth_pass", req.authPass)
            put("clear_auth_pass", req.clearAuthPass)
            if (req.proxiedDriveIds != null) {
                put("proxied_drive_ids", buildJsonArray {
                    req.proxiedDriveIds.forEach { add(JsonPrimitive(it)) }
                })
            }
            if (req.driveModes != null) {
                put("drive_modes", buildJsonObject {
                    req.driveModes.forEach { (k, v) -> put(k, v) }
                })
            }
        }.toString()
        val body = postJson("/api/settings/proxy", payload)
        return json.decodeFromString(body)
    }

    suspend fun testGlobalProxySettings(req: ProxyTestRequest): ProxyTestResponseDto {
        val payload = json.encodeToString(req)
        val body = postJson("/api/settings/proxy/test", payload)
        return json.decodeFromString(body)
    }

    suspend fun patchDriveSettings(
        driveId: String,
        req: PatchDriveSettingsRequest
    ): PatchDriveSettingsResponseDto {
        val payload = buildJsonObject {
            req.name?.let { put("name", it) }
            req.volumeName?.let { put("volume_name", it) }
            req.autoMount?.let { put("auto_mount", it) }
            req.readOnly?.let { put("read_only", it) }
            req.profile?.let { put("profile", it) }
            req.linkMode?.let { put("link_mode", it) }
            req.proxy?.let { put("proxy", it) }
            req.proxyMode?.let { put("proxy_mode", it) }
        }.toString()
        val encId = encodePathSegment(driveId)
        val body = patchJson("/api/drives/$encId/settings", payload)
        return json.decodeFromString(body)
    }

    suspend fun listOpLogs(
        status: String = "",
        opType: String = "",
        limit: Int = 50,
        offset: Int = 0
    ): OpLogListResponseDto {
        val params = buildList {
            if (status.isNotBlank()) add("status=${encodeQueryValue(status.trim())}")
            if (opType.isNotBlank()) add("op_type=${encodeQueryValue(opType.trim())}")
            add("limit=${limit.coerceIn(1, 200)}")
            add("offset=${offset.coerceAtLeast(0)}")
        }
        val body = getJson("/api/op-logs?${params.joinToString("&")}")
        return json.decodeFromString(body)
    }

    suspend fun retryOpLog(id: Long): OpLogRetryResponseDto {
        val url = resolveUrl("/api/op-logs/$id/retry")
        val req = Request.Builder()
            .url(url)
            .post("{}".toRequestBody(JSON_MEDIA_TYPE))
            .build()
        return withContext(Dispatchers.IO) {
            metadataHttpClient.newCall(req).execute().use { resp ->
                val raw = resp.body?.string().orEmpty()
                if (resp.code == RockPanApiException.HTTP_LOCKED) {
                    _vaultLockedEvents.tryEmit(Unit)
                    throw parseApiFailure(resp.code, raw)
                }
                val parsed = runCatching { json.decodeFromString<OpLogRetryResponseDto>(raw) }.getOrNull()
                if (!resp.isSuccessful) {
                    if (parsed != null && parsed.error.isNotBlank()) {
                        return@use parsed
                    }
                    throw parseApiFailure(resp.code, raw)
                }
                parsed ?: throw parseApiFailure(resp.code, raw)
            }
        }
    }

    // ---- A3-01 目录差异对比 ----

    suspend fun diffFolders(req: FolderDiffRequest): FolderDiffResponseDto {
        val payload = buildJsonObject {
            put("left_kind", req.leftKind)
            put("left_path", req.leftPath)
            put("right_kind", req.rightKind)
            put("right_path", req.rightPath)
            if (req.maxDepth > 0) put("max_depth", req.maxDepth)
            if (req.syncDirection.isNotBlank()) {
                put("sync_direction", req.syncDirection)
                put("sync_paths", buildJsonArray {
                    req.syncPaths.forEach { add(JsonPrimitive(it)) }
                })
                if (req.onConflict.isNotBlank()) put("on_conflict", req.onConflict)
            }
        }.toString()
        val diffClient = metadataHttpClient.newBuilder()
            .readTimeout(60, TimeUnit.SECONDS)
            .callTimeout(90, TimeUnit.SECONDS)
            .build()
        val body = executeJson("POST", "/api/vfs/diff", payload, diffClient)
        return json.decodeFromString(body)
    }

    // ---- A3-02 受控三方双向同步 ----

    suspend fun listSyncPairs(): SyncPairsListResponseDto {
        val body = getJson("/api/sync-pairs")
        return json.decodeFromString(body)
    }

    private fun encodeSyncPairPayload(req: SyncPairUpsertRequest): String = buildJsonObject {
        req.name?.let { put("name", it) }
        req.localDir?.let { put("local_dir", it) }
        req.accountId?.let { put("account_id", it) }
        req.remoteDir?.let { put("remote_dir", it) }
        req.deviceId?.let { put("device_id", it) }
        req.conflictPolicy?.let { put("conflict_policy", it) }
        req.deletePolicy?.let { put("delete_policy", it) }
        req.ignoreRules?.let { put("ignore_rules", it) }
        req.scheduleCron?.let { put("schedule_cron", it) }
        req.wifiOnly?.let { put("wifi_only", it) }
        req.enabled?.let { put("enabled", it) }
    }.toString()

    suspend fun createSyncPair(req: SyncPairUpsertRequest): SyncPairMutationResponseDto {
        val body = postJson("/api/sync-pairs", encodeSyncPairPayload(req))
        return json.decodeFromString(body)
    }

    suspend fun patchSyncPair(pairId: String, req: SyncPairUpsertRequest): SyncPairMutationResponseDto {
        val body = patchJson("/api/sync-pairs/${encodePathSegment(pairId)}", encodeSyncPairPayload(req))
        return json.decodeFromString(body)
    }

    suspend fun deleteSyncPair(pairId: String) {
        deleteJson("/api/sync-pairs/${encodePathSegment(pairId)}")
    }

    suspend fun dryRunSyncPair(pairId: String): SyncRunReportDto {
        val body = executeJson(
            method = "POST",
            path = "/api/sync-pairs/${encodePathSegment(pairId)}/dry-run",
            jsonBody = "{}",
            client = streamingHttpClient
        )
        return json.decodeFromString(body)
    }

    suspend fun runSyncPair(pairId: String): SyncRunReportDto {
        val body = executeJson(
            method = "POST",
            path = "/api/sync-pairs/${encodePathSegment(pairId)}/run",
            jsonBody = "{}",
            client = streamingHttpClient
        )
        return json.decodeFromString(body)
    }

    suspend fun listSyncConflicts(pairId: String, includeResolved: Boolean = true): SyncConflictsListResponseDto {
        val body = getJson("/api/sync-pairs/${encodePathSegment(pairId)}/conflicts?include_resolved=$includeResolved")
        return json.decodeFromString(body)
    }

    suspend fun resolveSyncConflict(
        pairId: String,
        conflictId: String,
        choice: String
    ): SyncConflictResolveResponseDto {
        val payload = buildJsonObject { put("choice", choice) }.toString()
        val body = executeJson(
            method = "POST",
            path = "/api/sync-pairs/${encodePathSegment(pairId)}/conflicts/${encodePathSegment(conflictId)}/resolve",
            jsonBody = payload,
            client = streamingHttpClient
        )
        return json.decodeFromString(body)
    }

    // ---- A3-03 单向增量备份 ----

    suspend fun listBackupJobs(): BackupJobsListResponseDto {
        val body = getJson("/api/backups")
        return json.decodeFromString(body)
    }

    suspend fun saveBackupJob(req: SaveBackupJobRequest): SaveBackupJobResponseDto {
        val payload = json.encodeToString(req)
        val client = if (req.runNow) {
            metadataHttpClient.newBuilder()
                .readTimeout(90, TimeUnit.SECONDS)
                .callTimeout(120, TimeUnit.SECONDS)
                .build()
        } else {
            metadataHttpClient
        }
        val body = executeJson("POST", "/api/backups", payload, client)
        return json.decodeFromString(body)
    }

    suspend fun runBackupJob(jobId: String): BackupRunReportDto {
        val runClient = metadataHttpClient.newBuilder()
            .readTimeout(150, TimeUnit.SECONDS)
            .callTimeout(180, TimeUnit.SECONDS)
            .build()
        val body = executeJson("POST", "/api/backups/${encodePathSegment(jobId)}/run", "{}", runClient)
        return json.decodeFromString(body)
    }

    suspend fun deleteBackupJob(jobId: String) {
        deleteJson("/api/backups/${encodePathSegment(jobId)}")
    }

    suspend fun getBackupJobState(jobId: String): BackupJobStateResponseDto {
        val body = getJson("/api/backups/${encodePathSegment(jobId)}/state")
        return json.decodeFromString(body)
    }

    suspend fun listBackupJobFailures(jobId: String): BackupFailuresResponseDto {
        val body = getJson("/api/backups/${encodePathSegment(jobId)}/failures")
        return json.decodeFromString(body)
    }

    suspend fun previewBackupIgnore(req: BackupIgnorePreviewRequest): BackupIgnorePreviewDto {
        val payload = json.encodeToString(req)
        val body = postJson("/api/backups/preview-ignore", payload)
        return json.decodeFromString(body)
    }

    suspend fun listDriveSubtitles(driveId: String, relPath: String): DriveSubtitlesResponseDto {
        val encId = encodePathSegment(driveId)
        val body = getJson("/api/drives/$encId/subtitles?path=${encodeQueryValue(relPath)}")
        return json.decodeFromString(body)
    }

    suspend fun getMediaProgress(driveId: String, relPath: String): MediaProgressDto {
        val qs = "drive_id=${encodeQueryValue(driveId)}&path=${encodeQueryValue(relPath)}"
        val body = getJson("/api/media/progress?$qs")
        return json.decodeFromString(body)
    }

    suspend fun getRecentMediaProgress(limit: Int = 20): RecentMediaProgressResponseDto {
        val safeLim = limit.coerceIn(1, 50)
        val body = getJson("/api/media/progress/recent?limit=$safeLim")
        return json.decodeFromString(body)
    }

    suspend fun fetchQrPngBytes(text: String): ByteArray = withContext(Dispatchers.IO) {
        val clean = text.trim()
        require(clean.isNotEmpty() && clean.toByteArray(Charsets.UTF_8).size <= 512) {
            "二维码文本长度须在 1~512 字节之间"
        }
        val req = Request.Builder()
            .url(resolveUrl("/api/tools/qr-png?text=${encodeQueryValue(clean)}"))
            .get()
            .build()
        metadataHttpClient.newCall(req).execute().use { resp ->
            val bytes = resp.body?.bytes() ?: ByteArray(0)
            if (!resp.isSuccessful) {
                throw parseApiFailure(resp.code, bytes.toString(Charsets.UTF_8))
            }
            require(bytes.size <= 512 * 1024) { "二维码图片超过大小上限" }
            bytes
        }
    }

    suspend fun deleteAccount(accountId: String) {
        val encId = encodePathSegment(accountId.trim())
        deleteJson("/api/accounts/$encId")
    }

    suspend fun saveMediaProgress(
        driveId: String,
        relPath: String,
        positionSec: Double,
        durationSec: Double,
        posterPath: String = ""
    ): MediaProgressDto {
        val payload = json.encodeToString(
            SaveMediaProgressRequest(
                driveId = driveId,
                path = relPath,
                positionSec = positionSec,
                durationSec = durationSec,
                posterPath = posterPath
            )
        )
        val body = postJson("/api/media/progress", payload)
        return json.decodeFromString(body)
    }

    suspend fun getMediaMeta(driveId: String, dir: String = ""): MediaMetaResponseDto {
        val qs = buildString {
            append("drive_id=").append(encodeQueryValue(driveId))
            if (dir.isNotBlank()) {
                append("&dir=").append(encodeQueryValue(dir))
            }
        }
        val body = getJson("/api/media/meta?$qs")
        return json.decodeFromString(body)
    }

    suspend fun getMediaPrefs(): MediaPrefsDto {
        val body = getJson("/api/media/prefs")
        return json.decodeFromString(body)
    }

    suspend fun saveMediaPrefs(prefs: MediaPrefsDto): MediaPrefsDto {
        val payload = json.encodeToString(prefs)
        val body = putJson("/api/media/prefs", payload)
        return json.decodeFromString(body)
    }

    suspend fun fetchPreviewText(
        driveId: String,
        relPath: String,
        maxBytes: Int = DEFAULT_PREVIEW_TEXT_MAX_BYTES
    ): String = withContext(Dispatchers.IO) {
        val url = buildPreviewUrl(driveId, relPath)
        val req = Request.Builder().url(url).get().build()
        metadataHttpClient.newCall(req).execute().use { resp ->
            val stream = resp.body?.byteStream()
            if (!resp.isSuccessful) {
                val raw = stream?.readBytes()?.toString(Charsets.UTF_8).orEmpty()
                throw parseApiFailure(resp.code, raw)
            }
            if (stream == null) return@use ""
            val out = java.io.ByteArrayOutputStream()
            val buf = ByteArray(16 * 1024)
            var total = 0
            while (true) {
                val n = stream.read(buf)
                if (n <= 0) break
                total += n
                if (total > maxBytes) {
                    throw RockPanApiException(
                        statusCode = 413,
                        errorCode = "preview_too_large",
                        message = "文本内容超过预览上限 (${maxBytes / 1024} KiB)"
                    )
                }
                out.write(buf, 0, n)
            }
            out.toString(Charsets.UTF_8.name())
        }
    }

    suspend fun saveDriveTextFile(
        driveId: String,
        req: SaveDriveTextRequest
    ): SaveDriveTextResponseDto {
        val encId = encodePathSegment(driveId)
        val payload = json.encodeToString(req)
        val body = postJson("/api/drives/$encId/save-text", payload)
        return json.decodeFromString(body)
    }

    /**
     * 使用 streamingHttpClient 将回环 URL 流式下载至私有临时文件（如 PDF 预览），超限自动中断并清理残留。
     */
    suspend fun downloadUrlToTempFile(
        url: String,
        destFile: File,
        maxBytes: Long = DEFAULT_TEMP_PREVIEW_MAX_BYTES
    ): Long = withContext(Dispatchers.IO) {
        ensureLoopbackUrl(url)
        destFile.parentFile?.mkdirs()
        val req = Request.Builder().url(url).get().build()
        try {
            streamingHttpClient.newCall(req).execute().use { resp ->
                if (!resp.isSuccessful) {
                    val raw = resp.body?.string().orEmpty()
                    throw parseApiFailure(resp.code, raw)
                }
                val body = resp.body ?: throw IOException("空响应体")
                val declaredLen = body.contentLength()
                if (declaredLen > maxBytes) {
                    throw RockPanApiException(
                        statusCode = 413,
                        errorCode = "preview_too_large",
                        message = "文件体积超出在线预览上限 (${maxBytes / (1024 * 1024)} MiB)"
                    )
                }
                var total = 0L
                FileOutputStream(destFile).use { fos ->
                    body.byteStream().use { input ->
                        val buf = ByteArray(64 * 1024)
                        while (true) {
                            val n = input.read(buf)
                            if (n <= 0) break
                            total += n
                            if (total > maxBytes) {
                                throw RockPanApiException(
                                    statusCode = 413,
                                    errorCode = "preview_too_large",
                                    message = "文件体积超出在线预览上限 (${maxBytes / (1024 * 1024)} MiB)"
                                )
                            }
                            fos.write(buf, 0, n)
                        }
                    }
                    fos.flush()
                }
                total
            }
        } catch (err: Throwable) {
            runCatching { destFile.delete() }
            throw err
        }
    }

    suspend fun listMounts(): ListMountsResponseDto {
        val body = getJson("/api/mounts")
        return json.decodeFromString(body)
    }

    suspend fun listDriveFiles(
        driveId: String,
        path: String = "/",
        sortBy: String = "name",
        order: String = "asc",
        query: String = ""
    ): DriveFilesResponseDto {
        val encId = encodePathSegment(driveId)
        val qs = buildString {
            append("path=").append(encodeQueryValue(path))
            append("&sort_by=").append(encodeQueryValue(sortBy))
            append("&order=").append(encodeQueryValue(order))
            if (query.isNotBlank()) {
                append("&q=").append(encodeQueryValue(query))
            }
        }
        val body = getJson("/api/drives/$encId/files?$qs")
        return json.decodeFromString(body)
    }

    suspend fun statDriveEntry(driveId: String, relPath: String): DriveEntryStatDto {
        val encId = encodePathSegment(driveId)
        val body = getJson("/api/drives/$encId/stat?path=${encodeQueryValue(relPath)}")
        return json.decodeFromString(body)
    }

    suspend fun getDriveStreamUrl(driveId: String, relPath: String): DriveStreamUrlResponseDto {
        val encId = encodePathSegment(driveId)
        val body = getJson("/api/drives/$encId/stream-url?path=${encodeQueryValue(relPath)}")
        return json.decodeFromString(body)
    }

    suspend fun getDriveWriteTarget(driveId: String, relDir: String): DriveWriteTargetResponseDto {
        val encId = encodePathSegment(driveId)
        val body = getJson("/api/drives/$encId/write-target?dir=${encodeQueryValue(relDir)}")
        return json.decodeFromString(body)
    }

    suspend fun createDriveFolder(
        driveId: String,
        parentPath: String,
        name: String,
        recursive: Boolean = false
    ) {
        val encId = encodePathSegment(driveId)
        val payload = json.encodeToString(
            DriveMkdirRequest(parentPath = parentPath, name = name, recursive = recursive)
        )
        postJson("/api/drives/$encId/mkdir", payload)
    }

    suspend fun createDriveFile(
        driveId: String,
        parentPath: String,
        name: String,
        onConflict: String = "rename"
    ) {
        val encId = encodePathSegment(driveId)
        val payload = json.encodeToString(
            DriveCreateFileRequest(parentPath = parentPath, name = name, onConflict = onConflict)
        )
        postJson("/api/drives/$encId/create-file", payload)
    }

    /**
     * 使用 streamingHttpClient 流式上传文件至目标网盘目录（不设短总超时，避免大文件被掐断）。
     */
    suspend fun uploadDriveFile(
        driveId: String,
        targetDir: String,
        fileName: String,
        requestBody: RequestBody,
        onConflict: String = "rename"
    ): String = withContext(Dispatchers.IO) {
        val encId = encodePathSegment(driveId)
        val url = resolveUrl(
            "/api/drives/$encId/upload?dir=${encodeQueryValue(targetDir)}&on_conflict=${encodeQueryValue(onConflict)}&ensure_dir=true"
        )
        val multipart = MultipartBody.Builder()
            .setType(MultipartBody.FORM)
            .addFormDataPart("dir", targetDir)
            .addFormDataPart("on_conflict", onConflict)
            .addFormDataPart("ensure_dir", "true")
            .addFormDataPart("file", fileName, requestBody)
            .build()
        val req = Request.Builder().url(url).post(multipart).build()
        streamingHttpClient.newCall(req).execute().use { resp ->
            val raw = resp.body?.string().orEmpty()
            if (!resp.isSuccessful) {
                throw parseApiFailure(resp.code, raw)
            }
            raw
        }
    }

    suspend fun renameVfsEntry(fullVfsPath: String, newName: String) {
        val payload = json.encodeToString(VfsRenameRequest(path = fullVfsPath, newName = newName))
        postJson("/api/vfs/rename", payload)
    }

    suspend fun moveVfsEntry(srcVfsPath: String, dstVfsDir: String, onConflict: String = "rename") {
        val payload = json.encodeToString(
            VfsMoveRequest(srcPath = srcVfsPath, dstDir = dstVfsDir, onConflict = onConflict)
        )
        postJson("/api/vfs/move", payload)
    }

    suspend fun copyVfsEntry(srcVfsPath: String, dstVfsDir: String, onConflict: String = "rename") {
        val payload = json.encodeToString(
            VfsCopyRequest(srcPath = srcVfsPath, dstDir = dstVfsDir, onConflict = onConflict)
        )
        postJson("/api/vfs/copy", payload)
    }

    suspend fun deleteVfsEntry(fullVfsPath: String, confirmName: String) {
        val payload = json.encodeToString(
            VfsDeleteRequest(path = fullVfsPath, confirmName = confirmName)
        )
        postJson("/api/vfs/delete", payload)
    }

    suspend fun searchFiles(
        query: String,
        scope: String = "all",
        driveId: String? = null,
        path: String? = null,
        category: String = "",
        sortBy: String = "mtime",
        limit: Int = 100
    ): SearchResponseDto {
        val qs = buildString {
            append("q=").append(encodeQueryValue(query))
            append("&scope=").append(encodeQueryValue(scope))
            append("&sort_by=").append(encodeQueryValue(sortBy))
            append("&limit=").append(limit)
            if (!driveId.isNullOrBlank()) {
                append("&drive_id=").append(encodeQueryValue(driveId))
            }
            if (!path.isNullOrBlank()) {
                append("&path=").append(encodeQueryValue(path))
            }
            if (category.isNotBlank()) {
                append("&category=").append(encodeQueryValue(category))
            }
        }
        val body = getJson("/api/search?$qs")
        return json.decodeFromString(body)
    }

    suspend fun addFavorite(req: QuickAccessUpsertRequestDto) {
        postJson("/api/quick-access/favorites", json.encodeToString(req))
    }

    suspend fun removeFavorite(driveId: String, relPath: String) {
        deleteJson(
            "/api/quick-access/favorites?drive_id=${encodeQueryValue(driveId)}&path=${encodeQueryValue(relPath)}"
        )
    }

    suspend fun reorderFavorites(items: List<QuickAccessOrderKeyDto>): QuickAccessResponseDto {
        val payload = json.encodeToString(QuickAccessReorderRequestDto(items = items))
        val body = putJson("/api/quick-access/favorites/order", payload)
        return json.decodeFromString(body)
    }

    suspend fun getDriveConnectCatalog(client: String = "android"): DriveConnectCatalogResponseDto {
        val body = getJson("/api/drives/connect/catalog?client=${encodeQueryValue(client)}")
        return json.decodeFromString(body)
    }

    suspend fun startDriveConnect(req: DriveConnectStartRequest): DriveConnectSessionDto {
        val connectClient = metadataHttpClient.newBuilder()
            .readTimeout(40, TimeUnit.SECONDS)
            .callTimeout(40, TimeUnit.SECONDS)
            .build()
        val payload = json.encodeToString(req)
        val body = executeJson("POST", "/api/drives/connect/start", payload, connectClient)
        return json.decodeFromString(body)
    }

    suspend fun pollDriveConnectStatus(connectId: String): DriveConnectSessionDto {
        val encId = encodePathSegment(connectId)
        val body = getJson("/api/drives/connect/$encId/status")
        return json.decodeFromString(body)
    }

    suspend fun verifyDriveConnect(
        connectId: String,
        req: DriveConnectVerifyRequest
    ): DriveConnectSessionDto {
        val verifyClient = metadataHttpClient.newBuilder()
            .readTimeout(45, TimeUnit.SECONDS)
            .callTimeout(45, TimeUnit.SECONDS)
            .build()
        val encId = encodePathSegment(connectId)
        val payload = json.encodeToString(req)
        val body = executeJson("POST", "/api/drives/connect/$encId/verify", payload, verifyClient)
        return json.decodeFromString(body)
    }

    suspend fun validatePresetDir(driver: String, rootDir: String): ValidatePresetDirResponseDto {
        val payload = json.encodeToString(ValidatePresetDirRequest(driver = driver, rootDir = rootDir))
        val body = postJson("/api/drives/connect/validate-dir", payload)
        return json.decodeFromString(body)
    }

    suspend fun listOAuthApps(): OAuthAppsListResponseDto {
        val body = getJson("/api/settings/oauth-apps")
        return json.decodeFromString(body)
    }

    suspend fun saveOAuthApp(req: OAuthAppSaveRequest): OAuthAppMutationResponseDto {
        val payload = json.encodeToString(req)
        val body = postJson("/api/settings/oauth-apps", payload)
        return json.decodeFromString(body)
    }

    suspend fun deleteOAuthApp(driver: String): OAuthAppMutationResponseDto {
        val encDriver = encodePathSegment(driver)
        val body = deleteJson("/api/settings/oauth-apps/$encDriver")
        return json.decodeFromString(body)
    }

    suspend fun detectLocalProxies(): ProxyDetectResponseDto {
        val body = getJson("/api/proxy/detect")
        return json.decodeFromString(body)
    }

    suspend fun createAccount(req: CreateAccountRequest): CreateAccountResponseDto {
        val payload = json.encodeToString(req)
        val body = postJson("/api/accounts", payload)
        return json.decodeFromString(body)
    }

    // ---- A3-04 跨盘查重与空目录清理 ----

    suspend fun startDedupeScan(req: DedupeScanRequest = DedupeScanRequest()): DedupeScanDto {
        val payload = buildJsonObject {
            put("drive_ids", buildJsonArray { req.driveIds.forEach { add(JsonPrimitive(it)) } })
            put("min_size_bytes", req.minSizeBytes)
            put("include_empty", req.includeEmpty)
            put("match_mode", req.matchMode)
            put("include_encrypted", req.includeEncrypted)
            put("max_depth", req.maxDepth)
            put("max_files", req.maxFiles)
        }.toString()
        val body = postJson("/api/dedupe/scans", payload)
        return json.decodeFromString(body)
    }

    suspend fun getLatestDedupeScan(): DedupeScanDto {
        val body = getJson("/api/dedupe/scans/latest")
        return json.decodeFromString(body)
    }

    suspend fun getDedupeScan(scanId: String): DedupeScanDto {
        val body = getJson("/api/dedupe/scans/${encodePathSegment(scanId)}")
        return json.decodeFromString(body)
    }

    suspend fun cancelDedupeScan(scanId: String): DedupeScanDto {
        val body = postJson("/api/dedupe/scans/${encodePathSegment(scanId)}/cancel", "{}")
        return json.decodeFromString(body)
    }

    suspend fun cleanDedupe(req: DedupeCleanRequest): DedupeCleanResponseDto {
        val client = metadataHttpClient.newBuilder()
            .readTimeout(90, TimeUnit.SECONDS)
            .callTimeout(90, TimeUnit.SECONDS)
            .build()
        val payload = buildJsonObject {
            put("scan_id", req.scanId)
            put(
                "items",
                buildJsonArray {
                    req.items.forEach { tgt ->
                        add(
                            buildJsonObject {
                                put("drive_id", tgt.driveId)
                                put("path", tgt.path)
                            }
                        )
                    }
                }
            )
            put("confirm_count", req.confirmCount)
            put("confirm_text", req.confirmText)
            put("allow_delete_all_in_group", req.allowDeleteAllInGroup)
        }.toString()
        val body = executeJson("POST", "/api/dedupe/clean", payload, client)
        return json.decodeFromString(body)
    }

    suspend fun startEmptyDirScan(req: EmptyDirScanRequest = EmptyDirScanRequest()): EmptyDirScanDto {
        val payload = buildJsonObject {
            put("drive_ids", buildJsonArray { req.driveIds.forEach { add(JsonPrimitive(it)) } })
            put("max_depth", req.maxDepth)
            put("max_dirs", req.maxDirs)
        }.toString()
        val body = postJson("/api/storage/empty-dirs/scans", payload)
        return json.decodeFromString(body)
    }

    suspend fun getLatestEmptyDirScan(): EmptyDirScanDto {
        val body = getJson("/api/storage/empty-dirs/scans/latest")
        return json.decodeFromString(body)
    }

    suspend fun getEmptyDirScan(scanId: String): EmptyDirScanDto {
        val body = getJson("/api/storage/empty-dirs/scans/${encodePathSegment(scanId)}")
        return json.decodeFromString(body)
    }

    suspend fun cancelEmptyDirScan(scanId: String): EmptyDirScanDto {
        val body = postJson("/api/storage/empty-dirs/scans/${encodePathSegment(scanId)}/cancel", "{}")
        return json.decodeFromString(body)
    }

    suspend fun cleanEmptyDirs(vfsPaths: List<String>): CleanEmptyDirsResponseDto {
        val client = metadataHttpClient.newBuilder()
            .readTimeout(90, TimeUnit.SECONDS)
            .callTimeout(90, TimeUnit.SECONDS)
            .build()
        val payload = json.encodeToString(CleanEmptyDirsRequest(vfsPaths = vfsPaths))
        val body = executeJson("POST", "/api/storage/clean-empty-dirs", payload, client)
        return json.decodeFromString(body)
    }

    // ---- A3-05 批量重命名 ----

    private fun buildBatchRenamePayload(paths: List<String>, rules: List<BatchRenameRuleDto>): String =
        buildJsonObject {
            put("paths", buildJsonArray { paths.forEach { add(JsonPrimitive(it)) } })
            put(
                "rules",
                buildJsonArray {
                    rules.forEach { r ->
                        add(
                            buildJsonObject {
                                put("type", r.type)
                                if (r.find.isNotEmpty()) put("find", r.find)
                                if (r.replace.isNotEmpty()) put("replace", r.replace)
                                if (r.useRegex) put("use_regex", true)
                                if (r.ignoreCase) put("ignore_case", true)
                                if (r.prefix.isNotEmpty()) put("prefix", r.prefix)
                                if (r.suffix.isNotEmpty()) put("suffix", r.suffix)
                                if (r.type == "sequence") {
                                    put("start", r.start)
                                    put("step", r.step)
                                    put("pad_width", r.padWidth)
                                }
                                if (r.caseMode.isNotEmpty()) put("case_mode", r.caseMode)
                            }
                        )
                    }
                }
            )
        }.toString()

    suspend fun previewBatchRename(
        driveId: String,
        paths: List<String>,
        rules: List<BatchRenameRuleDto>
    ): BatchRenamePreviewResponseDto {
        val payload = buildBatchRenamePayload(paths, rules)
        val body = postJson("/api/drives/${encodePathSegment(driveId)}/batch-rename/preview", payload)
        return json.decodeFromString(body)
    }

    suspend fun executeBatchRename(
        driveId: String,
        paths: List<String>,
        rules: List<BatchRenameRuleDto>
    ): BatchRenameExecuteResponseDto {
        val client = metadataHttpClient.newBuilder()
            .readTimeout(60, TimeUnit.SECONDS)
            .callTimeout(60, TimeUnit.SECONDS)
            .build()
        val payload = buildBatchRenamePayload(paths, rules)
        val body = executeJson(
            "POST",
            "/api/drives/${encodePathSegment(driveId)}/batch-rename/execute",
            payload,
            client
        )
        return json.decodeFromString(body)
    }

    suspend fun rollbackBatchRename(driveId: String, batchId: String): BatchRenameRollbackResponseDto {
        val client = metadataHttpClient.newBuilder()
            .readTimeout(60, TimeUnit.SECONDS)
            .callTimeout(60, TimeUnit.SECONDS)
            .build()
        val payload = json.encodeToString(BatchRenameRollbackRequest(batchId = batchId))
        val body = executeJson(
            "POST",
            "/api/drives/${encodePathSegment(driveId)}/batch-rename/rollback",
            payload,
            client
        )
        return json.decodeFromString(body)
    }

    // ---- A3-06 自动化整理规则 ----

    private fun buildAutoRulePayload(req: AutoRuleUpsertRequest): String =
        buildJsonObject {
            put("name", req.name)
            put("source_kind", req.sourceKind)
            put("source_account_id", req.sourceAccountId)
            put("source_dir", req.sourceDir)
            put("target_account_id", req.targetAccountId)
            put("target_dir", req.targetDir)
            put("action", req.action)
            put("match_exts", buildJsonArray { req.matchExts.forEach { add(JsonPrimitive(it)) } })
            put("match_regex", req.matchRegex)
            put("min_bytes", req.minBytes)
            put("max_bytes", req.maxBytes)
            put("min_age_sec", req.minAgeSec)
            put("schedule_cron", req.scheduleCron)
            put("wifi_only", req.wifiOnly)
            put("enabled", req.enabled)
        }.toString()

    suspend fun listAutoRules(): AutoRulesListResponseDto {
        val body = getJson("/api/auto-rules")
        return json.decodeFromString(body)
    }

    suspend fun createAutoRule(req: AutoRuleUpsertRequest): AutoRuleMutationResponseDto {
        val body = postJson("/api/auto-rules", buildAutoRulePayload(req))
        return json.decodeFromString(body)
    }

    suspend fun patchAutoRule(ruleId: String, req: AutoRuleUpsertRequest): AutoRuleMutationResponseDto {
        val body = patchJson("/api/auto-rules/${encodePathSegment(ruleId)}", buildAutoRulePayload(req))
        return json.decodeFromString(body)
    }

    suspend fun toggleAutoRule(ruleId: String, enabled: Boolean): AutoRuleMutationResponseDto {
        val payload = buildJsonObject { put("enabled", enabled) }.toString()
        val body = patchJson("/api/auto-rules/${encodePathSegment(ruleId)}", payload)
        return json.decodeFromString(body)
    }

    suspend fun deleteAutoRule(ruleId: String) {
        deleteJson("/api/auto-rules/${encodePathSegment(ruleId)}")
    }

    suspend fun dryRunAutoRule(ruleId: String): AutoRuleRunResultDto {
        val client = metadataHttpClient.newBuilder()
            .readTimeout(60, TimeUnit.SECONDS)
            .callTimeout(60, TimeUnit.SECONDS)
            .build()
        val body = executeJson(
            "POST",
            "/api/auto-rules/${encodePathSegment(ruleId)}/dry-run",
            "{}",
            client
        )
        return json.decodeFromString(body)
    }

    suspend fun runAutoRule(ruleId: String): AutoRuleRunResultDto {
        val client = metadataHttpClient.newBuilder()
            .readTimeout(90, TimeUnit.SECONDS)
            .callTimeout(90, TimeUnit.SECONDS)
            .build()
        val body = executeJson(
            "POST",
            "/api/auto-rules/${encodePathSegment(ruleId)}/run",
            "{}",
            client
        )
        return json.decodeFromString(body)
    }

    // ---- A3-07 多盘合并池编排 ----

    private fun buildUnionPoolPayload(req: UnionPoolUpsertRequest): String =
        buildJsonObject {
            put("name", req.name)
            put(
                "members",
                buildJsonArray {
                    req.members.forEach { m ->
                        add(
                            buildJsonObject {
                                put("account_id", m.accountId)
                                put("root_path", m.rootPath)
                                put("priority", m.priority)
                                put("read_only", m.readOnly)
                            }
                        )
                    }
                }
            )
            put("write_policy", req.writePolicy)
            put("read_policy", req.readPolicy)
            put("enabled", req.enabled)
        }.toString()

    suspend fun listUnionPools(): UnionPoolsListResponseDto {
        val body = getJson("/api/unions")
        return json.decodeFromString(body)
    }

    suspend fun createUnionPool(req: UnionPoolUpsertRequest): UnionPoolDto {
        val body = postJson("/api/unions", buildUnionPoolPayload(req))
        return json.decodeFromString(body)
    }

    suspend fun patchUnionPool(poolId: String, req: UnionPoolUpsertRequest): UnionPoolDto {
        val body = patchJson("/api/unions/${encodePathSegment(poolId)}", buildUnionPoolPayload(req))
        return json.decodeFromString(body)
    }

    suspend fun toggleUnionPool(poolId: String, enabled: Boolean): UnionPoolDto {
        val payload = buildJsonObject { put("enabled", enabled) }.toString()
        val body = patchJson("/api/unions/${encodePathSegment(poolId)}", payload)
        return json.decodeFromString(body)
    }

    suspend fun deleteUnionPool(poolId: String) {
        deleteJson("/api/unions/${encodePathSegment(poolId)}")
    }

    // ---- A3-08 .rpbak 加密迁移包导出与导入 ----

    suspend fun exportMigrationBundle(passphrase: String): ByteArray = withContext(Dispatchers.IO) {
        val url = resolveUrl("/api/migration/export")
        val exportClient = metadataHttpClient.newBuilder()
            .readTimeout(45, TimeUnit.SECONDS)
            .callTimeout(45, TimeUnit.SECONDS)
            .build()
        val payload = json.encodeToString(MigrationExportRequest(passphrase = passphrase))
        val req = Request.Builder()
            .url(url)
            .post(payload.toRequestBody(JSON_MEDIA_TYPE))
            .build()
        exportClient.newCall(req).execute().use { resp ->
            val stream = resp.body?.byteStream()
            if (!resp.isSuccessful) {
                val raw = stream?.readBytes()?.toString(Charsets.UTF_8).orEmpty()
                throw parseApiFailure(resp.code, raw)
            }
            if (stream == null) throw IOException("导出的迁移包内容为空")
            val out = java.io.ByteArrayOutputStream()
            val buf = ByteArray(16 * 1024)
            var total = 0L
            while (true) {
                val n = stream.read(buf)
                if (n <= 0) break
                total += n
                if (total > MAX_MIGRATION_BUNDLE_BYTES) {
                    throw RockPanApiException(
                        statusCode = 413,
                        errorCode = "migration_bundle_too_large",
                        message = "迁移包超出 32 MiB 上限"
                    )
                }
                out.write(buf, 0, n)
            }
            val bytes = out.toByteArray()
            if (bytes.isEmpty()) throw IOException("导出的迁移包内容为空")
            bytes
        }
    }

    suspend fun importMigrationBundle(
        bundleBytes: ByteArray,
        passphrase: String,
        conflictPolicy: String = "skip"
    ): MigrationImportSummaryDto = withContext(Dispatchers.IO) {
        val url = resolveUrl("/api/migration/import")
        val importClient = metadataHttpClient.newBuilder()
            .readTimeout(45, TimeUnit.SECONDS)
            .callTimeout(45, TimeUnit.SECONDS)
            .build()
        val multipart = MultipartBody.Builder()
            .setType(MultipartBody.FORM)
            .addFormDataPart("passphrase", passphrase)
            .addFormDataPart("conflict_policy", conflictPolicy)
            .addFormDataPart(
                "file",
                "backup.rpbak",
                bundleBytes.toRequestBody("application/octet-stream".toMediaType())
            )
            .build()
        val req = Request.Builder()
            .url(url)
            .post(multipart)
            .build()
        importClient.newCall(req).execute().use { resp ->
            val raw = resp.body?.string().orEmpty()
            if (!resp.isSuccessful) {
                throw parseApiFailure(resp.code, raw)
            }
            json.decodeFromString(raw)
        }
    }

    suspend fun recordRecent(req: QuickAccessUpsertRequestDto) {
        postJson("/api/quick-access/recents", json.encodeToString(req))
    }

    suspend fun getSyncMountLanIps(): SyncMountLanIpsResponseDto =
        withContext(Dispatchers.IO) {
            val raw = getJson("/api/sync-mount/lan-ips")
            json.decodeFromString(raw)
        }

    suspend fun previewSyncMount(req: SyncMountPreviewRequest): SyncMountPreviewResponseDto =
        withContext(Dispatchers.IO) {
            val raw = postJson("/api/sync-mount/preview", json.encodeToString(req))
            json.decodeFromString(raw)
        }

    suspend fun applySyncMount(req: SyncMountApplyRequest): SyncMountApplyResponseDto =
        withContext(Dispatchers.IO) {
            val payload = kotlinx.serialization.json.buildJsonObject {
                put("staging_id", kotlinx.serialization.json.JsonPrimitive(req.stagingId))
                put("selected_account_ids", kotlinx.serialization.json.buildJsonArray {
                    req.selectedAccountIds.forEach { add(kotlinx.serialization.json.JsonPrimitive(it)) }
                })
                put("conflict_policy", kotlinx.serialization.json.JsonPrimitive(req.conflictPolicy))
                put("auto_mount", kotlinx.serialization.json.JsonPrimitive(req.autoMount))
                req.selectedExtras?.let { ex ->
                    put("selected_extras", kotlinx.serialization.json.buildJsonObject {
                        put("global_proxy", kotlinx.serialization.json.JsonPrimitive(ex.globalProxy))
                        put("oauth_apps", kotlinx.serialization.json.JsonPrimitive(ex.oauthApps))
                        put("union_pools", kotlinx.serialization.json.JsonPrimitive(ex.unionPools))
                        put("favorites", kotlinx.serialization.json.JsonPrimitive(ex.favorites))
                        put("media_prefs", kotlinx.serialization.json.JsonPrimitive(ex.mediaPrefs))
                    })
                }
            }.toString()
            // 派生独立长超时 OkHttp 客户端（readTimeout=75s），避免多盘慢网并发挂载时早于服务端 65s 上限提前超时。
            val applyClient = metadataHttpClient.newBuilder()
                .readTimeout(75, TimeUnit.SECONDS)
                .callTimeout(80, TimeUnit.SECONDS)
                .build()
            val raw = executeJson("POST", "/api/sync-mount/apply", payload, applyClient)
            json.decodeFromString(raw)
        }

    suspend fun decodeSyncMountQrImage(imageBytes: ByteArray, fileName: String = "qr.png"): SyncMountDecodeImageResponseDto =
        withContext(Dispatchers.IO) {
            val url = resolveUrl("/api/sync-mount/decode-image")
            val multipart = MultipartBody.Builder()
                .setType(MultipartBody.FORM)
                .addFormDataPart(
                    "file",
                    fileName,
                    imageBytes.toRequestBody("image/*".toMediaType())
                )
                .build()
            val req = Request.Builder()
                .url(url)
                .post(multipart)
                .build()
            metadataHttpClient.newCall(req).execute().use { resp ->
                val raw = resp.body?.string().orEmpty()
                if (!resp.isSuccessful) {
                    throw parseApiFailure(resp.code, raw)
                }
                json.decodeFromString(raw)
            }
        }

    suspend fun createSyncMountSession(req: SyncMountCreateSessionRequest): SyncMountSessionCreateDto =
        withContext(Dispatchers.IO) {
            val payload = kotlinx.serialization.json.buildJsonObject {
                put("drive_ids", kotlinx.serialization.json.buildJsonArray {
                    req.driveIds.forEach { add(kotlinx.serialization.json.JsonPrimitive(it)) }
                })
                put("mode", kotlinx.serialization.json.JsonPrimitive(req.mode))
                put("ttl_seconds", kotlinx.serialization.json.JsonPrimitive(req.ttlSeconds))
                put("include_crypt", kotlinx.serialization.json.JsonPrimitive(req.includeCrypt))
                if (req.bindIps.isNotEmpty()) {
                    put("bind_ips", kotlinx.serialization.json.buildJsonArray {
                        req.bindIps.forEach { add(kotlinx.serialization.json.JsonPrimitive(it)) }
                    })
                }
                req.extras?.let { ex ->
                    put("extras", kotlinx.serialization.json.buildJsonObject {
                        put("global_proxy", kotlinx.serialization.json.JsonPrimitive(ex.globalProxy))
                        put("oauth_apps", kotlinx.serialization.json.JsonPrimitive(ex.oauthApps))
                        put("union_pools", kotlinx.serialization.json.JsonPrimitive(ex.unionPools))
                        put("favorites", kotlinx.serialization.json.JsonPrimitive(ex.favorites))
                        put("media_prefs", kotlinx.serialization.json.JsonPrimitive(ex.mediaPrefs))
                    })
                }
            }.toString()
            val raw = postJson("/api/sync-mount/sessions", payload)
            json.decodeFromString(raw)
        }

    suspend fun getSyncMountSession(id: String): SyncMountSessionSnapshotDto =
        withContext(Dispatchers.IO) {
            val raw = getJson("/api/sync-mount/sessions/${encodePathSegment(id)}")
            json.decodeFromString(raw)
        }

    suspend fun revokeSyncMountSession(id: String) {
        withContext(Dispatchers.IO) {
            deleteJson("/api/sync-mount/sessions/${encodePathSegment(id)}")
        }
    }

    suspend fun createSyncMountReceiveSession(req: SyncMountReceiveCreateRequest): SyncMountReceiveCreateDto =
        withContext(Dispatchers.IO) {
            val payload = kotlinx.serialization.json.buildJsonObject {
                put("ttl_seconds", kotlinx.serialization.json.JsonPrimitive(req.ttlSeconds))
                put("allow_crypt", kotlinx.serialization.json.JsonPrimitive(req.allowCrypt))
                put("conflict_policy", kotlinx.serialization.json.JsonPrimitive(req.conflictPolicy))
                put("target_device", kotlinx.serialization.json.JsonPrimitive(req.targetDevice))
                if (req.bindIps.isNotEmpty()) {
                    put("bind_ips", kotlinx.serialization.json.buildJsonArray {
                        req.bindIps.forEach { add(kotlinx.serialization.json.JsonPrimitive(it)) }
                    })
                }
            }.toString()
            val raw = postJson("/api/sync-mount/receive-sessions", payload)
            json.decodeFromString(raw)
        }

    suspend fun getSyncMountReceiveSession(id: String): SyncMountReceiveSnapshotDto =
        withContext(Dispatchers.IO) {
            val raw = getJson("/api/sync-mount/receive-sessions/${encodePathSegment(id)}")
            json.decodeFromString(raw)
        }

    suspend fun revokeSyncMountReceiveSession(id: String) {
        withContext(Dispatchers.IO) {
            deleteJson("/api/sync-mount/receive-sessions/${encodePathSegment(id)}")
        }
    }

    suspend fun probeSyncMountPushTarget(req: SyncMountPushProbeRequest): SyncMountPushProbeResponseDto =
        withContext(Dispatchers.IO) {
            val payload = kotlinx.serialization.json.buildJsonObject {
                req.qrUri?.takeIf { it.isNotBlank() }?.let {
                    put("qr_uri", kotlinx.serialization.json.JsonPrimitive(it))
                }
                req.endpoint?.takeIf { it.isNotBlank() }?.let {
                    put("endpoint", kotlinx.serialization.json.JsonPrimitive(it))
                }
            }.toString()
            val raw = postJson("/api/sync-mount/push-probe", payload)
            json.decodeFromString(raw)
        }

    suspend fun pushSyncMountToPeer(req: SyncMountPushRequest): SyncMountPushResponseDto =
        withContext(Dispatchers.IO) {
            val payload = kotlinx.serialization.json.buildJsonObject {
                req.qrUri?.takeIf { it.isNotBlank() }?.let {
                    put("qr_uri", kotlinx.serialization.json.JsonPrimitive(it))
                }
                req.endpoint?.takeIf { it.isNotBlank() }?.let {
                    put("endpoint", kotlinx.serialization.json.JsonPrimitive(it))
                }
                put("pin", kotlinx.serialization.json.JsonPrimitive(req.pin))
                put("drive_ids", kotlinx.serialization.json.buildJsonArray {
                    req.driveIds.forEach { add(kotlinx.serialization.json.JsonPrimitive(it)) }
                })
                put("include_crypt", kotlinx.serialization.json.JsonPrimitive(req.includeCrypt))
            }.toString()
            val pushClient = metadataHttpClient.newBuilder()
                .readTimeout(75, java.util.concurrent.TimeUnit.SECONDS)
                .callTimeout(80, java.util.concurrent.TimeUnit.SECONDS)
                .build()
            val raw = executeJson("POST", "/api/sync-mount/push", payload, pushClient)
            json.decodeFromString(raw)
        }

    suspend fun listMediaLibrarySources(): MediaLibrarySourcesResponseDto =
        withContext(Dispatchers.IO) {
            val raw = getJson("/api/media/library/sources")
            json.decodeFromString(raw)
        }

    suspend fun addMediaLibrarySource(req: MediaLibrarySourceCreateRequest): MediaLibrarySourceDto =
        withContext(Dispatchers.IO) {
            val payload = kotlinx.serialization.json.buildJsonObject {
                put("drive_id", kotlinx.serialization.json.JsonPrimitive(req.driveId))
                put("path", kotlinx.serialization.json.JsonPrimitive(req.path))
                put("name", kotlinx.serialization.json.JsonPrimitive(req.name))
                put("kind", kotlinx.serialization.json.JsonPrimitive(req.kind))
            }.toString()
            val raw = postJson("/api/media/library/sources", payload)
            json.decodeFromString<MediaLibrarySourceAddResponseDto>(raw).source
        }

    suspend fun deleteMediaLibrarySource(id: String) {
        withContext(Dispatchers.IO) {
            deleteJson("/api/media/library/sources/${encodePathSegment(id)}")
        }
    }

    suspend fun scanMediaLibrary(sourceId: String? = null): MediaLibraryResponseDto =
        withContext(Dispatchers.IO) {
            val payload = kotlinx.serialization.json.buildJsonObject {
                sourceId?.takeIf { it.isNotBlank() }?.let {
                    put("source_id", kotlinx.serialization.json.JsonPrimitive(it))
                }
            }.toString()
            val scanClient = metadataHttpClient.newBuilder()
                .readTimeout(180, java.util.concurrent.TimeUnit.SECONDS)
                .callTimeout(185, java.util.concurrent.TimeUnit.SECONDS)
                .build()
            val raw = executeJson("POST", "/api/media/library/scan", payload, scanClient)
            json.decodeFromString(raw)
        }

    suspend fun getMediaLibrary(
        kind: String = "all",
        driveId: String? = null,
        query: String? = null
    ): MediaLibraryResponseDto =
        withContext(Dispatchers.IO) {
            val qs = buildList {
                if (kind.isNotBlank()) add("kind=${encodeQueryValue(kind)}")
                driveId?.takeIf { it.isNotBlank() }?.let { add("drive_id=${encodeQueryValue(it)}") }
                query?.takeIf { it.isNotBlank() }?.let { add("q=${encodeQueryValue(it)}") }
            }.joinToString("&")
            val path = if (qs.isNotEmpty()) "/api/media/library?$qs" else "/api/media/library"
            val raw = getJson(path)
            json.decodeFromString(raw)
        }

    suspend fun getJson(path: String): String = executeJson("GET", path, null)

    suspend fun postJson(path: String, jsonBody: String): String = executeJson("POST", path, jsonBody)

    suspend fun putJson(path: String, jsonBody: String): String = executeJson("PUT", path, jsonBody)

    suspend fun patchJson(path: String, jsonBody: String): String = executeJson("PATCH", path, jsonBody)

    suspend fun deleteJson(path: String): String = executeJson("DELETE", path, null)

    private suspend fun executeJson(
        method: String,
        path: String,
        jsonBody: String?,
        client: OkHttpClient = metadataHttpClient
    ): String =
        withContext(Dispatchers.IO) {
            val url = resolveUrl(path)
            val reqBuilder = Request.Builder().url(url)
            val body = jsonBody?.toRequestBody(JSON_MEDIA_TYPE)
                ?: if (method == "POST" || method == "PATCH" || method == "PUT") {
                    "{}".toRequestBody(JSON_MEDIA_TYPE)
                } else {
                    null
                }
            reqBuilder.method(method, body)

            client.newCall(reqBuilder.build()).execute().use { resp ->
                val raw = resp.body?.string().orEmpty()
                if (!resp.isSuccessful) {
                    throw parseApiFailure(resp.code, raw)
                }
                raw
            }
        }

    private fun parseApiFailure(statusCode: Int, rawBody: String): RockPanApiException {
        if (statusCode == RockPanApiException.HTTP_LOCKED) {
            _vaultLockedEvents.tryEmit(Unit)
        }
        val parsed = runCatching {
            json.decodeFromString<ApiErrorBody>(rawBody)
        }.getOrNull()
        val message = parsed?.error?.takeIf { it.isNotBlank() }
            ?: "本机核心请求失败 ($statusCode)"
        return RockPanApiException(
            statusCode = statusCode,
            errorCode = parsed?.code?.takeIf { it.isNotBlank() },
            message = message
        )
    }

    private fun encodePathSegment(raw: String): String =
        URLEncoder.encode(raw, "UTF-8").replace("+", "%20")

    private fun encodeQueryValue(raw: String): String =
        URLEncoder.encode(raw, "UTF-8").replace("+", "%20")

    suspend fun getLocalMountStatus(): LocalMountStatusDto =
        withContext(Dispatchers.IO) {
            val raw = getJson("/api/local-mount/status")
            json.decodeFromString(raw)
        }

    suspend fun updateLocalMountConfig(req: LocalMountConfigRequest): LocalMountStatusDto =
        withContext(Dispatchers.IO) {
            val payload = json.encodeToString(LocalMountConfigRequest.serializer(), req)
            val raw = postJson("/api/local-mount/config", payload)
            json.decodeFromString(raw)
        }

    suspend fun setLocalMountDriveMode(req: LocalMountDriveModeRequest): LocalMountStatusDto =
        withContext(Dispatchers.IO) {
            val payload = json.encodeToString(LocalMountDriveModeRequest.serializer(), req)
            val raw = postJson("/api/local-mount/drive-mode", payload)
            json.decodeFromString(raw)
        }

    suspend fun batchLocalMount(req: LocalMountBatchRequest): LocalMountBatchResponseDto =
        withContext(Dispatchers.IO) {
            val payload = json.encodeToString(LocalMountBatchRequest.serializer(), req)
            val raw = postJson("/api/local-mount/batch", payload)
            json.decodeFromString(raw)
        }

    suspend fun commitStagedUpload(req: CommitStageRequest): CommitStageResponseDto =
        withContext(Dispatchers.IO) {
            val payload = json.encodeToString(CommitStageRequest.serializer(), req)
            val raw = postJson("/api/local-mount/commit-stage", payload)
            json.decodeFromString(raw)
        }

    suspend fun getGatewayLan(): LocalLanWebDavStatusDto =
        withContext(Dispatchers.IO) {
            val raw = getJson("/api/gateway/lan")
            json.decodeFromString(raw)
        }

    suspend fun setGatewayLan(req: GatewayLanUpdateRequest): LocalLanWebDavStatusDto =
        withContext(Dispatchers.IO) {
            val payload = json.encodeToString(GatewayLanUpdateRequest.serializer(), req)
            val raw = postJson("/api/gateway/lan", payload)
            json.decodeFromString(raw)
        }

    private fun resolveUrl(path: String): String {
        val clean = if (path.startsWith("/")) path else "/$path"
        val full = normalizedBaseUrl + clean
        ensureLoopbackUrl(full)
        return full
    }

    private fun validateLoopbackBaseUrl(raw: String): String {
        val trimmed = raw.trim().trimEnd('/')
        ensureLoopbackUrl(trimmed)
        return trimmed
    }

    private fun ensureLoopbackUrl(raw: String) {
        val parsed = raw.toHttpUrlOrNull()
            ?: throw IllegalArgumentException("无效的本机核心地址: $raw")
        val host = parsed.host.lowercase()
        require(parsed.scheme == "http" || parsed.scheme == "https") {
            "仅允许本机 HTTP/HTTPS 回环协议"
        }
        require(host == "127.0.0.1" || host == "localhost") {
            "禁止向非回环主机发送原生 API 凭据: $host"
        }
    }

    companion object {
        const val HEADER_AUTH = "Authorization"
        const val HEADER_CLIENT = "X-RockPan-Client"
        const val CLIENT_HEADER_VALUE = "android-native"
        const val DEFAULT_PREVIEW_TEXT_MAX_BYTES = 2 * 1024 * 1024
        const val DEFAULT_TEMP_PREVIEW_MAX_BYTES = 64L * 1024L * 1024L
        const val MAX_MIGRATION_BUNDLE_BYTES = 32L * 1024L * 1024L
        private val JSON_MEDIA_TYPE = "application/json; charset=utf-8".toMediaType()

        val defaultJson: Json = Json {
            ignoreUnknownKeys = true
            coerceInputValues = true
            isLenient = true
        }
    }
}
