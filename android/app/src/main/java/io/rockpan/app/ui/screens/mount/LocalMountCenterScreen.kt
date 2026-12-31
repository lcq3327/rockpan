package io.rockpan.app.ui.screens.mount

import androidx.compose.animation.AnimatedVisibility
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.clickable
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
import androidx.compose.foundation.layout.heightIn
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
import androidx.compose.material.icons.outlined.ExpandLess
import androidx.compose.material.icons.outlined.ExpandMore
import androidx.compose.material.icons.outlined.FolderOpen
import androidx.compose.material.icons.outlined.Lan
import androidx.compose.material.icons.outlined.Lock
import androidx.compose.material.icons.outlined.LockOpen
import androidx.compose.material.icons.outlined.Refresh
import androidx.compose.material.icons.outlined.Storage
import androidx.compose.material.icons.outlined.Terminal
import androidx.compose.material.icons.outlined.Tune
import androidx.compose.material.icons.outlined.Visibility
import androidx.compose.material.icons.outlined.VisibilityOff
import androidx.compose.material.icons.outlined.WarningAmber
import androidx.compose.material.icons.outlined.WifiTethering
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.AssistChip
import androidx.compose.material3.Button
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
import io.rockpan.app.ui.components.InfoHelpButton
import io.rockpan.app.ui.components.RockPanSurfaceCard
import io.rockpan.app.ui.components.SemanticIconBadge
import io.rockpan.app.ui.theme.TabularNumberStyle
import io.rockpan.app.ui.theme.semanticColors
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
    val semantic = MaterialTheme.semanticColors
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
    var advancedExpanded by remember { mutableStateOf(false) }

    LaunchedEffect(state.feedbackMessage) {
        val msg = state.feedbackMessage ?: return@LaunchedEffect
        onFeedback(msg)
        vm.consumeFeedback()
    }

    val lanPreviewBase = status.lan.baseUrl.ifBlank {
        if (selectedLanIp.isNotBlank() && lanPortInput.isNotBlank()) "http://$selectedLanIp:$lanPortInput/" else ""
    }

    LazyColumn(
        modifier = modifier.fillMaxSize(),
        contentPadding = PaddingValues(horizontal = 16.dp, vertical = 12.dp),
        verticalArrangement = Arrangement.spacedBy(12.dp)
    ) {
        // 顶部单行栏
        item(key = "mount_topbar") {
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
                Row(verticalAlignment = Alignment.CenterVertically) {
                    InfoHelpButton(
                        title = "本地挂载通道说明",
                        summary = "按需开启对应通道即可让第三方应用直接读写网盘，锁定保险箱时自动卸载全部挂载。",
                        bullets = listOf(
                            "系统文件 (SAF)：免 Root，微信、WPS 与系统文件管理器可直接访问。",
                            "本机 WebDAV：仅监听本机回环，适配 MT 管理器、Kodi、Nova 等。",
                            "局域网共享：同 Wi-Fi 下供电视与电脑直连，采用强口令保护。",
                            "Root FUSE：将网盘直接映射为本地目录，端口/缓存阈值可在底部「高级设置」微调。"
                        )
                    )
                    IconButton(enabled = !state.isLoading && !state.isMutating, onClick = { vm.refresh() }) {
                        Icon(Icons.Outlined.Refresh, contentDescription = "刷新挂载状态")
                    }
                }
            }
        }

        // 一、状态总览与一键开关
        item(key = "mount_overview") {
            val modeText = when {
                fuse.isMounted && status.lan.active -> "Root 目录 + 局域网共享运行中"
                fuse.isMounted -> "Root 本地目录运行中"
                status.lan.active -> "局域网共享运行中"
                status.webdav.enabled -> "本机 WebDAV + 系统文件就绪"
                else -> "系统文件 (SAF) 就绪"
            }
            RockPanSurfaceCard(shape = MaterialTheme.shapes.large) {
                Column(
                    modifier = Modifier
                        .fillMaxWidth()
                        .padding(16.dp),
                    verticalArrangement = Arrangement.spacedBy(12.dp)
                ) {
                    Row(verticalAlignment = Alignment.CenterVertically) {
                        SemanticIconBadge(
                            icon = Icons.Outlined.Storage,
                            tint = if (status.mountedCount > 0) semantic.success else MaterialTheme.colorScheme.primary,
                            containerColor = if (status.mountedCount > 0) semantic.successContainer else MaterialTheme.colorScheme.primaryContainer,
                            sizeDp = 42,
                            iconSizeDp = 22
                        )
                        Spacer(modifier = Modifier.width(12.dp))
                        Column(modifier = Modifier.weight(1f)) {
                            Text(
                                text = modeText,
                                style = MaterialTheme.typography.titleMedium,
                                color = MaterialTheme.colorScheme.onSurface
                            )
                            Text(
                                text = "已挂载 ${status.mountedCount} / ${status.totalCount} 盘",
                                style = MaterialTheme.typography.bodySmall.merge(TabularNumberStyle),
                                color = MaterialTheme.colorScheme.onSurfaceVariant
                            )
                        }
                    }

                    Row(
                        verticalAlignment = Alignment.CenterVertically,
                        modifier = Modifier
                            .fillMaxWidth()
                            .clickable { vm.setIncludeCryptInBatch(!state.includeCryptInBatch) }
                    ) {
                        Checkbox(
                            checked = state.includeCryptInBatch,
                            onCheckedChange = { vm.setIncludeCryptInBatch(it) }
                        )
                        Text(
                            "批量挂载时包含加密盘",
                            style = MaterialTheme.typography.bodyMedium,
                            color = MaterialTheme.colorScheme.onSurfaceVariant
                        )
                    }

                    Row(horizontalArrangement = Arrangement.spacedBy(10.dp)) {
                        Button(
                            enabled = !state.isMutating,
                            onClick = { vm.batchMountAll() },
                            shape = MaterialTheme.shapes.small,
                            modifier = Modifier
                                .weight(1f)
                                .heightIn(min = 48.dp)
                        ) {
                            Text("挂载全部")
                        }
                        OutlinedButton(
                            enabled = !state.isMutating,
                            onClick = { vm.unmountAll() },
                            shape = MaterialTheme.shapes.small,
                            modifier = Modifier
                                .weight(1f)
                                .heightIn(min = 48.dp)
                        ) {
                            Text("断开全部")
                        }
                    }

                    if (fuse.rootAvailable && fuse.staleMountCount > 0) {
                        OutlinedButton(
                            enabled = !state.isMutating && !fuse.busy,
                            onClick = { vm.cleanupStaleMounts() },
                            shape = MaterialTheme.shapes.small,
                            modifier = Modifier
                                .fillMaxWidth()
                                .heightIn(min = 48.dp)
                        ) {
                            Icon(Icons.Outlined.CleaningServices, contentDescription = null, modifier = Modifier.size(16.dp))
                            Spacer(modifier = Modifier.width(6.dp))
                            Text("清理 ${fuse.staleMountCount} 个残留挂载")
                        }
                    }
                }
            }
        }

        // 待重传告警卡片（采用扁平分割线，消除 Card 内嵌多层 Surface）
        if (fuse.pendingUploads.isNotEmpty()) {
            item(key = "mount_pending_uploads") {
                Surface(
                    shape = MaterialTheme.shapes.large,
                    color = MaterialTheme.colorScheme.errorContainer,
                    border = BorderStroke(1.dp, MaterialTheme.colorScheme.error.copy(alpha = 0.25f)),
                    modifier = Modifier.fillMaxWidth()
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
                                "${fuse.pendingUploads.size} 个本地写入待重传",
                                style = MaterialTheme.typography.titleSmall.merge(TabularNumberStyle),
                                color = MaterialTheme.colorScheme.onErrorContainer
                            )
                        }
                        fuse.pendingUploads.forEachIndexed { idx, item ->
                            if (idx > 0) {
                                HorizontalDivider(color = MaterialTheme.colorScheme.onErrorContainer.copy(alpha = 0.16f))
                            }
                            Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
                                Text(
                                    "${item.fileName} · ${formatByteSize(item.sizeBytes)}",
                                    style = MaterialTheme.typography.bodyMedium.merge(TabularNumberStyle),
                                    fontWeight = FontWeight.SemiBold,
                                    color = MaterialTheme.colorScheme.onErrorContainer,
                                    maxLines = 1,
                                    overflow = TextOverflow.Ellipsis
                                )
                                if (item.error.isNotBlank()) {
                                    Text(
                                        item.error,
                                        style = MaterialTheme.typography.bodySmall,
                                        color = MaterialTheme.colorScheme.onErrorContainer.copy(alpha = 0.85f),
                                        maxLines = 2,
                                        overflow = TextOverflow.Ellipsis
                                    )
                                }
                                Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                                    TextButton(
                                        enabled = !state.isMutating,
                                        onClick = { vm.retryPendingUpload(item) },
                                        modifier = Modifier.heightIn(min = 48.dp)
                                    ) {
                                        Text("立即重试", color = MaterialTheme.colorScheme.onErrorContainer)
                                    }
                                    TextButton(
                                        enabled = !state.isMutating,
                                        onClick = { vm.discardPendingUpload(item) },
                                        modifier = Modifier.heightIn(min = 48.dp)
                                    ) {
                                        Text("丢弃暂存", color = MaterialTheme.colorScheme.error)
                                    }
                                }
                            }
                        }
                    }
                }
            }
        }

        // 二、消费级接入开关组（单张轻描边卡 + 分割线，零套娃 Surface）
        item(key = "mount_channels_header") {
            Text(
                "接入通道",
                style = MaterialTheme.typography.titleSmall,
                color = MaterialTheme.colorScheme.onSurfaceVariant,
                modifier = Modifier.padding(start = 4.dp)
            )
        }
        item(key = "mount_channels_card") {
            RockPanSurfaceCard(shape = MaterialTheme.shapes.large) {
                Column(modifier = Modifier.fillMaxWidth()) {
                    // 通道 1：SAF 系统文件
                    Row(
                        modifier = Modifier
                            .fillMaxWidth()
                            .padding(horizontal = 16.dp, vertical = 14.dp),
                        verticalAlignment = Alignment.CenterVertically
                    ) {
                        SemanticIconBadge(
                            icon = Icons.Outlined.FolderOpen,
                            tint = semantic.folder,
                            containerColor = semantic.folderContainer
                        )
                        Spacer(modifier = Modifier.width(12.dp))
                        Column(modifier = Modifier.weight(1f)) {
                            Text("系统文件管理器 (SAF)", style = MaterialTheme.typography.titleSmall)
                            Text(
                                "免 Root，支持第三方 App 直接读写",
                                style = MaterialTheme.typography.bodySmall,
                                color = MaterialTheme.colorScheme.onSurfaceVariant
                            )
                        }
                        TextButton(
                            onClick = onOpenSystemFiles,
                            modifier = Modifier.heightIn(min = 48.dp)
                        ) {
                            Text("打开")
                        }
                    }

                    HorizontalDivider(
                        modifier = Modifier.padding(start = 64.dp),
                        color = MaterialTheme.colorScheme.outlineVariant
                    )

                    // 通道 2：本机固定 WebDAV
                    Column(
                        modifier = Modifier
                            .fillMaxWidth()
                            .padding(horizontal = 16.dp, vertical = 14.dp),
                        verticalArrangement = Arrangement.spacedBy(8.dp)
                    ) {
                        Row(
                            modifier = Modifier.fillMaxWidth(),
                            verticalAlignment = Alignment.CenterVertically
                        ) {
                            SemanticIconBadge(
                                icon = Icons.Outlined.Lan,
                                tint = semantic.info,
                                containerColor = semantic.infoContainer
                            )
                            Spacer(modifier = Modifier.width(12.dp))
                            Column(modifier = Modifier.weight(1f)) {
                                Text("本机 WebDAV", style = MaterialTheme.typography.titleSmall)
                                Text(
                                    if (status.webdav.enabled) status.webdav.davRootUrl else "适配 MT 管理器、Kodi 与播放器",
                                    style = MaterialTheme.typography.bodySmall.merge(TabularNumberStyle),
                                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                                    maxLines = 1,
                                    overflow = TextOverflow.Ellipsis
                                )
                            }
                            Switch(
                                checked = status.webdav.enabled,
                                enabled = !state.isMutating,
                                onCheckedChange = { enable ->
                                    vm.updateConfig(
                                        LocalMountConfigRequest(webdavEnabled = enable),
                                        if (enable) "已开启本机 WebDAV" else "已关闭本机 WebDAV"
                                    )
                                }
                            )
                        }
                        if (status.webdav.enabled) {
                            Row(
                                modifier = Modifier.fillMaxWidth(),
                                verticalAlignment = Alignment.CenterVertically
                            ) {
                                Text(
                                    "账号 ${status.webdav.basicUser} · 口令 ${if (state.showWebDavPassword) status.webdav.basicKey else "••••••••"}",
                                    style = MaterialTheme.typography.bodySmall.merge(TabularNumberStyle),
                                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                                    maxLines = 1,
                                    overflow = TextOverflow.Ellipsis,
                                    modifier = Modifier.weight(1f)
                                )
                                IconButton(onClick = { vm.toggleShowWebDavPassword() }) {
                                    Icon(
                                        if (state.showWebDavPassword) Icons.Outlined.VisibilityOff else Icons.Outlined.Visibility,
                                        contentDescription = if (state.showWebDavPassword) "隐藏口令" else "显示口令"
                                    )
                                }
                            }
                            FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                                OutlinedButton(
                                    onClick = {
                                        clipboard.setText(AnnotatedString(status.webdav.davRootUrl))
                                        onFeedback("已复制本机 WebDAV 地址")
                                    },
                                    shape = MaterialTheme.shapes.small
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
                                    },
                                    shape = MaterialTheme.shapes.small
                                ) {
                                    Text("复制账号口令")
                                }
                            }
                        }
                    }

                    HorizontalDivider(
                        modifier = Modifier.padding(start = 64.dp),
                        color = MaterialTheme.colorScheme.outlineVariant
                    )

                    // 通道 3：局域网共享 WebDAV
                    Column(
                        modifier = Modifier
                            .fillMaxWidth()
                            .padding(horizontal = 16.dp, vertical = 14.dp),
                        verticalArrangement = Arrangement.spacedBy(8.dp)
                    ) {
                        Row(
                            modifier = Modifier.fillMaxWidth(),
                            verticalAlignment = Alignment.CenterVertically
                        ) {
                            SemanticIconBadge(
                                icon = Icons.Outlined.WifiTethering,
                                tint = semantic.video,
                                containerColor = semantic.videoContainer
                            )
                            Spacer(modifier = Modifier.width(12.dp))
                            Column(modifier = Modifier.weight(1f)) {
                                Text("局域网共享", style = MaterialTheme.typography.titleSmall)
                                Text(
                                    if (status.lan.active && lanPreviewBase.isNotBlank()) lanPreviewBase else "同 Wi-Fi 供电视或电脑访问",
                                    style = MaterialTheme.typography.bodySmall.merge(TabularNumberStyle),
                                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                                    maxLines = 1,
                                    overflow = TextOverflow.Ellipsis
                                )
                            }
                            Switch(
                                checked = status.lan.active,
                                enabled = !state.isMutating,
                                onCheckedChange = { enable ->
                                    if (!enable) {
                                        vm.updateLanSharing(
                                            enabled = false,
                                            successHint = "已关闭局域网共享"
                                        )
                                    } else {
                                        val ip = selectedLanIp.trim()
                                        val p = lanPortInput.toIntOrNull()
                                        if (ip.isEmpty()) {
                                            vm.reportAdvancedConfigError("未检测到可用局域网 IP，请先连接 Wi-Fi 或展开「高级设置」手动填写")
                                        } else if (p == null || p !in 1024..65535) {
                                            vm.reportAdvancedConfigError("局域网共享端口无效（需在 1024～65535 之间），请展开「高级设置」调整")
                                        } else if (status.webdav.enabled && p == status.webdav.port) {
                                            vm.reportAdvancedConfigError("局域网共享端口 $p 与本机 WebDAV 端口冲突，请展开「高级设置」修改端口")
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
                        if (status.lan.active) {
                            Row(
                                modifier = Modifier.fillMaxWidth(),
                                verticalAlignment = Alignment.CenterVertically
                            ) {
                                val keyText = when {
                                    status.lan.basicKey.isBlank() -> "自动生成强口令"
                                    state.showLanPassword -> status.lan.basicKey
                                    else -> "••••••••"
                                }
                                Text(
                                    "账号 ${status.lan.basicUser.ifBlank { "rockpan" }} · 口令 $keyText",
                                    style = MaterialTheme.typography.bodySmall.merge(TabularNumberStyle),
                                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                                    maxLines = 1,
                                    overflow = TextOverflow.Ellipsis,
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
                            FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                                OutlinedButton(
                                    enabled = lanPreviewBase.isNotBlank(),
                                    onClick = {
                                        clipboard.setText(AnnotatedString(lanPreviewBase))
                                        onFeedback("已复制局域网共享地址")
                                    },
                                    shape = MaterialTheme.shapes.small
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
                                        onFeedback("已复制局域网连接信息")
                                    },
                                    shape = MaterialTheme.shapes.small
                                ) {
                                    Text("复制账号口令")
                                }
                            }
                        }
                    }

                    HorizontalDivider(
                        modifier = Modifier.padding(start = 64.dp),
                        color = MaterialTheme.colorScheme.outlineVariant
                    )

                    // 通道 4：Root FUSE 真本地目录
                    Column(
                        modifier = Modifier
                            .fillMaxWidth()
                            .padding(horizontal = 16.dp, vertical = 14.dp),
                        verticalArrangement = Arrangement.spacedBy(6.dp)
                    ) {
                        Row(
                            modifier = Modifier.fillMaxWidth(),
                            verticalAlignment = Alignment.CenterVertically
                        ) {
                            SemanticIconBadge(
                                icon = Icons.Outlined.Terminal,
                                tint = semantic.code,
                                containerColor = semantic.codeContainer
                            )
                            Spacer(modifier = Modifier.width(12.dp))
                            Column(modifier = Modifier.weight(1f)) {
                                Text("Root 真本地目录", style = MaterialTheme.typography.titleSmall)
                                val rootLabel = when {
                                    !fuse.rootAvailable -> "未检测到 Root（免 Root 通道可用）"
                                    !fuse.fuseBinaryReady -> "${fuse.rootProvider} 就绪 · 缺少 FUSE 组件"
                                    !fuse.fuseDevicePresent -> "${fuse.rootProvider} 就绪 · 内核未开放 /dev/fuse"
                                    fuse.isMounted -> "已挂载至 ${fuse.mountedPath}"
                                    else -> "${fuse.rootProvider} 已就绪，可一键开启"
                                }
                                Text(
                                    rootLabel,
                                    style = MaterialTheme.typography.bodySmall,
                                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                                    maxLines = 2,
                                    overflow = TextOverflow.Ellipsis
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
                    }
                }
            }
        }

        // 三、单盘挂载与读写控制
        item(key = "mount_drives_header") {
            Text(
                "网盘挂载与目录名（${status.drives.size}）",
                style = MaterialTheme.typography.titleSmall.merge(TabularNumberStyle),
                color = MaterialTheme.colorScheme.onSurfaceVariant,
                modifier = Modifier.padding(start = 4.dp)
            )
        }
        if (state.isLoading && status.drives.isEmpty()) {
            item(key = "mount_drives_loading") {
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
            item(key = "mount_drives_empty") {
                Text(
                    "暂无可挂载网盘，请先添加网盘账号。",
                    style = MaterialTheme.typography.bodySmall,
                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                    modifier = Modifier.padding(horizontal = 4.dp)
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

        // 四、默认折叠的高级设置区（统一收纳端口、网卡 IP、.nomedia、写入缓存阈值与僵死挂载清理）
        item(key = "mount_advanced_card") {
            val hasAdvError = !state.advancedConfigError.isNullOrBlank()
            RockPanSurfaceCard(shape = MaterialTheme.shapes.large) {
                Column(modifier = Modifier.fillMaxWidth()) {
                    Row(
                        modifier = Modifier
                            .fillMaxWidth()
                            .clickable { advancedExpanded = !advancedExpanded }
                            .padding(horizontal = 16.dp, vertical = 14.dp),
                        verticalAlignment = Alignment.CenterVertically
                    ) {
                        SemanticIconBadge(
                            icon = if (hasAdvError) Icons.Outlined.WarningAmber else Icons.Outlined.Tune,
                            tint = if (hasAdvError) MaterialTheme.colorScheme.error else semantic.other,
                            containerColor = if (hasAdvError) MaterialTheme.colorScheme.errorContainer else semantic.otherContainer
                        )
                        Spacer(modifier = Modifier.width(12.dp))
                        Column(modifier = Modifier.weight(1f)) {
                            Row(
                                verticalAlignment = Alignment.CenterVertically,
                                horizontalArrangement = Arrangement.spacedBy(8.dp)
                            ) {
                                Text("高级设置", style = MaterialTheme.typography.titleSmall)
                                if (hasAdvError) {
                                    Surface(
                                        shape = RoundedCornerShape(999.dp),
                                        color = MaterialTheme.colorScheme.errorContainer
                                    ) {
                                        Text(
                                            text = "配置异常",
                                            style = MaterialTheme.typography.labelSmall,
                                            color = MaterialTheme.colorScheme.onErrorContainer,
                                            modifier = Modifier.padding(horizontal = 8.dp, vertical = 2.dp)
                                        )
                                    }
                                }
                            }
                            Text(
                                text = if (hasAdvError) {
                                    state.advancedConfigError.orEmpty()
                                } else {
                                    "端口、网卡 IP、挂载路径、.nomedia 与写入缓存"
                                },
                                style = MaterialTheme.typography.bodySmall,
                                color = if (hasAdvError) MaterialTheme.colorScheme.error else MaterialTheme.colorScheme.onSurfaceVariant,
                                maxLines = 2,
                                overflow = TextOverflow.Ellipsis
                            )
                        }
                        Icon(
                            imageVector = if (advancedExpanded) Icons.Outlined.ExpandLess else Icons.Outlined.ExpandMore,
                            contentDescription = if (advancedExpanded) "收起高级设置" else "展开高级设置",
                            tint = if (hasAdvError) MaterialTheme.colorScheme.error else MaterialTheme.colorScheme.onSurfaceVariant
                        )
                    }

                    if (hasAdvError) {
                        Row(
                            modifier = Modifier
                                .fillMaxWidth()
                                .padding(start = 16.dp, end = 16.dp, bottom = 8.dp),
                            horizontalArrangement = Arrangement.spacedBy(8.dp),
                            verticalAlignment = Alignment.CenterVertically
                        ) {
                            if (!advancedExpanded) {
                                TextButton(
                                    onClick = { advancedExpanded = true },
                                    modifier = Modifier.heightIn(min = 48.dp)
                                ) {
                                    Text("展开排查")
                                }
                            }
                            if (state.canRetryAdvancedConfig) {
                                TextButton(
                                    enabled = !state.isMutating,
                                    onClick = { vm.retryLastAdvancedConfig() },
                                    modifier = Modifier.heightIn(min = 48.dp)
                                ) {
                                    Text("重试保存")
                                }
                            }
                            TextButton(
                                onClick = { vm.clearAdvancedConfigError() },
                                modifier = Modifier.heightIn(min = 48.dp)
                            ) {
                                Text("忽略", color = MaterialTheme.colorScheme.onSurfaceVariant)
                            }
                        }
                    }

                    AnimatedVisibility(visible = advancedExpanded) {
                        Column(
                            modifier = Modifier
                                .fillMaxWidth()
                                .padding(start = 16.dp, end = 16.dp, bottom = 16.dp),
                            verticalArrangement = Arrangement.spacedBy(12.dp)
                        ) {
                            HorizontalDivider(color = MaterialTheme.colorScheme.outlineVariant)

                            // 本机 WebDAV 端口与口令重置
                            Text(
                                "本机 WebDAV（127.0.0.1）",
                                style = MaterialTheme.typography.labelLarge,
                                color = MaterialTheme.colorScheme.onSurface
                            )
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
                                            "已更新本机 WebDAV 端口为 $p"
                                        )
                                    },
                                    shape = MaterialTheme.shapes.small,
                                    modifier = Modifier.heightIn(min = 48.dp)
                                ) {
                                    Text("应用")
                                }
                            }
                            TextButton(
                                enabled = !state.isMutating,
                                onClick = {
                                    vm.updateConfig(
                                        LocalMountConfigRequest(rotateWebdavKey = true),
                                        "已重置本机 WebDAV 口令"
                                    )
                                },
                                modifier = Modifier.heightIn(min = 48.dp)
                            ) {
                                Text("重置本机 WebDAV 口令")
                            }

                            HorizontalDivider(color = MaterialTheme.colorScheme.outlineVariant)

                            // 局域网共享网卡 IP 与端口
                            Text(
                                "局域网共享参数",
                                style = MaterialTheme.typography.labelLarge,
                                color = MaterialTheme.colorScheme.onSurface
                            )
                            if (status.lan.candidateIps.isNotEmpty()) {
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
                                    label = { Text("监听内网 IP") },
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
                                    label = { Text("共享端口（避开 ${status.webdav.port}）") },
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
                                                successHint = "已更新局域网监听为 $selectedLanIp:$p"
                                            )
                                        } else {
                                            onFeedback("已保存局域网 IP 与端口，开启开关即可生效")
                                        }
                                    },
                                    shape = MaterialTheme.shapes.small,
                                    modifier = Modifier.heightIn(min = 48.dp)
                                ) {
                                    Text("应用")
                                }
                            }
                            if (status.lan.active || status.lan.hasCredential) {
                                TextButton(
                                    enabled = !state.isMutating && selectedLanIp.isNotBlank(),
                                    onClick = {
                                        val p = lanPortInput.toIntOrNull() ?: initialLanPort
                                        vm.updateLanSharing(
                                            enabled = true,
                                            bindIp = selectedLanIp,
                                            port = p,
                                            rotateCredential = true,
                                            successHint = "已重置局域网共享口令"
                                        )
                                    },
                                    modifier = Modifier.heightIn(min = 48.dp)
                                ) {
                                    Text("重置局域网强口令")
                                }
                            }
                            if (status.lan.sourceCodeNotice.isNotBlank()) {
                                Text(
                                    status.lan.sourceCodeNotice,
                                    style = MaterialTheme.typography.bodySmall,
                                    color = MaterialTheme.colorScheme.onSurfaceVariant
                                )
                            }

                            HorizontalDivider(color = MaterialTheme.colorScheme.outlineVariant)

                            // Root FUSE 高级参数
                            Text(
                                "Root FUSE 参数",
                                style = MaterialTheme.typography.labelLarge,
                                color = MaterialTheme.colorScheme.onSurface
                            )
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
                                    Text("注入 .nomedia 隔绝媒体扫描", style = MaterialTheme.typography.bodyMedium)
                                    Text(
                                        "防止系统相册扫描云盘产生额外流量",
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
                                            if (it) "已开启 .nomedia（下次挂载生效）" else "已关闭 .nomedia（下次挂载生效）"
                                        )
                                    }
                                )
                            }
                            Text(
                                "写入缓存上限（≤${status.fuse.syncThresholdMb} MB 同步直写，>${status.fuse.syncThresholdMb} MB 异步队列）",
                                style = MaterialTheme.typography.bodySmall.merge(TabularNumberStyle),
                                color = MaterialTheme.colorScheme.onSurfaceVariant
                            )
                            FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                                listOf(512, 1024, 2048, 4096).forEach { mb ->
                                    FilterChip(
                                        selected = status.fuse.writeCacheMb == mb,
                                        onClick = {
                                            vm.updateConfig(
                                                LocalMountConfigRequest(fuseWriteCacheMb = mb),
                                                "写入缓存上限已设为 ${if (mb >= 1024) "${mb / 1024} GB" else "$mb MB"}"
                                            )
                                        },
                                        label = {
                                            Text(
                                                if (mb >= 1024) "${mb / 1024} GB" else "$mb MB",
                                                style = TabularNumberStyle
                                            )
                                        }
                                    )
                                }
                            }
                            Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                                Button(
                                    enabled = !state.isMutating,
                                    onClick = {
                                        vm.updateConfig(
                                            LocalMountConfigRequest(fuseRootDir = rootDirInput.trim()),
                                            "已保存挂载根目录"
                                        )
                                    },
                                    shape = MaterialTheme.shapes.small,
                                    modifier = Modifier
                                        .weight(1f)
                                        .heightIn(min = 48.dp)
                                ) {
                                    Text("保存路径")
                                }
                                if (fuse.rootAvailable) {
                                    OutlinedButton(
                                        enabled = !state.isMutating && !fuse.busy,
                                        onClick = { vm.cleanupStaleMounts() },
                                        shape = MaterialTheme.shapes.small,
                                        modifier = Modifier
                                            .weight(1f)
                                            .heightIn(min = 48.dp)
                                    ) {
                                        Text("清理僵死挂载")
                                    }
                                }
                            }
                        }
                    }
                }
            }
        }

        item(key = "mount_bottom_spacer") { Spacer(modifier = Modifier.height(16.dp)) }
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
                            label = { Text("填充：$suggested", maxLines = 1, overflow = TextOverflow.Ellipsis) }
                        )
                    }
                    Text(
                        text = "FUSE：$previewFusePath\nWebDAV：$previewWebDav",
                        style = MaterialTheme.typography.bodySmall.merge(TabularNumberStyle),
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                        maxLines = 2,
                        overflow = TextOverflow.Ellipsis
                    )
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
                    Text("保存目录名")
                }
            },
            dismissButton = {
                TextButton(
                    onClick = { renamingDrive = null },
                    modifier = Modifier.heightIn(min = 48.dp)
                ) {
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
    RockPanSurfaceCard(shape = MaterialTheme.shapes.medium) {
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
                            if (drive.isCrypt) append(" · 加密")
                            if (drive.isTempShare) append(" · 只读")
                            else if (drive.readOnly) append(" · 只读")
                            else append(" · 读写")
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
                        fuseMounted -> "${fuseRootDir.trimEnd('/')}/${drive.fuseSubdir}"
                        lanActive && drive.lanWebdavUrl.isNotBlank() -> drive.lanWebdavUrl
                        else -> drive.webdavUrl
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
                        label = { Text("只读") }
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
