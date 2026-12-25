package io.rockpan.app.ui.screens.files

import io.rockpan.app.data.model.DriveFileEntryDto

/**
 * 纯 Kotlin 文件浏览辅助函数（与 Android Framework 解耦，便于 JVM 单元测试覆盖）。
 */
fun normalizeRelPath(raw: String): String {
    val clean = raw.trim().replace('\\', '/')
    if (clean.isEmpty() || clean == "/") return "/"
    val segments = clean.split('/').filter { it.isNotEmpty() && it != "." }
    if (segments.isEmpty()) return "/"
    return "/" + segments.joinToString("/")
}

fun parentRelPath(path: String): String {
    val norm = normalizeRelPath(path)
    if (norm == "/") return "/"
    val idx = norm.lastIndexOf('/')
    return if (idx <= 0) "/" else norm.substring(0, idx)
}

fun joinVfsPath(mountVfsRoot: String, relPath: String): String {
    val cleanRoot = normalizeRelPath(mountVfsRoot).trimEnd('/')
    val cleanRel = normalizeRelPath(relPath)
    if (cleanRel == "/") return cleanRoot.ifEmpty { "/" }
    return "$cleanRoot$cleanRel"
}

/**
 * 将条目解析为 Go /api/vfs/{rename,move,copy,delete} 所需的完整 VFS 路径。
 * 合并池条目优先使用 sourceDriveId + sourcePath，避免误改虚拟池根路径。
 */
fun resolveEntryFullVfsPath(
    currentDriveId: String,
    entry: DriveFileEntryDto,
    mountsByAccount: Map<String, String>
): String? {
    val targetAccount = entry.sourceDriveId.ifBlank { currentDriveId }
    val targetRel = entry.sourcePath.ifBlank { entry.path }
    val mountRoot = mountsByAccount[targetAccount]?.takeIf { it.isNotBlank() } ?: return null
    return joinVfsPath(mountRoot, targetRel)
}

/**
 * 当目录内文件数 >= 3 且图片/视频占比 >= 60% 时，自动倾向使用缩略图网格视图。
 */
fun shouldDefaultToGrid(entries: List<DriveFileEntryDto>): Boolean {
    val files = entries.filter { !it.isDir }
    if (files.size < 3) return false
    val mediaCount = files.count { it.category == "image" || it.category == "video" }
    return mediaCount * 5 >= files.size * 3
}

fun sanitizeDownloadFilename(raw: String, fallback: String = "rockpan-file"): String {
    val leaf = raw.trim().substringAfterLast('/').substringAfterLast('\\').trim()
    if (leaf.isEmpty() || leaf == "." || leaf == "..") return fallback
    val sb = StringBuilder(leaf.length)
    for (ch in leaf) {
        if (ch.code <= 0x1F || ch.code == 0x7F || ch in "\\/:*?\"<>|") {
            sb.append('_')
        } else {
            sb.append(ch)
        }
    }
    val cleaned = sb.toString().trim().take(120)
    return if (cleaned.isEmpty() || cleaned == "." || cleaned == "..") fallback else cleaned
}

fun buildFavoriteKey(driveId: String, relPath: String): String {
    return "$driveId:${normalizeRelPath(relPath)}"
}
