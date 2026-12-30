package com.teatt.pocket.feature.chat

import com.teatt.pocket.ui.motion.*
import androidx.activity.compose.BackHandler
import androidx.compose.animation.animateColorAsState
import androidx.compose.animation.core.tween
import androidx.compose.foundation.*
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.*
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.filled.Undo
import androidx.compose.material.icons.automirrored.filled.InsertDriveFile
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
import androidx.compose.ui.layout.boundsInWindow
import androidx.compose.ui.layout.onGloballyPositioned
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
import android.content.ClipData
import android.content.ClipboardManager
import androidx.compose.ui.platform.LocalConfiguration
import androidx.compose.ui.text.SpanStyle
import androidx.compose.ui.text.buildAnnotatedString
import java.io.File
import kotlinx.serialization.json.JsonObject

@Composable
internal fun MessageBubble(
    model: ChatModel, message: ChatMessage, outgoing: Outgoing?, showTime: Boolean, highlighted: Boolean,
    onMenu: (ChatMessage) -> Unit, onMedia: (ChatMessage) -> Unit, onPacket: (Long) -> Unit,
    onProfile: (Person) -> Unit, onMention: (Person) -> Unit, onInvite: (ChatMessage) -> Unit = {}
) {
    val mine = message.fromId == model.me
    val hall = message.room == HALL
    val name = model.directory.name(message.fromId, message.fromName)
    val contact = model.directory.people[message.fromId] ?: Person(message.fromId, message.fromName,
        avatar = message.fromAvatar, level = message.fromLevel)
    val colors = MaterialTheme.colorScheme
    val labelColor = colors.onSurfaceVariant
    val width = LocalConfiguration.current.screenWidthDp.dp
    val limit = (width * .68f).coerceAtMost(500.dp)
    val packet = message.kind == "redpacket" && message.packetId > 0L
    val invitation = message.eatInviteId > 0 && message.eatInviteId == message.id && !message.recalled
    val shape = RoundedCornerShape(
        topStart = if (mine) 18.dp else 5.dp,
        topEnd = if (mine) 5.dp else 18.dp, bottomStart = 18.dp, bottomEnd = 18.dp
    )
    val avatar: @Composable () -> Unit = {
        Box(Modifier.size(48.dp).combinedClickable(
            onClick = { onProfile(contact) },
            onLongClickLabel = if (hall && !mine) "@$name" else null,
            onLongClick = if (hall && !mine) ({ onMention(contact) }) else null
        ), contentAlignment = Alignment.TopCenter) {
            Avatar(name, contact.avatar.ifBlank { message.fromAvatar }, message.fromId,
                ai = contact.isAi, size = 38.dp)
        }
    }
    Column(Modifier.fillMaxWidth().then(if (message.thinking != null && message.id == 0L) Modifier else Modifier.smoothSize()).background(if (highlighted) colors.secondary.copy(alpha = .12f)
        else Color.Transparent).padding(horizontal = 8.dp, vertical = 6.dp)) {
        if (showTime) Text(timeLabel(message.createdAt), Modifier.align(Alignment.CenterHorizontally)
            .padding(top = 8.dp, bottom = 14.dp), fontSize = 11.sp, color = labelColor)
        val wasRecalled = remember { message.recalled }
        if (message.recalled) {
            Row(Modifier.align(Alignment.CenterHorizontally).then(if (wasRecalled) Modifier else
                Modifier.arrive(duration = 200, distance = 0f)), verticalAlignment = Alignment.CenterVertically) {
                Text(if (mine) "你撤回了一条消息" else "$name 撤回了一条消息", color = labelColor, fontSize = 13.sp)
                if (mine && message.kind == "text" && message.content.isNotBlank()) {
                    TextButton(onClick = {
                        val old = model.draft(message.room)
                        model.edit(message.room, old.edit(old.text + message.content))
                    }) { Text("重新编辑", fontSize = 13.sp) }
                }
            }
            return@Column
        }
        Row(Modifier.fillMaxWidth(), horizontalArrangement = if (mine) Arrangement.End else Arrangement.Start) {
            if (!mine) avatar()
            Column(Modifier.widthIn(max = limit).padding(horizontal = 3.dp),
                horizontalAlignment = if (mine) Alignment.End else Alignment.Start) {
                if (hall && !mine) {
                    Text(buildAnnotatedString {
                        append("$name  ·  Lv.${maxOf(contact.level, message.fromLevel)}")
                        if (contact.title.isNotBlank()) {
                            val start = length
                            append("  ·  " + contact.title)
                            val raw = contact.titleColor.removePrefix("#")
                            val tint = raw.takeIf { it.length == 6 }?.toLongOrNull(16)?.let { Color((0xff000000L or it).toInt()) }
                            addStyle(SpanStyle(color = tint ?: colors.secondary, fontWeight = FontWeight.SemiBold), start, length)
                        }
                    }, color = labelColor, fontSize = 11.sp,
                        maxLines = 1, overflow = TextOverflow.Ellipsis)
                    Spacer(Modifier.height(4.dp))
                }
                val picture = message.kind == "image" || message.kind == "sticker"
                val tint = when {
                    packet || picture || invitation -> Color.Transparent
                    mine -> colors.primaryContainer
                    else -> colors.surface
                }
                val sourceBounds = remember { BubbleOrigin() }
                val cardOrigin = LocalBubbleOrigin.current
                val card = packet || invitation || message.kind == "file" || message.kind == "video"
                val measure = if (card) Modifier.onGloballyPositioned {
                    sourceBounds.bounds = it.boundsInWindow()
                } else Modifier
                Box(Modifier.then(measure).then(if (invitation) Modifier.testTag("invite-card-${message.id}") else Modifier).pressMotion().clip(shape).background(tint)
                    .combinedClickable(
                        onClickLabel = if (invitation) "打开同行邀请" else null,
                        onLongClickLabel = "消息选项", onLongClick = {
                            cardOrigin?.bounds = sourceBounds.bounds
                            onMenu(message)
                        },
                        onClick = {
                            cardOrigin?.bounds = sourceBounds.bounds
                            when {
                                outgoing != null -> onMenu(message)
                                invitation -> onInvite(message)
                                packet -> onPacket(message.packetId)
                                message.filePath.isNotBlank() -> onMedia(message)
                                else -> onMenu(message)
                            }
                        }
                    )) {
                    when {
                        invitation -> InviteBubble(message, model.invites.cards[message.eatInviteId])
                        packet -> PacketBubble(model.packets[message.packetId] ?: message.packet)
                        picture -> {
                            val image = message.fileThumb.ifBlank { message.filePath }
                            val source = if (image.isNotBlank()) Api.absolute(image)
                                else outgoing?.localFile?.let { File(it) }
                            val size = if (message.kind == "sticker") 104.dp else minOf(limit - 8.dp, 192.dp)
                            var loaded by remember(source) { mutableStateOf(false) }
                            val progress by smoothProgress(if (loaded) 1f else 0f)
                            Box(Modifier.width(size).heightIn(min = 56.dp, max = 270.dp)
                                .background(colors.surfaceVariant), contentAlignment = Alignment.Center) {
                                AsyncImage(source, message.preview(), modifier = Modifier.fillMaxWidth().photoLink(message, false),
                                    onSuccess = { loaded = true }, alpha = progress, contentScale = ContentScale.Fit)
                            }
                        }
                        message.kind == "video" || message.kind == "file" -> {
                            Row(Modifier.padding(14.dp), verticalAlignment = Alignment.CenterVertically) {
                                Icon(if (message.kind == "video") Icons.Filled.PlayCircle else Icons.AutoMirrored.Filled.InsertDriveFile,
                                    if (message.kind == "video") "播放视频" else "查看文件", Modifier.size(35.dp),
                                    tint = colors.secondary)
                                Column(Modifier.weight(1f, false).padding(start = 10.dp)) {
                                    Text(message.fileName.ifBlank { message.preview() }, maxLines = 2,
                                        overflow = TextOverflow.Ellipsis, fontSize = 15.sp)
                                    Text(fileSize(message.fileSize), fontSize = 12.sp, color = labelColor)
                                }
                            }
                        }
                        else -> {
                            val streaming = message.id == 0L && message.streamId.isNotBlank()
                            val text = if (streaming) message.content.ifEmpty { "正在思考" } + " ▍" else message.content
                            Column {
                                ThinkingCard(model, message)
                                if (message.content.isNotEmpty() || message.thinking?.text.isNullOrBlank()) {
                                    Text(buildAnnotatedString {
                                        append(text)
                                        if (message.mentions.isNotEmpty()) {
                                            Regex("@[^\\s@]+").findAll(text).forEach {
                                                addStyle(SpanStyle(fontWeight = FontWeight.Bold, color = colors.secondary),
                                                    it.range.first, it.range.last + 1)
                                            }
                                        }
                                    }, Modifier.padding(horizontal = 14.dp, vertical = 10.dp), fontSize = 16.sp,
                                        lineHeight = 23.sp, color = if (mine) colors.onPrimaryContainer else colors.onSurface)
                                }
                            }
                        }
                    }
                }
                if (mine) {
                    val failed = outgoing?.state == SendState.FAILED || outgoing?.state == SendState.UNCERTAIN
                    val status = when (outgoing?.state) {
                        SendState.WAITING -> "等待发送"
                        SendState.UPLOADING -> "正在上传 ${model.queue.progress[outgoing.key] ?: 0}% · 取消"
                        SendState.SENDING -> "发送中…"
                        SendState.UNCERTAIN -> "状态待确认 · 查看"
                        SendState.FAILED -> "发送失败 · 重试"
                        null -> if (!hall && model.peerReads[message.room]?.covers(message) == true) "已读" else "已发送"
                    }
                    if (outgoing?.state == SendState.UPLOADING) {
                        val fraction by smoothProgress((model.queue.progress[outgoing.key] ?: 0) / 100f)
                        LinearProgressIndicator(progress = { fraction }, modifier = Modifier.width(118.dp))
                    }
                    val state = outgoing?.state?.name ?: status
                    val initial = remember { state }
                    val entry = if (state != initial) Modifier.arrive(state, 155, 4f, if (failed) .18f else 0f) else Modifier
                    Text(if (failed) "❗ $status" else status, entry.then(if (outgoing == null) Modifier else Modifier.clickable {
                        onMenu(message)
                    }.padding(vertical = 6.dp)).padding(top = 3.dp), fontSize = 11.sp,
                        color = if (failed) colors.error else labelColor)
                }
            }
            if (mine) avatar()
        }
    }
}

@Composable
private fun PacketBubble(packet: JsonObject?) {
    val claimed = packet?.str("myAmount")?.isNotBlank() == true
    val done = packet?.str("status").orEmpty().let { it.isNotBlank() && it != "active" }
    val title = if (packet?.str("asset") == "exp") "经验红包" else "积分红包"
    val duration = LocalMotion.current.ms(250)
    val start by animateColorAsState(if (done || claimed) Color(0xFFC88371) else Color(0xFFFA8A47), tween(duration))
    val end by animateColorAsState(if (done || claimed) Color(0xFFB96255) else Color(0xFFE54839), tween(duration))
    Column(Modifier.background(Brush.linearGradient(listOf(start, end))).padding(15.dp)) {
        Row(verticalAlignment = Alignment.CenterVertically) {
            Icon(Icons.Filled.CardGiftcard, "红包", tint = Color(0xFFFFE6A8), modifier = Modifier.size(28.dp))
            Text(packet?.str("remark").orEmpty().ifBlank { "恭喜发财，大吉大利" }, Modifier.padding(start = 10.dp),
                color = Color.White, fontWeight = FontWeight.Bold, maxLines = 2, overflow = TextOverflow.Ellipsis)
        }
        Spacer(Modifier.height(12.dp))
        Text(title + when { claimed -> " · 已领取"; done -> " · 已结束"; else -> " · 查看详情" },
            fontSize = 12.sp, color = Color.White)
    }
}

@Composable
internal fun MessageActions(model: ChatModel, msg: ChatMessage, close: () -> Unit, media: (ChatMessage) -> Unit) {
    val context = LocalContext.current
    val pending = model.queue.items[msg.clientId]
    val allowed = msg.fromId == model.me && msg.id > 0 && msg.kind != "redpacket" &&
        System.currentTimeMillis() - msg.createdAt <= 120_000L
    if (msg.id in model.tombstones || (msg.id == 0L && pending == null && msg.streamId.isEmpty())) {
        LaunchedEffect(Unit) { close() }
        return
    }
    ChatSheet(close) {
        if (msg.kind == "text" && msg.content.isNotEmpty()) ActionRow(Icons.Filled.ContentCopy, "复制文字") {
            context.getSystemService(ClipboardManager::class.java)?.setPrimaryClip(ClipData.newPlainText("消息", msg.content))
            close()
        }
        if (model.canQuizAction(msg)) {
            ActionRow(Icons.Filled.Edit, "简写这条回答") { model.quizAction(msg, "shorten"); close() }
            ActionRow(Icons.Filled.Refresh, "重新回答原题") { model.quizAction(msg, "regenerate"); close() }
        }
        if (msg.filePath.isNotBlank()) ActionRow(Icons.Filled.Download, "预览或保存附件") { close(); media(msg) }
        if (allowed) ActionRow(Icons.AutoMirrored.Filled.Undo, "撤回消息", "2 分钟内", danger = true) {
            model.recall(msg)
            close()
        }
        if (pending != null) {
            if (pending.error.isNotBlank()) Text(pending.error, Modifier.padding(14.dp), color = MaterialTheme.colorScheme.error)
            if (pending.state == SendState.UNCERTAIN) Text("旧网关可能已经收到消息。请先核对聊天记录，再决定是否重发。",
                Modifier.padding(14.dp), fontSize = 14.sp)
            if (pending.state == SendState.UNCERTAIN || pending.state == SendState.FAILED) {
                ActionRow(Icons.Filled.Refresh, if (pending.state == SendState.UNCERTAIN) "仍然重发" else "重试") {
                    model.queue.retry(pending.key)
                    close()
                }
            }
            if (pending.state != SendState.SENDING) ActionRow(Icons.Filled.Close,
                if (pending.state == SendState.UPLOADING) "取消上传" else "移除待发送消息", danger = true) {
                model.queue.cancel(pending.key)
                close()
            }
        }
        ActionRow(Icons.Filled.Close, "关闭", action = close)
    }
}
