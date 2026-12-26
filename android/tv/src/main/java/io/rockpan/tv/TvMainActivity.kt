package io.rockpan.tv

import android.os.Bundle
import android.view.WindowManager
import androidx.activity.ComponentActivity
import androidx.activity.compose.setContent
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.lifecycle.lifecycleScope
import io.rockpan.app.core.CoreBridge
import io.rockpan.app.data.api.RockPanApiClient
import io.rockpan.app.data.cache.ThumbnailCacheManager
import io.rockpan.tv.ui.TvApp
import io.rockpan.tv.ui.TvBootState
import io.rockpan.tv.ui.theme.RockPanTvTheme
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext

/**
 * RockPan TV 独立大屏入口（io.rockpan.tv）。
 * 复用 :core 共享库内的 Go JNI 内核、ApiClient 与 Media3 FFmpeg 播放器，零手机组件污染。
 */
class TvMainActivity : ComponentActivity() {

    private val bootState = MutableStateFlow<TvBootState>(TvBootState.Booting)
    private lateinit var thumbnailCacheManager: ThumbnailCacheManager

    @Volatile
    private var activeApiClient: RockPanApiClient? = null

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        window.addFlags(WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON)

        thumbnailCacheManager = ThumbnailCacheManager(
            cacheRootDir = applicationContext.cacheDir,
            context = applicationContext,
            httpClientProvider = {
                activeApiClient?.streamingHttpClient
                    ?: throw IllegalStateException("本机核心尚未初始化完成")
            }
        )

        bootCoreAsync()

        setContent {
            val state by bootState.collectAsState()
            RockPanTvTheme {
                TvApp(
                    bootState = state,
                    thumbnailCacheManager = thumbnailCacheManager,
                    onRetryBoot = { bootCoreAsync() },
                    onVaultUnlocked = {
                        val cli = activeApiClient ?: return@TvApp
                        bootState.value = TvBootState.Ready(cli)
                    }
                )
            }
        }
    }

    private fun bootCoreAsync() {
        bootState.value = TvBootState.Booting
        lifecycleScope.launch {
            try {
                val (apiClient, status) = withContext(Dispatchers.IO) {
                    val info = CoreBridge.ensureStarted(applicationContext, foregroundRunning = false)
                    val apiBase = info.optString("api_base_url", "")
                    val apiToken = info.optString("api_token", "")
                    require(apiBase.isNotEmpty() && apiToken.isNotEmpty()) {
                        "本机核心未返回有效回环连接端点"
                    }
                    val cli = RockPanApiClient(baseUrl = apiBase, apiToken = apiToken)
                    val vaultStatus = cli.getVaultStatus()
                    cli to vaultStatus
                }
                activeApiClient = apiClient
                bootState.value = if (status.locked && status.hasMasterPassword) {
                    TvBootState.VaultLocked(apiClient)
                } else {
                    TvBootState.Ready(apiClient)
                }
            } catch (err: Exception) {
                bootState.value = TvBootState.Error(err.message ?: "启动本机内核失败")
            }
        }
    }
}
