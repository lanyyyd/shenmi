package com.teatt.pocket.data.chat

import com.teatt.pocket.data.chat.local.ChatStore
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import kotlinx.serialization.json.*

/** 当 WebSocket 打开时先拉快照、缺失的新增记录和撤回记录，再处理连接已收到的帧。 */
class ChatSync(
    private val me: Int,
    private val api: ChatApi,
    private val store: ChatStore,
    private val ingest: suspend (List<ChatMessage>, Map<String, Long>) -> Unit,
    private val revoke: suspend (List<Long>, Long?) -> Unit,
    private val counts: (Unread) -> Unit
) {
    private val lock = Mutex()

    suspend fun update(extended: Boolean) = lock.withLock {
        if (!extended) {
            // 旧网关只有最近搜索记录、未读和联系人接口。仍使用同一个原生界面。
            val recent = api.get("/api/search", mapOf("limit" to "100")).messages()
                .filter { it.room.visibleTo(me) }
            ingest(recent, emptyMap())
            ingest(api.history(HALL).messages(), emptyMap())
            counts(Unread.parse(api.get("/api/unread"), me))
            return@withLock
        }
        var since = store.since("since")
        var recalled = store.since("recall")
        var snapshot = 0L
        var recallSnapshot = 0L
        var next = 0L
        do {
            val response = api.get("/api/chat/conversations", mapOf(
                "cursor" to next.toString(), "snapshot" to snapshot.toString(), "limit" to "100"
            ))
            if (next == 0L) {
                snapshot = response.long("maxId")
                recallSnapshot = response.long("recallCursor")
                counts(Unread.parse(response, me))
            }
            val old = next
            next = response.long("nextCursor")
            check(next == 0L || next > old) { "会话分页异常" }
            val cursor = buildMap {
                if (next == 0L && since == null) put("since", snapshot)
                if (next == 0L && recalled == null) put("recall", 0L)
            }
            ingest(response.messages(), cursor)
        } while (next > 0)
        if (since == null) since = snapshot
        while (since != null && since < snapshot) {
            val res = api.get("/api/sync/pull", mapOf("since" to since.toString(), "limit" to "200"))
            val page = res.messages().filter { it.id <= snapshot }
            // 服务器 ID 在所有房间共用。不可见私聊之间的空档不是丢消息。
            val high = if (page.size < 200) snapshot else page.last().id
            check(high > since) { "消息分页异常" }
            ingest(page, mapOf("since" to high))
            since = high
        }
        if (recalled == null) recalled = 0L
        while (recalled != null && recalled < recallSnapshot) {
            val res = api.get("/api/chat/recalls", mapOf("since" to recalled.toString(), "limit" to "200"))
            val ids = res.arr("ids").mapNotNull { it.jsonPrimitive.longOrNull }
            val cursor = if (res.yes("hasMore")) res.long("cursor") else maxOf(recallSnapshot, res.long("cursor"))
            check(cursor > recalled) { "撤回分页异常" }
            revoke(ids, cursor)
            recalled = cursor
        }
    }
}
