package io.rockpan.app.provider

import android.content.Context
import android.database.Cursor
import android.database.MatrixCursor
import android.os.CancellationSignal
import android.os.Handler
import android.os.HandlerThread
import android.os.Looper
import android.os.OperationCanceledException
import android.os.ParcelFileDescriptor
import android.os.storage.StorageManager
import android.provider.DocumentsContract.Document
import android.provider.DocumentsContract.Root
import android.provider.DocumentsProvider
import io.rockpan.app.R
import io.rockpan.app.core.BridgeException
import io.rockpan.app.core.CoreBridge
import org.json.JSONObject
import java.io.File
import java.io.FileNotFoundException
import java.io.IOException
import java.net.HttpURLConnection
import java.net.URL
import java.util.UUID
import java.util.concurrent.Executors

/**
 * 设计方案 §11.1：系统级 DocumentsProvider。
 * 将九大网盘直接注册进 Android 系统存储框架（SAF），微信、WPS、剪映与系统文件管理器可直接浏览、流播 >4GB 视频并保存写回。
 */
class RockPanDocumentsProvider : DocumentsProvider() {

    private val streamPool = Executors.newCachedThreadPool()
    private val ioCallbackHandler = Handler(Looper.getMainLooper())
    private val proxyHandlerThreadDelegate = lazy {
        HandlerThread("RockPanProxyFD").apply { start() }
    }
    private val proxyHandler by lazy {
        Handler(proxyHandlerThreadDelegate.value.looper)
    }

    override fun onCreate(): Boolean {
        val ctx = context ?: return false
        runCatching { CoreBridge.ensureStarted(ctx) }
        return true
    }

    override fun shutdown() {
        if (proxyHandlerThreadDelegate.isInitialized()) {
            proxyHandlerThreadDelegate.value.quitSafely()
        }
        streamPool.shutdown()
        super.shutdown()
    }

    override fun queryRoots(projection: Array<out String>?): Cursor {
        val ctx = requireContextCompat()
        CoreBridge.ensureStarted(ctx)

        val cols = projection ?: DEFAULT_ROOT_PROJECTION
        val cursor = MatrixCursor(cols)
        val data = CoreBridge.call(JSONObject().put("op", "roots"))
        val roots = data.optJSONArray("roots") ?: return cursor

        for (i in 0 until roots.length()) {
            val item = roots.optJSONObject(i) ?: continue
            val row = cursor.newRow()
            for (col in cols) {
                when (col) {
                    Root.COLUMN_ROOT_ID -> row.add(item.optString("rid"))
                    Root.COLUMN_DOCUMENT_ID -> row.add(item.optString("id"))
                    Root.COLUMN_TITLE -> row.add(item.optString("t", "RockPan"))
                    Root.COLUMN_SUMMARY -> row.add(item.optString("s", ""))
                    Root.COLUMN_FLAGS -> row.add(item.optInt("fl", Root.FLAG_LOCAL_ONLY))
                    Root.COLUMN_ICON -> row.add(android.R.drawable.ic_menu_upload)
                    Root.COLUMN_MIME_TYPES -> row.add("*/*")
                    else -> row.add(null)
                }
            }
        }
        return cursor
    }

    override fun queryDocument(documentId: String, projection: Array<out String>?): Cursor {
        CoreBridge.ensureStarted(requireContextCompat())
        val cols = projection ?: DEFAULT_DOCUMENT_PROJECTION
        val cursor = MatrixCursor(cols)
        val doc = callOrThrowFileNotFound(
            JSONObject().put("op", "stat").put("id", documentId)
        )
        appendDocRow(cursor, cols, doc)
        return cursor
    }

    override fun queryChildDocuments(
        parentDocumentId: String,
        projection: Array<out String>?,
        sortOrder: String?
    ): Cursor {
        CoreBridge.ensureStarted(requireContextCompat())
        val cols = projection ?: DEFAULT_DOCUMENT_PROJECTION
        val cursor = MatrixCursor(cols)
        val data = callOrThrowFileNotFound(
            JSONObject().put("op", "list").put("id", parentDocumentId)
        )
        val items = data.optJSONArray("items") ?: return cursor
        for (i in 0 until items.length()) {
            val doc = items.optJSONObject(i) ?: continue
            appendDocRow(cursor, cols, doc)
        }
        return cursor
    }

    override fun isChildDocument(parentDocumentId: String, documentId: String): Boolean {
        return try {
            CoreBridge.ensureStarted(requireContextCompat())
            val res = CoreBridge.call(
                JSONObject()
                    .put("op", "is_child")
                    .put("pid", parentDocumentId)
                    .put("id", documentId)
            )
            res.optBoolean("is_child", false)
        } catch (_: Exception) {
            false
        }
    }

    override fun createDocument(
        parentDocumentId: String,
        mimeType: String,
        displayName: String
    ): String {
        CoreBridge.ensureStarted(requireContextCompat())
        val doc = callOrThrowFileNotFound(
            JSONObject()
                .put("op", "create")
                .put("pid", parentDocumentId)
                .put("m", mimeType)
                .put("n", displayName)
        )
        return doc.getString("id")
    }

    override fun renameDocument(documentId: String, displayName: String): String {
        CoreBridge.ensureStarted(requireContextCompat())
        val doc = callOrThrowFileNotFound(
            JSONObject()
                .put("op", "rename")
                .put("id", documentId)
                .put("n", displayName)
        )
        return doc.getString("id")
    }

    override fun moveDocument(
        sourceDocumentId: String,
        sourceParentDocumentId: String,
        targetParentDocumentId: String
    ): String {
        CoreBridge.ensureStarted(requireContextCompat())
        val doc = callOrThrowFileNotFound(
            JSONObject()
                .put("op", "move")
                .put("id", sourceDocumentId)
                .put("pid", sourceParentDocumentId)
                .put("tid", targetParentDocumentId)
        )
        return doc.getString("id")
    }

    override fun deleteDocument(documentId: String) {
        CoreBridge.ensureStarted(requireContextCompat())
        callOrThrowFileNotFound(
            JSONObject().put("op", "remove").put("id", documentId)
        )
    }

    override fun openDocument(
        documentId: String,
        mode: String,
        signal: CancellationSignal?
    ): ParcelFileDescriptor {
        val ctx = requireContextCompat()
        CoreBridge.ensureStarted(ctx)
        val parsedMode = ParcelFileDescriptor.parseMode(mode)
        val isWrite = (parsedMode and ParcelFileDescriptor.MODE_WRITE_ONLY) != 0 ||
            (parsedMode and ParcelFileDescriptor.MODE_READ_WRITE) != 0 ||
            mode.contains('w')

        if (!isWrite) {
            if (signal?.isCanceled == true) {
                throw OperationCanceledException()
            }
            return openReadWithProxyOrFallback(ctx, documentId, signal)
        }

        // 写路径：落地私有缓存目录暂存文件，待调用方关闭描述符后由 Go 核心以 30s 空闲超时流式提交远端网盘
        val stageDir = File(ctx.cacheDir, "saf-write-stage").apply { mkdirs() }
        val stageFile = File(stageDir, "saf-${UUID.randomUUID()}.part")
        if (!stageFile.exists()) {
            stageFile.createNewFile()
        }

        return ParcelFileDescriptor.open(
            stageFile,
            ParcelFileDescriptor.MODE_WRITE_ONLY or ParcelFileDescriptor.MODE_TRUNCATE,
            ioCallbackHandler
        ) { closeErr ->
            if (closeErr != null) {
                stageFile.delete()
                return@open
            }
            streamPool.execute {
                runCatching {
                    CoreBridge.call(
                        JSONObject()
                            .put("op", "commit_write")
                            .put("id", documentId)
                            .put("sf", stageFile.absolutePath)
                            .put("ds", true)
                    )
                }.onFailure {
                    stageFile.delete()
                }
            }
        }
    }

    private fun openReadWithProxyOrFallback(
        ctx: Context,
        documentId: String,
        signal: CancellationSignal?
    ): ParcelFileDescriptor {
        val storageManager = ctx.getSystemService(StorageManager::class.java)
            ?: return openReadWithReliablePipe(documentId, signal)

        val proxyMeta = try {
            CoreBridge.call(JSONObject().put("op", "proxy_open").put("id", documentId))
        } catch (e: BridgeException) {
            if (e.errClass == "not_supported") {
                return openReadWithReliablePipe(documentId, signal)
            }
            throw FileNotFoundException("${e.errClass}: ${e.message}")
        }

        val handleId = proxyMeta.optString("hid", "")
        val size = proxyMeta.optLong("sz", -1L)
        val readUrl = proxyMeta.optString("read_url", "")
        val authHeader = proxyMeta.optString("auth_hdr", ProxyReadCallback.DEFAULT_AUTH_HEADER)
        val authCode = proxyMeta.optString("auth_tok", "")

        if (size < 0L || handleId.isBlank() || readUrl.isBlank() || authCode.isBlank()) {
            releaseProxyHandleQuietly(handleId)
            return openReadWithReliablePipe(documentId, signal)
        }

        val callback = ProxyReadCallback(
            handleId = handleId,
            fileSize = size,
            readUrl = readUrl,
            authHeader = authHeader,
            authCode = authCode,
            signal = signal,
            onReleaseHandle = ::releaseProxyHandleQuietly
        )

        return try {
            storageManager.openProxyFileDescriptor(
                ParcelFileDescriptor.MODE_READ_ONLY,
                callback,
                proxyHandler
            )
        } catch (_: IOException) {
            callback.onRelease()
            openReadWithReliablePipe(documentId, signal)
        } catch (_: UnsupportedOperationException) {
            callback.onRelease()
            openReadWithReliablePipe(documentId, signal)
        } catch (_: SecurityException) {
            callback.onRelease()
            openReadWithReliablePipe(documentId, signal)
        } catch (e: RuntimeException) {
            callback.onRelease()
            throw e
        }
    }

    private fun openReadWithReliablePipe(
        documentId: String,
        signal: CancellationSignal?
    ): ParcelFileDescriptor {
        val meta = callOrThrowFileNotFound(
            JSONObject().put("op", "open_read").put("id", documentId)
        )
        val streamUrl = meta.getString("stream_url")
        val pipe = ParcelFileDescriptor.createReliablePipe()
        val readEnd = pipe[0]
        val writeEnd = pipe[1]

        streamPool.execute {
            streamLoopbackToPipe(streamUrl, writeEnd, signal)
        }
        return readEnd
    }

    private fun releaseProxyHandleQuietly(handleId: String) {
        if (handleId.isBlank()) return
        runCatching {
            CoreBridge.call(JSONObject().put("op", "proxy_release").put("hid", handleId))
        }
    }

    private fun streamLoopbackToPipe(
        streamUrl: String,
        writeEnd: ParcelFileDescriptor,
        signal: CancellationSignal?
    ) {
        var conn: HttpURLConnection? = null
        try {
            conn = (URL(streamUrl).openConnection() as HttpURLConnection).apply {
                connectTimeout = 15_000
                readTimeout = 30_000
                requestMethod = "GET"
            }
            val code = conn.responseCode
            if (code >= 400) {
                writeEnd.closeWithError("Upstream HTTP status $code")
                return
            }
            ParcelFileDescriptor.AutoCloseOutputStream(writeEnd).use { out ->
                conn.inputStream.use { input ->
                    val buf = ByteArray(256 * 1024)
                    while (true) {
                        if (signal?.isCanceled == true) {
                            break
                        }
                        val n = input.read(buf)
                        if (n < 0) break
                        if (n > 0) {
                            out.write(buf, 0, n)
                        }
                    }
                    out.flush()
                }
            }
        } catch (e: IOException) {
            runCatching { writeEnd.closeWithError(e.message ?: "Stream interrupted") }
        } finally {
            conn?.disconnect()
            runCatching { writeEnd.close() }
        }
    }

    private fun appendDocRow(cursor: MatrixCursor, cols: Array<out String>, doc: JSONObject) {
        val row = cursor.newRow()
        for (col in cols) {
            when (col) {
                Document.COLUMN_DOCUMENT_ID -> row.add(doc.optString("id"))
                Document.COLUMN_DISPLAY_NAME -> row.add(doc.optString("n"))
                Document.COLUMN_MIME_TYPE -> row.add(doc.optString("m", "application/octet-stream"))
                Document.COLUMN_SIZE -> row.add(doc.optLong("sz", 0L))
                Document.COLUMN_LAST_MODIFIED -> row.add(doc.optLong("mt", 0L))
                Document.COLUMN_FLAGS -> row.add(doc.optInt("fl", 0))
                Document.COLUMN_ICON -> {
                    if (doc.optBoolean("dir", false)) {
                        row.add(null)
                    } else {
                        row.add(R.string.app_name.takeIf { false })
                    }
                }
                else -> row.add(null)
            }
        }
    }

    private fun callOrThrowFileNotFound(req: JSONObject): JSONObject {
        return try {
            CoreBridge.call(req)
        } catch (e: BridgeException) {
            throw FileNotFoundException("${e.errClass}: ${e.message}")
        }
    }

    private fun requireContextCompat() =
        context ?: throw IllegalStateException("DocumentsProvider context is not attached")

    companion object {
        private val DEFAULT_ROOT_PROJECTION = arrayOf(
            Root.COLUMN_ROOT_ID,
            Root.COLUMN_DOCUMENT_ID,
            Root.COLUMN_TITLE,
            Root.COLUMN_SUMMARY,
            Root.COLUMN_FLAGS,
            Root.COLUMN_ICON,
            Root.COLUMN_MIME_TYPES
        )

        private val DEFAULT_DOCUMENT_PROJECTION = arrayOf(
            Document.COLUMN_DOCUMENT_ID,
            Document.COLUMN_DISPLAY_NAME,
            Document.COLUMN_MIME_TYPE,
            Document.COLUMN_SIZE,
            Document.COLUMN_LAST_MODIFIED,
            Document.COLUMN_FLAGS
        )
    }
}
