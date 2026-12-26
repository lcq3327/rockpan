package io.rockpan.app.security

import android.content.Context
import android.os.Build
import android.security.keystore.KeyGenParameterSpec
import android.security.keystore.KeyProperties
import android.util.Base64
import java.io.File
import java.security.KeyStore
import java.security.SecureRandom
import javax.crypto.Cipher
import javax.crypto.KeyGenerator
import javax.crypto.SecretKey
import javax.crypto.spec.GCMParameterSpec

/**
 * 使用硬件级 AndroidKeyStore（TEE / StrongBox 不可导出 AES-256-GCM 主密钥）封装并保护 32B 根密钥材料。
 * 磁盘上仅存储经硬件主密钥加密后的密文块（位于禁止云备份的 noBackupFilesDir），绝不落盘明文密钥。
 */
object KeystoreManager {
    private const val ANDROID_KEYSTORE = "AndroidKeyStore"
    private const val KEY_ALIAS = "io.rockpan.vault.kek.v1"
    private const val WRAPPED_FILE_NAME = "keystore_wrapped_seed.v1.bin"
    private const val GCM_IV_LEN = 12
    private const val GCM_TAG_BITS = 128
    private const val SEED_BYTE_LEN = 32
    private val KEYSTORE_AAD = "rockpan:android:hwwrap:v1".toByteArray(Charsets.UTF_8)

    @Synchronized
    fun loadOrCreateSeedBase64(context: Context): String {
        val rawSeed = loadOrCreateRawSeed(context.applicationContext)
        return try {
            Base64.encodeToString(rawSeed, Base64.NO_WRAP)
        } finally {
            rawSeed.fill(0)
        }
    }

    private fun loadOrCreateRawSeed(appCtx: Context): ByteArray {
        val secretKey = getOrCreateHardwareKey()
        val wrappedFile = File(appCtx.noBackupFilesDir, WRAPPED_FILE_NAME)

        if (wrappedFile.exists() && wrappedFile.length() > GCM_IV_LEN + 16) {
            val blob = wrappedFile.readBytes()
            val iv = blob.copyOfRange(0, GCM_IV_LEN)
            val cipherBytes = blob.copyOfRange(GCM_IV_LEN, blob.size)
            val cipher = Cipher.getInstance("AES/GCM/NoPadding")
            cipher.init(Cipher.DECRYPT_MODE, secretKey, GCMParameterSpec(GCM_TAG_BITS, iv))
            cipher.updateAAD(KEYSTORE_AAD)
            val plain = cipher.doFinal(cipherBytes)
            check(plain.size == SEED_BYTE_LEN) { "Unwrapped seed size mismatch" }
            return plain
        }

        val freshSeed = ByteArray(SEED_BYTE_LEN)
        SecureRandom().nextBytes(freshSeed)

        val cipher = Cipher.getInstance("AES/GCM/NoPadding")
        cipher.init(Cipher.ENCRYPT_MODE, secretKey)
        cipher.updateAAD(KEYSTORE_AAD)
        val iv = cipher.iv
        check(iv != null && iv.size == GCM_IV_LEN) { "Unexpected Keystore GCM IV length" }
        val encrypted = cipher.doFinal(freshSeed)

        val outBlob = ByteArray(iv.size + encrypted.size)
        System.arraycopy(iv, 0, outBlob, 0, iv.size)
        System.arraycopy(encrypted, 0, outBlob, iv.size, encrypted.size)

        val tmpFile = File(appCtx.noBackupFilesDir, "$WRAPPED_FILE_NAME.tmp")
        tmpFile.writeBytes(outBlob)
        if (!tmpFile.renameTo(wrappedFile)) {
            wrappedFile.writeBytes(outBlob)
            tmpFile.delete()
        }
        return freshSeed
    }

    private fun getOrCreateHardwareKey(): SecretKey {
        val ks = KeyStore.getInstance(ANDROID_KEYSTORE).apply { load(null) }
        val existing = ks.getEntry(KEY_ALIAS, null) as? KeyStore.SecretKeyEntry
        if (existing != null) {
            return existing.secretKey
        }

        val builder = KeyGenParameterSpec.Builder(
            KEY_ALIAS,
            KeyProperties.PURPOSE_ENCRYPT or KeyProperties.PURPOSE_DECRYPT
        )
            .setBlockModes(KeyProperties.BLOCK_MODE_GCM)
            .setEncryptionPaddings(KeyProperties.ENCRYPTION_PADDING_NONE)
            .setKeySize(256)
            .setRandomizedEncryptionRequired(true)

        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.P) {
            // 优先尝试 StrongBox 安全芯片，不支持的机型自动回退至 TEE
            return try {
                builder.setIsStrongBoxBacked(true)
                generateKey(builder.build())
            } catch (_: Exception) {
                builder.setIsStrongBoxBacked(false)
                generateKey(builder.build())
            }
        }
        return generateKey(builder.build())
    }

    private fun generateKey(spec: KeyGenParameterSpec): SecretKey {
        val keyGenerator = KeyGenerator.getInstance(
            KeyProperties.KEY_ALGORITHM_AES,
            ANDROID_KEYSTORE
        )
        keyGenerator.init(spec)
        return keyGenerator.generateKey()
    }
}
