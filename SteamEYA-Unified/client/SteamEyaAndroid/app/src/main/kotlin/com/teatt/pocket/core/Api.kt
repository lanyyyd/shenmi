package com.teatt.pocket.core

import com.teatt.pocket.BuildConfig
import kotlinx.coroutines.suspendCancellableCoroutine
import kotlinx.serialization.SerialName
import kotlinx.serialization.decodeFromString
import kotlinx.serialization.Serializable
import kotlinx.serialization.json.Json
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import okhttp3.Call
import okhttp3.Callback
import okhttp3.HttpUrl.Companion.toHttpUrl
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.MultipartBody
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.RequestBody
import okhttp3.RequestBody.Companion.toRequestBody
import okhttp3.Response
import okio.BufferedSink
import kotlin.coroutines.resumeWithException
import java.io.IOException
import java.util.concurrent.TimeUnit

/** 服务端返回的业务错误（HTTP 非 2xx 或 ok=false）。 */
class ApiException(val code: Int, override val message: String) : Exception(message)

/**
 * 统一网关。生产走 chat.teatt.top（HTTPS + HTTP/2 + WebSocket 都已验证可用），
 * 离线本机网关是另一条链，安卓暂不支持。
 */
object Api {

    private const val PRODUCTION_BASE = "https://chat.teatt.top"
    @Volatile private var debugBase: String? = null
    val BASE: String get() = debugBase ?: PRODUCTION_BASE

    /** Only debuggable builds may override with a loopback/emulator host; never in release. */
    fun useLocalGatewayForTests(url: String?) {
        check(BuildConfig.DEBUG) { "仅调试版本支持本地网关" }
        debugBase = url?.toHttpUrl()?.also {
            require(it.host in setOf("127.0.0.1", "localhost", "::1", "10.0.2.2") &&
                it.username.isEmpty() && it.password.isEmpty() && it.encodedPath == "/" &&
                it.query == null && it.fragment == null) { "仅支持本地测试网关" }
        }?.toString()?.trimEnd('/')
    }

    private val json = Json {
        ignoreUnknownKeys = true
        isLenient = true
        coerceInputValues = true
    }

    private val client = OkHttpClient.Builder()
        .connectTimeout(12, TimeUnit.SECONDS)
        .readTimeout(30, TimeUnit.SECONDS)
        .writeTimeout(30, TimeUnit.SECONDS)
        .retryOnConnectionFailure(true)
        .build()

    // Non-idempotent requests must not be transparently replayed after a disconnect or redirect.
    private val mutationClient = client.newBuilder().retryOnConnectionFailure(false)
        .followRedirects(false).followSslRedirects(false).build()

    val http: OkHttpClient get() = client
    val format: Json get() = json

    fun url(path: String): String = if (path.startsWith("http")) path else BASE + path

    /** 把服务端返回的相对路径（/uploads/xxx）拼成可直接加载的绝对地址。 */
    fun absolute(path: String?): String? {
        if (path.isNullOrBlank()) return null
        return if (path.startsWith("http")) path else BASE + path
    }

    suspend fun get(path: String, token: String? = null, query: Map<String, String> = emptyMap()): String {
        val builder = Request.Builder().url(buildUrl(path, query)).get()
        token?.let { builder.header("Authorization", "Bearer $it") }
        return execute(builder.build())
    }

    suspend fun delete(path: String, query: Map<String, String> = emptyMap(), token: String? = null): String {
        val builder = Request.Builder().url(buildUrl(path, query)).delete(oneShot(ByteArray(0).toRequestBody(null)))
        token?.let { builder.header("Authorization", "Bearer $it") }
        return execute(builder.build())
    }

    suspend fun postJson(path: String, body: String, token: String? = null): String {
        val builder = Request.Builder()
            .url(buildUrl(path, emptyMap()))
            .post(oneShot(body.toRequestBody(JSON)))
        token?.let { builder.header("Authorization", "Bearer $it") }
        return execute(builder.build())
    }

    suspend fun putJson(path: String, body: String, token: String? = null): String {
        val builder = Request.Builder()
            .url(buildUrl(path, emptyMap()))
            .put(oneShot(body.toRequestBody(JSON)))
        token?.let { builder.header("Authorization", "Bearer $it") }
        return execute(builder.build())
    }

    suspend fun postForm(path: String, parts: Map<String, String>, token: String? = null): String {
        val form = MultipartBody.Builder().setType(MultipartBody.FORM)
        parts.forEach { (k, v) -> form.addFormDataPart(k, v) }
        val builder = Request.Builder().url(buildUrl(path, emptyMap())).post(oneShot(form.build()))
        token?.let { builder.header("Authorization", "Bearer $it") }
        return execute(builder.build())
    }

    suspend fun postFile(
        path: String,
        field: String,
        fileName: String,
        mediaType: String,
        bytes: ByteArray,
        extra: Map<String, String> = emptyMap(),
        token: String? = null
    ): String {
        val form = MultipartBody.Builder().setType(MultipartBody.FORM)
        extra.forEach { (k, v) -> form.addFormDataPart(k, v) }
        form.addFormDataPart(field, fileName, bytes.toRequestBody(mediaType.toMediaType()))
        val builder = Request.Builder().url(buildUrl(path, emptyMap())).post(oneShot(form.build()))
        token?.let { builder.header("Authorization", "Bearer $it") }
        return execute(builder.build())
    }

    private fun buildUrl(path: String, query: Map<String, String>): String {
        if (query.isEmpty()) return url(path)
        val qs = query.entries.joinToString("&") { (k, v) -> "$k=${java.net.URLEncoder.encode(v, "UTF-8")}" }
        return url(path) + (if (path.contains('?')) "&" else "?") + qs
    }

    private fun oneShot(body: RequestBody) = object : RequestBody() {
        override fun contentType() = body.contentType()
        override fun contentLength() = body.contentLength()
        override fun isOneShot() = true
        override fun writeTo(sink: BufferedSink) = body.writeTo(sink)
    }

    private suspend fun execute(request: Request): String = suspendCancellableCoroutine { continuation ->
        val call = (if (request.method == "GET") client else mutationClient).newCall(request)
        continuation.invokeOnCancellation { call.cancel() }
        call.enqueue(object : Callback {
            override fun onFailure(call: Call, e: IOException) {
                continuation.resumeWithException(ApiException(-1, "网络连接失败，请检查网络后重试"))
            }

            override fun onResponse(call: Call, response: Response) {
                val result = runCatching {
                    response.use { resp ->
                        val body = resp.body.string()
                        if (!resp.isSuccessful) {
                            throw ApiException(resp.code, errorMessage(body) ?: "请求失败（HTTP ${resp.code}）")
                        }
                        if (body.isBlank()) return@use "{}"
                        val obj = runCatching { json.parseToJsonElement(body).jsonObject }.getOrNull()
                        if (obj?.get("ok")?.jsonPrimitive?.content == "false") {
                            throw ApiException(200, obj["error"]?.jsonPrimitive?.content ?: "操作失败")
                        }
                        body
                    }
                }
                continuation.resumeWith(result)
            }
        })
    }

    /** 兼容两种错误体：FastAPI 的 {"detail":"..."} 与聊天模块的 {"ok":false,"error":"..."}。 */
    private fun errorMessage(body: String): String? = runCatching {
        val obj = json.parseToJsonElement(body).jsonObject
        obj["detail"]?.jsonPrimitive?.content
            ?: obj["error"]?.jsonPrimitive?.content
            ?: obj["msg"]?.jsonPrimitive?.content
    }.getOrNull()

    /**
     * public inline 函数不能碰 private 成员，这里走公开的 format。
     */
    inline fun <reified T> decode(body: String): T = format.decodeFromString<T>(body)

    private val JSON = "application/json; charset=utf-8".toMediaType()
}

// ---------------- 传输模型 ----------------

@Serializable
data class UserDto(
    val id: Int = 0,
    val username: String = "",
    val nickname: String = "",
    val avatar: String = "",
    val email: String = "",
    val level: Int = 0,
    val exp: Long = 0,
    @SerialName("isAdmin") val isAdmin: Boolean = false,
    val title: String = "",
    val titleColor: String = ""
)

@Serializable
data class LoginDto(
    @SerialName("access_token") val accessToken: String = "",
    @SerialName("token_type") val tokenType: String = "bearer",
    val user: UserDto = UserDto()
)

@Serializable
data class MeDto(val user: UserDto? = null)

@Serializable
data class CloudAccountDto(
    val game: String = "",
    @SerialName("game_name") val gameName: String = "",
    val nickname: String = "",
    @SerialName("game_uid") val gameUid: String = "",
    val valid: Int? = null,
    @SerialName("checked_at") val checkedAt: Long? = null,
    @SerialName("updated_at") val updatedAt: Long? = null,
    @SerialName("free_duration") val freeDuration: Int? = null,
    @SerialName("total_duration") val totalDuration: Int? = null,
    /** 是否是别人分享给我的账号（只读，可直接上号）。 */
    val shared: Boolean = false,
    /** 分享者用户 id；自己的账号为 0。上号下载 Cookie 时要用它。 */
    @SerialName("owner_id") val ownerId: Int = 0,
    @SerialName("owner_name") val ownerName: String = "",
    @SerialName("owner_username") val ownerUsername: String = ""
) {
    val displayName: String get() = gameName.ifBlank { game }

    /** 同游戏多账号的唯一标识（busy 状态、列表 key 都用它区分）。 */
    val key: String get() = "$game:$gameUid:$ownerId"

    /** 本机静默续期凭据的 key（只按游戏 + UID，分享账号不参与）。 */
    val credentialKey: String get() = "$game:$gameUid"

    val statusText: String get() = when (valid) {
        1 -> "有效"
        0 -> "已失效"
        else -> "未检测"
    }
}

@Serializable
data class CloudMyDto(val ok: Boolean = false, val games: List<CloudAccountDto> = emptyList())

@Serializable
data class CloudGameDto(
    val key: String = "",
    val name: String = "",
    val url: String = "",
    val builtin: Boolean = false,
    val visible: Boolean = false,
    val mine: Boolean = false
)

@Serializable
data class CloudGamesDto(val ok: Boolean = false, val games: List<CloudGameDto> = emptyList())

/** /api/cloud/download：注入 WebView 用的 Cookie。 */
@Serializable
data class CloudDownloadDto(
    val ok: Boolean = false,
    val cookies: List<CookieDto> = emptyList(),
    @SerialName("combo_token") val comboToken: String = "",
    @SerialName("game_uid") val gameUid: String = "",
    @SerialName("updated_at") val updatedAt: Long? = null
)

@Serializable
data class CloudCheckDto(
    val ok: Boolean = false,
    val valid: Boolean? = null,
    /** 接口自身的文案（上传接口这里是「上传成功」，不代表校验通过）。 */
    val msg: String = "",
    /** 真正的检测结论：通过时是剩余时长，失败时是失效原因。 */
    val detail: String = "",
    val nickname: String = "",
    @SerialName("game_uid") val gameUid: String = "",
    @SerialName("free_duration") val freeDuration: Int? = null
)

/** 云游戏 Cookie 过期提醒（PushPlus 扫码绑定）状态。 */
@Serializable
data class ExpiryPushStatusDto(
    val ok: Boolean = false,
    /** 服务端是否已配置 PushPlus（Token + SecretKey）。 */
    val configured: Boolean = false,
    val bound: Boolean = false,
    val enabled: Boolean = false,
    val nickname: String = "",
    @SerialName("boundAt") val boundAt: Long = 0,
    val detail: String = ""
)

/** 一次性个人绑定二维码。 */
@Serializable
data class ExpiryPushQrDto(
    val ok: Boolean = false,
    val url: String = "",
    val nonce: String = "",
    @SerialName("expiresIn") val expiresIn: Int = 0,
    val detail: String = ""
)

/** 可分享的用户。 */
@Serializable
data class CloudUserDto(
    val id: Int = 0,
    val username: String = "",
    val nickname: String = "",
    val avatar: String = ""
) {
    val displayName: String get() = nickname.ifBlank { username }
}

@Serializable
data class CloudShareUsersDto(
    val ok: Boolean = false,
    val users: List<CloudUserDto> = emptyList()
)

@Serializable
data class CloudShareSaveDto(
    val ok: Boolean = false,
    val count: Int = 0,
    val users: List<CloudUserDto> = emptyList()
)

/** 正在玩某个云账号的人（上号冲突提示）。 */
@Serializable
data class CloudPlayerDto(
    @SerialName("user_id") val userId: Int = 0,
    val username: String = "",
    val nickname: String = "",
    val game: String = "",
    @SerialName("game_name") val gameName: String = "",
    val uid: String = ""
) {
    val displayName: String get() = username.ifBlank { nickname.ifBlank { "其他用户" } }
}

@Serializable
data class CloudPlayingDto(val ok: Boolean = false, val playing: CloudPlayerDto? = null)

@Serializable
data class GachaRoleDto(
    @SerialName("game_biz") val gameBiz: String = "",
    val game: String = "",
    @SerialName("game_name") val gameName: String = "",
    @SerialName("game_uid") val gameUid: String = "",
    val region: String = "",
    @SerialName("region_name") val regionName: String = "",
    val nickname: String = "",
    val level: Int? = null,
    @SerialName("is_official") val isOfficial: Boolean = true,
    val mid: String = ""
)

@Serializable
data class GachaRolesDto(
    val ok: Boolean = false,
    val roles: List<GachaRoleDto> = emptyList(),
    val errors: List<String> = emptyList(),
    val detail: String = ""
)

@Serializable
data class GachaLinkDto(
    val ok: Boolean = false,
    val game: String = "",
    @SerialName("game_name") val gameName: String = "",
    @SerialName("game_uid") val gameUid: String = "",
    val region: String = "",
    val url: String = "",
    @SerialName("api_url") val apiUrl: String = "",
    val authkey: String = "",
    @SerialName("expires_in") val expiresIn: Int = 0,
    val detail: String = ""
)

/** 上传用的 Cookie 项；服务端只用 name/value，domain 放宽即可。 */
@Serializable
data class CookieDto(
    val name: String,
    val value: String,
    val domain: String = "",
    val path: String = "/"
)
