package com.teatt.pocket.feature.chat

import android.os.SystemClock
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.KeyboardArrowDown
import androidx.compose.material.icons.filled.KeyboardArrowUp
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.stateDescription
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import com.teatt.pocket.data.chat.ChatMessage
import kotlinx.coroutines.delay

private const val PAGE = 480
/** Keep a surrogate pair on one page without splitting or skipping characters. */
private fun pageBoundary(s: String, n: Int): Int = n.coerceIn(0,s.length).let {
    if (it > 0 && it < s.length && s[it].isLowSurrogate() && s[it-1].isHighSurrogate()) it - 1 else it
}

/** One child of the reply bubble (not a separate conversation item). Present plain text only. */
@Composable
internal fun ThinkingCard(model: ChatModel, message: ChatMessage) {
    val value = message.thinking ?: return
    if (value.text.isBlank()) return
    val id = message.streamId.ifBlank { message.id.toString() }
    val paused = message.id == 0L && model.aiStreams.disconnected[message.streamId] == true
    val active = !paused && message.id == 0L && value.status == "streaming"
    val anchor = model.aiStreams.anchors[message.streamId]
    // Only visible, foreground, in-flight cards own a low-frequency timer.
    var liveMs by remember(id, anchor) { mutableLongStateOf(value.durationMs) }
    LaunchedEffect(id, active, anchor, model.foreground) {
        if (active && model.foreground && anchor != null) while (true) {
            liveMs = (SystemClock.elapsedRealtime() - anchor).coerceAtLeast(0)
            delay(1000L - liveMs % 1000L)
        }
    }
    val ms = if (active) maxOf(liveMs, value.durationMs) else value.durationMs
    val elapsed = if (ms < 1000L) "不到 1 秒" else "${ms / 1000} 秒"
    val label = when {
        paused -> "连接中断，等待同步"
        active -> "深度思考中 · $elapsed"
        value.status == "interrupted" -> "思考已中断 · $elapsed"
        else -> "已思考 $elapsed"
    }
    val expanded = model.aiStreams.expanded(message)
    // Incoming chunks and finalization must never take the reader to a different page.
    var selected by rememberSaveable(message.room, id) { mutableIntStateOf(0) }
    val colors = MaterialTheme.colorScheme
    Column(Modifier.padding(horizontal = 8.dp, vertical = 6.dp)
        .clip(RoundedCornerShape(12.dp)).background(colors.secondaryContainer.copy(alpha = .45f))) {
        Row(Modifier.testTag("thinking-toggle-$id").semantics { stateDescription = if (expanded) "已展开" else "已收起" }
            .clickable(role = Role.Button, onClickLabel = if (expanded) "收起思考摘要" else "展开思考摘要") {
                model.aiStreams.toggle(message)
            }.heightIn(min = 48.dp).padding(horizontal = 10.dp),
            verticalAlignment = Alignment.CenterVertically) {
            Icon(if (expanded) Icons.Filled.KeyboardArrowUp else Icons.Filled.KeyboardArrowDown, null,
                modifier = Modifier.size(18.dp), tint = colors.secondary)
            Text(label, modifier = Modifier.padding(start = 4.dp, end = 4.dp),
                fontSize = 13.sp, lineHeight = 19.sp, fontWeight = FontWeight.SemiBold, color = colors.onSecondaryContainer)
        }
        if (expanded) {
            val text = value.text
            val pages = (text.length + PAGE - 1) / PAGE
            val page = selected.coerceIn(0, pages-1)
            val part = text.substring(pageBoundary(text,page * PAGE), pageBoundary(text,(page+1) * PAGE))
            Column(Modifier.padding(start=12.dp,end=12.dp,bottom=8.dp)) {
                Text("模型公开提供的思考摘要", fontSize = 11.sp, color = colors.onSurfaceVariant)
                key(page) {
                    Text(part, Modifier.testTag("thinking-text-$id").heightIn(max=160.dp).verticalScroll(rememberScrollState())
                        .padding(vertical=4.dp), fontSize = 13.sp, lineHeight = 19.sp, color = colors.onSurface)
                }
                if (pages > 1) Row(verticalAlignment = Alignment.CenterVertically) {
                    TextButton(onClick = { selected = page-1 }, enabled = page > 0,
                        contentPadding = PaddingValues(3.dp)) { Text("上一页", fontSize=12.sp) }
                    Text("${page+1}/$pages", fontSize=11.sp)
                    TextButton(onClick = { selected = page+1 }, enabled = page+1 < pages,
                        contentPadding = PaddingValues(3.dp)) { Text("下一页", fontSize=12.sp) }
                }
                if (value.truncated) Text("已达摘要长度上限", fontSize=11.sp, color=colors.onSurfaceVariant)
            }
        }
    }
}
