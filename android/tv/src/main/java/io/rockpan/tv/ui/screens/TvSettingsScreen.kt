package io.rockpan.tv.ui.screens

import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableFloatStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import io.rockpan.app.data.api.RockPanApiClient
import io.rockpan.app.data.cache.ThumbnailCacheManager
import io.rockpan.app.data.model.DriveEntityDto
import io.rockpan.app.data.model.MediaPrefsDto
import io.rockpan.app.ui.screens.preview.PlaybackSpeedPresets
import io.rockpan.app.ui.screens.preview.formatSpeedLabel
import io.rockpan.tv.data.TvPrefsStore
import io.rockpan.tv.friendlyTvDriverName
import io.rockpan.tv.ui.TvCardSurface
import io.rockpan.tv.ui.TvPrimaryButton
import io.rockpan.tv.ui.theme.TvOverscanPadding
import io.rockpan.tv.ui.theme.TvPalette
import kotlinx.coroutines.launch

@Composable
fun TvSettingsScreen(
    apiClient: RockPanApiClient,
    thumbnailCacheManager: ThumbnailCacheManager,
    prefsStore: TvPrefsStore,
    refreshTick: Int,
    onAddDrive: () -> Unit,
    onDrivesChanged: () -> Unit
) {
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    val appVersionName = remember(context) {
        runCatching {
            @Suppress("DEPRECATION")
            context.packageManager.getPackageInfo(context.packageName, 0).versionName
        }.getOrNull().orEmpty().ifBlank { "2.14.2" }
    }

    var drives by remember { mutableStateOf<List<DriveEntityDto>>(emptyList()) }
    var prefs by remember { mutableStateOf(MediaPrefsDto()) }
    var defaultSpeed by remember { mutableFloatStateOf(1.0f) }
    var autoOpenLastDir by remember { mutableStateOf(prefsStore.autoOpenLastDir) }
    var browserGridMode by remember { mutableStateOf(prefsStore.browserGridMode) }
    var lastWatched by remember { mutableStateOf(prefsStore.getLastWatched()) }
    var tip by remember { mutableStateOf<String?>(null) }
    var pendingRemove by remember { mutableStateOf<DriveEntityDto?>(null) }

    LaunchedEffect(apiClient, refreshTick) {
        runCatching { drives = apiClient.listDrives().drives.filter { !it.isTempShare } }
        runCatching {
            val p = apiClient.getMediaPrefs()
            prefs = p
            defaultSpeed = p.playbackRate.toFloat()
        }
        lastWatched = prefsStore.getLastWatched()
    }

    pendingRemove?.let { target ->
        AlertDialog(
            onDismissRequest = { pendingRemove = null },
            title = { Text("移除网盘账号") },
            text = { Text("确认从当前电视移除「${target.name.ifBlank { friendlyTvDriverName(target.driver) }}」吗？仅清除本机凭据，不会删除云端文件。") },
            confirmButton = {
                TextButton(onClick = {
                    pendingRemove = null
                    scope.launch {
                        runCatching { apiClient.deleteAccount(target.id) }
                            .onSuccess {
                                tip = "已移除该网盘账号"
                                onDrivesChanged()
                            }
                            .onFailure { tip = it.message ?: "移除失败" }
                    }
                }) {
                    Text("确认移除", color = TvPalette.Danger)
                }
            },
            dismissButton = {
                TextButton(onClick = { pendingRemove = null }) {
                    Text("取消")
                }
            }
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
                horizontalArrangement = Arrangement.SpaceBetween,
                verticalAlignment = Alignment.CenterVertically
            ) {
                Text(
                    text = "设置与遥控器说明",
                    color = TvPalette.TextPrimary,
                    fontSize = 26.sp,
                    fontWeight = FontWeight.Bold
                )
                TvPrimaryButton(label = "+ 添加网盘", onClick = onAddDrive)
            }
        }

        if (tip != null) {
            item { Text(tip.orEmpty(), color = TvPalette.Success, fontSize = 14.sp) }
        }

        item {
            Column(
                modifier = Modifier
                    .fillMaxWidth()
                    .background(TvPalette.Surface, RoundedCornerShape(16.dp))
                    .padding(20.dp),
                verticalArrangement = Arrangement.spacedBy(12.dp)
            ) {
                Text("客厅体验偏好", color = TvPalette.TextPrimary, fontSize = 18.sp, fontWeight = FontWeight.SemiBold)
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.SpaceBetween,
                    verticalAlignment = Alignment.CenterVertically
                ) {
                    Column(modifier = Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                        Text("开机自动定位上次观看目录", color = TvPalette.TextPrimary, fontSize = 15.sp)
                        val savedText = lastWatched?.let { "当前记录：${it.dirPath}" } ?: "当前记录：暂无记录"
                        Text(
                            text = savedText,
                            color = TvPalette.TextSecondary,
                            fontSize = 12.sp,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis
                        )
                    }
                    Row(horizontalArrangement = Arrangement.spacedBy(10.dp)) {
                        TvCardSurface(onClick = {
                            val next = !autoOpenLastDir
                            autoOpenLastDir = next
                            prefsStore.autoOpenLastDir = next
                            tip = if (next) "已开启开机自动定位上次观看目录" else "已关闭开机自动定位"
                        }) {
                            Text(
                                text = if (autoOpenLastDir) "已开启" else "已关闭",
                                color = if (autoOpenLastDir) TvPalette.FocusRing else TvPalette.TextSecondary,
                                fontSize = 14.sp,
                                modifier = Modifier.padding(horizontal = 16.dp, vertical = 9.dp)
                            )
                        }
                        if (lastWatched != null) {
                            TvCardSurface(onClick = {
                                prefsStore.clearLastWatched()
                                lastWatched = null
                                tip = "已清除上次观看目录记忆"
                            }) {
                                Text(
                                    text = "清除记忆",
                                    color = TvPalette.Danger,
                                    fontSize = 14.sp,
                                    modifier = Modifier.padding(horizontal = 14.dp, vertical = 9.dp)
                                )
                            }
                        }
                    }
                }

                Row(
                    modifier = Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.SpaceBetween,
                    verticalAlignment = Alignment.CenterVertically
                ) {
                    Text("网盘目录默认视图", color = TvPalette.TextPrimary, fontSize = 15.sp)
                    TvCardSurface(onClick = {
                        val next = !browserGridMode
                        browserGridMode = next
                        prefsStore.browserGridMode = next
                        tip = if (next) "默认视图已切换为「海报网格」" else "默认视图已切换为「列表视图」"
                    }) {
                        Text(
                            text = if (browserGridMode) "海报网格" else "列表视图",
                            color = TvPalette.FocusRing,
                            fontSize = 14.sp,
                            modifier = Modifier.padding(horizontal = 16.dp, vertical = 9.dp)
                        )
                    }
                }

                Row(
                    modifier = Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.SpaceBetween,
                    verticalAlignment = Alignment.CenterVertically
                ) {
                    Text("播完自动连播下一集", color = TvPalette.TextPrimary, fontSize = 15.sp)
                    TvCardSurface(onClick = {
                        val next = !prefs.autoPlayNext
                        scope.launch {
                            runCatching { apiClient.saveMediaPrefs(prefs.copy(autoPlayNext = next)) }
                                .onSuccess {
                                    prefs = it
                                    tip = if (it.autoPlayNext) "已开启自动连播下一集" else "已关闭自动连播"
                                }
                                .onFailure { tip = it.message ?: "保存偏好失败" }
                        }
                    }) {
                        Text(
                            text = if (prefs.autoPlayNext) "已开启" else "已关闭",
                            color = if (prefs.autoPlayNext) TvPalette.FocusRing else TvPalette.TextSecondary,
                            fontSize = 14.sp,
                            modifier = Modifier.padding(horizontal = 16.dp, vertical = 9.dp)
                        )
                    }
                }
            }
        }

        item {
            Column(
                modifier = Modifier
                    .fillMaxWidth()
                    .background(TvPalette.Surface, RoundedCornerShape(16.dp))
                    .padding(20.dp),
                verticalArrangement = Arrangement.spacedBy(12.dp)
            ) {
                Text("默认播放倍速", color = TvPalette.TextPrimary, fontSize = 18.sp, fontWeight = FontWeight.SemiBold)
                Row(horizontalArrangement = Arrangement.spacedBy(10.dp)) {
                    PlaybackSpeedPresets.forEach { preset ->
                        val active = kotlin.math.abs(preset - defaultSpeed) < 0.05f
                        TvCardSurface(onClick = {
                            defaultSpeed = preset
                            scope.launch {
                                runCatching {
                                    prefs = apiClient.saveMediaPrefs(prefs.copy(playbackRate = preset.toDouble()))
                                    tip = "默认倍速已设为 ${formatSpeedLabel(preset)}"
                                }.onFailure {
                                    tip = it.message ?: "保存倍速失败"
                                }
                            }
                        }) {
                            Text(
                                text = formatSpeedLabel(preset),
                                color = if (active) TvPalette.FocusRing else TvPalette.TextPrimary,
                                fontSize = 14.sp,
                                modifier = Modifier.padding(horizontal = 16.dp, vertical = 10.dp)
                            )
                        }
                    }
                }
            }
        }

        item {
            Column(
                modifier = Modifier
                    .fillMaxWidth()
                    .background(TvPalette.Surface, RoundedCornerShape(16.dp))
                    .padding(20.dp),
                verticalArrangement = Arrangement.spacedBy(10.dp)
            ) {
                Text("播放遥控器快捷键", color = TvPalette.TextPrimary, fontSize = 18.sp, fontWeight = FontWeight.SemiBold)
                Text("• 左 / 右方向键：短按快退 / 快进 15 秒，长按加速拖动", color = TvPalette.TextSecondary, fontSize = 14.sp)
                Text("• 确定 / OK 键：暂停 / 恢复播放", color = TvPalette.TextSecondary, fontSize = 14.sp)
                Text("• 下键 / 菜单键：呼出选集、清晰度、音轨、字幕与外部播放器面板", color = TvPalette.TextSecondary, fontSize = 14.sp)
                Text("• 返回键：优先收起面板；播放态双击返回退出防误触", color = TvPalette.TextSecondary, fontSize = 14.sp)
            }
        }

        item {
            Text("已连接网盘（${drives.size}）", color = TvPalette.TextPrimary, fontSize = 18.sp, fontWeight = FontWeight.SemiBold)
        }
        items(drives, key = { it.id }) { d ->
            TvCardSurface(
                onClick = { pendingRemove = d },
                modifier = Modifier.fillMaxWidth()
            ) {
                Row(
                    modifier = Modifier
                        .fillMaxWidth()
                        .padding(horizontal = 18.dp, vertical = 14.dp),
                    horizontalArrangement = Arrangement.SpaceBetween,
                    verticalAlignment = Alignment.CenterVertically
                ) {
                    Column {
                        Text(d.name.ifBlank { friendlyTvDriverName(d.driver) }, color = TvPalette.TextPrimary, fontSize = 16.sp)
                        Text(friendlyTvDriverName(d.driver), color = TvPalette.TextSecondary, fontSize = 12.sp)
                    }
                    Text("按确定移除", color = TvPalette.Danger, fontSize = 13.sp)
                }
            }
        }

        item {
            Row(
                modifier = Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.SpaceBetween,
                verticalAlignment = Alignment.CenterVertically
            ) {
                TvCardSurface(onClick = {
                    thumbnailCacheManager.clearAllCaches()
                    tip = "已清理本机缓存"
                }) {
                    Text(
                        text = "清理缩略图与临时缓存",
                        fontSize = 14.sp,
                        modifier = Modifier.padding(horizontal = 18.dp, vertical = 12.dp)
                    )
                }
                Text("RockPan TV v$appVersionName", color = TvPalette.TextMuted, fontSize = 13.sp)
            }
        }
    }
}
