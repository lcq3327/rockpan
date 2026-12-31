package io.rockpan.tv.data

import android.content.Context
import io.rockpan.tv.TvLastWatchedLocation
import io.rockpan.tv.TvPreferredAudioLang
import io.rockpan.tv.TvPreferredSubtitleLang
import io.rockpan.tv.TvSubtitleBgPreset
import io.rockpan.tv.TvSubtitleColorPreset
import io.rockpan.tv.TvSubtitleEdgePreset
import io.rockpan.tv.TvSubtitleSizePreset
import io.rockpan.tv.TvSubtitleStyleConfig
import io.rockpan.tv.TvTrackMemoryEntry
import io.rockpan.tv.decodeTvSearchHistory
import io.rockpan.tv.decodeTvTrackMemoryMap
import io.rockpan.tv.encodeTvSearchHistory
import io.rockpan.tv.encodeTvTrackMemoryMap
import io.rockpan.tv.generateTvPinSaltHex
import io.rockpan.tv.hashTvPin
import io.rockpan.tv.isValidTvPinFormat
import io.rockpan.tv.recordTvSearchHistory
import io.rockpan.tv.removeTvSearchHistoryItem
import io.rockpan.tv.upsertTvTrackMemory
import io.rockpan.tv.verifyTvPin

/**
 * TV 端轻量本地偏好存储（开机自动定位、目录视图、字幕外观、搜索历史、PIN 哈希与更新偏好）。
 * 所有路径落盘前均拦截 `..` 越界片段，PIN 仅保存随机盐与迭代 SHA-256 摘要，绝不落盘明文。
 */
class TvPrefsStore(context: Context) {
    private val prefs = context.applicationContext.getSharedPreferences(PREFS_NAME, Context.MODE_PRIVATE)

    var autoOpenLastDir: Boolean
        get() = prefs.getBoolean(KEY_AUTO_OPEN_LAST_DIR, true)
        set(value) {
            prefs.edit().putBoolean(KEY_AUTO_OPEN_LAST_DIR, value).apply()
        }

    var browserGridMode: Boolean
        get() = prefs.getBoolean(KEY_BROWSER_GRID_MODE, true)
        set(value) {
            prefs.edit().putBoolean(KEY_BROWSER_GRID_MODE, value).apply()
        }

    var autoCheckUpdates: Boolean
        get() = prefs.getBoolean(KEY_AUTO_CHECK_UPDATES, false)
        set(value) {
            prefs.edit().putBoolean(KEY_AUTO_CHECK_UPDATES, value).apply()
        }

    var dismissedUpdateVersion: String
        get() = prefs.getString(KEY_DISMISSED_UPDATE_VER, "").orEmpty().trim()
        set(value) {
            prefs.edit().putString(KEY_DISMISSED_UPDATE_VER, value.trim()).apply()
        }

    // ---------- 字幕外观 ----------

    fun getSubtitleStyle(): TvSubtitleStyleConfig {
        return TvSubtitleStyleConfig(
            size = TvSubtitleSizePreset.fromKey(prefs.getString(KEY_SUB_SIZE, null)),
            edge = TvSubtitleEdgePreset.fromKey(prefs.getString(KEY_SUB_EDGE, null)),
            color = TvSubtitleColorPreset.fromKey(prefs.getString(KEY_SUB_COLOR, null)),
            background = TvSubtitleBgPreset.fromKey(prefs.getString(KEY_SUB_BG, null))
        )
    }

    fun saveSubtitleStyle(style: TvSubtitleStyleConfig) {
        prefs.edit()
            .putString(KEY_SUB_SIZE, style.size.key)
            .putString(KEY_SUB_EDGE, style.edge.key)
            .putString(KEY_SUB_COLOR, style.color.key)
            .putString(KEY_SUB_BG, style.background.key)
            .apply()
    }

    fun resetSubtitleStyle(): TvSubtitleStyleConfig {
        val defaults = TvSubtitleStyleConfig()
        saveSubtitleStyle(defaults)
        return defaults
    }

    // ---------- 搜索历史 ----------

    fun getSearchHistory(): List<String> =
        decodeTvSearchHistory(prefs.getString(KEY_SEARCH_HISTORY, "").orEmpty())

    fun addSearchHistory(query: String): List<String> {
        val next = recordTvSearchHistory(getSearchHistory(), query)
        prefs.edit().putString(KEY_SEARCH_HISTORY, encodeTvSearchHistory(next)).apply()
        return next
    }

    fun removeSearchHistory(target: String): List<String> {
        val next = removeTvSearchHistoryItem(getSearchHistory(), target)
        prefs.edit().putString(KEY_SEARCH_HISTORY, encodeTvSearchHistory(next)).apply()
        return next
    }

    fun clearSearchHistory() {
        prefs.edit().remove(KEY_SEARCH_HISTORY).apply()
    }

    // ---------- 数字 PIN 锁（随机盐 + SHA-256×1000，零明文） ----------

    fun isPinEnabled(): Boolean {
        val salt = prefs.getString(KEY_PIN_SALT, "").orEmpty()
        val digest = prefs.getString(KEY_PIN_HASH, "").orEmpty()
        return salt.isNotBlank() && digest.length == 64
    }

    var pinProtectLaunch: Boolean
        get() = prefs.getBoolean(KEY_PIN_PROTECT_LAUNCH, true)
        set(value) {
            prefs.edit().putBoolean(KEY_PIN_PROTECT_LAUNCH, value).apply()
        }

    var pinProtectSettings: Boolean
        get() = prefs.getBoolean(KEY_PIN_PROTECT_SETTINGS, true)
        set(value) {
            prefs.edit().putBoolean(KEY_PIN_PROTECT_SETTINGS, value).apply()
        }

    fun setPin(pin: String): Boolean {
        if (!isValidTvPinFormat(pin)) return false
        val salt = generateTvPinSaltHex()
        val digest = hashTvPin(pin, salt)
        prefs.edit()
            .putString(KEY_PIN_SALT, salt)
            .putString(KEY_PIN_HASH, digest)
            .apply()
        return true
    }

    fun verifyPin(pin: String): Boolean {
        val salt = prefs.getString(KEY_PIN_SALT, "").orEmpty()
        val digest = prefs.getString(KEY_PIN_HASH, "").orEmpty()
        return verifyTvPin(pin, salt, digest)
    }

    fun clearPin() {
        prefs.edit()
            .remove(KEY_PIN_SALT)
            .remove(KEY_PIN_HASH)
            .apply()
    }

    // ---------- 上次观看目录 ----------

    fun getLastWatched(): TvLastWatchedLocation? {
        val driveId = prefs.getString(KEY_LAST_DRIVE_ID, "").orEmpty().trim()
        val dirPath = prefs.getString(KEY_LAST_DIR_PATH, "").orEmpty().trim()
        if (driveId.isEmpty() || !isSafeRelPath(dirPath)) return null
        val dirName = prefs.getString(KEY_LAST_DIR_NAME, "").orEmpty().trim()
        val rawVideo = prefs.getString(KEY_LAST_VIDEO_PATH, "").orEmpty().trim()
        val videoPath = if (isSafeRelPath(rawVideo)) rawVideo else ""
        val updatedAt = prefs.getLong(KEY_LAST_UPDATED_AT, 0L)
        return TvLastWatchedLocation(
            driveId = driveId,
            dirPath = dirPath,
            dirName = dirName,
            videoPath = videoPath,
            updatedAt = updatedAt
        )
    }

    fun saveLastWatched(
        driveId: String,
        dirPath: String,
        dirName: String,
        videoPath: String = ""
    ) {
        val cleanDrive = driveId.trim()
        val cleanDir = dirPath.trim().ifEmpty { "/" }
        if (cleanDrive.isEmpty() || !isSafeRelPath(cleanDir)) return
        val cleanVideo = videoPath.trim().takeIf { it.isNotEmpty() && isSafeRelPath(it) }.orEmpty()
        val cleanName = dirName.trim().ifEmpty { cleanDir.substringAfterLast('/').ifEmpty { "根目录" } }
        prefs.edit()
            .putString(KEY_LAST_DRIVE_ID, cleanDrive)
            .putString(KEY_LAST_DIR_PATH, cleanDir)
            .putString(KEY_LAST_DIR_NAME, cleanName)
            .putString(KEY_LAST_VIDEO_PATH, cleanVideo)
            .putLong(KEY_LAST_UPDATED_AT, System.currentTimeMillis() / 1000L)
            .apply()
    }

    fun clearLastWatched() {
        prefs.edit()
            .remove(KEY_LAST_DRIVE_ID)
            .remove(KEY_LAST_DIR_PATH)
            .remove(KEY_LAST_DIR_NAME)
            .remove(KEY_LAST_VIDEO_PATH)
            .remove(KEY_LAST_UPDATED_AT)
            .apply()
    }

    // ---------- 音轨与字幕智能记忆 ----------

    var rememberTrackPerSeries: Boolean
        get() = prefs.getBoolean(KEY_REMEMBER_TRACK_PER_SERIES, true)
        set(value) {
            prefs.edit().putBoolean(KEY_REMEMBER_TRACK_PER_SERIES, value).apply()
        }

    var preferredAudioLang: TvPreferredAudioLang
        get() = TvPreferredAudioLang.fromKey(prefs.getString(KEY_PREFERRED_AUDIO_LANG, null))
        set(value) {
            prefs.edit().putString(KEY_PREFERRED_AUDIO_LANG, value.key).apply()
        }

    var preferredSubtitleLang: TvPreferredSubtitleLang
        get() = TvPreferredSubtitleLang.fromKey(prefs.getString(KEY_PREFERRED_SUBTITLE_LANG, null))
        set(value) {
            prefs.edit().putString(KEY_PREFERRED_SUBTITLE_LANG, value.key).apply()
        }

    fun getTrackMemory(driveId: String, dirPath: String): TvTrackMemoryEntry? {
        val cleanDrive = driveId.trim()
        val cleanDir = dirPath.trim().ifEmpty { "/" }
        if (cleanDrive.isEmpty() || !isSafeRelPath(cleanDir)) return null
        val map = decodeTvTrackMemoryMap(prefs.getString(KEY_TRACK_MEMORY_MAP, "").orEmpty())
        return map["$cleanDrive:$cleanDir"]
    }

    fun saveTrackMemory(
        driveId: String,
        dirPath: String,
        update: (TvTrackMemoryEntry) -> TvTrackMemoryEntry
    ) {
        val cleanDrive = driveId.trim()
        val cleanDir = dirPath.trim().ifEmpty { "/" }
        if (cleanDrive.isEmpty() || !isSafeRelPath(cleanDir)) return
        val key = "$cleanDrive:$cleanDir"
        val existing = decodeTvTrackMemoryMap(prefs.getString(KEY_TRACK_MEMORY_MAP, "").orEmpty())
        val base = existing[key] ?: TvTrackMemoryEntry()
        val updated = update(base).copy(updatedAt = System.currentTimeMillis() / 1000L)
        val next = upsertTvTrackMemory(existing, key, updated, maxEntries = 64)
        prefs.edit().putString(KEY_TRACK_MEMORY_MAP, encodeTvTrackMemoryMap(next)).apply()
    }

    fun countTrackMemories(): Int =
        decodeTvTrackMemoryMap(prefs.getString(KEY_TRACK_MEMORY_MAP, "").orEmpty()).size

    fun clearTrackMemory() {
        prefs.edit().remove(KEY_TRACK_MEMORY_MAP).apply()
    }

    private fun isSafeRelPath(path: String): Boolean {
        if (!path.startsWith("/")) return false
        return path.split('/').none { it == ".." }
    }

    companion object {
        private const val PREFS_NAME = "rockpan_tv_prefs"
        private const val KEY_AUTO_OPEN_LAST_DIR = "auto_open_last_dir"
        private const val KEY_BROWSER_GRID_MODE = "browser_grid_mode"
        private const val KEY_AUTO_CHECK_UPDATES = "auto_check_updates"
        private const val KEY_DISMISSED_UPDATE_VER = "dismissed_update_ver"
        private const val KEY_SUB_SIZE = "sub_size"
        private const val KEY_SUB_EDGE = "sub_edge"
        private const val KEY_SUB_COLOR = "sub_color"
        private const val KEY_SUB_BG = "sub_bg"
        private const val KEY_SEARCH_HISTORY = "search_history"
        private const val KEY_PIN_SALT = "pin_salt"
        private const val KEY_PIN_HASH = "pin_digest"
        private const val KEY_PIN_PROTECT_LAUNCH = "pin_protect_launch"
        private const val KEY_PIN_PROTECT_SETTINGS = "pin_protect_settings"
        private const val KEY_LAST_DRIVE_ID = "last_drive_id"
        private const val KEY_LAST_DIR_PATH = "last_dir_path"
        private const val KEY_LAST_DIR_NAME = "last_dir_name"
        private const val KEY_LAST_VIDEO_PATH = "last_video_path"
        private const val KEY_LAST_UPDATED_AT = "last_updated_at"
        private const val KEY_REMEMBER_TRACK_PER_SERIES = "remember_track_per_series"
        private const val KEY_PREFERRED_AUDIO_LANG = "preferred_audio_lang"
        private const val KEY_PREFERRED_SUBTITLE_LANG = "preferred_subtitle_lang"
        private const val KEY_TRACK_MEMORY_MAP = "track_memory_map"
    }
}
