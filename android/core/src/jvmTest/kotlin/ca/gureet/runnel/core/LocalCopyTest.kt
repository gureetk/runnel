// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel.core

import java.io.File
import java.nio.file.Files
import kotlin.test.Test
import kotlin.test.assertEquals
import kotlin.test.assertFailsWith
import kotlin.test.assertFalse
import kotlin.test.assertNull
import kotlin.test.assertTrue
import kotlinx.coroutines.runBlocking

class LocalCopyTest {

    // ---- builders -----------------------------------------------------------

    private fun newStore(): FileCopyStore =
        FileCopyStore(Files.createTempDirectory("runnel-copies").toFile())

    private fun page(
        instanceId: String = "instance-one",
        epoch: String = "epoch-one",
        since: Long = 0,
        upto: Long,
        latest: Long = upto,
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
        images: Map<String, CardImage> = emptyMap(),
    ): ItemCard = ItemCard(
        id = id,
        type = ItemType.MOVIE,
        libraryId = libraryId,
        rootId = 1,
        title = title,
        sortTitle = title.lowercase(),
        genres = genres,
        images = images,
        seq = seq,
    )

    private fun video(id: Long, libraryId: Long = 1, seq: Long = id): ItemCard = ItemCard(
        id = id,
        type = ItemType.VIDEO,
        libraryId = libraryId,
        folder = "",
        title = "Video $id",
        sortTitle = "video $id",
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

    private fun collection(id: Long, libraryId: Long = 1, seq: Long = id): ItemCard = ItemCard(
        id = id,
        type = ItemType.COLLECTION,
        libraryId = libraryId,
        title = "Collection $id",
        sortTitle = "collection $id",
        counts = CardCounts(films = 2),
        seq = seq,
    )

    private fun season(id: Long, seriesId: Long, libraryId: Long = 2, seq: Long = id): ItemCard = ItemCard(
        id = id,
        type = ItemType.SEASON,
        libraryId = libraryId,
        seriesId = seriesId,
        seriesTitle = "Show $seriesId",
        season = 1,
        title = "Season $id",
        sortTitle = "season $id",
        seq = seq,
    )

    // ---- applying a page ----------------------------------------------------

    @Test
    fun aPageAppliesWhole() = runBlocking {
        newStore().open(7).use { copy ->
            val state = copy.applyPage(
                page(
                    since = 0,
                    upto = 10,
                    latest = 10,
                    total = SyncTotal(2),
                    libraries = listOf(library(1)),
                    items = listOf(
                        movie(
                            1,
                            seq = 9,
                            genres = listOf("Drama", "Family"),
                            images = mapOf("poster" to CardImage("key-one", listOf(342, 500), 0.667, "#22313f")),
                        ),
                        movie(2, seq = 10, title = "Zeta"),
                    ),
                    state = listOf(
                        ChangedState(itemId = 1, positionMs = 512, playCount = 2, lastPlayedAt = 99, fileId = 33, seq = 10)
                    ),
                    list = listOf(ChangedListing(itemId = 2, listedAt = 77, seq = 8)),
                    prefs = listOf(ChangedPrefs(seriesId = 20, audioLang = "jpn", subLang = "eng", subMode = SubMode.ON, seq = 9)),
                )
            )
            assertEquals("instance-one", state.instanceId)
            assertEquals(7, state.userId)
            assertEquals("epoch-one", state.epoch)
            assertEquals(10, state.seq)
            assertTrue(state.completed)
            assertEquals(2, state.totalItems)
            assertEquals(2, state.itemCount)

            val snap = copy.snapshot()
            val first = snap.items.first { it.card.id == 1L }
            assertEquals(listOf("Drama", "Family"), first.genres)
            assertEquals(CardImage("key-one", listOf(342, 500), 0.667, "#22313f"), first.images["poster"])
            assertEquals(512, snap.state.single { it.itemId == 1L }.positionMs)
            assertEquals(2, snap.state.single { it.itemId == 1L }.playCount)
            assertEquals(77, snap.list.single { it.itemId == 2L }.listedAt)
            assertEquals(SubMode.ON, snap.prefs.single { it.seriesId == 20L }.subMode)
            assertEquals("1", snap.meta["schema_version"])
            assertEquals("7", snap.meta["user_id"])
        }
    }

    @Test
    fun aPageThatFailsLeavesTheCopyBehind() = runBlocking {
        newStore().open(7).use { copy ->
            copy.applyPage(page(since = 0, upto = 10, latest = 20, items = listOf(movie(1, seq = 10))))
            val before = copy.state()
            assertFalse(before.completed)

            // Two genres of one name in one item: the page breaks mid-apply.
            val broken = page(
                since = 10,
                upto = 20,
                latest = 20,
                items = listOf(movie(2, seq = 20, genres = listOf("Drama", "Drama"))),
            )
            assertFailsWith<RuntimeException> { copy.applyPage(broken) }
            val after = copy.state()
            assertEquals(before.seq, after.seq)
            assertEquals(before.epoch, after.epoch)
            assertEquals(before.itemCount, after.itemCount)
            assertEquals(before.completed, after.completed)

            // The copy still works: the next good page applies.
            copy.applyPage(page(since = 10, upto = 30, latest = 30, items = listOf(movie(3, seq = 30))))
            assertEquals(2, copy.state().itemCount)
            assertTrue(copy.state().completed)
        }
    }

    @Test
    fun rowsMayArriveBeforeTheirItem() = runBlocking {
        newStore().open(7).use { copy ->
            copy.applyPage(
                page(since = 0, upto = 5, latest = 30, libraries = listOf(library(1), library(2, LibraryKind.SHOWS)))
            )
            copy.applyPage(
                page(
                    since = 5,
                    upto = 10,
                    latest = 30,
                    state = listOf(ChangedState(itemId = 4812, positionMs = 512, seq = 8)),
                    list = listOf(ChangedListing(itemId = 5031, listedAt = 66, seq = 9)),
                    prefs = listOf(ChangedPrefs(seriesId = 377, subLang = "eng", subMode = SubMode.AUTO, seq = 10)),
                )
            )
            val waiting = copy.snapshot()
            assertEquals(512, waiting.state.single().positionMs)
            assertEquals(66, waiting.list.single().listedAt)
            assertEquals(SubMode.AUTO, waiting.prefs.single().subMode)

            // The items arrive on a later page and join the rows already held for them.
            copy.applyPage(
                page(
                    since = 10,
                    upto = 30,
                    latest = 30,
                    items = listOf(
                        movie(5031, seq = 25),
                        episode(4812, seriesId = 377, season = 1, episode = 6, seq = 26),
                    ),
                )
            )
            val joined = copy.snapshot()
            assertEquals(512, joined.state.single { it.itemId == 4812L }.positionMs)
            assertEquals(66, joined.list.single { it.itemId == 5031L }.listedAt)
            assertEquals(SubMode.AUTO, joined.prefs.single { it.seriesId == 377L }.subMode)
            assertEquals(2, joined.items.size)
        }
    }

    @Test
    fun aTakenOffListAndAResetDropTheirRows() = runBlocking {
        newStore().open(7).use { copy ->
            copy.applyPage(
                page(
                    since = 0,
                    upto = 10,
                    latest = 30,
                    items = listOf(movie(1, seq = 1), seriesItem(377, libraryId = 2, seq = 2)),
                    list = listOf(ChangedListing(itemId = 1, listedAt = 5, seq = 5)),
                    prefs = listOf(ChangedPrefs(seriesId = 377, subLang = "eng", subMode = SubMode.ON, seq = 6)),
                )
            )
            assertEquals(1, copy.snapshot().list.size)
            assertEquals(1, copy.snapshot().prefs.size)

            copy.applyPage(
                page(
                    since = 10,
                    upto = 20,
                    latest = 30,
                    list = listOf(ChangedListing(itemId = 1, listedAt = null, seq = 15)),
                    prefs = listOf(ChangedPrefs(seriesId = 377, subMode = null, seq = 16)),
                )
            )
            val after = copy.snapshot()
            assertTrue(after.list.isEmpty())
            assertTrue(after.prefs.isEmpty())
        }
    }

    @Test
    fun aDeletedItemLeavesAndComesBack() = runBlocking {
        newStore().open(7).use { copy ->
            copy.applyPage(
                page(
                    since = 0,
                    upto = 10,
                    latest = 40,
                    items = listOf(movie(1, seq = 1, genres = listOf("Drama"), images = mapOf("poster" to CardImage("key-one")))),
                    state = listOf(ChangedState(itemId = 1, positionMs = 10, seq = 2)),
                    list = listOf(ChangedListing(itemId = 1, listedAt = 3, seq = 3)),
                    prefs = listOf(ChangedPrefs(seriesId = 1, subMode = SubMode.OFF, seq = 4)),
                )
            )
            copy.applyPage(page(since = 10, upto = 20, latest = 40, deleted = listOf(1)))
            val gone = copy.snapshot()
            assertTrue(gone.items.isEmpty())
            assertTrue(gone.state.isEmpty())
            assertTrue(gone.list.isEmpty())
            assertTrue(gone.prefs.isEmpty())

            // Inside the thirty days the item is found again, with the user's rows re-sent.
            copy.applyPage(
                page(
                    since = 20,
                    upto = 40,
                    latest = 40,
                    items = listOf(movie(1, seq = 40, genres = listOf("Drama"))),
                    state = listOf(ChangedState(itemId = 1, positionMs = 0, played = true, seq = 41)),
                )
            )
            val back = copy.snapshot()
            assertEquals(1, back.items.size)
            assertEquals(listOf("Drama"), back.items.single().genres)
            assertTrue(back.state.single().played)
        }
    }

    @Test
    fun aLibraryGoneFromAccessDropsItsItems() = runBlocking {
        newStore().open(7).use { copy ->
            copy.applyPage(
                page(
                    since = 0,
                    upto = 10,
                    latest = 20,
                    libraries = listOf(library(1), library(2, LibraryKind.SHOWS)),
                    items = listOf(
                        movie(1),
                        movie(2, libraryId = 2),
                        episode(3, seriesId = 2, season = 1, episode = 1, libraryId = 2, seq = 10),
                    ),
                    state = listOf(ChangedState(itemId = 2, positionMs = 4, seq = 5)),
                    list = listOf(ChangedListing(itemId = 1, listedAt = 6, seq = 7)),
                    prefs = listOf(ChangedPrefs(seriesId = 2, subMode = SubMode.ON, seq = 8)),
                )
            )
            // Library 2 is no longer visible. It and everything under it goes; the rest stays.
            // A state row for an item the copy has not seen yet waits: its item may arrive.
            copy.applyPage(
                page(
                    since = 10,
                    upto = 20,
                    latest = 20,
                    state = listOf(ChangedState(itemId = 99, positionMs = 1, seq = 15)),
                    libraryIds = listOf(1),
                )
            )
            val after = copy.snapshot()
            assertEquals(listOf(1L), after.libraries.map { it.id })
            assertEquals(listOf(1L), after.items.map { it.card.id })
            assertEquals(listOf(99L), after.state.map { it.itemId })
            assertEquals(listOf(1L), after.list.map { it.itemId })
            assertTrue(after.prefs.isEmpty())
        }
    }

    @Test
    fun noLibrariesLeftMeansNothingLeft() = runBlocking {
        newStore().open(7).use { copy ->
            copy.applyPage(
                page(
                    since = 0,
                    upto = 10,
                    latest = 20,
                    items = listOf(movie(1, seq = 10)),
                    libraries = listOf(library(1)),
                    state = listOf(ChangedState(itemId = 50, played = true, seq = 9)),
                )
            )
            copy.applyPage(page(since = 10, upto = 20, latest = 20, libraryIds = emptyList()))
            val after = copy.snapshot()
            assertTrue(after.libraries.isEmpty())
            assertTrue(after.items.isEmpty())
            assertTrue(after.state.isEmpty())
        }
    }

    @Test
    fun aParentSentAgainUpdatesItsRowOnce() = runBlocking {
        newStore().open(7).use { copy ->
            copy.applyPage(
                page(
                    since = 0,
                    upto = 10,
                    latest = 20,
                    libraries = listOf(library(2, LibraryKind.SHOWS)),
                    items = listOf(seriesItem(377, counts = CardCounts(episodes = 1, seasons = 1))),
                )
            )
            // A new episode stamps the series again: its counts move, its row stays one.
            copy.applyPage(
                page(
                    since = 10,
                    upto = 20,
                    latest = 20,
                    items = listOf(
                        seriesItem(377, seq = 20, counts = CardCounts(episodes = 2, seasons = 1)),
                        episode(4812, seriesId = 377, season = 1, episode = 1, seq = 19),
                    ),
                )
            )
            val snap = copy.snapshot()
            assertEquals(2, snap.items.size)
            val show = snap.items.first { it.card.id == 377L }
            assertEquals(CardCounts(episodes = 2, seasons = 1), show.card.counts)
            assertEquals(20, show.card.seq)
        }
    }

    @Test
    fun aPageFromAnotherServerWipesTheCopy() = runBlocking {
        newStore().open(7).use { copy ->
            copy.applyPage(
                page(since = 0, upto = 10, latest = 10, items = listOf(movie(1, seq = 10)), libraries = listOf(library(1)))
            )
            copy.applyPage(
                page(
                    instanceId = "instance-two",
                    epoch = "epoch-two",
                    since = 0,
                    upto = 5,
                    latest = 5,
                    items = listOf(movie(9, seq = 5)),
                )
            )
            val state = copy.state()
            assertEquals("instance-two", state.instanceId)
            assertEquals("epoch-two", state.epoch)
            assertEquals(1, state.itemCount)
            assertEquals(9, copy.snapshot().items.single().card.id)
            assertTrue(copy.libraries().isEmpty())
        }
    }

    @Test
    fun resetEmptiesTheCopy() = runBlocking {
        newStore().open(7).use { copy ->
            copy.applyPage(
                page(since = 0, upto = 10, latest = 10, total = SyncTotal(2), items = listOf(movie(1, seq = 10)), libraries = listOf(library(1)))
            )
            copy.reset("fresh")
            val state = copy.state()
            assertEquals("fresh", state.instanceId)
            assertEquals("", state.epoch)
            assertEquals(0, state.seq)
            assertFalse(state.completed)
            assertNull(state.totalItems)
            assertEquals(0, state.itemCount)
            assertTrue(copy.libraries().isEmpty())
        }
    }

    // ---- reading ------------------------------------------------------------

    @Test
    fun librariesCountWhatScreensDraw() = runBlocking {
        newStore().open(7).use { copy ->
            copy.applyPage(
                page(
                    since = 0,
                    upto = 30,
                    latest = 30,
                    libraries = listOf(library(1), library(2, LibraryKind.SHOWS), library(3, LibraryKind.VIDEOS)),
                    libraryIds = listOf(1, 2, 3),
                    items = listOf(
                        movie(1, seq = 1),
                        movie(2, seq = 2),
                        movie(3, seq = 3),
                        video(4, seq = 4),
                        seriesItem(10, libraryId = 2, seq = 10),
                        episode(11, seriesId = 10, season = 1, episode = 1, seq = 11),
                        episode(12, seriesId = 10, season = 1, episode = 2, seq = 12),
                        episode(13, seriesId = 10, season = 0, episode = 1, seq = 13),
                        episode(14, seriesId = 10, season = 1, episode = null, seq = 14),
                        episode(15, seriesId = 10, season = 2, episode = 1, seq = 15),
                    ),
                    state = listOf(
                        ChangedState(itemId = 2, played = true, seq = 20),
                        ChangedState(itemId = 11, played = true, seq = 21),
                    ),
                )
            )
            val libraries = copy.libraries()
            assertEquals(listOf(1L, 2L, 3L), libraries.map { it.id })
            val films = libraries.first { it.id == 1L }
            assertEquals(4, films.items)
            assertEquals(3, films.unplayed)
            val shows = libraries.first { it.id == 2L }
            assertEquals(1, shows.items)
            assertEquals(1, shows.unplayed)
            assertEquals(listOf(LibraryRoot(2)), shows.roots)
            val videos = libraries.first { it.id == 3L }
            assertEquals(0, videos.items)
            assertEquals(0, videos.unplayed)
        }
    }

    @Test
    fun specialsAndUnnumberedEpisodesKeepAseriesPlayedAndOthersOffTheCounts() = runBlocking {
        newStore().open(7).use { copy ->
            copy.applyPage(
                page(
                    since = 0,
                    upto = 10,
                    latest = 10,
                    libraries = listOf(library(2, LibraryKind.SHOWS)),
                    libraryIds = listOf(2),
                    items = listOf(
                        seriesItem(10, libraryId = 2, seq = 1),
                        episode(11, seriesId = 10, season = 0, episode = 1, seq = 2),
                        episode(12, seriesId = 10, season = 0, episode = null, seq = 3),
                        season(13, seriesId = 10, seq = 4),
                        collection(14, seq = 5),
                    ),
                ),
            )
            val shows = copy.libraries().single()
            // Only films, series and home videos count as items; only a numbered episode
            // outside the specials keeps the series unplayed (4.1).
            assertEquals(1, shows.items)
            assertEquals(0, shows.unplayed)
        }
    }

    @Test
    fun twoCopiesFedTheSamePagesHoldTheSame() = runBlocking {
        val pages = listOf(
            page(
                since = 0,
                upto = 10,
                latest = 20,
                libraries = listOf(library(1), library(2, LibraryKind.SHOWS)),
                items = listOf(
                    movie(
                        1,
                        seq = 9,
                        genres = listOf("Drama"),
                        images = mapOf("poster" to CardImage("key-one", listOf(300), 1.5, "#fff")),
                    ),
                    seriesItem(377, counts = CardCounts(episodes = 1, seasons = 1)),
                ),
                state = listOf(ChangedState(itemId = 1, positionMs = 5, seq = 10)),
                prefs = listOf(ChangedPrefs(seriesId = 377, subMode = SubMode.ON, seq = 10)),
                list = listOf(ChangedListing(itemId = 1, listedAt = 4, seq = 10)),
            ),
            page(
                since = 10,
                upto = 20,
                latest = 20,
                items = listOf(episode(4812, seriesId = 377, season = 1, episode = 1, seq = 20)),
                deleted = listOf(999),
            ),
        )
        // Two devices of the same person: the same pages, the same copy.
        val one = LocalCopy(File(Files.createTempDirectory("runnel-copies").toFile(), "user_7.db").path, 7)
        val two = LocalCopy(File(Files.createTempDirectory("runnel-copies").toFile(), "user_7.db").path, 7)
        try {
            for (entry in pages) {
                one.applyPage(entry)
                two.applyPage(entry)
            }
            assertEquals(one.snapshot(), two.snapshot())
        } finally {
            one.close()
            two.close()
        }
    }

    // ---- decoding (D61) -----------------------------------------------------

    @Test
    fun unknownValuesAndFieldsAreTakenAsOther() {
        val decoded = json.decodeFromString<ChangesPage>(
            """{"instance_id":"i","epoch":"e","since":0,"upto":1,"latest":1,"tomorrow":true,
                "items":[{"id":1,"type":"reel","library_id":1,"title":"X","sort_title":"x","seq":1,"hue":9}],
                "libraries":[{"id":1,"name":"L","kind":"strange","new_on_home":true,"seq":1}],
                "prefs":[{"series_id":5,"sub_mode":"chatter","seq":1}],"library_ids":[1]}"""
        )
        assertEquals(ItemType.OTHER, decoded.items.single().type)
        assertEquals(LibraryKind.OTHER, decoded.libraries.single().kind)
        assertEquals(SubMode.OTHER, decoded.prefs.single().subMode)

        // A null sub_mode still means reset, and known values keep their names.
        val known = json.decodeFromString<ChangesPage>(
            """{"instance_id":"i","epoch":"e","since":0,"upto":1,"latest":1,
                "prefs":[{"series_id":5,"sub_mode":null,"seq":1},{"series_id":6,"sub_mode":"forced","seq":2}]}"""
        )
        assertNull(known.prefs[0].subMode)
        assertEquals(SubMode.FORCED, known.prefs[1].subMode)
    }

    // ---- files ---------------------------------------------------------------

    @Test
    fun everyPersonHasTheirOwnFile() = runBlocking {
        val dir = Files.createTempDirectory("runnel-copies").toFile()
        val store = FileCopyStore(dir)
        val first = store.open(7)
        first.applyPage(page(since = 0, upto = 1, latest = 1, items = listOf(movie(1, seq = 1))))
        val second = store.open(8)
        second.applyPage(
            page(since = 0, upto = 2, latest = 2, items = listOf(movie(2, seq = 2)), libraries = listOf(library(1)))
        )
        assertTrue(File(dir, "user_7.db").exists())
        assertTrue(File(dir, "user_8.db").exists())
        assertEquals(1, first.state().itemCount)
        assertEquals(2, second.snapshot().items.single().card.id)
        assertEquals(1, second.libraries().size)
        first.close()
        second.close()

        // Removing one person leaves the other, and leaves files that are not copies.
        File(dir, "user_notes.txt").writeText("not a copy")
        File(dir, "user_abc.db").writeText("not a copy either")
        store.remove(7)
        assertFalse(File(dir, "user_7.db").exists())
        assertTrue(File(dir, "user_8.db").exists())
        assertTrue(File(dir, "user_notes.txt").exists())
        assertTrue(File(dir, "user_abc.db").exists())
        store.removeAll()
        assertFalse(File(dir, "user_8.db").exists())
        assertTrue(File(dir, "user_notes.txt").exists())
        assertTrue(File(dir, "user_abc.db").exists())
    }

    @Test
    fun removingAPersonTakesTheSideFilesWithIt() = runBlocking {
        val dir = Files.createTempDirectory("runnel-copies").toFile()
        val store = FileCopyStore(dir)
        store.open(7).use {
            it.applyPage(page(since = 0, upto = 1, latest = 1, items = listOf(movie(1, seq = 1))))
        }
        // Left over by a crash, or by a second connection that never closed.
        File(dir, "user_7.db-wal").writeText("")
        File(dir, "user_7.db-shm").writeText("")
        store.remove(7)
        for (name in listOf("user_7.db", "user_7.db-wal", "user_7.db-shm")) {
            assertFalse(File(dir, name).exists())
        }
    }

    @Test
    fun aCopySurvivesARestart() = runBlocking {
        val dir = Files.createTempDirectory("runnel-copies").toFile()
        val path = File(dir, "user_7.db").path
        val first = LocalCopy(path, 7)
        first.applyPage(
            page(
                since = 0,
                upto = 10,
                latest = 10,
                total = SyncTotal(5),
                items = listOf(movie(1, seq = 9), movie(2, seq = 10)),
                libraries = listOf(library(1)),
            )
        )
        first.close()

        val second = LocalCopy(path, 7)
        try {
            val state = second.state()
            assertEquals("instance-one", state.instanceId)
            assertEquals("epoch-one", state.epoch)
            assertEquals(10, state.seq)
            assertTrue(state.completed)
            assertEquals(5, state.totalItems)
            assertEquals(2, state.itemCount)
            assertEquals(1, second.libraries().single().id)
        } finally {
            second.close()
        }
    }

    @Test
    fun anotherPersonOnTheSameFileStartsOver() = runBlocking {
        val dir = Files.createTempDirectory("runnel-copies").toFile()
        val path = File(dir, "user_7.db").path
        LocalCopy(path, 7).use {
            it.applyPage(
                page(
                    since = 0,
                    upto = 5,
                    latest = 5,
                    items = listOf(movie(1, seq = 5)),
                    state = listOf(ChangedState(itemId = 1, played = true, seq = 5)),
                )
            )
        }
        // The copy belongs to one person: another who opens the file starts from nothing.
        LocalCopy(path, 9).use { copy ->
            val state = copy.state()
            assertEquals(9, state.userId)
            assertEquals(0, state.itemCount)
            assertTrue(copy.snapshot().state.isEmpty())
        }
    }
}
