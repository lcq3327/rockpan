package io.rockpan.app

import io.rockpan.app.data.auth.BiometricVaultHelper
import io.rockpan.app.ui.components.AccessoryBarMode
import io.rockpan.app.ui.components.AccessoryBarSelectionState
import kotlinx.coroutines.CoroutineExceptionHandler
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancel
import kotlinx.coroutines.test.StandardTestDispatcher
import kotlinx.coroutines.test.runTest
import org.junit.Assert.assertArrayEquals
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class BiometricVaultHelperTest {

    @Test
    fun `sealed blob round-trips iv and ciphertext and rejects corrupted input`() {
        val iv = byteArrayOf(1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12)
        val cipher = byteArrayOf(21, 22, 23, 24, 25, 26, 27, 28, 29, 30)
        val blob = BiometricVaultHelper.encodeSealedBlob(iv, cipher)

        val decoded = BiometricVaultHelper.decodeSealedBlob(blob)
        assertNotNull(decoded)
        assertArrayEquals(iv, decoded!!.first)
        assertArrayEquals(cipher, decoded.second)

        assertNull(BiometricVaultHelper.decodeSealedBlob(ByteArray(0)))
        assertNull(BiometricVaultHelper.decodeSealedBlob(byteArrayOf(2, 12, 1, 2, 3)))
        assertNull(BiometricVaultHelper.decodeSealedBlob(byteArrayOf(1, 0, 1, 2, 3)))
        assertNull(BiometricVaultHelper.decodeSealedBlob(byteArrayOf(1, 12, 1, 2, 3)))
    }

    @Test
    fun `wipeBytes zeroes every byte in place`() {
        val secret = "SuperSecretMasterPwd!".toByteArray(Charsets.UTF_8)
        BiometricVaultHelper.wipeBytes(secret)
        assertTrue(secret.all { it == 0.toByte() })
    }

    @Test
    fun `launchWithWipedSecret zeroes caller buffer immediately and wipes owned copy on completion`() = runTest {
        val callerBuf = "MasterPwd#2026".toByteArray(Charsets.UTF_8)
        var capturedOwned: ByteArray? = null
        var seenText: String? = null

        val job = BiometricVaultHelper.launchWithWipedSecret(this, callerBuf) { owned ->
            capturedOwned = owned
            seenText = owned.toString(Charsets.UTF_8)
        }
        // 调用方原数组在返回前已被同步擦除
        assertTrue(callerBuf.all { it == 0.toByte() })

        job.join()
        assertEquals("MasterPwd#2026", seenText)
        assertNotNull(capturedOwned)
        assertTrue(capturedOwned!!.all { it == 0.toByte() })
    }

    @Test
    fun `launchWithWipedSecret wipes owned copy even when block throws`() = runTest {
        val callerBuf = "ThrowSecret#99".toByteArray(Charsets.UTF_8)
        var capturedOwned: ByteArray? = null
        var caught: Throwable? = null
        val handler = CoroutineExceptionHandler { _, err -> caught = err }
        val isolatedScope = CoroutineScope(SupervisorJob() + StandardTestDispatcher(testScheduler) + handler)

        val job = BiometricVaultHelper.launchWithWipedSecret(isolatedScope, callerBuf) { owned ->
            capturedOwned = owned
            throw IllegalStateException("simulated unlock failure")
        }
        assertTrue(callerBuf.all { it == 0.toByte() })
        testScheduler.advanceUntilIdle()
        job.join()

        assertTrue(caught is IllegalStateException)
        assertNotNull(capturedOwned)
        assertTrue(capturedOwned!!.all { it == 0.toByte() })
        isolatedScope.cancel()
    }

    @Test
    fun `launchWithWipedSecret wipes secret when scope is already cancelled or cancelled before start`() = runTest {
        // 1. Scope 已提前取消：块不执行且传入数组与内部托管副本均被擦除
        val cancelledScope = CoroutineScope(SupervisorJob() + StandardTestDispatcher(testScheduler))
        cancelledScope.cancel()
        val owned1 = "AlreadyCancelled#1".toByteArray(Charsets.UTF_8)
        var ran1 = false
        val job1 = BiometricVaultHelper.launchWipingOwnedBuffer(cancelledScope, owned1) {
            ran1 = true
        }
        assertTrue(owned1.all { it == 0.toByte() })
        assertTrue(job1.isCancelled)
        assertFalse(ran1)

        // 2. 协程已入队但尚未启动就被取消：invokeOnCompletion 仍确定性擦除内部托管副本且块不执行
        val pendingScope = CoroutineScope(SupervisorJob() + StandardTestDispatcher(testScheduler))
        val owned2 = "CancelledBeforeStart#2".toByteArray(Charsets.UTF_8)
        var ran2 = false
        val job2 = BiometricVaultHelper.launchWipingOwnedBuffer(pendingScope, owned2) {
            ran2 = true
        }
        pendingScope.cancel()
        testScheduler.advanceUntilIdle()
        assertTrue(owned2.all { it == 0.toByte() })
        assertTrue(job2.isCancelled)
        assertFalse(ran2)
    }

    @Test
    fun `unified accessory bar allows switching to audio during alert and restores on new alert`() {
        var state = AccessoryBarSelectionState().onAlertStateChanged(isAlert = true, alertCount = 1)
        assertEquals(
            AccessoryBarMode.MOUNT,
            state.resolveActiveMode(hasMount = true, hasAudio = true, mountIsAlert = true)
        )

        // 告警期间点击音符按钮可临时切到音频控制条
        state = state.switchToAudio(isAlert = true)
        assertEquals(
            AccessoryBarMode.AUDIO,
            state.resolveActiveMode(hasMount = true, hasAudio = true, mountIsAlert = true)
        )

        // 同一告警数量保持音频展示不被强行覆盖
        state = state.onAlertStateChanged(isAlert = true, alertCount = 1)
        assertEquals(
            AccessoryBarMode.AUDIO,
            state.resolveActiveMode(hasMount = true, hasAudio = true, mountIsAlert = true)
        )

        // 告警数量新增（1 -> 2）时自动切回挂载告警展示
        state = state.onAlertStateChanged(isAlert = true, alertCount = 2)
        assertEquals(
            AccessoryBarMode.MOUNT,
            state.resolveActiveMode(hasMount = true, hasAudio = true, mountIsAlert = true)
        )

        // 再次切去音频后，用户主动点击告警角标切回挂载
        state = state.switchToAudio(isAlert = true)
        assertEquals(
            AccessoryBarMode.AUDIO,
            state.resolveActiveMode(hasMount = true, hasAudio = true, mountIsAlert = true)
        )
        state = state.switchToMount()
        assertEquals(
            AccessoryBarMode.MOUNT,
            state.resolveActiveMode(hasMount = true, hasAudio = true, mountIsAlert = true)
        )
    }
}
