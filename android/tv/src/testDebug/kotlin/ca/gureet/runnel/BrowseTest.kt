// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel

import android.view.KeyEvent
import androidx.compose.runtime.*
import androidx.compose.ui.test.*
import ca.gureet.runnel.core.*
import kotlinx.coroutines.CompletableDeferred
import org.junit.Assert.*
import org.junit.Test

/** Search with its keyboard, genres and My list, driven with the remote's keys. */
@OptIn(ExperimentalTestApi::class)
class BrowseTest : TvTest() {
    private val person = User(1, "Iris", false)
    private val colors = listOf("#1f2556", "#853e55", "#245e6c", "#3f5064", "#276652", "#4a2652")
    private fun card(id: Long, title: String, year: Int?, series: Boolean = false, library: Long = if (series) 2 else 1) = HomeCard(
        ItemCard(id, if (series) ItemType.SERIES else ItemType.MOVIE, library, title = title, year = year,
            counts = if (series) CardCounts(12, 2) else null, seq = id,
            images = mapOf("poster" to CardImage("placeholder", listOf(300), color = colors[(id % colors.size).toInt()]))),
        listedAt = id, unplayed = if (series) 3 else null, left = if (series) 3 else null)
    private val lantern = card(20, "Harbor Lantern", 2021, series = true)
    private val films = listOf("The Long Quay" to 2017, "Kettle Island" to 2022, "Orchard of Glass" to 2021, "Moth Meridian" to 2015,
        "A Map for Rain" to 2019, "Northbound Lanterns" to 2014, "Saltglass" to 2012, "Low Orbit Lullaby" to 2018)
        .mapIndexed { i, (title, year) -> card(i + 1L, title, year) }
    private val all = films.take(3) + lantern + films.drop(3)

    private val answers = mutableMapOf("lan" to SearchResults(listOf(lantern, films[5], films[1], films[7], films[2])), "xqz" to SearchResults(emptyList()))
    private val asked = mutableListOf<String>()
    private var gate: CompletableDeferred<Unit>? = null
    private var reached = true
    private val genres = listOf("Drama" to listOf(1L, 2L), "Comedy" to listOf(1L), "Adventure" to listOf(1L), "Animation" to listOf(2L),
        "Mystery" to listOf(1L), "Science fiction" to listOf(1L), "Family" to listOf(1L, 2L), "Romance" to listOf(1L), "Documentary" to listOf(1L))
        .mapIndexed { i, (name, libraries) -> Genre(name, 412 - i * 37, libraries) }
    private val browse = object : Browse {
        override suspend fun search(text: String): SearchResults? {
            asked.add(text)
            gate?.await()
            return if (reached) answers[text] ?: SearchResults(all.filter { text in it.card.title.lowercase() }) else null
        }
        override suspend fun genres() = genres
    }
    private val grids = mutableListOf<GridQuery>()
    private var listed by mutableStateOf(all)
    private var revision by mutableIntStateOf(0)
    private var genreTotal = 9
    private fun grid(query: GridQuery, index: Int, anchor: Long?): GridPage {
        grids.add(query)
        val cards = when {
            query.listed -> listed.filter { query.type == null || it.card.type == query.type }
                .let { if (query.sort == LibrarySort.TITLE) it.sortedBy { card -> card.card.title } else it }
            query.libraryId == 2L -> listOf(lantern)
            else -> List(genreTotal) { films[it % films.size].let { film -> film.copy(card = film.card.copy(id = it + 1L)) } }
        }
        val at = cards.indexOfFirst { it.card.id == anchor }.takeIf { it >= 0 } ?: index.coerceIn(0, maxOf(0, cards.lastIndex))
        val offset = maxOf(0, at / 6 - 1) * 6
        return GridPage(cards.size, offset, at, cards.drop(offset).take(24))
    }
    private val changes = mutableListOf<PageChange>()
    private var home by mutableStateOf(Home(person, listOf(person), "TV",
        Destination("Juniper", "http://192.0.2.10:8610", "1", "one"),
        listOf(LocalLibrary(1, "Films", LibraryKind.MOVIES, true, 8, 1, emptyList()),
            LocalLibrary(2, "Shows", LibraryKind.SHOWS, true, 1, 1, emptyList())),
        rows = HomeRows(recent = films.take(2))))

    private fun start(theme: Colorway = Colorway.Paper) {
        ui.setContent { RunnelTheme(theme) { Frame(true) {
            HomeScreen(home, open = {}, revision = revision, loadGrid = { q, i, a -> grid(q, i, a) }, browse = browse,
                change = { changes.add(it) })
        } } }
        ui.waitForIdle()
    }

    private fun key(code: Int, times: Int = 1) = repeat(times) {
        sendKey(KeyEvent.ACTION_DOWN, code)
        sendKey(KeyEvent.ACTION_UP, code)
        ui.waitForIdle()
    }
    private fun ok() = key(KeyEvent.KEYCODE_DPAD_CENTER)
    private fun right(times: Int = 1) = key(KeyEvent.KEYCODE_DPAD_RIGHT, times)
    private fun left(times: Int = 1) = key(KeyEvent.KEYCODE_DPAD_LEFT, times)
    private fun down(times: Int = 1) = key(KeyEvent.KEYCODE_DPAD_DOWN, times)
    private fun up(times: Int = 1) = key(KeyEvent.KEYCODE_DPAD_UP, times)
    private fun back() {
        ui.activityRule.scenario.onActivity { it.onBackPressedDispatcher.onBackPressed() }
        ui.waitForIdle()
    }
    private fun focused(text: String) = ui.onAllNodes(isFocused()).onLast().assertTextContains(text).assertIsDisplayed()
    private fun settle() { ui.waitForIdle(); ui.mainClock.advanceTimeBy(400); ui.waitForIdle() }

    /** From the first poster of Home to the keyboard. */
    private fun search(theme: Colorway = Colorway.Paper) {
        start(theme)
        up()
        focused("Home")
        left()
        focused("Search")
        ok()
        focused("q")
    }

    private fun type(text: String) {
        for (char in text) key(KeyEvent.keyCodeFromString("KEYCODE_" + char.uppercase()))
        settle()
    }

    @Test
    fun theKeyboardKeepsTheColumnAndReachesTheTabsAndTheResults() {
        search()
        up()
        focused("1")
        up()
        focused("Search")
        down()
        focused("1")
        right(6)
        down()
        focused("u")
        down(2)
        focused("m")
        down()
        focused("Clear")
        up()
        focused("m")
        down()
        left()
        focused("Space")
        up()
        focused("z")
        down()
        up()
        focused("z")
        left()
        focused("z")
        // Nothing typed: the genres are beside the keyboard, and left comes back to the same key.
        up()
        right(10)
        focused("Drama")
        down()
        focused("Adventure")
        right()
        focused("Animation")
        left(2)
        focused("'")
        up()
        focused("p")
    }

    @Test
    fun lettersFindAndBackKeepsTheSearch() {
        search()
        down()
        right(8)
        focused("l")
        ok()
        settle()
        left(8)
        ok()
        down()
        right(5)
        focused("n")
        ok()
        settle()
        assertEquals("lan", asked.last())
        ui.onNodeWithText("lan").assertDoesNotExist()
        ui.onNodeWithContentDescription("Search: lan").assertIsDisplayed()
        ui.onAllNodesWithText("5").assertCountEquals(2)
        right(4)
        right()
        focused("Harbor Lantern")
        focused("Series · 2 seasons")
        right()
        focused("Film · 2014")
        down()
        focused("Orchard of Glass")
        right()
        focused("Orchard of Glass")
        ok()
        ui.onNodeWithContentDescription("Search: lan").assertDoesNotExist()
        back()
        focused("Orchard of Glass")
        // A card's menu works here as on any card.
        key(KeyEvent.KEYCODE_MENU)
        ui.onNodeWithText("Remove from My list").assertExists()
        key(KeyEvent.KEYCODE_BACK)
        left(2)
        ui.onNode(isFocused()).assertContentDescriptionEquals("Delete")
        // Back goes to the tab, and then Home. The text is there when Search opens again.
        back()
        focused("Search")
        back()
        focused("Home")
        left()
        ok()
        ui.onNodeWithContentDescription("Search: lan").assertIsDisplayed()
        ui.onNode(isFocused()).assertContentDescriptionEquals("Delete")
    }

    @Test
    fun holdingDeleteClearsTheTextAndOtherKeyboardsTypeToo() {
        search()
        type("lan")
        key(KeyEvent.KEYCODE_SPACE)
        type("7")
        ui.onNodeWithContentDescription("Search: lan 7").assertExists()
        key(KeyEvent.KEYCODE_DEL)
        key(KeyEvent.KEYCODE_DEL)
        settle()
        assertEquals("lan", asked.last())
        focused("q")
        down(2)
        right(9)
        ui.onNode(isFocused()).assertContentDescriptionEquals("Delete")
        sendKey(KeyEvent.ACTION_DOWN, KeyEvent.KEYCODE_DPAD_CENTER)
        ui.onNodeWithContentDescription("Search: la").assertExists()
        for (repeat in 1..6) {
            ui.mainClock.advanceTimeBy(50)
            android.os.SystemClock.sleep(50)
            sendKey(KeyEvent.ACTION_DOWN, KeyEvent.KEYCODE_DPAD_CENTER, repeat)
        }
        sendKey(KeyEvent.ACTION_UP, KeyEvent.KEYCODE_DPAD_CENTER)
        ui.waitForIdle()
        ui.onNodeWithContentDescription("Search: ").assertExists()
        ui.onNodeWithText("Browse by genre").assertExists()
    }

    @Test
    fun aSlowAnswerToAnOlderTextIsNeverShown() {
        search()
        gate = CompletableDeferred()
        type("lan")
        val first = gate
        gate = null
        type("x")
        assertEquals(listOf("lan", "lanx"), asked)
        ui.runOnIdle { first!!.complete(Unit) }
        ui.waitForIdle()
        ui.onNodeWithText("Harbor Lantern").assertDoesNotExist()
        ui.onNodeWithText("Nothing matches “lanx”").assertExists()
        focused("q")
    }

    @Test
    fun withoutTheServerTheTextStaysAndTheGenresStillOpen() {
        search()
        type("lan")
        reached = false
        type("t")
        ui.onNodeWithText("Search needs the server.").assertIsDisplayed()
        ui.onNodeWithText("Harbor Lantern").assertDoesNotExist()
        ui.onNodeWithContentDescription("Search: lant").assertExists()
        // The next sync tries again.
        reached = true
        ui.runOnIdle { revision++ }
        settle()
        ui.onNodeWithText("Search needs the server.").assertDoesNotExist()
        ui.onNodeWithText("Harbor Lantern").assertIsDisplayed()
        // What was found stays when the server goes, and when a sync reads it again.
        reached = false
        ui.runOnIdle { revision++ }
        settle()
        ui.onNodeWithText("Harbor Lantern").assertIsDisplayed()
    }

    @Test
    fun aResultThatGoesLeavesTheFocusOnTheKeyboard() {
        search()
        type("lan")
        right(10)
        focused("Harbor Lantern")
        right()
        answers["lan"] = SearchResults(listOf(lantern))
        ui.runOnIdle { revision++ }
        settle()
        focused("p")
        right()
        focused("Harbor Lantern")
    }

    @Test
    fun aGenreOfOneLibraryOpensItFilteredAndOneOfSeveralHasAPage() {
        search()
        right(10)
        right()
        focused("Comedy")
        ok()
        assertEquals(GridQuery(1, genre = "Comedy"), grids.last())
        focused("The Long Quay")
        ui.onNodeWithText("Genre: Comedy").assertExists()
        back()
        focused("Films")
        // The tab itself opens the whole library again.
        ok()
        assertEquals(GridQuery(1), grids.last())
        back(); back()
        left()
        ok()
        focused("Comedy")
        left()
        focused("Drama")
        genreTotal = 40
        ok()
        focused("The Long Quay")
        right(2)
        down()
        focused("Harbor Lantern")
        up()
        focused("Orchard of Glass")
        ok()
        back()
        focused("Orchard of Glass")
        right(18)
        focused("See all")
        ok()
        assertEquals(GridQuery(1, genre = "Drama"), grids.last())
        focused("The Long Quay")
    }

    @Test
    fun myListSortsNarrowsAndKeepsTheFocusWhenATitleLeaves() {
        start()
        up()
        right(3)
        focused("My list")
        ok()
        assertEquals(GridQuery(listed = true, sort = LibrarySort.LISTED), grids.last())
        focused("The Long Quay")
        right()
        key(KeyEvent.KEYCODE_MENU)
        focused("Remove from My list")
        ok()
        assertEquals(PageChange(2, ItemChange.LIST, false), changes.single())
        ui.runOnIdle { listed = listed - films[1]; revision++ }
        ui.waitForIdle()
        focused("Orchard of Glass")
        up()
        focused("All")
        right(2)
        focused("Shows")
        ok()
        assertEquals(ItemType.SERIES, grids.last().type)
        focused("Shows")
        down()
        focused("Harbor Lantern")
        up()
        right(3)
        focused("Sort: Date added")
        ok()
        ui.onNodeWithText("Rating").assertDoesNotExist()
        ui.onNodeWithText("Unwatched only").assertDoesNotExist()
        down()
        focused("Title")
        ok()
        key(KeyEvent.KEYCODE_BACK)
        focused("Sort: Title")
        // A kind with nothing on the list offers all of it.
        ui.runOnIdle { listed = films }
        left(2)
        right()
        ok()
        ui.runOnIdle { revision++ }
        ui.waitForIdle()
        ui.onNodeWithText("No matches in My list").assertExists()
        down()
        focused("Show everything")
        ok()
        focused("A Map for Rain")
        ui.runOnIdle { listed = emptyList(); revision++ }
        ui.waitForIdle()
        ui.onNodeWithText("Nothing on your list yet").assertExists()
        focused("My list")
    }

    @Test
    fun aFullRowOfHomeEndsInSeeAll() {
        home = home.copy(rows = HomeRows(listed = List(20) { films[it % 8].let { film -> film.copy(card = film.card.copy(id = 100L + it)) } }))
        start()
        right(20)
        focused("See all")
        right()
        focused("See all")
        ok()
        focused("The Long Quay")
        ui.onNodeWithText("Sort: Date added").assertExists()
    }

    private fun states(theme: Colorway) {
        val name = theme.name.lowercase() + "-find"
        search(theme)
        screenshot("$name-genres").recycle()
        type("lan")
        down(2)
        right(5)
        screenshot("$name-results").recycle()
        right(5)
        screenshot("$name-results-focused").recycle()
        left()
        key(KeyEvent.KEYCODE_DEL, 3)
        type("xqz")
        screenshot("$name-nothing").recycle()
        reached = false
        type("v")
        screenshot("$name-away").recycle()
        reached = true
        key(KeyEvent.KEYCODE_DEL, 4)
        settle()
        up()
        right()
        ok()
        down()
        screenshot("$name-genre-page").recycle()
        back(); back()
        right(4)
        ok()
        screenshot("$name-list").recycle()
        ui.runOnIdle { listed = emptyList(); revision++ }
        ui.waitForIdle()
        screenshot("$name-list-empty").recycle()
    }

    @Test fun paper() = states(Colorway.Paper)
    @Test fun lagoon() = states(Colorway.Lagoon)
}
