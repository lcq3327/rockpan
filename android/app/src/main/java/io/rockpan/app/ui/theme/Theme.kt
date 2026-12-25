package io.rockpan.app.ui.theme

import android.os.Build
import androidx.compose.foundation.isSystemInDarkTheme
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.darkColorScheme
import androidx.compose.material3.dynamicDarkColorScheme
import androidx.compose.material3.dynamicLightColorScheme
import androidx.compose.material3.lightColorScheme
import androidx.compose.runtime.Composable
import androidx.compose.ui.platform.LocalContext
import io.rockpan.app.data.prefs.ThemeMode

private val LightColors = lightColorScheme(
    primary = RockBlueLight,
    onPrimary = RockOnBlueLight,
    primaryContainer = RockBlueContainerLight,
    onPrimaryContainer = RockOnBlueContainerLight,
    secondary = RockSecondaryLight,
    secondaryContainer = RockSecondaryContainerLight,
    onSecondaryContainer = RockOnSecondaryContainerLight,
    tertiary = RockTertiaryLight,
    tertiaryContainer = RockTertiaryContainerLight,
    onTertiaryContainer = RockOnTertiaryContainerLight,
    background = RockBgLight,
    onBackground = RockOnSurfaceLight,
    surface = RockSurfaceLight,
    onSurface = RockOnSurfaceLight,
    surfaceVariant = RockSurfaceVariantLight,
    onSurfaceVariant = RockOnSurfaceVariantLight,
    surfaceContainerLow = RockSurfaceContainerLowLight,
    surfaceContainer = RockSurfaceContainerLight,
    surfaceContainerHigh = RockSurfaceContainerHighLight,
    outline = RockOutlineLight,
    outlineVariant = RockOutlineVariantLight,
    error = RockErrorLight,
    errorContainer = RockErrorContainerLight,
    onErrorContainer = RockOnErrorContainerLight
)

private val DarkColors = darkColorScheme(
    primary = RockBlueDark,
    onPrimary = RockOnBlueDark,
    primaryContainer = RockBlueContainerDark,
    onPrimaryContainer = RockOnBlueContainerDark,
    secondary = RockSecondaryDark,
    secondaryContainer = RockSecondaryContainerDark,
    onSecondaryContainer = RockOnSecondaryContainerDark,
    tertiary = RockTertiaryDark,
    tertiaryContainer = RockTertiaryContainerDark,
    onTertiaryContainer = RockOnTertiaryContainerDark,
    background = RockBgDark,
    onBackground = RockOnSurfaceDark,
    surface = RockSurfaceDark,
    onSurface = RockOnSurfaceDark,
    surfaceVariant = RockSurfaceVariantDark,
    onSurfaceVariant = RockOnSurfaceVariantDark,
    surfaceContainerLow = RockSurfaceContainerLowDark,
    surfaceContainer = RockSurfaceContainerDark,
    surfaceContainerHigh = RockSurfaceContainerHighDark,
    outline = RockOutlineDark,
    outlineVariant = RockOutlineVariantDark,
    error = RockErrorDark,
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

    MaterialTheme(
        colorScheme = colorScheme,
        typography = RockPanTypography,
        content = content
    )
}
