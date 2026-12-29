package io.rockpan.app.ui.screens.album

import io.rockpan.app.data.model.AlbumTimelineGroupDto
import io.rockpan.app.data.model.DriveEntityDto
import io.rockpan.app.data.model.DriveFileEntryDto
import io.rockpan.app.data.model.PhotoExifDto

enum class AlbumGranularity {
    DAY,
    MONTH
}

/**
 * D-020 加密隔离：过滤出允许进入明文云端相册时间轴的网盘（排除合并池与整盘加密盘）。
 */
fun filterPlainAlbumDrives(drives: List<DriveEntityDto>): List<DriveEntityDto> {
    return drives.filter { drive ->
        if (drive.isUnionPool) return@filter false
        if (drive.crypt.enabled && drive.crypt.scopePrefix.isBlank()) return@filter false
        true
    }
}

/**
 * 按天或按月聚合相册时间轴，保持时间倒序并将 unknown 分组固定在最后。
 */
fun groupAlbumTimeline(
    groups: List<AlbumTimelineGroupDto>,
    granularity: AlbumGranularity
): List<AlbumTimelineGroupDto> {
    if (granularity == AlbumGranularity.DAY || groups.isEmpty()) {
        return groups
    }
    val merged = linkedMapOf<String, Pair<String, MutableList<io.rockpan.app.data.model.AlbumTimelineItemDto>>>()
    groups.forEach { group ->
        val rawKey = group.dateKey.trim()
        val monthKey: String
        val monthLabel: String
        if (rawKey.length >= 7 && rawKey[4] == '-' && rawKey.substring(0, 4).all(Char::isDigit) && rawKey.substring(5, 7).all(Char::isDigit)) {
            monthKey = rawKey.substring(0, 7)
            val year = rawKey.substring(0, 4)
            val month = rawKey.substring(5, 7).toIntOrNull() ?: 0
            monthLabel = if (month in 1..12) "${year}年${month}月" else monthKey
        } else {
            monthKey = "unknown"
            monthLabel = "未知日期"
        }
        val bucket = merged.getOrPut(monthKey) { monthLabel to mutableListOf() }
        bucket.second.addAll(group.items)
    }
    return merged.entries
        .sortedWith { a, b ->
            when {
                a.key == "unknown" && b.key == "unknown" -> 0
                a.key == "unknown" -> 1
                b.key == "unknown" -> -1
                else -> b.key.compareTo(a.key)
            }
        }
        .map { (key, pair) ->
            AlbumTimelineGroupDto(
                dateKey = key,
                label = pair.first,
                items = pair.second
            )
        }
}

fun flattenAlbumToFileEntries(groups: List<AlbumTimelineGroupDto>): List<DriveFileEntryDto> {
    return groups.flatMap { group ->
        group.items.map { item ->
            DriveFileEntryDto(
                name = item.name,
                path = item.path,
                size = item.size,
                modTime = if (item.takenAt > 0L) item.takenAt else item.mtime,
                isDir = false,
                category = "image",
                inCryptScope = false
            )
        }
    }
}

fun formatExifDetailRows(exif: PhotoExifDto): List<Pair<String, String>> {
    val rows = mutableListOf<Pair<String, String>>()
    if (exif.dateTimeOriginal.isNotBlank()) rows += "拍摄时间" to exif.dateTimeOriginal.trim()
    if (exif.make.isNotBlank()) rows += "设备厂商" to exif.make.trim()
    if (exif.model.isNotBlank()) rows += "相机型号" to exif.model.trim()
    if (exif.focalLength.isNotBlank()) rows += "焦距" to exif.focalLength.trim()
    if (exif.fNumber.isNotBlank()) rows += "光圈" to exif.fNumber.trim()
    if (exif.iso > 0) rows += "感光度 ISO" to "ISO ${exif.iso}"
    if (exif.orientation in 1..8) rows += "方向" to orientationLabel(exif.orientation)
    return rows
}

private fun orientationLabel(orientation: Int): String = when (orientation) {
    1 -> "正常 (1)"
    3 -> "旋转 180° (3)"
    6 -> "顺时针 90° (6)"
    8 -> "逆时针 90° (8)"
    else -> "Exif 方向 ($orientation)"
}
