package io.rockpan.app.ui.screens.syncmount

import android.graphics.Rect as AndroidRect
import android.util.Size
import androidx.camera.core.Camera
import androidx.camera.core.CameraSelector
import androidx.camera.core.FocusMeteringAction
import androidx.camera.core.ImageAnalysis
import androidx.camera.core.Preview
import androidx.camera.core.resolutionselector.ResolutionSelector
import androidx.camera.core.resolutionselector.ResolutionStrategy
import androidx.camera.lifecycle.ProcessCameraProvider
import androidx.camera.view.PreviewView
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.gestures.detectTapGestures
import androidx.compose.foundation.gestures.detectTransformGestures
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.outlined.BrightnessLow
import androidx.compose.material.icons.outlined.Exposure
import androidx.compose.material.icons.outlined.FlashOff
import androidx.compose.material.icons.outlined.FlashOn
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Slider
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableFloatStateOf
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.geometry.CornerRadius
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Rect
import androidx.compose.ui.geometry.RoundRect
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.Path
import androidx.compose.ui.graphics.PathFillType
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.hapticfeedback.HapticFeedbackType
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalHapticFeedback
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import androidx.compose.ui.viewinterop.AndroidView
import androidx.core.content.ContextCompat
import androidx.lifecycle.compose.LocalLifecycleOwner
import kotlinx.coroutines.delay
import zxingcpp.BarcodeReader
import java.util.concurrent.Executors
import java.util.concurrent.TimeUnit
import java.util.concurrent.atomic.AtomicBoolean
import java.util.concurrent.atomic.AtomicLong
import java.util.concurrent.atomic.AtomicReference
import kotlin.math.roundToInt

private val ZOOM_PRESETS = listOf(1.0f, 1.5f, 2.0f)

@Composable
internal fun QrCameraScannerView(
    chunkProgressText: String?,
    solvedBlocks: Int = 0,
    totalBlocks: Int = 0,
    scanPauseState: SyncMountScanPauseState = SyncMountScanPauseState.NONE,
    hapticPulseKey: Int = 0,
    onQrDetected: (String) -> Unit,
    modifier: Modifier = Modifier
) {
    val context = LocalContext.current
    val lifecycleOwner = LocalLifecycleOwner.current
    val haptic = LocalHapticFeedback.current
    val executor = remember { Executors.newSingleThreadExecutor() }

    val latestOnQrDetected by rememberUpdatedState(onQrDetected)
    val pauseStateRef = remember { AtomicReference(SyncMountScanPauseState.NONE) }
    LaunchedEffect(scanPauseState) {
        pauseStateRef.set(scanPauseState)
    }

    // 每捕获到 1 帧新分片/喷泉液滴时触发轻微触觉反馈。
    LaunchedEffect(hapticPulseKey) {
        if (hapticPulseKey > 0) {
            haptic.performHapticFeedback(HapticFeedbackType.TextHandleMove)
        }
    }

    val barcodeReader = remember {
        BarcodeReader(
            BarcodeReader.Options(
                formats = setOf(BarcodeReader.Format.QR_CODE),
                tryHarder = true,
                tryRotate = true,
                tryInvert = true,
                maxNumberOfSymbols = 1
            )
        )
    }

    var cameraRef by remember { mutableStateOf<Camera?>(null) }
    var previewViewRef by remember { mutableStateOf<PreviewView?>(null) }
    val isDisposed = remember { AtomicBoolean(false) }
    val cameraProviderRef = remember { AtomicReference<ProcessCameraProvider?>(null) }
    val analysisRef = remember { AtomicReference<ImageAnalysis?>(null) }
    var torchEnabled by remember { mutableStateOf(false) }
    var zoomRatio by remember { mutableFloatStateOf(1.0f) }
    var minZoom by remember { mutableFloatStateOf(1.0f) }
    var maxZoom by remember { mutableFloatStateOf(1.0f) }
    var showExposureBar by remember { mutableStateOf(false) }
    var exposureIndex by remember { mutableIntStateOf(0) }
    var exposureMin by remember { mutableIntStateOf(0) }
    var exposureMax by remember { mutableIntStateOf(0) }
    var focusIndicator by remember { mutableStateOf<Offset?>(null) }

    val lastText = remember { AtomicReference("") }
    val lastEmitMs = remember { AtomicLong(0L) }

    LaunchedEffect(focusIndicator) {
        if (focusIndicator != null) {
            delay(900L)
            focusIndicator = null
        }
    }

    DisposableEffect(Unit) {
        onDispose {
            isDisposed.set(true)
            runCatching { cameraRef?.cameraControl?.enableTorch(false) }
            runCatching { analysisRef.getAndSet(null)?.clearAnalyzer() }
            runCatching { cameraProviderRef.getAndSet(null)?.unbindAll() }
            cameraRef = null
            previewViewRef = null
            executor.shutdown()
        }
    }

    fun applyZoom(target: Float) {
        val clamped = target.coerceIn(minZoom, maxZoom)
        zoomRatio = clamped
        cameraRef?.cameraControl?.setZoomRatio(clamped)
    }

    fun applyExposure(index: Int) {
        val clamped = index.coerceIn(exposureMin, exposureMax)
        exposureIndex = clamped
        cameraRef?.cameraControl?.setExposureCompensationIndex(clamped)
    }

    Box(
        modifier = modifier
            .pointerInput(Unit) {
                detectTransformGestures { _, _, zoom, _ ->
                    if (zoom != 1f) {
                        applyZoom(zoomRatio * zoom)
                    }
                }
            }
            .pointerInput(Unit) {
                detectTapGestures { tapOffset ->
                    val pv = previewViewRef ?: return@detectTapGestures
                    val cam = cameraRef ?: return@detectTapGestures
                    if (pv.width <= 0 || pv.height <= 0) return@detectTapGestures
                    val point = pv.meteringPointFactory.createPoint(tapOffset.x, tapOffset.y)
                    val action = FocusMeteringAction.Builder(point, FocusMeteringAction.FLAG_AF or FocusMeteringAction.FLAG_AE)
                        .setAutoCancelDuration(3, TimeUnit.SECONDS)
                        .build()
                    if (cam.cameraInfo.isFocusMeteringSupported(action)) {
                        focusIndicator = tapOffset
                        runCatching { cam.cameraControl.startFocusAndMetering(action) }
                    }
                }
            }
    ) {
        AndroidView(
            modifier = Modifier.fillMaxSize(),
            factory = { ctx ->
                val previewView = PreviewView(ctx).apply {
                    scaleType = PreviewView.ScaleType.FILL_CENTER
                }
                previewViewRef = previewView
                val providerFuture = ProcessCameraProvider.getInstance(ctx)
                providerFuture.addListener({
                    if (isDisposed.get()) return@addListener
                    val provider = runCatching { providerFuture.get() }.getOrNull() ?: return@addListener
                    if (isDisposed.get()) return@addListener
                    val resolutionSelector = ResolutionSelector.Builder()
                        .setResolutionStrategy(
                            ResolutionStrategy(
                                Size(1920, 1080),
                                ResolutionStrategy.FALLBACK_RULE_CLOSEST_HIGHER_THEN_LOWER
                            )
                        )
                        .build()

                    val preview = Preview.Builder()
                        .setResolutionSelector(resolutionSelector)
                        .build()
                        .also {
                            it.setSurfaceProvider(previewView.surfaceProvider)
                        }

                    val analysis = ImageAnalysis.Builder()
                        .setResolutionSelector(resolutionSelector)
                        .setBackpressureStrategy(ImageAnalysis.STRATEGY_KEEP_ONLY_LATEST)
                        .build()

                    // 在单线程分析器内复用矩形与零拷贝 Direct ByteBuffer，避免每帧分配 ~921 KB 引发 GC 抖动。
                    val reusableCropRect = AndroidRect()
                    var frameCounter = 0

                    analysis.setAnalyzer(executor) { imageProxy ->
                        try {
                            if (isDisposed.get()) return@setAnalyzer
                            val w = imageProxy.width
                            val h = imageProxy.height
                            if (w <= 0 || h <= 0) return@setAnalyzer

                            frameCounter = (frameCounter + 1) and 0x7FFFFFFF
                            val side = (minOf(w, h) * 0.68f).roundToInt().coerceAtLeast(1)
                            val left = ((w - side) / 2).coerceIn(0, w - 1)
                            val top = ((h - side) / 2).coerceIn(0, h - 1)
                            val right = (left + side).coerceAtMost(w)
                            val bottom = (top + side).coerceAtMost(h)
                            reusableCropRect.set(left, top, right, bottom)
                            imageProxy.setCropRect(reusableCropRect)

                            var results = runCatching { barcodeReader.read(imageProxy) }.getOrNull().orEmpty()
                            // 每 4 帧若中心 68% 框未命中，兜底扫一次全画面，避免大码贴边时漏检。
                            if (results.isEmpty() && frameCounter % 4 == 0) {
                                reusableCropRect.set(0, 0, w, h)
                                imageProxy.setCropRect(reusableCropRect)
                                results = runCatching { barcodeReader.read(imageProxy) }.getOrNull().orEmpty()
                            }

                            val txt = results.firstOrNull()?.text?.trim('\r', '\n').orEmpty()
                            if (txt.isNotEmpty()) {
                                // 修复报错死循环：按会话 ID（SID/JTI）与精确单码文本双重暂停拦截，
                                // 直到用户点击「重试」、重置扫描或对准不同会话二维码才放行。
                                if (pauseStateRef.get().shouldBlock(txt)) {
                                    return@setAnalyzer
                                }
                                val now = System.currentTimeMillis()
                                val prev = lastText.get()
                                if (txt != prev || now - lastEmitMs.get() > 1500L) {
                                    lastText.set(txt)
                                    lastEmitMs.set(now)
                                    ContextCompat.getMainExecutor(ctx).execute {
                                        if (!isDisposed.get()) {
                                            latestOnQrDetected(txt)
                                        }
                                    }
                                }
                            }
                        } finally {
                            imageProxy.close()
                        }
                    }

                    runCatching {
                        if (isDisposed.get()) return@addListener
                        cameraProviderRef.set(provider)
                        analysisRef.set(analysis)
                        provider.unbindAll()
                        val bound = provider.bindToLifecycle(
                            lifecycleOwner,
                            CameraSelector.DEFAULT_BACK_CAMERA,
                            preview,
                            analysis
                        )
                        if (isDisposed.get()) {
                            runCatching { bound.cameraControl.enableTorch(false) }
                            runCatching { analysisRef.getAndSet(null)?.clearAnalyzer() }
                            runCatching { cameraProviderRef.getAndSet(null)?.unbindAll() }
                            cameraRef = null
                            return@addListener
                        }
                        cameraRef = bound
                        val zState = bound.cameraInfo.zoomState.value
                        if (zState != null) {
                            minZoom = zState.minZoomRatio.coerceAtLeast(1.0f)
                            maxZoom = zState.maxZoomRatio.coerceAtLeast(minZoom)
                            zoomRatio = zState.zoomRatio.coerceIn(minZoom, maxZoom)
                        }
                        val eState = bound.cameraInfo.exposureState
                        if (eState.isExposureCompensationSupported) {
                            exposureMin = eState.exposureCompensationRange.lower
                            exposureMax = eState.exposureCompensationRange.upper
                            exposureIndex = eState.exposureCompensationIndex
                        }
                    }
                }, ContextCompat.getMainExecutor(ctx))
                previewView
            }
        )

        // 取景框遮罩、引导框与点按对焦环
        Canvas(modifier = Modifier.fillMaxSize()) {
            val boxSize = size.minDimension * 0.68f
            val left = (size.width - boxSize) / 2f
            val top = (size.height - boxSize) / 2f
            val cutout = Rect(left, top, left + boxSize, top + boxSize)

            val overlay = Path().apply {
                fillType = PathFillType.EvenOdd
                addRect(Rect(Offset.Zero, size))
                addRoundRect(RoundRect(cutout, CornerRadius(24f, 24f)))
            }
            drawPath(overlay, Color.Black.copy(alpha = 0.52f))
            drawRoundRect(
                color = Color.White,
                topLeft = cutout.topLeft,
                size = cutout.size,
                cornerRadius = CornerRadius(24f, 24f),
                style = Stroke(width = 4f)
            )

            focusIndicator?.let { center ->
                drawCircle(
                    color = Color.White.copy(alpha = 0.9f),
                    radius = 34f,
                    center = center,
                    style = Stroke(width = 3f)
                )
            }
        }

        // 右上角光学快捷控制：曝光调节 + 手电筒
        Row(
            modifier = Modifier
                .align(Alignment.TopEnd)
                .padding(10.dp),
            horizontalArrangement = Arrangement.spacedBy(6.dp)
        ) {
            if (exposureMax > exposureMin) {
                IconButton(onClick = { showExposureBar = !showExposureBar }) {
                    Surface(
                        shape = RoundedCornerShape(50),
                        color = if (showExposureBar || exposureIndex != 0) {
                            MaterialTheme.colorScheme.primary.copy(alpha = 0.85f)
                        } else {
                            Color.Black.copy(alpha = 0.45f)
                        }
                    ) {
                        Icon(
                            imageVector = Icons.Outlined.Exposure,
                            contentDescription = "调节曝光防过曝",
                            tint = Color.White,
                            modifier = Modifier.padding(8.dp)
                        )
                    }
                }
            }
            if (cameraRef?.cameraInfo?.hasFlashUnit() == true) {
                IconButton(
                    onClick = {
                        val next = !torchEnabled
                        torchEnabled = next
                        cameraRef?.cameraControl?.enableTorch(next)
                    }
                ) {
                    Surface(
                        shape = RoundedCornerShape(50),
                        color = if (torchEnabled) {
                            MaterialTheme.colorScheme.primary.copy(alpha = 0.85f)
                        } else {
                            Color.Black.copy(alpha = 0.45f)
                        }
                    ) {
                        Icon(
                            imageVector = if (torchEnabled) Icons.Outlined.FlashOn else Icons.Outlined.FlashOff,
                            contentDescription = if (torchEnabled) "关闭手电筒" else "打开手电筒",
                            tint = Color.White,
                            modifier = Modifier.padding(8.dp)
                        )
                    }
                }
            }
        }

        // 暗室拍亮屏防过曝：曝光补偿滑块
        if (showExposureBar && exposureMax > exposureMin) {
            Surface(
                shape = RoundedCornerShape(14.dp),
                color = Color.Black.copy(alpha = 0.65f),
                modifier = Modifier
                    .align(Alignment.TopCenter)
                    .padding(top = 56.dp, start = 16.dp, end = 16.dp)
                    .fillMaxWidth()
            ) {
                Row(
                    modifier = Modifier.padding(horizontal = 12.dp, vertical = 4.dp),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(8.dp)
                ) {
                    Icon(
                        imageVector = Icons.Outlined.BrightnessLow,
                        contentDescription = null,
                        tint = Color.White,
                        modifier = Modifier.size(18.dp)
                    )
                    Slider(
                        value = exposureIndex.toFloat(),
                        onValueChange = { applyExposure(it.roundToInt()) },
                        valueRange = exposureMin.toFloat()..exposureMax.toFloat(),
                        modifier = Modifier.weight(1f)
                    )
                    Text(
                        text = if (exposureIndex > 0) "+$exposureIndex" else "$exposureIndex",
                        style = MaterialTheme.typography.labelSmall,
                        color = Color.White
                    )
                }
            }
        }

        // 底部控制与喷泉码/分片进度条
        Column(
            modifier = Modifier
                .align(Alignment.BottomCenter)
                .fillMaxWidth()
                .padding(horizontal = 14.dp, vertical = 12.dp),
            horizontalAlignment = Alignment.CenterHorizontally,
            verticalArrangement = Arrangement.spacedBy(8.dp)
        ) {
            // 变焦档位切换（1x / 1.5x / 2x）
            if (maxZoom > 1.05f) {
                Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    ZOOM_PRESETS.filter { it <= maxZoom + 0.05f }.forEach { preset ->
                        val active = kotlin.math.abs(zoomRatio - preset) < 0.2f
                        Surface(
                            onClick = { applyZoom(preset) },
                            shape = RoundedCornerShape(50),
                            color = if (active) {
                                MaterialTheme.colorScheme.primary
                            } else {
                                Color.Black.copy(alpha = 0.50f)
                            }
                        ) {
                            Text(
                                text = if (preset == preset.toInt().toFloat()) "${preset.toInt()}x" else "${preset}x",
                                style = MaterialTheme.typography.labelSmall,
                                fontWeight = FontWeight.SemiBold,
                                color = Color.White,
                                modifier = Modifier.padding(horizontal = 12.dp, vertical = 5.dp)
                            )
                        }
                    }
                }
            }

            if (!chunkProgressText.isNullOrBlank()) {
                Surface(
                    shape = RoundedCornerShape(16.dp),
                    color = MaterialTheme.colorScheme.primaryContainer.copy(alpha = 0.95f),
                    modifier = Modifier.fillMaxWidth()
                ) {
                    Column(
                        modifier = Modifier.padding(horizontal = 14.dp, vertical = 8.dp),
                        verticalArrangement = Arrangement.spacedBy(6.dp)
                    ) {
                        Text(
                            text = chunkProgressText,
                            style = MaterialTheme.typography.labelMedium,
                            color = MaterialTheme.colorScheme.onPrimaryContainer
                        )
                        if (totalBlocks > 0) {
                            LinearProgressIndicator(
                                progress = { (solvedBlocks.toFloat() / totalBlocks.toFloat()).coerceIn(0f, 1f) },
                                modifier = Modifier
                                    .fillMaxWidth()
                                    .height(5.dp)
                            )
                        }
                    }
                }
            }
        }
    }
}
