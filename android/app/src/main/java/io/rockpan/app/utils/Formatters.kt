package io.rockpan.app.utils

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
