package io.rockpan.app.ui.screens.adddrive

import io.rockpan.app.data.model.DriveConnectMethodOptionDto
import io.rockpan.app.data.model.DriveConnectProviderDto
import io.rockpan.app.data.model.OAuthAppStatusDto
import kotlinx.serialization.json.Json
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import kotlinx.serialization.json.put
import java.net.URI

val OAUTH_APP_DRIVERS: Set<String> = setOf(
    "BaiduNetdisk",
    "AliyundriveOpen",
    "GoogleDrive",
    "Onedrive"
)

const val METHOD_WEBDAV_CONFIG = "webdav_config"

private val helperJson = Json { ignoreUnknownKeys = true; isLenient = true }

fun buildWebDavProviderOption(): DriveConnectProviderDto = DriveConnectProviderDto(
    driver = "WebDav",
    name = "WebDAV",
    tier = "extended",
    tagline = "连接 NAS / 自建网盘或局域网桌面节点（HTTPS 或可信内网 HTTP）",
    primaryMethod = METHOD_WEBDAV_CONFIG,
    primaryLabel = "地址账密接入",
    primaryHint = "填写 WebDAV 地址、用户名与密码安全接入（强制校验证书，禁止 URL 内嵌密码）",
    fallbackMethods = emptyList(),
    needsProxy = false,
    requiresOnlineOptIn = false,
    supportsRootDir = true,
    supportsBackupDriver = false
)

fun mergeExtendedProvidersWithWebDav(
    extended: List<DriveConnectProviderDto>
): List<DriveConnectProviderDto> {
    if (extended.any { it.driver.equals("WebDav", ignoreCase = true) }) {
        return extended
    }
    return extended + buildWebDavProviderOption()
}

fun allMethodsForProvider(provider: DriveConnectProviderDto): List<DriveConnectMethodOptionDto> {
    val seen = LinkedHashSet<String>()
    val result = mutableListOf<DriveConnectMethodOptionDto>()
    if (provider.primaryMethod.isNotBlank() && seen.add(provider.primaryMethod)) {
        result.add(
            DriveConnectMethodOptionDto(
                method = provider.primaryMethod,
                label = provider.primaryLabel,
                hint = provider.primaryHint
            )
        )
    }
    for (opt in provider.fallbackMethods) {
        if (opt.method.isNotBlank() && seen.add(opt.method)) {
            result.add(opt)
        }
    }
    return result
}

fun needsOAuthConfigBeforeConnect(
    provider: DriveConnectProviderDto,
    activeMethod: String,
    oauthApp: OAuthAppStatusDto?
): Boolean {
    if (provider.driver !in OAUTH_APP_DRIVERS) return false
    if (oauthApp?.configured == true || oauthApp?.builtIn == true) return false
    if (provider.driver == "BaiduNetdisk" &&
        (activeMethod == "native_qr" || activeMethod == "android_webview_login")
    ) {
        return false
    }
    return activeMethod == "native_qr" ||
        activeMethod == "webview_scan" ||
        activeMethod == "android_webview_login" ||
        activeMethod == "oauth_browser"
}

fun shouldShowOAuthConfigCard(
    provider: DriveConnectProviderDto,
    activeMethod: String
): Boolean {
    return when (provider.driver) {
        "GoogleDrive", "Onedrive", "AliyundriveOpen" -> true
        "BaiduNetdisk" -> activeMethod == "oauth_browser"
        else -> false
    }
}

fun supportsCloudAppLaunch(driverName: String): Boolean {
    return when (driverName.trim()) {
        "BaiduNetdisk",
        "189CloudPC", "189Cloud",
        "139Yun",
        "WoPan",
        "Quark",
        "UC",
        "AliyundriveOpen",
        "Thunder", "ThunderX" -> true
        else -> false
    }
}

fun parseGoogleOAuthClientJson(rawJson: String): Result<Pair<String, String>> = runCatching {
    val root = helperJson.parseToJsonElement(rawJson.trim()).jsonObject
    val block = (root["installed"] as? JsonObject)
        ?: (root["web"] as? JsonObject)
        ?: root
    val clientId = block["client_id"]?.jsonPrimitive?.content?.trim().orEmpty()
    val clientSecret = block["client_secret"]?.jsonPrimitive?.content?.trim().orEmpty()
    require(clientId.isNotEmpty() && clientSecret.isNotEmpty()) {
        "该 JSON 缺少 client_id 或 client_secret，请确认下载的是 Google OAuth 客户端 JSON"
    }
    clientId to clientSecret
}

/**
 * 解析手动 Token / JSON 凭据输入框：
 * - 以 '{' 开头时校验并解析为 JsonObject；
 * - 否则按纯文本 pasted_input 透传给 Go 核心。
 */
fun parseManualTokenPayload(rawInput: String): Result<Pair<String?, JsonObject?>> {
    val trimmed = rawInput.trim()
    if (trimmed.isEmpty()) {
        return Result.failure(IllegalArgumentException("请输入网盘 Token、Cookie 或 JSON 凭据"))
    }
    return if (trimmed.startsWith("{")) {
        runCatching {
            val obj = helperJson.parseToJsonElement(trimmed).jsonObject
            null to obj
        }.recoverCatching {
            throw IllegalArgumentException("JSON 格式无法解析，请确认花括号与字段引号完整，或直接粘贴纯 Token 文本")
        }
    } else {
        Result.success(trimmed to null)
    }
}

fun buildS3AdditionJson(
    endpoint: String,
    bucket: String,
    region: String,
    accessKeyId: String,
    secretAccessKey: String,
    sessionToken: String,
    customHost: String,
    listVersion: String,
    forcePathStyle: Boolean
): Result<JsonObject> {
    val cleanEndpoint = endpoint.trim()
    val cleanBucket = bucket.trim()
    val cleanAk = accessKeyId.trim()
    val cleanSk = secretAccessKey.trim()
    if (cleanEndpoint.isEmpty() || cleanBucket.isEmpty() || cleanAk.isEmpty() || cleanSk.isEmpty()) {
        return Result.failure(IllegalArgumentException("请完整填写 Endpoint、Bucket、AccessKey ID 与 SecretAccessKey"))
    }
    val obj = buildJsonObject {
        put("endpoint", cleanEndpoint)
        put("bucket", cleanBucket)
        put("region", region.trim().ifEmpty { "us-east-1" })
        put("access_key_id", cleanAk)
        put("secret_access_key", cleanSk)
        if (sessionToken.trim().isNotEmpty()) put("session_token", sessionToken.trim())
        if (customHost.trim().isNotEmpty()) put("custom_host", customHost.trim())
        put("list_object_version", listVersion.trim().ifEmpty { "v2" })
        put("force_path_style", forcePathStyle)
    }
    return Result.success(obj)
}

fun buildOneDriveTokenAdditionJson(
    region: String,
    clientId: String,
    clientSecret: String,
    refreshToken: String,
    redirectUri: String,
    isSharepoint: Boolean,
    siteId: String
): Result<JsonObject> {
    val cid = clientId.trim()
    val csec = clientSecret.trim()
    val rt = refreshToken.trim()
    if (cid.isEmpty() || csec.isEmpty() || rt.isEmpty()) {
        return Result.failure(IllegalArgumentException("请完整填写 Client ID、Client Secret 与 Refresh Token"))
    }
    val normalizedRegion = when (region.trim().lowercase()) {
        "china", "cn" -> "cn"
        "us" -> "us"
        "de" -> "de"
        else -> "global"
    }
    val obj = buildJsonObject {
        put("region", normalizedRegion)
        put("client_id", cid)
        put("client_secret", csec)
        put("refresh_token", rt)
        put("redirect_uri", redirectUri.trim().ifEmpty { "http://localhost" })
        put("is_sharepoint", isSharepoint)
        if (isSharepoint && siteId.trim().isNotEmpty()) {
            put("site_id", siteId.trim())
        }
    }
    return Result.success(obj)
}

/**
 * 校验并构建 WebDAV 驱动配置 JSON（对齐 Go 端 core/driver/webdav/adapter.go 安全边界）：
 * - 键名必须为 "address"；
 * - 禁止 URL 内嵌 user:pass@；
 * - 无条件锁死 tls_insecure_skip_verify = false。
 */
fun buildWebDavAdditionJson(
    address: String,
    username: String,
    password: String,
    vendor: String = "other",
    rootFolderPath: String = "/"
): Result<JsonObject> {
    val cleanAddr = address.trim()
    val cleanUser = username.trim()
    if (cleanAddr.isEmpty()) {
        return Result.failure(IllegalArgumentException("WebDAV 服务地址不能为空"))
    }
    val uri = runCatching { URI(cleanAddr) }.getOrNull()
        ?: return Result.failure(IllegalArgumentException("WebDAV 服务地址格式非法"))
    val scheme = uri.scheme?.lowercase().orEmpty()
    if (scheme != "http" && scheme != "https") {
        return Result.failure(IllegalArgumentException("WebDAV 地址仅支持 http 或 https 协议"))
    }
    if (uri.host.isNullOrBlank()) {
        return Result.failure(IllegalArgumentException("WebDAV 地址缺少主机名"))
    }
    if (!uri.rawUserInfo.isNullOrEmpty()) {
        return Result.failure(IllegalArgumentException("禁止在 WebDAV URL 中内嵌账号密码，请在下方单独填写"))
    }
    if (cleanUser.isEmpty() || password.trim().isEmpty()) {
        return Result.failure(IllegalArgumentException("WebDAV 用户名与密码不能为空"))
    }
    val normRoot = rootFolderPath.trim().replace('\\', '/').let {
        when {
            it.isEmpty() || it == "/" -> "/"
            it.startsWith("/") -> it
            else -> "/$it"
        }
    }
    val safeVendor = if (vendor.trim().equals("sharepoint", ignoreCase = true)) "sharepoint" else "other"
    return Result.success(
        buildJsonObject {
            put("address", cleanAddr)
            put("username", cleanUser)
            put("password", password)
            put("vendor", safeVendor)
            put("root_folder_path", normRoot)
            put("tls_insecure_skip_verify", false)
        }
    )
}
