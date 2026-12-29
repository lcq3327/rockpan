package io.rockpan.app.ui.screens.profile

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
import androidx.compose.material.icons.outlined.History
import androidx.compose.material.icons.outlined.Refresh
import androidx.compose.material.icons.outlined.Replay
import androidx.compose.material3.Card
import androidx.compose.material3.CardDefaults
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.FilledTonalButton
import androidx.compose.material3.FilterChip
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import io.rockpan.app.ui.components.RockPanEmptyView
import io.rockpan.app.ui.components.RockPanLoadingView
import io.rockpan.app.ui.theme.TabularNumberStyle
import io.rockpan.app.utils.formatRelativeTime

@Composable
internal fun OpLogsSubScreen(
    state: ProfileUiState,
    viewModel: ProfileViewModel,
    onBack: () -> Unit,
    showBackButton: Boolean = true,
    modifier: Modifier = Modifier
) {
    Column(modifier = modifier.fillMaxSize()) {
        Row(
            modifier = Modifier
                .fillMaxWidth()
                .padding(horizontal = 8.dp, vertical = 6.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.SpaceBetween
        ) {
            Row(verticalAlignment = Alignment.CenterVertically) {
                if (showBackButton) {
                    IconButton(onClick = onBack) {
                        Icon(Icons.AutoMirrored.Outlined.ArrowBack, contentDescription = "返回")
                    }
                } else {
                    Spacer(modifier = Modifier.width(8.dp))
                }
                Text("操作日志", style = MaterialTheme.typography.titleLarge)
            }
            IconButton(onClick = { viewModel.refreshOpLogs(state.opLogsStatusFilter) }) {
                Icon(Icons.Outlined.Refresh, contentDescription = "刷新日志")
            }
        }

        LazyRow(
            contentPadding = PaddingValues(horizontal = 16.dp, vertical = 4.dp),
            horizontalArrangement = Arrangement.spacedBy(8.dp)
        ) {
            val filters = listOf(
                "" to "全部",
                "ok" to "成功",
                "failed" to "失败",
                "skipped" to "已跳过"
            )
            items(filters, key = { it.first }) { (key, label) ->
                FilterChip(
                    selected = state.opLogsStatusFilter == key,
                    onClick = { viewModel.refreshOpLogs(key) },
                    label = { Text(label) }
                )
            }
        }

        when {
            state.isLoadingOpLogs && state.opLogs.isEmpty() -> {
                RockPanLoadingView(message = "正在读取操作记录...", modifier = Modifier.weight(1f))
            }

            state.opLogs.isEmpty() -> {
                RockPanEmptyView(
                    title = "暂无操作记录",
                    subtitle = "文件复制、移动、重命名、删除与解压记录会保存在此处",
                    icon = Icons.Outlined.History,
                    modifier = Modifier.weight(1f)
                )
            }

            else -> {
                LazyColumn(
                    contentPadding = PaddingValues(horizontal = 16.dp, vertical = 8.dp),
                    verticalArrangement = Arrangement.spacedBy(8.dp),
                    modifier = Modifier.weight(1f)
                ) {
                    items(state.opLogs, key = { it.id }) { item ->
                        val isRetrying = state.retryingOpLogId == item.id
                        Card(
                            shape = RoundedCornerShape(16.dp),
                            colors = CardDefaults.cardColors(containerColor = MaterialTheme.colorScheme.surface)
                        ) {
                            Column(
                                modifier = Modifier
                                    .fillMaxWidth()
                                    .padding(14.dp),
                                verticalArrangement = Arrangement.spacedBy(6.dp)
                            ) {
                                Row(
                                    modifier = Modifier.fillMaxWidth(),
                                    verticalAlignment = Alignment.CenterVertically,
                                    horizontalArrangement = Arrangement.SpaceBetween
                                ) {
                                    Row(
                                        verticalAlignment = Alignment.CenterVertically,
                                        horizontalArrangement = Arrangement.spacedBy(6.dp)
                                    ) {
                                        Surface(
                                            shape = RoundedCornerShape(6.dp),
                                            color = MaterialTheme.colorScheme.primaryContainer
                                        ) {
                                            Text(
                                                text = formatOpTypeLabel(item.opType),
                                                style = MaterialTheme.typography.labelSmall,
                                                color = MaterialTheme.colorScheme.onPrimaryContainer,
                                                modifier = Modifier.padding(horizontal = 6.dp, vertical = 2.dp)
                                            )
                                        }
                                        Surface(
                                            shape = RoundedCornerShape(6.dp),
                                            color = when (item.status.lowercase()) {
                                                "ok" -> MaterialTheme.colorScheme.tertiaryContainer
                                                "failed" -> MaterialTheme.colorScheme.errorContainer
                                                else -> MaterialTheme.colorScheme.surfaceVariant
                                            }
                                        ) {
                                            Text(
                                                text = formatOpStatusLabel(item.status),
                                                style = MaterialTheme.typography.labelSmall,
                                                color = when (item.status.lowercase()) {
                                                    "ok" -> MaterialTheme.colorScheme.onTertiaryContainer
                                                    "failed" -> MaterialTheme.colorScheme.onErrorContainer
                                                    else -> MaterialTheme.colorScheme.onSurfaceVariant
                                                },
                                                modifier = Modifier.padding(horizontal = 6.dp, vertical = 2.dp)
                                            )
                                        }
                                    }
                                    val relTime = formatRelativeTime(item.ts)
                                    if (relTime.isNotBlank()) {
                                        Text(
                                            text = relTime,
                                            style = MaterialTheme.typography.labelSmall.merge(TabularNumberStyle),
                                            color = MaterialTheme.colorScheme.onSurfaceVariant
                                        )
                                    }
                                }

                                if (item.srcPath.isNotBlank()) {
                                    Text(
                                        text = if (item.dstPath.isNotBlank()) {
                                            "${item.srcPath} → ${item.dstPath}"
                                        } else {
                                            item.srcPath
                                        },
                                        style = MaterialTheme.typography.bodySmall,
                                        maxLines = 2,
                                        overflow = TextOverflow.Ellipsis
                                    )
                                }

                                if (item.errMsg.isNotBlank()) {
                                    Text(
                                        text = item.errMsg,
                                        style = MaterialTheme.typography.labelSmall,
                                        color = MaterialTheme.colorScheme.error,
                                        maxLines = 3,
                                        overflow = TextOverflow.Ellipsis
                                    )
                                }

                                if (canRetryOpLog(item)) {
                                    Row(
                                        modifier = Modifier.fillMaxWidth(),
                                        horizontalArrangement = Arrangement.End
                                    ) {
                                        FilledTonalButton(
                                            enabled = state.retryingOpLogId == null,
                                            onClick = { viewModel.retryOpLog(item.id) }
                                        ) {
                                            if (isRetrying) {
                                                CircularProgressIndicator(strokeWidth = 2.dp, modifier = Modifier.size(16.dp))
                                            } else {
                                                Icon(Icons.Outlined.Replay, contentDescription = null, modifier = Modifier.size(16.dp))
                                            }
                                            Spacer(modifier = Modifier.width(6.dp))
                                            Text("重试操作")
                                        }
                                    }
                                }
                            }
                        }
                    }

                    if (state.opLogs.size < state.opLogsTotal) {
                        item(key = "load_more_oplogs") {
                            OutlinedButton(
                                enabled = !state.isLoadingOpLogs,
                                onClick = { viewModel.loadMoreOpLogs() },
                                modifier = Modifier.fillMaxWidth()
                            ) {
                                Text("加载更多（${state.opLogs.size} / ${state.opLogsTotal}）")
                            }
                        }
                    }
                    item { Spacer(modifier = Modifier.height(12.dp)) }
                }
            }
        }
    }
}
