package io.rockpan.app

import android.annotation.SuppressLint
import android.app.Activity
import android.content.ComponentName
import android.content.Intent
import android.net.Uri
import android.os.Build
import android.os.Bundle
import android.provider.Settings
import android.view.HapticFeedbackConstants
import android.view.ViewGroup
import android.webkit.CookieManager
import android.webkit.JavascriptInterface
import android.webkit.WebResourceRequest
import android.webkit.WebSettings
import android.webkit.WebView
import android.webkit.WebViewClient
import io.rockpan.app.core.CoreBridge
import io.rockpan.app.service.CoreKeepAliveService
import org.json.JSONObject
import java.net.URLEncoder
import java.util.concurrent.Executors

/**
 * Android 主界面壳：启动常驻保活服务，并通过内嵌 WebView 承载遵循 iOS HIG（底部 TabBar + Large Title）的统一界面。
 * 严禁在此层重写网盘业务逻辑，所有鉴权与数据交互均走本机 127.0.0.1 受保护核心。
 */
class MainActivity : Activity() {

    private lateinit var webView: WebView
    private val bootPool = Executors.newSingleThreadExecutor()

    @SuppressLint("SetJavaScriptEnabled")
    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)

        startForegroundServiceCompat()

        webView = WebView(this).apply {
            layoutParams = ViewGroup.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT,
                ViewGroup.LayoutParams.MATCH_PARENT
            )
            settings.apply {
                javaScriptEnabled = true
                domStorageEnabled = true
                databaseEnabled = false
                allowFileAccess = false
                allowContentAccess = false
                mixedContentMode = WebSettings.MIXED_CONTENT_NEVER_ALLOW
            }
            addJavascriptInterface(AndroidJsBridge(), "RockPanAndroid")
            webViewClient = object : WebViewClient() {
                override fun shouldOverrideUrlLoading(
                    view: WebView?,
                    request: WebResourceRequest?
                ): Boolean {
                    val uri = request?.url ?: return false
                    val host = uri.host?.lowercase() ?: ""
                    if (host == "127.0.0.1" || host == "localhost") {
                        return false
                    }
                    // 外部认证链接统一移交 Chrome Custom Tabs / 系统浏览器打开，防止外站页面在主 WebView 内访问本机会话
                    if (uri.scheme.equals("https", ignoreCase = true)) {
                        launchExternalAuthBrowser(uri)
                    } else {
                        runCatching {
                            startActivity(Intent(Intent.ACTION_VIEW, uri))
                        }
                    }
                    return true
                }
            }
        }
        CookieManager.getInstance().setAcceptCookie(true)
        CookieManager.getInstance().setAcceptThirdPartyCookies(webView, false)
        setContentView(webView)

        val pairDeepLink = extractPairDeepLink(intent)
        bootPool.execute {
            val snap = CoreBridge.ensureStarted(applicationContext, foregroundRunning = true)
            val baseLaunchUrl = snap.optString("launch_url", "")
            val targetUrl = if (pairDeepLink != null && baseLaunchUrl.isNotEmpty()) {
                val encoded = URLEncoder.encode(pairDeepLink, "UTF-8")
                "$baseLaunchUrl?pair_uri=$encoded"
            } else {
                baseLaunchUrl
            }
            if (targetUrl.isNotEmpty()) {
                runOnUiThread { webView.loadUrl(targetUrl) }
            }
        }
    }

    override fun onNewIntent(intent: Intent?) {
        super.onNewIntent(intent)
        setIntent(intent)
        if (isOAuthReturnDeepLink(intent)) {
            if (this::webView.isInitialized) {
                runOnUiThread {
                    webView.evaluateJavascript(
                        "window.dispatchEvent(new CustomEvent('rockpan:oauth-return'))",
                        null
                    )
                }
            }
            return
        }
        val pairUri = extractPairDeepLink(intent) ?: return
        bootPool.execute {
            runCatching {
                CoreBridge.call(
                    JSONObject()
                        .put("op", "parse_pair_qr")
                        .put("qr", pairUri)
                )
            }
            val snap = CoreBridge.ensureStarted(applicationContext, foregroundRunning = true)
            val launch = snap.optString("launch_url", "")
            if (launch.isNotEmpty()) {
                val encoded = URLEncoder.encode(pairUri, "UTF-8")
                runOnUiThread { webView.loadUrl("$launch?pair_uri=$encoded") }
            }
        }
    }

    override fun onResume() {
        super.onResume()
        bootPool.execute {
            runCatching { CoreBridge.syncRuntimeHints(applicationContext, foregroundRunning = true) }
        }
    }

    @Deprecated("Deprecated in Java")
    override fun onBackPressed() {
        if (this::webView.isInitialized && webView.canGoBack()) {
            webView.goBack()
            return
        }
        moveTaskToBack(true)
    }

    override fun onDestroy() {
        if (this::webView.isInitialized) {
            webView.removeJavascriptInterface("RockPanAndroid")
            webView.destroy()
        }
        bootPool.shutdownNow()
        super.onDestroy()
    }

    private fun startForegroundServiceCompat() {
        val svcIntent = Intent(this, CoreKeepAliveService::class.java)
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
            startForegroundService(svcIntent)
        } else {
            startService(svcIntent)
        }
    }

    private fun isOAuthReturnDeepLink(intent: Intent?): Boolean {
        val data = intent?.data ?: return false
        return data.scheme.equals("rockpan", ignoreCase = true) &&
            data.host.equals("oauth-done", ignoreCase = true)
    }

    private fun launchExternalAuthBrowser(uri: Uri): Boolean {
        if (!uri.scheme.equals("https", ignoreCase = true)) {
            return false
        }
        val host = uri.host?.lowercase()?.trim() ?: ""
        if (host.isEmpty()) {
            return false
        }
        if (host == "oplist.org" || host.endsWith(".oplist.org") ||
            host == "extscreen.com" || host.endsWith(".extscreen.com")
        ) {
            return false
        }

        // 零依赖复用系统 Chrome Custom Tabs，免登录重输即可直接选用手机已登录 Google 账号。
        val customTabExtras = Bundle().apply {
            putBinder("android.support.customtabs.extra.SESSION", null)
            putInt("android.support.customtabs.extra.TITLE_VISIBILITY", 1)
            putInt("android.support.customtabs.extra.SHARE_STATE", 2)
        }
        val customTabIntent = Intent(Intent.ACTION_VIEW, uri).apply {
            addCategory(Intent.CATEGORY_BROWSABLE)
            putExtras(customTabExtras)
        }
        if (runCatching { startActivity(customTabIntent) }.isSuccess) {
            return true
        }
        return runCatching { startActivity(Intent(Intent.ACTION_VIEW, uri)) }.isSuccess
    }

    private fun extractPairDeepLink(intent: Intent?): String? {
        val data = intent?.data ?: return null
        if (data.scheme.equals("rockpan", ignoreCase = true) &&
            data.host.equals("pair", ignoreCase = true)
        ) {
            return data.toString()
        }
        return null
    }

    inner class AndroidJsBridge {
        @JavascriptInterface
        fun hapticTick() {
            runOnUiThread {
                webView.performHapticFeedback(HapticFeedbackConstants.CLOCK_TICK)
            }
        }

        @JavascriptInterface
        fun getDeviceInfo(): String {
            return CoreBridge.buildRuntimeHints(applicationContext, foregroundRunning = true).toString()
        }

        @JavascriptInterface
        fun openExternalUrl(rawUrl: String): Boolean {
            val clean = rawUrl.trim()
            if (clean.isEmpty()) return false
            val uri = runCatching { Uri.parse(clean) }.getOrNull() ?: return false
            return launchExternalAuthBrowser(uri)
        }

        @JavascriptInterface
        fun openKeepAliveSettings(intentAction: String, vendorComponent: String?): Boolean {
            if (!vendorComponent.isNullOrBlank() && vendorComponent.contains("/")) {
                val parts = vendorComponent.split("/", limit = 2)
                val pkg = parts[0]
                val cls = if (parts[1].startsWith(".")) pkg + parts[1] else parts[1]
                val vendorIntent = Intent().apply {
                    component = ComponentName(pkg, cls)
                    addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
                }
                if (runCatching { startActivity(vendorIntent) }.isSuccess) {
                    return true
                }
            }

            if (intentAction == Settings.ACTION_REQUEST_IGNORE_BATTERY_OPTIMIZATIONS) {
                val reqIntent = Intent(
                    Settings.ACTION_REQUEST_IGNORE_BATTERY_OPTIMIZATIONS,
                    Uri.parse("package:$packageName")
                )
                if (runCatching { startActivity(reqIntent) }.isSuccess) {
                    return true
                }
            }

            val fallback = Intent(
                Settings.ACTION_APPLICATION_DETAILS_SETTINGS,
                Uri.parse("package:$packageName")
            )
            runCatching { startActivity(fallback) }
            return false
        }
    }
}
