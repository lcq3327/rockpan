package io.rockpan.app.data.cache

import android.content.Context
import coil3.ImageLoader
import coil3.disk.DiskCache
import coil3.memory.MemoryCache
import coil3.network.okhttp.OkHttpNetworkFetcherFactory
import okhttp3.OkHttpClient
import okio.Path.Companion.toOkioPath
import java.io.File

/**
 * 安卓端双桶私有缩略图缓存（见 D-024 对 D-020 的修订）：
 * - 普通目录存于 cacheDir/thumbs_plain（上限 128 MiB）；
 * - Crypt 加密作用域目录隔离存于 cacheDir/thumbs_crypt（上限 64 MiB），
 *   在保险箱锁定或手动清理缓存时自动整目录清空。
 */
class ThumbnailCacheManager(
    cacheRootDir: File,
    private val context: Context? = null,
    private val httpClientProvider: (() -> OkHttpClient)? = null
) {
    val plainCacheDir: File = File(cacheRootDir, PLAIN_DIR_NAME).apply { mkdirs() }
    val cryptCacheDir: File = File(cacheRootDir, CRYPT_DIR_NAME).apply { mkdirs() }
    val pdfTempDir: File = File(cacheRootDir, PDF_TEMP_DIR_NAME).apply { mkdirs() }

    @Volatile
    private var plainLoader: ImageLoader? = null

    @Volatile
    private var cryptLoader: ImageLoader? = null

    fun imageLoaderFor(isCryptScope: Boolean): ImageLoader {
        val ctx = checkNotNull(context) { "ThumbnailCacheManager 需要 Context 才能创建 Coil ImageLoader" }
        val client = checkNotNull(httpClientProvider?.invoke()) {
            "ThumbnailCacheManager 需要 OkHttpClient 才能创建 Coil ImageLoader"
        }
        return if (isCryptScope) {
            cryptLoader ?: synchronized(this) {
                cryptLoader ?: buildImageLoader(ctx, client, cryptCacheDir, CRYPT_MAX_BYTES)
                    .also { cryptLoader = it }
            }
        } else {
            plainLoader ?: synchronized(this) {
                plainLoader ?: buildImageLoader(ctx, client, plainCacheDir, PLAIN_MAX_BYTES)
                    .also { plainLoader = it }
            }
        }
    }

    /**
     * 清空 Crypt 加密目录缩略图磁盘缓存、对应内存缓存与临时 PDF 预览文件（保险箱锁定时必须调用）。
     */
    @Synchronized
    fun clearCryptCache(): Long {
        cryptLoader?.memoryCache?.clear()
        val freed = directorySizeBytes(cryptCacheDir) + directorySizeBytes(pdfTempDir)
        wipeDirectoryContents(cryptCacheDir)
        wipeDirectoryContents(pdfTempDir)
        return freed
    }

    /**
     * 清空普通与加密双桶全部缩略图缓存与临时 PDF 预览文件。
     */
    @Synchronized
    fun clearAllCaches(): Long {
        plainLoader?.memoryCache?.clear()
        cryptLoader?.memoryCache?.clear()
        val freed = directorySizeBytes(plainCacheDir) +
            directorySizeBytes(cryptCacheDir) +
            directorySizeBytes(pdfTempDir)
        wipeDirectoryContents(plainCacheDir)
        wipeDirectoryContents(cryptCacheDir)
        wipeDirectoryContents(pdfTempDir)
        return freed
    }

    fun cacheSizeBytes(): Pair<Long, Long> {
        return directorySizeBytes(plainCacheDir) to directorySizeBytes(cryptCacheDir)
    }

    private fun buildImageLoader(
        ctx: Context,
        client: OkHttpClient,
        diskDir: File,
        maxDiskBytes: Long
    ): ImageLoader {
        diskDir.mkdirs()
        return ImageLoader.Builder(ctx)
            .components {
                add(OkHttpNetworkFetcherFactory(callFactory = { client }))
            }
            .memoryCache {
                MemoryCache.Builder()
                    .maxSizePercent(ctx, 0.15)
                    .build()
            }
            .diskCache {
                DiskCache.Builder()
                    .directory(diskDir.toOkioPath())
                    .maxSizeBytes(maxDiskBytes)
                    .build()
            }
            .build()
    }

    private fun wipeDirectoryContents(dir: File) {
        if (!dir.exists()) {
            dir.mkdirs()
            return
        }
        dir.listFiles()?.forEach { child ->
            child.deleteRecursively()
        }
    }

    private fun directorySizeBytes(dir: File): Long {
        if (!dir.exists()) return 0L
        return dir.walkTopDown()
            .filter { it.isFile }
            .sumOf { it.length() }
    }

    companion object {
        const val PLAIN_DIR_NAME = "thumbs_plain"
        const val CRYPT_DIR_NAME = "thumbs_crypt"
        const val PDF_TEMP_DIR_NAME = "pdf_preview"
        const val PLAIN_MAX_BYTES = 128L * 1024L * 1024L
        const val CRYPT_MAX_BYTES = 64L * 1024L * 1024L
    }
}
