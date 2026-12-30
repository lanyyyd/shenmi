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
import com.teatt.pocket.core.Api
import kotlinx.serialization.json.*
import mockwebserver3.*
import org.junit.*
import org.junit.Assert.*
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.Shadows.shadowOf
import org.robolectric.annotation.*
import java.util.concurrent.CopyOnWriteArrayList

/** 320dp actual Compose wheel page → picker → ordinary API upload. No WebView or production endpoint. */
@RunWith(RobolectricTestRunner::class)
@Config(sdk=[35],application=Application::class,qualifiers="zh-rCN-w320dp-h690dp-xhdpi")
@GraphicsMode(GraphicsMode.Mode.NATIVE)
class InviteShareUiTest {
    @get:Rule val screen=createComposeRule()
    private val server=MockWebServer()
    private var active by mutableStateOf(true)
    private val writes=CopyOnWriteArrayList<JsonObject>()
    private val mutations=CopyOnWriteArrayList<String>()
    private val seen=CopyOnWriteArrayList<String>()
    @Volatile private var supported=true
    private var failFirst=false
    private fun start(){
        server.dispatcher=object:Dispatcher(){override fun dispatch(r:RecordedRequest):MockResponse{
            val path=r.url.encodedPath;seen.add(path)
            if(r.method!="GET") mutations.add(path)
            val data=when(path){
                "/api/eat/stores" -> """{"ok":true,"stores":[]}"""
                "/api/eat/task" -> """{"ok":true,"task":null}"""
                "/api/eat/wheels" -> """{"ok":true,"wheels":[{"id":1,"kind":"food","name":"今天吃点啥","revision":1,"autoDishes":true},{"id":2,"kind":"drink","name":"今天喝点啥","revision":1,"items":[{"name":"柠檬茶","group":"茶"}]},{"id":3,"kind":"custom","revision":1,"name":"私密名称_不外发","visibility":"private","items":[{"name":"唯一候选","weight":10},{"name":"私密候选_不外发","weight":0}]}],"dishes":[{"id":17,"name":"芝麻面","storeName":"小食店"}]}"""
                "/api/eat/invites/capabilities"->if(supported) """{"available":true,"version":1,"ttlSeconds":86400}""" else return MockResponse.Builder().code(404).body("404 page not found").build()
                "/api/eat/wheel-members"-> """{"ok":true,"members":[{"id":4,"username":"alice_04","nickname":"小白"},{"id":8,"username":"bob_08","nickname":"小白"}]}"""
                "/api/eat/invites"->{
                    val body=Json.parseToJsonElement(r.body!!.utf8()).jsonObject
                    writes.add(body)
                    if(failFirst && writes.size==1) return MockResponse.Builder().code(503).body("""{"error":"暂时不可用"}""").build()
                    val to=body["toId"]?.jsonPrimitive?.intOrNull
                    """{"ok":true,"invite":{"id":42,"messageId":42,"room":"${if(to==null)"group" else "p:1:$to"}","kind":${body["kind"]},"name":${body["name"]},"toId":${to?:"null"},"status":"open","joined":true,"canRevoke":true}}"""
                }
                else -> return MockResponse.Builder().code(404).build()
            }
            return MockResponse.Builder().body(data).build()
        }}
        server.start();Api.useLocalGatewayForTests(server.url("/").toString())
        screen.setContent{MaterialTheme{Surface(Modifier.fillMaxSize()){ EatScreen("fixture",active=active) }}}
        screen.onNodeWithText("转盘").performClick()
        waitText("开始转盘")
    }
    @After fun close(){screen.runOnIdle{active=false};Api.useLocalGatewayForTests(null);server.close()}
    private fun waitText(s:String,sub:Boolean=false){
        try{screen.waitUntil(8000){shadowOf(Looper.getMainLooper()).idleFor(java.time.Duration.ofMillis(24));screen.onAllNodesWithText(s,substring=sub).fetchSemanticsNodes().isNotEmpty()}}
        catch(e:Throwable){throw AssertionError("等待 [$s]，请求：$seen，UI："+screen.onAllNodes(isRoot(),useUnmergedTree=true).printToString(maxDepth=20),e)}
    }
    private fun tap(s:String){screen.onNodeWithText(s).performClick()}
    private fun spinShare(){
        screen.onNodeWithText("开始转盘").performScrollTo().performClick()
        waitText("分享到聊天室");screen.onNodeWithTag("open-invite-picker").performScrollTo().performSemanticsAction(SemanticsActions.OnClick)
    }
    @Test fun drinkDirectToSearchResultNeverFallsBackToGroupAndRetryKeepsKey(){
        failFirst=true;start();tap("今天吃点啥 ▾");tap("今天喝点啥");spinShare()
        waitText("群聊大厅 · 发到群聊");tap("取消")
        screen.waitUntil(5000){shadowOf(Looper.getMainLooper()).idleFor(java.time.Duration.ofMillis(24));screen.onAllNodesWithText("取消").fetchSemanticsNodes().isEmpty()};assertTrue(writes.isEmpty())
        screen.onNodeWithTag("open-invite-picker").performScrollTo().performSemanticsAction(SemanticsActions.OnClick)
        waitText("群聊大厅 · 发到群聊");screen.onNodeWithTag("invite-member-query").performTextInput("bob_08")
        waitText("@bob_08");screen.onNodeWithTag("invite-dest-8").performClick()
        waitText("重试原会话");assertEquals(8,writes.single()["toId"]!!.jsonPrimitive.int)
        screen.onNodeWithTag("invite-dest-group").assertDoesNotExist()
        tap("重试原会话");waitText("邀请已发送至@bob_08")
        assertEquals(2,writes.size);assertEquals(writes[0],writes[1])
        assertEquals("drink",writes[0]["kind"]!!.jsonPrimitive.content)
        assertEquals(setOf("kind","name","clientMessageId","toId"),writes[0].keys)
        assertEquals(listOf("/api/eat/invites","/api/eat/invites"),mutations)
    }
    @Test fun linkedFoodGroupSendsResultNotTaskWithoutExtraConfirmation(){
        start();spinShare();waitText("群聊大厅 · 发到群聊");tap("群聊大厅 · 发到群聊")
        waitText("邀请已发送至群聊大厅")
        val req=writes.single();assertEquals(17,req["dishId"]!!.jsonPrimitive.int)
        assertEquals("food",req["kind"]!!.jsonPrimitive.content);assertNull(req["toId"])
        assertEquals(listOf("/api/eat/invites"),mutations)
    }
    @Test fun privateWheelSharesOnlyTheChosenNameAndSelectedAction(){
        start();tap("今天吃点啥 ▾");tap("私密名称_不外发");spinShare();waitText("一起喝");tap("一起喝");tap("群聊大厅 · 发到群聊")
        waitText("邀请已发送至群聊大厅")
        val req=writes.single();assertEquals("drink",req["kind"]!!.jsonPrimitive.content)
        assertEquals("唯一候选",req["name"]!!.jsonPrimitive.content)
        assertEquals(setOf("kind","name","clientMessageId"),req.keys)
        assertFalse(req.toString().contains("不外发"))
    }
    @Test fun oldGatewayCannotAcceptSelectionAndOriginalWheelStillWorks(){
        supported=false
        start();spinShare()
        try {waitText("当前网关不支持聊天室邀请",true)} catch(e:Throwable){
            throw AssertionError("请求：$seen，页面："+screen.onAllNodes(isRoot()).printToString(),e)
        }
        screen.onNodeWithTag("invite-dest-group").assertDoesNotExist()
        tap("取消");waitText("再抽一次");assertTrue(mutations.isEmpty())
    }
}
