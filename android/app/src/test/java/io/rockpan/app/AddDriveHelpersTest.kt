package io.rockpan.app

import io.rockpan.app.data.auth.AndroidAuthBridge
import io.rockpan.app.data.model.DriveConnectMethodOptionDto
import io.rockpan.app.data.model.DriveConnectProviderDto
import io.rockpan.app.data.model.OAuthAppStatusDto
import io.rockpan.app.ui.screens.adddrive.allMethodsForProvider
import io.rockpan.app.ui.screens.adddrive.buildOneDriveTokenAdditionJson
import io.rockpan.app.ui.screens.adddrive.buildS3AdditionJson
import io.rockpan.app.ui.screens.adddrive.buildWebDavAdditionJson
import io.rockpan.app.ui.screens.adddrive.mergeExtendedProvidersWithWebDav
import io.rockpan.app.ui.screens.adddrive.needsOAuthConfigBeforeConnect
import io.rockpan.app.ui.screens.adddrive.parseGoogleOAuthClientJson
import io.rockpan.app.ui.screens.adddrive.parseManualTokenPayload
import io.rockpan.app.ui.screens.adddrive.shouldShowOAuthConfigCard
import io.rockpan.app.ui.screens.adddrive.supportsCloudAppLaunch
import kotlinx.serialization.json.boolean
import kotlinx.serialization.json.jsonPrimitive
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class AddDriveHelpersTest {

    @Test
    fun `merges WebDAV as 13th drive without duplication`() {
        val base = listOf(
            DriveConnectProviderDto(driver = "Quark", name = "夸克网盘"),
            DriveConnectProviderDto(driver = "S3", name = "S3")
        )
        val merged = mergeExtendedProvidersWithWebDav(base)
        assertEquals(3, merged.size)
        assertEquals("WebDav", merged.last().driver)

        val mergedAgain = mergeExtendedProvidersWithWebDav(merged)
        assertEquals(3, mergedAgain.size)
    }

    @Test
    fun `deduplicates primary and fallback connect methods`() {
        val prov = DriveConnectProviderDto(
            driver = "BaiduNetdisk",
            primaryMethod = "android_webview_login",
            primaryLabel = "应用内网页登录",
            fallbackMethods = listOf(
                DriveConnectMethodOptionDto("android_webview_login", "重复项", ""),
                DriveConnectMethodOptionDto("native_qr", "二维码", ""),
                DriveConnectMethodOptionDto("manual_token", "手动 Token", "")
            )
        )
        val methods = allMethodsForProvider(prov)
        assertEquals(listOf("android_webview_login", "native_qr", "manual_token"), methods.map { it.method })
    }

    @Test
    fun `evaluates OAuth precondition accurately including Baidu exemption`() {
        val baidu = DriveConnectProviderDto(driver = "BaiduNetdisk")
        val google = DriveConnectProviderDto(driver = "GoogleDrive")
        val quark = DriveConnectProviderDto(driver = "Quark")
        val unconfigured = OAuthAppStatusDto(driver = "GoogleDrive", configured = false, builtIn = false)
        val configured = OAuthAppStatusDto(driver = "GoogleDrive", configured = true, builtIn = false)
        val builtIn = OAuthAppStatusDto(driver = "GoogleDrive", configured = false, builtIn = true)

        assertFalse(needsOAuthConfigBeforeConnect(baidu, "native_qr", null))
        assertFalse(needsOAuthConfigBeforeConnect(baidu, "android_webview_login", null))
        assertTrue(needsOAuthConfigBeforeConnect(baidu, "oauth_browser", null))
        assertTrue(needsOAuthConfigBeforeConnect(google, "oauth_browser", unconfigured))
        assertFalse(needsOAuthConfigBeforeConnect(google, "oauth_browser", configured))
        assertFalse(needsOAuthConfigBeforeConnect(google, "oauth_browser", builtIn))
        assertFalse(needsOAuthConfigBeforeConnect(quark, "android_webview_login", null))
    }

    @Test
    fun `parses Google OAuth client JSON variants`() {
        val installed = parseGoogleOAuthClientJson("""{"installed":{"client_id":"cid-1","client_secret":"sec-1"}}""")
        assertEquals("cid-1" to "sec-1", installed.getOrThrow())

        val web = parseGoogleOAuthClientJson("""{"web":{"client_id":"cid-2","client_secret":"sec-2"}}""")
        assertEquals("cid-2" to "sec-2", web.getOrThrow())

        val flat = parseGoogleOAuthClientJson("""{"client_id":"cid-3","client_secret":"sec-3"}""")
        assertEquals("cid-3" to "sec-3", flat.getOrThrow())

        val missing = parseGoogleOAuthClientJson("""{"installed":{"client_id":"only-id"}}""")
        assertTrue(missing.isFailure)
    }

    @Test
    fun `parses manual token text and json payloads`() {
        val rawText = parseManualTokenPayload("  plain-token-abc  ").getOrThrow()
        assertEquals("plain-token-abc", rawText.first)
        assertNull(rawText.second)

        val jsonPayload = parseManualTokenPayload("""{"refresh_token":"rt-123"}""").getOrThrow()
        assertNull(jsonPayload.first)
        assertNotNull(jsonPayload.second)
        assertEquals("rt-123", jsonPayload.second?.get("refresh_token")?.jsonPrimitive?.content)

        assertTrue(parseManualTokenPayload("{bad json").isFailure)
        assertTrue(parseManualTokenPayload("   ").isFailure)
    }

    @Test
    fun `builds S3 OneDrive and WebDAV addition json securely`() {
        val s3 = buildS3AdditionJson(
            endpoint = "https://r2.example.com",
            bucket = "media",
            region = "auto",
            accessKeyId = "ak",
            secretAccessKey = "sk",
            sessionToken = "",
            customHost = "",
            listVersion = "v2",
            forcePathStyle = true
        ).getOrThrow()
        assertEquals("media", s3["bucket"]?.jsonPrimitive?.content)
        assertTrue(s3["force_path_style"]!!.jsonPrimitive.boolean)

        val od = buildOneDriveTokenAdditionJson(
            region = "china",
            clientId = "od-cid",
            clientSecret = "od-sec",
            refreshToken = "od-rt",
            redirectUri = "",
            isSharepoint = true,
            siteId = "site-1"
        ).getOrThrow()
        assertEquals("http://localhost", od["redirect_uri"]?.jsonPrimitive?.content)
        assertEquals("cn", od["region"]?.jsonPrimitive?.content)
        assertEquals("site-1", od["site_id"]?.jsonPrimitive?.content)

        val wd = buildWebDavAdditionJson(
            address = "https://nas.example.com/dav",
            username = "admin",
            password = "pw-value",
            vendor = "other",
            rootFolderPath = "media"
        ).getOrThrow()
        assertEquals("https://nas.example.com/dav", wd["address"]?.jsonPrimitive?.content)
        assertEquals("/media", wd["root_folder_path"]?.jsonPrimitive?.content)
        assertFalse(wd["tls_insecure_skip_verify"]!!.jsonPrimitive.boolean)

        assertTrue(
            buildWebDavAdditionJson(
                address = "https://user:pass@nas.example.com/dav",
                username = "admin",
                password = "pw-value"
            ).isFailure
        )
    }

    @Test
    fun `validates official auth urls and cloud app launch support`() {
        assertTrue(AndroidAuthBridge.isAllowedOfficialAuthUrl("https://accounts.google.com/o/oauth2/v2/auth"))
        assertTrue(AndroidAuthBridge.isAllowedOfficialAuthUrl("https://pan.baidu.com/oauth/2.0/authorize"))
        assertFalse(AndroidAuthBridge.isAllowedOfficialAuthUrl("http://pan.baidu.com/oauth"))
        assertFalse(AndroidAuthBridge.isAllowedOfficialAuthUrl("https://oplist.org/auth"))
        assertFalse(AndroidAuthBridge.isAllowedOfficialAuthUrl("https://api.oplist.org/token"))
        assertFalse(AndroidAuthBridge.isAllowedOfficialAuthUrl("https://extscreen.com/login"))
        assertFalse(AndroidAuthBridge.isAllowedOfficialAuthUrl("https://sub.extscreen.com/login"))

        assertTrue(AndroidAuthBridge.isAllowedLoopbackDeliverUrl("http://127.0.0.1:18080/__scan_ipc/scan-1"))
        assertFalse(AndroidAuthBridge.isAllowedLoopbackDeliverUrl("https://127.0.0.1:18080/__scan_ipc/scan-1"))
        assertFalse(AndroidAuthBridge.isAllowedLoopbackDeliverUrl("http://192.168.1.5:18080/__scan_ipc/scan-1"))

        assertTrue(supportsCloudAppLaunch("BaiduNetdisk"))
        assertTrue(supportsCloudAppLaunch("Quark"))
        assertFalse(supportsCloudAppLaunch("WebDav"))

        val baidu = DriveConnectProviderDto(driver = "BaiduNetdisk")
        val google = DriveConnectProviderDto(driver = "GoogleDrive")
        val onedrive = DriveConnectProviderDto(driver = "Onedrive")
        val ali = DriveConnectProviderDto(driver = "AliyundriveOpen")
        assertFalse(shouldShowOAuthConfigCard(baidu, "android_webview_login"))
        assertFalse(shouldShowOAuthConfigCard(baidu, "native_qr"))
        assertTrue(shouldShowOAuthConfigCard(baidu, "oauth_browser"))
        assertTrue(shouldShowOAuthConfigCard(google, "oauth_browser"))
        assertTrue(shouldShowOAuthConfigCard(onedrive, "oauth_browser"))
        assertTrue(shouldShowOAuthConfigCard(ali, "android_webview_login"))
    }
}
