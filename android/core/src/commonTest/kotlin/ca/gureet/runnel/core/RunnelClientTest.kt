// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel.core

import io.ktor.client.HttpClient
import io.ktor.client.engine.mock.*
import io.ktor.client.statement.HttpResponsePipeline
import io.ktor.http.*
import io.ktor.http.content.TextContent
import kotlinx.coroutines.*
import kotlinx.coroutines.test.runTest
import kotlin.test.*

internal const val ADDRESS = "http://192.0.2.3:8610"
internal const val INFO = """{"product":"runnel","version":"dev","name":"Orchid","instance_id":"alpha",
    "setup_done":true,"extra":{"new":true},"api":{"version":1,"revision":38,
    "features":["pairing","token_scope","future"]}}"""

internal fun fake(handler: MockRequestHandler) = RunnelClient(
    ClientIdentity("runnel-androidtv", "1.2.3", "android-tv"),
    HttpClient(MockEngine(handler)) { followRedirects = false },
)

class RunnelClientTest {
    @Test
    fun typedAddressesKeepExplicitPortsAndProxyPaths() {
        assertEquals(ADDRESS, serverAddress(" 192.0.2.3 "))
        assertEquals("http://192.0.2.3:9010", serverAddress("192.0.2.3:9010"))
        assertEquals("https://192.0.2.3/tv", serverAddress("https://192.0.2.3/tv/"))
        for (bad in listOf("", "bad address", "192.0.2.3:99999", "ftp://192.0.2.3", "192.0.2.3/path")) {
            assertFailsWith<ApiError.NotRunnel> { serverAddress(bad) }
        }
    }

    @Test
    fun addressesNeedAHostAndANonzeroPortBeforeUrlDefaultsApply() = runTest {
        fake { error("invalid addresses must not be probed") }.use { client ->
            for (bad in listOf("http:", "https://", "://host", "http:///", "https:///proxy", ":8610", "http://:8610",
                "host:", "host:0", "https://host:000/path", "[::1]:0", "http://::1", "[::1", "[]",
                "[name]", "[2001:::1]", "[::1]extra", "1:2:3", "[1:2:3:4:5:6:7:8:9]")) {
                assertFailsWith<ApiError.NotRunnel>(bad) { client.check(bad) }
            }
        }
        assertEquals("http://[::1]:8610", serverAddress("::1"))
        assertEquals("http://[2001:db8::1]:8610", serverAddress("[2001:db8::1]"))
        assertEquals("http://[::1]:80", serverAddress("[::1]:80"))
        assertEquals("http://host", serverAddress("http://host/"))
        assertEquals("https://host:443/media", serverAddress("https://host:443/media/"))
        val proxy = "https://[2001:db8::1]:9443/reverse/@tv%20app"
        fake {
            assertEquals("$proxy/api/v1/server", it.url.toString())
            respond(INFO)
        }.use { assertEquals(proxy, it.check("$proxy/").address) }
    }

    @Test
    fun unreadableRepliesNeverExposeHeaderOrBodyExceptions() = runTest {
        fake {
            if (it.url.encodedPath.endsWith("/server")) respond(INFO)
            else respond("""{"user":{"id":1,"name":"Iris","is_admin":false},"device":{}}""",
                headers = headersOf(HttpHeaders.ContentType, "malformed"))
        }.use { client ->
            val server = client.check(ADDRESS)
            val error = assertFailsWith<ApiError.InvalidResponse> { client.me(server, "sample") }
            assertNull(error.cause)
            assertNull(error.message)
        }
        val http = HttpClient(MockEngine { respond(INFO) })
        var cancel = false
        http.responsePipeline.intercept(HttpResponsePipeline.Receive) {
            if (cancel) throw CancellationException("cancelled")
            error("private body")
        }
        RunnelClient(ClientIdentity("runnel-androidtv", "1.2.3", "android-tv"), http).use { client ->
            val failure = assertFailsWith<ApiError.InvalidResponse> { client.check(ADDRESS) }
            assertNull(failure.cause)
            assertNull(failure.message)
            cancel = true
            assertFailsWith<CancellationException> { client.check(ADDRESS) }
        }
        fake { respond("proxy failure", HttpStatusCode.BadGateway) }.use { client ->
            assertEquals(502, assertFailsWith<ApiError.Http> { client.check(ADDRESS) }.status)
        }
        fake { throw CancellationException("cancelled") }.use { client ->
            assertFailsWith<CancellationException> { client.check(ADDRESS) }
        }
    }

    @Test
    fun discoveryReadsTheMinimumAfterVerifyingIdentity() = runTest {
        var calls = 0
        fake {
            calls++
            respond(INFO.replace("revision", """min_client":{"runnel-androidtv":"v1.10.0-rc1"},"revision"""))
        }.use { client ->
            assertNull(client.discoverCandidate { ServerCandidate(ADDRESS, "different") })
            val found = client.discoverCandidate { ServerCandidate(ADDRESS, "alpha") }
            assertEquals("v1.10.0-rc1", assertIs<DiscoveryResult.AppUpdate>(found).minimum)
            assertFailsWith<ApiError.AppTooOld> { client.check(ADDRESS) }
            assertEquals(2, calls)
        }
    }

    @Test
    fun openValuesAndUnknownFieldsDoNotLoseTheResponse() = runTest {
        fake { request ->
            assertEquals("runnel-androidtv/1.2.3 (android-tv)", request.headers["X-Runnel-Client"])
            assertEquals("", request.url.encodedQuery)
            when (request.url.encodedPath) {
                "/api/v1/server" -> {
                    assertNull(request.headers["Authorization"])
                    respond(INFO)
                }
                "/api/v1/auth/login" -> {
                    assertEquals(HttpMethod.Post, request.method)
                    val body = (request.body as TextContent).text
                    assertContains(body, """"client":"runnel-androidtv/1.2.3"""")
                    respond("""{"user":{"id":3,"name":"Iris","is_admin":true,"new":1},
                        "scope":"future","token":"sample"}""")
                }
                "/api/v1/libraries" -> {
                    assertEquals("Bearer sample", request.headers["Authorization"])
                    respond("""{"libraries":[{"id":9,"name":"Lilac","kind":"new","items":3,"unplayed":2},
                        {"id":10,"name":"Aster","kind":"shows","items":1,"unplayed":1}]}""")
                }
                else -> error("unexpected request")
            }
        }.use { client ->
            val server = client.check("192.0.2.3")
            assertEquals(ADDRESS, server.address)
            val login = client.login(server, client.device("id", "TV"), "Iris", "example")
            assertEquals(Scope.OTHER, login.scope)
            assertFalse(login.person.canAdminister)
            assertFalse(login.toString().contains(login.token))
            assertEquals(listOf(LibraryKind.OTHER, LibraryKind.SHOWS),
                client.libraries(server, login.token).map { it.kind })
        }
    }

    @Test
    fun statusFallbackAndMissingCallAreDistinct() = runTest {
        val replies = listOf(404 to "future", 404 to "no_route", 403 to "playback_only",
            429 to "future", 401 to "wrong_login", 401 to "future").iterator()
        fake { request ->
            if (request.url.encodedPath.endsWith("/server")) return@fake respond(INFO)
            val (status, code) = replies.next()
            respond("""{"error":{"code":"$code","message":"detail","extra":1}}""",
                HttpStatusCode.fromValue(status), headersOf("Retry-After", "17"))
        }.use { client ->
            val server = client.check(ADDRESS)
            suspend fun me() = client.me(server, "sample")
            val unknown = assertFailsWith<ApiError.Http> { me() }
            assertEquals(404, unknown.status)
            assertEquals("detail", unknown.detail)
            assertFailsWith<ApiError.MissingCall> { me() }
            assertFailsWith<ApiError.PlaybackOnly> { me() }
            assertEquals(17L, assertFailsWith<ApiError.TooMany> { me() }.retryAfterSeconds)
            assertFailsWith<ApiError.WrongPassword> {
                client.login(server, client.device("id", "TV"), "Iris", "example")
            }
            assertFailsWith<ApiError.SignedOut> { me() }
        }
    }

    @Test
    fun onlyAMissingPairingCodeMeansStartAgain() = runTest {
        val codes = listOf("not_found", "no_route", "future", "not_found").iterator()
        fake { request ->
            if (request.url.encodedPath.endsWith("/server")) return@fake respond(INFO)
            respond("""{"error":{"code":"${codes.next()}"}}""", HttpStatusCode.NotFound)
        }.use { client ->
            val server = client.check(ADDRESS)
            val pairing = Pairing(server, Code("CDE234", "example", 600000, 2000))
            assertFailsWith<ApiError.Expired> { client.poll(pairing) }
            assertFailsWith<ApiError.MissingCall> { client.poll(pairing) }
            assertEquals(404, assertFailsWith<ApiError.Http> { client.poll(pairing) }.status)
            assertEquals(404, assertFailsWith<ApiError.Http> { client.me(server, "sample") }.status)
        }
    }

    @Test
    fun updateRequiredStopsEvenAnotherProbe() = runTest {
        var calls = 0
        fake {
            if (++calls == 1) respond(INFO) else respond(
                """{"error":{"code":"client_too_old"},"min_client":{"runnel-androidtv":"2.0.0"}}""",
                HttpStatusCode.BadRequest,
            )
        }.use { client ->
            val server = client.check(ADDRESS)
            val error = assertFailsWith<ApiError.AppTooOld> { client.me(server, "sample") }
            assertEquals("2.0.0", error.minimum)
            assertFailsWith<ApiError.AppTooOld> { client.check(ADDRESS) }
            assertFailsWith<ApiError.AppTooOld> { client.start(server, client.device("id", "TV")) }
            assertEquals(2, calls)
        }
    }

    @Test
    fun checkProductInstanceRevisionAndFeaturesBeforeSignIn() = runTest {
        assertEquals("https://192.0.2.8/path", serverAddress("https://192.0.2.8/path/"))
        assertFailsWith<ApiError.NotRunnel> { serverAddress("$ADDRESS?t=x") }
        assertFailsWith<ApiError.NotRunnel> { serverAddress("http://name@192.0.2.1") }
        val replies = listOf("<html>", INFO.replace("runnel", "other"), INFO,
            INFO.replace("38", "37"), INFO.replace("pairing", "future2")).iterator()
        fake { respond(replies.next()) }.use { client ->
            repeat(2) { assertFailsWith<ApiError.NotRunnel> { client.check(ADDRESS) } }
            assertFailsWith<ApiError.NotRunnel> { client.check(ADDRESS, "beta") }
            assertFailsWith<ApiError.ServerTooOld> { client.check(ADDRESS) }
            val server = client.check(ADDRESS)
            assertFailsWith<ApiError.MissingCall> { client.start(server, client.device("id", "TV")) }
        }
    }

    @Test
    fun changesSendsTheCopyPositionAndNeverPutsTheTokenInTheQuery() = runTest {
        val info = """{"product":"runnel","version":"dev","name":"Orchid","instance_id":"alpha",
            "epoch":"epoch-one","setup_done":true,"api":{"version":1,"revision":38,
            "features":["changes","epoch"]}}"""
        val queries = mutableListOf<String>()
        fake { request ->
            when (request.url.encodedPath) {
                "/api/v1/server" -> respond(info)
                "/api/v1/changes" -> {
                    assertEquals("Bearer sample", request.headers["Authorization"])
                    queries += request.url.encodedQuery
                    val since = request.url.parameters["since"]!!
                    respond(
                        """{"instance_id":"alpha","epoch":"epoch-one","since":$since,
                            "upto":${since.toInt() + 2},"latest":4,"reset":false,
                            "items":[],"state":[],"prefs":[],"list":[],"deleted":[],"libraries":[],"library_ids":[1]}""",
                    )
                }
                else -> error("unexpected request")
            }
        }.use { client ->
            val server = client.check(ADDRESS)
            assertEquals(2, client.changes(server, "sample", 0).upto)
            assertEquals("since=0&limit=500", queries.single())
            assertEquals(4, client.changes(server, "sample", 2, "epoch one").upto)
            // The epoch travels encoded, and only with a sequence above zero.
            assertEquals("since=2&limit=500&epoch=epoch+one", queries.last())
            assertFailsWith<IllegalArgumentException> { client.changes(server, "sample", 0, limit = 0) }
            assertFailsWith<IllegalArgumentException> { client.changes(server, "sample", 0, limit = 2001) }
        }
    }

    @Test
    fun changesValidatesWhatACopyRestsOn() = runTest {
        fun reply(instance: String, epoch: String, since: Long, upto: Long, latest: Long) =
            """{"instance_id":"$instance","epoch":"$epoch","since":$since,"upto":$upto,"latest":$latest}"""
        val info = """{"product":"runnel","version":"dev","name":"Orchid","instance_id":"alpha",
            "epoch":"epoch-one","setup_done":true,"api":{"version":1,"revision":38,
            "features":["changes","epoch"]}}"""
        val replies = listOf(
            reply("", "epoch-one", 0, 2, 2),
            reply("alpha", "", 0, 2, 2),
            reply("alpha", "epoch-one", 1, 2, 2),
            reply("alpha", "epoch-one", 0, 5, 2),
        ).iterator()
        fake { request ->
            when (request.url.encodedPath) {
                "/api/v1/server" -> respond(info)
                "/api/v1/changes" -> respond(replies.next())
                else -> error("unexpected request")
            }
        }.use { client ->
            val server = client.check(ADDRESS)
            repeat(4) { assertFailsWith<ApiError.InvalidResponse> { client.changes(server, "sample", 0) } }
        }
        // A server without the calls answers MissingCall before anything is sent.
        fake { request ->
            when (request.url.encodedPath) {
                "/api/v1/server" -> respond(INFO)
                else -> error("unexpected request")
            }
        }.use { client ->
            assertFailsWith<ApiError.MissingCall> { client.changes(client.check(ADDRESS), "sample", 0) }
        }
    }

    @Test
    fun changesRejectsMalformedPagesAndKeepsValidEdgeCases() = runTest {
        val info = """{"product":"runnel","version":"dev","name":"Orchid","instance_id":"alpha",
            "epoch":"epoch-one","setup_done":true,"api":{"version":1,"revision":38,
            "features":["changes","epoch"]}}"""
        val malformed = listOf(
            // Missing library_ids must NOT default to emptyList() and wipe copies.
            """{"instance_id":"alpha","epoch":"epoch-one","since":0,"upto":1,"latest":1,"reset":false,
                "items":[],"state":[],"prefs":[],"list":[],"deleted":[],"libraries":[]}""",
            // Explicit null library_ids must NOT coerce to emptyList().
            """{"instance_id":"alpha","epoch":"epoch-one","since":0,"upto":1,"latest":1,"reset":false,
                "items":[],"state":[],"prefs":[],"list":[],"deleted":[],"libraries":[],"library_ids":null}""",
            // Missing reset flag.
            """{"instance_id":"alpha","epoch":"epoch-one","since":0,"upto":1,"latest":1,
                "items":[],"state":[],"prefs":[],"list":[],"deleted":[],"libraries":[],"library_ids":[1]}""",
            // Null items array.
            """{"instance_id":"alpha","epoch":"epoch-one","since":0,"upto":1,"latest":1,"reset":false,
                "items":null,"state":[],"prefs":[],"list":[],"deleted":[],"libraries":[],"library_ids":[1]}""",
            // Missing items array on non-reset page.
            """{"instance_id":"alpha","epoch":"epoch-one","since":0,"upto":1,"latest":1,"reset":false,
                "state":[],"prefs":[],"list":[],"deleted":[],"libraries":[],"library_ids":[1]}""",
            // Missing listed_at removal indicator must NOT default to null (unlist).
            """{"instance_id":"alpha","epoch":"epoch-one","since":0,"upto":1,"latest":1,"reset":false,
                "items":[],"state":[],"prefs":[],"list":[{"item_id":1,"seq":1}],
                "deleted":[],"libraries":[],"library_ids":[1]}""",
            // Missing sub_mode removal indicator must NOT default to null (prefs reset).
            """{"instance_id":"alpha","epoch":"epoch-one","since":0,"upto":1,"latest":1,"reset":false,
                "items":[],"state":[],"prefs":[{"series_id":1,"seq":1}],"list":[],
                "deleted":[],"libraries":[],"library_ids":[1]}""",
            // Missing or null item type must NOT default to OTHER.
            """{"instance_id":"alpha","epoch":"epoch-one","since":0,"upto":1,"latest":1,"reset":false,
                "items":[{"id":1,"library_id":1,"title":"X","sort_title":"x","available":true,"added_at":1,"seq":1}],
                "state":[],"prefs":[],"list":[],"deleted":[],"libraries":[],"library_ids":[1]}""",
            """{"instance_id":"alpha","epoch":"epoch-one","since":0,"upto":1,"latest":1,"reset":false,
                "items":[{"id":1,"type":null,"library_id":1,"title":"X","sort_title":"x","available":true,"added_at":1,"seq":1}],
                "state":[],"prefs":[],"list":[],"deleted":[],"libraries":[],"library_ids":[1]}""",
            // Missing library roots or null kind.
            """{"instance_id":"alpha","epoch":"epoch-one","since":0,"upto":1,"latest":1,"reset":false,
                "items":[],"state":[],"prefs":[],"list":[],"deleted":[],
                "libraries":[{"id":1,"name":"L","kind":"movies","new_on_home":true,"seq":1}],"library_ids":[1]}""",
            """{"instance_id":"alpha","epoch":"epoch-one","since":0,"upto":1,"latest":1,"reset":false,
                "items":[],"state":[],"prefs":[],"list":[],"deleted":[],
                "libraries":[{"id":1,"name":"L","kind":null,"new_on_home":true,"roots":[],"seq":1}],"library_ids":[1]}""",
        )
        for ((index, payload) in malformed.withIndex()) {
            fake { request ->
                when (request.url.encodedPath) {
                    "/api/v1/server" -> respond(info)
                    "/api/v1/changes" -> respond(payload)
                    else -> error("unexpected request")
                }
            }.use { client ->
                val server = client.check(ADDRESS)
                assertFailsWith<ApiError.InvalidResponse>("case $index should fail: $payload") {
                    client.changes(server, "sample", 0)
                }
            }
        }

        // Valid edge cases: empty library_ids, explicit null removals, unfamiliar open enums,
        // unknown fields, opaque epoch, parent seq > upto, and reset response.
        val valid = listOf(
            // Legitimate empty library_ids.
            0L to """{"instance_id":"alpha","epoch":"opaque/epoch.2","since":0,"upto":0,"latest":0,"reset":false,
                "total":{"items":0},"items":[],"state":[],"prefs":[],"list":[],"deleted":[],"libraries":[],
                "library_ids":[],"future_flag":true}""",
            // Explicit null removal indicators + unfamiliar enum values + parent ahead of upto.
            0L to """{"instance_id":"alpha","epoch":"opaque/epoch.2","since":0,"upto":2,"latest":5,"reset":false,
                "items":[{"id":10,"type":"reel","library_id":1,"title":"Parent","sort_title":"parent",
                    "available":true,"added_at":1,"seq":5,"extra":1}],
                "state":[{"item_id":10,"position_ms":0,"played":false,"play_count":0,"last_played_at":null,"file_id":null,"seq":2}],
                "prefs":[{"series_id":10,"audio_lang":null,"audio_title":null,"audio_channels":null,
                    "sub_lang":null,"sub_title":null,"sub_forced":null,"sub_mode":null,"seq":2},
                    {"series_id":11,"audio_lang":null,"audio_title":null,"audio_channels":null,
                    "sub_lang":null,"sub_title":null,"sub_forced":null,"sub_mode":"future_mode","seq":2}],
                "list":[{"item_id":10,"listed_at":null,"seq":2}],
                "deleted":[],"libraries":[{"id":1,"name":"Lib","kind":"future_kind","new_on_home":true,
                    "roots":[{"id":1,"available":true}],"seq":1}],"library_ids":[1]}""",
            // Valid reset response (minimal 04-api.md shape without non-reset arrays).
            2L to """{"instance_id":"alpha","epoch":"opaque/epoch.3","latest":9,"reset":true,"library_ids":[1]}""",
        )
        for ((since, payload) in valid) {
            fake { request ->
                when (request.url.encodedPath) {
                    "/api/v1/server" -> respond(info)
                    "/api/v1/changes" -> respond(payload)
                    else -> error("unexpected request")
                }
            }.use { client ->
                val server = client.check(ADDRESS)
                val decoded = client.changes(server, "sample", since, if (since > 0) "opaque/epoch.2" else null)
                assertEquals("alpha", decoded.instanceId)
            }
        }
    }

    @Test
    fun lossOfConnectionIsDifferentFromCancellation() = runTest {
        fake { error("offline") }.use { client ->
            assertFailsWith<ApiError.NoAnswer> { client.check(ADDRESS) }
        }
        val started = CompletableDeferred<Unit>()
        fake {
            started.complete(Unit)
            awaitCancellation()
        }.use { client ->
            val job = async { client.check(ADDRESS) }
            started.await()
            job.cancel()
            assertFailsWith<CancellationException> { job.await() }
        }
    }
}
