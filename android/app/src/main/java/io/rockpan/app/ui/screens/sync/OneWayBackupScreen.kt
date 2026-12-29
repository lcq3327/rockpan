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
import androidx.compose.material.icons.outlined.Backup
import androidx.compose.material.icons.outlined.DeleteOutline
import androidx.compose.material.icons.outlined.Edit
import androidx.compose.material.icons.outlined.Info
import androidx.compose.material.icons.outlined.PlayArrow
import androidx.compose.material.icons.outlined.Refresh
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
import androidx.compose.material3.SegmentedButton
import androidx.compose.material3.SegmentedButtonDefaults
import androidx.compose.material3.SingleChoiceSegmentedButtonRow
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
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import io.rockpan.app.data.api.RockPanApiClient
import io.rockpan.app.data.api.RockPanApiException
import io.rockpan.app.data.model.BackupFailureItemDto
import io.rockpan.app.data.model.BackupIgnorePreviewDto
import io.rockpan.app.data.model.BackupIgnorePreviewRequest
import io.rockpan.app.data.model.BackupJobDto
import io.rockpan.app.data.model.BackupJobStateResponseDto
import io.rockpan.app.data.model.BackupRunReportDto
import io.rockpan.app.data.model.DriveEntityDto
import io.rockpan.app.data.model.SaveBackupJobRequest
import io.rockpan.app.ui.components.RockPanEmptyView
import io.rockpan.app.ui.components.RockPanErrorView
import io.rockpan.app.ui.components.RockPanLoadingView
import io.rockpan.app.ui.screens.files.FolderPickerSheet
import io.rockpan.app.ui.theme.TabularNumberStyle
import io.rockpan.app.utils.formatRelativeTime
import kotlinx.coroutines.async
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.launch

/**
 * 单向增量备份中心（A3-03）：
 * 支持本机→云盘与云盘→云盘增量备份、忽略规则干跑预览、镜像删除二次输入确认、定时 Cron 与失败明细。
 */
@OptIn(ExperimentalMaterial3Api::class, ExperimentalLayoutApi::class)
@Composable
fun OneWayBackupScreen(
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
    var jobs by remember { mutableStateOf<List<BackupJobDto>>(emptyList()) }
    var isLoading by remember { mutableStateOf(false) }
    var isRefreshing by remember { mutableStateOf(false) }
    var errorMessage by remember { mutableStateOf<String?>(null) }
    var runningJobId by remember { mutableStateOf<String?>(null) }

    var showCreateEditor by remember { mutableStateOf(false) }
    var editingJob by remember { mutableStateOf<BackupJobDto?>(null) }
    var detailJob by remember { mutableStateOf<BackupJobDto?>(null) }
    var activeReport by remember { mutableStateOf<BackupRunReportDto?>(null) }
    var pendingDeleteJob by remember { mutableStateOf<BackupJobDto?>(null) }

    fun loadJobs(refresh: Boolean = false) {
        scope.launch {
            if (refresh) isRefreshing = true else isLoading = true
            errorMessage = null
            try {
                jobs = apiClient.listBackupJobs().jobs
            } catch (err: RockPanApiException) {
                if (err.isVaultLocked) {
                    onVaultLocked(); return@launch
                }
                errorMessage = err.message
            } catch (err: Exception) {
                errorMessage = err.message ?: "读取备份规则失败"
            } finally {
                isLoading = false
                isRefreshing = false
            }
        }
    }

    LaunchedEffect(Unit) { loadJobs(refresh = false) }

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
                Text("单向增量备份", style = MaterialTheme.typography.titleLarge)
            }
            Row {
                IconButton(onClick = { loadJobs(refresh = true) }) {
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

        PullToRefreshBox(
            isRefreshing = isRefreshing,
            onRefresh = { loadJobs(refresh = true) },
            modifier = Modifier.weight(1f)
        ) {
            when {
                isLoading && jobs.isEmpty() -> RockPanLoadingView(message = "正在读取备份任务...")
                errorMessage != null && jobs.isEmpty() -> RockPanErrorView(
                    title = "读取备份规则失败",
                    message = errorMessage.orEmpty(),
                    onRetry = { loadJobs(refresh = false) }
                )

                jobs.isEmpty() -> RockPanEmptyView(
                    title = "暂无单向备份规则",
                    subtitle = "支持本机文件夹 → 云盘，或云盘 → 云盘零下载增量备份",
                    icon = Icons.Outlined.Backup
                )

                else -> {
                    LazyColumn(
                        contentPadding = PaddingValues(horizontal = 16.dp, vertical = 8.dp),
                        verticalArrangement = Arrangement.spacedBy(10.dp),
                        modifier = Modifier.fillMaxSize()
                    ) {
                        items(jobs, key = { it.id }) { job ->
                            val isBusy = runningJobId == job.id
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
                                            text = job.label,
                                            style = MaterialTheme.typography.titleMedium,
                                            maxLines = 1,
                                            overflow = TextOverflow.Ellipsis,
                                            modifier = Modifier.weight(1f)
                                        )
                                        Surface(
                                            shape = RoundedCornerShape(6.dp),
                                            color = if (job.enabled) MaterialTheme.colorScheme.tertiaryContainer else MaterialTheme.colorScheme.surfaceVariant
                                        ) {
                                            Text(
                                                text = if (job.enabled) "已启用" else "已停用",
                                                style = MaterialTheme.typography.labelSmall,
                                                modifier = Modifier.padding(horizontal = 6.dp, vertical = 2.dp)
                                            )
                                        }
                                    }

                                    val srcLabel = if (job.sourceKind.equals("cloud", true)) job.sourceVfsDir else job.localDir
                                    Text(
                                        text = "$srcLabel  →  ${job.remoteVfsDir}",
                                        style = MaterialTheme.typography.bodySmall,
                                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                                        maxLines = 2,
                                        overflow = TextOverflow.Ellipsis
                                    )

                                    FlowRow(
                                        horizontalArrangement = Arrangement.spacedBy(6.dp),
                                        verticalArrangement = Arrangement.spacedBy(4.dp)
                                    ) {
                                        BackupTag(backupSourceKindLabel(job.sourceKind))
                                        BackupTag(backupDeletePolicyLabel(job.deletePolicy))
                                        if (job.scheduleCron.isNotBlank()) BackupTag("定时 ${job.scheduleCron}")
                                        if (job.verifyHash) BackupTag("摘要校验")
                                        if (job.wifiOnly) BackupTag("仅 Wi-Fi")
                                    }

                                    if (job.lastRunAt > 0L || job.lastStatus.isNotBlank()) {
                                        Text(
                                            text = buildString {
                                                val rel = formatRelativeTime(job.lastRunAt)
                                                if (rel.isNotBlank()) append("上次备份：$rel")
                                                if (job.lastStatus.isNotBlank()) {
                                                    if (isNotEmpty()) append(" · ")
                                                    append(job.lastStatus)
                                                }
                                            },
                                            style = MaterialTheme.typography.labelSmall.merge(TabularNumberStyle),
                                            color = MaterialTheme.colorScheme.onSurfaceVariant
                                        )
                                    }

                                    FlowRow(
                                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                                        verticalArrangement = Arrangement.spacedBy(6.dp)
                                    ) {
                                        Button(
                                            enabled = runningJobId == null,
                                            onClick = {
                                                scope.launch {
                                                    runningJobId = job.id
                                                    try {
                                                        activeReport = apiClient.runBackupJob(job.id)
                                                        loadJobs(refresh = true)
                                                        onDataMutated()
                                                    } catch (err: RockPanApiException) {
                                                        if (err.isVaultLocked) {
                                                            onVaultLocked(); return@launch
                                                        }
                                                        onFeedback(err.message)
                                                    } catch (err: Exception) {
                                                        onFeedback(err.message ?: "执行备份失败")
                                                    } finally {
                                                        runningJobId = null
                                                    }
                                                }
                                            }
                                        ) {
                                            if (isBusy) {
                                                CircularProgressIndicator(
                                                    color = MaterialTheme.colorScheme.onPrimary,
                                                    strokeWidth = 2.dp,
                                                    modifier = Modifier.size(14.dp)
                                                )
                                            } else {
                                                Icon(Icons.Outlined.PlayArrow, contentDescription = null, modifier = Modifier.size(16.dp))
                                            }
                                            Spacer(modifier = Modifier.width(4.dp))
                                            Text("立即备份")
                                        }
                                        OutlinedButton(onClick = { detailJob = job }) {
                                            Icon(Icons.Outlined.Info, contentDescription = null, modifier = Modifier.size(16.dp))
                                            Spacer(modifier = Modifier.width(4.dp))
                                            Text("状态 / 失败")
                                        }
                                        TextButton(onClick = { editingJob = job }) {
                                            Icon(Icons.Outlined.Edit, contentDescription = null, modifier = Modifier.size(16.dp))
                                            Spacer(modifier = Modifier.width(4.dp))
                                            Text("编辑")
                                        }
                                        TextButton(
                                            colors = ButtonDefaults.textButtonColors(contentColor = MaterialTheme.colorScheme.error),
                                            onClick = { pendingDeleteJob = job }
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

    if (showCreateEditor || editingJob != null) {
        BackupJobEditorSheet(
            initial = editingJob,
            drives = drives,
            apiClient = apiClient,
            onVaultLocked = onVaultLocked,
            onSaved = { report ->
                showCreateEditor = false
                editingJob = null
                loadJobs(refresh = true)
                onDataMutated()
                if (report != null) {
                    activeReport = report
                } else {
                    onFeedback("备份规则已保存")
                }
            },
            onDismiss = {
                showCreateEditor = false
                editingJob = null
            }
        )
    }

    val dJob = detailJob
    if (dJob != null) {
        BackupDetailSheet(
            job = dJob,
            apiClient = apiClient,
            onVaultLocked = onVaultLocked,
            onFeedback = onFeedback,
            onDismiss = { detailJob = null }
        )
    }

    val rep = activeReport
    if (rep != null) {
        AlertDialog(
            onDismissRequest = { activeReport = null },
            title = { Text("备份扫描报告") },
            text = {
                Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                    if (rep.skippedByNetwork) {
                        Text("当前网络不符合仅 Wi-Fi 策略，已跳过本次执行。", color = MaterialTheme.colorScheme.tertiary)
                    }
                    Text("已扫描：${rep.scannedFiles} · 新入队：${rep.enqueuedCount} · 跳过：${rep.skippedCount}", style = MaterialTheme.typography.bodySmall.merge(TabularNumberStyle))
                    Text("忽略规则跳过：${rep.ignoredCount} · 摘要去重跳过：${rep.hashSkippedCount}", style = MaterialTheme.typography.bodySmall.merge(TabularNumberStyle))
                    Text("镜像删除：${rep.deletedCount} · 失败：${rep.failedCount}", style = MaterialTheme.typography.bodySmall.merge(TabularNumberStyle))
                    if (rep.message.isNotBlank()) {
                        Text(rep.message, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
                    }
                }
            },
            confirmButton = {
                Button(onClick = { activeReport = null }) { Text("知道了") }
            }
        )
    }

    val delJob = pendingDeleteJob
    if (delJob != null) {
        AlertDialog(
            onDismissRequest = { pendingDeleteJob = null },
            title = { Text("删除备份规则") },
            text = { Text("确定删除备份规则「${delJob.label}」吗？（不会删除已备份的云端文件）") },
            confirmButton = {
                TextButton(
                    colors = ButtonDefaults.textButtonColors(contentColor = MaterialTheme.colorScheme.error),
                    onClick = {
                        pendingDeleteJob = null
                        scope.launch {
                            try {
                                apiClient.deleteBackupJob(delJob.id)
                                loadJobs(refresh = true)
                                onDataMutated()
                                onFeedback("已删除备份规则")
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
                Button(onClick = { pendingDeleteJob = null }) { Text("取消") }
            }
        )
    }
}

@OptIn(ExperimentalMaterial3Api::class, ExperimentalLayoutApi::class)
@Composable
private fun BackupJobEditorSheet(
    initial: BackupJobDto?,
    drives: List<DriveEntityDto>,
    apiClient: RockPanApiClient,
    onVaultLocked: () -> Unit,
    onSaved: (BackupRunReportDto?) -> Unit,
    onDismiss: () -> Unit
) {
    val scope = rememberCoroutineScope()
    val sheetState = rememberModalBottomSheetState(skipPartiallyExpanded = true)
    val writableDrives = remember(drives) { drives.filter { !it.isTempShare && !it.readOnly } }
    val allSourceDrives = remember(drives) { drives.filter { !it.isTempShare } }

    var sourceKind by remember(initial?.id) { mutableStateOf(initial?.sourceKind?.ifBlank { "local" } ?: "local") }
    var label by remember(initial?.id) { mutableStateOf(initial?.label.orEmpty()) }
    var localDir by remember(initial?.id) { mutableStateOf(initial?.localDir.orEmpty()) }
    var srcCloudDriveId by remember(initial?.id, allSourceDrives) {
        mutableStateOf(initial?.sourceAccountId?.ifBlank { allSourceDrives.firstOrNull()?.id.orEmpty() } ?: allSourceDrives.firstOrNull()?.id.orEmpty())
    }
    var srcCloudRelDir by remember(initial?.id) { mutableStateOf("/") }
    var srcCloudFullOverride by remember(initial?.id) { mutableStateOf(initial?.sourceVfsDir.orEmpty()) }

    var dstDriveId by remember(initial?.id, writableDrives) {
        mutableStateOf(initial?.accountId?.ifBlank { writableDrives.firstOrNull()?.id.orEmpty() } ?: writableDrives.firstOrNull()?.id.orEmpty())
    }
    var dstCloudRelDir by remember(initial?.id) { mutableStateOf("/") }
    var dstCloudFullOverride by remember(initial?.id) { mutableStateOf(initial?.remoteVfsDir.orEmpty()) }

    var deletePolicy by remember(initial?.id) { mutableStateOf(initial?.deletePolicy?.ifBlank { "keep" } ?: "keep") }
    var confirmMirror by remember { mutableStateOf("") }
    var scheduleCron by remember(initial?.id) { mutableStateOf(initial?.scheduleCron.orEmpty()) }
    var ignoreRules by remember(initial?.id) { mutableStateOf(initial?.ignoreRules.orEmpty()) }
    var verifyHash by remember(initial?.id) { mutableStateOf(initial?.verifyHash ?: true) }
    var wifiOnly by remember(initial?.id) { mutableStateOf(initial?.wifiOnly ?: true) }
    var enabled by remember(initial?.id) { mutableStateOf(initial?.enabled ?: true) }

    var ignorePreview by remember { mutableStateOf<BackupIgnorePreviewDto?>(null) }
    var isPreviewing by remember { mutableStateOf(false) }
    var isSaving by remember { mutableStateOf(false) }
    var formError by remember { mutableStateOf<String?>(null) }
    var pickerMode by remember { mutableStateOf<String?>(null) } // local | src_cloud | dst_cloud

    val displaySrcCloud = if (srcCloudFullOverride.isNotBlank()) srcCloudFullOverride else srcCloudRelDir
    val displayDstCloud = if (dstCloudFullOverride.isNotBlank()) dstCloudFullOverride else dstCloudRelDir

    fun submit(runNow: Boolean) {
        scope.launch {
            isSaving = true
            formError = null
            try {
                val resolvedSrcVfs = if (sourceKind == "cloud") {
                    if (srcCloudFullOverride.isNotBlank()) srcCloudFullOverride
                    else resolveCloudVfsPath(apiClient, srcCloudDriveId, srcCloudRelDir)
                } else ""
                val resolvedDstVfs = if (dstCloudFullOverride.isNotBlank()) dstCloudFullOverride
                else resolveCloudVfsPath(apiClient, dstDriveId, dstCloudRelDir)

                val validErr = validateBackupJobInput(
                    label = label,
                    sourceKind = sourceKind,
                    localDir = localDir,
                    sourceVfsDir = resolvedSrcVfs,
                    targetAccountId = dstDriveId,
                    targetVfsDir = resolvedDstVfs,
                    deletePolicy = deletePolicy,
                    confirmMirror = confirmMirror
                )
                if (validErr != null) {
                    formError = validErr
                    isSaving = false
                    return@launch
                }

                val res = apiClient.saveBackupJob(
                    SaveBackupJobRequest(
                        id = initial?.id.orEmpty(),
                        accountId = dstDriveId,
                        label = label.trim(),
                        localDir = if (sourceKind == "local") localDir.trim() else "",
                        remoteVfsDir = resolvedDstVfs,
                        sourceKind = sourceKind,
                        sourceAccountId = if (sourceKind == "cloud") srcCloudDriveId else "",
                        sourceVfsDir = resolvedSrcVfs,
                        enabled = enabled,
                        runNow = runNow,
                        scheduleCron = scheduleCron.trim(),
                        deletePolicy = deletePolicy,
                        confirmMirror = if (deletePolicy == "mirror") confirmMirror.trim() else "",
                        ignoreRules = ignoreRules,
                        verifyHash = verifyHash,
                        wifiOnly = wifiOnly
                    )
                )
                onSaved(res.summary)
            } catch (err: RockPanApiException) {
                if (err.isVaultLocked) {
                    onVaultLocked(); return@launch
                }
                formError = err.message
            } catch (err: Exception) {
                formError = err.message ?: "保存备份规则失败"
            } finally {
                isSaving = false
            }
        }
    }

    ModalBottomSheet(onDismissRequest = onDismiss, sheetState = sheetState) {
        Column(
            modifier = Modifier
                .fillMaxWidth()
                .verticalScroll(rememberScrollState())
                .padding(horizontal = 20.dp)
                .padding(bottom = 28.dp),
            verticalArrangement = Arrangement.spacedBy(10.dp)
        ) {
            Text(if (initial == null) "新建单向备份规则" else "编辑单向备份规则", style = MaterialTheme.typography.titleLarge)

            SingleChoiceSegmentedButtonRow(modifier = Modifier.fillMaxWidth()) {
                listOf("local" to "本机 → 云盘", "cloud" to "云盘 → 云盘").forEachIndexed { idx, (k, text) ->
                    SegmentedButton(
                        shape = SegmentedButtonDefaults.itemShape(idx, 2),
                        selected = sourceKind == k,
                        onClick = { sourceKind = k; formError = null }
                    ) {
                        Text(text)
                    }
                }
            }

            OutlinedTextField(
                value = label,
                onValueChange = { label = it; formError = null },
                label = { Text("备份规则名称") },
                singleLine = true,
                modifier = Modifier.fillMaxWidth()
            )

            if (sourceKind == "local") {
                OutlinedButton(onClick = { pickerMode = "local" }, modifier = Modifier.fillMaxWidth()) {
                    Text(localDir.ifBlank { "选择本地源文件夹" }, maxLines = 1, overflow = TextOverflow.Ellipsis)
                }
            } else {
                OutlinedButton(onClick = { pickerMode = "src_cloud" }, modifier = Modifier.fillMaxWidth()) {
                    Text("源云端目录：${displaySrcCloud.ifBlank { "点击选择" }}", maxLines = 1, overflow = TextOverflow.Ellipsis)
                }
            }

            OutlinedButton(
                enabled = writableDrives.isNotEmpty(),
                onClick = { pickerMode = "dst_cloud" },
                modifier = Modifier.fillMaxWidth()
            ) {
                Text("目标云端目录：${displayDstCloud.ifBlank { "点击选择" }}", maxLines = 1, overflow = TextOverflow.Ellipsis)
            }

            Text("删除策略", style = MaterialTheme.typography.labelLarge)
            FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                listOf("keep" to "增量保留（安全）", "mirror" to "镜像删除").forEach { (key, text) ->
                    FilterChip(
                        selected = deletePolicy == key,
                        onClick = { deletePolicy = key },
                        label = { Text(text) }
                    )
                }
            }

            if (deletePolicy == "mirror") {
                Surface(
                    shape = RoundedCornerShape(10.dp),
                    color = MaterialTheme.colorScheme.errorContainer,
                    modifier = Modifier.fillMaxWidth()
                ) {
                    Text(
                        "警示：镜像删除会同步删除目标端中源端已移除的文件！请准确输入规则名称二次确认。",
                        style = MaterialTheme.typography.bodySmall,
                        color = MaterialTheme.colorScheme.onErrorContainer,
                        modifier = Modifier.padding(10.dp)
                    )
                }
                OutlinedTextField(
                    value = confirmMirror,
                    onValueChange = { confirmMirror = it },
                    label = { Text("输入「${label.ifBlank { "规则名称" }}」确认镜像删除") },
                    singleLine = true,
                    modifier = Modifier.fillMaxWidth()
                )
            }

            Text("定时计划", style = MaterialTheme.typography.labelLarge)
            FlowRow(horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                CRON_PRESETS.forEach { (expr, text) ->
                    FilterChip(
                        selected = scheduleCron.trim() == expr,
                        onClick = { scheduleCron = expr },
                        label = { Text(text) }
                    )
                }
            }

            Row(
                modifier = Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.SpaceBetween
            ) {
                Text("忽略规则（.gitignore 语法）", style = MaterialTheme.typography.labelLarge)
                Row {
                    TextButton(onClick = { ignoreRules = DEFAULT_IGNORE_RULES_PRESET }) { Text("常用预设") }
                    if (sourceKind == "local" && localDir.isNotBlank()) {
                        TextButton(
                            enabled = !isPreviewing,
                            onClick = {
                                scope.launch {
                                    isPreviewing = true
                                    try {
                                        ignorePreview = apiClient.previewBackupIgnore(
                                            BackupIgnorePreviewRequest(
                                                localDir = localDir.trim(),
                                                ignoreRules = ignoreRules,
                                                sampleLimit = 10
                                            )
                                        )
                                    } catch (err: Exception) {
                                        formError = err.message ?: "忽略规则预览失败"
                                    } finally {
                                        isPreviewing = false
                                    }
                                }
                            }
                        ) {
                            Text("预览效果")
                        }
                    }
                }
            }
            OutlinedTextField(
                value = ignoreRules,
                onValueChange = { ignoreRules = it },
                minLines = 2,
                maxLines = 4,
                placeholder = { Text(".git/\nnode_modules/\n*.tmp") },
                modifier = Modifier.fillMaxWidth()
            )
            val prev = ignorePreview
            if (prev != null) {
                Text(
                    "预计纳入 ${prev.includedCount} 项 · 忽略 ${prev.ignoredCount} 项" +
                        if (prev.ignoredSample.isNotEmpty()) "\n示例：${prev.ignoredSample.take(5).joinToString("、")}" else "",
                    style = MaterialTheme.typography.labelSmall.merge(TabularNumberStyle),
                    color = MaterialTheme.colorScheme.onSurfaceVariant
                )
            }

            Row(modifier = Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween, verticalAlignment = Alignment.CenterVertically) {
                Text("校验文件内容摘要", style = MaterialTheme.typography.bodyMedium)
                Switch(checked = verifyHash, onCheckedChange = { verifyHash = it })
            }
            Row(modifier = Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween, verticalAlignment = Alignment.CenterVertically) {
                Text("仅 Wi-Fi 网络下执行", style = MaterialTheme.typography.bodyMedium)
                Switch(checked = wifiOnly, onCheckedChange = { wifiOnly = it })
            }
            Row(modifier = Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween, verticalAlignment = Alignment.CenterVertically) {
                Text("启用此规则", style = MaterialTheme.typography.bodyMedium)
                Switch(checked = enabled, onCheckedChange = { enabled = it })
            }

            if (!formError.isNullOrBlank()) {
                Text(formError.orEmpty(), color = MaterialTheme.colorScheme.error, style = MaterialTheme.typography.bodySmall)
            }

            Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                OutlinedButton(
                    enabled = !isSaving,
                    onClick = { submit(runNow = false) },
                    modifier = Modifier.weight(1f)
                ) {
                    Text("仅保存规则")
                }
                Button(
                    enabled = !isSaving,
                    onClick = { submit(runNow = true) },
                    modifier = Modifier.weight(1f)
                ) {
                    if (isSaving) {
                        CircularProgressIndicator(color = MaterialTheme.colorScheme.onPrimary, strokeWidth = 2.dp, modifier = Modifier.size(16.dp))
                        Spacer(modifier = Modifier.width(6.dp))
                    }
                    Text("保存并备份")
                }
            }
        }
    }

    when (pickerMode) {
        "local" -> LocalFolderPickerSheet(
            title = "选择本地源文件夹",
            initialPath = localDir,
            onConfirm = { localDir = it; pickerMode = null },
            onDismiss = { pickerMode = null }
        )

        "src_cloud" -> FolderPickerSheet(
            apiClient = apiClient,
            drives = allSourceDrives,
            title = "选择源云端目录",
            confirmLabel = "选定源目录",
            initialDriveId = srcCloudDriveId.ifBlank { null },
            initialPath = srcCloudRelDir,
            isSubmitting = false,
            includeReadOnly = true,
            onConfirm = { dId, rel ->
                srcCloudDriveId = dId
                srcCloudRelDir = rel
                srcCloudFullOverride = ""
                pickerMode = null
            },
            onDismiss = { pickerMode = null }
        )

        "dst_cloud" -> FolderPickerSheet(
            apiClient = apiClient,
            drives = writableDrives,
            title = "选择目标云端目录",
            confirmLabel = "选定目标目录",
            initialDriveId = dstDriveId.ifBlank { null },
            initialPath = dstCloudRelDir,
            isSubmitting = false,
            includeReadOnly = false,
            onConfirm = { dId, rel ->
                dstDriveId = dId
                dstCloudRelDir = rel
                dstCloudFullOverride = ""
                pickerMode = null
            },
            onDismiss = { pickerMode = null }
        )
    }
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
private fun BackupDetailSheet(
    job: BackupJobDto,
    apiClient: RockPanApiClient,
    onVaultLocked: () -> Unit,
    onFeedback: (String) -> Unit,
    onDismiss: () -> Unit
) {
    var stateInfo by remember { mutableStateOf<BackupJobStateResponseDto?>(null) }
    var failures by remember { mutableStateOf<List<BackupFailureItemDto>>(emptyList()) }
    var isLoading by remember { mutableStateOf(true) }

    LaunchedEffect(job.id) {
        isLoading = true
        try {
            val (st, fl) = coroutineScope {
                val sDef = async { apiClient.getBackupJobState(job.id) }
                val fDef = async { apiClient.listBackupJobFailures(job.id) }
                sDef.await() to fDef.await()
            }
            stateInfo = st
            failures = fl.failures
        } catch (err: RockPanApiException) {
            if (err.isVaultLocked) {
                onVaultLocked(); onDismiss(); return@LaunchedEffect
            }
            onFeedback(err.message)
        } catch (err: Exception) {
            onFeedback(err.message ?: "读取备份状态失败")
        } finally {
            isLoading = false
        }
    }

    ModalBottomSheet(onDismissRequest = onDismiss) {
        Column(
            modifier = Modifier
                .fillMaxWidth()
                .padding(horizontal = 20.dp)
                .padding(bottom = 28.dp),
            verticalArrangement = Arrangement.spacedBy(10.dp)
        ) {
            Text("备份状态 · ${job.label}", style = MaterialTheme.typography.titleMedium)
            if (isLoading) {
                RockPanLoadingView(message = "正在查询备份状态...")
            } else {
                val st = stateInfo
                if (st != null) {
                    Text(
                        "已记录文件 ${st.total} · 正常 ${st.syncedCount} · 失败 ${st.failedCount}",
                        style = MaterialTheme.typography.bodySmall.merge(TabularNumberStyle)
                    )
                }
                HorizontalDivider()
                Text("失败明细（${failures.size}）", style = MaterialTheme.typography.labelLarge)
                if (failures.isEmpty()) {
                    Text("无失败记录。", style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
                } else {
                    LazyColumn(
                        modifier = Modifier
                            .fillMaxWidth()
                            .heightIn(max = 260.dp),
                        verticalArrangement = Arrangement.spacedBy(6.dp)
                    ) {
                        items(failures, key = { it.relPath }) { f ->
                            Surface(
                                shape = RoundedCornerShape(10.dp),
                                color = MaterialTheme.colorScheme.errorContainer,
                                modifier = Modifier.fillMaxWidth()
                            ) {
                                Column(modifier = Modifier.padding(10.dp)) {
                                    Text(f.relPath, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onErrorContainer)
                                    Text(
                                        "重试 ${f.failCount} 次 · ${f.lastErr}",
                                        style = MaterialTheme.typography.labelSmall,
                                        color = MaterialTheme.colorScheme.onErrorContainer.copy(alpha = 0.85f)
                                    )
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
private fun BackupTag(text: String) {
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
