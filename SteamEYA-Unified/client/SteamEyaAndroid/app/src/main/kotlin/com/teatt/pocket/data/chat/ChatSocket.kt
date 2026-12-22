package com.teatt.pocket.data.chat

import android.content.Context
import android.net.ConnectivityManager
import android.net.Network
import com.teatt.pocket.core.Api
import kotlinx.coroutines.*
import kotlinx.coroutines.channels.Channel
import kotlinx.serialization.json.JsonObject
import okhttp3.*
import java.util.concurrent.TimeUnit
import kotlin.random.Random

enum class Connection { CONNECTING, SYNCING, CONNECTED, RETRYING, EXPIRED }

/** 每个账号只运行一个重连循环。收到 ready 后由调用者补拉，期间的帧保留在有界队列里。 */
class ChatSocket(
    context: Context,
    private val api: ChatApi,
    private val account: Int,
    private val state: (Connection) -> Unit,
    private val ready: suspend (Boolean) -> Unit,
    private val receive: suspend (JsonObject) -> Unit
) {
    private val network = context.getSystemService(ConnectivityManager::class.java)
    private val client = Api.http.newBuilder().pingInterval(25, TimeUnit.SECONDS).build()
    private val wake = Channel<Unit>(Channel.CONFLATED)
    private var current: WebSocket? = null
    private val callback = object : ConnectivityManager.NetworkCallback() {
        override fun onAvailable(network: Network) { reconnect() }
    }

    fun reconnect() { wake.trySend(Unit) }
    fun send(data: JsonObject) = current?.send(data.toString()) == true
    fun stop() { current?.cancel() }

    suspend fun run() {
        runCatching { network?.registerDefaultNetworkCallback(callback) }
        var failures = 0
        try {
            while (currentCoroutineContext().isActive) {
                wake.tryReceive()
                val frames = Channel<String>(256)
                var expired = false
                val socket = client.newWebSocket(api.socketRequest(), object : WebSocketListener() {
                    override fun onMessage(webSocket: WebSocket, text: String) {
                        if (!frames.trySend(text).isSuccess) {
                            // 高峰期不跳过帧，断开后从数据库中已提交的进度继续。
                            frames.close()
                            webSocket.cancel()
                        }
                    }
                    override fun onFailure(webSocket: WebSocket, t: Throwable, response: Response?) {
                        frames.close()
                    }
                    override fun onClosing(webSocket: WebSocket, code: Int, reason: String) {
                        expired = code == 4001
                        webSocket.close(code, null)
                        frames.close()
                    }
                })
                current = socket
                try {
                    coroutineScope {
                        val heartbeat = launch {
                            while (isActive) {
                                delay(25_000)
                                if (!socket.send("""{"type":"ping"}""")) frames.close()
                            }
                        }
                        try {
                            var active = false
                            while (isActive) {
                                val frame = withTimeoutOrNull(if (active) 65_000L else 18_000L) {
                                    frames.receiveCatching().getOrNull()
                                } ?: break
                                val data = runCatching { frame.asObject() }.getOrNull() ?: continue
                                when (data.str("type")) {
                                    "ready" -> {
                                        if (data.int("userId") != account) {
                                            expired = true
                                            break
                                        }
                                        state(Connection.SYNCING)
                                        ready(data.yes("chatV2"))
                                        failures = 0
                                        active = true
                                        state(Connection.CONNECTED)
                                    }
                                    "pong" -> Unit
                                    else -> if (active) receive(data)
                                }
                            }
                        } finally {
                            heartbeat.cancel()
                        }
                    }
                } finally {
                    current = null
                    frames.cancel()
                    socket.cancel()
                }
                if (expired) {
                    state(Connection.EXPIRED)
                    return
                }
                state(Connection.RETRYING)
                val timeout = minOf(30_000L, 1000L shl minOf(failures++, 5)) + Random.nextLong(500)
                withTimeoutOrNull(timeout) { wake.receive() }
            }
        } finally {
            runCatching { network?.unregisterNetworkCallback(callback) }
        }
    }
}
