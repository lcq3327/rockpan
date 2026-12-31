package io.rockpan.app.ui.theme

import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.outlined.InsertDriveFile
import androidx.compose.material.icons.outlined.Code
import androidx.compose.material.icons.outlined.Description
import androidx.compose.material.icons.outlined.Folder
import androidx.compose.material.icons.outlined.FolderZip
import androidx.compose.material.icons.outlined.Image
import androidx.compose.material.icons.outlined.MusicNote
import androidx.compose.material.icons.outlined.Videocam
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.vector.ImageVector

data class DriveBrandStyle(
    val color: Color,
    val badge: String
)

/**
 * 柔和统一的 13 个网盘与合并池徽章配色，对齐极简通透消费风。
 */
fun resolveDriveBrand(driver: String, isUnionPool: Boolean = false): DriveBrandStyle {
    if (isUnionPool) {
        return DriveBrandStyle(color = Color(0xFF635BFF), badge = "合")
    }
    return when (driver.trim()) {
        "BaiduNetdisk" -> DriveBrandStyle(color = Color(0xFF2563EB), badge = "百度")
        "Quark" -> DriveBrandStyle(color = Color(0xFF6D5CE7), badge = "夸克")
        "UC" -> DriveBrandStyle(color = Color(0xFFEA580C), badge = "UC")
        "AliyundriveOpen" -> DriveBrandStyle(color = Color(0xFF4F5BFF), badge = "阿里")
        "189CloudPC", "189Cloud" -> DriveBrandStyle(color = Color(0xFF0284C7), badge = "天翼")
        "139Yun" -> DriveBrandStyle(color = Color(0xFF16A34A), badge = "移动")
        "WoPan" -> DriveBrandStyle(color = Color(0xFFDC2626), badge = "联通")
        "Thunder", "ThunderX" -> DriveBrandStyle(color = Color(0xFF0369A1), badge = "迅雷")
        "GoogleDrive" -> DriveBrandStyle(color = Color(0xFF15803D), badge = "GD")
        "Onedrive", "OneDrive" -> DriveBrandStyle(color = Color(0xFF0277BD), badge = "OD")
        "PikPak" -> DriveBrandStyle(color = Color(0xFF0D9488), badge = "PP")
        "WebDav" -> DriveBrandStyle(color = Color(0xFF52657A), badge = "WD")
        "S3" -> DriveBrandStyle(color = Color(0xFFD97706), badge = "S3")
        else -> DriveBrandStyle(color = Color(0xFF005EC4), badge = "盘")
    }
}

val OtherQuotaSegmentColor = Color(0xFF94A3B8)

private val CODE_EXTENSIONS = setOf(
    "go", "kt", "kts", "java", "ts", "tsx", "js", "jsx", "mjs", "cjs",
    "py", "rs", "c", "h", "cpp", "hpp", "cs", "swift", "rb", "php",
    "json", "yaml", "yml", "toml", "xml", "sql", "sh", "bash", "zsh", "ps1", "ini", "conf", "vue", "css", "scss"
)

private fun isCodeFileName(fileName: String): Boolean {
    val ext = fileName.substringAfterLast('.', "").lowercase()
    return ext.isNotEmpty() && ext in CODE_EXTENSIONS
}

fun resolveCategoryIcon(category: String, isDir: Boolean, fileName: String = ""): ImageVector {
    if (isDir || category == "folder" || category == "drive") return Icons.Outlined.Folder
    if (category.equals("code", ignoreCase = true) || (fileName.isNotBlank() && isCodeFileName(fileName))) {
        return Icons.Outlined.Code
    }
    return when (category.lowercase()) {
        "video" -> Icons.Outlined.Videocam
        "audio" -> Icons.Outlined.MusicNote
        "image" -> Icons.Outlined.Image
        "doc", "docs", "document", "pdf", "text" -> Icons.Outlined.Description
        "archive" -> Icons.Outlined.FolderZip
        else -> Icons.AutoMirrored.Outlined.InsertDriveFile
    }
}

/**
 * 返回某文件/目录对应的语义前景图标色与柔光底色（Pair<tint, container>）。
 */
fun resolveCategoryColors(
    semantic: RockPanSemanticColors,
    category: String,
    isDir: Boolean,
    fileName: String = ""
): Pair<Color, Color> {
    if (isDir || category == "folder" || category == "drive") {
        return semantic.folder to semantic.folderContainer
    }
    if (category.equals("code", ignoreCase = true) || (fileName.isNotBlank() && isCodeFileName(fileName))) {
        return semantic.code to semantic.codeContainer
    }
    return when (category.lowercase()) {
        "video" -> semantic.video to semantic.videoContainer
        "audio" -> semantic.audio to semantic.audioContainer
        "image" -> semantic.image to semantic.imageContainer
        "doc", "docs", "document", "pdf", "text" -> semantic.document to semantic.documentContainer
        "archive" -> semantic.archive to semantic.archiveContainer
        else -> semantic.other to semantic.otherContainer
    }
}
