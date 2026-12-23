package com.teatt.pocket.feature.chat

import androidx.compose.animation.core.*
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.drawWithContent
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.StrokeCap
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import com.teatt.pocket.data.chat.str
import com.teatt.pocket.ui.motion.*
import kotlinx.coroutines.delay
import kotlinx.serialization.json.JsonObject

@Composable
internal fun RewardFeedback(text: String, clear: () -> Unit) {
    val motion = LocalMotion.current
    val progress = remember(text) { Animatable(0f) }
    val tick = tapFeedback()
    LaunchedEffect(text) {
        tick()
        progress.animateTo(1f, tween(motion.ms(450)))
        delay(1650)
        clear()
    }
    val colors = MaterialTheme.colorScheme
    Row(Modifier.padding(12.dp).graphicsLayer {
        alpha = progress.value
        translationY = (1f - progress.value) * 25.dp.toPx() * motion.amount
    }.background(colors.primaryContainer, RoundedCornerShape(16.dp)).padding(14.dp),
        verticalAlignment = Alignment.CenterVertically) {
        Canvas(Modifier.size(22.dp)) {
            val w = size.width
            val a = Offset(w * .08f, w * .53f)
            val b = Offset(w * .38f, w * .81f)
            val c = Offset(w * .94f, w * .18f)
            val p = progress.value
            drawLine(colors.onPrimaryContainer, a, a + (b - a) * (p * 3).coerceAtMost(1f),
                3.dp.toPx(), StrokeCap.Round)
            if (p > .33f) drawLine(colors.onPrimaryContainer, b, b + (c - b) * ((p - .33f) / .67f),
                3.dp.toPx(), StrokeCap.Round)
        }
        Text(text, Modifier.padding(start = 10.dp), fontWeight = FontWeight.Bold,
            color = colors.onPrimaryContainer)
    }
}

@Composable
internal fun DrawResults(results: List<JsonObject>) {
    val m = LocalMotion.current
    val reveal = remember(results) { Animatable(if (m.full) 0f else 1f) }
    var skip by remember(results) { mutableStateOf(false) }
    LaunchedEffect(skip, reveal, m.full) {
        if (!m.full || skip) reveal.snapTo(1f)
        else reveal.animateTo(1f, tween(850 + results.size.coerceAtMost(10) * 52, easing = LinearEasing))
    }
    Row(Modifier.fillMaxWidth().padding(horizontal = 16.dp), verticalAlignment = Alignment.CenterVertically) {
        Text("抽卡结果", Modifier.weight(1f), fontSize = 20.sp, fontWeight = FontWeight.Bold)
        val playing by remember(reveal) { derivedStateOf { reveal.value < 1f } }
        if (playing) TextButton(onClick = { skip = true }) { Text("跳过动画") }
    }
    LazyColumn(contentPadding = PaddingValues(14.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
        itemsIndexed(results) { index, item ->
            val tone = when (item.str("rarity")) {
                "limited" -> Color(0xFFE8A633)
                "rare" -> Color(0xFF9265DE)
                "premium" -> Color(0xFF3590DE)
                else -> MaterialTheme.colorScheme.primary
            }
            val start = index * .45f / results.size
            Box(Modifier.fillMaxWidth().graphicsLayer {
                val p = ((reveal.value - start) / .55f).coerceIn(0f, 1f)
                rotationY = (1f - p) * 88f
                cameraDistance = 14f * density
                alpha = p
            }.background(tone.copy(.12f), RoundedCornerShape(15.dp)).drawWithContent {
                drawContent()
                val p = ((reveal.value - start) / .55f).coerceIn(0f, 1f)
                if (p > 0f && p < 1f) drawRoundRect(tone.copy(alpha = .45f * (1f - p)),
                    cornerRadius = androidx.compose.ui.geometry.CornerRadius(15.dp.toPx()))
            }) { PrizeRow(item, log = false) }
        }
    }
}

@Composable
internal fun Modifier.packetReveal(received: Boolean): Modifier {
    val m = LocalMotion.current
    val value = remember { Animatable(1f) }
    LaunchedEffect(received) {
        if (received && m.full) {
            value.snapTo(0f)
            value.animateTo(1f, tween(550))
        }
    }
    return drawWithContent {
        drawContent()
        val h = (1f - value.value) * size.height / 2
        if (h > 0f) {
            drawRect(Color(0xFFE7573E), size = Size(size.width, h))
            drawRect(Color(0xFFAA2C2C), Offset(0f, size.height - h), Size(size.width, h))
            drawLine(Color(0xFFFFD597), Offset(0f, h), Offset(size.width, h), 2.dp.toPx())
        }
    }
}
