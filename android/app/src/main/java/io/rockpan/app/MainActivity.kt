package io.rockpan.app

import android.Manifest
import android.app.PictureInPictureParams
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.content.res.Configuration
import android.net.Uri
import android.os.Build
import android.os.Bundle
import android.provider.DocumentsContract
import android.util.Rational
import androidx.activity.SystemBarStyle
import androidx.activity.compose.setContent
import androidx.activity.enableEdgeToEdge
import androidx.compose.material3.windowsizeclass.ExperimentalMaterial3WindowSizeClassApi
import androidx.compose.material3.windowsizeclass.calculateWindowSizeClass
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.core.splashscreen.SplashScreen.Companion.installSplashScreen
import androidx.fragment.app.FragmentActivity
import androidx.lifecycle.lifecycleScope
import io.rockpan.app.core.CoreBridge
import io.rockpan.app.data.api.RockPanApiClient
import io.rockpan.app.data.mount.AndroidFuseMountManager
import io.rockpan.app.data.cache.ThumbnailCacheManager
import io.rockpan.app.data.prefs.AppPreferences
import io.rockpan.app.service.CoreKeepAliveService
import io.rockpan.app.ui.CoreBootState
import io.rockpan.app.ui.RockPanApp
import io.rockpan.app.ui.theme.RockPanTheme
import io.rockpan.app.ui.theme.isEffectiveDarkTheme
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.flow.MutableSharedFlow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.SharedFlow
import kotlinx.coroutines.flow.asSharedFlow
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext

/**
 * RockPan 安卓纯原生 Jetpack Compose + Material 3 主入口（见 D-024）。
 * 已完全移除主界面 WebView，仅保留 LoginWebViewActivity 用于第三方网盘官方网页授权登录。
 */
class MainActivity : FragmentActivity() {

    private lateinit var appPreferences: AppPreferences
    private lateinit var thumbnailCacheManager: ThumbnailCacheManager

    private val bootState = MutableStateFlow<CoreBootState>(CoreBootState.Booting)
    private val splashDismissed = MutableStateFlow(false)
    private val inPictureInPictureMode = MutableStateFlow(false)
    private val _pendingPairUri = MutableStateFlow<String?>(null)
    private val _pendingSyncMountUri = MutableStateFlow<String?>(null)

    // 供 Phase 1.4 订阅系统 OAuth 回调（rockpan://oauth-done）
    private val _deepLinkEvents = MutableSharedFlow<Uri>(extraBufferCapacity = 4)
    val deepLinkEvents: SharedFlow<Uri> = _deepLinkEvents.asSharedFlow()

    @Volatile
    private var activeApiClient: RockPanApiClient? = null

    @OptIn(ExperimentalMaterial3WindowSizeClassApi::class)
    override fun onCreate(savedInstanceState: Bundle?) {
        val splashScreen = installSplashScreen()
        super.onCreate(savedInstanceState)
        splashScreen.setKeepOnScreenCondition { !splashDismissed.value }

        enableEdgeToEdge()
        appPreferences = AppPreferences(applicationContext)
        thumbnailCacheManager = ThumbnailCacheManager(
            cacheRootDir = applicationContext.cacheDir,
            context = applicationContext,
            httpClientProvider = {
                activeApiClient?.streamingHttpClient
                    ?: throw IllegalStateException("本机核心尚未初始化完成")
            }
        )

        startForegroundServiceCompat()
        maybeRequestInitialNotificationPermission()
        handleIncomingDeepLink(intent)
        bootCoreAsync()

        setContent {
            val uiPrefs by appPreferences.state.collectAsState()
            val state by bootState.collectAsState()
            val isInPiP by inPictureInPictureMode.collectAsState()
            val pendingPairUri by _pendingPairUri.collectAsState()
            val pendingSyncMountUri by _pendingSyncMountUri.collectAsState()
            val darkTheme = isEffectiveDarkTheme(uiPrefs.themeMode)
            val widthSizeClass = calculateWindowSizeClass(this).widthSizeClass

            LaunchedEffect(darkTheme) {
                enableEdgeToEdge(
                    statusBarStyle = if (darkTheme) {
                        SystemBarStyle.dark(android.graphics.Color.TRANSPARENT)
                    } else {
                        SystemBarStyle.light(
                            android.graphics.Color.TRANSPARENT,
                            android.graphics.Color.TRANSPARENT
                        )
                    },
                    navigationBarStyle = if (darkTheme) {
                        SystemBarStyle.dark(android.graphics.Color.TRANSPARENT)
                    } else {
                        SystemBarStyle.light(
                            android.graphics.Color.TRANSPARENT,
                            android.graphics.Color.TRANSPARENT
                        )
                    }
                )
            }

            RockPanTheme(
                themeMode = uiPrefs.themeMode,
                dynamicColorEnabled = uiPrefs.dynamicColorEnabled
            ) {
                RockPanApp(
                    bootState = state,
                    widthSizeClass = widthSizeClass,
                    uiPrefs = uiPrefs,
                    appPreferences = appPreferences,
                    thumbnailCacheManager = thumbnailCacheManager,
                    onRetryBoot = { bootCoreAsync() },
                    onVaultUnlocked = { unlockedStatus ->
                        val cli = activeApiClient ?: return@RockPanApp
                        bootState.value = CoreBootState.Ready(cli, unlockedStatus)
                    },
                    onVaultStatusUpdated = { updatedStatus ->
                        val cli = activeApiClient ?: return@RockPanApp
                        bootState.value = CoreBootState.Ready(cli, updatedStatus)
                    },
                    onVaultLocked = {
                        val cli = activeApiClient ?: return@RockPanApp
                        lifecycleScope.launch {
                            val st = runCatching { cli.getVaultStatus() }.getOrNull()
                            if (st != null) {
                                bootState.value = CoreBootState.VaultLocked(cli, st)
                            } else {
                                bootCoreAsync()
                            }
                        }
                    },
                    onThemeModeChange = { appPreferences.setThemeMode(it) },
                    onDynamicColorChange = { appPreferences.setDynamicColorEnabled(it) },
                    onOpenSystemFiles = { openSystemFilesApp() },
                    inPictureInPictureMode = isInPiP,
                    onEnterPiP = { enterVideoPiP() },
                    deepLinkEvents = deepLinkEvents,
                    pendingPairUri = pendingPairUri,
                    onConsumePendingPairUri = { _pendingPairUri.value = null },
                    pendingSyncMountUri = pendingSyncMountUri,
                    onConsumePendingSyncMountUri = { _pendingSyncMountUri.value = null }
                )
            }
        }
    }

    override fun onNewIntent(intent: Intent) {
        super.onNewIntent(intent)
        setIntent(intent)
        handleIncomingDeepLink(intent)
    }

    override fun onPictureInPictureModeChanged(
        isInPictureInPictureMode: Boolean,
        newConfig: Configuration
    ) {
        super.onPictureInPictureModeChanged(isInPictureInPictureMode, newConfig)
        inPictureInPictureMode.value = isInPictureInPictureMode
    }

    private fun enterVideoPiP() {
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O &&
            packageManager.hasSystemFeature(PackageManager.FEATURE_PICTURE_IN_PICTURE)
        ) {
            val params = PictureInPictureParams.Builder()
                .setAspectRatio(Rational(16, 9))
                .build()
            runCatching { enterPictureInPictureMode(params) }
        }
    }

    override fun onResume() {
        super.onResume()
        lifecycleScope.launch(Dispatchers.IO) {
            runCatching { CoreBridge.syncRuntimeHints(applicationContext, foregroundRunning = true) }
        }
    }

    private fun bootCoreAsync() {
        bootState.value = CoreBootState.Booting
        lifecycleScope.launch {
            try {
                val nextState = withContext(Dispatchers.IO) {
                    val snap = CoreBridge.ensureStarted(applicationContext, foregroundRunning = true)
                    val apiBase = snap.optString("api_base_url", "")
                    val apiToken = snap.optString("api_token", "")
                    if (apiBase.isEmpty() || apiToken.isEmpty()) {
                        throw IllegalStateException("Go 核心未返回本机 API 地址或会话令牌")
                    }
                    val client = RockPanApiClient(baseUrl = apiBase, apiToken = apiToken)
                    activeApiClient = client
                    val vaultStatus = client.getVaultStatus()
                    // 仅清理上次异常退出遗留的僵死挂载点，绝不静默重挂。
                    runCatching { AndroidFuseMountManager.cleanupStaleMountsOnBoot(applicationContext) }
                    if (vaultStatus.locked && vaultStatus.hasMasterPassword) {
                        thumbnailCacheManager.clearCryptCache()
                        CoreBootState.VaultLocked(client, vaultStatus)
                    } else {
                        CoreBootState.Ready(client, vaultStatus)
                    }
                }
                bootState.value = nextState
            } catch (err: Exception) {
                bootState.value = CoreBootState.Error(err.message ?: "启动 Go JNI 核心失败")
            } finally {
                splashDismissed.value = true
            }
        }
    }

    private fun handleIncomingDeepLink(intent: Intent?) {
        val data = intent?.data ?: return
        if (!data.scheme.equals("rockpan", ignoreCase = true)) return
        val host = data.host?.lowercase().orEmpty()
        if (host == "pair") {
            _pendingPairUri.value = data.toString()
        } else if (host == "sync-mount") {
            _pendingSyncMountUri.value = data.toString()
        } else if (host == "oauth-done") {
            _deepLinkEvents.tryEmit(data)
        }
    }

    private fun startForegroundServiceCompat() {
        val svcIntent = Intent(this, CoreKeepAliveService::class.java)
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
            startForegroundService(svcIntent)
        } else {
            startService(svcIntent)
        }
    }

    private fun maybeRequestInitialNotificationPermission() {
        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.TIRAMISU) return
        if (checkSelfPermission(Manifest.permission.POST_NOTIFICATIONS) ==
            PackageManager.PERMISSION_GRANTED
        ) {
            return
        }
        val prefs = getSharedPreferences(UI_PREFS_NAME, Context.MODE_PRIVATE)
        if (prefs.getBoolean(PREF_ASKED_NOTIF, false)) return
        prefs.edit().putBoolean(PREF_ASKED_NOTIF, true).apply()
        requestPermissions(arrayOf(Manifest.permission.POST_NOTIFICATIONS), REQ_NOTIFICATION_PERMISSION)
    }

    private fun openSystemFilesApp(): Boolean {
        val rootsUri = DocumentsContract.buildRootsUri(CoreBridge.AUTHORITY)
        val candidates = listOf(
            Intent(Intent.ACTION_VIEW).apply {
                data = rootsUri
                addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
            },
            Intent("android.provider.action.BROWSE").apply {
                data = rootsUri
                addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
            },
            Intent(Intent.ACTION_VIEW).apply {
                setDataAndType(rootsUri, "vnd.android.document/root")
                addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
            },
            Intent(Intent.ACTION_OPEN_DOCUMENT_TREE).apply {
                addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
            }
        )
        for (candidate in candidates) {
            if (runCatching { startActivity(candidate) }.isSuccess) {
                return true
            }
        }
        return false
    }

    companion object {
        private const val REQ_NOTIFICATION_PERMISSION = 1002
        private const val UI_PREFS_NAME = "rockpan_ui_prefs"
        private const val PREF_ASKED_NOTIF = "asked_notif_v1"
    }
}
