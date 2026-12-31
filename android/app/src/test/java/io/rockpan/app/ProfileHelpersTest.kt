package io.rockpan.app

import io.rockpan.app.data.model.DriveEntityDto
import io.rockpan.app.ui.screens.profile.ProfileSubPage
import io.rockpan.app.ui.screens.profile.ProfileSubPageNavState
import io.rockpan.app.ui.screens.profile.formatConsumerAppVersion
import io.rockpan.app.ui.screens.profile.formatTempMountRemainingDays
import io.rockpan.app.ui.screens.profile.matchingShareAccounts
import io.rockpan.app.ui.screens.profile.offlineCacheDisplayName
import io.rockpan.app.ui.screens.profile.offlineCacheStatusLabel
import io.rockpan.app.ui.screens.profile.offlineCacheUsageRatio
import io.rockpan.app.ui.screens.profile.validateMasterPasswordInput
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class ProfileHelpersTest {

    @Test
    fun `validates master password actions accurately`() {
        assertNotNull(validateMasterPasswordInput("enable", "", "1234567", "1234567"))
        assertNotNull(validateMasterPasswordInput("enable", "", "12345678", "87654321"))
        assertNull(validateMasterPasswordInput("enable", "", "12345678", "12345678"))

        assertNotNull(validateMasterPasswordInput("change", "", "12345678", "12345678"))
        assertNotNull(validateMasterPasswordInput("change", "oldpass1", "short", "short"))
        assertNotNull(validateMasterPasswordInput("change", "oldpass1", "newpass1", "newpass2"))
        assertNull(validateMasterPasswordInput("change", "oldpass1", "newpass1", "newpass1"))

        assertNotNull(validateMasterPasswordInput("disable", "", "", ""))
        assertNull(validateMasterPasswordInput("disable", "oldpass1", "", ""))
    }

    @Test
    fun `computes offline cache helpers cleanly`() {
        assertEquals(0f, offlineCacheUsageRatio(100, 0), 0.001f)
        assertEquals(0.5f, offlineCacheUsageRatio(50, 100), 0.001f)
        assertEquals(1f, offlineCacheUsageRatio(200, 100), 0.001f)

        assertEquals("report.pdf", offlineCacheDisplayName("/quark/docs/report.pdf"))
        assertEquals("已缓存", offlineCacheStatusLabel("ready"))
        assertEquals("待同步", offlineCacheStatusLabel("pending"))
        assertEquals("同步中", offlineCacheStatusLabel("syncing"))
        assertEquals("同步失败", offlineCacheStatusLabel("error"))
    }

    @Test
    fun `filters matching share accounts and formats remaining days`() {
        val drives = listOf(
            DriveEntityDto(id = "q1", driver = "Quark", name = "夸克主力"),
            DriveEntityDto(id = "q-tmp", driver = "Quark", name = "临时分享", isTempShare = true),
            DriveEntityDto(id = "u1", driver = "Quark", name = "合并池", isUnionPool = true),
            DriveEntityDto(id = "b1", driver = "BaiduNetdisk", name = "百度")
        )
        assertEquals(listOf("q1"), matchingShareAccounts(drives, "Quark").map { it.id })

        val now = 1_700_000_000L
        assertEquals("永久", formatTempMountRemainingDays(0L, now))
        assertEquals("已过期", formatTempMountRemainingDays(now - 10L, now))
        assertEquals("不足 1 天", formatTempMountRemainingDays(now + 3600L, now))
        assertEquals("剩余 6 天", formatTempMountRemainingDays(now + 6L * 86_400L + 60L, now))
    }

    @Test
    fun `formats consumer version subtitle and classifies toolbox children`() {
        assertEquals("RockPan 2.30.0", formatConsumerAppVersion("v2.30.0"))
        assertEquals("RockPan 2.30.0", formatConsumerAppVersion("2.30.0"))
        assertEquals("RockPan 2.30.0", formatConsumerAppVersion("dev"))

        assertTrue(ProfileSubPage.FOLDER_DIFF.isToolboxChild)
        assertTrue(ProfileSubPage.TWO_WAY_SYNC.isToolboxChild)
        assertTrue(ProfileSubPage.ONE_WAY_BACKUP.isToolboxChild)
        assertTrue(ProfileSubPage.DEDUPE_CLEANUP.isToolboxChild)
        assertTrue(ProfileSubPage.AUTO_RULES.isToolboxChild)
        assertTrue(ProfileSubPage.UNION_POOLS.isToolboxChild)
        assertTrue(ProfileSubPage.MIGRATION_BACKUP.isToolboxChild)
        assertTrue(ProfileSubPage.LAN_PAIRING.isToolboxChild)
        assertTrue(ProfileSubPage.PROXY_AND_DRIVES.isToolboxChild)
        assertTrue(ProfileSubPage.OP_LOGS.isToolboxChild)
        assertTrue(ProfileSubPage.ROM_KEEPALIVE.isToolboxChild)

        assertFalse(ProfileSubPage.NONE.isToolboxChild)
        assertFalse(ProfileSubPage.ADVANCED_TOOLBOX.isToolboxChild)
        assertFalse(ProfileSubPage.LOCAL_MOUNT.isToolboxChild)
        assertFalse(ProfileSubPage.OFFLINE_CACHE.isToolboxChild)
    }

    @Test
    fun `subpage back stack preserves toolbox origin across cross-page jumps`() {
        var nav = ProfileSubPageNavState()
        // 从高级工具箱进入去重清理 -> 再跨跳到删除保护设置
        nav = nav.open(ProfileSubPage.ADVANCED_TOOLBOX)
        nav = nav.open(ProfileSubPage.DEDUPE_CLEANUP, fromToolbox = true)
        assertTrue(nav.openedFromToolbox)
        assertEquals(listOf(ProfileSubPage.ADVANCED_TOOLBOX), nav.backStack)

        nav = nav.push(ProfileSubPage.PROXY_AND_DRIVES)
        assertEquals(ProfileSubPage.PROXY_AND_DRIVES, nav.current)
        assertTrue(nav.openedFromToolbox)
        assertEquals(listOf(ProfileSubPage.ADVANCED_TOOLBOX, ProfileSubPage.DEDUPE_CLEANUP), nav.backStack)

        // 逐级返回：删除保护设置 -> 去重清理 -> 高级工具箱 -> 概览
        nav = nav.pop()
        assertEquals(ProfileSubPage.DEDUPE_CLEANUP, nav.current)
        assertTrue(nav.openedFromToolbox)

        nav = nav.pop()
        assertEquals(ProfileSubPage.ADVANCED_TOOLBOX, nav.current)
        assertFalse(nav.openedFromToolbox)

        nav = nav.pop()
        assertEquals(ProfileSubPage.NONE, nav.current)
        assertTrue(nav.backStack.isEmpty())

        // 从回收站（非工具箱入口）跨跳到删除保护设置，返回回到回收站再回到概览
        var trashNav = ProfileSubPageNavState().open(ProfileSubPage.TRASH_CENTER)
        trashNav = trashNav.push(ProfileSubPage.PROXY_AND_DRIVES)
        assertEquals(listOf(ProfileSubPage.TRASH_CENTER), trashNav.backStack)
        trashNav = trashNav.pop()
        assertEquals(ProfileSubPage.TRASH_CENTER, trashNav.current)
        trashNav = trashNav.pop()
        assertEquals(ProfileSubPage.NONE, trashNav.current)
    }
}
