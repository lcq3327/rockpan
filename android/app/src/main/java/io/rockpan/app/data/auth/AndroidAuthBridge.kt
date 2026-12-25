package io.rockpan.app.data.auth

import android.content.ContentValues
import android.content.Context
import android.content.Intent
import android.net.Uri
import android.os.Build
import android.os.Bundle
import android.os.Environment
import android.provider.MediaStore
import android.util.Base64
import io.rockpan.app.LoginWebViewActivity
import io.rockpan.app.ui.screens.files.sanitizeDownloadFilename
import java.io.File
import java.net.URI

/**
 * 安卓原生多通道登录与扫码辅助桥接（替代旧版 WebView JavascriptInterface）：
 * 1. 官方 HTTPS 授权域名校验（使用纯 JDK URI 以便 JVM 单测直接覆盖）；
 * 2. 零依赖 Chrome Custom Tabs 唤起系统浏览器；
 * 3. 安全构造指向 LoginWebViewActivity 的受控网页登录 Intent；
 * 4. 二维码存系统相册（API 29+ MediaStore 原子落盘）与一键唤起官方网盘 App。
 */
object AndroidAuthBridge {

    private const val MAX_QR_BYTES = 4 * 1024 * 1024

    fun isAllowedOfficialAuthUrl(rawUrl: String?): Boolean {
        val clean = rawUrl?.trim() ?: return false
        val uri = runCatching { URI(clean) }.getOrNull() ?: return false
        if (!uri.scheme.equals("https", ignoreCase = true)) return false
        val host = uri.host?.lowercase()?.trim().orEmpty()
        if (host.isEmpty()) return false
        if (host == "oplist.org" || host.endsWith(".oplist.org") ||
            host == "extscreen.com" || host.endsWith(".extscreen.com")
        ) {
            return false
        }
        return true
    }

    fun isAllowedLoopbackDeliverUrl(rawUrl: String?): Boolean {
        val clean = rawUrl?.trim() ?: return false
        val uri = runCatching { URI(clean) }.getOrNull() ?: return false
        val host = uri.host?.lowercase().orEmpty()
        val path = uri.rawPath.orEmpty()
        return uri.scheme.equals("http", ignoreCase = true) &&
            host == "127.0.0.1" &&
            path.startsWith("/__scan_ipc/")
    }

    fun openExternalAuthBrowser(context: Context, rawUrl: String): Boolean {
        if (!isAllowedOfficialAuthUrl(rawUrl)) return false
        val uri = Uri.parse(rawUrl.trim())
        val customTabExtras = Bundle().apply {
            putBinder("android.support.customtabs.extra.SESSION", null)
            putInt("android.support.customtabs.extra.TITLE_VISIBILITY", 1)
            putInt("android.support.customtabs.extra.SHARE_STATE", 2)
        }
        val customTabIntent = Intent(Intent.ACTION_VIEW, uri).apply {
            addCategory(Intent.CATEGORY_BROWSABLE)
            putExtras(customTabExtras)
            addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
        }
        if (runCatching { context.startActivity(customTabIntent) }.isSuccess) {
            return true
        }
        val fallback = Intent(Intent.ACTION_VIEW, uri).apply {
            addCategory(Intent.CATEGORY_BROWSABLE)
            addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
        }
        return runCatching { context.startActivity(fallback) }.isSuccess
    }

    fun buildInAppLoginIntent(
        context: Context,
        provider: String,
        title: String,
        targetUrl: String,
        deliverUrl: String,
        ipcKey: String,
        captureOrigins: List<String>
    ): Intent? {
        val cleanTarget = targetUrl.trim()
        val cleanDeliver = deliverUrl.trim()
        val cleanKey = ipcKey.trim()
        if (!isAllowedOfficialAuthUrl(cleanTarget) ||
            !isAllowedLoopbackDeliverUrl(cleanDeliver) ||
            cleanKey.isEmpty()
        ) {
            return null
        }
        val safeOrigins = captureOrigins
            .map { it.trim() }
            .filter { isAllowedOfficialAuthUrl(it) }
            .toTypedArray()

        return Intent(context, LoginWebViewActivity::class.java).apply {
            putExtra(LoginWebViewActivity.EXTRA_PROVIDER, provider.trim())
            putExtra(LoginWebViewActivity.EXTRA_TITLE, title.trim())
            putExtra(LoginWebViewActivity.EXTRA_TARGET_URL, cleanTarget)
            putExtra(LoginWebViewActivity.EXTRA_DELIVER_URL, cleanDeliver)
            putExtra(LoginWebViewActivity.EXTRA_IPC_KEY, cleanKey)
            putExtra(LoginWebViewActivity.EXTRA_CAPTURE_ORIGINS, safeOrigins)
        }
    }

    fun decodeBase64ImageBytes(dataUrl: String): ByteArray? {
        val raw = dataUrl.trim()
        if (raw.isEmpty()) return null
        val payloadB64 = raw.substringAfter(",", raw)
        val bytes = runCatching { Base64.decode(payloadB64, Base64.DEFAULT) }.getOrNull() ?: return null
        if (bytes.isEmpty() || bytes.size > MAX_QR_BYTES) return null
        return bytes
    }

    fun saveQRImageToGallery(
        context: Context,
        base64DataUrl: String,
        filename: String
    ): Result<String> {
        val bytes = decodeBase64ImageBytes(base64DataUrl)
            ?: return Result.failure(IllegalArgumentException("二维码图像解码失败或大小异常"))
        val safeName = sanitizeDownloadFilename(filename.ifBlank { "rockpan-qr.png" }, "rockpan-qr.png")
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.Q) {
            val values = ContentValues().apply {
                put(MediaStore.Images.Media.DISPLAY_NAME, safeName)
                put(MediaStore.Images.Media.MIME_TYPE, "image/png")
                put(MediaStore.Images.Media.RELATIVE_PATH, Environment.DIRECTORY_PICTURES + "/RockPan")
                put(MediaStore.Images.Media.IS_PENDING, 1)
            }
            val resolver = context.contentResolver
            val itemUri = runCatching {
                resolver.insert(MediaStore.Images.Media.EXTERNAL_CONTENT_URI, values)
            }.getOrNull() ?: return Result.failure(IllegalStateException("写入系统相册失败"))
            return try {
                resolver.openOutputStream(itemUri)?.use { out ->
                    out.write(bytes)
                } ?: throw IllegalStateException("无法打开相册写入流")
                resolver.update(
                    itemUri,
                    ContentValues().apply { put(MediaStore.Images.Media.IS_PENDING, 0) },
                    null,
                    null
                )
                Result.success("Pictures/RockPan/$safeName")
            } catch (err: Exception) {
                runCatching { resolver.delete(itemUri, null, null) }
                Result.failure(err)
            }
        }
        return runCatching {
            val dir = context.getExternalFilesDir(Environment.DIRECTORY_PICTURES) ?: context.filesDir
            dir.mkdirs()
            val outFile = File(dir, safeName)
            outFile.writeBytes(bytes)
            outFile.absolutePath
        }
    }

    fun packagesForCloudDriver(driverName: String): List<String> = when (driverName.trim()) {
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

    fun launchOfficialCloudApp(context: Context, driverName: String): Boolean {
        val pkgs = packagesForCloudDriver(driverName)
        for (pkg in pkgs) {
            val launch = context.packageManager.getLaunchIntentForPackage(pkg) ?: continue
            launch.addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
            if (runCatching { context.startActivity(launch) }.isSuccess) {
                return true
            }
        }
        return false
    }
}
