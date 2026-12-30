package io.rockpan.tv.ui.screens

import android.graphics.Bitmap
import android.graphics.BitmapFactory
import android.util.Base64
import androidx.activity.compose.BackHandler
import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.outlined.Cloud
import androidx.compose.material.icons.outlined.PhonelinkSetup
import androidx.compose.material.icons.outlined.QrCode2
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.Icon
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableLongStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import io.rockpan.app.data.api.RockPanApiClient
import io.rockpan.app.data.api.discoverPrivateLanIpv4s
import io.rockpan.app.data.model.DriveConnectStartRequest
import io.rockpan.app.data.model.SyncMountReceiveCreateRequest
import io.rockpan.tv.TV_NATIVE_QR_DRIVERS
import io.rockpan.tv.data.TvLanImportServer
import io.rockpan.tv.formatTvSyncCountdown
import io.rockpan.tv.formatTvSyncPin
import io.rockpan.tv.ui.TvCardSurface
import io.rockpan.tv.ui.TvPrimaryButton
import io.rockpan.tv.ui.theme.TvOverscanPadding
import io.rockpan.tv.ui.theme.TvPalette
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.NonCancellable
import kotlinx.coroutines.delay
import kotlinx.coroutines.withContext

private const val MODE_SYNC_MOUNT_RECEIVE = "__sync_mount_receive__"
private const val MODE_LAN_IMPORT = "__lan_import__"

@Composable
fun TvAddDriveScreen(
    apiClient: RockPanApiClient,
    onConnected: () -> Unit,
    onClose: () -> Unit
) {
    BackHandler(onBack = onClose)

    var selectedKey by remember { mutableStateOf(MODE_SYNC_MOUNT_RECEIVE) }
    var refreshTick by remember { mutableIntStateOf(0) }
    var qrBitmap by remember { mutableStateOf<Bitmap?>(null) }
    var statusText by remember { mutableStateOf("正在生成配对二维码…") }
    var errText by remember { mutableStateOf<String?>(null) }
    var lanUrl by remember { mutableStateOf("") }
    var receivePin by remember { mutableStateOf("") }
    var receiveEndpoints by remember { mutableStateOf<List<String>>(emptyList()) }
    var receiveExpiresAt by remember { mutableLongStateOf(0L) }
    var nowUnix by remember { mutableLongStateOf(System.currentTimeMillis() / 1000L) }
    var isBusy by remember { mutableStateOf(false) }

    LaunchedEffect(selectedKey, refreshTick) {
        qrBitmap = null
        errText = null
        lanUrl = ""
        receivePin = ""
        receiveEndpoints = emptyList()
        receiveExpiresAt = 0L
        isBusy = true

        if (selectedKey == MODE_SYNC_MOUNT_RECEIVE) {
            statusText = "正在开启电视端加密接收通道…"
            var sessionId = ""
            var consumed = false
            try {
                val lanIps = withContext(Dispatchers.IO) { discoverPrivateLanIpv4s(maxCount = 3) }
                val created = apiClient.createSyncMountReceiveSession(
                    SyncMountReceiveCreateRequest(
                        ttlSeconds = 180,
                        allowCrypt = false,
                        conflictPolicy = "skip",
                        bindIps = lanIps,
                        targetDevice = "RockPan TV"
                    )
                )
                sessionId = created.sessionId
                qrBitmap = decodeDataUrlBitmap(created.qrDataUrl)
                receivePin = created.pin
                receiveEndpoints = created.endpoints
                receiveExpiresAt = created.expiresAt
                nowUnix = System.currentTimeMillis() / 1000L
                statusText = "手机打开 RockPan「多端同步网盘」扫码，或电脑输入下方地址与 6 位口令"
                isBusy = false

                while (true) {
                    delay(1_200L)
                    nowUnix = System.currentTimeMillis() / 1000L
                    val snap = runCatching { apiClient.getSyncMountReceiveSession(sessionId) }.getOrNull()
                        ?: continue
                    when (snap.status.lowercase()) {
                        "receiving" -> statusText = "正在接收并自动挂载网盘，请稍候…"
                        "consumed" -> {
                            consumed = true
                            statusText = "已成功同步 ${snap.syncedCount} 个网盘（已挂载 ${snap.mountedCount} 个），即将刷新…"
                            delay(1_200L)
                            onConnected()
                            return@LaunchedEffect
                        }
                        "revoked" -> {
                            errText = "配对会话已失效或口令错误次数过多，请点击「刷新配对码」"
                            break
                        }
                        "expired" -> {
                            errText = "同步配对码已过期，请点击「刷新配对码」重新生成"
                            break
                        }
                    }
                    if (receiveExpiresAt > 0L && nowUnix > receiveExpiresAt) {
                        errText = "同步配对码已过期，请点击「刷新配对码」重新生成"
                        break
                    }
                }
            } catch (err: Exception) {
                errText = err.message ?: "无法开启一键同步接收，请确认电视已连接局域网"
                isBusy = false
            } finally {
                if (sessionId.isNotBlank() && !consumed) {
                    withContext(NonCancellable) {
                        runCatching { apiClient.revokeSyncMountReceiveSession(sessionId) }
                    }
                }
            }
            return@LaunchedEffect
        }

        if (selectedKey == MODE_LAN_IMPORT) {
            statusText = "正在开启临时局域网接收端…"
            var server: TvLanImportServer? = null
            try {
                val created = withContext(Dispatchers.IO) {
                    val srv = TvLanImportServer(
                        onImport = { bytes, pass, policy ->
                            runCatching {
                                val sum = apiClient.importMigrationBundle(bytes, pass, policy)
                                statusText = "导入成功：恢复 ${sum.accountsRestored} 个账号，跳过 ${sum.accountsSkipped} 个"
                                "已导入 ${sum.accountsRestored} 个网盘账号，电视端即将刷新"
                            }
                        }
                    )
                    val info = srv.start()
                    srv to info
                }
                server = created.first
                val info = created.second
                lanUrl = info.url
                val pngBytes = withContext(Dispatchers.IO) { apiClient.fetchQrPngBytes(info.url) }
                qrBitmap = BitmapFactory.decodeByteArray(pngBytes, 0, pngBytes.size)
                statusText = "请用同一局域网手机扫码，选择电脑端导出的 .rpbak 备份包上传"
                isBusy = false

                while (true) {
                    delay(1_000L)
                    if (statusText.startsWith("导入成功")) {
                        delay(1_200L)
                        onConnected()
                        return@LaunchedEffect
                    }
                    if (System.currentTimeMillis() > info.expiresAtMs) {
                        errText = "临时导入链接已超时关闭，请点击刷新重新生成"
                        break
                    }
                }
            } catch (err: Exception) {
                errText = err.message ?: "无法开启局域网导入通道"
                isBusy = false
            } finally {
                server?.close()
            }
            return@LaunchedEffect
        }

        val spec = TV_NATIVE_QR_DRIVERS.firstOrNull { it.driver == selectedKey } ?: return@LaunchedEffect
        statusText = "正在获取「${spec.title}」登录二维码…"
        try {
            val startResp = apiClient.startDriveConnect(
                DriveConnectStartRequest(
                    driver = spec.driver,
                    method = "native_qr",
                    autoMount = true,
                    profile = "stream"
                )
            )
            qrBitmap = decodeDataUrlBitmap(startResp.qrDataUrl)
            if (qrBitmap == null) {
                throw IllegalStateException("未返回有效的二维码图片，请稍后重试")
            }
            statusText = spec.scanHint
            isBusy = false

            val connectId = startResp.connectId
            for (attempt in 0 until 90) {
                delay(2_000L)
                val st = apiClient.pollDriveConnectStatus(connectId)
                when (st.state.lowercase()) {
                    "confirmed", "done", "ok" -> {
                        statusText = "登录成功，正在进入客厅影院…"
                        delay(800L)
                        onConnected()
                        return@LaunchedEffect
                    }

                    "scanned" -> statusText = "已扫码，请在手机端点击确认登录"
                    "expired", "timeout" -> {
                        errText = "二维码已过期，请点击「刷新二维码」重试"
                        return@LaunchedEffect
                    }

                    "error", "failed" -> {
                        errText = st.message.ifBlank { "扫码登录失败，请重试" }
                        return@LaunchedEffect
                    }
                }
            }
            errText = "等待扫码超时，请刷新重试"
        } catch (err: Exception) {
            errText = err.message ?: "无法启动扫码登录"
            isBusy = false
        }
    }

    Row(
        modifier = Modifier
            .fillMaxSize()
            .background(TvPalette.Background)
            .padding(TvOverscanPadding),
        horizontalArrangement = Arrangement.spacedBy(28.dp)
    ) {
        // 左侧：手机/电脑一键同步 + 5 大原生扫码盘 + .rpbak 兜底
        Column(
            modifier = Modifier
                .width(310.dp)
                .fillMaxHeight(),
            verticalArrangement = Arrangement.spacedBy(12.dp)
        ) {
            Text(
                text = "添加网盘账号",
                color = TvPalette.TextPrimary,
                fontSize = 24.sp,
                fontWeight = FontWeight.Bold
            )
            Text(
                text = "全程免遥控器打字",
                color = TvPalette.TextSecondary,
                fontSize = 13.sp
            )
            LazyColumn(
                modifier = Modifier.weight(1f),
                verticalArrangement = Arrangement.spacedBy(10.dp)
            ) {
                item {
                    val active = selectedKey == MODE_SYNC_MOUNT_RECEIVE
                    TvCardSurface(
                        onClick = { selectedKey = MODE_SYNC_MOUNT_RECEIVE },
                        modifier = Modifier.fillMaxWidth()
                    ) {
                        Row(
                            modifier = Modifier
                                .fillMaxWidth()
                                .background(if (active) TvPalette.Accent.copy(alpha = 0.25f) else TvPalette.Surface)
                                .padding(horizontal = 16.dp, vertical = 14.dp),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(12.dp)
                        ) {
                            Icon(
                                Icons.Outlined.QrCode2,
                                contentDescription = null,
                                tint = if (active) TvPalette.FocusRing else TvPalette.Accent,
                                modifier = Modifier.size(22.dp)
                            )
                            Column {
                                Text("手机 / 电脑一键同步", color = TvPalette.TextPrimary, fontSize = 16.sp, fontWeight = FontWeight.SemiBold)
                                Text("扫码或输口令免密导入（推荐）", color = TvPalette.TextSecondary, fontSize = 12.sp)
                            }
                        }
                    }
                }
                items(TV_NATIVE_QR_DRIVERS, key = { it.driver }) { spec ->
                    val active = selectedKey == spec.driver
                    TvCardSurface(
                        onClick = { selectedKey = spec.driver },
                        modifier = Modifier.fillMaxWidth()
                    ) {
                        Row(
                            modifier = Modifier
                                .fillMaxWidth()
                                .background(if (active) TvPalette.Accent.copy(alpha = 0.25f) else TvPalette.Surface)
                                .padding(horizontal = 16.dp, vertical = 14.dp),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(12.dp)
                        ) {
                            Icon(
                                Icons.Outlined.Cloud,
                                contentDescription = null,
                                tint = if (active) TvPalette.FocusRing else TvPalette.TextSecondary,
                                modifier = Modifier.size(22.dp)
                            )
                            Column {
                                Text(spec.title, color = TvPalette.TextPrimary, fontSize = 16.sp, fontWeight = FontWeight.Medium)
                                Text(spec.subtitle, color = TvPalette.TextSecondary, fontSize = 12.sp)
                            }
                        }
                    }
                }
                item {
                    val active = selectedKey == MODE_LAN_IMPORT
                    TvCardSurface(
                        onClick = { selectedKey = MODE_LAN_IMPORT },
                        modifier = Modifier.fillMaxWidth()
                    ) {
                        Row(
                            modifier = Modifier
                                .fillMaxWidth()
                                .background(if (active) TvPalette.Accent.copy(alpha = 0.25f) else TvPalette.Surface)
                                .padding(horizontal = 16.dp, vertical = 14.dp),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(12.dp)
                        ) {
                            Icon(
                                Icons.Outlined.PhonelinkSetup,
                                contentDescription = null,
                                tint = if (active) TvPalette.FocusRing else TvPalette.Warning,
                                modifier = Modifier.size(22.dp)
                            )
                            Column {
                                Text("手机导入 .rpbak", color = TvPalette.TextPrimary, fontSize = 16.sp, fontWeight = FontWeight.Medium)
                                Text("上传备份包兜底导入", color = TvPalette.TextSecondary, fontSize = 12.sp)
                            }
                        }
                    }
                }
            }
            TvCardSurface(onClick = onClose, modifier = Modifier.fillMaxWidth()) {
                Box(modifier = Modifier.fillMaxWidth().padding(vertical = 12.dp), contentAlignment = Alignment.Center) {
                    Text("返回", color = TvPalette.TextPrimary, fontSize = 15.sp)
                }
            }
        }

        // 右侧：大屏展示区
        Box(
            modifier = Modifier
                .weight(1f)
                .fillMaxHeight()
                .background(TvPalette.Surface, RoundedCornerShape(20.dp))
                .padding(32.dp),
            contentAlignment = Alignment.Center
        ) {
            if (selectedKey == MODE_SYNC_MOUNT_RECEIVE) {
                Row(
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(32.dp)
                ) {
                    Box(
                        modifier = Modifier
                            .size(240.dp)
                            .background(Color.White, RoundedCornerShape(16.dp))
                            .padding(14.dp),
                        contentAlignment = Alignment.Center
                    ) {
                        val bmp = qrBitmap
                        when {
                            bmp != null -> Image(
                                bitmap = bmp.asImageBitmap(),
                                contentDescription = "电视一键同步配对二维码",
                                modifier = Modifier.fillMaxSize()
                            )
                            isBusy -> CircularProgressIndicator(color = TvPalette.Accent)
                            else -> Text("暂无配对码", color = TvPalette.Background, fontSize = 14.sp)
                        }
                    }

                    Column(
                        verticalArrangement = Arrangement.spacedBy(14.dp),
                        horizontalAlignment = Alignment.Start
                    ) {
                        Text(
                            text = errText ?: statusText,
                            color = if (errText != null) TvPalette.Danger else TvPalette.TextPrimary,
                            fontSize = 16.sp,
                            fontWeight = FontWeight.Medium
                        )
                        if (receivePin.isNotBlank()) {
                            Column(
                                modifier = Modifier
                                    .background(TvPalette.Background, RoundedCornerShape(14.dp))
                                    .padding(horizontal = 20.dp, vertical = 14.dp),
                                verticalArrangement = Arrangement.spacedBy(4.dp)
                            ) {
                                Text(
                                    text = "6 位临时配对口令（手机扫码 / 电脑推送时输入）",
                                    color = TvPalette.TextSecondary,
                                    fontSize = 12.sp
                                )
                                Text(
                                    text = formatTvSyncPin(receivePin),
                                    color = TvPalette.FocusRing,
                                    fontSize = 34.sp,
                                    fontWeight = FontWeight.Bold,
                                    letterSpacing = 4.sp
                                )
                            }
                        }
                        if (receiveEndpoints.isNotEmpty()) {
                            val rem = if (receiveExpiresAt > 0L) formatTvSyncCountdown(receiveExpiresAt - nowUnix) else "--:--"
                            Text(
                                text = "局域网地址：${receiveEndpoints.first()}  ·  剩余 $rem",
                                color = TvPalette.TextSecondary,
                                fontSize = 14.sp
                            )
                        }
                        Text(
                            text = "电视隐私保护：仅接收普通网盘，自动跳过透明加密盘",
                            color = TvPalette.Warning,
                            fontSize = 13.sp
                        )
                        Spacer(modifier = Modifier.height(4.dp))
                        TvPrimaryButton(
                            label = "刷新配对码",
                            onClick = { refreshTick += 1 }
                        )
                    }
                }
            } else {
                Column(
                    horizontalAlignment = Alignment.CenterHorizontally,
                    verticalArrangement = Arrangement.spacedBy(18.dp)
                ) {
                    Box(
                        modifier = Modifier
                            .size(260.dp)
                            .background(Color.White, RoundedCornerShape(16.dp))
                            .padding(14.dp),
                        contentAlignment = Alignment.Center
                    ) {
                        val bmp = qrBitmap
                        when {
                            bmp != null -> Image(
                                bitmap = bmp.asImageBitmap(),
                                contentDescription = "登录二维码",
                                modifier = Modifier.fillMaxSize()
                            )

                            isBusy -> CircularProgressIndicator(color = TvPalette.Accent)
                            else -> Text("暂无二维码", color = TvPalette.Background, fontSize = 14.sp)
                        }
                    }
                    Text(
                        text = errText ?: statusText,
                        color = if (errText != null) TvPalette.Danger else TvPalette.TextPrimary,
                        fontSize = 17.sp,
                        fontWeight = FontWeight.Medium
                    )
                    if (lanUrl.isNotBlank() && selectedKey == MODE_LAN_IMPORT) {
                        Text(
                            text = lanUrl,
                            color = TvPalette.TextSecondary,
                            fontSize = 13.sp
                        )
                    }
                    Spacer(modifier = Modifier.height(4.dp))
                    TvPrimaryButton(
                        label = "刷新二维码",
                        onClick = { refreshTick += 1 }
                    )
                }
            }
        }
    }
}

private fun decodeDataUrlBitmap(raw: String): Bitmap? {
    val clean = raw.trim()
    if (clean.isEmpty()) return null
    val b64 = if (clean.contains(",")) clean.substringAfter(",") else clean
    val bytes = runCatching { Base64.decode(b64, Base64.DEFAULT) }.getOrNull() ?: return null
    return BitmapFactory.decodeByteArray(bytes, 0, bytes.size)
}
