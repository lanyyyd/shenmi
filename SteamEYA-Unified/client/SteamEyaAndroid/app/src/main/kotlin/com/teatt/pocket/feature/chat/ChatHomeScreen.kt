package com.teatt.pocket.feature.chat

import com.teatt.pocket.ui.motion.*
import androidx.activity.compose.BackHandler
import androidx.compose.animation.animateColorAsState
import androidx.compose.animation.core.tween
import androidx.compose.foundation.pager.*
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.foundation.*
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.*
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.filled.ManageSearch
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
import androidx.compose.material3.pulltorefresh.PullToRefreshBox
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.SpanStyle
import androidx.compose.ui.text.buildAnnotatedString
import androidx.compose.ui.text.withStyle
import com.teatt.pocket.ui.LocalBarInset

internal data class Conversation(
    val room: String,
    val label: String,
    val preview: String,
    val time: Long,
    val person: Person?,
    val unread: Int,
    val pinned: Boolean,
    val muted: Boolean,
    val draft: Boolean,
    val mentioned: Boolean,
    val pending: Boolean
)

internal fun conversations(
    me: Int, directory: Directory, unread: Unread, prefs: ChatPrefs, drafts: Map<String, Draft>,
    latest: Map<String, ChatMessage>, pending: Collection<Outgoing>
): List<Conversation> {
    val sending = pending.groupBy { it.message.room }.mapValues { entry -> entry.value.maxBy { it.message.createdAt } }
    val rooms = setOf(HALL) + latest.keys + drafts.keys + unread.counts.keys + sending.keys +
        directory.pinned.map { privateRoom(me, it) }
    return rooms.filter { it.visibleTo(me) }.map { room ->
        val peer = room.peer(me)
        val stored = latest[room]
        val queue = sending[room]?.takeIf { it.message.createdAt >= (stored?.createdAt ?: 0) }
        val last = queue?.message ?: stored
        val draft = drafts[room]
        val person = directory.people[peer] ?: last?.takeIf { it.fromId == peer }?.let {
            Person(it.fromId, it.fromName, avatar = it.fromAvatar, level = it.fromLevel)
        }
        val prefix = if (room == HALL && last != null && !last.recalled)
            directory.name(last.fromId, last.fromName) + "  ·  " else ""
        val preview = when {
            draft != null -> draft.text
            last != null -> prefix + last.preview()
            peer == directory.aiId -> "和小火人聊聊吧"
            room == HALL -> "来和大家打个招呼吧"
            else -> "发起聊天"
        }
        Conversation(
            room, directory.title(room, me, person?.nickname.orEmpty()), preview,
            maxOf(draft?.time ?: 0, last?.createdAt ?: 0), person,
            unread.counts[room] ?: 0, room == HALL || peer in directory.pinned, room in prefs.muted,
            draft != null, room == HALL && unread.mentionGroup, queue != null
        )
    }.sortedWith(compareByDescending<Conversation> { it.room == HALL }
        .thenByDescending { it.pinned }.thenByDescending { it.time }.thenBy { it.room })
}

@Composable
fun ChatHomeScreen(model: ChatModel, active: Boolean) {
    var search by remember { mutableStateOf(false) }
    var query by remember { mutableStateOf("") }
    var settings by remember { mutableStateOf(false) }
    var selected by remember { mutableStateOf<Conversation?>(null) }
    var contact by remember { mutableStateOf<Person?>(null) }
    var searchHistory by remember { mutableStateOf(false) }
    val motion = LocalMotion.current
    val tick = tapFeedback()
    val scope = rememberCoroutineScope()
    val pager = rememberPagerState(if (model.prefs.contacts) 1 else 0) { 2 }
    LaunchedEffect(model.prefs.contacts) {
        val target = if (model.prefs.contacts) 1 else 0
        if (pager.currentPage != target) pager.scrollToPage(target)
    }
    LaunchedEffect(pager.settledPage) {
        val contacts = pager.settledPage == 1
        if (!model.busy && contacts != model.prefs.contacts) model.settings(model.prefs.copy(contacts = contacts))
    }
    val directory = model.directory
    val inset = LocalBarInset.current
    val latest = model.latest.toMap()
    val pending = model.queue.items.toMap() + model.confirming
    val rows = remember(directory, model.unread, model.prefs, model.drafts, latest, pending) {
        conversations(model.me, directory, model.unread, model.prefs, model.drafts, latest, pending.values)
    }
    val people = remember(directory, query) {
        directory.people.values.filter { it.id != model.me && it.matches(directory, query) }
            .sortedWith(compareByDescending<Person> { it.online }.thenBy { directory.name(it.id) })
    }
    val filtered = remember(rows, query) {
        rows.filter { it.label.contains(query, true) || it.preview.contains(query, true) }
    }
    val focus = remember { FocusRequester() }
    val list = rememberLazyListState()
    val contactList = rememberLazyListState()
    fun closeSearch() {
        search = false
        query = ""
    }
    BackHandler(active && search) { closeSearch() }
    LaunchedEffect(active) { if (!active) closeSearch() }
    Column(Modifier.fillMaxSize().statusBarsPadding().imePadding()) {
        Row(Modifier.fillMaxWidth().padding(start = 16.dp, end = 4.dp).heightIn(min = 60.dp),
            verticalAlignment = Alignment.CenterVertically) {
            if (search) {
                OutlinedTextField(query, { query = it }, Modifier.weight(1f).focusRequester(focus),
                    placeholder = { Text("搜索会话和联系人") }, singleLine = true, shape = RoundedCornerShape(18.dp))
                TextButton(onClick = ::closeSearch) { Text("取消") }
                LaunchedEffect(Unit) { focus.requestFocus() }
            } else {
                val colors = MaterialTheme.colorScheme
                Box(Modifier.clip(CircleShape).background(colors.surfaceVariant).padding(3.dp)) {
                    Box(Modifier.width(78.dp).height(44.dp).graphicsLayer {
                        translationX = size.width * (pager.currentPage + pager.currentPageOffsetFraction)
                    }.background(colors.surface, CircleShape))
                    Row {
                        listOf("消息", "联系人").forEachIndexed { index, title ->
                            val selectedTab = pager.currentPage == index
                            val ink by animateColorAsState(if (selectedTab) colors.primary else colors.onSurfaceVariant,
                                tween(motion.ms(180)), label = "segment")
                            Box(Modifier.width(78.dp).heightIn(min = 44.dp).clip(CircleShape)
                                .clickable {
                                    if (!selectedTab) tick()
                                    scope.launch {
                                        if (motion.full) pager.animateScrollToPage(index, animationSpec = tween(235))
                                        else pager.scrollToPage(index)
                                    }
                                }, contentAlignment = Alignment.Center) {
                                Text(title, fontSize = 16.sp, color = ink, fontWeight = FontWeight.Bold, maxLines = 1)
                            }
                        }
                    }
                }
                Spacer(Modifier.weight(1f))
                IconButton(onClick = { search = true }) { Icon(Icons.Filled.Search, "搜索") }
                IconButton(onClick = { settings = true }) { Icon(Icons.Filled.NotificationsNone, "消息提醒设置") }
            }
        }
        ConnectionBar(model)
        PullToRefreshBox(isRefreshing = model.busy, onRefresh = model::refresh, modifier = Modifier.weight(1f)) {
            val searchList = rememberLazyListState()
            val page: @Composable (Boolean) -> Unit = { contacts ->
                LazyColumn(Modifier.fillMaxSize(), state = if (search) searchList else if (contacts) contactList else list,
                    contentPadding = PaddingValues(start = 10.dp, end = 10.dp, bottom = inset + 16.dp)) {
                    if (search) item {
                        ActionRow(Icons.AutoMirrored.Filled.ManageSearch, "搜索聊天记录") { searchHistory = true }
                    }
                    if (!contacts || search) {
                        items(filtered, key = { it.room }) { row ->
                            Column(if (motion.full && active) Modifier.animateItem(placementSpec = tween(245)) else Modifier) {
                                ConversationItem(row, onOpen = {
                                    if (active && model.room == null) model.open(row.room)
                                }, onHold = { selected = row })
                            }
                        }
                    }
                    if (contacts || search) {
                        if (people.isNotEmpty()) item {
                            Text("联系人  ${people.size}  ·  在线 ${people.count { it.online }}",
                                Modifier.padding(12.dp), color = MaterialTheme.colorScheme.onSurfaceVariant, fontSize = 13.sp)
                        }
                        items(people, key = { it.id }) { person ->
                            ContactItem(person, directory) { contact = person }
                        }
                        if (people.isEmpty() && (!search || filtered.isEmpty())) item { EmptyState("尚无匹配的联系人") }
                    }
                }
            }
            if (search) page(false)
            else HorizontalPager(pager, Modifier.fillMaxSize(), userScrollEnabled = active) { page(it == 1) }
        }
    }
    if (!active) return
    if (settings) NotificationSettings(model) { settings = false }
    if (searchHistory) SearchDialog(model, null, query, { searchHistory = false }) {
        searchHistory = false
        model.open(it.room, it.id)
    }
    contact?.let { person ->
        ContactDialog(model, person, { contact = null }) {
            contact = null
            model.open(privateRoom(model.me, person.id))
        }
    }
    selected?.let { item ->
        ChatSheet({ selected = null }) {
            Text(item.label, Modifier.padding(18.dp), fontWeight = FontWeight.Bold, fontSize = 18.sp)
            RoomActions(model, item.room) { selected = null }
        }
    }
}

@Composable
private fun ConversationItem(item: Conversation, onOpen: () -> Unit, onHold: () -> Unit) {
    val muted = MaterialTheme.colorScheme.onSurfaceVariant
    val surface = MaterialTheme.colorScheme.surfaceVariant
    val hall = item.room == HALL
    Row(Modifier.fillMaxWidth().pressMotion().padding(vertical = 1.dp).clip(RoundedCornerShape(18.dp))
        .background(if (item.pinned) surface.copy(alpha = .65f) else Color.Transparent)
        .combinedClickable(onClick = onOpen, onLongClick = onHold, onLongClickLabel = "会话选项")
        .padding(horizontal = 11.dp, vertical = 12.dp), verticalAlignment = Alignment.CenterVertically) {
        val who = item.person
        Avatar(item.label, who?.avatar.orEmpty(), who?.id ?: 0, hall, who?.isAi == true, who?.online == true)
        Spacer(Modifier.width(12.dp))
        Column(Modifier.weight(1f)) {
            Row(verticalAlignment = Alignment.CenterVertically) {
                Text(item.label, Modifier.weight(1f, false), fontSize = 16.sp, maxLines = 1,
                    overflow = TextOverflow.Ellipsis, fontWeight = FontWeight.SemiBold)
                if (who?.isAi == true) Text(" AI ", Modifier.padding(start = 5.dp).background(
                    MaterialTheme.colorScheme.secondary.copy(alpha = .15f), RoundedCornerShape(4.dp)),
                    color = MaterialTheme.colorScheme.secondary, fontSize = 11.sp)
                if (item.pinned) Icon(Icons.Filled.PushPin, "已置顶", Modifier.padding(start = 4.dp).size(13.dp), tint = muted)
                if (item.muted) Icon(Icons.Filled.NotificationsOff, "免打扰", Modifier.padding(start = 4.dp).size(14.dp), tint = muted)
            }
            Spacer(Modifier.height(4.dp))
            Text(buildAnnotatedString {
                withStyle(SpanStyle(color = MaterialTheme.colorScheme.primary, fontWeight = FontWeight.SemiBold)) {
                    if (item.mentioned) append("[有人@我] ")
                    if (item.draft) append("[草稿] ") else if (item.pending) append("[待发送] ")
                }
                append(item.preview)
            }, maxLines = 1, overflow = TextOverflow.Ellipsis, color = muted, fontSize = 13.sp)
        }
        Column(Modifier.padding(start = 6.dp), horizontalAlignment = Alignment.End) {
            Text(timeLabel(item.time, true), fontSize = 11.sp, color = muted)
            Spacer(Modifier.height(5.dp))
            Box(Modifier.heightIn(min = 16.dp)) {
                UnreadDot(item.unread, if (item.muted) muted else Color(0xFFD52A62))
            }
        }
    }
    HorizontalDivider(Modifier.padding(start = 72.dp, end = 10.dp), color = MaterialTheme.colorScheme.outline.copy(alpha = .25f))
}

internal fun Person.matches(directory: Directory, query: String) = query.isBlank() ||
    directory.name(id).contains(query, true) || nickname.contains(query, true) || username.contains(query, true)

@Composable
internal fun ContactItem(person: Person, directory: Directory, onClick: () -> Unit) {
    Row(Modifier.fillMaxWidth().clickable(onClick = onClick).padding(12.dp),
        verticalAlignment = Alignment.CenterVertically) {
        Avatar(person.nickname, person.avatar, person.id, ai = person.isAi, online = person.online)
        Column(Modifier.weight(1f).padding(start = 12.dp)) {
            Text(directory.name(person.id, person.nickname), fontSize = 16.sp, fontWeight = FontWeight.SemiBold,
                maxLines = 1, overflow = TextOverflow.Ellipsis)
            Text("Lv.${person.level}  ·  " + if (person.online) person.activity.ifBlank { "在线" } else "离线",
                fontSize = 13.sp, maxLines = 1, overflow = TextOverflow.Ellipsis,
                color = if (person.online) Color(0xFF14947B) else MaterialTheme.colorScheme.onSurfaceVariant)
        }
    }
}
