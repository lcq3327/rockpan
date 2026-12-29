package io.rockpan.app.ui.screens.sync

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
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.LazyRow
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.outlined.ArrowBack
import androidx.compose.material.icons.automirrored.outlined.CompareArrows
import androidx.compose.material.icons.outlined.Description
import androidx.compose.material.icons.outlined.Folder
import androidx.compose.material.icons.outlined.SwapHoriz
import androidx.compose.material.icons.outlined.SyncAlt
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Button
import androidx.compose.material3.Card
import androidx.compose.material3.CardDefaults
import androidx.compose.material3.Checkbox
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.FilterChip
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.SegmentedButton
import androidx.compose.material3.SegmentedButtonDefaults
import androidx.compose.material3.SingleChoiceSegmentedButtonRow
import androidx.compose.material3.Surface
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
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import io.rockpan.app.data.api.RockPanApiClient
import io.rockpan.app.data.api.RockPanApiException
import io.rockpan.app.data.model.DriveEntityDto
import io.rockpan.app.data.model.FolderDiffItemDto
import io.rockpan.app.data.model.FolderDiffRequest
import io.rockpan.app.ui.components.RockPanEmptyView
import io.rockpan.app.ui.components.RockPanLoadingView
import io.rockpan.app.ui.screens.files.FolderPickerSheet
import io.rockpan.app.ui.theme.TabularNumberStyle
import io.rockpan.app.utils.formatByteSize
import kotlinx.coroutines.launch

/**
 * 目录差异对比与正向补齐（A3-01）：
 * 支持云端↔云端、本机↔云端、本机↔本机递归对比，并仅执行正向拷贝补齐（绝不删除目标端多余文件）。
 */
@OptIn(ExperimentalMaterial3Api::class, ExperimentalLayoutApi::class)
@Composable
fun FolderDiffScreen(
    drives: List<DriveEntityDto>,
    apiClient: RockPanApiClient,
    initialLeftCloud: Pair<String, String>? = null,
    onConsumeInitialTarget: () -> Unit = {},
    onBack: () -> Unit,
    onVaultLocked: () -> Unit,
    onTransfersQueued: () -> Unit,
    onFeedback: (String) -> Unit,
    showBackButton: Boolean = true,
    modifier: Modifier = Modifier
) {
    val scope = rememberCoroutineScope()
    val defaultDrive = remember(drives) { drives.firstOrNull { !it.isTempShare } }

    var leftKind by remember { mutableStateOf("cloud") }
    var leftDriveId by remember { mutableStateOf(initialLeftCloud?.first ?: defaultDrive?.id.orEmpty()) }
    var leftPath by remember { mutableStateOf(initialLeftCloud?.second ?: "/") }

    var rightKind by remember { mutableStateOf("cloud") }
    var rightDriveId by remember { mutableStateOf(drives.filter { !it.isTempShare }.getOrNull(1)?.id ?: defaultDrive?.id.orEmpty()) }
    var rightPath by remember { mutableStateOf("/") }

    var maxDepth by remember { mutableIntStateOf(12) }
    var pickerTarget by remember { mutableStateOf<String?>(null) } // left_cloud|right_cloud|left_local|right_local

    var isScanning by remember { mutableStateOf(false) }
    var isSyncing by remember { mutableStateOf(false) }
    var errorMessage by remember { mutableStateOf<String?>(null) }
    var hasScanned by remember { mutableStateOf(false) }
    var truncated by remember { mutableStateOf(false) }
    var items by remember { mutableStateOf<List<FolderDiffItemDto>>(emptyList()) }
    var categoryFilter by remember { mutableStateOf("diff") }
    var selectedPaths by remember { mutableStateOf<Set<String>>(emptySet()) }

    var pendingSyncDir by remember { mutableStateOf<String?>(null) } // left_to_right | right_to_left
    var conflictPolicy by remember { mutableStateOf("overwrite") }

    LaunchedEffect(initialLeftCloud) {
        if (initialLeftCloud != null) {
            leftKind = "cloud"
            leftDriveId = initialLeftCloud.first
            leftPath = initialLeftCloud.second.ifBlank { "/" }
            onConsumeInitialTarget()
        }
    }

    fun driveDisplayName(id: String): String {
        val d = drives.firstOrNull { it.id == id }
        return d?.name?.ifBlank { d.driverTitle.ifBlank { d.driver } } ?: id.ifBlank { "未选择网盘" }
    }

    fun formatSideLabel(kind: String, driveId: String, path: String): String {
        return if (kind == "local") {
            path.ifBlank { "未选择本机目录" }
        } else {
            if (driveId.isBlank()) "未选择云端目录" else "${driveDisplayName(driveId)} · ${path.ifBlank { "/" }}"
        }
    }

    suspend fun resolveSidePath(kind: String, driveId: String, rawPath: String): String {
        return if (kind == "local") {
            val clean = rawPath.trim()
            if (clean.isEmpty()) throw IllegalArgumentException("请先选择本机对比目录")
            clean
        } else {
            if (driveId.isBlank()) throw IllegalArgumentException("请先选择云端对比网盘")
            resolveCloudVfsPath(apiClient, driveId, rawPath)
        }
    }

    fun runDiff() {
        scope.launch {
            isScanning = true
            errorMessage = null
            selectedPaths = emptySet()
            try {
                val resolvedLeft = resolveSidePath(leftKind, leftDriveId, leftPath)
                val resolvedRight = resolveSidePath(rightKind, rightDriveId, rightPath)
                val res = apiClient.diffFolders(
                    FolderDiffRequest(
                        leftKind = leftKind,
                        leftPath = resolvedLeft,
                        rightKind = rightKind,
                        rightPath = resolvedRight,
                        maxDepth = maxDepth
                    )
                )
                items = res.items
                truncated = res.truncated
                hasScanned = true
            } catch (err: RockPanApiException) {
                if (err.isVaultLocked) {
                    onVaultLocked()
                    return@launch
                }
                errorMessage = err.message
            } catch (err: Exception) {
                errorMessage = err.message ?: "目录差异对比失败"
            } finally {
                isScanning = false
            }
        }
    }

    val filteredItems = remember(items, categoryFilter) { filterDiffItems(items, categoryFilter) }
    val leftToRightPaths = remember(items, selectedPaths) { filterSyncableDiffPaths(items, selectedPaths, "left_to_right") }
    val rightToLeftPaths = remember(items, selectedPaths) { filterSyncableDiffPaths(items, selectedPaths, "right_to_left") }

    val onlyLeftCount = remember(items) { items.count { it.category == "only_left" } }
    val onlyRightCount = remember(items) { items.count { it.category == "only_right" } }
    val changedCount = remember(items) { items.count { it.category == "size_or_time_diff" } }
    val identicalCount = remember(items) { items.count { it.category == "identical" } }

    Column(modifier = modifier.fillMaxSize()) {
        Row(
            modifier = Modifier
                .fillMaxWidth()
                .padding(horizontal = 8.dp, vertical = 6.dp),
            verticalAlignment = Alignment.CenterVertically
        ) {
            if (showBackButton) {
                IconButton(onClick = onBack) {
                    Icon(Icons.AutoMirrored.Outlined.ArrowBack, contentDescription = "返回")
                }
            } else {
                Spacer(modifier = Modifier.width(8.dp))
            }
            Text("目录差异对比", style = MaterialTheme.typography.titleLarge)
        }

        LazyColumn(
            contentPadding = PaddingValues(horizontal = 16.dp, vertical = 6.dp),
            verticalArrangement = Arrangement.spacedBy(10.dp),
            modifier = Modifier.weight(1f)
        ) {
            // 左右目录选择卡
            item(key = "diff_selectors") {
                Card(
                    shape = RoundedCornerShape(18.dp),
                    colors = CardDefaults.cardColors(containerColor = MaterialTheme.colorScheme.surface)
                ) {
                    Column(
                        modifier = Modifier.padding(14.dp),
                        verticalArrangement = Arrangement.spacedBy(10.dp)
                    ) {
                        DiffSideSelector(
                            title = "左侧目录",
                            kind = leftKind,
                            summary = formatSideLabel(leftKind, leftDriveId, leftPath),
                            onKindChange = {
                                leftKind = it
                                if (it == "local" && !leftPath.startsWith("/storage")) leftPath = ""
                                if (it == "cloud" && leftPath.isBlank()) leftPath = "/"
                            },
                            onPick = { pickerTarget = if (leftKind == "cloud") "left_cloud" else "left_local" }
                        )
                        Row(
                            modifier = Modifier.fillMaxWidth(),
                            horizontalArrangement = Arrangement.Center
                        ) {
                            OutlinedButton(
                                onClick = {
                                    val tk = leftKind; val td = leftDriveId; val tp = leftPath
                                    leftKind = rightKind; leftDriveId = rightDriveId; leftPath = rightPath
                                    rightKind = tk; rightDriveId = td; rightPath = tp
                                }
                            ) {
                                Icon(Icons.Outlined.SwapHoriz, contentDescription = null, modifier = Modifier.size(18.dp))
                                Spacer(modifier = Modifier.width(6.dp))
                                Text("交换左右")
                            }
                        }
                        DiffSideSelector(
                            title = "右侧目录",
                            kind = rightKind,
                            summary = formatSideLabel(rightKind, rightDriveId, rightPath),
                            onKindChange = {
                                rightKind = it
                                if (it == "local" && !rightPath.startsWith("/storage")) rightPath = ""
                                if (it == "cloud" && rightPath.isBlank()) rightPath = "/"
                            },
                            onPick = { pickerTarget = if (rightKind == "cloud") "right_cloud" else "right_local" }
                        )

                        Row(
                            modifier = Modifier.fillMaxWidth(),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.SpaceBetween
                        ) {
                            Text("扫描深度", style = MaterialTheme.typography.labelLarge)
                            Row(horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                                listOf(4, 12, 32).forEach { depth ->
                                    FilterChip(
                                        selected = maxDepth == depth,
                                        onClick = { maxDepth = depth },
                                        label = { Text("${depth} 层") }
                                    )
                                }
                            }
                        }

                        if (!errorMessage.isNullOrBlank()) {
                            Text(
                                text = errorMessage.orEmpty(),
                                style = MaterialTheme.typography.bodySmall,
                                color = MaterialTheme.colorScheme.error
                            )
                        }

                        Button(
                            enabled = !isScanning,
                            onClick = { runDiff() },
                            modifier = Modifier.fillMaxWidth()
                        ) {
                            if (isScanning) {
                                CircularProgressIndicator(
                                    color = MaterialTheme.colorScheme.onPrimary,
                                    strokeWidth = 2.dp,
                                    modifier = Modifier.size(16.dp)
                                )
                                Spacer(modifier = Modifier.width(8.dp))
                            } else {
                                Icon(Icons.AutoMirrored.Outlined.CompareArrows, contentDescription = null, modifier = Modifier.size(18.dp))
                                Spacer(modifier = Modifier.width(6.dp))
                            }
                            Text("开始对比")
                        }
                    }
                }
            }

            if (hasScanned) {
                item(key = "diff_summary") {
                    Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                        FlowRow(
                            horizontalArrangement = Arrangement.spacedBy(8.dp),
                            verticalArrangement = Arrangement.spacedBy(6.dp)
                        ) {
                            DiffCountPill("仅左侧 $onlyLeftCount")
                            DiffCountPill("仅右侧 $onlyRightCount")
                            DiffCountPill("差异 $changedCount")
                            DiffCountPill("一致 $identicalCount")
                        }
                        if (truncated) {
                            Surface(
                                shape = RoundedCornerShape(10.dp),
                                color = MaterialTheme.colorScheme.tertiaryContainer,
                                modifier = Modifier.fillMaxWidth()
                            ) {
                                Text(
                                    "单侧条目超过扫描上限，结果已截断；可缩小子目录范围后重试。",
                                    style = MaterialTheme.typography.bodySmall,
                                    color = MaterialTheme.colorScheme.onTertiaryContainer,
                                    modifier = Modifier.padding(10.dp)
                                )
                            }
                        }
                        LazyRow(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                            val filters = listOf(
                                "diff" to "仅差异",
                                "all" to "全部",
                                "only_left" to "仅左侧",
                                "only_right" to "仅右侧",
                                "size_or_time_diff" to "大小/时间不同",
                                "identical" to "一致"
                            )
                            items(filters, key = { it.first }) { (key, label) ->
                                FilterChip(
                                    selected = categoryFilter == key,
                                    onClick = { categoryFilter = key },
                                    label = { Text(label) }
                                )
                            }
                        }
                        Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                            TextButton(onClick = {
                                selectedPaths = items
                                    .filter { it.category != "identical" }
                                    .map { it.relPath }
                                    .toSet()
                            }) {
                                Text("全选差异项")
                            }
                            if (selectedPaths.isNotEmpty()) {
                                TextButton(onClick = { selectedPaths = emptySet() }) {
                                    Text("清空选择")
                                }
                            }
                        }
                    }
                }
            }

            when {
                isScanning && items.isEmpty() -> {
                    item { RockPanLoadingView(message = "正在对比两侧目录结构...") }
                }

                hasScanned && filteredItems.isEmpty() -> {
                    item {
                        RockPanEmptyView(
                            title = "当前筛选下无条目",
                            subtitle = if (categoryFilter == "diff") "两侧目录内容完全一致" else "切换筛选项查看更多结果",
                            icon = Icons.Outlined.SyncAlt
                        )
                    }
                }

                else -> {
                    items(filteredItems, key = { "${it.relPath}_${it.category}" }) { item ->
                        val isDiff = item.category != "identical"
                        val checked = item.relPath in selectedPaths
                        Card(
                            shape = RoundedCornerShape(14.dp),
                            colors = CardDefaults.cardColors(containerColor = MaterialTheme.colorScheme.surface),
                            modifier = Modifier
                                .fillMaxWidth()
                                .clickable(enabled = isDiff) {
                                    selectedPaths = if (checked) selectedPaths - item.relPath else selectedPaths + item.relPath
                                }
                        ) {
                            Row(
                                modifier = Modifier.padding(horizontal = 10.dp, vertical = 10.dp),
                                verticalAlignment = Alignment.CenterVertically
                            ) {
                                Checkbox(
                                    checked = checked,
                                    enabled = isDiff,
                                    onCheckedChange = {
                                        selectedPaths = if (checked) selectedPaths - item.relPath else selectedPaths + item.relPath
                                    }
                                )
                                Icon(
                                    imageVector = if (item.isDir) Icons.Outlined.Folder else Icons.Outlined.Description,
                                    contentDescription = null,
                                    tint = MaterialTheme.colorScheme.primary,
                                    modifier = Modifier.size(20.dp)
                                )
                                Spacer(modifier = Modifier.width(8.dp))
                                Column(modifier = Modifier.weight(1f)) {
                                    Text(
                                        text = item.relPath,
                                        style = MaterialTheme.typography.bodySmall,
                                        maxLines = 2,
                                        overflow = TextOverflow.Ellipsis
                                    )
                                    Row(
                                        horizontalArrangement = Arrangement.spacedBy(6.dp),
                                        verticalAlignment = Alignment.CenterVertically
                                    ) {
                                        Surface(
                                            shape = RoundedCornerShape(6.dp),
                                            color = when (item.category) {
                                                "only_left" -> MaterialTheme.colorScheme.primaryContainer
                                                "only_right" -> MaterialTheme.colorScheme.secondaryContainer
                                                "size_or_time_diff" -> MaterialTheme.colorScheme.tertiaryContainer
                                                else -> MaterialTheme.colorScheme.surfaceVariant
                                            }
                                        ) {
                                            Text(
                                                text = diffCategoryLabel(item.category),
                                                style = MaterialTheme.typography.labelSmall,
                                                modifier = Modifier.padding(horizontal = 6.dp, vertical = 2.dp)
                                            )
                                        }
                                        if (!item.isDir) {
                                            Text(
                                                text = "左 ${formatByteSize(item.leftSize)} / 右 ${formatByteSize(item.rightSize)}",
                                                style = MaterialTheme.typography.labelSmall.merge(TabularNumberStyle),
                                                color = MaterialTheme.colorScheme.onSurfaceVariant
                                            )
                                        }
                                    }
                                }
                            }
                        }
                    }
                }
            }
            item { Spacer(modifier = Modifier.height(10.dp)) }
        }

        if (selectedPaths.isNotEmpty()) {
            Surface(
                tonalElevation = 4.dp,
                color = MaterialTheme.colorScheme.surfaceContainerHigh,
                modifier = Modifier.fillMaxWidth()
            ) {
                Row(
                    modifier = Modifier
                        .fillMaxWidth()
                        .padding(horizontal = 12.dp, vertical = 10.dp),
                    horizontalArrangement = Arrangement.spacedBy(8.dp)
                ) {
                    Button(
                        enabled = !isSyncing && leftToRightPaths.isNotEmpty(),
                        onClick = { pendingSyncDir = "left_to_right" },
                        modifier = Modifier.weight(1f)
                    ) {
                        Text("左 → 右补齐 (${leftToRightPaths.size})", maxLines = 1)
                    }
                    OutlinedButton(
                        enabled = !isSyncing && rightToLeftPaths.isNotEmpty(),
                        onClick = { pendingSyncDir = "right_to_left" },
                        modifier = Modifier.weight(1f)
                    ) {
                        Text("右 → 左补齐 (${rightToLeftPaths.size})", maxLines = 1)
                    }
                }
            }
        }
    }

    when (pickerTarget) {
        "left_cloud" -> FolderPickerSheet(
            apiClient = apiClient,
            drives = drives,
            title = "选择左侧云端目录",
            confirmLabel = "选定左侧目录",
            initialDriveId = leftDriveId.ifBlank { null },
            initialPath = leftPath.ifBlank { "/" },
            isSubmitting = false,
            includeReadOnly = true,
            onConfirm = { dId, rel ->
                leftDriveId = dId
                leftPath = rel
                pickerTarget = null
            },
            onDismiss = { pickerTarget = null }
        )

        "right_cloud" -> FolderPickerSheet(
            apiClient = apiClient,
            drives = drives,
            title = "选择右侧云端目录",
            confirmLabel = "选定右侧目录",
            initialDriveId = rightDriveId.ifBlank { null },
            initialPath = rightPath.ifBlank { "/" },
            isSubmitting = false,
            includeReadOnly = true,
            onConfirm = { dId, rel ->
                rightDriveId = dId
                rightPath = rel
                pickerTarget = null
            },
            onDismiss = { pickerTarget = null }
        )

        "left_local" -> LocalFolderPickerSheet(
            title = "选择左侧本机目录",
            initialPath = leftPath,
            onConfirm = { path ->
                leftPath = path
                pickerTarget = null
            },
            onDismiss = { pickerTarget = null }
        )

        "right_local" -> LocalFolderPickerSheet(
            title = "选择右侧本机目录",
            initialPath = rightPath,
            onConfirm = { path ->
                rightPath = path
                pickerTarget = null
            },
            onDismiss = { pickerTarget = null }
        )
    }

    val syncDir = pendingSyncDir
    if (syncDir != null) {
        val syncPaths = if (syncDir == "left_to_right") leftToRightPaths else rightToLeftPaths
        val label = if (syncDir == "left_to_right") "左侧 → 右侧" else "右侧 → 左侧"
        AlertDialog(
            onDismissRequest = { pendingSyncDir = null },
            title = { Text("正向补齐确认（$label）") },
            text = {
                Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                    Text("将向目标端补齐 ${syncPaths.size} 项差异内容；仅执行正向拷贝，绝不删除目标端多余文件。")
                    Text("若目标端已存在同名文件：", style = MaterialTheme.typography.labelMedium)
                    Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        listOf("overwrite" to "覆盖", "rename" to "重命名", "skip" to "跳过").forEach { (key, text) ->
                            FilterChip(
                                selected = conflictPolicy == key,
                                onClick = { conflictPolicy = key },
                                label = { Text(text) }
                            )
                        }
                    }
                }
            },
            confirmButton = {
                Button(
                    enabled = !isSyncing && syncPaths.isNotEmpty(),
                    onClick = {
                        pendingSyncDir = null
                        scope.launch {
                            isSyncing = true
                            try {
                                val resolvedLeft = resolveSidePath(leftKind, leftDriveId, leftPath)
                                val resolvedRight = resolveSidePath(rightKind, rightDriveId, rightPath)
                                val res = apiClient.diffFolders(
                                    FolderDiffRequest(
                                        leftKind = leftKind,
                                        leftPath = resolvedLeft,
                                        rightKind = rightKind,
                                        rightPath = resolvedRight,
                                        maxDepth = maxDepth,
                                        syncDirection = syncDir,
                                        syncPaths = syncPaths,
                                        onConflict = conflictPolicy
                                    )
                                )
                                selectedPaths = emptySet()
                                onTransfersQueued()
                                onFeedback("已加入补齐队列：${res.queued} 项（可在「传输」页查看进度）")
                            } catch (err: RockPanApiException) {
                                if (err.isVaultLocked) {
                                    onVaultLocked()
                                    return@launch
                                }
                                onFeedback(err.message)
                            } catch (err: Exception) {
                                onFeedback(err.message ?: "正向补齐失败")
                            } finally {
                                isSyncing = false
                            }
                        }
                    }
                ) {
                    Text("开始补齐")
                }
            },
            dismissButton = {
                TextButton(onClick = { pendingSyncDir = null }) { Text("取消") }
            }
        )
    }
}

@Composable
private fun DiffSideSelector(
    title: String,
    kind: String,
    summary: String,
    onKindChange: (String) -> Unit,
    onPick: () -> Unit
) {
    Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
        Row(
            modifier = Modifier.fillMaxWidth(),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.SpaceBetween
        ) {
            Text(title, style = MaterialTheme.typography.labelLarge)
            SingleChoiceSegmentedButtonRow {
                listOf("cloud" to "云端", "local" to "本机").forEachIndexed { idx, (k, label) ->
                    SegmentedButton(
                        shape = SegmentedButtonDefaults.itemShape(index = idx, count = 2),
                        selected = kind == k,
                        onClick = { onKindChange(k) }
                    ) {
                        Text(label)
                    }
                }
            }
        }
        Surface(
            onClick = onPick,
            shape = RoundedCornerShape(12.dp),
            color = MaterialTheme.colorScheme.surfaceContainerLow,
            modifier = Modifier.fillMaxWidth()
        ) {
            Row(
                modifier = Modifier.padding(horizontal = 12.dp, vertical = 10.dp),
                verticalAlignment = Alignment.CenterVertically
            ) {
                Icon(Icons.Outlined.Folder, contentDescription = null, modifier = Modifier.size(18.dp), tint = MaterialTheme.colorScheme.primary)
                Spacer(modifier = Modifier.width(8.dp))
                Text(
                    text = summary,
                    style = MaterialTheme.typography.bodySmall,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                    modifier = Modifier.weight(1f)
                )
                Text("选择", style = MaterialTheme.typography.labelMedium, color = MaterialTheme.colorScheme.primary)
            }
        }
    }
}

@Composable
private fun DiffCountPill(text: String) {
    Surface(
        shape = RoundedCornerShape(999.dp),
        color = MaterialTheme.colorScheme.surfaceVariant
    ) {
        Text(
            text = text,
            style = MaterialTheme.typography.labelSmall.merge(TabularNumberStyle),
            modifier = Modifier.padding(horizontal = 10.dp, vertical = 4.dp)
        )
    }
}
