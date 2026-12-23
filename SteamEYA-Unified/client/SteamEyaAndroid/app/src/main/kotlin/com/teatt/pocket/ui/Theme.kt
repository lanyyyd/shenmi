package com.teatt.pocket.ui

import android.app.Activity
import androidx.compose.animation.core.tween
import androidx.compose.animation.animateColorAsState
import androidx.compose.material3.ColorScheme
import androidx.compose.runtime.getValue
import androidx.compose.runtime.remember
import androidx.compose.ui.graphics.lerp
import androidx.compose.ui.graphics.luminance
import com.teatt.pocket.ui.motion.*
import androidx.compose.foundation.isSystemInDarkTheme
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Typography
import androidx.compose.material3.darkColorScheme
import androidx.compose.material3.lightColorScheme
import androidx.compose.runtime.Composable
import androidx.compose.runtime.SideEffect
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.toArgb
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalView
import androidx.core.view.WindowCompat

/** 与 Windows 端一致的品牌粉（AuroraPrimaryColor = #EC4899）。 */
val BrandPink: Color @Composable get() = MaterialTheme.colorScheme.primary
val BrandViolet: Color @Composable get() = MaterialTheme.colorScheme.secondary

private val LightScheme = lightColorScheme(
    primary = Color(0xFFEC4899),
    onPrimary = Color.White,
    primaryContainer = Color(0xFFFCE7F3),
    onPrimaryContainer = Color(0xFF831843),
    secondary = Color(0xFF8B5CF6),
    onSecondary = Color.White,
    background = Color(0xFFFDF8FB),
    onBackground = Color(0xFF1C1B1F),
    surface = Color.White,
    onSurface = Color(0xFF1C1B1F),
    surfaceVariant = Color(0xFFF4EDF2),
    onSurfaceVariant = Color(0xFF6B5A64),
    outline = Color(0xFFE3D6DE)
)

private val DarkScheme = darkColorScheme(
    primary = Color(0xFFF472B6),
    onPrimary = Color(0xFF3B0A25),
    primaryContainer = Color(0xFF5B1237),
    onPrimaryContainer = Color(0xFFFFD9E8),
    secondary = Color(0xFFA78BFA),
    onSecondary = Color(0xFF221046),
    background = Color(0xFF121014),
    onBackground = Color(0xFFEDE7EA),
    surface = Color(0xFF1B171C),
    onSurface = Color(0xFFEDE7EA),
    surfaceVariant = Color(0xFF2A242B),
    onSurfaceVariant = Color(0xFFB9A9B3),
    outline = Color(0xFF40363D)
)

@Composable
fun PocketTheme(
    darkTheme: Boolean = isSystemInDarkTheme(),
    userId: Int = 0,
    content: @Composable () -> Unit
) = AppearanceProvider(userId) {
    val policy = LocalMotion.current
    val night = when (policy.prefs.night) { 1 -> false; 2 -> true; else -> darkTheme }
    val target = remember(night, policy.prefs.rgb) { palette(policy.prefs.rgb, night) }
    val colors = animatedPalette(target, policy.ms(240))
    val view = LocalView.current
    val context = LocalContext.current

    SideEffect {
        // 让内容延伸到状态栏/导航栏下面，底部玻璃栏才有"浮在内容上"的观感。
        val window = (context as? Activity)?.window ?: return@SideEffect
        window.statusBarColor = Color.Transparent.toArgb()
        window.navigationBarColor = Color.Transparent.toArgb()
        WindowCompat.setDecorFitsSystemWindows(window, false)
        WindowCompat.getInsetsController(window, view).apply {
            isAppearanceLightStatusBars = !night
            isAppearanceLightNavigationBars = !night
        }
    }

    MaterialTheme(colorScheme = colors, typography = Typography(), content = content)
}


// 主题种子可为任意 RGB。前景与按钮使用同色系的可读色阶。
internal fun palette(rgb: Int, dark: Boolean): ColorScheme {
    val base = if (dark) DarkScheme else LightScheme
    if (rgb == Rose) return base
    val seed = Color(rgb or 0xff000000.toInt())
    fun accent(c: Color): Color {
        val end = if (dark) Color.White else Color.Black
        for (i in 0..40) {
            val result = lerp(c, end, i / 40f)
            val y = result.luminance()
            if (if (dark) y >= .29f else y <= .163f) return result
        }
        return end
    }
    val primary = accent(seed)
    val secondary = accent(lerp(seed, Color(0xff7660d9), .35f))
    val ink = if (dark) Color.Black else Color.White
    val container = lerp(base.surface, primary, if (dark) .26f else .14f)
    return base.copy(
        primary = primary, onPrimary = ink, secondary = secondary, onSecondary = ink,
        primaryContainer = container, onPrimaryContainer = base.onSurface,
        secondaryContainer = lerp(base.surface, secondary, .16f), onSecondaryContainer = base.onSurface,
        background = lerp(if (dark) Color(0xff101114) else Color.White, primary, .046f),
        surface = if (dark) lerp(Color(0xff19191c), primary, .04f) else Color.White,
        surfaceTint = primary, surfaceVariant = lerp(base.surface, primary, .09f),
        outline = lerp(base.surface, primary, .35f),
        surfaceContainer = lerp(base.surface, primary, .06f),
        surfaceContainerHigh = lerp(base.surface, primary, .11f),
        surfaceContainerHighest = lerp(base.surface, primary, .15f)
    )
}

@Composable
private fun animatedPalette(target: ColorScheme, duration: Int): ColorScheme {
    @Composable fun c(color: Color) = animateColorAsState(color, tween(duration), label = "theme").value
    return target.copy(
        primary = c(target.primary),
        secondary = c(target.secondary),
        onPrimary = c(target.onPrimary),
        onSecondary = c(target.onSecondary),
        primaryContainer = c(target.primaryContainer),
        secondaryContainer = c(target.secondaryContainer),
        onPrimaryContainer = c(target.onPrimaryContainer),
        onSecondaryContainer = c(target.onSecondaryContainer),
        background = c(target.background),
        onBackground = c(target.onBackground),
        surface = c(target.surface),
        onSurface = c(target.onSurface),
        surfaceVariant = c(target.surfaceVariant),
        onSurfaceVariant = c(target.onSurfaceVariant),
        outline = c(target.outline),
        surfaceContainer = c(target.surfaceContainer),
        surfaceContainerHigh = c(target.surfaceContainerHigh),
        surfaceContainerHighest = c(target.surfaceContainerHighest)
    )
}
