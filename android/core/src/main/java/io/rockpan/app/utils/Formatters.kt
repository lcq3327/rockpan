package io.rockpan.app.utils

import java.text.SimpleDateFormat
import java.util.Date
import java.util.Locale

/**
 * 格式化字节容量，配合等宽数字（tnum）展示以避免速率与大小跳动。
 */
fun formatByteSize(bytes: Long): String {
    if (bytes < 0L) return "--"
    if (bytes < 1024L) return "$bytes B"
    val units = arrayOf("B", "KiB", "MiB", "GiB", "TiB", "PiB")
    var value = bytes.toDouble()
    var idx = 0
    while (value >= 1024.0 && idx < units.lastIndex) {
        value /= 1024.0
        idx++
    }
    return if (idx <= 1) {
        String.format(Locale.US, "%.0f %s", value, units[idx])
    } else {
        String.format(Locale.US, "%.1f %s", value, units[idx])
    }
}

fun formatTransferRate(bytesPerSec: Long): String {
    if (bytesPerSec <= 0L) return "0 B/s"
    return "${formatByteSize(bytesPerSec)}/s"
}

/**
 * 长文件名中间省略：优先保留尾部扩展名（含 .tar.gz 等常见双扩展场景时保留末段）。
 */
fun formatMiddleEllipsis(name: String, maxChars: Int = 28): String {
    if (name.length <= maxChars || maxChars < 7) return name
    val lastDot = name.lastIndexOf('.')
    val hasValidExt = lastDot > 0 && lastDot < name.lastIndex && (name.length - lastDot) <= 9
    if (hasValidExt) {
        val ext = name.substring(lastDot)
        val stem = name.substring(0, lastDot)
        val available = maxChars - ext.length - 1
        if (available >= 4 && stem.length > available) {
            val headLen = (available + 1) / 2 + 1
            val safeHead = headLen.coerceAtMost(available - 2)
            val safeTail = (available - safeHead).coerceAtLeast(1)
            return "${stem.take(safeHead)}…${stem.takeLast(safeTail)}$ext"
        }
    }
    val head = ((maxChars - 1) * 3) / 5
    val tail = (maxChars - 1) - head
    return "${name.take(head)}…${name.takeLast(tail)}"
}

/**
 * 格式化相对时间戳（秒级 Unix 时间）。
 */
fun formatRelativeTime(epochSec: Long, nowSec: Long = System.currentTimeMillis() / 1000L): String {
    if (epochSec <= 0L) return ""
    val diff = (nowSec - epochSec).coerceAtLeast(0L)
    return when {
        diff < 60L -> "刚刚"
        diff < 3600L -> "${diff / 60L} 分钟前"
        diff < 86400L -> "${diff / 3600L} 小时前"
        diff < 172800L -> "昨天"
        diff < 604800L -> "${diff / 86400L} 天前"
        else -> {
            val sdf = SimpleDateFormat("yyyy-MM-dd", Locale.US)
            sdf.format(Date(epochSec * 1000L))
        }
    }
}
