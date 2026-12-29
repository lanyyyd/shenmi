package com.teatt.pocket.data.chat

import kotlinx.serialization.json.JsonObject
import java.time.LocalDate
import java.time.ZoneId

internal data class HistorySearch(
    val room: String?, val query: String, val type: String, val senderId: Int?,
    val start: LocalDate?, val end: LocalDate?
) {
    fun params(offset: Int = 0, snapshot: Long? = null, limit: Int = 40, zone: ZoneId = ZoneId.systemDefault()): Map<String,String> {
        require(start == null || end == null || start <= end) { "结束日期早于开始日期" }
        return buildMap {
            room?.let { put("room", it) }
            put("q", query.trim()); put("type", type)
            senderId?.let { put("sender_id", it.toString()) }
            put("offset", offset.toString()); put("limit", limit.toString())
            if (offset > 0) snapshot?.let { put("snapshot", it.toString()) }
            start?.let { put("frm", it.atStartOfDay(zone).toInstant().toEpochMilli().toString()) }
            end?.let { put("to", (it.plusDays(1).atStartOfDay(zone).toInstant().toEpochMilli() - 1).toString()) }
        }
    }
}

internal data class HistoryPage(val rows: List<ChatMessage>, val snapshot: Long?, val next: Int, val more: Boolean)

internal fun JsonObject.historySearchPage(me: Int, offset: Int): HistoryPage {
    val raw = messages()
    val next = str("nextOffset").toIntOrNull() ?: offset + raw.size
    return HistoryPage(raw.filter { it.room.visibleTo(me) && !it.recalled }, str("snapshot").toLongOrNull(),
        next, yes("hasMore") && next > offset)
}
