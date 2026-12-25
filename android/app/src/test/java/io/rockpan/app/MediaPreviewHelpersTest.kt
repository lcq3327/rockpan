package io.rockpan.app

import io.rockpan.app.ui.screens.preview.PreviewKind
import io.rockpan.app.ui.screens.preview.clampPlaybackSpeed
import io.rockpan.app.ui.screens.preview.classifyPreviewKind
import io.rockpan.app.ui.screens.preview.formatMediaDuration
import io.rockpan.app.ui.screens.preview.formatSpeedLabel
import io.rockpan.app.ui.screens.preview.isPreviewableFile
import io.rockpan.app.ui.screens.preview.nextPlaybackSpeed
import io.rockpan.app.ui.screens.preview.normalizedResumePositionSec
import io.rockpan.app.ui.screens.preview.shouldSaveResumeProgress
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class MediaPreviewHelpersTest {

    @Test
    fun `classifies supported media types and blocks scriptable markup`() {
        assertEquals(PreviewKind.IMAGE, classifyPreviewKind("photo.JPG"))
        assertEquals(PreviewKind.IMAGE, classifyPreviewKind("cover.webp"))
        assertEquals(PreviewKind.VIDEO, classifyPreviewKind("movie.mkv"))
        assertEquals(PreviewKind.AUDIO, classifyPreviewKind("song.flac"))
        assertEquals(PreviewKind.PDF, classifyPreviewKind("report.pdf"))
        assertEquals(PreviewKind.MARKDOWN, classifyPreviewKind("README.md"))
        assertEquals(PreviewKind.TEXT, classifyPreviewKind("app.ts"))
        assertEquals(PreviewKind.TEXT, classifyPreviewKind("notes.txt"))

        assertEquals(PreviewKind.UNSUPPORTED, classifyPreviewKind("evil.svg"))
        assertEquals(PreviewKind.UNSUPPORTED, classifyPreviewKind("page.html"))
        assertEquals(PreviewKind.UNSUPPORTED, classifyPreviewKind("page.htm"))
        assertEquals(PreviewKind.UNSUPPORTED, classifyPreviewKind("feed.xml"))
        assertEquals(PreviewKind.UNSUPPORTED, classifyPreviewKind("run.js"))
        assertFalse(isPreviewableFile("evil.svg", "image"))
        assertTrue(isPreviewableFile("photo.png", "other"))
        assertEquals(PreviewKind.VIDEO, classifyPreviewKind("clip.unknown", "video"))
    }

    @Test
    fun `formats media duration and playback speed`() {
        assertEquals("00:00", formatMediaDuration(-500))
        assertEquals("00:09", formatMediaDuration(9_400))
        assertEquals("03:45", formatMediaDuration(225_000))
        assertEquals("1:02:03", formatMediaDuration(3_723_000))

        assertEquals(0.5f, clampPlaybackSpeed(0.1f), 0.001f)
        assertEquals(3.0f, clampPlaybackSpeed(8.0f), 0.001f)
        assertEquals(1.0f, clampPlaybackSpeed(Float.NaN), 0.001f)
        assertEquals(1.25f, nextPlaybackSpeed(1.0f), 0.001f)
        assertEquals(0.5f, nextPlaybackSpeed(3.0f), 0.001f)
        assertEquals("1x", formatSpeedLabel(1.0f))
        assertEquals("1.25x", formatSpeedLabel(1.25f))
        assertEquals("1.5x", formatSpeedLabel(1.5f))
    }

    @Test
    fun `guards resume progress for crypt scope and short clips`() {
        assertFalse(shouldSaveResumeProgress(inCryptScope = true, positionSec = 45.0, durationSec = 120.0))
        assertFalse(shouldSaveResumeProgress(inCryptScope = false, positionSec = 2.5, durationSec = 120.0))
        assertFalse(shouldSaveResumeProgress(inCryptScope = false, positionSec = 5.0, durationSec = 10.0))
        assertTrue(shouldSaveResumeProgress(inCryptScope = false, positionSec = 12.0, durationSec = 120.0))

        assertEquals(0.0, normalizedResumePositionSec(116.0, 120.0), 0.001)
        assertEquals(42.5, normalizedResumePositionSec(42.5, 120.0), 0.001)
        assertEquals(0.0, normalizedResumePositionSec(-3.0, 120.0), 0.001)
    }
}
