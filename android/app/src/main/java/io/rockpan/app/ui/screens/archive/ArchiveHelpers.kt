package io.rockpan.app.ui.screens.archive

import io.rockpan.app.data.model.ArchiveEntryDto
import io.rockpan.app.ui.screens.preview.fileExtensionLower

data class ArchiveDisplayNode(
    val name: String,
    val path: String,
    val isDir: Boolean,
    val size: Long,
    val compressedSize: Long,
    val modTime: Long
)

enum class ArchivePreviewKind {
    TEXT,
    IMAGE,
    UNSUPPORTED
}

private val ARCHIVE_BLOCKED_EXTS = setOf(
    "html", "htm", "xhtml", "svg", "svgz", "xml", "xsl", "xslt",
    "js", "mjs", "cjs", "swf", "mht", "mhtml"
)

private val ARCHIVE_TEXT_EXTS = setOf(
    "txt", "md", "markdown", "json", "yaml", "yml", "toml", "csv", "tsv",
    "log", "ini", "conf", "cfg", "sql", "sh", "ps1", "py", "go", "ts", "kt", "java"
)

private val ARCHIVE_IMAGE_EXTS = setOf(
    "png", "jpg", "jpeg", "gif", "webp", "bmp", "avif"
)

fun isSupportedCloudArchive(fileName: String): Boolean {
    val lower = fileName.trim().lowercase()
    return lower.endsWith(".zip") ||
        lower.endsWith(".tar") ||
        lower.endsWith(".tar.gz") ||
        lower.endsWith(".tgz")
}

fun normalizeArchiveDir(rawDir: String): String {
    return rawDir.replace('\\', '/').trim().trim('/')
}

fun parentArchiveDir(currentDir: String): String {
    val clean = normalizeArchiveDir(currentDir)
    if (clean.isEmpty()) return ""
    val idx = clean.lastIndexOf('/')
    return if (idx < 0) "" else clean.substring(0, idx)
}

fun archiveBreadcrumbs(currentDir: String): List<Pair<String, String>> {
    val clean = normalizeArchiveDir(currentDir)
    if (clean.isEmpty()) return emptyList()
    val parts = clean.split('/').filter { it.isNotEmpty() }
    val out = mutableListOf<Pair<String, String>>()
    var acc = ""
    parts.forEach { part ->
        acc = if (acc.isEmpty()) part else "$acc/$part"
        out += part to acc
    }
    return out
}

fun classifyArchiveEntryPreview(name: String): ArchivePreviewKind {
    val ext = fileExtensionLower(name)
    if (ext in ARCHIVE_BLOCKED_EXTS) return ArchivePreviewKind.UNSUPPORTED
    return when {
        ext in ARCHIVE_TEXT_EXTS -> ArchivePreviewKind.TEXT
        ext in ARCHIVE_IMAGE_EXTS -> ArchivePreviewKind.IMAGE
        else -> ArchivePreviewKind.UNSUPPORTED
    }
}

/**
 * 将归档扁平条目列表转换为当前目录下的直接子节点视图，自动合成缺失的虚拟父目录并去重排序。
 */
fun buildArchiveDirectoryView(
    entries: List<ArchiveEntryDto>,
    currentDir: String
): List<ArchiveDisplayNode> {
    val cleanDir = normalizeArchiveDir(currentDir)
    val prefix = if (cleanDir.isEmpty()) "" else "$cleanDir/"
    val nodeMap = linkedMapOf<String, ArchiveDisplayNode>()

    entries.forEach { ent ->
        val cleanPath = ent.path.replace('\\', '/').trim().trim('/')
        if (cleanPath.isEmpty()) return@forEach
        if (prefix.isNotEmpty() && !cleanPath.startsWith(prefix)) return@forEach
        val rel = if (prefix.isEmpty()) cleanPath else cleanPath.removePrefix(prefix)
        if (rel.isEmpty()) return@forEach

        val slashIdx = rel.indexOf('/')
        if (slashIdx >= 0) {
            val childDirName = rel.substring(0, slashIdx)
            val childDirPath = if (prefix.isEmpty()) childDirName else "$prefix$childDirName"
            val existing = nodeMap[childDirPath]
            if (existing == null || !existing.isDir) {
                nodeMap[childDirPath] = ArchiveDisplayNode(
                    name = childDirName,
                    path = childDirPath,
                    isDir = true,
                    size = 0L,
                    compressedSize = 0L,
                    modTime = ent.modTime
                )
            }
        } else {
            val nodeName = ent.name.ifBlank { rel }
            val existing = nodeMap[cleanPath]
            if (existing == null || (!existing.isDir && ent.isDir)) {
                nodeMap[cleanPath] = ArchiveDisplayNode(
                    name = nodeName,
                    path = cleanPath,
                    isDir = ent.isDir,
                    size = ent.size,
                    compressedSize = ent.compressedSize,
                    modTime = ent.modTime
                )
            }
        }
    }

    return nodeMap.values.sortedWith(
        compareBy<ArchiveDisplayNode> { !it.isDir }
            .thenBy { it.name.lowercase() }
    )
}
