package com.teatt.pocket.feature.chat

import androidx.compose.runtime.mutableStateMapOf
import com.teatt.pocket.data.chat.*
import kotlinx.serialization.json.*

/** Session-owned, main-thread reducer. Nothing transient increments unread or enters SQLite. */
internal class AiStreamDeck(private val me: Int, private val clock: () -> Long) {
    val streams = mutableStateMapOf<String, ChatMessage>()
    val order = mutableStateMapOf<String, Long>()
    val anchors = mutableStateMapOf<String, Long>()
    val disconnected = mutableStateMapOf<String, Boolean>()
    private val sequence = mutableMapOf<String, Long>()
    private val completed = LinkedHashSet<Pair<String,String>>()
    private var next = 0L

    private val expansion = mutableStateMapOf<String, Boolean>()
    private val expansionOrder = LinkedHashSet<String>()
    private fun key(m: ChatMessage) = "${m.room}/${m.fromId}/" + (m.streamId.ifBlank { "id:${m.id}" })
    fun expanded(m: ChatMessage): Boolean = expansion[key(m)] ?: (
        m.id == 0L && m.room != HALL && m.thinking?.status == "streaming" && m.content.isEmpty())
    fun toggle(m: ChatMessage) {
        val k = key(m)
        expansion[k] = !expanded(m)
        expansionOrder.remove(k); expansionOrder.add(k)
        if (expansionOrder.size > 256) expansionOrder.first().let { expansion.remove(it); expansionOrder.remove(it) }
    }

    private fun drop(id: String) {
        streams.remove(id); order.remove(id); anchors.remove(id); sequence.remove(id); disconnected.remove(id)
    }
    fun finish(m: ChatMessage) {
        val sid = m.streamId
        if (sid.isBlank()) return
        if (streams[sid]?.room == m.room) drop(sid)
        completed += m.room to sid
        if (completed.size > 256) completed.remove(completed.first())
    }
    fun suspendConnection() {
        for ((id, m) in streams.toMap()) {
            val t = m.thinking
            if (t == null) { drop(id); continue }
            if (t.status == "streaming" && id !in disconnected) {
                val elapsed = (clock() - (anchors[id] ?: clock())).coerceIn(0, PublicThinking.MAX_MS)
                streams[id] = m.copy(thinking = t.copy(durationMs = maxOf(elapsed, t.durationMs)))
            }
            disconnected[id] = true
        }
    }
    // A server restart can yield neither snapshot nor final message. Never leave a stale spinner.
    fun retireUnrestored() { disconnected.keys.toList().forEach(::drop) }
    fun isFinished(room: String, id: String) = room to id in completed
    fun clearStreams() { streams.clear(); order.clear(); anchors.clear(); sequence.clear(); disconnected.clear() }
    fun clearAccount() { clearStreams(); completed.clear(); expansion.clear(); expansionOrder.clear() }
    fun forget(m: ChatMessage) { val k = key(m); expansion.remove(k); expansionOrder.remove(k) }

    /** Return true only for a server-reported discard applicable to this account. */
    fun frame(j: JsonObject): Boolean {
        val id = j.str("streamId")
        if (id.isBlank() || id.length > 160) return false
        val phase = j.str("phase")
        val old = streams[id]
        val room = j.str("room").ifBlank { old?.room.orEmpty() }
        if (!room.visibleTo(me) || (room to id) in completed) return false
        if (old != null && (room != old.room || (j.int("fromId") > 0 && j.int("fromId") != old.fromId))) return false
        if (room != HALL && j.int("toId") > 0 && j.int("toId") != me) return false
        val seq = j.long("seq")
        val seen = sequence[id] ?: 0L
        val restores = phase == "snapshot" && disconnected[id] == true
        if (seq > 0 && (seq < seen || (seq == seen && !restores))) return false
        val duration = j.long("durationMs").coerceIn(0, PublicThinking.MAX_MS)
        when (phase) {
            "start", "snapshot" -> {
                if (j.str("room").isBlank() || j.int("fromId") <= 0 ||
                    (room != HALL && room.peer(me) != j.int("fromId"))) return false
                if (phase == "start" && old != null) return false
                val m = ChatMessage.parse(j).copy(id = 0)
                if (old == null) {
                    if (streams.size >= 128) order.minByOrNull { it.value }?.key?.let { drop(it) }
                    order[id] = ++next
                }
                val thinking = if (phase == "snapshot") (j["thinking"] as? JsonObject)?.let { PublicThinking.parse(it, true) } else null
                disconnected.remove(id)
                anchors[id] = clock() - (thinking?.durationMs ?: duration)
                streams[id] = m.copy(content = if (phase == "snapshot") j.str("text") else "", thinking = thinking)
            }
            "thinking" -> {
                if (old == null || old.content.isNotEmpty() || (old.thinking != null && old.thinking.status != "streaming")) return false
                val prior = old.thinking
                val part = (j["text"] as? JsonPrimitive)?.takeIf { it.isString }?.contentOrNull ?: return false
                val short = PublicThinking.bounded(part)
                val combined = if (prior?.truncated == true) prior.text else prior?.text.orEmpty() + short
                val limited = PublicThinking.bounded(combined)
                if (prior == null && duration > 0) anchors[id] = clock() - duration
                if (limited.isNotEmpty()) streams[id] = old.copy(thinking = PublicThinking(limited,
                    duration, prior?.truncated == true || j.yes("truncated") || short != part || limited.length < combined.length, "streaming"))
            }
            "thinking_end", "delta", "error" -> {
                if (old == null) return false
                val result = if (phase == "thinking_end") old.content else old.content + j.str("text")
                val thought = old.thinking?.let { t ->
                    if (phase == "thinking_end" || phase == "error" || t.status == "streaming") {
                        val elapsed = (clock() - (anchors[id] ?: clock())).coerceIn(0, PublicThinking.MAX_MS)
                        t.copy(durationMs = if ("durationMs" in j) duration else maxOf(t.durationMs, elapsed),
                            status = if (phase == "error" || j.str("status") == "interrupted") "interrupted" else "completed",
                            truncated = t.truncated || j.yes("truncated"))
                    } else t
                }
                streams[id] = old.copy(content = result, thinking = thought)
            }
            "discard" -> {
                if (old == null) return false
                finish(old); forget(old); return true
            }
            else -> return false
        }
        if (seq > 0) sequence[id] = seq
        return false
    }
}
