package com.teatt.pocket.ui.motion

import android.app.Activity
import android.content.Context
import android.database.ContentObserver
import android.hardware.display.DisplayManager
import android.os.Build
import android.os.Handler
import android.os.Looper
import android.provider.Settings
import android.view.View
import androidx.compose.runtime.*
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalView
import kotlinx.coroutines.channels.Channel
import kotlinx.coroutines.flow.collectLatest
import kotlinx.coroutines.flow.receiveAsFlow
import kotlinx.coroutines.delay
import kotlin.math.abs

const val Rose = 0xEC4899

@Immutable
data class Appearance(
    val rgb: Int = Rose,
    val night: Int = 0,
    val effects: Int = 2,
    val strength: Int = 1,
    val haptics: Boolean = true,
    val messages: Boolean = true,
    val media: Boolean = true,
    val saver: Boolean = false,
    val hz: Int = 0,
    val wallFile: String = "",
    val wallVisible: Boolean = false,
    val wallAlpha: Float = .4f,
    val wallSourceSha: String = ""
)

internal class AppearanceStore(context: Context, uid: Int) {
    private val prefs = context.getSharedPreferences("appearance-v1-$uid", Context.MODE_PRIVATE)
    fun read() = Appearance(
        prefs.getInt("rgb", Rose) and 0xffffff, prefs.getInt("night", 0).coerceIn(0, 2),
        prefs.getInt("effects", 2).coerceIn(0, 2), prefs.getInt("strength", 1).coerceIn(0, 2),
        prefs.getBoolean("haptics", true), prefs.getBoolean("messages", true),
        prefs.getBoolean("media", true), prefs.getBoolean("saver", false),
        prefs.getInt("hz", 0).takeIf { it in listOf(60, 90, 120) } ?: 0,
        prefs.getString("wallFile", "").orEmpty(), prefs.getBoolean("wallVisible", false),
        prefs.getFloat("wallAlpha", .4f).coerceIn(.1f, .9f), prefs.getString("wallSha", "").orEmpty()
    )
    fun write(v: Appearance) {
        prefs.edit().putInt("rgb", v.rgb).putInt("night", v.night)
            .putInt("effects", v.effects).putInt("strength", v.strength)
            .putBoolean("haptics", v.haptics).putBoolean("messages", v.messages)
            .putBoolean("media", v.media).putBoolean("saver", v.saver)
            .putInt("hz", v.hz).putString("wallFile", v.wallFile).putBoolean("wallVisible", v.wallVisible)
            .putFloat("wallAlpha", v.wallAlpha).putString("wallSha", v.wallSourceSha).apply()
    }
}

@Immutable
data class Motion(val prefs: Appearance = Appearance(), val system: Boolean = true) {
    val enabled = system && prefs.effects != 0
    val full = enabled && !prefs.saver && prefs.effects == 2
    val amount = if (!full) 0f else when (prefs.strength) { 0 -> .55f; 2 -> 1.24f; else -> 1f }
    fun ms(duration: Int) = if (!enabled) 0 else if (full) duration else minOf(110, duration)
}

val LocalMotion = compositionLocalOf { Motion() }
val LocalApply = staticCompositionLocalOf<(Appearance) -> Unit> { {} }
internal val LocalPulse = staticCompositionLocalOf<() -> Unit> { {} }

internal fun selectRate(rates: List<Float>, hz: Int, saver: Boolean): Float {
    val limit = if (saver) 60 else if (hz == 0) 120 else hz
    return rates.filter { rate -> listOf(60, 90, 120).any { it <= limit && abs(rate - it) <= 1f } }
        .maxOrNull() ?: 0f
}

@Suppress("DEPRECATION")
private fun rates(view: View): List<Float> {
    val display = view.display ?: return emptyList()
    val current = display.mode
    val sameSize = display.supportedModes.filter {
        it.physicalWidth == current.physicalWidth && it.physicalHeight == current.physicalHeight
    }
    return sameSize.flatMap {
        if (Build.VERSION.SDK_INT >= 31) it.alternativeRefreshRates.toList() + it.refreshRate
        else listOf(it.refreshRate)
    }.distinct()
}

@Composable
internal fun availableRates(): List<Float> {
    val view = LocalView.current
    var values by remember(view) { mutableStateOf(rates(view)) }
    DisposableEffect(view) {
        val manager = view.context.getSystemService(DisplayManager::class.java)
        val listener = object : DisplayManager.DisplayListener {
            override fun onDisplayChanged(id: Int) { values = rates(view) }
            override fun onDisplayAdded(id: Int) = Unit
            override fun onDisplayRemoved(id: Int) = Unit
        }
        manager?.registerDisplayListener(listener, Handler(Looper.getMainLooper()))
        onDispose { manager?.unregisterDisplayListener(listener) }
    }
    return values
}

// 只在交互及惯性动画期间提出刷新率偏好。空闲时立即交还系统，不切换分辨率。
@Composable
private fun RefreshHint(prefs: Appearance, events: Channel<Unit>) {
    val activity = LocalContext.current as? Activity ?: return
    val view = LocalView.current
    val request = selectRate(availableRates(), prefs.hz, prefs.saver)
    LaunchedEffect(view, activity, request) {
        if (request == 0f) return@LaunchedEffect
        val window = activity.window
        val original = if (Build.VERSION.SDK_INT >= 35) view.requestedFrameRate
            else window.attributes.preferredRefreshRate
        fun hint(value: Float) {
            if (Build.VERSION.SDK_INT >= 35) view.requestedFrameRate = value
            else window.attributes = window.attributes.apply { preferredRefreshRate = value }
        }
        var active = false
        try {
            events.receiveAsFlow().collectLatest {
                if (!active) { hint(request); active = true }
                delay(1600)
                hint(original)
                active = false
            }
        } finally { if (active) hint(original) }
    }
}

@Composable
internal fun AppearanceProvider(uid: Int, content: @Composable () -> Unit) {
    val app = LocalContext.current.applicationContext
    val store = remember(app, uid) { AppearanceStore(app, uid) }
    var prefs by remember(store) { mutableStateOf(store.read()) }
    val resolver = app.contentResolver
    fun enabled() = Settings.Global.getFloat(resolver, Settings.Global.ANIMATOR_DURATION_SCALE, 1f) > 0
    var system by remember { mutableStateOf(enabled()) }
    DisposableEffect(resolver) {
        val observer = object : ContentObserver(Handler(Looper.getMainLooper())) {
            override fun onChange(selfChange: Boolean) { system = enabled() }
        }
        resolver.registerContentObserver(Settings.Global.getUriFor(Settings.Global.ANIMATOR_DURATION_SCALE), false, observer)
        onDispose { resolver.unregisterContentObserver(observer) }
    }
    val update = remember(store) { { value: Appearance -> prefs = value; store.write(value) } }
    val events = remember { Channel<Unit>(Channel.CONFLATED) }
    val pulse = remember { { events.trySend(Unit); Unit } }
    RefreshHint(prefs, events)
    CompositionLocalProvider(LocalApply provides update, LocalMotion provides Motion(prefs, system),
        LocalPulse provides pulse, content = content)
}
