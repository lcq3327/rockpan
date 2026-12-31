package io.rockpan.app.ui.screens.preview

import android.app.Activity
import android.content.Context
import android.content.ContextWrapper
import android.content.pm.ActivityInfo
import android.media.AudioManager
import android.net.Uri
import android.view.ViewGroup
import android.view.WindowManager
import android.widget.FrameLayout
import androidx.activity.compose.BackHandler
import androidx.annotation.OptIn
import androidx.compose.animation.AnimatedVisibility
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.background
import androidx.compose.foundation.gestures.awaitEachGesture
import androidx.compose.foundation.gestures.awaitFirstDown
import androidx.compose.foundation.gestures.detectTapGestures
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.statusBarsPadding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.outlined.ArrowBack
import androidx.compose.material.icons.automirrored.outlined.OpenInNew
import androidx.compose.material.icons.automirrored.outlined.VolumeUp
import androidx.compose.material.icons.filled.Pause
import androidx.compose.material.icons.filled.PlayArrow
import androidx.compose.material.icons.outlined.AspectRatio
import androidx.compose.material.icons.outlined.Audiotrack
import androidx.compose.material.icons.outlined.BrightnessHigh
import androidx.compose.material.icons.outlined.Cast
import androidx.compose.material.icons.outlined.Forward10
import androidx.compose.material.icons.outlined.HighQuality
import androidx.compose.material.icons.outlined.Lock
import androidx.compose.material.icons.outlined.PictureInPictureAlt
import androidx.compose.material.icons.outlined.Replay10
import androidx.compose.material.icons.outlined.ScreenRotation
import androidx.compose.material.icons.outlined.SkipNext
import androidx.compose.material.icons.outlined.SkipPrevious
import androidx.compose.material.icons.outlined.Subtitles
import androidx.compose.material3.Button
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Slider
import androidx.compose.material3.SliderDefaults
import androidx.compose.material3.Surface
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
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.layout.onSizeChanged
import androidx.compose.ui.platform.LocalContext
import androidx.lifecycle.compose.LocalLifecycleOwner
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.IntSize
import androidx.compose.ui.unit.dp
import androidx.compose.ui.viewinterop.AndroidView
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.LifecycleEventObserver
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
import androidx.media3.ui.PlayerView
import io.rockpan.app.data.api.RockPanApiClient
import io.rockpan.app.data.api.RockPanApiException
import io.rockpan.app.data.model.DriveFileEntryDto
import io.rockpan.app.data.model.DriveSubtitleTrackDto
import io.rockpan.app.data.model.MediaPrefsDto
import io.rockpan.app.data.model.VideoQualityOptionDto
import io.rockpan.app.data.transfer.AndroidFileBridge
import io.rockpan.app.ui.screens.dlna.DlnaCastSheet
import io.rockpan.app.ui.theme.TabularNumberStyle
import io.rockpan.app.ui.theme.semanticColors
import io.rockpan.app.utils.formatMiddleEllipsis
import kotlinx.coroutines.async
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.delay
import kotlinx.coroutines.isActive
import kotlinx.coroutines.launch
import kotlin.math.abs

private enum class VideoGestureMode {
    NONE,
    BRIGHTNESS,
    VOLUME,
    SEEK
}

/**
 * 全原生 Media3 视频播放器：
 * - 倍速记忆、自动外挂字幕（.srt/.vtt 经 Go 核心转 WebVTT）；
 * - 左侧亮度 / 右侧音量 / 横向进度拖动 / 双击 ±10s；
 * - 画中画（PiP）、横竖屏切换、画面适应/裁剪切换、外部播放器兜底；
 * - 加密作用域目录严禁向 SQLite 持久化断点续播进度。
 */
@OptIn(UnstableApi::class)
@Composable
fun VideoPlayerScreen(
    driveId: String,
    videos: List<DriveFileEntryDto>,
    initialIndex: Int,
    apiClient: RockPanApiClient,
    inPictureInPictureMode: Boolean,
    onEnterPiP: () -> Unit,
    onClose: () -> Unit,
    onVaultLocked: () -> Unit,
    onOpenExternal: (DriveFileEntryDto) -> Unit
) {
    val context = LocalContext.current
    val activity = remember(context) { context.findActivity() }
    val audioManager = remember(context) {
        context.getSystemService(Context.AUDIO_SERVICE) as? AudioManager
    }
    val lifecycleOwner = LocalLifecycleOwner.current
    val scope = rememberCoroutineScope()

    var currentIndex by remember { mutableIntStateOf(initialIndex.coerceIn(0, (videos.size - 1).coerceAtLeast(0))) }
    val currentEntry = videos.getOrNull(currentIndex)

    if (currentEntry == null) {
        LaunchedEffect(Unit) { onClose() }
        return
    }

    var isLoadingStream by remember { mutableStateOf(true) }
    var errorMessage by remember { mutableStateOf<String?>(null) }
    var streamUrl by remember { mutableStateOf("") }
    var availableQualities by remember { mutableStateOf<List<VideoQualityOptionDto>>(emptyList()) }
    var activeQuality by remember { mutableStateOf<VideoQualityOptionDto?>(null) }
    var attemptedQualityIds by remember { mutableStateOf<Set<String>>(emptySet()) }
    var streamAttemptSeq by remember { mutableIntStateOf(0) }
    var streamReadyForAttempt by remember { mutableStateOf(false) }
    var embeddedAudioTracks by remember { mutableStateOf<List<EmbeddedTrackItem>>(emptyList()) }
    var embeddedTextTracks by remember { mutableStateOf<List<EmbeddedTrackItem>>(emptyList()) }
    var subtitles by remember { mutableStateOf<List<DriveSubtitleTrackDto>>(emptyList()) }
    var selectedSubtitle by remember { mutableStateOf<DriveSubtitleTrackDto?>(null) }
    var selectedEmbeddedSubKey by remember { mutableStateOf<String?>(null) }
    var mediaPrefs by remember { mutableStateOf(MediaPrefsDto()) }
    var playbackSpeed by remember { mutableFloatStateOf(1.0f) }

    var isPlaying by remember { mutableStateOf(false) }
    var isBuffering by remember { mutableStateOf(true) }
    var positionMs by remember { mutableLongStateOf(0L) }
    var durationMs by remember { mutableLongStateOf(0L) }
    var sliderDragging by remember { mutableStateOf(false) }
    var sliderPreviewMs by remember { mutableLongStateOf(0L) }

    var controlsVisible by remember { mutableStateOf(true) }
    var showSpeedMenu by remember { mutableStateOf(false) }
    var showQualityMenu by remember { mutableStateOf(false) }
    var showAudioTrackMenu by remember { mutableStateOf(false) }
    var showSubtitleMenu by remember { mutableStateOf(false) }
    var showDlnaCastSheet by remember { mutableStateOf(false) }
    var zoomCrop by remember { mutableStateOf(false) }
    var isLandscape by remember { mutableStateOf(false) }
    var playerSize by remember { mutableStateOf(IntSize.Zero) }

    var hudLabel by remember { mutableStateOf<String?>(null) }
    var hudIcon by remember { mutableStateOf<GestureHudKind?>(null) }
    var hudProgress by remember { mutableStateOf<Float?>(null) }

    val initialOrientation = remember(activity) {
        activity?.requestedOrientation ?: ActivityInfo.SCREEN_ORIENTATION_UNSPECIFIED
    }
    val initialBrightness = remember(activity) {
        activity?.window?.attributes?.screenBrightness ?: WindowManager.LayoutParams.BRIGHTNESS_OVERRIDE_NONE
    }

    val exoPlayer = remember(context, apiClient) {
        val dataSourceFactory = OkHttpDataSource.Factory(apiClient.streamingHttpClient)
        val renderersFactory = DefaultRenderersFactory(context)
            .setExtensionRendererMode(DefaultRenderersFactory.EXTENSION_RENDERER_MODE_ON)
            .setEnableDecoderFallback(true)
        val audioAttributes = AudioAttributes.Builder()
            .setUsage(C.USAGE_MEDIA)
            .setContentType(C.AUDIO_CONTENT_TYPE_MOVIE)
            .build()
        ExoPlayer.Builder(context, renderersFactory)
            .setMediaSourceFactory(DefaultMediaSourceFactory(dataSourceFactory))
            .setAudioAttributes(audioAttributes, true)
            .setHandleAudioBecomingNoisy(true)
            .build()
    }

    fun persistProgress(entry: DriveFileEntryDto, posMs: Long, durMs: Long) {
        val posSec = posMs / 1000.0
        val durSec = durMs / 1000.0
        if (!shouldSaveResumeProgress(entry.inCryptScope, posSec, durSec)) return
        scope.launch {
            runCatching {
                apiClient.saveMediaProgress(driveId, entry.path, posSec, durSec)
            }
        }
    }

    fun buildMediaItem(
        url: String,
        entry: DriveFileEntryDto,
        subTrack: DriveSubtitleTrackDto?,
        streamType: String = ""
    ): MediaItem {
        val builder = MediaItem.Builder()
            .setMediaId("$driveId:${entry.path}")
            .setUri(Uri.parse(url))
        if (isHlsStream(url, streamType)) {
            builder.setMimeType(MimeTypes.APPLICATION_M3U8)
        }
        if (subTrack != null) {
            val subUrl = apiClient.buildSubtitleUrl(driveId, subTrack.path)
            val subCfg = MediaItem.SubtitleConfiguration.Builder(Uri.parse(subUrl))
                .setMimeType(MimeTypes.TEXT_VTT)
                .setLanguage(subTrack.lang.ifBlank { "und" })
                .setLabel(subTrack.label.ifBlank { subTrack.name })
                .setSelectionFlags(C.SELECTION_FLAG_DEFAULT)
                .build()
            builder.setSubtitleConfigurations(listOf(subCfg))
        }
        return builder.build()
    }

    fun showTransientHud(kind: GestureHudKind, label: String, progress: Float? = null) {
        hudIcon = kind
        hudLabel = label
        hudProgress = progress
    }

    fun trySwitchToFallback(reasonFallbackMsg: String): Boolean {
        val cur = activeQuality ?: return false
        val nextAttempted = attemptedQualityIds + cur.id
        attemptedQualityIds = nextAttempted
        val nextOpt = pickFallbackVideoQuality(availableQualities, cur.id, nextAttempted)
            ?: return false
        if (!AndroidFileBridge.isLoopbackHttpUrl(nextOpt.url)) {
            return false
        }
        val resumeMs = exoPlayer.currentPosition.coerceAtLeast(positionMs)
        activeQuality = nextOpt
        streamUrl = nextOpt.url
        errorMessage = null
        isBuffering = true
        streamReadyForAttempt = false
        streamAttemptSeq += 1
        exoPlayer.setMediaItem(buildMediaItem(nextOpt.url, currentEntry, selectedSubtitle, nextOpt.type), resumeMs)
        exoPlayer.setPlaybackSpeed(playbackSpeed)
        exoPlayer.prepare()
        exoPlayer.playWhenReady = true
        showTransientHud(GestureHudKind.SEEK, "已自动切换至「${nextOpt.label}」")
        if (reasonFallbackMsg.isNotBlank()) {
            // keep HUD non-blocking
        }
        return true
    }

    LaunchedEffect(hudLabel) {
        if (hudLabel != null) {
            delay(1_100L)
            hudLabel = null
            hudProgress = null
        }
    }

    BackHandler {
        persistProgress(currentEntry, exoPlayer.currentPosition, exoPlayer.duration)
        onClose()
    }

    DisposableEffect(exoPlayer) {
        val listener = object : Player.Listener {
            override fun onIsPlayingChanged(playing: Boolean) {
                isPlaying = playing
            }

            override fun onPlaybackStateChanged(playbackState: Int) {
                isBuffering = playbackState == Player.STATE_BUFFERING
                if (playbackState == Player.STATE_READY) {
                    streamReadyForAttempt = true
                }
                val dur = exoPlayer.duration
                if (dur > 0L) durationMs = dur
                if (playbackState == Player.STATE_ENDED &&
                    mediaPrefs.autoPlayNext &&
                    currentIndex < videos.lastIndex
                ) {
                    persistProgress(currentEntry, exoPlayer.duration, exoPlayer.duration)
                    currentIndex += 1
                }
            }

            override fun onTracksChanged(tracks: Tracks) {
                val audioList = mutableListOf<EmbeddedTrackItem>()
                val textList = mutableListOf<EmbeddedTrackItem>()
                tracks.groups.forEachIndexed { gIdx, group ->
                    when (group.type) {
                        C.TRACK_TYPE_AUDIO -> {
                            for (tIdx in 0 until group.length) {
                                val fmt = group.getTrackFormat(tIdx)
                                val lang = fmt.language.orEmpty()
                                val label = buildEmbeddedTrackLabel(fmt.label, lang, audioList.size + 1, "音轨")
                                audioList += EmbeddedTrackItem(
                                    key = "a:$gIdx:$tIdx",
                                    group = group,
                                    trackIndex = tIdx,
                                    label = label,
                                    selected = group.isTrackSelected(tIdx)
                                )
                            }
                        }

                        C.TRACK_TYPE_TEXT -> {
                            for (tIdx in 0 until group.length) {
                                val fmt = group.getTrackFormat(tIdx)
                                val lang = fmt.language.orEmpty()
                                val label = buildEmbeddedTrackLabel(fmt.label, lang, textList.size + 1, "内封字幕")
                                textList += EmbeddedTrackItem(
                                    key = "t:$gIdx:$tIdx",
                                    group = group,
                                    trackIndex = tIdx,
                                    label = label,
                                    selected = group.isTrackSelected(tIdx)
                                )
                            }
                        }
                    }
                }
                embeddedAudioTracks = audioList
                embeddedTextTracks = textList
            }

            override fun onPlayerError(error: PlaybackException) {
                val rawMsg = error.localizedMessage ?: "视频解码或播放失败，可尝试外部播放器"
                if (!trySwitchToFallback(rawMsg)) {
                    errorMessage = rawMsg
                    isBuffering = false
                }
            }
        }
        exoPlayer.addListener(listener)
        onDispose {
            persistProgress(currentEntry, exoPlayer.currentPosition, exoPlayer.duration)
            exoPlayer.removeListener(listener)
            exoPlayer.release()
            activity?.requestedOrientation = initialOrientation
            activity?.window?.let { win ->
                val lp = win.attributes
                lp.screenBrightness = initialBrightness
                win.attributes = lp
            }
        }
    }

    DisposableEffect(lifecycleOwner, exoPlayer) {
        val observer = LifecycleEventObserver { _, event ->
            if (event == Lifecycle.Event.ON_STOP && !inPictureInPictureMode) {
                exoPlayer.pause()
            }
        }
        lifecycleOwner.lifecycle.addObserver(observer)
        onDispose {
            lifecycleOwner.lifecycle.removeObserver(observer)
        }
    }

    // 加载当前视频流地址、字幕列表、媒体偏好与非加密断点进度
    LaunchedEffect(driveId, currentEntry.path) {
        isLoadingStream = true
        errorMessage = null
        streamUrl = ""
        availableQualities = emptyList()
        activeQuality = null
        attemptedQualityIds = emptySet()
        streamReadyForAttempt = false
        embeddedAudioTracks = emptyList()
        embeddedTextTracks = emptyList()
        subtitles = emptyList()
        selectedSubtitle = null
        selectedEmbeddedSubKey = null
        positionMs = 0L
        durationMs = 0L
        isBuffering = true
        exoPlayer.stop()
        exoPlayer.clearMediaItems()

        try {
            val loaded = coroutineScope {
                val streamDef = async { apiClient.getDriveStreamUrl(driveId, currentEntry.path) }
                val subDef = async { runCatching { apiClient.listDriveSubtitles(driveId, currentEntry.path) }.getOrNull() }
                val prefsDef = async { runCatching { apiClient.getMediaPrefs() }.getOrNull() }
                val progDef = if (!currentEntry.inCryptScope) {
                    async { runCatching { apiClient.getMediaProgress(driveId, currentEntry.path) }.getOrNull() }
                } else {
                    null
                }
                LoadedVideoBundle(
                    stream = streamDef.await(),
                    subtitles = subDef.await()?.tracks.orEmpty(),
                    prefs = prefsDef.await() ?: MediaPrefsDto(),
                    progressSec = progDef?.await()?.let {
                        normalizedResumePositionSec(it.positionSec, it.durationSec)
                    } ?: 0.0
                )
            }

            val qualities = normalizedVideoQualities(loaded.stream)
                .filter { AndroidFileBridge.isLoopbackHttpUrl(it.url) }
            val initialOpt = pickInitialVideoQuality(loaded.stream)
                ?.takeIf { AndroidFileBridge.isLoopbackHttpUrl(it.url) }
                ?: qualities.firstOrNull()
                ?: throw IllegalArgumentException("已拦截非本机安全视频流地址")

            availableQualities = qualities
            activeQuality = initialOpt
            streamUrl = initialOpt.url
            subtitles = loaded.subtitles
            mediaPrefs = loaded.prefs
            playbackSpeed = clampPlaybackSpeed(loaded.prefs.playbackRate.toFloat())

            val autoSub = loaded.subtitles.firstOrNull { track ->
                val prefLang = loaded.prefs.subtitleLang.lowercase()
                prefLang.isNotBlank() && track.lang.lowercase().startsWith(prefLang)
            }
            selectedSubtitle = autoSub

            streamAttemptSeq += 1
            exoPlayer.setMediaItem(buildMediaItem(initialOpt.url, currentEntry, autoSub, initialOpt.type))
            exoPlayer.setPlaybackSpeed(playbackSpeed)
            exoPlayer.prepare()
            if (loaded.progressSec >= 3.0) {
                exoPlayer.seekTo((loaded.progressSec * 1000.0).toLong())
                showTransientHud(GestureHudKind.SEEK, "已从 ${formatMediaDuration((loaded.progressSec * 1000.0).toLong())} 续播")
            }
            exoPlayer.playWhenReady = true
            isLoadingStream = false
        } catch (err: RockPanApiException) {
            isLoadingStream = false
            isBuffering = false
            if (err.isVaultLocked) {
                exoPlayer.stop()
                onVaultLocked()
                return@LaunchedEffect
            }
            errorMessage = err.message
        } catch (err: Exception) {
            isLoadingStream = false
            isBuffering = false
            errorMessage = err.message ?: "无法加载视频流"
        }
    }

    // 进度轮询 + 每 10s 自动保存断点（非加密）
    LaunchedEffect(exoPlayer, currentEntry.path, currentEntry.inCryptScope) {
        var tickCount = 0
        while (isActive) {
            if (!sliderDragging) {
                positionMs = exoPlayer.currentPosition.coerceAtLeast(0L)
                val dur = exoPlayer.duration
                if (dur > 0L) durationMs = dur
            }
            tickCount++
            if (tickCount % 20 == 0 && exoPlayer.isPlaying) {
                persistProgress(currentEntry, exoPlayer.currentPosition, exoPlayer.duration)
            }
            delay(500L)
        }
    }

    // 12 秒起播超时看门狗：原画卡死或无法起播时自动切换云端 HLS / FFmpeg 封装兜底
    LaunchedEffect(streamAttemptSeq, isLoadingStream, errorMessage) {
        if (isLoadingStream || errorMessage != null || activeQuality == null || streamReadyForAttempt) {
            return@LaunchedEffect
        }
        delay(12_000L)
        if (!streamReadyForAttempt && errorMessage == null) {
            trySwitchToFallback("视频加载超时，可尝试外部播放器打开")
        }
    }

    // 控制条 4 秒自动隐藏
    LaunchedEffect(controlsVisible, isPlaying, showSpeedMenu, showQualityMenu, showAudioTrackMenu, showSubtitleMenu) {
        if (controlsVisible && isPlaying && !showSpeedMenu && !showQualityMenu && !showAudioTrackMenu && !showSubtitleMenu) {
            delay(4_000L)
            controlsVisible = false
        }
    }

    fun switchQuality(option: VideoQualityOptionDto) {
        showQualityMenu = false
        if (option.id == activeQuality?.id) return
        if (!AndroidFileBridge.isLoopbackHttpUrl(option.url)) return
        val resumeMs = exoPlayer.currentPosition.coerceAtLeast(positionMs)
        val wasPlaying = exoPlayer.playWhenReady
        attemptedQualityIds = attemptedQualityIds - option.id
        activeQuality = option
        streamUrl = option.url
        errorMessage = null
        isBuffering = true
        streamReadyForAttempt = false
        streamAttemptSeq += 1
        exoPlayer.setMediaItem(buildMediaItem(option.url, currentEntry, selectedSubtitle, option.type), resumeMs)
        exoPlayer.setPlaybackSpeed(playbackSpeed)
        exoPlayer.prepare()
        exoPlayer.playWhenReady = wasPlaying
        showTransientHud(GestureHudKind.SEEK, "画质：${option.label}")
    }

    fun selectEmbeddedAudioTrack(item: EmbeddedTrackItem) {
        showAudioTrackMenu = false
        val override = TrackSelectionOverride(item.group.mediaTrackGroup, listOf(item.trackIndex))
        exoPlayer.trackSelectionParameters = exoPlayer.trackSelectionParameters
            .buildUpon()
            .setOverrideForType(override)
            .build()
        showTransientHud(GestureHudKind.VOLUME, "音轨：${item.label}")
    }

    fun selectEmbeddedSubtitleTrack(item: EmbeddedTrackItem) {
        showSubtitleMenu = false
        selectedSubtitle = null
        selectedEmbeddedSubKey = item.key
        val override = TrackSelectionOverride(item.group.mediaTrackGroup, listOf(item.trackIndex))
        exoPlayer.trackSelectionParameters = exoPlayer.trackSelectionParameters
            .buildUpon()
            .setTrackTypeDisabled(C.TRACK_TYPE_TEXT, false)
            .setOverrideForType(override)
            .build()
        showTransientHud(GestureHudKind.SUBTITLE, item.label)
    }

    fun switchSubtitle(track: DriveSubtitleTrackDto?) {
        showSubtitleMenu = false
        if (streamUrl.isEmpty()) return
        val resumeMs = exoPlayer.currentPosition.coerceAtLeast(0L)
        val wasPlaying = exoPlayer.playWhenReady
        selectedSubtitle = track
        selectedEmbeddedSubKey = null
        exoPlayer.trackSelectionParameters = exoPlayer.trackSelectionParameters
            .buildUpon()
            .clearOverridesOfType(C.TRACK_TYPE_TEXT)
            .setTrackTypeDisabled(C.TRACK_TYPE_TEXT, track == null)
            .build()
        exoPlayer.setMediaItem(
            buildMediaItem(streamUrl, currentEntry, track, activeQuality?.type.orEmpty()),
            resumeMs
        )
        exoPlayer.setPlaybackSpeed(playbackSpeed)
        exoPlayer.prepare()
        exoPlayer.playWhenReady = wasPlaying
        showTransientHud(
            GestureHudKind.SUBTITLE,
            track?.label?.ifBlank { track.name } ?: "已关闭字幕"
        )
    }

    fun applySpeed(rate: Float) {
        showSpeedMenu = false
        val clamped = clampPlaybackSpeed(rate)
        playbackSpeed = clamped
        exoPlayer.setPlaybackSpeed(clamped)
        showTransientHud(GestureHudKind.SEEK, "倍速 ${formatSpeedLabel(clamped)}")
        scope.launch {
            runCatching {
                val updated = apiClient.saveMediaPrefs(mediaPrefs.copy(playbackRate = clamped.toDouble()))
                mediaPrefs = updated
            }
        }
    }

    fun switchVideo(nextIndex: Int) {
        if (nextIndex !in videos.indices || nextIndex == currentIndex) return
        persistProgress(currentEntry, exoPlayer.currentPosition, exoPlayer.duration)
        currentIndex = nextIndex
    }

    Box(
        modifier = Modifier
            .fillMaxSize()
            .background(Color.Black)
            .onSizeChanged { playerSize = it }
    ) {
        AndroidView(
            factory = { ctx ->
                PlayerView(ctx).apply {
                    player = exoPlayer
                    useController = false
                    keepScreenOn = true
                    resizeMode = AspectRatioFrameLayout.RESIZE_MODE_FIT
                    layoutParams = FrameLayout.LayoutParams(
                        ViewGroup.LayoutParams.MATCH_PARENT,
                        ViewGroup.LayoutParams.MATCH_PARENT
                    )
                }
            },
            update = { view ->
                view.player = exoPlayer
                view.resizeMode = if (zoomCrop) {
                    AspectRatioFrameLayout.RESIZE_MODE_ZOOM
                } else {
                    AspectRatioFrameLayout.RESIZE_MODE_FIT
                }
            },
            modifier = Modifier.fillMaxSize()
        )

        // 手势交互层（仅非 PiP 模式启用）
        if (!inPictureInPictureMode) {
            Box(
                modifier = Modifier
                    .fillMaxSize()
                    .pointerInput(exoPlayer, playerSize) {
                        detectTapGestures(
                            onTap = { controlsVisible = !controlsVisible },
                            onDoubleTap = { pos ->
                                val width = playerSize.width.coerceAtLeast(1)
                                if (pos.x < width * 0.4f) {
                                    val target = (exoPlayer.currentPosition - 10_000L).coerceAtLeast(0L)
                                    exoPlayer.seekTo(target)
                                    positionMs = target
                                    showTransientHud(GestureHudKind.SEEK, "快退 10 秒")
                                } else if (pos.x > width * 0.6f) {
                                    val dur = exoPlayer.duration.takeIf { it > 0L } ?: Long.MAX_VALUE
                                    val target = (exoPlayer.currentPosition + 10_000L).coerceAtMost(dur)
                                    exoPlayer.seekTo(target)
                                    positionMs = target
                                    showTransientHud(GestureHudKind.SEEK, "快进 10 秒")
                                } else {
                                    if (exoPlayer.isPlaying) exoPlayer.pause() else exoPlayer.play()
                                }
                            }
                        )
                    }
                    .pointerInput(exoPlayer, playerSize, activity, audioManager) {
                        awaitEachGesture {
                            val down = awaitFirstDown(requireUnconsumed = false)
                            val width = playerSize.width.coerceAtLeast(1)
                            val height = playerSize.height.coerceAtLeast(1)
                            var mode = VideoGestureMode.NONE
                            var accumX = 0f
                            var accumY = 0f
                            val startPosMs = exoPlayer.currentPosition.coerceAtLeast(0L)
                            val durMs = exoPlayer.duration.takeIf { it > 0L } ?: 0L
                            var pendingSeekMs = startPosMs

                            val startBrightness = activity?.window?.attributes?.screenBrightness
                                ?.takeIf { it >= 0f } ?: 0.5f
                            val maxVol = (audioManager?.getStreamMaxVolume(AudioManager.STREAM_MUSIC) ?: 15).coerceAtLeast(1)
                            val startVol = audioManager?.getStreamVolume(AudioManager.STREAM_MUSIC)?.toFloat() ?: 0f

                            do {
                                val event = awaitPointerEvent()
                                val change = event.changes.firstOrNull { it.id == down.id } ?: break
                                val dx = change.position.x - change.previousPosition.x
                                val dy = change.position.y - change.previousPosition.y
                                accumX += dx
                                accumY += dy

                                if (mode == VideoGestureMode.NONE) {
                                    if (abs(accumX) > 24f && abs(accumX) > abs(accumY) * 1.2f && durMs > 0L) {
                                        mode = VideoGestureMode.SEEK
                                    } else if (abs(accumY) > 24f && abs(accumY) > abs(accumX) * 1.2f) {
                                        mode = if (down.position.x < width / 2f) {
                                            VideoGestureMode.BRIGHTNESS
                                        } else {
                                            VideoGestureMode.VOLUME
                                        }
                                    }
                                }

                                when (mode) {
                                    VideoGestureMode.BRIGHTNESS -> {
                                        val delta = (-accumY / (height * 0.7f))
                                        val next = (startBrightness + delta).coerceIn(0.05f, 1.0f)
                                        activity?.window?.let { win ->
                                            val lp = win.attributes
                                            lp.screenBrightness = next
                                            win.attributes = lp
                                        }
                                        showTransientHud(
                                            GestureHudKind.BRIGHTNESS,
                                            "亮度 ${(next * 100).toInt()}%",
                                            next
                                        )
                                        change.consume()
                                    }

                                    VideoGestureMode.VOLUME -> {
                                        val delta = (-accumY / (height * 0.7f)) * maxVol
                                        val nextVol = (startVol + delta).coerceIn(0f, maxVol.toFloat())
                                        audioManager?.setStreamVolume(AudioManager.STREAM_MUSIC, nextVol.toInt(), 0)
                                        val ratio = nextVol / maxVol.toFloat()
                                        showTransientHud(
                                            GestureHudKind.VOLUME,
                                            "音量 ${(ratio * 100).toInt()}%",
                                            ratio
                                        )
                                        change.consume()
                                    }

                                    VideoGestureMode.SEEK -> {
                                        val shiftMs = ((accumX / width.toFloat()) * 90_000f).toLong()
                                        pendingSeekMs = (startPosMs + shiftMs).coerceIn(0L, durMs)
                                        showTransientHud(
                                            GestureHudKind.SEEK,
                                            "${formatMediaDuration(pendingSeekMs)} / ${formatMediaDuration(durMs)}",
                                            pendingSeekMs.toFloat() / durMs.toFloat()
                                        )
                                        change.consume()
                                    }

                                    VideoGestureMode.NONE -> Unit
                                }
                            } while (event.changes.any { it.pressed })

                            if (mode == VideoGestureMode.SEEK && durMs > 0L) {
                                exoPlayer.seekTo(pendingSeekMs)
                                positionMs = pendingSeekMs
                            }
                        }
                    }
            )
        }

        // 加载 / 缓冲指示
        if ((isLoadingStream || isBuffering) && errorMessage == null) {
            CircularProgressIndicator(
                color = Color.White,
                modifier = Modifier.align(Alignment.Center)
            )
        }

        // 手势 HUD
        if (hudLabel != null && !inPictureInPictureMode) {
            Surface(
                color = Color.Black.copy(alpha = 0.74f),
                shape = RoundedCornerShape(14.dp),
                modifier = Modifier.align(Alignment.Center)
            ) {
                Column(
                    horizontalAlignment = Alignment.CenterHorizontally,
                    modifier = Modifier.padding(horizontal = 18.dp, vertical = 12.dp)
                ) {
                    val icon = when (hudIcon) {
                        GestureHudKind.BRIGHTNESS -> Icons.Outlined.BrightnessHigh
                        GestureHudKind.VOLUME -> Icons.AutoMirrored.Outlined.VolumeUp
                        GestureHudKind.SUBTITLE -> Icons.Outlined.Subtitles
                        else -> null
                    }
                    if (icon != null) {
                        Icon(icon, contentDescription = null, tint = Color.White, modifier = Modifier.size(24.dp))
                        Spacer(modifier = Modifier.height(6.dp))
                    }
                    Text(
                        text = hudLabel.orEmpty(),
                        style = MaterialTheme.typography.labelLarge.merge(TabularNumberStyle),
                        color = Color.White
                    )
                    val p = hudProgress
                    if (p != null) {
                        Spacer(modifier = Modifier.height(6.dp))
                        Box(
                            modifier = Modifier
                                .width(110.dp)
                                .height(4.dp)
                                .background(Color.White.copy(alpha = 0.25f), RoundedCornerShape(999.dp))
                        ) {
                            Box(
                                modifier = Modifier
                                    .fillMaxWidth(p.coerceIn(0f, 1f))
                                    .height(4.dp)
                                    .background(Color.White, RoundedCornerShape(999.dp))
                            )
                        }
                    }
                }
            }
        }

        // 错误状态
        if (errorMessage != null && !inPictureInPictureMode) {
            Surface(
                color = Color.Black.copy(alpha = 0.85f),
                shape = RoundedCornerShape(18.dp),
                modifier = Modifier
                    .align(Alignment.Center)
                    .padding(24.dp)
            ) {
                Column(
                    horizontalAlignment = Alignment.CenterHorizontally,
                    verticalArrangement = Arrangement.spacedBy(12.dp),
                    modifier = Modifier.padding(20.dp)
                ) {
                    Text(
                        text = errorMessage.orEmpty(),
                        style = MaterialTheme.typography.bodyMedium,
                        color = Color.White
                    )
                    Row(horizontalArrangement = Arrangement.spacedBy(12.dp)) {
                        Button(onClick = { onOpenExternal(currentEntry) }) {
                            Icon(Icons.AutoMirrored.Outlined.OpenInNew, contentDescription = null, modifier = Modifier.size(18.dp))
                            Spacer(modifier = Modifier.width(6.dp))
                            Text("外部播放器打开")
                        }
                    }
                }
            }
        }

        // 控制层（画中画模式隐藏）
        AnimatedVisibility(
            visible = controlsVisible && !inPictureInPictureMode,
            enter = fadeIn(),
            exit = fadeOut(),
            modifier = Modifier.fillMaxSize()
        ) {
            Box(modifier = Modifier.fillMaxSize()) {
                // 顶部通透悬浮控制条
                Surface(
                    shape = RoundedCornerShape(22.dp),
                    color = MaterialTheme.semanticColors.mediaOverlayScrim.copy(alpha = 0.70f),
                    border = BorderStroke(1.dp, Color.White.copy(alpha = 0.14f)),
                    modifier = Modifier
                        .fillMaxWidth()
                        .align(Alignment.TopCenter)
                        .statusBarsPadding()
                        .padding(horizontal = 12.dp, vertical = 10.dp)
                ) {
                    Row(
                        modifier = Modifier
                            .fillMaxWidth()
                            .padding(horizontal = 4.dp, vertical = 4.dp),
                        verticalAlignment = Alignment.CenterVertically
                    ) {
                    IconButton(onClick = {
                        persistProgress(currentEntry, exoPlayer.currentPosition, exoPlayer.duration)
                        onClose()
                    }) {
                        Icon(
                            Icons.AutoMirrored.Outlined.ArrowBack,
                            contentDescription = "返回",
                            tint = Color.White
                        )
                    }
                    Row(
                        verticalAlignment = Alignment.CenterVertically,
                        modifier = Modifier.weight(1f)
                    ) {
                        Text(
                            text = formatMiddleEllipsis(currentEntry.name, 22),
                            style = MaterialTheme.typography.titleMedium,
                            color = Color.White,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis,
                            modifier = Modifier.weight(1f, fill = false)
                        )
                        if (currentEntry.inCryptScope) {
                            Spacer(modifier = Modifier.width(6.dp))
                            Icon(
                                Icons.Outlined.Lock,
                                contentDescription = "加密视频不记录断点",
                                tint = MaterialTheme.semanticColors.mediaAccentWarm,
                                modifier = Modifier.size(16.dp)
                            )
                        }
                    }
                    if (availableQualities.size > 1) {
                        Box {
                            Surface(
                                onClick = { showQualityMenu = true },
                                color = Color.White.copy(alpha = 0.16f),
                                shape = RoundedCornerShape(8.dp)
                            ) {
                                Row(
                                    verticalAlignment = Alignment.CenterVertically,
                                    modifier = Modifier.padding(horizontal = 7.dp, vertical = 5.dp)
                                ) {
                                    Icon(
                                        Icons.Outlined.HighQuality,
                                        contentDescription = "清晰度",
                                        tint = Color.White,
                                        modifier = Modifier.size(14.dp)
                                    )
                                    Spacer(modifier = Modifier.width(3.dp))
                                    Text(
                                        text = activeQuality?.label ?: "原画",
                                        style = MaterialTheme.typography.labelMedium,
                                        color = Color.White
                                    )
                                }
                            }
                            DropdownMenu(
                                expanded = showQualityMenu,
                                onDismissRequest = { showQualityMenu = false }
                            ) {
                                availableQualities.forEach { opt ->
                                    val active = activeQuality?.id == opt.id
                                    DropdownMenuItem(
                                        text = {
                                            Text(
                                                opt.label,
                                                fontWeight = if (active) FontWeight.SemiBold else FontWeight.Normal
                                            )
                                        },
                                        onClick = { switchQuality(opt) }
                                    )
                                }
                            }
                        }
                        Spacer(modifier = Modifier.width(4.dp))
                    }
                    if (embeddedAudioTracks.size > 1) {
                        Box {
                            IconButton(onClick = { showAudioTrackMenu = true }) {
                                Icon(
                                    Icons.Outlined.Audiotrack,
                                    contentDescription = "切换音轨",
                                    tint = Color.White
                                )
                            }
                            DropdownMenu(
                                expanded = showAudioTrackMenu,
                                onDismissRequest = { showAudioTrackMenu = false }
                            ) {
                                embeddedAudioTracks.forEach { track ->
                                    DropdownMenuItem(
                                        text = {
                                            Text(
                                                track.label,
                                                fontWeight = if (track.selected) FontWeight.SemiBold else FontWeight.Normal
                                            )
                                        },
                                        onClick = { selectEmbeddedAudioTrack(track) }
                                    )
                                }
                            }
                        }
                    }
                    if (subtitles.isNotEmpty() || embeddedTextTracks.isNotEmpty()) {
                        Box {
                            IconButton(onClick = { showSubtitleMenu = true }) {
                                Icon(
                                    Icons.Outlined.Subtitles,
                                    contentDescription = "字幕",
                                    tint = if (selectedSubtitle != null || selectedEmbeddedSubKey != null) MaterialTheme.semanticColors.mediaAccentPrimary else Color.White
                                )
                            }
                            DropdownMenu(
                                expanded = showSubtitleMenu,
                                onDismissRequest = { showSubtitleMenu = false }
                            ) {
                                DropdownMenuItem(
                                    text = {
                                        Text(
                                            "关闭字幕",
                                            fontWeight = if (selectedSubtitle == null && selectedEmbeddedSubKey == null) FontWeight.SemiBold else FontWeight.Normal
                                        )
                                    },
                                    onClick = { switchSubtitle(null) }
                                )
                                subtitles.forEach { track ->
                                    val active = selectedSubtitle?.path == track.path
                                    DropdownMenuItem(
                                        text = {
                                            Text(
                                                track.label.ifBlank { track.name },
                                                fontWeight = if (active) FontWeight.SemiBold else FontWeight.Normal
                                            )
                                        },
                                        onClick = { switchSubtitle(track) }
                                    )
                                }
                                embeddedTextTracks.forEach { track ->
                                    val active = selectedEmbeddedSubKey == track.key || (selectedSubtitle == null && track.selected)
                                    DropdownMenuItem(
                                        text = {
                                            Text(
                                                track.label,
                                                fontWeight = if (active) FontWeight.SemiBold else FontWeight.Normal
                                            )
                                        },
                                        onClick = { selectEmbeddedSubtitleTrack(track) }
                                    )
                                }
                            }
                        }
                    }
                    Box {
                        Surface(
                            onClick = { showSpeedMenu = true },
                            color = Color.White.copy(alpha = 0.16f),
                            shape = RoundedCornerShape(8.dp)
                        ) {
                            Text(
                                text = formatSpeedLabel(playbackSpeed),
                                style = MaterialTheme.typography.labelMedium.merge(TabularNumberStyle),
                                color = Color.White,
                                modifier = Modifier.padding(horizontal = 8.dp, vertical = 5.dp)
                            )
                        }
                        DropdownMenu(
                            expanded = showSpeedMenu,
                            onDismissRequest = { showSpeedMenu = false }
                        ) {
                            PlaybackSpeedPresets.forEach { preset ->
                                DropdownMenuItem(
                                    text = {
                                        Text(
                                            formatSpeedLabel(preset),
                                            fontWeight = if (abs(preset - playbackSpeed) < 0.05f) {
                                                FontWeight.SemiBold
                                            } else {
                                                FontWeight.Normal
                                            }
                                        )
                                    },
                                    onClick = { applySpeed(preset) }
                                )
                            }
                        }
                    }
                    IconButton(onClick = { showDlnaCastSheet = true }) {
                        Icon(Icons.Outlined.Cast, contentDescription = "DLNA 投屏", tint = Color.White)
                    }
                    IconButton(onClick = onEnterPiP) {
                        Icon(Icons.Outlined.PictureInPictureAlt, contentDescription = "画中画", tint = Color.White)
                    }
                    IconButton(onClick = {
                        isLandscape = !isLandscape
                        activity?.requestedOrientation = if (isLandscape) {
                            ActivityInfo.SCREEN_ORIENTATION_SENSOR_LANDSCAPE
                        } else {
                            ActivityInfo.SCREEN_ORIENTATION_PORTRAIT
                        }
                    }) {
                        Icon(Icons.Outlined.ScreenRotation, contentDescription = "切换横竖屏", tint = Color.White)
                    }
                    IconButton(onClick = { onOpenExternal(currentEntry) }) {
                        Icon(Icons.AutoMirrored.Outlined.OpenInNew, contentDescription = "外部播放器", tint = Color.White)
                    }
                    }
                }

                // 中央播放控制按钮
                if (!isLoadingStream && errorMessage == null) {
                    Row(
                        modifier = Modifier.align(Alignment.Center),
                        horizontalArrangement = Arrangement.spacedBy(28.dp),
                        verticalAlignment = Alignment.CenterVertically
                    ) {
                        IconButton(
                            onClick = {
                                val target = (exoPlayer.currentPosition - 10_000L).coerceAtLeast(0L)
                                exoPlayer.seekTo(target)
                                positionMs = target
                            },
                            modifier = Modifier
                                .size(52.dp)
                                .background(Color.Black.copy(alpha = 0.45f), CircleShape)
                        ) {
                            Icon(Icons.Outlined.Replay10, contentDescription = "快退 10 秒", tint = Color.White, modifier = Modifier.size(30.dp))
                        }
                        IconButton(
                            onClick = {
                                if (exoPlayer.isPlaying) exoPlayer.pause() else exoPlayer.play()
                            },
                            modifier = Modifier
                                .size(68.dp)
                                .background(Color.Black.copy(alpha = 0.55f), CircleShape)
                        ) {
                            Icon(
                                imageVector = if (isPlaying) Icons.Filled.Pause else Icons.Filled.PlayArrow,
                                contentDescription = if (isPlaying) "暂停" else "播放",
                                tint = Color.White,
                                modifier = Modifier.size(40.dp)
                            )
                        }
                        IconButton(
                            onClick = {
                                val dur = exoPlayer.duration.takeIf { it > 0L } ?: Long.MAX_VALUE
                                val target = (exoPlayer.currentPosition + 10_000L).coerceAtMost(dur)
                                exoPlayer.seekTo(target)
                                positionMs = target
                            },
                            modifier = Modifier
                                .size(52.dp)
                                .background(Color.Black.copy(alpha = 0.45f), CircleShape)
                        ) {
                            Icon(Icons.Outlined.Forward10, contentDescription = "快进 10 秒", tint = Color.White, modifier = Modifier.size(30.dp))
                        }
                    }
                }

                // 底部通透悬浮进度条与切集控制面板
                Surface(
                    shape = RoundedCornerShape(22.dp),
                    color = MaterialTheme.semanticColors.mediaOverlayScrim.copy(alpha = 0.72f),
                    border = BorderStroke(1.dp, Color.White.copy(alpha = 0.14f)),
                    modifier = Modifier
                        .fillMaxWidth()
                        .align(Alignment.BottomCenter)
                        .navigationBarsPadding()
                        .padding(horizontal = 12.dp, vertical = 10.dp)
                ) {
                    Column(
                        modifier = Modifier
                            .fillMaxWidth()
                            .padding(horizontal = 12.dp, vertical = 8.dp)
                    ) {
                    val activePos = if (sliderDragging) sliderPreviewMs else positionMs
                    val maxDur = durationMs.coerceAtLeast(1L)
                    Row(
                        modifier = Modifier.fillMaxWidth(),
                        verticalAlignment = Alignment.CenterVertically
                    ) {
                        Text(
                            text = formatMediaDuration(activePos),
                            style = MaterialTheme.typography.labelMedium.merge(TabularNumberStyle),
                            color = Color.White
                        )
                        Slider(
                            value = activePos.coerceIn(0L, maxDur).toFloat() / maxDur.toFloat(),
                            onValueChange = { ratio ->
                                sliderDragging = true
                                sliderPreviewMs = (ratio * maxDur).toLong()
                            },
                            onValueChangeFinished = {
                                exoPlayer.seekTo(sliderPreviewMs)
                                positionMs = sliderPreviewMs
                                sliderDragging = false
                            },
                            colors = SliderDefaults.colors(
                                thumbColor = Color.White,
                                activeTrackColor = MaterialTheme.semanticColors.mediaAccentPrimary,
                                inactiveTrackColor = Color.White.copy(alpha = 0.3f)
                            ),
                            modifier = Modifier
                                .weight(1f)
                                .padding(horizontal = 8.dp)
                        )
                        Text(
                            text = formatMediaDuration(durationMs),
                            style = MaterialTheme.typography.labelMedium.merge(TabularNumberStyle),
                            color = Color.White
                        )
                    }
                    Row(
                        modifier = Modifier.fillMaxWidth(),
                        horizontalArrangement = Arrangement.SpaceBetween,
                        verticalAlignment = Alignment.CenterVertically
                    ) {
                        Row(verticalAlignment = Alignment.CenterVertically) {
                            IconButton(
                                onClick = { switchVideo(currentIndex - 1) },
                                enabled = currentIndex > 0
                            ) {
                                Icon(
                                    Icons.Outlined.SkipPrevious,
                                    contentDescription = "上一个视频",
                                    tint = if (currentIndex > 0) Color.White else Color.White.copy(alpha = 0.35f)
                                )
                            }
                            Text(
                                text = "${currentIndex + 1} / ${videos.size}",
                                style = MaterialTheme.typography.labelMedium.merge(TabularNumberStyle),
                                color = Color.White.copy(alpha = 0.85f)
                            )
                            IconButton(
                                onClick = { switchVideo(currentIndex + 1) },
                                enabled = currentIndex < videos.lastIndex
                            ) {
                                Icon(
                                    Icons.Outlined.SkipNext,
                                    contentDescription = "下一个视频",
                                    tint = if (currentIndex < videos.lastIndex) Color.White else Color.White.copy(alpha = 0.35f)
                                )
                            }
                        }
                        Surface(
                            onClick = { zoomCrop = !zoomCrop },
                            color = Color.White.copy(alpha = 0.16f),
                            shape = RoundedCornerShape(8.dp)
                        ) {
                            Row(
                                verticalAlignment = Alignment.CenterVertically,
                                modifier = Modifier.padding(horizontal = 10.dp, vertical = 5.dp)
                            ) {
                                Icon(
                                    Icons.Outlined.AspectRatio,
                                    contentDescription = null,
                                    tint = Color.White,
                                    modifier = Modifier.size(16.dp)
                                )
                                Spacer(modifier = Modifier.width(4.dp))
                                Text(
                                    text = if (zoomCrop) "铺满" else "适应",
                                    style = MaterialTheme.typography.labelSmall,
                                    color = Color.White
                                )
                            }
                        }
                    }
                    }
                }
            }
        }

        if (showDlnaCastSheet) {
            DlnaCastSheet(
                driveId = driveId,
                entry = currentEntry,
                subtitlePath = selectedSubtitle?.path.orEmpty(),
                apiClient = apiClient,
                onVaultLocked = {
                    showDlnaCastSheet = false
                    exoPlayer.stop()
                    onVaultLocked()
                },
                onCastStarted = { exoPlayer.pause() },
                onFeedback = { msg -> showTransientHud(GestureHudKind.SEEK, msg) },
                onDismiss = { showDlnaCastSheet = false }
            )
        }
    }
}

private enum class GestureHudKind {
    BRIGHTNESS,
    VOLUME,
    SEEK,
    SUBTITLE
}

private data class EmbeddedTrackItem(
    val key: String,
    val group: Tracks.Group,
    val trackIndex: Int,
    val label: String,
    val selected: Boolean
)

private fun buildEmbeddedTrackLabel(rawLabel: String?, lang: String, index: Int, fallbackPrefix: String): String {
    val cleanLabel = rawLabel?.trim().orEmpty()
    val cleanLang = lang.trim()
    return when {
        cleanLabel.isNotBlank() && cleanLang.isNotBlank() -> "$cleanLabel ($cleanLang)"
        cleanLabel.isNotBlank() -> cleanLabel
        cleanLang.isNotBlank() -> "$fallbackPrefix $index ($cleanLang)"
        else -> "$fallbackPrefix $index"
    }
}

private data class LoadedVideoBundle(
    val stream: io.rockpan.app.data.model.DriveStreamUrlResponseDto,
    val subtitles: List<DriveSubtitleTrackDto>,
    val prefs: MediaPrefsDto,
    val progressSec: Double
)

private tailrec fun Context.findActivity(): Activity? = when (this) {
    is Activity -> this
    is ContextWrapper -> baseContext.findActivity()
    else -> null
}
