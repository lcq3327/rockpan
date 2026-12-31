package io.rockpan.app.ui.screens.adddrive

import android.graphics.BitmapFactory
import android.net.Uri
import androidx.activity.compose.BackHandler
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.animation.AnimatedVisibility
import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.safeDrawing
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.LazyRow
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.outlined.ArrowBack
import androidx.compose.material.icons.automirrored.outlined.OpenInNew
import androidx.compose.material.icons.outlined.CheckCircle
import androidx.compose.material.icons.outlined.ChevronRight
import androidx.compose.material.icons.outlined.ContentCopy
import androidx.compose.material.icons.outlined.DeleteOutline
import androidx.compose.material.icons.outlined.Download
import androidx.compose.material.icons.outlined.ExpandLess
import androidx.compose.material.icons.outlined.ExpandMore
import androidx.compose.material.icons.outlined.Key
import androidx.compose.material.icons.outlined.QrCodeScanner
import androidx.compose.material.icons.outlined.Refresh
import androidx.compose.material.icons.outlined.UploadFile
import androidx.compose.material.icons.outlined.Visibility
import androidx.compose.material.icons.outlined.VisibilityOff
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Button
import androidx.compose.material3.Card
import androidx.compose.material3.CardDefaults
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.FilterChip
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Scaffold
import androidx.compose.material3.SegmentedButton
import androidx.compose.material3.SegmentedButtonDefaults
import androidx.compose.material3.SingleChoiceSegmentedButtonRow
import androidx.compose.material3.SnackbarHost
import androidx.compose.material3.SnackbarHostState
import androidx.compose.material3.Surface
import androidx.compose.material3.Switch
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.TopAppBar
import androidx.compose.material3.TopAppBarDefaults
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.platform.LocalClipboardManager
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.AnnotatedString
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.input.PasswordVisualTransformation
import androidx.compose.ui.text.input.VisualTransformation
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.LifecycleEventObserver
import androidx.lifecycle.compose.LocalLifecycleOwner
import androidx.lifecycle.viewmodel.compose.viewModel
import io.rockpan.app.data.api.RockPanApiClient
import io.rockpan.app.data.auth.AndroidAuthBridge
import io.rockpan.app.data.model.DriveConnectProviderDto
import io.rockpan.app.data.model.MigrationImportSummaryDto
import io.rockpan.app.ui.components.RockPanErrorView
import io.rockpan.app.ui.components.RockPanLoadingView
import io.rockpan.app.ui.theme.resolveDriveBrand
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.flow.SharedFlow
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext

/**
 * 纯原生 Material 3 的 13 盘完整添加向导：
 * - 主力 5 盘 + 折叠 8 个扩展/自建存储（含 WebDAV）；
 * - 完整联动原生扫码/存图/唤起官方 App、受控 LoginWebViewActivity、Chrome Custom Tabs OAuth、短信验证码、账密、S3/OneDrive/WebDAV 与手动 Token。
 */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun AddDriveScreen(
    apiClient: RockPanApiClient,
    isWideLayout: Boolean,
    deepLinkEvents: SharedFlow<Uri>,
    onClose: () -> Unit,
    onConnected: (ConnectedDriveResult) -> Unit,
    onVaultLocked: () -> Unit,
    onOpenSyncMount: () -> Unit = {},
    onBackupImported: (MigrationImportSummaryDto) -> Unit = {}
) {
    val context = LocalContext.current
    val clipboard = LocalClipboardManager.current
    val lifecycleOwner = LocalLifecycleOwner.current
    val scope = rememberCoroutineScope()
    val snackbarHostState = remember { SnackbarHostState() }

    val vm: AddDriveViewModel = viewModel(
        key = "add_drive_${apiClient.normalizedBaseUrl}",
        factory = AddDriveViewModel.factory(
            apiClient = apiClient,
            onVaultLocked = onVaultLocked
        )
    )
    val state by vm.state.collectAsState()

    val webViewLauncher = rememberLauncherForActivityResult(
        contract = ActivityResultContracts.StartActivityForResult()
    ) {
        vm.pollNowIfWaiting()
    }

    val googleJsonLauncher = rememberLauncherForActivityResult(
        contract = ActivityResultContracts.OpenDocument()
    ) { uri ->
        if (uri == null) return@rememberLauncherForActivityResult
        scope.launch {
            val raw = withContext(Dispatchers.IO) {
                runCatching {
                    context.contentResolver.openInputStream(uri)?.use { stream ->
                        val buf = stream.readBytes()
                        if (buf.size > 64 * 1024) throw IllegalArgumentException("JSON 文件体积超过 64 KiB 限制")
                        buf.toString(Charsets.UTF_8)
                    }.orEmpty()
                }
            }
            raw.onSuccess { text ->
                if (text.isBlank()) {
                    vm.updateForm { it.copy(errorMessage = "所选 JSON 文件为空") }
                } else {
                    vm.importGoogleOAuthJson(text)
                }
            }.onFailure { err ->
                vm.updateForm { it.copy(errorMessage = err.message ?: "读取 Google JSON 失败") }
            }
        }
    }

    LaunchedEffect(vm) {
        vm.launchWebViewEvents.collect { sess ->
            val title = "官方网页登录 — ${state.selectedProvider?.name ?: sess.driver}"
            val intent = AndroidAuthBridge.buildInAppLoginIntent(
                context = context,
                provider = sess.driver,
                title = title,
                targetUrl = sess.authUrl,
                deliverUrl = sess.deliverUrl,
                ipcKey = sess.ipcKey,
                captureOrigins = sess.captureOrigins
            )
            if (intent != null) {
                val ok = runCatching { webViewLauncher.launch(intent) }.isSuccess
                if (!ok) {
                    snackbarHostState.showSnackbar("打开应用内登录页面失败")
                }
            } else {
                snackbarHostState.showSnackbar("已拦截不安全的网页登录地址")
            }
        }
    }

    LaunchedEffect(deepLinkEvents) {
        deepLinkEvents.collect { uri ->
            if (uri.scheme.equals("rockpan", ignoreCase = true) &&
                uri.host.equals("oauth-done", ignoreCase = true)
            ) {
                vm.pollNowIfWaiting()
            }
        }
    }

    DisposableEffect(lifecycleOwner, vm) {
        val observer = LifecycleEventObserver { _, event ->
            if (event == Lifecycle.Event.ON_RESUME) {
                vm.pollNowIfWaiting()
            }
        }
        lifecycleOwner.lifecycle.addObserver(observer)
        onDispose {
            lifecycleOwner.lifecycle.removeObserver(observer)
        }
    }

    var pendingBackupBytes by remember { mutableStateOf<ByteArray?>(null) }
    var showImportDialog by remember { mutableStateOf(false) }
    var backupPassphrase by remember { mutableStateOf("") }
    var backupOverwrite by remember { mutableStateOf(false) }

    val rpbakLauncher = rememberLauncherForActivityResult(
        contract = ActivityResultContracts.OpenDocument()
    ) { uri ->
        if (uri == null) return@rememberLauncherForActivityResult
        scope.launch {
            val res = withContext(Dispatchers.IO) {
                runCatching {
                    context.contentResolver.openInputStream(uri)?.use { stream ->
                        val bytes = stream.readBytes()
                        if (bytes.isEmpty()) throw IllegalArgumentException("所选备份文件为空")
                        if (bytes.size > 32 * 1024 * 1024) throw IllegalArgumentException("备份文件超过 32 MiB 限制")
                        bytes
                    } ?: throw IllegalStateException("无法读取所选备份文件")
                }
            }
            res.onSuccess { bytes ->
                pendingBackupBytes = bytes
                backupPassphrase = ""
                backupOverwrite = false
                showImportDialog = true
            }.onFailure { err ->
                snackbarHostState.showSnackbar(err.message ?: "读取 .rpbak 文件失败")
            }
        }
    }

    LaunchedEffect(state.importBackupSummary) {
        val summary = state.importBackupSummary ?: return@LaunchedEffect
        vm.consumeImportBackupSummary()
        showImportDialog = false
        pendingBackupBytes = null
        backupPassphrase = ""
        onBackupImported(summary)
    }

    LaunchedEffect(state.connectedResult) {
        val res = state.connectedResult ?: return@LaunchedEffect
        vm.consumeConnectedResult()
        vm.backToPicker()
        onConnected(res)
    }

    DisposableEffect(vm) {
        onDispose {
            vm.stopAndResetSecrets()
        }
    }

    LaunchedEffect(state.infoMessage) {
        val msg = state.infoMessage ?: return@LaunchedEffect
        snackbarHostState.showSnackbar(msg)
        vm.clearMessages()
    }

    val handleBack: () -> Unit = {
        if (state.selectedProvider != null) {
            vm.backToPicker()
        } else {
            vm.backToPicker()
            onClose()
        }
    }

    BackHandler(onBack = handleBack)

    Scaffold(
        contentWindowInsets = WindowInsets.safeDrawing,
        snackbarHost = { SnackbarHost(snackbarHostState) },
        topBar = {
            TopAppBar(
                navigationIcon = {
                    IconButton(onClick = handleBack) {
                        Icon(
                            imageVector = Icons.AutoMirrored.Outlined.ArrowBack,
                            contentDescription = if (state.selectedProvider != null) "返回选盘" else "关闭"
                        )
                    }
                },
                title = {
                    Text(
                        text = state.selectedProvider?.let { "连接 ${it.name}" } ?: "添加云端网盘",
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis
                    )
                },
                colors = TopAppBarDefaults.topAppBarColors(
                    containerColor = MaterialTheme.colorScheme.background
                )
            )
        }
    ) { innerPadding ->
        val bodyModifier = Modifier
            .fillMaxSize()
            .padding(innerPadding)

        when {
            state.isLoadingCatalog -> {
                RockPanLoadingView(
                    message = "正在读取 13 盘支持清单...",
                    modifier = bodyModifier
                )
            }

            state.primaryProviders.isEmpty() && state.extendedProviders.isEmpty() -> {
                RockPanErrorView(
                    title = "无法获取网盘列表",
                    message = state.errorMessage ?: "请检查本机核心状态后重试",
                    retryLabel = "重新加载",
                    onRetry = { vm.loadCatalog() },
                    modifier = bodyModifier
                )
            }

            state.selectedProvider == null -> {
                ProviderPickerContent(
                    primary = state.primaryProviders,
                    extended = state.extendedProviders,
                    showExtended = state.showExtended,
                    isWideLayout = isWideLayout,
                    onToggleExtended = { vm.toggleExtendedExpanded() },
                    onSelectProvider = { vm.selectProvider(it) },
                    onOpenSyncMount = onOpenSyncMount,
                    onImportBackupClick = { rpbakLauncher.launch(arrayOf("*/*")) },
                    modifier = bodyModifier
                )
            }

            else -> {
                val prov = state.selectedProvider!!
                ProviderConnectContent(
                    provider = prov,
                    state = state,
                    vm = vm,
                    isWideLayout = isWideLayout,
                    onPickGoogleJson = { googleJsonLauncher.launch(arrayOf("application/json", "text/plain", "*/*")) },
                    onCopyUrl = { url ->
                        clipboard.setText(AnnotatedString(url))
                        scope.launch { snackbarHostState.showSnackbar("已复制官方授权链接") }
                    },
                    onOpenExternalAuth = { url ->
                        val ok = AndroidAuthBridge.openExternalAuthBrowser(context, url)
                        scope.launch {
                            snackbarHostState.showSnackbar(
                                if (ok) {
                                    "已在系统浏览器打开官方授权页，完成后将自动返回"
                                } else {
                                    "拉起系统浏览器失败，请复制下方链接手动打开"
                                }
                            )
                        }
                    },
                    onSaveQr = { dataUrl ->
                        scope.launch {
                            val res = withContext(Dispatchers.IO) {
                                AndroidAuthBridge.saveQRImageToGallery(
                                    context = context,
                                    base64DataUrl = dataUrl,
                                    filename = "rockpan-${prov.driver}-qr.png"
                                )
                            }
                            res.onSuccess { path ->
                                snackbarHostState.showSnackbar("二维码已保存至 $path")
                            }.onFailure { err ->
                                snackbarHostState.showSnackbar(err.message ?: "保存二维码失败")
                            }
                        }
                    },
                    onLaunchOfficialApp = {
                        val launched = AndroidAuthBridge.launchOfficialCloudApp(context, prov.driver)
                        if (!launched) {
                            scope.launch {
                                snackbarHostState.showSnackbar("未检测到已安装的 ${prov.name} 官方 App，请手动打开并扫描相册二维码")
                            }
                        }
                    },
                    onSaveQrAndOpenApp = { dataUrl ->
                        scope.launch {
                            val res = withContext(Dispatchers.IO) {
                                AndroidAuthBridge.saveQRImageToGallery(
                                    context = context,
                                    base64DataUrl = dataUrl,
                                    filename = "rockpan-${prov.driver}-qr.png"
                                )
                            }
                            res.onSuccess {
                                val launched = AndroidAuthBridge.launchOfficialCloudApp(context, prov.driver)
                                if (launched) {
                                    snackbarHostState.showSnackbar("二维码已存相册，请在「${prov.name}」点扫一扫 → 相册选图识别")
                                } else {
                                    snackbarHostState.showSnackbar("二维码已存相册；未检测到已安装的「${prov.name}」App，请手动打开扫码")
                                }
                            }.onFailure { err ->
                                snackbarHostState.showSnackbar(err.message ?: "保存二维码失败")
                            }
                        }
                    },
                    modifier = bodyModifier
                )
            }
        }
    }

    if (showImportDialog && pendingBackupBytes != null) {
        AlertDialog(
            onDismissRequest = {
                if (!state.isImportingBackup) {
                    showImportDialog = false
                    pendingBackupBytes = null
                    backupPassphrase = ""
                }
            },
            title = { Text("导入电脑端备份 (.rpbak)") },
            text = {
                Column(verticalArrangement = Arrangement.spacedBy(10.dp)) {
                    Text(
                        text = "请输入在电脑端导出 .rpbak 时设置的备份密码，确认后将自动恢复全部网盘账号与挂载配置。",
                        style = MaterialTheme.typography.bodySmall,
                        color = MaterialTheme.colorScheme.onSurfaceVariant
                    )
                    OutlinedTextField(
                        value = backupPassphrase,
                        onValueChange = { backupPassphrase = it },
                        label = { Text("备份密码") },
                        singleLine = true,
                        visualTransformation = PasswordVisualTransformation(),
                        enabled = !state.isImportingBackup,
                        modifier = Modifier.fillMaxWidth()
                    )
                    Row(
                        modifier = Modifier.fillMaxWidth(),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.SpaceBetween
                    ) {
                        Text("覆盖同名已有账号", style = MaterialTheme.typography.bodyMedium)
                        Switch(
                            checked = backupOverwrite,
                            onCheckedChange = { backupOverwrite = it },
                            enabled = !state.isImportingBackup
                        )
                    }
                    if (!state.errorMessage.isNullOrBlank()) {
                        Text(
                            text = state.errorMessage.orEmpty(),
                            style = MaterialTheme.typography.bodySmall,
                            color = MaterialTheme.colorScheme.error
                        )
                    }
                }
            },
            confirmButton = {
                Button(
                    onClick = {
                        val bytes = pendingBackupBytes ?: return@Button
                        vm.importMigrationBackup(
                            bundleBytes = bytes,
                            passphrase = backupPassphrase,
                            conflictPolicy = if (backupOverwrite) "overwrite" else "skip"
                        )
                    },
                    enabled = !state.isImportingBackup && backupPassphrase.isNotBlank()
                ) {
                    if (state.isImportingBackup) {
                        CircularProgressIndicator(
                            color = MaterialTheme.colorScheme.onPrimary,
                            strokeWidth = 2.dp,
                            modifier = Modifier.size(16.dp)
                        )
                        Spacer(modifier = Modifier.width(6.dp))
                    }
                    Text("一键导入")
                }
            },
            dismissButton = {
                TextButton(
                    onClick = {
                        showImportDialog = false
                        pendingBackupBytes = null
                        backupPassphrase = ""
                    },
                    enabled = !state.isImportingBackup
                ) {
                    Text("取消")
                }
            }
        )
    }
}

@Composable
private fun ProviderPickerContent(
    primary: List<DriveConnectProviderDto>,
    extended: List<DriveConnectProviderDto>,
    showExtended: Boolean,
    isWideLayout: Boolean,
    onToggleExtended: () -> Unit,
    onSelectProvider: (DriveConnectProviderDto) -> Unit,
    onOpenSyncMount: () -> Unit,
    onImportBackupClick: () -> Unit,
    modifier: Modifier = Modifier
) {
    LazyColumn(
        modifier = modifier,
        contentPadding = PaddingValues(16.dp),
        verticalArrangement = Arrangement.spacedBy(12.dp)
    ) {
        item {
            Card(
                onClick = onOpenSyncMount,
                shape = RoundedCornerShape(18.dp),
                colors = CardDefaults.cardColors(
                    containerColor = MaterialTheme.colorScheme.primaryContainer
                ),
                modifier = Modifier.fillMaxWidth()
            ) {
                Row(
                    modifier = Modifier.padding(16.dp),
                    verticalAlignment = Alignment.CenterVertically
                ) {
                    Surface(
                        shape = RoundedCornerShape(14.dp),
                        color = MaterialTheme.colorScheme.primary,
                        modifier = Modifier.size(46.dp)
                    ) {
                        Box(contentAlignment = Alignment.Center) {
                            Icon(
                                imageVector = Icons.Outlined.QrCodeScanner,
                                contentDescription = null,
                                tint = MaterialTheme.colorScheme.onPrimary,
                                modifier = Modifier.size(24.dp)
                            )
                        }
                    }
                    Spacer(modifier = Modifier.width(14.dp))
                    Column(modifier = Modifier.weight(1f)) {
                        Text(
                            text = "扫电脑二维码一键导入",
                            style = MaterialTheme.typography.titleMedium,
                            fontWeight = FontWeight.SemiBold,
                            color = MaterialTheme.colorScheme.onPrimaryContainer
                        )
                        Text(
                            text = "同 Wi-Fi 单码秒传或离线动态码，一次导入全部网盘、代理与配置",
                            style = MaterialTheme.typography.bodySmall,
                            color = MaterialTheme.colorScheme.onPrimaryContainer.copy(alpha = 0.88f)
                        )
                    }
                    Icon(
                        imageVector = Icons.Outlined.ChevronRight,
                        contentDescription = null,
                        tint = MaterialTheme.colorScheme.onPrimaryContainer
                    )
                }
            }
        }

        item {
            Text(
                text = "选择要连接的云盘，凭证仅由本机保险箱加密保存，扫码与网页授权均在本机安全闭环完成。",
                style = MaterialTheme.typography.bodyMedium,
                color = MaterialTheme.colorScheme.onSurfaceVariant
            )
        }

        item {
            Card(
                onClick = onImportBackupClick,
                shape = RoundedCornerShape(18.dp),
                colors = CardDefaults.cardColors(
                    containerColor = MaterialTheme.colorScheme.primaryContainer.copy(alpha = 0.55f)
                ),
                modifier = Modifier.fillMaxWidth()
            ) {
                Row(
                    modifier = Modifier.padding(14.dp),
                    verticalAlignment = Alignment.CenterVertically
                ) {
                    Surface(
                        shape = RoundedCornerShape(12.dp),
                        color = MaterialTheme.colorScheme.primary.copy(alpha = 0.14f),
                        modifier = Modifier.size(42.dp)
                    ) {
                        Box(contentAlignment = Alignment.Center) {
                            Icon(
                                imageVector = Icons.Outlined.UploadFile,
                                contentDescription = null,
                                tint = MaterialTheme.colorScheme.primary,
                                modifier = Modifier.size(22.dp)
                            )
                        }
                    }
                    Spacer(modifier = Modifier.width(12.dp))
                    Column(modifier = Modifier.weight(1f)) {
                        Text(
                            text = "从电脑端一键导入（.rpbak）",
                            style = MaterialTheme.typography.titleSmall,
                            color = MaterialTheme.colorScheme.onPrimaryContainer
                        )
                        Text(
                            text = "已在电脑端登录好网盘？选备份包输密码，一次同步全部账号",
                            style = MaterialTheme.typography.bodySmall,
                            color = MaterialTheme.colorScheme.onPrimaryContainer.copy(alpha = 0.85f)
                        )
                    }
                    Icon(
                        imageVector = Icons.Outlined.ChevronRight,
                        contentDescription = null,
                        tint = MaterialTheme.colorScheme.onPrimaryContainer
                    )
                }
            }
        }

        item {
            Text(
                text = "主力网盘（${primary.size}）",
                style = MaterialTheme.typography.titleSmall,
                color = MaterialTheme.colorScheme.primary
            )
        }

        if (isWideLayout) {
            items(primary.chunked(2)) { pair ->
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.spacedBy(12.dp)
                ) {
                    pair.forEach { item ->
                        ProviderCard(
                            provider = item,
                            onClick = { onSelectProvider(item) },
                            modifier = Modifier.weight(1f)
                        )
                    }
                    if (pair.size == 1) Spacer(modifier = Modifier.weight(1f))
                }
            }
        } else {
            items(primary, key = { it.driver }) { item ->
                ProviderCard(
                    provider = item,
                    onClick = { onSelectProvider(item) },
                    modifier = Modifier.fillMaxWidth()
                )
            }
        }

        item {
            Surface(
                onClick = onToggleExtended,
                shape = RoundedCornerShape(14.dp),
                color = MaterialTheme.colorScheme.surfaceContainerLow,
                modifier = Modifier.fillMaxWidth()
            ) {
                Row(
                    modifier = Modifier.padding(horizontal = 16.dp, vertical = 14.dp),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.SpaceBetween
                ) {
                    Text(
                        text = "更多网盘与自建存储（${extended.size}）",
                        style = MaterialTheme.typography.titleSmall
                    )
                    Icon(
                        imageVector = if (showExtended) Icons.Outlined.ExpandLess else Icons.Outlined.ExpandMore,
                        contentDescription = if (showExtended) "收起" else "展开"
                    )
                }
            }
        }

        if (showExtended) {
            if (isWideLayout) {
                items(extended.chunked(2)) { pair ->
                    Row(
                        modifier = Modifier.fillMaxWidth(),
                        horizontalArrangement = Arrangement.spacedBy(12.dp)
                    ) {
                        pair.forEach { item ->
                            ProviderCard(
                                provider = item,
                                onClick = { onSelectProvider(item) },
                                modifier = Modifier.weight(1f)
                            )
                        }
                        if (pair.size == 1) Spacer(modifier = Modifier.weight(1f))
                    }
                }
            } else {
                items(extended, key = { it.driver }) { item ->
                    ProviderCard(
                        provider = item,
                        onClick = { onSelectProvider(item) },
                        modifier = Modifier.fillMaxWidth()
                    )
                }
            }
        }
    }
}

@Composable
private fun ProviderCard(
    provider: DriveConnectProviderDto,
    onClick: () -> Unit,
    modifier: Modifier = Modifier
) {
    val brand = resolveDriveBrand(provider.driver)
    Card(
        onClick = onClick,
        shape = RoundedCornerShape(18.dp),
        colors = CardDefaults.cardColors(containerColor = MaterialTheme.colorScheme.surface),
        modifier = modifier
    ) {
        Row(
            modifier = Modifier.padding(14.dp),
            verticalAlignment = Alignment.CenterVertically
        ) {
            Surface(
                shape = RoundedCornerShape(12.dp),
                color = brand.color.copy(alpha = 0.14f),
                modifier = Modifier.size(44.dp)
            ) {
                Box(contentAlignment = Alignment.Center) {
                    Text(
                        text = brand.badge,
                        style = MaterialTheme.typography.labelLarge.copy(fontWeight = FontWeight.Bold),
                        color = brand.color
                    )
                }
            }
            Spacer(modifier = Modifier.width(12.dp))
            Column(modifier = Modifier.weight(1f)) {
                Row(
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(6.dp)
                ) {
                    Text(
                        text = provider.name,
                        style = MaterialTheme.typography.titleMedium,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis
                    )
                    if (provider.experimental) {
                        Surface(
                            shape = RoundedCornerShape(6.dp),
                            color = MaterialTheme.colorScheme.tertiaryContainer
                        ) {
                            Text(
                                text = "实验",
                                style = MaterialTheme.typography.labelSmall,
                                color = MaterialTheme.colorScheme.onTertiaryContainer,
                                modifier = Modifier.padding(horizontal = 6.dp, vertical = 2.dp)
                            )
                        }
                    }
                }
                Spacer(modifier = Modifier.height(2.dp))
                Text(
                    text = provider.tagline,
                    style = MaterialTheme.typography.bodySmall,
                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                    maxLines = 2,
                    overflow = TextOverflow.Ellipsis
                )
                Spacer(modifier = Modifier.height(6.dp))
                Surface(
                    shape = RoundedCornerShape(999.dp),
                    color = MaterialTheme.colorScheme.secondaryContainer
                ) {
                    Text(
                        text = provider.primaryLabel,
                        style = MaterialTheme.typography.labelSmall,
                        color = MaterialTheme.colorScheme.onSecondaryContainer,
                        modifier = Modifier.padding(horizontal = 8.dp, vertical = 3.dp)
                    )
                }
            }
            Icon(
                imageVector = Icons.Outlined.ChevronRight,
                contentDescription = null,
                tint = MaterialTheme.colorScheme.onSurfaceVariant
            )
        }
    }
}

@Composable
private fun ProviderConnectContent(
    provider: DriveConnectProviderDto,
    state: AddDriveUiState,
    vm: AddDriveViewModel,
    isWideLayout: Boolean,
    onPickGoogleJson: () -> Unit,
    onCopyUrl: (String) -> Unit,
    onOpenExternalAuth: (String) -> Unit,
    onSaveQr: (String) -> Unit,
    onLaunchOfficialApp: () -> Unit,
    onSaveQrAndOpenApp: (String) -> Unit,
    modifier: Modifier = Modifier
) {
    val methods = remember(provider) { allMethodsForProvider(provider) }
    val activeMethodMeta = methods.firstOrNull { it.method == state.activeMethod }
    val brand = resolveDriveBrand(provider.driver)

    Box(
        modifier = modifier,
        contentAlignment = Alignment.TopCenter
    ) {
        val listModifier = if (isWideLayout) {
            Modifier
                .fillMaxHeight()
                .widthIn(max = 680.dp)
                .fillMaxWidth()
        } else {
            Modifier.fillMaxSize()
        }
        LazyColumn(
            modifier = listModifier,
            contentPadding = PaddingValues(16.dp),
            verticalArrangement = Arrangement.spacedBy(12.dp)
        ) {
        // 顶部品牌卡
        item {
            Card(
                shape = RoundedCornerShape(18.dp),
                colors = CardDefaults.cardColors(containerColor = MaterialTheme.colorScheme.surface)
            ) {
                Row(
                    modifier = Modifier
                        .fillMaxWidth()
                        .padding(14.dp),
                    verticalAlignment = Alignment.CenterVertically
                ) {
                    Surface(
                        shape = RoundedCornerShape(12.dp),
                        color = brand.color.copy(alpha = 0.14f),
                        modifier = Modifier.size(44.dp)
                    ) {
                        Box(contentAlignment = Alignment.Center) {
                            Text(
                                text = brand.badge,
                                style = MaterialTheme.typography.labelLarge.copy(fontWeight = FontWeight.Bold),
                                color = brand.color
                            )
                        }
                    }
                    Spacer(modifier = Modifier.width(12.dp))
                    Column(modifier = Modifier.weight(1f)) {
                        Text(provider.name, style = MaterialTheme.typography.titleMedium)
                        Text(
                            text = activeMethodMeta?.hint ?: provider.primaryHint,
                            style = MaterialTheme.typography.bodySmall,
                            color = MaterialTheme.colorScheme.onSurfaceVariant
                        )
                    }
                }
            }
        }

        // 多方式切换条
        if (methods.size > 1) {
            item {
                LazyRow(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    items(methods, key = { it.method }) { opt ->
                        FilterChip(
                            selected = state.activeMethod == opt.method,
                            onClick = { vm.switchMethod(opt.method) },
                            label = { Text(opt.label) }
                        )
                    }
                }
            }
        }

        // 错误提示条
        if (!state.errorMessage.isNullOrBlank()) {
            item {
                Surface(
                    shape = RoundedCornerShape(12.dp),
                    color = MaterialTheme.colorScheme.errorContainer,
                    modifier = Modifier.fillMaxWidth()
                ) {
                    Text(
                        text = state.errorMessage,
                        style = MaterialTheme.typography.bodySmall,
                        color = MaterialTheme.colorScheme.onErrorContainer,
                        modifier = Modifier.padding(12.dp)
                    )
                }
            }
        }

        // 自建 OAuth 应用凭据配置卡（仅在需要 OAuth 应用凭据时展示，避免百度网页/扫码登录干扰）
        if (shouldShowOAuthConfigCard(provider, state.activeMethod)) {
            item {
                OAuthAppConfigCard(
                    provider = provider,
                    state = state,
                    vm = vm,
                    onPickGoogleJson = onPickGoogleJson
                )
            }
        }

        // 当前认证方式专属交互区
        item {
            when (state.activeMethod) {
                "android_webview_login" -> InAppWebViewSection(state = state, vm = vm)
                "native_qr", "webview_scan" -> QrLoginSection(
                    provider = provider,
                    state = state,
                    onRefresh = { vm.startInteractiveFlow() },
                    onSaveQr = onSaveQr,
                    onLaunchOfficialApp = onLaunchOfficialApp,
                    onSaveQrAndOpenApp = onSaveQrAndOpenApp
                )
                "oauth_browser" -> OAuthBrowserSection(
                    provider = provider,
                    state = state,
                    vm = vm,
                    onCopyUrl = onCopyUrl,
                    onOpenExternalAuth = onOpenExternalAuth
                )
                "sms" -> SmsLoginSection(provider = provider, state = state, vm = vm)
                "password" -> PasswordLoginSection(provider = provider, state = state, vm = vm)
                "s3_config" -> S3ConfigSection(state = state, vm = vm)
                "onedrive_token" -> OneDriveTokenSection(state = state, vm = vm)
                METHOD_WEBDAV_CONFIG -> WebDavConfigSection(state = state, vm = vm)
                "manual_token" -> ManualTokenSection(state = state, vm = vm)
                else -> ManualTokenSection(state = state, vm = vm)
            }
        }

        // 通用可折叠高级选项
        item {
            AdvancedOptionsCard(provider = provider, state = state, vm = vm)
        }
        }
    }
}

@Composable
private fun OAuthAppConfigCard(
    provider: DriveConnectProviderDto,
    state: AddDriveUiState,
    vm: AddDriveViewModel,
    onPickGoogleJson: () -> Unit
) {
    val oauthApp = state.currentOAuthApp
    val readyLabel = when {
        oauthApp?.configured == true -> "已配置自建应用（${oauthApp.clientIdMask.ifBlank { "已加密" }}）"
        oauthApp?.builtIn == true -> "已启用内置 OAuth 通道"
        else -> "未配置自建 OAuth 应用"
    }

    Card(
        shape = RoundedCornerShape(16.dp),
        colors = CardDefaults.cardColors(containerColor = MaterialTheme.colorScheme.surfaceContainerLow)
    ) {
        Column(modifier = Modifier.padding(14.dp)) {
            Row(
                modifier = Modifier
                    .fillMaxWidth()
                    .clickable { vm.toggleOAuthEditor() },
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.SpaceBetween
            ) {
                Row(verticalAlignment = Alignment.CenterVertically, modifier = Modifier.weight(1f)) {
                    Icon(
                        imageVector = if (oauthApp?.configured == true || oauthApp?.builtIn == true) {
                            Icons.Outlined.CheckCircle
                        } else {
                            Icons.Outlined.Key
                        },
                        contentDescription = null,
                        tint = if (oauthApp?.configured == true || oauthApp?.builtIn == true) {
                            MaterialTheme.colorScheme.primary
                        } else {
                            MaterialTheme.colorScheme.onSurfaceVariant
                        },
                        modifier = Modifier.size(18.dp)
                    )
                    Spacer(modifier = Modifier.width(8.dp))
                    Text(readyLabel, style = MaterialTheme.typography.labelLarge)
                }
                Icon(
                    imageVector = if (state.showOAuthEditor) Icons.Outlined.ExpandLess else Icons.Outlined.ExpandMore,
                    contentDescription = null
                )
            }

            AnimatedVisibility(visible = state.showOAuthEditor) {
                Column(
                    modifier = Modifier.padding(top = 12.dp),
                    verticalArrangement = Arrangement.spacedBy(10.dp)
                ) {
                    if (provider.driver == "GoogleDrive") {
                        OutlinedButton(
                            onClick = onPickGoogleJson,
                            modifier = Modifier.fillMaxWidth()
                        ) {
                            Icon(Icons.Outlined.UploadFile, contentDescription = null, modifier = Modifier.size(18.dp))
                            Spacer(modifier = Modifier.width(6.dp))
                            Text("导入 Google client_secret_*.json")
                        }
                    }
                    OutlinedTextField(
                        value = state.oauthClientId,
                        onValueChange = { v -> vm.updateForm { it.copy(oauthClientId = v) } },
                        label = { Text("Client ID") },
                        singleLine = true,
                        modifier = Modifier.fillMaxWidth()
                    )
                    OutlinedTextField(
                        value = state.oauthClientSecret,
                        onValueChange = { v -> vm.updateForm { it.copy(oauthClientSecret = v) } },
                        label = { Text("Client Secret") },
                        singleLine = true,
                        visualTransformation = PasswordVisualTransformation(),
                        modifier = Modifier.fillMaxWidth()
                    )
                    Row(horizontalArrangement = Arrangement.spacedBy(10.dp)) {
                        Button(
                            onClick = { vm.saveOAuthAppConfig() },
                            enabled = !state.isSavingOAuth,
                            modifier = Modifier.weight(1f)
                        ) {
                            if (state.isSavingOAuth) {
                                CircularProgressIndicator(modifier = Modifier.size(16.dp), strokeWidth = 2.dp)
                            } else {
                                Text("加密保存")
                            }
                        }
                        if (oauthApp?.configured == true) {
                            OutlinedButton(
                                onClick = { vm.deleteOAuthAppConfig() },
                                enabled = !state.isSavingOAuth
                            ) {
                                Icon(Icons.Outlined.DeleteOutline, contentDescription = null, modifier = Modifier.size(18.dp))
                                Spacer(modifier = Modifier.width(4.dp))
                                Text("移除")
                            }
                        }
                    }
                }
            }
        }
    }
}

@Composable
private fun InAppWebViewSection(
    state: AddDriveUiState,
    vm: AddDriveViewModel
) {
    Card(
        shape = RoundedCornerShape(18.dp),
        colors = CardDefaults.cardColors(containerColor = MaterialTheme.colorScheme.surface)
    ) {
        Column(
            modifier = Modifier
                .fillMaxWidth()
                .padding(16.dp),
            verticalArrangement = Arrangement.spacedBy(12.dp)
        ) {
            Text(
                text = "将打开电脑版官方登录页（防跳转下载页），支持手机号免密短信验证码或账号登录，完成后自动捕获并安全返回；如未自动返回可点右上角「我已登录」。",
                style = MaterialTheme.typography.bodySmall,
                color = MaterialTheme.colorScheme.onSurfaceVariant
            )
            val sess = state.session
            if (sess != null && sess.message.isNotBlank()) {
                Surface(
                    shape = RoundedCornerShape(10.dp),
                    color = MaterialTheme.colorScheme.secondaryContainer
                ) {
                    Row(
                        modifier = Modifier
                            .fillMaxWidth()
                            .padding(horizontal = 12.dp, vertical = 8.dp),
                        verticalAlignment = Alignment.CenterVertically
                    ) {
                        if (sess.state == "waiting" || sess.state == "scanned") {
                            CircularProgressIndicator(modifier = Modifier.size(16.dp), strokeWidth = 2.dp)
                            Spacer(modifier = Modifier.width(8.dp))
                        }
                        Text(sess.message, style = MaterialTheme.typography.bodySmall)
                    }
                }
            }
            Button(
                onClick = { vm.requestOpenCurrentWebView() },
                enabled = !state.isBusy && !state.needsOAuthBeforeConnect,
                modifier = Modifier.fillMaxWidth()
            ) {
                if (state.isBusy) {
                    CircularProgressIndicator(
                        color = MaterialTheme.colorScheme.onPrimary,
                        modifier = Modifier.size(18.dp),
                        strokeWidth = 2.dp
                    )
                    Spacer(modifier = Modifier.width(8.dp))
                }
                Text("打开官方登录页")
            }
            TextButton(
                onClick = { vm.startInteractiveFlow(forceRelaunchWebView = true) },
                enabled = !state.isBusy && !state.needsOAuthBeforeConnect,
                modifier = Modifier.align(Alignment.End)
            ) {
                Icon(Icons.Outlined.Refresh, contentDescription = null, modifier = Modifier.size(16.dp))
                Spacer(modifier = Modifier.width(4.dp))
                Text("重建登录会话")
            }
        }
    }
}

@Composable
private fun QrLoginSection(
    provider: DriveConnectProviderDto,
    state: AddDriveUiState,
    onRefresh: () -> Unit,
    onSaveQr: (String) -> Unit,
    onLaunchOfficialApp: () -> Unit,
    onSaveQrAndOpenApp: (String) -> Unit
) {
    val sess = state.session
    val qrBitmap = remember(sess?.qrDataUrl) {
        val raw = sess?.qrDataUrl.orEmpty()
        if (raw.isBlank()) {
            null
        } else {
            AndroidAuthBridge.decodeBase64ImageBytes(raw)?.let { bytes ->
                runCatching { BitmapFactory.decodeByteArray(bytes, 0, bytes.size)?.asImageBitmap() }.getOrNull()
            }
        }
    }

    Card(
        shape = RoundedCornerShape(18.dp),
        colors = CardDefaults.cardColors(containerColor = MaterialTheme.colorScheme.surface)
    ) {
        Column(
            modifier = Modifier
                .fillMaxWidth()
                .padding(16.dp),
            horizontalAlignment = Alignment.CenterHorizontally,
            verticalArrangement = Arrangement.spacedBy(12.dp)
        ) {
            if (state.isBusy && qrBitmap == null) {
                CircularProgressIndicator(modifier = Modifier.padding(vertical = 32.dp))
                Text("正在生成官方登录二维码...", style = MaterialTheme.typography.bodyMedium)
            } else if (qrBitmap != null) {
                // 恒定纯白底衬保证深色模式下扫码识别率
                Surface(
                    color = Color.White,
                    shape = RoundedCornerShape(16.dp),
                    shadowElevation = 2.dp
                ) {
                    Image(
                        bitmap = qrBitmap,
                        contentDescription = "${provider.name} 登录二维码",
                        contentScale = ContentScale.Fit,
                        modifier = Modifier
                            .padding(14.dp)
                            .size(216.dp)
                    )
                }
            } else {
                Text(
                    text = sess?.message?.ifBlank { "尚未生成二维码，请点击下方按钮重试" }
                        ?: "点击下方按钮生成二维码",
                    style = MaterialTheme.typography.bodyMedium,
                    color = MaterialTheme.colorScheme.onSurfaceVariant
                )
            }

            if (sess != null && sess.message.isNotBlank()) {
                Text(
                    text = sess.message,
                    style = MaterialTheme.typography.bodySmall,
                    color = if (sess.state == "expired" || sess.state == "error") {
                        MaterialTheme.colorScheme.error
                    } else {
                        MaterialTheme.colorScheme.onSurfaceVariant
                    }
                )
            }

            if (!sess?.qrDataUrl.isNullOrBlank()) {
                val canOpenApp = supportsCloudAppLaunch(provider.driver)
                if (canOpenApp) {
                    Button(
                        onClick = { onSaveQrAndOpenApp(sess!!.qrDataUrl) },
                        modifier = Modifier.fillMaxWidth()
                    ) {
                        Icon(Icons.AutoMirrored.Outlined.OpenInNew, contentDescription = null, modifier = Modifier.size(18.dp))
                        Spacer(modifier = Modifier.width(6.dp))
                        Text("一键存图并打开 ${provider.name} App")
                    }
                    Row(
                        modifier = Modifier.fillMaxWidth(),
                        horizontalArrangement = Arrangement.spacedBy(10.dp)
                    ) {
                        OutlinedButton(
                            onClick = { onSaveQr(sess!!.qrDataUrl) },
                            modifier = Modifier.weight(1f)
                        ) {
                            Icon(Icons.Outlined.Download, contentDescription = null, modifier = Modifier.size(16.dp))
                            Spacer(modifier = Modifier.width(4.dp))
                            Text("仅存相册")
                        }
                        OutlinedButton(
                            onClick = onLaunchOfficialApp,
                            modifier = Modifier.weight(1f)
                        ) {
                            Text("直接打开 App")
                        }
                    }
                } else {
                    Button(
                        onClick = { onSaveQr(sess!!.qrDataUrl) },
                        modifier = Modifier.fillMaxWidth()
                    ) {
                        Icon(Icons.Outlined.Download, contentDescription = null, modifier = Modifier.size(18.dp))
                        Spacer(modifier = Modifier.width(6.dp))
                        Text("保存二维码到相册")
                    }
                }
            }

            TextButton(onClick = onRefresh, enabled = !state.isBusy) {
                Icon(Icons.Outlined.Refresh, contentDescription = null, modifier = Modifier.size(16.dp))
                Spacer(modifier = Modifier.width(4.dp))
                Text("刷新二维码")
            }
        }
    }
}

@Composable
private fun OAuthBrowserSection(
    provider: DriveConnectProviderDto,
    state: AddDriveUiState,
    vm: AddDriveViewModel,
    onCopyUrl: (String) -> Unit,
    onOpenExternalAuth: (String) -> Unit
) {
    val sess = state.session
    Card(
        shape = RoundedCornerShape(18.dp),
        colors = CardDefaults.cardColors(containerColor = MaterialTheme.colorScheme.surface)
    ) {
        Column(
            modifier = Modifier
                .fillMaxWidth()
                .padding(16.dp),
            verticalArrangement = Arrangement.spacedBy(12.dp)
        ) {
            if (provider.driver == "Onedrive") {
                val options = listOf("global" to "国际版", "cn" to "世纪互联")
                SingleChoiceSegmentedButtonRow(modifier = Modifier.fillMaxWidth()) {
                    options.forEachIndexed { idx, (key, label) ->
                        SegmentedButton(
                            shape = SegmentedButtonDefaults.itemShape(idx, options.size),
                            selected = state.oneDriveRegion == key,
                            onClick = { vm.onOneDriveRegionChanged(key) }
                        ) {
                            Text(label)
                        }
                    }
                }
            }

            if (sess != null && sess.message.isNotBlank()) {
                Surface(
                    shape = RoundedCornerShape(10.dp),
                    color = MaterialTheme.colorScheme.secondaryContainer
                ) {
                    Row(
                        modifier = Modifier
                            .fillMaxWidth()
                            .padding(horizontal = 12.dp, vertical = 8.dp),
                        verticalAlignment = Alignment.CenterVertically
                    ) {
                        if (sess.state == "waiting") {
                            CircularProgressIndicator(modifier = Modifier.size(16.dp), strokeWidth = 2.dp)
                            Spacer(modifier = Modifier.width(8.dp))
                        }
                        Text(sess.message, style = MaterialTheme.typography.bodySmall)
                    }
                }
            }

            Button(
                onClick = {
                    val url = sess?.authUrl.orEmpty()
                    if (url.isNotBlank() && sess?.state != "error" && sess?.state != "expired") {
                        onOpenExternalAuth(url)
                    } else {
                        vm.startInteractiveFlow()
                    }
                },
                enabled = !state.isBusy && !state.needsOAuthBeforeConnect,
                modifier = Modifier.fillMaxWidth()
            ) {
                Icon(Icons.AutoMirrored.Outlined.OpenInNew, contentDescription = null, modifier = Modifier.size(18.dp))
                Spacer(modifier = Modifier.width(6.dp))
                Text(if (sess?.authUrl.isNullOrBlank()) "生成并打开授权页" else "使用系统浏览器一键授权")
            }

            if (!sess?.authUrl.isNullOrBlank()) {
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.spacedBy(10.dp)
                ) {
                    OutlinedButton(
                        onClick = { onCopyUrl(sess!!.authUrl) },
                        modifier = Modifier.weight(1f)
                    ) {
                        Icon(Icons.Outlined.ContentCopy, contentDescription = null, modifier = Modifier.size(16.dp))
                        Spacer(modifier = Modifier.width(6.dp))
                        Text("复制链接")
                    }
                    OutlinedButton(
                        onClick = { vm.startInteractiveFlow() },
                        enabled = !state.isBusy
                    ) {
                        Icon(Icons.Outlined.Refresh, contentDescription = null, modifier = Modifier.size(16.dp))
                        Spacer(modifier = Modifier.width(4.dp))
                        Text("重新生成")
                    }
                }
            }

            TextButton(onClick = { vm.toggleOAuthFallbackBox() }) {
                Text(if (state.showOAuthFallbackBox) "收起手动回调粘贴" else "未自动跳回？手动粘贴回调链接")
            }
            AnimatedVisibility(visible = state.showOAuthFallbackBox) {
                Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                    OutlinedTextField(
                        value = state.pastedCallback,
                        onValueChange = { v -> vm.updateForm { it.copy(pastedCallback = v) } },
                        label = { Text("完整回调 URL") },
                        minLines = 2,
                        maxLines = 4,
                        modifier = Modifier.fillMaxWidth()
                    )
                    Button(
                        onClick = { vm.submitOAuthPastedCallback() },
                        enabled = !state.isBusy && !sess?.connectId.isNullOrBlank(),
                        modifier = Modifier.fillMaxWidth()
                    ) {
                        Text("校验回调并绑定")
                    }
                }
            }
        }
    }
}

@Composable
private fun SmsLoginSection(
    provider: DriveConnectProviderDto,
    state: AddDriveUiState,
    vm: AddDriveViewModel
) {
    var pwdVisible by remember { mutableStateOf(false) }
    val needSms = state.session?.state == "need_sms"
    val altMethods = remember(provider) { allMethodsForProvider(provider).map { it.method } }
    val altTarget = when {
        "android_webview_login" in altMethods -> "android_webview_login" to "忘记密码？改用官方网页免密登录"
        "native_qr" in altMethods -> "native_qr" to "忘记密码？改用官方二维码扫码登录"
        else -> null
    }

    Card(
        shape = RoundedCornerShape(18.dp),
        colors = CardDefaults.cardColors(containerColor = MaterialTheme.colorScheme.surface)
    ) {
        Column(
            modifier = Modifier
                .fillMaxWidth()
                .padding(16.dp),
            verticalArrangement = Arrangement.spacedBy(12.dp)
        ) {
            Surface(
                shape = RoundedCornerShape(10.dp),
                color = MaterialTheme.colorScheme.tertiaryContainer
            ) {
                Text(
                    text = "提示：此通道由网盘官方要求同时验证手机号与账号登录密码（若触发新设备风控再收短信验证码）。",
                    style = MaterialTheme.typography.bodySmall,
                    color = MaterialTheme.colorScheme.onTertiaryContainer,
                    modifier = Modifier.padding(horizontal = 12.dp, vertical = 8.dp)
                )
            }
            OutlinedTextField(
                value = state.phoneOrUser,
                onValueChange = { v -> vm.updateForm { it.copy(phoneOrUser = v) } },
                label = { Text("手机号") },
                singleLine = true,
                keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Phone),
                modifier = Modifier.fillMaxWidth()
            )
            OutlinedTextField(
                value = state.password,
                onValueChange = { v -> vm.updateForm { it.copy(password = v) } },
                label = { Text("登录密码") },
                singleLine = true,
                visualTransformation = if (pwdVisible) VisualTransformation.None else PasswordVisualTransformation(),
                trailingIcon = {
                    IconButton(onClick = { pwdVisible = !pwdVisible }) {
                        Icon(
                            if (pwdVisible) Icons.Outlined.VisibilityOff else Icons.Outlined.Visibility,
                            contentDescription = "切换密码可见"
                        )
                    }
                },
                modifier = Modifier.fillMaxWidth()
            )
            if (needSms) {
                OutlinedTextField(
                    value = state.smsCode,
                    onValueChange = { v -> vm.updateForm { it.copy(smsCode = v) } },
                    label = { Text("短信验证码") },
                    singleLine = true,
                    keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Number),
                    modifier = Modifier.fillMaxWidth()
                )
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.spacedBy(10.dp)
                ) {
                    OutlinedButton(
                        onClick = { vm.submitSmsStart() },
                        enabled = !state.isBusy
                    ) {
                        Text("重发")
                    }
                    Button(
                        onClick = { vm.submitSmsVerify() },
                        enabled = !state.isBusy,
                        modifier = Modifier.weight(1f)
                    ) {
                        Text("验证并绑定")
                    }
                }
            } else {
                Button(
                    onClick = { vm.submitSmsStart() },
                    enabled = !state.isBusy,
                    modifier = Modifier.fillMaxWidth()
                ) {
                    if (state.isBusy) {
                        CircularProgressIndicator(
                            color = MaterialTheme.colorScheme.onPrimary,
                            modifier = Modifier.size(18.dp),
                            strokeWidth = 2.dp
                        )
                        Spacer(modifier = Modifier.width(8.dp))
                    }
                    Text("获取短信验证码")
                }
            }
            if (altTarget != null) {
                TextButton(
                    onClick = { vm.switchMethod(altTarget.first) },
                    modifier = Modifier.align(Alignment.CenterHorizontally)
                ) {
                    Text(altTarget.second)
                }
            }
        }
    }
}

@Composable
private fun PasswordLoginSection(
    provider: DriveConnectProviderDto,
    state: AddDriveUiState,
    vm: AddDriveViewModel
) {
    var pwdVisible by remember { mutableStateOf(false) }

    Card(
        shape = RoundedCornerShape(18.dp),
        colors = CardDefaults.cardColors(containerColor = MaterialTheme.colorScheme.surface)
    ) {
        Column(
            modifier = Modifier
                .fillMaxWidth()
                .padding(16.dp),
            verticalArrangement = Arrangement.spacedBy(12.dp)
        ) {
            if (provider.driver == "PikPak") {
                val plats = listOf("android" to "Android", "web" to "Web", "pc" to "PC")
                SingleChoiceSegmentedButtonRow(modifier = Modifier.fillMaxWidth()) {
                    plats.forEachIndexed { idx, (key, label) ->
                        SegmentedButton(
                            shape = SegmentedButtonDefaults.itemShape(idx, plats.size),
                            selected = state.pikPakPlatform == key,
                            onClick = { vm.updateForm { it.copy(pikPakPlatform = key) } }
                        ) {
                            Text(label)
                        }
                    }
                }
            }
            OutlinedTextField(
                value = state.phoneOrUser,
                onValueChange = { v -> vm.updateForm { it.copy(phoneOrUser = v) } },
                label = { Text("账号 / 手机号 / 邮箱") },
                singleLine = true,
                modifier = Modifier.fillMaxWidth()
            )
            OutlinedTextField(
                value = state.password,
                onValueChange = { v -> vm.updateForm { it.copy(password = v) } },
                label = { Text("登录密码") },
                singleLine = true,
                visualTransformation = if (pwdVisible) VisualTransformation.None else PasswordVisualTransformation(),
                trailingIcon = {
                    IconButton(onClick = { pwdVisible = !pwdVisible }) {
                        Icon(
                            if (pwdVisible) Icons.Outlined.VisibilityOff else Icons.Outlined.Visibility,
                            contentDescription = "切换密码可见"
                        )
                    }
                },
                modifier = Modifier.fillMaxWidth()
            )
            Button(
                onClick = { vm.submitPasswordLogin() },
                enabled = !state.isBusy,
                modifier = Modifier.fillMaxWidth()
            ) {
                if (state.isBusy) {
                    CircularProgressIndicator(
                        color = MaterialTheme.colorScheme.onPrimary,
                        modifier = Modifier.size(18.dp),
                        strokeWidth = 2.dp
                    )
                    Spacer(modifier = Modifier.width(8.dp))
                }
                Text("登录并挂载")
            }
        }
    }
}

@Composable
private fun S3ConfigSection(
    state: AddDriveUiState,
    vm: AddDriveViewModel
) {
    Card(
        shape = RoundedCornerShape(18.dp),
        colors = CardDefaults.cardColors(containerColor = MaterialTheme.colorScheme.surface)
    ) {
        Column(
            modifier = Modifier
                .fillMaxWidth()
                .padding(16.dp),
            verticalArrangement = Arrangement.spacedBy(10.dp)
        ) {
            OutlinedTextField(
                value = state.s3Endpoint,
                onValueChange = { v -> vm.updateForm { it.copy(s3Endpoint = v) } },
                label = { Text("Endpoint（如 https://xxx.r2.cloudflarestorage.com）") },
                singleLine = true,
                modifier = Modifier.fillMaxWidth()
            )
            OutlinedTextField(
                value = state.s3Bucket,
                onValueChange = { v -> vm.updateForm { it.copy(s3Bucket = v) } },
                label = { Text("Bucket 名称") },
                singleLine = true,
                modifier = Modifier.fillMaxWidth()
            )
            OutlinedTextField(
                value = state.s3Region,
                onValueChange = { v -> vm.updateForm { it.copy(s3Region = v) } },
                label = { Text("Region") },
                singleLine = true,
                modifier = Modifier.fillMaxWidth()
            )
            OutlinedTextField(
                value = state.s3AccessKeyId,
                onValueChange = { v -> vm.updateForm { it.copy(s3AccessKeyId = v) } },
                label = { Text("AccessKey ID") },
                singleLine = true,
                modifier = Modifier.fillMaxWidth()
            )
            OutlinedTextField(
                value = state.s3SecretAccessKey,
                onValueChange = { v -> vm.updateForm { it.copy(s3SecretAccessKey = v) } },
                label = { Text("SecretAccessKey") },
                singleLine = true,
                visualTransformation = PasswordVisualTransformation(),
                modifier = Modifier.fillMaxWidth()
            )
            OutlinedTextField(
                value = state.s3SessionToken,
                onValueChange = { v -> vm.updateForm { it.copy(s3SessionToken = v) } },
                label = { Text("Session Token（可选）") },
                singleLine = true,
                modifier = Modifier.fillMaxWidth()
            )
            OutlinedTextField(
                value = state.s3CustomHost,
                onValueChange = { v -> vm.updateForm { it.copy(s3CustomHost = v) } },
                label = { Text("自定义域名 / CDN Host（可选）") },
                singleLine = true,
                modifier = Modifier.fillMaxWidth()
            )
            Row(
                modifier = Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.SpaceBetween
            ) {
                Text("Force Path Style（MinIO 常开）", style = MaterialTheme.typography.bodyMedium)
                Switch(
                    checked = state.s3ForcePathStyle,
                    onCheckedChange = { c -> vm.updateForm { it.copy(s3ForcePathStyle = c) } }
                )
            }
            val listVersions = listOf("v2" to "ListV2", "v1" to "ListV1")
            SingleChoiceSegmentedButtonRow(modifier = Modifier.fillMaxWidth()) {
                listVersions.forEachIndexed { idx, (key, label) ->
                    SegmentedButton(
                        shape = SegmentedButtonDefaults.itemShape(idx, listVersions.size),
                        selected = state.s3ListVersion == key,
                        onClick = { vm.updateForm { it.copy(s3ListVersion = key) } }
                    ) {
                        Text(label)
                    }
                }
            }
            Button(
                onClick = { vm.submitS3Config() },
                enabled = !state.isBusy,
                modifier = Modifier.fillMaxWidth()
            ) {
                Text("加密保存并挂载")
            }
        }
    }
}

@Composable
private fun OneDriveTokenSection(
    state: AddDriveUiState,
    vm: AddDriveViewModel
) {
    Card(
        shape = RoundedCornerShape(18.dp),
        colors = CardDefaults.cardColors(containerColor = MaterialTheme.colorScheme.surface)
    ) {
        Column(
            modifier = Modifier
                .fillMaxWidth()
                .padding(16.dp),
            verticalArrangement = Arrangement.spacedBy(10.dp)
        ) {
            val regions = listOf("global" to "国际版", "cn" to "世纪互联")
            SingleChoiceSegmentedButtonRow(modifier = Modifier.fillMaxWidth()) {
                regions.forEachIndexed { idx, (key, label) ->
                    SegmentedButton(
                        shape = SegmentedButtonDefaults.itemShape(idx, regions.size),
                        selected = state.oneDriveRegion == key,
                        onClick = { vm.updateForm { it.copy(oneDriveRegion = key) } }
                    ) {
                        Text(label)
                    }
                }
            }
            OutlinedTextField(
                value = state.odClientId,
                onValueChange = { v -> vm.updateForm { it.copy(odClientId = v) } },
                label = { Text("Client ID") },
                singleLine = true,
                modifier = Modifier.fillMaxWidth()
            )
            OutlinedTextField(
                value = state.odClientSecret,
                onValueChange = { v -> vm.updateForm { it.copy(odClientSecret = v) } },
                label = { Text("Client Secret") },
                singleLine = true,
                visualTransformation = PasswordVisualTransformation(),
                modifier = Modifier.fillMaxWidth()
            )
            OutlinedTextField(
                value = state.odRefreshToken,
                onValueChange = { v -> vm.updateForm { it.copy(odRefreshToken = v) } },
                label = { Text("Refresh Token") },
                minLines = 2,
                maxLines = 4,
                modifier = Modifier.fillMaxWidth()
            )
            OutlinedTextField(
                value = state.odRedirectUri,
                onValueChange = { v -> vm.updateForm { it.copy(odRedirectUri = v) } },
                label = { Text("Redirect URI") },
                singleLine = true,
                modifier = Modifier.fillMaxWidth()
            )
            Row(
                modifier = Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.SpaceBetween
            ) {
                Text("挂载 SharePoint 站点", style = MaterialTheme.typography.bodyMedium)
                Switch(
                    checked = state.odIsSharepoint,
                    onCheckedChange = { c -> vm.updateForm { it.copy(odIsSharepoint = c) } }
                )
            }
            if (state.odIsSharepoint) {
                OutlinedTextField(
                    value = state.odSiteId,
                    onValueChange = { v -> vm.updateForm { it.copy(odSiteId = v) } },
                    label = { Text("SharePoint Site ID") },
                    singleLine = true,
                    modifier = Modifier.fillMaxWidth()
                )
            }
            Button(
                onClick = { vm.submitOneDriveToken() },
                enabled = !state.isBusy,
                modifier = Modifier.fillMaxWidth()
            ) {
                Text("接入 OneDrive")
            }
        }
    }
}

@Composable
private fun WebDavConfigSection(
    state: AddDriveUiState,
    vm: AddDriveViewModel
) {
    var pwdVisible by remember { mutableStateOf(false) }

    Card(
        shape = RoundedCornerShape(18.dp),
        colors = CardDefaults.cardColors(containerColor = MaterialTheme.colorScheme.surface)
    ) {
        Column(
            modifier = Modifier
                .fillMaxWidth()
                .padding(16.dp),
            verticalArrangement = Arrangement.spacedBy(10.dp)
        ) {
            Text(
                text = "安全策略：公网地址必须使用 HTTPS；仅私网 IP、Tailscale（100.64/10）、回环与 .local 支持 HTTP。禁止在 URL 内嵌账号密码，TLS 证书校验已强制开启。",
                style = MaterialTheme.typography.bodySmall,
                color = MaterialTheme.colorScheme.onSurfaceVariant
            )
            OutlinedTextField(
                value = state.webDavAddress,
                onValueChange = { v -> vm.updateForm { it.copy(webDavAddress = v) } },
                label = { Text("WebDAV 服务地址") },
                placeholder = { Text("https://nas.example.com/dav") },
                singleLine = true,
                modifier = Modifier.fillMaxWidth()
            )
            OutlinedTextField(
                value = state.webDavUsername,
                onValueChange = { v -> vm.updateForm { it.copy(webDavUsername = v) } },
                label = { Text("用户名") },
                singleLine = true,
                modifier = Modifier.fillMaxWidth()
            )
            OutlinedTextField(
                value = state.webDavPassword,
                onValueChange = { v -> vm.updateForm { it.copy(webDavPassword = v) } },
                label = { Text("密码") },
                singleLine = true,
                visualTransformation = if (pwdVisible) VisualTransformation.None else PasswordVisualTransformation(),
                trailingIcon = {
                    IconButton(onClick = { pwdVisible = !pwdVisible }) {
                        Icon(
                            if (pwdVisible) Icons.Outlined.VisibilityOff else Icons.Outlined.Visibility,
                            contentDescription = "切换密码可见"
                        )
                    }
                },
                modifier = Modifier.fillMaxWidth()
            )
            val vendors = listOf("other" to "标准 WebDAV", "sharepoint" to "SharePoint")
            SingleChoiceSegmentedButtonRow(modifier = Modifier.fillMaxWidth()) {
                vendors.forEachIndexed { idx, (key, label) ->
                    SegmentedButton(
                        shape = SegmentedButtonDefaults.itemShape(idx, vendors.size),
                        selected = state.webDavVendor == key,
                        onClick = { vm.updateForm { it.copy(webDavVendor = key) } }
                    ) {
                        Text(label)
                    }
                }
            }
            Button(
                onClick = { vm.submitWebDavConfig() },
                enabled = !state.isBusy,
                modifier = Modifier.fillMaxWidth()
            ) {
                if (state.isBusy) {
                    CircularProgressIndicator(
                        color = MaterialTheme.colorScheme.onPrimary,
                        modifier = Modifier.size(18.dp),
                        strokeWidth = 2.dp
                    )
                    Spacer(modifier = Modifier.width(8.dp))
                }
                Text("连接并挂载 WebDAV")
            }
        }
    }
}

@Composable
private fun ManualTokenSection(
    state: AddDriveUiState,
    vm: AddDriveViewModel
) {
    Card(
        shape = RoundedCornerShape(18.dp),
        colors = CardDefaults.cardColors(containerColor = MaterialTheme.colorScheme.surface)
    ) {
        Column(
            modifier = Modifier
                .fillMaxWidth()
                .padding(16.dp),
            verticalArrangement = Arrangement.spacedBy(10.dp)
        ) {
            Text(
                text = "支持直接粘贴纯 Token / Cookie 字符串，或粘贴 {...} 结构化 JSON 配置。",
                style = MaterialTheme.typography.bodySmall,
                color = MaterialTheme.colorScheme.onSurfaceVariant
            )
            OutlinedTextField(
                value = state.manualPayload,
                onValueChange = { v -> vm.updateForm { it.copy(manualPayload = v) } },
                label = { Text("Token / Cookie / JSON") },
                minLines = 3,
                maxLines = 8,
                modifier = Modifier.fillMaxWidth()
            )
            Button(
                onClick = { vm.submitManualToken() },
                enabled = !state.isBusy,
                modifier = Modifier.fillMaxWidth()
            ) {
                Text("导入凭据并挂载")
            }
        }
    }
}

@Composable
private fun AdvancedOptionsCard(
    provider: DriveConnectProviderDto,
    state: AddDriveUiState,
    vm: AddDriveViewModel
) {
    Card(
        shape = RoundedCornerShape(16.dp),
        colors = CardDefaults.cardColors(containerColor = MaterialTheme.colorScheme.surfaceContainerLow)
    ) {
        Column(modifier = Modifier.padding(14.dp)) {
            Row(
                modifier = Modifier
                    .fillMaxWidth()
                    .clickable { vm.toggleOptionalConfig() },
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.SpaceBetween
            ) {
                Text("高级与挂载选项（可选）", style = MaterialTheme.typography.titleSmall)
                Icon(
                    imageVector = if (state.showOptionalConfig) Icons.Outlined.ExpandLess else Icons.Outlined.ExpandMore,
                    contentDescription = null
                )
            }
            AnimatedVisibility(visible = state.showOptionalConfig) {
                Column(
                    modifier = Modifier.padding(top = 12.dp),
                    verticalArrangement = Arrangement.spacedBy(10.dp)
                ) {
                    OutlinedTextField(
                        value = state.label,
                        onValueChange = { v -> vm.updateForm { it.copy(label = v) } },
                        label = { Text("自定义显示名称") },
                        singleLine = true,
                        modifier = Modifier.fillMaxWidth()
                    )
                    if (provider.supportsRootDir) {
                        Row(
                            modifier = Modifier.fillMaxWidth(),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(8.dp)
                        ) {
                            OutlinedTextField(
                                value = state.rootDir,
                                onValueChange = { v ->
                                    vm.updateForm { it.copy(rootDir = v, dirCheckHint = "", dirCheckValid = null) }
                                },
                                label = { Text("预设挂载根目录") },
                                singleLine = true,
                                modifier = Modifier.weight(1f)
                            )
                            OutlinedButton(onClick = { vm.validatePresetDirectory() }) {
                                Text("校验")
                            }
                        }
                        if (state.dirCheckHint.isNotBlank()) {
                            Text(
                                text = state.dirCheckHint,
                                style = MaterialTheme.typography.labelSmall,
                                color = if (state.dirCheckValid == false) {
                                    MaterialTheme.colorScheme.error
                                } else {
                                    MaterialTheme.colorScheme.onSurfaceVariant
                                }
                            )
                        }
                    }
                    if (provider.needsProxy) {
                        HorizontalDivider()
                        Row(
                            modifier = Modifier.fillMaxWidth(),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.SpaceBetween
                        ) {
                            Text("启用独立代理通道", style = MaterialTheme.typography.bodyMedium)
                            Switch(
                                checked = state.useProxy,
                                onCheckedChange = { vm.onUseProxyChanged(it) }
                            )
                        }
                        if (state.useProxy) {
                            OutlinedTextField(
                                value = state.proxy,
                                onValueChange = { v -> vm.updateForm { it.copy(proxy = v) } },
                                label = { Text("代理地址（如 http://127.0.0.1:7890）") },
                                singleLine = true,
                                modifier = Modifier.fillMaxWidth()
                            )
                            OutlinedButton(
                                onClick = { vm.detectLocalProxy() },
                                enabled = !state.isDetectingProxy
                            ) {
                                Text(if (state.isDetectingProxy) "探测中..." else "自动探测本机代理")
                            }
                        }
                    }
                    if (provider.supportsBackupDriver) {
                        HorizontalDivider()
                        Row(
                            modifier = Modifier.fillMaxWidth(),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.SpaceBetween
                        ) {
                            Text("开启双线路自动容灾备份", style = MaterialTheme.typography.bodyMedium)
                            Switch(
                                checked = state.enableBackup,
                                onCheckedChange = { c -> vm.updateForm { it.copy(enableBackup = c) } }
                            )
                        }
                    }
                }
            }
        }
    }
}
