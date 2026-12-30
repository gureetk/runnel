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
                            items = listOf(seriesItem(377, libraryId = 1), movie(1)),
                        )
                        "2" -> page(
                            since = 2, upto = 4, latest = 6,
                            items = listOf(seriesItem(377, libraryId = 1, seq = 4), movie(2)),
                        )
                        else -> page(since = 4, upto = 6, latest = 6, items = listOf(movie(3)))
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
                            items = listOf(movie(1), seriesItem(377)),
                            list = listOf(ChangedListing(itemId = 1, listedAt = 7, seq = 2)),
                            prefs = listOf(ChangedPrefs(seriesId = 377, subMode = SubMode.ON, seq = 2)),
                        )
                        "2" -> page(
                            since = 2, upto = 5,
                            items = listOf(
                                episode(8, seriesId = 377, season = 1, episode = 1),
                                movie(3),
                                seriesItem(500, libraryId = 1),
                            ),
                            state = listOf(ChangedState(itemId = 3, played = true, seq = 5)),
                            prefs = listOf(
                                ChangedPrefs(seriesId = 500, subLang = "eng", subMode = SubMode.AUTO, seq = 4)
                            ),
                        )
                        "5" -> page(
                            since = 5, upto = 9, latest = 9,
                            items = listOf(movie(4)),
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
                        items = listOf(movie(100), seriesItem(101), episode(102, seriesId = 101, season = 1, episode = 1)),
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
                            1 -> page(since = 0, upto = 2, latest = 4, items = listOf(movie(1)))
                            2 -> page(since = 2, upto = 4, items = listOf(movie(2)))
                            3 -> page(since = 4, upto = 4, latest = 9, reset = true, epoch = "epoch-two")
                            4 -> page(
                                since = 0, upto = 2, latest = 9, epoch = "epoch-two", items = listOf(movie(9))
                            )
                            else -> page(
                                since = 2, upto = 9, latest = 9, epoch = "epoch-two", items = listOf(movie(10))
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
                        "0" -> page(since = 0, upto = 2, latest = 4, items = listOf(movie(1)))
                        "2" -> page(since = 2, upto = 4, items = listOf(movie(2)))
                        "4" -> page(since = 4, upto = 5, latest = 5, epoch = "epoch-two", items = listOf(movie(3)))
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
    fun anotherInstanceMidSyncStartsFromZero() = runTest {
        val directory = tempDir()
        val storage = Memory()
        val queries = mutableListOf<String>()
        fake { request ->
            when (request.url.encodedPath) {
                "/api/v1/server" -> respond(serverInfo)
                "/api/v1/auth/login" -> respond(iris)
                "/api/v1/changes" -> {
                    queries += request.url.encodedQuery
                    respond(json.encodeToString(when (queries.size) {
                        1 -> page(since = 0, upto = 2, latest = 6, items = listOf(movie(1)))
                        2 -> page(
                            since = 2, upto = 4, latest = 6,
                            instanceId = "beta", epoch = "epoch-two", items = listOf(movie(2)),
                        )
                        else -> page(
                            since = 0, upto = 6, latest = 6,
                            instanceId = "beta", epoch = "epoch-two",
                            items = listOf(movie(2), movie(3)),
                        )
                    }))
                }
                else -> error("unexpected request")
            }
        }.use { client ->
            val (accounts, sync) = installation(client, storage, directory)
            accounts.connect(ADDRESS)
            accounts.login("Iris", "example")
            val result = sync.sync(1)
            assertEquals(1, result.resets)
            assertEquals(3, result.pages)
            // The copy is of the instance that answered, from its beginning.
            assertEquals("beta", result.state.instanceId)
            assertEquals("epoch-two", result.state.epoch)
            assertEquals(listOf(2L, 3L), snapshotOf(directory, 1).items.map { it.card.id }.sorted())
            // The restart asked from `since` 0 with no epoch.
            assertEquals("since=0&limit=500", queries.last())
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
                    """{"instance_id":"alpha","epoch":"epoch-one","since":0,"upto":1,"latest":1,
                        "tomorrow":true,"total":{"items":1,"soon":true},
                        "items":[{"id":1,"type":"reel","library_id":1,"title":"Reel","sort_title":"reel",
                            "seq":1,"hue":9,"play":{"file_id":5,"codec":"zzz","profile":"Odd",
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
}
