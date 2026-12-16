package io.rockpan.app.service

import android.app.job.JobInfo
import android.app.job.JobParameters
import android.app.job.JobScheduler
import android.app.job.JobService
import android.content.ComponentName
import android.content.Context
import android.content.Intent
import android.content.IntentFilter
import android.os.BatteryManager
import io.rockpan.app.core.CoreBridge
import java.util.concurrent.Executors
import java.util.concurrent.Future
import java.util.concurrent.atomic.AtomicBoolean

/**
 * 基于 Android 原生 JobScheduler 的后台自动相册增量备份任务（零额外 Gradle 依赖）。
 * 由系统根据网络类型（Wi-Fi / 任意）、非低电量与充电约束唤醒，并在后台线程汇报电量后触发 Go 核心增量扫描。
 */
class PhotoBackupJobService : JobService() {

    private val worker = Executors.newSingleThreadExecutor()
    private val stopped = AtomicBoolean(false)

    @Volatile
    private var activeTask: Future<*>? = null

    override fun onStartJob(params: JobParameters?): Boolean {
        stopped.set(false)
        activeTask = worker.submit(Runnable {
            var needsReschedule = false
            try {
                val appCtx = applicationContext
                CoreBridge.ensureStarted(appCtx, foregroundRunning = false)
                val (charging, batteryPct) = readBatteryState(appCtx)
                CoreBridge.reportPowerState(charging, batteryPct)

                val cfg = runCatching { CoreBridge.fetchPhotoBackupConfig(appCtx) }.getOrNull()
                if (cfg != null && !cfg.optBoolean("enabled", false)) {
                    cancel(appCtx)
                } else if (!stopped.get()) {
                    CoreBridge.triggerPhotoBackupTick()
                }
            } catch (_: InterruptedException) {
                needsReschedule = true
                Thread.currentThread().interrupt()
            } catch (_: Exception) {
                needsReschedule = true
            } finally {
                if (params != null) {
                    runCatching { jobFinished(params, needsReschedule && !stopped.get()) }
                }
            }
        })
        return true
    }

    override fun onStopJob(params: JobParameters?): Boolean {
        stopped.set(true)
        activeTask?.cancel(true)
        activeTask = null
        return true
    }

    override fun onDestroy() {
        stopped.set(true)
        activeTask?.cancel(true)
        activeTask = null
        worker.shutdownNow()
        super.onDestroy()
    }

    private fun readBatteryState(context: Context): Pair<Boolean, Int> {
        val bm = context.getSystemService(Context.BATTERY_SERVICE) as? BatteryManager
        val sticky = runCatching {
            context.registerReceiver(null, IntentFilter(Intent.ACTION_BATTERY_CHANGED))
        }.getOrNull()

        val status = sticky?.getIntExtra(BatteryManager.EXTRA_STATUS, -1) ?: -1
        val plugged = sticky?.getIntExtra(BatteryManager.EXTRA_PLUGGED, 0) ?: 0
        val charging = (bm?.isCharging == true) ||
            plugged > 0 ||
            status == BatteryManager.BATTERY_STATUS_CHARGING ||
            status == BatteryManager.BATTERY_STATUS_FULL

        val propCap = bm?.getIntProperty(BatteryManager.BATTERY_PROPERTY_CAPACITY) ?: -1
        val pct = if (propCap in 0..100) {
            propCap
        } else {
            val level = sticky?.getIntExtra(BatteryManager.EXTRA_LEVEL, -1) ?: -1
            val scale = sticky?.getIntExtra(BatteryManager.EXTRA_SCALE, -1) ?: -1
            if (level >= 0 && scale > 0) {
                ((level * 100f) / scale).toInt().coerceIn(0, 100)
            } else {
                100
            }
        }
        return charging to pct
    }

    companion object {
        const val JOB_ID = 8731
        private const val MIN_PERIOD_MIN = 15L

        fun schedule(
            context: Context,
            intervalMin: Int = 30,
            wifiOnly: Boolean = true,
            chargingOnly: Boolean = false
        ): Boolean {
            val appCtx = context.applicationContext
            val scheduler = appCtx.getSystemService(Context.JOB_SCHEDULER_SERVICE) as? JobScheduler
                ?: return false
            val minPeriodMs = JobInfo.getMinPeriodMillis().coerceAtLeast(MIN_PERIOD_MIN * 60_000L)
            val periodMs = (intervalMin.toLong() * 60_000L).coerceAtLeast(minPeriodMs)
            val networkType = if (wifiOnly) {
                JobInfo.NETWORK_TYPE_UNMETERED
            } else {
                JobInfo.NETWORK_TYPE_ANY
            }

            val jobInfo = JobInfo.Builder(
                JOB_ID,
                ComponentName(appCtx, PhotoBackupJobService::class.java)
            )
                .setRequiredNetworkType(networkType)
                .setRequiresBatteryNotLow(true)
                .setRequiresCharging(chargingOnly)
                .setPersisted(true)
                .setPeriodic(periodMs)
                .build()

            return runCatching {
                scheduler.schedule(jobInfo) == JobScheduler.RESULT_SUCCESS
            }.getOrDefault(false)
        }

        fun cancel(context: Context) {
            val appCtx = context.applicationContext
            val scheduler = appCtx.getSystemService(Context.JOB_SCHEDULER_SERVICE) as? JobScheduler
                ?: return
            runCatching { scheduler.cancel(JOB_ID) }
        }

        fun syncFromCoreConfig(context: Context) {
            val appCtx = context.applicationContext
            val cfg = runCatching { CoreBridge.fetchPhotoBackupConfig(appCtx) }.getOrNull() ?: return
            val enabled = cfg.optBoolean("enabled", false)
            if (!enabled) {
                cancel(appCtx)
                return
            }
            val intervalMin = cfg.optInt("interval_min", 30)
            val wifiOnly = cfg.optBoolean("wifi_only", true)
            val chargingOnly = cfg.optBoolean("charging_only", false)
            schedule(
                context = appCtx,
                intervalMin = intervalMin,
                wifiOnly = wifiOnly,
                chargingOnly = chargingOnly
            )
        }
    }
}
