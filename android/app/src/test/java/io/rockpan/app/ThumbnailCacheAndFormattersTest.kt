package io.rockpan.app

import io.rockpan.app.data.cache.ThumbnailCacheManager
import io.rockpan.app.utils.formatByteSize
import io.rockpan.app.utils.formatMiddleEllipsis
import io.rockpan.app.utils.formatRelativeTime
import io.rockpan.app.utils.formatTransferRate
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test
import java.io.File
import java.nio.file.Files

class ThumbnailCacheAndFormattersTest {

    @Test
    fun `clearCryptCache wipes only encrypted bucket`() {
        val tempRoot = Files.createTempDirectory("rockpan-thumb-test").toFile()
        try {
            val mgr = ThumbnailCacheManager(cacheRootDir = tempRoot)
            val plainFile = File(mgr.plainCacheDir, "plain.bin").apply { writeBytes(ByteArray(128)) }
            val cryptFile = File(mgr.cryptCacheDir, "crypt.bin").apply { writeBytes(ByteArray(256)) }

            val (plainBefore, cryptBefore) = mgr.cacheSizeBytes()
            assertEquals(128L, plainBefore)
            assertEquals(256L, cryptBefore)

            val freedCrypt = mgr.clearCryptCache()
            assertEquals(256L, freedCrypt)
            assertTrue(plainFile.exists())
            assertFalse(cryptFile.exists())

            val freedAll = mgr.clearAllCaches()
            assertEquals(128L, freedAll)
            assertFalse(plainFile.exists())
        } finally {
            tempRoot.deleteRecursively()
        }
    }

    @Test
    fun `formatByteSize formats common units`() {
        assertEquals("--", formatByteSize(-1L))
        assertEquals("0 B", formatByteSize(0L))
        assertEquals("512 B", formatByteSize(512L))
        assertEquals("2 KiB", formatByteSize(2048L))
        assertEquals("1.5 MiB", formatByteSize(1572864L))
        assertEquals("2.0 GiB", formatByteSize(2L * 1024L * 1024L * 1024L))
        assertEquals("0 B/s", formatTransferRate(0L))
        assertEquals("1.5 MiB/s", formatTransferRate(1572864L))
    }

    @Test
    fun `formatMiddleEllipsis preserves file extension`() {
        assertEquals("short.txt", formatMiddleEllipsis("short.txt", maxChars = 20))
        val movie = "VeryLongMovieTitle_2026_Remux_HDR_2160p_HEVC.mkv"
        val truncated = formatMiddleEllipsis(movie, maxChars = 24)
        assertTrue(truncated.contains("…"))
        assertTrue(truncated.endsWith(".mkv"))
        assertTrue(truncated.length <= 24)

        val noExt = "abcdefghijklmnopqrstuvwxyz0123456789"
        val noExtTrunc = formatMiddleEllipsis(noExt, maxChars = 16)
        assertTrue(noExtTrunc.contains("…"))
        assertEquals(16, noExtTrunc.length)
    }

    @Test
    fun `formatRelativeTime covers common ranges`() {
        val now = 1_766_600_000L
        assertEquals("", formatRelativeTime(0L, now))
        assertEquals("刚刚", formatRelativeTime(now - 20L, now))
        assertEquals("5 分钟前", formatRelativeTime(now - 300L, now))
        assertEquals("3 小时前", formatRelativeTime(now - 10_800L, now))
        assertEquals("昨天", formatRelativeTime(now - 90_000L, now))
        assertEquals("4 天前", formatRelativeTime(now - 4L * 86_400L, now))
        assertTrue(formatRelativeTime(now - 30L * 86_400L, now).matches(Regex("""\d{4}-\d{2}-\d{2}""")))
    }
}
