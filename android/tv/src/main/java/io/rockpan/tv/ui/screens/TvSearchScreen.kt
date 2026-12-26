package io.rockpan.tv.ui.screens

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.outlined.Movie
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.Icon
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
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
import io.rockpan.app.data.model.DriveFileEntryDto
import io.rockpan.app.data.model.SearchHitDto
import io.rockpan.app.ui.screens.preview.PreviewKind
import io.rockpan.app.ui.screens.preview.classifyPreviewKind
import io.rockpan.app.utils.formatByteSize
import io.rockpan.tv.isWholeDriveEncrypted
import io.rockpan.tv.ui.TvCardSurface
import io.rockpan.tv.ui.TvPrimaryButton
import io.rockpan.tv.ui.theme.TvOverscanPadding
import io.rockpan.tv.ui.theme.TvPalette
import kotlinx.coroutines.launch

@Composable
fun TvSearchScreen(
    apiClient: RockPanApiClient,
    onPlayVideo: (driveId: String, entry: DriveFileEntryDto) -> Unit
) {
    val scope = rememberCoroutineScope()
    var query by remember { mutableStateOf("") }
    var searching by remember { mutableStateOf(false) }
    var errMsg by remember { mutableStateOf<String?>(null) }
    var hits by remember { mutableStateOf<List<SearchHitDto>>(emptyList()) }
    var hasSearched by remember { mutableStateOf(false) }

    fun runSearch() {
        val kw = query.trim()
        if (kw.isEmpty() || searching) return
        searching = true
        errMsg = null
        hasSearched = true
        scope.launch {
            runCatching {
                val visibleIds = apiClient.listDrives().drives
                    .filter { !it.isTempShare && !isWholeDriveEncrypted(it.crypt.enabled, it.crypt.scopePrefix) }
                    .map { it.id }
                    .toSet()
                val res = apiClient.searchFiles(query = kw)
                res.hits.filter { hit ->
                    !hit.isDir &&
                        hit.driveId in visibleIds &&
                        classifyPreviewKind(hit.name, hit.category) == PreviewKind.VIDEO
                }
            }.onSuccess {
                hits = it
            }.onFailure {
                errMsg = it.message ?: "搜索失败"
                hits = emptyList()
            }
            searching = false
        }
    }

    Column(
        modifier = Modifier
            .fillMaxSize()
            .padding(TvOverscanPadding),
        verticalArrangement = Arrangement.spacedBy(16.dp)
    ) {
        Text(
            text = "搜索网盘视频",
            color = TvPalette.TextPrimary,
            fontSize = 26.sp,
            fontWeight = FontWeight.Bold
        )
        Row(
            modifier = Modifier.fillMaxWidth(),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(14.dp)
        ) {
            OutlinedTextField(
                value = query,
                onValueChange = { query = it },
                singleLine = true,
                placeholder = { Text("输入片名关键词（自动排除私密加密目录）") },
                modifier = Modifier.weight(1f)
            )
            TvPrimaryButton(label = "搜索", onClick = { runSearch() })
        }

        if (errMsg != null) {
            Text(errMsg.orEmpty(), color = TvPalette.Danger, fontSize = 14.sp)
        }

        when {
            searching -> Box(modifier = Modifier.fillMaxSize(), contentAlignment = Alignment.Center) {
                CircularProgressIndicator(color = TvPalette.FocusRing)
            }

            hasSearched && hits.isEmpty() -> Box(modifier = Modifier.fillMaxSize(), contentAlignment = Alignment.Center) {
                Text("未找到匹配的视频文件", color = TvPalette.TextSecondary, fontSize = 16.sp)
            }

            else -> LazyColumn(
                modifier = Modifier.fillMaxSize(),
                verticalArrangement = Arrangement.spacedBy(10.dp),
                contentPadding = PaddingValues(bottom = 24.dp)
            ) {
                items(hits, key = { "${it.driveId}:${it.path}" }) { hit ->
                    TvCardSurface(
                        onClick = {
                            onPlayVideo(
                                hit.driveId,
                                DriveFileEntryDto(
                                    name = hit.name,
                                    path = hit.path,
                                    size = hit.size,
                                    modTime = hit.modTime,
                                    isDir = false,
                                    category = hit.category
                                )
                            )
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
                                Icons.Outlined.Movie,
                                contentDescription = null,
                                tint = TvPalette.FocusRing,
                                modifier = Modifier.size(24.dp)
                            )
                            Column(modifier = Modifier.weight(1f)) {
                                Text(
                                    text = hit.name,
                                    color = TvPalette.TextPrimary,
                                    fontSize = 16.sp,
                                    maxLines = 1,
                                    overflow = TextOverflow.Ellipsis
                                )
                                Text(
                                    text = "${hit.drive} · ${hit.path}",
                                    color = TvPalette.TextSecondary,
                                    fontSize = 12.sp,
                                    maxLines = 1,
                                    overflow = TextOverflow.Ellipsis
                                )
                            }
                            if (hit.size > 0L) {
                                Text(
                                    text = formatByteSize(hit.size),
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
