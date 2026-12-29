package com.teatt.pocket.data.chat.groupfiles

import com.teatt.pocket.core.Api
import com.teatt.pocket.core.ApiException
import com.teatt.pocket.core.SessionState
import com.teatt.pocket.data.chat.*
import kotlinx.coroutines.*
import kotlinx.serialization.json.*
import okhttp3.*
import okhttp3.HttpUrl.Companion.toHttpUrl
import okhttp3.MediaType.Companion.toMediaType
import okio.BufferedSink
import java.io.IOException
import java.io.InputStream
import java.io.OutputStream
import java.util.concurrent.TimeUnit
import kotlin.coroutines.resumeWithException

internal const val GROUP_MAX_BYTES = 2L * 1024 * 1024 * 1024
internal const val GROUP_CHUNK_BYTES = 4 * 1024 * 1024
private const val ROOT = "/api/chat/group-files"
private val downloadPath = Regex("^/api/chat/group-files/download/[a-f0-9]{32}$")
private val uploadIdPattern = Regex("^[a-f0-9]{32}$")

internal data class GroupFile(
    val id: Long, val name: String, val size: Long, val uploaderName: String,
    val downloads: Long, val createdAt: Long, val canDelete: Boolean, val url: String
) {
    companion object {
        fun parse(j: JsonObject): GroupFile {
            val file = GroupFile(j.long("id"), chatFileName(j.str("name")), j.long("size"),
                j.str("uploaderName"), j.long("downloads"), j.long("createdAt"), j.yes("canDelete"), j.str("url"))
            require(file.id > 0 && file.size in 1..GROUP_MAX_BYTES && downloadPath.matches(file.url)) {
                "群文件数据无效，请刷新"
            }
            return file
        }
    }
}
internal data class GroupFilePage(val files: List<GroupFile>, val nextOffset: Int, val hasMore: Boolean)

/** 按打开页面时的账号隔离。仅访问固定网关路径，不向下载分享地址/重定向发送凭证。 */
internal class GroupFilesApi(
    session: SessionState,
    private val base: HttpUrl = Api.BASE.toHttpUrl(),
    http: OkHttpClient = Api.http
) {
    private val token = session.token
    private val client = http.newBuilder().retryOnConnectionFailure(false).followRedirects(false)
        .followSslRedirects(false).readTimeout(120, TimeUnit.SECONDS).writeTimeout(120, TimeUnit.SECONDS).build()

    private fun request(path: String, args: Map<String, String> = emptyMap(), auth: Boolean = true): Request.Builder {
        require(path == ROOT || path.startsWith("$ROOT/"))
        val url = base.newBuilder().encodedPath(path).query(null).apply {
            args.forEach { (key, value) -> addQueryParameter(key, value) }
        }.build()
        return Request.Builder().url(url).apply {
            if (auth) header("Authorization", "Bearer $token")
        }
    }

    private suspend fun <T> exchange(req: Request, read: (Response) -> T): T =
        suspendCancellableCoroutine { cont ->
            val call = client.newCall(req)
            cont.invokeOnCancellation { call.cancel() }
            call.enqueue(object : Callback {
                override fun onFailure(call: Call, e: IOException) {
                    if (cont.isActive) cont.resumeWithException(ApiException(-1, "网络中断，请检查连接后重试"))
                }
                override fun onResponse(call: Call, response: Response) {
                    val result = runCatching {
                        response.use {
                            if (!it.isSuccessful) {
                                val msg = runCatching { it.peekBody(8192).string().asObject() }.getOrNull()
                                throw ApiException(it.code, msg?.str("error")?.takeIf(String::isNotBlank)
                                    ?: msg?.str("detail")?.takeIf(String::isNotBlank) ?: "请求失败（HTTP ${it.code}）")
                            }
                            read(it)
                        }
                    }
                    if (cont.isActive) cont.resumeWith(result)
                }
            })
        }

    private suspend fun json(req: Request): JsonObject = exchange(req) {
        val obj = it.body.string().asObject()
        if (obj.str("ok") == "false") throw ApiException(it.code, obj.str("error").ifBlank { "操作失败" })
        obj
    }

    /** 不允许凭据/503/408 等重放 init/complete。每个 PUT 只引用一个可复用的小缓冲。 */
    private fun body(buf: ByteArray, count: Int, type: String) = object : RequestBody() {
        override fun contentType() = type.toMediaType()
        override fun contentLength() = count.toLong()
        override fun isOneShot() = true
        override fun writeTo(sink: BufferedSink) { sink.write(buf, 0, count) }
    }

    private fun jsonBody(obj: JsonObject): RequestBody {
        val data = obj.toString().toByteArray()
        return body(data, data.size, "application/json; charset=utf-8")
    }

    suspend fun page(keyword: String, offset: Int = 0): GroupFilePage {
        val obj = json(request(ROOT, mapOf("keyword" to keyword.trim(), "offset" to offset.toString(),
            "limit" to "40")).get().build())
        require(obj["files"] is JsonArray) { "服务端未支持群文件列表" }
        val rows = obj.objects("files").map(GroupFile::parse)
        val next = obj.int("nextOffset")
        return GroupFilePage(rows, next, obj.yes("hasMore") && next > offset)
    }

    suspend fun delete(file: GroupFile) {
        require(file.canDelete) { "只能删除自己上传的文件，或由管理员操作" }
        json(request("$ROOT/${file.id}").delete(body(ByteArray(0), 0, "application/octet-stream")).build())
    }

    suspend fun upload(
        name: String, size: Long, open: () -> InputStream,
        progress: (Long, Long) -> Unit = { _, _ -> }
    ): GroupFile = withContext(Dispatchers.IO) {
        validateGroupSize(size)
        open().use { input ->
            val init = json(request("$ROOT/upload/init").post(jsonBody(buildJsonObject {
                put("name", chatFileName(name)); put("size", size)
            })).build())
            val id = init.str("uploadId")
            val step = init.int("chunkSize")
            val chunks = init.int("chunks")
            require(uploadIdPattern.matches(id) && step in 1..GROUP_CHUNK_BYTES &&
                chunks.toLong() == (size + step - 1) / step) { "服务端返回了无效的分片信息" }
            val buf = ByteArray(minOf(step.toLong(), size).toInt())
            var sent = 0L
            progress(0, size)
            repeat(chunks) { index ->
                ensureActive()
                val wanted = minOf(step.toLong(), size - sent).toInt()
                runInterruptible {
                    var used = 0
                    while (used < wanted) {
                        val count = input.read(buf, used, wanted - used)
                        require(count > 0) { "读取失败或文件长度已改变，请重新选择" }
                        used += count
                    }
                }
                val ack = json(request("$ROOT/upload/$id/$index")
                    .put(body(buf, wanted, "application/octet-stream")).build())
                require(ack["index"] != null && ack.int("index") == index && ack.long("size") == wanted.toLong()) {
                    "服务端未确认该分片，请重新上传"
                }
                sent += wanted
                progress(sent, size)
            }
            require(runInterruptible { input.read() } < 0) { "文件已改变，请重新选择" }
            // 完成请求可能已落库却未收到响应，绝不自动重放。
            val complete = try {
                json(request("$ROOT/upload/$id/complete").post(jsonBody(buildJsonObject {})).build())
            } catch (e: ApiException) {
                if (e.code < 0) throw ApiException(-1, "未收到合并确认，请先刷新文件列表，不要重复上传")
                throw e
            }
            GroupFile.parse(complete.obj("file"))
        }
    }

    /** SAF 输出只在成功收到正确端点的响应后打开。不把整份文件、share key 或 token 写入缓存。 */
    suspend fun download(file: GroupFile, open: () -> OutputStream, progress: (Long, Long) -> Unit = { _, _ -> }) {
        require(downloadPath.matches(file.url)) { "下载地址无效，请刷新列表" }
        validateGroupSize(file.size)
        exchange(request(file.url, auth = false).get().build()) { r ->
            val len = r.body.contentLength()
            require(len < 0 || len == file.size) { "文件长度已改变，请刷新后重试" }
            r.body.byteStream().use { input ->
                open().use { out ->
                    val buf = ByteArray(64 * 1024)
                    var done = 0L
                    var notified = 0L
                    while (true) {
                        val n = input.read(buf)
                        if (n < 0) break
                        require(n > 0 && done + n <= file.size) { "下载大小异常，已停止" }
                        out.write(buf, 0, n)
                        done += n
                        if (done - notified >= 512 * 1024 || done == file.size) {
                            progress(done, file.size)
                            notified = done
                        }
                    }
                    require(done == file.size) { "下载不完整，请重新保存" }
                }
            }
        }
    }
}

internal fun validateGroupSize(size: Long) {
    require(size > 0) { "不能上传空文件" }
    require(size <= GROUP_MAX_BYTES) { "单个群文件不能超过 2 GiB" }
}
