package io.rockpan.app.ui.theme

import android.os.Build
import androidx.compose.foundation.isSystemInDarkTheme
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Shapes
import androidx.compose.material3.darkColorScheme
import androidx.compose.material3.dynamicDarkColorScheme
import androidx.compose.material3.dynamicLightColorScheme
import androidx.compose.material3.lightColorScheme
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.ReadOnlyComposable
import androidx.compose.runtime.staticCompositionLocalOf
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.unit.dp
import io.rockpan.app.data.prefs.ThemeMode

// 统一圆角体系：消除原先 8 种圆角混用（小标签 8 / 输入与按钮 12 / 常规卡片 16 / 主卡片与弹窗 20 / 抽屉与大卡 28）
val RockPanShapes = Shapes(
    extraSmall = RoundedCornerShape(8.dp),
    small = RoundedCornerShape(12.dp),
    medium = RoundedCornerShape(16.dp),
    large = RoundedCornerShape(20.dp),
    extraLarge = RoundedCornerShape(28.dp)
)

val LocalRockPanSemanticColors = staticCompositionLocalOf { LightSemanticColors }

val MaterialTheme.semanticColors: RockPanSemanticColors
    @Composable
    @ReadOnlyComposable
    get() = LocalRockPanSemanticColors.current

private val LightColors = lightColorScheme(
    primary = RockBlueLight,
    onPrimary = RockOnBlueLight,
    primaryContainer = RockBlueContainerLight,
    onPrimaryContainer = RockOnBlueContainerLight,
    secondary = RockSecondaryLight,
    onSecondary = RockOnSecondaryLight,
    secondaryContainer = RockSecondaryContainerLight,
    onSecondaryContainer = RockOnSecondaryContainerLight,
    tertiary = RockTertiaryLight,
    onTertiary = RockOnTertiaryLight,
    tertiaryContainer = RockTertiaryContainerLight,
    onTertiaryContainer = RockOnTertiaryContainerLight,
    background = RockBgLight,
    onBackground = RockOnSurfaceLight,
    surface = RockSurfaceLight,
    onSurface = RockOnSurfaceLight,
    surfaceVariant = RockSurfaceVariantLight,
    onSurfaceVariant = RockOnSurfaceVariantLight,
    surfaceContainerLowest = RockSurfaceContainerLowestLight,
    surfaceContainerLow = RockSurfaceContainerLowLight,
    surfaceContainer = RockSurfaceContainerLight,
    surfaceContainerHigh = RockSurfaceContainerHighLight,
    surfaceContainerHighest = RockSurfaceContainerHighestLight,
    outline = RockOutlineLight,
    outlineVariant = RockOutlineVariantLight,
    error = RockErrorLight,
    onError = RockOnErrorLight,
    errorContainer = RockErrorContainerLight,
    onErrorContainer = RockOnErrorContainerLight
)

private val DarkColors = darkColorScheme(
    primary = RockBlueDark,
    onPrimary = RockOnBlueDark,
    primaryContainer = RockBlueContainerDark,
    onPrimaryContainer = RockOnBlueContainerDark,
    secondary = RockSecondaryDark,
    onSecondary = RockOnSecondaryDark,
    secondaryContainer = RockSecondaryContainerDark,
    onSecondaryContainer = RockOnSecondaryContainerDark,
    tertiary = RockTertiaryDark,
    onTertiary = RockOnTertiaryDark,
    tertiaryContainer = RockTertiaryContainerDark,
    onTertiaryContainer = RockOnTertiaryContainerDark,
    background = RockBgDark,
    onBackground = RockOnSurfaceDark,
    surface = RockSurfaceDark,
    onSurface = RockOnSurfaceDark,
    surfaceVariant = RockSurfaceVariantDark,
    onSurfaceVariant = RockOnSurfaceVariantDark,
    surfaceContainerLowest = RockSurfaceContainerLowestDark,
    surfaceContainerLow = RockSurfaceContainerLowDark,
    surfaceContainer = RockSurfaceContainerDark,
    surfaceContainerHigh = RockSurfaceContainerHighDark,
    surfaceContainerHighest = RockSurfaceContainerHighestDark,
    outline = RockOutlineDark,
    outlineVariant = RockOutlineVariantDark,
    error = RockErrorDark,
    onError = RockOnErrorDark,
    errorContainer = RockErrorContainerDark,
    onErrorContainer = RockOnErrorContainerDark
)

@Composable
fun isEffectiveDarkTheme(themeMode: ThemeMode): Boolean {
    return when (themeMode) {
        ThemeMode.LIGHT -> false
        ThemeMode.DARK -> true
        ThemeMode.SYSTEM -> isSystemInDarkTheme()
    }
}

@Composable
fun RockPanTheme(
    themeMode: ThemeMode = ThemeMode.SYSTEM,
    dynamicColorEnabled: Boolean = false,
    content: @Composable () -> Unit
) {
    val darkTheme = isEffectiveDarkTheme(themeMode)
    val context = LocalContext.current
    val colorScheme = when {
        dynamicColorEnabled && Build.VERSION.SDK_INT >= Build.VERSION_CODES.S -> {
            if (darkTheme) dynamicDarkColorScheme(context) else dynamicLightColorScheme(context)
        }
        darkTheme -> DarkColors
        else -> LightColors
    }
    val semanticColors = if (darkTheme) DarkSemanticColors else LightSemanticColors

    CompositionLocalProvider(LocalRockPanSemanticColors provides semanticColors) {
        MaterialTheme(
            colorScheme = colorScheme,
            typography = RockPanTypography,
            shapes = RockPanShapes,
            content = content
        )
    }
}
