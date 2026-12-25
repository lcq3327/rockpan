package io.rockpan.app.ui.screens.files

import android.content.Context
import android.net.Uri
import androidx.lifecycle.ViewModel
import androidx.lifecycle.ViewModelProvider
import androidx.lifecycle.viewModelScope
import io.rockpan.app.data.api.RockPanApiClient
import io.rockpan.app.data.api.RockPanApiException
import io.rockpan.app.data.model.BreadcrumbDto
import io.rockpan.app.data.model.DriveEntityDto
import io.rockpan.app.data.model.DriveEntryStatDto
import io.rockpan.app.data.model.DriveFileEntryDto
import io.rockpan.app.data.model.DriveStreamUrlResponseDto
import io.rockpan.app.data.model.QuickAccessUpsertRequestDto
import io.rockpan.app.data.prefs.AppPreferences
import io.rockpan.app.data.transfer.AndroidFileBridge
import io.rockpan.app.data.transfer.ContentUriRequestBody
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext

enum class FolderPickerMode {
    MOVE,
    COPY
}

data class FolderPickerRequest(
    val mode: FolderPickerMode,
    val entries: List<DriveFileEntryDto>
)

data class UploadBannerState(
    val active: Boolean = false,
    val doneCount: Int = 0,
    val totalCount: Int = 0,
    val currentFileName: String = ""
)

data class FilesUiState(
    val currentDriveId: String? = null,
    val currentPath: String = "/",
    val breadcrumbs: List<BreadcrumbDto> = emptyList(),
    val entries: List<DriveFileEntryDto> = emptyList(),
    val sortBy: String = "name",
    val sortOrder: String = "asc",
    val isGridMode: Boolean = false,
    val isLoading: Boolean = false,
    val isRefreshing: Boolean = false,
    val errorMessage: String? = null,
    val readOnly: Boolean = false,
    val allowDelete: Boolean = false,
    val cryptEnabled: Boolean = false,
    val mountsByAccount: Map<String, String> = emptyMap(),
    val favoriteKeys: Set<String> = emptySet(),
    val selectedPaths: Set<String> = emptySet(),
    val isBusyOp: Boolean = false,
    val uploadState: UploadBannerState = UploadBannerState(),
    val actionEntry: DriveFileEntryDto? = null,
    val statLoading: Boolean = false,
    val statResult: DriveEntryStatDto? = null,
    val pendingRenameEntry: DriveFileEntryDto? = null,
    val pendingDeleteEntries: List<DriveFileEntryDto> = emptyList(),
    val folderPicker: FolderPickerRequest? = null,
    val highlightedPath: String? = null,
    val isSearchOpen: Boolean = false,
    val feedbackMessage: String? = null
) {
    val isSelectionMode: Boolean
        get() = selectedPaths.isNotEmpty()
}

class FileBrowserViewModel(
    private val apiClient: RockPanApiClient,
    private val appPreferences: AppPreferences,
    private val onVaultLocked: () -> Unit,
    private val onDataMutated: () -> Unit
) : ViewModel() {

    private val _state = MutableStateFlow(FilesUiState())
    val state: StateFlow<FilesUiState> = _state.asStateFlow()

    init {
        viewModelScope.launch {
            refreshMeta()
        }
    }

    fun openAllDrives() {
        _state.update {
            it.copy(
                currentDriveId = null,
                currentPath = "/",
                breadcrumbs = emptyList(),
                entries = emptyList(),
                selectedPaths = emptySet(),
                errorMessage = null,
                highlightedPath = null,
                isLoading = false,
                isRefreshing = false
            )
        }
    }

    fun openDirectory(
        driveId: String,
        path: String = "/",
        highlightPath: String? = null,
        isRefresh: Boolean = false
    ) {
        val normPath = normalizeRelPath(path)
        viewModelScope.launch {
            _state.update {
                val switchingLocation = it.currentDriveId != driveId || it.currentPath != normPath
                it.copy(
                    currentDriveId = driveId,
                    currentPath = normPath,
                    selectedPaths = if (switchingLocation) emptySet() else it.selectedPaths,
                    highlightedPath = highlightPath,
                    isLoading = !isRefresh && (switchingLocation || it.entries.isEmpty()),
                    isRefreshing = isRefresh,
                    errorMessage = null
                )
            }
            if (_state.value.mountsByAccount.isEmpty() || isRefresh) {
                refreshMeta()
            }
            try {
                val cur = _state.value
                val resp = apiClient.listDriveFiles(
                    driveId = driveId,
                    path = normPath,
                    sortBy = cur.sortBy,
                    order = cur.sortOrder
                )
                val savedGrid = appPreferences.getSavedViewMode(driveId, normPath)
                val effectiveGrid = savedGrid ?: shouldDefaultToGrid(resp.entries)
                _state.update {
                    it.copy(
                        currentDriveId = driveId,
                        currentPath = normalizeRelPath(resp.path),
                        breadcrumbs = resp.breadcrumbs,
                        entries = resp.entries,
                        readOnly = resp.readOnly,
                        allowDelete = resp.allowDelete,
                        cryptEnabled = resp.cryptEnabled,
                        isGridMode = effectiveGrid,
                        isLoading = false,
                        isRefreshing = false,
                        errorMessage = null
                    )
                }
            } catch (err: RockPanApiException) {
                if (err.isVaultLocked) {
                    onVaultLocked()
                    return@launch
                }
                _state.update {
                    it.copy(
                        isLoading = false,
                        isRefreshing = false,
                        errorMessage = err.message
                    )
                }
            } catch (err: Exception) {
                _state.update {
                    it.copy(
                        isLoading = false,
                        isRefreshing = false,
                        errorMessage = err.message ?: "无法读取目录列表"
                    )
                }
            }
        }
    }

    fun navigateUp(): Boolean {
        val cur = _state.value
        val driveId = cur.currentDriveId ?: return false
        if (cur.currentPath == "/") {
            openAllDrives()
            return true
        }
        openDirectory(driveId, parentRelPath(cur.currentPath))
        return true
    }

    fun refresh() {
        val cur = _state.value
        val driveId = cur.currentDriveId
        if (driveId == null) {
            viewModelScope.launch {
                refreshMeta()
                onDataMutated()
            }
            return
        }
        openDirectory(driveId, cur.currentPath, isRefresh = true)
    }

    fun setSort(sortBy: String, order: String) {
        val cur = _state.value
        _state.update { it.copy(sortBy = sortBy, sortOrder = order) }
        val driveId = cur.currentDriveId ?: return
        openDirectory(driveId, cur.currentPath, isRefresh = true)
    }

    fun toggleGridMode() {
        val cur = _state.value
        val next = !cur.isGridMode
        _state.update { it.copy(isGridMode = next) }
        val driveId = cur.currentDriveId
        if (driveId != null) {
            appPreferences.setSavedViewMode(driveId, cur.currentPath, next)
        }
    }

    fun enterSelection(path: String) {
        _state.update { it.copy(selectedPaths = it.selectedPaths + path) }
    }

    fun toggleSelection(path: String) {
        _state.update { cur ->
            val next = if (path in cur.selectedPaths) {
                cur.selectedPaths - path
            } else {
                cur.selectedPaths + path
            }
            cur.copy(selectedPaths = next)
        }
    }

    fun selectAll() {
        _state.update { cur ->
            cur.copy(selectedPaths = cur.entries.map { it.path }.toSet())
        }
    }

    fun clearSelection() {
        _state.update { it.copy(selectedPaths = emptySet()) }
    }

    fun setSearchOpen(open: Boolean) {
        _state.update { it.copy(isSearchOpen = open) }
    }

    fun showActionSheet(entry: DriveFileEntryDto?) {
        _state.update { it.copy(actionEntry = entry) }
    }

    fun showRenameDialog(entry: DriveFileEntryDto?) {
        _state.update { it.copy(pendingRenameEntry = entry) }
    }

    fun showDeleteDialog(entries: List<DriveFileEntryDto>) {
        _state.update { it.copy(pendingDeleteEntries = entries) }
    }

    fun showFolderPicker(request: FolderPickerRequest?) {
        _state.update { it.copy(folderPicker = request) }
    }

    fun dismissStatSheet() {
        _state.update { it.copy(statResult = null, statLoading = false) }
    }

    fun clearHighlight() {
        _state.update { it.copy(highlightedPath = null) }
    }

    fun consumeFeedback() {
        _state.update { it.copy(feedbackMessage = null) }
    }

    fun postFeedback(msg: String) {
        _state.update { it.copy(feedbackMessage = msg) }
    }

    fun createFolder(name: String) {
        val driveId = _state.value.currentDriveId ?: return
        val cleanName = name.trim()
        if (cleanName.isEmpty()) return
        val curPath = _state.value.currentPath
        runBusyOp {
            apiClient.createDriveFolder(driveId, curPath, cleanName)
            postFeedback("已创建文件夹「$cleanName」")
            openDirectory(driveId, curPath, isRefresh = true)
            onDataMutated()
        }
    }

    fun createBlankFile(name: String) {
        val driveId = _state.value.currentDriveId ?: return
        val cleanName = name.trim()
        if (cleanName.isEmpty()) return
        val curPath = _state.value.currentPath
        runBusyOp {
            apiClient.createDriveFile(driveId, curPath, cleanName)
            postFeedback("已创建文件「$cleanName」")
            openDirectory(driveId, curPath, isRefresh = true)
            onDataMutated()
        }
    }

    fun renameEntry(entry: DriveFileEntryDto, newName: String) {
        val driveId = _state.value.currentDriveId ?: return
        val cleanName = newName.trim()
        if (cleanName.isEmpty() || cleanName == entry.name) return
        val curPath = _state.value.currentPath
        runBusyOp {
            val vfsPath = resolveFullVfsOrThrow(driveId, entry)
            apiClient.renameVfsEntry(vfsPath, cleanName)
            _state.update { it.copy(pendingRenameEntry = null, selectedPaths = emptySet()) }
            postFeedback("已重命名为「$cleanName」")
            openDirectory(driveId, curPath, isRefresh = true)
            onDataMutated()
        }
    }

    fun deleteEntries(entries: List<DriveFileEntryDto>) {
        val driveId = _state.value.currentDriveId ?: return
        if (entries.isEmpty()) return
        val curPath = _state.value.currentPath
        runBusyOp {
            var okCount = 0
            for (ent in entries) {
                val vfsPath = resolveFullVfsOrThrow(driveId, ent)
                apiClient.deleteVfsEntry(vfsPath, ent.name)
                okCount++
            }
            _state.update { it.copy(pendingDeleteEntries = emptyList(), selectedPaths = emptySet()) }
            postFeedback("已删除 $okCount 项")
            openDirectory(driveId, curPath, isRefresh = true)
            onDataMutated()
        }
    }

    fun moveOrCopyEntries(
        entries: List<DriveFileEntryDto>,
        dstDriveId: String,
        dstRelDir: String,
        isMove: Boolean
    ) {
        val srcDriveId = _state.value.currentDriveId ?: return
        if (entries.isEmpty()) return
        val curPath = _state.value.currentPath
        runBusyOp {
            val targetInfo = apiClient.getDriveWriteTarget(dstDriveId, normalizeRelPath(dstRelDir))
            val dstVfsDir = targetInfo.targetVfsDir
            if (dstVfsDir.isBlank()) {
                throw IllegalStateException("无法解析目标目录路径")
            }
            var count = 0
            for (ent in entries) {
                val srcVfs = resolveFullVfsOrThrow(srcDriveId, ent)
                if (isMove) {
                    apiClient.moveVfsEntry(srcVfs, dstVfsDir, onConflict = "rename")
                } else {
                    apiClient.copyVfsEntry(srcVfs, dstVfsDir, onConflict = "rename")
                }
                count++
            }
            _state.update { it.copy(folderPicker = null, selectedPaths = emptySet()) }
            postFeedback(if (isMove) "已移动 $count 项" else "已复制 $count 项")
            openDirectory(srcDriveId, curPath, isRefresh = true)
            onDataMutated()
        }
    }

    fun toggleFavorite(entry: DriveFileEntryDto) {
        val driveId = _state.value.currentDriveId ?: return
        val key = buildFavoriteKey(driveId, entry.path)
        val isFav = key in _state.value.favoriteKeys
        viewModelScope.launch {
            try {
                if (isFav) {
                    apiClient.removeFavorite(driveId, entry.path)
                    _state.update { it.copy(favoriteKeys = it.favoriteKeys - key) }
                    postFeedback("已取消收藏")
                } else {
                    apiClient.addFavorite(
                        QuickAccessUpsertRequestDto(
                            driveId = driveId,
                            path = entry.path,
                            name = entry.name,
                            isDir = entry.isDir,
                            category = entry.category,
                            size = entry.size,
                            inCryptScope = entry.inCryptScope
                        )
                    )
                    _state.update { it.copy(favoriteKeys = it.favoriteKeys + key) }
                    postFeedback("已加入收藏")
                }
                onDataMutated()
            } catch (err: RockPanApiException) {
                if (err.isVaultLocked) {
                    onVaultLocked()
                    return@launch
                }
                postFeedback(err.message)
            } catch (err: Exception) {
                postFeedback(err.message ?: "收藏操作失败")
            }
        }
    }

    fun recordRecent(entry: DriveFileEntryDto) {
        val driveId = _state.value.currentDriveId ?: return
        viewModelScope.launch {
            runCatching {
                apiClient.recordRecent(
                    QuickAccessUpsertRequestDto(
                        driveId = driveId,
                        path = entry.path,
                        name = entry.name,
                        isDir = entry.isDir,
                        category = entry.category,
                        size = entry.size,
                        inCryptScope = entry.inCryptScope
                    )
                )
                onDataMutated()
            }
        }
    }

    fun loadStat(entry: DriveFileEntryDto) {
        val driveId = _state.value.currentDriveId ?: return
        viewModelScope.launch {
            _state.update { it.copy(statLoading = true, statResult = null) }
            try {
                val stat = apiClient.statDriveEntry(driveId, entry.path)
                _state.update { it.copy(statLoading = false, statResult = stat) }
            } catch (err: RockPanApiException) {
                _state.update { it.copy(statLoading = false) }
                if (err.isVaultLocked) {
                    onVaultLocked()
                    return@launch
                }
                postFeedback(err.message)
            } catch (err: Exception) {
                _state.update { it.copy(statLoading = false) }
                postFeedback(err.message ?: "读取属性失败")
            }
        }
    }

    suspend fun fetchStreamUrl(entry: DriveFileEntryDto): DriveStreamUrlResponseDto? {
        val driveId = _state.value.currentDriveId ?: return null
        return try {
            apiClient.getDriveStreamUrl(driveId, entry.path)
        } catch (err: RockPanApiException) {
            if (err.isVaultLocked) {
                onVaultLocked()
            } else {
                postFeedback(err.message)
            }
            null
        } catch (err: Exception) {
            postFeedback(err.message ?: "无法获取直连流地址")
            null
        }
    }

    fun downloadEntries(context: Context, entries: List<DriveFileEntryDto>) {
        val files = entries.filter { !it.isDir }
        if (files.isEmpty()) {
            postFeedback("请选择要下载的文件（不支持直接打包下载文件夹）")
            return
        }
        viewModelScope.launch {
            var queued = 0
            for (file in files) {
                val stream = fetchStreamUrl(file) ?: continue
                val res = AndroidFileBridge.enqueueLoopbackDownload(
                    context = context.applicationContext,
                    streamUrl = stream.streamUrl,
                    fileName = file.name.ifBlank { stream.fileName },
                    mimeType = stream.mimeType
                )
                if (res.isSuccess) {
                    queued++
                    recordRecent(file)
                } else {
                    postFeedback(res.exceptionOrNull()?.message ?: "下载加入队列失败")
                }
            }
            if (queued > 0) {
                _state.update { it.copy(selectedPaths = emptySet()) }
                postFeedback("已加入系统下载：$queued 个文件")
            }
        }
    }

    fun openExternal(context: Context, entry: DriveFileEntryDto) {
        if (entry.isDir) return
        viewModelScope.launch {
            val stream = fetchStreamUrl(entry) ?: return@launch
            val launched = AndroidFileBridge.openLoopbackExternalPlayer(
                context = context.applicationContext,
                streamUrl = stream.streamUrl,
                mimeType = stream.mimeType.ifBlank { null },
                title = entry.name
            )
            if (launched) {
                recordRecent(entry)
            } else {
                postFeedback("未找到可打开该文件的应用")
            }
        }
    }

    fun uploadDocuments(context: Context, uris: List<Uri>) {
        val driveId = _state.value.currentDriveId ?: return
        if (uris.isEmpty()) return
        val curPath = _state.value.currentPath
        val appCtx = context.applicationContext

        viewModelScope.launch {
            _state.update {
                it.copy(
                    uploadState = UploadBannerState(
                        active = true,
                        doneCount = 0,
                        totalCount = uris.size,
                        currentFileName = ""
                    )
                )
            }
            var okCount = 0
            var lastErr: String? = null
            try {
                for ((idx, uri) in uris.withIndex()) {
                    val (fileName, fileSize) = withContext(Dispatchers.IO) {
                        AndroidFileBridge.queryDisplayNameAndSize(appCtx, uri)
                    }
                    val mime = appCtx.contentResolver.getType(uri)
                    _state.update {
                        it.copy(
                            uploadState = UploadBannerState(
                                active = true,
                                doneCount = idx,
                                totalCount = uris.size,
                                currentFileName = fileName
                            )
                        )
                    }
                    try {
                        val reqBody = ContentUriRequestBody(
                            contentResolver = appCtx.contentResolver,
                            uri = uri,
                            mimeType = mime,
                            knownLength = fileSize
                        )
                        apiClient.uploadDriveFile(
                            driveId = driveId,
                            targetDir = curPath,
                            fileName = fileName,
                            requestBody = reqBody,
                            onConflict = "rename"
                        )
                        okCount++
                    } catch (err: RockPanApiException) {
                        if (err.isVaultLocked) {
                            onVaultLocked()
                            return@launch
                        }
                        lastErr = err.message
                    } catch (err: Exception) {
                        lastErr = err.message ?: "上传 $fileName 失败"
                    }
                }
                if (okCount > 0) {
                    postFeedback(
                        if (lastErr == null) "已上传 $okCount 个文件" else "成功 $okCount 个，部分失败：$lastErr"
                    )
                    openDirectory(driveId, curPath, isRefresh = true)
                    onDataMutated()
                } else if (lastErr != null) {
                    postFeedback("上传失败：$lastErr")
                }
            } finally {
                _state.update { it.copy(uploadState = UploadBannerState()) }
            }
        }
    }

    fun isFavorite(entry: DriveFileEntryDto): Boolean {
        val driveId = _state.value.currentDriveId ?: return false
        return buildFavoriteKey(driveId, entry.path) in _state.value.favoriteKeys
    }

    private suspend fun refreshMeta() {
        runCatching {
            val mountsResp = apiClient.listMounts()
            val map = mountsResp.mounts.associate { it.accountId to it.vfsPath }
            _state.update { it.copy(mountsByAccount = map) }
        }
        runCatching {
            val qa = apiClient.getQuickAccess()
            val keys = qa.favorites.map { buildFavoriteKey(it.driveId, it.path) }.toSet()
            _state.update { it.copy(favoriteKeys = keys) }
        }
    }

    private suspend fun resolveFullVfsOrThrow(driveId: String, entry: DriveFileEntryDto): String {
        var mounts = _state.value.mountsByAccount
        var resolved = resolveEntryFullVfsPath(driveId, entry, mounts)
        if (resolved == null) {
            refreshMeta()
            mounts = _state.value.mountsByAccount
            resolved = resolveEntryFullVfsPath(driveId, entry, mounts)
        }
        return resolved ?: throw IllegalStateException("找不到该网盘的挂载路径，请刷新后重试")
    }

    private fun runBusyOp(block: suspend () -> Unit) {
        if (_state.value.isBusyOp) return
        viewModelScope.launch {
            _state.update { it.copy(isBusyOp = true) }
            try {
                block()
            } catch (err: RockPanApiException) {
                if (err.isVaultLocked) {
                    onVaultLocked()
                    return@launch
                }
                postFeedback(err.message)
            } catch (err: Exception) {
                postFeedback(err.message ?: "操作失败，请重试")
            } finally {
                _state.update { it.copy(isBusyOp = false) }
            }
        }
    }

    fun currentDriveInfo(drives: List<DriveEntityDto>): DriveEntityDto? {
        val id = _state.value.currentDriveId ?: return null
        return drives.firstOrNull { it.id == id }
    }

    companion object {
        fun factory(
            apiClient: RockPanApiClient,
            appPreferences: AppPreferences,
            onVaultLocked: () -> Unit,
            onDataMutated: () -> Unit
        ): ViewModelProvider.Factory {
            return object : ViewModelProvider.Factory {
                @Suppress("UNCHECKED_CAST")
                override fun <T : ViewModel> create(modelClass: Class<T>): T {
                    return FileBrowserViewModel(
                        apiClient = apiClient,
                        appPreferences = appPreferences,
                        onVaultLocked = onVaultLocked,
                        onDataMutated = onDataMutated
                    ) as T
                }
            }
        }
    }
}
