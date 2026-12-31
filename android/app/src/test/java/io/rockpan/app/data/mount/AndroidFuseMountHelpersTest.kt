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

    @Test
    fun validateMountSubdirNameChecksRules() {
        assertNull(AndroidFuseMountHelpers.validateMountSubdirName("百度网盘"))
        assertNull(AndroidFuseMountHelpers.validateMountSubdirName("My Movies 4K"))
        assertNotNull(AndroidFuseMountHelpers.validateMountSubdirName(""))
        assertNotNull(AndroidFuseMountHelpers.validateMountSubdirName("   "))
        assertNotNull(AndroidFuseMountHelpers.validateMountSubdirName("."))
        assertNotNull(AndroidFuseMountHelpers.validateMountSubdirName(".."))
        assertNotNull(AndroidFuseMountHelpers.validateMountSubdirName("a/b"))
        assertNotNull(AndroidFuseMountHelpers.validateMountSubdirName("a:b"))
        assertNotNull(AndroidFuseMountHelpers.validateMountSubdirName("a*b"))
        assertNotNull(AndroidFuseMountHelpers.validateMountSubdirName(".nomedia"))
        assertNotNull(AndroidFuseMountHelpers.validateMountSubdirName("SOURCE-CODE.txt"))
        assertNotNull(AndroidFuseMountHelpers.validateMountSubdirName("source-code.txt"))
        assertNotNull(AndroidFuseMountHelpers.validateMountSubdirName("盘".repeat(65)))
    }

    @Test
    fun suggestMountSubdirFromDriveNameSanitizesAndFallsBack() {
        assertEquals("百度 影视 4K", AndroidFuseMountHelpers.suggestMountSubdirFromDriveName("百度/影视:4K*"))
        assertEquals("drive-abc", AndroidFuseMountHelpers.suggestMountSubdirFromDriveName(".nomedia", "drive-abc"))
        assertEquals("drive-abc", AndroidFuseMountHelpers.suggestMountSubdirFromDriveName("///:::", "drive-abc"))
        val longName = "云".repeat(60)
        assertEquals(48, AndroidFuseMountHelpers.suggestMountSubdirFromDriveName(longName).length)
    }

    @Test
    fun buildMountBarVisualModelHandlesVisibilityDismissAndAlert() {
        val idle = MountBarSnapshot()
        assertNull(AndroidFuseMountHelpers.buildMountBarVisualModel(idle, isInLocalMountPage = false, isOverlayVisible = false, dismissedSignature = null))

        val active = MountBarSnapshot(
            mountedCount = 2,
            totalCount = 3,
            localWebDavEnabled = true,
            localWebDavPort = 8730,
            lanWebDavActive = true,
            lanBaseUrl = "http://192.168.1.10:8731",
            fuseMounted = false
        )
        // 挂载中心页面或全屏覆盖层内自动隐藏
        assertNull(AndroidFuseMountHelpers.buildMountBarVisualModel(active, isInLocalMountPage = true, isOverlayVisible = false, dismissedSignature = null))
        assertNull(AndroidFuseMountHelpers.buildMountBarVisualModel(active, isInLocalMountPage = false, isOverlayVisible = true, dismissedSignature = null))

        val shown = AndroidFuseMountHelpers.buildMountBarVisualModel(active, isInLocalMountPage = false, isOverlayVisible = false, dismissedSignature = null)
        assertNotNull(shown)
        assertTrue(shown!!.isLanActive)
        assertTrue(shown.title.contains("局域网共享"))

        // 同签名收起后隐藏，状态变化后重新出现
        assertNull(AndroidFuseMountHelpers.buildMountBarVisualModel(active, isInLocalMountPage = false, isOverlayVisible = false, dismissedSignature = shown.signature))
        val changed = active.copy(mountedCount = 3)
        assertNotNull(AndroidFuseMountHelpers.buildMountBarVisualModel(changed, isInLocalMountPage = false, isOverlayVisible = false, dismissedSignature = shown.signature))

        // 待重传告警不可被普通关闭签名屏蔽
        val alert = active.copy(pendingUploadCount = 2)
        val alertModel = AndroidFuseMountHelpers.buildMountBarVisualModel(alert, isInLocalMountPage = false, isOverlayVisible = false, dismissedSignature = shown.signature)
        assertNotNull(alertModel)
        assertTrue(alertModel!!.isAlert)
        assertEquals("去处理", alertModel.actionLabel)
        assertTrue(alertModel.title.contains("2"))
        val stillShown = AndroidFuseMountHelpers.buildMountBarVisualModel(alert, isInLocalMountPage = false, isOverlayVisible = false, dismissedSignature = alertModel.signature)
        assertNotNull(stillShown)
    }
}
