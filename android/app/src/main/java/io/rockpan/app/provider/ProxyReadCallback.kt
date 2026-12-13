package io.rockpan.app.provider

import android.os.CancellationSignal
import android.os.ProxyFileDescriptorCallback
import android.system.ErrnoException
import android.system.OsConstants
import java.io.IOException
import java.net.HttpURLConnection
import java.net.URL
import java.util.concurrent.atomic.AtomicBoolean

/**
 * 面向 Android StorageManager.openProxyFileDescriptor 的只读随机访问回调。
 * 将内核 FUSE 的任意 (offset, size) 读请求直连转交 Go 侧本机 127.0.0.1 分块 LRU Range 端点，
 * 全程零 Base64 JSON 拷贝与零 JVM 整文件缓冲。
 */
class ProxyReadCallback(
    private val handleId: String,
    private val fileSize: Long,
    private val readUrl: String,
    private val authHeader: String,
    private val authCode: String,
    private val signal: CancellationSignal? = null,
    private val onReleaseHandle: (String) -> Unit
) : ProxyFileDescriptorCallback() {

    private val released = AtomicBoolean(false)

    @Volatile
    private var activeConnection: HttpURLConnection? = null

    init {
        runCatching {
            signal?.setOnCancelListener {
                runCatching { activeConnection?.disconnect() }
            }
        }
    }

    override fun onGetSize(): Long {
        if (released.get()) {
            throw ErrnoException("onGetSize", OsConstants.EBADF)
        }
        return fileSize
    }

    override fun onRead(offset: Long, size: Int, data: ByteArray): Int {
        if (released.get()) {
            throw ErrnoException("onRead", OsConstants.EBADF)
        }
        if (signal?.isCanceled == true) {
            throw ErrnoException("onRead", OsConstants.EINTR)
        }
        if (offset < 0L || size < 0) {
            throw ErrnoException("onRead", OsConstants.EINVAL)
        }
        if (size == 0 || data.isEmpty() || offset >= fileSize) {
            return 0
        }

        val want = minOf(size.toLong(), data.size.toLong(), fileSize - offset).toInt()
        if (want <= 0) {
            return 0
        }
        val endInclusive = offset + want.toLong() - 1L

        var conn: HttpURLConnection? = null
        try {
            conn = (URL(readUrl).openConnection() as HttpURLConnection).apply {
                connectTimeout = CONNECT_TIMEOUT_MS
                readTimeout = READ_TIMEOUT_MS
                requestMethod = "GET"
                useCaches = false
                instanceFollowRedirects = false
                setRequestProperty("Range", "bytes=$offset-$endInclusive")
                setRequestProperty(authHeader, authCode)
            }
            activeConnection = conn

            if (released.get()) {
                throw ErrnoException("onRead", OsConstants.EBADF)
            }
            if (signal?.isCanceled == true) {
                throw ErrnoException("onRead", OsConstants.EINTR)
            }

            val code = conn.responseCode
            when {
                code == HttpURLConnection.HTTP_PARTIAL ||
                    (code == HttpURLConnection.HTTP_OK && offset == 0L) -> {
                    conn.inputStream.use { input ->
                        var totalRead = 0
                        while (totalRead < want) {
                            if (released.get()) {
                                throw ErrnoException("onRead", OsConstants.EBADF)
                            }
                            if (signal?.isCanceled == true) {
                                throw ErrnoException("onRead", OsConstants.EINTR)
                            }
                            val n = input.read(data, totalRead, want - totalRead)
                            if (n < 0) {
                                break
                            }
                            totalRead += n
                        }
                        if (totalRead == 0) {
                            throw ErrnoException("onRead", OsConstants.EIO)
                        }
                        return totalRead
                    }
                }

                code == HTTP_RANGE_NOT_SATISFIABLE -> {
                    runCatching { conn.errorStream?.close() }
                    return 0
                }

                code == HttpURLConnection.HTTP_NOT_FOUND -> {
                    runCatching { conn.errorStream?.close() }
                    conn.disconnect()
                    throw ErrnoException("onRead", OsConstants.ENOENT)
                }

                code == HttpURLConnection.HTTP_UNAUTHORIZED ||
                    code == HttpURLConnection.HTTP_FORBIDDEN -> {
                    runCatching { conn.errorStream?.close() }
                    conn.disconnect()
                    throw ErrnoException("onRead", OsConstants.EACCES)
                }

                else -> {
                    runCatching { conn.errorStream?.close() }
                    conn.disconnect()
                    throw ErrnoException("onRead", OsConstants.EIO)
                }
            }
        } catch (e: IOException) {
            runCatching { conn?.disconnect() }
            if (released.get()) {
                throw ErrnoException("onRead", OsConstants.EBADF, e)
            }
            if (signal?.isCanceled == true) {
                throw ErrnoException("onRead", OsConstants.EINTR, e)
            }
            throw ErrnoException("onRead", OsConstants.EIO, e)
        } finally {
            if (activeConnection === conn) {
                activeConnection = null
            }
        }
    }

    override fun onWrite(offset: Long, size: Int, data: ByteArray): Int {
        throw ErrnoException("onWrite", OsConstants.EROFS)
    }

    override fun onFsync() {
        if (released.get()) {
            throw ErrnoException("onFsync", OsConstants.EBADF)
        }
    }

    override fun onRelease() {
        if (!released.compareAndSet(false, true)) {
            return
        }
        runCatching { signal?.setOnCancelListener(null) }
        runCatching { activeConnection?.disconnect() }
        runCatching { onReleaseHandle(handleId) }
    }

    companion object {
        const val DEFAULT_AUTH_HEADER = "X-RockPan-Proxy-Auth"
        private const val CONNECT_TIMEOUT_MS = 15_000
        private const val READ_TIMEOUT_MS = 30_000
        private const val HTTP_RANGE_NOT_SATISFIABLE = 416
    }
}
