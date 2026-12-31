package io.rockpan.app.ui.screens.preview

import androidx.activity.compose.BackHandler
import androidx.compose.animation.AnimatedVisibility
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.background
import androidx.compose.foundation.gestures.awaitEachGesture
import androidx.compose.foundation.gestures.awaitFirstDown
import androidx.compose.foundation.gestures.calculatePan
import androidx.compose.foundation.gestures.calculateZoom
import androidx.compose.foundation.gestures.detectTapGestures
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.statusBarsPadding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.layout.windowInsetsPadding
import androidx.compose.foundation.pager.HorizontalPager
import androidx.compose.foundation.pager.rememberPagerState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.outlined.ArrowBack
import androidx.compose.material.icons.automirrored.outlined.OpenInNew
import androidx.compose.material.icons.outlined.BrokenImage
import androidx.compose.material.icons.outlined.Download
import androidx.compose.material.icons.outlined.Info
import androidx.compose.material.icons.outlined.Lock
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.ModalBottomSheet
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableFloatStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.input.pointer.positionChanged
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.layout.onSizeChanged
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.IntSize
import androidx.compose.ui.unit.dp
import coil3.compose.AsyncImagePainter
import coil3.compose.SubcomposeAsyncImage
import coil3.compose.SubcomposeAsyncImageContent
import io.rockpan.app.data.api.RockPanApiClient
import io.rockpan.app.data.api.RockPanApiException
import io.rockpan.app.data.cache.ThumbnailCacheManager
import io.rockpan.app.data.model.DriveFileEntryDto
import io.rockpan.app.data.model.PhotoExifResponseDto
import io.rockpan.app.ui.screens.album.formatExifDetailRows
import io.rockpan.app.ui.theme.TabularNumberStyle
import io.rockpan.app.ui.theme.semanticColors
import io.rockpan.app.utils.formatByteSize
import io.rockpan.app.utils.formatMiddleEllipsis
import io.rockpan.app.utils.formatRelativeTime
import androidx.compose.foundation.layout.height

/**
 * 全屏暗色看图灯箱：
 * - HorizontalPager 流畅左右翻页；
 * - 双指捏合缩放（1x..5x）与双击 1x/2.5x 切换，仅在放大态拦截单指拖动；
 * - 按目录加密作用域隔离 Coil 3 私有磁盘/内存缓存。
 */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun ImageLightboxScreen(
    driveId: String,
    images: List<DriveFileEntryDto>,
    initialIndex: Int,
    apiClient: RockPanApiClient,
    thumbnailCacheManager: ThumbnailCacheManager,
    onClose: () -> Unit,
    onDownload: (DriveFileEntryDto) -> Unit,
    onOpenExternal: (DriveFileEntryDto) -> Unit,
    onVaultLocked: () -> Unit = {}
) {
    if (images.isEmpty()) {
        LaunchedEffect(Unit) { onClose() }
        return
    }

    val safeStart = initialIndex.coerceIn(0, images.lastIndex)
    val pagerState = rememberPagerState(initialPage = safeStart, pageCount = { images.size })
    var chromeVisible by remember { mutableStateOf(true) }
    var currentPageZoomed by remember { mutableStateOf(false) }
    var showExifSheet by remember { mutableStateOf(false) }
    var exifLoading by remember { mutableStateOf(false) }
    var exifResponse by remember { mutableStateOf<PhotoExifResponseDto?>(null) }
    var exifError by remember { mutableStateOf<String?>(null) }

    BackHandler(onBack = onClose)

    val currentEntry = images.getOrNull(pagerState.currentPage) ?: images[safeStart]

    LaunchedEffect(pagerState.currentPage) {
        currentPageZoomed = false
        exifResponse = null
        exifError = null
        exifLoading = false
    }

    LaunchedEffect(showExifSheet, currentEntry.path) {
        if (!showExifSheet) return@LaunchedEffect
        exifLoading = true
        exifError = null
        exifResponse = null
        try {
            exifResponse = apiClient.getDrivePhotoExif(driveId, currentEntry.path)
        } catch (err: RockPanApiException) {
            if (err.isVaultLocked) {
                showExifSheet = false
                onVaultLocked()
                return@LaunchedEffect
            }
            exifError = err.message
        } catch (err: Exception) {
            exifError = err.message ?: "读取 EXIF 参数失败"
        } finally {
            exifLoading = false
        }
    }

    Box(
        modifier = Modifier
            .fillMaxSize()
            .background(Color.Black)
    ) {
        HorizontalPager(
            state = pagerState,
            userScrollEnabled = !currentPageZoomed,
            modifier = Modifier.fillMaxSize()
        ) { page ->
            val item = images[page]
            val imageUrl = remember(driveId, item.path, apiClient) {
                apiClient.buildPreviewUrl(driveId, item.path)
            }
            val loader = remember(item.inCryptScope, thumbnailCacheManager) {
                thumbnailCacheManager.imageLoaderFor(item.inCryptScope)
            }
            ZoomableLightboxImage(
                imageUrl = imageUrl,
                contentDescription = item.name,
                imageLoader = loader,
                isActivePage = pagerState.currentPage == page,
                onTap = { chromeVisible = !chromeVisible },
                onZoomChanged = { zoomed ->
                    if (pagerState.currentPage == page) {
                        currentPageZoomed = zoomed
                    }
                }
            )
        }

        // 顶部通透悬浮操作栏
        AnimatedVisibility(
            visible = chromeVisible,
            enter = fadeIn(),
            exit = fadeOut(),
            modifier = Modifier
                .align(Alignment.TopCenter)
                .statusBarsPadding()
                .padding(horizontal = 12.dp, vertical = 10.dp)
        ) {
            Surface(
                shape = RoundedCornerShape(22.dp),
                color = MaterialTheme.semanticColors.mediaOverlayScrim.copy(alpha = 0.68f),
                border = BorderStroke(1.dp, Color.White.copy(alpha = 0.14f)),
                modifier = Modifier.fillMaxWidth()
            ) {
                Row(
                    modifier = Modifier
                        .fillMaxWidth()
                        .padding(horizontal = 4.dp, vertical = 4.dp),
                    verticalAlignment = Alignment.CenterVertically
                ) {
                    IconButton(onClick = onClose) {
                        Icon(
                            imageVector = Icons.AutoMirrored.Outlined.ArrowBack,
                            contentDescription = "关闭预览",
                            tint = Color.White
                        )
                    }
                    Column(modifier = Modifier.weight(1f)) {
                        Row(verticalAlignment = Alignment.CenterVertically) {
                            Text(
                                text = formatMiddleEllipsis(currentEntry.name, 24),
                                style = MaterialTheme.typography.titleSmall,
                                color = Color.White,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                                modifier = Modifier.weight(1f, fill = false)
                            )
                            if (currentEntry.inCryptScope) {
                                Spacer(modifier = Modifier.width(6.dp))
                                Icon(
                                    imageVector = Icons.Outlined.Lock,
                                    contentDescription = "加密作用域",
                                    tint = MaterialTheme.semanticColors.mediaAccentWarm,
                                    modifier = Modifier.size(15.dp)
                                )
                            }
                        }
                        Text(
                            text = "${pagerState.currentPage + 1} / ${images.size}",
                            style = MaterialTheme.typography.labelSmall.merge(TabularNumberStyle),
                            color = Color.White.copy(alpha = 0.78f)
                        )
                    }
                    IconButton(onClick = { showExifSheet = true }) {
                        Icon(
                            imageVector = Icons.Outlined.Info,
                            contentDescription = "图片与 EXIF 信息",
                            tint = Color.White
                        )
                    }
                    IconButton(onClick = { onDownload(currentEntry) }) {
                        Icon(
                            imageVector = Icons.Outlined.Download,
                            contentDescription = "下载图片",
                            tint = Color.White
                        )
                    }
                    IconButton(onClick = { onOpenExternal(currentEntry) }) {
                        Icon(
                            imageVector = Icons.AutoMirrored.Outlined.OpenInNew,
                            contentDescription = "用外部应用打开",
                            tint = Color.White
                        )
                    }
                }
            }
        }

        // 底部通透悬浮文件信息胶囊
        AnimatedVisibility(
            visible = chromeVisible,
            enter = fadeIn(),
            exit = fadeOut(),
            modifier = Modifier
                .align(Alignment.BottomCenter)
                .navigationBarsPadding()
                .padding(horizontal = 16.dp, vertical = 14.dp)
        ) {
            Surface(
                shape = RoundedCornerShape(999.dp),
                color = MaterialTheme.semanticColors.mediaOverlayScrim.copy(alpha = 0.68f),
                border = BorderStroke(1.dp, Color.White.copy(alpha = 0.14f))
            ) {
                Row(
                    modifier = Modifier.padding(horizontal = 16.dp, vertical = 10.dp),
                    horizontalArrangement = Arrangement.spacedBy(10.dp),
                    verticalAlignment = Alignment.CenterVertically
                ) {
                    Text(
                        text = buildString {
                            append(formatByteSize(currentEntry.size))
                            if (currentEntry.modTime > 0L) {
                                append(" · ")
                                append(formatRelativeTime(currentEntry.modTime))
                            }
                        },
                        style = MaterialTheme.typography.labelMedium.merge(TabularNumberStyle),
                        color = Color.White.copy(alpha = 0.9f)
                    )
                    if (currentEntry.inCryptScope) {
                        Surface(
                            color = Color.White.copy(alpha = 0.16f),
                            shape = RoundedCornerShape(999.dp)
                        ) {
                            Text(
                                text = "私密隔离",
                                style = MaterialTheme.typography.labelSmall,
                                color = Color.White,
                                modifier = Modifier.padding(horizontal = 8.dp, vertical = 2.dp)
                            )
                        }
                    }
                }
            }
        }

        if (showExifSheet) {
            ModalBottomSheet(onDismissRequest = { showExifSheet = false }) {
                Column(
                    modifier = Modifier
                        .fillMaxWidth()
                        .padding(horizontal = 20.dp)
                        .padding(bottom = 28.dp),
                    verticalArrangement = Arrangement.spacedBy(10.dp)
                ) {
                    Text("图片信息与 EXIF", style = MaterialTheme.typography.titleLarge)
                    LightboxInfoRow("文件名", currentEntry.name)
                    LightboxInfoRow("路径", currentEntry.path)
                    LightboxInfoRow("大小", formatByteSize(currentEntry.size))
                    val modText = formatRelativeTime(currentEntry.modTime)
                    if (modText.isNotBlank()) LightboxInfoRow("时间", modText)
                    LightboxInfoRow(
                        "缓存策略",
                        if (currentEntry.inCryptScope) "私密隔离（锁定即清空）" else "标准私有缓存"
                    )
                    HorizontalDivider()
                    Text(
                        "拍摄参数（纯内存解析，不落盘）",
                        style = MaterialTheme.typography.titleSmall,
                        color = MaterialTheme.colorScheme.onSurfaceVariant
                    )
                    when {
                        exifLoading -> {
                            Box(
                                modifier = Modifier
                                    .fillMaxWidth()
                                    .padding(vertical = 18.dp),
                                contentAlignment = Alignment.Center
                            ) {
                                CircularProgressIndicator(strokeWidth = 2.5.dp)
                            }
                        }

                        exifError != null -> {
                            Text(
                                text = exifError.orEmpty(),
                                style = MaterialTheme.typography.bodySmall,
                                color = MaterialTheme.colorScheme.error
                            )
                        }

                        else -> {
                            val resp = exifResponse
                            val rows = resp?.takeIf { it.supported }?.let { formatExifDetailRows(it.exif) }.orEmpty()
                            if (rows.isEmpty()) {
                                Text(
                                    text = "该图片不含 JPEG EXIF 拍摄信息或格式非 JPEG。",
                                    style = MaterialTheme.typography.bodySmall,
                                    color = MaterialTheme.colorScheme.onSurfaceVariant
                                )
                            } else {
                                rows.forEach { (label, value) ->
                                    LightboxInfoRow(label, value)
                                }
                            }
                        }
                    }
                    Spacer(modifier = Modifier.height(6.dp))
                    OutlinedButton(
                        onClick = { showExifSheet = false },
                        modifier = Modifier.fillMaxWidth()
                    ) {
                        Text("关闭")
                    }
                }
            }
        }
    }
}

@Composable
private fun LightboxInfoRow(label: String, value: String) {
    Row(modifier = Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween) {
        Text(
            text = label,
            style = MaterialTheme.typography.bodyMedium,
            color = MaterialTheme.colorScheme.onSurfaceVariant
        )
        Spacer(modifier = Modifier.width(12.dp))
        Text(
            text = value,
            style = MaterialTheme.typography.bodyMedium.merge(TabularNumberStyle),
            maxLines = 2,
            overflow = TextOverflow.Ellipsis
        )
    }
}

@Composable
private fun ZoomableLightboxImage(
    imageUrl: String,
    contentDescription: String,
    imageLoader: coil3.ImageLoader,
    isActivePage: Boolean,
    onTap: () -> Unit,
    onZoomChanged: (Boolean) -> Unit
) {
    var scale by remember { mutableFloatStateOf(1f) }
    var offset by remember { mutableStateOf(Offset.Zero) }
    var containerSize by remember { mutableStateOf(IntSize.Zero) }

    LaunchedEffect(isActivePage) {
        if (!isActivePage && (scale != 1f || offset != Offset.Zero)) {
            scale = 1f
            offset = Offset.Zero
        }
    }

    LaunchedEffect(scale) {
        onZoomChanged(scale > 1.01f)
    }

    fun clampOffset(raw: Offset, curScale: Float): Offset {
        if (curScale <= 1.01f || containerSize.width == 0 || containerSize.height == 0) {
            return Offset.Zero
        }
        val maxX = (containerSize.width * (curScale - 1f)) / 2f
        val maxY = (containerSize.height * (curScale - 1f)) / 2f
        return Offset(
            x = raw.x.coerceIn(-maxX, maxX),
            y = raw.y.coerceIn(-maxY, maxY)
        )
    }

    Box(
        modifier = Modifier
            .fillMaxSize()
            .onSizeChanged { containerSize = it }
            .pointerInput(Unit) {
                detectTapGestures(
                    onTap = { onTap() },
                    onDoubleTap = {
                        if (scale > 1.15f) {
                            scale = 1f
                            offset = Offset.Zero
                        } else {
                            scale = 2.5f
                            offset = Offset.Zero
                        }
                    }
                )
            }
            .pointerInput(Unit) {
                awaitEachGesture {
                    awaitFirstDown(requireUnconsumed = false)
                    do {
                        val event = awaitPointerEvent()
                        val pointerCount = event.changes.count { it.pressed }
                        if (pointerCount >= 2) {
                            val zoomChange = event.calculateZoom()
                            val panChange = event.calculatePan()
                            val nextScale = (scale * zoomChange).coerceIn(1f, 5f)
                            val nextOffset = clampOffset(offset + panChange, nextScale)
                            scale = nextScale
                            offset = nextOffset
                            event.changes.forEach { if (it.positionChanged()) it.consume() }
                        } else if (pointerCount == 1 && scale > 1.01f) {
                            val panChange = event.calculatePan()
                            if (panChange != Offset.Zero) {
                                offset = clampOffset(offset + panChange, scale)
                                event.changes.forEach { if (it.positionChanged()) it.consume() }
                            }
                        }
                    } while (event.changes.any { it.pressed })
                }
            },
        contentAlignment = Alignment.Center
    ) {
        SubcomposeAsyncImage(
            model = imageUrl,
            contentDescription = contentDescription,
            imageLoader = imageLoader,
            contentScale = ContentScale.Fit,
            modifier = Modifier
                .fillMaxSize()
                .graphicsLayer {
                    scaleX = scale
                    scaleY = scale
                    translationX = offset.x
                    translationY = offset.y
                }
        ) {
            val imgState by painter.state.collectAsState()
            when (imgState) {
                is AsyncImagePainter.State.Loading -> {
                    CircularProgressIndicator(color = Color.White.copy(alpha = 0.85f))
                }

                is AsyncImagePainter.State.Error -> {
                    Column(
                        horizontalAlignment = Alignment.CenterHorizontally,
                        verticalArrangement = Arrangement.spacedBy(8.dp)
                    ) {
                        Icon(
                            imageVector = Icons.Outlined.BrokenImage,
                            contentDescription = null,
                            tint = Color.White.copy(alpha = 0.7f),
                            modifier = Modifier.size(48.dp)
                        )
                        Text(
                            text = "图片加载失败或格式超出预览上限",
                            style = MaterialTheme.typography.bodyMedium,
                            color = Color.White.copy(alpha = 0.75f)
                        )
                    }
                }

                else -> SubcomposeAsyncImageContent()
            }
        }
    }
}
