package io.rockpan.app.ui.screens.dlna

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.Pause
import androidx.compose.material.icons.filled.PlayArrow
import androidx.compose.material.icons.outlined.Cast
import androidx.compose.material.icons.outlined.CastConnected
import androidx.compose.material.icons.outlined.Forward10
import androidx.compose.material.icons.outlined.Refresh
import androidx.compose.material.icons.outlined.Replay10
import androidx.compose.material.icons.outlined.Stop
import androidx.compose.material.icons.outlined.Subtitles
import androidx.compose.material.icons.outlined.Tv
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.Card
import androidx.compose.material3.CardDefaults
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.FilledTonalButton
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.ModalBottomSheet
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.Slider
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.rememberModalBottomSheetState
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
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
import io.rockpan.app.data.model.DlnaCastRequest
import io.rockpan.app.data.model.DlnaControlRequest
import io.rockpan.app.data.model.DlnaDeviceDto
import io.rockpan.app.data.model.DriveFileEntryDto
import io.rockpan.app.ui.theme.TabularNumberStyle
import io.rockpan.app.utils.formatMiddleEllipsis
import kotlinx.coroutines.delay
import kotlinx.coroutines.isActive
import kotlinx.coroutines.launch

/**
 * 局域网 DLNA 投屏与遥控底部面板（A2-02）：
 * 自动发起 SSDP 发现、一键推送网盘媒体与自动匹配外挂字幕，并提供实时进度轮询与播放控制。
 */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun DlnaCastSheet(
    driveId: String,
    entry: DriveFileEntryDto,
    subtitlePath: String = "",
    apiClient: RockPanApiClient,
    onVaultLocked: () -> Unit,
    onCastStarted: () -> Unit = {},
    onFeedback: (String) -> Unit,
    onDismiss: () -> Unit
) {
    val sheetState = rememberModalBottomSheetState(skipPartiallyExpanded = true)
    val scope = rememberCoroutineScope()

    var isScanning by remember { mutableStateOf(false) }
    var devices by remember { mutableStateOf<List<DlnaDeviceDto>>(emptyList()) }
    var errorMessage by remember { mutableStateOf<String?>(null) }
    var castingControlUrl by remember { mutableStateOf<String?>(null) }
    var activeDevice by remember { mutableStateOf<DlnaDeviceDto?>(null) }
    var matchedSubtitle by remember { mutableStateOf(false) }
    var positionSec by remember { mutableIntStateOf(0) }
    var durationSec by remember { mutableIntStateOf(0) }
    var isDraggingSlider by remember { mutableStateOf(false) }
    var sliderPreviewSec by remember { mutableIntStateOf(0) }
    var isControlling by remember { mutableStateOf(false) }

    fun scanDevices() {
        if (isScanning) return
        scope.launch {
            isScanning = true
            errorMessage = null
            try {
                val res = apiClient.listDlnaDevices()
                devices = res.devices
            } catch (err: RockPanApiException) {
                if (err.isVaultLocked) {
                    onVaultLocked()
                    onDismiss()
                    return@launch
                }
                errorMessage = err.message
            } catch (err: Exception) {
                errorMessage = err.message ?: "扫描局域网投屏设备失败"
            } finally {
                isScanning = false
            }
        }
    }

    fun sendControl(controlUrl: String, action: String, targetSec: Int? = null, clearOnSuccess: Boolean = false) {
        scope.launch {
            isControlling = true
            try {
                apiClient.controlDlna(
                    DlnaControlRequest(
                        controlUrl = controlUrl,
                        action = action,
                        positionSec = targetSec
                    )
                )
                if (targetSec != null) {
                    positionSec = targetSec
                }
                if (clearOnSuccess) {
                    activeDevice = null
                    matchedSubtitle = false
                    positionSec = 0
                    durationSec = 0
                    onFeedback("已停止 DLNA 投屏")
                }
            } catch (err: RockPanApiException) {
                if (err.isVaultLocked) {
                    onVaultLocked()
                    onDismiss()
                    return@launch
                }
                onFeedback(err.message)
            } catch (err: Exception) {
                onFeedback(err.message ?: "DLNA 控制指令失败")
            } finally {
                isControlling = false
            }
        }
    }

    LaunchedEffect(Unit) {
        scanDevices()
    }

    LaunchedEffect(activeDevice?.controlUrl) {
        val url = activeDevice?.controlUrl ?: return@LaunchedEffect
        while (isActive) {
            delay(2_000L)
            if (isDraggingSlider) continue
            val posRes = runCatching {
                apiClient.controlDlna(DlnaControlRequest(controlUrl = url, action = "position"))
            }.getOrNull()
            if (posRes != null) {
                if (posRes.durationSec > 0) durationSec = posRes.durationSec
                positionSec = posRes.positionSec.coerceAtLeast(0)
            }
        }
    }

    ModalBottomSheet(
        onDismissRequest = onDismiss,
        sheetState = sheetState
    ) {
        Column(
            modifier = Modifier
                .fillMaxWidth()
                .padding(horizontal = 20.dp)
                .padding(bottom = 28.dp),
            verticalArrangement = Arrangement.spacedBy(12.dp)
        ) {
            Row(
                modifier = Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.SpaceBetween
            ) {
                Row(
                    verticalAlignment = Alignment.CenterVertically,
                    modifier = Modifier.weight(1f)
                ) {
                    Icon(
                        imageVector = if (activeDevice != null) Icons.Outlined.CastConnected else Icons.Outlined.Cast,
                        contentDescription = null,
                        tint = MaterialTheme.colorScheme.primary
                    )
                    Spacer(modifier = Modifier.width(10.dp))
                    Column {
                        Text("局域网 DLNA 投屏", style = MaterialTheme.typography.titleLarge)
                        Text(
                            text = formatMiddleEllipsis(entry.name, 28),
                            style = MaterialTheme.typography.bodySmall,
                            color = MaterialTheme.colorScheme.onSurfaceVariant,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis
                        )
                    }
                }
                IconButton(onClick = { scanDevices() }, enabled = !isScanning) {
                    Icon(Icons.Outlined.Refresh, contentDescription = "重新扫描设备")
                }
            }

            val connected = activeDevice
            if (connected != null) {
                Surface(
                    shape = RoundedCornerShape(18.dp),
                    color = MaterialTheme.colorScheme.primaryContainer,
                    modifier = Modifier.fillMaxWidth()
                ) {
                    Column(
                        modifier = Modifier.padding(16.dp),
                        verticalArrangement = Arrangement.spacedBy(12.dp)
                    ) {
                        Row(
                            modifier = Modifier.fillMaxWidth(),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.SpaceBetween
                        ) {
                            Column(modifier = Modifier.weight(1f)) {
                                Text(
                                    text = "正在投屏：${connected.friendlyName.ifBlank { connected.hostIp }}",
                                    style = MaterialTheme.typography.titleMedium,
                                    color = MaterialTheme.colorScheme.onPrimaryContainer,
                                    maxLines = 1,
                                    overflow = TextOverflow.Ellipsis
                                )
                                Text(
                                    text = connected.hostIp,
                                    style = MaterialTheme.typography.labelSmall.merge(TabularNumberStyle),
                                    color = MaterialTheme.colorScheme.onPrimaryContainer.copy(alpha = 0.78f)
                                )
                            }
                            if (matchedSubtitle) {
                                Surface(
                                    shape = RoundedCornerShape(999.dp),
                                    color = MaterialTheme.colorScheme.surface.copy(alpha = 0.72f)
                                ) {
                                    Row(
                                        modifier = Modifier.padding(horizontal = 8.dp, vertical = 4.dp),
                                        verticalAlignment = Alignment.CenterVertically
                                    ) {
                                        Icon(
                                            Icons.Outlined.Subtitles,
                                            contentDescription = null,
                                            modifier = Modifier.size(14.dp)
                                        )
                                        Spacer(modifier = Modifier.width(4.dp))
                                        Text("已带字幕", style = MaterialTheme.typography.labelSmall)
                                    }
                                }
                            }
                        }

                        val shownPos = if (isDraggingSlider) sliderPreviewSec else positionSec
                        val maxDur = durationSec.coerceAtLeast(shownPos).coerceAtLeast(1)
                        Column {
                            Slider(
                                value = (shownPos.toFloat() / maxDur.toFloat()).coerceIn(0f, 1f),
                                enabled = durationSec > 0,
                                onValueChange = { ratio ->
                                    isDraggingSlider = true
                                    sliderPreviewSec = (ratio * maxDur).toInt()
                                },
                                onValueChangeFinished = {
                                    val target = clampDlnaSeekSec(sliderPreviewSec, durationSec)
                                    isDraggingSlider = false
                                    sendControl(connected.controlUrl, "seek", targetSec = target)
                                }
                            )
                            Row(
                                modifier = Modifier.fillMaxWidth(),
                                horizontalArrangement = Arrangement.SpaceBetween
                            ) {
                                Text(
                                    formatDlnaSeconds(shownPos),
                                    style = MaterialTheme.typography.labelSmall.merge(TabularNumberStyle),
                                    color = MaterialTheme.colorScheme.onPrimaryContainer
                                )
                                Text(
                                    if (durationSec > 0) formatDlnaSeconds(durationSec) else "--:--",
                                    style = MaterialTheme.typography.labelSmall.merge(TabularNumberStyle),
                                    color = MaterialTheme.colorScheme.onPrimaryContainer
                                )
                            }
                        }

                        Row(
                            modifier = Modifier.fillMaxWidth(),
                            horizontalArrangement = Arrangement.SpaceEvenly,
                            verticalAlignment = Alignment.CenterVertically
                        ) {
                            IconButton(
                                enabled = !isControlling,
                                onClick = {
                                    val target = clampDlnaSeekSec(positionSec - 15, durationSec)
                                    sendControl(connected.controlUrl, "seek", targetSec = target)
                                }
                            ) {
                                Icon(Icons.Outlined.Replay10, contentDescription = "快退 15 秒")
                            }
                            FilledTonalButton(
                                enabled = !isControlling,
                                onClick = { sendControl(connected.controlUrl, "play") }
                            ) {
                                Icon(Icons.Filled.PlayArrow, contentDescription = null, modifier = Modifier.size(18.dp))
                                Spacer(modifier = Modifier.width(4.dp))
                                Text("播放")
                            }
                            FilledTonalButton(
                                enabled = !isControlling,
                                onClick = { sendControl(connected.controlUrl, "pause") }
                            ) {
                                Icon(Icons.Filled.Pause, contentDescription = null, modifier = Modifier.size(18.dp))
                                Spacer(modifier = Modifier.width(4.dp))
                                Text("暂停")
                            }
                            IconButton(
                                enabled = !isControlling,
                                onClick = {
                                    val target = clampDlnaSeekSec(positionSec + 15, durationSec)
                                    sendControl(connected.controlUrl, "seek", targetSec = target)
                                }
                            ) {
                                Icon(Icons.Outlined.Forward10, contentDescription = "快进 15 秒")
                            }
                        }

                        Button(
                            onClick = {
                                sendControl(connected.controlUrl, "stop", clearOnSuccess = true)
                            },
                            enabled = !isControlling,
                            colors = ButtonDefaults.buttonColors(
                                containerColor = MaterialTheme.colorScheme.error,
                                contentColor = MaterialTheme.colorScheme.onError
                            ),
                            modifier = Modifier.fillMaxWidth()
                        ) {
                            Icon(Icons.Outlined.Stop, contentDescription = null, modifier = Modifier.size(18.dp))
                            Spacer(modifier = Modifier.width(6.dp))
                            Text("停止投屏")
                        }
                    }
                }
            }

            if (isScanning && devices.isEmpty()) {
                Row(
                    modifier = Modifier
                        .fillMaxWidth()
                        .padding(vertical = 20.dp),
                    horizontalArrangement = Arrangement.Center,
                    verticalAlignment = Alignment.CenterVertically
                ) {
                    CircularProgressIndicator(strokeWidth = 2.5.dp, modifier = Modifier.size(20.dp))
                    Spacer(modifier = Modifier.width(10.dp))
                    Text("正在扫描同一局域网下的电视与投屏设备...")
                }
            } else if (!errorMessage.isNullOrBlank()) {
                Text(
                    text = errorMessage.orEmpty(),
                    style = MaterialTheme.typography.bodySmall,
                    color = MaterialTheme.colorScheme.error
                )
                OutlinedButton(onClick = { scanDevices() }, modifier = Modifier.fillMaxWidth()) {
                    Text("重新扫描")
                }
            } else if (devices.isEmpty()) {
                Surface(
                    shape = RoundedCornerShape(14.dp),
                    color = MaterialTheme.colorScheme.surfaceVariant,
                    modifier = Modifier.fillMaxWidth()
                ) {
                    Column(
                        modifier = Modifier.padding(16.dp),
                        verticalArrangement = Arrangement.spacedBy(6.dp)
                    ) {
                        Text("未发现可用的 DLNA 设备", style = MaterialTheme.typography.titleSmall)
                        Text(
                            "请确认手机与电视 / 投影仪连接同一 Wi-Fi，且电视端已开启 DLNA / 无线投屏接收服务。",
                            style = MaterialTheme.typography.bodySmall,
                            color = MaterialTheme.colorScheme.onSurfaceVariant
                        )
                    }
                }
                OutlinedButton(onClick = { scanDevices() }, modifier = Modifier.fillMaxWidth()) {
                    Text("重新扫描")
                }
            } else {
                Text(
                    text = "可用设备（${devices.size}）",
                    style = MaterialTheme.typography.labelLarge,
                    color = MaterialTheme.colorScheme.onSurfaceVariant
                )
                LazyColumn(
                    verticalArrangement = Arrangement.spacedBy(8.dp),
                    modifier = Modifier.fillMaxWidth()
                ) {
                    items(devices, key = { it.controlUrl.ifBlank { it.udn } }) { device ->
                        val isCastingThis = castingControlUrl == device.controlUrl
                        val isActiveThis = activeDevice?.controlUrl == device.controlUrl
                        Card(
                            shape = RoundedCornerShape(14.dp),
                            colors = CardDefaults.cardColors(
                                containerColor = if (isActiveThis) {
                                    MaterialTheme.colorScheme.secondaryContainer
                                } else {
                                    MaterialTheme.colorScheme.surfaceContainerLow
                                }
                            )
                        ) {
                            Row(
                                modifier = Modifier
                                    .fillMaxWidth()
                                    .padding(horizontal = 14.dp, vertical = 12.dp),
                                verticalAlignment = Alignment.CenterVertically
                            ) {
                                Icon(
                                    Icons.Outlined.Tv,
                                    contentDescription = null,
                                    tint = MaterialTheme.colorScheme.primary
                                )
                                Spacer(modifier = Modifier.width(12.dp))
                                Column(modifier = Modifier.weight(1f)) {
                                    Text(
                                        text = device.friendlyName.ifBlank { "局域网渲染器" },
                                        style = MaterialTheme.typography.titleSmall,
                                        maxLines = 1,
                                        overflow = TextOverflow.Ellipsis
                                    )
                                    Text(
                                        text = device.hostIp,
                                        style = MaterialTheme.typography.labelSmall.merge(TabularNumberStyle),
                                        color = MaterialTheme.colorScheme.onSurfaceVariant
                                    )
                                }
                                Button(
                                    enabled = castingControlUrl == null,
                                    onClick = {
                                        scope.launch {
                                            castingControlUrl = device.controlUrl
                                            errorMessage = null
                                            try {
                                                val res = apiClient.castToDlna(
                                                    DlnaCastRequest(
                                                        controlUrl = device.controlUrl,
                                                        driveId = driveId,
                                                        path = entry.path,
                                                        subtitlePath = subtitlePath
                                                    )
                                                )
                                                activeDevice = device
                                                matchedSubtitle = res.subtitleUrl.isNotBlank()
                                                positionSec = 0
                                                durationSec = 0
                                                onCastStarted()
                                                onFeedback(
                                                    if (matchedSubtitle) {
                                                        "已推送至 ${device.friendlyName}（已自动挂载字幕）"
                                                    } else {
                                                        "已推送至 ${device.friendlyName}"
                                                    }
                                                )
                                            } catch (err: RockPanApiException) {
                                                if (err.isVaultLocked) {
                                                    onVaultLocked()
                                                    onDismiss()
                                                    return@launch
                                                }
                                                errorMessage = err.message
                                            } catch (err: Exception) {
                                                errorMessage = err.message ?: "推送投屏失败"
                                            } finally {
                                                castingControlUrl = null
                                            }
                                        }
                                    }
                                ) {
                                    if (isCastingThis) {
                                        CircularProgressIndicator(
                                            color = MaterialTheme.colorScheme.onPrimary,
                                            strokeWidth = 2.dp,
                                            modifier = Modifier.size(16.dp)
                                        )
                                    } else {
                                        Text(if (isActiveThis) "重投" else "投屏")
                                    }
                                }
                            }
                        }
                    }
                }
            }
            Spacer(modifier = Modifier.height(2.dp))
        }
    }
}
