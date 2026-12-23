package com.teatt.pocket.feature.chat

import com.teatt.pocket.ui.motion.*
import androidx.activity.compose.BackHandler
import androidx.compose.animation.*
import androidx.compose.animation.core.Animatable
import androidx.compose.animation.core.tween
import androidx.compose.ui.draw.clipToBounds
import androidx.compose.ui.layout.layout
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.unit.constrainHeight
import kotlinx.coroutines.withTimeoutOrNull
import kotlinx.coroutines.flow.first
import androidx.compose.foundation.*
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.*
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.filled.Backspace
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
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.PickVisualMediaRequest
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.lazy.grid.GridCells
import androidx.compose.foundation.lazy.grid.LazyVerticalGrid
import androidx.compose.foundation.lazy.grid.items
import androidx.compose.foundation.text.BasicTextField
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.focus.onFocusChanged
import androidx.compose.ui.graphics.SolidColor
import androidx.compose.ui.platform.LocalConfiguration
import androidx.compose.ui.platform.LocalFocusManager
import androidx.compose.ui.platform.LocalSoftwareKeyboardController
import androidx.compose.ui.text.TextRange
import androidx.compose.ui.text.input.KeyboardCapitalization
import androidx.compose.ui.text.input.TextFieldValue
import androidx.core.content.FileProvider
import androidx.core.net.toUri
import java.io.File
import kotlinx.coroutines.Job
import kotlinx.coroutines.ensureActive
import kotlinx.coroutines.isActive

internal enum class Panel { NONE, TOOLS, EMOJI, STICKERS }

@Composable
internal fun Composer(
    model: ChatModel, room: String, panel: Panel, switch: (Panel) -> Unit,
    onMention: () -> Unit, onPacket: () -> Unit, onDialog: (Boolean) -> Unit
) {
    val context = LocalContext.current
    val focus = LocalFocusManager.current
    val keyboard = LocalSoftwareKeyboardController.current
    val picker = rememberLauncherForActivityResult(ActivityResultContracts.PickVisualMedia()) { uri ->
        if (uri != null) { model.queue.attach(room, uri); switch(Panel.NONE) }
    }
    val files = rememberLauncherForActivityResult(ActivityResultContracts.OpenDocument()) { uri ->
        if (uri != null) { model.queue.attach(room, uri); switch(Panel.NONE) }
    }
    var picture by rememberSaveable { mutableStateOf<String?>(null) }
    val camera = rememberLauncherForActivityResult(ActivityResultContracts.TakePicture()) { ok ->
        picture?.let {
            if (ok) {
                model.queue.attach(room, it.toUri())
                switch(Panel.NONE)
            } else context.contentResolver.delete(it.toUri(), null, null)
        }
        picture = null
    }

    fun toggle(next: Panel) {
        focus.clearFocus()
        keyboard?.hide()
        switch(if (panel == next) Panel.NONE else next)
    }

    val motion = LocalMotion.current
    val tick = tapFeedback()
    val density = LocalDensity.current
    val ime = WindowInsets.ime
    val nav = WindowInsets.navigationBars
    fun keyboardHeight() = (ime.getBottom(density) - nav.getBottom(density)).coerceAtLeast(0)
    val maxPanel = with(density) { (LocalConfiguration.current.screenHeightDp.dp * .36f).coerceAtMost(335.dp).toPx() }
    val reservation = remember { Animatable(0f) }
    var returningToIme by remember { mutableStateOf(false) }
    LaunchedEffect(panel, maxPanel) {
        if (panel == Panel.NONE) {
            if (returningToIme && reservation.value > 0f) {
                // 等系统开始上推键盘，切换期间只留一份底部空间。
                withTimeoutOrNull(395L) {
                    snapshotFlow { keyboardHeight() }.first { it >= reservation.value * .95f }
                }
            }
            returningToIme = false
            reservation.animateTo(0f, tween(motion.ms(185)))
        } else {
            returningToIme = false
            if (keyboardHeight() > 0) reservation.snapTo(keyboardHeight().toFloat())
            reservation.animateTo(maxPanel, tween(motion.ms(215)))
        }
    }
    val draft = model.draft(room)
    val colors = MaterialTheme.colorScheme
    val inputFocus = remember { FocusRequester() }
    var input by remember { mutableStateOf(TextFieldValue(draft.text, TextRange(draft.text.length))) }
    LaunchedEffect(draft.text) {
        if (input.text != draft.text) input = TextFieldValue(draft.text, TextRange(draft.text.length))
    }
    HorizontalDivider(color = colors.outline.copy(alpha = .36f))
    Column(Modifier.fillMaxWidth().background(colors.surface)) {
        Row(Modifier.fillMaxWidth().padding(horizontal = 3.dp, vertical = 7.dp), verticalAlignment = Alignment.Bottom) {
            IconButton(onClick = {
                if (panel == Panel.EMOJI || panel == Panel.STICKERS) {
                    returningToIme = true
                    switch(Panel.NONE)
                    inputFocus.requestFocus()
                    keyboard?.show()
                } else toggle(Panel.EMOJI)
            }) {
                Icon(if (panel == Panel.EMOJI || panel == Panel.STICKERS) Icons.Filled.Keyboard
                    else Icons.Filled.SentimentSatisfiedAlt, "表情和表情包")
            }
            BasicTextField(
                value = input, onValueChange = { next ->
                    val showMentions = room == HALL && next.text == input.text + "@"
                    input = next
                    model.edit(room, draft.edit(next.text))
                    if (showMentions) onMention()
                },
                modifier = Modifier.weight(1f).smoothSize().heightIn(min = 48.dp).focusRequester(inputFocus)
                    .onFocusChanged { if (it.isFocused && panel != Panel.NONE) {
                        returningToIme = true
                        switch(Panel.NONE)
                    } }
                    .clip(RoundedCornerShape(18.dp)).background(colors.surfaceVariant),
                textStyle = MaterialTheme.typography.bodyLarge.copy(color = colors.onSurface),
                cursorBrush = SolidColor(colors.primary), maxLines = 5,
                keyboardOptions = KeyboardOptions(capitalization = KeyboardCapitalization.Sentences),
                decorationBox = { inner ->
                    Box(Modifier.padding(horizontal = 13.dp, vertical = 10.dp), contentAlignment = Alignment.CenterStart) {
                        if (input.text.isEmpty()) Text("发消息…", color = colors.onSurfaceVariant)
                        inner()
                    }
                }
            )
            Swap(draft.text.isNotBlank(), Modifier.smoothSize()) { ready ->
                if (ready) {
                    Button(onClick = {
                        if (model.draft(room).text.isNotBlank()) {
                            tick()
                            model.sendText(room)
                        }
                    }, Modifier.padding(start = 6.dp, end = 4.dp).heightIn(min = 48.dp),
                        shape = RoundedCornerShape(15.dp), contentPadding = PaddingValues(horizontal = 14.dp)) {
                        Text("发送", fontWeight = FontWeight.SemiBold)
                    }
                } else IconButton(onClick = { toggle(Panel.TOOLS) }) {
                    Icon(Icons.Filled.AddCircleOutline, "更多功能")
                }
            }
        }
        Box(Modifier.fillMaxWidth().clipToBounds().layout { measurable, constraints ->
            val h = constraints.constrainHeight((reservation.value.toInt() - keyboardHeight()).coerceAtLeast(0))
            val child = measurable.measure(constraints.copy(minHeight = 0, maxHeight = maxPanel.toInt()))
            layout(child.width, h) { child.placeRelative(0, 0) }
        }) {
            AnimatedContent(panel, transitionSpec = {
                val direction = if (targetState.ordinal > initialState.ordinal) 1 else -1
                (slideInHorizontally(tween(motion.ms(185))) { (it * .12f * motion.amount * direction).toInt() } +
                    fadeIn(tween(motion.ms(160)))).togetherWith(fadeOut(tween(motion.ms(105)))).using(null)
            }, label = "chatPanel") { panel ->
                when (panel) {
                    Panel.NONE -> Unit
                    Panel.TOOLS -> {
                        LazyVerticalGrid(GridCells.Adaptive(78.dp), contentPadding = PaddingValues(12.dp)) {
                            item { Tool("相册", Icons.Filled.PhotoLibrary, Color(0xFF30939C)) {
                                picker.launch(PickVisualMediaRequest(ActivityResultContracts.PickVisualMedia.ImageOnly))
                            } }
                            item { Tool("拍照", Icons.Filled.PhotoCamera, Color(0xFF7B60C7)) {
                                runCatching {
                                    val dir = File(context.cacheDir, "chat-camera").apply { mkdirs() }
                                    dir.listFiles()?.filter { it.lastModified() < System.currentTimeMillis() - 86_400_000 }
                                        ?.forEach { it.delete() }
                                    val file = File.createTempFile("photo-", ".jpg", dir)
                                    val uri = FileProvider.getUriForFile(context, "${context.packageName}.fileprovider", file)
                                    picture = uri.toString()
                                    camera.launch(uri)
                                }.onFailure { model.notice("暂时无法打开相机") }
                            } }
                            item { Tool("视频", Icons.Filled.Videocam, Color(0xFF467DCE)) {
                                picker.launch(PickVisualMediaRequest(ActivityResultContracts.PickVisualMedia.VideoOnly))
                            } }
                            item { Tool("文件", Icons.Filled.Folder, Color(0xFFD69838)) {
                                files.launch(arrayOf("*/*"))
                            } }
                            if (room == HALL) {
                                item { Tool("红包", Icons.Filled.CardGiftcard, Color(0xFFE35143), onPacket) }
                                item { Tool("提醒", Icons.Filled.AlternateEmail, Color(0xFFAA5A97), onMention) }
                            }
                        }
                    }
                    Panel.EMOJI, Panel.STICKERS -> Column {
                        Row(Modifier.padding(horizontal = 8.dp)) {
                            TextButton(onClick = { switch(Panel.EMOJI) }) { Text("表情",
                                color = if (panel == Panel.EMOJI) colors.primary else colors.onSurfaceVariant) }
                            TextButton(onClick = { switch(Panel.STICKERS) }) { Text("表情包",
                                color = if (panel == Panel.STICKERS) colors.primary else colors.onSurfaceVariant) }
                            Spacer(Modifier.weight(1f))
                            if (panel == Panel.EMOJI) IconButton(enabled = draft.text.isNotEmpty(), onClick = {
                                val text = draft.text
                                if (text.isNotEmpty()) model.edit(room, draft.edit(text.substring(0, text.offsetByCodePoints(text.length, -1))))
                            }) { Icon(Icons.AutoMirrored.Filled.Backspace, "删除") }
                        }
                        if (panel == Panel.STICKERS) StickerPanel(model, room, onDialog)
                        else LazyVerticalGrid(GridCells.Adaptive(48.dp), contentPadding = PaddingValues(horizontal = 6.dp)) {
                            items(emoji) { glyph ->
                                Box(Modifier.height(48.dp).clickable { model.edit(room, draft.edit(draft.text + glyph)) },
                                    contentAlignment = Alignment.Center) { Text(glyph, fontSize = 26.sp) }
                            }
                        }
                    }
                }
            }
        }
    }
}

private val emoji = ("😀 😁 😂 🤣 😅 😊 🥰 😍 😘 😎 🥹 🥺 😏 🫣 😜 🤪 🤔 🫡 😳 😮 😴 🥱 😪 😭 😢 " +
    "😡 😤 😇 😈 💀 🤡 👻 😺 👀 🙈 🐶 🐱 🐰 🌹 💐 ❤️ 🧡 💜 💔 🔥 ✨ 🎉 🎂 🍻 ☕ 🍉 🎮 🧧 👏 " +
    "👍 👎 ✌️ 🤝 🙏 💪 👌 👋 🤗 🤫 🤭 🫶 💯 ✅").split(" ")

@Composable
private fun Tool(title: String, icon: ImageVector, color: Color, action: () -> Unit) {
    Column(Modifier.pressMotion().clip(RoundedCornerShape(16.dp)).clickable(onClick = action).padding(vertical = 10.dp),
        horizontalAlignment = Alignment.CenterHorizontally) {
        Box(Modifier.size(52.dp).background(color.copy(alpha = .13f), RoundedCornerShape(17.dp)), contentAlignment = Alignment.Center) {
            Icon(icon, null, tint = color, modifier = Modifier.size(27.dp))
        }
        Spacer(Modifier.height(6.dp))
        Text(title, fontSize = 13.sp)
    }
}


@Composable
private fun StickerPanel(model: ChatModel, room: String, onDialog: (Boolean) -> Unit) {
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    var rows by remember { mutableStateOf(listOf<Sticker>()) }
    var job by remember { mutableStateOf<Job?>(null) }
    var percent by remember { mutableIntStateOf(0) }
    var loading by remember { mutableStateOf(false) }
    var refresh by remember { mutableIntStateOf(0) }
    var more by remember { mutableStateOf(false) }
    var offset by remember { mutableIntStateOf(0) }
    var sort by remember { mutableStateOf("hot") }
    var selected by remember { mutableStateOf<Sticker?>(null) }
    var error by remember { mutableStateOf("") }
    DisposableEffect(selected) {
        onDialog(selected != null)
        onDispose { onDialog(false) }
    }
    val picker = rememberLauncherForActivityResult(ActivityResultContracts.PickVisualMedia()) { uri ->
        if (uri != null) job = scope.launch {
            percent = 0
            try {
                val source = stageAttachment(context, model.me, uri, true)
                try {
                    val result = model.api.upload(source, true) { value -> scope.launch { percent = value } }
                    val uploaded = Api.decode<Sticker>(result.obj("sticker").toString())
                    rows = listOf(uploaded) + rows.filterNot { it.id == uploaded.id }
                    model.notice("表情已添加，点击可发送")
                } finally { source.file.delete() }
            } catch (e: Exception) {
                ensureActive()
                model.notice(e.message ?: "添加表情失败")
            } finally { job = null }
        }
    }
    LaunchedEffect(refresh, offset, sort) {
        loading = true
        error = ""
        try {
            val response = model.api.get("/api/stickers", mapOf("limit" to "80", "offset" to offset.toString(), "sort" to sort))
            val page = response.objects("stickers").map { Api.decode<Sticker>(it.toString()) }
            rows = if (offset == 0) page else (rows + page).distinctBy { it.id }
            more = rows.size < response.int("total") && page.isNotEmpty()
        } catch (e: Exception) {
            ensureActive()
            error = "加载失败，点此重试"
        } finally { if (isActive) loading = false }
    }
    if (loading) LinearProgressIndicator(Modifier.fillMaxWidth())
    if (error.isNotEmpty()) TextButton(onClick = { refresh++ }) { Text(error) }
    LazyVerticalGrid(GridCells.Adaptive(74.dp), contentPadding = PaddingValues(horizontal = 8.dp)) {
        item {
            Box(Modifier.height(80.dp).clickable {
                if (job != null) job?.cancel()
                else picker.launch(PickVisualMediaRequest(ActivityResultContracts.PickVisualMedia.ImageOnly))
            }, contentAlignment = Alignment.Center) {
                if (job != null) Text("$percent%\n取消", fontSize = 12.sp)
                else Icon(Icons.Filled.AddPhotoAlternate, "添加表情包", tint = MaterialTheme.colorScheme.secondary)
            }
        }
        item {
            TextButton(onClick = { offset = 0; sort = if (sort == "hot") "time" else "hot" },
                modifier = Modifier.height(80.dp)) { Text(if (sort == "hot") "看最新" else "看热门", fontSize = 12.sp) }
        }
        items(rows, key = { it.id }) { sticker ->
            AsyncImage(Api.absolute(sticker.url), sticker.name,
                Modifier.height(80.dp).combinedClickable(
                    onClick = { model.queue.sticker(room, sticker) },
                    onLongClick = if (model.isAdmin) ({ selected = sticker }) else null
                ).padding(5.dp), contentScale = ContentScale.Fit)
        }
        if (more) item {
            TextButton(onClick = { offset += 80 }, enabled = !loading, modifier = Modifier.height(80.dp)) { Text("更多") }
        }
    }
    selected?.let { sticker ->
        AlertDialog(onDismissRequest = { selected = null }, title = { Text("下架该表情包？") },
            text = { Text("下架后所有用户都将无法发送该表情。") },
            dismissButton = { TextButton(onClick = { selected = null }) { Text("取消") } },
            confirmButton = {
                TextButton(onClick = {
                    selected = null
                    scope.launch {
                        try {
                            model.api.deleteSticker(sticker.id)
                            rows = rows.filterNot { it.id == sticker.id }
                        } catch (e: Exception) { ensureActive(); model.notice("下架失败") }
                    }
                }) { Text("下架") }
            })
    }
}
