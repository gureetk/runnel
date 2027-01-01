// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel.core

import io.ktor.client.engine.mock.respond
import io.ktor.http.HttpStatusCode
import io.ktor.http.content.TextContent
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.async
import kotlinx.coroutines.awaitCancellation
import kotlinx.coroutines.cancelAndJoin
import kotlinx.coroutines.launch
import kotlinx.coroutines.test.runTest
import kotlinx.serialization.json.*
import kotlin.test.*
import kotlin.uuid.Uuid

class SignInsTest {
    private class Memory : SignInStorage {
        private var bytes: ByteArray? = null
        override suspend fun read() = bytes
        override suspend fun replace(bytes: ByteArray) { this.bytes = bytes }
    }

    private val iris = """{"user":{"id":1,"name":"Iris","is_admin":true},"token":"first","scope":"full"}"""
    private val sage = """{"user":{"id":2,"name":"Sage","is_admin":false},"token":"second","scope":"playback"}"""

    @Test
    fun lastSelectionSurvivesRestartAndDisconnectClearsTheDestination() = runTest {
        val storage = Memory()
        fake { request ->
            when (request.url.encodedPath) {
                "/api/v1/server" -> respond(INFO)
                "/api/v1/auth/login" -> respond(if ("Iris" in (request.body as TextContent).text) iris else sage)
                "/api/v1/auth/me" ->
                    respond("""{"user":{"id":1,"name":"Iris","is_admin":true},"device":{"scope":"full"}}""")
                else -> error("unexpected request")
            }
        }.use { client ->
            val accounts = SignIns.open(client, storage, "TV")
            accounts.connect(ADDRESS)
            accounts.login("Iris", "example")
            accounts.login("Sage", "example")
            assertEquals(2L, accounts.lastUserId())
            accounts.select(1)
            assertEquals(1L, SignIns.open(client, storage, "TV").lastUserId())
            accounts.disconnect()
            assertNull(accounts.lastUserId())
            assertNull(SignIns.open(client, storage, "TV").read())
        }
    }

    @Test
    fun damagedBodyIsReplacedOnceWithANewDeviceId() = runTest {
        val storage = Memory()
        val old = Uuid.random().toString()
        val broken = """{"deviceId":"$old","accounts":[{"token":"synthetic-token"}]}"""
        fake { error("unexpected request") }.use { client ->
            for (body in listOf(broken.encodeToByteArray(), byteArrayOf(-1))) {
                storage.replace(body)
                assertNull(SignIns.open(client, storage, "TV").read())
                val replacement = assertNotNull(storage.read()).decodeToString()
                val id = json.parseToJsonElement(replacement).jsonObject.getValue("deviceId").jsonPrimitive.content
                assertNotEquals(old, Uuid.parse(id).toString())
                assertFalse(replacement.contains("synthetic-token"))
                assertNull(SignIns.open(client, storage, "TV").read())
                assertEquals(replacement, storage.read()!!.decodeToString())
            }
        }
    }

    @Test
    fun storageErrorsAreRetryableAndNeverQuoteInput() = runTest {
        var writes = 0
        var readFails = true
        val storage = object : SignInStorage {
            override suspend fun read(): ByteArray {
                if (readFails) error("synthetic-token")
                return "broken".encodeToByteArray()
            }

            override suspend fun replace(bytes: ByteArray) {
                writes++
                throw IllegalStateException("synthetic-token", Exception("synthetic-token"))
            }
        }
        fake { error("unexpected request") }.use { client ->
            for (expectedWrites in 0..1) {
                val failure = assertFailsWith<SignInStorageUnavailable> { SignIns.open(client, storage, "TV") }
                assertEquals(expectedWrites, writes)
                assertFalse(failure.message.orEmpty().contains("synthetic-token"))
                assertNull(failure.cause)
                readFails = false
            }
        }
    }

    @Test
    fun twoPeopleSurviveRestartAndOnlyTheRejectedTokenGoes() = runTest {
        val storage = Memory()
        val ids = mutableListOf<String>()
        val names = mutableListOf<String>()
        fake { request ->
            val bearer = request.headers["Authorization"]
            when (request.url.encodedPath) {
                "/api/v1/server" -> {
                    assertNull(bearer)
                    respond(INFO)
                }
                "/api/v1/auth/login", "/api/v1/auth/pair/start" -> {
                    val body = json.parseToJsonElement((request.body as TextContent).text).jsonObject
                    val device = body.getValue("device").jsonObject
                    ids += device.getValue("id").jsonPrimitive.content
                    names += device.getValue("name").jsonPrimitive.content
                    if ("password" in body) respond(iris)
                    else respond("""{"code":"CDE234","secret":"example","expires_in_ms":600000,"poll_every_ms":2000}""")
                }
                "/api/v1/auth/pair/poll" -> respond(sage)
                "/api/v1/auth/me" -> {
                    assertEquals("Bearer second", bearer)
                    respond("""{"user":{"id":2,"name":"Sage","is_admin":true},"device":{"scope":"playback"}}""")
                }
                "/api/v1/libraries" -> {
                    assertEquals("Bearer first", bearer)
                    respond("{}", HttpStatusCode.Unauthorized)
                }
                "/api/v1/auth/logout" -> {
                    assertEquals("Bearer second", bearer)
                    respond("", HttpStatusCode.NoContent)
                }
                else -> error("unexpected request")
            }
        }.use { client ->
            val accounts = SignIns.open(client, storage, "x".repeat(98) + "🌺")
            assertNull(accounts.read())
            accounts.connect(ADDRESS)
            val first = accounts.login("Iris", "example")
            val reopened = SignIns.open(client, storage, "é".repeat(51))
            assertEquals(SavedServer(ADDRESS, "alpha", listOf(first), "Orchid", "dev"), reopened.read())
            assertFailsWith<ApiError.NoAnswer> { reopened.select(1) }
            reopened.connect(ADDRESS)
            val pairing = reopened.startPairing()
            assertEquals(2000L, pairing.pollEveryMs)
            assertEquals(600000L, pairing.expiresInMs)
            val second = assertNotNull(reopened.poll(pairing)).accept()
            assertEquals(listOf(first, second), reopened.read()?.people)
            assertEquals(listOf("x".repeat(98), "é".repeat(50)), names)
            assertEquals(2, ids.size)
            assertEquals(Uuid.parse(ids.first()).toString(), ids.last())

            val updated = reopened.select(2)
            assertTrue(updated.user.isAdmin)
            assertFalse(updated.canAdminister)
            assertFailsWith<ApiError.SignedOut> { reopened.libraries(1) }
            assertEquals(listOf(updated), SignIns.open(client, storage, "TV").read()?.people)
            reopened.logout(2)
            assertTrue(SignIns.open(client, storage, "TV").read()!!.people.isEmpty())
        }
    }

    @Test
    fun offlineAndAlreadyRevokedLogoutOnlyRemoveTheChosenPerson() = runTest {
        for (mode in listOf("offline", "proxy", "unchecked", "revoked")) {
            val storage = Memory()
            var calls = 0
            fake { request ->
                when (request.url.encodedPath) {
                    "/api/v1/server" -> respond(INFO)
                    "/api/v1/auth/login" -> respond(if ("Iris" in (request.body as TextContent).text) iris else sage)
                    "/api/v1/auth/logout" -> {
                        calls++
                        assertEquals("Bearer first", request.headers["Authorization"])
                        when (mode) {
                            "offline" -> error("offline")
                            "proxy" -> respond("offline", HttpStatusCode.BadGateway)
                            else -> respond("{}", HttpStatusCode.Unauthorized)
                        }
                    }
                    else -> error("unexpected request")
                }
            }.use { client ->
                suspend fun open() = SignIns.open(client, storage, "TV")
                val accounts = open()
                accounts.connect(ADDRESS)
                accounts.login("Iris", "example")
                val other = accounts.login("Sage", "example")
                val active = if (mode == "unchecked") open() else accounts
                assertEquals(if (mode == "revoked") SignOut.REVOKED else SignOut.LOCAL_ONLY, active.logout(1))
                assertEquals(if (mode == "unchecked") 0 else 1, calls)
                assertEquals(SavedServer(ADDRESS, "alpha", listOf(other), "Orchid", "dev"), open().read())
                assertEquals(2L, open().lastUserId())
                assertEquals(SignOut.REVOKED, active.logout(1))
            }
        }
    }

    @Test
    fun theServerNameAndVersionSurviveARestartAndOldSavedFilesStillOpen() = runTest {
        val storage = Memory()
        fake { request ->
            when (request.url.encodedPath) {
                "/api/v1/server" -> respond(INFO)
                "/api/v1/auth/login" -> respond(iris)
                else -> error("unexpected request")
            }
        }.use { client ->
            val accounts = SignIns.open(client, storage, "TV")
            accounts.connect(ADDRESS)
            val person = accounts.login("Iris", "example")
            // A cold launch shows the server's name and version without a connection.
            assertEquals(SavedServer(ADDRESS, "alpha", listOf(person), "Orchid", "dev"),
                SignIns.open(client, storage, "TV").read())

            // Saved files from before the name was kept still open, with the name absent.
            val old = """{"deviceId":"d","address":"$ADDRESS","instanceId":"alpha",
                "accounts":[],"lastUserId":null}"""
            storage.replace(old.encodeToByteArray())
            val reopened = SignIns.open(client, storage, "TV")
            assertEquals(SavedServer(ADDRESS, "alpha", emptyList()), reopened.read())
            // The next check writes the name again.
            reopened.connect(ADDRESS)
            assertEquals("Orchid", SignIns.open(client, storage, "TV").read()?.serverName)
        }
    }

    @Test
    fun anotherInstanceAtTheSameAddressHasNoAccountsOrPendingPairing() = runTest {
        val storage = Memory()
        var info = INFO
        fake { request ->
            assertNull(request.headers["Authorization"])
            when (request.url.encodedPath) {
                "/api/v1/server" -> respond(info)
                "/api/v1/auth/login" -> respond(iris)
                "/api/v1/auth/pair/start" ->
                    respond("""{"code":"CDE234","secret":"example","expires_in_ms":600000,"poll_every_ms":2000}""")
                else -> error("a credential left for the other server")
            }
        }.use { client ->
            val accounts = SignIns.open(client, storage, "TV")
            accounts.connect(ADDRESS)
            accounts.login("Iris", "example")
            val pending = accounts.startPairing()
            info = INFO.replace("alpha", "beta")
            accounts.connect(ADDRESS)
            assertFailsWith<ApiError.Expired> { accounts.poll(pending) }
            assertFailsWith<ApiError.SignedOut> { accounts.select(1) }
            assertEquals(SavedServer(ADDRESS, "beta", emptyList(), "Orchid", "dev"), SignIns.open(client, storage, "TV").read())
        }
    }

    @Test
    fun recheckingTheServerDuringSelectionDoesNotSignAnyoneOut() = runTest {
        val started = CompletableDeferred<Unit>()
        val release = CompletableDeferred<Unit>()
        fake { request ->
            when (request.url.encodedPath) {
                "/api/v1/server" -> respond(INFO)
                "/api/v1/auth/login" -> respond(iris)
                "/api/v1/auth/me" -> {
                    started.complete(Unit)
                    release.await()
                    respond("""{"user":{"id":1,"name":"Iris","is_admin":true},"device":{"scope":"full"}}""")
                }
                else -> error("unexpected request")
            }
        }.use { client ->
            val accounts = SignIns.open(client, Memory(), "TV")
            accounts.connect(ADDRESS)
            val person = accounts.login("Iris", "example")
            val pending = async { assertFailsWith<CancellationException> { accounts.select(1) } }
            started.await()
            accounts.connect(ADDRESS)
            release.complete(Unit)
            pending.await()
            assertEquals(listOf(person), accounts.read()?.people)
        }
    }

    @Test
    fun aCheckThatIsGivenUpTakesNoConnectionFromWhatIsUnderWay() = runTest {
        val checking = CompletableDeferred<Unit>()
        var checks = 0
        fake { request ->
            when (request.url.encodedPath) {
                "/api/v1/server" -> if (checks++ == 0) respond(INFO) else {
                    checking.complete(Unit)
                    awaitCancellation()
                }
                "/api/v1/auth/login" -> respond(iris)
                "/api/v1/auth/me/prefs" -> respond("""{"defaults":{"audio_lang":"eng","sub_lang":null,"sub_mode":"off"},"series":[]}""")
                else -> error("unexpected request")
            }
        }.use { client ->
            val accounts = SignIns.open(client, Memory(), "TV")
            accounts.connect(ADDRESS)
            accounts.login("Iris", "example")
            // Home checks the server again, and is left before the answer.
            val check = launch { accounts.connect(ADDRESS) }
            checking.await()
            val asked = async { accounts.prefs(1, "alpha") }
            check.cancelAndJoin()
            assertEquals("eng", asked.await().audio)
        }
    }

    @Test
    fun lateRejectionCannotRemoveAReplacementToken() = runTest {
        val started = CompletableDeferred<Unit>()
        val release = CompletableDeferred<Unit>()
        var login = iris
        fake { request ->
            when (request.url.encodedPath) {
                "/api/v1/server" -> respond(INFO)
                "/api/v1/auth/login" -> respond(login)
                "/api/v1/auth/me" -> {
                    started.complete(Unit)
                    release.await()
                    respond("{}", HttpStatusCode.Unauthorized)
                }
                "/api/v1/libraries" -> {
                    assertEquals("Bearer newer", request.headers["Authorization"])
                    respond("""{"libraries":[]}""")
                }
                else -> error("unexpected request")
            }
        }.use { client ->
            val accounts = SignIns.open(client, Memory(), "TV")
            accounts.connect(ADDRESS)
            accounts.login("Iris", "example")
            val old = async { assertFailsWith<ApiError.SignedOut> { accounts.select(1) } }
            started.await()
            login = iris.replace("first", "newer")
            val replacement = accounts.login("Iris", "example")
            release.complete(Unit)
            old.await()
            assertEquals(listOf(replacement), accounts.read()?.people)
            assertTrue(accounts.libraries(1).isEmpty())
        }
    }

    @Test
    fun savedFileWithOldPendingRefreshesFieldStaysReadable() = runTest {
        val storage = Memory()
        storage.replace(
            (
                """{"deviceId":"dev-1","address":"http://192.0.2.10:8610","instanceId":"alpha",""" +
                    """"accounts":[{"user":{"id":1,"name":"Iris","is_admin":true},"token":"tok","scope":"full"}],""" +
                    """"lastUserId":1,"pendingDeletes":[],"pendingRefreshes":[1]}"""
                ).encodeToByteArray()
        )
        fake { error("should not make network requests") }.use { client ->
            val accounts = SignIns.open(client, storage, "TV")
            val saved = accounts.read()
            assertEquals("alpha", saved?.instanceId)
            assertEquals(listOf("Iris"), saved?.people?.map { it.user.name })
        }
    }
}
