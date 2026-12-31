package io.rockpan.app.ui.screens.syncmount

import io.rockpan.app.data.model.SyncMountApplyResponseDto

const val MAX_FOUNTAIN_BLOCKS = 128

private const val BASE45_CHARSET = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZ $%*+-./:"

private val BASE45_LOOKUP: IntArray = IntArray(128) { -1 }.apply {
    for (i in BASE45_CHARSET.indices) {
        this[BASE45_CHARSET[i].code] = i
    }
}

sealed interface ParsedSyncFrame {
    data class SingleUri(val uri: String, val isLanMode: Boolean) : ParsedSyncFrame
    data class PushTarget(val uri: String) : ParsedSyncFrame
    data class Chunk(
        val index: Int,
        val total: Int,
        val jtiShort: String,
        val rawText: String
    ) : ParsedSyncFrame

    data class Fountain(
        val sid8: String,
        val k: Int,
        val seed: Long,
        val data: ByteArray,
        val rawText: String
    ) : ParsedSyncFrame

    data object Unrecognized : ParsedSyncFrame
}

enum class SyncMountCycleSpeed(val label: String, val intervalMs: Long) {
    FAST("快 0.25s", 250L),
    MEDIUM("适中 0.45s", 450L),
    SLOW("慢 0.7s", 700L)
}

/**
 * RFC 9285 Base45 解码（与 Go 端 core/syncmount/base45.go 位级等价）。
 */
fun decodeBase45(src: String): ByteArray? {
    if (src.isEmpty()) return ByteArray(0)
    if (src.length % 3 == 1) return null
    val out = ArrayList<Byte>((src.length / 3) * 2 + 1)
    fun lookup(ch: Char): Int {
        val code = ch.code
        return if (code in 0..127) BASE45_LOOKUP[code] else -1
    }
    var i = 0
    while (i < src.length) {
        if (i + 2 < src.length) {
            val c = lookup(src[i])
            val d = lookup(src[i + 1])
            val e = lookup(src[i + 2])
            if (c < 0 || d < 0 || e < 0) return null
            val n = c + d * 45 + e * 45 * 45
            if (n > 0xFFFF) return null
            out.add((n ushr 8).toByte())
            out.add((n and 0xFF).toByte())
        } else {
            val c = lookup(src[i])
            val d = lookup(src[i + 1])
            if (c < 0 || d < 0) return null
            val n = c + d * 45
            if (n > 0xFF) return null
            out.add(n.toByte())
        }
        i += 3
    }
    return ByteArray(out.size) { out[it] }
}

private fun fountainPrngInit(k: Int, seed: Long): Int {
    var h = seed.toInt() xor (k * 0x9E3779B9.toInt()) xor 0x51F2A6B3
    h = h xor (h ushr 16)
    h *= 0x85EBCA6B.toInt()
    h = h xor (h ushr 13)
    h *= 0xC2B2AE35.toInt()
    h = h xor (h ushr 16)
    if (h == 0) {
        h = 0x6D2B79F5
    }
    return h
}

private fun fountainPrngNext(state: IntArray): Int {
    var x = state[0]
    x = x xor (x shl 13)
    x = x xor (x ushr 17)
    x = x xor (x shl 5)
    state[0] = x
    return x
}

private fun fountainPrngBound(state: IntArray, n: Int): Int {
    if (n <= 1) return 0
    val unsigned = fountainPrngNext(state).toLong() and 0xFFFFFFFFL
    return (unsigned % n.toLong()).toInt()
}

/**
 * 与 Go 端 core/syncmount/fountain.go 完全位级一致的系统性优先 LT 喷泉码邻居索引生成器。
 */
fun fountainBlockIndices(k: Int, seed: Long): List<Int> {
    if (k <= 1) return listOf(0)
    if (seed in 0L until k.toLong()) return listOf(seed.toInt())
    if (k == 2) return listOf(0, 1)

    val state = intArrayOf(fountainPrngInit(k, seed))
    val r = fountainPrngBound(state, 100)
    var deg = when {
        r < 50 -> 2
        r < 80 -> 3
        r < 93 -> 4
        else -> (k / 2).coerceAtLeast(2)
    }
    if (deg > k) deg = k

    val pool = IntArray(k) { it }
    val indices = IntArray(deg)
    for (i in 0 until deg) {
        val j = i + fountainPrngBound(state, k - i)
        val tmp = pool[i]
        pool[i] = pool[j]
        pool[j] = tmp
        indices[i] = pool[i]
    }
    indices.sort()
    return indices.toList()
}

/**
 * 解析单条扫描文本：支持 rockpan://sync-mount（局域网/离线/TV 推送）、RPSF2 喷泉码与历史 RPSM1 分片。
 * 注意：RFC 9285 Base45 字符表包含空格 ' '，因此分片帧仅裁剪首尾换行符。
 */
fun parseSyncMountFrame(rawText: String): ParsedSyncFrame {
    val lineTrimmed = rawText.trim('\r', '\n')
    val fullTrimmed = lineTrimmed.trim()
    if (fullTrimmed.startsWith("rockpan://sync-mount", ignoreCase = true)) {
        if (fullTrimmed.contains("m=push", ignoreCase = true)) {
            return ParsedSyncFrame.PushTarget(uri = fullTrimmed)
        }
        val isLan = fullTrimmed.contains("m=lan", ignoreCase = true)
        return ParsedSyncFrame.SingleUri(uri = fullTrimmed, isLanMode = isLan)
    }
    if (lineTrimmed.startsWith("RPSF2:")) {
        val parts = lineTrimmed.split(":", limit = 5)
        if (parts.size == 5) {
            val sid8 = parts[1].trim().uppercase()
            val k = parts[2].trim().toIntOrNull()
            val seed = parts[3].trim().toLongOrNull()
            val b45 = parts[4]
            if (sid8.length == 8 && k != null && k in 1..MAX_FOUNTAIN_BLOCKS && seed != null && seed in 0L..0xFFFFFFFFL && b45.isNotEmpty()) {
                val data = decodeBase45(b45)
                if (data != null && data.isNotEmpty()) {
                    return ParsedSyncFrame.Fountain(
                        sid8 = sid8,
                        k = k,
                        seed = seed,
                        data = data,
                        rawText = lineTrimmed
                    )
                }
            }
        }
    }
    if (lineTrimmed.startsWith("RPSM1:")) {
        val parts = lineTrimmed.split(":", limit = 4)
        if (parts.size == 4) {
            val ratio = parts[1].split("/", limit = 2)
            if (ratio.size == 2) {
                val idx = ratio[0].trim().toIntOrNull()
                val total = ratio[1].trim().toIntOrNull()
                val jti = parts[2].trim().uppercase()
                val payload = parts[3]
                if (idx != null && total != null && total in 1..64 && idx in 1..total && jti.length == 8 && payload.isNotEmpty()) {
                    return ParsedSyncFrame.Chunk(index = idx, total = total, jtiShort = jti, rawText = lineTrimmed)
                }
            }
        }
    }
    return ParsedSyncFrame.Unrecognized
}

/**
 * 喷泉码增量接收状态结果。
 */
data class FountainAddOutcome(
    val acceptedNewFrame: Boolean,
    val solvedBlocks: Int,
    val totalBlocks: Int,
    val receivedFrames: Int,
    val completedFrames: List<String>?
)

/**
 * Android 端 RPSF2 系统性优先 LT 喷泉码 Peeling/XOR 求解收集器。
 * - 实时追踪已解出源块数与已捕获帧数；
 * - 漏扫任意系统帧时，靠后续冗余液滴即刻完成级联消元并在解完瞬间回调提交；
 * - 检测到新会话 SID 或 K 变更时自动重置。
 */
class SyncMountFountainCollector {
    private class PendingDroplet(
        val neighbors: MutableSet<Int>,
        val data: ByteArray
    )

    var activeSid8: String = ""
        private set
    var expectedBlocks: Int = 0
        private set
    private var blockSize: Int = 0
    private val solved = hashMapOf<Int, ByteArray>()
    private val pending = mutableListOf<PendingDroplet>()
    private val seenSeeds = linkedMapOf<Long, String>()

    val solvedCount: Int
        get() = solved.size

    val receivedCount: Int
        get() = seenSeeds.size

    val isComplete: Boolean
        get() = expectedBlocks > 0 && solved.size == expectedBlocks

    fun addFrame(frame: ParsedSyncFrame.Fountain): FountainAddOutcome {
        if (frame.k !in 1..MAX_FOUNTAIN_BLOCKS || frame.sid8.length != 8 || frame.data.isEmpty()) {
            return FountainAddOutcome(false, solvedCount, expectedBlocks, receivedCount, null)
        }
        if (activeSid8.isNotEmpty() && (activeSid8 != frame.sid8 || expectedBlocks != frame.k || blockSize != frame.data.size)) {
            reset()
        }
        if (activeSid8.isEmpty()) {
            activeSid8 = frame.sid8
            expectedBlocks = frame.k
            blockSize = frame.data.size
        }
        if (seenSeeds.containsKey(frame.seed)) {
            return FountainAddOutcome(
                acceptedNewFrame = false,
                solvedBlocks = solvedCount,
                totalBlocks = expectedBlocks,
                receivedFrames = receivedCount,
                completedFrames = if (isComplete) seenSeeds.values.toList() else null
            )
        }
        seenSeeds[frame.seed] = frame.rawText

        val buf = frame.data.copyOf()
        val neighbors = linkedSetOf<Int>()
        for (idx in fountainBlockIndices(frame.k, frame.seed)) {
            val solvedBlk = solved[idx]
            if (solvedBlk != null) {
                xorInPlace(buf, solvedBlk)
            } else {
                neighbors.add(idx)
            }
        }

        val queue = ArrayDeque<Pair<Int, ByteArray>>()
        when (neighbors.size) {
            0 -> Unit
            1 -> queue.addLast(neighbors.first() to buf)
            else -> pending.add(PendingDroplet(neighbors, buf))
        }

        while (queue.isNotEmpty()) {
            val (idx, blk) = queue.removeFirst()
            if (solved.containsKey(idx)) continue
            solved[idx] = blk

            val iter = pending.iterator()
            while (iter.hasNext()) {
                val drop = iter.next()
                if (drop.neighbors.remove(idx)) {
                    xorInPlace(drop.data, blk)
                }
                when (drop.neighbors.size) {
                    0 -> iter.remove()
                    1 -> {
                        val onlyIdx = drop.neighbors.first()
                        iter.remove()
                        queue.addLast(onlyIdx to drop.data)
                    }
                }
            }
        }

        return FountainAddOutcome(
            acceptedNewFrame = true,
            solvedBlocks = solvedCount,
            totalBlocks = expectedBlocks,
            receivedFrames = receivedCount,
            completedFrames = if (isComplete) seenSeeds.values.toList() else null
        )
    }

    /**
     * 当全部 K 个源块解出时返回还原后的原始信封字节（供单测验证与端到端校验）。
     */
    fun assemblePayloadOrNull(): ByteArray? {
        if (!isComplete || blockSize <= 0) return null
        val totalBytes = expectedBlocks * blockSize
        if (totalBytes < 4) return null
        val buf = ByteArray(totalBytes)
        for (i in 0 until expectedBlocks) {
            val blk = solved[i] ?: return null
            System.arraycopy(blk, 0, buf, i * blockSize, blockSize)
        }
        val origLen = ((buf[0].toInt() and 0xFF) shl 24) or
            ((buf[1].toInt() and 0xFF) shl 16) or
            ((buf[2].toInt() and 0xFF) shl 8) or
            (buf[3].toInt() and 0xFF)
        if (origLen <= 0 || origLen > totalBytes - 4) return null
        return buf.copyOfRange(4, 4 + origLen)
    }

    fun reset() {
        activeSid8 = ""
        expectedBlocks = 0
        blockSize = 0
        solved.clear()
        pending.clear()
        seenSeeds.clear()
    }

    private fun xorInPlace(dst: ByteArray, src: ByteArray) {
        for (i in dst.indices) {
            dst[i] = (dst[i].toInt() xor src[i].toInt()).toByte()
        }
    }
}

/**
 * 将 6 位数字同步口令格式化为便于肉眼核对的两组显示（例如 482917 -> "482 917"）。
 */
fun formatSyncPinDisplay(pin: String): String {
    val digits = pin.filter { it.isDigit() }
    return if (digits.length == 6) {
        "${digits.substring(0, 3)} ${digits.substring(3, 6)}"
    } else {
        digits.ifBlank { pin }
    }
}

fun formatSyncExtraLabels(keys: List<String>): String {
    if (keys.isEmpty()) return ""
    return keys.joinToString(" · ") { key ->
        when (key) {
            "global_proxy" -> "全局代理"
            "oauth_apps" -> "自建 OAuth"
            "union_pools" -> "合并池"
            "favorites" -> "收藏夹"
            "media_prefs" -> "媒体偏好"
            else -> key
        }
    }
}

/**
 * 在扫码结果页原地更新单盘重试挂载结果并重算统计数量。
 */
fun applyRetryMountOutcome(
    current: SyncMountApplyResponseDto,
    accountId: String,
    success: Boolean,
    errMsg: String? = null
): SyncMountApplyResponseDto {
    val updated = current.results.map { row ->
        if (row.accountId != accountId) {
            row
        } else if (success) {
            row.copy(
                status = "synced_mounted",
                mountError = "",
                message = "重试挂载成功，已就绪"
            )
        } else {
            row.copy(
                mountError = errMsg?.takeIf { it.isNotBlank() } ?: "挂载重试失败，请检查网络或代理"
            )
        }
    }
    return current.copy(
        results = updated,
        mountedCount = updated.count { it.status == "synced_mounted" },
        failedMountCount = updated.count {
            it.status == "failed" || (it.status == "synced_pending" && it.mountError.isNotBlank())
        }
    )
}

/**
 * 历史 RPSM1 线性分片内存收集器：支持乱序扫描、去重，并在检测到新会话 JTI 时自动重置。
 */
class SyncMountChunkCollector {
    private val collected = linkedMapOf<Int, String>()
    var expectedTotal: Int = 0
        private set
    var activeJti: String = ""
        private set

    val collectedCount: Int
        get() = collected.size

    val isComplete: Boolean
        get() = expectedTotal > 0 && collected.size == expectedTotal

    /**
     * 尝试加入一个分片；返回 Pair(是否为新捕获分片, 收齐后的完整分片列表或 null)。
     */
    fun addChunkWithStatus(chunk: ParsedSyncFrame.Chunk): Pair<Boolean, List<String>?> {
        if (activeJti.isNotEmpty() && (activeJti != chunk.jtiShort || expectedTotal != chunk.total)) {
            reset()
        }
        if (activeJti.isEmpty()) {
            activeJti = chunk.jtiShort
            expectedTotal = chunk.total
        }
        val isNew = !collected.containsKey(chunk.index)
        collected[chunk.index] = chunk.rawText
        val completed = if (isComplete) {
            (1..expectedTotal).mapNotNull { collected[it] }
        } else {
            null
        }
        return isNew to completed
    }

    /**
     * 尝试加入一个分片；若分片已收齐返回按 1..total 排序的完整列表，否则返回 null。
     */
    fun addChunk(chunk: ParsedSyncFrame.Chunk): List<String>? = addChunkWithStatus(chunk).second

    fun reset() {
        collected.clear()
        expectedTotal = 0
        activeJti = ""
    }
}

/**
 * 将后端错误码与文案转换为清晰可执行的中文用户提示。
 */
fun formatSyncMountErrorMessage(code: String?, rawMessage: String?): String {
    val msg = rawMessage?.trim().orEmpty()
    return when (code?.lowercase()?.trim()) {
        "invalid_qr_format" -> msg.ifBlank { "未识别为 RockPan 同步二维码，请确认扫描的是桌面端、手机或电视端同步二维码。" }
        "signature_mismatch" -> msg.ifBlank { "二维码完整性校验失败，内容可能被篡改或截断，请重新生成后再扫。" }
        "ticket_expired" -> msg.ifBlank { "该同步二维码已过期，请在发送端或电视端刷新后重新扫描。" }
        "ticket_already_used" -> msg.ifBlank { "此同步码为一次性使用且已完成同步，已自动失效；如需再次同步请重新生成。" }
        "invalid_pin" -> msg.ifBlank { "6 位同步口令错误，请核对对方屏幕显示的临时数字。" }
        "clock_skew" -> msg.ifBlank { "设备间系统时间偏差超过 60 秒，请开启自动校准时间后重试。" }
        "vault_locked" -> msg.ifBlank { "请先解锁保险箱主密码后再执行网盘同步挂载。" }
        "lan_unreachable" -> msg.ifBlank { "无法连接局域网目标设备，请确认同一 Wi-Fi、防火墙放行或改用离线二维码直传。" }
        "payload_too_large" -> msg.ifBlank { "所选网盘凭证体积超出上限，请减少单次勾选数量或使用局域网同步。" }
        "rate_limited" -> msg.ifBlank { "错误次数过多，当前同步会话已自动锁定，请在对方设备重新生成。" }
        else -> msg.ifBlank { "解析同步二维码失败，请重试。" }
    }
}
