package io.rockpan.app.ui.screens.profile

import io.rockpan.app.data.model.DriveEntityDto

enum class ProfileSubPage {
    NONE,
    SHARE_PARSER,
    OFFLINE_CACHE,
    ROM_KEEPALIVE
}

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
