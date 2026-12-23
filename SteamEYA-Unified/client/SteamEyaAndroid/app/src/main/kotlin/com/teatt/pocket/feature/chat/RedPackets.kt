package com.teatt.pocket.feature.chat

import com.teatt.pocket.ui.motion.*
import androidx.activity.compose.BackHandler
import androidx.compose.animation.core.*
import androidx.compose.ui.graphics.graphicsLayer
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
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.ui.text.input.KeyboardType
import com.teatt.pocket.core.ApiException
import kotlinx.coroutines.ensureActive
import kotlinx.serialization.json.*

internal val red = Color(0xFFD64E3C)

@Composable
internal fun SendPacketDialog(model: ChatModel, close: () -> Unit) {
    var exp by remember { mutableStateOf(false) }
    var fixed by remember { mutableStateOf(false) }
    var quantity by remember { mutableStateOf("") }
    var count by remember { mutableStateOf("") }
    var remark by remember { mutableStateOf("") }
    var sending by remember { mutableStateOf(false) }
    var uncertain by remember { mutableStateOf(false) }
    var error by remember { mutableStateOf("") }
    var balance by remember { mutableStateOf<Long?>(null) }
    val scope = rememberCoroutineScope()
    val unit = if (exp) "经验" else "积分"
    val amount = quantity.toLongOrNull() ?: 0
    val n = count.toIntOrNull() ?: 0
    val total = if (fixed) amount * n else amount
    val valid = n in 1..100 && total in n.toLong()..1_000_000L &&
        (model.isAdmin || balance == null || total <= balance!!)
    LaunchedEffect(Unit) {
        runCatching { model.api.get("/api/points/me") }.onSuccess { balance = it.long("balance") }
    }
    FullDialog({ if (!sending) close() }) {
        Header("发群红包", { if (!sending) close() }, "群聊大厅")
        Column(Modifier.fillMaxSize().verticalScroll(rememberScrollState()).padding(18.dp),
            verticalArrangement = Arrangement.spacedBy(12.dp)) {
            if (model.isAdmin) Row(horizontalArrangement = Arrangement.spacedBy(12.dp)) {
                FilterChip(!exp, { exp = false }, { Text("积分红包") }, enabled = !sending)
                FilterChip(exp, { exp = true }, { Text("经验红包") }, enabled = !sending)
            }
            Row(horizontalArrangement = Arrangement.spacedBy(12.dp)) {
                FilterChip(!fixed, { fixed = false }, { Text("拼手气") }, enabled = !sending)
                FilterChip(fixed, { fixed = true }, { Text("普通红包") }, enabled = !sending)
            }
            AmountField(quantity, if (fixed) "每份$unit" else "总$unit", !sending) { quantity = it.take(7) }
            AmountField(count, "红包个数（1–100）", !sending) { count = it.take(3) }
            OutlinedTextField(remark, { remark = it.take(40) }, Modifier.fillMaxWidth(), enabled = !sending,
                placeholder = { Text("恭喜发财，大吉大利") }, label = { Text("祝福语") })
            Text("共 $total $unit", fontSize = 24.sp, fontWeight = FontWeight.Bold)
            Text(if (model.isAdmin) "管理员发送不扣余额" else "可用积分  ${balance ?: "—"}",
                color = MaterialTheme.colorScheme.onSurfaceVariant)
            if (!valid && quantity.isNotEmpty() && count.isNotEmpty()) {
                Text("请检查余额和份数，每份至少 1，总额最多 100 万。", color = MaterialTheme.colorScheme.error)
            }
            if (error.isNotEmpty()) Text(error, color = MaterialTheme.colorScheme.error)
            Button(onClick = {
                if (sending || uncertain) return@Button
                sending = true
                scope.launch {
                    try {
                        val result = model.api.post("/api/redpacket/send", buildJsonObject {
                            put("asset", if (exp) "exp" else "points")
                            put("mode", if (fixed) "fixed" else "random")
                            put("total", total)
                            put("per", if (fixed) amount else 0)
                            put("count", n)
                            put("remark", remark)
                        })
                        model.packets[result.long("id")] = result.obj("packet")
                        model.refresh()
                        model.notice("红包已发到群聊大厅")
                        close()
                    } catch (e: Exception) {
                        ensureActive()
                        uncertain = e !is ApiException || e.code !in 400..499
                        error = if (uncertain) "结果暂未确认。请先查看大厅和积分明细，避免重复发送。" else e.message.orEmpty()
                        if (uncertain) model.refresh()
                    } finally { sending = false }
                }
            }, enabled = valid && !sending && !uncertain, modifier = Modifier.fillMaxWidth().heightIn(min = 50.dp),
                colors = ButtonDefaults.buttonColors(containerColor = red)) {
                Text(if (sending) "发送中…" else "确认发送 $n 份红包")
            }
        }
    }
}

@Composable
internal fun AmountField(value: String, label: String, enabled: Boolean = true, onChange: (String) -> Unit) {
    OutlinedTextField(value, { onChange(it.filter { c -> c in '0'..'9' }) }, Modifier.fillMaxWidth(),
        enabled = enabled, label = { Text(label) }, singleLine = true,
        keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Number))
}

@Composable
internal fun PacketDialog(model: ChatModel, id: Long, close: () -> Unit) {
    val m = LocalMotion.current
    val tick = tapFeedback()
    var received by remember(id) { mutableStateOf(false) }
    var grabbing by remember(id) { mutableStateOf(false) }
    val spin = remember { Animatable(0f) }
    LaunchedEffect(grabbing, m.full) {
        if (grabbing && m.full) spin.animateTo(360f, infiniteRepeatable(tween(570, easing = LinearEasing)))
        else spin.snapTo(0f)
    }
    var detail by remember(id) { mutableStateOf<JsonObject?>(null) }
    var busy by remember { mutableStateOf(false) }
    var error by remember { mutableStateOf("") }
    var refresh by remember { mutableIntStateOf(0) }
    val scope = rememberCoroutineScope()
    LaunchedEffect(id, refresh) {
        busy = true
        error = ""
        try {
            val packet = model.api.get("/api/redpacket/$id").obj("packet")
            model.packets[id] = packet
            detail = packet
        } catch (e: Exception) {
            ensureActive()
            error = e.message ?: "红包暂不可用"
        } finally { busy = false }
    }
    FullDialog({ if (!busy || detail == null) close() }, fromCard = true) {
        Header("红包详情", { if (!busy || detail == null) close() }) {
            IconButton(onClick = { refresh++ }, enabled = !busy) { Icon(Icons.Filled.Refresh, "刷新") }
        }
        if (busy) LinearProgressIndicator(Modifier.fillMaxWidth())
        if (error.isNotEmpty()) Text(error, Modifier.padding(18.dp), color = MaterialTheme.colorScheme.error)
        detail?.let { packet ->
            val unit = packet.str("assetName").ifBlank { if (packet.str("asset") == "exp") "经验" else "积分" }
            LazyColumn(Modifier.fillMaxWidth(), contentPadding = PaddingValues(16.dp)) {
                item {
                    Column(Modifier.fillMaxWidth().arrive(id, 265, 8f, .15f).smoothSize()
                        .clip(RoundedCornerShape(24.dp)).packetReveal(received)
                        .background(Brush.linearGradient(listOf(Color(0xFFDF573C), Color(0xFFBA332F)))).padding(22.dp),
                        horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(10.dp)) {
                        Text("${packet.str("senderName")} 的${unit}红包", color = Color.White, fontSize = 17.sp)
                        Text(packet.str("remark").ifBlank { "恭喜发财，大吉大利" }, color = Color(0xFFFFE2AE), fontWeight = FontWeight.Bold)
                        if (packet.str("myAmount").isNotBlank()) {
                            val total = packet.int("myAmount")
                            var shown by remember { mutableIntStateOf(if (received) 0 else total) }
                            LaunchedEffect(total) { shown = total }
                            val rolling by animateIntAsState(shown, tween(m.ms(610)), label = "packetAmount")
                            Text("已领取 $rolling $unit", fontSize = 23.sp, color = Color.White, fontWeight = FontWeight.Bold)
                        }
                        else if (packet.yes("canGrab")) Button(onClick = {
                            if (busy) return@Button
                            busy = true
                            grabbing = true
                            tick()
                            scope.launch {
                                try {
                                    val result = model.api.post("/api/redpacket/$id/grab")
                                    received = result.obj("packet").str("myAmount").isNotEmpty()
                                    detail = result.obj("packet")
                                    model.packets[id] = result.obj("packet")
                                    refresh++
                                } catch (e: Exception) {
                                    ensureActive()
                                    error = e.message ?: "领取结果待确认，请刷新"
                                    detail = null
                                } finally { grabbing = false; busy = false }
                            }
                        }, enabled = !busy, colors = ButtonDefaults.buttonColors(containerColor = Color(0xFFFFDA93),
                            contentColor = Color(0xFF91331A)), shape = CircleShape, modifier = Modifier.size(82.dp).graphicsLayer {
                                rotationY = spin.value
                                cameraDistance = density * 12f
                            }) {
                            Text("开", fontSize = 26.sp, fontWeight = FontWeight.Bold)
                        } else Text(when (packet.str("status")) {
                            "active" -> "等待领取"
                            "expired" -> "红包已过期"
                            else -> "红包已领完"
                        }, color = Color.White)
                    }
                    Text("已领取 ${packet.int("grabbedCount")}/${packet.int("count")} 份  ·  共 ${packet.long("total")} $unit",
                        Modifier.padding(vertical = 18.dp), fontWeight = FontWeight.SemiBold)
                }
                items(packet.objects("grabs")) { grab ->
                    Row(Modifier.fillMaxWidth().padding(vertical = 10.dp), verticalAlignment = Alignment.CenterVertically) {
                        Column(Modifier.weight(1f)) {
                            Text(grab.str("name"))
                            Text(timeLabel(grab.long("createdAt")), fontSize = 12.sp, color = MaterialTheme.colorScheme.onSurfaceVariant)
                        }
                        Text("${grab.long("amount")} $unit", fontWeight = FontWeight.Bold)
                    }
                }
            }
        }
    }
}
