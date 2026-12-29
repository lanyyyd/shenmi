package com.teatt.pocket.feature.chat

import com.teatt.pocket.data.chat.ChatMessage
import com.teatt.pocket.data.chat.ReadPosition

/** One frozen, incoming-only batch. Loading older history cannot grow it. */
internal class UnreadBatch(var total: Int) {
    private val seen = mutableSetOf<Long>()
    private var previous: Set<Long>? = null
    val remaining: Int get() = (total - seen.size).coerceAtLeast(0)

    fun recalled(timeline: List<ChatMessage>, me: Int, floor: ReadPosition?, ids: Set<Long>) {
        val removed = timeline.filter { it.id > 0 && it.fromId != me && !it.recalled && floor?.covers(it) != true }
            .takeLast(total).map { it.id }.filter(ids::contains)
        seen.removeAll(removed.toSet())
        total = (total - removed.size).coerceAtLeast(0)
    }

    /** Returns the last message to acknowledge once the oldest unread is actually visible. */
    fun observe(timeline: List<ChatMessage>, me: Int, floor: ReadPosition?, visible: Set<Long>, older: Boolean): ChatMessage? {
        if (total <= 0 || visible.isEmpty()) return null
        val eligible = timeline.filter { it.id > 0 && it.fromId != me && !it.recalled && floor?.covers(it) != true }.takeLast(total)
        val prior = previous
        previous = visible
        if (older && prior != null) {
            eligible.forEach { if (it.id in visible && it.id !in prior) seen.add(it.id) }
        }
        if (eligible.size == total && eligible.first().id in visible) return eligible.last()
        return null
    }
}
