package com.teatt.pocket.ui.motion

import androidx.compose.animation.*
import androidx.compose.animation.core.*
import androidx.compose.foundation.gestures.awaitEachGesture
import androidx.compose.foundation.gestures.awaitFirstDown
import androidx.compose.foundation.layout.*
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.hapticfeedback.HapticFeedbackType
import androidx.compose.ui.input.pointer.PointerEventPass
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.platform.LocalHapticFeedback
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp

internal fun Modifier.interactionRate(pulse: () -> Unit) = pointerInput(pulse) {
    awaitEachGesture {
        val down = awaitFirstDown(false, PointerEventPass.Initial)
        pulse()
        var last = down.uptimeMillis
        do {
            val event = awaitPointerEvent(PointerEventPass.Initial)
            val now = event.changes.first().uptimeMillis
            if (now - last > 600) { pulse(); last = now }
        } while (event.changes.any { it.pressed })
        pulse()
    }
}

@Composable
fun Modifier.pressMotion(): Modifier {
    val m = LocalMotion.current
    if (!m.full) return this
    var down by remember { mutableStateOf(false) }
    val scale by animateFloatAsState(if (down) 1f - .035f * m.amount else 1f,
        if (down) tween(90) else spring(.74f, 680f), label = "press")
    return graphicsLayer { scaleX = scale; scaleY = scale }.pointerInput(Unit) {
        awaitEachGesture {
            awaitFirstDown(false, PointerEventPass.Initial)
            down = true
            try {
                do {
                    val event = awaitPointerEvent(PointerEventPass.Final)
                    if (event.changes.any { it.isConsumed && it.pressed && it.previousPressed }) down = false
                } while (event.changes.any { it.pressed })
            } finally { down = false }
        }
    }
}

@Composable
fun tapFeedback(): () -> Unit {
    val enabled = LocalMotion.current.prefs.haptics
    val haptic = LocalHapticFeedback.current
    return { if (enabled) haptic.performHapticFeedback(HapticFeedbackType.SegmentTick) }
}

@Composable
fun Modifier.arrive(key: Any? = Unit, duration: Int = 230, distance: Float = 12f, zoom: Float = .035f): Modifier {
    val m = LocalMotion.current
    if (!m.enabled) return this
    val value = remember(key) { Animatable(0f) }
    LaunchedEffect(value) { value.animateTo(1f, tween(m.ms(duration))) }
    return graphicsLayer {
        val remaining = (1f - value.value) * m.amount
        alpha = value.value
        translationY = distance.dp.toPx() * remaining
        scaleX = 1f - zoom * remaining
        scaleY = scaleX
    }
}

@Composable
fun Modifier.smoothSize(): Modifier {
    val m = LocalMotion.current
    return if (m.full) animateContentSize(tween(180)) else this
}

@Composable
fun smoothProgress(target: Float): State<Float> =
    animateFloatAsState(target.coerceIn(0f, 1f), tween(LocalMotion.current.ms(190)), label = "progress")

@Composable
fun <T> Swap(value: T, modifier: Modifier = Modifier, content: @Composable (T) -> Unit) {
    val m = LocalMotion.current
    if (!m.enabled) Box(modifier) { content(value) }
    else AnimatedContent(value, modifier, transitionSpec = {
        (fadeIn(tween(m.ms(155))) + scaleIn(tween(m.ms(175)), initialScale = 1f - .12f * m.amount))
            .togetherWith(fadeOut(tween(m.ms(95)))).using(null)
    }, label = "swap") { content(it) }
}

@Composable
fun Counter(value: String, modifier: Modifier = Modifier, render: @Composable (String) -> Unit) {
    val m = LocalMotion.current
    if (!m.full) Box(modifier) { render(value) }
    else AnimatedContent(value, modifier, transitionSpec = {
        val direction = if ((targetState.toLongOrNull() ?: 0) >= (initialState.toLongOrNull() ?: 0)) 1 else -1
        (slideInVertically(tween(195)) { it * direction } + fadeIn(tween(150)))
            .togetherWith(slideOutVertically(tween(160)) { -it * direction } + fadeOut(tween(120)))
            .using(SizeTransform { _, _ -> tween(180) })
    }, label = "counter") { render(it) }
}

@Composable
fun UnreadDot(count: Int, color: Color = Color(0xffce2559)) {
    val m = LocalMotion.current
    var last by remember { mutableIntStateOf(count) }
    SideEffect { if (count > 0) last = count }
    AnimatedVisibility(count > 0, enter = fadeIn(tween(m.ms(160))) +
        scaleIn(tween(m.ms(190)), initialScale = 1f - .72f * m.amount),
        exit = fadeOut(tween(m.ms(120))) + scaleOut(tween(m.ms(135)), targetScale = 1f - .55f * m.amount)) {
        val shown = if (count > 0) count else last
        Badge(Modifier.semantics { contentDescription = "$shown 条未读消息" },
            containerColor = color, contentColor = Color.White) {
            Counter(if (shown > 99) "99+" else shown.toString()) { Text(it, fontSize = 10.sp) }
        }
    }
}
