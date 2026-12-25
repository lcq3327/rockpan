package io.rockpan.app.ui.screens.preview

import android.content.ComponentName
import android.content.Context
import android.net.Uri
import androidx.core.content.ContextCompat
import androidx.media3.common.MediaItem
import androidx.media3.common.MediaMetadata
import androidx.media3.common.PlaybackException
import androidx.media3.common.Player
import androidx.media3.session.MediaController
import androidx.media3.session.SessionToken
import com.google.common.util.concurrent.ListenableFuture
import io.rockpan.app.data.api.RockPanApiClient
import io.rockpan.app.data.model.DriveFileEntryDto
import io.rockpan.app.data.transfer.AndroidFileBridge
import io.rockpan.app.service.RockPanMediaPlaybackService
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Job
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.isActive
import kotlinx.coroutines.launch
import kotlinx.coroutines.suspendCancellableCoroutine
import java.util.concurrent.ConcurrentHashMap
import kotlin.coroutines.resume
import kotlin.coroutines.resumeWithException

data class AudioPlaybackState(
    val driveId: String = "",
    val queue: List<DriveFileEntryDto> = emptyList(),
    val currentIndex: Int = -1,
    val currentStreamUrl: String = "",
    val isPlaying: Boolean = false,
    val isBuffering: Boolean = false,
    val positionMs: Long = 0L,
    val durationMs: Long = 0L,
    val playbackSpeed: Float = 1.0f,
    val isSheetExpanded: Boolean = false,
    val errorMessage: String? = null
) {
    val currentTrack: DriveFileEntryDto?
        get() = queue.getOrNull(currentIndex)

    val hasActiveTrack: Boolean
        get() = currentTrack != null

    val hasPrevious: Boolean
        get() = currentIndex > 0

    val hasNext: Boolean
        get() = currentIndex >= 0 && currentIndex < queue.lastIndex
}

/**
 * 绑定 RockPanMediaPlaybackService 的应用级音频播放控制器。
 * 支持后台播放、迷你播放条、队列切换与保险箱锁定时即时停播清理。
 */
class AudioPlayerController(
    private val context: Context,
    private val apiClient: RockPanApiClient,
    private val scope: CoroutineScope,
    private val onVaultLocked: () -> Unit
) {
    private val appContext = context.applicationContext
    private val _state = MutableStateFlow(AudioPlaybackState())
    val state: StateFlow<AudioPlaybackState> = _state.asStateFlow()

    private var controllerFuture: ListenableFuture<MediaController>? = null
    private var controller: MediaController? = null
    private var progressJob: Job? = null
    private var resolveJob: Job? = null
    private val resolvedUrlCache = ConcurrentHashMap<String, String>()

    private val playerListener = object : Player.Listener {
        override fun onIsPlayingChanged(isPlaying: Boolean) {
            _state.update { it.copy(isPlaying = isPlaying) }
            if (isPlaying) {
                startProgressLoop()
            }
        }

        override fun onPlaybackStateChanged(playbackState: Int) {
            val buffering = playbackState == Player.STATE_BUFFERING
            _state.update { st ->
                st.copy(
                    isBuffering = buffering,
                    durationMs = controller?.duration?.takeIf { it > 0L } ?: st.durationMs
                )
            }
            if (playbackState == Player.STATE_ENDED) {
                if (_state.value.hasNext) {
                    skipNext()
                } else {
                    _state.update { it.copy(isPlaying = false, positionMs = it.durationMs) }
                }
            }
        }

        override fun onPlayerError(error: PlaybackException) {
            _state.update {
                it.copy(
                    isBuffering = false,
                    isPlaying = false,
                    errorMessage = error.localizedMessage ?: "音频播放失败"
                )
            }
        }
    }

    fun playQueue(
        driveId: String,
        tracks: List<DriveFileEntryDto>,
        startIndex: Int
    ) {
        if (tracks.isEmpty()) return
        val safeIndex = startIndex.coerceIn(0, tracks.lastIndex)
        resolvedUrlCache.clear()
        _state.update {
            it.copy(
                driveId = driveId,
                queue = tracks,
                currentIndex = safeIndex,
                currentStreamUrl = "",
                isBuffering = true,
                positionMs = 0L,
                durationMs = 0L,
                errorMessage = null
            )
        }
        startTrackAt(safeIndex)
    }

    fun playQueueItem(index: Int) {
        val st = _state.value
        if (index !in st.queue.indices) return
        _state.update {
            it.copy(
                currentIndex = index,
                isBuffering = true,
                positionMs = 0L,
                durationMs = 0L,
                errorMessage = null
            )
        }
        startTrackAt(index)
    }

    fun togglePlayPause() {
        val ctrl = controller ?: return
        if (ctrl.isPlaying) {
            ctrl.pause()
        } else {
            ctrl.play()
        }
    }

    fun seekTo(positionMs: Long) {
        val safePos = positionMs.coerceAtLeast(0L)
        controller?.seekTo(safePos)
        _state.update { it.copy(positionMs = safePos) }
    }

    fun skipNext() {
        val st = _state.value
        if (st.hasNext) {
            playQueueItem(st.currentIndex + 1)
        }
    }

    fun skipPrevious() {
        val st = _state.value
        if (st.positionMs > 4_000L) {
            seekTo(0L)
        } else if (st.hasPrevious) {
            playQueueItem(st.currentIndex - 1)
        }
    }

    fun setSpeed(rate: Float) {
        val clamped = clampPlaybackSpeed(rate)
        controller?.setPlaybackSpeed(clamped)
        _state.update { it.copy(playbackSpeed = clamped) }
    }

    fun cycleSpeed() {
        setSpeed(nextPlaybackSpeed(_state.value.playbackSpeed))
    }

    fun setSheetExpanded(expanded: Boolean) {
        _state.update { it.copy(isSheetExpanded = expanded) }
    }

    fun stopAndClear() {
        resolveJob?.cancel()
        progressJob?.cancel()
        resolvedUrlCache.clear()
        controller?.run {
            stop()
            clearMediaItems()
        }
        _state.value = AudioPlaybackState(playbackSpeed = _state.value.playbackSpeed)
    }

    fun release() {
        resolveJob?.cancel()
        progressJob?.cancel()
        controller?.removeListener(playerListener)
        controllerFuture?.let { MediaController.releaseFuture(it) }
        controllerFuture = null
        controller = null
    }

    private fun startTrackAt(index: Int) {
        resolveJob?.cancel()
        resolveJob = scope.launch {
            val snapshot = _state.value
            val driveId = snapshot.driveId
            val track = snapshot.queue.getOrNull(index) ?: return@launch
            try {
                val streamUrl = resolveStreamUrl(driveId, track.path)
                if (!AndroidFileBridge.isLoopbackHttpUrl(streamUrl)) {
                    throw IllegalArgumentException("已拦截非本机音频播放地址")
                }
                val ctrl = ensureController()
                val mediaItem = MediaItem.Builder()
                    .setMediaId("${driveId}:${track.path}")
                    .setUri(Uri.parse(streamUrl))
                    .setMediaMetadata(
                        MediaMetadata.Builder()
                            .setTitle(track.name)
                            .setArtist("RockPan 云端音频")
                            .build()
                    )
                    .build()

                ctrl.setMediaItem(mediaItem)
                ctrl.setPlaybackSpeed(_state.value.playbackSpeed)
                ctrl.prepare()
                ctrl.play()

                _state.update {
                    it.copy(
                        currentStreamUrl = streamUrl,
                        isBuffering = false,
                        errorMessage = null
                    )
                }
                startProgressLoop()

                // 预解析下一首的签名回环地址，减少切歌等待
                val nextTrack = snapshot.queue.getOrNull(index + 1)
                if (nextTrack != null) {
                    launch {
                        runCatching { resolveStreamUrl(driveId, nextTrack.path) }
                    }
                }
            } catch (err: io.rockpan.app.data.api.RockPanApiException) {
                if (err.isVaultLocked) {
                    stopAndClear()
                    onVaultLocked()
                    return@launch
                }
                _state.update {
                    it.copy(
                        isBuffering = false,
                        isPlaying = false,
                        errorMessage = err.message
                    )
                }
            } catch (err: Exception) {
                _state.update {
                    it.copy(
                        isBuffering = false,
                        isPlaying = false,
                        errorMessage = err.message ?: "无法加载音频流"
                    )
                }
            }
        }
    }

    private suspend fun resolveStreamUrl(driveId: String, relPath: String): String {
        val key = "$driveId:$relPath"
        resolvedUrlCache[key]?.let { return it }
        val resp = apiClient.getDriveStreamUrl(driveId, relPath)
        val url = resp.streamUrl.trim()
        if (url.isEmpty()) {
            throw IllegalStateException("核心未返回有效音频流地址")
        }
        resolvedUrlCache[key] = url
        return url
    }

    private suspend fun ensureController(): MediaController {
        controller?.let { return it }
        val token = SessionToken(
            appContext,
            ComponentName(appContext, RockPanMediaPlaybackService::class.java)
        )
        val future = controllerFuture ?: MediaController.Builder(appContext, token)
            .buildAsync()
            .also { controllerFuture = it }
        val ctrl = future.await(appContext)
        controller = ctrl
        ctrl.removeListener(playerListener)
        ctrl.addListener(playerListener)
        return ctrl
    }

    private fun startProgressLoop() {
        if (progressJob?.isActive == true) return
        progressJob = scope.launch {
            while (isActive) {
                val ctrl = controller
                if (ctrl != null) {
                    val pos = ctrl.currentPosition.coerceAtLeast(0L)
                    val dur = ctrl.duration.takeIf { it > 0L } ?: _state.value.durationMs
                    _state.update {
                        it.copy(
                            positionMs = pos,
                            durationMs = dur,
                            isPlaying = ctrl.isPlaying
                        )
                    }
                    if (!ctrl.isPlaying && ctrl.playbackState != Player.STATE_BUFFERING) {
                        break
                    }
                } else {
                    break
                }
                delay(500L)
            }
        }
    }
}

private suspend fun <T> ListenableFuture<T>.await(context: Context): T =
    suspendCancellableCoroutine { cont ->
        addListener(
            {
                try {
                    cont.resume(get())
                } catch (err: Throwable) {
                    cont.resumeWithException(err.cause ?: err)
                }
            },
            ContextCompat.getMainExecutor(context)
        )
        cont.invokeOnCancellation {
            cancel(false)
        }
    }
