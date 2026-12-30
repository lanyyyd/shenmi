package com.teatt.pocket.feature.eat

import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.window.Dialog
import com.teatt.pocket.core.ApiException
import com.teatt.pocket.data.EatInvites
import com.teatt.pocket.data.EatUser
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.launch
import java.util.UUID

// Selected result only, never the wheel name/weights/other options. Retry after a lost reply
// reuses the same key for this draw + type + stable destination, also after picker close/reopen.
internal data class InviteDestination(val userId: Int?, val label: String)
internal class InviteShareKeys {
    private val keys = mutableMapOf<Pair<String,Int?>,String>()
    fun forTarget(kind:String, toId:Int?) = keys.getOrPut(kind to toId){ UUID.randomUUID().toString() }
    // Only a definite server receipt ends this attempt. A later deliberate share is a new invitation.
    fun confirmed(kind:String, toId:Int?) { keys.remove(kind to toId) }
}

@Composable
internal fun InviteShareDialog(token:String, wheelKind:String, result:Wedge, keys:InviteShareKeys,
                              onDismiss:()->Unit, onSent:(String)->Unit) {
    var busy by remember { mutableStateOf(false) }
    Dialog(onDismissRequest={if(!busy) onDismiss()}) {
        // Load and observe state within the dialog window's own composition. A fast
        // gateway can otherwise finish before a newly opened window observes its first frame.
        var kind by remember { mutableStateOf(if(wheelKind=="drink") "drink" else "food") }
        var query by remember { mutableStateOf("") }
        var supported by remember { mutableStateOf<Boolean?>(null) }
        var members by remember { mutableStateOf<List<EatUser>?>(null) }
        var loadError by remember { mutableStateOf("") }; var reload by remember { mutableIntStateOf(0) }
        var pending by remember { mutableStateOf<InviteDestination?>(null) }
        var sendError by remember { mutableStateOf("") }
        var ended by remember { mutableStateOf(false) }
        val scope = rememberCoroutineScope()
        LaunchedEffect(token,reload) {
            loadError=""
            try {
                if(supported!=true) supported=EatInvites.supported(token)
                if(supported!=true) return@LaunchedEffect
                members=EatInvites.members(token).filter{it.id>0 && it.username.isNotBlank()}.distinctBy{it.id} }
            catch(e:CancellationException){throw e}
            catch(e:Exception){loadError=e.message?:"暂时无法读取好友"}
        }
        fun send(target:InviteDestination) {
            if(busy || ended || (pending!=null && pending!=target)) return
            busy=true; pending=target; sendError=""
            val chosenKind=kind
            val requestKey=keys.forTarget(chosenKind,target.userId)
            scope.launch {
                try {
                    val receipt=EatInvites.create(token,chosenKind,result.name,result.dishId,target.userId,requestKey)
                    keys.confirmed(chosenKind,target.userId)
                    if(receipt.status=="revoked" || receipt.status=="expired"){
                        ended=true;sendError="已找到原邀请，但它已结束。关闭后可重新分享。"
                    } else onSent(target.label)
                } catch(e:CancellationException){throw e}
                catch(e:Exception){
                    sendError=when((e as? ApiException)?.code) {
                        -1,502 -> "没有收到完整回执。可在原会话查看，或重试同一张邀请。"
                        else -> e.message?:"邀请发送失败，请重试"
                    }
                } finally {busy=false}
            }
        }
        Surface(shape=MaterialTheme.shapes.large) {
            Column(Modifier.fillMaxWidth().heightIn(max=590.dp).imePadding().padding(16.dp).testTag("invite-share-dialog")) {
                Text("分享到聊天室", style=MaterialTheme.typography.titleLarge)
                Spacer(Modifier.height(6.dp))
                Text(result.name + if(result.store.isBlank()) "" else " · ${result.store}",
                    maxLines=2,overflow=TextOverflow.Ellipsis,fontWeight=FontWeight.SemiBold)
                val target=pending
                if (target!=null) {
                    Text("发送到：${target.label}",Modifier.padding(vertical=8.dp))
                    if(busy) LinearProgressIndicator(Modifier.fillMaxWidth())
                    else if(sendError.isNotEmpty()) {
                        Text(sendError, color=MaterialTheme.colorScheme.error)
                        if(!ended) TextButton(onClick={send(target)}) { Text("重试原会话") }
                    }
                } else if(supported!=true) {
                    Text(if(supported==false) "当前网关不支持聊天室邀请。请使用配套的在线服务端，原有转盘仍可使用。"
                         else if(loadError.isNotEmpty()) loadError else "正在检查分享服务…",
                         modifier=Modifier.padding(vertical=8.dp))
                    if(loadError.isNotEmpty() || supported==false) TextButton(onClick={supported=null;reload++}){Text("重新检查")}
                } else {
                    Text("点选会话即发送。只分享本次结果，不更改任何人的用餐任务。",
                        style=MaterialTheme.typography.bodySmall)
                    if(wheelKind=="custom") Row(horizontalArrangement=Arrangement.spacedBy(8.dp)){
                        FilterChip(selected=kind=="food",onClick={kind="food"},label={Text("一起吃")})
                        FilterChip(selected=kind=="drink",onClick={kind="drink"},label={Text("一起喝")})
                    }
                    LazyColumn(Modifier.fillMaxWidth().weight(1f,fill=false),
                        verticalArrangement=Arrangement.spacedBy(4.dp)) {
                        item {
                            TextButton(onClick={send(InviteDestination(null,"群聊大厅"))},
                                modifier=Modifier.fillMaxWidth().testTag("invite-dest-group")) {Text("群聊大厅 · 发到群聊")}
                        }
                        item {
                            OutlinedTextField(query,{query=it},singleLine=true,label={Text("搜索昵称或用户名")},
                                modifier=Modifier.fillMaxWidth().testTag("invite-member-query"))
                        }
                        if(loadError.isNotEmpty()) item {
                            Text("好友列表：$loadError",color=MaterialTheme.colorScheme.error)
                            TextButton(onClick={members=null;reload++}){Text("重新加载好友")}
                        }
                        val list=members
                        if(list==null && loadError.isEmpty()) item {Text("正在加载好友…")}
                        if(list!=null){
                            val q=query.trim()
                            val filtered=list.filter{q.isEmpty() || it.username.contains(q,true) || it.nickname.contains(q,true)}
                            if(filtered.isEmpty()) item{Text(if(q.isBlank())"没有可私聊的成员" else "没有匹配的好友")}
                            items(filtered,key={it.id}){user->
                                val name=user.displayName
                                Column(Modifier.fillMaxWidth().heightIn(min=48.dp).testTag("invite-dest-${user.id}")
                                    .clickable(role=Role.Button){send(InviteDestination(user.id,"@${user.username}"))}
                                    .padding(horizontal=8.dp,vertical=4.dp),
                                    verticalArrangement=Arrangement.Center){
                                    Text(name,maxLines=1,overflow=TextOverflow.Ellipsis)
                                    Text("@${user.username}",style=MaterialTheme.typography.bodySmall,maxLines=1,overflow=TextOverflow.Ellipsis)
                                }
                            }
                        }
                    }
                }
                TextButton(enabled=!busy, onClick=onDismiss, modifier=Modifier.align(Alignment.End)){
                    Text(if(target==null)"取消" else "关闭")
                }
            }
        }
    }
}
