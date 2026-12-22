package com.teatt.pocket.feature.chat

import android.app.Application
import com.teatt.pocket.core.ApiException
import com.teatt.pocket.core.SessionState
import com.teatt.pocket.data.chat.*
import com.teatt.pocket.data.chat.local.ChatStore
import kotlinx.coroutines.runBlocking
import mockwebserver3.MockResponse
import mockwebserver3.MockWebServer
import org.junit.Assert.*
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.RuntimeEnvironment
import org.robolectric.annotation.Config
import java.io.File

@RunWith(RobolectricTestRunner::class)
@Config(sdk = [35], application = Application::class)
class ChatSyncTest {
    private val account = SessionState("local", 11, "test")
    private fun message(id: Int) =
        """{"room":"group","id":$id,"fromId":12,"content":"test-$id","type":"text","createdAt":$id}"""
    private fun MockWebServer.json(body: String) = enqueue(MockResponse.Builder().body(body).build())

    @Test fun reconnectRestartsAtLastCompletePageAndAppliesRecall() = runBlocking {
        MockWebServer().use { server ->
            server.start()
            val store = ChatStore(RuntimeEnvironment.getApplication(), 11)
            val api = ChatApi(account, server.url("/"))
            val sync = ChatSync(11, api, store, { page, cursor -> store.insert(page, cursor) }, store::recall, {})
            val snapshot = """{"messages":[${message(202)}],"maxId":202,"recallCursor":1}"""
            store.insert(listOf(ChatMessage.parse(message(1).asObject())), mapOf("since" to 1L, "recall" to 0L))
            server.json(snapshot)
            server.json("""{"messages":[${(2..201).joinToString(",") { message(it) }}]}""")
            server.enqueue(MockResponse.Builder().code(503).body("{}").build())
            val failure = runCatching { sync.update(true) }.exceptionOrNull()
            assertTrue(failure is ApiException)
            assertEquals(201L, store.since("since"))
            assertEquals(0L, store.since("recall"))
            server.json(snapshot)
            server.json("""{"messages":[${message(202)}]}""")
            server.json("""{"ids":[199],"cursor":1}""")
            sync.update(true)
            val requests = List(6) { server.takeRequest().url }
            assertEquals("201", requests[4].queryParameter("since"))
            assertEquals("0", requests[5].queryParameter("since"))
            assertEquals(202L, store.since("since"))
            assertEquals(1L, store.since("recall"))
            assertTrue(store.recent(HALL).single { it.id == 199L }.recalled)
            assertEquals(1, store.recent(HALL).count { it.id == 202L })
            store.finish()
        }
    }

    @Test fun dualCursorsUploadsAndOneShotTransaction() = runBlocking {
        MockWebServer().use { server ->
            server.start()
            val api = ChatApi(account, server.url("/"))
            server.json("""{"messages":[]}""")
            api.history(HALL, before = ReadPosition(5678, 123))
            val page = server.takeRequest().url
            assertEquals("5678", page.queryParameter("before_ts"))
            assertEquals("123", page.queryParameter("before"))
            val file = File(RuntimeEnvironment.getApplication().cacheDir, "sample.txt")
            file.writeText("chat fixture")
            server.json("""{"url":"/uploads/item.txt","name":"样本.txt","size":12}""")
            var percent = 0
            val response = api.upload(UploadSource(file, "样本.txt", "text/plain"), false) { percent = it }
            val upload = server.takeRequest()
            assertEquals(100, percent)
            assertEquals("/api/upload", upload.url.encodedPath)
            assertTrue(upload.body!!.utf8().contains("chat fixture"))
            assertEquals("/uploads/item.txt", response.str("url"))
            server.enqueue(MockResponse.Builder().code(503).addHeader("Retry-After", "0").body("{}").build())
            server.json("""{"ok":true}""")
            val result = runCatching { api.post("/api/redpacket/send") }
            assertTrue(result.isFailure)
            assertEquals(3, server.requestCount)
        }
    }
}
