package io.rockpan.app.ui.screens.home

import androidx.lifecycle.ViewModel
import androidx.lifecycle.ViewModelProvider
import androidx.lifecycle.viewModelScope
import io.rockpan.app.data.api.RockPanApiClient
import io.rockpan.app.data.api.RockPanApiException
import io.rockpan.app.data.model.DriveEntityDto
import io.rockpan.app.data.model.OfflineCacheListResponseDto
import io.rockpan.app.data.model.PreflightResponseDto
import io.rockpan.app.data.model.ProbesSummaryResponseDto
import io.rockpan.app.data.model.QuickAccessItemDto
import kotlinx.coroutines.async
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch

data class HomeUiState(
    val isInitialLoading: Boolean = true,
    val isRefreshing: Boolean = false,
    val errorMessage: String? = null,
    val drives: List<DriveEntityDto> = emptyList(),
    val summary: HomeDashboardSummary = HomeDashboardSummary(),
    val favorites: List<QuickAccessItemDto> = emptyList(),
    val recents: List<QuickAccessItemDto> = emptyList(),
    val offlineCache: OfflineCacheListResponseDto? = null,
    val probeSummary: ProbesSummaryResponseDto? = null,
    val preflight: PreflightResponseDto? = null,
    val mountingDriveIds: Set<String> = emptySet(),
    val isProbing: Boolean = false,
    val feedbackMessage: String? = null
)

class HomeViewModel(
    private val apiClient: RockPanApiClient,
    private val onVaultLocked: () -> Unit
) : ViewModel() {

    private val _state = MutableStateFlow(HomeUiState())
    val state: StateFlow<HomeUiState> = _state.asStateFlow()

    init {
        loadDashboard(isRefresh = false)
    }

    fun loadDashboard(isRefresh: Boolean = true) {
        viewModelScope.launch {
            _state.update { current ->
                if (isRefresh || current.drives.isNotEmpty()) {
                    current.copy(isRefreshing = true, errorMessage = null)
                } else {
                    current.copy(isInitialLoading = true, errorMessage = null)
                }
            }
            try {
                val drivesResp = apiClient.listDrives()
                val sortedDrives = HomeDashboardCalculator.sortDrivesForDisplay(drivesResp.drives)

                val (quickAccess, xferResp, offlineResp, probesResp, preflightResp) = coroutineScope {
                    val qaDeferred = async { safeCall { apiClient.getQuickAccess() } }
                    val xferDeferred = async { safeCall { apiClient.listXferTasks() } }
                    val offlineDeferred = async { safeCall { apiClient.listOfflineCache() } }
                    val probesDeferred = async { safeCall { apiClient.getProbesSummary() } }
                    val preflightDeferred = async { safeCall { apiClient.getPreflight() } }
                    DashboardExtras(
                        quickAccess = qaDeferred.await(),
                        xfer = xferDeferred.await(),
                        offline = offlineDeferred.await(),
                        probes = probesDeferred.await(),
                        preflight = preflightDeferred.await()
                    )
                }

                val summary = HomeDashboardCalculator.computeSummary(sortedDrives, xferResp)
                _state.update {
                    it.copy(
                        isInitialLoading = false,
                        isRefreshing = false,
                        errorMessage = null,
                        drives = sortedDrives,
                        summary = summary,
                        favorites = quickAccess?.favorites ?: emptyList(),
                        recents = quickAccess?.recents ?: emptyList(),
                        offlineCache = offlineResp,
                        probeSummary = probesResp,
                        preflight = preflightResp
                    )
                }
            } catch (err: RockPanApiException) {
                if (err.isVaultLocked) {
                    onVaultLocked()
                    return@launch
                }
                _state.update {
                    it.copy(
                        isInitialLoading = false,
                        isRefreshing = false,
                        errorMessage = err.message
                    )
                }
            } catch (err: Exception) {
                _state.update {
                    it.copy(
                        isInitialLoading = false,
                        isRefreshing = false,
                        errorMessage = err.message ?: "无法加载首页状态"
                    )
                }
            }
        }
    }

    fun toggleDriveMount(drive: DriveEntityDto) {
        if (drive.isUnionPool) {
            _state.update { it.copy(feedbackMessage = "多盘合并池无需单独挂载") }
            return
        }
        if (drive.id in _state.value.mountingDriveIds) return

        val targetEnable = !drive.mounted
        val displayName = drive.name.ifBlank { drive.driverTitle.ifBlank { drive.driver } }
        viewModelScope.launch {
            _state.update { it.copy(mountingDriveIds = it.mountingDriveIds + drive.id) }
            try {
                apiClient.toggleDriveMount(drive.id, targetEnable)
                _state.update {
                    it.copy(
                        feedbackMessage = if (targetEnable) "已挂载 $displayName" else "已卸载 $displayName"
                    )
                }
                loadDashboard(isRefresh = true)
            } catch (err: RockPanApiException) {
                if (err.isVaultLocked) {
                    onVaultLocked()
                    return@launch
                }
                _state.update { it.copy(feedbackMessage = err.message) }
            } catch (err: Exception) {
                _state.update {
                    it.copy(feedbackMessage = err.message ?: "切换挂载状态失败")
                }
            } finally {
                _state.update { it.copy(mountingDriveIds = it.mountingDriveIds - drive.id) }
            }
        }
    }

    fun runHealthProbe() {
        if (_state.value.isProbing) return
        viewModelScope.launch {
            _state.update { it.copy(isProbing = true) }
            try {
                val nextSummary = apiClient.healAllDrives()
                val soonCount = nextSummary.expiringSoonCount
                val msg = when {
                    nextSummary.alertCount == 0 && soonCount == 0 ->
                        "自愈巡检完成，连接池与直链已刷新，全部网盘正常"
                    nextSummary.alertCount == 0 ->
                        "连接正常，另有 $soonCount 个网盘凭据即将到期，建议提前续期"
                    else ->
                        "巡检完成：${nextSummary.alertCount} 项连接异常${if (soonCount > 0) "，$soonCount 项即将到期" else ""}"
                }
                _state.update {
                    it.copy(
                        probeSummary = nextSummary,
                        feedbackMessage = msg
                    )
                }
                loadDashboard(isRefresh = true)
            } catch (err: RockPanApiException) {
                if (err.isVaultLocked) {
                    onVaultLocked()
                    return@launch
                }
                _state.update { it.copy(feedbackMessage = err.message) }
            } catch (err: Exception) {
                _state.update { it.copy(feedbackMessage = err.message ?: "自愈巡检失败，请稍后重试") }
            } finally {
                _state.update { it.copy(isProbing = false) }
            }
        }
    }

    fun consumeFeedback() {
        _state.update { it.copy(feedbackMessage = null) }
    }

    private suspend fun <T> safeCall(block: suspend () -> T): T? {
        return try {
            block()
        } catch (err: RockPanApiException) {
            if (err.isVaultLocked) {
                onVaultLocked()
                throw err
            }
            null
        } catch (_: Exception) {
            null
        }
    }

    private data class DashboardExtras(
        val quickAccess: io.rockpan.app.data.model.QuickAccessResponseDto?,
        val xfer: io.rockpan.app.data.model.XferTasksResponseDto?,
        val offline: OfflineCacheListResponseDto?,
        val probes: ProbesSummaryResponseDto?,
        val preflight: PreflightResponseDto?
    )

    companion object {
        fun factory(
            apiClient: RockPanApiClient,
            onVaultLocked: () -> Unit
        ): ViewModelProvider.Factory {
            return object : ViewModelProvider.Factory {
                @Suppress("UNCHECKED_CAST")
                override fun <T : ViewModel> create(modelClass: Class<T>): T {
                    return HomeViewModel(apiClient = apiClient, onVaultLocked = onVaultLocked) as T
                }
            }
        }
    }
}
