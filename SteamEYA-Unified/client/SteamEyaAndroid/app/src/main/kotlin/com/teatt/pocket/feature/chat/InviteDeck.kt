package com.teatt.pocket.feature.chat

import androidx.compose.runtime.mutableStateMapOf
import com.teatt.pocket.core.ApiException
import com.teatt.pocket.data.EatInvite
import com.teatt.pocket.data.EatInvites
import com.teatt.pocket.data.chat.ChatMessage
import com.teatt.pocket.data.chat.HALL
import com.teatt.pocket.data.chat.privateRoom
import com.teatt.pocket.data.chat.visibleTo
import kotlinx.coroutines.*
import kotlinx.coroutines.sync.Semaphore
import kotlinx.coroutines.sync.withPermit

internal enum class InviteOp { JOIN, LEAVE, REVOKE }
internal data class InviteCardState(
    val value: EatInvite? = null,
    val working: Boolean = false,
    val warning: String = "",
    val refreshNeeded: Boolean = false,
    val unavailable: Boolean = false,
    val deadlinePassed: Boolean = false
) {
    val status: String get() = if (value?.status == "open" && deadlinePassed) "expired" else value?.status.orEmpty()
    fun operation(): InviteOp? = when {
        value == null || working || unavailable || refreshNeeded || status != "open" -> null
        value.canRevoke -> InviteOp.REVOKE
        value.joined -> InviteOp.LEAVE
        else -> InviteOp.JOIN
    }
}

/** Main-dispatcher, account-scoped view state. No participant names or action privileges are stored on disk.
 *  Each visible message owns one slot. Evicting/replacing a slot fences off all delayed responses. */
internal class InviteDeck(
    private val scope: CoroutineScope,
    private val me: Int,
    token: String,
    private val read: suspend (Long) -> EatInvite = { EatInvites.get(token, it) },
    private val write: suspend (Long, InviteOp) -> EatInvite = { id, op ->
        when (op) {
            InviteOp.JOIN -> EatInvites.join(token, id)
            InviteOp.LEAVE -> EatInvites.leave(token, id)
            InviteOp.REVOKE -> EatInvites.revoke(token, id)
        }
    },
    private val now: () -> Long = System::currentTimeMillis
) {
    private class UnexpectedInvite : Exception()
    private class Slot(val msg: ChatMessage) {
        var dirty = false
        var get: Job? = null
        var mutate: Job? = null
        var timer: Job? = null
    }
    private val slots = mutableMapOf<Long,Slot>()
    private val permits = Semaphore(4)
    val cards = mutableStateMapOf<Long,InviteCardState>()
    private var owner: Any? = null

    fun watch(reader: Any, room: String, messages: List<ChatMessage>) {
        val wanted = if (room.visibleTo(me)) messages.asSequence().filter { m ->
            m.room == room && !m.recalled && m.id > 0 && m.eatInviteId == m.id && m.fromId > 0
        }.distinctBy { it.id }.take(32).associateBy { it.id } else emptyMap()
        if (wanted.isEmpty()) { detach(reader); return }
        if (owner !== reader) {clear(); owner = reader}
        for ((id,s) in slots.toMap()) {
            val m = wanted[id]
            if (m == null || m.fromId != s.msg.fromId || m.room != s.msg.room) forget(id)
        }
        for ((id,m) in wanted) if (id !in slots) {
            val s = Slot(m)
            slots[id] = s
            cards[id] = InviteCardState()
            request(s)
        }
    }
    fun detach(reader: Any) { if (owner === reader) clear() }
    fun clear() { slots.keys.toList().forEach(::forget); owner = null }
    fun forget(id: Long) {
        slots.remove(id)?.let { it.get?.cancel(); it.mutate?.cancel(); it.timer?.cancel() }
        cards.remove(id)
    }
    fun invalidate(room: String, id: Long) { slots[id]?.takeIf { it.msg.room == room }?.let(::request) }
    fun refreshVisible() { slots.values.toList().forEach(::request) }
    fun refreshOwned(reader: Any) { if (owner === reader) refreshVisible() }
    fun retry(id: Long) { slots[id]?.let(::request) }

    private fun valid(s: Slot, v: EatInvite): Boolean {
        val m = s.msg
        return v.id == m.id && v.messageId == m.id && v.room == m.room && v.room.visibleTo(me) &&
            v.inviterId == m.fromId && v.kind in setOf("food","drink") &&
            v.status in setOf("open","expired","revoked") && v.expiresAt > 0 &&
            ((v.room == HALL && v.toId == null) || (v.toId != null && v.toId > 0 && v.toId != v.inviterId &&
                privateRoom(v.inviterId, v.toId) == m.room)) &&
            v.canRevoke == (me == v.inviterId && v.status == "open")
    }
    private fun accept(s: Slot, v: EatInvite) {
        val id = s.msg.id
        if (slots[id] !== s) return
        if (!valid(s,v)) throw UnexpectedInvite()
        val previous = cards[id]?.value
        if (previous != null && (v.revision < previous.revision ||
                v.revision == previous.revision && previous.status != "open" && v.status == "open")) {
            cards[id] = cards.getValue(id).copy(working = false)
            return
        }
        s.timer?.cancel()
        val overdue = v.expiresAt <= now()
        cards[id] = InviteCardState(value = v, deadlinePassed = overdue)
        if (v.status == "open" && !overdue) s.timer = scope.launch {
            delay((v.expiresAt - now()).coerceAtLeast(1L))
            if (slots[id] === s && cards[id]?.value?.status == "open") {
                cards[id] = cards.getValue(id).copy(deadlinePassed = true)
                request(s)
            }
        }
    }
    private fun failure(s: Slot, e: Exception, forAction: Boolean) {
        val id = s.msg.id
        if (slots[id] !== s) return
        val code = (e as? ApiException)?.code
        if (e is UnexpectedInvite || code in setOf(401,403,404,405,410)) {
            cards[id] = InviteCardState(warning = when (code) {
                401 -> "登录已过期，请重新登录"
                else -> "邀请不可用，或服务端不支持查看邀请"
            }, unavailable = true, refreshNeeded = true)
            s.timer?.cancel()
        } else {
            val v = cards[id] ?: InviteCardState()
            cards[id] = v.copy(working = false, refreshNeeded = true, warning = when {
                forAction && code == 409 -> "邀请状态已变化，正在重新核对"
                forAction -> "未确认操作结果，请刷新核对"
                else -> "暂时无法读取邀请，请重试"
            })
        }
    }
    private fun request(s: Slot) {
        val id = s.msg.id
        if (slots[id] !== s) return
        s.dirty = true
        if (s.mutate?.isActive == true || s.get?.isActive == true) return
        s.get = scope.launch(start = CoroutineStart.LAZY) {
            // Coalesce a burst of room updates; never retain an invalidation for an offscreen item.
            delay(100)
            while (s.dirty && slots[id] === s) {
                s.dirty = false
                try {
                    val v = permits.withPermit { read(id) }
                    if (!s.dirty && slots[id] === s) accept(s,v)
                } catch (c: CancellationException) { throw c }
                catch (e: Exception) { if (!s.dirty) failure(s,e,false) }
            }
        }.also { it.start() }
    }
    fun act(id: Long, op: InviteOp) {
        val s = slots[id] ?: return
        val c = cards[id] ?: return
        if (s.mutate?.isActive == true || c.operation() != op || c.value!!.expiresAt <= now()) return
        s.get?.cancel()
        cards[id] = c.copy(working = true, warning = "")
        s.mutate = scope.launch(start = CoroutineStart.LAZY) {
            try {
                val v = write(id,op)
                accept(s,v)
            } catch (cancel: CancellationException) { throw cancel }
            catch (e: Exception) {
                failure(s,e,true)
                // No blind write replay: a response may have been lost after the server committed.
                if (cards[id]?.unavailable != true) s.dirty = true
            } finally {
                if (slots[id] === s) {
                    s.mutate = null
                    if (s.dirty) request(s)
                }
            }
        }.also { it.start() }
    }
}
