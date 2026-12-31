package io.rockpan.app.data.mount

import android.content.Context
import android.provider.DocumentsContract
import io.rockpan.app.core.CoreBridge
import io.rockpan.app.core.CoreEndpoints
import io.rockpan.app.data.api.RockPanApiClient
import io.rockpan.app.data.model.CommitStageRequest
import io.rockpan.app.data.model.LocalMountStatusDto
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.withContext
import org.json.JSONObject
import java.io.File
import java.util.concurrent.TimeUnit

data class FuseRuntimeState(
    val rootAvailable: Boolean = false,
    val rootProvider: String = "",
    val fuseDevicePresent: Boolean = false,
    val fuseBinaryReady: Boolean = false,
    val isMounted: Boolean = false,
    val mountedPath: String = "",
    val staleMountCount: Int = 0,
    val busy: Boolean = false,
    val lastError: String? = null,
    val pendingUploads: List<PendingFuseUpload> = emptyList()
)

/**
 * 管理 Android Root FUSE 纯 Go 守护进程（librockpan_fuse.so）的探测、僵死清理、挂/卸与待重传队列。
 * 全程通过 su -mm 在全局命名空间挂载，配置文件 0600 用完即删，严禁将任何凭据拼入命令行参数。
 */
object AndroidFuseMountManager {

    private val _state = MutableStateFlow(FuseRuntimeState())
    val state: StateFlow<FuseRuntimeState> = _state.asStateFlow()

    private val _summary = MutableStateFlow(MountBarSnapshot())
    val summary: StateFlow<MountBarSnapshot> = _summary.asStateFlow()

    @Volatile
    private var activeProcess: Process? = null

    @Volatile
    private var activeMountPoint: String = ""

    fun syncFromStatus(status: LocalMountStatusDto) {
        val fs = _state.value
        _summary.update {
            it.copy(
                mountedCount = status.mountedCount,
                totalCount = status.totalCount,
                localWebDavEnabled = status.webdav.enabled,
                localWebDavPort = status.webdav.port,
                lanWebDavActive = status.lan.active,
                lanBaseUrl = status.lan.baseUrl,
                fuseMounted = fs.isMounted,
                fuseMountedPath = fs.mountedPath,
                pendingUploadCount = fs.pendingUploads.size
            )
        }
    }

    fun notifySafRootsChanged(context: Context) {
        runCatching {
            val uri = DocumentsContract.buildRootsUri(CoreBridge.AUTHORITY)
            context.applicationContext.contentResolver.notifyChange(uri, null)
        }
    }

    fun stageDir(context: Context): File =
        File(context.applicationContext.cacheDir, "rockpan-fuse-stage").apply { mkdirs() }

    private fun fuseBinary(context: Context): File =
        File(context.applicationContext.applicationInfo.nativeLibraryDir, "librockpan_fuse.so")

    suspend fun refreshState(
        context: Context,
        targetRootDir: String = AndroidFuseMountHelpers.DEFAULT_MOUNT_ROOT
    ) = withContext(Dispatchers.IO) {
        val appCtx = context.applicationContext
        val binReady = fuseBinary(appCtx).exists()
        val devFuse = File("/dev/fuse").exists()
        val suVer = runSimpleCommand(listOf("su", "-v"), timeoutSec = 4)
        val rootOk = suVer.first == 0 || (File("/system/xbin/su").exists() || File("/system/bin/su").exists())
        val provider = if (suVer.first == 0) AndroidFuseMountHelpers.classifySuProvider(suVer.second) else if (rootOk) "Root" else ""

        val mountsText = readProcMounts(rootOk)
        val foundMounts = AndroidFuseMountHelpers.parseProcMountsForTarget(mountsText, targetRootDir)
        val procAlive = activeProcess?.isAlive == true
        val isMounted = foundMounts.isNotEmpty() && procAlive
        val staleCount = if (!procAlive) foundMounts.size else 0
        val pending = AndroidFuseMountHelpers.readPendingUploadsFile(stageDir(appCtx))

        val resolvedMountedPath = if (isMounted) foundMounts.first() else ""
        _state.update {
            it.copy(
                rootAvailable = rootOk,
                rootProvider = provider,
                fuseDevicePresent = devFuse,
                fuseBinaryReady = binReady,
                isMounted = isMounted,
                mountedPath = resolvedMountedPath,
                staleMountCount = staleCount,
                pendingUploads = pending
            )
        }
        _summary.update {
            it.copy(
                fuseMounted = isMounted,
                fuseMountedPath = resolvedMountedPath,
                pendingUploadCount = pending.size
            )
        }
    }

    /**
     * App 启动时自动探测并 lazy umount 清理异常退出残留的 FUSE 僵死挂载点，绝不静默重挂。
     */
    suspend fun cleanupStaleMountsOnBoot(
        context: Context,
        targetRootDir: String = AndroidFuseMountHelpers.DEFAULT_MOUNT_ROOT
    ) = withContext(Dispatchers.IO) {
        if (activeProcess?.isAlive == true) return@withContext
        val suVer = runSimpleCommand(listOf("su", "-v"), timeoutSec = 3)
        if (suVer.first != 0) return@withContext
        val found = AndroidFuseMountHelpers.parseProcMountsForTarget(readProcMounts(true), targetRootDir)
        found.reversed().forEach { mp ->
            runSuMm("umount -l ${AndroidFuseMountHelpers.shellQuote(mp)}", timeoutSec = 5)
        }
        refreshState(context, targetRootDir)
    }

    suspend fun cleanupStaleMounts(
        context: Context,
        targetRootDir: String
    ): Result<Int> = withContext(Dispatchers.IO) {
        _state.update { it.copy(busy = true, lastError = null) }
        try {
            val found = AndroidFuseMountHelpers.parseProcMountsForTarget(readProcMounts(true), targetRootDir)
            if (found.isEmpty()) {
                refreshState(context, targetRootDir)
                return@withContext Result.success(0)
            }
            if (activeProcess?.isAlive == true && activeMountPoint == AndroidFuseMountHelpers.normalizePath(targetRootDir)) {
                runCatching { activeProcess?.destroy() }
                activeProcess = null
            }
            found.reversed().forEach { mp ->
                runSuMm("umount -l ${AndroidFuseMountHelpers.shellQuote(mp)}", timeoutSec = 6)
            }
            refreshState(context, targetRootDir)
            Result.success(found.size)
        } catch (err: Exception) {
            _state.update { it.copy(lastError = err.message ?: "清理僵死挂载失败") }
            Result.failure(err)
        } finally {
            _state.update { it.copy(busy = false) }
        }
    }

    suspend fun mountFuse(
        context: Context,
        status: LocalMountStatusDto,
        endpoints: CoreEndpoints
    ): Result<String> = withContext(Dispatchers.IO) {
        val appCtx = context.applicationContext
        val rootDir = status.fuse.rootDir.ifBlank { AndroidFuseMountHelpers.DEFAULT_MOUNT_ROOT }
        AndroidFuseMountHelpers.validateMountRootPath(rootDir)?.let { msg ->
            _state.update { it.copy(lastError = msg) }
            return@withContext Result.failure(IllegalArgumentException(msg))
        }
        val bin = fuseBinary(appCtx)
        if (!bin.exists()) {
            val msg = "当前安装包未包含 FUSE 守护组件（librockpan_fuse.so）"
            _state.update { it.copy(lastError = msg) }
            return@withContext Result.failure(IllegalStateException(msg))
        }
        if (!status.webdav.enabled || status.webdav.davRootUrl.isBlank()) {
            val msg = "请先开启本机固定 WebDAV 服务，再启动 Root FUSE 挂载"
            _state.update { it.copy(lastError = msg) }
            return@withContext Result.failure(IllegalStateException(msg))
        }

        _state.update { it.copy(busy = true, lastError = null) }
        var cfgFile: File? = null
        try {
            // 挂盘前自动清理同路径僵死挂载，杜绝 Transport endpoint is not connected。
            val stale = AndroidFuseMountHelpers.parseProcMountsForTarget(readProcMounts(true), rootDir)
            stale.reversed().forEach { mp ->
                runSuMm("umount -l ${AndroidFuseMountHelpers.shellQuote(mp)}", timeoutSec = 5)
            }

            val qRoot = AndroidFuseMountHelpers.shellQuote(rootDir)
            val mkdirRes = runSuMm("mkdir -p $qRoot && chmod 0777 $qRoot", timeoutSec = 5)
            if (mkdirRes.first != 0) {
                throw IllegalStateException("Root 授权失败或无法创建挂载目录：$rootDir")
            }

            val uid = android.os.Process.myUid()
            val cfgDir = File(appCtx.filesDir, "fuse-runtime").apply { mkdirs() }
            cfgFile = File(cfgDir, "fuse-cfg.json")
            val payload = JSONObject()
                .put("endpoint", status.webdav.baseUrl.ifBlank { status.webdav.davRootUrl.trimEnd('/') })
                .put("auth_user", status.webdav.basicUser)
                .put("auth_key", status.webdav.basicKey)
                .put("api_base_url", endpoints.apiBaseUrl)
                .put("api_auth_key", endpoints.apiToken)
                .put("mount_point", rootDir)
                .put("staging_dir", stageDir(appCtx).absolutePath)
                .put("nomedia", status.fuse.nomedia)
                .put("write_cache_mb", status.fuse.writeCacheMb)
                .put("sync_threshold_mb", status.fuse.syncThresholdMb)
                .put("uid", uid)
                .put("gid", 9997) // everybody 组，确保共享存储与第三方 App 互通
                .put("attr_ttl_sec", 2)
            cfgFile.writeText(payload.toString())
            runCatching { android.system.Os.chmod(cfgFile.absolutePath, 384) } // 0600

            val cmd = "${AndroidFuseMountHelpers.shellQuote(bin.absolutePath)} --config-file ${AndroidFuseMountHelpers.shellQuote(cfgFile.absolutePath)}"
            val proc = ProcessBuilder("su", "-mm", "-c", cmd)
                .redirectErrorStream(true)
                .start()
            val tailLog = StringBuilder()
            Thread({
                runCatching {
                    val buf = CharArray(512)
                    proc.inputStream.bufferedReader().use { reader ->
                        while (true) {
                            val n = reader.read(buf)
                            if (n < 0) break
                            synchronized(tailLog) {
                                tailLog.append(buf, 0, n)
                                if (tailLog.length > 2048) {
                                    tailLog.delete(0, tailLog.length - 2048)
                                }
                            }
                        }
                    }
                }
            }, "RockPanFuseDrain").apply {
                isDaemon = true
                start()
            }
            activeProcess = proc
            activeMountPoint = AndroidFuseMountHelpers.normalizePath(rootDir)

            var mounted = false
            for (attempt in 0 until 20) {
                delay(200)
                val found = AndroidFuseMountHelpers.parseProcMountsForTarget(readProcMounts(true), rootDir)
                if (found.isNotEmpty()) {
                    mounted = true
                    break
                }
                if (!proc.isAlive) {
                    val out = synchronized(tailLog) { tailLog.toString().trim() }
                    throw IllegalStateException(out.ifBlank { "FUSE 守护进程启动后意外退出（exit=${proc.exitValue()}）" })
                }
            }
            if (!mounted) {
                runCatching { proc.destroy() }
                activeProcess = null
                throw IllegalStateException("等待内核挂载点超时，请确认设备支持 /dev/fuse 与 Root 权限")
            }

            refreshState(appCtx, rootDir)
            notifySafRootsChanged(appCtx)
            Result.success(rootDir)
        } catch (err: Exception) {
            cfgFile?.delete()
            val msg = err.message ?: "启动 Root FUSE 挂载失败"
            _state.update { it.copy(lastError = msg, isMounted = false) }
            Result.failure(err)
        } finally {
            _state.update { it.copy(busy = false) }
        }
    }

    suspend fun unmountFuse(
        context: Context,
        targetRootDir: String = activeMountPoint.ifBlank { AndroidFuseMountHelpers.DEFAULT_MOUNT_ROOT }
    ) = withContext(Dispatchers.IO) {
        _state.update { it.copy(busy = true, lastError = null) }
        try {
            val proc = activeProcess
            if (proc != null && proc.isAlive) {
                runCatching { proc.destroy() }
                runCatching { proc.waitFor(2, TimeUnit.SECONDS) }
                if (proc.isAlive) {
                    runCatching { proc.destroyForcibly() }
                }
            }
            activeProcess = null
            val qRoot = AndroidFuseMountHelpers.shellQuote(targetRootDir)
            runSuMm("umount $qRoot 2>/dev/null || umount -l $qRoot 2>/dev/null || true", timeoutSec = 5)
            activeMountPoint = ""
            refreshState(context, targetRootDir)
            notifySafRootsChanged(context)
        } finally {
            _state.update { it.copy(busy = false) }
        }
    }

    suspend fun unmountAll(context: Context) {
        val target = activeMountPoint.ifBlank { AndroidFuseMountHelpers.DEFAULT_MOUNT_ROOT }
        if (activeProcess?.isAlive == true || _state.value.isMounted || _state.value.staleMountCount > 0) {
            unmountFuse(context, target)
        }
        _summary.update {
            it.copy(
                mountedCount = 0,
                localWebDavEnabled = false,
                lanWebDavActive = false,
                lanBaseUrl = "",
                fuseMounted = false,
                fuseMountedPath = ""
            )
        }
        notifySafRootsChanged(context)
    }

    suspend fun retryPendingUpload(
        context: Context,
        apiClient: RockPanApiClient,
        item: PendingFuseUpload
    ): Result<Unit> = withContext(Dispatchers.IO) {
        try {
            apiClient.commitStagedUpload(
                CommitStageRequest(
                    vfsPath = item.vfsPath,
                    stageFile = item.stageFile,
                    async = false,
                    deleteStage = true
                )
            )
            removePendingItem(context, item.id, deleteStageFile = false)
            Result.success(Unit)
        } catch (err: Exception) {
            Result.failure(err)
        }
    }

    suspend fun discardPendingUpload(
        context: Context,
        item: PendingFuseUpload
    ) = withContext(Dispatchers.IO) {
        removePendingItem(context, item.id, deleteStageFile = true)
    }

    private fun removePendingItem(context: Context, id: String, deleteStageFile: Boolean) {
        val dir = stageDir(context)
        val current = AndroidFuseMountHelpers.readPendingUploadsFile(dir)
        val target = current.firstOrNull { it.id == id }
        if (deleteStageFile && target != null) {
            runCatching { File(target.stageFile).delete() }
        }
        val remaining = current.filterNot { it.id == id }
        val file = File(dir, "pending_uploads.json")
        runCatching { file.writeText(AndroidFuseMountHelpers.formatPendingUploadsJson(remaining)) }
        _state.update { it.copy(pendingUploads = remaining) }
        _summary.update { it.copy(pendingUploadCount = remaining.size) }
    }

    private fun readProcMounts(useSu: Boolean): String {
        if (useSu) {
            val suRes = runSuMm("cat /proc/mounts", timeoutSec = 4)
            if (suRes.first == 0 && suRes.second.isNotBlank()) {
                return suRes.second
            }
        }
        return runCatching { File("/proc/mounts").readText() }.getOrDefault("")
    }

    private fun runSuMm(shellCmd: String, timeoutSec: Long): Pair<Int, String> =
        runSimpleCommand(listOf("su", "-mm", "-c", shellCmd), timeoutSec)

    private fun runSimpleCommand(cmd: List<String>, timeoutSec: Long): Pair<Int, String> {
        return runCatching {
            val proc = ProcessBuilder(cmd).redirectErrorStream(true).start()
            val finished = proc.waitFor(timeoutSec, TimeUnit.SECONDS)
            if (!finished) {
                proc.destroyForcibly()
                return@runCatching -1 to "command timeout"
            }
            val output = runCatching { proc.inputStream.bufferedReader().readText() }.getOrDefault("")
            proc.exitValue() to output
        }.getOrDefault(-1 to "")
    }
}
