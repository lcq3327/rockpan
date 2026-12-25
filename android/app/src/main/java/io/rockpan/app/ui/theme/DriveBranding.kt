package io.rockpan.app.ui.theme

import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.outlined.Description
import androidx.compose.material.icons.outlined.Folder
import androidx.compose.material.icons.outlined.FolderZip
import androidx.compose.material.icons.outlined.Image
import androidx.compose.material.icons.automirrored.outlined.InsertDriveFile
import androidx.compose.material.icons.outlined.MusicNote
import androidx.compose.material.icons.outlined.Videocam
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.vector.ImageVector

data class DriveBrandStyle(
    val color: Color,
    val badge: String
)

fun resolveDriveBrand(driver: String, isUnionPool: Boolean = false): DriveBrandStyle {
    if (isUnionPool) {
        return DriveBrandStyle(color = Color(0xFF5B4FD9), badge = "合")
    }
    return when (driver.trim()) {
        "BaiduNetdisk" -> DriveBrandStyle(color = Color(0xFF0A66FF), badge = "百度")
        "Quark" -> DriveBrandStyle(color = Color(0xFF6B4EFF), badge = "夸克")
        "UC" -> DriveBrandStyle(color = Color(0xFFFF6B00), badge = "UC")
        "AliyundriveOpen" -> DriveBrandStyle(color = Color(0xFF4F5BFF), badge = "阿里")
        "189CloudPC", "189Cloud" -> DriveBrandStyle(color = Color(0xFF0085D0), badge = "天翼")
        "139Yun" -> DriveBrandStyle(color = Color(0xFF13A85A), badge = "移动")
        "WoPan" -> DriveBrandStyle(color = Color(0xFFE03E2D), badge = "联通")
        "Thunder", "ThunderX" -> DriveBrandStyle(color = Color(0xFF0078D4), badge = "迅雷")
        "GoogleDrive" -> DriveBrandStyle(color = Color(0xFF188038), badge = "GD")
        "Onedrive", "OneDrive" -> DriveBrandStyle(color = Color(0xFF0078D4), badge = "OD")
        "PikPak" -> DriveBrandStyle(color = Color(0xFF00A6A6), badge = "PP")
        "WebDav" -> DriveBrandStyle(color = Color(0xFF5C6B7A), badge = "WD")
        "S3" -> DriveBrandStyle(color = Color(0xFFD97706), badge = "S3")
        else -> DriveBrandStyle(color = Color(0xFF005EC4), badge = "盘")
    }
}

val OtherQuotaSegmentColor = Color(0xFF8B98AB)

fun resolveCategoryIcon(category: String, isDir: Boolean): ImageVector {
    if (isDir || category == "folder" || category == "drive") return Icons.Outlined.Folder
    return when (category.lowercase()) {
        "video" -> Icons.Outlined.Videocam
        "audio" -> Icons.Outlined.MusicNote
        "image" -> Icons.Outlined.Image
        "doc", "docs" -> Icons.Outlined.Description
        "archive" -> Icons.Outlined.FolderZip
        else -> Icons.AutoMirrored.Outlined.InsertDriveFile
    }
}
