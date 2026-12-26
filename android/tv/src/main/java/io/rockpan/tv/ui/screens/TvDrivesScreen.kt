package io.rockpan.tv.ui.screens

import androidx.activity.compose.BackHandler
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
import androidx.compose.material.icons.automirrored.outlined.InsertDriveFile
import androidx.compose.material.icons.outlined.BookmarkAdd
import androidx.compose.material.icons.outlined.BookmarkRemove
import androidx.compose.material.icons.outlined.Folder
import androidx.compose.material.icons.outlined.Movie
import androidx.compose.material.icons.outlined.Refresh
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.Icon
import androidx.compose.material3.Text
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
import androidx.compose.ui.unit.sp
import io.rockpan.app.data.api.RockPanApiClient
import io.rockpan.app.data.model.DriveEntityDto
import io.rockpan.app.data.model.DriveFileEntryDto
import io.rockpan.app.data.model.QuickAccessUpsertRequestDto
import io.rockpan.app.ui.screens.files.parentRelPath
import io.rockpan.app.ui.screens.preview.PreviewKind
import io.rockpan.app.ui.screens.preview.classifyPreviewKind
import io.rockpan.app.utils.formatByteSize
import io.rockpan.tv.collectTvSiblingVideos
import io.rockpan.tv.filterTvBrowserEntries
import io.rockpan.tv.friendlyTvDriverName
import io.rockpan.tv.isWholeDriveEncrypted
import io.rockpan.tv.ui.TvCardSurface
import io.rockpan.tv.ui.TvPrimaryButton
import io.rockpan.tv.ui.theme.TvOverscanPadding
import io.rockpan.tv.ui.theme.TvPalette
import kotlinx.coroutines.launch

@Composable
fun TvDrivesScreen(
    apiClient: RockPanApiClient,
    initialDriveId: String?,
    initialPath: String,
    refreshTick: Int,
    onAddDrive: () -> Unit,
    onPlayVideo: (driveId: String, videos: List<DriveFileEntryDto>, index: Int) -> Unit,
    onFavoriteChanged: () -> Unit
) {
    val scope = rememberCoroutineScope()
    var drives by remember { mutableStateOf<List<DriveEntityDto>>(emptyList()) }
    var selectedDriveId by remember { mutableStateOf(initialDriveId) }
    var currentPath by remember { mutableStateOf(initialPath.ifBlank { "/" }) }
    var videoOnly by remember { mutableStateOf(true) }
    var loading by remember { mutableStateOf(true) }
    var errorMsg by remember { mutableStateOf<String?>(null) }
    var rawEntries by remember { mutableStateOf<List<DriveFileEntryDto>>(emptyList()) }
    var pinnedPaths by remember { mutableStateOf<Set<String>>(emptySet()) }
    var statusTip by remember { mutableStateOf<String?>(null) }
    var localReloadTick by remember { mutableStateOf(0) }

    LaunchedEffect(initialDriveId, initialPath) {
        if (!initialDriveId.isNullOrBlank()) {
            selectedDriveId = initialDriveId
            currentPath = initialPath.ifBlank { "/" }
        }
    }

    LaunchedEffect(apiClient, refreshTick) {
        runCatching {
            val list = apiClient.listDrives().drives.filter {
                !it.isTempShare && !isWholeDriveEncrypted(it.crypt.enabled, it.crypt.scopePrefix)
            }
            drives = list
            if (selectedDriveId.isNullOrBlank() || list.none { it.id == selectedDriveId }) {
                selectedDriveId = list.firstOrNull()?.id
                currentPath = "/"
            }
            val qa = apiClient.getQuickAccess()
            pinnedPaths = qa.favorites.filter { it.isDir }.map { "${it.driveId}:${it.path}" }.toSet()
        }.onFailure { errorMsg = it.message ?: "读取网盘列表失败" }
    }

    LaunchedEffect(selectedDriveId, currentPath, localReloadTick, refreshTick) {
        val did = selectedDriveId ?: run {
            loading = false
            return@LaunchedEffect
        }
        loading = true
        errorMsg = null
        try {
            val res = apiClient.listDriveFiles(did, currentPath)
            rawEntries = res.entries
        } catch (err: Exception) {
            errorMsg = err.message ?: "目录加载失败"
            rawEntries = emptyList()
        } finally {
            loading = false
        }
    }

    BackHandler(enabled = currentPath != "/") {
        currentPath = parentRelPath(currentPath)
    }

    val visibleEntries = remember(rawEntries, videoOnly) {
        filterTvBrowserEntries(rawEntries, videoOnly)
    }
    val siblingVideos = remember(rawEntries) {
        collectTvSiblingVideos(rawEntries)
    }

    fun togglePinFolder(driveId: String, folderPath: String, folderName: String) {
        val key = "$driveId:$folderPath"
        scope.launch {
            runCatching {
                if (key in pinnedPaths) {
                    apiClient.removeFavorite(driveId, folderPath)
                    pinnedPaths = pinnedPaths - key
                    statusTip = "已从首页移除「$folderName」"
                } else {
                    apiClient.addFavorite(
                        QuickAccessUpsertRequestDto(
                            driveId = driveId,
                            path = folderPath,
                            name = folderName.ifBlank { folderPath.substringAfterLast('/').ifBlank { "/" } },
                            isDir = true,
                            category = "other"
                        )
                    )
                    pinnedPaths = pinnedPaths + key
                    statusTip = "已固定「$folderName」到首页常看目录"
                }
                onFavoriteChanged()
            }.onFailure {
                statusTip = it.message ?: "操作失败"
            }
        }
    }

    Column(
        modifier = Modifier
            .fillMaxSize()
            .padding(TvOverscanPadding),
        verticalArrangement = Arrangement.spacedBy(16.dp)
    ) {
        if (drives.isEmpty() && !loading) {
            Box(modifier = Modifier.fillMaxSize(), contentAlignment = Alignment.Center) {
                Column(
                    horizontalAlignment = Alignment.CenterHorizontally,
                    verticalArrangement = Arrangement.spacedBy(14.dp)
                ) {
                    Text("尚未添加网盘", color = TvPalette.TextPrimary, fontSize = 22.sp)
                    TvPrimaryButton(label = "添加网盘", onClick = onAddDrive)
                }
            }
            return
        }

        // 顶部网盘切换栏
        LazyRow(
            horizontalArrangement = Arrangement.spacedBy(10.dp),
            contentPadding = PaddingValues(end = 12.dp)
        ) {
            items(drives, key = { it.id }) { d ->
                val active = d.id == selectedDriveId
                TvCardSurface(
                    onClick = {
                        if (selectedDriveId != d.id) {
                            selectedDriveId = d.id
                            currentPath = "/"
                        }
                    },
                    modifier = Modifier.height(44.dp)
                ) {
                    Box(
                        modifier = Modifier
                            .background(if (active) TvPalette.Accent.copy(alpha = 0.35f) else TvPalette.Surface)
                            .padding(horizontal = 18.dp, vertical = 10.dp),
                        contentAlignment = Alignment.Center
                    ) {
                        Text(
                            text = d.name.ifBlank { friendlyTvDriverName(d.driver) },
                            color = if (active) TvPalette.FocusRing else TvPalette.TextPrimary,
                            fontSize = 14.sp,
                            fontWeight = if (active) FontWeight.SemiBold else FontWeight.Normal
                        )
                    }
                }
            }
        }

        // 路径与工具操作栏
        val curDriveId = selectedDriveId
        val curPinned = curDriveId != null && "$curDriveId:$currentPath" in pinnedPaths
        Row(
            modifier = Modifier.fillMaxWidth(),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.SpaceBetween
        ) {
            Text(
                text = "当前路径：$currentPath",
                color = TvPalette.TextSecondary,
                fontSize = 14.sp,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
                modifier = Modifier.weight(1f)
            )
            Row(horizontalArrangement = Arrangement.spacedBy(10.dp)) {
                if (currentPath != "/") {
                    TvCardSurface(onClick = { currentPath = parentRelPath(currentPath) }) {
                        Text(
                            text = "返回上级",
                            fontSize = 13.sp,
                            modifier = Modifier.padding(horizontal = 14.dp, vertical = 8.dp)
                        )
                    }
                }
                TvCardSurface(onClick = { videoOnly = !videoOnly }) {
                    Text(
                        text = if (videoOnly) "仅看视频" else "显示全部",
                        color = if (videoOnly) TvPalette.FocusRing else TvPalette.TextPrimary,
                        fontSize = 13.sp,
                        modifier = Modifier.padding(horizontal = 14.dp, vertical = 8.dp)
                    )
                }
                if (curDriveId != null && currentPath != "/") {
                    TvCardSurface(
                        onClick = {
                            togglePinFolder(
                                curDriveId,
                                currentPath,
                                currentPath.substringAfterLast('/')
                            )
                        }
                    ) {
                        Row(
                            verticalAlignment = Alignment.CenterVertically,
                            modifier = Modifier.padding(horizontal = 14.dp, vertical = 8.dp),
                            horizontalArrangement = Arrangement.spacedBy(6.dp)
                        ) {
                            Icon(
                                if (curPinned) Icons.Outlined.BookmarkRemove else Icons.Outlined.BookmarkAdd,
                                contentDescription = null,
                                tint = TvPalette.Warning,
                                modifier = Modifier.size(16.dp)
                            )
                            Text(if (curPinned) "取消常看" else "固定到首页", fontSize = 13.sp)
                        }
                    }
                }
                TvCardSurface(onClick = { localReloadTick += 1 }) {
                    Row(
                        verticalAlignment = Alignment.CenterVertically,
                        modifier = Modifier.padding(horizontal = 12.dp, vertical = 8.dp),
                        horizontalArrangement = Arrangement.spacedBy(4.dp)
                    ) {
                        Icon(Icons.Outlined.Refresh, contentDescription = null, modifier = Modifier.size(16.dp))
                        Text("刷新", fontSize = 13.sp)
                    }
                }
            }
        }

        if (statusTip != null) {
            Text(text = statusTip.orEmpty(), color = TvPalette.Success, fontSize = 13.sp)
        }
        if (errorMsg != null) {
            Text(text = errorMsg.orEmpty(), color = TvPalette.Danger, fontSize = 14.sp)
        }

        if (loading) {
            Box(modifier = Modifier.fillMaxSize(), contentAlignment = Alignment.Center) {
                CircularProgressIndicator(color = TvPalette.FocusRing)
            }
        } else if (visibleEntries.isEmpty()) {
            Box(modifier = Modifier.fillMaxSize(), contentAlignment = Alignment.Center) {
                Text(
                    text = if (videoOnly) "当前目录没有视频或文件夹（可切换「显示全部」）" else "当前目录为空",
                    color = TvPalette.TextSecondary,
                    fontSize = 16.sp
                )
            }
        } else {
            LazyColumn(
                modifier = Modifier.fillMaxSize(),
                verticalArrangement = Arrangement.spacedBy(10.dp),
                contentPadding = PaddingValues(bottom = 24.dp)
            ) {
                items(visibleEntries, key = { it.path }) { entry ->
                    val isVideo = !entry.isDir && classifyPreviewKind(entry.name, entry.category) == PreviewKind.VIDEO
                    TvCardSurface(
                        onClick = {
                            val did = selectedDriveId ?: return@TvCardSurface
                            if (entry.isDir) {
                                currentPath = entry.path
                            } else if (isVideo) {
                                val idx = siblingVideos.indexOfFirst { it.path == entry.path }.coerceAtLeast(0)
                                val list = if (siblingVideos.isNotEmpty()) siblingVideos else listOf(entry)
                                onPlayVideo(did, list, idx)
                            } else {
                                statusTip = "客厅影院暂仅内置播放视频文件"
                            }
                        },
                        onLongClick = if (entry.isDir && curDriveId != null) {
                            { togglePinFolder(curDriveId, entry.path, entry.name) }
                        } else {
                            null
                        },
                        modifier = Modifier.fillMaxWidth()
                    ) {
                        Row(
                            modifier = Modifier
                                .fillMaxWidth()
                                .padding(horizontal = 18.dp, vertical = 14.dp),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(14.dp)
                        ) {
                            Icon(
                                imageVector = when {
                                    entry.isDir -> Icons.Outlined.Folder
                                    isVideo -> Icons.Outlined.Movie
                                    else -> Icons.AutoMirrored.Outlined.InsertDriveFile
                                },
                                contentDescription = null,
                                tint = when {
                                    entry.isDir -> TvPalette.Warning
                                    isVideo -> TvPalette.FocusRing
                                    else -> TvPalette.TextSecondary
                                },
                                modifier = Modifier.size(24.dp)
                            )
                            Text(
                                text = entry.name,
                                color = TvPalette.TextPrimary,
                                fontSize = 16.sp,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                                modifier = Modifier.weight(1f)
                            )
                            if (entry.isDir && curDriveId != null && "$curDriveId:${entry.path}" in pinnedPaths) {
                                Text("已固定", color = TvPalette.Warning, fontSize = 12.sp)
                            }
                            if (!entry.isDir && entry.size > 0L) {
                                Text(
                                    text = formatByteSize(entry.size),
                                    color = TvPalette.TextSecondary,
                                    fontSize = 13.sp
                                )
                            }
                        }
                    }
                }
            }
        }
    }
}
