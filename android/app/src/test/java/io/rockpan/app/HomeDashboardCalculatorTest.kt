package io.rockpan.app

import io.rockpan.app.data.model.DriveEntityDto
import io.rockpan.app.data.model.DriveQuotaDto
import io.rockpan.app.data.model.XferEngineSummaryDto
import io.rockpan.app.data.model.XferTaskItemDto
import io.rockpan.app.data.model.XferTasksResponseDto
import io.rockpan.app.ui.screens.home.HomeDashboardCalculator
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test

class HomeDashboardCalculatorTest {

    @Test
    fun `sortDrivesForDisplay pins union pools first and temp shares last`() {
        val drives = listOf(
            DriveEntityDto(id = "temp", name = "分享", isTempShare = true, mounted = true),
            DriveEntityDto(id = "unmounted", name = "未挂载", mounted = false),
            DriveEntityDto(id = "mounted1", name = "已挂载1", mounted = true),
            DriveEntityDto(id = "union", name = "合并池", isUnionPool = true, mounted = false),
            DriveEntityDto(id = "mounted2", name = "已挂载2", mounted = true)
        )
        val sortedIds = HomeDashboardCalculator.sortDrivesForDisplay(drives).map { it.id }
        assertEquals(listOf("union", "mounted1", "mounted2", "unmounted", "temp"), sortedIds)
    }

    @Test
    fun `computeSummary excludes union pools and temp shares from quota aggregation`() {
        val drives = listOf(
            DriveEntityDto(id = "union", name = "合并池", isUnionPool = true, quota = DriveQuotaDto(total = 9999L, used = 8888L)),
            DriveEntityDto(id = "temp", name = "分享", isTempShare = true, quota = DriveQuotaDto(total = 5000L, used = 4000L)),
            DriveEntityDto(id = "d1", name = "盘1", driver = "Quark", mounted = true, quota = DriveQuotaDto(total = 1000L, used = 600L)),
            DriveEntityDto(id = "d2", name = "盘2", driver = "BaiduNetdisk", mounted = false, quota = DriveQuotaDto(total = 1000L, used = 200L)),
            DriveEntityDto(id = "d3", name = "盘3", driver = "139Yun", mounted = true, quota = DriveQuotaDto(total = 0L, used = 0L))
        )
        val xfer = XferTasksResponseDto(
            tasks = listOf(
                XferTaskItemDto(id = "t1", status = "running"),
                XferTaskItemDto(id = "t2", status = "queued"),
                XferTaskItemDto(id = "t3", status = "done")
            ),
            summary = XferEngineSummaryDto(totalDownloadBps = 2048L, totalUploadBps = 512L)
        )

        val summary = HomeDashboardCalculator.computeSummary(drives, xfer)
        assertEquals(3, summary.totalDrivesCount)
        assertEquals(2, summary.mountedDrivesCount)
        assertEquals(1, summary.unionPoolsCount)
        assertEquals(2000L, summary.totalQuotaBytes)
        assertEquals(800L, summary.usedQuotaBytes)
        assertEquals(40, summary.usedPercent)
        assertEquals(1, summary.unreportedQuotaDrives)
        assertEquals(2, summary.segments.size)
        assertEquals("d1", summary.segments[0].id)
        assertEquals(2, summary.activeTransfersCount)
        assertEquals(2048L, summary.totalDownloadBps)
        assertEquals(512L, summary.totalUploadBps)
    }

    @Test
    fun `computeSummary groups segments beyond five into other`() {
        val drives = (1..7).map { i ->
            DriveEntityDto(
                id = "d$i",
                name = "盘$i",
                driver = "Quark",
                mounted = true,
                quota = DriveQuotaDto(total = 1000L, used = (i * 100).toLong())
            )
        }
        val summary = HomeDashboardCalculator.computeSummary(drives, null)
        assertEquals(6, summary.segments.size)
        assertTrue(summary.segments.last().isOther)
        assertEquals("其他", summary.segments.last().label)
        assertEquals(300L, summary.segments.last().usedBytes)
    }
}
