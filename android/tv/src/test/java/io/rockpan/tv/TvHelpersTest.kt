package io.rockpan.tv

import io.rockpan.app.data.model.DriveCryptDto
import io.rockpan.app.data.model.DriveEntityDto
import io.rockpan.app.data.model.DriveFileEntryDto
import io.rockpan.app.data.model.QuickAccessItemDto
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class TvHelpersTest {

    @Test
    fun `always hides encrypted items and filters video-only cleanly`() {
        val raw = listOf(
            DriveFileEntryDto(name = "secret_dir", path = "/secret_dir", isDir = true, inCryptScope = true),
            DriveFileEntryDto(name = "secret.mp4", path = "/secret.mp4", isDir = false, category = "video", inCryptScope = true),
            DriveFileEntryDto(name = "notes.txt", path = "/notes.txt", isDir = false, category = "text"),
            DriveFileEntryDto(name = "Z_Movie.mkv", path = "/Z_Movie.mkv", isDir = false, category = "video"),
            DriveFileEntryDto(name = "A_Dir", path = "/A_Dir", isDir = true),
            DriveFileEntryDto(name = "B_Show.mp4", path = "/B_Show.mp4", isDir = false, category = "video")
        )

        val videoOnly = filterTvBrowserEntries(raw, videoOnly = true)
        assertEquals(listOf("A_Dir", "B_Show.mp4", "Z_Movie.mkv"), videoOnly.map { it.name })

        val showAll = filterTvBrowserEntries(raw, videoOnly = false)
        assertEquals(listOf("A_Dir", "B_Show.mp4", "notes.txt", "Z_Movie.mkv"), showAll.map { it.name })

        val siblings = collectTvSiblingVideos(raw)
        assertEquals(listOf("B_Show.mp4", "Z_Movie.mkv"), siblings.map { it.name })
    }

    @Test
    fun `sorts episodes in natural order`() {
        val cnEpisodes = listOf(
            DriveFileEntryDto(name = "第10集.mp4", path = "/第10集.mp4", category = "video"),
            DriveFileEntryDto(name = "第2集.mp4", path = "/第2集.mp4", category = "video"),
            DriveFileEntryDto(name = "第1集.mp4", path = "/第1集.mp4", category = "video")
        )
        assertEquals(
            listOf("第1集.mp4", "第2集.mp4", "第10集.mp4"),
            collectTvSiblingVideos(cnEpisodes).map { it.name }
        )

        val seEpisodes = listOf(
            DriveFileEntryDto(name = "Show.S01E10.mkv", path = "/Show.S01E10.mkv", category = "video"),
            DriveFileEntryDto(name = "Show.S01E2.mkv", path = "/Show.S01E2.mkv", category = "video"),
            DriveFileEntryDto(name = "Show.S01E1.mkv", path = "/Show.S01E1.mkv", category = "video")
        )
        assertEquals(
            listOf("Show.S01E1.mkv", "Show.S01E2.mkv", "Show.S01E10.mkv"),
            collectTvSiblingVideos(seEpisodes).map { it.name }
        )
        assertTrue(naturalCompare("ep2", "ep10") < 0)
        assertTrue(naturalCompare("ep10", "ep2") > 0)
    }

    @Test
    fun `parses video title episode badge and quality tags`() {
        val p1 = parseTvVideoTitle("Dune.Part.Two.S01E05.2160p.HDR10.HEVC.mkv")
        assertEquals("S01E05", p1.episodeBadge)
        assertEquals(listOf("4K", "HDR", "HEVC"), p1.qualityTags)
        assertTrue(p1.displayTitle.contains("Dune Part Two"))

        val p2 = parseTvVideoTitle("庆余年_第12集_1080p_60fps.mp4")
        assertEquals("第12集", p2.episodeBadge)
        assertEquals(listOf("1080p", "60fps"), p2.qualityTags)
        assertTrue(p2.displayTitle.contains("庆余年"))
    }

    @Test
    fun `matches poster by priority and skips encrypted images`() {
        val video = DriveFileEntryDto(name = "ep01.mkv", path = "/show/ep01.mkv", category = "video")
        val siblings = listOf(
            DriveFileEntryDto(name = "ep01.jpg", path = "/show/ep01.jpg", category = "image", inCryptScope = true),
            DriveFileEntryDto(name = "ep01-poster.png", path = "/show/ep01-poster.png", category = "image"),
            DriveFileEntryDto(name = "poster.jpg", path = "/show/poster.jpg", category = "image"),
            DriveFileEntryDto(name = "other.jpg", path = "/show/other.jpg", category = "image")
        )
        // 加密同名图必须跳过，命中 -poster
        assertEquals("/show/ep01-poster.png", findTvPosterForVideo(video, siblings)?.path)

        // 无同名图时回退目录级 poster.jpg
        val noExact = listOf(
            DriveFileEntryDto(name = "poster.jpg", path = "/show/poster.jpg", category = "image"),
            DriveFileEntryDto(name = "other.jpg", path = "/show/other.jpg", category = "image")
        )
        assertEquals("/show/poster.jpg", findTvPosterForVideo(video, noExact)?.path)

        // 无常规封面但目录只有 1 张非加密图时复用该图
        val singleImg = listOf(
            DriveFileEntryDto(name = "cover_art_123.webp", path = "/show/cover_art_123.webp", category = "image")
        )
        assertEquals("/show/cover_art_123.webp", findTvPosterForVideo(video, singleImg)?.path)

        // 多张普通图片且无命名匹配时返回 null，避免乱配海报
        val ambiguous = listOf(
            DriveFileEntryDto(name = "a.jpg", path = "/show/a.jpg", category = "image"),
            DriveFileEntryDto(name = "b.jpg", path = "/show/b.jpg", category = "image")
        )
        assertNull(findTvPosterForVideo(video, ambiguous))
    }

    @Test
    fun `formats remaining watch duration cleanly`() {
        assertEquals("剩余 26 分钟", formatTvRemainingText(600.0, 2160.0))
        assertEquals("剩余 1 小时 12 分", formatTvRemainingText(0.0, 4320.0))
        assertEquals("剩余 2 小时", formatTvRemainingText(0.0, 7200.0))
        assertEquals("即将看完", formatTvRemainingText(580.0, 600.0))
        assertEquals("看到 02:05", formatTvRemainingText(125.0, 0.0))
    }

    @Test
    fun `reorders pins and sorts favorite folders`() {
        val favs = listOf(
            QuickAccessItemDto(driveId = "d2", driveName = "夸克", path = "/s10", name = "Show10", isDir = true),
            QuickAccessItemDto(driveId = "d1", driveName = "百度", path = "/a", name = "Anime", isDir = true),
            QuickAccessItemDto(driveId = "d2", driveName = "夸克", path = "/s2", name = "Show2", isDir = true)
        )
        assertEquals(listOf("Anime", "Show10", "Show2"), moveFavoriteFolder(favs, 1, 0).map { it.name })
        assertEquals(listOf("Show2", "Show10", "Anime"), pinFavoriteFolderToTop(favs, 2).map { it.name })
        assertEquals(listOf("Anime", "Show2", "Show10"), sortFavoriteFoldersByName(favs).map { it.name })
        assertEquals(listOf("Show2", "Show10", "Anime"), sortFavoriteFoldersByDrive(favs).map { it.name })
    }

    @Test
    fun `resolves auto resume target safely`() {
        val drives = listOf(
            DriveEntityDto(id = "d1", name = "百度", isTempShare = false, crypt = DriveCryptDto(enabled = false)),
            DriveEntityDto(id = "d2", name = "全盘加密", isTempShare = false, crypt = DriveCryptDto(enabled = true, scopePrefix = "/")),
            DriveEntityDto(id = "d3", name = "临时分享", isTempShare = true)
        )
        val okLoc = TvLastWatchedLocation(driveId = "d1", dirPath = "/movies", dirName = "movies", videoPath = "/movies/a.mp4")
        assertNotNull(resolveAutoResumeTarget(true, okLoc, drives))
        assertNull(resolveAutoResumeTarget(false, okLoc, drives))
        assertNull(resolveAutoResumeTarget(true, okLoc.copy(driveId = "d2"), drives))
        assertNull(resolveAutoResumeTarget(true, okLoc.copy(driveId = "d3"), drives))
        assertNull(resolveAutoResumeTarget(true, okLoc.copy(driveId = "missing"), drives))
        assertNull(resolveAutoResumeTarget(true, okLoc.copy(dirPath = "/../secret"), drives))
    }

    @Test
    fun `filters encrypted favorite folders and whole encrypted drives`() {
        val favs = listOf(
            QuickAccessItemDto(driveId = "d1", path = "/movies", name = "电影", isDir = true, inCryptScope = false),
            QuickAccessItemDto(driveId = "d1", path = "/vault", name = "私密", isDir = true, inCryptScope = true),
            QuickAccessItemDto(driveId = "d1", path = "/a.mp4", name = "单集", isDir = false, inCryptScope = false)
        )
        assertEquals(listOf("电影"), filterTvFavoriteFolders(favs).map { it.name })

        assertTrue(isWholeDriveEncrypted(true, ""))
        assertTrue(isWholeDriveEncrypted(true, "/"))
        assertFalse(isWholeDriveEncrypted(true, "/vault"))
        assertFalse(isWholeDriveEncrypted(false, "/"))
    }

    @Test
    fun `computes accelerating seek deltas and validates private lan ipv4`() {
        assertEquals(15_000L, tvSeekDeltaMs(true, 0))
        assertEquals(-15_000L, tvSeekDeltaMs(false, 2))
        assertEquals(30_000L, tvSeekDeltaMs(true, 5))
        assertEquals(-60_000L, tvSeekDeltaMs(false, 12))

        assertTrue(isValidPrivateLanIpv4("192.168.1.25"))
        assertTrue(isValidPrivateLanIpv4("10.0.0.8"))
        assertTrue(isValidPrivateLanIpv4("172.16.5.2"))
        assertFalse(isValidPrivateLanIpv4("127.0.0.1"))
        assertFalse(isValidPrivateLanIpv4("8.8.8.8"))
        assertFalse(isValidPrivateLanIpv4("172.32.0.1"))
    }
}
