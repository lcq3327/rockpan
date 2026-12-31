package io.rockpan.app

import io.rockpan.app.data.auth.BiometricVaultHelper
import org.junit.Assert.assertArrayEquals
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
}
