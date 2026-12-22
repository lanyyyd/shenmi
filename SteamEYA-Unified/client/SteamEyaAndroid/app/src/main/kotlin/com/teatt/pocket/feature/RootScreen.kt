package com.teatt.pocket.feature

import androidx.compose.animation.core.animateFloatAsState
import androidx.compose.animation.core.tween
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.ime
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.Cloud
import androidx.compose.material.icons.filled.Forum
import androidx.compose.material.icons.filled.Person
import androidx.compose.material.icons.filled.Restaurant
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.SideEffect
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.unit.dp
import androidx.compose.ui.zIndex
import com.kyant.backdrop.backdrops.layerBackdrop
import com.kyant.backdrop.backdrops.rememberLayerBackdrop
import com.teatt.pocket.core.Session
import com.teatt.pocket.feature.cloud.AutoRefreshCenter
import com.teatt.pocket.feature.cloud.CloudScreen
import com.teatt.pocket.feature.cloud.SilentLoginView
import com.teatt.pocket.feature.eat.EatScreen
import com.teatt.pocket.feature.profile.ProfileScreen
import com.teatt.pocket.feature.update.UpdateCenter
import com.teatt.pocket.feature.update.UpdateDialogHost
import com.teatt.pocket.ui.LiquidBottomBar
import com.teatt.pocket.ui.LocalBarInset
import com.teatt.pocket.ui.LocalOverlayHost
import com.teatt.pocket.ui.OverlayHostState
import com.teatt.pocket.ui.TabSpec
import com.teatt.pocket.feature.chat.*
import com.teatt.pocket.feature.chat.notification.ChatTarget
import androidx.compose.runtime.DisposableEffect
import androidx.compose.ui.platform.LocalContext
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.LifecycleEventObserver
import androidx.lifecycle.compose.LocalLifecycleOwner
import com.teatt.pocket.ui.rememberBarInset

private val TABS = listOf(
    TabSpec(Icons.Filled.Forum, "聊天"),
    TabSpec(Icons.Filled.Restaurant, "吃什么"),
    TabSpec(Icons.Filled.Cloud, "云账号"),
    TabSpec(Icons.Filled.Person, "我的")
)

/** 页面铺满屏幕供液态玻璃底栏采样，列表用 LocalBarInset 避让底栏。 */
@Composable
fun RootScreen(
    onLoggedOut: () -> Unit,
    target: ChatTarget? = null,
    consumeTarget: () -> Unit = {}
) {
    val state by Session.state.collectAsState()
    if (!state.loggedIn || state.userId <= 0) return
    val context = LocalContext.current
    val lifecycle = LocalLifecycleOwner.current.lifecycle
    val chat = remember(state.userId, state.token) { ChatModel(context, state) }
    DisposableEffect(chat) {
        chat.start()
        onDispose { chat.close() }
    }
    DisposableEffect(chat, lifecycle) {
        val observer = LifecycleEventObserver { _, event ->
            if (event == Lifecycle.Event.ON_RESUME) chat.lifecycle(true)
            if (event == Lifecycle.Event.ON_PAUSE) chat.lifecycle(false)
        }
        lifecycle.addObserver(observer)
        onDispose { lifecycle.removeObserver(observer) }
    }
    val backdrop = rememberLayerBackdrop()
    var tab by remember { mutableIntStateOf(0) }

    // 每次进入主界面（冷启动 / 登录成功）自动查一次更新，有新版本才弹窗。
    // 只在这里挂一次：切 tab 不会重复请求。
    LaunchedEffect(state.token) {
        if (state.token.isNotBlank()) {
            UpdateCenter.check(state.token, manual = false)
            // 冷启动检测一次云原神 / 云崩铁登录态，失效且有本机凭据时后台静默续期
            AutoRefreshCenter.startIfNeeded(state.token)
        }
    }

    var visited by remember { mutableStateOf(setOf(0)) }
    val known = visited + tab
    val overlay = remember(chat) { OverlayHostState() }
    val barInset = rememberBarInset()
    fun openChat(room: String, id: Long) {
        overlay.clear()
        tab = 0
        chat.open(room, id)
    }
    LaunchedEffect(target, chat) {
        target?.let {
            if (it.uid == chat.me) openChat(it.room, it.message)
            consumeTarget()
        }
    }

    val density = LocalDensity.current
    val imeVisible = WindowInsets.ime.getBottom(density) > 0
    val overlayOpen = overlay.content != null
    val barHidden = imeVisible || overlayOpen || chat.room != null
    val badge = chat.unread.badge(chat.prefs.muted)
    val tabs = remember(badge) { listOf(TABS.first().copy(badge = badge)) + TABS.drop(1) }

    val barHide by animateFloatAsState(
        targetValue = if (barHidden) 1f else 0f,
        animationSpec = tween(durationMillis = 220),
        label = "barHide"
    )

    SideEffect { if (tab !in visited) visited = visited + tab }

    CompositionLocalProvider(
        LocalBarInset provides barInset,
        LocalOverlayHost provides overlay
    ) {
        Box(Modifier.fillMaxSize()) {
            // 这一层会被底部玻璃栏采样，所以必须打上 layerBackdrop
            Box(
                Modifier
                    .fillMaxSize()
                    .layerBackdrop(backdrop)
            ) {
                NativePage(visible = tab == 0) {
                    key(chat) { ChatHomeScreen(chat, active = tab == 0 && chat.room == null && !overlayOpen) }
                }
                if (1 in known) {
                    NativePage(visible = tab == 1) {
                        EatScreen(token = state.token, modifier = Modifier.fillMaxSize())
                    }
                }
                if (2 in known) {
                    NativePage(visible = tab == 2) {
                        CloudScreen(token = state.token, modifier = Modifier.fillMaxSize())
                    }
                }
                if (3 in known) {
                    NativePage(visible = tab == 3) {
                        ProfileScreen(
                            state = state,
                            chat = chat,
                            onLoggedOut = onLoggedOut,
                            modifier = Modifier.fillMaxSize()
                        )
                    }
                }
            }

            LiquidBottomBar(
                backdrop = backdrop,
                selectedIndex = tab,
                tabs = tabs,
                onSelect = { tab = it },
                modifier = Modifier
                    .align(Alignment.BottomCenter)
                    // 键盘弹起 / 全屏页打开时整条滑出屏幕，避免压在键盘上挤压消息区
                    .graphicsLayer {
                        translationY = barHide * (barInset + 24.dp).toPx()
                    }
            )

            chat.room?.let { room ->
                key(chat, room) {
                    Box(Modifier.fillMaxSize().zIndex(9f)) {
                        ConversationScreen(chat, room, covered = overlayOpen || AutoRefreshCenter.expanded ||
                            AutoRefreshCenter.notice != null || UpdateCenter.dialog != null)
                    }
                }
            }

            // 全屏覆盖页：必须画在底部栏之后（zIndex 更高），否则一定被栏压住
            overlay.content?.let { content ->
                Box(Modifier.fillMaxSize().zIndex(10f)) {
                    content()
                }
            }

            ChatNotices(chat, ::openChat)

            // 云游戏静默续期：先在右侧显示 App 内悬浮窗（不需要悬浮窗权限），
            // 点一下才展开成完整 WebView 手动接管。画在最后，盖住底部栏和覆盖页。
            AutoRefreshCenter.job?.let { job ->
                key(job.id) {
                    SilentLoginView(
                        game = job.game,
                        credential = job.credential,
                        expanded = AutoRefreshCenter.expanded,
                        debug = job.debug,
                        onExpand = { AutoRefreshCenter.expand() },
                        onCollapse = { AutoRefreshCenter.collapse() },
                        onClose = { AutoRefreshCenter.closeView() }
                    ) { outcome ->
                        AutoRefreshCenter.finish(outcome)
                    }
                }
            }
        }

        // 更新弹窗（独立 Window，不受层级影响）
        UpdateDialogHost(UpdateCenter.dialog) { UpdateCenter.dismiss() }
    }

    AutoRefreshCenter.notice?.let { text ->
        AlertDialog(
            onDismissRequest = { AutoRefreshCenter.dismissNotice() },
            title = { Text("静默续期") },
            text = { Text(text) },
            confirmButton = {
                TextButton(onClick = { AutoRefreshCenter.dismissNotice() }) { Text("好") }
            }
        )
    }
}

@Composable
private fun NativePage(
    visible: Boolean,
    content: @Composable () -> Unit
) {
    val alpha by animateFloatAsState(
        targetValue = if (visible) 1f else 0f,
        animationSpec = tween(durationMillis = 200),
        label = "paneAlpha"
    )
    val scale by animateFloatAsState(
        targetValue = if (visible) 1f else 0.985f,
        animationSpec = tween(durationMillis = 260),
        label = "paneScale"
    )

    Box(
        Modifier
            .fillMaxSize()
            .zIndex(if (visible) 2f else 0f)
            .graphicsLayer {
                this.alpha = alpha
                scaleX = scale
                scaleY = scale
            }
            .background(MaterialTheme.colorScheme.background)
    ) {
        content()
    }
}
