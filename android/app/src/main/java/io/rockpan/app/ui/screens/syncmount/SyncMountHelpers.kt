package io.rockpan.app.ui.screens.syncmount

import io.rockpan.app.data.model.SyncMountApplyResponseDto

sealed interface ParsedSyncFrame {
    data class SingleUri(val uri: String, val isLanMode: Boolean) : ParsedSyncFrame
    data class PushTarget(val uri: String) : ParsedSyncFrame
    data class Chunk(
        val index: Int,
        val total: Int,
        val jtiShort: String,
        val rawText: String
    ) : ParsedSyncFrame

    data object Unrecognized : ParsedSyncFrame
}

enum class SyncMountCycleSpeed(val label: String, val intervalMs: Long) {
    FAST("快 0.25s", 250L),
    MEDIUM("适中 0.45s", 450L),
    SLOW("慢 0.7s", 700L)
}

/**
 * 解析单条扫描文本：支持 rockpan://sync-mount（离线/局域网/TV 推送配对）与 RPSM1 动态分片。
 */
fun parseSyncMountFrame(rawText: String): ParsedSyncFrame {
    val trimmed = rawText.trim()
    if (trimmed.startsWith("rockpan://sync-mount", ignoreCase = true)) {
        if (trimmed.contains("m=push", ignoreCase = true)) {
            return ParsedSyncFrame.PushTarget(uri = trimmed)
        }
        val isLan = trimmed.contains("m=lan", ignoreCase = true)
        return ParsedSyncFrame.SingleUri(uri = trimmed, isLanMode = isLan)
    }
    if (trimmed.startsWith("RPSM1:")) {
        val parts = trimmed.split(":", limit = 4)
        if (parts.size == 4) {
            val ratio = parts[1].split("/", limit = 2)
            if (ratio.size == 2) {
                val idx = ratio[0].toIntOrNull()
                val total = ratio[1].toIntOrNull()
                val jti = parts[2].trim().uppercase()
                val payload = parts[3].trim()
                if (idx != null && total != null && total in 1..64 && idx in 1..total && jti.length == 8 && payload.isNotEmpty()) {
                    return ParsedSyncFrame.Chunk(index = idx, total = total, jtiShort = jti, rawText = trimmed)
                }
            }
        }
    }
    return ParsedSyncFrame.Unrecognized
}

/**
 * 将 6 位数字同步口令格式化为便于肉眼核对的两组显示（例如 482917 -> "482 917"）。
 */
fun formatSyncPinDisplay(pin: String): String {
    val digits = pin.filter { it.isDigit() }
    return if (digits.length == 6) {
        "${digits.substring(0, 3)} ${digits.substring(3, 6)}"
    } else {
        digits.ifBlank { pin }
    }
}

/**
 * 在扫码结果页原地更新单盘重试挂载结果并重算统计数量。
 */
fun applyRetryMountOutcome(
    current: SyncMountApplyResponseDto,
    accountId: String,
    success: Boolean,
    errMsg: String? = null
): SyncMountApplyResponseDto {
    val updated = current.results.map { row ->
        if (row.accountId != accountId) {
            row
        } else if (success) {
            row.copy(
                status = "synced_mounted",
                mountError = "",
                message = "重试挂载成功，已就绪"
            )
        } else {
            row.copy(
                mountError = errMsg?.takeIf { it.isNotBlank() } ?: "挂载重试失败，请检查网络或代理"
            )
        }
    }
    return current.copy(
        results = updated,
        mountedCount = updated.count { it.status == "synced_mounted" },
        failedMountCount = updated.count {
            it.status == "failed" || (it.status == "synced_pending" && it.mountError.isNotBlank())
        }
    )
}

/**
 * 内存级动态分片收集器：支持乱序扫描、去重，并在检测到新会话 JTI 时自动重置。
 */
class SyncMountChunkCollector {
    private val collected = linkedMapOf<Int, String>()
    var expectedTotal: Int = 0
        private set
    var activeJti: String = ""
        private set

    val collectedCount: Int
        get() = collected.size

    val isComplete: Boolean
        get() = expectedTotal > 0 && collected.size == expectedTotal

    /**
     * 尝试加入一个分片；若分片已收齐返回按 1..total 排序的完整列表，否则返回 null。
     */
    fun addChunk(chunk: ParsedSyncFrame.Chunk): List<String>? {
        if (activeJti.isNotEmpty() && (activeJti != chunk.jtiShort || expectedTotal != chunk.total)) {
            reset()
        }
        if (activeJti.isEmpty()) {
            activeJti = chunk.jtiShort
            expectedTotal = chunk.total
        }
        collected[chunk.index] = chunk.rawText
        if (isComplete) {
            return (1..expectedTotal).mapNotNull { collected[it] }
        }
        return null
    }

    fun reset() {
        collected.clear()
        expectedTotal = 0
        activeJti = ""
    }
}

/**
 * 将后端错误码与文案转换为清晰可执行的中文用户提示。
 */
fun formatSyncMountErrorMessage(code: String?, rawMessage: String?): String {
    val msg = rawMessage?.trim().orEmpty()
    return when (code?.lowercase()?.trim()) {
        "invalid_qr_format" -> msg.ifBlank { "未识别为 RockPan 同步二维码，请确认扫描的是桌面端、手机或电视端同步二维码。" }
        "signature_mismatch" -> msg.ifBlank { "二维码完整性校验失败，内容可能被篡改或截断，请重新生成后再扫。" }
        "ticket_expired" -> msg.ifBlank { "该同步二维码已过期，请在发送端或电视端刷新后重新扫描。" }
        "ticket_already_used" -> msg.ifBlank { "此同步码为一次性使用且已完成同步，已自动失效；如需再次同步请重新生成。" }
        "invalid_pin" -> msg.ifBlank { "6 位同步口令错误，请核对对方屏幕显示的临时数字。" }
        "clock_skew" -> msg.ifBlank { "设备间系统时间偏差超过 60 秒，请开启自动校准时间后重试。" }
        "vault_locked" -> msg.ifBlank { "请先解锁保险箱主密码后再执行网盘同步挂载。" }
        "lan_unreachable" -> msg.ifBlank { "无法连接局域网目标设备，请确认同一 Wi-Fi、防火墙放行或改用离线二维码直传。" }
        "payload_too_large" -> msg.ifBlank { "所选网盘凭证体积超出上限，请减少单次勾选数量或使用局域网同步。" }
        "rate_limited" -> msg.ifBlank { "错误次数过多，当前同步会话已自动锁定，请在对方设备重新生成。" }
        else -> msg.ifBlank { "解析同步二维码失败，请重试。" }
    }
}
