package io.rockpan.tv.ui.theme

import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Typography
import androidx.compose.material3.darkColorScheme
import androidx.compose.runtime.Composable
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.tv.material3.ExperimentalTvMaterial3Api
import androidx.tv.material3.MaterialTheme as TvMaterialTheme
import androidx.tv.material3.Typography as TvM3Typography
import androidx.tv.material3.darkColorScheme as tvDarkColorScheme

/**
 * RockPan TV 客厅影院色板。
 * 暗色层级确保次要与静音文本在背景及卡片表面均满足 >= 4.5:1 对比度，
 * 并统一收敛 Hero 渐隐遮罩、半透明磨砂胶囊与 4K/HDR/DV/Atmos 徽标令牌。
 */
object TvPalette {
    val Background = Color(0xFF07090F)
    val Surface = Color(0xFF111622)
    val SurfaceRaised = Color(0xFF181F2E)
    val SurfaceFocused = Color(0xFF212B3F)

    // 半透明影院磨砂层与浮层遮罩
    val NavBarGlass = Color(0xB80A0F1A)
    val SurfaceGlass = Color(0xB8111827)
    val SurfaceGlassFocused = Color(0xEB1F2B42)
    val SurfaceOverlay = Color(0xEB090D16)
    val Scrim = Color(0xFF000000)
    val ScrimLight = Color(0x4D000000)
    val ScrimMedium = Color(0xAD07090F)
    val ScrimHeavy = Color(0xEB07090F)

    // 边框与高光
    val Border = Color(0xFF2D3950)
    val BorderSubtle = Color(0x3DFFFFFF)
    val HighlightSheen = Color(0x22FFFFFF)
    val TrackInactive = Color(0x38FFFFFF)
    val White = Color(0xFFFFFFFF)

    // 品牌强调与焦点体系
    val Accent = Color(0xFF5B5CE6)
    val AccentMuted = Color(0x4D5B5CE6)
    val FocusRing = Color(0xFF7CC4FA)
    val PrimaryButtonContainer = Color(0xFFF8FAFC)
    val PrimaryButtonContent = Color(0xFF07090F)
    val PrimaryButtonFocused = Color(0xFF7CC4FA)
    val PrimaryButtonFocusedContent = Color(0xFF07090F)

    // 高对比文字层级（在 SurfaceRaised #181F2E 上对比度均 >= 7:1）
    val TextPrimary = Color(0xFFF8FAFC)
    val TextSecondary = Color(0xFFCBD5E1)
    val TextMuted = Color(0xFF9EB0C7)

    // 语义状态色
    val Success = Color(0xFF4ADE80)
    val Warning = Color(0xFFFBBF24)
    val Danger = Color(0xFFF87171)

    // 技术规格徽标令牌（4K / HDR / DV / Atmos）
    val Badge4kBg = Color(0xCC1E3A5F)
    val Badge4kText = Color(0xFF93C5FD)
    val BadgeHdrBg = Color(0xCC422006)
    val BadgeHdrText = Color(0xFFFDE047)
    val BadgeDvBg = Color(0xCC3B0764)
    val BadgeDvText = Color(0xFFE879F9)
    val BadgeAtmosBg = Color(0xCC064E3B)
    val BadgeAtmosText = Color(0xFF6EE7B7)
    val BadgeNeutralBg = Color(0xBF0B101B)
    val BadgeNeutralText = Color(0xFFE2E8F0)

    // 无海报/剧照时的暗色影院胶片渐变占位
    val ArtworkGradients: List<List<Color>> = listOf(
        listOf(Color(0xFF1A2236), Color(0xFF2B2769)),
        listOf(Color(0xFF0D233A), Color(0xFF1B3554)),
        listOf(Color(0xFF11292D), Color(0xFF1C3B42)),
        listOf(Color(0xFF281934), Color(0xFF1A2136))
    )
}

/**
 * 10-foot 客厅 3 米远距字阶规范：
 * - 正文 >= 16.sp
 * - 辅助/标签/徽标 >= 14.sp（全端零 10–13.sp 小字）
 * - 标题 20–36.sp
 * - 时长/评分/进度使用等宽数字 tnum
 */
object TvTypography {
    val HeroTitle = TextStyle(
        fontSize = 32.sp,
        lineHeight = 38.sp,
        fontWeight = FontWeight.Bold,
        letterSpacing = (-0.2).sp
    )
    val ScreenTitle = TextStyle(
        fontSize = 26.sp,
        lineHeight = 32.sp,
        fontWeight = FontWeight.Bold
    )
    val SectionTitle = TextStyle(
        fontSize = 20.sp,
        lineHeight = 26.sp,
        fontWeight = FontWeight.SemiBold
    )
    val CardTitle = TextStyle(
        fontSize = 16.sp,
        lineHeight = 22.sp,
        fontWeight = FontWeight.SemiBold
    )
    val Body = TextStyle(
        fontSize = 16.sp,
        lineHeight = 23.sp,
        fontWeight = FontWeight.Normal
    )
    val BodyMedium = TextStyle(
        fontSize = 16.sp,
        lineHeight = 22.sp,
        fontWeight = FontWeight.Medium
    )
    val Label = TextStyle(
        fontSize = 14.sp,
        lineHeight = 19.sp,
        fontWeight = FontWeight.Normal
    )
    val LabelMedium = TextStyle(
        fontSize = 14.sp,
        lineHeight = 19.sp,
        fontWeight = FontWeight.Medium
    )
    val Badge = TextStyle(
        fontSize = 14.sp,
        lineHeight = 17.sp,
        fontWeight = FontWeight.SemiBold,
        fontFeatureSettings = "tnum"
    )
    val Numeric = TextStyle(
        fontSize = 16.sp,
        lineHeight = 20.sp,
        fontWeight = FontWeight.Medium,
        fontFeatureSettings = "tnum"
    )
    val NumericSmall = TextStyle(
        fontSize = 14.sp,
        lineHeight = 18.sp,
        fontWeight = FontWeight.Medium,
        fontFeatureSettings = "tnum"
    )
    val NumericLarge = TextStyle(
        fontSize = 34.sp,
        lineHeight = 40.sp,
        fontWeight = FontWeight.Bold,
        letterSpacing = 4.sp,
        fontFeatureSettings = "tnum"
    )
    val KeypadDigit = TextStyle(
        fontSize = 22.sp,
        lineHeight = 26.sp,
        fontWeight = FontWeight.SemiBold,
        fontFeatureSettings = "tnum"
    )

    // 字幕实时预览字号档位（按 10-foot 客厅观看距离映射）
    val SubtitlePreviewSmall = TextStyle(fontSize = 16.sp, lineHeight = 22.sp, fontWeight = FontWeight.Medium)
    val SubtitlePreviewMedium = TextStyle(fontSize = 20.sp, lineHeight = 26.sp, fontWeight = FontWeight.Medium)
    val SubtitlePreviewLarge = TextStyle(fontSize = 24.sp, lineHeight = 30.sp, fontWeight = FontWeight.Medium)
    val SubtitlePreviewXLarge = TextStyle(fontSize = 28.sp, lineHeight = 34.sp, fontWeight = FontWeight.Medium)
}

/** 根据 4K / HDR / DV / Atmos 等技术标签匹配影院徽标配色令牌。 */
fun tvTechBadgeColors(tag: String): Pair<Color, Color> {
    val upper = tag.trim().uppercase()
    return when {
        upper == "4K" || upper == "2160P" || upper.contains("4K") ->
            TvPalette.Badge4kBg to TvPalette.Badge4kText
        upper == "DV" || upper == "DOVI" || upper.contains("杜比视界") ->
            TvPalette.BadgeDvBg to TvPalette.BadgeDvText
        upper.startsWith("HDR") ->
            TvPalette.BadgeHdrBg to TvPalette.BadgeHdrText
        upper.contains("ATMOS") || upper.contains("TRUEHD") || upper.contains("DTS") || upper.contains("全景声") ->
            TvPalette.BadgeAtmosBg to TvPalette.BadgeAtmosText
        else ->
            TvPalette.BadgeNeutralBg to TvPalette.BadgeNeutralText
    }
}

/** 5% 电视过扫描安全区（以 960x540dp 标准 TV 视口计）。 */
val TvOverscanPadding = PaddingValues(horizontal = 48.dp, vertical = 27.dp)

/** 非 Hero 页在悬浮顶部胶囊导航栏下方的标准安全区留白。 */
val TvTopBarContentPadding = PaddingValues(start = 48.dp, end = 48.dp, top = 92.dp, bottom = 27.dp)

private val M3DarkColors = darkColorScheme(
    primary = TvPalette.FocusRing,
    onPrimary = TvPalette.Background,
    secondary = TvPalette.Accent,
    onSecondary = TvPalette.White,
    background = TvPalette.Background,
    onBackground = TvPalette.TextPrimary,
    surface = TvPalette.Surface,
    onSurface = TvPalette.TextPrimary,
    surfaceVariant = TvPalette.SurfaceRaised,
    onSurfaceVariant = TvPalette.TextSecondary,
    error = TvPalette.Danger
)

private val M3Typography = Typography(
    displaySmall = TvTypography.HeroTitle,
    headlineMedium = TvTypography.ScreenTitle,
    titleLarge = TvTypography.SectionTitle,
    titleMedium = TvTypography.CardTitle,
    bodyLarge = TvTypography.Body,
    bodyMedium = TvTypography.Body,
    labelLarge = TvTypography.BodyMedium,
    labelMedium = TvTypography.LabelMedium,
    labelSmall = TvTypography.Label
)

@OptIn(ExperimentalTvMaterial3Api::class)
private val TvDarkColors = tvDarkColorScheme(
    primary = TvPalette.FocusRing,
    onPrimary = TvPalette.Background,
    secondary = TvPalette.Accent,
    onSecondary = TvPalette.White,
    background = TvPalette.Background,
    onBackground = TvPalette.TextPrimary,
    surface = TvPalette.Surface,
    onSurface = TvPalette.TextPrimary,
    surfaceVariant = TvPalette.SurfaceRaised,
    onSurfaceVariant = TvPalette.TextSecondary,
    error = TvPalette.Danger
)

@OptIn(ExperimentalTvMaterial3Api::class)
private val TvM3TypographyConfig = TvM3Typography(
    displaySmall = TvTypography.HeroTitle,
    headlineMedium = TvTypography.ScreenTitle,
    titleLarge = TvTypography.SectionTitle,
    titleMedium = TvTypography.CardTitle,
    bodyLarge = TvTypography.Body,
    bodyMedium = TvTypography.Body,
    labelLarge = TvTypography.BodyMedium,
    labelMedium = TvTypography.LabelMedium,
    labelSmall = TvTypography.Label
)

@OptIn(ExperimentalTvMaterial3Api::class)
@Composable
fun RockPanTvTheme(content: @Composable () -> Unit) {
    TvMaterialTheme(
        colorScheme = TvDarkColors,
        typography = TvM3TypographyConfig
    ) {
        MaterialTheme(
            colorScheme = M3DarkColors,
            typography = M3Typography,
            content = content
        )
    }
}
