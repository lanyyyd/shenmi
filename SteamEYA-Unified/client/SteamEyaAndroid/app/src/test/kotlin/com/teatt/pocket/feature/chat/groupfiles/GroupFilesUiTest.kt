package com.teatt.pocket.feature.chat.groupfiles

import android.app.Application
import androidx.compose.material3.MaterialTheme
import androidx.compose.ui.test.*
import androidx.compose.ui.test.junit4.createComposeRule
import com.teatt.pocket.core.SessionState
import com.teatt.pocket.data.chat.groupfiles.GroupFilesApi
import mockwebserver3.*
import org.junit.Assert.*
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import java.util.concurrent.atomic.AtomicInteger

@RunWith(RobolectricTestRunner::class)
@Config(sdk = [35], application = Application::class, qualifiers = "zh-rCN-w320dp-h640dp-mdpi")
@GraphicsMode(GraphicsMode.Mode.NATIVE)
class GroupFilesUiTest {
    @get:Rule val ui = createComposeRule()
    private fun waitText(value: String) = ui.waitUntil(10_000) {
        org.robolectric.Shadows.shadowOf(android.os.Looper.getMainLooper()).idle()
        ui.onAllNodesWithText(value).fetchSemanticsNodes().isNotEmpty()
    }
    @Test fun libraryAt320FiltersPagesAndNeverDeletesBeforeConfirmation() {
        val removed = AtomicInteger()
        val key = "b".repeat(32)
        fun row(id: Int, owned: Boolean) = """{"id":$id,"name":"示例$id.pdf","size":4,"uploaderName":"示例","canDelete":$owned,"url":"/api/chat/group-files/download/$key"}"""
        MockWebServer().use { s ->
            s.dispatcher = object : Dispatcher() {
                override fun dispatch(request: RecordedRequest): MockResponse {
                    if (request.method == "DELETE") {
                        removed.incrementAndGet()
                        return MockResponse.Builder().code(403).body("""{"ok":false,"error":"权限已变更"}""").build()
                    }
                    val first = request.url.queryParameter("offset") == "0"
                    val empty = !request.url.queryParameter("keyword").isNullOrBlank()
                    val body = if (empty) """{"files":[],"nextOffset":0,"hasMore":false}""" else if (first)
                        """{"files":[${row(10,false)}],"nextOffset":1,"hasMore":true}"""
                        else """{"files":[${row(9,true)}],"nextOffset":2,"hasMore":false}"""
                    return MockResponse.Builder().body(body).build()
                }
            }
            s.start()
            val account = SessionState("local-fixture", 11)
            val api = GroupFilesApi(account, s.url("/"))
            ui.setContent { MaterialTheme { GroupFilesDialog(account,api) {} } }
            waitText("示例10.pdf")
            ui.onNodeWithText("删除").assertDoesNotExist()
            ui.onNodeWithText("加载更多").performClick()
            waitText("示例9.pdf")
            ui.onNodeWithText("删除").performClick()
            ui.onNodeWithText("取消").performClick()
            assertEquals(0, removed.get())
            ui.onNodeWithText("删除").performClick()
            ui.onNodeWithText("确认删除").performClick()
            waitText("权限已变更")
            ui.onNodeWithText("示例9.pdf").assertExists()
            assertEquals(1, removed.get())
            ui.onNode(hasSetTextAction()).performTextInput("不存在")
            waitText("没有找到匹配的文件。")
            ui.onNodeWithText("示例10.pdf").assertDoesNotExist()
        }
    }
}
