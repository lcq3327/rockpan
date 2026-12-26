package io.rockpan.tv

import io.rockpan.app.data.model.DriveFileEntryDto
import io.rockpan.app.data.model.QuickAccessItemDto
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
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
