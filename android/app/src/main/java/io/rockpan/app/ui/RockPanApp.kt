package io.rockpan.app.ui

import android.net.Uri
import androidx.activity.compose.BackHandler
import androidx.compose.animation.AnimatedContent
import androidx.compose.animation.core.tween
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.animation.togetherWith
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.safeDrawing
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.Folder
import androidx.compose.material.icons.filled.Home
import androidx.compose.material.icons.filled.Person
import androidx.compose.material.icons.filled.SwapVert
import androidx.compose.material.icons.outlined.Folder
import androidx.compose.material.icons.outlined.Home
import androidx.compose.material.icons.outlined.Lock
import androidx.compose.material.icons.outlined.Person
import androidx.compose.material.icons.outlined.QrCodeScanner
import androidx.compose.material.icons.outlined.Refresh
import androidx.compose.material.icons.outlined.Search
import androidx.compose.material.icons.outlined.SwapVert
import androidx.compose.material3.Badge
import androidx.compose.material3.BadgedBox
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.NavigationBar
import androidx.compose.material3.NavigationBarItem
import androidx.compose.material3.NavigationRail
import androidx.compose.material3.NavigationRailItem
import androidx.compose.material3.Scaffold
import androidx.compose.material3.SnackbarHost
import androidx.compose.material3.SnackbarHostState
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.TopAppBar
import androidx.compose.material3.TopAppBarDefaults
import androidx.compose.material3.windowsizeclass.WindowWidthSizeClass
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.saveable.rememberSaveableStateHolder
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.input.nestedscroll.nestedScroll
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.unit.dp
import androidx.lifecycle.viewmodel.compose.viewModel
import io.rockpan.app.data.api.RockPanApiClient
import io.rockpan.app.data.auth.BiometricVaultHelper
import io.rockpan.app.data.auth.findFragmentActivity
import io.rockpan.app.data.cache.ThumbnailCacheManager
import io.rockpan.app.data.mount.AndroidFuseMountHelpers
import io.rockpan.app.data.mount.AndroidFuseMountManager
import io.rockpan.app.data.model.DriveFileEntryDto
import io.rockpan.app.data.model.VaultStatusDto
import io.rockpan.app.data.prefs.AppPreferences
import io.rockpan.app.data.prefs.ThemeMode
import io.rockpan.app.data.prefs.UiPreferences
import io.rockpan.app.ui.components.RockPanErrorView
import io.rockpan.app.ui.components.RockPanLoadingView
import io.rockpan.app.ui.components.UnifiedBottomAccessoryBar
import io.rockpan.app.ui.screens.VaultUnlockScreen
import io.rockpan.app.ui.screens.adddrive.AddDriveScreen
import io.rockpan.app.ui.screens.album.AlbumTimelineScreen
import io.rockpan.app.ui.screens.archive.ArchiveBrowserScreen
import io.rockpan.app.ui.screens.dlna.DlnaCastSheet
import io.rockpan.app.ui.screens.files.FileBrowserViewModel
import io.rockpan.app.ui.screens.files.FilesScreen
import io.rockpan.app.ui.screens.files.GlobalSearchViewModel
import io.rockpan.app.ui.screens.home.HomeScreen
import io.rockpan.app.ui.screens.home.HomeViewModel
import io.rockpan.app.ui.screens.preview.AudioPlayerController
import io.rockpan.app.ui.screens.preview.AudioPlayerSheet
import io.rockpan.app.ui.screens.preview.DocumentPreviewScreen
import io.rockpan.app.ui.screens.preview.ImageLightboxScreen
import io.rockpan.app.ui.screens.preview.PreviewKind
import io.rockpan.app.ui.screens.preview.VideoPlayerScreen
import io.rockpan.app.ui.screens.preview.classifyPreviewKind
import io.rockpan.app.ui.screens.profile.ProfileScreen
import io.rockpan.app.ui.screens.profile.ProfileSubPage
import io.rockpan.app.ui.screens.profile.ProfileViewModel
import io.rockpan.app.ui.screens.transfers.TransfersScreen
import io.rockpan.app.ui.screens.transfers.TransfersViewModel
import kotlinx.coroutines.flow.MutableSharedFlow
import kotlinx.coroutines.flow.SharedFlow
import kotlinx.coroutines.launch

enum class AppTab(
    val route: String,
    val label: String,
    val selectedIcon: ImageVector,
    val unselectedIcon: ImageVector
) {
    HOME("home", "首页", Icons.Filled.Home, Icons.Outlined.Home),
    FILES("files", "文件", Icons.Filled.Folder, Icons.Outlined.Folder),
    TRANSFERS("transfers", "传输", Icons.Filled.SwapVert, Icons.Outlined.SwapVert),
    PROFILE("profile", "我的", Icons.Filled.Person, Icons.Outlined.Person)
}

sealed interface CoreBootState {
    data object Booting : CoreBootState
    data class Error(val message: String) : CoreBootState
    data class VaultLocked(
        val apiClient: RockPanApiClient,
        val vaultStatus: VaultStatusDto
    ) : CoreBootState

    data class Ready(
        val apiClient: RockPanApiClient,
        val vaultStatus: VaultStatusDto
    ) : CoreBootState
}

private sealed interface ActivePreviewOverlay {
    data class ImageLightbox(
        val driveId: String,
        val images: List<DriveFileEntryDto>,
        val initialIndex: Int
    ) : ActivePreviewOverlay

    data class VideoPlayer(
        val driveId: String,
        val videos: List<DriveFileEntryDto>,
        val initialIndex: Int
    ) : ActivePreviewOverlay

    data class DocumentPreview(
        val driveId: String,
        val entry: DriveFileEntryDto,
        val kind: PreviewKind,
        val readOnly: Boolean
    ) : ActivePreviewOverlay

    data class AlbumTimeline(
        val initialDriveId: String?,
        val initialDir: String = "/"
    ) : ActivePreviewOverlay

    data class ArchiveBrowser(
        val driveId: String,
        val entry: DriveFileEntryDto
    ) : ActivePreviewOverlay
}

@Composable
fun RockPanApp(
    bootState: CoreBootState,
    widthSizeClass: WindowWidthSizeClass,
    uiPrefs: UiPreferences,
    appPreferences: AppPreferences,
    thumbnailCacheManager: ThumbnailCacheManager,
    onRetryBoot: () -> Unit,
    onVaultUnlocked: (VaultStatusDto) -> Unit,
    onVaultStatusUpdated: (VaultStatusDto) -> Unit = {},
    onVaultLocked: () -> Unit,
    onThemeModeChange: (ThemeMode) -> Unit,
    onDynamicColorChange: (Boolean) -> Unit,
    onOpenSystemFiles: () -> Unit,
    inPictureInPictureMode: Boolean = false,
    onEnterPiP: () -> Unit = {},
    deepLinkEvents: SharedFlow<Uri> = remember { MutableSharedFlow() },
    pendingPairUri: String? = null,
    onConsumePendingPairUri: () -> Unit = {},
    pendingSyncMountUri: String? = null,
    onConsumePendingSyncMountUri: () -> Unit = {}
) {
    AnimatedContent(
        targetState = bootState,
        transitionSpec = { fadeIn() togetherWith fadeOut() },
        contentKey = { it::class.simpleName },
        label = "boot_state_transition"
    ) { state ->
        when (state) {
            CoreBootState.Booting -> {
                Surface(modifier = Modifier.fillMaxSize(), color = MaterialTheme.colorScheme.background) {
                    RockPanLoadingView(message = "正在启动本机 RockPan 内核...")
                }
            }

            is CoreBootState.Error -> {
                Surface(modifier = Modifier.fillMaxSize(), color = MaterialTheme.colorScheme.background) {
                    RockPanErrorView(
                        title = "核心启动失败",
                        message = state.message,
                        retryLabel = "重新启动",
                        onRetry = onRetryBoot
                    )
                }
            }

            is CoreBootState.VaultLocked -> {
                val context = LocalContext.current
                val scope = rememberCoroutineScope()
                var submitting by remember { mutableStateOf(false) }
                var unlockError by remember { mutableStateOf<String?>(null) }
                var biometricReady by remember(context) {
                    mutableStateOf(
                        BiometricVaultHelper.isEnabled(context) &&
                            BiometricVaultHelper.isBiometricAvailable(context)
                    )
                }

                val triggerBiometric: () -> Unit = {
                    val activity = context.findFragmentActivity()
                    if (activity == null) {
                        biometricReady = false
                        unlockError = "当前界面不支持生物识别，请输入主密码"
                    } else {
                        unlockError = null
                        BiometricVaultHelper.authenticateAndDecrypt(
                            activity = activity,
                            onDecrypted = { plainBytes ->
                                BiometricVaultHelper.launchWithWipedSecret(scope, plainBytes) { secretBytes ->
                                    submitting = true
                                    unlockError = null
                                    try {
                                        val pwd = secretBytes.toString(Charsets.UTF_8)
                                        val status = state.apiClient.unlockVault(pwd)
                                        if (status.unlocked && !status.locked) {
                                            onVaultUnlocked(status)
                                        } else {
                                            BiometricVaultHelper.clear(context)
                                            biometricReady = false
                                            unlockError = "生物识别凭据已过期，请使用主密码解锁"
                                        }
                                    } catch (err: Exception) {
                                        BiometricVaultHelper.clear(context)
                                        biometricReady = false
                                        unlockError = err.message ?: "生物识别解锁失败，请输入主密码"
                                    } finally {
                                        submitting = false
                                    }
                                }
                            },
                            onInvalidated = { msg ->
                                biometricReady = false
                                unlockError = msg
                            },
                            onError = { msg ->
                                unlockError = msg
                            }
                        )
                    }
                }

                LaunchedEffect(biometricReady) {
                    if (biometricReady && !submitting) {
                        triggerBiometric()
                    }
                }

                VaultUnlockScreen(
                    isSubmitting = submitting,
                    errorMessage = unlockError,
                    biometricEnabled = biometricReady,
                    onBiometricUnlock = if (biometricReady) triggerBiometric else null,
                    onUnlock = { password ->
                        scope.launch {
                            submitting = true
                            unlockError = null
                            try {
                                val status = state.apiClient.unlockVault(password)
                                if (status.unlocked && !status.locked) {
                                    onVaultUnlocked(status)
                                } else {
                                    unlockError = "主密码不正确，请重试"
                                }
                            } catch (err: Exception) {
                                unlockError = err.message ?: "解锁失败，请重试"
                            } finally {
                                submitting = false
                            }
                        }
                    }
                )
            }

            is CoreBootState.Ready -> {
                RockPanReadyShell(
                    apiClient = state.apiClient,
                    vaultStatus = state.vaultStatus,
                    widthSizeClass = widthSizeClass,
                    uiPrefs = uiPrefs,
                    appPreferences = appPreferences,
                    thumbnailCacheManager = thumbnailCacheManager,
                    onVaultLocked = onVaultLocked,
                    onVaultStatusUpdated = onVaultStatusUpdated,
                    onThemeModeChange = onThemeModeChange,
                    onDynamicColorChange = onDynamicColorChange,
                    onOpenSystemFiles = onOpenSystemFiles,
                    inPictureInPictureMode = inPictureInPictureMode,
                    onEnterPiP = onEnterPiP,
                    deepLinkEvents = deepLinkEvents,
                    pendingPairUri = pendingPairUri,
                    onConsumePendingPairUri = onConsumePendingPairUri,
                    pendingSyncMountUri = pendingSyncMountUri,
                    onConsumePendingSyncMountUri = onConsumePendingSyncMountUri
                )
            }
        }
    }
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
private fun RockPanReadyShell(
    apiClient: RockPanApiClient,
    vaultStatus: VaultStatusDto,
    widthSizeClass: WindowWidthSizeClass,
    uiPrefs: UiPreferences,
    appPreferences: AppPreferences,
    thumbnailCacheManager: ThumbnailCacheManager,
    onVaultLocked: () -> Unit,
    onVaultStatusUpdated: (VaultStatusDto) -> Unit,
    onThemeModeChange: (ThemeMode) -> Unit,
    onDynamicColorChange: (Boolean) -> Unit,
    onOpenSystemFiles: () -> Unit,
    inPictureInPictureMode: Boolean,
    onEnterPiP: () -> Unit,
    deepLinkEvents: SharedFlow<Uri>,
    pendingPairUri: String?,
    onConsumePendingPairUri: () -> Unit,
    pendingSyncMountUri: String?,
    onConsumePendingSyncMountUri: () -> Unit
) {
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    val snackbarHostState = remember { SnackbarHostState() }
    var activeTab by remember { mutableStateOf(AppTab.HOME) }
    var cacheSizes by remember { mutableStateOf(thumbnailCacheManager.cacheSizeBytes()) }
    var activeOverlay by remember { mutableStateOf<ActivePreviewOverlay?>(null) }
    var dlnaCastTarget by remember { mutableStateOf<Pair<String, DriveFileEntryDto>?>(null) }
    var showAddDriveWizard by remember { mutableStateOf(false) }
    var audioControllerRef by remember { mutableStateOf<AudioPlayerController?>(null) }
    var profileViewModelRef by remember { mutableStateOf<ProfileViewModel?>(null) }

    val handleVaultLocked: () -> Unit = remember(thumbnailCacheManager, onVaultLocked) {
        {
            audioControllerRef?.stopAndClear()
            profileViewModelRef?.resetOnLock()
            activeOverlay = null
            dlnaCastTarget = null
            showAddDriveWizard = false
            thumbnailCacheManager.clearCryptCache()
            scope.launch { AndroidFuseMountManager.unmountAll(context) }
            onVaultLocked()
        }
    }

    val audioController = remember(context, apiClient, handleVaultLocked) {
        AudioPlayerController(
            context = context,
            apiClient = apiClient,
            scope = scope,
            onVaultLocked = handleVaultLocked
        ).also { audioControllerRef = it }
    }
    DisposableEffect(audioController) {
        onDispose {
            audioController.release()
        }
    }
    val audioState by audioController.state.collectAsState()

    val homeViewModel: HomeViewModel = viewModel(
        key = "home_${apiClient.normalizedBaseUrl}",
        factory = HomeViewModel.factory(
            apiClient = apiClient,
            onVaultLocked = handleVaultLocked
        )
    )
    val filesViewModel: FileBrowserViewModel = viewModel(
        key = "files_${apiClient.normalizedBaseUrl}",
        factory = FileBrowserViewModel.factory(
            apiClient = apiClient,
            appPreferences = appPreferences,
            onVaultLocked = handleVaultLocked,
            onDataMutated = { homeViewModel.loadDashboard(isRefresh = true) }
        )
    )
    val searchViewModel: GlobalSearchViewModel = viewModel(
        key = "search_${apiClient.normalizedBaseUrl}",
        factory = GlobalSearchViewModel.factory(
            apiClient = apiClient,
            onVaultLocked = handleVaultLocked
        )
    )
    val transfersViewModel: TransfersViewModel = viewModel(
        key = "transfers_${apiClient.normalizedBaseUrl}",
        factory = TransfersViewModel.factory(
            apiClient = apiClient,
            onVaultLocked = handleVaultLocked,
            onQueueChanged = { homeViewModel.loadDashboard(isRefresh = true) }
        )
    )
    val profileViewModel: ProfileViewModel = viewModel(
        key = "profile_${apiClient.normalizedBaseUrl}",
        factory = ProfileViewModel.factory(
            apiClient = apiClient,
            onVaultLocked = handleVaultLocked,
            onVaultStatusUpdated = onVaultStatusUpdated,
            onDrivesMutated = { homeViewModel.loadDashboard(isRefresh = true) }
        )
    )
    profileViewModelRef = profileViewModel
    val homeState by homeViewModel.state.collectAsState()
    val filesState by filesViewModel.state.collectAsState()
    val searchState by searchViewModel.state.collectAsState()
    val transfersState by transfersViewModel.state.collectAsState()
    val profileState by profileViewModel.state.collectAsState()
    val mountSummary by AndroidFuseMountManager.summary.collectAsState()
    var dismissedMountBarSig by remember { mutableStateOf<String?>(null) }

    val showHint: (String) -> Unit = { msg ->
        scope.launch {
            snackbarHostState.showSnackbar(msg)
        }
    }

    LaunchedEffect(apiClient, homeState.drives, homeState.isInitialLoading) {
        if (homeState.isInitialLoading) return@LaunchedEffect
        runCatching { apiClient.getLocalMountStatus() }.onSuccess { st ->
            AndroidFuseMountManager.refreshState(context, st.fuse.rootDir)
            AndroidFuseMountManager.syncFromStatus(st)
        }
    }

    LaunchedEffect(apiClient) {
        apiClient.vaultLockedEvents.collect {
            handleVaultLocked()
        }
    }

    LaunchedEffect(homeState.feedbackMessage) {
        val msg = homeState.feedbackMessage ?: return@LaunchedEffect
        snackbarHostState.showSnackbar(msg)
        homeViewModel.consumeFeedback()
    }

    LaunchedEffect(filesState.feedbackMessage) {
        val msg = filesState.feedbackMessage ?: return@LaunchedEffect
        snackbarHostState.showSnackbar(msg)
        filesViewModel.consumeFeedback()
    }

    LaunchedEffect(transfersState.feedbackMessage) {
        val msg = transfersState.feedbackMessage ?: return@LaunchedEffect
        snackbarHostState.showSnackbar(msg)
        transfersViewModel.consumeFeedback()
    }

    LaunchedEffect(profileState.feedbackMessage) {
        val msg = profileState.feedbackMessage ?: return@LaunchedEffect
        snackbarHostState.showSnackbar(msg)
        profileViewModel.consumeFeedback()
    }

    LaunchedEffect(pendingPairUri) {
        val uri = pendingPairUri?.takeIf { it.isNotBlank() } ?: return@LaunchedEffect
        activeOverlay = null
        showAddDriveWizard = false
        activeTab = AppTab.PROFILE
        profileViewModel.receivePendingPairUri(uri)
        onConsumePendingPairUri()
    }

    LaunchedEffect(pendingSyncMountUri) {
        val uri = pendingSyncMountUri?.takeIf { it.isNotBlank() } ?: return@LaunchedEffect
        activeOverlay = null
        showAddDriveWizard = false
        activeTab = AppTab.PROFILE
        profileViewModel.openSubPage(ProfileSubPage.SYNC_MOUNT)
    }

    val useRail = widthSizeClass != WindowWidthSizeClass.Compact
    val isExpandedWidth = widthSizeClass == WindowWidthSizeClass.Expanded
    val activeTransfersCount = homeState.summary.activeTransfersCount
    val isInLocalMountPage = activeTab == AppTab.PROFILE && profileState.subPage == ProfileSubPage.LOCAL_MOUNT
    val isOverlayVisible = activeOverlay != null || showAddDriveWizard
    // 手机端进入「我的」任意二级子页时隐藏外层顶栏，彻底根治双顶栏叠罗汉
    val showOuterTopBar = useRail || activeTab != AppTab.PROFILE || profileState.subPage == ProfileSubPage.NONE
    val topBarScrollBehavior = TopAppBarDefaults.pinnedScrollBehavior()
    val saveableStateHolder = rememberSaveableStateHolder()
    val mountBarModel = AndroidFuseMountHelpers.buildMountBarVisualModel(
        snapshot = mountSummary,
        isInLocalMountPage = isInLocalMountPage,
        isOverlayVisible = isOverlayVisible,
        dismissedSignature = dismissedMountBarSig
    )

    val hasProfileSubPage = activeTab == AppTab.PROFILE && profileState.subPage != ProfileSubPage.NONE
    BackHandler(
        enabled = activeTab != AppTab.HOME &&
            activeOverlay == null &&
            !showAddDriveWizard &&
            !hasProfileSubPage
    ) {
        activeTab = AppTab.HOME
    }

    val openGlobalSearch: () -> Unit = {
        searchViewModel.updateContext(filesState.currentDriveId, filesState.currentPath)
        filesViewModel.setSearchOpen(true)
        activeTab = AppTab.FILES
    }

    val lockNow: () -> Unit = {
        scope.launch {
            AndroidFuseMountManager.unmountAll(context)
            runCatching { apiClient.lockVault() }
            handleVaultLocked()
        }
    }

    val tabContent: @Composable (Modifier) -> Unit = { contentModifier ->
        AnimatedContent(
            targetState = activeTab,
            transitionSpec = { fadeIn(tween(180)) togetherWith fadeOut(tween(140)) },
            label = "main_tab_transition",
            modifier = contentModifier
        ) { targetTab ->
            saveableStateHolder.SaveableStateProvider(key = targetTab.route) {
                when (targetTab) {
                    AppTab.HOME -> HomeScreen(
                        state = homeState,
                        isWideLayout = useRail,
                        onRefresh = { homeViewModel.loadDashboard(isRefresh = true) },
                        onOpenDrive = { driveId, path ->
                            filesViewModel.setSearchOpen(false)
                            filesViewModel.openDirectory(driveId, path)
                            activeTab = AppTab.FILES
                        },
                        onToggleMount = { drive -> homeViewModel.toggleDriveMount(drive) },
                        onRunProbe = { homeViewModel.runHealthProbe() },
                        onOpenSearch = openGlobalSearch,
                        onOpenAlbum = {
                            activeOverlay = ActivePreviewOverlay.AlbumTimeline(
                                initialDriveId = filesState.currentDriveId,
                                initialDir = "/"
                            )
                        },
                        onOpenOfflineCache = {
                            activeTab = AppTab.PROFILE
                            profileViewModel.openSubPage(ProfileSubPage.OFFLINE_CACHE)
                        },
                        onOpenTrash = {
                            activeTab = AppTab.PROFILE
                            profileViewModel.openSubPage(ProfileSubPage.TRASH_CENTER)
                        },
                        onOpenAddDrive = { showAddDriveWizard = true },
                        onOpenTransfers = { activeTab = AppTab.TRANSFERS },
                        onOpenSystemFiles = onOpenSystemFiles,
                        onOpenLocalMount = {
                            activeTab = AppTab.PROFILE
                            profileViewModel.openSubPage(ProfileSubPage.LOCAL_MOUNT)
                        },
                        modifier = Modifier.fillMaxSize()
                    )

                    AppTab.FILES -> FilesScreen(
                        apiClient = apiClient,
                        drives = homeState.drives,
                        filesState = filesState,
                        searchState = searchState,
                        thumbnailCacheManager = thumbnailCacheManager,
                        isExpandedWidth = isExpandedWidth,
                        viewModel = filesViewModel,
                        searchViewModel = searchViewModel,
                        onOpenSystemFiles = onOpenSystemFiles,
                        onOpenAddDrive = { showAddDriveWizard = true },
                        onPinOfflineCache = { driveId, entry ->
                            val targetAccount = entry.sourceDriveId.ifBlank { driveId }
                            val targetRelPath = entry.sourcePath.ifBlank { entry.path }
                            profileViewModel.pinOfflineCacheFile(targetAccount, targetRelPath)
                        },
                        onOpenAlbum = { driveId, dir ->
                            activeOverlay = ActivePreviewOverlay.AlbumTimeline(initialDriveId = driveId, initialDir = dir)
                        },
                        onOpenFolderDiff = { driveId, dir ->
                            activeTab = AppTab.PROFILE
                            profileViewModel.openFolderDiffWithCloud(driveId, dir)
                        },
                        onOpenArchive = { driveId, entry ->
                            activeOverlay = ActivePreviewOverlay.ArchiveBrowser(driveId = driveId, entry = entry)
                        },
                        onDlnaCast = { driveId, entry ->
                            dlnaCastTarget = driveId to entry
                        },
                        onOpenPreview = { driveId, entry, allEntries ->
                            when (val kind = classifyPreviewKind(entry.name, entry.category)) {
                                PreviewKind.IMAGE -> {
                                    val images = allEntries
                                        .filter { !it.isDir && classifyPreviewKind(it.name, it.category) == PreviewKind.IMAGE }
                                        .ifEmpty { listOf(entry) }
                                    val idx = images.indexOfFirst { it.path == entry.path }.coerceAtLeast(0)
                                    activeOverlay = ActivePreviewOverlay.ImageLightbox(driveId, images, idx)
                                }

                                PreviewKind.VIDEO -> {
                                    audioController.stopAndClear()
                                    val videos = allEntries
                                        .filter { !it.isDir && classifyPreviewKind(it.name, it.category) == PreviewKind.VIDEO }
                                        .ifEmpty { listOf(entry) }
                                    val idx = videos.indexOfFirst { it.path == entry.path }.coerceAtLeast(0)
                                    activeOverlay = ActivePreviewOverlay.VideoPlayer(driveId, videos, idx)
                                }

                                PreviewKind.AUDIO -> {
                                    val tracks = allEntries
                                        .filter { !it.isDir && classifyPreviewKind(it.name, it.category) == PreviewKind.AUDIO }
                                        .ifEmpty { listOf(entry) }
                                    val idx = tracks.indexOfFirst { it.path == entry.path }.coerceAtLeast(0)
                                    audioController.playQueue(driveId, tracks, idx)
                                }

                                PreviewKind.PDF, PreviewKind.MARKDOWN, PreviewKind.TEXT -> {
                                    activeOverlay = ActivePreviewOverlay.DocumentPreview(
                                        driveId = driveId,
                                        entry = entry,
                                        kind = kind,
                                        readOnly = filesState.readOnly
                                    )
                                }

                                PreviewKind.UNSUPPORTED -> {
                                    filesViewModel.showActionSheet(entry)
                                }
                            }
                        },
                        modifier = Modifier.fillMaxSize()
                    )

                    AppTab.TRANSFERS -> TransfersScreen(
                        state = transfersState,
                        drives = homeState.drives,
                        viewModel = transfersViewModel,
                        onOpenAddDrive = { showAddDriveWizard = true },
                        onOpenOneWayBackup = {
                            activeTab = AppTab.PROFILE
                            profileViewModel.openSubPage(ProfileSubPage.ONE_WAY_BACKUP)
                        },
                        onOpenTwoWaySync = {
                            activeTab = AppTab.PROFILE
                            profileViewModel.openSubPage(ProfileSubPage.TWO_WAY_SYNC)
                        },
                        isWideLayout = isExpandedWidth,
                        modifier = Modifier.fillMaxSize()
                    )

                    AppTab.PROFILE -> ProfileScreen(
                        apiClient = apiClient,
                        state = profileState,
                        vaultStatus = vaultStatus,
                        preflight = homeState.preflight,
                        drives = homeState.drives,
                        uiPrefs = uiPrefs,
                        plainCacheBytes = cacheSizes.first,
                        cryptCacheBytes = cacheSizes.second,
                        viewModel = profileViewModel,
                        onThemeModeChange = onThemeModeChange,
                        onDynamicColorChange = onDynamicColorChange,
                        onOpenSystemFiles = onOpenSystemFiles,
                        onOpenTempShareDrive = { shareDriveId ->
                            profileViewModel.openSubPage(ProfileSubPage.NONE)
                            filesViewModel.setSearchOpen(false)
                            filesViewModel.openDirectory(shareDriveId, "/")
                            activeTab = AppTab.FILES
                        },
                        onClearAllCache = {
                            thumbnailCacheManager.clearAllCaches()
                            cacheSizes = thumbnailCacheManager.cacheSizeBytes()
                            showHint("已清空全部缩略图与临时预览缓存")
                        },
                        onLockVault = lockNow,
                        onCoreVaultLocked = handleVaultLocked,
                        onDrivesMutated = {
                            homeViewModel.loadDashboard(isRefresh = true)
                            transfersViewModel.refreshQueueOnly()
                        },
                        onShowHint = showHint,
                        pendingSyncMountUri = pendingSyncMountUri,
                        onConsumePendingSyncMountUri = onConsumePendingSyncMountUri,
                        isWideLayout = isExpandedWidth,
                        modifier = Modifier.fillMaxSize()
                    )
                }
            }
        }
    }

    val topBar: @Composable () -> Unit = {
        if (showOuterTopBar) {
            TopAppBar(
                title = {
                    Text(
                        text = if (activeTab == AppTab.HOME) "RockPan" else activeTab.label,
                        style = MaterialTheme.typography.titleLarge
                    )
                },
                actions = {
                    if (activeTab == AppTab.HOME) {
                        IconButton(onClick = {
                            activeTab = AppTab.PROFILE
                            profileViewModel.openSubPage(ProfileSubPage.SYNC_MOUNT)
                        }) {
                            Icon(Icons.Outlined.QrCodeScanner, contentDescription = "扫码同步网盘")
                        }
                        IconButton(onClick = openGlobalSearch) {
                            Icon(Icons.Outlined.Search, contentDescription = "跨盘搜索")
                        }
                        if (vaultStatus.hasMasterPassword) {
                            IconButton(onClick = lockNow) {
                                Icon(Icons.Outlined.Lock, contentDescription = "锁定保险箱")
                            }
                        }
                    } else if (activeTab == AppTab.PROFILE && profileState.subPage == ProfileSubPage.NONE) {
                        // 首页 / 文件 / 传输均已有下拉刷新，仅在「我的」概览保留轻量化刷新入口
                        IconButton(onClick = {
                            cacheSizes = thumbnailCacheManager.cacheSizeBytes()
                            profileViewModel.refreshOverview()
                        }) {
                            Icon(Icons.Outlined.Refresh, contentDescription = "刷新状态")
                        }
                    }
                },
                scrollBehavior = topBarScrollBehavior,
                colors = TopAppBarDefaults.topAppBarColors(
                    containerColor = MaterialTheme.colorScheme.background,
                    scrolledContainerColor = MaterialTheme.colorScheme.surfaceContainerLow
                )
            )
        }
    }

    val bottomAccessoryBar: @Composable () -> Unit = {
        UnifiedBottomAccessoryBar(
            mountModel = mountBarModel,
            audioState = audioState,
            showAudio = activeOverlay !is ActivePreviewOverlay.VideoPlayer,
            onOpenLocalMount = {
                activeTab = AppTab.PROFILE
                profileViewModel.openSubPage(ProfileSubPage.LOCAL_MOUNT)
            },
            onDismissMount = { mountBarModel?.let { dismissedMountBarSig = it.signature } },
            onExpandAudio = { audioController.setSheetExpanded(true) },
            onToggleAudioPlayPause = { audioController.togglePlayPause() },
            onSkipAudioNext = { audioController.skipNext() },
            onCloseAudio = { audioController.stopAndClear() }
        )
    }

    val tabIcon: @Composable (AppTab, Boolean) -> Unit = { tab, selected ->
        if (tab == AppTab.TRANSFERS && activeTransfersCount > 0) {
            BadgedBox(
                badge = {
                    Badge {
                        Text(if (activeTransfersCount > 99) "99+" else activeTransfersCount.toString())
                    }
                }
            ) {
                Icon(
                    imageVector = if (selected) tab.selectedIcon else tab.unselectedIcon,
                    contentDescription = tab.label
                )
            }
        } else {
            Icon(
                imageVector = if (selected) tab.selectedIcon else tab.unselectedIcon,
                contentDescription = tab.label
            )
        }
    }

    Box(modifier = Modifier.fillMaxSize()) {
        if (useRail) {
            Row(modifier = Modifier.fillMaxSize()) {
                NavigationRail(
                    containerColor = MaterialTheme.colorScheme.surfaceContainerLow
                ) {
                    Spacer(modifier = Modifier.height(16.dp))
                    AppTab.entries.forEach { tab ->
                        val selected = activeTab == tab
                        NavigationRailItem(
                            selected = selected,
                            onClick = { activeTab = tab },
                            icon = { tabIcon(tab, selected) },
                            label = { Text(tab.label) }
                        )
                    }
                }
                Scaffold(
                    modifier = Modifier.nestedScroll(topBarScrollBehavior.nestedScrollConnection),
                    contentWindowInsets = WindowInsets.safeDrawing,
                    topBar = topBar,
                    snackbarHost = { SnackbarHost(snackbarHostState) },
                    bottomBar = bottomAccessoryBar
                ) { innerPadding ->
                    tabContent(Modifier.padding(innerPadding))
                }
            }
        } else {
            Scaffold(
                modifier = Modifier.nestedScroll(topBarScrollBehavior.nestedScrollConnection),
                contentWindowInsets = WindowInsets.safeDrawing,
                topBar = topBar,
                snackbarHost = { SnackbarHost(snackbarHostState) },
                bottomBar = {
                    Column {
                        bottomAccessoryBar()
                        HorizontalDivider(color = MaterialTheme.colorScheme.outlineVariant)
                        NavigationBar(
                            containerColor = MaterialTheme.colorScheme.surface,
                            tonalElevation = 0.dp
                        ) {
                            AppTab.entries.forEach { tab ->
                                val selected = activeTab == tab
                                NavigationBarItem(
                                    selected = selected,
                                    onClick = { activeTab = tab },
                                    icon = { tabIcon(tab, selected) },
                                    label = { Text(tab.label) }
                                )
                            }
                        }
                    }
                }
            ) { innerPadding ->
                tabContent(Modifier.padding(innerPadding))
            }
        }

        if (audioState.isSheetExpanded && audioState.hasActiveTrack) {
            AudioPlayerSheet(
                state = audioState,
                onDismiss = { audioController.setSheetExpanded(false) },
                onTogglePlayPause = { audioController.togglePlayPause() },
                onSeekTo = { audioController.seekTo(it) },
                onSkipPrevious = { audioController.skipPrevious() },
                onSkipNext = { audioController.skipNext() },
                onCycleSpeed = { audioController.cycleSpeed() },
                onSelectQueueItem = { audioController.playQueueItem(it) },
                onOpenExternal = { track -> filesViewModel.openExternal(context, track) },
                onStopAndClose = { audioController.stopAndClear() }
            )
        }

        when (val overlay = activeOverlay) {
            is ActivePreviewOverlay.ImageLightbox -> {
                ImageLightboxScreen(
                    driveId = overlay.driveId,
                    images = overlay.images,
                    initialIndex = overlay.initialIndex,
                    apiClient = apiClient,
                    thumbnailCacheManager = thumbnailCacheManager,
                    onClose = { activeOverlay = null },
                    onDownload = { entry -> filesViewModel.downloadEntries(context, listOf(entry)) },
                    onOpenExternal = { entry -> filesViewModel.openExternal(context, entry) },
                    onVaultLocked = handleVaultLocked
                )
            }

            is ActivePreviewOverlay.VideoPlayer -> {
                VideoPlayerScreen(
                    driveId = overlay.driveId,
                    videos = overlay.videos,
                    initialIndex = overlay.initialIndex,
                    apiClient = apiClient,
                    inPictureInPictureMode = inPictureInPictureMode,
                    onEnterPiP = onEnterPiP,
                    onClose = { activeOverlay = null },
                    onVaultLocked = handleVaultLocked,
                    onOpenExternal = { entry -> filesViewModel.openExternal(context, entry) }
                )
            }

            is ActivePreviewOverlay.DocumentPreview -> {
                DocumentPreviewScreen(
                    driveId = overlay.driveId,
                    entry = overlay.entry,
                    previewKind = overlay.kind,
                    readOnly = overlay.readOnly,
                    apiClient = apiClient,
                    thumbnailCacheManager = thumbnailCacheManager,
                    onClose = { activeOverlay = null },
                    onVaultLocked = handleVaultLocked,
                    onDownload = { entry -> filesViewModel.downloadEntries(context, listOf(entry)) },
                    onOpenExternal = { entry -> filesViewModel.openExternal(context, entry) },
                    onFileSaved = { filesViewModel.refresh() }
                )
            }

            is ActivePreviewOverlay.AlbumTimeline -> {
                AlbumTimelineScreen(
                    drives = homeState.drives,
                    initialDriveId = overlay.initialDriveId,
                    initialDir = overlay.initialDir,
                    apiClient = apiClient,
                    thumbnailCacheManager = thumbnailCacheManager,
                    isWideLayout = isExpandedWidth,
                    onClose = { activeOverlay = null },
                    onVaultLocked = handleVaultLocked,
                    onDownload = { entry -> filesViewModel.downloadEntries(context, listOf(entry)) },
                    onOpenExternal = { entry -> filesViewModel.openExternal(context, entry) }
                )
            }

            is ActivePreviewOverlay.ArchiveBrowser -> {
                ArchiveBrowserScreen(
                    driveId = overlay.driveId,
                    entry = overlay.entry,
                    drives = homeState.drives,
                    apiClient = apiClient,
                    thumbnailCacheManager = thumbnailCacheManager,
                    onClose = { activeOverlay = null },
                    onVaultLocked = handleVaultLocked,
                    onExtracted = { filesViewModel.refresh() },
                    onFeedback = showHint
                )
            }

            null -> Unit
        }

        val castReq = dlnaCastTarget
        if (castReq != null) {
            DlnaCastSheet(
                driveId = castReq.first,
                entry = castReq.second,
                apiClient = apiClient,
                onVaultLocked = {
                    dlnaCastTarget = null
                    handleVaultLocked()
                },
                onFeedback = showHint,
                onDismiss = { dlnaCastTarget = null }
            )
        }

        if (showAddDriveWizard) {
            AddDriveScreen(
                apiClient = apiClient,
                isWideLayout = useRail,
                deepLinkEvents = deepLinkEvents,
                onClose = { showAddDriveWizard = false },
                onConnected = { result ->
                    showAddDriveWizard = false
                    homeViewModel.loadDashboard(isRefresh = true)
                    filesViewModel.refresh()
                    val msg = if (result.mountedLetter.isNotBlank()) {
                        "${result.driverName} 已连接并挂载至 ${result.mountedLetter}"
                    } else {
                        "${result.driverName} 已安全连接"
                    }
                    showHint(msg)
                },
                onVaultLocked = handleVaultLocked,
                onOpenSyncMount = {
                    showAddDriveWizard = false
                    activeTab = AppTab.PROFILE
                    profileViewModel.openSubPage(ProfileSubPage.SYNC_MOUNT)
                },
                onBackupImported = { summary ->
                    showAddDriveWizard = false
                    homeViewModel.loadDashboard(isRefresh = true)
                    filesViewModel.refresh()
                    showHint("已导入 ${summary.accountsRestored} 个网盘账号、${summary.mountsRestored} 个挂载点")
                }
            )
        }
    }
}
