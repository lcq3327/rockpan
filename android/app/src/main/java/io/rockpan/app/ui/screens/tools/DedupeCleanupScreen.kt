package io.rockpan.app.ui.screens.tools

import androidx.compose.foundation.clickable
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
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.outlined.ArrowBack
import androidx.compose.material.icons.outlined.AutoAwesome
import androidx.compose.material.icons.outlined.CleaningServices
import androidx.compose.material.icons.outlined.DeleteOutline
import androidx.compose.material.icons.outlined.FolderOff
import androidx.compose.material.icons.outlined.Lock
import androidx.compose.material.icons.outlined.PlayArrow
import androidx.compose.material.icons.outlined.Stop
import androidx.compose.material.icons.outlined.WarningAmber
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.Card
import androidx.compose.material3.CardDefaults
import androidx.compose.material3.Checkbox
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.FilterChip
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.SegmentedButton
import androidx.compose.material3.SegmentedButtonDefaults
import androidx.compose.material3.SingleChoiceSegmentedButtonRow
import androidx.compose.material3.Surface
import androidx.compose.material3.Switch
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableLongStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import io.rockpan.app.data.api.RockPanApiClient
import io.rockpan.app.data.api.RockPanApiException
import io.rockpan.app.data.model.DedupeCleanRequest
import io.rockpan.app.data.model.DedupeCleanTargetDto
import io.rockpan.app.data.model.DedupeGroupDto
import io.rockpan.app.data.model.DedupeScanDto
import io.rockpan.app.data.model.DedupeScanRequest
import io.rockpan.app.data.model.DriveEntityDto
import io.rockpan.app.data.model.EmptyDirScanDto
import io.rockpan.app.data.model.EmptyDirScanRequest
import io.rockpan.app.ui.components.RockPanEmptyView
import io.rockpan.app.ui.theme.TabularNumberStyle
import io.rockpan.app.utils.formatByteSize
import io.rockpan.app.utils.formatRelativeTime
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch

/**
 * 跨盘去重与实盘空目录清理（A3-04）：
 * 双页签支持零下载重复文件查重（带安全保留防误删确认）与穿透缓存实盘空目录扫描清理。
 */
@OptIn(ExperimentalMaterial3Api::class, ExperimentalLayoutApi::class)
@Composable
fun DedupeCleanupScreen(
    drives: List<DriveEntityDto>,
    apiClient: RockPanApiClient,
    onBack: () -> Unit,
    onOpenDeleteSettings: () -> Unit,
    onVaultLocked: () -> Unit,
    onDataMutated: () -> Unit,
    onFeedback: (String) -> Unit,
    showBackButton: Boolean = true,
    modifier: Modifier = Modifier
) {
    val scope = rememberCoroutineScope()
    val eligibleDrives = remember(drives) { drives.filter { !it.isUnionPool && !it.isTempShare } }

    var activeTab by remember { mutableIntStateOf(0) } // 0=重复文件, 1=空目录
    var showDeleteGateDialog by remember { mutableStateOf(false) }
    var deleteGateMessage by remember { mutableStateOf("") }

    // 重复文件查重状态
    var dedupeSelectedDriveIds by remember { mutableStateOf<Set<String>>(emptySet()) }
    var dedupeMatchMode by remember { mutableStateOf("smart") }
    var dedupeMinSizeBytes by remember { mutableLongStateOf(1024L * 1024L) }
    var dedupeIncludeEncrypted by remember { mutableStateOf(false) }
    var dedupeScan by remember { mutableStateOf<DedupeScanDto?>(null) }
    var dedupeSelectedKeys by remember { mutableStateOf<Set<String>>(emptySet()) }
    var isDedupeBusy by remember { mutableStateOf(false) }
    var dedupeError by remember { mutableStateOf<String?>(null) }
    var showDedupeCleanDialog by remember { mutableStateOf(false) }
    var dedupeConfirmText by remember { mutableStateOf("") }

    // 空目录扫描状态
    var emptySelectedDriveIds by remember { mutableStateOf<Set<String>>(emptySet()) }
    var emptyScan by remember { mutableStateOf<EmptyDirScanDto?>(null) }
    var emptySelectedPaths by remember { mutableStateOf<Set<String>>(emptySet()) }
    var isEmptyBusy by remember { mutableStateOf(false) }
    var emptyError by remember { mutableStateOf<String?>(null) }
    var showEmptyCleanDialog by remember { mutableStateOf(false) }

    fun handleApiError(err: Throwable, setErr: (String) -> Unit) {
        if (err is RockPanApiException) {
            if (err.isVaultLocked) {
                onVaultLocked()
                return
            }
            if (err.errorCode == "delete_gate_disabled") {
                deleteGateMessage = err.message
                showDeleteGateDialog = true
                return
            }
            setErr(err.message)
        } else {
            setErr(err.message ?: "请求失败，请重试")
        }
    }

    LaunchedEffect(apiClient) {
        runCatching { apiClient.getLatestDedupeScan() }
            .onSuccess { dedupeScan = it }
            .onFailure { if (it is RockPanApiException && it.isVaultLocked) onVaultLocked() }
        runCatching { apiClient.getLatestEmptyDirScan() }
            .onSuccess { emptyScan = it }
            .onFailure { if (it is RockPanApiException && it.isVaultLocked) onVaultLocked() }
    }

    LaunchedEffect(dedupeScan?.id, dedupeScan?.status) {
        val scan = dedupeScan ?: return@LaunchedEffect
        if (scan.status != "running" || scan.id.isBlank()) return@LaunchedEffect
        while (true) {
            delay(1500)
            val next = runCatching { apiClient.getDedupeScan(scan.id) }.getOrNull() ?: continue
            dedupeScan = next
            if (next.status != "running") break
        }
    }

    LaunchedEffect(emptyScan?.id, emptyScan?.status) {
        val scan = emptyScan ?: return@LaunchedEffect
        if (scan.status != "running" || scan.id.isBlank()) return@LaunchedEffect
        while (true) {
            delay(1500)
            val next = runCatching { apiClient.getEmptyDirScan(scan.id) }.getOrNull() ?: continue
            emptyScan = next
            if (next.status != "running") break
        }
    }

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
                Text("去重与空目录清理", style = MaterialTheme.typography.titleLarge)
                Text(
                    "零下载元数据比对与云端实盘空目录复核",
                    style = MaterialTheme.typography.bodySmall,
                    color = MaterialTheme.colorScheme.onSurfaceVariant
                )
            }
        }

        SingleChoiceSegmentedButtonRow(
            modifier = Modifier
                .fillMaxWidth()
                .padding(horizontal = 16.dp, vertical = 6.dp)
        ) {
            SegmentedButton(
                selected = activeTab == 0,
                onClick = { activeTab = 0 },
                shape = SegmentedButtonDefaults.itemShape(index = 0, count = 2)
            ) { Text("重复文件清理") }
            SegmentedButton(
                selected = activeTab == 1,
                onClick = { activeTab = 1 },
                shape = SegmentedButtonDefaults.itemShape(index = 1, count = 2)
            ) { Text("空目录清理") }
        }

        if (activeTab == 0) {
            val scan = dedupeScan
            val isRunning = scan?.status == "running"
            val selectedBytes = remember(scan?.groups, dedupeSelectedKeys) {
                calculateSelectedDedupeBytes(scan?.groups.orEmpty(), dedupeSelectedKeys)
            }
            val blockedGroups = remember(scan?.groups, dedupeSelectedKeys) {
                findGroupsWithAllCopiesSelected(scan?.groups.orEmpty(), dedupeSelectedKeys)
            }

            LazyColumn(
                modifier = Modifier.weight(1f),
                contentPadding = PaddingValues(16.dp),
                verticalArrangement = Arrangement.spacedBy(12.dp)
            ) {
                // 扫描配置卡片
                item {
                    Card(
                        shape = RoundedCornerShape(18.dp),
                        colors = CardDefaults.cardColors(containerColor = MaterialTheme.colorScheme.surface)
                    ) {
                        Column(
                            modifier = Modifier.padding(14.dp),
                            verticalArrangement = Arrangement.spacedBy(10.dp)
                        ) {
                            Text("扫描范围与规则", style = MaterialTheme.typography.titleSmall)
                            if (eligibleDrives.isNotEmpty()) {
                                FlowRow(
                                    horizontalArrangement = Arrangement.spacedBy(6.dp),
                                    verticalArrangement = Arrangement.spacedBy(4.dp)
                                ) {
                                    FilterChip(
                                        selected = dedupeSelectedDriveIds.isEmpty(),
                                        onClick = { dedupeSelectedDriveIds = emptySet() },
                                        label = { Text("全部网盘") }
                                    )
                                    eligibleDrives.forEach { d ->
                                        val selected = d.id in dedupeSelectedDriveIds
                                        FilterChip(
                                            selected = selected,
                                            onClick = {
                                                dedupeSelectedDriveIds = if (selected) {
                                                    dedupeSelectedDriveIds - d.id
                                                } else {
                                                    dedupeSelectedDriveIds + d.id
                                                }
                                            },
                                            label = { Text(d.name.ifBlank { d.driverTitle }, maxLines = 1) }
                                        )
                                    }
                                }
                            }
                            Text(
                                "匹配策略",
                                style = MaterialTheme.typography.labelMedium,
                                color = MaterialTheme.colorScheme.onSurfaceVariant
                            )
                            FlowRow(
                                horizontalArrangement = Arrangement.spacedBy(6.dp),
                                verticalArrangement = Arrangement.spacedBy(4.dp)
                            ) {
                                listOf(
                                    "smart" to "智能查重",
                                    "hash_only" to "仅摘要精确",
                                    "name_size" to "仅同名同大"
                                ).forEach { (mode, label) ->
                                    FilterChip(
                                        selected = dedupeMatchMode == mode,
                                        onClick = { dedupeMatchMode = mode },
                                        label = { Text(label) }
                                    )
                                }
                            }
                            Text(
                                "最小文件体积",
                                style = MaterialTheme.typography.labelMedium,
                                color = MaterialTheme.colorScheme.onSurfaceVariant
                            )
                            FlowRow(
                                horizontalArrangement = Arrangement.spacedBy(6.dp),
                                verticalArrangement = Arrangement.spacedBy(4.dp)
                            ) {
                                listOf(
                                    0L to "不限",
                                    1024L * 1024L to "1 MiB",
                                    10L * 1024L * 1024L to "10 MiB",
                                    100L * 1024L * 1024L to "100 MiB"
                                ).forEach { (bytes, label) ->
                                    FilterChip(
                                        selected = dedupeMinSizeBytes == bytes,
                                        onClick = { dedupeMinSizeBytes = bytes },
                                        label = { Text(label) }
                                    )
                                }
                            }
                            Row(
                                modifier = Modifier.fillMaxWidth(),
                                horizontalArrangement = Arrangement.SpaceBetween,
                                verticalAlignment = Alignment.CenterVertically
                            ) {
                                Column(modifier = Modifier.weight(1f)) {
                                    Text("包含加密目录", style = MaterialTheme.typography.bodyMedium)
                                    Text(
                                        "默认跳过私密保险箱作用域",
                                        style = MaterialTheme.typography.bodySmall,
                                        color = MaterialTheme.colorScheme.onSurfaceVariant
                                    )
                                }
                                Switch(
                                    checked = dedupeIncludeEncrypted,
                                    onCheckedChange = { dedupeIncludeEncrypted = it }
                                )
                            }
                            Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                                if (isRunning) {
                                    OutlinedButton(
                                        onClick = {
                                            val id = scan?.id ?: return@OutlinedButton
                                            scope.launch {
                                                isDedupeBusy = true
                                                runCatching { apiClient.cancelDedupeScan(id) }
                                                    .onSuccess { dedupeScan = it }
                                                    .onFailure { handleApiError(it) { m -> dedupeError = m } }
                                                isDedupeBusy = false
                                            }
                                        },
                                        enabled = !isDedupeBusy,
                                        modifier = Modifier.weight(1f)
                                    ) {
                                        Icon(Icons.Outlined.Stop, contentDescription = null, modifier = Modifier.size(18.dp))
                                        Spacer(modifier = Modifier.width(6.dp))
                                        Text("取消扫描")
                                    }
                                } else {
                                    Button(
                                        onClick = {
                                            scope.launch {
                                                isDedupeBusy = true
                                                dedupeError = null
                                                dedupeSelectedKeys = emptySet()
                                                runCatching {
                                                    apiClient.startDedupeScan(
                                                        DedupeScanRequest(
                                                            driveIds = dedupeSelectedDriveIds.toList(),
                                                            minSizeBytes = dedupeMinSizeBytes,
                                                            includeEmpty = dedupeMinSizeBytes == 0L,
                                                            matchMode = dedupeMatchMode,
                                                            includeEncrypted = dedupeIncludeEncrypted
                                                        )
                                                    )
                                                }.onSuccess {
                                                    dedupeScan = it
                                                }.onFailure {
                                                    handleApiError(it) { m -> dedupeError = m }
                                                }
                                                isDedupeBusy = false
                                            }
                                        },
                                        enabled = !isDedupeBusy && eligibleDrives.isNotEmpty(),
                                        modifier = Modifier.weight(1f)
                                    ) {
                                        Icon(Icons.Outlined.PlayArrow, contentDescription = null, modifier = Modifier.size(18.dp))
                                        Spacer(modifier = Modifier.width(6.dp))
                                        Text("开始跨盘查重")
                                    }
                                }
                            }
                        }
                    }
                }

                if (dedupeError != null) {
                    item {
                        ErrorBanner(message = dedupeError.orEmpty())
                    }
                }

                // 实时进度 / 汇总卡
                if (scan != null && scan.status != "idle") {
                    item {
                        Card(
                            shape = RoundedCornerShape(18.dp),
                            colors = CardDefaults.cardColors(containerColor = MaterialTheme.colorScheme.surfaceContainerLow)
                        ) {
                            Column(
                                modifier = Modifier.padding(14.dp),
                                verticalArrangement = Arrangement.spacedBy(8.dp)
                            ) {
                                Row(
                                    modifier = Modifier.fillMaxWidth(),
                                    horizontalArrangement = Arrangement.SpaceBetween,
                                    verticalAlignment = Alignment.CenterVertically
                                ) {
                                    Text(
                                        "状态：${dedupeScanStatusLabel(scan.status)}",
                                        style = MaterialTheme.typography.titleSmall
                                    )
                                    Text(
                                        "${scan.scannedDrives}/${scan.totalDrives} 盘 · ${scan.scannedFiles} 文件",
                                        style = MaterialTheme.typography.labelMedium.merge(TabularNumberStyle),
                                        color = MaterialTheme.colorScheme.onSurfaceVariant
                                    )
                                }
                                if (isRunning) {
                                    LinearProgressIndicator(modifier = Modifier.fillMaxWidth())
                                    if (scan.currentDrive.isNotBlank() || scan.currentPath.isNotBlank()) {
                                        Text(
                                            "正在扫描：${scan.currentDrive} ${scan.currentPath}",
                                            style = MaterialTheme.typography.bodySmall,
                                            color = MaterialTheme.colorScheme.onSurfaceVariant,
                                            maxLines = 1,
                                            overflow = TextOverflow.Ellipsis
                                        )
                                    }
                                }
                                if (scan.status == "completed" || scan.groups.isNotEmpty()) {
                                    Text(
                                        "发现 ${scan.groupCount} 组（精确 ${scan.exactGroupCount} / 疑似 ${scan.likelyGroupCount}）· 冗余 ${scan.duplicateFileCount} 份 · 可释放 ${formatByteSize(scan.reclaimableBytes)}",
                                        style = MaterialTheme.typography.bodySmall.merge(TabularNumberStyle)
                                    )
                                    if (scan.truncated) {
                                        Text(
                                            "提示：扫描已达到上限，仅展示已扫描部分的结果",
                                            style = MaterialTheme.typography.labelSmall,
                                            color = MaterialTheme.colorScheme.tertiary
                                        )
                                    }
                                    if (scan.groups.isNotEmpty()) {
                                        FlowRow(
                                            horizontalArrangement = Arrangement.spacedBy(8.dp),
                                            verticalArrangement = Arrangement.spacedBy(6.dp)
                                        ) {
                                            OutlinedButton(
                                                onClick = {
                                                    dedupeSelectedKeys = selectRedundantCopiesKeepingNewest(scan.groups)
                                                }
                                            ) {
                                                Icon(Icons.Outlined.AutoAwesome, contentDescription = null, modifier = Modifier.size(16.dp))
                                                Spacer(modifier = Modifier.width(6.dp))
                                                Text("智能保留最新一份")
                                            }
                                            if (dedupeSelectedKeys.isNotEmpty()) {
                                                TextButton(onClick = { dedupeSelectedKeys = emptySet() }) {
                                                    Text("清空勾选")
                                                }
                                            }
                                        }
                                        Button(
                                            onClick = {
                                                dedupeConfirmText = ""
                                                showDedupeCleanDialog = true
                                            },
                                            enabled = dedupeSelectedKeys.isNotEmpty() && !isDedupeBusy && !isRunning,
                                            colors = ButtonDefaults.buttonColors(
                                                containerColor = MaterialTheme.colorScheme.error,
                                                contentColor = MaterialTheme.colorScheme.onError
                                            ),
                                            modifier = Modifier.fillMaxWidth()
                                        ) {
                                            Icon(Icons.Outlined.DeleteOutline, contentDescription = null, modifier = Modifier.size(18.dp))
                                            Spacer(modifier = Modifier.width(6.dp))
                                            Text("安全清理所选 (${dedupeSelectedKeys.size} 项 · ${formatByteSize(selectedBytes)})")
                                        }
                                    }
                                }
                            }
                        }
                    }
                }

                if (scan == null || (scan.status == "completed" && scan.groups.isEmpty())) {
                    item {
                        RockPanEmptyView(
                            title = if (scan?.status == "completed") "未发现重复文件" else "尚未开始查重",
                            subtitle = if (scan?.status == "completed") {
                                "当前筛选条件下各网盘没有重复副本"
                            } else {
                                "选择网盘与匹配策略后点击「开始跨盘查重」"
                            },
                            icon = Icons.Outlined.CleaningServices
                        )
                    }
                } else {
                    items(scan.groups, key = { it.id }) { group ->
                        DedupeGroupCard(
                            group = group,
                            selectedKeys = dedupeSelectedKeys,
                            onToggle = { key ->
                                dedupeSelectedKeys = if (key in dedupeSelectedKeys) {
                                    dedupeSelectedKeys - key
                                } else {
                                    dedupeSelectedKeys + key
                                }
                            }
                        )
                    }
                }
            }

            if (showDedupeCleanDialog) {
                AlertDialog(
                    onDismissRequest = { if (!isDedupeBusy) showDedupeCleanDialog = false },
                    title = { Text("确认安全清理重复副本") },
                    text = {
                        Column(verticalArrangement = Arrangement.spacedBy(10.dp)) {
                            if (blockedGroups.isNotEmpty()) {
                                Text(
                                    "安全拦截：以下文件组的所有副本均被勾选，请至少保留 1 份副本后再清理：\n${blockedGroups.take(3).joinToString("、")}",
                                    color = MaterialTheme.colorScheme.error,
                                    style = MaterialTheme.typography.bodySmall
                                )
                            } else {
                                Text(
                                    "即将清理 ${dedupeSelectedKeys.size} 个副本（释放 ${formatByteSize(selectedBytes)}）。此操作不可撤销，请输入 DELETE 完成二次确认。",
                                    style = MaterialTheme.typography.bodySmall
                                )
                                OutlinedTextField(
                                    value = dedupeConfirmText,
                                    onValueChange = { dedupeConfirmText = it },
                                    label = { Text("输入 DELETE 确认") },
                                    singleLine = true,
                                    modifier = Modifier.fillMaxWidth()
                                )
                            }
                        }
                    },
                    confirmButton = {
                        if (blockedGroups.isEmpty()) {
                            Button(
                                onClick = {
                                    val curScan = dedupeScan ?: return@Button
                                    val targets = curScan.groups
                                        .flatMap { it.files }
                                        .filter { dedupeFileKey(it.driveId, it.path) in dedupeSelectedKeys }
                                        .distinctBy { dedupeFileKey(it.driveId, it.path) }
                                        .map { DedupeCleanTargetDto(driveId = it.driveId, path = it.path) }
                                    scope.launch {
                                        isDedupeBusy = true
                                        dedupeError = null
                                        runCatching {
                                            apiClient.cleanDedupe(
                                                DedupeCleanRequest(
                                                    scanId = curScan.id,
                                                    items = targets,
                                                    confirmCount = targets.size,
                                                    confirmText = dedupeConfirmText.trim(),
                                                    allowDeleteAllInGroup = false
                                                )
                                            )
                                        }.onSuccess { resp ->
                                            showDedupeCleanDialog = false
                                            dedupeSelectedKeys = emptySet()
                                            if (resp.scan != null) {
                                                dedupeScan = resp.scan
                                            }
                                            onDataMutated()
                                            val msg = if (resp.failedCount > 0) {
                                                "已清理 ${resp.deletedCount} 项（释放 ${formatByteSize(resp.freedBytes)}），失败 ${resp.failedCount} 项"
                                            } else {
                                                "已清理 ${resp.deletedCount} 项，释放 ${formatByteSize(resp.freedBytes)}"
                                            }
                                            onFeedback(msg)
                                        }.onFailure {
                                            showDedupeCleanDialog = false
                                            handleApiError(it) { m -> dedupeError = m }
                                        }
                                        isDedupeBusy = false
                                    }
                                },
                                enabled = !isDedupeBusy && dedupeConfirmText.trim().equals("DELETE", ignoreCase = true),
                                colors = ButtonDefaults.buttonColors(
                                    containerColor = MaterialTheme.colorScheme.error,
                                    contentColor = MaterialTheme.colorScheme.onError
                                )
                            ) {
                                if (isDedupeBusy) {
                                    CircularProgressIndicator(modifier = Modifier.size(16.dp), strokeWidth = 2.dp)
                                } else {
                                    Text("确认清理")
                                }
                            }
                        }
                    },
                    dismissButton = {
                        TextButton(onClick = { showDedupeCleanDialog = false }, enabled = !isDedupeBusy) {
                            Text("取消")
                        }
                    }
                )
            }
        } else {
            // 空目录扫描清理页签
            val scan = emptyScan
            val isRunning = scan?.status == "running"

            LazyColumn(
                modifier = Modifier.weight(1f),
                contentPadding = PaddingValues(16.dp),
                verticalArrangement = Arrangement.spacedBy(12.dp)
            ) {
                item {
                    Card(
                        shape = RoundedCornerShape(18.dp),
                        colors = CardDefaults.cardColors(containerColor = MaterialTheme.colorScheme.surface)
                    ) {
                        Column(
                            modifier = Modifier.padding(14.dp),
                            verticalArrangement = Arrangement.spacedBy(10.dp)
                        ) {
                            Text("实盘空目录扫描范围", style = MaterialTheme.typography.titleSmall)
                            Text(
                                "穿透目录缓存逐级复核，仅列出经实时确认的纯空或级联空目录（宁漏勿错）",
                                style = MaterialTheme.typography.bodySmall,
                                color = MaterialTheme.colorScheme.onSurfaceVariant
                            )
                            if (eligibleDrives.isNotEmpty()) {
                                FlowRow(
                                    horizontalArrangement = Arrangement.spacedBy(6.dp),
                                    verticalArrangement = Arrangement.spacedBy(4.dp)
                                ) {
                                    FilterChip(
                                        selected = emptySelectedDriveIds.isEmpty(),
                                        onClick = { emptySelectedDriveIds = emptySet() },
                                        label = { Text("全部网盘") }
                                    )
                                    eligibleDrives.forEach { d ->
                                        val selected = d.id in emptySelectedDriveIds
                                        FilterChip(
                                            selected = selected,
                                            onClick = {
                                                emptySelectedDriveIds = if (selected) {
                                                    emptySelectedDriveIds - d.id
                                                } else {
                                                    emptySelectedDriveIds + d.id
                                                }
                                            },
                                            label = { Text(d.name.ifBlank { d.driverTitle }, maxLines = 1) }
                                        )
                                    }
                                }
                            }
                            if (isRunning) {
                                OutlinedButton(
                                    onClick = {
                                        val id = scan?.id ?: return@OutlinedButton
                                        scope.launch {
                                            isEmptyBusy = true
                                            runCatching { apiClient.cancelEmptyDirScan(id) }
                                                .onSuccess { emptyScan = it }
                                                .onFailure { handleApiError(it) { m -> emptyError = m } }
                                            isEmptyBusy = false
                                        }
                                    },
                                    enabled = !isEmptyBusy,
                                    modifier = Modifier.fillMaxWidth()
                                ) {
                                    Icon(Icons.Outlined.Stop, contentDescription = null, modifier = Modifier.size(18.dp))
                                    Spacer(modifier = Modifier.width(6.dp))
                                    Text("取消扫描")
                                }
                            } else {
                                Button(
                                    onClick = {
                                        scope.launch {
                                            isEmptyBusy = true
                                            emptyError = null
                                            emptySelectedPaths = emptySet()
                                            runCatching {
                                                apiClient.startEmptyDirScan(
                                                    EmptyDirScanRequest(driveIds = emptySelectedDriveIds.toList())
                                                )
                                            }.onSuccess {
                                                emptyScan = it
                                            }.onFailure {
                                                handleApiError(it) { m -> emptyError = m }
                                            }
                                            isEmptyBusy = false
                                        }
                                    },
                                    enabled = !isEmptyBusy && eligibleDrives.isNotEmpty(),
                                    modifier = Modifier.fillMaxWidth()
                                ) {
                                    Icon(Icons.Outlined.PlayArrow, contentDescription = null, modifier = Modifier.size(18.dp))
                                    Spacer(modifier = Modifier.width(6.dp))
                                    Text("扫描空目录")
                                }
                            }
                        }
                    }
                }

                if (emptyError != null) {
                    item { ErrorBanner(message = emptyError.orEmpty()) }
                }

                if (scan != null && scan.status != "idle") {
                    item {
                        Card(
                            shape = RoundedCornerShape(18.dp),
                            colors = CardDefaults.cardColors(containerColor = MaterialTheme.colorScheme.surfaceContainerLow)
                        ) {
                            Column(
                                modifier = Modifier.padding(14.dp),
                                verticalArrangement = Arrangement.spacedBy(8.dp)
                            ) {
                                Row(
                                    modifier = Modifier.fillMaxWidth(),
                                    horizontalArrangement = Arrangement.SpaceBetween
                                ) {
                                    Text("状态：${dedupeScanStatusLabel(scan.status)}", style = MaterialTheme.typography.titleSmall)
                                    Text(
                                        "已扫 ${scan.scannedDirs} 目录",
                                        style = MaterialTheme.typography.labelMedium.merge(TabularNumberStyle),
                                        color = MaterialTheme.colorScheme.onSurfaceVariant
                                    )
                                }
                                if (isRunning) {
                                    LinearProgressIndicator(modifier = Modifier.fillMaxWidth())
                                    if (scan.currentDrive.isNotBlank() || scan.currentPath.isNotBlank()) {
                                        Text(
                                            "正在复核：${scan.currentDrive} ${scan.currentPath}",
                                            style = MaterialTheme.typography.bodySmall,
                                            color = MaterialTheme.colorScheme.onSurfaceVariant,
                                            maxLines = 1,
                                            overflow = TextOverflow.Ellipsis
                                        )
                                    }
                                } else {
                                    Text(
                                        "共发现 ${scan.emptyCount} 个空目录（纯空 ${scan.leafEmptyCount} / 级联空 ${scan.nestedEmptyCount}）",
                                        style = MaterialTheme.typography.bodySmall.merge(TabularNumberStyle)
                                    )
                                    if (scan.items.isNotEmpty()) {
                                        Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                                            OutlinedButton(
                                                onClick = {
                                                    emptySelectedPaths = scan.items.filter { it.canDelete }.map { it.vfsPath }.toSet()
                                                }
                                            ) { Text("全选可删") }
                                            if (emptySelectedPaths.isNotEmpty()) {
                                                TextButton(onClick = { emptySelectedPaths = emptySet() }) {
                                                    Text("清空")
                                                }
                                            }
                                        }
                                        Button(
                                            onClick = { showEmptyCleanDialog = true },
                                            enabled = emptySelectedPaths.isNotEmpty() && !isEmptyBusy,
                                            colors = ButtonDefaults.buttonColors(
                                                containerColor = MaterialTheme.colorScheme.error,
                                                contentColor = MaterialTheme.colorScheme.onError
                                            ),
                                            modifier = Modifier.fillMaxWidth()
                                        ) {
                                            Icon(Icons.Outlined.DeleteOutline, contentDescription = null, modifier = Modifier.size(18.dp))
                                            Spacer(modifier = Modifier.width(6.dp))
                                            Text("清理所选空目录 (${emptySelectedPaths.size} 个)")
                                        }
                                    }
                                }
                            }
                        }
                    }
                }

                if (scan == null || (scan.status == "completed" && scan.items.isEmpty())) {
                    item {
                        RockPanEmptyView(
                            title = if (scan?.status == "completed") "未发现空目录" else "尚未扫描空目录",
                            subtitle = if (scan?.status == "completed") {
                                "所选网盘内没有可清理的实盘空目录"
                            } else {
                                "点击「扫描空目录」发起穿透缓存实盘核验"
                            },
                            icon = Icons.Outlined.FolderOff
                        )
                    }
                } else {
                    items(scan.items, key = { it.vfsPath }) { item ->
                        val checked = item.vfsPath in emptySelectedPaths
                        Card(
                            shape = RoundedCornerShape(14.dp),
                            colors = CardDefaults.cardColors(containerColor = MaterialTheme.colorScheme.surface)
                        ) {
                            Row(
                                modifier = Modifier
                                    .fillMaxWidth()
                                    .clickable(enabled = item.canDelete) {
                                        emptySelectedPaths = if (checked) {
                                            emptySelectedPaths - item.vfsPath
                                        } else {
                                            emptySelectedPaths + item.vfsPath
                                        }
                                    }
                                    .padding(horizontal = 12.dp, vertical = 10.dp),
                                verticalAlignment = Alignment.CenterVertically
                            ) {
                                Checkbox(
                                    checked = checked,
                                    enabled = item.canDelete,
                                    onCheckedChange = {
                                        emptySelectedPaths = if (checked) {
                                            emptySelectedPaths - item.vfsPath
                                        } else {
                                            emptySelectedPaths + item.vfsPath
                                        }
                                    }
                                )
                                Column(modifier = Modifier.weight(1f)) {
                                    Text(item.name.ifBlank { item.path }, style = MaterialTheme.typography.bodyMedium, maxLines = 1, overflow = TextOverflow.Ellipsis)
                                    Text(
                                        "${item.driveName.ifBlank { item.driveTitle }} · ${item.path}",
                                        style = MaterialTheme.typography.bodySmall,
                                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                                        maxLines = 1,
                                        overflow = TextOverflow.Ellipsis
                                    )
                                    if (!item.canDelete && item.deleteDisabledReason.isNotBlank()) {
                                        Text(
                                            item.deleteDisabledReason,
                                            style = MaterialTheme.typography.labelSmall,
                                            color = MaterialTheme.colorScheme.error
                                        )
                                    }
                                }
                                Surface(
                                    shape = RoundedCornerShape(8.dp),
                                    color = if (item.kind == "nested_empty") {
                                        MaterialTheme.colorScheme.tertiaryContainer
                                    } else {
                                        MaterialTheme.colorScheme.surfaceVariant
                                    }
                                ) {
                                    Text(
                                        text = if (item.emptySubdirCount > 0) {
                                            "${emptyDirKindLabel(item.kind)}(${item.emptySubdirCount})"
                                        } else {
                                            emptyDirKindLabel(item.kind)
                                        },
                                        style = MaterialTheme.typography.labelSmall,
                                        modifier = Modifier.padding(horizontal = 6.dp, vertical = 2.dp)
                                    )
                                }
                            }
                        }
                    }
                }
            }

            if (showEmptyCleanDialog) {
                AlertDialog(
                    onDismissRequest = { if (!isEmptyBusy) showEmptyCleanDialog = false },
                    title = { Text("确认清理空目录") },
                    text = { Text("即将清理选中的 ${emptySelectedPaths.size} 个实盘空目录（服务端删除前会再次复核是否为空）。") },
                    confirmButton = {
                        Button(
                            onClick = {
                                val paths = emptySelectedPaths.toList()
                                scope.launch {
                                    isEmptyBusy = true
                                    emptyError = null
                                    runCatching { apiClient.cleanEmptyDirs(paths) }
                                        .onSuccess { resp ->
                                            showEmptyCleanDialog = false
                                            emptySelectedPaths = emptySet()
                                            runCatching { apiClient.getLatestEmptyDirScan() }
                                                .onSuccess { emptyScan = it }
                                            onDataMutated()
                                            onFeedback("已清理 ${resp.deleted} 个空目录" + if (resp.skipped > 0) "，跳过 ${resp.skipped} 个" else "")
                                        }.onFailure {
                                            showEmptyCleanDialog = false
                                            handleApiError(it) { m -> emptyError = m }
                                        }
                                    isEmptyBusy = false
                                }
                            },
                            enabled = !isEmptyBusy,
                            colors = ButtonDefaults.buttonColors(
                                containerColor = MaterialTheme.colorScheme.error,
                                contentColor = MaterialTheme.colorScheme.onError
                            )
                        ) {
                            Text("确认清理")
                        }
                    },
                    dismissButton = {
                        TextButton(onClick = { showEmptyCleanDialog = false }, enabled = !isEmptyBusy) {
                            Text("取消")
                        }
                    }
                )
            }
        }
    }

    if (showDeleteGateDialog) {
        AlertDialog(
            onDismissRequest = { showDeleteGateDialog = false },
            icon = { Icon(Icons.Outlined.Lock, contentDescription = null) },
            title = { Text("云端删除保护开关未开启") },
            text = {
                Text(
                    deleteGateMessage.ifBlank {
                        "为防止误删，清理功能需先在「代理路由与单盘设置」中开启云端删除保护开关。"
                    }
                )
            },
            confirmButton = {
                Button(onClick = {
                    showDeleteGateDialog = false
                    onOpenDeleteSettings()
                }) {
                    Text("前往开启")
                }
            },
            dismissButton = {
                TextButton(onClick = { showDeleteGateDialog = false }) { Text("取消") }
            }
        )
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun DedupeGroupCard(
    group: DedupeGroupDto,
    selectedKeys: Set<String>,
    onToggle: (String) -> Unit
) {
    Card(
        shape = RoundedCornerShape(16.dp),
        colors = CardDefaults.cardColors(containerColor = MaterialTheme.colorScheme.surface)
    ) {
        Column(modifier = Modifier.padding(12.dp)) {
            Row(
                modifier = Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.SpaceBetween,
                verticalAlignment = Alignment.CenterVertically
            ) {
                Column(modifier = Modifier.weight(1f)) {
                    Text(
                        group.name,
                        style = MaterialTheme.typography.titleSmall,
                        fontWeight = FontWeight.SemiBold,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis
                    )
                    FlowRow(
                        horizontalArrangement = Arrangement.spacedBy(6.dp),
                        verticalArrangement = Arrangement.spacedBy(4.dp),
                        modifier = Modifier.padding(top = 4.dp)
                    ) {
                        Surface(
                            shape = RoundedCornerShape(6.dp),
                            color = if (group.confidence == "exact") {
                                MaterialTheme.colorScheme.primaryContainer
                            } else {
                                MaterialTheme.colorScheme.tertiaryContainer
                            }
                        ) {
                            Text(
                                if (group.confidence == "exact") "摘要精确" else "同名同大",
                                style = MaterialTheme.typography.labelSmall,
                                modifier = Modifier.padding(horizontal = 6.dp, vertical = 2.dp)
                            )
                        }
                        if (group.crossDrive) {
                            Surface(
                                shape = RoundedCornerShape(6.dp),
                                color = MaterialTheme.colorScheme.secondaryContainer
                            ) {
                                Text(
                                    "跨盘重复",
                                    style = MaterialTheme.typography.labelSmall,
                                    modifier = Modifier.padding(horizontal = 6.dp, vertical = 2.dp)
                                )
                            }
                        }
                        Text(
                            "${group.files.size} 份 · 单份 ${formatByteSize(group.size)} · 可释放 ${formatByteSize(group.reclaimableBytes)}",
                            style = MaterialTheme.typography.labelSmall.merge(TabularNumberStyle),
                            color = MaterialTheme.colorScheme.onSurfaceVariant
                        )
                    }
                }
            }
            Spacer(modifier = Modifier.height(6.dp))
            group.files.forEachIndexed { idx, file ->
                if (idx > 0) HorizontalDivider(color = MaterialTheme.colorScheme.outlineVariant)
                val key = dedupeFileKey(file.driveId, file.path)
                val checked = key in selectedKeys
                Row(
                    modifier = Modifier
                        .fillMaxWidth()
                        .clickable(enabled = file.canDelete) { onToggle(key) }
                        .padding(vertical = 6.dp),
                    verticalAlignment = Alignment.CenterVertically
                ) {
                    Checkbox(
                        checked = checked,
                        enabled = file.canDelete,
                        onCheckedChange = { onToggle(key) }
                    )
                    Column(modifier = Modifier.weight(1f)) {
                        Row(
                            horizontalArrangement = Arrangement.spacedBy(6.dp),
                            verticalAlignment = Alignment.CenterVertically
                        ) {
                            Text(
                                file.driveName.ifBlank { file.driveTitle },
                                style = MaterialTheme.typography.labelMedium,
                                fontWeight = FontWeight.Medium
                            )
                            if (file.modTime > 0L) {
                                Text(
                                    formatRelativeTime(file.modTime),
                                    style = MaterialTheme.typography.labelSmall,
                                    color = MaterialTheme.colorScheme.onSurfaceVariant
                                )
                            }
                        }
                        Text(
                            file.path,
                            style = MaterialTheme.typography.bodySmall,
                            color = MaterialTheme.colorScheme.onSurfaceVariant,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis
                        )
                        if (!file.canDelete && file.deleteDisabledReason.isNotBlank()) {
                            Text(
                                file.deleteDisabledReason,
                                style = MaterialTheme.typography.labelSmall,
                                color = MaterialTheme.colorScheme.error
                            )
                        }
                    }
                }
            }
        }
    }
}

@Composable
private fun ErrorBanner(message: String) {
    Surface(
        shape = RoundedCornerShape(12.dp),
        color = MaterialTheme.colorScheme.errorContainer,
        modifier = Modifier.fillMaxWidth()
    ) {
        Row(
            modifier = Modifier.padding(12.dp),
            verticalAlignment = Alignment.CenterVertically
        ) {
            Icon(
                Icons.Outlined.WarningAmber,
                contentDescription = null,
                tint = MaterialTheme.colorScheme.onErrorContainer,
                modifier = Modifier.size(18.dp)
            )
            Spacer(modifier = Modifier.width(8.dp))
            Text(
                message,
                style = MaterialTheme.typography.bodySmall,
                color = MaterialTheme.colorScheme.onErrorContainer
            )
        }
    }
}
