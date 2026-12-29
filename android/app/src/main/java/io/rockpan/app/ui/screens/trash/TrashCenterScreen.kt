package io.rockpan.app.ui.screens.trash

import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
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
import androidx.compose.material.icons.outlined.DeleteForever
import androidx.compose.material.icons.outlined.DeleteOutline
import androidx.compose.material.icons.outlined.Lock
import androidx.compose.material.icons.outlined.Refresh
import androidx.compose.material.icons.outlined.RestoreFromTrash
import androidx.compose.material.icons.outlined.Shield
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.Card
import androidx.compose.material3.CardDefaults
import androidx.compose.material3.Checkbox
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
import androidx.compose.material3.pulltorefresh.PullToRefreshBox
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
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
import io.rockpan.app.data.model.TrashItemDto
import io.rockpan.app.data.model.TrashPurgeRequest
import io.rockpan.app.data.model.TrashRestoreRequest
import io.rockpan.app.ui.components.RockPanEmptyView
import io.rockpan.app.ui.components.RockPanErrorView
import io.rockpan.app.ui.components.RockPanLoadingView
import io.rockpan.app.ui.theme.TabularNumberStyle
import io.rockpan.app.utils.formatByteSize
import io.rockpan.app.utils.formatMiddleEllipsis
import io.rockpan.app.utils.formatRelativeTime
import kotlinx.coroutines.launch

/**
 * 双轨防误删回收站中心（A2-03）：
 * 支持 VFS 软删除与网盘原生回收站筛选、冲突策略还原，以及受全局删除保护门控的彻底清空。
 */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun TrashCenterScreen(
    drives: List<DriveEntityDto>,
    apiClient: RockPanApiClient,
    onBack: () -> Unit,
    onOpenDeleteSettings: () -> Unit,
    onVaultLocked: () -> Unit,
    onDataMutated: () -> Unit,
    onFeedback: (String) -> Unit,
    showBackButton: Boolean = true,
    modifier: Modifier = Modifier
) {
    val scope = rememberCoroutineScope()
    val accountDrives = remember(drives) { drives.filter { !it.isUnionPool && !it.isTempShare } }

    var selectedAccountId by remember { mutableStateOf("") }
    var selectedTrack by remember { mutableStateOf("all") }
    var items by remember { mutableStateOf<List<TrashItemDto>>(emptyList()) }
    var allowDelete by remember { mutableStateOf(false) }
    var selectedIds by remember { mutableStateOf<Set<String>>(emptySet()) }
    var isLoading by remember { mutableStateOf(false) }
    var isRefreshing by remember { mutableStateOf(false) }
    var isMutating by remember { mutableStateOf(false) }
    var errorMessage by remember { mutableStateOf<String?>(null) }

    var showRestoreDialog by remember { mutableStateOf(false) }
    var restorePolicy by remember { mutableStateOf("rename") }
    var showPurgeDialog by remember { mutableStateOf(false) }

    fun loadTrash(refresh: Boolean = false) {
        scope.launch {
            if (refresh) isRefreshing = true else isLoading = true
            errorMessage = null
            try {
                val res = apiClient.listTrash(accountId = selectedAccountId, track = selectedTrack)
                items = res.items
                allowDelete = res.allowDelete
                selectedIds = selectedIds.intersect(res.items.map { it.id }.toSet())
            } catch (err: RockPanApiException) {
                if (err.isVaultLocked) {
                    onVaultLocked()
                    return@launch
                }
                errorMessage = err.message
            } catch (err: Exception) {
                errorMessage = err.message ?: "读取回收站失败"
            } finally {
                isLoading = false
                isRefreshing = false
            }
        }
    }

    LaunchedEffect(selectedAccountId, selectedTrack) {
        loadTrash(refresh = false)
    }

    Column(modifier = modifier.fillMaxSize()) {
        Row(
            modifier = Modifier
                .fillMaxWidth()
                .padding(horizontal = 8.dp, vertical = 6.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.SpaceBetween
        ) {
            Row(verticalAlignment = Alignment.CenterVertically) {
                if (showBackButton) {
                    IconButton(onClick = onBack) {
                        Icon(Icons.AutoMirrored.Outlined.ArrowBack, contentDescription = "返回")
                    }
                } else {
                    Spacer(modifier = Modifier.width(8.dp))
                }
                Text("防误删回收站", style = MaterialTheme.typography.titleLarge)
            }
            IconButton(onClick = { loadTrash(refresh = true) }) {
                Icon(Icons.Outlined.Refresh, contentDescription = "刷新回收站")
            }
        }

        // 网盘筛选
        LazyRow(
            contentPadding = PaddingValues(horizontal = 16.dp, vertical = 4.dp),
            horizontalArrangement = Arrangement.spacedBy(8.dp)
        ) {
            item {
                FilterChip(
                    selected = selectedAccountId.isEmpty(),
                    onClick = { selectedAccountId = "" },
                    label = { Text("全部网盘") }
                )
            }
            items(accountDrives, key = { it.id }) { drive ->
                FilterChip(
                    selected = selectedAccountId == drive.id,
                    onClick = { selectedAccountId = drive.id },
                    label = {
                        Text(
                            drive.name.ifBlank { drive.driverTitle.ifBlank { drive.driver } },
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis
                        )
                    }
                )
            }
        }

        // 双轨分段切换
        SingleChoiceSegmentedButtonRow(
            modifier = Modifier
                .fillMaxWidth()
                .padding(horizontal = 16.dp, vertical = 6.dp)
        ) {
            val opts = listOf(
                "all" to "全部",
                "vfs_soft" to "VFS 软删",
                "driver_native" to "网盘原生"
            )
            opts.forEachIndexed { idx, (key, label) ->
                SegmentedButton(
                    shape = SegmentedButtonDefaults.itemShape(index = idx, count = opts.size),
                    selected = selectedTrack == key,
                    onClick = { selectedTrack = key }
                ) {
                    Text(label, maxLines = 1)
                }
            }
        }

        if (!allowDelete) {
            Surface(
                shape = RoundedCornerShape(14.dp),
                color = MaterialTheme.colorScheme.secondaryContainer,
                modifier = Modifier
                    .fillMaxWidth()
                    .padding(horizontal = 16.dp, vertical = 4.dp)
            ) {
                Row(
                    modifier = Modifier.padding(horizontal = 12.dp, vertical = 10.dp),
                    verticalAlignment = Alignment.CenterVertically
                ) {
                    Icon(
                        Icons.Outlined.Shield,
                        contentDescription = null,
                        tint = MaterialTheme.colorScheme.onSecondaryContainer,
                        modifier = Modifier.size(18.dp)
                    )
                    Spacer(modifier = Modifier.width(8.dp))
                    Text(
                        text = "全局删除保护已关闭，可随时还原；彻底清空前需先开启删除开关。",
                        style = MaterialTheme.typography.bodySmall,
                        color = MaterialTheme.colorScheme.onSecondaryContainer,
                        modifier = Modifier.weight(1f)
                    )
                    TextButton(onClick = onOpenDeleteSettings) {
                        Text("去开启")
                    }
                }
            }
        }

        PullToRefreshBox(
            isRefreshing = isRefreshing,
            onRefresh = { loadTrash(refresh = true) },
            modifier = Modifier.weight(1f)
        ) {
            val nowSec = System.currentTimeMillis() / 1000L
            when {
                isLoading && items.isEmpty() -> RockPanLoadingView(message = "正在读取回收站条目...")
                errorMessage != null && items.isEmpty() -> RockPanErrorView(
                    title = "回收站加载失败",
                    message = errorMessage.orEmpty(),
                    onRetry = { loadTrash(refresh = false) }
                )

                items.isEmpty() -> RockPanEmptyView(
                    title = "回收站为空",
                    subtitle = "软删除的文件会暂存于此，方便随时误删找回",
                    icon = Icons.Outlined.DeleteOutline
                )

                else -> {
                    LazyColumn(
                        contentPadding = PaddingValues(horizontal = 16.dp, vertical = 8.dp),
                        verticalArrangement = Arrangement.spacedBy(8.dp),
                        modifier = Modifier.fillMaxSize()
                    ) {
                        items(items, key = { it.id }) { item ->
                            val checked = item.id in selectedIds
                            val disabled = item.locked
                            Card(
                                shape = RoundedCornerShape(16.dp),
                                colors = CardDefaults.cardColors(containerColor = MaterialTheme.colorScheme.surface),
                                modifier = Modifier
                                    .fillMaxWidth()
                                    .clickable(enabled = !disabled) {
                                        selectedIds = if (checked) selectedIds - item.id else selectedIds + item.id
                                    }
                            ) {
                                Row(
                                    modifier = Modifier.padding(12.dp),
                                    verticalAlignment = Alignment.CenterVertically
                                ) {
                                    Checkbox(
                                        checked = checked,
                                        enabled = !disabled,
                                        onCheckedChange = {
                                            selectedIds = if (checked) selectedIds - item.id else selectedIds + item.id
                                        }
                                    )
                                    Column(modifier = Modifier.weight(1f)) {
                                        Row(
                                            verticalAlignment = Alignment.CenterVertically,
                                            horizontalArrangement = Arrangement.spacedBy(6.dp)
                                        ) {
                                            Text(
                                                text = formatMiddleEllipsis(item.displayName.ifBlank { item.origVFSPathFallback() }, 24),
                                                style = MaterialTheme.typography.titleSmall,
                                                maxLines = 1,
                                                overflow = TextOverflow.Ellipsis,
                                                modifier = Modifier.weight(1f, fill = false)
                                            )
                                            Surface(
                                                shape = RoundedCornerShape(6.dp),
                                                color = MaterialTheme.colorScheme.surfaceVariant
                                            ) {
                                                Text(
                                                    text = trashTrackLabel(item.track),
                                                    style = MaterialTheme.typography.labelSmall,
                                                    modifier = Modifier.padding(horizontal = 6.dp, vertical = 2.dp)
                                                )
                                            }
                                            if (item.isEncrypted || item.locked) {
                                                Icon(
                                                    Icons.Outlined.Lock,
                                                    contentDescription = "加密或已锁定",
                                                    modifier = Modifier.size(14.dp),
                                                    tint = MaterialTheme.colorScheme.secondary
                                                )
                                            }
                                        }
                                        Spacer(modifier = Modifier.height(2.dp))
                                        Text(
                                            text = item.origVfsPath.ifBlank { "未知原路径" },
                                            style = MaterialTheme.typography.bodySmall,
                                            color = MaterialTheme.colorScheme.onSurfaceVariant,
                                            maxLines = 1,
                                            overflow = TextOverflow.Ellipsis
                                        )
                                        Text(
                                            text = buildString {
                                                append(if (item.isDir) "文件夹" else formatByteSize(item.sizeBytes))
                                                val delTime = formatRelativeTime(item.deletedAt)
                                                if (delTime.isNotBlank()) append(" · 删除于 $delTime")
                                                append(" · ${formatTrashExpiry(item.expiresAt, nowSec)}")
                                            },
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

        if (selectedIds.isNotEmpty()) {
            Surface(
                tonalElevation = 4.dp,
                color = MaterialTheme.colorScheme.surfaceContainerHigh,
                modifier = Modifier.fillMaxWidth()
            ) {
                Row(
                    modifier = Modifier
                        .fillMaxWidth()
                        .padding(horizontal = 16.dp, vertical = 10.dp),
                    horizontalArrangement = Arrangement.spacedBy(10.dp),
                    verticalAlignment = Alignment.CenterVertically
                ) {
                    Text(
                        text = "已选 ${selectedIds.size} 项",
                        style = MaterialTheme.typography.labelLarge.merge(TabularNumberStyle),
                        modifier = Modifier.weight(1f)
                    )
                    Button(
                        enabled = !isMutating,
                        onClick = { showRestoreDialog = true }
                    ) {
                        Icon(Icons.Outlined.RestoreFromTrash, contentDescription = null, modifier = Modifier.size(18.dp))
                        Spacer(modifier = Modifier.width(6.dp))
                        Text("还原")
                    }
                    OutlinedButton(
                        enabled = !isMutating && allowDelete,
                        onClick = { showPurgeDialog = true },
                        colors = ButtonDefaults.outlinedButtonColors(
                            contentColor = if (allowDelete) MaterialTheme.colorScheme.error else MaterialTheme.colorScheme.onSurfaceVariant
                        )
                    ) {
                        Icon(Icons.Outlined.DeleteForever, contentDescription = null, modifier = Modifier.size(18.dp))
                        Spacer(modifier = Modifier.width(4.dp))
                        Text("彻底删除")
                    }
                }
            }
        }
    }

    if (showRestoreDialog) {
        AlertDialog(
            onDismissRequest = { showRestoreDialog = false },
            title = { Text("还原 ${selectedIds.size} 个条目") },
            text = {
                Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                    Text("若原目录已存在同名文件，请选择冲突处理方式：")
                    Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        listOf("rename" to "自动重命名", "skip" to "跳过同名", "overwrite" to "覆盖同名").forEach { (key, label) ->
                            FilterChip(
                                selected = restorePolicy == key,
                                onClick = { restorePolicy = key },
                                label = { Text(label) }
                            )
                        }
                    }
                }
            },
            confirmButton = {
                Button(
                    enabled = !isMutating,
                    onClick = {
                        showRestoreDialog = false
                        val ids = selectedIds.toList()
                        scope.launch {
                            isMutating = true
                            try {
                                val res = apiClient.restoreTrash(TrashRestoreRequest(ids = ids, onConflict = restorePolicy))
                                selectedIds = emptySet()
                                onFeedback("已成功还原 ${res.restored} 个条目")
                                onDataMutated()
                                loadTrash(refresh = true)
                            } catch (err: RockPanApiException) {
                                if (err.isVaultLocked) {
                                    onVaultLocked()
                                    return@launch
                                }
                                onFeedback(err.message)
                            } catch (err: Exception) {
                                onFeedback(err.message ?: "还原失败")
                            } finally {
                                isMutating = false
                            }
                        }
                    }
                ) {
                    Text("立即还原")
                }
            },
            dismissButton = {
                TextButton(onClick = { showRestoreDialog = false }) { Text("取消") }
            }
        )
    }

    if (showPurgeDialog) {
        AlertDialog(
            onDismissRequest = { showPurgeDialog = false },
            title = { Text("彻底删除 ${selectedIds.size} 项（不可恢复）") },
            text = { Text("此操作会执行不可逆物理删除，删除后将无法再从回收站找回。") },
            confirmButton = {
                TextButton(
                    enabled = !isMutating,
                    colors = ButtonDefaults.textButtonColors(contentColor = MaterialTheme.colorScheme.error),
                    onClick = {
                        showPurgeDialog = false
                        val ids = selectedIds.toList()
                        scope.launch {
                            isMutating = true
                            try {
                                val res = apiClient.purgeTrash(TrashPurgeRequest(ids = ids))
                                selectedIds = emptySet()
                                onFeedback("已彻底删除 ${res.purged} 个条目")
                                onDataMutated()
                                loadTrash(refresh = true)
                            } catch (err: RockPanApiException) {
                                if (err.isVaultLocked) {
                                    onVaultLocked()
                                    return@launch
                                }
                                onFeedback(err.message)
                            } catch (err: Exception) {
                                onFeedback(err.message ?: "彻底删除失败")
                            } finally {
                                isMutating = false
                            }
                        }
                    }
                ) {
                    Text("彻底删除 ${selectedIds.size} 项")
                }
            },
            dismissButton = {
                Button(onClick = { showPurgeDialog = false }) { Text("取消") }
            }
        )
    }
}

private fun TrashItemDto.origVFSPathFallback(): String {
    return origVfsPath.substringAfterLast('/').ifBlank { id }
}
