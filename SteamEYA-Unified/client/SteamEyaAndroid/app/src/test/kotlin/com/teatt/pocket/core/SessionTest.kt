package com.teatt.pocket.core

import android.app.Application
import kotlinx.coroutines.runBlocking
import org.junit.Assert.*
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.RuntimeEnvironment
import org.robolectric.annotation.Config

@RunWith(RobolectricTestRunner::class)
@Config(sdk = [35], application = Application::class)
class SessionTest {
    @Test fun durableLogoutAndLateAccountResponsesAreIsolated(): Unit = runBlocking {
        val context = RuntimeEnvironment.getApplication()
        Session.init(context)
        try {
            Session.save(LoginDto("first", user=UserDto(11,"alice","Alice")))
            assertEquals(11, Session.state.value.userId)
            Session.clear("first")
            Session.init(context)
            assertFalse(Session.state.value.loggedIn)
            Session.save(LoginDto("second", user=UserDto(12,"bob","Bob")))
            Session.updateNickname("late nickname", "first")
            Session.updateAvatar("/late.png", "first")
            Session.updateUser(UserDto(11,"alice","late profile"), "first")
            Session.clear("first")
            assertEquals("second", Session.token())
            assertEquals("Bob", Session.state.value.nickname)
            assertTrue(Session.state.value.avatar.isEmpty())
            Session.updateUser(UserDto(12,"bob","Updated",title="星星",titleColor="#aabbcc"), "second")
            Session.init(context)
            assertEquals("Updated", Session.state.value.nickname)
            assertEquals("星星", Session.state.value.title)
        } finally { Session.clear() }
    }
}
