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
import androidx.compose.material.icons.outlined.Layers
import androidx.compose.material.icons.outlined.Remove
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
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import io.rockpan.app.data.api.RockPanApiClient
import io.rockpan.app.data.api.RockPanApiException
import io.rockpan.app.data.model.DriveEntityDto
import io.rockpan.app.data.model.UnionMemberDto
import io.rockpan.app.data.model.UnionPoolDto
import io.rockpan.app.data.model.UnionPoolUpsertRequest
import io.rockpan.app.ui.components.RockPanEmptyView
import io.rockpan.app.ui.components.RockPanLoadingView
import io.rockpan.app.ui.screens.files.FolderPickerSheet
import kotlinx.coroutines.launch

/**
 * 多盘合并池编排（A3-07）：
 * 查看/新建/编辑/删除多盘合并池，配置成员目录、优先级、只读标志与读写分配策略。
 */
@OptIn(ExperimentalMaterial3Api::class, ExperimentalLayoutApi::class)
@Composable
fun UnionPoolsScreen(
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
    val driveLabelMap = remember(drives) {
        drives.associate { it.id to it.name.ifBlank { it.driverTitle.ifBlank { it.id } } }
    }

    var pools by remember { mutableStateOf<List<UnionPoolDto>>(emptyList()) }
    var isLoading by remember { mutableStateOf(false) }
    var isBusy by remember { mutableStateOf(false) }
    var errorMessage by remember { mutableStateOf<String?>(null) }

    var editingPool by remember { mutableStateOf<UnionPoolDto?>(null) }
    var showEditor by remember { mutableStateOf(false) }
    var pendingDelete by remember { mutableStateOf<UnionPoolDto?>(null) }

    fun handleErr(err: Throwable) {
        if (err is RockPanApiException && err.isVaultLocked) onVaultLocked()
        else errorMessage = err.message ?: "操作失败"
    }

    suspend fun loadPools() {
        isLoading = true
        errorMessage = null
        runCatching { apiClient.listUnionPools() }
            .onSuccess { pools = it.pools }
            .onFailure { handleErr(it) }
        isLoading = false
    }

    LaunchedEffect(apiClient) { loadPools() }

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
                Text("多盘合并池编排", style = MaterialTheme.typography.titleLarge)
                Text(
                    "把多个非加密网盘聚合为单一虚拟目录池",
                    style = MaterialTheme.typography.bodySmall,
                    color = MaterialTheme.colorScheme.onSurfaceVariant
                )
            }
            Button(
                onClick = {
                    editingPool = null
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
            isLoading && pools.isEmpty() -> RockPanLoadingView(message = "正在读取合并池配置...")
            pools.isEmpty() -> RockPanEmptyView(
                title = "暂无多盘合并池",
                subtitle = "点击右上角「新建」把多个网盘容量聚合到一起浏览与写入",
                icon = Icons.Outlined.Layers
            )
            else -> LazyColumn(
                modifier = Modifier.weight(1f),
                contentPadding = PaddingValues(16.dp),
                verticalArrangement = Arrangement.spacedBy(12.dp)
            ) {
                items(pools, key = { it.id }) { pool ->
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
                                    Text(pool.name, style = MaterialTheme.typography.titleMedium)
                                    Text(
                                        "${pool.members.size} 个成员网盘",
                                        style = MaterialTheme.typography.bodySmall,
                                        color = MaterialTheme.colorScheme.onSurfaceVariant
                                    )
                                }
                                Switch(
                                    checked = pool.enabled,
                                    enabled = !isBusy,
                                    onCheckedChange = { checked ->
                                        scope.launch {
                                            isBusy = true
                                            runCatching { apiClient.toggleUnionPool(pool.id, checked) }
                                                .onSuccess { updated ->
                                                    pools = pools.map { if (it.id == pool.id) updated else it }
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
                                PoolBadge("写：${unionWritePolicyLabel(pool.writePolicy)}")
                                PoolBadge("读：${unionReadPolicyLabel(pool.readPolicy)}")
                            }
                            Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
                                pool.members.forEach { m ->
                                    val label = driveLabelMap[m.accountId] ?: m.accountId
                                    Text(
                                        "• $label (${m.rootPath.ifBlank { "/" }}) · 优先级 ${m.priority}" + if (m.readOnly) " · 只读" else "",
                                        style = MaterialTheme.typography.bodySmall,
                                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                                        maxLines = 1,
                                        overflow = TextOverflow.Ellipsis
                                    )
                                }
                            }
                            Row(modifier = Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.End) {
                                TextButton(onClick = {
                                    editingPool = pool
                                    showEditor = true
                                }) {
                                    Icon(Icons.Outlined.Edit, contentDescription = null, modifier = Modifier.size(16.dp))
                                    Spacer(modifier = Modifier.width(4.dp))
                                    Text("编辑")
                                }
                                TextButton(
                                    onClick = { pendingDelete = pool },
                                    colors = ButtonDefaults.textButtonColors(contentColor = MaterialTheme.colorScheme.error)
                                ) {
                                    Icon(Icons.Outlined.DeleteOutline, contentDescription = null, modifier = Modifier.size(16.dp))
                                    Spacer(modifier = Modifier.width(4.dp))
                                    Text("删除")
                                }
                            }
                        }
                    }
                }
            }
        }
    }

    if (showEditor) {
        UnionPoolEditorSheet(
            initial = editingPool,
            drives = drives,
            apiClient = apiClient,
            onDismiss = { showEditor = false },
            onVaultLocked = onVaultLocked,
            onSaved = {
                showEditor = false
                scope.launch { loadPools() }
                onDataMutated()
                onFeedback(if (editingPool == null) "已创建合并池，首页与文件页将同步显示" else "已更新合并池配置")
            }
        )
    }

    val deleting = pendingDelete
    if (deleting != null) {
        AlertDialog(
            onDismissRequest = { pendingDelete = null },
            title = { Text("删除多盘合并池") },
            text = { Text("确认删除合并池「${deleting.name}」吗？成员网盘内的实际文件不会被删除。") },
            confirmButton = {
                TextButton(
                    onClick = {
                        scope.launch {
                            pendingDelete = null
                            isBusy = true
                            runCatching { apiClient.deleteUnionPool(deleting.id) }
                                .onSuccess {
                                    pools = pools.filterNot { it.id == deleting.id }
                                    onDataMutated()
                                    onFeedback("已删除合并池")
                                }
                                .onFailure { handleErr(it) }
                            isBusy = false
                        }
                    },
                    colors = ButtonDefaults.textButtonColors(contentColor = MaterialTheme.colorScheme.error)
                ) { Text("删除合并池") }
            },
            dismissButton = {
                TextButton(onClick = { pendingDelete = null }) { Text("取消") }
            }
        )
    }
}

@OptIn(ExperimentalMaterial3Api::class, ExperimentalLayoutApi::class)
@Composable
private fun UnionPoolEditorSheet(
    initial: UnionPoolDto?,
    drives: List<DriveEntityDto>,
    apiClient: RockPanApiClient,
    onDismiss: () -> Unit,
    onVaultLocked: () -> Unit,
    onSaved: () -> Unit
) {
    val sheetState = rememberModalBottomSheetState(skipPartiallyExpanded = true)
    val scope = rememberCoroutineScope()
    val eligibleDrives = remember(drives) { eligibleUnionMemberDrives(drives) }
    val driveLabelMap = remember(drives) {
        drives.associate { it.id to it.name.ifBlank { it.driverTitle.ifBlank { it.id } } }
    }

    var name by remember { mutableStateOf(initial?.name.orEmpty()) }
    var writePolicy by remember { mutableStateOf(initial?.writePolicy ?: "most_free") }
    var readPolicy by remember { mutableStateOf(initial?.readPolicy ?: "all_merge") }
    var members by remember { mutableStateOf(initial?.members.orEmpty()) }
    var showAddMemberPicker by remember { mutableStateOf(false) }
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
            Text(if (initial == null) "新建多盘合并池" else "编辑多盘合并池", style = MaterialTheme.typography.titleLarge)

            OutlinedTextField(
                value = name,
                onValueChange = { name = it },
                label = { Text("合并池名称（例如 影音总池）") },
                singleLine = true,
                modifier = Modifier.fillMaxWidth()
            )

            Text("写入分配策略", style = MaterialTheme.typography.labelMedium, color = MaterialTheme.colorScheme.onSurfaceVariant)
            FlowRow(horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                listOf("most_free", "first_fit", "round_robin").forEach { p ->
                    FilterChip(
                        selected = writePolicy == p,
                        onClick = { writePolicy = p },
                        label = { Text(unionWritePolicyLabel(p)) }
                    )
                }
            }

            Text("读取合并策略", style = MaterialTheme.typography.labelMedium, color = MaterialTheme.colorScheme.onSurfaceVariant)
            FlowRow(horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                listOf("all_merge", "first_found").forEach { p ->
                    FilterChip(
                        selected = readPolicy == p,
                        onClick = { readPolicy = p },
                        label = { Text(unionReadPolicyLabel(p)) }
                    )
                }
            }

            Row(
                modifier = Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.SpaceBetween,
                verticalAlignment = Alignment.CenterVertically
            ) {
                Text("成员网盘（建议添加 ≥2 个）", style = MaterialTheme.typography.titleSmall)
                OutlinedButton(
                    onClick = { showAddMemberPicker = true },
                    enabled = eligibleDrives.isNotEmpty()
                ) {
                    Icon(Icons.Outlined.Add, contentDescription = null, modifier = Modifier.size(16.dp))
                    Spacer(modifier = Modifier.width(4.dp))
                    Text("添加成员")
                }
            }

            if (eligibleDrives.isEmpty()) {
                Text(
                    "暂无可用成员网盘（临时分享与整盘加密盘禁止加入合并池）",
                    style = MaterialTheme.typography.bodySmall,
                    color = MaterialTheme.colorScheme.error
                )
            }

            if (members.isNotEmpty()) {
                Surface(
                    shape = RoundedCornerShape(12.dp),
                    color = MaterialTheme.colorScheme.surfaceContainerLow,
                    modifier = Modifier.fillMaxWidth()
                ) {
                    Column {
                        members.forEachIndexed { idx, m ->
                            if (idx > 0) HorizontalDivider()
                            Column(modifier = Modifier.padding(10.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
                                Row(
                                    modifier = Modifier.fillMaxWidth(),
                                    horizontalArrangement = Arrangement.SpaceBetween,
                                    verticalAlignment = Alignment.CenterVertically
                                ) {
                                    Text(
                                        driveLabelMap[m.accountId] ?: m.accountId,
                                        style = MaterialTheme.typography.bodyMedium,
                                        fontWeight = FontWeight.Medium,
                                        modifier = Modifier.weight(1f)
                                    )
                                    IconButton(
                                        onClick = { members = members.filterIndexed { i, _ -> i != idx } },
                                        modifier = Modifier.size(32.dp)
                                    ) {
                                        Icon(Icons.Outlined.DeleteOutline, contentDescription = "移除成员", tint = MaterialTheme.colorScheme.error, modifier = Modifier.size(18.dp))
                                    }
                                }
                                Text(
                                    "根目录：${m.rootPath.ifBlank { "/" }}",
                                    style = MaterialTheme.typography.bodySmall,
                                    color = MaterialTheme.colorScheme.onSurfaceVariant
                                )
                                Row(
                                    modifier = Modifier.fillMaxWidth(),
                                    horizontalArrangement = Arrangement.SpaceBetween,
                                    verticalAlignment = Alignment.CenterVertically
                                ) {
                                    Row(verticalAlignment = Alignment.CenterVertically) {
                                        Text("优先级", style = MaterialTheme.typography.labelSmall)
                                        IconButton(
                                            onClick = {
                                                members = members.mapIndexed { i, cur ->
                                                    if (i == idx) cur.copy(priority = (cur.priority - 1).coerceAtLeast(0)) else cur
                                                }
                                            },
                                            modifier = Modifier.size(28.dp)
                                        ) {
                                            Icon(Icons.Outlined.Remove, contentDescription = "降低优先级", modifier = Modifier.size(16.dp))
                                        }
                                        Text("${m.priority}", style = MaterialTheme.typography.bodySmall)
                                        IconButton(
                                            onClick = {
                                                members = members.mapIndexed { i, cur ->
                                                    if (i == idx) cur.copy(priority = cur.priority + 1) else cur
                                                }
                                            },
                                            modifier = Modifier.size(28.dp)
                                        ) {
                                            Icon(Icons.Outlined.Add, contentDescription = "提高优先级", modifier = Modifier.size(16.dp))
                                        }
                                    }
                                    Row(verticalAlignment = Alignment.CenterVertically) {
                                        Text("仅读", style = MaterialTheme.typography.labelSmall)
                                        Spacer(modifier = Modifier.width(6.dp))
                                        Switch(
                                            checked = m.readOnly,
                                            onCheckedChange = { ro ->
                                                members = members.mapIndexed { i, cur ->
                                                    if (i == idx) cur.copy(readOnly = ro) else cur
                                                }
                                            }
                                        )
                                    }
                                }
                            }
                        }
                    }
                }
            }

            if (errorMsg != null) {
                Text(errorMsg.orEmpty(), style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.error)
            }

            Spacer(modifier = Modifier.height(4.dp))
            Button(
                onClick = {
                    val err = validateUnionPoolInput(name, members)
                    if (err != null) {
                        errorMsg = err
                        return@Button
                    }
                    scope.launch {
                        isSaving = true
                        errorMsg = null
                        val req = UnionPoolUpsertRequest(
                            name = name.trim(),
                            members = members,
                            writePolicy = writePolicy,
                            readPolicy = readPolicy,
                            enabled = initial?.enabled ?: true
                        )
                        runCatching {
                            if (initial == null) apiClient.createUnionPool(req)
                            else apiClient.patchUnionPool(initial.id, req)
                        }.onSuccess {
                            onSaved()
                        }.onFailure { t ->
                            if (t is RockPanApiException && t.isVaultLocked) onVaultLocked()
                            else errorMsg = t.message ?: "保存合并池失败"
                        }
                        isSaving = false
                    }
                },
                enabled = !isSaving,
                modifier = Modifier.fillMaxWidth()
            ) {
                if (isSaving) CircularProgressIndicator(modifier = Modifier.size(16.dp), strokeWidth = 2.dp)
                else Text(if (initial == null) "创建合并池" else "保存修改")
            }
        }
    }

    if (showAddMemberPicker) {
        FolderPickerSheet(
            apiClient = apiClient,
            drives = eligibleDrives,
            title = "选择成员网盘与根目录",
            confirmLabel = "添加为成员",
            initialDriveId = eligibleDrives.firstOrNull()?.id,
            initialPath = "/",
            isSubmitting = false,
            includeReadOnly = true,
            onConfirm = { dId, relDir ->
                val isReadOnlyDrive = eligibleDrives.firstOrNull { it.id == dId }?.readOnly == true
                members = members + UnionMemberDto(
                    accountId = dId,
                    rootPath = relDir.ifBlank { "/" },
                    priority = members.size,
                    readOnly = isReadOnlyDrive
                )
                showAddMemberPicker = false
            },
            onDismiss = { showAddMemberPicker = false }
        )
    }
}

@Composable
private fun PoolBadge(text: String) {
    Surface(
        shape = RoundedCornerShape(6.dp),
        color = MaterialTheme.colorScheme.secondaryContainer
    ) {
        Text(
            text = text,
            style = MaterialTheme.typography.labelSmall,
            color = MaterialTheme.colorScheme.onSecondaryContainer,
            modifier = Modifier.padding(horizontal = 6.dp, vertical = 2.dp)
        )
    }
}
