package com.teatt.pocket.data.chat

import android.content.Context
import android.net.Uri
import android.provider.OpenableColumns
import android.webkit.MimeTypeMap
import com.teatt.pocket.core.Api
import com.teatt.pocket.core.ApiException
import com.teatt.pocket.core.SessionState
import kotlinx.coroutines.*
import kotlinx.serialization.json.*
import okhttp3.*
import okhttp3.HttpUrl.Companion.toHttpUrl
import okhttp3.MediaType.Companion.toMediaType
import okio.BufferedSink
import java.io.File
import java.io.IOException
import java.util.UUID
import java.util.concurrent.TimeUnit
import kotlin.coroutines.resumeWithException

data class UploadSource(val file: File, val name: String, val mime: String)

internal fun chatFileName(name: String) = name.substringAfterLast('/').substringAfterLast('\\')
    .replace(Regex("[\\p{Cntrl}]"), "").trim().takeLast(180).ifBlank { "附件" }

suspend fun stageAttachment(context: Context, uid: Int, uri: Uri, sticker: Boolean): UploadSource =
    withContext(Dispatchers.IO) {
        val resolver = context.contentResolver
        val mime = resolver.getType(uri) ?: "application/octet-stream"
        val ext = MimeTypeMap.getSingleton().getExtensionFromMimeType(mime)
        val name = resolver.query(uri, arrayOf(OpenableColumns.DISPLAY_NAME), null, null, null)
            ?.use { if (it.moveToFirst()) it.getString(0) else null }
            ?.let(::chatFileName) ?: "附件"
        val display = if ('.' !in name && ext != null) "$name.$ext" else name
        val dest = File(context.filesDir, "chat-out/$uid/${UUID.randomUUID()}")
        dest.parentFile?.mkdirs()
        try {
            val limit = if (sticker) MAX_STICKER else MAX_ATTACHMENT
            requireNotNull(resolver.openInputStream(uri)) { "无法读取文件" }.use { input ->
                dest.outputStream().use { out ->
                    val buffer = ByteArray(64 * 1024)
                    var size = 0L
                    while (true) {
                        ensureActive()
                        val count = input.read(buffer)
                        if (count < 0) break
                        size += count
                        require(size <= limit) { "文件不能超过 ${limit / 1024 / 1024} MiB" }
                        out.write(buffer, 0, count)
                    }
                    require(size > 0) { "文件为空" }
                }
            }
            UploadSource(dest, display, mime)
        } catch (e: Exception) {
            dest.delete()
            throw e
        }
    }

/** 文件按流上传。取消协程同时取消 OkHttp 调用，业务 POST 不做传输层自动重试。 */
class ChatApi(
    private val session: SessionState,
    private val base: HttpUrl = Api.BASE.toHttpUrl(),
    http: OkHttpClient = Api.http
) {
    private val client = http.newBuilder().retryOnConnectionFailure(false)
        .followRedirects(false).writeTimeout(90, TimeUnit.SECONDS).build()

    fun socketRequest(): Request = Request.Builder().url(
        base.newBuilder().addPathSegment("ws").addQueryParameter("jwt", session.token)
            .addQueryParameter("deviceId", "android").build()
    ).build()

    private fun request(path: String, args: Map<String, String> = emptyMap()): Request.Builder {
        require(path.startsWith("/api/"))
        val url = base.newBuilder().encodedPath(path).apply {
            args.forEach { (key, value) -> addQueryParameter(key, value) }
        }.build()
        return Request.Builder().url(url).header("Authorization", "Bearer ${session.token}")
    }

    private suspend fun fetch(req: Request): JsonObject = suspendCancellableCoroutine { continuation ->
        val call = client.newCall(req)
        continuation.invokeOnCancellation { call.cancel() }
        call.enqueue(object : Callback {
            override fun onFailure(call: Call, e: IOException) {
                continuation.resumeWithException(ApiException(-1, "网络连接失败，请稍后重试"))
            }

            override fun onResponse(call: Call, response: Response) {
                val result = runCatching {
                    response.use {
                        val raw = it.body.string()
                        val obj = runCatching { raw.asObject() }.getOrNull()
                        if (!it.isSuccessful || obj == null || obj.str("ok") == "false") {
                            val reason = listOf("detail", "error", "msg").firstNotNullOfOrNull { field ->
                                obj?.str(field)?.takeIf(String::isNotBlank)
                            }
                            throw ApiException(it.code, reason ?: "请求失败（${it.code}）")
                        }
                        obj
                    }
                }
                continuation.resumeWith(result)
            }
        })
    }

    suspend fun get(path: String, args: Map<String, String> = emptyMap()) = fetch(request(path, args).build())

    suspend fun post(path: String, payload: JsonObject = buildJsonObject {}): JsonObject {
        val bytes = payload.toString().toByteArray()
        // 503 + Retry-After: 0 也不应重放红包、抽卡、积分等有副作用的交易。
        val body = object : RequestBody() {
            override fun contentType() = "application/json; charset=utf-8".toMediaType()
            override fun contentLength() = bytes.size.toLong()
            override fun isOneShot() = true
            override fun writeTo(sink: BufferedSink) { sink.write(bytes) }
        }
        return fetch(request(path).post(body).build())
    }

    suspend fun deleteSticker(id: Long) = fetch(request("/api/stickers/$id").delete().build())

    suspend fun history(
        room: String,
        before: ReadPosition? = null,
        after: ReadPosition? = null,
        around: Long = 0,
        limit: Int = PAGE_SIZE
    ) = get("/api/history", buildMap {
        put("room", room)
        put("limit", limit.toString())
        if (around != 0L) put("around", around.toString())
        before?.let {
            put("before_ts", it.at.toString())
            put("before", it.id.toString())
        }
        after?.let {
            put("after_ts", it.at.toString())
            put("after", it.id.toString())
        }
    })

    suspend fun upload(source: UploadSource, sticker: Boolean, progress: (Int) -> Unit): JsonObject {
        val size = source.file.length()
        require(size > 0 && size <= (if (sticker) MAX_STICKER else MAX_ATTACHMENT)) { "文件已丢失或过大，请重新选择" }
        val content = object : RequestBody() {
            override fun contentType() = source.mime.toMediaType()
            override fun contentLength() = size
            override fun isOneShot() = true
            override fun writeTo(sink: BufferedSink) {
                source.file.inputStream().use { input ->
                    val buffer = ByteArray(64 * 1024)
                    var sent = 0L
                    var last = -1
                    while (true) {
                        val count = input.read(buffer)
                        if (count < 0) break
                        sink.write(buffer, 0, count)
                        sent += count
                        val step = (sent * 100 / size).toInt()
                        if (step != last) progress(step)
                        last = step
                    }
                }
            }
        }
        val body = MultipartBody.Builder().setType(MultipartBody.FORM)
            .addFormDataPart("file", source.name, content).build()
        return fetch(request(if (sticker) "/api/stickers" else "/api/upload").post(body).build())
    }

    /** 系统文档选择器提供保存位置，不申请共享存储权限，不给外部地址附带登录凭据。 */
    suspend fun download(context: Context, filePath: String, destination: Uri, progress: (Int) -> Unit) =
        withContext(Dispatchers.IO) {
            val url = requireNotNull(base.resolve(filePath))
            require(url.scheme == base.scheme && url.host == base.host && url.port == base.port) { "仅支持站内附件" }
            val call = client.newCall(Request.Builder().url(url).build())
            suspendCancellableCoroutine { continuation ->
                continuation.invokeOnCancellation { call.cancel() }
                call.enqueue(object : Callback {
                    override fun onFailure(call: Call, e: IOException) {
                        continuation.resumeWithException(IOException("下载失败"))
                    }
                    override fun onResponse(call: Call, response: Response) {
                        continuation.resumeWith(runCatching {
                            response.use {
                                check(it.isSuccessful) { "文件暂不可用" }
                                val length = it.body.contentLength()
                                val stream = it.body.byteStream()
                                requireNotNull(context.contentResolver.openOutputStream(destination)).use { output ->
                                    val bytes = ByteArray(64 * 1024)
                                    var received = 0L
                                    while (true) {
                                        if (!continuation.isActive) throw CancellationException()
                                        val n = stream.read(bytes)
                                        if (n < 0) break
                                        output.write(bytes, 0, n)
                                        received += n
                                        if (length > 0) progress((received * 100 / length).toInt())
                                    }
                                }
                            }
                            Unit
                        })
                    }
                })
            }
        }
}
