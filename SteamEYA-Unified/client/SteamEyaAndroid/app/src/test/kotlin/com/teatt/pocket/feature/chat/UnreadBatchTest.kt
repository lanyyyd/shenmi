package com.teatt.pocket.feature.chat

import com.teatt.pocket.data.chat.*
import org.junit.Assert.*
import org.junit.Test

class UnreadBatchTest {
    private fun message(id: Long, sender: Int = 2) = ChatMessage(HALL, sender, "测试", id, id)

    @Test fun earlierPagesAndDownScrollCannotGrowOrDoubleChargeTheBatch() {
        val rows = (1L..8L).map { message(it) } + message(9, 1)
        val b = UnreadBatch(6)
        assertNull(b.observe(rows.takeLast(4), 1, null, setOf(7,8), false))
        assertEquals(6, b.remaining)
        assertNull(b.observe(rows, 1, null, setOf(6,7), true))
        assertEquals(5, b.remaining)
        assertNull(b.observe(rows, 1, null, setOf(7,8), false))
        assertNull(b.observe(rows, 1, null, setOf(6,7), true))
        assertEquals(5, b.remaining)
        assertEquals(8L, b.observe(rows, 1, null, setOf(1,2,3), true)?.id)
    }

    @Test fun firstVisibleAcknowledgesOnlyWhenWeHaveTheTrueFirstUnread() {
        val b = UnreadBatch(4)
        val all = (1L..6L).map { message(it) }
        assertNull(b.observe(all.takeLast(3), 1, null, setOf(4,5,6), false))
        assertEquals(6L, b.observe(all, 1, ReadPosition(2,2), setOf(3,4), false)?.id)
        val next = UnreadBatch(1)
        assertEquals(7L, next.observe(all + message(7), 1, ReadPosition(6,6), setOf(6,7), false)?.id)
    }
}
