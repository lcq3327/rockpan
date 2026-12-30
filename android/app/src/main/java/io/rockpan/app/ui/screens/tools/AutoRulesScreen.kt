package io.rockpan.app.ui.screens.tools

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.outlined.ArrowBack
import androidx.compose.material.icons.outlined.Add
import androidx.compose.material.icons.outlined.AutoFixHigh
import androidx.compose.material.icons.outlined.DeleteOutline
import androidx.compose.material.icons.outlined.Edit
import androidx.compose.material.icons.outlined.Folder
import androidx.compose.material.icons.outlined.PlayArrow
import androidx.compose.material.icons.outlined.Visibility
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.Card
import androidx.compose.material3.CardDefaults
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.FilterChip
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.ModalBottomSheet
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.SegmentedButton
import androidx.compose.material3.SegmentedButtonDefaults
import androidx.compose.material3.SingleChoiceSegmentedButtonRow
import androidx.compose.material3.Surface
import androidx.compose.material3.Switch
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.rememberModalBottomSheetState
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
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
import io.rockpan.app.data.model.AutoRuleDto
import io.rockpan.app.data.model.AutoRuleRunResultDto
import io.rockpan.app.data.model.AutoRuleUpsertRequest
import io.rockpan.app.data.model.DriveEntityDto
import io.rockpan.app.ui.components.RockPanEmptyView
import io.rockpan.app.ui.components.RockPanLoadingView
import io.rockpan.app.ui.screens.files.FolderPickerSheet
import io.rockpan.app.ui.screens.sync.CRON_PRESETS
import io.rockpan.app.ui.screens.sync.LocalFolderPickerSheet
import io.rockpan.app.ui.screens.sync.resolveCloudVfsPath
import io.rockpan.app.ui.theme.TabularNumberStyle
import io.rockpan.app.utils.formatByteSize
import io.rockpan.app.utils.formatRelativeTime
import kotlinx.coroutines.launch

/**
 * 自动化整理规则管理（A3-06）：
 * 支持本机/云盘源、copy_to/move_to/encrypt_in 动作、扩展名/正则/体积/驻留时间过滤、试运行与立即执行。
 */
@OptIn(ExperimentalMaterial3Api::class, ExperimentalLayoutApi::class)
@Composable
fun AutoRulesScreen(
    drives: List<DriveEntityDto>,
    apiClient: RockPanApiClient,
    onBack: () -> Unit,
    onVaultLocked: () -> Unit,
    onDataMutated: () -> Unit,
    onFeedback: (String) -> Unit,
    showBackButton: Boolean = true,
    modifier: Modifier = Modifier
) {
    val scope = rememberCoroutineScope()
    var rules by remember { mutableStateOf<List<AutoRuleDto>>(emptyList()) }
    var isLoading by remember { mutableStateOf(false) }
    var isBusy by remember { mutableStateOf(false) }
    var errorMessage by remember { mutableStateOf<String?>(null) }

    var editingRule by remember { mutableStateOf<AutoRuleDto?>(null) }
    var showEditor by remember { mutableStateOf(false) }
    var pendingDelete by remember { mutableStateOf<AutoRuleDto?>(null) }
    var runResult by remember { mutableStateOf<AutoRuleRunResultDto?>(null) }

    fun handleErr(err: Throwable) {
        if (err is RockPanApiException && err.isVaultLocked) {
            onVaultLocked()
        } else {
            errorMessage = err.message ?: "操作失败"
        }
    }

    suspend fun loadRules() {
        isLoading = true
        errorMessage = null
        runCatching { apiClient.listAutoRules() }
            .onSuccess { rules = it.rules }
            .onFailure { handleErr(it) }
        isLoading = false
    }

    LaunchedEffect(apiClient) { loadRules() }

    Column(modifier = modifier.fillMaxSize()) {
        Row(
            modifier = Modifier
                .fillMaxWidth()
                .padding(horizontal = 8.dp, vertical = 6.dp),
            verticalAlignment = Alignment.CenterVertically
        ) {
            if (showBackButton) {
                IconButton(onClick = onBack) {
                    Icon(Icons.AutoMirrored.Outlined.ArrowBack, contentDescription = "返回")
                }
            } else {
                Spacer(modifier = Modifier.width(8.dp))
            }
            Column(modifier = Modifier.weight(1f)) {
                Text("自动化整理规则", style = MaterialTheme.typography.titleLarge)
                Text(
                    "按扩展名、正则、体积与文件年龄自动归档",
                    style = MaterialTheme.typography.bodySmall,
                    color = MaterialTheme.colorScheme.onSurfaceVariant
                )
            }
            Button(
                onClick = {
                    editingRule = null
                    showEditor = true
                },
                contentPadding = PaddingValues(horizontal = 12.dp, vertical = 6.dp)
            ) {
                Icon(Icons.Outlined.Add, contentDescription = null, modifier = Modifier.size(18.dp))
                Spacer(modifier = Modifier.width(4.dp))
                Text("新建")
            }
        }

        if (errorMessage != null) {
            Surface(
                shape = RoundedCornerShape(12.dp),
                color = MaterialTheme.colorScheme.errorContainer,
                modifier = Modifier
                    .fillMaxWidth()
                    .padding(horizontal = 16.dp, vertical = 4.dp)
            ) {
                Text(
                    errorMessage.orEmpty(),
                    style = MaterialTheme.typography.bodySmall,
                    color = MaterialTheme.colorScheme.onErrorContainer,
                    modifier = Modifier.padding(12.dp)
                )
            }
        }

        when {
            isLoading && rules.isEmpty() -> RockPanLoadingView(message = "正在读取自动化规则...")
            rules.isEmpty() -> RockPanEmptyView(
                title = "暂无自动化整理规则",
                subtitle = "点击右上角「新建」配置定时归档或一键加密入箱规则",
                icon = Icons.Outlined.AutoFixHigh
            )
            else -> LazyColumn(
                modifier = Modifier.weight(1f),
                contentPadding = PaddingValues(16.dp),
                verticalArrangement = Arrangement.spacedBy(12.dp)
            ) {
                items(rules, key = { it.id }) { rule ->
                    Card(
                        shape = RoundedCornerShape(18.dp),
                        colors = CardDefaults.cardColors(containerColor = MaterialTheme.colorScheme.surface)
                    ) {
                        Column(
                            modifier = Modifier.padding(14.dp),
                            verticalArrangement = Arrangement.spacedBy(8.dp)
                        ) {
                            Row(
                                modifier = Modifier.fillMaxWidth(),
                                verticalAlignment = Alignment.CenterVertically,
                                horizontalArrangement = Arrangement.SpaceBetween
                            ) {
                                Column(modifier = Modifier.weight(1f)) {
                                    Text(
                                        rule.name,
                                        style = MaterialTheme.typography.titleMedium,
                                        maxLines = 1,
                                        overflow = TextOverflow.Ellipsis
                                    )
                                    Text(
                                        "${autoRuleSourceKindLabel(rule.sourceKind)}：${rule.sourceDir} → ${rule.targetDir}",
                                        style = MaterialTheme.typography.bodySmall,
                                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                                        maxLines = 2,
                                        overflow = TextOverflow.Ellipsis
                                    )
                                }
                                Switch(
                                    checked = rule.enabled,
                                    enabled = !isBusy,
                                    onCheckedChange = { checked ->
                                        scope.launch {
                                            isBusy = true
                                            runCatching { apiClient.toggleAutoRule(rule.id, checked) }
                                                .onSuccess { resp ->
                                                    rules = rules.map { if (it.id == rule.id) resp.rule else it }
                                                    onDataMutated()
                                                }
                                                .onFailure { handleErr(it) }
                                            isBusy = false
                                        }
                                    }
                                )
                            }

                            FlowRow(
                                horizontalArrangement = Arrangement.spacedBy(6.dp),
                                verticalArrangement = Arrangement.spacedBy(4.dp)
                            ) {
                                SmallTag(autoRuleActionLabel(rule.action))
                                SmallTag(rule.scheduleCron.ifBlank { "*/30 * * * *" })
                                if (rule.matchExts.isNotEmpty()) {
                                    SmallTag(rule.matchExts.joinToString(" "))
                                }
                                if (rule.wifiOnly) {
                                    SmallTag("仅 Wi-Fi")
                                }
                                if (rule.lastRunAt > 0L) {
                                    SmallTag("上次 ${formatRelativeTime(rule.lastRunAt)}")
                                }
                            }

                            Row(
                                modifier = Modifier.fillMaxWidth(),
                                horizontalArrangement = Arrangement.spacedBy(6.dp)
                            ) {
                                OutlinedButton(
                                    onClick = {
                                        scope.launch {
                                            isBusy = true
                                            errorMessage = null
                                            runCatching { apiClient.dryRunAutoRule(rule.id) }
                                                .onSuccess { runResult = it }
                                                .onFailure { handleErr(it) }
                                            isBusy = false
                                        }
                                    },
                                    enabled = !isBusy,
                                    contentPadding = PaddingValues(horizontal = 10.dp, vertical = 4.dp)
                                ) {
                                    Icon(Icons.Outlined.Visibility, contentDescription = null, modifier = Modifier.size(16.dp))
                                    Spacer(modifier = Modifier.width(4.dp))
                                    Text("预演")
                                }
                                Button(
                                    onClick = {
                                        scope.launch {
                                            isBusy = true
                                            errorMessage = null
                                            runCatching { apiClient.runAutoRule(rule.id) }
                                                .onSuccess {
                                                    runResult = it
                                                    loadRules()
                                                    onDataMutated()
                                                }
                                                .onFailure { handleErr(it) }
                                            isBusy = false
                                        }
                                    },
                                    enabled = !isBusy,
                                    contentPadding = PaddingValues(horizontal = 10.dp, vertical = 4.dp)
                                ) {
                                    Icon(Icons.Outlined.PlayArrow, contentDescription = null, modifier = Modifier.size(16.dp))
                                    Spacer(modifier = Modifier.width(4.dp))
                                    Text("执行")
                                }
                                Spacer(modifier = Modifier.weight(1f))
                                IconButton(onClick = {
                                    editingRule = rule
                                    showEditor = true
                                }) {
                                    Icon(Icons.Outlined.Edit, contentDescription = "编辑规则")
                                }
                                IconButton(onClick = { pendingDelete = rule }) {
                                    Icon(Icons.Outlined.DeleteOutline, contentDescription = "删除规则", tint = MaterialTheme.colorScheme.error)
                                }
                            }
                        }
                    }
                }
            }
        }
    }

    if (showEditor) {
        AutoRuleEditorSheet(
            initial = editingRule,
            drives = drives,
            apiClient = apiClient,
            onDismiss = { showEditor = false },
            onVaultLocked = onVaultLocked,
            onSaved = {
                showEditor = false
                scope.launch { loadRules() }
                onDataMutated()
                onFeedback(if (editingRule == null) "已创建自动化规则" else "已更新自动化规则")
            }
        )
    }

    val deleting = pendingDelete
    if (deleting != null) {
        AlertDialog(
            onDismissRequest = { pendingDelete = null },
            title = { Text("删除自动化规则") },
            text = { Text("确认删除规则「${deleting.name}」吗？不会删除已归档的文件。") },
            confirmButton = {
                TextButton(
                    onClick = {
                        scope.launch {
                            pendingDelete = null
                            isBusy = true
                            runCatching { apiClient.deleteAutoRule(deleting.id) }
                                .onSuccess {
                                    rules = rules.filterNot { it.id == deleting.id }
                                    onDataMutated()
                                    onFeedback("已删除规则")
                                }
                                .onFailure { handleErr(it) }
                            isBusy = false
                        }
                    },
                    colors = ButtonDefaults.textButtonColors(contentColor = MaterialTheme.colorScheme.error)
                ) { Text("删除规则") }
            },
            dismissButton = {
                TextButton(onClick = { pendingDelete = null }) { Text("取消") }
            }
        )
    }

    val result = runResult
    if (result != null) {
        ModalBottomSheet(onDismissRequest = { runResult = null }) {
            Column(
                modifier = Modifier
                    .fillMaxWidth()
                    .padding(horizontal = 16.dp)
                    .padding(bottom = 24.dp),
                verticalArrangement = Arrangement.spacedBy(8.dp)
            ) {
                Text(
                    if (result.dryRun) "规则预演结果" else "规则执行报告",
                    style = MaterialTheme.typography.titleLarge
                )
                Text(
                    "命中 ${result.matchedCount} · 入队 ${result.queuedCount} · 跳过 ${result.skippedCount}",
                    style = MaterialTheme.typography.bodyMedium.merge(TabularNumberStyle)
                )
                if (result.summaryMsg.isNotBlank()) {
                    Text(
                        result.summaryMsg,
                        style = MaterialTheme.typography.bodySmall,
                        color = MaterialTheme.colorScheme.onSurfaceVariant
                    )
                }
                if (result.items.isNotEmpty()) {
                    HorizontalDivider()
                    LazyColumn(modifier = Modifier.heightIn(max = 260.dp)) {
                        items(result.items.take(100)) { it ->
                            Column(modifier = Modifier.padding(vertical = 6.dp)) {
                                Row(
                                    modifier = Modifier.fillMaxWidth(),
                                    horizontalArrangement = Arrangement.SpaceBetween
                                ) {
                                    Text(it.name, style = MaterialTheme.typography.bodyMedium, maxLines = 1, overflow = TextOverflow.Ellipsis, modifier = Modifier.weight(1f))
                                    Text(formatByteSize(it.size), style = MaterialTheme.typography.labelSmall.merge(TabularNumberStyle))
                                }
                                if (it.skipReason.isNotBlank()) {
                                    Text(
                                        "跳过：${it.skipReason}",
                                        style = MaterialTheme.typography.labelSmall,
                                        color = MaterialTheme.colorScheme.onSurfaceVariant
                                    )
                                } else if (it.targetPath.isNotBlank()) {
                                    Text(
                                        "→ ${it.targetPath}",
                                        style = MaterialTheme.typography.labelSmall,
                                        color = MaterialTheme.colorScheme.primary,
                                        maxLines = 1,
                                        overflow = TextOverflow.Ellipsis
                                    )
                                }
                            }
                            HorizontalDivider(color = MaterialTheme.colorScheme.outlineVariant)
                        }
                    }
                }
            }
        }
    }
}

@OptIn(ExperimentalMaterial3Api::class, ExperimentalLayoutApi::class)
@Composable
private fun AutoRuleEditorSheet(
    initial: AutoRuleDto?,
    drives: List<DriveEntityDto>,
    apiClient: RockPanApiClient,
    onDismiss: () -> Unit,
    onVaultLocked: () -> Unit,
    onSaved: () -> Unit
) {
    val sheetState = rememberModalBottomSheetState(skipPartiallyExpanded = true)
    val scope = rememberCoroutineScope()
    val writableDrives = remember(drives) { drives.filter { !it.isTempShare && !it.readOnly } }

    var name by remember { mutableStateOf(initial?.name.orEmpty()) }
    var sourceKind by remember { mutableStateOf(initial?.sourceKind ?: "local") }
    var localSourceDir by remember { mutableStateOf(if (initial?.sourceKind == "local") initial.sourceDir else "") }
    var cloudSourceDriveId by remember { mutableStateOf(initial?.sourceAccountId.orEmpty()) }
    var cloudSourceDir by remember { mutableStateOf(if (initial?.sourceKind == "cloud") initial.sourceDir else "") }
    var targetDriveId by remember { mutableStateOf(initial?.targetAccountId?.ifBlank { null } ?: writableDrives.firstOrNull()?.id.orEmpty()) }
    var targetDir by remember { mutableStateOf(initial?.targetDir.orEmpty()) }
    var action by remember { mutableStateOf(initial?.action ?: "copy_to") }
    var extText by remember { mutableStateOf(initial?.matchExts?.joinToString(", ").orEmpty()) }
    var regexText by remember { mutableStateOf(initial?.matchRegex.orEmpty()) }
    var minMbText by remember { mutableStateOf(if ((initial?.minBytes ?: 0L) > 0L) (initial!!.minBytes / (1024 * 1024)).toString() else "") }
    var maxMbText by remember { mutableStateOf(if ((initial?.maxBytes ?: 0L) > 0L) (initial!!.maxBytes / (1024 * 1024)).toString() else "") }
    var minAgeText by remember { mutableStateOf((initial?.minAgeSec ?: 60L).toString()) }
    var scheduleCron by remember { mutableStateOf(initial?.scheduleCron?.ifBlank { "*/30 * * * *" } ?: "*/30 * * * *") }
    var wifiOnly by remember { mutableStateOf(initial?.wifiOnly ?: true) }

    var pickerTarget by remember { mutableStateOf<String?>(null) } // local_src | cloud_src | cloud_dst
    var isSaving by remember { mutableStateOf(false) }
    var errorMsg by remember { mutableStateOf<String?>(null) }

    ModalBottomSheet(onDismissRequest = onDismiss, sheetState = sheetState) {
        Column(
            modifier = Modifier
                .fillMaxWidth()
                .verticalScroll(rememberScrollState())
                .padding(horizontal = 16.dp)
                .padding(bottom = 28.dp),
            verticalArrangement = Arrangement.spacedBy(10.dp)
        ) {
            Text(if (initial == null) "新建自动化规则" else "编辑自动化规则", style = MaterialTheme.typography.titleLarge)

            OutlinedTextField(
                value = name,
                onValueChange = { name = it },
                label = { Text("规则名称") },
                singleLine = true,
                modifier = Modifier.fillMaxWidth()
            )

            SingleChoiceSegmentedButtonRow(modifier = Modifier.fillMaxWidth()) {
                SegmentedButton(
                    selected = sourceKind == "local",
                    onClick = { sourceKind = "local" },
                    shape = SegmentedButtonDefaults.itemShape(0, 2)
                ) { Text("本机源") }
                SegmentedButton(
                    selected = sourceKind == "cloud",
                    onClick = { sourceKind = "cloud" },
                    shape = SegmentedButtonDefaults.itemShape(1, 2)
                ) { Text("云盘源") }
            }

            OutlinedButton(
                onClick = { pickerTarget = if (sourceKind == "local") "local_src" else "cloud_src" },
                modifier = Modifier.fillMaxWidth()
            ) {
                Icon(Icons.Outlined.Folder, contentDescription = null, modifier = Modifier.size(18.dp))
                Spacer(modifier = Modifier.width(6.dp))
                val label = if (sourceKind == "local") {
                    localSourceDir.ifBlank { "选择本机源文件夹" }
                } else {
                    cloudSourceDir.ifBlank { "选择云端源文件夹" }
                }
                Text(label, maxLines = 1, overflow = TextOverflow.Ellipsis)
            }

            OutlinedButton(
                onClick = { pickerTarget = "cloud_dst" },
                modifier = Modifier.fillMaxWidth()
            ) {
                Icon(Icons.Outlined.Folder, contentDescription = null, modifier = Modifier.size(18.dp))
                Spacer(modifier = Modifier.width(6.dp))
                Text(targetDir.ifBlank { "选择目标云端文件夹" }, maxLines = 1, overflow = TextOverflow.Ellipsis)
            }

            Text("执行动作", style = MaterialTheme.typography.labelMedium, color = MaterialTheme.colorScheme.onSurfaceVariant)
            FlowRow(horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                listOf("copy_to", "move_to", "encrypt_in").forEach { act ->
                    FilterChip(
                        selected = action == act,
                        onClick = { action = act },
                        label = { Text(autoRuleActionLabel(act)) }
                    )
                }
            }
            if (action == "encrypt_in") {
                Text(
                    "提示：目标目录必须处于私密保险箱加密作用域内。",
                    style = MaterialTheme.typography.labelSmall,
                    color = MaterialTheme.colorScheme.tertiary
                )
            }

            OutlinedTextField(
                value = extText,
                onValueChange = { extText = it },
                label = { Text("扩展名过滤（如 pdf, jpg, mp4）") },
                singleLine = true,
                modifier = Modifier.fillMaxWidth()
            )
            OutlinedTextField(
                value = regexText,
                onValueChange = { regexText = it },
                label = { Text("文件名正则（可选）") },
                singleLine = true,
                modifier = Modifier.fillMaxWidth()
            )

            Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                OutlinedTextField(
                    value = minMbText,
                    onValueChange = { minMbText = it },
                    label = { Text("最小 MiB") },
                    keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Number),
                    singleLine = true,
                    modifier = Modifier.weight(1f)
                )
                OutlinedTextField(
                    value = maxMbText,
                    onValueChange = { maxMbText = it },
                    label = { Text("最大 MiB") },
                    keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Number),
                    singleLine = true,
                    modifier = Modifier.weight(1f)
                )
                OutlinedTextField(
                    value = minAgeText,
                    onValueChange = { minAgeText = it },
                    label = { Text("驻留秒") },
                    keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Number),
                    singleLine = true,
                    modifier = Modifier.weight(1f)
                )
            }

            Text("定时周期", style = MaterialTheme.typography.labelMedium, color = MaterialTheme.colorScheme.onSurfaceVariant)
            FlowRow(horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                val cronOptions = listOf("*/30 * * * *" to "每 30 分钟") + CRON_PRESETS.filter { it.first.isNotEmpty() }
                cronOptions.forEach { (cron, label) ->
                    FilterChip(
                        selected = scheduleCron == cron,
                        onClick = { scheduleCron = cron },
                        label = { Text(label) }
                    )
                }
            }

            Row(
                modifier = Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.SpaceBetween,
                verticalAlignment = Alignment.CenterVertically
            ) {
                Text("仅在 Wi-Fi 下执行", style = MaterialTheme.typography.bodyMedium)
                Switch(checked = wifiOnly, onCheckedChange = { wifiOnly = it })
            }

            if (errorMsg != null) {
                Text(errorMsg.orEmpty(), style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.error)
            }

            Spacer(modifier = Modifier.height(4.dp))
            Button(
                onClick = {
                    val minBytes = (minMbText.toLongOrNull() ?: 0L).coerceAtLeast(0L) * 1024L * 1024L
                    val maxBytes = (maxMbText.toLongOrNull() ?: 0L).coerceAtLeast(0L) * 1024L * 1024L
                    val minAge = minAgeText.toLongOrNull() ?: 60L
                    val err = validateAutoRuleInput(
                        name = name,
                        sourceKind = sourceKind,
                        localSourceDir = localSourceDir,
                        cloudSourceAccountId = cloudSourceDriveId,
                        cloudSourceDir = cloudSourceDir,
                        targetAccountId = targetDriveId,
                        targetDir = targetDir,
                        action = action,
                        minBytes = minBytes,
                        maxBytes = maxBytes,
                        minAgeSec = minAge
                    )
                    if (err != null) {
                        errorMsg = err
                        return@Button
                    }
                    scope.launch {
                        isSaving = true
                        errorMsg = null
                        val req = AutoRuleUpsertRequest(
                            name = name.trim(),
                            sourceKind = sourceKind,
                            sourceAccountId = if (sourceKind == "cloud") cloudSourceDriveId else "",
                            sourceDir = if (sourceKind == "local") localSourceDir.trim() else cloudSourceDir.trim(),
                            targetAccountId = targetDriveId,
                            targetDir = targetDir.trim(),
                            action = action,
                            matchExts = parseMatchExtensions(extText),
                            matchRegex = regexText.trim(),
                            minBytes = minBytes,
                            maxBytes = maxBytes,
                            minAgeSec = minAge,
                            scheduleCron = scheduleCron.trim().ifBlank { "*/30 * * * *" },
                            wifiOnly = wifiOnly,
                            enabled = initial?.enabled ?: true
                        )
                        runCatching {
                            if (initial == null) apiClient.createAutoRule(req)
                            else apiClient.patchAutoRule(initial.id, req)
                        }.onSuccess {
                            onSaved()
                        }.onFailure { t ->
                            if (t is RockPanApiException && t.isVaultLocked) onVaultLocked()
                            else errorMsg = t.message ?: "保存规则失败"
                        }
                        isSaving = false
                    }
                },
                enabled = !isSaving,
                modifier = Modifier.fillMaxWidth()
            ) {
                if (isSaving) CircularProgressIndicator(modifier = Modifier.size(16.dp), strokeWidth = 2.dp)
                else Text(if (initial == null) "创建规则" else "保存修改")
            }
        }
    }

    when (pickerTarget) {
        "local_src" -> LocalFolderPickerSheet(
            title = "选择本机源文件夹",
            initialPath = localSourceDir,
            onConfirm = { picked ->
                localSourceDir = picked
                pickerTarget = null
            },
            onDismiss = { pickerTarget = null }
        )
        "cloud_src" -> FolderPickerSheet(
            apiClient = apiClient,
            drives = drives,
            title = "选择云端源文件夹",
            confirmLabel = "选定源目录",
            initialDriveId = cloudSourceDriveId.ifBlank { drives.firstOrNull()?.id },
            initialPath = "/",
            isSubmitting = false,
            includeReadOnly = true,
            onConfirm = { dId, relDir ->
                scope.launch {
                    runCatching { resolveCloudVfsPath(apiClient, dId, relDir) }
                        .onSuccess { vfsPath ->
                            cloudSourceDriveId = dId
                            cloudSourceDir = vfsPath
                            pickerTarget = null
                        }
                        .onFailure { errorMsg = it.message ?: "解析云端路径失败" }
                }
            },
            onDismiss = { pickerTarget = null }
        )
        "cloud_dst" -> FolderPickerSheet(
            apiClient = apiClient,
            drives = drives,
            title = "选择目标云端文件夹",
            confirmLabel = "选定目标目录",
            initialDriveId = targetDriveId.ifBlank { writableDrives.firstOrNull()?.id },
            initialPath = "/",
            isSubmitting = false,
            includeReadOnly = false,
            onConfirm = { dId, relDir ->
                scope.launch {
                    runCatching { resolveCloudVfsPath(apiClient, dId, relDir) }
                        .onSuccess { vfsPath ->
                            targetDriveId = dId
                            targetDir = vfsPath
                            pickerTarget = null
                        }
                        .onFailure { errorMsg = it.message ?: "解析目标路径失败" }
                }
            },
            onDismiss = { pickerTarget = null }
        )
    }
}

@Composable
private fun SmallTag(text: String) {
    Surface(
        shape = RoundedCornerShape(6.dp),
        color = MaterialTheme.colorScheme.surfaceVariant
    ) {
        Text(
            text = text,
            style = MaterialTheme.typography.labelSmall,
            color = MaterialTheme.colorScheme.onSurfaceVariant,
            modifier = Modifier.padding(horizontal = 6.dp, vertical = 2.dp)
        )
    }
}
