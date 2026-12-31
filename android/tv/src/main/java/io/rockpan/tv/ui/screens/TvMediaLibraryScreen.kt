package io.rockpan.tv.ui.screens

import androidx.activity.compose.BackHandler
import androidx.compose.animation.animateColorAsState
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.focusGroup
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
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.outlined.ArrowBack
import androidx.compose.material.icons.outlined.Folder
import androidx.compose.material.icons.outlined.FolderOpen
import androidx.compose.material.icons.outlined.Movie
import androidx.compose.material.icons.outlined.PlayArrow
import androidx.compose.material.icons.outlined.Refresh
import androidx.compose.material.icons.outlined.VideoLibrary
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.Icon
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.ExperimentalComposeUiApi
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusProperties
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.zIndex
import coil3.compose.AsyncImage
import io.rockpan.app.data.api.RockPanApiClient
import io.rockpan.app.data.cache.ThumbnailCacheManager
import io.rockpan.app.data.model.DriveEntityDto
import io.rockpan.app.data.model.DriveFileEntryDto
import io.rockpan.app.data.model.MediaContinueWatchingDto
import io.rockpan.app.data.model.MediaLibraryEpisodeDto
import io.rockpan.app.data.model.MediaLibraryItemDto
import io.rockpan.app.data.model.MediaLibraryResponseDto
import io.rockpan.app.data.model.MediaLibrarySeasonDto
import io.rockpan.app.data.model.MediaLibrarySourceCreateRequest
import io.rockpan.app.data.model.QuickAccessItemDto
import io.rockpan.app.data.model.RecentMediaProgressItemDto
import io.rockpan.app.ui.screens.files.parentRelPath
import io.rockpan.app.ui.screens.preview.formatMediaDuration
import io.rockpan.tv.TV_HERO_FOCUS_DEBOUNCE_MS
import io.rockpan.tv.TvHeroShowcase
import io.rockpan.tv.TvLibraryEmptyState
import io.rockpan.tv.buildTvHeroShowcaseFromContinueWatching
import io.rockpan.tv.buildTvHeroShowcaseFromLibraryItem
import io.rockpan.tv.buildTvSeasonLabel
import io.rockpan.tv.collectTvSeasonPlaybackPayload
import io.rockpan.tv.collectTvSiblingVideos
import io.rockpan.tv.filterTvFavoriteFolders
import io.rockpan.tv.findTvPosterForVideo
import io.rockpan.tv.formatTvLibraryScanTime
import io.rockpan.tv.formatTvRatingBadge
import io.rockpan.tv.formatTvRemainingText
import io.rockpan.tv.isWholeDriveEncrypted
import io.rockpan.tv.mergeTvContinueWatching
import io.rockpan.tv.parseTvVideoTitle
import io.rockpan.tv.resolveTvContinueWatchingArtworkSource
import io.rockpan.tv.resolveTvEpisodeStillSource
import io.rockpan.tv.resolveTvLibraryBackdropSource
import io.rockpan.tv.resolveTvLibraryEmptyState
import io.rockpan.tv.resolveTvLibraryPosterSource
import io.rockpan.tv.resolveTvSeriesPrimaryAction
import io.rockpan.tv.ui.TvFilterChip
import io.rockpan.tv.ui.TvGlassButton
import io.rockpan.tv.ui.TvListRowSurface
import io.rockpan.tv.ui.TvPosterCardSurface
import io.rockpan.tv.ui.TvPrimaryButton
import io.rockpan.tv.ui.theme.TvOverscanPadding
import io.rockpan.tv.ui.theme.TvPalette
import io.rockpan.tv.ui.theme.TvTopBarContentPadding
import io.rockpan.tv.ui.theme.TvTypography
import io.rockpan.tv.ui.theme.tvTechBadgeColors
import kotlinx.coroutines.async
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import kotlin.math.abs

/**
 * 纯净无框 2:3 高清海报卡（widthPx = 540）。
 * 去除厚重灰框与整图蒙灰，标题与元信息裸置于海报外下方，仅保留右下角克制 4K / 集数微标。
 */
@Composable
internal fun TvVerticalPosterCard(
    apiClient: RockPanApiClient,
    thumbnailCacheManager: ThumbnailCacheManager,
    item: MediaLibraryItemDto,
    onClick: () -> Unit,
    modifier: Modifier = Modifier,
    cardFocusRequester: FocusRequester? = null,
    onFocused: (() -> Unit)? = null
) {
    var cardFocused by remember { mutableStateOf(false) }
    val titleColor by animateColorAsState(
        targetValue = if (cardFocused) TvPalette.FocusRing else TvPalette.TextPrimary,
        label = "posterTitleColor"
    )
    val gradIdx = remember(item.id) { abs(item.id.hashCode()) % TvPalette.ArtworkGradients.size }
    val posterRef = remember(item.id, item.driveId, item.driveIds, item.posterPath, item.posterDriveId) {
        resolveTvLibraryPosterSource(item)
    }
    val primaryTechTag = remember(item.qualityTags) {
        item.qualityTags.firstOrNull { it.equals("4K", ignoreCase = true) || it.equals("DV", ignoreCase = true) || it.startsWith("HDR", ignoreCase = true) }
    }
    val bottomRightBadge = remember(item.kind, item.totalEpisodes, item.watchedEpisodes, item.completed, primaryTechTag) {
        when {
            primaryTechTag != null && item.kind == "movie" -> primaryTechTag
            item.kind == "series" && item.watchedEpisodes > 0 -> "${item.watchedEpisodes}/${item.totalEpisodes}集"
            item.kind == "series" && item.totalEpisodes > 0 -> "${item.totalEpisodes}集"
            primaryTechTag != null -> primaryTechTag
            item.kind == "movie" && item.completed -> "已看"
            else -> ""
        }
    }
    val subMeta = remember(item.year, item.rating, item.driveIds, item.driveLabel) {
        buildList {
            if (item.year > 0) add(item.year.toString())
            val r = formatTvRatingBadge(item.rating)
            if (r.isNotBlank()) add(r)
            if (item.driveIds.size > 1) add("跨 ${item.driveIds.size} 盘")
            else if (item.driveLabel.isNotBlank() && size < 2) add(item.driveLabel)
        }.joinToString(" · ")
    }

    Column(
        modifier = modifier,
        verticalArrangement = Arrangement.spacedBy(8.dp)
    ) {
        TvPosterCardSurface(
            onClick = onClick,
            modifier = Modifier
                .fillMaxWidth()
                .aspectRatio(2f / 3f)
                .then(if (cardFocusRequester != null) Modifier.focusRequester(cardFocusRequester) else Modifier),
            focusedScale = 1.06f,
            onFocusChanged = { focused ->
                cardFocused = focused
                if (focused) onFocused?.invoke()
            }
        ) {
            Box(
                modifier = Modifier
                    .fillMaxSize()
                    .background(Brush.verticalGradient(TvPalette.ArtworkGradients[gradIdx]))
            ) {
                if (posterRef != null) {
                    val thumbUrl = remember(posterRef.driveId, posterRef.path) {
                        apiClient.buildThumbnailUrl(posterRef.driveId, posterRef.path, widthPx = 540)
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
                } else {
                    Column(
                        modifier = Modifier
                            .align(Alignment.Center)
                            .padding(14.dp),
                        horizontalAlignment = Alignment.CenterHorizontally,
                        verticalArrangement = Arrangement.spacedBy(10.dp)
                    ) {
                        Icon(
                            imageVector = if (item.kind == "series") Icons.Outlined.VideoLibrary else Icons.Outlined.Movie,
                            contentDescription = null,
                            tint = TvPalette.TextSecondary,
                            modifier = Modifier.size(36.dp)
                        )
                        Text(
                            text = item.title,
                            color = TvPalette.TextPrimary,
                            style = TvTypography.LabelMedium,
                            maxLines = 2,
                            overflow = TextOverflow.Ellipsis
                        )
                    }
                }

                // 仅保留克制的右下角 4K / 集数微标，不遮挡海报主体
                if (bottomRightBadge.isNotBlank()) {
                    val (badgeBg, badgeFg) = if (primaryTechTag != null && bottomRightBadge == primaryTechTag) {
                        tvTechBadgeColors(primaryTechTag)
                    } else {
                        TvPalette.BadgeNeutralBg to TvPalette.TextPrimary
                    }
                    Box(
                        modifier = Modifier
                            .align(Alignment.BottomEnd)
                            .padding(horizontal = 8.dp, vertical = if (item.kind == "movie" && item.positionSec >= 3.0 && !item.completed) 10.dp else 8.dp)
                            .background(badgeBg, RoundedCornerShape(6.dp))
                            .padding(horizontal = 7.dp, vertical = 2.dp)
                    ) {
                        Text(
                            text = bottomRightBadge,
                            color = badgeFg,
                            style = TvTypography.Badge,
                            maxLines = 1
                        )
                    }
                }

                if (cardFocused) {
                    Box(
                        modifier = Modifier
                            .fillMaxSize()
                            .background(
                                Brush.verticalGradient(
                                    listOf(TvPalette.HighlightSheen, Color.Transparent)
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
                            .height(3.5.dp),
                        color = TvPalette.FocusRing,
                        trackColor = TvPalette.TrackInactive
                    )
                }
            }
        }

        // 海报外下方的清晰片名与元信息
        Column(
            modifier = Modifier
                .fillMaxWidth()
                .padding(horizontal = 2.dp),
            verticalArrangement = Arrangement.spacedBy(2.dp)
        ) {
            Text(
                text = item.title,
                color = titleColor,
                style = TvTypography.CardTitle,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis
            )
            if (subMeta.isNotBlank()) {
                Text(
                    text = subMeta,
                    color = TvPalette.TextSecondary,
                    style = TvTypography.NumericSmall,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis
                )
            }
        }
    }
}

/**
 * 16:9 宽屏继续观看卡（无灰框、标题与剩余时长外置下方，完整保留长按操作菜单）。
 */
@Composable
private fun TvContinueWatchingCard(
    apiClient: RockPanApiClient,
    thumbnailCacheManager: ThumbnailCacheManager,
    item: MediaContinueWatchingDto,
    isLaunching: Boolean,
    onClick: () -> Unit,
    onLongClick: () -> Unit,
    onFocused: () -> Unit,
    modifier: Modifier = Modifier,
    cardFocusRequester: FocusRequester? = null
) {
    var focused by remember { mutableStateOf(false) }
    val titleColor by animateColorAsState(
        targetValue = if (focused) TvPalette.FocusRing else TvPalette.TextPrimary,
        label = "cwTitleColor"
    )
    val parsed = remember(item.fileName, item.title) {
        parseTvVideoTitle(item.fileName.ifBlank { item.title })
    }
    val artworkRef = remember(item) { resolveTvContinueWatchingArtworkSource(item) }
    val displayTitle = item.title.ifBlank { parsed.displayTitle }
    val ratio = if (!item.isUpNext && item.durationSec > 0) {
        (item.positionSec / item.durationSec).toFloat().coerceIn(0f, 1f)
    } else {
        null
    }
    val topPill = when {
        item.isUpNext -> "下一集待看"
        item.episodeBadge.isNotBlank() -> item.episodeBadge
        else -> item.driveLabel.ifBlank { null }
    }
    val durPill = if (!item.isUpNext && item.durationSec > 0) {
        formatMediaDuration((item.durationSec * 1000).toLong())
    } else {
        null
    }
    val subLine = when {
        isLaunching -> "正在加载剧集…"
        item.isUpNext -> listOf(item.episodeBadge, item.driveLabel).filter { it.isNotBlank() }.joinToString(" · ")
        item.durationSec > 0 -> {
            val pos = formatMediaDuration((item.positionSec * 1000).toLong())
            val rem = formatTvRemainingText(item.positionSec, item.durationSec)
            "看到 $pos · $rem"
        }
        else -> formatTvRemainingText(item.positionSec, item.durationSec)
    }

    Column(
        modifier = modifier.width(268.dp),
        verticalArrangement = Arrangement.spacedBy(8.dp)
    ) {
        TvPosterCardSurface(
            onClick = onClick,
            onLongClick = onLongClick,
            modifier = Modifier
                .fillMaxWidth()
                .aspectRatio(16f / 9f)
                .then(if (cardFocusRequester != null) Modifier.focusRequester(cardFocusRequester) else Modifier),
            focusedScale = 1.05f,
            onFocusChanged = { isFocused ->
                focused = isFocused
                if (isFocused) onFocused()
            }
        ) {
            TvCinemaPosterArtwork(
                apiClient = apiClient,
                thumbnailCacheManager = thumbnailCacheManager,
                driveId = artworkRef?.driveId.orEmpty(),
                posterPath = artworkRef?.path.orEmpty(),
                titleSeed = displayTitle,
                episodeBadge = item.episodeBadge.ifBlank { parsed.episodeBadge },
                qualityTags = item.qualityTags.ifEmpty { parsed.qualityTags },
                topLeftPill = topPill,
                topLeftAccent = if (item.isUpNext) TvPalette.Warning else TvPalette.TextPrimary,
                bottomRightPill = durPill,
                progressRatio = ratio,
                imageWidthPx = 540,
                showFocusSheen = focused,
                modifier = Modifier.fillMaxSize()
            )
        }
        Column(
            modifier = Modifier
                .fillMaxWidth()
                .padding(horizontal = 2.dp),
            verticalArrangement = Arrangement.spacedBy(2.dp)
        ) {
            Text(
                text = displayTitle,
                color = titleColor,
                style = TvTypography.CardTitle,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis
            )
            Text(
                text = subLine,
                color = TvPalette.TextSecondary,
                style = TvTypography.NumericSmall,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis
            )
        }
    }
}

@OptIn(ExperimentalComposeUiApi::class)
@Composable
fun TvMediaLibraryScreen(
    apiClient: RockPanApiClient,
    thumbnailCacheManager: ThumbnailCacheManager,
    refreshTick: Int,
    restoreFocusTick: Int = 0,
    isCoveredByOverlay: Boolean = false,
    onOverlayModeChanged: (Boolean) -> Unit = {},
    onOpenDrivesTab: () -> Unit = {},
    onOpenDrive: (driveId: String, path: String) -> Unit,
    onAddDrive: () -> Unit = {},
    onPlayVideo: (driveId: String, videos: List<DriveFileEntryDto>, index: Int, posterByPath: Map<String, String>) -> Unit
) {
    val scope = rememberCoroutineScope()
    val mainListState = rememberLazyListState()
    val continueRowState = rememberLazyListState()
    val cardFocusRequesters = remember { mutableMapOf<String, FocusRequester>() }
    val sourceManagerBackFocus = remember { FocusRequester() }
    fun requesterFor(key: String): FocusRequester = cardFocusRequesters.getOrPut(key) { FocusRequester() }

    var loading by remember { mutableStateOf(true) }
    var scanning by remember { mutableStateOf(false) }
    var statusTip by remember { mutableStateOf<String?>(null) }
    var errorMsg by remember { mutableStateOf<String?>(null) }
    var visibleDrives by remember { mutableStateOf<List<DriveEntityDto>>(emptyList()) }
    var library by remember { mutableStateOf(MediaLibraryResponseDto()) }
    var recentItems by remember { mutableStateOf<List<RecentMediaProgressItemDto>>(emptyList()) }
    var favFolders by remember { mutableStateOf<List<QuickAccessItemDto>>(emptyList()) }

    var kindFilter by rememberSaveable { mutableStateOf("all") }
    var driveFilter by rememberSaveable { mutableStateOf("") }
    var lastFocusedKey by rememberSaveable { mutableStateOf("") }
    var innerRestoreTick by remember { mutableIntStateOf(0) }
    var activeDetail by remember { mutableStateOf<MediaLibraryItemDto?>(null) }
    var focusedHero by remember { mutableStateOf<TvHeroShowcase?>(null) }
    var showSourceManager by remember { mutableStateOf(false) }
    var launchingKey by remember { mutableStateOf<String?>(null) }
    var pendingContinueAction by remember { mutableStateOf<MediaContinueWatchingDto?>(null) }
    var reloadTick by remember { mutableIntStateOf(0) }

    LaunchedEffect(activeDetail != null, showSourceManager) {
        onOverlayModeChanged(activeDetail != null || showSourceManager)
    }
    DisposableEffect(Unit) {
        onDispose { onOverlayModeChanged(false) }
    }

    fun loadAll() {
        scope.launch {
            loading = true
            errorMsg = null
            runCatching {
                coroutineScope {
                    val drivesDef = async { apiClient.listDrives() }
                    val libDef = async { runCatching { apiClient.getMediaLibrary() }.getOrNull() }
                    val recentDef = async { runCatching { apiClient.getRecentMediaProgress(16) }.getOrNull() }
                    val qaDef = async { runCatching { apiClient.getQuickAccess() }.getOrNull() }
                    Quadruple(drivesDef.await(), libDef.await(), recentDef.await(), qaDef.await())
                }
            }.onSuccess { (dr, lib, rec, qa) ->
                val filteredDrives = dr.drives.filter {
                    !it.isTempShare && !isWholeDriveEncrypted(it.crypt.enabled, it.crypt.scopePrefix)
                }
                visibleDrives = filteredDrives
                val visibleIds = filteredDrives.map { it.id }.toSet()
                val loadedLib = lib ?: MediaLibraryResponseDto()
                library = loadedLib
                recentItems = rec?.items.orEmpty().filter { it.driveId in visibleIds }
                favFolders = filterTvFavoriteFolders(qa?.favorites.orEmpty())
                    .filter { it.driveId in visibleIds }
                activeDetail?.let { cur ->
                    val refreshed = (loadedLib.series + loadedLib.movies).firstOrNull { it.id == cur.id }
                    if (refreshed != null) activeDetail = refreshed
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
        val launchId = "${cw.driveId}:${cw.path}"
        if (launchingKey != null) return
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
        launchingKey = launchId
        scope.launch {
            try {
                val dir = parentRelPath(cw.path)
                val entries = runCatching { apiClient.listDriveFiles(cw.driveId, dir).entries }.getOrNull().orEmpty()
                val siblings = collectTvSiblingVideos(entries)
                if (siblings.isNotEmpty()) {
                    val idx = siblings.indexOfFirst { it.path == cw.path }
                    val posters = buildMap {
                        siblings.forEach { v ->
                            val f = findTvPosterForVideo(v, entries)?.path.orEmpty()
                            if (f.isNotBlank()) put(v.path, f)
                        }
                        if (cw.posterPath.isNotBlank() && !containsKey(cw.path)) put(cw.path, cw.posterPath)
                    }
                    if (idx >= 0) {
                        onPlayVideo(cw.driveId, siblings, idx, posters)
                    } else {
                        val entry = DriveFileEntryDto(name = cw.fileName.ifBlank { cw.title }, path = cw.path, category = "video")
                        onPlayVideo(
                            cw.driveId,
                            listOf(entry),
                            0,
                            if (cw.posterPath.isNotBlank()) mapOf(cw.path to cw.posterPath) else emptyMap()
                        )
                    }
                } else {
                    val entry = DriveFileEntryDto(name = cw.fileName.ifBlank { cw.title }, path = cw.path, category = "video")
                    onPlayVideo(
                        cw.driveId,
                        listOf(entry),
                        0,
                        if (cw.posterPath.isNotBlank()) mapOf(cw.path to cw.posterPath) else emptyMap()
                    )
                }
            } finally {
                launchingKey = null
            }
        }
    }

    LaunchedEffect(apiClient, refreshTick, reloadTick) {
        loadAll()
    }

    // 长按继续观看卡片操作菜单（完整保留原首页能力）
    pendingContinueAction?.let { cw ->
        val cleanTitle = cw.title.ifBlank { parseTvVideoTitle(cw.fileName).displayTitle }
        val linkedShow = if (cw.libraryItemId.isNotBlank()) {
            (library.series + library.movies).firstOrNull { it.id == cw.libraryItemId }
        } else {
            null
        }
        AlertDialog(
            onDismissRequest = { pendingContinueAction = null },
            containerColor = TvPalette.SurfaceOverlay,
            titleContentColor = TvPalette.TextPrimary,
            textContentColor = TvPalette.TextSecondary,
            title = {
                Text(
                    text = cleanTitle,
                    style = TvTypography.SectionTitle,
                    maxLines = 2,
                    overflow = TextOverflow.Ellipsis
                )
            },
            text = {
                Text(
                    text = "${cw.driveLabel} · ${parentRelPath(cw.path)}",
                    style = TvTypography.Body
                )
            },
            confirmButton = {
                TextButton(onClick = {
                    pendingContinueAction = null
                    playContinueItem(cw)
                }) { Text("立即播放", style = TvTypography.BodyMedium, color = TvPalette.FocusRing) }
            },
            dismissButton = {
                Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    if (linkedShow != null) {
                        TextButton(onClick = {
                            pendingContinueAction = null
                            activeDetail = linkedShow
                        }) { Text("查看详情", style = TvTypography.BodyMedium, color = TvPalette.TextPrimary) }
                    }
                    TextButton(onClick = {
                        pendingContinueAction = null
                        onOpenDrive(cw.driveId, parentRelPath(cw.path))
                    }) { Text("打开所在目录", style = TvTypography.BodyMedium, color = TvPalette.TextPrimary) }
                    if (!cw.isUpNext) {
                        TextButton(onClick = {
                            pendingContinueAction = null
                            scope.launch {
                                runCatching {
                                    apiClient.saveMediaProgress(cw.driveId, cw.path, 0.0, cw.durationSec, cw.posterPath)
                                }.onSuccess {
                                    recentItems = recentItems.filterNot { it.driveId == cw.driveId && it.path == cw.path }
                                    library = library.copy(
                                        continueWatching = library.continueWatching.filterNot {
                                            it.driveId == cw.driveId && it.path == cw.path
                                        }
                                    )
                                    statusTip = "已从继续观看移除"
                                }.onFailure {
                                    statusTip = it.message ?: "移除失败"
                                }
                            }
                        }) { Text("移除记录", style = TvTypography.BodyMedium, color = TvPalette.Danger) }
                    }
                    TextButton(onClick = { pendingContinueAction = null }) {
                        Text("取消", style = TvTypography.BodyMedium, color = TvPalette.TextSecondary)
                    }
                }
            }
        )
    }

    val continueItems = remember(library.continueWatching, recentItems) {
        mergeTvContinueWatching(library.continueWatching, recentItems, maxItems = 16)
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
    val emptyState = remember(visibleDrives.size, library.sources.size, library.series.size, library.movies.size) {
        resolveTvLibraryEmptyState(
            visibleDriveCount = visibleDrives.size,
            sourceCount = library.sources.size,
            itemCount = library.series.size + library.movies.size
        )
    }

    // 决定当前动态 Hero 展示内容并施加 150ms 焦点停留防抖（快速连按方向键时不频繁请求 1280px 剧照）
    val defaultHero = remember(continueItems, allItems) {
        allItems.firstOrNull()?.let { buildTvHeroShowcaseFromLibraryItem(it) }
            ?: continueItems.firstOrNull()?.let { buildTvHeroShowcaseFromContinueWatching(it) }
    }
    val pendingHero = focusedHero ?: defaultHero
    var activeHero by remember { mutableStateOf<TvHeroShowcase?>(null) }
    LaunchedEffect(pendingHero) {
        val target = pendingHero
        if (target == null) {
            activeHero = null
        } else if (activeHero == null) {
            activeHero = target
        } else if (activeHero != target) {
            delay(TV_HERO_FOCUS_DEBOUNCE_MS)
            activeHero = target
        }
    }

    val curDetail = activeDetail
    val hasInnerOverlay = curDetail != null || showSourceManager
    val isBaseCovered = hasInnerOverlay || isCoveredByOverlay

    // 从详情页 / 目录管理 / 播放器 / 添加网盘返回后，滚动定位并恢复焦点到来源卡片
    LaunchedEffect(restoreFocusTick, innerRestoreTick, isBaseCovered) {
        if (isBaseCovered) return@LaunchedEffect
        if (restoreFocusTick == 0 && innerRestoreTick == 0) return@LaunchedEffect
        val targetKey = lastFocusedKey
        if (targetKey.isBlank()) return@LaunchedEffect
        if (targetKey.startsWith("cw:")) {
            val cwIdx = continueItems.indexOfFirst { "cw:${it.driveId}:${it.path}" == targetKey }
            if (cwIdx >= 0) {
                val railIdx = (if (statusTip != null) 1 else 0) + (if (errorMsg != null) 1 else 0)
                if (mainListState.layoutInfo.visibleItemsInfo.none { it.index == railIdx }) {
                    runCatching { mainListState.scrollToItem(railIdx) }
                }
                if (continueRowState.layoutInfo.visibleItemsInfo.none { it.index == cwIdx }) {
                    runCatching { continueRowState.scrollToItem(cwIdx) }
                }
            }
        } else if (targetKey.startsWith("lib:")) {
            val itemIdx = allItems.indexOfFirst { "lib:${it.id}" == targetKey }
            if (itemIdx >= 0) {
                val rowOffset = (if (statusTip != null) 1 else 0) +
                    (if (errorMsg != null) 1 else 0) +
                    (if (continueItems.isNotEmpty()) 1 else 0) +
                    1
                val targetRowItemIdx = rowOffset + (itemIdx / 5)
                if (mainListState.layoutInfo.visibleItemsInfo.none { it.index == targetRowItemIdx }) {
                    runCatching { mainListState.scrollToItem(targetRowItemIdx) }
                }
            }
        }
        delay(60L)
        runCatching { cardFocusRequesters[targetKey]?.requestFocus() }
    }

    LaunchedEffect(showSourceManager) {
        if (showSourceManager) {
            delay(60L)
            runCatching { sourceManagerBackFocus.requestFocus() }
        }
    }

    Box(modifier = Modifier.fillMaxSize()) {
        // 底层主界面常驻组合（不因打开详情/管理目录而销毁滚动位置）
        Box(
            modifier = Modifier
                .fillMaxSize()
                .focusProperties {
                    canFocus = !isBaseCovered
                    if (isBaseCovered) {
                        enter = { FocusRequester.Cancel }
                    }
                }
                .focusGroup()
        ) {
            if (loading && visibleDrives.isEmpty() && allItems.isEmpty() && continueItems.isEmpty()) {
                Box(modifier = Modifier.fillMaxSize(), contentAlignment = Alignment.Center) {
                    CircularProgressIndicator(color = TvPalette.FocusRing)
                }
            } else if (emptyState != TvLibraryEmptyState.READY) {
                // 空库 / 无网盘影院引导态
                LazyColumn(
                    modifier = Modifier.fillMaxSize(),
                    contentPadding = TvTopBarContentPadding,
                    verticalArrangement = Arrangement.spacedBy(24.dp)
                ) {
                    if (statusTip != null) item { Text(statusTip.orEmpty(), color = TvPalette.Success, style = TvTypography.LabelMedium) }
                    if (errorMsg != null) item { Text(errorMsg.orEmpty(), color = TvPalette.Danger, style = TvTypography.LabelMedium) }

                    item {
                        TvCinemaEmptyGuide(
                            emptyState = emptyState,
                            favoriteFolderCount = favFolders.size,
                            scanning = scanning,
                            onImportFavorites = { importFavoritesAndScan() },
                            onOpenDrivesTab = onOpenDrivesTab,
                            onAddDrive = onAddDrive
                        )
                    }

                    if (continueItems.isNotEmpty()) {
                        item {
                            Column(verticalArrangement = Arrangement.spacedBy(12.dp)) {
                                Text("继续观看", color = TvPalette.TextPrimary, style = TvTypography.SectionTitle)
                                LazyRow(
                                    state = continueRowState,
                                    horizontalArrangement = Arrangement.spacedBy(16.dp),
                                    contentPadding = PaddingValues(end = 16.dp)
                                ) {
                                    items(continueItems, key = { it.key.ifBlank { "${it.driveId}:${it.path}" } }) { cw ->
                                        val cwKey = "cw:${cw.driveId}:${cw.path}"
                                        TvContinueWatchingCard(
                                            apiClient = apiClient,
                                            thumbnailCacheManager = thumbnailCacheManager,
                                            item = cw,
                                            isLaunching = launchingKey == "${cw.driveId}:${cw.path}",
                                            cardFocusRequester = requesterFor(cwKey),
                                            onClick = {
                                                lastFocusedKey = cwKey
                                                playContinueItem(cw)
                                            },
                                            onLongClick = {
                                                lastFocusedKey = cwKey
                                                pendingContinueAction = cw
                                            },
                                            onFocused = {
                                                lastFocusedKey = cwKey
                                                focusedHero = buildTvHeroShowcaseFromContinueWatching(cw)
                                            }
                                        )
                                    }
                                }
                            }
                        }
                    }
                }
            } else {
                Column(modifier = Modifier.fillMaxSize()) {
                    // 顶部紧凑动态剧照 Hero（约占屏高 42%，剧照延展至顶部悬浮胶囊导航后方）
                    val shownHero = activeHero
                    if (shownHero != null) {
                        TvCinemaHeroBanner(
                            showcase = shownHero,
                            apiClient = apiClient,
                            thumbnailCacheManager = thumbnailCacheManager,
                            backdropDebounceMs = 0L
                        )
                    } else {
                        Spacer(modifier = Modifier.height(84.dp))
                    }

                    // 下方滚动区：继续观看横轨 + 筛选/扫描胶囊栏 + 5 列纯净 2:3 海报墙
                    LazyColumn(
                        state = mainListState,
                        modifier = Modifier
                            .fillMaxWidth()
                            .weight(1f),
                        contentPadding = PaddingValues(start = 48.dp, end = 48.dp, top = 8.dp, bottom = 36.dp),
                        verticalArrangement = Arrangement.spacedBy(22.dp)
                    ) {
                        if (statusTip != null) {
                            item { Text(statusTip.orEmpty(), color = TvPalette.Success, style = TvTypography.LabelMedium) }
                        }
                        if (errorMsg != null) {
                            item { Text(errorMsg.orEmpty(), color = TvPalette.Danger, style = TvTypography.LabelMedium) }
                        }

                        // 「继续观看」16:9 横轨（含跨盘下一集待看 + 长按菜单）
                        if (continueItems.isNotEmpty()) {
                            item(key = "continue_watching_rail") {
                                Column(verticalArrangement = Arrangement.spacedBy(12.dp)) {
                                    Text(
                                        text = "继续观看",
                                        color = TvPalette.TextPrimary,
                                        style = TvTypography.SectionTitle
                                    )
                                    LazyRow(
                                        state = continueRowState,
                                        horizontalArrangement = Arrangement.spacedBy(16.dp),
                                        contentPadding = PaddingValues(vertical = 4.dp, horizontal = 2.dp)
                                    ) {
                                        items(continueItems, key = { it.key.ifBlank { "${it.driveId}:${it.path}" } }) { cw ->
                                            val cwKey = "cw:${cw.driveId}:${cw.path}"
                                            TvContinueWatchingCard(
                                                apiClient = apiClient,
                                                thumbnailCacheManager = thumbnailCacheManager,
                                                item = cw,
                                                isLaunching = launchingKey == "${cw.driveId}:${cw.path}",
                                                cardFocusRequester = requesterFor(cwKey),
                                                onClick = {
                                                    lastFocusedKey = cwKey
                                                    playContinueItem(cw)
                                                },
                                                onLongClick = {
                                                    lastFocusedKey = cwKey
                                                    pendingContinueAction = cw
                                                },
                                                onFocused = {
                                                    lastFocusedKey = cwKey
                                                    focusedHero = buildTvHeroShowcaseFromContinueWatching(cw)
                                                }
                                            )
                                        }
                                    }
                                }
                            }
                        }

                        // 分类 / 网盘筛选胶囊 + 扫描与目录管理
                        item(key = "library_filter_row") {
                            Column(verticalArrangement = Arrangement.spacedBy(10.dp)) {
                                Row(
                                    modifier = Modifier.fillMaxWidth(),
                                    horizontalArrangement = Arrangement.SpaceBetween,
                                    verticalAlignment = Alignment.CenterVertically
                                ) {
                                    Text(
                                        text = "全部影视",
                                        color = TvPalette.TextPrimary,
                                        style = TvTypography.SectionTitle
                                    )
                                    Text(
                                        text = "${library.totalSeries} 部剧集 · ${library.totalMovies} 部电影 · ${formatTvLibraryScanTime(library.scannedAt, nowUnix)}",
                                        color = TvPalette.TextMuted,
                                        style = TvTypography.NumericSmall
                                    )
                                }
                                LazyRow(
                                    horizontalArrangement = Arrangement.spacedBy(10.dp),
                                    contentPadding = PaddingValues(vertical = 4.dp)
                                ) {
                                    val tabs = listOf(
                                        "all" to "全部 (${library.totalSeries + library.totalMovies})",
                                        "series" to "剧集 (${library.totalSeries})",
                                        "movie" to "电影 (${library.totalMovies})"
                                    )
                                    items(tabs, key = { it.first }) { (key, label) ->
                                        TvFilterChip(
                                            label = label,
                                            selected = kindFilter == key,
                                            onClick = { kindFilter = key }
                                        )
                                    }
                                    if (driveFilters.size >= 2) {
                                        item(key = "drv_all") {
                                            TvFilterChip(
                                                label = "全部网盘",
                                                selected = driveFilter.isBlank(),
                                                onClick = { driveFilter = "" }
                                            )
                                        }
                                        items(driveFilters, key = { "drv:${it.key}" }) { (id, lbl) ->
                                            TvFilterChip(
                                                label = lbl,
                                                selected = driveFilter == id,
                                                onClick = { driveFilter = id }
                                            )
                                        }
                                    }
                                    item(key = "manage_sources") {
                                        TvFilterChip(
                                            label = "管理目录 (${library.sources.size})",
                                            selected = false,
                                            leadingIcon = Icons.Outlined.Folder,
                                            onClick = {
                                                lastFocusedKey = "action:manage_sources"
                                                showSourceManager = true
                                            },
                                            modifier = Modifier.focusRequester(requesterFor("action:manage_sources"))
                                        )
                                    }
                                    item(key = "scan_refresh") {
                                        TvFilterChip(
                                            label = if (scanning) "正在扫描…" else "扫描刷新",
                                            selected = scanning,
                                            leadingIcon = Icons.Outlined.Refresh,
                                            onClick = { triggerScan() }
                                        )
                                    }
                                }
                            }
                        }

                        // 5 列纯净 2:3 海报墙（widthPx = 540，标题外置下方）
                        if (allItems.isEmpty()) {
                            item {
                                Box(
                                    modifier = Modifier
                                        .fillMaxWidth()
                                        .background(TvPalette.Surface, RoundedCornerShape(16.dp))
                                        .padding(28.dp),
                                    contentAlignment = Alignment.Center
                                ) {
                                    Text(
                                        text = "当前筛选条件下暂无影片，可切换上方分类或点击「扫描刷新」",
                                        color = TvPalette.TextSecondary,
                                        style = TvTypography.Body
                                    )
                                }
                            }
                        } else {
                            val rows = allItems.chunked(5)
                            items(rows.size, key = { "row-$it-$kindFilter-$driveFilter" }) { rowIdx ->
                                val rowItems = rows[rowIdx]
                                Row(
                                    modifier = Modifier.fillMaxWidth(),
                                    horizontalArrangement = Arrangement.spacedBy(18.dp)
                                ) {
                                    rowItems.forEach { libItem ->
                                        val cardKey = "lib:${libItem.id}"
                                        TvVerticalPosterCard(
                                            apiClient = apiClient,
                                            thumbnailCacheManager = thumbnailCacheManager,
                                            item = libItem,
                                            cardFocusRequester = requesterFor(cardKey),
                                            onClick = {
                                                lastFocusedKey = cardKey
                                                activeDetail = libItem
                                            },
                                            onFocused = {
                                                lastFocusedKey = cardKey
                                                focusedHero = buildTvHeroShowcaseFromLibraryItem(libItem)
                                            },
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
                }
            }
        }

        // 沉浸详情覆盖层（关闭后无损恢复主海报墙滚动位置与焦点）
        if (curDetail != null) {
            BackHandler(enabled = !isCoveredByOverlay) {
                activeDetail = null
                innerRestoreTick += 1
            }
            Box(
                modifier = Modifier
                    .fillMaxSize()
                    .zIndex(10f)
            ) {
                TvMediaDetailOverlay(
                    item = curDetail,
                    apiClient = apiClient,
                    thumbnailCacheManager = thumbnailCacheManager,
                    restoreFocusTick = restoreFocusTick,
                    isCoveredByOverlay = isCoveredByOverlay,
                    onBack = {
                        activeDetail = null
                        innerRestoreTick += 1
                    },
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
                        val posterRef = resolveTvLibraryPosterSource(movie)
                        val posters = if (posterRef != null && posterRef.driveId == movie.driveId) {
                            mapOf(movie.videoPath to posterRef.path)
                        } else {
                            emptyMap()
                        }
                        onPlayVideo(movie.driveId, listOf(entry), 0, posters)
                    },
                    onPlayEpisode = { show, si, ei ->
                        val bundle = collectTvSeasonPlaybackPayload(show, si, ei)
                        if (bundle != null) {
                            onPlayVideo(bundle.driveId, bundle.videos, bundle.initialIndex, bundle.posterByPath)
                        }
                    }
                )
            }
        }

        // 影视库目录管理覆盖层（关闭后无损恢复主海报墙滚动位置与焦点）
        if (showSourceManager) {
            BackHandler(enabled = !isCoveredByOverlay) {
                showSourceManager = false
                innerRestoreTick += 1
            }
            Column(
                modifier = Modifier
                    .fillMaxSize()
                    .zIndex(12f)
                    .background(TvPalette.Background)
                    .padding(TvOverscanPadding),
                verticalArrangement = Arrangement.spacedBy(18.dp)
            ) {
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.SpaceBetween,
                    verticalAlignment = Alignment.CenterVertically
                ) {
                    Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
                        Text("管理影视库目录", color = TvPalette.TextPrimary, style = TvTypography.ScreenTitle)
                        Text(
                            text = "仅支持非加密网盘目录；加入后会自动识别季集、本地 .nfo 与高清海报",
                            color = TvPalette.TextSecondary,
                            style = TvTypography.Label
                        )
                    }
                    Row(horizontalArrangement = Arrangement.spacedBy(12.dp)) {
                        if (favFolders.isNotEmpty()) {
                            TvGlassButton(
                                label = "导入常看目录",
                                icon = Icons.Outlined.Folder,
                                accentContent = true,
                                onClick = { importFavoritesAndScan() }
                            )
                        }
                        TvPrimaryButton(
                            label = "返回影视库",
                            icon = Icons.AutoMirrored.Outlined.ArrowBack,
                            onClick = {
                                showSourceManager = false
                                innerRestoreTick += 1
                            },
                            modifier = Modifier.focusRequester(sourceManagerBackFocus)
                        )
                    }
                }
                if (statusTip != null) Text(statusTip.orEmpty(), color = TvPalette.Success, style = TvTypography.LabelMedium)
                if (errorMsg != null) Text(errorMsg.orEmpty(), color = TvPalette.Danger, style = TvTypography.LabelMedium)

                LazyColumn(
                    modifier = Modifier.weight(1f),
                    verticalArrangement = Arrangement.spacedBy(12.dp)
                ) {
                    if (library.sources.isEmpty()) {
                        item {
                            Box(
                                modifier = Modifier
                                    .fillMaxWidth()
                                    .background(TvPalette.Surface, RoundedCornerShape(16.dp))
                                    .padding(28.dp)
                            ) {
                                Text(
                                    text = "暂未添加影视库目录。可前往「网盘」浏览任意非加密文件夹后点击「加入影视库」。",
                                    color = TvPalette.TextSecondary,
                                    style = TvTypography.Body
                                )
                            }
                        }
                    }
                    items(library.sources, key = { it.id }) { src ->
                        Row(
                            modifier = Modifier
                                .fillMaxWidth()
                                .background(TvPalette.Surface, RoundedCornerShape(16.dp))
                                .border(1.dp, TvPalette.Border.copy(alpha = 0.5f), RoundedCornerShape(16.dp))
                                .padding(horizontal = 20.dp, vertical = 14.dp),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(14.dp)
                        ) {
                            Icon(
                                Icons.Outlined.Folder,
                                contentDescription = null,
                                tint = TvPalette.Warning,
                                modifier = Modifier.size(26.dp)
                            )
                            Column(modifier = Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(3.dp)) {
                                Text(src.name.ifBlank { src.path }, color = TvPalette.TextPrimary, style = TvTypography.CardTitle)
                                Text("${src.driveLabel} · ${src.path}", color = TvPalette.TextSecondary, style = TvTypography.Label)
                            }
                            TvGlassButton(label = "扫描", icon = Icons.Outlined.Refresh, onClick = { triggerScan(src.id) })
                            TvGlassButton(
                                label = "移除",
                                dangerContent = true,
                                onClick = {
                                    scope.launch {
                                        runCatching { apiClient.deleteMediaLibrarySource(src.id) }
                                            .onSuccess {
                                                statusTip = "已移除「${src.name}」"
                                                reloadTick += 1
                                            }
                                            .onFailure { errorMsg = it.message ?: "移除失败" }
                                    }
                                }
                            )
                        }
                    }
                }
            }
        }
    }
}

/**
 * 沉浸式影片/剧集详情页（交付物 3）：
 * - 元信息标签使用 FlowRow 防溢出裁切；
 * - 剧集选集升级为 16:9 横向剧照卡（LazyRow），保留切季器与自动聚焦主播放按钮。
 */
@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun TvMediaDetailOverlay(
    item: MediaLibraryItemDto,
    apiClient: RockPanApiClient,
    thumbnailCacheManager: ThumbnailCacheManager,
    restoreFocusTick: Int = 0,
    isCoveredByOverlay: Boolean = false,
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
    val episodeRowState = rememberLazyListState()
    val episodeFocusRequesters = remember(item.id) { mutableMapOf<String, FocusRequester>() }
    var lastFocusedDetailKey by remember(item.id) { mutableStateOf("primary_play") }

    LaunchedEffect(item.id) {
        delay(60L)
        runCatching { playFocusRequester.requestFocus() }
    }
    LaunchedEffect(restoreFocusTick, isCoveredByOverlay) {
        if (restoreFocusTick == 0 || isCoveredByOverlay) return@LaunchedEffect
        delay(60L)
        if (lastFocusedDetailKey == "primary_play") {
            runCatching { playFocusRequester.requestFocus() }
        } else {
            val activeSeason = item.seasons.getOrNull(selectedSeasonIdx)
            val epIdx = activeSeason?.episodes?.indexOfFirst { "ep:$selectedSeasonIdx:${it.driveId}:${it.path}" == lastFocusedDetailKey } ?: -1
            if (epIdx >= 0 && episodeRowState.layoutInfo.visibleItemsInfo.none { it.index == epIdx }) {
                runCatching { episodeRowState.scrollToItem(epIdx) }
                delay(40L)
            }
            runCatching { episodeFocusRequesters[lastFocusedDetailKey]?.requestFocus() ?: playFocusRequester.requestFocus() }
        }
    }
    val ratingText = formatTvRatingBadge(item.rating)
    val backdropRef = remember(item) { resolveTvLibraryBackdropSource(item, fallbackToPoster = true) }
    val posterRef = remember(item) { resolveTvLibraryPosterSource(item) }
    val primaryAction = remember(item) { resolveTvSeriesPrimaryAction(item) }

    Box(
        modifier = Modifier
            .fillMaxSize()
            .background(TvPalette.Background)
    ) {
        if (backdropRef != null) {
            val bgUrl = remember(backdropRef.driveId, backdropRef.path) {
                apiClient.buildThumbnailUrl(backdropRef.driveId, backdropRef.path, widthPx = 1280)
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
                            0.0f to TvPalette.ScrimMedium,
                            0.45f to TvPalette.ScrimHeavy,
                            1.0f to TvPalette.Background
                        )
                    )
            )
        }

        LazyColumn(
            modifier = Modifier.fillMaxSize(),
            contentPadding = TvOverscanPadding,
            verticalArrangement = Arrangement.spacedBy(24.dp)
        ) {
            item {
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.spacedBy(28.dp),
                    verticalAlignment = Alignment.Top
                ) {
                    // 高清 2:3 详情海报
                    Box(
                        modifier = Modifier
                            .width(176.dp)
                            .aspectRatio(2f / 3f)
                            .clip(RoundedCornerShape(14.dp))
                            .background(TvPalette.Surface)
                            .border(1.dp, TvPalette.BorderSubtle, RoundedCornerShape(14.dp))
                    ) {
                        if (posterRef != null) {
                            val pUrl = remember(posterRef.driveId, posterRef.path) {
                                apiClient.buildThumbnailUrl(posterRef.driveId, posterRef.path, widthPx = 540)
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
                                modifier = Modifier
                                    .size(48.dp)
                                    .align(Alignment.Center)
                            )
                        }
                    }

                    Column(
                        modifier = Modifier.weight(1f),
                        verticalArrangement = Arrangement.spacedBy(12.dp)
                    ) {
                        Text(
                            text = item.title,
                            color = TvPalette.TextPrimary,
                            style = TvTypography.HeroTitle
                        )
                        if (item.originalTitle.isNotBlank() && !item.originalTitle.equals(item.title, ignoreCase = true)) {
                            Text(
                                text = item.originalTitle,
                                color = TvPalette.TextSecondary,
                                style = TvTypography.Body
                            )
                        }

                        // 防溢出自动换行元信息标签行
                        FlowRow(
                            horizontalArrangement = Arrangement.spacedBy(8.dp),
                            verticalArrangement = Arrangement.spacedBy(8.dp)
                        ) {
                            if (item.year > 0) TvMetaPill("${item.year}", TvPalette.TextPrimary)
                            if (ratingText.isNotBlank()) TvMetaPill(ratingText, TvPalette.Warning)
                            item.genres.take(4).forEach { TvMetaPill(it, TvPalette.TextSecondary) }
                            (item.qualityTags + item.audioTags).distinct().take(5).forEach { tag ->
                                TvTechBadge(tag = tag)
                            }
                            if (item.driveIds.size > 1) {
                                TvMetaPill("跨 ${item.driveIds.size} 个网盘", TvPalette.Success)
                            } else if (item.driveLabel.isNotBlank()) {
                                TvMetaPill(item.driveLabel, TvPalette.TextSecondary)
                            }
                        }

                        if (item.plot.isNotBlank()) {
                            Text(
                                text = item.plot,
                                color = TvPalette.TextPrimary.copy(alpha = 0.92f),
                                style = TvTypography.Body,
                                maxLines = 4,
                                overflow = TextOverflow.Ellipsis
                            )
                        }
                        if (item.actors.isNotEmpty()) {
                            Text(
                                text = "主演：${item.actors.take(6).joinToString(" / ")}",
                                color = TvPalette.TextSecondary,
                                style = TvTypography.Label,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis
                            )
                        }

                        Spacer(modifier = Modifier.height(4.dp))

                        FlowRow(
                            horizontalArrangement = Arrangement.spacedBy(12.dp),
                            verticalArrangement = Arrangement.spacedBy(10.dp)
                        ) {
                            if (item.kind == "movie") {
                                val label = if (item.positionSec >= 3.0 && !item.completed) {
                                    "继续播放 (${formatMediaDuration((item.positionSec * 1000).toLong())})"
                                } else {
                                    "立即播放"
                                }
                                TvPrimaryButton(
                                    label = label,
                                    icon = Icons.Outlined.PlayArrow,
                                    onClick = {
                                        lastFocusedDetailKey = "primary_play"
                                        onPlayMovie(item)
                                    },
                                    modifier = Modifier.focusRequester(playFocusRequester)
                                )
                            } else if (primaryAction != null) {
                                TvPrimaryButton(
                                    label = primaryAction.label,
                                    icon = Icons.Outlined.PlayArrow,
                                    onClick = {
                                        lastFocusedDetailKey = "primary_play"
                                        onPlayEpisode(item, primaryAction.seasonIndex, primaryAction.episodeIndex)
                                    },
                                    modifier = Modifier.focusRequester(playFocusRequester)
                                )
                            }
                            TvGlassButton(
                                label = "打开所在目录",
                                icon = Icons.Outlined.FolderOpen,
                                onClick = { onOpenDir(item.driveId, item.dirPath) }
                            )
                            TvGlassButton(
                                label = "返回",
                                icon = Icons.AutoMirrored.Outlined.ArrowBack,
                                onClick = onBack
                            )
                        }
                    }
                }
            }

            // 剧集切季器 + 16:9 横向选集剧照卡（LazyRow）
            if (item.kind == "series" && item.seasons.isNotEmpty()) {
                item {
                    Column(verticalArrangement = Arrangement.spacedBy(14.dp)) {
                        LazyRow(
                            horizontalArrangement = Arrangement.spacedBy(10.dp),
                            contentPadding = PaddingValues(vertical = 2.dp)
                        ) {
                            items(item.seasons.size) { idx ->
                                val sc = item.seasons[idx]
                                TvFilterChip(
                                    label = "${buildTvSeasonLabel(sc.season)} (${sc.episodes.size})",
                                    selected = idx == selectedSeasonIdx,
                                    onClick = { selectedSeasonIdx = idx }
                                )
                            }
                        }

                        val activeSeason = item.seasons.getOrNull(selectedSeasonIdx) ?: item.seasons.first()
                        LazyRow(
                            state = episodeRowState,
                            horizontalArrangement = Arrangement.spacedBy(16.dp),
                            contentPadding = PaddingValues(top = 4.dp, bottom = 12.dp, end = 16.dp)
                        ) {
                            items(activeSeason.episodes.size, key = { "ep-$selectedSeasonIdx-$it" }) { ei ->
                                val ep = activeSeason.episodes[ei]
                                val epKey = "ep:$selectedSeasonIdx:${ep.driveId}:${ep.path}"
                                val epRequester = episodeFocusRequesters.getOrPut(epKey) { FocusRequester() }
                                TvEpisodeStillCard(
                                    item = item,
                                    season = activeSeason,
                                    episode = ep,
                                    apiClient = apiClient,
                                    thumbnailCacheManager = thumbnailCacheManager,
                                    cardFocusRequester = epRequester,
                                    onFocused = { lastFocusedDetailKey = epKey },
                                    onClick = {
                                        lastFocusedDetailKey = epKey
                                        onPlayEpisode(item, selectedSeasonIdx, ei)
                                    }
                                )
                            }
                        }
                    }
                }
            }
        }
    }
}

/**
 * 16:9 横向选集剧照卡：展示单集剧照/背景图回退/暗色胶片占位、集数、清洗后标题、时长与进度条。
 */
@Composable
private fun TvEpisodeStillCard(
    item: MediaLibraryItemDto,
    season: MediaLibrarySeasonDto,
    episode: MediaLibraryEpisodeDto,
    apiClient: RockPanApiClient,
    thumbnailCacheManager: ThumbnailCacheManager,
    onClick: () -> Unit,
    cardFocusRequester: FocusRequester? = null,
    onFocused: (() -> Unit)? = null
) {
    var focused by remember { mutableStateOf(false) }
    val titleColor by animateColorAsState(
        targetValue = if (focused) TvPalette.FocusRing else TvPalette.TextPrimary,
        label = "epStillTitleColor"
    )
    val stillRef = remember(item, season, episode) {
        resolveTvEpisodeStillSource(item, season, episode)
    }
    val epCode = if (episode.episode > 0) "E${episode.episode.toString().padStart(2, '0')}" else "剧集"
    val cleanEpTitle = remember(episode.title, episode.fileName) {
        val raw = episode.title.ifBlank { episode.fileName }
        parseTvVideoTitle(raw).displayTitle
    }
    val durPill = if (episode.durationSec > 0) {
        formatMediaDuration((episode.durationSec * 1000).toLong())
    } else {
        null
    }
    val ratio = when {
        episode.completed -> 1f
        episode.durationSec > 0 && episode.positionSec >= 3.0 ->
            (episode.positionSec / episode.durationSec).toFloat().coerceIn(0f, 1f)
        else -> null
    }
    val topBadge = if (episode.completed) "$epCode · 已看完" else epCode
    val metaLine = buildList {
        if (episode.completed) add("已看完")
        else if (episode.positionSec >= 3.0) add(formatTvRemainingText(episode.positionSec, episode.durationSec))
        if (item.driveIds.size > 1 && episode.driveLabel.isNotBlank()) add(episode.driveLabel)
        episode.qualityTags.firstOrNull()?.let(::add)
    }.joinToString(" · ")

    Column(
        modifier = Modifier.width(268.dp),
        verticalArrangement = Arrangement.spacedBy(8.dp)
    ) {
        TvPosterCardSurface(
            onClick = onClick,
            modifier = Modifier
                .fillMaxWidth()
                .aspectRatio(16f / 9f)
                .then(if (cardFocusRequester != null) Modifier.focusRequester(cardFocusRequester) else Modifier),
            focusedScale = 1.05f,
            onFocusChanged = { isFocused ->
                focused = isFocused
                if (isFocused) onFocused?.invoke()
            }
        ) {
            TvCinemaPosterArtwork(
                apiClient = apiClient,
                thumbnailCacheManager = thumbnailCacheManager,
                driveId = stillRef?.driveId.orEmpty(),
                posterPath = stillRef?.path.orEmpty(),
                titleSeed = "${item.title}-$epCode",
                episodeBadge = epCode,
                qualityTags = episode.qualityTags,
                topLeftPill = topBadge,
                topLeftAccent = if (episode.completed) TvPalette.Success else TvPalette.FocusRing,
                bottomRightPill = durPill,
                progressRatio = ratio,
                imageWidthPx = 540,
                showFocusSheen = focused,
                modifier = Modifier.fillMaxSize()
            )
        }
        Column(
            modifier = Modifier
                .fillMaxWidth()
                .padding(horizontal = 2.dp),
            verticalArrangement = Arrangement.spacedBy(2.dp)
        ) {
            Text(
                text = cleanEpTitle,
                color = titleColor,
                style = TvTypography.CardTitle,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis
            )
            if (metaLine.isNotBlank()) {
                Text(
                    text = metaLine,
                    color = if (episode.completed) TvPalette.Success else TvPalette.TextSecondary,
                    style = TvTypography.NumericSmall,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis
                )
            }
        }
    }
}

private data class Quadruple<A, B, C, D>(val a: A, val b: B, val c: C, val d: D)
