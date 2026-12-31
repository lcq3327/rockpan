package io.rockpan.app.ui.screens.preview

import android.graphics.Bitmap
import android.graphics.Canvas
import android.graphics.Color as AndroidColor
import android.graphics.pdf.PdfRenderer
import android.os.ParcelFileDescriptor
import androidx.activity.compose.BackHandler
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.Image
import androidx.compose.foundation.background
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
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.BasicTextField
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.outlined.ArrowBack
import androidx.compose.material.icons.automirrored.outlined.OpenInNew
import androidx.compose.material.icons.outlined.Download
import androidx.compose.material.icons.outlined.Edit
import androidx.compose.material.icons.outlined.Save
import androidx.compose.material.icons.outlined.TextDecrease
import androidx.compose.material.icons.outlined.TextIncrease
import androidx.compose.material.icons.outlined.Visibility
import androidx.compose.material.icons.outlined.ZoomIn
import androidx.compose.material.icons.outlined.ZoomOut
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Button
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.Scaffold
import androidx.compose.material3.SnackbarHost
import androidx.compose.material3.SnackbarHostState
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.TopAppBar
import androidx.compose.material3.TopAppBarDefaults
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.derivedStateOf
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableFloatStateOf
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableLongStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.SolidColor
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.platform.LocalConfiguration
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.text.AnnotatedString
import androidx.compose.ui.text.SpanStyle
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.buildAnnotatedString
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import io.rockpan.app.data.api.RockPanApiClient
import io.rockpan.app.data.api.RockPanApiException
import io.rockpan.app.data.cache.ThumbnailCacheManager
import io.rockpan.app.data.model.DriveFileEntryDto
import io.rockpan.app.data.model.SaveDriveTextRequest
import io.rockpan.app.ui.theme.TabularNumberStyle
import io.rockpan.app.utils.formatMiddleEllipsis
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import kotlinx.coroutines.withContext
import java.io.File
import java.util.UUID

/**
 * 纯原生文档预览器：
 * - Text / Markdown（零 WebView 原生排版渲染 + 字号调节 + 只读/在线编辑保存 + 409 冲突确认）；
 * - PDF（流式落入私有临时目录并使用 Android PdfRenderer 分页异步渲染，关闭即删临时文件）。
 */
@Composable
fun DocumentPreviewScreen(
    driveId: String,
    entry: DriveFileEntryDto,
    previewKind: PreviewKind,
    readOnly: Boolean,
    apiClient: RockPanApiClient,
    thumbnailCacheManager: ThumbnailCacheManager,
    onClose: () -> Unit,
    onVaultLocked: () -> Unit,
    onDownload: (DriveFileEntryDto) -> Unit,
    onOpenExternal: (DriveFileEntryDto) -> Unit,
    onFileSaved: () -> Unit
) {
    BackHandler(onBack = onClose)

    if (previewKind == PreviewKind.PDF) {
        PdfPreviewScreen(
            driveId = driveId,
            entry = entry,
            apiClient = apiClient,
            thumbnailCacheManager = thumbnailCacheManager,
            onClose = onClose,
            onVaultLocked = onVaultLocked,
            onDownload = onDownload,
            onOpenExternal = onOpenExternal
        )
    } else {
        TextMarkdownPreviewScreen(
            driveId = driveId,
            entry = entry,
            isMarkdown = previewKind == PreviewKind.MARKDOWN,
            readOnly = readOnly,
            apiClient = apiClient,
            onClose = onClose,
            onVaultLocked = onVaultLocked,
            onDownload = onDownload,
            onOpenExternal = onOpenExternal,
            onFileSaved = onFileSaved
        )
    }
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
private fun TextMarkdownPreviewScreen(
    driveId: String,
    entry: DriveFileEntryDto,
    isMarkdown: Boolean,
    readOnly: Boolean,
    apiClient: RockPanApiClient,
    onClose: () -> Unit,
    onVaultLocked: () -> Unit,
    onDownload: (DriveFileEntryDto) -> Unit,
    onOpenExternal: (DriveFileEntryDto) -> Unit,
    onFileSaved: () -> Unit
) {
    val scope = rememberCoroutineScope()
    val snackbarHostState = remember { SnackbarHostState() }

    var isLoading by remember { mutableStateOf(true) }
    var isSaving by remember { mutableStateOf(false) }
    var errorMessage by remember { mutableStateOf<String?>(null) }
    var originalText by remember { mutableStateOf("") }
    var draftText by remember { mutableStateOf("") }
    var isEditMode by remember { mutableStateOf(false) }
    var renderMarkdown by remember(isMarkdown) { mutableStateOf(isMarkdown) }
    var fontSizeSp by remember { mutableFloatStateOf(15f) }
    var expectedModTime by remember { mutableLongStateOf(entry.modTime) }
    var expectedSize by remember { mutableLongStateOf(entry.size) }
    var showConflictDialog by remember { mutableStateOf(false) }

    val hasUnsavedChanges = isEditMode && draftText != originalText

    LaunchedEffect(driveId, entry.path) {
        isLoading = true
        errorMessage = null
        try {
            val content = apiClient.fetchPreviewText(driveId, entry.path)
            originalText = content
            draftText = content
            isLoading = false
        } catch (err: RockPanApiException) {
            isLoading = false
            if (err.isVaultLocked) {
                onVaultLocked()
                return@LaunchedEffect
            }
            errorMessage = if (err.statusCode == 413) {
                "文件超过在线预览上限，请下载或使用外部应用打开"
            } else {
                err.message
            }
        } catch (err: Exception) {
            isLoading = false
            errorMessage = err.message ?: "读取文本失败"
        }
    }

    fun performSave(force: Boolean) {
        scope.launch {
            isSaving = true
            try {
                val resp = apiClient.saveDriveTextFile(
                    driveId = driveId,
                    req = SaveDriveTextRequest(
                        path = entry.path,
                        content = draftText,
                        expectedModTime = expectedModTime,
                        expectedSize = expectedSize,
                        force = force
                    )
                )
                originalText = draftText
                expectedModTime = resp.modTime
                expectedSize = resp.size
                isEditMode = false
                onFileSaved()
                snackbarHostState.showSnackbar("已保存至网盘")
            } catch (err: RockPanApiException) {
                if (err.isVaultLocked) {
                    onVaultLocked()
                    return@launch
                }
                if (err.statusCode == 409) {
                    showConflictDialog = true
                } else {
                    snackbarHostState.showSnackbar(err.message)
                }
            } catch (err: Exception) {
                snackbarHostState.showSnackbar(err.message ?: "保存失败")
            } finally {
                isSaving = false
            }
        }
    }

    if (showConflictDialog) {
        AlertDialog(
            onDismissRequest = { showConflictDialog = false },
            title = { Text("检测到远端文件已变更") },
            text = { Text("其他设备可能已修改此文件。继续强制覆盖将丢失远端更新，是否仍要覆盖？") },
            confirmButton = {
                Button(onClick = {
                    showConflictDialog = false
                    performSave(force = true)
                }) {
                    Text("强制覆盖")
                }
            },
            dismissButton = {
                TextButton(onClick = { showConflictDialog = false }) {
                    Text("取消")
                }
            }
        )
    }

    Scaffold(
        contentWindowInsets = WindowInsets.safeDrawing,
        snackbarHost = { SnackbarHost(snackbarHostState) },
        topBar = {
            Column {
                TopAppBar(
                    colors = TopAppBarDefaults.topAppBarColors(
                        containerColor = MaterialTheme.colorScheme.surface.copy(alpha = 0.94f)
                    ),
                    navigationIcon = {
                        IconButton(onClick = onClose) {
                            Icon(Icons.AutoMirrored.Outlined.ArrowBack, contentDescription = "返回")
                        }
                    },
                    title = {
                        Column {
                            Text(
                                text = formatMiddleEllipsis(entry.name, 22),
                                style = MaterialTheme.typography.titleMedium,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis
                            )
                            if (hasUnsavedChanges) {
                                Text(
                                    text = "有未保存修改",
                                    style = MaterialTheme.typography.labelSmall,
                                    color = MaterialTheme.colorScheme.primary
                                )
                            }
                        }
                    },
                    actions = {
                        IconButton(
                            onClick = { fontSizeSp = (fontSizeSp - 2f).coerceAtLeast(12f) }
                        ) {
                            Icon(Icons.Outlined.TextDecrease, contentDescription = "缩小字号")
                        }
                        IconButton(
                            onClick = { fontSizeSp = (fontSizeSp + 2f).coerceAtMost(22f) }
                        ) {
                            Icon(Icons.Outlined.TextIncrease, contentDescription = "放大字号")
                        }
                        if (isMarkdown && !isEditMode) {
                            IconButton(onClick = { renderMarkdown = !renderMarkdown }) {
                                Icon(
                                    imageVector = Icons.Outlined.Visibility,
                                    contentDescription = if (renderMarkdown) "切换源码" else "切换排版",
                                    tint = if (renderMarkdown) MaterialTheme.colorScheme.primary else MaterialTheme.colorScheme.onSurface
                                )
                            }
                        }
                        if (!readOnly && errorMessage == null && !isLoading) {
                            if (isEditMode) {
                                IconButton(
                                    onClick = { performSave(force = false) },
                                    enabled = !isSaving
                                ) {
                                    Icon(Icons.Outlined.Save, contentDescription = "保存")
                                }
                            } else {
                                IconButton(onClick = { isEditMode = true }) {
                                    Icon(Icons.Outlined.Edit, contentDescription = "编辑")
                                }
                            }
                        }
                        IconButton(onClick = { onDownload(entry) }) {
                            Icon(Icons.Outlined.Download, contentDescription = "下载")
                        }
                        IconButton(onClick = { onOpenExternal(entry) }) {
                            Icon(Icons.AutoMirrored.Outlined.OpenInNew, contentDescription = "外部应用打开")
                        }
                    }
                )
                HorizontalDivider(color = MaterialTheme.colorScheme.outlineVariant)
            }
        }
    ) { innerPadding ->
        Box(
            modifier = Modifier
                .fillMaxSize()
                .padding(innerPadding)
        ) {
            when {
                isLoading -> {
                    CircularProgressIndicator(modifier = Modifier.align(Alignment.Center))
                }

                errorMessage != null -> {
                    Column(
                        horizontalAlignment = Alignment.CenterHorizontally,
                        verticalArrangement = Arrangement.spacedBy(12.dp),
                        modifier = Modifier
                            .align(Alignment.Center)
                            .padding(24.dp)
                    ) {
                        Text(
                            text = errorMessage.orEmpty(),
                            style = MaterialTheme.typography.bodyLarge,
                            color = MaterialTheme.colorScheme.onSurfaceVariant
                        )
                        Row(horizontalArrangement = Arrangement.spacedBy(12.dp)) {
                            OutlinedButton(onClick = { onDownload(entry) }) {
                                Text("下载到本地")
                            }
                            Button(onClick = { onOpenExternal(entry) }) {
                                Text("外部应用打开")
                            }
                        }
                    }
                }

                isEditMode -> {
                    BasicTextField(
                        value = draftText,
                        onValueChange = { draftText = it },
                        textStyle = TextStyle(
                            color = MaterialTheme.colorScheme.onSurface,
                            fontSize = fontSizeSp.sp,
                            lineHeight = (fontSizeSp * 1.5f).sp,
                            fontFamily = FontFamily.Monospace
                        ),
                        cursorBrush = SolidColor(MaterialTheme.colorScheme.primary),
                        modifier = Modifier
                            .fillMaxSize()
                            .verticalScroll(rememberScrollState())
                            .padding(16.dp)
                    )
                }

                renderMarkdown -> {
                    MarkdownPreviewContent(
                        markdown = originalText,
                        fontSizeSp = fontSizeSp,
                        modifier = Modifier
                            .fillMaxSize()
                            .verticalScroll(rememberScrollState())
                            .padding(16.dp)
                    )
                }

                else -> {
                    Text(
                        text = originalText,
                        style = TextStyle(
                            color = MaterialTheme.colorScheme.onSurface,
                            fontSize = fontSizeSp.sp,
                            lineHeight = (fontSizeSp * 1.5f).sp,
                            fontFamily = FontFamily.Monospace
                        ),
                        modifier = Modifier
                            .fillMaxSize()
                            .verticalScroll(rememberScrollState())
                            .horizontalScroll(rememberScrollState())
                            .padding(16.dp)
                    )
                }
            }

            if (isSaving) {
                Surface(
                    color = MaterialTheme.colorScheme.surface.copy(alpha = 0.72f),
                    modifier = Modifier.fillMaxSize()
                ) {
                    Box(contentAlignment = Alignment.Center) {
                        CircularProgressIndicator()
                    }
                }
            }
        }
    }
}

/**
 * 纯 Compose Markdown 排版渲染（零 WebView）：支持标题、代码块、引用、列表与基础行内粗体/行内代码。
 */
@Composable
private fun MarkdownPreviewContent(
    markdown: String,
    fontSizeSp: Float,
    modifier: Modifier = Modifier
) {
    val codeBg = MaterialTheme.colorScheme.surfaceContainerHighest
    val quoteColor = MaterialTheme.colorScheme.primary
    val blocks = remember(markdown) { parseMarkdownBlocks(markdown) }

    Column(
        modifier = modifier,
        verticalArrangement = Arrangement.spacedBy(8.dp)
    ) {
        blocks.forEach { block ->
            when (block) {
                is MdBlock.Heading -> {
                    val scale = when (block.level) {
                        1 -> 1.5f
                        2 -> 1.3f
                        else -> 1.15f
                    }
                    Text(
                        text = formatInlineMarkdown(block.text, codeBg),
                        style = MaterialTheme.typography.titleLarge.copy(
                            fontSize = (fontSizeSp * scale).sp,
                            fontWeight = FontWeight.Bold,
                            lineHeight = (fontSizeSp * scale * 1.3f).sp
                        )
                    )
                }

                is MdBlock.Code -> {
                    Surface(
                        color = codeBg,
                        shape = RoundedCornerShape(10.dp),
                        modifier = Modifier.fillMaxWidth()
                    ) {
                        Text(
                            text = block.code,
                            style = TextStyle(
                                fontFamily = FontFamily.Monospace,
                                fontSize = (fontSizeSp * 0.88f).sp,
                                lineHeight = (fontSizeSp * 1.3f).sp,
                                color = MaterialTheme.colorScheme.onSurface
                            ),
                            modifier = Modifier
                                .horizontalScroll(rememberScrollState())
                                .padding(12.dp)
                        )
                    }
                }

                is MdBlock.Bullet -> {
                    Row(modifier = Modifier.fillMaxWidth()) {
                        Text(
                            text = "• ",
                            style = TextStyle(
                                fontSize = fontSizeSp.sp,
                                fontWeight = FontWeight.Bold,
                                color = MaterialTheme.colorScheme.primary
                            )
                        )
                        Text(
                            text = formatInlineMarkdown(block.text, codeBg),
                            style = TextStyle(
                                fontSize = fontSizeSp.sp,
                                lineHeight = (fontSizeSp * 1.5f).sp,
                                color = MaterialTheme.colorScheme.onSurface
                            ),
                            modifier = Modifier.weight(1f)
                        )
                    }
                }

                is MdBlock.Quote -> {
                    Row(
                        modifier = Modifier
                            .fillMaxWidth()
                            .background(quoteColor.copy(alpha = 0.08f), RoundedCornerShape(8.dp))
                            .padding(horizontal = 12.dp, vertical = 8.dp)
                    ) {
                        Box(
                            modifier = Modifier
                                .width(3.dp)
                                .height(20.dp)
                                .background(quoteColor, RoundedCornerShape(2.dp))
                        )
                        Spacer(modifier = Modifier.width(8.dp))
                        Text(
                            text = formatInlineMarkdown(block.text, codeBg),
                            style = TextStyle(
                                fontSize = fontSizeSp.sp,
                                lineHeight = (fontSizeSp * 1.45f).sp,
                                color = MaterialTheme.colorScheme.onSurfaceVariant
                            ),
                            modifier = Modifier.weight(1f)
                        )
                    }
                }

                is MdBlock.Paragraph -> {
                    Text(
                        text = formatInlineMarkdown(block.text, codeBg),
                        style = TextStyle(
                            fontSize = fontSizeSp.sp,
                            lineHeight = (fontSizeSp * 1.55f).sp,
                            color = MaterialTheme.colorScheme.onSurface
                        )
                    )
                }
            }
        }
    }
}

private sealed interface MdBlock {
    data class Heading(val level: Int, val text: String) : MdBlock
    data class Code(val code: String) : MdBlock
    data class Bullet(val text: String) : MdBlock
    data class Quote(val text: String) : MdBlock
    data class Paragraph(val text: String) : MdBlock
}

private fun parseMarkdownBlocks(raw: String): List<MdBlock> {
    val lines = raw.replace("\r\n", "\n").split('\n')
    val blocks = mutableListOf<MdBlock>()
    var inCode = false
    val codeBuf = StringBuilder()

    for (line in lines) {
        val trimmed = line.trim()
        if (trimmed.startsWith("```")) {
            if (inCode) {
                blocks.add(MdBlock.Code(codeBuf.toString().trimEnd('\n')))
                codeBuf.clear()
                inCode = false
            } else {
                inCode = true
            }
            continue
        }
        if (inCode) {
            codeBuf.append(line).append('\n')
            continue
        }
        if (trimmed.isEmpty()) continue
        when {
            trimmed.startsWith("### ") -> blocks.add(MdBlock.Heading(3, trimmed.removePrefix("### ").trim()))
            trimmed.startsWith("## ") -> blocks.add(MdBlock.Heading(2, trimmed.removePrefix("## ").trim()))
            trimmed.startsWith("# ") -> blocks.add(MdBlock.Heading(1, trimmed.removePrefix("# ").trim()))
            trimmed.startsWith("- ") || trimmed.startsWith("* ") -> blocks.add(MdBlock.Bullet(trimmed.drop(2).trim()))
            trimmed.startsWith("> ") -> blocks.add(MdBlock.Quote(trimmed.removePrefix("> ").trim()))
            else -> blocks.add(MdBlock.Paragraph(trimmed))
        }
    }
    if (inCode && codeBuf.isNotEmpty()) {
        blocks.add(MdBlock.Code(codeBuf.toString().trimEnd('\n')))
    }
    return blocks
}

private fun formatInlineMarkdown(text: String, codeBg: Color): AnnotatedString = buildAnnotatedString {
    var i = 0
    while (i < text.length) {
        when {
            text.startsWith("**", i) -> {
                val end = text.indexOf("**", i + 2)
                if (end > i + 2) {
                    val startIdx = length
                    append(text.substring(i + 2, end))
                    addStyle(SpanStyle(fontWeight = FontWeight.Bold), startIdx, length)
                    i = end + 2
                } else {
                    append(text[i])
                    i++
                }
            }

            text[i] == '`' -> {
                val end = text.indexOf('`', i + 1)
                if (end > i + 1) {
                    val startIdx = length
                    append(text.substring(i + 1, end))
                    addStyle(
                        SpanStyle(
                            fontFamily = FontFamily.Monospace,
                            background = codeBg
                        ),
                        startIdx,
                        length
                    )
                    i = end + 1
                } else {
                    append(text[i])
                    i++
                }
            }

            else -> {
                append(text[i])
                i++
            }
        }
    }
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
private fun PdfPreviewScreen(
    driveId: String,
    entry: DriveFileEntryDto,
    apiClient: RockPanApiClient,
    thumbnailCacheManager: ThumbnailCacheManager,
    onClose: () -> Unit,
    onVaultLocked: () -> Unit,
    onDownload: (DriveFileEntryDto) -> Unit,
    onOpenExternal: (DriveFileEntryDto) -> Unit
) {
    val configuration = LocalConfiguration.current
    val density = LocalDensity.current
    val listState = rememberLazyListState()

    var isLoading by remember { mutableStateOf(true) }
    var errorMessage by remember { mutableStateOf<String?>(null) }
    var pageCount by remember { mutableIntStateOf(0) }
    var zoomLevel by remember { mutableFloatStateOf(1f) }

    val tempFile = remember(thumbnailCacheManager, entry.path) {
        File(thumbnailCacheManager.pdfTempDir, "pdf_${UUID.randomUUID()}.pdf")
    }
    val rendererMutex = remember { Mutex() }
    var pdfPfd by remember { mutableStateOf<ParcelFileDescriptor?>(null) }
    var pdfRenderer by remember { mutableStateOf<PdfRenderer?>(null) }

    val currentPage by remember {
        derivedStateOf {
            if (pageCount == 0) 0 else (listState.firstVisibleItemIndex + 1).coerceIn(1, pageCount)
        }
    }

    val targetPageWidthPx = remember(configuration.screenWidthDp, density, zoomLevel) {
        val basePx = with(density) { (configuration.screenWidthDp.dp - 24.dp).toPx() }
        (basePx * zoomLevel).toInt().coerceIn(480, 2400)
    }

    LaunchedEffect(driveId, entry.path) {
        isLoading = true
        errorMessage = null
        try {
            val previewUrl = apiClient.buildPreviewUrl(driveId, entry.path)
            try {
                apiClient.downloadUrlToTempFile(previewUrl, tempFile)
            } catch (err: RockPanApiException) {
                if (err.statusCode == 413) {
                    val stream = apiClient.getDriveStreamUrl(driveId, entry.path)
                    apiClient.downloadUrlToTempFile(stream.streamUrl, tempFile)
                } else {
                    throw err
                }
            }
            val opened = withContext(Dispatchers.IO) {
                val pfd = ParcelFileDescriptor.open(tempFile, ParcelFileDescriptor.MODE_READ_ONLY)
                val renderer = PdfRenderer(pfd)
                pfd to renderer
            }
            pdfPfd = opened.first
            pdfRenderer = opened.second
            pageCount = opened.second.pageCount
            isLoading = false
        } catch (err: RockPanApiException) {
            isLoading = false
            runCatching { tempFile.delete() }
            if (err.isVaultLocked) {
                onVaultLocked()
                return@LaunchedEffect
            }
            errorMessage = err.message
        } catch (err: Exception) {
            isLoading = false
            runCatching { tempFile.delete() }
            errorMessage = err.message ?: "无法加载 PDF 文档"
        }
    }

    DisposableEffect(tempFile) {
        onDispose {
            runCatching { pdfRenderer?.close() }
            runCatching { pdfPfd?.close() }
            pdfRenderer = null
            pdfPfd = null
            runCatching { tempFile.delete() }
        }
    }

    Scaffold(
        contentWindowInsets = WindowInsets.safeDrawing,
        topBar = {
            Column {
                TopAppBar(
                    colors = TopAppBarDefaults.topAppBarColors(
                        containerColor = MaterialTheme.colorScheme.surface.copy(alpha = 0.94f)
                    ),
                    navigationIcon = {
                        IconButton(onClick = onClose) {
                            Icon(Icons.AutoMirrored.Outlined.ArrowBack, contentDescription = "返回")
                        }
                    },
                    title = {
                        Column {
                            Text(
                                text = formatMiddleEllipsis(entry.name, 20),
                                style = MaterialTheme.typography.titleMedium,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis
                            )
                            if (pageCount > 0) {
                                Text(
                                    text = "第 $currentPage / $pageCount 页 · ${zoomLevel}x",
                                    style = MaterialTheme.typography.labelSmall.merge(TabularNumberStyle),
                                    color = MaterialTheme.colorScheme.onSurfaceVariant
                                )
                            }
                        }
                    },
                    actions = {
                        IconButton(onClick = { onDownload(entry) }) {
                            Icon(Icons.Outlined.Download, contentDescription = "下载 PDF")
                        }
                        IconButton(onClick = { onOpenExternal(entry) }) {
                            Icon(Icons.AutoMirrored.Outlined.OpenInNew, contentDescription = "外部应用打开")
                        }
                    }
                )
                HorizontalDivider(color = MaterialTheme.colorScheme.outlineVariant)
            }
        }
    ) { innerPadding ->
        Box(
            modifier = Modifier
                .fillMaxSize()
                .background(MaterialTheme.colorScheme.surfaceContainerLow)
                .padding(innerPadding)
        ) {
            when {
                isLoading -> {
                    Column(
                        horizontalAlignment = Alignment.CenterHorizontally,
                        verticalArrangement = Arrangement.spacedBy(10.dp),
                        modifier = Modifier.align(Alignment.Center)
                    ) {
                        CircularProgressIndicator()
                        Text(
                            text = "正在流式准备 PDF 预览...",
                            style = MaterialTheme.typography.bodyMedium,
                            color = MaterialTheme.colorScheme.onSurfaceVariant
                        )
                    }
                }

                errorMessage != null -> {
                    Column(
                        horizontalAlignment = Alignment.CenterHorizontally,
                        verticalArrangement = Arrangement.spacedBy(12.dp),
                        modifier = Modifier
                            .align(Alignment.Center)
                            .padding(24.dp)
                    ) {
                        Text(
                            text = errorMessage.orEmpty(),
                            style = MaterialTheme.typography.bodyLarge,
                            color = MaterialTheme.colorScheme.onSurfaceVariant
                        )
                        Row(horizontalArrangement = Arrangement.spacedBy(12.dp)) {
                            OutlinedButton(onClick = { onDownload(entry) }) {
                                Text("下载到本地")
                            }
                            Button(onClick = { onOpenExternal(entry) }) {
                                Text("外部应用打开")
                            }
                        }
                    }
                }

                pdfRenderer != null && pageCount > 0 -> {
                    val renderer = pdfRenderer!!
                    val scrollModifier = if (zoomLevel > 1f) {
                        Modifier.horizontalScroll(rememberScrollState())
                    } else {
                        Modifier
                    }
                    LazyColumn(
                        state = listState,
                        contentPadding = PaddingValues(12.dp),
                        verticalArrangement = Arrangement.spacedBy(12.dp),
                        modifier = Modifier
                            .fillMaxSize()
                            .then(scrollModifier)
                    ) {
                        items(pageCount, key = { it }) { pageIdx ->
                            PdfRenderedPageItem(
                                renderer = renderer,
                                mutex = rendererMutex,
                                pageIndex = pageIdx,
                                targetWidthPx = targetPageWidthPx
                            )
                        }
                    }
                    // 底部通透悬浮页码与缩放胶囊
                    Surface(
                        shape = RoundedCornerShape(999.dp),
                        color = MaterialTheme.colorScheme.surface.copy(alpha = 0.90f),
                        border = BorderStroke(1.dp, MaterialTheme.colorScheme.outlineVariant),
                        shadowElevation = 3.dp,
                        modifier = Modifier
                            .align(Alignment.BottomCenter)
                            .padding(bottom = 16.dp)
                    ) {
                        Row(
                            verticalAlignment = Alignment.CenterVertically,
                            modifier = Modifier.padding(horizontal = 6.dp, vertical = 2.dp)
                        ) {
                            IconButton(
                                onClick = {
                                    zoomLevel = when {
                                        zoomLevel >= 2f -> 1.5f
                                        zoomLevel >= 1.5f -> 1f
                                        else -> 1f
                                    }
                                },
                                enabled = zoomLevel > 1f
                            ) {
                                Icon(Icons.Outlined.ZoomOut, contentDescription = "缩小")
                            }
                            Text(
                                text = "$currentPage / $pageCount · ${zoomLevel}x",
                                style = MaterialTheme.typography.labelMedium.merge(TabularNumberStyle),
                                color = MaterialTheme.colorScheme.onSurface,
                                modifier = Modifier.padding(horizontal = 8.dp)
                            )
                            IconButton(
                                onClick = {
                                    zoomLevel = when {
                                        zoomLevel <= 1f -> 1.5f
                                        zoomLevel <= 1.5f -> 2f
                                        else -> 2f
                                    }
                                },
                                enabled = zoomLevel < 2f
                            ) {
                                Icon(Icons.Outlined.ZoomIn, contentDescription = "放大")
                            }
                        }
                    }
                }
            }
        }
    }
}

@Composable
private fun PdfRenderedPageItem(
    renderer: PdfRenderer,
    mutex: Mutex,
    pageIndex: Int,
    targetWidthPx: Int
) {
    var bitmap by remember(pageIndex, targetWidthPx) { mutableStateOf<Bitmap?>(null) }

    LaunchedEffect(renderer, pageIndex, targetWidthPx) {
        val rendered = withContext(Dispatchers.IO) {
            mutex.withLock {
                runCatching {
                    renderer.openPage(pageIndex).use { page ->
                        val ratio = targetWidthPx.toFloat() / page.width.coerceAtLeast(1).toFloat()
                        val w = targetWidthPx.coerceAtLeast(1)
                        val h = (page.height * ratio).toInt().coerceAtLeast(1)
                        val bmp = Bitmap.createBitmap(w, h, Bitmap.Config.ARGB_8888)
                        Canvas(bmp).drawColor(AndroidColor.WHITE)
                        page.render(bmp, null, null, PdfRenderer.Page.RENDER_MODE_FOR_DISPLAY)
                        bmp
                    }
                }.getOrNull()
            }
        }
        bitmap = rendered
    }

    DisposableEffect(bitmap) {
        val current = bitmap
        onDispose {
            if (current != null && !current.isRecycled) {
                current.recycle()
            }
        }
    }

    val widthDp = with(LocalDensity.current) { targetWidthPx.toDp() }
    Surface(
        color = Color.White,
        shadowElevation = 2.dp,
        shape = RoundedCornerShape(6.dp),
        modifier = Modifier.width(widthDp)
    ) {
        val bmp = bitmap
        if (bmp != null && !bmp.isRecycled) {
            Image(
                bitmap = bmp.asImageBitmap(),
                contentDescription = "PDF 第 ${pageIndex + 1} 页",
                contentScale = ContentScale.FillWidth,
                modifier = Modifier.fillMaxWidth()
            )
        } else {
            Box(
                modifier = Modifier
                    .fillMaxWidth()
                    .height(260.dp),
                contentAlignment = Alignment.Center
            ) {
                CircularProgressIndicator(modifier = Modifier.size(28.dp))
            }
        }
    }
}
