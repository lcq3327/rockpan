package io.rockpan.app.ui.screens.tools

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.LazyRow
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.outlined.Add
import androidx.compose.material.icons.outlined.Close
import androidx.compose.material.icons.outlined.Preview
import androidx.compose.material.icons.outlined.WarningAmber
import androidx.compose.material3.Button
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.FilterChip
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.InputChip
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.ModalBottomSheet
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Surface
import androidx.compose.material3.Switch
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.rememberModalBottomSheetState
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import io.rockpan.app.data.api.RockPanApiClient
import io.rockpan.app.data.api.RockPanApiException
import io.rockpan.app.data.model.BatchRenamePreviewItemDto
import io.rockpan.app.data.model.BatchRenameRuleDto
import io.rockpan.app.data.model.DriveFileEntryDto
import kotlinx.coroutines.launch

/**
 * 批量重命名面板（A3-05）：
 * 支持多规则串联、服务端实时预览与冲突阻断，执行后返回 batchId 供文件页一键回滚。
 */
@OptIn(ExperimentalMaterial3Api::class, ExperimentalLayoutApi::class)
@Composable
fun BatchRenameSheet(
    driveId: String,
    driveName: String,
    selectedEntries: List<DriveFileEntryDto>,
    apiClient: RockPanApiClient,
    onDismiss: () -> Unit,
    onVaultLocked: () -> Unit,
    onRenamed: (batchId: String, renamedCount: Int) -> Unit,
    onFeedback: (String) -> Unit
) {
    val sheetState = rememberModalBottomSheetState(skipPartiallyExpanded = true)
    val scope = rememberCoroutineScope()
    val paths = remember(selectedEntries) { selectedEntries.map { it.path } }

    var ruleType by remember { mutableStateOf("replace") }
    var findText by remember { mutableStateOf("") }
    var replaceText by remember { mutableStateOf("") }
    var useRegex by remember { mutableStateOf(false) }
    var ignoreCase by remember { mutableStateOf(false) }
    var prefixText by remember { mutableStateOf("") }
    var suffixText by remember { mutableStateOf("") }
    var seqStart by remember { mutableStateOf("1") }
    var seqStep by remember { mutableStateOf("1") }
    var seqPad by remember { mutableStateOf("2") }
    var caseMode by remember { mutableStateOf("lower") }

    var rulePipeline by remember { mutableStateOf<List<BatchRenameRuleDto>>(emptyList()) }
    var previewItems by remember { mutableStateOf<List<BatchRenamePreviewItemDto>>(emptyList()) }
    var hasConflict by remember { mutableStateOf(false) }
    var hasPreviewed by remember { mutableStateOf(false) }
    var isPreviewing by remember { mutableStateOf(false) }
    var isExecuting by remember { mutableStateOf(false) }
    var errorMessage by remember { mutableStateOf<String?>(null) }

    fun buildEditorRule(): BatchRenameRuleDto = when (ruleType) {
        "replace" -> BatchRenameRuleDto(
            type = "replace",
            find = findText,
            replace = replaceText,
            useRegex = useRegex,
            ignoreCase = ignoreCase
        )
        "affix" -> BatchRenameRuleDto(
            type = "affix",
            prefix = prefixText,
            suffix = suffixText
        )
        "sequence" -> BatchRenameRuleDto(
            type = "sequence",
            prefix = prefixText,
            suffix = suffixText,
            start = seqStart.toIntOrNull() ?: 0,
            step = seqStep.toIntOrNull() ?: 0,
            padWidth = seqPad.toIntOrNull() ?: 0
        )
        "case" -> BatchRenameRuleDto(type = "case", caseMode = caseMode)
        else -> BatchRenameRuleDto(type = ruleType)
    }

    fun effectiveRules(): List<BatchRenameRuleDto> =
        if (rulePipeline.isNotEmpty()) rulePipeline else listOf(buildEditorRule())

    fun invalidatePreview() {
        hasPreviewed = false
        previewItems = emptyList()
        hasConflict = false
    }

    val executableCount = remember(previewItems) { countExecutableRenames(previewItems) }

    ModalBottomSheet(
        onDismissRequest = onDismiss,
        sheetState = sheetState
    ) {
        Column(
            modifier = Modifier
                .fillMaxWidth()
                .padding(horizontal = 16.dp)
                .padding(bottom = 24.dp),
            verticalArrangement = Arrangement.spacedBy(10.dp)
        ) {
            Text("批量重命名", style = MaterialTheme.typography.titleLarge)
            Text(
                "$driveName · 已选 ${paths.size} 项",
                style = MaterialTheme.typography.bodySmall,
                color = MaterialTheme.colorScheme.onSurfaceVariant
            )

            // 规则类型选择
            LazyRow(horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                val types = listOf("replace", "affix", "sequence", "episode", "case", "trim")
                items(types) { t ->
                    FilterChip(
                        selected = ruleType == t,
                        onClick = {
                            ruleType = t
                            invalidatePreview()
                            errorMessage = null
                        },
                        label = { Text(batchRenameRuleTypeLabel(t)) }
                    )
                }
            }

            // 参数表单
            when (ruleType) {
                "replace" -> {
                    OutlinedTextField(
                        value = findText,
                        onValueChange = { findText = it; invalidatePreview() },
                        label = { Text("查找内容") },
                        singleLine = true,
                        modifier = Modifier.fillMaxWidth()
                    )
                    OutlinedTextField(
                        value = replaceText,
                        onValueChange = { replaceText = it; invalidatePreview() },
                        label = { Text("替换为（留空表示删除匹配内容）") },
                        singleLine = true,
                        modifier = Modifier.fillMaxWidth()
                    )
                    Row(
                        modifier = Modifier.fillMaxWidth(),
                        horizontalArrangement = Arrangement.spacedBy(16.dp)
                    ) {
                        Row(verticalAlignment = Alignment.CenterVertically) {
                            Text("正则", style = MaterialTheme.typography.bodySmall)
                            Spacer(modifier = Modifier.width(6.dp))
                            Switch(checked = useRegex, onCheckedChange = { useRegex = it; invalidatePreview() })
                        }
                        Row(verticalAlignment = Alignment.CenterVertically) {
                            Text("忽略大小写", style = MaterialTheme.typography.bodySmall)
                            Spacer(modifier = Modifier.width(6.dp))
                            Switch(checked = ignoreCase, onCheckedChange = { ignoreCase = it; invalidatePreview() })
                        }
                    }
                }
                "affix" -> {
                    Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        OutlinedTextField(
                            value = prefixText,
                            onValueChange = { prefixText = it; invalidatePreview() },
                            label = { Text("添加前缀") },
                            singleLine = true,
                            modifier = Modifier.weight(1f)
                        )
                        OutlinedTextField(
                            value = suffixText,
                            onValueChange = { suffixText = it; invalidatePreview() },
                            label = { Text("添加后缀（保留扩展名）") },
                            singleLine = true,
                            modifier = Modifier.weight(1f)
                        )
                    }
                }
                "sequence" -> {
                    Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        OutlinedTextField(
                            value = seqStart,
                            onValueChange = { seqStart = it; invalidatePreview() },
                            label = { Text("起始") },
                            singleLine = true,
                            keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Number),
                            modifier = Modifier.weight(1f)
                        )
                        OutlinedTextField(
                            value = seqStep,
                            onValueChange = { seqStep = it; invalidatePreview() },
                            label = { Text("步长") },
                            singleLine = true,
                            keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Number),
                            modifier = Modifier.weight(1f)
                        )
                        OutlinedTextField(
                            value = seqPad,
                            onValueChange = { seqPad = it; invalidatePreview() },
                            label = { Text("补零位") },
                            singleLine = true,
                            keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Number),
                            modifier = Modifier.weight(1f)
                        )
                    }
                    Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        OutlinedTextField(
                            value = prefixText,
                            onValueChange = { prefixText = it; invalidatePreview() },
                            label = { Text("前缀模板（可选 {num:02}）") },
                            singleLine = true,
                            modifier = Modifier.weight(1f)
                        )
                        OutlinedTextField(
                            value = suffixText,
                            onValueChange = { suffixText = it; invalidatePreview() },
                            label = { Text("后缀（可选）") },
                            singleLine = true,
                            modifier = Modifier.weight(1f)
                        )
                    }
                }
                "case" -> {
                    FlowRow(horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                        listOf("lower", "upper", "title", "ext_lower").forEach { m ->
                            FilterChip(
                                selected = caseMode == m,
                                onClick = { caseMode = m; invalidatePreview() },
                                label = { Text(batchRenameCaseModeLabel(m)) }
                            )
                        }
                    }
                }
                "episode" -> {
                    Text(
                        "自动识别「第1季第2集」「EP03」「[04]」等剧集命名并规范化为标准 S01E01 格式。",
                        style = MaterialTheme.typography.bodySmall,
                        color = MaterialTheme.colorScheme.onSurfaceVariant
                    )
                }
                "trim" -> {
                    Text(
                        "自动清理文件名首尾空白字符，并将连续多个空格合并为单个空格。",
                        style = MaterialTheme.typography.bodySmall,
                        color = MaterialTheme.colorScheme.onSurfaceVariant
                    )
                }
            }

            // 规则链操作
            Row(
                modifier = Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.SpaceBetween,
                verticalAlignment = Alignment.CenterVertically
            ) {
                TextButton(
                    onClick = {
                        val candidate = buildEditorRule()
                        val err = validateBatchRenameRules(listOf(candidate))
                        if (err != null) {
                            errorMessage = err
                        } else {
                            rulePipeline = rulePipeline + candidate
                            errorMessage = null
                            invalidatePreview()
                        }
                    }
                ) {
                    Icon(Icons.Outlined.Add, contentDescription = null, modifier = Modifier.size(16.dp))
                    Spacer(modifier = Modifier.width(4.dp))
                    Text("添加到规则链")
                }
                if (rulePipeline.isNotEmpty()) {
                    TextButton(onClick = {
                        rulePipeline = emptyList()
                        invalidatePreview()
                    }) {
                        Text("清空规则链")
                    }
                }
            }

            if (rulePipeline.isNotEmpty()) {
                FlowRow(
                    horizontalArrangement = Arrangement.spacedBy(6.dp),
                    verticalArrangement = Arrangement.spacedBy(4.dp)
                ) {
                    rulePipeline.forEachIndexed { idx, r ->
                        InputChip(
                            selected = true,
                            onClick = {
                                rulePipeline = rulePipeline.filterIndexed { i, _ -> i != idx }
                                invalidatePreview()
                            },
                            label = { Text("${idx + 1}. ${batchRenameRuleTypeLabel(r.type)}") },
                            trailingIcon = {
                                Icon(Icons.Outlined.Close, contentDescription = "移除规则", modifier = Modifier.size(14.dp))
                            }
                        )
                    }
                }
            }

            if (errorMessage != null) {
                Surface(
                    shape = RoundedCornerShape(10.dp),
                    color = MaterialTheme.colorScheme.errorContainer,
                    modifier = Modifier.fillMaxWidth()
                ) {
                    Row(modifier = Modifier.padding(10.dp), verticalAlignment = Alignment.CenterVertically) {
                        Icon(Icons.Outlined.WarningAmber, contentDescription = null, tint = MaterialTheme.colorScheme.onErrorContainer, modifier = Modifier.size(16.dp))
                        Spacer(modifier = Modifier.width(6.dp))
                        Text(errorMessage.orEmpty(), style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onErrorContainer)
                    }
                }
            }

            // 预览列表
            if (hasPreviewed) {
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.SpaceBetween,
                    verticalAlignment = Alignment.CenterVertically
                ) {
                    Text(
                        if (hasConflict) "预览存在冲突，请调整规则后再执行" else "预览完成 · 将修改 $executableCount / ${previewItems.size} 项",
                        style = MaterialTheme.typography.labelLarge,
                        color = if (hasConflict) MaterialTheme.colorScheme.error else MaterialTheme.colorScheme.primary
                    )
                }
                Surface(
                    shape = RoundedCornerShape(12.dp),
                    color = MaterialTheme.colorScheme.surfaceContainerLow,
                    modifier = Modifier.fillMaxWidth()
                ) {
                    LazyColumn(modifier = Modifier.heightIn(max = 220.dp)) {
                        items(previewItems, key = { it.srcPath }) { item ->
                            val isErr = item.status !in setOf("ok", "unchanged")
                            Column(modifier = Modifier.padding(horizontal = 12.dp, vertical = 8.dp)) {
                                Row(
                                    modifier = Modifier.fillMaxWidth(),
                                    horizontalArrangement = Arrangement.SpaceBetween,
                                    verticalAlignment = Alignment.CenterVertically
                                ) {
                                    Text(
                                        item.srcName,
                                        style = MaterialTheme.typography.bodySmall,
                                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                                        maxLines = 1,
                                        overflow = TextOverflow.Ellipsis,
                                        modifier = Modifier.weight(1f)
                                    )
                                    Surface(
                                        shape = RoundedCornerShape(6.dp),
                                        color = when {
                                            isErr -> MaterialTheme.colorScheme.errorContainer
                                            item.status == "ok" -> MaterialTheme.colorScheme.primaryContainer
                                            else -> MaterialTheme.colorScheme.surfaceVariant
                                        }
                                    ) {
                                        Text(
                                            batchRenameStatusLabel(item.status),
                                            style = MaterialTheme.typography.labelSmall,
                                            color = when {
                                                isErr -> MaterialTheme.colorScheme.onErrorContainer
                                                item.status == "ok" -> MaterialTheme.colorScheme.onPrimaryContainer
                                                else -> MaterialTheme.colorScheme.onSurfaceVariant
                                            },
                                            modifier = Modifier.padding(horizontal = 6.dp, vertical = 2.dp)
                                        )
                                    }
                                }
                                Text(
                                    "→ ${item.dstName}",
                                    style = MaterialTheme.typography.bodyMedium,
                                    fontWeight = if (item.status == "ok") FontWeight.Medium else FontWeight.Normal,
                                    maxLines = 1,
                                    overflow = TextOverflow.Ellipsis
                                )
                                if (item.reason.isNotBlank()) {
                                    Text(item.reason, style = MaterialTheme.typography.labelSmall, color = MaterialTheme.colorScheme.error)
                                }
                            }
                            HorizontalDivider(color = MaterialTheme.colorScheme.outlineVariant)
                        }
                    }
                }
            }

            Spacer(modifier = Modifier.height(2.dp))
            Row(horizontalArrangement = Arrangement.spacedBy(10.dp), modifier = Modifier.fillMaxWidth()) {
                OutlinedButton(
                    onClick = {
                        val rules = effectiveRules()
                        val err = validateBatchRenameRules(rules)
                        if (err != null) {
                            errorMessage = err
                            return@OutlinedButton
                        }
                        scope.launch {
                            isPreviewing = true
                            errorMessage = null
                            runCatching { apiClient.previewBatchRename(driveId, paths, rules) }
                                .onSuccess { resp ->
                                    previewItems = resp.items
                                    hasConflict = resp.hasConflict
                                    hasPreviewed = true
                                }
                                .onFailure { t ->
                                    if (t is RockPanApiException && t.isVaultLocked) {
                                        onVaultLocked()
                                    } else {
                                        errorMessage = t.message ?: "预览失败"
                                    }
                                }
                            isPreviewing = false
                        }
                    },
                    enabled = !isPreviewing && !isExecuting && paths.isNotEmpty(),
                    modifier = Modifier.weight(1f)
                ) {
                    if (isPreviewing) {
                        CircularProgressIndicator(modifier = Modifier.size(16.dp), strokeWidth = 2.dp)
                    } else {
                        Icon(Icons.Outlined.Preview, contentDescription = null, modifier = Modifier.size(18.dp))
                        Spacer(modifier = Modifier.width(6.dp))
                        Text("预览结果")
                    }
                }
                Button(
                    onClick = {
                        val rules = effectiveRules()
                        scope.launch {
                            isExecuting = true
                            errorMessage = null
                            runCatching { apiClient.executeBatchRename(driveId, paths, rules) }
                                .onSuccess { resp ->
                                    if (resp.renamedCount > 0 && resp.batchId.isNotBlank()) {
                                        onRenamed(resp.batchId, resp.renamedCount)
                                    } else {
                                        onFeedback("没有需要变更的文件名")
                                        onDismiss()
                                    }
                                }
                                .onFailure { t ->
                                    if (t is RockPanApiException && t.isVaultLocked) {
                                        onVaultLocked()
                                    } else {
                                        errorMessage = t.message ?: "执行重命名失败"
                                    }
                                }
                            isExecuting = false
                        }
                    },
                    enabled = hasPreviewed && !hasConflict && executableCount > 0 && !isExecuting && !isPreviewing,
                    modifier = Modifier.weight(1f)
                ) {
                    if (isExecuting) {
                        CircularProgressIndicator(modifier = Modifier.size(16.dp), strokeWidth = 2.dp)
                    } else {
                        Text("执行重命名 ($executableCount)")
                    }
                }
            }
        }
    }
}
