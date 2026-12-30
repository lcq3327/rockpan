package io.rockpan.tv.ui.screens

import androidx.activity.compose.BackHandler
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.LazyRow
import androidx.compose.foundation.lazy.grid.GridCells
import androidx.compose.foundation.lazy.grid.LazyVerticalGrid
import androidx.compose.foundation.lazy.grid.items
import androidx.compose.foundation.lazy.grid.rememberLazyGridState
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.outlined.InsertDriveFile
import androidx.compose.material.icons.outlined.BookmarkAdd
import androidx.compose.material.icons.outlined.BookmarkRemove
import androidx.compose.material.icons.outlined.Folder
import androidx.compose.material.icons.outlined.Movie
import androidx.compose.material.icons.outlined.Refresh
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.Icon
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import io.rockpan.app.data.api.RockPanApiClient
import io.rockpan.app.data.cache.ThumbnailCacheManager
import io.rockpan.app.data.model.DriveEntityDto
import io.rockpan.app.data.model.DriveFileEntryDto
import io.rockpan.app.data.model.MediaLibrarySourceCreateRequest
import io.rockpan.app.data.model.MediaLibrarySourceDto
import io.rockpan.app.data.model.MediaMetaItemDto
import io.rockpan.app.data.model.QuickAccessUpsertRequestDto
import io.rockpan.app.ui.screens.files.parentRelPath
import io.rockpan.app.ui.screens.preview.PreviewKind
import io.rockpan.app.ui.screens.preview.classifyPreviewKind
import io.rockpan.app.ui.screens.preview.formatMediaDuration
import io.rockpan.app.utils.formatByteSize
import io.rockpan.tv.collectTvSiblingVideos
import io.rockpan.tv.data.TvPrefsStore
import io.rockpan.tv.filterTvBrowserEntries
import io.rockpan.tv.findTvPosterForVideo
import io.rockpan.tv.friendlyTvDriverName
import io.rockpan.tv.isWholeDriveEncrypted
import io.rockpan.tv.parseTvVideoTitle
import io.rockpan.tv.ui.TvCardSurface
import io.rockpan.tv.ui.TvPrimaryButton
import io.rockpan.tv.ui.theme.TvOverscanPadding
import io.rockpan.tv.ui.theme.TvPalette
import kotlinx.coroutines.async
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.launch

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
    onAddDrive: () -> Unit,
    onPlayVideo: (driveId: String, videos: List<DriveFileEntryDto>, index: Int, posterByPath: Map<String, String>) -> Unit,
    onFavoriteChanged: () -> Unit,
    onLibraryChanged: () -> Unit = {}
) {
    val scope = rememberCoroutineScope()
    val gridState = rememberLazyGridState()
    val listState = rememberLazyListState()

    var drives by remember { mutableStateOf<List<DriveEntityDto>>(emptyList()) }
    var selectedDriveId by remember { mutableStateOf(initialDriveId) }
    var currentPath by remember { mutableStateOf(initialPath.ifBlank { "/" }) }
    var videoOnly by remember { mutableStateOf(true) }
    var gridMode by remember { mutableStateOf(prefsStore.browserGridMode) }
    var loading by remember { mutableStateOf(true) }
    var errorMsg by remember { mutableStateOf<String?>(null) }
    var rawEntries by remember { mutableStateOf<List<DriveFileEntryDto>>(emptyList()) }
    var mediaMetaMap by remember { mutableStateOf<Map<String, MediaMetaItemDto>>(emptyMap()) }
    var pinnedPaths by remember { mutableStateOf<Set<String>>(emptySet()) }
    var librarySources by remember { mutableStateOf<Map<String, MediaLibrarySourceDto>>(emptyMap()) }
    var statusTip by remember { mutableStateOf<String?>(null) }
    var localReloadTick by remember { mutableStateOf(0) }

    LaunchedEffect(initialDriveId, initialPath) {
        if (!initialDriveId.isNullOrBlank()) {
            selectedDriveId = initialDriveId
            currentPath = initialPath.ifBlank { "/" }
        }
    }

    LaunchedEffect(apiClient, refreshTick) {
        runCatching {
            val list = apiClient.listDrives().drives.filter {
                !it.isTempShare && !isWholeDriveEncrypted(it.crypt.enabled, it.crypt.scopePrefix)
            }
            drives = list
            if (selectedDriveId.isNullOrBlank() || list.none { it.id == selectedDriveId }) {
                selectedDriveId = list.firstOrNull()?.id
                currentPath = "/"
            }
            val qa = apiClient.getQuickAccess()
            pinnedPaths = qa.favorites.filter { it.isDir }.map { "${it.driveId}:${it.path}" }.toSet()
            val libSrcs = runCatching { apiClient.listMediaLibrarySources().sources }.getOrNull().orEmpty()
            librarySources = libSrcs.associateBy { "${it.driveId}:${it.path}" }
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
            // 仅在已知非加密网盘内记住最近浏览目录，保留同目录已记录的 videoPath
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

    BackHandler(enabled = currentPath != "/") {
        currentPath = parentRelPath(currentPath)
        onDismissAutoResumedBanner()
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

    LaunchedEffect(visibleEntries, highlightVideoPath, gridMode) {
        val target = highlightVideoPath ?: return@LaunchedEffect
        val idx = visibleEntries.indexOfFirst { it.path == target }
        if (idx >= 0) {
            runCatching {
                if (gridMode) gridState.scrollToItem(idx) else listState.scrollToItem(idx)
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
                    statusTip = "已从首页移除「$folderName」"
                } else {
                    apiClient.addFavorite(
                        QuickAccessUpsertRequestDto(
                            driveId = driveId,
                            path = folderPath,
                            name = folderName.ifBlank { folderPath.substringAfterLast('/').ifBlank { "/" } },
                            isDir = true,
                            category = "other"
                        )
                    )
                    pinnedPaths = pinnedPaths + key
                    statusTip = "已固定「$folderName」到首页常看目录"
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
            .padding(TvOverscanPadding),
        verticalArrangement = Arrangement.spacedBy(14.dp)
    ) {
        if (drives.isEmpty() && !loading) {
            Box(modifier = Modifier.fillMaxSize(), contentAlignment = Alignment.Center) {
                Column(
                    horizontalAlignment = Alignment.CenterHorizontally,
                    verticalArrangement = Arrangement.spacedBy(14.dp)
                ) {
                    Text("尚未添加网盘", color = TvPalette.TextPrimary, fontSize = 22.sp)
                    TvPrimaryButton(label = "添加网盘", onClick = onAddDrive)
                }
            }
            return
        }

        // 顶部网盘切换栏
        LazyRow(
            horizontalArrangement = Arrangement.spacedBy(10.dp),
            contentPadding = PaddingValues(end = 12.dp)
        ) {
            items(drives, key = { it.id }) { d ->
                val active = d.id == selectedDriveId
                TvCardSurface(
                    onClick = {
                        if (selectedDriveId != d.id) {
                            selectedDriveId = d.id
                            currentPath = "/"
                            onDismissAutoResumedBanner()
                        }
                    },
                    modifier = Modifier.height(44.dp)
                ) {
                    Box(
                        modifier = Modifier
                            .background(if (active) TvPalette.Accent.copy(alpha = 0.35f) else TvPalette.Surface)
                            .padding(horizontal = 18.dp, vertical = 10.dp),
                        contentAlignment = Alignment.Center
                    ) {
                        Text(
                            text = d.name.ifBlank { friendlyTvDriverName(d.driver) },
                            color = if (active) TvPalette.FocusRing else TvPalette.TextPrimary,
                            fontSize = 14.sp,
                            fontWeight = if (active) FontWeight.SemiBold else FontWeight.Normal
                        )
                    }
                }
            }
        }

        if (autoResumedBanner) {
            Row(
                modifier = Modifier
                    .fillMaxWidth()
                    .background(TvPalette.Accent.copy(alpha = 0.16f), RoundedCornerShape(10.dp))
                    .padding(horizontal = 14.dp, vertical = 8.dp),
                horizontalArrangement = Arrangement.SpaceBetween,
                verticalAlignment = Alignment.CenterVertically
            ) {
                Text(
                    text = "已自动定位到上次观看目录（遥控器左键可呼出导航栏返回首页）",
                    color = TvPalette.FocusRing,
                    fontSize = 13.sp,
                    modifier = Modifier.weight(1f)
                )
                TvCardSurface(onClick = onDismissAutoResumedBanner) {
                    Text("知道了", fontSize = 12.sp, modifier = Modifier.padding(horizontal = 10.dp, vertical = 5.dp))
                }
            }
        }

        // 路径与工具操作栏
        val curDriveId = selectedDriveId
        val curPinned = curDriveId != null && "$curDriveId:$currentPath" in pinnedPaths
        Row(
            modifier = Modifier.fillMaxWidth(),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.SpaceBetween
        ) {
            Text(
                text = "当前路径：$currentPath",
                color = TvPalette.TextSecondary,
                fontSize = 14.sp,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
                modifier = Modifier.weight(1f)
            )
            Row(horizontalArrangement = Arrangement.spacedBy(10.dp)) {
                if (currentPath != "/") {
                    TvCardSurface(onClick = {
                        currentPath = parentRelPath(currentPath)
                        onDismissAutoResumedBanner()
                    }) {
                        Text(
                            text = "返回上级",
                            fontSize = 13.sp,
                            modifier = Modifier.padding(horizontal = 14.dp, vertical = 8.dp)
                        )
                    }
                }
                TvCardSurface(onClick = {
                    gridMode = !gridMode
                    prefsStore.browserGridMode = gridMode
                }) {
                    Text(
                        text = if (gridMode) "海报网格" else "列表视图",
                        color = TvPalette.FocusRing,
                        fontSize = 13.sp,
                        modifier = Modifier.padding(horizontal = 14.dp, vertical = 8.dp)
                    )
                }
                TvCardSurface(onClick = { videoOnly = !videoOnly }) {
                    Text(
                        text = if (videoOnly) "仅看视频" else "显示全部",
                        color = if (videoOnly) TvPalette.FocusRing else TvPalette.TextPrimary,
                        fontSize = 13.sp,
                        modifier = Modifier.padding(horizontal = 14.dp, vertical = 8.dp)
                    )
                }
                if (curDriveId != null) {
                    val libKey = "$curDriveId:$currentPath"
                    val inLibrary = librarySources[libKey]
                    TvCardSurface(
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
                                        statusTip = "已加入影视库，前往「影视库」点击扫描即可生成海报墙"
                                        onLibraryChanged()
                                    }.onFailure { statusTip = it.message ?: "加入影视库失败" }
                                }
                            }
                        }
                    ) {
                        Text(
                            text = if (inLibrary != null) "已在影视库" else "加入影视库",
                            color = if (inLibrary != null) TvPalette.Success else TvPalette.FocusRing,
                            fontSize = 13.sp,
                            modifier = Modifier.padding(horizontal = 14.dp, vertical = 8.dp)
                        )
                    }
                }
                if (curDriveId != null && currentPath != "/") {
                    TvCardSurface(
                        onClick = {
                            togglePinFolder(
                                curDriveId,
                                currentPath,
                                currentPath.substringAfterLast('/')
                            )
                        }
                    ) {
                        Row(
                            verticalAlignment = Alignment.CenterVertically,
                            modifier = Modifier.padding(horizontal = 14.dp, vertical = 8.dp),
                            horizontalArrangement = Arrangement.spacedBy(6.dp)
                        ) {
                            Icon(
                                if (curPinned) Icons.Outlined.BookmarkRemove else Icons.Outlined.BookmarkAdd,
                                contentDescription = null,
                                tint = TvPalette.Warning,
                                modifier = Modifier.size(16.dp)
                            )
                            Text(if (curPinned) "取消常看" else "固定到首页", fontSize = 13.sp)
                        }
                    }
                }
                TvCardSurface(onClick = { localReloadTick += 1 }) {
                    Row(
                        verticalAlignment = Alignment.CenterVertically,
                        modifier = Modifier.padding(horizontal = 12.dp, vertical = 8.dp),
                        horizontalArrangement = Arrangement.spacedBy(4.dp)
                    ) {
                        Icon(Icons.Outlined.Refresh, contentDescription = null, modifier = Modifier.size(16.dp))
                        Text("刷新", fontSize = 13.sp)
                    }
                }
            }
        }

        if (statusTip != null) {
            Text(text = statusTip.orEmpty(), color = TvPalette.Success, fontSize = 13.sp)
        }
        if (errorMsg != null) {
            Text(text = errorMsg.orEmpty(), color = TvPalette.Danger, fontSize = 14.sp)
        }

        if (loading) {
            Box(modifier = Modifier.fillMaxSize(), contentAlignment = Alignment.Center) {
                CircularProgressIndicator(color = TvPalette.FocusRing)
            }
        } else if (visibleEntries.isEmpty()) {
            Box(modifier = Modifier.fillMaxSize(), contentAlignment = Alignment.Center) {
                Text(
                    text = if (videoOnly) "当前目录没有视频或文件夹（可切换「显示全部」）" else "当前目录为空",
                    color = TvPalette.TextSecondary,
                    fontSize = 16.sp
                )
            }
        } else if (gridMode) {
            LazyVerticalGrid(
                state = gridState,
                columns = GridCells.Adaptive(minSize = 216.dp),
                modifier = Modifier.fillMaxSize(),
                verticalArrangement = Arrangement.spacedBy(14.dp),
                horizontalArrangement = Arrangement.spacedBy(14.dp),
                contentPadding = PaddingValues(bottom = 24.dp)
            ) {
                items(visibleEntries, key = { it.path }) { entry ->
                    val isVideo = !entry.isDir && classifyPreviewKind(entry.name, entry.category) == PreviewKind.VIDEO
                    val meta = mediaMetaMap[entry.path]
                    val isHighlighted = highlightVideoPath == entry.path
                    val isPinnedDir = entry.isDir && curDriveId != null && "$curDriveId:${entry.path}" in pinnedPaths

                    TvCardSurface(
                        onClick = {
                            val did = selectedDriveId ?: return@TvCardSurface
                            if (entry.isDir) {
                                currentPath = entry.path
                                onDismissAutoResumedBanner()
                            } else if (isVideo) {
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
                            .height(190.dp)
                    ) {
                        Column(modifier = Modifier.fillMaxSize()) {
                            if (entry.isDir) {
                                Box(
                                    modifier = Modifier
                                        .fillMaxWidth()
                                        .height(118.dp)
                                        .background(TvPalette.SurfaceRaised),
                                    contentAlignment = Alignment.Center
                                ) {
                                    Icon(
                                        Icons.Outlined.Folder,
                                        contentDescription = null,
                                        tint = TvPalette.Warning,
                                        modifier = Modifier.size(44.dp)
                                    )
                                    if (isPinnedDir) {
                                        Box(
                                            modifier = Modifier
                                                .align(Alignment.TopEnd)
                                                .padding(8.dp)
                                                .background(TvPalette.Warning.copy(alpha = 0.2f), RoundedCornerShape(6.dp))
                                                .padding(horizontal = 7.dp, vertical = 2.dp)
                                        ) {
                                            Text("已固定", color = TvPalette.Warning, fontSize = 11.sp)
                                        }
                                    }
                                }
                                Column(
                                    modifier = Modifier
                                        .fillMaxSize()
                                        .padding(horizontal = 12.dp, vertical = 10.dp),
                                    verticalArrangement = Arrangement.SpaceBetween
                                ) {
                                    Text(
                                        text = entry.name,
                                        color = TvPalette.TextPrimary,
                                        fontSize = 14.sp,
                                        fontWeight = FontWeight.Medium,
                                        maxLines = 2,
                                        overflow = TextOverflow.Ellipsis
                                    )
                                    Text(text = "文件夹 · 长按固定", color = TvPalette.TextMuted, fontSize = 11.sp)
                                }
                            } else if (isVideo) {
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
                                val topBadgeColor = if (completed && !isHighlighted) TvPalette.Success else TvPalette.FocusRing
                                val brPill = when {
                                    durSec > 0 -> formatMediaDuration((durSec * 1000).toLong())
                                    entry.size > 0L -> formatByteSize(entry.size)
                                    else -> null
                                }
                                TvCinemaPosterArtwork(
                                    apiClient = apiClient,
                                    thumbnailCacheManager = thumbnailCacheManager,
                                    driveId = curDriveId.orEmpty(),
                                    posterPath = posterPath,
                                    titleSeed = entry.name,
                                    episodeBadge = parsed.episodeBadge,
                                    qualityTags = parsed.qualityTags,
                                    topLeftPill = topBadge,
                                    topLeftAccent = topBadgeColor,
                                    bottomRightPill = brPill,
                                    progressRatio = ratio,
                                    modifier = Modifier.height(118.dp)
                                )
                                Column(
                                    modifier = Modifier
                                        .fillMaxSize()
                                        .padding(horizontal = 12.dp, vertical = 9.dp),
                                    verticalArrangement = Arrangement.SpaceBetween
                                ) {
                                    Text(
                                        text = parsed.displayTitle,
                                        color = TvPalette.TextPrimary,
                                        fontSize = 14.sp,
                                        fontWeight = FontWeight.Medium,
                                        maxLines = 1,
                                        overflow = TextOverflow.Ellipsis
                                    )
                                    val metaLine = when {
                                        completed -> "已看完"
                                        durSec > 0 && posSec >= 3.0 -> "看到 ${formatMediaDuration((posSec * 1000).toLong())}"
                                        parsed.qualityTags.isNotEmpty() -> parsed.qualityTags.joinToString(" · ")
                                        entry.size > 0L -> formatByteSize(entry.size)
                                        else -> "视频"
                                    }
                                    Text(
                                        text = metaLine,
                                        color = if (completed) TvPalette.Success else TvPalette.TextSecondary,
                                        fontSize = 11.sp,
                                        maxLines = 1,
                                        overflow = TextOverflow.Ellipsis
                                    )
                                }
                            } else {
                                Box(
                                    modifier = Modifier
                                        .fillMaxWidth()
                                        .height(118.dp)
                                        .background(TvPalette.SurfaceRaised),
                                    contentAlignment = Alignment.Center
                                ) {
                                    Icon(
                                        Icons.AutoMirrored.Outlined.InsertDriveFile,
                                        contentDescription = null,
                                        tint = TvPalette.TextSecondary,
                                        modifier = Modifier.size(38.dp)
                                    )
                                }
                                Column(
                                    modifier = Modifier
                                        .fillMaxSize()
                                        .padding(horizontal = 12.dp, vertical = 10.dp),
                                    verticalArrangement = Arrangement.SpaceBetween
                                ) {
                                    Text(
                                        text = entry.name,
                                        color = TvPalette.TextPrimary,
                                        fontSize = 14.sp,
                                        maxLines = 1,
                                        overflow = TextOverflow.Ellipsis
                                    )
                                    Text(
                                        text = if (entry.size > 0L) formatByteSize(entry.size) else "文件",
                                        color = TvPalette.TextMuted,
                                        fontSize = 11.sp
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
                contentPadding = PaddingValues(bottom = 24.dp)
            ) {
                items(visibleEntries, key = { it.path }) { entry ->
                    val isVideo = !entry.isDir && classifyPreviewKind(entry.name, entry.category) == PreviewKind.VIDEO
                    val meta = mediaMetaMap[entry.path]
                    val isHighlighted = highlightVideoPath == entry.path
                    val parsed = remember(entry.name, isVideo) { if (isVideo) parseTvVideoTitle(entry.name) else null }

                    TvCardSurface(
                        onClick = {
                            val did = selectedDriveId ?: return@TvCardSurface
                            if (entry.isDir) {
                                currentPath = entry.path
                                onDismissAutoResumedBanner()
                            } else if (isVideo) {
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
                        modifier = Modifier.fillMaxWidth()
                    ) {
                        Row(
                            modifier = Modifier
                                .fillMaxWidth()
                                .padding(horizontal = 18.dp, vertical = 14.dp),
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
                            Column(modifier = Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                                Text(
                                    text = parsed?.displayTitle ?: entry.name,
                                    color = TvPalette.TextPrimary,
                                    fontSize = 16.sp,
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
                                            fontSize = 12.sp,
                                            maxLines = 1,
                                            overflow = TextOverflow.Ellipsis
                                        )
                                    }
                                }
                            }
                            if (isHighlighted) {
                                Text("上次看到", color = TvPalette.FocusRing, fontSize = 12.sp, fontWeight = FontWeight.Medium)
                            }
                            if (entry.isDir && curDriveId != null && "$curDriveId:${entry.path}" in pinnedPaths) {
                                Text("已固定", color = TvPalette.Warning, fontSize = 12.sp)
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
                                    fontSize = 12.sp
                                )
                            } else if (!entry.isDir && entry.size > 0L) {
                                Text(
                                    text = formatByteSize(entry.size),
                                    color = TvPalette.TextSecondary,
                                    fontSize = 13.sp
                                )
                            }
                        }
                    }
                }
            }
        }
    }
}
