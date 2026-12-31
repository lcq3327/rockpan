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
import androidx.compose.foundation.lazy.LazyRow
import androidx.compose.foundation.lazy.items
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.outlined.History
import androidx.compose.material.icons.outlined.Movie
import androidx.compose.material.icons.outlined.Search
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
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import io.rockpan.app.data.api.RockPanApiClient
import io.rockpan.app.data.model.DriveFileEntryDto
import io.rockpan.app.data.model.SearchHitDto
import io.rockpan.app.ui.screens.preview.PreviewKind
import io.rockpan.app.ui.screens.preview.classifyPreviewKind
import io.rockpan.app.utils.formatByteSize
import io.rockpan.tv.data.TvPrefsStore
import io.rockpan.tv.isWholeDriveEncrypted
import io.rockpan.tv.parseTvVideoTitle
import io.rockpan.tv.ui.TvFilterChip
import io.rockpan.tv.ui.TvGlassButton
import io.rockpan.tv.ui.TvListRowSurface
import io.rockpan.tv.ui.TvPrimaryButton
import io.rockpan.tv.ui.theme.TvPalette
import io.rockpan.tv.ui.theme.TvTopBarContentPadding
import io.rockpan.tv.ui.theme.TvTypography
import kotlinx.coroutines.launch

@Composable
fun TvSearchScreen(
    apiClient: RockPanApiClient,
    prefsStore: TvPrefsStore,
    onPlayVideo: (driveId: String, entry: DriveFileEntryDto) -> Unit
) {
    val scope = rememberCoroutineScope()
    var query by remember { mutableStateOf("") }
    var searching by remember { mutableStateOf(false) }
    var errMsg by remember { mutableStateOf<String?>(null) }
    var tipMsg by remember { mutableStateOf<String?>(null) }
    var hits by remember { mutableStateOf<List<SearchHitDto>>(emptyList()) }
    var history by remember(prefsStore) { mutableStateOf(prefsStore.getSearchHistory()) }
    var hasSearched by remember { mutableStateOf(false) }

    fun runSearch(overrideQuery: String? = null) {
        val kw = (overrideQuery ?: query).trim()
        if (kw.isEmpty() || searching) return
        query = kw
        history = prefsStore.addSearchHistory(kw)
        searching = true
        errMsg = null
        tipMsg = null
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
            .padding(TvTopBarContentPadding),
        verticalArrangement = Arrangement.spacedBy(18.dp)
    ) {
        Text(
            text = "搜索网盘视频",
            color = TvPalette.TextPrimary,
            style = TvTypography.ScreenTitle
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
                textStyle = TvTypography.Body,
                placeholder = { Text("输入片名关键词（自动排除私密加密目录）", style = TvTypography.Body) },
                modifier = Modifier.weight(1f)
            )
            TvPrimaryButton(label = "搜索", icon = Icons.Outlined.Search, onClick = { runSearch() })
        }

        if (history.isNotEmpty()) {
            Column(verticalArrangement = Arrangement.spacedBy(10.dp)) {
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.SpaceBetween,
                    verticalAlignment = Alignment.CenterVertically
                ) {
                    Text(
                        text = "最近搜索（长按单条可删除）",
                        color = TvPalette.TextSecondary,
                        style = TvTypography.LabelMedium
                    )
                    TvGlassButton(
                        label = "清空历史",
                        onClick = {
                            prefsStore.clearSearchHistory()
                            history = emptyList()
                            tipMsg = "已清空搜索历史"
                        }
                    )
                }
                LazyRow(
                    horizontalArrangement = Arrangement.spacedBy(10.dp),
                    contentPadding = PaddingValues(vertical = 2.dp)
                ) {
                    items(history, key = { it.lowercase() }) { item ->
                        TvFilterChip(
                            label = item,
                            selected = false,
                            leadingIcon = Icons.Outlined.History,
                            onClick = { runSearch(item) },
                            onLongClick = {
                                history = prefsStore.removeSearchHistory(item)
                                tipMsg = "已删除搜索记录「$item」"
                            }
                        )
                    }
                }
            }
        }

        if (errMsg != null) {
            Text(errMsg.orEmpty(), color = TvPalette.Danger, style = TvTypography.LabelMedium)
        } else if (tipMsg != null) {
            Text(tipMsg.orEmpty(), color = TvPalette.Success, style = TvTypography.LabelMedium)
        }

        when {
            searching -> Box(modifier = Modifier.fillMaxSize(), contentAlignment = Alignment.Center) {
                CircularProgressIndicator(color = TvPalette.FocusRing)
            }

            hasSearched && hits.isEmpty() -> Box(modifier = Modifier.fillMaxSize(), contentAlignment = Alignment.Center) {
                Text("未找到匹配的视频文件", color = TvPalette.TextSecondary, style = TvTypography.Body)
            }

            else -> LazyColumn(
                modifier = Modifier.fillMaxSize(),
                verticalArrangement = Arrangement.spacedBy(10.dp),
                contentPadding = PaddingValues(top = 4.dp, bottom = 28.dp)
            ) {
                items(hits, key = { "${it.driveId}:${it.path}" }) { hit ->
                    val parsed = remember(hit.name) { parseTvVideoTitle(hit.name) }
                    TvListRowSurface(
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
                                .padding(horizontal = 20.dp, vertical = 14.dp),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(14.dp)
                        ) {
                            Icon(
                                Icons.Outlined.Movie,
                                contentDescription = null,
                                tint = TvPalette.FocusRing,
                                modifier = Modifier.size(26.dp)
                            )
                            Column(modifier = Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(3.dp)) {
                                Text(
                                    text = parsed.displayTitle,
                                    color = TvPalette.TextPrimary,
                                    style = TvTypography.CardTitle,
                                    maxLines = 1,
                                    overflow = TextOverflow.Ellipsis
                                )
                                Text(
                                    text = "${hit.drive} · ${hit.path}",
                                    color = TvPalette.TextSecondary,
                                    style = TvTypography.Label,
                                    maxLines = 1,
                                    overflow = TextOverflow.Ellipsis
                                )
                            }
                            parsed.qualityTags.firstOrNull()?.let { tag ->
                                TvTechBadge(tag = tag)
                            }
                            if (hit.size > 0L) {
                                Text(
                                    text = formatByteSize(hit.size),
                                    color = TvPalette.TextSecondary,
                                    style = TvTypography.NumericSmall
                                )
                            }
                        }
                    }
                }
            }
        }
    }
}
