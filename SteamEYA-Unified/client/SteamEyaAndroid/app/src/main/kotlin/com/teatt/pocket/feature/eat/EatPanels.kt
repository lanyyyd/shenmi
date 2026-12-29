package com.teatt.pocket.feature.eat

import com.teatt.pocket.ui.motion.*
import android.content.Intent
import android.graphics.Bitmap
import android.graphics.BitmapFactory
import android.graphics.Paint
import android.graphics.Rect
import android.os.Environment
import android.widget.Toast
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.PickVisualMediaRequest
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.animation.core.Animatable
import androidx.compose.animation.core.CubicBezierEasing
import androidx.compose.animation.core.tween
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.background
import androidx.compose.foundation.horizontalScroll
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
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.Add
import androidx.compose.material.icons.filled.Close
import androidx.compose.material.icons.filled.DeleteOutline
import androidx.compose.material.icons.filled.Edit
import androidx.compose.material.icons.filled.Favorite
import androidx.compose.material.icons.filled.FavoriteBorder
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateListOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.Path
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.graphics.drawscope.rotate
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.drawText
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.rememberTextMeasurer
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.compose.ui.window.Dialog
import androidx.compose.ui.window.DialogProperties
import androidx.core.content.FileProvider
import coil3.compose.AsyncImage
import com.teatt.pocket.core.Api
import com.teatt.pocket.core.Session
import com.teatt.pocket.data.EatApi
import com.teatt.pocket.data.EatDish
import com.teatt.pocket.data.EatImageRef
import com.teatt.pocket.data.EatReview
import com.teatt.pocket.data.EatStore
import com.teatt.pocket.data.EatSummary
import com.teatt.pocket.data.EatTask
import com.teatt.pocket.data.EatTaskState
import com.teatt.pocket.data.EatUser
import com.teatt.pocket.ui.BrandPink
import com.teatt.pocket.ui.LocalBarInset
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import okhttp3.Request
import java.io.File
import java.io.FileOutputStream
import java.util.Locale

// ---------------------------------------------------------------- 评价流

@Composable
fun FeedPage(token: String, topInset: Dp, refreshTick: Int, isAdmin:Boolean=false) {
    var reviews by remember { mutableStateOf<List<EatReview>>(emptyList()) }
    var loading by remember { mutableStateOf(true) }
    var hasMore by remember { mutableStateOf(false) }
    var offset by remember { mutableStateOf(0) }
    var showEditor by remember { mutableStateOf(false) }
    var sameTarget by remember { mutableStateOf<EatReview?>(null) }
    var editing by remember { mutableStateOf<EatReview?>(null) }
    var deleting by remember { mutableStateOf<EatReview?>(null) }
    var viewer by remember { mutableStateOf<String?>(null) }
    var message by remember { mutableStateOf<String?>(null) }
    val scope = rememberCoroutineScope()
    val bottomInset = LocalBarInset.current + 20.dp
    val myId = Session.state.value.userId

    var generation by remember { mutableStateOf(0) }
    suspend fun load(reset: Boolean) {
        if(!reset && loading) return
        if(reset) generation++
        val gen=generation
        loading=true
        val start=if(reset) 0 else offset
        try {
            val dto=EatApi.reviews(token,limit=20,offset=start)
            if(gen!=generation)return
            reviews=(if(reset) dto.reviews else reviews+dto.reviews).distinctBy{it.id}
            offset=start+dto.reviews.size
            hasMore=dto.hasMore && dto.reviews.isNotEmpty()
        } catch(e:CancellationException){throw e}
        catch(e:Exception){if(gen==generation)message=e.message?:"加载失败"}
        finally{if(gen==generation)loading=false}
    }

    LaunchedEffect(token, refreshTick) { load(true) }

    Box(Modifier.fillMaxSize()) {
        when {
            loading && reviews.isEmpty() -> CenterLoading()
            reviews.isEmpty() -> CenterTip("还没有人发评价，来当第一个吧") { showEditor = true }
            else -> LazyColumn(
                Modifier.fillMaxSize(),
                contentPadding = PaddingValues(start = 20.dp, end = 20.dp, top = topInset + 6.dp, bottom = bottomInset),
                verticalArrangement = Arrangement.spacedBy(12.dp)
            ) {
                item {
                    Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
                        Text("大家的评价", fontSize = 12.sp, color = MaterialTheme.colorScheme.onSurfaceVariant)
                        Spacer(Modifier.weight(1f))
                        TextButton(onClick = { showEditor = true }) { Text("✍️ 发评价", fontSize = 13.sp) }
                    }
                }
                items(reviews, key = { it.id }) { review ->
                    ReviewCard(
                        review = review,
                        canEdit = myId != 0 && review.user.id == myId,
                        canDelete = isAdmin || myId != 0 && review.user.id == myId,
                        onLike = {
                            scope.launch {
                                runCatching { EatApi.like(token, review.id) }
                                    .onSuccess { liked ->
                                        reviews = reviews.map {
                                            if (it.id == review.id) {
                                                it.copy(liked = liked, likeCount = (it.likeCount + if (liked) 1 else -1).coerceAtLeast(0))
                                            } else it
                                        }
                                    }
                                    .onFailure { message = it.message }
                            }
                        },
                        onSame = { sameTarget = review },
                        onEdit = { editing = review },
                        onDelete = { deleting = review },
                        onImage = { viewer = it }
                    )
                }
                if (hasMore) {
                    item {
                        TextButton(enabled=!loading,onClick = { scope.launch { load(false) } }, modifier = Modifier.fillMaxWidth()) {
                            Text("加载更多", fontSize = 13.sp)
                        }
                    }
                }
            }
        }
    }

    if (showEditor) {
        ReviewEditor(
            token = token,
            parent = null,
            onDismiss = { showEditor = false },
            onDone = { showEditor = false; scope.launch { load(true) } }
        )
    }

    sameTarget?.let { parent ->
        ReviewEditor(
            token = token,
            parent = parent,
            onDismiss = { sameTarget = null },
            onDone = { sameTarget = null; scope.launch { load(true) } }
        )
    }

    editing?.let { review ->
        ReviewEditor(
            token = token,
            parent = null,
            editing = review,
            onDismiss = { editing = null },
            onDone = { editing = null; scope.launch { load(true) } }
        )
    }

    deleting?.let { review ->
        AlertDialog(
            onDismissRequest = { deleting = null },
            title = { Text("删除评价") },
            text = {
                Column {
                    Text(
                        if (review.sames.isNotEmpty())
                            "这条评价下有 ${review.sames.size} 条同评：删除后第一条同评会自动升为主评，其余同评跟随过来。"
                        else
                            "删除后，这条消费记录会从店铺评分、我的评价、月度/年度总结和图片墙中一并去掉。",
                        fontSize = 12.sp,
                        color = MaterialTheme.colorScheme.onSurfaceVariant
                    )
                    Spacer(Modifier.height(10.dp))
                    Text(
                        "${review.dishName.ifBlank { "评价" }}：${review.comment.ifBlank { "（没有写评语）" }}",
                        fontSize = 13.sp
                    )
                }
            },
            confirmButton = {
                TextButton(onClick = {
                    deleting = null
                    scope.launch {
                        runCatching { EatApi.deleteReview(token, review.id) }
                            .onSuccess { message = "评价已删除"; load(true) }
                            .onFailure { message = it.message ?: "删除失败" }
                    }
                }) { Text("确认删除", color = MaterialTheme.colorScheme.error) }
            },
            dismissButton = { TextButton(onClick = { deleting = null }) { Text("取消") } }
        )
    }

    viewer?.let { url -> FullImageDialog(url) { viewer = null } }

    message?.let {
        AlertDialog(
            onDismissRequest = { message = null },
            title = { Text("提示") },
            text = { Text(it) },
            confirmButton = { TextButton(onClick = { message = null }) { Text("好") } }
        )
    }
}

@Composable
private fun ReviewCard(
    review: EatReview,
    canEdit: Boolean,
    canDelete: Boolean,
    onLike: () -> Unit,
    onSame: () -> Unit,
    onEdit: () -> Unit,
    onDelete: () -> Unit,
    onImage: (String) -> Unit
) {
    Surface(shape = RoundedCornerShape(20.dp), color = MaterialTheme.colorScheme.surface, modifier = Modifier.fillMaxWidth()) {
        Column(Modifier.padding(14.dp)) {
            Row(verticalAlignment = Alignment.CenterVertically) {
                Avatar(review.user.avatar, review.user.displayName)
                Spacer(Modifier.width(10.dp))
                Column(Modifier.weight(1f)) {
                    Text(review.user.displayName.ifBlank { "匿名" }, fontSize = 14.sp, fontWeight = FontWeight.SemiBold)
                    Text(eatTimeText(review.createdAt), fontSize = 10.sp, color = MaterialTheme.colorScheme.onSurfaceVariant)
                }
                val rating = review.rating
                if (rating != null) {
                    Text("★".repeat(rating), fontSize = 12.sp, color = Color(0xFFF59E0B))
                }
            }

            Spacer(Modifier.height(9.dp))

            Text(
                buildString {
                    append(review.storeName.ifBlank { "某家店" })
                    if (review.dishName.isNotBlank()) append(" · ").append(review.dishName)
                    if (review.price > 0) append("  ").append(priceText(review.price))
                },
                fontSize = 12.sp,
                color = BrandPink,
                fontWeight = FontWeight.Medium,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis
            )

            if (review.comment.isNotBlank()) {
                Spacer(Modifier.height(6.dp))
                Text(review.comment, fontSize = 14.sp, lineHeight = 20.sp)
            }

            if (review.images.isNotEmpty()) {
                Spacer(Modifier.height(10.dp))
                ImageGrid(review.images, onImage)
            }

            if (review.guests.isNotEmpty()) {
                Spacer(Modifier.height(8.dp))
                Text(
                    "🍽️ 一起吃：" + review.guests.joinToString("、") { it.displayName },
                    fontSize = 11.sp,
                    color = MaterialTheme.colorScheme.onSurfaceVariant
                )
            }

            Spacer(Modifier.height(6.dp))

            Row(verticalAlignment = Alignment.CenterVertically) {
                Row(
                    Modifier.clip(RoundedCornerShape(10.dp)).clickable(onClick = onLike).padding(6.dp),
                    verticalAlignment = Alignment.CenterVertically
                ) {
                    Icon(
                        if (review.liked) Icons.Filled.Favorite else Icons.Filled.FavoriteBorder,
                        contentDescription = "点赞",
                        tint = if (review.liked) BrandPink else MaterialTheme.colorScheme.onSurfaceVariant,
                        modifier = Modifier.size(15.dp)
                    )
                    Spacer(Modifier.width(4.dp))
                    Text(
                        if (review.likeCount > 0) review.likeCount.toString() else "赞",
                        fontSize = 12.sp,
                        color = if (review.liked) BrandPink else MaterialTheme.colorScheme.onSurfaceVariant
                    )
                }

                Spacer(Modifier.width(6.dp))

                Row(
                    Modifier.clip(RoundedCornerShape(10.dp)).clickable(onClick = onSame).padding(6.dp),
                    verticalAlignment = Alignment.CenterVertically
                ) {
                    Text("💬 同评", fontSize = 12.sp, color = BrandPink)
                    if (review.sameCount > 0) {
                        Spacer(Modifier.width(4.dp))
                        Text(review.sameCount.toString(), fontSize = 12.sp, color = BrandPink)
                    }
                }

                Spacer(Modifier.weight(1f))

                if (canEdit) {
                    IconButton(onClick = onEdit, modifier = Modifier.size(30.dp)) {
                        Icon(
                            Icons.Filled.Edit,
                            contentDescription = "编辑评价",
                            tint = MaterialTheme.colorScheme.onSurfaceVariant,
                            modifier = Modifier.size(16.dp)
                        )
                    }
                }
                if (canDelete) {
                    IconButton(onClick = onDelete, modifier = Modifier.size(30.dp)) {
                        Icon(
                            Icons.Filled.DeleteOutline,
                            contentDescription = "删除评价",
                            tint = MaterialTheme.colorScheme.onSurfaceVariant,
                            modifier = Modifier.size(17.dp)
                        )
                    }
                }
            }

            if (review.sames.isNotEmpty()) {
                Spacer(Modifier.height(6.dp))
                Column(
                    Modifier
                        .fillMaxWidth()
                        .clip(RoundedCornerShape(12.dp))
                        .background(MaterialTheme.colorScheme.surfaceVariant.copy(alpha = .35f))
                        .padding(10.dp)
                ) {
                    review.sames.take(3).forEach { same ->
                        Row(verticalAlignment = Alignment.CenterVertically) {
                            Text("${same.user.displayName.ifBlank { "匿名" }}：", fontSize = 12.sp, fontWeight = FontWeight.Medium)
                            Text(
                                same.comment.ifBlank { "也吃了这道" },
                                fontSize = 12.sp,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                                color = MaterialTheme.colorScheme.onSurfaceVariant
                            )
                        }
                    }
                    if (review.sameCount > 3) {
                        Text("还有 ${review.sameCount - 3} 条跟评", fontSize = 11.sp, color = MaterialTheme.colorScheme.onSurfaceVariant)
                    }
                }
            }
        }
    }
}

@Composable
private fun ImageGrid(images: List<String>, onImage: (String) -> Unit) {
    val rows = images.chunked(3)
    Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
        rows.forEach { row ->
            Row(horizontalArrangement = Arrangement.spacedBy(4.dp)) {
                row.forEach { url ->
                    val real = EatApi.imageUrl(url)
                    Box(
                        Modifier
                            .weight(1f)
                            .aspectRatio(1f)
                            .clip(RoundedCornerShape(10.dp))
                            .background(MaterialTheme.colorScheme.surfaceVariant)
                            .clickable { real?.let(onImage) }
                    ) {
                        if (!real.isNullOrBlank()) {
                            AsyncImage(model = real, contentDescription = null, contentScale = ContentScale.Crop, modifier = Modifier.fillMaxSize())
                        }
                    }
                }
                repeat(3 - row.size) { Spacer(Modifier.weight(1f)) }
            }
        }
    }
}

@Composable
private fun FullImageDialog(url: String, onDismiss: () -> Unit) {
    Dialog(
        onDismissRequest = onDismiss,
        properties = DialogProperties(usePlatformDefaultWidth = false, decorFitsSystemWindows = false)
    ) {
        Box(
            Modifier
                .fillMaxSize()
                .background(Color.Black.copy(alpha = .94f))
                .clickable(onClick = onDismiss),
            contentAlignment = Alignment.Center
        ) {
            AsyncImage(
                model = url,
                contentDescription = null,
                contentScale = ContentScale.Fit,
                modifier = Modifier.fillMaxWidth().padding(12.dp)
            )
            TextButton(onClick = onDismiss, modifier = Modifier.align(Alignment.TopEnd).padding(top = 40.dp)) {
                Icon(Icons.Filled.Close, contentDescription = "关闭", tint = Color.White)
            }
        }
    }
}

// ---------------------------------------------------------------- 我的

private suspend fun loadWallBitmap(url: String): Bitmap? = withContext(Dispatchers.IO) {
    runCatching {
        Api.http.newCall(Request.Builder().url(url).build()).execute().use { resp ->
            if (!resp.isSuccessful) null
            else resp.body?.bytes()?.let { bytes -> BitmapFactory.decodeByteArray(bytes, 0, bytes.size) }
        }
    }.getOrNull()
}

/** 与网页端一致：3 列、每格 400px、间隔 8px，图片居中裁剪填满格子。 */
private suspend fun buildWallBitmap(urls: List<String>): Bitmap? {
    val bitmaps = urls.map { loadWallBitmap(it) }.filterNotNull()
    if (bitmaps.isEmpty()) return null
    return withContext(Dispatchers.Default) {
        val cols = 3
        val cell = 400
        val gap = 8
        val rows = (bitmaps.size + cols - 1) / cols
        val out = Bitmap.createBitmap(
            cols * cell + (cols + 1) * gap,
            rows * cell + (rows + 1) * gap,
            Bitmap.Config.ARGB_8888
        )
        val canvas = android.graphics.Canvas(out)
        canvas.drawColor(android.graphics.Color.WHITE)
        val paint = Paint(Paint.ANTI_ALIAS_FLAG or Paint.FILTER_BITMAP_FLAG)
        bitmaps.forEachIndexed { i, bmp ->
            val x = gap + (i % cols) * (cell + gap)
            val y = gap + (i / cols) * (cell + gap)
            val scale = maxOf(cell.toFloat() / bmp.width, cell.toFloat() / bmp.height)
            val dw = bmp.width * scale
            val dh = bmp.height * scale
            val dst = Rect(
                (x + (cell - dw) / 2).toInt(),
                (y + (cell - dh) / 2).toInt(),
                (x + (cell + dw) / 2).toInt(),
                (y + (cell + dh) / 2).toInt()
            )
            canvas.save()
            canvas.clipRect(x.toFloat(), y.toFloat(), (x + cell).toFloat(), (y + cell).toFloat())
            canvas.drawBitmap(bmp, null, dst, paint)
            canvas.restore()
        }
        out
    }
}

@Composable
fun MinePage(
    isAdmin:Boolean=false,
    token: String,
    stores: List<EatStore>,
    topInset: Dp,
    refreshTick: Int,
    onNeedReload: () -> Unit
) {
    var period by remember { mutableStateOf("month") }
    var summary by remember { mutableStateOf<EatSummary?>(null) }
    var wall by remember { mutableStateOf<List<EatImageRef>>(emptyList()) }
    var reviews by remember { mutableStateOf<List<EatReview>>(emptyList()) }
    var loading by remember { mutableStateOf(true) }
    var viewer by remember { mutableStateOf<String?>(null) }
    var showAddStore by remember { mutableStateOf(false) }
    var showAddDish by remember { mutableStateOf(false) }
    var taskState by remember { mutableStateOf<EatTaskState?>(null) }
    var reviewingTask by remember { mutableStateOf<EatTask?>(null) }
    var editingReview by remember { mutableStateOf<EatReview?>(null) }
    var deletingReview by remember { mutableStateOf<EatReview?>(null) }
    var exporting by remember { mutableStateOf(false) }
    val scope = rememberCoroutineScope()
    val context = LocalContext.current
    val myId = Session.state.value.userId
    val bottomInset = LocalBarInset.current + 20.dp

    var nextOffset by remember { mutableStateOf(0) }
    var more by remember {mutableStateOf(false)}
    var pageBusy by remember {mutableStateOf(false)}
    var pageError by remember {mutableStateOf("")}
    var pageGen by remember {mutableStateOf(0)}
    suspend fun loadMine(reset:Boolean){
        if(reset){pageGen++;nextOffset=0;reviews=emptyList()} else if(pageBusy) return
        val gen=pageGen;val offset=nextOffset; pageBusy=true;pageError=""
        try{
            val dto=EatApi.reviews(token,limit=40,offset=offset)
            if(gen!=pageGen) return
            val matching=dto.reviews.flatMap{listOf(it)+it.sames}.filter{it.user.id==myId||it.guests.any{u->u.id==myId}}
            reviews=(reviews+matching).distinctBy{it.id}.sortedByDescending{it.id}
            nextOffset=offset+dto.reviews.size;more=dto.hasMore && dto.reviews.isNotEmpty()
        }catch(e:CancellationException){throw e}catch(e:Exception){if(gen==pageGen)pageError=e.message?:"读取评价失败"}
        finally{if(gen==pageGen)pageBusy=false}
    }
    LaunchedEffect(token,refreshTick){loadMine(true)}
    LaunchedEffect(token,period,refreshTick){
        loading=true
        try { taskState=EatApi.task(token);summary=EatApi.summary(token,period);wall=EatApi.wall(token) }
        catch(e:CancellationException){throw e}catch(e:Exception){Toast.makeText(context,e.message?:"加载失败",Toast.LENGTH_SHORT).show()}finally{loading=false}
    }
    val myReviews=reviews

    fun exportWall() {
        if (exporting) return
        val urls = wall.mapNotNull { ref ->
            ref.image.takeIf { it.startsWith("/uploads/") }?.let { EatApi.imageUrl(it) }
        }
        if (urls.isEmpty()) {
            Toast.makeText(context, "没有可导出的图片（仅支持本地上传图）", Toast.LENGTH_SHORT).show()
            return
        }
        exporting = true
        Toast.makeText(context, "正在合成大图…", Toast.LENGTH_SHORT).show()
        scope.launch {
            val bmp = buildWallBitmap(urls)
            if (bmp == null) {
                Toast.makeText(context, "图片加载失败", Toast.LENGTH_SHORT).show()
                exporting = false
                return@launch
            }
            val dir = context.getExternalFilesDir(Environment.DIRECTORY_DOWNLOADS) ?: context.cacheDir
            val file = File(dir, "eat-wall-${System.currentTimeMillis()}.png")
            val saved = runCatching {
                FileOutputStream(file).use { bmp.compress(Bitmap.CompressFormat.PNG, 100, it) }
            }.isSuccess
            exporting = false
            if (!saved) {
                Toast.makeText(context, "导出失败", Toast.LENGTH_SHORT).show()
                return@launch
            }
            runCatching {
                val uri = FileProvider.getUriForFile(context, "${context.packageName}.fileprovider", file)
                val intent = Intent(Intent.ACTION_SEND).apply {
                    type = "image/png"
                    putExtra(Intent.EXTRA_STREAM, uri)
                    addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION)
                }
                context.startActivity(Intent.createChooser(intent, "导出图片墙"))
            }.onFailure {
                Toast.makeText(context, "大图已保存：${file.absolutePath}", Toast.LENGTH_LONG).show()
            }
        }
    }

    LazyColumn(
        Modifier.fillMaxSize(),
        contentPadding = PaddingValues(start = 20.dp, end = 20.dp, top = topInset + 6.dp, bottom = bottomInset),
        verticalArrangement = Arrangement.spacedBy(10.dp)
    ) {
        item {
            val state = taskState
            val task = state?.task
            when {
                task != null -> MineTaskCard(task) { reviewingTask = task }
                loading && state == null -> Unit
                else -> EmptyTaskCard()
            }
        }

        item {
            Row(
                Modifier
                    .clip(RoundedCornerShape(12.dp))
                    .background(MaterialTheme.colorScheme.surfaceVariant.copy(alpha = .5f))
                    .padding(3.dp)
            ) {
                listOf("month" to "本月", "year" to "今年").forEach { (key, label) ->
                    val on = period == key
                    Box(
                        Modifier
                            .clip(RoundedCornerShape(10.dp))
                            .background(if (on) BrandPink else Color.Transparent)
                            .clickable { period = key }
                            .padding(horizontal = 18.dp, vertical = 7.dp)
                    ) {
                        Text(label, fontSize = 12.sp, color = if (on) Color.White else MaterialTheme.colorScheme.onSurfaceVariant)
                    }
                }
            }
        }

        item {
            Surface(shape = RoundedCornerShape(20.dp), color = MaterialTheme.colorScheme.surface) {
                Row(Modifier.fillMaxWidth().padding(18.dp), horizontalArrangement = Arrangement.SpaceEvenly) {
                    StatCell(summary?.count?.toString() ?: "0", "吃了（次）", Modifier.weight(1f))
                    StatCell("¥" + String.format(Locale.US, "%.0f", summary?.spend ?: 0.0), "花掉的银子", Modifier.weight(1f))
                    StatCell(summary?.topDish?.ifBlank { "—" } ?: "—", "最常吃的菜", Modifier.weight(1f))
                }
            }
        }

        item {
            Row(horizontalArrangement = Arrangement.spacedBy(10.dp)) {
                Box(Modifier.weight(1f)) { OutlinedAddButton("＋ 添加店铺") { showAddStore = true } }
                Box(Modifier.weight(1f)) { OutlinedAddButton("＋ 添加菜品") { showAddDish = true } }
            }
        }

        item {
            Text(
                "我的评价",
                fontSize = 12.sp,
                color = MaterialTheme.colorScheme.onSurfaceVariant,
                modifier = Modifier.padding(top = 6.dp)
            )
        }

        if (myReviews.isEmpty()) {
            item {
                Text(
                    if (pageBusy) "加载中…" else if(more) "本页暂无我的评价，可继续查看更早记录" else if(pageError.isNotBlank()) "暂时无法读取评价" else "暂无我的评价",
                    fontSize = 12.sp,
                    color = MaterialTheme.colorScheme.onSurfaceVariant
                )
            }
        } else {
            items(myReviews, key = { "mine-${it.id}" }) { review ->
                MineReviewCard(
                    review = review, canEdit=review.user.id==myId, canDelete=isAdmin || review.user.id==myId,
                    onEdit = { editingReview = review },
                    onDelete = { deletingReview = review }
                )
            }
        }

        if(more || pageError.isNotBlank()) item { TextButton(onClick={scope.launch{loadMine(false)}},enabled=!pageBusy) { Text(if(pageError.isNotBlank()) "$pageError · 重试" else if(pageBusy)"加载中…" else "查看更多历史评价") } }

        item {
            Row(verticalAlignment = Alignment.CenterVertically) {
                Text(
                    "图片墙",
                    fontSize = 12.sp,
                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                    modifier = Modifier.weight(1f)
                )
                TextButton(onClick = { exportWall() }, enabled = !exporting, contentPadding = PaddingValues(0.dp)) {
                    Text(if (exporting) "合成中…" else "⬇️ 导出大图", fontSize = 12.sp, color = BrandPink)
                }
            }
        }

        if (wall.isEmpty()) {
            item {
                Text(
                    if (loading) "加载中…" else "还没有图片，发评价时带上图片就会出现在这里",
                    fontSize = 12.sp,
                    color = MaterialTheme.colorScheme.onSurfaceVariant
                )
            }
        } else {
            items(wall.chunked(3)) { row ->
                Row(horizontalArrangement = Arrangement.spacedBy(4.dp)) {
                    row.forEach { item ->
                        val real = EatApi.imageUrl(item.image)
                        Box(
                            Modifier
                                .weight(1f)
                                .aspectRatio(1f)
                                .clip(RoundedCornerShape(10.dp))
                                .background(MaterialTheme.colorScheme.surfaceVariant)
                                .clickable { real?.let { viewer = it } }
                        ) {
                            if (!real.isNullOrBlank()) {
                                AsyncImage(model = real, contentDescription = null, contentScale = ContentScale.Crop, modifier = Modifier.fillMaxSize())
                            }
                        }
                    }
                    repeat(3 - row.size) { Spacer(Modifier.weight(1f)) }
                }
            }
        }
    }

    if (showAddStore) {
        AddStoreDialog(
            token = token,
            onDismiss = { showAddStore = false },
            onDone = { showAddStore = false; onNeedReload() }
        )
    }
    if (showAddDish) {
        AddDishDialog(
            token = token,
            stores = stores,
            onDismiss = { showAddDish = false },
            onDone = { showAddDish = false; onNeedReload() }
        )
    }
    viewer?.let { FullImageDialog(it) { viewer = null } }
    reviewingTask?.let { task ->
        ReviewEditor(
            token = token,
            parent = null,
            presetTask = task,
            onDismiss = { reviewingTask = null },
            onDone = {
                reviewingTask = null
                onNeedReload()
            }
        )
    }
    editingReview?.let { review ->
        ReviewEditor(
            token = token,
            parent = null,
            editing = review,
            onDismiss = { editingReview = null },
            onDone = {
                editingReview = null
                onNeedReload()
            }
        )
    }
    deletingReview?.let { review ->
        AlertDialog(
            onDismissRequest = { deletingReview = null },
            title = { Text("删除评价") },
            text = {
                Column {
                    Text(
                        if (review.sames.isNotEmpty())
                            "这条评价下有 ${review.sames.size} 条同评：删除后第一条同评会自动升为主评，其余同评跟随过来。"
                        else
                            "删除后，这条消费记录会从店铺评分、我的评价、月度/年度总结和图片墙中一并去掉。",
                        fontSize = 12.sp,
                        color = MaterialTheme.colorScheme.onSurfaceVariant
                    )
                    Spacer(Modifier.height(10.dp))
                    Text(
                        "${review.dishName.ifBlank { "评价" }}：${review.comment.ifBlank { "（没有写评语）" }}",
                        fontSize = 13.sp
                    )
                }
            },
            confirmButton = {
                TextButton(onClick = {
                    deletingReview = null
                    scope.launch {
                        runCatching { EatApi.deleteReview(token, review.id) }
                            .onSuccess {
                                Toast.makeText(context, "评价已删除", Toast.LENGTH_SHORT).show()
                                onNeedReload()
                            }
                            .onFailure {
                                Toast.makeText(context, it.message ?: "删除失败", Toast.LENGTH_SHORT).show()
                            }
                    }
                }) { Text("确认删除", color = MaterialTheme.colorScheme.error) }
            },
            dismissButton = { TextButton(onClick = { deletingReview = null }) { Text("取消") } }
        )
    }
}

/** 「我的评价」里的一条记录，展示为主评或同评都算自己的消费。 */
@Composable
private fun MineReviewCard(review: EatReview, canEdit:Boolean, canDelete:Boolean, onEdit: () -> Unit, onDelete: () -> Unit) {
    Surface(shape = RoundedCornerShape(16.dp), color = MaterialTheme.colorScheme.surface) {
        Row(Modifier.fillMaxWidth().padding(10.dp)) {
            EatCover(
                url = review.dishImage,
                modifier = Modifier.size(56.dp).clip(RoundedCornerShape(12.dp))
            )
            Spacer(Modifier.width(10.dp))
            Column(Modifier.weight(1f)) {
                Row(verticalAlignment = Alignment.CenterVertically) {
                    Text(
                        review.dishName.ifBlank { "菜品" },
                        fontSize = 14.sp,
                        fontWeight = FontWeight.SemiBold,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                        modifier = Modifier.weight(1f, fill = false)
                    )
                    val rating = review.rating
                    if (rating != null) {
                        Spacer(Modifier.width(6.dp))
                        Text("★".repeat(rating), fontSize = 11.sp, color = Color(0xFFF59E0B))
                    }
                }
                Spacer(Modifier.height(2.dp))
                Text(
                    "🍽️ " + review.storeName.ifBlank { "—" },
                    fontSize = 11.sp,
                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis
                )
                if (review.comment.isNotBlank()) {
                    Spacer(Modifier.height(2.dp))
                    Text(
                        review.comment,
                        fontSize = 12.sp,
                        maxLines = 2,
                        overflow = TextOverflow.Ellipsis
                    )
                }
                Text(
                    eatTimeText(review.createdAt),
                    fontSize = 10.sp,
                    color = MaterialTheme.colorScheme.onSurfaceVariant
                )
            }
            Column {
                if(canEdit) IconButton(onClick = onEdit) {
                    Icon(Icons.Filled.Edit, "编辑评价", modifier = Modifier.size(18.dp), tint = MaterialTheme.colorScheme.onSurfaceVariant)
                }
                if(canDelete) IconButton(onClick = onDelete) {
                    Icon(Icons.Filled.DeleteOutline, "删除评价", modifier = Modifier.size(18.dp), tint = MaterialTheme.colorScheme.error)
                }
            }
        }
    }
}

@Composable
private fun MineTaskCard(task: EatTask, onReview: () -> Unit) {
    Surface(shape = RoundedCornerShape(20.dp), color = MaterialTheme.colorScheme.surface) {
        Column(Modifier.fillMaxWidth().padding(16.dp)) {
            Text(
                "🎯 当前任务" + if (task.global) "（全局共享）" else "（我的）",
                fontSize = 12.sp,
                color = MaterialTheme.colorScheme.onSurfaceVariant
            )
            Spacer(Modifier.height(6.dp))
            Text(task.dishName.ifBlank { "这份神秘料理" }, fontSize = 18.sp, fontWeight = FontWeight.Bold)
            Spacer(Modifier.height(4.dp))
            Text(
                "🍽️ ${task.storeName.ifBlank { "—" }}",
                fontSize = 12.sp,
                color = MaterialTheme.colorScheme.onSurfaceVariant
            )
            Spacer(Modifier.height(2.dp))
            Text(
                "📍 ${task.location.ifBlank { "—" }} · ${priceText(task.price)} · ⭐ ${taskRatingText(task.rating)}",
                fontSize = 12.sp,
                color = MaterialTheme.colorScheme.onSurfaceVariant
            )
            Spacer(Modifier.height(12.dp))
            SoftAction("✍️ 我要评价", onReview)
        }
    }
}

@Composable
private fun EmptyTaskCard() {
    Surface(shape = RoundedCornerShape(20.dp), color = MaterialTheme.colorScheme.surface) {
        Text(
            "还没有任务，去「转盘」抽一个吧～",
            fontSize = 13.sp,
            color = MaterialTheme.colorScheme.onSurfaceVariant,
            modifier = Modifier.fillMaxWidth().padding(18.dp)
        )
    }
}

@Composable
private fun SoftAction(text: String, onClick: () -> Unit) {
    Row(
        Modifier
            .fillMaxWidth()
            .clip(RoundedCornerShape(15.dp))
            .background(MaterialTheme.colorScheme.surfaceVariant.copy(alpha = .5f))
            .clickable(onClick = onClick)
            .padding(vertical = 12.dp),
        horizontalArrangement = Arrangement.Center,
        verticalAlignment = Alignment.CenterVertically
    ) {
        Text(text, fontSize = 14.sp, color = BrandPink, fontWeight = FontWeight.Medium)
    }
}

@Composable
private fun StatCell(value: String, label: String, modifier: Modifier = Modifier) {
    Column(modifier, horizontalAlignment = Alignment.CenterHorizontally) {
        Text(value, fontSize = 17.sp, fontWeight = FontWeight.Bold, maxLines = 1, overflow = TextOverflow.Ellipsis)
        Spacer(Modifier.height(3.dp))
        Text(label, fontSize = 10.sp, color = MaterialTheme.colorScheme.onSurfaceVariant)
    }
}

private fun taskRatingText(rating: Double?): String =
    rating?.let { String.format(Locale.US, "%.1f", it) } ?: "暂无评分"

// ---------------------------------------------------------------- 弹窗

/** 启动时的「你有新任务」弹窗，对应网页端 #taskMask。 */
@Composable
fun TaskNoticeDialog(task: EatTask, onReview: () -> Unit, onDismiss: () -> Unit) {
    AlertDialog(
        onDismissRequest = onDismiss,
        title = { Text("🔔 你有新任务", fontWeight = FontWeight.Bold) },
        text = {
            Column {
                Text(
                    "大家已经帮你决定了，去吃这一个吧！",
                    fontSize = 12.sp,
                    color = MaterialTheme.colorScheme.onSurfaceVariant
                )
                Spacer(Modifier.height(12.dp))
                Column(
                    Modifier
                        .fillMaxWidth()
                        .clip(RoundedCornerShape(14.dp))
                        .background(MaterialTheme.colorScheme.surfaceVariant.copy(alpha = .45f))
                        .padding(14.dp)
                ) {
                    val priceLine = if (task.price > 0)
                        "价格是 ${String.format(Locale.US, "%.0f", task.price)} 元"
                    else "价格待定"
                    Text(
                        task.dishName.ifBlank { "这份神秘料理" },
                        fontSize = 18.sp,
                        fontWeight = FontWeight.Bold
                    )
                    Spacer(Modifier.height(6.dp))
                    Text(
                        "你要吃的是 ${task.dishName.ifBlank { "这份神秘料理" }}",
                        fontSize = 12.sp,
                        color = MaterialTheme.colorScheme.onSurfaceVariant
                    )
                    Text(
                        "位置在 ${task.location.ifBlank { "—" }}",
                        fontSize = 12.sp,
                        color = MaterialTheme.colorScheme.onSurfaceVariant
                    )
                    Text(
                        priceLine,
                        fontSize = 12.sp,
                        color = MaterialTheme.colorScheme.onSurfaceVariant
                    )
                    Text(
                        "评分 ${taskRatingText(task.rating)}",
                        fontSize = 12.sp,
                        color = MaterialTheme.colorScheme.onSurfaceVariant
                    )
                }
            }
        },
        confirmButton = {
            TextButton(onClick = onReview) { Text("我要评价", color = BrandPink, fontWeight = FontWeight.Bold) }
        },
        dismissButton = {
            TextButton(onClick = onDismiss) { Text("我知道了") }
        }
    )
}

@Composable
fun DishDetailDialog(
    dish: EatDish,
    token: String,
    busy: Boolean = false, canManage:Boolean=false, onEdit:()->Unit={}, onDelete:()->Unit={},
    onDismiss: () -> Unit,
    onImageUpdated: (String) -> Unit,
    onChoose: () -> Unit
) {
    var cover by remember(dish.id) { mutableStateOf(dish.image) }
    var aiOpen by remember { mutableStateOf(false) }

    Dialog(onDismissRequest = onDismiss) {
        Surface(shape = RoundedCornerShape(22.dp), color = MaterialTheme.colorScheme.surface) {
            Column(Modifier.padding(16.dp)) {
                EatCover(
                    url = cover,
                    modifier = Modifier.fillMaxWidth().aspectRatio(4f / 3f).clip(RoundedCornerShape(16.dp))
                )
                Spacer(Modifier.height(12.dp))
                Text(dish.name, fontSize = 17.sp, fontWeight = FontWeight.Bold)
                Spacer(Modifier.height(4.dp))
                Text(
                    buildString {
                        if (dish.storeName.isNotBlank()) append(dish.storeName).append(" · ")
                        append(priceText(dish.price))
                        if (dish.eatCount > 0) append(" · 吃过 ").append(dish.eatCount)
                    },
                    fontSize = 12.sp,
                    color = MaterialTheme.colorScheme.onSurfaceVariant
                )
                if(canManage) TextButton(onClick = { aiOpen = true }, contentPadding = PaddingValues(0.dp)) {
                    Text("🎨 AI 重绘配图", fontSize = 12.sp, color = BrandPink)
                }
                Spacer(Modifier.height(14.dp))
                if(canManage) Row { TextButton(onClick=onEdit){Text("编辑菜品")};TextButton(onClick=onDelete){Text("删除菜品",color=MaterialTheme.colorScheme.error)} }
                PrimaryButton(if (busy) "挑选中…" else "🍽️ 选这道菜", enabled = !busy, onClick = onChoose)
                Spacer(Modifier.height(8.dp))
                TextButton(onClick = onDismiss, modifier = Modifier.fillMaxWidth()) { Text("关闭") }
            }
        }
    }

    if (aiOpen) {
        AiRegenDialog(
            token = token,
            kind = "dish",
            id = dish.id,
            title = dish.name,
            currentImage = cover,
            onDismiss = { aiOpen = false },
            onUpdated = { url ->
                cover = url
                onImageUpdated(url)
            }
        )
    }
}

/**
 * AI 重新生图。补充提示词会追加到原有提示词后面，提交后每 3 秒轮询一次状态，
 * 成功即回调新图地址；最多轮询 40 次（约 2 分钟）。
 */
@Composable
fun AiRegenDialog(
    token: String,
    kind: String,
    id: Int,
    title: String,
    currentImage: String,
    onDismiss: () -> Unit,
    onUpdated: (String) -> Unit
) {
    var prompt by remember { mutableStateOf("") }
    var preview by remember { mutableStateOf(currentImage) }
    var previewTick by remember { mutableStateOf(0) }
    var busy by remember { mutableStateOf(false) }
    var status by remember { mutableStateOf("") }
    val scope = rememberCoroutineScope()

    Dialog(onDismissRequest = onDismiss) {
        Surface(shape = RoundedCornerShape(22.dp), color = MaterialTheme.colorScheme.surface) {
            Column(
                Modifier
                    .fillMaxWidth()
                    .padding(18.dp)
                    .heightIn(max = 560.dp)
                    .verticalScroll(rememberScrollState())
            ) {
                Text("🎨 AI 重新生图", fontSize = 17.sp, fontWeight = FontWeight.Bold)
                Spacer(Modifier.height(4.dp))
                Text(title.ifBlank { "当前对象" }, fontSize = 12.sp, color = MaterialTheme.colorScheme.onSurfaceVariant)
                Spacer(Modifier.height(12.dp))
                EatCover(
                    url = preview,
                    modifier = Modifier.fillMaxWidth().aspectRatio(4f / 3f).clip(RoundedCornerShape(14.dp)),
                    cacheTick = previewTick
                )
                Spacer(Modifier.height(10.dp))
                Text(
                    "补充提示词会追加到原有提示词后面，点「重新生图」后后台生成，完成后自动替换并删除旧图。",
                    fontSize = 11.sp,
                    color = MaterialTheme.colorScheme.onSurfaceVariant
                )
                Spacer(Modifier.height(10.dp))
                OutlinedTextField(
                    value = prompt,
                    onValueChange = { prompt = it.take(300) },
                    label = { Text("补充提示词（可不填）") },
                    placeholder = { Text("例如：加一杯冰可乐、背景换成木质餐桌") },
                    minLines = 2,
                    maxLines = 4,
                    modifier = Modifier.fillMaxWidth()
                )
                if (status.isNotBlank()) {
                    Spacer(Modifier.height(8.dp))
                    Text(status, fontSize = 12.sp, color = BrandPink)
                }
                Spacer(Modifier.height(14.dp))
                PrimaryButton(
                    text = if (busy) "生成中…" else "重新生图",
                    enabled = !busy
                ) {
                    busy = true
                    status = "提交中…"
                    scope.launch {
                        val submitted = runCatching {
                            EatApi.regenImage(token, kind, id, prompt.trim())
                        }
                        if (submitted.isFailure) {
                            status = submitted.exceptionOrNull()?.message ?: "提交失败"
                            busy = false
                            return@launch
                        }
                        status = "AI 生成中…（约 30–60 秒）"
                        var finished = false
                        repeat(40) {
                            if (finished) return@repeat
                            delay(3000)
                            val st = runCatching { EatApi.imageStatus(token, kind, id) }.getOrNull()
                            when {
                                st == null -> Unit
                                st.status == "ok" -> {
                                    status = "✅ 已生成"
                                    if (st.image.isNotBlank()) {
                                        preview = st.image
                                        previewTick++
                                        onUpdated(st.image)
                                    }
                                    finished = true
                                }
                                st.status == "failed" -> {
                                    status = "生成失败：" + st.error.ifBlank { "未知错误" }
                                    finished = true
                                }
                            }
                        }
                        if (!finished) status = "仍在生成，可关闭窗口稍后查看"
                        busy = false
                    }
                }
                Spacer(Modifier.height(6.dp))
                TextButton(onClick = onDismiss, modifier = Modifier.fillMaxWidth()) { Text("关闭") }
            }
        }
    }
}

@Composable
fun AddStoreDialog(token: String, onDismiss: () -> Unit, onDone: () -> Unit, editing:EatStore?=null) {
    var name by remember { mutableStateOf(editing?.name.orEmpty()) }
    var location by remember { mutableStateOf(editing?.location.orEmpty()) }
    var image by remember { mutableStateOf(editing?.image.orEmpty()) }
    var uploading by remember { mutableStateOf(false) }
    var busy by remember { mutableStateOf(false) }
    var error by remember { mutableStateOf<String?>(null) }
    val scope = rememberCoroutineScope()

    AlertDialog(
        onDismissRequest = {if(!busy)onDismiss()},
        title = { Text(if(editing!=null)"编辑店铺" else "添加店铺") },
        text = {
            Column(Modifier.heightIn(max = 380.dp).verticalScroll(rememberScrollState())) {
                OutlinedTextField(
                    value = name,
                    onValueChange = { name = it },
                    label = { Text("店铺名称") },
                    singleLine = true,
                    modifier = Modifier.fillMaxWidth()
                )
                Spacer(Modifier.height(8.dp))
                OutlinedTextField(
                    value = location,
                    onValueChange = { location = it },
                    label = { Text("位置（可空）") },
                    singleLine = true,
                    modifier = Modifier.fillMaxWidth()
                )
                Spacer(Modifier.height(10.dp))
                ImagePickerRow(
                    token = token,
                    images = listOf(image).filter { it.isNotBlank() },
                    onPick = { image = it },
                    onUploading={uploading=it},onRemove={image=""},enabled=!busy,maxCount = 1
                )
                error?.let {
                    Spacer(Modifier.height(6.dp))
                    Text(it, fontSize = 12.sp, color = MaterialTheme.colorScheme.error)
                }
            }
        },
        confirmButton = {
            TextButton(
                enabled = name.isNotBlank() && !busy && !uploading,
                onClick = {
                    busy = true
                    scope.launch {
                        runCatching { if(editing==null) EatApi.addStore(token, name.trim(), location.trim(), image) else EatApi.editStore(token,editing.id,name.trim(),location.trim(),image.takeIf{it!=editing.image}) }
                            .onSuccess { onDone() }
                            .onFailure { error = it.message ?: "保存失败" }
                        busy = false
                    }
                }
            ) { Text(if (busy) "保存中…" else "保存") }
        },
        dismissButton = { TextButton(enabled=!busy,onClick = onDismiss) { Text("取消") } }
    )
}

@Composable
fun AddDishDialog(token: String, stores: List<EatStore>, onDismiss: () -> Unit, onDone: () -> Unit, editing:EatDish?=null) {
    var storeId by remember { mutableStateOf(editing?.storeId ?: stores.firstOrNull()?.id ?: 0) }
    var name by remember { mutableStateOf(editing?.name.orEmpty()) }
    var price by remember { mutableStateOf(editing?.price?.toString().orEmpty()) }
    var image by remember { mutableStateOf(editing?.image.orEmpty()) }
    var uploading by remember { mutableStateOf(false) }
    var busy by remember { mutableStateOf(false) }
    var error by remember { mutableStateOf<String?>(null) }
    var picker by remember { mutableStateOf(false) }
    val scope = rememberCoroutineScope()
    val current = stores.firstOrNull { it.id == storeId }

    AlertDialog(
        onDismissRequest = {if(!busy)onDismiss()},
        title = { Text(if(editing!=null)"编辑菜品" else "添加菜品") },
        text = {
            Column(Modifier.heightIn(max = 420.dp).verticalScroll(rememberScrollState())) {
                Row(
                    Modifier
                        .fillMaxWidth()
                        .clip(RoundedCornerShape(12.dp))
                        .background(MaterialTheme.colorScheme.surfaceVariant.copy(alpha = .5f))
                        .clickable { picker = true }
                        .padding(12.dp),
                    verticalAlignment = Alignment.CenterVertically
                ) {
                    Text(
                        current?.name ?: "选择店铺",
                        fontSize = 13.sp,
                        modifier = Modifier.weight(1f),
                        color = if (current == null) MaterialTheme.colorScheme.onSurfaceVariant else MaterialTheme.colorScheme.onSurface
                    )
                    Text("▾", fontSize = 12.sp, color = MaterialTheme.colorScheme.onSurfaceVariant)
                }
                Spacer(Modifier.height(8.dp))
                OutlinedTextField(
                    value = name,
                    onValueChange = { name = it },
                    label = { Text("菜品名称") },
                    singleLine = true,
                    modifier = Modifier.fillMaxWidth()
                )
                Spacer(Modifier.height(8.dp))
                OutlinedTextField(
                    value = price,
                    onValueChange = { price = it.filter { c -> c.isDigit() || c == '.' } },
                    label = { Text("价格（可空）") },
                    singleLine = true,
                    keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Decimal),
                    modifier = Modifier.fillMaxWidth()
                )
                Spacer(Modifier.height(10.dp))
                ImagePickerRow(
                    token = token,
                    images = listOf(image).filter { it.isNotBlank() },
                    onPick = { image = it },
                    onUploading={uploading=it},onRemove={image=""},enabled=!busy,maxCount = 1
                )
                error?.let {
                    Spacer(Modifier.height(6.dp))
                    Text(it, fontSize = 12.sp, color = MaterialTheme.colorScheme.error)
                }
            }
        },
        confirmButton = {
            TextButton(
                enabled = name.isNotBlank() && storeId != 0 && !busy && !uploading && (price.isBlank() || price.toDoubleOrNull()?.let{it.isFinite() && it>=0}==true),
                onClick = {
                    busy = true
                    scope.launch {
                        runCatching {
                            if(editing==null) EatApi.addDish(token, storeId, name.trim(), price.toDoubleOrNull() ?: 0.0, image) else EatApi.editDish(token,editing.id,storeId,name.trim(),price.toDoubleOrNull() ?: 0.0,image.takeIf{it!=editing.image})
                        }.onSuccess { onDone() }.onFailure { error = it.message ?: "保存失败" }
                        busy = false
                    }
                }
            ) { Text(if (busy) "保存中…" else "保存") }
        },
        dismissButton = { TextButton(enabled=!busy,onClick = onDismiss) { Text("取消") } }
    )

    if (picker) {
        PickerDialog(
            title = "选择店铺",
            options = stores.map { it.id to it.name },
            onDismiss = { picker = false }
        ) { id -> storeId = id; picker = false }
    }
}

@Composable
private fun PickerDialog(
    title: String,
    options: List<Pair<Int, String>>,
    onDismiss: () -> Unit,
    onPick: (Int) -> Unit
) {
    AlertDialog(
        onDismissRequest = onDismiss,
        title = { Text(title) },
        text = {
            Column(Modifier.heightIn(max = 340.dp).verticalScroll(rememberScrollState())) {
                if (options.isEmpty()) {
                    Text("列表为空", fontSize = 13.sp, color = MaterialTheme.colorScheme.onSurfaceVariant)
                }
                options.forEach { (id, name) ->
                    Row(
                        Modifier
                            .fillMaxWidth()
                            .clip(RoundedCornerShape(10.dp))
                            .clickable { onPick(id) }
                            .padding(vertical = 11.dp, horizontal = 6.dp)
                    ) {
                        Text(name, fontSize = 14.sp, maxLines = 1, overflow = TextOverflow.Ellipsis)
                    }
                }
            }
        },
        confirmButton = { TextButton(onClick = onDismiss) { Text("取消") } }
    )
}

// ---------------------------------------------------------------- 发评价 / 同评

/**
 * 评价编辑器，与网页端一致：
 * - parent == null：主评，可以选店铺/菜品、打分、写评语、传图、勾「一起吃」的小伙伴
 * - parent != null：同评，目标锁定在父评价的店铺/菜品，隐藏「一起吃」
 */
@Composable
fun ReviewEditor(
    token: String,
    parent: EatReview?,
    presetTask: EatTask? = null,
    editing: EatReview? = null,
    onDismiss: () -> Unit,
    onDone: () -> Unit
) {
    val isSame = parent != null
    val isEdit = editing != null
    val lockedTask = presetTask?.takeIf { !isSame }
    var stores by remember { mutableStateOf<List<EatStore>>(emptyList()) }
    var dishes by remember { mutableStateOf<List<EatDish>>(emptyList()) }
    var users by remember { mutableStateOf<List<EatUser>>(emptyList()) }
    var storeId by remember { mutableStateOf(parent?.storeId ?: presetTask?.storeId ?: editing?.storeId ?: 0) }
    var dishId by remember { mutableStateOf(parent?.dishId ?: presetTask?.dishId ?: editing?.dishId ?: 0) }
    var rating by remember { mutableStateOf(editing?.rating ?: 0) }
    var comment by remember { mutableStateOf(editing?.comment.orEmpty()) }
    val guests = remember { mutableStateListOf<Int>().apply { addAll(editing?.guests?.map { it.id } ?: emptyList()) } }
    val images = remember {
        mutableStateListOf<String>().apply {
            addAll(editing?.images?.take(9) ?: emptyList())
            if (isEmpty() && !editing?.image.isNullOrBlank()) add(editing!!.image)
        }
    }
    var uploading by remember {mutableStateOf(false)}
    var busy by remember { mutableStateOf(false) }
    var error by remember { mutableStateOf<String?>(null) }
    var pickStore by remember { mutableStateOf(false) }
    var pickDish by remember { mutableStateOf(false) }
    val scope = rememberCoroutineScope()
    val myId = Session.state.value.userId

    LaunchedEffect(token) {
        if (!isSame) {
            runCatching { stores = EatApi.stores(token) }
            runCatching { dishes = EatApi.dishes(token) }
            runCatching { users = EatApi.users(token) }
        }
    }

    val storeName = stores.firstOrNull { it.id == storeId }?.name
        ?: parent?.storeName
        ?: lockedTask?.storeName
        ?: editing?.storeName.orEmpty()
    val dishName = dishes.firstOrNull { it.id == dishId }?.name
        ?: parent?.dishName
        ?: lockedTask?.dishName
        ?: editing?.dishName.orEmpty()
    val lockedPrice = parent?.price ?: lockedTask?.price ?: editing?.price ?: 0.0
    val locked = isSame || lockedTask != null || isEdit

    Dialog(onDismissRequest = onDismiss) {
        Surface(shape = RoundedCornerShape(24.dp), color = MaterialTheme.colorScheme.surface) {
            Column(
                Modifier
                    .fillMaxWidth()
                    .padding(20.dp)
                    .heightIn(max = 580.dp)
                    .verticalScroll(rememberScrollState())
            ) {
                Text(
                    when {
                        isSame -> "💬 同评"
                        isEdit -> "✏️ 编辑评价"
                        else -> "✍️ 发评价"
                    },
                    fontSize = 18.sp,
                    fontWeight = FontWeight.Bold
                )
                Spacer(Modifier.height(4.dp))
                Text(
                    when {
                        isSame -> "同意这道菜？说说你的看法～打分、评语、图片都可留空"
                        isEdit -> "店铺和菜品不可改，评分、评语、图片和「一起吃」可以重新填"
                        else -> "说说这一顿吃得怎么样～打分、评语、图片都可以留空"
                    },
                    fontSize = 12.sp,
                    color = MaterialTheme.colorScheme.onSurfaceVariant
                )
                Spacer(Modifier.height(14.dp))

                if (locked) {
                    // 同评 / 从任务进来：目标锁定，不给改
                    Column(
                        Modifier
                            .fillMaxWidth()
                            .clip(RoundedCornerShape(12.dp))
                            .background(MaterialTheme.colorScheme.surfaceVariant.copy(alpha = .45f))
                            .padding(12.dp)
                    ) {
                        Text(dishName.ifBlank { "这道菜" }, fontSize = 14.sp, fontWeight = FontWeight.SemiBold)
                        Spacer(Modifier.height(3.dp))
                        Text(
                            "🍽️ ${storeName.ifBlank { "—" }}" + if (lockedPrice > 0) " · ${priceText(lockedPrice)}" else "",
                            fontSize = 11.sp,
                            color = MaterialTheme.colorScheme.onSurfaceVariant
                        )
                    }
                } else {
                    PickerRow(if (storeName.isBlank()) "选择店铺" else storeName) { pickStore = true }
                    Spacer(Modifier.height(8.dp))
                    PickerRow(if (dishName.isBlank()) "选择菜品" else dishName) { pickDish = true }
                }

                Spacer(Modifier.height(14.dp))
                Text("打个分（可不填）", fontSize = 12.sp, color = MaterialTheme.colorScheme.onSurfaceVariant)
                Spacer(Modifier.height(6.dp))
                Row {
                    (1..5).forEach { i ->
                        Text(
                            "★",
                            fontSize = 26.sp,
                            color = if (i <= rating) Color(0xFFF59E0B) else MaterialTheme.colorScheme.outline,
                            modifier = Modifier
                                .clip(CircleShape)
                                .clickable { rating = if (rating == i) 0 else i }
                                .padding(horizontal = 3.dp)
                        )
                    }
                }

                Spacer(Modifier.height(12.dp))
                OutlinedTextField(
                    value = comment,
                    onValueChange = { comment = it.take(500) },
                    label = { Text("说点什么（可不填）") },
                    minLines = 3,
                    maxLines = 6,
                    modifier = Modifier.fillMaxWidth()
                )

                if (!isSame) {
                    Spacer(Modifier.height(14.dp))
                    Text(
                        "一起吃的小伙伴（可多选，计入 TA 的月统计）",
                        fontSize = 12.sp,
                        color = MaterialTheme.colorScheme.onSurfaceVariant
                    )
                    Spacer(Modifier.height(6.dp))
                    val candidates = users.filter { it.id != myId }
                    if (candidates.isEmpty()) {
                        Text("暂无其他用户", fontSize = 12.sp, color = MaterialTheme.colorScheme.onSurfaceVariant)
                    } else {
                        Column {
                            candidates.chunked(3).forEach { row ->
                                Row(horizontalArrangement = Arrangement.spacedBy(6.dp), modifier = Modifier.padding(bottom = 6.dp)) {
                                    row.forEach { user ->
                                        val on = user.id in guests
                                        Box(
                                            Modifier
                                                .clip(RoundedCornerShape(10.dp))
                                                .background(if (on) BrandPink.copy(alpha = .16f) else MaterialTheme.colorScheme.surfaceVariant.copy(alpha = .5f))
                                                .clickable {
                                                    if (on) guests.remove(user.id) else guests.add(user.id)
                                                }
                                                .padding(horizontal = 10.dp, vertical = 6.dp)
                                        ) {
                                            Text(
                                                user.displayName,
                                                fontSize = 12.sp,
                                                color = if (on) BrandPink else MaterialTheme.colorScheme.onSurfaceVariant,
                                                maxLines = 1
                                            )
                                        }
                                    }
                                }
                            }
                        }
                    }
                }

                Spacer(Modifier.height(12.dp))
                Text("图片（最多 9 张，可不填）", fontSize = 12.sp, color = MaterialTheme.colorScheme.onSurfaceVariant)
                Spacer(Modifier.height(6.dp))
                ImagePickerRow(
                    token = token,
                    images = images.toList(),
                    onPick = { url -> if (url.isNotBlank() && images.size < 9) images.add(url) },
                    onUploading={uploading=it},onRemove={images.remove(it)},enabled=!busy,maxCount = 9
                )
                if (images.isNotEmpty()) {
                    Spacer(Modifier.height(6.dp))
                    Text("已上传 ${images.size} 张", fontSize = 11.sp, color = MaterialTheme.colorScheme.onSurfaceVariant)
                }

                error?.let {
                    Spacer(Modifier.height(8.dp))
                    Text(it, fontSize = 12.sp, color = MaterialTheme.colorScheme.error)
                }

                Spacer(Modifier.height(16.dp))
                PrimaryButton(
                    text = when {
                        uploading -> "请先完成配图"
                        busy -> "提交中…"
                        isEdit -> "保存修改"
                        else -> "提交"
                    },
                    enabled = (dishId != 0 || isEdit) && !busy && !uploading
                ) {
                    busy = true
                    scope.launch {
                        if (editing != null) {
                            runCatching {
                                EatApi.updateReview(
                                    token = token,
                                    reviewId = editing.id,
                                    rating = rating.takeIf { it > 0 },
                                    comment = comment.trim(),
                                    images = images.toList(),
                                    guestIds = guests.toList()
                                )
                            }.onSuccess { onDone() }.onFailure { error = it.message ?: "提交失败" }
                        } else {
                            runCatching {
                                EatApi.addReview(
                                    token = token,
                                    storeId = storeId.takeIf { it != 0 },
                                    dishId = dishId,
                                    rating = rating.takeIf { it > 0 },
                                    comment = comment.trim(),
                                    images = images.toList(),
                                    guestIds = guests.toList(),
                                    parentId = parent?.id
                                )
                            }.onSuccess { onDone() }.onFailure { error = it.message ?: "提交失败" }
                        }
                        busy = false
                    }
                }
                Spacer(Modifier.height(6.dp))
                TextButton(onClick = onDismiss, modifier = Modifier.fillMaxWidth()) { Text("取消") }
            }
        }
    }

    if (pickStore) {
        PickerDialog("选择店铺", stores.map { it.id to it.name }, { pickStore = false }) {
            storeId = it
            dishId = 0
            pickStore = false
        }
    }
    if (pickDish) {
        val list = dishes.filter { storeId == 0 || it.storeId == storeId }
        PickerDialog(
            "选择菜品",
            list.map { it.id to "${it.name}（${priceText(it.price)}）" },
            { pickDish = false }
        ) { id ->
            dishId = id
            pickDish = false
            if (storeId == 0) storeId = dishes.firstOrNull { it.id == id }?.storeId ?: 0
        }
    }
}

@Composable
private fun PickerRow(text: String, onClick: () -> Unit) {
    Row(
        Modifier
            .fillMaxWidth()
            .clip(RoundedCornerShape(12.dp))
            .background(MaterialTheme.colorScheme.surfaceVariant.copy(alpha = .5f))
            .clickable(onClick = onClick)
            .padding(12.dp),
        verticalAlignment = Alignment.CenterVertically
    ) {
        Text(text, fontSize = 13.sp, modifier = Modifier.weight(1f), maxLines = 1, overflow = TextOverflow.Ellipsis)
        Text("▾", fontSize = 12.sp, color = MaterialTheme.colorScheme.onSurfaceVariant)
    }
}

/**
 * 选图 + 上传到 /api/eat/upload，回调返回服务端相对地址。
 */
@Composable
private fun ImagePickerRow(
    token: String,
    images: List<String>,
    maxCount: Int,
    onUploading:(Boolean)->Unit, onRemove:(String)->Unit,enabled:Boolean=true,
    onPick: (String) -> Unit
) {
    var uploading by remember { mutableStateOf(false) }
    var error by remember { mutableStateOf<String?>(null) }
    val context = LocalContext.current
    val scope = rememberCoroutineScope()

    val waiting=remember(token){mutableStateListOf<android.net.Uri>()}
    fun uploadPending() {
        if(!enabled || uploading || waiting.isEmpty()) return
        uploading=true;error=null;onUploading(true)
        scope.launch {
            try {
                while(waiting.isNotEmpty()){
                    val uri=waiting.first()
                    val resolver = context.contentResolver
                    val bytes = withContext(Dispatchers.IO) { resolver.openInputStream(uri)?.use { input ->
                        val out=java.io.ByteArrayOutputStream(); val buf=ByteArray(32*1024)
                        while(true){val n=input.read(buf);if(n<0)break
                            require(out.size()+n<=8*1024*1024){"单张图片不能超过 8MB"};out.write(buf,0,n)
                        };out.toByteArray()
                    }?:throw IllegalStateException("读取图片失败") }
                    val mime = resolver.getType(uri) ?: "image/jpeg"
                    val ext = when {
                        mime.contains("png") -> "png"
                        mime.contains("webp") -> "webp"
                        mime.contains("gif") -> "gif"
                        else -> "jpg"
                    }
                    onPick(EatApi.upload(token, bytes, "eat.$ext", mime))
                    waiting.removeAt(0)
                }
            } catch(e:CancellationException){throw e} catch (e: Exception) {
                error = e.message ?: "上传失败"
            } finally {
                uploading = false;onUploading(waiting.isNotEmpty())
            }
        }
    }
    val remaining=(maxCount-images.size).coerceAtLeast(0)
    val pickerOne=rememberLauncherForActivityResult(ActivityResultContracts.PickVisualMedia()){uri ->
        if(uri!=null && waiting.isEmpty() && enabled && remaining>0){waiting+=uri;uploadPending()}
    }
    val pickerMany=rememberLauncherForActivityResult(ActivityResultContracts.PickMultipleVisualMedia(maxItems=remaining.coerceAtLeast(2))){uris ->
        if(uris.isNotEmpty() && waiting.isEmpty() && enabled){waiting.addAll(uris.take(remaining));uploadPending()}
    }

    Column {
        Row(Modifier.horizontalScroll(rememberScrollState()),horizontalArrangement = Arrangement.spacedBy(6.dp), verticalAlignment = Alignment.CenterVertically) {
            images.take(maxCount).forEach { url ->
                val real = EatApi.imageUrl(url)
                Box(
                    Modifier
                        .size(58.dp)
                        .clip(RoundedCornerShape(10.dp))
                        .background(MaterialTheme.colorScheme.surfaceVariant)
                ) {
                    if (!real.isNullOrBlank()) {
                        AsyncImage(model = real, contentDescription = null, contentScale = ContentScale.Crop, modifier = Modifier.fillMaxSize())
                    }
                    IconButton(onClick={onRemove(url)},enabled=!uploading && enabled,modifier=Modifier.align(Alignment.TopEnd).size(24.dp).background(MaterialTheme.colorScheme.surface.copy(alpha=.85f),CircleShape)){Icon(Icons.Filled.Close,contentDescription="移除图片",modifier=Modifier.size(16.dp))}
                }
            }
            if (images.size < maxCount) {
                Box(
                    Modifier
                        .size(58.dp)
                        .clip(RoundedCornerShape(10.dp))
                        .background(MaterialTheme.colorScheme.surfaceVariant.copy(alpha = .6f))
                        .clickable(enabled = !uploading && waiting.isEmpty() && enabled) {
                            val request=PickVisualMediaRequest(ActivityResultContracts.PickVisualMedia.ImageOnly)
                            if(remaining==1)pickerOne.launch(request) else pickerMany.launch(request)
                        },
                    contentAlignment = Alignment.Center
                ) {
                    if (uploading) {
                        CircularProgressIndicator(strokeWidth = 2.dp, color = BrandPink, modifier = Modifier.size(18.dp))
                    } else {
                        Icon(Icons.Filled.Add, contentDescription = "添加图片", tint = BrandPink, modifier = Modifier.size(20.dp))
                    }
                }
            }
        }
        error?.let {
            Spacer(Modifier.height(4.dp))
            Text("$it，尚有 ${waiting.size} 张未传，草稿已保留。", fontSize = 11.sp, color = MaterialTheme.colorScheme.error)
            Row { TextButton(enabled=enabled && !uploading,onClick={uploadPending()}){Text("重试")}
                TextButton(enabled=enabled && !uploading,onClick={waiting.clear();error=null;onUploading(false)}){Text("不传剩余图片")}
            }
        }
    }
}
