package com.teatt.pocket.feature.chat

import android.app.Application
import android.content.Intent
import com.teatt.pocket.core.Api
import com.teatt.pocket.data.chat.*
import com.teatt.pocket.data.chat.local.ChatStore
import com.teatt.pocket.feature.chat.notification.ChatTarget
import kotlinx.coroutines.runBlocking
import kotlinx.serialization.encodeToString
import org.junit.Assert.*
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.RuntimeEnvironment
import org.robolectric.annotation.Config

@RunWith(RobolectricTestRunner::class)
@Config(sdk = [35], application = Application::class)
class ChatStoreTest {
    private val message = ChatMessage(HALL, 11, "小雨", 1000, content = "你好", clientId = "a")
    private val context get() = RuntimeEnvironment.getApplication()

    @Test fun durableOutboxIsIsolatedAndAcknowledgedOnce() = runBlocking {
        val first = ChatStore(context, 11)
        val pending = Outgoing(message, SendState.SENDING, attempts = 1, reliable = true)
        first.queue(pending, mapOf("pm:11:12" to Draft("还没发送")))
        first.save("prefs", Api.format.encodeToString(ChatPrefs(muted = setOf(HALL))))
        first.finish()

        val other = ChatStore(context, 12)
        val state = other.load()
        assertTrue(state.pending.isEmpty())
        assertTrue(state.drafts.isEmpty())
        assertTrue(state.prefs.muted.isEmpty())
        other.finish()

        val restored = ChatStore(context, 11)
        val loaded = restored.load()
        assertEquals(SendState.WAITING, loaded.pending.single().state)
        assertEquals("还没发送", loaded.drafts["pm:11:12"]?.text)
        assertTrue(HALL in loaded.prefs.muted)
        restored.insert(listOf(message.copy(id = 9)), mapOf("since" to 9L))
        restored.insert(listOf(message.copy(id = 9)))
        assertTrue(restored.load().pending.isEmpty())
        assertEquals(1, restored.recent(HALL).size)
        assertEquals(9L, restored.since("since"))
        restored.finish()
    }

    @Test fun staleFramesCannotResurrectAnOfflineRecall() = runBlocking {
        val store = ChatStore(context, 12)
        store.recall(listOf(2), 1)
        store.insert(listOf(message.copy(id = 2)))
        store.insert(listOf(message.copy(id = 2)))
        val saved = store.recent(HALL).single()
        assertTrue(saved.recalled)
        assertEquals("", saved.content)
        assertTrue(store.load().summaries.single().recalled)
        assertEquals(1L, store.since("recall"))
        store.finish()
    }

    @Test fun rollbackDoesNotAdvanceAPartialPage() = runBlocking {
        val store = ChatStore(context, 12)
        val page = listOf(message.copy(id = 1), message.copy(id = 2, room = "pm:11:13"))
        val failure = runCatching { store.insert(page, mapOf("since" to 2L)) }
        assertTrue(failure.isFailure)
        assertNull(store.since("since"))
        assertTrue(store.recent(HALL).isEmpty())
        store.finish()
    }

    @Test fun notificationsOnlyAddressTheSpecifiedParticipant() {
        val intent = Intent("com.teatt.pocket.OPEN_CHAT").putExtra("account", 11)
            .putExtra("room", "pm:11:12").putExtra("message", 19L)
        assertEquals(ChatTarget(11, "pm:11:12", 19), ChatTarget.parse(intent))
        assertNull(ChatTarget.parse(intent.putExtra("account", 13)))
        assertNull(ChatTarget.parse(Intent()))
    }
}
