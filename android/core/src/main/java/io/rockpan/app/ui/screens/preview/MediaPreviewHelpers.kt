package io.rockpan.app.ui.screens.preview

import io.rockpan.app.data.model.DriveStreamUrlResponseDto
import io.rockpan.app.data.model.VideoQualityOptionDto

/**
 * 纯原生媒体预览分类（与 Go 核心 classifyPreviewFile 规则对齐，严禁脚本型格式内联渲染）。
 */
enum class PreviewKind {
    IMAGE,
    VIDEO,
    AUDIO,
    PDF,
    MARKDOWN,
    TEXT,
    UNSUPPORTED
}

val PlaybackSpeedPresets: List<Float> = listOf(0.5f, 0.75f, 1.0f, 1.25f, 1.5f, 2.0f, 3.0f)

private val BLOCKED_EXTENSIONS = setOf(
    "html", "htm", "xhtml", "svg", "svgz", "xml", "xsl", "xslt",
    "js", "mjs", "cjs", "swf", "mht", "mhtml"
)

private val IMAGE_EXTENSIONS = setOf(
    "png", "jpg", "jpeg", "gif", "webp", "bmp", "ico", "avif"
)

private val VIDEO_EXTENSIONS = setOf(
    "mp4", "mkv", "mov", "avi", "webm", "flv", "m4v", "wmv", "3gp", "m2ts"
)

private val AUDIO_EXTENSIONS = setOf(
    "mp3", "flac", "wav", "m4a", "aac", "ogg", "opus", "wma", "ape", "alac"
)

private val MARKDOWN_EXTENSIONS = setOf("md", "markdown")

private val TEXT_EXTENSIONS = setOf(
    "txt", "json", "yaml", "yml", "toml", "csv", "tsv", "log",
    "ini", "conf", "sql", "sh", "ps1", "py", "go", "ts"
)

fun fileExtensionLower(fileName: String): String {
    val leaf = fileName.trim().substringAfterLast('/').substringAfterLast('\\')
    val dot = leaf.lastIndexOf('.')
    if (dot <= 0 || dot == leaf.lastIndex) return ""
    return leaf.substring(dot + 1).lowercase()
}

fun classifyPreviewKind(fileName: String, category: String = ""): PreviewKind {
    val ext = fileExtensionLower(fileName)
    if (ext in BLOCKED_EXTENSIONS) return PreviewKind.UNSUPPORTED
    return when {
        ext in IMAGE_EXTENSIONS -> PreviewKind.IMAGE
        ext == "pdf" -> PreviewKind.PDF
        ext in MARKDOWN_EXTENSIONS -> PreviewKind.MARKDOWN
        ext in TEXT_EXTENSIONS -> PreviewKind.TEXT
        ext in VIDEO_EXTENSIONS -> PreviewKind.VIDEO
        ext in AUDIO_EXTENSIONS -> PreviewKind.AUDIO
        else -> when (category.trim().lowercase()) {
            "image" -> PreviewKind.IMAGE
            "video" -> PreviewKind.VIDEO
            "audio" -> PreviewKind.AUDIO
            else -> PreviewKind.UNSUPPORTED
        }
    }
}

fun isPreviewableFile(fileName: String, category: String = ""): Boolean {
    return classifyPreviewKind(fileName, category) != PreviewKind.UNSUPPORTED
}

fun formatMediaDuration(ms: Long): String {
    val safeSec = (ms / 1000L).coerceAtLeast(0L)
    val hours = safeSec / 3600L
    val minutes = (safeSec % 3600L) / 60L
    val seconds = safeSec % 60L
    return if (hours > 0L) {
        "%d:%02d:%02d".format(hours, minutes, seconds)
    } else {
        "%02d:%02d".format(minutes, seconds)
    }
}

fun clampPlaybackSpeed(rate: Float): Float {
    if (rate.isNaN() || rate.isInfinite()) return 1.0f
    return rate.coerceIn(0.5f, 3.0f)
}

fun nextPlaybackSpeed(current: Float): Float {
    val clamped = clampPlaybackSpeed(current)
    val idx = PlaybackSpeedPresets.indexOfFirst { kotlin.math.abs(it - clamped) < 0.05f }
    return if (idx in PlaybackSpeedPresets.indices) {
        PlaybackSpeedPresets[(idx + 1) % PlaybackSpeedPresets.size]
    } else {
        PlaybackSpeedPresets.firstOrNull { it > clamped } ?: 1.0f
    }
}

fun formatSpeedLabel(rate: Float): String {
    val clamped = clampPlaybackSpeed(rate)
    return if (clamped % 1.0f == 0f) {
        "${clamped.toInt()}x"
    } else {
        val text = "%.2f".format(clamped).trimEnd('0').trimEnd('.')
        "${text}x"
    }
}

/**
 * 加密作用域文件禁止向 SQLite 持久化断点播放进度，短视频或刚开头亦不记录。
 */
fun shouldSaveResumeProgress(
    inCryptScope: Boolean,
    positionSec: Double,
    durationSec: Double
): Boolean {
    if (inCryptScope) return false
    if (positionSec.isNaN() || positionSec.isInfinite() || durationSec.isNaN() || durationSec.isInfinite()) {
        return false
    }
    if (durationSec < 15.0) return false
    return positionSec >= 3.0
}

/**
 * 若已接近片尾（>= 96%），下次从头播放，避免打开即结束。
 */
fun normalizedResumePositionSec(positionSec: Double, durationSec: Double): Double {
    if (positionSec.isNaN() || positionSec.isInfinite() || positionSec <= 0.0) return 0.0
    if (durationSec.isNaN() || durationSec.isInfinite() || durationSec <= 0.0) {
        return positionSec.coerceAtLeast(0.0)
    }
    if (positionSec / durationSec >= 0.96) return 0.0
    return positionSec.coerceAtLeast(0.0)
}

fun isHlsStream(url: String, type: String = ""): Boolean {
    if (type.equals("hls", ignoreCase = true)) return true
    val lower = url.lowercase()
    return lower.contains(".m3u8") || lower.contains("/s-hls/") || lower.contains("/s-remux/")
}

fun normalizedVideoQualities(stream: DriveStreamUrlResponseDto): List<VideoQualityOptionDto> {
    if (stream.qualities.isNotEmpty()) {
        return stream.qualities.filter { it.url.isNotBlank() }
    }
    val fallbackUrl = stream.proxyStreamUrl.ifBlank { stream.streamUrl }
    if (fallbackUrl.isBlank()) return emptyList()
    return listOf(
        VideoQualityOptionDto(
            id = "original",
            label = "原画",
            url = fallbackUrl,
            type = if (isHlsStream(fallbackUrl)) "hls" else "native",
            isDefault = true
        )
    )
}

fun pickInitialVideoQuality(stream: DriveStreamUrlResponseDto): VideoQualityOptionDto? {
    val list = normalizedVideoQualities(stream)
    if (list.isEmpty()) return null
    return list.firstOrNull { it.isDefault }
        ?: list.firstOrNull { it.id == "original" }
        ?: list.first()
}

fun pickFallbackVideoQuality(
    qualities: List<VideoQualityOptionDto>,
    currentId: String,
    attemptedIds: Set<String>
): VideoQualityOptionDto? {
    val priority = listOf("original", "auto", "1080p", "720p", "480p", "remux", "remux_h264")
    val ordered = buildList {
        priority.forEach { pid ->
            qualities.firstOrNull { it.id == pid }?.let(::add)
        }
        qualities.forEach { q ->
            if (none { it.id == q.id }) add(q)
        }
    }
    return ordered.firstOrNull { it.id != currentId && it.id !in attemptedIds }
}
