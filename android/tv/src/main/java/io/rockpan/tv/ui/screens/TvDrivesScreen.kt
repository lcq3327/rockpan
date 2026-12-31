package io.rockpan.tv.ui.screens

import androidx.activity.compose.BackHandler
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.aspectRatio
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.LazyRow
import androidx.compose.foundation.lazy.grid.GridCells
import androidx.compose.foundation.lazy.grid.LazyVerticalGrid
import androidx.compose.foundation.lazy.grid.items
import androidx.compose.foundation.lazy.grid.rememberLazyGridState
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.outlined.ArrowBack
import androidx.compose.material.icons.automirrored.outlined.InsertDriveFile
import androidx.compose.material.icons.automirrored.outlined.ViewList
import androidx.compose.material.icons.outlined.Add
import androidx.compose.material.icons.outlined.BookmarkAdd
import androidx.compose.material.icons.outlined.BookmarkRemove
import androidx.compose.material.icons.outlined.Cloud
import androidx.compose.material.icons.outlined.Folder
import androidx.compose.material.icons.outlined.GridView
import androidx.compose.material.icons.outlined.History
import androidx.compose.material.icons.outlined.Movie
import androidx.compose.material.icons.outlined.Refresh
import androidx.compose.material.icons.outlined.SwapVert
import androidx.compose.material.icons.outlined.VideoLibrary
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.Icon
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateMapOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import io.rockpan.app.data.api.RockPanApiClient
import io.rockpan.app.data.cache.ThumbnailCacheManager
import io.rockpan.app.data.model.DriveEntityDto
import io.rockpan.app.data.model.DriveFileEntryDto
import io.rockpan.app.data.model.MediaLibrarySourceCreateRequest
import io.rockpan.app.data.model.MediaLibrarySourceDto
import io.rockpan.app.data.model.MediaMetaItemDto
import io.rockpan.app.data.model.QuickAccessItemDto
import io.rockpan.app.data.model.QuickAccessOrderKeyDto
import io.rockpan.app.data.model.QuickAccessUpsertRequestDto
import io.rockpan.app.ui.screens.files.parentRelPath
import io.rockpan.app.ui.screens.preview.PreviewKind
import io.rockpan.app.ui.screens.preview.classifyPreviewKind
import io.rockpan.app.ui.screens.preview.formatMediaDuration
import io.rockpan.app.utils.formatByteSize
import io.rockpan.tv.TvLastWatchedLocation
import io.rockpan.tv.collectTvSiblingVideos
import io.rockpan.tv.data.TvPrefsStore
import io.rockpan.tv.filterTvBrowserEntries
import io.rockpan.tv.filterTvFavoriteFolders
import io.rockpan.tv.findTvPosterForVideo
import io.rockpan.tv.friendlyTvDriverName
import io.rockpan.tv.isWholeDriveEncrypted
import io.rockpan.tv.moveFavoriteFolder
import io.rockpan.tv.parseTvVideoTitle
import io.rockpan.tv.pinFavoriteFolderToTop
import io.rockpan.tv.resolveAutoResumeTarget
import io.rockpan.tv.sortFavoriteFoldersByDrive
import io.rockpan.tv.sortFavoriteFoldersByName
import io.rockpan.tv.ui.TvCardSurface
import io.rockpan.tv.ui.TvFilterChip
import io.rockpan.tv.ui.TvGlassButton
import io.rockpan.tv.ui.TvListRowSurface
import io.rockpan.tv.ui.TvPosterCardSurface
import io.rockpan.tv.ui.TvPrimaryButton
import io.rockpan.tv.ui.theme.TvPalette
import io.rockpan.tv.ui.theme.TvTopBarContentPadding
import io.rockpan.tv.ui.theme.TvTypography
import kotlinx.coroutines.async
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch

@OptIn(ExperimentalLayoutApi::class)
@Composable
fun TvDrivesScreen(
    apiClient: RockPanApiClient,
    thumbnailCacheManager: ThumbnailCacheManager,
    prefsStore: TvPrefsStore,
    initialDriveId: String?,
    initialPath: String,
    highlightVideoPath: String?,
    autoResumedBanner: Boolean,
    onDismissAutoResumedBanner: () -> Unit,
    refreshTick: Int,
    restoreFocusTick: Int = 0,
    isCoveredByOverlay: Boolean = false,
    onAddDrive: () -> Unit,
    onPlayVideo: (driveId: String, videos: List<DriveFileEntryDto>, index: Int, posterByPath: Map<String, String>) -> Unit,
    onFavoriteChanged: () -> Unit,
    onLibraryChanged: () -> Unit = {}
) {
    val scope = rememberCoroutineScope()
    val gridState = rememberLazyGridState()
    val listState = rememberLazyListState()
    val entryFocusRequesters = remember { mutableMapOf<String, FocusRequester>() }
    val dirReturnPathMap = remember { mutableStateMapOf<String, String>() }
    fun requesterForEntry(path: String): FocusRequester = entryFocusRequesters.getOrPut(path) { FocusRequester() }

    var drives by remember { mutableStateOf<List<DriveEntityDto>>(emptyList()) }
    var favFolders by remember { mutableStateOf<List<QuickAccessItemDto>>(emptyList()) }
    var manageFavSort by remember { mutableStateOf(false) }
    var lastResumeTarget by remember { mutableStateOf<TvLastWatchedLocation?>(null) }

    var selectedDriveId by rememberSaveable { mutableStateOf(initialDriveId) }
    var currentPath by rememberSaveable { mutableStateOf(initialPath.ifBlank { "/" }) }
    var videoOnly by rememberSaveable { mutableStateOf(true) }
    var gridMode by remember { mutableStateOf(prefsStore.browserGridMode) }
    var pendingRestorePath by rememberSaveable { mutableStateOf<String?>(null) }
    var lastFocusedEntryPath by rememberSaveable { mutableStateOf("") }
    var loading by remember { mutableStateOf(true) }
    var errorMsg by remember { mutableStateOf<String?>(null) }
    var rawEntries by remember { mutableStateOf<List<DriveFileEntryDto>>(emptyList()) }
    var mediaMetaMap by remember { mutableStateOf<Map<String, MediaMetaItemDto>>(emptyMap()) }
    var pinnedPaths by remember { mutableStateOf<Set<String>>(emptySet()) }
    var librarySources by remember { mutableStateOf<Map<String, MediaLibrarySourceDto>>(emptyMap()) }
    var statusTip by remember { mutableStateOf<String?>(null) }
    var localReloadTick by remember { mutableIntStateOf(0) }

    fun enterSubDirectory(dirPath: String) {
        dirReturnPathMap[currentPath] = dirPath
        pendingRestorePath = null
        currentPath = dirPath
        onDismissAutoResumedBanner()
    }

    fun navigateUpDirectory() {
        val parent = parentRelPath(currentPath)
        pendingRestorePath = dirReturnPathMap[parent] ?: currentPath
        currentPath = parent
        onDismissAutoResumedBanner()
    }

    LaunchedEffect(initialDriveId, initialPath) {
        if (!initialDriveId.isNullOrBlank()) {
            selectedDriveId = initialDriveId
            currentPath = initialPath.ifBlank { "/" }
        }
    }

    LaunchedEffect(apiClient, refreshTick, localReloadTick) {
        runCatching {
            val list = apiClient.listDrives().drives.filter {
                !it.isTempShare && !isWholeDriveEncrypted(it.crypt.enabled, it.crypt.scopePrefix)
            }
            drives = list
            val visibleIds = list.map { it.id }.toSet()
            if (selectedDriveId.isNullOrBlank() || list.none { it.id == selectedDriveId }) {
                selectedDriveId = list.firstOrNull()?.id
                currentPath = "/"
            }
            val qa = apiClient.getQuickAccess()
            val visibleFavs = filterTvFavoriteFolders(qa.favorites).filter { it.driveId in visibleIds }
            favFolders = visibleFavs
            pinnedPaths = visibleFavs.map { "${it.driveId}:${it.path}" }.toSet()
            val libSrcs = runCatching { apiClient.listMediaLibrarySources().sources }.getOrNull().orEmpty()
            librarySources = libSrcs.associateBy { "${it.driveId}:${it.path}" }
            lastResumeTarget = resolveAutoResumeTarget(
                autoOpenEnabled = true,
                lastLocation = prefsStore.getLastWatched(),
                visibleDrives = list
            )
        }.onFailure { errorMsg = it.message ?: "读取网盘列表失败" }
    }

    LaunchedEffect(selectedDriveId, currentPath, localReloadTick, refreshTick) {
        val did = selectedDriveId ?: run {
            loading = false
            return@LaunchedEffect
        }
        loading = true
        errorMsg = null
        try {
            coroutineScope {
                val filesDef = async { apiClient.listDriveFiles(did, currentPath) }
                val metaDef = async { runCatching { apiClient.getMediaMeta(did, currentPath) }.getOrNull() }
                rawEntries = filesDef.await().entries
                mediaMetaMap = metaDef.await()?.items.orEmpty().associateBy { it.path }
            }
            if (drives.any { it.id == did }) {
                val prev = prefsStore.getLastWatched()
                val preservedVideo = if (prev != null && prev.driveId == did && prev.dirPath == currentPath) {
                    prev.videoPath
                } else {
                    ""
                }
                val dirName = currentPath.substringAfterLast('/').ifBlank { "根目录" }
                prefsStore.saveLastWatched(did, currentPath, dirName, preservedVideo)
            }
        } catch (err: Exception) {
            errorMsg = err.message ?: "目录加载失败"
            rawEntries = emptyList()
            mediaMetaMap = emptyMap()
        } finally {
            loading = false
        }
    }

    BackHandler(enabled = !isCoveredByOverlay && (manageFavSort || currentPath != "/")) {
        if (manageFavSort) {
            manageFavSort = false
        } else {
            navigateUpDirectory()
        }
    }

    val visibleEntries = remember(rawEntries, videoOnly) {
        filterTvBrowserEntries(rawEntries, videoOnly)
    }
    val siblingVideos = remember(rawEntries) {
        collectTvSiblingVideos(rawEntries)
    }
    val posterByPath = remember(rawEntries, siblingVideos) {
        buildMap {
            siblingVideos.forEach { v ->
                val found = findTvPosterForVideo(v, rawEntries)?.path.orEmpty()
                if (found.isNotBlank()) put(v.path, found)
            }
        }
    }

    LaunchedEffect(visibleEntries, loading, highlightVideoPath, gridMode, restoreFocusTick, isCoveredByOverlay) {
        if (loading || isCoveredByOverlay) return@LaunchedEffect
        val target = pendingRestorePath?.takeIf { it.isNotBlank() }
            ?: highlightVideoPath?.takeIf { it.isNotBlank() }
            ?: lastFocusedEntryPath.takeIf { restoreFocusTick > 0 && it.isNotBlank() }
            ?: return@LaunchedEffect
        val idx = visibleEntries.indexOfFirst { it.path == target }
        if (idx >= 0) {
            runCatching {
                if (gridMode) {
                    if (gridState.layoutInfo.visibleItemsInfo.none { it.index == idx }) {
                        gridState.scrollToItem(idx)
                    }
                } else {
                    if (listState.layoutInfo.visibleItemsInfo.none { it.index == idx }) {
                        listState.scrollToItem(idx)
                    }
                }
            }
            delay(60L)
            runCatching { entryFocusRequesters[target]?.requestFocus() }
            if (pendingRestorePath == target) {
                pendingRestorePath = null
            }
        }
    }

    fun persistFavoriteOrder(next: List<QuickAccessItemDto>, toast: String) {
        val prev = favFolders
        favFolders = next
        scope.launch {
            runCatching {
                apiClient.reorderFavorites(next.map { QuickAccessOrderKeyDto(it.driveId, it.path) })
            }.onSuccess {
                statusTip = toast
                onFavoriteChanged()
            }.onFailure {
                favFolders = prev
                statusTip = it.message ?: "保存排序失败"
            }
        }
    }

    fun togglePinFolder(driveId: String, folderPath: String, folderName: String) {
        val key = "$driveId:$folderPath"
        scope.launch {
            runCatching {
                if (key in pinnedPaths) {
                    apiClient.removeFavorite(driveId, folderPath)
                    pinnedPaths = pinnedPaths - key
                    favFolders = favFolders.filterNot { "${it.driveId}:${it.path}" == key }
                    statusTip = "已从常看目录移除「$folderName」"
                } else {
                    val cleanName = folderName.ifBlank { folderPath.substringAfterLast('/').ifBlank { "/" } }
                    apiClient.addFavorite(
                        QuickAccessUpsertRequestDto(
                            driveId = driveId,
                            path = folderPath,
                            name = cleanName,
                            isDir = true,
                            category = "other"
                        )
                    )
                    pinnedPaths = pinnedPaths + key
                    statusTip = "已固定「$cleanName」到常看目录"
                    localReloadTick += 1
                }
                onFavoriteChanged()
            }.onFailure {
                statusTip = it.message ?: "操作失败"
            }
        }
    }

    Column(
        modifier = Modifier
            .fillMaxSize()
            .padding(TvTopBarContentPadding),
        verticalArrangement = Arrangement.spacedBy(14.dp)
    ) {
        if (drives.isEmpty() && !loading) {
            Box(modifier = Modifier.fillMaxSize(), contentAlignment = Alignment.Center) {
                Column(
                    horizontalAlignment = Alignment.CenterHorizontally,
                    verticalArrangement = Arrangement.spacedBy(16.dp)
                ) {
                    Icon(
                        imageVector = Icons.Outlined.Cloud,
                        contentDescription = null,
                        tint = TvPalette.FocusRing,
                        modifier = Modifier.size(44.dp)
                    )
                    Text("尚未连接任何网盘", color = TvPalette.TextPrimary, style = TvTypography.ScreenTitle)
                    Text(
                        text = "支持手机 / 电脑一键推送或 5 大主流网盘扫码直登（私密加密盘自动隐藏）",
                        color = TvPalette.TextSecondary,
                        style = TvTypography.Body
                    )
                    TvPrimaryButton(label = "+ 添加网盘", icon = Icons.Outlined.Add, onClick = onAddDrive)
                }
            }
            return
        }

        // 1. 「我的网盘」切换条 + 「+ 添加网盘」 + 回到上次目录快捷入口
        Row(
            modifier = Modifier.fillMaxWidth(),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(12.dp)
        ) {
            LazyRow(
                modifier = Modifier.weight(1f),
                horizontalArrangement = Arrangement.spacedBy(10.dp),
                contentPadding = PaddingValues(vertical = 2.dp)
            ) {
                items(drives, key = { it.id }) { d ->
                    val active = d.id == selectedDriveId
                    val subtitle = if (d.quota.total > 0) {
                        "${d.name.ifBlank { friendlyTvDriverName(d.driver) }} (${formatByteSize(d.quota.used)}/${formatByteSize(d.quota.total)})"
                    } else {
                        d.name.ifBlank { friendlyTvDriverName(d.driver) }
                    }
                    TvFilterChip(
                        label = subtitle,
                        selected = active,
                        leadingIcon = Icons.Outlined.Cloud,
                        accentColor = if (d.status == "error") TvPalette.Danger else TvPalette.FocusRing,
                        onClick = {
                            if (selectedDriveId != d.id) {
                                selectedDriveId = d.id
                                currentPath = "/"
                                manageFavSort = false
                                onDismissAutoResumedBanner()
                            }
                        }
                    )
                }
            }

            val resume = lastResumeTarget
            if (resume != null && (resume.driveId != selectedDriveId || resume.dirPath != currentPath)) {
                TvGlassButton(
                    label = "上次目录",
                    icon = Icons.Outlined.History,
                    accentContent = true,
                    onClick = {
                        selectedDriveId = resume.driveId
                        currentPath = resume.dirPath
                        manageFavSort = false
                    }
                )
            }
            TvPrimaryButton(
                label = "添加网盘",
                icon = Icons.Outlined.Add,
                onClick = {
                    if (lastFocusedEntryPath.isNotBlank()) pendingRestorePath = lastFocusedEntryPath
                    onAddDrive()
                }
            )
        }

        // 2. 「常看目录」（含完整排序管理面板，原首页收纳至此）
        if (favFolders.isNotEmpty() && currentPath == "/") {
            Column(verticalArrangement = Arrangement.spacedBy(10.dp)) {
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.SpaceBetween,
                    verticalAlignment = Alignment.CenterVertically
                ) {
                    Text("常看目录", color = TvPalette.TextPrimary, style = TvTypography.SectionTitle)
                    TvFilterChip(
                        label = if (manageFavSort) "完成排序" else "排序管理",
                        selected = manageFavSort,
                        leadingIcon = Icons.Outlined.SwapVert,
                        onClick = { manageFavSort = !manageFavSort }
                    )
                }

                if (manageFavSort) {
                    Column(
                        modifier = Modifier
                            .fillMaxWidth()
                            .background(TvPalette.Surface, RoundedCornerShape(16.dp))
                            .border(1.dp, TvPalette.BorderSubtle, RoundedCornerShape(16.dp))
                            .padding(16.dp),
                        verticalArrangement = Arrangement.spacedBy(10.dp)
                    ) {
                        FlowRow(
                            horizontalArrangement = Arrangement.spacedBy(10.dp),
                            verticalArrangement = Arrangement.spacedBy(8.dp)
                        ) {
                            TvFilterChip(
                                label = "按名称 A→Z",
                                selected = false,
                                onClick = { persistFavoriteOrder(sortFavoriteFoldersByName(favFolders), "已按名称 A→Z 排序") }
                            )
                            TvFilterChip(
                                label = "按网盘分组",
                                selected = false,
                                onClick = { persistFavoriteOrder(sortFavoriteFoldersByDrive(favFolders), "已按网盘分组排序") }
                            )
                            TvPrimaryButton(label = "完成", onClick = { manageFavSort = false })
                        }
                        LazyColumn(
                            modifier = Modifier.height(220.dp),
                            verticalArrangement = Arrangement.spacedBy(8.dp)
                        ) {
                            itemsIndexed(favFolders, key = { _, f -> "${f.driveId}:${f.path}" }) { idx, folder ->
                                Row(
                                    modifier = Modifier
                                        .fillMaxWidth()
                                        .background(TvPalette.SurfaceRaised, RoundedCornerShape(12.dp))
                                        .padding(horizontal = 14.dp, vertical = 10.dp),
                                    verticalAlignment = Alignment.CenterVertically,
                                    horizontalArrangement = Arrangement.spacedBy(10.dp)
                                ) {
                                    Icon(
                                        Icons.Outlined.Folder,
                                        contentDescription = null,
                                        tint = TvPalette.Warning,
                                        modifier = Modifier.size(22.dp)
                                    )
                                    Column(modifier = Modifier.weight(1f)) {
                                        Text(
                                            text = "${idx + 1}. ${folder.name.ifBlank { folder.path }}",
                                            color = TvPalette.TextPrimary,
                                            style = TvTypography.BodyMedium,
                                            maxLines = 1,
                                            overflow = TextOverflow.Ellipsis
                                        )
                                        Text(
                                            text = folder.driveName.ifBlank { folder.driveTitle },
                                            color = TvPalette.TextSecondary,
                                            style = TvTypography.Label
                                        )
                                    }
                                    if (idx > 0) {
                                        TvFilterChip(
                                            label = "上移",
                                            selected = false,
                                            onClick = { persistFavoriteOrder(moveFavoriteFolder(favFolders, idx, idx - 1), "已上移") }
                                        )
                                        TvFilterChip(
                                            label = "置顶",
                                            selected = false,
                                            onClick = { persistFavoriteOrder(pinFavoriteFolderToTop(favFolders, idx), "已置顶") }
                                        )
                                    }
                                    if (idx < favFolders.lastIndex) {
                                        TvFilterChip(
                                            label = "下移",
                                            selected = false,
                                            onClick = { persistFavoriteOrder(moveFavoriteFolder(favFolders, idx, idx + 1), "已下移") }
                                        )
                                    }
                                    TvGlassButton(
                                        label = "移除",
                                        dangerContent = true,
                                        onClick = {
                                            scope.launch {
                                                runCatching { apiClient.removeFavorite(folder.driveId, folder.path) }
                                                    .onSuccess {
                                                        favFolders = favFolders.filterNot {
                                                            it.driveId == folder.driveId && it.path == folder.path
                                                        }
                                                        pinnedPaths = pinnedPaths - "${folder.driveId}:${folder.path}"
                                                        statusTip = "已移除「${folder.name}」"
                                                        onFavoriteChanged()
                                                    }
                                                    .onFailure { statusTip = it.message ?: "移除失败" }
                                            }
                                        }
                                    )
                                }
                            }
                        }
                    }
                } else {
                    LazyRow(
                        horizontalArrangement = Arrangement.spacedBy(12.dp),
                        contentPadding = PaddingValues(vertical = 2.dp)
                    ) {
                        itemsIndexed(favFolders, key = { _, f -> "${f.driveId}:${f.path}" }) { _, folder ->
                            TvCardSurface(
                                onClick = {
                                    selectedDriveId = folder.driveId
                                    currentPath = folder.path
                                    onDismissAutoResumedBanner()
                                },
                                onLongClick = { manageFavSort = true },
                                modifier = Modifier.width(224.dp)
                            ) {
                                Row(
                                    modifier = Modifier
                                        .fillMaxWidth()
                                        .padding(horizontal = 14.dp, vertical = 12.dp),
                                    verticalAlignment = Alignment.CenterVertically,
                                    horizontalArrangement = Arrangement.spacedBy(12.dp)
                                ) {
                                    Icon(
                                        Icons.Outlined.Folder,
                                        contentDescription = null,
                                        tint = TvPalette.Warning,
                                        modifier = Modifier.size(24.dp)
                                    )
                                    Column(modifier = Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                                        Text(
                                            text = folder.name.ifBlank { folder.path },
                                            color = TvPalette.TextPrimary,
                                            style = TvTypography.CardTitle,
                                            maxLines = 1,
                                            overflow = TextOverflow.Ellipsis
                                        )
                                        Text(
                                            text = folder.driveName.ifBlank { folder.driveTitle },
                                            color = TvPalette.TextSecondary,
                                            style = TvTypography.Label,
                                            maxLines = 1,
                                            overflow = TextOverflow.Ellipsis
                                        )
                                    }
                                }
                            }
                        }
                    }
                }
            }
        }

        if (autoResumedBanner) {
            Row(
                modifier = Modifier
                    .fillMaxWidth()
                    .background(TvPalette.AccentMuted, RoundedCornerShape(12.dp))
                    .border(1.dp, TvPalette.FocusRing.copy(alpha = 0.45f), RoundedCornerShape(12.dp))
                    .padding(horizontal = 16.dp, vertical = 10.dp),
                horizontalArrangement = Arrangement.SpaceBetween,
                verticalAlignment = Alignment.CenterVertically
            ) {
                Text(
                    text = "已自动定位到上次观看目录（按上键可切回顶部导航栏进入影视库）",
                    color = TvPalette.FocusRing,
                    style = TvTypography.LabelMedium,
                    modifier = Modifier.weight(1f)
                )
                TvGlassButton(label = "知道了", onClick = onDismissAutoResumedBanner)
            }
        }

        // 3. 清晰分组的路径与操作工具栏（导航组 | 视图与影视库组）
        val curDriveId = selectedDriveId
        val curPinned = curDriveId != null && "$curDriveId:$currentPath" in pinnedPaths
        Row(
            modifier = Modifier.fillMaxWidth(),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(12.dp)
        ) {
            // 左侧：返回上级 + 当前路径
            Row(
                modifier = Modifier.weight(1f),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(10.dp)
            ) {
                if (currentPath != "/") {
                    TvFilterChip(
                        label = "返回上级",
                        selected = false,
                        leadingIcon = Icons.AutoMirrored.Outlined.ArrowBack,
                        onClick = { navigateUpDirectory() }
                    )
                }
                Text(
                    text = currentPath,
                    color = TvPalette.TextSecondary,
                    style = TvTypography.BodyMedium,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                    modifier = Modifier.weight(1f)
                )
            }

            // 右侧分组动作：视图筛选组 | 收藏与影视库组 | 刷新
            Row(
                horizontalArrangement = Arrangement.spacedBy(8.dp),
                verticalAlignment = Alignment.CenterVertically
            ) {
                TvFilterChip(
                    label = if (gridMode) "网格" else "列表",
                    selected = false,
                    leadingIcon = if (gridMode) Icons.Outlined.GridView else Icons.AutoMirrored.Outlined.ViewList,
                    onClick = {
                        gridMode = !gridMode
                        prefsStore.browserGridMode = gridMode
                    }
                )
                TvFilterChip(
                    label = if (videoOnly) "仅看视频" else "全部文件",
                    selected = videoOnly,
                    onClick = { videoOnly = !videoOnly }
                )

                // 分组间隔
                Box(
                    modifier = Modifier
                        .width(1.dp)
                        .height(22.dp)
                        .background(TvPalette.Border)
                )

                if (curDriveId != null) {
                    val libKey = "$curDriveId:$currentPath"
                    val inLibrary = librarySources[libKey]
                    TvFilterChip(
                        label = if (inLibrary != null) "已在影视库" else "加入影视库",
                        selected = inLibrary != null,
                        leadingIcon = Icons.Outlined.VideoLibrary,
                        accentColor = if (inLibrary != null) TvPalette.Success else TvPalette.FocusRing,
                        onClick = {
                            scope.launch {
                                if (inLibrary != null) {
                                    runCatching { apiClient.deleteMediaLibrarySource(inLibrary.id) }
                                        .onSuccess {
                                            librarySources = librarySources - libKey
                                            statusTip = "已从影视库移除当前目录"
                                            onLibraryChanged()
                                        }
                                        .onFailure { statusTip = it.message ?: "移除失败" }
                                } else {
                                    val dirName = currentPath.substringAfterLast('/').ifBlank {
                                        drives.firstOrNull { it.id == curDriveId }?.name ?: "影视目录"
                                    }
                                    runCatching {
                                        apiClient.addMediaLibrarySource(
                                            MediaLibrarySourceCreateRequest(
                                                driveId = curDriveId,
                                                path = currentPath,
                                                name = dirName,
                                                kind = "auto"
                                            )
                                        )
                                    }.onSuccess { added ->
                                        librarySources = librarySources + (libKey to added)
                                        statusTip = "已加入影视库，前往「影视库」扫描即可生成海报墙"
                                        onLibraryChanged()
                                    }.onFailure { statusTip = it.message ?: "加入影视库失败" }
                                }
                            }
                        }
                    )
                }

                if (curDriveId != null && currentPath != "/") {
                    TvFilterChip(
                        label = if (curPinned) "已固定常看" else "固定常看",
                        selected = curPinned,
                        leadingIcon = if (curPinned) Icons.Outlined.BookmarkRemove else Icons.Outlined.BookmarkAdd,
                        accentColor = TvPalette.Warning,
                        onClick = {
                            togglePinFolder(curDriveId, currentPath, currentPath.substringAfterLast('/'))
                        }
                    )
                }

                TvFilterChip(
                    label = "刷新",
                    selected = false,
                    leadingIcon = Icons.Outlined.Refresh,
                    onClick = { localReloadTick += 1 }
                )
            }
        }

        if (statusTip != null) {
            Text(text = statusTip.orEmpty(), color = TvPalette.Success, style = TvTypography.LabelMedium)
        }
        if (errorMsg != null) {
            Text(text = errorMsg.orEmpty(), color = TvPalette.Danger, style = TvTypography.LabelMedium)
        }

        // 4. 目录内容区（网格 / 列表）
        if (loading) {
            Box(modifier = Modifier.fillMaxSize(), contentAlignment = Alignment.Center) {
                CircularProgressIndicator(color = TvPalette.FocusRing)
            }
        } else if (visibleEntries.isEmpty()) {
            Box(modifier = Modifier.fillMaxSize(), contentAlignment = Alignment.Center) {
                Text(
                    text = if (videoOnly) "当前目录没有视频或文件夹（可切换「全部文件」）" else "当前目录为空",
                    color = TvPalette.TextSecondary,
                    style = TvTypography.Body
                )
            }
        } else if (gridMode) {
            LazyVerticalGrid(
                state = gridState,
                columns = GridCells.Adaptive(minSize = 220.dp),
                modifier = Modifier.fillMaxSize(),
                verticalArrangement = Arrangement.spacedBy(18.dp),
                horizontalArrangement = Arrangement.spacedBy(16.dp),
                contentPadding = PaddingValues(top = 4.dp, bottom = 28.dp)
            ) {
                items(visibleEntries, key = { it.path }) { entry ->
                    val isVideo = !entry.isDir && classifyPreviewKind(entry.name, entry.category) == PreviewKind.VIDEO
                    val meta = mediaMetaMap[entry.path]
                    val isHighlighted = highlightVideoPath == entry.path
                    val isPinnedDir = entry.isDir && curDriveId != null && "$curDriveId:${entry.path}" in pinnedPaths

                    if (isVideo) {
                        val parsed = remember(entry.name) { parseTvVideoTitle(entry.name) }
                        val posterPath = posterByPath[entry.path].orEmpty().ifBlank { meta?.posterPath.orEmpty() }
                        val durSec = meta?.durationSec ?: 0.0
                        val posSec = meta?.positionSec ?: 0.0
                        val completed = meta?.completed == true
                        val ratio = when {
                            completed -> 1f
                            durSec > 0 && posSec >= 3.0 -> (posSec / durSec).toFloat().coerceIn(0f, 1f)
                            else -> null
                        }
                        val topBadge = when {
                            isHighlighted -> "上次看到"
                            completed -> "已看完"
                            else -> null
                        }
                        val brPill = when {
                            durSec > 0 -> formatMediaDuration((durSec * 1000).toLong())
                            entry.size > 0L -> formatByteSize(entry.size)
                            else -> null
                        }
                        val metaLine = when {
                            completed -> "已看完"
                            durSec > 0 && posSec >= 3.0 -> "看到 ${formatMediaDuration((posSec * 1000).toLong())}"
                            parsed.qualityTags.isNotEmpty() -> parsed.qualityTags.joinToString(" · ")
                            entry.size > 0L -> formatByteSize(entry.size)
                            else -> "视频"
                        }

                        Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                            TvPosterCardSurface(
                                onClick = {
                                    val did = selectedDriveId ?: return@TvPosterCardSurface
                                    pendingRestorePath = entry.path
                                    lastFocusedEntryPath = entry.path
                                    val idx = siblingVideos.indexOfFirst { it.path == entry.path }.coerceAtLeast(0)
                                    val list = if (siblingVideos.isNotEmpty()) siblingVideos else listOf(entry)
                                    onPlayVideo(did, list, idx, posterByPath)
                                },
                                modifier = Modifier
                                    .fillMaxWidth()
                                    .aspectRatio(16f / 9f)
                                    .focusRequester(requesterForEntry(entry.path)),
                                onFocusChanged = { focused ->
                                    if (focused) lastFocusedEntryPath = entry.path
                                }
                            ) {
                                TvCinemaPosterArtwork(
                                    apiClient = apiClient,
                                    thumbnailCacheManager = thumbnailCacheManager,
                                    driveId = curDriveId.orEmpty(),
                                    posterPath = posterPath,
                                    titleSeed = entry.name,
                                    episodeBadge = parsed.episodeBadge,
                                    qualityTags = parsed.qualityTags,
                                    topLeftPill = topBadge,
                                    topLeftAccent = if (completed && !isHighlighted) TvPalette.Success else TvPalette.FocusRing,
                                    bottomRightPill = brPill,
                                    progressRatio = ratio,
                                    imageWidthPx = 540,
                                    modifier = Modifier.fillMaxSize()
                                )
                            }
                            Column(
                                modifier = Modifier.padding(horizontal = 2.dp),
                                verticalArrangement = Arrangement.spacedBy(2.dp)
                            ) {
                                Text(
                                    text = parsed.displayTitle,
                                    color = TvPalette.TextPrimary,
                                    style = TvTypography.CardTitle,
                                    maxLines = 1,
                                    overflow = TextOverflow.Ellipsis
                                )
                                Text(
                                    text = metaLine,
                                    color = if (completed) TvPalette.Success else TvPalette.TextSecondary,
                                    style = TvTypography.NumericSmall,
                                    maxLines = 1,
                                    overflow = TextOverflow.Ellipsis
                                )
                            }
                        }
                    } else {
                        TvCardSurface(
                            onClick = {
                                if (entry.isDir) {
                                    enterSubDirectory(entry.path)
                                } else {
                                    statusTip = "客厅影院暂仅内置播放视频文件"
                                }
                            },
                            onLongClick = if (entry.isDir && curDriveId != null) {
                                { togglePinFolder(curDriveId, entry.path, entry.name) }
                            } else {
                                null
                            },
                            modifier = Modifier
                                .fillMaxWidth()
                                .height(168.dp)
                                .focusRequester(requesterForEntry(entry.path)),
                            onFocusChanged = { focused ->
                                if (focused) lastFocusedEntryPath = entry.path
                            }
                        ) {
                            Column(
                                modifier = Modifier
                                    .fillMaxSize()
                                    .padding(16.dp),
                                verticalArrangement = Arrangement.SpaceBetween
                            ) {
                                Row(
                                    modifier = Modifier.fillMaxWidth(),
                                    horizontalArrangement = Arrangement.SpaceBetween,
                                    verticalAlignment = Alignment.CenterVertically
                                ) {
                                    Icon(
                                        imageVector = if (entry.isDir) Icons.Outlined.Folder else Icons.AutoMirrored.Outlined.InsertDriveFile,
                                        contentDescription = null,
                                        tint = if (entry.isDir) TvPalette.Warning else TvPalette.TextSecondary,
                                        modifier = Modifier.size(34.dp)
                                    )
                                    if (isPinnedDir) {
                                        TvMetaPill(text = "常看", color = TvPalette.Warning)
                                    }
                                }
                                Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
                                    Text(
                                        text = entry.name,
                                        color = TvPalette.TextPrimary,
                                        style = TvTypography.CardTitle,
                                        maxLines = 2,
                                        overflow = TextOverflow.Ellipsis
                                    )
                                    Text(
                                        text = if (entry.isDir) "文件夹 · 长按固定" else if (entry.size > 0L) formatByteSize(entry.size) else "文件",
                                        color = TvPalette.TextMuted,
                                        style = TvTypography.Label
                                    )
                                }
                            }
                        }
                    }
                }
            }
        } else {
            LazyColumn(
                state = listState,
                modifier = Modifier.fillMaxSize(),
                verticalArrangement = Arrangement.spacedBy(10.dp),
                contentPadding = PaddingValues(top = 4.dp, bottom = 28.dp)
            ) {
                items(visibleEntries, key = { it.path }) { entry ->
                    val isVideo = !entry.isDir && classifyPreviewKind(entry.name, entry.category) == PreviewKind.VIDEO
                    val meta = mediaMetaMap[entry.path]
                    val isHighlighted = highlightVideoPath == entry.path
                    val parsed = remember(entry.name, isVideo) { if (isVideo) parseTvVideoTitle(entry.name) else null }

                    TvListRowSurface(
                        onClick = {
                            val did = selectedDriveId ?: return@TvListRowSurface
                            if (entry.isDir) {
                                enterSubDirectory(entry.path)
                            } else if (isVideo) {
                                pendingRestorePath = entry.path
                                lastFocusedEntryPath = entry.path
                                val idx = siblingVideos.indexOfFirst { it.path == entry.path }.coerceAtLeast(0)
                                val list = if (siblingVideos.isNotEmpty()) siblingVideos else listOf(entry)
                                onPlayVideo(did, list, idx, posterByPath)
                            } else {
                                statusTip = "客厅影院暂仅内置播放视频文件"
                            }
                        },
                        onLongClick = if (entry.isDir && curDriveId != null) {
                            { togglePinFolder(curDriveId, entry.path, entry.name) }
                        } else {
                            null
                        },
                        modifier = Modifier
                            .fillMaxWidth()
                            .focusRequester(requesterForEntry(entry.path)),
                        onFocusChanged = { focused ->
                            if (focused) lastFocusedEntryPath = entry.path
                        }
                    ) {
                        Row(
                            modifier = Modifier
                                .fillMaxWidth()
                                .padding(horizontal = 20.dp, vertical = 14.dp),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(14.dp)
                        ) {
                            Icon(
                                imageVector = when {
                                    entry.isDir -> Icons.Outlined.Folder
                                    isVideo -> Icons.Outlined.Movie
                                    else -> Icons.AutoMirrored.Outlined.InsertDriveFile
                                },
                                contentDescription = null,
                                tint = when {
                                    entry.isDir -> TvPalette.Warning
                                    isVideo -> TvPalette.FocusRing
                                    else -> TvPalette.TextSecondary
                                },
                                modifier = Modifier.size(24.dp)
                            )
                            Column(modifier = Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(3.dp)) {
                                Text(
                                    text = parsed?.displayTitle ?: entry.name,
                                    color = TvPalette.TextPrimary,
                                    style = TvTypography.CardTitle,
                                    maxLines = 1,
                                    overflow = TextOverflow.Ellipsis
                                )
                                if (isVideo && parsed != null) {
                                    val chips = buildList {
                                        parsed.episodeBadge?.let(::add)
                                        addAll(parsed.qualityTags)
                                    }
                                    if (chips.isNotEmpty()) {
                                        Text(
                                            text = chips.joinToString(" · "),
                                            color = TvPalette.TextMuted,
                                            style = TvTypography.Label,
                                            maxLines = 1,
                                            overflow = TextOverflow.Ellipsis
                                        )
                                    }
                                }
                            }
                            if (isHighlighted) {
                                TvMetaPill(text = "上次看到", color = TvPalette.FocusRing)
                            }
                            if (entry.isDir && curDriveId != null && "$curDriveId:${entry.path}" in pinnedPaths) {
                                TvMetaPill(text = "常看", color = TvPalette.Warning)
                            }
                            if (isVideo && meta != null && meta.durationSec > 0) {
                                val progressText = when {
                                    meta.completed -> "已看完 · ${formatMediaDuration((meta.durationSec * 1000).toLong())}"
                                    meta.positionSec >= 3.0 -> "看到 ${formatMediaDuration((meta.positionSec * 1000).toLong())} / ${formatMediaDuration((meta.durationSec * 1000).toLong())}"
                                    else -> formatMediaDuration((meta.durationSec * 1000).toLong())
                                }
                                Text(
                                    text = progressText,
                                    color = if (meta.completed) TvPalette.Success else TvPalette.TextSecondary,
                                    style = TvTypography.NumericSmall
                                )
                            } else if (!entry.isDir && entry.size > 0L) {
                                Text(
                                    text = formatByteSize(entry.size),
                                    color = TvPalette.TextSecondary,
                                    style = TvTypography.NumericSmall
                                )
                            }
                        }
                    }
                }
            }
        }
    }
}
