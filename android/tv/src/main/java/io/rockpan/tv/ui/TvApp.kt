package io.rockpan.tv.ui

import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.focusGroup
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.outlined.Cloud
import androidx.compose.material.icons.outlined.Search
import androidx.compose.material.icons.outlined.Settings
import androidx.compose.material.icons.outlined.SystemUpdateAlt
import androidx.compose.material.icons.outlined.VideoLibrary
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.Icon
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.saveable.rememberSaveableStateHolder
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.ExperimentalComposeUiApi
import androidx.compose.ui.Modifier
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusProperties
import androidx.compose.ui.focus.onFocusChanged
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.Shape
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.input.PasswordVisualTransformation
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import androidx.compose.ui.zIndex
import androidx.tv.material3.Border
import androidx.tv.material3.Button
import androidx.tv.material3.ButtonDefaults
import androidx.tv.material3.ClickableSurfaceDefaults
import androidx.tv.material3.ExperimentalTvMaterial3Api
import androidx.tv.material3.Glow
import androidx.tv.material3.Surface as TvSurface
import io.rockpan.app.data.api.RockPanApiClient
import io.rockpan.app.data.cache.ThumbnailCacheManager
import io.rockpan.app.data.model.DriveFileEntryDto
import io.rockpan.app.ui.screens.files.parentRelPath
import io.rockpan.tv.data.TvPrefsStore
import io.rockpan.tv.isWholeDriveEncrypted
import io.rockpan.tv.resolveAutoResumeTarget
import io.rockpan.tv.shouldShowTvUpdateNotice
import io.rockpan.tv.ui.components.TvPinMode
import io.rockpan.tv.ui.components.TvPinPadOverlay
import io.rockpan.tv.ui.screens.TvAddDriveScreen
import io.rockpan.tv.ui.screens.TvDrivesScreen
import io.rockpan.tv.ui.screens.TvMediaLibraryScreen
import io.rockpan.tv.ui.screens.TvSearchScreen
import io.rockpan.tv.ui.screens.TvSettingsScreen
import io.rockpan.tv.ui.screens.TvVideoPlayerScreen
import io.rockpan.tv.ui.theme.TvPalette
import io.rockpan.tv.ui.theme.TvTypography
import kotlinx.coroutines.launch

sealed interface TvBootState {
    data object Booting : TvBootState
    data class Error(val message: String) : TvBootState
    data class VaultLocked(val apiClient: RockPanApiClient) : TvBootState
    data class Ready(val apiClient: RockPanApiClient) : TvBootState
}

/** 融合首页与影视库后的 4 项悬浮顶部胶囊导航。 */
enum class TvNavTab(val label: String, val icon: ImageVector) {
    LIBRARY("影视库", Icons.Outlined.VideoLibrary),
    DRIVES("网盘", Icons.Outlined.Cloud),
    SEARCH("搜索", Icons.Outlined.Search),
    SETTINGS("设置", Icons.Outlined.Settings)
}

data class TvPlayerPayload(
    val driveId: String,
    val videos: List<DriveFileEntryDto>,
    val initialIndex: Int,
    val posterByPath: Map<String, String> = emptyMap()
)

@Composable
fun TvApp(
    bootState: TvBootState,
    thumbnailCacheManager: ThumbnailCacheManager,
    onRetryBoot: () -> Unit,
    onVaultUnlocked: () -> Unit
) {
    Box(
        modifier = Modifier
            .fillMaxSize()
            .background(TvPalette.Background)
    ) {
        when (bootState) {
            TvBootState.Booting -> {
                Column(
                    modifier = Modifier.align(Alignment.Center),
                    horizontalAlignment = Alignment.CenterHorizontally,
                    verticalArrangement = Arrangement.spacedBy(16.dp)
                ) {
                    CircularProgressIndicator(color = TvPalette.FocusRing)
                    Text(
                        text = "正在启动 RockPan TV 内核…",
                        color = TvPalette.TextPrimary,
                        style = TvTypography.SectionTitle
                    )
                }
            }

            is TvBootState.Error -> {
                Column(
                    modifier = Modifier
                        .align(Alignment.Center)
                        .padding(48.dp),
                    horizontalAlignment = Alignment.CenterHorizontally,
                    verticalArrangement = Arrangement.spacedBy(16.dp)
                ) {
                    Text(
                        text = "内核启动失败",
                        color = TvPalette.Danger,
                        style = TvTypography.ScreenTitle
                    )
                    Text(
                        text = bootState.message,
                        color = TvPalette.TextSecondary,
                        style = TvTypography.Body
                    )
                    TvPrimaryButton(label = "重新启动", onClick = onRetryBoot)
                }
            }

            is TvBootState.VaultLocked -> {
                TvVaultUnlockScreen(
                    apiClient = bootState.apiClient,
                    onUnlocked = onVaultUnlocked
                )
            }

            is TvBootState.Ready -> {
                TvReadyShell(
                    apiClient = bootState.apiClient,
                    thumbnailCacheManager = thumbnailCacheManager
                )
            }
        }
    }
}

@Composable
private fun TvVaultUnlockScreen(
    apiClient: RockPanApiClient,
    onUnlocked: () -> Unit
) {
    val scope = rememberCoroutineScope()
    var password by remember { mutableStateOf("") }
    var busy by remember { mutableStateOf(false) }
    var errMsg by remember { mutableStateOf<String?>(null) }

    Box(modifier = Modifier.fillMaxSize(), contentAlignment = Alignment.Center) {
        Column(
            modifier = Modifier
                .width(480.dp)
                .background(TvPalette.SurfaceOverlay, RoundedCornerShape(22.dp))
                .border(1.dp, TvPalette.BorderSubtle, RoundedCornerShape(22.dp))
                .padding(32.dp),
            verticalArrangement = Arrangement.spacedBy(16.dp)
        ) {
            Text(
                text = "解锁 RockPan TV 保险箱",
                color = TvPalette.TextPrimary,
                style = TvTypography.ScreenTitle
            )
            Text(
                text = "检测到该设备已启用主密码，请输入主密码以继续观看。",
                color = TvPalette.TextSecondary,
                style = TvTypography.Body
            )
            OutlinedTextField(
                value = password,
                onValueChange = { password = it },
                singleLine = true,
                visualTransformation = PasswordVisualTransformation(),
                label = { Text("主密码", style = TvTypography.Label) },
                modifier = Modifier.fillMaxWidth()
            )
            if (errMsg != null) {
                Text(text = errMsg.orEmpty(), color = TvPalette.Danger, style = TvTypography.LabelMedium)
            }
            TvPrimaryButton(
                label = if (busy) "正在解锁…" else "解锁进入",
                onClick = {
                    if (busy || password.isBlank()) return@TvPrimaryButton
                    busy = true
                    errMsg = null
                    scope.launch {
                        runCatching { apiClient.unlockVault(password) }
                            .onSuccess { st ->
                                if (st.unlocked && !st.locked) onUnlocked()
                                else errMsg = "主密码不正确，请重试"
                            }
                            .onFailure { errMsg = it.message ?: "解锁失败" }
                        busy = false
                    }
                }
            )
        }
    }
}

@OptIn(ExperimentalComposeUiApi::class)
@Composable
private fun TvReadyShell(
    apiClient: RockPanApiClient,
    thumbnailCacheManager: ThumbnailCacheManager
) {
    val context = LocalContext.current
    val prefsStore = remember(context) { TvPrefsStore(context.applicationContext) }
    val stateHolder = rememberSaveableStateHolder()
    var activeTab by remember { mutableStateOf(TvNavTab.LIBRARY) }
    var showAddDrive by remember { mutableStateOf(false) }
    var drivesRefreshTick by remember { mutableIntStateOf(0) }
    var restoreFocusTick by remember { mutableIntStateOf(0) }
    var targetDriveId by remember { mutableStateOf<String?>(null) }
    var targetDrivePath by remember { mutableStateOf("/") }
    var highlightVideoPath by remember { mutableStateOf<String?>(null) }
    var autoResumedBanner by remember { mutableStateOf(false) }
    var didAutoResumeLaunch by remember { mutableStateOf(false) }
    var playerPayload by remember { mutableStateOf<TvPlayerPayload?>(null) }
    var hideTopNav by remember { mutableStateOf(false) }
    var launchPinUnlocked by remember(prefsStore) {
        mutableStateOf(!(prefsStore.isPinEnabled() && prefsStore.pinProtectLaunch))
    }
    var settingsPinUnlocked by remember(prefsStore) {
        mutableStateOf(!(prefsStore.isPinEnabled() && prefsStore.pinProtectSettings))
    }
    var pendingPinGate by remember { mutableStateOf<String?>(null) }
    var updateNoticeVersion by remember { mutableStateOf<String?>(null) }

    fun requestOpenSettings() {
        if (prefsStore.isPinEnabled() && prefsStore.pinProtectSettings && !settingsPinUnlocked) {
            pendingPinGate = "settings"
        } else {
            hideTopNav = false
            activeTab = TvNavTab.SETTINGS
        }
    }

    fun requestOpenAddDrive() {
        if (prefsStore.isPinEnabled() && prefsStore.pinProtectSettings && !settingsPinUnlocked) {
            pendingPinGate = "add_drive"
        } else {
            showAddDrive = true
        }
    }

    LaunchedEffect(apiClient, launchPinUnlocked) {
        if (!launchPinUnlocked || didAutoResumeLaunch) return@LaunchedEffect
        didAutoResumeLaunch = true
        val saved = prefsStore.getLastWatched()
        if (saved != null && prefsStore.autoOpenLastDir) {
            val visibleDrives = runCatching { apiClient.listDrives().drives }.getOrNull().orEmpty().filter {
                !it.isTempShare && !isWholeDriveEncrypted(it.crypt.enabled, it.crypt.scopePrefix)
            }
            val target = resolveAutoResumeTarget(prefsStore.autoOpenLastDir, saved, visibleDrives)
            if (target != null) {
                targetDriveId = target.driveId
                targetDrivePath = target.dirPath
                highlightVideoPath = target.videoPath.ifBlank { null }
                autoResumedBanner = true
                activeTab = TvNavTab.DRIVES
            }
        }
        val latest = if (prefsStore.autoCheckUpdates) {
            runCatching { apiClient.checkForUpdates() }.getOrNull()?.let { res ->
                if (shouldShowTvUpdateNotice(res.hasUpdate, res.latestVersion, prefsStore.dismissedUpdateVersion)) {
                    res.latestVersion
                } else {
                    null
                }
            }
        } else {
            runCatching { apiClient.getUpdateSettings() }.getOrNull()?.let { st ->
                val hasUpd = st.lastStatus == "update_available"
                if (shouldShowTvUpdateNotice(hasUpd, st.lastLatestVersion, prefsStore.dismissedUpdateVersion)) {
                    st.lastLatestVersion
                } else {
                    null
                }
            }
        }
        updateNoticeVersion = latest
    }

    if (!launchPinUnlocked) {
        TvPinPadOverlay(
            mode = TvPinMode.UNLOCK,
            title = "请输入客厅数字 PIN 码",
            subtitle = "验证通过后即可浏览网盘与播放视频",
            dismissible = false,
            onVerify = { prefsStore.verifyPin(it) },
            onUnlocked = { launchPinUnlocked = true }
        )
        return
    }

    val currentPlayer = playerPayload
    val hasModalOverlay = pendingPinGate != null || currentPlayer != null || showAddDrive

    Box(
        modifier = Modifier
            .fillMaxSize()
            .background(TvPalette.Background)
    ) {
        // 底层主视图使用 SaveableStateHolder + 分层覆盖层常驻，打开详情/播放器/添加网盘返回时完整保留滚动位置与焦点
        Box(
            modifier = Modifier
                .fillMaxSize()
                .focusProperties {
                    canFocus = !hasModalOverlay
                    if (hasModalOverlay) {
                        enter = { FocusRequester.Cancel }
                    }
                }
                .focusGroup()
        ) {
            stateHolder.SaveableStateProvider(activeTab.name) {
                when (activeTab) {
                    TvNavTab.LIBRARY -> {
                        TvMediaLibraryScreen(
                            apiClient = apiClient,
                            thumbnailCacheManager = thumbnailCacheManager,
                            refreshTick = drivesRefreshTick,
                            restoreFocusTick = restoreFocusTick,
                            isCoveredByOverlay = hasModalOverlay,
                            onOverlayModeChanged = { hideTopNav = it },
                            onOpenDrivesTab = {
                                hideTopNav = false
                                activeTab = TvNavTab.DRIVES
                            },
                            onOpenDrive = { driveId, path ->
                                targetDriveId = driveId
                                targetDrivePath = path
                                highlightVideoPath = null
                                autoResumedBanner = false
                                hideTopNav = false
                                activeTab = TvNavTab.DRIVES
                            },
                            onAddDrive = { requestOpenAddDrive() },
                            onPlayVideo = { driveId, videos, index, posterByPath ->
                                playerPayload = TvPlayerPayload(driveId, videos, index, posterByPath)
                            }
                        )
                    }

                    TvNavTab.DRIVES -> {
                        TvDrivesScreen(
                            apiClient = apiClient,
                            thumbnailCacheManager = thumbnailCacheManager,
                            prefsStore = prefsStore,
                            initialDriveId = targetDriveId,
                            initialPath = targetDrivePath,
                            highlightVideoPath = highlightVideoPath,
                            autoResumedBanner = autoResumedBanner,
                            onDismissAutoResumedBanner = { autoResumedBanner = false },
                            refreshTick = drivesRefreshTick,
                            restoreFocusTick = restoreFocusTick,
                            isCoveredByOverlay = hasModalOverlay,
                            onAddDrive = { requestOpenAddDrive() },
                            onPlayVideo = { driveId, videos, index, posterByPath ->
                                playerPayload = TvPlayerPayload(driveId, videos, index, posterByPath)
                            },
                            onFavoriteChanged = { drivesRefreshTick += 1 },
                            onLibraryChanged = { drivesRefreshTick += 1 }
                        )
                    }

                    TvNavTab.SEARCH -> {
                        TvSearchScreen(
                            apiClient = apiClient,
                            prefsStore = prefsStore,
                            onPlayVideo = { driveId, entry ->
                                playerPayload = TvPlayerPayload(driveId, listOf(entry), 0)
                            }
                        )
                    }

                    TvNavTab.SETTINGS -> {
                        TvSettingsScreen(
                            apiClient = apiClient,
                            thumbnailCacheManager = thumbnailCacheManager,
                            prefsStore = prefsStore,
                            refreshTick = drivesRefreshTick,
                            onAddDrive = { requestOpenAddDrive() },
                            onDrivesChanged = { drivesRefreshTick += 1 },
                            onRequestLockNow = {
                                if (prefsStore.isPinEnabled()) {
                                    settingsPinUnlocked = false
                                    launchPinUnlocked = false
                                }
                            },
                            onUpdateDismissed = { updateNoticeVersion = null }
                        )
                    }
                }
            }

            // 悬浮半透明顶部胶囊导航栏（尊重 5% 过扫描安全区）
            if (!hideTopNav) {
                TvFloatingTopNavBar(
                    activeTab = activeTab,
                    updateNoticeVersion = updateNoticeVersion,
                    onSelectTab = { tab ->
                        hideTopNav = false
                        if (tab == TvNavTab.SETTINGS) requestOpenSettings()
                        else activeTab = tab
                    },
                    onOpenUpdate = { requestOpenSettings() },
                    modifier = Modifier
                        .align(Alignment.TopCenter)
                        .fillMaxWidth()
                        .zIndex(5f)
                )
            }
        }

        // 添加网盘全屏覆盖层（关闭后恢复底层页面滚动与焦点）
        if (showAddDrive) {
            Box(
                modifier = Modifier
                    .fillMaxSize()
                    .background(TvPalette.Background)
                    .zIndex(10f)
            ) {
                TvAddDriveScreen(
                    apiClient = apiClient,
                    onConnected = {
                        showAddDrive = false
                        drivesRefreshTick += 1
                        hideTopNav = false
                        activeTab = TvNavTab.LIBRARY
                        restoreFocusTick += 1
                    },
                    onClose = {
                        showAddDrive = false
                        restoreFocusTick += 1
                    }
                )
            }
        }

        // 全屏视频播放器覆盖层（退出后无缝回到来源详情/海报墙/目录卡片）
        if (currentPlayer != null) {
            Box(
                modifier = Modifier
                    .fillMaxSize()
                    .background(TvPalette.Scrim)
                    .zIndex(20f)
            ) {
                TvVideoPlayerScreen(
                    driveId = currentPlayer.driveId,
                    videos = currentPlayer.videos,
                    initialIndex = currentPlayer.initialIndex,
                    apiClient = apiClient,
                    thumbnailCacheManager = thumbnailCacheManager,
                    prefsStore = prefsStore,
                    posterByPath = currentPlayer.posterByPath,
                    onVideoStarted = { did, entry ->
                        if (!entry.inCryptScope) {
                            val dir = parentRelPath(entry.path)
                            val dirName = dir.substringAfterLast('/').ifBlank { "根目录" }
                            prefsStore.saveLastWatched(did, dir, dirName, entry.path)
                        }
                    },
                    onClose = {
                        playerPayload = null
                        drivesRefreshTick += 1
                        restoreFocusTick += 1
                    }
                )
            }
        }

        // 设置 / 添加网盘 PIN 验证覆盖层
        if (pendingPinGate != null) {
            Box(
                modifier = Modifier
                    .fillMaxSize()
                    .background(TvPalette.Background)
                    .zIndex(30f)
            ) {
                TvPinPadOverlay(
                    mode = TvPinMode.UNLOCK,
                    title = "需要验证 PIN 码",
                    subtitle = "当前已开启设置与网盘管理保护",
                    dismissible = true,
                    onVerify = { prefsStore.verifyPin(it) },
                    onUnlocked = {
                        settingsPinUnlocked = true
                        val target = pendingPinGate
                        pendingPinGate = null
                        if (target == "add_drive") showAddDrive = true
                        else {
                            hideTopNav = false
                            activeTab = TvNavTab.SETTINGS
                        }
                    },
                    onCancel = {
                        pendingPinGate = null
                        restoreFocusTick += 1
                    }
                )
            }
        }
    }
}

@Composable
private fun TvFloatingTopNavBar(
    activeTab: TvNavTab,
    updateNoticeVersion: String?,
    onSelectTab: (TvNavTab) -> Unit,
    onOpenUpdate: () -> Unit,
    modifier: Modifier = Modifier
) {
    Box(
        modifier = modifier.padding(start = 48.dp, end = 48.dp, top = 24.dp)
    ) {
        // 左侧轻量化品牌标志
        Row(
            modifier = Modifier
                .align(Alignment.CenterStart)
                .background(TvPalette.NavBarGlass, RoundedCornerShape(99.dp))
                .border(1.dp, TvPalette.BorderSubtle, RoundedCornerShape(99.dp))
                .padding(horizontal = 14.dp, vertical = 9.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(10.dp)
        ) {
            Box(
                modifier = Modifier
                    .size(26.dp)
                    .background(TvPalette.Accent, RoundedCornerShape(7.dp)),
                contentAlignment = Alignment.Center
            ) {
                Text(
                    text = "R",
                    color = TvPalette.White,
                    style = TvTypography.CardTitle
                )
            }
            Text(
                text = "RockPan TV",
                color = TvPalette.TextPrimary,
                style = TvTypography.CardTitle
            )
        }

        // 居中 4 项半透明磨砂导航胶囊
        Row(
            modifier = Modifier
                .align(Alignment.Center)
                .background(TvPalette.NavBarGlass, RoundedCornerShape(99.dp))
                .border(1.dp, TvPalette.BorderSubtle, RoundedCornerShape(99.dp))
                .padding(horizontal = 8.dp, vertical = 6.dp),
            horizontalArrangement = Arrangement.spacedBy(6.dp),
            verticalAlignment = Alignment.CenterVertically
        ) {
            TvNavTab.entries.forEach { tab ->
                TvNavPill(
                    label = tab.label,
                    icon = tab.icon,
                    selected = activeTab == tab,
                    onClick = { onSelectTab(tab) }
                )
            }
        }

        // 右侧轻量版本提醒胶囊（仅检测到新版本且未忽略时展示）
        if (!updateNoticeVersion.isNullOrBlank()) {
            TvGlassButton(
                label = "新版 $updateNoticeVersion",
                icon = Icons.Outlined.SystemUpdateAlt,
                accentContent = true,
                onClick = onOpenUpdate,
                modifier = Modifier.align(Alignment.CenterEnd)
            )
        }
    }
}

/** 实心高对比主播放 / 主操作按钮（暗色影院背景上的亮白实心 CTA，焦点切冰蓝高光）。 */
@OptIn(ExperimentalTvMaterial3Api::class)
@Composable
fun TvPrimaryButton(
    label: String,
    onClick: () -> Unit,
    modifier: Modifier = Modifier,
    icon: ImageVector? = null
) {
    var focused by remember { mutableStateOf(false) }
    Button(
        onClick = onClick,
        modifier = modifier
            .zIndex(if (focused) 2f else 0f)
            .onFocusChanged { focused = it.isFocused },
        colors = ButtonDefaults.colors(
            containerColor = TvPalette.PrimaryButtonContainer,
            contentColor = TvPalette.PrimaryButtonContent,
            focusedContainerColor = TvPalette.PrimaryButtonFocused,
            focusedContentColor = TvPalette.PrimaryButtonFocusedContent
        ),
        scale = ButtonDefaults.scale(focusedScale = 1.05f, pressedScale = 0.97f),
        glow = ButtonDefaults.glow(
            focusedGlow = Glow(
                elevationColor = TvPalette.FocusRing.copy(alpha = 0.52f),
                elevation = 16.dp
            )
        ),
        border = ButtonDefaults.border(
            focusedBorder = Border(
                border = BorderStroke(2.dp, TvPalette.White),
                shape = RoundedCornerShape(99.dp)
            )
        )
    ) {
        if (icon != null) {
            Icon(
                imageVector = icon,
                contentDescription = null,
                modifier = Modifier.size(20.dp)
            )
            Spacer(modifier = Modifier.width(8.dp))
        }
        Text(text = label, style = TvTypography.BodyMedium)
    }
}

/** 磨砂玻璃次操作按钮（半透明底 + 细高光边，用于详情页次按钮、工具栏与弹窗操作）。 */
@OptIn(ExperimentalTvMaterial3Api::class)
@Composable
fun TvGlassButton(
    label: String,
    onClick: () -> Unit,
    modifier: Modifier = Modifier,
    icon: ImageVector? = null,
    accentContent: Boolean = false,
    dangerContent: Boolean = false
) {
    var focused by remember { mutableStateOf(false) }
    val contentTint = when {
        dangerContent -> TvPalette.Danger
        accentContent -> TvPalette.FocusRing
        else -> TvPalette.TextPrimary
    }
    TvSurface(
        onClick = onClick,
        modifier = modifier
            .zIndex(if (focused) 2f else 0f)
            .onFocusChanged { focused = it.isFocused },
        shape = ClickableSurfaceDefaults.shape(RoundedCornerShape(99.dp)),
        colors = ClickableSurfaceDefaults.colors(
            containerColor = TvPalette.SurfaceGlass,
            focusedContainerColor = TvPalette.SurfaceGlassFocused,
            contentColor = contentTint,
            focusedContentColor = TvPalette.White
        ),
        border = ClickableSurfaceDefaults.border(
            border = Border(
                border = BorderStroke(1.dp, TvPalette.BorderSubtle),
                shape = RoundedCornerShape(99.dp)
            ),
            focusedBorder = Border(
                border = BorderStroke(2.dp, TvPalette.FocusRing),
                shape = RoundedCornerShape(99.dp)
            )
        ),
        glow = ClickableSurfaceDefaults.glow(
            focusedGlow = Glow(
                elevationColor = TvPalette.FocusRing.copy(alpha = 0.36f),
                elevation = 12.dp
            )
        ),
        scale = ClickableSurfaceDefaults.scale(focusedScale = 1.04f, pressedScale = 0.97f)
    ) {
        Row(
            modifier = Modifier.padding(horizontal = 18.dp, vertical = 10.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(8.dp)
        ) {
            if (icon != null) {
                Icon(
                    imageVector = icon,
                    contentDescription = null,
                    modifier = Modifier.size(18.dp)
                )
            }
            Text(text = label, style = TvTypography.BodyMedium)
        }
    }
}

/** 顶部悬浮导航栏半透明胶囊项。 */
@OptIn(ExperimentalTvMaterial3Api::class)
@Composable
fun TvNavPill(
    label: String,
    icon: ImageVector,
    selected: Boolean,
    onClick: () -> Unit,
    modifier: Modifier = Modifier
) {
    var focused by remember { mutableStateOf(false) }
    TvSurface(
        onClick = onClick,
        modifier = modifier
            .zIndex(if (focused) 2f else 0f)
            .onFocusChanged { focused = it.isFocused },
        shape = ClickableSurfaceDefaults.shape(RoundedCornerShape(99.dp)),
        colors = ClickableSurfaceDefaults.colors(
            containerColor = if (selected) TvPalette.AccentMuted else Color.Transparent,
            focusedContainerColor = TvPalette.PrimaryButtonContainer,
            contentColor = if (selected) TvPalette.FocusRing else TvPalette.TextSecondary,
            focusedContentColor = TvPalette.PrimaryButtonContent
        ),
        border = ClickableSurfaceDefaults.border(
            border = if (selected) {
                Border(
                    border = BorderStroke(1.dp, TvPalette.FocusRing.copy(alpha = 0.55f)),
                    shape = RoundedCornerShape(99.dp)
                )
            } else {
                Border.None
            },
            focusedBorder = Border(
                border = BorderStroke(2.dp, TvPalette.FocusRing),
                shape = RoundedCornerShape(99.dp)
            )
        ),
        glow = ClickableSurfaceDefaults.glow(
            focusedGlow = Glow(
                elevationColor = TvPalette.FocusRing.copy(alpha = 0.45f),
                elevation = 12.dp
            )
        ),
        scale = ClickableSurfaceDefaults.scale(focusedScale = 1.05f, pressedScale = 0.97f)
    ) {
        Row(
            modifier = Modifier.padding(horizontal = 18.dp, vertical = 9.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(8.dp)
        ) {
            Icon(
                imageVector = icon,
                contentDescription = null,
                modifier = Modifier.size(19.dp)
            )
            Text(text = label, style = TvTypography.BodyMedium)
        }
    }
}

/** 半透明筛选芯片 / 切季胶囊 / 播放器面板标签芯片。 */
@OptIn(ExperimentalTvMaterial3Api::class)
@Composable
fun TvFilterChip(
    label: String,
    selected: Boolean,
    onClick: () -> Unit,
    modifier: Modifier = Modifier,
    onLongClick: (() -> Unit)? = null,
    leadingIcon: ImageVector? = null,
    accentColor: Color = TvPalette.FocusRing
) {
    var focused by remember { mutableStateOf(false) }
    TvSurface(
        onClick = onClick,
        onLongClick = onLongClick,
        modifier = modifier
            .zIndex(if (focused) 2f else 0f)
            .onFocusChanged { focused = it.isFocused },
        shape = ClickableSurfaceDefaults.shape(RoundedCornerShape(99.dp)),
        colors = ClickableSurfaceDefaults.colors(
            containerColor = if (selected) TvPalette.AccentMuted else TvPalette.SurfaceGlass,
            focusedContainerColor = TvPalette.SurfaceGlassFocused,
            contentColor = if (selected) accentColor else TvPalette.TextPrimary,
            focusedContentColor = TvPalette.White
        ),
        border = ClickableSurfaceDefaults.border(
            border = Border(
                border = BorderStroke(1.dp, if (selected) accentColor.copy(alpha = 0.65f) else TvPalette.BorderSubtle),
                shape = RoundedCornerShape(99.dp)
            ),
            focusedBorder = Border(
                border = BorderStroke(2.dp, TvPalette.FocusRing),
                shape = RoundedCornerShape(99.dp)
            )
        ),
        glow = ClickableSurfaceDefaults.glow(
            focusedGlow = Glow(
                elevationColor = TvPalette.FocusRing.copy(alpha = 0.35f),
                elevation = 10.dp
            )
        ),
        scale = ClickableSurfaceDefaults.scale(focusedScale = 1.04f, pressedScale = 0.97f)
    ) {
        Row(
            modifier = Modifier.padding(horizontal = 16.dp, vertical = 9.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(7.dp)
        ) {
            if (leadingIcon != null) {
                Icon(
                    imageVector = leadingIcon,
                    contentDescription = null,
                    modifier = Modifier.size(17.dp)
                )
            }
            Text(text = label, style = TvTypography.LabelMedium)
        }
    }
}

/**
 * 无框纯净海报 / 剧照卡焦点容器：
 * 去除厚重灰框与底板砖块感，焦点态呈现柔和缩放 + 细白蓝高光框 + 光晕 + 提层。
 */
@OptIn(ExperimentalTvMaterial3Api::class)
@Composable
fun TvPosterCardSurface(
    onClick: () -> Unit,
    modifier: Modifier = Modifier,
    onLongClick: (() -> Unit)? = null,
    cornerRadius: Dp = 12.dp,
    focusedScale: Float = 1.06f,
    onFocusChanged: ((Boolean) -> Unit)? = null,
    content: @Composable () -> Unit
) {
    var isFocused by remember { mutableStateOf(false) }
    val shape: Shape = RoundedCornerShape(cornerRadius)
    TvSurface(
        onClick = onClick,
        onLongClick = onLongClick,
        modifier = modifier
            .zIndex(if (isFocused) 3f else 0f)
            .onFocusChanged {
                isFocused = it.isFocused
                onFocusChanged?.invoke(it.isFocused)
            },
        shape = ClickableSurfaceDefaults.shape(shape),
        colors = ClickableSurfaceDefaults.colors(
            containerColor = TvPalette.Surface,
            focusedContainerColor = TvPalette.Surface,
            contentColor = TvPalette.TextPrimary,
            focusedContentColor = TvPalette.TextPrimary
        ),
        border = ClickableSurfaceDefaults.border(
            border = Border(
                border = BorderStroke(0.5.dp, TvPalette.BorderSubtle.copy(alpha = 0.28f)),
                shape = shape
            ),
            focusedBorder = Border(
                border = BorderStroke(2.5.dp, TvPalette.FocusRing),
                shape = shape
            )
        ),
        glow = ClickableSurfaceDefaults.glow(
            focusedGlow = Glow(
                elevationColor = TvPalette.FocusRing.copy(alpha = 0.48f),
                elevation = 18.dp
            )
        ),
        scale = ClickableSurfaceDefaults.scale(focusedScale = focusedScale, pressedScale = 0.97f)
    ) {
        content()
    }
}

/** 舒展可聚焦列表 / 设置分类与选项行容器（低噪声静态底，清晰焦点高光）。 */
@OptIn(ExperimentalTvMaterial3Api::class)
@Composable
fun TvListRowSurface(
    onClick: () -> Unit,
    modifier: Modifier = Modifier,
    selected: Boolean = false,
    onLongClick: (() -> Unit)? = null,
    onFocusChanged: ((Boolean) -> Unit)? = null,
    content: @Composable () -> Unit
) {
    var isFocused by remember { mutableStateOf(false) }
    val shape = RoundedCornerShape(14.dp)
    TvSurface(
        onClick = onClick,
        onLongClick = onLongClick,
        modifier = modifier
            .zIndex(if (isFocused) 2f else 0f)
            .onFocusChanged {
                isFocused = it.isFocused
                onFocusChanged?.invoke(it.isFocused)
            },
        shape = ClickableSurfaceDefaults.shape(shape),
        colors = ClickableSurfaceDefaults.colors(
            containerColor = if (selected) TvPalette.AccentMuted else TvPalette.Surface.copy(alpha = 0.72f),
            focusedContainerColor = TvPalette.SurfaceFocused,
            contentColor = if (selected) TvPalette.FocusRing else TvPalette.TextPrimary,
            focusedContentColor = TvPalette.White
        ),
        border = ClickableSurfaceDefaults.border(
            border = Border(
                border = BorderStroke(1.dp, if (selected) TvPalette.FocusRing.copy(alpha = 0.55f) else TvPalette.Border.copy(alpha = 0.45f)),
                shape = shape
            ),
            focusedBorder = Border(
                border = BorderStroke(2.dp, TvPalette.FocusRing),
                shape = shape
            )
        ),
        glow = ClickableSurfaceDefaults.glow(
            focusedGlow = Glow(
                elevationColor = TvPalette.FocusRing.copy(alpha = 0.32f),
                elevation = 12.dp
            )
        ),
        scale = ClickableSurfaceDefaults.scale(focusedScale = 1.02f, pressedScale = 0.99f)
    ) {
        content()
    }
}

/** 结构化卡片容器（用于网盘瓦片、PIN 键盘、文件夹卡片等）。 */
@OptIn(ExperimentalTvMaterial3Api::class)
@Composable
fun TvCardSurface(
    onClick: () -> Unit,
    modifier: Modifier = Modifier,
    onLongClick: (() -> Unit)? = null,
    focusedScale: Float = 1.04f,
    onFocusChanged: ((Boolean) -> Unit)? = null,
    content: @Composable () -> Unit
) {
    var isFocused by remember { mutableStateOf(false) }
    val shape = RoundedCornerShape(14.dp)
    TvSurface(
        onClick = onClick,
        onLongClick = onLongClick,
        modifier = modifier
            .zIndex(if (isFocused) 2f else 0f)
            .onFocusChanged {
                isFocused = it.isFocused
                onFocusChanged?.invoke(it.isFocused)
            },
        shape = ClickableSurfaceDefaults.shape(shape),
        colors = ClickableSurfaceDefaults.colors(
            containerColor = TvPalette.Surface,
            focusedContainerColor = TvPalette.SurfaceFocused,
            contentColor = TvPalette.TextPrimary,
            focusedContentColor = TvPalette.TextPrimary
        ),
        border = ClickableSurfaceDefaults.border(
            border = Border(
                border = BorderStroke(1.dp, TvPalette.Border.copy(alpha = 0.55f)),
                shape = shape
            ),
            focusedBorder = Border(
                border = BorderStroke(2.dp, TvPalette.FocusRing),
                shape = shape
            )
        ),
        glow = ClickableSurfaceDefaults.glow(
            focusedGlow = Glow(
                elevationColor = TvPalette.FocusRing.copy(alpha = 0.38f),
                elevation = 14.dp
            )
        ),
        scale = ClickableSurfaceDefaults.scale(focusedScale = focusedScale, pressedScale = 0.97f)
    ) {
        content()
    }
}
