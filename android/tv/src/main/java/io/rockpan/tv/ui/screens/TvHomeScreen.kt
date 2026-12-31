package io.rockpan.tv.ui.screens

import androidx.compose.animation.Crossfade
import androidx.compose.animation.core.tween
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.outlined.Cloud
import androidx.compose.material.icons.outlined.Folder
import androidx.compose.material.icons.outlined.Movie
import androidx.compose.material.icons.outlined.PlayCircleOutline
import androidx.compose.material.icons.outlined.QrCode2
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
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import coil3.compose.AsyncImage
import io.rockpan.app.data.api.RockPanApiClient
import io.rockpan.app.data.cache.ThumbnailCacheManager
import io.rockpan.tv.TV_HERO_FOCUS_DEBOUNCE_MS
import io.rockpan.tv.TvHeroShowcase
import io.rockpan.tv.TvLibraryEmptyState
import io.rockpan.tv.ui.TvGlassButton
import io.rockpan.tv.ui.TvPrimaryButton
import io.rockpan.tv.ui.theme.TvPalette
import io.rockpan.tv.ui.theme.TvTypography
import io.rockpan.tv.ui.theme.tvTechBadgeColors
import kotlinx.coroutines.delay
import kotlin.math.abs

/**
 * 客厅影院 16:9 宽屏剧照 / 封面图元件（供继续观看、网盘浏览、详情选集与播放器选集共用）。
 * 去除整图蒙灰，仅在必要角落保留克制微标与底部细进度条。
 */
@Composable
internal fun TvCinemaPosterArtwork(
    apiClient: RockPanApiClient,
    thumbnailCacheManager: ThumbnailCacheManager,
    driveId: String,
    posterPath: String,
    titleSeed: String,
    episodeBadge: String?,
    qualityTags: List<String>,
    topLeftPill: String? = null,
    topLeftAccent: Color = TvPalette.FocusRing,
    bottomRightPill: String? = null,
    progressRatio: Float? = null,
    imageWidthPx: Int = 540,
    showFocusSheen: Boolean = false,
    modifier: Modifier = Modifier
) {
    val gradIdx = remember(titleSeed) { abs(titleSeed.hashCode()) % TvPalette.ArtworkGradients.size }
    val backdropColors = TvPalette.ArtworkGradients[gradIdx]

    Box(
        modifier = modifier
            .fillMaxWidth()
            .background(Brush.linearGradient(backdropColors))
    ) {
        if (driveId.isNotBlank() && posterPath.isNotBlank()) {
            val thumbUrl = remember(driveId, posterPath, imageWidthPx) {
                apiClient.buildThumbnailUrl(driveId, posterPath, widthPx = imageWidthPx)
            }
            val loader = remember(thumbnailCacheManager) {
                thumbnailCacheManager.imageLoaderFor(isCryptScope = false)
            }
            AsyncImage(
                model = thumbUrl,
                imageLoader = loader,
                contentDescription = titleSeed,
                contentScale = ContentScale.Crop,
                modifier = Modifier.fillMaxSize()
            )
            // 仅在底部做轻柔暗角衬托进度条与右下角微标，严禁整图蒙灰
            Box(
                modifier = Modifier
                    .fillMaxWidth()
                    .height(52.dp)
                    .align(Alignment.BottomCenter)
                    .background(
                        Brush.verticalGradient(
                            colors = listOf(Color.Transparent, TvPalette.ScrimMedium)
                        )
                    )
            )
        } else {
            Column(
                modifier = Modifier
                    .align(Alignment.Center)
                    .padding(horizontal = 14.dp),
                horizontalAlignment = Alignment.CenterHorizontally,
                verticalArrangement = Arrangement.spacedBy(8.dp)
            ) {
                if (!episodeBadge.isNullOrBlank()) {
                    Text(
                        text = episodeBadge,
                        color = TvPalette.TextPrimary,
                        style = TvTypography.SectionTitle,
                        maxLines = 1
                    )
                } else {
                    Icon(
                        imageVector = Icons.Outlined.PlayCircleOutline,
                        contentDescription = null,
                        tint = TvPalette.TextSecondary,
                        modifier = Modifier.size(36.dp)
                    )
                }
                if (qualityTags.isNotEmpty()) {
                    Row(horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                        qualityTags.take(2).forEach { tag ->
                            TvTechBadge(tag = tag)
                        }
                    }
                }
            }
        }

        if (!topLeftPill.isNullOrBlank()) {
            Box(
                modifier = Modifier
                    .align(Alignment.TopStart)
                    .padding(8.dp)
                    .background(TvPalette.BadgeNeutralBg, RoundedCornerShape(6.dp))
                    .padding(horizontal = 8.dp, vertical = 3.dp)
            ) {
                Text(
                    text = topLeftPill,
                    color = topLeftAccent,
                    style = TvTypography.Badge,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis
                )
            }
        }

        if (!bottomRightPill.isNullOrBlank()) {
            Box(
                modifier = Modifier
                    .align(Alignment.BottomEnd)
                    .padding(horizontal = 8.dp, vertical = if (progressRatio != null) 9.dp else 8.dp)
                    .background(TvPalette.BadgeNeutralBg, RoundedCornerShape(6.dp))
                    .padding(horizontal = 8.dp, vertical = 3.dp)
            ) {
                Text(
                    text = bottomRightPill,
                    color = TvPalette.TextPrimary,
                    style = TvTypography.Badge,
                    maxLines = 1
                )
            }
        }

        if (showFocusSheen) {
            Box(
                modifier = Modifier
                    .fillMaxSize()
                    .background(
                        Brush.verticalGradient(
                            listOf(TvPalette.HighlightSheen, Color.Transparent)
                        )
                    )
            )
        }

        if (progressRatio != null) {
            LinearProgressIndicator(
                progress = { progressRatio.coerceIn(0f, 1f) },
                modifier = Modifier
                    .align(Alignment.BottomCenter)
                    .fillMaxWidth()
                    .height(4.dp),
                color = TvPalette.FocusRing,
                trackColor = TvPalette.TrackInactive
            )
        }
    }
}

/** 技术规格徽标（4K / HDR / DV / Atmos），统一采用 14.sp 等宽数字令牌。 */
@Composable
internal fun TvTechBadge(
    tag: String,
    modifier: Modifier = Modifier
) {
    val (bg, fg) = tvTechBadgeColors(tag)
    Box(
        modifier = modifier
            .background(bg, RoundedCornerShape(6.dp))
            .padding(horizontal = 8.dp, vertical = 3.dp)
    ) {
        Text(
            text = tag,
            color = fg,
            style = TvTypography.Badge,
            maxLines = 1
        )
    }
}

/** 通用信息徽标（评分、年份、网盘来源等），统一 >= 14.sp。 */
@Composable
internal fun TvMetaPill(
    text: String,
    color: Color = TvPalette.TextPrimary,
    modifier: Modifier = Modifier
) {
    Box(
        modifier = modifier
            .background(TvPalette.BadgeNeutralBg, RoundedCornerShape(6.dp))
            .padding(horizontal = 9.dp, vertical = 3.dp)
    ) {
        Text(
            text = text,
            color = color,
            style = TvTypography.Badge,
            maxLines = 1,
            overflow = TextOverflow.Ellipsis
        )
    }
}

/**
 * 影视库首屏顶部紧凑动态剧照 Hero（约占屏高 42%，剧照铺展至悬浮顶部导航栏后方）。
 * 随遥控器焦点在「继续观看」与「海报墙」间移动，Crossfade 切换 1280px 高清剧照与元信息。
 */
@OptIn(ExperimentalLayoutApi::class)
@Composable
internal fun TvCinemaHeroBanner(
    showcase: TvHeroShowcase,
    apiClient: RockPanApiClient,
    thumbnailCacheManager: ThumbnailCacheManager,
    modifier: Modifier = Modifier,
    backdropDebounceMs: Long = TV_HERO_FOCUS_DEBOUNCE_MS
) {
    // 若调用方未外置防抖，可由 Hero 内部兜底按焦点停留时长防抖加载 1280px 剧照
    var activeBackdrop by remember { mutableStateOf(showcase.backdropDriveId to showcase.backdropPath) }
    val targetBackdrop = showcase.backdropDriveId to showcase.backdropPath
    LaunchedEffect(targetBackdrop, backdropDebounceMs) {
        if (backdropDebounceMs <= 0L || activeBackdrop == targetBackdrop) {
            activeBackdrop = targetBackdrop
        } else {
            delay(backdropDebounceMs)
            activeBackdrop = targetBackdrop
        }
    }

    Box(
        modifier = modifier
            .fillMaxWidth()
            .height(236.dp)
            .background(TvPalette.Background)
    ) {
        // 高清 1280px 全幅剧照背景，平滑 Crossfade
        Crossfade(
            targetState = activeBackdrop,
            animationSpec = tween(durationMillis = 360),
            label = "heroBackdropCrossfade",
            modifier = Modifier.fillMaxSize()
        ) { (drvId, imgPath) ->
            if (drvId.isNotBlank() && imgPath.isNotBlank()) {
                val bgUrl = remember(drvId, imgPath) {
                    apiClient.buildThumbnailUrl(drvId, imgPath, widthPx = 1280)
                }
                val loader = remember(thumbnailCacheManager) {
                    thumbnailCacheManager.imageLoaderFor(isCryptScope = false)
                }
                AsyncImage(
                    model = bgUrl,
                    imageLoader = loader,
                    contentDescription = null,
                    contentScale = ContentScale.Crop,
                    modifier = Modifier.fillMaxSize()
                )
            } else {
                val gradIdx = remember(showcase.id) {
                    abs(showcase.id.hashCode()) % TvPalette.ArtworkGradients.size
                }
                Box(
                    modifier = Modifier
                        .fillMaxSize()
                        .background(Brush.horizontalGradient(TvPalette.ArtworkGradients[gradIdx]))
                )
            }
        }

        // 左侧阅读区渐隐暗遮罩（保留右侧剧照通透感）
        Box(
            modifier = Modifier
                .fillMaxSize()
                .background(
                    Brush.horizontalGradient(
                        0.0f to TvPalette.Background,
                        0.42f to TvPalette.ScrimHeavy,
                        0.72f to TvPalette.ScrimLight,
                        1.0f to Color.Transparent
                    )
                )
        )

        // 底部自然融进主画布深色背景 + 顶部轻柔衬托悬浮导航栏
        Box(
            modifier = Modifier
                .fillMaxSize()
                .background(
                    Brush.verticalGradient(
                        0.0f to TvPalette.ScrimLight,
                        0.32f to Color.Transparent,
                        0.76f to TvPalette.ScrimMedium,
                        1.0f to TvPalette.Background
                    )
                )
        )

        // Hero 文案区域（避让顶部悬浮导航栏，严格处于 5% 安全区内）
        Crossfade(
            targetState = showcase,
            animationSpec = tween(durationMillis = 240),
            label = "heroMetaCrossfade",
            modifier = Modifier
                .align(Alignment.BottomStart)
                .fillMaxWidth()
                .padding(start = 48.dp, end = 48.dp, top = 80.dp, bottom = 14.dp)
        ) { current ->
            Column(
                modifier = Modifier.widthIn(max = 640.dp),
                verticalArrangement = Arrangement.spacedBy(8.dp)
            ) {
                Text(
                    text = current.title,
                    color = TvPalette.TextPrimary,
                    style = TvTypography.HeroTitle,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis
                )

                FlowRow(
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                    verticalArrangement = Arrangement.spacedBy(6.dp)
                ) {
                    if (current.ratingBadge.isNotBlank()) {
                        TvMetaPill(text = current.ratingBadge, color = TvPalette.Warning)
                    }
                    current.metaLineItems.take(4).forEach { meta ->
                        TvMetaPill(text = meta, color = TvPalette.TextSecondary)
                    }
                    current.techTags.take(3).forEach { tag ->
                        TvTechBadge(tag = tag)
                    }
                }

                Text(
                    text = current.synopsis,
                    color = TvPalette.TextSecondary,
                    style = TvTypography.Body,
                    maxLines = 2,
                    overflow = TextOverflow.Ellipsis
                )

                Text(
                    text = current.actionHint,
                    color = TvPalette.FocusRing,
                    style = TvTypography.LabelMedium,
                    maxLines = 1
                )
            }
        }
    }
}

/**
 * 影视库空库 / 无网盘影院引导卡片。
 */
@OptIn(ExperimentalLayoutApi::class)
@Composable
internal fun TvCinemaEmptyGuide(
    emptyState: TvLibraryEmptyState,
    favoriteFolderCount: Int,
    scanning: Boolean,
    onImportFavorites: () -> Unit,
    onOpenDrivesTab: () -> Unit,
    onAddDrive: () -> Unit,
    modifier: Modifier = Modifier
) {
    val title = when (emptyState) {
        TvLibraryEmptyState.NO_DRIVES -> "开启你的客厅私人影院"
        TvLibraryEmptyState.NO_SOURCES -> "搭建你的高清影视海报墙"
        TvLibraryEmptyState.READY -> ""
    }
    val subtitle = when (emptyState) {
        TvLibraryEmptyState.NO_DRIVES ->
            "支持手机 / 电脑同局域网一键推送网盘，或大屏扫码直登百度、天翼、夸克、UC、联通网盘（自动隐藏私密加密内容）。"
        TvLibraryEmptyState.NO_SOURCES ->
            "选择存放电影或剧集的非加密网盘目录后，RockPan TV 将自动识别季集、解析本地 .nfo 简介评分并匹配高清海报与剧照。"
        TvLibraryEmptyState.READY -> ""
    }

    Box(
        modifier = modifier
            .fillMaxWidth()
            .background(
                Brush.horizontalGradient(TvPalette.ArtworkGradients.first()),
                RoundedCornerShape(22.dp)
            )
            .border(1.dp, TvPalette.BorderSubtle, RoundedCornerShape(22.dp))
            .padding(horizontal = 36.dp, vertical = 32.dp)
    ) {
        Column(
            modifier = Modifier.fillMaxWidth(),
            verticalArrangement = Arrangement.spacedBy(16.dp)
        ) {
            Row(
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(12.dp)
            ) {
                Icon(
                    imageVector = if (emptyState == TvLibraryEmptyState.NO_DRIVES) Icons.Outlined.Cloud else Icons.Outlined.Movie,
                    contentDescription = null,
                    tint = TvPalette.FocusRing,
                    modifier = Modifier.size(30.dp)
                )
                Text(
                    text = title,
                    color = TvPalette.TextPrimary,
                    style = TvTypography.ScreenTitle
                )
            }

            Text(
                text = subtitle,
                color = TvPalette.TextSecondary,
                style = TvTypography.Body,
                modifier = Modifier.widthIn(max = 720.dp)
            )

            Spacer(modifier = Modifier.height(4.dp))

            FlowRow(
                horizontalArrangement = Arrangement.spacedBy(14.dp),
                verticalArrangement = Arrangement.spacedBy(12.dp)
            ) {
                if (emptyState == TvLibraryEmptyState.NO_DRIVES) {
                    TvPrimaryButton(
                        label = "手机一键扫码同步 / 添加网盘",
                        icon = Icons.Outlined.QrCode2,
                        onClick = onAddDrive
                    )
                    TvGlassButton(
                        label = "前往网盘页",
                        icon = Icons.Outlined.Cloud,
                        onClick = onOpenDrivesTab
                    )
                } else {
                    if (favoriteFolderCount > 0) {
                        TvPrimaryButton(
                            label = if (scanning) "正在导入并扫描…" else "导入常看目录（$favoriteFolderCount 个）",
                            icon = Icons.Outlined.Folder,
                            onClick = onImportFavorites
                        )
                        TvGlassButton(
                            label = "前往网盘添加影视目录",
                            icon = Icons.Outlined.Cloud,
                            onClick = onOpenDrivesTab
                        )
                    } else {
                        TvPrimaryButton(
                            label = "前往网盘添加影视目录",
                            icon = Icons.Outlined.Cloud,
                            onClick = onOpenDrivesTab
                        )
                    }
                    TvGlassButton(
                        label = "手机一键扫码同步",
                        icon = Icons.Outlined.QrCode2,
                        onClick = onAddDrive
                    )
                }
            }
        }
    }
}
