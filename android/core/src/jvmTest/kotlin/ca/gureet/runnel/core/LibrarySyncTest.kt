// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel.core

import io.ktor.client.engine.mock.respond
import io.ktor.client.request.HttpRequestData
import io.ktor.http.HttpStatusCode
import io.ktor.http.content.TextContent
import java.io.File
import java.nio.file.Files
import java.util.concurrent.atomic.AtomicInteger
import kotlin.test.Test
import kotlin.test.assertEquals
import kotlin.test.assertFailsWith
import kotlin.test.assertFalse
import kotlin.test.assertIs
import kotlin.test.assertNotNull
import kotlin.test.assertNull
import kotlin.test.assertTrue
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.async
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import kotlinx.coroutines.test.runTest
import kotlinx.serialization.encodeToString

class LibrarySyncTest {

    // ---- builders -----------------------------------------------------------

    private class Memory : SignInStorage {
        var bytes: ByteArray? = null
        override suspend fun read() = bytes
        override suspend fun replace(bytes: ByteArray) { this.bytes = bytes }
    }

    private val serverInfo = """{"product":"runnel","version":"1.4.0","name":"Orchid","instance_id":"alpha",
        "epoch":"epoch-one","setup_done":true,"api":{"version":1,"revision":38,
        "features":["token_scope","changes","epoch"]}}"""
    private val iris = """{"user":{"id":1,"name":"Iris","is_admin":true},
        "token":"rn_secret_token_do_not_store","scope":"full"}"""
    private val sage = """{"user":{"id":2,"name":"Sage","is_admin":false},"token":"sage-token","scope":"full"}"""

    private fun tempDir(): File = Files.createTempDirectory("runnel-sync").toFile()

    private suspend fun installation(
        client: RunnelClient,
        storage: Memory,
        directory: File,
    ): Pair<SignIns, LibrarySync> {
        val store = FileCopyStore(directory)
        val accounts = SignIns.open(client, storage, "TV", store)
        return accounts to LibrarySync(client, accounts, store)
    }

    /** A second handle on the copy, the way a screen reads it while the engine holds its own. */
    private suspend fun snapshotOf(directory: File, userId: Long): CopySnapshot =
        FileCopyStore(directory).open(userId).use { it.snapshot() }

    private fun loginReply(request: HttpRequestData): String =
        if ("Iris" in (request.body as TextContent).text) iris else sage

    private fun page(
        instanceId: String = "alpha",
        epoch: String = "epoch-one",
        since: Long = 0,
        upto: Long,
        latest: Long = upto,
        reset: Boolean = false,
        total: SyncTotal? = null,
        items: List<ItemCard> = emptyList(),
        state: List<ChangedState> = emptyList(),
        prefs: List<ChangedPrefs> = emptyList(),
        list: List<ChangedListing> = emptyList(),
        deleted: List<Long> = emptyList(),
        libraries: List<ChangedLibrary> = emptyList(),
        libraryIds: List<Long> = listOf(1, 2),
    ): ChangesPage = ChangesPage(
        instanceId = instanceId,
        epoch = epoch,
        since = since,
        upto = upto,
        latest = latest,
        reset = reset,
        total = total,
        items = items,
        state = state,
        prefs = prefs,
        list = list,
        deleted = deleted,
        libraries = libraries,
        libraryIds = libraryIds,
    )

    private fun library(
        id: Long,
        kind: LibraryKind = LibraryKind.MOVIES,
        roots: List<LibraryRoot> = listOf(LibraryRoot(id)),
    ): ChangedLibrary = ChangedLibrary(id = id, name = "Library $id", kind = kind, roots = roots, seq = id)

    private fun movie(
        id: Long,
        libraryId: Long = 1,
        seq: Long = id,
        title: String = "Film $id",
        genres: List<String> = emptyList(),
    ): ItemCard = ItemCard(
        id = id,
        type = ItemType.MOVIE,
        libraryId = libraryId,
        rootId = 1,
        title = title,
        sortTitle = title.lowercase(),
        genres = genres,
        seq = seq,
    )

    private fun seriesItem(
        id: Long,
        libraryId: Long = 2,
        seq: Long = id,
        counts: CardCounts? = null,
    ): ItemCard = ItemCard(
        id = id,
        type = ItemType.SERIES,
        libraryId = libraryId,
        rootId = 2,
        title = "Show $id",
        sortTitle = "show $id",
        counts = counts,
        seq = seq,
    )

    private fun episode(
        id: Long,
        seriesId: Long,
        season: Int,
        episode: Int?,
        libraryId: Long = 2,
        seq: Long = id,
    ): ItemCard = ItemCard(
        id = id,
        type = ItemType.EPISODE,
        libraryId = libraryId,
        seriesId = seriesId,
        seriesTitle = "Show $seriesId",
        season = season,
        episode = episode,
        title = "Episode $id",
        sortTitle = "episode $id",
        seq = seq,
    )

    // ---- the rules of section 5 ---------------------------------------------

    @Test
    fun aFirstSyncWalksEveryPageAndCountsWhatItApplies() = runTest {
        val directory = tempDir()
        val storage = Memory()
        val queries = mutableListOf<String>()
        val progress = mutableListOf<SyncProgress>()
        var peeked = false
        fake { request ->
            when (request.url.encodedPath) {
                "/api/v1/server" -> respond(serverInfo)
                "/api/v1/auth/login" -> respond(iris)
                "/api/v1/changes" -> {
                    queries += request.url.encodedQuery
                    respond(json.encodeToString(when (request.url.parameters["since"]) {
                        "0" -> page(
                            since = 0, upto = 2, latest = 6, total = SyncTotal(2),
                            libraries = listOf(library(1)),
                            items = listOf(seriesItem(377, libraryId = 1, seq = 1), movie(1, seq = 2)),
                        )
                        "2" -> page(
                            since = 2, upto = 4, latest = 6,
                            items = listOf(seriesItem(377, libraryId = 1, seq = 4), movie(2, seq = 3)),
                        )
                        else -> page(since = 4, upto = 6, latest = 6, items = listOf(movie(3, seq = 5)))
                    }))
                }
                else -> error("unexpected request")
            }
        }.use { client ->
            val (accounts, sync) = installation(client, storage, directory)
            accounts.connect(ADDRESS)
            accounts.login("Iris", "example")
            val result = sync.sync(1, limit = 2) { applied ->
                progress += applied
                // A committed page says not completed while pages remain, and the phase moves.
                if (!peeked) {
                    peeked = true
                    assertEquals(SyncPhase.Syncing(applied), sync.phase(1).value)
                    FileCopyStore(directory).open(1).use { copy -> assertFalse(copy.state().completed) }
                }
            }
            assertEquals(3, result.pages)
            assertEquals(0, result.resets)
            // The first page has no epoch to give; the rest build on the page before them.
            assertEquals(
                listOf(
                    "since=0&limit=2",
                    "since=2&limit=2&epoch=epoch-one",
                    "since=4&limit=2&epoch=epoch-one",
                ),
                queries,
            )
            // The parent sent again is counted once; the count may pass the total (5).
            assertEquals(
                listOf(SyncProgress(2, 2, false), SyncProgress(3, 2, false), SyncProgress(4, 2, false)),
                progress,
            )
            val state = assertNotNull(sync.state(1, "alpha"))
            assertEquals(6, state.seq)
            assertEquals("epoch-one", state.epoch)
            assertTrue(state.completed)
            assertEquals(2, state.totalItems)
            assertEquals(4, state.itemCount)
            assertEquals(4, snapshotOf(directory, 1).items.size)
            assertIs<SyncPhase.Done>(sync.phase(1).value)
        }
    }

    @Test
    fun anIncrementalSyncBringsChangesAndTakesWhatIsGone() = runTest {
        val directory = tempDir()
        val storage = Memory()
        val queries = mutableListOf<String>()
        fake { request ->
            when (request.url.encodedPath) {
                "/api/v1/server" -> respond(serverInfo)
                "/api/v1/auth/login" -> respond(iris)
                "/api/v1/changes" -> {
                    queries += request.url.encodedQuery
                    respond(json.encodeToString(when (request.url.parameters["since"]) {
                        "0" -> page(
                            since = 0, upto = 2, latest = 5,
                            libraries = listOf(library(1), library(2, LibraryKind.SHOWS)),
                            items = listOf(movie(1, seq = 1), seriesItem(377, seq = 2)),
                            list = listOf(ChangedListing(itemId = 1, listedAt = 7, seq = 2)),
                            prefs = listOf(ChangedPrefs(seriesId = 377, subMode = SubMode.ON, seq = 2)),
                        )
                        "2" -> page(
                            since = 2, upto = 5,
                            items = listOf(
                                episode(8, seriesId = 377, season = 1, episode = 1, seq = 4),
                                movie(3, seq = 3),
                                seriesItem(500, libraryId = 1, seq = 5),
                            ),
                            state = listOf(ChangedState(itemId = 3, played = true, seq = 5)),
                            prefs = listOf(
                                ChangedPrefs(seriesId = 500, subLang = "eng", subMode = SubMode.AUTO, seq = 4)
                            ),
                        )
                        "5" -> page(
                            since = 5, upto = 9, latest = 9,
                            items = listOf(movie(4, seq = 6)),
                            state = listOf(ChangedState(itemId = 4, played = true, seq = 8)),
                            list = listOf(ChangedListing(itemId = 1, listedAt = null, seq = 6)),
                            prefs = listOf(ChangedPrefs(seriesId = 500, subMode = null, seq = 7)),
                            deleted = listOf(3),
                            libraryIds = listOf(1),
                        )
                        else -> page(
                            since = 9, upto = 12, latest = 12,
                            items = listOf(movie(3, seq = 12)),
                            state = listOf(ChangedState(itemId = 3, played = true, seq = 12)),
                            libraryIds = listOf(1),
                        )
                    }))
                }
                else -> error("unexpected request")
            }
        }.use { client ->
            val (accounts, sync) = installation(client, storage, directory)
            accounts.connect(ADDRESS)
            accounts.login("Iris", "example")
            sync.sync(1)
            val held = snapshotOf(directory, 1)
            assertEquals(listOf(1L, 3L, 8L, 377L, 500L), held.items.map { it.card.id }.sorted())
            assertEquals(listOf(1L), held.list.map { it.itemId })
            assertEquals(listOf(377L, 500L), held.prefs.map { it.seriesId }.sorted())

            // Changes, a deletion, a taken-off list row, a reset choice and a library gone.
            sync.sync(1)
            val after = snapshotOf(directory, 1)
            assertEquals(listOf(1L, 4L, 500L), after.items.map { it.card.id }.sorted())
            assertEquals(listOf(1L), after.libraries.map { it.id })
            assertTrue(after.list.isEmpty())
            assertTrue(after.prefs.isEmpty())
            // Movie 3 is among the deleted; only its comeback brings its state row back.
            assertEquals(listOf(4L), after.state.map { it.itemId })
            assertEquals(9, sync.state(1)?.seq)

            // What was deleted comes back, with the person's rows re-sent.
            sync.sync(1)
            val back = snapshotOf(directory, 1)
            assertEquals(listOf(1L, 3L, 4L, 500L), back.items.map { it.card.id }.sorted())
            assertTrue(back.state.single { it.itemId == 3L }.played)
            assertEquals("since=9&limit=500&epoch=epoch-one", queries.last())
        }
    }

    @Test
    fun rowsArrivingBeforeTheirItemsJoinThem() = runTest {
        val directory = tempDir()
        val storage = Memory()
        fake { request ->
            when (request.url.encodedPath) {
                "/api/v1/server" -> respond(serverInfo)
                "/api/v1/auth/login" -> respond(iris)
                "/api/v1/changes" -> respond(json.encodeToString(when (request.url.parameters["since"]) {
                    "0" -> page(
                        since = 0, upto = 2, latest = 4,
                        state = listOf(ChangedState(itemId = 100, positionMs = 512, seq = 1)),
                        list = listOf(ChangedListing(itemId = 100, listedAt = 66, seq = 2)),
                        prefs = listOf(
                            ChangedPrefs(seriesId = 101, subLang = "eng", subMode = SubMode.AUTO, seq = 2)
                        ),
                    )
                    else -> page(
                        since = 2, upto = 4,
                        items = listOf(
                            movie(100, seq = 3),
                            seriesItem(101, seq = 3),
                            episode(102, seriesId = 101, season = 1, episode = 1, seq = 4),
                        ),
                    )
                }))
                else -> error("unexpected request")
            }
        }.use { client ->
            val (accounts, sync) = installation(client, storage, directory)
            accounts.connect(ADDRESS)
            accounts.login("Iris", "example")
            sync.sync(1)
            val joined = snapshotOf(directory, 1)
            assertEquals(3, joined.items.size)
            assertEquals(512, joined.state.single { it.itemId == 100L }.positionMs)
            assertEquals(66, joined.list.single { it.itemId == 100L }.listedAt)
            assertEquals(SubMode.AUTO, joined.prefs.single { it.seriesId == 101L }.subMode)
        }
    }

    @Test
    fun aResetStartsTheCopyOverAndOneAtZeroIsRefused() = runTest {
        val directory = tempDir()
        val storage = Memory()
        val queries = mutableListOf<String>()
        val progress = mutableListOf<SyncProgress>()
        fake { request ->
            when (request.url.encodedPath) {
                "/api/v1/server" -> respond(serverInfo)
                "/api/v1/auth/login" -> respond(loginReply(request))
                "/api/v1/changes" -> {
                    queries += request.url.encodedQuery
                    if (request.headers["Authorization"] == "Bearer sage-token") {
                        // `since=0` is never reset: this copy must refuse, not loop.
                        respond(json.encodeToString(
                            page(since = 0, upto = 0, latest = 3, reset = true, epoch = "epoch-two")
                        ))
                    } else {
                        respond(json.encodeToString(when (queries.size) {
                            1 -> page(since = 0, upto = 2, latest = 4, items = listOf(movie(1, seq = 1)))
                            2 -> page(since = 2, upto = 4, items = listOf(movie(2, seq = 3)))
                            3 -> page(since = 4, upto = 4, latest = 9, reset = true, epoch = "epoch-two")
                            4 -> page(
                                since = 0, upto = 2, latest = 9, epoch = "epoch-two", items = listOf(movie(9, seq = 2))
                            )
                            else -> page(
                                since = 2, upto = 9, latest = 9, epoch = "epoch-two", items = listOf(movie(10, seq = 9))
                            )
                        }))
                    }
                }
                else -> error("unexpected request")
            }
        }.use { client ->
            val (accounts, sync) = installation(client, storage, directory)
            accounts.connect(ADDRESS)
            accounts.login("Iris", "example")
            sync.sync(1)
            // `reset` is the one thing that says the copy cannot carry on (5).
            val result = sync.sync(1) { progress += it }
            assertEquals(1, result.resets)
            assertEquals("epoch-two", result.state.epoch)
            assertEquals(listOf(9L, 10L), snapshotOf(directory, 1).items.map { it.card.id }.sorted())
            assertTrue(progress.contains(SyncProgress(0, null, true)))
            // The restart began at `since` 0 with no epoch, then carried the new epoch.
            assertEquals(
                listOf(
                    "since=0&limit=500",
                    "since=2&limit=500&epoch=epoch-one",
                    "since=4&limit=500&epoch=epoch-one",
                    "since=0&limit=500",
                    "since=2&limit=500&epoch=epoch-two",
                ),
                queries,
            )

            // A reset at `since` 0 answers a copy that cannot be started again.
            accounts.login("Sage", "example")
            assertFailsWith<ApiError.InvalidResponse> { sync.sync(2) }
            assertEquals(6, queries.size)
        }
    }

    @Test
    fun aCleanRestartKeepsTheCopyUnderItsNewEpoch() = runTest {
        val directory = tempDir()
        val storage = Memory()
        val queries = mutableListOf<String>()
        fake { request ->
            when (request.url.encodedPath) {
                "/api/v1/server" -> respond(serverInfo)
                "/api/v1/auth/login" -> respond(iris)
                "/api/v1/changes" -> {
                    queries += request.url.encodedQuery
                    respond(json.encodeToString(when (request.url.parameters["since"]) {
                        "0" -> page(since = 0, upto = 2, latest = 4, items = listOf(movie(1, seq = 1)))
                        "2" -> page(since = 2, upto = 4, items = listOf(movie(2, seq = 3)))
                        "4" -> page(since = 4, upto = 5, latest = 5, epoch = "epoch-two", items = listOf(movie(3, seq = 5)))
                        else -> page(since = 5, upto = 5, latest = 5, epoch = "epoch-two")
                    }))
                }
                else -> error("unexpected request")
            }
        }.use { client ->
            val (accounts, sync) = installation(client, storage, directory)
            accounts.connect(ADDRESS)
            accounts.login("Iris", "example")
            sync.sync(1)
            // Another epoch on a page that is not a reset is a clean restart: apply and keep (5).
            val result = sync.sync(1)
            assertEquals(0, result.resets)
            assertEquals("epoch-two", result.state.epoch)
            assertEquals(5, result.state.seq)
            assertEquals(listOf(1L, 2L, 3L), snapshotOf(directory, 1).items.map { it.card.id }.sorted())
            // The next sync offers the epoch the copy is of now.
            sync.sync(1)
            assertEquals("since=5&limit=500&epoch=epoch-two", queries.last())
        }
    }

    @Test
    fun anotherInstanceAtConnectLeavesNoCopy() = runTest {
        val directory = tempDir()
        val storage = Memory()
        var info = serverInfo
        fake { request ->
            when (request.url.encodedPath) {
                "/api/v1/server" -> respond(info)
                "/api/v1/auth/login" -> respond(iris)
                "/api/v1/changes" -> respond(json.encodeToString(
                    page(since = 0, upto = 1, latest = 1, items = listOf(movie(1)))
                ))
                else -> error("unexpected request")
            }
        }.use { client ->
            val (accounts, sync) = installation(client, storage, directory)
            accounts.connect(ADDRESS)
            accounts.login("Iris", "example")
            sync.sync(1)
            assertTrue(sync.state(1, "alpha") != null)
            // The server was put back as another instance: the copy cannot carry on (5).
            info = serverInfo.replace("alpha", "beta")
            accounts.connect(ADDRESS)
            assertNull(accounts.read()?.people?.singleOrNull())
            assertFalse(File(directory, "user_1.db").exists())
            assertNull(sync.state(1, "beta"))
        }
    }

    @Test
    fun anotherInstanceMidSyncStopsAndRequiresVerifiedReauthBeforeStartingFromZero() = runTest {
        val directory = tempDir()
        val storage = Memory()
        var currentServerInfo = serverInfo
        var loginReply = iris
        val queries = mutableListOf<String>()
        val authByCall = mutableListOf<String?>()
        val serverAuth = mutableListOf<String?>()
        fake { request ->
            when (request.url.encodedPath) {
                "/api/v1/server" -> {
                    serverAuth += request.headers["Authorization"]
                    respond(currentServerInfo)
                }
                "/api/v1/auth/login" -> respond(loginReply)
                "/api/v1/changes" -> {
                    queries += request.url.encodedQuery
                    val auth = request.headers["Authorization"]
                    authByCall += auth
                    respond(json.encodeToString(when {
                        auth == "Bearer beta-fresh-token" -> page(
                            since = 0, upto = 6, latest = 6,
                            instanceId = "beta", epoch = "epoch-two",
                            items = listOf(movie(2), movie(3)),
                        )
                        queries.size == 1 -> page(since = 0, upto = 2, latest = 6, items = listOf(movie(1)))
                        else -> page(
                            since = 2, upto = 4, latest = 6,
                            instanceId = "beta", epoch = "epoch-two", items = listOf(movie(2, seq = 3)),
                        )
                    }))
                }
                else -> error("unexpected request")
            }
        }.use { client ->
            val (accounts, sync) = installation(client, storage, directory)
            accounts.connect(ADDRESS)
            accounts.login("Iris", "example")
            assertFailsWith<ApiError.InstanceChanged> { sync.sync(1) }
            // Must stop immediately after the mismatching page and never reuse alpha's token.
            assertEquals(2, queries.size)
            assertNull(accounts.connectedServer())
            assertNull(sync.state(1, "alpha"))
            assertNull(sync.state(1, "beta"))

            // Recheck /server without credentials, wipe alpha accounts & copies, and re-authenticate on beta.
            currentServerInfo = serverInfo.replace("alpha", "beta")
            val verified = accounts.connect(ADDRESS)
            assertEquals("beta", verified.info.instanceId)
            assertTrue(serverAuth.all { it == null })
            assertEquals("beta", accounts.read()?.instanceId)
            assertTrue(accounts.read()?.people.orEmpty().isEmpty())
            assertFalse(File(directory, "user_1.db").exists())

            loginReply = iris.replace("rn_secret_token_do_not_store", "beta-fresh-token")
            accounts.login("Iris", "example")
            val result = sync.sync(1)
            assertEquals(0, result.resets)
            assertEquals(1, result.pages)
            assertEquals("beta", result.state.instanceId)
            assertEquals("epoch-two", result.state.epoch)
            assertEquals(listOf(2L, 3L), snapshotOf(directory, 1).items.map { it.card.id }.sorted())
            assertEquals("since=0&limit=500", queries.last())
            assertEquals("Bearer beta-fresh-token", authByCall.last())
        }
    }

    @Test
    fun twoPeopleKeepSeparateCopiesAndLeavingTakesOnlyOnes() = runTest {
        val directory = tempDir()
        val storage = Memory()
        var rejectChanges = false
        fake { request ->
            when (request.url.encodedPath) {
                "/api/v1/server" -> respond(serverInfo)
                "/api/v1/auth/login" -> respond(loginReply(request))
                "/api/v1/auth/logout" -> respond("", HttpStatusCode.NoContent)
                "/api/v1/changes" -> when {
                    request.headers["Authorization"] == "Bearer sage-token" -> respond(json.encodeToString(
                        when (request.url.parameters["since"]) {
                            "0" -> page(since = 0, upto = 1, latest = 1, items = listOf(movie(2, seq = 1)))
                            else -> page(since = 1, upto = 1, latest = 1)
                        }
                    ))
                    rejectChanges -> respond("{}", HttpStatusCode.Unauthorized)
                    else -> respond(json.encodeToString(
                        page(since = 0, upto = 1, latest = 1, items = listOf(movie(1, seq = 1)))
                    ))
                }
                else -> error("unexpected request")
            }
        }.use { client ->
            val (accounts, sync) = installation(client, storage, directory)
            accounts.connect(ADDRESS)
            accounts.login("Iris", "example")
            accounts.login("Sage", "example")
            sync.sync(1)
            sync.sync(2)
            assertTrue(File(directory, "user_1.db").exists())
            assertTrue(File(directory, "user_2.db").exists())
            assertEquals(1, sync.state(1, "alpha")?.itemCount)
            assertEquals(1, sync.state(2, "alpha")?.itemCount)

            // Signing out one person takes their copy, and only theirs (5).
            assertEquals(SignOut.REVOKED, accounts.logout(1))
            assertFalse(File(directory, "user_1.db").exists())
            assertTrue(File(directory, "user_2.db").exists())
            assertEquals(listOf(2L), accounts.read()?.people?.map { it.user.id })

            // A revoked token during a sync takes the token and the copy with it.
            accounts.login("Iris", "example")
            rejectChanges = true
            assertFailsWith<ApiError.SignedOut> { sync.sync(1) }
            assertFalse(File(directory, "user_1.db").exists())
            assertTrue(File(directory, "user_2.db").exists())
            assertEquals(listOf(2L), accounts.read()?.people?.map { it.user.id })

            // Leaving the server takes every copy.
            accounts.disconnect()
            assertFalse(File(directory, "user_1.db").exists())
            assertFalse(File(directory, "user_2.db").exists())
        }
    }

    @Test
    fun unknownValuesAndFieldsNeverStopASync() = runTest {
        val directory = tempDir()
        val storage = Memory()
        fake { request ->
            when (request.url.encodedPath) {
                "/api/v1/server" -> respond(serverInfo)
                "/api/v1/auth/login" -> respond(iris)
                "/api/v1/changes" -> respond(
                    """{"instance_id":"alpha","epoch":"epoch-one","since":0,"upto":1,"latest":1,"reset":false,
                        "tomorrow":true,"total":{"items":1,"soon":true},
                        "items":[{"id":1,"type":"reel","library_id":1,"title":"Reel","sort_title":"reel",
                            "available":true,"added_at":1,"seq":1,"hue":9,"play":{"file_id":5,"codec":"zzz","profile":"Odd",
                            "bit_depth":99,"hdr":"weird","versions":2},
                            "images":{"front":{"key":"k","w":[10],"ar":1.5,"color":"#fff","round":true}}}],
                        "state":[{"item_id":1,"position_ms":0,"played":false,"play_count":0,"seq":1,"note":"x"}],
                        "prefs":[{"series_id":1,"sub_mode":"chatter","seq":1}],
                        "list":[],"deleted":[],
                        "libraries":[{"id":1,"name":"Cupboard","kind":"strange","new_on_home":true,
                            "roots":[{"id":1,"available":true}],"seq":1,"extra":1}],
                        "library_ids":[1],"later":[]}"""
                )
                else -> error("unexpected request")
            }
        }.use { client ->
            val (accounts, sync) = installation(client, storage, directory)
            accounts.connect(ADDRESS)
            accounts.login("Iris", "example")
            val result = sync.sync(1)
            assertTrue(result.state.completed)
            val snap = snapshotOf(directory, 1)
            // An unknown value is taken as OTHER, and unknown fields are ignored (D61).
            assertEquals(ItemType.OTHER, snap.items.single().card.type)
            assertEquals(LibraryKind.OTHER, snap.libraries.single().kind)
            assertEquals(SubMode.OTHER, snap.prefs.single().subMode)
        }
    }

    @Test
    fun aCancellationKeepsThePagesAlreadyCommitted() = runTest {
        val directory = tempDir()
        val storage = Memory()
        val queries = mutableListOf<String>()
        val pageTwoStarted = CompletableDeferred<Unit>()
        val hold = CompletableDeferred<Unit>()
        fake { request ->
            when (request.url.encodedPath) {
                "/api/v1/server" -> respond(serverInfo)
                "/api/v1/auth/login" -> respond(iris)
                "/api/v1/changes" -> {
                    queries += request.url.encodedQuery
                    respond(json.encodeToString(when (request.url.parameters["since"]) {
                        "0" -> page(since = 0, upto = 1, latest = 3, items = listOf(movie(1)))
                        "1" -> {
                            pageTwoStarted.complete(Unit)
                            hold.await()
                            page(since = 1, upto = 2, latest = 3, items = listOf(movie(2)))
                        }
                        else -> page(since = 2, upto = 3, latest = 3, items = listOf(movie(3)))
                    }))
                }
                else -> error("unexpected request")
            }
        }.use { client ->
            val (accounts, sync) = installation(client, storage, directory)
            accounts.connect(ADDRESS)
            accounts.login("Iris", "example")
            val job = launch { sync.sync(1, limit = 1) }
            pageTwoStarted.await()
            job.cancel()
            job.join()
            assertTrue(job.isCancelled)
            hold.complete(Unit)
            // Page 1 stays committed; the copy is mid-sync, at the page it built on.
            val held = assertNotNull(sync.state(1))
            assertEquals(1, held.seq)
            assertEquals("epoch-one", held.epoch)
            assertFalse(held.completed)
            assertEquals(1, held.itemCount)
            assertEquals(SyncPhase.Idle, sync.phase(1).value)

            // Resuming asks from the committed page and finishes without refetching it.
            val result = sync.sync(1, limit = 1)
            assertEquals(3, result.state.seq)
            assertTrue(result.state.completed)
            assertEquals(3, result.state.itemCount)
            assertEquals(
                listOf(
                    "since=0&limit=1",
                    "since=1&limit=1&epoch=epoch-one",
                    "since=1&limit=1&epoch=epoch-one",
                    "since=2&limit=1&epoch=epoch-one",
                ),
                queries,
            )
        }
    }

    @Test
    fun twoSyncsForOnePersonNeverOverlap() = runTest {
        val directory = tempDir()
        val storage = Memory()
        val inFlight = AtomicInteger(0)
        val maxInFlight = AtomicInteger(0)
        fake { request ->
            when (request.url.encodedPath) {
                "/api/v1/server" -> respond(serverInfo)
                "/api/v1/auth/login" -> respond(iris)
                "/api/v1/changes" -> {
                    val now = inFlight.incrementAndGet()
                    maxInFlight.getAndAccumulate(now) { held, current -> maxOf(held, current) }
                    delay(10)
                    try {
                        respond(json.encodeToString(when (request.url.parameters["since"]) {
                            "0" -> page(since = 0, upto = 1, latest = 1, items = listOf(movie(1)))
                            else -> page(since = 1, upto = 1, latest = 1)
                        }))
                    } finally {
                        inFlight.decrementAndGet()
                    }
                }
                else -> error("unexpected request")
            }
        }.use { client ->
            val (accounts, sync) = installation(client, storage, directory)
            accounts.connect(ADDRESS)
            accounts.login("Iris", "example")
            val first = async { sync.sync(1) }
            val second = async { sync.sync(1) }
            val one = first.await()
            val two = second.await()
            assertTrue(one.state.completed)
            assertTrue(two.state.completed)
            assertEquals(1, maxInFlight.get())
        }
    }

    @Test
    fun aPageThatFailsKeepsTheCopyAtItsLastGoodPage() = runTest {
        val directory = tempDir()
        val storage = Memory()
        val queries = mutableListOf<String>()
        var breakPageTwo = true
        fake { request ->
            when (request.url.encodedPath) {
                "/api/v1/server" -> respond(serverInfo)
                "/api/v1/auth/login" -> respond(iris)
                "/api/v1/changes" -> {
                    queries += request.url.encodedQuery
                    respond(json.encodeToString(when (request.url.parameters["since"]) {
                        "0" -> page(since = 0, upto = 1, latest = 3, items = listOf(movie(1)))
                        "1" -> page(
                            since = 1, upto = 2, latest = 3,
                            items = listOf(
                                if (breakPageTwo) {
                                    movie(2, genres = listOf("Drama", "Drama"))
                                } else {
                                    movie(2, genres = listOf("Drama"))
                                }
                            ),
                        )
                        else -> page(since = 2, upto = 3, latest = 3, items = listOf(movie(3)))
                    }))
                }
                else -> error("unexpected request")
            }
        }.use { client ->
            val (accounts, sync) = installation(client, storage, directory)
            accounts.connect(ADDRESS)
            accounts.login("Iris", "example")
            // The page's transaction fails: nothing of it is kept, not even its position (5).
            assertFailsWith<RuntimeException> { sync.sync(1) }
            val held = assertNotNull(sync.state(1))
            assertEquals(1, held.seq)
            assertEquals("epoch-one", held.epoch)
            assertFalse(held.completed)
            assertEquals(1, held.itemCount)
            assertEquals(SyncPhase.Idle, sync.phase(1).value)

            // The next sync asks for the page again and finishes.
            breakPageTwo = false
            val result = sync.sync(1)
            assertEquals(3, result.state.seq)
            assertTrue(result.state.completed)
            assertEquals(3, result.state.itemCount)
            assertEquals(
                listOf(
                    "since=0&limit=500",
                    "since=1&limit=500&epoch=epoch-one",
                    // The retry asks for the page that failed again, from the same position.
                    "since=1&limit=500&epoch=epoch-one",
                    "since=2&limit=500&epoch=epoch-one",
                ),
                queries,
            )
        }
    }

    @Test
    fun noTokenEverReachesTheCopyFiles() = runTest {
        val directory = tempDir()
        val storage = Memory()
        fake { request ->
            when (request.url.encodedPath) {
                "/api/v1/server" -> respond(serverInfo)
                "/api/v1/auth/login" -> respond(iris)
                "/api/v1/changes" -> respond(json.encodeToString(
                    page(since = 0, upto = 1, latest = 1, items = listOf(movie(1)))
                ))
                else -> error("unexpected request")
            }
        }.use { client ->
            val (accounts, sync) = installation(client, storage, directory)
            accounts.connect(ADDRESS)
            accounts.login("Iris", "example")
            sync.sync(1)
            assertTrue(sync.state(1, "alpha") != null)
            // The token travels in headers and in sign-ins' own storage, never in a copy (5).
            val wal = File(directory, "user_1.db-wal")
            val bytes = File(directory, "user_1.db").readBytes() +
                (if (wal.exists()) wal.readBytes() else byteArrayOf())
            assertFalse(bytes.decodeToString().contains("rn_secret_token_do_not_store"))
        }
    }

    @Test
    fun malformedPageDoesNotWipePopulatedCopyOrAdvanceCursor() = runTest {
        val directory = tempDir()
        val storage = Memory()
        val queries = mutableListOf<String>()
        var mode = "seed"
        fake { request ->
            when (request.url.encodedPath) {
                "/api/v1/server" -> respond(serverInfo)
                "/api/v1/auth/login" -> respond(iris)
                "/api/v1/changes" -> {
                    queries += request.url.encodedQuery
                    when (mode) {
                        "seed" -> respond(
                            """{"instance_id":"alpha","epoch":"epoch-one","since":0,"upto":4,"latest":4,"reset":false,
                                "total":{"items":2},
                                "items":[
                                    {"id":1,"type":"movie","library_id":1,"root_id":1,"title":"Film 1","sort_title":"film 1","available":true,"added_at":1,"seq":1},
                                    {"id":2,"type":"series","library_id":2,"root_id":2,"title":"Show 2","sort_title":"show 2","available":true,"added_at":2,"seq":2}
                                ],
                                "state":[{"item_id":1,"position_ms":500,"played":false,"play_count":0,"last_played_at":10,"file_id":null,"seq":3}],
                                "prefs":[{"series_id":2,"audio_lang":"jpn","audio_title":null,"audio_channels":null,"sub_lang":"eng","sub_title":null,"sub_forced":null,"sub_mode":"on","seq":3}],
                                "list":[{"item_id":1,"listed_at":99,"seq":4}],
                                "deleted":[],
                                "libraries":[
                                    {"id":1,"name":"Films","kind":"movies","new_on_home":true,"roots":[{"id":1,"available":true}],"seq":1},
                                    {"id":2,"name":"Shows","kind":"shows","new_on_home":true,"roots":[{"id":2,"available":true}],"seq":2}
                                ],
                                "library_ids":[1,2]}"""
                        )
                        "missing_library_ids" -> respond(
                            """{"instance_id":"alpha","epoch":"epoch-one","since":4,"upto":6,"latest":6,"reset":false,
                                "items":[],"state":[],"prefs":[],"list":[],"deleted":[],"libraries":[]}"""
                        )
                        "missing_listed_at" -> respond(
                            """{"instance_id":"alpha","epoch":"epoch-one","since":4,"upto":6,"latest":6,"reset":false,
                                "items":[],"state":[],"prefs":[],"list":[{"item_id":1,"seq":6}],
                                "deleted":[],"libraries":[],"library_ids":[1,2]}"""
                        )
                        "missing_sub_mode" -> respond(
                            """{"instance_id":"alpha","epoch":"epoch-one","since":4,"upto":6,"latest":6,"reset":false,
                                "items":[],"state":[],"prefs":[{"series_id":2,"seq":6}],"list":[],
                                "deleted":[],"libraries":[],"library_ids":[1,2]}"""
                        )
                        else -> respond(
                            """{"instance_id":"alpha","epoch":"epoch-one","since":4,"upto":6,"latest":6,"reset":false,
                                "items":[{"id":3,"type":"movie","library_id":1,"root_id":1,"title":"Film 3","sort_title":"film 3","available":true,"added_at":6,"seq":6}],
                                "state":[],"prefs":[],"list":[],"deleted":[],"libraries":[],"library_ids":[1,2]}"""
                        )
                    }
                }
                else -> error("unexpected request")
            }
        }.use { client ->
            val (accounts, sync) = installation(client, storage, directory)
            accounts.connect(ADDRESS)
            accounts.login("Iris", "example")
            sync.sync(1)
            val before = snapshotOf(directory, 1)

            for (bad in listOf("missing_library_ids", "missing_listed_at", "missing_sub_mode")) {
                mode = bad
                assertFailsWith<ApiError.InvalidResponse>("$bad must be rejected") { sync.sync(1) }
                assertEquals(before, snapshotOf(directory, 1), "$bad must not modify any row or metadata")
            }

            // Next valid sync resumes from previous valid checkpoint seq=4.
            mode = "valid"
            val result = sync.sync(1)
            assertEquals(6L, result.state.seq)
            assertEquals(3, result.state.itemCount)
            assertEquals("since=4&limit=500&epoch=epoch-one", queries.last())
        }
    }

    @Test
    fun interruptedIncrementalSyncRemainsUsableOfflineAndResumesFromCursor() = runTest {
        val directory = tempDir()
        val storage = Memory()
        val queries = mutableListOf<String>()
        val pageTwoStarted = CompletableDeferred<Unit>()
        val hold = CompletableDeferred<Unit>()
        fake { request ->
            when (request.url.encodedPath) {
                "/api/v1/server" -> respond(serverInfo)
                "/api/v1/auth/login" -> respond(iris)
                "/api/v1/changes" -> {
                    queries += request.url.encodedQuery
                    respond(json.encodeToString(when (request.url.parameters["since"]) {
                        "0" -> page(
                            since = 0, upto = 2, latest = 2,
                            libraries = listOf(library(1)), libraryIds = listOf(1),
                            items = listOf(movie(1, seq = 1), movie(2, seq = 2)),
                        )
                        "2" -> page(
                            since = 2, upto = 4, latest = 6,
                            libraryIds = listOf(1),
                            items = listOf(movie(3, seq = 4)),
                        )
                        "4" -> {
                            pageTwoStarted.complete(Unit)
                            hold.await()
                            page(
                                since = 4, upto = 6, latest = 6,
                                libraryIds = listOf(1),
                                items = listOf(movie(4, seq = 6)),
                            )
                        }
                        else -> page(since = 6, upto = 6, latest = 6, libraryIds = listOf(1))
                    }))
                }
                else -> error("unexpected request")
            }
        }.use { client ->
            val (accounts, sync) = installation(client, storage, directory)
            accounts.connect(ADDRESS)
            accounts.login("Iris", "example")
            assertTrue(sync.sync(1, limit = 1).state.completed)

            val job = launch { sync.sync(1, limit = 1) }
            pageTwoStarted.await()
            job.cancel()
            job.join()
            hold.complete(Unit)

            // Copy remains completed/usable after intermediate incremental commit!
            val afterCancel = assertNotNull(sync.state(1, "alpha"))
            assertTrue(afterCancel.completed, "completed copy must stay usable after interrupted incremental sync")
            assertEquals(4L, afterCancel.seq)
            assertEquals(3, afterCancel.itemCount)

            // Resuming picks up from committed cursor seq=4.
            val resumed = sync.sync(1, limit = 1)
            assertTrue(resumed.state.completed)
            assertEquals(6L, resumed.state.seq)
            assertEquals(4, resumed.state.itemCount)
            assertEquals("since=4&limit=1&epoch=epoch-one", queries.last())
        }
    }

    @Test
    fun firstPageInstanceMismatchStopsImmediatelyWithoutApplyingOrReusingCredentials() = runTest {
        val directory = tempDir()
        val storage = Memory()
        val changesCalls = mutableListOf<String>()
        fake { request ->
            when (request.url.encodedPath) {
                "/api/v1/server" -> respond(serverInfo)
                "/api/v1/auth/login" -> respond(iris)
                "/api/v1/changes" -> {
                    changesCalls += request.url.encodedQuery
                    respond(
                        json.encodeToString(
                            page(
                                since = 0, upto = 2, latest = 2,
                                instanceId = "beta", epoch = "epoch-two",
                                items = listOf(movie(1)),
                                libraries = listOf(library(1)),
                            )
                        )
                    )
                }
                else -> error("unexpected request: ${request.url.encodedPath}")
            }
        }.use { client ->
            val (accounts, sync) = installation(client, storage, directory)
            accounts.connect(ADDRESS)
            accounts.login("Iris", "example")
            assertFailsWith<ApiError.InstanceChanged>("mismatched first-page instance must be rejected") {
                sync.sync(1)
            }
            assertEquals(1, changesCalls.size, "must not retry /changes with stale credentials")
            assertNull(sync.state(1, "beta"), "mismatched instance must never be stored")
            assertNull(sync.state(1, "alpha"), "affected copy must be invalidated")
            assertNull(accounts.connectedServer(), "stale connection must be invalidated")
            assertFailsWith<IllegalStateException>("stale connection must be invalidated") {
                accounts.libraries(1)
            }
        }
    }

    @Test
    fun laterPageInstanceMismatchInvalidatesCopyAndRequiresUnauthenticatedServerRecheck() = runTest {
        val directory = tempDir()
        val storage = Memory()
        var currentServerInfo = serverInfo
        val changesAuthHeaders = mutableListOf<String?>()
        val serverAuthHeaders = mutableListOf<String?>()
        var loginReply = iris
        fake { request ->
            when (request.url.encodedPath) {
                "/api/v1/server" -> {
                    serverAuthHeaders += request.headers["Authorization"]
                    respond(currentServerInfo)
                }
                "/api/v1/auth/login" -> respond(loginReply)
                "/api/v1/changes" -> {
                    val auth = request.headers["Authorization"]
                    changesAuthHeaders += auth
                    if (auth == "Bearer beta-token") {
                        respond(
                            json.encodeToString(
                                page(
                                    since = 0, upto = 3, latest = 3,
                                    instanceId = "beta", epoch = "epoch-beta",
                                    items = listOf(movie(9, seq = 3)),
                                    libraries = listOf(library(1)),
                                )
                            )
                        )
                    } else {
                        respond(
                            json.encodeToString(
                                when (changesAuthHeaders.size) {
                                    1 -> page(
                                        since = 0, upto = 2, latest = 6,
                                        items = listOf(movie(1, seq = 2)),
                                        libraries = listOf(library(1)),
                                    )
                                    else -> page(
                                        since = 2, upto = 4, latest = 6,
                                        instanceId = "beta", epoch = "epoch-beta",
                                        items = listOf(movie(2, seq = 4)),
                                    )
                                }
                            )
                        )
                    }
                }
                else -> error("unexpected request: ${request.url.encodedPath}")
            }
        }.use { client ->
            val (accounts, sync) = installation(client, storage, directory)
            accounts.connect(ADDRESS)
            accounts.login("Iris", "example")
            assertFailsWith<ApiError.InstanceChanged>("mid-sync instance mismatch must stop sync") {
                sync.sync(1)
            }
            // Never sent a 3rd /changes with alpha's stale token!
            assertEquals(2, changesAuthHeaders.size)
            // Affected copy is invalidated; stale connection cleared.
            assertNull(sync.state(1, "alpha"))
            assertTrue(sync.libraries(1, "alpha").isEmpty())
            assertFailsWith<IllegalStateException> { accounts.libraries(1) }

            // Recheck /server without credentials -> verifies beta, wipes old accounts/copies.
            currentServerInfo = serverInfo.replace("alpha", "beta")
            val verified = accounts.connect(ADDRESS)
            assertEquals("beta", verified.info.instanceId)
            assertTrue(serverAuthHeaders.all { it == null }, "/server recheck must carry no credentials")
            assertTrue(accounts.read()!!.people.isEmpty())
            assertFalse(File(directory, "user_1.db").exists())

            // Sign in fresh under beta and start from zero.
            loginReply = iris.replace("rn_secret_token_do_not_store", "beta-token")
            accounts.login("Iris", "example")
            val fresh = sync.sync(1)
            assertEquals("beta", fresh.state.instanceId)
            assertEquals(listOf(9L), snapshotOf(directory, 1).items.map { it.card.id })
        }
    }

    @Test
    fun damagedAndFullCopyPreserveCredentialsAndOtherUsersAndSupportExplicitRebuild() = runTest {
        val directory = tempDir()
        val storage = Memory()
        var capFull = false
        var opened = 0
        var closed = 0
        val baseDriver = androidx.sqlite.driver.bundled.BundledSQLiteDriver()
        val controlledDriver = object : androidx.sqlite.SQLiteDriver {
            override fun open(fileName: String): androidx.sqlite.SQLiteConnection {
                opened++
                val delegate = baseDriver.open(fileName)
                if (capFull && fileName.endsWith("user_1.db")) {
                    delegate.prepare("PRAGMA page_count").use { stmt ->
                        if (stmt.step()) {
                            val currentPages = stmt.getLong(0)
                            delegate.prepare("PRAGMA max_page_count = ${currentPages + 1}").use { it.step() }
                        }
                    }
                }
                return object : androidx.sqlite.SQLiteConnection by delegate {
                    override fun close() {
                        closed++
                        delegate.close()
                    }
                }
            }
        }
        val store = FileCopyStore(directory, controlledDriver)
        val bigOverview = "y".repeat(4096)
        var sendBigUpdate = false
        fake { request ->
            when (request.url.encodedPath) {
                "/api/v1/server" -> respond(serverInfo)
                "/api/v1/auth/login" -> respond(loginReply(request))
                "/api/v1/changes" -> {
                    val isSage = request.headers["Authorization"] == "Bearer sage-token"
                    val since = request.url.parameters["since"]?.toLong() ?: 0L
                    if (isSage) {
                        respond(json.encodeToString(page(since = 0, upto = 1, latest = 1, items = listOf(movie(20, seq = 1)))))
                    } else if (since == 0L) {
                        respond(json.encodeToString(page(since = 0, upto = 5, latest = 5, items = listOf(movie(1, seq = 5)))))
                    } else if (sendBigUpdate) {
                        val items = (2L..40L).map { id -> movie(id, seq = 5 + id).copy(overview = bigOverview) }
                        respond(json.encodeToString(page(since = 5, upto = 45, latest = 45, items = items)))
                    } else {
                        respond(json.encodeToString(page(since = 5, upto = 5, latest = 5)))
                    }
                }
                else -> error("unexpected request")
            }
        }.use { client ->
            val accounts = SignIns.open(client, storage, "TV", store)
            val sync = LibrarySync(client, accounts, store)
            accounts.connect(ADDRESS)
            accounts.login("Iris", "example")
            accounts.login("Sage", "example")
            sync.sync(2)
            assertEquals(1, sync.state(2, "alpha")?.itemCount)

            // 1. Genuinely damaged SQLite file for Iris: classified CORRUPT, handle closed, credentials & Sage preserved.
            File(directory, "user_1.db").writeBytes("corrupted-bytes-not-sqlite".repeat(128).encodeToByteArray())
            val corruptErr = assertFailsWith<CopyStorageException> { sync.state(1, "alpha") }
            assertEquals(CopyStorageFailure.CORRUPT, corruptErr.kind)
            assertEquals(CopyStorageFailure.CORRUPT, assertFailsWith<CopyStorageException> { sync.sync(1) }.kind)
            // Sage's copy and both encrypted accounts survive completely untouched.
            assertEquals(listOf(1L, 2L), accounts.read()?.people?.map { it.user.id })
            assertEquals(1, sync.state(2, "alpha")?.itemCount)
            // Explicit rebuild removes only Iris's copy, then Iris syncs cleanly from zero.
            sync.rebuild(1)
            assertFalse(File(directory, "user_1.db").exists())
            assertTrue(File(directory, "user_2.db").exists())
            assertEquals(listOf(1L, 2L), accounts.read()?.people?.map { it.user.id })
            assertEquals(5L, sync.sync(1).state.seq)

            // 2. Controlled SQLITE_FULL during incremental refresh: evicts handle without erasing last committed checkpoint.
            sync.close(1)
            capFull = true
            sendBigUpdate = true
            val closedBefore = closed
            val fullErr = assertFailsWith<CopyStorageException> { sync.sync(1) }
            assertEquals(CopyStorageFailure.FULL, fullErr.kind)
            assertTrue(closed > closedBefore, "failed handle must be closed on SQLITE_FULL")
            // File was NOT erased; lifting cap recovers from committed checkpoint seq=5 and finishes.
            assertTrue(File(directory, "user_1.db").exists())
            capFull = false
            assertEquals(5L, sync.state(1, "alpha")?.seq)
            assertTrue(sync.state(1, "alpha")!!.completed)
            val recovered = sync.sync(1)
            assertEquals(45L, recovered.state.seq)
            assertEquals(40, recovered.state.itemCount)
            assertEquals(1, sync.state(2, "alpha")?.itemCount)
            sync.close(1)
            sync.close(2)
            assertEquals(opened, closed, "every opened SQLite handle must be closed")
        }
    }

    @Test
    fun signOutWhileRequestDelayedCannotResurrectCopy() = runTest {
        val directory = tempDir()
        val storage = Memory()
        val started = CompletableDeferred<Unit>()
        val release = CompletableDeferred<Unit>()
        fake { request ->
            when (request.url.encodedPath) {
                "/api/v1/server" -> respond(serverInfo)
                "/api/v1/auth/login" -> respond(loginReply(request))
                "/api/v1/auth/logout" -> respond("", HttpStatusCode.NoContent)
                "/api/v1/changes" -> {
                    if (request.headers["Authorization"] == "Bearer sage-token") {
                        respond(json.encodeToString(page(since = 0, upto = 1, latest = 1, items = listOf(movie(20, seq = 1)))))
                    } else {
                        started.complete(Unit)
                        release.await()
                        respond(json.encodeToString(page(since = 0, upto = 2, latest = 2, items = listOf(movie(1, seq = 1)))))
                    }
                }
                else -> error("unexpected request")
            }
        }.use { client ->
            val (accounts, sync) = installation(client, storage, directory)
            accounts.connect(ADDRESS)
            accounts.login("Iris", "example")
            accounts.login("Sage", "example")
            sync.sync(2)

            val pending = launch {
                try {
                    sync.sync(1)
                } catch (_: kotlinx.coroutines.CancellationException) {
                }
            }
            started.await()
            val logoutResult = accounts.logout(1)
            assertEquals(SignOut.REVOKED, logoutResult)
            release.complete(Unit)
            pending.join()

            assertFalse(File(directory, "user_1.db").exists(), "signed-out person's copy must not be resurrected")
            assertNull(sync.state(1, "alpha"))
            assertTrue(File(directory, "user_2.db").exists())
            assertEquals(1, sync.state(2, "alpha")?.itemCount)
        }
    }

    @Test
    fun late401AfterReplacementLoginPreservesReplacementCopy() = runTest {
        val directory = tempDir()
        val storage = Memory()
        val oldInFlight = CompletableDeferred<Unit>()
        val release401 = CompletableDeferred<Unit>()
        var loginReply = iris
        fake { request ->
            when (request.url.encodedPath) {
                "/api/v1/server" -> respond(serverInfo)
                "/api/v1/auth/login" -> respond(loginReply)
                "/api/v1/libraries" -> {
                    oldInFlight.complete(Unit)
                    release401.await()
                    respond("{}", HttpStatusCode.Unauthorized)
                }
                "/api/v1/changes" -> {
                    assertEquals("Bearer newer-token", request.headers["Authorization"])
                    respond(json.encodeToString(page(since = 0, upto = 3, latest = 3, items = listOf(movie(7, seq = 3)))))
                }
                else -> error("unexpected request")
            }
        }.use { client ->
            val (accounts, sync) = installation(client, storage, directory)
            accounts.connect(ADDRESS)
            accounts.login("Iris", "example")
            val staleCall = async { assertFailsWith<ApiError.SignedOut> { accounts.libraries(1) } }
            oldInFlight.await()

            // Replacement login + sync under newer token.
            loginReply = iris.replace("rn_secret_token_do_not_store", "newer-token")
            accounts.login("Iris", "example")
            assertEquals(3L, sync.sync(1).state.seq)

            // Release the old token's 401 -> must NOT remove replacement token or copy!
            release401.complete(Unit)
            staleCall.await()
            assertEquals(listOf(1L), accounts.read()?.people?.map { it.user.id })
            assertTrue(File(directory, "user_1.db").exists())
            assertEquals(3L, sync.state(1, "alpha")?.seq)
        }
    }

    @Test
    fun offlineSignOutAndConcurrentOtherUserAccess() = runTest {
        val directory = tempDir()
        val storage = Memory()
        val sageInFlight = CompletableDeferred<Unit>()
        val releaseSage = CompletableDeferred<Unit>()
        fake { request ->
            when (request.url.encodedPath) {
                "/api/v1/server" -> respond(serverInfo)
                "/api/v1/auth/login" -> respond(loginReply(request))
                "/api/v1/changes" -> {
                    if (request.headers["Authorization"] == "Bearer sage-token") {
                        sageInFlight.complete(Unit)
                        releaseSage.await()
                        respond(json.encodeToString(page(since = 0, upto = 2, latest = 2, items = listOf(movie(20, seq = 2)))))
                    } else {
                        respond(json.encodeToString(page(since = 0, upto = 1, latest = 1, items = listOf(movie(1, seq = 1)))))
                    }
                }
                else -> error("unexpected request")
            }
        }.use { client ->
            val (accounts, sync) = installation(client, storage, directory)
            accounts.connect(ADDRESS)
            accounts.login("Iris", "example")
            accounts.login("Sage", "example")
            sync.sync(1)

            // Start Sage's sync, then concurrently remove Iris while offline (no server connection needed for Iris).
            val sageSync = async { sync.sync(2) }
            sageInFlight.await()
            val offlineAccounts = SignIns.open(client, storage, "TV", FileCopyStore(directory))
            val offlineSync = LibrarySync(client, offlineAccounts, FileCopyStore(directory))
            assertEquals(SignOut.LOCAL_ONLY, offlineAccounts.logout(1))
            assertFalse(File(directory, "user_1.db").exists())
            assertTrue(offlineSync.reconcile())

            releaseSage.complete(Unit)
            assertEquals(2L, sageSync.await().state.seq)
            assertTrue(File(directory, "user_2.db").exists())
            assertEquals(listOf(2L), offlineAccounts.read()?.people?.map { it.user.id })
        }
    }

    @Test
    fun interruptedDeletionIsReconciledOnStartupWithoutTouchingActiveOrReplacementAccounts() = runTest {
        val directory = tempDir()
        val storage = Memory()
        fake { request ->
            when (request.url.encodedPath) {
                "/api/v1/server" -> respond(serverInfo)
                "/api/v1/auth/login" -> respond(loginReply(request))
                "/api/v1/changes" -> {
                    val isSage = request.headers["Authorization"] == "Bearer sage-token"
                    respond(json.encodeToString(page(since = 0, upto = 1, latest = 1, items = listOf(movie(if (isSage) 2 else 1, seq = 1)))))
                }
                else -> error("unexpected request")
            }
        }.use { client ->
            val (accounts, sync) = installation(client, storage, directory)
            accounts.connect(ADDRESS)
            accounts.login("Iris", "example")
            accounts.login("Sage", "example")
            sync.sync(1)
            sync.sync(2)
            sync.close(1)
            sync.close(2)

            // Simulate process dying after encrypted account 1 was removed but before user_1.db was deleted,
            // plus an orphaned side file user_99.db-wal.
            val separateAccounts = SignIns.open(client, storage, "TV", copies = null)
            separateAccounts.logout(1)
            assertTrue(File(directory, "user_1.db").exists())
            File(directory, "user_99.db-wal").writeText("leftover")

            // Next cold launch reconciles abandoned copies without touching Sage (user 2).
            val (restartedAccounts, restartedSync) = installation(client, storage, directory)
            assertTrue(restartedSync.reconcile())
            assertFalse(File(directory, "user_1.db").exists())
            assertFalse(File(directory, "user_99.db-wal").exists())
            assertTrue(File(directory, "user_2.db").exists())
            assertEquals(1, restartedSync.state(2, "alpha")?.itemCount)

            // A replacement login for Iris (user 1) is preserved across reconcile().
            restartedAccounts.connect(ADDRESS)
            restartedAccounts.login("Iris", "example")
            restartedSync.sync(1)
            assertTrue(restartedSync.reconcile())
            assertTrue(File(directory, "user_1.db").exists())
            assertEquals(1, restartedSync.state(1, "alpha")?.itemCount)
        }
    }

    @Test
    fun failedDeletionBlocksStaleCopyUntilDeletionSucceeds() = runTest {
        val directory = tempDir()
        val storage = Memory()
        val baseStore = FileCopyStore(directory)
        var blockDelete = true
        val flakyStore = object : LocalCopyStore by baseStore {
            override suspend fun remove(userId: Long): Boolean {
                if (blockDelete && userId == 1L) return false
                return baseStore.remove(userId)
            }
        }
        fake { request ->
            when (request.url.encodedPath) {
                "/api/v1/server" -> respond(serverInfo)
                "/api/v1/auth/login" -> respond(iris)
                "/api/v1/auth/logout" -> respond("", HttpStatusCode.NoContent)
                "/api/v1/changes" -> respond(json.encodeToString(page(since = 0, upto = 1, latest = 1, items = listOf(movie(1)))))
                else -> error("unexpected request")
            }
        }.use { client ->
            val accounts = SignIns.open(client, storage, "TV", flakyStore)
            val sync = LibrarySync(client, accounts, flakyStore)
            accounts.connect(ADDRESS)
            accounts.login("Iris", "example")
            sync.sync(1)
            assertTrue(File(directory, "user_1.db").exists())

            // Logout deletes credentials, but file deletion fails -> file stays on disk, marked pending.
            assertEquals(SignOut.REVOKED, accounts.logout(1))
            assertTrue(File(directory, "user_1.db").exists())
            assertFalse(sync.reconcile())
            // Stale file must NOT be served as valid state while delete is still pending!
            assertEquals(CopyStorageFailure.UNAVAILABLE, assertFailsWith<CopyStorageException> { sync.state(1, "alpha") }.kind)

            // Once filesystem allows deletion again, reconcile cleans it up cleanly.
            blockDelete = false
            assertTrue(sync.reconcile())
            assertFalse(File(directory, "user_1.db").exists())
            assertNull(sync.state(1, "alpha"))
        }
    }

    @OptIn(kotlinx.coroutines.DelicateCoroutinesApi::class, kotlinx.coroutines.ExperimentalCoroutinesApi::class)
    @Test
    fun copyCleanupAndClosingRunOffCallerThread() = kotlinx.coroutines.runBlocking {
        val directory = tempDir()
        val storage = Memory()
        val ioExecutor = kotlinx.coroutines.newSingleThreadContext("copy-io-thread")
        val fakeMain = kotlinx.coroutines.newSingleThreadContext("fake-main-thread")
        val closeThreads = mutableListOf<String>()
        val ioDispatchThreads = mutableListOf<String>()
        val baseDriver = androidx.sqlite.driver.bundled.BundledSQLiteDriver()
        val trackingDriver = object : androidx.sqlite.SQLiteDriver {
            override fun open(fileName: String): androidx.sqlite.SQLiteConnection {
                val delegate = baseDriver.open(fileName)
                return object : androidx.sqlite.SQLiteConnection by delegate {
                    override fun close() {
                        closeThreads += Thread.currentThread().name
                        delegate.close()
                    }
                }
            }
        }
        val recordingIo = object : kotlinx.coroutines.CoroutineDispatcher() {
            override fun dispatch(context: kotlin.coroutines.CoroutineContext, block: Runnable) {
                ioExecutor.dispatch(context) {
                    ioDispatchThreads += Thread.currentThread().name
                    block.run()
                }
            }
        }
        val store = FileCopyStore(directory, trackingDriver, recordingIo)
        try {
            fake { request ->
                when (request.url.encodedPath) {
                    "/api/v1/server" -> respond(serverInfo)
                    "/api/v1/auth/login" -> respond(iris)
                    "/api/v1/auth/logout" -> respond("", HttpStatusCode.NoContent)
                    "/api/v1/changes" -> respond(
                        json.encodeToString(page(since = 0, upto = 1, latest = 1, items = listOf(movie(1))))
                    )
                    else -> error("unexpected request")
                }
            }.use { client ->
                val accounts = SignIns.open(client, storage, "TV", store)
                val sync = LibrarySync(client, accounts, store)
                accounts.connect(ADDRESS)
                accounts.login("Iris", "example")
                sync.sync(1)
                ioDispatchThreads.clear()
                closeThreads.clear()

                kotlinx.coroutines.withContext(fakeMain) {
                    accounts.logout(1)
                    sync.reconcile()
                }

                assertTrue(closeThreads.isNotEmpty(), "expected SQLite close during logout")
                assertTrue(
                    closeThreads.all { it.startsWith("copy-io-thread") },
                    "SQLite close must run on IO dispatcher, ran on: $closeThreads",
                )
                assertTrue(ioDispatchThreads.isNotEmpty(), "expected IO dispatches for file cleanup and reconcile")
                assertTrue(
                    ioDispatchThreads.all { it.startsWith("copy-io-thread") },
                    "file cleanup must run on IO dispatcher, ran on: $ioDispatchThreads",
                )
            }
        } finally {
            fakeMain.close()
            ioExecutor.close()
        }
    }

    @Test
    fun failedResetInvalidatesCompletedCopyAcrossRestartWhilePreservingSignIns() = runTest {
        for (blockFileDelete in listOf(false, true)) {
            val directory = tempDir()
            val storage = Memory()
            var failWrites = false
            var blockDelete = false
            val baseDriver = androidx.sqlite.driver.bundled.BundledSQLiteDriver()
            val writeFailingDriver = object : androidx.sqlite.SQLiteDriver {
                override fun open(fileName: String): androidx.sqlite.SQLiteConnection {
                    val delegate = baseDriver.open(fileName)
                    if (!fileName.endsWith("user_1.db")) return delegate
                    return object : androidx.sqlite.SQLiteConnection by delegate {
                        override fun prepare(sql: String): androidx.sqlite.SQLiteStatement {
                            val trimmed = sql.trimStart().uppercase()
                            if (failWrites && (
                                    trimmed.startsWith("BEGIN IMMEDIATE") ||
                                        trimmed.startsWith("DELETE") ||
                                        trimmed.startsWith("INSERT") ||
                                        trimmed.startsWith("UPDATE") ||
                                        trimmed.startsWith("DROP")
                                )
                            ) {
                                throw androidx.sqlite.SQLiteException(
                                    "Error code: 8, message: attempt to write a readonly database"
                                )
                            }
                            return delegate.prepare(sql)
                        }
                    }
                }
            }
            fun newStore(): LocalCopyStore {
                val baseStore = FileCopyStore(directory, writeFailingDriver)
                return object : LocalCopyStore by baseStore {
                    override suspend fun remove(userId: Long): Boolean {
                        if (blockDelete && userId == 1L) return false
                        return baseStore.remove(userId)
                    }
                }
            }

            var withdrawn = false
            fake { request ->
                when (request.url.encodedPath) {
                    "/api/v1/server" -> respond(serverInfo)
                    "/api/v1/auth/login" -> respond(loginReply(request))
                    "/api/v1/changes" -> {
                        val isSage = request.headers["Authorization"] == "Bearer sage-token"
                        val since = request.url.parameters["since"]?.toLong() ?: 0L
                        val epoch = request.url.parameters["epoch"]
                        when {
                            isSage -> respond(
                                json.encodeToString(
                                    page(
                                        since = 0, upto = 1, latest = 1,
                                        libraries = listOf(library(1)),
                                        libraryIds = listOf(1),
                                        items = listOf(movie(20, libraryId = 1, seq = 1)),
                                    )
                                )
                            )
                            !withdrawn -> respond(
                                json.encodeToString(
                                    page(
                                        since = 0, upto = 2, latest = 2,
                                        libraries = listOf(library(1), library(2, LibraryKind.SHOWS)),
                                        libraryIds = listOf(1, 2),
                                        items = listOf(
                                            movie(1, libraryId = 1, seq = 1),
                                            seriesItem(2, libraryId = 2, seq = 2),
                                        ),
                                    )
                                )
                            )
                            since > 0L && epoch != "epoch-one.1" -> respond(
                                json.encodeToString(
                                    page(
                                        since = since, upto = since, latest = 5,
                                        epoch = "epoch-one.1", reset = true,
                                        libraryIds = listOf(1),
                                    )
                                )
                            )
                            since == 0L -> respond(
                                json.encodeToString(
                                    page(
                                        since = 0, upto = 5, latest = 5,
                                        epoch = "epoch-one.1",
                                        libraries = listOf(library(1)),
                                        libraryIds = listOf(1),
                                        items = listOf(movie(1, libraryId = 1, seq = 5)),
                                    )
                                )
                            )
                            else -> respond(
                                json.encodeToString(
                                    page(
                                        since = since, upto = 5, latest = 5,
                                        epoch = "epoch-one.1",
                                        libraryIds = listOf(1),
                                    )
                                )
                            )
                        }
                    }
                    else -> error("unexpected request: ${request.url.encodedPath}")
                }
            }.use { client ->
                val store = newStore()
                val accounts = SignIns.open(client, storage, "TV", store)
                val sync = LibrarySync(client, accounts, store)
                accounts.connect(ADDRESS)
                accounts.login("Iris", "example")
                accounts.login("Sage", "example")
                assertTrue(sync.sync(1).state.completed)
                assertTrue(sync.sync(2).state.completed)
                assertEquals(listOf(1L, 2L), sync.libraries(1, "alpha").map { it.id })

                // Withdraw library 2, fail DB writes (reads still work), trigger reset.
                withdrawn = true
                failWrites = true
                blockDelete = blockFileDelete
                assertFailsWith<CopyStorageException> { sync.sync(1) }

                // Sign-ins and Sage's copy stay intact.
                assertEquals(listOf(1L, 2L), accounts.read()?.people?.map { it.user.id })
                assertEquals(listOf(1L), sync.libraries(2, "alpha").map { it.id })

                // Old copy containing withdrawn library 2 must NOT remain readable as completed.
                val stateAfterFailedReset = try {
                    sync.state(1, "alpha")
                } catch (_: CopyStorageException) {
                    null
                }
                assertFalse(
                    stateAfterFailedReset?.completed == true,
                    "completed copy must not remain readable after failed reset (blockFileDelete=$blockFileDelete)",
                )
                val libsAfterFailedReset = try {
                    sync.libraries(1, "alpha")
                } catch (_: CopyStorageException) {
                    emptyList()
                }
                assertTrue(
                    libsAfterFailedReset.none { it.id == 2L },
                    "withdrawn library must not be readable after failed reset (blockFileDelete=$blockFileDelete)",
                )

                // Simulate process restart while writes (and optionally file deletion) still fail.
                val restartedStore = newStore()
                val restartedAccounts = SignIns.open(client, storage, "TV", restartedStore)
                val restartedSync = LibrarySync(client, restartedAccounts, restartedStore)
                restartedSync.reconcile()
                assertEquals(listOf(1L, 2L), restartedAccounts.read()?.people?.map { it.user.id })
                assertEquals(listOf(1L), restartedSync.libraries(2, "alpha").map { it.id })
                val stateAfterRestart = try {
                    restartedSync.state(1, "alpha")
                } catch (_: CopyStorageException) {
                    null
                }
                assertFalse(
                    stateAfterRestart?.completed == true,
                    "completed copy must not become readable again after restart (blockFileDelete=$blockFileDelete)",
                )
                val libsAfterRestart = try {
                    restartedSync.libraries(1, "alpha")
                } catch (_: CopyStorageException) {
                    emptyList()
                }
                assertTrue(
                    libsAfterRestart.none { it.id == 2L },
                    "withdrawn library must not reappear after restart (blockFileDelete=$blockFileDelete)",
                )

                // Restore writes and deletion -> recovery rebuilds cleanly with only library 1.
                failWrites = false
                blockDelete = false
                restartedAccounts.connect(ADDRESS)
                val recovered = restartedSync.sync(1)
                assertTrue(recovered.state.completed)
                assertEquals(listOf(1L), restartedSync.libraries(1, "alpha").map { it.id })
                assertEquals(listOf(1L), restartedSync.libraries(2, "alpha").map { it.id })
            }
            directory.deleteRecursively()
        }
    }

    @Test
    fun malformedChangePagesAndContradictoryResetsNeverCorruptCommittedCopy() = runTest {
        val directory = tempDir()
        val storage = Memory()
        var replyOverride: ((Long) -> String)? = null
        fake { request ->
            when (request.url.encodedPath) {
                "/api/v1/server" -> respond(serverInfo)
                "/api/v1/auth/login" -> respond(loginReply(request))
                "/api/v1/changes" -> {
                    val since = request.url.parameters["since"]?.toLong() ?: 0L
                    val override = replyOverride
                    if (override != null) {
                        respond(override(since))
                    } else {
                        respond(
                            """{"instance_id":"alpha","epoch":"epoch-one","since":0,"upto":10,"latest":10,"reset":false,
                                "total":{"items":2},
                                "libraries":[
                                    {"id":1,"name":"Films","kind":"movies","new_on_home":true,"roots":[{"id":10,"available":true}],"seq":1},
                                    {"id":2,"name":"Shows","kind":"shows","new_on_home":true,"roots":[{"id":20,"available":true}],"seq":2}
                                ],
                                "items":[
                                    {"id":1,"type":"movie","library_id":1,"title":"Committed","sort_title":"committed","available":true,"added_at":1,"seq":5},
                                    {"id":10,"type":"series","library_id":2,"title":"Harbor","sort_title":"harbor","available":true,"added_at":1,"seq":6}
                                ],
                                "state":[{"item_id":1,"position_ms":9000,"played":true,"play_count":2,"last_played_at":500,"file_id":7,"seq":8}],
                                "list":[{"item_id":1,"listed_at":400,"seq":9}],
                                "prefs":[{"series_id":10,"audio_lang":"jpn","sub_lang":"eng","sub_mode":"on","seq":10}],
                                "deleted":[],"library_ids":[1,2]}"""
                        )
                    }
                }
                else -> error("unexpected request: ${request.url.encodedPath}")
            }
        }.use { client ->
            val (accounts, sync) = installation(client, storage, directory)
            accounts.connect(ADDRESS)
            accounts.login("Iris", "example")
            assertEquals(10L, sync.sync(1).state.seq)
            val before = snapshotOf(directory, 1)

            val badPayloads = listOf(
                "stale state" to """{"instance_id":"alpha","epoch":"epoch-one","since":10,"upto":12,"latest":12,"reset":false,
                    "items":[],"state":[{"item_id":1,"position_ms":0,"played":false,"play_count":0,"seq":7}],
                    "prefs":[],"list":[],"deleted":[],"libraries":[],"library_ids":[1,2]}""",
                "stale list removal" to """{"instance_id":"alpha","epoch":"epoch-one","since":10,"upto":12,"latest":12,"reset":false,
                    "items":[],"state":[],"prefs":[],"list":[{"item_id":1,"listed_at":null,"seq":8}],
                    "deleted":[],"libraries":[],"library_ids":[1,2]}""",
                "stale prefs reset" to """{"instance_id":"alpha","epoch":"epoch-one","since":10,"upto":12,"latest":12,"reset":false,
                    "items":[],"state":[],"prefs":[{"series_id":10,"sub_mode":null,"seq":9}],
                    "list":[],"deleted":[],"libraries":[],"library_ids":[1,2]}""",
                "future movie" to """{"instance_id":"alpha","epoch":"epoch-one","since":10,"upto":12,"latest":15,"reset":false,
                    "items":[{"id":1,"type":"movie","library_id":1,"title":"Corrupt","sort_title":"corrupt","available":true,"added_at":1,"seq":14}],
                    "state":[],"prefs":[],"list":[],"deleted":[],"libraries":[],"library_ids":[1,2]}""",
                "contradictory reset with state" to """{"instance_id":"alpha","epoch":"epoch-two","since":10,"upto":10,"latest":12,"reset":true,
                    "items":[],"state":[{"item_id":1,"position_ms":0,"played":false,"play_count":0,"seq":11}],
                    "prefs":[],"list":[],"deleted":[],"libraries":[],"library_ids":[1,2]}""",
                "invalid reset cursor upto=0" to """{"instance_id":"alpha","epoch":"epoch-two","since":10,"upto":0,"latest":12,"reset":true,
                    "items":[],"state":[],"prefs":[],"list":[],"deleted":[],"libraries":[],"library_ids":[1,2]}""",
            )
            for ((label, payload) in badPayloads) {
                replyOverride = { payload }
                assertFailsWith<ApiError.InvalidResponse>("expected InvalidResponse for $label") {
                    sync.sync(1)
                }
                assertEquals(before, snapshotOf(directory, 1), "snapshot must be unchanged after $label")
            }

            // A genuine restored-server reset (since == upto > latest) still resets and rebuilds cleanly.
            replyOverride = { since ->
                if (since > 0L) {
                    """{"instance_id":"alpha","epoch":"epoch-restored","since":10,"upto":10,"latest":3,"reset":true,
                        "items":[],"state":[],"prefs":[],"list":[],"deleted":[],"libraries":[],"library_ids":[1]}"""
                } else {
                    """{"instance_id":"alpha","epoch":"epoch-restored","since":0,"upto":3,"latest":3,"reset":false,
                        "total":{"items":1},
                        "libraries":[{"id":1,"name":"Restored Films","kind":"movies","new_on_home":true,"roots":[],"seq":1}],
                        "items":[{"id":99,"type":"movie","library_id":1,"title":"Restored","sort_title":"restored","available":true,"added_at":1,"seq":3}],
                        "state":[],"prefs":[],"list":[],"deleted":[],"library_ids":[1]}"""
                }
            }
            val recovered = sync.sync(1)
            assertEquals(1, recovered.resets)
            assertEquals("epoch-restored", recovered.state.epoch)
            assertEquals(3L, recovered.state.seq)
            assertEquals(listOf(99L), snapshotOf(directory, 1).items.map { it.card.id })
        }
        directory.deleteRecursively()
    }

    @Test
    fun failedSignOutCleanupSurvivesReauthenticationAndProcessDeathWhilePreservingOtherUsersAndGenerations() = runTest {
        val directory = tempDir()
        val storage = Memory()
        var blockDeleteForUser1 = false
        var freshIrisFeed = false
        var holdIrisIncremental = false
        val irisIncrementalStarted = CompletableDeferred<Unit>()
        val releaseIrisIncremental = CompletableDeferred<Unit>()
        val irisQueriesAfterRestore = mutableListOf<String>()
        var recordIrisQueries = false
        var irisLoginToken = "iris-token-1"

        fun newStore(): LocalCopyStore {
            val inner = FileCopyStore(directory)
            return object : LocalCopyStore by inner {
                override suspend fun remove(userId: Long): Boolean {
                    if (userId == 1L && blockDeleteForUser1) return false
                    return inner.remove(userId)
                }

                override suspend fun removeAll(): Boolean {
                    if (blockDeleteForUser1) {
                        var allRemoved = true
                        for (id in inner.storedUserIds()) {
                            if (id == 1L) allRemoved = false else if (!inner.remove(id)) allRemoved = false
                        }
                        return allRemoved
                    }
                    return inner.removeAll()
                }
            }
        }

        fake { request ->
            val auth = request.headers["Authorization"]
            when (request.url.encodedPath) {
                "/api/v1/server" -> respond(serverInfo)
                "/api/v1/auth/login" -> {
                    val body = (request.body as TextContent).text
                    if ("\"Iris\"" in body) {
                        respond(
                            """{"token":"$irisLoginToken","scope":"full",
                                "user":{"id":1,"name":"Iris","is_admin":true,"has_password":true}}"""
                        )
                    } else {
                        respond(sage)
                    }
                }
                "/api/v1/auth/logout" -> respond("", HttpStatusCode.NoContent)
                "/api/v1/changes" -> {
                    val since = request.url.parameters["since"]?.toLong() ?: 0L
                    if (auth == "Bearer sage-token") {
                        respond(
                            json.encodeToString(
                                page(
                                    since = since,
                                    upto = if (since == 0L) 2L else since,
                                    latest = 2L,
                                    libraries = if (since == 0L) listOf(library(2, LibraryKind.SHOWS)) else emptyList(),
                                    items = if (since == 0L) listOf(movie(201, libraryId = 2, seq = 2).copy(title = "Sage Movie")) else emptyList(),
                                    libraryIds = listOf(2),
                                )
                            )
                        )
                    } else {
                        if (recordIrisQueries) irisQueriesAfterRestore += request.url.encodedQuery
                        if (holdIrisIncremental && since > 0L) {
                            irisIncrementalStarted.complete(Unit)
                            releaseIrisIncremental.await()
                        }
                        if (!freshIrisFeed) {
                            respond(
                                json.encodeToString(
                                    page(
                                        since = since,
                                        upto = if (since == 0L) 2L else 3L,
                                        latest = if (since == 0L) 2L else 3L,
                                        libraries = if (since == 0L) listOf(library(1)) else emptyList(),
                                        items = if (since == 0L) {
                                            listOf(movie(101, libraryId = 1, seq = 2).copy(title = "Stale Iris Film"))
                                        } else {
                                            listOf(movie(102, libraryId = 1, seq = 3).copy(title = "Cancelled Iris Film"))
                                        },
                                        libraryIds = listOf(1),
                                    )
                                )
                            )
                        } else {
                            respond(
                                json.encodeToString(
                                    page(
                                        since = since,
                                        upto = if (since == 0L) 2L else since,
                                        latest = 2L,
                                        libraries = if (since == 0L) listOf(library(1)) else emptyList(),
                                        items = if (since == 0L) {
                                            listOf(movie(301, libraryId = 1, seq = 2).copy(title = "Fresh Iris Film"))
                                        } else {
                                            emptyList()
                                        },
                                        libraryIds = listOf(1),
                                    )
                                )
                            )
                        }
                    }
                }
                else -> error("unexpected request: ${request.url.encodedPath}")
            }
        }.use { client ->
            // 1. Seed Iris (user 1) and Sage (user 2) with completed copies.
            val store1 = newStore()
            val accounts1 = SignIns.open(client, storage, "TV", store1)
            val sync1 = LibrarySync(client, accounts1, store1)
            accounts1.connect(ADDRESS)
            accounts1.login("Iris", "example")
            accounts1.login("Sage", "example")
            assertEquals(2L, sync1.sync(1).state.seq)
            assertEquals(2L, sync1.sync(2).state.seq)
            val sageBefore = snapshotOf(directory, 2)
            assertEquals(listOf(101L), snapshotOf(directory, 1).items.map { it.card.id })

            // 2. Start an in-flight sync for Iris, block deletion of user_1.db, and sign Iris out.
            // Cancellation must still stop the in-flight sync; failed deletion leaves user_1.db on disk.
            holdIrisIncremental = true
            blockDeleteForUser1 = true
            val inFlightSync = launch {
                try {
                    sync1.sync(1)
                } catch (_: kotlinx.coroutines.CancellationException) {
                } catch (_: CopyStorageException) {
                }
            }
            irisIncrementalStarted.await()
            assertEquals(SignOut.REVOKED, accounts1.logout(1))
            releaseIrisIncremental.complete(Unit)
            inFlightSync.join()
            holdIrisIncremental = false
            assertTrue(File(directory, "user_1.db").exists(), "test setup: failed delete leaves old user_1.db on disk")
            assertEquals(listOf(2L), accounts1.read()?.people?.map { it.user.id })

            // 3. Sign back into Iris (same account) BEFORE deletion succeeds.
            irisLoginToken = "iris-token-2"
            accounts1.login("Iris", "example")
            assertEquals(setOf(1L, 2L), accounts1.read()?.people?.map { it.user.id }?.toSet())
            // While deletion still fails, stale user_1.db must NEVER be read or synced.
            assertFailsWith<CopyStorageException> { sync1.state(1, "alpha") }
            assertFailsWith<CopyStorageException> { sync1.libraries(1, "alpha") }

            // 4. Simulate process death (drop in-memory LibrarySync state) and restart while storage STILL fails.
            val storeDead = newStore()
            val accountsDead = SignIns.open(client, storage, "TV", storeDead)
            val syncDead = LibrarySync(client, accountsDead, storeDead)
            assertFalse(syncDead.reconcile(), "reconcile must report pending delete still unresolved")
            assertFailsWith<CopyStorageException> { syncDead.state(1, "alpha") }
            assertFailsWith<CopyStorageException> { syncDead.libraries(1, "alpha") }
            assertEquals(sageBefore, snapshotOf(directory, 2), "Sage's copy must stay untouched")

            // 5. Restore storage and simulate restart again: reconcile MUST delete stale user_1.db
            // even though Iris is currently a saved account, while preserving Iris's sign-in and Sage's copy!
            blockDeleteForUser1 = false
            freshIrisFeed = true
            val storeRestored = newStore()
            val accountsRestored = SignIns.open(client, storage, "TV", storeRestored)
            val syncRestored = LibrarySync(client, accountsRestored, storeRestored)
            assertTrue(syncRestored.reconcile(), "reconcile must clear pending deletion once storage recovers")
            assertFalse(File(directory, "user_1.db").exists(), "stale user_1.db must be deleted after restart + recovery")
            assertNull(syncRestored.state(1, "alpha"), "stale copy must never be reused after reauthentication")
            assertEquals(setOf(1L, 2L), accountsRestored.read()?.people?.map { it.user.id }?.toSet())
            assertTrue(File(directory, "user_2.db").exists())
            assertEquals(sageBefore, snapshotOf(directory, 2), "Sage's copy must remain completely unchanged")

            // 6. Fresh sync for Iris starts from since=0 and loads only fresh data; a later reconcile keeps it.
            accountsRestored.connect(ADDRESS)
            recordIrisQueries = true
            val synced = syncRestored.sync(1)
            assertTrue(synced.state.completed)
            assertEquals(listOf("since=0&limit=500"), irisQueriesAfterRestore)
            assertEquals(listOf(301L), snapshotOf(directory, 1).items.map { it.card.id })
            assertTrue(syncRestored.reconcile())
            assertTrue(File(directory, "user_1.db").exists())
            assertEquals(listOf(301L), snapshotOf(directory, 1).items.map { it.card.id })

            // 7. Generation protection continues working: a stale removal for an older generation
            // must NOT delete the active replacement copy.
            val staleGen = accountsRestored.userGeneration(1)
            irisLoginToken = "iris-token-3"
            accountsRestored.login("Iris", "example")
            assertTrue(accountsRestored.userGeneration(1) > staleGen)
            syncRestored.remove(1, expectedGeneration = staleGen)
            assertTrue(File(directory, "user_1.db").exists(), "stale generation cleanup must not delete newer login's copy")
            assertEquals(listOf(301L), snapshotOf(directory, 1).items.map { it.card.id })
            assertEquals(sageBefore, snapshotOf(directory, 2))
        }
        directory.deleteRecursively()
    }

    @Test
    fun failedResetWithSignInStorageFailureSurvivesProcessDeathAndOfflineRecovery() = runTest {
        val directory = tempDir()
        var failSignInReplace = false
        val storage = object : SignInStorage {
            var bytes: ByteArray? = null
            override suspend fun read(): ByteArray? = bytes
            override suspend fun replace(bytes: ByteArray) {
                if (failSignInReplace) throw IllegalStateException("simulated sign-in storage outage")
                this.bytes = bytes
            }
        }
        var failWrites = false
        var blockDelete = false
        val baseDriver = androidx.sqlite.driver.bundled.BundledSQLiteDriver()
        val writeFailingDriver = object : androidx.sqlite.SQLiteDriver {
            override fun open(fileName: String): androidx.sqlite.SQLiteConnection {
                val delegate = baseDriver.open(fileName)
                if (!fileName.endsWith("user_1.db")) return delegate
                return object : androidx.sqlite.SQLiteConnection by delegate {
                    override fun prepare(sql: String): androidx.sqlite.SQLiteStatement {
                        val trimmed = sql.trimStart().uppercase()
                        if (failWrites && (
                                trimmed.startsWith("BEGIN IMMEDIATE") ||
                                    trimmed.startsWith("DELETE") ||
                                    trimmed.startsWith("INSERT") ||
                                    trimmed.startsWith("UPDATE") ||
                                    trimmed.startsWith("DROP")
                            )
                        ) {
                            throw androidx.sqlite.SQLiteException(
                                "Error code: 8, message: attempt to write a readonly database"
                            )
                        }
                        return delegate.prepare(sql)
                    }
                }
            }
        }
        fun newStore(): LocalCopyStore {
            val baseStore = FileCopyStore(directory, writeFailingDriver)
            return object : LocalCopyStore by baseStore {
                override suspend fun remove(userId: Long): Boolean {
                    if (blockDelete && userId == 1L) return false
                    return baseStore.remove(userId)
                }
            }
        }

        var withdrawn = false
        var serverOffline = false
        val resetReturned = AtomicInteger(0)
        fake { request ->
            if (serverOffline) error("server offline")
            when (request.url.encodedPath) {
                "/api/v1/server" -> respond(serverInfo)
                "/api/v1/auth/login" -> respond(loginReply(request))
                "/api/v1/changes" -> {
                    val isSage = request.headers["Authorization"] == "Bearer sage-token"
                    val since = request.url.parameters["since"]?.toLong() ?: 0L
                    val epoch = request.url.parameters["epoch"]
                    when {
                        isSage -> respond(
                            json.encodeToString(
                                page(
                                    since = 0, upto = 1, latest = 1,
                                    libraries = listOf(ChangedLibrary(3, "Docs", LibraryKind.VIDEOS, roots = listOf(LibraryRoot(30)), seq = 1)),
                                    libraryIds = listOf(3),
                                    items = listOf(movie(20, libraryId = 3, seq = 1, title = "Sage Film")),
                                )
                            )
                        )
                        !withdrawn -> respond(
                            json.encodeToString(
                                page(
                                    since = 0, upto = 2, latest = 2,
                                    libraries = listOf(
                                        ChangedLibrary(1, "Films", LibraryKind.MOVIES, roots = listOf(LibraryRoot(10)), seq = 1),
                                        ChangedLibrary(2, "Shows", LibraryKind.SHOWS, roots = listOf(LibraryRoot(20)), seq = 2),
                                    ),
                                    libraryIds = listOf(1, 2),
                                    items = listOf(
                                        movie(1, libraryId = 1, seq = 1),
                                        seriesItem(2, libraryId = 2, seq = 2),
                                    ),
                                )
                            )
                        )
                        since > 0L && epoch != "epoch-one.1" -> {
                            // Failures strike after the server issues the withdrawal reset.
                            if (resetReturned.incrementAndGet() == 1) {
                                failWrites = true
                                blockDelete = true
                                failSignInReplace = true
                            }
                            respond(
                                json.encodeToString(
                                    page(
                                        since = since, upto = since, latest = 5,
                                        epoch = "epoch-one.1", reset = true,
                                        libraryIds = listOf(1),
                                    )
                                )
                            )
                        }
                        since == 0L -> respond(
                            json.encodeToString(
                                page(
                                    since = 0, upto = 5, latest = 5,
                                    epoch = "epoch-one.1",
                                    libraries = listOf(
                                        ChangedLibrary(1, "Films", LibraryKind.MOVIES, roots = listOf(LibraryRoot(10)), seq = 1)
                                    ),
                                    libraryIds = listOf(1),
                                    items = listOf(movie(1, libraryId = 1, seq = 5)),
                                )
                            )
                        )
                        else -> respond(
                            json.encodeToString(
                                page(
                                    since = since, upto = 5, latest = 5,
                                    epoch = "epoch-one.1",
                                    libraryIds = listOf(1),
                                )
                            )
                        )
                    }
                }
                else -> error("unexpected request: ${request.url.encodedPath}")
            }
        }.use { client ->
            // 1. Seed Iris (Films + Shows) and Sage (Docs) with completed copies.
            val store = newStore()
            val accounts = SignIns.open(client, storage, "TV", store)
            val sync = LibrarySync(client, accounts, store)
            accounts.connect(ADDRESS)
            accounts.login("Iris", "example")
            accounts.login("Sage", "example")
            assertTrue(sync.sync(1).state.completed)
            assertTrue(sync.sync(2).state.completed)
            assertEquals(listOf("Films", "Shows"), sync.libraries(1, "alpha").map { it.name })
            val sageBefore = snapshotOf(directory, 2)

            // 2-5. Server withdraws Shows and returns reset; DB writes, copy deletion, and
            // sign-in storage replacement all fail after receiving the reset.
            withdrawn = true
            assertFailsWith<CopyStorageException> { sync.sync(1) }
            assertEquals(1, resetReturned.get())
            assertTrue(File(directory, "user_1.db").exists(), "test setup: failed delete leaves user_1.db on disk")

            // 6-7. Process terminates; storage recovers while the server is offline.
            failWrites = false
            blockDelete = false
            failSignInReplace = false
            serverOffline = true

            val restartedStore = newStore()
            val restartedAccounts = SignIns.open(client, storage, "TV", restartedStore)
            val restartedSync = LibrarySync(client, restartedAccounts, restartedStore)
            restartedSync.reconcile()

            // 8. The withdrawn copy must NOT reappear on offline restart.
            assertNull(
                restartedSync.state(1, "alpha"),
                "withdrawn copy must not be readable after process death and offline recovery",
            )
            assertTrue(
                restartedSync.libraries(1, "alpha").isEmpty(),
                "withdrawn Shows library must not reappear after process death and offline recovery",
            )

            // 9. Sign-ins and unaffected person Sage's copy remain completely intact.
            assertEquals(listOf(1L, 2L), restartedAccounts.read()?.people?.map { it.user.id })
            assertEquals(listOf("Docs"), restartedSync.libraries(2, "alpha").map { it.name })
            assertEquals(sageBefore, snapshotOf(directory, 2))

            // 10. Subsequent online recovery rebuilds Iris's copy cleanly with only Films.
            serverOffline = false
            restartedAccounts.connect(ADDRESS)
            val recovered = restartedSync.sync(1)
            assertTrue(recovered.state.completed)
            assertEquals("epoch-one.1", recovered.state.epoch)
            assertEquals(listOf("Films"), restartedSync.libraries(1, "alpha").map { it.name })
            assertEquals(listOf(1L, 2L), restartedAccounts.read()?.people?.map { it.user.id })
            assertEquals(sageBefore, snapshotOf(directory, 2))
        }
        directory.deleteRecursively()
    }

    @Test
    fun interruptedIncrementalRefreshBlocksOfflineDisplayThenResumesIncrementallyOnlineWithoutFullRebuild() = runTest {
        val directory = tempDir()
        val liveStorage = Memory()
        var crashedStorageBytes: ByteArray? = null
        val refreshStarted = CompletableDeferred<Unit>()
        val releaseRefresh = CompletableDeferred<Unit>()
        val queries = mutableListOf<String>()
        var failChanges = false
        var holdIncremental = false
        var serveDelta = false

        fake { request ->
            when (request.url.encodedPath) {
                "/api/v1/server" -> respond(serverInfo)
                "/api/v1/auth/login" -> respond(loginReply(request))
                "/api/v1/changes" -> {
                    val isSage = request.headers["Authorization"] == "Bearer sage-token"
                    val since = request.url.parameters["since"]?.toLong() ?: 0L
                    if (isSage) {
                        respond(
                            json.encodeToString(
                                page(
                                    since = 0, upto = 1, latest = 1,
                                    libraries = listOf(ChangedLibrary(3, "Docs", LibraryKind.VIDEOS, roots = listOf(LibraryRoot(30)), seq = 1)),
                                    libraryIds = listOf(3),
                                    items = listOf(movie(20, libraryId = 3, seq = 1, title = "Sage Film")),
                                )
                            )
                        )
                    } else {
                        queries += request.url.encodedQuery
                        if (holdIncremental && since > 0L) {
                            // Capture durable disk state mid-request to simulate abrupt SIGKILL.
                            crashedStorageBytes = liveStorage.bytes?.copyOf()
                            refreshStarted.complete(Unit)
                            releaseRefresh.await()
                        }
                        if (failChanges) {
                            respond("{}", HttpStatusCode.ServiceUnavailable)
                        } else if (since == 0L) {
                            respond(
                                json.encodeToString(
                                    page(
                                        since = 0, upto = 2, latest = 2,
                                        libraries = listOf(
                                            ChangedLibrary(1, "Films", LibraryKind.MOVIES, roots = listOf(LibraryRoot(10)), seq = 1),
                                            ChangedLibrary(2, "Shows", LibraryKind.SHOWS, roots = listOf(LibraryRoot(20)), seq = 2),
                                        ),
                                        libraryIds = listOf(1, 2),
                                        items = listOf(
                                            movie(1, libraryId = 1, seq = 1),
                                            seriesItem(2, libraryId = 2, seq = 2),
                                        ),
                                    )
                                )
                            )
                        } else if (serveDelta && since == 2L) {
                            respond(
                                json.encodeToString(
                                    page(
                                        since = 2, upto = 3, latest = 3,
                                        items = listOf(movie(3, libraryId = 1, seq = 3, title = "Delta Film")),
                                        libraryIds = listOf(1, 2),
                                    )
                                )
                            )
                        } else {
                            respond(
                                json.encodeToString(
                                    page(since = since, upto = since, latest = since, libraryIds = listOf(1, 2))
                                )
                            )
                        }
                    }
                }
                else -> error("unexpected request: ${request.url.encodedPath}")
            }
        }.use { client ->
            // Seed Iris (Films + Shows) and Sage (Docs).
            val (accounts1, sync1) = installation(client, liveStorage, directory)
            accounts1.connect(ADDRESS)
            accounts1.login("Iris", "example")
            accounts1.login("Sage", "example")
            assertTrue(sync1.sync(1).state.completed)
            assertTrue(sync1.sync(2).state.completed)
            val sageBefore = snapshotOf(directory, 2)

            // Start an incremental refresh for Iris and simulate abrupt process death while in flight.
            holdIncremental = true
            val inFlight = launch {
                try {
                    sync1.sync(1)
                } catch (_: kotlinx.coroutines.CancellationException) {
                }
            }
            refreshStarted.await()
            val crashedSnapshot = assertNotNull(crashedStorageBytes, "pre-request durable marker must be written before /changes")
            // Stop the old process cleanly without letting it overwrite the crash snapshot.
            inFlight.cancel()
            releaseRefresh.complete(Unit)
            inFlight.join()
            sync1.close(1)
            sync1.close(2)
            holdIncremental = false

            // Restart a new process from the exact crash snapshot (offline):
            // copy file is kept (not deleted), Iris is withheld from offline display, Sage stays intact.
            val crashStorage = Memory().apply { bytes = crashedSnapshot.copyOf() }
            val (accounts2, sync2) = installation(client, crashStorage, directory)
            assertTrue(sync2.reconcile())
            assertTrue(File(directory, "user_1.db").exists(), "interrupted refresh must keep copy for incremental resume")
            assertNull(sync2.state(1, "alpha"))
            assertTrue(sync2.libraries(1, "alpha").isEmpty())
            assertEquals(listOf("Docs"), sync2.libraries(2, "alpha").map { it.name })
            assertEquals(sageBefore, snapshotOf(directory, 2))

            // A failed online retry (503) must NOT prematurely clear the unverified marker.
            failChanges = true
            accounts2.connect(ADDRESS)
            assertFailsWith<ApiError.Http> { sync2.sync(1) }
            assertNull(sync2.state(1, "alpha"))
            assertTrue(sync2.libraries(1, "alpha").isEmpty())

            // Once online and healthy, sync resumes INCREMENTALLY from since=2 (no full rebuild!).
            failChanges = false
            serveDelta = true
            queries.clear()
            val resumed = sync2.sync(1)
            assertTrue(resumed.state.completed)
            assertEquals(0, resumed.resets)
            assertEquals(3L, resumed.state.seq)
            assertEquals(listOf("since=2&limit=500&epoch=epoch-one"), queries)
            assertEquals(listOf("Films", "Shows"), sync2.libraries(1, "alpha").map { it.name })
            assertEquals(2, sync2.libraries(1, "alpha").first { it.id == 1L }.items)

            // Subsequent offline cold start works normally once verification succeeded.
            val (_, sync3) = installation(client, crashStorage, directory)
            assertTrue(sync3.reconcile())
            assertEquals(3L, sync3.state(1, "alpha")?.seq)
            assertEquals(listOf("Films", "Shows"), sync3.libraries(1, "alpha").map { it.name })
            assertEquals(sageBefore, snapshotOf(directory, 2))
        }
        directory.deleteRecursively()
    }

    @Test
    fun normalOfflineStartupSurvivesCompletedRefreshIncrementalErrorAndCancellation() = runTest {
        val directory = tempDir()
        val storage = Memory()
        var mode = "seed"
        val holdStarted = CompletableDeferred<Unit>()
        val releaseHold = CompletableDeferred<Unit>()
        fake { request ->
            when (request.url.encodedPath) {
                "/api/v1/server" -> respond(serverInfo)
                "/api/v1/auth/login" -> respond(iris)
                "/api/v1/changes" -> {
                    val since = request.url.parameters["since"]?.toLong() ?: 0L
                    when (mode) {
                        "seed" -> respond(
                            json.encodeToString(
                                page(
                                    since = 0, upto = 2, latest = 2,
                                    libraries = listOf(
                                        ChangedLibrary(1, "Films", LibraryKind.MOVIES, roots = listOf(LibraryRoot(10)), seq = 1),
                                        ChangedLibrary(2, "Shows", LibraryKind.SHOWS, roots = listOf(LibraryRoot(20)), seq = 2),
                                    ),
                                    libraryIds = listOf(1, 2),
                                    items = listOf(movie(1, libraryId = 1, seq = 1), seriesItem(2, libraryId = 2, seq = 2)),
                                )
                            )
                        )
                        "delta" -> respond(
                            json.encodeToString(
                                page(
                                    since = since, upto = 3, latest = 3,
                                    items = listOf(movie(3, libraryId = 1, seq = 3)),
                                    libraryIds = listOf(1, 2),
                                )
                            )
                        )
                        "503" -> respond("{}", HttpStatusCode.ServiceUnavailable)
                        "cancel" -> {
                            holdStarted.complete(Unit)
                            releaseHold.await()
                            respond(json.encodeToString(page(since = since, upto = since, latest = since, libraryIds = listOf(1, 2))))
                        }
                        else -> error("unexpected mode $mode")
                    }
                }
                else -> error("unexpected request: ${request.url.encodedPath}")
            }
        }.use { client ->
            val (accounts, sync) = installation(client, storage, directory)
            accounts.connect(ADDRESS)
            accounts.login("Iris", "example")
            assertTrue(sync.sync(1).state.completed)

            // 1. Normal incremental refresh clears pendingRefreshes -> offline restart opens copy.
            mode = "delta"
            assertEquals(3L, sync.sync(1).state.seq)
            val (_, offlineAfterDelta) = installation(client, storage, directory)
            assertTrue(offlineAfterDelta.reconcile())
            assertEquals(3L, offlineAfterDelta.state(1, "alpha")?.seq)
            assertEquals(listOf("Films", "Shows"), offlineAfterDelta.libraries(1, "alpha").map { it.name })

            // 2. Normal incremental 503 failure clears freshly armed marker -> offline restart still works.
            mode = "503"
            assertFailsWith<ApiError.Http> { sync.sync(1) }
            assertEquals(3L, sync.state(1, "alpha")?.seq)
            val (_, offlineAfter503) = installation(client, storage, directory)
            assertEquals(3L, offlineAfter503.state(1, "alpha")?.seq)
            assertEquals(listOf("Films", "Shows"), offlineAfter503.libraries(1, "alpha").map { it.name })

            // 3. Cancellation in flight (no invalidation received) clears marker -> offline restart still works.
            mode = "cancel"
            val job = launch { sync.sync(1) }
            holdStarted.await()
            job.cancel()
            job.join()
            releaseHold.complete(Unit)
            assertEquals(3L, sync.state(1, "alpha")?.seq)
            val (_, offlineAfterCancel) = installation(client, storage, directory)
            assertEquals(3L, offlineAfterCancel.state(1, "alpha")?.seq)
            assertEquals(listOf("Films", "Shows"), offlineAfterCancel.libraries(1, "alpha").map { it.name })
        }
        directory.deleteRecursively()
    }

    @Test
    fun signInStorageFailureBeforeIncrementalRefreshAbortsBeforeContactingChanges() = runTest {
        val directory = tempDir()
        var failSignInReplace = false
        val storage = object : SignInStorage {
            var bytes: ByteArray? = null
            override suspend fun read(): ByteArray? = bytes
            override suspend fun replace(bytes: ByteArray) {
                if (failSignInReplace) throw IllegalStateException("storage readonly")
                this.bytes = bytes
            }
        }
        val incrementalCalls = AtomicInteger(0)
        fake { request ->
            when (request.url.encodedPath) {
                "/api/v1/server" -> respond(serverInfo)
                "/api/v1/auth/login" -> respond(iris)
                "/api/v1/changes" -> {
                    val since = request.url.parameters["since"]?.toLong() ?: 0L
                    if (since == 0L) {
                        respond(
                            json.encodeToString(
                                page(
                                    since = 0, upto = 2, latest = 2,
                                    libraries = listOf(ChangedLibrary(1, "Films", LibraryKind.MOVIES, roots = listOf(LibraryRoot(10)), seq = 1)),
                                    libraryIds = listOf(1),
                                    items = listOf(movie(1, libraryId = 1, seq = 1)),
                                )
                            )
                        )
                    } else {
                        incrementalCalls.incrementAndGet()
                        respond(
                            json.encodeToString(
                                page(since = since, upto = since, latest = 5, epoch = "epoch-one.1", reset = true, libraryIds = emptyList())
                            )
                        )
                    }
                }
                else -> error("unexpected request: ${request.url.encodedPath}")
            }
        }.use { client ->
            val store = FileCopyStore(directory)
            val accounts = SignIns.open(client, storage, "TV", store)
            val sync = LibrarySync(client, accounts, store)
            accounts.connect(ADDRESS)
            accounts.login("Iris", "example")
            assertTrue(sync.sync(1).state.completed)

            // If durable pre-refresh state cannot be written, sync must fail BEFORE calling /changes.
            failSignInReplace = true
            val error = assertFailsWith<CopyStorageException> { sync.sync(1) }
            assertEquals(CopyStorageFailure.UNAVAILABLE, error.kind)
            assertEquals(0, incrementalCalls.get(), "incremental /changes must not be called if pre-refresh state cannot be persisted")
            assertEquals(listOf(1L), accounts.read()?.people?.map { it.user.id })
        }
        directory.deleteRecursively()
    }
}
