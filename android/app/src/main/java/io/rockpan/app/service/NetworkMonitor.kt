package io.rockpan.app.service

import android.content.Context
import android.net.ConnectivityManager
import android.net.Network
import android.net.NetworkCapabilities
import io.rockpan.app.core.CoreBridge
import org.json.JSONObject
import java.util.concurrent.ExecutorService

/**
 * 监听系统默认网络切换（Wi-Fi / 蜂窝移动 / 以太网 / 断网与计费属性），
 * 实时通过 CoreBridge 推送 `set_network` 事件给 Go 核心，支撑「仅 Wi-Fi 自动传输与备份」守卫。
 */
class NetworkMonitor(
    context: Context,
    private val worker: ExecutorService
) {
    private val appCtx = context.applicationContext
    private val cm = appCtx.getSystemService(Context.CONNECTIVITY_SERVICE) as? ConnectivityManager
    private val stateLock = Any()

    @Volatile
    private var started = false
    private var lastReportedNet: String? = null
    private var lastReportedMetered: Boolean? = null

    private val callback = object : ConnectivityManager.NetworkCallback() {
        override fun onAvailable(network: Network) {
            pushCurrentState(force = false)
        }

        override fun onCapabilitiesChanged(
            network: Network,
            networkCapabilities: NetworkCapabilities
        ) {
            pushCurrentState(force = false)
        }

        override fun onLost(network: Network) {
            pushCurrentState(force = false)
        }

        override fun onUnavailable() {
            pushCurrentState(force = false)
        }
    }

    fun start() {
        val manager = cm ?: return
        synchronized(stateLock) {
            if (started) return
            started = true
        }
        runCatching {
            manager.registerDefaultNetworkCallback(callback)
        }.onFailure {
            synchronized(stateLock) {
                started = false
            }
        }
        pushCurrentState(force = true)
    }

    fun stop() {
        val manager = cm ?: return
        val wasStarted: Boolean
        synchronized(stateLock) {
            wasStarted = started
            started = false
            lastReportedNet = null
            lastReportedMetered = null
        }
        if (wasStarted) {
            runCatching {
                manager.unregisterNetworkCallback(callback)
            }
        }
    }

    fun pushCurrentState(force: Boolean = false) {
        if (worker.isShutdown) return
        val (netType, metered) = runCatching { snapshotCurrentState() }
            .getOrElse { "unknown" to false }
        synchronized(stateLock) {
            if (!force && lastReportedNet == netType && lastReportedMetered == metered) {
                return
            }
            lastReportedNet = netType
            lastReportedMetered = metered
        }
        runCatching {
            worker.execute {
                runCatching {
                    CoreBridge.call(
                        JSONObject()
                            .put("op", "set_network")
                            .put("net", netType)
                            .put("metered", metered)
                    )
                }.onFailure {
                    synchronized(stateLock) {
                        if (lastReportedNet == netType && lastReportedMetered == metered) {
                            lastReportedNet = null
                            lastReportedMetered = null
                        }
                    }
                }
            }
        }
    }

    private fun snapshotCurrentState(): Pair<String, Boolean> {
        val manager = cm ?: return "unknown" to false
        val active = manager.activeNetwork ?: return "none" to false
        val caps = manager.getNetworkCapabilities(active) ?: return "none" to false
        if (!caps.hasCapability(NetworkCapabilities.NET_CAPABILITY_INTERNET)) {
            return "none" to false
        }
        val netType = when {
            caps.hasTransport(NetworkCapabilities.TRANSPORT_WIFI) -> "wifi"
            caps.hasTransport(NetworkCapabilities.TRANSPORT_ETHERNET) -> "ethernet"
            caps.hasTransport(NetworkCapabilities.TRANSPORT_CELLULAR) -> "cellular"
            else -> "unknown"
        }
        val notMetered = caps.hasCapability(NetworkCapabilities.NET_CAPABILITY_NOT_METERED)
        val metered = netType == "cellular" || !notMetered
        return netType to metered
    }
}
