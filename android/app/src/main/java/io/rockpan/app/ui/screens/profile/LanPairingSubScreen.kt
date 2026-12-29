package io.rockpan.app.ui.screens.profile

import android.graphics.BitmapFactory
import android.util.Base64
import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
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
import androidx.compose.foundation.lazy.LazyRow
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.outlined.ArrowBack
import androidx.compose.material.icons.outlined.ContentCopy
import androidx.compose.material.icons.outlined.ContentPaste
import androidx.compose.material.icons.outlined.Devices
import androidx.compose.material.icons.outlined.LinkOff
import androidx.compose.material.icons.outlined.QrCode2
import androidx.compose.material.icons.outlined.Refresh
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.Card
import androidx.compose.material3.CardDefaults
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.FilterChip
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Surface
import androidx.compose.material3.Switch
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.platform.LocalClipboardManager
import androidx.compose.ui.text.AnnotatedString
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import io.rockpan.app.data.model.PairedPeerDto
import io.rockpan.app.ui.theme.TabularNumberStyle
import io.rockpan.app.utils.formatRelativeTime

@Composable
internal fun LanPairingSubScreen(
    state: ProfileUiState,
    viewModel: ProfileViewModel,
    onBack: () -> Unit,
    onShowHint: (String) -> Unit,
    showBackButton: Boolean = true,
    modifier: Modifier = Modifier
) {
    val clipboard = LocalClipboardManager.current
    val preview = remember(state.pairInputText) { parsePairUriPreview(state.pairInputText) }
    var selectedTargetUrl by remember(state.lanCandidates) {
        mutableStateOf(state.lanCandidates.firstOrNull().orEmpty())
    }
    var shareLabel by remember { mutableStateOf("RockPan 手机端") }
    var shareReadOnly by remember { mutableStateOf(true) }
    var pendingDeletePeer by remember { mutableStateOf<PairedPeerDto?>(null) }

    val qrBitmap = remember(state.createdPairQr?.qrDataUrl) {
        val rawUrl = state.createdPairQr?.qrDataUrl.orEmpty()
        if (!rawUrl.startsWith("data:image/png;base64,")) return@remember null
        val b64 = rawUrl.removePrefix("data:image/png;base64,")
        runCatching {
            val bytes = Base64.decode(b64, Base64.DEFAULT)
            BitmapFactory.decodeByteArray(bytes, 0, bytes.size)?.asImageBitmap()
        }.getOrNull()
    }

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
                    Text("局域网跨端配对", style = MaterialTheme.typography.titleLarge)
                }
                IconButton(onClick = { viewModel.refreshPairing() }) {
                    Icon(Icons.Outlined.Refresh, contentDescription = "刷新配对状态")
                }
            }
        }

        if (state.lanNotice.isNotBlank()) {
            item {
                Surface(
                    shape = RoundedCornerShape(12.dp),
                    color = MaterialTheme.colorScheme.secondaryContainer,
                    modifier = Modifier.fillMaxWidth()
                ) {
                    Text(
                        text = state.lanNotice,
                        style = MaterialTheme.typography.bodySmall,
                        color = MaterialTheme.colorScheme.onSecondaryContainer,
                        modifier = Modifier.padding(12.dp)
                    )
                }
            }
        }

        // 导入桌面端 / 对端配对链接
        item {
            Card(
                shape = RoundedCornerShape(18.dp),
                colors = CardDefaults.cardColors(containerColor = MaterialTheme.colorScheme.surface)
            ) {
                Column(
                    modifier = Modifier.padding(16.dp),
                    verticalArrangement = Arrangement.spacedBy(10.dp)
                ) {
                    Text("连接桌面端 / 其他节点", style = MaterialTheme.typography.titleMedium)
                    OutlinedTextField(
                        value = state.pairInputText,
                        onValueChange = { viewModel.updatePairInput(it) },
                        label = { Text("粘贴 rockpan://pair?... 配对链接") },
                        minLines = 2,
                        maxLines = 4,
                        trailingIcon = {
                            IconButton(onClick = {
                                val clip = clipboard.getText()?.text.orEmpty()
                                if (clip.isNotBlank()) {
                                    viewModel.updatePairInput(clip)
                                } else {
                                    onShowHint("剪贴板为空")
                                }
                            }) {
                                Icon(Icons.Outlined.ContentPaste, contentDescription = "从剪贴板粘贴")
                            }
                        },
                        modifier = Modifier.fillMaxWidth()
                    )

                    if (preview != null) {
                        Surface(
                            shape = RoundedCornerShape(12.dp),
                            color = MaterialTheme.colorScheme.surfaceContainerLow,
                            modifier = Modifier.fillMaxWidth()
                        ) {
                            Column(
                                modifier = Modifier.padding(12.dp),
                                verticalArrangement = Arrangement.spacedBy(4.dp)
                            ) {
                                Text("链接预览（鉴权码已隐藏）：${preview.label}", style = MaterialTheme.typography.labelLarge)
                                Text("地址：${preview.davUrl}", style = MaterialTheme.typography.bodySmall)
                                Text(
                                    "账户：${preview.user.ifBlank { "默认" }} · 鉴权凭据：${if (preview.hasKey) "已携带" else "缺失"}",
                                    style = MaterialTheme.typography.labelSmall
                                )
                            }
                        }
                    }

                    Row(
                        modifier = Modifier.fillMaxWidth(),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.SpaceBetween
                    ) {
                        Text("以只读模式挂载（推荐）", style = MaterialTheme.typography.bodyMedium)
                        Switch(
                            checked = state.pairImportReadOnly,
                            onCheckedChange = { viewModel.updatePairImportReadOnly(it) }
                        )
                    }

                    if (!state.pairError.isNullOrBlank()) {
                        Text(
                            text = state.pairError,
                            style = MaterialTheme.typography.bodySmall,
                            color = MaterialTheme.colorScheme.error
                        )
                    }

                    Button(
                        onClick = { viewModel.importPairUri() },
                        enabled = !state.isMutatingPair && state.pairInputText.isNotBlank(),
                        modifier = Modifier.fillMaxWidth()
                    ) {
                        if (state.isMutatingPair) {
                            CircularProgressIndicator(
                                color = MaterialTheme.colorScheme.onPrimary,
                                strokeWidth = 2.dp,
                                modifier = Modifier.size(16.dp)
                            )
                            Spacer(modifier = Modifier.width(8.dp))
                        }
                        Text("导入并挂载")
                    }
                }
            }
        }

        // 生成本机配对二维码
        item {
            Card(
                shape = RoundedCornerShape(18.dp),
                colors = CardDefaults.cardColors(containerColor = MaterialTheme.colorScheme.surface)
            ) {
                Column(
                    modifier = Modifier.padding(16.dp),
                    verticalArrangement = Arrangement.spacedBy(10.dp)
                ) {
                    Row(verticalAlignment = Alignment.CenterVertically) {
                        Icon(Icons.Outlined.QrCode2, contentDescription = null, tint = MaterialTheme.colorScheme.primary)
                        Spacer(modifier = Modifier.width(8.dp))
                        Text("生成本机配对二维码", style = MaterialTheme.typography.titleMedium)
                    }
                    if (state.lanCandidates.isNotEmpty()) {
                        LazyRow(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                            items(state.lanCandidates, key = { it }) { url ->
                                FilterChip(
                                    selected = selectedTargetUrl == url,
                                    onClick = { selectedTargetUrl = url },
                                    label = { Text(url, maxLines = 1, overflow = TextOverflow.Ellipsis) }
                                )
                            }
                        }
                    }
                    OutlinedTextField(
                        value = shareLabel,
                        onValueChange = { shareLabel = it },
                        label = { Text("设备显示名称") },
                        singleLine = true,
                        modifier = Modifier.fillMaxWidth()
                    )
                    Row(
                        modifier = Modifier.fillMaxWidth(),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.SpaceBetween
                    ) {
                        Text("仅允许只读访问", style = MaterialTheme.typography.bodyMedium)
                        Switch(
                            checked = shareReadOnly,
                            onCheckedChange = { shareReadOnly = it }
                        )
                    }
                    OutlinedButton(
                        onClick = { viewModel.generatePairQr(selectedTargetUrl, shareLabel, shareReadOnly) },
                        enabled = !state.isMutatingPair,
                        modifier = Modifier.fillMaxWidth()
                    ) {
                        Text("生成 15 分钟有效二维码")
                    }

                    val qr = state.createdPairQr
                    if (qr != null) {
                        Column(
                            horizontalAlignment = Alignment.CenterHorizontally,
                            verticalArrangement = Arrangement.spacedBy(8.dp),
                            modifier = Modifier.fillMaxWidth()
                        ) {
                            if (qrBitmap != null) {
                                Surface(
                                    shape = RoundedCornerShape(12.dp),
                                    color = Color.White,
                                    modifier = Modifier.padding(top = 6.dp)
                                ) {
                                    Image(
                                        bitmap = qrBitmap,
                                        contentDescription = "局域网配对二维码",
                                        modifier = Modifier
                                            .size(200.dp)
                                            .padding(10.dp)
                                            .background(Color.White)
                                    )
                                }
                            }
                            Text(
                                text = qr.davUrl,
                                style = MaterialTheme.typography.labelSmall.merge(TabularNumberStyle),
                                color = MaterialTheme.colorScheme.onSurfaceVariant
                            )
                            TextButton(onClick = {
                                clipboard.setText(AnnotatedString(qr.pairUri))
                                onShowHint("已复制配对链接")
                            }) {
                                Icon(Icons.Outlined.ContentCopy, contentDescription = null, modifier = Modifier.size(16.dp))
                                Spacer(modifier = Modifier.width(6.dp))
                                Text("复制配对链接")
                            }
                        }
                    }
                }
            }
        }

        // 已配对节点列表
        item {
            Text(
                "已配对设备（${state.pairedPeers.size}）",
                style = MaterialTheme.typography.titleSmall,
                color = MaterialTheme.colorScheme.onSurfaceVariant
            )
        }
        if (state.pairedPeers.isEmpty()) {
            item {
                Text(
                    "暂无已配对的局域网设备。可在电脑端生成二维码后粘贴链接或通过系统相机扫码直达本页。",
                    style = MaterialTheme.typography.bodySmall,
                    color = MaterialTheme.colorScheme.onSurfaceVariant
                )
            }
        } else {
            items(state.pairedPeers, key = { it.id }) { peer ->
                Card(
                    shape = RoundedCornerShape(16.dp),
                    colors = CardDefaults.cardColors(containerColor = MaterialTheme.colorScheme.surface)
                ) {
                    Row(
                        modifier = Modifier
                            .fillMaxWidth()
                            .padding(14.dp),
                        verticalAlignment = Alignment.CenterVertically
                    ) {
                        Icon(
                            Icons.Outlined.Devices,
                            contentDescription = null,
                            tint = MaterialTheme.colorScheme.primary
                        )
                        Spacer(modifier = Modifier.width(12.dp))
                        Column(modifier = Modifier.weight(1f)) {
                            Row(
                                verticalAlignment = Alignment.CenterVertically,
                                horizontalArrangement = Arrangement.spacedBy(6.dp)
                            ) {
                                Text(
                                    text = peer.label.ifBlank { peer.id },
                                    style = MaterialTheme.typography.titleSmall,
                                    maxLines = 1,
                                    overflow = TextOverflow.Ellipsis
                                )
                                Surface(
                                    shape = RoundedCornerShape(6.dp),
                                    color = if (peer.mounted) {
                                        MaterialTheme.colorScheme.tertiaryContainer
                                    } else {
                                        MaterialTheme.colorScheme.surfaceVariant
                                    }
                                ) {
                                    Text(
                                        text = if (peer.mounted) "已挂载" else "未挂载",
                                        style = MaterialTheme.typography.labelSmall,
                                        modifier = Modifier.padding(horizontal = 6.dp, vertical = 2.dp)
                                    )
                                }
                                if (peer.readOnly) {
                                    Surface(
                                        shape = RoundedCornerShape(6.dp),
                                        color = MaterialTheme.colorScheme.surfaceVariant
                                    ) {
                                        Text(
                                            text = "只读",
                                            style = MaterialTheme.typography.labelSmall,
                                            modifier = Modifier.padding(horizontal = 6.dp, vertical = 2.dp)
                                        )
                                    }
                                }
                            }
                            Text(
                                text = peer.davUrl,
                                style = MaterialTheme.typography.bodySmall,
                                color = MaterialTheme.colorScheme.onSurfaceVariant,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis
                            )
                            val pairedTime = formatRelativeTime(peer.pairedAt)
                            if (pairedTime.isNotBlank()) {
                                Text(
                                    text = "配对于 $pairedTime",
                                    style = MaterialTheme.typography.labelSmall,
                                    color = MaterialTheme.colorScheme.onSurfaceVariant
                                )
                            }
                        }
                        IconButton(onClick = { pendingDeletePeer = peer }) {
                            Icon(
                                Icons.Outlined.LinkOff,
                                contentDescription = "解除配对",
                                tint = MaterialTheme.colorScheme.error
                            )
                        }
                    }
                }
            }
        }
        item { Spacer(modifier = Modifier.height(12.dp)) }
    }

    val targetPeer = pendingDeletePeer
    if (targetPeer != null) {
        AlertDialog(
            onDismissRequest = { pendingDeletePeer = null },
            title = { Text("解除设备配对") },
            text = { Text("确定解除与「${targetPeer.label.ifBlank { targetPeer.davUrl }}」的局域网配对并卸载对应节点吗？") },
            confirmButton = {
                TextButton(
                    colors = ButtonDefaults.textButtonColors(contentColor = MaterialTheme.colorScheme.error),
                    onClick = {
                        pendingDeletePeer = null
                        viewModel.deletePairedPeer(targetPeer.id)
                    }
                ) {
                    Text("解除配对")
                }
            },
            dismissButton = {
                Button(onClick = { pendingDeletePeer = null }) { Text("取消") }
            }
        )
    }
}
