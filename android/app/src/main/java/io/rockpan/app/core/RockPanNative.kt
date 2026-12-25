package io.rockpan.app.core

import android.Manifest
import android.content.Context
import android.content.pm.PackageManager
import android.os.Build
import android.os.Environment
import android.os.PowerManager
import android.system.Os
import io.rockpan.app.security.KeystoreManager
import org.json.JSONArray
import org.json.JSONObject
import java.io.File

/**
 * 对应 cmd/rockpan-android/jni_android.go 中导出的静态 JNI 符号。
 * 所有跨边界交互统一走紧凑 JSON，避免细粒度频繁跨 JNI 调用开销。
 */
object RockPanNative {
    init {
        System.loadLibrary("rockpan")
    }

    @JvmStatic
    external fun nativeStart(cfgJson: String): String

    @JvmStatic
    external fun nativeCall(reqJson: String): String

    @JvmStatic
    external fun nativeStop(): String
}

class BridgeException(val errClass: String, message: String) : Exception(message)

/**
 * Go 核心启动后暴露的本机回环连接端点。
 * apiToken 仅保存在进程内存中供 OkHttp 客户端鉴权使用，严禁写入磁盘或日志（见 D-024）。
 */
data class CoreEndpoints(
    val apiBaseUrl: String,
    val apiToken: String,
    val gwBaseUrl: String,
    val launchUrl: String
)

object CoreBridge {
    const val AUTHORITY = "io.rockpan.documents"

    @Volatile
    private var lastLaunchUrl: String = ""

    @Volatile
    private var lastEndpoints: CoreEndpoints? = null

    fun currentEndpoints(): CoreEndpoints? = lastEndpoints

    @Synchronized
    fun ensureStarted(context: Context, foregroundRunning: Boolean = false): JSONObject {
        val appCtx = context.applicationContext
        val dataDir = File(appCtx.filesDir, "rockpan").apply { mkdirs() }
        val cacheDir = File(appCtx.cacheDir, "rockpan-staging").apply { mkdirs() }
        // 须在首次加载 librockpan.so 前设置 POSIX 环境变量，确保 modernc.org/libc 冻结 Xenviron 时已有可写临时目录。
        val tmpDir = File(appCtx.cacheDir, "rockpan-tmp").apply { mkdirs() }
        runCatching {
            Os.setenv("TMPDIR", tmpDir.absolutePath, true)
            Os.setenv("SQLITE_TMPDIR", tmpDir.absolutePath, true)
        }
        val extDownloadsDir = resolveExternalDownloadsDir(appCtx)
        val seedB64 = KeystoreManager.loadOrCreateSeedBase64(appCtx)

        val cfg = JSONObject().apply {
            put("data_dir", dataDir.absolutePath)
            put("cache_dir", cacheDir.absolutePath)
            put("external_downloads_dir", extDownloadsDir)
            put("keystore_seed_b64", seedB64)
            put("authority", AUTHORITY)
            put("hints", buildRuntimeHints(appCtx, foregroundRunning))
        }

        val resp = parseEnvelope(RockPanNative.nativeStart(cfg.toString()))
        val launch = resp.optString("launch_url", "")
        val apiBase = resp.optString("api_base_url", "")
        val apiToken = resp.optString("api_token", "")
        val gwBase = resp.optString("gw_base_url", "")
        if (launch.isNotEmpty()) {
            lastLaunchUrl = launch
        }
        if (apiBase.isNotEmpty() && apiToken.isNotEmpty()) {
            lastEndpoints = CoreEndpoints(
                apiBaseUrl = apiBase,
                apiToken = apiToken,
                gwBaseUrl = gwBase,
                launchUrl = launch
            )
        }
        return resp
    }

    fun call(req: JSONObject): JSONObject {
        val raw = RockPanNative.nativeCall(req.toString())
        return parseEnvelope(raw)
    }

    @Synchronized
    fun restartCore(context: Context, foregroundRunning: Boolean = true): JSONObject {
        runCatching { RockPanNative.nativeStop() }
        return ensureStarted(context, foregroundRunning)
    }

    fun syncRuntimeHints(context: Context, foregroundRunning: Boolean): JSONObject {
        val req = JSONObject().apply {
            put("op", "update_hints")
            put("hints", buildRuntimeHints(context.applicationContext, foregroundRunning))
        }
        return call(req)
    }

    fun reportPowerState(charging: Boolean, batteryPct: Int): JSONObject {
        val req = JSONObject().apply {
            put("op", "set_power")
            put("charging", charging)
            put("battery_pct", batteryPct.coerceIn(0, 100))
        }
        return call(req)
    }

    fun triggerPhotoBackupTick(sourceDirs: List<String>? = null): JSONObject {
        val req = JSONObject().apply {
            put("op", "photo_backup_tick")
            if (!sourceDirs.isNullOrEmpty()) {
                val arr = JSONArray()
                for (dir in sourceDirs) {
                    val clean = dir.trim()
                    if (clean.isNotEmpty()) {
                        arr.put(clean)
                    }
                }
                if (arr.length() > 0) {
                    put("source_dirs", arr)
                }
            }
        }
        return call(req)
    }

    fun fetchPhotoBackupConfig(context: Context? = null): JSONObject {
        if (context != null) {
            ensureStarted(context.applicationContext, foregroundRunning = false)
        }
        return call(JSONObject().put("op", "photo_backup_config"))
    }

    fun buildRuntimeHints(appCtx: Context, foregroundRunning: Boolean): JSONObject {
        val pm = appCtx.getSystemService(Context.POWER_SERVICE) as? PowerManager
        val unrestricted = pm?.isIgnoringBatteryOptimizations(appCtx.packageName) ?: false
        val notificationsGranted = isNotificationsGranted(appCtx)
        val storageGranted = isStorageAllFilesGranted(appCtx)
        val extDownloadsDir = resolveExternalDownloadsDir(appCtx)
        return JSONObject().apply {
            put("manufacturer", Build.MANUFACTURER ?: "")
            put("brand", Build.BRAND ?: "")
            put("sdk_int", Build.VERSION.SDK_INT)
            put("battery_unrestricted", unrestricted)
            put("foreground_service", foregroundRunning)
            put("notifications_granted", notificationsGranted)
            put("storage_all_files_granted", storageGranted)
            put("external_downloads_dir", extDownloadsDir)
            put("authority", AUTHORITY)
        }
    }

    private fun resolveExternalDownloadsDir(appCtx: Context): String {
        return runCatching {
            appCtx.getExternalFilesDir(Environment.DIRECTORY_DOWNLOADS)
                ?.apply { mkdirs() }
                ?.absolutePath ?: ""
        }.getOrDefault("")
    }

    private fun isNotificationsGranted(appCtx: Context): Boolean {
        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.TIRAMISU) {
            return true
        }
        return appCtx.checkSelfPermission(Manifest.permission.POST_NOTIFICATIONS) ==
            PackageManager.PERMISSION_GRANTED
    }

    private fun isStorageAllFilesGranted(appCtx: Context): Boolean {
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.R) {
            return Environment.isExternalStorageManager()
        }
        return appCtx.checkSelfPermission(Manifest.permission.READ_EXTERNAL_STORAGE) ==
            PackageManager.PERMISSION_GRANTED
    }

    private fun parseEnvelope(rawJson: String): JSONObject {
        val root = JSONObject(rawJson)
        if (!root.optBoolean("ok", false)) {
            val ec = root.optString("ec", "unknown")
            val msg = root.optString("err", "Go core bridge error")
            throw BridgeException(ec, msg)
        }
        return root.optJSONObject("d") ?: JSONObject()
    }
}
