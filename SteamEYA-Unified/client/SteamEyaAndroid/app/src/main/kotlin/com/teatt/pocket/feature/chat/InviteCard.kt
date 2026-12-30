package com.teatt.pocket.feature.chat

import androidx.compose.foundation.background
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import com.teatt.pocket.data.chat.ChatMessage
import java.text.SimpleDateFormat
import java.util.Date
import java.util.Locale

private fun inviteLabel(status: String, joined: Boolean) = when (status) {
    "revoked" -> "已取消"
    "expired" -> "已过期"
    else -> if (joined) "已加入" else "可加入"
}

@Composable
internal fun InviteBubble(msg: ChatMessage, state: InviteCardState?) {
    val c = MaterialTheme.colorScheme
    val v = state?.value
    val drink = v?.kind == "drink"
    Column(Modifier.widthIn(min=160.dp,max=250.dp)
        .background(if (drink) c.tertiaryContainer else c.secondaryContainer).padding(14.dp)) {
        val color = if (drink) c.onTertiaryContainer else c.onSecondaryContainer
        Text(if (v == null) "同行邀请" else if (drink) "🧋 一起喝" else "🍽 一起吃",
            color=color, fontWeight=FontWeight.Bold,fontSize=13.sp)
        Text(v?.name ?: msg.content.ifBlank { "查看邀请" },color=color,modifier=Modifier.padding(vertical=5.dp),
            fontSize=17.sp,lineHeight=22.sp,maxLines=3,overflow=TextOverflow.Ellipsis)
        if (!v?.restaurant.isNullOrBlank()) Text(v!!.restaurant,color=color,fontSize=12.sp,maxLines=1,overflow=TextOverflow.Ellipsis)
        val footer = when {
            state?.unavailable == true -> "邀请不可用"
            state?.refreshNeeded == true -> "状态待刷新 · 查看详情"
            v != null -> "${v.participantCount} 人同行 · ${inviteLabel(state.status,v.joined)}"
            else -> "查看同行详情"
        }
        Text(footer, color=color,fontSize=12.sp,modifier=Modifier.padding(top=6.dp))
    }
}

@Composable
internal fun InviteDetail(deck: InviteDeck, msg: ChatMessage, close: () -> Unit) {
    val state = deck.cards[msg.id] ?: InviteCardState()
    val v = state.value
    var revokeCheck by remember(msg.id) { mutableStateOf(false) }
    ChatSheet(close) {
        Column(Modifier.fillMaxWidth().heightIn(max=520.dp).verticalScroll(rememberScrollState())
            .testTag("invite-detail").padding(horizontal=20.dp,vertical=8.dp)) {
            Text(if (v?.kind == "drink") "一起喝点啥" else if (v?.kind == "food") "一起吃点啥" else "同行邀请",
                fontSize=21.sp,fontWeight=FontWeight.Bold)
            Spacer(Modifier.height(10.dp))
            if (v == null) {
                Text(msg.content.ifBlank { "同行邀请" })
                if (state.warning.isEmpty()) Text("正在获取邀请…",modifier=Modifier.padding(vertical=8.dp))
            } else {
                Text(v.name,fontSize=22.sp,fontWeight=FontWeight.Bold)
                if (v.restaurant.isNotBlank()) Text("店铺：${v.restaurant}")
                Text("${v.inviterName} 发起 · ${inviteLabel(state.status,v.joined)}",modifier=Modifier.padding(vertical=6.dp))
                Text("共 ${v.participantCount} 人同行",fontWeight=FontWeight.SemiBold)
                if (v.participants.isNotEmpty()) Text(v.participants.take(16).joinToString("、") { it.displayName } +
                    if (v.participantCount > 16) " 等" else "",maxLines=4,overflow=TextOverflow.Ellipsis)
                Text("截止 " + remember(v.expiresAt) { SimpleDateFormat("MM-dd HH:mm", Locale.getDefault()).format(Date(v.expiresAt)) },
                    modifier=Modifier.padding(top=8.dp),fontSize=13.sp)
                Text("加入只表示愿意同行，不会更改用餐任务。",fontSize=13.sp,color=MaterialTheme.colorScheme.onSurfaceVariant)
            }
            if (state.warning.isNotBlank()) Text(state.warning,color=MaterialTheme.colorScheme.error,modifier=Modifier.padding(vertical=8.dp))
            if (state.working) Text("正在提交…",modifier=Modifier.padding(vertical=8.dp))
            val op = state.operation()
            if (op != null) Button(onClick = {
                if (op == InviteOp.REVOKE) revokeCheck = true else deck.act(msg.id,op)
            },modifier=Modifier.fillMaxWidth().padding(top=12.dp).testTag("invite-action")) {
                Text(when (op) {
                    InviteOp.REVOKE -> "取消这次邀请"
                    InviteOp.LEAVE -> "退出同行"
                    InviteOp.JOIN -> if (v?.kind == "drink") "加入一起喝" else "加入一起吃"
                })
            }
            if (state.refreshNeeded && !state.working) OutlinedButton(onClick = { deck.retry(msg.id) },
                modifier=Modifier.fillMaxWidth()) { Text("刷新邀请状态") }
            TextButton(onClick=close,modifier=Modifier.fillMaxWidth()) { Text("关闭") }
        }
    }
    if (revokeCheck && state.operation() == InviteOp.REVOKE) AlertDialog(
        onDismissRequest={revokeCheck=false},title={Text("取消这次邀请？")},
        text={Text("所有同行者都会看到邀请已取消，其他人也不能再加入。")},
        confirmButton={TextButton(onClick={revokeCheck=false;deck.act(msg.id,InviteOp.REVOKE)}){Text("取消邀请")}},
        dismissButton={TextButton(onClick={revokeCheck=false}){Text("保留邀请")}})
}
