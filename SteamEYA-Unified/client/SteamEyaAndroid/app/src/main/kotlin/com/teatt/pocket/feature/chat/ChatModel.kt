package com.teatt.pocket.feature.chat

import android.content.Context
import androidx.compose.runtime.*
import com.teatt.pocket.core.Api
import com.teatt.pocket.core.ApiException
import com.teatt.pocket.core.SessionState
import com.teatt.pocket.data.chat.*
import com.teatt.pocket.data.chat.local.ChatStore
import com.teatt.pocket.feature.chat.notification.ChatAlerts
import kotlinx.coroutines.*
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import kotlinx.serialization.encodeToString
import kotlinx.serialization.json.*

data class ChatAnchor(val id: Long, val offset: Int = 0)
data class Banner(val message: ChatMessage, val title: String)

/** 在 RootScreen 持有，每次切号或登出都关闭。页面本身没有自己的 socket。 */
class ChatModel(
    context: Context,
    val session: SessionState,
    val api: ChatApi = ChatApi(session)
) {
    val me = session.userId
    private val app = context.applicationContext
    private val root = SupervisorJob()
    private val scope = CoroutineScope(root + Dispatchers.Main.immediate + CoroutineExceptionHandler { _, _ ->
        notice("聊天数据加载失败，请重试")
    })
    private val store = ChatStore(app, me)
    private val alerts = ChatAlerts(app, me)
    private val writes = Mutex()
    private val sockets = ChatSocket(app, api, me, ::onState, ::onReady, ::onEvent)
    private val sync = ChatSync(me, api, store, { page, cursor -> ingest(page, cursor) }, ::revoke, ::setCounts)
    private val loaded = CompletableDeferred<Unit>()
    private var high = 0L

    var connection by mutableStateOf(Connection.CONNECTING)
        private set
    var extended by mutableStateOf(false)
        private set
    var foreground by mutableStateOf(false)
        private set
    var directory by mutableStateOf(Directory())
        private set
    var unread by mutableStateOf(Unread())
        private set
    var prefs by mutableStateOf(ChatPrefs())
        private set
    var drafts by mutableStateOf<Map<String, Draft>>(emptyMap())
        private set
    var isAdmin by mutableStateOf(false)
        private set
    var busy by mutableStateOf(true)
        private set
    var room by mutableStateOf<String?>(null)
        private set
    var timeline by mutableStateOf<List<ChatMessage>>(emptyList())
        private set
    var older by mutableStateOf(true)
        private set
    var newer by mutableStateOf(false)
        private set
    var historyLoading by mutableStateOf(false)
        private set
    var historyError by mutableStateOf("")
        private set
    var anchor by mutableStateOf<ChatAnchor?>(null)
        private set
    private var batch = UnreadBatch(0)
    internal var waitingForUnread by mutableStateOf(true)
        private set
    private var unreadLoaded = false
    internal var viewportAtBottom = false
    private var readTarget: Pair<String, ChatMessage>? = null
    var firstUnread by mutableIntStateOf(0)
        private set
    var banner by mutableStateOf<Banner?>(null)
    var hint by mutableStateOf<String?>(null)
    var conversationVisible by mutableStateOf(false)
    val latest = mutableStateMapOf<String, ChatMessage>()
    // 只给正在阅读的会话记录实时到达，历史、分页和补拉不会触发入场。
    // 在待发队列与已落盘时间线之间保留同一个气泡，避免快速回执造成闪烁。
    internal var confirming by mutableStateOf<Map<String, Outgoing>>(emptyMap())
        private set
    private val arrivals = linkedMapOf<Long, Long>()
    fun justArrived(id: Long) = arrivals[id]?.let { android.os.SystemClock.uptimeMillis() - it in 0..450 } == true
    internal val invites = InviteDeck(scope, me, session.token)
    internal val ai = PrivateAi(api)
    internal val compressing = mutableStateMapOf<String, String>()
    internal val streamOrder = mutableStateMapOf<String, Long>()
    private var nextStream = 0L
    private val finishedStreams = linkedSetOf<String>()
    private val quizRequests = mutableSetOf<Long>()
    val streams = mutableStateMapOf<String, ChatMessage>()
    val packets = mutableStateMapOf<Long, JsonObject>()
    val tombstones = mutableStateMapOf<Long, Boolean>()
    val peerReads = mutableStateMapOf<String, ReadPosition>()
    private val mine = mutableMapOf<String, ReadPosition>()
    private val positions = mutableMapOf<String, ChatAnchor>()
    private val alerted = linkedSetOf<Long>()
    private var historyJob: Job? = null
    private var draftJob: Job? = null
    private var countsJob: Job? = null
    private var contactsJob: Job? = null
    private var alertJob: Job? = null
    private var toastJob: Job? = null
    private var readJob: Job? = null
    private var started = false

    val queue: MessageQueue = MessageQueue(app, session, scope, store, api, sockets::send, { high }, { target ->
        scope.launch { refreshHistory(target, matchEcho = true) }
    }, ::notice)

    fun start() {
        if (started) return
        started = true
        scope.launch {
            val cached = store.load()
            cached.summaries.forEach(::summarize)
            prefs = cached.prefs
            drafts = cached.drafts
            directory = cached.directory
            unread = cached.unread
            queue.restore(cached.pending)
            loaded.complete(Unit)
            busy = false
            refreshPeople()
            launch { store.trim() }
            launch {
                delay(4000)
                if (connection == Connection.CONNECTING || connection == Connection.RETRYING) {
                    quietly { sync.update(false) }
                }
            }
            sockets.run()
        }
    }

    fun close() {
        if (!root.isActive) return
        val savedDrafts = drafts
        sockets.stop()
        invites.clear()
        root.cancel()
        alerts.clear()
        // 在所有旧账号任务结束后再关库，最后一笔草稿也要落盘。
        CoroutineScope(Dispatchers.IO).launch {
            root.join()
            try {
                if (loaded.isCompleted) store.save("drafts", Api.format.encodeToString(savedDrafts))
            } finally { store.finish() }
        }
    }

    fun lifecycle(resumed: Boolean) {
        val was = foreground
        foreground = resumed
        if (!resumed) {
            // Roster and privileges are foreground-only, never a durable chat preview.
            invites.clear()
            persistDrafts()
            readJob?.cancel()
            banner = null
        } else if (!was && loaded.isCompleted) {
            invites.refreshVisible()
            if (connection == Connection.CONNECTED) refresh() else sockets.reconnect()
        }
    }

    fun notice(text: String) {
        toastJob?.cancel()
        hint = text
        toastJob = scope.launch { delay(3200); hint = null }
    }

    private suspend fun quietly(action: suspend () -> Unit) {
        try { action() } catch (e: Exception) { currentCoroutineContext().ensureActive() }
    }

    fun refresh() {
        sockets.reconnect()
        if (busy) return
        scope.launch {
            busy = true
            try {
                refreshPeople()
                sync.update(extended)
                room?.let { refreshHistory(it); refreshReads(it) }
            } catch (e: Exception) {
                ensureActive()
                notice("刷新失败，正在显示本地记录")
            } finally { busy = false }
        }
    }

    private fun onState(value: Connection) {
        connection = value
        if (value == Connection.CONNECTED) invites.refreshVisible()
        if (value == Connection.EXPIRED) invites.clear()
        queue.connection(value == Connection.CONNECTED, extended)
        if (value == Connection.RETRYING || value == Connection.EXPIRED) {
            streams.clear(); compressing.clear(); streamOrder.clear()
            if (value == Connection.EXPIRED) notice("登录已过期，请重新登录")
        }
    }

    private suspend fun onReady(v2: Boolean) {
        extended = v2
        if (contactsJob?.isActive != true) refreshPeople()
        if (!isAdmin) scope.launch {
            quietly { isAdmin = api.get("/api/auth/me").obj("user").yes("isAdmin") }
        }
        try {
            sync.update(extended)
        } catch (e: Exception) {
            currentCoroutineContext().ensureActive()
            notice("部分记录暂未同步，稍后将重试")
            scope.launch { delay(15_000); quietly { sync.update(extended) } }
        }
        room?.let { target ->
            scope.launch {
                refreshReads(target)
                if (!historyLoading) refreshHistory(target, matchEcho = !extended)
            }
        }
        if (!extended) {
            queue.items.values.filter { it.state == SendState.UNCERTAIN }.map { it.message.room }
                .distinct().forEach { target -> quietly { refreshHistory(target, matchEcho = true) } }
        }
        refreshCounts()
    }

    private fun summarize(message: ChatMessage) {
        high = maxOf(high, message.id)
        val old = latest[message.room]
        if (old == null || old.position <= message.position) latest[message.room] = message
        if (message.recalled) tombstones[message.id] = true
        if (message.packetId > 0 && message.packet != null) packets[message.packetId] = message.packet
    }

    private suspend fun ingest(
        messages: List<ChatMessage>, cursors: Map<String, Long> = emptyMap(),
        matchEcho: Boolean = false, merge: Boolean = true
    ): List<ChatMessage> = writes.withLock {
        val before = queue.items.toMap()
        val mapped = messages.filter { it.room.visibleTo(me) && it.id > 0L }.map { queue.correlate(it, matchEcho) }
        confirming = before.filterKeys { it !in queue.items }
        val saved = try { store.insert(mapped, cursors) } finally { confirming = emptyMap() }
        saved.forEach { message ->
            if (message.streamId.isNotEmpty()) {
                streams.remove(message.streamId); streamOrder.remove(message.streamId); compressing.remove(message.streamId)
                finishedStreams.add(message.streamId)
                if (finishedStreams.size > 200) finishedStreams.remove(finishedStreams.first())
            }
            summarize(message)
        }
        if (merge && room != null && !newer) {
            val forRoom = saved.filter { it.room == room }
            if (forRoom.isNotEmpty()) timeline = mergeMessages(timeline, forRoom)
        }
        queue.resumeSending()
        saved
    }

    private suspend fun revoke(ids: List<Long>, cursor: Long?) = writes.withLock {
        store.recall(ids, cursor)
        val removed = ids.toSet()
        val active = room
        if (active != null && batch.total > 0) {
            batch.recalled(timeline, me, mine[active], removed)
            firstUnread = batch.remaining
        }
        removed.forEach { tombstones[it] = true; invites.forget(it) }
        timeline = timeline.map { if (it.id in removed) it.recalledFor(me) else it }
        latest.values.toList().filter { it.id in removed }.forEach { latest[it.room] = it.recalledFor(me) }
        if (banner?.message?.id in removed) banner = null
    }

    private suspend fun onEvent(data: JsonObject) {
        when (data.str("type")) {
            "eat_invite_update" -> {
                val id = data.long("inviteId")
                val target = data.str("room")
                if (foreground && id > 0 && id == data.long("messageId") && target == room && target.visibleTo(me))
                    invites.invalidate(target, id)
            }
            "online" -> presence(data)
            "chat", "chat_ack" -> {
                val ack = data.str("type") == "chat_ack"
                val msg = ChatMessage.parse(if (ack) data.obj("message") else data)
                if (msg.id <= 0 || !msg.room.visibleTo(me)) return
                val seen = latest[msg.room]?.id == msg.id || msg.id in alerted || timeline.any { it.id == msg.id }
                if (!ack && !seen && msg.fromId != me && msg.room == room && conversationVisible &&
                    !msg.recalled && msg.streamId.isBlank()) {
                    arrivals[msg.id] = android.os.SystemClock.uptimeMillis()
                    if (arrivals.size > 32) arrivals.remove(arrivals.keys.first())
                }
                val saved = ingest(listOf(msg), matchEcho = !extended).firstOrNull() ?: return
                if (!ack && !seen && msg.fromId != me && !saved.recalled) {
                    val inView = room == msg.room && foreground && conversationVisible && !newer
                    val following = inView && viewportAtBottom && firstUnread == 0
                    if (room == msg.room && !following) {
                        batch.total++
                        firstUnread = batch.remaining
                    }
                    val counts = unread.counts.toMutableMap()
                    if (!following) counts[msg.room] = (counts[msg.room] ?: 0) + 1
                    unread = Unread(counts, unread.mentionGroup || (!following && msg.mentions(me)))
                    notify(saved)
                    if (!following) refreshCounts()
                }
            }
            "chat_error" -> queue.reject(data.str("clientMessageId"), data.str("reason"))
            "recall" -> {
                revoke(listOf(data.long("id")), null)
                alerts.dismiss(data.str("room"))
                refreshCounts()
            }
            "recall_fail" -> notice(data.str("reason"))
            "read" -> {
                onRead(data.str("room"), data)
                if (data.int("userId") == me) refreshCounts()
            }
            "ai_stream" -> stream(data)
            "redpacket" -> {
                val id = data.long("packetId")
                val packet = packets[id] ?: return
                packets[id] = JsonObject(packet + data.filterKeys { it == "grabbedCount" || it == "status" })
            }
        }
    }

    private fun stream(data: JsonObject) {
        val key = data.str("streamId")
        if (key.isBlank() || key in finishedStreams) return
        when (data.str("phase")) {
            "compress" -> {
                val target = data.str("room")
                if (target.peer(me) == null) return
                if (data.str("stage") == "start") compressing[key] = target else compressing.remove(key)
            }
            "start" -> {
                val m = ChatMessage.parse(data)
                if (m.room.visibleTo(me) && key !in streams) {
                    streamOrder[key] = ++nextStream
                    streams[key] = m
                }
            }
            "delta", "error" -> {
                val old = streams[key] ?: return
                streams[key] = old.copy(content = old.content + data.str("text"))
            }
        }
    }

    private fun notify(message: ChatMessage) {
        if (!alerted.add(message.id)) return
        if (alerted.size > 500) alerted.remove(alerted.first())
        if (!prefs.alerts(message, me) || (foreground && conversationVisible && room == message.room)) return
        val sender = directory.name(message.fromId, message.fromName)
        val title = if (message.room == HALL) "群聊大厅 · $sender" else sender
        if (foreground) {
            banner = Banner(message, title)
            alertJob?.cancel()
            alertJob = scope.launch { delay(4000); banner = null }
        } else alerts.show(message, title, prefs.hidePreview)
    }

    private fun refreshPeople() {
        contactsJob?.cancel()
        contactsJob = scope.launch {
            quietly {
                val contacts = api.get("/api/contacts")
                val notes = contacts.obj("notes").entries.mapNotNull { (key, value) ->
                    key.toIntOrNull()?.let { it to value.jsonPrimitive.content }
                }.toMap()
                val pinned = contacts.arr("pinned").mapNotNull { it.jsonPrimitive.intOrNull }.toSet()
                directory = directory.copy(notes = notes, pinned = pinned, aiId = contacts.int("aiId"))
                saveDirectory()
            }
            quietly {
                val people = api.get("/api/users").objects("users").map(Person::parse).associateBy { it.id }
                directory = directory.copy(people = people)
                saveDirectory()
            }
        }
    }

    private fun presence(data: JsonObject) {
        val online = data.objects("users").map(Person::parse).associateBy { it.id }
        val people = directory.people.mapValues { (id, person) ->
            person.copy(online = id in online, activity = online[id]?.activity.orEmpty(),
                title = online[id]?.title ?: person.title, titleColor = online[id]?.titleColor ?: person.titleColor)
        }.toMutableMap()
        online.values.forEach { if (it.id !in people) people[it.id] = it.copy(online = true) }
        directory = directory.copy(people = people)
    }

    private suspend fun saveDirectory() {
        val snapshot = directory
        val body = withContext(Dispatchers.Default) { Api.format.encodeToString(snapshot) }
        store.save("directory", body)
    }

    fun setContact(id: Int, note: String? = null, pin: Boolean? = null) {
        scope.launch {
            try {
                val result = api.post(if (pin != null) "/api/contacts/pin" else "/api/contacts/note",
                    buildJsonObject {
                        put("peerId", id)
                        if (pin != null) put("pinned", pin) else put("note", note?.trim().orEmpty().take(30))
                    })
                directory = if (pin == null) directory.copy(notes = directory.notes + (id to result.str("note")))
                    else directory.copy(pinned = if (pin) directory.pinned + id else directory.pinned - id)
                saveDirectory()
                if (pin == null) notice("备注已保存")
            } catch (e: Exception) {
                ensureActive()
                notice(e.message ?: "保存失败")
            }
        }
    }

    fun settings(value: ChatPrefs) {
        prefs = value
        if (banner?.message?.room in value.muted) banner = null
        value.muted.forEach { alerts.dismiss(it) }
        scope.launch { store.save("prefs", Api.format.encodeToString(value)) }
    }

    fun mute(target: String) {
        settings(prefs.copy(muted = if (target in prefs.muted) prefs.muted - target else prefs.muted + target))
    }

    private fun setCounts(value: Unread) {
        val old = unread
        unreadLoaded = true
        val target = room
        // Only install a server snapshot once per opening. A stale reply must not re-grow a consumed batch.
        if (target != null && waitingForUnread) {
            resetBatch(value.counts[target] ?: 0)
            waitingForUnread = false
        }
        unread = value
        old.counts.keys.filter { (value.counts[it] ?: 0) == 0 }.forEach { alerts.dismiss(it) }
        scope.launch { store.save("unread", Api.format.encodeToString(value)) }
    }

    private fun refreshCounts() {
        countsJob?.cancel()
        countsJob = scope.launch {
            delay(400)
            quietly { setCounts(Unread.parse(api.get("/api/unread"), me)) }
        }
    }

    private fun onRead(target: String, data: JsonObject) {
        val pos = ReadPosition.parse(data)
        val user = data.int("userId")
        if (user == me) {
            mine[target] = maxOf(mine[target] ?: ReadPosition(), pos)
            if (target == room && latest[target]?.let { pos.covers(it) } == true) resetBatch(0)
        } else if (user == target.peer(me)) {
            peerReads[target] = maxOf(peerReads[target] ?: ReadPosition(), pos)
        }
    }

    private suspend fun refreshReads(target: String) = quietly {
        api.get("/api/read-state", mapOf("room" to target)).objects("states").forEach { onRead(target, it) }
    }

    /** 由真正可见的最后一条气泡驱动，旧协议必须在列表末尾才标记已读。 */
    fun markVisible(target: String, message: ChatMessage, atBottom: Boolean) {
        if (target != room || message.room != target || message.id == 0L || !foreground ||
            !conversationVisible || historyLoading || (!extended && (!atBottom || newer))) return
        if (waitingForUnread || firstUnread > 0 || mine[target]?.covers(message) == true) return
        val sending = readTarget
        if (readJob?.isActive == true && sending?.first == target && sending.second.position >= message.position) return
        readTarget = target to message
        readJob?.cancel()
        readJob = scope.launch {
            delay(320)
            if (!foreground || !conversationVisible || target != room || historyLoading) return@launch
            if (!extended && latest[target]?.id != message.id) return@launch
            quietly {
                val result = api.post("/api/read", buildJsonObject {
                    put("room", target)
                    if (extended) put("lastVisibleMessageId", message.id)
                })
                mine[target] = maxOf(mine[target] ?: ReadPosition(), ReadPosition.parse(result))
                setCounts(Unread.parse(result, me))
                if (room == target && latest[target]?.let { mine[target]?.covers(it) } == true) resetBatch(0)
            }
        }
    }

    fun draft(target: String) = drafts[target] ?: Draft()

    fun edit(target: String, value: Draft) {
        drafts = if (value.text.isEmpty()) drafts - target else drafts + (target to value)
        draftJob?.cancel()
        draftJob = scope.launch { delay(250); persistDrafts() }
    }

    private fun persistDrafts() {
        if (!loaded.isCompleted) return
        val saved = drafts
        scope.launch { store.save("drafts", Api.format.encodeToString(saved)) }
    }

    fun canQuizAction(message: ChatMessage): Boolean {
        val peer = message.room.peer(me) ?: return false
        return message.room == room && peer == message.fromId &&
            (peer == directory.aiId || directory.people[peer]?.isAi == true) &&
            ai.enabled && ai.error.isBlank() && ai.data?.yes("quizEnabled") == true && ai.data?.yes("quizMode") == true &&
            message.id > 0 && !message.recalled && message.kind == "text" && message.content.isNotBlank()
    }
    fun quizAction(message: ChatMessage, action: String) {
        if (!canQuizAction(message) || action !in setOf("shorten", "regenerate") || !quizRequests.add(message.id)) return
        scope.launch {
            try {
                api.post("/api/ai/quiz/action", buildJsonObject { put("messageId", message.id); put("action", action) })
                notice("已提交，请在当前私聊查看回复")
            } catch (e: Exception) { ensureActive(); notice(e.message ?: "提交失败") }
            finally { quizRequests.remove(message.id) }
        }
    }

    fun sendText(target: String) {
        if (ai.writing && target.peer(me)?.let { it == directory.aiId || directory.people[it]?.isAi == true } == true)
            return notice("正在保存 AI 设置，请稍后发送")
        val draft = draft(target)
        if (draft.text.isBlank()) return
        if (draft.text.length > 4000) return notice("单条消息最多 4000 字")
        draftJob?.cancel()
        drafts = drafts - target
        queue.text(target, draft, drafts)
        if (newer) jump(0)
    }

    fun recall(message: ChatMessage) {
        if (connection != Connection.CONNECTED || !sockets.send(buildJsonObject {
                put("type", "recall")
                put("id", message.id)
            })) notice("连接已断开，请稍后再试")
    }

    fun title(target: String): String {
        val msg = latest[target]
        return directory.title(target, me, msg?.takeIf { it.fromId != me }?.fromName.orEmpty())
    }

    fun open(target: String, message: Long = 0) {
        if (!target.visibleTo(me)) return
        banner = null
        alerts.dismiss(target)
        historyJob?.cancel()
        readJob?.cancel()
        arrivals.clear()
        room = target
        resetBatch(if (message == 0L) unread.counts[target] ?: 0 else 0)
        waitingForUnread = message == 0L && !unreadLoaded
        viewportAtBottom = false
        timeline = emptyList()
        anchor = null
        newer = false
        older = true
        val saved = if (message > 0) ChatAnchor(message) else positions[target]
        historyJob = scope.launch {
            historyLoading = true
            historyError = ""
            try {
                loaded.await()
                if (waitingForUnread && batch.total == 0) resetBatch(unread.counts[target] ?: 0)
                val cached = store.recent(target)
                if (cached.isNotEmpty()) timeline = mergeMessages(timeline, cached)
                launch { refreshReads(target) }
                if (saved != null && saved.id > 0) locate(target, saved)
                else loadLatest(target)
            } catch (e: Exception) {
                ensureActive()
                historyError = "暂时无法加载，点此重试"
            } finally { if (isActive) historyLoading = false }
        }
    }

    fun rememberPosition(target: String, value: ChatAnchor?) {
        if (value != null && value.id > 0) positions[target] = value else positions.remove(target)
    }

    fun leave() {
        historyJob?.cancel()
        readJob?.cancel()
        persistDrafts()
        room = null
        conversationVisible = false
        timeline = emptyList()
        historyLoading = false
        anchor = null
    }

    fun consumedAnchor() { anchor = null }
    private fun resetBatch(count: Int) { batch = UnreadBatch(count); firstUnread = count }

    fun acceptLatest() { waitingForUnread = false; resetBatch(0) }

    internal fun observeUnread(target: String, visibleIds: Set<Long>, towardsOlder: Boolean, bottom: Boolean) {
        if (room != target || !foreground || !conversationVisible || historyLoading) return
        viewportAtBottom = bottom
        if (waitingForUnread || firstUnread == 0 || newer) return
        val last = batch.observe(timeline, me, mine[target], visibleIds, towardsOlder)
        if (last != null) {
            resetBatch(0)
            markVisible(target, last, bottom)
        } else firstUnread = batch.remaining
    }

    private suspend fun loadLatest(target: String, reset: Boolean = false) {
        val result = api.history(target)
        val saved = ingest(result.messages(), merge = false)
        if (room != target) return
        // 缓存和本次页面之间可能隔着尚未加载的记录，不能把不连续的两段直接拼起来。
        val boundary = saved.lastOrNull()?.position ?: ReadPosition()
        val live = timeline.filter { it.position > boundary }
        timeline = mergeMessages(saved, live)
        older = result.yes("hasMore")
        newer = false
        if (reset) anchor = ChatAnchor(0)
    }

    private suspend fun refreshHistory(target: String, matchEcho: Boolean = false) = quietly {
        val result = api.history(target)
        ingest(result.messages(), matchEcho = matchEcho)
    }

    private suspend fun locate(target: String, requested: ChatAnchor) {
        val batchEnd = latest[target]
        val result = try {
            api.history(target, around = requested.id)
        } catch (e: ApiException) {
            if (e.code != 404) throw e
            notice("该消息已不可用")
            loadLatest(target, true)
            return
        }
        val anchorId = result.long("anchorId")
        if (anchorId > 0) {
            val page = ingest(result.messages(), merge = false)
            if (room != target) return
            older = result.yes("hasMore")
            newer = result.yes("hasNewer")
            timeline = if (newer) page else mergeMessages(page, timeline.filter {
                it.position > (page.lastOrNull()?.position ?: ReadPosition())
            })
            anchor = requested.copy(id = anchorId)
        } else {
            // 旧服务器忽略 around。利用原有双游标找到消息，始终允许一键回到最新。
            var data = result
            var page = data.messages()
            var attempts = 0
            val count = batch.total
            while (data.yes("hasMore") && attempts++ < 8 && page.isNotEmpty() &&
                (if (requested.id < 0) page.count { it.fromId != me && !it.recalled } < count else page.none { it.id == requested.id })) {
                data = api.history(target, before = page.first().position, limit = 150)
                page = data.messages() + page
            }
            val saved = ingest(page, merge = false)
            timeline = mergeMessages(saved, timeline.filter { it.position > (saved.lastOrNull()?.position ?: ReadPosition()) })
            older = data.yes("hasMore")
            newer = false
            val hit = if (requested.id > 0) saved.find { it.id == requested.id }
                else saved.filter { it.fromId != me && !it.recalled }.asReversed().getOrNull(count - 1)
            if (hit != null) anchor = requested.copy(id = hit.id)
            else notice("当前网关暂时无法定位该消息")
        }
        if (requested.id == -1L) {
            val end = batchEnd
            acceptLatest()
            if (end != null && extended) scope.launch {
                // locate() is still marked loading until its caller returns.
                yield()
                if (room == target) markVisible(target, end, false)
            }
        }
    }

    fun jump(id: Long) {
        val target = room ?: return
        readJob?.cancel()
        historyJob?.cancel()
        historyJob = scope.launch {
            historyLoading = true
            historyError = ""
            try {
                if (id == 0L) loadLatest(target, true) else locate(target, ChatAnchor(id))
            } catch (e: Exception) {
                ensureActive()
                notice("暂时无法加载这段记录")
            } finally { if (isActive) historyLoading = false }
        }
    }

    fun page(forward: Boolean = false) {
        val target = room ?: return
        if (historyLoading || (if (forward) !newer else !older)) return
        val boundary = (if (forward) timeline.lastOrNull() else timeline.firstOrNull())?.position ?: return
        historyJob = scope.launch {
            historyError = ""
            historyLoading = true
            try {
                val result = if (forward) api.history(target, after = boundary) else api.history(target, before = boundary)
                val messages = ingest(result.messages(), merge = false)
                if (room != target) return@launch
                timeline = mergeMessages(timeline, messages)
                if (forward) {
                    newer = result.yes("hasNewer")
                    if (!newer) refreshHistory(target)
                } else older = result.yes("hasMore")
            } catch (e: Exception) {
                ensureActive()
                val page = if (forward) emptyList() else store.recent(target, boundary)
                if (page.isEmpty()) historyError = "无法加载更多，点此重试"
                else timeline = mergeMessages(timeline, page)
            } finally { if (isActive) historyLoading = false }
        }
    }
}
