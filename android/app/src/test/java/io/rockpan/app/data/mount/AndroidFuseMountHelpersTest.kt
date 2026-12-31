package io.rockpan.app.data.mount

import org.junit.Assert.assertEquals
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class AndroidFuseMountHelpersTest {

    @Test
    fun validateMountRootPathBlocksSensitiveDirsAndInjection() {
        assertNull(AndroidFuseMountHelpers.validateMountRootPath("/storage/emulated/0/RockPan"))
        assertNull(AndroidFuseMountHelpers.validateMountRootPath("/mnt/rockpan"))
        assertNotNull(AndroidFuseMountHelpers.validateMountRootPath(""))
        assertNotNull(AndroidFuseMountHelpers.validateMountRootPath("relative/path"))
        assertNotNull(AndroidFuseMountHelpers.validateMountRootPath("/system/bin"))
        assertNotNull(AndroidFuseMountHelpers.validateMountRootPath("/storage/emulated/0/../system"))
        assertNotNull(AndroidFuseMountHelpers.validateMountRootPath("/storage/emulated/0/RockPan;rm -rf /"))
    }

    @Test
    fun classifySuProviderMatchesPopularRoots() {
        assertEquals("Magisk", AndroidFuseMountHelpers.classifySuProvider("27.0:MAGISKSU"))
        assertEquals("KernelSU", AndroidFuseMountHelpers.classifySuProvider("11800:KernelSU"))
        assertEquals("APatch", AndroidFuseMountHelpers.classifySuProvider("10763 APatch"))
    }

    @Test
    fun parseProcMountsDetectsExactAndNestedRockPanMounts() {
        val sample = """
            /dev/fuse /storage/emulated fuse rw,nosuid,nodev 0 0
            rockpan /storage/emulated/0/RockPan fuse.rockpan rw,nosuid,nodev,allow_other 0 0
            rockpan /storage/emulated/0/RockPan/Drive\040A fuse.rockpan rw 0 0
            /dev/block/dm-5 /data f2fs rw 0 0
        """.trimIndent()
        val found = AndroidFuseMountHelpers.parseProcMountsForTarget(sample, "/storage/emulated/0/RockPan")
        assertEquals(
            listOf("/storage/emulated/0/RockPan", "/storage/emulated/0/RockPan/Drive A"),
            found
        )
        assertTrue(AndroidFuseMountHelpers.parseProcMountsForTarget(sample, "/mnt/other").isEmpty())
    }

    @Test
    fun shellQuoteEscapesSingleQuotes() {
        assertEquals("'a'\"'\"'b'", AndroidFuseMountHelpers.shellQuote("a'b"))
    }

    @Test
    fun parsePendingUploadsRoundTrip() {
        val raw = """
            [
              {
                "id": "stg-1",
                "vfs_path": "/drive/notes/todo.md",
                "stage_file": "/data/user/0/io.rockpan.app/cache/fuse-stage/stg-1.part",
                "size_bytes": 128,
                "error": "offline",
                "updated_at": 1700000000
              }
            ]
        """.trimIndent()
        val parsed = AndroidFuseMountHelpers.parsePendingUploadsJson(raw)
        assertEquals(1, parsed.size)
        assertEquals("todo.md", parsed[0].fileName)
        assertEquals(128L, parsed[0].sizeBytes)
        assertEquals("offline", parsed[0].error)
    }
}
