package io.rockpan.app

import io.rockpan.app.data.api.RockPanApiClient
import io.rockpan.app.data.api.RockPanApiException
import io.rockpan.app.data.model.ArchiveExtractRequest
import io.rockpan.app.data.model.AutoRuleUpsertRequest
import io.rockpan.app.data.model.BackupIgnorePreviewRequest
import io.rockpan.app.data.model.BatchRenameRuleDto
import io.rockpan.app.data.model.CreateAccountRequest
import io.rockpan.app.data.model.CreatePairQrRequest
import io.rockpan.app.data.model.CreateTempShareMountRequest
import io.rockpan.app.data.model.DedupeCleanRequest
import io.rockpan.app.data.model.DedupeCleanTargetDto
import io.rockpan.app.data.model.DedupeScanRequest
import io.rockpan.app.data.model.DlnaCastRequest
import io.rockpan.app.data.model.DlnaControlRequest
import io.rockpan.app.data.model.DriveConnectStartRequest
import io.rockpan.app.data.model.DriveConnectVerifyRequest
import io.rockpan.app.data.model.EmptyDirScanRequest
import io.rockpan.app.data.model.FolderDiffRequest
import io.rockpan.app.data.model.GlobalProxyUpdateRequest
import io.rockpan.app.data.model.ImportPairQrRequest
import io.rockpan.app.data.model.MediaLibrarySourceCreateRequest
import io.rockpan.app.data.model.MediaPrefsDto
import io.rockpan.app.data.model.OAuthAppSaveRequest
import io.rockpan.app.data.model.PatchDriveSettingsRequest
import io.rockpan.app.data.model.ProxyTestRequest
import io.rockpan.app.data.model.QuickAccessOrderKeyDto
import io.rockpan.app.data.model.QuickAccessUpsertRequestDto
import io.rockpan.app.data.model.SaveBackupJobRequest
import io.rockpan.app.data.model.SaveDriveTextRequest
import io.rockpan.app.data.model.SaveMobilePhotoBackupRequest
import io.rockpan.app.data.model.ShareDirectLinkRequest
import io.rockpan.app.data.model.ShareParseRequest
import io.rockpan.app.data.model.ShareSaveRequest
import io.rockpan.app.data.model.SyncMountCreateSessionRequest
import io.rockpan.app.data.model.SyncMountPushProbeRequest
import io.rockpan.app.data.model.SyncMountPushRequest
import io.rockpan.app.data.model.SyncMountReceiveCreateRequest
import io.rockpan.app.data.model.SyncPairUpsertRequest
import io.rockpan.app.data.model.TrashPurgeRequest
import io.rockpan.app.data.model.TrashRestoreRequest
import io.rockpan.app.data.model.UnionMemberDto
import io.rockpan.app.data.model.UnionPoolUpsertRequest
import io.rockpan.app.data.model.VaultMasterPasswordRequest
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.put
import java.io.File
import kotlinx.coroutines.CoroutineStart
import kotlinx.coroutines.async
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.withTimeout
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.RequestBody.Companion.toRequestBody
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Test
import java.io.ByteArrayOutputStream
import java.io.InputStream
import java.net.InetAddress
import java.net.ServerSocket
import java.net.Socket
import java.util.concurrent.Executors
import java.util.concurrent.atomic.AtomicBoolean

class RockPanApiClientTest {

    private lateinit var serverSocket: ServerSocket
    private lateinit var baseUrl: String
    private val running = AtomicBoolean(true)
    private val pool = Executors.newCachedThreadPool()
    private val testToken = "loopback-unit-test-token"

    @Before
    fun setUp() {
        serverSocket = ServerSocket(0, 16, InetAddress.getByName("127.0.0.1"))
        baseUrl = "http://127.0.0.1:${serverSocket.localPort}"
        pool.execute {
            while (running.get()) {
                val client = runCatching { serverSocket.accept() }.getOrNull() ?: break
                pool.execute { handleConnection(client) }
            }
        }
    }

    @After
    fun tearDown() {
        running.set(false)
        runCatching { serverSocket.close() }
        pool.shutdownNow()
    }

    private fun readAsciiLine(input: InputStream): String? {
        val out = ByteArrayOutputStream()
        while (true) {
            val b = input.read()
            if (b == -1) {
                return if (out.size() == 0) null else out.toString(Charsets.ISO_8859_1.name())
            }
            if (b == '\n'.code) {
                return out.toString(Charsets.ISO_8859_1.name()).trimEnd('\r')
            }
            out.write(b)
        }
    }

    private fun handleConnection(socket: Socket) {
        socket.use { s ->
            val input = s.getInputStream()
            val requestLine = readAsciiLine(input) ?: return
            val parts = requestLine.split(" ")
            val method = parts.getOrNull(0).orEmpty()
            val rawTarget = parts.getOrNull(1).orEmpty()
            val path = rawTarget.substringBefore('?')
            val headers = mutableMapOf<String, String>()
            while (true) {
                val line = readAsciiLine(input) ?: break
                if (line.isEmpty()) break
                val idx = line.indexOf(':')
                if (idx > 0) {
                    headers[line.substring(0, idx).trim().lowercase()] = line.substring(idx + 1).trim()
                }
            }
            val contentLen = headers["content-length"]?.toIntOrNull() ?: 0
            val reqBodyBytes = if (contentLen > 0) {
                val buf = ByteArray(contentLen)
                var readTotal = 0
                while (readTotal < contentLen) {
                    val n = input.read(buf, readTotal, contentLen - readTotal)
                    if (n < 0) break
                    readTotal += n
                }
                buf.copyOf(readTotal)
            } else {
                ByteArray(0)
            }
            val auth = headers["authorization"]
            val clientHdr = headers["x-rockpan-client"]
            val (status, statusText, body) = when (path) {
                "/api/vault/status" -> {
                    if (auth == "Bearer $testToken" && clientHdr == "android-native") {
                        Triple(
                            200,
                            "OK",
                            """{"initialized":true,"has_master_password":false,"unlocked":true,"locked":false,"app_version":"v2.21.0"}"""
                        )
                    } else {
                        Triple(401, "Unauthorized", """{"error":"unauthorized"}""")
                    }
                }

                "/api/drives" -> Triple(
                    200,
                    "OK",
                    """{"drives":[{"id":"d1","name":"测试盘","driver":"Quark","driver_title":"夸克网盘","mounted":true,"quota":{"total":1073741824,"used":1048576}}]}"""
                )

                "/api/drives/d1/mount" -> Triple(
                    200,
                    "OK",
                    """{"ok":true,"id":"d1","mounted":false,"letter":""}"""
                )

                "/api/xfer/tasks" -> Triple(
                    200,
                    "OK",
                    """{"tasks":[{"id":"t1","status":"running","direction":"download","total_bytes":1000,"done_bytes":500}],"summary":{"total_download_bps":4096,"total_upload_bps":0,"active_downloads":1,"active_uploads":0},"speed_tier":"turbo","active_chunk_workers":4}"""
                )

                "/api/offline-cache" -> Triple(
                    200,
                    "OK",
                    """{"cap_bytes":536870912,"used_bytes":1024,"items":[{"id":"o1","account_id":"d1","vfs_path":"/a.pdf","size_bytes":1024,"status":"ready","pinned":true,"updated_at":1700000000}]}"""
                )

                "/api/probes/summary" -> Triple(
                    200,
                    "OK",
                    """{"total_accounts":1,"alert_count":1,"degraded_count":0,"need_relogin_count":1,"alerts":[{"account_id":"d1","driver":"Quark","label":"测试盘","alert_active":true,"last_ok":false,"last_err_code":"need_relogin","advice":{"title":"请重新登录","action":"relogin"}}]}"""
                )

                "/api/quick-access" -> Triple(
                    200,
                    "OK",
                    """{"favorites":[{"drive_id":"d1","path":"/docs","name":"docs","is_dir":true,"category":"folder","timestamp":1700000000}],"recents":[{"drive_id":"d1","path":"/movie.mkv","name":"movie.mkv","is_dir":false,"category":"video","size":2048,"timestamp":1700000100}]}"""
                )

                "/api/mounts" -> Triple(
                    200,
                    "OK",
                    """{"mounts":[{"id":"m1","account_id":"d1","account_label":"测试盘","driver":"Quark","vfs_path":"/quark","read_only":false,"crypt_enabled":false}]}"""
                )

                "/api/drives/d1/files" -> Triple(
                    200,
                    "OK",
                    """{"drive_id":"d1","path":"/","parent_path":"","sort_by":"name","order":"asc","mounted":true,"read_only":false,"allow_delete":true,"crypt_enabled":false,"breadcrumbs":[{"label":"根目录","path":"/"}],"entries":[{"name":"photo.jpg","path":"/photo.jpg","size":4096,"mod_time":1700000200,"is_dir":false,"category":"image","in_crypt_scope":false}]}"""
                )

                "/api/drives/d1/mkdir",
                "/api/drives/d1/create-file",
                "/api/drives/d1/upload",
                "/api/vfs/rename",
                "/api/vfs/move",
                "/api/vfs/copy",
                "/api/vfs/delete",
                "/api/quick-access/favorites",
                "/api/quick-access/recents" -> Triple(
                    200,
                    "OK",
                    """{"ok":true}"""
                )

                "/api/drives/d1/stream-url" -> Triple(
                    200,
                    "OK",
                    """{"ok":true,"stream_url":"http://127.0.0.1:9999/stream","mime_type":"video/mp4","file_name":"demo.mp4","size":1024,"media_kind":"video","inline_supported":true}"""
                )

                "/api/drives/d1/subtitles" -> Triple(
                    200,
                    "OK",
                    """{"ok":true,"tracks":[{"name":"demo.zh.srt","path":"/demo.zh.srt","ext":".srt","label":"简体中文 (.srt)","lang":"zh"}]}"""
                )

                "/api/media/progress" -> Triple(
                    200,
                    "OK",
                    """{"ok":true,"drive_id":"d1","path":"/demo.mp4","position_sec":42.5,"duration_sec":120.0,"updated_at":1700000300}"""
                )

                "/api/media/prefs" -> if (method == "GET" || method == "PUT") {
                    Triple(
                        200,
                        "OK",
                        """{"playback_rate":1.5,"auto_play_next":true,"subtitle_lang":"zh","volume":0.9}"""
                    )
                } else {
                    Triple(405, "Method Not Allowed", """{"error":"method not allowed"}""")
                }

                "/api/media/meta" -> Triple(
                    200,
                    "OK",
                    """{"ok":true,"items":[{"drive_id":"d1","path":"/shows/demo.mp4","position_sec":120.0,"duration_sec":600.0,"completed":false,"poster_path":"/shows/demo.jpg","updated_at":1700000300}]}"""
                )

                "/api/quick-access/favorites/order" -> if (method == "PUT") {
                    Triple(
                        200,
                        "OK",
                        """{"favorites":[{"drive_id":"d1","path":"/shows","name":"剧集","is_dir":true}],"recents":[]}"""
                    )
                } else {
                    Triple(405, "Method Not Allowed", """{"error":"method not allowed"}""")
                }

                "/api/drives/d1/preview" -> Triple(
                    200,
                    "OK",
                    """# Hello RockPan"""
                )

                "/api/drives/d1/save-text" -> Triple(
                    200,
                    "OK",
                    """{"ok":true,"path":"/notes.md","size":15,"mod_time":1700000999}"""
                )

                "/api/search" -> Triple(
                    200,
                    "OK",
                    """{"query":"demo","scope":"all","hits":[{"drive_id":"d1","drive":"测试盘","name":"demo.mp4","path":"/videos/demo.mp4","size":1024,"mod_time":1700000200,"is_dir":false,"category":"video","source":"index"}],"sources":[{"drive_id":"d1","drive":"测试盘","source":"index","degraded":false,"skipped":false}]}"""
                )

                "/api/drives/connect/catalog" -> Triple(
                    200,
                    "OK",
                    """{"client_platform":"android","primary":[{"driver":"BaiduNetdisk","name":"百度网盘","tier":"primary","primary_method":"android_webview_login","primary_label":"应用内网页登录","fallback_methods":[]}],"extended":[{"driver":"S3","name":"S3 对象存储","tier":"extended","primary_method":"s3_config","primary_label":"密钥配置接入","fallback_methods":[]}],"free_letters":["Z:"],"developer_mode":false}"""
                )

                "/api/drives/connect/start" -> Triple(
                    200,
                    "OK",
                    """{"connect_id":"scan-1","kind":"scan","session_id":"scan-1","driver":"BaiduNetdisk","method":"android_webview_login","state":"waiting","message":"等待完成登录","auth_url":"https://pan.baidu.com/login","deliver_url":"http://127.0.0.1:18080/__scan_ipc/scan-1","ipc_key":"k-123","capture_origins":["https://pan.baidu.com"]}"""
                )

                "/api/drives/connect/scan-1/status" -> Triple(
                    200,
                    "OK",
                    """{"connect_id":"scan-1","driver":"BaiduNetdisk","state":"confirmed","account_id":"acc-1","mounted_letter":""}"""
                )

                "/api/drives/connect/sms-1/verify" -> Triple(
                    200,
                    "OK",
                    """{"connect_id":"sms-1","driver":"WoPan","state":"confirmed","account_id":"acc-wo","message":"已绑定"}"""
                )

                "/api/drives/connect/validate-dir" -> Triple(
                    200,
                    "OK",
                    """{"valid":true,"normalized_path":"/media","exists":true,"is_dir":true,"message":"目录校验通过"}"""
                )

                "/api/settings/oauth-apps" -> if (method == "GET") {
                    Triple(
                        200,
                        "OK",
                        """{"apps":[{"driver":"GoogleDrive","driver_title":"谷歌云盘","configured":true,"built_in":false,"client_id_mask":"123***app"}]}"""
                    )
                } else {
                    Triple(
                        200,
                        "OK",
                        """{"ok":true,"app":{"driver":"GoogleDrive","driver_title":"谷歌云盘","configured":true,"built_in":false,"client_id_mask":"123***app"}}"""
                    )
                }

                "/api/settings/oauth-apps/GoogleDrive" -> Triple(
                    200,
                    "OK",
                    """{"ok":true,"app":{"driver":"GoogleDrive","driver_title":"谷歌云盘","configured":false,"built_in":false}}"""
                )

                "/api/proxy/detect" -> Triple(
                    200,
                    "OK",
                    """{"found":true,"recommended":"http://127.0.0.1:7890","latency_ms":12,"elapsed_ms":30}"""
                )

                "/api/accounts" -> Triple(
                    200,
                    "OK",
                    """{"id":"acc-wd-1","mounted_letter":""}"""
                )

                "/api/xfer/tasks/t1/pause",
                "/api/xfer/tasks/t1/resume",
                "/api/xfer/tasks/t1/limit",
                "/api/xfer/tasks/t1",
                "/api/xfer/clear-done" -> Triple(
                    200,
                    "OK",
                    """{"ok":true}"""
                )

                "/api/xfer/speed-tier" -> Triple(
                    200,
                    "OK",
                    """{"tier":"turbo","multiplier":2.0,"active_chunk_workers":8}"""
                )

                "/api/xfer/limits" -> Triple(
                    200,
                    "OK",
                    """{"global_upload_bps":1048576,"global_download_bps":5242880,"task_limits":{"t1":2097152}}"""
                )

                "/api/xfer/network-policy" -> Triple(
                    200,
                    "OK",
                    """{"wifi_only":true,"network_type":"cellular","metered":true,"paused_by_network":true,"blocked":true}"""
                )

                "/api/mobile/photo-backup" -> if (method == "GET" || method == "PUT") {
                    Triple(
                        200,
                        "OK",
                        """{"config":{"id":"pb-1","account_id":"d1","target_dir":"/photos","source_dirs":["/storage/emulated/0/DCIM/Camera"],"wifi_only":true,"charging_only":false,"battery_min_pct":20,"interval_min":30,"enabled":true,"last_scan_at":1700000500,"uploaded_count":12,"skipped_count":88,"last_err":"","updated_at":1700000500}}"""
                    )
                } else {
                    Triple(405, "Method Not Allowed", """{"error":"method not allowed"}""")
                }

                "/api/mobile/photo-backup/run" -> Triple(
                    200,
                    "OK",
                    """{"uploaded":3,"skipped":45,"err":"","blocked_reason":""}"""
                )

                "/api/vault/master-password" -> Triple(
                    200,
                    "OK",
                    """{"initialized":true,"has_master_password":true,"unlocked":true,"locked":false,"app_version":"v2.21.0"}"""
                )

                "/api/share/settings" -> if (method == "GET") {
                    Triple(
                        200,
                        "OK",
                        """{"direct_link_opt_in":false,"temp_mounts":[{"id":"sh-1","account_id":"q1","provider":"Quark","share_id":"abc","title":"资料包","vfs_path":"/share-abc","created_at":1700000000,"expires_at":1700604800,"active":true}]}"""
                    )
                } else {
                    Triple(200, "OK", """{"direct_link_opt_in":true}""")
                }

                "/api/share/parse" -> Triple(
                    200,
                    "OK",
                    """{"detected":{"provider":"Quark","display_name":"夸克网盘","share_id":"abc","supports_parse":true,"supports_direct_link":true,"supports_temp_mount":true,"supports_save_to_cloud":true},"supported":true,"session_id":"shs-1","title":"演示分享","entries":[{"fid":"f1","name":"video.mp4","size":2048,"is_dir":false,"mod_time":"2026-12-25T10:00:00Z"}]}"""
                )

                "/api/share/save" -> Triple(200, "OK", """{"ok":true,"task_id":"st-1"}""")

                "/api/share/direct-link" -> Triple(
                    200,
                    "OK",
                    """{"export":{"url":"https://dl.example.com/video.mp4","file_name":"video.mp4","curl_command":"curl ..."}}"""
                )

                "/api/share/temp-mounts" -> Triple(
                    200,
                    "OK",
                    """{"id":"sh-2","account_id":"q1","provider":"Quark","share_id":"abc","title":"演示分享","vfs_path":"/share-abc-2","created_at":1700000000,"expires_at":1700604800}"""
                )

                "/api/share/temp-mounts/sh-1" -> Triple(200, "OK", """{"ok":true}""")

                "/api/offline-cache/pin" -> Triple(
                    200,
                    "OK",
                    """{"item":{"id":"oc-1","account_id":"d1","vfs_path":"/docs/a.pdf","size_bytes":1024,"status":"pending","pinned":true}}"""
                )

                "/api/offline-cache/sync" -> Triple(
                    200,
                    "OK",
                    """{"synced":1,"evicted":0,"used_bytes":1024}"""
                )

                "/api/offline-cache/oc-1" -> Triple(200, "OK", """{"ok":true,"used_bytes":0}""")

                "/api/mobile/rom-guides" -> Triple(
                    200,
                    "OK",
                    """{"matched":{"vendor_key":"xiaomi","display_name":"小米 / Redmi","summary":"无限制","steps":["step 1"]},"guides":[{"vendor_key":"xiaomi","display_name":"小米 / Redmi","summary":"无限制","steps":["step 1"]}]}"""
                )

                "/api/migration/export" -> Triple(
                    200,
                    "OK",
                    "RPBAK001_BINARY_STUB"
                )

                "/api/migration/import" -> Triple(
                    200,
                    "OK",
                    """{"conflict_policy":"skip","accounts_restored":3,"accounts_skipped":1,"mounts_restored":2,"backups_restored":1,"union_pools_restored":2,"auto_rules_restored":3,"trash_items_restored":4,"sync_pairs_restored":5,"mobile_photo_backup_restored":true,"prefs_restored":6,"vault_domains_sealed":["account","crypt"]}"""
                )

                "/api/settings/update" -> Triple(
                    200,
                    "OK",
                    """{"current_version":"v2.21.0","effective_url":"https://api.github.com/repos/lcq3327/rockpan/releases/latest","last_status":"update_available","last_latest_version":"v2.22.0"}"""
                )

                "/api/settings/update/check" -> Triple(
                    200,
                    "OK",
                    """{"status":"update_available","current_version":"v2.21.0","latest_version":"v2.22.0","has_update":true,"release_url":"https://github.com/lcq3327/rockpan/releases/tag/v2.22.0","android_tv_arm64_url":"https://dl.example.com/tv-arm64.apk","android_tv_armeabi_url":"https://dl.example.com/tv-armeabi.apk"}"""
                )

                "/api/drives/d1/album-timeline" -> Triple(
                    200,
                    "OK",
                    """{"groups":[{"date_key":"2026-12-28","label":"2026年12月28日","items":[{"path":"/p.jpg","name":"p.jpg","size":1024,"mtime":1700000000,"taken_at":1700000100}]}],"encrypted_isolated":true}"""
                )

                "/api/drives/d1/exif" -> Triple(
                    200,
                    "OK",
                    """{"exif":{"make":"Sony","model":"A7M4","date_time_original":"2026:12:28 10:00:00","focal_length":"35mm","f_number":"f/1.4","iso":200,"orientation":1},"supported":true}"""
                )

                "/api/dlna/devices" -> Triple(
                    200,
                    "OK",
                    """{"devices":[{"udn":"uuid:tv1","friendly_name":"客厅电视","control_url":"http://192.168.1.20:8200/ctl","host_ip":"192.168.1.20"}]}"""
                )

                "/api/dlna/cast" -> Triple(
                    200,
                    "OK",
                    """{"ok":true,"stream_url":"http://192.168.1.10:9000/s/1","subtitle_url":"http://192.168.1.10:9000/sub/1"}"""
                )

                "/api/dlna/control" -> {
                    val reqJson = String(reqBodyBytes, Charsets.UTF_8)
                    val ok = if (reqJson.contains("\"action\":\"position\"")) {
                        """{"ok":true,"duration_sec":600,"position_sec":125}"""
                    } else {
                        """{"ok":true}"""
                    }
                    Triple(200, "OK", ok)
                }

                "/api/trash" -> Triple(
                    200,
                    "OK",
                    """{"items":[{"id":"tr-1","account_id":"d1","track":"vfs_soft","is_encrypted":false,"display_name":"old.txt","orig_vfs_path":"/d1/old.txt","trash_vfs_path":"/d1/.rockpan_trash/old.txt","size_bytes":256,"is_dir":false,"deleted_at":1700000000,"expires_at":1800000000}],"allow_delete":true}"""
                )

                "/api/trash/restore" -> Triple(
                    200,
                    "OK",
                    """{"ok":true,"restored":1,"restored_paths":["/d1/old.txt"]}"""
                )

                "/api/trash/purge" -> Triple(
                    200,
                    "OK",
                    """{"ok":true,"purged":1}"""
                )

                "/api/vfs/settings" -> Triple(
                    200,
                    "OK",
                    """{"allow_delete":${if (method == "POST") String(reqBodyBytes, Charsets.UTF_8).contains("true") else true}}"""
                )

                "/api/drives/d1/archive/ls" -> Triple(
                    200,
                    "OK",
                    """{"ok":true,"drive_id":"d1","archive_path":"/demo.zip","format":"zip","truncated":false,"entries":[{"name":"readme.md","path":"readme.md","size":12,"compressed_size":10,"is_dir":false,"mod_time":1700000000}],"bytes_read":512,"range_calls":2}"""
                )

                "/api/drives/d1/archive/preview" -> Triple(200, "OK", "hello archive")

                "/api/drives/d1/archive/extract" -> Triple(
                    200,
                    "OK",
                    """{"ok":true,"batch_id":"arx-1","extracted":1,"skipped":0,"target_dir":"/out"}"""
                )

                "/api/mobile/lan-candidates" -> Triple(
                    200,
                    "OK",
                    """{"gateway_addr":"192.168.1.5:8730","candidates":["http://192.168.1.5:8730/"],"lan_notice":"LAN notice","lan_enabled":true,"lan_base_url":"http://192.168.1.5:8730","source_code_path":"/SOURCE-CODE.txt"}"""
                )

                "/api/mobile/pair/create" -> Triple(
                    200,
                    "OK",
                    """{"pair_uri":"rockpan://pair?v=1&dav_url=http%3A%2F%2F192.168.1.5%3A8730%2F","qr_data_url":"data:image/png;base64,AA==","dav_url":"http://192.168.1.5:8730/","label":"Phone","expires_at":1900000000,"lan_notice":"LAN","lan_enabled":true,"read_only":true}"""
                )

                "/api/mobile/pair/import" -> Triple(
                    200,
                    "OK",
                    """{"peer":{"id":"peer-1","label":"PC","dav_url":"http://192.168.1.8:8730/","user":"rockpan","vfs_path":"/peer-1","read_only":true,"mounted":true,"paired_at":1700000000}}"""
                )

                "/api/mobile/pair/peers" -> Triple(
                    200,
                    "OK",
                    """{"peers":[{"id":"peer-1","label":"PC","dav_url":"http://192.168.1.8:8730/","user":"rockpan","vfs_path":"/peer-1","read_only":true,"mounted":true,"paired_at":1700000000}]}"""
                )

                "/api/mobile/pair/peers/peer-1" -> Triple(200, "OK", """{"ok":true}""")

                "/api/settings/proxy" -> Triple(
                    200,
                    "OK",
                    """{"enabled":true,"type":"socks5","host":"127.0.0.1","port":7890,"username":"u","has_auth_pass":true,"proxied_drive_ids":["d1"],"effective_url":"socks5://u:***@127.0.0.1:7890","drives":[{"drive_id":"d1","name":"Drive 1","driver":"GoogleDrive","driver_title":"Google Drive","proxy_mode":"global","effective_proxy":"socks5://u:***@127.0.0.1:7890","use_proxy":true}]}"""
                )

                "/api/settings/proxy/test" -> Triple(
                    200,
                    "OK",
                    """{"reachable":true,"latency_ms":42,"status_code":204,"target_url":"https://www.googleapis.com/generate_204","message":"ok"}"""
                )

                "/api/drives/d1/settings" -> {
                    val reqJson = String(reqBodyBytes, Charsets.UTF_8)
                    val ok = method == "PATCH" && !reqJson.contains("null")
                    if (!ok) {
                        Triple(400, "Bad Request", """{"error":"unexpected null or method"}""")
                    } else {
                        Triple(
                            200,
                            "OK",
                            """{"ok":true,"drive":{"id":"d1","name":"Renamed","driver":"BaiduNetdisk","driver_title":"百度网盘","profile":"obsidian","link_mode":"proxy","proxy_mode":"global","auto_mount":true,"read_only":true}}"""
                        )
                    }
                }

                "/api/op-logs" -> Triple(
                    200,
                    "OK",
                    """{"items":[{"id":11,"batch_id":"b1","op_type":"copy","src_path":"/a","dst_path":"/b","status":"failed","err_msg":"timeout","ts":1700000000}],"total":1}"""
                )

                "/api/op-logs/11/retry" -> Triple(
                    200,
                    "OK",
                    """{"ok":true,"item":{"id":11,"batch_id":"b1","op_type":"copy","src_path":"/a","dst_path":"/b","status":"ok","err_msg":"","ts":1700000010}}"""
                )

                "/api/vfs/diff" -> {
                    val reqJson = String(reqBodyBytes, Charsets.UTF_8)
                    val ok = !reqJson.contains("null")
                    if (!ok) Triple(400, "Bad Request", """{"error":"unexpected null"}""")
                    else if (reqJson.contains("sync_direction")) Triple(
                        200,
                        "OK",
                        """{"ok":true,"queued":1,"items":[{"rel_path":"a.txt","is_dir":false,"category":"only_left","left_size":10,"right_size":0,"left_mtime":100,"right_mtime":0}],"truncated":false}"""
                    ) else Triple(
                        200,
                        "OK",
                        """{"items":[{"rel_path":"a.txt","is_dir":false,"category":"only_left","left_size":10,"right_size":0,"left_mtime":100,"right_mtime":0}],"truncated":false}"""
                    )
                }

                "/api/sync-pairs" -> {
                    val reqJson = String(reqBodyBytes, Charsets.UTF_8)
                    if (method == "POST") {
                        if (reqJson.contains("null")) Triple(400, "Bad Request", """{"error":"unexpected null"}""")
                        else Triple(201, "Created", """{"pair":{"id":"sp-1","name":"Docs","local_dir":"/storage/emulated/0/Docs","account_id":"d1","remote_dir":"/d1/Docs","conflict_policy":"keep_both","delete_policy":"trash_only","schedule_cron":"*/15 * * * *","wifi_only":true,"enabled":true}}""")
                    } else {
                        Triple(200, "OK", """{"pairs":[{"id":"sp-1","name":"Docs","local_dir":"/storage/emulated/0/Docs","account_id":"d1","remote_dir":"/d1/Docs","conflict_policy":"keep_both","delete_policy":"trash_only","schedule_cron":"*/15 * * * *","wifi_only":true,"enabled":true}]}""")
                    }
                }

                "/api/sync-pairs/sp-1" -> {
                    if (method == "DELETE") Triple(200, "OK", """{"ok":true}""")
                    else Triple(200, "OK", """{"pair":{"id":"sp-1","name":"Docs","local_dir":"/storage/emulated/0/Docs","account_id":"d1","remote_dir":"/d1/Docs","enabled":false}}""")
                }

                "/api/sync-pairs/sp-1/dry-run" -> Triple(
                    200,
                    "OK",
                    """{"pair_id":"sp-1","dry_run":true,"pushed":1,"pulled":0,"trashed":0,"deleted":0,"conflicts":0,"skipped":0,"actions":[{"rel_path":"a.txt","is_dir":false,"action":"push","local_size":10}]}"""
                )

                "/api/sync-pairs/sp-1/run" -> Triple(
                    200,
                    "OK",
                    """{"pair_id":"sp-1","dry_run":false,"pushed":1,"pulled":0,"trashed":0,"deleted":0,"conflicts":0,"skipped":0,"summary":"ok","actions":[]}"""
                )

                "/api/sync-pairs/sp-1/conflicts" -> Triple(
                    200,
                    "OK",
                    """{"conflicts":[{"id":"c-1","pair_id":"sp-1","rel_path":"a.txt","conflict_path":"a.conflict.txt","side":"both","reason":"both modified","resolved":false,"created_at":1700000000}]}"""
                )

                "/api/sync-pairs/sp-1/conflicts/c-1/resolve" -> Triple(
                    200,
                    "OK",
                    """{"conflict":{"id":"c-1","pair_id":"sp-1","rel_path":"a.txt","side":"both","resolved":true}}"""
                )

                "/api/backups" -> {
                    if (method == "POST") Triple(200, "OK", """{"id":"bk-1","summary":{"job_id":"bk-1","scanned_files":3,"enqueued_count":1,"skipped_count":2,"ignored_count":1,"hash_skipped_count":1,"deleted_count":0,"failed_count":0}}""")
                    else Triple(200, "OK", """{"jobs":[{"id":"bk-1","account_id":"d1","label":"Backup","local_dir":"/storage/emulated/0/Docs","remote_vfs_dir":"/d1/Backup","source_kind":"local","enabled":true,"delete_policy":"keep","verify_hash":true,"wifi_only":true}]}""")
                }

                "/api/backups/bk-1" -> Triple(200, "OK", """{"ok":true}""")

                "/api/backups/bk-1/run" -> Triple(
                    200,
                    "OK",
                    """{"job_id":"bk-1","scanned_files":3,"enqueued_count":1,"skipped_count":2,"ignored_count":0,"hash_skipped_count":1,"deleted_count":0,"failed_count":0,"message":"done"}"""
                )

                "/api/backups/bk-1/state" -> Triple(
                    200,
                    "OK",
                    """{"job_id":"bk-1","total":3,"synced_count":2,"failed_count":1,"states":[{"job_id":"bk-1","rel_path":"a.txt","size":10,"fail_count":0}]}"""
                )

                "/api/backups/bk-1/failures" -> Triple(
                    200,
                    "OK",
                    """{"job_id":"bk-1","count":1,"failures":[{"rel_path":"bad.bin","fail_count":3,"last_err":"timeout","synced_at":1700000000}]}"""
                )

                "/api/backups/preview-ignore" -> Triple(
                    200,
                    "OK",
                    """{"included_count":5,"ignored_count":2,"ignored_sample":[".git/config","temp.tmp"]}"""
                )

                "/api/dedupe/scans" -> {
                    val reqJson = String(reqBodyBytes, Charsets.UTF_8)
                    if (!reqJson.contains("\"min_size_bytes\":0") || reqJson.contains("null")) {
                        Triple(400, "Bad Request", """{"error":"bad dedupe scan req"}""")
                    } else {
                        Triple(200, "OK", """{"id":"dd-1","status":"running","total_drives":1,"scanned_drives":0,"groups":[]}""")
                    }
                }

                "/api/dedupe/scans/latest",
                "/api/dedupe/scans/dd-1" -> Triple(
                    200,
                    "OK",
                    """{"id":"dd-1","status":"completed","match_mode":"smart","total_drives":1,"scanned_drives":1,"group_count":1,"exact_group_count":1,"duplicate_file_count":1,"reclaimable_bytes":1024,"groups":[{"id":"g1","match_type":"hash","confidence":"exact","name":"dup.bin","size":1024,"reclaimable_bytes":1024,"files":[{"drive_id":"d1","path":"/a.bin","name":"a.bin","size":1024,"mod_time":200,"can_delete":true},{"drive_id":"d1","path":"/b.bin","name":"b.bin","size":1024,"mod_time":100,"can_delete":true}]}]}"""
                )

                "/api/dedupe/scans/dd-1/cancel" -> Triple(
                    200,
                    "OK",
                    """{"id":"dd-1","status":"cancelled","groups":[]}"""
                )

                "/api/dedupe/clean" -> {
                    val reqJson = String(reqBodyBytes, Charsets.UTF_8)
                    if (!reqJson.contains("\"confirm_count\":1") || !reqJson.contains("\"confirm_text\":\"DELETE\"") || reqJson.contains("null")) {
                        Triple(400, "Bad Request", """{"error":"bad dedupe clean req"}""")
                    } else {
                        Triple(200, "OK", """{"ok":true,"batch_id":"dedupe-1","deleted_count":1,"failed_count":0,"freed_bytes":1024,"deleted":[{"drive_id":"d1","path":"/b.bin","size":1024,"ok":true}],"failed":[],"scan":{"id":"dd-1","status":"completed","groups":[]}}""")
                    }
                }

                "/api/storage/empty-dirs/scans" -> Triple(
                    200,
                    "OK",
                    """{"id":"ed-1","status":"running","items":[]}"""
                )

                "/api/storage/empty-dirs/scans/latest",
                "/api/storage/empty-dirs/scans/ed-1" -> Triple(
                    200,
                    "OK",
                    """{"id":"ed-1","status":"completed","empty_count":1,"leaf_empty_count":1,"items":[{"account_id":"d1","drive_id":"d1","drive_name":"Drive 1","vfs_path":"/d1/empty","path":"/empty","name":"empty","depth":1,"kind":"leaf_empty","can_delete":true}]}"""
                )

                "/api/storage/empty-dirs/scans/ed-1/cancel" -> Triple(
                    200,
                    "OK",
                    """{"id":"ed-1","status":"cancelled","items":[]}"""
                )

                "/api/storage/clean-empty-dirs" -> Triple(
                    200,
                    "OK",
                    """{"ok":true,"batch_id":"empty-1","deleted":1,"skipped":0}"""
                )

                "/api/drives/d1/batch-rename/preview" -> Triple(
                    200,
                    "OK",
                    """{"items":[{"src_path":"/a.txt","dst_path":"/pre_a.txt","src_name":"a.txt","dst_name":"pre_a.txt","status":"ok"}],"has_conflict":false}"""
                )

                "/api/drives/d1/batch-rename/execute" -> Triple(
                    200,
                    "OK",
                    """{"ok":true,"batch_id":"bren-1","renamed_count":1}"""
                )

                "/api/drives/d1/batch-rename/rollback" -> Triple(
                    200,
                    "OK",
                    """{"ok":true,"restored_count":1}"""
                )

                "/api/auto-rules" -> if (method == "POST") {
                    Triple(201, "Created", """{"ok":true,"rule":{"id":"ar-1","name":"Rule 1","source_kind":"local","source_dir":"/sdcard/DL","target_account_id":"d1","target_dir":"/d1/Inbox","action":"copy_to","match_exts":[".pdf"],"enabled":true}}""")
                } else {
                    Triple(200, "OK", """{"rules":[{"id":"ar-1","name":"Rule 1","source_kind":"local","source_dir":"/sdcard/DL","target_account_id":"d1","target_dir":"/d1/Inbox","action":"copy_to","match_exts":[".pdf"],"enabled":true}]}""")
                }

                "/api/auto-rules/ar-1" -> when (method) {
                    "DELETE" -> Triple(200, "OK", """{"ok":true,"id":"ar-1"}""")
                    else -> {
                        val reqJson = String(reqBodyBytes, Charsets.UTF_8)
                        val enabled = !reqJson.contains("\"enabled\":false")
                        Triple(200, "OK", """{"ok":true,"rule":{"id":"ar-1","name":"Rule 1","source_kind":"local","source_dir":"/sdcard/DL","target_account_id":"d1","target_dir":"/d1/Inbox","action":"copy_to","enabled":$enabled}}""")
                    }
                }

                "/api/auto-rules/ar-1/dry-run" -> Triple(
                    200,
                    "OK",
                    """{"rule_id":"ar-1","dry_run":true,"status":"ok","matched_count":2,"queued_count":0,"skipped_count":0,"summary_msg":"dry run ok","items":[]}"""
                )

                "/api/auto-rules/ar-1/run" -> Triple(
                    200,
                    "OK",
                    """{"rule_id":"ar-1","dry_run":false,"status":"ok","matched_count":2,"queued_count":2,"skipped_count":0,"summary_msg":"run ok","items":[]}"""
                )

                "/api/unions" -> if (method == "POST") {
                    Triple(200, "OK", """{"id":"un-1","name":"Pool 1","members":[{"account_id":"d1","root_path":"/","priority":0,"read_only":false}],"write_policy":"most_free","read_policy":"all_merge","enabled":true}""")
                } else {
                    Triple(200, "OK", """{"pools":[{"id":"un-1","name":"Pool 1","members":[{"account_id":"d1","root_path":"/","priority":0,"read_only":false}],"write_policy":"most_free","read_policy":"all_merge","enabled":true}]}""")
                }

                "/api/unions/un-1" -> when (method) {
                    "DELETE" -> Triple(200, "OK", """{"ok":true,"id":"un-1"}""")
                    else -> {
                        val reqJson = String(reqBodyBytes, Charsets.UTF_8)
                        val enabled = !reqJson.contains("\"enabled\":false")
                        Triple(200, "OK", """{"id":"un-1","name":"Pool 1","members":[{"account_id":"d1","root_path":"/","priority":0,"read_only":false}],"write_policy":"round_robin","read_policy":"all_merge","enabled":$enabled}""")
                    }
                }

                "/api/locked" -> Triple(
                    423,
                    "Locked",
                    """{"error":"保险箱已锁定","code":"vault_locked","locked":true}"""
                )

                else -> Triple(404, "Not Found", """{"error":"not found"}""")
            }
            val bodyBytes = body.toByteArray(Charsets.UTF_8)
            val responseHeader = buildString {
                append("HTTP/1.1 ").append(status).append(' ').append(statusText).append("\r\n")
                append("Content-Type: application/json; charset=utf-8\r\n")
                append("Content-Length: ").append(bodyBytes.size).append("\r\n")
                append("Connection: close\r\n\r\n")
            }.toByteArray(Charsets.UTF_8)
            s.getOutputStream().write(responseHeader)
            s.getOutputStream().write(bodyBytes)
            s.getOutputStream().flush()
        }
    }

    @Test
    fun `attaches bearer token and android-native header`() = runBlocking {
        val cli = RockPanApiClient(baseUrl = baseUrl, apiToken = testToken)
        val status = cli.getVaultStatus()
        assertTrue(status.unlocked)
        assertEquals("v2.21.0", status.appVersion)
    }

    @Test
    fun `decodes drives response cleanly`() = runBlocking {
        val cli = RockPanApiClient(baseUrl = baseUrl, apiToken = testToken)
        val resp = cli.listDrives()
        assertEquals(1, resp.drives.size)
        assertEquals("测试盘", resp.drives[0].name)
        assertEquals(1073741824L, resp.drives[0].quota.total)
    }

    @Test
    fun `emits vaultLockedEvents on HTTP 423`() = runBlocking {
        val cli = RockPanApiClient(baseUrl = baseUrl, apiToken = testToken)
        val lockedEvent = async(start = CoroutineStart.UNDISPATCHED) { cli.vaultLockedEvents.first() }
        var caught: RockPanApiException? = null
        try {
            cli.getJson("/api/locked")
        } catch (err: RockPanApiException) {
            caught = err
        }
        assertEquals(423, caught?.statusCode)
        assertTrue(caught?.isVaultLocked == true)
        assertEquals("vault_locked", caught?.errorCode)
        withTimeout(5_000) { lockedEvent.await() }
    }

    @Test(expected = IllegalArgumentException::class)
    fun `rejects non loopback base url`() {
        RockPanApiClient(baseUrl = "https://example.com", apiToken = testToken)
    }

    @Test
    fun `decodes home dashboard endpoints cleanly`() = runBlocking {
        val cli = RockPanApiClient(baseUrl = baseUrl, apiToken = testToken)

        val mountResp = cli.toggleDriveMount("d1", enable = false)
        assertTrue(mountResp.ok)
        assertEquals("d1", mountResp.id)

        val xferResp = cli.listXferTasks()
        assertEquals(1, xferResp.tasks.size)
        assertEquals("turbo", xferResp.speedTier)
        assertEquals(4, xferResp.activeChunkWorkers)
        assertEquals(4096L, xferResp.summary?.totalDownloadBps)

        val offlineResp = cli.listOfflineCache()
        assertEquals(1024L, offlineResp.usedBytes)
        assertEquals(1, offlineResp.items.size)

        val probesResp = cli.getProbesSummary()
        assertEquals(1, probesResp.alertCount)
        assertEquals("请重新登录", probesResp.alerts[0].advice?.title)

        val qaResp = cli.getQuickAccess()
        assertEquals(1, qaResp.favorites.size)
        assertEquals(1, qaResp.recents.size)
        assertEquals("movie.mkv", qaResp.recents[0].name)
    }

    @Test
    fun `decodes file browser crud upload and search endpoints`() = runBlocking {
        val cli = RockPanApiClient(baseUrl = baseUrl, apiToken = testToken)

        val mounts = cli.listMounts()
        assertEquals("/quark", mounts.mounts.first().vfsPath)

        val files = cli.listDriveFiles("d1", "/")
        assertEquals(1, files.entries.size)
        assertTrue(files.allowDelete)
        assertEquals("photo.jpg", files.entries.first().name)

        cli.createDriveFolder("d1", "/", "docs")
        cli.createDriveFile("d1", "/", "note.md")
        cli.renameVfsEntry("/quark/note.md", "memo.md")
        cli.moveVfsEntry("/quark/memo.md", "/quark/docs")
        cli.copyVfsEntry("/quark/docs/memo.md", "/quark")
        cli.deleteVfsEntry("/quark/memo.md", "memo.md")

        val stream = cli.getDriveStreamUrl("d1", "/demo.mp4")
        assertTrue(stream.ok)
        assertEquals("video/mp4", stream.mimeType)

        val uploadResp = cli.uploadDriveFile(
            driveId = "d1",
            targetDir = "/",
            fileName = "hello.txt",
            requestBody = "hello rockpan".toRequestBody("text/plain".toMediaType())
        )
        assertTrue(uploadResp.contains("true"))

        val searchResp = cli.searchFiles(query = "demo", scope = "all")
        assertEquals(1, searchResp.hits.size)
        assertEquals("demo.mp4", searchResp.hits.first().name)

        cli.addFavorite(QuickAccessUpsertRequestDto(driveId = "d1", path = "/docs", name = "docs", isDir = true))
        cli.removeFavorite("d1", "/docs")
    }

    @Test
    fun `decodes media preview subtitles progress prefs and text save endpoints`() = runBlocking {
        val cli = RockPanApiClient(baseUrl = baseUrl, apiToken = testToken)

        assertEquals(
            "$baseUrl/api/drives/d1/preview?path=%2Fnotes.md",
            cli.buildPreviewUrl("d1", "/notes.md")
        )
        assertEquals(
            "$baseUrl/api/drives/d1/subtitle?path=%2Fdemo.zh.srt",
            cli.buildSubtitleUrl("d1", "/demo.zh.srt")
        )

        val subs = cli.listDriveSubtitles("d1", "/demo.mp4")
        assertTrue(subs.ok)
        assertEquals(1, subs.tracks.size)
        assertEquals("zh", subs.tracks.first().lang)

        val prog = cli.getMediaProgress("d1", "/demo.mp4")
        assertEquals(42.5, prog.positionSec, 0.01)
        val savedProg = cli.saveMediaProgress("d1", "/demo.mp4", 42.5, 120.0)
        assertTrue(savedProg.ok)

        val prefs = cli.getMediaPrefs()
        assertEquals(1.5, prefs.playbackRate, 0.01)
        val savedPrefs = cli.saveMediaPrefs(MediaPrefsDto(playbackRate = 1.5, autoPlayNext = true, subtitleLang = "zh", volume = 0.9))
        assertEquals("zh", savedPrefs.subtitleLang)

        val meta = cli.getMediaMeta("d1", "/shows")
        assertTrue(meta.ok)
        assertEquals(1, meta.items.size)
        assertEquals("/shows/demo.jpg", meta.items.first().posterPath)

        val reordered = cli.reorderFavorites(listOf(QuickAccessOrderKeyDto("d1", "/shows")))
        assertEquals(1, reordered.favorites.size)
        assertEquals("/shows", reordered.favorites.first().path)

        val previewText = cli.fetchPreviewText("d1", "/notes.md")
        assertEquals("# Hello RockPan", previewText)

        val saveResp = cli.saveDriveTextFile(
            driveId = "d1",
            req = SaveDriveTextRequest(path = "/notes.md", content = "# Hello RockPan", expectedModTime = 1700000100L, expectedSize = 15L)
        )
        assertTrue(saveResp.ok)
        assertEquals(1700000999L, saveResp.modTime)

        val tmpFile = File.createTempFile("rockpan_preview_test", ".bin")
        try {
            val bytesWritten = cli.downloadUrlToTempFile(cli.buildPreviewUrl("d1", "/notes.md"), tmpFile, maxBytes = 1024L)
            assertEquals(15L, bytesWritten)
            assertEquals("# Hello RockPan", tmpFile.readText(Charsets.UTF_8))

            var overflowErr: RockPanApiException? = null
            try {
                cli.downloadUrlToTempFile(cli.buildPreviewUrl("d1", "/notes.md"), tmpFile, maxBytes = 4L)
            } catch (err: RockPanApiException) {
                overflowErr = err
            }
            assertEquals(413, overflowErr?.statusCode)
            assertTrue(!tmpFile.exists())
        } finally {
            tmpFile.delete()
        }
    }

    @Test
    fun `decodes drive connect oauth proxy and account creation endpoints`() = runBlocking {
        val cli = RockPanApiClient(baseUrl = baseUrl, apiToken = testToken)

        val catalog = cli.getDriveConnectCatalog("android")
        assertEquals("android", catalog.clientPlatform)
        assertEquals("BaiduNetdisk", catalog.primary.first().driver)
        assertEquals("S3", catalog.extended.first().driver)

        val started = cli.startDriveConnect(
            DriveConnectStartRequest(driver = "BaiduNetdisk", method = "android_webview_login")
        )
        assertEquals("scan-1", started.connectId)
        assertEquals("k-123", started.ipcKey)

        val polled = cli.pollDriveConnectStatus("scan-1")
        assertEquals("confirmed", polled.state)
        assertEquals("acc-1", polled.accountId)

        val verified = cli.verifyDriveConnect("sms-1", DriveConnectVerifyRequest(smsCode = "123456"))
        assertEquals("confirmed", verified.state)
        assertEquals("acc-wo", verified.accountId)

        val dirCheck = cli.validatePresetDir("BaiduNetdisk", "/media")
        assertTrue(dirCheck.valid)
        assertEquals("/media", dirCheck.normalizedPath)

        val apps = cli.listOAuthApps()
        assertEquals(1, apps.apps.size)
        assertTrue(apps.apps.first().configured)

        val saved = cli.saveOAuthApp(OAuthAppSaveRequest("GoogleDrive", "cid-val", "sec-val"))
        assertTrue(saved.ok)
        assertTrue(saved.app.configured)

        val deleted = cli.deleteOAuthApp("GoogleDrive")
        assertTrue(deleted.ok)
        assertTrue(!deleted.app.configured)

        val proxy = cli.detectLocalProxies()
        assertTrue(proxy.found)
        assertEquals("http://127.0.0.1:7890", proxy.recommended)

        val created = cli.createAccount(
            CreateAccountRequest(
                driver = "WebDav",
                label = "家里 NAS",
                addition = buildJsonObject {
                    put("address", "https://nas.example.com/dav")
                    put("username", "admin")
                    put("password", "pw-val")
                    put("tls_insecure_skip_verify", false)
                }
            )
        )
        assertEquals("acc-wd-1", created.id)
    }

    @Test
    fun `decodes transfers control throttling network policy and photo backup endpoints`() = runBlocking {
        val cli = RockPanApiClient(baseUrl = baseUrl, apiToken = testToken)

        cli.pauseXferTask("t1")
        cli.resumeXferTask("t1")
        cli.setXferTaskLimit("t1", 2_097_152L)
        cli.deleteXferTask("t1", deleteTemp = true)
        cli.clearDoneXferTasks()

        val tier = cli.getXferSpeedTier()
        assertEquals("turbo", tier.tier)
        assertEquals(8, tier.activeChunkWorkers)
        assertEquals("turbo", cli.setXferSpeedTier("turbo").tier)

        val lim = cli.getXferLimits()
        assertEquals(5_242_880L, lim.globalDownloadBps)
        val setLim = cli.setXferLimits(uploadBps = 1_048_576L, downloadBps = 5_242_880L)
        assertEquals(1_048_576L, setLim.globalUploadBps)

        val pol = cli.getXferNetworkPolicy()
        assertTrue(pol.wifiOnly)
        assertTrue(pol.blocked)
        assertTrue(cli.setXferNetworkPolicy(true).pausedByNetwork)

        val pb = cli.getMobilePhotoBackup()
        assertEquals("pb-1", pb.config?.id)
        assertTrue(pb.config?.enabled == true)

        val savedPb = cli.saveMobilePhotoBackup(
            SaveMobilePhotoBackupRequest(
                id = "pb-1",
                accountId = "d1",
                targetDir = "/photos",
                sourceDirs = listOf("/storage/emulated/0/DCIM/Camera"),
                wifiOnly = true,
                chargingOnly = false,
                batteryMinPct = 20,
                intervalMin = 30,
                enabled = true
            )
        )
        assertEquals(12, savedPb.config?.uploadedCount)

        val runRes = cli.runMobilePhotoBackup(listOf("/storage/emulated/0/DCIM/Camera"))
        assertEquals(3, runRes.uploaded)
        assertEquals(45, runRes.skipped)
    }

    @Test
    fun `decodes profile share offline cache vault password and rom guide endpoints`() = runBlocking {
        val cli = RockPanApiClient(baseUrl = baseUrl, apiToken = testToken)

        val vp = cli.updateVaultMasterPassword(
            VaultMasterPasswordRequest(action = "enable", newPassword = "password123")
        )
        assertTrue(vp.hasMasterPassword)

        val shareSettings = cli.getShareSettings()
        assertEquals(1, shareSettings.tempMounts.size)
        assertTrue(cli.saveShareSettings(directLinkOptIn = true, confirmTosRisk = true).directLinkOptIn)

        val parsed = cli.parseShareLink(ShareParseRequest(rawText = "https://pan.quark.cn/s/abc"))
        assertTrue(parsed.supported)
        assertEquals("shs-1", parsed.sessionId)
        assertEquals("video.mp4", parsed.entries.first().name)

        val saved = cli.saveShareToCloud(ShareSaveRequest("shs-1", "q1", fids = listOf("f1")))
        assertTrue(saved.ok)

        val dl = cli.getShareDirectLink(ShareDirectLinkRequest("shs-1", "q1", "f1"))
        assertEquals("https://dl.example.com/video.mp4", dl.export.url)

        val createdMount = cli.createTempShareMount(CreateTempShareMountRequest(sessionId = "shs-1", accountId = "q1"))
        assertEquals("sh-2", createdMount.id)
        cli.deleteTempShareMount("sh-1")

        val pinned = cli.pinOfflineCache("d1", "/docs/a.pdf")
        assertEquals("oc-1", pinned.item.id)
        assertEquals(1, cli.syncOfflineCache("oc-1").synced)
        assertEquals(0L, cli.deleteOfflineCache("oc-1").usedBytes)
        assertEquals("$baseUrl/api/offline-cache/oc-1/file", cli.buildOfflineCacheFileUrl("oc-1"))

        val guides = cli.getRomGuides("Xiaomi", "Redmi")
        assertEquals("xiaomi", guides.matched.vendorKey)
        assertEquals(1, guides.guides.size)

        val exported = cli.exportMigrationBundle("strong-password-123")
        assertTrue(String(exported, Charsets.UTF_8).startsWith("RPBAK001"))

        val imported = cli.importMigrationBundle(
            bundleBytes = "RPBAK_TEST".toByteArray(),
            passphrase = "strong-password-123",
            conflictPolicy = "skip"
        )
        assertEquals(3, imported.accountsRestored)
        assertEquals(1, imported.accountsSkipped)
        assertEquals(2, imported.mountsRestored)
        assertEquals(1, imported.backupsRestored)
        assertEquals(2, imported.unionPoolsRestored)
        assertEquals(3, imported.autoRulesRestored)
        assertEquals(4, imported.trashItemsRestored)
        assertEquals(5, imported.syncPairsRestored)
        assertTrue(imported.mobilePhotoBackupRestored)
        assertEquals(6, imported.prefsRestored)
        assertEquals(listOf("account", "crypt"), imported.vaultDomainsSealed)

        assertTrue(cli.buildSubtitleUrl("d1", "/a.srt", 1500).contains("offset_ms=1500"))
        assertTrue(cli.buildSubtitleUrl("d1", "/a.srt", 999999).contains("offset_ms=60000"))
        assertFalse(cli.buildSubtitleUrl("d1", "/a.srt", 0).contains("offset_ms"))

        val updSt = cli.getUpdateSettings()
        assertEquals("v2.21.0", updSt.currentVersion)
        assertEquals("update_available", updSt.lastStatus)

        val updRes = cli.checkForUpdates()
        assertTrue(updRes.hasUpdate)
        assertEquals("v2.22.0", updRes.latestVersion)
        assertEquals("https://dl.example.com/tv-arm64.apk", updRes.androidTvArm64Url)
        assertEquals("https://dl.example.com/tv-armeabi.apk", updRes.androidTvArmeabiUrl)

        val album = cli.getDriveAlbumTimeline("d1", "/")
        assertTrue(album.encryptedIsolated)
        assertEquals(1, album.groups.first().items.size)

        val exif = cli.getDrivePhotoExif("d1", "/p.jpg")
        assertTrue(exif.supported)
        assertEquals("Sony", exif.exif.make)

        val dlnaDevs = cli.listDlnaDevices()
        assertEquals("客厅电视", dlnaDevs.devices.first().friendlyName)
        val castRes = cli.castToDlna(DlnaCastRequest("http://192.168.1.20:8200/ctl", "d1", "/m.mp4"))
        assertTrue(castRes.ok)
        assertTrue(castRes.subtitleUrl.isNotBlank())
        val posRes = cli.controlDlna(DlnaControlRequest("http://192.168.1.20:8200/ctl", "position"))
        assertEquals(600, posRes.durationSec)
        assertEquals(125, posRes.positionSec)
        assertTrue(cli.controlDlna(DlnaControlRequest("http://192.168.1.20:8200/ctl", "seek", 200)).ok)

        val trashList = cli.listTrash(accountId = "d1", track = "vfs_soft")
        assertTrue(trashList.allowDelete)
        assertEquals("old.txt", trashList.items.first().displayName)
        assertEquals(1, cli.restoreTrash(TrashRestoreRequest(listOf("tr-1"), "rename")).restored)
        assertEquals(1, cli.purgeTrash(TrashPurgeRequest(listOf("tr-1"))).purged)
        assertTrue(cli.getVfsSettings().allowDelete)
        assertFalse(cli.setVfsSettings(false).allowDelete)

        val arcList = cli.listArchiveEntries("d1", "/demo.zip")
        assertEquals("zip", arcList.format)
        assertEquals(512L, arcList.bytesRead)
        assertEquals("hello archive", cli.fetchArchivePreviewText("d1", "/demo.zip", "readme.md"))
        val arcExt = cli.extractArchiveEntries(
            "d1",
            ArchiveExtractRequest(
                archivePath = "/demo.zip",
                entries = listOf("readme.md"),
                targetKind = "cloud",
                targetDriveId = "d1",
                targetDir = "/out"
            )
        )
        assertEquals(1, arcExt.extracted)

        val lanCands = cli.listLanCandidates()
        assertTrue(lanCands.lanEnabled)
        val createdQr = cli.createPairQr(CreatePairQrRequest(label = "Phone"))
        assertTrue(createdQr.pairUri.startsWith("rockpan://pair?"))
        val importedPeer = cli.importPairQr(ImportPairQrRequest(qrText = "rockpan://pair?v=1", readOnly = true))
        assertTrue(importedPeer.peer.mounted)
        assertEquals(1, cli.listPairedPeers().peers.size)
        cli.deletePairedPeer("peer-1")

        val proxyCfg = cli.getGlobalProxySettings()
        assertTrue(proxyCfg.enabled)
        assertEquals("socks5", proxyCfg.type)
        val savedProxy = cli.saveGlobalProxySettings(
            GlobalProxyUpdateRequest(enabled = true, type = "socks5", host = "127.0.0.1", port = 7890)
        )
        assertTrue(savedProxy.hasAuthPass)
        val testedProxy = cli.testGlobalProxySettings(ProxyTestRequest(type = "socks5", host = "127.0.0.1", port = 7890))
        assertTrue(testedProxy.reachable)

        val patched = cli.patchDriveSettings(
            "d1",
            PatchDriveSettingsRequest(name = "Renamed", profile = "obsidian", linkMode = "proxy", readOnly = true)
        )
        assertTrue(patched.ok)
        assertEquals("obsidian", patched.drive.profile)

        val opLogs = cli.listOpLogs(status = "failed", limit = 20, offset = 0)
        assertEquals(1, opLogs.total)
        assertEquals("copy", opLogs.items.first().opType)
        val retried = cli.retryOpLog(11L)
        assertTrue(retried.ok)
        assertEquals("ok", retried.item.status)

        val diffRes = cli.diffFolders(FolderDiffRequest("cloud", "/d1", "cloud", "/d2", 12))
        assertEquals("only_left", diffRes.items.first().category)
        val diffSync = cli.diffFolders(
            FolderDiffRequest("cloud", "/d1", "cloud", "/d2", 12, "left_to_right", listOf("a.txt"), "overwrite")
        )
        assertEquals(1, diffSync.queued)

        val createdPair = cli.createSyncPair(
            SyncPairUpsertRequest(name = "Docs", localDir = "/storage/emulated/0/Docs", accountId = "d1", remoteDir = "/d1/Docs")
        )
        assertEquals("sp-1", createdPair.pair.id)
        assertEquals(1, cli.listSyncPairs().pairs.size)
        assertFalse(cli.patchSyncPair("sp-1", SyncPairUpsertRequest(enabled = false)).pair.enabled)
        assertTrue(cli.dryRunSyncPair("sp-1").dryRun)
        assertEquals(1, cli.runSyncPair("sp-1").pushed)
        assertEquals("c-1", cli.listSyncConflicts("sp-1").conflicts.first().id)
        assertTrue(cli.resolveSyncConflict("sp-1", "c-1", "keep_both").conflict.resolved)
        cli.deleteSyncPair("sp-1")

        val savedBk = cli.saveBackupJob(
            SaveBackupJobRequest(accountId = "d1", label = "Backup", localDir = "/storage/emulated/0/Docs", remoteVfsDir = "/d1/Backup", runNow = true)
        )
        assertEquals("bk-1", savedBk.id)
        assertEquals(1, savedBk.summary?.enqueuedCount)
        assertEquals(1, cli.listBackupJobs().jobs.size)
        assertEquals(1, cli.runBackupJob("bk-1").enqueuedCount)
        assertEquals(3, cli.getBackupJobState("bk-1").total)
        assertEquals("bad.bin", cli.listBackupJobFailures("bk-1").failures.first().relPath)
        assertEquals(2, cli.previewBackupIgnore(BackupIgnorePreviewRequest(localDir = "/storage/emulated/0/Docs", ignoreRules = "*.tmp")).ignoredCount)
        cli.deleteBackupJob("bk-1")

        // A3-04 Dedupe & Empty Dirs
        assertEquals("dd-1", cli.startDedupeScan(DedupeScanRequest(minSizeBytes = 0L, includeEmpty = true)).id)
        assertEquals(1, cli.getLatestDedupeScan().groupCount)
        assertEquals("completed", cli.getDedupeScan("dd-1").status)
        assertEquals("cancelled", cli.cancelDedupeScan("dd-1").status)
        val cleaned = cli.cleanDedupe(
            DedupeCleanRequest(
                scanId = "dd-1",
                items = listOf(DedupeCleanTargetDto("d1", "/b.bin")),
                confirmCount = 1,
                confirmText = "DELETE"
            )
        )
        assertEquals(1, cleaned.deletedCount)
        assertEquals(1024L, cleaned.freedBytes)

        assertEquals("ed-1", cli.startEmptyDirScan(EmptyDirScanRequest()).id)
        assertEquals(1, cli.getLatestEmptyDirScan().emptyCount)
        assertEquals("completed", cli.getEmptyDirScan("ed-1").status)
        assertEquals("cancelled", cli.cancelEmptyDirScan("ed-1").status)
        assertEquals(1, cli.cleanEmptyDirs(listOf("/d1/empty")).deleted)

        // A3-05 Batch Rename
        val brRules = listOf(BatchRenameRuleDto(type = "affix", prefix = "pre_"))
        val brPrev = cli.previewBatchRename("d1", listOf("/a.txt"), brRules)
        assertFalse(brPrev.hasConflict)
        assertEquals("pre_a.txt", brPrev.items.first().dstName)
        val brExec = cli.executeBatchRename("d1", listOf("/a.txt"), brRules)
        assertEquals("bren-1", brExec.batchId)
        assertEquals(1, brExec.renamedCount)
        assertEquals(1, cli.rollbackBatchRename("d1", "bren-1").restoredCount)

        // A3-06 Auto Rules
        val arReq = AutoRuleUpsertRequest(
            name = "Rule 1",
            sourceKind = "local",
            sourceDir = "/sdcard/DL",
            targetAccountId = "d1",
            targetDir = "/d1/Inbox",
            action = "copy_to",
            matchExts = listOf(".pdf")
        )
        assertEquals(1, cli.listAutoRules().rules.size)
        assertEquals("ar-1", cli.createAutoRule(arReq).rule.id)
        assertTrue(cli.patchAutoRule("ar-1", arReq).ok)
        assertFalse(cli.toggleAutoRule("ar-1", false).rule.enabled)
        assertTrue(cli.dryRunAutoRule("ar-1").dryRun)
        assertEquals(2, cli.runAutoRule("ar-1").queuedCount)
        cli.deleteAutoRule("ar-1")

        // A3-07 Union Pools
        val upReq = UnionPoolUpsertRequest(
            name = "Pool 1",
            members = listOf(UnionMemberDto("d1", "/", 0, false))
        )
        assertEquals(1, cli.listUnionPools().pools.size)
        assertEquals("un-1", cli.createUnionPool(upReq).id)
        assertEquals("round_robin", cli.patchUnionPool("un-1", upReq.copy(writePolicy = "round_robin")).writePolicy)
        assertFalse(cli.toggleUnionPool("un-1", false).enabled)
        cli.deleteUnionPool("un-1")
    }

    @Test
    fun `serializes sync mount send receive and push requests with explicit booleans`() = runBlocking {
        val captured = mutableListOf<Triple<String, String, String>>()
        val srv = ServerSocket(0, 8, InetAddress.getByName("127.0.0.1"))
        val exec = Executors.newSingleThreadExecutor()
        val running = AtomicBoolean(true)
        exec.submit {
            while (running.get() && !srv.isClosed) {
                val sock = runCatching { srv.accept() }.getOrNull() ?: break
                sock.use { s ->
                    val input = s.getInputStream()
                    val headerBuf = ByteArrayOutputStream()
                    while (true) {
                        val b = input.read()
                        if (b == -1) break
                        headerBuf.write(b)
                        val arr = headerBuf.toByteArray()
                        val n = arr.size
                        if (n >= 4 && arr[n - 4] == 13.toByte() && arr[n - 3] == 10.toByte() && arr[n - 2] == 13.toByte() && arr[n - 1] == 10.toByte()) {
                            break
                        }
                    }
                    val hdrStr = headerBuf.toString("UTF-8")
                    val lines = hdrStr.split("\r\n")
                    val reqParts = lines.firstOrNull().orEmpty().split(" ")
                    val method = reqParts.getOrNull(0).orEmpty()
                    val path = reqParts.getOrNull(1).orEmpty()
                    val contentLen = lines.firstOrNull { it.lowercase().startsWith("content-length:") }
                        ?.substringAfter(":")?.trim()?.toIntOrNull() ?: 0
                    val bodyBytes = ByteArray(contentLen)
                    var read = 0
                    while (read < contentLen) {
                        val r = input.read(bodyBytes, read, contentLen - read)
                        if (r <= 0) break
                        read += r
                    }
                    captured.add(Triple(method, path, String(bodyBytes, Charsets.UTF_8)))

                    val respJson = when {
                        method == "POST" && path == "/api/sync-mount/sessions" ->
                            """{"session_id":"s-1","mode":"offline","status":"pending","pin":"123456","expires_at":9999999999,"drive_count":1,"frame_count":1,"frames":[],"size_bytes":100}"""
                        method == "POST" && path == "/api/sync-mount/receive-sessions" ->
                            """{"session_id":"tv-1","mode":"push","status":"pending","pin":"654321","expires_at":9999999999,"allow_crypt":false,"target_device":"RockPan TV","endpoints":["192.168.1.50:54321"],"qr_uri":"rockpan://sync-mount?m=push","qr_data_url":"data:image/png;base64,AA=="}"""
                        method == "POST" && path == "/api/sync-mount/push-probe" ->
                            """{"ok":true,"mode":"pin","sid":"tv-1","endpoint":"192.168.1.50:54321","target_device":"RockPan TV","allow_crypt":false,"expires_at":9999999999}"""
                        method == "POST" && path == "/api/sync-mount/push" ->
                            """{"ok":true,"target_device":"RockPan TV","synced_count":1,"mounted_count":1,"skipped_count":0,"failed_mount_count":0,"results":[]}"""
                        else -> """{"ok":true}"""
                    }
                    val respBytes = respJson.toByteArray(Charsets.UTF_8)
                    val out = s.getOutputStream()
                    out.write(
                        ("HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nContent-Length: ${respBytes.size}\r\nConnection: close\r\n\r\n")
                            .toByteArray(Charsets.US_ASCII)
                    )
                    out.write(respBytes)
                    out.flush()
                }
            }
        }
        try {
            val cli = RockPanApiClient("http://127.0.0.1:${srv.localPort}", "")
            val sendRes = cli.createSyncMountSession(
                SyncMountCreateSessionRequest(driveIds = listOf("d1"), mode = "offline", ttlSeconds = 180, includeCrypt = false)
            )
            assertEquals("s-1", sendRes.sessionId)
            val recvRes = cli.createSyncMountReceiveSession(
                SyncMountReceiveCreateRequest(ttlSeconds = 180, allowCrypt = false, conflictPolicy = "skip", bindIps = listOf("192.168.1.50"), targetDevice = "RockPan TV")
            )
            assertEquals("tv-1", recvRes.sessionId)
            assertFalse(recvRes.allowCrypt)
            val probe = cli.probeSyncMountPushTarget(SyncMountPushProbeRequest(endpoint = "192.168.1.50:54321"))
            assertEquals("RockPan TV", probe.targetDevice)
            val push = cli.pushSyncMountToPeer(
                SyncMountPushRequest(endpoint = "192.168.1.50:54321", pin = "654321", driveIds = listOf("d1"), includeCrypt = false)
            )
            assertEquals(1, push.syncedCount)

            assertTrue(captured.any { it.second == "/api/sync-mount/sessions" && it.third.contains("\"include_crypt\":false") })
            assertTrue(captured.any { it.second == "/api/sync-mount/receive-sessions" && it.third.contains("\"allow_crypt\":false") })
            assertTrue(captured.any { it.second == "/api/sync-mount/push" && it.third.contains("\"include_crypt\":false") })
        } finally {
            running.set(false)
            runCatching { srv.close() }
            exec.shutdownNow()
        }
    }

    @Test
    fun `calls media library sources scan and query endpoints cleanly`() = runBlocking {
        val paths = mutableListOf<String>()
        val srv = ServerSocket(0, 8, InetAddress.getByName("127.0.0.1"))
        val exec = Executors.newSingleThreadExecutor()
        val running = AtomicBoolean(true)
        exec.submit {
            while (running.get() && !srv.isClosed) {
                val sock = runCatching { srv.accept() }.getOrNull() ?: break
                sock.use { s ->
                    val input = s.getInputStream()
                    val headerBuf = ByteArrayOutputStream()
                    while (true) {
                        val b = input.read()
                        if (b == -1) break
                        headerBuf.write(b)
                        val arr = headerBuf.toByteArray()
                        val n = arr.size
                        if (n >= 4 && arr[n - 4] == 13.toByte() && arr[n - 3] == 10.toByte() && arr[n - 2] == 13.toByte() && arr[n - 1] == 10.toByte()) {
                            break
                        }
                    }
                    val lines = headerBuf.toString("UTF-8").split("\r\n")
                    val parts = lines.firstOrNull().orEmpty().split(" ")
                    val method = parts.getOrNull(0).orEmpty()
                    val path = parts.getOrNull(1).orEmpty()
                    val contentLen = lines.firstOrNull { it.lowercase().startsWith("content-length:") }
                        ?.substringAfter(":")?.trim()?.toIntOrNull() ?: 0
                    val buf = ByteArray(contentLen)
                    var read = 0
                    while (read < contentLen) {
                        val r = input.read(buf, read, contentLen - read)
                        if (r <= 0) break
                        read += r
                    }
                    paths.add("$method $path")
                    val respJson = when {
                        method == "GET" && path == "/api/media/library/sources" ->
                            """{"ok":true,"sources":[{"id":"lib-1","drive_id":"d1","drive_label":"NAS","path":"/Movies","name":"Movies","kind":"movie"}]}"""
                        method == "POST" && path == "/api/media/library/sources" ->
                            """{"ok":true,"source":{"id":"lib-1","drive_id":"d1","drive_label":"NAS","path":"/Movies","name":"Movies","kind":"movie"}}"""
                        method == "POST" && path == "/api/media/library/scan" ->
                            """{"ok":true,"scanned_at":1700000000,"total_movies":1,"total_series":0,"total_episodes":0,"sources":[],"continue_watching":[],"movies":[],"series":[]}"""
                        method == "GET" && path.startsWith("/api/media/library") ->
                            """{"ok":true,"scanned_at":1700000000,"total_movies":1,"total_series":1,"total_episodes":2,"sources":[],"continue_watching":[],"movies":[],"series":[]}"""
                        else -> """{"ok":true}"""
                    }
                    val bytes = respJson.toByteArray(Charsets.UTF_8)
                    val out = s.getOutputStream()
                    out.write(("HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nContent-Length: ${bytes.size}\r\nConnection: close\r\n\r\n").toByteArray(Charsets.US_ASCII))
                    out.write(bytes)
                    out.flush()
                }
            }
        }
        try {
            val cli = RockPanApiClient("http://127.0.0.1:${srv.localPort}", "")
            assertEquals(1, cli.listMediaLibrarySources().sources.size)
            assertEquals("lib-1", cli.addMediaLibrarySource(MediaLibrarySourceCreateRequest("d1", "/Movies", "Movies", "movie")).id)
            assertEquals(1, cli.scanMediaLibrary().totalMovies)
            assertEquals(2, cli.getMediaLibrary(kind = "series", driveId = "d1", query = "dune").totalEpisodes)
            cli.deleteMediaLibrarySource("lib-1")
            assertTrue(paths.contains("DELETE /api/media/library/sources/lib-1"))
            assertTrue(paths.any { it.startsWith("GET /api/media/library?") && it.contains("kind=series") })
        } finally {
            running.set(false)
            runCatching { srv.close() }
            exec.shutdownNow()
        }
    }

    @Test
    fun `decodes proactive credential warnings and calls heal endpoints`() = runBlocking {
        val srv = java.net.ServerSocket(0, 16, java.net.InetAddress.getByName("127.0.0.1"))
        val running = java.util.concurrent.atomic.AtomicBoolean(true)
        val requests = java.util.Collections.synchronizedList(mutableListOf<String>())
        val exec = java.util.concurrent.Executors.newCachedThreadPool()
        exec.execute {
            while (running.get()) {
                val s = runCatching { srv.accept() }.getOrNull() ?: break
                s.use {
                    val reader = java.io.BufferedReader(java.io.InputStreamReader(s.getInputStream()))
                    val reqLine = reader.readLine() ?: return@use
                    val parts = reqLine.split(" ")
                    val method = parts.getOrNull(0).orEmpty()
                    val path = parts.getOrNull(1).orEmpty()
                    requests.add("$method $path")
                    var cl = 0
                    while (true) {
                        val h = reader.readLine() ?: break
                        if (h.isEmpty()) break
                        if (h.lowercase().startsWith("content-length:")) {
                            cl = h.substringAfter(":").trim().toIntOrNull() ?: 0
                        }
                    }
                    if (cl > 0) {
                        val buf = CharArray(cl)
                        var off = 0
                        while (off < cl) {
                            val r = reader.read(buf, off, cl - off)
                            if (r <= 0) break
                            off += r
                        }
                    }
                    val respJson = when {
                        method == "POST" && path == "/api/drives/d1/heal" ->
                            """{"ok":true,"drive_id":"d1","need_relogin":false,"message":"自愈成功","actions_taken":["reset"],"stream_heal":{"transport_retries":2,"link_refreshes":1,"partial_resumes":1,"hls_retries":3}}"""
                        method == "POST" && path == "/api/probes/heal" ->
                            """{"total_accounts":2,"alert_count":0,"degraded_count":0,"need_relogin_count":0,"expiring_soon_count":1,"items":[],"alerts":[],"warnings":[{"account_id":"d2","driver":"AliyundriveOpen","label":"阿里云盘","credential_health":"expiring_soon","credential_age_days":24,"credential_warning":"即将过期"}],"stream_heal":{"transport_retries":2,"idle_conn_resets":1,"link_refreshes":1,"chunk_retries":1,"partial_resumes":1,"hls_retries":3}}"""
                        else -> """{"ok":true}"""
                    }
                    val bytes = respJson.toByteArray(Charsets.UTF_8)
                    val out = s.getOutputStream()
                    out.write(("HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nContent-Length: ${bytes.size}\r\nConnection: close\r\n\r\n").toByteArray(Charsets.US_ASCII))
                    out.write(bytes)
                    out.flush()
                }
            }
        }
        try {
            val cli = RockPanApiClient("http://127.0.0.1:${srv.localPort}", "")
            val healed = cli.healDrive("d1")
            assertTrue(healed.ok)
            assertEquals(2L, healed.streamHeal?.transportRetries)
            assertEquals(3L, healed.streamHeal?.hlsRetries)

            val sum = cli.healAllDrives()
            assertEquals(1, sum.expiringSoonCount)
            assertEquals("expiring_soon", sum.warnings.first().credentialHealth)
            assertEquals(1L, sum.streamHeal?.partialResumes)
            assertTrue(requests.contains("POST /api/drives/d1/heal"))
            assertTrue(requests.contains("POST /api/probes/heal"))
        } finally {
            running.set(false)
            runCatching { srv.close() }
            exec.shutdownNow()
        }
    }
}
