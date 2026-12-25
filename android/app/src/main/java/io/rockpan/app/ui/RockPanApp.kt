package io.rockpan.app.ui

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
import androidx.compose.foundation.lazy.items
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.Cloud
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
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.lifecycle.viewmodel.compose.viewModel
import io.rockpan.app.data.api.RockPanApiClient
import io.rockpan.app.data.cache.ThumbnailCacheManager
import io.rockpan.app.data.model.DriveEntityDto
import io.rockpan.app.data.model.PreflightResponseDto
import io.rockpan.app.data.model.VaultStatusDto
import io.rockpan.app.data.prefs.ThemeMode
import io.rockpan.app.data.prefs.UiPreferences
import io.rockpan.app.ui.components.RockPanEmptyView
import io.rockpan.app.ui.components.RockPanErrorView
import io.rockpan.app.ui.components.RockPanLoadingView
import io.rockpan.app.ui.screens.VaultUnlockScreen
import io.rockpan.app.ui.screens.home.HomeScreen
import io.rockpan.app.ui.screens.home.HomeViewModel
import io.rockpan.app.ui.theme.TabularNumberStyle
import io.rockpan.app.utils.formatByteSize
import io.rockpan.app.utils.formatTransferRate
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

@Composable
fun RockPanApp(
    bootState: CoreBootState,
    widthSizeClass: WindowWidthSizeClass,
    uiPrefs: UiPreferences,
    thumbnailCacheManager: ThumbnailCacheManager,
    onRetryBoot: () -> Unit,
    onVaultUnlocked: (VaultStatusDto) -> Unit,
    onVaultLocked: () -> Unit,
    onThemeModeChange: (ThemeMode) -> Unit,
    onDynamicColorChange: (Boolean) -> Unit,
    onOpenSystemFiles: () -> Unit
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
                    thumbnailCacheManager = thumbnailCacheManager,
                    onVaultLocked = onVaultLocked,
                    onThemeModeChange = onThemeModeChange,
                    onDynamicColorChange = onDynamicColorChange,
                    onOpenSystemFiles = onOpenSystemFiles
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
    thumbnailCacheManager: ThumbnailCacheManager,
    onVaultLocked: () -> Unit,
    onThemeModeChange: (ThemeMode) -> Unit,
    onDynamicColorChange: (Boolean) -> Unit,
    onOpenSystemFiles: () -> Unit
) {
    val scope = rememberCoroutineScope()
    val snackbarHostState = remember { SnackbarHostState() }
    var activeTab by remember { mutableStateOf(AppTab.HOME) }
    var selectedDriveContext by remember { mutableStateOf<Pair<String, String>?>(null) }
    var cacheSizes by remember { mutableStateOf(thumbnailCacheManager.cacheSizeBytes()) }

    val handleVaultLocked: () -> Unit = remember(thumbnailCacheManager, onVaultLocked) {
        {
            thumbnailCacheManager.clearCryptCache()
            onVaultLocked()
        }
    }

    val homeViewModel: HomeViewModel = viewModel(
        key = apiClient.normalizedBaseUrl,
        factory = HomeViewModel.factory(
            apiClient = apiClient,
            onVaultLocked = handleVaultLocked
        )
    )
    val homeState by homeViewModel.state.collectAsState()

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

    val useRail = widthSizeClass != WindowWidthSizeClass.Compact
    val activeTransfersCount = homeState.summary.activeTransfersCount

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
                    selectedDriveContext = driveId to path
                    activeTab = AppTab.FILES
                },
                onToggleMount = { drive -> homeViewModel.toggleDriveMount(drive) },
                onRunProbe = { homeViewModel.runHealthProbe() },
                onOpenSearch = { showHint("跨盘全局搜索将在 A1-02 卡片接入") },
                onOpenAddDrive = { showHint("13 盘完整添加向导将在 A1-04 卡片接入") },
                onOpenTransfers = { activeTab = AppTab.TRANSFERS },
                onOpenSystemFiles = onOpenSystemFiles,
                modifier = contentModifier
            )

            AppTab.FILES -> FilesStarterScreen(
                drives = homeState.drives,
                selectedDriveContext = selectedDriveContext,
                loading = homeState.isInitialLoading,
                error = homeState.errorMessage,
                onRefresh = { homeViewModel.loadDashboard(isRefresh = true) },
                onOpenSystemFiles = onOpenSystemFiles,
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
                    IconButton(onClick = { showHint("跨盘全局搜索将在 A1-02 卡片接入") }) {
                        Icon(Icons.Outlined.Search, contentDescription = "跨盘搜索")
                    }
                    if (vaultStatus.hasMasterPassword) {
                        IconButton(onClick = lockNow) {
                            Icon(Icons.Outlined.Lock, contentDescription = "锁定保险箱")
                        }
                    }
                }
                IconButton(onClick = { homeViewModel.loadDashboard(isRefresh = true) }) {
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
                snackbarHost = { SnackbarHost(snackbarHostState) }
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
        ) { innerPadding ->
            tabContent(Modifier.padding(innerPadding))
        }
    }
}

@Composable
private fun FilesStarterScreen(
    drives: List<DriveEntityDto>,
    selectedDriveContext: Pair<String, String>?,
    loading: Boolean,
    error: String?,
    onRefresh: () -> Unit,
    onOpenSystemFiles: () -> Unit,
    modifier: Modifier = Modifier
) {
    if (loading && drives.isEmpty()) {
        RockPanLoadingView(message = "正在加载网盘列表...", modifier = modifier)
        return
    }
    if (error != null && drives.isEmpty()) {
        RockPanErrorView(message = error, onRetry = onRefresh, modifier = modifier)
        return
    }
    if (drives.isEmpty()) {
        RockPanEmptyView(
            title = "暂无可浏览网盘",
            subtitle = "完整原生目录浏览、列表/网格切换与上传下载将在 A1-02 交付；你也可先打开系统文件管理器（SAF）。",
            actionLabel = "打开系统文件（SAF）",
            onAction = onOpenSystemFiles,
            modifier = modifier
        )
        return
    }
    LazyColumn(
        modifier = modifier.fillMaxSize(),
        contentPadding = PaddingValues(16.dp),
        verticalArrangement = Arrangement.spacedBy(10.dp)
    ) {
        if (selectedDriveContext != null) {
            item(key = "selected_hint") {
                val targetDrive = drives.firstOrNull { it.id == selectedDriveContext.first }
                val targetLabel = targetDrive?.name?.ifBlank { targetDrive.driverTitle } ?: selectedDriveContext.first
                Surface(
                    shape = MaterialTheme.shapes.medium,
                    color = MaterialTheme.colorScheme.secondaryContainer,
                    modifier = Modifier.fillMaxWidth()
                ) {
                    Text(
                        text = "已定位：$targetLabel · ${selectedDriveContext.second}（完整目录视图将在 A1-02 展开）",
                        style = MaterialTheme.typography.bodyMedium,
                        color = MaterialTheme.colorScheme.onSecondaryContainer,
                        modifier = Modifier.padding(horizontal = 14.dp, vertical = 10.dp)
                    )
                }
            }
        }
        items(drives, key = { it.id }) { drive ->
            val label = drive.name.ifBlank { drive.driverTitle.ifBlank { drive.driver } }
            val statusText = when {
                drive.isUnionPool -> "合并池"
                drive.mounted -> "已挂载"
                drive.status.isNotBlank() -> drive.status
                else -> "未挂载"
            }
            Card(
                onClick = onOpenSystemFiles,
                shape = MaterialTheme.shapes.large,
                colors = CardDefaults.cardColors(containerColor = MaterialTheme.colorScheme.surface),
                modifier = Modifier.fillMaxWidth()
            ) {
                Row(
                    modifier = Modifier.padding(16.dp),
                    verticalAlignment = Alignment.CenterVertically
                ) {
                    Surface(
                        shape = MaterialTheme.shapes.medium,
                        color = MaterialTheme.colorScheme.primaryContainer,
                        modifier = Modifier.size(44.dp)
                    ) {
                        Icon(
                            imageVector = Icons.Filled.Cloud,
                            contentDescription = null,
                            tint = MaterialTheme.colorScheme.onPrimaryContainer,
                            modifier = Modifier.padding(10.dp)
                        )
                    }
                    Spacer(modifier = Modifier.width(12.dp))
                    Column(modifier = Modifier.weight(1f)) {
                        Text(
                            text = label,
                            style = MaterialTheme.typography.titleMedium,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis
                        )
                        Spacer(modifier = Modifier.height(2.dp))
                        val quotaText = if (drive.quota.total > 0L) {
                            "${formatByteSize(drive.quota.used)} / ${formatByteSize(drive.quota.total)}"
                        } else {
                            drive.driverTitle.ifBlank { drive.driver }
                        }
                        Text(
                            text = "$statusText · $quotaText",
                            style = MaterialTheme.typography.bodyMedium.merge(TabularNumberStyle),
                            color = MaterialTheme.colorScheme.onSurfaceVariant,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis
                        )
                    }
                }
            }
        }
        item {
            Spacer(modifier = Modifier.height(4.dp))
            OutlinedButton(
                onClick = onOpenSystemFiles,
                modifier = Modifier.fillMaxWidth()
            ) {
                Icon(Icons.Outlined.FolderOpen, contentDescription = null)
                Spacer(modifier = Modifier.width(8.dp))
                Text("在系统文件管理器（SAF）中打开")
            }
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
