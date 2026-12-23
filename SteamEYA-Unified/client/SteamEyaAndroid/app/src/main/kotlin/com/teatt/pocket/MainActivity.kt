package com.teatt.pocket

import android.content.Intent
import com.teatt.pocket.ui.motion.interactionRate
import android.os.Bundle
import androidx.compose.runtime.mutableStateOf
import com.teatt.pocket.feature.chat.notification.ChatTarget
import androidx.activity.ComponentActivity
import androidx.activity.compose.setContent
import androidx.compose.animation.AnimatedContent
import androidx.compose.animation.core.tween
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.animation.togetherWith
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Surface
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.ui.Modifier
import com.teatt.pocket.core.Session
import com.teatt.pocket.feature.LoginScreen
import com.teatt.pocket.feature.RootScreen
import com.teatt.pocket.ui.PocketTheme

class MainActivity : ComponentActivity() {

    private val chatTarget = mutableStateOf<ChatTarget?>(null)

    override fun onNewIntent(intent: Intent) {
        super.onNewIntent(intent)
        chatTarget.value = ChatTarget.parse(intent)
    }

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        if (savedInstanceState == null) chatTarget.value = ChatTarget.parse(intent)

        setContent {
            val state by Session.state.collectAsState()
            PocketTheme(userId = state.userId) {
                val motion = com.teatt.pocket.ui.motion.LocalMotion.current
                val pulse = com.teatt.pocket.ui.motion.LocalPulse.current

                Surface(
                    modifier = Modifier.fillMaxSize().interactionRate(pulse),
                    color = MaterialTheme.colorScheme.background
                ) {
                    AnimatedContent(
                        targetState = state.loggedIn,
                        transitionSpec = {
                            fadeIn(tween(motion.ms(260))) togetherWith fadeOut(tween(motion.ms(180)))
                        },
                        label = "authSwitch"
                    ) { loggedIn ->
                        if (loggedIn) {
                            RootScreen(
                                onLoggedOut = { chatTarget.value = null },
                                target = chatTarget.value,
                                consumeTarget = { chatTarget.value = null }
                            )
                        } else {
                            LoginScreen(onLoggedIn = { /* Session.save 后 StateFlow 自动切换 */ })
                        }
                    }
                }
            }
        }
    }
}
