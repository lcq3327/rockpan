package io.rockpan.app.data.transfer

import android.app.DownloadManager
import android.content.ContentResolver
import android.content.Context
import android.content.Intent
import android.net.Uri
import android.os.Environment
import android.provider.OpenableColumns
import io.rockpan.app.ui.screens.files.sanitizeDownloadFilename
import okhttp3.MediaType
import okhttp3.MediaType.Companion.toMediaTypeOrNull
import okhttp3.RequestBody
import okio.BufferedSink
import java.io.IOException

/**
 * 直接从 Android ContentResolver 流式写入 OkHttp 请求体，避免将大文件整包读入内存。
 */
class ContentUriRequestBody(
    private val contentResolver: ContentResolver,
    private val uri: Uri,
    private val mimeType: String?,
    private val knownLength: Long = -1L
) : RequestBody() {

    override fun contentType(): MediaType? {
        return mimeType?.trim()?.takeIf { it.contains("/") }?.toMediaTypeOrNull()
            ?: "application/octet-stream".toMediaTypeOrNull()
    }

    override fun contentLength(): Long = if (knownLength >= 0L) knownLength else -1L

    override fun writeTo(sink: BufferedSink) {
        val input = contentResolver.openInputStream(uri)
            ?: throw IOException("无法打开所选本地文件流")
        input.use { stream ->
            val buf = ByteArray(64 * 1024)
            while (true) {
                val read = stream.read(buf)
                if (read <= 0) break
                sink.write(buf, 0, read)
            }
        }
    }
}

object AndroidFileBridge {

    fun queryDisplayNameAndSize(context: Context, uri: Uri): Pair<String, Long> {
        var displayName = "upload-${System.currentTimeMillis()}"
        var size = -1L
        runCatching {
            context.contentResolver.query(
                uri,
                arrayOf(OpenableColumns.DISPLAY_NAME, OpenableColumns.SIZE),
                null,
                null,
                null
            )?.use { cursor ->
                if (cursor.moveToFirst()) {
                    val nameIdx = cursor.getColumnIndex(OpenableColumns.DISPLAY_NAME)
                    if (nameIdx >= 0 && !cursor.isNull(nameIdx)) {
                        val candidate = cursor.getString(nameIdx)?.trim().orEmpty()
                        if (candidate.isNotEmpty()) displayName = candidate
                    }
                    val sizeIdx = cursor.getColumnIndex(OpenableColumns.SIZE)
                    if (sizeIdx >= 0 && !cursor.isNull(sizeIdx)) {
                        size = cursor.getLong(sizeIdx)
                    }
                }
            }
        }
        return sanitizeDownloadFilename(displayName, "upload.bin") to size
    }

    fun isLoopbackHttpUrl(rawUrl: String): Boolean {
        val uri = runCatching { Uri.parse(rawUrl.trim()) }.getOrNull() ?: return false
        val scheme = uri.scheme?.lowercase().orEmpty()
        val host = uri.host?.lowercase().orEmpty()
        return (scheme == "http" || scheme == "https") &&
            (host == "127.0.0.1" || host == "localhost")
    }

    fun enqueueLoopbackDownload(
        context: Context,
        streamUrl: String,
        fileName: String,
        mimeType: String?
    ): Result<String> {
        if (!isLoopbackHttpUrl(streamUrl)) {
            return Result.failure(IllegalArgumentException("已拦截非本机安全下载链接"))
        }
        val dm = context.getSystemService(Context.DOWNLOAD_SERVICE) as? DownloadManager
            ?: return Result.failure(IllegalStateException("系统下载服务不可用"))
        val safeName = sanitizeDownloadFilename(fileName, "rockpan-download")
        val uri = Uri.parse(streamUrl.trim())
        val req = DownloadManager.Request(uri).apply {
            mimeType?.trim()?.takeIf { it.contains("/") }?.let { setMimeType(it) }
            setTitle(safeName)
            setDescription("RockPan 本机安全下载")
            setNotificationVisibility(DownloadManager.Request.VISIBILITY_VISIBLE_NOTIFY_COMPLETED)
        }
        return runCatching {
            req.setDestinationInExternalPublicDir(Environment.DIRECTORY_DOWNLOADS, safeName)
            dm.enqueue(req)
            safeName
        }.recoverCatching {
            req.setDestinationInExternalFilesDir(context, Environment.DIRECTORY_DOWNLOADS, safeName)
            dm.enqueue(req)
            safeName
        }
    }

    fun openLoopbackExternalPlayer(
        context: Context,
        streamUrl: String,
        mimeType: String?,
        title: String?
    ): Boolean {
        if (!isLoopbackHttpUrl(streamUrl)) return false
        val uri = Uri.parse(streamUrl.trim())
        val safeMime = mimeType?.trim()?.takeIf { it.contains("/") } ?: "*/*"
        val viewIntent = Intent(Intent.ACTION_VIEW).apply {
            setDataAndType(uri, safeMime)
            addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
            if (!title.isNullOrBlank()) {
                putExtra("title", title.trim())
            }
        }
        val chooser = Intent.createChooser(viewIntent, "选择应用打开").apply {
            addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
        }
        return runCatching { context.startActivity(chooser) }.isSuccess ||
            runCatching { context.startActivity(viewIntent) }.isSuccess
    }
}
