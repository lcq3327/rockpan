package io.rockpan.tv

import io.rockpan.app.data.model.DriveFileEntryDto
import io.rockpan.app.data.model.QuickAccessItemDto
import io.rockpan.app.ui.screens.preview.PreviewKind
import io.rockpan.app.ui.screens.preview.classifyPreviewKind

/**
 * TV 端免配置大屏原生扫码支持的 5 大主流网盘。
 */
data class TvQrDriveSpec(
    val driver: String,
    val title: String,
    val subtitle: String,
    val scanHint: String
)

val TV_NATIVE_QR_DRIVERS: List<TvQrDriveSpec> = listOf(
    TvQrDriveSpec(
        driver = "BaiduNetdisk",
        title = "百度网盘",
        subtitle = "免配置扫码直登",
        scanHint = "请使用手机「百度网盘 App」扫描二维码"
    ),
    TvQrDriveSpec(
        driver = "189CloudPC",
        title = "天翼云盘",
        subtitle = "电信官方扫码",
        scanHint = "请使用手机「天翼云盘 App」扫描二维码"
    ),
    TvQrDriveSpec(
        driver = "Quark",
        title = "夸克网盘",
        subtitle = "官方扫码直登",
        scanHint = "请使用手机「夸克 App」扫描二维码"
    ),
    TvQrDriveSpec(
        driver = "UC",
        title = "UC 网盘",
        subtitle = "官方扫码直登",
        scanHint = "请使用手机「UC 浏览器 App」扫描二维码"
    ),
    TvQrDriveSpec(
        driver = "WoPan",
        title = "联通云盘",
        subtitle = "联通官方扫码",
        scanHint = "请使用手机「联通云盘 App」扫描二维码"
    )
)

/**
 * TV 端目录过滤：
 * 1. 始终隐藏所有加密作用域条目（客厅公用电视隐私隔离）；
 * 2. videoOnly=true 时仅保留文件夹与视频文件；
 * 3. 文件夹优先、按名称忽略大小写升序排列。
 */
fun filterTvBrowserEntries(
    entries: List<DriveFileEntryDto>,
    videoOnly: Boolean
): List<DriveFileEntryDto> {
    return entries
        .asSequence()
        .filter { !it.inCryptScope }
        .filter { entry ->
            if (!videoOnly || entry.isDir) {
                true
            } else {
                classifyPreviewKind(entry.name, entry.category) == PreviewKind.VIDEO
            }
        }
        .sortedWith(
            compareByDescending<DriveFileEntryDto> { it.isDir }
                .thenBy { it.name.lowercase() }
        )
        .toList()
}

fun collectTvSiblingVideos(entries: List<DriveFileEntryDto>): List<DriveFileEntryDto> {
    return entries
        .asSequence()
        .filter { !it.isDir && !it.inCryptScope }
        .filter { classifyPreviewKind(it.name, it.category) == PreviewKind.VIDEO }
        .sortedBy { it.name.lowercase() }
        .toList()
}

fun filterTvFavoriteFolders(items: List<QuickAccessItemDto>): List<QuickAccessItemDto> {
    return items.filter { it.isDir && !it.inCryptScope }
}

fun isWholeDriveEncrypted(cryptEnabled: Boolean, scopePrefix: String): Boolean {
    if (!cryptEnabled) return false
    val clean = scopePrefix.trim()
    return clean.isEmpty() || clean == "/"
}

/**
 * 遥控器左右键快进/快退步长：短按 ±15s，长按平滑加速至 ±30s / ±60s。
 */
fun tvSeekDeltaMs(isForward: Boolean, repeatCount: Int): Long {
    val magnitude = when {
        repeatCount >= 10 -> 60_000L
        repeatCount >= 4 -> 30_000L
        else -> 15_000L
    }
    return if (isForward) magnitude else -magnitude
}

fun isValidPrivateLanIpv4(ip: String): Boolean {
    val parts = ip.trim().split(".")
    if (parts.size != 4) return false
    val nums = parts.map { it.toIntOrNull() ?: return false }
    if (nums.any { it !in 0..255 }) return false
    val (a, b) = nums[0] to nums[1]
    return a == 10 ||
        (a == 172 && b in 16..31) ||
        (a == 192 && b == 168)
}

fun friendlyTvDriverName(driver: String): String {
    return TV_NATIVE_QR_DRIVERS.firstOrNull { it.driver.equals(driver, ignoreCase = true) }?.title
        ?: when (driver) {
            "AliyundriveOpen", "Aliyundrive" -> "阿里云盘"
            "139Yun" -> "中国移动云盘"
            "Thunder", "ThunderExpert" -> "迅雷云盘"
            "GoogleDrive" -> "Google Drive"
            "Onedrive" -> "OneDrive"
            "PikPak" -> "PikPak"
            "S3" -> "S3 存储"
            "WebDAV" -> "WebDAV"
            else -> driver.ifBlank { "网盘" }
        }
}
