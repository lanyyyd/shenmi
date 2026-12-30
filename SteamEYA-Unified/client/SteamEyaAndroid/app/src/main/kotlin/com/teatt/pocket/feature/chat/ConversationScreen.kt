package com.teatt.pocket.feature.chat

import com.teatt.pocket.ui.motion.*
import androidx.activity.compose.BackHandler
import androidx.activity.compose.PredictiveBackHandler
import androidx.compose.animation.*
import androidx.compose.animation.core.Animatable
import androidx.compose.animation.core.tween
import kotlinx.coroutines.CancellationException
import androidx.compose.foundation.*
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.*
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.*
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import coil3.compose.AsyncImage
import com.teatt.pocket.core.Api
import com.teatt.pocket.data.chat.*
import com.teatt.pocket.ui.BrandPink
import com.teatt.pocket.ui.BrandViolet
import kotlinx.coroutines.launch
import androidx.compose.foundation.gestures.detectTapGestures
import androidx.compose.foundation.interaction.collectIsDraggedAsState
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.platform.LocalFocusManager
import androidx.compose.ui.platform.LocalSoftwareKeyboardController
import kotlinx.coroutines.delay

private enum class Overlay { DETAILS, SEARCH, MEMBERS, MENTIONS, SEND_PACKET, PRIVATE_AI, GROUP_FILES }

@Composable
fun ConversationScreen(model: ChatModel, room: String, covered: Boolean, slide: Animatable<Float, androidx.compose.animation.core.AnimationVector1D>? = null) {
    var media by remember(room) { mutableStateOf<ChatMessage?>(null) }
    val picture = media?.takeIf { it.kind == "image" || it.kind == "sticker" }
    val m = LocalMotion.current
    SharedTransitionLayout(Modifier.fillMaxSize()) {
        CompositionLocalProvider(LocalPhotos provides PhotoTransition(this, picture?.key),
            LocalBubbleOrigin provides remember(room) { BubbleOrigin() }) {
            ConversationBody(model, room, covered, slide, media) { media = it }
            androidx.compose.animation.AnimatedVisibility(picture != null,
                enter = fadeIn(tween(m.ms(210))), exit = fadeOut(tween(m.ms(if (m.prefs.media) 315 else 130)))) {
                val retained = remember { picture }
                (picture ?: retained)?.let { MediaDialog(model, it) { media = null } }
            }
        }
    }
}

@Composable
private fun ConversationBody(model: ChatModel, room: String, covered: Boolean,
    slide: Animatable<Float, androidx.compose.animation.core.AnimationVector1D>?,
    media: ChatMessage?, show: (ChatMessage?) -> Unit) {
    val hall = room == HALL
    val peer = room.peer(model.me)?.let { model.directory.people[it] }
    val aiRoom = !hall && (peer?.isAi == true || room.peer(model.me) == model.directory.aiId)
    LaunchedEffect(model, room, aiRoom, model.foreground) {
        if (aiRoom && model.foreground) model.ai.refresh()
    }
    val subtitle = if (hall) "${model.directory.people.values.count { it.online }} 人在线"
        else if (aiRoom && room in model.compressing.values) "正在压缩上下文…"
        else if (aiRoom && model.ai.enabled && model.ai.data?.yes("quizMode") == true && model.ai.data?.yes("quizEnabled") == true) "刷题模式 · 文字 / 题图"
        else if (aiRoom) "AI 助手"
        else if (peer?.online == true) peer.activity.ifBlank { "在线" } else "离线"
    var overlay by remember { mutableStateOf<Overlay?>(null) }
    var contact by remember { mutableStateOf<Person?>(null) }
    var menu by remember { mutableStateOf<ChatMessage?>(null) }
    var packet by remember { mutableLongStateOf(0) }
    var invite by remember(model, room) { mutableStateOf<ChatMessage?>(null) }
    var panel by remember { mutableStateOf(Panel.NONE) }
    var composerDialog by remember { mutableStateOf(false) }
    val list = rememberLazyListState()
    val focus = LocalFocusManager.current
    val keyboard = LocalSoftwareKeyboardController.current
    val ime = WindowInsets.ime.getBottom(LocalDensity.current) > 0

    val motion = LocalMotion.current
    val scope = rememberCoroutineScope()
    var leaving by remember { mutableStateOf(false) }
    var draggingBack by remember { mutableStateOf(false) }
    val visible = !leaving && !draggingBack && !covered && overlay == null && contact == null && menu == null && media == null &&
        packet == 0L && invite == null && !composerDialog
    DisposableEffect(visible) {
        model.conversationVisible = visible
        onDispose { model.conversationVisible = false }
    }

    fun hideInput() {
        focus.clearFocus()
        keyboard?.hide()
        panel = Panel.NONE
    }

    fun back() {
        if (panel != Panel.NONE || ime) { hideInput(); return }
        if (leaving || model.room != room) return
        leaving = true
        model.conversationVisible = false
        scope.launch {
            slide?.animateTo(0f, tween(motion.ms((250 * slide.value).toInt())))
            if (model.room == room) model.leave()
        }
    }

    fun mention(person: Person?) {
        val id = person?.id?.toString() ?: "all"
        val name = person?.nickname ?: "所有人"
        model.edit(room, model.draft(room).mention(id, name))
    }

    val inputOpen = ime || panel != Panel.NONE
    BackHandler(enabled = visible && inputOpen, onBack = ::hideInput)
    PredictiveBackHandler(enabled = (visible || draggingBack) && !inputOpen) { events ->
        try {
            events.collect { event ->
                if (slide != null && motion.full) {
                    draggingBack = true
                    slide.snapTo(1f - event.progress.coerceIn(0f, 1f))
                }
            }
            draggingBack = false
            back()
        } catch (cancel: CancellationException) {
            if (draggingBack) scope.launch {
                try { slide?.animateTo(1f, tween(motion.ms(185))) }
                finally { draggingBack = false }
            }
        }
    }
    BackHandler(enabled = leaving) {}
    Surface(Modifier.fillMaxSize(), color = MaterialTheme.colorScheme.background) {
        Column(Modifier.fillMaxSize().statusBarsPadding().navigationBarsPadding().imePadding()) {
            Header(model.title(room), ::back, subtitle) {
                IconButton(onClick = { hideInput(); overlay = Overlay.DETAILS }) {
                    Icon(Icons.Filled.MoreHoriz, "聊天详情")
                }
            }
            ConnectionBar(model)
            if (model.firstUnread > 0 && !model.historyLoading) {
                Row(Modifier.testTag("unread-strip").fillMaxWidth().background(MaterialTheme.colorScheme.surfaceVariant),
                    horizontalArrangement = Arrangement.Center) {
                    TextButton(onClick = { model.jump(-1) }) {
                        Icon(Icons.Filled.KeyboardArrowUp, null, Modifier.size(18.dp))
                        Text("定位首条未读 · ${model.firstUnread}", fontSize = 13.sp)
                    }
                    TextButton(onClick = { model.acceptLatest(); model.jump(0) }) { Text("看最新", fontSize = 13.sp) }
                }
            }
            Box(Modifier.weight(1f).fillMaxWidth()) {
                com.teatt.pocket.feature.profile.appearance.AccountChatWallpaper(Modifier.matchParentSize())
                ChatTimeline(model, room, list, visible, invite.takeUnless { covered }, onInvite = { hideInput(); invite = it }, onTap = ::hideInput, onLongPress = {
                    menu = it
                }, onMedia = { hideInput(); show(it) }, onPacket = { packet = it }, onProfile = { contact = it },
                    onMention = { if (hall && it.id != model.me) mention(it) })
            }
            Composer(model, room, panel, { panel = it }, onMention = {
                hideInput()
                overlay = Overlay.MENTIONS
            }, onPacket = {
                hideInput()
                overlay = Overlay.SEND_PACKET
            }, onDialog = { composerDialog = it })
        }
    }
    when (overlay) {
        Overlay.DETAILS -> ChatSheet({ overlay = null }) {
            Text(model.title(room), Modifier.padding(18.dp), fontSize = 19.sp, fontWeight = FontWeight.Bold)
            if (hall) ActionRow(Icons.Filled.People, "大厅成员", subtitle) { overlay = Overlay.MEMBERS }
            else if (peer != null) ActionRow(Icons.Filled.AccountCircle, "查看资料和备注") {
                overlay = null
                contact = peer
            }
            if (hall) ActionRow(Icons.Filled.Folder, "群文件") { overlay = Overlay.GROUP_FILES }
            if (aiRoom) ActionRow(Icons.Filled.Settings, "AI 私聊设置", "模型、刷题模式与上下文") { overlay = Overlay.PRIVATE_AI }
            ActionRow(Icons.Filled.Search, "查找聊天记录") { overlay = Overlay.SEARCH }
            RoomActions(model, room) { overlay = null }
        }
        Overlay.SEARCH -> SearchDialog(model, room, "", { overlay = null }) {
            overlay = null
            model.jump(it.id)
        }
        Overlay.MEMBERS, Overlay.MENTIONS -> MemberDialog(model, overlay == Overlay.MENTIONS, { overlay = null }) {
            if (overlay == Overlay.MENTIONS) mention(it) else contact = it
            overlay = null
        }
        Overlay.GROUP_FILES -> com.teatt.pocket.feature.chat.groupfiles.GroupFilesDialog(model.session) { overlay = null }
        Overlay.PRIVATE_AI -> PrivateAiDialog(model) { overlay = null }
        Overlay.SEND_PACKET -> SendPacketDialog(model) { overlay = null }
        null -> Unit
    }
    contact?.let { who ->
        ContactDialog(model, who, { contact = null }) {
            contact = null
            val target = privateRoom(model.me, who.id)
            if (target != room) model.open(target)
        }
    }
    menu?.let { message -> MessageActions(model, message, { menu = null }) { hideInput(); show(it) } }
    media?.takeUnless { it.kind == "image" || it.kind == "sticker" }?.let { item ->
        MediaDialog(model, item) { show(null) }
    }
    if (packet > 0) PacketDialog(model, packet) { packet = 0 }
    invite?.let { item ->
        if (model.tombstones.containsKey(item.id) || covered || model.room != item.room ||
            model.connection == Connection.EXPIRED) LaunchedEffect(item.id) { invite = null }
        else InviteDetail(model.invites, item) { invite = null }
    }
}

internal fun ChatMessage.bubbleKey(me: Int): String = when {
    fromId == me && clientId.isNotBlank() -> "out:$clientId"
    streamId.isNotBlank() -> "stream:$fromId:$streamId"
    else -> key
}

private class Viewport {
    val opened = System.currentTimeMillis()
    var follow = true
    var lastKey: String? = null
}
private data class ViewportSample(val ids: Set<Long>, val position: Pair<Int,Int>, val moving: Boolean,
    val bottom: Boolean, val unread: Int, val pendingSnapshot: Boolean, val timeline: List<ChatMessage>)

@Composable
private fun BoxScope.ChatTimeline(
    model: ChatModel, room: String, list: LazyListState, visible: Boolean,
    openedInvite: ChatMessage?, onInvite: (ChatMessage) -> Unit, onTap: () -> Unit, onLongPress: (ChatMessage) -> Unit, onMedia: (ChatMessage) -> Unit,
    onPacket: (Long) -> Unit, onProfile: (Person) -> Unit, onMention: (Person) -> Unit
) {
    val pending = model.queue.items.toMap() + model.confirming
    val streaming = model.streams.values.sortedBy { model.streamOrder[it.streamId] ?: Long.MAX_VALUE }
    val messages = remember(model.timeline, pending, streaming, model.newer) {
        val extras = if (model.newer) emptyList() else
            (pending.values.map { it.message } + streaming).filter { it.room == room }.sortedWith(messageOrder)
        (model.timeline + extras).asReversed()
    }
    val current by rememberUpdatedState(messages)
    val byKey by rememberUpdatedState(remember(model.timeline) {
        model.timeline.associateBy { it.bubbleKey(model.me) }
    })
    val scope = rememberCoroutineScope()
    val view = remember(room) { Viewport() }
    // Observe only the invite cards actually on screen (or the currently open detail).
    // Sheet visibility does not advance the unread cursor. Background stops all detail reads.
    val owner = remember(model,room) { Any() }
    DisposableEffect(model, owner) { onDispose { model.invites.detach(owner) } }
    LaunchedEffect(owner, visible, openedInvite, model.foreground, model.connection == Connection.EXPIRED, model.room) {
        if (!model.foreground || model.connection == Connection.EXPIRED || model.room != room) {
            model.invites.detach(owner)
            return@LaunchedEffect
        }
        snapshotFlow {
            if (openedInvite != null && openedInvite.id !in model.tombstones) listOf(openedInvite)
            else if (!visible) emptyList()
            else list.layoutInfo.visibleItemsInfo.mapNotNull { byKey[it.key as? String] }
                .filter { it.eatInviteId > 0 && it.room == room && !it.recalled }
        }.collect { model.invites.watch(owner, room, it) }
    }
    // A lost socket must not freeze an open card. Do not poll during a healthy stream.
    LaunchedEffect(owner, visible, openedInvite, model.foreground, model.connection) {
        if (!model.foreground || (!visible && openedInvite == null) || model.connection == Connection.CONNECTED ||
            model.connection == Connection.EXPIRED) return@LaunchedEffect
        while (true) { delay(20_000); model.invites.refreshOwned(owner) }
    }
    val motion = LocalMotion.current
    val bottom by remember { derivedStateOf { !list.canScrollBackward && !model.newer } }
    var highlight by remember { mutableLongStateOf(0) }
    val latest = model.latest[room]
    val anchor = model.anchor
    val first = messages.firstOrNull()
    // 未读带跨出当前窗口时，先让用户选择定位或阅读最新消息。
    val blocked = model.firstUnread > 0 && !model.newer && model.anchor == null
    val dragging by list.interactionSource.collectIsDraggedAsState()
    LaunchedEffect(dragging) { if (dragging) onTap() }
    // Reverse list: moving to a larger first index/offset means reading towards older messages.
    // Only count newly visible, nontrivial parts of real bubbles. Panel resize and down-scroll
    // merely rebase the set; neither can manufacture unread messages.
    LaunchedEffect(list, room, visible, model.foreground, model.historyLoading) {
        if (!visible || !model.foreground || model.historyLoading) return@LaunchedEffect
        var prior: Pair<Int,Int>? = null
        snapshotFlow {
            val l = list.layoutInfo
            val ids = l.visibleItemsInfo.mapNotNull { item ->
                byKey[item.key as? String]?.id?.takeIf {
                    minOf(l.viewportEndOffset, item.offset + item.size) - maxOf(l.viewportStartOffset, item.offset) > 15
                }
            }.toSet()
            val pos = list.firstVisibleItemIndex to list.firstVisibleItemScrollOffset
            ViewportSample(ids, pos, list.isScrollInProgress, !list.canScrollBackward && !model.newer, model.firstUnread, model.waitingForUnread, model.timeline)
        }.collect { sample ->
            val old = prior
            val now = sample.position
            val older = old != null && sample.moving && (now.first > old.first || (now.first == old.first && now.second > old.second))
            model.observeUnread(room, sample.ids, older, sample.bottom)
            prior = now
        }
    }

    fun goToEnd() {
        model.acceptLatest()
        if (model.newer) model.jump(0)
        else scope.launch { if (messages.isNotEmpty()) {
            if (motion.full) list.animateScrollToItem(0) else list.scrollToItem(0)
        } }
    }

    DisposableEffect(list) {
        onDispose {
            val id = list.layoutInfo.visibleItemsInfo.firstNotNullOfOrNull { byKey[it.key as? String]?.id }
            model.rememberPosition(room, if (view.follow || id == null) null else ChatAnchor(id, list.firstVisibleItemScrollOffset))
        }
    }
    LaunchedEffect(list) {
        snapshotFlow { list.isScrollInProgress }.collect { moving ->
            if (!moving) {
                view.follow = !list.canScrollBackward && !model.newer

            }
        }
    }
    LaunchedEffect(first?.bubbleKey(model.me), latest?.id, anchor, model.newer) {
        val old = view.lastKey
        if (anchor != null) {
            val index = if (anchor.id == 0L) 0 else messages.indexOfFirst { it.id == anchor.id }
            if (index >= 0 && messages.isNotEmpty()) {
                list.scrollToItem(index + if (model.newer && anchor.id != 0L) 1 else 0, anchor.offset)
                view.follow = index == 0 && !model.newer
                highlight = anchor.id
            }
            model.consumedAnchor()
        } else if (old != first?.bubbleKey(model.me) && !model.newer && messages.isNotEmpty() &&
            ((view.follow && !list.isScrollInProgress) || first?.let { it.fromId == model.me && it.id == 0L } == true)) {
            list.scrollToItem(0)
            view.follow = true
        }
        view.lastKey = first?.bubbleKey(model.me)
    }
    LaunchedEffect(highlight) { if (highlight > 0) { delay(2000); highlight = 0 } }

    LaunchedEffect(list, visible, model.foreground, model.historyLoading, blocked, model.connection, model.waitingForUnread) {
        if (!visible || !model.foreground || model.historyLoading || blocked || model.waitingForUnread) return@LaunchedEffect
        snapshotFlow {
            val layout = list.layoutInfo
            val id = layout.visibleItemsInfo.firstOrNull {
                byKey[it.key as? String] != null &&
                    minOf(layout.viewportEndOffset, it.offset + it.size) - maxOf(layout.viewportStartOffset, it.offset) > 15
            }?.key
            Triple(byKey[id as? String], !list.canScrollBackward, list.isScrollInProgress)
        }.collect { (msg, atEnd, moving) ->
            if (msg != null && !moving) model.markVisible(room, msg, atEnd)
        }
    }
    LaunchedEffect(list, model.older, model.newer, model.historyError) {
        snapshotFlow {
            val layout = list.layoutInfo
            val oldest = layout.visibleItemsInfo.lastOrNull()?.index ?: -1
            when {
                model.historyLoading || model.historyError.isNotEmpty() || current.isEmpty() -> 0
                model.older && oldest >= layout.totalItemsCount - 2 && list.canScrollBackward -> -1
                model.newer && list.firstVisibleItemIndex <= 1 -> 1
                else -> 0
            }
        }.collect { direction -> if (direction != 0) model.page(direction > 0) }
    }

    Column(Modifier.fillMaxSize()) {
    LazyColumn(Modifier.weight(1f).fillMaxWidth().testTag("message-viewport").pointerInput(Unit) { detectTapGestures { onTap() } },
        state = list, reverseLayout = true, verticalArrangement = Arrangement.Top, contentPadding = PaddingValues(vertical = 10.dp)) {
        if (model.newer) item("forward") {
            TextButton(onClick = { model.page(true) }, modifier = Modifier.fillMaxWidth()) { Text("加载更新的消息") }
        }
        itemsIndexed(messages, key = { _, msg -> msg.bubbleKey(model.me) }, contentType = { _, msg -> msg.kind }) { index, msg ->
            val previous = messages.getOrNull(index + 1)
            val time = previous == null || msg.createdAt - previous.createdAt >= 300_000L
            val incoming = remember(msg.bubbleKey(model.me)) {
                (model.justArrived(msg.id) && view.follow) ||
                    (msg.id == 0L && msg.fromId == model.me && msg.createdAt >= view.opened &&
                        System.currentTimeMillis() - msg.createdAt in 0..600)
            }
            val mine = msg.fromId == model.me
            val entry = if (incoming && motion.prefs.messages && motion.enabled)
                Modifier.arrive(msg.bubbleKey(model.me), if (mine) 220 else 180, if (mine) 30f else 13f,
                    if (msg.kind == "redpacket") .16f else .045f) else Modifier
            Box(entry) {
                MessageBubble(model, msg, pending[msg.clientId], time, highlight > 0 && highlight == msg.id,
                    onLongPress, onMedia, onPacket, onProfile, onMention, onInvite)
            }
        }
        item("earlier") {
            when {
                model.historyLoading -> Box(Modifier.fillMaxWidth().padding(8.dp), contentAlignment = Alignment.Center) {
                    CircularProgressIndicator(Modifier.size(19.dp), strokeWidth = 2.dp)
                }
                model.historyError.isNotEmpty() -> TextButton(onClick = {
                    if (model.timeline.isEmpty()) model.open(room) else model.page()
                }, modifier = Modifier.fillMaxWidth()) { Text(model.historyError) }
                messages.isEmpty() -> EmptyState("发条消息，开始聊天吧")
                model.older -> TextButton(onClick = { model.page() }, modifier = Modifier.fillMaxWidth()) { Text("加载更早的消息") }
                else -> Unit
            }
        }
    }
    androidx.compose.animation.AnimatedVisibility(!bottom && !blocked && messages.isNotEmpty(),
        modifier = Modifier.align(Alignment.End).testTag("latest-strip").padding(horizontal = 10.dp),
        enter = fadeIn(tween(motion.ms(175))) + slideInVertically(tween(motion.ms(220))) { (it * motion.amount).toInt() },
        exit = fadeOut(tween(motion.ms(135)))) {
        ElevatedButton(onClick = ::goToEnd) {
            Icon(Icons.Filled.KeyboardArrowDown, null, Modifier.size(19.dp))
            Text("回到最新", fontSize = 13.sp)
        }
    }
    }
}
