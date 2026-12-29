package com.teatt.pocket.core

import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.async
import kotlinx.coroutines.cancelAndJoin
import kotlinx.coroutines.delay
import kotlinx.coroutines.runBlocking
import mockwebserver3.MockWebServer
import mockwebserver3.MockResponse
import org.junit.Assert.*
import org.junit.Test
import java.util.concurrent.TimeUnit

class ApiContractTest {
    @Test fun authenticatedMutationsAreNeverReplayed() = runBlocking {
        MockWebServer().use { server ->
            server.start()
            Api.useLocalGatewayForTests(server.url("/").toString())
            try {
                server.enqueue(MockResponse.Builder().code(503).addHeader("Retry-After", "0").body("{}").build())
                server.enqueue(MockResponse.Builder().body("""{"ok":true}""").build())
                val error = runCatching { Api.postJson("/api/eat/task/confirm", "{}", "fixture") }.exceptionOrNull()
                assertEquals(503, (error as ApiException).code)
                assertEquals(1, server.requestCount)
                assertEquals("Bearer fixture", server.takeRequest().headers["Authorization"])
                assertEquals("""{"ok":true}""", Api.get("/api/eat/wheels", "fixture"))
                assertEquals(2, server.requestCount)
                server.enqueue(MockResponse.Builder().code(409).body("""{"error":"版本冲突"}""").build())
                assertEquals(409, (runCatching { Api.putJson("/api/eat/wheels/1", "{}", "fixture") }
                    .exceptionOrNull() as ApiException).code)
                assertEquals(3, server.requestCount)
            } finally { Api.useLocalGatewayForTests(null) }
        }
    }

    @Test fun cancellationCancelsRequestAndOlderGatewayIsNotACommit(): Unit = runBlocking {
        MockWebServer().use { server ->
            server.start()
            Api.useLocalGatewayForTests(server.url("/").toString())
            try {
                server.enqueue(MockResponse.Builder().body("{}") .bodyDelay(5, TimeUnit.SECONDS).build())
                val pending = async { Api.get("/api/eat/wheels", "fixture") }
                delay(100)
                pending.cancelAndJoin()
                assertTrue(pending.isCancelled)
                assertThrows(IllegalArgumentException::class.java) { Api.useLocalGatewayForTests("https://example.com") }
            } finally { Api.useLocalGatewayForTests(null) }
        }
    }

    @Test fun titlesDecodeWithoutBreakingLegacyAccount() {
        val old = Api.decode<UserDto>("""{"id":2,"username":"alice"}""")
        assertTrue(old.title.isEmpty())
        val modern = Api.decode<UserDto>("""{"id":2,"username":"alice","title":"星星","titleColor":"#AABBCC"}""")
        assertEquals("星星", modern.title)
        assertEquals("#AABBCC", modern.titleColor)
    }
}
