package io.rockpan.app.ui.screens.files

import androidx.activity.compose.BackHandler
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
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
import androidx.compose.foundation.text.KeyboardActions
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.outlined.ArrowBack
import androidx.compose.material.icons.outlined.Close
import androidx.compose.material.icons.outlined.History
import androidx.compose.material.icons.outlined.Search
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.FilterChip
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.remember
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import io.rockpan.app.data.model.SearchHitDto
import io.rockpan.app.ui.components.RockPanEmptyView
import io.rockpan.app.ui.components.RockPanErrorView
import io.rockpan.app.ui.theme.TabularNumberStyle
import io.rockpan.app.ui.theme.resolveCategoryIcon
import io.rockpan.app.utils.formatByteSize
import io.rockpan.app.utils.formatMiddleEllipsis
import io.rockpan.app.utils.formatRelativeTime

@OptIn(ExperimentalLayoutApi::class)
@Composable
fun GlobalSearchScreen(
    state: GlobalSearchUiState,
    hasDriveContext: Boolean,
    onQueryChange: (String) -> Unit,
    onSubmit: () -> Unit,
    onSelectScope: (String) -> Unit,
    onSelectCategory: (String) -> Unit,
    onSelectSortBy: (String) -> Unit,
    onSelectRecentQuery: (String) -> Unit,
    onSelectHit: (SearchHitDto) -> Unit,
    onClose: () -> Unit,
    modifier: Modifier = Modifier
) {
    BackHandler(onBack = onClose)

    val focusRequester = remember { FocusRequester() }
    LaunchedEffect(Unit) {
        runCatching { focusRequester.requestFocus() }
    }

    val categories = remember {
        listOf(
            "" to "全部",
            "folder" to "文件夹",
            "image" to "图片",
            "video" to "视频",
            "audio" to "音频",
            "doc" to "文档",
            "archive" to "压缩包"
        )
    }

    val scopes = remember(hasDriveContext) {
        if (hasDriveContext) {
            listOf("all" to "全部网盘", "drive" to "当前网盘", "dir" to "当前目录")
        } else {
            listOf("all" to "全部网盘")
        }
    }

    Column(modifier = modifier.fillMaxSize()) {
        Row(
            modifier = Modifier
                .fillMaxWidth()
                .padding(horizontal = 8.dp, vertical = 6.dp),
            verticalAlignment = Alignment.CenterVertically
        ) {
            IconButton(onClick = onClose) {
                Icon(Icons.AutoMirrored.Outlined.ArrowBack, contentDescription = "关闭搜索")
            }
            OutlinedTextField(
                value = state.query,
                onValueChange = onQueryChange,
                placeholder = { Text("搜索全盘文件名或文件夹...") },
                singleLine = true,
                shape = RoundedCornerShape(999.dp),
                keyboardOptions = KeyboardOptions(imeAction = ImeAction.Search),
                keyboardActions = KeyboardActions(onSearch = { onSubmit() }),
                leadingIcon = { Icon(Icons.Outlined.Search, contentDescription = null) },
                trailingIcon = {
                    if (state.query.isNotEmpty()) {
                        IconButton(onClick = { onQueryChange("") }) {
                            Icon(Icons.Outlined.Close, contentDescription = "清空关键词")
                        }
                    }
                },
                modifier = Modifier
                    .weight(1f)
                    .padding(end = 8.dp)
                    .focusRequester(focusRequester)
            )
        }

        LazyRow(
            contentPadding = PaddingValues(horizontal = 16.dp, vertical = 4.dp),
            horizontalArrangement = Arrangement.spacedBy(8.dp)
        ) {
            items(scopes, key = { "scope_${it.first}" }) { (key, label) ->
                FilterChip(
                    selected = (if (hasDriveContext) state.scope else "all") == key,
                    onClick = { onSelectScope(key) },
                    label = { Text(label) }
                )
            }
            item(key = "sort_toggle") {
                val (nextSort, sortLabel) = when (state.sortBy) {
                    "mtime" -> "size" to "按时间"
                    "size" -> "name" to "按大小"
                    else -> "mtime" to "按名称"
                }
                FilterChip(
                    selected = false,
                    onClick = { onSelectSortBy(nextSort) },
                    label = { Text("排序：$sortLabel") }
                )
            }
        }

        LazyRow(
            contentPadding = PaddingValues(horizontal = 16.dp, vertical = 2.dp),
            horizontalArrangement = Arrangement.spacedBy(8.dp)
        ) {
            items(categories, key = { "cat_${it.first}" }) { (key, label) ->
                FilterChip(
                    selected = state.category == key,
                    onClick = { onSelectCategory(key) },
                    label = { Text(label) }
                )
            }
        }

        HorizontalDivider(modifier = Modifier.padding(top = 6.dp))

        when {
            state.isSearching -> {
                Box(modifier = Modifier.fillMaxSize(), contentAlignment = Alignment.Center) {
                    Column(horizontalAlignment = Alignment.CenterHorizontally) {
                        CircularProgressIndicator(strokeWidth = 3.dp)
                        Spacer(modifier = Modifier.height(12.dp))
                        Text(
                            "正在检索网盘索引与目录...",
                            style = MaterialTheme.typography.bodyMedium,
                            color = MaterialTheme.colorScheme.onSurfaceVariant
                        )
                    }
                }
            }

            state.errorMessage != null -> {
                RockPanErrorView(
                    title = "搜索失败",
                    message = state.errorMessage,
                    onRetry = onSubmit
                )
            }

            !state.hasSearched -> {
                Column(
                    modifier = Modifier
                        .fillMaxSize()
                        .padding(16.dp),
                    verticalArrangement = Arrangement.spacedBy(12.dp)
                ) {
                    if (state.recentQueries.isNotEmpty()) {
                        Text(
                            "最近搜索",
                            style = MaterialTheme.typography.labelLarge,
                            color = MaterialTheme.colorScheme.onSurfaceVariant
                        )
                        FlowRow(
                            horizontalArrangement = Arrangement.spacedBy(8.dp),
                            verticalArrangement = Arrangement.spacedBy(8.dp)
                        ) {
                            state.recentQueries.forEach { q ->
                                Surface(
                                    onClick = { onSelectRecentQuery(q) },
                                    shape = RoundedCornerShape(999.dp),
                                    color = MaterialTheme.colorScheme.surfaceVariant
                                ) {
                                    Row(
                                        modifier = Modifier.padding(horizontal = 12.dp, vertical = 6.dp),
                                        verticalAlignment = Alignment.CenterVertically
                                    ) {
                                        Icon(
                                            Icons.Outlined.History,
                                            contentDescription = null,
                                            modifier = Modifier.size(16.dp)
                                        )
                                        Spacer(modifier = Modifier.width(6.dp))
                                        Text(q, style = MaterialTheme.typography.bodyMedium)
                                    }
                                }
                            }
                        }
                    } else {
                        RockPanEmptyView(
                            title = "跨盘全局检索",
                            subtitle = "输入关键词即可实时搜索已接入网盘（自动隔离私密加密目录）",
                            icon = Icons.Outlined.Search
                        )
                    }
                }
            }

            state.hits.isEmpty() -> {
                RockPanEmptyView(
                    title = "未找到匹配结果",
                    subtitle = "尝试更换关键词、放宽分类筛选或切换至「全部网盘」",
                    icon = Icons.Outlined.Search
                )
            }

            else -> {
                val skippedCount = state.sources.count { it.skipped }
                LazyColumn(
                    modifier = Modifier.fillMaxSize(),
                    contentPadding = PaddingValues(vertical = 8.dp)
                ) {
                    item(key = "summary") {
                        Text(
                            text = "找到 ${state.hits.size} 项结果" +
                                if (skippedCount > 0) " · $skippedCount 个加密/锁定盘已跳过" else "",
                            style = MaterialTheme.typography.labelMedium.merge(TabularNumberStyle),
                            color = MaterialTheme.colorScheme.onSurfaceVariant,
                            modifier = Modifier.padding(horizontal = 16.dp, vertical = 6.dp)
                        )
                    }
                    items(
                        count = state.hits.size,
                        key = { idx -> "${state.hits[idx].driveId}:${state.hits[idx].path}" }
                    ) { idx ->
                        val hit = state.hits[idx]
                        SearchHitRow(hit = hit, onClick = { onSelectHit(hit) })
                        if (idx < state.hits.lastIndex) {
                            HorizontalDivider(
                                modifier = Modifier.padding(start = 64.dp, end = 16.dp),
                                color = MaterialTheme.colorScheme.outlineVariant
                            )
                        }
                    }
                }
            }
        }
    }
}

@Composable
private fun SearchHitRow(
    hit: SearchHitDto,
    onClick: () -> Unit
) {
    val icon = resolveCategoryIcon(hit.category, hit.isDir)
    val parentDir = if (hit.isDir) hit.path else parentRelPath(hit.path)
    val meta = buildList {
        if (hit.drive.isNotBlank()) add(hit.drive)
        add(parentDir)
        if (!hit.isDir && hit.size > 0L) add(formatByteSize(hit.size))
        val timeText = formatRelativeTime(hit.modTime)
        if (timeText.isNotBlank()) add(timeText)
    }.joinToString(" · ")

    Row(
        modifier = Modifier
            .fillMaxWidth()
            .clickable(onClick = onClick)
            .padding(horizontal = 16.dp, vertical = 12.dp),
        verticalAlignment = Alignment.CenterVertically
    ) {
        Surface(
            shape = RoundedCornerShape(10.dp),
            color = MaterialTheme.colorScheme.surfaceVariant,
            modifier = Modifier.size(38.dp)
        ) {
            Box(contentAlignment = Alignment.Center) {
                Icon(
                    imageVector = icon,
                    contentDescription = null,
                    tint = MaterialTheme.colorScheme.primary,
                    modifier = Modifier.size(20.dp)
                )
            }
        }
        Spacer(modifier = Modifier.width(12.dp))
        Column(modifier = Modifier.weight(1f)) {
            Text(
                text = formatMiddleEllipsis(hit.name.ifBlank { hit.path }),
                style = MaterialTheme.typography.bodyLarge,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis
            )
            Spacer(modifier = Modifier.height(2.dp))
            Text(
                text = meta,
                style = MaterialTheme.typography.labelMedium.merge(TabularNumberStyle),
                color = MaterialTheme.colorScheme.onSurfaceVariant,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis
            )
        }
    }
}
