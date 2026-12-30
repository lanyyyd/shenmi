package com.teatt.pocket.feature.eat

import android.app.Application
import android.os.Looper
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Modifier
import androidx.compose.ui.semantics.SemanticsActions
import androidx.compose.ui.test.*
import androidx.compose.ui.test.junit4.createComposeRule
import com.teatt.pocket.core.*
import com.teatt.pocket.data.*
import kotlinx.coroutines.*
import kotlinx.serialization.json.*
import org.junit.*
import org.junit.Assert.*
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.Shadows.shadowOf
import org.robolectric.annotation.*
import java.net.ServerSocket
import java.nio.file.Files
import java.util.UUID

/** Full native sending entrypoint → real Go transaction → authenticated recipient history and join, at 320dp. */
@RunWith(RobolectricTestRunner::class)
@Config(sdk=[35],application=Application::class,qualifiers="zh-rCN-w320dp-h690dp-xhdpi")
@GraphicsMode(GraphicsMode.Mode.NATIVE)
class InviteWheelLiveUiTest {
    @get:Rule val ui=createComposeRule()
    private fun waitForText(s:String){try{ui.waitUntil(8000){
        shadowOf(Looper.getMainLooper()).idleFor(java.time.Duration.ofMillis(24))
        ui.onAllNodesWithText(s).fetchSemanticsNodes().isNotEmpty()
    }} catch(e:Throwable){throw AssertionError("等待 [$s]，UI："+ui.onAllNodes(isRoot(),useUnmergedTree=true).printToString(maxDepth=20),e)}}

    @Test fun realDrawSharesDirectlyIntoCorrectPrivateHistory() {
        val gateway=System.getenv("EAT_TEST_GO");Assume.assumeTrue(!gateway.isNullOrBlank())
        val dir=Files.createTempDirectory("native-wheel-real-invite").toFile()
        val port=ServerSocket(0).use{it.localPort};val base="http://127.0.0.1:$port"
        val server=ProcessBuilder(gateway,"-addr","127.0.0.1:$port").directory(dir).redirectErrorStream(true)
            .redirectOutput(dir.resolve("gateway.log")).apply{
                environment()["EYA_DATA_DIR"]=dir.path;environment()["EYA_DB_PATH"]=dir.resolve("test.db").path
                environment()["EYA_SECRET_KEY"]=UUID.randomUUID().toString();environment()["EYA_ADMIN_PASSWORD"]=UUID.randomUUID().toString()
                environment()["EYA_INVITE_REQUIRED"]="0";environment()["HTTP_PROXY"]="http://127.0.0.1:1";environment()["HTTPS_PROXY"]="http://127.0.0.1:1"
                environment()["NO_PROXY"]="localhost,127.0.0.1"
            }.start()
        var mounted by mutableStateOf(true)
        Api.useLocalGatewayForTests(base)
        try {
            val(a,b,c)=runBlocking {
                withTimeout(12000){while(runCatching{Api.get("/health")}.isFailure)delay(80)}
                listOf("a","b","c").map{AuthApi.register("share_$it","synthetic-48310","测试成员")}
            }
            val selected="茉莉花茶"
            runBlocking{
                val drink=EatWheels.list(a.accessToken).wheels.single{it.kind=="drink"}
                EatWheels.save(a.accessToken, drink.copy(items=listOf(WheelItem(selected,group="茶"))))
            }
            ui.setContent { if(mounted) MaterialTheme{Surface(Modifier.fillMaxSize()){EatScreen(a.accessToken)}} }
            ui.onNodeWithText("转盘").performClick();waitForText("今天吃点啥 ▾")
            ui.onNodeWithText("今天吃点啥 ▾").performClick();ui.onNodeWithText("今天喝点啥").performClick()
            ui.onNodeWithText("开始转盘").performScrollTo().performClick()
            waitForText("分享到聊天室");ui.onNodeWithTag("open-invite-picker").performScrollTo().performSemanticsAction(SemanticsActions.OnClick)
            waitForText("群聊大厅 · 发到群聊");ui.onNodeWithTag("invite-member-query").performTextInput("share_b")
            waitForText("@share_b");ui.onNodeWithTag("invite-dest-${b.user.id}").performClick()
            waitForText("邀请已发送至@share_b")
            runBlocking{
                val room="pm:${minOf(a.user.id,b.user.id)}:${maxOf(a.user.id,b.user.id)}"
                val hist=Api.format.parseToJsonElement(Api.get("/api/history",b.accessToken,mapOf("room" to room))).jsonObject["messages"]!!.jsonArray
                val invite=hist.single().jsonObject
                assertEquals("text",invite["type"]!!.jsonPrimitive.content)
                assertTrue(invite["content"]!!.jsonPrimitive.content.contains(selected))
                val id=invite["eatInviteId"]!!.jsonPrimitive.long
                val original=EatInvites.get(b.accessToken,id)
                assertEquals(selected,original.name);assertEquals("drink",original.kind);assertEquals(b.user.id,original.toId)
                assertEquals(room,original.room);assertFalse(original.joined)
                val outsider=runCatching{EatInvites.get(c.accessToken,id)}.exceptionOrNull()
                assertEquals(404,(outsider as? ApiException)?.code)
                assertEquals(2,EatInvites.join(b.accessToken,id).participantCount);assertEquals(2,EatInvites.get(a.accessToken,id).participantCount)
                for(t in listOf(a.accessToken,b.accessToken,c.accessToken)) assertNull(EatApi.task(t).task)
            }
        } finally {
            ui.runOnIdle{mounted=false};ui.waitForIdle()
            Api.useLocalGatewayForTests(null);server.destroy();server.waitFor();dir.deleteRecursively()
        }
    }
}
