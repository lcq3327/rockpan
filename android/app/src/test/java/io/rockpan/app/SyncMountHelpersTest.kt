package io.rockpan.app

import io.rockpan.app.data.api.isPrivateLanEndpointFormat
import io.rockpan.app.data.api.isPrivateLanIpv4
import io.rockpan.app.data.model.SyncMountApplyDriveResultDto
import io.rockpan.app.data.model.SyncMountApplyResponseDto
import io.rockpan.app.ui.screens.syncmount.MAX_FOUNTAIN_BLOCKS
import io.rockpan.app.ui.screens.syncmount.MAX_FOUNTAIN_BLOCK_BYTES
import io.rockpan.app.ui.screens.syncmount.ParsedSyncFrame
import io.rockpan.app.ui.screens.syncmount.SyncMountChunkCollector
import io.rockpan.app.ui.screens.syncmount.SyncMountCycleSpeed
import io.rockpan.app.ui.screens.syncmount.SyncMountFountainCollector
import io.rockpan.app.ui.screens.syncmount.SyncMountScanPauseState
import io.rockpan.app.ui.screens.syncmount.applyRetryMountOutcome
import io.rockpan.app.ui.screens.syncmount.decodeBase45
import io.rockpan.app.ui.screens.syncmount.extractSyncMountSessionKey
import io.rockpan.app.ui.screens.syncmount.formatSyncExtraLabels
import io.rockpan.app.ui.screens.syncmount.formatSyncMountErrorMessage
import io.rockpan.app.ui.screens.syncmount.formatSyncPinDisplay
import io.rockpan.app.ui.screens.syncmount.fountainBlockIndices
import io.rockpan.app.ui.screens.syncmount.fountainMaxTrackedFrames
import io.rockpan.app.ui.screens.syncmount.parseSyncMountFrame
import org.junit.Assert.assertArrayEquals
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
        assertEquals("全局代理 · 自建 OAuth · 媒体偏好", formatSyncExtraLabels(listOf("global_proxy", "oauth_apps", "media_prefs")))
    }

    @Test
    fun `matches go fountain block indices and decodes go rpsf2 frames with dropped systematic block`() {
        // Cross-language golden vector verified bit-for-bit against Go core/syncmount/fountain.go
        assertEquals(listOf(0), fountainBlockIndices(6, 0L))
        assertEquals(listOf(5), fountainBlockIndices(6, 5L))
        assertEquals(listOf(0, 3, 5), fountainBlockIndices(6, 6L))
        assertEquals(listOf(0, 4), fountainBlockIndices(6, 7L))
        assertEquals(listOf(0, 2, 3), fountainBlockIndices(6, 8L))
        assertEquals(listOf(0, 3), fountainBlockIndices(6, 9L))
        assertEquals(listOf(3, 4), fountainBlockIndices(6, 10L))
        assertEquals(listOf(0, 1, 5), fountainBlockIndices(6, 11L))

        val expectedPayload = ByteArray(749)
        val prefix = "RockPan-RPSF2-CrossLang-Golden-Vector-0123456789-".toByteArray(Charsets.UTF_8)
        System.arraycopy(prefix, 0, expectedPayload, 0, prefix.size)
        for (i in 49 until expectedPayload.size) {
            expectedPayload[i] = ((i * 17 + 5) and 0x7F).toByte()
        }

        val goFrames = listOf(
            "RPSF2:1E85F7EC:3:0:000TG0/IAQPCC7AZ-DCIAXNAKF6VN814E-PECEC/1DH19SVD1\$C-W5Z CHWEOJE746QF60R6J%6%47PW5B2BQDFQJ3YX7.2C460CK4KY8S3DZ61/K56Z9L1EL72TL6\$ZA72F783FM7N B%2G%841N89\$CG+0O95WN9+\$D2-1AA6IOAXZEX-2-A74PBJ FJ.3RB8ZPC.S05/4DC9LQDST1 /5:CAEOEEU2M:6UDB0PF0V3808GECNH0VV4*092FD9I1HW5P1A+CE+I23X6B2BQDFQJ3YX7.2C460CK4KY8S3DZ61/K56Z9L1EL72TL6\$ZA72F783FM7N B%2G%841N89\$CG+0O95WN9+\$D2-1AA6IOAXZEX-2-A712",
            "RPSF2:1E85F7EC:3:1:8WDFZ1N46VIA1UE1 2957HJBWUFW 3+583KCAN0I\$4Q69YKD-N14%5C7ARIERO2Z%6/7BDJFDP3L*7T8C B0:P47+8F9DMC1UQ5%+987E8D2GR6O-A*7F*D32S7A.BH00PE4XS8-.C311BF5JT9R/DY12.F65UAK-EK23SG7 UB6.F634EH8MVCTY0\$350I98WDFZ1N46VIA1UE1 2957HJBWUFW 3+583KCAN0I\$4Q69YKD-N14%5C7ARIERO2Z%6/7BDJFDP3L*7T8C B0:P47+8F9DMC1UQ5%+987E8D2GR6O-A*7F*D32S7A.BH00PE4XS8-.C311BF5JT9R/DY12.F65UAK-EK23SG7 UB6.F634EH8MVC60",
            "RPSF2:1E85F7EC:3:2:X-2-A74PBJ FJ.3RB8ZPC.S05/4DC9LQDST1 /5:CAEOEEU2M:6UDB0PF0V3808GECNH0VV4*092FD9I1HW5P1A+CE+I23X6B2BQDFQJ3YX7.2C460CK4KY8S3DZ61/K56Z9L1EL72TL6\$ZA72F783FM7N B%2G%841N89\$CG+0O95WN9+\$D2-1AA6IOAXZEX-2-A74PBJ FJ.3RB8ZPC.S05/4DC9LQDST1 /5:CAEOEEU2M:6UDB0PF0V3808GECNH0VV4*092FD9I1HW5P1A+CE+I23X6B2BQDFQJ3YX7.2C460CK4KY8S3DZ61/K56Z9L1EL72TL6\$ZA72F783FM7N B%2G%841N89\$CG+0O95WN9+\$D2-141",
            "RPSF2:1E85F7EC:3:3:8WDTS1OIC.861R4+7FQID971K*96 B6/5582E\$CGA8O-1\$Y0+EDIJ0PV6O 0K+CY 01KD5+9NE5Y 0CY9D ALZB  BZYA.ZA2W5L\$DKX6S\$E6Y76%FKX6P ELX52 D9 A*YA+ BHZB9 ANYAP\$D/V5O\$EOX6A%F2Y7O\$E+X66 DHX5ZYAD ALZB  BZYA.ZA2W5L\$DKX6S\$E6Y76%FKX6P ELX52 D9 A*YA+ BHZB9 ANYAP\$D/V5O\$EOX6A%F2Y7O\$E+X66 DHX5ZYAD ALZB  BZYA.ZA2W5L\$DKX6S\$E6Y76%FKX6P ELX52 D9 A*YA+ BHZB9 ANYAP\$D/V5O\$EOX6A%F2Y7O\$E+X66 DHX5ZYAD ALZB32",
            "RPSF2:1E85F7EC:3:4:SQFRZ6XA7MR9NM7AB7S81QO1*CD.N2.S81P3DH9V32OVFGJ23-B3HB2*93K3CDB21D3ED+NDP DX1E8*899FNE20S5T%867CSKF.P2J*5359PIC2WFG\$2%56MG9:TCL/FZ33CH6-R9I-CW109F3%P6F*9\$7D6D0SQ3C\$6Y5ABJDPO02%3V378HAUUD:Z0L445F7RSA4.DI21+F4OQ71+AN8E\$D1ER4/\$7K6B.JEBP1X%4H48*HBGVEU 1755 F8DTBZ.E432QG5AR8W+B99FNE20S5T%867CSKF.P2J*5359PIC2WFG\$2%56MG9:TCL/FZ33CH6-R9I-CW109F3%P6F*9\$7D6D0SQ3C\$6Y5ABJDPO02%3V378HAI2"
        )

        // Drop systematic block 0 completely, feed systematic 1 & 2 + parity droplets 3 & 4
        val collector = SyncMountFountainCollector()
        var completed: List<String>? = null
        for (raw in listOf(goFrames[1], goFrames[2], goFrames[3], goFrames[4])) {
            val parsed = parseSyncMountFrame(raw)
            assertTrue("Expected RPSF2 fountain frame", parsed is ParsedSyncFrame.Fountain)
            val outcome = collector.addFrame(parsed as ParsedSyncFrame.Fountain)
            if (outcome.completedFrames != null) {
                completed = outcome.completedFrames
                break
            }
        }
        assertNotNull("Expected fountain collector to recover dropped block 0", completed)
        assertTrue(collector.isComplete)
        assertArrayEquals(expectedPayload, collector.assemblePayloadOrNull())

        // Reject exceeding MAX_FOUNTAIN_BLOCKS
        val overBound = "RPSF2:AABBCCDD:${MAX_FOUNTAIN_BLOCKS + 1}:0:69"
        assertTrue(parseSyncMountFrame(overBound) is ParsedSyncFrame.Unrecognized)

        // Base45 preserves valid space character (value 36)
        assertNotNull(decodeBase45(" 0"))
    }

    @Test
    fun `blocks failed session across all frames by sid or jti and prevents repeat completion loop`() {
        val f0 = ParsedSyncFrame.Fountain("11223344", 2, 0L, byteArrayOf(1, 2, 3, 4), "RPSF2:11223344:2:0:AAA")
        val f1 = ParsedSyncFrame.Fountain("11223344", 2, 1L, byteArrayOf(5, 6, 7, 8), "RPSF2:11223344:2:1:BBB")
        val f2 = ParsedSyncFrame.Fountain("11223344", 2, 2L, byteArrayOf(4, 4, 4, 4), "RPSF2:11223344:2:2:CCC")
        val otherSid0 = ParsedSyncFrame.Fountain("55667788", 2, 0L, byteArrayOf(9, 9, 9, 9), "RPSF2:55667788:2:0:DDD")
        val otherSid1 = ParsedSyncFrame.Fountain("55667788", 2, 1L, byteArrayOf(8, 8, 8, 8), "RPSF2:55667788:2:1:EEE")

        val collector = SyncMountFountainCollector()
        assertNull(collector.addFrame(f0).completedFrames)
        val firstComplete = collector.addFrame(f1)
        assertNotNull("First completion must emit frames", firstComplete.completedFrames)

        // Subsequent droplets (duplicate or new redundant seed) of completed session MUST NOT re-emit
        assertNull("Duplicate seed after completion must not re-emit", collector.addFrame(f0).completedFrames)
        assertNull("New redundant seed after completion must not re-emit", collector.addFrame(f2).completedFrames)

        // Simulate previewSyncMount failure -> block session SID
        collector.blockSession("11223344")
        assertEquals("11223344", collector.blockedSid8)
        assertNull(collector.addFrame(f0).completedFrames)
        assertNull(collector.addFrame(f1).completedFrames)
        assertNull(collector.addFrame(f2).completedFrames)
        assertEquals(0, collector.receivedCount)

        // Pause state blocks ANY droplet from the same RPSF2 SID (not just the first frame text)
        val pauseState = SyncMountScanPauseState.forFailure(
            frames = listOf(
                "RPSF2:11223344:2:0:A0",
                "RPSF2:11223344:2:1:A0"
            )
        )
        assertEquals("RPSF2:11223344", pauseState.blockedSessionKey)
        assertTrue(pauseState.shouldBlock("RPSF2:11223344:2:0:A0"))
        assertTrue(pauseState.shouldBlock("RPSF2:11223344:2:1:A0"))
        assertTrue(pauseState.shouldBlock("RPSF2:11223344:2:3:A0"))
        assertFalse(pauseState.shouldBlock("RPSF2:55667788:2:0:A0"))

        // Scanning a different SID automatically unlocks collector and succeeds
        assertNull(collector.addFrame(otherSid0).completedFrames)
        assertNull(collector.blockedSid8)
        assertNotNull(collector.addFrame(otherSid1).completedFrames)

        // Same guarantees for legacy RPSM1 chunks
        val chunkCollector = SyncMountChunkCollector()
        val c1 = parseSyncMountFrame("RPSM1:1/2:AABBCCDD:AAA") as ParsedSyncFrame.Chunk
        val c2 = parseSyncMountFrame("RPSM1:2/2:AABBCCDD:BBB") as ParsedSyncFrame.Chunk
        val otherC1 = parseSyncMountFrame("RPSM1:1/2:99887766:XXX") as ParsedSyncFrame.Chunk
        val otherC2 = parseSyncMountFrame("RPSM1:2/2:99887766:YYY") as ParsedSyncFrame.Chunk

        assertNull(chunkCollector.addChunk(c1))
        assertNotNull(chunkCollector.addChunk(c2))
        // Repeated chunk after completion must not re-emit
        assertNull(chunkCollector.addChunk(c1))
        assertNull(chunkCollector.addChunk(c2))

        // Block failed RPSM1 JTI -> both chunks ignored until reset or new JTI
        chunkCollector.blockSession("AABBCCDD")
        assertNull(chunkCollector.addChunk(c1))
        assertNull(chunkCollector.addChunk(c2))
        assertEquals(0, chunkCollector.collectedCount)

        val rpsm1Pause = SyncMountScanPauseState.forFailure(frames = listOf(c1.rawText, c2.rawText))
        assertEquals("RPSM1:AABBCCDD", rpsm1Pause.blockedSessionKey)
        assertTrue(rpsm1Pause.shouldBlock(c1.rawText))
        assertTrue(rpsm1Pause.shouldBlock(c2.rawText))
        assertFalse(rpsm1Pause.shouldBlock(otherC1.rawText))

        // New JTI unlocks automatically
        assertNull(chunkCollector.addChunk(otherC1))
        assertNotNull(chunkCollector.addChunk(otherC2))

        // LAN URI session key extraction blocks same SID even with different query order
        val lanUriA = "rockpan://sync-mount?v=1&m=lan&sid=lan123&ep=192.168.1.2:8000"
        val lanUriB = "rockpan://sync-mount?v=1&m=lan&ep=192.168.1.2:8000&sid=lan123"
        val lanUriOther = "rockpan://sync-mount?v=1&m=lan&sid=lan999&ep=192.168.1.2:8000"
        assertEquals("URI:LAN123", extractSyncMountSessionKey(lanUriA))
        val lanPause = SyncMountScanPauseState.forFailure(rawText = lanUriA)
        assertTrue(lanPause.shouldBlock(lanUriA))
        assertTrue(lanPause.shouldBlock(lanUriB))
        assertFalse(lanPause.shouldBlock(lanUriOther))
    }

    @Test
    fun `enforces fountain block size limits consistency and max tracked frame cap`() {
        val collector = SyncMountFountainCollector()

        // 1. Reject droplet exceeding protocol MAX_FOUNTAIN_BLOCK_BYTES (300 bytes)
        val oversized = ParsedSyncFrame.Fountain(
            sid8 = "CAFEBABE",
            k = 3,
            seed = 0L,
            data = ByteArray(MAX_FOUNTAIN_BLOCK_BYTES + 1) { 1 },
            rawText = "RPSF2:CAFEBABE:3:0:OVER"
        )
        val overRes = collector.addFrame(oversized)
        assertFalse(overRes.acceptedNewFrame)
        assertNotNull(overRes.errorMessage)
        assertTrue(overRes.errorMessage!!.contains("$MAX_FOUNTAIN_BLOCK_BYTES"))
        assertEquals(0, collector.receivedCount)

        // 2. Accept valid first frame, then reject inconsistent blockSize without wiping valid state
        val valid0 = ParsedSyncFrame.Fountain(
            sid8 = "CAFEBABE",
            k = 4,
            seed = 0L,
            data = ByteArray(16) { 0x2A },
            rawText = "RPSF2:CAFEBABE:4:0:V0"
        )
        val valid0Res = collector.addFrame(valid0)
        assertTrue(valid0Res.acceptedNewFrame)
        assertNull(valid0Res.errorMessage)
        assertEquals(1, collector.solvedCount)

        val mismatchedLen = ParsedSyncFrame.Fountain(
            sid8 = "CAFEBABE",
            k = 4,
            seed = 1L,
            data = ByteArray(24) { 0x3B },
            rawText = "RPSF2:CAFEBABE:4:1:BADLEN"
        )
        val mismatchRes = collector.addFrame(mismatchedLen)
        assertFalse(mismatchRes.acceptedNewFrame)
        assertNotNull(mismatchRes.errorMessage)
        assertTrue(mismatchRes.errorMessage!!.contains("不一致"))
        // Existing solved block MUST remain intact
        assertEquals(1, collector.solvedCount)
        assertEquals(1, collector.receivedCount)

        // 3. Enforce max tracked frames cap max(k + redundancy(k) + 16, 256)
        val capCollector = SyncMountFountainCollector()
        val k = 10
        val cap = fountainMaxTrackedFrames(k)
        assertEquals(256, cap)
        var hitLimit = false
        // Feed only high-degree parity seeds (>= k) that never include systematic blocks; even if some peel,
        // once unsolved or capped, total tracked frames must never exceed `cap`.
        var seed = 1000L
        var injected = 0
        while (injected < cap + 20) {
            // Use seeds that don't solve block 0 (skip any seed whose indices only hit already-known blocks or solve everything)
            val idx = fountainBlockIndices(k, seed)
            // Keep at least blocks 0, 1, 2 unsolved by feeding only droplets touching blocks 3..9 with degree >= 2
            if (idx.size >= 2 && idx.none { it < 3 }) {
                val res = capCollector.addFrame(
                    ParsedSyncFrame.Fountain(
                        sid8 = "DEAD0001",
                        k = k,
                        seed = seed,
                        data = ByteArray(8) { (seed and 0x7F).toByte() },
                        rawText = "RPSF2:DEAD0001:$k:$seed:XX"
                    )
                )
                injected++
                if (res.limitExceeded) {
                    hitLimit = true
                    assertNotNull(res.errorMessage)
                    assertTrue(res.errorMessage!!.contains("上限"))
                    break
                }
            }
            seed++
        }
        assertTrue("Expected collector to hit tracked frame cap $cap", hitLimit)
        assertTrue(capCollector.receivedCount <= cap)
    }
}
