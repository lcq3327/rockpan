package io.rockpan.app.ui.screens.transfers

import io.rockpan.app.data.model.DriveEntityDto
import io.rockpan.app.data.model.XferTaskItemDto
import io.rockpan.app.utils.formatTransferRate
import kotlin.math.roundToLong

enum class TransferFilter(val label: String) {
    ALL("全部"),
    ACTIVE("进行中"),
    DONE("已完成"),
    FAILED("失败")
}

enum class TransfersSection(val label: String) {
    QUEUE("传输队列"),
    PHOTO_BACKUP("相册备份")
}

fun isActiveTransferStatus(status: String): Boolean {
    return when (status.lowercase()) {
        "running", "queued", "paused" -> true
        else -> false
    }
}

private fun transferStatusPriority(status: String): Int = when (status.lowercase()) {
    "running" -> 0
    "queued" -> 1
    "paused" -> 2
    "failed" -> 3
    "done" -> 4
    else -> 5
}

fun filterTransferTasks(
    tasks: List<XferTaskItemDto>,
    filter: TransferFilter
): List<XferTaskItemDto> {
    val filtered = when (filter) {
        TransferFilter.ALL -> tasks
        TransferFilter.ACTIVE -> tasks.filter { isActiveTransferStatus(it.status) }
        TransferFilter.DONE -> tasks.filter { it.status.equals("done", ignoreCase = true) }
        TransferFilter.FAILED -> tasks.filter { it.status.equals("failed", ignoreCase = true) }
    }
    return filtered.sortedWith(
        compareBy<XferTaskItemDto> { transferStatusPriority(it.status) }
            .thenByDescending { it.updatedAt }
    )
}

fun computeTaskProgress(doneBytes: Long, totalBytes: Long): Float {
    if (totalBytes <= 0L) return 0f
    return (doneBytes.toDouble() / totalBytes.toDouble()).toFloat().coerceIn(0f, 1f)
}

fun extractTransferFileName(task: XferTaskItemDto): String {
    val vfsLeaf = task.vfsPath.replace('\\', '/').substringAfterLast('/').trim()
    if (vfsLeaf.isNotEmpty()) return vfsLeaf
    val localLeaf = task.localPath.replace('\\', '/').substringAfterLast('/').trim()
    if (localLeaf.isNotEmpty()) return localLeaf
    return task.id.ifBlank { "未命名任务" }
}

fun transferDirectionLabel(direction: String): String = when (direction.lowercase()) {
    "download" -> "下载"
    "upload" -> "上传"
    "cloud_copy" -> "跨盘复制"
    "cloud_move" -> "跨盘移动"
    else -> "传输"
}

fun transferStatusLabel(task: XferTaskItemDto): String = when (task.status.lowercase()) {
    "running" -> "传输中"
    "queued" -> "排队中"
    "paused" -> if (task.pausedByNetwork) "仅 Wi-Fi 暂停" else "已暂停"
    "done" -> "已完成"
    "failed" -> "失败"
    else -> task.status.ifBlank { "未知" }
}

fun formatEtaSeconds(etaSec: Long): String {
    if (etaSec <= 0L) return ""
    val hours = etaSec / 3600L
    val minutes = (etaSec % 3600L) / 60L
    val seconds = etaSec % 60L
    return when {
        hours > 0L -> "${hours}h ${minutes}m"
        minutes > 0L -> "${minutes}m ${seconds}s"
        else -> "${seconds}s"
    }
}

/**
 * 将用户输入的 MB/s 文本转为 bytes/sec；空串或 0 返回 0L（不限速）；负数或非法文本返回 null。
 */
fun mbpsInputToBytesPerSec(rawMbText: String): Long? {
    val trimmed = rawMbText.trim()
    if (trimmed.isEmpty()) return 0L
    val value = trimmed.toDoubleOrNull() ?: return null
    if (value.isNaN() || value.isInfinite() || value < 0.0) return null
    if (value == 0.0) return 0L
    return (value * 1024.0 * 1024.0).roundToLong().coerceAtLeast(1L)
}

fun bytesPerSecToMbpsInput(bps: Long): String {
    if (bps <= 0L) return ""
    val mb = bps.toDouble() / (1024.0 * 1024.0)
    return "%.2f".format(mb).trimEnd('0').trimEnd('.')
}

fun formatRateLimitLabel(bps: Long): String {
    if (bps <= 0L) return "不限速"
    return formatTransferRate(bps)
}

fun networkTypeLabel(networkType: String, metered: Boolean): String {
    val base = when (networkType.lowercase()) {
        "wifi" -> "Wi-Fi"
        "ethernet" -> "以太网"
        "cellular" -> "蜂窝移动网络"
        "none" -> "无网络连接"
        else -> "未知网络"
    }
    return if (metered && networkType.lowercase() == "wifi") "$base（计费热点）" else base
}

fun photoBackupBlockedReasonText(reason: String): String = when (reason.lowercase()) {
    "wifi_only" -> "当前非 Wi-Fi 或处于计费网络，已暂停相册备份"
    "not_charging" -> "已开启仅充电备份，当前未充电"
    "low_battery" -> "当前电量低于设定阈值，已暂缓备份"
    "disabled" -> "自动相册备份当前未启用"
    else -> ""
}

fun eligiblePhotoBackupDrives(drives: List<DriveEntityDto>): List<DriveEntityDto> {
    return drives.filter { !it.isUnionPool && !it.isTempShare && !it.readOnly }
}

fun buildPresetPhotoDirs(externalStorageRoot: String): List<Pair<String, String>> {
    val root = externalStorageRoot.trim().trimEnd('/').ifEmpty { "/storage/emulated/0" }
    return listOf(
        "$root/DCIM/Camera" to "相机照片",
        "$root/DCIM/Screenshots" to "系统截图",
        "$root/Pictures/Screenshots" to "屏幕截图",
        "$root/Pictures/WeiXin" to "微信图片",
        "$root/Movies" to "手机视频"
    )
}
