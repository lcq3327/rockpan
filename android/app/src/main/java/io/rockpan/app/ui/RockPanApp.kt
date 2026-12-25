package io.rockpan.app.ui

import android.net.Uri
import android.os.Build
import androidx.compose.animation.AnimatedContent
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.animation.togetherWith
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.safeDrawing
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.Folder
import androidx.compose.material.icons.filled.Home
import androidx.compose.material.icons.filled.Person
import androidx.compose.material.icons.filled.SwapVert
import androidx.compose.material.icons.outlined.CleaningServices
import androidx.compose.material.icons.outlined.Folder
import androidx.compose.material.icons.outlined.FolderOpen
import androidx.compose.material.icons.outlined.Home
import androidx.compose.material.icons.outlined.Lock
import androidx.compose.material.icons.outlined.Person
import androidx.compose.material.icons.outlined.Refresh
import androidx.compose.material.icons.outlined.Search
import androidx.compose.material.icons.outlined.SwapVert
import androidx.compose.material3.Badge
import androidx.compose.material3.BadgedBox
import androidx.compose.material3.Button
import androidx.compose.material3.Card
import androidx.compose.material3.CardDefaults
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.ListItem
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.NavigationBar
import androidx.compose.material3.NavigationBarItem
import androidx.compose.material3.NavigationRail
import androidx.compose.material3.NavigationRailItem
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.Scaffold
import androidx.compose.material3.SegmentedButton
import androidx.compose.material3.SegmentedButtonDefaults
import androidx.compose.material3.SingleChoiceSegmentedButtonRow
import androidx.compose.material3.SnackbarHost
import androidx.compose.material3.SnackbarHostState
import androidx.compose.material3.Surface
import androidx.compose.material3.Switch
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
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.lifecycle.viewmodel.compose.viewModel
import io.rockpan.app.data.api.RockPanApiClient
import io.rockpan.app.data.cache.ThumbnailCacheManager
import io.rockpan.app.data.model.DriveFileEntryDto
import io.rockpan.app.data.model.PreflightResponseDto
import io.rockpan.app.data.model.VaultStatusDto
import io.rockpan.app.data.prefs.AppPreferences
import io.rockpan.app.data.prefs.ThemeMode
import io.rockpan.app.data.prefs.UiPreferences
import io.rockpan.app.ui.components.RockPanEmptyView
import io.rockpan.app.ui.components.RockPanErrorView
import io.rockpan.app.ui.components.RockPanLoadingView
import io.rockpan.app.ui.screens.VaultUnlockScreen
import io.rockpan.app.ui.screens.adddrive.AddDriveScreen
import io.rockpan.app.ui.screens.files.FileBrowserViewModel
import io.rockpan.app.ui.screens.files.FilesScreen
import io.rockpan.app.ui.screens.files.GlobalSearchViewModel
import io.rockpan.app.ui.screens.home.HomeScreen
import io.rockpan.app.ui.screens.home.HomeViewModel
import io.rockpan.app.ui.screens.preview.AudioMiniBar
import io.rockpan.app.ui.screens.preview.AudioPlayerController
import io.rockpan.app.ui.screens.preview.AudioPlayerSheet
import io.rockpan.app.ui.screens.preview.DocumentPreviewScreen
import io.rockpan.app.ui.screens.preview.ImageLightboxScreen
import io.rockpan.app.ui.screens.preview.PreviewKind
import io.rockpan.app.ui.screens.preview.VideoPlayerScreen
import io.rockpan.app.ui.screens.preview.classifyPreviewKind
import io.rockpan.app.ui.theme.TabularNumberStyle
import io.rockpan.app.utils.formatByteSize
import io.rockpan.app.utils.formatTransferRate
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
    onVaultLocked: () -> Unit,
    onThemeModeChange: (ThemeMode) -> Unit,
    onDynamicColorChange: (Boolean) -> Unit,
    onOpenSystemFiles: () -> Unit,
    inPictureInPictureMode: Boolean = false,
    onEnterPiP: () -> Unit = {},
    deepLinkEvents: SharedFlow<Uri> = remember { MutableSharedFlow() }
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
                val scope = rememberCoroutineScope()
                var submitting by remember { mutableStateOf(false) }
                var unlockError by remember { mutableStateOf<String?>(null) }

                VaultUnlockScreen(
                    isSubmitting = submitting,
                    errorMessage = unlockError,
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
                    onThemeModeChange = onThemeModeChange,
                    onDynamicColorChange = onDynamicColorChange,
                    onOpenSystemFiles = onOpenSystemFiles,
                    inPictureInPictureMode = inPictureInPictureMode,
                    onEnterPiP = onEnterPiP,
                    deepLinkEvents = deepLinkEvents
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
    onThemeModeChange: (ThemeMode) -> Unit,
    onDynamicColorChange: (Boolean) -> Unit,
    onOpenSystemFiles: () -> Unit,
    inPictureInPictureMode: Boolean,
    onEnterPiP: () -> Unit,
    deepLinkEvents: SharedFlow<Uri>
) {
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    val snackbarHostState = remember { SnackbarHostState() }
    var activeTab by remember { mutableStateOf(AppTab.HOME) }
    var cacheSizes by remember { mutableStateOf(thumbnailCacheManager.cacheSizeBytes()) }
    var activeOverlay by remember { mutableStateOf<ActivePreviewOverlay?>(null) }
    var showAddDriveWizard by remember { mutableStateOf(false) }
    var audioControllerRef by remember { mutableStateOf<AudioPlayerController?>(null) }

    val handleVaultLocked: () -> Unit = remember(thumbnailCacheManager, onVaultLocked) {
        {
            audioControllerRef?.stopAndClear()
            activeOverlay = null
            showAddDriveWizard = false
            thumbnailCacheManager.clearCryptCache()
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
    val homeState by homeViewModel.state.collectAsState()
    val filesState by filesViewModel.state.collectAsState()
    val searchState by searchViewModel.state.collectAsState()

    val showHint: (String) -> Unit = { msg ->
        scope.launch {
            snackbarHostState.showSnackbar(msg)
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

    val useRail = widthSizeClass != WindowWidthSizeClass.Compact
    val isExpandedWidth = widthSizeClass == WindowWidthSizeClass.Expanded
    val activeTransfersCount = homeState.summary.activeTransfersCount

    val openGlobalSearch: () -> Unit = {
        searchViewModel.updateContext(filesState.currentDriveId, filesState.currentPath)
        filesViewModel.setSearchOpen(true)
        activeTab = AppTab.FILES
    }

    val lockNow: () -> Unit = {
        scope.launch {
            runCatching { apiClient.lockVault() }
            handleVaultLocked()
        }
    }

    val tabContent: @Composable (Modifier) -> Unit = { contentModifier ->
        when (activeTab) {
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
                onOpenAddDrive = { showAddDriveWizard = true },
                onOpenTransfers = { activeTab = AppTab.TRANSFERS },
                onOpenSystemFiles = onOpenSystemFiles,
                modifier = contentModifier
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
                modifier = contentModifier
            )

            AppTab.TRANSFERS -> TransfersStarterScreen(
                activeCount = homeState.summary.activeTransfersCount,
                downloadBps = homeState.summary.totalDownloadBps,
                uploadBps = homeState.summary.totalUploadBps,
                onRefresh = { homeViewModel.loadDashboard(isRefresh = true) },
                modifier = contentModifier
            )

            AppTab.PROFILE -> ProfileStarterScreen(
                vaultStatus = vaultStatus,
                preflight = homeState.preflight,
                uiPrefs = uiPrefs,
                plainCacheBytes = cacheSizes.first,
                cryptCacheBytes = cacheSizes.second,
                onThemeModeChange = onThemeModeChange,
                onDynamicColorChange = onDynamicColorChange,
                onOpenSystemFiles = onOpenSystemFiles,
                onClearAllCache = {
                    thumbnailCacheManager.clearAllCaches()
                    cacheSizes = thumbnailCacheManager.cacheSizeBytes()
                    showHint("已清空全部缩略图缓存")
                },
                onLockVault = lockNow,
                modifier = contentModifier
            )
        }
    }

    val topBar: @Composable () -> Unit = {
        TopAppBar(
            title = {
                Text(if (activeTab == AppTab.HOME) "RockPan" else activeTab.label)
            },
            actions = {
                if (activeTab == AppTab.HOME) {
                    IconButton(onClick = openGlobalSearch) {
                        Icon(Icons.Outlined.Search, contentDescription = "跨盘搜索")
                    }
                    if (vaultStatus.hasMasterPassword) {
                        IconButton(onClick = lockNow) {
                            Icon(Icons.Outlined.Lock, contentDescription = "锁定保险箱")
                        }
                    }
                }
                IconButton(onClick = {
                    if (activeTab == AppTab.FILES) {
                        filesViewModel.refresh()
                    } else {
                        homeViewModel.loadDashboard(isRefresh = true)
                    }
                }) {
                    Icon(Icons.Outlined.Refresh, contentDescription = "刷新状态")
                }
            },
            colors = TopAppBarDefaults.topAppBarColors(
                containerColor = MaterialTheme.colorScheme.background
            )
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
                    contentWindowInsets = WindowInsets.safeDrawing,
                    topBar = topBar,
                    snackbarHost = { SnackbarHost(snackbarHostState) },
                    bottomBar = {
                        if (audioState.hasActiveTrack && activeOverlay !is ActivePreviewOverlay.VideoPlayer) {
                            AudioMiniBar(
                                state = audioState,
                                onExpand = { audioController.setSheetExpanded(true) },
                                onTogglePlayPause = { audioController.togglePlayPause() },
                                onSkipNext = { audioController.skipNext() },
                                onClose = { audioController.stopAndClear() }
                            )
                        }
                    }
                ) { innerPadding ->
                    tabContent(Modifier.padding(innerPadding))
                }
            }
        } else {
            Scaffold(
                contentWindowInsets = WindowInsets.safeDrawing,
                topBar = topBar,
                snackbarHost = { SnackbarHost(snackbarHostState) },
                bottomBar = {
                    Column {
                        if (audioState.hasActiveTrack && activeOverlay !is ActivePreviewOverlay.VideoPlayer) {
                            AudioMiniBar(
                                state = audioState,
                                onExpand = { audioController.setSheetExpanded(true) },
                                onTogglePlayPause = { audioController.togglePlayPause() },
                                onSkipNext = { audioController.skipNext() },
                                onClose = { audioController.stopAndClear() }
                            )
                        }
                        NavigationBar(
                            containerColor = MaterialTheme.colorScheme.surfaceContainer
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
                    onOpenExternal = { entry -> filesViewModel.openExternal(context, entry) }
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

            null -> Unit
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
                onVaultLocked = handleVaultLocked
            )
        }
    }
}

@Composable
private fun TransfersStarterScreen(
    activeCount: Int,
    downloadBps: Long,
    uploadBps: Long,
    onRefresh: () -> Unit,
    modifier: Modifier = Modifier
) {
    val subtitle = if (activeCount > 0) {
        "当前有 $activeCount 个活跃传输任务（↓ ${formatTransferRate(downloadBps)} · ↑ ${formatTransferRate(uploadBps)}）；完整断点队列、仅 Wi-Fi 限速与相册备份管理页将在 A1-05 交付。"
    } else {
        "当前无活跃传输任务；断点队列、仅 Wi-Fi 限速与自动相册备份管理页将在 A1-05 完整落地。"
    }
    RockPanEmptyView(
        title = "传输中心与相册备份",
        subtitle = subtitle,
        icon = Icons.Outlined.SwapVert,
        actionLabel = "刷新状态",
        onAction = onRefresh,
        modifier = modifier
    )
}

@Composable
private fun ProfileStarterScreen(
    vaultStatus: VaultStatusDto,
    preflight: PreflightResponseDto?,
    uiPrefs: UiPreferences,
    plainCacheBytes: Long,
    cryptCacheBytes: Long,
    onThemeModeChange: (ThemeMode) -> Unit,
    onDynamicColorChange: (Boolean) -> Unit,
    onOpenSystemFiles: () -> Unit,
    onClearAllCache: () -> Unit,
    onLockVault: () -> Unit,
    modifier: Modifier = Modifier
) {
    LazyColumn(
        modifier = modifier.fillMaxSize(),
        contentPadding = PaddingValues(16.dp),
        verticalArrangement = Arrangement.spacedBy(12.dp)
    ) {
        item {
            Card(
                shape = MaterialTheme.shapes.large,
                colors = CardDefaults.cardColors(containerColor = MaterialTheme.colorScheme.surface)
            ) {
                Column(modifier = Modifier.padding(16.dp)) {
                    Text("外观与主题", style = MaterialTheme.typography.titleMedium)
                    Spacer(modifier = Modifier.height(12.dp))
                    SingleChoiceSegmentedButtonRow(modifier = Modifier.fillMaxWidth()) {
                        val options = listOf(
                            ThemeMode.SYSTEM to "跟随系统",
                            ThemeMode.LIGHT to "浅色",
                            ThemeMode.DARK to "深色"
                        )
                        options.forEachIndexed { index, (mode, label) ->
                            SegmentedButton(
                                shape = SegmentedButtonDefaults.itemShape(
                                    index = index,
                                    count = options.size
                                ),
                                onClick = { onThemeModeChange(mode) },
                                selected = uiPrefs.themeMode == mode
                            ) {
                                Text(label, maxLines = 1, overflow = TextOverflow.Ellipsis)
                            }
                        }
                    }
                    if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.S) {
                        Spacer(modifier = Modifier.height(12.dp))
                        Row(
                            modifier = Modifier.fillMaxWidth(),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.SpaceBetween
                        ) {
                            Column(modifier = Modifier.weight(1f)) {
                                Text("动态取色（Android 12+）", style = MaterialTheme.typography.bodyLarge)
                                Text(
                                    "关闭时默认使用 RockPan 品牌蓝",
                                    style = MaterialTheme.typography.bodyMedium,
                                    color = MaterialTheme.colorScheme.onSurfaceVariant
                                )
                            }
                            Switch(
                                checked = uiPrefs.dynamicColorEnabled,
                                onCheckedChange = onDynamicColorChange
                            )
                        }
                    }
                }
            }
        }

        item {
            Card(
                shape = MaterialTheme.shapes.large,
                colors = CardDefaults.cardColors(containerColor = MaterialTheme.colorScheme.surface)
            ) {
                Column {
                    ListItem(
                        headlineContent = { Text("系统文件挂载（SAF）") },
                        supportingContent = { Text("打开系统文件管理器直接读写网盘") },
                        leadingContent = { Icon(Icons.Outlined.FolderOpen, contentDescription = null) },
                        modifier = Modifier.fillMaxWidth()
                    )
                    Row(modifier = Modifier.padding(start = 16.dp, end = 16.dp, bottom = 12.dp)) {
                        OutlinedButton(onClick = onOpenSystemFiles) {
                            Text("打开系统文件")
                        }
                    }
                    HorizontalDivider()
                    ListItem(
                        headlineContent = { Text("缩略图私有缓存") },
                        supportingContent = {
                            Text(
                                "普通 ${formatByteSize(plainCacheBytes)} · 加密区 ${formatByteSize(cryptCacheBytes)}",
                                style = MaterialTheme.typography.bodyMedium.merge(TabularNumberStyle)
                            )
                        },
                        leadingContent = { Icon(Icons.Outlined.CleaningServices, contentDescription = null) }
                    )
                    Row(modifier = Modifier.padding(start = 16.dp, end = 16.dp, bottom = 12.dp)) {
                        OutlinedButton(onClick = onClearAllCache) {
                            Text("清空全部缓存")
                        }
                    }
                    if (vaultStatus.hasMasterPassword) {
                        HorizontalDivider()
                        ListItem(
                            headlineContent = { Text("锁定保险箱") },
                            supportingContent = { Text("锁定时将自动清空加密区缩略图缓存") },
                            leadingContent = { Icon(Icons.Outlined.Lock, contentDescription = null) }
                        )
                        Row(modifier = Modifier.padding(start = 16.dp, end = 16.dp, bottom = 12.dp)) {
                            Button(onClick = onLockVault) {
                                Text("立即锁定")
                            }
                        }
                    }
                }
            }
        }

        item {
            Box(
                modifier = Modifier
                    .fillMaxWidth()
                    .padding(vertical = 8.dp),
                contentAlignment = Alignment.Center
            ) {
                val ver = preflight?.appVersion?.takeIf { it.isNotBlank() } ?: vaultStatus.appVersion.ifBlank { "dev" }
                Text(
                    text = "RockPan 纯原生 Compose ($ver) · Go JNI 内核",
                    style = MaterialTheme.typography.labelMedium,
                    color = MaterialTheme.colorScheme.onSurfaceVariant
                )
            }
        }
    }
}
