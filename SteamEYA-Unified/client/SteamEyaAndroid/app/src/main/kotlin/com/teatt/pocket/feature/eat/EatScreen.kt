package com.teatt.pocket.feature.eat

import com.teatt.pocket.ui.motion.*
import androidx.activity.compose.BackHandler
import androidx.compose.animation.AnimatedVisibility
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.aspectRatio
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.statusBarsPadding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.Add
import androidx.compose.material.icons.filled.ArrowBack
import androidx.compose.material.icons.filled.Refresh
import androidx.compose.material.icons.filled.Restaurant
import androidx.compose.material.icons.filled.Star
import androidx.compose.material.icons.filled.StarHalf
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.layout.onSizeChanged
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import coil3.compose.AsyncImage
import com.kyant.backdrop.Backdrop
import com.kyant.backdrop.backdrops.layerBackdrop
import com.kyant.backdrop.backdrops.rememberLayerBackdrop
import com.kyant.backdrop.drawBackdrop
import com.kyant.backdrop.effects.blur
import com.kyant.backdrop.effects.vibrancy
import com.teatt.pocket.core.Session
import com.teatt.pocket.data.EatWheels
import androidx.compose.material3.AlertDialog
import androidx.compose.runtime.key
import com.teatt.pocket.data.EatApi
import com.teatt.pocket.data.EatDish
import com.teatt.pocket.data.EatStore
import com.teatt.pocket.data.EatTask
import com.teatt.pocket.ui.BrandPink
import com.teatt.pocket.ui.BrandViolet
import com.teatt.pocket.ui.LocalBarInset
import com.teatt.pocket.ui.luminanceIsDark
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import java.text.SimpleDateFormat
import java.util.Date
import java.util.Locale
import kotlin.math.roundToInt

/**
 * 「今天吃点啥」原生版。
 *
 * 顶部标题栏用 Kyant0/AndroidLiquidGlass 的液态玻璃：内容层打 layerBackdrop，
 * 标题栏浮在上面 drawBackdrop（vibrancy + blur），列表用 contentPadding 顶部留白，
 * 滚动时内容会从玻璃下面穿过去，才有真实的折射感。
 */
@Composable
fun EatScreen(
    token: String,
    modifier: Modifier = Modifier,
    active: Boolean = true, isAdmin: Boolean = false
) = key(token) { EatContent(token,modifier,active,isAdmin) }

@Composable
private fun EatContent(token:String, modifier:Modifier, active:Boolean, isAdmin:Boolean) {
    val account = Session.state.value.userId
    var tab by remember { mutableIntStateOf(0) }
    var stores by remember { mutableStateOf<List<EatStore>>(emptyList()) }
    var loading by remember { mutableStateOf(true) }
    var error by remember { mutableStateOf<String?>(null) }
    var detail by remember { mutableStateOf<EatStore?>(null) }
    var refreshTick by remember { mutableIntStateOf(0) }
    var headerHeight by remember { mutableStateOf(120.dp) }
    var toastText by remember { mutableStateOf<String?>(null) }
    var toastSeq by remember { mutableIntStateOf(0) }
    var noticeTask by remember { mutableStateOf<EatTask?>(null) }
    var reviewTask by remember { mutableStateOf<EatTask?>(null) }
    val backdrop = rememberLayerBackdrop()
    val context = LocalContext.current
    val density = LocalDensity.current
    val showToast: (String) -> Unit = { msg ->
        toastSeq += 1
        toastText = msg
    }

    suspend fun loadStores() {
        loading = true
        error = null
        runCatching { stores = EatApi.stores(token) }
            .onFailure { error = it.message ?: "加载失败" }
        loading = false
    }

    // 冷启动 / 登录 / 点右上角刷新，都走这里
    LaunchedEffect(token, refreshTick) { loadStores() }

    // 启动时看一眼当前任务：同一个任务只提示一次，自己动手选/抽的任务不算未读
    LaunchedEffect(token) {
        val dto = runCatching { EatApi.task(token) }.getOrNull() ?: return@LaunchedEffect
        val task = dto.task ?: return@LaunchedEffect
        if (!EatTaskSeen.isSeen(context, account, task.id)) noticeTask = task
    }

    LaunchedEffect(toastSeq) {
        if (toastSeq > 0) {
            delay(1900)
            toastText = null
        }
    }

    BackHandler(enabled = active && (detail != null || tab != 0)) {
        if (detail != null) detail = null else tab = 0
    }

    Box(modifier.fillMaxSize()) {
        // 内容层：打上 layerBackdrop，供顶部玻璃采样
        Box(Modifier.fillMaxSize().layerBackdrop(backdrop).arrive(detail?.id to tab)) {
            val store = stores.firstOrNull { it.id == detail?.id } ?: detail
            when {
                store != null -> StoreDetailPage(
                    token = token,
                    store = store, stores = stores, account = account, isAdmin = isAdmin,
                    onChanged = { refreshTick++ },
                    topInset = headerHeight,
                    onBack = { detail = null },
                    onToast = showToast
                )

                tab == 0 -> StoreListPage(
                    token = token,
                    stores = stores,
                    loading = loading,
                    error = error,
                    topInset = headerHeight,
                    onOpen = { detail = it },
                    onReload = { refreshTick++ }
                )

                tab == 1 -> WheelPage(
                    active = active,
                    token = token,
                    topInset = headerHeight,
                    refreshTick = refreshTick,
                    onToast = showToast
                )

                tab == 2 -> FeedPage(token = token, isAdmin=isAdmin, topInset = headerHeight, refreshTick = refreshTick)

                else -> MinePage(
                    isAdmin = isAdmin,
                    token = token,
                    stores = stores,
                    topInset = headerHeight,
                    refreshTick = refreshTick,
                    onNeedReload = { refreshTick++ }
                )
            }
        }

        EatGlassHeader(
            backdrop = backdrop,
            tab = tab,
            onSelect = { tab = it; detail = null },
            onRefresh = { refreshTick++ },
            modifier = Modifier
                .align(Alignment.TopCenter)
                .onSizeChanged { headerHeight = with(density) { it.height.toDp() } }
        )

        // 轻量 toast：和网页端一样，1.9 秒后自动消失
        val duration = LocalMotion.current.ms(170)
        AnimatedVisibility(
            visible = toastText != null,
            enter = fadeIn(androidx.compose.animation.core.tween(duration)),
            exit = fadeOut(androidx.compose.animation.core.tween(duration)),
            modifier = Modifier
                .align(Alignment.BottomCenter)
                .padding(bottom = LocalBarInset.current + 24.dp, start = 32.dp, end = 32.dp)
        ) {
            Text(
                toastText.orEmpty(),
                color = Color.White,
                fontSize = 13.sp,
                textAlign = TextAlign.Center,
                modifier = Modifier
                    .clip(RoundedCornerShape(12.dp))
                    .background(Color.Black.copy(alpha = .82f))
                    .padding(horizontal = 16.dp, vertical = 10.dp)
            )
        }
    }

    // 启动时的任务提醒：同一个任务只弹一次
    if(active) noticeTask?.let { task ->
        TaskNoticeDialog(
            task = task,
            onReview = {
                EatTaskSeen.markSeen(context, account, task.id)
                noticeTask = null
                reviewTask = task
            },
            onDismiss = {
                EatTaskSeen.markSeen(context, account, task.id)
                noticeTask = null
            }
        )
    }

    reviewTask?.let { task ->
        ReviewEditor(
            token = token,
            parent = null,
            presetTask = task,
            onDismiss = { reviewTask = null },
            onDone = {
                reviewTask = null
                refreshTick += 1
            }
        )
    }
}

/** 顶部液态玻璃栏：标题 + 四段胶囊。 */
@Composable
private fun EatGlassHeader(
    backdrop: Backdrop,
    tab: Int,
    onSelect: (Int) -> Unit,
    onRefresh: () -> Unit,
    modifier: Modifier = Modifier
) {
    val dark = MaterialTheme.colorScheme.background.luminanceIsDark()
    val tint = if (dark) Color.Black.copy(alpha = 0.45f) else Color.White.copy(alpha = 0.60f)

    Column(
        modifier
            .fillMaxWidth()
            .drawBackdrop(
                backdrop = backdrop,
                shape = { RoundedCornerShape(bottomStart = 26.dp, bottomEnd = 26.dp) },
                effects = {
                    vibrancy()
                    blur(20.dp.toPx())
                },
                onDrawSurface = { drawRect(tint) }
            )
            .statusBarsPadding()
            .padding(start = 20.dp, end = 12.dp, top = 12.dp, bottom = 12.dp)
    ) {
        Row(verticalAlignment = Alignment.CenterVertically) {
            Column(Modifier.weight(1f)) {
                Text("今天吃点啥", fontSize = 22.sp, fontWeight = FontWeight.Bold)
                Text(
                    "按时吃饭，快乐干饭",
                    fontSize = 11.sp,
                    color = MaterialTheme.colorScheme.onSurfaceVariant
                )
            }
            IconButton(onClick = onRefresh) {
                Icon(
                    Icons.Filled.Refresh,
                    contentDescription = "刷新",
                    tint = BrandPink,
                    modifier = Modifier.size(20.dp)
                )
            }
        }

        Spacer(Modifier.height(10.dp))

        Row(
            Modifier
                .fillMaxWidth()
                .clip(RoundedCornerShape(14.dp))
                .background(if (dark) Color.White.copy(alpha = .08f) else Color.White.copy(alpha = .50f))
                .padding(4.dp),
            horizontalArrangement = Arrangement.spacedBy(4.dp)
        ) {
            listOf("首页", "转盘", "评价", "我的").forEachIndexed { index, label ->
                val selected = tab == index
                Box(
                    Modifier
                        .weight(1f)
                        .clip(RoundedCornerShape(11.dp))
                        .background(if (selected) BrandPink else Color.Transparent)
                        .clickable { onSelect(index) }
                        .padding(vertical = 8.dp),
                    contentAlignment = Alignment.Center
                ) {
                    Text(
                        label,
                        fontSize = 13.sp,
                        fontWeight = if (selected) FontWeight.SemiBold else FontWeight.Normal,
                        color = if (selected) MaterialTheme.colorScheme.onPrimary else MaterialTheme.colorScheme.onSurfaceVariant
                    )
                }
            }
        }
    }
}

// ---------------------------------------------------------------- 首页：店铺列表

@Composable
private fun StoreListPage(
    token: String,
    stores: List<EatStore>,
    loading: Boolean,
    error: String?,
    topInset: Dp,
    onOpen: (EatStore) -> Unit,
    onReload: () -> Unit
) {
    var showAdd by remember { mutableStateOf(false) }
    val bottomInset = LocalBarInset.current + 20.dp

    Box(Modifier.fillMaxSize()) {
        when {
            loading && stores.isEmpty() -> CenterLoading()
            error != null && stores.isEmpty() -> CenterTip(error, onReload)
            stores.isEmpty() -> Box(Modifier.fillMaxSize(),contentAlignment=Alignment.Center){ OutlinedAddButton("还没有店铺，添加第一家") { showAdd=true } }
            else -> LazyColumn(
                Modifier.fillMaxSize(),
                contentPadding = PaddingValues(
                    start = 20.dp,
                    end = 20.dp,
                    top = topInset + 6.dp,
                    bottom = bottomInset
                ),
                verticalArrangement = Arrangement.spacedBy(12.dp)
            ) {
                items(stores, key = { it.id }) { store ->
                    StoreCard(store) { onOpen(store) }
                }
                item {
                    OutlinedAddButton("找不到店铺？点我上传") { showAdd = true }
                }
            }
        }
    }

    if (showAdd) {
        AddStoreDialog(
            token = token,
            onDismiss = { showAdd = false },
            onDone = { showAdd = false; onReload() }
        )
    }
}

@Composable
private fun StoreCard(store: EatStore, onClick: () -> Unit) {
    Surface(
        shape = RoundedCornerShape(20.dp),
        color = MaterialTheme.colorScheme.surface,
        modifier = Modifier.fillMaxWidth().pressMotion().clickable(onClick = onClick)
    ) {
        Row(Modifier.padding(12.dp)) {
            EatCover(
                url = store.image,
                modifier = Modifier.size(92.dp).clip(RoundedCornerShape(14.dp))
            )
            Spacer(Modifier.width(12.dp))
            Column(Modifier.weight(1f)) {
                Text(
                    store.name,
                    fontSize = 16.sp,
                    fontWeight = FontWeight.SemiBold,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis
                )
                Spacer(Modifier.height(4.dp))
                StarRow(store.rating)
                if (store.location.isNotBlank()) {
                    Spacer(Modifier.height(3.dp))
                    Text(
                        "📍 ${store.location}",
                        fontSize = 11.sp,
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis
                    )
                }
                // 畅销榜：服务端 recommend 已按被评价次数（销量）降序，取前 2 并带上价格
                if (store.recommend.isNotEmpty()) {
                    Spacer(Modifier.height(5.dp))
                    Text(
                        "🔥 " + store.recommend.take(2)
                            .joinToString(" · ") { "${it.name} ${priceText(it.price)}" },
                        fontSize = 11.sp,
                        color = BrandPink,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis
                    )
                }
            }
        }
    }
}

// ---------------------------------------------------------------- 店铺详情

@Composable
private fun StoreDetailPage(
    token: String,
    store: EatStore, stores: List<EatStore>, account:Int, isAdmin:Boolean, onChanged:()->Unit,
    topInset: Dp,
    onBack: () -> Unit,
    onToast: (String) -> Unit
) {
    var dishes by remember { mutableStateOf<List<EatDish>>(emptyList()) }
    var loading by remember { mutableStateOf(true) }
    var picked by remember { mutableStateOf<EatDish?>(null) }
    var pending by remember { mutableStateOf(false) }
    var choosing by remember { mutableStateOf(false) }
    var confirmTask by remember { mutableStateOf<EatTask?>(null) }
    var editStore by remember { mutableStateOf(false) }
    var editDish by remember { mutableStateOf<EatDish?>(null) }
    var deleteStore by remember { mutableStateOf(false) }
    var deleteDish by remember { mutableStateOf<EatDish?>(null) }
    var detailTick by remember { mutableIntStateOf(0) }
    var loadError by remember { mutableStateOf("") }
    var cover by remember(store.id,store.image) { mutableStateOf(store.image) }
    var aiOpen by remember { mutableStateOf(false) }
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    val bottomInset = LocalBarInset.current + 20.dp

    LaunchedEffect(token,store.id,detailTick) {
        loading = true; loadError=""
        runCatching { dishes = EatApi.storeDetail(token, store.id).dishes }.onFailure { loadError=it.message?:"读取菜品失败" }
        loading = false
    }

    Box(Modifier.fillMaxSize()) {
        LazyColumn(
            Modifier.fillMaxSize(),
            contentPadding = PaddingValues(
                start = 20.dp,
                end = 20.dp,
                top = topInset + 4.dp,
                bottom = bottomInset
            )
        ) {
            item {
                Row(
                    Modifier.fillMaxWidth().padding(bottom = 4.dp),
                    verticalAlignment = Alignment.CenterVertically
                ) {
                    IconButton(onClick = onBack) {
                        Icon(Icons.Filled.ArrowBack, contentDescription = "返回")
                    }
                    Text("返回店铺列表", fontSize = 13.sp, color = MaterialTheme.colorScheme.onSurfaceVariant)
                }
            }
            item {
                EatCover(
                    url = cover,
                    modifier = Modifier.fillMaxWidth().aspectRatio(16f / 9f).clip(RoundedCornerShape(18.dp))
                )
            }
            item {
                Column(Modifier.padding(top = 12.dp)) {
                    Text(store.name, fontSize = 20.sp, fontWeight = FontWeight.Bold)
                    Spacer(Modifier.height(5.dp))
                    StarRow(store.rating)
                    if (store.location.isNotBlank()) {
                        Spacer(Modifier.height(4.dp))
                        Text(
                            "📍 ${store.location}",
                            fontSize = 12.sp,
                            color = MaterialTheme.colorScheme.onSurfaceVariant
                        )
                    }
                    if(account==store.ownerId || isAdmin) Row {
                        TextButton(onClick={editStore=true}){Text("编辑店铺")}
                        TextButton(onClick={deleteStore=true}){Text("删除店铺",color=MaterialTheme.colorScheme.error)}
                    }
                    if(account==store.ownerId || isAdmin) TextButton(onClick = { aiOpen = true }, contentPadding = PaddingValues(0.dp)) {
                        Text("🎨 AI 重绘配图", fontSize = 12.sp, color = BrandPink)
                    }
                }
            }
            item {
                PrimaryButton(
                    text = if (pending) "正在挑…" else "🍽️ 就吃这家了！",
                    enabled = !pending,
                    modifier = Modifier.padding(top = 14.dp)
                ) {
                    pending = true
                    scope.launch {
                        runCatching { EatWheels.candidate(token, storeId=store.id) }
                            .onSuccess { confirmTask = it }
                            .onFailure { onToast(it.message ?: "挑选失败") }
                        pending = false
                    }
                }
            }
            item {
                Text(
                    "招牌菜品",
                    fontSize = 12.sp,
                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                    modifier = Modifier.padding(top = 18.dp, bottom = 8.dp)
                )
            }
            if (loading) {
                item {
                    Box(Modifier.fillMaxWidth().padding(24.dp), contentAlignment = Alignment.Center) {
                        CircularProgressIndicator(color = BrandPink, strokeWidth = 2.dp)
                    }
                }
            } else if(loadError.isNotEmpty()){
                item { TextButton(onClick={detailTick++}){Text("$loadError · 重试")} }
            } else if (dishes.isEmpty()) {
                item { Text("还没有菜品", fontSize = 13.sp, color = MaterialTheme.colorScheme.onSurfaceVariant) }
            } else {
                items(dishes.chunked(2)) { row ->
                    Row(horizontalArrangement = Arrangement.spacedBy(12.dp), modifier = Modifier.padding(bottom = 12.dp)) {
                        row.forEach { dish ->
                            DishCard(dish, Modifier.weight(1f)) { picked = dish }
                        }
                        if (row.size == 1) Spacer(Modifier.weight(1f))
                    }
                }
            }
        }
    }

    confirmTask?.let { task ->
        CandidateDialog(token,account,task,{confirmTask=null},{confirmTask=null;onToast("已确认用餐任务")})
    }

    if(editStore) AddStoreDialog(token,onDismiss={editStore=false},onDone={editStore=false;detailTick++;onChanged()},editing=store)
    editDish?.let { d -> AddDishDialog(token,stores,onDismiss={editDish=null},onDone={editDish=null;detailTick++;onChanged()},editing=d) }
    if(deleteStore || deleteDish!=null) {
        var wait by remember { mutableStateOf(false) }; var failure by remember { mutableStateOf("") }
        val target=deleteDish
        AlertDialog(onDismissRequest={if(!wait){deleteStore=false;deleteDish=null}},title={Text("删除「${target?.name?:store.name}」？")},text={
            Text((if(target==null)"这会一并删除店内所有菜品和相关评价，无法撤销。" else "这会一并删除该菜品的相关评价，无法撤销。") + if(failure.isBlank()) "" else "\n$failure")
        },confirmButton={TextButton(enabled=!wait,onClick={
            if(!wait){wait=true;scope.launch{
                try{
                    if(target!=null) EatApi.deleteDish(token,target.id) else EatApi.deleteStore(token,store.id)
                    deleteStore=false;deleteDish=null;detailTick++;onChanged();if(target==null) onBack()
                }catch(e:kotlinx.coroutines.CancellationException){throw e}catch(e:Exception){failure=e.message?:"删除失败"}finally{wait=false}
            }}
        }){Text("确认删除")}},dismissButton={TextButton(enabled=!wait,onClick={deleteStore=false;deleteDish=null}){Text("取消")}})
    }

    picked?.let { dish ->
        DishDetailDialog(
            dish = dish,
            token = token,
            busy = choosing, canManage=account==dish.ownerId || isAdmin,
            onEdit={picked=null;editDish=dish},onDelete={picked=null;deleteDish=dish},
            onDismiss = { picked = null },
            onImageUpdated = { url ->
                picked = dish.copy(image = url)
                scope.launch { runCatching { dishes = EatApi.storeDetail(token, store.id).dishes } }
            },
            onChoose = {
                if (!choosing) {
                    choosing = true
                    scope.launch {
                        runCatching { EatWheels.candidate(token,dishId=dish.id) }
                            .onSuccess { candidate -> picked=null;confirmTask=candidate }
                            .onFailure { onToast(it.message ?: "操作失败") }
                        choosing = false
                    }
                }
            }
        )
    }

    if (aiOpen) {
        AiRegenDialog(
            token = token,
            kind = "store",
            id = store.id,
            title = store.name,
            currentImage = cover,
            onDismiss = { aiOpen = false },
            onUpdated = { url ->
                cover = url
                scope.launch { runCatching { dishes = EatApi.storeDetail(token, store.id).dishes } }
            }
        )
    }
}

@Composable
private fun DishCard(dish: EatDish, modifier: Modifier = Modifier, onClick: () -> Unit) {
    Surface(
        modifier = modifier.pressMotion().clickable(onClick = onClick),
        shape = RoundedCornerShape(16.dp),
        color = MaterialTheme.colorScheme.surface
    ) {
        Column {
            EatCover(
                url = dish.image,
                modifier = Modifier.fillMaxWidth().aspectRatio(1f).clip(RoundedCornerShape(16.dp))
            )
            Column(Modifier.padding(10.dp)) {
                Text(dish.name, fontSize = 14.sp, fontWeight = FontWeight.SemiBold, maxLines = 1, overflow = TextOverflow.Ellipsis)
                Spacer(Modifier.height(3.dp))
                Row(verticalAlignment = Alignment.CenterVertically) {
                    Text(priceText(dish.price), fontSize = 12.sp, color = BrandPink, fontWeight = FontWeight.SemiBold)
                    if (dish.eatCount > 0) {
                        Spacer(Modifier.width(6.dp))
                        Text("吃过 ${dish.eatCount}", fontSize = 10.sp, color = MaterialTheme.colorScheme.onSurfaceVariant)
                    }
                }
            }
        }
    }
}

// ---------------------------------------------------------------- 通用小组件

@Composable
fun EatCover(url: String?, modifier: Modifier = Modifier, fallback: String = "🍽️", cacheTick: Int = 0) {
    val real = EatApi.imageUrl(url)?.let { if (cacheTick > 0) "$it?t=$cacheTick" else it }
    Box(modifier.background(Brush.linearGradient(listOf(BrandPink.copy(alpha = .22f), BrandViolet.copy(alpha = .18f))))) {
        if (!real.isNullOrBlank()) {
            AsyncImage(
                model = real,
                contentDescription = null,
                contentScale = ContentScale.Crop,
                modifier = Modifier.fillMaxSize()
            )
        } else {
            Box(Modifier.fillMaxSize(), contentAlignment = Alignment.Center) {
                Text(fallback, fontSize = 26.sp)
            }
        }
    }
}

@Composable
fun StarRow(rating: Double?, modifier: Modifier = Modifier) {
    if (rating == null) {
        Text("暂无评分", fontSize = 11.sp, color = MaterialTheme.colorScheme.onSurfaceVariant, modifier = modifier)
        return
    }
    // 按分数画星，就近取 0.5：4.0 → 4 颗，4.5 → 4.5 颗，4.8 → 5 颗
    val half = (rating * 2).roundToInt() / 2.0
    val full = half.toInt()
    Row(modifier, verticalAlignment = Alignment.CenterVertically) {
        repeat(full) {
            Icon(Icons.Filled.Star, null, Modifier.size(13.dp), tint = StarColor)
        }
        if (half - full >= 0.5) {
            Icon(Icons.Filled.StarHalf, null, Modifier.size(13.dp), tint = StarColor)
        }
        Spacer(Modifier.width(4.dp))
        Text(
            "(${String.format(Locale.US, "%.1f", rating)})",
            fontSize = 12.sp,
            fontWeight = FontWeight.SemiBold,
            color = StarColor
        )
    }
}

private val StarColor = Color(0xFFF59E0B)

@Composable
fun PrimaryButton(
    text: String,
    modifier: Modifier = Modifier,
    enabled: Boolean = true,
    onClick: () -> Unit
) {
    Box(
        modifier
            .fillMaxWidth()
            .height(48.dp)
            .clip(RoundedCornerShape(15.dp))
            .pressMotion().background(if (enabled) BrandPink else BrandPink.copy(alpha = .5f))
            .clickable(enabled = enabled, onClick = onClick),
        contentAlignment = Alignment.Center
    ) {
        Text(text, color = MaterialTheme.colorScheme.onPrimary, fontSize = 15.sp, fontWeight = FontWeight.SemiBold)
    }
}

@Composable
fun OutlinedAddButton(text: String, onClick: () -> Unit) {
    Row(
        Modifier
            .fillMaxWidth()
            .clip(RoundedCornerShape(16.dp))
            .background(MaterialTheme.colorScheme.surfaceVariant.copy(alpha = .45f))
            .clickable(onClick = onClick)
            .padding(vertical = 14.dp),
        horizontalArrangement = Arrangement.Center,
        verticalAlignment = Alignment.CenterVertically
    ) {
        Icon(Icons.Filled.Add, null, Modifier.size(16.dp), tint = BrandPink)
        Spacer(Modifier.width(6.dp))
        Text(text, fontSize = 13.sp, color = BrandPink, fontWeight = FontWeight.Medium)
    }
}

@Composable
fun CenterLoading() {
    Box(Modifier.fillMaxSize(), contentAlignment = Alignment.Center) {
        CircularProgressIndicator(color = BrandPink, strokeWidth = 2.dp)
    }
}

@Composable
fun CenterTip(text: String, onRetry: (() -> Unit)? = null) {
    Box(Modifier.fillMaxSize(), contentAlignment = Alignment.Center) {
        Column(horizontalAlignment = Alignment.CenterHorizontally) {
            Icon(
                Icons.Filled.Restaurant,
                null,
                Modifier.size(34.dp),
                tint = MaterialTheme.colorScheme.onSurfaceVariant
            )
            Spacer(Modifier.height(10.dp))
            Text(text, fontSize = 13.sp, color = MaterialTheme.colorScheme.onSurfaceVariant)
            if (onRetry != null) {
                Spacer(Modifier.height(6.dp))
                TextButton(onClick = onRetry) { Text("重试") }
            }
        }
    }
}

fun priceText(price: Double): String =
    if (price <= 0) "价格待定" else "¥" + String.format(Locale.US, "%.0f", price)

fun eatTimeText(ts: Long): String {
    if (ts <= 0) return ""
    val diff = System.currentTimeMillis() - ts
    return when {
        diff < 60_000 -> "刚刚"
        diff < 3_600_000 -> "${diff / 60_000} 分钟前"
        diff < 86_400_000 -> "${diff / 3_600_000} 小时前"
        diff < 172_800_000 -> "昨天"
        diff < 604_800_000 -> "${diff / 86_400_000} 天前"
        else -> SimpleDateFormat("MM-dd", Locale.getDefault()).format(Date(ts))
    }
}

@Composable
fun Avatar(url: String?, name: String, size: Int = 34) {
    val real = EatApi.imageUrl(url)
    Box(
        Modifier
            .size(size.dp)
            .clip(CircleShape)
            .background(BrandPink.copy(alpha = .16f)),
        contentAlignment = Alignment.Center
    ) {
        if (!real.isNullOrBlank()) {
            AsyncImage(model = real, contentDescription = null, contentScale = ContentScale.Crop, modifier = Modifier.fillMaxSize())
        } else {
            Text(
                name.take(1).ifBlank { "🍜" },
                fontSize = (size * 0.42f).sp,
                color = BrandPink,
                fontWeight = FontWeight.Bold
            )
        }
    }
}
