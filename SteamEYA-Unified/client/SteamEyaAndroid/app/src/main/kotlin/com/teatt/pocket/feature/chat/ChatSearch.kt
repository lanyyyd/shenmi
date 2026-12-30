package com.teatt.pocket.feature.chat

import androidx.activity.compose.BackHandler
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
import androidx.compose.ui.platform.testTag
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
import androidx.compose.foundation.text.KeyboardActions
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.ui.platform.LocalFocusManager
import androidx.compose.ui.text.input.ImeAction
import kotlinx.coroutines.delay
import kotlinx.coroutines.ensureActive
import kotlinx.coroutines.isActive
import java.time.Instant
import java.time.LocalDate
import java.time.ZoneId
import java.time.ZoneOffset

@OptIn(ExperimentalMaterial3Api::class)
@Composable
internal fun SearchDialog(
    model: ChatModel, room: String?, initial: String, close: () -> Unit, pick: (ChatMessage) -> Unit
) {
    var query by remember { mutableStateOf(initial) }
    var sender by remember { mutableStateOf<Person?>(null) }
    var choosingSender by remember { mutableStateOf(false) }
    var type by remember { mutableStateOf("") }
    var start by remember { mutableStateOf<LocalDate?>(null) }
    var end by remember { mutableStateOf<LocalDate?>(null) }
    var date by remember { mutableStateOf("") }
    var filters by remember { mutableStateOf(false) }
    var rows by remember { mutableStateOf<List<ChatMessage>>(emptyList()) }
    var next by remember { mutableIntStateOf(0) }
    var nextPage by remember { mutableIntStateOf(0) }
    var snapshot by remember { mutableStateOf<Long?>(null) }
    var more by remember { mutableStateOf(false) }
    var loading by remember { mutableStateOf(false) }
    var error by remember { mutableStateOf("") }
    var request by remember { mutableIntStateOf(0) }
    val focus = LocalFocusManager.current
    val zone = ZoneId.systemDefault()

    fun runQuery() {
        focus.clearFocus()
        filters = false
        next = 0
        request++
    }

    LaunchedEffect(model, room, query, sender?.id, type, start, end, request, next) {
        loading = true
        error = ""
        if (next == 0) {
            rows = emptyList()
            snapshot = null
            more = false
            delay(300)
        }
        try {
            val spec = HistorySearch(room, query, type, sender?.id, start, end)
            val page = model.api.get("/api/search", spec.params(next, snapshot, zone = zone)).historySearchPage(model.me, next)
            ensureActive()
            if (next == 0) snapshot = page.snapshot
            nextPage = page.next
            rows = (if (next == 0) page.rows else rows + page.rows).distinctBy { it.id }
            more = page.more
        } catch (e: Exception) {
            ensureActive()
            error = e.message ?: "搜索失败"
        } finally { if (isActive) loading = false }
    }

    FullDialog(close) {
        Header(room?.let(model::title) ?: "全部聊天记录", close) {
            IconButton(onClick = { filters = !filters }) { Icon(Icons.Filled.Tune, "筛选记录") }
        }
        OutlinedTextField(query, { query = it; next = 0 }, Modifier.testTag("history-keyword").fillMaxWidth().padding(12.dp),
            singleLine = true, shape = RoundedCornerShape(18.dp), placeholder = { Text("搜索消息或文件名") },
            leadingIcon = { Icon(Icons.Filled.Search, null) },
            trailingIcon = {
                if (query.isNotBlank()) IconButton(onClick = { query = ""; next = 0 }) { Icon(Icons.Filled.Clear, "清空搜索") }
            }, keyboardOptions = KeyboardOptions(imeAction = ImeAction.Search),
            keyboardActions = KeyboardActions(onSearch = { runQuery() }))
        Row(Modifier.horizontalScroll(rememberScrollState()).padding(horizontal = 12.dp),
            horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            mapOf("" to "全部", "text" to "文字", "media" to "图片和视频", "image" to "图片", "video" to "视频", "file" to "文件",
                "sticker" to "表情包", "redpacket" to "红包").forEach { (kind, title) ->
                FilterChip(selected = type == kind, onClick = { type = kind; next = 0 }, label = { Text(title) })
            }
        }
        if (type in setOf("media","image","video") && query.isNotBlank()) Text("媒体按类型筛选，关键词已保留", Modifier.padding(horizontal = 16.dp), fontSize = 12.sp)
        if (filters) {
            Column(Modifier.fillMaxWidth().heightIn(max = 205.dp).verticalScroll(rememberScrollState()).padding(horizontal = 12.dp)) {
                TextButton(onClick = { choosingSender = true }) { Text(sender?.let { "发送者：${it.nickname}（${it.username}）" } ?: "选择发送者（按账号精确筛选）") }
                Row(Modifier.horizontalScroll(rememberScrollState())) {
                    TextButton(onClick = { date = "start" }) { Text(start?.toString() ?: "开始日期") }
                    TextButton(onClick = { date = "end" }) { Text(end?.toString() ?: "结束日期") }
                    TextButton(onClick = { start = null; end = null; sender = null; next = 0 }) { Text("重置") }
                    TextButton(onClick = ::runQuery) { Text("完成") }
                }
            }
        } else if (start != null || end != null || sender != null) {
            Row(Modifier.fillMaxWidth().padding(horizontal = 12.dp), verticalAlignment = Alignment.CenterVertically) {
                Text("${sender?.let { it.nickname + " · " + it.username } ?: "全部发送者"}  ${start ?: "不限"} 至 ${end ?: "不限"}",
                    Modifier.weight(1f), fontSize = 12.sp, color = MaterialTheme.colorScheme.onSurfaceVariant)
                TextButton(onClick = { start = null; end = null; sender = null; next = 0 }) { Text("清除筛选") }
            }
        }
        LazyColumn(Modifier.weight(1f)) {
            items(rows.filter { it.id !in model.tombstones }, key = { it.id }) { m ->
                Row(Modifier.fillMaxWidth().testTag("history-result-${m.id}").clickable { pick(m) }.padding(14.dp)) {
                    Avatar(m.fromName, m.fromAvatar, m.fromId, size = 40.dp)
                    Column(Modifier.padding(start = 12.dp).weight(1f)) {
                        Text(if (room == null) "${model.title(m.room)} · ${m.fromName}" else m.fromName,
                            fontWeight = FontWeight.SemiBold, fontSize = 14.sp)
                        Text(m.preview(), fontSize = 15.sp, maxLines = 3, overflow = TextOverflow.Ellipsis)
                        Text(timeLabel(m.createdAt), fontSize = 12.sp, color = MaterialTheme.colorScheme.onSurfaceVariant)
                    }
                    if (m.kind == "image" || m.kind == "sticker") AsyncImage(
                        Api.absolute(m.fileThumb.ifBlank { m.filePath }), "缩略图",
                        Modifier.size(54.dp).clip(RoundedCornerShape(10.dp)), contentScale = ContentScale.Crop)
                }
                HorizontalDivider(color = MaterialTheme.colorScheme.outline.copy(alpha = .3f))
            }
            item {
                when {
                    loading -> LinearProgressIndicator(Modifier.fillMaxWidth())
                    error.isNotBlank() -> TextButton(onClick = { request++ }) { Text("$error · 重试") }
                    rows.isEmpty() -> EmptyState("没有找到相关聊天记录", Icons.Filled.Search)
                    more -> TextButton(onClick = { next = nextPage }, modifier = Modifier.fillMaxWidth()) { Text("查看更多") }
                }
            }
        }
        if (choosingSender) MemberDialog(model, false, { choosingSender = false }, title = "选择发送者") {
            sender = it; next = 0; choosingSender = false
        }
        if (date.isNotEmpty()) {
            val picker = rememberDatePickerState()
            DatePickerDialog(onDismissRequest = { date = "" }, confirmButton = {
                TextButton(onClick = {
                    val value = picker.selectedDateMillis?.let { Instant.ofEpochMilli(it).atZone(ZoneOffset.UTC).toLocalDate() }
                    if (date == "start") start = value else end = value
                    next = 0
                    date = ""
                }) { Text("确定") }
            }) { DatePicker(picker) }
        }
    }
}
