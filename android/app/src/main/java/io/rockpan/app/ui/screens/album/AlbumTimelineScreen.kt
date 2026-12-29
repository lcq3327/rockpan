package io.rockpan.app.ui.screens.album

import androidx.activity.compose.BackHandler
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.foundation.layout.aspectRatio
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.safeDrawing
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyRow
import androidx.compose.foundation.lazy.grid.GridCells
import androidx.compose.foundation.lazy.grid.GridItemSpan
import androidx.compose.foundation.lazy.grid.LazyVerticalGrid
import androidx.compose.foundation.lazy.grid.itemsIndexed
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.outlined.ArrowBack
import androidx.compose.material.icons.outlined.Lock
import androidx.compose.material.icons.outlined.PhotoLibrary
import androidx.compose.material.icons.outlined.Refresh
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.FilterChip
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Scaffold
import androidx.compose.material3.SegmentedButton
import androidx.compose.material3.SegmentedButtonDefaults
import androidx.compose.material3.SingleChoiceSegmentedButtonRow
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.TopAppBar
import androidx.compose.material3.TopAppBarDefaults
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
import androidx.compose.ui.draw.clip
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import coil3.compose.AsyncImage
import io.rockpan.app.data.api.RockPanApiClient
import io.rockpan.app.data.api.RockPanApiException
import io.rockpan.app.data.cache.ThumbnailCacheManager
import io.rockpan.app.data.model.AlbumTimelineGroupDto
import io.rockpan.app.data.model.DriveEntityDto
import io.rockpan.app.data.model.DriveFileEntryDto
import io.rockpan.app.ui.components.RockPanEmptyView
import io.rockpan.app.ui.components.RockPanErrorView
import io.rockpan.app.ui.components.RockPanLoadingView
import io.rockpan.app.ui.screens.preview.ImageLightboxScreen
import io.rockpan.app.ui.theme.TabularNumberStyle
import kotlinx.coroutines.launch

/**
 * 全屏云端相册时间轴（A2-01）：
 * - 按 D-020 自动过滤整盘加密网盘与加密子目录，缩略图固定走明文私有缓存桶；
 * - 支持按天 / 按月切换聚合，内置全屏灯箱层以完整保留滚动位置。
 */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun AlbumTimelineScreen(
    drives: List<DriveEntityDto>,
    initialDriveId: String?,
    initialDir: String,
    apiClient: RockPanApiClient,
    thumbnailCacheManager: ThumbnailCacheManager,
    isWideLayout: Boolean,
    onClose: () -> Unit,
    onVaultLocked: () -> Unit,
    onDownload: (DriveFileEntryDto) -> Unit,
    onOpenExternal: (DriveFileEntryDto) -> Unit
) {
    val scope = rememberCoroutineScope()
    val plainDrives = remember(drives) { filterPlainAlbumDrives(drives) }
    var selectedDriveId by remember(initialDriveId, plainDrives) {
        mutableStateOf(
            plainDrives.firstOrNull { it.id == initialDriveId }?.id
                ?: plainDrives.firstOrNull()?.id
        )
    }
    var activeDir by remember(initialDriveId, initialDir, selectedDriveId) {
        mutableStateOf(
            if (selectedDriveId == initialDriveId && initialDir.isNotBlank()) initialDir else "/"
        )
    }
    var granularity by remember { mutableStateOf(AlbumGranularity.DAY) }
    var rawGroups by remember { mutableStateOf<List<AlbumTimelineGroupDto>>(emptyList()) }
    var encryptedIsolated by remember { mutableStateOf(false) }
    var isLoading by remember { mutableStateOf(false) }
    var isRefreshing by remember { mutableStateOf(false) }
    var errorMessage by remember { mutableStateOf<String?>(null) }
    var lightboxIndex by remember { mutableStateOf<Int?>(null) }

    val displayGroups = remember(rawGroups, granularity) {
        groupAlbumTimeline(rawGroups, granularity)
    }
    val flatEntries = remember(displayGroups) {
        flattenAlbumToFileEntries(displayGroups)
    }
    val indexByPath = remember(flatEntries) {
        flatEntries.mapIndexed { idx, ent -> ent.path to idx }.toMap()
    }
    val plainLoader = remember(thumbnailCacheManager) {
        thumbnailCacheManager.imageLoaderFor(isCryptScope = false)
    }

    fun loadTimeline(driveId: String, dir: String, refresh: Boolean = false) {
        scope.launch {
            if (refresh) isRefreshing = true else isLoading = true
            errorMessage = null
            try {
                val res = apiClient.getDriveAlbumTimeline(driveId, dir)
                rawGroups = res.groups
                encryptedIsolated = res.encryptedIsolated
            } catch (err: RockPanApiException) {
                if (err.isVaultLocked) {
                    onVaultLocked()
                    return@launch
                }
                errorMessage = err.message
            } catch (err: Exception) {
                errorMessage = err.message ?: "读取云端相册失败"
            } finally {
                isLoading = false
                isRefreshing = false
            }
        }
    }

    LaunchedEffect(selectedDriveId, activeDir) {
        val id = selectedDriveId ?: return@LaunchedEffect
        loadTimeline(id, activeDir, refresh = false)
    }

    BackHandler(enabled = lightboxIndex == null, onBack = onClose)

    Box(modifier = Modifier.fillMaxSize()) {
        Scaffold(
            contentWindowInsets = WindowInsets.safeDrawing,
            topBar = {
                TopAppBar(
                    title = {
                        Column {
                            Text("云端相册", maxLines = 1, overflow = TextOverflow.Ellipsis)
                            if (activeDir != "/") {
                                Text(
                                    text = activeDir,
                                    style = MaterialTheme.typography.labelSmall,
                                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                                    maxLines = 1,
                                    overflow = TextOverflow.Ellipsis
                                )
                            }
                        }
                    },
                    navigationIcon = {
                        IconButton(onClick = onClose) {
                            Icon(Icons.AutoMirrored.Outlined.ArrowBack, contentDescription = "返回")
                        }
                    },
                    actions = {
                        val id = selectedDriveId
                        if (id != null) {
                            IconButton(onClick = { loadTimeline(id, activeDir, refresh = true) }) {
                                Icon(Icons.Outlined.Refresh, contentDescription = "刷新相册")
                            }
                        }
                    },
                    colors = TopAppBarDefaults.topAppBarColors(
                        containerColor = MaterialTheme.colorScheme.background
                    )
                )
            }
        ) { innerPadding ->
            Column(
                modifier = Modifier
                    .fillMaxSize()
                    .padding(innerPadding)
            ) {
                if (plainDrives.isEmpty()) {
                    RockPanEmptyView(
                        title = "暂无可展示的明文网盘",
                        subtitle = "全盘加密网盘与合并池已按安全策略排除在时间轴相册之外",
                        icon = Icons.Outlined.PhotoLibrary
                    )
                    return@Column
                }

                // 网盘选择芯片
                LazyRow(
                    contentPadding = PaddingValues(horizontal = 16.dp, vertical = 6.dp),
                    horizontalArrangement = Arrangement.spacedBy(8.dp)
                ) {
                    items(plainDrives, key = { it.id }) { drive ->
                        val label = drive.name.ifBlank { drive.driverTitle.ifBlank { drive.driver } }
                        FilterChip(
                            selected = drive.id == selectedDriveId,
                            onClick = {
                                if (selectedDriveId != drive.id) {
                                    selectedDriveId = drive.id
                                    activeDir = "/"
                                }
                            },
                            label = { Text(label, maxLines = 1, overflow = TextOverflow.Ellipsis) }
                        )
                    }
                }

                // 按天 / 按月切换 + 图片总数
                Row(
                    modifier = Modifier
                        .fillMaxWidth()
                        .padding(horizontal = 16.dp, vertical = 4.dp),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.SpaceBetween
                ) {
                    SingleChoiceSegmentedButtonRow {
                        val opts = listOf(AlbumGranularity.DAY to "按天", AlbumGranularity.MONTH to "按月")
                        opts.forEachIndexed { idx, (gran, label) ->
                            SegmentedButton(
                                shape = SegmentedButtonDefaults.itemShape(index = idx, count = opts.size),
                                selected = granularity == gran,
                                onClick = { granularity = gran }
                            ) {
                                Text(label)
                            }
                        }
                    }
                    Text(
                        text = "${flatEntries.size} 张照片",
                        style = MaterialTheme.typography.labelMedium.merge(TabularNumberStyle),
                        color = MaterialTheme.colorScheme.onSurfaceVariant
                    )
                }

                // D-020 加密隔离提示
                if (encryptedIsolated) {
                    Surface(
                        shape = RoundedCornerShape(12.dp),
                        color = MaterialTheme.colorScheme.secondaryContainer,
                        modifier = Modifier
                            .fillMaxWidth()
                            .padding(horizontal = 16.dp, vertical = 6.dp)
                    ) {
                        Row(
                            modifier = Modifier.padding(horizontal = 12.dp, vertical = 8.dp),
                            verticalAlignment = Alignment.CenterVertically
                        ) {
                            Icon(
                                Icons.Outlined.Lock,
                                contentDescription = null,
                                tint = MaterialTheme.colorScheme.onSecondaryContainer,
                                modifier = Modifier.size(16.dp)
                            )
                            Spacer(modifier = Modifier.width(8.dp))
                            Text(
                                text = "已按安全策略自动隔离加密目录，相册仅展示明文图片",
                                style = MaterialTheme.typography.bodySmall,
                                color = MaterialTheme.colorScheme.onSecondaryContainer
                            )
                        }
                    }
                }

                val currentDriveId = selectedDriveId ?: return@Column
                PullToRefreshBox(
                    isRefreshing = isRefreshing,
                    onRefresh = { loadTimeline(currentDriveId, activeDir, refresh = true) },
                    modifier = Modifier.weight(1f)
                ) {
                    when {
                        isLoading && rawGroups.isEmpty() -> {
                            RockPanLoadingView(message = "正在整理时间轴照片...")
                        }

                        errorMessage != null && rawGroups.isEmpty() -> {
                            RockPanErrorView(
                                title = "相册加载失败",
                                message = errorMessage.orEmpty(),
                                onRetry = { loadTimeline(currentDriveId, activeDir, refresh = false) }
                            )
                        }

                        displayGroups.isEmpty() -> {
                            RockPanEmptyView(
                                title = "未发现图片文件",
                                subtitle = "当前扫描范围内没有可展示的明文照片",
                                icon = Icons.Outlined.PhotoLibrary
                            )
                        }

                        else -> {
                            val columns = if (isWideLayout) 5 else 3
                            LazyVerticalGrid(
                                columns = GridCells.Fixed(columns),
                                contentPadding = PaddingValues(horizontal = 12.dp, vertical = 8.dp),
                                horizontalArrangement = Arrangement.spacedBy(4.dp),
                                verticalArrangement = Arrangement.spacedBy(4.dp),
                                modifier = Modifier.fillMaxSize()
                            ) {
                                displayGroups.forEach { group ->
                                    item(
                                        key = "hdr_${group.dateKey}",
                                        span = { GridItemSpan(maxLineSpan) }
                                    ) {
                                        Row(
                                            modifier = Modifier
                                                .fillMaxWidth()
                                                .padding(horizontal = 4.dp, vertical = 8.dp),
                                            verticalAlignment = Alignment.CenterVertically,
                                            horizontalArrangement = Arrangement.SpaceBetween
                                        ) {
                                            Text(
                                                text = group.label.ifBlank { group.dateKey },
                                                style = MaterialTheme.typography.titleSmall,
                                                color = MaterialTheme.colorScheme.onBackground
                                            )
                                            Text(
                                                text = "${group.items.size} 张",
                                                style = MaterialTheme.typography.labelSmall.merge(TabularNumberStyle),
                                                color = MaterialTheme.colorScheme.onSurfaceVariant
                                            )
                                        }
                                    }
                                    itemsIndexed(
                                        items = group.items,
                                        key = { _, item -> "img_${group.dateKey}_${item.path}" }
                                    ) { _, item ->
                                        val thumbUrl = remember(currentDriveId, item.path, apiClient) {
                                            apiClient.buildThumbnailUrl(currentDriveId, item.path, widthPx = 320)
                                        }
                                        Box(
                                            modifier = Modifier
                                                .aspectRatio(1f)
                                                .clip(RoundedCornerShape(6.dp))
                                                .background(MaterialTheme.colorScheme.surfaceVariant)
                                                .clickable {
                                                    lightboxIndex = indexByPath[item.path] ?: 0
                                                }
                                        ) {
                                            AsyncImage(
                                                model = thumbUrl,
                                                imageLoader = plainLoader,
                                                contentDescription = item.name,
                                                contentScale = ContentScale.Crop,
                                                modifier = Modifier.fillMaxSize()
                                            )
                                        }
                                    }
                                }
                                item(key = "album_tail", span = { GridItemSpan(maxLineSpan) }) {
                                    Spacer(modifier = Modifier.height(16.dp))
                                }
                            }
                        }
                    }
                }
            }
        }

        val activeLightboxIdx = lightboxIndex
        val activeDrive = selectedDriveId
        if (activeLightboxIdx != null && activeDrive != null && flatEntries.isNotEmpty()) {
            ImageLightboxScreen(
                driveId = activeDrive,
                images = flatEntries,
                initialIndex = activeLightboxIdx,
                apiClient = apiClient,
                thumbnailCacheManager = thumbnailCacheManager,
                onClose = { lightboxIndex = null },
                onDownload = onDownload,
                onOpenExternal = onOpenExternal,
                onVaultLocked = onVaultLocked
            )
        }
    }
}
