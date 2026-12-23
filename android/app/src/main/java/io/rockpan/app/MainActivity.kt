package io.rockpan.app

import android.Manifest
import android.annotation.SuppressLint
import android.app.Activity
import android.app.DownloadManager
import android.content.ComponentName
import android.content.ContentValues
import android.content.Context
import android.content.Intent
import android.content.pm.ActivityInfo
import android.content.pm.PackageManager
import android.content.res.Configuration
import android.graphics.Color
import android.net.Uri
import android.os.Build
import android.os.Bundle
import android.os.Environment
import android.os.SystemClock
import android.provider.DocumentsContract
import android.provider.MediaStore
import android.provider.Settings
import android.util.Base64
import android.view.HapticFeedbackConstants
import android.view.View
import android.view.ViewGroup
import android.view.Window
import android.view.WindowInsets
import android.view.WindowInsetsController
import android.view.WindowManager
import android.webkit.CookieManager
import android.webkit.JavascriptInterface
import android.webkit.URLUtil
import android.webkit.ValueCallback
import android.webkit.WebChromeClient
import android.webkit.WebResourceRequest
import android.webkit.WebSettings
import android.webkit.WebView
import android.webkit.WebViewClient
import android.widget.FrameLayout
import android.widget.Toast
import android.window.OnBackInvokedCallback
import android.window.OnBackInvokedDispatcher
import io.rockpan.app.core.CoreBridge
import io.rockpan.app.service.CoreKeepAliveService
import org.json.JSONObject
import java.io.File
import java.net.URLEncoder
import java.util.Locale
import java.util.concurrent.Executors

/**
 * Android 主界面壳：启动常驻保活服务，并通过内嵌 WebView 承载遵循多端自适应布局的统一界面。
 * 补齐文件选择器、视频全屏、返回键分级回退、系统 DownloadManager 下载与系统播放器/文件管理器桥接；
 * 所有鉴权与核心数据读写仍严格运行在本机 127.0.0.1 Go 核心内。
 */
class MainActivity : Activity() {

    private lateinit var webView: WebView
    private val bootPool = Executors.newSingleThreadExecutor()

    private var pendingFileCallback: ValueCallback<Array<Uri>>? = null
    private var customView: View? = null
    private var customViewCallback: WebChromeClient.CustomViewCallback? = null
    private var fullscreenContainer: FrameLayout? = null
    private var savedOrientation: Int = ActivityInfo.SCREEN_ORIENTATION_UNSPECIFIED
    private var savedSystemUiVisibility: Int = 0
    private var lastBackPressAtMs: Long = 0L
    private var backInvokedCallback: Any? = null
    private var lastIsDarkTheme: Boolean = false
    private var lastSafeTopDp: Float = 0f
    private var lastSafeRightDp: Float = 0f
    private var lastSafeBottomDp: Float = 0f
    private var lastSafeLeftDp: Float = 0f

    @SuppressLint("SetJavaScriptEnabled")
    override fun onCreate(savedInstanceState: Bundle?) {
        requestWindowFeature(Window.FEATURE_NO_TITLE)
        super.onCreate(savedInstanceState)
        actionBar?.hide()
        lastIsDarkTheme =
            (resources.configuration.uiMode and Configuration.UI_MODE_NIGHT_MASK) ==
            Configuration.UI_MODE_NIGHT_YES
        configureEdgeToEdgeSystemBars()
        applySystemBarAppearance(lastIsDarkTheme)

        startForegroundServiceCompat()
        maybeRequestInitialNotificationPermission()

        webView = WebView(this).apply {
            layoutParams = ViewGroup.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT,
                ViewGroup.LayoutParams.MATCH_PARENT
            )
            overScrollMode = View.OVER_SCROLL_NEVER
            setBackgroundColor(if (lastIsDarkTheme) Color.BLACK else Color.parseColor("#F2F2F7"))
            settings.apply {
                javaScriptEnabled = true
                domStorageEnabled = true
                databaseEnabled = false
                allowFileAccess = false
                allowContentAccess = true
                mediaPlaybackRequiresUserGesture = false
                mixedContentMode = WebSettings.MIXED_CONTENT_NEVER_ALLOW
            }
            addJavascriptInterface(AndroidJsBridge(), "RockPanAndroid")
            webViewClient = object : WebViewClient() {
                override fun onPageFinished(view: WebView?, url: String?) {
                    super.onPageFinished(view, url)
                    injectSafeAreaInsetsToWeb()
                }

                override fun shouldOverrideUrlLoading(
                    view: WebView?,
                    request: WebResourceRequest?
                ): Boolean {
                    val uri = request?.url ?: return false
                    if (isLoopbackHttpUri(uri)) {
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
            webChromeClient = object : WebChromeClient() {
                override fun onShowFileChooser(
                    webView: WebView?,
                    filePathCallback: ValueCallback<Array<Uri>>?,
                    fileChooserParams: FileChooserParams?
                ): Boolean {
                    pendingFileCallback?.onReceiveValue(null)
                    pendingFileCallback = filePathCallback

                    val docIntent = Intent(Intent.ACTION_OPEN_DOCUMENT).apply {
                        addCategory(Intent.CATEGORY_OPENABLE)
                        addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION)
                        type = "*/*"
                        if (fileChooserParams?.mode == FileChooserParams.MODE_OPEN_MULTIPLE) {
                            putExtra(Intent.EXTRA_ALLOW_MULTIPLE, true)
                        }
                        val rawAccepts = fileChooserParams?.acceptTypes
                            ?.map { it.trim() }
                            ?.filter { it.isNotEmpty() }
                            .orEmpty()
                        val hasExtensionOnly = rawAccepts.any { !it.contains("/") }
                        val validMimes = rawAccepts.filter { it.contains("/") && it != "*/*" }.distinct()
                        if (!hasExtensionOnly && validMimes.size == 1) {
                            type = validMimes[0]
                        } else if (!hasExtensionOnly && validMimes.size > 1) {
                            putExtra(Intent.EXTRA_MIME_TYPES, validMimes.toTypedArray())
                        }
                    }

                    val launched = runCatching {
                        startActivityForResult(
                            Intent.createChooser(docIntent, "选择文件"),
                            REQ_FILE_CHOOSER
                        )
                    }.isSuccess
                    if (!launched) {
                        val stale = pendingFileCallback
                        pendingFileCallback = null
                        stale?.onReceiveValue(null)
                    }
                    return true
                }

                override fun onShowCustomView(view: View?, callback: CustomViewCallback?) {
                    if (view == null) {
                        callback?.onCustomViewHidden()
                        return
                    }
                    enterCustomFullscreenView(view, callback)
                }

                override fun onHideCustomView() {
                    exitCustomFullscreenView()
                }
            }
            setDownloadListener { url, userAgent, contentDisposition, mimeType, _ ->
                enqueueLoopbackDownload(url, userAgent, contentDisposition, mimeType)
            }
        }
        CookieManager.getInstance().setAcceptCookie(true)
        CookieManager.getInstance().setAcceptThirdPartyCookies(webView, false)
        webView.setOnApplyWindowInsetsListener { _, insets ->
            updateSafeAreaInsets(insets)
            insets
        }
        setContentView(webView)
        webView.requestApplyInsets()
        registerPredictiveBackCallback()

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
        syncHintsAndNotifyWeb()
    }

    @Deprecated("Deprecated in Java")
    override fun onActivityResult(requestCode: Int, resultCode: Int, data: Intent?) {
        super.onActivityResult(requestCode, resultCode, data)
        if (requestCode == REQ_IN_APP_LOGIN) {
            if (this::webView.isInitialized && !isFinishing && !isDestroyed) {
                runOnUiThread {
                    webView.evaluateJavascript(
                        "window.dispatchEvent(new CustomEvent('rockpan:oauth-return'))",
                        null
                    )
                }
            }
            return
        }
        if (requestCode != REQ_FILE_CHOOSER) return
        val cb = pendingFileCallback
        pendingFileCallback = null
        if (cb == null) return
        if (resultCode != RESULT_OK || data == null) {
            cb.onReceiveValue(null)
            return
        }
        val uris = mutableListOf<Uri>()
        val clip = data.clipData
        if (clip != null) {
            for (i in 0 until clip.itemCount) {
                clip.getItemAt(i)?.uri?.let { uris.add(it) }
            }
        } else {
            data.data?.let { uris.add(it) }
        }
        cb.onReceiveValue(if (uris.isEmpty()) null else uris.toTypedArray())
    }

    override fun onRequestPermissionsResult(
        requestCode: Int,
        permissions: Array<out String>,
        grantResults: IntArray
    ) {
        super.onRequestPermissionsResult(requestCode, permissions, grantResults)
        if (requestCode == REQ_NOTIFICATION_PERMISSION || requestCode == REQ_STORAGE_PERMISSION) {
            syncHintsAndNotifyWeb()
        }
    }

    @Deprecated("Deprecated in Java")
    override fun onBackPressed() {
        handleAndroidBackNavigation()
    }

    override fun onConfigurationChanged(newConfig: Configuration) {
        super.onConfigurationChanged(newConfig)
        val isDark =
            (newConfig.uiMode and Configuration.UI_MODE_NIGHT_MASK) ==
            Configuration.UI_MODE_NIGHT_YES
        if (isDark != lastIsDarkTheme) {
            applySystemBarAppearance(isDark)
        }
        if (this::webView.isInitialized) {
            webView.requestApplyInsets()
        }
    }

    override fun onDestroy() {
        exitCustomFullscreenView()
        pendingFileCallback?.onReceiveValue(null)
        pendingFileCallback = null
        unregisterPredictiveBackCallback()
        if (this::webView.isInitialized) {
            webView.removeJavascriptInterface("RockPanAndroid")
            webView.destroy()
        }
        bootPool.shutdownNow()
        super.onDestroy()
    }

    private fun syncHintsAndNotifyWeb() {
        bootPool.execute {
            runCatching { CoreBridge.syncRuntimeHints(applicationContext, foregroundRunning = true) }
            if (this::webView.isInitialized && !isFinishing && !isDestroyed) {
                runOnUiThread {
                    if (!isFinishing && !isDestroyed) {
                        webView.evaluateJavascript(
                            "window.dispatchEvent(new CustomEvent('rockpan:android-hints-updated'))",
                            null
                        )
                    }
                }
            }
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

    private fun registerPredictiveBackCallback() {
        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.TIRAMISU) return
        val cb = OnBackInvokedCallback { handleAndroidBackNavigation() }
        backInvokedCallback = cb
        onBackInvokedDispatcher.registerOnBackInvokedCallback(
            OnBackInvokedDispatcher.PRIORITY_DEFAULT,
            cb
        )
    }

    private fun unregisterPredictiveBackCallback() {
        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.TIRAMISU) return
        val cb = backInvokedCallback as? OnBackInvokedCallback ?: return
        backInvokedCallback = null
        runCatching {
            onBackInvokedDispatcher.unregisterOnBackInvokedCallback(cb)
        }
    }

    private fun handleAndroidBackNavigation() {
        if (customView != null) {
            exitCustomFullscreenView()
            return
        }
        if (!this::webView.isInitialized) {
            moveTaskToBack(true)
            return
        }
        webView.evaluateJavascript(
            "(function(){try{return typeof window.__rockpanHandleBack==='function'?Boolean(window.__rockpanHandleBack()):false;}catch(e){return false;}})()"
        ) { raw ->
            if (isFinishing || isDestroyed) return@evaluateJavascript
            if (raw?.trim() == "true") {
                return@evaluateJavascript
            }
            if (webView.canGoBack()) {
                webView.goBack()
                return@evaluateJavascript
            }
            val now = SystemClock.elapsedRealtime()
            if (now - lastBackPressAtMs < DOUBLE_BACK_EXIT_MS) {
                lastBackPressAtMs = 0L
                moveTaskToBack(true)
            } else {
                lastBackPressAtMs = now
                Toast.makeText(this, "再按一次返回桌面后台运行", Toast.LENGTH_SHORT).show()
            }
        }
    }

    private fun enterCustomFullscreenView(
        view: View,
        callback: WebChromeClient.CustomViewCallback?
    ) {
        if (customView != null) {
            exitCustomFullscreenView()
        }
        val decor = window.decorView as? ViewGroup ?: run {
            callback?.onCustomViewHidden()
            return
        }
        savedOrientation = requestedOrientation
        val container = FrameLayout(this).apply {
            setBackgroundColor(Color.BLACK)
            layoutParams = ViewGroup.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT,
                ViewGroup.LayoutParams.MATCH_PARENT
            )
            addView(
                view,
                FrameLayout.LayoutParams(
                    ViewGroup.LayoutParams.MATCH_PARENT,
                    ViewGroup.LayoutParams.MATCH_PARENT
                )
            )
        }
        customView = view
        customViewCallback = callback
        fullscreenContainer = container
        decor.addView(container)
        webView.visibility = View.GONE
        setFullscreenSystemBars(true)
        requestedOrientation = ActivityInfo.SCREEN_ORIENTATION_SENSOR_LANDSCAPE
    }

    private fun exitCustomFullscreenView() {
        val container = fullscreenContainer
        val cb = customViewCallback
        if (customView == null && container == null) {
            return
        }
        customView = null
        customViewCallback = null
        fullscreenContainer = null
        val decor = window.decorView as? ViewGroup
        if (container != null && decor != null) {
            decor.removeView(container)
        }
        if (this::webView.isInitialized) {
            webView.visibility = View.VISIBLE
        }
        setFullscreenSystemBars(false)
        configureEdgeToEdgeSystemBars()
        applySystemBarAppearance(lastIsDarkTheme)
        requestedOrientation = savedOrientation
        cb?.onCustomViewHidden()
    }

    @Suppress("DEPRECATION")
    private fun configureEdgeToEdgeSystemBars() {
        window.statusBarColor = Color.TRANSPARENT
        window.navigationBarColor = Color.TRANSPARENT
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.P) {
            window.attributes = window.attributes.apply {
                layoutInDisplayCutoutMode =
                    WindowManager.LayoutParams.LAYOUT_IN_DISPLAY_CUTOUT_MODE_SHORT_EDGES
            }
        }
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.Q) {
            window.isNavigationBarContrastEnforced = false
            window.isStatusBarContrastEnforced = false
        }
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.R) {
            window.setDecorFitsSystemWindows(false)
        } else {
            val decor = window.decorView
            decor.systemUiVisibility = decor.systemUiVisibility or
                View.SYSTEM_UI_FLAG_LAYOUT_STABLE or
                View.SYSTEM_UI_FLAG_LAYOUT_FULLSCREEN or
                View.SYSTEM_UI_FLAG_LAYOUT_HIDE_NAVIGATION
        }
    }

    @Suppress("DEPRECATION")
    private fun applySystemBarAppearance(isDark: Boolean) {
        lastIsDarkTheme = isDark
        val bgColor = if (isDark) Color.BLACK else Color.parseColor("#F2F2F7")
        window.decorView.setBackgroundColor(bgColor)
        if (this::webView.isInitialized) {
            webView.setBackgroundColor(bgColor)
        }
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.R) {
            val controller = window.insetsController ?: return
            val mask = WindowInsetsController.APPEARANCE_LIGHT_STATUS_BARS or
                WindowInsetsController.APPEARANCE_LIGHT_NAVIGATION_BARS
            controller.setSystemBarsAppearance(if (isDark) 0 else mask, mask)
            return
        }
        val decor = window.decorView
        var flags = decor.systemUiVisibility
        flags = if (isDark) {
            var next = flags and View.SYSTEM_UI_FLAG_LIGHT_STATUS_BAR.inv()
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O_MR1) {
                next = next and View.SYSTEM_UI_FLAG_LIGHT_NAVIGATION_BAR.inv()
            }
            next
        } else {
            var next = flags or View.SYSTEM_UI_FLAG_LIGHT_STATUS_BAR
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O_MR1) {
                next = next or View.SYSTEM_UI_FLAG_LIGHT_NAVIGATION_BAR
            }
            next
        }
        decor.systemUiVisibility = flags
    }

    @Suppress("DEPRECATION")
    private fun updateSafeAreaInsets(insets: WindowInsets) {
        val density = resources.displayMetrics.density.coerceAtLeast(1f)
        val topPx: Int
        val rightPx: Int
        val bottomPx: Int
        val leftPx: Int
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.R) {
            val combined = insets.getInsets(
                WindowInsets.Type.systemBars() or WindowInsets.Type.displayCutout()
            )
            topPx = combined.top
            rightPx = combined.right
            bottomPx = combined.bottom
            leftPx = combined.left
        } else {
            val cutout = if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.P) insets.displayCutout else null
            topPx = maxOf(insets.systemWindowInsetTop, cutout?.safeInsetTop ?: 0)
            rightPx = maxOf(insets.systemWindowInsetRight, cutout?.safeInsetRight ?: 0)
            bottomPx = maxOf(insets.systemWindowInsetBottom, cutout?.safeInsetBottom ?: 0)
            leftPx = maxOf(insets.systemWindowInsetLeft, cutout?.safeInsetLeft ?: 0)
        }
        lastSafeTopDp = topPx / density
        lastSafeRightDp = rightPx / density
        lastSafeBottomDp = bottomPx / density
        lastSafeLeftDp = leftPx / density
        injectSafeAreaInsetsToWeb()
    }

    private fun injectSafeAreaInsetsToWeb() {
        if (!this::webView.isInitialized || isFinishing || isDestroyed) return
        val js = String.format(
            Locale.US,
            "(function(){var s=document.documentElement.style;s.setProperty('--rp-android-safe-top','%.1fpx');s.setProperty('--rp-android-safe-right','%.1fpx');s.setProperty('--rp-android-safe-bottom','%.1fpx');s.setProperty('--rp-android-safe-left','%.1fpx');})();",
            lastSafeTopDp,
            lastSafeRightDp,
            lastSafeBottomDp,
            lastSafeLeftDp
        )
        runOnUiThread {
            if (!isFinishing && !isDestroyed && this::webView.isInitialized) {
                webView.evaluateJavascript(js, null)
            }
        }
    }

    @Suppress("DEPRECATION")
    private fun setFullscreenSystemBars(fullscreen: Boolean) {
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.R) {
            val controller = window.insetsController ?: return
            if (fullscreen) {
                controller.hide(WindowInsets.Type.statusBars() or WindowInsets.Type.navigationBars())
                controller.systemBarsBehavior =
                    WindowInsetsController.BEHAVIOR_SHOW_TRANSIENT_BARS_BY_SWIPE
            } else {
                controller.show(WindowInsets.Type.statusBars() or WindowInsets.Type.navigationBars())
            }
            return
        }
        val decor = window.decorView
        if (fullscreen) {
            savedSystemUiVisibility = decor.systemUiVisibility
            decor.systemUiVisibility = (
                View.SYSTEM_UI_FLAG_FULLSCREEN or
                    View.SYSTEM_UI_FLAG_HIDE_NAVIGATION or
                    View.SYSTEM_UI_FLAG_IMMERSIVE_STICKY
                )
        } else {
            decor.systemUiVisibility = savedSystemUiVisibility
        }
    }

    private fun enqueueLoopbackDownload(
        rawUrl: String?,
        userAgent: String?,
        contentDisposition: String?,
        mimeType: String?
    ) {
        val url = rawUrl?.trim() ?: return
        val uri = runCatching { Uri.parse(url) }.getOrNull() ?: return
        if (!isLoopbackHttpUri(uri)) {
            Toast.makeText(this, "已拦截非本机安全下载通道：$url", Toast.LENGTH_SHORT).show()
            return
        }
        val guessed = URLUtil.guessFileName(url, contentDisposition, mimeType)
        val safeName = sanitizeExportFilename(guessed, "rockpan-download")
        val dm = getSystemService(Context.DOWNLOAD_SERVICE) as? DownloadManager
        if (dm == null) {
            Toast.makeText(this, "系统下载服务不可用", Toast.LENGTH_SHORT).show()
            return
        }
        val req = DownloadManager.Request(uri).apply {
            if (!mimeType.isNullOrBlank()) {
                setMimeType(mimeType)
            }
            val cookie = CookieManager.getInstance().getCookie(url)
            if (!cookie.isNullOrBlank()) {
                addRequestHeader("Cookie", cookie)
            }
            if (!userAgent.isNullOrBlank()) {
                addRequestHeader("User-Agent", userAgent)
            }
            setTitle(safeName)
            setDescription("RockPan 本机安全下载通道")
            setNotificationVisibility(DownloadManager.Request.VISIBILITY_VISIBLE_NOTIFY_COMPLETED)
        }
        val enqueued = runCatching {
            req.setDestinationInExternalPublicDir(Environment.DIRECTORY_DOWNLOADS, safeName)
            dm.enqueue(req)
        }.recoverCatching {
            req.setDestinationInExternalFilesDir(this@MainActivity, Environment.DIRECTORY_DOWNLOADS, safeName)
            dm.enqueue(req)
        }.isSuccess
        if (enqueued) {
            Toast.makeText(this, "已加入系统下载：$safeName", Toast.LENGTH_SHORT).show()
        } else {
            Toast.makeText(this, "系统下载队列启动失败：$safeName", Toast.LENGTH_SHORT).show()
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

    private fun isOAuthReturnDeepLink(intent: Intent?): Boolean {
        val data = intent?.data ?: return false
        return data.scheme.equals("rockpan", ignoreCase = true) &&
            data.host.equals("oauth-done", ignoreCase = true)
    }

    private fun isLoopbackHttpUri(uri: Uri): Boolean {
        val scheme = uri.scheme?.lowercase() ?: ""
        val host = uri.host?.lowercase() ?: ""
        return (scheme == "http" || scheme == "https") &&
            (host == "127.0.0.1" || host == "localhost")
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

    private fun sanitizeExportFilename(raw: String, fallback: String): String {
        val leaf = raw.trim().substringAfterLast('/').substringAfterLast('\\').trim()
        if (leaf.isEmpty() || leaf == "." || leaf == "..") {
            return fallback
        }
        val sb = StringBuilder(leaf.length)
        for (ch in leaf) {
            if (ch.code <= 0x1F || ch.code == 0x7F || ch in "\\/:*?\"<>|") {
                sb.append('_')
            } else {
                sb.append(ch)
            }
        }
        val cleaned = sb.toString().trim().take(120)
        return if (cleaned.isEmpty() || cleaned == "." || cleaned == "..") fallback else cleaned
    }

    inner class AndroidJsBridge {
        @JavascriptInterface
        fun hapticTick() {
            hapticFeedback("light")
        }

        @JavascriptInterface
        fun hapticFeedback(kind: String) {
            val constant = when (kind.trim().lowercase(Locale.US)) {
                "medium" -> HapticFeedbackConstants.CONTEXT_CLICK
                "confirm" -> if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.R) {
                    HapticFeedbackConstants.CONFIRM
                } else {
                    HapticFeedbackConstants.VIRTUAL_KEY
                }
                "reject" -> if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.R) {
                    HapticFeedbackConstants.REJECT
                } else {
                    HapticFeedbackConstants.LONG_PRESS
                }
                else -> HapticFeedbackConstants.CLOCK_TICK
            }
            runOnUiThread {
                if (!isFinishing && !isDestroyed && this@MainActivity::webView.isInitialized) {
                    webView.performHapticFeedback(constant)
                }
            }
        }

        @JavascriptInterface
        fun setSystemBarAppearance(isDark: Boolean) {
            runOnUiThread {
                if (!isFinishing && !isDestroyed) {
                    applySystemBarAppearance(isDark)
                }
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
        fun openInAppLogin(
            provider: String,
            title: String?,
            targetUrl: String,
            deliverUrl: String,
            ipcKey: String,
            captureOriginsJson: String?
        ): Boolean {
            val cleanTarget = targetUrl.trim()
            val cleanDeliver = deliverUrl.trim()
            val cleanKey = ipcKey.trim()
            if (!cleanTarget.startsWith("https://", ignoreCase = true) ||
                !cleanDeliver.startsWith("http://127.0.0.1:", ignoreCase = true) ||
                cleanKey.isEmpty()
            ) {
                return false
            }
            val originsList = mutableListOf<String>()
            if (!captureOriginsJson.isNullOrBlank()) {
                runCatching {
                    val arr = org.json.JSONArray(captureOriginsJson)
                    for (i in 0 until arr.length()) {
                        val s = arr.optString(i).trim()
                        if (s.startsWith("https://", ignoreCase = true)) {
                            originsList.add(s)
                        }
                    }
                }
            }
            val loginIntent = Intent(this@MainActivity, LoginWebViewActivity::class.java).apply {
                putExtra(LoginWebViewActivity.EXTRA_PROVIDER, provider.trim())
                putExtra(LoginWebViewActivity.EXTRA_TITLE, title?.trim().orEmpty())
                putExtra(LoginWebViewActivity.EXTRA_TARGET_URL, cleanTarget)
                putExtra(LoginWebViewActivity.EXTRA_DELIVER_URL, cleanDeliver)
                putExtra(LoginWebViewActivity.EXTRA_IPC_KEY, cleanKey)
                putExtra(LoginWebViewActivity.EXTRA_CAPTURE_ORIGINS, originsList.toTypedArray())
            }
            runOnUiThread {
                runCatching {
                    startActivityForResult(loginIntent, REQ_IN_APP_LOGIN)
                }.onFailure {
                    Toast.makeText(this@MainActivity, "打开应用内登录页面失败", Toast.LENGTH_SHORT).show()
                }
            }
            return true
        }

        @JavascriptInterface
        fun saveQRImageToGallery(base64DataUrl: String, filename: String?): String {
            val raw = base64DataUrl.trim()
            val payloadB64 = raw.substringAfter(",", raw)
            val bytes = runCatching { Base64.decode(payloadB64, Base64.DEFAULT) }.getOrElse {
                return JSONObject().put("ok", false).put("error", "二维码图像解码失败").toString()
            }
            if (bytes.isEmpty() || bytes.size > 4 * 1024 * 1024) {
                return JSONObject().put("ok", false).put("error", "二维码图像大小异常").toString()
            }
            val safeName = sanitizeExportFilename(filename?.takeIf { it.isNotBlank() } ?: "rockpan-qr.png", "rockpan-qr.png")
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.Q) {
                val values = ContentValues().apply {
                    put(MediaStore.Images.Media.DISPLAY_NAME, safeName)
                    put(MediaStore.Images.Media.MIME_TYPE, "image/png")
                    put(MediaStore.Images.Media.RELATIVE_PATH, Environment.DIRECTORY_PICTURES + "/RockPan")
                    put(MediaStore.Images.Media.IS_PENDING, 1)
                }
                val resolver = contentResolver
                val itemUri = runCatching {
                    resolver.insert(MediaStore.Images.Media.EXTERNAL_CONTENT_URI, values)
                }.getOrNull() ?: return JSONObject().put("ok", false).put("error", "写入系统相册失败").toString()
                return try {
                    resolver.openOutputStream(itemUri)?.use { out ->
                        out.write(bytes)
                    } ?: throw IllegalStateException("openOutputStream returned null")
                    resolver.update(itemUri, ContentValues().apply {
                        put(MediaStore.Images.Media.IS_PENDING, 0)
                    }, null, null)
                    val displayPath = "Pictures/RockPan/$safeName"
                    runOnUiThread {
                        Toast.makeText(this@MainActivity, "二维码已保存至相册 ($displayPath)", Toast.LENGTH_SHORT).show()
                    }
                    JSONObject().put("ok", true).put("display_path", displayPath).toString()
                } catch (err: Exception) {
                    runCatching { resolver.delete(itemUri, null, null) }
                    JSONObject().put("ok", false).put("error", err.message ?: "保存相册失败").toString()
                }
            }
            return runCatching {
                val dir = getExternalFilesDir(Environment.DIRECTORY_PICTURES) ?: filesDir
                dir.mkdirs()
                val outFile = File(dir, safeName)
                outFile.writeBytes(bytes)
                runOnUiThread {
                    Toast.makeText(this@MainActivity, "二维码已保存：${outFile.absolutePath}", Toast.LENGTH_SHORT).show()
                }
                JSONObject().put("ok", true).put("display_path", outFile.absolutePath).toString()
            }.getOrElse { err ->
                JSONObject().put("ok", false).put("error", err.message ?: "保存失败").toString()
            }
        }

        @JavascriptInterface
        fun launchCloudApp(driverName: String): Boolean {
            val pkgs = when (driverName.trim()) {
                "BaiduNetdisk" -> listOf("com.baidu.netdisk")
                "189CloudPC", "189Cloud" -> listOf("com.cn21.ecloud")
                "139Yun" -> listOf("com.chinamobile.mcloud")
                "WoPan" -> listOf("com.sinovatech.unicom.ui", "com.wo.pan")
                "Quark" -> listOf("com.quark.browser")
                "UC" -> listOf("com.UCMobile")
                "AliyundriveOpen" -> listOf("com.alicloud.databox")
                "Thunder", "ThunderX" -> listOf("com.xunlei.downloadprovider")
                else -> emptyList()
            }
            for (pkg in pkgs) {
                val launch = packageManager.getLaunchIntentForPackage(pkg) ?: continue
                launch.addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
                if (runCatching { startActivity(launch) }.isSuccess) {
                    return true
                }
            }
            return false
        }

        @JavascriptInterface
        fun openMediaStream(streamUrl: String, mimeType: String?, title: String?): Boolean {
            val clean = streamUrl.trim()
            if (clean.isEmpty()) return false
            val uri = runCatching { Uri.parse(clean) }.getOrNull() ?: return false
            if (!uri.scheme.equals("http", ignoreCase = true) || !isLoopbackHttpUri(uri)) {
                return false
            }
            val safeMime = mimeType?.trim()?.takeIf { it.contains("/") } ?: "video/*"
            val viewIntent = Intent(Intent.ACTION_VIEW).apply {
                setDataAndType(uri, safeMime)
                addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
                if (!title.isNullOrBlank()) {
                    putExtra("title", title.trim())
                }
            }
            val chooser = Intent.createChooser(viewIntent, "选择播放器打开").apply {
                addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
            }
            return runCatching { startActivity(chooser) }.isSuccess ||
                runCatching { startActivity(viewIntent) }.isSuccess
        }

        @JavascriptInterface
        fun saveExportBase64(filename: String, mimeType: String?, base64Data: String): String {
            val safeName = sanitizeExportFilename(filename, "rockpan-export.bin")
            val safeMime = mimeType?.trim()?.takeIf { it.contains("/") } ?: "application/octet-stream"
            val bytes = runCatching { Base64.decode(base64Data, Base64.DEFAULT) }.getOrElse {
                return JSONObject().put("ok", false).put("error", "导出数据 Base64 解码失败").toString()
            }
            if (bytes.size > MAX_EXPORT_BRIDGE_BYTES) {
                return JSONObject().put("ok", false).put("error", "导出文件超过 32 MiB 桥接上限").toString()
            }

            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.Q) {
                val values = ContentValues().apply {
                    put(MediaStore.Downloads.DISPLAY_NAME, safeName)
                    put(MediaStore.Downloads.MIME_TYPE, safeMime)
                    put(
                        MediaStore.Downloads.RELATIVE_PATH,
                        Environment.DIRECTORY_DOWNLOADS + "/RockPan"
                    )
                    put(MediaStore.Downloads.IS_PENDING, 1)
                }
                val resolver = contentResolver
                val itemUri = runCatching {
                    resolver.insert(MediaStore.Downloads.EXTERNAL_CONTENT_URI, values)
                }.getOrNull()
                if (itemUri == null) {
                    return JSONObject().put("ok", false).put("error", "写入系统 Downloads 目录失败").toString()
                }
                return try {
                    resolver.openOutputStream(itemUri)?.use { out ->
                        out.write(bytes)
                    } ?: throw IllegalStateException("openOutputStream returned null")
                    val doneValues = ContentValues().apply {
                        put(MediaStore.Downloads.IS_PENDING, 0)
                    }
                    resolver.update(itemUri, doneValues, null, null)
                    val displayPath = "Download/RockPan/$safeName"
                    runOnUiThread {
                        Toast.makeText(
                            this@MainActivity,
                            "已保存至 $displayPath",
                            Toast.LENGTH_SHORT
                        ).show()
                    }
                    JSONObject().put("ok", true).put("display_path", displayPath).toString()
                } catch (err: Exception) {
                    runCatching { resolver.delete(itemUri, null, null) }
                    JSONObject().put("ok", false).put("error", err.message ?: "保存文件失败").toString()
                }
            }

            return runCatching {
                val dir = getExternalFilesDir(Environment.DIRECTORY_DOWNLOADS) ?: filesDir
                dir.mkdirs()
                val outFile = File(dir, safeName)
                outFile.writeBytes(bytes)
                runOnUiThread {
                    Toast.makeText(
                        this@MainActivity,
                        "已保存至 ${outFile.absolutePath}",
                        Toast.LENGTH_SHORT
                    ).show()
                }
                JSONObject().put("ok", true).put("display_path", outFile.absolutePath).toString()
            }.getOrElse { err ->
                JSONObject().put("ok", false).put("error", err.message ?: "保存文件失败").toString()
            }
        }

        @JavascriptInterface
        fun openStoragePermissionSettings(): Boolean {
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.R) {
                val appIntent = Intent(
                    Settings.ACTION_MANAGE_APP_ALL_FILES_ACCESS_PERMISSION,
                    Uri.parse("package:$packageName")
                ).apply { addFlags(Intent.FLAG_ACTIVITY_NEW_TASK) }
                if (runCatching { startActivity(appIntent) }.isSuccess) {
                    return true
                }
                val fallback = Intent(Settings.ACTION_MANAGE_ALL_FILES_ACCESS_PERMISSION).apply {
                    addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
                }
                return runCatching { startActivity(fallback) }.isSuccess
            }
            if (checkSelfPermission(Manifest.permission.READ_EXTERNAL_STORAGE) ==
                PackageManager.PERMISSION_GRANTED
            ) {
                return true
            }
            runOnUiThread {
                requestPermissions(
                    arrayOf(Manifest.permission.READ_EXTERNAL_STORAGE),
                    REQ_STORAGE_PERMISSION
                )
            }
            return true
        }

        @JavascriptInterface
        fun requestNotificationPermission(): Boolean {
            if (Build.VERSION.SDK_INT < Build.VERSION_CODES.TIRAMISU) {
                return true
            }
            if (checkSelfPermission(Manifest.permission.POST_NOTIFICATIONS) ==
                PackageManager.PERMISSION_GRANTED
            ) {
                return true
            }
            val prefs = getSharedPreferences(UI_PREFS_NAME, Context.MODE_PRIVATE)
            val alreadyAsked = prefs.getBoolean(PREF_ASKED_NOTIF, false)
            if (alreadyAsked && !shouldShowRequestPermissionRationale(Manifest.permission.POST_NOTIFICATIONS)) {
                val settingsIntent = Intent(Settings.ACTION_APP_NOTIFICATION_SETTINGS).apply {
                    putExtra(Settings.EXTRA_APP_PACKAGE, packageName)
                    addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
                }
                return runCatching { startActivity(settingsIntent) }.isSuccess
            }
            prefs.edit().putBoolean(PREF_ASKED_NOTIF, true).apply()
            runOnUiThread {
                requestPermissions(
                    arrayOf(Manifest.permission.POST_NOTIFICATIONS),
                    REQ_NOTIFICATION_PERMISSION
                )
            }
            return true
        }

        @JavascriptInterface
        fun openSystemFilesApp(): Boolean {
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

    companion object {
        private const val REQ_FILE_CHOOSER = 1001
        private const val REQ_NOTIFICATION_PERMISSION = 1002
        private const val REQ_STORAGE_PERMISSION = 1003
        private const val REQ_IN_APP_LOGIN = 1004
        private const val DOUBLE_BACK_EXIT_MS = 2000L
        private const val MAX_EXPORT_BRIDGE_BYTES = 32 * 1024 * 1024
        private const val UI_PREFS_NAME = "rockpan_ui_prefs"
        private const val PREF_ASKED_NOTIF = "asked_notif_v1"
    }
}
