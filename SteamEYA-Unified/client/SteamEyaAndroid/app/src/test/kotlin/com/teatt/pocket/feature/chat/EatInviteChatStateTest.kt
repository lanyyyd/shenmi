package com.teatt.pocket.feature.chat

import android.app.Application
import com.teatt.pocket.core.ApiException
import com.teatt.pocket.data.EatInvite
import com.teatt.pocket.data.chat.*
import com.teatt.pocket.data.chat.local.ChatStore
import kotlinx.coroutines.*
import org.junit.Assert.*
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.RuntimeEnvironment
import org.robolectric.annotation.Config

@RunWith(RobolectricTestRunner::class)
@Config(sdk=[35],application=Application::class)
class EatInviteChatStateTest {
    private val msg=ChatMessage("pm:7:9",7,"发起人",100, id=12,content="一起喝：柠檬茶", eatInviteId=12)
    private fun response(rev:Long=1, count:Int=1, status:String="open")=EatInvite(
        id=12,messageId=12,room=msg.room,kind="drink",name="柠檬茶",inviterId=7,toId=9,
        expiresAt=System.currentTimeMillis()+60_000, status=status,participantCount=count,revision=rev)
    private suspend fun await(block:()->Boolean){withTimeout(3000){while(!block())delay(10)}}

    @Test fun onlyServerExtensionWithMatchingPersistedMessageIdEnablesCards() = runBlocking {
        val base="""{"type":"text","id":12,"room":"pm:7:9","fromId":7,"content":"一起喝：柠檬茶","createdAt":100"""
        for (tail in listOf("}", ""","eatInviteId":13}""",""","eatInviteId":"12"}""",""","eatInviteId":12,"recalled":true}"""))
            assertEquals(0L,ChatMessage.parse((base+tail).asObject()).eatInviteId)
        val card=ChatMessage.parse((base+""","eatInviteId":12}""").asObject())
        assertEquals(12L,card.eatInviteId)
        assertFalse("eatInviteId" in card.frame()) // No direct chat client can mint a frame.
        val ctx=RuntimeEnvironment.getApplication()
        var db=ChatStore(ctx,9);db.insert(listOf(card));db.finish()
        db=ChatStore(ctx,9)
        assertEquals(12L,db.recent(msg.room).single().eatInviteId)
        db.recall(listOf(12));db.insert(listOf(card));assertTrue(db.recent(msg.room).single().recalled)
        assertEquals(0L,db.recent(msg.room).single().eatInviteId);db.finish()
        val outsider=ChatStore(ctx,8);assertTrue(outsider.recent(msg.room).isEmpty());outsider.finish()
    }
    @Test fun limitsReadsToVisibleAuthorizedCardsCoalescesEventsAndRejectsStaleState()=runBlocking {
        var reads=0;var next=response()
        val owner=Any();val deck=InviteDeck(this,9,"",read={reads++;next},write={_,_->error("no write")})
        try {
            deck.watch(owner,"pm:7:8",listOf(msg));delay(120);assertEquals(0,reads)
            deck.watch(owner,msg.room,listOf(msg));await{deck.cards[12]?.value?.revision==1L};assertEquals(1,reads)
            next=response(3,3);repeat(6){deck.invalidate(msg.room,12)};deck.invalidate("group",12)
            await{deck.cards[12]?.value?.revision==3L};assertEquals(2,reads)
            next=response(2,2);deck.invalidate(msg.room,12);await{reads==3}
            assertEquals(3,deck.cards[12]?.value?.participantCount)
            deck.watch(owner,msg.room,emptyList());assertNull(deck.cards[12]);deck.invalidate(msg.room,12)
            delay(130);assertEquals(3,reads)
        } finally {deck.clear()}
    }
    @Test fun duplicateTapIsSerializedAndLostWriteResponseIsCheckedNeverReplayed()=runBlocking {
        var calls=0;var changed=false;val gate=CompletableDeferred<Unit>()
        val deck=InviteDeck(this,9,"",read={response(if(changed)2 else 1,if(changed)2 else 1).copy(joined=changed)},
            write={_,op->assertEquals(InviteOp.JOIN,op);calls++;gate.await();changed=true;throw ApiException(-1,"response lost")})
        try {
            deck.watch(Any(),msg.room,listOf(msg));await{deck.cards[12]?.operation()==InviteOp.JOIN}
            deck.act(12,InviteOp.JOIN);deck.act(12,InviteOp.JOIN);gate.complete(Unit)
            await{deck.cards[12]?.operation()==InviteOp.LEAVE};assertEquals(1,calls);assertEquals(2,deck.cards[12]?.value?.participantCount)
        } finally { deck.clear() }
    }
    @Test fun sourceMismatchExpiredAndForbiddenAreNeverActionable()=runBlocking {
        val owner=Any();var denied=false;var next=response().copy(room="group",toId=null)
        val deck=InviteDeck(this,9,"",read={if(denied)throw ApiException(404,"gone");next},write={_,_->error("write")})
        try {
            deck.watch(owner,msg.room,listOf(msg));await{deck.cards[12]?.refreshNeeded==true}
            assertNull(deck.cards[12]?.value);assertNull(deck.cards[12]?.operation())
            next=response().copy(expiresAt=System.currentTimeMillis()-1);deck.retry(12)
            await{deck.cards[12]?.status=="expired"};assertNull(deck.cards[12]?.operation())
            denied=true;deck.retry(12);await{deck.cards[12]?.unavailable==true};assertNull(deck.cards[12]?.value)
        } finally {deck.clear()}
    }
}
