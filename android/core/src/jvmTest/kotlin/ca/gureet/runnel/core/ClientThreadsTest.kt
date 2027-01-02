// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel.core

import io.ktor.client.HttpClient
import io.ktor.client.engine.mock.MockEngine
import io.ktor.client.engine.mock.respond
import kotlinx.coroutines.*
import java.util.concurrent.ConcurrentLinkedQueue
import java.util.concurrent.Executors
import kotlin.coroutines.CoroutineContext
import kotlin.test.*

class ClientThreadsTest {
    /** Holds what is to run until it is let go, and notes the thread that each piece came to run on. */
    private class Held : CoroutineDispatcher() {
        private val worker = Executors.newSingleThreadExecutor { Thread(it, "behind").apply { isDaemon = true } }
        val waiting = ConcurrentLinkedQueue<Runnable>()
        val ran = ConcurrentLinkedQueue<String>()
        override fun dispatch(context: CoroutineContext, block: Runnable) { waiting += block }
        fun let() = worker.execute {
            ran += Thread.currentThread().name
            waiting.remove().run()
        }
    }

    private val id = ClientIdentity("runnel-androidtv", "1.2.3", "android-tv")
    private val answers = mapOf(
        "/server" to INFO.replace("future", "home_pick"),
        "/items/7" to """{"id":7,"seq":1}""",
        "/libraries" to """{"libraries":[]}""",
        "/files/7/prepare" to """{"ticket":"p_1"}""",
        "/search" to """{"items":[{"id":7}]}""",
    )

    private fun withHeld(use: suspend CoroutineScope.(RunnelClient, Held, Server) -> Unit) {
        val http = HttpClient(MockEngine { request -> respond(answers.getValue(request.url.encodedPath.removePrefix("/api/v1"))) })
        val held = Held()
        val asks = Executors.newSingleThreadExecutor { Thread(it, "draws") }.asCoroutineDispatcher()
        val server = runBlocking { RunnelClient(id, http).check(ADDRESS) }
        asks.use { runBlocking(asks) { use(RunnelClient(id, http, held), held, server) } }
    }

    private suspend fun Held.comes() = withTimeout(5_000) { while (waiting.isEmpty()) delay(1) }

    @Test
    fun answersAreDecodedOffTheThreadThatAsks() = withHeld { client, held, server ->
        val calls: List<suspend () -> Any?> = listOf({ client.check(ADDRESS) }, { client.libraries(server, "sample") },
            { client.detail(server, "sample", 7) }, { client.search(server, "sample", "fi") },
            { client.prepare(server, "sample", 7, StreamRequest(Conversion("hevc", 10), 0).body()) })
        for ((count, call) in calls.withIndex()) {
            val answer = async {
                assertEquals("draws", Thread.currentThread().name.substringBefore(" "))
                call().also { assertEquals("draws", Thread.currentThread().name.substringBefore(" ")) }
            }
            held.comes()
            // The thread that asked is free meanwhile, and the answer waits for the other one.
            assertFalse(answer.isCompleted)
            held.let()
            assertNotNull(withTimeout(5_000) { answer.await() })
            assertEquals(List(count + 1) { "behind" }, held.ran.toList())
        }
    }

    @Test
    fun theFirstCallWaitsForTheHttpClientWhichIsMadeOnceAndElsewhere() {
        val server = com.sun.net.httpserver.HttpServer.create(java.net.InetSocketAddress("127.0.0.1", 0), 0)
        val asked = java.util.concurrent.atomic.AtomicInteger()
        server.createContext("/api/v1/server") {
            asked.incrementAndGet()
            val bytes = INFO.encodeToByteArray()
            it.sendResponseHeaders(200, bytes.size.toLong())
            it.responseBody.use { body -> body.write(bytes) }
        }
        server.start()
        val held = Held()
        try {
            RunnelClient(id, held).use { client ->
                runBlocking {
                    val address = "127.0.0.1:${server.address.port}"
                    val given = async { client.check(address) }
                    val first = async { client.check(address) }
                    val second = async { client.check(address) }
                    delay(50)
                    given.cancelAndJoin()
                    assertEquals(0, asked.get())
                    assertFalse(first.isCompleted || second.isCompleted)
                    held.let()
                    withTimeout(15_000) { awaitAll(first, second) }
                    assertEquals(listOf("behind"), held.ran.toList())
                    assertEquals(2, asked.get())
                }
            }
        } finally {
            server.stop(0)
        }
    }

    @Test
    fun aCancelledCallEndsWhileItsAnswerWaitsToBeDecoded() = withHeld { client, held, server ->
        val answer = async { client.libraries(server, "sample") }
        held.comes()
        answer.cancel()
        held.let()
        assertFailsWith<CancellationException> { withTimeout(5_000) { answer.await() } }
    }

    @Test
    fun anAnswerThatDoesNotReadIsStillAnInvalidResponse() {
        val http = HttpClient(MockEngine { request -> respond(if (request.url.encodedPath.endsWith("/server")) answers.getValue("/server") else "{") })
        runBlocking {
            val client = RunnelClient(id, http)
            val server = client.check(ADDRESS)
            assertFailsWith<ApiError.InvalidResponse> { client.libraries(server, "sample") }
            assertFailsWith<ApiError.InvalidResponse> { client.detail(server, "sample", 7) }
        }
    }
}
