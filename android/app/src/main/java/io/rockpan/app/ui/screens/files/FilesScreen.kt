package io.rockpan.app.ui.screens.files

import androidx.activity.compose.BackHandler
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.animation.AnimatedVisibility
import androidx.compose.animation.core.animateFloatAsState
import androidx.compose.animation.slideInVertically
import androidx.compose.animation.slideOutVertically
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.ExperimentalFoundationApi
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.combinedClickable
import androidx.compose.foundation.gestures.detectHorizontalDragGestures
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.aspectRatio
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.offset
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.LazyRow
import androidx.compose.foundation.lazy.grid.GridCells
import androidx.compose.foundation.lazy.grid.LazyVerticalGrid
import androidx.compose.foundation.lazy.grid.items
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.outlined.CompareArrows
import androidx.compose.material.icons.automirrored.outlined.DriveFileMove
import androidx.compose.material.icons.automirrored.outlined.NoteAdd
import androidx.compose.material.icons.automirrored.outlined.OpenInNew
import androidx.compose.material.icons.automirrored.outlined.Sort
import androidx.compose.material.icons.automirrored.outlined.ViewList
import androidx.compose.material.icons.filled.CheckCircle
import androidx.compose.material.icons.filled.PlayArrow
import androidx.compose.material.icons.filled.Star
import androidx.compose.material.icons.outlined.Add
import androidx.compose.material.icons.outlined.Cast
import androidx.compose.material.icons.outlined.CheckCircle
import androidx.compose.material.icons.outlined.ChevronRight
import androidx.compose.material.icons.outlined.Close
import androidx.compose.material.icons.outlined.ContentCopy
import androidx.compose.material.icons.outlined.CreateNewFolder
import androidx.compose.material.icons.outlined.DeleteOutline
import androidx.compose.material.icons.outlined.Download
import androidx.compose.material.icons.outlined.DriveFileRenameOutline
import androidx.compose.material.icons.outlined.FolderOpen
import androidx.compose.material.icons.outlined.FolderZip
import androidx.compose.material.icons.outlined.GridView
import androidx.compose.material.icons.outlined.Info
import androidx.compose.material.icons.outlined.Lock
import androidx.compose.material.icons.outlined.MoreVert
import androidx.compose.material.icons.outlined.OfflinePin
import androidx.compose.material.icons.outlined.PhotoLibrary
import androidx.compose.material.icons.outlined.RadioButtonUnchecked
import androidx.compose.material.icons.outlined.Search
import androidx.compose.material.icons.outlined.SelectAll
import androidx.compose.material.icons.outlined.StarBorder
import androidx.compose.material.icons.outlined.UploadFile
import androidx.compose.material.icons.outlined.Visibility
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.Card
import androidx.compose.material3.CardDefaults
import androidx.compose.material3.Checkbox
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.FloatingActionButton
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.ListItem
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.ModalBottomSheet
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.VerticalDivider
import androidx.compose.material3.pulltorefresh.PullToRefreshBox
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableFloatStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.hapticfeedback.HapticFeedbackType
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.platform.LocalHapticFeedback
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.IntOffset
import androidx.compose.ui.unit.dp
import coil3.compose.AsyncImage
import io.rockpan.app.data.api.RockPanApiClient
import io.rockpan.app.data.cache.ThumbnailCacheManager
import io.rockpan.app.data.model.DriveEntityDto
import io.rockpan.app.data.model.DriveEntryStatDto
import io.rockpan.app.data.model.DriveFileEntryDto
import io.rockpan.app.data.model.SearchHitDto
import io.rockpan.app.ui.components.RockPanEmptyView
import io.rockpan.app.ui.components.RockPanErrorView
import io.rockpan.app.ui.components.RockPanLoadingView
import io.rockpan.app.ui.components.RockPanSurfaceCard
import io.rockpan.app.ui.components.SemanticIconBadge
import io.rockpan.app.ui.screens.archive.isSupportedCloudArchive
import io.rockpan.app.ui.screens.dlna.isDlnaCastableMedia
import io.rockpan.app.ui.screens.preview.isPreviewableFile
import io.rockpan.app.ui.screens.tools.BatchRenameSheet
import kotlinx.coroutines.launch
import io.rockpan.app.ui.theme.TabularNumberStyle
import io.rockpan.app.ui.theme.resolveCategoryColors
import io.rockpan.app.ui.theme.resolveCategoryIcon
import io.rockpan.app.ui.theme.resolveDriveBrand
import io.rockpan.app.ui.theme.semanticColors
import io.rockpan.app.utils.formatByteSize
import io.rockpan.app.utils.formatMiddleEllipsis
import io.rockpan.app.utils.formatRelativeTime
import kotlin.math.roundToInt

@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun FilesScreen(
    apiClient: RockPanApiClient,
    drives: List<DriveEntityDto>,
    filesState: FilesUiState,
    searchState: GlobalSearchUiState,
    thumbnailCacheManager: ThumbnailCacheManager,
    isExpandedWidth: Boolean,
    viewModel: FileBrowserViewModel,
    searchViewModel: GlobalSearchViewModel,
    onOpenSystemFiles: () -> Unit,
    onOpenAddDrive: () -> Unit = {},
    onPinOfflineCache: (driveId: String, entry: DriveFileEntryDto) -> Unit = { _, _ -> },
    onOpenAlbum: (driveId: String, dir: String) -> Unit = { _, _ -> },
    onOpenFolderDiff: (driveId: String, dir: String) -> Unit = { _, _ -> },
    onOpenArchive: (driveId: String, entry: DriveFileEntryDto) -> Unit = { _, _ -> },
    onDlnaCast: (driveId: String, entry: DriveFileEntryDto) -> Unit = { _, _ -> },
    onOpenPreview: (driveId: String, entry: DriveFileEntryDto, allEntries: List<DriveFileEntryDto>) -> Unit = { _, _, _ -> },
    modifier: Modifier = Modifier
) {
    val context = LocalContext.current
    val haptics = LocalHapticFeedback.current
    val scope = rememberCoroutineScope()

    var showCreateSheet by remember { mutableStateOf(false) }
    var showNewFolderDialog by remember { mutableStateOf(false) }
    var showNewFileDialog by remember { mutableStateOf(false) }
    var newEntryName by remember { mutableStateOf("") }
    var renameText by remember(filesState.pendingRenameEntry) {
        mutableStateOf(filesState.pendingRenameEntry?.name.orEmpty())
    }
    var showSortMenu by remember { mutableStateOf(false) }
    var showBatchRenameSheet by remember { mutableStateOf(false) }
    var lastRenameBatch by remember { mutableStateOf<Triple<String, String, Int>?>(null) }
    var isRollingBackRename by remember { mutableStateOf(false) }
    var openSwipePath by remember(filesState.currentDriveId, filesState.currentPath) {
        mutableStateOf<String?>(null)
    }
    val currentDrive = remember(drives, filesState.currentDriveId) {
        drives.firstOrNull { it.id == filesState.currentDriveId }
    }
    LaunchedEffect(filesState.currentDriveId) {
        if (lastRenameBatch?.first != filesState.currentDriveId) {
            lastRenameBatch = null
        }
    }

    val uploadLauncher = rememberLauncherForActivityResult(
        contract = ActivityResultContracts.OpenMultipleDocuments()
    ) { uris ->
        if (uris.isNotEmpty()) {
            viewModel.uploadDocuments(context, uris)
        }
    }

    BackHandler(
        enabled = filesState.isSelectionMode || filesState.isSearchOpen || filesState.currentDriveId != null
    ) {
        when {
            filesState.isSelectionMode -> viewModel.clearSelection()
            filesState.isSearchOpen -> viewModel.setSearchOpen(false)
            else -> viewModel.navigateUp()
        }
    }

    if (filesState.isSearchOpen) {
        GlobalSearchScreen(
            state = searchState,
            hasDriveContext = filesState.currentDriveId != null,
            onQueryChange = searchViewModel::onQueryChange,
            onSubmit = searchViewModel::submitSearch,
            onSelectScope = searchViewModel::selectScope,
            onSelectCategory = searchViewModel::selectCategory,
            onSelectSortBy = searchViewModel::selectSortBy,
            onSelectRecentQuery = searchViewModel::applyRecentQuery,
            onSelectHit = { hit: SearchHitDto ->
                viewModel.setSearchOpen(false)
                val targetDir = if (hit.isDir) hit.path else parentRelPath(hit.path)
                val highlight = if (hit.isDir) null else hit.path
                viewModel.openDirectory(hit.driveId, targetDir, highlightPath = highlight)
            },
            onClose = { viewModel.setSearchOpen(false) },
            modifier = modifier
        )
        return
    }

    val handleOpenFile: (DriveFileEntryDto) -> Unit = { entry ->
        if (entry.isDir) {
            openSwipePath = null
            val driveId = filesState.currentDriveId
            if (driveId != null) {
                viewModel.openDirectory(driveId, entry.path)
            }
        } else {
            viewModel.recordRecent(entry)
            val driveId = filesState.currentDriveId
            when {
                driveId != null && isSupportedCloudArchive(entry.name) -> {
                    onOpenArchive(driveId, entry)
                }

                driveId != null && isPreviewableFile(entry.name, entry.category) -> {
                    onOpenPreview(driveId, entry, filesState.entries)
                }

                else -> {
                    viewModel.showActionSheet(entry)
                }
            }
        }
    }

    val mainPane: @Composable (Modifier) -> Unit = { paneModifier ->
        Box(modifier = paneModifier.fillMaxSize()) {
            Column(modifier = Modifier.fillMaxSize()) {
                // 压薄顶部搜索胶囊条，腾出更多内容视口
                Surface(
                    onClick = {
                        searchViewModel.updateContext(filesState.currentDriveId, filesState.currentPath)
                        viewModel.setSearchOpen(true)
                    },
                    shape = RoundedCornerShape(999.dp),
                    color = MaterialTheme.colorScheme.surface,
                    border = BorderStroke(1.dp, MaterialTheme.colorScheme.outlineVariant),
                    modifier = Modifier
                        .fillMaxWidth()
                        .padding(horizontal = 16.dp, vertical = 4.dp)
                ) {
                    Row(
                        modifier = Modifier.padding(horizontal = 14.dp, vertical = 9.dp),
                        verticalAlignment = Alignment.CenterVertically
                    ) {
                        Icon(
                            imageVector = Icons.Outlined.Search,
                            contentDescription = null,
                            tint = MaterialTheme.colorScheme.onSurfaceVariant,
                            modifier = Modifier.size(18.dp)
                        )
                        Spacer(modifier = Modifier.width(8.dp))
                        Text(
                            text = "搜索网盘文件...",
                            style = MaterialTheme.typography.bodyMedium,
                            color = MaterialTheme.colorScheme.onSurfaceVariant
                        )
                    }
                }

                // 上传进度条
                AnimatedVisibility(visible = filesState.uploadState.active) {
                    val up = filesState.uploadState
                    Surface(
                        shape = RoundedCornerShape(14.dp),
                        color = MaterialTheme.colorScheme.secondaryContainer,
                        modifier = Modifier
                            .fillMaxWidth()
                            .padding(horizontal = 16.dp, vertical = 4.dp)
                    ) {
                        Column(modifier = Modifier.padding(horizontal = 14.dp, vertical = 10.dp)) {
                            Text(
                                text = "正在上传 (${up.doneCount + 1}/${up.totalCount}) · ${formatMiddleEllipsis(up.currentFileName, 24)}",
                                style = MaterialTheme.typography.labelLarge.merge(TabularNumberStyle),
                                color = MaterialTheme.colorScheme.onSecondaryContainer,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis
                            )
                            Spacer(modifier = Modifier.height(6.dp))
                            LinearProgressIndicator(
                                progress = {
                                    if (up.totalCount > 0) {
                                        (up.doneCount.toFloat() / up.totalCount.toFloat()).coerceIn(0f, 1f)
                                    } else {
                                        0f
                                    }
                                },
                                modifier = Modifier.fillMaxWidth()
                            )
                        }
                    }
                }

                if (filesState.currentDriveId == null) {
                    AllDrivesListView(
                        drives = drives,
                        onSelectDrive = { drive -> viewModel.openDirectory(drive.id, "/") },
                        onOpenAddDrive = onOpenAddDrive,
                        modifier = Modifier.weight(1f)
                    )
                } else {
                    val activeDrive = viewModel.currentDriveInfo(drives)
                    val activeDriveLabel = activeDrive?.name?.ifBlank { activeDrive.driverTitle } ?: "网盘"

                    // 紧凑横向面包屑
                    LazyRow(
                        contentPadding = PaddingValues(horizontal = 14.dp, vertical = 2.dp),
                        horizontalArrangement = Arrangement.spacedBy(2.dp),
                        verticalAlignment = Alignment.CenterVertically
                    ) {
                        if (!isExpandedWidth) {
                            item(key = "crumb_root") {
                                BreadcrumbPill(
                                    label = "全部网盘",
                                    selected = false,
                                    onClick = { viewModel.openAllDrives() }
                                )
                            }
                            item(key = "sep_root") {
                                Icon(
                                    Icons.Outlined.ChevronRight,
                                    contentDescription = null,
                                    tint = MaterialTheme.colorScheme.onSurfaceVariant,
                                    modifier = Modifier.size(16.dp)
                                )
                            }
                        }
                        item(key = "crumb_drive") {
                            BreadcrumbPill(
                                label = activeDriveLabel,
                                selected = filesState.currentPath == "/",
                                onClick = { viewModel.openDirectory(filesState.currentDriveId, "/") }
                            )
                        }
                        val subCrumbs = filesState.breadcrumbs.filter { it.path != "/" }
                        items(subCrumbs.size, key = { idx -> "crumb_${subCrumbs[idx].path}" }) { idx ->
                            val crumb = subCrumbs[idx]
                            Row(verticalAlignment = Alignment.CenterVertically) {
                                Icon(
                                    Icons.Outlined.ChevronRight,
                                    contentDescription = null,
                                    tint = MaterialTheme.colorScheme.onSurfaceVariant,
                                    modifier = Modifier.size(16.dp)
                                )
                                Spacer(modifier = Modifier.width(4.dp))
                                BreadcrumbPill(
                                    label = crumb.label,
                                    selected = idx == subCrumbs.lastIndex,
                                    onClick = { viewModel.openDirectory(filesState.currentDriveId, crumb.path) }
                                )
                            }
                        }
                    }

                    // 紧凑单行工具栏：数量、只读/加密标识、相册/对比/排序/视图切换
                    Row(
                        modifier = Modifier
                            .fillMaxWidth()
                            .padding(start = 16.dp, end = 6.dp),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.SpaceBetween
                    ) {
                        Row(verticalAlignment = Alignment.CenterVertically) {
                            Text(
                                text = if (filesState.isSelectionMode) {
                                    "已选 ${filesState.selectedPaths.size} 项"
                                } else {
                                    "${filesState.entries.size} 项"
                                },
                                style = MaterialTheme.typography.labelMedium.merge(TabularNumberStyle),
                                color = MaterialTheme.colorScheme.onSurfaceVariant
                            )
                            if (filesState.readOnly) {
                                Spacer(modifier = Modifier.width(8.dp))
                                Surface(
                                    shape = RoundedCornerShape(6.dp),
                                    color = MaterialTheme.colorScheme.surfaceVariant
                                ) {
                                    Text(
                                        "只读",
                                        style = MaterialTheme.typography.labelSmall,
                                        modifier = Modifier.padding(horizontal = 6.dp, vertical = 2.dp)
                                    )
                                }
                            }
                            if (filesState.cryptEnabled) {
                                Spacer(modifier = Modifier.width(6.dp))
                                Icon(
                                    Icons.Outlined.Lock,
                                    contentDescription = "已启用加密",
                                    tint = MaterialTheme.colorScheme.secondary,
                                    modifier = Modifier.size(14.dp)
                                )
                            }
                        }
                        Row(verticalAlignment = Alignment.CenterVertically) {
                            if (filesState.isSelectionMode) {
                                IconButton(onClick = {
                                    if (filesState.selectedPaths.size == filesState.entries.size) {
                                        viewModel.clearSelection()
                                    } else {
                                        viewModel.selectAll()
                                    }
                                }) {
                                    Icon(Icons.Outlined.SelectAll, contentDescription = "全选")
                                }
                                IconButton(onClick = { viewModel.clearSelection() }) {
                                    Icon(Icons.Outlined.Close, contentDescription = "取消多选")
                                }
                            } else {
                                IconButton(onClick = {
                                    onOpenAlbum(filesState.currentDriveId, filesState.currentPath)
                                }) {
                                    Icon(Icons.Outlined.PhotoLibrary, contentDescription = "云端相册")
                                }
                                IconButton(onClick = {
                                    onOpenFolderDiff(filesState.currentDriveId, filesState.currentPath)
                                }) {
                                    Icon(Icons.AutoMirrored.Outlined.CompareArrows, contentDescription = "目录差异对比")
                                }
                                Box {
                                    IconButton(onClick = { showSortMenu = true }) {
                                        Icon(Icons.AutoMirrored.Outlined.Sort, contentDescription = "排序")
                                    }
                                    DropdownMenu(
                                        expanded = showSortMenu,
                                        onDismissRequest = { showSortMenu = false }
                                    ) {
                                        val options = listOf(
                                            Triple("name", "asc", "名称（A-Z）"),
                                            Triple("name", "desc", "名称（Z-A）"),
                                            Triple("mtime", "desc", "修改时间（最新）"),
                                            Triple("mtime", "asc", "修改时间（最早）"),
                                            Triple("size", "desc", "大小（从大到小）"),
                                            Triple("size", "asc", "大小（从小到大）")
                                        )
                                        options.forEach { (sBy, sOrd, label) ->
                                            val active = filesState.sortBy == sBy && filesState.sortOrder == sOrd
                                            DropdownMenuItem(
                                                text = {
                                                    Text(
                                                        label,
                                                        fontWeight = if (active) FontWeight.SemiBold else FontWeight.Normal
                                                    )
                                                },
                                                onClick = {
                                                    showSortMenu = false
                                                    viewModel.setSort(sBy, sOrd)
                                                }
                                            )
                                        }
                                    }
                                }
                                IconButton(onClick = { viewModel.toggleGridMode() }) {
                                    Icon(
                                        imageVector = if (filesState.isGridMode) {
                                            Icons.AutoMirrored.Outlined.ViewList
                                        } else {
                                            Icons.Outlined.GridView
                                        },
                                        contentDescription = if (filesState.isGridMode) "切换列表视图" else "切换网格视图"
                                    )
                                }
                            }
                        }
                    }

                    HorizontalDivider(color = MaterialTheme.colorScheme.outlineVariant)

                    val rollbackBanner = lastRenameBatch
                    if (rollbackBanner != null && rollbackBanner.first == filesState.currentDriveId) {
                        Surface(
                            shape = RoundedCornerShape(12.dp),
                            color = MaterialTheme.colorScheme.secondaryContainer,
                            modifier = Modifier
                                .fillMaxWidth()
                                .padding(horizontal = 16.dp, vertical = 6.dp)
                        ) {
                            Row(
                                modifier = Modifier
                                    .fillMaxWidth()
                                    .padding(horizontal = 12.dp, vertical = 6.dp),
                                verticalAlignment = Alignment.CenterVertically,
                                horizontalArrangement = Arrangement.SpaceBetween
                            ) {
                                Text(
                                    "已完成 ${rollbackBanner.third} 项批量重命名",
                                    style = MaterialTheme.typography.bodySmall,
                                    color = MaterialTheme.colorScheme.onSecondaryContainer,
                                    modifier = Modifier.weight(1f)
                                )
                                TextButton(
                                    enabled = !isRollingBackRename,
                                    onClick = {
                                        scope.launch {
                                            isRollingBackRename = true
                                            runCatching {
                                                apiClient.rollbackBatchRename(rollbackBanner.first, rollbackBanner.second)
                                            }.onSuccess { resp ->
                                                lastRenameBatch = null
                                                viewModel.refresh()
                                                viewModel.postFeedback("已回滚恢复 ${resp.restoredCount} 项文件名")
                                            }.onFailure { err ->
                                                viewModel.postFeedback(err.message ?: "回滚失败")
                                            }
                                            isRollingBackRename = false
                                        }
                                    }
                                ) {
                                    Text(if (isRollingBackRename) "回滚中..." else "撤销回滚")
                                }
                                IconButton(
                                    onClick = { lastRenameBatch = null },
                                    modifier = Modifier.size(28.dp)
                                ) {
                                    Icon(Icons.Outlined.Close, contentDescription = "关闭提示", modifier = Modifier.size(16.dp))
                                }
                            }
                        }
                    }

                    PullToRefreshBox(
                        isRefreshing = filesState.isRefreshing,
                        onRefresh = { viewModel.refresh() },
                        modifier = Modifier.weight(1f)
                    ) {
                        when {
                            filesState.isLoading && filesState.entries.isEmpty() -> {
                                RockPanLoadingView(message = "正在加载目录...")
                            }

                            filesState.errorMessage != null && filesState.entries.isEmpty() -> {
                                RockPanErrorView(
                                    title = "目录读取失败",
                                    message = filesState.errorMessage,
                                    onRetry = { viewModel.refresh() }
                                )
                            }

                            filesState.entries.isEmpty() -> {
                                RockPanEmptyView(
                                    title = "当前目录为空",
                                    subtitle = if (filesState.readOnly) {
                                        "此网盘处于只读状态"
                                    } else {
                                        "点击右下角「+」上传文件或新建文件夹"
                                    },
                                    icon = Icons.Outlined.FolderOpen
                                )
                            }

                            filesState.isGridMode -> {
                                FilesGridContent(
                                    driveId = filesState.currentDriveId,
                                    entries = filesState.entries,
                                    selectedPaths = filesState.selectedPaths,
                                    highlightedPath = filesState.highlightedPath,
                                    apiClient = apiClient,
                                    thumbnailCacheManager = thumbnailCacheManager,
                                    isFavorite = { viewModel.isFavorite(it) },
                                    onTap = { entry ->
                                        if (filesState.isSelectionMode) {
                                            viewModel.toggleSelection(entry.path)
                                        } else {
                                            handleOpenFile(entry)
                                        }
                                    },
                                    onLongPress = { entry ->
                                        haptics.performHapticFeedback(HapticFeedbackType.LongPress)
                                        viewModel.enterSelection(entry.path)
                                    },
                                    onMore = { entry -> viewModel.showActionSheet(entry) }
                                )
                            }

                            else -> {
                                FilesListContent(
                                    driveId = filesState.currentDriveId,
                                    entries = filesState.entries,
                                    selectedPaths = filesState.selectedPaths,
                                    highlightedPath = filesState.highlightedPath,
                                    openSwipePath = openSwipePath,
                                    isSelectionMode = filesState.isSelectionMode,
                                    apiClient = apiClient,
                                    thumbnailCacheManager = thumbnailCacheManager,
                                    isFavorite = { viewModel.isFavorite(it) },
                                    onOpenSwipeChange = { openSwipePath = it },
                                    onTap = { entry ->
                                        if (openSwipePath != null) {
                                            openSwipePath = null
                                            return@FilesListContent
                                        }
                                        if (filesState.isSelectionMode) {
                                            viewModel.toggleSelection(entry.path)
                                        } else {
                                            handleOpenFile(entry)
                                        }
                                    },
                                    onLongPress = { entry ->
                                        openSwipePath = null
                                        haptics.performHapticFeedback(HapticFeedbackType.LongPress)
                                        viewModel.enterSelection(entry.path)
                                    },
                                    onQuickDownload = { entry ->
                                        openSwipePath = null
                                        viewModel.downloadEntries(context, listOf(entry))
                                    },
                                    onMore = { entry ->
                                        openSwipePath = null
                                        viewModel.showActionSheet(entry)
                                    }
                                )
                            }
                        }
                    }
                }
            }

            // 右下角主 FAB：新建 / 上传
            val canMutate = filesState.currentDriveId != null && !filesState.readOnly && !filesState.isSelectionMode
            if (canMutate) {
                FloatingActionButton(
                    onClick = { showCreateSheet = true },
                    modifier = Modifier
                        .align(Alignment.BottomEnd)
                        .padding(16.dp)
                ) {
                    Icon(Icons.Outlined.Add, contentDescription = "上传或新建")
                }
            }

            // 多选底部浮动批量操作栏
            AnimatedVisibility(
                visible = filesState.isSelectionMode,
                enter = slideInVertically { it },
                exit = slideOutVertically { it },
                modifier = Modifier
                    .align(Alignment.BottomCenter)
                    .padding(horizontal = 12.dp, vertical = 12.dp)
            ) {
                val selectedItems = filesState.entries.filter { it.path in filesState.selectedPaths }
                Surface(
                    shape = RoundedCornerShape(24.dp),
                    color = MaterialTheme.colorScheme.surfaceContainerHigh,
                    tonalElevation = 6.dp,
                    shadowElevation = 6.dp
                ) {
                    Row(
                        modifier = Modifier
                            .fillMaxWidth()
                            .padding(horizontal = 8.dp, vertical = 6.dp),
                        horizontalArrangement = Arrangement.SpaceEvenly,
                        verticalAlignment = Alignment.CenterVertically
                    ) {
                        BatchActionItem(
                            icon = Icons.Outlined.DriveFileRenameOutline,
                            label = "重命名",
                            enabled = !filesState.readOnly && selectedItems.isNotEmpty() && currentDrive?.isUnionPool != true,
                            onClick = { showBatchRenameSheet = true }
                        )
                        BatchActionItem(
                            icon = Icons.AutoMirrored.Outlined.DriveFileMove,
                            label = "移动",
                            enabled = !filesState.readOnly,
                            onClick = {
                                viewModel.showFolderPicker(FolderPickerRequest(FolderPickerMode.MOVE, selectedItems))
                            }
                        )
                        BatchActionItem(
                            icon = Icons.Outlined.ContentCopy,
                            label = "复制",
                            enabled = true,
                            onClick = {
                                viewModel.showFolderPicker(FolderPickerRequest(FolderPickerMode.COPY, selectedItems))
                            }
                        )
                        BatchActionItem(
                            icon = Icons.Outlined.Download,
                            label = "下载",
                            enabled = selectedItems.any { !it.isDir },
                            onClick = { viewModel.downloadEntries(context, selectedItems) }
                        )
                        BatchActionItem(
                            icon = Icons.Outlined.DeleteOutline,
                            label = "删除",
                            enabled = !filesState.readOnly && filesState.allowDelete,
                            isDanger = true,
                            onClick = { viewModel.showDeleteDialog(selectedItems) }
                        )
                    }
                }
            }
        }
    }

    if (isExpandedWidth) {
        Row(modifier = modifier.fillMaxSize()) {
            DriveSidebarPane(
                drives = drives,
                activeDriveId = filesState.currentDriveId,
                onSelectDrive = { drive -> viewModel.openDirectory(drive.id, "/") },
                modifier = Modifier
                    .width(260.dp)
                    .fillMaxHeight()
            )
            VerticalDivider(color = MaterialTheme.colorScheme.outlineVariant)
            mainPane(Modifier.weight(1f))
        }
    } else {
        mainPane(modifier)
    }

    // 新建 / 上传操作单
    if (showCreateSheet) {
        ModalBottomSheet(onDismissRequest = { showCreateSheet = false }) {
            Column(modifier = Modifier.padding(bottom = 24.dp)) {
                Text(
                    "上传与新建",
                    style = MaterialTheme.typography.titleLarge,
                    modifier = Modifier.padding(horizontal = 20.dp, vertical = 8.dp)
                )
                ListItem(
                    headlineContent = { Text("上传本地文件") },
                    supportingContent = { Text("支持多选并流式直传至当前目录") },
                    leadingContent = { Icon(Icons.Outlined.UploadFile, contentDescription = null) },
                    modifier = Modifier.clickable {
                        showCreateSheet = false
                        uploadLauncher.launch(arrayOf("*/*"))
                    }
                )
                ListItem(
                    headlineContent = { Text("新建文件夹") },
                    leadingContent = { Icon(Icons.Outlined.CreateNewFolder, contentDescription = null) },
                    modifier = Modifier.clickable {
                        showCreateSheet = false
                        newEntryName = ""
                        showNewFolderDialog = true
                    }
                )
                ListItem(
                    headlineContent = { Text("新建空白文件") },
                    leadingContent = { Icon(Icons.AutoMirrored.Outlined.NoteAdd, contentDescription = null) },
                    modifier = Modifier.clickable {
                        showCreateSheet = false
                        newEntryName = ""
                        showNewFileDialog = true
                    }
                )
            }
        }
    }

    // 单项 ⋯ 底部操作单
    val actionEntry = filesState.actionEntry
    if (actionEntry != null) {
        EntryActionSheet(
            entry = actionEntry,
            isFavorite = viewModel.isFavorite(actionEntry),
            readOnly = filesState.readOnly,
            allowDelete = filesState.allowDelete,
            canPreview = !actionEntry.isDir &&
                filesState.currentDriveId != null &&
                isPreviewableFile(actionEntry.name, actionEntry.category),
            onDismiss = { viewModel.showActionSheet(null) },
            onPreview = {
                viewModel.showActionSheet(null)
                val driveId = filesState.currentDriveId
                if (driveId != null) {
                    viewModel.recordRecent(actionEntry)
                    onOpenPreview(driveId, actionEntry, filesState.entries)
                }
            },
            canOpenArchive = !actionEntry.isDir &&
                filesState.currentDriveId != null &&
                isSupportedCloudArchive(actionEntry.name),
            onOpenArchive = {
                viewModel.showActionSheet(null)
                val driveId = filesState.currentDriveId
                if (driveId != null) {
                    onOpenArchive(driveId, actionEntry)
                }
            },
            canDlnaCast = !actionEntry.isDir &&
                filesState.currentDriveId != null &&
                isDlnaCastableMedia(actionEntry.name, actionEntry.category),
            onDlnaCast = {
                viewModel.showActionSheet(null)
                val driveId = filesState.currentDriveId
                if (driveId != null) {
                    onDlnaCast(driveId, actionEntry)
                }
            },
            onOpenExternal = {
                viewModel.showActionSheet(null)
                viewModel.openExternal(context, actionEntry)
            },
            onDownload = {
                viewModel.showActionSheet(null)
                viewModel.downloadEntries(context, listOf(actionEntry))
            },
            canPinOffline = !actionEntry.isDir && !actionEntry.inCryptScope && filesState.currentDriveId != null,
            onPinOffline = {
                viewModel.showActionSheet(null)
                val driveId = filesState.currentDriveId
                if (driveId != null) {
                    onPinOfflineCache(driveId, actionEntry)
                }
            },
            onToggleFavorite = {
                viewModel.showActionSheet(null)
                viewModel.toggleFavorite(actionEntry)
            },
            onRename = {
                viewModel.showActionSheet(null)
                viewModel.showRenameDialog(actionEntry)
            },
            onMove = {
                viewModel.showActionSheet(null)
                viewModel.showFolderPicker(FolderPickerRequest(FolderPickerMode.MOVE, listOf(actionEntry)))
            },
            onCopy = {
                viewModel.showActionSheet(null)
                viewModel.showFolderPicker(FolderPickerRequest(FolderPickerMode.COPY, listOf(actionEntry)))
            },
            onShowStat = {
                viewModel.showActionSheet(null)
                viewModel.loadStat(actionEntry)
            },
            onDelete = {
                viewModel.showActionSheet(null)
                viewModel.showDeleteDialog(listOf(actionEntry))
            }
        )
    }

    // 新建文件夹对话框
    if (showNewFolderDialog) {
        NameInputDialog(
            title = "新建文件夹",
            label = "文件夹名称",
            value = newEntryName,
            confirmLabel = "创建",
            onValueChange = { newEntryName = it },
            onConfirm = {
                showNewFolderDialog = false
                viewModel.createFolder(newEntryName)
            },
            onDismiss = { showNewFolderDialog = false }
        )
    }

    // 新建空白文件对话框
    if (showNewFileDialog) {
        NameInputDialog(
            title = "新建空白文件",
            label = "文件名（例如 note.md）",
            value = newEntryName,
            confirmLabel = "创建",
            onValueChange = { newEntryName = it },
            onConfirm = {
                showNewFileDialog = false
                viewModel.createBlankFile(newEntryName)
            },
            onDismiss = { showNewFileDialog = false }
        )
    }

    // 重命名对话框
    val renameEntry = filesState.pendingRenameEntry
    if (renameEntry != null) {
        NameInputDialog(
            title = "重命名",
            label = "新名称",
            value = renameText,
            confirmLabel = "保存名称",
            onValueChange = { renameText = it },
            onConfirm = { viewModel.renameEntry(renameEntry, renameText) },
            onDismiss = { viewModel.showRenameDialog(null) }
        )
    }

    // 破坏性删除确认对话框（明确动词，禁止模糊“确定”）
    if (filesState.pendingDeleteEntries.isNotEmpty()) {
        val targets = filesState.pendingDeleteEntries
        val confirmVerb = when {
            targets.size > 1 -> "删除 ${targets.size} 项"
            targets.first().isDir -> "删除文件夹"
            else -> "删除文件"
        }
        val desc = if (targets.size == 1) {
            "即将删除「${targets.first().name}」，请确认操作。"
        } else {
            "即将删除选中的 ${targets.size} 个条目，请确认操作。"
        }
        AlertDialog(
            onDismissRequest = { viewModel.showDeleteDialog(emptyList()) },
            title = { Text(confirmVerb) },
            text = { Text(desc) },
            confirmButton = {
                TextButton(
                    onClick = { viewModel.deleteEntries(targets) },
                    enabled = !filesState.isBusyOp,
                    colors = ButtonDefaults.textButtonColors(contentColor = MaterialTheme.colorScheme.error)
                ) {
                    Text(confirmVerb)
                }
            },
            dismissButton = {
                Button(onClick = { viewModel.showDeleteDialog(emptyList()) }) {
                    Text("取消")
                }
            }
        )
    }

    // 移动 / 复制目标目录选择面板
    val pickerReq = filesState.folderPicker
    if (pickerReq != null) {
        val isMove = pickerReq.mode == FolderPickerMode.MOVE
        FolderPickerSheet(
            apiClient = apiClient,
            drives = drives,
            title = if (isMove) "移动到目标目录" else "复制到目标目录",
            confirmLabel = if (isMove) "移动到此处" else "复制到此处",
            initialDriveId = filesState.currentDriveId,
            initialPath = filesState.currentPath,
            isSubmitting = filesState.isBusyOp,
            onConfirm = { dstDrive, dstDir ->
                viewModel.moveOrCopyEntries(pickerReq.entries, dstDrive, dstDir, isMove = isMove)
            },
            onDismiss = { viewModel.showFolderPicker(null) }
        )
    }

    // 文件属性详情 Sheet
    if (filesState.statLoading || filesState.statResult != null) {
        EntryStatSheet(
            isLoading = filesState.statLoading,
            stat = filesState.statResult,
            onDismiss = { viewModel.dismissStatSheet() }
        )
    }

    // 批量重命名 Sheet (A3-05)
    val renameDriveId = filesState.currentDriveId
    if (showBatchRenameSheet && renameDriveId != null) {
        val selectedForRename = filesState.entries.filter { it.path in filesState.selectedPaths }
        val driveDisplayName = currentDrive?.name?.ifBlank { currentDrive.driverTitle } ?: "当前网盘"
        BatchRenameSheet(
            driveId = renameDriveId,
            driveName = driveDisplayName,
            selectedEntries = selectedForRename,
            apiClient = apiClient,
            onDismiss = { showBatchRenameSheet = false },
            onVaultLocked = {
                showBatchRenameSheet = false
                viewModel.postFeedback("保险箱已锁定，请先解锁")
            },
            onRenamed = { batchId, renamedCount ->
                showBatchRenameSheet = false
                viewModel.clearSelection()
                lastRenameBatch = Triple(renameDriveId, batchId, renamedCount)
                viewModel.refresh()
                viewModel.postFeedback("已完成 $renamedCount 项批量重命名，可随时撤销回滚")
            },
            onFeedback = { viewModel.postFeedback(it) }
        )
    }
}

@Composable
private fun DriveSidebarPane(
    drives: List<DriveEntityDto>,
    activeDriveId: String?,
    onSelectDrive: (DriveEntityDto) -> Unit,
    modifier: Modifier = Modifier
) {
    LazyColumn(
        modifier = modifier.background(MaterialTheme.colorScheme.surfaceContainerLow),
        contentPadding = PaddingValues(12.dp),
        verticalArrangement = Arrangement.spacedBy(6.dp)
    ) {
        item {
            Text(
                "网盘与合并池",
                style = MaterialTheme.typography.labelLarge,
                color = MaterialTheme.colorScheme.onSurfaceVariant,
                modifier = Modifier.padding(horizontal = 8.dp, vertical = 6.dp)
            )
        }
        items(drives, key = { it.id }) { drive ->
            val brand = resolveDriveBrand(drive.driver, drive.isUnionPool)
            val label = drive.name.ifBlank { drive.driverTitle.ifBlank { drive.driver } }
            val selected = drive.id == activeDriveId
            Surface(
                onClick = { onSelectDrive(drive) },
                shape = RoundedCornerShape(14.dp),
                color = if (selected) MaterialTheme.colorScheme.primaryContainer else Color.Transparent,
                modifier = Modifier.fillMaxWidth()
            ) {
                Row(
                    modifier = Modifier.padding(horizontal = 10.dp, vertical = 10.dp),
                    verticalAlignment = Alignment.CenterVertically
                ) {
                    Surface(
                        shape = RoundedCornerShape(8.dp),
                        color = brand.color.copy(alpha = 0.16f),
                        modifier = Modifier.size(30.dp)
                    ) {
                        Box(contentAlignment = Alignment.Center) {
                            Text(
                                brand.badge.take(1),
                                style = MaterialTheme.typography.labelMedium.copy(fontWeight = FontWeight.Bold),
                                color = brand.color
                            )
                        }
                    }
                    Spacer(modifier = Modifier.width(10.dp))
                    Text(
                        label,
                        style = MaterialTheme.typography.bodyMedium,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis
                    )
                }
            }
        }
    }
}

@Composable
private fun AllDrivesListView(
    drives: List<DriveEntityDto>,
    onSelectDrive: (DriveEntityDto) -> Unit,
    onOpenAddDrive: () -> Unit,
    modifier: Modifier = Modifier
) {
    if (drives.isEmpty()) {
        RockPanEmptyView(
            title = "暂无可浏览网盘",
            subtitle = "支持连接百度、天翼、移动、联通、谷歌、夸克、WebDAV 等 13 种网盘。",
            actionLabel = "添加云端网盘",
            onAction = onOpenAddDrive,
            modifier = modifier
        )
        return
    }
    LazyColumn(
        modifier = modifier.fillMaxSize(),
        contentPadding = PaddingValues(16.dp),
        verticalArrangement = Arrangement.spacedBy(10.dp)
    ) {
        item(key = "add_drive_header") {
            Row(
                modifier = Modifier
                    .fillMaxWidth()
                    .padding(bottom = 2.dp),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.SpaceBetween
            ) {
                Text(
                    text = "全部网盘（${drives.size}）",
                    style = MaterialTheme.typography.titleSmall,
                    color = MaterialTheme.colorScheme.onSurfaceVariant
                )
                TextButton(onClick = onOpenAddDrive) {
                    Icon(Icons.Outlined.Add, contentDescription = null, modifier = Modifier.size(18.dp))
                    Spacer(modifier = Modifier.width(4.dp))
                    Text("添加网盘")
                }
            }
        }
        items(drives, key = { it.id }) { drive ->
            val brand = resolveDriveBrand(drive.driver, drive.isUnionPool)
            val label = drive.name.ifBlank { drive.driverTitle.ifBlank { drive.driver } }
            val sub = buildList {
                add(if (drive.isUnionPool) "合并池" else if (drive.mounted) "已挂载" else "未挂载")
                if (drive.readOnly) add("只读")
                if (drive.quota.total > 0L) {
                    add("${formatByteSize(drive.quota.used)} / ${formatByteSize(drive.quota.total)}")
                }
            }.joinToString(" · ")
            RockPanSurfaceCard(
                onClick = { onSelectDrive(drive) },
                shape = MaterialTheme.shapes.large,
                modifier = Modifier.fillMaxWidth()
            ) {
                Row(
                    modifier = Modifier.padding(14.dp),
                    verticalAlignment = Alignment.CenterVertically
                ) {
                    Surface(
                        shape = MaterialTheme.shapes.small,
                        color = brand.color.copy(alpha = 0.12f),
                        modifier = Modifier.size(42.dp)
                    ) {
                        Box(contentAlignment = Alignment.Center) {
                            Text(
                                brand.badge,
                                style = MaterialTheme.typography.labelLarge.copy(fontWeight = FontWeight.Bold),
                                color = brand.color
                            )
                        }
                    }
                    Spacer(modifier = Modifier.width(12.dp))
                    Column(modifier = Modifier.weight(1f)) {
                        Text(label, style = MaterialTheme.typography.titleMedium, maxLines = 1, overflow = TextOverflow.Ellipsis)
                        Spacer(modifier = Modifier.height(2.dp))
                        Text(
                            sub,
                            style = MaterialTheme.typography.bodySmall.merge(TabularNumberStyle),
                            color = MaterialTheme.colorScheme.onSurfaceVariant,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis
                        )
                    }
                    Icon(
                        Icons.Outlined.ChevronRight,
                        contentDescription = null,
                        tint = MaterialTheme.colorScheme.onSurfaceVariant
                    )
                }
            }
        }
    }
}

@OptIn(ExperimentalFoundationApi::class)
@Composable
private fun FilesListContent(
    driveId: String,
    entries: List<DriveFileEntryDto>,
    selectedPaths: Set<String>,
    highlightedPath: String?,
    openSwipePath: String?,
    isSelectionMode: Boolean,
    apiClient: RockPanApiClient,
    thumbnailCacheManager: ThumbnailCacheManager,
    isFavorite: (DriveFileEntryDto) -> Boolean,
    onOpenSwipeChange: (String?) -> Unit,
    onTap: (DriveFileEntryDto) -> Unit,
    onLongPress: (DriveFileEntryDto) -> Unit,
    onQuickDownload: (DriveFileEntryDto) -> Unit,
    onMore: (DriveFileEntryDto) -> Unit
) {
    val density = LocalDensity.current
    val revealWidthPx = with(density) { 128.dp.toPx() }
    val edgeGuardPx = with(density) { 28.dp.toPx() }

    LazyColumn(
        modifier = Modifier.fillMaxSize(),
        contentPadding = PaddingValues(bottom = 96.dp)
    ) {
        items(entries, key = { it.path }) { entry ->
            val selected = entry.path in selectedPaths
            val highlighted = entry.path == highlightedPath
            val isRevealed = openSwipePath == entry.path && !isSelectionMode
            var dragOffsetPx by remember(entry.path) { mutableFloatStateOf(0f) }
            val animatedOffset by animateFloatAsState(
                targetValue = if (isRevealed) -revealWidthPx else dragOffsetPx,
                label = "row_swipe"
            )

            Box(
                modifier = Modifier
                    .fillMaxWidth()
                    .background(MaterialTheme.colorScheme.surfaceVariant)
            ) {
                if (!isSelectionMode) {
                    Row(
                        modifier = Modifier
                            .align(Alignment.CenterEnd)
                            .padding(horizontal = 8.dp),
                        horizontalArrangement = Arrangement.spacedBy(6.dp),
                        verticalAlignment = Alignment.CenterVertically
                    ) {
                        if (!entry.isDir) {
                            Surface(
                                onClick = { onQuickDownload(entry) },
                                shape = RoundedCornerShape(10.dp),
                                color = MaterialTheme.colorScheme.primary
                            ) {
                                Text(
                                    "下载",
                                    style = MaterialTheme.typography.labelMedium,
                                    color = MaterialTheme.colorScheme.onPrimary,
                                    modifier = Modifier.padding(horizontal = 12.dp, vertical = 10.dp)
                                )
                            }
                        }
                        Surface(
                            onClick = { onMore(entry) },
                            shape = RoundedCornerShape(10.dp),
                            color = MaterialTheme.colorScheme.secondary
                        ) {
                            Text(
                                "更多",
                                style = MaterialTheme.typography.labelMedium,
                                color = MaterialTheme.colorScheme.onSecondary,
                                modifier = Modifier.padding(horizontal = 12.dp, vertical = 10.dp)
                            )
                        }
                    }
                }

                val rowBg = when {
                    selected -> MaterialTheme.colorScheme.primaryContainer.copy(alpha = 0.55f)
                    highlighted -> MaterialTheme.colorScheme.secondaryContainer.copy(alpha = 0.55f)
                    else -> MaterialTheme.colorScheme.background
                }

                var dragAllowed = false
                Row(
                    modifier = Modifier
                        .offset { IntOffset(animatedOffset.roundToInt(), 0) }
                        .fillMaxWidth()
                        .background(rowBg)
                        .pointerInput(entry.path, isSelectionMode) {
                            if (isSelectionMode) return@pointerInput
                            detectHorizontalDragGestures(
                                onDragStart = { startOffset ->
                                    // 避让屏幕左右系统边缘返回手势热区
                                    dragAllowed = startOffset.x > edgeGuardPx &&
                                        startOffset.x < size.width - edgeGuardPx
                                },
                                onHorizontalDrag = { _, dragAmount ->
                                    if (!dragAllowed) return@detectHorizontalDragGestures
                                    val base = if (openSwipePath == entry.path) -revealWidthPx else dragOffsetPx
                                    dragOffsetPx = (base + dragAmount).coerceIn(-revealWidthPx, 0f)
                                },
                                onDragEnd = {
                                    if (!dragAllowed) return@detectHorizontalDragGestures
                                    if (dragOffsetPx < -revealWidthPx * 0.42f) {
                                        onOpenSwipeChange(entry.path)
                                    } else if (openSwipePath == entry.path) {
                                        onOpenSwipeChange(null)
                                    }
                                    dragOffsetPx = 0f
                                },
                                onDragCancel = { dragOffsetPx = 0f }
                            )
                        }
                        .combinedClickable(
                            onClick = { onTap(entry) },
                            onLongClick = { onLongPress(entry) }
                        )
                        .padding(start = 16.dp, end = 6.dp, top = 10.dp, bottom = 10.dp),
                    verticalAlignment = Alignment.CenterVertically
                ) {
                    EntryThumbnailOrIcon(
                        driveId = driveId,
                        entry = entry,
                        apiClient = apiClient,
                        thumbnailCacheManager = thumbnailCacheManager,
                        sizeDp = 44
                    )
                    Spacer(modifier = Modifier.width(12.dp))
                    Column(modifier = Modifier.weight(1f)) {
                        Row(verticalAlignment = Alignment.CenterVertically) {
                            Text(
                                text = formatMiddleEllipsis(entry.name, 30),
                                style = MaterialTheme.typography.bodyLarge,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                                modifier = Modifier.weight(1f, fill = false)
                            )
                            if (isFavorite(entry)) {
                                Spacer(modifier = Modifier.width(4.dp))
                                Icon(
                                    Icons.Filled.Star,
                                    contentDescription = "已收藏",
                                    tint = MaterialTheme.colorScheme.primary,
                                    modifier = Modifier.size(14.dp)
                                )
                            }
                            if (entry.inCryptScope) {
                                Spacer(modifier = Modifier.width(4.dp))
                                Icon(
                                    Icons.Outlined.Lock,
                                    contentDescription = "加密区",
                                    tint = MaterialTheme.colorScheme.secondary,
                                    modifier = Modifier.size(13.dp)
                                )
                            }
                        }
                        Spacer(modifier = Modifier.height(2.dp))
                        val meta = buildList {
                            if (!entry.isDir) add(formatByteSize(entry.size))
                            val t = formatRelativeTime(entry.modTime)
                            if (t.isNotBlank()) add(t)
                        }.joinToString(" · ")
                        Text(
                            text = meta.ifBlank { if (entry.isDir) "文件夹" else "" },
                            style = MaterialTheme.typography.labelMedium.merge(TabularNumberStyle),
                            color = MaterialTheme.colorScheme.onSurfaceVariant,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis
                        )
                    }
                    if (isSelectionMode) {
                        Icon(
                            imageVector = if (selected) Icons.Filled.CheckCircle else Icons.Outlined.RadioButtonUnchecked,
                            contentDescription = if (selected) "已选中" else "未选中",
                            tint = if (selected) MaterialTheme.colorScheme.primary else MaterialTheme.colorScheme.onSurfaceVariant,
                            modifier = Modifier.padding(end = 10.dp)
                        )
                    } else {
                        IconButton(onClick = { onMore(entry) }) {
                            Icon(Icons.Outlined.MoreVert, contentDescription = "更多操作")
                        }
                    }
                }
            }
            HorizontalDivider(
                modifier = Modifier.padding(start = 72.dp, end = 16.dp),
                color = MaterialTheme.colorScheme.outlineVariant
            )
        }
    }
}

@OptIn(ExperimentalFoundationApi::class)
@Composable
private fun FilesGridContent(
    driveId: String,
    entries: List<DriveFileEntryDto>,
    selectedPaths: Set<String>,
    highlightedPath: String?,
    apiClient: RockPanApiClient,
    thumbnailCacheManager: ThumbnailCacheManager,
    isFavorite: (DriveFileEntryDto) -> Boolean,
    onTap: (DriveFileEntryDto) -> Unit,
    onLongPress: (DriveFileEntryDto) -> Unit,
    onMore: (DriveFileEntryDto) -> Unit
) {
    LazyVerticalGrid(
        columns = GridCells.Adaptive(minSize = 112.dp),
        contentPadding = PaddingValues(start = 16.dp, end = 16.dp, top = 12.dp, bottom = 96.dp),
        horizontalArrangement = Arrangement.spacedBy(10.dp),
        verticalArrangement = Arrangement.spacedBy(12.dp),
        modifier = Modifier.fillMaxSize()
    ) {
        items(entries, key = { it.path }) { entry ->
            val selected = entry.path in selectedPaths
            val highlighted = entry.path == highlightedPath
            val semantic = MaterialTheme.semanticColors
            val (iconTint, iconBg) = resolveCategoryColors(semantic, entry.category, entry.isDir, entry.name)
            val isVideo = !entry.isDir && entry.category == "video"
            val isImage = !entry.isDir && entry.category == "image"
            Card(
                shape = MaterialTheme.shapes.medium,
                colors = CardDefaults.cardColors(
                    containerColor = if (selected) {
                        MaterialTheme.colorScheme.primaryContainer.copy(alpha = 0.45f)
                    } else {
                        MaterialTheme.colorScheme.surface
                    }
                ),
                border = BorderStroke(
                    width = if (selected || highlighted) 2.dp else 1.dp,
                    color = when {
                        selected -> MaterialTheme.colorScheme.primary
                        highlighted -> MaterialTheme.colorScheme.secondary
                        else -> MaterialTheme.colorScheme.outlineVariant
                    }
                ),
                elevation = CardDefaults.cardElevation(defaultElevation = 0.dp),
                modifier = Modifier
                    .fillMaxWidth()
                    .combinedClickable(
                        onClick = { onTap(entry) },
                        onLongClick = { onLongPress(entry) }
                    )
            ) {
                Column {
                    Box(
                        modifier = Modifier
                            .fillMaxWidth()
                            .aspectRatio(1f)
                            .clip(RoundedCornerShape(topStart = 16.dp, topEnd = 16.dp))
                            .background(if (isVideo) MaterialTheme.semanticColors.mediaPlaceholderBg else iconBg.copy(alpha = 0.52f)),
                        contentAlignment = Alignment.Center
                    ) {
                        when {
                            isImage -> {
                                val thumbUrl = remember(driveId, entry.path) {
                                    apiClient.buildThumbnailUrl(driveId, entry.path, widthPx = 360)
                                }
                                val loader = remember(entry.inCryptScope) {
                                    thumbnailCacheManager.imageLoaderFor(isCryptScope = entry.inCryptScope)
                                }
                                AsyncImage(
                                    model = thumbUrl,
                                    imageLoader = loader,
                                    contentDescription = entry.name,
                                    contentScale = ContentScale.Crop,
                                    modifier = Modifier.fillMaxSize()
                                )
                            }

                            isVideo -> {
                                // 暗色胶片占位底：缩略图加载失败、无封面或加密目录（D-020）时优雅兜底
                                Box(
                                    modifier = Modifier
                                        .fillMaxSize()
                                        .background(
                                            Brush.linearGradient(
                                                listOf(
                                                    MaterialTheme.semanticColors.mediaPlaceholderGradientStart,
                                                    MaterialTheme.semanticColors.mediaPlaceholderGradientEnd
                                                )
                                            )
                                        ),
                                    contentAlignment = Alignment.Center
                                ) {
                                    Surface(
                                        shape = CircleShape,
                                        color = Color.White.copy(alpha = 0.16f),
                                        modifier = Modifier.size(40.dp)
                                    ) {
                                        Box(contentAlignment = Alignment.Center) {
                                            Icon(
                                                imageVector = Icons.Filled.PlayArrow,
                                                contentDescription = null,
                                                tint = Color.White,
                                                modifier = Modifier.size(24.dp)
                                            )
                                        }
                                    }
                                }
                                // 非加密目录接入 Coil 3 thumbs_plain 视频封面代理（严格遵循 D-020）
                                if (!entry.inCryptScope) {
                                    val videoThumbUrl = remember(driveId, entry.path) {
                                        apiClient.buildThumbnailUrl(driveId, entry.path, widthPx = 360)
                                    }
                                    val plainLoader = remember {
                                        thumbnailCacheManager.imageLoaderFor(isCryptScope = false)
                                    }
                                    AsyncImage(
                                        model = videoThumbUrl,
                                        imageLoader = plainLoader,
                                        contentDescription = entry.name,
                                        contentScale = ContentScale.Crop,
                                        modifier = Modifier.fillMaxSize()
                                    )
                                }
                                // 右下角格式徽标（如 MKV / MP4）
                                val formatBadge = extractVideoFormatBadge(entry.name)
                                Surface(
                                    shape = MaterialTheme.shapes.extraSmall,
                                    color = Color.Black.copy(alpha = 0.68f),
                                    modifier = Modifier
                                        .align(Alignment.BottomEnd)
                                        .padding(6.dp)
                                ) {
                                    Text(
                                        text = formatBadge,
                                        style = MaterialTheme.typography.labelSmall.copy(fontWeight = FontWeight.SemiBold),
                                        color = Color.White,
                                        modifier = Modifier.padding(horizontal = 6.dp, vertical = 2.dp)
                                    )
                                }
                            }

                            else -> {
                                Icon(
                                    imageVector = resolveCategoryIcon(entry.category, entry.isDir, entry.name),
                                    contentDescription = null,
                                    tint = iconTint,
                                    modifier = Modifier.size(38.dp)
                                )
                            }
                        }
                        if (selected) {
                            Icon(
                                Icons.Filled.CheckCircle,
                                contentDescription = "已选中",
                                tint = MaterialTheme.colorScheme.primary,
                                modifier = Modifier
                                    .align(Alignment.TopStart)
                                    .padding(6.dp)
                                    .background(MaterialTheme.colorScheme.surface, CircleShape)
                            )
                        }
                        IconButton(
                            onClick = { onMore(entry) },
                            modifier = Modifier
                                .align(Alignment.TopEnd)
                                .size(36.dp)
                        ) {
                            Icon(
                                Icons.Outlined.MoreVert,
                                contentDescription = "更多操作",
                                tint = if (isVideo) Color.White else MaterialTheme.colorScheme.onSurface,
                                modifier = Modifier
                                    .size(18.dp)
                                    .background(
                                        if (isVideo) Color.Black.copy(alpha = 0.45f) else MaterialTheme.colorScheme.surface.copy(alpha = 0.78f),
                                        CircleShape
                                    )
                            )
                        }
                        if (isFavorite(entry) || entry.inCryptScope) {
                            Row(
                                modifier = Modifier
                                    .align(Alignment.BottomStart)
                                    .padding(6.dp),
                                horizontalArrangement = Arrangement.spacedBy(4.dp)
                            ) {
                                if (isFavorite(entry)) {
                                    Icon(
                                        Icons.Filled.Star,
                                        contentDescription = "已收藏",
                                        tint = if (isVideo) MaterialTheme.semanticColors.mediaAccentWarm else MaterialTheme.colorScheme.primary,
                                        modifier = Modifier.size(14.dp)
                                    )
                                }
                                if (entry.inCryptScope) {
                                    Icon(
                                        Icons.Outlined.Lock,
                                        contentDescription = "加密区",
                                        tint = if (isVideo) MaterialTheme.semanticColors.mediaAccentWarm else MaterialTheme.colorScheme.secondary,
                                        modifier = Modifier.size(14.dp)
                                    )
                                }
                            }
                        }
                    }
                    Text(
                        text = formatMiddleEllipsis(entry.name, 18),
                        style = MaterialTheme.typography.labelMedium,
                        maxLines = 2,
                        overflow = TextOverflow.Ellipsis,
                        modifier = Modifier.padding(horizontal = 8.dp, vertical = 6.dp)
                    )
                }
            }
        }
    }
}

private fun extractVideoFormatBadge(name: String): String {
    val ext = name.substringAfterLast('.', "").trim().uppercase()
    return if (ext.isNotEmpty() && ext.length <= 5) ext else "VIDEO"
}

@Composable
private fun EntryThumbnailOrIcon(
    driveId: String,
    entry: DriveFileEntryDto,
    apiClient: RockPanApiClient,
    thumbnailCacheManager: ThumbnailCacheManager,
    sizeDp: Int
) {
    val semantic = MaterialTheme.semanticColors
    val (iconTint, iconBg) = resolveCategoryColors(semantic, entry.category, entry.isDir, entry.name)
    Surface(
        shape = MaterialTheme.shapes.small,
        color = if (!entry.isDir && entry.category == "image") MaterialTheme.colorScheme.surfaceContainerHigh else iconBg,
        modifier = Modifier.size(sizeDp.dp)
    ) {
        if (!entry.isDir && entry.category == "image") {
            val thumbUrl = remember(driveId, entry.path) {
                apiClient.buildThumbnailUrl(driveId, entry.path, widthPx = 160)
            }
            val loader = remember(entry.inCryptScope) {
                thumbnailCacheManager.imageLoaderFor(isCryptScope = entry.inCryptScope)
            }
            AsyncImage(
                model = thumbUrl,
                imageLoader = loader,
                contentDescription = entry.name,
                contentScale = ContentScale.Crop,
                modifier = Modifier.fillMaxSize()
            )
        } else {
            Box(contentAlignment = Alignment.Center) {
                Icon(
                    imageVector = resolveCategoryIcon(entry.category, entry.isDir, entry.name),
                    contentDescription = null,
                    tint = iconTint,
                    modifier = Modifier.size(22.dp)
                )
            }
        }
    }
}

@Composable
private fun BreadcrumbPill(
    label: String,
    selected: Boolean,
    onClick: () -> Unit
) {
    Surface(
        onClick = onClick,
        shape = RoundedCornerShape(8.dp),
        color = if (selected) MaterialTheme.colorScheme.secondaryContainer else Color.Transparent
    ) {
        Text(
            text = label,
            style = MaterialTheme.typography.labelLarge,
            color = if (selected) MaterialTheme.colorScheme.onSecondaryContainer else MaterialTheme.colorScheme.onSurfaceVariant,
            maxLines = 1,
            overflow = TextOverflow.Ellipsis,
            modifier = Modifier.padding(horizontal = 8.dp, vertical = 5.dp)
        )
    }
}

@Composable
private fun BatchActionItem(
    icon: androidx.compose.ui.graphics.vector.ImageVector,
    label: String,
    enabled: Boolean,
    isDanger: Boolean = false,
    onClick: () -> Unit
) {
    val tint = when {
        !enabled -> MaterialTheme.colorScheme.onSurfaceVariant.copy(alpha = 0.4f)
        isDanger -> MaterialTheme.colorScheme.error
        else -> MaterialTheme.colorScheme.onSurface
    }
    Column(
        horizontalAlignment = Alignment.CenterHorizontally,
        modifier = Modifier
            .clip(RoundedCornerShape(12.dp))
            .clickable(enabled = enabled, onClick = onClick)
            .padding(horizontal = 12.dp, vertical = 6.dp)
    ) {
        Icon(icon, contentDescription = label, tint = tint, modifier = Modifier.size(22.dp))
        Spacer(modifier = Modifier.height(2.dp))
        Text(label, style = MaterialTheme.typography.labelSmall, color = tint)
    }
}

private data class QuickSheetAction(
    val label: String,
    val icon: ImageVector,
    val tint: Color,
    val containerColor: Color,
    val enabled: Boolean = true,
    val onClick: () -> Unit
)

@OptIn(ExperimentalMaterial3Api::class)
@Composable
private fun EntryActionSheet(
    entry: DriveFileEntryDto,
    isFavorite: Boolean,
    readOnly: Boolean,
    allowDelete: Boolean,
    canPreview: Boolean,
    onDismiss: () -> Unit,
    onPreview: () -> Unit,
    canOpenArchive: Boolean,
    onOpenArchive: () -> Unit,
    canDlnaCast: Boolean,
    onDlnaCast: () -> Unit,
    onOpenExternal: () -> Unit,
    onDownload: () -> Unit,
    canPinOffline: Boolean,
    onPinOffline: () -> Unit,
    onToggleFavorite: () -> Unit,
    onRename: () -> Unit,
    onMove: () -> Unit,
    onCopy: () -> Unit,
    onShowStat: () -> Unit,
    onDelete: () -> Unit
) {
    val semantic = MaterialTheme.semanticColors
    val (entryTint, entryBg) = resolveCategoryColors(semantic, entry.category, entry.isDir, entry.name)
    val canDeleteNow = !readOnly && allowDelete
    val usePinInQuickGrid = !entry.isDir && canPinOffline

    val quickActions = if (!entry.isDir) {
        listOf(
            when {
                canPreview -> QuickSheetAction(
                    label = "预览/播放",
                    icon = Icons.Outlined.Visibility,
                    tint = MaterialTheme.colorScheme.primary,
                    containerColor = MaterialTheme.colorScheme.primaryContainer,
                    onClick = onPreview
                )
                canOpenArchive -> QuickSheetAction(
                    label = "浏览压缩包",
                    icon = Icons.Outlined.FolderZip,
                    tint = semantic.archive,
                    containerColor = semantic.archiveContainer,
                    onClick = onOpenArchive
                )
                else -> QuickSheetAction(
                    label = "外部打开",
                    icon = Icons.AutoMirrored.Outlined.OpenInNew,
                    tint = MaterialTheme.colorScheme.primary,
                    containerColor = MaterialTheme.colorScheme.primaryContainer,
                    onClick = onOpenExternal
                )
            },
            QuickSheetAction(
                label = "下载",
                icon = Icons.Outlined.Download,
                tint = semantic.success,
                containerColor = semantic.successContainer,
                onClick = onDownload
            ),
            if (usePinInQuickGrid) {
                QuickSheetAction(
                    label = "离线缓存",
                    icon = Icons.Outlined.OfflinePin,
                    tint = semantic.info,
                    containerColor = semantic.infoContainer,
                    onClick = onPinOffline
                )
            } else {
                QuickSheetAction(
                    label = if (isFavorite) "取消收藏" else "收藏",
                    icon = if (isFavorite) Icons.Filled.Star else Icons.Outlined.StarBorder,
                    tint = semantic.folder,
                    containerColor = semantic.folderContainer,
                    onClick = onToggleFavorite
                )
            },
            QuickSheetAction(
                label = "删除",
                icon = Icons.Outlined.DeleteOutline,
                tint = if (canDeleteNow) MaterialTheme.colorScheme.error else MaterialTheme.colorScheme.onSurfaceVariant,
                containerColor = if (canDeleteNow) MaterialTheme.colorScheme.errorContainer else MaterialTheme.colorScheme.surfaceContainerHigh,
                enabled = canDeleteNow,
                onClick = onDelete
            )
        )
    } else {
        listOf(
            QuickSheetAction(
                label = if (isFavorite) "取消收藏" else "收藏",
                icon = if (isFavorite) Icons.Filled.Star else Icons.Outlined.StarBorder,
                tint = semantic.folder,
                containerColor = semantic.folderContainer,
                onClick = onToggleFavorite
            ),
            QuickSheetAction(
                label = "重命名",
                icon = Icons.Outlined.DriveFileRenameOutline,
                tint = semantic.info,
                containerColor = semantic.infoContainer,
                enabled = !readOnly,
                onClick = onRename
            ),
            QuickSheetAction(
                label = "移动",
                icon = Icons.AutoMirrored.Outlined.DriveFileMove,
                tint = semantic.video,
                containerColor = semantic.videoContainer,
                enabled = !readOnly,
                onClick = onMove
            ),
            QuickSheetAction(
                label = "删除",
                icon = Icons.Outlined.DeleteOutline,
                tint = if (canDeleteNow) MaterialTheme.colorScheme.error else MaterialTheme.colorScheme.onSurfaceVariant,
                containerColor = if (canDeleteNow) MaterialTheme.colorScheme.errorContainer else MaterialTheme.colorScheme.surfaceContainerHigh,
                enabled = canDeleteNow,
                onClick = onDelete
            )
        )
    }

    ModalBottomSheet(onDismissRequest = onDismiss) {
        Column(modifier = Modifier.padding(bottom = 24.dp)) {
            Row(
                modifier = Modifier
                    .fillMaxWidth()
                    .padding(horizontal = 20.dp, vertical = 6.dp),
                verticalAlignment = Alignment.CenterVertically
            ) {
                SemanticIconBadge(
                    icon = resolveCategoryIcon(entry.category, entry.isDir, entry.name),
                    tint = entryTint,
                    containerColor = entryBg,
                    sizeDp = 40,
                    iconSizeDp = 22
                )
                Spacer(modifier = Modifier.width(12.dp))
                Column(modifier = Modifier.weight(1f)) {
                    Text(
                        formatMiddleEllipsis(entry.name, 30),
                        style = MaterialTheme.typography.titleMedium,
                        maxLines = 2
                    )
                    val sub = buildList {
                        add(if (entry.isDir) "文件夹" else formatByteSize(entry.size))
                        val t = formatRelativeTime(entry.modTime)
                        if (t.isNotBlank()) add(t)
                    }.joinToString(" · ")
                    Text(
                        sub,
                        style = MaterialTheme.typography.bodySmall.merge(TabularNumberStyle),
                        color = MaterialTheme.colorScheme.onSurfaceVariant
                    )
                }
            }

            // 顶部 4 格高频快捷宫格
            Row(
                modifier = Modifier
                    .fillMaxWidth()
                    .padding(horizontal = 16.dp, vertical = 12.dp),
                horizontalArrangement = Arrangement.spacedBy(8.dp)
            ) {
                quickActions.forEach { qa ->
                    Surface(
                        onClick = qa.onClick,
                        enabled = qa.enabled,
                        shape = MaterialTheme.shapes.medium,
                        color = qa.containerColor.copy(alpha = if (qa.enabled) 0.72f else 0.45f),
                        modifier = Modifier
                            .weight(1f)
                            .heightIn(min = 68.dp)
                    ) {
                        Column(
                            modifier = Modifier
                                .fillMaxWidth()
                                .padding(horizontal = 4.dp, vertical = 10.dp),
                            horizontalAlignment = Alignment.CenterHorizontally,
                            verticalArrangement = Arrangement.Center
                        ) {
                            Icon(
                                imageVector = qa.icon,
                                contentDescription = qa.label,
                                tint = qa.tint.copy(alpha = if (qa.enabled) 1f else 0.45f),
                                modifier = Modifier.size(22.dp)
                            )
                            Spacer(modifier = Modifier.height(5.dp))
                            Text(
                                text = qa.label,
                                style = MaterialTheme.typography.labelSmall,
                                color = if (qa.enabled) MaterialTheme.colorScheme.onSurface else MaterialTheme.colorScheme.onSurfaceVariant.copy(alpha = 0.5f),
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis
                            )
                        }
                    }
                }
            }

            HorizontalDivider(color = MaterialTheme.colorScheme.outlineVariant)

            // 分组 1：打开与流转
            if (!entry.isDir) {
                if (canOpenArchive && canPreview) {
                    ListItem(
                        headlineContent = { Text("在线浏览压缩包") },
                        leadingContent = { Icon(Icons.Outlined.FolderZip, contentDescription = null) },
                        modifier = Modifier.clickable(onClick = onOpenArchive)
                    )
                }
                if (canDlnaCast) {
                    ListItem(
                        headlineContent = { Text("DLNA 局域网投屏") },
                        leadingContent = { Icon(Icons.Outlined.Cast, contentDescription = null) },
                        modifier = Modifier.clickable(onClick = onDlnaCast)
                    )
                }
                if (canPreview || canOpenArchive) {
                    ListItem(
                        headlineContent = { Text("用外部应用打开") },
                        leadingContent = { Icon(Icons.AutoMirrored.Outlined.OpenInNew, contentDescription = null) },
                        modifier = Modifier.clickable(onClick = onOpenExternal)
                    )
                }
                if (usePinInQuickGrid) {
                    ListItem(
                        headlineContent = { Text(if (isFavorite) "取消收藏" else "加入收藏") },
                        leadingContent = {
                            Icon(
                                if (isFavorite) Icons.Filled.Star else Icons.Outlined.StarBorder,
                                contentDescription = null
                            )
                        },
                        modifier = Modifier.clickable(onClick = onToggleFavorite)
                    )
                }
                HorizontalDivider(
                    modifier = Modifier.padding(horizontal = 16.dp),
                    color = MaterialTheme.colorScheme.outlineVariant
                )
            }

            // 分组 2：文件管理与属性
            if (!entry.isDir && !readOnly) {
                ListItem(
                    headlineContent = { Text("重命名") },
                    leadingContent = { Icon(Icons.Outlined.DriveFileRenameOutline, contentDescription = null) },
                    modifier = Modifier.clickable(onClick = onRename)
                )
                ListItem(
                    headlineContent = { Text("移动到...") },
                    leadingContent = { Icon(Icons.AutoMirrored.Outlined.DriveFileMove, contentDescription = null) },
                    modifier = Modifier.clickable(onClick = onMove)
                )
            }
            ListItem(
                headlineContent = { Text("复制到...") },
                leadingContent = { Icon(Icons.Outlined.ContentCopy, contentDescription = null) },
                modifier = Modifier.clickable(onClick = onCopy)
            )
            ListItem(
                headlineContent = { Text("属性详情") },
                leadingContent = { Icon(Icons.Outlined.Info, contentDescription = null) },
                modifier = Modifier.clickable(onClick = onShowStat)
            )
            if (!readOnly && !allowDelete) {
                Text(
                    text = "删除功能受保护：如需删除请在「高级工具箱 → 代理与网盘高级设置」开启",
                    style = MaterialTheme.typography.bodySmall,
                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                    modifier = Modifier.padding(horizontal = 20.dp, vertical = 6.dp)
                )
            }
        }
    }
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
private fun EntryStatSheet(
    isLoading: Boolean,
    stat: DriveEntryStatDto?,
    onDismiss: () -> Unit
) {
    ModalBottomSheet(onDismissRequest = onDismiss) {
        Column(
            modifier = Modifier
                .fillMaxWidth()
                .padding(horizontal = 20.dp)
                .padding(bottom = 28.dp),
            verticalArrangement = Arrangement.spacedBy(10.dp)
        ) {
            Text("属性详情", style = MaterialTheme.typography.titleLarge)
            if (isLoading) {
                Box(
                    modifier = Modifier
                        .fillMaxWidth()
                        .padding(vertical = 28.dp),
                    contentAlignment = Alignment.Center
                ) {
                    CircularProgressIndicator(strokeWidth = 2.5.dp)
                }
            } else if (stat != null) {
                StatLine("名称", stat.name)
                StatLine("所在网盘", stat.driveName)
                StatLine("路径", stat.path)
                StatLine("大小", formatByteSize(if (stat.isDir && stat.deepComputed) stat.totalSize else stat.size))
                val modText = formatRelativeTime(stat.modTime)
                if (modText.isNotBlank()) StatLine("修改时间", modText)
                if (stat.isDir && stat.deepComputed) {
                    StatLine("包含项目", "${stat.fileCount} 个文件 · ${stat.folderCount} 个文件夹")
                }
                if (stat.hash.isNotBlank()) StatLine("校验哈希", formatMiddleEllipsis(stat.hash, 24))
                StatLine("加密区", if (stat.inCryptScope) "是" else "否")
                Spacer(modifier = Modifier.height(6.dp))
                OutlinedButton(onClick = onDismiss, modifier = Modifier.fillMaxWidth()) {
                    Text("关闭")
                }
            }
        }
    }
}

@Composable
private fun StatLine(label: String, value: String) {
    Row(modifier = Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween) {
        Text(
            label,
            style = MaterialTheme.typography.bodyMedium,
            color = MaterialTheme.colorScheme.onSurfaceVariant
        )
        Spacer(modifier = Modifier.width(12.dp))
        Text(
            value,
            style = MaterialTheme.typography.bodyMedium.merge(TabularNumberStyle),
            maxLines = 2,
            overflow = TextOverflow.Ellipsis
        )
    }
}

@Composable
private fun NameInputDialog(
    title: String,
    label: String,
    value: String,
    confirmLabel: String,
    onValueChange: (String) -> Unit,
    onConfirm: () -> Unit,
    onDismiss: () -> Unit
) {
    AlertDialog(
        onDismissRequest = onDismiss,
        title = { Text(title) },
        text = {
            OutlinedTextField(
                value = value,
                onValueChange = onValueChange,
                label = { Text(label) },
                singleLine = true,
                modifier = Modifier.fillMaxWidth()
            )
        },
        confirmButton = {
            Button(
                onClick = onConfirm,
                enabled = value.trim().isNotEmpty()
            ) {
                Text(confirmLabel)
            }
        },
        dismissButton = {
            TextButton(onClick = onDismiss) {
                Text("取消")
            }
        }
    )
}
