package io.rockpan.app.ui.theme

import androidx.compose.runtime.Immutable
import androidx.compose.ui.graphics.Color

// RockPan 品牌蓝 Material 3 极简通透浅/暗色调色板（正文与次要文本对比度均 >= 4.5:1）
val RockBlueLight = Color(0xFF005EC4)
val RockOnBlueLight = Color(0xFFFFFFFF)
val RockBlueContainerLight = Color(0xFFE3EEFF)
val RockOnBlueContainerLight = Color(0xFF001C3D)

val RockSecondaryLight = Color(0xFF475D7A)
val RockOnSecondaryLight = Color(0xFFFFFFFF)
val RockSecondaryContainerLight = Color(0xFFE4ECF7)
val RockOnSecondaryContainerLight = Color(0xFF15253A)

val RockTertiaryLight = Color(0xFF1B7A54)
val RockOnTertiaryLight = Color(0xFFFFFFFF)
val RockTertiaryContainerLight = Color(0xFFD6F4E4)
val RockOnTertiaryContainerLight = Color(0xFF052B1B)

// 浅色模式完整 M3 Surface 5 级容器层级：背景柔和灰蓝，卡片纯白配合 1.dp outlineVariant 轻描边
val RockBgLight = Color(0xFFF4F6FA)
val RockSurfaceLight = Color(0xFFFFFFFF)
val RockSurfaceVariantLight = Color(0xFFEAEFF7)
val RockSurfaceContainerLowestLight = Color(0xFFFFFFFF)
val RockSurfaceContainerLowLight = Color(0xFFF7F9FC)
val RockSurfaceContainerLight = Color(0xFFF0F4FA)
val RockSurfaceContainerHighLight = Color(0xFFE8EEF6)
val RockSurfaceContainerHighestLight = Color(0xFFDFE7F2)
val RockOnSurfaceLight = Color(0xFF111827)
val RockOnSurfaceVariantLight = Color(0xFF4B5563)
val RockOutlineLight = Color(0xFFC2CCD9)
val RockOutlineVariantLight = Color(0xFFE3E8F0)
val RockErrorLight = Color(0xFFC41E2F)
val RockOnErrorLight = Color(0xFFFFFFFF)
val RockErrorContainerLight = Color(0xFFFFE4E6)
val RockOnErrorContainerLight = Color(0xFF4A050D)

val RockBlueDark = Color(0xFF7BB9FF)
val RockOnBlueDark = Color(0xFF003063)
val RockBlueContainerDark = Color(0xFF0D3A6E)
val RockOnBlueContainerDark = Color(0xFFD9EAFF)

val RockSecondaryDark = Color(0xFFB3C7E6)
val RockOnSecondaryDark = Color(0xFF1C2E45)
val RockSecondaryContainerDark = Color(0xFF283B54)
val RockOnSecondaryContainerDark = Color(0xFFDCE8FA)

val RockTertiaryDark = Color(0xFF6CD9A6)
val RockOnTertiaryDark = Color(0xFF003822)
val RockTertiaryContainerDark = Color(0xFF0E4932)
val RockOnTertiaryContainerDark = Color(0xFFC3F6DC)

// 暗色模式完整 M3 Surface 5 级容器层级：深灰底色 + 温和抬升卡片面 + 轻描边
val RockBgDark = Color(0xFF0E1218)
val RockSurfaceDark = Color(0xFF161B24)
val RockSurfaceVariantDark = Color(0xFF222A36)
val RockSurfaceContainerLowestDark = Color(0xFF0B0E14)
val RockSurfaceContainerLowDark = Color(0xFF141922)
val RockSurfaceContainerDark = Color(0xFF19202B)
val RockSurfaceContainerHighDark = Color(0xFF212936)
val RockSurfaceContainerHighestDark = Color(0xFF2A3342)
val RockOnSurfaceDark = Color(0xFFF2F5FA)
val RockOnSurfaceVariantDark = Color(0xFFAAB4C4)
val RockOutlineDark = Color(0xFF4A5568)
val RockOutlineVariantDark = Color(0xFF283140)
val RockErrorDark = Color(0xFFFF8A8A)
val RockOnErrorDark = Color(0xFF5A0A10)
val RockErrorContainerDark = Color(0xFF5C151B)
val RockOnErrorContainerDark = Color(0xFFFFDCDF)

val RockWarningLight = Color(0xFF9A5200)
val RockWarningDark = Color(0xFFFFB74D)

/**
 * 扩展语义色板与文件分类专属色，统一通过 CompositionLocal 注入。
 */
@Immutable
data class RockPanSemanticColors(
    val warning: Color,
    val warningContainer: Color,
    val onWarningContainer: Color,
    val success: Color,
    val successContainer: Color,
    val onSuccessContainer: Color,
    val info: Color,
    val infoContainer: Color,
    val onInfoContainer: Color,
    // 文件语义分类色（告别全部单色蓝）
    val folder: Color,
    val folderContainer: Color,
    val video: Color,
    val videoContainer: Color,
    val audio: Color,
    val audioContainer: Color,
    val image: Color,
    val imageContainer: Color,
    val document: Color,
    val documentContainer: Color,
    val archive: Color,
    val archiveContainer: Color,
    val code: Color,
    val codeContainer: Color,
    val other: Color,
    val otherContainer: Color,
    // 媒体预览与深色悬浮覆盖层令牌（视频占位底、通透操作栏、激活/加密强调色）
    val mediaPlaceholderBg: Color,
    val mediaPlaceholderGradientStart: Color,
    val mediaPlaceholderGradientEnd: Color,
    val mediaOverlayScrim: Color,
    val mediaAccentPrimary: Color,
    val mediaAccentWarm: Color
)

val LightSemanticColors = RockPanSemanticColors(
    warning = Color(0xFFB45309),
    warningContainer = Color(0xFFFEF3C7),
    onWarningContainer = Color(0xFF5C2803),
    success = Color(0xFF15803D),
    successContainer = Color(0xFFDCFCE7),
    onSuccessContainer = Color(0xFF0A3A1B),
    info = Color(0xFF0369A1),
    infoContainer = Color(0xFFE0F2FE),
    onInfoContainer = Color(0xFF07314D),
    folder = Color(0xFFD97706),
    folderContainer = Color(0xFFFEF3C7),
    video = Color(0xFF7C3AED),
    videoContainer = Color(0xFFEDE9FE),
    audio = Color(0xFFDB2777),
    audioContainer = Color(0xFFFCE7F3),
    image = Color(0xFF0D9488),
    imageContainer = Color(0xFFCCFBF1),
    document = Color(0xFF2563EB),
    documentContainer = Color(0xFFDBEAFE),
    archive = Color(0xFFEA580C),
    archiveContainer = Color(0xFFFFEDD5),
    code = Color(0xFF059669),
    codeContainer = Color(0xFFD1FAE5),
    other = Color(0xFF475569),
    otherContainer = Color(0xFFE2E8F0),
    mediaPlaceholderBg = Color(0xFF141923),
    mediaPlaceholderGradientStart = Color(0xFF1C2331),
    mediaPlaceholderGradientEnd = Color(0xFF0E131C),
    mediaOverlayScrim = Color(0xFF0F131B),
    mediaAccentPrimary = Color(0xFF7AB8FF),
    mediaAccentWarm = Color(0xFFFFD166)
)

val DarkSemanticColors = RockPanSemanticColors(
    warning = Color(0xFFFBBF24),
    warningContainer = Color(0xFF422C08),
    onWarningContainer = Color(0xFFFDE68A),
    success = Color(0xFF4ADE80),
    successContainer = Color(0xFF0D3B20),
    onSuccessContainer = Color(0xFFBBF7D0),
    info = Color(0xFF38BDF8),
    infoContainer = Color(0xFF0B354F),
    onInfoContainer = Color(0xFFBAE6FD),
    folder = Color(0xFFF59E0B),
    folderContainer = Color(0xFF3D2B0D),
    video = Color(0xFFA78BFA),
    videoContainer = Color(0xFF2E224A),
    audio = Color(0xFFF472B6),
    audioContainer = Color(0xFF471C34),
    image = Color(0xFF2DD4BF),
    imageContainer = Color(0xFF103B38),
    document = Color(0xFF60A5FA),
    documentContainer = Color(0xFF162E4E),
    archive = Color(0xFFFB923C),
    archiveContainer = Color(0xFF442510),
    code = Color(0xFF34D399),
    codeContainer = Color(0xFF0F3A2B),
    other = Color(0xFF94A3B8),
    otherContainer = Color(0xFF252F3F),
    mediaPlaceholderBg = Color(0xFF141923),
    mediaPlaceholderGradientStart = Color(0xFF1C2331),
    mediaPlaceholderGradientEnd = Color(0xFF0E131C),
    mediaOverlayScrim = Color(0xFF0F131B),
    mediaAccentPrimary = Color(0xFF7AB8FF),
    mediaAccentWarm = Color(0xFFFFD166)
)
