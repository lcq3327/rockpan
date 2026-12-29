package io.rockpan.app.ui.screens.profile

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
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.outlined.ArrowBack
import androidx.compose.material.icons.outlined.ChevronRight
import androidx.compose.material.icons.outlined.DeleteOutline
import androidx.compose.material.icons.outlined.NetworkCheck
import androidx.compose.material.icons.outlined.Refresh
import androidx.compose.material.icons.outlined.Tune
import androidx.compose.material3.Button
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
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.input.PasswordVisualTransformation
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import io.rockpan.app.data.model.DriveEntityDto
import io.rockpan.app.data.model.GlobalProxyUpdateRequest
import io.rockpan.app.data.model.PatchDriveSettingsRequest
import io.rockpan.app.data.model.ProxyTestRequest
import io.rockpan.app.ui.theme.TabularNumberStyle

@OptIn(ExperimentalLayoutApi::class)
@Composable
internal fun ProxyAndDrivesSubScreen(
    state: ProfileUiState,
    drives: List<DriveEntityDto>,
    viewModel: ProfileViewModel,
    onBack: () -> Unit,
    showBackButton: Boolean = true,
    modifier: Modifier = Modifier
) {
    val cfg = state.globalProxy
    var proxyEnabled by remember(cfg?.enabled) { mutableStateOf(cfg?.enabled ?: false) }
    var proxyType by remember(cfg?.type) { mutableStateOf(cfg?.type?.ifBlank { "http" } ?: "http") }
    var proxyHost by remember(cfg?.host) { mutableStateOf(cfg?.host.orEmpty()) }
    var proxyPort by remember(cfg?.port) { mutableStateOf(cfg?.port?.takeIf { it > 0 }?.toString().orEmpty()) }
    var proxyUser by remember(cfg?.username) { mutableStateOf(cfg?.username.orEmpty()) }
    var proxyPass by remember { mutableStateOf("") }
    var clearPass by remember { mutableStateOf(false) }

    var editingDrive by remember { mutableStateOf<DriveEntityDto?>(null) }
    val manageableDrives = remember(drives) { drives.filter { !it.isUnionPool && !it.isTempShare } }

    LazyColumn(
        modifier = modifier.fillMaxSize(),
        contentPadding = PaddingValues(16.dp),
        verticalArrangement = Arrangement.spacedBy(12.dp)
    ) {
        item {
            Row(
                modifier = Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.SpaceBetween
            ) {
                Row(verticalAlignment = Alignment.CenterVertically) {
                    if (showBackButton) {
                        IconButton(onClick = onBack) {
                            Icon(Icons.AutoMirrored.Outlined.ArrowBack, contentDescription = "返回")
                        }
                    }
                    Text("代理路由与单盘设置", style = MaterialTheme.typography.titleLarge)
                }
                IconButton(onClick = { viewModel.refreshProxyAndVfsSettings() }) {
                    Icon(Icons.Outlined.Refresh, contentDescription = "刷新配置")
                }
            }
        }

        // 全局云端删除保护开关
        item {
            Card(
                shape = RoundedCornerShape(18.dp),
                colors = CardDefaults.cardColors(containerColor = MaterialTheme.colorScheme.surface)
            ) {
                Row(
                    modifier = Modifier
                        .fillMaxWidth()
                        .padding(16.dp),
                    verticalAlignment = Alignment.CenterVertically
                ) {
                    Icon(
                        Icons.Outlined.DeleteOutline,
                        contentDescription = null,
                        tint = if (state.vfsAllowDelete) MaterialTheme.colorScheme.error else MaterialTheme.colorScheme.primary
                    )
                    Spacer(modifier = Modifier.width(12.dp))
                    Column(modifier = Modifier.weight(1f)) {
                        Text("允许云端删除与彻底清空回收站", style = MaterialTheme.typography.titleSmall)
                        Text(
                            "关闭时阻止文件删除及回收站不可逆清空，建议日常保持关闭。",
                            style = MaterialTheme.typography.bodySmall,
                            color = MaterialTheme.colorScheme.onSurfaceVariant
                        )
                    }
                    Spacer(modifier = Modifier.width(8.dp))
                    Switch(
                        checked = state.vfsAllowDelete,
                        onCheckedChange = { viewModel.toggleVfsAllowDelete(it) }
                    )
                }
            }
        }

        // 全局代理配置卡
        item {
            Card(
                shape = RoundedCornerShape(18.dp),
                colors = CardDefaults.cardColors(containerColor = MaterialTheme.colorScheme.surface)
            ) {
                Column(
                    modifier = Modifier.padding(16.dp),
                    verticalArrangement = Arrangement.spacedBy(10.dp)
                ) {
                    Row(
                        modifier = Modifier.fillMaxWidth(),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.SpaceBetween
                    ) {
                        Column(modifier = Modifier.weight(1f)) {
                            Text("全局出站代理", style = MaterialTheme.typography.titleMedium)
                            val eff = cfg?.effectiveUrl.orEmpty()
                            if (eff.isNotBlank()) {
                                Text(
                                    "当前生效：$eff",
                                    style = MaterialTheme.typography.labelSmall,
                                    color = MaterialTheme.colorScheme.onSurfaceVariant
                                )
                            }
                        }
                        Switch(checked = proxyEnabled, onCheckedChange = { proxyEnabled = it })
                    }

                    FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        listOf("http", "https", "socks5", "socks5h").forEach { proto ->
                            FilterChip(
                                selected = proxyType.equals(proto, ignoreCase = true),
                                onClick = { proxyType = proto },
                                label = { Text(proto.uppercase()) }
                            )
                        }
                    }

                    Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        OutlinedTextField(
                            value = proxyHost,
                            onValueChange = { proxyHost = it },
                            label = { Text("代理主机 / IP") },
                            singleLine = true,
                            modifier = Modifier.weight(1.7f)
                        )
                        OutlinedTextField(
                            value = proxyPort,
                            onValueChange = { proxyPort = it.filter(Char::isDigit).take(5) },
                            label = { Text("端口") },
                            singleLine = true,
                            keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Number),
                            modifier = Modifier.weight(1f)
                        )
                    }

                    OutlinedTextField(
                        value = proxyUser,
                        onValueChange = { proxyUser = it },
                        label = { Text("用户名（可选）") },
                        singleLine = true,
                        modifier = Modifier.fillMaxWidth()
                    )

                    OutlinedTextField(
                        value = proxyPass,
                        onValueChange = {
                            proxyPass = it
                            if (it.isNotEmpty()) clearPass = false
                        },
                        label = {
                            Text(
                                if (cfg?.hasAuthPass == true && !clearPass) "认证口令（已加密保存，留空保持不变）"
                                else "认证口令（可选）"
                            )
                        },
                        visualTransformation = PasswordVisualTransformation(),
                        singleLine = true,
                        modifier = Modifier.fillMaxWidth()
                    )

                    if (cfg?.hasAuthPass == true && !clearPass) {
                        TextButton(onClick = { clearPass = true }) {
                            Text("保存时清除已存代理口令")
                        }
                    }

                    val testRes = state.proxyTestResult
                    if (testRes != null) {
                        Surface(
                            shape = RoundedCornerShape(10.dp),
                            color = if (testRes.reachable) {
                                MaterialTheme.colorScheme.tertiaryContainer
                            } else {
                                MaterialTheme.colorScheme.errorContainer
                            },
                            modifier = Modifier.fillMaxWidth()
                        ) {
                            Text(
                                text = testRes.message,
                                style = MaterialTheme.typography.bodySmall.merge(TabularNumberStyle),
                                color = if (testRes.reachable) {
                                    MaterialTheme.colorScheme.onTertiaryContainer
                                } else {
                                    MaterialTheme.colorScheme.onErrorContainer
                                },
                                modifier = Modifier.padding(10.dp)
                            )
                        }
                    }

                    Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        OutlinedButton(
                            enabled = !state.isTestingProxy,
                            onClick = {
                                viewModel.testGlobalProxy(
                                    ProxyTestRequest(
                                        type = proxyType,
                                        host = proxyHost.trim(),
                                        port = proxyPort.toIntOrNull() ?: 0,
                                        username = proxyUser.trim(),
                                        authPass = proxyPass
                                    )
                                )
                            },
                            modifier = Modifier.weight(1f)
                        ) {
                            if (state.isTestingProxy) {
                                CircularProgressIndicator(strokeWidth = 2.dp, modifier = Modifier.size(16.dp))
                            } else {
                                Icon(Icons.Outlined.NetworkCheck, contentDescription = null, modifier = Modifier.size(18.dp))
                            }
                            Spacer(modifier = Modifier.width(6.dp))
                            Text("测试连通")
                        }
                        Button(
                            enabled = !state.isSavingProxy,
                            onClick = {
                                viewModel.saveGlobalProxy(
                                    req = GlobalProxyUpdateRequest(
                                        enabled = proxyEnabled,
                                        type = proxyType,
                                        host = proxyHost.trim(),
                                        port = proxyPort.toIntOrNull() ?: 0,
                                        username = proxyUser.trim(),
                                        authPass = proxyPass,
                                        clearAuthPass = clearPass
                                    ),
                                    onSaved = {
                                        proxyPass = ""
                                        clearPass = false
                                    }
                                )
                            },
                            modifier = Modifier.weight(1f)
                        ) {
                            Text("保存全局代理")
                        }
                    }
                }
            }
        }

        // 单盘高级设置列表
        item {
            Text(
                "单盘高级设置与独立代理（${manageableDrives.size}）",
                style = MaterialTheme.typography.titleSmall,
                color = MaterialTheme.colorScheme.onSurfaceVariant
            )
        }
        if (manageableDrives.isEmpty()) {
            item {
                Text(
                    "暂无可配置的网盘账号。",
                    style = MaterialTheme.typography.bodySmall,
                    color = MaterialTheme.colorScheme.onSurfaceVariant
                )
            }
        } else {
            items(manageableDrives, key = { it.id }) { drive ->
                val routeHint = cfg?.drives?.firstOrNull { it.driveId == drive.id }
                val effectiveMode = routeHint?.proxyMode?.ifBlank { drive.proxyMode } ?: drive.proxyMode.ifBlank { "direct" }
                Card(
                    shape = RoundedCornerShape(16.dp),
                    colors = CardDefaults.cardColors(containerColor = MaterialTheme.colorScheme.surface),
                    modifier = Modifier
                        .fillMaxWidth()
                        .clickable { editingDrive = drive }
                ) {
                    Row(
                        modifier = Modifier
                            .fillMaxWidth()
                            .padding(14.dp),
                        verticalAlignment = Alignment.CenterVertically
                    ) {
                        Icon(Icons.Outlined.Tune, contentDescription = null, tint = MaterialTheme.colorScheme.primary)
                        Spacer(modifier = Modifier.width(12.dp))
                        Column(modifier = Modifier.weight(1f)) {
                            Text(
                                text = drive.name.ifBlank { drive.driverTitle.ifBlank { drive.driver } },
                                style = MaterialTheme.typography.titleSmall,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis
                            )
                            Text(
                                text = buildString {
                                    append(profilePresetLabel(drive.profile))
                                    append(" · ")
                                    append(proxyModeLabel(effectiveMode))
                                    if (drive.readOnly) append(" · 只读")
                                    if (drive.autoMount) append(" · 自动挂载")
                                },
                                style = MaterialTheme.typography.bodySmall,
                                color = MaterialTheme.colorScheme.onSurfaceVariant
                            )
                        }
                        Icon(Icons.Outlined.ChevronRight, contentDescription = null)
                    }
                }
            }
        }
        item { Spacer(modifier = Modifier.height(12.dp)) }
    }

    val targetDrive = editingDrive
    if (targetDrive != null) {
        DriveAdvancedSettingsSheet(
            drive = targetDrive,
            isSaving = state.isSavingDriveSettings,
            onDismiss = { editingDrive = null },
            onSave = { req ->
                viewModel.patchDriveSettings(targetDrive.id, req) {
                    editingDrive = null
                }
            }
        )
    }
}

@OptIn(ExperimentalMaterial3Api::class, ExperimentalLayoutApi::class)
@Composable
private fun DriveAdvancedSettingsSheet(
    drive: DriveEntityDto,
    isSaving: Boolean,
    onDismiss: () -> Unit,
    onSave: (PatchDriveSettingsRequest) -> Unit
) {
    val sheetState = rememberModalBottomSheetState(skipPartiallyExpanded = true)
    var name by remember(drive.id) { mutableStateOf(drive.name) }
    var autoMount by remember(drive.id) { mutableStateOf(drive.autoMount) }
    var readOnly by remember(drive.id) { mutableStateOf(drive.readOnly) }
    var profile by remember(drive.id) { mutableStateOf(drive.profile.ifBlank { "stream" }) }
    var linkMode by remember(drive.id) { mutableStateOf(drive.linkMode.ifBlank { "auto" }) }
    var proxyMode by remember(drive.id) { mutableStateOf(drive.proxyMode.ifBlank { "direct" }) }
    var customProxy by remember(drive.id) { mutableStateOf(drive.proxy) }

    ModalBottomSheet(
        onDismissRequest = onDismiss,
        sheetState = sheetState
    ) {
        Column(
            modifier = Modifier
                .fillMaxWidth()
                .verticalScroll(rememberScrollState())
                .padding(horizontal = 20.dp)
                .padding(bottom = 28.dp),
            verticalArrangement = Arrangement.spacedBy(12.dp)
        ) {
            Text(
                text = "高级设置 · ${drive.driverTitle.ifBlank { drive.driver }}",
                style = MaterialTheme.typography.titleLarge
            )
            OutlinedTextField(
                value = name,
                onValueChange = { name = it },
                label = { Text("网盘名称") },
                singleLine = true,
                modifier = Modifier.fillMaxWidth()
            )
            Row(
                modifier = Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.SpaceBetween,
                verticalAlignment = Alignment.CenterVertically
            ) {
                Text("启动后自动挂载", style = MaterialTheme.typography.bodyMedium)
                Switch(checked = autoMount, onCheckedChange = { autoMount = it })
            }
            Row(
                modifier = Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.SpaceBetween,
                verticalAlignment = Alignment.CenterVertically
            ) {
                Text("只读保护模式", style = MaterialTheme.typography.bodyMedium)
                Switch(checked = readOnly, onCheckedChange = { readOnly = it })
            }

            HorizontalDivider()
            Text("场景优化预设", style = MaterialTheme.typography.labelLarge)
            FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                listOf("stream", "docs", "obsidian", "backup", "transfer").forEach { key ->
                    FilterChip(
                        selected = profile == key,
                        onClick = {
                            profile = key
                            if (key == "obsidian") linkMode = "proxy"
                        },
                        label = { Text(profilePresetLabel(key)) }
                    )
                }
            }

            Text("流传输模式", style = MaterialTheme.typography.labelLarge)
            FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                listOf("auto" to "自动", "redirect" to "302 直链", "proxy" to "本机中继").forEach { (key, label) ->
                    FilterChip(
                        selected = linkMode == key,
                        enabled = !(profile == "obsidian" && key != "proxy"),
                        onClick = { linkMode = key },
                        label = { Text(label) }
                    )
                }
            }

            HorizontalDivider()
            Text("代理路由模式", style = MaterialTheme.typography.labelLarge)
            FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                listOf("direct", "global", "custom").forEach { key ->
                    FilterChip(
                        selected = proxyMode == key,
                        onClick = { proxyMode = key },
                        label = { Text(proxyModeLabel(key)) }
                    )
                }
            }
            if (proxyMode == "custom") {
                OutlinedTextField(
                    value = customProxy,
                    onValueChange = { customProxy = it },
                    label = { Text("独立代理地址（如 socks5://127.0.0.1:7890）") },
                    singleLine = true,
                    modifier = Modifier.fillMaxWidth()
                )
            }

            Row(horizontalArrangement = Arrangement.spacedBy(10.dp)) {
                OutlinedButton(onClick = onDismiss, modifier = Modifier.weight(1f)) {
                    Text("取消")
                }
                Button(
                    enabled = !isSaving && name.trim().isNotEmpty() && (proxyMode != "custom" || customProxy.trim().isNotEmpty()),
                    onClick = {
                        onSave(
                            PatchDriveSettingsRequest(
                                name = name.trim(),
                                autoMount = autoMount,
                                readOnly = readOnly,
                                profile = profile,
                                linkMode = if (profile == "obsidian") "proxy" else linkMode,
                                proxy = if (proxyMode == "custom") customProxy.trim() else if (drive.proxy.isNotBlank()) drive.proxy else null,
                                proxyMode = proxyMode
                            )
                        )
                    },
                    modifier = Modifier.weight(1f)
                ) {
                    if (isSaving) {
                        CircularProgressIndicator(
                            color = MaterialTheme.colorScheme.onPrimary,
                            strokeWidth = 2.dp,
                            modifier = Modifier.size(16.dp)
                        )
                        Spacer(modifier = Modifier.width(6.dp))
                    }
                    Text("保存设置")
                }
            }
        }
    }
}
