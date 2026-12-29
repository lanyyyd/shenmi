package com.teatt.pocket.feature.chat

import android.app.Application
import android.graphics.Bitmap
import android.graphics.Color
import android.graphics.drawable.ColorDrawable
import coil3.ImageLoader
import coil3.SingletonImageLoader
import coil3.asImage
import coil3.decode.DataSource
import coil3.intercept.Interceptor
import coil3.request.ErrorResult
import coil3.request.SuccessResult
import androidx.compose.animation.core.Animatable
import com.teatt.pocket.feature.profile.AppearanceScreen
import com.teatt.pocket.ui.motion.*
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.material3.Surface
import androidx.compose.runtime.*
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.test.*
import androidx.compose.ui.test.junit4.createComposeRule
import com.teatt.pocket.core.SessionState
import com.teatt.pocket.data.chat.*
import com.teatt.pocket.ui.PocketTheme
import kotlinx.serialization.json.*
import mockwebserver3.Dispatcher
import mockwebserver3.MockResponse
import mockwebserver3.MockWebServer
import mockwebserver3.RecordedRequest
import okhttp3.Response
import okhttp3.WebSocket
import okhttp3.WebSocketListener
import org.junit.*
import org.junit.Assert.*
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.RuntimeEnvironment
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import java.io.File
import java.util.concurrent.CopyOnWriteArrayList
import java.util.concurrent.atomic.AtomicInteger

/** Real Compose, SQLite, REST and WebSocket, entirely on a temporary loopback server. */
@OptIn(coil3.annotation.DelicateCoilApi::class)
@RunWith(RobolectricTestRunner::class)
@Config(sdk = [35], application = Application::class, qualifiers = "zh-rCN-w390dp-h844dp-xxhdpi")
@GraphicsMode(GraphicsMode.Mode.NATIVE)
class ChatUiTest {
    @get:Rule val screen = createComposeRule()
    private val server = MockWebServer()
    private val reads = CopyOnWriteArrayList<String>()
    private val pointWrites = CopyOnWriteArrayList<String>()
    private val sent = CopyOnWriteArrayList<JsonObject>()
    private val id = AtomicInteger(7)
    @Volatile private var dense = false
    private val searches = CopyOnWriteArrayList<okhttp3.HttpUrl>()
    private val aiWrites = CopyOnWriteArrayList<JsonObject>()
    @Volatile private var quizEnabled = false
    private fun aiSettings() = """{"ok":true,"model":"","globalPrompt":"","reasoningEffort":"",
        "models":[{"id":"fixture-small"}],"efforts":[{"value":"","label":"默认"}],"context":{"tokens":20,"limit":100},
        "effectiveModel":"fixture-small","quizEnabled":true,"quizMode":$quizEnabled}"""
    @Volatile private var channel: WebSocket? = null
    private lateinit var model: ChatModel
    private lateinit var fixtureImages: ImageLoader
    private val imageRequests = AtomicInteger()
    private val now = System.currentTimeMillis()
    private var dark by mutableStateOf(false)
    private var covered by mutableStateOf(false)
    private var appearance by mutableStateOf(false)
    private var welfare by mutableStateOf(false)
    private val history = listOf(
        frame(1, 12, "今晚一起玩生存吗？"),
        frame(2, 11, "好呀，几点开？"),
        frame(3, 13, "我来建世界，还是上次的地图。"),
        frame(4, 15, "我也来！"),
        frame(5, 12, "@我 晚上八点，老地方见～", mentions = listOf(11))
    )
    private val privateMessage = frame(6, 12, "太好了，等你上线！", "pm:11:12")
    private val aiMessage = frame(7, 14, "在屋檐挂两盏灯，再铺一条石板路。", "pm:11:14")

    private fun frame(
        mid: Int, sender: Int, content: String, room: String = HALL, mentions: List<Int> = emptyList()
    ) = buildJsonObject {
        put("id", mid)
        put("fromId", sender)
        put("fromName", mapOf(11 to "小陈", 12 to "小雨", 13 to "木木", 14 to "小火人", 15 to "星野")[sender])
        put("fromLevel", 8)
        put("type", "text")
        put("room", room)
        put("content", content)
        put("createdAt", now - (8 - mid) * 32_000L)
        putJsonArray("mentions") { mentions.forEach { add(it) } }
    }

    private val ws = object : WebSocketListener() {
        override fun onOpen(webSocket: WebSocket, response: Response) {
            channel = webSocket
            webSocket.send("""{"type":"ready","userId":11,"chatV2":true}""")
        }
        override fun onMessage(webSocket: WebSocket, text: String) {
            val obj = text.asObject()
            if (obj.str("type") != "chat") return
            sent.add(obj)
            val message = JsonObject(obj + mapOf(
                "id" to JsonPrimitive(id.incrementAndGet()), "room" to JsonPrimitive(HALL),
                "createdAt" to JsonPrimitive(System.currentTimeMillis()), "fromId" to JsonPrimitive(11)
            ))
            // ACK 可能比广播更早到。
            webSocket.send("""{"type":"chat_ack","message":$message}""")
            webSocket.send(message.toString())
        }
    }

    @Before fun boot() {
        server.dispatcher = object : Dispatcher() {
            override fun dispatch(request: RecordedRequest): MockResponse {
                if (request.method == "POST" && request.url.encodedPath.startsWith("/api/points/")) {
                    pointWrites.add(request.url.encodedPath)
                }
                val body = when (request.url.encodedPath) {
                    "/ws" -> return MockResponse.Builder().webSocketUpgrade(ws).build()
                    "/api/ai/config" -> """{"enabled":true,"userId":14,"quizEnabled":true}"""
                    "/api/ai/private/settings" -> {
                        if (request.method == "POST") {
                            val body = request.body?.utf8().orEmpty().asObject()
                            aiWrites.add(body)
                            if ("quizMode" in body) quizEnabled = body.yes("quizMode")
                        }
                        aiSettings()
                    }
                    "/api/ai/quiz/action" -> {
                        aiWrites.add(request.body?.utf8().orEmpty().asObject())
                        """{"ok":true}"""
                    }
                    "/api/search" -> {
                        val u = request.url
                        searches.add(u)
                        if (u.queryParameter("offset") == "1") """{"messages":[${history[1]}],"snapshot":31,"hasMore":false,"nextOffset":2}"""
                        else """{"messages":[${history[0]}],"snapshot":31,"hasMore":true,"nextOffset":1}"""
                    }
                    "/api/auth/me" -> """{"user":{"isAdmin":false}}"""
                    "/api/users" -> """{"users":[
                        {"id":11,"nickname":"小陈","level":8,"online":true},
                        {"id":12,"nickname":"小雨","level":8,"online":true},
                        {"id":13,"nickname":"木木","level":6,"online":true},
                        {"id":14,"nickname":"小火人","isAi":true},
                        {"id":15,"nickname":"星野","level":12}
                    ]}"""
                    "/api/contacts" -> """{"pinned":[14],"aiId":14,"notes":{}}"""
                    "/api/chat/conversations" -> """{"messages":[${history.last()},$privateMessage,$aiMessage],
                        "maxId":7,"recallCursor":0,"unread":{"group":${if (dense) 30 else 3},"pm:11:12":1},"mentionGroup":true}"""
                    "/api/history" -> {
                        val room = request.url.queryParameter("room")
                        val items = when {
                            room == HALL && dense -> (1..50).map { frame(it, 12, "历史消息 $it，测试窄屏消息区域") }
                            room == HALL -> history
                            room == "pm:11:14" -> listOf(aiMessage)
                            else -> listOf(privateMessage)
                        }
                        """{"messages":${JsonArray(items)},"hasMore":false}"""
                    }
                    "/api/unread" -> if (dense) """{"unread":{"group":30}}""" else if (reads.isEmpty()) """{"unread":{"group":3,"pm:11:12":1},"mentionGroup":true}"""
                        else """{"unread":{}}"""
                    "/api/read-state" -> """{"states":[]}"""
                    "/api/read" -> {
                        reads.add(request.body?.utf8().orEmpty())
                        """{"lastReadId":5,"lastReadAt":$now,"unread":{}}"""
                    }
                    "/api/points/signin-week" -> """{"balance":260,"signedToday":false,"streak":3,"days":[]}"""
                    "/api/level/me" -> """{"level":8,"exp":450,"ratio":0.6,"remain":80}"""
                    else -> """{"ok":true}"""
                }
                return MockResponse.Builder().body(body).build()
            }
        }
        server.start()
        // The media navigation test exercises actual Compose shared transitions, not the
        // Android image decoder. A synthetic in-memory image avoids an unrelated
        // Robolectric-native decoder thread outliving its test sandbox (SIGABRT).
        fixtureImages = ImageLoader.Builder(RuntimeEnvironment.getApplication())
            .components {
                add(object : Interceptor {
                    override suspend fun intercept(chain: Interceptor.Chain): coil3.request.ImageResult {
                        if (chain.request.data.toString() != server.url("/sample.png").toString())
                            return ErrorResult(null, chain.request, IllegalArgumentException("Unexpected fixture image"))
                        imageRequests.incrementAndGet()
                        val image = object : ColorDrawable(Color.rgb(78, 112, 160)) {
                            override fun getIntrinsicWidth() = 64
                            override fun getIntrinsicHeight() = 64
                        }.asImage()
                        return SuccessResult(image, chain.request, DataSource.MEMORY)
                    }
                })
            }.build()
        SingletonImageLoader.setUnsafe(fixtureImages)
        val session = SessionState("local", 11, "chen", "小陈", level = 8)
        model = ChatModel(RuntimeEnvironment.getApplication(), session, ChatApi(session, server.url("/")))
        screen.setContent {
            PocketTheme(dark, userId = 11) {
                DisposableEffect(Unit) {
                    model.start()
                    model.lifecycle(true)
                    onDispose { model.close() }
                }
                Surface(Modifier.fillMaxSize()) {
                    Box(Modifier.fillMaxSize()) {
                        ChatHomeScreen(model, model.room == null)
                        model.room?.let { room ->
                            val slide = remember(room) { Animatable(1f) }
                            ConversationScreen(model, room, covered = covered, slide = slide)
                        }
                        if (appearance) AppearanceScreen(false) { appearance = false }
                        if (welfare) WelfareScreen(model) { welfare = false }
                    }
                }
            }
        }
        waitForUi(10_000) { model.directory.people.size == 5 && model.connection == Connection.CONNECTED }
        screen.waitForIdle()
    }

    private fun waitForUi(timeout: Long, ready: () -> Boolean) {
        screen.waitUntil(timeout) {
            org.robolectric.Shadows.shadowOf(android.os.Looper.getMainLooper()).idle()
            ready()
        }
    }

    @After fun clean() {
        screen.runOnIdle { model.leave(); model.close() }
        screen.waitForIdle()
        fixtureImages.shutdown()
        SingletonImageLoader.reset()
        channel?.close(1000, null)
        server.close()
    }

    private fun snapshot(name: String) {
        val directory = System.getProperty("chat.screenshots") ?: return
        File(directory).mkdirs()
        screen.onRoot().captureToImage().asAndroidBitmap().let { bitmap ->
            File(directory, "$name.png").outputStream().use { bitmap.compress(Bitmap.CompressFormat.PNG, 100, it) }
        }
    }

    @Test fun onlyVisibleMessagesAdvanceTheCursor() {
        screen.runOnIdle {
            covered = true
            model.open(HALL)
        }
        waitForUi(10_000) { model.timeline.size == 5 && !model.historyLoading }
        val main = org.robolectric.Shadows.shadowOf(android.os.Looper.getMainLooper())
        main.idleFor(1, java.util.concurrent.TimeUnit.SECONDS)
        assertTrue(reads.isEmpty())
        screen.runOnIdle {
            model.lifecycle(false)
            covered = false
        }
        screen.waitForIdle()
        main.idleFor(1, java.util.concurrent.TimeUnit.SECONDS)
        assertTrue(reads.isEmpty())
        screen.runOnIdle { model.lifecycle(true) }
        screen.waitForIdle()
        waitForUi(10_000) {
            main.idleFor(100, java.util.concurrent.TimeUnit.MILLISECONDS)
            reads.isNotEmpty()
        }
        val read = reads.first().asObject()
        assertEquals(HALL, read.str("room"))
        assertEquals(5L, read.long("lastVisibleMessageId"))
    }

    @Test fun walletShowsRecordsWithoutPosting() {
        screen.runOnIdle { welfare = true }
        waitForUi(10_000) {
            screen.onAllNodes(hasText("今日签到") and isEnabled()).fetchSemanticsNodes().isNotEmpty()
        }
        screen.onNodeWithText("260").assertIsDisplayed()
        screen.onNodeWithText("距离升级还差 80 经验").assertExists()
        screen.onNodeWithText("今日签到").assertIsEnabled()
        screen.onNodeWithText("积分商城").assertExists()
        snapshot("welfare")
        screen.onNodeWithText("我的订单").performClick()
        waitForUi(10_000) { screen.onAllNodesWithText("暂无记录").fetchSemanticsNodes().isNotEmpty() }
        screen.onNodeWithText("我的订单").assertIsDisplayed()
        screen.onNodeWithContentDescription("返回").performClick()
        screen.onNodeWithText("福利中心").assertExists()
        assertTrue(pointWrites.isEmpty())
    }

    @Test fun sendAndAckThenStream() {
        screen.onNodeWithText("消息").assertExists()
        assertTrue(reads.isEmpty())
        snapshot("conversations")
        screen.onNodeWithText("群聊大厅").performClick()
        waitForUi(10_000) { model.timeline.size == 5 && !model.historyLoading }
        screen.waitForIdle()
        snapshot("group")
        screen.onNode(hasSetTextAction()).performTextInput("走吧")
        screen.onNodeWithText("发送").performClick()
        waitForUi(10_000) { model.timeline.any { it.content == "走吧" } && model.queue.items.isEmpty() }
        assertEquals(1, sent.size)
        assertEquals(1, model.timeline.count { it.content == "走吧" })
        assertTrue(sent.single().str("clientMessageId").isNotEmpty())
        channel!!.send("""{"type":"ai_stream","phase":"start","room":"group","fromId":14,"streamId":"a","createdAt":$now}""")
        channel!!.send("""{"type":"ai_stream","phase":"delta","streamId":"a","text":"收到"}""")
        waitForUi(10_000) { model.streams["a"]?.content == "收到" }
        val done = JsonObject(frame(9, 14, "收到") + mapOf("type" to JsonPrimitive("chat"),
            "msgType" to JsonPrimitive("text"), "streamId" to JsonPrimitive("a")))
        channel!!.send(done.toString())
        waitForUi(10_000) { model.streams.isEmpty() && model.timeline.lastOrNull()?.id == 9L }
        assertEquals(1, model.timeline.count { it.content == "收到" })
        screen.runOnIdle { dark = true }
        screen.waitForIdle()
        snapshot("dark")
    }

    @Test @Config(qualifiers = "zh-rCN-w320dp-h640dp-xhdpi")
    fun smallScreenAndDraft() {
        screen.onNodeWithText("群聊大厅").performClick()
        waitForUi(10_000) { model.timeline.size == 5 }
        screen.onNodeWithContentDescription("更多功能").performClick()
        screen.onNodeWithText("红包").assertExists()
        snapshot("tools-small")
        screen.onNodeWithContentDescription("返回").performClick()
        screen.onNode(hasSetTextAction()).performTextInput("稍后再发")
        screen.runOnIdle { model.leave() }
        screen.waitForIdle()
        assertEquals("稍后再发", model.draft(HALL).text)
        assertEquals("", model.draft("pm:11:12").text)
        screen.onNodeWithText("联系人").performClick()
        screen.onNodeWithText("木木").assertExists()
    }

    @Test @Config(qualifiers = "zh-rCN-w320dp-h640dp-xhdpi")
    fun unreadStripAndToolsReserveNonOverlappingSpaceAt320dp() {
        dense = true
        screen.runOnIdle { model.refresh() }
        waitForUi(10_000) { model.unread.counts[HALL] == 30 }
        screen.onNodeWithText("群聊大厅").performClick()
        waitForUi(10_000) { model.timeline.size == 50 && !model.historyLoading }
        screen.onNodeWithContentDescription("更多功能").performClick()
        screen.waitForIdle()
        val strip = screen.onNodeWithTag("unread-strip").fetchSemanticsNode().boundsInRoot
        val area = screen.onNodeWithTag("message-viewport").fetchSemanticsNode().boundsInRoot
        val tools = screen.onNodeWithContentDescription("更多功能").fetchSemanticsNode().boundsInRoot
        assertTrue(strip.height > 0f && area.height > 0f)
        assertTrue("未读条在消息上方", strip.bottom <= area.top + 1f)
        assertTrue("附件工具在消息下方", area.bottom <= tools.top + 1f)
        screen.onNodeWithText("红包").assertIsDisplayed()
    }

    @Test fun historySearchUsesServerSnapshotAndExactMember() {
        screen.onNodeWithText("群聊大厅").performClick()
        waitForUi(10_000) { model.timeline.size == 5 && !model.historyLoading }
        screen.onNodeWithContentDescription("聊天详情").performClick()
        screen.onNodeWithText("查找聊天记录").performClick()
        screen.onNodeWithTag("history-keyword").performTextInput("今晚")
        screen.onNodeWithText("图片和视频").performClick()
        screen.onNodeWithContentDescription("筛选记录").performClick()
        screen.onNodeWithText("选择发送者（按账号精确筛选）").performClick()
        screen.onAllNodesWithText("小雨").onLast().performClick()
        screen.onNodeWithText("完成").performClick()
        waitForUi(10_000) { searches.any { it.queryParameter("sender_id") == "12" && it.queryParameter("type") == "media" && it.queryParameter("q") == "今晚" } }
        waitForUi(10_000) { screen.onAllNodesWithText("查看更多").fetchSemanticsNodes().isNotEmpty() }
        screen.onNodeWithText("查看更多").performClick()
        waitForUi(10_000) { searches.any { it.queryParameter("sender_id") == "12" && it.queryParameter("snapshot") == "31" && it.queryParameter("offset") == "1" } }
        screen.onNodeWithText("清除筛选").performClick()
        screen.onNodeWithTag("history-keyword").assertTextContains("今晚")
    }

    @Test fun privateQuizSettingsAndIndependentRankedStreams() {
        screen.onNodeWithText("小火人").performClick()
        waitForUi(10_000) { model.room == "pm:11:14" && model.ai.data != null }
        screen.onNodeWithContentDescription("聊天详情").performClick()
        screen.onNodeWithText("AI 私聊设置").performClick()
        screen.onNodeWithTag("quiz-toggle").performScrollTo().performClick()
        screen.onNodeWithText("保存设置").performScrollTo().performClick()
        waitForUi(10_000) { aiWrites.any { it.yes("quizMode") } && !model.ai.writing }
        screen.onAllNodesWithContentDescription("返回").onLast().performClick()
        val room = "pm:11:14"
        for (n in 1..3) {
            channel!!.send("""{"type":"ai_stream","phase":"start","room":"$room","fromId":14,"streamId":"s$n","createdAt":$now}""")
            channel!!.send("""{"type":"ai_stream","phase":"delta","streamId":"s$n","text":"【匹配 $n/3】题库答案$n"}""")
        }
        waitForUi(10000) { (1..3).all { model.streams["s$it"]?.content?.contains("题库答案$it") == true } }
        assertEquals(listOf("s1","s2","s3"), model.streams.keys.sortedBy { model.streamOrder[it] })
        channel!!.send("""{"type":"ai_stream","phase":"compress","stage":"start","room":"$room","streamId":"s1"}""")
        waitForUi(10000) { model.compressing["s1"] == room }
        channel!!.send("""{"type":"ai_stream","phase":"compress","stage":"end","room":"$room","streamId":"s1"}""")
        for (n in 1..3) {
            val text = "题库答案$n · " + if (n == 2) "AI 校验失败" else "AI 答案$n"
            val done = JsonObject(frame(n+20, 14, text, room) + mapOf("type" to JsonPrimitive("chat"),
                "msgType" to JsonPrimitive("text"), "streamId" to JsonPrimitive("s$n")))
            channel!!.send(done.toString()); channel!!.send(done.toString())
        }
        waitForUi(10000) { model.timeline.count { it.id in 21L..23L } == 3 && model.streams.isEmpty() }
        assertTrue(model.compressing.isEmpty())
        screen.onNode(hasText("题库答案3 · AI 答案3") and hasAnyAncestor(hasTestTag("message-viewport"))).performClick()
        screen.onNodeWithText("简写这条回答").performClick()
        waitForUi(10000) { aiWrites.any { it.str("action") == "shorten" && it.long("messageId") == 23L } }
    }

    @Test fun configureMotionAndPreviewCustomColor() {
        screen.runOnIdle { appearance = true }
        screen.onNodeWithText("外观与动效").performClick()
        screen.onNodeWithText("90").performScrollTo().performClick()
        screen.waitForIdle()
        snapshot("motion")
        val store = AppearanceStore(RuntimeEnvironment.getApplication(), 11)
        assertEquals(90, store.read().hz)
        screen.onNodeWithText("主题颜色").performScrollTo().performClick()
        screen.onNode(hasSetTextAction()).performTextReplacement("#00G2FF")
        screen.onNodeWithText("应用主题色").assertIsNotEnabled()
        screen.onNode(hasSetTextAction()).performTextReplacement("#2563B8")
        screen.waitForIdle()
        snapshot("palette")
        assertEquals(Rose, store.read().rgb)
        screen.onNodeWithText("应用主题色").performScrollTo().performClick()
        screen.waitForIdle()
        assertEquals(0x2563B8, store.read().rgb)
        screen.onNodeWithText("深色").performScrollTo().performClick()
        screen.onNodeWithText("低性能模式").performScrollTo().performClick()
        screen.waitForIdle()
        assertTrue(store.read().saver)
        assertEquals(2, store.read().night)
        screen.onNodeWithContentDescription("返回").performClick()
        screen.onNodeWithContentDescription("返回").performClick()
        screen.waitForIdle()
        snapshot("custom-dark")
        screen.runOnIdle { appearance = true }
        screen.onNodeWithText("外观与动效").performClick()
        screen.onNodeWithText("重置").performClick()
        screen.onNodeWithText("恢复默认").performClick()
        screen.waitForIdle()
        assertEquals(Appearance(), store.read())
    }

    @Test fun chatBackKeepsTimelineUntilAnimationCompletes() {
        screen.onNodeWithText("群聊大厅").performClick()
        waitForUi(10_000) { model.timeline.size == 5 && !model.historyLoading }
        screen.waitForIdle()
        screen.mainClock.autoAdvance = false
        try {
            screen.onNodeWithContentDescription("返回").performClick()
            screen.mainClock.advanceTimeBy(90)
            assertEquals(HALL, model.room)
            assertEquals(5, model.timeline.size)
            screen.mainClock.advanceTimeBy(350)
        } finally { screen.mainClock.autoAdvance = true }
        waitForUi(5000) { model.room == null }
        assertTrue(model.timeline.isEmpty())
        screen.onNodeWithText("消息").assertIsDisplayed()
    }

    @Test fun previewReturnsToSameConversation() {
        screen.onNodeWithText("群聊大厅").performClick()
        waitForUi(10_000) { model.timeline.size == 5 && !model.historyLoading }
        val image = buildJsonObject {
            put("type","chat"); put("msgType","image"); put("id",18); put("room",HALL)
            put("fromId",12); put("fromName","小雨"); put("createdAt",now)
            put("filePath",server.url("/sample.png").toString()); put("fileName","示例图.png")
        }
        channel!!.send(image.toString())
        waitForUi(10_000) { model.timeline.any { it.id == 18L } && imageRequests.get() >= 1 }
        screen.onNodeWithContentDescription("[图片]").performClick()
        screen.onNodeWithText("示例图.png").assertIsDisplayed()
        screen.onAllNodesWithContentDescription("返回").onLast().performClick()
        screen.waitForIdle()
        screen.onNodeWithText("示例图.png").assertDoesNotExist()
        assertEquals(HALL, model.room)
        assertTrue(model.conversationVisible)
    }
}
