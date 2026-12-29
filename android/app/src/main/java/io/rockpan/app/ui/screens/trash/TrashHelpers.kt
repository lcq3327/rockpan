package io.rockpan.app.ui.screens.trash

import io.rockpan.app.data.model.TrashItemDto

fun trashTrackLabel(track: String): String = when (track.trim().lowercase()) {
    "vfs_soft" -> "VFS 软删"
    "driver_native" -> "网盘原生"
    else -> "未知"
}

fun formatTrashExpiry(expiresAtSec: Long, nowSec: Long): String {
    if (expiresAtSec <= 0L) return "按网盘默认规则保留"
    val diff = expiresAtSec - nowSec
    if (diff <= 0L) return "即将过期"
    val days = diff / 86_400L
    return if (days >= 1L) "剩余 $days 天" else "不足 1 天"
}

fun filterTrashItems(
    items: List<TrashItemDto>,
    accountId: String,
    track: String
): List<TrashItemDto> {
    val cleanAcc = accountId.trim()
    val cleanTrack = track.trim().lowercase()
    return items.filter { item ->
        val accMatch = cleanAcc.isEmpty() || item.accountId == cleanAcc
        val trackMatch = cleanTrack.isEmpty() || cleanTrack == "all" || item.track.equals(cleanTrack, ignoreCase = true)
        accMatch && trackMatch
    }
}
