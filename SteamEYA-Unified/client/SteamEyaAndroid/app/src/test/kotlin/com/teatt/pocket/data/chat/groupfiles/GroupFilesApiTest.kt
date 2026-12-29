package com.teatt.pocket.data.chat.groupfiles

import com.teatt.pocket.core.ApiException
import com.teatt.pocket.core.SessionState
import kotlinx.coroutines.*
import mockwebserver3.MockResponse
import mockwebserver3.MockWebServer
import org.junit.Assert.*
import org.junit.Test
import java.io.ByteArrayInputStream
import java.io.ByteArrayOutputStream

/** 同一正式传输实现，只把基址替换为临时回环 HTTP 服务。不读取真实账号/文件。 */
class GroupFilesApiTest {
    private val me = SessionState("fixture-token", 1, "fixture")
    private val id = "a".repeat(32)
    private val link = "/api/chat/group-files/download/" + "b".repeat(32)
    private fun shape(size: Long, owned: Boolean = true) =
        """{"id":8,"name":"课堂资料.pdf","size":$size,"downloads":1,"uploaderName":"示例","createdAt":123,"canDelete":$owned,"url":"$link"}"""
    private fun MockWebServer.reply(body: String, code: Int = 200) = enqueue(MockResponse.Builder().code(code).body(body).build())
    private fun file(size: Long, mine: Boolean = true) = GroupFile(8, "课堂资料.pdf", size, "示例", 1, 123, mine, link)

    @Test fun listUsesServerCursorAndDeleteFollowsPermission() = runBlocking {
        MockWebServer().use { server ->
            server.start()
            val api = GroupFilesApi(me, server.url("/"))
            server.reply("""{"ok":true,"files":[${shape(123,false)}],"hasMore":true,"nextOffset":52}""")
            val page = api.page("  课堂 + #  ", 51)
            val req = server.takeRequest()
            assertEquals("Bearer fixture-token", req.headers["Authorization"])
            assertEquals("/api/chat/group-files", req.url.encodedPath)
            assertEquals("课堂 + #", req.url.queryParameter("keyword"))
            assertEquals("51", req.url.queryParameter("offset"))
            assertEquals(52, page.nextOffset); assertTrue(page.hasMore)
            assertFalse(page.files.single().canDelete)
            assertTrue(runCatching { api.delete(page.files.single()) }.exceptionOrNull() is IllegalArgumentException)
            assertEquals(1, server.requestCount)
            // 列表过期时服务器仍有最终决定权。
            server.reply("""{"ok":false,"error":"权限已变更"}""", 403)
            assertEquals(403, (runCatching { api.delete(file(123)) }.exceptionOrNull() as ApiException).code)
            assertEquals("DELETE", server.takeRequest().method)
            server.reply("""{"ok":true}""")
            api.delete(file(123))
            assertEquals("/api/chat/group-files/8", server.takeRequest().url.encodedPath)
        }
    }

    @Test fun multiChunkTransferUsesDeclaredLengthAndAwaitsAcknowledgement() = runBlocking {
        MockWebServer().use { server ->
            server.start()
            val api = GroupFilesApi(me, server.url("/"))
            val bytes = ByteArray(GROUP_CHUNK_BYTES + 3) { (it * 17).toByte() }
            val size = bytes.size.toLong()
            server.reply("""{"ok":true,"uploadId":"$id","chunks":2,"chunkSize":$GROUP_CHUNK_BYTES}""")
            server.reply("""{"index":0,"size":$GROUP_CHUNK_BYTES}""")
            server.reply("""{"index":1,"size":3}""")
            server.reply("""{"ok":true,"file":${shape(size)}}""")
            val progress = mutableListOf<Long>()
            val result = api.upload("课堂资料.pdf", size, { ByteArrayInputStream(bytes) }) { n, _ -> progress += n }
            assertEquals(8L, result.id)
            assertEquals(listOf(0L, GROUP_CHUNK_BYTES.toLong(), size), progress)
            val calls = List(4) { server.takeRequest() }
            assertEquals(listOf("POST","PUT","PUT","POST"), calls.map { it.method })
            assertTrue(calls.all { it.headers["Authorization"] == "Bearer fixture-token" })
            assertEquals("/api/chat/group-files/upload/$id/0", calls[1].url.encodedPath)
            assertEquals("/api/chat/group-files/upload/$id/complete", calls[3].url.encodedPath)
            assertEquals(GROUP_CHUNK_BYTES.toLong(), calls[1].bodySize)
            assertArrayEquals(bytes.takeLast(3).toByteArray(), calls[2].body!!.toByteArray())
        }
    }

    @Test fun invalidMetadataOrChangedSourceNeverCompletes() = runBlocking {
        MockWebServer().use { server ->
            server.start()
            val api = GroupFilesApi(me, server.url("/"))
            for (size in listOf(0L, -1L, GROUP_MAX_BYTES + 1)) {
                assertTrue(runCatching { api.upload("x", size, { error("must not be opened") }) }.isFailure)
            }
            validateGroupSize(GROUP_MAX_BYTES)
            assertEquals(0,server.requestCount)
            server.reply("""{"uploadId":"$id","chunks":1,"chunkSize":$GROUP_CHUNK_BYTES}""")
            assertTrue(runCatching { api.upload("x", 3, { "ab".byteInputStream() }) }.isFailure)
            assertEquals(1,server.requestCount)
            server.reply("""{"uploadId":"$id","chunks":1,"chunkSize":$GROUP_CHUNK_BYTES}""")
            server.reply("""{"index":0,"size":2}""")
            assertTrue(runCatching { api.upload("x", 2, { "abc".byteInputStream() }) }.isFailure)
            assertEquals(3,server.requestCount)
            server.reply("""{"uploadId":"$id","chunks":1,"chunkSize":$GROUP_CHUNK_BYTES}""")
            server.reply("""{"index":0,"size":1}""")
            assertTrue(runCatching { api.upload("x", 2, { "ab".byteInputStream() }) }.isFailure)
            assertEquals(5,server.requestCount)
        }
    }

    @Test fun streamDownloadExactSizeNoBearerAndNoExternalTarget() = runBlocking {
        MockWebServer().use { server ->
            server.start()
            val api = GroupFilesApi(me, server.url("/"))
            server.reply("ok")
            val out = ByteArrayOutputStream()
            api.download(file(2), { out })
            assertEquals("ok", out.toString("UTF-8"))
            val req = server.takeRequest()
            assertEquals(link, req.url.encodedPath)
            assertNull(req.headers["Authorization"])
            assertTrue(runCatching { api.download(file(2).copy(url = "https://outside.invalid$link"), { out }) }.isFailure)
            assertTrue(runCatching { api.download(file(2).copy(url = "/api/chat/../../user"), { out }) }.isFailure)
            assertEquals(1,server.requestCount)
            server.reply("bad length")
            var opened = false
            assertTrue(runCatching { api.download(file(2), { opened = true; out }) }.isFailure)
            assertFalse(opened)
        }
    }

    @Test fun cancelAfterFirstPartDoesNotSendComplete() = runBlocking {
        MockWebServer().use { server ->
            server.start()
            val api = GroupFilesApi(me, server.url("/"))
            val size = 7L
            server.reply("""{"uploadId":"$id","chunks":2,"chunkSize":4}""")
            server.reply("""{"index":0,"size":4}""")
            val started = CompletableDeferred<Unit>()
            lateinit var worker: Job
            worker = launch(start = CoroutineStart.LAZY) {
                api.upload("x.bin", size, { ByteArray(size.toInt()).inputStream() }) { n, _ ->
                    if (n > 0) { worker.cancel(); started.complete(Unit) }
                }
            }
            worker.start()
            withTimeout(5_000) { started.await(); worker.join() }
            assertEquals(2, server.requestCount)
        }
    }
}
