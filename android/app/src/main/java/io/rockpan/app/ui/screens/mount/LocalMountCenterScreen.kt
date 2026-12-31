package io.rockpan.app.ui.screens.mount

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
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
import androidx.compose.material.icons.outlined.CleaningServices
import androidx.compose.material.icons.outlined.ContentCopy
import androidx.compose.material.icons.outlined.DriveFileRenameOutline
import androidx.compose.material.icons.outlined.FolderOpen
import androidx.compose.material.icons.outlined.Lock
import androidx.compose.material.icons.outlined.LockOpen
import androidx.compose.material.icons.outlined.Refresh
import androidx.compose.material.icons.outlined.Storage
import androidx.compose.material.icons.outlined.Visibility
import androidx.compose.material.icons.outlined.VisibilityOff
import androidx.compose.material.icons.outlined.WarningAmber
import androidx.compose.material.icons.outlined.WifiTethering
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.AssistChip
import androidx.compose.material3.Button
import androidx.compose.material3.Card
import androidx.compose.material3.CardDefaults
import androidx.compose.material3.Checkbox
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.FilterChip
import androidx.compose.material3.HorizontalDivider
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
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalClipboardManager
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.AnnotatedString
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.lifecycle.viewmodel.compose.viewModel
import io.rockpan.app.data.api.RockPanApiClient
import io.rockpan.app.data.mount.AndroidFuseMountHelpers
import io.rockpan.app.data.model.LocalMountConfigRequest
import io.rockpan.app.data.model.LocalMountDriveItemDto
import io.rockpan.app.ui.theme.TabularNumberStyle
import io.rockpan.app.utils.formatByteSize

@OptIn(ExperimentalLayoutApi::class)
@Composable
fun LocalMountCenterScreen(
    apiClient: RockPanApiClient,
    onBack: () -> Unit,
    onOpenSystemFiles: () -> Unit,
    onVaultLocked: () -> Unit,
    onDrivesMutated: () -> Unit,
    onFeedback: (String) -> Unit,
    showBackButton: Boolean = true,
    modifier: Modifier = Modifier
) {
    val context = LocalContext.current
    val clipboard = LocalClipboardManager.current
    val vm: LocalMountCenterViewModel = viewModel(
        factory = LocalMountCenterViewModel.factory(
            context = context,
            apiClient = apiClient,
            onVaultLocked = onVaultLocked,
            onDrivesMutated = onDrivesMutated
        )
    )
    val state by vm.state.collectAsState()
    val status = state.status
    val fuse = state.fuseState

    var portInput by remember(status.webdav.port) { mutableStateOf(status.webdav.port.toString()) }
    var rootDirInput by remember(status.fuse.rootDir) { mutableStateOf(status.fuse.rootDir) }
    val initialLanPort = when {
        status.lan.active && status.lan.port > 0 -> status.lan.port
        status.lan.port > 0 && status.lan.port != status.webdav.port -> status.lan.port
        status.webdav.port == 8731 -> 8732
        else -> 8731
    }
    var lanPortInput by remember(status.lan.active, status.lan.port, status.webdav.port) {
        mutableStateOf(initialLanPort.toString())
    }
    var selectedLanIp by remember(status.lan.bindIp, status.lan.candidateIps) {
        mutableStateOf(status.lan.bindIp.ifBlank { status.lan.candidateIps.firstOrNull().orEmpty() })
    }
    var renamingDrive by remember { mutableStateOf<LocalMountDriveItemDto?>(null) }

    LaunchedEffect(state.feedbackMessage) {
        val msg = state.feedbackMessage ?: return@LaunchedEffect
        onFeedback(msg)
        vm.consumeFeedback()
    }

    LazyColumn(
        modifier = modifier.fillMaxSize(),
        contentPadding = PaddingValues(16.dp),
        verticalArrangement = Arrangement.spacedBy(12.dp)
    ) {
        // 顶部栏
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
                    Text("本地挂载中心", style = MaterialTheme.typography.titleLarge)
                }
                IconButton(enabled = !state.isLoading && !state.isMutating, onClick = { vm.refresh() }) {
                    Icon(Icons.Outlined.Refresh, contentDescription = "刷新挂载状态")
                }
            }
        }

        // 一、状态总览与一键操作
        item {
            val modeText = when {
                fuse.isMounted && status.lan.active -> "Root FUSE + 局域网共享 + WebDAV 运行中"
                fuse.isMounted -> "Root FUSE + SAF + WebDAV 运行中"
                status.lan.active -> "局域网共享 + 免 Root 模式运行中"
                fuse.rootAvailable -> "Root 已就绪（当前免 Root 模式）"
                else -> "免 Root 通用模式（SAF + 本机 WebDAV）"
            }
            Card(
                shape = RoundedCornerShape(18.dp),
                colors = CardDefaults.cardColors(containerColor = MaterialTheme.colorScheme.primaryContainer)
            ) {
                Column(
                    modifier = Modifier
                        .fillMaxWidth()
                        .padding(16.dp),
                    verticalArrangement = Arrangement.spacedBy(10.dp)
                ) {
                    Row(verticalAlignment = Alignment.CenterVertically) {
                        Icon(
                            Icons.Outlined.Storage,
                            contentDescription = null,
                            tint = MaterialTheme.colorScheme.onPrimaryContainer
                        )
                        Spacer(modifier = Modifier.width(8.dp))
                        Column(modifier = Modifier.weight(1f)) {
                            Text(
                                text = modeText,
                                style = MaterialTheme.typography.titleMedium,
                                color = MaterialTheme.colorScheme.onPrimaryContainer
                            )
                            Text(
                                text = "已挂载 ${status.mountedCount} / ${status.totalCount} 盘 · 锁定时自动卸载全部挂载",
                                style = MaterialTheme.typography.bodySmall.merge(TabularNumberStyle),
                                color = MaterialTheme.colorScheme.onPrimaryContainer.copy(alpha = 0.8f)
                            )
                        }
                    }

                    Row(verticalAlignment = Alignment.CenterVertically) {
                        Checkbox(
                            checked = state.includeCryptInBatch,
                            onCheckedChange = { vm.setIncludeCryptInBatch(it) }
                        )
                        Text(
                            "批量挂载时包含加密盘（默认不勾选）",
                            style = MaterialTheme.typography.bodySmall,
                            color = MaterialTheme.colorScheme.onPrimaryContainer
                        )
                    }

                    Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        Button(
                            enabled = !state.isMutating,
                            onClick = { vm.batchMountAll() },
                            modifier = Modifier.weight(1f)
                        ) {
                            Text("挂载全部")
                        }
                        OutlinedButton(
                            enabled = !state.isMutating,
                            onClick = { vm.unmountAll() },
                            modifier = Modifier.weight(1f)
                        ) {
                            Text("断开全部")
                        }
                    }

                    if (fuse.rootAvailable && fuse.staleMountCount > 0) {
                        OutlinedButton(
                            enabled = !state.isMutating && !fuse.busy,
                            onClick = { vm.cleanupStaleMounts() },
                            modifier = Modifier.fillMaxWidth()
                        ) {
                            Icon(Icons.Outlined.CleaningServices, contentDescription = null, modifier = Modifier.size(16.dp))
                            Spacer(modifier = Modifier.width(6.dp))
                            Text("检测到 ${fuse.staleMountCount} 个残留僵死挂载，点击清理")
                        }
                    }
                }
            }
        }

        // 待重传告警卡片（断网或写回失败保留的暂存文件）
        if (fuse.pendingUploads.isNotEmpty()) {
            item {
                Card(
                    shape = RoundedCornerShape(18.dp),
                    colors = CardDefaults.cardColors(containerColor = MaterialTheme.colorScheme.errorContainer)
                ) {
                    Column(
                        modifier = Modifier
                            .fillMaxWidth()
                            .padding(14.dp),
                        verticalArrangement = Arrangement.spacedBy(8.dp)
                    ) {
                        Row(verticalAlignment = Alignment.CenterVertically) {
                            Icon(
                                Icons.Outlined.WarningAmber,
                                contentDescription = null,
                                tint = MaterialTheme.colorScheme.onErrorContainer
                            )
                            Spacer(modifier = Modifier.width(8.dp))
                            Text(
                                "有 ${fuse.pendingUploads.size} 个本地写入暂存待重传",
                                style = MaterialTheme.typography.titleSmall,
                                color = MaterialTheme.colorScheme.onErrorContainer
                            )
                        }
                        fuse.pendingUploads.forEach { item ->
                            Surface(
                                shape = RoundedCornerShape(12.dp),
                                color = MaterialTheme.colorScheme.surface
                            ) {
                                Column(
                                    modifier = Modifier
                                        .fillMaxWidth()
                                        .padding(10.dp),
                                    verticalArrangement = Arrangement.spacedBy(4.dp)
                                ) {
                                    Text(
                                        "${item.fileName} · ${formatByteSize(item.sizeBytes)}",
                                        style = MaterialTheme.typography.bodyMedium,
                                        fontWeight = FontWeight.SemiBold,
                                        maxLines = 1,
                                        overflow = TextOverflow.Ellipsis
                                    )
                                    if (item.error.isNotBlank()) {
                                        Text(
                                            item.error,
                                            style = MaterialTheme.typography.bodySmall,
                                            color = MaterialTheme.colorScheme.error,
                                            maxLines = 2,
                                            overflow = TextOverflow.Ellipsis
                                        )
                                    }
                                    Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                                        TextButton(
                                            enabled = !state.isMutating,
                                            onClick = { vm.retryPendingUpload(item) }
                                        ) {
                                            Text("立即重试")
                                        }
                                        TextButton(
                                            enabled = !state.isMutating,
                                            onClick = { vm.discardPendingUpload(item) }
                                        ) {
                                            Text("丢弃暂存")
                                        }
                                    }
                                }
                            }
                        }
                    }
                }
            }
        }

        // 二、单盘挂载与读写锁控制
        item {
            Text(
                "网盘挂载与读写控制（${status.drives.size}）",
                style = MaterialTheme.typography.titleSmall,
                color = MaterialTheme.colorScheme.onSurfaceVariant
            )
        }
        if (state.isLoading && status.drives.isEmpty()) {
            item {
                Row(
                    modifier = Modifier
                        .fillMaxWidth()
                        .padding(vertical = 20.dp),
                    horizontalArrangement = Arrangement.Center
                ) {
                    CircularProgressIndicator(strokeWidth = 2.dp, modifier = Modifier.size(24.dp))
                }
            }
        } else if (status.drives.isEmpty()) {
            item {
                Text(
                    "暂无可挂载网盘，请先添加网盘账号。",
                    style = MaterialTheme.typography.bodySmall,
                    color = MaterialTheme.colorScheme.onSurfaceVariant
                )
            }
        } else {
            items(status.drives, key = { it.driveId }) { drive ->
                MountDriveItemCard(
                    drive = drive,
                    busy = state.isMutating,
                    fuseRootDir = status.fuse.rootDir,
                    fuseMounted = fuse.isMounted,
                    lanActive = status.lan.active,
                    onToggleMounted = { vm.setDriveMode(drive.driveId, mounted = it) },
                    onToggleReadOnly = { vm.setDriveMode(drive.driveId, readOnly = it) },
                    onRenameSubdir = { renamingDrive = drive }
                )
            }
        }

        // 三、通道 1：免 Root SAF 系统存储盘
        item {
            Text(
                "三通道接入与配置",
                style = MaterialTheme.typography.titleSmall,
                color = MaterialTheme.colorScheme.onSurfaceVariant
            )
        }
        item {
            Card(
                shape = RoundedCornerShape(18.dp),
                colors = CardDefaults.cardColors(containerColor = MaterialTheme.colorScheme.surface)
            ) {
                Column(
                    modifier = Modifier
                        .fillMaxWidth()
                        .padding(16.dp),
                    verticalArrangement = Arrangement.spacedBy(8.dp)
                ) {
                    Text("1. 系统级存储盘（SAF · 免 Root）", style = MaterialTheme.typography.titleMedium)
                    Text(
                        "微信、WPS、剪映及系统原生「文件」可直接浏览与读写已挂载网盘。部分国产 ROM 自带文件管理隐藏了第三方入口，推荐改用下方本机 WebDAV 或 Root FUSE。",
                        style = MaterialTheme.typography.bodySmall,
                        color = MaterialTheme.colorScheme.onSurfaceVariant
                    )
                    OutlinedButton(onClick = onOpenSystemFiles, modifier = Modifier.fillMaxWidth()) {
                        Icon(Icons.Outlined.FolderOpen, contentDescription = null, modifier = Modifier.size(18.dp))
                        Spacer(modifier = Modifier.width(6.dp))
                        Text("打开系统文件管理器")
                    }
                }
            }
        }

        // 通道 2：免 Root 本机固定 WebDAV
        item {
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
                    Row(
                        modifier = Modifier.fillMaxWidth(),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.SpaceBetween
                    ) {
                        Column(modifier = Modifier.weight(1f)) {
                            Text("2. 本机固定 WebDAV（免 Root）", style = MaterialTheme.typography.titleMedium)
                            Text(
                                "仅监听本机回环 127.0.0.1，适配 MT 管理器、MixPlorer、Solid、Kodi、Nova。",
                                style = MaterialTheme.typography.bodySmall,
                                color = MaterialTheme.colorScheme.onSurfaceVariant
                            )
                        }
                        Switch(
                            checked = status.webdav.enabled,
                            enabled = !state.isMutating,
                            onCheckedChange = { enable ->
                                vm.updateConfig(
                                    LocalMountConfigRequest(webdavEnabled = enable),
                                    if (enable) "已开启本机固定 WebDAV" else "已关闭本机 WebDAV"
                                )
                            }
                        )
                    }

                    Row(
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(8.dp)
                    ) {
                        OutlinedTextField(
                            value = portInput,
                            onValueChange = { portInput = it.filter(Char::isDigit).take(5) },
                            label = { Text("固定端口（1024～65535）") },
                            keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Number),
                            singleLine = true,
                            modifier = Modifier.weight(1f)
                        )
                        Button(
                            enabled = !state.isMutating && (portInput.toIntOrNull() in 1024..65535),
                            onClick = {
                                val p = portInput.toIntOrNull() ?: return@Button
                                vm.updateConfig(
                                    LocalMountConfigRequest(webdavPort = p),
                                    "已更新 WebDAV 端口为 $p"
                                )
                            }
                        ) {
                            Text("应用")
                        }
                    }

                    Surface(
                        shape = RoundedCornerShape(12.dp),
                        color = MaterialTheme.colorScheme.surfaceVariant,
                        modifier = Modifier.fillMaxWidth()
                    ) {
                        Column(
                            modifier = Modifier.padding(12.dp),
                            verticalArrangement = Arrangement.spacedBy(4.dp)
                        ) {
                            Text(
                                "地址：${status.webdav.davRootUrl}",
                                style = MaterialTheme.typography.bodySmall.merge(TabularNumberStyle)
                            )
                            Text(
                                "账号：${status.webdav.basicUser}",
                                style = MaterialTheme.typography.bodySmall
                            )
                            Row(verticalAlignment = Alignment.CenterVertically) {
                                Text(
                                    "口令：${if (state.showWebDavPassword) status.webdav.basicKey else "••••••••••••••••"}",
                                    style = MaterialTheme.typography.bodySmall.merge(TabularNumberStyle),
                                    modifier = Modifier.weight(1f)
                                )
                                IconButton(onClick = { vm.toggleShowWebDavPassword() }) {
                                    Icon(
                                        if (state.showWebDavPassword) Icons.Outlined.VisibilityOff else Icons.Outlined.Visibility,
                                        contentDescription = if (state.showWebDavPassword) "隐藏口令" else "显示口令"
                                    )
                                }
                            }
                        }
                    }

                    FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        OutlinedButton(
                            onClick = {
                                clipboard.setText(AnnotatedString(status.webdav.davRootUrl))
                                onFeedback("已复制 WebDAV 地址")
                            }
                        ) {
                            Icon(Icons.Outlined.ContentCopy, contentDescription = null, modifier = Modifier.size(16.dp))
                            Spacer(modifier = Modifier.width(4.dp))
                            Text("复制地址")
                        }
                        OutlinedButton(
                            onClick = {
                                val text = "${status.webdav.davRootUrl}\n账号: ${status.webdav.basicUser}\n口令: ${status.webdav.basicKey}"
                                clipboard.setText(AnnotatedString(text))
                                onFeedback("已复制完整连接信息")
                            }
                        ) {
                            Text("复制全部")
                        }
                        TextButton(
                            enabled = !state.isMutating,
                            onClick = {
                                vm.updateConfig(
                                    LocalMountConfigRequest(rotateWebdavKey = true),
                                    "已重置固定 WebDAV 口令，请更新外部 App 配置"
                                )
                            }
                        ) {
                            Text("重置口令")
                        }
                    }
                }
            }
        }

        // 通道 3：局域网共享 WebDAV（同 Wi-Fi 电视/电脑直连）
        item {
            val lanPreviewBase = status.lan.baseUrl.ifBlank {
                if (selectedLanIp.isNotBlank() && lanPortInput.isNotBlank()) "http://$selectedLanIp:$lanPortInput/" else ""
            }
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
                    Row(
                        modifier = Modifier.fillMaxWidth(),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.SpaceBetween
                    ) {
                        Column(modifier = Modifier.weight(1f)) {
                            Row(
                                verticalAlignment = Alignment.CenterVertically,
                                horizontalArrangement = Arrangement.spacedBy(6.dp)
                            ) {
                                Icon(
                                    Icons.Outlined.WifiTethering,
                                    contentDescription = null,
                                    modifier = Modifier.size(18.dp),
                                    tint = if (status.lan.active) MaterialTheme.colorScheme.primary else MaterialTheme.colorScheme.onSurfaceVariant
                                )
                                Text("3. 局域网共享（同 Wi-Fi 直连）", style = MaterialTheme.typography.titleMedium)
                            }
                            Text(
                                "仅绑定选定的可信私网 / Tailscale IP，强口令 ≥12 位，锁定保险箱自动关闭。",
                                style = MaterialTheme.typography.bodySmall,
                                color = MaterialTheme.colorScheme.onSurfaceVariant
                            )
                        }
                        Switch(
                            checked = status.lan.active,
                            enabled = !state.isMutating,
                            onCheckedChange = { enable ->
                                if (!enable) {
                                    vm.updateLanSharing(
                                        enabled = false,
                                        successHint = "已关闭局域网共享 WebDAV"
                                    )
                                } else {
                                    val ip = selectedLanIp.trim()
                                    val p = lanPortInput.toIntOrNull()
                                    if (ip.isEmpty()) {
                                        onFeedback("请先连接局域网 Wi-Fi 或输入可信内网 IP")
                                    } else if (p == null || p !in 1024..65535) {
                                        onFeedback("局域网端口必须在 1024～65535 之间")
                                    } else {
                                        vm.updateLanSharing(
                                            enabled = true,
                                            bindIp = ip,
                                            port = p,
                                            successHint = "已开启局域网共享（http://$ip:$p）"
                                        )
                                    }
                                }
                            }
                        )
                    }

                    if (status.lan.candidateIps.isNotEmpty()) {
                        Text(
                            "监听网卡 IP",
                            style = MaterialTheme.typography.labelMedium,
                            color = MaterialTheme.colorScheme.onSurfaceVariant
                        )
                        FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                            status.lan.candidateIps.forEach { ip ->
                                FilterChip(
                                    selected = selectedLanIp == ip,
                                    enabled = !state.isMutating,
                                    onClick = { selectedLanIp = ip },
                                    label = { Text(ip, style = TabularNumberStyle) }
                                )
                            }
                        }
                    } else {
                        OutlinedTextField(
                            value = selectedLanIp,
                            onValueChange = { selectedLanIp = it.trim() },
                            label = { Text("内网 IP（未自动检测到 Wi-Fi，可手动填写私网 IP）") },
                            singleLine = true,
                            modifier = Modifier.fillMaxWidth()
                        )
                    }

                    Row(
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(8.dp)
                    ) {
                        OutlinedTextField(
                            value = lanPortInput,
                            onValueChange = { lanPortInput = it.filter(Char::isDigit).take(5) },
                            label = { Text("共享端口（建议避开本机 ${status.webdav.port}）") },
                            keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Number),
                            singleLine = true,
                            modifier = Modifier.weight(1f)
                        )
                        Button(
                            enabled = !state.isMutating && selectedLanIp.isNotBlank() && (lanPortInput.toIntOrNull() in 1024..65535),
                            onClick = {
                                val p = lanPortInput.toIntOrNull() ?: return@Button
                                if (status.lan.active) {
                                    vm.updateLanSharing(
                                        enabled = true,
                                        bindIp = selectedLanIp,
                                        port = p,
                                        successHint = "已热更新局域网共享监听为 $selectedLanIp:$p"
                                    )
                                } else {
                                    onFeedback("已暂存 IP 与端口，开启右上角开关即可生效")
                                }
                            }
                        ) {
                            Text("应用")
                        }
                    }

                    if (status.lan.active || status.lan.hasCredential) {
                        Surface(
                            shape = RoundedCornerShape(12.dp),
                            color = MaterialTheme.colorScheme.surfaceVariant,
                            modifier = Modifier.fillMaxWidth()
                        ) {
                            Column(
                                modifier = Modifier.padding(12.dp),
                                verticalArrangement = Arrangement.spacedBy(4.dp)
                            ) {
                                Text(
                                    "地址：${lanPreviewBase.ifBlank { "未开启" }}",
                                    style = MaterialTheme.typography.bodySmall.merge(TabularNumberStyle)
                                )
                                Text(
                                    "账号：${status.lan.basicUser.ifBlank { "rockpan" }}",
                                    style = MaterialTheme.typography.bodySmall
                                )
                                Row(verticalAlignment = Alignment.CenterVertically) {
                                    val keyText = when {
                                        status.lan.basicKey.isBlank() -> "开启后自动生成 32 位强口令"
                                        state.showLanPassword -> status.lan.basicKey
                                        else -> "••••••••••••••••"
                                    }
                                    Text(
                                        "口令：$keyText",
                                        style = MaterialTheme.typography.bodySmall.merge(TabularNumberStyle),
                                        modifier = Modifier.weight(1f)
                                    )
                                    if (status.lan.basicKey.isNotBlank()) {
                                        IconButton(onClick = { vm.toggleShowLanPassword() }) {
                                            Icon(
                                                if (state.showLanPassword) Icons.Outlined.VisibilityOff else Icons.Outlined.Visibility,
                                                contentDescription = if (state.showLanPassword) "隐藏局域网口令" else "显示局域网口令"
                                            )
                                        }
                                    }
                                }
                            }
                        }

                        FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                            OutlinedButton(
                                enabled = lanPreviewBase.isNotBlank(),
                                onClick = {
                                    clipboard.setText(AnnotatedString(lanPreviewBase))
                                    onFeedback("已复制局域网共享地址")
                                }
                            ) {
                                Icon(Icons.Outlined.ContentCopy, contentDescription = null, modifier = Modifier.size(16.dp))
                                Spacer(modifier = Modifier.width(4.dp))
                                Text("复制地址")
                            }
                            OutlinedButton(
                                enabled = lanPreviewBase.isNotBlank() && status.lan.basicKey.isNotBlank(),
                                onClick = {
                                    val text = "$lanPreviewBase\n账号: ${status.lan.basicUser.ifBlank { "rockpan" }}\n口令: ${status.lan.basicKey}"
                                    clipboard.setText(AnnotatedString(text))
                                    onFeedback("已复制局域网共享完整连接信息")
                                }
                            ) {
                                Text("复制全部")
                            }
                            TextButton(
                                enabled = !state.isMutating && selectedLanIp.isNotBlank(),
                                onClick = {
                                    val p = lanPortInput.toIntOrNull() ?: initialLanPort
                                    vm.updateLanSharing(
                                        enabled = true,
                                        bindIp = selectedLanIp,
                                        port = p,
                                        rotateCredential = true,
                                        successHint = "已重置局域网共享强口令，请更新电视/电脑端配置"
                                    )
                                }
                            ) {
                                Text("重置口令")
                            }
                        }
                    }

                    if (status.lan.sourceCodeNotice.isNotBlank()) {
                        Text(
                            status.lan.sourceCodeNotice,
                            style = MaterialTheme.typography.labelSmall,
                            color = MaterialTheme.colorScheme.onSurfaceVariant
                        )
                    }
                }
            }
        }

        // 通道 4：Root FUSE 真本地磁盘
        item {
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
                    Row(
                        modifier = Modifier.fillMaxWidth(),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.SpaceBetween
                    ) {
                        Column(modifier = Modifier.weight(1f)) {
                            Text("4. 真本地目录挂载（Root FUSE）", style = MaterialTheme.typography.titleMedium)
                            val rootLabel = when {
                                !fuse.rootAvailable -> "未检测到 Root 权限（免 Root 通道仍可正常使用）"
                                !fuse.fuseBinaryReady -> "已检测到 ${fuse.rootProvider}，当前包缺少 FUSE 组件"
                                !fuse.fuseDevicePresent -> "已检测到 ${fuse.rootProvider}，内核未开放 /dev/fuse"
                                fuse.isMounted -> "已通过 ${fuse.rootProvider} 挂载至 ${fuse.mountedPath}"
                                else -> "已检测到 ${fuse.rootProvider} 与 /dev/fuse，随时可挂载"
                            }
                            Text(
                                rootLabel,
                                style = MaterialTheme.typography.bodySmall,
                                color = MaterialTheme.colorScheme.onSurfaceVariant
                            )
                        }
                        Switch(
                            checked = fuse.isMounted,
                            enabled = !state.isMutating && !fuse.busy && fuse.rootAvailable && fuse.fuseBinaryReady && fuse.fuseDevicePresent,
                            onCheckedChange = { vm.toggleRootFuseMount(it) }
                        )
                    }

                    if (!fuse.lastError.isNullOrBlank()) {
                        Text(
                            fuse.lastError,
                            style = MaterialTheme.typography.bodySmall,
                            color = MaterialTheme.colorScheme.error
                        )
                    }

                    OutlinedTextField(
                        value = rootDirInput,
                        onValueChange = { rootDirInput = it },
                        label = { Text("挂载根目录") },
                        singleLine = true,
                        modifier = Modifier.fillMaxWidth()
                    )

                    Row(
                        modifier = Modifier.fillMaxWidth(),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.SpaceBetween
                    ) {
                        Column(modifier = Modifier.weight(1f)) {
                            Text("根目录注入 .nomedia", style = MaterialTheme.typography.bodyMedium)
                            Text(
                                "防止系统相册/媒体库扫描云盘节省流量",
                                style = MaterialTheme.typography.bodySmall,
                                color = MaterialTheme.colorScheme.onSurfaceVariant
                            )
                        }
                        Switch(
                            checked = status.fuse.nomedia,
                            enabled = !state.isMutating,
                            onCheckedChange = {
                                vm.updateConfig(
                                    LocalMountConfigRequest(fuseNomedia = it),
                                    if (it) "已开启 .nomedia 防扫描隔离（下次挂载生效）" else "已关闭 .nomedia（下次挂载生效）"
                                )
                            }
                        )
                    }

                    Text(
                        "本地写入缓存上限（≤${status.fuse.syncThresholdMb} MB 同步直写，>${status.fuse.syncThresholdMb} MB 异步队列）",
                        style = MaterialTheme.typography.labelMedium,
                        color = MaterialTheme.colorScheme.onSurfaceVariant
                    )
                    FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        listOf(512, 1024, 2048, 4096).forEach { mb ->
                            FilterChip(
                                selected = status.fuse.writeCacheMb == mb,
                                onClick = {
                                    vm.updateConfig(
                                        LocalMountConfigRequest(fuseWriteCacheMb = mb),
                                        "已将写入缓存上限设为 ${if (mb >= 1024) "${mb / 1024} GB" else "$mb MB"}"
                                    )
                                },
                                label = { Text(if (mb >= 1024) "${mb / 1024} GB" else "$mb MB") }
                            )
                        }
                    }

                    Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        Button(
                            enabled = !state.isMutating,
                            onClick = {
                                vm.updateConfig(
                                    LocalMountConfigRequest(fuseRootDir = rootDirInput.trim()),
                                    "已保存挂载根目录设置"
                                )
                            },
                            modifier = Modifier.weight(1f)
                        ) {
                            Text("保存路径")
                        }
                        if (fuse.rootAvailable) {
                            OutlinedButton(
                                enabled = !state.isMutating && !fuse.busy,
                                onClick = { vm.cleanupStaleMounts() },
                                modifier = Modifier.weight(1f)
                            ) {
                                Text("清理僵死挂载")
                            }
                        }
                    }
                }
            }
        }

        item { Spacer(modifier = Modifier.height(16.dp)) }
    }

    renamingDrive?.let { drive ->
        var subdirInput by remember(drive.driveId) { mutableStateOf(drive.fuseSubdir) }
        val trimmedInput = subdirInput.trim()
        val validationError = if (subdirInput.isEmpty()) "挂载子目录名不能为空" else AndroidFuseMountHelpers.validateMountSubdirName(subdirInput)
        val suggested = AndroidFuseMountHelpers.suggestMountSubdirFromDriveName(drive.name, drive.fuseSubdir)
        val previewSubdir = trimmedInput.ifBlank { drive.fuseSubdir }
        val previewFusePath = "${status.fuse.rootDir.trimEnd('/')}/$previewSubdir"
        val previewWebDav = "${status.webdav.davRootUrl.trimEnd('/')}/$previewSubdir"

        AlertDialog(
            onDismissRequest = { renamingDrive = null },
            title = { Text("自定义挂载子目录名") },
            text = {
                Column(verticalArrangement = Arrangement.spacedBy(10.dp)) {
                    Text(
                        "修改后将同步生效于 Root FUSE、本机 WebDAV 与局域网共享路径；已挂载网盘会自动热切换。",
                        style = MaterialTheme.typography.bodySmall,
                        color = MaterialTheme.colorScheme.onSurfaceVariant
                    )
                    OutlinedTextField(
                        value = subdirInput,
                        onValueChange = { subdirInput = it },
                        label = { Text("子目录名（如 百度影视）") },
                        isError = validationError != null,
                        supportingText = validationError?.let { msg -> { Text(msg) } },
                        singleLine = true,
                        modifier = Modifier.fillMaxWidth()
                    )
                    if (suggested.isNotBlank() && suggested != trimmedInput) {
                        AssistChip(
                            onClick = { subdirInput = suggested },
                            label = { Text("按网盘名填充（$suggested）", maxLines = 1, overflow = TextOverflow.Ellipsis) }
                        )
                    }
                    Surface(
                        shape = RoundedCornerShape(10.dp),
                        color = MaterialTheme.colorScheme.surfaceVariant,
                        modifier = Modifier.fillMaxWidth()
                    ) {
                        Column(
                            modifier = Modifier.padding(10.dp),
                            verticalArrangement = Arrangement.spacedBy(2.dp)
                        ) {
                            Text(
                                "FUSE：$previewFusePath",
                                style = MaterialTheme.typography.labelSmall.merge(TabularNumberStyle),
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis
                            )
                            Text(
                                "WebDAV：$previewWebDav",
                                style = MaterialTheme.typography.labelSmall.merge(TabularNumberStyle),
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis
                            )
                        }
                    }
                }
            },
            confirmButton = {
                Button(
                    enabled = !state.isMutating && validationError == null,
                    onClick = {
                        vm.renameDriveSubdir(drive.driveId, trimmedInput)
                        renamingDrive = null
                    }
                ) {
                    Text("保存")
                }
            },
            dismissButton = {
                TextButton(onClick = { renamingDrive = null }) {
                    Text("取消")
                }
            }
        )
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun MountDriveItemCard(
    drive: LocalMountDriveItemDto,
    busy: Boolean,
    fuseRootDir: String,
    fuseMounted: Boolean,
    lanActive: Boolean,
    onToggleMounted: (Boolean) -> Unit,
    onToggleReadOnly: (Boolean) -> Unit,
    onRenameSubdir: () -> Unit
) {
    Card(
        shape = RoundedCornerShape(16.dp),
        colors = CardDefaults.cardColors(containerColor = MaterialTheme.colorScheme.surface)
    ) {
        Column(
            modifier = Modifier
                .fillMaxWidth()
                .padding(14.dp),
            verticalArrangement = Arrangement.spacedBy(6.dp)
        ) {
            Row(
                modifier = Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.CenterVertically
            ) {
                Column(modifier = Modifier.weight(1f)) {
                    Text(
                        text = drive.name.ifBlank { drive.driverTitle.ifBlank { drive.driver } },
                        style = MaterialTheme.typography.titleSmall,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis
                    )
                    Text(
                        text = buildString {
                            append(drive.driverTitle.ifBlank { drive.driver })
                            if (drive.isCrypt) append(" · 加密盘")
                            if (drive.isTempShare) append(" · 临时只读")
                            else if (drive.readOnly) append(" · 只读锁定")
                            else append(" · 全读写")
                            if (drive.fuseSubdir.isNotBlank()) append(" · /${drive.fuseSubdir}")
                        },
                        style = MaterialTheme.typography.bodySmall,
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis
                    )
                }
                Switch(
                    checked = drive.mounted,
                    enabled = !busy,
                    onCheckedChange = onToggleMounted
                )
            }

            if (drive.mounted) {
                Text(
                    text = when {
                        fuseMounted -> "本地路径：${fuseRootDir.trimEnd('/')}/${drive.fuseSubdir}"
                        lanActive && drive.lanWebdavUrl.isNotBlank() -> "局域网：${drive.lanWebdavUrl}"
                        else -> "WebDAV：${drive.webdavUrl}"
                    },
                    style = MaterialTheme.typography.labelSmall.merge(TabularNumberStyle),
                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis
                )
            }

            if (!drive.isTempShare) {
                FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    FilterChip(
                        selected = !drive.readOnly,
                        enabled = !busy,
                        onClick = { onToggleReadOnly(false) },
                        leadingIcon = { Icon(Icons.Outlined.LockOpen, contentDescription = null, modifier = Modifier.size(16.dp)) },
                        label = { Text("全读写") }
                    )
                    FilterChip(
                        selected = drive.readOnly,
                        enabled = !busy,
                        onClick = { onToggleReadOnly(true) },
                        leadingIcon = { Icon(Icons.Outlined.Lock, contentDescription = null, modifier = Modifier.size(16.dp)) },
                        label = { Text("只读锁定") }
                    )
                    AssistChip(
                        enabled = !busy,
                        onClick = onRenameSubdir,
                        leadingIcon = { Icon(Icons.Outlined.DriveFileRenameOutline, contentDescription = null, modifier = Modifier.size(16.dp)) },
                        label = { Text("改目录名") }
                    )
                }
            }
        }
    }
}
