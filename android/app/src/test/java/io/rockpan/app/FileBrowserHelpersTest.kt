package io.rockpan.app

import io.rockpan.app.data.model.DriveFileEntryDto
import io.rockpan.app.ui.screens.files.buildFavoriteKey
import io.rockpan.app.ui.screens.files.joinVfsPath
import io.rockpan.app.ui.screens.files.normalizeRelPath
import io.rockpan.app.ui.screens.files.parentRelPath
import io.rockpan.app.ui.screens.files.resolveEntryFullVfsPath
import io.rockpan.app.ui.screens.files.sanitizeDownloadFilename
import io.rockpan.app.ui.screens.files.shouldDefaultToGrid
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class FileBrowserHelpersTest {

    @Test
    fun `path normalization and parent helpers handle edge cases`() {
        assertEquals("/", normalizeRelPath(""))
        assertEquals("/", normalizeRelPath("///"))
        assertEquals("/movies/4k", normalizeRelPath("\\movies//./4k/"))
        assertEquals("/", parentRelPath("/"))
        assertEquals("/", parentRelPath("/single.txt"))
        assertEquals("/movies", parentRelPath("/movies/4k/"))
        assertEquals("/quark", joinVfsPath("/quark", "/"))
        assertEquals("/quark/docs/a.md", joinVfsPath("/quark/", "docs/a.md"))
    }

    @Test
    fun `resolveEntryFullVfsPath supports regular drives and union pool entries`() {
        val mounts = mapOf(
            "d1" to "/quark",
            "d2" to "/baidu"
        )
        val regular = DriveFileEntryDto(name = "a.txt", path = "/docs/a.txt")
        assertEquals("/quark/docs/a.txt", resolveEntryFullVfsPath("d1", regular, mounts))

        val unionItem = DriveFileEntryDto(
            name = "movie.mkv",
            path = "/merged/movie.mkv",
            sourceDriveId = "d2",
            sourcePath = "/videos/movie.mkv"
        )
        assertEquals("/baidu/videos/movie.mkv", resolveEntryFullVfsPath("pool-1", unionItem, mounts))

        assertNull(resolveEntryFullVfsPath("missing", regular, mounts))
    }

    @Test
    fun `shouldDefaultToGrid detects media-heavy directories`() {
        val mediaDir = listOf(
            DriveFileEntryDto(name = "sub", isDir = true, category = "folder"),
            DriveFileEntryDto(name = "1.jpg", category = "image"),
            DriveFileEntryDto(name = "2.png", category = "image"),
            DriveFileEntryDto(name = "3.mp4", category = "video"),
            DriveFileEntryDto(name = "readme.md", category = "doc")
        )
        assertTrue(shouldDefaultToGrid(mediaDir))

        val docDir = listOf(
            DriveFileEntryDto(name = "a.pdf", category = "doc"),
            DriveFileEntryDto(name = "b.docx", category = "doc"),
            DriveFileEntryDto(name = "c.jpg", category = "image"),
            DriveFileEntryDto(name = "d.zip", category = "archive")
        )
        assertFalse(shouldDefaultToGrid(docDir))

        val tinyDir = listOf(
            DriveFileEntryDto(name = "1.jpg", category = "image"),
            DriveFileEntryDto(name = "2.jpg", category = "image")
        )
        assertFalse(shouldDefaultToGrid(tinyDir))
    }

    @Test
    fun `sanitizeDownloadFilename strips traversal and forbidden chars`() {
        assertEquals("evil_name.mp4", sanitizeDownloadFilename("../../evil:name.mp4"))
        assertEquals("rockpan-file", sanitizeDownloadFilename(".."))
        assertEquals("fallback.bin", sanitizeDownloadFilename("   ", "fallback.bin"))
        assertEquals("d1:/docs/a.md", buildFavoriteKey("d1", "docs//a.md"))
    }
}
