package io.rockpan.app.ui.components

import androidx.compose.animation.AnimatedContent
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.animation.togetherWith
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.Pause
import androidx.compose.material.icons.filled.PlayArrow
import androidx.compose.material.icons.outlined.Close
import androidx.compose.material.icons.outlined.MusicNote
import androidx.compose.material.icons.outlined.SkipNext
import androidx.compose.material.icons.outlined.Storage
import androidx.compose.material.icons.outlined.WarningAmber
import androidx.compose.material.icons.outlined.WifiTethering
import androidx.compose.material3.Badge
import androidx.compose.material3.BadgedBox
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import io.rockpan.app.data.mount.MountBarVisualModel
import io.rockpan.app.ui.screens.preview.AudioPlaybackState
import io.rockpan.app.ui.screens.preview.formatMediaDuration
import io.rockpan.app.ui.theme.TabularNumberStyle
import io.rockpan.app.ui.theme.semanticColors
import io.rockpan.app.utils.formatMiddleEllipsis

internal enum class AccessoryBarMode {
    MOUNT,
    AUDIO
}

internal data class AccessoryBarSelectionState(
    val preferredMode: AccessoryBarMode = AccessoryBarMode.AUDIO,
    val temporaryAudioDuringAlert: Boolean = false,
    val lastAlertCount: Int = 0
) {
    fun onAlertStateChanged(isAlert: Boolean, alertCount: Int): AccessoryBarSelectionState {
        val effectiveCount = if (isAlert) alertCount.coerceAtLeast(1) else 0
        return when {
            effectiveCount == 0 -> copy(
                temporaryAudioDuringAlert = false,
                lastAlertCount = 0
            )
            effectiveCount > lastAlertCount -> copy(
                preferredMode = AccessoryBarMode.MOUNT,
                temporaryAudioDuringAlert = false,
                lastAlertCount = effectiveCount
            )
            else -> copy(lastAlertCount = effectiveCount)
        }
    }

    fun switchToAudio(isAlert: Boolean): AccessoryBarSelectionState = copy(
        preferredMode = AccessoryBarMode.AUDIO,
        temporaryAudioDuringAlert = isAlert
    )

    fun switchToMount(): AccessoryBarSelectionState = copy(
        preferredMode = AccessoryBarMode.MOUNT,
        temporaryAudioDuringAlert = false
    )

    fun resolveActiveMode(hasMount: Boolean, hasAudio: Boolean, mountIsAlert: Boolean): AccessoryBarMode {
        return when {
            hasMount && hasAudio -> {
                if (mountIsAlert && !temporaryAudioDuringAlert) {
                    AccessoryBarMode.MOUNT
                } else {
                    preferredMode
                }
            }
            hasAudio -> AccessoryBarMode.AUDIO
            else -> AccessoryBarMode.MOUNT
        }
    }
}

/**
 * 统一悬浮底部配件胶囊：将挂载状态与后台音频条合二为一，
 * 同一时刻仅呈现单个轻盈胶囊，彻底杜绝双浮条 + 导航栏三层叠压。
 * 当挂载告警与音频同时存在时，允许用户点击音符按钮临时切至音频条，同时保留醒目告警角标可一键切回；
 * 告警数量新增时自动恢复告警展示。
 */
@Composable
fun UnifiedBottomAccessoryBar(
    mountModel: MountBarVisualModel?,
    audioState: AudioPlaybackState,
    showAudio: Boolean,
    onOpenLocalMount: () -> Unit,
    onDismissMount: () -> Unit,
    onExpandAudio: () -> Unit,
    onToggleAudioPlayPause: () -> Unit,
    onSkipAudioNext: () -> Unit,
    onCloseAudio: () -> Unit,
    modifier: Modifier = Modifier
) {
    val hasMount = mountModel != null
    val hasAudio = showAudio && audioState.hasActiveTrack && audioState.currentTrack != null
    if (!hasMount && !hasAudio) return

    val mountIsAlert = mountModel?.isAlert == true
    val mountAlertCount = if (mountIsAlert) mountModel!!.alertCount.coerceAtLeast(1) else 0
    var selectionState by remember {
        mutableStateOf(
            AccessoryBarSelectionState().onAlertStateChanged(mountIsAlert, mountAlertCount)
        )
    }

    LaunchedEffect(mountIsAlert, mountAlertCount) {
        selectionState = selectionState.onAlertStateChanged(mountIsAlert, mountAlertCount)
    }

    val activeMode = selectionState.resolveActiveMode(
        hasMount = hasMount,
        hasAudio = hasAudio,
        mountIsAlert = mountIsAlert
    )

    AnimatedContent(
        targetState = activeMode,
        transitionSpec = { fadeIn() togetherWith fadeOut() },
        label = "unified_bottom_accessory",
        modifier = modifier
    ) { mode ->
        when (mode) {
            AccessoryBarMode.MOUNT -> {
                val model = mountModel ?: return@AnimatedContent
                MountStatusMiniBar(
                    model = model,
                    onOpenLocalMount = onOpenLocalMount,
                    onDismiss = onDismissMount,
                    switchToAudioAction = if (hasAudio) {
                        { selectionState = selectionState.switchToAudio(isAlert = model.isAlert) }
                    } else {
                        null
                    }
                )
            }

            AccessoryBarMode.AUDIO -> {
                CompactAudioAccessoryCapsule(
                    state = audioState,
                    onExpand = onExpandAudio,
                    onTogglePlayPause = onToggleAudioPlayPause,
                    onSkipNext = onSkipAudioNext,
                    onClose = onCloseAudio,
                    switchToMountAction = if (hasMount) {
                        { selectionState = selectionState.switchToMount() }
                    } else {
                        null
                    },
                    mountHasAlert = mountIsAlert,
                    mountAlertCount = mountAlertCount
                )
            }
        }
    }
}

/**
 * 停靠于底部导航栏上方的轻盈通透挂载状态胶囊。
 */
@Composable
fun MountStatusMiniBar(
    model: MountBarVisualModel,
    onOpenLocalMount: () -> Unit,
    onDismiss: () -> Unit,
    switchToAudioAction: (() -> Unit)? = null,
    modifier: Modifier = Modifier
) {
    val semantic = MaterialTheme.semanticColors
    val containerColor = if (model.isAlert) {
        MaterialTheme.colorScheme.errorContainer
    } else {
        MaterialTheme.colorScheme.surface
    }
    val borderColor = if (model.isAlert) {
        MaterialTheme.colorScheme.error.copy(alpha = 0.28f)
    } else {
        MaterialTheme.colorScheme.outlineVariant
    }
    val titleColor = if (model.isAlert) {
        MaterialTheme.colorScheme.onErrorContainer
    } else {
        MaterialTheme.colorScheme.onSurface
    }
    val subtitleColor = if (model.isAlert) {
        MaterialTheme.colorScheme.onErrorContainer.copy(alpha = 0.84f)
    } else {
        MaterialTheme.colorScheme.onSurfaceVariant
    }
    val badgeBg = when {
        model.isAlert -> MaterialTheme.colorScheme.error.copy(alpha = 0.16f)
        model.isLanActive -> semantic.infoContainer
        else -> semantic.successContainer
    }
    val badgeTint = when {
        model.isAlert -> MaterialTheme.colorScheme.error
        model.isLanActive -> semantic.info
        else -> semantic.success
    }
    val leadingIcon = when {
        model.isAlert -> Icons.Outlined.WarningAmber
        model.isLanActive -> Icons.Outlined.WifiTethering
        else -> Icons.Outlined.Storage
    }

    Surface(
        onClick = onOpenLocalMount,
        shape = MaterialTheme.shapes.medium,
        color = containerColor,
        border = BorderStroke(1.dp, borderColor),
        shadowElevation = 2.dp,
        modifier = modifier
            .fillMaxWidth()
            .padding(horizontal = 12.dp, vertical = 4.dp)
    ) {
        Row(
            modifier = Modifier
                .fillMaxWidth()
                .padding(start = 10.dp, end = 4.dp, top = 4.dp, bottom = 4.dp),
            verticalAlignment = Alignment.CenterVertically
        ) {
            Box(
                modifier = Modifier
                    .size(34.dp)
                    .clip(RoundedCornerShape(10.dp))
                    .background(badgeBg),
                contentAlignment = Alignment.Center
            ) {
                Icon(
                    imageVector = leadingIcon,
                    contentDescription = null,
                    tint = badgeTint,
                    modifier = Modifier.size(18.dp)
                )
            }
            Spacer(modifier = Modifier.width(10.dp))
            Column(modifier = Modifier.weight(1f)) {
                Text(
                    text = model.title,
                    style = MaterialTheme.typography.titleSmall.merge(TabularNumberStyle),
                    color = titleColor,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis
                )
                Text(
                    text = model.subtitle,
                    style = MaterialTheme.typography.bodySmall.merge(TabularNumberStyle),
                    color = subtitleColor,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis
                )
            }
            if (switchToAudioAction != null) {
                IconButton(onClick = switchToAudioAction) {
                    Icon(
                        imageVector = Icons.Outlined.MusicNote,
                        contentDescription = "切换到音频播放条",
                        tint = MaterialTheme.semanticColors.audio,
                        modifier = Modifier.size(20.dp)
                    )
                }
            }
            TextButton(
                onClick = onOpenLocalMount,
                modifier = Modifier.heightIn(min = 48.dp)
            ) {
                Text(
                    text = model.actionLabel,
                    color = if (model.isAlert) MaterialTheme.colorScheme.onErrorContainer else MaterialTheme.colorScheme.primary
                )
            }
            if (!model.isAlert) {
                IconButton(onClick = onDismiss) {
                    Icon(
                        imageVector = Icons.Outlined.Close,
                        contentDescription = "暂时收起挂载状态条",
                        tint = MaterialTheme.colorScheme.onSurfaceVariant,
                        modifier = Modifier.size(18.dp)
                    )
                }
            }
        }
    }
}

@Composable
private fun CompactAudioAccessoryCapsule(
    state: AudioPlaybackState,
    onExpand: () -> Unit,
    onTogglePlayPause: () -> Unit,
    onSkipNext: () -> Unit,
    onClose: () -> Unit,
    switchToMountAction: (() -> Unit)?,
    mountHasAlert: Boolean,
    mountAlertCount: Int = 0
) {
    val track = state.currentTrack ?: return
    val semantic = MaterialTheme.semanticColors
    val progress = if (state.durationMs > 0L) {
        (state.positionMs.toFloat() / state.durationMs.toFloat()).coerceIn(0f, 1f)
    } else {
        0f
    }

    Surface(
        onClick = onExpand,
        shape = MaterialTheme.shapes.medium,
        color = MaterialTheme.colorScheme.surface,
        border = BorderStroke(1.dp, MaterialTheme.colorScheme.outlineVariant),
        shadowElevation = 2.dp,
        modifier = Modifier
            .fillMaxWidth()
            .padding(horizontal = 12.dp, vertical = 4.dp)
    ) {
        Column {
            Row(
                modifier = Modifier
                    .fillMaxWidth()
                    .padding(start = 10.dp, end = 2.dp, top = 4.dp, bottom = 2.dp),
                verticalAlignment = Alignment.CenterVertically
            ) {
                Box(
                    modifier = Modifier
                        .size(34.dp)
                        .clip(RoundedCornerShape(10.dp))
                        .background(semantic.audioContainer),
                    contentAlignment = Alignment.Center
                ) {
                    Icon(
                        imageVector = Icons.Outlined.MusicNote,
                        contentDescription = null,
                        tint = semantic.audio,
                        modifier = Modifier.size(18.dp)
                    )
                }
                Spacer(modifier = Modifier.width(10.dp))
                Column(modifier = Modifier.weight(1f)) {
                    Text(
                        text = formatMiddleEllipsis(track.name, 24),
                        style = MaterialTheme.typography.titleSmall,
                        color = MaterialTheme.colorScheme.onSurface,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis
                    )
                    Text(
                        text = state.errorMessage
                            ?: "${formatMediaDuration(state.positionMs)} / ${formatMediaDuration(state.durationMs)}",
                        style = MaterialTheme.typography.bodySmall.merge(TabularNumberStyle),
                        color = if (state.errorMessage != null) {
                            MaterialTheme.colorScheme.error
                        } else {
                            MaterialTheme.colorScheme.onSurfaceVariant
                        },
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis
                    )
                }
                if (switchToMountAction != null) {
                    IconButton(onClick = switchToMountAction) {
                        if (mountHasAlert) {
                            BadgedBox(
                                badge = {
                                    Badge(
                                        containerColor = MaterialTheme.colorScheme.error,
                                        contentColor = MaterialTheme.colorScheme.onError
                                    ) {
                                        Text(
                                            text = if (mountAlertCount > 99) "99+" else mountAlertCount.coerceAtLeast(1).toString()
                                        )
                                    }
                                }
                            ) {
                                Icon(
                                    imageVector = Icons.Outlined.WarningAmber,
                                    contentDescription = "切回挂载告警",
                                    tint = MaterialTheme.colorScheme.error,
                                    modifier = Modifier.size(20.dp)
                                )
                            }
                        } else {
                            Icon(
                                imageVector = Icons.Outlined.Storage,
                                contentDescription = "切换到本地挂载状态",
                                tint = semantic.success,
                                modifier = Modifier.size(19.dp)
                            )
                        }
                    }
                }
                if (state.isBuffering) {
                    Box(
                        modifier = Modifier.size(48.dp),
                        contentAlignment = Alignment.Center
                    ) {
                        CircularProgressIndicator(
                            strokeWidth = 2.dp,
                            modifier = Modifier.size(20.dp)
                        )
                    }
                } else {
                    IconButton(onClick = onTogglePlayPause) {
                        Icon(
                            imageVector = if (state.isPlaying) Icons.Filled.Pause else Icons.Filled.PlayArrow,
                            contentDescription = if (state.isPlaying) "暂停" else "播放",
                            tint = MaterialTheme.colorScheme.onSurface
                        )
                    }
                }
                if (state.hasNext) {
                    IconButton(onClick = onSkipNext) {
                        Icon(
                            imageVector = Icons.Outlined.SkipNext,
                            contentDescription = "下一首",
                            tint = MaterialTheme.colorScheme.onSurface
                        )
                    }
                }
                IconButton(onClick = onClose) {
                    Icon(
                        imageVector = Icons.Outlined.Close,
                        contentDescription = "停止并关闭音频条",
                        tint = MaterialTheme.colorScheme.onSurfaceVariant,
                        modifier = Modifier.size(18.dp)
                    )
                }
            }
            LinearProgressIndicator(
                progress = { progress },
                color = semantic.audio,
                trackColor = MaterialTheme.colorScheme.surfaceContainerHigh,
                modifier = Modifier
                    .fillMaxWidth()
                    .height(2.dp)
            )
        }
    }
}
