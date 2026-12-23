package com.teatt.pocket.feature.chat

import com.teatt.pocket.ui.motion.*
import androidx.compose.animation.*
import androidx.compose.animation.core.tween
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
import androidx.compose.material.icons.automirrored.filled.ArrowBack
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.zIndex
import java.time.Instant
import java.time.LocalDate
import java.time.ZoneId
import java.time.format.DateTimeFormatter

private val clock = DateTimeFormatter.ofPattern("HH:mm")
private val weekday = DateTimeFormatter.ofPattern("M月d日 HH:mm")
private val full = DateTimeFormatter.ofPattern("yyyy年M月d日 HH:mm")

fun timeLabel(ms: Long, compact: Boolean = false): String {
    if (ms <= 0) return ""
    val date = Instant.ofEpochMilli(ms).atZone(ZoneId.systemDefault())
    val now = LocalDate.now()
    return when (date.toLocalDate()) {
        now -> date.format(clock)
        now.minusDays(1) -> if (compact) "昨天" else "昨天 " + date.format(clock)
        else -> if (compact) "${date.monthValue}/${date.dayOfMonth}"
            else date.format(if (date.year == now.year) weekday else full)
    }
}

fun fileSize(bytes: Long): String = when {
    bytes >= 1024 * 1024 -> "%.1f MiB".format(bytes / (1024.0 * 1024))
    bytes >= 1024 -> "%.1f KiB".format(bytes / 1024.0)
    else -> "$bytes B"
}

@Composable
internal fun Avatar(
    name: String, url: String = "", id: Int = 0, hall: Boolean = false, ai: Boolean = false,
    online: Boolean = false, size: Dp = 48.dp, modifier: Modifier = Modifier
) {
    val colors = when {
        hall -> listOf(BrandPink, BrandViolet)
        ai -> listOf(Color(0xFFFFEBD7), Color(0xFFFFDEAD))
        else -> when (id.mod(5)) {
            0 -> listOf(Color(0xFFB683DD), Color(0xFF6B57BD))
            1 -> listOf(Color(0xFF6BA5E0), Color(0xFF387AA1))
            2 -> listOf(Color(0xFF54B5B5), Color(0xFF157970))
            3 -> listOf(Color(0xFFF583A4), Color(0xFFBE537A))
            else -> listOf(Color(0xFF8994D2), Color(0xFF5657A6))
        }
    }
    Box(modifier.size(size), contentAlignment = Alignment.Center) {
        Box(Modifier.fillMaxSize().clip(RoundedCornerShape(size * .32f))
            .background(Brush.linearGradient(colors)), contentAlignment = Alignment.Center) {
            when {
                hall -> Icon(Icons.Filled.Forum, "群聊大厅", Modifier.size(size * .58f), tint = Color.White)
                ai -> Icon(Icons.Filled.LocalFireDepartment, "小火人", Modifier.size(size * .73f), tint = Color(0xFFFF743A))
                else -> Text(name.take(if (name.firstOrNull()?.isHighSurrogate() == true) 2 else 1).ifBlank { "?" },
                    fontSize = (size.value * .42f).sp, maxLines = 1, fontWeight = FontWeight.Bold, color = Color.White)
            }
            if (url.isNotBlank()) AsyncImage(Api.absolute(url), name, Modifier.fillMaxSize(), contentScale = ContentScale.Crop)
        }
        val m = LocalMotion.current
        androidx.compose.animation.AnimatedVisibility(online, Modifier.align(Alignment.BottomEnd),
            enter = fadeIn(tween(m.ms(160))) + scaleIn(tween(m.ms(190)), initialScale = 1f - .45f * m.amount),
            exit = fadeOut(tween(m.ms(125)))) {
            Box(Modifier.size(13.dp)
            .background(Color(0xFF16AA85), CircleShape).border(2.dp, MaterialTheme.colorScheme.surface, CircleShape)
            .semantics { contentDescription = "在线" })
        }
    }
}

@Composable
internal fun Header(
    title: String, back: () -> Unit, subtitle: String = "", actions: @Composable RowScope.() -> Unit = {}
) {
    Row(Modifier.fillMaxWidth().heightIn(min = 56.dp), verticalAlignment = Alignment.CenterVertically) {
        IconButton(onClick = back) {
            Icon(Icons.AutoMirrored.Filled.ArrowBack, "返回")
        }
        Column(Modifier.weight(1f), horizontalAlignment = Alignment.CenterHorizontally) {
            Text(title, fontSize = 17.sp, fontWeight = FontWeight.Bold, maxLines = 1, overflow = TextOverflow.Ellipsis)
            if (subtitle.isNotBlank()) Text(subtitle, fontSize = 12.sp, color = MaterialTheme.colorScheme.onSurfaceVariant,
                maxLines = 1, overflow = TextOverflow.Ellipsis)
        }
        Row(Modifier.widthIn(min = 48.dp), verticalAlignment = Alignment.CenterVertically, content = actions)
    }
    HorizontalDivider(color = MaterialTheme.colorScheme.outline.copy(alpha = .38f))
}

@Composable
internal fun ConnectionBar(model: ChatModel) {
    val text = when (model.connection) {
        Connection.CONNECTING -> "连接中…"
        Connection.SYNCING -> "正在同步消息…"
        Connection.RETRYING -> "连接已断开，正在重连 · 点击重试"
        Connection.EXPIRED -> "登录已过期，请从「我的」退出后重新登录"
        Connection.CONNECTED -> return
    }
    val problem = model.connection == Connection.RETRYING || model.connection == Connection.EXPIRED
    Row(Modifier.fillMaxWidth().background(if (problem) MaterialTheme.colorScheme.errorContainer
        else MaterialTheme.colorScheme.surfaceVariant).clickable(enabled = problem) { model.refresh() }
        .padding(horizontal = 14.dp, vertical = 6.dp),
        horizontalArrangement = Arrangement.Center, verticalAlignment = Alignment.CenterVertically) {
        if (!problem) {
            CircularProgressIndicator(Modifier.size(12.dp), strokeWidth = 1.5.dp)
            Spacer(Modifier.width(6.dp))
        }
        Text(text, color = if (problem) MaterialTheme.colorScheme.onErrorContainer
            else MaterialTheme.colorScheme.onSurfaceVariant, fontSize = 12.sp)
    }
}

@Composable
internal fun ActionRow(icon: ImageVector, title: String, detail: String = "", danger: Boolean = false, action: () -> Unit) {
    Row(Modifier.fillMaxWidth().heightIn(min = 52.dp).pressMotion().clickable(onClick = action)
        .padding(horizontal = 18.dp, vertical = 10.dp), verticalAlignment = Alignment.CenterVertically) {
        val tint = if (danger) MaterialTheme.colorScheme.error else MaterialTheme.colorScheme.onSurface
        Icon(icon, null, Modifier.size(22.dp), tint = tint)
        Spacer(Modifier.width(14.dp))
        Text(title, Modifier.weight(1f), color = tint, fontSize = 16.sp)
        if (detail.isNotEmpty()) Text(detail, color = MaterialTheme.colorScheme.onSurfaceVariant, fontSize = 13.sp)
    }
}

@Composable
internal fun EmptyState(label: String, icon: ImageVector = Icons.Filled.Forum) {
    Column(Modifier.fillMaxWidth().padding(28.dp), horizontalAlignment = Alignment.CenterHorizontally) {
        Icon(icon, null, Modifier.size(34.dp), tint = MaterialTheme.colorScheme.secondary)
        Spacer(Modifier.height(10.dp))
        Text(label, fontSize = 14.sp, color = MaterialTheme.colorScheme.onSurfaceVariant)
    }
}

@Composable
internal fun BoxScope.ChatNotices(model: ChatModel, open: (String, Long) -> Unit) {
    val banner = model.banner
    val hint = model.hint
    val m = LocalMotion.current
    androidx.compose.animation.AnimatedContent(hint to banner, modifier = Modifier.align(Alignment.TopCenter).zIndex(20f),
        transitionSpec = {
            (fadeIn(tween(m.ms(170))) + slideInVertically(tween(m.ms(220))) { (-it * m.amount).toInt() })
                .togetherWith(fadeOut(tween(m.ms(135)))).using(null)
        }, label = "toast") { (hint, banner) ->
        if (hint == null && banner == null) return@AnimatedContent
        Surface(Modifier.statusBarsPadding().padding(12.dp)
            .widthIn(max = 480.dp), shape = RoundedCornerShape(18.dp), shadowElevation = 5.dp,
            color = if (hint != null) MaterialTheme.colorScheme.inverseSurface else MaterialTheme.colorScheme.surface) {
            if (hint != null) Text(hint, Modifier.padding(16.dp), color = MaterialTheme.colorScheme.inverseOnSurface)
            else if (banner != null) {
                Row(Modifier.fillMaxWidth().clickable { open(banner.message.room, banner.message.id) }
                    .padding(start = 12.dp, top = 8.dp, bottom = 8.dp), verticalAlignment = Alignment.CenterVertically) {
                    Avatar(banner.message.fromName, banner.message.fromAvatar, banner.message.fromId, size = 40.dp)
                    Column(Modifier.weight(1f).padding(horizontal = 12.dp)) {
                        Text(banner.title, maxLines = 1, fontWeight = FontWeight.SemiBold, overflow = TextOverflow.Ellipsis)
                        Text(banner.message.preview(), maxLines = 1, fontSize = 13.sp, overflow = TextOverflow.Ellipsis,
                            color = MaterialTheme.colorScheme.onSurfaceVariant)
                    }
                    IconButton(onClick = { model.banner = null }) { Icon(Icons.Filled.Close, "关闭提醒") }
                }
            }
        }
    }
}
