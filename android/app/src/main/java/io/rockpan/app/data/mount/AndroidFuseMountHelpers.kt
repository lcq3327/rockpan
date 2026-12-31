package io.rockpan.app.data.mount

import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable
import kotlinx.serialization.encodeToString
import kotlinx.serialization.json.Json
import java.io.File

@Serializable
data class PendingFuseUpload(
    val id: String = "",
    @SerialName("vfs_path") val vfsPath: String = "",
    @SerialName("stage_file") val stageFile: String = "",
    @SerialName("size_bytes") val sizeBytes: Long = 0L,
    val error: String = "",
    @SerialName("updated_at") val updatedAt: Long = 0L
) {
    val fileName: String
        get() = vfsPath.replace('\\', '/').substringAfterLast('/').ifBlank { vfsPath }
}

data class MountBarSnapshot(
    val mountedCount: Int = 0,
    val totalCount: Int = 0,
    val localWebDavEnabled: Boolean = false,
    val localWebDavPort: Int = 8730,
    val lanWebDavActive: Boolean = false,
    val lanBaseUrl: String = "",
    val fuseMounted: Boolean = false,
    val fuseMountedPath: String = "",
    val pendingUploadCount: Int = 0
)

data class MountBarVisualModel(
    val signature: String,
    val title: String,
    val subtitle: String,
    val actionLabel: String,
    val isAlert: Boolean,
    val isLanActive: Boolean,
    val isFuseActive: Boolean,
    val alertCount: Int = 0
)

/**
 * 纯 Kotlin Root FUSE 挂载辅助逻辑（无 Android Framework 依赖，支持 JVM 单元测试全覆盖）。
 */
object AndroidFuseMountHelpers {
    const val DEFAULT_MOUNT_ROOT = "/storage/emulated/0/RockPan"
    private const val INVALID_SUBDIR_CHARS = "/\\:*?\"<>|"

    private val BLOCKED_PREFIXES = listOf(
        "/system",
        "/vendor",
        "/proc",
        "/sys",
        "/dev",
        "/data/system",
        "/product",
        "/odm",
        "/apex"
    )

    fun validateMountSubdirName(raw: String): String? {
        val trimmed = raw.trim()
        if (trimmed.isEmpty()) return "挂载子目录名不能为空"
        if (trimmed == "." || trimmed == "..") return "挂载子目录名不能为 . 或 .."
        if (trimmed.codePointCount(0, trimmed.length) > 64) return "挂载子目录名长度不能超过 64 个字符"
        if (trimmed.any { it.code < 0x20 || it.code == 0x7f || it in INVALID_SUBDIR_CHARS }) {
            return "挂载子目录名不能包含 / \\ : * ? \" < > | 或控制字符"
        }
        if (trimmed.equals(".nomedia", ignoreCase = true) || trimmed.equals("SOURCE-CODE.txt", ignoreCase = true)) {
            return "该目录名为系统保留名称，请换一个名称"
        }
        return null
    }

    fun suggestMountSubdirFromDriveName(driveName: String, fallback: String = "drive"): String {
        val cleanFallback = fallback.trim().ifBlank { "drive" }
        val replaced = buildString {
            driveName.forEach { ch ->
                if (ch.code < 0x20 || ch.code == 0x7f || ch in INVALID_SUBDIR_CHARS) {
                    append(' ')
                } else {
                    append(ch)
                }
            }
        }
        val collapsed = replaced.trim().replace(Regex("\\s+"), " ")
        val clipped = if (collapsed.codePointCount(0, collapsed.length) > 48) {
            val endIdx = collapsed.offsetByCodePoints(0, 48)
            collapsed.substring(0, endIdx).trim()
        } else {
            collapsed
        }
        if (clipped.isEmpty() || validateMountSubdirName(clipped) != null) {
            return cleanFallback
        }
        return clipped
    }

    fun buildMountBarVisualModel(
        snapshot: MountBarSnapshot,
        isInLocalMountPage: Boolean,
        isOverlayVisible: Boolean,
        dismissedSignature: String?
    ): MountBarVisualModel? {
        if (isInLocalMountPage || isOverlayVisible) return null
        val anyActive = snapshot.mountedCount > 0 ||
            snapshot.localWebDavEnabled ||
            snapshot.lanWebDavActive ||
            snapshot.fuseMounted ||
            snapshot.pendingUploadCount > 0
        if (!anyActive) return null

        val signature = "${snapshot.mountedCount}|${snapshot.localWebDavEnabled}|${snapshot.lanWebDavActive}|${snapshot.fuseMounted}|${snapshot.pendingUploadCount}"
        if (snapshot.pendingUploadCount == 0 && dismissedSignature == signature) {
            return null
        }

        val channels = buildList {
            if (snapshot.fuseMounted) add("FUSE")
            if (snapshot.localWebDavEnabled) add("本机 WebDAV")
            if (snapshot.lanWebDavActive) add("局域网共享")
            if (snapshot.mountedCount > 0) add("SAF")
        }

        if (snapshot.pendingUploadCount > 0) {
            val chSuffix = if (channels.isNotEmpty()) " · ${channels.joinToString(" / ")}" else ""
            return MountBarVisualModel(
                signature = signature,
                title = "有 ${snapshot.pendingUploadCount} 项本地写入待重传",
                subtitle = "点击立即重试或清理暂存$chSuffix",
                actionLabel = "去处理",
                isAlert = true,
                isLanActive = snapshot.lanWebDavActive,
                isFuseActive = snapshot.fuseMounted,
                alertCount = snapshot.pendingUploadCount
            )
        }

        val title = when {
            snapshot.fuseMounted -> "Root FUSE · 已挂载 ${snapshot.mountedCount} 盘"
            snapshot.lanWebDavActive -> "局域网共享中 · ${snapshot.mountedCount} 盘"
            snapshot.localWebDavEnabled -> "本机 WebDAV · ${snapshot.mountedCount} 盘"
            else -> "本地磁盘已挂载 ${snapshot.mountedCount} 盘"
        }
        val detail = when {
            snapshot.lanWebDavActive && snapshot.lanBaseUrl.isNotBlank() -> snapshot.lanBaseUrl
            snapshot.fuseMounted && snapshot.fuseMountedPath.isNotBlank() -> snapshot.fuseMountedPath
            snapshot.localWebDavEnabled -> "127.0.0.1:${snapshot.localWebDavPort}"
            else -> "点击管理挂载与目录名"
        }
        val subtitle = if (channels.isNotEmpty()) {
            "${channels.joinToString(" / ")} · $detail"
        } else {
            detail
        }

        return MountBarVisualModel(
            signature = signature,
            title = title,
            subtitle = subtitle,
            actionLabel = "管理",
            isAlert = false,
            isLanActive = snapshot.lanWebDavActive,
            isFuseActive = snapshot.fuseMounted
        )
    }

    fun validateMountRootPath(raw: String): String? {
        val trimmed = raw.trim()
        if (trimmed.isEmpty()) return "挂载根目录不能为空"
        if (!trimmed.startsWith("/")) return "挂载根目录必须为绝对路径"
        if (trimmed.any { it == '\r' || it == '\n' || it == '\t' || it == '\u0000' || it in "'\"`$;|&<>" }) {
            return "挂载根目录包含非法字符"
        }
        val segments = trimmed.split('/')
        if (segments.any { it == ".." }) return "挂载根目录禁止包含 .. 上级路径"
        val normalized = normalizePath(trimmed)
        if (normalized == "/") return "禁止将系统根目录用作挂载点"
        for (blocked in BLOCKED_PREFIXES) {
            if (normalized == blocked || normalized.startsWith("$blocked/")) {
                return "禁止将系统敏感目录 $blocked 用作挂载根目录"
            }
        }
        return null
    }

    fun normalizePath(raw: String): String {
        val cleaned = raw.trim().replace('\\', '/')
        if (cleaned.isEmpty() || cleaned == "/") return "/"
        val parts = cleaned.split('/').filter { it.isNotEmpty() && it != "." }
        return if (parts.isEmpty()) "/" else "/" + parts.joinToString("/")
    }

    fun shellQuote(raw: String): String {
        return "'" + raw.replace("'", "'\"'\"'") + "'"
    }

    fun classifySuProvider(versionOutput: String): String {
        val low = versionOutput.lowercase()
        return when {
            "magisk" in low -> "Magisk"
            "kernelsu" in low || "ksu" in low -> "KernelSU"
            "apatch" in low -> "APatch"
            low.isNotBlank() -> versionOutput.trim().lineSequence().firstOrNull().orEmpty().take(32).ifBlank { "Root" }
            else -> "Root"
        }
    }

    /**
     * 解析 /proc/mounts，找出等于 targetPath 或位于其下且属于 rockpan / fuse.rockpan 的挂载点。
     */
    fun parseProcMountsForTarget(procMountsText: String, targetPath: String): List<String> {
        val normTarget = normalizePath(targetPath)
        val out = linkedSetOf<String>()
        procMountsText.lineSequence().forEach { line ->
            val cols = line.trim().split(Regex("\\s+"))
            if (cols.size < 3) return@forEach
            val src = cols[0].lowercase()
            val mp = normalizePath(decodeProcMountPath(cols[1]))
            val fsType = cols[2].lowercase()
            val isRockPanMount = src == "rockpan" || fsType == "fuse.rockpan" || (fsType == "fuse" && "rockpan" in src)
            if (isRockPanMount && (mp == normTarget || mp.startsWith("$normTarget/"))) {
                out.add(mp)
            }
        }
        return out.toList()
    }

    private fun decodeProcMountPath(raw: String): String {
        return raw
            .replace("\\040", " ")
            .replace("\\011", "\t")
            .replace("\\012", "\n")
            .replace("\\134", "\\")
    }

    private val pendingJson = Json {
        ignoreUnknownKeys = true
        prettyPrint = true
    }

    fun parsePendingUploadsJson(rawJson: String): List<PendingFuseUpload> {
        if (rawJson.isBlank()) return emptyList()
        return runCatching {
            pendingJson.decodeFromString<List<PendingFuseUpload>>(rawJson)
                .filter { it.stageFile.isNotBlank() && it.vfsPath.isNotBlank() }
                .map { it.copy(sizeBytes = it.sizeBytes.coerceAtLeast(0L)) }
        }.getOrDefault(emptyList())
    }

    fun formatPendingUploadsJson(items: List<PendingFuseUpload>): String {
        return pendingJson.encodeToString(items)
    }

    fun readPendingUploadsFile(stageDir: File): List<PendingFuseUpload> {
        val file = File(stageDir, "pending_uploads.json")
        if (!file.exists()) return emptyList()
        return parsePendingUploadsJson(runCatching { file.readText() }.getOrDefault(""))
            .filter { File(it.stageFile).exists() }
    }
}
