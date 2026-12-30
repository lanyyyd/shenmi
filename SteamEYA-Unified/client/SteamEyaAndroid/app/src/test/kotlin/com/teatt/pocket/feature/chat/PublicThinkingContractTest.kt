package com.teatt.pocket.feature.chat

import com.teatt.pocket.data.chat.*
import kotlinx.serialization.json.*
import org.junit.Assert.*
import org.junit.Test

class PublicThinkingContractTest {
    private var now = 1234L
    private val deck = AiStreamDeck(11){ now }
    private fun frame(phase:String, seq:Int=0, fields:String="", room:String="pm:11:14", id:String="s1") =
        """{"type":"ai_stream","phase":"$phase","seq":$seq,"streamId":"$id","room":"$room","fromId":14,"createdAt":1000$fields}""".asObject()
    private val m get() = deck.streams.getValue("s1")
    private fun start(room:String="pm:11:14") { deck.frame(frame("start",1,room=room)) }
    private fun part(s:String="已比较两种方案", seq:Int=2,room:String="pm:11:14") {
        deck.frame(frame("thinking",seq,fields=""","text":"$s","durationMs":123""",room=room))
    }

    @Test fun thoughtNeverBecomesAnAnswerPreviewOrOutgoingProtocol() {
        start();part()
        assertEquals("",m.content); assertEquals("",m.preview()); assertTrue(deck.expanded(m))
        deck.frame(frame("thinking_end",3,fields=""","durationMs":12000"""))
        assertFalse(deck.expanded(m))
        deck.frame(frame("delta",4,fields=""","text":"首选方案 A" """))
        assertEquals(12000L,m.thinking!!.durationMs);assertEquals("首选方案 A",m.preview())
        val withPublic = ChatMessage.parse("""{"type":"chat","msgType":"text","id":7,"streamId":"s1","room":"pm:11:14","content":"答","fromId":14,"thinking":{"text":"可公开摘要","durationMs":12000}}""".asObject())
        assertEquals("可公开摘要",withPublic.thinking!!.text)
        assertFalse(withPublic.frame().containsKey("thinking"));assertEquals("答",withPublic.preview())
        assertNull(withPublic.recalledFor(11).thinking)
        assertNull(ChatMessage.parse("""{"type":"text","content":"<think>文本</think>","reasoning_content":"普通字段"}""".asObject()).thinking)
    }

    @Test fun foreignRoomDuplicateFramesAndStaleSnapshotsCannotReplaceTheReply() {
        start();part()
        deck.frame(frame("thinking",3,fields=""","text":"他人" """,room="pm:9:14"))
        deck.frame(frame("thinking",3,fields=""","text":"群里" """,room="group"))
        part("重播",2);assertEquals("已比较两种方案",m.thinking!!.text)
        deck.frame(frame("snapshot",1,fields=""","text":"旧正文" """));assertEquals("",m.content)
        deck.frame(frame("snapshot",5,fields=""","text":"","thinking":{"status":"streaming","text":"最新","durationMs":9000}"""))
        assertEquals("最新",m.thinking!!.text);assertEquals(now - 9000L,deck.anchors["s1"])
        part("落后",4);assertEquals("最新",m.thinking!!.text)
        deck.finish(m.copy(id=85));deck.frame(frame("snapshot",6,fields=""","text":"晚到" """))
        assertTrue(deck.streams.isEmpty())
    }

    @Test fun privateChoiceSurvivesSwitchReconnectAndFinalButNotAccounts() {
        start();part()
        deck.toggle(m);assertFalse(deck.expanded(m));deck.toggle(m);assertTrue(deck.expanded(m))
        deck.clearStreams()
        deck.frame(frame("snapshot",8,fields=""","text":"答","thinking":{"text":"摘要","status":"completed","durationMs":70}"""))
        assertTrue(deck.expanded(m))
        val final = m.copy(id=8);deck.finish(final);assertTrue(deck.expanded(final))
        deck.clearAccount();assertFalse(deck.expanded(final))
        assertNull(deck.streams["s1"])
    }

    @Test fun reconnectToSameSequenceResumesTimerAndMissingSnapshotExpires() {
        start();part();now += 5000
        deck.suspendConnection();assertEquals(true,deck.disconnected["s1"])
        assertTrue(m.thinking!!.durationMs >= 5000L)
        deck.frame(frame("snapshot",2,fields=""","text":"","thinking":{"text":"摘要","durationMs":7000,"status":"streaming"}"""))
        assertEquals("摘要",m.thinking!!.text);assertFalse(deck.disconnected.containsKey("s1"))
        deck.retireUnrestored();assertNotNull(deck.streams["s1"])
        deck.suspendConnection();deck.retireUnrestored();assertTrue(deck.streams.isEmpty())
    }

    @Test fun groupStaysCollapsedAndDiscardIsNotAChat() {
        start(HALL);part(room=HALL);assertFalse(deck.expanded(m))
        deck.toggle(m);assertTrue(deck.expanded(m))
        assertTrue(deck.frame(frame("discard",3,room=HALL)));assertTrue(deck.streams.isEmpty())
        assertFalse(deck.frame(frame("discard",4,room=HALL)))
    }

    @Test fun boundsUseUnicodeCodePointsAndKeepOldServiceCompatible() {
        val long = "🐸".repeat(8200)
        val field = buildJsonObject { put("text",long);put("durationMs",-1000) }
        val value = PublicThinking.parse(field)!!
        assertEquals("🐸".repeat(8192),value.text);assertTrue(value.truncated);assertEquals(0L,value.durationMs)
        deck.frame(frame("start",0))
        deck.frame("""{"type":"ai_stream","phase":"delta","streamId":"s1","text":"旧服务端正文"}""".asObject())
        assertEquals("旧服务端正文",m.content);assertNull(m.thinking)
    }
}
