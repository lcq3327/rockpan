package io.rockpan.app

import io.rockpan.app.data.model.DriveEntityDto
import io.rockpan.app.data.model.XferTaskItemDto
import io.rockpan.app.ui.screens.transfers.TransferFilter
import io.rockpan.app.ui.screens.transfers.buildPresetPhotoDirs
import io.rockpan.app.ui.screens.transfers.bytesPerSecToMbpsInput
import io.rockpan.app.ui.screens.transfers.computeTaskProgress
import io.rockpan.app.ui.screens.transfers.eligiblePhotoBackupDrives
import io.rockpan.app.ui.screens.transfers.extractTransferFileName
import io.rockpan.app.ui.screens.transfers.filterTransferTasks
import io.rockpan.app.ui.screens.transfers.formatEtaSeconds
import io.rockpan.app.ui.screens.transfers.mbpsInputToBytesPerSec
import io.rockpan.app.ui.screens.transfers.photoBackupBlockedReasonText
import io.rockpan.app.ui.screens.transfers.transferStatusLabel
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class TransfersHelpersTest {

    @Test
    fun `filters and orders transfer tasks by status priority then updatedAt`() {
        val tasks = listOf(
            XferTaskItemDto(id = "d1", status = "done", updatedAt = 500),
            XferTaskItemDto(id = "f1", status = "failed", updatedAt = 400),
            XferTaskItemDto(id = "p1", status = "paused", updatedAt = 300, pausedByNetwork = true),
            XferTaskItemDto(id = "q1", status = "queued", updatedAt = 200),
            XferTaskItemDto(id = "r2", status = "running", updatedAt = 600),
            XferTaskItemDto(id = "r1", status = "running", updatedAt = 100)
        )
        assertEquals(
            listOf("r2", "r1", "q1", "p1", "f1", "d1"),
            filterTransferTasks(tasks, TransferFilter.ALL).map { it.id }
        )
        assertEquals(
            listOf("r2", "r1", "q1", "p1"),
            filterTransferTasks(tasks, TransferFilter.ACTIVE).map { it.id }
        )
        assertEquals(listOf("d1"), filterTransferTasks(tasks, TransferFilter.DONE).map { it.id })
        assertEquals(listOf("f1"), filterTransferTasks(tasks, TransferFilter.FAILED).map { it.id })
        assertEquals("仅 Wi-Fi 暂停", transferStatusLabel(tasks[2]))
    }

    @Test
    fun `computes progress filename and ETA cleanly`() {
        assertEquals(0f, computeTaskProgress(50, 0), 0.001f)
        assertEquals(0.5f, computeTaskProgress(500, 1000), 0.001f)
        assertEquals(1f, computeTaskProgress(1500, 1000), 0.001f)

        assertEquals(
            "movie.mkv",
            extractTransferFileName(XferTaskItemDto(id = "t1", vfsPath = "/quark/videos/movie.mkv"))
        )
        assertEquals(
            "backup.tar",
            extractTransferFileName(XferTaskItemDto(id = "t2", localPath = "/tmp/backup.tar"))
        )

        assertEquals("", formatEtaSeconds(0))
        assertEquals("45s", formatEtaSeconds(45))
        assertEquals("2m 5s", formatEtaSeconds(125))
        assertEquals("1h 1m", formatEtaSeconds(3665))
    }

    @Test
    fun `converts rate limit MBps input accurately`() {
        assertEquals(0L, mbpsInputToBytesPerSec(""))
        assertEquals(0L, mbpsInputToBytesPerSec("0"))
        assertEquals(2L * 1024L * 1024L, mbpsInputToBytesPerSec("2"))
        assertEquals((1.5 * 1024 * 1024).toLong(), mbpsInputToBytesPerSec("1.5"))
        assertNull(mbpsInputToBytesPerSec("-1"))
        assertNull(mbpsInputToBytesPerSec("abc"))

        assertEquals("", bytesPerSecToMbpsInput(0))
        assertEquals("2", bytesPerSecToMbpsInput(2L * 1024L * 1024L))
        assertEquals("1.5", bytesPerSecToMbpsInput((1.5 * 1024 * 1024).toLong()))
    }

    @Test
    fun `filters eligible photo backup drives and builds preset dirs`() {
        val drives = listOf(
            DriveEntityDto(id = "normal", name = "百度网盘"),
            DriveEntityDto(id = "union", name = "合并池", isUnionPool = true),
            DriveEntityDto(id = "share", name = "临时分享", isTempShare = true),
            DriveEntityDto(id = "ro", name = "只读盘", readOnly = true)
        )
        assertEquals(listOf("normal"), eligiblePhotoBackupDrives(drives).map { it.id })

        val presets = buildPresetPhotoDirs("/storage/emulated/0/")
        assertEquals(5, presets.size)
        assertEquals("/storage/emulated/0/DCIM/Camera", presets.first().first)
        assertTrue(photoBackupBlockedReasonText("wifi_only").contains("Wi-Fi"))
        assertTrue(photoBackupBlockedReasonText("low_battery").contains("电量"))
    }
}
