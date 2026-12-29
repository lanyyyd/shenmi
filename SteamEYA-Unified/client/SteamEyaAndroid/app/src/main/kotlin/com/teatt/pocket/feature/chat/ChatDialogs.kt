package com.teatt.pocket.feature.chat

import com.teatt.pocket.ui.motion.*
import androidx.compose.animation.core.Animatable
import androidx.compose.animation.core.tween
import androidx.compose.ui.geometry.Rect
import androidx.compose.ui.graphics.graphicsLayer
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
import android.Manifest
import android.content.Intent
import android.os.Build
import android.provider.Settings
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.ui.window.Dialog
import androidx.compose.ui.window.DialogProperties
import androidx.core.app.NotificationManagerCompat

@OptIn(ExperimentalMaterial3Api::class)
@Composable
internal fun ChatSheet(close: () -> Unit, content: @Composable ColumnScope.() -> Unit) {
    ModalBottomSheet(
        onDismissRequest = close, sheetState = rememberModalBottomSheetState(skipPartiallyExpanded = true),
        containerColor = MaterialTheme.colorScheme.surface
    ) {
        Column(Modifier.fillMaxWidth().arrive(duration = 175, distance = 5f).navigationBarsPadding().imePadding().padding(bottom = 10.dp), content = content)
    }
}

// Dialog 与聊天列表不在同一窗口。只在点击时获取原卡片的窗口坐标。
internal class BubbleOrigin {
    var bounds: Rect? = null
}
internal val LocalBubbleOrigin = staticCompositionLocalOf<BubbleOrigin?> { null }

@Composable
private fun Modifier.fromBubble(enabled: Boolean): Modifier {
    val motion = LocalMotion.current
    val anchor = LocalBubbleOrigin.current
    val origin = remember { anchor?.bounds }
    if (!enabled || origin == null || origin.isEmpty || !motion.full)
        return arrive(duration = 220, distance = 26f)
    val scale = remember { Animatable(0f) }
    LaunchedEffect(Unit) { scale.animateTo(1f, tween(300)) }
    return graphicsLayer {
        val left = 1f - scale.value
        translationX = (origin.center.x - size.width / 2f) * left
        translationY = (origin.center.y - size.height / 2f) * left
        scaleX = 1f - left * (1f - (origin.width / size.width.coerceAtLeast(1f)).coerceIn(.15f, 1f))
        scaleY = 1f - left * (1f - (origin.height / size.height.coerceAtLeast(1f)).coerceIn(.15f, 1f))
        alpha = (scale.value * 2f).coerceAtMost(1f)
    }
}

@Composable
internal fun FullDialog(close: () -> Unit, fromCard: Boolean = false, content: @Composable ColumnScope.() -> Unit) {
    Dialog(onDismissRequest = close, properties = DialogProperties(usePlatformDefaultWidth = false,
        decorFitsSystemWindows = false)) {
        Surface(Modifier.fillMaxSize().fromBubble(fromCard), color = MaterialTheme.colorScheme.background) {
            Column(Modifier.fillMaxSize().safeDrawingPadding().imePadding(), content = content)
        }
    }
}

@Composable
internal fun RoomActions(model: ChatModel, room: String, close: () -> Unit) {
    val peer = room.peer(model.me)
    val pinned = peer in model.directory.pinned
    val muted = room in model.prefs.muted
    if (peer != null) ActionRow(Icons.Filled.PushPin, if (pinned) "取消置顶" else "置顶聊天") {
        model.setContact(peer, pin = !pinned)
        close()
    }
    ActionRow(if (muted) Icons.Filled.Notifications else Icons.Filled.NotificationsOff,
        if (muted) "恢复消息提醒" else "消息免打扰") {
        model.mute(room)
        close()
    }
}

@Composable
internal fun ContactDialog(model: ChatModel, person: Person, close: () -> Unit, chat: () -> Unit) {
    var note by remember(person.id) { mutableStateOf(model.directory.notes[person.id].orEmpty()) }
    val original = model.directory.notes[person.id].orEmpty()
    val other = person.id > 0 && person.id != model.me
    ChatSheet(close) {
        Column(Modifier.fillMaxWidth().verticalScroll(rememberScrollState()).padding(horizontal = 20.dp),
            horizontalAlignment = Alignment.CenterHorizontally) {
            Avatar(person.nickname, person.avatar, person.id, ai = person.isAi, online = person.online, size = 74.dp)
            Spacer(Modifier.height(10.dp))
            Text(person.nickname, fontWeight = FontWeight.Bold, fontSize = 21.sp)
            val status = if (person.online) person.activity.ifBlank { "在线" }
                else if (person.lastSeen > 0) "上次在线 " + timeLabel(person.lastSeen) else "离线"
            Text(listOfNotNull(person.username.takeIf { it.isNotBlank() }?.let { "@$it" },
                "Lv.${person.level}", status).joinToString("  ·  "), fontSize = 13.sp,
                color = MaterialTheme.colorScheme.onSurfaceVariant)
            if (other) {
                Spacer(Modifier.height(14.dp))
                OutlinedTextField(note, { note = it.take(30) }, Modifier.fillMaxWidth(),
                    singleLine = true, label = { Text("备注名") },
                    trailingIcon = {
                        TextButton(enabled = note.trim() != original, onClick = {
                            model.setContact(person.id, note)
                            close()
                        }) { Text("保存") }
                    })
                Spacer(Modifier.height(14.dp))
                Button(onClick = chat, modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp)) { Text("发消息") }
                RoomActions(model, privateRoom(model.me, person.id), close)
            }
            Spacer(Modifier.height(18.dp))
        }
    }
}

@Composable
internal fun MemberDialog(model: ChatModel, mention: Boolean, close: () -> Unit, title: String? = null, pick: (Person?) -> Unit) {
    var query by remember { mutableStateOf("") }
    val directory = model.directory
    val filtered = remember(directory, query) {
        directory.people.values.filter { (!mention || it.id != model.me) && it.matches(directory, query) }
            .sortedWith(compareByDescending<Person> { it.online }.thenBy { directory.name(it.id) })
    }
    FullDialog(close) {
        Header(title ?: if (mention) "选择要提醒的人" else "大厅成员（${filtered.size}）", close)
        OutlinedTextField(query, { query = it }, Modifier.fillMaxWidth().padding(12.dp),
            singleLine = true, placeholder = { Text("搜索备注、昵称或账号") }, shape = RoundedCornerShape(18.dp),
            leadingIcon = { Icon(Icons.Filled.Search, null) })
        LazyColumn(Modifier.fillMaxSize()) {
            if (mention && query.isBlank()) item {
                ActionRow(Icons.Filled.AlternateEmail, "所有人") { pick(null) }
            }
            items(filtered, key = { it.id }) { person ->
                ContactItem(person, directory) { pick(person) }
            }
        }
    }
}

@Composable
internal fun ReminderRow(label: String, checked: Boolean, onSelect: (Boolean) -> Unit) {
    Row(Modifier.fillMaxWidth().heightIn(min = 54.dp).clickable { onSelect(!checked) }
        .padding(horizontal = 18.dp), verticalAlignment = Alignment.CenterVertically) {
        Text(label, Modifier.weight(1f))
        Switch(checked, onCheckedChange = onSelect)
    }
}

@Composable
internal fun NotificationSettings(model: ChatModel, close: () -> Unit) {
    val context = LocalContext.current
    val prefs = model.prefs
    val manager = remember { NotificationManagerCompat.from(context) }
    var allowed by remember { mutableStateOf(manager.areNotificationsEnabled()) }
    var rejected by remember { mutableStateOf(false) }
    val ask = rememberLauncherForActivityResult(ActivityResultContracts.RequestPermission()) {
        allowed = it
        rejected = !it
    }
    ChatSheet(close) {
        Column(Modifier.verticalScroll(rememberScrollState())) {
            Text("消息提醒", Modifier.padding(horizontal = 18.dp, vertical = 8.dp), fontSize = 19.sp, fontWeight = FontWeight.Bold)
            ReminderRow("私聊", prefs.privateAlerts) { model.settings(prefs.copy(privateAlerts = it)) }
            ReminderRow("群聊大厅", prefs.groupAlerts) { model.settings(prefs.copy(groupAlerts = it)) }
            ReminderRow("有人 @ 我", prefs.mentions) { model.settings(prefs.copy(mentions = it)) }
            ReminderRow("系统通知隐藏正文", prefs.hidePreview) { model.settings(prefs.copy(hidePreview = it)) }
            HorizontalDivider()
            ActionRow(Icons.Filled.Notifications, if (allowed) "系统通知设置" else "开启系统通知") {
                if (Build.VERSION.SDK_INT >= 33 && !allowed && !rejected) {
                    ask.launch(Manifest.permission.POST_NOTIFICATIONS)
                } else {
                    context.startActivity(Intent(Settings.ACTION_APP_NOTIFICATION_SETTINGS)
                        .putExtra(Settings.EXTRA_APP_PACKAGE, context.packageName))
                    close()
                }
            }
            Text("免打扰按本机账号生效。应用在后台保持连接时可以收通知，进程停止后会在下次打开时同步。", Modifier.padding(18.dp),
                fontSize = 13.sp, color = MaterialTheme.colorScheme.onSurfaceVariant)
        }
    }
}
