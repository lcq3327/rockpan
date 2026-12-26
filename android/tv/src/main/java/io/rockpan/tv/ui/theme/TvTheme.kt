package io.rockpan.tv.ui.theme

import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.material3.darkColorScheme
import androidx.compose.material3.MaterialTheme
import androidx.compose.runtime.Composable
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.unit.dp
import androidx.tv.material3.ExperimentalTvMaterial3Api
import androidx.tv.material3.MaterialTheme as TvMaterialTheme
import androidx.tv.material3.darkColorScheme as tvDarkColorScheme

object TvPalette {
    val Background = Color(0xFF0A0D14)
    val Surface = Color(0xFF141923)
    val SurfaceFocused = Color(0xFF1D2432)
    val SurfaceRaised = Color(0xFF19202D)
    val Border = Color(0xFF283244)
    val Accent = Color(0xFF4F46E5)
    val FocusRing = Color(0xFF60A5FA)
    val TextPrimary = Color(0xFFF8FAFC)
    val TextSecondary = Color(0xFF94A3B8)
    val TextMuted = Color(0xFF64748B)
    val Success = Color(0xFF4ADE80)
    val Warning = Color(0xFFFBBF24)
    val Danger = Color(0xFFF87171)
}

/** 5% 电视过扫描安全区（以 960x540dp 标准 TV 视口计）。 */
val TvOverscanPadding = PaddingValues(horizontal = 48.dp, vertical = 27.dp)

private val M3DarkColors = darkColorScheme(
    primary = TvPalette.FocusRing,
    onPrimary = TvPalette.Background,
    secondary = TvPalette.Accent,
    onSecondary = Color.White,
    background = TvPalette.Background,
    onBackground = TvPalette.TextPrimary,
    surface = TvPalette.Surface,
    onSurface = TvPalette.TextPrimary,
    surfaceVariant = TvPalette.SurfaceRaised,
    onSurfaceVariant = TvPalette.TextSecondary,
    error = TvPalette.Danger
)

@OptIn(ExperimentalTvMaterial3Api::class)
private val TvDarkColors = tvDarkColorScheme(
    primary = TvPalette.FocusRing,
    onPrimary = TvPalette.Background,
    secondary = TvPalette.Accent,
    onSecondary = Color.White,
    background = TvPalette.Background,
    onBackground = TvPalette.TextPrimary,
    surface = TvPalette.Surface,
    onSurface = TvPalette.TextPrimary,
    surfaceVariant = TvPalette.SurfaceRaised,
    onSurfaceVariant = TvPalette.TextSecondary,
    error = TvPalette.Danger
)

@OptIn(ExperimentalTvMaterial3Api::class)
@Composable
fun RockPanTvTheme(content: @Composable () -> Unit) {
    TvMaterialTheme(colorScheme = TvDarkColors) {
        MaterialTheme(
            colorScheme = M3DarkColors,
            content = content
        )
    }
}
