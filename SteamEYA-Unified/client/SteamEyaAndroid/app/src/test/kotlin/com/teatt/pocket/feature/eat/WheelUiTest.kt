package com.teatt.pocket.feature.eat

import android.app.Application
import android.os.Looper
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Modifier
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.ui.test.*
import androidx.compose.ui.semantics.SemanticsActions
import androidx.compose.ui.test.junit4.createComposeRule
import com.teatt.pocket.core.Api
import mockwebserver3.*
import org.junit.*
import org.junit.Assert.*
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.Shadows.shadowOf
import org.robolectric.annotation.*
import java.util.concurrent.CopyOnWriteArrayList

/** Actual native entry → 转盘, loopback responses, 320dp screen (not WebView). */
@RunWith(RobolectricTestRunner::class)
@Config(sdk=[35],application=Application::class,qualifiers="zh-rCN-w320dp-h690dp-xhdpi")
@GraphicsMode(GraphicsMode.Mode.NATIVE)
class WheelUiTest {
    @get:Rule val screen=createComposeRule()
    private val server=MockWebServer()
    private val calls=CopyOnWriteArrayList<String>()
    private var active by mutableStateOf(true)
    @Volatile private var old=false
    @Volatile private var revision=1
    private fun load() {
        server.dispatcher=object:Dispatcher(){override fun dispatch(request:RecordedRequest):MockResponse{
            val path=request.url.encodedPath
            calls.add("${request.method} $path")
            val data=when(path){
                "/api/eat/stores" -> """{"ok":true,"stores":[]}"""
                "/api/eat/task" -> """{"ok":true,"task":null,"overridden":false}"""
                "/api/eat/wheels" -> if(old) return MockResponse.Builder().code(404).body("Not Found").build() else
                    """{"ok":true,"wheels":[{"id":1,"kind":"food","name":"今天吃点啥","revision":1,"editable":true,"autoDishes":true,"visibility":"public","items":[]},{"id":2,"kind":"drink","name":"今天喝点啥","revision":$revision,"editable":true,"visibility":"public","items":[{"name":"白开水","group":"日常"}]},{"id":3,"kind":"custom","name":"朋友的轮盘","ownerName":"alice","editable":false,"revision":1,"items":[{"name":"保留","weight":4},{"name":"暂停","weight":0}]}],"dishes":[{"id":1,"name":"面","storeName":"本地店"}]}"""
                "/api/eat/candidate" -> """{"candidate":{"dishId":1,"dishName":"面","storeName":"本地店"}}"""
                "/api/eat/task/confirm" -> """{"ok":true,"task":{"id":4,"dishId":1,"dishName":"面"}}"""
                else-> return MockResponse.Builder().code(404).build()
            }
            return MockResponse.Builder().body(data).build()
        }}
        server.start();Api.useLocalGatewayForTests(server.url("/").toString())
        screen.setContent{ MaterialTheme{ Surface(Modifier.fillMaxSize()) { EatScreen("fake",active=active) } } }
        screen.onNodeWithText("转盘").performClick()
    }
    @After fun close(){ screen.runOnIdle {active=false};Api.useLocalGatewayForTests(null);server.close() }
    private fun waitText(text:String,substring:Boolean=false){
        try {
            screen.waitUntil(15_000){shadowOf(Looper.getMainLooper()).idleFor(java.time.Duration.ofMillis(24));screen.onAllNodesWithText(text,substring=substring).fetchSemanticsNodes().isNotEmpty()}
        } catch(e:Throwable) {
            throw AssertionError("等待 [$text]，UI："+screen.onAllNodes(isRoot(),useUnmergedTree=true).printToString(maxDepth=20),e)
        }
    }
    private fun tap(s:String){screen.onNodeWithText(s).performClick()}
    @Test fun restaurantRequiresActualConfirmationAndNoWriteOnCancel(){
        load();waitText("开始转盘");screen.onNodeWithText("开始转盘").performScrollTo().performClick()
        waitText("选择用餐范围并确认");tap("选择用餐范围并确认");waitText("确认用餐")
        assertTrue(calls.contains("GET /api/eat/candidate"));assertFalse(calls.any{it.startsWith("POST")})
        tap("取消");assertFalse(calls.any{it.startsWith("POST")})
        tap("选择用餐范围并确认");waitText("确认用餐");tap("确认用餐")
        screen.waitUntil(10000){calls.count{it=="POST /api/eat/task/confirm"}==1}
        assertFalse(calls.any{it.endsWith("/spin")||it.endsWith("/pick")||it.endsWith("/choose")})
    }
    @Test fun drinkAndViewerWheelAreUsableAt320dpWithoutTaskWrites(){
        load();waitText("今天吃点啥 ▾");tap("今天吃点啥 ▾");tap("今天喝点啥")
        screen.onNodeWithText("开始转盘").performScrollTo().performClick();waitText("就喝这个");tap("就喝这个");waitText("我今天的饮品：白开水（仅本机）")
        screen.onNodeWithText("今天喝点啥 ▾").performScrollTo().performClick()
        tap("朋友的轮盘 · @alice");waitText("朋友的轮盘 ▾");screen.onNodeWithText("编辑").assertDoesNotExist()
        screen.onNodeWithText("开始转盘").performScrollTo().performSemanticsAction(SemanticsActions.OnClick);waitText("抽到：保留");screen.onNodeWithText("查看各项实际概率").performScrollTo().performSemanticsAction(SemanticsActions.OnClick);waitText("暂停   0%")
        assertFalse(calls.any{it.startsWith("POST")})
    }
    @Test fun backgroundDraftSurvivesAndStaleVersionCannotBeSaved(){
        load();waitText("今天吃点啥 ▾");tap("今天吃点啥 ▾");tap("今天喝点啥");tap("编辑")
        screen.onNodeWithTag("wheel-option-0").performTextReplacement("保留草稿")
        screen.runOnIdle{active=false}
        screen.onNodeWithTag("wheel-option-0").assertDoesNotExist()
        revision=2;screen.runOnIdle{active=true}
        waitText("编辑转盘");screen.onNodeWithTag("wheel-option-0").assertTextContains("保留草稿")
        screen.onNodeWithText("保存").assertIsNotEnabled()
        assertFalse(calls.any{it.startsWith("PUT")})
    }
    @Test fun missingWheelContractIsReadOnlyAndNoUnsafeFallback(){
        old=true;load();waitText("服务端暂不支持新版转盘",true)
        screen.onNodeWithText("新建").assertIsNotEnabled();screen.onNodeWithText("开始转盘").assertDoesNotExist()
        tap("重新加载");assertFalse(calls.any{it.startsWith("POST")})
    }
}
