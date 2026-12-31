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

/**
 * 纯 Kotlin Root FUSE 挂载辅助逻辑（无 Android Framework 依赖，支持 JVM 单元测试全覆盖）。
 */
object AndroidFuseMountHelpers {
    const val DEFAULT_MOUNT_ROOT = "/storage/emulated/0/RockPan"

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
