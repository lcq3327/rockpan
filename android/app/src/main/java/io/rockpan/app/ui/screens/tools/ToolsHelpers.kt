package io.rockpan.app.ui.screens.tools

import io.rockpan.app.data.model.BatchRenamePreviewItemDto
import io.rockpan.app.data.model.BatchRenameRuleDto
import io.rockpan.app.data.model.DedupeGroupDto
import io.rockpan.app.data.model.DriveEntityDto
import io.rockpan.app.data.model.UnionMemberDto

const val MIGRATION_MIN_PASSPHRASE_LEN = 12
const val MAX_MIGRATION_BUNDLE_BYTES = 32L * 1024L * 1024L

// ---- A3-04 跨盘去重与空目录清理 ----

fun dedupeFileKey(driveId: String, path: String): String =
    "${driveId.trim()}\u0000${path.trim()}"

fun dedupeMatchModeLabel(mode: String): String = when (mode.trim().lowercase()) {
    "hash_only" -> "仅摘要精确匹配"
    "name_size" -> "仅同名同大小"
    else -> "智能查重（摘要优先+同名同大）"
}

fun dedupeScanStatusLabel(status: String): String = when (status.trim().lowercase()) {
    "running" -> "扫描中"
    "completed" -> "已完成"
    "cancelled" -> "已取消"
    "failed" -> "扫描失败"
    else -> "未扫描"
}

/**
 * 为每个重复文件组保留 1 份副本（若有不可删副本则优先保留不可删项，否则保留最新 modTime 副本），
 * 仅勾选其余 canDelete=true 的冗余副本，确保任意组绝不会被全部清空。
 */
fun selectRedundantCopiesKeepingNewest(groups: List<DedupeGroupDto>): Set<String> {
    val selected = linkedSetOf<String>()
    for (group in groups) {
        if (group.files.size < 2) continue
        val keepIdx = group.files.indexOfFirst { !it.canDelete }
            .takeIf { it >= 0 }
            ?: group.files.indices.maxByOrNull { group.files[it].modTime }
            ?: 0
        group.files.forEachIndexed { idx, file ->
            if (idx != keepIdx && file.canDelete) {
                selected.add(dedupeFileKey(file.driveId, file.path))
            }
        }
    }
    return selected
}

/**
 * 客户端防误删校验：返回所有副本均被勾选的文件组名称列表。
 */
fun findGroupsWithAllCopiesSelected(
    groups: List<DedupeGroupDto>,
    selectedKeys: Set<String>
): List<String> {
    if (selectedKeys.isEmpty()) return emptyList()
    return groups.filter { grp ->
        grp.files.isNotEmpty() && grp.files.all { dedupeFileKey(it.driveId, it.path) in selectedKeys }
    }.map { it.name.ifBlank { it.id } }
}

fun calculateSelectedDedupeBytes(
    groups: List<DedupeGroupDto>,
    selectedKeys: Set<String>
): Long {
    if (selectedKeys.isEmpty()) return 0L
    val counted = mutableSetOf<String>()
    var total = 0L
    for (grp in groups) {
        for (file in grp.files) {
            val key = dedupeFileKey(file.driveId, file.path)
            if (key in selectedKeys && counted.add(key) && file.size > 0L) {
                total += file.size
            }
        }
    }
    return total
}

fun emptyDirKindLabel(kind: String): String = when (kind.trim().lowercase()) {
    "nested_empty" -> "级联空目录"
    else -> "纯空目录"
}

// ---- A3-05 批量重命名 ----

fun batchRenameRuleTypeLabel(type: String): String = when (type.trim().lowercase()) {
    "replace" -> "查找替换"
    "affix" -> "前后缀"
    "trim" -> "清理空格"
    "sequence" -> "序号重排"
    "episode" -> "剧集规范化"
    "case" -> "大小写"
    else -> type.ifBlank { "规则" }
}

fun batchRenameCaseModeLabel(mode: String): String = when (mode.trim().lowercase()) {
    "lower" -> "全部小写"
    "upper" -> "全部大写"
    "title" -> "首字母大写"
    "ext_lower" -> "扩展名小写"
    else -> mode.ifBlank { "大小写" }
}

fun batchRenameStatusLabel(status: String): String = when (status.trim().lowercase()) {
    "ok" -> "就绪"
    "unchanged" -> "无变化"
    "conflict_existing" -> "已存在冲突"
    "conflict_duplicate" -> "重名冲突"
    "invalid_char" -> "非法字符"
    else -> status.ifBlank { "未知" }
}

private val VALID_CASE_MODES = setOf("lower", "upper", "title", "ext_lower")

fun validateBatchRenameRules(rules: List<BatchRenameRuleDto>): String? {
    if (rules.isEmpty()) return "请至少添加一条重命名规则"
    for ((idx, rule) in rules.withIndex()) {
        val label = "第 ${idx + 1} 条规则"
        when (rule.type.trim().lowercase()) {
            "replace" -> {
                if (rule.find.isEmpty()) return "${label}：请填写查找内容"
            }
            "affix" -> {
                if (rule.prefix.isEmpty() && rule.suffix.isEmpty()) {
                    return "${label}：前缀和后缀至少填写一项"
                }
            }
            "sequence" -> {
                if (rule.start < 1) return "${label}：起始序号须大于等于 1"
                if (rule.step < 1) return "${label}：步长须大于等于 1"
                if (rule.padWidth !in 1..8) return "${label}：补零位数须在 1~8 之间"
            }
            "case" -> {
                if (rule.caseMode.trim().lowercase() !in VALID_CASE_MODES) {
                    return "${label}：请选择有效的大小写转换模式"
                }
            }
            "trim", "episode" -> Unit
            else -> return "${label}：不支持的规则类型"
        }
    }
    return null
}

fun countExecutableRenames(items: List<BatchRenamePreviewItemDto>): Int =
    items.count { it.status.equals("ok", ignoreCase = true) }

// ---- A3-06 自动化整理规则 ----

fun autoRuleActionLabel(action: String): String = when (action.trim().lowercase()) {
    "move_to" -> "移动到云端"
    "encrypt_in" -> "加密移入保险箱"
    else -> "复制到云端"
}

fun autoRuleSourceKindLabel(kind: String): String = when (kind.trim().lowercase()) {
    "cloud" -> "云盘目录"
    else -> "本机目录"
}

fun parseMatchExtensions(raw: String): List<String> {
    if (raw.isBlank()) return emptyList()
    val seen = linkedSetOf<String>()
    raw.split(',', '，', ';', '；', ' ', '\t', '\n', '\r').forEach { part ->
        val clean = part.trim().lowercase()
        if (clean.isEmpty()) return@forEach
        val normalized = if (clean.startsWith(".")) clean else ".$clean"
        if (normalized.length > 1) {
            seen.add(normalized)
        }
    }
    return seen.toList()
}

fun validateAutoRuleInput(
    name: String,
    sourceKind: String,
    localSourceDir: String,
    cloudSourceAccountId: String,
    cloudSourceDir: String,
    targetAccountId: String,
    targetDir: String,
    action: String,
    minBytes: Long,
    maxBytes: Long,
    minAgeSec: Long
): String? {
    if (name.trim().isEmpty()) return "请填写规则名称"
    val cleanTargetDir = targetDir.replace('\\', '/').trim().trimEnd('/').ifEmpty { "" }
    if (targetAccountId.trim().isEmpty()) return "请选择目标云端网盘"
    if (cleanTargetDir.isEmpty() || cleanTargetDir == "/") return "目标目录不能为虚拟根目录 /"

    when (sourceKind.trim().lowercase()) {
        "local" -> {
            val cleanLocal = localSourceDir.trim()
            if (cleanLocal.isEmpty()) return "请选择本机源文件夹"
            if (!cleanLocal.startsWith("/")) return "本机源路径必须为绝对路径"
        }
        "cloud" -> {
            val cleanSrc = cloudSourceDir.replace('\\', '/').trim().trimEnd('/').ifEmpty { "" }
            if (cloudSourceAccountId.trim().isEmpty()) return "请选择云端源网盘"
            if (cleanSrc.isEmpty() || cleanSrc == "/") return "云端源目录不能为虚拟根目录 /"
            if (cleanSrc == cleanTargetDir) return "云端源目录与目标目录不能相同"
        }
        else -> return "源类型仅支持本机或云盘"
    }

    if (action.trim().lowercase() !in setOf("copy_to", "move_to", "encrypt_in")) {
        return "不支持的执行动作"
    }
    if (minBytes < 0L || maxBytes < 0L) return "文件大小过滤不能为负数"
    if (maxBytes > 0L && maxBytes < minBytes) return "体积上限不能小于体积下限"
    if (minAgeSec < 0L) return "文件稳定驻留时间不能为负数"
    return null
}

// ---- A3-07 多盘合并池编排 ----

fun unionWritePolicyLabel(policy: String): String = when (policy.trim().lowercase()) {
    "first_fit" -> "按优先级顺序写入"
    "round_robin" -> "轮询均衡写入"
    else -> "优先剩余空间最大"
}

fun unionReadPolicyLabel(policy: String): String = when (policy.trim().lowercase()) {
    "first_found" -> "首个命中优先"
    else -> "合并全部成员目录"
}

/**
 * 过滤可加入多盘合并池的成员网盘（排除已有合并池、临时分享与整盘加密盘，对齐 Go 隔离规则）。
 */
fun eligibleUnionMemberDrives(drives: List<DriveEntityDto>): List<DriveEntityDto> {
    return drives.filter { drive ->
        if (drive.isUnionPool || drive.isTempShare) return@filter false
        if (drive.crypt.enabled && drive.crypt.scopePrefix.isBlank()) return@filter false
        true
    }
}

private fun normalizeUnionRoot(raw: String): String {
    val clean = raw.replace('\\', '/').trim().trimEnd('/')
    return when {
        clean.isEmpty() -> "/"
        clean.startsWith("/") -> clean
        else -> "/$clean"
    }
}

fun validateUnionPoolInput(name: String, members: List<UnionMemberDto>): String? {
    if (name.trim().isEmpty()) return "请填写合并池名称"
    if (members.isEmpty()) return "请至少添加一个成员网盘"
    val seen = mutableSetOf<String>()
    for ((idx, member) in members.withIndex()) {
        if (member.accountId.trim().isEmpty()) return "第 ${idx + 1} 个成员未选择网盘"
        val rawRoot = member.rootPath.replace('\\', '/')
        if (rawRoot.split('/').any { it == ".." }) {
            return "第 ${idx + 1} 个成员路径不能包含 .."
        }
        val key = "${member.accountId.trim()}\u0000${normalizeUnionRoot(rawRoot)}"
        if (!seen.add(key)) {
            return "存在重复的成员网盘与目录组合"
        }
    }
    return null
}

// ---- A3-08 .rpbak 加密迁移包 ----

fun validateMigrationExportPassphrase(passphrase: String, confirm: String): String? {
    val trimmed = passphrase.trim()
    return when {
        trimmed.length < MIGRATION_MIN_PASSPHRASE_LEN ->
            "迁移密码至少需要 $MIGRATION_MIN_PASSPHRASE_LEN 位字符"
        passphrase != confirm ->
            "两次输入的迁移密码不一致"
        else -> null
    }
}

fun validateMigrationImportInput(fileSizeBytes: Long, passphrase: String): String? = when {
    fileSizeBytes <= 0L -> "请先选择 .rpbak 加密迁移包文件"
    fileSizeBytes > MAX_MIGRATION_BUNDLE_BYTES -> "迁移包文件超出 32 MiB 上限"
    passphrase.trim().length < MIGRATION_MIN_PASSPHRASE_LEN ->
        "迁移密码至少需要 $MIGRATION_MIN_PASSPHRASE_LEN 位字符"
    else -> null
}

fun formatMigrationDomainLabel(domain: String): String = when (domain.trim().lowercase()) {
    "account" -> "网盘账号凭据"
    "crypt" -> "加密保险箱口令"
    "external_rpc" -> "外部下载器凭据"
    "lan_gateway" -> "局域网共享凭据"
    "paired_peer" -> "跨端配对节点"
    "proxy" -> "代理认证信息"
    "oauth_app" -> "OAuth 应用配置"
    "trash" -> "加密回收站密钥"
    "mcp" -> "MCP 接入密钥"
    else -> domain.ifBlank { "未知凭据域" }
}
