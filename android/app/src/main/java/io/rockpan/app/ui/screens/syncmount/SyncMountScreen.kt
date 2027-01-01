package io.rockpan.app.ui.screens.syncmount

import android.Manifest
import android.content.Intent
import android.content.pm.PackageManager
import android.graphics.Bitmap
import android.graphics.BitmapFactory
import android.net.Uri
import android.provider.DocumentsContract
import android.provider.Settings
import android.util.Base64
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.aspectRatio
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.outlined.ArrowBack
import androidx.compose.material.icons.outlined.CheckCircle
import androidx.compose.material.icons.outlined.ChevronLeft
import androidx.compose.material.icons.outlined.ChevronRight
import androidx.compose.material.icons.outlined.ContentCopy
import androidx.compose.material.icons.outlined.ContentPaste
import androidx.compose.material.icons.outlined.ErrorOutline
import androidx.compose.material.icons.outlined.Pause
import androidx.compose.material.icons.outlined.PhotoLibrary
import androidx.compose.material.icons.outlined.PlayArrow
import androidx.compose.material.icons.outlined.QrCodeScanner
import androidx.compose.material.icons.outlined.Refresh
import androidx.compose.material.icons.outlined.Shield
import androidx.compose.material.icons.outlined.Tv
import androidx.compose.material3.Button
import androidx.compose.material3.Card
import androidx.compose.material3.CardDefaults
import androidx.compose.material3.Checkbox
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.FilterChip
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Surface
import androidx.compose.material3.Switch
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableLongStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.platform.LocalClipboardManager
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.AnnotatedString
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.core.content.ContextCompat
import io.rockpan.app.data.api.RockPanApiClient
import io.rockpan.app.data.api.RockPanApiException
import io.rockpan.app.data.api.discoverPrivateLanIpv4s
import io.rockpan.app.data.api.isPrivateLanEndpointFormat
import io.rockpan.app.data.model.DriveEntityDto
import io.rockpan.app.data.model.SyncMountApplyRequest
import io.rockpan.app.data.model.SyncMountApplyResponseDto
import io.rockpan.app.data.model.SyncMountCreateSessionRequest
import io.rockpan.app.data.model.SyncMountExtrasAvailabilityDto
import io.rockpan.app.data.model.SyncMountExtrasSelection
import io.rockpan.app.data.model.SyncMountPreviewRequest
import io.rockpan.app.data.model.SyncMountPreviewResponseDto
import io.rockpan.app.data.model.SyncMountPushProbeRequest
import io.rockpan.app.data.model.SyncMountPushProbeResponseDto
import io.rockpan.app.data.model.SyncMountPushRequest
import io.rockpan.app.data.model.SyncMountPushResponseDto
import io.rockpan.app.data.model.SyncMountSessionCreateDto
import io.rockpan.app.data.model.SyncMountSessionSnapshotDto
import kotlinx.coroutines.NonCancellable
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext

private enum class SyncMountHubTab {
    SCAN_OR_PUSH,
    SHARE_LOCAL
}

private enum class SyncMountStep {
    SCAN,
    PIN,
    PREVIEW,
    RESULT,
    TV_PUSH,
    TV_PUSH_RESULT
}

@Composable
fun SyncMountScreen(
    apiClient: RockPanApiClient,
    initialUri: String? = null,
    onConsumeInitialUri: () -> Unit = {},
    onBack: () -> Unit,
    onVaultLocked: () -> Unit,
    onDrivesSynced: () -> Unit,
    onFeedback: (String) -> Unit,
    showBackButton: Boolean = true,
    modifier: Modifier = Modifier
) {
    val context = LocalContext.current
    val clipboard = LocalClipboardManager.current
    val scope = rememberCoroutineScope()

    var activeTab by remember { mutableStateOf(SyncMountHubTab.SCAN_OR_PUSH) }

    // ---- Tab 1: 扫码同步 / 推 TV ----
    val fountainCollector = remember { SyncMountFountainCollector() }
    val chunkCollector = remember { SyncMountChunkCollector() }
    var chunkCollected by remember { mutableIntStateOf(0) }
    var chunkTotal by remember { mutableIntStateOf(0) }
    var fountainReceivedFrames by remember { mutableIntStateOf(0) }
    var hapticPulseKey by remember { mutableIntStateOf(0) }

    var hasCameraPerm by remember {
        mutableStateOf(
            ContextCompat.checkSelfPermission(context, Manifest.permission.CAMERA) ==
                PackageManager.PERMISSION_GRANTED
        )
    }
    var step by remember { mutableStateOf(SyncMountStep.SCAN) }
    var busy by remember { mutableStateOf(false) }
    var errorMessage by remember { mutableStateOf<String?>(null) }
    var lastErrorCode by remember { mutableStateOf<String?>(null) }
    var scanPauseState by remember { mutableStateOf(SyncMountScanPauseState.NONE) }
    var lastAttemptedQrText by remember { mutableStateOf<String?>(null) }
    var lastAttemptedFrames by remember { mutableStateOf<List<String>?>(null) }

    var pendingUri by remember { mutableStateOf<String?>(null) }
    var pendingFrames by remember { mutableStateOf<List<String>?>(null) }
    var pasteInput by remember { mutableStateOf("") }
    var pinInput by remember { mutableStateOf("") }

    var previewData by remember { mutableStateOf<SyncMountPreviewResponseDto?>(null) }
    var selectedIds by remember { mutableStateOf<Set<String>>(emptySet()) }
    var selectedExtras by remember { mutableStateOf(SyncMountExtrasSelection()) }
    var conflictPolicy by remember { mutableStateOf("skip") }
    var autoMount by remember { mutableStateOf(true) }
    var applyResult by remember { mutableStateOf<SyncMountApplyResponseDto?>(null) }
    var retryingAccountIds by remember { mutableStateOf<Set<String>>(emptySet()) }
    var batchRetrying by remember { mutableStateOf(false) }

    // TV 推送状态
    var tvProbe by remember { mutableStateOf<SyncMountPushProbeResponseDto?>(null) }
    var tvTargetUri by remember { mutableStateOf<String?>(null) }
    var tvTargetEndpoint by remember { mutableStateOf<String?>(null) }
    var tvPinInput by remember { mutableStateOf("") }
    var tvPushDrives by remember { mutableStateOf<List<DriveEntityDto>>(emptyList()) }
    var tvSelectedIds by remember { mutableStateOf<Set<String>>(emptySet()) }
    var tvPushResult by remember { mutableStateOf<SyncMountPushResponseDto?>(null) }

    // ---- Tab 2: 分享本机网盘（手机 -> 手机/桌面，默认 LAN 优先，无私网自动回退离线） ----
    var shareDrives by remember { mutableStateOf<List<DriveEntityDto>>(emptyList()) }
    var shareDrivesLoaded by remember { mutableStateOf(false) }
    var shareSelectedIds by remember { mutableStateOf<Set<String>>(emptySet()) }
    var shareMode by remember {
        mutableStateOf(if (discoverPrivateLanIpv4s().isNotEmpty()) "lan" else "offline")
    }
    var shareExtrasSummary by remember { mutableStateOf(SyncMountExtrasAvailabilityDto()) }
    var shareExtrasSelection by remember { mutableStateOf(SyncMountExtrasSelection()) }
    var shareTtlSec by remember { mutableIntStateOf(180) }
    var shareBusy by remember { mutableStateOf(false) }
    var shareSession by remember { mutableStateOf<SyncMountSessionCreateDto?>(null) }
    var shareLanSnapshot by remember { mutableStateOf<SyncMountSessionSnapshotDto?>(null) }
    var shareNowUnix by remember { mutableLongStateOf(System.currentTimeMillis() / 1000L) }
    var shareFrameIdx by remember { mutableIntStateOf(0) }
    var shareAutoCycle by remember { mutableStateOf(true) }
    var shareCycleSpeed by remember { mutableStateOf(SyncMountCycleSpeed.MEDIUM) }

    fun handleApiFailure(
        err: Throwable,
        failedRawQr: String? = null,
        failedFrames: List<String>? = null
    ) {
        if (!failedRawQr.isNullOrBlank() || !failedFrames.isNullOrEmpty()) {
            scanPauseState = SyncMountScanPauseState.forFailure(
                rawText = failedRawQr,
                frames = failedFrames
            )
            if (!failedFrames.isNullOrEmpty()) {
                val firstFrame = failedFrames.firstOrNull().orEmpty()
                when (val parsedFirst = parseSyncMountFrame(firstFrame)) {
                    is ParsedSyncFrame.Fountain -> fountainCollector.blockSession(parsedFirst.sid8)
                    is ParsedSyncFrame.Chunk -> chunkCollector.blockSession(parsedFirst.jtiShort)
                    else -> {
                        fountainCollector.blockCurrentSession()
                        chunkCollector.blockCurrentSession()
                    }
                }
                chunkCollected = 0
                chunkTotal = 0
                fountainReceivedFrames = 0
            }
        }
        if (err is RockPanApiException) {
            lastErrorCode = err.errorCode
            if (err.statusCode == 423 || err.errorCode == "vault_locked") {
                errorMessage = formatSyncMountErrorMessage("vault_locked", err.message)
                onVaultLocked()
                return
            }
            errorMessage = formatSyncMountErrorMessage(err.errorCode, err.message)
        } else {
            lastErrorCode = null
            errorMessage = err.message ?: "操作失败，请重试"
        }
    }

    fun revokeShareSessionAsync(sid: String?) {
        if (sid.isNullOrBlank()) return
        scope.launch {
            withContext(NonCancellable) {
                runCatching { apiClient.revokeSyncMountSession(sid) }
            }
        }
    }

    fun clearShareSession() {
        val sid = shareSession?.sessionId
        shareSession = null
        shareLanSnapshot = null
        shareFrameIdx = 0
        revokeShareSessionAsync(sid)
    }

    fun loadLocalDrivesForShare() {
        scope.launch {
            runCatching {
                val drives = apiClient.listDrives().drives
                val lanInfo = runCatching { apiClient.getSyncMountLanIps() }.getOrNull()
                drives to lanInfo
            }.onSuccess { (list, lanInfo) ->
                val filtered = list.filter { !it.isTempShare && !it.isUnionPool }
                shareDrives = filtered
                if (lanInfo != null) {
                    shareExtrasSummary = lanInfo.extrasSummary
                }
                if (!shareDrivesLoaded) {
                    // Crypt 网盘默认不勾选，允许用户手动勾选。
                    val nonCryptIds = filtered.filter { !it.crypt.enabled }.map { it.id }.toSet()
                    shareSelectedIds = nonCryptIds
                    val summary = lanInfo?.extrasSummary ?: SyncMountExtrasAvailabilityDto()
                    val selectedDriverSet = filtered.filter { it.id in nonCryptIds }.map { it.driver.lowercase() }.toSet()
                    val autoOAuth = summary.oauthAppDrivers.any { it.lowercase() in selectedDriverSet }
                    shareExtrasSelection = SyncMountExtrasSelection(
                        globalProxy = summary.globalProxyActive,
                        oauthApps = autoOAuth,
                        unionPools = false,
                        favorites = false,
                        mediaPrefs = false
                    )
                    shareDrivesLoaded = true
                }
            }.onFailure { handleApiFailure(it) }
        }
    }

    fun startTvPushProbe(qrUri: String?, endpoint: String?) {
        if (busy) return
        busy = true
        errorMessage = null
        lastErrorCode = null
        val rawAttempt = qrUri ?: endpoint
        lastAttemptedQrText = rawAttempt
        lastAttemptedFrames = null
        scope.launch {
            runCatching {
                val probe = apiClient.probeSyncMountPushTarget(
                    SyncMountPushProbeRequest(qrUri = qrUri, endpoint = endpoint)
                )
                val drives = apiClient.listDrives().drives.filter { !it.isTempShare && !it.isUnionPool }
                probe to drives
            }.onSuccess { (probe, drives) ->
                scanPauseState = SyncMountScanPauseState.NONE
                tvProbe = probe
                tvTargetUri = qrUri
                tvTargetEndpoint = endpoint ?: probe.endpoint
                tvPinInput = ""
                tvPushDrives = drives
                tvSelectedIds = drives.filter { !it.crypt.enabled }.map { it.id }.toSet()
                tvPushResult = null
                step = SyncMountStep.TV_PUSH
            }.onFailure { err ->
                handleApiFailure(err, failedRawQr = rawAttempt)
            }
            busy = false
        }
    }

    fun submitPreview(uri: String? = pendingUri, frames: List<String>? = pendingFrames, pin: String? = null) {
        if (busy) return
        busy = true
        errorMessage = null
        lastErrorCode = null
        val rawAttempt = uri ?: frames?.firstOrNull()
        lastAttemptedQrText = uri
        lastAttemptedFrames = frames
        scope.launch {
            runCatching {
                apiClient.previewSyncMount(
                    SyncMountPreviewRequest(
                        qrUri = uri,
                        frames = frames,
                        pin = pin?.trim()?.takeIf { it.isNotEmpty() }
                    )
                )
            }.onSuccess { res ->
                scanPauseState = SyncMountScanPauseState.NONE
                pendingUri = uri
                pendingFrames = frames
                previewData = res
                if (res.needsPin) {
                    step = SyncMountStep.PIN
                } else {
                    selectedIds = res.drives.map { it.accountId }.toSet()
                    val ex = res.extras
                    selectedExtras = SyncMountExtrasSelection(
                        globalProxy = ex?.hasGlobalProxy == true,
                        oauthApps = !ex?.oauthAppDrivers.isNullOrEmpty(),
                        unionPools = (ex?.unionPoolCount ?: 0) > 0,
                        favorites = (ex?.favoriteCount ?: 0) > 0,
                        mediaPrefs = ex?.hasMediaPrefs == true
                    )
                    step = SyncMountStep.PREVIEW
                }
            }.onFailure { err ->
                handleApiFailure(err, failedRawQr = rawAttempt, failedFrames = frames)
            }
            busy = false
        }
    }

    fun handleScannedText(raw: String) {
        val lineTrimmed = raw.trim('\r', '\n')
        val trimmed = lineTrimmed.trim()
        if (trimmed.isEmpty() || busy || step != SyncMountStep.SCAN) return
        // 按会话 ID（SID/JTI）与精确单码双重拦截，防止失败会话其余分片重复触发请求死循环。
        if (scanPauseState.shouldBlock(lineTrimmed)) return
        // 检测到不同会话 ID 或不同单码的新二维码时自动解除前一次失败锁定。
        if (scanPauseState.isActive) {
            scanPauseState = SyncMountScanPauseState.NONE
            fountainCollector.clearBlockedSession()
            chunkCollector.clearBlockedSession()
            errorMessage = null
            lastErrorCode = null
        }
        if (isPrivateLanEndpointFormat(trimmed)) {
            startTvPushProbe(qrUri = null, endpoint = trimmed)
            return
        }
        when (val parsed = parseSyncMountFrame(lineTrimmed)) {
            is ParsedSyncFrame.PushTarget -> {
                fountainCollector.reset()
                chunkCollector.reset()
                chunkCollected = 0
                chunkTotal = 0
                fountainReceivedFrames = 0
                startTvPushProbe(qrUri = parsed.uri, endpoint = null)
            }
            is ParsedSyncFrame.SingleUri -> {
                fountainCollector.reset()
                chunkCollector.reset()
                chunkCollected = 0
                chunkTotal = 0
                fountainReceivedFrames = 0
                submitPreview(uri = parsed.uri, frames = null, pin = null)
            }
            is ParsedSyncFrame.Fountain -> {
                chunkCollector.reset()
                val outcome = fountainCollector.addFrame(parsed)
                chunkCollected = outcome.solvedBlocks
                chunkTotal = outcome.totalBlocks
                fountainReceivedFrames = outcome.receivedFrames
                if (!outcome.errorMessage.isNullOrBlank()) {
                    errorMessage = outcome.errorMessage
                    lastErrorCode = "invalid_qr_format"
                    if (outcome.limitExceeded) {
                        fountainCollector.blockCurrentSession()
                        scanPauseState = SyncMountScanPauseState.forFailure(rawText = lineTrimmed)
                        chunkCollected = 0
                        chunkTotal = 0
                        fountainReceivedFrames = 0
                    }
                    return
                }
                if (outcome.acceptedNewFrame) {
                    hapticPulseKey += 1
                }
                if (outcome.completedFrames != null) {
                    submitPreview(uri = null, frames = outcome.completedFrames, pin = null)
                }
            }
            is ParsedSyncFrame.Chunk -> {
                fountainCollector.reset()
                fountainReceivedFrames = 0
                val (isNew, complete) = chunkCollector.addChunkWithStatus(parsed)
                chunkCollected = chunkCollector.collectedCount
                chunkTotal = chunkCollector.expectedTotal
                if (isNew) {
                    hapticPulseKey += 1
                }
                if (complete != null) {
                    submitPreview(uri = null, frames = complete, pin = null)
                }
            }
            ParsedSyncFrame.Unrecognized -> {
                scanPauseState = SyncMountScanPauseState.forFailure(rawText = lineTrimmed)
                lastAttemptedQrText = lineTrimmed
                lastAttemptedFrames = null
                lastErrorCode = "invalid_qr_format"
                errorMessage = formatSyncMountErrorMessage("invalid_qr_format", null)
            }
        }
    }

    fun resetToScan(preservePauseState: Boolean = false) {
        fountainCollector.reset()
        chunkCollector.reset()
        chunkCollected = 0
        chunkTotal = 0
        fountainReceivedFrames = 0
        if (!preservePauseState) {
            scanPauseState = SyncMountScanPauseState.NONE
        }
        lastAttemptedQrText = null
        lastAttemptedFrames = null
        lastErrorCode = null
        pendingUri = null
        pendingFrames = null
        pinInput = ""
        previewData = null
        selectedExtras = SyncMountExtrasSelection()
        applyResult = null
        tvProbe = null
        tvTargetUri = null
        tvTargetEndpoint = null
        tvPinInput = ""
        tvPushResult = null
        errorMessage = null
        step = SyncMountStep.SCAN
    }

    fun retrySingleMount(accountId: String) {
        val cur = applyResult ?: return
        if (accountId in retryingAccountIds) return
        retryingAccountIds = retryingAccountIds + accountId
        scope.launch {
            runCatching {
                apiClient.toggleDriveMount(accountId, enable = true)
            }.onSuccess {
                applyResult = applyRetryMountOutcome(applyResult ?: cur, accountId, success = true)
                runCatching {
                    context.contentResolver.notifyChange(
                        DocumentsContract.buildRootsUri("io.rockpan.documents"),
                        null
                    )
                }
                onDrivesSynced()
                onFeedback("重试挂载成功")
            }.onFailure { err ->
                val msg = err.message ?: "挂载重试失败"
                applyResult = applyRetryMountOutcome(applyResult ?: cur, accountId, success = false, errMsg = msg)
                onFeedback(msg)
            }
            retryingAccountIds = retryingAccountIds - accountId
        }
    }

    fun retryAllPendingMounts() {
        val cur = applyResult ?: return
        val pendingIds = cur.results.filter { it.status == "synced_pending" }.map { it.accountId }
        if (pendingIds.isEmpty() || batchRetrying) return
        batchRetrying = true
        scope.launch {
            var okCount = 0
            for (id in pendingIds) {
                retryingAccountIds = retryingAccountIds + id
                val res = runCatching { apiClient.toggleDriveMount(id, enable = true) }
                if (res.isSuccess) {
                    okCount += 1
                    applyResult = applyRetryMountOutcome(applyResult ?: cur, id, success = true)
                } else {
                    applyResult = applyRetryMountOutcome(
                        applyResult ?: cur,
                        id,
                        success = false,
                        errMsg = res.exceptionOrNull()?.message
                    )
                }
                retryingAccountIds = retryingAccountIds - id
            }
            if (okCount > 0) {
                runCatching {
                    context.contentResolver.notifyChange(
                        DocumentsContract.buildRootsUri("io.rockpan.documents"),
                        null
                    )
                }
                onDrivesSynced()
            }
            onFeedback("批量重试完成：成功 $okCount / ${pendingIds.size}")
            batchRetrying = false
        }
    }

    val permLauncher = rememberLauncherForActivityResult(
        ActivityResultContracts.RequestPermission()
    ) { granted ->
        hasCameraPerm = granted
        if (!granted) {
            errorMessage = "未授予相机权限，可使用下方「从相册识码」或「粘贴链接 / 电视地址」"
        }
    }

    val pickImageLauncher = rememberLauncherForActivityResult(
        ActivityResultContracts.GetContent()
    ) { imgUri: Uri? ->
        if (imgUri == null) return@rememberLauncherForActivityResult
        busy = true
        errorMessage = null
        scope.launch {
            runCatching {
                val bytes = context.contentResolver.openInputStream(imgUri)?.use { it.readBytes() }
                    ?: error("无法读取所选图片")
                apiClient.decodeSyncMountQrImage(bytes, "sync_qr.png")
            }.onSuccess { decoded ->
                busy = false
                handleScannedText(decoded.rawText)
            }.onFailure { err ->
                busy = false
                handleApiFailure(err)
            }
        }
    }

    LaunchedEffect(initialUri) {
        val u = initialUri?.takeIf { it.isNotBlank() } ?: return@LaunchedEffect
        onConsumeInitialUri()
        activeTab = SyncMountHubTab.SCAN_OR_PUSH
        handleScannedText(u)
    }

    LaunchedEffect(Unit) {
        if (!hasCameraPerm && initialUri.isNullOrBlank()) {
            permLauncher.launch(Manifest.permission.CAMERA)
        }
    }

    LaunchedEffect(activeTab) {
        errorMessage = null
        if (activeTab == SyncMountHubTab.SHARE_LOCAL && !shareDrivesLoaded) {
            loadLocalDrivesForShare()
        }
    }

    // 分享会话倒计时、动态码轮播与局域网状态轮询
    val activeShareSession = shareSession
    LaunchedEffect(activeShareSession?.sessionId) {
        if (activeShareSession == null) return@LaunchedEffect
        while (shareSession?.sessionId == activeShareSession.sessionId) {
            shareNowUnix = System.currentTimeMillis() / 1000L
            if (shareNowUnix >= activeShareSession.expiresAt) break
            delay(1_000L)
        }
    }

    LaunchedEffect(activeShareSession?.sessionId, shareAutoCycle, shareCycleSpeed) {
        if (activeShareSession == null || activeShareSession.frameCount <= 1 || !shareAutoCycle) return@LaunchedEffect
        while (shareSession?.sessionId == activeShareSession.sessionId && shareAutoCycle) {
            delay(shareCycleSpeed.intervalMs)
            shareFrameIdx = (shareFrameIdx + 1) % activeShareSession.frames.size
        }
    }

    LaunchedEffect(activeShareSession?.sessionId, activeShareSession?.mode) {
        if (activeShareSession == null || activeShareSession.mode != "lan") return@LaunchedEffect
        while (shareSession?.sessionId == activeShareSession.sessionId) {
            delay(1_500L)
            val snap = runCatching { apiClient.getSyncMountSession(activeShareSession.sessionId) }.getOrNull() ?: break
            shareLanSnapshot = snap
            if (snap.status == "consumed" || snap.status == "expired" || snap.status == "revoked") {
                if (snap.status == "consumed") {
                    onFeedback("对方设备已成功同步 ${snap.syncedCount} 个网盘，票据已自动销毁")
                }
                break
            }
        }
    }

    DisposableEffect(Unit) {
        onDispose {
            revokeShareSessionAsync(shareSession?.sessionId)
        }
    }

    LazyColumn(
        modifier = modifier.fillMaxSize(),
        contentPadding = PaddingValues(16.dp),
        verticalArrangement = Arrangement.spacedBy(12.dp)
    ) {
        item {
            Row(
                modifier = Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.SpaceBetween
            ) {
                Row(verticalAlignment = Alignment.CenterVertically) {
                    if (showBackButton) {
                        IconButton(onClick = {
                            clearShareSession()
                            onBack()
                        }) {
                            Icon(Icons.AutoMirrored.Outlined.ArrowBack, contentDescription = "返回")
                        }
                    }
                    Text("多端同步网盘", style = MaterialTheme.typography.titleLarge)
                }
                if (activeTab == SyncMountHubTab.SCAN_OR_PUSH && step != SyncMountStep.SCAN) {
                    IconButton(onClick = { resetToScan() }) {
                        Icon(Icons.Outlined.Refresh, contentDescription = "重新扫码")
                    }
                }
            }
        }

        item {
            Row(
                modifier = Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.spacedBy(8.dp)
            ) {
                FilterChip(
                    selected = activeTab == SyncMountHubTab.SCAN_OR_PUSH,
                    onClick = {
                        if (activeTab != SyncMountHubTab.SCAN_OR_PUSH) {
                            clearShareSession()
                            activeTab = SyncMountHubTab.SCAN_OR_PUSH
                        }
                    },
                    label = { Text("扫码同步 / 推 TV") },
                    modifier = Modifier.weight(1f)
                )
                FilterChip(
                    selected = activeTab == SyncMountHubTab.SHARE_LOCAL,
                    onClick = {
                        activeTab = SyncMountHubTab.SHARE_LOCAL
                    },
                    label = { Text("分享本机网盘") },
                    modifier = Modifier.weight(1f)
                )
            }
        }

        if (!errorMessage.isNullOrBlank()) {
            item {
                Surface(
                    shape = RoundedCornerShape(12.dp),
                    color = MaterialTheme.colorScheme.errorContainer,
                    modifier = Modifier.fillMaxWidth()
                ) {
                    Column(
                        modifier = Modifier.padding(12.dp),
                        verticalArrangement = Arrangement.spacedBy(8.dp)
                    ) {
                        Row(
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(8.dp)
                        ) {
                            Icon(Icons.Outlined.ErrorOutline, contentDescription = null, tint = MaterialTheme.colorScheme.onErrorContainer)
                            Text(
                                text = errorMessage.orEmpty(),
                                style = MaterialTheme.typography.bodySmall,
                                color = MaterialTheme.colorScheme.onErrorContainer
                            )
                        }
                        if (step == SyncMountStep.SCAN && activeTab == SyncMountHubTab.SCAN_OR_PUSH) {
                            Row(
                                horizontalArrangement = Arrangement.spacedBy(8.dp),
                                verticalAlignment = Alignment.CenterVertically
                            ) {
                                if (!lastAttemptedQrText.isNullOrBlank() || !lastAttemptedFrames.isNullOrEmpty()) {
                                    OutlinedButton(
                                        onClick = {
                                            val retryUri = lastAttemptedQrText
                                            val retryFrames = lastAttemptedFrames
                                            scanPauseState = SyncMountScanPauseState.NONE
                                            fountainCollector.clearBlockedSession()
                                            chunkCollector.clearBlockedSession()
                                            errorMessage = null
                                            lastErrorCode = null
                                            if (!retryFrames.isNullOrEmpty()) {
                                                submitPreview(uri = null, frames = retryFrames, pin = null)
                                            } else if (!retryUri.isNullOrBlank()) {
                                                handleScannedText(retryUri)
                                            }
                                        },
                                        enabled = !busy
                                    ) {
                                        Text("重试")
                                    }
                                }
                                if (chunkTotal > 0 || scanPauseState.isActive) {
                                    OutlinedButton(
                                        onClick = { resetToScan() },
                                        enabled = !busy
                                    ) {
                                        Text("重新扫码")
                                    }
                                }
                                if (lastErrorCode == "lan_unreachable") {
                                    Button(
                                        onClick = {
                                            resetToScan(preservePauseState = true)
                                            onFeedback("请在电脑端点击「切换离线二维码」，然后直接对准新二维码扫描")
                                        },
                                        enabled = !busy
                                    ) {
                                        Text("切回离线码扫码")
                                    }
                                }
                            }
                        }
                    }
                }
            }
        }

        if (activeTab == SyncMountHubTab.SCAN_OR_PUSH) {
            when (step) {
                SyncMountStep.SCAN -> {
                    item {
                        Card(
                            shape = RoundedCornerShape(16.dp),
                            colors = CardDefaults.cardColors(containerColor = MaterialTheme.colorScheme.surfaceContainerLow),
                            modifier = Modifier.fillMaxWidth()
                        ) {
                            if (hasCameraPerm) {
                                val progressTxt = when {
                                    chunkTotal > 1 && fountainReceivedFrames > 0 ->
                                        "喷泉码已解出 $chunkCollected / $chunkTotal 块（已捕获 $fountainReceivedFrames 帧）"
                                    chunkTotal > 1 ->
                                        "已收集 $chunkCollected / $chunkTotal 片，请保持对准屏幕"
                                    else -> null
                                }
                                QrCameraScannerView(
                                    chunkProgressText = progressTxt,
                                    solvedBlocks = chunkCollected,
                                    totalBlocks = chunkTotal,
                                    scanPauseState = scanPauseState,
                                    hapticPulseKey = hapticPulseKey,
                                    onQrDetected = { handleScannedText(it) },
                                    modifier = Modifier
                                        .fillMaxWidth()
                                        .aspectRatio(1f)
                                        .clip(RoundedCornerShape(16.dp))
                                )
                            } else {
                                Column(
                                    modifier = Modifier
                                        .fillMaxWidth()
                                        .padding(24.dp),
                                    horizontalAlignment = Alignment.CenterHorizontally,
                                    verticalArrangement = Arrangement.spacedBy(10.dp)
                                ) {
                                    Icon(Icons.Outlined.QrCodeScanner, contentDescription = null, modifier = Modifier.size(44.dp))
                                    Text("需要相机权限以扫描桌面、手机或电视二维码", style = MaterialTheme.typography.titleSmall)
                                    Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                                        Button(onClick = { permLauncher.launch(Manifest.permission.CAMERA) }) {
                                            Text("授予相机权限")
                                        }
                                        OutlinedButton(onClick = {
                                            runCatching {
                                                context.startActivity(
                                                    Intent(
                                                        Settings.ACTION_APPLICATION_DETAILS_SETTINGS,
                                                        Uri.fromParts("package", context.packageName, null)
                                                    )
                                                )
                                            }
                                        }) {
                                            Text("去设置")
                                        }
                                    }
                                }
                            }
                        }
                    }

                    item {
                        Row(
                            modifier = Modifier.fillMaxWidth(),
                            horizontalArrangement = Arrangement.spacedBy(8.dp)
                        ) {
                            OutlinedButton(
                                onClick = { pickImageLauncher.launch("image/*") },
                                enabled = !busy,
                                modifier = Modifier.weight(1f)
                            ) {
                                Icon(Icons.Outlined.PhotoLibrary, contentDescription = null, modifier = Modifier.size(18.dp))
                                Spacer(Modifier.width(6.dp))
                                Text("从相册识码")
                            }
                            OutlinedButton(
                                onClick = {
                                    val pasted = clipboard.getText()?.text?.trim().orEmpty()
                                    if (pasted.isNotEmpty()) {
                                        pasteInput = pasted
                                        handleScannedText(pasted)
                                    } else {
                                        onFeedback("剪贴板为空")
                                    }
                                },
                                enabled = !busy,
                                modifier = Modifier.weight(1f)
                            ) {
                                Icon(Icons.Outlined.ContentPaste, contentDescription = null, modifier = Modifier.size(18.dp))
                                Spacer(Modifier.width(6.dp))
                                Text("粘贴链接")
                            }
                        }
                    }

                    item {
                        OutlinedTextField(
                            value = pasteInput,
                            onValueChange = { pasteInput = it },
                            label = { Text("或输入同步链接 / 电视局域网 IP:端口") },
                            singleLine = true,
                            modifier = Modifier.fillMaxWidth()
                        )
                        Spacer(Modifier.height(8.dp))
                        Button(
                            onClick = { handleScannedText(pasteInput) },
                            enabled = !busy && pasteInput.isNotBlank(),
                            modifier = Modifier.fillMaxWidth()
                        ) {
                            if (busy) {
                                CircularProgressIndicator(modifier = Modifier.size(18.dp), strokeWidth = 2.dp)
                                Spacer(Modifier.width(8.dp))
                            }
                            Text("解析 / 连接目标设备")
                        }
                    }
                }

                SyncMountStep.PIN -> {
                    item {
                        Card(shape = RoundedCornerShape(16.dp), modifier = Modifier.fillMaxWidth()) {
                            Column(
                                modifier = Modifier.padding(16.dp),
                                verticalArrangement = Arrangement.spacedBy(12.dp)
                            ) {
                                Text("请输入 6 位同步口令", style = MaterialTheme.typography.titleMedium)
                                Text(
                                    text = "已识别到 ${previewData?.driveCount ?: 0} 个网盘的离线加密包。请查看对方屏幕二维码下方独立显示的 6 位临时数字。",
                                    style = MaterialTheme.typography.bodySmall,
                                    color = MaterialTheme.colorScheme.onSurfaceVariant
                                )
                                OutlinedTextField(
                                    value = pinInput,
                                    onValueChange = { raw -> pinInput = raw.filter { it.isDigit() }.take(6) },
                                    label = { Text("6 位数字 PIN") },
                                    singleLine = true,
                                    keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Number),
                                    modifier = Modifier.fillMaxWidth()
                                )
                                Button(
                                    onClick = { submitPreview(pin = pinInput) },
                                    enabled = !busy && pinInput.length == 6,
                                    modifier = Modifier.fillMaxWidth()
                                ) {
                                    if (busy) {
                                        CircularProgressIndicator(modifier = Modifier.size(18.dp), strokeWidth = 2.dp)
                                        Spacer(Modifier.width(8.dp))
                                    }
                                    Text("验证并预览网盘")
                                }
                                TextButton(onClick = { resetToScan() }, modifier = Modifier.align(Alignment.End)) {
                                    Text("重新扫码")
                                }
                            }
                        }
                    }
                }

                SyncMountStep.PREVIEW -> {
                    val p = previewData
                    item {
                        Surface(
                            shape = RoundedCornerShape(12.dp),
                            color = MaterialTheme.colorScheme.secondaryContainer,
                            modifier = Modifier.fillMaxWidth()
                        ) {
                            Text(
                                text = "来源：${p?.sourceDevice?.ifBlank { "发送端 RockPan" } ?: "发送端"} · 方式：${if (p?.mode == "lan") "局域网加密拉取" else "离线二维码直传"}（仅展示脱敏信息）",
                                style = MaterialTheme.typography.bodySmall,
                                color = MaterialTheme.colorScheme.onSecondaryContainer,
                                modifier = Modifier.padding(12.dp)
                            )
                        }
                    }

                    items(p?.drives.orEmpty(), key = { it.accountId }) { d ->
                        val checked = d.accountId in selectedIds
                        Card(shape = RoundedCornerShape(12.dp), modifier = Modifier.fillMaxWidth()) {
                            Row(
                                modifier = Modifier
                                    .fillMaxWidth()
                                    .padding(horizontal = 12.dp, vertical = 10.dp),
                                verticalAlignment = Alignment.CenterVertically
                            ) {
                                Checkbox(
                                    checked = checked,
                                    onCheckedChange = { on ->
                                        selectedIds = if (on) selectedIds + d.accountId else selectedIds - d.accountId
                                    }
                                )
                                Column(modifier = Modifier.weight(1f)) {
                                    Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                                        Text(d.label, style = MaterialTheme.typography.titleSmall, maxLines = 1, overflow = TextOverflow.Ellipsis)
                                        if (d.hasCrypt) {
                                            Icon(Icons.Outlined.Shield, contentDescription = "透明加密盘", modifier = Modifier.size(14.dp), tint = MaterialTheme.colorScheme.tertiary)
                                        }
                                    }
                                    Text(
                                        text = "${d.driver} · 挂载路径 ${d.vfsPath}${if (d.readOnly) " · 只读" else ""}",
                                        style = MaterialTheme.typography.bodySmall,
                                        color = MaterialTheme.colorScheme.onSurfaceVariant
                                    )
                                    if (d.conflict != "none") {
                                        Text(
                                            text = if (d.conflict == "account_exists") "本机已存在相同账号（${d.existingLabel}）" else "本机挂载路径冲突（${d.existingLabel}）",
                                            style = MaterialTheme.typography.labelSmall,
                                            color = MaterialTheme.colorScheme.error
                                        )
                                    }
                                }
                            }
                        }
                    }

                    val previewExtras = p?.extras
                    if (previewExtras != null && previewExtras.hasAny()) {
                        item {
                            Card(shape = RoundedCornerShape(12.dp), modifier = Modifier.fillMaxWidth()) {
                                Column(
                                    modifier = Modifier.padding(horizontal = 12.dp, vertical = 10.dp),
                                    verticalArrangement = Arrangement.spacedBy(4.dp)
                                ) {
                                    Text("同时同步的附加配置（可按需勾选）", style = MaterialTheme.typography.labelLarge)
                                    if (previewExtras.hasGlobalProxy) {
                                        Row(verticalAlignment = Alignment.CenterVertically) {
                                            Checkbox(
                                                checked = selectedExtras.globalProxy,
                                                onCheckedChange = { selectedExtras = selectedExtras.copy(globalProxy = it) }
                                            )
                                            Column(modifier = Modifier.weight(1f)) {
                                                Text("全局代理配置", style = MaterialTheme.typography.bodyMedium)
                                                Text(
                                                    text = previewExtras.globalProxyLabel.ifBlank { "代理路由与认证配置（自动入 Vault）" },
                                                    style = MaterialTheme.typography.bodySmall,
                                                    color = MaterialTheme.colorScheme.onSurfaceVariant
                                                )
                                            }
                                        }
                                    }
                                    if (previewExtras.oauthAppDrivers.isNotEmpty()) {
                                        Row(verticalAlignment = Alignment.CenterVertically) {
                                            Checkbox(
                                                checked = selectedExtras.oauthApps,
                                                onCheckedChange = { selectedExtras = selectedExtras.copy(oauthApps = it) }
                                            )
                                            Column(modifier = Modifier.weight(1f)) {
                                                Text("自建 OAuth 开放平台凭据", style = MaterialTheme.typography.bodyMedium)
                                                Text(
                                                    text = previewExtras.oauthAppDrivers.joinToString("、"),
                                                    style = MaterialTheme.typography.bodySmall,
                                                    color = MaterialTheme.colorScheme.onSurfaceVariant
                                                )
                                            }
                                        }
                                    }
                                    if (previewExtras.unionPoolCount > 0) {
                                        Row(verticalAlignment = Alignment.CenterVertically) {
                                            Checkbox(
                                                checked = selectedExtras.unionPools,
                                                onCheckedChange = { selectedExtras = selectedExtras.copy(unionPools = it) }
                                            )
                                            Text(
                                                text = "多盘合并池配置（共 ${previewExtras.unionPoolCount} 个）",
                                                style = MaterialTheme.typography.bodyMedium
                                            )
                                        }
                                    }
                                    if (previewExtras.favoriteCount > 0) {
                                        Row(verticalAlignment = Alignment.CenterVertically) {
                                            Checkbox(
                                                checked = selectedExtras.favorites,
                                                onCheckedChange = { selectedExtras = selectedExtras.copy(favorites = it) }
                                            )
                                            Text(
                                                text = "收藏 / 常看目录（共 ${previewExtras.favoriteCount} 条）",
                                                style = MaterialTheme.typography.bodyMedium
                                            )
                                        }
                                    }
                                    if (previewExtras.hasMediaPrefs) {
                                        Row(verticalAlignment = Alignment.CenterVertically) {
                                            Checkbox(
                                                checked = selectedExtras.mediaPrefs,
                                                onCheckedChange = { selectedExtras = selectedExtras.copy(mediaPrefs = it) }
                                            )
                                            Text(
                                                text = "媒体播放偏好（倍速、字幕语言与连播）",
                                                style = MaterialTheme.typography.bodyMedium
                                            )
                                        }
                                    }
                                }
                            }
                        }
                    }

                    item {
                        Text("冲突处理策略", style = MaterialTheme.typography.labelLarge)
                        Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                            listOf("skip" to "跳过已有", "overwrite" to "覆盖更新", "keep_new" to "保留并新增").forEach { (k, label) ->
                                FilterChip(
                                    selected = conflictPolicy == k,
                                    onClick = { conflictPolicy = k },
                                    label = { Text(label) }
                                )
                            }
                        }
                        Spacer(Modifier.height(8.dp))
                        Row(
                            modifier = Modifier.fillMaxWidth(),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.SpaceBetween
                        ) {
                            Text("同步完成后自动挂载至本机与系统文件", style = MaterialTheme.typography.bodyMedium)
                            Switch(checked = autoMount, onCheckedChange = { autoMount = it })
                        }
                        Spacer(Modifier.height(8.dp))
                        Button(
                            onClick = {
                                val staging = p?.stagingId ?: return@Button
                                busy = true
                                errorMessage = null
                                scope.launch {
                                    runCatching {
                                        apiClient.applySyncMount(
                                            SyncMountApplyRequest(
                                                stagingId = staging,
                                                selectedAccountIds = selectedIds.toList(),
                                                conflictPolicy = conflictPolicy,
                                                autoMount = autoMount,
                                                selectedExtras = if (p.extras?.hasAny() == true) selectedExtras else null
                                            )
                                        )
                                    }.onSuccess { res ->
                                        applyResult = res
                                        step = SyncMountStep.RESULT
                                        runCatching {
                                            context.contentResolver.notifyChange(
                                                DocumentsContract.buildRootsUri("io.rockpan.documents"),
                                                null
                                            )
                                        }
                                        onDrivesSynced()
                                        onFeedback("已同步 ${res.syncedCount} 个网盘（已挂载 ${res.mountedCount}）")
                                    }.onFailure { err ->
                                        handleApiFailure(err)
                                    }
                                    busy = false
                                }
                            },
                            enabled = !busy && selectedIds.isNotEmpty(),
                            modifier = Modifier.fillMaxWidth()
                        ) {
                            if (busy) {
                                CircularProgressIndicator(modifier = Modifier.size(18.dp), strokeWidth = 2.dp)
                                Spacer(Modifier.width(8.dp))
                            }
                            Text("立即同步并挂载（${selectedIds.size}）")
                        }
                    }
                }

                SyncMountStep.RESULT -> {
                    val res = applyResult
                    val hasPending = res?.results?.any { it.status == "synced_pending" } == true
                    item {
                        Card(shape = RoundedCornerShape(16.dp), modifier = Modifier.fillMaxWidth()) {
                            Column(modifier = Modifier.padding(16.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                                Row(
                                    modifier = Modifier.fillMaxWidth(),
                                    verticalAlignment = Alignment.CenterVertically,
                                    horizontalArrangement = Arrangement.SpaceBetween
                                ) {
                                    Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                                        Icon(Icons.Outlined.CheckCircle, contentDescription = null, tint = MaterialTheme.colorScheme.primary)
                                        Text("同步处理完成", style = MaterialTheme.typography.titleMedium)
                                    }
                                    if (hasPending) {
                                        OutlinedButton(
                                            onClick = { retryAllPendingMounts() },
                                            enabled = !batchRetrying
                                        ) {
                                            if (batchRetrying) {
                                                CircularProgressIndicator(modifier = Modifier.size(14.dp), strokeWidth = 2.dp)
                                                Spacer(Modifier.width(4.dp))
                                            }
                                            Text("全部重试挂载")
                                        }
                                    }
                                }
                                Text(
                                    text = "已同步 ${res?.syncedCount ?: 0} · 自动挂载就绪 ${res?.mountedCount ?: 0} · 跳过 ${res?.skippedCount ?: 0} · 待重试挂载 ${res?.failedMountCount ?: 0}",
                                    style = MaterialTheme.typography.bodySmall,
                                    color = MaterialTheme.colorScheme.onSurfaceVariant
                                )
                                if (!res?.extrasApplied.isNullOrEmpty()) {
                                    Text(
                                        text = "已同步附加配置：${formatSyncExtraLabels(res?.extrasApplied.orEmpty())}",
                                        style = MaterialTheme.typography.bodySmall,
                                        color = MaterialTheme.colorScheme.primary
                                    )
                                }
                            }
                        }
                    }
                    items(res?.results.orEmpty(), key = { it.accountId + it.vfsPath }) { r ->
                        val isRetrying = r.accountId in retryingAccountIds
                        Card(shape = RoundedCornerShape(12.dp), modifier = Modifier.fillMaxWidth()) {
                            Row(
                                modifier = Modifier
                                    .fillMaxWidth()
                                    .padding(12.dp),
                                verticalAlignment = Alignment.CenterVertically,
                                horizontalArrangement = Arrangement.spacedBy(8.dp)
                            ) {
                                Column(modifier = Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(4.dp)) {
                                    Text("${r.label} (${r.vfsPath})", style = MaterialTheme.typography.titleSmall)
                                    Text(
                                        text = r.mountError.ifBlank { r.message.ifBlank { r.status } },
                                        style = MaterialTheme.typography.bodySmall,
                                        color = if (r.status == "failed" || r.mountError.isNotBlank()) MaterialTheme.colorScheme.error else MaterialTheme.colorScheme.onSurfaceVariant
                                    )
                                }
                                if (r.status == "synced_pending") {
                                    OutlinedButton(
                                        onClick = { retrySingleMount(r.accountId) },
                                        enabled = !isRetrying && !batchRetrying
                                    ) {
                                        if (isRetrying) {
                                            CircularProgressIndicator(modifier = Modifier.size(14.dp), strokeWidth = 2.dp)
                                        } else {
                                            Text("重试挂载")
                                        }
                                    }
                                }
                            }
                        }
                    }
                    item {
                        Button(onClick = onBack, modifier = Modifier.fillMaxWidth()) {
                            Text("返回使用网盘")
                        }
                    }
                }

                SyncMountStep.TV_PUSH -> {
                    val probe = tvProbe
                    item {
                        Surface(
                            shape = RoundedCornerShape(12.dp),
                            color = MaterialTheme.colorScheme.secondaryContainer,
                            modifier = Modifier.fillMaxWidth()
                        ) {
                            Row(
                                modifier = Modifier.padding(12.dp),
                                verticalAlignment = Alignment.CenterVertically,
                                horizontalArrangement = Arrangement.spacedBy(8.dp)
                            ) {
                                Icon(Icons.Outlined.Tv, contentDescription = null, tint = MaterialTheme.colorScheme.onSecondaryContainer)
                                Column {
                                    Text(
                                        text = "目标设备：${probe?.targetDevice ?: "RockPan TV"} · ${probe?.endpoint.orEmpty()}",
                                        style = MaterialTheme.typography.titleSmall,
                                        color = MaterialTheme.colorScheme.onSecondaryContainer
                                    )
                                    Text(
                                        text = "电视端仅接收普通网盘，透明加密盘已自动隔离排除",
                                        style = MaterialTheme.typography.bodySmall,
                                        color = MaterialTheme.colorScheme.onSecondaryContainer
                                    )
                                }
                            }
                        }
                    }

                    item {
                        OutlinedTextField(
                            value = tvPinInput,
                            onValueChange = { raw -> tvPinInput = raw.filter { it.isDigit() }.take(6) },
                            label = { Text("请输入电视屏幕上的 6 位配对口令") },
                            singleLine = true,
                            keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Number),
                            modifier = Modifier.fillMaxWidth()
                        )
                    }

                    items(tvPushDrives, key = { it.id }) { d ->
                        val isCrypt = d.crypt.enabled
                        val checked = !isCrypt && d.id in tvSelectedIds
                        Card(shape = RoundedCornerShape(12.dp), modifier = Modifier.fillMaxWidth()) {
                            Row(
                                modifier = Modifier
                                    .fillMaxWidth()
                                    .padding(horizontal = 12.dp, vertical = 10.dp),
                                verticalAlignment = Alignment.CenterVertically
                            ) {
                                Checkbox(
                                    checked = checked,
                                    enabled = !isCrypt,
                                    onCheckedChange = { on ->
                                        if (!isCrypt) {
                                            tvSelectedIds = if (on) tvSelectedIds + d.id else tvSelectedIds - d.id
                                        }
                                    }
                                )
                                Column(modifier = Modifier.weight(1f)) {
                                    Text(d.name, style = MaterialTheme.typography.titleSmall, maxLines = 1, overflow = TextOverflow.Ellipsis)
                                    Text(
                                        text = if (isCrypt) "TV 隐私隔离 · 禁止同步加密盘" else d.driverTitle.ifBlank { d.driver },
                                        style = MaterialTheme.typography.bodySmall,
                                        color = if (isCrypt) MaterialTheme.colorScheme.tertiary else MaterialTheme.colorScheme.onSurfaceVariant
                                    )
                                }
                            }
                        }
                    }

                    item {
                        Button(
                            onClick = {
                                val pin = tvPinInput.trim()
                                if (pin.length != 6 || tvSelectedIds.isEmpty()) return@Button
                                busy = true
                                errorMessage = null
                                scope.launch {
                                    runCatching {
                                        apiClient.pushSyncMountToPeer(
                                            SyncMountPushRequest(
                                                qrUri = tvTargetUri,
                                                endpoint = if (tvTargetUri == null) tvTargetEndpoint else null,
                                                pin = pin,
                                                driveIds = tvSelectedIds.toList(),
                                                includeCrypt = false
                                            )
                                        )
                                    }.onSuccess { res ->
                                        tvPushResult = res
                                        step = SyncMountStep.TV_PUSH_RESULT
                                        onFeedback("已推送 ${res.syncedCount} 个网盘至电视（已挂载 ${res.mountedCount}）")
                                    }.onFailure { err ->
                                        handleApiFailure(err)
                                    }
                                    busy = false
                                }
                            },
                            enabled = !busy && tvPinInput.length == 6 && tvSelectedIds.isNotEmpty(),
                            modifier = Modifier.fillMaxWidth()
                        ) {
                            if (busy) {
                                CircularProgressIndicator(modifier = Modifier.size(18.dp), strokeWidth = 2.dp)
                                Spacer(Modifier.width(8.dp))
                            }
                            Text("一键加密推送到电视（${tvSelectedIds.size}）")
                        }
                    }
                }

                SyncMountStep.TV_PUSH_RESULT -> {
                    val res = tvPushResult
                    item {
                        Card(shape = RoundedCornerShape(16.dp), modifier = Modifier.fillMaxWidth()) {
                            Column(modifier = Modifier.padding(16.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                                Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                                    Icon(Icons.Outlined.CheckCircle, contentDescription = null, tint = MaterialTheme.colorScheme.primary)
                                    Text("已推送至 ${res?.targetDevice?.ifBlank { "RockPan TV" } ?: "电视"}", style = MaterialTheme.typography.titleMedium)
                                }
                                Text(
                                    text = "已同步 ${res?.syncedCount ?: 0} · 自动挂载 ${res?.mountedCount ?: 0} · 跳过 ${res?.skippedCount ?: 0}",
                                    style = MaterialTheme.typography.bodySmall,
                                    color = MaterialTheme.colorScheme.onSurfaceVariant
                                )
                            }
                        }
                    }
                    items(res?.results.orEmpty(), key = { it.accountId + it.vfsPath }) { r ->
                        Card(shape = RoundedCornerShape(12.dp), modifier = Modifier.fillMaxWidth()) {
                            Column(modifier = Modifier.padding(12.dp), verticalArrangement = Arrangement.spacedBy(4.dp)) {
                                Text("${r.label} (${r.vfsPath})", style = MaterialTheme.typography.titleSmall)
                                Text(
                                    text = r.mountError.ifBlank { r.message.ifBlank { r.status } },
                                    style = MaterialTheme.typography.bodySmall,
                                    color = if (r.status == "failed") MaterialTheme.colorScheme.error else MaterialTheme.colorScheme.onSurfaceVariant
                                )
                            }
                        }
                    }
                    item {
                        Button(onClick = { resetToScan() }, modifier = Modifier.fillMaxWidth()) {
                            Text("完成")
                        }
                    }
                }
            }
        } else {
            // ---- Tab 2: 分享本机网盘（手机 -> 手机 / 桌面） ----
            val curSess = shareSession
            if (curSess == null) {
                item {
                    Text(
                        text = "选择要分享给另一台手机或桌面端的网盘，生成端到端加密二维码（Crypt 加密盘默认不勾选）。",
                        style = MaterialTheme.typography.bodySmall,
                        color = MaterialTheme.colorScheme.onSurfaceVariant
                    )
                }
                item {
                    Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        FilterChip(
                            selected = shareMode == "lan",
                            onClick = { shareMode = "lan" },
                            label = { Text("局域网单码（推荐）") }
                        )
                        FilterChip(
                            selected = shareMode == "offline",
                            onClick = { shareMode = "offline" },
                            label = { Text("离线直传") }
                        )
                    }
                }
                item {
                    Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        listOf(60 to "1 分钟", 180 to "3 分钟", 300 to "5 分钟").forEach { (sec, label) ->
                            FilterChip(
                                selected = shareTtlSec == sec,
                                onClick = { shareTtlSec = sec },
                                label = { Text(label) }
                            )
                        }
                    }
                }
                items(shareDrives, key = { it.id }) { d ->
                    val checked = d.id in shareSelectedIds
                    Card(shape = RoundedCornerShape(12.dp), modifier = Modifier.fillMaxWidth()) {
                        Row(
                            modifier = Modifier
                                .fillMaxWidth()
                                .padding(horizontal = 12.dp, vertical = 10.dp),
                            verticalAlignment = Alignment.CenterVertically
                        ) {
                            Checkbox(
                                checked = checked,
                                onCheckedChange = { on ->
                                    shareSelectedIds = if (on) shareSelectedIds + d.id else shareSelectedIds - d.id
                                }
                            )
                            Column(modifier = Modifier.weight(1f)) {
                                Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                                    Text(d.name, style = MaterialTheme.typography.titleSmall, maxLines = 1, overflow = TextOverflow.Ellipsis)
                                    if (d.crypt.enabled) {
                                        Icon(Icons.Outlined.Shield, contentDescription = "透明加密盘", modifier = Modifier.size(14.dp), tint = MaterialTheme.colorScheme.tertiary)
                                    }
                                }
                                Text(
                                    text = if (d.crypt.enabled) "${d.driverTitle.ifBlank { d.driver }} · 透明加密（默认不选）" else d.driverTitle.ifBlank { d.driver },
                                    style = MaterialTheme.typography.bodySmall,
                                    color = MaterialTheme.colorScheme.onSurfaceVariant
                                )
                            }
                        }
                    }
                }
                val hasShareExtras = shareExtrasSummary.hasGlobalProxy ||
                    shareExtrasSummary.oauthAppDrivers.isNotEmpty() ||
                    shareExtrasSummary.unionPoolCount > 0 ||
                    shareExtrasSummary.favoriteCount > 0 ||
                    shareExtrasSummary.hasMediaPrefs
                if (hasShareExtras) {
                    item {
                        Card(shape = RoundedCornerShape(12.dp), modifier = Modifier.fillMaxWidth()) {
                            Column(
                                modifier = Modifier.padding(horizontal = 12.dp, vertical = 10.dp),
                                verticalArrangement = Arrangement.spacedBy(4.dp)
                            ) {
                                Text("同步附加配置（可选）", style = MaterialTheme.typography.labelLarge)
                                if (shareExtrasSummary.hasGlobalProxy) {
                                    Row(verticalAlignment = Alignment.CenterVertically) {
                                        Checkbox(
                                            checked = shareExtrasSelection.globalProxy,
                                            onCheckedChange = { shareExtrasSelection = shareExtrasSelection.copy(globalProxy = it) }
                                        )
                                        Text("全局代理配置", style = MaterialTheme.typography.bodyMedium)
                                    }
                                }
                                if (shareExtrasSummary.oauthAppDrivers.isNotEmpty()) {
                                    Row(verticalAlignment = Alignment.CenterVertically) {
                                        Checkbox(
                                            checked = shareExtrasSelection.oauthApps,
                                            onCheckedChange = { shareExtrasSelection = shareExtrasSelection.copy(oauthApps = it) }
                                        )
                                        Text("自建 OAuth 凭据（${shareExtrasSummary.oauthAppDrivers.joinToString("、")}）", style = MaterialTheme.typography.bodyMedium)
                                    }
                                }
                                if (shareExtrasSummary.unionPoolCount > 0) {
                                    Row(verticalAlignment = Alignment.CenterVertically) {
                                        Checkbox(
                                            checked = shareExtrasSelection.unionPools,
                                            onCheckedChange = { shareExtrasSelection = shareExtrasSelection.copy(unionPools = it) }
                                        )
                                        Text("多盘合并池（${shareExtrasSummary.unionPoolCount}）", style = MaterialTheme.typography.bodyMedium)
                                    }
                                }
                                if (shareExtrasSummary.favoriteCount > 0) {
                                    Row(verticalAlignment = Alignment.CenterVertically) {
                                        Checkbox(
                                            checked = shareExtrasSelection.favorites,
                                            onCheckedChange = { shareExtrasSelection = shareExtrasSelection.copy(favorites = it) }
                                        )
                                        Text("收藏夹目录（${shareExtrasSummary.favoriteCount}）", style = MaterialTheme.typography.bodyMedium)
                                    }
                                }
                                if (shareExtrasSummary.hasMediaPrefs) {
                                    Row(verticalAlignment = Alignment.CenterVertically) {
                                        Checkbox(
                                            checked = shareExtrasSelection.mediaPrefs,
                                            onCheckedChange = { shareExtrasSelection = shareExtrasSelection.copy(mediaPrefs = it) }
                                        )
                                        Text("媒体播放偏好", style = MaterialTheme.typography.bodyMedium)
                                    }
                                }
                            }
                        }
                    }
                }
                item {
                    Button(
                        onClick = {
                            if (shareSelectedIds.isEmpty()) return@Button
                            shareBusy = true
                            errorMessage = null
                            val includeCrypt = shareDrives.any { it.id in shareSelectedIds && it.crypt.enabled }
                            val bindIps = if (shareMode == "lan") discoverPrivateLanIpv4s() else emptyList()
                            scope.launch {
                                runCatching {
                                    apiClient.createSyncMountSession(
                                        SyncMountCreateSessionRequest(
                                            driveIds = shareSelectedIds.toList(),
                                            mode = shareMode,
                                            ttlSeconds = shareTtlSec,
                                            includeCrypt = includeCrypt,
                                            bindIps = bindIps,
                                            extras = shareExtrasSelection
                                        )
                                    )
                                }.onSuccess { res ->
                                    shareSession = res
                                    shareMode = res.mode
                                    shareLanSnapshot = null
                                    shareFrameIdx = 0
                                    shareAutoCycle = true
                                    shareNowUnix = System.currentTimeMillis() / 1000L
                                    if (res.fallbackReason.isNotBlank()) {
                                        onFeedback(res.fallbackReason)
                                    }
                                }.onFailure { err ->
                                    handleApiFailure(err)
                                }
                                shareBusy = false
                            }
                        },
                        enabled = !shareBusy && shareSelectedIds.isNotEmpty(),
                        modifier = Modifier.fillMaxWidth()
                    ) {
                        if (shareBusy) {
                            CircularProgressIndicator(modifier = Modifier.size(18.dp), strokeWidth = 2.dp)
                            Spacer(Modifier.width(8.dp))
                        }
                        Text("生成同步二维码（${shareSelectedIds.size}）")
                    }
                }
            } else {
                val remSec = (curSess.expiresAt - shareNowUnix).coerceAtLeast(0L)
                val lanStatus = shareLanSnapshot?.status ?: curSess.status
                val activeFrame = curSess.frames.getOrNull(shareFrameIdx % curSess.frames.size.coerceAtLeast(1))

                item {
                    Surface(
                        shape = RoundedCornerShape(12.dp),
                        color = if (lanStatus == "consumed") MaterialTheme.colorScheme.primaryContainer else MaterialTheme.colorScheme.secondaryContainer,
                        modifier = Modifier.fillMaxWidth()
                    ) {
                        Row(
                            modifier = Modifier.padding(12.dp),
                            horizontalArrangement = Arrangement.SpaceBetween,
                            verticalAlignment = Alignment.CenterVertically
                        ) {
                            val hint = when (lanStatus) {
                                "claimed" -> "对方正在拉取加密配置…"
                                "consumed" -> "已完成同步并自动销毁（${shareLanSnapshot?.syncedCount ?: curSess.driveCount} 盘）"
                                "expired" -> "已过期，请重新生成"
                                "revoked" -> "已销毁"
                                else -> if (curSess.mode == "offline") "对方扫码后输入下方 6 位口令" else "等待对方扫码连接局域网端口…"
                            }
                            Text(hint, style = MaterialTheme.typography.bodySmall, modifier = Modifier.weight(1f))
                            if (lanStatus != "consumed" && remSec > 0L) {
                                Text(
                                    text = "${remSec / 60}:${(remSec % 60).toString().padStart(2, '0')}",
                                    style = MaterialTheme.typography.labelLarge,
                                    fontWeight = FontWeight.Bold
                                )
                            }
                        }
                    }
                }

                if (lanStatus != "consumed" && remSec > 0L) {
                    item {
                        Card(shape = RoundedCornerShape(16.dp), modifier = Modifier.fillMaxWidth()) {
                            Column(
                                modifier = Modifier
                                    .fillMaxWidth()
                                    .padding(16.dp),
                                horizontalAlignment = Alignment.CenterHorizontally,
                                verticalArrangement = Arrangement.spacedBy(12.dp)
                            ) {
                                val qrBmp = remember(activeFrame?.qrDataUrl) {
                                    activeFrame?.qrDataUrl?.let { decodeSyncDataUrlBitmap(it) }
                                }
                                if (qrBmp != null) {
                                    Box(
                                        modifier = Modifier
                                            .size(240.dp)
                                            .background(Color.White, RoundedCornerShape(12.dp))
                                            .padding(10.dp),
                                        contentAlignment = Alignment.Center
                                    ) {
                                        Image(
                                            bitmap = qrBmp.asImageBitmap(),
                                            contentDescription = "本机网盘同步二维码",
                                            modifier = Modifier.fillMaxSize()
                                        )
                                    }
                                }

                                if (curSess.frameCount > 1) {
                                    Row(
                                        verticalAlignment = Alignment.CenterVertically,
                                        horizontalArrangement = Arrangement.spacedBy(6.dp)
                                    ) {
                                        IconButton(onClick = {
                                            shareFrameIdx = (shareFrameIdx - 1 + curSess.frames.size) % curSess.frames.size
                                        }) {
                                            Icon(Icons.Outlined.ChevronLeft, contentDescription = "上一帧")
                                        }
                                        Text("${shareFrameIdx + 1} / ${curSess.frameCount}", style = MaterialTheme.typography.labelLarge)
                                        IconButton(onClick = {
                                            shareFrameIdx = (shareFrameIdx + 1) % curSess.frames.size
                                        }) {
                                            Icon(Icons.Outlined.ChevronRight, contentDescription = "下一帧")
                                        }
                                        IconButton(onClick = { shareAutoCycle = !shareAutoCycle }) {
                                            Icon(
                                                if (shareAutoCycle) Icons.Outlined.Pause else Icons.Outlined.PlayArrow,
                                                contentDescription = if (shareAutoCycle) "暂停轮播" else "继续轮播"
                                            )
                                        }
                                    }
                                    Row(horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                                        SyncMountCycleSpeed.entries.forEach { sp ->
                                            FilterChip(
                                                selected = shareCycleSpeed == sp,
                                                onClick = { shareCycleSpeed = sp },
                                                label = { Text(sp.label) }
                                            )
                                        }
                                    }
                                }

                                if (curSess.mode == "offline" && curSess.pin.isNotBlank()) {
                                    Column(horizontalAlignment = Alignment.CenterHorizontally) {
                                        Text("6 位临时同步口令", style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
                                        Text(
                                            text = formatSyncPinDisplay(curSess.pin),
                                            fontSize = 28.sp,
                                            fontWeight = FontWeight.Bold,
                                            letterSpacing = 3.sp
                                        )
                                        TextButton(onClick = {
                                            clipboard.setText(AnnotatedString(curSess.pin))
                                            onFeedback("已复制 6 位临时口令")
                                        }) {
                                            Icon(Icons.Outlined.ContentCopy, contentDescription = null, modifier = Modifier.size(16.dp))
                                            Spacer(Modifier.width(4.dp))
                                            Text("复制口令")
                                        }
                                    }
                                }

                                if (curSess.mode == "lan" && curSess.endpoints.isNotEmpty()) {
                                    Text(
                                        text = "监听地址：${curSess.endpoints.joinToString(" · ")}",
                                        style = MaterialTheme.typography.bodySmall,
                                        color = MaterialTheme.colorScheme.onSurfaceVariant
                                    )
                                }
                            }
                        }
                    }
                }

                item {
                    Row(
                        modifier = Modifier.fillMaxWidth(),
                        horizontalArrangement = Arrangement.spacedBy(8.dp)
                    ) {
                        if (curSess.mode == "offline" && curSess.qrUri.isNotBlank()) {
                            OutlinedButton(
                                onClick = {
                                    clipboard.setText(AnnotatedString(curSess.qrUri))
                                    onFeedback("已复制同步链接，可粘贴到桌面端导入")
                                },
                                modifier = Modifier.weight(1f)
                            ) {
                                Text("复制链接")
                            }
                        }
                        Button(
                            onClick = { clearShareSession() },
                            modifier = Modifier.weight(1f)
                        ) {
                            Text(if (lanStatus == "consumed") "完成" else "销毁并重新选择")
                        }
                    }
                }
            }
        }
    }
}

private fun decodeSyncDataUrlBitmap(raw: String): Bitmap? {
    val clean = raw.trim()
    if (clean.isEmpty()) return null
    val b64 = if (clean.contains(",")) clean.substringAfter(",") else clean
    val bytes = runCatching { Base64.decode(b64, Base64.DEFAULT) }.getOrNull() ?: return null
    return BitmapFactory.decodeByteArray(bytes, 0, bytes.size)
}
