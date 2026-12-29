package io.rockpan.app.ui.screens.files

import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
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
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.outlined.CreateNewFolder
import androidx.compose.material.icons.outlined.Folder
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Button
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.FilterChip
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.ModalBottomSheet
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Surface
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
import io.rockpan.app.data.model.DriveEntityDto
import io.rockpan.app.data.model.DriveFileEntryDto
import io.rockpan.app.ui.theme.resolveDriveBrand
import kotlinx.coroutines.launch

@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun FolderPickerSheet(
    apiClient: RockPanApiClient,
    drives: List<DriveEntityDto>,
    title: String,
    confirmLabel: String,
    initialDriveId: String?,
    initialPath: String = "/",
    isSubmitting: Boolean,
    includeReadOnly: Boolean = false,
    onConfirm: (driveId: String, relDir: String) -> Unit,
    onDismiss: () -> Unit
) {
    val sheetState = rememberModalBottomSheetState(skipPartiallyExpanded = true)
    val scope = rememberCoroutineScope()
    val writableDrives = remember(drives, includeReadOnly) {
        drives.filter { !it.isTempShare && (includeReadOnly || !it.readOnly) }
    }

    var selectedDriveId by remember(initialDriveId, writableDrives) {
        mutableStateOf(
            writableDrives.firstOrNull { it.id == initialDriveId }?.id
                ?: writableDrives.firstOrNull()?.id
        )
    }
    var currentPath by remember { mutableStateOf(normalizeRelPath(initialPath)) }
    var folders by remember { mutableStateOf<List<DriveFileEntryDto>>(emptyList()) }
    var isLoading by remember { mutableStateOf(false) }
    var errorMsg by remember { mutableStateOf<String?>(null) }
    var showNewFolderDialog by remember { mutableStateOf(false) }
    var newFolderName by remember { mutableStateOf("") }

    fun loadDir(driveId: String, path: String) {
        scope.launch {
            isLoading = true
            errorMsg = null
            try {
                val resp = apiClient.listDriveFiles(driveId = driveId, path = path, sortBy = "name", order = "asc")
                folders = resp.entries.filter { it.isDir }
                currentPath = normalizeRelPath(resp.path)
            } catch (err: Exception) {
                errorMsg = err.message ?: "读取目标目录失败"
            } finally {
                isLoading = false
            }
        }
    }

    LaunchedEffect(selectedDriveId) {
        val dId = selectedDriveId ?: return@LaunchedEffect
        val startPath = if (dId == initialDriveId) normalizeRelPath(initialPath) else "/"
        loadDir(dId, startPath)
    }

    ModalBottomSheet(
        onDismissRequest = onDismiss,
        sheetState = sheetState
    ) {
        Column(
            modifier = Modifier
                .fillMaxWidth()
                .padding(horizontal = 16.dp)
                .padding(bottom = 24.dp)
        ) {
            Row(
                modifier = Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.SpaceBetween
            ) {
                Text(title, style = MaterialTheme.typography.titleLarge)
                if (selectedDriveId != null) {
                    IconButton(onClick = {
                        newFolderName = ""
                        showNewFolderDialog = true
                    }) {
                        Icon(Icons.Outlined.CreateNewFolder, contentDescription = "在此新建文件夹")
                    }
                }
            }

            if (writableDrives.isEmpty()) {
                Box(
                    modifier = Modifier
                        .fillMaxWidth()
                        .padding(vertical = 32.dp),
                    contentAlignment = Alignment.Center
                ) {
                    Text(
                        "当前没有可写入的目标网盘",
                        style = MaterialTheme.typography.bodyMedium,
                        color = MaterialTheme.colorScheme.onSurfaceVariant
                    )
                }
                return@Column
            }

            Spacer(modifier = Modifier.height(8.dp))
            LazyRow(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                items(writableDrives, key = { it.id }) { drive ->
                    val label = drive.name.ifBlank { drive.driverTitle.ifBlank { drive.driver } }
                    val brand = resolveDriveBrand(drive.driver, drive.isUnionPool)
                    FilterChip(
                        selected = drive.id == selectedDriveId,
                        onClick = { selectedDriveId = drive.id },
                        label = { Text(label, maxLines = 1, overflow = TextOverflow.Ellipsis) },
                        leadingIcon = {
                            Surface(
                                shape = RoundedCornerShape(6.dp),
                                color = brand.color.copy(alpha = 0.16f),
                                modifier = Modifier.size(18.dp)
                            ) {
                                Box(contentAlignment = Alignment.Center) {
                                    Text(
                                        text = brand.badge.take(1),
                                        style = MaterialTheme.typography.labelSmall.copy(fontWeight = FontWeight.Bold),
                                        color = brand.color
                                    )
                                }
                            }
                        }
                    )
                }
            }

            Spacer(modifier = Modifier.height(8.dp))
            val segments = remember(currentPath) {
                val list = mutableListOf("/" to "根目录")
                if (currentPath != "/") {
                    var acc = ""
                    for (seg in currentPath.trim('/').split('/')) {
                        if (seg.isEmpty()) continue
                        acc += "/$seg"
                        list.add(acc to seg)
                    }
                }
                list
            }
            LazyRow(
                horizontalArrangement = Arrangement.spacedBy(6.dp),
                contentPadding = PaddingValues(vertical = 4.dp)
            ) {
                items(segments, key = { it.first }) { (segPath, segLabel) ->
                    Surface(
                        onClick = {
                            val dId = selectedDriveId ?: return@Surface
                            loadDir(dId, segPath)
                        },
                        shape = RoundedCornerShape(8.dp),
                        color = if (segPath == currentPath) {
                            MaterialTheme.colorScheme.secondaryContainer
                        } else {
                            MaterialTheme.colorScheme.surfaceVariant
                        }
                    ) {
                        Text(
                            text = segLabel,
                            style = MaterialTheme.typography.labelMedium,
                            modifier = Modifier.padding(horizontal = 10.dp, vertical = 6.dp)
                        )
                    }
                }
            }

            HorizontalDivider(modifier = Modifier.padding(vertical = 8.dp))

            when {
                isLoading -> {
                    Box(
                        modifier = Modifier
                            .fillMaxWidth()
                            .heightIn(min = 180.dp),
                        contentAlignment = Alignment.Center
                    ) {
                        CircularProgressIndicator(strokeWidth = 2.5.dp)
                    }
                }

                errorMsg != null -> {
                    Box(
                        modifier = Modifier
                            .fillMaxWidth()
                            .heightIn(min = 140.dp),
                        contentAlignment = Alignment.Center
                    ) {
                        Text(errorMsg.orEmpty(), color = MaterialTheme.colorScheme.error)
                    }
                }

                folders.isEmpty() -> {
                    Box(
                        modifier = Modifier
                            .fillMaxWidth()
                            .heightIn(min = 140.dp),
                        contentAlignment = Alignment.Center
                    ) {
                        Text(
                            "该目录下无子文件夹，可直接选定当前位置",
                            style = MaterialTheme.typography.bodyMedium,
                            color = MaterialTheme.colorScheme.onSurfaceVariant
                        )
                    }
                }

                else -> {
                    LazyColumn(
                        modifier = Modifier
                            .fillMaxWidth()
                            .heightIn(max = 280.dp)
                    ) {
                        items(folders, key = { it.path }) { folder ->
                            Row(
                                modifier = Modifier
                                    .fillMaxWidth()
                                    .clickable {
                                        val dId = selectedDriveId ?: return@clickable
                                        loadDir(dId, folder.path)
                                    }
                                    .padding(horizontal = 4.dp, vertical = 12.dp),
                                verticalAlignment = Alignment.CenterVertically
                            ) {
                                Icon(
                                    imageVector = Icons.Outlined.Folder,
                                    contentDescription = null,
                                    tint = MaterialTheme.colorScheme.primary,
                                    modifier = Modifier.size(22.dp)
                                )
                                Spacer(modifier = Modifier.width(12.dp))
                                Text(
                                    text = folder.name,
                                    style = MaterialTheme.typography.bodyLarge,
                                    maxLines = 1,
                                    overflow = TextOverflow.Ellipsis
                                )
                            }
                        }
                    }
                }
            }

            Spacer(modifier = Modifier.height(14.dp))
            Row(
                modifier = Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.spacedBy(10.dp)
            ) {
                TextButton(
                    onClick = onDismiss,
                    modifier = Modifier.weight(1f)
                ) {
                    Text("取消")
                }
                Button(
                    onClick = {
                        val dId = selectedDriveId ?: return@Button
                        onConfirm(dId, currentPath)
                    },
                    enabled = selectedDriveId != null && !isSubmitting,
                    modifier = Modifier.weight(2f)
                ) {
                    if (isSubmitting) {
                        CircularProgressIndicator(
                            modifier = Modifier.size(18.dp),
                            strokeWidth = 2.dp,
                            color = MaterialTheme.colorScheme.onPrimary
                        )
                    } else {
                        Text(confirmLabel)
                    }
                }
            }
        }
    }

    if (showNewFolderDialog) {
        AlertDialog(
            onDismissRequest = { showNewFolderDialog = false },
            title = { Text("新建目标文件夹") },
            text = {
                OutlinedTextField(
                    value = newFolderName,
                    onValueChange = { newFolderName = it },
                    label = { Text("文件夹名称") },
                    singleLine = true,
                    modifier = Modifier.fillMaxWidth()
                )
            },
            confirmButton = {
                Button(
                    onClick = {
                        val dId = selectedDriveId ?: return@Button
                        val clean = newFolderName.trim()
                        if (clean.isEmpty()) return@Button
                        showNewFolderDialog = false
                        scope.launch {
                            runCatching {
                                apiClient.createDriveFolder(dId, currentPath, clean)
                            }.onSuccess {
                                loadDir(dId, currentPath)
                            }.onFailure { err ->
                                errorMsg = err.message ?: "新建文件夹失败"
                            }
                        }
                    }
                ) {
                    Text("创建")
                }
            },
            dismissButton = {
                TextButton(onClick = { showNewFolderDialog = false }) {
                    Text("取消")
                }
            }
        )
    }
}
