package com.teatt.pocket.feature.appearance

import com.teatt.pocket.data.*
import com.teatt.pocket.ui.motion.Appearance
import com.teatt.pocket.ui.motion.Rose
import kotlinx.serialization.json.*
import org.junit.Assert.*
import org.junit.Test

class AccountAppearanceTest {
    private val remote = RemoteAppearance(Json.parseToJsonElement("""{
      "theme":"Dark","uiColor":"#Ff00b899","uiColorAnimated":true,"customBackgroundEnabled":true,
      "customBackgroundOpacity":0.65,"future":{"v":[2,3]},
      "background":{"url":"/uploads/backgrounds/user-4-abcd.jpg","sha256":"hash"}
    }""").jsonObject, 77)
    @Test fun importOnlyTouchesSharedPalette() {
        val mine = Appearance(haptics = false, effects = 1, saver = true, hz = 60, wallFile = "local")
        assertEquals(mine.copy(rgb = 0x00b899, night = 2), remote.applyTheme(mine))
        assertTrue(remote.enabled); assertEquals(.65f, remote.opacity, .0001f)
        assertEquals("hash", remote.imageSha); assertTrue(imageAsset(remote.imagePath, "backgrounds"))
    }
    @Test fun takesWindowsArgbAndLegacyRgbRejectsBrokenColors() {
        assertEquals(0x125db4, parseCloudColor("#FF125DB4"))
        assertEquals(0x125db4, parseCloudColor("#125DB4"))
        for (s in listOf("#", "#ffff", "FF00112233", "zzzzzz")) assertNull(parseCloudColor(s))
        fun read(raw: String) = RemoteAppearance(Json.parseToJsonElement(raw).jsonObject, 0).applyTheme(Appearance(rgb = 9))
        assertEquals(9, read("{}").rgb)
        assertEquals(Rose, read("""{"uiColor":null}""").rgb)
        assertEquals(2, read("""{"theme":"Custom","uiColor":"#FF111111"}""").night)
        assertEquals(1, read("""{"theme":"Custom","uiColor":"#FFFFFFFF"}""").night)
    }
    @Test fun cloudPaletteMergePreservesForeignAndMotionKeys() {
        val out = remote.merge(theme = Appearance(rgb = 0x003421, night = 1, saver = true, hz = 60))["settings"]!!.jsonObject
        assertEquals("Light", out["theme"]?.plain()); assertEquals("#FF003421", out["uiColor"]?.plain())
        for (key in listOf("future","customBackgroundEnabled","customBackgroundOpacity","uiColorAnimated")) assertEquals(remote.settings[key], out[key])
        assertFalse(out.containsKey("background")); assertFalse(out.containsKey("hz")); assertFalse(out.containsKey("saver"))
    }
    @Test fun disablingWallDoesNotDeleteOrChangeColorsAndOpacityClamps() {
        val out = remote.merge(backgroundEnabled = false, alpha = 2f)["settings"]!!.jsonObject
        assertEquals("false", out["customBackgroundEnabled"]?.plain()); assertEquals(.9f, out["customBackgroundOpacity"]!!.jsonPrimitive.float, 0f)
        assertEquals(remote.settings["theme"], out["theme"]); assertEquals(remote.settings["uiColor"], out["uiColor"])
    }
    @Test fun onlyFirstPartyImagePathsFromCorrectDirectoryAreRead() {
        assertTrue(imageAsset("/uploads/wallpapers/9223372-deadbe.PNG","wallpapers"))
        for (path in listOf("/uploads/wallpapers/.bad.jpg", "/uploads/wallpapers/../../x.png", "https://elsewhere/x.png",
            "/uploads/wallpapers/x.mp4", "/uploads/wallpapers/x.jpg?next=evil", "/uploads/backgrounds/user-a.jpg", "/uploads/wallpapers/%2F..%2Fx.png"))
            assertFalse(path, imageAsset(path,"wallpapers"))
    }
}
