package io.rockpan.app.ui.screens.tools

import android.content.Context
import android.net.Uri
import android.provider.OpenableColumns
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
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
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.outlined.ArrowBack
import androidx.compose.material.icons.outlined.Archive
import androidx.compose.material.icons.outlined.CheckCircle
import androidx.compose.material.icons.outlined.FileDownload
import androidx.compose.material.icons.outlined.FileUpload
import androidx.compose.material.icons.outlined.Visibility
import androidx.compose.material.icons.outlined.VisibilityOff
import androidx.compose.material.icons.outlined.WarningAmber
import androidx.compose.material3.Button
import androidx.compose.material3.Card
import androidx.compose.material3.CardDefaults
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.SegmentedButton
import androidx.compose.material3.SegmentedButtonDefaults
import androidx.compose.material3.SingleChoiceSegmentedButtonRow
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.PasswordVisualTransformation
import androidx.compose.ui.text.input.VisualTransformation
import androidx.compose.ui.unit.dp
import io.rockpan.app.data.api.RockPanApiClient
import io.rockpan.app.data.api.RockPanApiException
import io.rockpan.app.data.model.MigrationImportSummaryDto
import io.rockpan.app.ui.theme.TabularNumberStyle
import io.rockpan.app.utils.formatByteSize
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import java.io.ByteArrayOutputStream
import java.text.SimpleDateFormat
import java.util.Date
import java.util.Locale

/**
 * .rpbak 加密配置迁移包导出与导入中心（A3-08）：
 * 零额外存储权限，使用系统 SAF 文档选择器完成导出落盘与导入恢复。
 */
@OptIn(ExperimentalMaterial3Api::class, ExperimentalLayoutApi::class)
@Composable
fun MigrationBackupScreen(
    apiClient: RockPanApiClient,
    onBack: () -> Unit,
    onVaultLocked: () -> Unit,
    onDrivesMutated: () -> Unit,
    onFeedback: (String) -> Unit,
    showBackButton: Boolean = true,
    modifier: Modifier = Modifier
) {
    val context = LocalContext.current
    val scope = rememberCoroutineScope()

    // 导出状态
    var exportPass by remember { mutableStateOf("") }
    var exportConfirm by remember { mutableStateOf("") }
    var showExportPass by remember { mutableStateOf(false) }
    var isExporting by remember { mutableStateOf(false) }
    var exportError by remember { mutableStateOf<String?>(null) }
    var exportDoneInfo by remember { mutableStateOf<String?>(null) }
    var pendingExportBytes by remember { mutableStateOf<ByteArray?>(null) }

    // 导入状态
    var selectedFileName by remember { mutableStateOf("") }
    var selectedFileBytes by remember { mutableStateOf<ByteArray?>(null) }
    var importPass by remember { mutableStateOf("") }
    var showImportPass by remember { mutableStateOf(false) }
    var conflictPolicy by remember { mutableStateOf("skip") }
    var isImporting by remember { mutableStateOf(false) }
    var importError by remember { mutableStateOf<String?>(null) }
    var importSummary by remember { mutableStateOf<MigrationImportSummaryDto?>(null) }

    DisposableEffect(Unit) {
        onDispose {
            pendingExportBytes?.fill(0)
            pendingExportBytes = null
            selectedFileBytes?.fill(0)
            selectedFileBytes = null
        }
    }

    val createDocLauncher = rememberLauncherForActivityResult(
        contract = ActivityResultContracts.CreateDocument("application/octet-stream")
    ) { uri: Uri? ->
        val bytes = pendingExportBytes
        pendingExportBytes = null
        if (bytes == null) return@rememberLauncherForActivityResult
        if (uri == null) {
            bytes.fill(0)
            onFeedback("已取消保存迁移包")
            return@rememberLauncherForActivityResult
        }
        scope.launch {
            isExporting = true
            try {
                withContext(Dispatchers.IO) {
                    val out = context.contentResolver.openOutputStream(uri)
                        ?: throw IllegalStateException("无法打开目标文件进行写入")
                    out.use {
                        it.write(bytes)
                        it.flush()
                    }
                }
                val sizeLabel = formatByteSize(bytes.size.toLong())
                exportDoneInfo = "已成功导出加密迁移包（$sizeLabel）"
                exportPass = ""
                exportConfirm = ""
                exportError = null
                onFeedback("迁移包导出成功（$sizeLabel）")
            } catch (err: Exception) {
                exportError = err.message ?: "写入迁移包文件失败"
            } finally {
                bytes.fill(0)
                isExporting = false
            }
        }
    }

    val openDocLauncher = rememberLauncherForActivityResult(
        contract = ActivityResultContracts.OpenDocument()
    ) { uri: Uri? ->
        if (uri == null) return@rememberLauncherForActivityResult
        selectedFileBytes?.fill(0)
        selectedFileBytes = null
        importError = null
        importSummary = null
        scope.launch {
            try {
                val (name, data) = readMigrationFileWithLimit(context, uri)
                selectedFileName = name
                selectedFileBytes = data
            } catch (err: Exception) {
                selectedFileName = ""
                importError = err.message ?: "读取迁移包文件失败"
            }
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
                Text("加密配置迁移 (.rpbak)", style = MaterialTheme.typography.titleLarge)
                Text(
                    "Argon2id + AES-256-GCM 跨设备全量安全备份与恢复",
                    style = MaterialTheme.typography.bodySmall,
                    color = MaterialTheme.colorScheme.onSurfaceVariant
                )
            }
        }

        LazyColumn(
            modifier = Modifier.weight(1f),
            contentPadding = PaddingValues(16.dp),
            verticalArrangement = Arrangement.spacedBy(14.dp)
        ) {
            // 导出卡片
            item {
                Card(
                    shape = RoundedCornerShape(20.dp),
                    colors = CardDefaults.cardColors(containerColor = MaterialTheme.colorScheme.surface)
                ) {
                    Column(
                        modifier = Modifier.padding(16.dp),
                        verticalArrangement = Arrangement.spacedBy(10.dp)
                    ) {
                        Row(verticalAlignment = Alignment.CenterVertically) {
                            Icon(Icons.Outlined.FileUpload, contentDescription = null, tint = MaterialTheme.colorScheme.primary)
                            Spacer(modifier = Modifier.width(8.dp))
                            Text("导出加密迁移包", style = MaterialTheme.typography.titleMedium)
                        }
                        Text(
                            "包含全部网盘账号、挂载配置、保险箱加密口令、备份与同步规则、合并池、自动化规则、代理及偏好设置。至少设置 12 位迁移密码。",
                            style = MaterialTheme.typography.bodySmall,
                            color = MaterialTheme.colorScheme.onSurfaceVariant
                        )
                        OutlinedTextField(
                            value = exportPass,
                            onValueChange = { exportPass = it },
                            label = { Text("迁移密码（至少 12 位）") },
                            visualTransformation = if (showExportPass) VisualTransformation.None else PasswordVisualTransformation(),
                            trailingIcon = {
                                IconButton(onClick = { showExportPass = !showExportPass }) {
                                    Icon(
                                        if (showExportPass) Icons.Outlined.VisibilityOff else Icons.Outlined.Visibility,
                                        contentDescription = if (showExportPass) "隐藏密码" else "显示密码"
                                    )
                                }
                            },
                            singleLine = true,
                            modifier = Modifier.fillMaxWidth()
                        )
                        OutlinedTextField(
                            value = exportConfirm,
                            onValueChange = { exportConfirm = it },
                            label = { Text("再次输入迁移密码") },
                            visualTransformation = if (showExportPass) VisualTransformation.None else PasswordVisualTransformation(),
                            singleLine = true,
                            modifier = Modifier.fillMaxWidth()
                        )
                        if (exportError != null) {
                            MigrationErrorRow(exportError.orEmpty())
                        }
                        if (exportDoneInfo != null) {
                            Surface(
                                shape = RoundedCornerShape(10.dp),
                                color = MaterialTheme.colorScheme.secondaryContainer,
                                modifier = Modifier.fillMaxWidth()
                            ) {
                                Row(modifier = Modifier.padding(10.dp), verticalAlignment = Alignment.CenterVertically) {
                                    Icon(Icons.Outlined.CheckCircle, contentDescription = null, tint = MaterialTheme.colorScheme.onSecondaryContainer, modifier = Modifier.size(18.dp))
                                    Spacer(modifier = Modifier.width(8.dp))
                                    Text(exportDoneInfo.orEmpty(), style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSecondaryContainer)
                                }
                            }
                        }
                        Button(
                            onClick = {
                                val err = validateMigrationExportPassphrase(exportPass, exportConfirm)
                                if (err != null) {
                                    exportError = err
                                    return@Button
                                }
                                scope.launch {
                                    isExporting = true
                                    exportError = null
                                    exportDoneInfo = null
                                    runCatching { apiClient.exportMigrationBundle(exportPass) }
                                        .onSuccess { bytes ->
                                            pendingExportBytes?.fill(0)
                                            pendingExportBytes = bytes
                                            val dateTag = SimpleDateFormat("yyyyMMdd", Locale.US).format(Date())
                                            createDocLauncher.launch("rockpan-backup-$dateTag.rpbak")
                                        }
                                        .onFailure { t ->
                                            if (t is RockPanApiException && t.isVaultLocked) onVaultLocked()
                                            else exportError = t.message ?: "生成迁移包失败"
                                        }
                                    isExporting = false
                                }
                            },
                            enabled = !isExporting,
                            modifier = Modifier.fillMaxWidth()
                        ) {
                            if (isExporting) {
                                CircularProgressIndicator(modifier = Modifier.size(16.dp), strokeWidth = 2.dp)
                            } else {
                                Text("导出并保存 .rpbak")
                            }
                        }
                    }
                }
            }

            // 导入卡片
            item {
                Card(
                    shape = RoundedCornerShape(20.dp),
                    colors = CardDefaults.cardColors(containerColor = MaterialTheme.colorScheme.surface)
                ) {
                    Column(
                        modifier = Modifier.padding(16.dp),
                        verticalArrangement = Arrangement.spacedBy(10.dp)
                    ) {
                        Row(verticalAlignment = Alignment.CenterVertically) {
                            Icon(Icons.Outlined.FileDownload, contentDescription = null, tint = MaterialTheme.colorScheme.primary)
                            Spacer(modifier = Modifier.width(8.dp))
                            Text("导入恢复迁移包", style = MaterialTheme.typography.titleMedium)
                        }
                        OutlinedButton(
                            onClick = { openDocLauncher.launch(arrayOf("*/*")) },
                            modifier = Modifier.fillMaxWidth()
                        ) {
                            Icon(Icons.Outlined.Archive, contentDescription = null, modifier = Modifier.size(18.dp))
                            Spacer(modifier = Modifier.width(6.dp))
                            val btnText = if (selectedFileBytes != null) {
                                "$selectedFileName (${formatByteSize(selectedFileBytes!!.size.toLong())})"
                            } else {
                                "选择 .rpbak 文件"
                            }
                            Text(btnText, maxLines = 1)
                        }
                        OutlinedTextField(
                            value = importPass,
                            onValueChange = { importPass = it },
                            label = { Text("迁移密码（至少 12 位）") },
                            visualTransformation = if (showImportPass) VisualTransformation.None else PasswordVisualTransformation(),
                            trailingIcon = {
                                IconButton(onClick = { showImportPass = !showImportPass }) {
                                    Icon(
                                        if (showImportPass) Icons.Outlined.VisibilityOff else Icons.Outlined.Visibility,
                                        contentDescription = if (showImportPass) "隐藏密码" else "显示密码"
                                    )
                                }
                            },
                            singleLine = true,
                            modifier = Modifier.fillMaxWidth()
                        )
                        SingleChoiceSegmentedButtonRow(modifier = Modifier.fillMaxWidth()) {
                            SegmentedButton(
                                selected = conflictPolicy == "skip",
                                onClick = { conflictPolicy = "skip" },
                                shape = SegmentedButtonDefaults.itemShape(0, 2)
                            ) { Text("跳过已有账号") }
                            SegmentedButton(
                                selected = conflictPolicy == "overwrite",
                                onClick = { conflictPolicy = "overwrite" },
                                shape = SegmentedButtonDefaults.itemShape(1, 2)
                            ) { Text("覆盖更新") }
                        }
                        if (importError != null) {
                            MigrationErrorRow(importError.orEmpty())
                        }
                        Button(
                            onClick = {
                                val bytes = selectedFileBytes
                                val err = validateMigrationImportInput(bytes?.size?.toLong() ?: 0L, importPass)
                                if (err != null || bytes == null) {
                                    importError = err ?: "请选择 .rpbak 文件"
                                    return@Button
                                }
                                scope.launch {
                                    isImporting = true
                                    importError = null
                                    importSummary = null
                                    try {
                                        val summary = apiClient.importMigrationBundle(bytes, importPass, conflictPolicy)
                                        importSummary = summary
                                        importPass = ""
                                        selectedFileBytes?.fill(0)
                                        selectedFileBytes = null
                                        selectedFileName = ""
                                        onDrivesMutated()
                                        onFeedback("迁移包导入完成，已恢复 ${summary.accountsRestored} 个账号")
                                    } catch (t: Throwable) {
                                        if (t is RockPanApiException && t.isVaultLocked) onVaultLocked()
                                        else importError = t.message ?: "导入迁移包失败"
                                    } finally {
                                        isImporting = false
                                    }
                                }
                            },
                            enabled = !isImporting && selectedFileBytes != null,
                            modifier = Modifier.fillMaxWidth()
                        ) {
                            if (isImporting) {
                                CircularProgressIndicator(modifier = Modifier.size(16.dp), strokeWidth = 2.dp)
                            } else {
                                Text("导入并恢复配置")
                            }
                        }
                    }
                }
            }

            // 导入汇总卡
            val summary = importSummary
            if (summary != null) {
                item {
                    Card(
                        shape = RoundedCornerShape(20.dp),
                        colors = CardDefaults.cardColors(containerColor = MaterialTheme.colorScheme.secondaryContainer)
                    ) {
                        Column(
                            modifier = Modifier.padding(16.dp),
                            verticalArrangement = Arrangement.spacedBy(8.dp)
                        ) {
                            Text("恢复结果汇总", style = MaterialTheme.typography.titleMedium, fontWeight = FontWeight.SemiBold)
                            SummaryRow("冲突策略", if (summary.conflictPolicy == "overwrite") "覆盖更新" else "跳过已有")
                            SummaryRow("恢复账号", "${summary.accountsRestored} 个（跳过 ${summary.accountsSkipped}）")
                            SummaryRow("挂载配置", "${summary.mountsRestored} 项")
                            SummaryRow("备份规则", "${summary.backupsRestored} 条")
                            SummaryRow("双向同步规则", "${summary.syncPairsRestored} 条")
                            SummaryRow("多盘合并池", "${summary.unionPoolsRestored} 个")
                            SummaryRow("自动化规则", "${summary.autoRulesRestored} 条")
                            SummaryRow("回收站记录", "${summary.trashItemsRestored} 项")
                            SummaryRow("手机相册备份", if (summary.mobilePhotoBackupRestored) "已恢复" else "未包含")
                            SummaryRow("偏好设置", "${summary.prefsRestored} 项")
                            if (summary.vaultDomainsSealed.isNotEmpty()) {
                                Spacer(modifier = Modifier.height(2.dp))
                                Text("已重封凭据域", style = MaterialTheme.typography.labelMedium)
                                FlowRow(
                                    horizontalArrangement = Arrangement.spacedBy(6.dp),
                                    verticalArrangement = Arrangement.spacedBy(4.dp)
                                ) {
                                    summary.vaultDomainsSealed.forEach { d ->
                                        Surface(
                                            shape = RoundedCornerShape(6.dp),
                                            color = MaterialTheme.colorScheme.surface
                                        ) {
                                            Text(
                                                formatMigrationDomainLabel(d),
                                                style = MaterialTheme.typography.labelSmall,
                                                modifier = Modifier.padding(horizontal = 6.dp, vertical = 2.dp)
                                            )
                                        }
                                    }
                                }
                            }
                        }
                    }
                }
            }
        }
    }
}

private suspend fun readMigrationFileWithLimit(context: Context, uri: Uri): Pair<String, ByteArray> =
    withContext(Dispatchers.IO) {
        var displayName = "backup.rpbak"
        context.contentResolver.query(uri, arrayOf(OpenableColumns.DISPLAY_NAME, OpenableColumns.SIZE), null, null, null)?.use { c ->
            if (c.moveToFirst()) {
                val nIdx = c.getColumnIndex(OpenableColumns.DISPLAY_NAME)
                if (nIdx >= 0) {
                    val n = c.getString(nIdx)
                    if (!n.isNullOrBlank()) displayName = n
                }
                val sIdx = c.getColumnIndex(OpenableColumns.SIZE)
                if (sIdx >= 0 && !c.isNull(sIdx)) {
                    val sz = c.getLong(sIdx)
                    if (sz > MAX_MIGRATION_BUNDLE_BYTES) {
                        throw IllegalStateException("所选文件超出 32 MiB 上限")
                    }
                }
            }
        }
        val input = context.contentResolver.openInputStream(uri)
            ?: throw IllegalStateException("无法读取所选文件")
        val out = ByteArrayOutputStream()
        input.use { stream ->
            val buf = ByteArray(16 * 1024)
            var total = 0L
            while (true) {
                val n = stream.read(buf)
                if (n <= 0) break
                total += n
                if (total > MAX_MIGRATION_BUNDLE_BYTES) {
                    throw IllegalStateException("所选文件超出 32 MiB 上限")
                }
                out.write(buf, 0, n)
            }
        }
        val bytes = out.toByteArray()
        if (bytes.isEmpty()) throw IllegalStateException("所选文件内容为空")
        displayName to bytes
    }

@Composable
private fun SummaryRow(label: String, value: String) {
    Row(modifier = Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween) {
        Text(label, style = MaterialTheme.typography.bodySmall)
        Text(value, style = MaterialTheme.typography.bodySmall.merge(TabularNumberStyle), fontWeight = FontWeight.Medium)
    }
}

@Composable
private fun MigrationErrorRow(message: String) {
    Surface(
        shape = RoundedCornerShape(10.dp),
        color = MaterialTheme.colorScheme.errorContainer,
        modifier = Modifier.fillMaxWidth()
    ) {
        Row(modifier = Modifier.padding(10.dp), verticalAlignment = Alignment.CenterVertically) {
            Icon(Icons.Outlined.WarningAmber, contentDescription = null, tint = MaterialTheme.colorScheme.onErrorContainer, modifier = Modifier.size(16.dp))
            Spacer(modifier = Modifier.width(6.dp))
            Text(message, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onErrorContainer)
        }
    }
}
