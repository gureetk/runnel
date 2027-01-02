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

    @Test
    fun gridBoundsTheWindowAndLocatesArticlesAndTiedTitles() = runBlocking {
        newStore().open(7).use { copy ->
            val films = (2L..60L).map { movie(it, title = "Amber") } +
                movie(61, title = "The Long Quay").copy(sortTitle = "long quay") +
                movie(62, title = "7 Clouds") + movie(63, title = "Ω")
            copy.applyPage(page(upto = 63, items = films, libraries = listOf(library(1))))
            val query = GridQuery(1)
            val first = copy.grid("instance-one", query, 0, null)
            assertEquals(62, first.total)
            assertEquals(24, first.cards.size)
            assertEquals(mapOf("#" to 0, "A" to 1, "L" to 60, "~" to 61), first.letters)
            val last = copy.grid("instance-one", query, 60, null)
            assertEquals(54, last.offset)
            assertEquals((55L..61L).toList() + 63L, last.cards.map { it.card.id })
            assertEquals(60, copy.grid("instance-one", query.copy(sort = LibrarySort.RATING), 0, 61).index)
            assertEquals(GridPage(), copy.grid("other", query, 0, null))
        }
    }

    @Test
    fun gridKeepsThePlaceOfAnAnchorThatLeftTheList() = runBlocking {
        newStore().open(7).use { copy ->
            val films = (1L..40L).map { movie(it, title = "Film ${it.toString().padStart(2, '0')}") }
            copy.applyPage(page(upto = 40, items = films, libraries = listOf(library(1))))
            val query = GridQuery(1)
            suspend fun position(index: Int, anchor: Long) = copy.grid("instance-one", query, index, anchor).index
            assertEquals(30, position(30, anchor = 404))
            assertEquals(39, position(75, anchor = 404), "past the end is the last item")
            assertEquals(4, position(30, anchor = 5), "an anchor that is there wins")
        }
    }

    @Test
    fun myListIsAGridOfEveryLibrary() = runBlocking {
        newStore().open(7).use { copy ->
            copy.applyPage(page(upto = 9, libraries = listOf(library(1), library(2, LibraryKind.SHOWS)),
                items = listOf(movie(1, title = "Quay"), movie(2, title = "Amber"), movie(3), seriesItem(4),
                    episode(5, 4, 1, 1), video(6)),
                list = listOf(ChangedListing(1, 100, 1), ChangedListing(4, 300, 2), ChangedListing(2, 200, 3),
                    ChangedListing(6, 200, 4), ChangedListing(3, null, 5), ChangedListing(99, 400, 6))))
            val list = GridQuery(listed = true, sort = LibrarySort.LISTED)
            suspend fun ids(query: GridQuery) = copy.grid("instance-one", query, 0, null).cards.map { it.card.id }
            assertEquals(listOf(4L, 2L, 6L, 1L), ids(list), "the newest first, and then by title")
            assertEquals(listOf(2L, 1L), ids(list.copy(type = ItemType.MOVIE)))
            assertEquals(listOf(4L), ids(list.copy(type = ItemType.SERIES)))
            val titles = copy.grid("instance-one", list.copy(sort = LibrarySort.TITLE), 0, 6)
            assertEquals(listOf(2L, 1L, 4L, 6L), titles.cards.map { it.card.id })
            assertEquals(3, titles.index)
            // A library that is taken away takes its entries with it.
            copy.applyPage(page(since = 9, upto = 10, libraryIds = listOf(1)))
            assertEquals(listOf(2L, 6L, 1L), ids(list))
            assertEquals(GridPage(), copy.grid("other", list, 0, null).copy(genres = emptyMap()))
        }
    }

    @Test
    fun genresCountEveryLibraryAndCardsKeepTheirOrder() = runBlocking {
        newStore().open(7).use { copy ->
            copy.applyPage(page(upto = 9, libraries = listOf(library(1), library(2, LibraryKind.SHOWS)),
                items = listOf(movie(1, genres = listOf("Drama", "Comedy")), movie(2, genres = listOf("Mystery")),
                    seriesItem(4).copy(genres = listOf("Drama")), episode(5, 4, 1, 1))))
            assertEquals(listOf(Genre("Drama", 2, listOf(1, 2)), Genre("Comedy", 1, listOf(1)), Genre("Mystery", 1, listOf(1))),
                copy.genres("instance-one"))
            assertEquals(emptyList(), copy.genres("other"))
            assertEquals(listOf(4L, 1L), copy.cards("instance-one", listOf(4, 77, 1)).map { it.card.id })
        }
    }

    @Test
    fun theTvsHomeScreenGetsWhatWasWatchedLastAndASeriesOnce() = runBlocking {
        newStore().open(7).use { copy ->
            val thumb = CardImage("a".repeat(32), listOf(640))
            val backdrop = CardImage("b".repeat(32), listOf(640))
            fun seen(id: Long, at: Long, position: Long = 0) = ChangedState(id, position, position == 0L, if (position == 0L) 1 else 0, at, null, id)
            copy.applyPage(page(upto = 99, libraries = listOf(library(1), library(2, LibraryKind.SHOWS)),
                items = listOf(movie(1).copy(images = mapOf("backdrop" to backdrop)), movie(2), movie(3).copy(type = ItemType.VIDEO), movie(4).copy(available = false),
                    seriesItem(10).copy(images = mapOf("backdrop" to backdrop)), episode(11, 10, 1, 1), episode(12, 10, 1, 2), episode(13, 10, 1, 3),
                    seriesItem(20), episode(21, 20, 1, 1), episode(22, 20, 1, 2).copy(images = mapOf("thumb" to thumb))) +
                    (30L..40L).map { movie(it) },
                // One series has an episode begun and another seen since. Only the later of the two counts.
                state = listOf(seen(1, 500, 60_000), seen(2, 900), seen(3, 990, 60_000), seen(4, 980, 60_000), seen(11, 300, 60_000), seen(12, 600),
                    seen(21, 700)) + (30L..40L).map { seen(it, it, 60_000) }))
            val entries = copy.watchNext()
            assertEquals(listOf(22L to 700L, 13L to 600L, 1L to 500L), entries.take(3).map { it.card.card.id to it.at })
            assertEquals(listOf(thumb, backdrop, backdrop, null), entries.take(4).map { it.image })
            assertEquals(10, entries.size)
            assertEquals(listOf(40L, 39L), entries.drop(3).take(2).map { it.card.card.id })
        }
    }

    @Test
    fun homeLimitsRowsAndPrunesPicksAcrossDeletionAndReset() = runBlocking {
        val store = newStore()
        store.open(7).use { copy ->
            val films = (3L..27L).map { movie(it).copy(addedAt = 10) }
            val other = movie(28, libraryId = 2).copy(addedAt = 10)
            copy.applyPage(page(upto = 28, items = films + other,
                libraries = listOf(library(1), library(2).copy(newOnHome = false))))
            val rows = copy.homeRows(0)
            assertEquals((27L downTo 8L).toList(), rows.recent.map { it.card.id })
            assertTrue(copy.homeRows(10).recent.isEmpty(), "the cutoff is exclusive")
            copy.savePicks(listOf(404, 3))
            assertEquals(listOf(3L), copy.homeRows(0).picks.map { it.card.id })
            copy.savePicks(listOf(3, 3, 27, 28))
            assertEquals(listOf(3L, 27L), copy.homeRows(0).picks.map { it.card.id })
            copy.applyPage(page(since = 28, upto = 29, deleted = listOf(3), libraryIds = listOf(1)))
            assertEquals(listOf(27L), copy.homeRows(0).picks.map { it.card.id })
            // A once-deleted id returning does not bring back an old pick.
            copy.applyPage(page(since = 29, upto = 30, items = listOf(movie(3, seq = 30)), libraryIds = listOf(1)))
            assertEquals(listOf(27L), copy.homeRows(0).picks.map { it.card.id })
        }
        store.open(7).use { copy ->
            assertEquals(listOf(27L), copy.homeRows(0).picks.map { it.card.id })
            copy.reset("instance-one")
            assertEquals(HomeRows(), copy.homeRows(0))
        }
    }

    @Test
    fun aReadOfHomeTakesAFewStatementsHoweverManyCardsItHas() = runBlocking {
        val asked = mutableListOf<String>()
        val bundled = androidx.sqlite.driver.bundled.BundledSQLiteDriver()
        val counting = object : androidx.sqlite.SQLiteDriver {
            override fun open(fileName: String): androidx.sqlite.SQLiteConnection {
                val connection = bundled.open(fileName)
                return object : androidx.sqlite.SQLiteConnection by connection {
                    override fun prepare(sql: String) = connection.prepare(sql.also { asked += it })
                }
            }
        }
        val path = File(Files.createTempDirectory("runnel-copies").toFile(), "home.db").path
        LocalCopy(path, 7, counting).use { copy ->
            val image = CardImage("a".repeat(32), listOf(320, 640), 1.5, "#123456")
            // 2,000 films, and 200 series of 14 episodes each, every one with a picture and two genres.
            val films = (1L..2_000L).map { movie(it, genres = listOf("Drama", "Comedy"), images = mapOf("poster" to image, "backdrop" to image)).copy(addedAt = it) }
            val shows = (1L..200L).flatMap { show ->
                val id = 2_000 + show
                listOf(seriesItem(id).copy(genres = listOf("Mystery"), images = mapOf("poster" to image), addedAt = show)) +
                    (1..14).map { episode(10_000 + show * 20 + it, id, 1 + it / 8, 1 + it % 8).copy(images = mapOf("thumb" to image), addedAt = show * 9 + it) }
            }
            val items = films + shows
            assertEquals(5_000, items.size)
            fun seen(id: Long, at: Long, position: Long = 0) = ChangedState(id, position, position == 0L, 1, at, null, id)
            copy.applyPage(page(upto = 100_000, items = items, libraries = listOf(library(1), library(2, LibraryKind.SHOWS)),
                state = (1L..40L).map { seen(it, it, 60_000) } + (1L..40L).map { seen(10_000 + it * 20 + 1, it) },
                list = (100L..140L).map { ChangedListing(it, it, it) }))
            copy.savePicks(listOf(1_500, 2_100))
            asked.clear()
            val rows = copy.homeRows(100)
            val count = asked.size
            assertEquals(listOf(2, 20, 20, 20, 20), listOf(rows.picks, rows.continuing, rows.nextUp, rows.recent, rows.listed).map { it.size })
            assertEquals(12, count)
            // The same cards as when each is asked for alone.
            for (row in listOf(rows.picks, rows.continuing, rows.nextUp, rows.listed)) {
                assertEquals(row.map { copy.cards("instance-one", listOf(it.card.id)).single() }, row)
            }
            assertEquals(rows.recent.map { copy.cards("instance-one", listOf(it.card.id)).single() }, rows.recent.map { it.copy(newEpisodes = null) })
            // What was added lately is found by its index.
            val recent = asked.single { "MAX(added_at)" in it }.replace("?1", "100")
            bundled.open(path).use { db ->
                val plan = db.prepare("EXPLAIN QUERY PLAN $recent").use { buildList { while (it.step()) add(it.getText(3)) } }
                assertEquals(2, plan.count { "items_added" in it }, plan.joinToString("\n"))
            }
            asked.clear()
            assertEquals(24, copy.grid("instance-one", GridQuery(1), 600, null).cards.size)
            assertTrue(asked.size <= 11, "${asked.size} statements for a window of the grid")
        }
    }

    @Test
    fun homeEpisodesFollowTheirSeriesFolderWithoutLosingTheirOwnAvailability() = runBlocking {
        newStore().open(7).use { copy ->
            fun shows(seq: Long, available: Boolean) = library(2, LibraryKind.SHOWS,
                roots = listOf(LibraryRoot(2), LibraryRoot(9, available)), seq = seq)
            copy.applyPage(page(upto = 17, libraries = listOf(shows(2, true)),
                items = listOf(
                    seriesItem(10).copy(rootId = 9),
                    episode(11, 10, 1, 1),
                    episode(12, 10, 1, 2),
                    episode(13, 10, 1, 3),
                    episode(14, 10, 1, 4).copy(available = false),
                ),
                state = listOf(
                    ChangedState(11, played = true, lastPlayedAt = 1, seq = 15),
                    ChangedState(13, positionMs = 40_000, lastPlayedAt = 3, seq = 16),
                    ChangedState(14, positionMs = 40_000, lastPlayedAt = 2, seq = 17),
                )))
            suspend fun checkRows(folderAvailable: Boolean) {
                val rows = copy.homeRows(0)
                assertEquals(listOf(13L to folderAvailable, 14L to false),
                    rows.continuing.map { it.card.id to it.available })
                assertEquals(listOf(12L to folderAvailable), rows.nextUp.map { it.card.id to it.available })
            }
            checkRows(true)
            copy.applyPage(page(since = 17, upto = 18, libraries = listOf(shows(18, false))))
            checkRows(false)
            copy.applyPage(page(since = 18, upto = 19, libraries = listOf(shows(19, true))))
            checkRows(true)
        }
    }

    @Test
    fun detailKeepsTheResumeEpisodeWhenItsFolderGoesAwayAndDropsRemovedIds() = runBlocking {
        newStore().open(7).use { copy ->
            val series = seriesItem(10)
            val first = episode(11, 10, 1, 1).copy(seasonId = 15)
            val second = episode(12, 10, 1, 2).copy(seasonId = 15)
            val special = episode(13, 10, 0, 3).copy(seasonId = 16)
            val extra = episode(14, 10, 1, null).copy(seasonId = 15)
            val shows = library(2, LibraryKind.SHOWS)
            copy.applyPage(page(upto = 20, libraries = listOf(shows, library(1)), items = listOf(
                movie(3), video(4), series, season(15, 10), season(16, 10).copy(season = 0),
                second, extra, special, first,
            ), state = listOf(
                ChangedState(11, positionMs = 4, lastPlayedAt = 5, seq = 17),
                ChangedState(12, positionMs = 5, lastPlayedAt = 5, seq = 18),
                ChangedState(13, positionMs = 6, lastPlayedAt = 6, seq = 19),
            )))
            suspend fun detail() = checkNotNull(copy.itemPage("instance-one", 10))
            assertEquals(listOf(11L, 12L, 14L, 13L), detail().episodes.map { it.id })
            assertEquals(13L, detail().resume?.id)
            assertEquals(2, detail().unplayed)
            assertEquals(3, detail().seasons.first().unplayed)
            assertEquals(ItemType.VIDEO, copy.itemPage("instance-one", 4)?.item?.card?.type)
            copy.applyPage(page(since = 20, upto = 21, libraries = listOf(
                shows.copy(roots = listOf(LibraryRoot(2, false)), seq = 21))))
            assertEquals(13L, detail().resume?.id)
            assertTrue(detail().episodes.none { it.available })
            copy.applyPage(page(since = 21, upto = 22, deleted = listOf(13, 3)))
            assertEquals(12L, detail().resume?.id)
            assertNull(copy.itemPage("instance-one", 3))
            copy.applyPage(page(since = 22, upto = 23, libraryIds = listOf(1)))
            assertNull(copy.itemPage("instance-one", 10))
            copy.reset("instance-one")
            assertNull(copy.itemPage("instance-one", 4))
        }
    }

    private fun details(id: Long, seq: Long = id, files: String = """{"id":70,"available":true}""") =
        """{"id":$id,"seq":$seq,"files":[$files],"match":{"state":"matched"},"later":"field"}"""
            .let { json.decodeFromString<ItemDetail>(it) to it }

    private suspend fun LocalCopy.keep(id: Long, seq: Long = id, files: String = """{"id":70,"available":true}""") =
        details(id, seq, files).let { (detail, body) -> saveDetail("instance-one", detail, body) }

    @Test
    fun detailsAreAskedForAgainWhenTheirCardMovesAndLeaveWithIt() = runBlocking {
        val store = newStore()
        store.open(7).use { copy ->
            copy.applyPage(page(upto = 15, libraries = listOf(library(1), library(2, LibraryKind.SHOWS)),
                items = listOf(movie(3), seriesItem(10), season(15, 10), episode(11, 10, 1, 1).copy(seasonId = 15))))
            suspend fun film() = checkNotNull(copy.itemPage("instance-one", 3))
            assertEquals(listOf(3L), film().stale)
            assertNull(film().kept?.detail)
            assertEquals(listOf(10L, 11L), copy.itemPage("instance-one", 10)?.stale)
            assertTrue(copy.keep(3))
            assertTrue(copy.keep(11))
            assertEquals(70L, film().kept?.detail?.files?.single()?.id)
            assertEquals(emptyList(), film().stale)
            assertEquals(listOf(10L), copy.itemPage("instance-one", 10)?.stale)
            assertEquals(11L, copy.itemPage("instance-one", 10)?.playing?.detail?.id)

            copy.applyPage(page(since = 15, upto = 21, items = listOf(movie(3, seq = 21))))
            assertEquals(listOf(3L), film().stale, "the card moved")
            assertEquals(70L, film().kept?.detail?.files?.single()?.id, "what was kept is drawn meanwhile")
            assertTrue(copy.keep(3, seq = 21))
            assertFalse(copy.keep(3, seq = 20), "a slower, older answer")
            assertEquals(emptyList(), film().stale)

            val (gone, body) = details(99)
            assertFalse(copy.saveDetail("instance-one", gone, body), "no such item here")
            val (late, lateBody) = details(3, seq = 22)
            assertFalse(copy.saveDetail("instance-two", late, lateBody), "an answer of another server")
        }
        store.open(7).use { copy ->
            assertEquals(70L, copy.detail("instance-one", 3)?.detail?.files?.single()?.id, "kept for the next start")
            copy.applyPage(page(since = 21, upto = 22, deleted = listOf(3)))
            assertNull(copy.detail("instance-one", 3))
            copy.applyPage(page(since = 22, upto = 23, items = listOf(movie(3, seq = 23))))
            assertNull(copy.detail("instance-one", 3)?.detail, "a deleted item's details do not come back with its id")
            copy.chooseVersion("instance-one", 11, 71)
            copy.savePerson("instance-one", KeptPerson(5, "Maren Ostrova"))
            copy.reset("instance-one")
            copy.applyPage(page(upto = 11, items = listOf(seriesItem(10), episode(11, 10, 1, 1))))
            assertEquals(KeptDetail(null, null, false), copy.detail("instance-one", 11), "an id may name something else now")
            assertNull(copy.person("instance-one", 5))
        }
    }

    @Test
    fun aDiskThatIsOrWasAwayAsksForTheDetailsAgain() = runBlocking {
        newStore().open(7).use { copy ->
            fun films(seq: Long, there: Boolean) = library(1, roots = listOf(LibraryRoot(1), LibraryRoot(2, there)), seq = seq)
            copy.applyPage(page(upto = 3, libraries = listOf(films(1, true)), items = listOf(movie(3))))
            copy.keep(3)
            suspend fun current() = copy.detail("instance-one", 3)?.current
            assertEquals(true, current())
            copy.applyPage(page(since = 3, upto = 4, libraries = listOf(films(4, false))))
            assertEquals(false, current(), "a version may be on the disk that went")
            copy.keep(3, files = """{"id":70,"available":false}""")
            copy.applyPage(page(since = 4, upto = 5, libraries = listOf(films(5, true))))
            assertEquals(false, current(), "it was away when this was kept")
            copy.keep(3)
            assertEquals(true, current())
        }
    }

    @Test
    fun theChosenVersionPlaysUntilItsDiskIsAway() = runBlocking {
        newStore().open(7).use { copy ->
            copy.applyPage(page(upto = 3, libraries = listOf(library(1)), items = listOf(movie(3))))
            fun files(there: Boolean) = """{"id":70,"part":1,"duration_ms":4},{"id":71,"part":2,"duration_ms":5},
                {"id":72,"label":"Festival cut","available":$there}"""
            copy.keep(3, files = files(true))
            suspend fun version() = copy.detail("instance-one", 3)!!.let { it.detail!!.version(it.chosen) }
            assertEquals(listOf(70L, 71L), version()?.files?.map { it.id })
            assertEquals(9L, version()?.runtimeMs)
            copy.chooseVersion("instance-one", 3, 72)
            assertEquals("Festival cut", version()?.label)
            copy.applyPage(page(since = 3, upto = 4, items = listOf(movie(3, seq = 4))))
            copy.keep(3, seq = 4, files = files(false))
            assertEquals("", version()?.label, "another version is there to play")
            copy.keep(3, seq = 4, files = """{"id":72,"label":"Festival cut","available":false}""")
            assertEquals("Festival cut", version()?.label)
        }
    }

    @Test
    fun aCopyFromBeforeDetailsKeepsItsRowsAndGainsThem() = runBlocking {
        val directory = Files.createTempDirectory("runnel-copies").toFile()
        FileCopyStore(directory).open(7).use {
            it.applyPage(page(upto = 3, libraries = listOf(library(1)), items = listOf(movie(3))))
        }
        androidx.sqlite.driver.bundled.BundledSQLiteDriver().open(File(directory, "user_7.db").path).use { db ->
            for (table in listOf("item_details", "version_choice", "people")) db.prepare("DROP TABLE $table").use { it.step() }
            for (index in listOf("items_collection", "items_added")) db.prepare("DROP INDEX $index").use { it.step() }
        }
        FileCopyStore(directory).open(7).use { copy ->
            assertEquals(3L, copy.state().seq)
            assertTrue(copy.keep(3))
            assertEquals(true, copy.detail("instance-one", 3)?.current)
        }
        androidx.sqlite.driver.bundled.BundledSQLiteDriver().open(File(directory, "user_7.db").path).use { db ->
            val indexes = db.prepare("SELECT name FROM sqlite_master WHERE type = 'index'").use { buildList { while (it.step()) add(it.getText(0)) } }
            assertTrue(indexes.containsAll(listOf("items_collection", "items_added")), "$indexes")
        }
    }

    @Test
    fun aCollectionListsItsFilmsInReleaseOrderAndNeedsTwo() = runBlocking {
        newStore().open(7).use { copy ->
            fun film(id: Long, title: String, date: String? = null, year: Int? = null) =
                movie(id, title = title).copy(collectionId = 9, date = date, year = year)
            copy.applyPage(page(upto = 9, libraries = listOf(library(1)), items = listOf(
                collection(9), film(1, "Undated"), film(2, "Second", year = 2021), film(3, "Third", date = "2021-02-01"),
                film(4, "First", date = "2019-05-05"), movie(5),
            ), state = listOf(ChangedState(4, played = true, seq = 6))))
            suspend fun page(id: Long) = checkNotNull(copy.itemPage("instance-one", id))
            assertEquals(listOf(4L, 2L, 3L, 1L), page(9).films.map { it.card.id })
            assertEquals(2L, page(9).nextFilm?.card?.id)
            assertFalse(page(9).played)
            assertEquals(9L, page(2).collection?.card?.id)
            assertEquals(4, page(2).films.size)
            assertNull(page(5).collection)
            copy.applyPage(page(since = 9, upto = 10, deleted = listOf(1, 2, 3)))
            assertNull(page(4).collection, "one film is no collection, even before the server says it went")
            assertEquals(emptyList(), page(4).films)
            assertTrue(page(9).played)
        }
    }

    @Test
    fun aPersonsPageHasTodaysCardsAndNothingOfAHiddenLibrary() = runBlocking {
        newStore().open(7).use { copy ->
            copy.applyPage(page(upto = 15, libraries = listOf(library(1), library(2, LibraryKind.SHOWS)),
                items = listOf(movie(3), seriesItem(10, counts = CardCounts(episodes = 2)), season(15, 10),
                    episode(11, 10, 1, 1), episode(12, 10, 1, 2), episode(13, 10, 0, 1)),
                state = listOf(ChangedState(11, played = true, seq = 14))))
            val image = CardImage("0123456789abcdef0123456789abcdef", listOf(240, 420))
            copy.savePerson("instance-one", KeptPerson(5, "Maren Ostrova", "Acting", image,
                listOf(KeptTitle(10, "Edda", 12), KeptTitle(404, "Gone"), KeptTitle(3, "Ida"))))
            val person = checkNotNull(copy.person("instance-one", 5))
            assertEquals(image, person.image)
            assertEquals(listOf(10L to "Edda", 3L to "Ida"), person.titles.map { it.item.card.id to it.role })
            assertEquals(1, person.titles.first().item.unplayed)
            assertEquals(2, person.titles.first().item.left, "the special too")
            assertFalse(person.titles.first().item.played)
            assertNull(copy.person("instance-two", 5))
            copy.applyPage(page(since = 15, upto = 16, libraryIds = listOf(1)))
            assertNull(copy.person("instance-one", 5), "the name may be known only from the hidden library")
        }
    }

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
        seq: Long = id,
    ): ChangedLibrary = ChangedLibrary(id = id, name = "Library $id", kind = kind, roots = roots, seq = seq)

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
                    total = SyncTotal(3),
                    libraries = listOf(library(1), library(2, LibraryKind.SHOWS)),
                    items = listOf(
                        movie(
                            1,
                            seq = 9,
                            genres = listOf("Drama", "Family"),
                            images = mapOf("poster" to CardImage("key-one", listOf(342, 500), 0.667, "#22313f")),
                        ),
                        movie(2, seq = 10, title = "Zeta"),
                        seriesItem(20, libraryId = 2, seq = 8),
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
            assertEquals(3, state.totalItems)
            assertEquals(3, state.itemCount)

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
                        seriesItem(377, libraryId = 2, seq = 25),
                        episode(4812, seriesId = 377, season = 1, episode = 6, seq = 26),
                    ),
                )
            )
            val joined = copy.snapshot()
            assertEquals(512, joined.state.single { it.itemId == 4812L }.positionMs)
            assertEquals(66, joined.list.single { it.itemId == 5031L }.listedAt)
            assertEquals(SubMode.AUTO, joined.prefs.single { it.seriesId == 377L }.subMode)
            assertEquals(3, joined.items.size)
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
                    state = listOf(ChangedState(itemId = 1, positionMs = 0, played = true, seq = 40)),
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
            // Mid-sync, a state row for an item not seen yet waits until the final page.
            copy.applyPage(
                page(
                    since = 10,
                    upto = 15,
                    latest = 20,
                    state = listOf(ChangedState(itemId = 99, positionMs = 1, seq = 15)),
                    libraryIds = listOf(1),
                )
            )
            val mid = copy.snapshot()
            assertEquals(listOf(1L), mid.libraries.map { it.id })
            assertEquals(listOf(1L), mid.items.map { it.card.id })
            assertEquals(listOf(99L), mid.state.map { it.itemId })
            assertEquals(listOf(1L), mid.list.map { it.itemId })
            assertTrue(mid.prefs.isEmpty())

            // On the final page, item 99 never arrived, so its unmatched state row is reconciled.
            copy.applyPage(page(since = 15, upto = 20, latest = 20, libraryIds = listOf(1)))
            val after = copy.snapshot()
            assertTrue(after.state.isEmpty())
            assertEquals(listOf(1L), after.list.map { it.itemId })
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
                    items = listOf(seriesItem(377, seq = 10, counts = CardCounts(episodes = 1, seasons = 1))),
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
                    seriesItem(377, seq = 10, counts = CardCounts(episodes = 1, seasons = 1)),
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
        val decoded = decodeChangesPage(
            """{"instance_id":"i","epoch":"e","since":0,"upto":1,"latest":1,"reset":false,"tomorrow":true,
                "items":[{"id":1,"type":"reel","library_id":1,"title":"X","sort_title":"x","available":true,"added_at":1,"seq":1,"hue":9}],
                "state":[],"list":[],"deleted":[],
                "libraries":[{"id":1,"name":"L","kind":"strange","new_on_home":true,"roots":[],"seq":1}],
                "prefs":[{"series_id":5,"sub_mode":"chatter","seq":1}],"library_ids":[1]}"""
        )
        assertEquals(ItemType.OTHER, decoded.items.single().type)
        assertEquals(LibraryKind.OTHER, decoded.libraries.single().kind)
        assertEquals(SubMode.OTHER, decoded.prefs.single().subMode)

        // A null sub_mode still means reset, and known values keep their names.
        val known = decodeChangesPage(
            """{"instance_id":"i","epoch":"e","since":0,"upto":2,"latest":2,"reset":false,
                "items":[],"state":[],"list":[],"deleted":[],"libraries":[],"library_ids":[1],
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

    @Test
    fun interruptedIncrementalSyncPreservesCopyReadinessUntilGenuineReset() = runBlocking {
        val dir = Files.createTempDirectory("runnel-copies").toFile()
        val path = File(dir, "user_7.db").path
        LocalCopy(path, 7).use { copy ->
            // Interrupted initial sync remains incomplete.
            copy.applyPage(
                page(
                    since = 0, upto = 2, latest = 6,
                    libraries = listOf(library(1)), libraryIds = listOf(1),
                    items = listOf(movie(1, seq = 2)),
                )
            )
            assertFalse(copy.state().completed)

            // Finishing initial sync marks the copy ready.
            copy.applyPage(
                page(
                    since = 2, upto = 6, latest = 6,
                    libraryIds = listOf(1),
                    items = listOf(movie(2, seq = 6)),
                )
            )
            assertTrue(copy.state().completed)

            // Intermediate incremental page must keep the copy ready while advancing cursor.
            val mid = copy.applyPage(
                page(
                    since = 6, upto = 8, latest = 12,
                    libraryIds = listOf(1),
                    items = listOf(movie(3, seq = 8)),
                )
            )
            assertTrue(mid.completed, "an already-completed copy must stay usable mid-incremental-sync")
            assertEquals(8L, mid.seq)
        }

        // Reopen (cold launch offline): copy is still usable and cursor preserved.
        LocalCopy(path, 7).use { reopened ->
            val state = reopened.state()
            assertTrue(state.completed, "offline cold launch must still see the copy as ready")
            assertEquals(8L, state.seq)
            assertEquals(3, reopened.libraries().single().items)

            // A genuine reset clears readiness.
            reopened.reset("instance-one")
            assertFalse(reopened.state().completed)
            assertEquals(0L, reopened.state().seq)
        }
    }

    @Test
    fun unmatchedPersonalRowsSurvivePagingButAreReconciledOnFinalPageAfterLibraryDeletion() = runBlocking {
        val dir = Files.createTempDirectory("runnel-copies").toFile()
        val maintainedPath = File(dir, "maintained.db").path
        val freshPath = File(dir, "fresh.db").path

        // 1. Out-of-order delivery, cancellation/reopen before item arrives, then item arrives -> survives.
        LocalCopy(maintainedPath, 7).use { copy ->
            copy.applyPage(
                page(
                    since = 0, upto = 2, latest = 4,
                    libraries = listOf(library(1), library(2, LibraryKind.SHOWS)),
                    libraryIds = listOf(1, 2),
                    items = listOf(movie(1, libraryId = 1, seq = 1), seriesItem(10, libraryId = 1, seq = 1)),
                    state = listOf(
                        ChangedState(itemId = 1, played = true, seq = 1),
                        ChangedState(itemId = 201, positionMs = 500, seq = 2), // library 2 item not arrived yet
                    ),
                    list = listOf(
                        ChangedListing(itemId = 1, listedAt = 100, seq = 1),
                        ChangedListing(itemId = 202, listedAt = 200, seq = 2), // library 2 item not arrived yet
                    ),
                    prefs = listOf(
                        ChangedPrefs(seriesId = 10, subMode = SubMode.ON, seq = 1),
                        ChangedPrefs(seriesId = 203, subMode = SubMode.AUTO, seq = 2), // library 2 series not arrived yet
                    ),
                )
            )
            // Mid-sync: all early personal rows survive.
            val mid = copy.snapshot()
            assertEquals(listOf(1L, 201L), mid.state.map { it.itemId })
            assertEquals(listOf(1L, 202L), mid.list.map { it.itemId })
            assertEquals(listOf(10L, 203L), mid.prefs.map { it.seriesId })
        }

        // Reopen (cancelled mid-sync), then library 2 is deleted before items 201/202/203 ever arrive!
        val maintained = LocalCopy(maintainedPath, 7).use { copy ->
            copy.applyPage(
                page(
                    since = 2, upto = 4, latest = 4,
                    libraryIds = listOf(1),
                )
            )
            copy.snapshot()
        }

        val fresh = LocalCopy(freshPath, 7).use { copy ->
            copy.applyPage(
                page(
                    since = 0, upto = 4, latest = 4,
                    libraries = listOf(library(1)),
                    libraryIds = listOf(1),
                    items = listOf(movie(1, libraryId = 1, seq = 1), seriesItem(10, libraryId = 1, seq = 1)),
                    state = listOf(ChangedState(itemId = 1, played = true, seq = 1)),
                    list = listOf(ChangedListing(itemId = 1, listedAt = 100, seq = 1)),
                    prefs = listOf(ChangedPrefs(seriesId = 10, subMode = SubMode.ON, seq = 1)),
                )
            )
            copy.snapshot()
        }

        assertEquals(listOf(1L), maintained.state.map { it.itemId })
        assertEquals(listOf(1L), maintained.list.map { it.itemId })
        assertEquals(listOf(10L), maintained.prefs.map { it.seriesId })
        assertEquals(fresh.libraries, maintained.libraries)
        assertEquals(fresh.items, maintained.items)
        assertEquals(fresh.state, maintained.state)
        assertEquals(fresh.list, maintained.list)
        assertEquals(fresh.prefs, maintained.prefs)
    }

    @Test
    fun unchangedLibraryMembershipAvoidsRepeatedCleanupScansAndRemovalUsesIndexes() = runBlocking {
        val dir = Files.createTempDirectory("runnel-copies").toFile()
        val path = File(dir, "perf.db").path
        val recordedSql = mutableListOf<String>()
        val baseDriver = androidx.sqlite.driver.bundled.BundledSQLiteDriver()
        val spyDriver = object : androidx.sqlite.SQLiteDriver {
            override fun open(fileName: String): androidx.sqlite.SQLiteConnection {
                val delegate = baseDriver.open(fileName)
                return object : androidx.sqlite.SQLiteConnection by delegate {
                    override fun prepare(sql: String): androidx.sqlite.SQLiteStatement {
                        recordedSql += sql
                        return delegate.prepare(sql)
                    }
                }
            }
        }

        LocalCopy(path, 7, spyDriver).use { copy ->
            // Page 1: items for library 2 arrive BEFORE library 2's metadata.
            copy.applyPage(
                page(
                    since = 0, upto = 100, latest = 400,
                    libraries = listOf(library(1)),
                    libraryIds = listOf(1, 2),
                    items = (1..100).map { i ->
                        movie(i.toLong(), libraryId = if (i <= 50) 1L else 2L, seq = i.toLong())
                    },
                )
            )
            // Page 2: unchanged membership [1, 2], library 2 metadata arrives late.
            recordedSql.clear()
            copy.applyPage(
                page(
                    since = 100, upto = 200, latest = 400,
                    libraries = listOf(library(2, seq = 150)),
                    libraryIds = listOf(1, 2),
                    items = (101..200).map { i ->
                        movie(i.toLong(), libraryId = if (i <= 150) 1L else 2L, seq = i.toLong())
                    },
                )
            )
            // Only applyLibraries updated library 2's roots; zero cleanup scans of items/libraries/NOT IN.
            val cleanupDeletes = recordedSql.filter {
                it.startsWith("DELETE FROM items") || it.startsWith("DELETE FROM libraries") ||
                    it.contains("NOT IN") || it.contains("SELECT id FROM items")
            }
            assertTrue(
                cleanupDeletes.isEmpty(),
                "unchanged membership must not run library cleanup deletes, ran: $cleanupDeletes",
            )
            assertEquals(listOf(1L, 2L), copy.libraries().map { it.id })
            assertEquals(200, copy.state().itemCount)

            // Page 3: unchanged membership with no library updates -> zero library-cleanup DELETEs at all.
            recordedSql.clear()
            copy.applyPage(
                page(
                    since = 200, upto = 300, latest = 400,
                    libraryIds = listOf(1, 2),
                    items = (201..300).map { i ->
                        movie(i.toLong(), libraryId = if (i <= 250) 1L else 2L, seq = i.toLong())
                    },
                )
            )
            assertTrue(
                recordedSql.none {
                    it.startsWith("DELETE FROM items") || it.startsWith("DELETE FROM libraries") ||
                        it.startsWith("DELETE FROM library_roots") || it.contains("NOT IN")
                },
                "unchanged page must perform zero cleanup scans: $recordedSql",
            )

            // Rollback test: failed page attempting to drop library 2 must roll back both rows and tracked library_ids.
            assertFailsWith<RuntimeException> {
                copy.applyPage(
                    page(
                        since = 300, upto = 350, latest = 400,
                        libraryIds = listOf(1),
                        items = listOf(movie(999, libraryId = 1, seq = 350, genres = listOf("Dup", "Dup"))),
                    )
                )
            }
            assertEquals(listOf(1L, 2L), copy.libraries().map { it.id })
            assertEquals(300, copy.state().itemCount)
        }

        // Restart test: reopened copy remembers library_ids [1, 2] without rescanning, and targeted removal uses indexes.
        LocalCopy(path, 7, spyDriver).use { reopened ->
            recordedSql.clear()
            reopened.applyPage(
                page(
                    since = 300, upto = 320, latest = 400,
                    libraryIds = listOf(1, 2),
                )
            )
            assertTrue(
                recordedSql.none { it.startsWith("DELETE FROM") },
                "restarted copy with unchanged membership should execute zero deletes: $recordedSql",
            )

            // Now remove library 2 -> targeted indexed delete (no NOT IN).
            recordedSql.clear()
            reopened.applyPage(
                page(
                    since = 320, upto = 360, latest = 400,
                    libraryIds = listOf(1),
                )
            )
            assertTrue(recordedSql.none { it.contains("NOT IN") }, "removal must target removed library ids: $recordedSql")
            assertEquals(listOf(1L), reopened.libraries().map { it.id })
            assertEquals(150, reopened.state().itemCount)

            // Empty membership wipes remaining data cleanly.
            reopened.applyPage(
                page(
                    since = 360, upto = 400, latest = 400,
                    libraryIds = emptyList(),
                )
            )
            assertTrue(reopened.libraries().isEmpty())
            assertEquals(0, reopened.state().itemCount)
            assertTrue(reopened.state().completed)
        }

        // Deterministic EXPLAIN QUERY PLAN verification on a populated database: no full table SCAN on items.
        val planPath = File(dir, "plan.db").path
        LocalCopy(planPath, 7, baseDriver).use { copy ->
            copy.applyPage(
                page(
                    since = 0, upto = 500, latest = 500,
                    libraries = listOf(library(1), library(2)),
                    libraryIds = listOf(1, 2),
                    items = (1..500).map { i ->
                        movie(i.toLong(), libraryId = if (i <= 250) 1L else 2L, seq = i.toLong(), genres = listOf("Drama"))
                    },
                )
            )
        }
        baseDriver.open(planPath).use { conn ->
            val queries = listOf(
                "DELETE FROM item_genres WHERE item_id IN (SELECT id FROM items WHERE library_id = 2)",
                "DELETE FROM item_images WHERE item_id IN (SELECT id FROM items WHERE library_id = 2)",
                "DELETE FROM item_state WHERE item_id IN (SELECT id FROM items WHERE library_id = 2)",
                "DELETE FROM item_list WHERE item_id IN (SELECT id FROM items WHERE library_id = 2)",
                "DELETE FROM series_prefs WHERE series_id IN (SELECT id FROM items WHERE library_id = 2)",
                "DELETE FROM items WHERE library_id = 2",
                "DELETE FROM library_roots WHERE library_id = 2",
                "DELETE FROM libraries WHERE id = 2",
            )
            for (sql in queries) {
                val plans = mutableListOf<String>()
                conn.prepare("EXPLAIN QUERY PLAN $sql").use { stmt ->
                    while (stmt.step()) plans += stmt.getText(3)
                }
                assertTrue(
                    plans.none { it.startsWith("SCAN items") && !it.contains("COVERING INDEX") },
                    "expected indexed search for [$sql], got plans: $plans",
                )
                assertTrue(
                    plans.any { it.contains("SEARCH") },
                    "expected SEARCH in query plan for [$sql], got plans: $plans",
                )
            }
        }
    }

    @Test
    fun outOfOrderPersonalRowsSurviveCancellationAndResumeWhenItemsArrive() = runBlocking {
        val dir = Files.createTempDirectory("runnel-copies").toFile()
        val resumedPath = File(dir, "resumed.db").path
        val freshPath = File(dir, "fresh.db").path

        // Page 1 delivers all three dependent row types before their items arrive, then closes (cancel).
        LocalCopy(resumedPath, 7).use { copy ->
            copy.applyPage(
                page(
                    since = 0, upto = 2, latest = 4,
                    libraries = listOf(library(1), library(2, LibraryKind.SHOWS)),
                    libraryIds = listOf(1, 2),
                    state = listOf(ChangedState(itemId = 101, positionMs = 4200, seq = 1)),
                    list = listOf(ChangedListing(itemId = 102, listedAt = 777, seq = 1)),
                    prefs = listOf(ChangedPrefs(seriesId = 103, subLang = "eng", subMode = SubMode.AUTO, seq = 2)),
                )
            )
            val mid = copy.snapshot()
            assertEquals(listOf(101L), mid.state.map { it.itemId })
            assertEquals(listOf(102L), mid.list.map { it.itemId })
            assertEquals(listOf(103L), mid.prefs.map { it.seriesId })
        }

        // Reopen and resume: items arrive on final page -> all three dependent rows survive.
        val resumed = LocalCopy(resumedPath, 7).use { copy ->
            copy.applyPage(
                page(
                    since = 2, upto = 4, latest = 4,
                    libraryIds = listOf(1, 2),
                    items = listOf(
                        movie(101, libraryId = 1, seq = 3),
                        movie(102, libraryId = 1, seq = 3),
                        seriesItem(103, libraryId = 2, seq = 4),
                    ),
                )
            )
            copy.snapshot()
        }

        val fresh = LocalCopy(freshPath, 7).use { copy ->
            copy.applyPage(
                page(
                    since = 0, upto = 4, latest = 4,
                    libraries = listOf(library(1), library(2, LibraryKind.SHOWS)),
                    libraryIds = listOf(1, 2),
                    items = listOf(
                        movie(101, libraryId = 1, seq = 3),
                        movie(102, libraryId = 1, seq = 3),
                        seriesItem(103, libraryId = 2, seq = 4),
                    ),
                    state = listOf(ChangedState(itemId = 101, positionMs = 4200, seq = 1)),
                    list = listOf(ChangedListing(itemId = 102, listedAt = 777, seq = 1)),
                    prefs = listOf(ChangedPrefs(seriesId = 103, subLang = "eng", subMode = SubMode.AUTO, seq = 2)),
                )
            )
            copy.snapshot()
        }

        assertEquals(fresh.libraries, resumed.libraries)
        assertEquals(fresh.items, resumed.items)
        assertEquals(fresh.state, resumed.state)
        assertEquals(fresh.list, resumed.list)
        assertEquals(fresh.prefs, resumed.prefs)
    }

    @Test
    fun corruptDatabaseFileClosesConnectionAndDoesNotLeakRawSqliteException() = runBlocking {
        val dir = Files.createTempDirectory("runnel-copies").toFile()
        val damaged = File(dir, "user_7.db")
        damaged.writeBytes("this is definitely not a valid sqlite database file!".repeat(128).encodeToByteArray())

        val base = androidx.sqlite.driver.bundled.BundledSQLiteDriver()
        var opened = 0
        var closed = 0
        val trackingDriver = object : androidx.sqlite.SQLiteDriver {
            override fun open(fileName: String): androidx.sqlite.SQLiteConnection {
                opened++
                val delegate = base.open(fileName)
                return object : androidx.sqlite.SQLiteConnection by delegate {
                    override fun close() {
                        closed++
                        delegate.close()
                    }
                }
            }
        }

        val thrown = assertFailsWith<CopyStorageException> { LocalCopy(damaged.path, 7, trackingDriver) }
        assertEquals(CopyStorageFailure.CORRUPT, thrown.kind)
        assertEquals(opened, closed, "failed LocalCopy init must close its SQLite connection handle")
        assertNull(thrown.cause)
    }

    @Test
    fun fullDatabaseFailurePreservesCommittedCheckpointWithoutRawSqliteException() = runBlocking {
        val dir = Files.createTempDirectory("runnel-copies").toFile()
        val path = File(dir, "user_7.db").path
        val base = androidx.sqlite.driver.bundled.BundledSQLiteDriver()

        // Seed a completed checkpoint first.
        LocalCopy(path, 7, base).use { copy ->
            copy.applyPage(
                page(
                    since = 0, upto = 10, latest = 10,
                    libraries = listOf(library(1)), libraryIds = listOf(1),
                    items = listOf(movie(1, libraryId = 1, seq = 10)),
                )
            )
            assertTrue(copy.state().completed)
        }

        // Open with a driver that caps max_page_count so a large write triggers real SQLITE_FULL (13).
        val cappedDriver = object : androidx.sqlite.SQLiteDriver {
            override fun open(fileName: String): androidx.sqlite.SQLiteConnection {
                val conn = base.open(fileName)
                conn.prepare("PRAGMA page_count").use { stmt ->
                    check(stmt.step())
                    val currentPages = stmt.getLong(0)
                    conn.prepare("PRAGMA max_page_count = ${currentPages + 1}").use { it.step() }
                }
                return conn
            }
        }

        val bigOverview = "x".repeat(4096)
        val bigItems = (2L..40L).map { id ->
            movie(id, libraryId = 1, seq = 10 + id).copy(overview = bigOverview)
        }
        LocalCopy(path, 7, cappedDriver).use { copy ->
            val thrown = assertFailsWith<CopyStorageException> {
                copy.applyPage(
                    page(
                        since = 10, upto = 50, latest = 50,
                        libraryIds = listOf(1),
                        items = bigItems,
                    )
                )
            }
            assertEquals(CopyStorageFailure.FULL, thrown.kind)
            assertNull(thrown.cause)
        }

        // Without the cap (disk space freed), the previous committed checkpoint is intact.
        LocalCopy(path, 7, base).use { reopened ->
            val state = reopened.state()
            assertTrue(state.completed)
            assertEquals(10L, state.seq)
            assertEquals(1, state.itemCount)
        }
    }

    @Test
    fun removeAllCleansJournalAndOrphanedSideFiles() = runBlocking {
        val dir = Files.createTempDirectory("runnel-copies").toFile()
        val store = FileCopyStore(dir)
        File(dir, "user_7.db").writeText("x")
        File(dir, "user_7.db-journal").writeText("j")
        // Orphaned WAL/SHM left behind if the main .db file was already removed before a crash.
        File(dir, "user_9.db-wal").writeText("w")
        File(dir, "user_9.db-shm").writeText("s")
        File(dir, "user_9.db-journal").writeText("j")

        store.removeAll()
        for (name in listOf("user_7.db", "user_7.db-journal", "user_9.db-wal", "user_9.db-shm", "user_9.db-journal")) {
            assertFalse(File(dir, name).exists(), "$name should have been removed")
        }
    }

    @Test
    fun rejectedMalformedChangePagesLeaveCompleteCopySnapshotAndMetadataUntouched() = runBlocking {
        newStore().open(7).use { copy ->
            // Seed a rich committed copy at seq=10, including a contextual parent series (id=11) at seq=15.
            copy.applyPage(
                page(
                    since = 0,
                    upto = 10,
                    latest = 20,
                    libraries = listOf(library(1), library(2, LibraryKind.SHOWS)),
                    libraryIds = listOf(1, 2),
                    items = listOf(
                        movie(
                            1,
                            libraryId = 1,
                            seq = 9,
                            title = "Committed Film",
                            genres = listOf("Drama"),
                            images = mapOf("poster" to CardImage("poster-1", listOf(500), 0.67, "#112233")),
                        ),
                        seriesItem(10, libraryId = 2, seq = 8),
                        seriesItem(11, libraryId = 2, seq = 15, counts = CardCounts(episodes = 3, seasons = 1)),
                        season(21, seriesId = 11, libraryId = 2, seq = 14),
                        episode(31, seriesId = 11, season = 1, episode = 1, libraryId = 2, seq = 10).copy(seasonId = 21),
                    ),
                    state = listOf(ChangedState(itemId = 1, positionMs = 9_000, played = true, playCount = 3, lastPlayedAt = 900, fileId = 44, seq = 10)),
                    list = listOf(ChangedListing(itemId = 1, listedAt = 5_000, seq = 10)),
                    prefs = listOf(ChangedPrefs(seriesId = 10, audioLang = "jpn", subLang = "eng", subMode = SubMode.ON, seq = 10)),
                )
            )
            val before = copy.snapshot()

            val malformedPages = listOf(
                // Stale state row (seq <= since) trying to overwrite committed played state while advancing cursor.
                "stale state seq < since" to page(
                    since = 10, upto = 12, latest = 20,
                    state = listOf(ChangedState(itemId = 1, positionMs = 100, played = false, playCount = 0, seq = 9)),
                ),
                "stale state seq == since" to page(
                    since = 10, upto = 12, latest = 20,
                    state = listOf(ChangedState(itemId = 1, positionMs = 100, played = false, playCount = 0, seq = 10)),
                ),
                "future state seq > upto" to page(
                    since = 10, upto = 12, latest = 20,
                    state = listOf(ChangedState(itemId = 1, positionMs = 100, played = false, playCount = 0, seq = 13)),
                ),
                // Stale list upsert and stale list removal (listedAt = null), plus future list.
                "stale list upsert" to page(
                    since = 10, upto = 12, latest = 20,
                    list = listOf(ChangedListing(itemId = 1, listedAt = 1, seq = 8)),
                ),
                "stale list removal" to page(
                    since = 10, upto = 12, latest = 20,
                    list = listOf(ChangedListing(itemId = 1, listedAt = null, seq = 8)),
                ),
                "future list seq > upto" to page(
                    since = 10, upto = 12, latest = 20,
                    list = listOf(ChangedListing(itemId = 1, listedAt = null, seq = 13)),
                ),
                // Stale prefs upsert and stale prefs reset (subMode = null), plus future prefs.
                "stale prefs upsert" to page(
                    since = 10, upto = 12, latest = 20,
                    prefs = listOf(ChangedPrefs(seriesId = 10, audioLang = "fra", subMode = SubMode.OFF, seq = 8)),
                ),
                "stale prefs reset" to page(
                    since = 10, upto = 12, latest = 20,
                    prefs = listOf(ChangedPrefs(seriesId = 10, subMode = null, seq = 8)),
                ),
                "future prefs seq > upto" to page(
                    since = 10, upto = 12, latest = 20,
                    prefs = listOf(ChangedPrefs(seriesId = 10, subMode = null, seq = 13)),
                ),
                // Stale and future library rows.
                "stale library" to page(
                    since = 10, upto = 12, latest = 20,
                    libraries = listOf(ChangedLibrary(id = 1, name = "Old Films", kind = LibraryKind.MOVIES, roots = emptyList(), seq = 5)),
                ),
                "future library" to page(
                    since = 10, upto = 12, latest = 20,
                    libraries = listOf(ChangedLibrary(id = 1, name = "Future Films", kind = LibraryKind.MOVIES, roots = emptyList(), seq = 13)),
                ),
                // Stale item, future movie, unreferenced future series/season, and contextual parent > latest.
                "stale movie" to page(
                    since = 10, upto = 12, latest = 20,
                    items = listOf(movie(1, libraryId = 1, seq = 8, title = "Stale Film")),
                ),
                "future movie" to page(
                    since = 10, upto = 12, latest = 20,
                    items = listOf(movie(1, libraryId = 1, seq = 13, title = "Future Film")),
                ),
                "unreferenced future series" to page(
                    since = 10, upto = 12, latest = 20,
                    items = listOf(seriesItem(10, libraryId = 2, seq = 13)),
                ),
                "unreferenced future season" to page(
                    since = 10, upto = 12, latest = 20,
                    items = listOf(season(21, seriesId = 11, libraryId = 2, seq = 13)),
                ),
                "contextual parent above latest" to page(
                    since = 10, upto = 12, latest = 20,
                    items = listOf(
                        seriesItem(11, libraryId = 2, seq = 21),
                        episode(32, seriesId = 11, season = 1, episode = 2, libraryId = 2, seq = 12).copy(seasonId = 21),
                    ),
                ),
                // Contextual parent already committed at seq=15 cannot be overwritten by an older seq=12 row.
                "older seq overwriting contextual parent" to page(
                    since = 10, upto = 12, latest = 20,
                    items = listOf(seriesItem(11, libraryId = 2, seq = 12, counts = CardCounts(episodes = 1, seasons = 1))),
                ),
                // Non-empty deleted on an empty sequence window (since == upto).
                "deleted on empty window" to page(
                    since = 10, upto = 10, latest = 20,
                    deleted = listOf(1),
                ),
                // Page whose since does not match copy_meta.seq (rewinding or skipping).
                "rewound since" to page(
                    since = 5, upto = 12, latest = 20,
                    state = listOf(ChangedState(itemId = 1, positionMs = 100, played = false, playCount = 0, seq = 6)),
                ),
                "skipped since" to page(
                    since = 12, upto = 15, latest = 20,
                    items = listOf(movie(99, libraryId = 1, seq = 13)),
                ),
                // Duplicate primary ids in one page.
                "duplicate state id" to page(
                    since = 10, upto = 12, latest = 20,
                    state = listOf(
                        ChangedState(itemId = 1, positionMs = 9999, played = true, playCount = 4, seq = 12),
                        ChangedState(itemId = 1, positionMs = 0, played = false, playCount = 0, seq = 11),
                    ),
                ),
                // Contradictory reset page with data passed directly to applyPage.
                "contradictory reset" to ChangesPage(
                    instanceId = "instance-one",
                    epoch = "epoch-two",
                    since = 10,
                    upto = 10,
                    latest = 20,
                    reset = true,
                    state = listOf(ChangedState(itemId = 1, positionMs = 0, played = false, playCount = 0, seq = 11)),
                    libraryIds = listOf(1, 2),
                ),
            )

            for ((label, bad) in malformedPages) {
                assertFailsWith<ApiError.InvalidResponse>("expected InvalidResponse for: $label") {
                    copy.applyPage(bad)
                }
                assertEquals(before, copy.snapshot(), "complete copy snapshot and metadata must be unchanged after: $label")
            }

            // A valid next page still applies cleanly, including contextual parents arriving again at their own seq.
            val applied = copy.applyPage(
                page(
                    since = 10,
                    upto = 20,
                    latest = 20,
                    libraryIds = listOf(1, 2),
                    items = listOf(
                        seriesItem(11, libraryId = 2, seq = 15, counts = CardCounts(episodes = 3, seasons = 1)),
                        season(21, seriesId = 11, libraryId = 2, seq = 14),
                    ),
                    state = listOf(ChangedState(itemId = 1, positionMs = 12_000, played = true, playCount = 4, lastPlayedAt = 950, fileId = 44, seq = 18)),
                )
            )
            assertEquals(20L, applied.seq)
            assertTrue(applied.completed)
            assertEquals(12_000L, copy.snapshot().state.single { it.itemId == 1L }.positionMs)
        }
    }
}
