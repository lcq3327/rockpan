package io.rockpan.app

import io.rockpan.app.data.model.AlbumTimelineGroupDto
import io.rockpan.app.data.model.AlbumTimelineItemDto
import io.rockpan.app.data.model.ArchiveEntryDto
import io.rockpan.app.data.model.DriveCryptDto
import io.rockpan.app.data.model.DriveEntityDto
import io.rockpan.app.data.model.OpLogItemDto
import io.rockpan.app.data.model.PhotoExifDto
import io.rockpan.app.data.model.TrashItemDto
import io.rockpan.app.ui.screens.album.AlbumGranularity
import io.rockpan.app.ui.screens.album.filterPlainAlbumDrives
import io.rockpan.app.ui.screens.album.flattenAlbumToFileEntries
import io.rockpan.app.ui.screens.album.formatExifDetailRows
import io.rockpan.app.ui.screens.album.groupAlbumTimeline
import io.rockpan.app.ui.screens.archive.ArchivePreviewKind
import io.rockpan.app.ui.screens.archive.archiveBreadcrumbs
import io.rockpan.app.ui.screens.archive.buildArchiveDirectoryView
import io.rockpan.app.ui.screens.archive.classifyArchiveEntryPreview
import io.rockpan.app.ui.screens.archive.isSupportedCloudArchive
import io.rockpan.app.ui.screens.archive.parentArchiveDir
import io.rockpan.app.ui.screens.dlna.clampDlnaSeekSec
import io.rockpan.app.ui.screens.dlna.formatDlnaSeconds
import io.rockpan.app.ui.screens.dlna.isDlnaCastableMedia
import io.rockpan.app.ui.screens.profile.canRetryOpLog
import io.rockpan.app.ui.screens.profile.formatOpStatusLabel
import io.rockpan.app.ui.screens.profile.formatOpTypeLabel
import io.rockpan.app.ui.screens.profile.isSafeHttpsUpdateUrl
import io.rockpan.app.ui.screens.profile.parsePairUriPreview
import io.rockpan.app.ui.screens.profile.profilePresetLabel
import io.rockpan.app.ui.screens.profile.proxyModeLabel
import io.rockpan.app.ui.screens.trash.filterTrashItems
import io.rockpan.app.ui.screens.trash.formatTrashExpiry
import io.rockpan.app.ui.screens.trash.trashTrackLabel
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class Phase2HelpersTest {

    @Test
    fun albumHelpersIsolateEncryptedDrivesAndGroupByMonth() {
        val drives = listOf(
            DriveEntityDto(id = "d1", name = "百度明文", driver = "BaiduNetdisk"),
            DriveEntityDto(id = "d2", name = "合并池", isUnionPool = true),
            DriveEntityDto(id = "d3", name = "全盘加密", crypt = DriveCryptDto(enabled = true, scopePrefix = "")),
            DriveEntityDto(id = "d4", name = "部分加密", crypt = DriveCryptDto(enabled = true, scopePrefix = "/vault"))
        )
        val filtered = filterPlainAlbumDrives(drives)
        assertEquals(listOf("d1", "d4"), filtered.map { it.id })

        val dayGroups = listOf(
            AlbumTimelineGroupDto(
                dateKey = "2026-12-28",
                label = "2026年12月28日",
                items = listOf(AlbumTimelineItemDto(path = "/a.jpg", name = "a.jpg", mtime = 100L, takenAt = 200L))
            ),
            AlbumTimelineGroupDto(
                dateKey = "2026-12-03",
                label = "2026年12月3日",
                items = listOf(AlbumTimelineItemDto(path = "/b.jpg", name = "b.jpg", mtime = 90L))
            ),
            AlbumTimelineGroupDto(
                dateKey = "2026-11-15",
                label = "2026年11月15日",
                items = listOf(AlbumTimelineItemDto(path = "/c.png", name = "c.png", mtime = 50L))
            ),
            AlbumTimelineGroupDto(
                dateKey = "unknown",
                label = "未知日期",
                items = listOf(AlbumTimelineItemDto(path = "/d.jpg", name = "d.jpg"))
            )
        )

        val monthGroups = groupAlbumTimeline(dayGroups, AlbumGranularity.MONTH)
        assertEquals(listOf("2026-12", "2026-11", "unknown"), monthGroups.map { it.dateKey })
        assertEquals("2026年12月", monthGroups[0].label)
        assertEquals(2, monthGroups[0].items.size)

        val flat = flattenAlbumToFileEntries(monthGroups)
        assertEquals(4, flat.size)
        assertEquals(200L, flat.first().modTime)
        assertFalse(flat.first().inCryptScope)

        val rows = formatExifDetailRows(
            PhotoExifDto(
                make = "Sony",
                model = "A7M4",
                dateTimeOriginal = "2026:12:28 18:20:00",
                focalLength = "35mm",
                fNumber = "f/1.4",
                iso = 400,
                orientation = 6
            )
        )
        assertEquals(7, rows.size)
        assertEquals("ISO 400", rows.first { it.first == "感光度 ISO" }.second)
    }

    @Test
    fun dlnaHelpersFormatTimeAndGuardMediaKinds() {
        assertTrue(isDlnaCastableMedia("movie.mkv", "video"))
        assertTrue(isDlnaCastableMedia("song.flac", "audio"))
        assertFalse(isDlnaCastableMedia("photo.jpg", "image"))
        assertFalse(isDlnaCastableMedia("page.html", "doc"))

        assertEquals("00:00", formatDlnaSeconds(-5))
        assertEquals("02:05", formatDlnaSeconds(125))
        assertEquals("1:01:02", formatDlnaSeconds(3662))

        assertEquals(0, clampDlnaSeekSec(-10, 120))
        assertEquals(120, clampDlnaSeekSec(200, 120))
        assertEquals(45, clampDlnaSeekSec(45, 0))
    }

    @Test
    fun trashHelpersFilterAndFormatExpiry() {
        val items = listOf(
            TrashItemDto(id = "t1", accountId = "acc-1", track = "vfs_soft"),
            TrashItemDto(id = "t2", accountId = "acc-2", track = "driver_native"),
            TrashItemDto(id = "t3", accountId = "acc-1", track = "driver_native")
        )
        assertEquals("VFS 软删", trashTrackLabel("vfs_soft"))
        assertEquals("网盘原生", trashTrackLabel("driver_native"))
        assertEquals(listOf("t3"), filterTrashItems(items, "acc-1", "driver_native").map { it.id })
        assertEquals(listOf("t1", "t3"), filterTrashItems(items, "acc-1", "all").map { it.id })

        assertEquals("剩余 3 天", formatTrashExpiry(1000L + 3L * 86_400L, 1000L))
        assertEquals("不足 1 天", formatTrashExpiry(1000L + 3600L, 1000L))
        assertEquals("即将过期", formatTrashExpiry(900L, 1000L))
        assertEquals("按网盘默认规则保留", formatTrashExpiry(0L, 1000L))
    }

    @Test
    fun archiveHelpersSynthesizeVirtualDirsAndBlockScriptablePreviews() {
        assertTrue(isSupportedCloudArchive("backup.zip"))
        assertTrue(isSupportedCloudArchive("logs.TAR.GZ"))
        assertTrue(isSupportedCloudArchive("src.tgz"))
        assertTrue(isSupportedCloudArchive("raw.tar"))
        assertFalse(isSupportedCloudArchive("movie.mp4"))
        assertFalse(isSupportedCloudArchive("archive.rar"))

        assertEquals(ArchivePreviewKind.TEXT, classifyArchiveEntryPreview("notes/readme.md"))
        assertEquals(ArchivePreviewKind.IMAGE, classifyArchiveEntryPreview("pic.webp"))
        assertEquals(ArchivePreviewKind.UNSUPPORTED, classifyArchiveEntryPreview("evil.html"))
        assertEquals(ArchivePreviewKind.UNSUPPORTED, classifyArchiveEntryPreview("icon.svg"))
        assertEquals(ArchivePreviewKind.UNSUPPORTED, classifyArchiveEntryPreview("run.js"))

        val entries = listOf(
            ArchiveEntryDto(name = "README.md", path = "README.md", size = 120L, isDir = false),
            ArchiveEntryDto(name = "a.txt", path = "docs/sub/a.txt", size = 50L, isDir = false),
            ArchiveEntryDto(name = "b.txt", path = "docs/sub/b.txt", size = 80L, isDir = false),
            ArchiveEntryDto(name = "docs", path = "docs", isDir = true)
        )
        val rootNodes = buildArchiveDirectoryView(entries, "")
        assertEquals(listOf("docs", "README.md"), rootNodes.map { it.name })
        assertTrue(rootNodes[0].isDir)

        val docsNodes = buildArchiveDirectoryView(entries, "docs")
        assertEquals(listOf("sub"), docsNodes.map { it.name })
        assertTrue(docsNodes[0].isDir)

        assertEquals("docs", parentArchiveDir("docs/sub"))
        assertEquals("", parentArchiveDir("docs"))
        assertEquals(listOf("docs" to "docs", "sub" to "docs/sub"), archiveBreadcrumbs("docs/sub"))
    }

    @Test
    fun profilePhase2HelpersValidateAndRedactPairUri() {
        val raw = "rockpan://pair?v=1&label=Office+PC&dav_url=http%3A%2F%2F192.168.1.8%3A8730%2F&user=rockpan&key=supersecret123&ro=0&exp=1900000000"
        val preview = parsePairUriPreview(raw)
        assertNotNull(preview)
        assertEquals("Office PC", preview!!.label)
        assertEquals("http://192.168.1.8:8730/", preview.davUrl)
        assertEquals("rockpan", preview.user)
        assertFalse(preview.readOnly)
        assertTrue(preview.hasKey)
        assertFalse(preview.toString().contains("supersecret123"))

        assertNull(parsePairUriPreview("https://example.com/pair?dav_url=http://127.0.0.1"))
        assertNull(parsePairUriPreview("rockpan://pair?label=MissingUrl"))

        assertTrue(canRetryOpLog(OpLogItemDto(id = 1, opType = "copy", status = "failed")))
        assertFalse(canRetryOpLog(OpLogItemDto(id = 2, opType = "backup", status = "failed")))
        assertFalse(canRetryOpLog(OpLogItemDto(id = 3, opType = "copy", status = "ok")))
        assertEquals("复制", formatOpTypeLabel("copy"))
        assertEquals("失败", formatOpStatusLabel("failed"))
        assertEquals("跟随全局代理", proxyModeLabel("global"))
        assertEquals("Obsidian 同步", profilePresetLabel("obsidian"))

        assertTrue(isSafeHttpsUpdateUrl("https://github.com/lcq3327/rockpan/releases/tag/v2.17.0"))
        assertFalse(isSafeHttpsUpdateUrl("http://github.com/lcq3327/rockpan"))
        assertFalse(isSafeHttpsUpdateUrl("javascript:alert(1)"))
    }
}
