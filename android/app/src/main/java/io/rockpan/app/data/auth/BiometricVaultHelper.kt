package io.rockpan.app.data.auth

import android.content.Context
import android.content.ContextWrapper
import android.security.keystore.KeyGenParameterSpec
import android.security.keystore.KeyPermanentlyInvalidatedException
import android.security.keystore.KeyProperties
import androidx.biometric.BiometricManager
import androidx.biometric.BiometricPrompt
import androidx.core.content.ContextCompat
import androidx.fragment.app.FragmentActivity
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Job
import kotlinx.coroutines.launch
import java.io.File
import java.security.KeyStore
import java.util.concurrent.atomic.AtomicBoolean
import javax.crypto.Cipher
import javax.crypto.KeyGenerator
import javax.crypto.SecretKey
import javax.crypto.spec.GCMParameterSpec

/**
 * 硬件绑定生物识别保险箱助手：
 * - 密钥由 AndroidKeyStore AES-256-GCM 托管，强制要求强生物识别鉴权并在指纹/面容变更时自动失效；
 * - 密文落盘于 noBackupFilesDir，绝不明文保存主密码，绝不进入云备份；
 * - 每次解密所得字节数组交由调用方解锁核心后立即 fill(0) 擦除。
 */
object BiometricVaultHelper {
    private const val ANDROID_KEYSTORE = "AndroidKeyStore"
    private const val KEY_ALIAS = "rockpan_biometric_vault_aes_v1"
    private const val TRANSFORMATION = "AES/GCM/NoPadding"
    private const val GCM_TAG_BITS = 128
    private const val BLOB_FILE_NAME = "rockpan_vault_biometric_v1.bin"
    private const val BLOB_MAGIC_VERSION: Byte = 1

    fun isBiometricAvailable(context: Context): Boolean {
        val manager = BiometricManager.from(context.applicationContext)
        return manager.canAuthenticate(BiometricManager.Authenticators.BIOMETRIC_STRONG) ==
            BiometricManager.BIOMETRIC_SUCCESS
    }

    fun isEnabled(context: Context): Boolean {
        val blobFile = sealedBlobFile(context)
        if (!blobFile.exists() || blobFile.length() <= 16L) {
            return false
        }
        return runCatching {
            val ks = KeyStore.getInstance(ANDROID_KEYSTORE).apply { load(null) }
            ks.containsAlias(KEY_ALIAS)
        }.getOrDefault(false)
    }

    fun clear(context: Context) {
        runCatching {
            val file = sealedBlobFile(context)
            if (file.exists()) {
                file.writeBytes(ByteArray(0))
                file.delete()
            }
        }
        runCatching {
            val ks = KeyStore.getInstance(ANDROID_KEYSTORE).apply { load(null) }
            if (ks.containsAlias(KEY_ALIAS)) {
                ks.deleteEntry(KEY_ALIAS)
            }
        }
    }

    /**
     * 经系统强生物识别鉴权后，将主密码字节以硬件密钥加密封存至 noBackupFilesDir。
     * 注意：无论成功、失败或取消，本方法均会擦除传入的 masterPasswordBytes。
     */
    fun enroll(
        activity: FragmentActivity,
        masterPasswordBytes: ByteArray,
        onSuccess: () -> Unit,
        onError: (String) -> Unit
    ) {
        if (!isBiometricAvailable(activity)) {
            wipeBytes(masterPasswordBytes)
            onError("当前设备未录入或不支持强生物识别")
            return
        }

        val secretCopy = masterPasswordBytes.copyOf()
        wipeBytes(masterPasswordBytes)

        val cipher = try {
            clear(activity)
            val key = generateFreshSecretKey()
            Cipher.getInstance(TRANSFORMATION).apply {
                init(Cipher.ENCRYPT_MODE, key)
            }
        } catch (err: Exception) {
            wipeBytes(secretCopy)
            clear(activity)
            onError("初始化安全密钥失败：${err.message ?: "硬件不支持"}")
            return
        }

        val executor = ContextCompat.getMainExecutor(activity)
        val prompt = BiometricPrompt(
            activity,
            executor,
            object : BiometricPrompt.AuthenticationCallback() {
                override fun onAuthenticationSucceeded(result: BiometricPrompt.AuthenticationResult) {
                    try {
                        val authedCipher = result.cryptoObject?.cipher
                            ?: throw IllegalStateException("未获取到安全加密句柄")
                        val ciphertext = authedCipher.doFinal(secretCopy)
                        val blob = encodeSealedBlob(authedCipher.iv, ciphertext)
                        writeBlobAtomically(activity, blob)
                        wipeBytes(ciphertext)
                        wipeBytes(blob)
                        onSuccess()
                    } catch (err: Exception) {
                        clear(activity)
                        onError("生物识别加密封存失败：${err.message ?: "请重试"}")
                    } finally {
                        wipeBytes(secretCopy)
                    }
                }

                override fun onAuthenticationError(errorCode: Int, errString: CharSequence) {
                    wipeBytes(secretCopy)
                    clear(activity)
                    if (errorCode == BiometricPrompt.ERROR_USER_CANCELED ||
                        errorCode == BiometricPrompt.ERROR_NEGATIVE_BUTTON
                    ) {
                        onError("已取消开启生物识别解锁")
                    } else {
                        onError(errString.toString().ifBlank { "生物识别认证失败" })
                    }
                }

                override fun onAuthenticationFailed() {
                    // 系统弹窗允许重试，不在此提前擦除 secretCopy
                }
            }
        )

        val promptInfo = BiometricPrompt.PromptInfo.Builder()
            .setTitle("启用生物识别解锁")
            .setSubtitle("验证指纹或面容以安全封存保险箱解锁凭据")
            .setNegativeButtonText("取消")
            .setAllowedAuthenticators(BiometricManager.Authenticators.BIOMETRIC_STRONG)
            .build()

        prompt.authenticate(promptInfo, BiometricPrompt.CryptoObject(cipher))
    }

    /**
     * 唤起系统强生物识别并解密封存的主密码字节。
     * 注意：本方法持有 plainBytes 所有权并在 onDecrypted 返回或抛出异常后立即执行 fill(0) 擦除；
     * 若调用方需跨协程异步消费，请立即通过 [launchWithWipedSecret] 移交确定性所有权副本。
     */
    fun authenticateAndDecrypt(
        activity: FragmentActivity,
        onDecrypted: (ByteArray) -> Unit,
        onInvalidated: (String) -> Unit,
        onError: (String) -> Unit
    ) {
        if (!isBiometricAvailable(activity)) {
            onInvalidated("设备生物识别暂不可用，请使用主密码解锁")
            return
        }
        val blobFile = sealedBlobFile(activity)
        val rawBlob = runCatching { blobFile.readBytes() }.getOrNull()
        val parsed = rawBlob?.let { decodeSealedBlob(it) }
        if (rawBlob != null) wipeBytes(rawBlob)
        if (parsed == null) {
            clear(activity)
            onInvalidated("生物识别凭据已失效，请使用主密码解锁")
            return
        }
        val (iv, ciphertext) = parsed

        val cipher = try {
            val ks = KeyStore.getInstance(ANDROID_KEYSTORE).apply { load(null) }
            val key = ks.getKey(KEY_ALIAS, null) as? SecretKey
                ?: throw KeyPermanentlyInvalidatedException("密钥不存在")
            Cipher.getInstance(TRANSFORMATION).apply {
                init(Cipher.DECRYPT_MODE, key, GCMParameterSpec(GCM_TAG_BITS, iv))
            }
        } catch (_: KeyPermanentlyInvalidatedException) {
            wipeBytes(iv)
            wipeBytes(ciphertext)
            clear(activity)
            onInvalidated("检测到系统指纹或面容变更，请使用主密码解锁后重新开启")
            return
        } catch (_: Exception) {
            wipeBytes(iv)
            wipeBytes(ciphertext)
            clear(activity)
            onInvalidated("安全密钥不可用，已平滑回退至主密码解锁")
            return
        }

        val executor = ContextCompat.getMainExecutor(activity)
        val prompt = BiometricPrompt(
            activity,
            executor,
            object : BiometricPrompt.AuthenticationCallback() {
                override fun onAuthenticationSucceeded(result: BiometricPrompt.AuthenticationResult) {
                    var plainBytes: ByteArray? = null
                    try {
                        val authedCipher = result.cryptoObject?.cipher
                            ?: throw IllegalStateException("未获取到安全解密句柄")
                        plainBytes = authedCipher.doFinal(ciphertext)
                        onDecrypted(plainBytes)
                    } catch (_: Exception) {
                        clear(activity)
                        onInvalidated("生物识别解密失败，请使用主密码解锁")
                    } finally {
                        plainBytes?.let { wipeBytes(it) }
                        wipeBytes(iv)
                        wipeBytes(ciphertext)
                    }
                }

                override fun onAuthenticationError(errorCode: Int, errString: CharSequence) {
                    wipeBytes(iv)
                    wipeBytes(ciphertext)
                    if (errorCode == BiometricPrompt.ERROR_USER_CANCELED ||
                        errorCode == BiometricPrompt.ERROR_NEGATIVE_BUTTON
                    ) {
                        // 用户主动切回主密码输入，不提示报错
                        return
                    }
                    onError(errString.toString().ifBlank { "生物识别认证未完成，请输入主密码" })
                }

                override fun onAuthenticationFailed() {
                    // 等待用户重试或主动点击使用主密码
                }
            }
        )

        val promptInfo = BiometricPrompt.PromptInfo.Builder()
            .setTitle("解锁 RockPan 保险箱")
            .setSubtitle("验证指纹或面容以快速解封本机凭据")
            .setNegativeButtonText("使用主密码")
            .setAllowedAuthenticators(BiometricManager.Authenticators.BIOMETRIC_STRONG)
            .build()

        prompt.authenticate(promptInfo, BiometricPrompt.CryptoObject(cipher))
    }

    internal fun encodeSealedBlob(iv: ByteArray, ciphertext: ByteArray): ByteArray {
        require(iv.isNotEmpty() && iv.size <= 32) { "非法 GCM IV 长度" }
        require(ciphertext.isNotEmpty()) { "密文不能为空" }
        val out = ByteArray(2 + iv.size + ciphertext.size)
        out[0] = BLOB_MAGIC_VERSION
        out[1] = iv.size.toByte()
        iv.copyInto(out, destinationOffset = 2)
        ciphertext.copyInto(out, destinationOffset = 2 + iv.size)
        return out
    }

    internal fun decodeSealedBlob(blob: ByteArray): Pair<ByteArray, ByteArray>? {
        if (blob.size < 4) return null
        if (blob[0] != BLOB_MAGIC_VERSION) return null
        val ivLen = blob[1].toInt() and 0xFF
        if (ivLen <= 0 || ivLen > 32 || blob.size <= 2 + ivLen) return null
        val iv = blob.copyOfRange(2, 2 + ivLen)
        val ciphertext = blob.copyOfRange(2 + ivLen, blob.size)
        return iv to ciphertext
    }

    /**
     * 以确定性所有权将敏感明文字节交接给异步协程消费：
     * 1) 同步复制私有缓冲并立即擦除调用方传入的 [secretBytes]；
     * 2) 通过 try/finally + Job.invokeOnCompletion 双重兜底，确保无论正常完成、抛出异常，
     *    还是 [scope] 在协程启动前/已处于取消态，均确定性执行 fill(0) 擦除。
     */
    fun launchWithWipedSecret(
        scope: CoroutineScope,
        secretBytes: ByteArray,
        block: suspend (ByteArray) -> Unit
    ): Job {
        val ownedCopy = secretBytes.copyOf()
        wipeBytes(secretBytes)
        return launchWipingOwnedBuffer(scope, ownedCopy, block)
    }

    internal fun launchWipingOwnedBuffer(
        scope: CoroutineScope,
        ownedCopy: ByteArray,
        block: suspend (ByteArray) -> Unit
    ): Job {
        val wiped = AtomicBoolean(false)
        fun wipeOnce() {
            if (wiped.compareAndSet(false, true)) {
                wipeBytes(ownedCopy)
            }
        }
        val job = try {
            scope.launch {
                try {
                    block(ownedCopy)
                } finally {
                    wipeOnce()
                }
            }
        } catch (err: Throwable) {
            wipeOnce()
            throw err
        }
        job.invokeOnCompletion { wipeOnce() }
        if (job.isCancelled || job.isCompleted) {
            wipeOnce()
        }
        return job
    }

    fun wipeBytes(buf: ByteArray) {
        buf.fill(0)
    }

    private fun sealedBlobFile(context: Context): File {
        return File(context.applicationContext.noBackupFilesDir, BLOB_FILE_NAME)
    }

    private fun writeBlobAtomically(context: Context, blob: ByteArray) {
        val target = sealedBlobFile(context)
        val tmp = File(target.parentFile, "$BLOB_FILE_NAME.tmp")
        tmp.writeBytes(blob)
        if (!tmp.renameTo(target)) {
            target.writeBytes(blob)
            tmp.delete()
        }
    }

    private fun generateFreshSecretKey(): SecretKey {
        val keyGen = KeyGenerator.getInstance(KeyProperties.KEY_ALGORITHM_AES, ANDROID_KEYSTORE)
        val spec = KeyGenParameterSpec.Builder(
            KEY_ALIAS,
            KeyProperties.PURPOSE_ENCRYPT or KeyProperties.PURPOSE_DECRYPT
        )
            .setBlockModes(KeyProperties.BLOCK_MODE_GCM)
            .setEncryptionPaddings(KeyProperties.ENCRYPTION_PADDING_NONE)
            .setKeySize(256)
            .setUserAuthenticationRequired(true)
            .setInvalidatedByBiometricEnrollment(true)
            .build()
        keyGen.init(spec)
        return keyGen.generateKey()
    }
}

tailrec fun Context.findFragmentActivity(): FragmentActivity? = when (this) {
    is FragmentActivity -> this
    is ContextWrapper -> baseContext.findFragmentActivity()
    else -> null
}
