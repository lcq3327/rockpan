package io.rockpan.app.data.api

import io.rockpan.app.data.model.ApiErrorBody
import io.rockpan.app.data.model.DriveMountRequest
import io.rockpan.app.data.model.DriveMountResponseDto
import io.rockpan.app.data.model.ListDrivesResponseDto
import io.rockpan.app.data.model.OfflineCacheListResponseDto
import io.rockpan.app.data.model.PreflightResponseDto
import io.rockpan.app.data.model.ProbesSummaryResponseDto
import io.rockpan.app.data.model.QuickAccessResponseDto
import io.rockpan.app.data.model.VaultStatusDto
import io.rockpan.app.data.model.VaultUnlockRequest
import io.rockpan.app.data.model.XferTasksResponseDto
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.flow.MutableSharedFlow
import kotlinx.coroutines.flow.SharedFlow
import kotlinx.coroutines.flow.asSharedFlow
import kotlinx.coroutines.withContext
import kotlinx.serialization.encodeToString
import kotlinx.serialization.json.Json
import okhttp3.HttpUrl.Companion.toHttpUrlOrNull
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.RequestBody.Companion.toRequestBody
import java.io.IOException
import java.net.URLEncoder
import java.util.concurrent.TimeUnit

class RockPanApiException(
    val statusCode: Int,
    val errorCode: String?,
    override val message: String
) : IOException(message) {
    val isVaultLocked: Boolean
        get() = statusCode == HTTP_LOCKED

    companion object {
        const val HTTP_LOCKED = 423
    }
}

/**
 * 面向本机 Go 核心（127.0.0.1）的纯原生 HTTP 客户端。
 * 强制校验回环地址并区分元数据总超时与大文件数据流空闲超时（对齐 D-013 / D-024）。
 */
class RockPanApiClient(
    baseUrl: String,
    private val apiToken: String,
    val json: Json = defaultJson
) {
    val normalizedBaseUrl: String = validateLoopbackBaseUrl(baseUrl)

    private val _vaultLockedEvents = MutableSharedFlow<Unit>(extraBufferCapacity = 4)
    val vaultLockedEvents: SharedFlow<Unit> = _vaultLockedEvents.asSharedFlow()

    val metadataHttpClient: OkHttpClient = OkHttpClient.Builder()
        .connectTimeout(10, TimeUnit.SECONDS)
        .readTimeout(30, TimeUnit.SECONDS)
        .writeTimeout(30, TimeUnit.SECONDS)
        .callTimeout(60, TimeUnit.SECONDS)
        .addInterceptor { chain ->
            val original = chain.request()
            ensureLoopbackUrl(original.url.toString())
            val req = original.newBuilder()
                .header(HEADER_AUTH, "Bearer $apiToken")
                .header(HEADER_CLIENT, CLIENT_HEADER_VALUE)
                .build()
            chain.proceed(req)
        }
        .build()

    /**
     * 供大文件传输、Coil 图片流与 Media3 音视频流使用：不设短总超时，仅依赖空闲读写超时断开死连接。
     */
    val streamingHttpClient: OkHttpClient = metadataHttpClient.newBuilder()
        .readTimeout(30, TimeUnit.SECONDS)
        .writeTimeout(30, TimeUnit.SECONDS)
        .callTimeout(0, TimeUnit.SECONDS)
        .build()

    fun authorizedHeaders(): Map<String, String> = mapOf(
        HEADER_AUTH to "Bearer $apiToken",
        HEADER_CLIENT to CLIENT_HEADER_VALUE
    )

    fun buildAuthRequest(path: String): Request {
        val url = resolveUrl(path)
        return Request.Builder()
            .url(url)
            .header(HEADER_AUTH, "Bearer $apiToken")
            .header(HEADER_CLIENT, CLIENT_HEADER_VALUE)
            .build()
    }

    suspend fun getVaultStatus(): VaultStatusDto {
        val body = getJson("/api/vault/status")
        return json.decodeFromString(body)
    }

    suspend fun unlockVault(password: String): VaultStatusDto {
        val payload = json.encodeToString(VaultUnlockRequest(password = password))
        val body = postJson("/api/vault/unlock", payload)
        return json.decodeFromString(body)
    }

    suspend fun lockVault(): VaultStatusDto {
        val body = postJson("/api/vault/lock", "{}")
        return json.decodeFromString(body)
    }

    suspend fun listDrives(): ListDrivesResponseDto {
        val body = getJson("/api/drives")
        return json.decodeFromString(body)
    }

    suspend fun getQuickAccess(): QuickAccessResponseDto {
        val body = getJson("/api/quick-access")
        return json.decodeFromString(body)
    }

    suspend fun getPreflight(): PreflightResponseDto {
        val body = getJson("/api/preflight")
        return json.decodeFromString(body)
    }

    suspend fun toggleDriveMount(driveId: String, enable: Boolean): DriveMountResponseDto {
        val encodedId = URLEncoder.encode(driveId, "UTF-8").replace("+", "%20")
        val payload = json.encodeToString(DriveMountRequest(enable = enable))
        val body = postJson("/api/drives/$encodedId/mount", payload)
        return json.decodeFromString(body)
    }

    suspend fun listXferTasks(): XferTasksResponseDto {
        val body = getJson("/api/xfer/tasks")
        return json.decodeFromString(body)
    }

    suspend fun listOfflineCache(): OfflineCacheListResponseDto {
        val body = getJson("/api/offline-cache")
        return json.decodeFromString(body)
    }

    suspend fun getProbesSummary(): ProbesSummaryResponseDto {
        val body = getJson("/api/probes/summary")
        return json.decodeFromString(body)
    }

    suspend fun runProbes(): ProbesSummaryResponseDto {
        // Go 端 handleProbesRun 总超时为 90s，派生 95s 客户端避免提前掐断巡检结果
        val probeClient = metadataHttpClient.newBuilder()
            .readTimeout(95, TimeUnit.SECONDS)
            .callTimeout(95, TimeUnit.SECONDS)
            .build()
        val body = executeJson("POST", "/api/probes/run", "{}", probeClient)
        return json.decodeFromString(body)
    }

    suspend fun getJson(path: String): String = executeJson("GET", path, null)

    suspend fun postJson(path: String, jsonBody: String): String = executeJson("POST", path, jsonBody)

    suspend fun patchJson(path: String, jsonBody: String): String = executeJson("PATCH", path, jsonBody)

    suspend fun deleteJson(path: String): String = executeJson("DELETE", path, null)

    private suspend fun executeJson(
        method: String,
        path: String,
        jsonBody: String?,
        client: OkHttpClient = metadataHttpClient
    ): String =
        withContext(Dispatchers.IO) {
            val url = resolveUrl(path)
            val reqBuilder = Request.Builder().url(url)
            val body = jsonBody?.toRequestBody(JSON_MEDIA_TYPE)
                ?: if (method == "POST" || method == "PATCH") {
                    "{}".toRequestBody(JSON_MEDIA_TYPE)
                } else {
                    null
                }
            reqBuilder.method(method, body)

            client.newCall(reqBuilder.build()).execute().use { resp ->
                val raw = resp.body?.string().orEmpty()
                if (!resp.isSuccessful) {
                    if (resp.code == RockPanApiException.HTTP_LOCKED) {
                        _vaultLockedEvents.tryEmit(Unit)
                    }
                    val parsed = runCatching {
                        json.decodeFromString<ApiErrorBody>(raw)
                    }.getOrNull()
                    val message = parsed?.error?.takeIf { it.isNotBlank() }
                        ?: "本机核心请求失败 (${resp.code})"
                    throw RockPanApiException(
                        statusCode = resp.code,
                        errorCode = parsed?.code?.takeIf { it.isNotBlank() },
                        message = message
                    )
                }
                raw
            }
        }

    private fun resolveUrl(path: String): String {
        val clean = if (path.startsWith("/")) path else "/$path"
        val full = normalizedBaseUrl + clean
        ensureLoopbackUrl(full)
        return full
    }

    private fun validateLoopbackBaseUrl(raw: String): String {
        val trimmed = raw.trim().trimEnd('/')
        ensureLoopbackUrl(trimmed)
        return trimmed
    }

    private fun ensureLoopbackUrl(raw: String) {
        val parsed = raw.toHttpUrlOrNull()
            ?: throw IllegalArgumentException("无效的本机核心地址: $raw")
        val host = parsed.host.lowercase()
        require(parsed.scheme == "http" || parsed.scheme == "https") {
            "仅允许本机 HTTP/HTTPS 回环协议"
        }
        require(host == "127.0.0.1" || host == "localhost") {
            "禁止向非回环主机发送原生 API 凭据: $host"
        }
    }

    companion object {
        const val HEADER_AUTH = "Authorization"
        const val HEADER_CLIENT = "X-RockPan-Client"
        const val CLIENT_HEADER_VALUE = "android-native"
        private val JSON_MEDIA_TYPE = "application/json; charset=utf-8".toMediaType()

        val defaultJson: Json = Json {
            ignoreUnknownKeys = true
            coerceInputValues = true
            isLenient = true
        }
    }
}
