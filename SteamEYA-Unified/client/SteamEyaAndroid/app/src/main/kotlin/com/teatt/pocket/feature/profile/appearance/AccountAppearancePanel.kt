package com.teatt.pocket.feature.profile.appearance

import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.unit.dp
import coil3.compose.AsyncImage
import com.teatt.pocket.core.Session
import com.teatt.pocket.data.*
import com.teatt.pocket.ui.motion.*
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.launch

/** A statically flattened JPEG only, not an animated/video drawable. No frame loop or live blur. */
@Composable
internal fun AccountChatWallpaper(modifier: Modifier = Modifier) {
    val appearance = LocalMotion.current.prefs
    val session by Session.state.collectAsState()
    if (!appearance.wallVisible || appearance.saver || session.userId <= 0) return
    val ctx = LocalContext.current
    val file = remember(ctx, session.userId, appearance.wallFile) { accountImage(ctx, session.userId, appearance.wallFile)?.takeIf { it.isFile } }
    if (file != null) AsyncImage(model = file, contentDescription = null, modifier = modifier,
        contentScale = ContentScale.Crop, alpha = appearance.wallAlpha.coerceIn(.1f,.9f))
}

private enum class Push(val title: String, val note: String) {
    COLORS("推送本机配色到账号？", "同一账号的其他客户端，下次拉取时会使用本机的主题色与明暗模式。不更改壁纸或动效。"),
    WALL("替换账户壁纸？", "会上传本机选中的静态图片，替换该账号原有的背景文件（含视频），并启用当前透明度。其他设备可拉取此更改。"),
    HIDE("停用账户壁纸？", "同账号的其他设备拉取后将隐藏背景，但保留账户上的文件。本机显示可单独设置。"),
    DELETE("删除账户壁纸文件？", "将永久删除该账号云端的背景图片或视频。已保存到本机的副本不会删除。此操作不能撤销。")
}

@Composable
internal fun AccountAppearancePanel() {
    val session by Session.state.collectAsState()
    if (!session.loggedIn) return
    key(session.userId, session.token) { Panel(session.userId, session.token) }
}

@Composable
private fun Panel(uid: Int, token: String) {
    val ctx = LocalContext.current.applicationContext
    val current by rememberUpdatedState(LocalMotion.current.prefs)
    val applyLocal = LocalApply.current
    var cloud by remember { mutableStateOf<RemoteAppearance?>(null) }
    var gallery by remember { mutableStateOf<List<GalleryImage>?>(null) }
    var feedback by remember { mutableStateOf("") }
    var busy by remember { mutableStateOf(false) }
    var confirm by remember { mutableStateOf<Push?>(null) }
    val scope = rememberCoroutineScope()
    fun verify() { check(Session.state.value.let { it.token == token && it.userId == uid }) { "账号已切换" } }
    fun adopt(next: Appearance) {
        verify()
        val old = current.wallFile
        applyLocal(next)
        if (old.isNotEmpty() && next.wallFile != old) accountImage(ctx, uid, old)?.delete()
    }
    fun run(label: String, block: suspend () -> String) {
        if (busy) return
        busy = true; feedback = label
        scope.launch {
            try { feedback = block() }
            catch (e: CancellationException) { throw e }
            catch (e: Exception) { feedback = e.message ?: "未完成，请重试" }
            finally { busy = false }
        }
    }
    suspend fun refresh(): RemoteAppearance = AccountAppearanceApi.fetch(token).also { verify(); cloud = it }
    LaunchedEffect(uid, token) {
        try { refresh() } catch (e: CancellationException) { throw e }
        catch (e: Exception) { feedback = e.message ?: "账户设置暂不可用，本机设置仍可使用" }
    }
    val picker = rememberLauncherForActivityResult(ActivityResultContracts.OpenDocument()) { uri ->
        if (uri != null) run("正在处理图片…") {
            val file = AccountAppearanceApi.importUri(ctx, uid, token, uri)
            adopt(current.copy(wallFile = file, wallVisible = true, wallSourceSha = ""))
            "已在本机使用，未上传到账户。"
        }
    }

    Text("本机聊天壁纸", style = MaterialTheme.typography.titleMedium)
    Text("图片只显示在消息列表背后。动图只取静态帧，低性能模式下暂停显示；不影响输入区和会话列表。")
    val local = accountImage(ctx, uid, current.wallFile)?.takeIf { it.isFile }
    if (local != null) {
        AsyncImage(local, "本机壁纸预览", Modifier.fillMaxWidth().height(136.dp).clip(RoundedCornerShape(14.dp)), contentScale = ContentScale.Crop)
        Row(verticalAlignment = Alignment.CenterVertically) {
            Text("本机显示壁纸", Modifier.weight(1f))
            Switch(current.wallVisible, { adopt(current.copy(wallVisible = it)) }, enabled = !busy)
        }
        var alpha by remember(current.wallAlpha) { mutableFloatStateOf(current.wallAlpha) }
        Text("壁纸不透明度：${(alpha * 100).toInt()}%")
        Slider(alpha, { alpha = it }, enabled = !busy, valueRange = .1f.. .9f,
            onValueChangeFinished = { adopt(current.copy(wallAlpha = alpha)) })
        TextButton(onClick = { adopt(current.copy(wallFile = "", wallVisible = false, wallSourceSha = "")); feedback = "已移除本机壁纸，不影响账户。" }, enabled = !busy) { Text("移除本机壁纸") }
    }
    OutlinedButton(onClick = { picker.launch(arrayOf("image/*")) }, enabled = !busy) { Text("从设备选图片") }
    OutlinedButton(onClick = { run("正在加载壁纸库…") {
        gallery = AccountAppearanceApi.list(token); "选择图片后仅在本机应用，不会上传。"
    } }, enabled = !busy) { Text("从站内壁纸库选择") }
    HorizontalDivider()
    Text("与账户按需同步", style = MaterialTheme.typography.titleMedium)
    Text("打开本页只查看账户状态，不会自动上传、覆盖本机或其他设备。刷新率、触觉和动效始终留在本机。")
    val remote = cloud
    Text(when {
        remote == null -> "尚未获取账户设置"
        remote.settings.isEmpty() -> "账户还没有保存外观"
        else -> "账户壁纸：" + if (remote.enabled && remote.imagePath.isNotBlank()) "已启用" else "未启用"
    }, style = MaterialTheme.typography.bodySmall)
    OutlinedButton(onClick = { run("正在刷新…") { refresh(); "账户状态已刷新，本机外观未更改。" } }, enabled = !busy) { Text("刷新账户状态") }
    Button(onClick = { run("正在拉取账户外观…") {
        val latest = refresh()
        if (latest.settings.isEmpty()) return@run "账户还没有外观，本机未改动。"
        val path = latest.imagePath
        val unsupported = latest.enabled && path.isNotEmpty() && !imageAsset(path, "backgrounds")
        val newFile = if (latest.enabled && path.isNotBlank() && !unsupported) {
            if (latest.imageSha.isNotBlank() && current.wallSourceSha == latest.imageSha && local != null) current.wallFile
            else AccountAppearanceApi.importRemote(ctx, uid, token, path, "backgrounds", latest.imageSha)
        } else current.wallFile
        adopt(latest.applyTheme(current).copy(wallFile = newFile, wallVisible = latest.enabled && !unsupported && path.isNotBlank(),
            wallAlpha = latest.opacity, wallSourceSha = if (latest.enabled && !unsupported && path.isNotBlank()) latest.imageSha else current.wallSourceSha))
        if (unsupported) "已同步配色；账户背景是非图片格式，安卓聊天不播放该背景。"
        else "本机已应用账户外观，设备动效未改动。"
    } }, enabled = !busy && remote != null) { Text("拉取并应用账户外观") }
    OutlinedButton(onClick = { confirm = Push.COLORS }, enabled = !busy && remote != null) { Text("仅推送本机配色") }
    OutlinedButton(onClick = { confirm = Push.WALL }, enabled = !busy && remote != null && local != null) { Text("上传本机壁纸并启用") }
    if (remote?.enabled == true) OutlinedButton(onClick = { confirm = Push.HIDE }, enabled = !busy) { Text("停用账户壁纸（保留文件）") }
    if (!remote?.imagePath.isNullOrBlank()) TextButton(onClick = { confirm = Push.DELETE }, enabled = !busy) { Text("删除账户壁纸文件", color = MaterialTheme.colorScheme.error) }
    if (busy) LinearProgressIndicator(Modifier.fillMaxWidth())
    if (feedback.isNotBlank()) Text(feedback, color = MaterialTheme.colorScheme.primary)
    confirm?.let { action ->
        AlertDialog(onDismissRequest = { confirm = null }, title = { Text(action.title) }, text = { Text(action.note) },
            dismissButton = { TextButton(onClick = { confirm = null }) { Text("取消") } },
            confirmButton = { TextButton(onClick = {
                confirm = null
                run("正在同步…") {
                    val seen = requireNotNull(cloud)
                    when (action) {
                        Push.COLORS -> AccountAppearanceApi.save(token, seen, value = current)
                        Push.WALL -> AccountAppearanceApi.publishImage(ctx, token, uid, current, seen)
                        Push.HIDE -> AccountAppearanceApi.save(token, seen, enabled = false)
                        Push.DELETE -> AccountAppearanceApi.deleteImage(token, seen)
                    }
                    try { refresh(); "已更新账户，同账号的其他客户端可拉取。" }
                    catch (e: CancellationException) { throw e }
                    catch (_: Exception) { cloud = null; "更改已提交，暂未能刷新账户状态。" }
                }
            }) { Text("确认") } })
    }
    gallery?.let { items ->
        AlertDialog(onDismissRequest = { gallery = null }, title = { Text("站内静态壁纸") },
            text = {
                if (items.isEmpty()) Text("暂无可用图片")
                else LazyColumn(Modifier.fillMaxWidth().heightIn(max = 380.dp)) {
                    items(items, key = { it.path }) { item ->
                        TextButton(onClick = {
                            gallery = null
                            run("正在应用壁纸…") {
                                val file = AccountAppearanceApi.importRemote(ctx, uid, token, item.path, "wallpapers")
                                adopt(current.copy(wallFile = file, wallVisible = true, wallSourceSha = ""))
                                "已在本机使用。需要跨设备时可选择上传。"
                            }
                        }) { Text(item.title.ifBlank { item.path.substringAfterLast('/') }) }
                    }
                }
            }, confirmButton = { TextButton(onClick = { gallery = null }) { Text("关闭") } })
    }
}
