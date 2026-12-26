package io.rockpan.tv.ui.screens

import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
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
import androidx.compose.material.icons.outlined.Add
import androidx.compose.material.icons.outlined.Cloud
import androidx.compose.material.icons.outlined.Folder
import androidx.compose.material.icons.outlined.PlayCircleOutline
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.Icon
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import io.rockpan.app.data.api.RockPanApiClient
import io.rockpan.app.data.model.DriveEntityDto
import io.rockpan.app.data.model.DriveFileEntryDto
import io.rockpan.app.data.model.QuickAccessItemDto
import io.rockpan.app.data.model.RecentMediaProgressItemDto
import io.rockpan.app.ui.screens.preview.formatMediaDuration
import io.rockpan.app.utils.formatByteSize
import io.rockpan.tv.filterTvFavoriteFolders
import io.rockpan.tv.friendlyTvDriverName
import io.rockpan.tv.isWholeDriveEncrypted
import io.rockpan.tv.ui.TvCardSurface
import io.rockpan.tv.ui.TvPrimaryButton
import io.rockpan.tv.ui.theme.TvOverscanPadding
import io.rockpan.tv.ui.theme.TvPalette
import kotlinx.coroutines.async
import kotlinx.coroutines.coroutineScope

@Composable
fun TvHomeScreen(
    apiClient: RockPanApiClient,
    refreshTick: Int,
    onOpenDrive: (driveId: String, path: String) -> Unit,
    onAddDrive: () -> Unit,
    onPlayVideo: (driveId: String, videos: List<DriveFileEntryDto>, index: Int) -> Unit
) {
    var loading by remember { mutableStateOf(true) }
    var errorMsg by remember { mutableStateOf<String?>(null) }
    var drives by remember { mutableStateOf<List<DriveEntityDto>>(emptyList()) }
    var recents by remember { mutableStateOf<List<RecentMediaProgressItemDto>>(emptyList()) }
    var favFolders by remember { mutableStateOf<List<QuickAccessItemDto>>(emptyList()) }

    LaunchedEffect(apiClient, refreshTick) {
        loading = true
        errorMsg = null
        try {
            coroutineScope {
                val drivesDef = async { apiClient.listDrives() }
                val recentDef = async { runCatching { apiClient.getRecentMediaProgress(16) }.getOrNull() }
                val qaDef = async { runCatching { apiClient.getQuickAccess() }.getOrNull() }
                drives = drivesDef.await().drives.filter {
                    !it.isTempShare && !isWholeDriveEncrypted(it.crypt.enabled, it.crypt.scopePrefix)
                }
                val visibleIds = drives.map { it.id }.toSet()
                recents = recentDef.await()?.items.orEmpty().filter { it.driveId in visibleIds }
                favFolders = filterTvFavoriteFolders(qaDef.await()?.favorites.orEmpty())
                    .filter { it.driveId in visibleIds }
            }
        } catch (err: Exception) {
            errorMsg = err.message ?: "加载首页数据失败"
        } finally {
            loading = false
        }
    }

    if (loading && drives.isEmpty()) {
        Box(modifier = Modifier.fillMaxSize(), contentAlignment = Alignment.Center) {
            CircularProgressIndicator(color = TvPalette.FocusRing)
        }
        return
    }

    LazyColumn(
        modifier = Modifier.fillMaxSize(),
        contentPadding = TvOverscanPadding,
        verticalArrangement = Arrangement.spacedBy(26.dp)
    ) {
        item {
            Row(
                modifier = Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.SpaceBetween,
                verticalAlignment = Alignment.CenterVertically
            ) {
                Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
                    Text(
                        text = "RockPan 客厅影院",
                        color = TvPalette.TextPrimary,
                        fontSize = 28.sp,
                        fontWeight = FontWeight.Bold
                    )
                    Text(
                        text = "遥控器直达网盘视频，自动续播与清晰度回退",
                        color = TvPalette.TextSecondary,
                        fontSize = 14.sp
                    )
                }
                TvPrimaryButton(label = "+ 添加网盘", onClick = onAddDrive)
            }
        }

        if (errorMsg != null) {
            item {
                Text(
                    text = errorMsg.orEmpty(),
                    color = TvPalette.Danger,
                    fontSize = 15.sp
                )
            }
        }

        if (drives.isEmpty()) {
            item {
                Box(
                    modifier = Modifier
                        .fillMaxWidth()
                        .background(TvPalette.Surface, RoundedCornerShape(18.dp))
                        .padding(36.dp)
                ) {
                    Column(verticalArrangement = Arrangement.spacedBy(12.dp)) {
                        Text(
                            text = "尚未连接任何网盘",
                            color = TvPalette.TextPrimary,
                            fontSize = 22.sp,
                            fontWeight = FontWeight.SemiBold
                        )
                        Text(
                            text = "支持百度 / 天翼 / 夸克 / UC / 联通大屏扫码直登，或用手机局域网导入 .rpbak 备份。",
                            color = TvPalette.TextSecondary,
                            fontSize = 15.sp
                        )
                        Spacer(modifier = Modifier.height(6.dp))
                        TvPrimaryButton(label = "添加第一个网盘", onClick = onAddDrive)
                    }
                }
            }
            return@LazyColumn
        }

        if (recents.isNotEmpty()) {
            item {
                SectionHeading("继续观看")
                Spacer(modifier = Modifier.height(12.dp))
                LazyRow(
                    horizontalArrangement = Arrangement.spacedBy(16.dp),
                    contentPadding = PaddingValues(end = 16.dp)
                ) {
                    items(recents, key = { "${it.driveId}:${it.path}" }) { item ->
                        val ratio = if (item.durationSec > 0) {
                            (item.positionSec / item.durationSec).toFloat().coerceIn(0f, 1f)
                        } else {
                            0f
                        }
                        TvCardSurface(
                            onClick = {
                                val entry = DriveFileEntryDto(
                                    name = item.fileName,
                                    path = item.path,
                                    isDir = false,
                                    category = "video"
                                )
                                onPlayVideo(item.driveId, listOf(entry), 0)
                            },
                            modifier = Modifier
                                .width(276.dp)
                                .height(132.dp)
                        ) {
                            Column(
                                modifier = Modifier
                                    .fillMaxSize()
                                    .padding(16.dp),
                                verticalArrangement = Arrangement.SpaceBetween
                            ) {
                                Row(
                                    verticalAlignment = Alignment.CenterVertically,
                                    horizontalArrangement = Arrangement.spacedBy(8.dp)
                                ) {
                                    Icon(
                                        Icons.Outlined.PlayCircleOutline,
                                        contentDescription = null,
                                        tint = TvPalette.FocusRing,
                                        modifier = Modifier.size(22.dp)
                                    )
                                    Text(
                                        text = item.driveLabel,
                                        color = TvPalette.TextSecondary,
                                        fontSize = 12.sp,
                                        maxLines = 1,
                                        overflow = TextOverflow.Ellipsis
                                    )
                                }
                                Text(
                                    text = item.fileName,
                                    color = TvPalette.TextPrimary,
                                    fontSize = 15.sp,
                                    fontWeight = FontWeight.Medium,
                                    maxLines = 2,
                                    overflow = TextOverflow.Ellipsis
                                )
                                Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                                    LinearProgressIndicator(
                                        progress = { ratio },
                                        modifier = Modifier
                                            .fillMaxWidth()
                                            .height(4.dp)
                                            .clip(RoundedCornerShape(99.dp)),
                                        color = TvPalette.FocusRing,
                                        trackColor = TvPalette.Border
                                    )
                                    val posText = formatMediaDuration((item.positionSec * 1000).toLong())
                                    val durText = if (item.durationSec > 0) {
                                        " / ${formatMediaDuration((item.durationSec * 1000).toLong())}"
                                    } else {
                                        ""
                                    }
                                    Text(
                                        text = "看到 $posText$durText",
                                        color = TvPalette.TextMuted,
                                        fontSize = 12.sp
                                    )
                                }
                            }
                        }
                    }
                }
            }
        }

        if (favFolders.isNotEmpty()) {
            item {
                SectionHeading("常看目录")
                Spacer(modifier = Modifier.height(12.dp))
                LazyRow(
                    horizontalArrangement = Arrangement.spacedBy(16.dp),
                    contentPadding = PaddingValues(end = 16.dp)
                ) {
                    items(favFolders, key = { "${it.driveId}:${it.path}" }) { folder ->
                        TvCardSurface(
                            onClick = { onOpenDrive(folder.driveId, folder.path) },
                            modifier = Modifier
                                .width(220.dp)
                                .height(100.dp)
                        ) {
                            Column(
                                modifier = Modifier
                                    .fillMaxSize()
                                    .padding(16.dp),
                                verticalArrangement = Arrangement.SpaceBetween
                            ) {
                                Icon(
                                    Icons.Outlined.Folder,
                                    contentDescription = null,
                                    tint = TvPalette.Warning,
                                    modifier = Modifier.size(24.dp)
                                )
                                Column {
                                    Text(
                                        text = folder.name.ifBlank { folder.path },
                                        color = TvPalette.TextPrimary,
                                        fontSize = 15.sp,
                                        fontWeight = FontWeight.Medium,
                                        maxLines = 1,
                                        overflow = TextOverflow.Ellipsis
                                    )
                                    Text(
                                        text = folder.driveName.ifBlank { folder.driveTitle },
                                        color = TvPalette.TextSecondary,
                                        fontSize = 12.sp,
                                        maxLines = 1,
                                        overflow = TextOverflow.Ellipsis
                                    )
                                }
                            }
                        }
                    }
                }
            }
        }

        item {
            SectionHeading("我的网盘")
            Spacer(modifier = Modifier.height(12.dp))
            LazyRow(
                horizontalArrangement = Arrangement.spacedBy(16.dp),
                contentPadding = PaddingValues(end = 16.dp)
            ) {
                items(drives, key = { it.id }) { drive ->
                    TvCardSurface(
                        onClick = { onOpenDrive(drive.id, "/") },
                        modifier = Modifier
                            .width(236.dp)
                            .height(118.dp)
                    ) {
                        Column(
                            modifier = Modifier
                                .fillMaxSize()
                                .padding(16.dp),
                            verticalArrangement = Arrangement.SpaceBetween
                        ) {
                            Row(
                                modifier = Modifier.fillMaxWidth(),
                                horizontalArrangement = Arrangement.SpaceBetween,
                                verticalAlignment = Alignment.CenterVertically
                            ) {
                                Icon(
                                    Icons.Outlined.Cloud,
                                    contentDescription = null,
                                    tint = TvPalette.FocusRing,
                                    modifier = Modifier.size(24.dp)
                                )
                                Text(
                                    text = if (drive.status == "error") "异常" else "在线",
                                    color = if (drive.status == "error") TvPalette.Danger else TvPalette.Success,
                                    fontSize = 12.sp
                                )
                            }
                            Column(verticalArrangement = Arrangement.spacedBy(2.dp)) {
                                Text(
                                    text = drive.name.ifBlank { friendlyTvDriverName(drive.driver) },
                                    color = TvPalette.TextPrimary,
                                    fontSize = 16.sp,
                                    fontWeight = FontWeight.SemiBold,
                                    maxLines = 1,
                                    overflow = TextOverflow.Ellipsis
                                )
                                val quotaText = if (drive.quota.total > 0) {
                                    "${formatByteSize(drive.quota.used)} / ${formatByteSize(drive.quota.total)}"
                                } else {
                                    friendlyTvDriverName(drive.driver)
                                }
                                Text(
                                    text = quotaText,
                                    color = TvPalette.TextSecondary,
                                    fontSize = 12.sp,
                                    maxLines = 1,
                                    overflow = TextOverflow.Ellipsis
                                )
                            }
                        }
                    }
                }
                item {
                    TvCardSurface(
                        onClick = onAddDrive,
                        modifier = Modifier
                            .width(180.dp)
                            .height(118.dp)
                    ) {
                        Column(
                            modifier = Modifier
                                .fillMaxSize()
                                .padding(16.dp),
                            horizontalAlignment = Alignment.CenterHorizontally,
                            verticalArrangement = Arrangement.Center
                        ) {
                            Icon(
                                Icons.Outlined.Add,
                                contentDescription = null,
                                tint = TvPalette.TextSecondary,
                                modifier = Modifier.size(28.dp)
                            )
                            Spacer(modifier = Modifier.height(6.dp))
                            Text(
                                text = "添加网盘",
                                color = TvPalette.TextSecondary,
                                fontSize = 14.sp
                            )
                        }
                    }
                }
            }
        }
    }
}

@Composable
private fun SectionHeading(text: String) {
    Text(
        text = text,
        color = TvPalette.TextPrimary,
        fontSize = 20.sp,
        fontWeight = FontWeight.SemiBold
    )
}
