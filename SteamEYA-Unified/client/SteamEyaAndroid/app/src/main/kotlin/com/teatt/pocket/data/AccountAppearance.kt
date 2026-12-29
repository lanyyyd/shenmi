package com.teatt.pocket.data

import android.content.Context
import android.graphics.Bitmap
import android.graphics.BitmapFactory
import android.graphics.Matrix
import android.media.ExifInterface
import android.net.Uri
import com.teatt.pocket.core.Api
import com.teatt.pocket.core.Session
import com.teatt.pocket.ui.motion.Appearance
import com.teatt.pocket.ui.motion.Rose
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.currentCoroutineContext
import kotlinx.coroutines.ensureActive
import kotlinx.coroutines.suspendCancellableCoroutine
import kotlinx.coroutines.withContext
import kotlinx.serialization.json.*
import okhttp3.*
import java.io.File
import java.io.IOException
import java.io.InputStream
import java.security.MessageDigest
import java.util.UUID
import java.util.Locale
import kotlin.math.pow

/** Go stores the whole object, not a patch. Preserve other clients' keys, and don't push anything merely by entering settings. */
internal data class RemoteAppearance(val settings: JsonObject, val updated: Long) {
    val bg get() = settings["background"] as? JsonObject
    val imagePath get() = bg?.get("url")?.plain().orEmpty()
    val imageSha get() = bg?.get("sha256")?.plain().orEmpty()
    val enabled get() = settings["customBackgroundEnabled"]?.plain()?.toBooleanStrictOrNull() ?: false
    val opacity get() = settings["customBackgroundOpacity"]?.plain()?.toFloatOrNull()?.takeIf { it.isFinite() }?.coerceIn(.1f, .9f) ?: .4f
    fun applyTheme(local: Appearance): Appearance {
        val rgb = settings["uiColor"]?.let {
            if (it == JsonNull) Rose else parseCloudColor(it.plain())
        } ?: local.rgb
        val night = when (settings["theme"]?.plain()?.lowercase(Locale.ROOT)) {
            "light" -> 1
            "dark" -> 2
            "default" -> 0
            // Windows custom uses the seed's perceived brightness.
            "custom" -> if (customLuminance(rgb) < .18) 2 else 1
            else -> local.night
        }
        return local.copy(rgb = rgb, night = night)
    }
    fun merge(theme: Appearance? = null, backgroundEnabled: Boolean? = null, alpha: Float? = null) = buildJsonObject {
        putJsonObject("settings") {
            settings.forEach { (key, value) -> if (key != "background") put(key, value) } // File is managed by Go.
            theme?.let {
                put("theme", listOf("Default", "Light", "Dark").getOrElse(it.night) { "Default" })
                put("uiColor", "#FF%06X".format(Locale.ROOT, it.rgb and 0xffffff))
            }
            backgroundEnabled?.let { put("customBackgroundEnabled", it) }
            alpha?.let { put("customBackgroundOpacity", it.coerceIn(.1f, .9f)) }
        }
    }
}
private fun customLuminance(rgb: Int): Double {
    fun linear(channel: Int): Double {
        val x = channel / 255.0
        return if (x <= .04045) x / 12.92 else ((x + .055) / 1.055).pow(2.4)
    }
    return .2126 * linear((rgb shr 16) and 255) + .7152 * linear((rgb shr 8) and 255) + .0722 * linear(rgb and 255)
}
internal fun JsonElement.plain(): String? = (this as? JsonPrimitive)?.contentOrNull
internal fun parseCloudColor(input: String?): Int? = input?.removePrefix("#")
    ?.takeIf { it.matches(Regex("(?:[0-9a-fA-F]{6}|[0-9a-fA-F]{8})")) }?.takeLast(6)?.toIntOrNull(16)
private const val LIMIT = 60L * 1024 * 1024
internal fun imageAsset(path: String, folder: String): Boolean =
    folder in setOf("wallpapers", "backgrounds") &&
        path.matches(Regex("/uploads/$folder/[A-Za-z0-9][A-Za-z0-9_.-]*\\.(?i:png|jpg|jpeg|webp|gif|bmp)"))
internal data class GalleryImage(val title: String, val path: String)
internal fun accountImage(ctx: Context, uid: Int, name: String): File? {
    if (uid <= 0 || !name.matches(Regex("[0-9a-f-]{36}\\.jpg"))) return null
    return File(File(ctx.filesDir, "static-wall/$uid"), name)
}
private fun sameSession(token: String, uid: Int? = null) {
    check(token.isNotEmpty() && Session.state.value.let { it.token == token && (uid == null || it.userId == uid) }) { "账号已切换，未应用更改" }
}
internal object AccountAppearanceApi {
    suspend fun fetch(token: String): RemoteAppearance {
        sameSession(token)
        val obj = Api.format.parseToJsonElement(Api.get("/api/client-settings", token)).jsonObject
        sameSession(token)
        require(obj["ok"]?.plain() == "true") { "服务端不支持账户外观" }
        return RemoteAppearance(obj["settings"] as? JsonObject ?: JsonObject(emptyMap()), obj["updatedAt"]?.plain()?.toLongOrNull() ?: 0)
    }
    suspend fun list(token: String): List<GalleryImage> {
        sameSession(token)
        val obj = Api.format.parseToJsonElement(Api.get("/api/wallpapers", token)).jsonObject
        sameSession(token)
        return (obj["wallpapers"] as? JsonArray).orEmpty().mapNotNull {
            val row = it as? JsonObject ?: return@mapNotNull null
            val path = row["url"]?.plain().orEmpty()
            if (!imageAsset(path, "wallpapers")) null else GalleryImage(row["title"]?.plain().orEmpty(), path)
        }
    }
    /** Refetch immediately before PUT: Web/desktop settings outside the changed group remain untouched. */
    suspend fun save(token: String, observed: RemoteAppearance, value: Appearance? = null, enabled: Boolean? = null, opacity: Float? = null) {
        val latest = fetch(token)
        check(latest.updated == observed.updated && latest.settings == observed.settings) { "另一台设备刚修改了账户外观。请刷新后重新确认。" }
        Api.putJson("/api/client-settings", latest.merge(value, enabled, opacity).toString(), token)
    }
    suspend fun publishImage(ctx: Context, token: String, uid: Int, local: Appearance, observed: RemoteAppearance) {
        val file = accountImage(ctx, uid, local.wallFile)?.takeIf { it.isFile && it.length() in 1L..8L*1024*1024 }
            ?: error("本机没有可上传的静态图片")
        val latest = fetch(token)
        check(latest.updated == observed.updated && latest.settings == observed.settings) { "另一台设备已修改账户外观，请刷新后重新确认。" }
        val bytes = withContext(Dispatchers.IO) { file.readBytes() } // Generated JPEG <= 8 MiB; original SAF stream is never put into RAM.
        sameSession(token, uid)
        Api.postFile("/api/client-settings/background", "file", "wallpaper.jpg", "image/jpeg", bytes, token = token)
        try {
            val now = fetch(token)
            val expectedSha = withContext(Dispatchers.Default) { MessageDigest.getInstance("SHA-256").digest(bytes).hexDigest() }
            check(now.imageSha.equals(expectedSha, true)) { "账户壁纸刚被另一端更换" }
            save(token, now, enabled = true, opacity = local.wallAlpha)
        } catch (e: kotlinx.coroutines.CancellationException) { throw e }
        catch (e: Exception) { error("图片已上传，但启用或同步透明度未完成：${e.message ?: "请刷新后重试"}") }
    }
    suspend fun deleteImage(token: String, observed: RemoteAppearance) {
        val latest = fetch(token)
        check(latest.updated == observed.updated && latest.settings == observed.settings && latest.imagePath.isNotEmpty()) {
            "账户壁纸已改变，请刷新后重新确认。"
        }
        Api.delete("/api/client-settings/background", token = token)
        try {
            // Another device may just have uploaded a replacement. Never disable that newer file.
            val now = fetch(token)
            if (now.imagePath.isEmpty() && now.enabled) save(token, now, enabled = false)
        } catch (e: kotlinx.coroutines.CancellationException) { throw e }
        catch (_: Exception) { error("已请求删除账户壁纸，暂未确认启用状态。请刷新检查。") }
    }
    suspend fun importUri(ctx: Context, uid: Int, token: String, uri: Uri): String = withContext(Dispatchers.IO) {
        sameSession(token, uid)
        val raw = File.createTempFile("wall-", ".source", ctx.cacheDir)
        try {
            requireNotNull(ctx.contentResolver.openInputStream(uri)) { "无法读取所选图片" }.use { input ->
                val job = currentCoroutineContext()
                copyBounded(input, raw) { job.ensureActive() }
            }
            sameSession(token, uid)
            render(ctx, uid, raw)
        } finally { raw.delete() }
    }
    suspend fun importRemote(ctx: Context, uid: Int, token: String, path: String, folder: String, sha: String = ""): String = withContext(Dispatchers.IO) {
        sameSession(token, uid)
        require(imageAsset(path, folder)) { "安卓聊天仅支持静态图片，不播放账户的视频背景" }
        val raw = File.createTempFile("wall-", ".source", ctx.cacheDir)
        try {
            val digest = download(path, raw)
            if (sha.isNotBlank()) check(sha.equals(digest, true)) { "图片校验失败，请重新同步" }
            sameSession(token, uid)
            render(ctx, uid, raw)
        } finally { raw.delete() }
    }
    private val images by lazy { Api.http.newBuilder().followRedirects(false).followSslRedirects(false).build() }
    private suspend fun download(path: String, target: File): String = suspendCancellableCoroutine { co ->
        // Static /uploads assets do not need a bearer token; never send it to an image source.
        val call = images.newCall(Request.Builder().url(Api.url(path)).build())
        co.invokeOnCancellation { call.cancel() }
        call.enqueue(object : Callback {
            override fun onFailure(call: Call, e: IOException) {
                co.resumeWith(Result.failure(IOException("下载壁纸失败")))
            }
            override fun onResponse(call: Call, response: Response) = co.resumeWith(runCatching {
                response.use {
                    check(it.isSuccessful) { "壁纸暂不可用（${it.code}）" }
                    check(it.body.contentLength() <= LIMIT) { "壁纸不能超过 60 MiB" }
                    it.body.byteStream().use { input ->
                        copyBounded(input, target) { if (!co.isActive) throw kotlinx.coroutines.CancellationException() }
                    }
                }
            })
        })
    }
    private fun copyBounded(input: InputStream, output: File, checkActive: () -> Unit): String {
        val sha = MessageDigest.getInstance("SHA-256")
        var count = 0L
        output.outputStream().buffered().use { out ->
            val buf = ByteArray(64 * 1024)
            while (true) {
                checkActive()
                val n = input.read(buf)
                if (n < 0) break
                count += n
                require(count <= LIMIT) { "图片不能超过 60 MiB" }
                out.write(buf, 0, n); sha.update(buf, 0, n)
            }
        }
        require(count > 0) { "图片为空" }
        return sha.digest().hexDigest()
    }

    private fun render(ctx: Context, uid: Int, file: File): String {
        val options = BitmapFactory.Options().apply { inJustDecodeBounds = true }
        BitmapFactory.decodeFile(file.path, options)
        val w = options.outWidth; val h = options.outHeight
        require(w > 0 && h > 0 && maxOf(w, h) <= 65536 && w.toLong() * h <= 200_000_000L) { "不是受支持的图片或尺寸过大" }
        var sample = 1
        while (maxOf(w, h).toLong() > 2048L * sample) sample *= 2
        val bitmap = requireNotNull(BitmapFactory.decodeFile(file.path, BitmapFactory.Options().apply { inSampleSize = sample })) { "解码图片失败" }
        val o = runCatching { ExifInterface(file.path).getAttributeInt(ExifInterface.TAG_ORIENTATION, 1) }.getOrDefault(1)
        val matrix = Matrix().apply {
            when(o) { 2 -> setScale(-1f,1f); 3 -> setRotate(180f); 4 -> setScale(1f,-1f)
                5 -> { setRotate(90f); postScale(-1f,1f) }; 6 -> setRotate(90f)
                7 -> { setRotate(-90f); postScale(-1f,1f) }; 8 -> setRotate(-90f) }
        }
        val fixed = if (matrix.isIdentity) bitmap else Bitmap.createBitmap(bitmap, 0, 0, bitmap.width, bitmap.height, matrix, true)
        val name = "${UUID.randomUUID()}.jpg"
        val dest = requireNotNull(accountImage(ctx, uid, name))
        try {
            dest.parentFile?.mkdirs()
            dest.outputStream().use { check(fixed.compress(Bitmap.CompressFormat.JPEG, 86, it)) { "无法保存图片" } }
            require(dest.length() in 1L..8L*1024*1024) { "处理后的图片过大" }
            return name
        } catch (e: Exception) { dest.delete(); throw e }
        finally { if (fixed !== bitmap) fixed.recycle(); bitmap.recycle() }
    }
}
private fun ByteArray.hexDigest() = joinToString("") { "%02x".format(Locale.ROOT, it.toInt() and 255) }
