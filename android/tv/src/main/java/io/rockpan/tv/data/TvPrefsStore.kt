package io.rockpan.tv.data

import android.content.Context
import io.rockpan.tv.TvLastWatchedLocation

/**
 * TV 端轻量本地偏好存储（开机自动定位上次观看目录、目录视图模式与最近访问目录）。
 * 所有路径落盘前均拦截 `..` 越界片段，且不保存任何加密作用域路径。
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

    private fun isSafeRelPath(path: String): Boolean {
        if (!path.startsWith("/")) return false
        return path.split('/').none { it == ".." }
    }

    companion object {
        private const val PREFS_NAME = "rockpan_tv_prefs"
        private const val KEY_AUTO_OPEN_LAST_DIR = "auto_open_last_dir"
        private const val KEY_BROWSER_GRID_MODE = "browser_grid_mode"
        private const val KEY_LAST_DRIVE_ID = "last_drive_id"
        private const val KEY_LAST_DIR_PATH = "last_dir_path"
        private const val KEY_LAST_DIR_NAME = "last_dir_name"
        private const val KEY_LAST_VIDEO_PATH = "last_video_path"
        private const val KEY_LAST_UPDATED_AT = "last_updated_at"
    }
}
