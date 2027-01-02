// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel.core

import io.ktor.client.HttpClient
import io.ktor.client.engine.mock.*
import io.ktor.client.plugins.HttpTimeout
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
    fun aRefusedStreamSaysWhyAndFontsComeInPieces() = runTest {
        val font = ByteArray(200_000) { it.toByte() }
        var answer: Triple<HttpStatusCode, String, Headers> = Triple(HttpStatusCode.ServiceUnavailable, """{"error":{"code":"busy"},"reason":"starting",
            "holders":[{"user":"Noor","device":null,"stalled_ms":7},{}]}""", headersOf(HttpHeaders.RetryAfter, "7"))
        val asked = mutableListOf<String>()
        val client = RunnelClient(ClientIdentity("runnel-androidtv", "1.0.0", "android-tv"), HttpClient(MockEngine { request ->
            when {
                request.url.encodedPath.endsWith("/server") -> respond(INFO.replaceFirst("{", """{"transcode":{"hw":"none","video":["hevc","vvc"],"slots":1},"""))
                "attachments" in request.url.encodedPath && answer.first.isSuccess() -> respond(font).also { asked += request.url.encodedPathAndQuery }
                else -> respond(answer.second, answer.first, answer.third)
            }
        }) { install(HttpTimeout) })
        val server = client.check("192.0.2.10")
        assertEquals(listOf("hevc", "vvc"), server.info.transcode.video)
        val body = StreamRequest(Conversion("hevc", 10), 5_000).body()
        val busy = assertFailsWith<ApiError.Busy> { client.prepare(server, "token", 7, body) }
        assertEquals(listOf("starting", listOf(SlotHolder("Noor", null, 7), SlotHolder()), 7L), listOf(busy.reason, busy.holders, busy.retryAfterSeconds))
        val file = MediaFile(7, fingerprint = "a b")
        assertFailsWith<ApiError.Busy> { client.attachment(server, "token", file, 4) { _, _ -> } }
        answer = Triple(HttpStatusCode.Conflict, """{"error":{"code":"unsupported"},"supported":{"video":[]},"max_h":1080}""", headersOf())
        assertEquals(1080, assertFailsWith<ApiError.Unsupported> { client.prepare(server, "token", 7, body) }.maxHeight)
        answer = Triple(HttpStatusCode.Conflict, """{"error":{"code":"unsupported"},"supported":{"video":["h264"]},"reason":"dolby_vision"}""", headersOf())
        assertEquals("dolby_vision", assertFailsWith<ApiError.Unsupported> { client.prepare(server, "token", 7, body) }.reason)
        answer = Triple(HttpStatusCode.OK, """{"ticket":"p_1","expires_in_ms":30000,"sidecar":{"ready":false}}""", headersOf())
        assertEquals("p_1", client.prepare(server, "token", 7, body))
        answer = Triple(HttpStatusCode.NoContent, "", headersOf())
        assertEquals(null, client.prepare(server, "token", 7, body))
        var came = ByteArray(0)
        client.attachment(server, "token", file, 4) { bytes, count -> came += bytes.copyOf(count) }
        assertTrue(font.contentEquals(came))
        assertEquals(listOf("/api/v1/files/7/attachments/4?fp=a+b"), asked)
    }

    @Test
    fun picksStopAtCountAndNeverRequestMoreThanTwo() = runTest {
        for (count in listOf(0, 1, 2, 12)) {
            val skips = mutableListOf<Int>()
            fake { request ->
                if (request.url.encodedPath.endsWith("/server")) respond(INFO.replace("future", "home_pick"))
                else {
                    assertEquals("/api/v1/home/pick", request.url.encodedPath)
                    assertEquals("Bearer invented", request.headers[HttpHeaders.Authorization])
                    val skip = request.url.parameters["skip"]!!.toInt()
                    skips.add(skip)
                    val entry = if (count == 0) "null" else
                        """{"item":{"id":${skip + 1},"type":"movie","library_id":1,"title":"Film $skip","sort_title":"film $skip","available":true,"added_at":0,"seq":1}}"""
                    respond("""{"day":"2026-12-31","count":$count,"pick":$entry}""")
                }
            }.use { client ->
                assertEquals((1L..minOf(2, count).toLong()).toList(), client.homePicks(client.check(ADDRESS), "invented"))
            }
            assertEquals((0 until maxOf(1, minOf(count, 2))).toList(), skips)
        }
    }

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
    fun malformedSequenceWindowsAndContradictoryResetsAreRejectedWhileValidCasesPass() = runTest {
        val info = """{"product":"runnel","name":"Juniper","version":"0.4.0","instance_id":"alpha",
            "epoch":"epoch-one","setup_done":true,
            "api":{"version":1,"revision":38,"features":["changes","epoch","token_scope","pairing"]}}"""

        val rejected = listOf(
            // Stale state (seq == since and seq < since) and future state (seq > upto).
            10L to """{"instance_id":"alpha","epoch":"epoch-one","since":10,"upto":15,"latest":20,"reset":false,
                "items":[],"state":[{"item_id":1,"position_ms":0,"played":false,"play_count":0,"seq":10}],
                "prefs":[],"list":[],"deleted":[],"libraries":[],"library_ids":[1]}""",
            10L to """{"instance_id":"alpha","epoch":"epoch-one","since":10,"upto":15,"latest":20,"reset":false,
                "items":[],"state":[{"item_id":1,"position_ms":0,"played":false,"play_count":0,"seq":5}],
                "prefs":[],"list":[],"deleted":[],"libraries":[],"library_ids":[1]}""",
            10L to """{"instance_id":"alpha","epoch":"epoch-one","since":10,"upto":15,"latest":20,"reset":false,
                "items":[],"state":[{"item_id":1,"position_ms":0,"played":false,"play_count":0,"seq":16}],
                "prefs":[],"list":[],"deleted":[],"libraries":[],"library_ids":[1]}""",
            // Stale list (upsert and null removal) and future list.
            10L to """{"instance_id":"alpha","epoch":"epoch-one","since":10,"upto":15,"latest":20,"reset":false,
                "items":[],"state":[],"prefs":[],"list":[{"item_id":1,"listed_at":100,"seq":9}],
                "deleted":[],"libraries":[],"library_ids":[1]}""",
            10L to """{"instance_id":"alpha","epoch":"epoch-one","since":10,"upto":15,"latest":20,"reset":false,
                "items":[],"state":[],"prefs":[],"list":[{"item_id":1,"listed_at":null,"seq":10}],
                "deleted":[],"libraries":[],"library_ids":[1]}""",
            10L to """{"instance_id":"alpha","epoch":"epoch-one","since":10,"upto":15,"latest":20,"reset":false,
                "items":[],"state":[],"prefs":[],"list":[{"item_id":1,"listed_at":100,"seq":16}],
                "deleted":[],"libraries":[],"library_ids":[1]}""",
            // Stale prefs (upsert and null reset) and future prefs.
            10L to """{"instance_id":"alpha","epoch":"epoch-one","since":10,"upto":15,"latest":20,"reset":false,
                "items":[],"state":[],"prefs":[{"series_id":10,"sub_mode":"on","seq":10}],
                "list":[],"deleted":[],"libraries":[],"library_ids":[1]}""",
            10L to """{"instance_id":"alpha","epoch":"epoch-one","since":10,"upto":15,"latest":20,"reset":false,
                "items":[],"state":[],"prefs":[{"series_id":10,"sub_mode":null,"seq":4}],
                "list":[],"deleted":[],"libraries":[],"library_ids":[1]}""",
            10L to """{"instance_id":"alpha","epoch":"epoch-one","since":10,"upto":15,"latest":20,"reset":false,
                "items":[],"state":[],"prefs":[{"series_id":10,"sub_mode":"on","seq":16}],
                "list":[],"deleted":[],"libraries":[],"library_ids":[1]}""",
            // Stale and future library rows.
            10L to """{"instance_id":"alpha","epoch":"epoch-one","since":10,"upto":15,"latest":20,"reset":false,
                "items":[],"state":[],"prefs":[],"list":[],"deleted":[],
                "libraries":[{"id":1,"name":"Films","kind":"movies","new_on_home":true,"roots":[],"seq":10}],
                "library_ids":[1]}""",
            10L to """{"instance_id":"alpha","epoch":"epoch-one","since":10,"upto":15,"latest":20,"reset":false,
                "items":[],"state":[],"prefs":[],"list":[],"deleted":[],
                "libraries":[{"id":1,"name":"Films","kind":"movies","new_on_home":true,"roots":[],"seq":16}],
                "library_ids":[1]}""",
            // Stale item, future movie, future episode, unreferenced future series/season, parent > latest,
            // and non-empty deleted on an empty window (since == upto).
            10L to """{"instance_id":"alpha","epoch":"epoch-one","since":10,"upto":15,"latest":20,"reset":false,
                "items":[{"id":1,"type":"movie","library_id":1,"title":"A","sort_title":"a","available":true,"added_at":1,"seq":10}],
                "state":[],"prefs":[],"list":[],"deleted":[],"libraries":[],"library_ids":[1]}""",
            10L to """{"instance_id":"alpha","epoch":"epoch-one","since":10,"upto":15,"latest":20,"reset":false,
                "items":[{"id":1,"type":"movie","library_id":1,"title":"A","sort_title":"a","available":true,"added_at":1,"seq":18}],
                "state":[],"prefs":[],"list":[],"deleted":[],"libraries":[],"library_ids":[1]}""",
            10L to """{"instance_id":"alpha","epoch":"epoch-one","since":10,"upto":15,"latest":20,"reset":false,
                "items":[{"id":30,"type":"episode","library_id":2,"series_id":10,"season_id":20,"title":"E","sort_title":"e","available":true,"added_at":1,"seq":18}],
                "state":[],"prefs":[],"list":[],"deleted":[],"libraries":[],"library_ids":[2]}""",
            10L to """{"instance_id":"alpha","epoch":"epoch-one","since":10,"upto":15,"latest":20,"reset":false,
                "items":[{"id":10,"type":"series","library_id":2,"title":"S","sort_title":"s","available":true,"added_at":1,"seq":18}],
                "state":[],"prefs":[],"list":[],"deleted":[],"libraries":[],"library_ids":[2]}""",
            10L to """{"instance_id":"alpha","epoch":"epoch-one","since":10,"upto":15,"latest":20,"reset":false,
                "items":[{"id":20,"type":"season","library_id":2,"series_id":10,"title":"S1","sort_title":"s1","available":true,"added_at":1,"seq":18}],
                "state":[],"prefs":[],"list":[],"deleted":[],"libraries":[],"library_ids":[2]}""",
            10L to """{"instance_id":"alpha","epoch":"epoch-one","since":10,"upto":15,"latest":20,"reset":false,
                "items":[
                    {"id":10,"type":"series","library_id":2,"title":"S","sort_title":"s","available":true,"added_at":1,"seq":21},
                    {"id":30,"type":"episode","library_id":2,"series_id":10,"season_id":20,"title":"E","sort_title":"e","available":true,"added_at":1,"seq":12}
                ],
                "state":[],"prefs":[],"list":[],"deleted":[],"libraries":[],"library_ids":[2]}""",
            10L to """{"instance_id":"alpha","epoch":"epoch-one","since":10,"upto":10,"latest":20,"reset":false,
                "items":[],"state":[],"prefs":[],"list":[],"deleted":[1],"libraries":[],"library_ids":[1]}""",
            // Duplicate primary ids inside one page.
            10L to """{"instance_id":"alpha","epoch":"epoch-one","since":10,"upto":15,"latest":20,"reset":false,
                "items":[],"state":[
                    {"item_id":1,"position_ms":9000,"played":true,"play_count":2,"seq":14},
                    {"item_id":1,"position_ms":100,"played":false,"play_count":0,"seq":12}
                ],"prefs":[],"list":[],"deleted":[],"libraries":[],"library_ids":[1]}""",
            // Contradictory reset payloads carrying nonempty known change arrays (all 6 arrays) or total.
            10L to """{"instance_id":"alpha","epoch":"epoch-two","since":10,"upto":10,"latest":20,"reset":true,
                "items":[{"id":1,"type":"movie","library_id":1,"title":"A","sort_title":"a","available":true,"added_at":1,"seq":11}],
                "state":[],"prefs":[],"list":[],"deleted":[],"libraries":[],"library_ids":[1]}""",
            10L to """{"instance_id":"alpha","epoch":"epoch-two","since":10,"upto":10,"latest":20,"reset":true,
                "items":[],"state":[{"item_id":1,"position_ms":0,"played":false,"play_count":0,"seq":11}],
                "prefs":[],"list":[],"deleted":[],"libraries":[],"library_ids":[1]}""",
            10L to """{"instance_id":"alpha","epoch":"epoch-two","since":10,"upto":10,"latest":20,"reset":true,
                "items":[],"state":[],"prefs":[{"series_id":10,"sub_mode":"on","seq":11}],
                "list":[],"deleted":[],"libraries":[],"library_ids":[1]}""",
            10L to """{"instance_id":"alpha","epoch":"epoch-two","since":10,"upto":10,"latest":20,"reset":true,
                "items":[],"state":[],"prefs":[],"list":[{"item_id":1,"listed_at":100,"seq":11}],
                "deleted":[],"libraries":[],"library_ids":[1]}""",
            10L to """{"instance_id":"alpha","epoch":"epoch-two","since":10,"upto":10,"latest":20,"reset":true,
                "items":[],"state":[],"prefs":[],"list":[],"deleted":[1],"libraries":[],"library_ids":[1]}""",
            10L to """{"instance_id":"alpha","epoch":"epoch-two","since":10,"upto":10,"latest":20,"reset":true,
                "items":[],"state":[],"prefs":[],"list":[],"deleted":[],
                "libraries":[{"id":1,"name":"Films","kind":"movies","new_on_home":true,"roots":[],"seq":11}],
                "library_ids":[1]}""",
            10L to """{"instance_id":"alpha","epoch":"epoch-two","since":10,"upto":10,"latest":20,"reset":true,
                "total":{"items":1},"items":[],"state":[],"prefs":[],"list":[],"deleted":[],"libraries":[],"library_ids":[1]}""",
            // Invalid reset cursor fields: reset for since=0, since=0 supplied, mismatched since, mismatched/zero upto, dangling upto.
            0L to """{"instance_id":"alpha","epoch":"epoch-two","latest":20,"reset":true,"library_ids":[1]}""",
            10L to """{"instance_id":"alpha","epoch":"epoch-two","since":0,"upto":0,"latest":20,"reset":true,"library_ids":[1]}""",
            10L to """{"instance_id":"alpha","epoch":"epoch-two","since":9,"upto":9,"latest":20,"reset":true,"library_ids":[1]}""",
            10L to """{"instance_id":"alpha","epoch":"epoch-two","since":10,"upto":0,"latest":20,"reset":true,"library_ids":[1]}""",
            10L to """{"instance_id":"alpha","epoch":"epoch-two","since":10,"upto":11,"latest":20,"reset":true,"library_ids":[1]}""",
            10L to """{"instance_id":"alpha","epoch":"epoch-two","upto":10,"latest":20,"reset":true,"library_ids":[1]}""",
        )
        for ((index, entry) in rejected.withIndex()) {
            val (since, payload) = entry
            fake { request ->
                when (request.url.encodedPath) {
                    "/api/v1/server" -> respond(info)
                    "/api/v1/changes" -> respond(payload)
                    else -> error("unexpected request")
                }
            }.use { client ->
                val server = client.check(ADDRESS)
                assertFailsWith<ApiError.InvalidResponse>("case $index (since=$since) should fail: $payload") {
                    client.changes(server, "sample", since, if (since > 0) "epoch-one" else null)
                }
            }
        }

        // Valid preserved cases: minimal reset, restored-server reset (since == upto > latest),
        // contextual parent rows referenced by in-window children, unknown enum values and unknown fields.
        val accepted = listOf(
            // Minimal reset with unknown field.
            10L to """{"instance_id":"alpha","epoch":"epoch-two","latest":20,"reset":true,"library_ids":[1],"future":true}""",
            // Restored-server full reset where since == upto > latest.
            50L to """{"instance_id":"alpha","epoch":"epoch-restored","since":50,"upto":50,"latest":12,"reset":true,
                "items":[],"state":[],"prefs":[],"list":[],"deleted":[],"libraries":[],"library_ids":[1],"extra":"ok"}""",
            // Minimal restored-server reset where requested since > latest.
            50L to """{"instance_id":"alpha","epoch":"epoch-restored","latest":12,"reset":true,"library_ids":[1]}""",
            // Contextual series and season rows ahead of upto (<= latest) referenced by an in-window episode.
            10L to """{"instance_id":"alpha","epoch":"epoch-one","since":10,"upto":15,"latest":20,"reset":false,
                "items":[
                    {"id":10,"type":"series","library_id":2,"title":"Show","sort_title":"show","available":true,"added_at":1,"seq":20,"extra_parent":1},
                    {"id":20,"type":"season","library_id":2,"series_id":10,"season":1,"title":"S1","sort_title":"s1","available":true,"added_at":1,"seq":18},
                    {"id":30,"type":"episode","library_id":2,"series_id":10,"season_id":20,"season":1,"episode":1,"title":"E1","sort_title":"e1","available":true,"added_at":1,"seq":12}
                ],
                "state":[],"prefs":[],"list":[],"deleted":[],"libraries":[],"library_ids":[2]}""",
            // Contextual series ahead of upto referenced by an in-window season + unknown enum values/fields.
            10L to """{"instance_id":"alpha","epoch":"epoch-one","since":10,"upto":15,"latest":20,"reset":false,"extra_root":9,
                "items":[
                    {"id":10,"type":"series","library_id":2,"title":"Show","sort_title":"show","available":true,"added_at":1,"seq":19},
                    {"id":20,"type":"season","library_id":2,"series_id":10,"season":1,"title":"S1","sort_title":"s1","available":true,"added_at":1,"seq":14},
                    {"id":40,"type":"reel","library_id":2,"title":"Future","sort_title":"future","available":true,"added_at":1,"seq":17}
                ],
                "state":[],"prefs":[{"series_id":10,"sub_mode":"future_mode","seq":13}],
                "list":[],"deleted":[],
                "libraries":[{"id":2,"name":"Shows","kind":"future_kind","new_on_home":true,"roots":[],"seq":11}],
                "library_ids":[2]}""",
        )
        for ((index, entry) in accepted.withIndex()) {
            val (since, payload) = entry
            fake { request ->
                when (request.url.encodedPath) {
                    "/api/v1/server" -> respond(info)
                    "/api/v1/changes" -> respond(payload)
                    else -> error("unexpected request")
                }
            }.use { client ->
                val server = client.check(ADDRESS)
                val decoded = client.changes(server, "sample", since, "epoch-one")
                assertEquals("alpha", decoded.instanceId, "accepted case $index")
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
