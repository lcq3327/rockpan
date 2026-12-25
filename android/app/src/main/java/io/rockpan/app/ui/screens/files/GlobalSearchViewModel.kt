package io.rockpan.app.ui.screens.files

import androidx.lifecycle.ViewModel
import androidx.lifecycle.ViewModelProvider
import androidx.lifecycle.viewModelScope
import io.rockpan.app.data.api.RockPanApiClient
import io.rockpan.app.data.api.RockPanApiException
import io.rockpan.app.data.model.SearchHitDto
import io.rockpan.app.data.model.SearchSourceStatusDto
import kotlinx.coroutines.Job
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch

data class GlobalSearchUiState(
    val query: String = "",
    val scope: String = "all",
    val category: String = "",
    val sortBy: String = "mtime",
    val isSearching: Boolean = false,
    val hasSearched: Boolean = false,
    val hits: List<SearchHitDto> = emptyList(),
    val sources: List<SearchSourceStatusDto> = emptyList(),
    val recentQueries: List<String> = emptyList(),
    val errorMessage: String? = null
)

class GlobalSearchViewModel(
    private val apiClient: RockPanApiClient,
    private val onVaultLocked: () -> Unit
) : ViewModel() {

    private val _state = MutableStateFlow(GlobalSearchUiState())
    val state: StateFlow<GlobalSearchUiState> = _state.asStateFlow()

    private var searchJob: Job? = null
    private var contextDriveId: String? = null
    private var contextPath: String = "/"

    fun updateContext(driveId: String?, path: String) {
        contextDriveId = driveId
        contextPath = normalizeRelPath(path)
        if (driveId.isNullOrBlank() && _state.value.scope != "all") {
            _state.update { it.copy(scope = "all") }
        }
    }

    fun onQueryChange(next: String) {
        _state.update { it.copy(query = next, errorMessage = null) }
        searchJob?.cancel()
        val trimmed = next.trim()
        if (trimmed.isEmpty()) {
            _state.update {
                it.copy(isSearching = false, hasSearched = false, hits = emptyList(), sources = emptyList())
            }
            return
        }
        searchJob = viewModelScope.launch {
            delay(350L)
            executeSearch(trimmed)
        }
    }

    fun submitSearch() {
        searchJob?.cancel()
        val trimmed = _state.value.query.trim()
        if (trimmed.isEmpty()) return
        searchJob = viewModelScope.launch {
            executeSearch(trimmed)
        }
    }

    fun selectScope(scope: String) {
        _state.update { it.copy(scope = scope) }
        if (_state.value.query.isNotBlank()) submitSearch()
    }

    fun selectCategory(category: String) {
        _state.update { it.copy(category = category) }
        if (_state.value.query.isNotBlank()) submitSearch()
    }

    fun selectSortBy(sortBy: String) {
        _state.update { it.copy(sortBy = sortBy) }
        if (_state.value.query.isNotBlank()) submitSearch()
    }

    fun applyRecentQuery(q: String) {
        _state.update { it.copy(query = q) }
        submitSearch()
    }

    private suspend fun executeSearch(keyword: String) {
        val cur = _state.value
        val effectiveScope = if (contextDriveId.isNullOrBlank()) "all" else cur.scope
        _state.update { it.copy(isSearching = true, errorMessage = null) }
        try {
            val resp = apiClient.searchFiles(
                query = keyword,
                scope = effectiveScope,
                driveId = if (effectiveScope == "all") null else contextDriveId,
                path = if (effectiveScope == "dir") contextPath else null,
                category = cur.category,
                sortBy = cur.sortBy,
                limit = 100
            )
            _state.update { state ->
                val updatedHistory = (listOf(keyword) + state.recentQueries.filterNot { it == keyword }).take(8)
                state.copy(
                    isSearching = false,
                    hasSearched = true,
                    hits = resp.hits,
                    sources = resp.sources,
                    recentQueries = updatedHistory,
                    errorMessage = null
                )
            }
        } catch (err: RockPanApiException) {
            if (err.isVaultLocked) {
                onVaultLocked()
                return
            }
            _state.update {
                it.copy(
                    isSearching = false,
                    hasSearched = true,
                    errorMessage = err.message
                )
            }
        } catch (err: Exception) {
            _state.update {
                it.copy(
                    isSearching = false,
                    hasSearched = true,
                    errorMessage = err.message ?: "搜索失败，请重试"
                )
            }
        }
    }

    companion object {
        fun factory(
            apiClient: RockPanApiClient,
            onVaultLocked: () -> Unit
        ): ViewModelProvider.Factory {
            return object : ViewModelProvider.Factory {
                @Suppress("UNCHECKED_CAST")
                override fun <T : ViewModel> create(modelClass: Class<T>): T {
                    return GlobalSearchViewModel(apiClient = apiClient, onVaultLocked = onVaultLocked) as T
                }
            }
        }
    }
}
