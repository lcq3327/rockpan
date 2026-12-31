package io.rockpan.tv.ui.screens

import androidx.activity.compose.BackHandler
import androidx.compose.animation.Crossfade
import androidx.compose.animation.animateColorAsState
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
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
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.outlined.CheckCircle
import androidx.compose.material.icons.outlined.Folder
import androidx.compose.material.icons.outlined.Movie
import androidx.compose.material.icons.outlined.PlayArrow
import androidx.compose.material.icons.outlined.Refresh
import androidx.compose.material.icons.outlined.VideoLibrary
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.Icon
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.Text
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
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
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
import io.rockpan.app.data.model.DriveFileEntryDto
import io.rockpan.app.data.model.MediaContinueWatchingDto
import io.rockpan.app.data.model.MediaLibraryItemDto
import io.rockpan.app.data.model.MediaLibraryResponseDto
import io.rockpan.app.data.model.MediaLibrarySourceCreateRequest
import io.rockpan.app.data.model.QuickAccessItemDto
import io.rockpan.app.ui.screens.files.parentRelPath
import io.rockpan.app.ui.screens.preview.formatMediaDuration
import io.rockpan.tv.buildTvSeasonLabel
import io.rockpan.tv.collectTvSeasonPlaybackPayload
import io.rockpan.tv.collectTvSiblingVideos
import io.rockpan.tv.filterTvFavoriteFolders
import io.rockpan.tv.findTvPosterForVideo
import io.rockpan.tv.formatTvLibraryScanTime
import io.rockpan.tv.formatTvRatingBadge
import io.rockpan.tv.formatTvRemainingText
import io.rockpan.tv.isWholeDriveEncrypted
import io.rockpan.tv.resolveTvSeriesPrimaryAction
import io.rockpan.tv.ui.TvCardSurface
import io.rockpan.tv.ui.TvPrimaryButton
import io.rockpan.tv.ui.theme.TvOverscanPadding
import io.rockpan.tv.ui.theme.TvPalette
import kotlinx.coroutines.async
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import kotlin.math.abs

private val POSTER_GRADIENTS: List<List<Color>> = listOf(
    listOf(Color(0xFF1F2937), Color(0xFF312E81)),
    listOf(Color(0xFF0F2942), Color(0xFF1E3A5F)),
    listOf(Color(0xFF132A2E), Color(0xFF1F4046)),
    listOf(Color(0xFF2D1B36), Color(0xFF1E2235))
)

@Composable
internal fun TvVerticalPosterCard(
    apiClient: RockPanApiClient,
    thumbnailCacheManager: ThumbnailCacheManager,
    item: MediaLibraryItemDto,
    onClick: () -> Unit,
    modifier: Modifier = Modifier,
    onFocused: (() -> Unit)? = null
) {
    var cardFocused by remember { mutableStateOf(false) }
    val titleColor by animateColorAsState(
        targetValue = if (cardFocused) TvPalette.FocusRing else TvPalette.TextPrimary,
        label = "posterTitleColor"
    )
    val gradIdx = remember(item.id) { abs(item.id.hashCode()) % POSTER_GRADIENTS.size }
    val ratingText = formatTvRatingBadge(item.rating)
    val badgeTopRight = when {
        item.kind == "series" && item.watchedEpisodes > 0 -> "已看 ${item.watchedEpisodes}/${item.totalEpisodes}"
        item.kind == "series" && item.totalEpisodes > 0 -> "共 ${item.totalEpisodes} 集"
        item.kind == "movie" && item.completed -> "已看完"
        else -> ""
    }
    val subMeta = buildString {
        if (item.year > 0) append("${item.year} · ")
        if (item.driveIds.size > 1) append("跨 ${item.driveIds.size} 盘")
        else append(item.driveLabel.ifBlank { "网盘" })
    }

    TvCardSurface(
        onClick = onClick,
        modifier = modifier,
        focusedScale = 1.06f,
        onFocusChanged = { focused ->
            cardFocused = focused
            if (focused) onFocused?.invoke()
        }
    ) {
        Column(modifier = Modifier.fillMaxWidth()) {
            Box(
                modifier = Modifier
                    .fillMaxWidth()
                    .aspectRatio(2f / 3f)
                    .background(Brush.verticalGradient(POSTER_GRADIENTS[gradIdx]))
            ) {
                if (item.posterPath.isNotBlank()) {
                    val thumbUrl = remember(item.driveId, item.posterPath) {
                        apiClient.buildThumbnailUrl(item.driveId, item.posterPath, widthPx = 360)
                    }
                    val loader = remember(thumbnailCacheManager) {
                        thumbnailCacheManager.imageLoaderFor(isCryptScope = false)
                    }
                    AsyncImage(
                        model = thumbUrl,
                        imageLoader = loader,
                        contentDescription = item.title,
                        contentScale = ContentScale.Crop,
                        modifier = Modifier.fillMaxSize()
                    )
                    Box(
                        modifier = Modifier
                            .fillMaxSize()
                            .background(
                                Brush.verticalGradient(
                                    listOf(Color.Black.copy(alpha = 0.2f), Color.Transparent, Color.Black.copy(alpha = 0.72f))
                                )
                            )
                    )
                } else {
                    Column(
                        modifier = Modifier
                            .align(Alignment.Center)
                            .padding(12.dp),
                        horizontalAlignment = Alignment.CenterHorizontally,
                        verticalArrangement = Arrangement.spacedBy(8.dp)
                    ) {
                        Icon(
                            imageVector = if (item.kind == "series") Icons.Outlined.VideoLibrary else Icons.Outlined.Movie,
                            contentDescription = null,
                            tint = Color.White.copy(alpha = 0.72f),
                            modifier = Modifier.size(34.dp)
                        )
                        Text(
                            text = item.title,
                            color = Color.White.copy(alpha = 0.9f),
                            fontSize = 13.sp,
                            fontWeight = FontWeight.SemiBold,
                            maxLines = 2,
                            overflow = TextOverflow.Ellipsis
                        )
                    }
                }

                if (ratingText.isNotBlank()) {
                    Box(
                        modifier = Modifier
                            .align(Alignment.TopStart)
                            .padding(7.dp)
                            .background(Color.Black.copy(alpha = 0.72f), RoundedCornerShape(6.dp))
                            .padding(horizontal = 6.dp, vertical = 2.dp)
                    ) {
                        Text(ratingText, color = TvPalette.Warning, fontSize = 11.sp, fontWeight = FontWeight.Bold)
                    }
                }

                if (badgeTopRight.isNotBlank()) {
                    Box(
                        modifier = Modifier
                            .align(Alignment.TopEnd)
                            .padding(7.dp)
                            .background(Color.Black.copy(alpha = 0.72f), RoundedCornerShape(6.dp))
                            .padding(horizontal = 6.dp, vertical = 2.dp)
                    ) {
                        Text(badgeTopRight, color = Color.White, fontSize = 10.sp, fontWeight = FontWeight.Medium)
                    }
                }

                val tags = (item.qualityTags + item.audioTags).distinct().take(2)
                if (tags.isNotEmpty()) {
                    Row(
                        modifier = Modifier
                            .align(Alignment.BottomStart)
                            .padding(7.dp),
                        horizontalArrangement = Arrangement.spacedBy(4.dp)
                    ) {
                        tags.forEach { t ->
                            Box(
                                modifier = Modifier
                                    .background(Color.Black.copy(alpha = 0.72f), RoundedCornerShape(4.dp))
                                    .padding(horizontal = 5.dp, vertical = 2.dp)
                            ) {
                                Text(t, color = TvPalette.FocusRing, fontSize = 10.sp, fontWeight = FontWeight.SemiBold)
                            }
                        }
                    }
                }

                if (cardFocused) {
                    Box(
                        modifier = Modifier
                            .fillMaxSize()
                            .background(
                                Brush.verticalGradient(
                                    listOf(Color.White.copy(alpha = 0.14f), Color.Transparent)
                                )
                            )
                    )
                }

                if (item.kind == "movie" && item.durationSec > 0 && item.positionSec >= 3.0 && !item.completed) {
                    LinearProgressIndicator(
                        progress = { (item.positionSec / item.durationSec).toFloat().coerceIn(0f, 1f) },
                        modifier = Modifier
                            .align(Alignment.BottomCenter)
                            .fillMaxWidth()
                            .height(3.dp),
                        color = TvPalette.FocusRing,
                        trackColor = Color.White.copy(alpha = 0.25f)
                    )
                }
            }
            Column(
                modifier = Modifier
                    .fillMaxWidth()
                    .padding(horizontal = 10.dp, vertical = 8.dp),
                verticalArrangement = Arrangement.spacedBy(2.dp)
            ) {
                Text(
                    text = item.title,
                    color = titleColor,
                    fontSize = 13.sp,
                    fontWeight = FontWeight.SemiBold,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis
                )
                Text(
                    text = subMeta,
                    color = TvPalette.TextSecondary,
                    fontSize = 11.sp,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis
                )
            }
        }
    }
}

@Composable
fun TvMediaLibraryScreen(
    apiClient: RockPanApiClient,
    thumbnailCacheManager: ThumbnailCacheManager,
    refreshTick: Int,
    initialItemId: String? = null,
    onConsumeInitialItemId: () -> Unit = {},
    onOpenDrive: (driveId: String, path: String) -> Unit,
    onPlayVideo: (driveId: String, videos: List<DriveFileEntryDto>, index: Int, posterByPath: Map<String, String>) -> Unit
) {
    val scope = rememberCoroutineScope()
    var loading by remember { mutableStateOf(true) }
    var scanning by remember { mutableStateOf(false) }
    var statusTip by remember { mutableStateOf<String?>(null) }
    var errorMsg by remember { mutableStateOf<String?>(null) }
    var library by remember { mutableStateOf(MediaLibraryResponseDto()) }
    var favFolders by remember { mutableStateOf<List<QuickAccessItemDto>>(emptyList()) }

    var kindFilter by remember { mutableStateOf("all") }
    var driveFilter by remember { mutableStateOf("") }
    var activeDetail by remember { mutableStateOf<MediaLibraryItemDto?>(null) }
    var focusedItem by remember { mutableStateOf<MediaLibraryItemDto?>(null) }
    var showSourceManager by remember { mutableStateOf(false) }
    var reloadTick by remember { mutableIntStateOf(0) }

    fun loadAll() {
        scope.launch {
            loading = true
            errorMsg = null
            runCatching {
                coroutineScope {
                    val libDef = async { apiClient.getMediaLibrary() }
                    val qaDef = async { runCatching { apiClient.getQuickAccess() }.getOrNull() }
                    val drivesDef = async { runCatching { apiClient.listDrives() }.getOrNull() }
                    Triple(libDef.await(), qaDef.await(), drivesDef.await())
                }
            }.onSuccess { (lib, qa, dr) ->
                library = lib
                val visibleIds = dr?.drives.orEmpty()
                    .filter { !it.isTempShare && !isWholeDriveEncrypted(it.crypt.enabled, it.crypt.scopePrefix) }
                    .map { it.id }
                    .toSet()
                favFolders = filterTvFavoriteFolders(qa?.favorites.orEmpty())
                    .filter { visibleIds.isEmpty() || it.driveId in visibleIds }
                // 若正在查看详情，同步刷新进度与已看数
                activeDetail?.let { cur ->
                    val refreshed = (lib.series + lib.movies).firstOrNull { it.id == cur.id }
                    if (refreshed != null) activeDetail = refreshed
                }
                if (!initialItemId.isNullOrBlank()) {
                    val target = (lib.series + lib.movies).firstOrNull { it.id == initialItemId }
                    if (target != null) activeDetail = target
                    onConsumeInitialItemId()
                }
            }.onFailure {
                errorMsg = it.message ?: "读取影视库失败"
            }
            loading = false
        }
    }

    fun triggerScan(sourceId: String? = null) {
        if (scanning) return
        scanning = true
        statusTip = "正在扫描网盘目录与本地 NFO / 海报…"
        errorMsg = null
        scope.launch {
            runCatching { apiClient.scanMediaLibrary(sourceId) }
                .onSuccess { res ->
                    library = res
                    statusTip = "扫描完成：${res.totalSeries} 部剧集 · ${res.totalMovies} 部电影 · ${res.totalEpisodes} 集"
                    activeDetail?.let { cur ->
                        activeDetail = (res.series + res.movies).firstOrNull { it.id == cur.id }
                    }
                }
                .onFailure {
                    errorMsg = it.message ?: "扫描影视库失败"
                    statusTip = null
                }
            scanning = false
        }
    }

    fun importFavoritesAndScan() {
        if (favFolders.isEmpty() || scanning) return
        scanning = true
        statusTip = "正在将 ${favFolders.size} 个常看目录加入影视库…"
        scope.launch {
            var added = 0
            for (fav in favFolders) {
                val res = runCatching {
                    apiClient.addMediaLibrarySource(
                        MediaLibrarySourceCreateRequest(
                            driveId = fav.driveId,
                            path = fav.path,
                            name = fav.name.ifBlank { fav.path.substringAfterLast('/') },
                            kind = "auto"
                        )
                    )
                }
                if (res.isSuccess) added += 1
            }
            if (added > 0) {
                runCatching { apiClient.scanMediaLibrary() }
                    .onSuccess { res ->
                        library = res
                        statusTip = "已导入 $added 个目录：${res.totalSeries} 部剧集 · ${res.totalMovies} 部电影"
                    }
                    .onFailure { errorMsg = it.message ?: "扫描失败" }
            } else {
                errorMsg = "未成功导入目录（加密目录会被自动跳过）"
            }
            scanning = false
        }
    }

    fun playContinueItem(cw: MediaContinueWatchingDto) {
        if (cw.libraryItemId.isNotBlank() && cw.kind == "series") {
            val show = library.series.firstOrNull { it.id == cw.libraryItemId }
            if (show != null) {
                val si = show.seasons.indexOfFirst { it.season == cw.season }
                if (si >= 0) {
                    val ei = show.seasons[si].episodes.indexOfFirst { it.driveId == cw.driveId && it.path == cw.path }
                    if (ei >= 0) {
                        val bundle = collectTvSeasonPlaybackPayload(show, si, ei)
                        if (bundle != null) {
                            onPlayVideo(bundle.driveId, bundle.videos, bundle.initialIndex, bundle.posterByPath)
                            return
                        }
                    }
                }
            }
        }
        scope.launch {
            val dir = parentRelPath(cw.path)
            val entries = runCatching { apiClient.listDriveFiles(cw.driveId, dir).entries }.getOrNull().orEmpty()
            val siblings = collectTvSiblingVideos(entries)
            if (siblings.isNotEmpty()) {
                val idx = siblings.indexOfFirst { it.path == cw.path }.coerceAtLeast(0)
                val posters = buildMap {
                    siblings.forEach { v ->
                        val f = findTvPosterForVideo(v, entries)?.path.orEmpty()
                        if (f.isNotBlank()) put(v.path, f)
                    }
                    if (cw.posterPath.isNotBlank() && !containsKey(cw.path)) put(cw.path, cw.posterPath)
                }
                onPlayVideo(cw.driveId, siblings, idx, posters)
            } else {
                val entry = DriveFileEntryDto(name = cw.fileName, path = cw.path, category = "video")
                onPlayVideo(
                    cw.driveId,
                    listOf(entry),
                    0,
                    if (cw.posterPath.isNotBlank()) mapOf(cw.path to cw.posterPath) else emptyMap()
                )
            }
        }
    }

    LaunchedEffect(apiClient, refreshTick, reloadTick, initialItemId) {
        loadAll()
    }

    val curDetail = activeDetail
    if (curDetail != null) {
        BackHandler { activeDetail = null }
        TvMediaDetailOverlay(
            item = curDetail,
            apiClient = apiClient,
            thumbnailCacheManager = thumbnailCacheManager,
            onBack = { activeDetail = null },
            onOpenDir = { did, dir ->
                activeDetail = null
                onOpenDrive(did, dir)
            },
            onPlayMovie = { movie ->
                val entry = DriveFileEntryDto(
                    name = movie.fileName.ifBlank { movie.title },
                    path = movie.videoPath,
                    size = movie.size,
                    category = "video"
                )
                val posters = if (movie.posterPath.isNotBlank()) mapOf(movie.videoPath to movie.posterPath) else emptyMap()
                onPlayVideo(movie.driveId, listOf(entry), 0, posters)
            },
            onPlayEpisode = { show, si, ei ->
                val bundle = collectTvSeasonPlaybackPayload(show, si, ei)
                if (bundle != null) {
                    onPlayVideo(bundle.driveId, bundle.videos, bundle.initialIndex, bundle.posterByPath)
                }
            }
        )
        return
    }

    if (showSourceManager) {
        BackHandler { showSourceManager = false }
        Column(
            modifier = Modifier
                .fillMaxSize()
                .padding(TvOverscanPadding),
            verticalArrangement = Arrangement.spacedBy(16.dp)
        ) {
            Row(
                modifier = Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.SpaceBetween,
                verticalAlignment = Alignment.CenterVertically
            ) {
                Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
                    Text("管理影视库目录", color = TvPalette.TextPrimary, fontSize = 26.sp, fontWeight = FontWeight.Bold)
                    Text("仅支持非加密网盘目录；加入后会自动识别季集、本地 .nfo 与海报", color = TvPalette.TextSecondary, fontSize = 13.sp)
                }
                Row(horizontalArrangement = Arrangement.spacedBy(10.dp)) {
                    if (favFolders.isNotEmpty()) {
                        TvCardSurface(onClick = { importFavoritesAndScan() }) {
                            Text("从常看目录导入", color = TvPalette.FocusRing, fontSize = 14.sp, modifier = Modifier.padding(horizontal = 16.dp, vertical = 10.dp))
                        }
                    }
                    TvPrimaryButton(label = "返回海报墙", onClick = { showSourceManager = false })
                }
            }
            if (statusTip != null) Text(statusTip.orEmpty(), color = TvPalette.Success, fontSize = 13.sp)
            if (errorMsg != null) Text(errorMsg.orEmpty(), color = TvPalette.Danger, fontSize = 13.sp)

            LazyColumn(
                modifier = Modifier.weight(1f),
                verticalArrangement = Arrangement.spacedBy(10.dp)
            ) {
                if (library.sources.isEmpty()) {
                    item {
                        Box(
                            modifier = Modifier
                                .fillMaxWidth()
                                .background(TvPalette.Surface, RoundedCornerShape(16.dp))
                                .padding(28.dp)
                        ) {
                            Text("暂未添加影视库目录。可前往「网盘」浏览任意文件夹后点击顶部「加入影视库」。", color = TvPalette.TextSecondary, fontSize = 15.sp)
                        }
                    }
                }
                items(library.sources, key = { it.id }) { src ->
                    Row(
                        modifier = Modifier
                            .fillMaxWidth()
                            .background(TvPalette.Surface, RoundedCornerShape(14.dp))
                            .padding(horizontal = 18.dp, vertical = 14.dp),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(12.dp)
                    ) {
                        Icon(Icons.Outlined.Folder, contentDescription = null, tint = TvPalette.Warning, modifier = Modifier.size(24.dp))
                        Column(modifier = Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                            Text(src.name.ifBlank { src.path }, color = TvPalette.TextPrimary, fontSize = 16.sp, fontWeight = FontWeight.SemiBold)
                            Text("${src.driveLabel} · ${src.path}", color = TvPalette.TextSecondary, fontSize = 13.sp)
                        }
                        TvCardSurface(onClick = { triggerScan(src.id) }) {
                            Text("扫描", fontSize = 13.sp, modifier = Modifier.padding(horizontal = 14.dp, vertical = 8.dp))
                        }
                        TvCardSurface(onClick = {
                            scope.launch {
                                runCatching { apiClient.deleteMediaLibrarySource(src.id) }
                                    .onSuccess {
                                        statusTip = "已移除「${src.name}」"
                                        reloadTick += 1
                                    }
                                    .onFailure { errorMsg = it.message ?: "移除失败" }
                            }
                        }) {
                            Text("移除", color = TvPalette.Danger, fontSize = 13.sp, modifier = Modifier.padding(horizontal = 14.dp, vertical = 8.dp))
                        }
                    }
                }
            }
        }
        return
    }

    val allItems = remember(library, kindFilter, driveFilter) {
        val pool = when (kindFilter) {
            "series" -> library.series
            "movie" -> library.movies
            else -> library.series + library.movies
        }
        if (driveFilter.isBlank()) pool
        else pool.filter { it.driveId == driveFilter || driveFilter in it.driveIds }
    }
    val driveFilters = remember(library) {
        val map = linkedMapOf<String, String>()
        (library.series + library.movies).forEach { it ->
            if (it.driveId.isNotBlank()) map[it.driveId] = it.driveLabel.ifBlank { it.driveId }
        }
        map.entries.toList()
    }
    val nowUnix = remember(library.scannedAt) { System.currentTimeMillis() / 1000L }

    if (loading && library.sources.isEmpty() && allItems.isEmpty()) {
        Box(modifier = Modifier.fillMaxSize(), contentAlignment = Alignment.Center) {
            CircularProgressIndicator(color = TvPalette.FocusRing)
        }
        return
    }

    LazyColumn(
        modifier = Modifier.fillMaxSize(),
        contentPadding = TvOverscanPadding,
        verticalArrangement = Arrangement.spacedBy(20.dp)
    ) {
        item {
            Row(
                modifier = Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.SpaceBetween,
                verticalAlignment = Alignment.CenterVertically
            ) {
                Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
                    Text("客厅影视库", color = TvPalette.TextPrimary, fontSize = 28.sp, fontWeight = FontWeight.Bold)
                    Text(
                        text = "${library.totalSeries} 部剧集 · ${library.totalMovies} 部电影 · ${library.totalEpisodes} 集 · ${formatTvLibraryScanTime(library.scannedAt, nowUnix)}",
                        color = TvPalette.TextSecondary,
                        fontSize = 13.sp
                    )
                }
                Row(horizontalArrangement = Arrangement.spacedBy(10.dp), verticalAlignment = Alignment.CenterVertically) {
                    TvCardSurface(onClick = { showSourceManager = true }) {
                        Text("管理目录 (${library.sources.size})", fontSize = 14.sp, modifier = Modifier.padding(horizontal = 16.dp, vertical = 10.dp))
                    }
                    TvPrimaryButton(
                        label = if (scanning) "正在扫描…" else "扫描刷新",
                        onClick = { triggerScan() }
                    )
                }
            }
        }

        if (statusTip != null) item { Text(statusTip.orEmpty(), color = TvPalette.Success, fontSize = 13.sp) }
        if (errorMsg != null) item { Text(errorMsg.orEmpty(), color = TvPalette.Danger, fontSize = 14.sp) }

        if (library.sources.isEmpty() && library.movies.isEmpty() && library.series.isEmpty()) {
            item {
                Column(
                    modifier = Modifier
                        .fillMaxWidth()
                        .background(TvPalette.Surface, RoundedCornerShape(18.dp))
                        .padding(32.dp),
                    verticalArrangement = Arrangement.spacedBy(14.dp)
                ) {
                    Text("搭建你的客厅海报墙", color = TvPalette.TextPrimary, fontSize = 22.sp, fontWeight = FontWeight.SemiBold)
                    Text(
                        text = "添加存放电影或剧集的非加密网盘目录后，RockPan TV 会自动识别季/集、解析本地 .nfo 简介与评分、匹配海报/背景图，并自动合并跨网盘的同一部剧集。",
                        color = TvPalette.TextSecondary,
                        fontSize = 14.sp
                    )
                    Row(horizontalArrangement = Arrangement.spacedBy(12.dp)) {
                        if (favFolders.isNotEmpty()) {
                            TvPrimaryButton(
                                label = if (scanning) "正在导入并扫描…" else "将 ${favFolders.size} 个常看目录一键加入并扫描",
                                onClick = { importFavoritesAndScan() }
                            )
                        }
                        TvCardSurface(onClick = { showSourceManager = true }) {
                            Text("前往管理目录", fontSize = 14.sp, modifier = Modifier.padding(horizontal = 16.dp, vertical = 10.dp))
                        }
                    }
                }
            }
            return@LazyColumn
        }

        if (library.continueWatching.isNotEmpty()) {
            item {
                Text("跨盘续播与待看", color = TvPalette.TextPrimary, fontSize = 19.sp, fontWeight = FontWeight.SemiBold)
                Spacer(modifier = Modifier.height(10.dp))
                LazyRow(
                    horizontalArrangement = Arrangement.spacedBy(14.dp),
                    contentPadding = PaddingValues(end = 12.dp)
                ) {
                    items(library.continueWatching, key = { it.key }) { cw ->
                        val ratio = if (!cw.isUpNext && cw.durationSec > 0) {
                            (cw.positionSec / cw.durationSec).toFloat().coerceIn(0f, 1f)
                        } else null
                        val topPill = if (cw.isUpNext) "下一集待看" else cw.driveLabel
                        val sub = if (cw.isUpNext) {
                            "${cw.episodeBadge} · ${cw.driveLabel}"
                        } else {
                            "${cw.episodeBadge.ifBlank { cw.driveLabel }} · ${formatTvRemainingText(cw.positionSec, cw.durationSec)}"
                        }
                        TvCardSurface(
                            onClick = { playContinueItem(cw) },
                            modifier = Modifier
                                .width(284.dp)
                                .height(178.dp)
                        ) {
                            Column(modifier = Modifier.fillMaxSize()) {
                                TvCinemaPosterArtwork(
                                    apiClient = apiClient,
                                    thumbnailCacheManager = thumbnailCacheManager,
                                    driveId = cw.driveId,
                                    posterPath = cw.backdropPath.ifBlank { cw.posterPath },
                                    titleSeed = cw.title,
                                    episodeBadge = cw.episodeBadge.ifBlank { null },
                                    qualityTags = cw.qualityTags,
                                    topLeftPill = topPill,
                                    topLeftAccent = if (cw.isUpNext) TvPalette.Warning else Color.White,
                                    progressRatio = ratio,
                                    modifier = Modifier.height(108.dp)
                                )
                                Column(
                                    modifier = Modifier
                                        .fillMaxSize()
                                        .padding(horizontal = 12.dp, vertical = 8.dp),
                                    verticalArrangement = Arrangement.SpaceBetween
                                ) {
                                    Text(cw.title, color = TvPalette.TextPrimary, fontSize = 14.sp, fontWeight = FontWeight.SemiBold, maxLines = 1, overflow = TextOverflow.Ellipsis)
                                    Text(sub, color = TvPalette.TextSecondary, fontSize = 12.sp, maxLines = 1, overflow = TextOverflow.Ellipsis)
                                }
                            }
                        }
                    }
                }
            }
        }

        // 筛选栏
        item {
            LazyRow(horizontalArrangement = Arrangement.spacedBy(10.dp)) {
                val tabs = listOf(
                    "all" to "全部 (${library.totalSeries + library.totalMovies})",
                    "series" to "剧集 (${library.totalSeries})",
                    "movie" to "电影 (${library.totalMovies})"
                )
                items(tabs, key = { it.first }) { (key, label) ->
                    val active = kindFilter == key
                    TvCardSurface(onClick = { kindFilter = key }) {
                        Text(
                            text = label,
                            color = if (active) TvPalette.FocusRing else TvPalette.TextPrimary,
                            fontSize = 13.sp,
                            fontWeight = if (active) FontWeight.SemiBold else FontWeight.Normal,
                            modifier = Modifier.padding(horizontal = 16.dp, vertical = 8.dp)
                        )
                    }
                }
                if (driveFilters.size >= 2) {
                    item {
                        val active = driveFilter.isBlank()
                        TvCardSurface(onClick = { driveFilter = "" }) {
                            Text(
                                text = "全部网盘",
                                color = if (active) TvPalette.FocusRing else TvPalette.TextSecondary,
                                fontSize = 13.sp,
                                modifier = Modifier.padding(horizontal = 14.dp, vertical = 8.dp)
                            )
                        }
                    }
                    items(driveFilters, key = { "drv:${it.key}" }) { (id, lbl) ->
                        val active = driveFilter == id
                        TvCardSurface(onClick = { driveFilter = id }) {
                            Text(
                                text = lbl,
                                color = if (active) TvPalette.FocusRing else TvPalette.TextSecondary,
                                fontSize = 13.sp,
                                modifier = Modifier.padding(horizontal = 14.dp, vertical = 8.dp)
                            )
                        }
                    }
                }
            }
        }

        // 海报焦点聚光灯预览条（固定高度避免焦点切换时网格抖动）
        val spotlight = focusedItem?.takeIf { cur -> allItems.any { it.id == cur.id } } ?: allItems.firstOrNull()
        if (spotlight != null) {
            item(key = "spotlight_strip") {
                Box(
                    modifier = Modifier
                        .fillMaxWidth()
                        .height(74.dp)
                        .background(TvPalette.Surface.copy(alpha = 0.85f), RoundedCornerShape(14.dp))
                        .padding(horizontal = 18.dp, vertical = 10.dp)
                ) {
                    Crossfade(targetState = spotlight, label = "librarySpotlight") { sp ->
                        Column(
                            modifier = Modifier.fillMaxSize(),
                            verticalArrangement = Arrangement.SpaceBetween
                        ) {
                            Row(
                                verticalAlignment = Alignment.CenterVertically,
                                horizontalArrangement = Arrangement.spacedBy(8.dp)
                            ) {
                                Text(
                                    text = sp.title,
                                    color = TvPalette.TextPrimary,
                                    fontSize = 16.sp,
                                    fontWeight = FontWeight.SemiBold,
                                    maxLines = 1,
                                    overflow = TextOverflow.Ellipsis
                                )
                                if (sp.year > 0) DetailPill("${sp.year}", TvPalette.TextSecondary)
                                val r = formatTvRatingBadge(sp.rating)
                                if (r.isNotBlank()) DetailPill(r, TvPalette.Warning)
                                (sp.qualityTags + sp.audioTags).distinct().take(3).forEach {
                                    DetailPill(it, TvPalette.FocusRing)
                                }
                                DetailPill(
                                    if (sp.driveIds.size > 1) "跨 ${sp.driveIds.size} 盘" else sp.driveLabel.ifBlank { "网盘" },
                                    TvPalette.Success
                                )
                            }
                            Text(
                                text = sp.plot.ifBlank {
                                    if (sp.kind == "series") "共 ${sp.totalEpisodes} 集 · 按确定打开剧集详情与季集列表"
                                    else "按确定打开电影详情与续播入口"
                                },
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

        // 海报网格（每行 5 张，兼顾遥控器导航流畅度）
        val rows = allItems.chunked(5)
        items(rows.size, key = { "row-$it-${kindFilter}-${driveFilter}" }) { rowIdx ->
            val rowItems = rows[rowIdx]
            Row(
                modifier = Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.spacedBy(14.dp)
            ) {
                rowItems.forEach { it ->
                    TvVerticalPosterCard(
                        apiClient = apiClient,
                        thumbnailCacheManager = thumbnailCacheManager,
                        item = it,
                        onClick = { activeDetail = it },
                        onFocused = { focusedItem = it },
                        modifier = Modifier.weight(1f)
                    )
                }
                repeat(5 - rowItems.size) {
                    Spacer(modifier = Modifier.weight(1f))
                }
            }
        }
    }
}

@Composable
private fun TvMediaDetailOverlay(
    item: MediaLibraryItemDto,
    apiClient: RockPanApiClient,
    thumbnailCacheManager: ThumbnailCacheManager,
    onBack: () -> Unit,
    onOpenDir: (driveId: String, dirPath: String) -> Unit,
    onPlayMovie: (MediaLibraryItemDto) -> Unit,
    onPlayEpisode: (MediaLibraryItemDto, Int, Int) -> Unit
) {
    var selectedSeasonIdx by remember(item.id) {
        val primary = resolveTvSeriesPrimaryAction(item)
        mutableIntStateOf(primary?.seasonIndex ?: 0)
    }
    val playFocusRequester = remember { FocusRequester() }
    LaunchedEffect(item.id) {
        delay(60L)
        runCatching { playFocusRequester.requestFocus() }
    }
    val ratingText = formatTvRatingBadge(item.rating)
    val backdropSrc = item.backdropPath.ifBlank { item.posterPath }
    val primaryAction = remember(item) { resolveTvSeriesPrimaryAction(item) }

    Box(modifier = Modifier.fillMaxSize().background(TvPalette.Background)) {
        if (backdropSrc.isNotBlank()) {
            val bgUrl = remember(item.driveId, backdropSrc) {
                apiClient.buildThumbnailUrl(item.driveId, backdropSrc, widthPx = 1280)
            }
            val loader = remember(thumbnailCacheManager) {
                thumbnailCacheManager.imageLoaderFor(isCryptScope = false)
            }
            AsyncImage(
                model = bgUrl,
                imageLoader = loader,
                contentDescription = null,
                contentScale = ContentScale.Crop,
                modifier = Modifier.fillMaxSize()
            )
            Box(
                modifier = Modifier
                    .fillMaxSize()
                    .background(
                        Brush.verticalGradient(
                            listOf(
                                TvPalette.Background.copy(alpha = 0.58f),
                                TvPalette.Background.copy(alpha = 0.88f),
                                TvPalette.Background
                            )
                        )
                    )
            )
        }

        LazyColumn(
            modifier = Modifier.fillMaxSize(),
            contentPadding = TvOverscanPadding,
            verticalArrangement = Arrangement.spacedBy(20.dp)
        ) {
            item {
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.spacedBy(28.dp),
                    verticalAlignment = Alignment.Top
                ) {
                    Box(
                        modifier = Modifier
                            .width(164.dp)
                            .aspectRatio(2f / 3f)
                            .background(TvPalette.Surface, RoundedCornerShape(14.dp))
                    ) {
                        if (item.posterPath.isNotBlank()) {
                            val pUrl = remember(item.driveId, item.posterPath) {
                                apiClient.buildThumbnailUrl(item.driveId, item.posterPath, widthPx = 420)
                            }
                            val loader = remember(thumbnailCacheManager) {
                                thumbnailCacheManager.imageLoaderFor(isCryptScope = false)
                            }
                            AsyncImage(
                                model = pUrl,
                                imageLoader = loader,
                                contentDescription = item.title,
                                contentScale = ContentScale.Crop,
                                modifier = Modifier.fillMaxSize()
                            )
                        } else {
                            Icon(
                                imageVector = if (item.kind == "series") Icons.Outlined.VideoLibrary else Icons.Outlined.Movie,
                                contentDescription = null,
                                tint = TvPalette.TextSecondary,
                                modifier = Modifier.size(48.dp).align(Alignment.Center)
                            )
                        }
                    }

                    Column(
                        modifier = Modifier.weight(1f),
                        verticalArrangement = Arrangement.spacedBy(10.dp)
                    ) {
                        Text(item.title, color = TvPalette.TextPrimary, fontSize = 30.sp, fontWeight = FontWeight.Bold)
                        if (item.originalTitle.isNotBlank() && !item.originalTitle.equals(item.title, ignoreCase = true)) {
                            Text(item.originalTitle, color = TvPalette.TextSecondary, fontSize = 15.sp)
                        }
                        Row(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalAlignment = Alignment.CenterVertically) {
                            if (item.year > 0) DetailPill("${item.year}", TvPalette.TextPrimary)
                            if (ratingText.isNotBlank()) DetailPill(ratingText, TvPalette.Warning)
                            item.genres.take(3).forEach { DetailPill(it, TvPalette.TextSecondary) }
                            (item.qualityTags + item.audioTags).distinct().take(4).forEach {
                                DetailPill(it, TvPalette.FocusRing)
                            }
                            if (item.driveIds.size > 1) {
                                DetailPill("跨 ${item.driveIds.size} 个网盘", TvPalette.Success)
                            } else if (item.driveLabel.isNotBlank()) {
                                DetailPill(item.driveLabel, TvPalette.TextSecondary)
                            }
                        }
                        if (item.plot.isNotBlank()) {
                            Text(item.plot, color = TvPalette.TextPrimary.copy(alpha = 0.88f), fontSize = 14.sp, maxLines = 4, overflow = TextOverflow.Ellipsis)
                        }
                        if (item.actors.isNotEmpty()) {
                            Text("主演：${item.actors.take(5).joinToString(" / ")}", color = TvPalette.TextSecondary, fontSize = 13.sp, maxLines = 1, overflow = TextOverflow.Ellipsis)
                        }
                        Spacer(modifier = Modifier.height(4.dp))
                        Row(horizontalArrangement = Arrangement.spacedBy(12.dp)) {
                            if (item.kind == "movie") {
                                val label = if (item.positionSec >= 3.0 && !item.completed) {
                                    "继续播放 (${formatMediaDuration((item.positionSec * 1000).toLong())})"
                                } else "立即播放"
                                TvPrimaryButton(
                                    label = label,
                                    onClick = { onPlayMovie(item) },
                                    modifier = Modifier.focusRequester(playFocusRequester)
                                )
                            } else if (primaryAction != null) {
                                TvPrimaryButton(
                                    label = primaryAction.label,
                                    onClick = { onPlayEpisode(item, primaryAction.seasonIndex, primaryAction.episodeIndex) },
                                    modifier = Modifier.focusRequester(playFocusRequester)
                                )
                            }
                            TvCardSurface(onClick = { onOpenDir(item.driveId, item.dirPath) }) {
                                Text("打开所在目录", fontSize = 14.sp, modifier = Modifier.padding(horizontal = 16.dp, vertical = 10.dp))
                            }
                            TvCardSurface(onClick = onBack) {
                                Text("返回", fontSize = 14.sp, modifier = Modifier.padding(horizontal = 16.dp, vertical = 10.dp))
                            }
                        }
                    }
                }
            }

            if (item.kind == "series" && item.seasons.isNotEmpty()) {
                item {
                    LazyRow(horizontalArrangement = Arrangement.spacedBy(10.dp)) {
                        items(item.seasons.size) { idx ->
                            val sc = item.seasons[idx]
                            val active = idx == selectedSeasonIdx
                            TvCardSurface(onClick = { selectedSeasonIdx = idx }) {
                                Text(
                                    text = "${buildTvSeasonLabel(sc.season)} (${sc.episodes.size})",
                                    color = if (active) TvPalette.FocusRing else TvPalette.TextPrimary,
                                    fontSize = 14.sp,
                                    fontWeight = if (active) FontWeight.SemiBold else FontWeight.Normal,
                                    modifier = Modifier.padding(horizontal = 16.dp, vertical = 8.dp)
                                )
                            }
                        }
                    }
                }

                val activeSeason = item.seasons.getOrNull(selectedSeasonIdx) ?: item.seasons.first()
                items(activeSeason.episodes.size, key = { "ep-$selectedSeasonIdx-$it" }) { ei ->
                    val ep = activeSeason.episodes[ei]
                    TvCardSurface(
                        onClick = { onPlayEpisode(item, selectedSeasonIdx, ei) },
                        modifier = Modifier.fillMaxWidth()
                    ) {
                        Column(
                            modifier = Modifier
                                .fillMaxWidth()
                                .padding(horizontal = 18.dp, vertical = 12.dp),
                            verticalArrangement = Arrangement.spacedBy(6.dp)
                        ) {
                            Row(
                                modifier = Modifier.fillMaxWidth(),
                                verticalAlignment = Alignment.CenterVertically,
                                horizontalArrangement = Arrangement.spacedBy(12.dp)
                            ) {
                                Icon(
                                    imageVector = if (ep.completed) Icons.Outlined.CheckCircle else Icons.Outlined.PlayArrow,
                                    contentDescription = null,
                                    tint = if (ep.completed) TvPalette.Success else TvPalette.FocusRing,
                                    modifier = Modifier.size(22.dp)
                                )
                                Text(
                                    text = if (ep.episode > 0) "E${ep.episode.toString().padStart(2, '0')}" else "--",
                                    color = TvPalette.FocusRing,
                                    fontSize = 14.sp,
                                    fontWeight = FontWeight.Bold
                                )
                                Column(modifier = Modifier.weight(1f)) {
                                    Text(ep.title, color = TvPalette.TextPrimary, fontSize = 15.sp, fontWeight = FontWeight.Medium, maxLines = 1, overflow = TextOverflow.Ellipsis)
                                    val metaLine = buildList {
                                        if (item.driveIds.size > 1 && ep.driveLabel.isNotBlank()) add(ep.driveLabel)
                                        if (ep.completed) add("已看完")
                                        else if (ep.positionSec >= 3.0) add(formatTvRemainingText(ep.positionSec, ep.durationSec))
                                        addAll(ep.qualityTags.take(2))
                                    }.joinToString(" · ")
                                    if (metaLine.isNotBlank()) {
                                        Text(metaLine, color = TvPalette.TextSecondary, fontSize = 12.sp, maxLines = 1, overflow = TextOverflow.Ellipsis)
                                    }
                                }
                            }
                            if (!ep.completed && ep.durationSec > 0 && ep.positionSec >= 3.0) {
                                LinearProgressIndicator(
                                    progress = { (ep.positionSec / ep.durationSec).toFloat().coerceIn(0f, 1f) },
                                    modifier = Modifier.fillMaxWidth().height(3.dp),
                                    color = TvPalette.FocusRing,
                                    trackColor = Color.White.copy(alpha = 0.2f)
                                )
                            }
                        }
                    }
                }
            }
        }
    }
}

@Composable
private fun DetailPill(text: String, color: Color) {
    Box(
        modifier = Modifier
            .background(Color.Black.copy(alpha = 0.55f), RoundedCornerShape(6.dp))
            .padding(horizontal = 8.dp, vertical = 3.dp)
    ) {
        Text(text = text, color = color, fontSize = 12.sp, fontWeight = FontWeight.Medium)
    }
}
