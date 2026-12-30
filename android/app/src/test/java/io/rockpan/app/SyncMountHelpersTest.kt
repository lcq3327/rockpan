package io.rockpan.app

import io.rockpan.app.ui.screens.syncmount.ParsedSyncFrame
import io.rockpan.app.ui.screens.syncmount.SyncMountChunkCollector
import io.rockpan.app.ui.screens.syncmount.formatSyncMountErrorMessage
import io.rockpan.app.ui.screens.syncmount.parseSyncMountFrame
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class SyncMountHelpersTest {

    @Test
    fun `parses single offline and lan uris`() {
        val off = parseSyncMountFrame("rockpan://sync-mount?v=1&m=off&d=ABC123")
        assertTrue(off is ParsedSyncFrame.SingleUri && !off.isLanMode)

        val lan = parseSyncMountFrame("rockpan://sync-mount?v=1&m=lan&sid=s1&sig=x")
        assertTrue(lan is ParsedSyncFrame.SingleUri && lan.isLanMode)

        assertTrue(parseSyncMountFrame("https://example.com") is ParsedSyncFrame.Unrecognized)
    }

    @Test
    fun `collects out of order multi frame chunks and resets on new jti`() {
        val collector = SyncMountChunkCollector()
        val f2 = parseSyncMountFrame("RPSM1:2/3:AABBCCDD:BBB") as ParsedSyncFrame.Chunk
        val f3 = parseSyncMountFrame("RPSM1:3/3:AABBCCDD:CCC") as ParsedSyncFrame.Chunk
        val f1 = parseSyncMountFrame("RPSM1:1/3:AABBCCDD:AAA") as ParsedSyncFrame.Chunk

        assertNull(collector.addChunk(f2))
        assertEquals(1, collector.collectedCount)
        assertNull(collector.addChunk(f2)) // duplicate ignored
        assertEquals(1, collector.collectedCount)
        assertNull(collector.addChunk(f3))
        assertEquals(2, collector.collectedCount)

        val completed = collector.addChunk(f1)
        assertNotNull(completed)
        assertEquals(listOf(f1.rawText, f2.rawText, f3.rawText), completed)

        // New JTI resets collector automatically
        val other = parseSyncMountFrame("RPSM1:1/2:11223344:ZZZ") as ParsedSyncFrame.Chunk
        assertNull(collector.addChunk(other))
        assertEquals("11223344", collector.activeJti)
        assertEquals(1, collector.collectedCount)
    }

    @Test
    fun `formats user friendly chinese error messages`() {
        assertTrue(formatSyncMountErrorMessage("ticket_expired", null).contains("过期"))
        assertTrue(formatSyncMountErrorMessage("ticket_already_used", null).contains("一次性"))
        assertTrue(formatSyncMountErrorMessage("signature_mismatch", null).contains("篡改"))
        assertTrue(formatSyncMountErrorMessage("invalid_pin", null).contains("6 位"))
        assertTrue(formatSyncMountErrorMessage("lan_unreachable", null).contains("Wi-Fi"))
        assertTrue(formatSyncMountErrorMessage("vault_locked", null).contains("保险箱"))
    }
}
