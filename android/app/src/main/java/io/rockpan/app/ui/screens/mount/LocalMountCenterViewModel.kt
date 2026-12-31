package io.rockpan.app.ui.screens.mount

import android.content.Context
import androidx.lifecycle.ViewModel
import androidx.lifecycle.ViewModelProvider
import androidx.lifecycle.viewModelScope
import io.rockpan.app.core.CoreBridge
import io.rockpan.app.data.api.RockPanApiClient
import io.rockpan.app.data.api.RockPanApiException
import io.rockpan.app.data.mount.AndroidFuseMountHelpers
import io.rockpan.app.data.mount.AndroidFuseMountManager
import io.rockpan.app.data.mount.FuseRuntimeState
import io.rockpan.app.data.mount.PendingFuseUpload
import io.rockpan.app.data.model.GatewayLanUpdateRequest
import io.rockpan.app.data.model.LocalMountBatchRequest
import io.rockpan.app.data.model.LocalMountConfigRequest
import io.rockpan.app.data.model.LocalMountDriveModeRequest
import io.rockpan.app.data.model.LocalMountStatusDto
import io.rockpan.app.service.CoreKeepAliveService
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch

data class LocalMountUiState(
    val isLoading: Boolean = true,
    val isMutating: Boolean = false,
    val status: LocalMountStatusDto = LocalMountStatusDto(),
    val fuseState: FuseRuntimeState = FuseRuntimeState(),
    val includeCryptInBatch: Boolean = false,
    val showWebDavPassword: Boolean = false,
    val showLanPassword: Boolean = false,
    val errorMessage: String? = null,
    val advancedConfigError: String? = null,
    val canRetryAdvancedConfig: Boolean = false,
    val feedbackMessage: String? = null
)

private sealed interface RetryableAdvancedOp {
    data class Config(
        val req: LocalMountConfigRequest,
        val successHint: String
    ) : RetryableAdvancedOp

    data class LanSharing(
        val enabled: Boolean,
        val bindIp: String?,
        val port: Int?,
        val passphrase: String?,
        val rotateCredential: Boolean,
        val successHint: String
    ) : RetryableAdvancedOp
}

class LocalMountCenterViewModel(
    private val appContext: Context,
    private val apiClient: RockPanApiClient,
    private val onVaultLocked: () -> Unit,
    private val onDrivesMutated: () -> Unit
) : ViewModel() {

    private val _state = MutableStateFlow(LocalMountUiState())
    val state: StateFlow<LocalMountUiState> = _state.asStateFlow()
    private var lastFailedAdvancedOp: RetryableAdvancedOp? = null

    init {
        viewModelScope.launch {
            AndroidFuseMountManager.state.collect { fs ->
                _state.update { it.copy(fuseState = fs) }
            }
        }
        refresh()
    }

    fun consumeFeedback() {
        _state.update { it.copy(feedbackMessage = null) }
    }

    fun reportAdvancedConfigError(message: String) {
        lastFailedAdvancedOp = null
        _state.update {
            it.copy(
                advancedConfigError = message,
                canRetryAdvancedConfig = false,
                feedbackMessage = message
            )
        }
    }

    fun clearAdvancedConfigError() {
        lastFailedAdvancedOp = null
        _state.update {
            it.copy(advancedConfigError = null, canRetryAdvancedConfig = false)
        }
    }

    fun retryLastAdvancedConfig() {
        val op = lastFailedAdvancedOp ?: return
        when (op) {
            is RetryableAdvancedOp.Config -> updateConfig(op.req, op.successHint)
            is RetryableAdvancedOp.LanSharing -> updateLanSharing(
                enabled = op.enabled,
                bindIp = op.bindIp,
                port = op.port,
                passphrase = op.passphrase,
                rotateCredential = op.rotateCredential,
                successHint = op.successHint
            )
        }
    }

    fun setIncludeCryptInBatch(include: Boolean) {
        _state.update { it.copy(includeCryptInBatch = include) }
    }

    fun toggleShowWebDavPassword() {
        _state.update { it.copy(showWebDavPassword = !it.showWebDavPassword) }
    }

    fun toggleShowLanPassword() {
        _state.update { it.copy(showLanPassword = !it.showLanPassword) }
    }

    fun refresh() {
        viewModelScope.launch {
            _state.update { it.copy(isLoading = true, errorMessage = null) }
            try {
                val status = apiClient.getLocalMountStatus()
                AndroidFuseMountManager.refreshState(appContext, status.fuse.rootDir)
                AndroidFuseMountManager.syncFromStatus(status)
                _state.update { it.copy(isLoading = false, status = status) }
                CoreKeepAliveService.requestRefresh(appContext)
            } catch (err: RockPanApiException) {
                if (handleVaultLock(err)) return@launch
                _state.update { it.copy(isLoading = false, errorMessage = err.message) }
            } catch (err: Exception) {
                _state.update { it.copy(isLoading = false, errorMessage = err.message ?: "读取挂载状态失败") }
            }
        }
    }

    fun updateConfig(req: LocalMountConfigRequest, successHint: String) {
        viewModelScope.launch {
            if (req.fuseRootDir != null) {
                AndroidFuseMountHelpers.validateMountRootPath(req.fuseRootDir!!)?.let { msg ->
                    lastFailedAdvancedOp = null
                    _state.update {
                        it.copy(
                            advancedConfigError = msg,
                            canRetryAdvancedConfig = false,
                            feedbackMessage = msg
                        )
                    }
                    return@launch
                }
            }
            _state.update { it.copy(isMutating = true) }
            try {
                val updated = apiClient.updateLocalMountConfig(req)
                AndroidFuseMountManager.refreshState(appContext, updated.fuse.rootDir)
                AndroidFuseMountManager.syncFromStatus(updated)
                lastFailedAdvancedOp = null
                _state.update {
                    it.copy(
                        isMutating = false,
                        status = updated,
                        advancedConfigError = null,
                        canRetryAdvancedConfig = false,
                        feedbackMessage = successHint
                    )
                }
                CoreKeepAliveService.requestRefresh(appContext)
            } catch (err: RockPanApiException) {
                if (handleVaultLock(err)) return@launch
                lastFailedAdvancedOp = RetryableAdvancedOp.Config(req, successHint)
                _state.update {
                    it.copy(
                        isMutating = false,
                        advancedConfigError = err.message,
                        canRetryAdvancedConfig = true,
                        feedbackMessage = err.message
                    )
                }
            } catch (err: Exception) {
                val msg = err.message ?: "更新配置失败"
                lastFailedAdvancedOp = RetryableAdvancedOp.Config(req, successHint)
                _state.update {
                    it.copy(
                        isMutating = false,
                        advancedConfigError = msg,
                        canRetryAdvancedConfig = true,
                        feedbackMessage = msg
                    )
                }
            }
        }
    }

    fun setDriveMode(driveId: String, mounted: Boolean? = null, readOnly: Boolean? = null) {
        viewModelScope.launch {
            _state.update { it.copy(isMutating = true) }
            try {
                val updated = apiClient.setLocalMountDriveMode(
                    LocalMountDriveModeRequest(driveId = driveId, mounted = mounted, readOnly = readOnly)
                )
                AndroidFuseMountManager.syncFromStatus(updated)
                AndroidFuseMountManager.notifySafRootsChanged(appContext)
                _state.update {
                    it.copy(
                        isMutating = false,
                        status = updated,
                        feedbackMessage = when {
                            readOnly == true -> "已切换为只读保护模式"
                            readOnly == false -> "已切换为全读写模式"
                            mounted == true -> "已挂载网盘（SAF / WebDAV / FUSE 同步可见）"
                            mounted == false -> "已卸载该网盘"
                            else -> "已更新挂载状态"
                        }
                    )
                }
                CoreKeepAliveService.requestRefresh(appContext)
                onDrivesMutated()
            } catch (err: RockPanApiException) {
                if (handleVaultLock(err)) return@launch
                _state.update { it.copy(isMutating = false, feedbackMessage = err.message) }
            } catch (err: Exception) {
                _state.update { it.copy(isMutating = false, feedbackMessage = err.message ?: "更新单盘状态失败") }
            }
        }
    }

    fun renameDriveSubdir(driveId: String, newSubdir: String) {
        val clean = newSubdir.trim()
        AndroidFuseMountHelpers.validateMountSubdirName(clean)?.let { msg ->
            _state.update { it.copy(feedbackMessage = msg) }
            return
        }
        viewModelScope.launch {
            _state.update { it.copy(isMutating = true) }
            try {
                val updated = apiClient.setLocalMountDriveMode(
                    LocalMountDriveModeRequest(driveId = driveId, mountSubdir = clean)
                )
                AndroidFuseMountManager.syncFromStatus(updated)
                AndroidFuseMountManager.notifySafRootsChanged(appContext)
                _state.update {
                    it.copy(
                        isMutating = false,
                        status = updated,
                        feedbackMessage = "已更新挂载目录名为 /$clean"
                    )
                }
                CoreKeepAliveService.requestRefresh(appContext)
                onDrivesMutated()
            } catch (err: RockPanApiException) {
                if (handleVaultLock(err)) return@launch
                _state.update { it.copy(isMutating = false, feedbackMessage = err.message) }
            } catch (err: Exception) {
                _state.update { it.copy(isMutating = false, feedbackMessage = err.message ?: "修改挂载目录名失败") }
            }
        }
    }

    fun updateLanSharing(
        enabled: Boolean,
        bindIp: String? = null,
        port: Int? = null,
        passphrase: String? = null,
        rotateCredential: Boolean = false,
        successHint: String
    ) {
        val trimmedPass = passphrase?.trim()
        if (!trimmedPass.isNullOrEmpty() && trimmedPass.length < 12) {
            val msg = "局域网共享口令长度至少 12 位"
            lastFailedAdvancedOp = null
            _state.update {
                it.copy(
                    advancedConfigError = msg,
                    canRetryAdvancedConfig = false,
                    feedbackMessage = msg
                )
            }
            return
        }
        viewModelScope.launch {
            _state.update { it.copy(isMutating = true) }
            try {
                apiClient.setGatewayLan(
                    GatewayLanUpdateRequest(
                        enabled = enabled,
                        bindIp = bindIp?.trim()?.takeIf { it.isNotEmpty() },
                        port = port,
                        passphrase = trimmedPass?.takeIf { it.isNotEmpty() },
                        rotateCredential = rotateCredential
                    )
                )
                val updated = apiClient.getLocalMountStatus()
                AndroidFuseMountManager.syncFromStatus(updated)
                lastFailedAdvancedOp = null
                _state.update {
                    it.copy(
                        isMutating = false,
                        status = updated,
                        advancedConfigError = null,
                        canRetryAdvancedConfig = false,
                        feedbackMessage = successHint
                    )
                }
                CoreKeepAliveService.requestRefresh(appContext)
            } catch (err: RockPanApiException) {
                if (handleVaultLock(err)) return@launch
                lastFailedAdvancedOp = RetryableAdvancedOp.LanSharing(
                    enabled = enabled,
                    bindIp = bindIp,
                    port = port,
                    passphrase = passphrase,
                    rotateCredential = rotateCredential,
                    successHint = successHint
                )
                _state.update {
                    it.copy(
                        isMutating = false,
                        advancedConfigError = err.message,
                        canRetryAdvancedConfig = true,
                        feedbackMessage = err.message
                    )
                }
            } catch (err: Exception) {
                val msg = err.message ?: "更新局域网共享失败"
                lastFailedAdvancedOp = RetryableAdvancedOp.LanSharing(
                    enabled = enabled,
                    bindIp = bindIp,
                    port = port,
                    passphrase = passphrase,
                    rotateCredential = rotateCredential,
                    successHint = successHint
                )
                _state.update {
                    it.copy(
                        isMutating = false,
                        advancedConfigError = msg,
                        canRetryAdvancedConfig = true,
                        feedbackMessage = msg
                    )
                }
            }
        }
    }

    fun batchMountAll() {
        val includeCrypt = _state.value.includeCryptInBatch
        viewModelScope.launch {
            _state.update { it.copy(isMutating = true) }
            try {
                val res = apiClient.batchLocalMount(
                    LocalMountBatchRequest(action = "mount_all", includeCrypt = includeCrypt)
                )
                AndroidFuseMountManager.syncFromStatus(res.status)
                AndroidFuseMountManager.notifySafRootsChanged(appContext)
                val msg = buildString {
                    append("已挂载 ${res.succeeded} 个网盘")
                    if (res.skippedCrypt > 0) append("（已默认跳过 ${res.skippedCrypt} 个加密盘）")
                    if (res.failed > 0) append("，失败 ${res.failed} 个")
                }
                _state.update { it.copy(isMutating = false, status = res.status, feedbackMessage = msg) }
                CoreKeepAliveService.requestRefresh(appContext)
                onDrivesMutated()
            } catch (err: RockPanApiException) {
                if (handleVaultLock(err)) return@launch
                _state.update { it.copy(isMutating = false, feedbackMessage = err.message) }
            } catch (err: Exception) {
                _state.update { it.copy(isMutating = false, feedbackMessage = err.message ?: "批量挂载失败") }
            }
        }
    }

    fun unmountAll() {
        viewModelScope.launch {
            _state.update { it.copy(isMutating = true) }
            try {
                AndroidFuseMountManager.unmountFuse(appContext, _state.value.status.fuse.rootDir)
                val res = apiClient.batchLocalMount(LocalMountBatchRequest(action = "unmount_all"))
                AndroidFuseMountManager.syncFromStatus(res.status)
                AndroidFuseMountManager.notifySafRootsChanged(appContext)
                _state.update {
                    it.copy(
                        isMutating = false,
                        status = res.status,
                        feedbackMessage = "已安全断开全部本地挂载（SAF / WebDAV / 局域网共享 / FUSE）"
                    )
                }
                CoreKeepAliveService.requestRefresh(appContext)
                onDrivesMutated()
            } catch (err: RockPanApiException) {
                if (handleVaultLock(err)) return@launch
                _state.update { it.copy(isMutating = false, feedbackMessage = err.message) }
            } catch (err: Exception) {
                _state.update { it.copy(isMutating = false, feedbackMessage = err.message ?: "断开挂载失败") }
            }
        }
    }

    fun toggleRootFuseMount(enable: Boolean) {
        viewModelScope.launch {
            val curStatus = _state.value.status
            if (!enable) {
                AndroidFuseMountManager.unmountFuse(appContext, curStatus.fuse.rootDir)
                AndroidFuseMountManager.syncFromStatus(curStatus)
                _state.update { it.copy(feedbackMessage = "已卸载 Root FUSE 本地目录挂载") }
                CoreKeepAliveService.requestRefresh(appContext)
                return@launch
            }
            _state.update { it.copy(isMutating = true) }
            try {
                // 自动确保本机固定 WebDAV 已开启供 FUSE 守护进程回环接入。
                var latest = curStatus
                if (!latest.webdav.enabled) {
                    latest = apiClient.updateLocalMountConfig(LocalMountConfigRequest(webdavEnabled = true))
                    AndroidFuseMountManager.syncFromStatus(latest)
                    _state.update { it.copy(status = latest) }
                }
                val endpoints = CoreBridge.currentEndpoints()
                    ?: throw IllegalStateException("本机核心端点尚未就绪")
                val res = AndroidFuseMountManager.mountFuse(appContext, latest, endpoints)
                res.onSuccess { mp ->
                    AndroidFuseMountManager.syncFromStatus(latest)
                    _state.update { it.copy(feedbackMessage = "已挂载真本地目录：$mp") }
                }.onFailure { err ->
                    _state.update { it.copy(feedbackMessage = err.message ?: "Root FUSE 挂载失败") }
                }
                CoreKeepAliveService.requestRefresh(appContext)
            } catch (err: RockPanApiException) {
                if (handleVaultLock(err)) return@launch
                _state.update { it.copy(feedbackMessage = err.message) }
            } catch (err: Exception) {
                _state.update { it.copy(feedbackMessage = err.message ?: "Root FUSE 挂载失败") }
            } finally {
                _state.update { it.copy(isMutating = false) }
            }
        }
    }

    fun cleanupStaleMounts() {
        viewModelScope.launch {
            val rootDir = _state.value.status.fuse.rootDir
            val res = AndroidFuseMountManager.cleanupStaleMounts(appContext, rootDir)
            res.onSuccess { count ->
                _state.update {
                    it.copy(
                        feedbackMessage = if (count > 0) "已清理 $count 个残留僵死挂载点" else "未检测到残留僵死挂载点"
                    )
                }
            }.onFailure { err ->
                _state.update { it.copy(feedbackMessage = err.message ?: "清理失败") }
            }
        }
    }

    fun retryPendingUpload(item: PendingFuseUpload) {
        viewModelScope.launch {
            _state.update { it.copy(isMutating = true) }
            val res = AndroidFuseMountManager.retryPendingUpload(appContext, apiClient, item)
            res.onSuccess {
                _state.update { it.copy(isMutating = false, feedbackMessage = "已成功补传「${item.fileName}」") }
            }.onFailure { err ->
                _state.update { it.copy(isMutating = false, feedbackMessage = "重试失败：${err.message}") }
            }
        }
    }

    fun discardPendingUpload(item: PendingFuseUpload) {
        viewModelScope.launch {
            AndroidFuseMountManager.discardPendingUpload(appContext, item)
            _state.update { it.copy(feedbackMessage = "已丢弃暂存文件「${item.fileName}」") }
        }
    }

    private fun handleVaultLock(err: RockPanApiException): Boolean {
        if (!err.isVaultLocked) return false
        onVaultLocked()
        return true
    }

    companion object {
        fun factory(
            context: Context,
            apiClient: RockPanApiClient,
            onVaultLocked: () -> Unit,
            onDrivesMutated: () -> Unit
        ): ViewModelProvider.Factory = object : ViewModelProvider.Factory {
            @Suppress("UNCHECKED_CAST")
            override fun <T : ViewModel> create(modelClass: Class<T>): T {
                return LocalMountCenterViewModel(
                    appContext = context.applicationContext,
                    apiClient = apiClient,
                    onVaultLocked = onVaultLocked,
                    onDrivesMutated = onDrivesMutated
                ) as T
            }
        }
    }
}
