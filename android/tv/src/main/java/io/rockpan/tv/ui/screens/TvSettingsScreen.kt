package io.rockpan.tv.ui.screens

import android.content.ActivityNotFoundException
import android.content.Intent
import android.graphics.BitmapFactory
import android.net.Uri
import android.os.Build
import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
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
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.ImageBitmap
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import io.rockpan.app.data.api.RockPanApiClient
import io.rockpan.app.data.cache.ThumbnailCacheManager
import io.rockpan.app.data.model.DriveEntityDto
import io.rockpan.app.data.model.MediaPrefsDto
import io.rockpan.app.data.model.UpdateCheckResultDto
import io.rockpan.app.ui.screens.preview.PlaybackSpeedPresets
import io.rockpan.app.ui.screens.preview.formatSpeedLabel
import io.rockpan.tv.data.TvPrefsStore
import io.rockpan.tv.friendlyTvDriverName
import io.rockpan.tv.selectTvApkDownloadChoice
import io.rockpan.tv.ui.TvCardSurface
import io.rockpan.tv.ui.TvPrimaryButton
import io.rockpan.tv.ui.components.TvPinMode
import io.rockpan.tv.ui.components.TvPinPadOverlay
import io.rockpan.tv.ui.theme.TvOverscanPadding
import io.rockpan.tv.ui.theme.TvPalette
import kotlinx.coroutines.launch

private enum class TvPinDialogAction {
    NONE,
    SETUP_NEW,
    VERIFY_TO_CHANGE,
    VERIFY_TO_DISABLE
}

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
        }.getOrNull().orEmpty().ifBlank { "2.27.0" }
    }
    val supportedAbis = remember { Build.SUPPORTED_ABIS.toList() }
    val primaryAbi = supportedAbis.firstOrNull().orEmpty().ifBlank { "arm64-v8a" }

    var drives by remember { mutableStateOf<List<DriveEntityDto>>(emptyList()) }
    var prefs by remember { mutableStateOf(MediaPrefsDto()) }
    var defaultSpeed by remember { mutableFloatStateOf(1.0f) }
    var autoOpenLastDir by remember { mutableStateOf(prefsStore.autoOpenLastDir) }
    var browserGridMode by remember { mutableStateOf(prefsStore.browserGridMode) }
    var subtitleStyle by remember(prefsStore) { mutableStateOf(prefsStore.getSubtitleStyle()) }
    var rememberTrackPerSeries by remember(prefsStore) { mutableStateOf(prefsStore.rememberTrackPerSeries) }
    var preferredAudioLang by remember(prefsStore) { mutableStateOf(prefsStore.preferredAudioLang) }
    var preferredSubtitleLang by remember(prefsStore) { mutableStateOf(prefsStore.preferredSubtitleLang) }
    var trackMemoryCount by remember(prefsStore) { mutableStateOf(prefsStore.countTrackMemories()) }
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

        // 字幕外观样式自定义 + 实时预览
        item {
            Column(
                modifier = Modifier
                    .fillMaxWidth()
                    .background(TvPalette.Surface, RoundedCornerShape(16.dp))
                    .padding(20.dp),
                verticalArrangement = Arrangement.spacedBy(12.dp)
            ) {
                Text("字幕外观样式", color = TvPalette.TextPrimary, fontSize = 18.sp, fontWeight = FontWeight.SemiBold)
                Box(
                    modifier = Modifier
                        .fillMaxWidth()
                        .background(Color.Black, RoundedCornerShape(12.dp))
                        .padding(vertical = 18.dp, horizontal = 20.dp),
                    contentAlignment = Alignment.Center
                ) {
                    val previewSp = when (subtitleStyle.size.key) {
                        "small" -> 16.sp
                        "large" -> 24.sp
                        "xlarge" -> 28.sp
                        else -> 20.sp
                    }
                    Text(
                        text = "这是一句客厅影院字幕效果预览",
                        color = Color(subtitleStyle.color.argb),
                        fontSize = previewSp,
                        fontWeight = FontWeight.Medium,
                        modifier = Modifier
                            .background(Color(subtitleStyle.background.argb), RoundedCornerShape(6.dp))
                            .padding(horizontal = 10.dp, vertical = 4.dp)
                    )
                }
                Row(horizontalArrangement = Arrangement.spacedBy(10.dp)) {
                    TvCardSurface(onClick = {
                        val next = subtitleStyle.copy(size = subtitleStyle.size.next())
                        subtitleStyle = next
                        prefsStore.saveSubtitleStyle(next)
                        tip = "字幕字号已设为：${next.size.label}"
                    }) {
                        Text("字号：${subtitleStyle.size.label}", color = TvPalette.FocusRing, fontSize = 14.sp, modifier = Modifier.padding(horizontal = 14.dp, vertical = 9.dp))
                    }
                    TvCardSurface(onClick = {
                        val next = subtitleStyle.copy(edge = subtitleStyle.edge.next())
                        subtitleStyle = next
                        prefsStore.saveSubtitleStyle(next)
                        tip = "字幕描边已设为：${next.edge.label}"
                    }) {
                        Text("描边：${subtitleStyle.edge.label}", color = TvPalette.FocusRing, fontSize = 14.sp, modifier = Modifier.padding(horizontal = 14.dp, vertical = 9.dp))
                    }
                    TvCardSurface(onClick = {
                        val next = subtitleStyle.copy(color = subtitleStyle.color.next())
                        subtitleStyle = next
                        prefsStore.saveSubtitleStyle(next)
                        tip = "字幕颜色已设为：${next.color.label}"
                    }) {
                        Text("颜色：${subtitleStyle.color.label}", color = TvPalette.FocusRing, fontSize = 14.sp, modifier = Modifier.padding(horizontal = 14.dp, vertical = 9.dp))
                    }
                    TvCardSurface(onClick = {
                        val next = subtitleStyle.copy(background = subtitleStyle.background.next())
                        subtitleStyle = next
                        prefsStore.saveSubtitleStyle(next)
                        tip = "字幕底色已设为：${next.background.label}"
                    }) {
                        Text("底色：${subtitleStyle.background.label}", color = TvPalette.FocusRing, fontSize = 14.sp, modifier = Modifier.padding(horizontal = 14.dp, vertical = 9.dp))
                    }
                    TvCardSurface(onClick = {
                        subtitleStyle = prefsStore.resetSubtitleStyle()
                        tip = "已恢复默认字幕样式"
                    }) {
                        Text("恢复默认", color = TvPalette.TextSecondary, fontSize = 14.sp, modifier = Modifier.padding(horizontal = 14.dp, vertical = 9.dp))
                    }
                }
            }
        }

        // 音轨与字幕智能记忆
        item {
            Column(
                modifier = Modifier
                    .fillMaxWidth()
                    .background(TvPalette.Surface, RoundedCornerShape(16.dp))
                    .padding(20.dp),
                verticalArrangement = Arrangement.spacedBy(12.dp)
            ) {
                Text("音轨与字幕智能记忆", color = TvPalette.TextPrimary, fontSize = 18.sp, fontWeight = FontWeight.SemiBold)
                Text(
                    text = "按剧集目录自动记住你上次选择的音轨、字幕与时间轴偏移（加密目录绝不记录）。",
                    color = TvPalette.TextSecondary,
                    fontSize = 12.sp
                )
                Row(horizontalArrangement = Arrangement.spacedBy(10.dp)) {
                    TvCardSurface(onClick = {
                        val next = !rememberTrackPerSeries
                        rememberTrackPerSeries = next
                        prefsStore.rememberTrackPerSeries = next
                        tip = if (next) "已开启按剧集自动记忆音轨与字幕" else "已关闭按剧集记忆（仅使用全局默认偏好）"
                    }) {
                        Text(
                            text = "按目录记忆：${if (rememberTrackPerSeries) "开" else "关"}",
                            color = if (rememberTrackPerSeries) TvPalette.FocusRing else TvPalette.TextSecondary,
                            fontSize = 14.sp,
                            modifier = Modifier.padding(horizontal = 14.dp, vertical = 9.dp)
                        )
                    }
                    TvCardSurface(onClick = {
                        val next = preferredAudioLang.next()
                        preferredAudioLang = next
                        prefsStore.preferredAudioLang = next
                        tip = "默认优先音轨已设为：${next.label}"
                    }) {
                        Text(
                            text = "优先音轨：${preferredAudioLang.label}",
                            color = TvPalette.FocusRing,
                            fontSize = 14.sp,
                            modifier = Modifier.padding(horizontal = 14.dp, vertical = 9.dp)
                        )
                    }
                    TvCardSurface(onClick = {
                        val next = preferredSubtitleLang.next()
                        preferredSubtitleLang = next
                        prefsStore.preferredSubtitleLang = next
                        scope.launch {
                            runCatching { apiClient.saveMediaPrefs(prefs.copy(subtitleLang = next.key)) }
                                .onSuccess { prefs = it }
                        }
                        tip = "默认优先字幕已设为：${next.label}"
                    }) {
                        Text(
                            text = "优先字幕：${preferredSubtitleLang.label}",
                            color = TvPalette.FocusRing,
                            fontSize = 14.sp,
                            modifier = Modifier.padding(horizontal = 14.dp, vertical = 9.dp)
                        )
                    }
                    TvCardSurface(onClick = {
                        prefsStore.clearTrackMemory()
                        trackMemoryCount = 0
                        tip = "已清除全部音轨与字幕目录记忆"
                    }) {
                        Text(
                            text = "清除记忆 ($trackMemoryCount)",
                            color = if (trackMemoryCount > 0) TvPalette.Danger else TvPalette.TextSecondary,
                            fontSize = 14.sp,
                            modifier = Modifier.padding(horizontal = 14.dp, vertical = 9.dp)
                        )
                    }
                }
            }
        }

        // 客厅数字 PIN 锁
        item {
            Column(
                modifier = Modifier
                    .fillMaxWidth()
                    .background(TvPalette.Surface, RoundedCornerShape(16.dp))
                    .padding(20.dp),
                verticalArrangement = Arrangement.spacedBy(12.dp)
            ) {
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.SpaceBetween,
                    verticalAlignment = Alignment.CenterVertically
                ) {
                    Column(verticalArrangement = Arrangement.spacedBy(2.dp)) {
                        Text("客厅数字 PIN 锁（防误操作）", color = TvPalette.TextPrimary, fontSize = 18.sp, fontWeight = FontWeight.SemiBold)
                        Text(
                            text = if (pinEnabled) "已启用 4～6 位数字 PIN 锁（本机仅保存加盐哈希摘要）" else "未启用，所有家庭成员可直接进入设置与管理网盘",
                            color = TvPalette.TextSecondary,
                            fontSize = 12.sp
                        )
                    }
                    if (!pinEnabled) {
                        TvPrimaryButton(
                            label = "设置 PIN 锁",
                            onClick = { pinAction = TvPinDialogAction.SETUP_NEW }
                        )
                    }
                }

                if (pinEnabled) {
                    Row(horizontalArrangement = Arrangement.spacedBy(10.dp)) {
                        TvCardSurface(onClick = {
                            val next = !pinProtectLaunch
                            pinProtectLaunch = next
                            prefsStore.pinProtectLaunch = next
                            tip = if (next) "已开启启动时验证 PIN" else "已关闭启动时验证 PIN"
                        }) {
                            Text(
                                text = "启动验证：${if (pinProtectLaunch) "开" else "关"}",
                                color = if (pinProtectLaunch) TvPalette.FocusRing else TvPalette.TextSecondary,
                                fontSize = 14.sp,
                                modifier = Modifier.padding(horizontal = 14.dp, vertical = 9.dp)
                            )
                        }
                        TvCardSurface(onClick = {
                            val next = !pinProtectSettings
                            pinProtectSettings = next
                            prefsStore.pinProtectSettings = next
                            tip = if (next) "已开启设置与网盘管理 PIN 保护" else "已关闭设置页 PIN 保护"
                        }) {
                            Text(
                                text = "设置保护：${if (pinProtectSettings) "开" else "关"}",
                                color = if (pinProtectSettings) TvPalette.FocusRing else TvPalette.TextSecondary,
                                fontSize = 14.sp,
                                modifier = Modifier.padding(horizontal = 14.dp, vertical = 9.dp)
                            )
                        }
                        TvCardSurface(onClick = { pinAction = TvPinDialogAction.VERIFY_TO_CHANGE }) {
                            Text("修改 PIN", color = TvPalette.TextPrimary, fontSize = 14.sp, modifier = Modifier.padding(horizontal = 14.dp, vertical = 9.dp))
                        }
                        TvCardSurface(onClick = { pinAction = TvPinDialogAction.VERIFY_TO_DISABLE }) {
                            Text("关闭 PIN", color = TvPalette.Danger, fontSize = 14.sp, modifier = Modifier.padding(horizontal = 14.dp, vertical = 9.dp))
                        }
                        TvCardSurface(onClick = onRequestLockNow) {
                            Text("立即锁定", color = TvPalette.Warning, fontSize = 14.sp, modifier = Modifier.padding(horizontal = 14.dp, vertical = 9.dp))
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

        // 版本与更新提醒（含 ABI 匹配扫码下载）
        item {
            Column(
                modifier = Modifier
                    .fillMaxWidth()
                    .background(TvPalette.Surface, RoundedCornerShape(16.dp))
                    .padding(20.dp),
                verticalArrangement = Arrangement.spacedBy(12.dp)
            ) {
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.SpaceBetween,
                    verticalAlignment = Alignment.CenterVertically
                ) {
                    Column(verticalArrangement = Arrangement.spacedBy(2.dp)) {
                        Text("版本与更新提醒", color = TvPalette.TextPrimary, fontSize = 18.sp, fontWeight = FontWeight.SemiBold)
                        Text(
                            text = "当前版本：v$appVersionName · 设备架构：$primaryAbi",
                            color = TvPalette.TextSecondary,
                            fontSize = 12.sp
                        )
                    }
                    Row(horizontalArrangement = Arrangement.spacedBy(10.dp)) {
                        TvCardSurface(onClick = {
                            val next = !autoCheckUpdates
                            autoCheckUpdates = next
                            prefsStore.autoCheckUpdates = next
                            tip = if (next) "已开启开机自动检测新版本" else "已关闭开机自动检测（仅手动检查）"
                        }) {
                            Text(
                                text = "开机检测：${if (autoCheckUpdates) "开" else "关"}",
                                color = if (autoCheckUpdates) TvPalette.FocusRing else TvPalette.TextSecondary,
                                fontSize = 14.sp,
                                modifier = Modifier.padding(horizontal = 14.dp, vertical = 9.dp)
                            )
                        }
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
                                .padding(16.dp),
                            horizontalArrangement = Arrangement.spacedBy(18.dp),
                            verticalAlignment = Alignment.CenterVertically
                        ) {
                            updateQrBitmap?.let { qr ->
                                Image(
                                    bitmap = qr,
                                    contentDescription = "扫码下载新版安装包",
                                    modifier = Modifier
                                        .size(132.dp)
                                        .background(Color.White, RoundedCornerShape(10.dp))
                                        .padding(6.dp)
                                )
                            }
                            Column(
                                modifier = Modifier.weight(1f),
                                verticalArrangement = Arrangement.spacedBy(6.dp)
                            ) {
                                Text(
                                    text = "发现新版本 ${res.latestVersion}（推荐 ${choice.abiLabel}）",
                                    color = TvPalette.FocusRing,
                                    fontSize = 16.sp,
                                    fontWeight = FontWeight.SemiBold
                                )
                                if (res.releaseNotes.isNotBlank()) {
                                    Text(
                                        text = res.releaseNotes,
                                        color = TvPalette.TextSecondary,
                                        fontSize = 12.sp,
                                        maxLines = 5,
                                        overflow = TextOverflow.Ellipsis
                                    )
                                }
                                Row(horizontalArrangement = Arrangement.spacedBy(10.dp)) {
                                    if (choice.url.isNotBlank()) {
                                        TvCardSurface(onClick = {
                                            try {
                                                context.startActivity(Intent(Intent.ACTION_VIEW, Uri.parse(choice.url)))
                                            } catch (_: ActivityNotFoundException) {
                                                tip = "当前电视未安装浏览器，请使用手机扫描左侧二维码下载"
                                            }
                                        }) {
                                            Text(
                                                text = if (choice.isDirectApk) "浏览器下载 APK" else "打开发布页",
                                                color = TvPalette.FocusRing,
                                                fontSize = 13.sp,
                                                modifier = Modifier.padding(horizontal = 14.dp, vertical = 8.dp)
                                            )
                                        }
                                    }
                                    TvCardSurface(onClick = {
                                        prefsStore.dismissedUpdateVersion = res.latestVersion
                                        onUpdateDismissed()
                                        tip = "已忽略 ${res.latestVersion} 首页横幅提醒"
                                    }) {
                                        Text(
                                            text = "忽略此版本",
                                            color = TvPalette.TextSecondary,
                                            fontSize = 13.sp,
                                            modifier = Modifier.padding(horizontal = 14.dp, vertical = 8.dp)
                                        )
                                    }
                                }
                            }
                        }
                    } else {
                        Text(
                            text = res.message.ifBlank { "当前已是最新版本" },
                            color = TvPalette.TextSecondary,
                            fontSize = 13.sp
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
                verticalArrangement = Arrangement.spacedBy(10.dp)
            ) {
                Text("播放遥控器快捷键", color = TvPalette.TextPrimary, fontSize = 18.sp, fontWeight = FontWeight.SemiBold)
                Text("• 左 / 右方向键：短按快退 / 快进 15 秒，长按加速拖动", color = TvPalette.TextSecondary, fontSize = 14.sp)
                Text("• 确定 / OK 键：暂停 / 恢复播放", color = TvPalette.TextSecondary, fontSize = 14.sp)
                Text("• 上键：查看当前画质、音轨与字幕状态", color = TvPalette.TextSecondary, fontSize = 14.sp)
                Text("• 下键 / 菜单键：呼出选集、清晰度、音轨、字幕样式与时间轴偏移面板", color = TvPalette.TextSecondary, fontSize = 14.sp)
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
