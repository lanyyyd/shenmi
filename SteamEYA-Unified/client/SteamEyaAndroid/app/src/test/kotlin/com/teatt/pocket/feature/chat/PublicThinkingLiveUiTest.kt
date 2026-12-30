package com.teatt.pocket.feature.chat

import android.app.Application
import android.os.Looper
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.material3.Surface
import androidx.compose.runtime.*
import androidx.compose.ui.Modifier
import androidx.compose.ui.test.*
import androidx.compose.ui.test.junit4.createComposeRule
import com.teatt.pocket.core.*
import com.teatt.pocket.data.AuthApi
import com.teatt.pocket.data.chat.*
import com.teatt.pocket.ui.PocketTheme
import kotlinx.coroutines.*
import kotlinx.serialization.json.*
import mockwebserver3.*
import okio.BufferedSink
import okhttp3.WebSocket
import okhttp3.WebSocketListener
import java.util.concurrent.CopyOnWriteArrayList
import org.junit.*
import org.junit.Assert.*
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.RuntimeEnvironment
import org.robolectric.Shadows.shadowOf
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import java.net.ServerSocket
import java.nio.file.Files
import java.time.Duration
import java.util.UUID
import java.util.concurrent.CountDownLatch
import java.util.concurrent.TimeUnit

/** Native chat entry point and real Go WS/REST/SQLite. Only the model provider is a local fixture. */
@RunWith(RobolectricTestRunner::class)
@Config(sdk=[35], application=Application::class, qualifiers="zh-rCN-w320dp-h720dp-xhdpi")
@GraphicsMode(GraphicsMode.Mode.NATIVE)
class PublicThinkingLiveUiTest {
    @get:Rule val screen = createComposeRule()
    private fun until(f:()->Boolean) { screen.waitUntil(20000){shadowOf(Looper.getMainLooper()).idleFor(Duration.ofMillis(30)); f()} }
    @Test fun longLiveSummaryKeepsTheReadersPageAt320dp() {
        val cm = ChatModel(RuntimeEnvironment.getApplication(),SessionState("only-local",51,"reader","读者"))
        val room = privateRoom(51,52)
        val page1 = "甲".repeat(480)
        val page2 = "乙".repeat(480)
        val page3 = "丙".repeat(480)
        var item by mutableStateOf(ChatMessage(room,52,"小火人",1,streamId="read-pos",
            thinking=PublicThinking(page1,status="streaming")))
        screen.setContent { PocketTheme(false,userId=51) { ThinkingCard(cm,item) } }
        try {
            screen.onNodeWithText(page1).assertExists()
            screen.runOnIdle { item=item.copy(thinking=PublicThinking(page1+page2,status="streaming")) }
            screen.onNodeWithText("1/2").assertExists()
            screen.onNodeWithText(page1).assertExists()
            screen.onNodeWithText("下一页").performClick()
            screen.onNodeWithText(page2).assertExists()
            screen.runOnIdle { item=item.copy(thinking=PublicThinking(page1+page2+page3,status="streaming")) }
            screen.onNodeWithText("2/3").assertExists()
            screen.onNodeWithTag("thinking-toggle-read-pos").performClick()
            screen.onNodeWithTag("thinking-toggle-read-pos").performClick()
            screen.runOnIdle { item=item.copy(id=10,content="正式回复",thinking=PublicThinking(page1+page2+page3,12000,true)) }
            screen.onNodeWithText("已思考 12 秒").assertExists()
            screen.onNodeWithText(page2).assertExists()
            screen.onNodeWithText("已达摘要长度上限").assertExists()
        } finally { screen.runOnIdle { cm.close() } }
    }
    @Test fun livePrivateSummaryThenOneHistoricalAnswerAt320dp() {
        val gateway = System.getenv("THINKING_TEST_GO")
        Assume.assumeTrue("set THINKING_TEST_GO to the matching local Go gateway binary", !gateway.isNullOrBlank())
        val upstream = MockWebServer()
        val answer = CountDownLatch(1)
        val summary = "已比较候选饮品的糖分与咖啡因。"
        val body = "建议选无糖茶。"
        val prefix = "data: {\"choices\":[{\"delta\":{\"reasoning_summary\":\"" + summary + "\",\"reasoning_content\":\"NOT_FOR_DISPLAY\"}}]}\n\n"
        val suffix = "data: {\"choices\":[{\"delta\":{\"content\":\"" + body + "\"}}]}\n\ndata: [DONE]\n\n"
        upstream.enqueue(MockResponse.Builder().addHeader("Content-Type","text/event-stream").body(object: MockResponseBody {
            override val contentLength:Long = (prefix+suffix).toByteArray().size.toLong()
            override fun writeTo(sink:BufferedSink) {
                sink.writeUtf8(prefix).flush()
                if (answer.await(60,TimeUnit.SECONDS)) sink.writeUtf8(suffix).flush()
            }
        }).build())
        upstream.start()
        val port = ServerSocket(0).use { it.localPort }
        val base = "http://127.0.0.1:$port"
        val dir = Files.createTempDirectory("native-thinking-qa").toFile()
        val secret = UUID.randomUUID().toString()
        val proc = ProcessBuilder(gateway,"-addr","127.0.0.1:$port").directory(dir)
            .redirectErrorStream(true).redirectOutput(dir.resolve("local-gateway.log")).apply {
                environment()["EYA_DATA_DIR"]=dir.path; environment()["EYA_DB_PATH"]=dir.resolve("test.db").path
                environment()["EYA_SECRET_KEY"]=UUID.randomUUID().toString()
                environment()["EYA_ADMIN_USERNAME"]="think_admin";environment()["EYA_ADMIN_PASSWORD"]=secret
                environment()["EYA_INVITE_REQUIRED"]="0"; environment()["HTTP_PROXY"]="http://127.0.0.1:1"
                environment()["HTTPS_PROXY"]="http://127.0.0.1:1";environment()["NO_PROXY"]="localhost,127.0.0.1"
            }.start()
        Api.useLocalGatewayForTests(base)
        var model: ChatModel?=null; var observer:WebSocket?=null; var reconnected:WebSocket?=null
        try {
            val (user,bot) = runBlocking {
                withTimeout(15000){ while (runCatching{Api.get("/health")}.isFailure) delay(75) }
                val admin = AuthApi.login("think_admin",secret)
                Api.postJson("/api/admin/ai-config",buildJsonObject {
                    put("enabled",true);put("base_url",upstream.url("/v1").toString());put("api_key","qa-local")
                    put("model","qa-summary");put("cooldown_sec",0);put("active_speak",false)
                    put("thinking_display_enabled",true);put("thinking_group_enabled",true)
                }.toString(),admin.accessToken)
                val user = AuthApi.register("user_think","OnlyLocalTest9","饮品测试")
                user to Api.get("/api/ai/config",user.accessToken).asObject().int("userId")
            }
            assertTrue(bot > 0)
            val cm = ChatModel(RuntimeEnvironment.getApplication(),SessionState(user.accessToken,user.user.id,user.user.username,user.user.nickname))
            model=cm
            val room = privateRoom(cm.me, bot)
            val other = runBlocking { AuthApi.register("observer_think","OnlyLocalTest9","旁观") }
            val seen = CopyOnWriteArrayList<JsonObject>()
            val observerSession = SessionState(other.accessToken,other.user.id,other.user.username,other.user.nickname)
            observer = Api.http.newWebSocket(ChatApi(observerSession).socketRequest(), object:WebSocketListener(){
                override fun onMessage(webSocket:WebSocket, text:String) { seen.add(text.asObject()) }
            })
            until { seen.any { it.str("type")=="ready" } }
            screen.setContent { PocketTheme(false,userId=cm.me) { Surface(Modifier.fillMaxSize()){
                DisposableEffect(cm){cm.start();cm.lifecycle(true);onDispose{cm.close()}}
                cm.room?.let { key(it) { ConversationScreen(cm,it,false) } }
            }} }
            until { cm.connection == Connection.CONNECTED }
            screen.runOnIdle { cm.open(room) }
            until { cm.room == room && !cm.historyLoading }
            screen.onNode(hasSetTextAction()).performTextInput("请推荐一款饮料")
            screen.onNodeWithText("发送").performClick()
            until { cm.streams.values.any { it.room == room && it.thinking?.text == summary } }
            val live = cm.streams.values.single { it.room == room }
            val toggle = "thinking-toggle-"+live.streamId
            screen.onNodeWithText(summary).assertExists()
            val snapshots=CopyOnWriteArrayList<JsonObject>()
            reconnected=Api.http.newWebSocket(cm.api.socketRequest(),object:WebSocketListener(){
                override fun onMessage(webSocket:WebSocket,text:String){ snapshots.add(text.asObject()) }
            })
            until { snapshots.any { it.str("phase")=="snapshot" && it.str("streamId")==live.streamId } }
            val snap=snapshots.first { it.str("phase")=="snapshot" }
            assertEquals(summary,snap.obj("thinking").str("text"));assertTrue(snap.long("seq")>0)
            assertFalse(seen.any { it.str("streamId")==live.streamId })
            screen.onNodeWithText("NOT_FOR_DISPLAY",substring=true).assertDoesNotExist()
            assertTrue(live.content.isEmpty());assertTrue(live.preview().isEmpty())
            screen.onNodeWithTag(toggle).performClick()
            screen.onNodeWithText(summary).assertDoesNotExist()
            // Return to the room during generation: no lost state or second live bubble.
            screen.runOnIdle { cm.open(HALL) };until { cm.room==HALL && !cm.historyLoading }
            screen.onNodeWithTag(toggle).assertDoesNotExist()
            screen.runOnIdle { cm.open(room) };until { cm.room==room && !cm.historyLoading }
            screen.onNodeWithText(summary).assertDoesNotExist()
            answer.countDown()
            until { cm.streams.isEmpty() && cm.timeline.any{it.room==room && it.content==body && it.thinking?.text==summary} }
            assertEquals(1,cm.timeline.count{it.streamId==live.streamId})
            val final = cm.timeline.single{it.streamId==live.streamId}
            assertEquals(body, final.preview()); assertTrue(final.thinking!!.durationMs >= 0)
            screen.onNodeWithText(body).assertExists()
            screen.onNodeWithTag(toggle).performClick()
            screen.onNodeWithText(summary).assertExists()
            // Use the real history API (as after an app restart) separately from the live bubble.
            val historical=runBlocking { cm.api.get("/api/history",mapOf("room" to room)).messages().single{it.id==final.id} }
            assertEquals(final.thinking,historical.thinking); assertEquals(body,historical.content)
            assertEquals(final.streamId,historical.streamId)
            screen.runOnIdle { cm.open(room,final.id) };until { !cm.historyLoading && cm.timeline.any{it.id==final.id} }
            screen.onNodeWithTag(toggle).assertExists()
            // A second account receives the group card, never the earlier private stream or summary.
            val groupSummary="已比较可同时点单的无糖饮料。"
            val groupBody="大家可以一起点乌龙茶。"
            upstream.enqueue(MockResponse.Builder().addHeader("Content-Type","application/json").body(
                """{"choices":[{"message":{"reasoning_summary":"$groupSummary","content":"$groupBody"}}]}""").build())
            screen.runOnIdle { cm.open(HALL) }
            until { cm.room==HALL && !cm.historyLoading }
            screen.runOnIdle {
                cm.edit(HALL,Draft().mention(bot.toString(),"小火人").let { it.edit(it.text+"推荐一杯茶") })
                cm.sendText(HALL)
            }
            until { cm.timeline.any{it.room==HALL && it.content==groupBody} }
            val gm=cm.timeline.single{it.room==HALL && it.content==groupBody}
            until { seen.any { it.str("type")=="chat" && it.str("content")==groupBody } }
            assertFalse(seen.any{ it.str("streamId")==live.streamId || it.obj("thinking").str("text")==summary })
            assertEquals(groupSummary,gm.thinking!!.text)
            screen.onNodeWithText(groupSummary).assertDoesNotExist()
            screen.onNodeWithTag("thinking-toggle-"+gm.streamId).performClick()
            screen.onNodeWithText(groupSummary).assertExists()
        } finally {
            answer.countDown();observer?.cancel();reconnected?.cancel(); model?.let { screen.runOnIdle { it.leave(); it.close() } }
            upstream.close();Api.useLocalGatewayForTests(null);proc.destroy()
            if (!proc.waitFor(3,TimeUnit.SECONDS))proc.destroyForcibly();dir.deleteRecursively()
        }
    }
}
