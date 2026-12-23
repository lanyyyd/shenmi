package com.teatt.pocket.feature.chat

import com.teatt.pocket.ui.motion.*
import androidx.activity.compose.BackHandler
import androidx.compose.animation.*
import androidx.compose.animation.core.*
import androidx.compose.ui.draw.drawBehind
import androidx.compose.foundation.gestures.*
import androidx.compose.ui.semantics.paneTitle
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.input.pointer.positionChanged
import kotlin.math.abs
import androidx.compose.foundation.*
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.*
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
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
import android.content.Intent
import android.net.Uri
import android.webkit.MimeTypeMap
import android.widget.MediaController
import android.widget.VideoView
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.gestures.detectTapGestures
import androidx.compose.foundation.gestures.detectTransformGestures
import androidx.compose.ui.draw.clipToBounds
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.viewinterop.AndroidView
import androidx.core.net.toUri
import kotlinx.coroutines.Job
import kotlinx.coroutines.isActive

internal data class PhotoTransition(val scope: SharedTransitionScope, val key: String?)
internal val LocalPhotos = compositionLocalOf<PhotoTransition?> { null }

@Composable
internal fun Modifier.photoLink(message: ChatMessage, full: Boolean): Modifier {
    val host = LocalPhotos.current ?: return this
    val prefs = LocalMotion.current
    if (!prefs.full || !prefs.prefs.media || message.id == 0L) return this
    return with(host.scope) {
        this@photoLink.sharedElementWithCallerManagedVisibility(
            rememberSharedContentState("photo-${message.key}"),
            (host.key == message.key) == full,
            boundsTransform = BoundsTransform { _, _ -> tween(300) }
        )
    }
}

@Composable
internal fun MediaDialog(model: ChatModel, item: ChatMessage, close: () -> Unit) {
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    val name = chatFileName(item.fileName.ifBlank { "附件-${item.id}" })
    val mime = MimeTypeMap.getSingleton().getMimeTypeFromExtension(name.substringAfterLast('.').lowercase())
        ?: "application/octet-stream"
    var job by remember { mutableStateOf<Job?>(null) }
    var info by remember { mutableStateOf("") }
    var percent by remember { mutableIntStateOf(0) }
    var saved by remember { mutableStateOf<Uri?>(null) }
    val create = rememberLauncherForActivityResult(ActivityResultContracts.CreateDocument(mime)) { destination ->
        if (destination != null) job = scope.launch {
            percent = 0
            info = ""
            try {
                model.api.download(context, item.filePath, destination) { step ->
                    scope.launch { percent = step }
                }
                saved = destination
                info = "已保存"
            } catch (e: Exception) {
                info = if (isActive) "文件保存失败，点右上角重试" else "下载已取消"
            } finally { job = null }
        }
    }
    if (item.id > 0 && item.id in model.tombstones) {
        LaunchedEffect(Unit) { close() }
        return
    }
    val embedded = LocalPhotos.current != null && item.kind in listOf("image", "sticker")
    val motion = LocalMotion.current
    var drag by remember { mutableFloatStateOf(0f) }
    var touching by remember { mutableStateOf(false) }
    val offset by animateFloatAsState(drag, if (touching) snap() else tween(motion.ms(180)), label = "photoDrag")
    val frame: @Composable (@Composable ColumnScope.() -> Unit) -> Unit = { content ->
        if (!embedded) FullDialog(close, fromCard = motion.prefs.media, content = content)
        else {
            BackHandler { close() }
            Box(Modifier.fillMaxSize().pointerInput(Unit) { detectTapGestures {} }
                .semantics { paneTitle = "图片预览" }.drawBehind {
                    val dim = (1f - offset / size.height.coerceAtLeast(1f)).coerceIn(.28f, 1f)
                    drawRect(Color.Black.copy(alpha = dim))
                }) {
                CompositionLocalProvider(LocalContentColor provides Color.White) {
                    Column(Modifier.fillMaxSize().safeDrawingPadding(), content = content)
                }
            }
        }
    }
    frame {
        Header(name, close, if (item.fileSize > 0) fileSize(item.fileSize) else "") {
            IconButton(onClick = { create.launch(name) }, enabled = job == null) { Icon(Icons.Filled.Download, "另存为") }
        }
        val url = Api.absolute(item.filePath)
        Box(Modifier.weight(1f).fillMaxWidth(), contentAlignment = Alignment.Center) {
            when (item.kind) {
                "image", "sticker" -> {
                    var scale by remember { mutableFloatStateOf(1f) }
                    var position by remember { mutableStateOf(Offset.Zero) }
                    var loading by remember { mutableStateOf(true) }
                    var failed by remember { mutableStateOf(false) }
                    if (loading) CircularProgressIndicator()
                    if (failed) EmptyState("无法预览，可尝试保存原图", Icons.Filled.BrokenImage)
                    val animatedScale by animateFloatAsState(scale, if (touching || !motion.prefs.media)
                        snap() else tween(motion.ms(235)), label = "photoZoom")
                    AsyncImage(url, name, Modifier.fillMaxSize().clipToBounds().pointerInput(item.key, embedded) {
                        awaitEachGesture {
                            awaitFirstDown(requireUnconsumed = false)
                            var moved = false
                            var dy = 0f
                            var total = Offset.Zero
                            var magnify = 1f
                            var pinching = false
                            touching = true
                            try {
                                do {
                                    val event = awaitPointerEvent()
                                    val zoom = event.calculateZoom()
                                    val pan = event.calculatePan()
                                    pinching = pinching || event.changes.size > 1
                                    total += pan
                                    magnify *= zoom
                                    if (!moved && (total.getDistance() > viewConfiguration.touchSlop ||
                                            abs(magnify - 1) > .015f)) moved = true
                                    if (moved) {
                                        scale = (scale * zoom).coerceIn(1f, 6f)
                                        val limitX = size.width * (scale - 1) / 2
                                        val limitY = size.height * (scale - 1) / 2
                                        position = Offset((position.x + pan.x).coerceIn(-limitX, limitX),
                                            (position.y + pan.y).coerceIn(-limitY, limitY))
                                        if (embedded && !pinching && scale == 1f) {
                                            dy = (dy + pan.y).coerceAtLeast(0f)
                                            drag = dy
                                        }
                                        event.changes.forEach { if (it.positionChanged()) it.consume() }
                                    }
                                } while (event.changes.any { it.pressed })
                                if (!pinching && dy > size.height * .17f) close()
                            } finally {
                                touching = false
                                drag = 0f
                            }
                        }
                    }.pointerInput(item.key) {
                        detectTapGestures(onDoubleTap = {
                            scale = if (scale > 1f) 1f else 2.5f
                            position = Offset.Zero
                        })
                    }.photoLink(item, true).graphicsLayer {
                        val shrink = (offset / size.height.coerceAtLeast(1f)).coerceIn(0f, .4f)
                        scaleX = animatedScale * (1f - shrink)
                        scaleY = scaleX
                        translationX = position.x
                        translationY = position.y + offset
                    }, contentScale = ContentScale.Fit, onSuccess = { loading = false },
                        onError = { loading = false; failed = true })
                }
                "video" -> {
                    var failed by remember { mutableStateOf(false) }
                    if (failed) EmptyState("系统暂不支持播放此视频，可另存后打开", Icons.Filled.VideocamOff)
                    else AndroidView(
                        factory = { ctx ->
                            VideoView(ctx).apply {
                                val controls = MediaController(ctx).also { it.setAnchorView(this) }
                                setMediaController(controls)
                                setOnErrorListener { _, _, _ -> failed = true; true }
                                setVideoURI(url?.toUri())
                                setOnPreparedListener { start(); controls.show(2500) }
                            }
                        }, modifier = Modifier.fillMaxWidth().wrapContentHeight(),
                        onRelease = { it.stopPlayback() }
                    )
                }
                else -> Column(horizontalAlignment = Alignment.CenterHorizontally) {
                    EmptyState(name, Icons.AutoMirrored.Filled.InsertDriveFile)
                    Button(enabled = job == null, onClick = { create.launch(name) }) { Text("保存文件") }
                }
            }
        }
        if (job != null) {
            val fraction by smoothProgress(percent / 100f)
            LinearProgressIndicator(progress = { fraction }, modifier = Modifier.fillMaxWidth())
            TextButton(onClick = { job?.cancel() }, modifier = Modifier.fillMaxWidth()) {
                Text("正在保存 $percent% · 取消")
            }
        }
        if (info.isNotEmpty()) Text(info, Modifier.align(Alignment.CenterHorizontally).padding(12.dp))
        saved?.let { uri ->
            TextButton(modifier = Modifier.fillMaxWidth().arrive(), onClick = {
                val intent = Intent(Intent.ACTION_VIEW).setDataAndType(uri, mime)
                    .addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION)
                runCatching { context.startActivity(Intent.createChooser(intent, "打开文件")) }
                    .onFailure { info = "没有找到能打开此文件的应用" }
            }) { Icon(Icons.Filled.CheckCircle, "保存成功"); Text("用其他应用打开") }
        }
    }
}
