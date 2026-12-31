package io.rockpan.app.ui.screens.transfers

import android.Manifest
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.net.Uri
import android.os.Build
import android.os.Environment
import android.provider.Settings
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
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
import androidx.compose.foundation.lazy.LazyRow
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.outlined.Add
import androidx.compose.material.icons.outlined.ArrowDownward
import androidx.compose.material.icons.outlined.ArrowUpward
import androidx.compose.material.icons.outlined.Backup
import androidx.compose.material.icons.outlined.CheckCircle
import androidx.compose.material.icons.outlined.CleaningServices
import androidx.compose.material.icons.outlined.Close
import androidx.compose.material.icons.outlined.DeleteOutline
import androidx.compose.material.icons.outlined.Folder
import androidx.compose.material.icons.outlined.Pause
import androidx.compose.material.icons.outlined.PlayArrow
import androidx.compose.material.icons.outlined.Speed
import androidx.compose.material.icons.outlined.SwapHoriz
import androidx.compose.material.icons.outlined.Tune
import androidx.compose.material.icons.outlined.WarningAmber
import androidx.compose.material.icons.outlined.WifiOff
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Button
import androidx.compose.material3.Card
import androidx.compose.material3.CardDefaults
import androidx.compose.material3.Checkbox
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.ExposedDropdownMenuBox
import androidx.compose.material3.ExposedDropdownMenuDefaults
import androidx.compose.material3.FilterChip
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.MenuAnchorType
import androidx.compose.material3.ModalBottomSheet
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.SegmentedButton
import androidx.compose.material3.SegmentedButtonDefaults
import androidx.compose.material3.SingleChoiceSegmentedButtonRow
import androidx.compose.material3.Surface
import androidx.compose.material3.Switch
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.VerticalDivider
import androidx.compose.material3.pulltorefresh.PullToRefreshBox
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.core.content.ContextCompat
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.LifecycleEventObserver
import androidx.lifecycle.compose.LocalLifecycleOwner
import io.rockpan.app.data.model.DriveEntityDto
import io.rockpan.app.data.model.XferTaskItemDto
import io.rockpan.app.ui.components.InfoHelpButton
import io.rockpan.app.ui.components.RockPanEmptyView
import io.rockpan.app.ui.components.RockPanErrorView
import io.rockpan.app.ui.components.RockPanLoadingView
import io.rockpan.app.ui.components.RockPanSurfaceCard
import io.rockpan.app.ui.theme.TabularNumberStyle
import io.rockpan.app.ui.theme.resolveDriveBrand
import io.rockpan.app.ui.theme.semanticColors
import io.rockpan.app.utils.formatByteSize
import io.rockpan.app.utils.formatMiddleEllipsis
import io.rockpan.app.utils.formatRelativeTime
import io.rockpan.app.utils.formatTransferRate
import kotlinx.coroutines.delay
import kotlinx.coroutines.isActive

/**
 * 纯原生 Material 3 传输中心与手机相册自动备份管理页。
 */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun TransfersScreen(
    state: TransfersUiState,
    drives: List<DriveEntityDto>,
    viewModel: TransfersViewModel,
    onOpenAddDrive: () -> Unit,
    onOpenOneWayBackup: () -> Unit = {},
    onOpenTwoWaySync: () -> Unit = {},
    isWideLayout: Boolean = false,
    modifier: Modifier = Modifier
) {
    val context = LocalContext.current
    val lifecycleOwner = LocalLifecycleOwner.current

    var storageGranted by remember { mutableStateOf(hasPhotoBackupStorageAccess(context)) }
    val storagePermLauncher = rememberLauncherForActivityResult(
        contract = ActivityResultContracts.RequestPermission()
    ) {
        storageGranted = hasPhotoBackupStorageAccess(context)
    }

    val eligibleDrives = remember(drives) { eligiblePhotoBackupDrives(drives) }
    LaunchedEffect(eligibleDrives) {
        val firstId = eligibleDrives.firstOrNull()?.id.orEmpty()
        if (firstId.isNotEmpty()) {
            viewModel.ensureDefaultPhotoDrive(firstId)
        }
    }

    DisposableEffect(lifecycleOwner) {
        val observer = LifecycleEventObserver { _, event ->
            if (event == Lifecycle.Event.ON_RESUME) {
                storageGranted = hasPhotoBackupStorageAccess(context)
            }
        }
        lifecycleOwner.lifecycle.addObserver(observer)
        onDispose {
            lifecycleOwner.lifecycle.removeObserver(observer)
        }
    }

    // 自适应队列轮询：有活跃任务 1.5s，空闲 5s；平板双栏下队列常驻可见，持续保持轮询
    LaunchedEffect(state.activeSection, state.hasActiveTasks, isWideLayout) {
        if (!isWideLayout && state.activeSection != TransfersSection.QUEUE) return@LaunchedEffect
        while (isActive) {
            delay(if (state.hasActiveTasks) 1_500L else 5_000L)
            viewModel.refreshQueueOnly()
        }
    }

    val onRequestStorage: () -> Unit = {
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.R) {
            openAllFilesAccessSettings(context)
        } else {
            storagePermLauncher.launch(Manifest.permission.READ_EXTERNAL_STORAGE)
        }
    }

    if (isWideLayout) {
        Row(modifier = modifier.fillMaxSize()) {
            TransferQueueContent(
                state = state,
                viewModel = viewModel,
                modifier = Modifier
                    .weight(1.1f)
                    .fillMaxSize()
            )
            VerticalDivider()
            PhotoBackupContent(
                state = state,
                eligibleDrives = eligibleDrives,
                storageGranted = storageGranted,
                onRequestStorage = onRequestStorage,
                onOpenAddDrive = onOpenAddDrive,
                onOpenOneWayBackup = onOpenOneWayBackup,
                onOpenTwoWaySync = onOpenTwoWaySync,
                viewModel = viewModel,
                modifier = Modifier
                    .weight(0.9f)
                    .fillMaxSize()
            )
        }
    } else {
        Column(modifier = modifier.fillMaxSize()) {
            // 顶部分段切换：传输队列 / 相册备份
            Box(
                modifier = Modifier
                    .fillMaxWidth()
                    .padding(horizontal = 16.dp, vertical = 8.dp)
            ) {
                SingleChoiceSegmentedButtonRow(modifier = Modifier.fillMaxWidth()) {
                    TransfersSection.entries.forEachIndexed { idx, section ->
                        SegmentedButton(
                            shape = SegmentedButtonDefaults.itemShape(idx, TransfersSection.entries.size),
                            selected = state.activeSection == section,
                            onClick = { viewModel.selectSection(section) }
                        ) {
                            Text(section.label, maxLines = 1, overflow = TextOverflow.Ellipsis)
                        }
                    }
                }
            }

            when (state.activeSection) {
                TransfersSection.QUEUE -> TransferQueueContent(
                    state = state,
                    viewModel = viewModel,
                    modifier = Modifier.weight(1f)
                )

                TransfersSection.PHOTO_BACKUP -> PhotoBackupContent(
                    state = state,
                    eligibleDrives = eligibleDrives,
                    storageGranted = storageGranted,
                    onRequestStorage = onRequestStorage,
                    onOpenAddDrive = onOpenAddDrive,
                    onOpenOneWayBackup = onOpenOneWayBackup,
                    onOpenTwoWaySync = onOpenTwoWaySync,
                    viewModel = viewModel,
                    modifier = Modifier.weight(1f)
                )
            }
        }
    }

    if (state.showSettingsSheet) {
        GlobalRateAndNetworkSheet(
            state = state,
            onDismiss = { viewModel.setShowSettingsSheet(false) },
            onToggleWifiOnly = { viewModel.setWifiOnly(it) },
            onSaveLimits = { upBps, downBps -> viewModel.saveGlobalLimits(upBps, downBps) }
        )
    }

    val limitTask = state.pendingLimitTask
    if (limitTask != null) {
        TaskRateLimitDialog(
            task = limitTask,
            onDismiss = { viewModel.setPendingLimitTask(null) },
            onConfirm = { bps -> viewModel.saveTaskLimit(limitTask.id, bps) }
        )
    }

    val deleteTask = state.pendingDeleteTask
    if (deleteTask != null) {
        DeleteTransferTaskDialog(
            task = deleteTask,
            onDismiss = { viewModel.setPendingDeleteTask(null) },
            onConfirm = { deleteTemp -> viewModel.deleteTask(deleteTask.id, deleteTemp) }
        )
    }
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
private fun TransferQueueContent(
    state: TransfersUiState,
    viewModel: TransfersViewModel,
    modifier: Modifier = Modifier
) {
    if (state.isLoading && state.tasks.isEmpty()) {
        RockPanLoadingView(message = "正在读取传输队列...", modifier = modifier)
        return
    }
    if (state.errorMessage != null && state.tasks.isEmpty()) {
        RockPanErrorView(
            title = "加载传输队列失败",
            message = state.errorMessage,
            onRetry = { viewModel.refreshAll(isRefresh = false) },
            modifier = modifier
        )
        return
    }

    val filteredTasks = remember(state.tasks, state.filter) {
        filterTransferTasks(state.tasks, state.filter)
    }

    PullToRefreshBox(
        isRefreshing = state.isRefreshing,
        onRefresh = { viewModel.refreshAll(isRefresh = true) },
        modifier = modifier
    ) {
        LazyColumn(
            modifier = Modifier.fillMaxSize(),
            contentPadding = PaddingValues(horizontal = 16.dp, vertical = 8.dp),
            verticalArrangement = Arrangement.spacedBy(10.dp)
        ) {
            // 实时速率与速度档位卡片
            item(key = "summary_card") {
                TransferSummaryCard(
                    state = state,
                    onSelectTier = { viewModel.setSpeedTier(it) },
                    onOpenSettings = { viewModel.setShowSettingsSheet(true) },
                    onClearDone = { viewModel.clearDoneTasks() }
                )
            }

            // 仅 Wi-Fi 拦截提示
            if (state.networkPolicy.blocked || state.networkPolicy.pausedByNetwork) {
                item(key = "wifi_blocked_banner") {
                    Surface(
                        shape = RoundedCornerShape(14.dp),
                        color = MaterialTheme.colorScheme.tertiaryContainer,
                        modifier = Modifier.fillMaxWidth()
                    ) {
                        Row(
                            modifier = Modifier.padding(horizontal = 14.dp, vertical = 10.dp),
                            verticalAlignment = Alignment.CenterVertically
                        ) {
                            Icon(
                                imageVector = Icons.Outlined.WifiOff,
                                contentDescription = null,
                                tint = MaterialTheme.colorScheme.onTertiaryContainer,
                                modifier = Modifier.size(20.dp)
                            )
                            Spacer(modifier = Modifier.width(10.dp))
                            Column(modifier = Modifier.weight(1f)) {
                                Text(
                                    text = "仅 Wi-Fi 守卫已暂停传输",
                                    style = MaterialTheme.typography.labelLarge,
                                    color = MaterialTheme.colorScheme.onTertiaryContainer
                                )
                                Text(
                                    text = "当前网络：${networkTypeLabel(state.networkPolicy.networkType, state.networkPolicy.metered)}",
                                    style = MaterialTheme.typography.bodySmall,
                                    color = MaterialTheme.colorScheme.onTertiaryContainer.copy(alpha = 0.85f)
                                )
                            }
                            TextButton(
                                onClick = { viewModel.setWifiOnly(false) },
                                modifier = Modifier.heightIn(min = 48.dp)
                            ) {
                                Text("允许流量")
                            }
                        }
                    }
                }
            }

            // 状态筛选栏
            item(key = "filter_chips") {
                LazyRow(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    items(TransferFilter.entries, key = { it.name }) { filter ->
                        val count = when (filter) {
                            TransferFilter.ALL -> state.tasks.size
                            TransferFilter.ACTIVE -> state.tasks.count { isActiveTransferStatus(it.status) }
                            TransferFilter.DONE -> state.doneCount
                            TransferFilter.FAILED -> state.tasks.count { it.status.equals("failed", ignoreCase = true) }
                        }
                        FilterChip(
                            selected = state.filter == filter,
                            onClick = { viewModel.selectFilter(filter) },
                            label = {
                                Text(
                                    "${filter.label} ($count)",
                                    style = MaterialTheme.typography.labelLarge.merge(TabularNumberStyle)
                                )
                            }
                        )
                    }
                }
            }

            if (filteredTasks.isEmpty()) {
                item(key = "empty_queue") {
                    RockPanEmptyView(
                        title = if (state.tasks.isEmpty()) "暂无传输任务" else "该筛选下暂无任务",
                        subtitle = if (state.tasks.isEmpty()) {
                            "在「文件」页下载或上传大文件后，可在此实时查看断点进度、限速与暂停恢复。"
                        } else {
                            "切换上方状态标签查看全部任务。"
                        },
                        icon = Icons.Outlined.SwapHoriz,
                        modifier = Modifier
                            .fillMaxWidth()
                            .padding(vertical = 36.dp)
                    )
                }
            } else {
                items(filteredTasks, key = { it.id }) { task ->
                    TransferTaskCard(
                        task = task,
                        onPause = { viewModel.pauseTask(task.id) },
                        onResume = { viewModel.resumeTask(task.id) },
                        onSetLimit = { viewModel.setPendingLimitTask(task) },
                        onDelete = { viewModel.setPendingDeleteTask(task) }
                    )
                }
            }
        }
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun TransferSummaryCard(
    state: TransfersUiState,
    onSelectTier: (String) -> Unit,
    onOpenSettings: () -> Unit,
    onClearDone: () -> Unit
) {
    val activeCount = state.summary.activeDownloads + state.summary.activeUploads
    RockPanSurfaceCard(shape = MaterialTheme.shapes.large) {
        Column(
            modifier = Modifier
                .fillMaxWidth()
                .padding(16.dp),
            verticalArrangement = Arrangement.spacedBy(10.dp)
        ) {
            Row(
                modifier = Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.SpaceBetween,
                verticalAlignment = Alignment.CenterVertically
            ) {
                Row(
                    horizontalArrangement = Arrangement.spacedBy(16.dp),
                    verticalAlignment = Alignment.CenterVertically
                ) {
                    Column {
                        Text(
                            text = "↓ ${formatTransferRate(state.summary.totalDownloadBps)}",
                            style = MaterialTheme.typography.titleMedium.merge(TabularNumberStyle),
                            color = MaterialTheme.colorScheme.primary
                        )
                        Text(
                            text = "下行 · ${state.summary.activeDownloads} 活跃",
                            style = MaterialTheme.typography.labelSmall,
                            color = MaterialTheme.colorScheme.onSurfaceVariant
                        )
                    }
                    Column {
                        Text(
                            text = "↑ ${formatTransferRate(state.summary.totalUploadBps)}",
                            style = MaterialTheme.typography.titleMedium.merge(TabularNumberStyle),
                            color = MaterialTheme.colorScheme.secondary
                        )
                        Text(
                            text = "上行 · ${state.summary.activeUploads} 活跃",
                            style = MaterialTheme.typography.labelSmall,
                            color = MaterialTheme.colorScheme.onSurfaceVariant
                        )
                    }
                }
                Row(verticalAlignment = Alignment.CenterVertically) {
                    if (state.doneCount > 0) {
                        IconButton(onClick = onClearDone) {
                            Icon(Icons.Outlined.CleaningServices, contentDescription = "清理已完成任务")
                        }
                    }
                    IconButton(onClick = onOpenSettings) {
                        Icon(Icons.Outlined.Tune, contentDescription = "限速与网络策略")
                    }
                }
            }

            // 速率档位改用轻盈胶囊芯片，彻底消除与顶层切换的双层 SegmentedButton 堆叠
            val tiers = listOf("eco" to "节能", "normal" to "均衡", "turbo" to "极速")
            Row(
                modifier = Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.SpaceBetween
            ) {
                FlowRow(horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                    tiers.forEach { (key, label) ->
                        FilterChip(
                            selected = state.speedTier.equals(key, ignoreCase = true),
                            onClick = { onSelectTier(key) },
                            label = { Text(label) }
                        )
                    }
                }
                Text(
                    text = if (state.networkPolicy.wifiOnly) "仅 Wi-Fi" else "不限网络",
                    style = MaterialTheme.typography.labelMedium,
                    color = if (state.networkPolicy.wifiOnly) MaterialTheme.colorScheme.primary else MaterialTheme.colorScheme.onSurfaceVariant
                )
            }

            Text(
                text = "活跃 $activeCount 任务 · 分片并发 ${state.activeChunkWorkers}",
                style = MaterialTheme.typography.labelSmall.merge(TabularNumberStyle),
                color = MaterialTheme.colorScheme.onSurfaceVariant
            )
        }
    }
}

@Composable
private fun TransferTaskCard(
    task: XferTaskItemDto,
    onPause: () -> Unit,
    onResume: () -> Unit,
    onSetLimit: () -> Unit,
    onDelete: () -> Unit
) {
    val fileName = extractTransferFileName(task)
    val progress = computeTaskProgress(task.doneBytes, task.totalBytes)
    val isRunning = task.status.equals("running", ignoreCase = true)
    val isQueued = task.status.equals("queued", ignoreCase = true)
    val isPaused = task.status.equals("paused", ignoreCase = true)
    val isFailed = task.status.equals("failed", ignoreCase = true)
    val isDone = task.status.equals("done", ignoreCase = true)
    val dirIcon = when (task.direction.lowercase()) {
        "download" -> Icons.Outlined.ArrowDownward
        "upload" -> Icons.Outlined.ArrowUpward
        else -> Icons.Outlined.SwapHoriz
    }
    val dirTint = when (task.direction.lowercase()) {
        "download" -> MaterialTheme.colorScheme.primary
        "upload" -> MaterialTheme.colorScheme.secondary
        else -> MaterialTheme.colorScheme.tertiary
    }

    RockPanSurfaceCard(shape = MaterialTheme.shapes.large) {
        Column(
            modifier = Modifier
                .fillMaxWidth()
                .padding(start = 14.dp, end = 6.dp, top = 14.dp, bottom = 6.dp),
            verticalArrangement = Arrangement.spacedBy(8.dp)
        ) {
            Row(
                verticalAlignment = Alignment.CenterVertically,
                modifier = Modifier.padding(end = 8.dp)
            ) {
                Box(
                    modifier = Modifier
                        .size(36.dp)
                        .background(dirTint.copy(alpha = 0.14f), RoundedCornerShape(10.dp)),
                    contentAlignment = Alignment.Center
                ) {
                    Icon(dirIcon, contentDescription = null, tint = dirTint, modifier = Modifier.size(20.dp))
                }
                Spacer(modifier = Modifier.width(10.dp))
                Column(modifier = Modifier.weight(1f)) {
                    Text(
                        text = formatMiddleEllipsis(fileName, 26),
                        style = MaterialTheme.typography.titleSmall,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis
                    )
                    Text(
                        text = buildString {
                            append(transferDirectionLabel(task.direction))
                            append(" · ")
                            append(transferStatusLabel(task))
                            if (task.totalChunks > 1) {
                                append(" · 分片 ")
                                append(task.doneChunks)
                                append("/")
                                append(task.totalChunks)
                            }
                        },
                        style = MaterialTheme.typography.labelSmall.merge(TabularNumberStyle),
                        color = when {
                            isFailed -> MaterialTheme.colorScheme.error
                            task.pausedByNetwork -> MaterialTheme.colorScheme.tertiary
                            else -> MaterialTheme.colorScheme.onSurfaceVariant
                        }
                    )
                }
                if (task.limitBps > 0L) {
                    Surface(
                        shape = RoundedCornerShape(6.dp),
                        color = MaterialTheme.colorScheme.surfaceVariant
                    ) {
                        Text(
                            text = "限 ${formatTransferRate(task.limitBps)}",
                            style = MaterialTheme.typography.labelSmall.merge(TabularNumberStyle),
                            modifier = Modifier.padding(horizontal = 6.dp, vertical = 2.dp)
                        )
                    }
                }
            }

            if (!isDone) {
                LinearProgressIndicator(
                    progress = { progress },
                    modifier = Modifier
                        .fillMaxWidth()
                        .height(5.dp)
                )
            }

            Row(
                modifier = Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.SpaceBetween,
                verticalAlignment = Alignment.CenterVertically
            ) {
                val meta = buildString {
                    if (task.totalBytes > 0L) {
                        append(formatByteSize(task.doneBytes))
                        append(" / ")
                        append(formatByteSize(task.totalBytes))
                    } else if (task.doneBytes > 0L) {
                        append(formatByteSize(task.doneBytes))
                    } else {
                        append("--")
                    }
                    if (isRunning && task.speedBps > 0L) {
                        append(" · ")
                        append(formatTransferRate(task.speedBps))
                    }
                    val eta = formatEtaSeconds(task.etaSec)
                    if (isRunning && eta.isNotEmpty()) {
                        append(" · 剩 ")
                        append(eta)
                    }
                }
                Text(
                    text = meta,
                    style = MaterialTheme.typography.labelSmall.merge(TabularNumberStyle),
                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                    modifier = Modifier.weight(1f)
                )
                Row(verticalAlignment = Alignment.CenterVertically) {
                    if (isRunning || isQueued) {
                        IconButton(onClick = onPause) {
                            Icon(Icons.Outlined.Pause, contentDescription = "暂停", modifier = Modifier.size(20.dp))
                        }
                    } else if (isPaused || isFailed) {
                        IconButton(onClick = onResume) {
                            Icon(Icons.Outlined.PlayArrow, contentDescription = "恢复", modifier = Modifier.size(20.dp))
                        }
                    }
                    if (!isDone) {
                        IconButton(onClick = onSetLimit) {
                            Icon(Icons.Outlined.Speed, contentDescription = "单任务限速", modifier = Modifier.size(20.dp))
                        }
                    }
                    IconButton(onClick = onDelete) {
                        Icon(
                            Icons.Outlined.DeleteOutline,
                            contentDescription = "删除任务",
                            tint = MaterialTheme.colorScheme.error,
                            modifier = Modifier.size(20.dp)
                        )
                    }
                }
            }

            if (isFailed && task.errMsg.isNotBlank()) {
                Text(
                    text = task.errMsg,
                    style = MaterialTheme.typography.bodySmall,
                    color = MaterialTheme.colorScheme.error,
                    maxLines = 2,
                    overflow = TextOverflow.Ellipsis
                )
            }
        }
    }
}

@OptIn(ExperimentalMaterial3Api::class, ExperimentalLayoutApi::class)
@Composable
private fun GlobalRateAndNetworkSheet(
    state: TransfersUiState,
    onDismiss: () -> Unit,
    onToggleWifiOnly: (Boolean) -> Unit,
    onSaveLimits: (Long, Long) -> Unit
) {
    var downText by remember(state.limits.globalDownloadBps) {
        mutableStateOf(bytesPerSecToMbpsInput(state.limits.globalDownloadBps))
    }
    var upText by remember(state.limits.globalUploadBps) {
        mutableStateOf(bytesPerSecToMbpsInput(state.limits.globalUploadBps))
    }
    var inputError by remember { mutableStateOf<String?>(null) }

    ModalBottomSheet(onDismissRequest = onDismiss) {
        Column(
            modifier = Modifier
                .fillMaxWidth()
                .padding(horizontal = 20.dp)
                .padding(bottom = 28.dp),
            verticalArrangement = Arrangement.spacedBy(12.dp)
        ) {
            Text("限速与网络策略", style = MaterialTheme.typography.titleLarge)

            Row(
                modifier = Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.SpaceBetween
            ) {
                Column(modifier = Modifier.weight(1f)) {
                    Text("仅在 Wi-Fi 下自动传输", style = MaterialTheme.typography.bodyLarge)
                    Text(
                        text = "当前网络：${networkTypeLabel(state.networkPolicy.networkType, state.networkPolicy.metered)}",
                        style = MaterialTheme.typography.bodySmall,
                        color = MaterialTheme.colorScheme.onSurfaceVariant
                    )
                }
                Switch(
                    checked = state.networkPolicy.wifiOnly,
                    onCheckedChange = onToggleWifiOnly
                )
            }

            HorizontalDivider()

            Text("全局下行限速（MB/s，留空或 0 不限速）", style = MaterialTheme.typography.labelLarge)
            OutlinedTextField(
                value = downText,
                onValueChange = { downText = it; inputError = null },
                label = { Text("下行上限 (MB/s)") },
                singleLine = true,
                keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Decimal),
                modifier = Modifier.fillMaxWidth()
            )
            FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                listOf("" to "不限速", "1" to "1 MB/s", "5" to "5 MB/s", "10" to "10 MB/s", "20" to "20 MB/s").forEach { (valText, label) ->
                    FilterChip(
                        selected = downText == valText,
                        onClick = { downText = valText; inputError = null },
                        label = { Text(label) }
                    )
                }
            }

            Text("全局上行限速（MB/s，留空或 0 不限速）", style = MaterialTheme.typography.labelLarge)
            OutlinedTextField(
                value = upText,
                onValueChange = { upText = it; inputError = null },
                label = { Text("上行上限 (MB/s)") },
                singleLine = true,
                keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Decimal),
                modifier = Modifier.fillMaxWidth()
            )
            FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                listOf("" to "不限速", "1" to "1 MB/s", "2" to "2 MB/s", "5" to "5 MB/s", "10" to "10 MB/s").forEach { (valText, label) ->
                    FilterChip(
                        selected = upText == valText,
                        onClick = { upText = valText; inputError = null },
                        label = { Text(label) }
                    )
                }
            }

            if (inputError != null) {
                Text(inputError.orEmpty(), style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.error)
            }

            Button(
                onClick = {
                    val downBps = mbpsInputToBytesPerSec(downText)
                    val upBps = mbpsInputToBytesPerSec(upText)
                    if (downBps == null || upBps == null) {
                        inputError = "请输入合法的非负数字（如 2 或 5.5）"
                    } else {
                        onSaveLimits(upBps, downBps)
                    }
                },
                modifier = Modifier.fillMaxWidth()
            ) {
                Text("保存限速设置")
            }
        }
    }
}

@Composable
private fun TaskRateLimitDialog(
    task: XferTaskItemDto,
    onDismiss: () -> Unit,
    onConfirm: (Long) -> Unit
) {
    var text by remember(task.id) { mutableStateOf(bytesPerSecToMbpsInput(task.limitBps)) }
    var err by remember { mutableStateOf<String?>(null) }

    AlertDialog(
        onDismissRequest = onDismiss,
        title = { Text("设置单任务限速") },
        text = {
            Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                Text(
                    formatMiddleEllipsis(extractTransferFileName(task), 28),
                    style = MaterialTheme.typography.bodyMedium,
                    color = MaterialTheme.colorScheme.onSurfaceVariant
                )
                OutlinedTextField(
                    value = text,
                    onValueChange = { text = it; err = null },
                    label = { Text("速率上限（MB/s，0 或空不限速）") },
                    singleLine = true,
                    keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Decimal),
                    modifier = Modifier.fillMaxWidth()
                )
                if (err != null) {
                    Text(err.orEmpty(), style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.error)
                }
            }
        },
        confirmButton = {
            Button(onClick = {
                val bps = mbpsInputToBytesPerSec(text)
                if (bps == null) {
                    err = "请输入合法的非负数字"
                } else {
                    onConfirm(bps)
                }
            }) {
                Text("应用")
            }
        },
        dismissButton = {
            TextButton(
                onClick = onDismiss,
                modifier = Modifier.heightIn(min = 48.dp)
            ) { Text("取消") }
        }
    )
}

@Composable
private fun DeleteTransferTaskDialog(
    task: XferTaskItemDto,
    onDismiss: () -> Unit,
    onConfirm: (Boolean) -> Unit
) {
    val isFinished = task.status.equals("done", ignoreCase = true)
    var deleteTemp by remember(task.id) { mutableStateOf(!isFinished) }

    AlertDialog(
        onDismissRequest = onDismiss,
        title = { Text("删除传输任务") },
        text = {
            Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                Text("确认移除「${formatMiddleEllipsis(extractTransferFileName(task), 28)}」？")
                if (!isFinished) {
                    Row(
                        verticalAlignment = Alignment.CenterVertically,
                        modifier = Modifier
                            .fillMaxWidth()
                            .clickable { deleteTemp = !deleteTemp }
                    ) {
                        Checkbox(checked = deleteTemp, onCheckedChange = { deleteTemp = it })
                        Text("同时删除未完成的临时分片 (.part)", style = MaterialTheme.typography.bodyMedium)
                    }
                }
            }
        },
        confirmButton = {
            Button(onClick = { onConfirm(deleteTemp) }) {
                Text("删除任务")
            }
        },
        dismissButton = {
            TextButton(
                onClick = onDismiss,
                modifier = Modifier.heightIn(min = 48.dp)
            ) { Text("取消") }
        }
    )
}

@OptIn(ExperimentalMaterial3Api::class, ExperimentalLayoutApi::class)
@Composable
private fun PhotoBackupContent(
    state: TransfersUiState,
    eligibleDrives: List<DriveEntityDto>,
    storageGranted: Boolean,
    onRequestStorage: () -> Unit,
    onOpenAddDrive: () -> Unit,
    onOpenOneWayBackup: () -> Unit,
    onOpenTwoWaySync: () -> Unit,
    viewModel: TransfersViewModel,
    modifier: Modifier = Modifier
) {
    val context = LocalContext.current
    val extRoot = remember {
        runCatching { Environment.getExternalStorageDirectory()?.absolutePath.orEmpty() }
            .getOrDefault("/storage/emulated/0")
    }
    val presetDirs = remember(extRoot) { buildPresetPhotoDirs(extRoot) }
    var driveMenuExpanded by remember { mutableStateOf(false) }

    LazyColumn(
        modifier = modifier.fillMaxSize(),
        contentPadding = PaddingValues(16.dp),
        verticalArrangement = Arrangement.spacedBy(12.dp)
    ) {
        // 存储权限提示卡
        if (!storageGranted) {
            item(key = "perm_card") {
                Surface(
                    shape = RoundedCornerShape(16.dp),
                    color = MaterialTheme.colorScheme.errorContainer,
                    modifier = Modifier.fillMaxWidth()
                ) {
                    Row(
                        modifier = Modifier.padding(14.dp),
                        verticalAlignment = Alignment.CenterVertically
                    ) {
                        Icon(
                            Icons.Outlined.WarningAmber,
                            contentDescription = null,
                            tint = MaterialTheme.colorScheme.onErrorContainer
                        )
                        Spacer(modifier = Modifier.width(10.dp))
                        Column(modifier = Modifier.weight(1f)) {
                            Text(
                                "需要相册与文件读取权限",
                                style = MaterialTheme.typography.labelLarge,
                                color = MaterialTheme.colorScheme.onErrorContainer
                            )
                            Text(
                                "授予后后台调度器才能扫描手机 DCIM / Pictures 并增量上传至网盘。",
                                style = MaterialTheme.typography.bodySmall,
                                color = MaterialTheme.colorScheme.onErrorContainer.copy(alpha = 0.9f)
                            )
                        }
                        Spacer(modifier = Modifier.width(8.dp))
                        Button(onClick = onRequestStorage) {
                            Text("去授权")
                        }
                    }
                }
            }
        }

        // 高级同步与备份入口 (A3-02/A3-03)
        item(key = "advanced_sync_backup_card") {
            RockPanSurfaceCard(shape = MaterialTheme.shapes.large) {
                Column(
                    modifier = Modifier
                        .fillMaxWidth()
                        .padding(14.dp),
                    verticalArrangement = Arrangement.spacedBy(8.dp)
                ) {
                    Row(
                        modifier = Modifier.fillMaxWidth(),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.SpaceBetween
                    ) {
                        Text("高级备份与同步", style = MaterialTheme.typography.titleSmall)
                        InfoHelpButton(
                            title = "高级备份与同步说明",
                            summary = "除手机相册自动备份外，还支持定时单向备份与双向冲突同步。",
                            bullets = listOf(
                                "单向增量备份：支持本机→云盘与云盘→云盘校验备份。",
                                "受控双向同步：三方基线比对，冲突默认保留双方副本。"
                            )
                        )
                    }
                    Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        OutlinedButton(
                            onClick = onOpenOneWayBackup,
                            shape = MaterialTheme.shapes.small,
                            modifier = Modifier
                                .weight(1f)
                                .heightIn(min = 48.dp)
                        ) {
                            Text("单向增量备份", maxLines = 1)
                        }
                        OutlinedButton(
                            onClick = onOpenTwoWaySync,
                            shape = MaterialTheme.shapes.small,
                            modifier = Modifier
                                .weight(1f)
                                .heightIn(min = 48.dp)
                        ) {
                            Text("受控双向同步", maxLines = 1)
                        }
                    }
                }
            }
        }

        // 状态与立即备份卡
        item(key = "photo_status_card") {
            val cfg = state.photoConfig
            RockPanSurfaceCard(shape = MaterialTheme.shapes.large) {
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
                        Row(verticalAlignment = Alignment.CenterVertically, modifier = Modifier.weight(1f)) {
                            Icon(
                                imageVector = if (cfg?.enabled == true) Icons.Outlined.CheckCircle else Icons.Outlined.Backup,
                                contentDescription = null,
                                tint = if (cfg?.enabled == true) MaterialTheme.semanticColors.success else MaterialTheme.colorScheme.onSurfaceVariant
                            )
                            Spacer(modifier = Modifier.width(8.dp))
                            Column {
                                Text("自动相册备份", style = MaterialTheme.typography.titleMedium)
                                val lastText = if (cfg != null && cfg.lastScanAt > 0L) {
                                    "上次：${formatRelativeTime(cfg.lastScanAt)} · 上传 ${cfg.uploadedCount} / 跳过 ${cfg.skippedCount}"
                                } else {
                                    "尚未扫描"
                                }
                                Text(
                                    lastText,
                                    style = MaterialTheme.typography.labelSmall.merge(TabularNumberStyle),
                                    color = MaterialTheme.colorScheme.onSurfaceVariant
                                )
                            }
                        }
                        Switch(
                            checked = state.editEnabled,
                            onCheckedChange = { c -> viewModel.updatePhotoForm { it.copy(editEnabled = c) } }
                        )
                    }

                    if (!cfg?.lastErr.isNullOrBlank()) {
                        Text(
                            text = cfg?.lastErr.orEmpty(),
                            style = MaterialTheme.typography.bodySmall,
                            color = MaterialTheme.colorScheme.error
                        )
                    }

                    Button(
                        onClick = { viewModel.runPhotoBackupNow() },
                        enabled = !state.isRunningPhoto && cfg != null,
                        shape = MaterialTheme.shapes.small,
                        modifier = Modifier
                            .fillMaxWidth()
                            .heightIn(min = 48.dp)
                    ) {
                        if (state.isRunningPhoto) {
                            CircularProgressIndicator(
                                color = MaterialTheme.colorScheme.onPrimary,
                                strokeWidth = 2.dp,
                                modifier = Modifier.size(18.dp)
                            )
                            Spacer(modifier = Modifier.width(8.dp))
                            Text("正在增量备份...")
                        } else {
                            Text(if (cfg == null) "请先保存配置" else "立即增量备份")
                        }
                    }
                }
            }
        }

        // 目标网盘与目录卡
        item(key = "photo_target_card") {
            RockPanSurfaceCard(shape = MaterialTheme.shapes.large) {
                Column(
                    modifier = Modifier
                        .fillMaxWidth()
                        .padding(16.dp),
                    verticalArrangement = Arrangement.spacedBy(10.dp)
                ) {
                    Text("备份目标", style = MaterialTheme.typography.titleSmall)
                    if (eligibleDrives.isEmpty()) {
                        Text(
                            "暂无可写云端网盘，请先添加可写网盘。",
                            style = MaterialTheme.typography.bodySmall,
                            color = MaterialTheme.colorScheme.onSurfaceVariant
                        )
                        OutlinedButton(onClick = onOpenAddDrive, shape = MaterialTheme.shapes.small) {
                            Icon(Icons.Outlined.Add, contentDescription = null, modifier = Modifier.size(18.dp))
                            Spacer(modifier = Modifier.width(6.dp))
                            Text("添加网盘")
                        }
                    } else {
                        val selectedDrive = eligibleDrives.firstOrNull { it.id == state.editAccountId }
                            ?: eligibleDrives.first()
                        ExposedDropdownMenuBox(
                            expanded = driveMenuExpanded,
                            onExpandedChange = { driveMenuExpanded = !driveMenuExpanded }
                        ) {
                            OutlinedTextField(
                                value = selectedDrive.name.ifBlank { selectedDrive.driverTitle },
                                onValueChange = {},
                                readOnly = true,
                                label = { Text("目标网盘") },
                                trailingIcon = { ExposedDropdownMenuDefaults.TrailingIcon(expanded = driveMenuExpanded) },
                                modifier = Modifier
                                    .menuAnchor(MenuAnchorType.PrimaryNotEditable)
                                    .fillMaxWidth()
                            )
                            ExposedDropdownMenu(
                                expanded = driveMenuExpanded,
                                onDismissRequest = { driveMenuExpanded = false }
                            ) {
                                eligibleDrives.forEach { drive ->
                                    val brand = resolveDriveBrand(drive.driver)
                                    DropdownMenuItem(
                                        text = {
                                            Row(verticalAlignment = Alignment.CenterVertically) {
                                                Text(
                                                    brand.badge,
                                                    style = MaterialTheme.typography.labelMedium.copy(fontWeight = FontWeight.Bold),
                                                    color = brand.color
                                                )
                                                Spacer(modifier = Modifier.width(8.dp))
                                                Text(drive.name.ifBlank { drive.driverTitle })
                                            }
                                        },
                                        onClick = {
                                            driveMenuExpanded = false
                                            viewModel.updatePhotoForm { it.copy(editAccountId = drive.id) }
                                        }
                                    )
                                }
                            }
                        }
                        OutlinedTextField(
                            value = state.editTargetDir,
                            onValueChange = { v -> viewModel.updatePhotoForm { it.copy(editTargetDir = v) } },
                            label = { Text("云端目录") },
                            placeholder = { Text("/手机相册备份") },
                            singleLine = true,
                            modifier = Modifier.fillMaxWidth()
                        )
                    }
                }
            }
        }

        // 本地相册目录选择卡
        item(key = "photo_dirs_card") {
            RockPanSurfaceCard(shape = MaterialTheme.shapes.large) {
                Column(
                    modifier = Modifier
                        .fillMaxWidth()
                        .padding(16.dp),
                    verticalArrangement = Arrangement.spacedBy(10.dp)
                ) {
                    Text("本地扫描目录", style = MaterialTheme.typography.titleSmall)
                    FlowRow(
                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                        verticalArrangement = Arrangement.spacedBy(4.dp)
                    ) {
                        presetDirs.forEach { (dirPath, label) ->
                            val selected = dirPath in state.editSourceDirs
                            FilterChip(
                                selected = selected,
                                onClick = { viewModel.toggleSourceDir(dirPath) },
                                label = { Text(label) }
                            )
                        }
                    }

                    Row(
                        modifier = Modifier.fillMaxWidth(),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(8.dp)
                    ) {
                        OutlinedTextField(
                            value = state.customDirInput,
                            onValueChange = { v -> viewModel.updatePhotoForm { it.copy(customDirInput = v) } },
                            label = { Text("自定义目录") },
                            singleLine = true,
                            modifier = Modifier.weight(1f)
                        )
                        OutlinedButton(
                            onClick = { viewModel.addCustomSourceDir() },
                            shape = MaterialTheme.shapes.small,
                            modifier = Modifier.heightIn(min = 48.dp)
                        ) {
                            Text("添加")
                        }
                    }

                    if (state.editSourceDirs.isNotEmpty()) {
                        HorizontalDivider(color = MaterialTheme.colorScheme.outlineVariant)
                        state.editSourceDirs.forEach { path ->
                            Row(
                                modifier = Modifier.fillMaxWidth(),
                                verticalAlignment = Alignment.CenterVertically
                            ) {
                                Icon(
                                    Icons.Outlined.Folder,
                                    contentDescription = null,
                                    tint = MaterialTheme.semanticColors.folder,
                                    modifier = Modifier.size(18.dp)
                                )
                                Spacer(modifier = Modifier.width(8.dp))
                                Text(
                                    text = path,
                                    style = MaterialTheme.typography.bodySmall,
                                    maxLines = 1,
                                    overflow = TextOverflow.Ellipsis,
                                    modifier = Modifier.weight(1f)
                                )
                                IconButton(onClick = { viewModel.removeSourceDir(path) }) {
                                    Icon(Icons.Outlined.Close, contentDescription = "移除目录", modifier = Modifier.size(18.dp))
                                }
                            }
                        }
                    }
                }
            }
        }

        // 策略与保存按钮卡（使用简洁胶囊 FilterChip，避免多层 SegmentedButton 堆叠）
        item(key = "photo_policy_card") {
            RockPanSurfaceCard(shape = MaterialTheme.shapes.large) {
                Column(
                    modifier = Modifier
                        .fillMaxWidth()
                        .padding(16.dp),
                    verticalArrangement = Arrangement.spacedBy(10.dp)
                ) {
                    Text("网络与电量策略", style = MaterialTheme.typography.titleSmall)
                    Row(
                        modifier = Modifier.fillMaxWidth(),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.SpaceBetween
                    ) {
                        Text("仅在 Wi-Fi 下备份", style = MaterialTheme.typography.bodyMedium)
                        Switch(
                            checked = state.editWifiOnly,
                            onCheckedChange = { c -> viewModel.updatePhotoForm { it.copy(editWifiOnly = c) } }
                        )
                    }
                    Row(
                        modifier = Modifier.fillMaxWidth(),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.SpaceBetween
                    ) {
                        Text("仅充电时备份", style = MaterialTheme.typography.bodyMedium)
                        Switch(
                            checked = state.editChargingOnly,
                            onCheckedChange = { c -> viewModel.updatePhotoForm { it.copy(editChargingOnly = c) } }
                        )
                    }

                    Text("最低电量", style = MaterialTheme.typography.labelLarge)
                    FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        listOf(10, 20, 30, 50).forEach { pct ->
                            FilterChip(
                                selected = state.editBatteryMinPct == pct,
                                onClick = { viewModel.updatePhotoForm { it.copy(editBatteryMinPct = pct) } },
                                label = { Text("$pct%", style = TabularNumberStyle) }
                            )
                        }
                    }

                    Text("后台扫描周期", style = MaterialTheme.typography.labelLarge)
                    FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        listOf(15 to "15 分钟", 30 to "30 分钟", 60 to "1 小时", 180 to "3 小时").forEach { (min, label) ->
                            FilterChip(
                                selected = state.editIntervalMin == min,
                                onClick = { viewModel.updatePhotoForm { it.copy(editIntervalMin = min) } },
                                label = { Text(label, style = TabularNumberStyle) }
                            )
                        }
                    }

                    Spacer(modifier = Modifier.height(4.dp))
                    Button(
                        onClick = { viewModel.savePhotoBackupConfig(context) },
                        enabled = !state.isSavingPhoto && eligibleDrives.isNotEmpty(),
                        shape = MaterialTheme.shapes.small,
                        modifier = Modifier
                            .fillMaxWidth()
                            .heightIn(min = 48.dp)
                    ) {
                        if (state.isSavingPhoto) {
                            CircularProgressIndicator(
                                color = MaterialTheme.colorScheme.onPrimary,
                                strokeWidth = 2.dp,
                                modifier = Modifier.size(18.dp)
                            )
                            Spacer(modifier = Modifier.width(8.dp))
                        }
                        Text(if (state.editEnabled) "保存并启用定时任务" else "保存配置")
                    }
                }
            }
        }
    }
}

private fun hasPhotoBackupStorageAccess(context: Context): Boolean {
    return if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.R) {
        Environment.isExternalStorageManager()
    } else {
        ContextCompat.checkSelfPermission(
            context,
            Manifest.permission.READ_EXTERNAL_STORAGE
        ) == PackageManager.PERMISSION_GRANTED
    }
}

private fun openAllFilesAccessSettings(context: Context) {
    val pkgIntent = Intent(
        Settings.ACTION_MANAGE_APP_ALL_FILES_ACCESS_PERMISSION,
        Uri.parse("package:${context.packageName}")
    ).apply { addFlags(Intent.FLAG_ACTIVITY_NEW_TASK) }
    val fallback = Intent(Settings.ACTION_MANAGE_ALL_FILES_ACCESS_PERMISSION)
        .apply { addFlags(Intent.FLAG_ACTIVITY_NEW_TASK) }
    if (runCatching { context.startActivity(pkgIntent) }.isFailure) {
        runCatching { context.startActivity(fallback) }
    }
}
