package com.teatt.pocket.feature.chat

import androidx.compose.foundation.*
import androidx.compose.foundation.layout.*
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.unit.dp
import com.teatt.pocket.data.chat.*
import kotlinx.coroutines.*
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import kotlinx.serialization.json.*

/** Scoped to the signed-in ChatModel; no cached private prompts across accounts. */
internal class PrivateAi(private val api: ChatApi) {
    var data by mutableStateOf<JsonObject?>(null)
        private set
    var enabled by mutableStateOf(false)
        private set
    var error by mutableStateOf("")
        private set
    var writing by mutableStateOf(false)
        private set
    private val serial = Mutex()

    suspend fun refresh() = serial.withLock {
        try {
            val config = api.get("/api/ai/config")
            val settings = api.get("/api/ai/private/settings")
            require("model" in settings && "context" in settings) { "当前网关不支持 AI 私聊设置" }
            enabled = config.yes("enabled")
            data = settings
            error = ""
        } catch (e: Exception) {
            currentCoroutineContext().ensureActive()
            error = e.message ?: "读取 AI 设置失败"
        }
    }

    suspend fun write(path: String, body: JsonObject = buildJsonObject {}): JsonObject {
        check(!writing) { "上一项操作尚未完成" }
        writing = true
        try {
            return serial.withLock {
                val result = api.post("/api/ai/private/$path", body)
                require("context" in result) { "网关没有返回保存结果" }
                error = ""
                data = result
                result
            }
        } finally { writing = false }
    }
}

@Composable
private fun Choice(label: String, value: String, options: List<Pair<String,String>>, enabled: Boolean, changed: (String) -> Unit) {
    var open by remember { mutableStateOf(false) }
    Box {
        OutlinedButton(enabled = enabled, onClick = { open = true }, modifier = Modifier.fillMaxWidth()) {
            Text("$label：" + (options.find { it.first == value }?.second ?: value.ifBlank { "跟随服务器" }))
        }
        DropdownMenu(open, { open = false }, modifier = Modifier.heightIn(max = 280.dp)) {
            options.forEach { (id, name) ->
                DropdownMenuItem(text = { Text(name) }, onClick = { changed(id); open = false })
            }
        }
    }
}

@Composable
internal fun PrivateAiDialog(model: ChatModel, close: () -> Unit) {
    val state = model.ai
    var sequence by remember { mutableIntStateOf(0) }
    var clear by remember { mutableStateOf(false) }
    var discard by remember { mutableStateOf(false) }
    var loading by remember { mutableStateOf(true) }
    var feedback by remember { mutableStateOf("") }
    val scope = rememberCoroutineScope()
    val settings = state.data
    var prompt by remember(settings?.str("globalPrompt")) { mutableStateOf(settings?.str("globalPrompt").orEmpty()) }
    var selected by remember(settings?.str("model")) { mutableStateOf(settings?.str("model").orEmpty()) }
    var effort by remember(settings?.str("reasoningEffort")) { mutableStateOf(settings?.str("reasoningEffort").orEmpty()) }
    var quiz by remember(settings?.yes("quizMode")) { mutableStateOf(settings?.yes("quizMode") == true) }
    val dirty = settings != null && (prompt != settings.str("globalPrompt") || selected != settings.str("model") ||
        effort != settings.str("reasoningEffort") || quiz != settings.yes("quizMode"))
    fun back() { if (!state.writing) { if (dirty) discard = true else close() } }
    LaunchedEffect(model, sequence) {
        loading = true
        try { state.refresh() } finally { loading = false }
    }
    fun action(path: String, payload: JsonObject = buildJsonObject {}) {
        if (state.writing || loading) return
        feedback = ""
        scope.launch {
            try {
                val result = state.write(path, payload)
                feedback = when (path) {
                    "clear" -> "上下文已清除，聊天记录保留"
                    "compress" -> result.str("message").ifBlank { "压缩完成：${result.long("beforeTokens")} → ${result.long("afterTokens")} tokens" }
                    else -> "已保存到账号"
                }
            } catch (e: Exception) { ensureActive(); feedback = e.message ?: "操作失败，请重试" }
        }
    }
    FullDialog(::back) {
        Header("AI 私聊设置", ::back)
        Column(Modifier.fillMaxWidth().verticalScroll(rememberScrollState()).padding(16.dp),
            verticalArrangement = Arrangement.spacedBy(10.dp)) {
            if (loading || state.writing) LinearProgressIndicator(Modifier.fillMaxWidth())
            if (state.error.isNotBlank()) {
                Text(state.error, color = MaterialTheme.colorScheme.error)
                TextButton(enabled = !loading && !state.writing, onClick = { sequence++ }) { Text("重新读取") }
            }
            if (settings != null) {
                if (!state.enabled) Text("服务端暂未启用 AI 回复")
                Text("设置保存后在同一账号的设备间共享。刷题在当前私聊进行，可发送文字题目或题图。")
                Choice("模型", selected, listOf("" to "跟随服务器") + settings.objects("models").map { it.str("id") to it.str("id") }, !state.writing && !loading) { selected = it }
                Choice("思考强度", effort, settings.objects("efforts").map { it.str("value") to it.str("label") }, !state.writing && !loading) { effort = it }
                Text("实际生效：${settings.str("effectiveModel").ifBlank { "默认模型" }} · ${settings.str("effectiveEffort").ifBlank { "默认强度" }}",
                    style = MaterialTheme.typography.bodySmall)
                OutlinedTextField(prompt, { if (it.codePointCount(0,it.length) <= 2000) prompt = it }, Modifier.fillMaxWidth(),
                    label = { Text("个人提示词（最多 2000 字）") }, maxLines = 7, enabled = !state.writing)
                Row(verticalAlignment = Alignment.CenterVertically) {
                    Text(if (settings.yes("quizEnabled") && state.enabled) "私聊刷题模式" else "刷题模式（服务端未启用）", Modifier.weight(1f))
                    Switch(quiz, { quiz = it }, modifier = Modifier.testTag("quiz-toggle"), enabled = !state.writing && settings.yes("quizEnabled") && state.enabled)
                }
                Button(enabled = dirty && !state.writing && !loading && state.error.isBlank(), onClick = {
                    action("settings", buildJsonObject {
                        // Send only changed fields, so unrelated preferences edited on another device survive.
                        if (prompt != settings.str("globalPrompt")) put("globalPrompt", prompt)
                        if (selected != settings.str("model")) put("model", selected)
                        if (effort != settings.str("reasoningEffort")) put("reasoningEffort", effort)
                        if (quiz != settings.yes("quizMode")) put("quizMode", quiz)
                    })
                }) { Text("保存设置") }
                HorizontalDivider()
                val ctx = settings.obj("context")
                Text("上下文：${ctx.long("tokens")} / ${ctx.long("limit")} tokens · ${ctx.int("msgCount")} 条消息")
                if (ctx.yes("hasSummary")) Text(ctx.str("summaryPreview"), maxLines = 4)
                Row {
                    TextButton(enabled = !dirty && !state.writing && !loading && state.error.isBlank(), onClick = { action("compress") }) { Text("压缩上下文") }
                    TextButton(enabled = !dirty && !state.writing && !loading && state.error.isBlank(), onClick = { clear = true }) { Text("清除上下文") }
                }
                if (feedback.isNotBlank()) Text(feedback)
            }
        }
        if (clear || discard) AlertDialog(onDismissRequest = { clear = false; discard = false },
            title = { Text(if (clear) "清除 AI 上下文？" else "放弃未保存的设置？") },
            text = { Text(if (clear) "以后回复不再使用此前的对话与摘要。聊天记录不会被删除。" else "当前修改还没有保存到账号。") },
            confirmButton = { TextButton(onClick = { if (clear) { clear = false; action("clear") } else close() }) { Text(if (clear) "确认清除" else "放弃修改") } },
            dismissButton = { TextButton(onClick = { clear = false; discard = false }) { Text("取消") } })
    }
}
