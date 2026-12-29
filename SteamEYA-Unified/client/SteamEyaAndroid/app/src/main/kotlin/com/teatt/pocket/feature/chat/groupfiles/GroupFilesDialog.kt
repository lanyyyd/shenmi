package com.teatt.pocket.feature.chat.groupfiles

import android.content.ContentResolver
import android.net.Uri
import android.provider.DocumentsContract
import android.provider.OpenableColumns
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.*
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.*
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import com.teatt.pocket.core.SessionState
import com.teatt.pocket.data.chat.chatFileName
import com.teatt.pocket.data.chat.groupfiles.*
import com.teatt.pocket.feature.chat.FullDialog
import com.teatt.pocket.feature.chat.Header
import com.teatt.pocket.feature.chat.fileSize
import com.teatt.pocket.feature.chat.timeLabel
import kotlinx.coroutines.*
import java.io.InputStream

private data class SourceInfo(val uri: Uri, val name: String, val bytes: Long?)
private fun ContentResolver.openSource(uri: Uri): InputStream =
    requireNotNull(openInputStream(uri)) { "无法读取所选文件，请重新选择" }

private suspend fun ContentResolver.describe(uri: Uri): SourceInfo = withContext(Dispatchers.IO) {
    var name = "群文件"
    var bytes: Long? = null
    query(uri, arrayOf(OpenableColumns.DISPLAY_NAME, OpenableColumns.SIZE), null, null, null)?.use { c ->
        if (c.moveToFirst()) {
            c.getColumnIndex(OpenableColumns.DISPLAY_NAME).takeIf { it >= 0 && !c.isNull(it) }
                ?.let { name = chatFileName(c.getString(it)) }
            c.getColumnIndex(OpenableColumns.SIZE).takeIf { it >= 0 && !c.isNull(it) }
                ?.let { bytes = c.getLong(it).takeIf { n -> n >= 0 } }
        }
    }
    bytes?.let(::validateGroupSize)
    SourceInfo(uri, name, bytes)
}

// 云端文档提供者有时不公开长度。先在本机流式计数，再重新打开，不缓存整份文件。
private suspend fun ContentResolver.measure(uri: Uri): Long = withContext(Dispatchers.IO) {
    openSource(uri).use { input ->
        val buf = ByteArray(64 * 1024)
        var size = 0L
        while (true) {
            ensureActive()
            val n = runInterruptible { input.read(buf) }
            if (n < 0) break
            require(n > 0) { "无法读取文件" }
            size += n
            require(size <= GROUP_MAX_BYTES) { "单个群文件不能超过 2 GiB" }
        }
        validateGroupSize(size)
        size
    }
}

/** 页面和传输绑定同一个账号。离开页面主动确认中断；切号不会把文件发到新账号。 */
@Composable
internal fun GroupFilesDialog(session: SessionState, apiOverride: GroupFilesApi? = null, close: () -> Unit) {
    key(session.userId, session.token) {
        val api = remember(session.userId, session.token, apiOverride) { apiOverride ?: GroupFilesApi(session) }
        GroupFilesPane(api, close)
    }
}

@Composable
private fun GroupFilesPane(api: GroupFilesApi, close: () -> Unit) {
    val resolver = LocalContext.current.contentResolver
    val scope = rememberCoroutineScope()
    var query by remember { mutableStateOf("") }
    var generation by remember { mutableIntStateOf(0) }
    var offset by remember { mutableIntStateOf(0) }
    var next by remember { mutableIntStateOf(0) }
    var more by remember { mutableStateOf(false) }
    var rows by remember { mutableStateOf(emptyList<GroupFile>()) }
    var loading by remember { mutableStateOf(true) }
    var listError by remember { mutableStateOf("") }
    var message by remember { mutableStateOf("") }
    var chosen by remember { mutableStateOf<SourceInfo?>(null) }
    var downloadTarget by remember { mutableStateOf<GroupFile?>(null) }
    var removeTarget by remember { mutableStateOf<GroupFile?>(null) }
    var job by remember { mutableStateOf<Job?>(null) }
    var status by remember { mutableStateOf("") }
    var done by remember { mutableLongStateOf(0) }
    var total by remember { mutableLongStateOf(0) }
    var confirmExit by remember { mutableStateOf(false) }
    fun refresh() { offset = 0; generation++ }
    fun exit() { if (job != null) confirmExit = true else close() }
    fun transfer(label: String, block: suspend () -> String) {
        if (job != null) return
        status = label; done = 0; total = 0; message = ""
        job = scope.launch(start = CoroutineStart.LAZY) {
            try {
                message = block()
                refresh()
            } catch (cancel: CancellationException) {
                message = "已停止本机传输。可刷新列表确认状态。"
                throw cancel
            } catch (e: Exception) {
                message = e.localizedMessage?.takeIf { !it.contains("://") } ?: "操作未完成，请重试"
            } finally { job = null; status = "" }
        }
        job?.start()
    }
    LaunchedEffect(api, query, offset, generation) {
        loading = true; listError = ""
        try {
            if (offset == 0 && query.isNotEmpty()) delay(250)
            val page = api.page(query, offset)
            ensureActive()
            rows = (if (offset == 0) page.files else rows + page.files).distinctBy { it.id }
            more = page.hasMore; next = page.nextOffset
        } catch (cancel: CancellationException) { throw cancel }
        catch (e: Exception) {
            listError = e.localizedMessage?.takeIf { !it.contains("://") } ?: "列表加载失败"
        } finally { if (isActive) loading = false }
    }

    val uploadPicker = rememberLauncherForActivityResult(ActivityResultContracts.OpenDocument()) { uri ->
        if (uri != null && job == null) transfer("读取文件信息…") {
            chosen = resolver.describe(uri)
            ""
        }
    }
    val savePicker = rememberLauncherForActivityResult(ActivityResultContracts.CreateDocument("application/octet-stream")) { uri ->
        val item = downloadTarget
        downloadTarget = null
        if (uri != null && item != null && job == null) transfer("正在保存：${item.name}") {
            var success = false
            try {
                api.download(item, open = { requireNotNull(resolver.openOutputStream(uri, "wt")) { "无法写入所选位置" } }) { n, s ->
                    done = n; total = s
                }
                success = true
                "已保存：${item.name}"
            } finally {
                // ACTION_CREATE_DOCUMENT 新建的目标：取消/失败时尽力清理，避免残片被误当成成品。
                if (!success) withContext(NonCancellable + Dispatchers.IO) {
                    runCatching { DocumentsContract.deleteDocument(resolver, uri) }
                }
            }
        }
    }
    FullDialog(::exit) {
        Header("群文件", ::exit, "大厅成员共享 · 单个最多 2 GiB") {
            IconButton(onClick = { refresh() }, enabled = !loading) { Icon(Icons.Filled.Refresh, "刷新群文件") }
        }
        Row(Modifier.fillMaxWidth().padding(10.dp), verticalAlignment = Alignment.CenterVertically) {
            OutlinedTextField(value = query, onValueChange = {
                query = it; offset = 0; rows = emptyList(); more = false; listError = ""
            }, modifier = Modifier.weight(1f), label = { Text("按文件名搜索") }, singleLine = true)
            Spacer(Modifier.width(8.dp))
            Button(onClick = { uploadPicker.launch(arrayOf("*/*")) }, enabled = job == null) { Text("上传") }
        }
        if (job != null) Column(Modifier.fillMaxWidth().padding(horizontal = 12.dp)) {
            Row(verticalAlignment = Alignment.CenterVertically) {
                Text(status, Modifier.weight(1f), maxLines = 2, overflow = TextOverflow.Ellipsis)
                TextButton(onClick = { job?.cancel() }) { Text("停止") }
            }
            if (total > 0) {
                LinearProgressIndicator(progress = { (done.toDouble()/total).toFloat().coerceIn(0f, 1f) },
                    modifier = Modifier.fillMaxWidth())
                Text("${fileSize(done)} / ${fileSize(total)}", style = MaterialTheme.typography.bodySmall)
            } else LinearProgressIndicator(Modifier.fillMaxWidth())
        }
        if (message.isNotEmpty()) Text(message, Modifier.padding(horizontal = 12.dp, vertical = 4.dp),
            style = MaterialTheme.typography.bodySmall)
        if (listError.isNotEmpty()) Row(Modifier.fillMaxWidth().padding(horizontal = 12.dp), verticalAlignment = Alignment.CenterVertically) {
            Text(listError, Modifier.weight(1f), color = MaterialTheme.colorScheme.error)
            TextButton(onClick = { generation++ }) { Text("重试") }
        }
        if (loading) LinearProgressIndicator(Modifier.fillMaxWidth())
        if (!loading && listError.isEmpty() && rows.isEmpty()) Text(
            if (query.isBlank()) "大厅还没有群文件，可以上传第一份。" else "没有找到匹配的文件。",
            Modifier.padding(16.dp))
        LazyColumn(Modifier.weight(1f).fillMaxWidth(), contentPadding = PaddingValues(horizontal = 12.dp)) {
            items(rows, key = { it.id }) { file ->
                Column(Modifier.fillMaxWidth().padding(vertical = 8.dp)) {
                    Text(file.name, maxLines = 2, overflow = TextOverflow.Ellipsis, style = MaterialTheme.typography.titleMedium)
                    Text("${fileSize(file.size)} · ${file.uploaderName} · ${timeLabel(file.createdAt)} · ${file.downloads} 次下载",
                        style = MaterialTheme.typography.bodySmall, maxLines = 2, overflow = TextOverflow.Ellipsis)
                    Row {
                        TextButton(onClick = {
                            downloadTarget = file; savePicker.launch(file.name)
                        }, enabled = job == null) { Text("另存为") }
                        if (file.canDelete) TextButton(onClick = { removeTarget = file }, enabled = job == null) { Text("删除") }
                    }
                }
                HorizontalDivider()
            }
            if (more && !loading && listError.isEmpty()) item {
                TextButton(onClick = { offset = next }, modifier = Modifier.fillMaxWidth()) { Text("加载更多") }
            }
        }
    }
    chosen?.let { source ->
        AlertDialog(onDismissRequest = { chosen = null }, title = { Text("上传到大厅群文件？") },
            text = { Text("${source.name}（${source.bytes?.let(::fileSize) ?: "将先读取文件大小"}）\n大厅成员都能看到它；下载链接被转发后，持链接者也能下载。") },
            confirmButton = { TextButton(onClick = {
                chosen = null
                transfer("正在上传：${source.name}") {
                    val size = source.bytes ?: resolver.measure(source.uri)
                    api.upload(source.name, size, { resolver.openSource(source.uri) }) { n, s ->
                        done = n; total = s
                        if (n == s) status = "等待服务器合并确认…"
                    }
                    "已上传：${source.name}"
                }
            }) { Text("确认上传") } }, dismissButton = { TextButton(onClick = { chosen = null }) { Text("取消") } })
    }
    removeTarget?.let { item ->
        AlertDialog(onDismissRequest = { removeTarget = null }, title = { Text("删除群文件？") },
            text = { Text("删除「${item.name}」后，所有人都不能再从群文件库下载。") },
            confirmButton = { TextButton(onClick = {
                removeTarget = null
                transfer("正在删除…") { api.delete(item); "已删除：${item.name}" }
            }) { Text("确认删除") } }, dismissButton = { TextButton(onClick = { removeTarget = null }) { Text("取消") } })
    }
    if (confirmExit) AlertDialog(onDismissRequest = { confirmExit = false }, title = { Text("停止并离开？") },
        text = { Text("当前操作会被中止。在服务器合并文件期间离开，请下次打开群文件时先确认是否已上传。") },
        confirmButton = { TextButton(onClick = { job?.cancel(); close() }) { Text("停止并离开") } },
        dismissButton = { TextButton(onClick = { confirmExit = false }) { Text("继续等待") } })
}
