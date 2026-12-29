package com.teatt.pocket.data

import com.teatt.pocket.core.Api
import com.teatt.pocket.core.ApiException
import kotlinx.serialization.SerializationException
import kotlinx.serialization.Serializable
import kotlinx.serialization.json.*

@Serializable
data class WheelItem(val name: String, val group: String = "", val weight: Double = 1.0)
@Serializable
data class EatWheel(val id: Int = 0, val kind: String = "custom", val name: String = "",
    val visibility: String = "private", val revision: Int = 0, val editable: Boolean = false,
    val ownerName: String = "", val items: List<WheelItem> = emptyList(), val viewers: List<Int> = emptyList(),
    val autoDishes: Boolean = false, val excludedDishIds: List<Int> = emptyList())
@Serializable data class WheelList(val wheels: List<EatWheel>, val dishes: List<EatDish> = emptyList())
@Serializable private data class WheelResponse(val wheel: EatWheel)
@Serializable private data class WheelMembers(val members: List<EatUser>)
@Serializable private data class CandidateResponse(val candidate: EatTask)

/** Go routes_wheels.go rejects unknown fields; never echo response-only fields into a write. */
object EatWheels {
    private const val ROOT = "/api/eat"
    suspend fun list(token: String): WheelList {
        val raw=Api.get("$ROOT/wheels", token)
        return try { Api.decode<WheelList>(raw) } catch(_:SerializationException){
            throw ApiException(405, "服务端未提供兼容的转盘数据，请升级网关后重试")
        }
    }
    suspend fun get(token: String, id: Int): EatWheel = Api.decode<WheelResponse>(Api.get("$ROOT/wheels/$id", token)).wheel
    suspend fun members(token: String): List<EatUser> = Api.decode<WheelMembers>(Api.get("$ROOT/wheel-members", token)).members
    internal fun body(w: EatWheel): String = buildJsonObject {
        put("name", w.name); put("visibility", w.visibility); put("revision", w.revision)
        put("autoDishes", w.autoDishes)
        putJsonArray("excludedDishIds") { w.excludedDishIds.forEach { add(it) } }
        putJsonArray("viewers") { if (w.visibility == "selected") w.viewers.forEach { add(it) } }
        putJsonArray("items") { for (it in w.items) add(buildJsonObject {
            put("name", it.name)
            if (w.kind == "drink") put("group", it.group)
            if (w.kind == "custom") put("weight", it.weight)
        }) }
    }.toString()
    suspend fun save(token: String, w: EatWheel): EatWheel = Api.decode<WheelResponse>(
        if (w.id == 0) Api.postJson("$ROOT/wheels", body(w), token)
        else Api.putJson("$ROOT/wheels/${w.id}", body(w), token)).wheel
    suspend fun delete(token: String, w: EatWheel) { Api.delete("$ROOT/wheels/${w.id}", mapOf("revision" to w.revision.toString()), token) }
    suspend fun candidate(token: String, dishId: Int? = null, storeId: Int? = null): EatTask {
        require(dishId == null || storeId == null)
        val params = when { dishId != null -> mapOf("dishId" to dishId.toString()); storeId != null -> mapOf("storeId" to storeId.toString()); else -> emptyMap() }
        try {
            return Api.decode<CandidateResponse>(Api.get("$ROOT/candidate", token, params)).candidate
        } catch(e:ApiException) {
            if(e.code==404 && e.message=="请求失败（HTTP 404）") throw ApiException(404,"服务端暂不支持预选菜品，请升级网关；未写入任何任务")
            throw e
        } catch(_:SerializationException){throw ApiException(405,"服务端返回的候选格式不兼容；未写入任何任务")}

    }
    suspend fun confirm(token: String, dishId: Int, shared: Boolean): EatTaskState = Api.decode(Api.postJson(
        "$ROOT/task/confirm", buildJsonObject { put("dishId", dishId); put("scope", if (shared) "shared" else "personal") }.toString(), token))
    suspend fun rejoin(token: String): EatTaskState = Api.decode(Api.postJson("$ROOT/task/rejoin", "{}", token))
}
