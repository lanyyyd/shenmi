package com.teatt.pocket.data.chat

import android.content.Context
import android.net.Uri
import androidx.compose.runtime.mutableStateMapOf
import com.teatt.pocket.core.SessionState
import com.teatt.pocket.data.chat.local.ChatStore
import kotlinx.coroutines.*
import kotlinx.serialization.json.JsonObject
import java.io.File
import java.util.UUID

/** 每个房间串行确认。只有网关已声明支持去重时，才允许重发曾经交给 socket 的消息。 */
class MessageQueue(
    private val context: Context,
    private val session: SessionState,
    private val scope: CoroutineScope,
    private val store: ChatStore,
    private val api: ChatApi,
    private val send: (JsonObject) -> Boolean,
    private val floor: () -> Long,
    private val checkHistory: suspend (String) -> Unit,
    private val notice: (String) -> Unit
) {
    val items = mutableStateMapOf<String, Outgoing>()
    val progress = mutableStateMapOf<String, Int>()
    private val jobs = mutableMapOf<String, Job>()
    private val uncommitted = mutableSetOf<String>()
    private var connected = false
    private var reliable = false

    fun restore(saved: List<Outgoing>) {
        saved.forEach { items[it.key] = it }
    }

    private fun newMessage(room: String) = ChatMessage(
        room, session.userId, session.nickname, System.currentTimeMillis(),
        fromAvatar = session.avatar, fromLevel = session.level, clientId = UUID.randomUUID().toString()
    )

    fun text(room: String, draft: Draft, remaining: Map<String, Draft>) {
        val message = newMessage(room).copy(
            content = draft.text.trim(), mentions = draft.mentions.keys.toList()
        )
        enqueue(Outgoing(message), remaining)
    }

    fun sticker(room: String, sticker: Sticker) {
        enqueue(Outgoing(newMessage(room).copy(
            kind = "sticker", filePath = sticker.url, fileName = sticker.name,
            fileSize = sticker.size, stickerId = sticker.id
        )))
    }

    fun attach(room: String, uri: Uri) {
        scope.launch {
            try {
                val source = stageAttachment(context, session.userId, uri, false)
                val kind = when (source.mime.substringBefore('/')) {
                    "image" -> "image"
                    "video" -> "video"
                    else -> "file"
                }
                val message = newMessage(room).copy(
                    kind = kind, fileName = source.name, fileSize = source.file.length()
                )
                enqueue(Outgoing(message, localFile = source.file.path, mime = source.mime))
            } catch (e: Exception) {
                ensureActive()
                notice(e.message ?: "选择文件失败")
            }
        }
    }

    private fun enqueue(item: Outgoing, drafts: Map<String, Draft>? = null) {
        require(item.message.room.visibleTo(session.userId))
        uncommitted += item.key
        items[item.key] = item
        scope.launch {
            try {
                store.queue(item, drafts)
            } catch (e: Exception) {
                ensureActive()
                if (item.key in items) items[item.key] = item.copy(state = SendState.FAILED, error = "本地保存失败")
            } finally {
                uncommitted -= item.key
                pump()
            }
        }
    }

    private suspend fun update(item: Outgoing) {
        if (item.key !in items) throw CancellationException()
        items[item.key] = item
        store.queue(item)
        currentCoroutineContext().ensureActive()
    }

    fun connection(available: Boolean, supportsAck: Boolean) {
        connected = available
        reliable = supportsAck
        if (!connected) {
            items.values.toList().filter { it.state == SendState.SENDING }.forEach {
                jobs.remove(it.key)?.cancel()
                enqueue(it.interrupted())
            }
        } else pump()
    }

    private fun pump() {
        if (!connected || !scope.isActive) return
        val inFlight = items.values.filter { it.state == SendState.SENDING || it.state == SendState.UPLOADING ||
            it.key in jobs }.mapTo(mutableSetOf()) { it.message.room }
        for (item in items.values.sortedBy { it.message.createdAt }) {
            if (item.state != SendState.WAITING || !inFlight.add(item.message.room)) continue
            if (item.key in uncommitted || jobs.size >= 3) continue
            val job = scope.launch(start = CoroutineStart.LAZY) {
                try {
                    process(item)
                } catch (e: Exception) {
                    ensureActive()
                    items[item.key]?.let { current ->
                        update(current.copy(state = SendState.FAILED, error = e.message ?: "发送失败"))
                    }
                } finally {
                    if (jobs[item.key] == coroutineContext.job) {
                        jobs.remove(item.key)
                        progress.remove(item.key)
                        pump()
                    }
                }
            }
            jobs[item.key] = job
            job.start()
        }
    }

    private suspend fun process(original: Outgoing) {
        var item = original
        if (item.localFile.isNotEmpty() && item.message.filePath.isEmpty()) {
            update(item.copy(state = SendState.UPLOADING))
            val source = UploadSource(File(item.localFile), item.message.fileName, item.mime)
            val result = api.upload(source, false) { percent ->
                scope.launch { if (items[item.key]?.state == SendState.UPLOADING) progress[item.key] = percent }
            }
            val path = result.str("url")
            check(path.isNotBlank()) { "上传未完成" }
            val kind = when {
                result.yes("isImage") -> "image"
                result.yes("isVideo") -> "video"
                else -> "file"
            }
            item = item.copy(message = item.message.copy(
                kind = kind, filePath = path, fileThumb = result.str("thumbUrl"),
                fileName = result.str("name").ifBlank { item.message.fileName }
            ), localFile = "")
            // 将 URL 落盘后才发消息。重试只重发 WS，不重复上传。
            update(item)
            source.file.delete()
        }
        if (!connected) return
        if (item.attempts > 0 && (!item.reliable || !reliable)) {
            update(item.copy(state = SendState.UNCERTAIN, error = "发送状态待确认"))
            return
        }
        val sending = item.copy(state = SendState.SENDING, attempts = item.attempts + 1,
            reliable = reliable, floor = floor())
        update(sending)
        if (!connected || !send(sending.message.frame())) {
            update(if (sending.attempts >= 3) sending.copy(state = SendState.FAILED, error = "未能连接到服务器")
                else item.copy(attempts = sending.attempts, reliable = true))
            delay(1200)
            return
        }
        delay(14_000)
        if (!sending.reliable) checkHistory(sending.message.room)
        if (sending.key in items) update(sending.interrupted())
    }

    /** 返回已关联的消息。新版即使先收到历史、再收到回执，SQLite 也只记录一次。 */
    fun correlate(echo: ChatMessage, legacy: Boolean): ChatMessage {
        if (echo.fromId != session.userId) return echo
        val item = if (echo.clientId.isNotBlank()) items[echo.clientId] else if (legacy) {
            items.values.filter {
                !it.reliable && it.state in setOf(SendState.SENDING, SendState.UNCERTAIN) &&
                    echo.id > it.floor && it.message.matchesEcho(echo)
            }.minByOrNull { it.message.createdAt }
        } else null
        if (item == null || item.message.room != echo.room) return echo
        jobs.remove(item.key)?.cancel()
        progress.remove(item.key)
        items.remove(item.key)
        return echo.copy(clientId = item.key)
    }

    fun resumeSending() = pump()

    fun reject(key: String, reason: String) {
        val old = items[key] ?: return
        jobs.remove(key)?.cancel()
        enqueue(old.copy(state = SendState.FAILED, error = reason))
    }

    fun retry(key: String) {
        val item = items[key] ?: return
        if (item.state != SendState.FAILED && item.state != SendState.UNCERTAIN) return
        enqueue(item.copy(state = SendState.WAITING, attempts = 0, error = ""))
    }

    fun cancel(key: String) {
        val item = items.remove(key) ?: return
        jobs.remove(key)?.cancel()
        progress.remove(key)
        scope.launch {
            store.cancel(key)
            if (item.localFile.isNotBlank()) withContext(Dispatchers.IO) { File(item.localFile).delete() }
            pump()
        }
    }
}
