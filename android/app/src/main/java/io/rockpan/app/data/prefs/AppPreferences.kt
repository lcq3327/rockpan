package io.rockpan.app.data.prefs

import android.content.Context
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.update
import kotlinx.serialization.encodeToString
import kotlinx.serialization.json.Json

enum class ThemeMode {
    SYSTEM,
    LIGHT,
    DARK
}

data class UiPreferences(
    val themeMode: ThemeMode = ThemeMode.SYSTEM,
    // 默认关闭壁纸动态取色以突出 RockPan 品牌蓝主色，用户可在「我的」页按需开启（Android 12+）
    val dynamicColorEnabled: Boolean = false
)

class AppPreferences(context: Context) {
    private val prefs = context.applicationContext.getSharedPreferences(PREFS_NAME, Context.MODE_PRIVATE)
    private val viewModeJson = Json { ignoreUnknownKeys = true }

    private val _state = MutableStateFlow(load())
    val state: StateFlow<UiPreferences> = _state.asStateFlow()

    fun setThemeMode(mode: ThemeMode) {
        prefs.edit().putString(KEY_THEME_MODE, mode.name).apply()
        _state.update { it.copy(themeMode = mode) }
    }

    fun setDynamicColorEnabled(enabled: Boolean) {
        prefs.edit().putBoolean(KEY_DYNAMIC_COLOR, enabled).apply()
        _state.update { it.copy(dynamicColorEnabled = enabled) }
    }

    fun getSavedViewMode(driveId: String, path: String): Boolean? {
        val key = viewModeKey(driveId, path)
        val map = loadViewModes()
        return when (map[key]) {
            "grid" -> true
            "list" -> false
            else -> null
        }
    }

    fun setSavedViewMode(driveId: String, path: String, isGrid: Boolean) {
        val key = viewModeKey(driveId, path)
        val current = LinkedHashMap(loadViewModes())
        current.remove(key)
        current[key] = if (isGrid) "grid" else "list"
        while (current.size > MAX_SAVED_VIEW_MODES) {
            val firstKey = current.entries.firstOrNull()?.key ?: break
            current.remove(firstKey)
        }
        prefs.edit().putString(KEY_VIEW_MODES, viewModeJson.encodeToString(current)).apply()
    }

    private fun viewModeKey(driveId: String, path: String): String = "$driveId:$path"

    private fun loadViewModes(): Map<String, String> {
        val raw = prefs.getString(KEY_VIEW_MODES, null) ?: return emptyMap()
        return runCatching {
            viewModeJson.decodeFromString<Map<String, String>>(raw)
        }.getOrDefault(emptyMap())
    }

    private fun load(): UiPreferences {
        val rawMode = prefs.getString(KEY_THEME_MODE, ThemeMode.SYSTEM.name)
        val mode = ThemeMode.entries.firstOrNull { it.name == rawMode } ?: ThemeMode.SYSTEM
        val dynamic = prefs.getBoolean(KEY_DYNAMIC_COLOR, false)
        return UiPreferences(themeMode = mode, dynamicColorEnabled = dynamic)
    }

    companion object {
        private const val PREFS_NAME = "rockpan_compose_prefs"
        private const val KEY_THEME_MODE = "theme_mode"
        private const val KEY_DYNAMIC_COLOR = "dynamic_color_enabled"
        private const val KEY_VIEW_MODES = "dir_view_modes_v1"
        private const val MAX_SAVED_VIEW_MODES = 100
    }
}
