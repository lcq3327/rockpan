package io.rockpan.app.ui.screens.home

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
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.outlined.AddCircleOutline
import androidx.compose.material.icons.outlined.CloudOff
import androidx.compose.material.icons.outlined.DeleteOutline
import androidx.compose.material.icons.outlined.FolderOpen
import androidx.compose.material.icons.outlined.Lock
import androidx.compose.material.icons.outlined.OfflinePin
import androidx.compose.material.icons.outlined.PhotoLibrary
import androidx.compose.material.icons.outlined.Search
import androidx.compose.material.icons.outlined.Storage
import androidx.compose.material.icons.outlined.SwapVert
import androidx.compose.material.icons.outlined.WarningAmber
import androidx.compose.material3.Button
import androidx.compose.material3.Card
import androidx.compose.material3.CardDefaults
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.FilledTonalButton
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.SegmentedButton
import androidx.compose.material3.SegmentedButtonDefaults
import androidx.compose.material3.SingleChoiceSegmentedButtonRow
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.pulltorefresh.PullToRefreshBox
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import io.rockpan.app.data.model.DriveEntityDto
import io.rockpan.app.data.model.QuickAccessItemDto
import io.rockpan.app.ui.components.RockPanErrorView
import io.rockpan.app.ui.components.RockPanLoadingView
import io.rockpan.app.ui.theme.OtherQuotaSegmentColor
import io.rockpan.app.ui.theme.TabularNumberStyle
import io.rockpan.app.ui.theme.resolveCategoryIcon
import io.rockpan.app.ui.theme.resolveDriveBrand
import io.rockpan.app.utils.formatByteSize
import io.rockpan.app.utils.formatMiddleEllipsis
import io.rockpan.app.utils.formatRelativeTime
import io.rockpan.app.utils.formatTransferRate

@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun HomeScreen(
    state: HomeUiState,
    isWideLayout: Boolean,
    onRefresh: () -> Unit,
    onOpenDrive: (driveId: String, targetPath: String) -> Unit,
    onToggleMount: (DriveEntityDto) -> Unit,
    onRunProbe: () -> Unit,
    onOpenSearch: () -> Unit,
    onOpenAlbum: () -> Unit = {},
    onOpenTrash: () -> Unit = {},
    onOpenAddDrive: () -> Unit,
    onOpenTransfers: () -> Unit,
    onOpenSystemFiles: () -> Unit,
    onOpenLocalMount: () -> Unit = onOpenSystemFiles,
    modifier: Modifier = Modifier
) {
    if (state.isInitialLoading && state.drives.isEmpty()) {
        RockPanLoadingView(message = "正在读取网盘容量与状态...", modifier = modifier)
        return
    }
    if (state.errorMessage != null && state.drives.isEmpty()) {
        RockPanErrorView(
            title = "首页加载失败",
            message = state.errorMessage,
            onRetry = onRefresh,
            modifier = modifier
        )
        return
    }

    var quickAccessTab by remember { mutableIntStateOf(0) } // 0=最近访问, 1=我的收藏

    PullToRefreshBox(
        isRefreshing = state.isRefreshing,
        onRefresh = onRefresh,
        modifier = modifier.fillMaxSize()
    ) {
        LazyColumn(
            modifier = Modifier.fillMaxSize(),
            contentPadding = PaddingValues(horizontal = 16.dp, vertical = 14.dp),
            verticalArrangement = Arrangement.spacedBy(16.dp)
        ) {
            item(key = "hero_capacity") {
                HeroCapacityCard(
                    summary = state.summary,
                    offlineCount = state.offlineCache?.items?.size ?: 0,
                    offlineUsedBytes = state.offlineCache?.usedBytes ?: 0L,
                    hasAnyDrive = state.drives.isNotEmpty()
                )
            }

            item(key = "quick_actions") {
                QuickActionsStrip(
                    isWideLayout = isWideLayout,
                    activeTransfersCount = state.summary.activeTransfersCount,
                    onOpenSearch = onOpenSearch,
                    onOpenAlbum = onOpenAlbum,
                    onOpenTrash = onOpenTrash,
                    onOpenAddDrive = onOpenAddDrive,
                    onOpenTransfers = onOpenTransfers,
                    onOpenSystemFiles = onOpenSystemFiles,
                    onOpenLocalMount = onOpenLocalMount
                )
            }

            val probeSummary = state.probeSummary
            val alertCount = probeSummary?.alertCount ?: 0
            val expiringSoonCount = probeSummary?.expiringSoonCount ?: 0
            val warnings = probeSummary?.warnings?.takeIf { it.isNotEmpty() } ?: probeSummary?.alerts.orEmpty()
            if (alertCount > 0 || expiringSoonCount > 0 || warnings.isNotEmpty()) {
                item(key = "health_alert") {
                    val topWarning = warnings.firstOrNull()
                    val topAdvice = topWarning?.advice?.title?.takeIf { it.isNotBlank() }
                        ?: topWarning?.credentialWarning?.takeIf { it.isNotBlank() }
                        ?: if (alertCount > 0) "部分网盘连接异常，建议立即自愈" else "部分网盘凭据即将到期，建议提前续期"
                    val showRenewAction = warnings.any {
                        it.advice?.action == "relogin" ||
                            it.credentialHealth == "expiring_soon" ||
                            it.credentialHealth == "expired"
                    }
                    HealthAlertBanner(
                        alertCount = alertCount,
                        expiringSoonCount = expiringSoonCount,
                        adviceTitle = topAdvice,
                        isProbing = state.isProbing,
                        showRenewAction = showRenewAction,
                        onRunProbe = onRunProbe,
                        onRenew = onOpenAddDrive
                    )
                }
            }

            if (state.summary.activeTransfersCount > 0) {
                item(key = "active_transfers_pill") {
                    ActiveTransfersBanner(
                        count = state.summary.activeTransfersCount,
                        downloadBps = state.summary.totalDownloadBps,
                        uploadBps = state.summary.totalUploadBps,
                        onClick = onOpenTransfers
                    )
                }
            }

            item(key = "drives_header") {
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.SpaceBetween
                ) {
                    Text(
                        text = "我的网盘与合并池",
                        style = MaterialTheme.typography.titleMedium,
                        color = MaterialTheme.colorScheme.onBackground
                    )
                    TextButton(onClick = onOpenAddDrive) {
                        Text("添加网盘")
                    }
                }
            }

            if (state.drives.isEmpty()) {
                item(key = "drives_empty") {
                    EmptyDrivesCard(onAddDrive = onOpenAddDrive)
                }
            } else if (isWideLayout) {
                val rows = state.drives.chunked(2)
                items(
                    count = rows.size,
                    key = { idx -> "drive_row_${rows[idx].first().id}" }
                ) { rowIdx ->
                    val pair = rows[rowIdx]
                    Row(
                        modifier = Modifier.fillMaxWidth(),
                        horizontalArrangement = Arrangement.spacedBy(12.dp)
                    ) {
                        DriveQuotaCard(
                            drive = pair[0],
                            isMounting = pair[0].id in state.mountingDriveIds,
                            onOpen = { onOpenDrive(pair[0].id, "/") },
                            onToggleMount = { onToggleMount(pair[0]) },
                            modifier = Modifier.weight(1f)
                        )
                        if (pair.size > 1) {
                            DriveQuotaCard(
                                drive = pair[1],
                                isMounting = pair[1].id in state.mountingDriveIds,
                                onOpen = { onOpenDrive(pair[1].id, "/") },
                                onToggleMount = { onToggleMount(pair[1]) },
                                modifier = Modifier.weight(1f)
                            )
                        } else {
                            Spacer(modifier = Modifier.weight(1f))
                        }
                    }
                }
            } else {
                items(
                    count = state.drives.size,
                    key = { idx -> "drive_${state.drives[idx].id}" }
                ) { idx ->
                    val drive = state.drives[idx]
                    DriveQuotaCard(
                        drive = drive,
                        isMounting = drive.id in state.mountingDriveIds,
                        onOpen = { onOpenDrive(drive.id, "/") },
                        onToggleMount = { onToggleMount(drive) },
                        modifier = Modifier.fillMaxWidth()
                    )
                }
            }

            item(key = "quick_access_section") {
                QuickAccessSection(
                    selectedTab = quickAccessTab,
                    onSelectTab = { quickAccessTab = it },
                    recents = state.recents,
                    favorites = state.favorites,
                    onOpenItem = { item ->
                        val targetDir = if (item.isDir) item.path else parentDirectoryOf(item.path)
                        onOpenDrive(item.driveId, targetDir)
                    }
                )
            }

            item(key = "bottom_spacer") {
                Spacer(modifier = Modifier.height(8.dp))
            }
        }
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun HeroCapacityCard(
    summary: HomeDashboardSummary,
    offlineCount: Int,
    offlineUsedBytes: Long,
    hasAnyDrive: Boolean
) {
    Card(
        shape = RoundedCornerShape(24.dp),
        colors = CardDefaults.cardColors(
            containerColor = MaterialTheme.colorScheme.primaryContainer
        ),
        modifier = Modifier.fillMaxWidth()
    ) {
        Column(modifier = Modifier.padding(20.dp)) {
            Row(
                modifier = Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.SpaceBetween
            ) {
                Text(
                    text = "聚合云端总空间",
                    style = MaterialTheme.typography.labelLarge,
                    color = MaterialTheme.colorScheme.onPrimaryContainer.copy(alpha = 0.85f)
                )
                if (summary.totalQuotaBytes > 0L) {
                    Surface(
                        shape = RoundedCornerShape(999.dp),
                        color = MaterialTheme.colorScheme.primary.copy(alpha = 0.16f)
                    ) {
                        Text(
                            text = "已用 ${summary.usedPercent}%",
                            style = MaterialTheme.typography.labelMedium.merge(TabularNumberStyle),
                            color = MaterialTheme.colorScheme.onPrimaryContainer,
                            modifier = Modifier.padding(horizontal = 10.dp, vertical = 4.dp)
                        )
                    }
                }
            }

            Spacer(modifier = Modifier.height(10.dp))

            if (summary.totalQuotaBytes > 0L) {
                Row(
                    verticalAlignment = Alignment.Bottom,
                    horizontalArrangement = Arrangement.spacedBy(6.dp)
                ) {
                    Text(
                        text = formatByteSize(summary.usedQuotaBytes),
                        style = MaterialTheme.typography.headlineLarge.merge(TabularNumberStyle),
                        color = MaterialTheme.colorScheme.onPrimaryContainer
                    )
                    Text(
                        text = "/ ${formatByteSize(summary.totalQuotaBytes)}",
                        style = MaterialTheme.typography.titleMedium.merge(TabularNumberStyle),
                        color = MaterialTheme.colorScheme.onPrimaryContainer.copy(alpha = 0.78f),
                        modifier = Modifier.padding(bottom = 3.dp)
                    )
                }
                Spacer(modifier = Modifier.height(14.dp))
                StackedQuotaBar(segments = summary.segments)
                if (summary.segments.isNotEmpty()) {
                    Spacer(modifier = Modifier.height(10.dp))
                    FlowRow(
                        horizontalArrangement = Arrangement.spacedBy(12.dp),
                        verticalArrangement = Arrangement.spacedBy(6.dp)
                    ) {
                        summary.segments.forEach { seg ->
                            val dotColor = if (seg.isOther) {
                                OtherQuotaSegmentColor
                            } else {
                                resolveDriveBrand(seg.driver).color
                            }
                            Row(verticalAlignment = Alignment.CenterVertically) {
                                Box(
                                    modifier = Modifier
                                        .size(8.dp)
                                        .clip(CircleShape)
                                        .background(dotColor)
                                )
                                Spacer(modifier = Modifier.width(5.dp))
                                Text(
                                    text = "${seg.label} ${formatByteSize(seg.usedBytes)}",
                                    style = MaterialTheme.typography.labelSmall.merge(TabularNumberStyle),
                                    color = MaterialTheme.colorScheme.onPrimaryContainer.copy(alpha = 0.85f),
                                    maxLines = 1,
                                    overflow = TextOverflow.Ellipsis
                                )
                            }
                        }
                    }
                }
            } else {
                Text(
                    text = if (hasAnyDrive) "等待各网盘上报配额" else "接入网盘查看总容量",
                    style = MaterialTheme.typography.headlineMedium,
                    color = MaterialTheme.colorScheme.onPrimaryContainer
                )
            }

            if (summary.unreportedQuotaDrives > 0) {
                Spacer(modifier = Modifier.height(6.dp))
                Text(
                    text = "另有 ${summary.unreportedQuotaDrives} 个网盘未上报配额（不计入总量）",
                    style = MaterialTheme.typography.labelSmall,
                    color = MaterialTheme.colorScheme.onPrimaryContainer.copy(alpha = 0.75f)
                )
            }

            Spacer(modifier = Modifier.height(14.dp))

            FlowRow(
                horizontalArrangement = Arrangement.spacedBy(8.dp),
                verticalArrangement = Arrangement.spacedBy(8.dp)
            ) {
                SummaryInfoChip(
                    label = "已挂载 ${summary.mountedDrivesCount} / ${summary.totalDrivesCount} 盘" +
                        if (summary.unionPoolsCount > 0) " · ${summary.unionPoolsCount} 合并池" else ""
                )
                SummaryInfoChip(
                    label = "离线缓存 $offlineCount 项 (${formatByteSize(offlineUsedBytes)})",
                    icon = Icons.Outlined.OfflinePin
                )
            }
        }
    }
}

@Composable
private fun StackedQuotaBar(segments: List<QuotaSegment>) {
    val usedSum = segments.sumOf { it.fraction.toDouble() }.toFloat().coerceIn(0f, 1f)
    val remaining = (1f - usedSum).coerceAtLeast(0f)

    Row(
        modifier = Modifier
            .fillMaxWidth()
            .height(10.dp)
            .clip(RoundedCornerShape(999.dp))
            .background(MaterialTheme.colorScheme.onPrimaryContainer.copy(alpha = 0.14f))
    ) {
        segments.forEach { seg ->
            val segColor = if (seg.isOther) {
                OtherQuotaSegmentColor
            } else {
                resolveDriveBrand(seg.driver).color
            }
            Box(
                modifier = Modifier
                    .fillMaxHeight()
                    .weight(seg.fraction.coerceAtLeast(0.005f))
                    .background(segColor)
            )
        }
        if (remaining > 0.001f) {
            Spacer(modifier = Modifier.weight(remaining))
        }
    }
}

@Composable
private fun SummaryInfoChip(
    label: String,
    icon: ImageVector? = null
) {
    Surface(
        shape = RoundedCornerShape(999.dp),
        color = MaterialTheme.colorScheme.surface.copy(alpha = 0.65f)
    ) {
        Row(
            modifier = Modifier.padding(horizontal = 10.dp, vertical = 5.dp),
            verticalAlignment = Alignment.CenterVertically
        ) {
            if (icon != null) {
                Icon(
                    imageVector = icon,
                    contentDescription = null,
                    tint = MaterialTheme.colorScheme.onSurface,
                    modifier = Modifier.size(14.dp)
                )
                Spacer(modifier = Modifier.width(4.dp))
            }
            Text(
                text = label,
                style = MaterialTheme.typography.labelMedium.merge(TabularNumberStyle),
                color = MaterialTheme.colorScheme.onSurface
            )
        }
    }
}

@Composable
private fun QuickActionsStrip(
    isWideLayout: Boolean,
    activeTransfersCount: Int,
    onOpenSearch: () -> Unit,
    onOpenAlbum: () -> Unit,
    onOpenTrash: () -> Unit,
    onOpenAddDrive: () -> Unit,
    onOpenTransfers: () -> Unit,
    onOpenSystemFiles: () -> Unit,
    onOpenLocalMount: () -> Unit
) {
    val actions = listOf(
        Triple("跨盘搜索", Icons.Outlined.Search, onOpenSearch) to null,
        Triple("本地挂载", Icons.Outlined.Storage, onOpenLocalMount) to null,
        Triple("云端相册", Icons.Outlined.PhotoLibrary, onOpenAlbum) to null,
        Triple("回收站", Icons.Outlined.DeleteOutline, onOpenTrash) to null,
        Triple("添加网盘", Icons.Outlined.AddCircleOutline, onOpenAddDrive) to null,
        Triple("传输任务", Icons.Outlined.SwapVert, onOpenTransfers) to (if (activeTransfersCount > 0) activeTransfersCount.toString() else null),
        Triple("系统文件", Icons.Outlined.FolderOpen, onOpenSystemFiles) to null
    )
    if (isWideLayout) {
        Row(
            modifier = Modifier.fillMaxWidth(),
            horizontalArrangement = Arrangement.spacedBy(10.dp)
        ) {
            actions.forEach { (triple, badge) ->
                QuickActionTile(
                    label = triple.first,
                    icon = triple.second,
                    badgeText = badge,
                    onClick = triple.third,
                    modifier = Modifier.weight(1f)
                )
            }
        }
    } else {
        Column(verticalArrangement = Arrangement.spacedBy(10.dp)) {
            actions.chunked(3).forEach { rowItems ->
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.spacedBy(10.dp)
                ) {
                    rowItems.forEach { (triple, badge) ->
                        QuickActionTile(
                            label = triple.first,
                            icon = triple.second,
                            badgeText = badge,
                            onClick = triple.third,
                            modifier = Modifier.weight(1f)
                        )
                    }
                }
            }
        }
    }
}

@Composable
private fun QuickActionTile(
    label: String,
    icon: ImageVector,
    onClick: () -> Unit,
    badgeText: String? = null,
    modifier: Modifier = Modifier
) {
    Card(
        onClick = onClick,
        shape = RoundedCornerShape(16.dp),
        colors = CardDefaults.cardColors(
            containerColor = MaterialTheme.colorScheme.surface
        ),
        modifier = modifier.heightIn(min = 72.dp)
    ) {
        Column(
            modifier = Modifier
                .fillMaxWidth()
                .padding(horizontal = 6.dp, vertical = 12.dp),
            horizontalAlignment = Alignment.CenterHorizontally,
            verticalArrangement = Arrangement.Center
        ) {
            Box(contentAlignment = Alignment.TopEnd) {
                Icon(
                    imageVector = icon,
                    contentDescription = label,
                    tint = MaterialTheme.colorScheme.primary,
                    modifier = Modifier.size(24.dp)
                )
                if (!badgeText.isNullOrBlank()) {
                    Surface(
                        shape = RoundedCornerShape(999.dp),
                        color = MaterialTheme.colorScheme.error,
                        modifier = Modifier.padding(start = 14.dp)
                    ) {
                        Text(
                            text = badgeText,
                            style = MaterialTheme.typography.labelSmall.merge(TabularNumberStyle),
                            color = MaterialTheme.colorScheme.onError,
                            modifier = Modifier.padding(horizontal = 4.dp)
                        )
                    }
                }
            }
            Spacer(modifier = Modifier.height(6.dp))
            Text(
                text = label,
                style = MaterialTheme.typography.labelMedium,
                color = MaterialTheme.colorScheme.onSurface,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
                textAlign = TextAlign.Center
            )
        }
    }
}

@Composable
private fun HealthAlertBanner(
    alertCount: Int,
    expiringSoonCount: Int,
    adviceTitle: String,
    isProbing: Boolean,
    showRenewAction: Boolean,
    onRunProbe: () -> Unit,
    onRenew: () -> Unit
) {
    val isExpiryOnly = alertCount == 0 && expiringSoonCount > 0
    val containerColor = if (isExpiryOnly) {
        MaterialTheme.colorScheme.secondaryContainer
    } else {
        MaterialTheme.colorScheme.errorContainer
    }
    val contentColor = if (isExpiryOnly) {
        MaterialTheme.colorScheme.onSecondaryContainer
    } else {
        MaterialTheme.colorScheme.onErrorContainer
    }
    val titleText = when {
        alertCount > 0 && expiringSoonCount > 0 -> "$alertCount 个连接异常 · $expiringSoonCount 个即将到期"
        alertCount > 0 -> "$alertCount 个网盘连接预警"
        else -> "$expiringSoonCount 个网盘凭据即将到期"
    }
    Surface(
        shape = RoundedCornerShape(18.dp),
        color = containerColor,
        modifier = Modifier.fillMaxWidth()
    ) {
        Row(
            modifier = Modifier.padding(horizontal = 14.dp, vertical = 12.dp),
            verticalAlignment = Alignment.CenterVertically
        ) {
            Icon(
                imageVector = Icons.Outlined.WarningAmber,
                contentDescription = "连接与凭据提醒",
                tint = contentColor,
                modifier = Modifier.size(22.dp)
            )
            Spacer(modifier = Modifier.width(10.dp))
            Column(modifier = Modifier.weight(1f)) {
                Text(
                    text = titleText,
                    style = MaterialTheme.typography.labelLarge,
                    color = contentColor
                )
                Text(
                    text = adviceTitle,
                    style = MaterialTheme.typography.bodyMedium,
                    color = contentColor.copy(alpha = 0.85f),
                    maxLines = 2,
                    overflow = TextOverflow.Ellipsis
                )
                if (showRenewAction) {
                    TextButton(
                        onClick = onRenew,
                        contentPadding = PaddingValues(horizontal = 0.dp, vertical = 2.dp)
                    ) {
                        Text("去续期", color = contentColor)
                    }
                }
            }
            Spacer(modifier = Modifier.width(8.dp))
            FilledTonalButton(
                onClick = onRunProbe,
                enabled = !isProbing,
                contentPadding = PaddingValues(horizontal = 12.dp, vertical = 6.dp)
            ) {
                if (isProbing) {
                    CircularProgressIndicator(
                        modifier = Modifier.size(16.dp),
                        strokeWidth = 2.dp
                    )
                } else {
                    Text("一键自愈")
                }
            }
        }
    }
}

@Composable
private fun ActiveTransfersBanner(
    count: Int,
    downloadBps: Long,
    uploadBps: Long,
    onClick: () -> Unit
) {
    Surface(
        onClick = onClick,
        shape = RoundedCornerShape(16.dp),
        color = MaterialTheme.colorScheme.secondaryContainer,
        modifier = Modifier.fillMaxWidth()
    ) {
        Row(
            modifier = Modifier.padding(horizontal = 14.dp, vertical = 12.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.SpaceBetween
        ) {
            Row(verticalAlignment = Alignment.CenterVertically) {
                Icon(
                    imageVector = Icons.Outlined.SwapVert,
                    contentDescription = null,
                    tint = MaterialTheme.colorScheme.onSecondaryContainer,
                    modifier = Modifier.size(20.dp)
                )
                Spacer(modifier = Modifier.width(8.dp))
                Text(
                    text = "$count 个任务正在传输",
                    style = MaterialTheme.typography.labelLarge,
                    color = MaterialTheme.colorScheme.onSecondaryContainer
                )
            }
            Text(
                text = "↓ ${formatTransferRate(downloadBps)} · ↑ ${formatTransferRate(uploadBps)}",
                style = MaterialTheme.typography.labelMedium.merge(TabularNumberStyle),
                color = MaterialTheme.colorScheme.onSecondaryContainer
            )
        }
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun DriveQuotaCard(
    drive: DriveEntityDto,
    isMounting: Boolean,
    onOpen: () -> Unit,
    onToggleMount: () -> Unit,
    modifier: Modifier = Modifier
) {
    val brand = resolveDriveBrand(driver = drive.driver, isUnionPool = drive.isUnionPool)
    val displayName = drive.name.ifBlank { drive.driverTitle.ifBlank { drive.driver } }
    val hasQuota = drive.quota.total > 0L
    val progress = if (hasQuota) {
        (drive.quota.used.toFloat() / drive.quota.total.toFloat()).coerceIn(0f, 1f)
    } else {
        0f
    }

    Card(
        onClick = onOpen,
        shape = RoundedCornerShape(20.dp),
        colors = CardDefaults.cardColors(containerColor = MaterialTheme.colorScheme.surface),
        modifier = modifier
    ) {
        Column(modifier = Modifier.padding(16.dp)) {
            Row(
                modifier = Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.CenterVertically
            ) {
                Surface(
                    shape = RoundedCornerShape(12.dp),
                    color = brand.color.copy(alpha = 0.14f),
                    modifier = Modifier.size(42.dp)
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
                    Text(
                        text = displayName,
                        style = MaterialTheme.typography.titleMedium,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis
                    )
                    Spacer(modifier = Modifier.height(3.dp))
                    FlowRow(
                        horizontalArrangement = Arrangement.spacedBy(6.dp),
                        verticalArrangement = Arrangement.spacedBy(4.dp)
                    ) {
                        if (drive.isUnionPool) {
                            TinyTag("合并池", MaterialTheme.colorScheme.primaryContainer, MaterialTheme.colorScheme.onPrimaryContainer)
                        } else if (drive.mounted) {
                            TinyTag("已挂载", MaterialTheme.colorScheme.tertiaryContainer, MaterialTheme.colorScheme.onTertiaryContainer)
                        } else {
                            TinyTag("未挂载", MaterialTheme.colorScheme.surfaceVariant, MaterialTheme.colorScheme.onSurfaceVariant)
                        }
                        if (drive.readOnly) {
                            TinyTag("只读", MaterialTheme.colorScheme.surfaceVariant, MaterialTheme.colorScheme.onSurfaceVariant)
                        }
                        if (drive.crypt.enabled) {
                            TinyTag("加密", MaterialTheme.colorScheme.secondaryContainer, MaterialTheme.colorScheme.onSecondaryContainer)
                        }
                        if (drive.isTempShare) {
                            TinyTag("临时分享", MaterialTheme.colorScheme.surfaceVariant, MaterialTheme.colorScheme.onSurfaceVariant)
                        }
                    }
                }
                if (!drive.isUnionPool) {
                    Spacer(modifier = Modifier.width(6.dp))
                    FilledTonalButton(
                        onClick = onToggleMount,
                        enabled = !isMounting,
                        shape = RoundedCornerShape(999.dp),
                        contentPadding = PaddingValues(horizontal = 12.dp, vertical = 4.dp),
                        modifier = Modifier.heightIn(min = 36.dp)
                    ) {
                        if (isMounting) {
                            CircularProgressIndicator(
                                modifier = Modifier.size(14.dp),
                                strokeWidth = 2.dp
                            )
                        } else {
                            Text(
                                text = if (drive.mounted) "卸载" else "挂载",
                                style = MaterialTheme.typography.labelMedium
                            )
                        }
                    }
                }
            }

            Spacer(modifier = Modifier.height(12.dp))

            if (hasQuota) {
                LinearProgressIndicator(
                    progress = { progress },
                    color = brand.color,
                    trackColor = MaterialTheme.colorScheme.surfaceVariant,
                    modifier = Modifier
                        .fillMaxWidth()
                        .height(6.dp)
                        .clip(RoundedCornerShape(999.dp))
                )
                Spacer(modifier = Modifier.height(6.dp))
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.SpaceBetween
                ) {
                    Text(
                        text = "${formatByteSize(drive.quota.used)} / ${formatByteSize(drive.quota.total)}",
                        style = MaterialTheme.typography.labelMedium.merge(TabularNumberStyle),
                        color = MaterialTheme.colorScheme.onSurfaceVariant
                    )
                    Text(
                        text = "${(progress * 100f).toInt()}%",
                        style = MaterialTheme.typography.labelMedium.merge(TabularNumberStyle),
                        color = MaterialTheme.colorScheme.onSurfaceVariant
                    )
                }
            } else {
                Text(
                    text = if (drive.isUnionPool) {
                        "多盘聚合视图 · 成员配额不重复计入总容量"
                    } else {
                        "${drive.driverTitle.ifBlank { drive.driver }} · 未上报配额"
                    },
                    style = MaterialTheme.typography.labelMedium,
                    color = MaterialTheme.colorScheme.onSurfaceVariant
                )
            }
        }
    }
}

@Composable
private fun TinyTag(
    text: String,
    containerColor: Color,
    contentColor: Color
) {
    Surface(
        shape = RoundedCornerShape(6.dp),
        color = containerColor
    ) {
        Text(
            text = text,
            style = MaterialTheme.typography.labelSmall,
            color = contentColor,
            modifier = Modifier.padding(horizontal = 6.dp, vertical = 2.dp)
        )
    }
}

@Composable
private fun EmptyDrivesCard(onAddDrive: () -> Unit) {
    Card(
        shape = RoundedCornerShape(20.dp),
        colors = CardDefaults.cardColors(containerColor = MaterialTheme.colorScheme.surface),
        modifier = Modifier.fillMaxWidth()
    ) {
        Column(
            modifier = Modifier
                .fillMaxWidth()
                .padding(24.dp),
            horizontalAlignment = Alignment.CenterHorizontally
        ) {
            Icon(
                imageVector = Icons.Outlined.CloudOff,
                contentDescription = null,
                tint = MaterialTheme.colorScheme.onSurfaceVariant,
                modifier = Modifier.size(40.dp)
            )
            Spacer(modifier = Modifier.height(10.dp))
            Text(
                text = "尚未接入任何网盘",
                style = MaterialTheme.typography.titleMedium
            )
            Spacer(modifier = Modifier.height(6.dp))
            Text(
                text = "添加后即可统一查看多盘总容量、最近文件并通过原生界面流畅浏览。",
                style = MaterialTheme.typography.bodyMedium,
                color = MaterialTheme.colorScheme.onSurfaceVariant,
                textAlign = TextAlign.Center
            )
            Spacer(modifier = Modifier.height(16.dp))
            Button(onClick = onAddDrive) {
                Text("添加首个网盘")
            }
        }
    }
}

@Composable
private fun QuickAccessSection(
    selectedTab: Int,
    onSelectTab: (Int) -> Unit,
    recents: List<QuickAccessItemDto>,
    favorites: List<QuickAccessItemDto>,
    onOpenItem: (QuickAccessItemDto) -> Unit
) {
    val activeList = if (selectedTab == 0) recents else favorites
    val visibleItems = activeList.take(10)

    Column(verticalArrangement = Arrangement.spacedBy(10.dp)) {
        Text(
            text = "最近访问与收藏",
            style = MaterialTheme.typography.titleMedium,
            color = MaterialTheme.colorScheme.onBackground
        )
        SingleChoiceSegmentedButtonRow(modifier = Modifier.fillMaxWidth()) {
            val labels = listOf(
                "最近访问 (${recents.size})",
                "我的收藏 (${favorites.size})"
            )
            labels.forEachIndexed { idx, label ->
                SegmentedButton(
                    shape = SegmentedButtonDefaults.itemShape(index = idx, count = labels.size),
                    selected = selectedTab == idx,
                    onClick = { onSelectTab(idx) }
                ) {
                    Text(label, maxLines = 1, overflow = TextOverflow.Ellipsis)
                }
            }
        }

        Card(
            shape = RoundedCornerShape(20.dp),
            colors = CardDefaults.cardColors(containerColor = MaterialTheme.colorScheme.surface),
            modifier = Modifier.fillMaxWidth()
        ) {
            if (visibleItems.isEmpty()) {
                Box(
                    modifier = Modifier
                        .fillMaxWidth()
                        .padding(vertical = 28.dp, horizontal = 16.dp),
                    contentAlignment = Alignment.Center
                ) {
                    Text(
                        text = if (selectedTab == 0) {
                            "暂无最近访问记录，打开文件后将自动出现在这里"
                        } else {
                            "暂无收藏条目，可在文件浏览器中一键星标常用目录"
                        },
                        style = MaterialTheme.typography.bodyMedium,
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                        textAlign = TextAlign.Center
                    )
                }
            } else {
                Column {
                    visibleItems.forEachIndexed { idx, item ->
                        QuickAccessRow(item = item, onClick = { onOpenItem(item) })
                        if (idx < visibleItems.lastIndex) {
                            HorizontalDivider(
                                modifier = Modifier.padding(start = 58.dp, end = 16.dp),
                                color = MaterialTheme.colorScheme.outlineVariant
                            )
                        }
                    }
                }
            }
        }
    }
}

@Composable
private fun QuickAccessRow(
    item: QuickAccessItemDto,
    onClick: () -> Unit
) {
    val icon = resolveCategoryIcon(category = item.category, isDir = item.isDir)
    val driveLabel = item.driveName.ifBlank { item.driveTitle }
    val timeText = formatRelativeTime(item.timestamp)
    val metaParts = buildList {
        if (driveLabel.isNotBlank()) add(driveLabel)
        if (!item.isDir && item.size > 0L) add(formatByteSize(item.size))
        if (timeText.isNotBlank()) add(timeText)
    }.joinToString(" · ")

    Row(
        modifier = Modifier
            .fillMaxWidth()
            .clickable(onClick = onClick)
            .padding(horizontal = 16.dp, vertical = 12.dp),
        verticalAlignment = Alignment.CenterVertically
    ) {
        Surface(
            shape = RoundedCornerShape(10.dp),
            color = MaterialTheme.colorScheme.surfaceVariant,
            modifier = Modifier.size(36.dp)
        ) {
            Box(contentAlignment = Alignment.Center) {
                Icon(
                    imageVector = icon,
                    contentDescription = null,
                    tint = MaterialTheme.colorScheme.primary,
                    modifier = Modifier.size(20.dp)
                )
            }
        }
        Spacer(modifier = Modifier.width(12.dp))
        Column(modifier = Modifier.weight(1f)) {
            Text(
                text = formatMiddleEllipsis(item.name.ifBlank { item.path }),
                style = MaterialTheme.typography.bodyLarge,
                color = MaterialTheme.colorScheme.onSurface,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis
            )
            if (metaParts.isNotBlank()) {
                Spacer(modifier = Modifier.height(2.dp))
                Text(
                    text = metaParts,
                    style = MaterialTheme.typography.labelMedium.merge(TabularNumberStyle),
                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis
                )
            }
        }
        if (item.inCryptScope) {
            Spacer(modifier = Modifier.width(8.dp))
            Icon(
                imageVector = Icons.Outlined.Lock,
                contentDescription = "加密区文件",
                tint = MaterialTheme.colorScheme.secondary,
                modifier = Modifier.size(16.dp)
            )
        }
    }
}

private fun parentDirectoryOf(path: String): String {
    val clean = path.trim().trimEnd('/')
    if (clean.isEmpty() || clean == "/") return "/"
    val idx = clean.lastIndexOf('/')
    return if (idx <= 0) "/" else clean.substring(0, idx)
}
