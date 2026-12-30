package com.teatt.pocket.feature.chat

import android.app.Application
import android.os.Looper
import androidx.compose.foundation.layout.*
import androidx.compose.material3.Surface
import androidx.compose.runtime.*
import androidx.compose.ui.Modifier
import androidx.compose.ui.test.*
import androidx.compose.ui.test.junit4.createComposeRule
import com.teatt.pocket.core.*
import com.teatt.pocket.data.*
import com.teatt.pocket.data.chat.*
import com.teatt.pocket.ui.PocketTheme
import kotlinx.coroutines.*
import okhttp3.Response
import okhttp3.WebSocket
import okhttp3.WebSocketListener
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
import java.util.UUID
import java.util.concurrent.CountDownLatch
import java.util.concurrent.TimeUnit

/** Real Compose at 320dp + the local Go gateway + real WebSocket, fresh temporary accounts.
 * EAT_TEST_GO=/absolute/path/to/gateway ./gradlew :app:testDebugUnitTest --tests '*EatInviteChatUiTest' */
@RunWith(RobolectricTestRunner::class)
@Config(sdk=[35],application=Application::class,qualifiers="zh-rCN-w320dp-h720dp-xxhdpi")
@GraphicsMode(GraphicsMode.Mode.NATIVE)
class EatInviteChatUiTest {
    @get:Rule val screen=createComposeRule()
    private fun waitUi(test:()->Boolean) {
        screen.waitUntil(15000){shadowOf(Looper.getMainLooper()).idleFor(java.time.Duration.ofMillis(24));test()}
    }
    @Test fun receivesRealWsCardJoinsLeavesAndSearchesPrivateInviteAt320dp() {
        val gateway=System.getenv("EAT_TEST_GO")
        Assume.assumeTrue("set EAT_TEST_GO to an actual local gateway binary",!gateway.isNullOrBlank())
        val dir=Files.createTempDirectory("native-chat-invite").toFile()
        val port=ServerSocket(0).use{it.localPort}
        val base="http://127.0.0.1:$port"
        val server=ProcessBuilder(gateway,"-addr","127.0.0.1:$port").directory(dir)
            .redirectErrorStream(true).redirectOutput(dir.resolve("gateway.log")).apply{
                environment()["EYA_DATA_DIR"]=dir.path;environment()["EYA_DB_PATH"]=dir.resolve("test.db").path
                environment()["EYA_SECRET_KEY"]=UUID.randomUUID().toString();environment()["EYA_ADMIN_PASSWORD"]=UUID.randomUUID().toString()
                environment()["EYA_INVITE_REQUIRED"]="0";environment()["HTTP_PROXY"]="http://127.0.0.1:1";environment()["HTTPS_PROXY"]="http://127.0.0.1:1"
                environment()["NO_PROXY"]="localhost,127.0.0.1"
            }.start()
        var model: ChatModel?=null;var ownerSocket:WebSocket?=null
        Api.useLocalGatewayForTests(base)
        try {
            val actors=runBlocking{
                withTimeout(12000){while(runCatching{Api.get("/health")}.isFailure)delay(90)}
                listOf("sender","recipient","third").map{AuthApi.register("qa_$it","SyntheticOnly307","同游$it")}
            }
            val (a,b,c)=actors
            fun session(x:LoginDto)=SessionState(x.accessToken,x.user.id,x.user.username,x.user.nickname)
            val cm=ChatModel(RuntimeEnvironment.getApplication(),session(b));model=cm
            screen.setContent {
                PocketTheme(false,userId=b.user.id) {
                    Surface(Modifier.fillMaxSize()){
                        DisposableEffect(Unit){cm.start();cm.lifecycle(true);onDispose{cm.close()}}
                        cm.room?.let { key(it){ConversationScreen(cm,it,false)} }
                    }
                }
            }
            waitUi{cm.connection==Connection.CONNECTED}
            screen.runOnIdle{cm.open(HALL)}
            waitUi{!cm.historyLoading && cm.room==HALL}
            val group=runBlocking{EatInvites.create(a.accessToken,"food","饭团",null,null,"test-native-group-118")}
            waitUi{cm.invites.cards[group.id]?.value?.participantCount==1}
            screen.onNodeWithTag("invite-card-${group.id}").performClick()
            screen.onNodeWithTag("invite-detail").assertExists()
            screen.onNodeWithText("加入一起吃").performScrollTo().performClick()
            waitUi{cm.invites.cards[group.id]?.value?.joined==true}
            assertEquals(2,runBlocking{EatInvites.get(a.accessToken,group.id)}.participantCount)
            runBlocking{EatInvites.join(c.accessToken,group.id)}
            try { waitUi { cm.invites.cards[group.id]?.value?.participantCount == 3 } }
            catch (t: Throwable) {
                val fresh = runBlocking { EatInvites.get(b.accessToken,group.id) }
                throw AssertionError("WS refresh: room=" + cm.room + " connection=" + cm.connection +
                    " foreground=" + cm.foreground + " card=" + cm.invites.cards[group.id] +
                    " serverRevision=" + fresh.revision + " serverCount=" + fresh.participantCount, t)
            }
            screen.onNodeWithText("共 3 人同行").assertExists()
            screen.runOnIdle { cm.lifecycle(false) }
            waitUi { !cm.invites.cards.containsKey(group.id) }
            runBlocking { EatInvites.leave(c.accessToken, group.id) }
            screen.runOnIdle { cm.lifecycle(true) }
            waitUi { cm.invites.cards[group.id]?.value?.participantCount == 2 }
            screen.onNodeWithText("退出同行").performScrollTo().performClick()
            waitUi{cm.invites.cards[group.id]?.value?.joined==false}
            runBlocking{EatInvites.revoke(a.accessToken,group.id)}
            waitUi{cm.invites.cards[group.id]?.status=="revoked"}
            screen.onNodeWithTag("invite-action").assertDoesNotExist()
            screen.onNodeWithText("关闭").performScrollTo().performClick()
            val pm=runBlocking{EatInvites.create(a.accessToken,"drink","青柠茶",null,b.user.id,"test-native-pm-118")}
            val outsider=runBlocking{runCatching{EatInvites.get(c.accessToken,pm.id)}.exceptionOrNull()}
            assertEquals(404,(outsider as? ApiException)?.code)
            screen.runOnIdle{cm.open(pm.room)}
            waitUi{cm.invites.cards[pm.id]?.value?.name=="青柠茶"}
            assertNull(cm.invites.cards[group.id])
            // History search tap jumps to the persisted original (not to a forgeable text link).
            screen.onNodeWithContentDescription("聊天详情").performClick()
            screen.onNodeWithText("查找聊天记录").performClick()
            screen.onNodeWithTag("history-keyword").performTextInput("青柠茶")
            val hit="history-result-"+pm.id
            waitUi{screen.onAllNodesWithTag(hit).fetchSemanticsNodes().isNotEmpty()}
            screen.onNodeWithTag(hit).performClick()
            waitUi{screen.onAllNodesWithTag("history-keyword").fetchSemanticsNodes().isEmpty() && cm.invites.cards[pm.id]?.value?.id==pm.id}
            screen.onNodeWithTag("invite-card-${pm.id}").performClick()
            screen.onNodeWithText("加入一起喝").performScrollTo().performClick()
            waitUi{cm.invites.cards[pm.id]?.value?.joined==true}
            val ready=CountDownLatch(1)
            ownerSocket=Api.http.newWebSocket(ChatApi(session(a)).socketRequest(),object:WebSocketListener(){
                override fun onMessage(webSocket:WebSocket,text:String){if(text.asObject().str("type")=="ready")ready.countDown()}
            })
            assertTrue(ready.await(5,TimeUnit.SECONDS))
            ownerSocket.send("""{"type":"recall","id":${pm.id}}""")
            waitUi{cm.tombstones[pm.id]==true}
            screen.onNodeWithTag("invite-card-${pm.id}").assertDoesNotExist()
            screen.onNodeWithTag("invite-detail").assertDoesNotExist()
            assertNull(cm.invites.cards[pm.id])
            val own = runBlocking { EatInvites.create(b.accessToken,"food","馄饨",null,a.user.id,"test-native-own-119") }
            waitUi { cm.invites.cards[own.id]?.value?.canRevoke == true }
            screen.onNodeWithTag("invite-card-${own.id}").performClick()
            screen.onNodeWithText("退出同行").assertDoesNotExist()
            screen.onNodeWithText("取消这次邀请").performScrollTo().performClick()
            screen.onNodeWithText("保留邀请").performClick()
            assertEquals("open",runBlocking { EatInvites.get(a.accessToken,own.id) }.status)
            screen.onNodeWithText("取消这次邀请").performScrollTo().performClick()
            screen.onNodeWithText("取消邀请").performClick()
            waitUi { cm.invites.cards[own.id]?.status == "revoked" }
            assertEquals("revoked",runBlocking { EatInvites.get(a.accessToken,own.id) }.status)
            assertNull(runBlocking{EatApi.task(b.accessToken)}.task)
        } finally {
            ownerSocket?.cancel();model?.let{screen.runOnIdle{it.leave();it.close()}}
            Api.useLocalGatewayForTests(null);server.destroy();if(!server.waitFor(3,TimeUnit.SECONDS))server.destroyForcibly()
            dir.deleteRecursively()
        }
    }
}
