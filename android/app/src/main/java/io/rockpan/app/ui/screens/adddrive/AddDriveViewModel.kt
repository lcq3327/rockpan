package io.rockpan.app.ui.screens.adddrive

import androidx.lifecycle.ViewModel
import androidx.lifecycle.ViewModelProvider
import androidx.lifecycle.viewModelScope
import io.rockpan.app.data.api.RockPanApiClient
import io.rockpan.app.data.api.RockPanApiException
import io.rockpan.app.data.model.CreateAccountRequest
import io.rockpan.app.data.model.DriveConnectProviderDto
import io.rockpan.app.data.model.DriveConnectSessionDto
import io.rockpan.app.data.model.DriveConnectStartRequest
import io.rockpan.app.data.model.DriveConnectVerifyRequest
import io.rockpan.app.data.model.MigrationImportSummaryDto
import io.rockpan.app.data.model.OAuthAppSaveRequest
import io.rockpan.app.data.model.OAuthAppStatusDto
import kotlinx.coroutines.Job
import kotlinx.coroutines.async
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.MutableSharedFlow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.SharedFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asSharedFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.isActive
import kotlinx.coroutines.launch

data class ConnectedDriveResult(
    val accountId: String,
    val driver: String,
    val driverName: String,
    val mountedLetter: String = ""
)

data class AddDriveUiState(
    val isLoadingCatalog: Boolean = true,
    val primaryProviders: List<DriveConnectProviderDto> = emptyList(),
    val extendedProviders: List<DriveConnectProviderDto> = emptyList(),
    val oauthApps: List<OAuthAppStatusDto> = emptyList(),
    val showExtended: Boolean = false,
    val selectedProvider: DriveConnectProviderDto? = null,
    val activeMethod: String = "",
    val session: DriveConnectSessionDto? = null,
    val isBusy: Boolean = false,
    val isSavingOAuth: Boolean = false,
    val isDetectingProxy: Boolean = false,
    val isImportingBackup: Boolean = false,
    val importBackupSummary: MigrationImportSummaryDto? = null,
    val showOAuthEditor: Boolean = false,
    val showOAuthFallbackBox: Boolean = false,
    val showOptionalConfig: Boolean = false,
    val errorMessage: String? = null,
    val infoMessage: String? = null,
    val dirCheckHint: String = "",
    val dirCheckValid: Boolean? = null,
    val connectedResult: ConnectedDriveResult? = null,
    // 通用与登录表单
    val label: String = "",
    val rootDir: String = "/",
    val useProxy: Boolean = false,
    val proxy: String = "",
    val enableBackup: Boolean = true,
    val phoneOrUser: String = "",
    val password: String = "",
    val smsCode: String = "",
    val pastedCallback: String = "",
    val manualPayload: String = "",
    val oauthClientId: String = "",
    val oauthClientSecret: String = "",
    val pikPakPlatform: String = "android",
    val oneDriveRegion: String = "global",
    // S3
    val s3Endpoint: String = "",
    val s3Bucket: String = "",
    val s3Region: String = "us-east-1",
    val s3AccessKeyId: String = "",
    val s3SecretAccessKey: String = "",
    val s3SessionToken: String = "",
    val s3CustomHost: String = "",
    val s3ListVersion: String = "v2",
    val s3ForcePathStyle: Boolean = false,
    // OneDrive 手动凭据
    val odClientId: String = "",
    val odClientSecret: String = "",
    val odRefreshToken: String = "",
    val odRedirectUri: String = "http://localhost",
    val odIsSharepoint: Boolean = false,
    val odSiteId: String = "",
    // WebDAV
    val webDavAddress: String = "",
    val webDavUsername: String = "",
    val webDavPassword: String = "",
    val webDavVendor: String = "other"
) {
    val currentOAuthApp: OAuthAppStatusDto?
        get() {
            val drv = selectedProvider?.driver ?: return null
            return oauthApps.find { it.driver == drv }
        }

    val needsOAuthBeforeConnect: Boolean
        get() {
            val prov = selectedProvider ?: return false
            return needsOAuthConfigBeforeConnect(prov, activeMethod, currentOAuthApp)
        }
}

class AddDriveViewModel(
    private val apiClient: RockPanApiClient,
    private val onVaultLocked: () -> Unit
) : ViewModel() {

    private val _state = MutableStateFlow(AddDriveUiState())
    val state: StateFlow<AddDriveUiState> = _state.asStateFlow()

    private val _launchWebViewEvents = MutableSharedFlow<DriveConnectSessionDto>(extraBufferCapacity = 2)
    val launchWebViewEvents: SharedFlow<DriveConnectSessionDto> = _launchWebViewEvents.asSharedFlow()

    private var pollJob: Job? = null
    private var launchedConnectId: String = ""

    init {
        loadCatalog()
    }

    fun loadCatalog() {
        viewModelScope.launch {
            _state.update { it.copy(isLoadingCatalog = true, errorMessage = null) }
            try {
                val (catalog, oauthList) = coroutineScope {
                    val catDef = async { apiClient.getDriveConnectCatalog(client = "android") }
                    val appsDef = async { runCatching { apiClient.listOAuthApps() }.getOrNull() }
                    catDef.await() to appsDef.await()?.apps.orEmpty()
                }
                _state.update {
                    it.copy(
                        isLoadingCatalog = false,
                        primaryProviders = catalog.primary,
                        extendedProviders = mergeExtendedProvidersWithWebDav(catalog.extended),
                        oauthApps = oauthList
                    )
                }
            } catch (err: RockPanApiException) {
                if (handleVaultLockIfNeeded(err)) return@launch
                _state.update { it.copy(isLoadingCatalog = false, errorMessage = err.message) }
            } catch (err: Exception) {
                _state.update {
                    it.copy(isLoadingCatalog = false, errorMessage = err.message ?: "加载网盘支持列表失败")
                }
            }
        }
    }

    fun toggleExtendedExpanded() {
        _state.update { it.copy(showExtended = !it.showExtended) }
    }

    fun toggleOptionalConfig() {
        _state.update { it.copy(showOptionalConfig = !it.showOptionalConfig) }
    }

    fun toggleOAuthEditor() {
        _state.update { it.copy(showOAuthEditor = !it.showOAuthEditor) }
    }

    fun toggleOAuthFallbackBox() {
        _state.update { it.copy(showOAuthFallbackBox = !it.showOAuthFallbackBox) }
    }

    fun updateForm(transform: (AddDriveUiState) -> AddDriveUiState) {
        _state.update(transform)
    }

    fun clearMessages() {
        _state.update { it.copy(errorMessage = null, infoMessage = null) }
    }

    fun backToPicker() {
        stopPolling()
        launchedConnectId = ""
        _state.update { st ->
            clearSensitiveFields(st).copy(
                selectedProvider = null,
                activeMethod = "",
                session = null,
                isBusy = false,
                showOAuthEditor = false,
                showOAuthFallbackBox = false,
                showOptionalConfig = false,
                errorMessage = null,
                infoMessage = null,
                dirCheckHint = "",
                dirCheckValid = null
            )
        }
    }

    fun selectProvider(provider: DriveConnectProviderDto) {
        stopPolling()
        launchedConnectId = ""
        val oauthApp = _state.value.oauthApps.find { it.driver == provider.driver }
        val needOAuth = needsOAuthConfigBeforeConnect(provider, provider.primaryMethod, oauthApp)
        _state.update { st ->
            clearSensitiveFields(st).copy(
                selectedProvider = provider,
                activeMethod = provider.primaryMethod,
                session = null,
                isBusy = false,
                showOAuthEditor = needOAuth,
                showOAuthFallbackBox = false,
                showOptionalConfig = false,
                errorMessage = null,
                infoMessage = null,
                dirCheckHint = "",
                dirCheckValid = null,
                label = "",
                rootDir = "/",
                useProxy = false,
                proxy = "",
                enableBackup = true
            )
        }
        if (!needOAuth && isInteractiveAutoStartMethod(provider.primaryMethod)) {
            startInteractiveFlow()
        }
    }

    fun switchMethod(method: String) {
        val prov = _state.value.selectedProvider ?: return
        if (method == _state.value.activeMethod && _state.value.session != null) return
        stopPolling()
        launchedConnectId = ""
        val needOAuth = needsOAuthConfigBeforeConnect(prov, method, _state.value.currentOAuthApp)
        _state.update {
            it.copy(
                activeMethod = method,
                session = null,
                errorMessage = null,
                infoMessage = null,
                smsCode = "",
                pastedCallback = "",
                showOAuthEditor = needOAuth,
                showOAuthFallbackBox = false
            )
        }
        if (!needOAuth && isInteractiveAutoStartMethod(method)) {
            startInteractiveFlow()
        }
    }

    fun onOneDriveRegionChanged(region: String) {
        _state.update { it.copy(oneDriveRegion = region) }
        val st = _state.value
        if (st.selectedProvider?.driver == "Onedrive" &&
            st.activeMethod == "oauth_browser" &&
            !st.needsOAuthBeforeConnect &&
            !st.isBusy
        ) {
            startInteractiveFlow()
        }
    }

    fun onUseProxyChanged(enabled: Boolean) {
        _state.update { it.copy(useProxy = enabled) }
        if (enabled && _state.value.proxy.isBlank()) {
            detectLocalProxy()
        }
    }

    fun detectLocalProxy() {
        viewModelScope.launch {
            _state.update { it.copy(isDetectingProxy = true) }
            try {
                val res = apiClient.detectLocalProxies()
                _state.update { st ->
                    val nextProxy = if (res.found && res.recommended.isNotBlank() && st.proxy.isBlank()) {
                        res.recommended
                    } else {
                        st.proxy
                    }
                    st.copy(
                        isDetectingProxy = false,
                        proxy = nextProxy,
                        infoMessage = if (res.found && res.recommended.isNotBlank()) {
                            "已探测到本机代理：${res.recommended}"
                        } else {
                            "未探测到常见本机代理端口，可手动填写"
                        }
                    )
                }
            } catch (err: RockPanApiException) {
                if (handleVaultLockIfNeeded(err)) return@launch
                _state.update { it.copy(isDetectingProxy = false, errorMessage = err.message) }
            } catch (_: Exception) {
                _state.update { it.copy(isDetectingProxy = false, infoMessage = "代理探测失败，可手动输入") }
            }
        }
    }

    fun validatePresetDirectory() {
        val st = _state.value
        val prov = st.selectedProvider ?: return
        val trimmed = st.rootDir.trim()
        if (trimmed.isEmpty() || trimmed == "/") {
            _state.update { it.copy(rootDir = "/", dirCheckValid = true, dirCheckHint = "将挂载整个网盘根目录") }
            return
        }
        viewModelScope.launch {
            try {
                val res = apiClient.validatePresetDir(prov.driver, trimmed)
                _state.update {
                    it.copy(
                        rootDir = res.normalizedPath,
                        dirCheckValid = res.valid,
                        dirCheckHint = res.message
                    )
                }
            } catch (err: RockPanApiException) {
                if (handleVaultLockIfNeeded(err)) return@launch
                _state.update { it.copy(dirCheckValid = false, dirCheckHint = err.message) }
            } catch (err: Exception) {
                _state.update { it.copy(dirCheckValid = false, dirCheckHint = err.message ?: "目录校验失败") }
            }
        }
    }

    fun startInteractiveFlow(forceRelaunchWebView: Boolean = false) {
        val st = _state.value
        val prov = st.selectedProvider ?: return
        if (st.isBusy) return
        if (st.needsOAuthBeforeConnect) {
            _state.update {
                it.copy(
                    showOAuthEditor = true,
                    errorMessage = "请先填写并保存自建 OAuth 应用 Client ID 与 Client Secret"
                )
            }
            return
        }

        stopPolling()
        viewModelScope.launch {
            _state.update { it.copy(isBusy = true, errorMessage = null, infoMessage = null) }
            try {
                val effectiveProxy = effectiveProxyFor(prov, st)
                val res = apiClient.startDriveConnect(
                    DriveConnectStartRequest(
                        driver = prov.driver,
                        method = st.activeMethod,
                        label = st.label.trim().ifEmpty { null },
                        rootDir = st.rootDir.trim().ifEmpty { "/" },
                        proxy = effectiveProxy,
                        useProxy = if (prov.needsProxy) st.useProxy else null,
                        headlessQr = if (st.activeMethod == "webview_scan") true else null,
                        enableBackup = if (prov.supportsBackupDriver) st.enableBackup else null,
                        autoMount = true,
                        profile = "stream",
                        region = if (prov.driver == "Onedrive") st.oneDriveRegion else null,
                        openBrowser = false
                    )
                )
                _state.update { current ->
                    val nextProxy = if (prov.needsProxy && current.useProxy && current.proxy.isBlank() && res.proxyUrl.isNotBlank()) {
                        res.proxyUrl
                    } else {
                        current.proxy
                    }
                    current.copy(isBusy = false, session = res, proxy = nextProxy)
                }

                if (res.state == "confirmed") {
                    markConfirmed(res)
                    return@launch
                }
                if (res.connectId.isNotBlank() && (res.state == "waiting" || res.state == "scanned")) {
                    startPolling(res.connectId)
                    // 仅在用户主动点击「打开官方登录页」(forceRelaunchWebView = true) 时拉起 WebView，避免刚点选网盘就强行跳走打断选方式。
                    if (st.activeMethod == "android_webview_login" &&
                        forceRelaunchWebView &&
                        res.authUrl.isNotBlank() &&
                        res.deliverUrl.isNotBlank() &&
                        res.ipcKey.isNotBlank()
                    ) {
                        launchedConnectId = res.connectId
                        _launchWebViewEvents.tryEmit(res)
                    }
                }
            } catch (err: RockPanApiException) {
                if (handleVaultLockIfNeeded(err)) return@launch
                _state.update { it.copy(isBusy = false, errorMessage = err.message) }
            } catch (err: Exception) {
                _state.update {
                    it.copy(isBusy = false, errorMessage = err.message ?: "发起连接失败，请重试")
                }
            }
        }
    }

    fun requestOpenCurrentWebView() {
        val sess = _state.value.session
        if (sess != null &&
            sess.authUrl.isNotBlank() &&
            sess.deliverUrl.isNotBlank() &&
            sess.ipcKey.isNotBlank() &&
            (sess.state == "waiting" || sess.state == "scanned")
        ) {
            _launchWebViewEvents.tryEmit(sess)
        } else {
            startInteractiveFlow(forceRelaunchWebView = true)
        }
    }

    fun pollNowIfWaiting() {
        val st = _state.value
        val sess = st.session ?: return
        if (sess.connectId.isBlank()) return
        if (sess.state != "waiting" && sess.state != "scanned") return
        viewModelScope.launch {
            pollOnce(sess.connectId)
        }
    }

    fun saveOAuthAppConfig() {
        val st = _state.value
        val prov = st.selectedProvider ?: return
        val cid = st.oauthClientId.trim()
        val csec = st.oauthClientSecret.trim()
        if (cid.isEmpty() || csec.isEmpty()) {
            _state.update { it.copy(errorMessage = "请完整填写 Client ID 与 Client Secret") }
            return
        }
        viewModelScope.launch {
            _state.update { it.copy(isSavingOAuth = true, errorMessage = null) }
            try {
                val res = apiClient.saveOAuthApp(OAuthAppSaveRequest(prov.driver, cid, csec))
                upsertOAuthApp(res.app)
                _state.update {
                    it.copy(
                        isSavingOAuth = false,
                        oauthClientId = "",
                        oauthClientSecret = "",
                        showOAuthEditor = false,
                        infoMessage = "${prov.name} OAuth 凭据已加密保存"
                    )
                }
                if (isInteractiveAutoStartMethod(_state.value.activeMethod)) {
                    startInteractiveFlow()
                }
            } catch (err: RockPanApiException) {
                if (handleVaultLockIfNeeded(err)) return@launch
                _state.update { it.copy(isSavingOAuth = false, errorMessage = err.message) }
            } catch (err: Exception) {
                _state.update {
                    it.copy(isSavingOAuth = false, errorMessage = err.message ?: "保存 OAuth 凭据失败")
                }
            }
        }
    }

    fun importGoogleOAuthJson(rawText: String) {
        val parsed = parseGoogleOAuthClientJson(rawText)
        parsed.onSuccess { (cid, csec) ->
            _state.update { it.copy(oauthClientId = cid, oauthClientSecret = csec, errorMessage = null) }
            saveOAuthAppConfig()
        }.onFailure { err ->
            _state.update { it.copy(errorMessage = err.message ?: "解析 Google JSON 失败") }
        }
    }

    fun deleteOAuthAppConfig() {
        val prov = _state.value.selectedProvider ?: return
        viewModelScope.launch {
            _state.update { it.copy(isSavingOAuth = true, errorMessage = null) }
            try {
                val res = apiClient.deleteOAuthApp(prov.driver)
                upsertOAuthApp(res.app)
                if (!res.app.builtIn) {
                    stopPolling()
                    _state.update {
                        it.copy(
                            isSavingOAuth = false,
                            session = null,
                            showOAuthEditor = true,
                            infoMessage = "已移除 ${prov.name} 自定义 OAuth 凭据"
                        )
                    }
                } else {
                    _state.update {
                        it.copy(
                            isSavingOAuth = false,
                            infoMessage = "已移除自定义凭据，回退至内置通道"
                        )
                    }
                }
            } catch (err: RockPanApiException) {
                if (handleVaultLockIfNeeded(err)) return@launch
                _state.update { it.copy(isSavingOAuth = false, errorMessage = err.message) }
            } catch (err: Exception) {
                _state.update {
                    it.copy(isSavingOAuth = false, errorMessage = err.message ?: "移除 OAuth 凭据失败")
                }
            }
        }
    }

    fun submitSmsStart() {
        val st = _state.value
        val prov = st.selectedProvider ?: return
        val phone = st.phoneOrUser.trim()
        if (phone.isEmpty() || st.password.isBlank()) {
            _state.update {
                it.copy(errorMessage = "此方式由网盘官方要求校验登录密码，请同时填写手机号与登录密码；若忘记密码可点击下方切换免密网页或扫码登录")
            }
            return
        }
        viewModelScope.launch {
            _state.update { it.copy(isBusy = true, errorMessage = null, infoMessage = null) }
            try {
                val res = apiClient.startDriveConnect(
                    DriveConnectStartRequest(
                        driver = prov.driver,
                        method = "sms",
                        phone = phone,
                        password = st.password,
                        label = st.label.trim().ifEmpty { null },
                        rootDir = st.rootDir.trim().ifEmpty { "/" },
                        proxy = st.proxy.trim().ifEmpty { null },
                        enableBackup = if (prov.supportsBackupDriver) st.enableBackup else null,
                        autoMount = true,
                        profile = "stream"
                    )
                )
                _state.update { it.copy(isBusy = false, session = res, infoMessage = res.message.ifBlank { null }) }
                if (res.state == "confirmed") {
                    markConfirmed(res)
                }
            } catch (err: RockPanApiException) {
                if (handleVaultLockIfNeeded(err)) return@launch
                _state.update { it.copy(isBusy = false, errorMessage = err.message) }
            } catch (err: Exception) {
                _state.update { it.copy(isBusy = false, errorMessage = err.message ?: "发送验证码失败") }
            }
        }
    }

    fun submitSmsVerify() {
        val st = _state.value
        val connectId = st.session?.connectId.orEmpty()
        val code = st.smsCode.trim()
        if (connectId.isEmpty() || code.isEmpty()) {
            _state.update { it.copy(errorMessage = "请输入收到的短信验证码") }
            return
        }
        viewModelScope.launch {
            _state.update { it.copy(isBusy = true, errorMessage = null) }
            try {
                val res = apiClient.verifyDriveConnect(connectId, DriveConnectVerifyRequest(smsCode = code))
                _state.update { it.copy(isBusy = false, session = res) }
                if (res.state == "confirmed") {
                    markConfirmed(res)
                }
            } catch (err: RockPanApiException) {
                if (handleVaultLockIfNeeded(err)) return@launch
                _state.update { it.copy(isBusy = false, errorMessage = err.message) }
            } catch (err: Exception) {
                _state.update { it.copy(isBusy = false, errorMessage = err.message ?: "验证码校验失败") }
            }
        }
    }

    fun submitPasswordLogin() {
        val st = _state.value
        val prov = st.selectedProvider ?: return
        val user = st.phoneOrUser.trim()
        if (user.isEmpty() || st.password.isBlank()) {
            _state.update { it.copy(errorMessage = "请输入账号与密码") }
            return
        }
        viewModelScope.launch {
            _state.update { it.copy(isBusy = true, errorMessage = null) }
            try {
                val addition = if (prov.driver == "PikPak") {
                    kotlinx.serialization.json.buildJsonObject {
                        put("platform", kotlinx.serialization.json.JsonPrimitive(st.pikPakPlatform))
                    }
                } else {
                    null
                }
                val res = apiClient.startDriveConnect(
                    DriveConnectStartRequest(
                        driver = prov.driver,
                        method = "password",
                        username = user,
                        password = st.password,
                        label = st.label.trim().ifEmpty { null },
                        rootDir = st.rootDir.trim().ifEmpty { "/" },
                        proxy = effectiveProxyFor(prov, st),
                        useProxy = if (prov.needsProxy) st.useProxy else null,
                        enableBackup = if (prov.supportsBackupDriver) st.enableBackup else null,
                        autoMount = true,
                        profile = "stream",
                        addition = addition
                    )
                )
                _state.update { it.copy(isBusy = false, session = res) }
                if (res.state == "confirmed") {
                    markConfirmed(res)
                }
            } catch (err: RockPanApiException) {
                if (handleVaultLockIfNeeded(err)) return@launch
                _state.update { it.copy(isBusy = false, errorMessage = err.message) }
            } catch (err: Exception) {
                _state.update { it.copy(isBusy = false, errorMessage = err.message ?: "账号密码登录失败") }
            }
        }
    }

    fun submitS3Config() {
        val st = _state.value
        val prov = st.selectedProvider ?: return
        val addObj = buildS3AdditionJson(
            endpoint = st.s3Endpoint,
            bucket = st.s3Bucket,
            region = st.s3Region,
            accessKeyId = st.s3AccessKeyId,
            secretAccessKey = st.s3SecretAccessKey,
            sessionToken = st.s3SessionToken,
            customHost = st.s3CustomHost,
            listVersion = st.s3ListVersion,
            forcePathStyle = st.s3ForcePathStyle
        ).getOrElse { err ->
            _state.update { it.copy(errorMessage = err.message) }
            return
        }
        viewModelScope.launch {
            _state.update { it.copy(isBusy = true, errorMessage = null) }
            try {
                val res = apiClient.startDriveConnect(
                    DriveConnectStartRequest(
                        driver = prov.driver,
                        method = "s3_config",
                        label = st.label.trim().ifEmpty { null },
                        rootDir = st.rootDir.trim().ifEmpty { "/" },
                        proxy = st.proxy.trim().ifEmpty { null },
                        autoMount = true,
                        profile = "stream",
                        addition = addObj
                    )
                )
                _state.update { it.copy(isBusy = false, session = res) }
                if (res.state == "confirmed") markConfirmed(res)
            } catch (err: RockPanApiException) {
                if (handleVaultLockIfNeeded(err)) return@launch
                _state.update { it.copy(isBusy = false, errorMessage = err.message) }
            } catch (err: Exception) {
                _state.update { it.copy(isBusy = false, errorMessage = err.message ?: "接入 S3 失败") }
            }
        }
    }

    fun submitOneDriveToken() {
        val st = _state.value
        val prov = st.selectedProvider ?: return
        val addObj = buildOneDriveTokenAdditionJson(
            region = st.oneDriveRegion,
            clientId = st.odClientId,
            clientSecret = st.odClientSecret,
            refreshToken = st.odRefreshToken,
            redirectUri = st.odRedirectUri,
            isSharepoint = st.odIsSharepoint,
            siteId = st.odSiteId
        ).getOrElse { err ->
            _state.update { it.copy(errorMessage = err.message) }
            return
        }
        viewModelScope.launch {
            _state.update { it.copy(isBusy = true, errorMessage = null) }
            try {
                val res = apiClient.startDriveConnect(
                    DriveConnectStartRequest(
                        driver = prov.driver,
                        method = "onedrive_token",
                        label = st.label.trim().ifEmpty { null },
                        rootDir = st.rootDir.trim().ifEmpty { "/" },
                        proxy = effectiveProxyFor(prov, st),
                        useProxy = st.useProxy,
                        autoMount = true,
                        profile = "stream",
                        addition = addObj
                    )
                )
                _state.update { it.copy(isBusy = false, session = res) }
                if (res.state == "confirmed") markConfirmed(res)
            } catch (err: RockPanApiException) {
                if (handleVaultLockIfNeeded(err)) return@launch
                _state.update { it.copy(isBusy = false, errorMessage = err.message) }
            } catch (err: Exception) {
                _state.update { it.copy(isBusy = false, errorMessage = err.message ?: "接入 OneDrive 失败") }
            }
        }
    }

    fun submitWebDavConfig() {
        val st = _state.value
        val prov = st.selectedProvider ?: return
        val addObj = buildWebDavAdditionJson(
            address = st.webDavAddress,
            username = st.webDavUsername,
            password = st.webDavPassword,
            vendor = st.webDavVendor,
            rootFolderPath = st.rootDir
        ).getOrElse { err ->
            _state.update { it.copy(errorMessage = err.message) }
            return
        }
        viewModelScope.launch {
            _state.update { it.copy(isBusy = true, errorMessage = null) }
            try {
                val created = apiClient.createAccount(
                    CreateAccountRequest(
                        driver = "WebDav",
                        label = st.label.trim(),
                        proxy = st.proxy.trim(),
                        autoMount = true,
                        profile = "stream",
                        addition = addObj
                    )
                )
                // 创建后尽力立即挂载，失败不阻断成功创建反馈
                val mountRes = runCatching { apiClient.toggleDriveMount(created.id, enable = true) }.getOrNull()
                _state.update { current ->
                    clearSensitiveFields(current).copy(
                        isBusy = false,
                        connectedResult = ConnectedDriveResult(
                            accountId = created.id,
                            driver = "WebDav",
                            driverName = prov.name,
                            mountedLetter = mountRes?.letter?.ifBlank { created.mountedLetter } ?: created.mountedLetter
                        )
                    )
                }
            } catch (err: RockPanApiException) {
                if (handleVaultLockIfNeeded(err)) return@launch
                _state.update { it.copy(isBusy = false, errorMessage = err.message) }
            } catch (err: Exception) {
                _state.update { it.copy(isBusy = false, errorMessage = err.message ?: "接入 WebDAV 失败") }
            }
        }
    }

    fun submitOAuthPastedCallback() {
        val st = _state.value
        val connectId = st.session?.connectId.orEmpty()
        val pasted = st.pastedCallback.trim()
        if (connectId.isEmpty() || pasted.isEmpty()) {
            _state.update { it.copy(errorMessage = "请先粘贴授权跳转后的完整回调地址") }
            return
        }
        viewModelScope.launch {
            _state.update { it.copy(isBusy = true, errorMessage = null) }
            try {
                val res = apiClient.verifyDriveConnect(
                    connectId,
                    DriveConnectVerifyRequest(pastedInput = pasted)
                )
                _state.update { it.copy(isBusy = false, session = res) }
                if (res.state == "confirmed") markConfirmed(res)
            } catch (err: RockPanApiException) {
                if (handleVaultLockIfNeeded(err)) return@launch
                _state.update { it.copy(isBusy = false, errorMessage = err.message) }
            } catch (err: Exception) {
                _state.update { it.copy(isBusy = false, errorMessage = err.message ?: "授权回调验证失败") }
            }
        }
    }

    fun submitManualToken() {
        val st = _state.value
        val prov = st.selectedProvider ?: return
        val (pasted, jsonObj) = parseManualTokenPayload(st.manualPayload).getOrElse { err ->
            _state.update { it.copy(errorMessage = err.message) }
            return
        }
        viewModelScope.launch {
            _state.update { it.copy(isBusy = true, errorMessage = null) }
            try {
                val res = apiClient.startDriveConnect(
                    DriveConnectStartRequest(
                        driver = prov.driver,
                        method = "manual_token",
                        label = st.label.trim().ifEmpty { null },
                        rootDir = st.rootDir.trim().ifEmpty { "/" },
                        proxy = effectiveProxyFor(prov, st),
                        useProxy = if (prov.needsProxy) st.useProxy else null,
                        autoMount = true,
                        profile = "stream",
                        pastedInput = pasted,
                        addition = jsonObj
                    )
                )
                _state.update { it.copy(isBusy = false, session = res) }
                if (res.state == "confirmed") markConfirmed(res)
            } catch (err: RockPanApiException) {
                if (handleVaultLockIfNeeded(err)) return@launch
                _state.update { it.copy(isBusy = false, errorMessage = err.message) }
            } catch (err: Exception) {
                _state.update { it.copy(isBusy = false, errorMessage = err.message ?: "凭据导入失败") }
            }
        }
    }

    fun importMigrationBackup(
        bundleBytes: ByteArray,
        passphrase: String,
        conflictPolicy: String = "skip"
    ) {
        if (passphrase.isBlank()) {
            _state.update { it.copy(errorMessage = "请输入导出 .rpbak 时设置的备份密码") }
            return
        }
        viewModelScope.launch {
            _state.update { it.copy(isImportingBackup = true, errorMessage = null, infoMessage = null) }
            try {
                val summary = apiClient.importMigrationBundle(bundleBytes, passphrase, conflictPolicy)
                _state.update {
                    it.copy(
                        isImportingBackup = false,
                        importBackupSummary = summary,
                        infoMessage = "导入成功：恢复 ${summary.accountsRestored} 个网盘账号、${summary.mountsRestored} 个挂载点"
                    )
                }
            } catch (err: RockPanApiException) {
                if (handleVaultLockIfNeeded(err)) return@launch
                _state.update { it.copy(isImportingBackup = false, errorMessage = err.message) }
            } catch (err: Exception) {
                _state.update {
                    it.copy(
                        isImportingBackup = false,
                        errorMessage = err.message ?: "导入 .rpbak 备份包失败"
                    )
                }
            }
        }
    }

    fun consumeImportBackupSummary() {
        _state.update { it.copy(importBackupSummary = null) }
    }

    fun consumeConnectedResult() {
        _state.update { it.copy(connectedResult = null) }
    }

    fun stopAndResetSecrets() {
        stopPolling()
        launchedConnectId = ""
        _state.update { clearSensitiveFields(it) }
    }

    override fun onCleared() {
        stopAndResetSecrets()
        super.onCleared()
    }

    private fun startPolling(connectId: String) {
        stopPolling()
        pollJob = viewModelScope.launch {
            while (isActive) {
                delay(POLL_INTERVAL_MS)
                val done = pollOnce(connectId)
                if (done) break
            }
        }
    }

    private suspend fun pollOnce(connectId: String): Boolean {
        return try {
            val next = apiClient.pollDriveConnectStatus(connectId)
            _state.update { it.copy(session = next) }
            when (next.state) {
                "confirmed" -> {
                    markConfirmed(next)
                    true
                }
                "expired", "error" -> true
                else -> false
            }
        } catch (err: RockPanApiException) {
            if (handleVaultLockIfNeeded(err)) true else false
        } catch (_: Exception) {
            false
        }
    }

    private fun stopPolling() {
        pollJob?.cancel()
        pollJob = null
    }

    private fun markConfirmed(res: DriveConnectSessionDto) {
        stopPolling()
        val provName = _state.value.selectedProvider?.name ?: res.driver
        _state.update { st ->
            clearSensitiveFields(st).copy(
                session = res,
                connectedResult = ConnectedDriveResult(
                    accountId = res.accountId,
                    driver = res.driver.ifBlank { st.selectedProvider?.driver.orEmpty() },
                    driverName = provName,
                    mountedLetter = res.mountedLetter
                )
            )
        }
    }

    private fun upsertOAuthApp(app: OAuthAppStatusDto) {
        _state.update { st ->
            val idx = st.oauthApps.indexOfFirst { it.driver == app.driver }
            val next = if (idx >= 0) {
                st.oauthApps.toMutableList().apply { this[idx] = app }
            } else {
                st.oauthApps + app
            }
            st.copy(oauthApps = next)
        }
    }

    private fun effectiveProxyFor(prov: DriveConnectProviderDto, st: AddDriveUiState): String? {
        return if (prov.needsProxy) {
            if (st.useProxy) st.proxy.trim().ifEmpty { null } else null
        } else {
            st.proxy.trim().ifEmpty { null }
        }
    }

    private fun isInteractiveAutoStartMethod(method: String): Boolean {
        return method == "native_qr" ||
            method == "webview_scan" ||
            method == "oauth_browser"
    }

    private fun handleVaultLockIfNeeded(err: RockPanApiException): Boolean {
        if (!err.isVaultLocked) return false
        stopAndResetSecrets()
        onVaultLocked()
        return true
    }

    private fun clearSensitiveFields(st: AddDriveUiState): AddDriveUiState = st.copy(
        password = "",
        smsCode = "",
        pastedCallback = "",
        manualPayload = "",
        oauthClientSecret = "",
        s3SecretAccessKey = "",
        s3SessionToken = "",
        odClientSecret = "",
        odRefreshToken = "",
        webDavPassword = ""
    )

    companion object {
        private const val POLL_INTERVAL_MS = 1200L

        fun factory(
            apiClient: RockPanApiClient,
            onVaultLocked: () -> Unit
        ): ViewModelProvider.Factory = object : ViewModelProvider.Factory {
            @Suppress("UNCHECKED_CAST")
            override fun <T : ViewModel> create(modelClass: Class<T>): T {
                return AddDriveViewModel(apiClient, onVaultLocked) as T
            }
        }
    }
}
