package io.rockpan.tv.ui.screens

import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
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
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.outlined.Add
import androidx.compose.material.icons.outlined.Cloud
import androidx.compose.material.icons.outlined.Folder
import androidx.compose.material.icons.outlined.PlayCircleOutline
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.Icon
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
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
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import coil3.compose.AsyncImage
import io.rockpan.app.data.api.RockPanApiClient
import io.rockpan.app.data.cache.ThumbnailCacheManager
import io.rockpan.app.data.model.DriveEntityDto
import io.rockpan.app.data.model.DriveFileEntryDto
import io.rockpan.app.data.model.MediaLibraryItemDto
import io.rockpan.app.data.model.QuickAccessItemDto
import io.rockpan.app.data.model.QuickAccessOrderKeyDto
import io.rockpan.app.data.model.RecentMediaProgressItemDto
import io.rockpan.app.ui.screens.files.parentRelPath
import io.rockpan.app.ui.screens.preview.formatMediaDuration
import io.rockpan.app.utils.formatByteSize
import io.rockpan.tv.TvLastWatchedLocation
import io.rockpan.tv.collectTvSiblingVideos
import io.rockpan.tv.data.TvPrefsStore
import io.rockpan.tv.filterTvFavoriteFolders
import io.rockpan.tv.findTvPosterForVideo
import io.rockpan.tv.formatTvRemainingText
import io.rockpan.tv.friendlyTvDriverName
import io.rockpan.tv.isWholeDriveEncrypted
import io.rockpan.tv.moveFavoriteFolder
import io.rockpan.tv.parseTvVideoTitle
import io.rockpan.tv.pinFavoriteFolderToTop
import io.rockpan.tv.resolveAutoResumeTarget
import io.rockpan.tv.sortFavoriteFoldersByDrive
import io.rockpan.tv.sortFavoriteFoldersByName
import io.rockpan.tv.ui.TvCardSurface
import io.rockpan.tv.ui.TvPrimaryButton
import io.rockpan.tv.ui.theme.TvOverscanPadding
import io.rockpan.tv.ui.theme.TvPalette
import kotlinx.coroutines.async
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.launch
import kotlin.math.abs

private val CINEMA_GRADIENTS: List<List<Color>> = listOf(
    listOf(Color(0xFF1E293B), Color(0xFF312E81)),
    listOf(Color(0xFF0F2942), Color(0xFF1E3A5F)),
    listOf(Color(0xFF142F33), Color(0xFF1E3A4A)),
    listOf(Color(0xFF2B1D38), Color(0xFF1E2438))
)

@Composable
internal fun TvCinemaPosterArtwork(
    apiClient: RockPanApiClient,
    thumbnailCacheManager: ThumbnailCacheManager,
    driveId: String,
    posterPath: String,
    titleSeed: String,
    episodeBadge: String?,
    qualityTags: List<String>,
    topLeftPill: String? = null,
    topLeftAccent: Color = TvPalette.FocusRing,
    bottomRightPill: String? = null,
    progressRatio: Float? = null,
    modifier: Modifier = Modifier
) {
    val gradIdx = remember(titleSeed) { abs(titleSeed.hashCode()) % CINEMA_GRADIENTS.size }
    val backdropColors = CINEMA_GRADIENTS[gradIdx]

    Box(
        modifier = modifier
            .fillMaxWidth()
            .background(Brush.linearGradient(backdropColors))
    ) {
        if (posterPath.isNotBlank()) {
            val thumbUrl = remember(driveId, posterPath) {
                apiClient.buildThumbnailUrl(driveId, posterPath, widthPx = 480)
            }
            val loader = remember(thumbnailCacheManager) {
                thumbnailCacheManager.imageLoaderFor(isCryptScope = false)
            }
            AsyncImage(
                model = thumbUrl,
                imageLoader = loader,
                contentDescription = titleSeed,
                contentScale = ContentScale.Crop,
                modifier = Modifier.fillMaxSize()
            )
            Box(
                modifier = Modifier
                    .fillMaxSize()
                    .background(
                        Brush.verticalGradient(
                            colors = listOf(Color.Black.copy(alpha = 0.25f), Color.Black.copy(alpha = 0.72f))
                        )
                    )
            )
        } else {
            Column(
                modifier = Modifier
                    .align(Alignment.Center)
                    .padding(horizontal = 12.dp),
                horizontalAlignment = Alignment.CenterHorizontally,
                verticalArrangement = Arrangement.spacedBy(6.dp)
            ) {
                if (!episodeBadge.isNullOrBlank()) {
                    Text(
                        text = episodeBadge,
                        color = Color.White.copy(alpha = 0.92f),
                        fontSize = 22.sp,
                        fontWeight = FontWeight.Bold,
                        maxLines = 1
                    )
                } else {
                    Icon(
                        imageVector = Icons.Outlined.PlayCircleOutline,
                        contentDescription = null,
                        tint = Color.White.copy(alpha = 0.7f),
                        modifier = Modifier.size(34.dp)
                    )
                }
                if (qualityTags.isNotEmpty()) {
                    Row(horizontalArrangement = Arrangement.spacedBy(5.dp)) {
                        qualityTags.take(3).forEach { tag ->
                            Box(
                                modifier = Modifier
                                    .background(Color.Black.copy(alpha = 0.48f), RoundedCornerShape(4.dp))
                                    .padding(horizontal = 6.dp, vertical = 2.dp)
                            ) {
                                Text(
                                    text = tag,
                                    color = TvPalette.FocusRing,
                                    fontSize = 10.sp,
                                    fontWeight = FontWeight.SemiBold
                                )
                            }
                        }
                    }
                }
            }
        }

        if (!topLeftPill.isNullOrBlank()) {
            Box(
                modifier = Modifier
                    .align(Alignment.TopStart)
                    .padding(8.dp)
                    .background(Color.Black.copy(alpha = 0.68f), RoundedCornerShape(6.dp))
                    .padding(horizontal = 7.dp, vertical = 3.dp)
            ) {
                Text(
                    text = topLeftPill,
                    color = topLeftAccent,
                    fontSize = 11.sp,
                    fontWeight = FontWeight.Medium,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis
                )
            }
        }

        if (!bottomRightPill.isNullOrBlank()) {
            Box(
                modifier = Modifier
                    .align(Alignment.BottomEnd)
                    .padding(8.dp)
                    .background(Color.Black.copy(alpha = 0.72f), RoundedCornerShape(6.dp))
                    .padding(horizontal = 7.dp, vertical = 2.dp)
            ) {
                Text(
                    text = bottomRightPill,
                    color = Color.White,
                    fontSize = 11.sp,
                    fontWeight = FontWeight.Medium,
                    maxLines = 1
                )
            }
        }

        if (progressRatio != null) {
            LinearProgressIndicator(
                progress = { progressRatio.coerceIn(0f, 1f) },
                modifier = Modifier
                    .align(Alignment.BottomCenter)
                    .fillMaxWidth()
                    .height(3.5.dp),
                color = TvPalette.FocusRing,
                trackColor = Color.White.copy(alpha = 0.22f)
            )
        }
    }
}

@Composable
fun TvHomeScreen(
    apiClient: RockPanApiClient,
    thumbnailCacheManager: ThumbnailCacheManager,
    prefsStore: TvPrefsStore,
    refreshTick: Int,
    updateNoticeVersion: String? = null,
    onOpenSettings: () -> Unit = {},
    onOpenDrive: (driveId: String, path: String) -> Unit,
    onOpenLibrary: () -> Unit = {},
    onOpenLibraryItem: (itemId: String) -> Unit = {},
    onAddDrive: () -> Unit,
    onPlayVideo: (driveId: String, videos: List<DriveFileEntryDto>, index: Int, posterByPath: Map<String, String>) -> Unit
) {
    val scope = rememberCoroutineScope()
    var loading by remember { mutableStateOf(true) }
    var errorMsg by remember { mutableStateOf<String?>(null) }
    var statusTip by remember { mutableStateOf<String?>(null) }
    var drives by remember { mutableStateOf<List<DriveEntityDto>>(emptyList()) }
    var recents by remember { mutableStateOf<List<RecentMediaProgressItemDto>>(emptyList()) }
    var libraryHighlights by remember { mutableStateOf<List<MediaLibraryItemDto>>(emptyList()) }
    var favFolders by remember { mutableStateOf<List<QuickAccessItemDto>>(emptyList()) }
    var manageFavSort by remember { mutableStateOf(false) }
    var launchingKey by remember { mutableStateOf<String?>(null) }
    var pendingRecentAction by remember { mutableStateOf<RecentMediaProgressItemDto?>(null) }
    var lastResumeTarget by remember { mutableStateOf<TvLastWatchedLocation?>(null) }
    var localReloadTick by remember { mutableStateOf(0) }

    LaunchedEffect(apiClient, refreshTick, localReloadTick) {
        loading = true
        errorMsg = null
        try {
            coroutineScope {
                val drivesDef = async { apiClient.listDrives() }
                val recentDef = async { runCatching { apiClient.getRecentMediaProgress(16) }.getOrNull() }
                val qaDef = async { runCatching { apiClient.getQuickAccess() }.getOrNull() }
                val libDef = async { runCatching { apiClient.getMediaLibrary() }.getOrNull() }
                val visibleDrives = drivesDef.await().drives.filter {
                    !it.isTempShare && !isWholeDriveEncrypted(it.crypt.enabled, it.crypt.scopePrefix)
                }
                drives = visibleDrives
                val visibleIds = visibleDrives.map { it.id }.toSet()
                recents = recentDef.await()?.items.orEmpty().filter { it.driveId in visibleIds }
                val libRes = libDef.await()
                libraryHighlights = if (libRes != null) {
                    (libRes.series + libRes.movies).take(10)
                } else {
                    emptyList()
                }
                favFolders = filterTvFavoriteFolders(qaDef.await()?.favorites.orEmpty())
                    .filter { it.driveId in visibleIds }
                lastResumeTarget = resolveAutoResumeTarget(
                    autoOpenEnabled = true,
                    lastLocation = prefsStore.getLastWatched(),
                    visibleDrives = visibleDrives
                )
            }
        } catch (err: Exception) {
            errorMsg = err.message ?: "加载首页数据失败"
        } finally {
            loading = false
        }
    }

    fun launchRecentWithSiblings(item: RecentMediaProgressItemDto) {
        val key = "${item.driveId}:${item.path}"
        if (launchingKey != null) return
        launchingKey = key
        scope.launch {
            try {
                val dirPath = parentRelPath(item.path)
                val dirEntries = runCatching { apiClient.listDriveFiles(item.driveId, dirPath).entries }
                    .getOrNull()
                    .orEmpty()
                val siblings = collectTvSiblingVideos(dirEntries)
                if (siblings.isNotEmpty()) {
                    val idx = siblings.indexOfFirst { it.path == item.path }
                    val posters = buildMap {
                        siblings.forEach { v ->
                            val found = findTvPosterForVideo(v, dirEntries)?.path.orEmpty()
                            if (found.isNotBlank()) put(v.path, found)
                        }
                        if (item.posterPath.isNotBlank() && !containsKey(item.path)) {
                            put(item.path, item.posterPath)
                        }
                    }
                    if (idx >= 0) {
                        onPlayVideo(item.driveId, siblings, idx, posters)
                    } else {
                        val fallbackEntry = DriveFileEntryDto(
                            name = item.fileName,
                            path = item.path,
                            isDir = false,
                            category = "video"
                        )
                        onPlayVideo(
                            item.driveId,
                            listOf(fallbackEntry),
                            0,
                            if (item.posterPath.isNotBlank()) mapOf(item.path to item.posterPath) else emptyMap()
                        )
                    }
                } else {
                    val fallbackEntry = DriveFileEntryDto(
                        name = item.fileName,
                        path = item.path,
                        isDir = false,
                        category = "video"
                    )
                    onPlayVideo(
                        item.driveId,
                        listOf(fallbackEntry),
                        0,
                        if (item.posterPath.isNotBlank()) mapOf(item.path to item.posterPath) else emptyMap()
                    )
                }
            } finally {
                launchingKey = null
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
            }.onFailure {
                favFolders = prev
                statusTip = it.message ?: "保存排序失败"
            }
        }
    }

    pendingRecentAction?.let { item ->
        val parsed = parseTvVideoTitle(item.fileName)
        AlertDialog(
            onDismissRequest = { pendingRecentAction = null },
            title = { Text(parsed.displayTitle, maxLines = 2, overflow = TextOverflow.Ellipsis) },
            text = { Text("${item.driveLabel} · ${parentRelPath(item.path)}") },
            confirmButton = {
                TextButton(onClick = {
                    pendingRecentAction = null
                    launchRecentWithSiblings(item)
                }) { Text("立即播放") }
            },
            dismissButton = {
                Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    TextButton(onClick = {
                        pendingRecentAction = null
                        onOpenDrive(item.driveId, parentRelPath(item.path))
                    }) { Text("打开所在目录") }
                    TextButton(onClick = {
                        pendingRecentAction = null
                        scope.launch {
                            runCatching {
                                apiClient.saveMediaProgress(item.driveId, item.path, 0.0, item.durationSec, item.posterPath)
                            }.onSuccess {
                                recents = recents.filterNot { it.driveId == item.driveId && it.path == item.path }
                                statusTip = "已从继续观看移除"
                            }.onFailure {
                                statusTip = it.message ?: "移除失败"
                            }
                        }
                    }) { Text("从继续观看移除", color = TvPalette.Danger) }
                    TextButton(onClick = { pendingRecentAction = null }) { Text("取消") }
                }
            }
        )
    }

    if (loading && drives.isEmpty()) {
        Box(modifier = Modifier.fillMaxSize(), contentAlignment = Alignment.Center) {
            CircularProgressIndicator(color = TvPalette.FocusRing)
        }
        return
    }

    LazyColumn(
        modifier = Modifier.fillMaxSize(),
        contentPadding = TvOverscanPadding,
        verticalArrangement = Arrangement.spacedBy(26.dp)
    ) {
        item {
            Row(
                modifier = Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.SpaceBetween,
                verticalAlignment = Alignment.CenterVertically
            ) {
                Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
                    Text(
                        text = "RockPan 客厅影院",
                        color = TvPalette.TextPrimary,
                        fontSize = 28.sp,
                        fontWeight = FontWeight.Bold
                    )
                    Text(
                        text = "遥控器直达网盘视频，自动续播、海报墙与清晰度回退",
                        color = TvPalette.TextSecondary,
                        fontSize = 14.sp
                    )
                }
                Row(horizontalArrangement = Arrangement.spacedBy(10.dp), verticalAlignment = Alignment.CenterVertically) {
                    val resume = lastResumeTarget
                    if (resume != null) {
                        TvCardSurface(onClick = { onOpenDrive(resume.driveId, resume.dirPath) }) {
                            Text(
                                text = "回到上次目录",
                                color = TvPalette.FocusRing,
                                fontSize = 14.sp,
                                modifier = Modifier.padding(horizontal = 16.dp, vertical = 10.dp)
                            )
                        }
                    }
                    TvCardSurface(onClick = onOpenLibrary) {
                        Text(
                            text = "进入影视库",
                            color = TvPalette.FocusRing,
                            fontSize = 14.sp,
                            modifier = Modifier.padding(horizontal = 16.dp, vertical = 10.dp)
                        )
                    }
                    TvPrimaryButton(label = "+ 添加网盘", onClick = onAddDrive)
                }
            }
        }

        if (!updateNoticeVersion.isNullOrBlank()) {
            item {
                TvCardSurface(
                    onClick = onOpenSettings,
                    modifier = Modifier.fillMaxWidth()
                ) {
                    Row(
                        modifier = Modifier
                            .fillMaxWidth()
                            .padding(horizontal = 20.dp, vertical = 14.dp),
                        horizontalArrangement = Arrangement.SpaceBetween,
                        verticalAlignment = Alignment.CenterVertically
                    ) {
                        Text(
                            text = "发现 RockPan TV 新版本 $updateNoticeVersion",
                            color = TvPalette.FocusRing,
                            fontSize = 15.sp,
                            fontWeight = FontWeight.SemiBold
                        )
                        Text(
                            text = "按确定前往设置扫码升级",
                            color = TvPalette.TextSecondary,
                            fontSize = 13.sp
                        )
                    }
                }
            }
        }

        if (statusTip != null) {
            item { Text(statusTip.orEmpty(), color = TvPalette.Success, fontSize = 14.sp) }
        }
        if (errorMsg != null) {
            item { Text(errorMsg.orEmpty(), color = TvPalette.Danger, fontSize = 15.sp) }
        }

        if (drives.isEmpty()) {
            item {
                Box(
                    modifier = Modifier
                        .fillMaxWidth()
                        .background(TvPalette.Surface, RoundedCornerShape(18.dp))
                        .padding(36.dp)
                ) {
                    Column(verticalArrangement = Arrangement.spacedBy(12.dp)) {
                        Text(
                            text = "尚未连接任何网盘",
                            color = TvPalette.TextPrimary,
                            fontSize = 22.sp,
                            fontWeight = FontWeight.SemiBold
                        )
                        Text(
                            text = "支持百度 / 天翼 / 夸克 / UC / 联通大屏扫码直登，或用手机局域网导入 .rpbak 备份。",
                            color = TvPalette.TextSecondary,
                            fontSize = 15.sp
                        )
                        Spacer(modifier = Modifier.height(6.dp))
                        TvPrimaryButton(label = "添加第一个网盘", onClick = onAddDrive)
                    }
                }
            }
            return@LazyColumn
        }

        if (recents.isNotEmpty()) {
            item {
                SectionHeading("继续观看")
                Spacer(modifier = Modifier.height(12.dp))
                LazyRow(
                    horizontalArrangement = Arrangement.spacedBy(16.dp),
                    contentPadding = PaddingValues(end = 16.dp)
                ) {
                    items(recents, key = { "${it.driveId}:${it.path}" }) { item ->
                        val parsed = remember(item.fileName) { parseTvVideoTitle(item.fileName) }
                        val ratio = if (item.durationSec > 0) {
                            (item.positionSec / item.durationSec).toFloat().coerceIn(0f, 1f)
                        } else {
                            0f
                        }
                        val posText = formatMediaDuration((item.positionSec * 1000).toLong())
                        val remText = formatTvRemainingText(item.positionSec, item.durationSec)
                        val durPill = if (item.durationSec > 0) {
                            formatMediaDuration((item.durationSec * 1000).toLong())
                        } else {
                            null
                        }
                        TvCardSurface(
                            onClick = { launchRecentWithSiblings(item) },
                            onLongClick = { pendingRecentAction = item },
                            modifier = Modifier
                                .width(304.dp)
                                .height(192.dp)
                        ) {
                            Column(modifier = Modifier.fillMaxSize()) {
                                TvCinemaPosterArtwork(
                                    apiClient = apiClient,
                                    thumbnailCacheManager = thumbnailCacheManager,
                                    driveId = item.driveId,
                                    posterPath = item.posterPath,
                                    titleSeed = item.fileName,
                                    episodeBadge = parsed.episodeBadge,
                                    qualityTags = parsed.qualityTags,
                                    topLeftPill = item.driveLabel,
                                    topLeftAccent = Color.White,
                                    bottomRightPill = durPill,
                                    progressRatio = ratio,
                                    modifier = Modifier.height(114.dp)
                                )
                                Column(
                                    modifier = Modifier
                                        .fillMaxSize()
                                        .padding(horizontal = 14.dp, vertical = 10.dp),
                                    verticalArrangement = Arrangement.SpaceBetween
                                ) {
                                    Text(
                                        text = parsed.displayTitle,
                                        color = TvPalette.TextPrimary,
                                        fontSize = 15.sp,
                                        fontWeight = FontWeight.Medium,
                                        maxLines = 1,
                                        overflow = TextOverflow.Ellipsis
                                    )
                                    val subLine = if (item.durationSec > 0) {
                                        "看到 $posText · $remText"
                                    } else {
                                        remText
                                    }
                                    Text(
                                        text = if (launchingKey == "${item.driveId}:${item.path}") "正在加载剧集…" else subLine,
                                        color = TvPalette.TextSecondary,
                                        fontSize = 12.sp,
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

        if (libraryHighlights.isNotEmpty()) {
            item {
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.SpaceBetween,
                    verticalAlignment = Alignment.CenterVertically
                ) {
                    SectionHeading("影视库精选")
                    TvCardSurface(onClick = onOpenLibrary) {
                        Text(
                            text = "查看全部",
                            color = TvPalette.FocusRing,
                            fontSize = 13.sp,
                            modifier = Modifier.padding(horizontal = 14.dp, vertical = 7.dp)
                        )
                    }
                }
                Spacer(modifier = Modifier.height(12.dp))
                LazyRow(
                    horizontalArrangement = Arrangement.spacedBy(14.dp),
                    contentPadding = PaddingValues(end = 16.dp)
                ) {
                    items(libraryHighlights, key = { it.id }) { libItem ->
                        TvVerticalPosterCard(
                            apiClient = apiClient,
                            thumbnailCacheManager = thumbnailCacheManager,
                            item = libItem,
                            onClick = { onOpenLibraryItem(libItem.id) },
                            modifier = Modifier.width(156.dp)
                        )
                    }
                }
            }
        }

        if (favFolders.isNotEmpty()) {
            item {
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.SpaceBetween,
                    verticalAlignment = Alignment.CenterVertically
                ) {
                    SectionHeading("常看目录")
                    TvCardSurface(onClick = { manageFavSort = !manageFavSort }) {
                        Text(
                            text = if (manageFavSort) "完成排序" else "排序管理",
                            color = if (manageFavSort) TvPalette.FocusRing else TvPalette.TextSecondary,
                            fontSize = 13.sp,
                            modifier = Modifier.padding(horizontal = 14.dp, vertical = 7.dp)
                        )
                    }
                }
                Spacer(modifier = Modifier.height(12.dp))
                if (manageFavSort) {
                    Column(
                        modifier = Modifier
                            .fillMaxWidth()
                            .background(TvPalette.Surface, RoundedCornerShape(16.dp))
                            .padding(16.dp),
                        verticalArrangement = Arrangement.spacedBy(10.dp)
                    ) {
                        Row(horizontalArrangement = Arrangement.spacedBy(10.dp)) {
                            TvCardSurface(onClick = {
                                persistFavoriteOrder(sortFavoriteFoldersByName(favFolders), "已按名称 A→Z 排序")
                            }) {
                                Text("按名称 A→Z", fontSize = 13.sp, modifier = Modifier.padding(horizontal = 14.dp, vertical = 8.dp))
                            }
                            TvCardSurface(onClick = {
                                persistFavoriteOrder(sortFavoriteFoldersByDrive(favFolders), "已按网盘分组排序")
                            }) {
                                Text("按网盘分组", fontSize = 13.sp, modifier = Modifier.padding(horizontal = 14.dp, vertical = 8.dp))
                            }
                            TvPrimaryButton(label = "完成", onClick = { manageFavSort = false })
                        }
                        favFolders.forEachIndexed { idx, folder ->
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
                                    modifier = Modifier.size(20.dp)
                                )
                                Column(modifier = Modifier.weight(1f)) {
                                    Text(
                                        text = "${idx + 1}. ${folder.name.ifBlank { folder.path }}",
                                        color = TvPalette.TextPrimary,
                                        fontSize = 15.sp,
                                        maxLines = 1,
                                        overflow = TextOverflow.Ellipsis
                                    )
                                    Text(
                                        text = folder.driveName.ifBlank { folder.driveTitle },
                                        color = TvPalette.TextSecondary,
                                        fontSize = 12.sp
                                    )
                                }
                                if (idx > 0) {
                                    TvCardSurface(onClick = {
                                        persistFavoriteOrder(moveFavoriteFolder(favFolders, idx, idx - 1), "已上移")
                                    }) {
                                        Text("上移", fontSize = 12.sp, modifier = Modifier.padding(horizontal = 10.dp, vertical = 6.dp))
                                    }
                                    TvCardSurface(onClick = {
                                        persistFavoriteOrder(pinFavoriteFolderToTop(favFolders, idx), "已置顶")
                                    }) {
                                        Text("置顶", fontSize = 12.sp, modifier = Modifier.padding(horizontal = 10.dp, vertical = 6.dp))
                                    }
                                }
                                if (idx < favFolders.lastIndex) {
                                    TvCardSurface(onClick = {
                                        persistFavoriteOrder(moveFavoriteFolder(favFolders, idx, idx + 1), "已下移")
                                    }) {
                                        Text("下移", fontSize = 12.sp, modifier = Modifier.padding(horizontal = 10.dp, vertical = 6.dp))
                                    }
                                }
                                TvCardSurface(onClick = {
                                    scope.launch {
                                        runCatching { apiClient.removeFavorite(folder.driveId, folder.path) }
                                            .onSuccess {
                                                favFolders = favFolders.filterNot {
                                                    it.driveId == folder.driveId && it.path == folder.path
                                                }
                                                statusTip = "已移除「${folder.name}」"
                                                localReloadTick += 1
                                            }
                                            .onFailure { statusTip = it.message ?: "移除失败" }
                                    }
                                }) {
                                    Text(
                                        "移除",
                                        color = TvPalette.Danger,
                                        fontSize = 12.sp,
                                        modifier = Modifier.padding(horizontal = 10.dp, vertical = 6.dp)
                                    )
                                }
                            }
                        }
                    }
                } else {
                    LazyRow(
                        horizontalArrangement = Arrangement.spacedBy(16.dp),
                        contentPadding = PaddingValues(end = 16.dp)
                    ) {
                        itemsIndexed(favFolders, key = { _, f -> "${f.driveId}:${f.path}" }) { _, folder ->
                            TvCardSurface(
                                onClick = { onOpenDrive(folder.driveId, folder.path) },
                                onLongClick = { manageFavSort = true },
                                modifier = Modifier
                                    .width(220.dp)
                                    .height(100.dp)
                            ) {
                                Column(
                                    modifier = Modifier
                                        .fillMaxSize()
                                        .padding(16.dp),
                                    verticalArrangement = Arrangement.SpaceBetween
                                ) {
                                    Icon(
                                        Icons.Outlined.Folder,
                                        contentDescription = null,
                                        tint = TvPalette.Warning,
                                        modifier = Modifier.size(24.dp)
                                    )
                                    Column {
                                        Text(
                                            text = folder.name.ifBlank { folder.path },
                                            color = TvPalette.TextPrimary,
                                            fontSize = 15.sp,
                                            fontWeight = FontWeight.Medium,
                                            maxLines = 1,
                                            overflow = TextOverflow.Ellipsis
                                        )
                                        Text(
                                            text = folder.driveName.ifBlank { folder.driveTitle },
                                            color = TvPalette.TextSecondary,
                                            fontSize = 12.sp,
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

        item {
            SectionHeading("我的网盘")
            Spacer(modifier = Modifier.height(12.dp))
            LazyRow(
                horizontalArrangement = Arrangement.spacedBy(16.dp),
                contentPadding = PaddingValues(end = 16.dp)
            ) {
                items(drives, key = { it.id }) { drive ->
                    TvCardSurface(
                        onClick = { onOpenDrive(drive.id, "/") },
                        modifier = Modifier
                            .width(236.dp)
                            .height(118.dp)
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
                                    Icons.Outlined.Cloud,
                                    contentDescription = null,
                                    tint = TvPalette.FocusRing,
                                    modifier = Modifier.size(24.dp)
                                )
                                Text(
                                    text = if (drive.status == "error") "异常" else "在线",
                                    color = if (drive.status == "error") TvPalette.Danger else TvPalette.Success,
                                    fontSize = 12.sp
                                )
                            }
                            Column(verticalArrangement = Arrangement.spacedBy(2.dp)) {
                                Text(
                                    text = drive.name.ifBlank { friendlyTvDriverName(drive.driver) },
                                    color = TvPalette.TextPrimary,
                                    fontSize = 16.sp,
                                    fontWeight = FontWeight.SemiBold,
                                    maxLines = 1,
                                    overflow = TextOverflow.Ellipsis
                                )
                                val quotaText = if (drive.quota.total > 0) {
                                    "${formatByteSize(drive.quota.used)} / ${formatByteSize(drive.quota.total)}"
                                } else {
                                    friendlyTvDriverName(drive.driver)
                                }
                                Text(
                                    text = quotaText,
                                    color = TvPalette.TextSecondary,
                                    fontSize = 12.sp,
                                    maxLines = 1,
                                    overflow = TextOverflow.Ellipsis
                                )
                            }
                        }
                    }
                }
                item {
                    TvCardSurface(
                        onClick = onAddDrive,
                        modifier = Modifier
                            .width(180.dp)
                            .height(118.dp)
                    ) {
                        Column(
                            modifier = Modifier
                                .fillMaxSize()
                                .padding(16.dp),
                            horizontalAlignment = Alignment.CenterHorizontally,
                            verticalArrangement = Arrangement.Center
                        ) {
                            Icon(
                                Icons.Outlined.Add,
                                contentDescription = null,
                                tint = TvPalette.TextSecondary,
                                modifier = Modifier.size(28.dp)
                            )
                            Spacer(modifier = Modifier.height(6.dp))
                            Text(
                                text = "添加网盘",
                                color = TvPalette.TextSecondary,
                                fontSize = 14.sp
                            )
                        }
                    }
                }
            }
        }
    }
}

@Composable
private fun SectionHeading(text: String) {
    Text(
        text = text,
        color = TvPalette.TextPrimary,
        fontSize = 20.sp,
        fontWeight = FontWeight.SemiBold
    )
}
