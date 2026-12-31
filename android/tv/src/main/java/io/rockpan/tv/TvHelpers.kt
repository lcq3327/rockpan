package io.rockpan.tv

import io.rockpan.app.data.model.DriveEntityDto
import io.rockpan.app.data.model.DriveFileEntryDto
import io.rockpan.app.data.model.DriveSubtitleTrackDto
import io.rockpan.app.data.model.MediaContinueWatchingDto
import io.rockpan.app.data.model.MediaLibraryEpisodeDto
import io.rockpan.app.data.model.MediaLibraryItemDto
import io.rockpan.app.data.model.MediaLibrarySeasonDto
import io.rockpan.app.data.model.QuickAccessItemDto
import io.rockpan.app.data.model.RecentMediaProgressItemDto
import io.rockpan.app.ui.screens.preview.PreviewKind
import io.rockpan.app.ui.screens.preview.classifyPreviewKind
import io.rockpan.app.ui.screens.preview.formatMediaDuration
import kotlinx.serialization.Serializable
import kotlinx.serialization.encodeToString
import kotlinx.serialization.json.Json
import java.security.MessageDigest
import java.security.SecureRandom
import kotlin.math.abs

/**
 * TV 端免配置大屏原生扫码支持的 5 大主流网盘。
 */
data class TvQrDriveSpec(
    val driver: String,
    val title: String,
    val subtitle: String,
    val scanHint: String
)

data class TvParsedVideoTitle(
    val displayTitle: String,
    val episodeBadge: String?,
    val qualityTags: List<String>
)

data class TvLastWatchedLocation(
    val driveId: String,
    val dirPath: String,
    val dirName: String,
    val videoPath: String = "",
    val updatedAt: Long = 0L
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

private val EPISODE_SE_REGEX = Regex("""(?i)\b(S\d{1,2}E\d{1,3})\b""")
private val EPISODE_CN_REGEX = Regex("""(第\d{1,4}[集话期])""")
private val EPISODE_EP_REGEX = Regex("""(?i)(?:^|[._\s\-\[\(])(EP?\d{1,3})(?:$|[._\s\-\]\)])""")

private val QUALITY_MATCHERS: List<Pair<String, Regex>> = listOf(
    "4K" to Regex("""(?i)(?:^|[._\s\-\[\(])(4K|2160p)(?=$|[._\s\-\]\)])"""),
    "1080p" to Regex("""(?i)(?:^|[._\s\-\[\(])(1080p)(?=$|[._\s\-\]\)])"""),
    "720p" to Regex("""(?i)(?:^|[._\s\-\[\(])(720p)(?=$|[._\s\-\]\)])"""),
    "DV" to Regex("""(?i)(?:^|[._\s\-\[\(])(DV|DoVi)(?=$|[._\s\-\]\)])|杜比视界"""),
    "HDR" to Regex("""(?i)(?:^|[._\s\-\[\(])(HDR10\+?|HDR)(?=$|[._\s\-\]\)])"""),
    "HEVC" to Regex("""(?i)(?:^|[._\s\-\[\(])(HEVC|H\.?265|x265)(?=$|[._\s\-\]\)])"""),
    "60fps" to Regex("""(?i)(?:^|[._\s\-\[\(])(60fps)(?=$|[._\s\-\]\)])"""),
    "Atmos" to Regex("""(?i)(?:^|[._\s\-\[\(])(Atmos)(?=$|[._\s\-\]\)])|杜比全景声"""),
    "TrueHD" to Regex("""(?i)(?:^|[._\s\-\[\(])(TrueHD)(?=$|[._\s\-\]\)])"""),
    "DTS" to Regex("""(?i)(?:^|[._\s\-\[\(])(DTS[\-._ ]?HD|DTS[\-._ ]?X|DTS)(?=$|[._\s\-\]\)])""")
)

private val RELEASE_NOISE_REGEX = Regex(
    """(?i)(?:^|[._\s\-\[\(])(BluRay|Blu\-Ray|BDRip|REMUX|WEB\-?DL|WEBRip|HDTV|DDP5\.?1|DD5\.?1|AAC2\.?0|AAC|FLAC|10bit|8bit|H\.?264|x264|AVC)(?=$|[._\s\-\]\)])"""
)

private val FOLDER_POSTER_STEMS = setOf("poster", "folder", "cover", "fanart", "backdrop")
private val VIDEO_POSTER_SUFFIXES = listOf("-poster", "_poster", "-thumb", "_thumb", "-fanart")

/**
 * 忽略大小写的自然序比较（将连续数字段按数值比较，例如 第2集 < 第10集、S01E2 < S01E10）。
 */
fun naturalCompare(a: String, b: String): Int {
    var i = 0
    var j = 0
    val lenA = a.length
    val lenB = b.length
    while (i < lenA && j < lenB) {
        val ca = a[i]
        val cb = b[j]
        if (ca.isDigit() && cb.isDigit()) {
            val startA = i
            while (i < lenA && a[i].isDigit()) i++
            val startB = j
            while (j < lenB && b[j].isDigit()) j++

            val numA = a.substring(startA, i).trimStart('0')
            val numB = b.substring(startB, j).trimStart('0')
            if (numA.length != numB.length) {
                return numA.length.compareTo(numB.length)
            }
            val cmp = numA.compareTo(numB)
            if (cmp != 0) return cmp
        } else {
            val la = ca.lowercaseChar()
            val lb = cb.lowercaseChar()
            if (la != lb) return la.compareTo(lb)
            i++
            j++
        }
    }
    if (lenA != lenB) return lenA.compareTo(lenB)
    return a.compareTo(b, ignoreCase = true)
}

/**
 * 解析文件名提取可读片名、集数徽章与画质标签。
 */
fun parseTvVideoTitle(fileName: String): TvParsedVideoTitle {
    val leaf = fileName.trim().substringAfterLast('/').substringAfterLast('\\')
    val dotIdx = leaf.lastIndexOf('.')
    val stem = if (dotIdx > 0) leaf.substring(0, dotIdx) else leaf

    val normalizedForMatch = stem.replace('_', '.')
    val episodeBadge = EPISODE_SE_REGEX.find(normalizedForMatch)?.groupValues?.getOrNull(1)?.uppercase()
        ?: EPISODE_CN_REGEX.find(stem)?.groupValues?.getOrNull(1)
        ?: EPISODE_EP_REGEX.find(normalizedForMatch)?.groupValues?.getOrNull(1)?.uppercase()

    val tags = mutableListOf<String>()
    var cleaned = stem.replace('.', ' ').replace('_', ' ')
    for ((label, regex) in QUALITY_MATCHERS) {
        val match = regex.find(normalizedForMatch)
        if (match != null) {
            if (tags.size < 3 && label !in tags) {
                tags += label
            }
            cleaned = regex.replace(cleaned, " ")
        }
    }
    // 清理发行组/编码杂项、空括号和多余连接符
    cleaned = RELEASE_NOISE_REGEX.replace(cleaned, " ")
    cleaned = cleaned
        .replace(Regex("""\[\s*\]|\(\s*\)"""), " ")
        .replace(Regex("""\s+"""), " ")
        .trim(' ', '-', '_', '.', '·')

    return TvParsedVideoTitle(
        displayTitle = cleaned.ifBlank { stem.ifBlank { leaf } },
        episodeBadge = episodeBadge,
        qualityTags = tags
    )
}

private fun fileStemLower(name: String): String {
    val leaf = name.trim().substringAfterLast('/')
    val dotIdx = leaf.lastIndexOf('.')
    val stem = if (dotIdx > 0) leaf.substring(0, dotIdx) else leaf
    return stem.trim().lowercase()
}

private fun isNonCryptImage(entry: DriveFileEntryDto): Boolean {
    return !entry.isDir &&
        !entry.inCryptScope &&
        classifyPreviewKind(entry.name, entry.category) == PreviewKind.IMAGE
}

/**
 * 为目录匹配公共封面图（优先 poster/folder/cover/fanart/backdrop，其次唯一非加密图片）。
 */
fun findTvDirectoryPoster(entries: List<DriveFileEntryDto>): DriveFileEntryDto? {
    val images = entries.filter(::isNonCryptImage)
    if (images.isEmpty()) return null
    val byFolderName = images.firstOrNull { fileStemLower(it.name) in FOLDER_POSTER_STEMS }
    if (byFolderName != null) return byFolderName
    return if (images.size == 1) images.first() else null
}

/**
 * 按优先级为视频匹配同目录非加密海报：
 * 1. 同名图片或 <stem>-poster/_poster/-thumb/_thumb/-fanart；
 * 2. 目录级封面 poster/folder/cover/fanart/backdrop；
 * 3. 目录内唯一非加密图片。
 */
fun findTvPosterForVideo(
    video: DriveFileEntryDto,
    siblingEntries: List<DriveFileEntryDto>
): DriveFileEntryDto? {
    if (video.inCryptScope) return null
    val images = siblingEntries.filter(::isNonCryptImage)
    if (images.isEmpty()) return null
    val vStem = fileStemLower(video.name)
    if (vStem.isNotEmpty()) {
        val exact = images.firstOrNull { fileStemLower(it.name) == vStem }
        if (exact != null) return exact
        val candidates = VIDEO_POSTER_SUFFIXES.map { "$vStem$it" }.toSet()
        val suffixed = images.firstOrNull { fileStemLower(it.name) in candidates }
        if (suffixed != null) return suffixed
    }
    return findTvDirectoryPoster(siblingEntries)
}

/**
 * 生成适合客厅卡片展示的剩余时长/观看进度文案。
 */
fun formatTvRemainingText(positionSec: Double, durationSec: Double): String {
    val safePos = if (positionSec.isNaN() || positionSec.isInfinite() || positionSec < 0.0) 0.0 else positionSec
    if (durationSec.isNaN() || durationSec.isInfinite() || durationSec <= 0.0) {
        return "看到 ${formatMediaDuration((safePos * 1000.0).toLong())}"
    }
    val remaining = (durationSec - safePos).coerceAtLeast(0.0)
    if (remaining < 60.0 || safePos / durationSec >= 0.96) {
        return "即将看完"
    }
    val totalMin = (remaining / 60.0).toInt().coerceAtLeast(1)
    return if (totalMin >= 60) {
        val hours = totalMin / 60
        val mins = totalMin % 60
        if (mins == 0) "剩余 ${hours} 小时" else "剩余 ${hours} 小时 ${mins} 分"
    } else {
        "剩余 ${totalMin} 分钟"
    }
}

/**
 * TV 端目录过滤：
 * 1. 始终隐藏所有加密作用域条目（客厅公用电视隐私隔离）；
 * 2. videoOnly=true 时仅保留文件夹与视频文件；
 * 3. 文件夹优先、按自然序升序排列。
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
        .sortedWith { a, b ->
            when {
                a.isDir != b.isDir -> if (a.isDir) -1 else 1
                else -> naturalCompare(a.name, b.name)
            }
        }
        .toList()
}

fun collectTvSiblingVideos(entries: List<DriveFileEntryDto>): List<DriveFileEntryDto> {
    return entries
        .asSequence()
        .filter { !it.isDir && !it.inCryptScope }
        .filter { classifyPreviewKind(it.name, it.category) == PreviewKind.VIDEO }
        .sortedWith { a, b -> naturalCompare(a.name, b.name) }
        .toList()
}

fun filterTvFavoriteFolders(items: List<QuickAccessItemDto>): List<QuickAccessItemDto> {
    return items.filter { it.isDir && !it.inCryptScope }
}

fun moveFavoriteFolder(
    items: List<QuickAccessItemDto>,
    fromIndex: Int,
    toIndex: Int
): List<QuickAccessItemDto> {
    if (fromIndex !in items.indices || toIndex !in items.indices || fromIndex == toIndex) {
        return items
    }
    val mutable = items.toMutableList()
    val item = mutable.removeAt(fromIndex)
    mutable.add(toIndex, item)
    return mutable
}

fun pinFavoriteFolderToTop(
    items: List<QuickAccessItemDto>,
    index: Int
): List<QuickAccessItemDto> = moveFavoriteFolder(items, index, 0)

fun sortFavoriteFoldersByName(items: List<QuickAccessItemDto>): List<QuickAccessItemDto> {
    return items.sortedWith { a, b ->
        naturalCompare(a.name.ifBlank { a.path }, b.name.ifBlank { b.path })
    }
}

fun sortFavoriteFoldersByDrive(items: List<QuickAccessItemDto>): List<QuickAccessItemDto> {
    return items.sortedWith { a, b ->
        val dCmp = naturalCompare(
            a.driveName.ifBlank { a.driveTitle },
            b.driveName.ifBlank { b.driveTitle }
        )
        if (dCmp != 0) dCmp else naturalCompare(a.name.ifBlank { a.path }, b.name.ifBlank { b.path })
    }
}

fun resolveAutoResumeTarget(
    autoOpenEnabled: Boolean,
    lastLocation: TvLastWatchedLocation?,
    visibleDrives: List<DriveEntityDto>
): TvLastWatchedLocation? {
    if (!autoOpenEnabled || lastLocation == null) return null
    val path = lastLocation.dirPath.trim()
    if (!path.startsWith("/") || path.split('/').any { it == ".." }) return null
    val driveExists = visibleDrives.any {
        it.id == lastLocation.driveId &&
            !it.isTempShare &&
            !isWholeDriveEncrypted(it.crypt.enabled, it.crypt.scopePrefix)
    }
    return if (driveExists) lastLocation.copy(dirPath = path) else null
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

// ---------- TV-04：字幕外观与时间轴偏移 ----------

enum class TvSubtitleSizePreset(val key: String, val label: String, val fraction: Float) {
    SMALL("small", "小", 0.050f),
    MEDIUM("medium", "中", 0.065f),
    LARGE("large", "大", 0.080f),
    XLARGE("xlarge", "特大", 0.095f);

    fun next(): TvSubtitleSizePreset = entries[(ordinal + 1) % entries.size]

    companion object {
        fun fromKey(key: String?): TvSubtitleSizePreset =
            entries.firstOrNull { it.key.equals(key?.trim(), ignoreCase = true) } ?: MEDIUM
    }
}

enum class TvSubtitleEdgePreset(val key: String, val label: String) {
    OUTLINE("outline", "黑色描边"),
    DROP_SHADOW("shadow", "柔和阴影"),
    NONE("none", "无描边");

    fun next(): TvSubtitleEdgePreset = entries[(ordinal + 1) % entries.size]

    companion object {
        fun fromKey(key: String?): TvSubtitleEdgePreset =
            entries.firstOrNull { it.key.equals(key?.trim(), ignoreCase = true) } ?: OUTLINE
    }
}

enum class TvSubtitleColorPreset(val key: String, val label: String, val argb: Int) {
    WHITE("white", "纯白", 0xFFFFFFFF.toInt()),
    YELLOW("yellow", "影院黄", 0xFFFFE066.toInt()),
    CYAN("cyan", "青白", 0xFFB2F5EA.toInt());

    fun next(): TvSubtitleColorPreset = entries[(ordinal + 1) % entries.size]

    companion object {
        fun fromKey(key: String?): TvSubtitleColorPreset =
            entries.firstOrNull { it.key.equals(key?.trim(), ignoreCase = true) } ?: WHITE
    }
}

enum class TvSubtitleBgPreset(val key: String, val label: String, val argb: Int) {
    TRANSPARENT("transparent", "透明", 0x00000000),
    SEMI("semi", "半黑底", 0x88000000.toInt()),
    SOLID("solid", "深黑底", 0xCC000000.toInt());

    fun next(): TvSubtitleBgPreset = entries[(ordinal + 1) % entries.size]

    companion object {
        fun fromKey(key: String?): TvSubtitleBgPreset =
            entries.firstOrNull { it.key.equals(key?.trim(), ignoreCase = true) } ?: TRANSPARENT
    }
}

data class TvSubtitleStyleConfig(
    val size: TvSubtitleSizePreset = TvSubtitleSizePreset.MEDIUM,
    val edge: TvSubtitleEdgePreset = TvSubtitleEdgePreset.OUTLINE,
    val color: TvSubtitleColorPreset = TvSubtitleColorPreset.WHITE,
    val background: TvSubtitleBgPreset = TvSubtitleBgPreset.TRANSPARENT
)

const val TV_SUBTITLE_OFFSET_LIMIT_MS = 60_000

fun clampSubtitleOffsetMs(offsetMs: Int): Int =
    offsetMs.coerceIn(-TV_SUBTITLE_OFFSET_LIMIT_MS, TV_SUBTITLE_OFFSET_LIMIT_MS)

fun formatSubtitleOffsetLabel(offsetMs: Int): String {
    val clamped = clampSubtitleOffsetMs(offsetMs)
    if (clamped == 0) return "0.0s"
    val sign = if (clamped > 0) "+" else "-"
    val absMs = abs(clamped)
    val sec = absMs / 1000
    val tenths = (absMs % 1000) / 100
    return "$sign$sec.${tenths}s"
}

// ---------- TV-04：搜索历史 ----------

private val tvHistoryJson = Json { ignoreUnknownKeys = true }

fun recordTvSearchHistory(
    existing: List<String>,
    query: String,
    maxItems: Int = 12
): List<String> {
    val clean = query.trim()
    if (clean.isEmpty() || clean.length > 80 || maxItems <= 0) return existing
    val deduped = existing
        .map { it.trim() }
        .filter { it.isNotEmpty() && !it.equals(clean, ignoreCase = true) }
    return (listOf(clean) + deduped).take(maxItems)
}

fun removeTvSearchHistoryItem(existing: List<String>, target: String): List<String> {
    val clean = target.trim()
    return existing.filterNot { it.equals(clean, ignoreCase = true) }
}

fun encodeTvSearchHistory(items: List<String>): String =
    tvHistoryJson.encodeToString(items.take(12))

fun decodeTvSearchHistory(raw: String): List<String> {
    val trimmed = raw.trim()
    if (trimmed.isEmpty()) return emptyList()
    return runCatching {
        tvHistoryJson.decodeFromString<List<String>>(trimmed)
            .map { it.trim() }
            .filter { it.isNotEmpty() && it.length <= 80 }
            .distinctBy { it.lowercase() }
            .take(12)
    }.getOrDefault(emptyList())
}

// ---------- TV-04：客厅数字 PIN 锁（随机盐 + 1000 轮 SHA-256，零明文存储） ----------

fun isValidTvPinFormat(pin: String): Boolean =
    pin.length in 4..6 && pin.all { it in '0'..'9' }

private fun bytesToLowerHex(bytes: ByteArray): String {
    val chars = CharArray(bytes.size * 2)
    val hex = "0123456789abcdef"
    for (i in bytes.indices) {
        val v = bytes[i].toInt() and 0xFF
        chars[i * 2] = hex[v ushr 4]
        chars[i * 2 + 1] = hex[v and 0x0F]
    }
    return String(chars)
}

fun generateTvPinSaltHex(): String {
    val buf = ByteArray(16)
    SecureRandom().nextBytes(buf)
    return bytesToLowerHex(buf)
}

fun hashTvPin(pin: String, saltHex: String): String {
    val md = MessageDigest.getInstance("SHA-256")
    var digest = md.digest("rockpan-tv-pin:$saltHex:$pin".toByteArray(Charsets.UTF_8))
    repeat(999) {
        md.reset()
        digest = md.digest(digest)
    }
    return bytesToLowerHex(digest)
}

fun verifyTvPin(pin: String, saltHex: String, expectedHash: String): Boolean {
    if (!isValidTvPinFormat(pin) || saltHex.isBlank() || expectedHash.length != 64) {
        return false
    }
    val actual = hashTvPin(pin, saltHex).toByteArray(Charsets.US_ASCII)
    val expected = expectedHash.lowercase().toByteArray(Charsets.US_ASCII)
    return MessageDigest.isEqual(actual, expected)
}

// ---------- TV-04：更新提醒与 ABI 匹配下载 ----------

data class TvUpdateDownloadChoice(
    val url: String,
    val abiLabel: String,
    val isDirectApk: Boolean
)

fun selectTvApkDownloadChoice(
    supportedAbis: List<String>,
    arm64Url: String,
    armeabiUrl: String,
    releaseUrl: String
): TvUpdateDownloadChoice {
    val cleanArm64 = arm64Url.trim()
    val cleanArmeabi = armeabiUrl.trim()
    val cleanRelease = releaseUrl.trim()

    for (rawAbi in supportedAbis) {
        val abi = rawAbi.trim().lowercase()
        if (abi == "arm64-v8a" && cleanArm64.isNotEmpty()) {
            return TvUpdateDownloadChoice(cleanArm64, "arm64-v8a（64位）", true)
        }
        if (abi == "armeabi-v7a" && cleanArmeabi.isNotEmpty()) {
            return TvUpdateDownloadChoice(cleanArmeabi, "armeabi-v7a（32位）", true)
        }
    }
    return when {
        cleanArm64.isNotEmpty() -> TvUpdateDownloadChoice(cleanArm64, "arm64-v8a（64位）", true)
        cleanArmeabi.isNotEmpty() -> TvUpdateDownloadChoice(cleanArmeabi, "armeabi-v7a（32位）", true)
        else -> TvUpdateDownloadChoice(cleanRelease, "官方发布页", false)
    }
}

fun shouldShowTvUpdateNotice(
    hasUpdate: Boolean,
    latestVersion: String,
    dismissedVersion: String
): Boolean {
    val latest = latestVersion.trim()
    if (!hasUpdate || latest.isEmpty()) return false
    return !latest.equals(dismissedVersion.trim(), ignoreCase = true)
}

/**
 * 将 6 位数字配对口令格式化为适合大屏阅读的两组数字（例如 "482917" -> "482 917"）。
 */
fun formatTvSyncPin(pin: String): String {
    val digits = pin.filter { it.isDigit() }
    return if (digits.length == 6) {
        "${digits.substring(0, 3)} ${digits.substring(3, 6)}"
    } else {
        digits.ifBlank { pin }
    }
}

/**
 * 格式化配对会话剩余秒数为 mm:ss。
 */
fun formatTvSyncCountdown(remainingSec: Long): String {
    val safe = remainingSec.coerceAtLeast(0L)
    val min = safe / 60L
    val sec = safe % 60L
    return "$min:${sec.toString().padStart(2, '0')}"
}

// ---------- TV-05：客厅影视库（海报墙 / 季集分组 / 本地 NFO / 跨盘续播） ----------

data class TvSeriesPrimaryAction(
    val label: String,
    val seasonIndex: Int,
    val episodeIndex: Int
)

data class TvSeasonPlaybackBundle(
    val driveId: String,
    val videos: List<DriveFileEntryDto>,
    val initialIndex: Int,
    val posterByPath: Map<String, String>
)

private fun formatSeasonEpTag(season: Int, episode: Int): String {
    val s = season.coerceAtLeast(0).toString().padStart(2, '0')
    val e = episode.coerceAtLeast(0).toString().padStart(2, '0')
    return "S${s}E${e}"
}

fun formatTvRatingBadge(rating: Double): String {
    if (rating.isNaN() || rating <= 0.0) return ""
    val rounded = kotlin.math.round(rating * 10.0) / 10.0
    return "★ $rounded"
}

fun buildTvSeasonLabel(seasonNumber: Int): String =
    if (seasonNumber == 0) "特别篇" else "第 $seasonNumber 季"

fun formatTvLibraryScanTime(scannedAtUnix: Long, nowUnix: Long): String {
    if (scannedAtUnix <= 0L) return "尚未扫描"
    val diff = (nowUnix - scannedAtUnix).coerceAtLeast(0L)
    return when {
        diff < 60L -> "刚刚扫描"
        diff < 3600L -> "${diff / 60L} 分钟前扫描"
        diff < 86_400L -> "${diff / 3600L} 小时前扫描"
        else -> "${diff / 86_400L} 天前扫描"
    }
}

/**
 * 计算剧集详情页主播放按钮：优先在看断点 -> 下一集未看 -> 第 1 集。
 */
fun resolveTvSeriesPrimaryAction(item: MediaLibraryItemDto): TvSeriesPrimaryAction? {
    if (item.seasons.isEmpty()) return null
    data class EpRef(val si: Int, val ei: Int, val season: Int, val episode: Int, val pos: Double, val completed: Boolean, val updatedAt: Long)
    val flat = buildList {
        item.seasons.forEachIndexed { si, sc ->
            sc.episodes.forEachIndexed { ei, ep ->
                add(EpRef(si, ei, ep.season, ep.episode, ep.positionSec, ep.completed, ep.updatedAt))
            }
        }
    }
    if (flat.isEmpty()) return null

    val inProgress = flat
        .filter { it.pos >= 3.0 && !it.completed }
        .maxByOrNull { it.updatedAt }
    if (inProgress != null) {
        return TvSeriesPrimaryAction(
            label = "继续观看 ${formatSeasonEpTag(inProgress.season, inProgress.episode)}",
            seasonIndex = inProgress.si,
            episodeIndex = inProgress.ei
        )
    }

    val latestCompletedIdx = flat.indices
        .filter { flat[it].completed }
        .maxWithOrNull(compareBy<Int>({ flat[it].updatedAt }, { flat[it].season }, { flat[it].episode }))
    if (latestCompletedIdx != null) {
        val next = flat.drop(latestCompletedIdx + 1).firstOrNull { !it.completed }
        if (next != null) {
            return TvSeriesPrimaryAction(
                label = "播放下一集 ${formatSeasonEpTag(next.season, next.episode)}",
                seasonIndex = next.si,
                episodeIndex = next.ei
            )
        }
    }

    val first = flat.first()
    return TvSeriesPrimaryAction(
        label = "从 ${formatSeasonEpTag(first.season, first.episode)} 播放",
        seasonIndex = first.si,
        episodeIndex = first.ei
    )
}

/**
 * 组装单季播放队列（保持单网盘播放队列契约：跨盘剧集自动取当前点击剧集所属网盘的同季剧集）。
 */
fun collectTvSeasonPlaybackPayload(
    item: MediaLibraryItemDto,
    seasonIndex: Int,
    episodeIndex: Int
): TvSeasonPlaybackBundle? {
    val season = item.seasons.getOrNull(seasonIndex) ?: return null
    val clicked = season.episodes.getOrNull(episodeIndex) ?: return null
    val targetDriveId = clicked.driveId
    val sameDriveEps = season.episodes.filter { it.driveId == targetDriveId }
    if (sameDriveEps.isEmpty()) return null
    val initialIdx = sameDriveEps.indexOfFirst { it.path == clicked.path }.coerceAtLeast(0)
    val videos = sameDriveEps.map { ep ->
        DriveFileEntryDto(
            name = ep.fileName.ifBlank { ep.title },
            path = ep.path,
            isDir = false,
            size = ep.size,
            category = "video"
        )
    }
    val singleDrive = isSingleDriveLibraryItem(item)
    val posters = buildMap {
        sameDriveEps.forEach { ep ->
            val p = when {
                ep.posterPath.isNotBlank() &&
                    (ep.posterDriveId == targetDriveId || (ep.posterDriveId.isBlank() && singleDrive)) -> ep.posterPath
                season.posterPath.isNotBlank() &&
                    (season.posterDriveId == targetDriveId || (season.posterDriveId.isBlank() && singleDrive)) -> season.posterPath
                item.posterPath.isNotBlank() &&
                    (item.posterDriveId == targetDriveId || (item.posterDriveId.isBlank() && item.driveId == targetDriveId && singleDrive)) -> item.posterPath
                else -> ""
            }
            if (p.isNotBlank()) put(ep.path, p)
        }
    }
    return TvSeasonPlaybackBundle(
        driveId = targetDriveId,
        videos = videos,
        initialIndex = initialIdx,
        posterByPath = posters
    )
}

// ---------- TV-06：字幕/音轨记忆与播放错误自动重连 ----------

enum class TvPreferredAudioLang(val key: String, val label: String) {
    AUTO("auto", "跟随片源"),
    ZH("zh", "中文 / 国语"),
    JA("ja", "日语"),
    EN("en", "英语"),
    KO("ko", "韩语");

    fun next(): TvPreferredAudioLang = entries[(ordinal + 1) % entries.size]

    companion object {
        fun fromKey(key: String?): TvPreferredAudioLang =
            entries.firstOrNull { it.key.equals(key?.trim(), ignoreCase = true) } ?: AUTO
    }
}

enum class TvPreferredSubtitleLang(val key: String, val label: String) {
    ZH("zh", "中文优先"),
    EN("en", "英文"),
    AUTO("auto", "跟随片源"),
    OFF("off", "默认关闭");

    fun next(): TvPreferredSubtitleLang = entries[(ordinal + 1) % entries.size]

    companion object {
        fun fromKey(key: String?): TvPreferredSubtitleLang =
            entries.firstOrNull { it.key.equals(key?.trim(), ignoreCase = true) } ?: ZH
    }
}

@Serializable
data class TvTrackMemoryEntry(
    val audioLang: String = "",
    val audioLabel: String = "",
    val subtitleMode: String = "", // "" | "off" | "external" | "embedded"
    val subtitleLang: String = "",
    val subtitleLabel: String = "",
    val subtitleOffsetMs: Int = 0,
    val updatedAt: Long = 0L
)

data class TvTrackCandidate(
    val index: Int,
    val lang: String,
    val label: String
)

fun encodeTvTrackMemoryMap(items: Map<String, TvTrackMemoryEntry>): String =
    tvHistoryJson.encodeToString(items)

fun decodeTvTrackMemoryMap(raw: String): Map<String, TvTrackMemoryEntry> {
    val trimmed = raw.trim()
    if (trimmed.isEmpty()) return emptyMap()
    return runCatching {
        tvHistoryJson.decodeFromString<Map<String, TvTrackMemoryEntry>>(trimmed)
    }.getOrDefault(emptyMap())
}

fun upsertTvTrackMemory(
    existing: Map<String, TvTrackMemoryEntry>,
    key: String,
    entry: TvTrackMemoryEntry,
    maxEntries: Int = 64
): Map<String, TvTrackMemoryEntry> {
    val cleanKey = key.trim()
    if (cleanKey.isEmpty() || maxEntries <= 0) return existing
    val clamped = entry.copy(subtitleOffsetMs = clampSubtitleOffsetMs(entry.subtitleOffsetMs))
    val mutable = existing.toMutableMap()
    mutable[cleanKey] = clamped
    if (mutable.size <= maxEntries) return mutable
    return mutable.entries
        .sortedByDescending { it.value.updatedAt }
        .take(maxEntries)
        .associate { it.key to it.value }
}

private val ZH_LABEL_HINTS = listOf("中文", "简", "繁", "国语", "粤语", "普通话", "chinese", "mandarin", "cantonese")
private val JA_LABEL_HINTS = listOf("日语", "日文", "japanese")
private val EN_LABEL_HINTS = listOf("英语", "英文", "english")
private val KO_LABEL_HINTS = listOf("韩语", "韩文", "korean")

fun normalizeTvTrackLang(rawLang: String, label: String = ""): String {
    val cleanLang = rawLang.trim().lowercase().replace('_', '-')
    val primary = cleanLang.substringBefore('-')
    when (cleanLang) {
        "zh-cn", "zh-hans", "zh-tw", "zh-hant", "zh-hk", "zh-sg" -> return "zh"
    }
    when (primary) {
        "zh", "zho", "chi", "chs", "cht", "cmn", "yue" -> return "zh"
        "ja", "jpn" -> return "ja"
        "en", "eng" -> return "en"
        "ko", "kor" -> return "ko"
    }
    val cleanLabel = label.trim().lowercase()
    if (cleanLabel.isNotEmpty()) {
        if (ZH_LABEL_HINTS.any { cleanLabel.contains(it) }) return "zh"
        if (JA_LABEL_HINTS.any { cleanLabel.contains(it) }) return "ja"
        if (EN_LABEL_HINTS.any { cleanLabel.contains(it) }) return "en"
        if (KO_LABEL_HINTS.any { cleanLabel.contains(it) }) return "ko"
    }
    return primary
}

fun matchTvAudioTrackIndex(
    tracks: List<TvTrackCandidate>,
    dirMem: TvTrackMemoryEntry?,
    globalAudioLang: String
): Int {
    if (tracks.isEmpty()) return -1
    val memLabel = dirMem?.audioLabel?.trim().orEmpty()
    if (memLabel.isNotEmpty()) {
        tracks.firstOrNull { it.label.trim().equals(memLabel, ignoreCase = true) }?.let { return it.index }
    }
    val memLang = normalizeTvTrackLang(dirMem?.audioLang.orEmpty())
    if (memLang.isNotEmpty() && memLang != "auto") {
        tracks.firstOrNull { normalizeTvTrackLang(it.lang, it.label) == memLang }?.let { return it.index }
    }
    val globalLang = normalizeTvTrackLang(globalAudioLang)
    if (globalLang.isNotEmpty() && globalLang != "auto") {
        tracks.firstOrNull { normalizeTvTrackLang(it.lang, it.label) == globalLang }?.let { return it.index }
    }
    return -1
}

fun matchTvExternalSubtitle(
    subs: List<DriveSubtitleTrackDto>,
    dirMem: TvTrackMemoryEntry?,
    globalSubLang: String
): DriveSubtitleTrackDto? {
    if (subs.isEmpty()) return null
    val memMode = dirMem?.subtitleMode?.trim()?.lowercase().orEmpty()
    if (memMode == "off" || memMode == "embedded") return null
    if (dirMem == null && globalSubLang.trim().equals("off", ignoreCase = true)) return null

    if (memMode == "external") {
        val memLabel = dirMem?.subtitleLabel?.trim().orEmpty()
        if (memLabel.isNotEmpty()) {
            subs.firstOrNull {
                it.label.trim().equals(memLabel, ignoreCase = true) ||
                    it.name.trim().equals(memLabel, ignoreCase = true)
            }?.let { return it }
        }
    }
    val memLang = normalizeTvTrackLang(dirMem?.subtitleLang.orEmpty())
    if (memLang.isNotEmpty() && memLang != "auto" && memLang != "off") {
        subs.firstOrNull {
            normalizeTvTrackLang(it.lang, it.label.ifBlank { it.name }) == memLang
        }?.let { return it }
    }
    val globalLang = normalizeTvTrackLang(globalSubLang)
    if (globalLang.isNotEmpty() && globalLang != "auto" && globalLang != "off") {
        subs.firstOrNull {
            normalizeTvTrackLang(it.lang, it.label.ifBlank { it.name }) == globalLang
        }?.let { return it }
    }
    return null
}

/**
 * 匹配内封字幕索引：返回 >=0 为目标轨道索引，-2 表示显式关闭字幕，-1 表示保持播放器默认。
 */
fun matchTvEmbeddedSubtitleIndex(
    tracks: List<TvTrackCandidate>,
    dirMem: TvTrackMemoryEntry?,
    globalSubLang: String
): Int {
    val memMode = dirMem?.subtitleMode?.trim()?.lowercase().orEmpty()
    if (memMode == "off") return -2
    if (dirMem == null && globalSubLang.trim().equals("off", ignoreCase = true)) return -2
    if (tracks.isEmpty()) return -1

    val memLabel = dirMem?.subtitleLabel?.trim().orEmpty()
    if (memLabel.isNotEmpty()) {
        tracks.firstOrNull { it.label.trim().equals(memLabel, ignoreCase = true) }?.let { return it.index }
    }
    val memLang = normalizeTvTrackLang(dirMem?.subtitleLang.orEmpty())
    if (memLang.isNotEmpty() && memLang != "auto" && memLang != "off") {
        tracks.firstOrNull { normalizeTvTrackLang(it.lang, it.label) == memLang }?.let { return it.index }
    }
    val globalLang = normalizeTvTrackLang(globalSubLang)
    if (globalLang.isNotEmpty() && globalLang != "auto" && globalLang != "off") {
        tracks.firstOrNull { normalizeTvTrackLang(it.lang, it.label) == globalLang }?.let { return it.index }
    }
    return -1
}

enum class TvPlaybackErrorKind {
    NETWORK_OR_LINK,
    DECODER,
    AUTH_EXPIRED,
    GENERIC
}

data class TvPlaybackErrorPlan(
    val kind: TvPlaybackErrorKind,
    val title: String,
    val hint: String,
    val autoReconnectMax: Int,
    val preferExternalPlayer: Boolean
)

fun classifyTvPlaybackError(errorCode: Int, message: String?): TvPlaybackErrorPlan {
    val low = message.orEmpty().trim().lowercase()
    val isAuth = listOf("401", "need_relogin", "token_expired", "unauthorized", "授权已失效", "重新登录")
        .any { low.contains(it) }
    if (isAuth) {
        return TvPlaybackErrorPlan(
            kind = TvPlaybackErrorKind.AUTH_EXPIRED,
            title = "网盘登录授权已失效",
            hint = "请返回「网盘 / 添加网盘」重新扫码或手机一键同步以续期",
            autoReconnectMax = 0,
            preferExternalPlayer = false
        )
    }

    val isDecoder = errorCode in 3000..5999 ||
        listOf("decoder", "mediacodec", "unsupported", "format", "extractor", "unrecognizedinputformat")
            .any { low.contains(it) }
    if (isDecoder) {
        return TvPlaybackErrorPlan(
            kind = TvPlaybackErrorKind.DECODER,
            title = "当前电视解码器不支持该视频编码",
            hint = "建议尝试切换云端转码画质，或一键调用外部播放器（Kodi / Nova / VLC）",
            autoReconnectMax = 0,
            preferExternalPlayer = true
        )
    }

    val isNetwork = errorCode in 2000..2999 ||
        listOf("403", "404", "410", "502", "503", "timeout", "reset", "eof", "network", "connect", "socket", "http")
            .any { low.contains(it) }
    if (isNetwork) {
        return TvPlaybackErrorPlan(
            kind = TvPlaybackErrorKind.NETWORK_OR_LINK,
            title = "网络连接波动或直链已过期",
            hint = "可点击「自愈重连」重置网络通道并重新签发直链，或切换清晰度继续观看",
            autoReconnectMax = 3,
            preferExternalPlayer = false
        )
    }

    return TvPlaybackErrorPlan(
        kind = TvPlaybackErrorKind.GENERIC,
        title = "视频播放意外中断",
        hint = "可尝试「自愈重连」刷新流地址，或使用外部播放器打开",
        autoReconnectMax = 2,
        preferExternalPlayer = false
    )
}

fun tvReconnectBackoffMs(attempt: Int): Long = when {
    attempt <= 1 -> 1_500L
    attempt == 2 -> 3_000L
    else -> 5_000L
}

fun tvReconnectStageLabel(attempt: Int): String = when {
    attempt <= 1 -> "恢复断点连接中…"
    attempt == 2 -> "重新签发网盘直链中…"
    else -> "重置网络通道并自愈中…"
}

// ---------- Phase 3：4 Tab 融合导航、空库态、Hero 元数据与双层播放器 OSD ----------

/** 合并「首页」与「影视库」后的 4 项悬浮顶部胶囊导航顺序。 */
val TV_TOP_NAV_KEYS: List<String> = listOf("library", "drives", "search", "settings")

/** 影视库 Hero 焦点停留防抖时长（ms），避免长按方向键频繁发起 1280px 剧照请求。 */
const val TV_HERO_FOCUS_DEBOUNCE_MS: Long = 150L

enum class TvLibraryEmptyState {
    NO_DRIVES,
    NO_SOURCES,
    READY
}

fun resolveTvLibraryEmptyState(
    visibleDriveCount: Int,
    sourceCount: Int,
    itemCount: Int
): TvLibraryEmptyState = when {
    visibleDriveCount <= 0 -> TvLibraryEmptyState.NO_DRIVES
    sourceCount <= 0 && itemCount <= 0 -> TvLibraryEmptyState.NO_SOURCES
    else -> TvLibraryEmptyState.READY
}

fun resolveTvNavTabIndex(currentIndex: Int, delta: Int, tabCount: Int = TV_TOP_NAV_KEYS.size): Int {
    if (tabCount <= 0) return 0
    return (currentIndex + delta).coerceIn(0, tabCount - 1)
}

data class TvImageSourceRef(
    val driveId: String,
    val path: String
)

internal fun isSingleDriveLibraryItem(item: MediaLibraryItemDto): Boolean {
    val distinct = buildSet {
        if (item.driveId.isNotBlank()) add(item.driveId)
        item.driveIds.filter { it.isNotBlank() }.forEach(::add)
        item.seasons.forEach { sc ->
            sc.episodes.mapNotNull { it.driveId.takeIf(String::isNotBlank) }.forEach(::add)
        }
    }
    return distinct.size <= 1
}

/**
 * 解析影片/剧集主海报来源：优先使用后端透出的独立 posterDriveId；
 * 若缺省，仅在可确认单盘条目时回退 item.driveId，跨盘条目绝不猜盘，返回 null 交由本地渐变占位。
 */
fun resolveTvLibraryPosterSource(item: MediaLibraryItemDto): TvImageSourceRef? {
    if (item.posterPath.isBlank()) return null
    if (item.posterDriveId.isNotBlank()) {
        return TvImageSourceRef(item.posterDriveId, item.posterPath)
    }
    if ((item.kind == "movie" || isSingleDriveLibraryItem(item)) && item.driveId.isNotBlank()) {
        return TvImageSourceRef(item.driveId, item.posterPath)
    }
    return null
}

/**
 * 解析影片/剧集背景图来源：优先使用独立 backdropDriveId，跨盘且缺省来源盘 ID 时绝不猜盘，
 * 按需回退已确认来源的 poster，否则返回 null。
 */
fun resolveTvLibraryBackdropSource(
    item: MediaLibraryItemDto,
    fallbackToPoster: Boolean = true
): TvImageSourceRef? {
    if (item.backdropPath.isNotBlank()) {
        if (item.backdropDriveId.isNotBlank()) {
            return TvImageSourceRef(item.backdropDriveId, item.backdropPath)
        }
        if ((item.kind == "movie" || isSingleDriveLibraryItem(item)) && item.driveId.isNotBlank()) {
            return TvImageSourceRef(item.driveId, item.backdropPath)
        }
    }
    return if (fallbackToPoster) resolveTvLibraryPosterSource(item) else null
}

/**
 * 解析剧集季封面来源：仅信任独立 posterDriveId 或可确认单盘时的 item.driveId。
 */
fun resolveTvSeasonPosterSource(
    item: MediaLibraryItemDto,
    season: MediaLibrarySeasonDto
): TvImageSourceRef? {
    if (season.posterPath.isBlank()) return null
    if (season.posterDriveId.isNotBlank()) {
        return TvImageSourceRef(season.posterDriveId, season.posterPath)
    }
    if (isSingleDriveLibraryItem(item) && item.driveId.isNotBlank()) {
        return TvImageSourceRef(item.driveId, season.posterPath)
    }
    return null
}

/**
 * 为剧集选集卡解析 16:9 剧照来源：
 * 优先单集 backdrop -> 单集 poster -> 季封面 -> 剧集背景图；
 * 全链路严格匹配独立来源 driveId，跨盘且来源字段缺失无法确认同盘时回退 null（展示本地渐变占位）。
 */
fun resolveTvEpisodeStillSource(
    item: MediaLibraryItemDto,
    season: MediaLibrarySeasonDto?,
    episode: MediaLibraryEpisodeDto
): TvImageSourceRef? {
    val singleDrive = isSingleDriveLibraryItem(item)
    if (episode.backdropPath.isNotBlank()) {
        if (episode.backdropDriveId.isNotBlank()) {
            return TvImageSourceRef(episode.backdropDriveId, episode.backdropPath)
        }
        val epDrive = episode.driveId.ifBlank { item.driveId }
        if (singleDrive && epDrive.isNotBlank()) {
            return TvImageSourceRef(epDrive, episode.backdropPath)
        }
    }
    if (episode.posterPath.isNotBlank()) {
        if (episode.posterDriveId.isNotBlank()) {
            return TvImageSourceRef(episode.posterDriveId, episode.posterPath)
        }
        val epDrive = episode.driveId.ifBlank { item.driveId }
        if (singleDrive && epDrive.isNotBlank()) {
            return TvImageSourceRef(epDrive, episode.posterPath)
        }
    }
    if (season != null) {
        resolveTvSeasonPosterSource(item, season)?.let { return it }
    }
    return resolveTvLibraryBackdropSource(item, fallbackToPoster = false)
}

/**
 * 解析继续观看卡片封面/剧照来源：优先独立 backdropDriveId / posterDriveId，
 * 电影或非影视库直放断点确认同盘可回退 cw.driveId，跨盘剧集缺省来源盘时不猜盘。
 */
fun resolveTvContinueWatchingArtworkSource(cw: MediaContinueWatchingDto): TvImageSourceRef? {
    val canAssumeSameDrive = cw.kind == "movie" || cw.libraryItemId.isBlank()
    if (cw.backdropPath.isNotBlank()) {
        if (cw.backdropDriveId.isNotBlank()) {
            return TvImageSourceRef(cw.backdropDriveId, cw.backdropPath)
        }
        if (canAssumeSameDrive && cw.driveId.isNotBlank()) {
            return TvImageSourceRef(cw.driveId, cw.backdropPath)
        }
    }
    if (cw.posterPath.isNotBlank()) {
        if (cw.posterDriveId.isNotBlank()) {
            return TvImageSourceRef(cw.posterDriveId, cw.posterPath)
        }
        if (canAssumeSameDrive && cw.driveId.isNotBlank()) {
            return TvImageSourceRef(cw.driveId, cw.posterPath)
        }
    }
    return null
}

/**
 * 合并影视库继续观看（含跨盘「下一集待看」）与普通网盘播放进度，按 driveId+path 去重。
 */
fun mergeTvContinueWatching(
    libraryItems: List<MediaContinueWatchingDto>,
    recentItems: List<RecentMediaProgressItemDto>,
    maxItems: Int = 16
): List<MediaContinueWatchingDto> {
    if (maxItems <= 0) return emptyList()
    val seen = mutableSetOf<String>()
    val merged = mutableListOf<MediaContinueWatchingDto>()
    for (cw in libraryItems) {
        val k = "${cw.driveId}:${cw.path}"
        if (cw.driveId.isNotBlank() && cw.path.isNotBlank() && seen.add(k)) {
            merged += cw
            if (merged.size >= maxItems) return merged
        }
    }
    for (rec in recentItems) {
        val k = "${rec.driveId}:${rec.path}"
        if (rec.driveId.isBlank() || rec.path.isBlank() || !seen.add(k)) continue
        val parsed = parseTvVideoTitle(rec.fileName)
        val artDrive = if (rec.posterPath.isNotBlank()) rec.driveId else ""
        merged += MediaContinueWatchingDto(
            key = "recent:$k",
            kind = if (parsed.episodeBadge != null) "series" else "movie",
            isUpNext = false,
            title = parsed.displayTitle,
            episodeBadge = parsed.episodeBadge.orEmpty(),
            driveId = rec.driveId,
            driveLabel = rec.driveLabel,
            path = rec.path,
            fileName = rec.fileName,
            posterPath = rec.posterPath,
            posterDriveId = artDrive,
            backdropPath = rec.posterPath,
            backdropDriveId = artDrive,
            positionSec = rec.positionSec,
            durationSec = rec.durationSec,
            qualityTags = parsed.qualityTags,
            updatedAt = rec.updatedAt
        )
        if (merged.size >= maxItems) break
    }
    return merged
}

data class TvHeroShowcase(
    val id: String,
    val title: String,
    val backdropDriveId: String,
    val backdropPath: String,
    val metaLineItems: List<String>,
    val techTags: List<String>,
    val ratingBadge: String,
    val synopsis: String,
    val actionHint: String
)

fun buildTvHeroShowcaseFromLibraryItem(item: MediaLibraryItemDto): TvHeroShowcase {
    val cleanTitle = item.title.ifBlank { parseTvVideoTitle(item.fileName).displayTitle }
    val meta = buildList {
        if (item.year > 0) add(item.year.toString())
        if (item.kind == "series" && item.totalEpisodes > 0) {
            if (item.watchedEpisodes > 0) add("已看 ${item.watchedEpisodes}/${item.totalEpisodes} 集")
            else add("共 ${item.totalEpisodes} 集")
        } else if (item.kind == "movie") {
            if (item.completed) add("已看完")
            else if (item.durationSec > 0 && item.positionSec >= 3.0) {
                add(formatTvRemainingText(item.positionSec, item.durationSec))
            } else if (item.durationSec > 0) {
                add(formatMediaDuration((item.durationSec * 1000.0).toLong()))
            }
        }
        item.genres.take(2).forEach(::add)
        if (item.driveIds.size > 1) add("跨 ${item.driveIds.size} 盘")
        else if (item.driveLabel.isNotBlank()) add(item.driveLabel)
    }
    val tech = (item.qualityTags + item.audioTags).distinct().take(4)
    val synopsis = item.plot.trim().ifBlank {
        if (item.kind == "series") "已自动聚合季集与本地简介，按确定键查看分季剧照并续播"
        else "按确定键查看影片详情、音画规格并立即播放"
    }
    val hint = if (item.kind == "series") "按确定查看详情与选集" else "按确定查看详情与播放"
    val artwork = resolveTvLibraryBackdropSource(item, fallbackToPoster = true)
    return TvHeroShowcase(
        id = "lib:${item.id}",
        title = cleanTitle,
        backdropDriveId = artwork?.driveId.orEmpty(),
        backdropPath = artwork?.path.orEmpty(),
        metaLineItems = meta,
        techTags = tech,
        ratingBadge = formatTvRatingBadge(item.rating),
        synopsis = synopsis,
        actionHint = hint
    )
}

fun buildTvHeroShowcaseFromContinueWatching(cw: MediaContinueWatchingDto): TvHeroShowcase {
    val parsed = parseTvVideoTitle(cw.fileName.ifBlank { cw.title })
    val cleanTitle = cw.title.ifBlank { parsed.displayTitle }
    val meta = buildList {
        if (cw.isUpNext) add("下一集待看")
        if (cw.episodeBadge.isNotBlank()) add(cw.episodeBadge)
        else parsed.episodeBadge?.let(::add)
        if (!cw.isUpNext && cw.positionSec >= 3.0) {
            add(formatTvRemainingText(cw.positionSec, cw.durationSec))
        }
        if (cw.driveLabel.isNotBlank()) add(cw.driveLabel)
    }
    val tech = (cw.qualityTags + parsed.qualityTags).distinct().take(4)
    val synopsis = when {
        cw.subtitle.isNotBlank() -> cw.subtitle
        cw.isUpNext -> "上一集已看完，已为你准备好下一集 · 按确定键立即连播"
        cw.durationSec > 0 -> "上次看到 ${formatMediaDuration((cw.positionSec * 1000.0).toLong())} · ${formatTvRemainingText(cw.positionSec, cw.durationSec)}"
        else -> "按确定键继续播放，长按打开更多操作"
    }
    val artwork = resolveTvContinueWatchingArtworkSource(cw)
    return TvHeroShowcase(
        id = "cw:${cw.key.ifBlank { "${cw.driveId}:${cw.path}" }}",
        title = cleanTitle,
        backdropDriveId = artwork?.driveId.orEmpty(),
        backdropPath = artwork?.path.orEmpty(),
        metaLineItems = meta,
        techTags = tech,
        ratingBadge = "",
        synopsis = synopsis,
        actionHint = if (cw.isUpNext) "按确定立即播放下一集 · 长按更多" else "按确定继续播放 · 长按更多"
    )
}

enum class TvPlayerOsdLayer {
    HIDDEN,
    LIGHT,
    HEAVY
}

enum class TvPlayerOsdAction {
    PLAY_PAUSE_TOGGLE,
    SEEK,
    OPEN_PANEL,
    CLOSE_PANEL,
    AUTO_HIDE_TIMEOUT,
    BACK_PRESS
}

/**
 * 判断播放器底层全屏按键监听是否应放行按键事件给上层交互浮层
 * （重态控制面板 / 播放错误浮层 / 自动重连浮层 / 片尾自动连播倒计时浮层）。
 */
fun shouldPassThroughTvPlayerKeys(
    osdLayer: TvPlayerOsdLayer,
    hasErrorOverlay: Boolean,
    hasReconnectOverlay: Boolean,
    nextCountdownSec: Int
): Boolean {
    return osdLayer == TvPlayerOsdLayer.HEAVY ||
        hasErrorOverlay ||
        hasReconnectOverlay ||
        nextCountdownSec > 0
}

/**
 * 轻重双层播放器 OSD 纯状态转移函数：
 * - 播放/暂停或左右快进快退呼出轻态 OSD（暂停态常驻，播放态 3 秒超时自动收起）；
 * - 下键/菜单键展开重态控制面板；
 * - 返回键在重态时优先收起面板，轻态/隐藏态交给双击返回防误触。
 */
fun reduceTvPlayerOsdLayer(
    current: TvPlayerOsdLayer,
    action: TvPlayerOsdAction,
    isPlayingAfter: Boolean
): TvPlayerOsdLayer = when (action) {
    TvPlayerOsdAction.OPEN_PANEL -> TvPlayerOsdLayer.HEAVY
    TvPlayerOsdAction.CLOSE_PANEL -> TvPlayerOsdLayer.HIDDEN
    TvPlayerOsdAction.PLAY_PAUSE_TOGGLE -> TvPlayerOsdLayer.LIGHT
    TvPlayerOsdAction.SEEK -> if (current == TvPlayerOsdLayer.HEAVY) TvPlayerOsdLayer.HEAVY else TvPlayerOsdLayer.LIGHT
    TvPlayerOsdAction.AUTO_HIDE_TIMEOUT ->
        if (current == TvPlayerOsdLayer.LIGHT && isPlayingAfter) TvPlayerOsdLayer.HIDDEN else current
    TvPlayerOsdAction.BACK_PRESS ->
        if (current == TvPlayerOsdLayer.HEAVY) TvPlayerOsdLayer.HIDDEN else current
}

/**
 * 生成播放器轻/重 OSD 展示的清洗后片名，绝不裸露原始扩展名或编码参数串。
 */
fun formatTvPlayerOsdTitle(fileName: String): String {
    val parsed = parseTvVideoTitle(fileName)
    val badge = parsed.episodeBadge?.trim().orEmpty()
    val title = parsed.displayTitle.trim()
    if (badge.isEmpty()) return title
    if (title.contains(badge, ignoreCase = true)) return title
    return "$title · $badge"
}

/**
 * 组装播放器 OSD 顶部/底部技术规格徽标（画质 / 编码 / 音轨 / 字幕 / 倍速）。
 */
fun buildTvPlayerTechBadges(
    qualityLabel: String?,
    audioLabel: String?,
    subtitleLabel: String?,
    qualityTags: List<String>,
    playbackSpeed: Float
): List<String> = buildList {
    val q = qualityLabel?.trim().orEmpty()
    if (q.isNotEmpty()) add(q)
    qualityTags.forEach { tag ->
        val clean = tag.trim()
        if (clean.isNotEmpty() && none { it.equals(clean, ignoreCase = true) } && size < 4) {
            add(clean)
        }
    }
    val audio = audioLabel?.trim().orEmpty()
    if (audio.isNotEmpty() && audio != "默认音轨") add(audio)
    val sub = subtitleLabel?.trim().orEmpty()
    if (sub.isNotEmpty() && sub != "无字幕") add("字幕: $sub")
    if (kotlin.math.abs(playbackSpeed - 1.0f) >= 0.05f) {
        add("${playbackSpeed}x")
    }
}
