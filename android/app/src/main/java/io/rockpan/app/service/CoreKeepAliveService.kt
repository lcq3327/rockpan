package io.rockpan.app.service

import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.app.Service
import android.content.Context
import android.content.Intent
import android.os.Handler
import android.os.IBinder
import android.os.Looper
import android.os.PowerManager
import io.rockpan.app.MainActivity
import io.rockpan.app.R
import io.rockpan.app.core.CoreBridge
import io.rockpan.app.data.mount.AndroidFuseMountManager
import kotlinx.coroutines.runBlocking
import org.json.JSONObject
import java.util.concurrent.Executors
import java.util.concurrent.atomic.AtomicInteger

/**
 * 设计方案 §11.2 / §11.4：常驻前台服务 + 30 秒健康探针断线自愈。
 * 通知栏实时显示已激活挂载数量；若连续 3 次健康检查失败，自动重启 Go 核心恢复挂载。
 */
class CoreKeepAliveService : Service() {

    private val worker = Executors.newSingleThreadExecutor()
    private val mainHandler = Handler(Looper.getMainLooper())
    private val consecutiveFailures = AtomicInteger(0)
    private var wakeLock: PowerManager.WakeLock? = null
    private var networkMonitor: NetworkMonitor? = null

    private val healthTickRunnable = object : Runnable {
        override fun run() {
            worker.execute { checkHealthAndSelfHeal() }
            mainHandler.postDelayed(this, HEALTH_INTERVAL_MS)
        }
    }

    override fun onCreate() {
        super.onCreate()
        ensureChannel()
        startForeground(NOTIFICATION_ID, buildNotification(0, "正在初始化加密保险箱与挂载核心..."))
        acquireLightWakeLock()
        networkMonitor = NetworkMonitor(applicationContext, worker).also { it.start() }

        worker.execute {
            runCatching {
                CoreBridge.ensureStarted(applicationContext, foregroundRunning = true)
                CoreBridge.syncRuntimeHints(applicationContext, foregroundRunning = true)
                networkMonitor?.pushCurrentState(force = true)
                runCatching { PhotoBackupJobService.syncFromCoreConfig(applicationContext) }
                checkHealthAndSelfHeal()
            }
        }
        mainHandler.postDelayed(healthTickRunnable, HEALTH_INTERVAL_MS)
    }

    override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
        when (intent?.action) {
            ACTION_UNMOUNT_ALL -> worker.execute { handleUnmountAllAction() }
            ACTION_REFRESH_STATUS -> worker.execute { checkHealthAndSelfHeal() }
            else -> worker.execute {
                runCatching { CoreBridge.syncRuntimeHints(applicationContext, foregroundRunning = true) }
            }
        }
        return START_STICKY
    }

    private fun handleUnmountAllAction() {
        runCatching {
            runBlocking { AndroidFuseMountManager.unmountAll(applicationContext) }
            CoreBridge.call(JSONObject().put("op", "unmount_all"))
            AndroidFuseMountManager.notifySafRootsChanged(applicationContext)
        }
        updateNotification(0, "已断开全部本地挂载 · 点击进入重新挂载")
    }

    override fun onDestroy() {
        mainHandler.removeCallbacks(healthTickRunnable)
        networkMonitor?.stop()
        networkMonitor = null
        releaseWakeLock()
        worker.shutdownNow()
        super.onDestroy()
    }

    override fun onBind(intent: Intent?): IBinder? = null

    private fun checkHealthAndSelfHeal() {
        try {
            val health = CoreBridge.call(JSONObject().put("op", "health"))
            val alive = health.optBoolean("alive", false)
            if (!alive) {
                throw IllegalStateException("core reported not alive")
            }
            consecutiveFailures.set(0)
            val activeCount = health.optInt("active_mounts", 0)
            val localDavEnabled = health.optBoolean("local_dav_enabled", false)
            val lanDavEnabled = health.optBoolean("lan_dav_enabled", false)
            val fuseMounted = AndroidFuseMountManager.state.value.isMounted
            val modePrefix = when {
                lanDavEnabled && fuseMounted -> "局域网共享 + Root FUSE"
                lanDavEnabled -> "局域网共享 + SAF"
                fuseMounted -> "Root FUSE + SAF"
                else -> "免 Root SAF/WebDAV"
            }
            val summary = when {
                activeCount > 0 || fuseMounted -> "$modePrefix · $activeCount 个网盘挂载运行中"
                lanDavEnabled -> "局域网共享运行中 · 点击管理"
                localDavEnabled -> "本机 WebDAV 运行中 · 点击管理"
                else -> "核心就绪 · 点击进入挂载中心管理本地磁盘"
            }
            updateNotification(activeCount, summary, keepDisconnectAction = activeCount > 0 || fuseMounted || localDavEnabled || lanDavEnabled)
        } catch (_: Exception) {
            val fails = consecutiveFailures.incrementAndGet()
            if (fails >= MAX_FAILURES_BEFORE_RESTART) {
                consecutiveFailures.set(0)
                runCatching {
                    CoreBridge.restartCore(applicationContext, foregroundRunning = true)
                    networkMonitor?.pushCurrentState(force = true)
                    runCatching { PhotoBackupJobService.syncFromCoreConfig(applicationContext) }
                    updateNotification(0, "已完成核心自动自愈重连")
                }
            }
        }
    }

    private fun updateNotification(activeMounts: Int, contentText: String, keepDisconnectAction: Boolean = false) {
        val nm = getSystemService(Context.NOTIFICATION_SERVICE) as? NotificationManager ?: return
        nm.notify(NOTIFICATION_ID, buildNotification(activeMounts, contentText, keepDisconnectAction))
    }

    private fun buildNotification(activeMounts: Int, contentText: String, keepDisconnectAction: Boolean = false): Notification {
        val openIntent = Intent(this, MainActivity::class.java).apply {
            flags = Intent.FLAG_ACTIVITY_SINGLE_TOP or Intent.FLAG_ACTIVITY_CLEAR_TOP
        }
        val pi = PendingIntent.getActivity(
            this,
            0,
            openIntent,
            PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE
        )
        val fuseMounted = AndroidFuseMountManager.state.value.isMounted
        val builder = Notification.Builder(this, CHANNEL_ID)
            .setSmallIcon(android.R.drawable.stat_sys_upload_done)
            .setContentTitle(getString(R.string.keepalive_notification_title))
            .setContentText(contentText)
            .setNumber(activeMounts)
            .setOngoing(true)
            .setContentIntent(pi)
        if (keepDisconnectAction || activeMounts > 0 || fuseMounted) {
            val unmountIntent = Intent(this, CoreKeepAliveService::class.java).apply {
                action = ACTION_UNMOUNT_ALL
            }
            val unmountPi = PendingIntent.getService(
                this,
                1,
                unmountIntent,
                PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE
            )
            builder.addAction(
                Notification.Action.Builder(
                    android.R.drawable.ic_menu_close_clear_cancel,
                    "一键断开全部",
                    unmountPi
                ).build()
            )
        }
        return builder.build()
    }

    private fun ensureChannel() {
        val nm = getSystemService(Context.NOTIFICATION_SERVICE) as? NotificationManager ?: return
        val channel = NotificationChannel(
            CHANNEL_ID,
            getString(R.string.keepalive_channel_name),
            NotificationManager.IMPORTANCE_LOW
        ).apply {
            setShowBadge(false)
            description = "保持 DocumentsProvider 与后台传输在息屏期间不断流"
        }
        nm.createNotificationChannel(channel)
    }

    private fun acquireLightWakeLock() {
        val pm = getSystemService(Context.POWER_SERVICE) as? PowerManager ?: return
        wakeLock = pm.newWakeLock(PowerManager.PARTIAL_WAKE_LOCK, "RockPan::KeepAliveLock").apply {
            setReferenceCounted(false)
            acquire(10 * 60 * 1000L)
        }
    }

    private fun releaseWakeLock() {
        wakeLock?.let {
            if (it.isHeld) it.release()
        }
        wakeLock = null
    }

    companion object {
        const val ACTION_UNMOUNT_ALL = "io.rockpan.app.action.UNMOUNT_ALL"
        const val ACTION_REFRESH_STATUS = "io.rockpan.app.action.REFRESH_STATUS"
        private const val CHANNEL_ID = "rockpan_keepalive_v1"
        private const val NOTIFICATION_ID = 8730
        private const val HEALTH_INTERVAL_MS = 30_000L
        private const val MAX_FAILURES_BEFORE_RESTART = 3

        fun requestRefresh(context: Context) {
            runCatching {
                val intent = Intent(context.applicationContext, CoreKeepAliveService::class.java).apply {
                    action = ACTION_REFRESH_STATUS
                }
                context.applicationContext.startService(intent)
            }
        }
    }
}
