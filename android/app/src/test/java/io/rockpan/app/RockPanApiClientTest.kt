package io.rockpan.app

import io.rockpan.app.data.api.RockPanApiClient
import io.rockpan.app.data.api.RockPanApiException
import kotlinx.coroutines.async
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.runBlocking
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Test
import java.io.BufferedReader
import java.io.InputStreamReader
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

    private fun handleConnection(socket: Socket) {
        socket.use { s ->
            val reader = BufferedReader(InputStreamReader(s.getInputStream(), Charsets.UTF_8))
            val requestLine = reader.readLine() ?: return
            val path = requestLine.split(" ").getOrNull(1).orEmpty()
            val headers = mutableMapOf<String, String>()
            while (true) {
                val line = reader.readLine() ?: break
                if (line.isEmpty()) break
                val idx = line.indexOf(':')
                if (idx > 0) {
                    headers[line.substring(0, idx).trim().lowercase()] = line.substring(idx + 1).trim()
                }
            }
            val auth = headers["authorization"]
            val clientHdr = headers["x-rockpan-client"]
            val (status, statusText, body) = when (path) {
                "/api/vault/status" -> {
                    if (auth == "Bearer $testToken" && clientHdr == "android-native") {
                        Triple(
                            200,
                            "OK",
                            """{"initialized":true,"has_master_password":false,"unlocked":true,"locked":false,"app_version":"v2.6.7"}"""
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
        assertEquals("v2.6.7", status.appVersion)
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
        val lockedEvent = async { cli.vaultLockedEvents.first() }
        var caught: RockPanApiException? = null
        try {
            cli.getJson("/api/locked")
        } catch (err: RockPanApiException) {
            caught = err
        }
        assertEquals(423, caught?.statusCode)
        assertTrue(caught?.isVaultLocked == true)
        assertEquals("vault_locked", caught?.errorCode)
        lockedEvent.await()
    }

    @Test(expected = IllegalArgumentException::class)
    fun `rejects non loopback base url`() {
        RockPanApiClient(baseUrl = "https://example.com", apiToken = testToken)
    }
}
