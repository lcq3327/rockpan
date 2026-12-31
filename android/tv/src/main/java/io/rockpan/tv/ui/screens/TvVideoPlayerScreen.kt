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
import androidx.compose.foundation.background
import androidx.compose.foundation.focusable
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
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyRow
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.CircularProgressIndicator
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
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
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
import io.rockpan.tv.TvPreferredSubtitleLang
import io.rockpan.tv.TvSubtitleEdgePreset
import io.rockpan.tv.TvSubtitleStyleConfig
import io.rockpan.tv.TvTrackCandidate
import io.rockpan.tv.TvTrackMemoryEntry
import io.rockpan.tv.clampSubtitleOffsetMs
import io.rockpan.tv.classifyTvPlaybackError
import io.rockpan.tv.data.TvPrefsStore
import io.rockpan.tv.formatSubtitleOffsetLabel
import io.rockpan.tv.matchTvAudioTrackIndex
import io.rockpan.tv.matchTvEmbeddedSubtitleIndex
import io.rockpan.tv.matchTvExternalSubtitle
import io.rockpan.tv.normalizeTvTrackLang
import io.rockpan.tv.parseTvVideoTitle
import io.rockpan.tv.tvReconnectBackoffMs
import io.rockpan.tv.tvReconnectStageLabel
import io.rockpan.tv.tvSeekDeltaMs
import io.rockpan.tv.ui.TvCardSurface
import io.rockpan.tv.ui.TvPrimaryButton
import io.rockpan.tv.ui.theme.TvPalette
import kotlinx.coroutines.Job
import kotlinx.coroutines.async
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.delay
import kotlinx.coroutines.isActive
import kotlinx.coroutines.launch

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
@Composable
fun TvVideoPlayerScreen(
    driveId: String,
    videos: List<DriveFileEntryDto>,
    initialIndex: Int,
    apiClient: RockPanApiClient,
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

    var currentIndex by remember { mutableIntStateOf(initialIndex.coerceIn(0, (videos.size - 1).coerceAtLeast(0))) }
    val currentEntry = videos.getOrNull(currentIndex) ?: return
    val parentDir = remember(currentEntry.path) { parentRelPath(currentEntry.path) }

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
    var episodeMetaMap by remember { mutableStateOf<Map<String, MediaMetaItemDto>>(emptyMap()) }
    var playbackSpeed by remember { mutableFloatStateOf(1.0f) }
    var positionMs by remember { mutableLongStateOf(0L) }
    var durationMs by remember { mutableLongStateOf(0L) }

    var panelOpen by remember { mutableStateOf(false) }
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

    fun persistProgress(entry: DriveFileEntryDto, posMs: Long, durMs: Long) {
        val posSec = posMs / 1000.0
        val durSec = durMs / 1000.0
        if (!shouldSaveResumeProgress(entry.inCryptScope, posSec, durSec)) return
        val posterPath = posterByPath[entry.path].orEmpty()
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
        if (currentEntry.inCryptScope || !prefsStore.rememberTrackPerSeries) return
        prefsStore.saveTrackMemory(driveId, parentDir, update)
        dirTrackMemory = prefsStore.getTrackMemory(driveId, parentDir)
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
            buildMediaItem(streamUrl, currentEntry, subTrack, activeQuality?.type.orEmpty(), nextOffset),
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
        exoPlayer.setMediaItem(buildMediaItem(next.url, currentEntry, selectedSub, next.type), resumeMs)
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
                        buildMediaItem(streamUrl, currentEntry, selectedSub, activeQuality?.type.orEmpty(), subtitleOffsetMs),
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

                val streamRes = apiClient.getDriveStreamUrl(driveId, currentEntry.path)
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
                    buildMediaItem(targetOpt.url, currentEntry, selectedSub, targetOpt.type, subtitleOffsetMs),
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

    fun manualHealAndRetry() {
        val basePlan = errorPlan ?: classifyTvPlaybackError(2001, "network")
        startReconnectAttempt(attempt = 3, plan = basePlan, rawDetail = errorDetailCode, isManual = true)
    }

    LaunchedEffect(hudText) {
        if (hudText != null) {
            delay(1_800L)
            hudText = null
        }
    }

    LaunchedEffect(Unit) {
        runCatching { playerFocusRequester.requestFocus() }
    }

    LaunchedEffect(panelOpen) {
        delay(60L)
        if (panelOpen) {
            runCatching { panelFocusRequester.requestFocus() }
        } else if (errorMessage == null) {
            runCatching { playerFocusRequester.requestFocus() }
        }
    }

    LaunchedEffect(errorMessage) {
        if (errorMessage != null) {
            delay(60L)
            runCatching { errorPrimaryFocus.requestFocus() }
        }
    }

    BackHandler {
        when {
            panelOpen -> {
                panelOpen = false
                runCatching { playerFocusRequester.requestFocus() }
            }

            errorMessage != null -> {
                persistProgress(currentEntry, exoPlayer.currentPosition, exoPlayer.duration)
                onClose()
            }

            else -> {
                val now = System.currentTimeMillis()
                if (now - lastBackPressMs <= 2_000L) {
                    persistProgress(currentEntry, exoPlayer.currentPosition, exoPlayer.duration)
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
                if (playbackState == Player.STATE_ENDED && mediaPrefs.autoPlayNext && currentIndex < videos.lastIndex) {
                    persistProgress(currentEntry, exoPlayer.duration, exoPlayer.duration)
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
                        if (!tryFallback()) {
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
                            startReconnectAttempt(reconnectAttempt + 1, plan, rawDetail)
                        } else if (!tryFallback()) {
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
            persistProgress(currentEntry, exoPlayer.currentPosition, exoPlayer.duration)
            exoPlayer.removeListener(listener)
            exoPlayer.release()
        }
    }

    LaunchedEffect(nextCountdownSec) {
        if (nextCountdownSec <= 0) return@LaunchedEffect
        delay(1_000L)
        if (nextCountdownSec <= 1) {
            nextCountdownSec = 0
            if (currentIndex < videos.lastIndex) {
                currentIndex += 1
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

    Box(
        modifier = Modifier
            .fillMaxSize()
            .background(Color.Black)
            .focusRequester(playerFocusRequester)
            .focusable()
            .onPreviewKeyEvent { ev ->
                if (panelOpen) return@onPreviewKeyEvent false
                val native = ev.nativeKeyEvent
                if (native.action != AndroidKeyEvent.ACTION_DOWN) return@onPreviewKeyEvent false
                when (native.keyCode) {
                    AndroidKeyEvent.KEYCODE_DPAD_LEFT, AndroidKeyEvent.KEYCODE_MEDIA_REWIND -> {
                        val delta = tvSeekDeltaMs(isForward = false, repeatCount = native.repeatCount)
                        val target = (exoPlayer.currentPosition + delta).coerceAtLeast(0L)
                        exoPlayer.seekTo(target)
                        positionMs = target
                        showHud("快退至 ${formatMediaDuration(target)}")
                        true
                    }

                    AndroidKeyEvent.KEYCODE_DPAD_RIGHT, AndroidKeyEvent.KEYCODE_MEDIA_FAST_FORWARD -> {
                        val delta = tvSeekDeltaMs(isForward = true, repeatCount = native.repeatCount)
                        val dur = exoPlayer.duration.takeIf { it > 0L } ?: Long.MAX_VALUE
                        val target = (exoPlayer.currentPosition + delta).coerceAtMost(dur)
                        exoPlayer.seekTo(target)
                        positionMs = target
                        showHud("快进至 ${formatMediaDuration(target)}")
                        true
                    }

                    AndroidKeyEvent.KEYCODE_DPAD_CENTER,
                    AndroidKeyEvent.KEYCODE_ENTER,
                    AndroidKeyEvent.KEYCODE_MEDIA_PLAY_PAUSE -> {
                        if (exoPlayer.isPlaying) {
                            exoPlayer.pause()
                            showHud("已暂停")
                        } else {
                            exoPlayer.play()
                            showHud("继续播放")
                        }
                        true
                    }

                    AndroidKeyEvent.KEYCODE_DPAD_UP -> {
                        val qLabel = activeQuality?.label?.ifBlank { "原画" } ?: "原画"
                        val aLabel = audioTracks.firstOrNull { it.selected }?.label ?: "默认音轨"
                        val sLabel = selectedSub?.let { it.label.ifBlank { it.name } }
                            ?: textTracks.firstOrNull { it.key == selectedEmbeddedSubKey || it.selected }?.label
                            ?: "无字幕"
                        showHud("$qLabel · $aLabel · $sLabel")
                        true
                    }

                    AndroidKeyEvent.KEYCODE_DPAD_DOWN,
                    AndroidKeyEvent.KEYCODE_MENU -> {
                        panelOpen = true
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

        if (reconnectStage != null && errorMessage == null) {
            Column(
                modifier = Modifier
                    .align(Alignment.Center)
                    .background(TvPalette.Surface.copy(alpha = 0.94f), RoundedCornerShape(18.dp))
                    .padding(horizontal = 28.dp, vertical = 22.dp),
                horizontalAlignment = Alignment.CenterHorizontally,
                verticalArrangement = Arrangement.spacedBy(12.dp)
            ) {
                CircularProgressIndicator(color = TvPalette.FocusRing)
                Text(
                    text = if (manualHealing) "正在执行自愈重连…" else "连接中断，正在自动重连（第 $reconnectAttempt/$reconnectMax 次）",
                    color = TvPalette.TextPrimary,
                    fontSize = 16.sp,
                    fontWeight = FontWeight.SemiBold
                )
                Text(
                    text = reconnectStage.orEmpty(),
                    color = TvPalette.TextSecondary,
                    fontSize = 13.sp
                )
                TvCardSurface(onClick = {
                    val url = activeQuality?.url ?: streamUrl
                    if (url.isNotBlank()) {
                        reconnectJob?.cancel()
                        reconnectStage = null
                        AndroidFileBridge.openLoopbackExternalPlayer(context, url, "video/*", currentEntry.name)
                    }
                }) {
                    Text(
                        text = "切外部播放",
                        color = TvPalette.Warning,
                        fontSize = 13.sp,
                        modifier = Modifier.padding(horizontal = 16.dp, vertical = 8.dp)
                    )
                }
            }
        }

        if (hudText != null) {
            Box(
                modifier = Modifier
                    .align(Alignment.TopCenter)
                    .padding(top = 36.dp)
                    .background(Color.Black.copy(alpha = 0.78f), RoundedCornerShape(12.dp))
                    .padding(horizontal = 22.dp, vertical = 10.dp)
            ) {
                Text(hudText.orEmpty(), color = Color.White, fontSize = 18.sp, fontWeight = FontWeight.Medium)
            }
        }

        if (nextCountdownSec > 0 && currentIndex < videos.lastIndex) {
            Box(
                modifier = Modifier
                    .align(Alignment.BottomEnd)
                    .padding(40.dp)
                    .background(TvPalette.Surface.copy(alpha = 0.94f), RoundedCornerShape(16.dp))
                    .padding(20.dp)
            ) {
                Row(
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(14.dp)
                ) {
                    Text(
                        text = "${nextCountdownSec}s 后自动播放下一集",
                        color = TvPalette.TextPrimary,
                        fontSize = 16.sp
                    )
                    TvPrimaryButton(label = "立即播放", onClick = {
                        nextCountdownSec = 0
                        currentIndex += 1
                    })
                    TvCardSurface(onClick = { nextCountdownSec = 0 }) {
                        Text("取消", modifier = Modifier.padding(horizontal = 14.dp, vertical = 8.dp), fontSize = 14.sp)
                    }
                }
            }
        }

        if (errorMessage != null) {
            val plan = errorPlan
            val preferExternal = plan?.preferExternalPlayer == true
            val openExternal: () -> Unit = {
                val url = activeQuality?.url ?: streamUrl
                if (url.isNotBlank()) {
                    AndroidFileBridge.openLoopbackExternalPlayer(context, url, "video/*", currentEntry.name)
                }
            }
            Column(
                modifier = Modifier
                    .align(Alignment.Center)
                    .background(TvPalette.Surface.copy(alpha = 0.96f), RoundedCornerShape(18.dp))
                    .padding(horizontal = 32.dp, vertical = 26.dp),
                horizontalAlignment = Alignment.CenterHorizontally,
                verticalArrangement = Arrangement.spacedBy(12.dp)
            ) {
                Text(
                    text = plan?.title ?: errorMessage.orEmpty(),
                    color = Color.White,
                    fontSize = 18.sp,
                    fontWeight = FontWeight.SemiBold
                )
                if (!plan?.hint.isNullOrBlank()) {
                    Text(
                        text = plan?.hint.orEmpty(),
                        color = TvPalette.TextSecondary,
                        fontSize = 13.sp
                    )
                }
                if (errorDetailCode.isNotBlank()) {
                    Text(
                        text = errorDetailCode,
                        color = TvPalette.TextMuted,
                        fontSize = 11.sp
                    )
                }
                Spacer(modifier = Modifier.height(2.dp))
                Row(horizontalArrangement = Arrangement.spacedBy(12.dp)) {
                    if (preferExternal) {
                        TvPrimaryButton(
                            label = "外部播放器打开",
                            onClick = openExternal,
                            modifier = Modifier.focusRequester(errorPrimaryFocus)
                        )
                        TvCardSurface(onClick = { manualHealAndRetry() }) {
                            Text("自愈重连", modifier = Modifier.padding(horizontal = 16.dp, vertical = 10.dp), fontSize = 14.sp)
                        }
                    } else {
                        TvPrimaryButton(
                            label = "自愈重连",
                            onClick = { manualHealAndRetry() },
                            modifier = Modifier.focusRequester(errorPrimaryFocus)
                        )
                        TvCardSurface(onClick = openExternal) {
                            Text("外部播放器打开", color = TvPalette.Warning, modifier = Modifier.padding(horizontal = 16.dp, vertical = 10.dp), fontSize = 14.sp)
                        }
                    }
                    TvCardSurface(onClick = {
                        reconnectJob?.cancel()
                        persistProgress(currentEntry, exoPlayer.currentPosition, exoPlayer.duration)
                        onClose()
                    }) {
                        Text("返回", modifier = Modifier.padding(horizontal = 18.dp, vertical = 10.dp), fontSize = 14.sp)
                    }
                }
            }
        }

        // 底部 TV 影院控制面板
        AnimatedVisibility(
            visible = panelOpen,
            enter = fadeIn(),
            exit = fadeOut(),
            modifier = Modifier.align(Alignment.BottomCenter)
        ) {
            Column(
                modifier = Modifier
                    .fillMaxWidth()
                    .background(
                        Brush.verticalGradient(
                            listOf(Color.Transparent, Color.Black.copy(alpha = 0.92f))
                        )
                    )
                    .padding(horizontal = 48.dp, vertical = 28.dp),
                verticalArrangement = Arrangement.spacedBy(14.dp)
            ) {
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.SpaceBetween,
                    verticalAlignment = Alignment.CenterVertically
                ) {
                    Text(
                        text = currentEntry.name,
                        color = Color.White,
                        fontSize = 19.sp,
                        fontWeight = FontWeight.SemiBold,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                        modifier = Modifier.weight(1f)
                    )
                    Spacer(modifier = Modifier.width(16.dp))
                    Text(
                        text = "${formatMediaDuration(positionMs)} / ${formatMediaDuration(durationMs)}",
                        color = TvPalette.TextSecondary,
                        fontSize = 15.sp
                    )
                }
                val ratio = if (durationMs > 0L) (positionMs.toFloat() / durationMs.toFloat()).coerceIn(0f, 1f) else 0f
                LinearProgressIndicator(
                    progress = { ratio },
                    modifier = Modifier
                        .fillMaxWidth()
                        .height(5.dp)
                        .clip(RoundedCornerShape(99.dp)),
                    color = TvPalette.FocusRing,
                    trackColor = TvPalette.Border
                )
                Row(horizontalArrangement = Arrangement.spacedBy(10.dp)) {
                    TvPanelTab.entries.forEachIndexed { idx, tab ->
                        val active = panelTab == tab
                        TvCardSurface(
                            onClick = { panelTab = tab },
                            modifier = if (idx == 0) Modifier.focusRequester(panelFocusRequester) else Modifier
                        ) {
                            Text(
                                text = tab.label,
                                color = if (active) TvPalette.FocusRing else TvPalette.TextPrimary,
                                fontSize = 14.sp,
                                fontWeight = if (active) FontWeight.SemiBold else FontWeight.Normal,
                                modifier = Modifier.padding(horizontal = 14.dp, vertical = 8.dp)
                            )
                        }
                    }
                    Spacer(modifier = Modifier.weight(1f))
                    TvCardSurface(onClick = {
                        panelOpen = false
                        runCatching { playerFocusRequester.requestFocus() }
                    }) {
                        Text("收起面板", fontSize = 14.sp, modifier = Modifier.padding(horizontal = 14.dp, vertical = 8.dp))
                    }
                }
                LazyRow(
                    horizontalArrangement = Arrangement.spacedBy(10.dp),
                    contentPadding = PaddingValues(end = 12.dp)
                ) {
                    when (panelTab) {
                        TvPanelTab.EPISODES -> {
                            itemsIndexed(videos) { idx, ep ->
                                val active = idx == currentIndex
                                val parsed = remember(ep.name) { parseTvVideoTitle(ep.name) }
                                val epMeta = episodeMetaMap[ep.path]
                                val subStatus = when {
                                    epMeta == null -> null
                                    epMeta.completed -> "已看完 · ${formatMediaDuration((epMeta.durationSec * 1000).toLong())}"
                                    epMeta.durationSec > 0 && epMeta.positionSec >= 3.0 -> {
                                        val pct = ((epMeta.positionSec / epMeta.durationSec) * 100).toInt().coerceIn(0, 99)
                                        "看到 ${pct}% · ${formatMediaDuration((epMeta.durationSec * 1000).toLong())}"
                                    }
                                    epMeta.durationSec > 0 -> formatMediaDuration((epMeta.durationSec * 1000).toLong())
                                    else -> null
                                }
                                TvCardSurface(onClick = {
                                    if (idx != currentIndex) {
                                        persistProgress(currentEntry, exoPlayer.currentPosition, exoPlayer.duration)
                                        currentIndex = idx
                                        panelOpen = false
                                    }
                                }) {
                                    Column(
                                        modifier = Modifier
                                            .width(236.dp)
                                            .padding(horizontal = 14.dp, vertical = 9.dp),
                                        verticalArrangement = Arrangement.spacedBy(2.dp)
                                    ) {
                                        Text(
                                            text = "${idx + 1}. ${parsed.episodeBadge ?: parsed.displayTitle}",
                                            color = if (active) TvPalette.FocusRing else TvPalette.TextPrimary,
                                            maxLines = 1,
                                            overflow = TextOverflow.Ellipsis,
                                            fontWeight = if (active) FontWeight.SemiBold else FontWeight.Normal,
                                            fontSize = 14.sp
                                        )
                                        Text(
                                            text = subStatus ?: parsed.displayTitle,
                                            color = if (epMeta?.completed == true) TvPalette.Success else TvPalette.TextSecondary,
                                            maxLines = 1,
                                            overflow = TextOverflow.Ellipsis,
                                            fontSize = 11.sp
                                        )
                                    }
                                }
                            }
                        }

                        TvPanelTab.QUALITY -> {
                            items(qualities, key = { it.id }) { opt ->
                                val active = activeQuality?.id == opt.id
                                TvCardSurface(onClick = {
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
                                        panelOpen = false
                                    }
                                }) {
                                    Text(
                                        text = opt.label,
                                        color = if (active) TvPalette.FocusRing else TvPalette.TextPrimary,
                                        fontSize = 14.sp,
                                        modifier = Modifier.padding(horizontal = 18.dp, vertical = 10.dp)
                                    )
                                }
                            }
                        }

                        TvPanelTab.AUDIO -> {
                            if (audioTracks.isEmpty()) {
                                item { Text("当前为单音轨", color = TvPalette.TextSecondary, fontSize = 14.sp) }
                            } else {
                                items(audioTracks, key = { it.key }) { tr ->
                                    TvCardSurface(onClick = {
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
                                        panelOpen = false
                                    }) {
                                        Text(
                                            text = tr.label,
                                            color = if (tr.selected) TvPalette.FocusRing else TvPalette.TextPrimary,
                                            fontSize = 14.sp,
                                            modifier = Modifier.padding(horizontal = 16.dp, vertical = 10.dp)
                                        )
                                    }
                                }
                            }
                        }

                        TvPanelTab.SUBTITLE -> {
                            item {
                                TvCardSurface(onClick = {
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
                                    panelOpen = false
                                }) {
                                    Text(
                                        "关闭字幕",
                                        color = if (selectedSub == null && selectedEmbeddedSubKey == null) TvPalette.FocusRing else TvPalette.TextPrimary,
                                        fontSize = 14.sp,
                                        modifier = Modifier.padding(horizontal = 16.dp, vertical = 10.dp)
                                    )
                                }
                            }
                            items(externalSubs, key = { it.path }) { tr ->
                                val active = selectedSub?.path == tr.path
                                TvCardSurface(onClick = {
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
                                    panelOpen = false
                                }) {
                                    Text(
                                        text = tr.label.ifBlank { tr.name },
                                        color = if (active) TvPalette.FocusRing else TvPalette.TextPrimary,
                                        fontSize = 14.sp,
                                        modifier = Modifier.padding(horizontal = 16.dp, vertical = 10.dp)
                                    )
                                }
                            }
                            items(textTracks, key = { it.key }) { tr ->
                                val active = selectedEmbeddedSubKey == tr.key || (selectedSub == null && tr.selected)
                                TvCardSurface(onClick = {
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
                                    panelOpen = false
                                }) {
                                    Text(
                                        text = tr.label,
                                        color = if (active) TvPalette.FocusRing else TvPalette.TextPrimary,
                                        fontSize = 14.sp,
                                        modifier = Modifier.padding(horizontal = 16.dp, vertical = 10.dp)
                                    )
                                }
                            }
                        }

                        TvPanelTab.MORE -> {
                            items(PlaybackSpeedPresets) { rate ->
                                val active = kotlin.math.abs(rate - playbackSpeed) < 0.05f
                                TvCardSurface(onClick = {
                                    playbackSpeed = rate
                                    exoPlayer.setPlaybackSpeed(rate)
                                    scope.launch {
                                        runCatching { apiClient.saveMediaPrefs(mediaPrefs.copy(playbackRate = rate.toDouble())) }
                                    }
                                    showHud("倍速 ${formatSpeedLabel(rate)}")
                                    panelOpen = false
                                }) {
                                    Text(
                                        text = formatSpeedLabel(rate),
                                        color = if (active) TvPalette.FocusRing else TvPalette.TextPrimary,
                                        fontSize = 14.sp,
                                        modifier = Modifier.padding(horizontal = 14.dp, vertical = 10.dp)
                                    )
                                }
                            }
                            item {
                                TvCardSurface(onClick = {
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
                                }) {
                                    Text(
                                        text = if (mediaPrefs.autoPlayNext) "自动连播：开" else "自动连播：关",
                                        color = if (mediaPrefs.autoPlayNext) TvPalette.FocusRing else TvPalette.TextPrimary,
                                        fontSize = 14.sp,
                                        modifier = Modifier.padding(horizontal = 16.dp, vertical = 10.dp)
                                    )
                                }
                            }
                            item {
                                TvCardSurface(onClick = {
                                    val url = activeQuality?.url ?: streamUrl
                                    if (url.isNotBlank()) {
                                        exoPlayer.pause()
                                        AndroidFileBridge.openLoopbackExternalPlayer(context, url, "video/*", currentEntry.name)
                                    }
                                }) {
                                    Text(
                                        "外部播放器 (Kodi/VLC/Nova)",
                                        color = TvPalette.Warning,
                                        fontSize = 14.sp,
                                        modifier = Modifier.padding(horizontal = 16.dp, vertical = 10.dp)
                                    )
                                }
                            }
                        }
                    }
                }
                if (panelTab == TvPanelTab.SUBTITLE) {
                    LazyRow(
                        horizontalArrangement = Arrangement.spacedBy(10.dp),
                        contentPadding = PaddingValues(end = 12.dp)
                    ) {
                        item {
                            TvCardSurface(onClick = {
                                val next = subtitleStyle.copy(size = subtitleStyle.size.next())
                                updateSubtitleStyle(next, "字号：${next.size.label}")
                            }) {
                                Text("字号：${subtitleStyle.size.label}", color = TvPalette.TextPrimary, fontSize = 13.sp, modifier = Modifier.padding(horizontal = 14.dp, vertical = 8.dp))
                            }
                        }
                        item {
                            TvCardSurface(onClick = {
                                val next = subtitleStyle.copy(edge = subtitleStyle.edge.next())
                                updateSubtitleStyle(next, "描边：${next.edge.label}")
                            }) {
                                Text("描边：${subtitleStyle.edge.label}", color = TvPalette.TextPrimary, fontSize = 13.sp, modifier = Modifier.padding(horizontal = 14.dp, vertical = 8.dp))
                            }
                        }
                        item {
                            TvCardSurface(onClick = {
                                val next = subtitleStyle.copy(color = subtitleStyle.color.next())
                                updateSubtitleStyle(next, "颜色：${next.color.label}")
                            }) {
                                Text("颜色：${subtitleStyle.color.label}", color = TvPalette.TextPrimary, fontSize = 13.sp, modifier = Modifier.padding(horizontal = 14.dp, vertical = 8.dp))
                            }
                        }
                        item {
                            TvCardSurface(onClick = {
                                val next = subtitleStyle.copy(background = subtitleStyle.background.next())
                                updateSubtitleStyle(next, "底色：${next.background.label}")
                            }) {
                                Text("底色：${subtitleStyle.background.label}", color = TvPalette.TextPrimary, fontSize = 13.sp, modifier = Modifier.padding(horizontal = 14.dp, vertical = 8.dp))
                            }
                        }
                        if (selectedSub != null) {
                            item {
                                TvCardSurface(onClick = { shiftExternalSubtitle(subtitleOffsetMs - 1000) }) {
                                    Text("-1.0s", color = TvPalette.FocusRing, fontSize = 13.sp, modifier = Modifier.padding(horizontal = 12.dp, vertical = 8.dp))
                                }
                            }
                            item {
                                TvCardSurface(onClick = { shiftExternalSubtitle(subtitleOffsetMs - 500) }) {
                                    Text("-0.5s", color = TvPalette.FocusRing, fontSize = 13.sp, modifier = Modifier.padding(horizontal = 12.dp, vertical = 8.dp))
                                }
                            }
                            item {
                                TvCardSurface(onClick = { shiftExternalSubtitle(0) }) {
                                    Text("偏移 ${formatSubtitleOffsetLabel(subtitleOffsetMs)}（归零）", color = TvPalette.TextPrimary, fontSize = 13.sp, modifier = Modifier.padding(horizontal = 12.dp, vertical = 8.dp))
                                }
                            }
                            item {
                                TvCardSurface(onClick = { shiftExternalSubtitle(subtitleOffsetMs + 500) }) {
                                    Text("+0.5s", color = TvPalette.FocusRing, fontSize = 13.sp, modifier = Modifier.padding(horizontal = 12.dp, vertical = 8.dp))
                                }
                            }
                            item {
                                TvCardSurface(onClick = { shiftExternalSubtitle(subtitleOffsetMs + 1000) }) {
                                    Text("+1.0s", color = TvPalette.FocusRing, fontSize = 13.sp, modifier = Modifier.padding(horizontal = 12.dp, vertical = 8.dp))
                                }
                            }
                        } else if (selectedEmbeddedSubKey != null || textTracks.any { it.selected }) {
                            item {
                                Text(
                                    text = "内封字幕暂不支持时间轴偏移",
                                    color = TvPalette.TextSecondary,
                                    fontSize = 12.sp,
                                    modifier = Modifier.padding(horizontal = 12.dp, vertical = 8.dp)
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
