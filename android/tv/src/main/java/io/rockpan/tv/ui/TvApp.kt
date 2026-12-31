package io.rockpan.tv.ui

import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.outlined.Cloud
import androidx.compose.material.icons.outlined.Home
import androidx.compose.material.icons.outlined.Search
import androidx.compose.material.icons.outlined.Settings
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
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.focus.onFocusChanged
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.PasswordVisualTransformation
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.compose.ui.zIndex
import androidx.tv.material3.Border
import androidx.tv.material3.Button
import androidx.tv.material3.ButtonDefaults
import androidx.tv.material3.ClickableSurfaceDefaults
import androidx.tv.material3.DrawerValue
import androidx.tv.material3.ExperimentalTvMaterial3Api
import androidx.tv.material3.Glow
import androidx.tv.material3.NavigationDrawer
import androidx.tv.material3.NavigationDrawerItem
import androidx.tv.material3.NavigationDrawerItemDefaults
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
import io.rockpan.tv.ui.screens.TvHomeScreen
import io.rockpan.tv.ui.screens.TvMediaLibraryScreen
import io.rockpan.tv.ui.screens.TvSearchScreen
import io.rockpan.tv.ui.screens.TvSettingsScreen
import io.rockpan.tv.ui.screens.TvVideoPlayerScreen
import io.rockpan.tv.ui.theme.TvPalette
import kotlinx.coroutines.launch

sealed interface TvBootState {
    data object Booting : TvBootState
    data class Error(val message: String) : TvBootState
    data class VaultLocked(val apiClient: RockPanApiClient) : TvBootState
    data class Ready(val apiClient: RockPanApiClient) : TvBootState
}

enum class TvNavTab(val label: String, val icon: ImageVector) {
    HOME("首页", Icons.Outlined.Home),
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
                        fontSize = 18.sp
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
                        fontSize = 24.sp,
                        fontWeight = FontWeight.SemiBold
                    )
                    Text(
                        text = bootState.message,
                        color = TvPalette.TextSecondary,
                        fontSize = 16.sp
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
                .width(460.dp)
                .background(TvPalette.Surface, RoundedCornerShape(20.dp))
                .padding(32.dp),
            verticalArrangement = Arrangement.spacedBy(16.dp)
        ) {
            Text(
                text = "解锁 RockPan TV 保险箱",
                color = TvPalette.TextPrimary,
                fontSize = 24.sp,
                fontWeight = FontWeight.SemiBold
            )
            Text(
                text = "检测到该设备已启用主密码，请输入主密码以继续观看。",
                color = TvPalette.TextSecondary,
                fontSize = 15.sp
            )
            OutlinedTextField(
                value = password,
                onValueChange = { password = it },
                singleLine = true,
                visualTransformation = PasswordVisualTransformation(),
                label = { Text("主密码") },
                modifier = Modifier.fillMaxWidth()
            )
            if (errMsg != null) {
                Text(text = errMsg.orEmpty(), color = TvPalette.Danger, fontSize = 14.sp)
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

@OptIn(ExperimentalTvMaterial3Api::class)
@Composable
private fun TvReadyShell(
    apiClient: RockPanApiClient,
    thumbnailCacheManager: ThumbnailCacheManager
) {
    val context = LocalContext.current
    val prefsStore = remember(context) { TvPrefsStore(context.applicationContext) }
    var activeTab by remember { mutableStateOf(TvNavTab.HOME) }
    var showAddDrive by remember { mutableStateOf(false) }
    var drivesRefreshTick by remember { mutableIntStateOf(0) }
    var targetDriveId by remember { mutableStateOf<String?>(null) }
    var targetDrivePath by remember { mutableStateOf("/") }
    var pendingLibraryItemId by remember { mutableStateOf<String?>(null) }
    var highlightVideoPath by remember { mutableStateOf<String?>(null) }
    var autoResumedBanner by remember { mutableStateOf(false) }
    var didAutoResumeLaunch by remember { mutableStateOf(false) }
    var playerPayload by remember { mutableStateOf<TvPlayerPayload?>(null) }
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

    if (pendingPinGate != null) {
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
                else activeTab = TvNavTab.SETTINGS
            },
            onCancel = { pendingPinGate = null }
        )
        return
    }

    val currentPlayer = playerPayload
    if (currentPlayer != null) {
        TvVideoPlayerScreen(
            driveId = currentPlayer.driveId,
            videos = currentPlayer.videos,
            initialIndex = currentPlayer.initialIndex,
            apiClient = apiClient,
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
            }
        )
        return
    }

    if (showAddDrive) {
        TvAddDriveScreen(
            apiClient = apiClient,
            onConnected = {
                showAddDrive = false
                drivesRefreshTick += 1
                activeTab = TvNavTab.HOME
            },
            onClose = { showAddDrive = false }
        )
        return
    }

    NavigationDrawer(
        drawerContent = { drawerValue ->
            Column(
                modifier = Modifier
                    .fillMaxHeight()
                    .background(TvPalette.Surface)
                    .padding(horizontal = 12.dp, vertical = 28.dp),
                verticalArrangement = Arrangement.spacedBy(10.dp)
            ) {
                Row(
                    verticalAlignment = Alignment.CenterVertically,
                    modifier = Modifier.padding(horizontal = 12.dp, vertical = 8.dp)
                ) {
                    Box(
                        modifier = Modifier
                            .size(30.dp)
                            .background(TvPalette.Accent, RoundedCornerShape(8.dp)),
                        contentAlignment = Alignment.Center
                    ) {
                        Text(
                            text = "R",
                            color = Color.White,
                            fontWeight = FontWeight.Bold,
                            fontSize = 16.sp
                        )
                    }
                    if (drawerValue == DrawerValue.Open) {
                        Spacer(modifier = Modifier.width(12.dp))
                        Text(
                            text = "RockPan TV",
                            color = TvPalette.TextPrimary,
                            fontSize = 18.sp,
                            fontWeight = FontWeight.SemiBold
                        )
                    }
                }
                Spacer(modifier = Modifier.height(12.dp))
                TvNavTab.entries.forEach { tab ->
                    NavigationDrawerItem(
                        selected = activeTab == tab,
                        onClick = {
                            if (tab == TvNavTab.SETTINGS) requestOpenSettings()
                            else activeTab = tab
                        },
                        leadingContent = {
                            Icon(
                                imageVector = tab.icon,
                                contentDescription = tab.label,
                                modifier = Modifier.size(22.dp)
                            )
                        },
                        colors = NavigationDrawerItemDefaults.colors(
                            selectedContainerColor = TvPalette.Accent.copy(alpha = 0.25f),
                            selectedContentColor = TvPalette.FocusRing,
                            focusedContainerColor = TvPalette.SurfaceFocused,
                            focusedContentColor = TvPalette.TextPrimary,
                            contentColor = TvPalette.TextSecondary
                        )
                    ) {
                        Text(
                            text = tab.label,
                            fontSize = 15.sp,
                            fontWeight = if (activeTab == tab) FontWeight.SemiBold else FontWeight.Normal
                        )
                    }
                }
            }
        }
    ) {
        Box(
            modifier = Modifier
                .fillMaxSize()
                .background(TvPalette.Background)
        ) {
            when (activeTab) {
                TvNavTab.HOME -> {
                    TvHomeScreen(
                        apiClient = apiClient,
                        thumbnailCacheManager = thumbnailCacheManager,
                        prefsStore = prefsStore,
                        refreshTick = drivesRefreshTick,
                        updateNoticeVersion = updateNoticeVersion,
                        onOpenSettings = { requestOpenSettings() },
                        onOpenDrive = { driveId, path ->
                            targetDriveId = driveId
                            targetDrivePath = path
                            highlightVideoPath = null
                            autoResumedBanner = false
                            activeTab = TvNavTab.DRIVES
                        },
                        onOpenLibrary = { activeTab = TvNavTab.LIBRARY },
                        onOpenLibraryItem = { itemId ->
                            pendingLibraryItemId = itemId
                            activeTab = TvNavTab.LIBRARY
                        },
                        onAddDrive = { requestOpenAddDrive() },
                        onPlayVideo = { driveId, videos, index, posterByPath ->
                            playerPayload = TvPlayerPayload(driveId, videos, index, posterByPath)
                        }
                    )
                }

                TvNavTab.LIBRARY -> {
                    TvMediaLibraryScreen(
                        apiClient = apiClient,
                        thumbnailCacheManager = thumbnailCacheManager,
                        refreshTick = drivesRefreshTick,
                        initialItemId = pendingLibraryItemId,
                        onConsumeInitialItemId = { pendingLibraryItemId = null },
                        onOpenDrive = { driveId, path ->
                            targetDriveId = driveId
                            targetDrivePath = path
                            highlightVideoPath = null
                            autoResumedBanner = false
                            activeTab = TvNavTab.DRIVES
                        },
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
    }
}

@OptIn(ExperimentalTvMaterial3Api::class)
@Composable
fun TvPrimaryButton(
    label: String,
    onClick: () -> Unit,
    modifier: Modifier = Modifier
) {
    var focused by remember { mutableStateOf(false) }
    Button(
        onClick = onClick,
        modifier = modifier
            .zIndex(if (focused) 1f else 0f)
            .onFocusChanged { focused = it.isFocused },
        colors = ButtonDefaults.colors(
            containerColor = TvPalette.Accent,
            contentColor = Color.White,
            focusedContainerColor = TvPalette.FocusRing,
            focusedContentColor = TvPalette.Background
        ),
        scale = ButtonDefaults.scale(focusedScale = 1.05f, pressedScale = 0.97f),
        glow = ButtonDefaults.glow(
            focusedGlow = Glow(
                elevationColor = TvPalette.FocusRing.copy(alpha = 0.48f),
                elevation = 14.dp
            )
        ),
        border = ButtonDefaults.border(
            focusedBorder = Border(
                border = BorderStroke(2.dp, Color.White.copy(alpha = 0.85f)),
                shape = RoundedCornerShape(99.dp)
            )
        )
    ) {
        Text(text = label, fontSize = 15.sp, fontWeight = FontWeight.Medium)
    }
}

@OptIn(ExperimentalTvMaterial3Api::class)
@Composable
fun TvCardSurface(
    onClick: () -> Unit,
    modifier: Modifier = Modifier,
    onLongClick: (() -> Unit)? = null,
    focusedScale: Float = 1.05f,
    onFocusChanged: ((Boolean) -> Unit)? = null,
    content: @Composable () -> Unit
) {
    var isFocused by remember { mutableStateOf(false) }
    TvSurface(
        onClick = onClick,
        onLongClick = onLongClick,
        modifier = modifier
            .zIndex(if (isFocused) 1f else 0f)
            .onFocusChanged {
                isFocused = it.isFocused
                onFocusChanged?.invoke(it.isFocused)
            },
        shape = ClickableSurfaceDefaults.shape(RoundedCornerShape(14.dp)),
        colors = ClickableSurfaceDefaults.colors(
            containerColor = TvPalette.Surface,
            focusedContainerColor = TvPalette.SurfaceFocused,
            contentColor = TvPalette.TextPrimary,
            focusedContentColor = TvPalette.TextPrimary
        ),
        border = ClickableSurfaceDefaults.border(
            border = Border(
                border = BorderStroke(1.dp, TvPalette.Border.copy(alpha = 0.55f)),
                shape = RoundedCornerShape(14.dp)
            ),
            focusedBorder = Border(
                border = BorderStroke(2.5.dp, TvPalette.FocusRing),
                shape = RoundedCornerShape(14.dp)
            )
        ),
        glow = ClickableSurfaceDefaults.glow(
            focusedGlow = Glow(
                elevationColor = TvPalette.FocusRing.copy(alpha = 0.40f),
                elevation = 16.dp
            )
        ),
        scale = ClickableSurfaceDefaults.scale(focusedScale = focusedScale, pressedScale = 0.97f)
    ) {
        content()
    }
}
