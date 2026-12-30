package io.rockpan.app

import io.rockpan.app.data.api.isPrivateLanEndpointFormat
import io.rockpan.app.data.api.isPrivateLanIpv4
import io.rockpan.app.data.model.SyncMountApplyDriveResultDto
import io.rockpan.app.data.model.SyncMountApplyResponseDto
import io.rockpan.app.ui.screens.syncmount.ParsedSyncFrame
import io.rockpan.app.ui.screens.syncmount.SyncMountChunkCollector
import io.rockpan.app.ui.screens.syncmount.SyncMountCycleSpeed
import io.rockpan.app.ui.screens.syncmount.applyRetryMountOutcome
import io.rockpan.app.ui.screens.syncmount.formatSyncMountErrorMessage
import io.rockpan.app.ui.screens.syncmount.formatSyncPinDisplay
import io.rockpan.app.ui.screens.syncmount.parseSyncMountFrame
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class SyncMountHelpersTest {

    @Test
    fun `parses single offline lan and push target uris`() {
        val off = parseSyncMountFrame("rockpan://sync-mount?v=1&m=off&d=ABC123")
        assertTrue(off is ParsedSyncFrame.SingleUri && !off.isLanMode)

        val lan = parseSyncMountFrame("rockpan://sync-mount?v=1&m=lan&sid=s1&sig=x")
        assertTrue(lan is ParsedSyncFrame.SingleUri && lan.isLanMode)

        val push = parseSyncMountFrame("rockpan://sync-mount?v=1&m=push&sid=s2&ep=192.168.1.50:54321&crypt=0")
        assertTrue(push is ParsedSyncFrame.PushTarget)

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
    fun `formats pin display and updates retry mount outcomes accurately`() {
        assertEquals("482 917", formatSyncPinDisplay("482917"))
        assertEquals("1234", formatSyncPinDisplay("1234"))
        assertEquals(250L, SyncMountCycleSpeed.FAST.intervalMs)
        assertEquals(450L, SyncMountCycleSpeed.MEDIUM.intervalMs)
        assertEquals(700L, SyncMountCycleSpeed.SLOW.intervalMs)

        val initial = SyncMountApplyResponseDto(
            ok = true,
            syncedCount = 2,
            mountedCount = 1,
            skippedCount = 0,
            failedMountCount = 1,
            results = listOf(
                SyncMountApplyDriveResultDto("a1", "Drive1", "/d1", "synced_mounted", "", "ok"),
                SyncMountApplyDriveResultDto("a2", "Drive2", "/d2", "synced_pending", "timeout", "pending")
            )
        )
        val afterFail = applyRetryMountOutcome(initial, "a2", success = false, errMsg = "still offline")
        assertEquals(1, afterFail.mountedCount)
        assertEquals(1, afterFail.failedMountCount)
        assertEquals("still offline", afterFail.results[1].mountError)

        val afterOk = applyRetryMountOutcome(afterFail, "a2", success = true)
        assertEquals(2, afterOk.mountedCount)
        assertEquals(0, afterOk.failedMountCount)
        assertEquals("synced_mounted", afterOk.results[1].status)
        assertEquals("", afterOk.results[1].mountError)
    }

    @Test
    fun `validates private lan ipv4 and endpoint formats`() {
        assertTrue(isPrivateLanIpv4("192.168.1.50"))
        assertTrue(isPrivateLanIpv4("10.0.0.2"))
        assertTrue(isPrivateLanIpv4("172.20.1.3"))
        assertTrue(isPrivateLanIpv4("100.64.0.10"))
        assertFalse(isPrivateLanIpv4("8.8.8.8"))
        assertFalse(isPrivateLanIpv4("example.com"))

        assertTrue(isPrivateLanEndpointFormat("192.168.1.50:54321"))
        assertTrue(isPrivateLanEndpointFormat("http://10.0.0.2:8080/"))
        assertFalse(isPrivateLanEndpointFormat("8.8.8.8:8080"))
        assertFalse(isPrivateLanEndpointFormat("192.168.1.50:99999"))
        assertFalse(isPrivateLanEndpointFormat("rockpan://sync-mount?v=1"))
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
