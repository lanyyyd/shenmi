package com.teatt.pocket.data.chat

import com.teatt.pocket.core.Api
import kotlinx.serialization.Serializable
import kotlinx.serialization.json.*

const val HALL = "group"
const val PAGE_SIZE = 30
const val MAX_ATTACHMENT = 50L * 1024 * 1024
const val MAX_STICKER = 2L * 1024 * 1024

fun privateRoom(me: Int, peer: Int) = "pm:${minOf(me, peer)}:${maxOf(me, peer)}"

fun String.peer(me: Int): Int? {
    val ids = split(':')
    if (ids.size != 3 || ids[0] != "pm") return null
    val a = ids[1].toIntOrNull() ?: return null
    val b = ids[2].toIntOrNull() ?: return null
    return when {
        a <= 0 || a >= b -> null
        me == a -> b
        me == b -> a
        else -> null
    }
}

fun String.visibleTo(me: Int) = this == HALL || peer(me) != null

fun JsonObject.str(key: String) = (this[key] as? JsonPrimitive)?.contentOrNull.orEmpty()
fun JsonObject.long(key: String) = str(key).toLongOrNull() ?: 0L
fun JsonObject.int(key: String) = str(key).toIntOrNull() ?: 0
fun JsonObject.yes(key: String) = str(key).let { it == "true" || it == "1" }
fun JsonObject.obj(key: String) = this[key] as? JsonObject ?: JsonObject(emptyMap())
fun JsonObject.arr(key: String) = this[key] as? JsonArray ?: JsonArray(emptyList())
fun JsonObject.objects(key: String) = arr(key).filterIsInstance<JsonObject>()
fun String.asObject() = Api.format.parseToJsonElement(this).jsonObject

@Serializable
data class Person(
    val id: Int,
    val nickname: String,
    val username: String = "",
    val avatar: String = "",
    val level: Int = 0,
    val online: Boolean = false,
    val activity: String = "",
    val isAi: Boolean = false,
    val lastSeen: Long = 0,
    val title: String = "",
    val titleColor: String = ""
) {
    companion object {
        fun parse(j: JsonObject) = Person(
            j.int("id"), j.str("displayName").ifBlank { j.str("nickname").ifBlank { j.str("username") } },
            j.str("username"), j.str("avatar"), j.int("level"), j.yes("online"),
            j.str("activity"), j.yes("isAi"), j.long("lastSeen"), j.str("title"), j.str("titleColor")
        )
    }
}

@Serializable
data class Sticker(val id: Long, val url: String, val name: String = "", val size: Long = 0)

@Serializable
data class Draft(
    val text: String = "",
    val mentions: Map<String, String> = emptyMap(),
    val time: Long = 0
) {
    fun edit(value: String) = Draft(value, mentions.filterValues { value.contains(it) }, System.currentTimeMillis())

    fun mention(id: String, name: String): Draft {
        val label = "@$name"
        val value = if (text.endsWith("@")) text.dropLast(1) else text
        return Draft("$value$label ", mentions + (id to label), System.currentTimeMillis())
    }
}

@Serializable
data class ReadPosition(val at: Long = 0, val id: Long = 0) : Comparable<ReadPosition> {
    override fun compareTo(other: ReadPosition) = compareValuesBy(this, other, ReadPosition::at, ReadPosition::id)
    fun covers(message: ChatMessage) = message.id > 0 && this >= message.position
    companion object {
        fun parse(j: JsonObject) = ReadPosition(j.long("lastReadAt"), j.long("lastReadId"))
    }
}

@Serializable
data class ChatMessage(
    val room: String,
    val fromId: Int,
    val fromName: String,
    val createdAt: Long,
    val id: Long = 0,
    val fromAvatar: String = "",
    val fromLevel: Int = 0,
    val kind: String = "text",
    val content: String = "",
    val mentions: List<String> = emptyList(),
    val filePath: String = "",
    val fileThumb: String = "",
    val fileName: String = "",
    val fileSize: Long = 0,
    val stickerId: Long = 0,
    val packetId: Long = 0,
    val packet: JsonObject? = null,
    val recalled: Boolean = false,
    val clientId: String = "",
    val streamId: String = "",
    // Server-minted message extension. Never inferred from someone's text.
    val eatInviteId: Long = 0,
    val thinking: PublicThinking? = null
) {
    val position get() = ReadPosition(createdAt, id)
    val key get() = when {
        id > 0 -> "id$id"
        streamId.isNotEmpty() -> "ai$streamId"
        else -> "local$clientId"
    }

    fun preview() = when {
        recalled -> "[消息已撤回]"
        kind == "image" -> "[图片]"
        kind == "video" -> "[视频]"
        kind == "file" -> "[文件] $fileName"
        kind == "sticker" -> "[表情包]"
        kind == "redpacket" -> "[红包] " + (packet?.str("remark").orEmpty().ifBlank { "恭喜发财，大吉大利" })
        else -> content.replace('\n', ' ')
    }

    fun mentions(me: Int) = room == HALL && ("all" in mentions || me.toString() in mentions)

    fun recalledFor(me: Int) = copy(
        recalled = true, thinking = null, eatInviteId = 0, content = if (fromId == me && kind == "text" && eatInviteId == 0L) content else "",
        filePath = "", fileThumb = "", fileName = "", fileSize = 0, mentions = emptyList(), packet = null
    )

    /** 旧网关靠本人回显核对。不同私聊、相同文件名或他人相同文字都不能确认。 */
    fun matchesEcho(echo: ChatMessage): Boolean {
        if (fromId != echo.fromId || room != echo.room || echo.id <= 0) return false
        if (echo.clientId.isNotEmpty()) return echo.clientId == clientId
        return kind == echo.kind && content == echo.content && filePath == echo.filePath && !echo.recalled
    }

    fun frame(): JsonObject = buildJsonObject {
        require(room.visibleTo(fromId) && kind in setOf("text", "sticker", "image", "video", "file"))
        put("type", "chat")
        put("msgType", kind)
        put("content", content)
        put("clientMessageId", clientId)
        room.peer(fromId)?.let { put("to", it) }
        if (room == HALL) putJsonArray("mentions") {
            mentions.forEach { if (it == "all") add(it) else it.toIntOrNull()?.let { id -> add(id) } }
        }
        if (kind == "sticker") put("stickerId", stickerId)
        else if (filePath.isNotEmpty()) putJsonObject("file") {
            put("url", filePath)
            put("thumb", fileThumb)
            put("name", fileName)
            put("size", fileSize)
        }
    }

    companion object {
        fun parse(j: JsonObject): ChatMessage {
            val type = j.str("msgType").ifBlank { j.str("type") }.ifBlank { "text" }
            return ChatMessage(
                room = j.str("room"), fromId = j.int("fromId"), fromName = j.str("fromName"),
                createdAt = j.long("createdAt"), id = j.long("id"), fromAvatar = j.str("fromAvatar"),
                fromLevel = j.int("fromLevel"), kind = if (type == "ai_stream") "text" else type,
                content = j.str("content"), mentions = j.arr("mentions").mapNotNull { (it as? JsonPrimitive)?.contentOrNull },
                filePath = j.str("filePath"), fileThumb = j.str("fileThumb"), fileName = j.str("fileName"),
                fileSize = j.long("fileSize"), packet = j["redpacket"] as? JsonObject,
                packetId = if (type == "redpacket") j.long("redpacketId").takeIf { it > 0 } ?: j.long("content") else 0,
                recalled = j.yes("recalled"), clientId = j.str("clientMessageId"), streamId = j.str("streamId"),
                thinking = if (type == "text" && !j.yes("recalled"))
                    (j["thinking"] as? JsonObject)?.let { PublicThinking.parse(it) } else null,
                eatInviteId = (j["eatInviteId"] as? JsonPrimitive)?.takeUnless { it.isString }?.longOrNull
                    ?.takeIf { it > 0 && it == j.long("id") && type == "text" && !j.yes("recalled") } ?: 0L
            )
        }
    }
}

fun JsonObject.messages() = objects("messages").map(ChatMessage::parse).filter { it.id > 0 }

val messageOrder = compareBy<ChatMessage>({ it.createdAt }, { it.id })

/** 历史、补拉和 WS 可能乱序。旧快照永远不能把已撤回消息显示回来。 */
fun mergeMessages(current: List<ChatMessage>, incoming: List<ChatMessage>): List<ChatMessage> {
    val messages = current.associateByTo(linkedMapOf()) { it.id }
    for (new in incoming) {
        val old = messages[new.id]
        if (old?.recalled != true) messages[new.id] =
            if (old?.packet != null && new.packet == null && !new.recalled) new.copy(packet = old.packet) else new
    }
    return messages.values.sortedWith(messageOrder)
}

@Serializable
enum class SendState { WAITING, UPLOADING, SENDING, FAILED, UNCERTAIN }

@Serializable
data class Outgoing(
    val message: ChatMessage,
    val state: SendState = SendState.WAITING,
    val attempts: Int = 0,
    val reliable: Boolean = false,
    val localFile: String = "",
    val mime: String = "",
    val error: String = "",
    val floor: Long = 0
) {
    val key get() = message.clientId
    fun interrupted(): Outgoing = when (state) {
        SendState.SENDING -> when {
            !reliable -> copy(state = SendState.UNCERTAIN, error = "发送状态待确认")
            attempts >= 3 -> copy(state = SendState.FAILED, error = "未收到确认，点击重试")
            else -> copy(state = SendState.WAITING)
        }
        SendState.UPLOADING -> copy(state = SendState.WAITING)
        else -> this
    }
}

@Serializable
data class ChatPrefs(
    val muted: Set<String> = emptySet(),
    val privateAlerts: Boolean = true,
    val groupAlerts: Boolean = true,
    val mentions: Boolean = true,
    val hidePreview: Boolean = true,
    val contacts: Boolean = false
) {
    fun alerts(message: ChatMessage, me: Int) = message.fromId != me && !message.recalled &&
        message.room !in muted && when {
            message.room != HALL -> privateAlerts
            message.mentions(me) -> mentions
            else -> groupAlerts
        }
}

@Serializable
data class Directory(
    val people: Map<Int, Person> = emptyMap(),
    val notes: Map<Int, String> = emptyMap(),
    val pinned: Set<Int> = emptySet(),
    val aiId: Int = 0
) {
    fun name(id: Int, fallback: String = "") = notes[id].orEmpty().ifBlank {
        people[id]?.nickname.orEmpty().ifBlank {
            fallback.ifBlank { if (id == aiId) "小火人" else "用户 $id" }
        }
    }
    fun title(room: String, me: Int, fallback: String = "") =
        room.peer(me)?.let { name(it, fallback) } ?: "群聊大厅"
}

@Serializable
data class Unread(val counts: Map<String, Int> = emptyMap(), val mentionGroup: Boolean = false) {
    fun badge(muted: Set<String>) = counts.filterKeys { it !in muted }.values.sum()
    companion object {
        fun parse(j: JsonObject, me: Int) = Unread(
            j.obj("unread").filterKeys { it.visibleTo(me) }.mapValues { it.value.jsonPrimitive.intOrNull ?: 0 },
            j.yes("mentionGroup")
        )
    }
}
