package io.rockpan.tv.data

import io.rockpan.tv.isValidPrivateLanIpv4
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancel
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.put
import java.io.BufferedInputStream
import java.io.ByteArrayOutputStream
import java.io.Closeable
import java.io.InputStream
import java.net.Inet4Address
import java.net.InetAddress
import java.net.NetworkInterface
import java.net.ServerSocket
import java.net.Socket
import java.security.MessageDigest
import java.security.SecureRandom

/**
 * 临时局域网 .rpbak 导入接收器：
 * - 仅在用户进入「局域网手机导入」页面时启动，绑定具体 RFC1918 私网 IPv4（绝不监听通配地址）；
 * - 强制一次性随机 24B 令牌 + 5 分钟超时 + 16 MiB 上限；
 * - 导入成功或离开页面立即关闭，并在 finally 中擦除内存中的备份包字节。
 */
class TvLanImportServer(
    private val bindAddress: String? = null,
    private val ttlMs: Long = DEFAULT_TTL_MS,
    private val onImport: suspend (bundleBytes: ByteArray, passphrase: String, conflictPolicy: String) -> Result<String>
) : Closeable {

    data class SessionInfo(
        val url: String,
        val token: String,
        val host: String,
        val port: Int,
        val expiresAtMs: Long
    )

    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.IO)
    private val rng = SecureRandom()
    private var serverSocket: ServerSocket? = null
    @Volatile
    private var closed = false
    @Volatile
    var session: SessionInfo? = null
        private set

    fun start(): SessionInfo {
        val targetIp = bindAddress?.trim()?.takeIf { it.isNotEmpty() }
            ?: discoverPrivateLanIpv4()
            ?: throw IllegalStateException("未检测到可用的局域网 IPv4 地址，请确认电视已连接 Wi-Fi 或网线")
        val inet = InetAddress.getByName(targetIp)
        val socket = ServerSocket(0, 8, inet)
        serverSocket = socket

        val tokBytes = ByteArray(24)
        rng.nextBytes(tokBytes)
        val token = tokBytes.joinToString("") { "%02x".format(it) }
        val info = SessionInfo(
            url = "http://$targetIp:${socket.localPort}/import/$token",
            token = token,
            host = targetIp,
            port = socket.localPort,
            expiresAtMs = System.currentTimeMillis() + ttlMs
        )
        session = info

        scope.launch {
            while (!closed && !socket.isClosed) {
                val client = runCatching { socket.accept() }.getOrNull() ?: break
                launch { handleClient(client, token) }
            }
        }
        scope.launch {
            delay(ttlMs)
            close()
        }
        return info
    }

    override fun close() {
        if (closed) return
        closed = true
        runCatching { serverSocket?.close() }
        serverSocket = null
        scope.cancel()
    }

    private suspend fun handleClient(socket: Socket, expectedToken: String) {
        socket.use { sock ->
            sock.soTimeout = 30_000
            val input = BufferedInputStream(sock.getInputStream())
            val output = sock.getOutputStream()

            val requestLine = readAsciiLine(input) ?: return
            val parts = requestLine.split(" ")
            if (parts.size < 2) {
                writeResponse(output, 400, "text/plain; charset=utf-8", "Bad Request")
                return
            }
            val method = parts[0].uppercase()
            val rawPath = parts[1].substringBefore('?')

            val headers = mutableMapOf<String, String>()
            while (true) {
                val line = readAsciiLine(input) ?: break
                if (line.isEmpty()) break
                val colon = line.indexOf(':')
                if (colon > 0) {
                    headers[line.substring(0, colon).trim().lowercase()] =
                        line.substring(colon + 1).trim()
                }
            }

            if (System.currentTimeMillis() > (session?.expiresAtMs ?: 0L)) {
                writeResponse(output, 403, "text/plain; charset=utf-8", "导入链接已过期，请在电视上刷新二维码")
                close()
                return
            }

            val prefix = "/import/"
            if (!rawPath.startsWith(prefix)) {
                writeResponse(output, 403, "text/plain; charset=utf-8", "Forbidden")
                return
            }
            val providedToken = rawPath.removePrefix(prefix)
            val tokenValid = MessageDigest.isEqual(
                providedToken.toByteArray(Charsets.UTF_8),
                expectedToken.toByteArray(Charsets.UTF_8)
            )
            if (!tokenValid) {
                writeResponse(output, 403, "text/plain; charset=utf-8", "Invalid token")
                return
            }

            when (method) {
                "GET" -> {
                    writeResponse(output, 200, "text/html; charset=utf-8", buildUploadPageHtml(providedToken))
                }

                "POST" -> {
                    handleMultipartPost(input, output, headers)
                }

                else -> {
                    writeResponse(output, 405, "text/plain; charset=utf-8", "Method Not Allowed")
                }
            }
        }
    }

    private suspend fun handleMultipartPost(
        input: InputStream,
        output: java.io.OutputStream,
        headers: Map<String, String>
    ) {
        val contentType = headers["content-type"].orEmpty()
        val boundary = extractBoundary(contentType)
        if (boundary.isNullOrBlank()) {
            writeJson(output, 400, false, "请求格式错误：缺少 multipart boundary")
            return
        }
        val contentLength = headers["content-length"]?.toIntOrNull() ?: -1
        if (contentLength <= 0) {
            writeJson(output, 400, false, "请先选择 .rpbak 备份文件")
            return
        }
        if (contentLength > MAX_BODY_BYTES) {
            writeJson(output, 413, false, "备份包超过 16 MiB 安全上限")
            return
        }

        val bodyBytes = readExactBytes(input, contentLength)
        var fileBytes = ByteArray(0)
        try {
            val parsed = parseMultipartFormData(bodyBytes, boundary)
            fileBytes = parsed.fileBytes
            if (fileBytes.isEmpty()) {
                writeJson(output, 400, false, "未接收到有效的 .rpbak 文件内容")
                return
            }
            if (parsed.passphrase.isBlank()) {
                writeJson(output, 400, false, "请输入备份密码")
                return
            }
            val result = onImport(fileBytes, parsed.passphrase, parsed.conflictPolicy)
            if (result.isSuccess) {
                writeJson(output, 200, true, result.getOrDefault("导入成功"))
                // 延迟 400ms 确保响应刷新后再关闭监听
                scope.launch {
                    delay(400L)
                    close()
                }
            } else {
                val msg = result.exceptionOrNull()?.message ?: "导入失败，请核对备份密码与文件"
                writeJson(output, 400, false, msg)
            }
        } finally {
            fileBytes.fill(0)
            bodyBytes.fill(0)
        }
    }

    private fun writeJson(output: java.io.OutputStream, status: Int, ok: Boolean, message: String) {
        val json = buildJsonObject {
            put("ok", ok)
            put("message", message)
        }.toString()
        writeResponse(output, status, "application/json; charset=utf-8", json)
    }

    private fun writeResponse(
        output: java.io.OutputStream,
        status: Int,
        contentType: String,
        body: String
    ) {
        val bodyBytes = body.toByteArray(Charsets.UTF_8)
        val reason = when (status) {
            200 -> "OK"
            400 -> "Bad Request"
            403 -> "Forbidden"
            405 -> "Method Not Allowed"
            413 -> "Payload Too Large"
            else -> "Error"
        }
        val header = buildString {
            append("HTTP/1.1 ").append(status).append(' ').append(reason).append("\r\n")
            append("Content-Type: ").append(contentType).append("\r\n")
            append("Content-Length: ").append(bodyBytes.size).append("\r\n")
            append("Cache-Control: no-store\r\n")
            append("Connection: close\r\n\r\n")
        }.toByteArray(Charsets.US_ASCII)
        output.write(header)
        output.write(bodyBytes)
        output.flush()
    }

    private fun readAsciiLine(input: InputStream): String? {
        val buf = ByteArrayOutputStream(128)
        while (true) {
            val b = input.read()
            if (b == -1) {
                return if (buf.size() == 0) null else buf.toString("US-ASCII")
            }
            if (b == '\n'.code) {
                val arr = buf.toByteArray()
                val len = if (arr.isNotEmpty() && arr.last() == '\r'.code.toByte()) arr.size - 1 else arr.size
                return String(arr, 0, len, Charsets.US_ASCII)
            }
            if (buf.size() > 8192) return null
            buf.write(b)
        }
    }

    private fun readExactBytes(input: InputStream, length: Int): ByteArray {
        val out = ByteArray(length)
        var offset = 0
        while (offset < length) {
            val read = input.read(out, offset, length - offset)
            if (read <= 0) break
            offset += read
        }
        return if (offset == length) out else out.copyOf(offset)
    }

    internal data class ParsedMultipart(
        val fileBytes: ByteArray,
        val passphrase: String,
        val conflictPolicy: String
    )

    companion object {
        const val DEFAULT_TTL_MS = 5 * 60 * 1000L
        const val MAX_BODY_BYTES = 16 * 1024 * 1024

        fun discoverPrivateLanIpv4(): String? {
            return runCatching {
                val ifaces = NetworkInterface.getNetworkInterfaces() ?: return null
                for (iface in ifaces.toList()) {
                    if (!iface.isUp || iface.isLoopback || iface.isVirtual) continue
                    for (addr in iface.inetAddresses.toList()) {
                        if (addr is Inet4Address && !addr.isLoopbackAddress) {
                            val host = addr.hostAddress.orEmpty()
                            if (isValidPrivateLanIpv4(host)) {
                                return host
                            }
                        }
                    }
                }
                null
            }.getOrNull()
        }

        internal fun extractBoundary(contentType: String): String? {
            if (!contentType.lowercase().contains("multipart/form-data")) return null
            val parts = contentType.split(';')
            for (p in parts) {
                val kv = p.trim().split('=', limit = 2)
                if (kv.size == 2 && kv[0].trim().equals("boundary", ignoreCase = true)) {
                    return kv[1].trim().trim('"')
                }
            }
            return null
        }

        internal fun parseMultipartFormData(body: ByteArray, boundary: String): ParsedMultipart {
            val delimiter = "--$boundary".toByteArray(Charsets.ISO_8859_1)
            val headerEndSep = "\r\n\r\n".toByteArray(Charsets.ISO_8859_1)
            var fileBytes = ByteArray(0)
            var passphrase = ""
            var policy = "skip"

            var cursor = indexOfBytes(body, delimiter, 0)
            while (cursor >= 0) {
                val partStart = cursor + delimiter.size
                if (partStart + 1 < body.size &&
                    body[partStart] == '-'.code.toByte() &&
                    body[partStart + 1] == '-'.code.toByte()
                ) {
                    break
                }
                val contentAfterDelim = if (partStart + 1 < body.size &&
                    body[partStart] == '\r'.code.toByte() &&
                    body[partStart + 1] == '\n'.code.toByte()
                ) {
                    partStart + 2
                } else {
                    partStart
                }
                val nextDelim = indexOfBytes(body, delimiter, contentAfterDelim)
                if (nextDelim < 0) break

                val headerEnd = indexOfBytes(body, headerEndSep, contentAfterDelim)
                if (headerEnd in contentAfterDelim until nextDelim) {
                    val rawHeaders = String(body, contentAfterDelim, headerEnd - contentAfterDelim, Charsets.UTF_8)
                    val valueStart = headerEnd + headerEndSep.size
                    var valueEnd = nextDelim
                    if (valueEnd >= valueStart + 2 &&
                        body[valueEnd - 2] == '\r'.code.toByte() &&
                        body[valueEnd - 1] == '\n'.code.toByte()
                    ) {
                        valueEnd -= 2
                    }
                    val fieldName = Regex("""name="([^"]+)"""").find(rawHeaders)?.groupValues?.get(1).orEmpty()
                    when (fieldName) {
                        "file" -> fileBytes = body.copyOfRange(valueStart, valueEnd)
                        "passphrase" -> passphrase = String(body, valueStart, valueEnd - valueStart, Charsets.UTF_8).trim()
                        "conflict_policy" -> {
                            val rawPol = String(body, valueStart, valueEnd - valueStart, Charsets.UTF_8).trim()
                            if (rawPol == "overwrite" || rawPol == "skip") policy = rawPol
                        }
                    }
                }
                cursor = nextDelim
            }
            return ParsedMultipart(fileBytes, passphrase, policy)
        }

        private fun indexOfBytes(haystack: ByteArray, needle: ByteArray, start: Int): Int {
            if (needle.isEmpty() || start < 0 || start > haystack.size - needle.size) return -1
            outer@ for (i in start..haystack.size - needle.size) {
                for (j in needle.indices) {
                    if (haystack[i + j] != needle[j]) continue@outer
                }
                return i
            }
            return -1
        }

        private fun buildUploadPageHtml(token: String): String {
            return """
<!doctype html>
<html lang="zh-CN">
<head>
<meta charset="utf-8" />
<meta name="viewport" content="width=device-width,initial-scale=1" />
<title>RockPan TV 导入备份</title>
<style>
  body { margin:0; font-family:-apple-system,BlinkMacSystemFont,"Segoe UI",sans-serif; background:#0a0d14; color:#f8fafc; padding:24px; }
  .card { max-width:440px; margin:24px auto; background:#141923; border:1px solid #263042; border-radius:16px; padding:24px; }
  h1 { font-size:20px; margin:0 0 8px; }
  p { color:#94a3b8; font-size:14px; margin:0 0 20px; line-height:1.5; }
  label { display:block; font-size:13px; color:#cbd5e1; margin:14px 0 6px; }
  input, select, button { width:100%; box-sizing:border-box; border-radius:10px; font-size:15px; }
  input, select { padding:12px; background:#0f141e; border:1px solid #334155; color:#f8fafc; }
  button { margin-top:20px; padding:13px; border:0; background:#4f46e5; color:#fff; font-weight:600; cursor:pointer; }
  button:disabled { opacity:0.55; }
  #msg { margin-top:16px; font-size:14px; line-height:1.5; min-height:20px; }
  .ok { color:#4ade80; } .err { color:#f87171; }
</style>
</head>
<body>
<div class="card">
  <h1>推送网盘账号到 RockPan TV</h1>
  <p>选择从电脑或手机导出的 <code>.rpbak</code> 加密备份包并输入备份密码，提交后自动导入电视端并关闭本临时页面。</p>
  <form id="f">
    <label>选择 .rpbak 文件</label>
    <input type="file" name="file" accept=".rpbak,application/octet-stream" required />
    <label>备份密码</label>
    <input type="password" name="passphrase" placeholder="输入导出时设置的备份密码" required />
    <label>同名账号处理</label>
    <select name="conflict_policy">
      <option value="skip">跳过已存在账号</option>
      <option value="overwrite">覆盖同名账号</option>
    </select>
    <button type="submit" id="btn">上传并导入到电视</button>
  </form>
  <div id="msg"></div>
</div>
<script>
document.getElementById('f').addEventListener('submit', async (e) => {
  e.preventDefault();
  const btn = document.getElementById('btn');
  const msg = document.getElementById('msg');
  btn.disabled = true;
  msg.className = '';
  msg.textContent = '正在上传并加密导入，请稍候…';
  try {
    const fd = new FormData(e.target);
    const resp = await fetch('/import/$token', { method: 'POST', body: fd });
    const data = await resp.json();
    if (resp.ok && data.ok) {
      msg.className = 'ok';
      msg.textContent = '✓ ' + (data.message || '导入成功，电视端已自动刷新');
    } else {
      msg.className = 'err';
      msg.textContent = '✕ ' + (data.message || '导入失败');
      btn.disabled = false;
    }
  } catch (err) {
    msg.className = 'err';
    msg.textContent = '✕ 网络传输失败，请确认手机与电视在同一局域网';
    btn.disabled = false;
  }
});
</script>
</body>
</html>
            """.trimIndent()
        }
    }
}
