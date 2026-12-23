package com.teatt.pocket.feature.chat

import com.teatt.pocket.ui.motion.*
import androidx.activity.compose.BackHandler
import androidx.compose.foundation.*
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.*
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.filled.ReceiptLong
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
import androidx.compose.foundation.text.selection.SelectionContainer
import com.teatt.pocket.core.ApiException
import kotlinx.coroutines.ensureActive
import kotlinx.coroutines.isActive
import kotlinx.serialization.json.*

private enum class Benefit(val title: String, val path: String = "", val field: String = "") {
    HOME("福利中心", "points/signin-week"),
    SHOP("积分商城", "points/items", "items"),
    SEND("转赠积分"),
    ORDERS("我的订单", "points/orders", "orders"),
    POINTS("积分明细", "points/logs", "logs"),
    GACHA("抽卡", "gacha/info", "pools"),
    DRAWS("抽卡记录", "gacha/logs", "logs"),
    LEVEL("经验明细", "level/logs", "logs"),
    RANK("等级榜", "level/board", "board")
}

private data class Purchase(val prompt: String, val path: String, val body: JsonObject)

@Composable
fun WelfareScreen(model: ChatModel, close: () -> Unit) {
    var page by remember { mutableStateOf(Benefit.HOME) }
    var data by remember { mutableStateOf(buildJsonObject {}) }
    var level by remember { mutableStateOf(buildJsonObject {}) }
    var rows by remember { mutableStateOf(listOf<JsonObject>()) }
    var balance by remember { mutableStateOf<Long?>(null) }
    var loading by remember { mutableStateOf(false) }
    var sending by remember { mutableStateOf(false) }
    var error by remember { mutableStateOf("") }
    var offset by remember { mutableIntStateOf(0) }
    var refresh by remember { mutableIntStateOf(0) }
    var confirm by remember { mutableStateOf<Purchase?>(null) }
    var reward by remember { mutableStateOf("") }
    var results by remember { mutableStateOf(listOf<JsonObject>()) }
    var media by remember { mutableStateOf<ChatMessage?>(null) }
    var uncertain by remember { mutableStateOf<String?>(null) }
    val scope = rememberCoroutineScope()

    fun visit(target: Benefit) {
        if (sending) return
        if (page != Benefit.RANK || target != page) rows = emptyList()
        offset = 0
        data = buildJsonObject {}
        error = ""
        page = target
        refresh++
    }
    fun back() {
        if (sending) return
        if (page == Benefit.HOME) close() else visit(Benefit.HOME)
    }

    BackHandler(onBack = ::back)
    fun submit(order: Purchase) {
        if (sending) return
        confirm = null
        sending = true
        error = ""
        scope.launch {
            try {
                val reply = model.api.post("/api/${order.path}", order.body)
                if ("balance" in reply) balance = reply.long("balance")
                sending = false
                when (order.path) {
                    "points/signin" -> {
                        reward = if (reply.yes("already")) "今天已签到" else "签到成功  +${reply.long("points")} 积分"
                        visit(Benefit.HOME)
                    }
                    "points/redeem" -> {
                        reward = "兑换成功，请在订单中查看"
                        visit(Benefit.ORDERS)
                    }
                    "points/transfer" -> {
                        reward = "转赠成功"
                        visit(Benefit.POINTS)
                    }
                    "gacha/draw" -> {
                        results = reply.objects("results")
                        visit(Benefit.GACHA)
                    }
                }
            } catch (e: Exception) {
                ensureActive()
                if (e is ApiException && e.code in 400..499) error = e.message
                else uncertain = order.path
            } finally { sending = false }
        }
    }

    LaunchedEffect(page, refresh, offset) {
        loading = true
        error = ""
        try {
            if (page.path.isNotEmpty()) {
                val res = model.api.get("/api/${page.path}", mapOf("limit" to "50", "offset" to offset.toString()))
                data = res
                if ("balance" in res) balance = res.long("balance")
                val more = res.objects(page.field)
                rows = if (offset == 0) more else (rows + more).distinctBy { it.str("id") }
            }
            if (page == Benefit.HOME) {
                runCatching { model.api.get("/api/level/me") }.onSuccess {
                    if (level.isNotEmpty() && it.int("level") > level.int("level")) {
                        reward = "升级至 Lv.${it.int("level")}  $reward"
                    }
                    level = it
                }
            }
        } catch (e: Exception) {
            ensureActive()
            error = e.message ?: "加载失败"
        } finally { if (isActive) loading = false }
    }

    Surface(Modifier.fillMaxSize(), color = MaterialTheme.colorScheme.background) {
        Column(Modifier.fillMaxSize().safeDrawingPadding().imePadding()) {
            Header(page.title, ::back, if (page == Benefit.HOME || balance == null) "" else "余额 $balance 积分") {
                IconButton(onClick = { visit(page) }, enabled = !sending && !loading) { Icon(Icons.Filled.Refresh, "刷新") }
            }
            if (reward.isNotEmpty()) RewardFeedback(reward) { reward = "" }
            if (loading || sending) LinearProgressIndicator(Modifier.fillMaxWidth())
            if (error.isNotEmpty()) Text(error, Modifier.padding(14.dp), color = MaterialTheme.colorScheme.error)
            key(page) {
                LazyColumn(Modifier.weight(1f).arrive(page, 215), contentPadding = PaddingValues(14.dp),
                    verticalArrangement = Arrangement.spacedBy(10.dp)) {
                    when (page) {
                        Benefit.HOME -> {
                            item {
                                WalletCard(data, level, balance, !sending && !loading && data.isNotEmpty()) {
                                    submit(Purchase("", "points/signin", buildJsonObject {}))
                                }
                            }
                            item {
                                BenefitCard {
                                    ActionRow(Icons.Filled.Storefront, "积分商城") { visit(Benefit.SHOP) }
                                    ActionRow(Icons.AutoMirrored.Filled.ReceiptLong, "我的订单") { visit(Benefit.ORDERS) }
                                    ActionRow(Icons.Filled.Redeem, "转赠积分") { visit(Benefit.SEND) }
                                    ActionRow(Icons.Filled.AccountBalanceWallet, "积分明细") { visit(Benefit.POINTS) }
                                }
                            }
                            item {
                                BenefitCard {
                                    ActionRow(Icons.Filled.AutoAwesome, "抽卡") { visit(Benefit.GACHA) }
                                    ActionRow(Icons.Filled.History, "抽卡记录") { visit(Benefit.DRAWS) }
                                    ActionRow(Icons.Filled.Leaderboard, "等级榜") { visit(Benefit.RANK) }
                                    ActionRow(Icons.Filled.Timeline, "经验明细") { visit(Benefit.LEVEL) }
                                }
                            }
                        }
                        Benefit.SEND -> item { TransferForm(model, balance, sending) { confirm = it } }
                        Benefit.SHOP -> items(rows) { item -> ProductCard(item, balance, sending) { confirm = it } }
                        Benefit.ORDERS -> items(rows) { item -> OrderCard(item) { media = it } }
                        Benefit.POINTS, Benefit.LEVEL -> items(rows) { line ->
                            BenefitCard { LedgerRow(line, page == Benefit.POINTS) }
                        }
                        Benefit.RANK -> items(rows, key = { it.long("userId") }) { person ->
                            Box(if (LocalMotion.current.full) Modifier.animateItem() else Modifier) {
                                BenefitCard {
                                    Row(Modifier.padding(14.dp), verticalAlignment = Alignment.CenterVertically) {
                                        Text("#${person.int("rank")}", Modifier.widthIn(min = 42.dp),
                                            fontWeight = FontWeight.Bold, color = MaterialTheme.colorScheme.secondary)
                                        Avatar(person.str("nickname"), person.str("avatar"), person.int("userId"), size = 40.dp)
                                        Column(Modifier.weight(1f).padding(horizontal = 10.dp)) {
                                            Text(person.str("nickname"), fontWeight = FontWeight.SemiBold,
                                                color = if (person.yes("isMe")) MaterialTheme.colorScheme.primary else LocalContentColor.current)
                                            Text("${person.long("exp")} 经验", fontSize = 12.sp)
                                        }
                                        Text("Lv.${person.int("level")}", fontWeight = FontWeight.Bold)
                                    }
                                }
                            }
                        }
                        Benefit.GACHA -> {
                            if (!data.yes("enabled") && data.isNotEmpty()) item { EmptyState("抽卡暂未开启") }
                            if (data.yes("enabled")) items(rows) { pool ->
                                PoolCard(pool, data.obj("rates"), balance, sending) { confirm = it }
                            }
                        }
                        Benefit.DRAWS -> items(rows) { entry ->
                            BenefitCard { PrizeRow(entry, log = true) }
                        }
                    }
                    if (!loading && error.isEmpty() && page.field.isNotEmpty() && rows.isEmpty() &&
                        (page != Benefit.GACHA || data.yes("enabled"))) item { EmptyState("暂无记录", Icons.Filled.Inbox) }
                    if (data.int("total") > rows.size && !loading && rows.isNotEmpty()) item {
                        TextButton(onClick = { offset = rows.size }, modifier = Modifier.fillMaxWidth()) { Text("加载更多") }
                    }
                }
            }
        }
    }
    confirm?.let { order ->
        AlertDialog(onDismissRequest = { confirm = null }, title = { Text("确认操作") },
            text = { Text(order.prompt) },
            confirmButton = { Button(onClick = { submit(order) }, enabled = !sending) { Text("确认") } },
            dismissButton = { TextButton(onClick = { confirm = null }) { Text("取消") } })
    }
    uncertain?.let { action ->
        fun check() {
            uncertain = null
            visit(when (action) {
                "points/redeem" -> Benefit.ORDERS
                "gacha/draw" -> Benefit.DRAWS
                else -> Benefit.POINTS
            })
        }
        AlertDialog(onDismissRequest = ::check, title = { Text("操作结果待确认") },
            text = { Text("暂未收到服务器确认，请先核对记录，避免重复扣除积分。") },
            confirmButton = { TextButton(onClick = ::check) { Text("核对记录") } })
    }
    if (results.isNotEmpty()) ChatSheet({ results = emptyList() }) {
        DrawResults(results)
    }
    media?.let { MediaDialog(model, it) { media = null } }
}

@Composable
private fun BenefitCard(content: @Composable ColumnScope.() -> Unit) {
    Surface(Modifier.fillMaxWidth(), shape = RoundedCornerShape(20.dp), color = MaterialTheme.colorScheme.surface) {
        Column(Modifier.smoothSize(), content = content)
    }
}

@Composable
private fun WalletCard(data: JsonObject, level: JsonObject, balance: Long?, enabled: Boolean, sign: () -> Unit) {
    val colors = MaterialTheme.colorScheme
    val signed = data.yes("signedToday")
    Column(Modifier.fillMaxWidth().clip(RoundedCornerShape(24.dp))
        .background(Brush.linearGradient(listOf(colors.primaryContainer, colors.secondary.copy(alpha = .12f))))
        .padding(18.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
        Text("可用积分", fontSize = 14.sp)
        Row(verticalAlignment = Alignment.CenterVertically) {
            Counter(balance?.toString() ?: "—", Modifier.weight(1f)) {
                Text(it, fontSize = 33.sp, fontWeight = FontWeight.Bold)
            }
            Button(enabled = enabled && !signed, onClick = sign, modifier = Modifier.pressMotion()) {
                Swap(signed) { Text(if (it) "已签到" else "今日签到") }
            }
        }
        Text("连续签到 ${data.int("streak")} 天", fontWeight = FontWeight.SemiBold)
        Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween) {
            data.objects("days").forEach { day ->
                Column(horizontalAlignment = Alignment.CenterHorizontally) {
                    Text(day.str("label"), fontSize = 11.sp)
                    Text(if (day.str("status") == "signed") "+${day.int("points")}" else "—",
                        fontWeight = FontWeight.Bold, fontSize = 13.sp, color = colors.onPrimaryContainer)
                }
            }
        }
        if (level.isNotEmpty()) {
            HorizontalDivider(color = colors.outline.copy(alpha = .4f))
            Text("Lv.${level.int("level")}   ${level.long("exp")} 经验", fontWeight = FontWeight.SemiBold)
            val ratio by smoothProgress(level.str("ratio").toFloatOrNull() ?: 0f)
            LinearProgressIndicator(progress = { ratio }, modifier = Modifier.fillMaxWidth())
            Text(if (level.yes("isMax")) "已满级" else "距离升级还差 ${level.long("remain")} 经验", fontSize = 13.sp)
        }
    }
}

@Composable
private fun TransferForm(model: ChatModel, balance: Long?, sending: Boolean, confirm: (Purchase) -> Unit) {
    var user by remember { mutableStateOf("") }
    var amount by remember { mutableStateOf("") }
    var remark by remember { mutableStateOf("") }
    var choose by remember { mutableStateOf(false) }
    val count = amount.toLongOrNull() ?: 0
    val recipient = model.directory.people.values.find { it.username == user.trim() }
    BenefitCard {
        Column(Modifier.padding(16.dp), verticalArrangement = Arrangement.spacedBy(12.dp)) {
            OutlinedTextField(user, { user = it }, Modifier.fillMaxWidth(), singleLine = true, enabled = !sending,
                label = { Text("对方账号") }, trailingIcon = {
                    IconButton(onClick = { choose = true }) { Icon(Icons.Filled.Contacts, "选择联系人") }
                })
            if (recipient != null) Text("收款人  ${recipient.nickname}（@${recipient.username}）")
            AmountField(amount, "转赠积分", !sending) { amount = it.take(9) }
            OutlinedTextField(remark, { remark = it.take(200) }, Modifier.fillMaxWidth(), enabled = !sending,
                label = { Text("留言") }, maxLines = 3)
            Button(
                enabled = !sending && user.isNotBlank() && recipient?.id != model.me &&
                    count > 0 && (balance == null || count <= balance),
                modifier = Modifier.fillMaxWidth(), onClick = {
                    confirm(Purchase("向 ${recipient?.nickname.orEmpty()}（${user.trim()}）转赠 $count 积分？",
                        "points/transfer", buildJsonObject {
                            put("to", user.trim())
                            put("amount", count)
                            put("remark", remark)
                        }))
                }
            ) { Text("转赠") }
            if (balance != null && count > balance) Text("积分余额不足", color = MaterialTheme.colorScheme.error)
        }
    }
    if (choose) MemberDialog(model, false, { choose = false }) {
        if (it != null && it.id != model.me) user = it.username
        choose = false
    }
}

@Composable
private fun ProductCard(item: JsonObject, balance: Long?, sending: Boolean, confirm: (Purchase) -> Unit) {
    val title = item.str("name")
    val price = item.long("price")
    val stock = item.int("stock")
    var details by remember(item.long("id")) { mutableStateOf(false) }
    BenefitCard {
        Column(Modifier.padding(16.dp), verticalArrangement = Arrangement.spacedBy(9.dp)) {
            if (item.str("image").isNotEmpty()) AsyncImage(Api.absolute(item.str("image")), title,
                Modifier.fillMaxWidth().heightIn(max = 180.dp).clip(RoundedCornerShape(14.dp)), contentScale = ContentScale.Fit)
            Text(title, fontSize = 18.sp, fontWeight = FontWeight.Bold)
            if (item.str("description").isNotBlank()) {
                TextButton(onClick = { details = !details }) { Text(if (details) "收起详情" else "商品详情") }
                if (details) Text(item.str("description"), Modifier.arrive(), fontSize = 14.sp)
            }
            Row(verticalAlignment = Alignment.CenterVertically) {
                Text("$price 积分" + if (stock >= 0) " · 剩余 $stock" else "", Modifier.weight(1f))
                val enough = balance == null || balance >= price
                Button(enabled = stock != 0 && !sending && enough, onClick = {
                    confirm(Purchase("使用 $price 积分兑换「$title」？", "points/redeem",
                        buildJsonObject { put("itemId", item.long("id")) }))
                }) { Text(when { stock == 0 -> "已售罄"; !enough -> "积分不足"; else -> "兑换" }) }
            }
        }
    }
}

@Composable
private fun OrderCard(item: JsonObject, open: (ChatMessage) -> Unit) {
    BenefitCard {
        Column(Modifier.padding(16.dp), verticalArrangement = Arrangement.spacedBy(7.dp)) {
            Row {
                Text(item.str("itemName"), Modifier.weight(1f), fontWeight = FontWeight.Bold)
                Text(item.str("statusText"), color = MaterialTheme.colorScheme.secondary)
            }
            Text("#${item.long("id")} · ${item.long("price")} 积分 · ${timeLabel(item.long("createdAt"))}",
                fontSize = 12.sp, color = MaterialTheme.colorScheme.onSurfaceVariant)
            val reply = item.obj("reply")
            if (reply.str("text").isNotBlank()) SelectionContainer { Text(reply.str("text")) }
            reply.objects("files").forEach { f ->
                val filename = f.str("name").ifBlank { "订单附件" }
                ActionRow(Icons.Filled.AttachFile, filename, fileSize(f.long("size"))) {
                    open(ChatMessage(HALL, 0, "", f.long("createdAt"), kind = f.str("kind"),
                        fileName = filename, filePath = f.str("url"), fileSize = f.long("size")))
                }
            }
        }
    }
}

@Composable
private fun LedgerRow(line: JsonObject, points: Boolean) {
    val delta = line.long("delta")
    val unit = if (points) "积分" else "经验"
    Row(Modifier.padding(16.dp), verticalAlignment = Alignment.CenterVertically) {
        Column(Modifier.weight(1f)) {
            Text(line.str("title"), fontWeight = FontWeight.Bold)
            if (line.str("remark").isNotEmpty()) Text(line.str("remark"), fontSize = 13.sp)
            Text(timeLabel(line.long("createdAt")), color = MaterialTheme.colorScheme.onSurfaceVariant, fontSize = 12.sp)
        }
        Column(horizontalAlignment = Alignment.End) {
            Text((if (delta > 0) "+" else "") + delta, fontWeight = FontWeight.Bold,
                color = if (delta >= 0) MaterialTheme.colorScheme.secondary else MaterialTheme.colorScheme.error)
            Text("$unit " + line.long(if (points) "balanceAfter" else "expAfter"), fontSize = 12.sp)
        }
    }
}

private fun rate(value: String) = "%.2f%%".format((value.toDoubleOrNull() ?: 0.0) * 100)

@Composable
private fun PoolCard(pool: JsonObject, rates: JsonObject, balance: Long?, sending: Boolean, confirm: (Purchase) -> Unit) {
    var expanded by remember(pool.long("id")) { mutableStateOf(false) }
    val state = pool.obj("state")
    val title = pool.str("name")
    val prizes = pool.objects("prizes")
    BenefitCard {
        Column(Modifier.padding(16.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
            Text(title, fontSize = 20.sp, fontWeight = FontWeight.Bold)
            Text("累计 ${state.long("totalDraws")} 抽 · 距保底 ${state.int("toPity")} 抽",
                fontSize = 14.sp, color = MaterialTheme.colorScheme.onSurfaceVariant)
            if (state.yes("guaranteed")) Text("下次稀有必得限定", color = MaterialTheme.colorScheme.secondary)
            Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                listOf(1, 10).forEach { n ->
                    val cost = pool.long("cost$n")
                    Button(enabled = !sending && prizes.isNotEmpty() && (balance == null || balance >= cost),
                        onClick = {
                            confirm(Purchase("在「$title」抽取 $n 次，将消耗 $cost 积分。", "gacha/draw",
                                buildJsonObject { put("poolId", pool.long("id")); put("times", n) }))
                        }, modifier = Modifier.weight(1f), contentPadding = PaddingValues(8.dp)) {
                        Text("$n 抽 · $cost 积分", fontSize = 13.sp)
                    }
                }
            }
            TextButton(onClick = { expanded = !expanded }) { Text(if (expanded) "收起奖池" else "查看奖品与概率") }
            if (expanded) {
                val five = rates.obj("fiveStar")
                val four = rates.obj("fourStar")
                Text("五星基础概率 ${rate(five.str("base"))}，${five.int("hard")} 抽保底。四星基础概率 ${rate(four.str("base"))}，${four.int("hard")} 抽保底。五星中限定占 ${rate(rates.str("limitedRate"))}。",
                    fontSize = 13.sp, lineHeight = 20.sp)
                if (prizes.isEmpty()) Text("暂无奖品")
                prizes.forEach { PrizeRow(it, false) }
            }
        }
    }
}

@Composable
internal fun PrizeRow(item: JsonObject, log: Boolean) {
    val label = item.str("label").ifBlank {
        when (item.str("kind")) {
            "points" -> "${item.long("value")} 积分"
            "exp" -> "${item.long("value")} 经验"
            else -> item.str("name")
        }
    }
    Row(Modifier.fillMaxWidth().padding(horizontal = 14.dp, vertical = 12.dp), verticalAlignment = Alignment.CenterVertically) {
        if (item.str("image").isNotBlank()) {
            AsyncImage(Api.absolute(item.str("image")), label, Modifier.size(42.dp).clip(RoundedCornerShape(12.dp)))
            Spacer(Modifier.width(10.dp))
        }
        Column(Modifier.weight(1f)) {
            Text(label, fontWeight = FontWeight.SemiBold)
            if (log) Text("${item.str("poolName")} · ${timeLabel(item.long("createdAt"))}", fontSize = 12.sp)
        }
        Text(item.str("rarityName"), color = MaterialTheme.colorScheme.secondary, fontSize = 13.sp)
    }
}
