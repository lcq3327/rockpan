package io.rockpan.app

import android.annotation.SuppressLint
import android.app.Activity
import android.content.Intent
import android.content.res.Configuration
import android.graphics.Color
import android.net.Uri
import android.os.Build
import android.os.Bundle
import android.os.Handler
import android.os.Looper
import android.os.Message
import android.text.TextUtils
import android.util.TypedValue
import android.view.Gravity
import android.view.View
import android.view.ViewGroup
import android.view.Window
import android.view.WindowInsets
import android.view.WindowInsetsController
import android.view.WindowManager
import android.webkit.CookieManager
import android.webkit.JavascriptInterface
import android.webkit.WebChromeClient
import android.webkit.WebResourceError
import android.webkit.WebResourceRequest
import android.webkit.WebResourceResponse
import android.webkit.WebSettings
import android.webkit.WebView
import android.webkit.WebViewClient
import android.widget.Button
import android.widget.LinearLayout
import android.widget.ProgressBar
import android.widget.TextView
import android.window.OnBackInvokedCallback
import android.window.OnBackInvokedDispatcher
import org.json.JSONArray
import org.json.JSONObject
import java.io.OutputStreamWriter
import java.net.HttpURLConnection
import java.net.URL
import java.util.concurrent.ConcurrentHashMap
import java.util.concurrent.Executors
import java.util.concurrent.atomic.AtomicBoolean

/**
 * 安卓端受控官方网页登录容器：
 * 1. 仅放行指定网盘的官方 HTTPS 登录域名（严格拦截 oplist.org / extscreen.com 等第三方站点与非安全协议）；
 * 2. 通过本机 CookieManager 与受限请求头采集登录后的会话凭据（支持 HttpOnly Cookie），经随机 X-RockPan-IPC 回传 Go 核心；
 * 3. 退出或成功后仅精准清理本次第三方捕获域的 Cookie，绝不影响 127.0.0.1 主应用会话 Cookie。
 */
class LoginWebViewActivity : Activity() {

    private lateinit var webView: WebView
    private lateinit var hostLabel: TextView
    private lateinit var progressBar: ProgressBar
    private lateinit var uaToggleBtn: Button

    private var provider: String = ""
    private var targetUrl: String = ""
    private var deliverUrl: String = ""
    private var ipcKey: String = ""
    private var captureOrigins: List<String> = emptyList()
    private var isDesktopMode: Boolean = true
    private var mobileUserAgent: String = ""
    @Volatile
    private var pageUrlCache: String = ""

    private val netPool = Executors.newSingleThreadExecutor()
    private val mainHandler = Handler(Looper.getMainLooper())
    private val reqHeaders = ConcurrentHashMap<String, String>()
    private val finishedSuccessfully = AtomicBoolean(false)
    private val postingNow = AtomicBoolean(false)
    private var lastCookieDigest: String = ""
    private var pollTickCount: Int = 0
    private var backInvokedCallback: Any? = null

    private val pollRunnable = object : Runnable {
        override fun run() {
            if (isFinishing || isDestroyed || finishedSuccessfully.get()) {
                return
            }
            pollTickCount++
            inspectAndDeliverAsync(force = false, responseBody = "")
            mainHandler.postDelayed(this, POLL_INTERVAL_MS)
        }
    }

    @SuppressLint("SetJavaScriptEnabled")
    override fun onCreate(savedInstanceState: Bundle?) {
        requestWindowFeature(Window.FEATURE_NO_TITLE)
        super.onCreate(savedInstanceState)
        actionBar?.hide()
        val isDark =
            (resources.configuration.uiMode and Configuration.UI_MODE_NIGHT_MASK) ==
            Configuration.UI_MODE_NIGHT_YES
        configureEdgeToEdgeSystemBars()
        applySystemBarAppearance(isDark)

        val rootBg = if (isDark) Color.BLACK else Color.parseColor("#F2F2F7")
        val headerBg = if (isDark) Color.parseColor("#1C1C1E") else Color.parseColor("#F9F9FB")
        val titleColor = if (isDark) Color.WHITE else Color.BLACK
        val subColor = if (isDark) Color.parseColor("#AEAEB2") else Color.parseColor("#48484A")
        val accentTextColor = if (isDark) Color.parseColor("#409CFF") else Color.parseColor("#004699")
        val dividerColor = if (isDark) Color.parseColor("#38383A") else Color.parseColor("#D1D1D6")

        provider = intent?.getStringExtra(EXTRA_PROVIDER)?.trim().orEmpty()
        val displayTitle = intent?.getStringExtra(EXTRA_TITLE)?.trim().orEmpty()
        targetUrl = intent?.getStringExtra(EXTRA_TARGET_URL)?.trim().orEmpty()
        deliverUrl = intent?.getStringExtra(EXTRA_DELIVER_URL)?.trim().orEmpty()
        ipcKey = intent?.getStringExtra(EXTRA_IPC_KEY)?.trim().orEmpty()
        captureOrigins = intent?.getStringArrayExtra(EXTRA_CAPTURE_ORIGINS)
            ?.map { it.trim() }
            ?.filter { it.startsWith("https://", ignoreCase = true) }
            .orEmpty()

        if (!isAllowedOfficialHttpsUrl(targetUrl) || !isAllowedLoopbackDeliverUrl(deliverUrl) || ipcKey.isEmpty()) {
            setResult(RESULT_CANCELED)
            finish()
            return
        }

        val root = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            layoutParams = ViewGroup.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT,
                ViewGroup.LayoutParams.MATCH_PARENT
            )
            setBackgroundColor(rootBg)
        }

        val header = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            setPadding(dp(16), dp(10), dp(8), dp(6))
            setBackgroundColor(headerBg)
            layoutParams = LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT,
                ViewGroup.LayoutParams.WRAP_CONTENT
            )
        }

        val topRow = LinearLayout(this).apply {
            orientation = LinearLayout.HORIZONTAL
            gravity = Gravity.CENTER_VERTICAL
            layoutParams = LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT,
                ViewGroup.LayoutParams.WRAP_CONTENT
            )
        }

        val titleCol = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            layoutParams = LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f)
        }

        val titleView = TextView(this).apply {
            text = if (displayTitle.isNotEmpty()) displayTitle else "官方安全网页登录"
            setTextColor(titleColor)
            setTextSize(TypedValue.COMPLEX_UNIT_SP, 15f)
            maxLines = 1
            ellipsize = TextUtils.TruncateAt.END
        }

        hostLabel = TextView(this).apply {
            text = Uri.parse(targetUrl).host ?: targetUrl
            setTextColor(subColor)
            setTextSize(TypedValue.COMPLEX_UNIT_SP, 12f)
            maxLines = 1
            ellipsize = TextUtils.TruncateAt.END
        }

        titleCol.addView(titleView)
        titleCol.addView(hostLabel)

        val doneBtn = Button(this).apply {
            text = "我已登录"
            isAllCaps = false
            setTextColor(accentTextColor)
            setBackgroundColor(Color.TRANSPARENT)
            stateListAnimator = null
            minHeight = dp(40)
            minWidth = dp(44)
            setTextSize(TypedValue.COMPLEX_UNIT_SP, 14f)
            setPadding(dp(10), dp(4), dp(8), dp(4))
            setOnClickListener {
                hostLabel.text = "正在检测登录状态…"
                inspectAndDeliverAsync(force = true, responseBody = "", fromUserClick = true)
            }
        }

        val closeBtn = Button(this).apply {
            text = "取消"
            isAllCaps = false
            setTextColor(subColor)
            setBackgroundColor(Color.TRANSPARENT)
            stateListAnimator = null
            minHeight = dp(40)
            minWidth = dp(44)
            setTextSize(TypedValue.COMPLEX_UNIT_SP, 14f)
            setPadding(dp(8), dp(4), dp(10), dp(4))
            setOnClickListener {
                setResult(RESULT_CANCELED)
                finish()
            }
        }

        topRow.addView(titleCol)
        topRow.addView(doneBtn)
        topRow.addView(closeBtn)

        val toolRow = LinearLayout(this).apply {
            orientation = LinearLayout.HORIZONTAL
            gravity = Gravity.CENTER_VERTICAL
            setPadding(0, dp(2), dp(4), 0)
            layoutParams = LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT,
                ViewGroup.LayoutParams.WRAP_CONTENT
            )
        }

        val tipView = TextView(this).apply {
            text = "电脑版页面防跳下载页 · 登录后自动返回"
            setTextColor(subColor)
            setTextSize(TypedValue.COMPLEX_UNIT_SP, 11f)
            maxLines = 1
            ellipsize = TextUtils.TruncateAt.END
            layoutParams = LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f)
        }

        uaToggleBtn = Button(this).apply {
            text = "切手机版"
            isAllCaps = false
            setTextColor(accentTextColor)
            setBackgroundColor(Color.TRANSPARENT)
            stateListAnimator = null
            minHeight = dp(32)
            minWidth = dp(40)
            setTextSize(TypedValue.COMPLEX_UNIT_SP, 12f)
            setPadding(dp(8), dp(2), dp(8), dp(2))
            setOnClickListener {
                if (!this@LoginWebViewActivity::webView.isInitialized) return@setOnClickListener
                isDesktopMode = !isDesktopMode
                webView.settings.userAgentString = if (isDesktopMode) DESKTOP_CHROME_UA else mobileUserAgent
                text = if (isDesktopMode) "切手机版" else "切电脑版"
                tipView.text = if (isDesktopMode) {
                    "电脑版页面防跳下载页 · 登录后自动返回"
                } else {
                    "已切手机版 · 遇推广页可切回电脑版"
                }
                webView.loadUrl(targetUrl)
            }
        }

        val refreshBtn = Button(this).apply {
            text = "刷新"
            isAllCaps = false
            setTextColor(accentTextColor)
            setBackgroundColor(Color.TRANSPARENT)
            stateListAnimator = null
            minHeight = dp(32)
            minWidth = dp(40)
            setTextSize(TypedValue.COMPLEX_UNIT_SP, 12f)
            setPadding(dp(8), dp(2), dp(8), dp(2))
            setOnClickListener {
                if (this@LoginWebViewActivity::webView.isInitialized) {
                    webView.reload()
                }
            }
        }

        toolRow.addView(tipView)
        toolRow.addView(uaToggleBtn)
        toolRow.addView(refreshBtn)

        header.addView(topRow)
        header.addView(toolRow)

        val headerDivider = View(this).apply {
            setBackgroundColor(dividerColor)
            layoutParams = LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT,
                1
            )
        }

        progressBar = ProgressBar(this, null, android.R.attr.progressBarStyleHorizontal).apply {
            isIndeterminate = false
            max = 100
            layoutParams = LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT,
                dp(3)
            )
        }

        webView = WebView(this).apply {
            layoutParams = LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT,
                0,
                1f
            )
            settings.apply {
                mobileUserAgent = userAgentString.orEmpty()
                userAgentString = DESKTOP_CHROME_UA
                javaScriptEnabled = true
                domStorageEnabled = true
                databaseEnabled = false
                allowFileAccess = false
                allowContentAccess = false
                useWideViewPort = true
                loadWithOverviewMode = true
                setSupportZoom(true)
                builtInZoomControls = true
                displayZoomControls = false
                setSupportMultipleWindows(true)
                javaScriptCanOpenWindowsAutomatically = true
                mixedContentMode = WebSettings.MIXED_CONTENT_NEVER_ALLOW
            }
            addJavascriptInterface(CaptureJsBridge(), "RockPanCaptureBridge")
            webChromeClient = object : WebChromeClient() {
                override fun onProgressChanged(view: WebView?, newProgress: Int) {
                    progressBar.progress = newProgress
                    progressBar.visibility = if (newProgress in 1..99) View.VISIBLE else View.GONE
                }

                override fun onCreateWindow(
                    view: WebView?,
                    isDialog: Boolean,
                    isUserGesture: Boolean,
                    resultMsg: Message?
                ): Boolean {
                    val ctx = view?.context ?: return false
                    val transport = resultMsg?.obj as? WebView.WebViewTransport ?: return false
                    val popupWebView = WebView(ctx).apply {
                        webViewClient = object : WebViewClient() {
                            override fun shouldOverrideUrlLoading(
                                subView: WebView?,
                                request: WebResourceRequest?
                            ): Boolean {
                                val nextUrl = normalizeOfficialUrl(request?.url?.toString())
                                if (nextUrl != null && this@LoginWebViewActivity::webView.isInitialized) {
                                    this@LoginWebViewActivity.webView.loadUrl(nextUrl)
                                }
                                mainHandler.post { runCatching { subView?.destroy() } }
                                return true
                            }
                        }
                    }
                    transport.webView = popupWebView
                    resultMsg.sendToTarget()
                    return true
                }
            }
            webViewClient = object : WebViewClient() {
                override fun shouldOverrideUrlLoading(
                    view: WebView?,
                    request: WebResourceRequest?
                ): Boolean {
                    val raw = request?.url?.toString() ?: return false
                    val normalized = normalizeOfficialUrl(raw) ?: return true
                    if (!normalized.equals(raw, ignoreCase = true)) {
                        view?.loadUrl(normalized)
                        return true
                    }
                    return false
                }

                override fun onPageStarted(view: WebView?, url: String?, favicon: android.graphics.Bitmap?) {
                    super.onPageStarted(view, url, favicon)
                    if (!url.isNullOrBlank() && isAllowedOfficialHttpsUrl(url)) {
                        pageUrlCache = url
                    }
                    val host = runCatching { Uri.parse(url).host }.getOrNull()
                    if (!host.isNullOrBlank()) {
                        hostLabel.text = host
                    }
                    injectSafeCaptureHooks()
                }

                override fun onPageFinished(view: WebView?, url: String?) {
                    super.onPageFinished(view, url)
                    if (!url.isNullOrBlank() && isAllowedOfficialHttpsUrl(url)) {
                        pageUrlCache = url
                    }
                    injectSafeCaptureHooks()
                    inspectAndDeliverAsync(force = false, responseBody = "")
                }

                override fun onReceivedError(
                    view: WebView?,
                    request: WebResourceRequest?,
                    error: WebResourceError?
                ) {
                    super.onReceivedError(view, request, error)
                    if (request?.isForMainFrame == true) {
                        hostLabel.text = "页面加载受阻（可点上方刷新或切换电脑/手机版）"
                    }
                }

                override fun shouldInterceptRequest(
                    view: WebView?,
                    request: WebResourceRequest?
                ): WebResourceResponse? {
                    val reqUrl = request?.url?.toString() ?: return null
                    if (isAllowedOfficialHttpsUrl(reqUrl)) {
                        request.requestHeaders?.forEach { (k, v) ->
                            val low = k.lowercase()
                            if (low == "authorization" || low == "accesstoken" || low == "access_token" || low == "cookie") {
                                if (v.isNotBlank()) {
                                    reqHeaders[low] = v.trim()
                                }
                            }
                        }
                    }
                    return null
                }
            }
        }

        CookieManager.getInstance().setAcceptCookie(true)
        CookieManager.getInstance().setAcceptThirdPartyCookies(webView, true)

        root.addView(header)
        root.addView(headerDivider)
        root.addView(progressBar)
        root.addView(webView)
        root.setOnApplyWindowInsetsListener { _, insets ->
            applySystemBarInsets(root, header, insets)
            insets
        }
        setContentView(root)
        root.requestApplyInsets()

        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU) {
            val cb = OnBackInvokedCallback {
                handleBackNavigation()
            }
            backInvokedCallback = cb
            onBackInvokedDispatcher.registerOnBackInvokedCallback(
                OnBackInvokedDispatcher.PRIORITY_DEFAULT,
                cb
            )
        }

        webView.loadUrl(targetUrl)
        mainHandler.postDelayed(pollRunnable, POLL_INTERVAL_MS)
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
        val bgColor = if (isDark) Color.BLACK else Color.parseColor("#F2F2F7")
        window.decorView.setBackgroundColor(bgColor)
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
    private fun applySystemBarInsets(root: LinearLayout, header: LinearLayout, insets: WindowInsets) {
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
        header.setPadding(dp(16), dp(10) + topPx, dp(8), dp(10))
        root.setPadding(leftPx, 0, rightPx, bottomPx)
    }

    override fun onDestroy() {
        mainHandler.removeCallbacks(pollRunnable)
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU) {
            (backInvokedCallback as? OnBackInvokedCallback)?.let { cb ->
                runCatching { onBackInvokedDispatcher.unregisterOnBackInvokedCallback(cb) }
            }
            backInvokedCallback = null
        }
        clearCapturedOriginCookies()
        if (this::webView.isInitialized) {
            webView.removeJavascriptInterface("RockPanCaptureBridge")
            webView.destroy()
        }
        netPool.shutdownNow()
        super.onDestroy()
    }

    private fun handleBackNavigation() {
        if (this::webView.isInitialized && webView.canGoBack()) {
            webView.goBack()
            return
        }
        setResult(RESULT_CANCELED)
        finish()
    }

    @Deprecated("Deprecated in Java")
    override fun onBackPressed() {
        if (this::webView.isInitialized && webView.canGoBack()) {
            webView.goBack()
            return
        }
        setResult(RESULT_CANCELED)
        super.onBackPressed()
    }

    private fun dp(v: Int): Int {
        return TypedValue.applyDimension(
            TypedValue.COMPLEX_UNIT_DIP,
            v.toFloat(),
            resources.displayMetrics
        ).toInt()
    }

    /**
     * 规范化跳转链接：
     * - 拦截黑名单域与非 HTTP/HTTPS 的唤醒 App Scheme（避免跳错页或报错）；
     * - 若遇官方 HTTP 中转跳转，自动升级为 HTTPS 以免被拦截导致白屏/死链。
     */
    private fun normalizeOfficialUrl(raw: String?): String? {
        val clean = raw?.trim() ?: return null
        val uri = runCatching { Uri.parse(clean) }.getOrNull() ?: return null
        val scheme = uri.scheme?.lowercase().orEmpty()
        if (scheme != "https" && scheme != "http") return null
        val host = uri.host?.lowercase()?.trim().orEmpty()
        if (host.isEmpty()) return null
        if (host == "oplist.org" || host.endsWith(".oplist.org") ||
            host == "extscreen.com" || host.endsWith(".extscreen.com")
        ) {
            return null
        }
        return if (scheme == "http") {
            uri.buildUpon().scheme("https").build().toString()
        } else {
            clean
        }
    }

    private fun isAllowedOfficialHttpsUrl(raw: String?): Boolean {
        val clean = raw?.trim() ?: return false
        val uri = runCatching { Uri.parse(clean) }.getOrNull() ?: return false
        if (!uri.scheme.equals("https", ignoreCase = true)) {
            return false
        }
        val host = uri.host?.lowercase()?.trim().orEmpty()
        if (host.isEmpty()) return false
        if (host == "oplist.org" || host.endsWith(".oplist.org") ||
            host == "extscreen.com" || host.endsWith(".extscreen.com")
        ) {
            return false
        }
        return true
    }

    private fun isAllowedLoopbackDeliverUrl(raw: String?): Boolean {
        val clean = raw?.trim() ?: return false
        val uri = runCatching { Uri.parse(clean) }.getOrNull() ?: return false
        val host = uri.host?.lowercase().orEmpty()
        val path = uri.path.orEmpty()
        return uri.scheme.equals("http", ignoreCase = true) &&
            host == "127.0.0.1" &&
            path.startsWith("/__scan_ipc/")
    }

    private fun injectSafeCaptureHooks() {
        if (!this::webView.isInitialized || isFinishing || isDestroyed) return
        val script = """
            (function(){
              if (window.__rockpanAndroidCap) return;
              window.__rockpanAndroidCap = true;
              function emitBody(text) {
                try {
                  if (typeof text !== 'string' || text.length < 16 || text.length > 131072) return;
                  if (text.indexOf('refresh_token') >= 0 || text.indexOf('refreshToken') >= 0 ||
                      text.indexOf('access_token') >= 0 || text.indexOf('accessToken') >= 0 ||
                      text.indexOf('bizExt') >= 0 || text.indexOf('authorization') >= 0) {
                    window.RockPanCaptureBridge && window.RockPanCaptureBridge.postCapture(text, '');
                  }
                } catch(_) {}
              }
              var origSetHdr = XMLHttpRequest.prototype.setRequestHeader;
              XMLHttpRequest.prototype.setRequestHeader = function(k, v) {
                try {
                  var kl = String(k || '').toLowerCase();
                  if (kl === 'authorization' || kl === 'accesstoken') {
                    window.RockPanCaptureBridge && window.RockPanCaptureBridge.postCapture('', k + ':' + v);
                  }
                } catch(_) {}
                return origSetHdr.apply(this, arguments);
              };
              var origOpen = XMLHttpRequest.prototype.open;
              XMLHttpRequest.prototype.open = function() {
                this.addEventListener('load', function() { emitBody(this.responseText); });
                return origOpen.apply(this, arguments);
              };
              if (window.fetch) {
                var origFetch = window.fetch;
                window.fetch = function(input, init) {
                  return origFetch.apply(this, arguments).then(function(resp) {
                    try {
                      if (resp && typeof resp.clone === 'function') {
                        resp.clone().text().then(emitBody).catch(function(){});
                      }
                    } catch(_) {}
                    return resp;
                  });
                };
              }
              function scanStorage(store) {
                try {
                  if (!store) return;
                  for (var i = 0; i < store.length; i++) {
                    var key = String(store.key(i) || '');
                    var kl = key.toLowerCase();
                    var val = String(store.getItem(key) || '');
                    if (kl.indexOf('token') >= 0 || kl.indexOf('auth') >= 0 ||
                        kl.indexOf('user') >= 0 || kl.indexOf('session') >= 0 ||
                        kl.indexOf('orches') >= 0 || kl.indexOf('wo') >= 0 ||
                        kl.indexOf('bizext') >= 0) {
                      emitBody(val);
                    } else if (val.length >= 16 && val.length <= 131072) {
                      emitBody(val);
                    }
                  }
                } catch(_) {}
              }
              scanStorage(window.localStorage);
              scanStorage(window.sessionStorage);
            })();
        """.trimIndent()
        webView.evaluateJavascript(script, null)
    }

    private fun collectCookiesSnapshot(currentPageUrl: String): Pair<JSONArray, String> {
        val cm = CookieManager.getInstance()
        val urlsToCheck = LinkedHashSet<String>()
        urlsToCheck.add(targetUrl)
        if (isAllowedOfficialHttpsUrl(currentPageUrl)) {
            urlsToCheck.add(currentPageUrl)
        }
        urlsToCheck.addAll(captureOrigins)

        val seenKeys = HashSet<String>()
        val arr = JSONArray()
        val digestBuilder = StringBuilder()

        for (u in urlsToCheck) {
            val rawCookie = cm.getCookie(u) ?: continue
            val domain = runCatching { Uri.parse(u).host?.lowercase().orEmpty() }.getOrDefault("")
            for (seg in rawCookie.split(';')) {
                val idx = seg.indexOf('=')
                if (idx <= 0) continue
                val name = seg.substring(0, idx).trim()
                val valStr = seg.substring(idx + 1).trim()
                if (name.isEmpty() || valStr.isEmpty()) continue
                val key = "$domain|$name"
                if (seenKeys.add(key)) {
                    arr.put(
                        JSONObject()
                            .put("name", name)
                            .put("value", valStr)
                            .put("domain", domain)
                    )
                    digestBuilder.append(key).append('=').append(valStr.length).append(';')
                }
            }
        }
        digestBuilder.append('|').append(reqHeaders.size)
        return arr to digestBuilder.toString()
    }

    private fun inspectAndDeliverAsync(force: Boolean, responseBody: String, fromUserClick: Boolean = false) {
        if (finishedSuccessfully.get()) return
        val currentPageUrl = pageUrlCache.ifEmpty { targetUrl }
        val (cookieArr, digest) = collectCookiesSnapshot(currentPageUrl)
        if (!force && responseBody.isEmpty() && cookieArr.length() == 0 && reqHeaders.isEmpty()) {
            return
        }
        if (fromUserClick && responseBody.isEmpty() && cookieArr.length() == 0 && reqHeaders.isEmpty()) {
            hostLabel.text = "暂未检测到已登录态，请先完成页面登录再点检测"
            return
        }
        if (!force && responseBody.isEmpty() && digest == lastCookieDigest && pollTickCount % 3 != 0) {
            return
        }
        lastCookieDigest = digest

        val payload = JSONObject()
            .put("native_capture", true)
            .put("capture_source", "android_webview_cookies")
            .put("provider", provider)
            .put("source_url", currentPageUrl)
            .put("cookies", cookieArr)

        if (reqHeaders.isNotEmpty()) {
            val hdrObj = JSONObject()
            reqHeaders.forEach { (k, v) -> hdrObj.put(k, v) }
            payload.put("request_headers", hdrObj)
        }
        if (responseBody.isNotEmpty()) {
            payload.put("response_body", responseBody)
        }

        if (!postingNow.compareAndSet(false, true)) {
            return
        }

        netPool.execute {
            try {
                val conn = (URL(deliverUrl).openConnection() as HttpURLConnection).apply {
                    requestMethod = "POST"
                    connectTimeout = 5000
                    readTimeout = 8000
                    doOutput = true
                    setRequestProperty("Content-Type", "application/json; charset=utf-8")
                    setRequestProperty("X-RockPan-IPC", ipcKey)
                }
                OutputStreamWriter(conn.outputStream, Charsets.UTF_8).use { writer ->
                    writer.write(payload.toString())
                }
                val code = conn.responseCode
                conn.disconnect()
                if (code == HttpURLConnection.HTTP_OK && finishedSuccessfully.compareAndSet(false, true)) {
                    mainHandler.post {
                        setResult(RESULT_OK, Intent().putExtra(EXTRA_PROVIDER, provider))
                        finish()
                    }
                } else if (code == HttpURLConnection.HTTP_ACCEPTED && fromUserClick) {
                    mainHandler.post {
                        if (!isFinishing && !isDestroyed) {
                            hostLabel.text = "暂未检测到已登录态，请先完成页面登录再点检测"
                        }
                    }
                }
            } catch (_: Exception) {
                // 等待用户继续完成页面登录操作
            } finally {
                postingNow.set(false)
            }
        }
    }

    /**
     * 安全隔离：仅删除第三方官方登录域的 Cookie，严禁调用 removeAllCookies 误清 127.0.0.1 主会话。
     */
    private fun clearCapturedOriginCookies() {
        val cm = CookieManager.getInstance()
        val origins = LinkedHashSet<String>()
        if (targetUrl.startsWith("https://")) origins.add(targetUrl)
        origins.addAll(captureOrigins)

        for (origin in origins) {
            val raw = cm.getCookie(origin) ?: continue
            val host = runCatching { Uri.parse(origin).host?.lowercase().orEmpty() }.getOrDefault("")
            val baseDomain = extractRegistrableDomain(host)
            for (seg in raw.split(';')) {
                val idx = seg.indexOf('=')
                if (idx <= 0) continue
                val name = seg.substring(0, idx).trim()
                if (name.isEmpty()) continue
                cm.setCookie(origin, "$name=; Max-Age=0; path=/")
                if (baseDomain.isNotEmpty()) {
                    cm.setCookie(origin, "$name=; Max-Age=0; path=/; domain=.$baseDomain")
                }
            }
        }
        cm.flush()
    }

    private fun extractRegistrableDomain(host: String): String {
        val parts = host.split('.').filter { it.isNotBlank() }
        if (parts.size < 2) return host
        val tail2 = parts.takeLast(2).joinToString(".")
        return if ((tail2 == "com.cn" || tail2 == "net.cn") && parts.size >= 3) {
            parts.takeLast(3).joinToString(".")
        } else {
            tail2
        }
    }

    inner class CaptureJsBridge {
        @JavascriptInterface
        fun postCapture(responseBody: String?, headerLine: String?) {
            if (!headerLine.isNullOrBlank() && headerLine.contains(":")) {
                val parts = headerLine.split(":", limit = 2)
                val hk = parts[0].trim().lowercase()
                val hv = parts[1].trim()
                if (hk.isNotEmpty() && hv.isNotEmpty()) {
                    reqHeaders[hk] = hv
                }
            }
            inspectAndDeliverAsync(force = true, responseBody = responseBody?.trim().orEmpty())
        }
    }

    companion object {
        const val EXTRA_PROVIDER = "provider"
        const val EXTRA_TITLE = "title"
        const val EXTRA_TARGET_URL = "target_url"
        const val EXTRA_DELIVER_URL = "deliver_url"
        const val EXTRA_IPC_KEY = "ipc_key"
        const val EXTRA_CAPTURE_ORIGINS = "capture_origins"
        private const val POLL_INTERVAL_MS = 1200L
        private const val DESKTOP_CHROME_UA =
            "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/126.0.0.0 Safari/537.36"
    }
}
