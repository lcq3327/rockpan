package io.rockpan.app.ui.screens.syncmount

import android.Manifest
import android.content.Intent
import android.content.pm.PackageManager
import android.net.Uri
import android.provider.DocumentsContract
import android.provider.Settings
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.layout.Arrangement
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
import androidx.compose.material.icons.outlined.ContentPaste
import androidx.compose.material.icons.outlined.ErrorOutline
import androidx.compose.material.icons.outlined.PhotoLibrary
import androidx.compose.material.icons.outlined.QrCodeScanner
import androidx.compose.material.icons.outlined.Refresh
import androidx.compose.material.icons.outlined.Shield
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
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.platform.LocalClipboardManager
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.core.content.ContextCompat
import io.rockpan.app.data.api.RockPanApiClient
import io.rockpan.app.data.api.RockPanApiException
import io.rockpan.app.data.model.SyncMountApplyRequest
import io.rockpan.app.data.model.SyncMountApplyResponseDto
import io.rockpan.app.data.model.SyncMountPreviewRequest
import io.rockpan.app.data.model.SyncMountPreviewResponseDto
import kotlinx.coroutines.launch

private enum class SyncMountStep {
    SCAN,
    PIN,
    PREVIEW,
    RESULT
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

    val chunkCollector = remember { SyncMountChunkCollector() }
    var chunkCollected by remember { mutableIntStateOf(0) }
    var chunkTotal by remember { mutableIntStateOf(0) }

    var hasCameraPerm by remember {
        mutableStateOf(
            ContextCompat.checkSelfPermission(context, Manifest.permission.CAMERA) ==
                PackageManager.PERMISSION_GRANTED
        )
    }
    var step by remember { mutableStateOf(SyncMountStep.SCAN) }
    var busy by remember { mutableStateOf(false) }
    var errorMessage by remember { mutableStateOf<String?>(null) }

    var pendingUri by remember { mutableStateOf<String?>(null) }
    var pendingFrames by remember { mutableStateOf<List<String>?>(null) }
    var pasteInput by remember { mutableStateOf("") }
    var pinInput by remember { mutableStateOf("") }

    var previewData by remember { mutableStateOf<SyncMountPreviewResponseDto?>(null) }
    var selectedIds by remember { mutableStateOf<Set<String>>(emptySet()) }
    var conflictPolicy by remember { mutableStateOf("skip") }
    var autoMount by remember { mutableStateOf(true) }
    var applyResult by remember { mutableStateOf<SyncMountApplyResponseDto?>(null) }

    fun handleApiFailure(err: Throwable) {
        if (err is RockPanApiException) {
            if (err.statusCode == 423 || err.errorCode == "vault_locked") {
                errorMessage = formatSyncMountErrorMessage("vault_locked", err.message)
                onVaultLocked()
                return
            }
            errorMessage = formatSyncMountErrorMessage(err.errorCode, err.message)
        } else {
            errorMessage = err.message ?: "操作失败，请重试"
        }
    }

    fun submitPreview(uri: String? = pendingUri, frames: List<String>? = pendingFrames, pin: String? = null) {
        if (busy) return
        busy = true
        errorMessage = null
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
                pendingUri = uri
                pendingFrames = frames
                previewData = res
                if (res.needsPin) {
                    step = SyncMountStep.PIN
                } else {
                    selectedIds = res.drives.map { it.accountId }.toSet()
                    step = SyncMountStep.PREVIEW
                }
            }.onFailure { err ->
                handleApiFailure(err)
            }
            busy = false
        }
    }

    fun handleScannedText(raw: String) {
        if (busy || step != SyncMountStep.SCAN) return
        when (val parsed = parseSyncMountFrame(raw)) {
            is ParsedSyncFrame.SingleUri -> {
                chunkCollector.reset()
                chunkCollected = 0
                chunkTotal = 0
                submitPreview(uri = parsed.uri, frames = null, pin = null)
            }
            is ParsedSyncFrame.Chunk -> {
                val complete = chunkCollector.addChunk(parsed)
                chunkCollected = chunkCollector.collectedCount
                chunkTotal = chunkCollector.expectedTotal
                if (complete != null) {
                    submitPreview(uri = null, frames = complete, pin = null)
                }
            }
            ParsedSyncFrame.Unrecognized -> {
                errorMessage = formatSyncMountErrorMessage("invalid_qr_format", null)
            }
        }
    }

    fun resetToScan() {
        chunkCollector.reset()
        chunkCollected = 0
        chunkTotal = 0
        pendingUri = null
        pendingFrames = null
        pinInput = ""
        previewData = null
        applyResult = null
        errorMessage = null
        step = SyncMountStep.SCAN
    }

    val permLauncher = rememberLauncherForActivityResult(
        ActivityResultContracts.RequestPermission()
    ) { granted ->
        hasCameraPerm = granted
        if (!granted) {
            errorMessage = "未授予相机权限，可使用下方「从相册选图」或「粘贴同步链接」"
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
        handleScannedText(u)
    }

    LaunchedEffect(Unit) {
        if (!hasCameraPerm && initialUri.isNullOrBlank()) {
            permLauncher.launch(Manifest.permission.CAMERA)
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
                        IconButton(onClick = onBack) {
                            Icon(Icons.AutoMirrored.Outlined.ArrowBack, contentDescription = "返回")
                        }
                    }
                    Text("扫码同步网盘", style = MaterialTheme.typography.titleLarge)
                }
                if (step != SyncMountStep.SCAN) {
                    IconButton(onClick = { resetToScan() }) {
                        Icon(Icons.Outlined.Refresh, contentDescription = "重新扫码")
                    }
                }
            }
        }

        if (!errorMessage.isNullOrBlank()) {
            item {
                Surface(
                    shape = RoundedCornerShape(12.dp),
                    color = MaterialTheme.colorScheme.errorContainer,
                    modifier = Modifier.fillMaxWidth()
                ) {
                    Row(
                        modifier = Modifier.padding(12.dp),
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
                }
            }
        }

        when (step) {
            SyncMountStep.SCAN -> {
                item {
                    Card(
                        shape = RoundedCornerShape(16.dp),
                        colors = CardDefaults.cardColors(containerColor = MaterialTheme.colorScheme.surfaceContainerLow),
                        modifier = Modifier.fillMaxWidth()
                    ) {
                        if (hasCameraPerm) {
                            val progressTxt = if (chunkTotal > 1) {
                                "已收集 $chunkCollected / $chunkTotal 片，请保持对准屏幕"
                            } else null
                            QrCameraScannerView(
                                chunkProgressText = progressTxt,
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
                                Text("需要相机权限以扫描电脑端同步二维码", style = MaterialTheme.typography.titleSmall)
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
                        label = { Text("或手动粘贴 rockpan://sync-mount?... 链接") },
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
                        Text("解析同步信息")
                    }
                }
            }

            SyncMountStep.PIN -> {
                item {
                    Card(
                        shape = RoundedCornerShape(16.dp),
                        modifier = Modifier.fillMaxWidth()
                    ) {
                        Column(
                            modifier = Modifier.padding(16.dp),
                            verticalArrangement = Arrangement.spacedBy(12.dp)
                        ) {
                            Text("请输入 6 位同步口令", style = MaterialTheme.typography.titleMedium)
                            Text(
                                text = "已识别到 ${previewData?.driveCount ?: 0} 个网盘的离线加密包。请查看电脑屏幕二维码下方独立显示的 6 位临时数字。",
                                style = MaterialTheme.typography.bodySmall,
                                color = MaterialTheme.colorScheme.onSurfaceVariant
                            )
                            OutlinedTextField(
                                value = pinInput,
                                onValueChange = { raw ->
                                    pinInput = raw.filter { it.isDigit() }.take(6)
                                },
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
                            text = "来源：${p?.sourceDevice?.ifBlank { "桌面端 RockPan" } ?: "桌面端"} · 方式：${if (p?.mode == "lan") "局域网加密拉取" else "离线二维码直传"}（仅展示脱敏信息，零明文凭证）",
                            style = MaterialTheme.typography.bodySmall,
                            color = MaterialTheme.colorScheme.onSecondaryContainer,
                            modifier = Modifier.padding(12.dp)
                        )
                    }
                }

                items(p?.drives.orEmpty(), key = { it.accountId }) { d ->
                    val checked = d.accountId in selectedIds
                    Card(
                        shape = RoundedCornerShape(12.dp),
                        modifier = Modifier.fillMaxWidth()
                    ) {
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
                                            autoMount = autoMount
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
                        Text("确认同步并自动挂载（${selectedIds.size}）")
                    }
                }
            }

            SyncMountStep.RESULT -> {
                val res = applyResult
                item {
                    Card(shape = RoundedCornerShape(16.dp), modifier = Modifier.fillMaxWidth()) {
                        Column(modifier = Modifier.padding(16.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                            Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                                Icon(Icons.Outlined.CheckCircle, contentDescription = null, tint = MaterialTheme.colorScheme.primary)
                                Text("同步处理完成", style = MaterialTheme.typography.titleMedium)
                            }
                            Text(
                                text = "已同步 ${res?.syncedCount ?: 0} · 自动挂载就绪 ${res?.mountedCount ?: 0} · 跳过 ${res?.skippedCount ?: 0} · 待检查挂载 ${res?.failedMountCount ?: 0}",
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
                    Button(onClick = onBack, modifier = Modifier.fillMaxWidth()) {
                        Text("返回使用网盘")
                    }
                }
            }
        }
    }
}
