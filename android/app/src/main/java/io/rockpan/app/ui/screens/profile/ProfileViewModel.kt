package io.rockpan.app.ui.screens.profile

import android.os.Build
import androidx.lifecycle.ViewModel
import androidx.lifecycle.ViewModelProvider
import androidx.lifecycle.viewModelScope
import io.rockpan.app.data.api.RockPanApiClient
import io.rockpan.app.data.api.RockPanApiException
import io.rockpan.app.data.model.CreatePairQrRequest
import io.rockpan.app.data.model.CreatePairQrResponseDto
import io.rockpan.app.data.model.CreateTempShareMountRequest
import io.rockpan.app.data.model.DetectedShareDto
import io.rockpan.app.data.model.GlobalProxySettingsDto
import io.rockpan.app.data.model.GlobalProxyUpdateRequest
import io.rockpan.app.data.model.ImportPairQrRequest
import io.rockpan.app.data.model.OfflineCacheItemDto
import io.rockpan.app.data.model.OpLogItemDto
import io.rockpan.app.data.model.PairedPeerDto
import io.rockpan.app.data.model.PatchDriveSettingsRequest
import io.rockpan.app.data.model.ProxyTestRequest
import io.rockpan.app.data.model.ProxyTestResponseDto
import io.rockpan.app.data.model.RomGuideDto
import io.rockpan.app.data.model.ShareDirectLinkRequest
import io.rockpan.app.data.model.ShareNodeDto
import io.rockpan.app.data.model.ShareParseRequest
import io.rockpan.app.data.model.ShareSaveRequest
import io.rockpan.app.data.model.TempShareMountDto
import io.rockpan.app.data.model.UpdateCheckResultDto
import io.rockpan.app.data.model.UpdateSettingsDto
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
    val subPageBackStack: List<ProfileSubPage> = emptyList(),
    val openedFromToolbox: Boolean = false,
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
    val masterPasswordError: String? = null,
    // 局域网配对 (A2-04)
    val lanCandidates: List<String> = emptyList(),
    val lanNotice: String = "",
    val pairedPeers: List<PairedPeerDto> = emptyList(),
    val pairInputText: String = "",
    val pairImportReadOnly: Boolean = true,
    val createdPairQr: CreatePairQrResponseDto? = null,
    val isLoadingPairing: Boolean = false,
    val isMutatingPair: Boolean = false,
    val pairError: String? = null,
    // 全局代理、删除门控与单盘高级设置 (A2-04)
    val globalProxy: GlobalProxySettingsDto? = null,
    val proxyTestResult: ProxyTestResponseDto? = null,
    val isTestingProxy: Boolean = false,
    val isSavingProxy: Boolean = false,
    val vfsAllowDelete: Boolean = false,
    val isSavingDriveSettings: Boolean = false,
    // 操作日志与失败重试 (A2-04)
    val opLogs: List<OpLogItemDto> = emptyList(),
    val opLogsTotal: Int = 0,
    val opLogsStatusFilter: String = "",
    val isLoadingOpLogs: Boolean = false,
    val retryingOpLogId: Long? = null,
    // 应用更新检测 (A2-04)
    val updateSettings: UpdateSettingsDto? = null,
    val updateCheckResult: UpdateCheckResultDto? = null,
    val isCheckingUpdate: Boolean = false,
    val updateError: String? = null,
    // 目录差异对比、双向同步与单向备份 (A3-01~A3-03)
    val syncPairsCount: Int = 0,
    val backupJobsCount: Int = 0,
    val initialDiffCloudTarget: Pair<String, String>? = null,
    // 高级整理与迁移工具 (A3-04~A3-08)
    val autoRulesCount: Int = 0,
    val unionPoolsCount: Int = 0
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
            val (peers, vfsSet, updSet, proxySet) = coroutineScope {
                val pDef = async { runCatching { apiClient.listPairedPeers() }.getOrNull() }
                val vDef = async { runCatching { apiClient.getVfsSettings() }.getOrNull() }
                val uDef = async { runCatching { apiClient.getUpdateSettings() }.getOrNull() }
                val pxDef = async { runCatching { apiClient.getGlobalProxySettings() }.getOrNull() }
                ProfileQuad(pDef.await(), vDef.await(), uDef.await(), pxDef.await())
            }
            val (syncPairs, backupJobs, autoRules, unionPools) = coroutineScope {
                val spDef = async { runCatching { apiClient.listSyncPairs() }.getOrNull() }
                val bkDef = async { runCatching { apiClient.listBackupJobs() }.getOrNull() }
                val arDef = async { runCatching { apiClient.listAutoRules() }.getOrNull() }
                val upDef = async { runCatching { apiClient.listUnionPools() }.getOrNull() }
                ProfileQuad(spDef.await(), bkDef.await(), arDef.await(), upDef.await())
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
                    selectedRomKey = st.selectedRomKey.ifBlank { guides?.matched?.vendorKey.orEmpty() },
                    pairedPeers = peers?.peers ?: st.pairedPeers,
                    vfsAllowDelete = vfsSet?.allowDelete ?: st.vfsAllowDelete,
                    updateSettings = updSet ?: st.updateSettings,
                    globalProxy = proxySet ?: st.globalProxy,
                    syncPairsCount = syncPairs?.pairs?.size ?: st.syncPairsCount,
                    backupJobsCount = backupJobs?.jobs?.size ?: st.backupJobsCount,
                    autoRulesCount = autoRules?.rules?.size ?: st.autoRulesCount,
                    unionPoolsCount = unionPools?.pools?.size ?: st.unionPoolsCount
                )
            }
        }
    }

    fun openSubPage(page: ProfileSubPage, fromToolbox: Boolean = false) {
        val nextNav = ProfileSubPageNavState(
            current = _state.value.subPage,
            backStack = _state.value.subPageBackStack,
            openedFromToolbox = _state.value.openedFromToolbox
        ).open(page = page, fromToolbox = fromToolbox)
        applySubPageNavigation(nextNav)
    }

    /**
     * 从当前子页跨跳到另一个子页（例如 回收站 / 去重清理 -> 删除保护设置），
     * 将当前子页压入返回栈并保留工具箱来源，确保返回层级逐级回退。
     */
    fun pushSubPage(page: ProfileSubPage) {
        val nextNav = ProfileSubPageNavState(
            current = _state.value.subPage,
            backStack = _state.value.subPageBackStack,
            openedFromToolbox = _state.value.openedFromToolbox
        ).push(page)
        applySubPageNavigation(nextNav)
    }

    fun navigateBackSubPage() {
        val nextNav = ProfileSubPageNavState(
            current = _state.value.subPage,
            backStack = _state.value.subPageBackStack,
            openedFromToolbox = _state.value.openedFromToolbox
        ).pop()
        applySubPageNavigation(nextNav)
    }

    private fun applySubPageNavigation(nav: ProfileSubPageNavState) {
        _state.update {
            it.copy(
                subPage = nav.current,
                subPageBackStack = nav.backStack,
                openedFromToolbox = nav.openedFromToolbox
            )
        }
        when (nav.current) {
            ProfileSubPage.OFFLINE_CACHE -> refreshOfflineCache()
            ProfileSubPage.SHARE_PARSER -> refreshShareSettings()
            ProfileSubPage.ROM_KEEPALIVE -> loadRomGuides()
            ProfileSubPage.LAN_PAIRING -> refreshPairing()
            ProfileSubPage.PROXY_AND_DRIVES -> refreshProxyAndVfsSettings()
            ProfileSubPage.OP_LOGS -> refreshOpLogs(_state.value.opLogsStatusFilter)
            ProfileSubPage.ADVANCED_TOOLBOX,
            ProfileSubPage.TRASH_CENTER,
            ProfileSubPage.FOLDER_DIFF,
            ProfileSubPage.TWO_WAY_SYNC,
            ProfileSubPage.ONE_WAY_BACKUP,
            ProfileSubPage.DEDUPE_CLEANUP,
            ProfileSubPage.AUTO_RULES,
            ProfileSubPage.UNION_POOLS,
            ProfileSubPage.MIGRATION_BACKUP,
            ProfileSubPage.SYNC_MOUNT,
            ProfileSubPage.LOCAL_MOUNT,
            ProfileSubPage.NONE -> Unit
        }
    }

    fun openFolderDiffWithCloud(driveId: String, relDir: String) {
        _state.update {
            it.copy(
                subPage = ProfileSubPage.FOLDER_DIFF,
                subPageBackStack = emptyList(),
                openedFromToolbox = false,
                initialDiffCloudTarget = driveId to relDir.ifBlank { "/" }
            )
        }
    }

    fun consumeInitialDiffTarget() {
        _state.update { it.copy(initialDiffCloudTarget = null) }
    }

    fun consumeFeedback() {
        _state.update { it.copy(feedbackMessage = null) }
    }

    fun resetOnLock() {
        _state.update {
            it.copy(
                subPage = ProfileSubPage.NONE,
                subPageBackStack = emptyList(),
                openedFromToolbox = false,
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
        confirmPwd: String,
        onPasswordInvalidated: () -> Unit = {}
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
                if (action.equals("change", ignoreCase = true) || action.equals("disable", ignoreCase = true)) {
                    onPasswordInvalidated()
                }
                onVaultStatusUpdated(status)
                val tip = when (action) {
                    "enable" -> "已开启保险箱主密码保护"
                    "change" -> "主密码已更新（如曾启用生物识别请重新开启）"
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

    fun verifyMasterPasswordForBiometric(
        currentPwd: String,
        onVerified: () -> Unit,
        onError: (String) -> Unit
    ) {
        if (currentPwd.isEmpty()) {
            onError("请输入当前主密码以开启生物识别解锁")
            return
        }
        viewModelScope.launch {
            try {
                apiClient.updateVaultMasterPassword(
                    VaultMasterPasswordRequest(
                        action = "verify",
                        currentPassword = currentPwd,
                        newPassword = ""
                    )
                )
                onVerified()
            } catch (err: RockPanApiException) {
                if (handleVaultLock(err)) return@launch
                onError(err.message)
            } catch (err: Exception) {
                onError(err.message ?: "主密码验证失败")
            }
        }
    }

    // ---- 局域网跨端配对 (A2-04) ----

    fun refreshPairing() {
        viewModelScope.launch {
            _state.update { it.copy(isLoadingPairing = true, pairError = null) }
            try {
                val (cands, peers) = coroutineScope {
                    val cDef = async { runCatching { apiClient.listLanCandidates() }.getOrNull() }
                    val pDef = async { apiClient.listPairedPeers() }
                    cDef.await() to pDef.await()
                }
                _state.update { st ->
                    st.copy(
                        isLoadingPairing = false,
                        lanCandidates = cands?.candidates ?: st.lanCandidates,
                        lanNotice = cands?.lanNotice ?: st.lanNotice,
                        pairedPeers = peers.peers
                    )
                }
            } catch (err: RockPanApiException) {
                if (handleVaultLock(err)) return@launch
                _state.update { it.copy(isLoadingPairing = false, pairError = err.message) }
            } catch (err: Exception) {
                _state.update { it.copy(isLoadingPairing = false, pairError = err.message ?: "读取配对信息失败") }
            }
        }
    }

    fun receivePendingPairUri(uri: String) {
        _state.update {
            it.copy(
                subPage = ProfileSubPage.LAN_PAIRING,
                pairInputText = uri.trim(),
                pairError = null
            )
        }
        refreshPairing()
    }

    fun updatePairInput(text: String) {
        _state.update { it.copy(pairInputText = text, pairError = null) }
    }

    fun updatePairImportReadOnly(readOnly: Boolean) {
        _state.update { it.copy(pairImportReadOnly = readOnly) }
    }

    fun importPairUri() {
        val raw = _state.value.pairInputText.trim()
        if (raw.isEmpty()) {
            _state.update { it.copy(pairError = "请粘贴桌面端生成的 rockpan://pair 配对链接") }
            return
        }
        viewModelScope.launch {
            _state.update { it.copy(isMutatingPair = true, pairError = null) }
            try {
                val res = apiClient.importPairQr(
                    ImportPairQrRequest(qrText = raw, readOnly = _state.value.pairImportReadOnly)
                )
                val peer = res.peer
                val tip = if (peer.mounted) {
                    "已配对并挂载「${peer.label.ifBlank { peer.davUrl }}」"
                } else {
                    "已保存配对「${peer.label.ifBlank { peer.davUrl }}」${if (peer.mountError.isNotBlank()) "（${peer.mountError}）" else ""}"
                }
                _state.update {
                    it.copy(
                        isMutatingPair = false,
                        pairInputText = "",
                        feedbackMessage = tip
                    )
                }
                refreshPairing()
                onDrivesMutated()
            } catch (err: RockPanApiException) {
                if (handleVaultLock(err)) return@launch
                _state.update { it.copy(isMutatingPair = false, pairError = err.message) }
            } catch (err: Exception) {
                _state.update { it.copy(isMutatingPair = false, pairError = err.message ?: "导入配对链接失败") }
            }
        }
    }

    fun generatePairQr(targetUrl: String, label: String, readOnly: Boolean) {
        viewModelScope.launch {
            _state.update { it.copy(isMutatingPair = true, pairError = null) }
            try {
                val qr = apiClient.createPairQr(
                    CreatePairQrRequest(
                        targetUrl = targetUrl.trim(),
                        label = label.trim(),
                        ttlMinutes = 15,
                        readOnly = readOnly
                    )
                )
                _state.update {
                    it.copy(
                        isMutatingPair = false,
                        createdPairQr = qr,
                        feedbackMessage = "已生成 15 分钟有效的局域网配对二维码"
                    )
                }
            } catch (err: RockPanApiException) {
                if (handleVaultLock(err)) return@launch
                _state.update { it.copy(isMutatingPair = false, pairError = err.message) }
            } catch (err: Exception) {
                _state.update { it.copy(isMutatingPair = false, pairError = err.message ?: "生成配对二维码失败") }
            }
        }
    }

    fun deletePairedPeer(id: String) {
        viewModelScope.launch {
            _state.update { it.copy(isMutatingPair = true, pairError = null) }
            try {
                apiClient.deletePairedPeer(id)
                _state.update {
                    it.copy(
                        isMutatingPair = false,
                        pairedPeers = it.pairedPeers.filterNot { p -> p.id == id },
                        feedbackMessage = "已解除局域网配对"
                    )
                }
                onDrivesMutated()
            } catch (err: RockPanApiException) {
                if (handleVaultLock(err)) return@launch
                _state.update { it.copy(isMutatingPair = false, pairError = err.message) }
            } catch (err: Exception) {
                _state.update { it.copy(isMutatingPair = false, pairError = err.message ?: "解除配对失败") }
            }
        }
    }

    // ---- 全局代理、删除门控与单盘设置 (A2-04) ----

    fun refreshProxyAndVfsSettings() {
        viewModelScope.launch {
            try {
                val (proxy, vfs) = coroutineScope {
                    val pDef = async { apiClient.getGlobalProxySettings() }
                    val vDef = async { apiClient.getVfsSettings() }
                    pDef.await() to vDef.await()
                }
                _state.update { it.copy(globalProxy = proxy, vfsAllowDelete = vfs.allowDelete) }
            } catch (err: RockPanApiException) {
                if (handleVaultLock(err)) return@launch
                postFeedback(err.message)
            } catch (err: Exception) {
                postFeedback(err.message ?: "读取代理与安全设置失败")
            }
        }
    }

    fun saveGlobalProxy(req: GlobalProxyUpdateRequest, onSaved: () -> Unit = {}) {
        viewModelScope.launch {
            _state.update { it.copy(isSavingProxy = true) }
            try {
                val dto = apiClient.saveGlobalProxySettings(req)
                _state.update {
                    it.copy(
                        isSavingProxy = false,
                        globalProxy = dto,
                        feedbackMessage = "全局代理设置已保存"
                    )
                }
                onSaved()
                onDrivesMutated()
            } catch (err: RockPanApiException) {
                if (handleVaultLock(err)) return@launch
                _state.update { it.copy(isSavingProxy = false, feedbackMessage = err.message) }
            } catch (err: Exception) {
                _state.update { it.copy(isSavingProxy = false, feedbackMessage = err.message ?: "保存代理设置失败") }
            }
        }
    }

    fun testGlobalProxy(req: ProxyTestRequest) {
        viewModelScope.launch {
            _state.update { it.copy(isTestingProxy = true, proxyTestResult = null) }
            try {
                val res = apiClient.testGlobalProxySettings(req)
                _state.update { it.copy(isTestingProxy = false, proxyTestResult = res) }
            } catch (err: RockPanApiException) {
                if (handleVaultLock(err)) return@launch
                _state.update { it.copy(isTestingProxy = false, feedbackMessage = err.message) }
            } catch (err: Exception) {
                _state.update { it.copy(isTestingProxy = false, feedbackMessage = err.message ?: "测试代理失败") }
            }
        }
    }

    fun toggleVfsAllowDelete(allow: Boolean) {
        viewModelScope.launch {
            try {
                val res = apiClient.setVfsSettings(allow)
                _state.update {
                    it.copy(
                        vfsAllowDelete = res.allowDelete,
                        feedbackMessage = if (res.allowDelete) "已开启全局云端删除权限" else "已关闭全局云端删除权限（防误删已生效）"
                    )
                }
                onDrivesMutated()
            } catch (err: RockPanApiException) {
                if (handleVaultLock(err)) return@launch
                postFeedback(err.message)
            } catch (err: Exception) {
                postFeedback(err.message ?: "更新删除保护开关失败")
            }
        }
    }

    fun patchDriveSettings(driveId: String, req: PatchDriveSettingsRequest, onSuccess: () -> Unit = {}) {
        viewModelScope.launch {
            _state.update { it.copy(isSavingDriveSettings = true) }
            try {
                apiClient.patchDriveSettings(driveId, req)
                _state.update {
                    it.copy(
                        isSavingDriveSettings = false,
                        feedbackMessage = "网盘高级设置已生效"
                    )
                }
                onSuccess()
                onDrivesMutated()
                refreshProxyAndVfsSettings()
            } catch (err: RockPanApiException) {
                if (handleVaultLock(err)) return@launch
                _state.update { it.copy(isSavingDriveSettings = false, feedbackMessage = err.message) }
            } catch (err: Exception) {
                _state.update { it.copy(isSavingDriveSettings = false, feedbackMessage = err.message ?: "保存网盘设置失败") }
            }
        }
    }

    // ---- 操作日志与失败重试 (A2-04) ----

    fun refreshOpLogs(statusFilter: String = _state.value.opLogsStatusFilter) {
        viewModelScope.launch {
            _state.update { it.copy(isLoadingOpLogs = true, opLogsStatusFilter = statusFilter) }
            try {
                val res = apiClient.listOpLogs(status = statusFilter, limit = 50, offset = 0)
                _state.update {
                    it.copy(
                        isLoadingOpLogs = false,
                        opLogs = res.items,
                        opLogsTotal = res.total
                    )
                }
            } catch (err: RockPanApiException) {
                if (handleVaultLock(err)) return@launch
                _state.update { it.copy(isLoadingOpLogs = false, feedbackMessage = err.message) }
            } catch (err: Exception) {
                _state.update { it.copy(isLoadingOpLogs = false, feedbackMessage = err.message ?: "读取操作日志失败") }
            }
        }
    }

    fun loadMoreOpLogs() {
        val st = _state.value
        if (st.isLoadingOpLogs || st.opLogs.size >= st.opLogsTotal) return
        viewModelScope.launch {
            _state.update { it.copy(isLoadingOpLogs = true) }
            try {
                val res = apiClient.listOpLogs(
                    status = st.opLogsStatusFilter,
                    limit = 50,
                    offset = st.opLogs.size
                )
                _state.update {
                    it.copy(
                        isLoadingOpLogs = false,
                        opLogs = it.opLogs + res.items,
                        opLogsTotal = res.total
                    )
                }
            } catch (err: RockPanApiException) {
                if (handleVaultLock(err)) return@launch
                _state.update { it.copy(isLoadingOpLogs = false, feedbackMessage = err.message) }
            } catch (err: Exception) {
                _state.update { it.copy(isLoadingOpLogs = false, feedbackMessage = err.message ?: "加载更多日志失败") }
            }
        }
    }

    fun retryOpLog(id: Long) {
        viewModelScope.launch {
            _state.update { it.copy(retryingOpLogId = id) }
            try {
                val res = apiClient.retryOpLog(id)
                _state.update { st ->
                    val updatedList = st.opLogs.map { if (it.id == id) res.item else it }
                    st.copy(
                        retryingOpLogId = null,
                        opLogs = updatedList,
                        feedbackMessage = if (res.ok) "重试成功" else "重试失败：${res.error.ifBlank { res.item.errMsg }}"
                    )
                }
                if (res.ok) onDrivesMutated()
            } catch (err: RockPanApiException) {
                if (handleVaultLock(err)) return@launch
                _state.update { it.copy(retryingOpLogId = null, feedbackMessage = err.message) }
            } catch (err: Exception) {
                _state.update { it.copy(retryingOpLogId = null, feedbackMessage = err.message ?: "重试操作失败") }
            }
        }
    }

    // ---- 版本更新检查 (A2-04) ----

    fun checkAppUpdates() {
        if (_state.value.isCheckingUpdate) return
        viewModelScope.launch {
            _state.update { it.copy(isCheckingUpdate = true, updateError = null) }
            try {
                val res = apiClient.checkForUpdates()
                _state.update {
                    it.copy(
                        isCheckingUpdate = false,
                        updateCheckResult = res,
                        feedbackMessage = if (res.hasUpdate) {
                            "发现新版本 ${res.latestVersion}"
                        } else {
                            res.message.ifBlank { "当前已是最新版本" }
                        }
                    )
                }
            } catch (err: RockPanApiException) {
                if (handleVaultLock(err)) return@launch
                _state.update { it.copy(isCheckingUpdate = false, updateError = err.message) }
            } catch (err: Exception) {
                _state.update { it.copy(isCheckingUpdate = false, updateError = err.message ?: "检查更新失败") }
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

private data class ProfileQuad<A, B, C, D>(
    val first: A,
    val second: B,
    val third: C,
    val fourth: D
)
