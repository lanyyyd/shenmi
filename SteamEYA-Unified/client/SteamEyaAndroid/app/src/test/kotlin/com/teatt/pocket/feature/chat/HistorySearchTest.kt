package com.teatt.pocket.feature.chat

import com.teatt.pocket.data.chat.*
import org.junit.Assert.*
import org.junit.Test
import java.time.LocalDate
import java.time.ZoneId

class HistorySearchTest {
    @Test fun mediaRetainsKeywordExactAccountAndLocalCalendarBoundaries() {
        // Spring daylight-saving switch: this date has only 23 hours in New York.
        val date = LocalDate.of(2026,3,8)
        val spec = HistorySearch(HALL,"  同名  ","media",12,date,date)
        val args = spec.params(1,40,zone = ZoneId.of("America/New_York"))
        assertEquals("同名",args["q"]); assertEquals("12",args["sender_id"])
        assertEquals("40",args["snapshot"]); assertEquals("media",args["type"])
        assertEquals(23 * 3_600_000L, args.getValue("to").toLong() + 1 - args.getValue("frm").toLong())
        assertFalse("snapshot" in spec.params(0,40))
        assertThrows(IllegalArgumentException::class.java) { spec.copy(end = date.minusDays(1)).params() }
    }

    @Test fun serverOffsetBeatsPageSizeAndBadRoomsNeverReachUi() {
        val raw = """{"messages":[{"id":1,"room":"group"},{"id":2,"room":"pm:7:8"}],
            "snapshot":42,"nextOffset":3,"hasMore":true}""".asObject()
        val page = raw.historySearchPage(11,1)
        assertEquals(listOf(1L), page.rows.map { it.id })
        assertEquals(3,page.next); assertEquals(42L,page.snapshot); assertTrue(page.more)
        assertFalse("""{"nextOffset":3,"hasMore":true}""".asObject().historySearchPage(11,3).more)
    }
}
