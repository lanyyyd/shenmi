package com.teatt.pocket.feature.chat

import com.teatt.pocket.data.chat.*
import kotlinx.serialization.json.*
import org.junit.Assert.*
import org.junit.Test

class ChatContractTest {
    private val sample = ChatMessage("pm:11:12", 11, "小雨", 1000, 3, content = "你好", clientId = "a")

    @Test fun privateRoomScope() {
        assertEquals("pm:11:12", privateRoom(12, 11))
        assertEquals(12, sample.room.peer(11))
        assertEquals(11, sample.room.peer(12))
        assertFalse(sample.room.visibleTo(13))
        assertFalse("pm:12:11".visibleTo(11))
        assertFalse("pm:11:11".visibleTo(11))
        assertNull("pm:11".peer(11))
        assertTrue(HALL.visibleTo(11))
        assertEquals(12, sample.frame().int("to"))
        assertFalse(sample.frame()["to"]!!.jsonPrimitive.isString)
        assertThrows(IllegalArgumentException::class.java) { sample.copy(room = "pm:20:21").frame() }
    }

    @Test fun historyAndPushAgree() {
        val history = """{"type":"text","id":3,"room":"group","fromId":12,"content":"你好","createdAt":1000,
            "mentions":[11,"all"],"filePath":null,"clientMessageId":"a"}""".asObject()
        val frame = JsonObject(history + mapOf("type" to JsonPrimitive("chat"),"msgType" to JsonPrimitive("text")))
        val a = ChatMessage.parse(history)
        val b = ChatMessage.parse(frame)
        assertEquals(a, b)
        assertTrue(a.mentions(11))
        assertEquals("[11,\"all\"]", a.frame()["mentions"].toString())
        assertFalse("to" in a.frame())
        assertTrue(a.filePath.isEmpty())
        assertEquals(1, mergeMessages(listOf(a), listOf(b)).size)
        assertEquals(2, mergeMessages(listOf(a), listOf(b.copy(id = 4))).size)
        assertFalse(sample.matchesEcho(a))
        assertTrue(sample.matchesEcho(sample.copy(id = 56)))
        assertFalse(sample.matchesEcho(sample.copy(clientId = "b")))
    }

    @Test fun timelineOrderAndRecallAreStable() {
        val input = (1L..161).map { sample.copy(id = it, createdAt = 1000 + it % 9) }
        val expected = input.sortedWith(messageOrder)
        val actual = input.shuffled().chunked(30).fold(emptyList<ChatMessage>()) { list, chunk ->
            mergeMessages(list, chunk + chunk.first())
        }
        assertEquals(expected, actual)
        val boundary = expected[70].position
        assertTrue(boundary.covers(actual[70]))
        assertFalse(boundary.covers(actual[71]))
        assertTrue(boundary.covers(actual[69]))
        val tombstone = sample.recalledFor(12)
        assertTrue(tombstone.content.isBlank())
        assertEquals("你好", sample.recalledFor(11).content)
        assertEquals(tombstone, mergeMessages(listOf(tombstone), listOf(sample)).single())
    }

    @Test fun unknownDeliveryNeverRetriesAutomatically() {
        val sent = Outgoing(sample, SendState.SENDING, attempts = 1)
        assertEquals(SendState.UNCERTAIN, sent.interrupted().state)
        assertEquals(SendState.WAITING, sent.copy(reliable = true).interrupted().state)
        assertEquals(SendState.FAILED, sent.copy(reliable = true, attempts = 3).interrupted().state)
        assertThrows(IllegalArgumentException::class.java) { sample.copy(kind = "redpacket").frame() }
    }

    @Test fun summariesRespectNotesMuteAndDrafts() {
        val people = Directory(mapOf(12 to Person(12, "小雨"), 14 to Person(14, "小火人", isAi = true),
            15 to Person(15, "未聊过")), notes = mapOf(12 to "雨"), pinned = setOf(14), aiId = 14)
        val unread = Unread(mapOf(HALL to 105, sample.room to 2), true)
        val prefs = ChatPrefs(muted = setOf(HALL))
        val rows = conversations(11, people, unread, prefs, mapOf(HALL to Draft("等一等")),
            mapOf(sample.room to sample), emptyList())
        assertEquals(listOf(HALL, "pm:11:14", "pm:11:12"), rows.map { it.room })
        assertEquals("雨", rows.last().label)
        assertTrue(rows.first().draft && rows.first().mentioned && rows.first().muted)
        assertEquals(2, unread.badge(prefs.muted))
        assertFalse(prefs.alerts(sample, 11))
        val mention = sample.copy(room = HALL, fromId = 12, mentions = listOf("11"))
        assertFalse(prefs.alerts(mention, 11))
        assertTrue(ChatPrefs(groupAlerts = false).alerts(mention, 11))
    }

    @Test fun deletedMentionIsNotSent() {
        val before = Draft("你好@").mention("12", "小雨")
        assertEquals("你好@小雨 ", before.text)
        assertTrue(before.edit("你好").mentions.isEmpty())
    }
}
