package io.rockpan.app.ui.screens.sync

import io.rockpan.app.data.api.RockPanApiClient
import io.rockpan.app.data.model.DriveEntityDto
import io.rockpan.app.data.model.FolderDiffItemDto

val DEFAULT_IGNORE_RULES_PRESET: String =
    ".git/\nnode_modules/\n*.tmp\n.DS_Store\nThumbs.db"

val CRON_PRESETS: List<Pair<String, String>> = listOf(
    "" to "不启用定时",
    "*/15 * * * *" to "每 15 分钟",
    "0 * * * *" to "每小时",
    "0 3 * * *" to "每日 03:00",
    "0 3 * * 0" to "每周日 03:00"
)

fun joinMountVfsPath(mountVfsPath: String, relDir: String): String {
    val base = mountVfsPath.replace('\\', '/').trim().trimEnd('/').let {
        if (it.isEmpty()) "" else if (it.startsWith("/")) it else "/$it"
    }
    val rel = relDir.replace('\\', '/').trim().trim('/')
    return when {
        base.isEmpty() && rel.isEmpty() -> "/"
        base.isEmpty() -> "/$rel"
        rel.isEmpty() -> base
        else -> "$base/$rel"
    }
}

/**
 * 确保指定网盘已在 Go 核心内存 VFS 中绑定，并返回对应完整 VFS 路径（供 /api/vfs/diff 等使用）。
 */
suspend fun resolveCloudVfsPath(
    apiClient: RockPanApiClient,
    driveId: String,
    relDir: String
): String {
    var mountPath = apiClient.listMounts().mounts
        .firstOrNull { it.accountId == driveId || it.id == driveId }
        ?.vfsPath
        .orEmpty()
    if (mountPath.isBlank()) {
        runCatching { apiClient.listDriveFiles(driveId, "/") }
        mountPath = apiClient.listMounts().mounts
            .firstOrNull { it.accountId == driveId || it.id == driveId }
            ?.vfsPath
            .orEmpty()
    }
    if (mountPath.isBlank()) {
        throw IllegalStateException("找不到该网盘的挂载路径，请先确认网盘状态后重试")
    }
    return joinMountVfsPath(mountPath, relDir)
}

// ---- A3-01 目录差异对比 ----

fun diffCategoryLabel(category: String): String = when (category.trim().lowercase()) {
    "only_left" -> "仅左侧"
    "only_right" -> "仅右侧"
    "size_or_time_diff" -> "大小/时间不同"
    "identical" -> "一致"
    else -> category.ifBlank { "未知" }
}

fun filterDiffItems(
    items: List<FolderDiffItemDto>,
    categoryFilter: String
): List<FolderDiffItemDto> {
    val clean = categoryFilter.trim().lowercase()
    if (clean.isEmpty() || clean == "all") return items
    if (clean == "diff") return items.filter { !it.category.equals("identical", ignoreCase = true) }
    return items.filter { it.category.equals(clean, ignoreCase = true) }
}

/**
 * 过滤出在指定源端真实存在且存在差异的待补齐路径，确保绝不向目标端误传删除或无意义一致项。
 */
fun filterSyncableDiffPaths(
    items: List<FolderDiffItemDto>,
    selectedPaths: Set<String>,
    direction: String
): List<String> {
    if (selectedPaths.isEmpty()) return emptyList()
    val allowedCategories = when (direction.trim().lowercase()) {
        "left_to_right" -> setOf("only_left", "size_or_time_diff")
        "right_to_left" -> setOf("only_right", "size_or_time_diff")
        else -> return emptyList()
    }
    return items
        .filter { it.relPath in selectedPaths && it.category.lowercase() in allowedCategories }
        .map { it.relPath }
}

// ---- A3-02 受控三方双向同步 ----

fun syncConflictPolicyLabel(policy: String): String = when (policy.trim().lowercase()) {
    "keep_both" -> "保留双方副本"
    "local_wins" -> "本地优先"
    "remote_wins" -> "云端优先"
    else -> policy.ifBlank { "保留双方副本" }
}

fun syncDeletePolicyLabel(policy: String): String = when (policy.trim().lowercase()) {
    "trash_only" -> "仅移入回收站"
    "never_delete" -> "永不删除"
    "propagate_delete" -> "传播删除"
    else -> policy.ifBlank { "仅移入回收站" }
}

fun syncActionLabel(action: String): String = when (action.trim().lowercase()) {
    "push" -> "上传"
    "pull" -> "下载"
    "mkdir_local" -> "本地建目录"
    "mkdir_remote" -> "云端建目录"
    "trash_local" -> "本地移入回收站"
    "trash_remote" -> "云端移入回收站"
    "delete_local" -> "删除本地"
    "delete_remote" -> "删除云端"
    "conflict_copy" -> "冲突副本"
    "skip" -> "跳过"
    else -> action.ifBlank { "操作" }
}

fun syncConflictSideLabel(side: String): String = when (side.trim().lowercase()) {
    "local" -> "本地"
    "remote" -> "云端"
    "both" -> "双方同时变更"
    else -> side.ifBlank { "未知" }
}

/**
 * 过滤可绑定为双向同步远端的网盘（排除合并池、临时分享、只读盘与整盘加密盘，与 Go 校验一致）。
 */
fun eligibleSyncCloudDrives(drives: List<DriveEntityDto>): List<DriveEntityDto> {
    return drives.filter { drive ->
        if (drive.isUnionPool || drive.isTempShare || drive.readOnly) return@filter false
        if (drive.crypt.enabled && drive.crypt.scopePrefix.isBlank()) return@filter false
        true
    }
}

fun validateSyncPairInput(
    name: String,
    localDir: String,
    accountId: String,
    remoteDir: String
): String? = when {
    name.trim().isEmpty() -> "请填写规则名称"
    localDir.trim().isEmpty() -> "请选择本地同步文件夹"
    !localDir.trim().startsWith("/") -> "本地同步路径必须为绝对路径"
    accountId.trim().isEmpty() -> "请选择目标云端网盘"
    remoteDir.trim().isEmpty() -> "请选择云端同步目录"
    else -> null
}

// ---- A3-03 单向增量备份 ----

fun backupSourceKindLabel(kind: String): String = when (kind.trim().lowercase()) {
    "cloud" -> "云盘 → 云盘"
    else -> "本机 → 云盘"
}

fun backupDeletePolicyLabel(policy: String): String = when (policy.trim().lowercase()) {
    "mirror" -> "镜像删除"
    else -> "增量保留"
}

fun validateBackupJobInput(
    label: String,
    sourceKind: String,
    localDir: String,
    sourceVfsDir: String,
    targetAccountId: String,
    targetVfsDir: String,
    deletePolicy: String,
    confirmMirror: String
): String? {
    val cleanLabel = label.trim()
    val cleanKind = sourceKind.trim().lowercase().ifEmpty { "local" }
    val cleanDst = targetVfsDir.replace('\\', '/').trim().trimEnd('/').ifEmpty { "" }
    if (cleanLabel.isEmpty()) return "请填写备份规则名称"
    if (targetAccountId.trim().isEmpty()) return "请选择目标网盘账号"
    if (cleanDst.isEmpty() || cleanDst == "/") return "目标云端目录不能为虚拟根目录 /"

    if (cleanKind == "cloud") {
        val cleanSrc = sourceVfsDir.replace('\\', '/').trim().trimEnd('/').ifEmpty { "" }
        if (cleanSrc.isEmpty() || cleanSrc == "/") return "源云端目录不能为虚拟根目录 /"
        if (cleanSrc == cleanDst || cleanDst.startsWith("$cleanSrc/") || cleanSrc.startsWith("$cleanDst/")) {
            return "源云端目录与目标云端目录不能相同或互为父子目录"
        }
    } else {
        if (localDir.trim().isEmpty()) return "请选择本地源文件夹"
    }

    if (deletePolicy.trim().lowercase() == "mirror" && confirmMirror.trim() != cleanLabel) {
        return "启用镜像删除 (mirror) 必须准确输入规则名称进行二次确认"
    }
    return null
}
