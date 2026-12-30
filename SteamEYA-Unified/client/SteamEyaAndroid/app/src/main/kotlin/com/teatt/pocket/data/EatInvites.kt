package com.teatt.pocket.data

import com.teatt.pocket.core.Api
import com.teatt.pocket.core.ApiException
import kotlinx.serialization.Serializable
import kotlinx.serialization.SerializationException
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.put

@Serializable
data class EatInviteParticipant(val id: Int = 0, val displayName: String = "")

/** Room-scoped, server-authoritative. Never store/unpack a complete wheel in chat. */
@Serializable
data class EatInvite(
    val id: Long = 0L, val messageId: Long = 0L, val room: String = "",
    val kind: String = "", val name: String = "", val restaurant: String = "",
    val inviterId: Int = 0, val inviterName: String = "", val toId: Int? = null,
    val createdAt: Long = 0L, val expiresAt: Long = 0L, val status: String = "",
    val participantCount: Int = 0, val participants: List<EatInviteParticipant> = emptyList(),
    val joined: Boolean = false, val canRevoke: Boolean = false, val revision: Long = 0
)

@Serializable private data class InviteSupport(val available: Boolean, val version: Int)
@Serializable private data class InviteResponse(val ok: Boolean, val invite: EatInvite)

/** No auth, target, membership, wheel configuration or restaurant name taken from a chat message. */
object EatInvites {
    private const val ROOT = "/api/eat/invites"
    private fun decode(raw: String): EatInvite = try {
        Api.decode<InviteResponse>(raw).let {
            if (!it.ok || it.invite.id <= 0 || it.invite.messageId != it.invite.id || it.invite.name.isBlank() ||
                it.invite.status !in setOf("open","expired","revoked") ||
                it.invite.room.isBlank() || it.invite.kind !in setOf("food","drink"))
                throw ApiException(502, "邀请响应不完整，请刷新聊天记录核对")
            it.invite
        }
    } catch (_: SerializationException) {
        throw ApiException(502, "未收到有效邀请卡片，请核对聊天记录或升级服务端")
    }

    suspend fun supported(token: String): Boolean = try {
        Api.decode<InviteSupport>(Api.get("$ROOT/capabilities",token)).let { it.available && it.version >= 1 }
    } catch(e:ApiException) {
        if(e.code==404 || e.code==405) false else throw e
    } catch(_:SerializationException) { false }

    suspend fun members(token: String): List<EatUser> = EatWheels.members(token)

    suspend fun create(token: String, kind: String, name: String, dishId: Int?, toId: Int?,
                       clientMessageId: String): EatInvite {
        require(kind == "food" || kind == "drink")
        require(name.isNotBlank() && clientMessageId.isNotBlank())
        require(toId == null || toId > 0)
        require(dishId == null || (kind == "food" && dishId > 0))
        val body = buildJsonObject {
            put("kind", kind); put("name", name); put("clientMessageId", clientMessageId)
            if (dishId != null) put("dishId", dishId)
            if (toId != null) put("toId", toId)
        }
        val result = try {
            decode(Api.postJson(ROOT, body.toString(), token))
        } catch (e: ApiException) {
            // Do not replace a real 404 for a deleted member/dish with a false compatibility claim.
            if (e.code == 405 || (e.code == 404 && e.message == "请求失败（HTTP 404）"))
                throw ApiException(e.code, "此服务端不支持聊天室邀请，请升级配套网关")
            throw e
        }
        if (result.toId != toId || (result.room == "group") != (toId == null) || result.kind != kind)
            throw ApiException(502, "邀请回执与所选会话不一致，请核对聊天记录")
        return result
    }

    private suspend fun request(token: String, id: Long, action: String? = null): EatInvite {
        require(id > 0)
        val result = decode(if (action == null) Api.get("$ROOT/$id", token)
                    else Api.postJson("$ROOT/$id/$action", "{}", token))
        if (result.id != id) throw ApiException(502, "邀请回执不匹配，请重新读取")
        return result
    }
    suspend fun get(token: String, id: Long): EatInvite = request(token,id)
    suspend fun join(token: String, id: Long): EatInvite = request(token,id,"join")
    suspend fun leave(token: String, id: Long): EatInvite = request(token,id,"leave")
    suspend fun revoke(token: String, id: Long): EatInvite = request(token,id,"revoke")
}
