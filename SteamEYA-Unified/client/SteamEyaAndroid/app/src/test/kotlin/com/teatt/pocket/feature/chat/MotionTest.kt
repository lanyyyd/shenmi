package com.teatt.pocket.feature.chat

import android.app.Application
import com.teatt.pocket.data.chat.ChatMessage
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.luminance
import com.teatt.pocket.feature.profile.hex
import com.teatt.pocket.feature.profile.parseHex
import com.teatt.pocket.ui.motion.*
import com.teatt.pocket.ui.palette
import org.junit.Assert.*
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.RuntimeEnvironment
import org.robolectric.annotation.Config

@RunWith(RobolectricTestRunner::class)
@Config(sdk = [35], application = Application::class)
class MotionTest {
    @Test fun ackAndStreamFinishKeepTheirBubbleIdentity() {
        val pending = ChatMessage("group", 17, "me", 1000, clientId = "local-01")
        val ack = pending.copy(id = 88L)
        assertEquals(pending.bubbleKey(17), ack.bubbleKey(17))
        assertNotEquals(ack.bubbleKey(17), ack.copy(fromId = 18).bubbleKey(17))
        val ai = pending.copy(fromId = 29, clientId = "", streamId = "s")
        assertEquals(ai.bubbleKey(17), ai.copy(id = 89L).bubbleKey(17))
    }

    @Test fun rateSelectionUsesAdvertisedValuesAndNeverExceedsPreference() {
        val modes = listOf(59.94f, 90f, 119.88f, 144f)
        assertEquals(119.88f, selectRate(modes, 0, false))
        assertEquals(59.94f, selectRate(modes, 60, false))
        assertEquals(90f, selectRate(modes, 90, false))
        assertEquals(119.88f, selectRate(modes, 120, false))
        assertEquals(60f, selectRate(listOf(120f, 60f), 90, false))
        assertEquals(90f, selectRate(listOf(90f, 60f), 120, false))
        assertEquals(59.94f, selectRate(modes, 120, true))
        assertEquals(0f, selectRate(emptyList(), 120, false))
        assertEquals(0f, selectRate(listOf(144f), 0, false))
    }

    @Test fun reducedAndDisabledModes() {
        val off = Motion(Appearance(effects = 0))
        val os = Motion(system = false)
        for (m in listOf(off, os)) {
            assertFalse(m.full)
            assertEquals(0, m.ms(300))
            assertEquals(0f, m.amount)
        }
        for (m in listOf(Motion(Appearance(saver = true)), Motion(Appearance(effects = 1)))) {
            assertTrue(m.enabled)
            assertFalse(m.full)
            assertTrue(m.ms(300) in 1..110)
        }
        assertTrue(Motion(Appearance(strength = 0)).amount < Motion(Appearance(strength = 2)).amount)
    }

    @Test fun preferencesAreIsolatedAndSurviveRecreation() {
        val c = RuntimeEnvironment.getApplication()
        val selected = Appearance(rgb = 0x00B89A, night = 2, strength = 0, effects = 1, hz = 90,
            media = false, messages = false, saver = true, haptics = false)
        AppearanceStore(c, 41).write(selected)
        assertEquals(selected, AppearanceStore(c, 41).read())
        assertEquals(Appearance(), AppearanceStore(c, 42).read())
        AppearanceStore(c, 41).write(Appearance())
        assertEquals(Appearance(), AppearanceStore(c, 41).read())
    }

    @Test fun hexRoundTripRejectsPartialOrTransparentValues() {
        for (color in listOf(0, 0x001012, 0xffffff, 0xAB1221)) assertEquals(color, parseHex(hex(color)))
        assertEquals(0x00ffff, parseHex("00FFFF"))
        for (bad in listOf("#", "#abc", "12345", "#GGff00", "FF001122")) assertNull(parseHex(bad))
    }

    @Test fun customColorsRetainContrast() {
        fun contrast(x: Color, y: Color) = (maxOf(x.luminance(), y.luminance()) + .05f) /
            (minOf(x.luminance(), y.luminance()) + .05f)
        for (night in listOf(false, true)) for (color in listOf(0, 0xffffff, 0xFFFF00, 0x00FFFF, 0x0000FF, 0xAAAAAA, 0x166766)) {
            val scheme = palette(color, night)
            assertTrue(contrast(scheme.primary, scheme.onPrimary) >= 4.5f)
            assertTrue(contrast(scheme.primaryContainer, scheme.onPrimaryContainer) >= 4.5f)
            assertTrue(contrast(scheme.primary, scheme.surface) >= 4.5f)
        }
    }
}
