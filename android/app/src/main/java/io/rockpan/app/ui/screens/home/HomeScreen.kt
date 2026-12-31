package io.rockpan.app.ui.screens.home

import androidx.compose.foundation.BorderStroke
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
import androidx.compose.material.icons.outlined.Add
import androidx.compose.material.icons.outlined.CloudOff
import androidx.compose.material.icons.outlined.DeleteOutline
import androidx.compose.material.icons.outlined.Lock
import androidx.compose.material.icons.outlined.OfflinePin
import androidx.compose.material.icons.outlined.PhotoLibrary
import androidx.compose.material.icons.outlined.Storage
import androidx.compose.material.icons.outlined.SwapVert
import androidx.compose.material.icons.outlined.WarningAmber
import androidx.compose.material3.Button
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
import io.rockpan.app.ui.components.InfoHelpButton
import io.rockpan.app.ui.components.RockPanErrorView
import io.rockpan.app.ui.components.RockPanLoadingView
import io.rockpan.app.ui.components.RockPanSurfaceCard
import io.rockpan.app.ui.components.SemanticIconBadge
import io.rockpan.app.ui.theme.OtherQuotaSegmentColor
import io.rockpan.app.ui.theme.TabularNumberStyle
import io.rockpan.app.ui.theme.resolveCategoryColors
import io.rockpan.app.ui.theme.resolveCategoryIcon
import io.rockpan.app.ui.theme.resolveDriveBrand
import io.rockpan.app.ui.theme.semanticColors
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
    onOpenOfflineCache: () -> Unit = {},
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
            contentPadding = PaddingValues(horizontal = 16.dp, vertical = 12.dp),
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

            // 严格固定 4 格高频入口：本地挂载 / 云端相册 / 离线缓存 / 回收站
            item(key = "quick_actions") {
                QuickActionsFourGrid(
                    onOpenLocalMount = onOpenLocalMount,
                    onOpenAlbum = onOpenAlbum,
                    onOpenOfflineCache = onOpenOfflineCache,
                    onOpenTrash = onOpenTrash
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
                        text = "我的网盘",
                        style = MaterialTheme.typography.titleMedium,
                        color = MaterialTheme.colorScheme.onBackground
                    )
                    TextButton(
                        onClick = onOpenAddDrive,
                        modifier = Modifier.heightIn(min = 48.dp)
                    ) {
                        Icon(
                            imageVector = Icons.Outlined.Add,
                            contentDescription = null,
                            modifier = Modifier.size(18.dp)
                        )
                        Spacer(modifier = Modifier.width(4.dp))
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
                Spacer(modifier = Modifier.height(12.dp))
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
    RockPanSurfaceCard(
        shape = MaterialTheme.shapes.large,
        containerColor = MaterialTheme.colorScheme.surface,
        modifier = Modifier.fillMaxWidth()
    ) {
        Column(modifier = Modifier.padding(horizontal = 18.dp, vertical = 16.dp)) {
            Row(
                modifier = Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.SpaceBetween
            ) {
                Row(verticalAlignment = Alignment.CenterVertically) {
                    Text(
                        text = "聚合云端空间",
                        style = MaterialTheme.typography.labelLarge,
                        color = MaterialTheme.colorScheme.onSurfaceVariant
                    )
                    if (summary.unreportedQuotaDrives > 0) {
                        InfoHelpButton(
                            title = "容量统计说明",
                            summary = "合并池与临时分享不重复计入总容量。",
                            bullets = listOf(
                                "另有 ${summary.unreportedQuotaDrives} 个网盘未上报配额，暂未计入总空间。",
                                "下拉页面可刷新各网盘最新配额。"
                            ),
                            contentDescription = "容量统计说明"
                        )
                    }
                }
                if (summary.totalQuotaBytes > 0L) {
                    Surface(
                        shape = RoundedCornerShape(999.dp),
                        color = MaterialTheme.colorScheme.primaryContainer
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

            Spacer(modifier = Modifier.height(6.dp))

            if (summary.totalQuotaBytes > 0L) {
                Row(
                    verticalAlignment = Alignment.Bottom,
                    horizontalArrangement = Arrangement.spacedBy(6.dp)
                ) {
                    Text(
                        text = formatByteSize(summary.usedQuotaBytes),
                        style = MaterialTheme.typography.headlineLarge.merge(TabularNumberStyle),
                        color = MaterialTheme.colorScheme.onSurface
                    )
                    Text(
                        text = "/ ${formatByteSize(summary.totalQuotaBytes)}",
                        style = MaterialTheme.typography.titleMedium.merge(TabularNumberStyle),
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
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
                                        .size(7.dp)
                                        .clip(CircleShape)
                                        .background(dotColor)
                                )
                                Spacer(modifier = Modifier.width(5.dp))
                                Text(
                                    text = "${seg.label} ${formatByteSize(seg.usedBytes)}",
                                    style = MaterialTheme.typography.labelSmall.merge(TabularNumberStyle),
                                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                                    maxLines = 1,
                                    overflow = TextOverflow.Ellipsis
                                )
                            }
                        }
                    }
                }
            } else {
                Text(
                    text = if (hasAnyDrive) "等待各网盘上报配额" else "添加网盘查看总空间",
                    style = MaterialTheme.typography.headlineMedium,
                    color = MaterialTheme.colorScheme.onSurface
                )
            }

            Spacer(modifier = Modifier.height(12.dp))
            HorizontalDivider(color = MaterialTheme.colorScheme.outlineVariant)
            Spacer(modifier = Modifier.height(10.dp))

            Row(
                modifier = Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.SpaceBetween,
                verticalAlignment = Alignment.CenterVertically
            ) {
                Text(
                    text = buildString {
                        append("已挂载 ${summary.mountedDrivesCount}/${summary.totalDrivesCount} 盘")
                        if (summary.unionPoolsCount > 0) append(" · ${summary.unionPoolsCount} 合并池")
                    },
                    style = MaterialTheme.typography.labelMedium.merge(TabularNumberStyle),
                    color = MaterialTheme.colorScheme.onSurfaceVariant
                )
                Text(
                    text = if (offlineCount > 0) {
                        "离线缓存 $offlineCount 项 · ${formatByteSize(offlineUsedBytes)}"
                    } else {
                        "离线缓存 0 项"
                    },
                    style = MaterialTheme.typography.labelMedium.merge(TabularNumberStyle),
                    color = MaterialTheme.colorScheme.onSurfaceVariant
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
            .height(8.dp)
            .clip(RoundedCornerShape(999.dp))
            .background(MaterialTheme.colorScheme.surfaceContainerHigh)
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

private data class HomeQuickTileSpec(
    val label: String,
    val icon: ImageVector,
    val tint: Color,
    val containerColor: Color,
    val onClick: () -> Unit
)

@Composable
private fun QuickActionsFourGrid(
    onOpenLocalMount: () -> Unit,
    onOpenAlbum: () -> Unit,
    onOpenOfflineCache: () -> Unit,
    onOpenTrash: () -> Unit
) {
    val semantic = MaterialTheme.semanticColors
    val tiles = listOf(
        HomeQuickTileSpec(
            label = "本地挂载",
            icon = Icons.Outlined.Storage,
            tint = semantic.success,
            containerColor = semantic.successContainer,
            onClick = onOpenLocalMount
        ),
        HomeQuickTileSpec(
            label = "云端相册",
            icon = Icons.Outlined.PhotoLibrary,
            tint = semantic.image,
            containerColor = semantic.imageContainer,
            onClick = onOpenAlbum
        ),
        HomeQuickTileSpec(
            label = "离线缓存",
            icon = Icons.Outlined.OfflinePin,
            tint = semantic.info,
            containerColor = semantic.infoContainer,
            onClick = onOpenOfflineCache
        ),
        HomeQuickTileSpec(
            label = "回收站",
            icon = Icons.Outlined.DeleteOutline,
            tint = semantic.archive,
            containerColor = semantic.archiveContainer,
            onClick = onOpenTrash
        )
    )
    Row(
        modifier = Modifier.fillMaxWidth(),
        horizontalArrangement = Arrangement.spacedBy(10.dp)
    ) {
        tiles.forEach { spec ->
            RockPanSurfaceCard(
                onClick = spec.onClick,
                shape = MaterialTheme.shapes.medium,
                modifier = Modifier
                    .weight(1f)
                    .heightIn(min = 82.dp)
            ) {
                Column(
                    modifier = Modifier
                        .fillMaxWidth()
                        .padding(horizontal = 6.dp, vertical = 12.dp),
                    horizontalAlignment = Alignment.CenterHorizontally,
                    verticalArrangement = Arrangement.Center
                ) {
                    SemanticIconBadge(
                        icon = spec.icon,
                        tint = spec.tint,
                        containerColor = spec.containerColor,
                        sizeDp = 38,
                        iconSizeDp = 20
                    )
                    Spacer(modifier = Modifier.height(7.dp))
                    Text(
                        text = spec.label,
                        style = MaterialTheme.typography.labelMedium,
                        color = MaterialTheme.colorScheme.onSurface,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                        textAlign = TextAlign.Center
                    )
                }
            }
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
    val semantic = MaterialTheme.semanticColors
    val isExpiryOnly = alertCount == 0 && expiringSoonCount > 0
    val containerColor = if (isExpiryOnly) {
        semantic.warningContainer
    } else {
        MaterialTheme.colorScheme.errorContainer
    }
    val contentColor = if (isExpiryOnly) {
        semantic.onWarningContainer
    } else {
        MaterialTheme.colorScheme.onErrorContainer
    }
    val titleText = when {
        alertCount > 0 && expiringSoonCount > 0 -> "$alertCount 个连接异常 · $expiringSoonCount 个即将到期"
        alertCount > 0 -> "$alertCount 个网盘连接异常"
        else -> "$expiringSoonCount 个网盘凭据即将到期"
    }
    Surface(
        shape = MaterialTheme.shapes.medium,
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
                    style = MaterialTheme.typography.titleSmall,
                    color = contentColor
                )
                Text(
                    text = adviceTitle,
                    style = MaterialTheme.typography.bodySmall,
                    color = contentColor.copy(alpha = 0.88f),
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
                contentPadding = PaddingValues(horizontal = 12.dp, vertical = 6.dp),
                modifier = Modifier.heightIn(min = 40.dp)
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
    val semantic = MaterialTheme.semanticColors
    Surface(
        onClick = onClick,
        shape = MaterialTheme.shapes.medium,
        color = MaterialTheme.colorScheme.surface,
        border = BorderStroke(1.dp, MaterialTheme.colorScheme.outlineVariant),
        modifier = Modifier.fillMaxWidth()
    ) {
        Row(
            modifier = Modifier.padding(horizontal = 14.dp, vertical = 12.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.SpaceBetween
        ) {
            Row(verticalAlignment = Alignment.CenterVertically) {
                SemanticIconBadge(
                    icon = Icons.Outlined.SwapVert,
                    tint = semantic.info,
                    containerColor = semantic.infoContainer,
                    sizeDp = 32,
                    iconSizeDp = 18
                )
                Spacer(modifier = Modifier.width(10.dp))
                Text(
                    text = "$count 个任务传输中",
                    style = MaterialTheme.typography.titleSmall.merge(TabularNumberStyle),
                    color = MaterialTheme.colorScheme.onSurface
                )
            }
            Text(
                text = "↓ ${formatTransferRate(downloadBps)} · ↑ ${formatTransferRate(uploadBps)}",
                style = MaterialTheme.typography.labelMedium.merge(TabularNumberStyle),
                color = MaterialTheme.colorScheme.primary
            )
        }
    }
}

@Composable
private fun DriveQuotaCard(
    drive: DriveEntityDto,
    isMounting: Boolean,
    onOpen: () -> Unit,
    onToggleMount: () -> Unit,
    modifier: Modifier = Modifier
) {
    val semantic = MaterialTheme.semanticColors
    val brand = resolveDriveBrand(driver = drive.driver, isUnionPool = drive.isUnionPool)
    val displayName = drive.name.ifBlank { drive.driverTitle.ifBlank { drive.driver } }
    val hasQuota = drive.quota.total > 0L
    val progress = if (hasQuota) {
        (drive.quota.used.toFloat() / drive.quota.total.toFloat()).coerceIn(0f, 1f)
    } else {
        0f
    }

    val statusDotColor = when {
        drive.isUnionPool -> brand.color
        drive.mounted -> semantic.success
        else -> MaterialTheme.colorScheme.outline
    }
    val statusMeta = buildList {
        add(
            when {
                drive.isUnionPool -> "合并池"
                drive.mounted -> "已挂载"
                else -> "未挂载"
            }
        )
        if (drive.readOnly) add("只读")
        if (drive.crypt.enabled) add("加密")
        if (drive.isTempShare) add("临时分享")
    }.joinToString(" · ")

    RockPanSurfaceCard(
        onClick = onOpen,
        shape = MaterialTheme.shapes.large,
        modifier = modifier
    ) {
        Column(modifier = Modifier.padding(14.dp)) {
            Row(
                modifier = Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.CenterVertically
            ) {
                Surface(
                    shape = MaterialTheme.shapes.small,
                    color = brand.color.copy(alpha = 0.12f),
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
                        color = MaterialTheme.colorScheme.onSurface,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis
                    )
                    Spacer(modifier = Modifier.height(3.dp))
                    Row(verticalAlignment = Alignment.CenterVertically) {
                        Box(
                            modifier = Modifier
                                .size(7.dp)
                                .clip(CircleShape)
                                .background(statusDotColor)
                        )
                        Spacer(modifier = Modifier.width(6.dp))
                        Text(
                            text = statusMeta,
                            style = MaterialTheme.typography.bodySmall,
                            color = MaterialTheme.colorScheme.onSurfaceVariant,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis
                        )
                    }
                }
                if (!drive.isUnionPool) {
                    Spacer(modifier = Modifier.width(6.dp))
                    FilledTonalButton(
                        onClick = onToggleMount,
                        enabled = !isMounting,
                        shape = RoundedCornerShape(999.dp),
                        contentPadding = PaddingValues(horizontal = 14.dp, vertical = 0.dp),
                        modifier = Modifier.heightIn(min = 40.dp)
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
                    trackColor = MaterialTheme.colorScheme.surfaceContainerHigh,
                    modifier = Modifier
                        .fillMaxWidth()
                        .height(5.dp)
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
                    text = if (drive.isUnionPool) "多盘聚合视图" else "${drive.driverTitle.ifBlank { drive.driver }} · 未上报配额",
                    style = MaterialTheme.typography.bodySmall,
                    color = MaterialTheme.colorScheme.onSurfaceVariant
                )
            }
        }
    }
}

@Composable
private fun EmptyDrivesCard(onAddDrive: () -> Unit) {
    RockPanSurfaceCard(
        shape = MaterialTheme.shapes.large,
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
                modifier = Modifier.size(38.dp)
            )
            Spacer(modifier = Modifier.height(10.dp))
            Text(
                text = "尚未接入网盘",
                style = MaterialTheme.typography.titleMedium
            )
            Spacer(modifier = Modifier.height(6.dp))
            Text(
                text = "接入后即可统一查看总空间与浏览云端文件",
                style = MaterialTheme.typography.bodySmall,
                color = MaterialTheme.colorScheme.onSurfaceVariant,
                textAlign = TextAlign.Center
            )
            Spacer(modifier = Modifier.height(16.dp))
            Button(
                onClick = onAddDrive,
                shape = MaterialTheme.shapes.small
            ) {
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
                    Text(
                        text = label,
                        style = MaterialTheme.typography.labelLarge.merge(TabularNumberStyle),
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis
                    )
                }
            }
        }

        RockPanSurfaceCard(
            shape = MaterialTheme.shapes.large,
            modifier = Modifier.fillMaxWidth()
        ) {
            if (visibleItems.isEmpty()) {
                Box(
                    modifier = Modifier
                        .fillMaxWidth()
                        .padding(vertical = 26.dp, horizontal = 16.dp),
                    contentAlignment = Alignment.Center
                ) {
                    Text(
                        text = if (selectedTab == 0) "暂无最近访问记录" else "暂无收藏条目",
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
                                modifier = Modifier.padding(start = 62.dp, end = 16.dp),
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
    val semantic = MaterialTheme.semanticColors
    val displayName = item.name.ifBlank { item.path }
    val icon = resolveCategoryIcon(category = item.category, isDir = item.isDir, fileName = displayName)
    val (tint, containerColor) = resolveCategoryColors(
        semantic = semantic,
        category = item.category,
        isDir = item.isDir,
        fileName = displayName
    )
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
            .padding(horizontal = 14.dp, vertical = 12.dp),
        verticalAlignment = Alignment.CenterVertically
    ) {
        SemanticIconBadge(
            icon = icon,
            tint = tint,
            containerColor = containerColor,
            sizeDp = 38,
            iconSizeDp = 20
        )
        Spacer(modifier = Modifier.width(12.dp))
        Column(modifier = Modifier.weight(1f)) {
            Text(
                text = formatMiddleEllipsis(displayName),
                style = MaterialTheme.typography.bodyLarge,
                color = MaterialTheme.colorScheme.onSurface,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis
            )
            if (metaParts.isNotBlank()) {
                Spacer(modifier = Modifier.height(2.dp))
                Text(
                    text = metaParts,
                    style = MaterialTheme.typography.bodySmall.merge(TabularNumberStyle),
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
