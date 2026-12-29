package io.rockpan.app.ui.screens.archive

import androidx.activity.compose.BackHandler
import androidx.compose.foundation.clickable
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.safeDrawing
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.LazyRow
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.outlined.ArrowBack
import androidx.compose.material.icons.outlined.ChevronRight
import androidx.compose.material.icons.outlined.Folder
import androidx.compose.material.icons.outlined.FolderZip
import androidx.compose.material.icons.outlined.Image
import androidx.compose.material.icons.outlined.InsertDriveFile
import androidx.compose.material.icons.outlined.TextSnippet
import androidx.compose.material.icons.outlined.Unarchive
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Button
import androidx.compose.material3.Checkbox
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.FilterChip
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.ModalBottomSheet
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.Scaffold
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.TopAppBar
import androidx.compose.material3.TopAppBarDefaults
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
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import coil3.compose.AsyncImage
import io.rockpan.app.data.api.RockPanApiClient
import io.rockpan.app.data.api.RockPanApiException
import io.rockpan.app.data.cache.ThumbnailCacheManager
import io.rockpan.app.data.model.ArchiveExtractRequest
import io.rockpan.app.data.model.ArchiveListResponseDto
import io.rockpan.app.data.model.DriveEntityDto
import io.rockpan.app.data.model.DriveFileEntryDto
import io.rockpan.app.ui.components.RockPanEmptyView
import io.rockpan.app.ui.components.RockPanErrorView
import io.rockpan.app.ui.components.RockPanLoadingView
import io.rockpan.app.ui.screens.files.FolderPickerSheet
import io.rockpan.app.ui.theme.TabularNumberStyle
import io.rockpan.app.utils.formatByteSize
import io.rockpan.app.utils.formatMiddleEllipsis
import kotlinx.coroutines.launch

/**
 * 云端压缩包免整包在线浏览与按需解压（A2-03）：
 * 支持 .zip / .tar / .tar.gz / .tgz 目录浏览、安全文本/图片预览及勾选成员按需解压至云端目录。
 */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun ArchiveBrowserScreen(
    driveId: String,
    entry: DriveFileEntryDto,
    drives: List<DriveEntityDto>,
    apiClient: RockPanApiClient,
    thumbnailCacheManager: ThumbnailCacheManager,
    onClose: () -> Unit,
    onVaultLocked: () -> Unit,
    onExtracted: () -> Unit,
    onFeedback: (String) -> Unit
) {
    val scope = rememberCoroutineScope()
    var isLoading by remember { mutableStateOf(true) }
    var errorMessage by remember { mutableStateOf<String?>(null) }
    var archiveData by remember { mutableStateOf<ArchiveListResponseDto?>(null) }
    var currentDir by remember { mutableStateOf("") }
    var selectedPaths by remember { mutableStateOf<Set<String>>(emptySet()) }

    var previewTextNode by remember { mutableStateOf<ArchiveDisplayNode?>(null) }
    var previewTextContent by remember { mutableStateOf("") }
    var previewTextLoading by remember { mutableStateOf(false) }
    var previewTextError by remember { mutableStateOf<String?>(null) }
    var previewImageNode by remember { mutableStateOf<ArchiveDisplayNode?>(null) }

    var showFolderPicker by remember { mutableStateOf(false) }
    var pendingExtractTarget by remember { mutableStateOf<Pair<String, String>?>(null) }
    var conflictPolicy by remember { mutableStateOf("rename") }
    var isExtracting by remember { mutableStateOf(false) }

    val nodes = remember(archiveData, currentDir) {
        buildArchiveDirectoryView(archiveData?.entries.orEmpty(), currentDir)
    }
    val breadcrumbs = remember(currentDir) { archiveBreadcrumbs(currentDir) }
    val imageLoader = remember(entry.inCryptScope, thumbnailCacheManager) {
        thumbnailCacheManager.imageLoaderFor(isCryptScope = entry.inCryptScope)
    }

    fun loadArchive() {
        scope.launch {
            isLoading = true
            errorMessage = null
            try {
                archiveData = apiClient.listArchiveEntries(driveId, entry.path)
            } catch (err: RockPanApiException) {
                if (err.isVaultLocked) {
                    onVaultLocked()
                    return@launch
                }
                errorMessage = err.message
            } catch (err: Exception) {
                errorMessage = err.message ?: "无法读取压缩包目录"
            } finally {
                isLoading = false
            }
        }
    }

    LaunchedEffect(driveId, entry.path) {
        loadArchive()
    }

    BackHandler {
        if (currentDir.isNotEmpty()) {
            currentDir = parentArchiveDir(currentDir)
        } else {
            onClose()
        }
    }

    Scaffold(
        contentWindowInsets = WindowInsets.safeDrawing,
        topBar = {
            TopAppBar(
                title = {
                    Column {
                        Text(
                            formatMiddleEllipsis(entry.name, 26),
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis
                        )
                        Text(
                            text = "在线浏览压缩包",
                            style = MaterialTheme.typography.labelSmall,
                            color = MaterialTheme.colorScheme.onSurfaceVariant
                        )
                    }
                },
                navigationIcon = {
                    IconButton(onClick = {
                        if (currentDir.isNotEmpty()) currentDir = parentArchiveDir(currentDir) else onClose()
                    }) {
                        Icon(Icons.AutoMirrored.Outlined.ArrowBack, contentDescription = "返回")
                    }
                },
                colors = TopAppBarDefaults.topAppBarColors(containerColor = MaterialTheme.colorScheme.background)
            )
        }
    ) { innerPadding ->
        Column(
            modifier = Modifier
                .fillMaxSize()
                .padding(innerPadding)
        ) {
            val meta = archiveData
            if (meta != null) {
                Surface(
                    shape = RoundedCornerShape(12.dp),
                    color = MaterialTheme.colorScheme.surfaceContainerLow,
                    modifier = Modifier
                        .fillMaxWidth()
                        .padding(horizontal = 16.dp, vertical = 6.dp)
                ) {
                    Column(modifier = Modifier.padding(horizontal = 12.dp, vertical = 8.dp)) {
                        Text(
                            text = buildString {
                                append("格式 ${meta.format.uppercase()} · 共 ${meta.entries.size} 项")
                                if (meta.bytesRead > 0L) {
                                    append(" · 仅读取 ${formatByteSize(meta.bytesRead)}")
                                }
                                if (meta.rangeCalls > 0L) {
                                    append("（${meta.rangeCalls} 次分片）")
                                }
                            },
                            style = MaterialTheme.typography.labelMedium.merge(TabularNumberStyle),
                            color = MaterialTheme.colorScheme.onSurfaceVariant
                        )
                        if (meta.truncated) {
                            Spacer(modifier = Modifier.height(2.dp))
                            Text(
                                text = "归档成员数量较多，目录列表已按安全上限截断展示。",
                                style = MaterialTheme.typography.labelSmall,
                                color = MaterialTheme.colorScheme.error
                            )
                        }
                    }
                }
            }

            // 面包屑导航
            LazyRow(
                contentPadding = PaddingValues(horizontal = 16.dp, vertical = 4.dp),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(4.dp)
            ) {
                item {
                    FilterChip(
                        selected = currentDir.isEmpty(),
                        onClick = { currentDir = "" },
                        label = { Text("归档根目录") }
                    )
                }
                items(breadcrumbs, key = { it.second }) { (label, fullPath) ->
                    Row(verticalAlignment = Alignment.CenterVertically) {
                        Icon(
                            Icons.Outlined.ChevronRight,
                            contentDescription = null,
                            modifier = Modifier.size(16.dp),
                            tint = MaterialTheme.colorScheme.onSurfaceVariant
                        )
                        Spacer(modifier = Modifier.width(4.dp))
                        FilterChip(
                            selected = fullPath == currentDir,
                            onClick = { currentDir = fullPath },
                            label = { Text(label, maxLines = 1, overflow = TextOverflow.Ellipsis) }
                        )
                    }
                }
            }

            HorizontalDivider(color = MaterialTheme.colorScheme.outlineVariant)

            when {
                isLoading -> RockPanLoadingView(
                    message = "正在分片解析归档目录...",
                    modifier = Modifier.weight(1f)
                )

                errorMessage != null -> RockPanErrorView(
                    title = "压缩包读取失败",
                    message = errorMessage.orEmpty(),
                    onRetry = { loadArchive() },
                    modifier = Modifier.weight(1f)
                )

                nodes.isEmpty() -> RockPanEmptyView(
                    title = "此目录为空",
                    subtitle = "归档当前层级下无文件或子目录",
                    icon = Icons.Outlined.FolderZip,
                    modifier = Modifier.weight(1f)
                )

                else -> {
                    LazyColumn(
                        contentPadding = PaddingValues(horizontal = 12.dp, vertical = 6.dp),
                        modifier = Modifier.weight(1f)
                    ) {
                        items(nodes, key = { it.path }) { node ->
                            val checked = node.path in selectedPaths
                            Row(
                                modifier = Modifier
                                    .fillMaxWidth()
                                    .clickable {
                                        if (node.isDir) {
                                            currentDir = node.path
                                        } else {
                                            when (classifyArchiveEntryPreview(node.name)) {
                                                ArchivePreviewKind.TEXT -> {
                                                    previewTextNode = node
                                                    previewTextContent = ""
                                                    previewTextError = null
                                                    previewTextLoading = true
                                                    scope.launch {
                                                        try {
                                                            previewTextContent = apiClient.fetchArchivePreviewText(
                                                                driveId = driveId,
                                                                archivePath = entry.path,
                                                                entryPath = node.path
                                                            )
                                                        } catch (err: RockPanApiException) {
                                                            if (err.isVaultLocked) {
                                                                previewTextNode = null
                                                                onVaultLocked()
                                                                return@launch
                                                            }
                                                            previewTextError = err.message
                                                        } catch (err: Exception) {
                                                            previewTextError = err.message ?: "在线预览失败"
                                                        } finally {
                                                            previewTextLoading = false
                                                        }
                                                    }
                                                }

                                                ArchivePreviewKind.IMAGE -> {
                                                    previewImageNode = node
                                                }

                                                ArchivePreviewKind.UNSUPPORTED -> {
                                                    selectedPaths = if (checked) selectedPaths - node.path else selectedPaths + node.path
                                                    onFeedback("该格式不支持在线预览，已切换选中以便按需解压")
                                                }
                                            }
                                        }
                                    }
                                    .padding(vertical = 6.dp, horizontal = 4.dp),
                                verticalAlignment = Alignment.CenterVertically
                            ) {
                                Checkbox(
                                    checked = checked,
                                    onCheckedChange = {
                                        selectedPaths = if (checked) selectedPaths - node.path else selectedPaths + node.path
                                    }
                                )
                                Icon(
                                    imageVector = when {
                                        node.isDir -> Icons.Outlined.Folder
                                        classifyArchiveEntryPreview(node.name) == ArchivePreviewKind.IMAGE -> Icons.Outlined.Image
                                        classifyArchiveEntryPreview(node.name) == ArchivePreviewKind.TEXT -> Icons.Outlined.TextSnippet
                                        else -> Icons.Outlined.InsertDriveFile
                                    },
                                    contentDescription = null,
                                    tint = MaterialTheme.colorScheme.primary,
                                    modifier = Modifier.size(22.dp)
                                )
                                Spacer(modifier = Modifier.width(10.dp))
                                Column(modifier = Modifier.weight(1f)) {
                                    Text(
                                        text = node.name,
                                        style = MaterialTheme.typography.bodyMedium,
                                        maxLines = 1,
                                        overflow = TextOverflow.Ellipsis
                                    )
                                    Text(
                                        text = if (node.isDir) {
                                            "文件夹 · 点击进入"
                                        } else {
                                            buildString {
                                                append(formatByteSize(node.size))
                                                if (node.compressedSize > 0L) {
                                                    append("（压缩后 ${formatByteSize(node.compressedSize)}）")
                                                }
                                            }
                                        },
                                        style = MaterialTheme.typography.labelSmall.merge(TabularNumberStyle),
                                        color = MaterialTheme.colorScheme.onSurfaceVariant
                                    )
                                }
                            }
                        }
                    }
                }
            }

            // 底部解压操作栏
            if (selectedPaths.isNotEmpty()) {
                Surface(
                    tonalElevation = 4.dp,
                    color = MaterialTheme.colorScheme.surfaceContainerHigh,
                    modifier = Modifier.fillMaxWidth()
                ) {
                    Row(
                        modifier = Modifier
                            .fillMaxWidth()
                            .padding(horizontal = 16.dp, vertical = 10.dp),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.SpaceBetween
                    ) {
                        Text(
                            text = "已选 ${selectedPaths.size} 项",
                            style = MaterialTheme.typography.labelLarge.merge(TabularNumberStyle)
                        )
                        Button(
                            enabled = !isExtracting,
                            onClick = { showFolderPicker = true }
                        ) {
                            if (isExtracting) {
                                CircularProgressIndicator(
                                    color = MaterialTheme.colorScheme.onPrimary,
                                    strokeWidth = 2.dp,
                                    modifier = Modifier.size(16.dp)
                                )
                            } else {
                                Icon(Icons.Outlined.Unarchive, contentDescription = null, modifier = Modifier.size(18.dp))
                            }
                            Spacer(modifier = Modifier.width(6.dp))
                            Text("解压到云端")
                        }
                    }
                }
            }
        }
    }

    if (showFolderPicker) {
        FolderPickerSheet(
            apiClient = apiClient,
            drives = drives,
            title = "选择解压目标云端目录",
            confirmLabel = "选定此目录",
            initialDriveId = driveId,
            initialPath = "/",
            isSubmitting = false,
            onConfirm = { dstDrive, dstDir ->
                showFolderPicker = false
                pendingExtractTarget = dstDrive to dstDir
            },
            onDismiss = { showFolderPicker = false }
        )
    }

    val extractTarget = pendingExtractTarget
    if (extractTarget != null) {
        AlertDialog(
            onDismissRequest = { pendingExtractTarget = null },
            title = { Text("确认按需解压 ${selectedPaths.size} 项") },
            text = {
                Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                    Text("目标目录：${extractTarget.second}")
                    Text("若存在同名文件：", style = MaterialTheme.typography.labelMedium)
                    Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        listOf("rename" to "重命名", "skip" to "跳过", "overwrite" to "覆盖").forEach { (key, label) ->
                            FilterChip(
                                selected = conflictPolicy == key,
                                onClick = { conflictPolicy = key },
                                label = { Text(label) }
                            )
                        }
                    }
                }
            },
            confirmButton = {
                Button(
                    enabled = !isExtracting,
                    onClick = {
                        pendingExtractTarget = null
                        val chosen = selectedPaths.toList()
                        scope.launch {
                            isExtracting = true
                            try {
                                val res = apiClient.extractArchiveEntries(
                                    driveId = driveId,
                                    req = ArchiveExtractRequest(
                                        archivePath = entry.path,
                                        entries = chosen,
                                        targetKind = "cloud",
                                        targetDriveId = extractTarget.first,
                                        targetDir = extractTarget.second,
                                        onConflict = conflictPolicy
                                    )
                                )
                                selectedPaths = emptySet()
                                onExtracted()
                                onFeedback(
                                    buildString {
                                        append("已解压 ${res.extracted} 项至 ${res.targetDir}")
                                        if (res.skipped > 0) append("（跳过 ${res.skipped} 项）")
                                    }
                                )
                            } catch (err: RockPanApiException) {
                                if (err.isVaultLocked) {
                                    onVaultLocked()
                                    return@launch
                                }
                                onFeedback(err.message)
                            } catch (err: Exception) {
                                onFeedback(err.message ?: "按需解压失败")
                            } finally {
                                isExtracting = false
                            }
                        }
                    }
                ) {
                    Text("开始解压")
                }
            },
            dismissButton = {
                TextButton(onClick = { pendingExtractTarget = null }) { Text("取消") }
            }
        )
    }

    val textNode = previewTextNode
    if (textNode != null) {
        val sheetState = rememberModalBottomSheetState(skipPartiallyExpanded = true)
        ModalBottomSheet(
            onDismissRequest = { previewTextNode = null },
            sheetState = sheetState
        ) {
            Column(
                modifier = Modifier
                    .fillMaxWidth()
                    .padding(horizontal = 20.dp)
                    .padding(bottom = 24.dp),
                verticalArrangement = Arrangement.spacedBy(10.dp)
            ) {
                Text(textNode.name, style = MaterialTheme.typography.titleMedium)
                HorizontalDivider()
                when {
                    previewTextLoading -> Box(
                        modifier = Modifier
                            .fillMaxWidth()
                            .padding(vertical = 28.dp),
                        contentAlignment = Alignment.Center
                    ) {
                        CircularProgressIndicator(strokeWidth = 2.5.dp)
                    }

                    previewTextError != null -> Text(
                        previewTextError.orEmpty(),
                        color = MaterialTheme.colorScheme.error,
                        style = MaterialTheme.typography.bodySmall
                    )

                    else -> Box(
                        modifier = Modifier
                            .fillMaxWidth()
                            .height(340.dp)
                            .verticalScroll(rememberScrollState())
                            .horizontalScroll(rememberScrollState())
                    ) {
                        Text(
                            text = previewTextContent.ifEmpty { "（空文件）" },
                            fontFamily = FontFamily.Monospace,
                            style = MaterialTheme.typography.bodySmall
                        )
                    }
                }
                OutlinedButton(onClick = { previewTextNode = null }, modifier = Modifier.fillMaxWidth()) {
                    Text("关闭预览")
                }
            }
        }
    }

    val imgNode = previewImageNode
    if (imgNode != null) {
        AlertDialog(
            onDismissRequest = { previewImageNode = null },
            title = { Text(imgNode.name, maxLines = 1, overflow = TextOverflow.Ellipsis) },
            text = {
                val url = remember(driveId, entry.path, imgNode.path) {
                    apiClient.buildArchivePreviewUrl(driveId, entry.path, imgNode.path)
                }
                AsyncImage(
                    model = url,
                    imageLoader = imageLoader,
                    contentDescription = imgNode.name,
                    contentScale = ContentScale.Fit,
                    modifier = Modifier
                        .fillMaxWidth()
                        .height(320.dp)
                )
            },
            confirmButton = {
                Button(onClick = { previewImageNode = null }) { Text("关闭") }
            }
        )
    }
}
