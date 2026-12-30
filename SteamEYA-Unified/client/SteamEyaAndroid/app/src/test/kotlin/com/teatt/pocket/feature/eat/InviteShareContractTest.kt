package com.teatt.pocket.feature.eat

import com.teatt.pocket.core.*
import com.teatt.pocket.data.*
import kotlinx.coroutines.*
import kotlinx.serialization.json.*
import mockwebserver3.MockWebServer
import mockwebserver3.MockResponse
import org.junit.*
import org.junit.Assert.*
import java.net.ServerSocket
import java.nio.file.Files

class InviteShareContractTest {
    @Test fun keysAreBoundToTypeDestinationAndOneDraw(){
        val keys=InviteShareKeys()
        val a=keys.forTarget("food",3)
        assertEquals(a,keys.forTarget("food",3))
        assertNotEquals(a,keys.forTarget("food",null))
        assertNotEquals(a,keys.forTarget("drink",3))
        assertNotEquals(a,InviteShareKeys().forTarget("food",3))
        keys.confirmed("food",3);assertNotEquals(a, keys.forTarget("food",3))
    }

    @Test fun capabilityProbeIsReadOnlyAndTreatsLegacyHtml404AndLanAsUnsupported()=runBlocking {
        MockWebServer().use { server ->
            server.start();Api.useLocalGatewayForTests(server.url("/").toString())
            try {
                for(reply in listOf(MockResponse.Builder().code(404).body("404 page not found").build(),
                                    MockResponse.Builder().body("<html>old gateway</html>").build(),
                                    MockResponse.Builder().body("""{"ok":true,"version":1,"available":false}""").build())){
                    server.enqueue(reply)
                    assertFalse(EatInvites.supported("synthetic"))
                    assertEquals("GET",server.takeRequest().method)
                }
            } finally {Api.useLocalGatewayForTests(null)}
        }
    }

    @Test fun realNativeApiAndTemporaryGatewayEndToEnd():Unit=runBlocking {
        val gateway=System.getenv("EAT_TEST_GO")
        Assume.assumeTrue(!gateway.isNullOrBlank())
        val data=Files.createTempDirectory("invite-native-local").toFile()
        val port=ServerSocket(0).use{it.localPort}
        val base="http://127.0.0.1:$port"
        val p=ProcessBuilder(gateway,"-addr","127.0.0.1:$port").directory(data).redirectErrorStream(true)
            .redirectOutput(data.resolve("gateway.log")).apply{
                environment()["EYA_DATA_DIR"]=data.path; environment()["EYA_DB_PATH"]=data.resolve("synthetic.db").path
                environment()["EYA_ADMIN_PASSWORD"]=java.util.UUID.randomUUID().toString()
                environment()["EYA_SECRET_KEY"]=java.util.UUID.randomUUID().toString()
                environment()["EYA_INVITE_REQUIRED"]="0"
                environment()["HTTP_PROXY"]="http://127.0.0.1:1";environment()["HTTPS_PROXY"]="http://127.0.0.1:1"
                environment()["NO_PROXY"]="localhost,127.0.0.1"
            }.start()
        Api.useLocalGatewayForTests(base)
        try {
            withTimeout(15000){ while(runCatching{Api.get("/health")}.isFailure) delay(80) }
            suspend fun register(name:String)=Api.decode<LoginDto>(Api.postJson("/api/auth/register",
                buildJsonObject{put("username",name);put("password","Fixture-only-3046");put("nickname","同名")}.toString()))
            val a=register("invite_a");val b=register("invite_b"); val c=register("invite_c")
            val x=a.accessToken;val y=b.accessToken;val z=c.accessToken
            assertTrue(EatInvites.supported(x))
            assertEquals(b.user.id,EatInvites.members(x).single{it.username=="invite_b"}.id)
            val id=EatInvites.create(x,"drink","柠檬茶",null,b.user.id,"pm-invite-a-01").id
            assertEquals(id,EatInvites.create(x,"drink","柠檬茶",null,b.user.id,"pm-invite-a-01").id)
            val initial=EatInvites.get(y,id)
            assertFalse(initial.joined);assertEquals("open",initial.status);assertEquals("drink",initial.kind)
            assertEquals(1,initial.participantCount);assertEquals(a.user.id,initial.inviterId)
            suspend fun denied(code:Int,f:suspend ()->Any?){
                assertEquals(code,(runCatching{f()}.exceptionOrNull() as? ApiException)?.code)
            }
            denied(404){EatInvites.get(z,id)};denied(404){EatInvites.join(z,id)};denied(403){EatInvites.revoke(y,id)}
            assertTrue(EatInvites.join(y,id).joined);assertEquals(2,EatInvites.join(y,id).participantCount)
            assertTrue(EatInvites.get(x,id).participants.any{it.id==b.user.id})
            assertFalse(EatInvites.leave(y,id).joined);assertEquals(1,EatInvites.get(x,id).participantCount)
            assertEquals("revoked",EatInvites.revoke(x,id).status);denied(409){EatInvites.join(y,id)}
            val g=EatInvites.create(z,"food","炒饭",null,null,"group-invite-c-01")
            assertEquals("group",g.room);assertEquals(2,EatInvites.join(x,g.id).participantCount)
            assertEquals(3,EatInvites.join(y,g.id).participantCount)
            for(t in listOf(x,y,z))assertNull(EatApi.task(t).task)
        } finally {Api.useLocalGatewayForTests(null);p.destroy();p.waitFor();data.deleteRecursively()}
    }
}
