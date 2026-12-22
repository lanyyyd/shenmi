package com.teatt.pocket.data.chat.local

import android.content.Context
import android.database.sqlite.SQLiteDatabase
import android.database.sqlite.SQLiteOpenHelper
import androidx.core.database.sqlite.transaction
import com.teatt.pocket.core.Api
import com.teatt.pocket.data.chat.*
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext
import kotlinx.serialization.encodeToString

data class LocalState(
    val summaries: List<ChatMessage>,
    val pending: List<Outgoing>,
    val drafts: Map<String, Draft>,
    val directory: Directory,
    val unread: Unread,
    val prefs: ChatPrefs
)

/** 每个登录账号一个私有库。页面与进度在同一个事务里写入，实时推送永远不移动补拉游标。 */
class ChatStore(context: Context, private val uid: Int) :
    SQLiteOpenHelper(context.applicationContext, "chat-$uid.db", null, 1) {

    private val io = Dispatchers.IO.limitedParallelism(1)

    override fun onCreate(db: SQLiteDatabase) {
        db.execSQL("CREATE TABLE messages(id INTEGER PRIMARY KEY, room TEXT NOT NULL, stamp INTEGER NOT NULL, body TEXT NOT NULL)")
        db.execSQL("CREATE INDEX chronological ON messages(room, stamp DESC, id DESC)")
        db.execSQL("CREATE TABLE recalls(id INTEGER PRIMARY KEY)")
        db.execSQL("CREATE TABLE outbox(key TEXT PRIMARY KEY, body TEXT NOT NULL)")
        db.execSQL("CREATE TABLE meta(key TEXT PRIMARY KEY, body TEXT NOT NULL)")
    }

    override fun onUpgrade(db: SQLiteDatabase, oldVersion: Int, newVersion: Int) =
        error("Missing chat migration $oldVersion → $newVersion")

    private inline fun <reified T> SQLiteDatabase.get(key: String): T? =
        rawQuery("SELECT body FROM meta WHERE key=?", arrayOf(key)).use {
            if (it.moveToFirst()) runCatching { Api.decode<T>(it.getString(0)) }.getOrNull() else null
        }

    private fun SQLiteDatabase.put(key: String, data: String) {
        execSQL("INSERT OR REPLACE INTO meta VALUES(?,?)", arrayOf(key, data))
    }

    suspend fun save(key: String, data: String) = withContext(io) { writableDatabase.put(key, data) }

    private inline fun <reified T> SQLiteDatabase.rows(sql: String, vararg args: String): List<T> =
        rawQuery(sql, args).use { cursor ->
            buildList {
                while (cursor.moveToNext()) {
                    runCatching { Api.decode<T>(cursor.getString(0)) }.getOrNull()?.let(::add)
                }
            }
        }

    suspend fun load(): LocalState = withContext(io) {
        val db = readableDatabase
        LocalState(
            db.rows<ChatMessage>("""SELECT body FROM messages WHERE id IN
                (SELECT (SELECT z.id FROM messages z WHERE z.room=r.room ORDER BY stamp DESC,id DESC LIMIT 1)
                FROM (SELECT DISTINCT room FROM messages) r)"""),
            db.rows<Outgoing>("SELECT body FROM outbox ORDER BY rowid").map { it.interrupted() },
            db.get<Map<String, Draft>>("drafts") ?: emptyMap(),
            db.get<Directory>("directory") ?: Directory(), db.get<Unread>("unread") ?: Unread(),
            db.get<ChatPrefs>("prefs") ?: ChatPrefs()
        )
    }

    suspend fun since(key: String): Long? = withContext(io) { readableDatabase.get<Long>(key) }

    suspend fun recent(room: String, before: ReadPosition? = null) = withContext(io) {
        val where = if (before == null) "" else " AND (stamp < ? OR (stamp=? AND id<?))"
        val args = mutableListOf(room)
        before?.let { args.addAll(listOf(it.at.toString(), it.at.toString(), it.id.toString())) }
        readableDatabase.rows<ChatMessage>(
            "SELECT body FROM messages WHERE room=?$where ORDER BY stamp DESC,id DESC LIMIT $PAGE_SIZE",
            *args.toTypedArray()
        ).reversed()
    }

    suspend fun queue(item: Outgoing, drafts: Map<String, Draft>? = null) = withContext(io) {
        writableDatabase.transaction {
            execSQL("INSERT OR REPLACE INTO outbox VALUES(?,?)", arrayOf(item.key, Api.format.encodeToString(item)))
            if (drafts != null) put("drafts", Api.format.encodeToString(drafts))
        }
    }

    suspend fun cancel(key: String) = withContext(io) {
        writableDatabase.delete("outbox", "key=?", arrayOf(key))
    }

    suspend fun insert(
        page: List<ChatMessage>,
        cursors: Map<String, Long> = emptyMap()
    ): List<ChatMessage> = withContext(io) {
        writableDatabase.transaction {
            val merged = page.map { m ->
                require(m.room.visibleTo(uid) && m.id > 0L)
                val recalled = m.recalled || rawQuery(
                    "SELECT 1 FROM recalls WHERE id=?", arrayOf(m.id.toString())
                ).use { it.moveToFirst() }
                val message = if (recalled) m.recalledFor(uid) else m
                if (recalled) execSQL("INSERT OR IGNORE INTO recalls VALUES(?)", arrayOf(m.id))
                execSQL("INSERT OR REPLACE INTO messages VALUES(?,?,?,?)",
                    arrayOf<Any>(m.id, m.room, m.createdAt, Api.format.encodeToString(message)))
                if (message.fromId == uid && message.clientId.isNotEmpty()) {
                    delete("outbox", "key=?", arrayOf(message.clientId))
                }
                message
            }
            cursors.forEach { (key, id) -> put(key, id.toString()) }
            merged
        }
    }

    suspend fun recall(ids: List<Long>, cursor: Long? = null) = withContext(io) {
        writableDatabase.transaction {
            for (id in ids) {
                execSQL("INSERT OR IGNORE INTO recalls VALUES(?)", arrayOf(id))
                val msg = rows<ChatMessage>("SELECT body FROM messages WHERE id=?", id.toString()).firstOrNull()
                if (msg != null) execSQL(
                    "UPDATE messages SET body=? WHERE id=?",
                    arrayOf<Any>(Api.format.encodeToString(msg.recalledFor(uid)), id)
                )
            }
            if (cursor != null) put("recall", cursor.toString())
        }
    }

    suspend fun trim() = withContext(io) {
        // 对话完整记录仍在服务器。设备保留每个房间最近 600 条，待发送、草稿、撤回独立保存。
        val db = writableDatabase
        db.rawQuery("SELECT room FROM messages GROUP BY room HAVING COUNT(*)>600", null).use {
            val rooms = buildList { while (it.moveToNext()) add(it.getString(0)) }
            rooms.forEach { room ->
                db.execSQL("""DELETE FROM messages WHERE room=? AND id NOT IN
                    (SELECT id FROM messages WHERE room=? ORDER BY stamp DESC,id DESC LIMIT 600)""", arrayOf(room, room))
            }
        }
    }

    suspend fun finish() = withContext(io) { close() }
}
