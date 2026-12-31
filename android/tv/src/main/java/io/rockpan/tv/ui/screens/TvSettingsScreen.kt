package io.rockpan.tv.ui.screens

import android.content.ActivityNotFoundException
import android.content.Intent
import android.graphics.BitmapFactory
import android.net.Uri
import android.os.Build
import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.outlined.Add
import androidx.compose.material.icons.outlined.CleaningServices
import androidx.compose.material.icons.outlined.Cloud
import androidx.compose.material.icons.outlined.Folder
import androidx.compose.material.icons.outlined.Lock
import androidx.compose.material.icons.outlined.Refresh
import androidx.compose.material.icons.outlined.Subtitles
import androidx.compose.material.icons.outlined.Tune
import androidx.compose.material.icons.outlined.VideoLibrary
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Icon
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableFloatStateOf
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.ImageBitmap
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import io.rockpan.app.data.api.RockPanApiClient
import io.rockpan.app.data.cache.ThumbnailCacheManager
import io.rockpan.app.data.model.DriveEntityDto
import io.rockpan.app.data.model.MediaLibraryResponseDto
import io.rockpan.app.data.model.MediaPrefsDto
import io.rockpan.app.data.model.UpdateCheckResultDto
import io.rockpan.app.ui.screens.preview.PlaybackSpeedPresets
import io.rockpan.app.ui.screens.preview.formatSpeedLabel
import io.rockpan.tv.data.TvPrefsStore
import io.rockpan.tv.formatTvLibraryScanTime
import io.rockpan.tv.friendlyTvDriverName
import io.rockpan.tv.selectTvApkDownloadChoice
import io.rockpan.tv.ui.TvFilterChip
import io.rockpan.tv.ui.TvGlassButton
import io.rockpan.tv.ui.TvListRowSurface
import io.rockpan.tv.ui.TvPrimaryButton
import io.rockpan.tv.ui.components.TvPinMode
import io.rockpan.tv.ui.components.TvPinPadOverlay
import io.rockpan.tv.ui.theme.TvPalette
import io.rockpan.tv.ui.theme.TvTopBarContentPadding
import io.rockpan.tv.ui.theme.TvTypography
import kotlinx.coroutines.launch
import kotlin.math.abs

private enum class TvPinDialogAction {
    NONE,
    SETUP_NEW,
    VERIFY_TO_CHANGE,
    VERIFY_TO_DISABLE
}

private enum class TvSettingsCategory(val label: String, val icon: ImageVector) {
    PLAYBACK("客厅体验与连播", Icons.Outlined.Tune),
    SUBTITLE_AUDIO("字幕与音轨默认", Icons.Outlined.Subtitles),
    LIBRARY_CACHE("影视库与缓存", Icons.Outlined.VideoLibrary),
    SECURITY_PIN("安全与 PIN 锁", Icons.Outlined.Lock),
    DRIVES_UPDATE("网盘与更新", Icons.Outlined.Cloud)
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
fun TvSettingsScreen(
    apiClient: RockPanApiClient,
    thumbnailCacheManager: ThumbnailCacheManager,
    prefsStore: TvPrefsStore,
    refreshTick: Int,
    onAddDrive: () -> Unit,
    onDrivesChanged: () -> Unit,
    onRequestLockNow: () -> Unit = {},
    onUpdateDismissed: () -> Unit = {}
) {
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    val appVersionName = remember(context) {
        runCatching {
            @Suppress("DEPRECATION")
            context.packageManager.getPackageInfo(context.packageName, 0).versionName
        }.getOrNull().orEmpty().ifBlank { "2.31.0" }
    }
    val supportedAbis = remember { Build.SUPPORTED_ABIS.toList() }
    val primaryAbi = supportedAbis.firstOrNull().orEmpty().ifBlank { "arm64-v8a" }

    var activeCategory by remember { mutableStateOf(TvSettingsCategory.PLAYBACK) }
    var drives by remember { mutableStateOf<List<DriveEntityDto>>(emptyList()) }
    var librarySummary by remember { mutableStateOf(MediaLibraryResponseDto()) }
    var scanningLibrary by remember { mutableStateOf(false) }

    var prefs by remember { mutableStateOf(MediaPrefsDto()) }
    var defaultSpeed by remember { mutableFloatStateOf(1.0f) }
    var autoOpenLastDir by remember { mutableStateOf(prefsStore.autoOpenLastDir) }
    var browserGridMode by remember { mutableStateOf(prefsStore.browserGridMode) }
    var subtitleStyle by remember(prefsStore) { mutableStateOf(prefsStore.getSubtitleStyle()) }
    var rememberTrackPerSeries by remember(prefsStore) { mutableStateOf(prefsStore.rememberTrackPerSeries) }
    var preferredAudioLang by remember(prefsStore) { mutableStateOf(prefsStore.preferredAudioLang) }
    var preferredSubtitleLang by remember(prefsStore) { mutableStateOf(prefsStore.preferredSubtitleLang) }
    var trackMemoryCount by remember(prefsStore) { mutableIntStateOf(prefsStore.countTrackMemories()) }
    var lastWatched by remember { mutableStateOf(prefsStore.getLastWatched()) }

    var pinEnabled by remember(prefsStore) { mutableStateOf(prefsStore.isPinEnabled()) }
    var pinProtectLaunch by remember(prefsStore) { mutableStateOf(prefsStore.pinProtectLaunch) }
    var pinProtectSettings by remember(prefsStore) { mutableStateOf(prefsStore.pinProtectSettings) }
    var pinAction by remember { mutableStateOf(TvPinDialogAction.NONE) }

    var autoCheckUpdates by remember(prefsStore) { mutableStateOf(prefsStore.autoCheckUpdates) }
    var checkingUpdate by remember { mutableStateOf(false) }
    var updateResult by remember { mutableStateOf<UpdateCheckResultDto?>(null) }
    var updateQrBitmap by remember { mutableStateOf<ImageBitmap?>(null) }

    var tip by remember { mutableStateOf<String?>(null) }
    var pendingRemove by remember { mutableStateOf<DriveEntityDto?>(null) }

    LaunchedEffect(apiClient, refreshTick) {
        runCatching { drives = apiClient.listDrives().drives.filter { !it.isTempShare } }
        runCatching { librarySummary = apiClient.getMediaLibrary() }
        runCatching {
            val p = apiClient.getMediaPrefs()
            prefs = p
            defaultSpeed = p.playbackRate.toFloat()
        }
        lastWatched = prefsStore.getLastWatched()
        pinEnabled = prefsStore.isPinEnabled()
        trackMemoryCount = prefsStore.countTrackMemories()
    }

    fun runUpdateCheck() {
        if (checkingUpdate) return
        checkingUpdate = true
        updateQrBitmap = null
        scope.launch {
            runCatching { apiClient.checkForUpdates() }
                .onSuccess { res ->
                    updateResult = res
                    tip = res.message.ifBlank { "已完成版本检测" }
                    if (res.hasUpdate) {
                        val choice = selectTvApkDownloadChoice(
                            supportedAbis = supportedAbis,
                            arm64Url = res.androidTvArm64Url,
                            armeabiUrl = res.androidTvArmeabiUrl,
                            releaseUrl = res.releaseUrl
                        )
                        if (choice.url.isNotBlank() && choice.url.toByteArray(Charsets.UTF_8).size <= 512) {
                            runCatching { apiClient.fetchQrPngBytes(choice.url) }
                                .onSuccess { bytes ->
                                    updateQrBitmap = BitmapFactory.decodeByteArray(bytes, 0, bytes.size)?.asImageBitmap()
                                }
                        }
                    }
                }
                .onFailure {
                    tip = it.message ?: "检查更新失败"
                }
            checkingUpdate = false
        }
    }

    if (pinAction != TvPinDialogAction.NONE) {
        val (mode, title, subtitle) = when (pinAction) {
            TvPinDialogAction.SETUP_NEW -> Triple(
                TvPinMode.SETUP,
                "设置客厅数字 PIN 锁",
                "请输入 4～6 位数字，防止家庭共享时误删账号或改动设置"
            )

            TvPinDialogAction.VERIFY_TO_CHANGE -> Triple(
                TvPinMode.VERIFY_FOR_ACTION,
                "验证当前 PIN 码",
                "验证通过后即可设置新的 4～6 位 PIN 码"
            )

            TvPinDialogAction.VERIFY_TO_DISABLE -> Triple(
                TvPinMode.VERIFY_FOR_ACTION,
                "验证当前 PIN 码以关闭锁",
                "验证通过后将清除本机数字 PIN 锁"
            )

            TvPinDialogAction.NONE -> Triple(TvPinMode.UNLOCK, "", "")
        }
        TvPinPadOverlay(
            mode = mode,
            title = title,
            subtitle = subtitle,
            dismissible = true,
            onVerify = { prefsStore.verifyPin(it) },
            onUnlocked = {
                when (pinAction) {
                    TvPinDialogAction.VERIFY_TO_CHANGE -> pinAction = TvPinDialogAction.SETUP_NEW
                    TvPinDialogAction.VERIFY_TO_DISABLE -> {
                        prefsStore.clearPin()
                        pinEnabled = false
                        pinAction = TvPinDialogAction.NONE
                        tip = "已关闭客厅数字 PIN 锁"
                    }

                    else -> pinAction = TvPinDialogAction.NONE
                }
            },
            onPinConfirmed = { newPin ->
                val ok = prefsStore.setPin(newPin)
                pinEnabled = prefsStore.isPinEnabled()
                pinAction = TvPinDialogAction.NONE
                tip = if (ok) "已启用客厅数字 PIN 锁（仅保存加盐摘要，零明文）" else "设置 PIN 失败"
            },
            onCancel = { pinAction = TvPinDialogAction.NONE }
        )
        return
    }

    pendingRemove?.let { target ->
        AlertDialog(
            onDismissRequest = { pendingRemove = null },
            containerColor = TvPalette.SurfaceOverlay,
            titleContentColor = TvPalette.TextPrimary,
            textContentColor = TvPalette.TextSecondary,
            title = { Text("移除网盘账号", style = TvTypography.SectionTitle) },
            text = {
                Text(
                    text = "确认从当前电视移除「${target.name.ifBlank { friendlyTvDriverName(target.driver) }}」吗？仅清除本机凭据，不会删除云端文件。",
                    style = TvTypography.Body
                )
            },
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
                    Text("确认移除", color = TvPalette.Danger, style = TvTypography.BodyMedium)
                }
            },
            dismissButton = {
                TextButton(onClick = { pendingRemove = null }) {
                    Text("取消", color = TvPalette.TextSecondary, style = TvTypography.BodyMedium)
                }
            }
        )
    }

    // 客厅双栏设置页：左侧分类栏 + 右侧详情区
    Row(
        modifier = Modifier
            .fillMaxSize()
            .padding(TvTopBarContentPadding),
        horizontalArrangement = Arrangement.spacedBy(28.dp)
    ) {
        // 左侧分类栏
        Column(
            modifier = Modifier
                .width(268.dp)
                .fillMaxHeight(),
            verticalArrangement = Arrangement.spacedBy(10.dp)
        ) {
            Text(
                text = "设置",
                color = TvPalette.TextPrimary,
                style = TvTypography.ScreenTitle,
                modifier = Modifier.padding(horizontal = 6.dp, vertical = 2.dp)
            )
            TvSettingsCategory.entries.forEach { category ->
                val selected = activeCategory == category
                TvListRowSurface(
                    onClick = { activeCategory = category },
                    selected = selected,
                    modifier = Modifier.fillMaxWidth()
                ) {
                    Row(
                        modifier = Modifier
                            .fillMaxWidth()
                            .padding(horizontal = 16.dp, vertical = 14.dp),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(12.dp)
                    ) {
                        Icon(
                            imageVector = category.icon,
                            contentDescription = null,
                            tint = if (selected) TvPalette.FocusRing else TvPalette.TextSecondary,
                            modifier = Modifier.size(22.dp)
                        )
                        Text(
                            text = category.label,
                            color = if (selected) TvPalette.FocusRing else TvPalette.TextPrimary,
                            style = TvTypography.BodyMedium,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis
                        )
                    }
                }
            }
            Spacer(modifier = Modifier.weight(1f))
            Text(
                text = "RockPan TV v$appVersionName\n$primaryAbi",
                color = TvPalette.TextMuted,
                style = TvTypography.NumericSmall,
                modifier = Modifier.padding(horizontal = 8.dp)
            )
        }

        // 右侧详情区（左右键在分类与右侧控件间顺滑流转）
        LazyColumn(
            modifier = Modifier
                .weight(1f)
                .fillMaxHeight(),
            contentPadding = PaddingValues(bottom = 28.dp),
            verticalArrangement = Arrangement.spacedBy(16.dp)
        ) {
            if (tip != null) {
                item(key = "settings_tip") {
                    Box(
                        modifier = Modifier
                            .fillMaxWidth()
                            .background(TvPalette.SurfaceGlass, RoundedCornerShape(12.dp))
                            .border(1.dp, TvPalette.Success.copy(alpha = 0.45f), RoundedCornerShape(12.dp))
                            .padding(horizontal = 16.dp, vertical = 10.dp)
                    ) {
                        Text(tip.orEmpty(), color = TvPalette.Success, style = TvTypography.LabelMedium)
                    }
                }
            }

            when (activeCategory) {
                TvSettingsCategory.PLAYBACK -> {
                    item {
                        SettingsSectionCard(title = "客厅浏览与连播") {
                            SettingsToggleRow(
                                title = "开机自动定位上次观看目录",
                                subtitle = lastWatched?.let { "当前记录：${it.dirPath}" } ?: "当前记录：暂无记录",
                                valueLabel = if (autoOpenLastDir) "已开启" else "已关闭",
                                active = autoOpenLastDir,
                                onClick = {
                                    val next = !autoOpenLastDir
                                    autoOpenLastDir = next
                                    prefsStore.autoOpenLastDir = next
                                    tip = if (next) "已开启开机自动定位上次观看目录" else "已关闭开机自动定位"
                                },
                                extraAction = if (lastWatched != null) {
                                    {
                                        TvGlassButton(
                                            label = "清除记忆",
                                            dangerContent = true,
                                            onClick = {
                                                prefsStore.clearLastWatched()
                                                lastWatched = null
                                                tip = "已清除上次观看目录记忆"
                                            }
                                        )
                                    }
                                } else null
                            )

                            SettingsToggleRow(
                                title = "网盘目录默认视图",
                                subtitle = "切换进入网盘目录时的默认浏览布局",
                                valueLabel = if (browserGridMode) "海报网格" else "列表视图",
                                active = true,
                                onClick = {
                                    val next = !browserGridMode
                                    browserGridMode = next
                                    prefsStore.browserGridMode = next
                                    tip = if (next) "默认视图已切换为「海报网格」" else "默认视图已切换为「列表视图」"
                                }
                            )

                            SettingsToggleRow(
                                title = "播完自动连播下一集",
                                subtitle = "剧集播放结束后 5 秒自动续播同目录或同季下一集",
                                valueLabel = if (prefs.autoPlayNext) "已开启" else "已关闭",
                                active = prefs.autoPlayNext,
                                onClick = {
                                    val next = !prefs.autoPlayNext
                                    scope.launch {
                                        runCatching { apiClient.saveMediaPrefs(prefs.copy(autoPlayNext = next)) }
                                            .onSuccess {
                                                prefs = it
                                                tip = if (it.autoPlayNext) "已开启自动连播下一集" else "已关闭自动连播"
                                            }
                                            .onFailure { tip = it.message ?: "保存偏好失败" }
                                    }
                                }
                            )
                        }
                    }

                    item {
                        SettingsSectionCard(title = "默认播放倍速") {
                            FlowRow(
                                horizontalArrangement = Arrangement.spacedBy(10.dp),
                                verticalArrangement = Arrangement.spacedBy(10.dp)
                            ) {
                                PlaybackSpeedPresets.forEach { preset ->
                                    val active = abs(preset - defaultSpeed) < 0.05f
                                    TvFilterChip(
                                        label = formatSpeedLabel(preset),
                                        selected = active,
                                        onClick = {
                                            defaultSpeed = preset
                                            scope.launch {
                                                runCatching {
                                                    prefs = apiClient.saveMediaPrefs(prefs.copy(playbackRate = preset.toDouble()))
                                                    tip = "默认倍速已设为 ${formatSpeedLabel(preset)}"
                                                }.onFailure {
                                                    tip = it.message ?: "保存倍速失败"
                                                }
                                            }
                                        }
                                    )
                                }
                            }
                        }
                    }

                    item {
                        SettingsSectionCard(title = "播放遥控器快捷键") {
                            Text("• 左 / 右方向键：短按快退 / 快进 15 秒，长按加速拖动并呼出轻态进度条", color = TvPalette.TextSecondary, style = TvTypography.Body)
                            Text("• 确定 / OK 键：暂停 / 恢复播放（暂停时保留轻态标题与进度）", color = TvPalette.TextSecondary, style = TvTypography.Body)
                            Text("• 上键：顶部显示当前画质、音轨与字幕状态胶囊", color = TvPalette.TextSecondary, style = TvTypography.Body)
                            Text("• 下键 / 菜单键：展开选集、清晰度、音轨、字幕样式与时间轴偏移面板", color = TvPalette.TextSecondary, style = TvTypography.Body)
                            Text("• 返回键：优先收起面板；播放态双击返回退出防误触", color = TvPalette.TextSecondary, style = TvTypography.Body)
                        }
                    }
                }

                TvSettingsCategory.SUBTITLE_AUDIO -> {
                    item {
                        SettingsSectionCard(title = "字幕外观实时预览") {
                            Box(
                                modifier = Modifier
                                    .fillMaxWidth()
                                    .background(TvPalette.Scrim, RoundedCornerShape(14.dp))
                                    .border(1.dp, TvPalette.Border, RoundedCornerShape(14.dp))
                                    .padding(vertical = 22.dp, horizontal = 20.dp),
                                contentAlignment = Alignment.Center
                            ) {
                                val previewStyle = when (subtitleStyle.size.key) {
                                    "small" -> TvTypography.SubtitlePreviewSmall
                                    "large" -> TvTypography.SubtitlePreviewLarge
                                    "xlarge" -> TvTypography.SubtitlePreviewXLarge
                                    else -> TvTypography.SubtitlePreviewMedium
                                }
                                Text(
                                    text = "这是一句客厅影院字幕效果预览",
                                    color = Color(subtitleStyle.color.argb),
                                    style = previewStyle,
                                    modifier = Modifier
                                        .background(Color(subtitleStyle.background.argb), RoundedCornerShape(8.dp))
                                        .padding(horizontal = 12.dp, vertical = 5.dp)
                                )
                            }

                            FlowRow(
                                horizontalArrangement = Arrangement.spacedBy(10.dp),
                                verticalArrangement = Arrangement.spacedBy(10.dp)
                            ) {
                                TvFilterChip(
                                    label = "字号：${subtitleStyle.size.label}",
                                    selected = true,
                                    onClick = {
                                        val next = subtitleStyle.copy(size = subtitleStyle.size.next())
                                        subtitleStyle = next
                                        prefsStore.saveSubtitleStyle(next)
                                        tip = "字幕字号已设为：${next.size.label}"
                                    }
                                )
                                TvFilterChip(
                                    label = "描边：${subtitleStyle.edge.label}",
                                    selected = true,
                                    onClick = {
                                        val next = subtitleStyle.copy(edge = subtitleStyle.edge.next())
                                        subtitleStyle = next
                                        prefsStore.saveSubtitleStyle(next)
                                        tip = "字幕描边已设为：${next.edge.label}"
                                    }
                                )
                                TvFilterChip(
                                    label = "颜色：${subtitleStyle.color.label}",
                                    selected = true,
                                    onClick = {
                                        val next = subtitleStyle.copy(color = subtitleStyle.color.next())
                                        subtitleStyle = next
                                        prefsStore.saveSubtitleStyle(next)
                                        tip = "字幕颜色已设为：${next.color.label}"
                                    }
                                )
                                TvFilterChip(
                                    label = "底色：${subtitleStyle.background.label}",
                                    selected = true,
                                    onClick = {
                                        val next = subtitleStyle.copy(background = subtitleStyle.background.next())
                                        subtitleStyle = next
                                        prefsStore.saveSubtitleStyle(next)
                                        tip = "字幕底色已设为：${next.background.label}"
                                    }
                                )
                                TvGlassButton(
                                    label = "恢复默认",
                                    onClick = {
                                        subtitleStyle = prefsStore.resetSubtitleStyle()
                                        tip = "已恢复默认字幕样式"
                                    }
                                )
                            }
                        }
                    }

                    item {
                        SettingsSectionCard(title = "音轨与字幕默认偏好") {
                            Text(
                                text = "按剧集目录自动记住你上次选择的音轨、字幕与时间轴偏移（加密目录绝不记录）。",
                                color = TvPalette.TextSecondary,
                                style = TvTypography.Label
                            )
                            SettingsToggleRow(
                                title = "按目录记忆音轨与字幕",
                                subtitle = "切到同剧下一集时自动延用上次音轨、字幕与偏移量",
                                valueLabel = if (rememberTrackPerSeries) "已开启" else "已关闭",
                                active = rememberTrackPerSeries,
                                onClick = {
                                    val next = !rememberTrackPerSeries
                                    rememberTrackPerSeries = next
                                    prefsStore.rememberTrackPerSeries = next
                                    tip = if (next) "已开启按目录记忆音轨与字幕" else "已关闭按目录记忆（仅使用全局默认偏好）"
                                }
                            )
                            SettingsToggleRow(
                                title = "默认优先音轨语言",
                                subtitle = "打开新影片时优先匹配的音频轨道",
                                valueLabel = preferredAudioLang.label,
                                active = true,
                                onClick = {
                                    val next = preferredAudioLang.next()
                                    preferredAudioLang = next
                                    prefsStore.preferredAudioLang = next
                                    tip = "默认优先音轨已设为：${next.label}"
                                }
                            )
                            SettingsToggleRow(
                                title = "默认优先字幕语言",
                                subtitle = "优先挂载外挂或内封字幕轨道",
                                valueLabel = preferredSubtitleLang.label,
                                active = true,
                                onClick = {
                                    val next = preferredSubtitleLang.next()
                                    preferredSubtitleLang = next
                                    prefsStore.preferredSubtitleLang = next
                                    scope.launch {
                                        runCatching { apiClient.saveMediaPrefs(prefs.copy(subtitleLang = next.key)) }
                                            .onSuccess { prefs = it }
                                    }
                                    tip = "默认优先字幕已设为：${next.label}"
                                }
                            )
                            Row(
                                modifier = Modifier.fillMaxWidth(),
                                horizontalArrangement = Arrangement.End
                            ) {
                                TvGlassButton(
                                    label = "清除目录轨道记忆 ($trackMemoryCount)",
                                    dangerContent = trackMemoryCount > 0,
                                    onClick = {
                                        prefsStore.clearTrackMemory()
                                        trackMemoryCount = 0
                                        tip = "已清除全部音轨与字幕目录记忆"
                                    }
                                )
                            }
                        }
                    }
                }

                TvSettingsCategory.LIBRARY_CACHE -> {
                    item {
                        val nowUnix = remember(librarySummary.scannedAt) { System.currentTimeMillis() / 1000L }
                        SettingsSectionCard(title = "影视库索引与扫描") {
                            Row(
                                modifier = Modifier.fillMaxWidth(),
                                horizontalArrangement = Arrangement.SpaceBetween,
                                verticalAlignment = Alignment.CenterVertically
                            ) {
                                Column(modifier = Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(4.dp)) {
                                    Text(
                                        text = "${librarySummary.totalSeries} 部剧集 · ${librarySummary.totalMovies} 部电影 · ${librarySummary.totalEpisodes} 集",
                                        color = TvPalette.TextPrimary,
                                        style = TvTypography.Numeric
                                    )
                                    Text(
                                        text = "已接入 ${librarySummary.sources.size} 个目录 · ${formatTvLibraryScanTime(librarySummary.scannedAt, nowUnix)}",
                                        color = TvPalette.TextSecondary,
                                        style = TvTypography.Label
                                    )
                                }
                                TvPrimaryButton(
                                    label = if (scanningLibrary) "正在扫描…" else "立即扫描刷新",
                                    icon = Icons.Outlined.Refresh,
                                    onClick = {
                                        if (scanningLibrary) return@TvPrimaryButton
                                        scanningLibrary = true
                                        scope.launch {
                                            runCatching { apiClient.scanMediaLibrary() }
                                                .onSuccess {
                                                    librarySummary = it
                                                    tip = "扫描完成：${it.totalSeries} 部剧集 · ${it.totalMovies} 部电影"
                                                    onDrivesChanged()
                                                }
                                                .onFailure { tip = it.message ?: "扫描失败" }
                                            scanningLibrary = false
                                        }
                                    }
                                )
                            }

                            if (librarySummary.sources.isNotEmpty()) {
                                Spacer(modifier = Modifier.height(4.dp))
                                Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                                    librarySummary.sources.forEach { src ->
                                        Row(
                                            modifier = Modifier
                                                .fillMaxWidth()
                                                .background(TvPalette.SurfaceRaised, RoundedCornerShape(12.dp))
                                                .padding(horizontal = 14.dp, vertical = 12.dp),
                                            verticalAlignment = Alignment.CenterVertically,
                                            horizontalArrangement = Arrangement.spacedBy(12.dp)
                                        ) {
                                            Icon(Icons.Outlined.Folder, contentDescription = null, tint = TvPalette.Warning, modifier = Modifier.size(22.dp))
                                            Column(modifier = Modifier.weight(1f)) {
                                                Text(src.name.ifBlank { src.path }, color = TvPalette.TextPrimary, style = TvTypography.BodyMedium, maxLines = 1, overflow = TextOverflow.Ellipsis)
                                                Text("${src.driveLabel} · ${src.path}", color = TvPalette.TextSecondary, style = TvTypography.Label, maxLines = 1, overflow = TextOverflow.Ellipsis)
                                            }
                                            TvGlassButton(
                                                label = "移除",
                                                dangerContent = true,
                                                onClick = {
                                                    scope.launch {
                                                        runCatching { apiClient.deleteMediaLibrarySource(src.id) }
                                                            .onSuccess {
                                                                librarySummary = runCatching { apiClient.getMediaLibrary() }.getOrDefault(librarySummary)
                                                                tip = "已从影视库移除「${src.name}」"
                                                                onDrivesChanged()
                                                            }
                                                            .onFailure { tip = it.message ?: "移除失败" }
                                                    }
                                                }
                                            )
                                        }
                                    }
                                }
                            }
                        }
                    }

                    item {
                        SettingsSectionCard(title = "本机海报与缩略图缓存") {
                            Row(
                                modifier = Modifier.fillMaxWidth(),
                                horizontalArrangement = Arrangement.SpaceBetween,
                                verticalAlignment = Alignment.CenterVertically
                            ) {
                                Column(modifier = Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(4.dp)) {
                                    Text("清理缩略图与临时缓存", color = TvPalette.TextPrimary, style = TvTypography.BodyMedium)
                                    Text("清除本机已缓存的封面海报与剧照，不会影响云端文件与观看进度", color = TvPalette.TextSecondary, style = TvTypography.Label)
                                }
                                TvGlassButton(
                                    label = "立即清理",
                                    icon = Icons.Outlined.CleaningServices,
                                    onClick = {
                                        thumbnailCacheManager.clearAllCaches()
                                        tip = "已清理本机缩略图与临时缓存"
                                    }
                                )
                            }
                        }
                    }
                }

                TvSettingsCategory.SECURITY_PIN -> {
                    item {
                        SettingsSectionCard(title = "客厅数字 PIN 锁") {
                            Row(
                                modifier = Modifier.fillMaxWidth(),
                                horizontalArrangement = Arrangement.SpaceBetween,
                                verticalAlignment = Alignment.CenterVertically
                            ) {
                                Column(modifier = Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(4.dp)) {
                                    Text(
                                        text = if (pinEnabled) "PIN 锁保护已开启" else "尚未开启数字 PIN 锁",
                                        color = TvPalette.TextPrimary,
                                        style = TvTypography.CardTitle
                                    )
                                    Text(
                                        text = if (pinEnabled) {
                                            "本机仅保存随机盐与 1000 轮 SHA-256 摘要，绝不存储明文 PIN"
                                        } else {
                                            "开启后可保护启动进入与设置/网盘管理，防止客厅共享时误操作"
                                        },
                                        color = TvPalette.TextSecondary,
                                        style = TvTypography.Label
                                    )
                                }
                                if (!pinEnabled) {
                                    TvPrimaryButton(
                                        label = "设置 PIN 锁",
                                        icon = Icons.Outlined.Lock,
                                        onClick = { pinAction = TvPinDialogAction.SETUP_NEW }
                                    )
                                }
                            }

                            if (pinEnabled) {
                                SettingsToggleRow(
                                    title = "启动应用时验证 PIN",
                                    subtitle = "每次打开 RockPan TV 需先输入数字 PIN 码",
                                    valueLabel = if (pinProtectLaunch) "已开启" else "已关闭",
                                    active = pinProtectLaunch,
                                    onClick = {
                                        val next = !pinProtectLaunch
                                        pinProtectLaunch = next
                                        prefsStore.pinProtectLaunch = next
                                        tip = if (next) "已开启启动时验证 PIN" else "已关闭启动时验证 PIN"
                                    }
                                )
                                SettingsToggleRow(
                                    title = "设置与网盘管理 PIN 保护",
                                    subtitle = "进入设置页或添加网盘前需验证 PIN 码",
                                    valueLabel = if (pinProtectSettings) "已开启" else "已关闭",
                                    active = pinProtectSettings,
                                    onClick = {
                                        val next = !pinProtectSettings
                                        pinProtectSettings = next
                                        prefsStore.pinProtectSettings = next
                                        tip = if (next) "已开启设置与网盘管理 PIN 保护" else "已关闭设置页 PIN 保护"
                                    }
                                )
                                FlowRow(
                                    horizontalArrangement = Arrangement.spacedBy(12.dp),
                                    verticalArrangement = Arrangement.spacedBy(10.dp)
                                ) {
                                    TvGlassButton(label = "修改 PIN", onClick = { pinAction = TvPinDialogAction.VERIFY_TO_CHANGE })
                                    TvGlassButton(label = "立即锁定", accentContent = true, onClick = onRequestLockNow)
                                    TvGlassButton(label = "关闭 PIN 锁", dangerContent = true, onClick = { pinAction = TvPinDialogAction.VERIFY_TO_DISABLE })
                                }
                            }
                        }
                    }

                    item {
                        SettingsSectionCard(title = "客厅隐私安全边界") {
                            Text(
                                text = "RockPan TV 会自动彻底隐藏全盘透明加密盘与局部加密目录，且严禁将任何加密内容写入继续观看、影视库索引、轨道记忆或搜索历史。",
                                color = TvPalette.TextSecondary,
                                style = TvTypography.Body
                            )
                        }
                    }
                }

                TvSettingsCategory.DRIVES_UPDATE -> {
                    item {
                        SettingsSectionCard(title = "版本与更新提醒") {
                            Row(
                                modifier = Modifier.fillMaxWidth(),
                                horizontalArrangement = Arrangement.SpaceBetween,
                                verticalAlignment = Alignment.CenterVertically
                            ) {
                                Column(modifier = Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(4.dp)) {
                                    Text(
                                        text = "当前版本 v$appVersionName · 架构 $primaryAbi",
                                        color = TvPalette.TextPrimary,
                                        style = TvTypography.Numeric
                                    )
                                    Text(
                                        text = "自动匹配当前电视 CPU 架构的 TV 安装包并提供扫码下载",
                                        color = TvPalette.TextSecondary,
                                        style = TvTypography.Label
                                    )
                                }
                                Row(horizontalArrangement = Arrangement.spacedBy(10.dp)) {
                                    TvFilterChip(
                                        label = "开机检测：${if (autoCheckUpdates) "开" else "关"}",
                                        selected = autoCheckUpdates,
                                        onClick = {
                                            val next = !autoCheckUpdates
                                            autoCheckUpdates = next
                                            prefsStore.autoCheckUpdates = next
                                            tip = if (next) "已开启开机自动检测新版本" else "已关闭开机自动检测（仅手动检查）"
                                        }
                                    )
                                    TvPrimaryButton(
                                        label = if (checkingUpdate) "检查中…" else "检查新版本",
                                        onClick = { runUpdateCheck() }
                                    )
                                }
                            }

                            val res = updateResult
                            if (res != null) {
                                if (res.hasUpdate) {
                                    val choice = selectTvApkDownloadChoice(
                                        supportedAbis = supportedAbis,
                                        arm64Url = res.androidTvArm64Url,
                                        armeabiUrl = res.androidTvArmeabiUrl,
                                        releaseUrl = res.releaseUrl
                                    )
                                    Row(
                                        modifier = Modifier
                                            .fillMaxWidth()
                                            .background(TvPalette.Background, RoundedCornerShape(14.dp))
                                            .border(1.dp, TvPalette.Border, RoundedCornerShape(14.dp))
                                            .padding(18.dp),
                                        horizontalArrangement = Arrangement.spacedBy(20.dp),
                                        verticalAlignment = Alignment.CenterVertically
                                    ) {
                                        updateQrBitmap?.let { qr ->
                                            Image(
                                                bitmap = qr,
                                                contentDescription = "扫码下载新版安装包",
                                                modifier = Modifier
                                                    .size(136.dp)
                                                    .background(TvPalette.White, RoundedCornerShape(10.dp))
                                                    .padding(6.dp)
                                            )
                                        }
                                        Column(
                                            modifier = Modifier.weight(1f),
                                            verticalArrangement = Arrangement.spacedBy(8.dp)
                                        ) {
                                            Text(
                                                text = "发现新版本 ${res.latestVersion}（推荐 ${choice.abiLabel}）",
                                                color = TvPalette.FocusRing,
                                                style = TvTypography.CardTitle
                                            )
                                            if (res.releaseNotes.isNotBlank()) {
                                                Text(
                                                    text = res.releaseNotes,
                                                    color = TvPalette.TextSecondary,
                                                    style = TvTypography.Label,
                                                    maxLines = 4,
                                                    overflow = TextOverflow.Ellipsis
                                                )
                                            }
                                            FlowRow(
                                                horizontalArrangement = Arrangement.spacedBy(10.dp),
                                                verticalArrangement = Arrangement.spacedBy(8.dp)
                                            ) {
                                                if (choice.url.isNotBlank()) {
                                                    TvGlassButton(
                                                        label = if (choice.isDirectApk) "浏览器下载 APK" else "打开发布页",
                                                        accentContent = true,
                                                        onClick = {
                                                            try {
                                                                context.startActivity(Intent(Intent.ACTION_VIEW, Uri.parse(choice.url)))
                                                            } catch (_: ActivityNotFoundException) {
                                                                tip = "当前电视未安装浏览器，请使用手机扫描左侧二维码下载"
                                                            }
                                                        }
                                                    )
                                                }
                                                TvGlassButton(
                                                    label = "忽略此版本",
                                                    onClick = {
                                                        prefsStore.dismissedUpdateVersion = res.latestVersion
                                                        onUpdateDismissed()
                                                        tip = "已忽略 ${res.latestVersion} 更新横幅提醒"
                                                    }
                                                )
                                            }
                                        }
                                    }
                                } else {
                                    Text(
                                        text = res.message.ifBlank { "当前已是最新版本" },
                                        color = TvPalette.TextSecondary,
                                        style = TvTypography.Label
                                    )
                                }
                            }
                        }
                    }

                    item {
                        SettingsSectionCard(title = "已连接网盘（${drives.size}）") {
                            Row(
                                modifier = Modifier.fillMaxWidth(),
                                horizontalArrangement = Arrangement.SpaceBetween,
                                verticalAlignment = Alignment.CenterVertically
                            ) {
                                Text(
                                    text = "选择下方账号按确定可从当前电视移除（不影响云端文件）",
                                    color = TvPalette.TextSecondary,
                                    style = TvTypography.Label,
                                    modifier = Modifier.weight(1f)
                                )
                                TvPrimaryButton(label = "添加网盘", icon = Icons.Outlined.Add, onClick = onAddDrive)
                            }
                            if (drives.isEmpty()) {
                                Text("暂未连接任何网盘", color = TvPalette.TextMuted, style = TvTypography.Body)
                            }
                        }
                    }

                    items(drives, key = { it.id }) { d ->
                        TvListRowSurface(
                            onClick = { pendingRemove = d },
                            modifier = Modifier.fillMaxWidth()
                        ) {
                            Row(
                                modifier = Modifier
                                    .fillMaxWidth()
                                    .padding(horizontal = 20.dp, vertical = 15.dp),
                                horizontalArrangement = Arrangement.SpaceBetween,
                                verticalAlignment = Alignment.CenterVertically
                            ) {
                                Column(verticalArrangement = Arrangement.spacedBy(2.dp)) {
                                    Text(
                                        text = d.name.ifBlank { friendlyTvDriverName(d.driver) },
                                        color = TvPalette.TextPrimary,
                                        style = TvTypography.CardTitle
                                    )
                                    Text(
                                        text = friendlyTvDriverName(d.driver),
                                        color = TvPalette.TextSecondary,
                                        style = TvTypography.Label
                                    )
                                }
                                Text("按确定移除", color = TvPalette.Danger, style = TvTypography.LabelMedium)
                            }
                        }
                    }
                }
            }
        }
    }
}

@Composable
private fun SettingsSectionCard(
    title: String,
    content: @Composable () -> Unit
) {
    Column(
        modifier = Modifier
            .fillMaxWidth()
            .background(TvPalette.Surface.copy(alpha = 0.85f), RoundedCornerShape(18.dp))
            .border(1.dp, TvPalette.Border.copy(alpha = 0.55f), RoundedCornerShape(18.dp))
            .padding(22.dp),
        verticalArrangement = Arrangement.spacedBy(14.dp)
    ) {
        Text(text = title, color = TvPalette.TextPrimary, style = TvTypography.SectionTitle)
        content()
    }
}

@Composable
private fun SettingsToggleRow(
    title: String,
    subtitle: String,
    valueLabel: String,
    active: Boolean,
    onClick: () -> Unit,
    extraAction: (@Composable () -> Unit)? = null
) {
    Row(
        modifier = Modifier.fillMaxWidth(),
        horizontalArrangement = Arrangement.SpaceBetween,
        verticalAlignment = Alignment.CenterVertically
    ) {
        Column(
            modifier = Modifier
                .weight(1f)
                .padding(end = 16.dp),
            verticalArrangement = Arrangement.spacedBy(3.dp)
        ) {
            Text(text = title, color = TvPalette.TextPrimary, style = TvTypography.BodyMedium)
            Text(
                text = subtitle,
                color = TvPalette.TextSecondary,
                style = TvTypography.Label,
                maxLines = 2,
                overflow = TextOverflow.Ellipsis
            )
        }
        Row(
            horizontalArrangement = Arrangement.spacedBy(10.dp),
            verticalAlignment = Alignment.CenterVertically
        ) {
            TvFilterChip(
                label = valueLabel,
                selected = active,
                onClick = onClick
            )
            extraAction?.invoke()
        }
    }
}
