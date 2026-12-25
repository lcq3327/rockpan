package io.rockpan.app.ui.screens.profile

import android.os.Build
import androidx.lifecycle.ViewModel
import androidx.lifecycle.ViewModelProvider
import androidx.lifecycle.viewModelScope
import io.rockpan.app.data.api.RockPanApiClient
import io.rockpan.app.data.api.RockPanApiException
import io.rockpan.app.data.model.CreateTempShareMountRequest
import io.rockpan.app.data.model.DetectedShareDto
import io.rockpan.app.data.model.OfflineCacheItemDto
import io.rockpan.app.data.model.RomGuideDto
import io.rockpan.app.data.model.ShareDirectLinkRequest
import io.rockpan.app.data.model.ShareNodeDto
import io.rockpan.app.data.model.ShareParseRequest
import io.rockpan.app.data.model.ShareSaveRequest
import io.rockpan.app.data.model.TempShareMountDto
import io.rockpan.app.data.model.VaultMasterPasswordRequest
import io.rockpan.app.data.model.VaultStatusDto
import kotlinx.coroutines.async
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch

data class ProfileUiState(
    val subPage: ProfileSubPage = ProfileSubPage.NONE,
    val feedbackMessage: String? = null,
    // 离线缓存
    val offlineCapBytes: Long = 512L * 1024L * 1024L,
    val offlineUsedBytes: Long = 0L,
    val offlineItems: List<OfflineCacheItemDto> = emptyList(),
    val isLoadingOffline: Boolean = false,
    val isSyncingOffline: Boolean = false,
    val offlineError: String? = null,
    // 分享解析
    val directLinkOptIn: Boolean = false,
    val tempMounts: List<TempShareMountDto> = emptyList(),
    val shareInput: String = "",
    val sharePasscode: String = "",
    val selectedShareAccountId: String = "",
    val isParsingShare: Boolean = false,
    val isMutatingShare: Boolean = false,
    val shareError: String? = null,
    val shareDetected: DetectedShareDto? = null,
    val shareSessionId: String = "",
    val shareTitle: String = "",
    val shareAuthor: String = "",
    val shareEntries: List<ShareNodeDto> = emptyList(),
    val shareDirStack: List<Pair<String, String>> = listOf("0" to "根目录"),
    val selectedShareFids: Set<String> = emptySet(),
    val extractedDirectUrl: String? = null,
    val extractedDirectFileName: String = "",
    val pendingDirectLinkNode: ShareNodeDto? = null,
    val showDirectLinkRiskDialog: Boolean = false,
    // ROM 保活指引
    val matchedRomGuide: RomGuideDto? = null,
    val allRomGuides: List<RomGuideDto> = emptyList(),
    val selectedRomKey: String = "",
    val isLoadingRomGuides: Boolean = false,
    // 主密码保险箱弹窗
    val showMasterPasswordSheet: Boolean = false,
    val isSavingMasterPassword: Boolean = false,
    val masterPasswordError: String? = null
)

class ProfileViewModel(
    private val apiClient: RockPanApiClient,
    private val onVaultLocked: () -> Unit,
    private val onVaultStatusUpdated: (VaultStatusDto) -> Unit,
    private val onDrivesMutated: () -> Unit
) : ViewModel() {

    private val _state = MutableStateFlow(ProfileUiState())
    val state: StateFlow<ProfileUiState> = _state.asStateFlow()

    init {
        refreshOverview()
    }

    fun refreshOverview() {
        viewModelScope.launch {
            val (offline, share, guides) = coroutineScope {
                val oDef = async { runCatching { apiClient.listOfflineCache() }.getOrNull() }
                val sDef = async { runCatching { apiClient.getShareSettings() }.getOrNull() }
                val gDef = async {
                    runCatching {
                        apiClient.getRomGuides(
                            manufacturer = Build.MANUFACTURER.orEmpty(),
                            brand = Build.BRAND.orEmpty()
                        )
                    }.getOrNull()
                }
                Triple(oDef.await(), sDef.await(), gDef.await())
            }
            _state.update { st ->
                st.copy(
                    offlineCapBytes = offline?.capBytes ?: st.offlineCapBytes,
                    offlineUsedBytes = offline?.usedBytes ?: st.offlineUsedBytes,
                    offlineItems = offline?.items ?: st.offlineItems,
                    directLinkOptIn = share?.directLinkOptIn ?: st.directLinkOptIn,
                    tempMounts = share?.tempMounts ?: st.tempMounts,
                    matchedRomGuide = guides?.matched ?: st.matchedRomGuide,
                    allRomGuides = guides?.guides ?: st.allRomGuides,
                    selectedRomKey = st.selectedRomKey.ifBlank { guides?.matched?.vendorKey.orEmpty() }
                )
            }
        }
    }

    fun openSubPage(page: ProfileSubPage) {
        _state.update { it.copy(subPage = page) }
        when (page) {
            ProfileSubPage.OFFLINE_CACHE -> refreshOfflineCache()
            ProfileSubPage.SHARE_PARSER -> refreshShareSettings()
            ProfileSubPage.ROM_KEEPALIVE -> loadRomGuides()
            ProfileSubPage.NONE -> Unit
        }
    }

    fun consumeFeedback() {
        _state.update { it.copy(feedbackMessage = null) }
    }

    fun resetOnLock() {
        _state.update {
            it.copy(
                subPage = ProfileSubPage.NONE,
                showMasterPasswordSheet = false,
                showDirectLinkRiskDialog = false,
                pendingDirectLinkNode = null,
                masterPasswordError = null
            )
        }
    }

    // ---- 离线缓存 ----

    fun refreshOfflineCache() {
        viewModelScope.launch {
            _state.update { it.copy(isLoadingOffline = true, offlineError = null) }
            try {
                val res = apiClient.listOfflineCache()
                _state.update {
                    it.copy(
                        isLoadingOffline = false,
                        offlineCapBytes = res.capBytes,
                        offlineUsedBytes = res.usedBytes,
                        offlineItems = res.items
                    )
                }
            } catch (err: RockPanApiException) {
                if (handleVaultLock(err)) return@launch
                _state.update { it.copy(isLoadingOffline = false, offlineError = err.message) }
            } catch (err: Exception) {
                _state.update {
                    it.copy(isLoadingOffline = false, offlineError = err.message ?: "读取离线缓存失败")
                }
            }
        }
    }

    fun pinOfflineCacheFile(accountId: String, vfsPath: String) {
        viewModelScope.launch {
            try {
                apiClient.pinOfflineCache(accountId, vfsPath)
                postFeedback("已固定为离线缓存（可在「我的 → 星标离线缓存」同步）")
                refreshOfflineCache()
            } catch (err: RockPanApiException) {
                if (handleVaultLock(err)) return@launch
                postFeedback(err.message)
            } catch (err: Exception) {
                postFeedback(err.message ?: "固定离线缓存失败")
            }
        }
    }

    fun syncAllOfflineCache() {
        syncOfflineInternal(null)
    }

    fun syncOfflineCacheItem(itemId: String) {
        syncOfflineInternal(itemId)
    }

    private fun syncOfflineInternal(itemId: String?) {
        if (_state.value.isSyncingOffline) return
        viewModelScope.launch {
            _state.update { it.copy(isSyncingOffline = true) }
            try {
                val res = apiClient.syncOfflineCache(itemId)
                _state.update {
                    it.copy(
                        isSyncingOffline = false,
                        offlineUsedBytes = res.usedBytes,
                        feedbackMessage = buildString {
                            append("离线同步完成：")
                            append(res.synced)
                            append(" 项")
                            if (res.evicted > 0) append("（LRU 淘汰 ${res.evicted} 项）")
                        }
                    )
                }
                refreshOfflineCache()
            } catch (err: RockPanApiException) {
                if (handleVaultLock(err)) return@launch
                _state.update { it.copy(isSyncingOffline = false, feedbackMessage = err.message) }
            } catch (err: Exception) {
                _state.update {
                    it.copy(isSyncingOffline = false, feedbackMessage = err.message ?: "同步离线缓存失败")
                }
            }
        }
    }

    fun deleteOfflineCacheItem(itemId: String) {
        viewModelScope.launch {
            try {
                val res = apiClient.deleteOfflineCache(itemId)
                _state.update {
                    it.copy(
                        offlineUsedBytes = res.usedBytes,
                        offlineItems = it.offlineItems.filterNot { item -> item.id == itemId },
                        feedbackMessage = "已移除离线缓存"
                    )
                }
            } catch (err: RockPanApiException) {
                if (handleVaultLock(err)) return@launch
                postFeedback(err.message)
            } catch (err: Exception) {
                postFeedback(err.message ?: "移除失败")
            }
        }
    }

    // ---- 分享解析与临时挂载 ----

    fun refreshShareSettings() {
        viewModelScope.launch {
            try {
                val res = apiClient.getShareSettings()
                _state.update {
                    it.copy(
                        directLinkOptIn = res.directLinkOptIn,
                        tempMounts = res.tempMounts
                    )
                }
            } catch (err: RockPanApiException) {
                handleVaultLock(err)
            } catch (_: Exception) {
                // 保持当前状态
            }
        }
    }

    fun updateShareForm(transform: (ProfileUiState) -> ProfileUiState) {
        _state.update(transform)
    }

    fun parseShareRoot() {
        val st = _state.value
        val raw = st.shareInput.trim()
        if (raw.isEmpty()) {
            _state.update { it.copy(shareError = "请粘贴夸克 / UC 等网盘分享链接") }
            return
        }
        viewModelScope.launch {
            _state.update {
                it.copy(
                    isParsingShare = true,
                    shareError = null,
                    extractedDirectUrl = null,
                    selectedShareFids = emptySet()
                )
            }
            try {
                val res = apiClient.parseShareLink(
                    ShareParseRequest(
                        rawText = raw,
                        passcode = st.sharePasscode.trim(),
                        accountId = st.selectedShareAccountId.trim()
                    )
                )
                _state.update {
                    it.copy(
                        isParsingShare = false,
                        shareDetected = res.detected,
                        shareSessionId = res.sessionId,
                        shareTitle = res.title,
                        shareAuthor = res.author,
                        shareEntries = res.entries,
                        shareDirStack = listOf("0" to (res.title.ifBlank { "根目录" })),
                        shareError = if (!res.supported) {
                            res.detected?.notice?.ifBlank { "当前分享链接暂不支持直接解析" }
                                ?: "暂不支持该网盘分享链接"
                        } else {
                            null
                        }
                    )
                }
            } catch (err: RockPanApiException) {
                if (handleVaultLock(err)) return@launch
                _state.update { it.copy(isParsingShare = false, shareError = err.message) }
            } catch (err: Exception) {
                _state.update {
                    it.copy(isParsingShare = false, shareError = err.message ?: "解析分享链接失败")
                }
            }
        }
    }

    fun enterShareFolder(node: ShareNodeDto) {
        val st = _state.value
        if (!node.isDir || st.shareSessionId.isBlank()) return
        val parentDir = "/" + st.shareDirStack.drop(1).joinToString("/") { it.second }
        viewModelScope.launch {
            _state.update { it.copy(isParsingShare = true, shareError = null, selectedShareFids = emptySet()) }
            try {
                val res = apiClient.parseShareLink(
                    ShareParseRequest(
                        sessionId = st.shareSessionId,
                        parentFid = node.fid,
                        parentDir = parentDir
                    )
                )
                _state.update {
                    it.copy(
                        isParsingShare = false,
                        shareEntries = res.entries,
                        shareDirStack = it.shareDirStack + (node.fid to node.name)
                    )
                }
            } catch (err: RockPanApiException) {
                if (handleVaultLock(err)) return@launch
                _state.update { it.copy(isParsingShare = false, shareError = err.message) }
            } catch (err: Exception) {
                _state.update { it.copy(isParsingShare = false, shareError = err.message ?: "打开子目录失败") }
            }
        }
    }

    fun navigateShareUp() {
        val st = _state.value
        if (st.shareDirStack.size <= 1) return
        val nextStack = st.shareDirStack.dropLast(1)
        val targetFid = nextStack.last().first
        if (nextStack.size == 1) {
            parseShareRoot()
            return
        }
        val parentDir = "/" + nextStack.drop(1).joinToString("/") { it.second }
        viewModelScope.launch {
            _state.update { it.copy(isParsingShare = true, shareError = null, selectedShareFids = emptySet()) }
            try {
                val res = apiClient.parseShareLink(
                    ShareParseRequest(
                        sessionId = st.shareSessionId,
                        parentFid = targetFid,
                        parentDir = parentDir
                    )
                )
                _state.update {
                    it.copy(
                        isParsingShare = false,
                        shareEntries = res.entries,
                        shareDirStack = nextStack
                    )
                }
            } catch (err: RockPanApiException) {
                if (handleVaultLock(err)) return@launch
                _state.update { it.copy(isParsingShare = false, shareError = err.message) }
            } catch (err: Exception) {
                _state.update { it.copy(isParsingShare = false, shareError = err.message ?: "返回上一级失败") }
            }
        }
    }

    fun toggleShareFid(fid: String) {
        _state.update { st ->
            val next = if (fid in st.selectedShareFids) {
                st.selectedShareFids - fid
            } else {
                st.selectedShareFids + fid
            }
            st.copy(selectedShareFids = next)
        }
    }

    fun saveSelectedShareToCloud() {
        val st = _state.value
        if (st.shareSessionId.isBlank() || st.selectedShareFids.isEmpty()) {
            postFeedback("请先勾选需要转存的文件或目录")
            return
        }
        if (st.selectedShareAccountId.isBlank()) {
            postFeedback("请选择匹配的本机网盘账号用于转存")
            return
        }
        viewModelScope.launch {
            _state.update { it.copy(isMutatingShare = true) }
            try {
                val res = apiClient.saveShareToCloud(
                    ShareSaveRequest(
                        sessionId = st.shareSessionId,
                        accountId = st.selectedShareAccountId,
                        fids = st.selectedShareFids.toList()
                    )
                )
                _state.update {
                    it.copy(
                        isMutatingShare = false,
                        selectedShareFids = emptySet(),
                        feedbackMessage = if (res.ok) "已提交云端转存任务" else "转存请求已受理"
                    )
                }
            } catch (err: RockPanApiException) {
                if (handleVaultLock(err)) return@launch
                _state.update { it.copy(isMutatingShare = false, feedbackMessage = err.message) }
            } catch (err: Exception) {
                _state.update { it.copy(isMutatingShare = false, feedbackMessage = err.message ?: "转存失败") }
            }
        }
    }

    fun createTempShareMount() {
        val st = _state.value
        if (st.selectedShareAccountId.isBlank()) {
            postFeedback("请选择匹配的本机网盘账号用于临时挂载")
            return
        }
        viewModelScope.launch {
            _state.update { it.copy(isMutatingShare = true) }
            try {
                val meta = apiClient.createTempShareMount(
                    CreateTempShareMountRequest(
                        sessionId = st.shareSessionId,
                        rawText = st.shareInput.trim(),
                        passcode = st.sharePasscode.trim(),
                        accountId = st.selectedShareAccountId
                    )
                )
                _state.update {
                    it.copy(
                        isMutatingShare = false,
                        feedbackMessage = "已创建 7 天临时分享挂载：${meta.title.ifBlank { meta.shareId }}"
                    )
                }
                refreshShareSettings()
                onDrivesMutated()
            } catch (err: RockPanApiException) {
                if (handleVaultLock(err)) return@launch
                _state.update { it.copy(isMutatingShare = false, feedbackMessage = err.message) }
            } catch (err: Exception) {
                _state.update { it.copy(isMutatingShare = false, feedbackMessage = err.message ?: "临时挂载失败") }
            }
        }
    }

    fun requestDirectLink(node: ShareNodeDto) {
        val st = _state.value
        if (st.selectedShareAccountId.isBlank()) {
            postFeedback("请先选择匹配的本机网盘账号")
            return
        }
        if (!st.directLinkOptIn) {
            _state.update { it.copy(showDirectLinkRiskDialog = true, pendingDirectLinkNode = node) }
            return
        }
        fetchDirectLinkInternal(node)
    }

    fun dismissDirectLinkRiskDialog() {
        _state.update { it.copy(showDirectLinkRiskDialog = false, pendingDirectLinkNode = null) }
    }

    fun confirmDirectLinkRiskAndFetch() {
        val pending = _state.value.pendingDirectLinkNode
        _state.update { it.copy(showDirectLinkRiskDialog = false, pendingDirectLinkNode = null) }
        viewModelScope.launch {
            try {
                val res = apiClient.saveShareSettings(directLinkOptIn = true, confirmTosRisk = true)
                _state.update { it.copy(directLinkOptIn = res.directLinkOptIn) }
                if (pending != null) {
                    fetchDirectLinkInternal(pending)
                }
            } catch (err: RockPanApiException) {
                if (handleVaultLock(err)) return@launch
                postFeedback(err.message)
            } catch (err: Exception) {
                postFeedback(err.message ?: "开启免转存直链失败")
            }
        }
    }

    private fun fetchDirectLinkInternal(node: ShareNodeDto) {
        val st = _state.value
        viewModelScope.launch {
            _state.update { it.copy(isMutatingShare = true) }
            try {
                val res = apiClient.getShareDirectLink(
                    ShareDirectLinkRequest(
                        sessionId = st.shareSessionId,
                        accountId = st.selectedShareAccountId,
                        fid = node.fid
                    )
                )
                _state.update {
                    it.copy(
                        isMutatingShare = false,
                        extractedDirectUrl = res.export.url,
                        extractedDirectFileName = res.export.fileName.ifBlank { node.name }
                    )
                }
            } catch (err: RockPanApiException) {
                if (handleVaultLock(err)) return@launch
                _state.update { it.copy(isMutatingShare = false, feedbackMessage = err.message) }
            } catch (err: Exception) {
                _state.update { it.copy(isMutatingShare = false, feedbackMessage = err.message ?: "提取直链失败") }
            }
        }
    }

    fun clearExtractedDirectUrl() {
        _state.update { it.copy(extractedDirectUrl = null, extractedDirectFileName = "") }
    }

    fun deleteTempShareMount(id: String) {
        viewModelScope.launch {
            try {
                apiClient.deleteTempShareMount(id)
                _state.update {
                    it.copy(
                        tempMounts = it.tempMounts.filterNot { m -> m.id == id },
                        feedbackMessage = "已卸载临时分享挂载"
                    )
                }
                onDrivesMutated()
            } catch (err: RockPanApiException) {
                if (handleVaultLock(err)) return@launch
                postFeedback(err.message)
            } catch (err: Exception) {
                postFeedback(err.message ?: "卸载临时挂载失败")
            }
        }
    }

    // ---- ROM 后台保活指引 ----

    fun loadRomGuides() {
        viewModelScope.launch {
            _state.update { it.copy(isLoadingRomGuides = true) }
            try {
                val res = apiClient.getRomGuides(
                    manufacturer = Build.MANUFACTURER.orEmpty(),
                    brand = Build.BRAND.orEmpty()
                )
                _state.update {
                    it.copy(
                        isLoadingRomGuides = false,
                        matchedRomGuide = res.matched,
                        allRomGuides = res.guides,
                        selectedRomKey = it.selectedRomKey.ifBlank { res.matched.vendorKey }
                    )
                }
            } catch (err: RockPanApiException) {
                if (handleVaultLock(err)) return@launch
                _state.update { it.copy(isLoadingRomGuides = false, feedbackMessage = err.message) }
            } catch (err: Exception) {
                _state.update {
                    it.copy(isLoadingRomGuides = false, feedbackMessage = err.message ?: "读取保活指引失败")
                }
            }
        }
    }

    fun selectRomGuide(vendorKey: String) {
        _state.update { it.copy(selectedRomKey = vendorKey) }
    }

    // ---- 保险箱主密码管理 ----

    fun setShowMasterPasswordSheet(show: Boolean) {
        _state.update { it.copy(showMasterPasswordSheet = show, masterPasswordError = null) }
    }

    fun submitMasterPassword(
        action: String,
        currentPwd: String,
        newPwd: String,
        confirmPwd: String
    ) {
        val errMsg = validateMasterPasswordInput(action, currentPwd, newPwd, confirmPwd)
        if (errMsg != null) {
            _state.update { it.copy(masterPasswordError = errMsg) }
            return
        }
        viewModelScope.launch {
            _state.update { it.copy(isSavingMasterPassword = true, masterPasswordError = null) }
            try {
                val status = apiClient.updateVaultMasterPassword(
                    VaultMasterPasswordRequest(
                        action = action,
                        currentPassword = currentPwd,
                        newPassword = newPwd
                    )
                )
                onVaultStatusUpdated(status)
                val tip = when (action) {
                    "enable" -> "已开启保险箱主密码保护"
                    "change" -> "主密码已更新"
                    else -> "已关闭主密码保护"
                }
                _state.update {
                    it.copy(
                        isSavingMasterPassword = false,
                        showMasterPasswordSheet = false,
                        masterPasswordError = null,
                        feedbackMessage = tip
                    )
                }
            } catch (err: RockPanApiException) {
                if (handleVaultLock(err)) return@launch
                _state.update { it.copy(isSavingMasterPassword = false, masterPasswordError = err.message) }
            } catch (err: Exception) {
                _state.update {
                    it.copy(isSavingMasterPassword = false, masterPasswordError = err.message ?: "更新主密码失败")
                }
            }
        }
    }

    private fun postFeedback(msg: String) {
        _state.update { it.copy(feedbackMessage = msg) }
    }

    private fun handleVaultLock(err: RockPanApiException): Boolean {
        if (!err.isVaultLocked) return false
        resetOnLock()
        onVaultLocked()
        return true
    }

    companion object {
        fun factory(
            apiClient: RockPanApiClient,
            onVaultLocked: () -> Unit,
            onVaultStatusUpdated: (VaultStatusDto) -> Unit,
            onDrivesMutated: () -> Unit
        ): ViewModelProvider.Factory = object : ViewModelProvider.Factory {
            @Suppress("UNCHECKED_CAST")
            override fun <T : ViewModel> create(modelClass: Class<T>): T {
                return ProfileViewModel(
                    apiClient = apiClient,
                    onVaultLocked = onVaultLocked,
                    onVaultStatusUpdated = onVaultStatusUpdated,
                    onDrivesMutated = onDrivesMutated
                ) as T
            }
        }
    }
}
