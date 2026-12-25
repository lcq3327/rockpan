package io.rockpan.app.ui.screens.transfers

import android.content.Context
import androidx.lifecycle.ViewModel
import androidx.lifecycle.ViewModelProvider
import androidx.lifecycle.viewModelScope
import io.rockpan.app.data.api.RockPanApiClient
import io.rockpan.app.data.api.RockPanApiException
import io.rockpan.app.data.model.MobilePhotoBackupConfigDto
import io.rockpan.app.data.model.RunMobilePhotoBackupResponseDto
import io.rockpan.app.data.model.SaveMobilePhotoBackupRequest
import io.rockpan.app.data.model.XferEngineSummaryDto
import io.rockpan.app.data.model.XferNetworkPolicyDto
import io.rockpan.app.data.model.XferRateLimitsDto
import io.rockpan.app.data.model.XferTaskItemDto
import io.rockpan.app.service.PhotoBackupJobService
import kotlinx.coroutines.async
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch

data class TransfersUiState(
    val activeSection: TransfersSection = TransfersSection.QUEUE,
    // 队列状态
    val tasks: List<XferTaskItemDto> = emptyList(),
    val summary: XferEngineSummaryDto = XferEngineSummaryDto(),
    val speedTier: String = "normal",
    val activeChunkWorkers: Int = 0,
    val limits: XferRateLimitsDto = XferRateLimitsDto(),
    val networkPolicy: XferNetworkPolicyDto = XferNetworkPolicyDto(),
    val filter: TransferFilter = TransferFilter.ALL,
    val isLoading: Boolean = true,
    val isRefreshing: Boolean = false,
    val errorMessage: String? = null,
    val feedbackMessage: String? = null,
    val showSettingsSheet: Boolean = false,
    val pendingDeleteTask: XferTaskItemDto? = null,
    val pendingLimitTask: XferTaskItemDto? = null,
    // 相册备份状态
    val photoConfig: MobilePhotoBackupConfigDto? = null,
    val isSavingPhoto: Boolean = false,
    val isRunningPhoto: Boolean = false,
    val lastRunResult: RunMobilePhotoBackupResponseDto? = null,
    val editAccountId: String = "",
    val editTargetDir: String = "/手机相册备份",
    val editSourceDirs: List<String> = emptyList(),
    val editWifiOnly: Boolean = true,
    val editChargingOnly: Boolean = false,
    val editBatteryMinPct: Int = 20,
    val editIntervalMin: Int = 30,
    val editEnabled: Boolean = false,
    val customDirInput: String = ""
) {
    val hasActiveTasks: Boolean
        get() = tasks.any { isActiveTransferStatus(it.status) }

    val doneCount: Int
        get() = tasks.count { it.status.equals("done", ignoreCase = true) }
}

class TransfersViewModel(
    private val apiClient: RockPanApiClient,
    private val onVaultLocked: () -> Unit,
    private val onQueueChanged: () -> Unit
) : ViewModel() {

    private val _state = MutableStateFlow(TransfersUiState())
    val state: StateFlow<TransfersUiState> = _state.asStateFlow()

    private var photoFormInitialized = false

    init {
        refreshAll(isRefresh = false)
    }

    fun selectSection(section: TransfersSection) {
        _state.update { it.copy(activeSection = section) }
    }

    fun selectFilter(filter: TransferFilter) {
        _state.update { it.copy(filter = filter) }
    }

    fun setShowSettingsSheet(show: Boolean) {
        _state.update { it.copy(showSettingsSheet = show) }
    }

    fun setPendingDeleteTask(task: XferTaskItemDto?) {
        _state.update { it.copy(pendingDeleteTask = task) }
    }

    fun setPendingLimitTask(task: XferTaskItemDto?) {
        _state.update { it.copy(pendingLimitTask = task) }
    }

    fun consumeFeedback() {
        _state.update { it.copy(feedbackMessage = null) }
    }

    fun ensureDefaultPhotoDrive(driveId: String) {
        if (driveId.isBlank()) return
        _state.update { st ->
            if (st.editAccountId.isBlank()) st.copy(editAccountId = driveId) else st
        }
    }

    fun refreshAll(isRefresh: Boolean = true) {
        viewModelScope.launch {
            _state.update {
                if (isRefresh) {
                    it.copy(isRefreshing = true, errorMessage = null)
                } else {
                    it.copy(isLoading = it.tasks.isEmpty(), errorMessage = null)
                }
            }
            try {
                val (tasksResp, limitsResp, policyResp, photoResp) = coroutineScope {
                    val tDef = async { apiClient.listXferTasks() }
                    val lDef = async { runCatching { apiClient.getXferLimits() }.getOrNull() }
                    val pDef = async { runCatching { apiClient.getXferNetworkPolicy() }.getOrNull() }
                    val bDef = async { runCatching { apiClient.getMobilePhotoBackup() }.getOrNull() }
                    QuadResult(tDef.await(), lDef.await(), pDef.await(), bDef.await())
                }
                _state.update { st ->
                    val cfg = photoResp?.config
                    val hydrated = if (cfg != null && (!photoFormInitialized || !isRefresh)) cfg else null
                    if (hydrated != null) {
                        photoFormInitialized = true
                    }
                    st.copy(
                        isLoading = false,
                        isRefreshing = false,
                        tasks = tasksResp.tasks,
                        summary = tasksResp.summary ?: XferEngineSummaryDto(),
                        speedTier = tasksResp.speedTier,
                        activeChunkWorkers = tasksResp.activeChunkWorkers,
                        limits = limitsResp ?: st.limits,
                        networkPolicy = policyResp ?: st.networkPolicy,
                        photoConfig = cfg ?: st.photoConfig,
                        editAccountId = hydrated?.accountId ?: st.editAccountId,
                        editTargetDir = hydrated?.targetDir ?: st.editTargetDir,
                        editSourceDirs = hydrated?.sourceDirs ?: st.editSourceDirs,
                        editWifiOnly = hydrated?.wifiOnly ?: st.editWifiOnly,
                        editChargingOnly = hydrated?.chargingOnly ?: st.editChargingOnly,
                        editBatteryMinPct = hydrated?.batteryMinPct ?: st.editBatteryMinPct,
                        editIntervalMin = hydrated?.intervalMin ?: st.editIntervalMin,
                        editEnabled = hydrated?.enabled ?: st.editEnabled
                    )
                }
            } catch (err: RockPanApiException) {
                if (handleVaultLock(err)) return@launch
                _state.update {
                    it.copy(isLoading = false, isRefreshing = false, errorMessage = err.message)
                }
            } catch (err: Exception) {
                _state.update {
                    it.copy(
                        isLoading = false,
                        isRefreshing = false,
                        errorMessage = err.message ?: "读取传输状态失败"
                    )
                }
            }
        }
    }

    fun refreshQueueOnly() {
        viewModelScope.launch {
            try {
                val tasksResp = apiClient.listXferTasks()
                _state.update {
                    it.copy(
                        tasks = tasksResp.tasks,
                        summary = tasksResp.summary ?: XferEngineSummaryDto(),
                        speedTier = tasksResp.speedTier,
                        activeChunkWorkers = tasksResp.activeChunkWorkers
                    )
                }
            } catch (err: RockPanApiException) {
                handleVaultLock(err)
            } catch (_: Exception) {
                // 静默轮询单次抖动不弹出全屏错误
            }
        }
    }

    fun pauseTask(taskId: String) {
        runTaskMutation("已暂停任务") {
            apiClient.pauseXferTask(taskId)
        }
    }

    fun resumeTask(taskId: String) {
        runTaskMutation("已恢复任务") {
            apiClient.resumeXferTask(taskId)
        }
    }

    fun deleteTask(taskId: String, deleteTemp: Boolean) {
        _state.update { it.copy(pendingDeleteTask = null) }
        runTaskMutation("已移除任务") {
            apiClient.deleteXferTask(taskId, deleteTemp = deleteTemp)
        }
    }

    fun clearDoneTasks() {
        runTaskMutation("已清理已完成记录") {
            apiClient.clearDoneXferTasks()
        }
    }

    fun setSpeedTier(tier: String) {
        viewModelScope.launch {
            try {
                val resp = apiClient.setXferSpeedTier(tier)
                _state.update {
                    it.copy(
                        speedTier = resp.tier,
                        activeChunkWorkers = resp.activeChunkWorkers,
                        feedbackMessage = "已切换至 ${speedTierDisplayName(resp.tier)} 档位"
                    )
                }
            } catch (err: RockPanApiException) {
                if (handleVaultLock(err)) return@launch
                postFeedback(err.message)
            } catch (err: Exception) {
                postFeedback(err.message ?: "切换速度档位失败")
            }
        }
    }

    fun setWifiOnly(enabled: Boolean) {
        viewModelScope.launch {
            try {
                val pol = apiClient.setXferNetworkPolicy(enabled)
                _state.update {
                    it.copy(
                        networkPolicy = pol,
                        feedbackMessage = if (enabled) "已开启仅 Wi-Fi 传输守卫" else "已允许使用蜂窝网络传输"
                    )
                }
                refreshQueueOnly()
            } catch (err: RockPanApiException) {
                if (handleVaultLock(err)) return@launch
                postFeedback(err.message)
            } catch (err: Exception) {
                postFeedback(err.message ?: "更新网络策略失败")
            }
        }
    }

    fun saveGlobalLimits(uploadBps: Long, downloadBps: Long) {
        viewModelScope.launch {
            try {
                val next = apiClient.setXferLimits(uploadBps = uploadBps, downloadBps = downloadBps)
                _state.update {
                    it.copy(
                        limits = next,
                        showSettingsSheet = false,
                        feedbackMessage = "全局限速已生效（↓ ${formatRateLimitLabel(next.globalDownloadBps)} · ↑ ${formatRateLimitLabel(next.globalUploadBps)}）"
                    )
                }
            } catch (err: RockPanApiException) {
                if (handleVaultLock(err)) return@launch
                postFeedback(err.message)
            } catch (err: Exception) {
                postFeedback(err.message ?: "保存限速失败")
            }
        }
    }

    fun saveTaskLimit(taskId: String, limitBps: Long) {
        _state.update { it.copy(pendingLimitTask = null) }
        viewModelScope.launch {
            try {
                apiClient.setXferTaskLimit(taskId, limitBps)
                postFeedback("单任务限速已设为 ${formatRateLimitLabel(limitBps)}")
                refreshQueueOnly()
            } catch (err: RockPanApiException) {
                if (handleVaultLock(err)) return@launch
                postFeedback(err.message)
            } catch (err: Exception) {
                postFeedback(err.message ?: "设置单任务限速失败")
            }
        }
    }

    fun updatePhotoForm(transform: (TransfersUiState) -> TransfersUiState) {
        _state.update(transform)
    }

    fun toggleSourceDir(path: String) {
        val clean = path.trim()
        if (clean.isEmpty()) return
        _state.update { st ->
            val next = if (clean in st.editSourceDirs) {
                st.editSourceDirs - clean
            } else {
                st.editSourceDirs + clean
            }
            st.copy(editSourceDirs = next)
        }
    }

    fun addCustomSourceDir() {
        val clean = _state.value.customDirInput.trim()
        if (clean.isEmpty()) return
        _state.update { st ->
            val next = if (clean in st.editSourceDirs) st.editSourceDirs else st.editSourceDirs + clean
            st.copy(editSourceDirs = next, customDirInput = "")
        }
    }

    fun removeSourceDir(path: String) {
        _state.update { st -> st.copy(editSourceDirs = st.editSourceDirs - path) }
    }

    fun savePhotoBackupConfig(context: Context) {
        val st = _state.value
        val accountId = st.editAccountId.trim()
        val targetDir = st.editTargetDir.trim()
        if (accountId.isEmpty()) {
            postFeedback("请先选择一个可写的目标网盘")
            return
        }
        if (targetDir.isEmpty() || targetDir == "/") {
            postFeedback("请填写具体的云端备份目录（不能为根目录 /）")
            return
        }
        if (st.editSourceDirs.isEmpty()) {
            postFeedback("请至少选择一个需要备份的手机相册目录")
            return
        }

        val appCtx = context.applicationContext
        viewModelScope.launch {
            _state.update { it.copy(isSavingPhoto = true) }
            try {
                val resp = apiClient.saveMobilePhotoBackup(
                    SaveMobilePhotoBackupRequest(
                        id = st.photoConfig?.id.orEmpty(),
                        accountId = accountId,
                        targetDir = targetDir,
                        sourceDirs = st.editSourceDirs,
                        wifiOnly = st.editWifiOnly,
                        chargingOnly = st.editChargingOnly,
                        batteryMinPct = st.editBatteryMinPct.coerceIn(0, 100),
                        intervalMin = st.editIntervalMin.coerceAtLeast(15),
                        enabled = st.editEnabled
                    )
                )
                val saved = resp.config
                if (saved != null) {
                    photoFormInitialized = true
                    if (saved.enabled) {
                        PhotoBackupJobService.schedule(
                            context = appCtx,
                            intervalMin = saved.intervalMin,
                            wifiOnly = saved.wifiOnly,
                            chargingOnly = saved.chargingOnly
                        )
                    } else {
                        PhotoBackupJobService.cancel(appCtx)
                    }
                    _state.update {
                        it.copy(
                            isSavingPhoto = false,
                            photoConfig = saved,
                            editTargetDir = saved.targetDir,
                            editSourceDirs = saved.sourceDirs,
                            feedbackMessage = if (saved.enabled) {
                                "已保存并启用每 ${saved.intervalMin} 分钟自动相册备份"
                            } else {
                                "相册备份配置已保存（当前未启用自动调度）"
                            }
                        )
                    }
                } else {
                    _state.update { it.copy(isSavingPhoto = false) }
                }
            } catch (err: RockPanApiException) {
                if (handleVaultLock(err)) return@launch
                _state.update { it.copy(isSavingPhoto = false, feedbackMessage = err.message) }
            } catch (err: Exception) {
                _state.update {
                    it.copy(isSavingPhoto = false, feedbackMessage = err.message ?: "保存相册备份配置失败")
                }
            }
        }
    }

    fun runPhotoBackupNow() {
        val st = _state.value
        if (st.isRunningPhoto) return
        viewModelScope.launch {
            _state.update { it.copy(isRunningPhoto = true) }
            try {
                val res = apiClient.runMobilePhotoBackup(
                    sourceDirs = st.editSourceDirs.takeIf { it.isNotEmpty() }
                )
                val msg = when {
                    res.blockedReason.isNotBlank() -> photoBackupBlockedReasonText(res.blockedReason)
                    res.err.isNotBlank() -> "备份完成但有错误：${res.err}"
                    else -> "相册增量扫描完成：上传 ${res.uploaded} · 跳过 ${res.skipped}"
                }
                _state.update {
                    it.copy(
                        isRunningPhoto = false,
                        lastRunResult = res,
                        feedbackMessage = msg.ifBlank { "已完成相册备份检查" }
                    )
                }
                val refreshed = runCatching { apiClient.getMobilePhotoBackup() }.getOrNull()
                if (refreshed?.config != null) {
                    _state.update { it.copy(photoConfig = refreshed.config) }
                }
            } catch (err: RockPanApiException) {
                if (handleVaultLock(err)) return@launch
                _state.update { it.copy(isRunningPhoto = false, feedbackMessage = err.message) }
            } catch (err: Exception) {
                _state.update {
                    it.copy(isRunningPhoto = false, feedbackMessage = err.message ?: "触发相册备份失败")
                }
            }
        }
    }

    private fun runTaskMutation(successMsg: String, block: suspend () -> Unit) {
        viewModelScope.launch {
            try {
                block()
                postFeedback(successMsg)
                refreshQueueOnly()
                onQueueChanged()
            } catch (err: RockPanApiException) {
                if (handleVaultLock(err)) return@launch
                postFeedback(err.message)
            } catch (err: Exception) {
                postFeedback(err.message ?: "操作失败")
            }
        }
    }

    private fun postFeedback(msg: String) {
        _state.update { it.copy(feedbackMessage = msg) }
    }

    private fun handleVaultLock(err: RockPanApiException): Boolean {
        if (!err.isVaultLocked) return false
        onVaultLocked()
        return true
    }

    private fun speedTierDisplayName(tier: String): String = when (tier.lowercase()) {
        "eco" -> "节能"
        "turbo" -> "极速"
        else -> "均衡"
    }

    private data class QuadResult<A, B, C, D>(val a: A, val b: B, val c: C, val d: D)

    companion object {
        fun factory(
            apiClient: RockPanApiClient,
            onVaultLocked: () -> Unit,
            onQueueChanged: () -> Unit
        ): ViewModelProvider.Factory = object : ViewModelProvider.Factory {
            @Suppress("UNCHECKED_CAST")
            override fun <T : ViewModel> create(modelClass: Class<T>): T {
                return TransfersViewModel(apiClient, onVaultLocked, onQueueChanged) as T
            }
        }
    }
}
