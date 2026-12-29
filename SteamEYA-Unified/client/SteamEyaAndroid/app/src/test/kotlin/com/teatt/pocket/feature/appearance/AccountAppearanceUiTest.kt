package com.teatt.pocket.feature.appearance

import android.app.Application
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.ui.Modifier
import androidx.compose.ui.test.*
import androidx.compose.ui.test.junit4.createComposeRule
import com.teatt.pocket.core.*
import com.teatt.pocket.feature.profile.AppearanceScreen
import com.teatt.pocket.ui.PocketTheme
import kotlinx.coroutines.runBlocking
import kotlinx.serialization.json.*
import mockwebserver3.*
import org.junit.*
import org.junit.Assert.*
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.RuntimeEnvironment
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import java.util.concurrent.CopyOnWriteArrayList
import java.util.concurrent.atomic.AtomicReference

@RunWith(RobolectricTestRunner::class)
@Config(sdk = [35], application = Application::class, qualifiers = "zh-rCN-w320dp-h640dp-mdpi")
@GraphicsMode(GraphicsMode.Mode.NATIVE)
class AccountAppearanceUiTest {
    @get:Rule val ui = createComposeRule()
    private val server = MockWebServer()
    private val writes = CopyOnWriteArrayList<JsonObject>()
    private val settings = AtomicReference(Json.parseToJsonElement("""{"future":{"keep":7},"theme":"Dark","uiColorAnimated":true}""").jsonObject)
    @Before fun setup() {
        server.dispatcher = object : Dispatcher() {
            override fun dispatch(request: RecordedRequest): MockResponse {
                if (request.url.encodedPath != "/api/client-settings") return MockResponse.Builder().code(404).build()
                val body = if (request.method == "PUT") {
                    val payload = Json.parseToJsonElement(request.body!!.utf8()).jsonObject["settings"]!!.jsonObject
                    writes.add(payload); settings.set(payload); """{"ok":true}"""
                } else """{"ok":true,"updatedAt":${writes.size + 1},"settings":${settings.get()}}"""
                return MockResponse.Builder().body(body).build()
            }
        }
        server.start()
        Api.useLocalGatewayForTests(server.url("/").toString())
        Session.init(RuntimeEnvironment.getApplication())
        runBlocking { Session.save(LoginDto(accessToken = "local-only", user = UserDto(id = 94, username = "theme-fixture"))) }
    }
    @After fun cleanup() {
        runBlocking { Session.clear() }
        Api.useLocalGatewayForTests(null)
        server.close()
    }
    @Test fun settingsToAccountAt320dpPreviewAndCancellationMakeNoWrites() {
        ui.setContent { PocketTheme(userId = 94) { AppearanceScreen(false) {} } }
        ui.onNodeWithText("外观与动效").performClick()
        ui.onNodeWithText("账户壁纸与外观").performScrollTo().performClick()
        ui.waitUntil(12_000) { ui.onAllNodesWithText("账户壁纸：未启用").fetchSemanticsNodes().isNotEmpty() }
        assertTrue(writes.isEmpty())
        ui.onNodeWithText("仅推送本机配色").performScrollTo().performClick()
        ui.onNodeWithText("取消").performClick()
        assertTrue(writes.isEmpty())
        ui.onNodeWithText("仅推送本机配色").performScrollTo().performClick()
        ui.onNodeWithText("确认").performClick()
        ui.waitUntil(12_000) { writes.size == 1 }
        assertEquals(7, writes.single()["future"]!!.jsonObject["keep"]!!.jsonPrimitive.int)
        assertEquals(true, writes.single()["uiColorAnimated"]!!.jsonPrimitive.boolean)
        assertFalse(writes.single().containsKey("saver")); assertFalse(writes.single().containsKey("hz"))
    }
}
