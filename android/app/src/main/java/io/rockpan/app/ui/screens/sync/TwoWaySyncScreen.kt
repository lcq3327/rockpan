package io.rockpan.app.ui.screens.sync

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
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.outlined.ArrowBack
import androidx.compose.material.icons.outlined.Add
import androidx.compose.material.icons.outlined.DeleteOutline
import androidx.compose.material.icons.outlined.Edit
import androidx.compose.material.icons.outlined.PlayArrow
import androidx.compose.material.icons.outlined.Preview
import androidx.compose.material.icons.outlined.Refresh
import androidx.compose.material.icons.outlined.Sync
import androidx.compose.material.icons.outlined.WarningAmber
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.Card
import androidx.compose.material3.CardDefaults
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.FilledTonalButton
import androidx.compose.material3.FilterChip
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.ModalBottomSheet
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Surface
import androidx.compose.material3.Switch
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.pulltorefresh.PullToRefreshBox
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
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import io.rockpan.app.data.api.RockPanApiClient
import io.rockpan.app.data.api.RockPanApiException
import io.rockpan.app.data.model.DriveEntityDto
import io.rockpan.app.data.model.SyncConflictDto
import io.rockpan.app.data.model.SyncPairDto
import io.rockpan.app.data.model.SyncPairUpsertRequest
import io.rockpan.app.data.model.SyncRunReportDto
import io.rockpan.app.ui.components.RockPanEmptyView
import io.rockpan.app.ui.components.RockPanErrorView
import io.rockpan.app.ui.components.RockPanLoadingView
import io.rockpan.app.ui.screens.files.FolderPickerSheet
import io.rockpan.app.ui.theme.TabularNumberStyle
import io.rockpan.app.utils.formatRelativeTime
import kotlinx.coroutines.launch

/**
 * 受控三方双向同步中心（A3-02）：
 * 规则 CRUD、Dry-Run 试运行预览、实盘同步执行报告、以及逐条冲突裁决（保留双方 / 本地为准 / 云端为准）。
 */
@OptIn(ExperimentalMaterial3Api::class, ExperimentalLayoutApi::class)
@Composable
fun TwoWaySyncScreen(
    drives: List<DriveEntityDto>,
    apiClient: RockPanApiClient,
    onBack: () -> Unit,
    onVaultLocked: () -> Unit,
    onDataMutated: () -> Unit,
    onFeedback: (String) -> Unit,
    showBackButton: Boolean = true,
    modifier: Modifier = Modifier
) {
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    val hasAllFiles = remember { hasLocalStorageAllFilesAccess(context) }

    var pairs by remember { mutableStateOf<List<SyncPairDto>>(emptyList()) }
    var isLoading by remember { mutableStateOf(false) }
    var isRefreshing by remember { mutableStateOf(false) }
    var errorMessage by remember { mutableStateOf<String?>(null) }
    var runningPairId by remember { mutableStateOf<String?>(null) }

    var editingPair by remember { mutableStateOf<SyncPairDto?>(null) }
    var showCreateEditor by remember { mutableStateOf(false) }
    var activeReport by remember { mutableStateOf<SyncRunReportDto?>(null) }
    var conflictsPair by remember { mutableStateOf<SyncPairDto?>(null) }
    var pendingDeletePair by remember { mutableStateOf<SyncPairDto?>(null) }

    fun loadPairs(refresh: Boolean = false) {
        scope.launch {
            if (refresh) isRefreshing = true else isLoading = true
            errorMessage = null
            try {
                pairs = apiClient.listSyncPairs().pairs
            } catch (err: RockPanApiException) {
                if (err.isVaultLocked) {
                    onVaultLocked()
                    return@launch
                }
                errorMessage = err.message
            } catch (err: Exception) {
                errorMessage = err.message ?: "读取双向同步规则失败"
            } finally {
                isLoading = false
                isRefreshing = false
            }
        }
    }

    LaunchedEffect(Unit) {
        loadPairs(refresh = false)
    }

    Column(modifier = modifier.fillMaxSize()) {
        Row(
            modifier = Modifier
                .fillMaxWidth()
                .padding(horizontal = 8.dp, vertical = 6.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.SpaceBetween
        ) {
            Row(verticalAlignment = Alignment.CenterVertically) {
                if (showBackButton) {
                    IconButton(onClick = onBack) {
                        Icon(Icons.AutoMirrored.Outlined.ArrowBack, contentDescription = "返回")
                    }
                } else {
                    Spacer(modifier = Modifier.width(8.dp))
                }
                Text("受控双向同步", style = MaterialTheme.typography.titleLarge)
            }
            Row {
                IconButton(onClick = { loadPairs(refresh = true) }) {
                    Icon(Icons.Outlined.Refresh, contentDescription = "刷新")
                }
                FilledTonalButton(onClick = { showCreateEditor = true }) {
                    Icon(Icons.Outlined.Add, contentDescription = null, modifier = Modifier.size(18.dp))
                    Spacer(modifier = Modifier.width(4.dp))
                    Text("新建规则")
                }
                Spacer(modifier = Modifier.width(6.dp))
            }
        }

        if (!hasAllFiles) {
            Surface(
                shape = RoundedCornerShape(12.dp),
                color = MaterialTheme.colorScheme.tertiaryContainer,
                modifier = Modifier
                    .fillMaxWidth()
                    .padding(horizontal = 16.dp, vertical = 4.dp)
            ) {
                Row(
                    modifier = Modifier.padding(horizontal = 12.dp, vertical = 8.dp),
                    verticalAlignment = Alignment.CenterVertically
                ) {
                    Text(
                        text = "双向同步需要本机所有文件访问权限才能读写同步目录。",
                        style = MaterialTheme.typography.bodySmall,
                        color = MaterialTheme.colorScheme.onTertiaryContainer,
                        modifier = Modifier.weight(1f)
                    )
                    TextButton(onClick = { openLocalAllFilesSettings(context) }) { Text("去授权") }
                }
            }
        }

        PullToRefreshBox(
            isRefreshing = isRefreshing,
            onRefresh = { loadPairs(refresh = true) },
            modifier = Modifier.weight(1f)
        ) {
            when {
                isLoading && pairs.isEmpty() -> RockPanLoadingView(message = "正在读取同步规则...")
                errorMessage != null && pairs.isEmpty() -> RockPanErrorView(
                    title = "读取同步规则失败",
                    message = errorMessage.orEmpty(),
                    onRetry = { loadPairs(refresh = false) }
                )

                pairs.isEmpty() -> RockPanEmptyView(
                    title = "暂无双向同步规则",
                    subtitle = "创建规则后可先执行试运行预览变更，再开启定时双向同步",
                    icon = Icons.Outlined.Sync
                )

                else -> {
                    LazyColumn(
                        contentPadding = PaddingValues(horizontal = 16.dp, vertical = 8.dp),
                        verticalArrangement = Arrangement.spacedBy(10.dp),
                        modifier = Modifier.fillMaxSize()
                    ) {
                        items(pairs, key = { it.id }) { pair ->
                            val isBusy = runningPairId == pair.id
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
                                        Text(
                                            text = pair.name,
                                            style = MaterialTheme.typography.titleMedium,
                                            maxLines = 1,
                                            overflow = TextOverflow.Ellipsis,
                                            modifier = Modifier.weight(1f)
                                        )
                                        Switch(
                                            checked = pair.enabled,
                                            onCheckedChange = { enabled ->
                                                scope.launch {
                                                    try {
                                                        apiClient.patchSyncPair(pair.id, SyncPairUpsertRequest(enabled = enabled))
                                                        loadPairs(refresh = true)
                                                        onDataMutated()
                                                    } catch (err: RockPanApiException) {
                                                        if (err.isVaultLocked) {
                                                            onVaultLocked(); return@launch
                                                        }
                                                        onFeedback(err.message)
                                                    } catch (err: Exception) {
                                                        onFeedback(err.message ?: "更新规则开关失败")
                                                    }
                                                }
                                            }
                                        )
                                    }

                                    Text(
                                        text = "${pair.localDir}  ↔  ${pair.remoteDir}",
                                        style = MaterialTheme.typography.bodySmall,
                                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                                        maxLines = 2,
                                        overflow = TextOverflow.Ellipsis
                                    )

                                    FlowRow(
                                        horizontalArrangement = Arrangement.spacedBy(6.dp),
                                        verticalArrangement = Arrangement.spacedBy(4.dp)
                                    ) {
                                        SyncTag(syncConflictPolicyLabel(pair.conflictPolicy))
                                        SyncTag(syncDeletePolicyLabel(pair.deletePolicy))
                                        if (pair.scheduleCron.isNotBlank()) SyncTag("定时 ${pair.scheduleCron}")
                                        if (pair.wifiOnly) SyncTag("仅 Wi-Fi")
                                    }

                                    if (pair.lastRunAt > 0L || pair.lastSummary.isNotBlank()) {
                                        Text(
                                            text = buildString {
                                                val rel = formatRelativeTime(pair.lastRunAt)
                                                if (rel.isNotBlank()) append("上次执行：$rel")
                                                if (pair.lastSummary.isNotBlank()) {
                                                    if (isNotEmpty()) append(" · ")
                                                    append(pair.lastSummary)
                                                }
                                            },
                                            style = MaterialTheme.typography.labelSmall.merge(TabularNumberStyle),
                                            color = if (pair.lastStatus.equals("error", true)) {
                                                MaterialTheme.colorScheme.error
                                            } else {
                                                MaterialTheme.colorScheme.onSurfaceVariant
                                            },
                                            maxLines = 2,
                                            overflow = TextOverflow.Ellipsis
                                        )
                                    }

                                    FlowRow(
                                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                                        verticalArrangement = Arrangement.spacedBy(6.dp)
                                    ) {
                                        OutlinedButton(
                                            enabled = runningPairId == null,
                                            onClick = {
                                                scope.launch {
                                                    runningPairId = pair.id
                                                    try {
                                                        activeReport = apiClient.dryRunSyncPair(pair.id)
                                                    } catch (err: RockPanApiException) {
                                                        if (err.isVaultLocked) {
                                                            onVaultLocked(); return@launch
                                                        }
                                                        onFeedback(err.message)
                                                    } catch (err: Exception) {
                                                        onFeedback(err.message ?: "试运行失败")
                                                    } finally {
                                                        runningPairId = null
                                                    }
                                                }
                                            }
                                        ) {
                                            if (isBusy) {
                                                CircularProgressIndicator(strokeWidth = 2.dp, modifier = Modifier.size(14.dp))
                                            } else {
                                                Icon(Icons.Outlined.Preview, contentDescription = null, modifier = Modifier.size(16.dp))
                                            }
                                            Spacer(modifier = Modifier.width(4.dp))
                                            Text("试运行")
                                        }
                                        Button(
                                            enabled = runningPairId == null,
                                            onClick = {
                                                scope.launch {
                                                    runningPairId = pair.id
                                                    try {
                                                        val rep = apiClient.runSyncPair(pair.id)
                                                        activeReport = rep
                                                        loadPairs(refresh = true)
                                                        onDataMutated()
                                                    } catch (err: RockPanApiException) {
                                                        if (err.isVaultLocked) {
                                                            onVaultLocked(); return@launch
                                                        }
                                                        onFeedback(err.message)
                                                    } catch (err: Exception) {
                                                        onFeedback(err.message ?: "执行同步失败")
                                                    } finally {
                                                        runningPairId = null
                                                    }
                                                }
                                            }
                                        ) {
                                            Icon(Icons.Outlined.PlayArrow, contentDescription = null, modifier = Modifier.size(16.dp))
                                            Spacer(modifier = Modifier.width(4.dp))
                                            Text("立即同步")
                                        }
                                        TextButton(onClick = { conflictsPair = pair }) {
                                            Icon(Icons.Outlined.WarningAmber, contentDescription = null, modifier = Modifier.size(16.dp))
                                            Spacer(modifier = Modifier.width(4.dp))
                                            Text("冲突")
                                        }
                                        TextButton(onClick = { editingPair = pair }) {
                                            Icon(Icons.Outlined.Edit, contentDescription = null, modifier = Modifier.size(16.dp))
                                            Spacer(modifier = Modifier.width(4.dp))
                                            Text("编辑")
                                        }
                                        TextButton(
                                            colors = ButtonDefaults.textButtonColors(contentColor = MaterialTheme.colorScheme.error),
                                            onClick = { pendingDeletePair = pair }
                                        ) {
                                            Icon(Icons.Outlined.DeleteOutline, contentDescription = null, modifier = Modifier.size(16.dp))
                                            Spacer(modifier = Modifier.width(4.dp))
                                            Text("删除")
                                        }
                                    }
                                }
                            }
                        }
                        item { Spacer(modifier = Modifier.height(12.dp)) }
                    }
                }
            }
        }
    }

    if (showCreateEditor || editingPair != null) {
        SyncPairEditorSheet(
            initial = editingPair,
            drives = drives,
            apiClient = apiClient,
            onVaultLocked = onVaultLocked,
            onSaved = {
                showCreateEditor = false
                editingPair = null
                loadPairs(refresh = true)
                onDataMutated()
                onFeedback("双向同步规则已保存")
            },
            onDismiss = {
                showCreateEditor = false
                editingPair = null
            }
        )
    }

    val report = activeReport
    if (report != null) {
        SyncReportSheet(report = report, onDismiss = { activeReport = null })
    }

    val cPair = conflictsPair
    if (cPair != null) {
        SyncConflictsSheet(
            pair = cPair,
            apiClient = apiClient,
            onVaultLocked = onVaultLocked,
            onFeedback = onFeedback,
            onDismiss = { conflictsPair = null }
        )
    }

    val delPair = pendingDeletePair
    if (delPair != null) {
        AlertDialog(
            onDismissRequest = { pendingDeletePair = null },
            title = { Text("删除同步规则") },
            text = { Text("确定删除双向同步规则「${delPair.name}」吗？（不会删除已同步的文件内容）") },
            confirmButton = {
                TextButton(
                    colors = ButtonDefaults.textButtonColors(contentColor = MaterialTheme.colorScheme.error),
                    onClick = {
                        pendingDeletePair = null
                        scope.launch {
                            try {
                                apiClient.deleteSyncPair(delPair.id)
                                loadPairs(refresh = true)
                                onDataMutated()
                                onFeedback("已删除同步规则")
                            } catch (err: RockPanApiException) {
                                if (err.isVaultLocked) {
                                    onVaultLocked(); return@launch
                                }
                                onFeedback(err.message)
                            } catch (err: Exception) {
                                onFeedback(err.message ?: "删除失败")
                            }
                        }
                    }
                ) {
                    Text("删除规则")
                }
            },
            dismissButton = {
                Button(onClick = { pendingDeletePair = null }) { Text("取消") }
            }
        )
    }
}

@OptIn(ExperimentalMaterial3Api::class, ExperimentalLayoutApi::class)
@Composable
private fun SyncPairEditorSheet(
    initial: SyncPairDto?,
    drives: List<DriveEntityDto>,
    apiClient: RockPanApiClient,
    onVaultLocked: () -> Unit,
    onSaved: () -> Unit,
    onDismiss: () -> Unit
) {
    val scope = rememberCoroutineScope()
    val sheetState = rememberModalBottomSheetState(skipPartiallyExpanded = true)
    val eligible = remember(drives) { eligibleSyncCloudDrives(drives) }

    var name by remember(initial?.id) { mutableStateOf(initial?.name.orEmpty()) }
    var localDir by remember(initial?.id) { mutableStateOf(initial?.localDir.orEmpty()) }
    var accountId by remember(initial?.id, eligible) {
        mutableStateOf(initial?.accountId?.takeIf { it.isNotBlank() } ?: eligible.firstOrNull()?.id.orEmpty())
    }
    var remoteRelDir by remember(initial?.id) { mutableStateOf(if (initial != null) "" else "/") }
    var remoteFullOverride by remember(initial?.id) { mutableStateOf(initial?.remoteDir.orEmpty()) }
    var conflictPolicy by remember(initial?.id) { mutableStateOf(initial?.conflictPolicy?.ifBlank { "keep_both" } ?: "keep_both") }
    var deletePolicy by remember(initial?.id) { mutableStateOf(initial?.deletePolicy?.ifBlank { "trash_only" } ?: "trash_only") }
    var scheduleCron by remember(initial?.id) { mutableStateOf(initial?.scheduleCron ?: "*/15 * * * *") }
    var ignoreRules by remember(initial?.id) { mutableStateOf(initial?.ignoreRules.orEmpty()) }
    var wifiOnly by remember(initial?.id) { mutableStateOf(initial?.wifiOnly ?: true) }
    var enabled by remember(initial?.id) { mutableStateOf(initial?.enabled ?: true) }

    var showLocalPicker by remember { mutableStateOf(false) }
    var showCloudPicker by remember { mutableStateOf(false) }
    var isSaving by remember { mutableStateOf(false) }
    var formError by remember { mutableStateOf<String?>(null) }

    val displayRemote = if (remoteFullOverride.isNotBlank()) remoteFullOverride else remoteRelDir

    ModalBottomSheet(onDismissRequest = onDismiss, sheetState = sheetState) {
        Column(
            modifier = Modifier
                .fillMaxWidth()
                .verticalScroll(rememberScrollState())
                .padding(horizontal = 20.dp)
                .padding(bottom = 28.dp),
            verticalArrangement = Arrangement.spacedBy(10.dp)
        ) {
            Text(if (initial == null) "新建双向同步规则" else "编辑双向同步规则", style = MaterialTheme.typography.titleLarge)

            OutlinedTextField(
                value = name,
                onValueChange = { name = it; formError = null },
                label = { Text("规则名称") },
                singleLine = true,
                modifier = Modifier.fillMaxWidth()
            )

            OutlinedButton(onClick = { showLocalPicker = true }, modifier = Modifier.fillMaxWidth()) {
                Text(localDir.ifBlank { "选择本地同步目录" }, maxLines = 1, overflow = TextOverflow.Ellipsis)
            }
            OutlinedButton(
                enabled = eligible.isNotEmpty(),
                onClick = { showCloudPicker = true },
                modifier = Modifier.fillMaxWidth()
            ) {
                Text(
                    if (eligible.isEmpty()) "无可用明文可写网盘"
                    else "云端目录：${displayRemote.ifBlank { "点击选择" }}",
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis
                )
            }

            Text("冲突处理策略", style = MaterialTheme.typography.labelLarge)
            FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                listOf("keep_both", "local_wins", "remote_wins").forEach { key ->
                    FilterChip(
                        selected = conflictPolicy == key,
                        onClick = { conflictPolicy = key },
                        label = { Text(syncConflictPolicyLabel(key)) }
                    )
                }
            }

            Text("删除传播策略", style = MaterialTheme.typography.labelLarge)
            FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                listOf("trash_only", "never_delete", "propagate_delete").forEach { key ->
                    FilterChip(
                        selected = deletePolicy == key,
                        onClick = { deletePolicy = key },
                        label = { Text(syncDeletePolicyLabel(key)) }
                    )
                }
            }

            Text("定时同步周期", style = MaterialTheme.typography.labelLarge)
            FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                CRON_PRESETS.filter { it.first.isNotBlank() }.forEach { (expr, label) ->
                    FilterChip(
                        selected = scheduleCron.trim() == expr,
                        onClick = { scheduleCron = expr },
                        label = { Text(label) }
                    )
                }
            }
            OutlinedTextField(
                value = scheduleCron,
                onValueChange = { scheduleCron = it },
                label = { Text("Cron 表达式（默认每 15 分钟）") },
                singleLine = true,
                modifier = Modifier.fillMaxWidth()
            )

            Row(
                modifier = Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.SpaceBetween
            ) {
                Text("忽略规则（类似 .gitignore）", style = MaterialTheme.typography.labelLarge)
                TextButton(onClick = { ignoreRules = DEFAULT_IGNORE_RULES_PRESET }) { Text("填入常用忽略") }
            }
            OutlinedTextField(
                value = ignoreRules,
                onValueChange = { ignoreRules = it },
                minLines = 2,
                maxLines = 4,
                placeholder = { Text(".git/\nnode_modules/\n*.tmp") },
                modifier = Modifier.fillMaxWidth()
            )

            Row(
                modifier = Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.SpaceBetween
            ) {
                Text("仅 Wi-Fi 网络下执行", style = MaterialTheme.typography.bodyMedium)
                Switch(checked = wifiOnly, onCheckedChange = { wifiOnly = it })
            }
            Row(
                modifier = Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.SpaceBetween
            ) {
                Text("启用此同步规则", style = MaterialTheme.typography.bodyMedium)
                Switch(checked = enabled, onCheckedChange = { enabled = it })
            }

            if (!formError.isNullOrBlank()) {
                Text(formError.orEmpty(), color = MaterialTheme.colorScheme.error, style = MaterialTheme.typography.bodySmall)
            }

            Row(horizontalArrangement = Arrangement.spacedBy(10.dp)) {
                OutlinedButton(onClick = onDismiss, modifier = Modifier.weight(1f)) { Text("取消") }
                Button(
                    enabled = !isSaving,
                    onClick = {
                        val validErr = validateSyncPairInput(name, localDir, accountId, displayRemote)
                        if (validErr != null) {
                            formError = validErr
                            return@Button
                        }
                        scope.launch {
                            isSaving = true
                            formError = null
                            try {
                                val resolvedRemote = if (remoteFullOverride.isNotBlank()) {
                                    remoteFullOverride
                                } else {
                                    resolveCloudVfsPath(apiClient, accountId, remoteRelDir)
                                }
                                val req = SyncPairUpsertRequest(
                                    name = name.trim(),
                                    localDir = localDir.trim(),
                                    accountId = accountId,
                                    remoteDir = resolvedRemote,
                                    conflictPolicy = conflictPolicy,
                                    deletePolicy = deletePolicy,
                                    ignoreRules = ignoreRules,
                                    scheduleCron = scheduleCron.trim(),
                                    wifiOnly = wifiOnly,
                                    enabled = enabled
                                )
                                if (initial == null) {
                                    apiClient.createSyncPair(req)
                                } else {
                                    apiClient.patchSyncPair(initial.id, req)
                                }
                                onSaved()
                            } catch (err: RockPanApiException) {
                                if (err.isVaultLocked) {
                                    onVaultLocked(); return@launch
                                }
                                formError = err.message
                            } catch (err: Exception) {
                                formError = err.message ?: "保存同步规则失败"
                            } finally {
                                isSaving = false
                            }
                        }
                    },
                    modifier = Modifier.weight(1f)
                ) {
                    if (isSaving) {
                        CircularProgressIndicator(color = MaterialTheme.colorScheme.onPrimary, strokeWidth = 2.dp, modifier = Modifier.size(16.dp))
                        Spacer(modifier = Modifier.width(6.dp))
                    }
                    Text("保存规则")
                }
            }
        }
    }

    if (showLocalPicker) {
        LocalFolderPickerSheet(
            title = "选择本地同步目录",
            initialPath = localDir,
            onConfirm = {
                localDir = it
                showLocalPicker = false
            },
            onDismiss = { showLocalPicker = false }
        )
    }

    if (showCloudPicker) {
        FolderPickerSheet(
            apiClient = apiClient,
            drives = eligible,
            title = "选择云端同步目录（明文可写）",
            confirmLabel = "选定云端目录",
            initialDriveId = accountId.ifBlank { null },
            initialPath = remoteRelDir.ifBlank { "/" },
            isSubmitting = false,
            includeReadOnly = false,
            onConfirm = { dId, rel ->
                accountId = dId
                remoteRelDir = rel
                remoteFullOverride = ""
                showCloudPicker = false
            },
            onDismiss = { showCloudPicker = false }
        )
    }
}

@OptIn(ExperimentalMaterial3Api::class, ExperimentalLayoutApi::class)
@Composable
private fun SyncReportSheet(
    report: SyncRunReportDto,
    onDismiss: () -> Unit
) {
    ModalBottomSheet(onDismissRequest = onDismiss) {
        Column(
            modifier = Modifier
                .fillMaxWidth()
                .padding(horizontal = 20.dp)
                .padding(bottom = 28.dp),
            verticalArrangement = Arrangement.spacedBy(10.dp)
        ) {
            Text(
                if (report.dryRun) "试运行计划预览" else "双向同步执行报告",
                style = MaterialTheme.typography.titleLarge
            )
            FlowRow(
                horizontalArrangement = Arrangement.spacedBy(8.dp),
                verticalArrangement = Arrangement.spacedBy(6.dp)
            ) {
                SyncTag("上传 ${report.pushed}")
                SyncTag("下载 ${report.pulled}")
                SyncTag("回收站 ${report.trashed}")
                SyncTag("删除 ${report.deleted}")
                SyncTag("冲突 ${report.conflicts}")
                SyncTag("跳过 ${report.skipped}")
            }
            if (report.skippedNetwork) {
                Text(
                    "当前网络不符合仅 Wi-Fi 策略，已安全跳过本次同步。",
                    style = MaterialTheme.typography.bodySmall,
                    color = MaterialTheme.colorScheme.tertiary
                )
            }
            if (report.summary.isNotBlank()) {
                Text(report.summary, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
            }
            HorizontalDivider()
            if (report.actions.isEmpty()) {
                Text("两侧目录状态一致，无需执行任何操作。", style = MaterialTheme.typography.bodySmall)
            } else {
                LazyColumn(
                    modifier = Modifier
                        .fillMaxWidth()
                        .heightIn(max = 320.dp),
                    verticalArrangement = Arrangement.spacedBy(6.dp)
                ) {
                    items(report.actions, key = { "${it.action}_${it.relPath}" }) { act ->
                        Row(
                            modifier = Modifier.fillMaxWidth(),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(8.dp)
                        ) {
                            SyncTag(syncActionLabel(act.action))
                            Column(modifier = Modifier.weight(1f)) {
                                Text(act.relPath, style = MaterialTheme.typography.bodySmall, maxLines = 1, overflow = TextOverflow.Ellipsis)
                                if (act.reason.isNotBlank()) {
                                    Text(act.reason, style = MaterialTheme.typography.labelSmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
                                }
                            }
                        }
                    }
                }
            }
            OutlinedButton(onClick = onDismiss, modifier = Modifier.fillMaxWidth()) { Text("关闭") }
        }
    }
}

@OptIn(ExperimentalMaterial3Api::class, ExperimentalLayoutApi::class)
@Composable
private fun SyncConflictsSheet(
    pair: SyncPairDto,
    apiClient: RockPanApiClient,
    onVaultLocked: () -> Unit,
    onFeedback: (String) -> Unit,
    onDismiss: () -> Unit
) {
    val scope = rememberCoroutineScope()
    var conflicts by remember { mutableStateOf<List<SyncConflictDto>>(emptyList()) }
    var includeResolved by remember { mutableStateOf(false) }
    var isLoading by remember { mutableStateOf(true) }
    var busyId by remember { mutableStateOf<String?>(null) }

    fun load() {
        scope.launch {
            isLoading = true
            try {
                conflicts = apiClient.listSyncConflicts(pair.id, includeResolved).conflicts
            } catch (err: RockPanApiException) {
                if (err.isVaultLocked) {
                    onVaultLocked(); onDismiss(); return@launch
                }
                onFeedback(err.message)
            } catch (err: Exception) {
                onFeedback(err.message ?: "读取冲突列表失败")
            } finally {
                isLoading = false
            }
        }
    }

    LaunchedEffect(pair.id, includeResolved) { load() }

    ModalBottomSheet(onDismissRequest = onDismiss) {
        Column(
            modifier = Modifier
                .fillMaxWidth()
                .padding(horizontal = 20.dp)
                .padding(bottom = 28.dp),
            verticalArrangement = Arrangement.spacedBy(10.dp)
        ) {
            Row(
                modifier = Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.SpaceBetween
            ) {
                Text("同步冲突 · ${pair.name}", style = MaterialTheme.typography.titleMedium, maxLines = 1, overflow = TextOverflow.Ellipsis, modifier = Modifier.weight(1f))
                FilterChip(
                    selected = includeResolved,
                    onClick = { includeResolved = !includeResolved },
                    label = { Text("显示已解决") }
                )
            }
            when {
                isLoading -> RockPanLoadingView(message = "正在读取冲突记录...")
                conflicts.isEmpty() -> Text("当前没有待处理的同步冲突。", style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
                else -> LazyColumn(
                    modifier = Modifier
                        .fillMaxWidth()
                        .heightIn(max = 360.dp),
                    verticalArrangement = Arrangement.spacedBy(8.dp)
                ) {
                    items(conflicts, key = { it.id }) { c ->
                        Card(
                            shape = RoundedCornerShape(14.dp),
                            colors = CardDefaults.cardColors(containerColor = MaterialTheme.colorScheme.surfaceContainerLow)
                        ) {
                            Column(modifier = Modifier.padding(12.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
                                Text(c.relPath, style = MaterialTheme.typography.titleSmall, maxLines = 2, overflow = TextOverflow.Ellipsis)
                                FlowRow(horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                                    SyncTag(syncConflictSideLabel(c.side))
                                    SyncTag(if (c.resolved) "已解决" else "待裁决")
                                }
                                if (c.reason.isNotBlank()) {
                                    Text(c.reason, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
                                }
                                if (!c.resolved) {
                                    FlowRow(horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                                        listOf("keep_both" to "保留双方", "use_local" to "以本地为准", "use_remote" to "以云端为准").forEach { (choice, label) ->
                                            OutlinedButton(
                                                enabled = busyId == null,
                                                onClick = {
                                                    scope.launch {
                                                        busyId = c.id
                                                        try {
                                                            apiClient.resolveSyncConflict(pair.id, c.id, choice)
                                                            onFeedback("已裁决冲突：$label")
                                                            load()
                                                        } catch (err: RockPanApiException) {
                                                            if (err.isVaultLocked) {
                                                                onVaultLocked(); onDismiss(); return@launch
                                                            }
                                                            onFeedback(err.message)
                                                        } catch (err: Exception) {
                                                            onFeedback(err.message ?: "裁决失败")
                                                        } finally {
                                                            busyId = null
                                                        }
                                                    }
                                                }
                                            ) {
                                                Text(label)
                                            }
                                        }
                                    }
                                }
                            }
                        }
                    }
                }
            }
            OutlinedButton(onClick = onDismiss, modifier = Modifier.fillMaxWidth()) { Text("关闭") }
        }
    }
}

@Composable
private fun SyncTag(text: String) {
    Surface(
        shape = RoundedCornerShape(6.dp),
        color = MaterialTheme.colorScheme.surfaceVariant
    ) {
        Text(
            text = text,
            style = MaterialTheme.typography.labelSmall,
            modifier = Modifier.padding(horizontal = 6.dp, vertical = 2.dp)
        )
    }
}
