package com.teatt.pocket.feature.profile

import androidx.activity.compose.BackHandler
import androidx.compose.animation.*
import androidx.compose.animation.core.tween
import androidx.compose.foundation.*
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.selection.selectable
import androidx.compose.foundation.selection.toggleable
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.*
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.luminance
import androidx.compose.ui.semantics.*
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import com.teatt.pocket.feature.chat.Header
import com.teatt.pocket.feature.chat.ActionRow
import com.teatt.pocket.ui.motion.*
import com.teatt.pocket.ui.palette

private val swatches = linkedMapOf(Rose to "蔷薇粉", 0x8054DD to "紫藤", 0x3568D4 to "晴空",
    0x008B82 to "青竹", 0x367B45 to "松林", 0xDA6126 to "日落")
internal fun hex(value: Int) = "#%06X".format(value and 0xffffff)
internal fun parseHex(value: String) = value.trim().removePrefix("#")
    .takeIf { it.matches(Regex("[0-9a-fA-F]{6}")) }?.toInt(16)

@Composable
internal fun AppearanceScreen(colorOnly: Boolean, close: () -> Unit) {
    val m = LocalMotion.current
    val v = m.prefs
    val save = LocalApply.current
    var page by rememberSaveable { mutableIntStateOf(if (colorOnly) 2 else 0) }
    var reset by remember { mutableStateOf(false) }
    fun back() { if (colorOnly || page == 0) close() else if (page == 3) page = 1 else page-- }
    BackHandler { back() }
    Surface(Modifier.fillMaxSize(), color = MaterialTheme.colorScheme.background) {
        Column(Modifier.fillMaxSize().safeDrawingPadding().imePadding()) {
            Header(listOf("设置", "外观与动效", "主题颜色", "账户壁纸与外观")[page], ::back) {
                if (page == 1) TextButton(onClick = { reset = true }) { Text("重置") }
            }
            AnimatedContent(page, transitionSpec = {
                val d = if (targetState > initialState) 1 else -1
                (fadeIn(tween(m.ms(210))) + slideInHorizontally(tween(m.ms(240))) { (it * .28f * m.amount * d).toInt() })
                    .togetherWith(fadeOut(tween(m.ms(120)))).using(null)
            }, label = "settings") { screen ->
                Column(Modifier.fillMaxSize().verticalScroll(rememberScrollState()).padding(16.dp),
                    verticalArrangement = Arrangement.spacedBy(14.dp)) {
                    when (screen) {
                        0 -> Group {
                            ActionRow(Icons.Filled.Tune, "外观与动效", "主题 · 动画 · 刷新率") { page = 1 }
                        }
                        1 -> {
                            Group {
                                ActionRow(Icons.Filled.Wallpaper, "账户壁纸与外观", "本机壁纸 · 按需跨设备同步") { page = 3 }
                                ActionRow(Icons.Filled.Palette, "主题颜色", swatches[v.rgb] ?: hex(v.rgb)) { page = 2 }
                                Choice("显示模式", listOf("跟随系统", "浅色", "深色"), v.night) { save(v.copy(night = it)) }
                            }
                            Group {
                                Choice("动画效果", listOf("关闭", "简约", "标准"), v.effects) { save(v.copy(effects = it)) }
                                if (m.full) Choice("动画强度", listOf("轻柔", "适中", "明显"), v.strength) { save(v.copy(strength = it)) }
                                if (!m.system) Note("系统已关闭动画。")
                                Toggle("触觉反馈", v.haptics) { save(v.copy(haptics = it)) }
                                Toggle("消息发送动画", v.messages) { save(v.copy(messages = it)) }
                                Toggle("图片缩放动画", v.media) { save(v.copy(media = it)) }
                            }
                            Group {
                                val rates = availableRates()
                                Choice("刷新率偏好（Hz）", listOf("自动", "60", "90", "120"),
                                    listOf(0,60,90,120).indexOf(v.hz)) {
                                    save(v.copy(hz = listOf(0,60,90,120)[it]))
                                }
                                val hz = selectRate(rates, v.hz, v.saver)
                                val description = if (hz == 0f) "由系统调度" else "交互时优先请求 ${kotlin.math.round(hz).toInt()} Hz"
                                Note("$description。实际刷新率由设备、温控和系统决定。")
                                Toggle("低性能模式", v.saver) { save(v.copy(saver = it)) }
                                Note("简化过渡，关闭底栏玻璃折射，优先使用 60 Hz。")
                            }
                        }
                        3 -> com.teatt.pocket.feature.profile.appearance.AccountAppearancePanel()
                        else -> ColorEditor(v) { save(v.copy(rgb = it)); back() }
                    }
                }
            }
        }
    }
    if (reset) AlertDialog(onDismissRequest = { reset = false }, title = { Text("恢复默认外观与动效？") },
        text = { Text("将恢复默认粉色、跟随系统的明暗模式、标准动效和自动刷新率。") },
        confirmButton = { TextButton(onClick = { save(Appearance().copy(wallFile = v.wallFile, wallVisible = v.wallVisible, wallAlpha = v.wallAlpha, wallSourceSha = v.wallSourceSha)); reset = false }) { Text("恢复默认") } },
        dismissButton = { TextButton(onClick = { reset = false }) { Text("取消") } })
}

@Composable
private fun Group(content: @Composable ColumnScope.() -> Unit) {
    Surface(shape = RoundedCornerShape(22.dp), color = MaterialTheme.colorScheme.surface) {
        Column(Modifier.fillMaxWidth().smoothSize().padding(vertical = 8.dp), content = content)
    }
}

@Composable
private fun Note(text: String) {
    Text(text, Modifier.padding(horizontal = 18.dp, vertical = 5.dp),
        color = MaterialTheme.colorScheme.onSurfaceVariant, fontSize = 13.sp)
}

@Composable
private fun Toggle(name: String, value: Boolean, change: (Boolean) -> Unit) {
    val tick = tapFeedback()
    Row(Modifier.fillMaxWidth().toggleable(value, role = Role.Switch) {
        tick()
        change(it)
    }.padding(horizontal = 18.dp, vertical = 4.dp), verticalAlignment = Alignment.CenterVertically) {
        Text(name, Modifier.weight(1f))
        Switch(value, null)
    }
}

@Composable
private fun Choice(name: String, labels: List<String>, index: Int, select: (Int) -> Unit) {
    val colors = MaterialTheme.colorScheme
    val tick = tapFeedback()
    Text(name, Modifier.padding(start = 18.dp, top = 10.dp), fontWeight = FontWeight.SemiBold)
    Row(Modifier.padding(horizontal = 14.dp, vertical = 10.dp)
        .background(colors.surfaceVariant, RoundedCornerShape(16.dp)).padding(3.dp)) {
        labels.forEachIndexed { i, label ->
            val selected = i == index
            val background by animateColorAsState(if (selected) colors.primaryContainer else Color.Transparent,
                tween(LocalMotion.current.ms(155)), label = "choice")
            Box(Modifier.weight(1f).heightIn(min = 48.dp).clip(RoundedCornerShape(14.dp)).background(background)
                .selectable(selected, role = Role.RadioButton) { if (!selected) { tick(); select(i) } },
                contentAlignment = Alignment.Center) {
                Text(label, color = if (selected) colors.onPrimaryContainer else colors.onSurfaceVariant,
                    fontSize = 14.sp, fontWeight = if (selected) FontWeight.Bold else FontWeight.Normal)
            }
        }
    }
}

@Composable
private fun ColorEditor(v: Appearance, applyColor: (Int) -> Unit) {
    var text by rememberSaveable { mutableStateOf(hex(v.rgb)) }
    val valid = parseHex(text)
    val rgb = valid ?: v.rgb
    val dark = MaterialTheme.colorScheme.background.luminance() < .5f
    val preview = remember(rgb, dark) { palette(rgb, dark) }
    val tick = tapFeedback()
    Surface(shape = RoundedCornerShape(22.dp), color = preview.surface) {
        Column(Modifier.fillMaxWidth().padding(18.dp), verticalArrangement = Arrangement.spacedBy(13.dp)) {
            Row(verticalAlignment = Alignment.CenterVertically) {
                Icon(Icons.Filled.Forum, null, tint = preview.primary)
                Text("  ${swatches[rgb] ?: "自定义"}", fontWeight = FontWeight.Bold, color = preview.onSurface)
            }
            Text("这就是聊天气泡的颜色", Modifier.align(Alignment.End)
                .background(preview.primaryContainer, RoundedCornerShape(16.dp, 4.dp, 16.dp, 16.dp))
                .padding(14.dp), color = preview.onPrimaryContainer)
        }
    }
    Group {
        Row(Modifier.fillMaxWidth().padding(horizontal = 8.dp)) {
            swatches.forEach { (color, name) ->
                val c = Color(color or 0xff000000.toInt())
                Box(Modifier.weight(1f).heightIn(min = 48.dp).pressMotion()
                    .semantics { contentDescription = name }.selectable(color == valid) {
                        tick(); text = hex(color)
                    }, contentAlignment = Alignment.Center) {
                    Box(Modifier.size(34.dp).background(c, CircleShape), contentAlignment = Alignment.Center) {
                        if (color == valid) Icon(Icons.Filled.Check, null, tint = Color.White)
                    }
                }
            }
        }
        OutlinedTextField(text, { text = it.take(8) }, Modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 8.dp),
            singleLine = true, label = { Text("自定义颜色 #RRGGBB") }, isError = valid == null,
            leadingIcon = { Box(Modifier.size(22.dp).background(Color(rgb or 0xff000000.toInt()), CircleShape)
                .border(1.dp, MaterialTheme.colorScheme.outline, CircleShape)) })
        if (valid == null) Note("请输入 6 位十六进制色值，例如 #3568D4。")
        listOf("红","绿","蓝").forEachIndexed { i, label ->
            val shift = (2 - i) * 8
            val n = (rgb shr shift) and 255
            Row(Modifier.padding(horizontal = 18.dp), verticalAlignment = Alignment.CenterVertically) {
                Text(label)
                Slider(n.toFloat(), { x ->
                    text = hex((rgb and (255 shl shift).inv()) or (x.toInt() shl shift))
                }, Modifier.weight(1f).padding(horizontal = 12.dp).semantics { contentDescription = label },
                    valueRange = 0f..255f)
                Text(n.toString(), Modifier.width(34.dp), fontSize = 14.sp)
            }
        }
        Note("为保证文字清晰，浅色和深色模式会自动调整按钮与气泡的明暗。")
    }
    Button(onClick = { valid?.let(applyColor) }, modifier = Modifier.fillMaxWidth().heightIn(min = 52.dp),
        enabled = valid != null, colors = ButtonDefaults.buttonColors(containerColor = preview.primary,
            contentColor = preview.onPrimary)) { Text("应用主题色") }
}
