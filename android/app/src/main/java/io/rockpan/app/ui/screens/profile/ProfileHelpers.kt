package io.rockpan.app.ui.screens.profile

import io.rockpan.app.data.model.DriveEntityDto
import io.rockpan.app.data.model.OpLogItemDto
import java.net.URI
import java.net.URLDecoder

enum class ProfileSubPage {
    NONE,
    ADVANCED_TOOLBOX,
    SHARE_PARSER,
    OFFLINE_CACHE,
    ROM_KEEPALIVE,
    TRASH_CENTER,
    LAN_PAIRING,
    PROXY_AND_DRIVES,
    OP_LOGS,
    FOLDER_DIFF,
    TWO_WAY_SYNC,
    ONE_WAY_BACKUP,
    DEDUPE_CLEANUP,
    AUTO_RULES,
    UNION_POOLS,
    MIGRATION_BACKUP,
    SYNC_MOUNT,
    LOCAL_MOUNT;

    val isToolboxChild: Boolean
        get() = when (this) {
            FOLDER_DIFF,
            TWO_WAY_SYNC,
            ONE_WAY_BACKUP,
            DEDUPE_CLEANUP,
            AUTO_RULES,
            UNION_POOLS,
            MIGRATION_BACKUP,
            LAN_PAIRING,
            PROXY_AND_DRIVES,
            OP_LOGS,
            ROM_KEEPALIVE -> true
            else -> false
        }
}

/**
 * 「我的」子页纯状态导航栈：支持工具箱进入、跨子页跳转（如去重/回收站 -> 删除保护设置）与逐级返回。
 */
data class ProfileSubPageNavState(
    val current: ProfileSubPage = ProfileSubPage.NONE,
    val backStack: List<ProfileSubPage> = emptyList(),
    val openedFromToolbox: Boolean = false
) {
    fun open(page: ProfileSubPage, fromToolbox: Boolean = false): ProfileSubPageNavState {
        if (page == ProfileSubPage.NONE) {
            return ProfileSubPageNavState()
        }
        val viaToolbox = fromToolbox && page.isToolboxChild
        return ProfileSubPageNavState(
            current = page,
            backStack = if (viaToolbox) listOf(ProfileSubPage.ADVANCED_TOOLBOX) else emptyList(),
            openedFromToolbox = viaToolbox
        )
    }

    fun push(page: ProfileSubPage): ProfileSubPageNavState {
        if (page == ProfileSubPage.NONE) return ProfileSubPageNavState()
        if (page == current) return this
        val nextStack = if (current != ProfileSubPage.NONE) backStack + current else backStack
        val fromToolbox = openedFromToolbox ||
            current == ProfileSubPage.ADVANCED_TOOLBOX ||
            nextStack.contains(ProfileSubPage.ADVANCED_TOOLBOX)
        return ProfileSubPageNavState(
            current = page,
            backStack = nextStack,
            openedFromToolbox = fromToolbox
        )
    }

    fun pop(): ProfileSubPageNavState {
        if (backStack.isNotEmpty()) {
            val prev = backStack.last()
            val remaining = backStack.dropLast(1)
            val prevFromToolbox = prev.isToolboxChild && remaining.contains(ProfileSubPage.ADVANCED_TOOLBOX)
            return ProfileSubPageNavState(
                current = prev,
                backStack = remaining,
                openedFromToolbox = prevFromToolbox
            )
        }
        if (openedFromToolbox && current.isToolboxChild) {
            return ProfileSubPageNavState(
                current = ProfileSubPage.ADVANCED_TOOLBOX,
                backStack = emptyList(),
                openedFromToolbox = false
            )
        }
        return ProfileSubPageNavState()
    }
}

/**
 * 将版本号格式化为简洁消费级副标题（例如 "v2.31.0" -> "RockPan 2.31.0"）。
 */
fun formatConsumerAppVersion(rawVersion: String): String {
    val clean = rawVersion.trim().removePrefix("v").removePrefix("V")
    return if (clean.isBlank() || clean.equals("dev", ignoreCase = true)) {
        "RockPan 2.31.0"
    } else {
        "RockPan $clean"
    }
}

data class PairUriPreview(
    val label: String,
    val davUrl: String,
    val user: String,
    val readOnly: Boolean,
    val expiresAt: Long,
    val hasKey: Boolean
)

/**
 * 校验主密码设置输入；合法返回 null，不合法返回中文提示。
 */
fun validateMasterPasswordInput(
    action: String,
    currentPwd: String,
    newPwd: String,
    confirmPwd: String
): String? {
    return when (action.lowercase()) {
        "enable" -> when {
            newPwd.length < 8 -> "主密码长度至少为 8 位"
            newPwd != confirmPwd -> "两次输入的主密码不一致"
            else -> null
        }

        "change" -> when {
            currentPwd.isEmpty() -> "请输入当前主密码"
            newPwd.length < 8 -> "新主密码长度至少为 8 位"
            newPwd != confirmPwd -> "两次输入的新主密码不一致"
            else -> null
        }

        "disable" -> when {
            currentPwd.isEmpty() -> "关闭主密码保护前必须输入当前主密码"
            else -> null
        }

        else -> "不支持的操作类型"
    }
}

fun offlineCacheUsageRatio(usedBytes: Long, capBytes: Long): Float {
    if (capBytes <= 0L || usedBytes <= 0L) return 0f
    return (usedBytes.toDouble() / capBytes.toDouble()).toFloat().coerceIn(0f, 1f)
}

fun offlineCacheDisplayName(vfsPath: String): String {
    val leaf = vfsPath.replace('\\', '/').substringAfterLast('/').trim()
    return leaf.ifEmpty { vfsPath.ifBlank { "未命名文件" } }
}

fun offlineCacheStatusLabel(status: String): String = when (status.lowercase()) {
    "ready" -> "已缓存"
    "pending" -> "待同步"
    "syncing" -> "同步中"
    "error" -> "同步失败"
    else -> status.ifBlank { "未知" }
}

fun matchingShareAccounts(
    drives: List<DriveEntityDto>,
    provider: String
): List<DriveEntityDto> {
    val cleanProvider = provider.trim()
    if (cleanProvider.isEmpty()) return emptyList()
    return drives.filter {
        !it.isUnionPool &&
            !it.isTempShare &&
            it.driver.equals(cleanProvider, ignoreCase = true)
    }
}

fun formatTempMountRemainingDays(expiresAtSec: Long, nowSec: Long): String {
    if (expiresAtSec <= 0L) return "永久"
    val diff = expiresAtSec - nowSec
    if (diff <= 0L) return "已过期"
    val days = diff / 86_400L
    return if (days >= 1L) "剩余 $days 天" else "不足 1 天"
}

/**
 * 解析并脱敏预览 rockpan://pair?... 配对链接（严格不返回原始 key 密钥）。
 */
fun parsePairUriPreview(rawText: String): PairUriPreview? {
    val trimmed = rawText.trim()
    if (trimmed.isEmpty()) return null
    val uri = runCatching { URI(trimmed) }.getOrNull() ?: return null
    if (!uri.scheme.equals("rockpan", ignoreCase = true)) return null
    if (!uri.host.equals("pair", ignoreCase = true)) return null
    val rawQuery = uri.rawQuery ?: return null
    val params = linkedMapOf<String, String>()
    rawQuery.split('&').forEach { part ->
        val idx = part.indexOf('=')
        if (idx <= 0) return@forEach
        val k = runCatching { URLDecoder.decode(part.substring(0, idx), "UTF-8") }.getOrNull() ?: return@forEach
        val v = runCatching { URLDecoder.decode(part.substring(idx + 1), "UTF-8") }.getOrNull() ?: return@forEach
        params[k.lowercase()] = v
    }
    val davUrl = params["dav_url"].orEmpty().trim()
    if (davUrl.isEmpty()) return null
    val roRaw = params["ro"].orEmpty().trim().lowercase()
    val readOnly = roRaw != "0" && roRaw != "false"
    val exp = params["exp"]?.toLongOrNull() ?: 0L
    val hasKey = !params["key"].isNullOrBlank()
    return PairUriPreview(
        label = params["label"].orEmpty().ifBlank { "RockPan 节点" },
        davUrl = davUrl,
        user = params["user"].orEmpty(),
        readOnly = readOnly,
        expiresAt = exp,
        hasKey = hasKey
    )
}

fun formatOpTypeLabel(opType: String): String = when (opType.trim().lowercase()) {
    "copy" -> "复制"
    "move" -> "移动"
    "delete" -> "删除"
    "rename" -> "重命名"
    "mkdir" -> "新建目录"
    "archive_extract" -> "解压"
    "backup" -> "备份"
    else -> opType.ifBlank { "操作" }
}

fun formatOpStatusLabel(status: String): String = when (status.trim().lowercase()) {
    "ok" -> "成功"
    "failed" -> "失败"
    "skipped" -> "已跳过"
    else -> status.ifBlank { "未知" }
}

private val RETRYABLE_OP_TYPES = setOf("copy", "move", "delete", "rename", "mkdir")

fun canRetryOpLog(item: OpLogItemDto): Boolean {
    return item.status.equals("failed", ignoreCase = true) &&
        item.opType.lowercase() in RETRYABLE_OP_TYPES
}

fun proxyModeLabel(mode: String): String = when (mode.trim().lowercase()) {
    "global" -> "跟随全局代理"
    "custom" -> "独立代理"
    else -> "直连"
}

fun profilePresetLabel(profile: String): String = when (profile.trim().lowercase()) {
    "stream" -> "影音流播"
    "docs" -> "办公文档"
    "obsidian" -> "Obsidian 同步"
    "backup" -> "照片备份"
    "transfer" -> "资源搬运"
    else -> profile.ifBlank { "默认" }
}

fun isSafeHttpsUpdateUrl(url: String): Boolean {
    val clean = url.trim()
    return clean.startsWith("https://", ignoreCase = true) && clean.length > 8
}
