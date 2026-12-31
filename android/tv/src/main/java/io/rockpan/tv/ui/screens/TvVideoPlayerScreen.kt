package io.rockpan.tv.ui.screens

import android.graphics.Color as AndroidColor
import android.net.Uri
import android.view.KeyEvent as AndroidKeyEvent
import android.view.ViewGroup
import android.widget.FrameLayout
import androidx.activity.compose.BackHandler
import androidx.annotation.OptIn
import androidx.compose.animation.AnimatedVisibility
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.animation.slideInVertically
import androidx.compose.animation.slideOutVertically
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.focusGroup
import androidx.compose.foundation.focusable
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
import androidx.compose.foundation.lazy.LazyRow
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.outlined.PauseCircleOutline
import androidx.compose.material.icons.outlined.PlayCircleOutline
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.Icon
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableFloatStateOf
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableLongStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.input.key.onPreviewKeyEvent
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.viewinterop.AndroidView
import androidx.media3.common.AudioAttributes
import androidx.media3.common.C
import androidx.media3.common.MediaItem
import androidx.media3.common.MimeTypes
import androidx.media3.common.PlaybackException
import androidx.media3.common.Player
import androidx.media3.common.TrackSelectionOverride
import androidx.media3.common.Tracks
import androidx.media3.common.util.UnstableApi
import androidx.media3.datasource.okhttp.OkHttpDataSource
import androidx.media3.exoplayer.DefaultRenderersFactory
import androidx.media3.exoplayer.ExoPlayer
import androidx.media3.exoplayer.source.DefaultMediaSourceFactory
import androidx.media3.ui.AspectRatioFrameLayout
import androidx.media3.ui.CaptionStyleCompat
import androidx.media3.ui.PlayerView
import io.rockpan.app.data.api.RockPanApiClient
import io.rockpan.app.data.cache.ThumbnailCacheManager
import io.rockpan.app.data.model.DriveFileEntryDto
import io.rockpan.app.data.model.DriveSubtitleTrackDto
import io.rockpan.app.data.model.MediaMetaItemDto
import io.rockpan.app.data.model.MediaPrefsDto
import io.rockpan.app.data.model.VideoQualityOptionDto
import io.rockpan.app.data.transfer.AndroidFileBridge
import io.rockpan.app.ui.screens.files.parentRelPath
import io.rockpan.app.ui.screens.preview.PlaybackSpeedPresets
import io.rockpan.app.ui.screens.preview.clampPlaybackSpeed
import io.rockpan.app.ui.screens.preview.formatMediaDuration
import io.rockpan.app.ui.screens.preview.formatSpeedLabel
import io.rockpan.app.ui.screens.preview.isHlsStream
import io.rockpan.app.ui.screens.preview.normalizedResumePositionSec
import io.rockpan.app.ui.screens.preview.normalizedVideoQualities
import io.rockpan.app.ui.screens.preview.pickFallbackVideoQuality
import io.rockpan.app.ui.screens.preview.pickInitialVideoQuality
import io.rockpan.app.ui.screens.preview.shouldSaveResumeProgress
import io.rockpan.tv.TvPlaybackErrorKind
import io.rockpan.tv.TvPlaybackErrorPlan
import io.rockpan.tv.TvPlayerOsdAction
import io.rockpan.tv.TvPlayerOsdLayer
import io.rockpan.tv.TvPreferredSubtitleLang
import io.rockpan.tv.TvSubtitleEdgePreset
import io.rockpan.tv.TvSubtitleStyleConfig
import io.rockpan.tv.TvTrackCandidate
import io.rockpan.tv.TvTrackMemoryEntry
import io.rockpan.tv.buildTvPlayerTechBadges
import io.rockpan.tv.clampSubtitleOffsetMs
import io.rockpan.tv.classifyTvPlaybackError
import io.rockpan.tv.data.TvPrefsStore
import io.rockpan.tv.formatSubtitleOffsetLabel
import io.rockpan.tv.formatTvPlayerOsdTitle
import io.rockpan.tv.matchTvAudioTrackIndex
import io.rockpan.tv.matchTvEmbeddedSubtitleIndex
import io.rockpan.tv.matchTvExternalSubtitle
import io.rockpan.tv.normalizeTvTrackLang
import io.rockpan.tv.parseTvVideoTitle
import io.rockpan.tv.reduceTvPlayerOsdLayer
import io.rockpan.tv.shouldPassThroughTvPlayerKeys
import io.rockpan.tv.tvReconnectBackoffMs
import io.rockpan.tv.tvReconnectStageLabel
import io.rockpan.tv.tvSeekDeltaMs
import io.rockpan.tv.ui.TvFilterChip
import io.rockpan.tv.ui.TvGlassButton
import io.rockpan.tv.ui.TvPosterCardSurface
import io.rockpan.tv.ui.TvPrimaryButton
import io.rockpan.tv.ui.theme.TvPalette
import io.rockpan.tv.ui.theme.TvTypography
import kotlinx.coroutines.Job
import kotlinx.coroutines.async
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.delay
import kotlinx.coroutines.isActive
import kotlinx.coroutines.launch
import kotlin.math.abs

private enum class TvPanelTab(val label: String) {
    EPISODES("选集"),
    QUALITY("清晰度"),
    AUDIO("音轨"),
    SUBTITLE("字幕"),
    MORE("倍速与外播")
}

private data class TvEmbeddedTrack(
    val key: String,
    val group: Tracks.Group,
    val trackIndex: Int,
    val label: String,
    val selected: Boolean,
    val lang: String = "",
    val rawLabel: String = ""
)

@OptIn(UnstableApi::class)
private fun applySubtitleStyleToPlayerView(view: PlayerView?, style: TvSubtitleStyleConfig) {
    val edgeType = when (style.edge) {
        TvSubtitleEdgePreset.OUTLINE -> CaptionStyleCompat.EDGE_TYPE_OUTLINE
        TvSubtitleEdgePreset.DROP_SHADOW -> CaptionStyleCompat.EDGE_TYPE_DROP_SHADOW
        TvSubtitleEdgePreset.NONE -> CaptionStyleCompat.EDGE_TYPE_NONE
    }
    view?.subtitleView?.apply {
        setStyle(
            CaptionStyleCompat(
                style.color.argb,
                style.background.argb,
                AndroidColor.TRANSPARENT,
                edgeType,
                AndroidColor.BLACK,
                null
            )
        )
        setFractionalTextSize(style.size.fraction)
    }
}

@OptIn(UnstableApi::class)
@kotlin.OptIn(ExperimentalLayoutApi::class)
@Composable
fun TvVideoPlayerScreen(
    driveId: String,
    videos: List<DriveFileEntryDto>,
    initialIndex: Int,
    apiClient: RockPanApiClient,
    thumbnailCacheManager: ThumbnailCacheManager,
    prefsStore: TvPrefsStore,
    posterByPath: Map<String, String> = emptyMap(),
    onVideoStarted: (driveId: String, entry: DriveFileEntryDto) -> Unit = { _, _ -> },
    onClose: () -> Unit
) {
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    val playerFocusRequester = remember { FocusRequester() }
    val panelFocusRequester = remember { FocusRequester() }
    val errorPrimaryFocus = remember { FocusRequester() }
    val reconnectPrimaryFocus = remember { FocusRequester() }
    val countdownPrimaryFocus = remember { FocusRequester() }

    var currentIndex by remember { mutableIntStateOf(initialIndex.coerceIn(0, (videos.size - 1).coerceAtLeast(0))) }
    val currentEntry = videos.getOrNull(currentIndex) ?: return
    val parentDir = remember(currentEntry.path) { parentRelPath(currentEntry.path) }
    val parsedCurrent = remember(currentEntry.name) { parseTvVideoTitle(currentEntry.name) }
    val cleanDisplayTitle = remember(currentEntry.name) { formatTvPlayerOsdTitle(currentEntry.name) }

    val latestCurrentIndex by rememberUpdatedState(currentIndex)
    val latestCurrentEntry by rememberUpdatedState(currentEntry)
    val latestParentDir by rememberUpdatedState(parentDir)
    val latestVideos by rememberUpdatedState(videos)
    val latestPosterByPath by rememberUpdatedState(posterByPath)

    var isLoading by remember { mutableStateOf(true) }
    var isBuffering by remember { mutableStateOf(true) }
    var isPlaying by remember { mutableStateOf(false) }
    var errorMessage by remember { mutableStateOf<String?>(null) }
    var errorPlan by remember { mutableStateOf<TvPlaybackErrorPlan?>(null) }
    var errorDetailCode by remember { mutableStateOf("") }
    var manualHealing by remember { mutableStateOf(false) }

    var lastGoodPosMs by remember { mutableLongStateOf(0L) }
    var reconnectAttempt by remember { mutableIntStateOf(0) }
    var reconnectStage by remember { mutableStateOf<String?>(null) }
    var reconnectMax by remember { mutableIntStateOf(3) }
    var reconnectJob by remember { mutableStateOf<Job?>(null) }

    var streamUrl by remember { mutableStateOf("") }
    var qualities by remember { mutableStateOf<List<VideoQualityOptionDto>>(emptyList()) }
    var activeQuality by remember { mutableStateOf<VideoQualityOptionDto?>(null) }
    var attemptedIds by remember { mutableStateOf<Set<String>>(emptySet()) }
    var attemptSeq by remember { mutableIntStateOf(0) }
    var readyForAttempt by remember { mutableStateOf(false) }

    var externalSubs by remember { mutableStateOf<List<DriveSubtitleTrackDto>>(emptyList()) }
    var selectedSub by remember { mutableStateOf<DriveSubtitleTrackDto?>(null) }
    var selectedEmbeddedSubKey by remember { mutableStateOf<String?>(null) }
    var audioTracks by remember { mutableStateOf<List<TvEmbeddedTrack>>(emptyList()) }
    var textTracks by remember { mutableStateOf<List<TvEmbeddedTrack>>(emptyList()) }

    var dirTrackMemory by remember { mutableStateOf<TvTrackMemoryEntry?>(null) }
    var audioMemoryApplied by remember { mutableStateOf(false) }
    var subMemoryApplied by remember { mutableStateOf(false) }

    var mediaPrefs by remember { mutableStateOf(MediaPrefsDto()) }
    val latestMediaPrefs by rememberUpdatedState(mediaPrefs)
    var episodeMetaMap by remember { mutableStateOf<Map<String, MediaMetaItemDto>>(emptyMap()) }
    var playbackSpeed by remember { mutableFloatStateOf(1.0f) }
    var positionMs by remember { mutableLongStateOf(0L) }
    var durationMs by remember { mutableLongStateOf(0L) }

    // 轻重双层 OSD 状态
    var osdLayer by remember { mutableStateOf(TvPlayerOsdLayer.HIDDEN) }
    var lightOsdPing by remember { mutableIntStateOf(0) }
    var seekBadgeText by remember { mutableStateOf<String?>(null) }
    var panelTab by remember { mutableStateOf(TvPanelTab.EPISODES) }
    var hudText by remember { mutableStateOf<String?>(null) }
    var lastBackPressMs by remember { mutableLongStateOf(0L) }
    var nextCountdownSec by remember { mutableIntStateOf(0) }
    var subtitleStyle by remember(prefsStore) { mutableStateOf(prefsStore.getSubtitleStyle()) }
    var subtitleOffsetMs by remember { mutableIntStateOf(0) }
    var playerViewRef by remember { mutableStateOf<PlayerView?>(null) }

    val exoPlayer = remember(context, apiClient) {
        val dsFactory = OkHttpDataSource.Factory(apiClient.streamingHttpClient)
        val renderers = DefaultRenderersFactory(context)
            .setExtensionRendererMode(DefaultRenderersFactory.EXTENSION_RENDERER_MODE_ON)
            .setEnableDecoderFallback(true)
        val attrs = AudioAttributes.Builder()
            .setUsage(C.USAGE_MEDIA)
            .setContentType(C.AUDIO_CONTENT_TYPE_MOVIE)
            .build()
        ExoPlayer.Builder(context, renderers)
            .setMediaSourceFactory(DefaultMediaSourceFactory(dsFactory))
            .setAudioAttributes(attrs, true)
            .setHandleAudioBecomingNoisy(true)
            .build()
    }

    fun showHud(msg: String) {
        hudText = msg
    }

    fun closeHeavyPanel() {
        osdLayer = reduceTvPlayerOsdLayer(osdLayer, TvPlayerOsdAction.CLOSE_PANEL, isPlaying)
        runCatching { playerFocusRequester.requestFocus() }
    }

    fun persistProgress(entry: DriveFileEntryDto, posMs: Long, durMs: Long) {
        val posSec = posMs / 1000.0
        val durSec = durMs / 1000.0
        if (!shouldSaveResumeProgress(entry.inCryptScope, posSec, durSec)) return
        val posterPath = latestPosterByPath[entry.path].orEmpty()
        val isCompleted = (durSec > 30.0 && posSec >= durSec - 5.0) || (durSec > 0.0 && posSec / durSec >= 0.97)
        episodeMetaMap = episodeMetaMap + (
            entry.path to MediaMetaItemDto(
                driveId = driveId,
                path = entry.path,
                positionSec = if (isCompleted) durSec else posSec,
                durationSec = durSec,
                completed = isCompleted,
                posterPath = posterPath.ifBlank { episodeMetaMap[entry.path]?.posterPath.orEmpty() },
                updatedAt = System.currentTimeMillis() / 1000L
            )
        )
        scope.launch {
            runCatching { apiClient.saveMediaProgress(driveId, entry.path, posSec, durSec, posterPath) }
        }
    }

    fun buildMediaItem(
        url: String,
        entry: DriveFileEntryDto,
        subTrack: DriveSubtitleTrackDto?,
        streamType: String,
        subOffsetMs: Int = subtitleOffsetMs
    ): MediaItem {
        val b = MediaItem.Builder()
            .setMediaId("$driveId:${entry.path}")
            .setUri(Uri.parse(url))
        if (isHlsStream(url, streamType)) {
            b.setMimeType(MimeTypes.APPLICATION_M3U8)
        }
        if (subTrack != null) {
            val subUrl = apiClient.buildSubtitleUrl(driveId, subTrack.path, subOffsetMs)
            b.setSubtitleConfigurations(
                listOf(
                    MediaItem.SubtitleConfiguration.Builder(Uri.parse(subUrl))
                        .setMimeType(MimeTypes.TEXT_VTT)
                        .setLanguage(subTrack.lang.ifBlank { "und" })
                        .setLabel(subTrack.label.ifBlank { subTrack.name })
                        .setSelectionFlags(C.SELECTION_FLAG_DEFAULT)
                        .build()
                )
            )
        }
        return b.build()
    }

    fun updateSubtitleStyle(next: TvSubtitleStyleConfig, message: String) {
        subtitleStyle = next
        prefsStore.saveSubtitleStyle(next)
        applySubtitleStyleToPlayerView(playerViewRef, next)
        showHud(message)
    }

    fun saveDirTrackMemory(update: (TvTrackMemoryEntry) -> TvTrackMemoryEntry) {
        val entry = latestCurrentEntry
        val dir = latestParentDir
        if (entry.inCryptScope || !prefsStore.rememberTrackPerSeries) return
        prefsStore.saveTrackMemory(driveId, dir, update)
        dirTrackMemory = prefsStore.getTrackMemory(driveId, dir)
    }

    fun shiftExternalSubtitle(nextOffsetRaw: Int) {
        val subTrack = selectedSub ?: return
        val nextOffset = clampSubtitleOffsetMs(nextOffsetRaw)
        subtitleOffsetMs = nextOffset
        saveDirTrackMemory {
            it.copy(
                subtitleMode = "external",
                subtitleLang = normalizeTvTrackLang(subTrack.lang, subTrack.label.ifBlank { subTrack.name }),
                subtitleLabel = subTrack.label.ifBlank { subTrack.name },
                subtitleOffsetMs = nextOffset
            )
        }
        val pos = exoPlayer.currentPosition.coerceAtLeast(0L)
        exoPlayer.setMediaItem(
            buildMediaItem(streamUrl, latestCurrentEntry, subTrack, activeQuality?.type.orEmpty(), nextOffset),
            pos
        )
        exoPlayer.setPlaybackSpeed(playbackSpeed)
        exoPlayer.prepare()
        exoPlayer.playWhenReady = true
        showHud("字幕偏移：${formatSubtitleOffsetLabel(nextOffset)}")
    }

    fun tryFallback(): Boolean {
        val cur = activeQuality ?: return false
        val nextAttempted = attemptedIds + cur.id
        attemptedIds = nextAttempted
        val next = pickFallbackVideoQuality(qualities, cur.id, nextAttempted) ?: return false
        if (!AndroidFileBridge.isLoopbackHttpUrl(next.url)) return false
        val resumeMs = exoPlayer.currentPosition.takeIf { it > 0L } ?: lastGoodPosMs.coerceAtLeast(positionMs)
        activeQuality = next
        streamUrl = next.url
        errorMessage = null
        errorPlan = null
        reconnectStage = null
        isBuffering = true
        readyForAttempt = false
        attemptSeq += 1
        exoPlayer.setMediaItem(buildMediaItem(next.url, latestCurrentEntry, selectedSub, next.type), resumeMs)
        exoPlayer.setPlaybackSpeed(playbackSpeed)
        exoPlayer.prepare()
        exoPlayer.playWhenReady = true
        showHud("已自动切换至「${next.label}」")
        return true
    }

    fun startReconnectAttempt(
        attempt: Int,
        plan: TvPlaybackErrorPlan,
        rawDetail: String,
        isManual: Boolean = false
    ) {
        reconnectJob?.cancel()
        reconnectJob = scope.launch {
            val targetEntry = latestCurrentEntry
            reconnectAttempt = attempt
            reconnectMax = plan.autoReconnectMax.coerceAtLeast(attempt)
            reconnectStage = if (isManual) "重置网络通道并自愈中…" else tvReconnectStageLabel(attempt)
            errorMessage = null
            errorPlan = null
            errorDetailCode = rawDetail
            isBuffering = true
            readyForAttempt = false
            manualHealing = isManual

            if (!isManual) {
                delay(tvReconnectBackoffMs(attempt))
            }

            val resumeMs = exoPlayer.currentPosition.takeIf { it > 0L } ?: lastGoodPosMs.coerceAtLeast(positionMs)
            try {
                if (!isManual && attempt == 1 && streamUrl.isNotBlank() && AndroidFileBridge.isLoopbackHttpUrl(streamUrl)) {
                    attemptSeq += 1
                    exoPlayer.setMediaItem(
                        buildMediaItem(streamUrl, targetEntry, selectedSub, activeQuality?.type.orEmpty(), subtitleOffsetMs),
                        resumeMs
                    )
                    exoPlayer.setPlaybackSpeed(playbackSpeed)
                    exoPlayer.prepare()
                    exoPlayer.playWhenReady = true
                    return@launch
                }

                if (isManual || attempt >= 3) {
                    val healRes = runCatching { apiClient.healDrive(driveId) }.getOrNull()
                    if (healRes?.needRelogin == true) {
                        reconnectStage = null
                        manualHealing = false
                        isBuffering = false
                        val authPlan = classifyTvPlaybackError(401, "need_relogin")
                        errorPlan = authPlan
                        errorMessage = healRes.message.ifBlank { authPlan.title }
                        errorDetailCode = rawDetail
                        return@launch
                    }
                }

                val streamRes = apiClient.getDriveStreamUrl(driveId, targetEntry.path)
                val safeQualities = normalizedVideoQualities(streamRes).filter { AndroidFileBridge.isLoopbackHttpUrl(it.url) }
                val targetOpt = activeQuality?.id?.let { prevId ->
                    safeQualities.firstOrNull { it.id == prevId }
                } ?: pickInitialVideoQuality(streamRes)?.takeIf { AndroidFileBridge.isLoopbackHttpUrl(it.url) }
                    ?: safeQualities.firstOrNull()
                    ?: throw IllegalStateException("未获取到可用的本机视频流地址")

                qualities = safeQualities
                activeQuality = targetOpt
                streamUrl = targetOpt.url
                attemptSeq += 1
                exoPlayer.setMediaItem(
                    buildMediaItem(targetOpt.url, targetEntry, selectedSub, targetOpt.type, subtitleOffsetMs),
                    resumeMs
                )
                exoPlayer.setPlaybackSpeed(playbackSpeed)
                exoPlayer.prepare()
                exoPlayer.playWhenReady = true
                manualHealing = false
            } catch (err: Exception) {
                manualHealing = false
                val nextPlan = classifyTvPlaybackError(0, err.message)
                if (nextPlan.kind == TvPlaybackErrorKind.AUTH_EXPIRED) {
                    reconnectStage = null
                    isBuffering = false
                    errorPlan = nextPlan
                    errorMessage = nextPlan.title
                    errorDetailCode = rawDetail
                } else if (!isManual && attempt < plan.autoReconnectMax) {
                    startReconnectAttempt(attempt + 1, plan, rawDetail)
                } else if (!tryFallback()) {
                    reconnectStage = null
                    isBuffering = false
                    errorPlan = nextPlan
                    errorMessage = nextPlan.title
                    errorDetailCode = rawDetail
                }
            }
        }
    }

    val latestPersistProgress by rememberUpdatedState(::persistProgress)
    val latestTryFallback by rememberUpdatedState(::tryFallback)
    val latestStartReconnectAttempt by rememberUpdatedState(::startReconnectAttempt)

    fun manualHealAndRetry() {
        val basePlan = errorPlan ?: classifyTvPlaybackError(2001, "network")
        startReconnectAttempt(attempt = 3, plan = basePlan, rawDetail = errorDetailCode, isManual = true)
    }

    LaunchedEffect(hudText) {
        if (hudText != null) {
            delay(2_000L)
            hudText = null
        }
    }

    // 轻态 OSD：播放态约 3 秒自动淡出；暂停态保持可见方便阅览进度与片名
    LaunchedEffect(osdLayer, isPlaying, lightOsdPing) {
        if (osdLayer == TvPlayerOsdLayer.LIGHT) {
            if (isPlaying) {
                delay(3_000L)
                osdLayer = reduceTvPlayerOsdLayer(osdLayer, TvPlayerOsdAction.AUTO_HIDE_TIMEOUT, isPlaying)
                seekBadgeText = null
            } else if (seekBadgeText != null) {
                delay(1_500L)
                seekBadgeText = null
            }
        }
    }

    val hasErrorOverlay = errorMessage != null
    val hasReconnectOverlay = reconnectStage != null && errorMessage == null
    val hasCountdownOverlay = nextCountdownSec > 0 && currentIndex < videos.lastIndex && errorMessage == null && reconnectStage == null

    LaunchedEffect(osdLayer, hasErrorOverlay, hasReconnectOverlay, hasCountdownOverlay) {
        delay(60L)
        when {
            hasErrorOverlay -> runCatching { errorPrimaryFocus.requestFocus() }
            hasReconnectOverlay -> runCatching { reconnectPrimaryFocus.requestFocus() }
            osdLayer == TvPlayerOsdLayer.HEAVY -> runCatching { panelFocusRequester.requestFocus() }
            hasCountdownOverlay -> runCatching { countdownPrimaryFocus.requestFocus() }
            else -> runCatching { playerFocusRequester.requestFocus() }
        }
    }

    BackHandler {
        when {
            osdLayer == TvPlayerOsdLayer.HEAVY -> {
                osdLayer = reduceTvPlayerOsdLayer(osdLayer, TvPlayerOsdAction.BACK_PRESS, isPlaying)
                runCatching { playerFocusRequester.requestFocus() }
            }

            nextCountdownSec > 0 -> {
                nextCountdownSec = 0
                runCatching { playerFocusRequester.requestFocus() }
            }

            errorMessage != null || reconnectStage != null -> {
                reconnectJob?.cancel()
                persistProgress(latestCurrentEntry, exoPlayer.currentPosition, exoPlayer.duration)
                onClose()
            }

            else -> {
                val now = System.currentTimeMillis()
                if (now - lastBackPressMs <= 2_000L) {
                    persistProgress(latestCurrentEntry, exoPlayer.currentPosition, exoPlayer.duration)
                    onClose()
                } else {
                    lastBackPressMs = now
                    showHud("再按一次返回退出播放")
                }
            }
        }
    }

    DisposableEffect(exoPlayer) {
        val listener = object : Player.Listener {
            override fun onIsPlayingChanged(playing: Boolean) {
                isPlaying = playing
            }

            override fun onPlaybackStateChanged(playbackState: Int) {
                isBuffering = playbackState == Player.STATE_BUFFERING
                if (playbackState == Player.STATE_READY) {
                    readyForAttempt = true
                    reconnectAttempt = 0
                    reconnectStage = null
                    manualHealing = false
                    errorPlan = null
                    errorMessage = null
                }
                val dur = exoPlayer.duration
                if (dur > 0L) durationMs = dur
                if (playbackState == Player.STATE_ENDED &&
                    latestMediaPrefs.autoPlayNext &&
                    latestCurrentIndex < latestVideos.lastIndex
                ) {
                    latestPersistProgress(latestCurrentEntry, exoPlayer.duration, exoPlayer.duration)
                    nextCountdownSec = 5
                }
            }

            override fun onTracksChanged(tracks: Tracks) {
                val aList = mutableListOf<TvEmbeddedTrack>()
                val tList = mutableListOf<TvEmbeddedTrack>()
                tracks.groups.forEachIndexed { gIdx, g ->
                    when (g.type) {
                        C.TRACK_TYPE_AUDIO -> {
                            for (i in 0 until g.length) {
                                val fmt = g.getTrackFormat(i)
                                val rawLbl = fmt.label.orEmpty()
                                val langStr = fmt.language.orEmpty()
                                val label = listOfNotNull(
                                    rawLbl.takeIf { it.isNotBlank() },
                                    langStr.takeIf { it.isNotBlank() }
                                ).joinToString(" · ").ifBlank { "音轨 ${aList.size + 1}" }
                                aList += TvEmbeddedTrack("a:$gIdx:$i", g, i, label, g.isTrackSelected(i), langStr, rawLbl)
                            }
                        }

                        C.TRACK_TYPE_TEXT -> {
                            for (i in 0 until g.length) {
                                val fmt = g.getTrackFormat(i)
                                val rawLbl = fmt.label.orEmpty()
                                val langStr = fmt.language.orEmpty()
                                val label = listOfNotNull(
                                    rawLbl.takeIf { it.isNotBlank() },
                                    langStr.takeIf { it.isNotBlank() }
                                ).joinToString(" · ").ifBlank { "内封字幕 ${tList.size + 1}" }
                                tList += TvEmbeddedTrack("t:$gIdx:$i", g, i, label, g.isTrackSelected(i), langStr, rawLbl)
                            }
                        }
                    }
                }
                audioTracks = aList
                textTracks = tList

                val appliedNotes = mutableListOf<String>()
                if (!audioMemoryApplied && aList.isNotEmpty()) {
                    audioMemoryApplied = true
                    val candidates = aList.mapIndexed { idx, t -> TvTrackCandidate(idx, t.lang, t.label) }
                    val matchedIdx = matchTvAudioTrackIndex(candidates, dirTrackMemory, prefsStore.preferredAudioLang.key)
                    if (matchedIdx in aList.indices) {
                        val tr = aList[matchedIdx]
                        if (!tr.selected) {
                            val ov = TrackSelectionOverride(tr.group.mediaTrackGroup, listOf(tr.trackIndex))
                            exoPlayer.trackSelectionParameters = exoPlayer.trackSelectionParameters
                                .buildUpon()
                                .setOverrideForType(ov)
                                .build()
                            appliedNotes += "音轨 ${tr.label}"
                        }
                    }
                }
                if (!subMemoryApplied && selectedSub == null &&
                    (tList.isNotEmpty() || dirTrackMemory?.subtitleMode == "off" || prefsStore.preferredSubtitleLang == TvPreferredSubtitleLang.OFF)
                ) {
                    subMemoryApplied = true
                    val candidates = tList.mapIndexed { idx, t -> TvTrackCandidate(idx, t.lang, t.label) }
                    val matchedIdx = matchTvEmbeddedSubtitleIndex(candidates, dirTrackMemory, prefsStore.preferredSubtitleLang.key)
                    if (matchedIdx == -2) {
                        selectedEmbeddedSubKey = null
                        exoPlayer.trackSelectionParameters = exoPlayer.trackSelectionParameters
                            .buildUpon()
                            .clearOverridesOfType(C.TRACK_TYPE_TEXT)
                            .setTrackTypeDisabled(C.TRACK_TYPE_TEXT, true)
                            .build()
                        appliedNotes += "字幕已按记忆关闭"
                    } else if (matchedIdx in tList.indices) {
                        val tr = tList[matchedIdx]
                        selectedEmbeddedSubKey = tr.key
                        val ov = TrackSelectionOverride(tr.group.mediaTrackGroup, listOf(tr.trackIndex))
                        exoPlayer.trackSelectionParameters = exoPlayer.trackSelectionParameters
                            .buildUpon()
                            .setTrackTypeDisabled(C.TRACK_TYPE_TEXT, false)
                            .setOverrideForType(ov)
                            .build()
                        appliedNotes += "字幕 ${tr.label}"
                    }
                }
                if (appliedNotes.isNotEmpty() && hudText == null) {
                    showHud("已应用记忆：${appliedNotes.joinToString(" · ")}")
                }
            }

            override fun onPlayerError(error: PlaybackException) {
                val rawDetail = "错误码 ${error.errorCode}"
                val plan = classifyTvPlaybackError(error.errorCode, error.localizedMessage ?: error.cause?.message)
                when (plan.kind) {
                    TvPlaybackErrorKind.DECODER -> {
                        if (!latestTryFallback()) {
                            reconnectStage = null
                            isBuffering = false
                            errorPlan = plan
                            errorMessage = plan.title
                            errorDetailCode = rawDetail
                        }
                    }

                    TvPlaybackErrorKind.AUTH_EXPIRED -> {
                        reconnectStage = null
                        isBuffering = false
                        errorPlan = plan
                        errorMessage = plan.title
                        errorDetailCode = rawDetail
                    }

                    TvPlaybackErrorKind.NETWORK_OR_LINK, TvPlaybackErrorKind.GENERIC -> {
                        if (reconnectAttempt < plan.autoReconnectMax) {
                            latestStartReconnectAttempt(reconnectAttempt + 1, plan, rawDetail, false)
                        } else if (!latestTryFallback()) {
                            reconnectStage = null
                            isBuffering = false
                            errorPlan = plan
                            errorMessage = plan.title
                            errorDetailCode = rawDetail
                        }
                    }
                }
            }
        }
        exoPlayer.addListener(listener)
        onDispose {
            reconnectJob?.cancel()
            latestPersistProgress(latestCurrentEntry, exoPlayer.currentPosition, exoPlayer.duration)
            exoPlayer.removeListener(listener)
            exoPlayer.release()
        }
    }

    LaunchedEffect(nextCountdownSec) {
        if (nextCountdownSec <= 0) return@LaunchedEffect
        delay(1_000L)
        if (nextCountdownSec <= 1) {
            nextCountdownSec = 0
            val idx = latestCurrentIndex
            if (idx < latestVideos.lastIndex) {
                currentIndex = idx + 1
            }
        } else {
            nextCountdownSec -= 1
        }
    }

    // 加载流地址、外挂字幕、偏好与断点
    LaunchedEffect(driveId, currentEntry.path) {
        reconnectJob?.cancel()
        isLoading = true
        isBuffering = true
        errorMessage = null
        errorPlan = null
        errorDetailCode = ""
        reconnectAttempt = 0
        reconnectStage = null
        manualHealing = false
        lastGoodPosMs = 0L
        qualities = emptyList()
        activeQuality = null
        attemptedIds = emptySet()
        readyForAttempt = false
        nextCountdownSec = 0
        subtitleOffsetMs = 0
        selectedSub = null
        selectedEmbeddedSubKey = null
        audioMemoryApplied = false
        subMemoryApplied = false
        positionMs = 0L
        durationMs = 0L
        audioTracks = emptyList()
        textTracks = emptyList()
        exoPlayer.trackSelectionParameters = exoPlayer.trackSelectionParameters
            .buildUpon()
            .clearOverridesOfType(C.TRACK_TYPE_AUDIO)
            .clearOverridesOfType(C.TRACK_TYPE_TEXT)
            .setTrackTypeDisabled(C.TRACK_TYPE_TEXT, false)
            .build()
        exoPlayer.stop()
        exoPlayer.clearMediaItems()

        val loadedDirMem = if (!currentEntry.inCryptScope && prefsStore.rememberTrackPerSeries) {
            prefsStore.getTrackMemory(driveId, parentDir)
        } else {
            null
        }
        dirTrackMemory = loadedDirMem

        try {
            val (streamRes, subsRes, prefsRes, resumeSec) = coroutineScope {
                val s = async { apiClient.getDriveStreamUrl(driveId, currentEntry.path) }
                val sub = async { runCatching { apiClient.listDriveSubtitles(driveId, currentEntry.path) }.getOrNull() }
                val pref = async { runCatching { apiClient.getMediaPrefs() }.getOrNull() }
                val metaDef = async {
                    runCatching { apiClient.getMediaMeta(driveId, parentDir) }.getOrNull()
                }
                val prog = if (!currentEntry.inCryptScope) {
                    async { runCatching { apiClient.getMediaProgress(driveId, currentEntry.path) }.getOrNull() }
                } else {
                    null
                }
                metaDef.await()?.items?.let { items ->
                    episodeMetaMap = items.associateBy { it.path }
                }
                val pSec = prog?.await()?.let { normalizedResumePositionSec(it.positionSec, it.durationSec) } ?: 0.0
                Quad(s.await(), sub.await()?.tracks.orEmpty(), pref.await() ?: MediaPrefsDto(), pSec)
            }
            val safeQualities = normalizedVideoQualities(streamRes).filter { AndroidFileBridge.isLoopbackHttpUrl(it.url) }
            val initOpt = pickInitialVideoQuality(streamRes)?.takeIf { AndroidFileBridge.isLoopbackHttpUrl(it.url) }
                ?: safeQualities.firstOrNull()
                ?: throw IllegalStateException("未获取到合法的本机视频流地址")

            qualities = safeQualities
            activeQuality = initOpt
            streamUrl = initOpt.url
            externalSubs = subsRes
            mediaPrefs = prefsRes
            playbackSpeed = clampPlaybackSpeed(prefsRes.playbackRate.toFloat())
            if (!currentEntry.inCryptScope) {
                onVideoStarted(driveId, currentEntry)
            }
            val effectiveGlobalSub = prefsStore.preferredSubtitleLang.key.ifBlank { prefsRes.subtitleLang }
            val autoSub = matchTvExternalSubtitle(subsRes, loadedDirMem, effectiveGlobalSub)
            selectedSub = autoSub
            if (autoSub != null) {
                subMemoryApplied = true
                if (loadedDirMem?.subtitleMode == "external") {
                    subtitleOffsetMs = clampSubtitleOffsetMs(loadedDirMem.subtitleOffsetMs)
                }
            }
            attemptSeq += 1
            exoPlayer.setMediaItem(buildMediaItem(initOpt.url, currentEntry, autoSub, initOpt.type, subtitleOffsetMs))
            exoPlayer.setPlaybackSpeed(playbackSpeed)
            exoPlayer.prepare()
            if (resumeSec >= 3.0) {
                val targetMs = (resumeSec * 1000.0).toLong()
                lastGoodPosMs = targetMs
                exoPlayer.seekTo(targetMs)
                showHud("已从 ${formatMediaDuration(targetMs)} 续播")
            }
            exoPlayer.playWhenReady = true
            isLoading = false
        } catch (err: Exception) {
            isLoading = false
            isBuffering = false
            val plan = classifyTvPlaybackError(0, err.message)
            errorPlan = plan
            errorMessage = err.message ?: plan.title
            errorDetailCode = ""
        }
    }

    // 12 秒起播看门狗
    LaunchedEffect(attemptSeq, isLoading, errorMessage) {
        if (isLoading || errorMessage != null || activeQuality == null || readyForAttempt) return@LaunchedEffect
        delay(12_000L)
        if (!readyForAttempt && errorMessage == null) {
            tryFallback()
        }
    }

    // 定时同步进度（每 10s）
    LaunchedEffect(exoPlayer, currentEntry.path) {
        var tick = 0
        while (isActive) {
            val curPos = exoPlayer.currentPosition.coerceAtLeast(0L)
            positionMs = curPos
            if (curPos > 0L) lastGoodPosMs = curPos
            val dur = exoPlayer.duration
            if (dur > 0L) durationMs = dur
            tick += 1
            if (tick % 20 == 0 && exoPlayer.isPlaying) {
                persistProgress(currentEntry, exoPlayer.currentPosition, exoPlayer.duration)
            }
            delay(500L)
        }
    }

    val currentQualityLabel = activeQuality?.label?.ifBlank { "原画" } ?: "原画"
    val currentAudioLabel = audioTracks.firstOrNull { it.selected }?.label ?: "默认音轨"
    val currentSubLabel = selectedSub?.let { it.label.ifBlank { it.name } }
        ?: textTracks.firstOrNull { it.key == selectedEmbeddedSubKey || it.selected }?.label
        ?: "无字幕"
    val techBadges = remember(currentQualityLabel, currentAudioLabel, currentSubLabel, parsedCurrent.qualityTags, playbackSpeed) {
        buildTvPlayerTechBadges(
            qualityLabel = currentQualityLabel,
            audioLabel = currentAudioLabel,
            subtitleLabel = currentSubLabel,
            qualityTags = parsedCurrent.qualityTags,
            playbackSpeed = playbackSpeed
        )
    }

    Box(
        modifier = Modifier
            .fillMaxSize()
            .background(TvPalette.Scrim)
            .focusRequester(playerFocusRequester)
            .focusable()
            .onPreviewKeyEvent { ev ->
                if (
                    shouldPassThroughTvPlayerKeys(
                        osdLayer = osdLayer,
                        hasErrorOverlay = errorMessage != null,
                        hasReconnectOverlay = reconnectStage != null,
                        nextCountdownSec = nextCountdownSec
                    )
                ) {
                    return@onPreviewKeyEvent false
                }
                val native = ev.nativeKeyEvent
                if (native.action != AndroidKeyEvent.ACTION_DOWN) return@onPreviewKeyEvent false
                when (native.keyCode) {
                    AndroidKeyEvent.KEYCODE_DPAD_LEFT, AndroidKeyEvent.KEYCODE_MEDIA_REWIND -> {
                        val delta = tvSeekDeltaMs(isForward = false, repeatCount = native.repeatCount)
                        val target = (exoPlayer.currentPosition + delta).coerceAtLeast(0L)
                        exoPlayer.seekTo(target)
                        positionMs = target
                        seekBadgeText = "快退 ${abs(delta) / 1000}s"
                        osdLayer = reduceTvPlayerOsdLayer(osdLayer, TvPlayerOsdAction.SEEK, isPlaying)
                        lightOsdPing += 1
                        true
                    }

                    AndroidKeyEvent.KEYCODE_DPAD_RIGHT, AndroidKeyEvent.KEYCODE_MEDIA_FAST_FORWARD -> {
                        val delta = tvSeekDeltaMs(isForward = true, repeatCount = native.repeatCount)
                        val dur = exoPlayer.duration.takeIf { it > 0L } ?: Long.MAX_VALUE
                        val target = (exoPlayer.currentPosition + delta).coerceAtMost(dur)
                        exoPlayer.seekTo(target)
                        positionMs = target
                        seekBadgeText = "快进 +${abs(delta) / 1000}s"
                        osdLayer = reduceTvPlayerOsdLayer(osdLayer, TvPlayerOsdAction.SEEK, isPlaying)
                        lightOsdPing += 1
                        true
                    }

                    AndroidKeyEvent.KEYCODE_DPAD_CENTER,
                    AndroidKeyEvent.KEYCODE_ENTER,
                    AndroidKeyEvent.KEYCODE_MEDIA_PLAY_PAUSE -> {
                        val willPlay = !exoPlayer.isPlaying
                        if (willPlay) exoPlayer.play() else exoPlayer.pause()
                        isPlaying = willPlay
                        seekBadgeText = null
                        osdLayer = reduceTvPlayerOsdLayer(osdLayer, TvPlayerOsdAction.PLAY_PAUSE_TOGGLE, willPlay)
                        lightOsdPing += 1
                        true
                    }

                    AndroidKeyEvent.KEYCODE_DPAD_UP -> {
                        showHud("$currentQualityLabel · $currentAudioLabel · $currentSubLabel")
                        true
                    }

                    AndroidKeyEvent.KEYCODE_DPAD_DOWN,
                    AndroidKeyEvent.KEYCODE_MENU -> {
                        seekBadgeText = null
                        osdLayer = reduceTvPlayerOsdLayer(osdLayer, TvPlayerOsdAction.OPEN_PANEL, isPlaying)
                        true
                    }

                    else -> false
                }
            }
    ) {
        AndroidView(
            factory = { ctx ->
                PlayerView(ctx).apply {
                    player = exoPlayer
                    useController = false
                    keepScreenOn = true
                    resizeMode = AspectRatioFrameLayout.RESIZE_MODE_FIT
                    applySubtitleStyleToPlayerView(this, subtitleStyle)
                    playerViewRef = this
                    layoutParams = FrameLayout.LayoutParams(
                        ViewGroup.LayoutParams.MATCH_PARENT,
                        ViewGroup.LayoutParams.MATCH_PARENT
                    )
                }
            },
            update = {
                it.player = exoPlayer
                playerViewRef = it
                applySubtitleStyleToPlayerView(it, subtitleStyle)
            },
            modifier = Modifier.fillMaxSize()
        )

        if ((isLoading || isBuffering) && errorMessage == null && reconnectStage == null) {
            CircularProgressIndicator(
                color = TvPalette.FocusRing,
                modifier = Modifier.align(Alignment.Center)
            )
        }

        // 断流自动重连提示框（统一半透明影院玻璃质感 + 独立焦点容器）
        if (hasReconnectOverlay) {
            Column(
                modifier = Modifier
                    .align(Alignment.Center)
                    .focusGroup()
                    .background(TvPalette.SurfaceOverlay, RoundedCornerShape(20.dp))
                    .border(1.dp, TvPalette.BorderSubtle, RoundedCornerShape(20.dp))
                    .padding(horizontal = 32.dp, vertical = 24.dp),
                horizontalAlignment = Alignment.CenterHorizontally,
                verticalArrangement = Arrangement.spacedBy(12.dp)
            ) {
                CircularProgressIndicator(color = TvPalette.FocusRing)
                Text(
                    text = if (manualHealing) "正在执行自愈重连…" else "连接中断，正在自动重连（第 $reconnectAttempt/$reconnectMax 次）",
                    color = TvPalette.TextPrimary,
                    style = TvTypography.CardTitle
                )
                Text(
                    text = reconnectStage.orEmpty(),
                    color = TvPalette.TextSecondary,
                    style = TvTypography.Label
                )
                TvGlassButton(
                    label = "切外部播放",
                    accentContent = true,
                    onClick = {
                        val url = activeQuality?.url ?: streamUrl
                        if (url.isNotBlank()) {
                            reconnectJob?.cancel()
                            reconnectStage = null
                            AndroidFileBridge.openLoopbackExternalPlayer(context, url, "video/*", latestCurrentEntry.name)
                        }
                    },
                    modifier = Modifier.focusRequester(reconnectPrimaryFocus)
                )
            }
        }

        // 上键状态 HUD / 提示胶囊（半透明影院玻璃质感）
        AnimatedVisibility(
            visible = hudText != null,
            enter = fadeIn(),
            exit = fadeOut(),
            modifier = Modifier
                .align(Alignment.TopCenter)
                .padding(top = 32.dp)
        ) {
            Box(
                modifier = Modifier
                    .background(TvPalette.SurfaceGlass, RoundedCornerShape(99.dp))
                    .border(1.dp, TvPalette.BorderSubtle, RoundedCornerShape(99.dp))
                    .padding(horizontal = 24.dp, vertical = 10.dp)
            ) {
                Text(
                    text = hudText.orEmpty(),
                    color = TvPalette.TextPrimary,
                    style = TvTypography.BodyMedium,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis
                )
            }
        }

        // 片尾 5 秒连播倒计时（半透明影院玻璃质感 + 独立焦点容器）
        if (hasCountdownOverlay) {
            Box(
                modifier = Modifier
                    .align(Alignment.BottomEnd)
                    .padding(horizontal = 48.dp, vertical = 40.dp)
                    .focusGroup()
                    .background(TvPalette.SurfaceOverlay, RoundedCornerShape(18.dp))
                    .border(1.dp, TvPalette.BorderSubtle, RoundedCornerShape(18.dp))
                    .padding(horizontal = 22.dp, vertical = 18.dp)
            ) {
                Row(
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(14.dp)
                ) {
                    Text(
                        text = "${nextCountdownSec}s 后自动播放下一集",
                        color = TvPalette.TextPrimary,
                        style = TvTypography.Numeric
                    )
                    TvPrimaryButton(
                        label = "立即播放",
                        onClick = {
                            nextCountdownSec = 0
                            val idx = latestCurrentIndex
                            if (idx < latestVideos.lastIndex) {
                                currentIndex = idx + 1
                            }
                        },
                        modifier = Modifier.focusRequester(countdownPrimaryFocus)
                    )
                    TvGlassButton(
                        label = "取消",
                        onClick = {
                            nextCountdownSec = 0
                            runCatching { playerFocusRequester.requestFocus() }
                        }
                    )
                }
            }
        }

        // 播放错误与自愈引导浮层（半透明影院玻璃质感 + 独立焦点容器）
        if (hasErrorOverlay) {
            val plan = errorPlan
            val preferExternal = plan?.preferExternalPlayer == true
            val openExternal: () -> Unit = {
                val url = activeQuality?.url ?: streamUrl
                if (url.isNotBlank()) {
                    AndroidFileBridge.openLoopbackExternalPlayer(context, url, "video/*", latestCurrentEntry.name)
                }
            }
            Column(
                modifier = Modifier
                    .align(Alignment.Center)
                    .focusGroup()
                    .background(TvPalette.SurfaceOverlay, RoundedCornerShape(22.dp))
                    .border(1.dp, TvPalette.BorderSubtle, RoundedCornerShape(22.dp))
                    .padding(horizontal = 36.dp, vertical = 28.dp),
                horizontalAlignment = Alignment.CenterHorizontally,
                verticalArrangement = Arrangement.spacedBy(12.dp)
            ) {
                Text(
                    text = plan?.title ?: errorMessage.orEmpty(),
                    color = TvPalette.TextPrimary,
                    style = TvTypography.SectionTitle
                )
                if (!plan?.hint.isNullOrBlank()) {
                    Text(
                        text = plan?.hint.orEmpty(),
                        color = TvPalette.TextSecondary,
                        style = TvTypography.Body
                    )
                }
                if (errorDetailCode.isNotBlank()) {
                    Text(
                        text = errorDetailCode,
                        color = TvPalette.TextMuted,
                        style = TvTypography.NumericSmall
                    )
                }
                Spacer(modifier = Modifier.height(4.dp))
                Row(horizontalArrangement = Arrangement.spacedBy(12.dp)) {
                    if (preferExternal) {
                        TvPrimaryButton(
                            label = "外部播放器打开",
                            onClick = openExternal,
                            modifier = Modifier.focusRequester(errorPrimaryFocus)
                        )
                        TvGlassButton(label = "自愈重连", onClick = { manualHealAndRetry() })
                    } else {
                        TvPrimaryButton(
                            label = "自愈重连",
                            onClick = { manualHealAndRetry() },
                            modifier = Modifier.focusRequester(errorPrimaryFocus)
                        )
                        TvGlassButton(label = "外部播放器打开", accentContent = true, onClick = openExternal)
                    }
                    TvGlassButton(
                        label = "返回",
                        onClick = {
                            reconnectJob?.cancel()
                            persistProgress(latestCurrentEntry, exoPlayer.currentPosition, exoPlayer.duration)
                            onClose()
                        }
                    )
                }
            }
        }

        val ratio = if (durationMs > 0L) (positionMs.toFloat() / durationMs.toFloat()).coerceIn(0f, 1f) else 0f

        // 轻态 OSD：暂停 / 播放 / 左右快进快退时底部优雅滑入，播放态约 3 秒自动隐藏
        AnimatedVisibility(
            visible = osdLayer == TvPlayerOsdLayer.LIGHT && errorMessage == null,
            enter = slideInVertically(initialOffsetY = { it / 2 }) + fadeIn(),
            exit = slideOutVertically(targetOffsetY = { it / 2 }) + fadeOut(),
            modifier = Modifier.align(Alignment.BottomCenter)
        ) {
            Column(
                modifier = Modifier
                    .fillMaxWidth()
                    .background(
                        Brush.verticalGradient(
                            0.0f to Color.Transparent,
                            0.35f to TvPalette.ScrimMedium,
                            1.0f to TvPalette.ScrimHeavy
                        )
                    )
                    .padding(start = 48.dp, end = 48.dp, top = 44.dp, bottom = 30.dp),
                verticalArrangement = Arrangement.spacedBy(14.dp)
            ) {
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(14.dp)
                ) {
                    Icon(
                        imageVector = if (isPlaying) Icons.Outlined.PlayCircleOutline else Icons.Outlined.PauseCircleOutline,
                        contentDescription = if (isPlaying) "正在播放" else "已暂停",
                        tint = TvPalette.FocusRing,
                        modifier = Modifier.size(34.dp)
                    )
                    Column(
                        modifier = Modifier.weight(1f),
                        verticalArrangement = Arrangement.spacedBy(6.dp)
                    ) {
                        Row(
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(10.dp)
                        ) {
                            Text(
                                text = cleanDisplayTitle,
                                color = TvPalette.TextPrimary,
                                style = TvTypography.SectionTitle,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                                modifier = Modifier.weight(1f, fill = false)
                            )
                            if (seekBadgeText != null) {
                                TvMetaPill(text = seekBadgeText.orEmpty(), color = TvPalette.Warning)
                            } else if (!isPlaying) {
                                TvMetaPill(text = "已暂停", color = TvPalette.FocusRing)
                            }
                        }
                        if (techBadges.isNotEmpty()) {
                            FlowRow(
                                horizontalArrangement = Arrangement.spacedBy(8.dp),
                                verticalArrangement = Arrangement.spacedBy(6.dp)
                            ) {
                                techBadges.take(5).forEach { badge ->
                                    TvTechBadge(tag = badge)
                                }
                            }
                        }
                    }
                }

                LinearProgressIndicator(
                    progress = { ratio },
                    modifier = Modifier
                        .fillMaxWidth()
                        .height(6.dp)
                        .clip(RoundedCornerShape(99.dp)),
                    color = TvPalette.FocusRing,
                    trackColor = TvPalette.TrackInactive
                )

                Row(
                    modifier = Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.SpaceBetween,
                    verticalAlignment = Alignment.CenterVertically
                ) {
                    Text(
                        text = formatMediaDuration(positionMs),
                        color = TvPalette.TextPrimary,
                        style = TvTypography.Numeric
                    )
                    Text(
                        text = "下键 / 菜单键 打开控制面板 · 左右键快进快退",
                        color = TvPalette.TextMuted,
                        style = TvTypography.Label
                    )
                    Text(
                        text = formatMediaDuration(durationMs),
                        color = TvPalette.TextSecondary,
                        style = TvTypography.Numeric
                    )
                }
            }
        }

        // 重态 OSD（下键 / 菜单键）：半透明深色磨砂底部控制面板
        AnimatedVisibility(
            visible = osdLayer == TvPlayerOsdLayer.HEAVY,
            enter = slideInVertically(initialOffsetY = { it / 2 }) + fadeIn(),
            exit = slideOutVertically(targetOffsetY = { it / 2 }) + fadeOut(),
            modifier = Modifier.align(Alignment.BottomCenter)
        ) {
            Column(
                modifier = Modifier
                    .fillMaxWidth()
                    .background(
                        TvPalette.SurfaceOverlay,
                        RoundedCornerShape(topStart = 24.dp, topEnd = 24.dp)
                    )
                    .border(
                        width = 1.dp,
                        color = TvPalette.BorderSubtle,
                        shape = RoundedCornerShape(topStart = 24.dp, topEnd = 24.dp)
                    )
                    .padding(horizontal = 48.dp, vertical = 26.dp),
                verticalArrangement = Arrangement.spacedBy(16.dp)
            ) {
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.SpaceBetween,
                    verticalAlignment = Alignment.CenterVertically
                ) {
                    Column(
                        modifier = Modifier.weight(1f),
                        verticalArrangement = Arrangement.spacedBy(6.dp)
                    ) {
                        Text(
                            text = cleanDisplayTitle,
                            color = TvPalette.TextPrimary,
                            style = TvTypography.SectionTitle,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis
                        )
                        if (techBadges.isNotEmpty()) {
                            FlowRow(
                                horizontalArrangement = Arrangement.spacedBy(8.dp),
                                verticalArrangement = Arrangement.spacedBy(6.dp)
                            ) {
                                techBadges.take(5).forEach { badge ->
                                    TvTechBadge(tag = badge)
                                }
                            }
                        }
                    }
                    Spacer(modifier = Modifier.width(18.dp))
                    Text(
                        text = "${formatMediaDuration(positionMs)} / ${formatMediaDuration(durationMs)}",
                        color = TvPalette.TextSecondary,
                        style = TvTypography.Numeric
                    )
                }

                LinearProgressIndicator(
                    progress = { ratio },
                    modifier = Modifier
                        .fillMaxWidth()
                        .height(5.dp)
                        .clip(RoundedCornerShape(99.dp)),
                    color = TvPalette.FocusRing,
                    trackColor = TvPalette.TrackInactive
                )

                Row(
                    modifier = Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.spacedBy(10.dp),
                    verticalAlignment = Alignment.CenterVertically
                ) {
                    TvPanelTab.entries.forEachIndexed { idx, tab ->
                        TvFilterChip(
                            label = tab.label,
                            selected = panelTab == tab,
                            onClick = { panelTab = tab },
                            modifier = if (idx == 0) Modifier.focusRequester(panelFocusRequester) else Modifier
                        )
                    }
                    Spacer(modifier = Modifier.weight(1f))
                    TvGlassButton(label = "收起面板", onClick = { closeHeavyPanel() })
                }

                LazyRow(
                    horizontalArrangement = Arrangement.spacedBy(14.dp),
                    contentPadding = PaddingValues(vertical = 4.dp, horizontal = 2.dp)
                ) {
                    when (panelTab) {
                        TvPanelTab.EPISODES -> {
                            itemsIndexed(videos) { idx, ep ->
                                val active = idx == currentIndex
                                val parsed = remember(ep.name) { parseTvVideoTitle(ep.name) }
                                val epMeta = episodeMetaMap[ep.path]
                                val epPoster = posterByPath[ep.path].orEmpty().ifBlank { epMeta?.posterPath.orEmpty() }
                                val epCode = parsed.episodeBadge ?: "第${idx + 1}集"
                                val epRatio = when {
                                    epMeta == null -> null
                                    epMeta.completed -> 1f
                                    epMeta.durationSec > 0 && epMeta.positionSec >= 3.0 ->
                                        (epMeta.positionSec / epMeta.durationSec).toFloat().coerceIn(0f, 1f)
                                    else -> null
                                }
                                val epDur = if (epMeta != null && epMeta.durationSec > 0) {
                                    formatMediaDuration((epMeta.durationSec * 1000).toLong())
                                } else null
                                val epSub = when {
                                    active -> "正在播放"
                                    epMeta?.completed == true -> "已看完"
                                    epMeta != null && epMeta.durationSec > 0 && epMeta.positionSec >= 3.0 -> {
                                        val pct = ((epMeta.positionSec / epMeta.durationSec) * 100).toInt().coerceIn(1, 99)
                                        "已看 $pct%"
                                    }
                                    else -> epCode
                                }

                                Column(
                                    modifier = Modifier.width(224.dp),
                                    verticalArrangement = Arrangement.spacedBy(6.dp)
                                ) {
                                    TvPosterCardSurface(
                                        onClick = {
                                            if (idx != currentIndex) {
                                                persistProgress(currentEntry, exoPlayer.currentPosition, exoPlayer.duration)
                                                currentIndex = idx
                                                closeHeavyPanel()
                                            }
                                        },
                                        modifier = Modifier
                                            .fillMaxWidth()
                                            .aspectRatio(16f / 9f),
                                        focusedScale = 1.05f
                                    ) {
                                        TvCinemaPosterArtwork(
                                            apiClient = apiClient,
                                            thumbnailCacheManager = thumbnailCacheManager,
                                            driveId = driveId,
                                            posterPath = epPoster,
                                            titleSeed = ep.name,
                                            episodeBadge = epCode,
                                            qualityTags = parsed.qualityTags,
                                            topLeftPill = if (active) "播放中" else epCode,
                                            topLeftAccent = if (active) TvPalette.FocusRing else TvPalette.TextPrimary,
                                            bottomRightPill = epDur,
                                            progressRatio = epRatio,
                                            imageWidthPx = 420,
                                            modifier = Modifier.fillMaxSize()
                                        )
                                    }
                                    Text(
                                        text = parsed.displayTitle,
                                        color = if (active) TvPalette.FocusRing else TvPalette.TextPrimary,
                                        style = TvTypography.LabelMedium,
                                        maxLines = 1,
                                        overflow = TextOverflow.Ellipsis
                                    )
                                    Text(
                                        text = epSub,
                                        color = when {
                                            active -> TvPalette.FocusRing
                                            epMeta?.completed == true -> TvPalette.Success
                                            else -> TvPalette.TextSecondary
                                        },
                                        style = TvTypography.NumericSmall,
                                        maxLines = 1
                                    )
                                }
                            }
                        }

                        TvPanelTab.QUALITY -> {
                            items(qualities, key = { it.id }) { opt ->
                                val active = activeQuality?.id == opt.id
                                TvFilterChip(
                                    label = opt.label,
                                    selected = active,
                                    onClick = {
                                        if (!active && AndroidFileBridge.isLoopbackHttpUrl(opt.url)) {
                                            val pos = exoPlayer.currentPosition.coerceAtLeast(positionMs)
                                            attemptedIds = attemptedIds - opt.id
                                            activeQuality = opt
                                            streamUrl = opt.url
                                            readyForAttempt = false
                                            attemptSeq += 1
                                            exoPlayer.setMediaItem(buildMediaItem(opt.url, currentEntry, selectedSub, opt.type), pos)
                                            exoPlayer.setPlaybackSpeed(playbackSpeed)
                                            exoPlayer.prepare()
                                            exoPlayer.playWhenReady = true
                                            showHud("已切换至「${opt.label}」")
                                            closeHeavyPanel()
                                        }
                                    }
                                )
                            }
                        }

                        TvPanelTab.AUDIO -> {
                            if (audioTracks.isEmpty()) {
                                item {
                                    Text(
                                        text = "当前影片仅包含单一音轨",
                                        color = TvPalette.TextSecondary,
                                        style = TvTypography.Body,
                                        modifier = Modifier.padding(vertical = 8.dp)
                                    )
                                }
                            } else {
                                items(audioTracks, key = { it.key }) { tr ->
                                    TvFilterChip(
                                        label = tr.label,
                                        selected = tr.selected,
                                        onClick = {
                                            val ov = TrackSelectionOverride(tr.group.mediaTrackGroup, listOf(tr.trackIndex))
                                            exoPlayer.trackSelectionParameters = exoPlayer.trackSelectionParameters
                                                .buildUpon()
                                                .setOverrideForType(ov)
                                                .build()
                                            saveDirTrackMemory {
                                                it.copy(
                                                    audioLang = normalizeTvTrackLang(tr.lang, tr.rawLabel),
                                                    audioLabel = tr.label
                                                )
                                            }
                                            showHud("音轨：${tr.label}")
                                            closeHeavyPanel()
                                        }
                                    )
                                }
                            }
                        }

                        TvPanelTab.SUBTITLE -> {
                            item {
                                TvFilterChip(
                                    label = "关闭字幕",
                                    selected = selectedSub == null && selectedEmbeddedSubKey == null,
                                    onClick = {
                                        selectedSub = null
                                        selectedEmbeddedSubKey = null
                                        exoPlayer.trackSelectionParameters = exoPlayer.trackSelectionParameters
                                            .buildUpon()
                                            .clearOverridesOfType(C.TRACK_TYPE_TEXT)
                                            .setTrackTypeDisabled(C.TRACK_TYPE_TEXT, true)
                                            .build()
                                        saveDirTrackMemory {
                                            it.copy(
                                                subtitleMode = "off",
                                                subtitleLang = "",
                                                subtitleLabel = "",
                                                subtitleOffsetMs = 0
                                            )
                                        }
                                        showHud("已关闭字幕")
                                        closeHeavyPanel()
                                    }
                                )
                            }
                            items(externalSubs, key = { it.path }) { tr ->
                                val active = selectedSub?.path == tr.path
                                TvFilterChip(
                                    label = tr.label.ifBlank { tr.name },
                                    selected = active,
                                    onClick = {
                                        val pos = exoPlayer.currentPosition.coerceAtLeast(0L)
                                        selectedSub = tr
                                        selectedEmbeddedSubKey = null
                                        val normLang = normalizeTvTrackLang(tr.lang, tr.label.ifBlank { tr.name })
                                        val lbl = tr.label.ifBlank { tr.name }
                                        saveDirTrackMemory {
                                            it.copy(
                                                subtitleMode = "external",
                                                subtitleLang = normLang,
                                                subtitleLabel = lbl,
                                                subtitleOffsetMs = subtitleOffsetMs
                                            )
                                        }
                                        if (normLang.isNotBlank()) {
                                            scope.launch {
                                                runCatching { apiClient.saveMediaPrefs(mediaPrefs.copy(subtitleLang = normLang)) }
                                                    .onSuccess { mediaPrefs = it }
                                            }
                                        }
                                        exoPlayer.trackSelectionParameters = exoPlayer.trackSelectionParameters
                                            .buildUpon()
                                            .clearOverridesOfType(C.TRACK_TYPE_TEXT)
                                            .setTrackTypeDisabled(C.TRACK_TYPE_TEXT, false)
                                            .build()
                                        exoPlayer.setMediaItem(
                                            buildMediaItem(streamUrl, currentEntry, tr, activeQuality?.type.orEmpty(), subtitleOffsetMs),
                                            pos
                                        )
                                        exoPlayer.prepare()
                                        exoPlayer.playWhenReady = true
                                        showHud("字幕：$lbl")
                                        closeHeavyPanel()
                                    }
                                )
                            }
                            items(textTracks, key = { it.key }) { tr ->
                                val active = selectedEmbeddedSubKey == tr.key || (selectedSub == null && tr.selected)
                                TvFilterChip(
                                    label = tr.label,
                                    selected = active,
                                    onClick = {
                                        selectedSub = null
                                        selectedEmbeddedSubKey = tr.key
                                        val normLang = normalizeTvTrackLang(tr.lang, tr.rawLabel)
                                        saveDirTrackMemory {
                                            it.copy(
                                                subtitleMode = "embedded",
                                                subtitleLang = normLang,
                                                subtitleLabel = tr.label
                                            )
                                        }
                                        val ov = TrackSelectionOverride(tr.group.mediaTrackGroup, listOf(tr.trackIndex))
                                        exoPlayer.trackSelectionParameters = exoPlayer.trackSelectionParameters
                                            .buildUpon()
                                            .setTrackTypeDisabled(C.TRACK_TYPE_TEXT, false)
                                            .setOverrideForType(ov)
                                            .build()
                                        showHud("字幕：${tr.label}")
                                        closeHeavyPanel()
                                    }
                                )
                            }
                        }

                        TvPanelTab.MORE -> {
                            items(PlaybackSpeedPresets) { rate ->
                                val active = abs(rate - playbackSpeed) < 0.05f
                                TvFilterChip(
                                    label = formatSpeedLabel(rate),
                                    selected = active,
                                    onClick = {
                                        playbackSpeed = rate
                                        exoPlayer.setPlaybackSpeed(rate)
                                        scope.launch {
                                            runCatching { apiClient.saveMediaPrefs(mediaPrefs.copy(playbackRate = rate.toDouble())) }
                                        }
                                        showHud("倍速 ${formatSpeedLabel(rate)}")
                                        closeHeavyPanel()
                                    }
                                )
                            }
                            item {
                                TvFilterChip(
                                    label = if (mediaPrefs.autoPlayNext) "自动连播：开" else "自动连播：关",
                                    selected = mediaPrefs.autoPlayNext,
                                    onClick = {
                                        val next = !mediaPrefs.autoPlayNext
                                        scope.launch {
                                            runCatching { apiClient.saveMediaPrefs(mediaPrefs.copy(autoPlayNext = next)) }
                                                .onSuccess {
                                                    mediaPrefs = it
                                                    showHud(if (it.autoPlayNext) "自动连播：开" else "自动连播：关")
                                                }
                                                .onFailure {
                                                    showHud("保存自动连播偏好失败")
                                                }
                                        }
                                    }
                                )
                            }
                            item {
                                TvGlassButton(
                                    label = "外部播放器 (Kodi/VLC/Nova)",
                                    accentContent = true,
                                    onClick = {
                                        val url = activeQuality?.url ?: streamUrl
                                        if (url.isNotBlank()) {
                                            exoPlayer.pause()
                                            AndroidFileBridge.openLoopbackExternalPlayer(context, url, "video/*", currentEntry.name)
                                        }
                                    }
                                )
                            }
                        }
                    }
                }

                // 字幕外观定制与时间轴偏移子行
                if (panelTab == TvPanelTab.SUBTITLE) {
                    LazyRow(
                        horizontalArrangement = Arrangement.spacedBy(10.dp),
                        contentPadding = PaddingValues(vertical = 2.dp)
                    ) {
                        item {
                            TvFilterChip(
                                label = "字号：${subtitleStyle.size.label}",
                                selected = false,
                                onClick = {
                                    val next = subtitleStyle.copy(size = subtitleStyle.size.next())
                                    updateSubtitleStyle(next, "字号：${next.size.label}")
                                }
                            )
                        }
                        item {
                            TvFilterChip(
                                label = "描边：${subtitleStyle.edge.label}",
                                selected = false,
                                onClick = {
                                    val next = subtitleStyle.copy(edge = subtitleStyle.edge.next())
                                    updateSubtitleStyle(next, "描边：${next.edge.label}")
                                }
                            )
                        }
                        item {
                            TvFilterChip(
                                label = "颜色：${subtitleStyle.color.label}",
                                selected = false,
                                onClick = {
                                    val next = subtitleStyle.copy(color = subtitleStyle.color.next())
                                    updateSubtitleStyle(next, "颜色：${next.color.label}")
                                }
                            )
                        }
                        item {
                            TvFilterChip(
                                label = "底色：${subtitleStyle.background.label}",
                                selected = false,
                                onClick = {
                                    val next = subtitleStyle.copy(background = subtitleStyle.background.next())
                                    updateSubtitleStyle(next, "底色：${next.background.label}")
                                }
                            )
                        }
                        if (selectedSub != null) {
                            item { TvFilterChip(label = "-1.0s", selected = false, onClick = { shiftExternalSubtitle(subtitleOffsetMs - 1000) }) }
                            item { TvFilterChip(label = "-0.5s", selected = false, onClick = { shiftExternalSubtitle(subtitleOffsetMs - 500) }) }
                            item {
                                TvFilterChip(
                                    label = "偏移 ${formatSubtitleOffsetLabel(subtitleOffsetMs)}（归零）",
                                    selected = subtitleOffsetMs != 0,
                                    onClick = { shiftExternalSubtitle(0) }
                                )
                            }
                            item { TvFilterChip(label = "+0.5s", selected = false, onClick = { shiftExternalSubtitle(subtitleOffsetMs + 500) }) }
                            item { TvFilterChip(label = "+1.0s", selected = false, onClick = { shiftExternalSubtitle(subtitleOffsetMs + 1000) }) }
                        } else if (selectedEmbeddedSubKey != null || textTracks.any { it.selected }) {
                            item {
                                Text(
                                    text = "内封字幕暂不支持时间轴偏移",
                                    color = TvPalette.TextSecondary,
                                    style = TvTypography.Label,
                                    modifier = Modifier.padding(horizontal = 10.dp, vertical = 10.dp)
                                )
                            }
                        }
                    }
                }
            }
        }
    }
}

private data class Quad<A, B, C, D>(val a: A, val b: B, val c: C, val d: D)
