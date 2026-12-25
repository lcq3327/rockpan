package io.rockpan.app

import io.rockpan.app.data.cache.ThumbnailCacheManager
import io.rockpan.app.utils.formatByteSize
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
}
