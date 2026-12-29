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
import kotlin.random.Random

class WheelContractTest {
    @Test fun decimalBoundariesGeometryAndDistribution() {
        for(s in listOf("0.001","0.000","10000.01","-1","NaN","1e4","","1234567"))assertNull(s,units(s))
        assertEquals(1000000L,units("10000.00"));assertEquals(1L,units(".01"))
        val w=EatWheel(items=listOf(WheelItem("甲",weight=12.5),WheelItem("停",weight=0.0),WheelItem("乙",weight=37.5),WheelItem("丙",weight=50.0)))
        val p=slices(wedges(w, emptyList())); assertEquals(3,p.size)
        assertEquals("甲",draw(p,1249).wedge.name);assertEquals("乙",draw(p,1250).wedge.name);assertEquals("丙",draw(p,5000).wedge.name)
        val counts=IntArray(3); val rng=Random(6382)
        repeat(100000){counts[p.indexOf(pick(p,rng=rng))]++}
        for((i,target) in listOf(12500,37500,50000).withIndex())assertTrue("count=${counts[i]}",kotlin.math.abs(counts[i]-target)<700)
        for(s in p){val angle=(360.0-s.landing)%360.0;assertTrue(angle>=s.start && angle<s.end)}
        val exact=slices(listOf(Wedge("only",5),Wedge("none",0)));assertEquals(360.0,exact.single().end,0.0)
        assertEquals(">99.99%",shareText(119999999,120000000));assertEquals("100%",shareText(5,5));assertEquals("<0.01%",shareText(1,120000000))
        repeat(100){assertNotEquals(p[0],pick(p,p[0].wedge,rng))}
    }
    @Test fun linkedDishesManualLabelsAndPayloadAreDifferent() {
        val dishes=listOf(EatDish(1,name="甲",storeName="一店"),EatDish(2,name="甲",storeName="二店"))
        val f=EatWheel(kind="food",items=listOf(WheelItem("甲")),autoDishes=true,excludedDishIds=listOf(1))
        assertEquals(listOf(2,null),wedges(f,dishes).map{it.dishId})
        val d=EatWheel(kind="drink",items=listOf(WheelItem("茶","茶饮",0.0),WheelItem("牛奶","日常")))
        assertEquals(listOf(Wedge("茶",100)),wedges(d,dishes,"茶饮"))
        val obj=Json.parseToJsonElement(EatWheels.body(d)).jsonObject
        assertFalse("ownerName" in obj || "editable" in obj || "id" in obj || "kind" in obj)
        assertFalse("weight" in obj["items"]!!.jsonArray[0].jsonObject)
        val old=Api.decode<EatWheel>("""{"kind":"custom","items":[{"name":"旧"},{"name":"零","weight":0}]}""")
        assertEquals(listOf(1.0,0.0),old.items.map{it.weight})
    }

    @Test fun legacy404AndHtmlAreReadOnly(){
        MockWebServer().use{server->server.start()
            Api.useLocalGatewayForTests(server.url("/").toString())
            try {runBlocking {
                suspend fun expect(code:Int,call:suspend ()->Unit){
                    val err=runCatching{call()}.exceptionOrNull() as? ApiException
                    assertEquals(code,err?.code)
                    assertEquals("GET",server.takeRequest().method)
                }
                server.enqueue(MockResponse.Builder().code(404).body("404 page not found").build())
                expect(404){EatWheels.list("test")}
                server.enqueue(MockResponse.Builder().code(200).body("<html>old gateway</html>").build())
                expect(405){EatWheels.list("test")}
                server.enqueue(MockResponse.Builder().code(404).body("404 page not found").build())
                expect(404){EatWheels.candidate("test",storeId=2)}
                assertEquals(3,server.requestCount)
            }}finally{Api.useLocalGatewayForTests(null)}
        }
    }

    /** Optional real Android REST models ↔ exact replacement Go binary; starts a fresh disposable DB, loopback only.
     * EAT_TEST_GO=/absolute/path/to/weighted-gateway ./gradlew :app:testDebugUnitTest. No production credentials. */
    @Test fun localGatewayTwoAccountsAclAndSideEffectFreeCandidate()=runBlocking {
        val gateway=System.getenv("EAT_TEST_GO");Assume.assumeTrue(!gateway.isNullOrBlank())
        val data=Files.createTempDirectory("native-wheel-contract").toFile()
        val port=ServerSocket(0).use{it.localPort}
        val endpoint="http://127.0.0.1:$port"
        val p=ProcessBuilder(gateway,"-addr","127.0.0.1:$port").directory(data).redirectErrorStream(true)
            .redirectOutput(data.resolve("gateway.log")).apply{environment()["EYA_DATA_DIR"]=data.path;environment()["EYA_DB_PATH"]=data.resolve("test.db").path}.start()
        Api.useLocalGatewayForTests(endpoint)
        try {
            withTimeout(15000){while(runCatching{Api.get("/health")}.isFailure)delay(80)}
            suspend fun register(name:String)=Api.decode<LoginDto>(Api.postJson("/api/auth/register",buildJsonObject{put("username",name);put("password","Fixture-only-493");put("nickname","同名")}.toString()))
            val a=register("wheel_a");val b=register("wheel_b");val c=register("wheel_c")
            val x=a.accessToken;val y=b.accessToken;val z=c.accessToken
            suspend fun denied(code:Int, block:suspend ()->Any?) {
                val exception=runCatching { block() }.exceptionOrNull()
                assertEquals(code,(exception as? ApiException)?.code)
            }
            val initial=EatWheels.list(x)
            val drink=initial.wheels.single{it.kind=="drink"};assertEquals(16,drink.items.size)
            val next=EatWheels.save(y,drink.copy(items=drink.items+WheelItem("新品","日常")))
            assertTrue(EatWheels.list(x).wheels.single{it.id==drink.id}.items.any{it.name=="新品"})
            denied(409){EatWheels.save(x,drink)};denied(403){EatWheels.delete(x,next)}
            val buddy=EatWheels.members(x).single{it.username=="wheel_b"}
            val own=EatWheels.save(x,EatWheel(name="我的转盘",items=listOf(WheelItem("常见",weight=1.25),WheelItem("暂停",weight=0.0),WheelItem("罕见",weight=.01)),visibility="selected",viewers=listOf(buddy.id)))
            val shared=EatWheels.get(y,own.id);assertFalse(shared.editable);assertTrue(shared.viewers.isEmpty());assertEquals(own.items,shared.items)
            denied(403){EatWheels.save(y,shared)};denied(403){EatWheels.delete(y,shared)};denied(404){EatWheels.get(z,own.id)}
            val priv=EatWheels.save(x,own.copy(visibility="private"));denied(404){EatWheels.get(y,own.id)}
            val pub=EatWheels.save(x,priv.copy(visibility="public"));assertFalse(EatWheels.get(z,pub.id).editable)
            denied(409){EatWheels.delete(x,priv)};EatWheels.delete(x,pub);denied(404){EatWheels.get(y,pub.id)}
            EatApi.addStore(x,"测试餐馆","本机","/uploads/eat/fixture.png");val store=EatApi.stores(x).single{it.name=="测试餐馆"}
            EatApi.addDish(x,store.id,"面",12.0,"/uploads/eat/fixture.png");val dish=EatApi.storeDetail(x,store.id).dishes.single()
            denied(403){EatApi.editStore(y,store.id,"改名","",null)};denied(403){EatApi.deleteDish(y,dish.id)}
            EatApi.editStore(x,store.id,"新店名","本机",null);EatApi.editDish(x,dish.id,store.id,"小面",14.0,null)
            assertEquals("小面",EatWheels.candidate(x,storeId=store.id).dishName)
            assertEquals(dish.id,EatWheels.candidate(x,dishId=dish.id).dishId)
            assertNull(EatApi.task(x).task);assertNull(EatApi.task(y).task)
            assertEquals(false,EatWheels.confirm(x,dish.id,false).task!!.global);assertNull(EatApi.task(y).task)
            assertTrue(EatWheels.confirm(y,dish.id,true).task!!.global);assertTrue(EatApi.task(x).overridden)
            assertTrue(EatWheels.rejoin(x).task!!.global)
            EatApi.deleteDish(x,dish.id);EatApi.deleteStore(x,store.id)
        } finally {Api.useLocalGatewayForTests(null);p.destroy();p.waitFor();data.deleteRecursively()}
    }
}
