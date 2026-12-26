package io.rockpan.tv.data

import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.runBlocking
import org.junit.Assert.assertArrayEquals
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test
import java.net.HttpURLConnection
import java.net.URL

class TvLanImportServerTest {

    @Test
    fun `enforces token, serves upload page, and handles multipart rpbak upload`() = runBlocking {
        val gotBytes = CompletableDeferred<ByteArray>()
        val gotPass = CompletableDeferred<String>()
        val gotPolicy = CompletableDeferred<String>()

        val srv = TvLanImportServer(
            bindAddress = "127.0.0.1",
            ttlMs = 30_000L,
            onImport = { bytes, pass, policy ->
                gotBytes.complete(bytes.copyOf())
                gotPass.complete(pass)
                gotPolicy.complete(policy)
                Result.success("ok")
            }
        )
        try {
            val info = srv.start()

            // 1. 错误令牌返回 403
            val badConn = (URL("http://127.0.0.1:${info.port}/import/wrong-token").openConnection() as HttpURLConnection)
            assertEquals(403, badConn.responseCode)
            badConn.disconnect()

            // 2. 合法 GET 返回 HTML 上传页面
            val getConn = (URL(info.url).openConnection() as HttpURLConnection)
            assertEquals(200, getConn.responseCode)
            val html = getConn.inputStream.bufferedReader().use { it.readText() }
            assertTrue(html.contains(".rpbak"))
            getConn.disconnect()

            // 3. 合法 multipart POST 上传
            val boundary = "----RockPanTestBoundary"
            val payload = (
                "--$boundary\r\n" +
                    "Content-Disposition: form-data; name=\"passphrase\"\r\n\r\n" +
                    "secret-pass-123\r\n" +
                    "--$boundary\r\n" +
                    "Content-Disposition: form-data; name=\"conflict_policy\"\r\n\r\n" +
                    "overwrite\r\n" +
                    "--$boundary\r\n" +
                    "Content-Disposition: form-data; name=\"file\"; filename=\"backup.rpbak\"\r\n" +
                    "Content-Type: application/octet-stream\r\n\r\n" +
                    "RPBAK-DATA\r\n" +
                    "--$boundary--\r\n"
                ).toByteArray(Charsets.UTF_8)

            val postConn = (URL(info.url).openConnection() as HttpURLConnection).apply {
                requestMethod = "POST"
                doOutput = true
                setRequestProperty("Content-Type", "multipart/form-data; boundary=$boundary")
                setFixedLengthStreamingMode(payload.size)
            }
            postConn.outputStream.use { it.write(payload) }
            assertEquals(200, postConn.responseCode)
            postConn.disconnect()

            assertArrayEquals("RPBAK-DATA".toByteArray(Charsets.UTF_8), gotBytes.await())
            assertEquals("secret-pass-123", gotPass.await())
            assertEquals("overwrite", gotPolicy.await())
        } finally {
            srv.close()
        }
    }
}
