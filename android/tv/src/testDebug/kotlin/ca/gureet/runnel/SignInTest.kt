// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel

import android.graphics.Bitmap
import android.os.SystemClock
import android.view.KeyEvent
import android.view.inspector.WindowInspector
import androidx.compose.foundation.layout.BoxScope
import androidx.compose.runtime.*
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.toPixelMap
import androidx.compose.ui.input.key.Key
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.SemanticsActions
import androidx.compose.ui.semantics.SemanticsProperties
import androidx.compose.ui.test.*
import ca.gureet.runnel.core.CardImage
import ca.gureet.runnel.core.ChangedState
import ca.gureet.runnel.core.GridPage
import ca.gureet.runnel.core.GridQuery
import ca.gureet.runnel.core.LibrarySort
import ca.gureet.runnel.core.HomeCard
import ca.gureet.runnel.core.HomeRows
import ca.gureet.runnel.core.ItemCard
import ca.gureet.runnel.core.ItemType
import ca.gureet.runnel.core.LibraryKind
import ca.gureet.runnel.core.LocalLibrary
import ca.gureet.runnel.core.Person
import ca.gureet.runnel.core.Scope
import ca.gureet.runnel.core.SignInStorageUnavailable
import ca.gureet.runnel.core.SyncProgress
import ca.gureet.runnel.core.User
import com.google.zxing.BinaryBitmap
import com.google.zxing.RGBLuminanceSource
import com.google.zxing.common.HybridBinarizer
import com.google.zxing.qrcode.QRCodeReader
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.delay
import org.junit.Assert.*
import org.junit.Test

@OptIn(ExperimentalTestApi::class)
class SignInTest : TvTest() {
    private val server = Destination("Juniper", "http://192.0.2.10:8610", "0.4.0", "first")
    private val found = listOf(Found(server.name, server), Found("Willow"))
    private val people = listOf(User(1, "Iris", false), User(2, "Jules", true), User(3, "Kai", false))
    private fun tile(id: Long, title: String, color: String, series: String? = null,
        episode: Int? = null, overview: String? = null, newEpisodes: Int? = null, progress: Long = 0): HomeCard {
        val image = CardImage("placeholder", listOf(300, 600, 1200), color = color)
        val card = ItemCard(id, if (episode != null) ItemType.EPISODE else ItemType.MOVIE,
            1, title = title, sortTitle = title.lowercase(), year = 2024,
            overview = overview, season = if (episode != null) 1 else null, episode = episode,
            seriesTitle = series, runtimeMs = 3_600_000L,
            images = mapOf("backdrop" to image, "poster" to image, "thumb" to image), seq = id)
        return HomeCard(card, ChangedState(id, positionMs = progress, seq = id), newEpisodes = newEpisodes)
    }

    private val samples = HomeRows(
        picks = listOf(
            tile(10, "The Glass Orchard", "#34555b", overview = "Two friends restore a forgotten greenhouse."),
            tile(11, "Copper Clouds", "#7a5944", overview = "A weather diary leads to a new beginning."),
        ),
        continuing = listOf(
            tile(12, "Turning Tide", "#35566d", "Estuary Road", 4, progress = 2_640_000),
            tile(13, "Marble Garden", "#627d73", progress = 780_000),
            tile(14, "Winter Notebook", "#735b72", progress = 1_080_000),
            tile(15, "Cedar Lines", "#715d46", progress = 900_000),
        ),
        nextUp = listOf(tile(16, "First Rain", "#354c6e", "Blue Meridian", 2),
            tile(17, "Open Gate", "#60594c", "Woven Hills", 5)),
        recent = listOf(tile(18, "Orchard Light", "#597c82", newEpisodes = 2),
            tile(19, "Quiet Compass", "#8c5a4d"), tile(20, "Amber Paper", "#596e54"),
            tile(21, "Evening Thread", "#545776"), tile(22, "River Sketch", "#8a7454")),
        listed = listOf(tile(23, "Horizon Notes", "#576e61"), tile(24, "Northbound Finch", "#775c71")),
    )
    private val home = Home(
        people[1],
        people,
        "Studio TV",
        server,
        listOf(
            LocalLibrary(1, "Films", LibraryKind.MOVIES, true, 12, 4, emptyList()),
            LocalLibrary(2, "Series", LibraryKind.SHOWS, true, 5, 2, emptyList()),
            LocalLibrary(3, "Shorts", LibraryKind.VIDEOS, true, 3, 0, emptyList()),
        ),
        rows = samples,
    )
    private val code = CodeDisplay("H7W2M9", "9:41")

    @Test
    fun chooserSkipsAnOldServerAndKeepsTypingAvailable() {
        var typed = false
        var choice: Destination? = null
        ui.setContent {
            RunnelTheme { Frame { ChooseServer(found, true, false, false, 0, { choice = it }, { typed = true }, {}) } }
        }
        ui.onNodeWithText("Juniper").assertIsFocused()
        ui.onNodeWithText("Willow").assertIsNotEnabled()
        press(Key.DirectionDown)
        ui.onNodeWithText("Type an address").assertIsFocused()
        press(Key.DirectionCenter)
        assertTrue(typed)
        press(Key.DirectionUp)
        press(Key.DirectionCenter)
        assertEquals(server, choice)
    }

    @Test
    fun theFirstServerFoundTakesTheFocusUnlessAKeyWasPressed() {
        var results by mutableStateOf(emptyList<Found>())
        var round by mutableStateOf(0)
        ui.setContent {
            RunnelTheme { Frame { ChooseServer(results, true, false, false, round, {}, {}, {}) } }
        }
        ui.runOnIdle { results = found }
        ui.onNodeWithText("Juniper").assertIsFocused()
        // When the search starts anew, Android gives the focus to the only item there is.
        ui.runOnIdle { results = emptyList(); round++ }
        ui.onNodeWithText("Type an address").assertIsFocused()
        ui.runOnIdle { results = found }
        ui.onNodeWithText("Juniper").assertIsFocused()
        // Once a key was pressed, the person chooses.
        ui.runOnIdle { results = emptyList(); round++ }
        ui.onNodeWithText("Type an address").assertIsFocused()
        press(Key.DirectionUp)
        ui.runOnIdle { results = found }
        ui.onNodeWithText("Type an address").assertIsFocused()
    }

    @Test
    fun aLateResultDoesNotStealFocus() {
        var results by mutableStateOf(emptyList<Found>())
        ui.setContent {
            RunnelTheme { Frame { ChooseServer(results, true, false, true, 0, {}, {}, {}) } }
        }
        ui.onNodeWithText("Type an address").assertIsFocused()
        ui.runOnIdle { results = found }
        ui.onNodeWithText("Type an address").assertIsFocused()
        press(Key.DirectionUp)
        ui.onNodeWithText("Juniper").assertIsFocused()
    }

    @Test
    fun expiryMovesFocusAndOkAsksForANewCode() {
        var ticket by mutableStateOf(code)
        ui.setContent {
            RunnelTheme { Frame { PairScreen(server, false, ticket, {}, {}, { ticket = code }) } }
        }
        ui.onNodeWithText("Sign in with a password instead").assertIsFocused()
        press(Key.DirectionRight)
        ui.onNodeWithText("Choose another server").assertIsFocused()
        ui.runOnIdle { ticket = code.copy(left = null) }
        ui.onNodeWithText("Get a new code").assertIsFocused()
        press(Key.DirectionCenter)
        ui.onNodeWithText("Sign in with a password instead").assertIsFocused()
    }

    @Test
    fun pickerFocusStartsOnTheLastPersonAndReachesAdd() {
        var picked: User? = null
        ui.setContent { RunnelTheme { Frame(true) { WhoScreen(people, 2L, { picked = it }, {}) } } }
        ui.onNodeWithText("Jules").assertIsFocused()
        press(Key.DirectionRight)
        press(Key.DirectionCenter)
        assertEquals(people.last(), picked)
        press(Key.DirectionRight)
        ui.onNodeWithText("Add person").assertIsFocused()
        press(Key.DirectionCenter)
        assertNull(picked)
    }

    @Test
    fun holdingOkSelectsSignOutInsteadOfWatching() {
        var held: User? = null
        ui.setContent {
            RunnelTheme { Frame(true) { WhoScreen(people, 2L, { error("unexpected selection") }, { held = it }) } }
        }
        ui.onNodeWithText("Jules").performKeyInput { keyDown(Key.DirectionCenter) }
        ui.mainClock.advanceTimeBy(1200)
        ui.onNodeWithText("Jules").performKeyInput { keyUp(Key.DirectionCenter) }
        assertEquals(people[1], held)
    }

    @Test
    fun lettingGoOfAHeldOkLeavesTheSignOutQuestionOpen() {
        val flow = SignInFlow { error("unexpected storage access") }
        flow.page = Page.Watching(people, 2L)
        ui.setContent { RunnelTheme { Routes(flow, true, {}) } }
        ui.onNodeWithText("Jules").assertIsFocused()
        sendKey(KeyEvent.ACTION_DOWN, KeyEvent.KEYCODE_DPAD_CENTER)
        ui.mainClock.advanceTimeBy(1200)
        ui.onNodeWithText("Cancel").assertIsFocused()
        for (repeat in 1..3) sendKey(KeyEvent.ACTION_DOWN, KeyEvent.KEYCODE_DPAD_CENTER, repeat)
        sendKey(KeyEvent.ACTION_UP, KeyEvent.KEYCODE_DPAD_CENTER)
        ui.waitForIdle()
        ui.onNodeWithText("Sign Jules out of this TV?").assertIsDisplayed()
        ui.onNodeWithText("Cancel").assertIsFocused()

        sendKey(KeyEvent.ACTION_DOWN, KeyEvent.KEYCODE_DPAD_CENTER)
        sendKey(KeyEvent.ACTION_UP, KeyEvent.KEYCODE_DPAD_CENTER)
        ui.waitForIdle()
        ui.onNodeWithText("Cancel").assertDoesNotExist()
        ui.onNodeWithText("Jules").assertIsFocused()
        assertTrue(flow.page is Page.Watching)
    }

    @Test
    fun passwordFieldsHaveNamesAndAnErrorReturnsToPassword() {
        var failure by mutableStateOf<Int?>(null)
        ui.setContent {
            RunnelTheme {
                Frame {
                    PasswordScreen(server.name, false, failure, if (failure == null) 0 else 1,
                        { _, _ -> failure = R.string.wrong_password }, {})
                }
            }
        }
        ui.onNodeWithContentDescription("Name").assertIsFocused()
        press(Key.DirectionDown)
        ui.onNodeWithContentDescription("Password").assertIsFocused()
        press(Key.DirectionDown)
        ui.onNodeWithText("Sign in").assertIsFocused()
        press(Key.DirectionCenter)
        ui.onNodeWithContentDescription("Password").assertIsFocused()
    }

    @Test
    fun panelAndConfirmationReturnToTheirOpeners() {
        val flow = SignInFlow { error("unexpected storage access") }
        flow.page = Page.Dashboard(home)
        ui.setContent { RunnelTheme { Routes(flow, true, {}) } }
        back()
        repeat(5) { press(Key.DirectionRight) }
        ui.onNodeWithContentDescription("Open Jules’s person panel").assertIsFocused()
        press(Key.DirectionCenter)
        ui.onNodeWithText("Switch person").assertIsFocused()
        ui.onNodeWithText("Switch person").performKeyInput { repeat(3) { pressKey(Key.DirectionDown) } }
        ui.onNodeWithText("Sign Jules out of this TV").assertIsFocused().performKeyInput { pressKey(Key.DirectionCenter) }
        ui.onNodeWithText("Cancel").assertIsFocused().performKeyInput { pressKey(Key.Back) }
        ui.onNodeWithText("Cancel").assertDoesNotExist()
        ui.onNodeWithText("Sign Jules out of this TV").assertIsFocused()
        ui.onNodeWithText("Sign Jules out of this TV").performKeyInput { pressKey(Key.Back) }
        ui.onNodeWithText("Switch person").assertDoesNotExist()
        ui.onNodeWithContentDescription("Open Jules’s person panel").assertIsFocused()
    }

    @Test
    fun unreadableStorageOnlyErasesAfterConfirmation() {
        val attempts = mutableListOf<Boolean>()
        val flow = SignInFlow { erase ->
            attempts.add(erase)
            throw SignInStorageUnavailable()
        }
        ui.setContent { RunnelTheme { Routes(flow, true, {}) } }
        ui.onNodeWithText("Try again").assertIsFocused()
        press(Key.DirectionCenter)
        assertEquals(listOf(false, false), attempts)
        press(Key.DirectionRight)
        press(Key.DirectionCenter)
        ui.onNodeWithText("Cancel").assertIsFocused().performKeyInput { pressKey(Key.DirectionCenter) }
        ui.onNodeWithText("Erase saved sign-ins").assertIsFocused()
        assertEquals(listOf(false, false), attempts)
        press(Key.DirectionCenter)
        ui.onNodeWithText("Cancel").performKeyInput {
            pressKey(Key.DirectionDown)
            pressKey(Key.DirectionCenter)
        }
        ui.waitForIdle()
        assertEquals(listOf(false, false, true), attempts)
    }

    @Test
    fun firstSyncHasNothingFocusableAndBackAsksBeforeStopping() {
        val flow = SignInFlow { error("unexpected storage access") }
        flow.page = Page.FirstSync(Person(people[1], Scope.PLAYBACK), server, SyncProgress(1284, 3361, false))
        ui.setContent { RunnelTheme { Routes(flow, true, {}) } }
        ui.onNodeWithText("Getting your library").assertExists()
        ui.onNodeWithText("1,284 of 3,361 items").assertExists()
        assertTrue(ui.onAllNodes(isFocusable()).fetchSemanticsNodes().isEmpty())
        ui.activityRule.scenario.onActivity { it.onBackPressedDispatcher.onBackPressed() }
        ui.waitForIdle()
        ui.onNodeWithText("Stop getting your library?").assertIsDisplayed()
        ui.onNodeWithText("Cancel").assertIsFocused()
        press(Key.DirectionCenter)
        ui.onNodeWithText("Stop getting your library?").assertDoesNotExist()
        assertTrue(flow.page is Page.FirstSync)
    }

    @Test
    fun serverAwayHomeReachesTryAgainAndReturnsToTheRowByDpad() {
        var retried = 0
        ui.setContent { RunnelTheme { Frame(compact = true) {
            HomeScreen(home.copy(serverAway = true), open = {}, tryAgain = { retried++ })
        } } }
        ui.onNode(isFocused()).assertTextContains("Estuary Road")
        press(Key.DirectionUp)
        ui.onNode(isFocused()).assertTextContains("The Glass Orchard")
        press(Key.DirectionUp)
        ui.onNodeWithText("Try again").assertIsFocused()
        press(Key.DirectionCenter)
        assertEquals(1, retried)
        press(Key.DirectionDown)
        ui.onNode(isFocused()).assertTextContains("The Glass Orchard")
        back()
        ui.onNodeWithText("Home").assertIsFocused()
    }

    @Test
    fun shelvesRememberTheLastCardAndBackRestoresTheOpener() {
        var opened = false
        ui.setContent { RunnelTheme { Frame(compact = true) { HomeScreen(home, open = { opened = true }, loadGrid = ::grid) } } }
        ui.onNode(isFocused()).assertTextContains("Estuary Road")
        press(Key.DirectionRight)
        ui.onNode(isFocused()).assertTextContains("Marble Garden")
        press(Key.DirectionDown)
        ui.onNode(isFocused()).assertTextContains("Blue Meridian")
        press(Key.DirectionUp)
        ui.onNode(isFocused()).assertTextContains("Marble Garden")
        press(Key.DirectionCenter)
        ui.onNodeWithText("Resume · 47 min left").assertIsFocused()
        ui.onNodeWithText("Home").assertDoesNotExist()
        back()
        ui.onNode(isFocused()).assertTextContains("Marble Garden")
        back()
        ui.onNodeWithText("Home").assertIsFocused()
        press(Key.DirectionRight)
        ui.onNodeWithText("Films").assertIsFocused()
        press(Key.DirectionCenter)
        ui.onNodeWithText("12 items").assertIsDisplayed()
        back()
        ui.onNode(isFocused()).assertTextContains("Films")
        back()
        ui.onNodeWithText("Home").assertIsFocused()
        repeat(5) { press(Key.DirectionRight) }
        ui.onNodeWithContentDescription("Open Jules’s person panel").assertIsFocused()
        press(Key.DirectionCenter)
        assertTrue(opened)
    }

    @Test
    fun aCardSaysItsEpisodeAndTimeInWords() {
        ui.setContent { RunnelTheme { HomeScreen(home, open = {}) } }
        ui.onNode(hasText("Estuary Road")).assertContentDescriptionContains("season 1 episode 4 · 16 minutes left")
        ui.onNode(hasText("Blue Meridian")).assertContentDescriptionContains("season 1 episode 2", substring = true)
        ui.onNode(hasText("Marble Garden")).assertContentDescriptionContains("Film · 47 minutes left")
    }

    @Test
    fun syncMovingTheFocusedCardToTheFrontKeepsItInView() {
        val cards = (1L..10L).map { tile(it, "Film $it", "#35566d", progress = 40_000) }
        var rows by mutableStateOf(HomeRows(continuing = cards))
        ui.setContent { RunnelTheme { Frame(compact = true) { HomeScreen(home.copy(rows = rows), open = {}) } } }
        repeat(cards.lastIndex) { press(Key.DirectionRight) }
        ui.onNodeWithText("Film 10").assertIsFocused().assertIsDisplayed()
        ui.onNodeWithText("Film 1").assertIsNotDisplayed()

        ui.runOnIdle { rows = rows.copy(continuing = listOf(cards.last()) + cards.dropLast(1)) }
        ui.onNodeWithText("Film 10").assertIsFocused().assertIsDisplayed()
    }

    @Test
    fun recentAndListedVideosShowTheThumbnailWhenThereIsNoPoster() {
        val thumb = CardImage("placeholder", listOf(300), color = "#35566d")
        val video = HomeCard(ItemCard(25, ItemType.VIDEO, 3, title = "Harbour", sortTitle = "harbour",
            images = mapOf("thumb" to thumb), seq = 25))
        val rows = HomeRows(recent = listOf(video), listed = listOf(video))
        ui.setContent { RunnelTheme { Frame(compact = true) { HomeScreen(home.copy(rows = rows), open = {}) } } }
        // The thumbnail's placeholder colour identifies which artwork each row selected.
        fun assertThumbnail() {
            val pixels = ui.onNode(isFocused()).assertTextContains("Harbour").captureToImage().toPixelMap()
            assertEquals(Color(0xff35566d), pixels[pixels.width / 2, pixels.height / 2])
        }
        assertThumbnail()
        press(Key.DirectionDown)
        assertThumbnail()
    }

    @Test
    fun homeFocusRecoversWhenBannerOrFocusedCardDisappears() {
        var current by mutableStateOf(home.copy(serverAway = true))
        ui.setContent { RunnelTheme { Frame(compact = true) {
            HomeScreen(current, open = {}, tryAgain = {})
        } } }
        press(Key.DirectionUp)
        press(Key.DirectionUp)
        ui.onNodeWithText("Try again").assertIsFocused()
        ui.runOnIdle { current = current.copy(serverAway = false) }
        ui.onNode(isFocused()).assertTextContains("Estuary Road")
        ui.runOnIdle { current = current.copy(rows = samples.copy(continuing = samples.continuing.drop(1))) }
        ui.onNode(isFocused()).assertTextContains("Marble Garden")
    }

    @Test
    fun latePicksGiveTheHeroInitialFocusWithoutStealingAnEstablishedFocus() {
        var current by mutableStateOf(home.copy(rows = samples.copy(picks = emptyList(), continuing = emptyList())))
        ui.setContent { RunnelTheme { Frame(compact = true) { HomeScreen(current, open = {}) } } }
        ui.onNode(isFocused()).assertTextContains("Blue Meridian")
        ui.runOnIdle { current = current.copy(rows = current.rows.copy(picks = samples.picks)) }
        ui.onNode(isFocused()).assertTextContains("The Glass Orchard")
        press(Key.DirectionRight)
        ui.onNode(isFocused()).assertTextContains("Copper Clouds")
        ui.runOnIdle { current = current.copy(rows = samples) }
        ui.onNode(isFocused()).assertTextContains("Copper Clouds")
    }

    @Test
    fun librariesPanelScrollsAndReturnsFocus() {
        val many = (1..20).map { i -> LocalLibrary(i.toLong(), "Library $i", LibraryKind.MOVIES, true, i, 1, emptyList()) }
        ui.setContent { RunnelTheme { Frame(compact = true) {
            HomeScreen(home.copy(libraries = many), open = {}, loadGrid = ::grid)
        } } }
        back()
        press(Key.DirectionRight)
        ui.onNodeWithText("Libraries").assertIsFocused()
        press(Key.DirectionCenter)
        ui.onNodeWithText("Library 1").assertIsFocused()
        for (i in 1..19) {
            ui.onNodeWithText("Library $i").assertIsFocused().performKeyInput { pressKey(Key.DirectionDown) }
            ui.waitForIdle()
        }
        ui.onNodeWithText("Library 20").assertIsFocused().assertIsDisplayed()
            .performKeyInput { pressKey(Key.Back) }
        ui.onNodeWithText("Libraries").assertIsFocused()
        press(Key.DirectionCenter)
        ui.onNodeWithText("Library 1").assertIsFocused().performKeyInput { pressKey(Key.DirectionCenter) }
        ui.onNodeWithText("Library 1").assertExists()
        ui.onNode(isFocused()).assertTextContains("Amber Hills")
        back()
        ui.onNodeWithText("Libraries").assertIsFocused()
        back()
        ui.onNodeWithText("Home").assertIsFocused()
    }

    private fun back() {
        ui.activityRule.scenario.onActivity { it.onBackPressedDispatcher.onBackPressed() }
        ui.waitForIdle()
    }

    private val posters = listOf("Amber Hills", "Autumn Sky", "Brass River", "Cedar Lines",
        "Evening Tide", "Glass Bay", "The Long Quay", "Marble Garden", "Orchard Light",
        "Paper Moonrise", "Silver Lake", "Winter Notes").mapIndexed { index, title ->
        tile(100L + index, title, listOf("#4a6778", "#906344", "#4c7369", "#74596f",
            "#405476", "#877b56")[index % 6])
    }

    private fun grid(query: GridQuery, index: Int, anchor: Long?): GridPage {
        if (query.libraryId == 3L) return GridPage()
        val cards = posters.filterIndexed { i, _ ->
            (query.genre == null || i < 3) && (!query.unwatched || i >= 8)
        }.let { if (query.sort == LibrarySort.TITLE) it else it.reversed() }
        val letters = mutableMapOf<String, Int>()
        cards.forEachIndexed { i, entry -> letters.putIfAbsent(entry.card.title.removePrefix("The ").take(1), i) }
        return GridPage(cards.size, 0, if (anchor == null) index else cards.indexOfFirst {
            it.card.id == anchor
        }.coerceAtLeast(0), cards, mapOf("Drama" to 3), letters)
    }

    private val longLibrary = (1L..400L).map { tile(it, "Poster $it", "#426574") }

    private fun window(index: Int): GridPage {
        val offset = (index / 6 - 1).coerceAtLeast(0) * 6
        return GridPage(longLibrary.size, offset, index, longLibrary.drop(offset).take(24))
    }

    private fun openLongLibrary(revision: () -> Int = { 0 }, loadGrid: suspend (GridQuery, Int, Long?) -> GridPage?) {
        ui.setContent { RunnelTheme { Frame(compact = true) {
            HomeScreen(home, open = {}, revision = revision(), loadGrid = loadGrid)
        } } }
        back()
        press(Key.DirectionRight)
        press(Key.DirectionCenter)
        ui.mainClock.advanceTimeBy(500)
        ui.waitForIdle()
        assertEquals(1, focusedPoster())
    }

    private fun focusedPoster(): Int {
        val text = ui.onNode(isFocused()).fetchSemanticsNode().config[SemanticsProperties.Text]
        val title = text.map { it.text }.firstOrNull { it.startsWith("Poster ") }
        return checkNotNull(title) { "focus left the posters for $text" }.removePrefix("Poster ").toInt()
    }

    @Test
    fun holdingAnArrowKeepsMovingWhenReadsAreSlowerThanItsRepeats() {
        openLongLibrary { _, index, _ ->
            delay(80)
            window(index)
        }
        ui.mainClock.autoAdvance = false
        fun hold(key: Int, times: Int) {
            for (repeat in 0 until times) {
                sendKey(KeyEvent.ACTION_DOWN, key, repeat)
                // Let Compose see each press before the next, as a running main looper does.
                org.robolectric.shadows.ShadowLooper.idleMainLooper()
                ui.mainClock.advanceTimeBy(48)
                focusedPoster()
            }
            sendKey(KeyEvent.ACTION_UP, key)
            ui.mainClock.advanceTimeBy(500)
        }
        hold(KeyEvent.KEYCODE_DPAD_DOWN, 42)
        val lowest = focusedPoster()
        assertTrue("only reached poster $lowest", lowest >= 1 + 8 * 6)
        hold(KeyEvent.KEYCODE_DPAD_UP, 30)
        assertTrue("only returned to poster ${focusedPoster()}", focusedPoster() <= lowest - 8 * 6)
    }

    @Test
    fun aSlowReadIsNeverStartedAgainAndOnlyOneMoveWaitsForIt() {
        val reads = mutableListOf<Int>()
        var under = 0
        openLongLibrary { _, index, _ ->
            assertEquals("a read beside another", 0, under++)
            reads += index
            try { if (index > 0) delay(1_000) } finally { under-- }
            window(index)
        }
        ui.mainClock.autoAdvance = false
        fun press(times: Int) = repeat(times) {
            sendKey(KeyEvent.ACTION_DOWN, KeyEvent.KEYCODE_DPAD_DOWN, it)
            org.robolectric.shadows.ShadowLooper.idleMainLooper()
            ui.mainClock.advanceTimeBy(48)
            focusedPoster()
        }
        // Two rows more are at hand. Then the focus waits at the last one for the read, which goes on.
        press(15)
        assertEquals(13, focusedPoster())
        assertEquals(listOf(0, 24), reads)
        sendKey(KeyEvent.ACTION_UP, KeyEvent.KEYCODE_DPAD_DOWN)
        // The one move that waited is made, and no more come.
        ui.mainClock.advanceTimeBy(5_000)
        assertEquals(19, focusedPoster())
        assertEquals(reads.distinct(), reads)
    }

    @Test
    fun aReadAheadOfACopyThatHasChangedSinceIsNotJoinedToTheRowsBefore() {
        val grid = GridState(GridQuery(1))
        grid.update(window(0), 1)
        grid.go(6)
        grid.update(window(6), 1)
        val before = grid.page!!
        val ahead = checkNotNull(grid.ahead)
        // One title has gone and another has come, so each stands a place further on.
        val moved = longLibrary.drop(1) + tile(900, "Poster 900", "#426574")
        val offset = (ahead / 6 - 1) * 6
        grid.extend(GridPage(moved.size, offset, ahead, moved.drop(offset).take(24)), grid.query, 1)
        assertSame(before, grid.page)
        grid.extend(window(ahead), grid.query, 1)
        assertEquals((1L..42L).toList(), grid.page!!.cards.map { it.card.id })
    }

    @Test
    fun movingWhileASyncReadsTheGridAgainKeepsTheNewPoster() {
        var revision by mutableIntStateOf(0)
        openLongLibrary({ revision }) { _, index, anchor ->
            if (revision > 0) delay(500)
            window(anchor?.let { it.toInt() - 1 } ?: index)
        }
        ui.runOnIdle { revision++ }
        press(Key.DirectionRight)
        assertEquals(2, focusedPoster())
        ui.mainClock.advanceTimeBy(2000)
        ui.waitForIdle()
        assertEquals(2, focusedPoster())
    }

    @Test
    fun aFilterChosenWhileASyncIsReadStartsAtTheTop() {
        var revision by mutableIntStateOf(0)
        val gate = CompletableDeferred<Unit>()
        openLongLibrary({ revision }) { query, index, _ ->
            if (revision == 1 && !query.unwatched) gate.await()
            window(index)
        }
        repeat(3) { press(Key.DirectionDown) }
        assertEquals(19, focusedPoster())
        ui.runOnIdle { revision = 1 }
        ui.waitForIdle()
        val filter = ui.onNodeWithText("Unwatched").fetchSemanticsNode().config[SemanticsActions.OnClick]
        // The old list's page arrives after the press and before the screen has drawn it.
        ui.runOnUiThread {
            filter.action!!.invoke()
            gate.complete(Unit)
        }
        ui.waitForIdle()
        assertEquals(1, focusedPoster())
    }

    @Test
    fun anArrowPressedAsASyncsReadEndsStillMoves() {
        var revision by mutableIntStateOf(0)
        val gate = CompletableDeferred<Unit>()
        openLongLibrary({ revision }) { _, index, anchor ->
            if (revision == 1 && anchor != null) gate.await()
            window(index)
        }
        press(Key.DirectionDown)
        assertEquals(7, focusedPoster())
        ui.runOnIdle { revision = 1 }
        ui.waitForIdle()
        // The sync's page arrives after the press and before the screen has drawn it.
        ui.runOnUiThread {
            val now = SystemClock.uptimeMillis()
            WindowInspector.getGlobalWindowViews().last { it.isShown }
                .dispatchKeyEvent(KeyEvent(now, now, KeyEvent.ACTION_DOWN, KeyEvent.KEYCODE_DPAD_DOWN, 0))
            gate.complete(Unit)
        }
        ui.waitForIdle()
        assertEquals(13, focusedPoster())
    }

    @Test
    fun aFailedReadKeepsThePosterAndTheNextPressMoves() {
        var failures = 0
        var away = true
        openLongLibrary { _, index, _ ->
            // The reads ahead fail as well, or the row would be there already.
            if (away && index >= 18) null.also { if (index == 18) failures++ } else window(index)
        }
        repeat(2) { press(Key.DirectionDown) }
        assertEquals(13, focusedPoster())
        press(Key.DirectionDown)
        assertEquals(1, failures)
        assertEquals(13, focusedPoster())
        ui.onNodeWithText("This library is empty").assertDoesNotExist()
        away = false
        press(Key.DirectionDown)
        assertEquals(19, focusedPoster())
    }

    @Test
    fun gridCrossesWindowsAndRecoversFromAFailedReadOnTheShortLastRow() {
        val cards = (1L..44L).map { tile(it, "Poster $it", "#426574") }
        var revision by mutableIntStateOf(0)
        var failed = false
        val offsets = mutableListOf<Int>()
        ui.setContent { RunnelTheme { Frame(true) {
            HomeScreen(home, open = {}, revision = revision, loadGrid = { _, index, anchor ->
                val position = anchor?.let { it.toInt() - 1 } ?: index
                val offset = (position / 6 - 1).coerceAtLeast(0) * 6
                offsets.add(offset)
                // Every read of the last rows fails until the sync, those ahead too.
                if (position >= 24 && revision == 0) {
                    failed = true
                    null
                } else GridPage(cards.size, offset, position, cards.drop(offset).take(24))
            })
        } } }
        back()
        press(Key.DirectionRight)
        press(Key.DirectionCenter)
        repeat(5) { press(Key.DirectionRight) }
        for (i in listOf(12, 18, 24, 30)) {
            press(Key.DirectionDown)
            ui.onNode(isFocused()).assertTextContains("Poster $i").assertIsDisplayed()
        }
        press(Key.DirectionDown)
        assertTrue(failed)
        ui.onNodeWithText("This library is empty").assertDoesNotExist()
        ui.onNode(isFocused()).assertTextContains("Poster 30")
        // A sync reads the grid again where it is. The move that failed needs another press.
        ui.runOnIdle { revision++ }
        ui.onNode(isFocused()).assertTextContains("Poster 30")
        press(Key.DirectionDown)
        ui.onNode(isFocused()).assertTextContains("Poster 36")
        press(Key.DirectionDown)
        ui.onNode(isFocused()).assertTextContains("Poster 42")
        press(Key.DirectionDown)
        ui.onNode(isFocused()).assertTextContains("Poster 44").assertIsDisplayed()
        assertTrue(offsets.distinct().size >= 3)
        press(Key.DirectionDown)
        ui.onNode(isFocused()).assertTextContains("Poster 44")
        press(Key.DirectionCenter)
        ui.onNodeWithText("Play").assertIsFocused()
        back()
        ui.onNode(isFocused()).assertTextContains("Poster 44")
        for (i in listOf(38, 32, 26, 20, 14, 8, 2)) {
            press(Key.DirectionUp)
            ui.onNode(isFocused()).assertTextContains("Poster $i").assertIsDisplayed()
        }
    }

    @Test fun paperLibrary() = library(Colorway.Paper)
    @Test fun lagoonLibrary() = library(Colorway.Lagoon)

    private fun library(theme: Colorway) {
        ui.setContent { RunnelTheme(theme) { Frame(compact = true) {
            HomeScreen(home, open = {}, loadGrid = ::grid)
        } } }
        fun capture(name: String) = screenshot("${theme.name.lowercase()}-library-$name").recycle()
        fun right() = press(Key.DirectionRight)
        fun up() = press(Key.DirectionUp)
        fun down() = press(Key.DirectionDown)
        fun ok() = press(Key.DirectionCenter)
        fun checkFocus(label: String) = ui.onNode(isFocused()).assertTextContains(label).assertIsDisplayed()
        back()
        right()
        ok()
        checkFocus("Amber Hills")
        capture("grid")
        right()
        down()
        checkFocus("Marble Garden")
        capture("scrolled")
        ok()
        ui.onNodeWithText("Home").assertDoesNotExist()
        back()
        checkFocus("Marble Garden")
        up()
        checkFocus("Autumn Sky")
        up()
        checkFocus("Sort: Title")
        repeat(3) { right() }
        ok()
        ui.onNodeWithText("A").assertIsFocused()
        capture("letters")
        ui.onNodeWithText("A").performKeyInput { pressKey(Key.DirectionRight) }
        ui.onNodeWithText("B").assertIsFocused().performKeyInput { pressKey(Key.DirectionRight) }
        ui.onNodeWithText("C").assertIsFocused().performKeyInput { pressKey(Key.DirectionRight) }
        ui.onNodeWithText("E").assertIsFocused().performKeyInput { pressKey(Key.DirectionCenter) }
        checkFocus("Evening Tide")
        up()
        ok()
        ui.onNodeWithText("Title").assertIsFocused()
        capture("sort")
        ui.onNodeWithText("Title").performKeyInput { pressKey(Key.DirectionDown) }
        ui.onNodeWithText("Date added").assertIsFocused().performKeyInput { pressKey(Key.DirectionCenter) }
        ui.onNodeWithText("Date added").performKeyInput { pressKey(Key.Back) }
        checkFocus("Sort: Date added")
        ui.onNodeWithContentDescription("Jump to a letter").assertDoesNotExist()
        down()
        checkFocus("Evening Tide")
        up()
        up()
        right()
        ok()
        ui.onNodeWithText("All genres").assertIsFocused()
        capture("genre")
        ui.onNodeWithText("All genres").performKeyInput { pressKey(Key.DirectionDown) }
        ui.onNodeWithText("Drama").assertIsFocused().performKeyInput { pressKey(Key.DirectionCenter) }
        ui.onNodeWithText("Drama").performKeyInput { pressKey(Key.Back) }
        checkFocus("Genre: Drama")
        capture("filtered")
        right()
        ok()
        down()
        checkFocus("Show everything")
        ui.onNodeWithText("Nothing unwatched in Films").assertIsDisplayed()
        capture("no-matches")
        ok()
        checkFocus("Winter Notes")
        back()
        checkFocus("Films")
        right()
        right()
        ok()
        ui.onNodeWithText("This library is empty").assertIsDisplayed()
        checkFocus("Shorts")
        capture("empty")
        back()
        checkFocus("Home")
    }

    @Test
    fun paperHomeScreens() = renderHomeStates(Colorway.Paper)

    @Test
    fun lagoonHomeScreens() = renderHomeStates(Colorway.Lagoon)

    private fun renderHomeStates(theme: Colorway) {
        var mode by mutableStateOf("home")
        ui.setContent {
            RunnelTheme(theme) {
                key(mode) {
                    Frame(compact = true) {
                        HomeScreen(when (mode) {
                            "more" -> home.copy(libraries = (1..8).map {
                                LocalLibrary(it.toLong(), "Library $it", LibraryKind.MOVIES, true, 1, 1, emptyList())
                            })
                            "empty" -> home.copy(libraries = emptyList(), rows = HomeRows())
                            "away" -> home.copy(serverAway = true)
                            else -> home
                        }, open = {}, loadGrid = ::grid)
                    }
                }
            }
        }
        val prefix = if (theme == Colorway.Paper) "browse-" else "lagoon-browse-"
        ui.onNode(isFocused()).assertTextContains("Estuary Road")
        screenshot(prefix + "home").recycle()
        press(Key.DirectionUp)
        ui.onNode(isFocused()).assertTextContains("The Glass Orchard")
        screenshot(prefix + "hero").recycle()
        repeat(3) { press(Key.DirectionDown) }
        ui.onNode(isFocused()).assertTextContains("Orchard Light")
        screenshot(prefix + "scrolled").recycle()
        press(Key.DirectionDown)
        ui.onNode(isFocused()).assertTextContains("Horizon Notes")
        screenshot(prefix + "listed").recycle()
        press(Key.DirectionCenter)
        ui.onNodeWithText("Play").assertIsFocused()
        screenshot(prefix + "film").recycle()
        ui.runOnIdle { mode = "more" }
        ui.waitForIdle()
        back()
        ui.onNodeWithText("Home").assertIsFocused()
        press(Key.DirectionRight)
        ui.onNodeWithText("Libraries").assertIsFocused()
        press(Key.DirectionCenter)
        ui.onNodeWithText("Library 1").assertIsFocused()
        screenshot(prefix + "libraries").recycle()
        ui.onNodeWithText("Library 1").performKeyInput { pressKey(Key.DirectionCenter) }
        ui.onNodeWithText("Library 1").assertExists()
        ui.onNode(isFocused()).assertTextContains("Amber Hills")
        back()
        screenshot(prefix + "library").recycle()
        ui.runOnIdle { mode = "empty" }
        ui.onNodeWithText("Nothing here yet").assertExists()
        screenshot(prefix + "empty").recycle()
        ui.runOnIdle { mode = "away" }
        ui.waitForIdle()
        ui.onNode(isFocused()).assertTextContains("Estuary Road")
        back()
        ui.onNodeWithText("Home").assertIsFocused()
        screenshot(prefix + "away").recycle()
    }

    @Test
    fun signInStates() = render(
        "choose", "looking", "none", "permission", "address", "connecting", "no-answer", "no-access", "wrong-server",
        "old-server", "update", "setup", "storage", "erase", "pair-loading", "pair", "add", "expired",
        "approved", "password", "signing-in", "wrong-password", "limited",
    )

    @Test
    fun signedInStates() = render(
        "who", "first-sync", "stop-sync", "home", "server-away", "empty", "panel", "one-person", "sign-out",
        "change",
    )

    @Test
    fun lagoon() = render(
        "choose", "pair", "password", "who", "first-sync", "home", "server-away", "panel",
        theme = Colorway.Lagoon,
    )

    private fun render(vararg names: String, theme: Colorway = Colorway.Paper) {
        var screen by mutableStateOf(names.first())
        ui.setContent {
            RunnelTheme(theme) {
                key(screen) {
                    Frame(
                        screen in setOf(
                            "who", "first-sync", "stop-sync", "home", "server-away", "empty", "panel", "one-person",
                            "sign-out", "change",
                        )
                    ) {
                        Example(screen)
                    }
                }
            }
        }
        for (name in names) {
            ui.runOnIdle { screen = name }
            val image = screenshot(if (theme == Colorway.Paper) name else "lagoon-$name")
            if (name == "pair") assertEquals(server.address + "/pair?code=" + code.code, readQr(image))
            image.recycle()
        }
    }

    // Decode the rendered right half, including the quiet zone.
    private fun readQr(image: Bitmap): String {
        val width = image.width / 2
        val pixels = IntArray(width * image.height)
        image.getPixels(pixels, 0, width, width, 0, width, image.height)
        val source = RGBLuminanceSource(width, image.height, pixels)
        return QRCodeReader().decode(BinaryBitmap(HybridBinarizer(source))).text
    }

    @Composable
    private fun BoxScope.Example(screen: String) {
        when (screen) {
            "choose", "looking", "none", "permission" -> ChooseServer(
                if (screen == "choose") found else emptyList(), screen != "permission",
                screen == "none", screen != "looking", 0, {}, {}, {},
            )
            "address" -> Address("") {}
            "connecting" -> Loading()
            "no-answer", "no-access", "wrong-server", "old-server", "setup", "storage", "erase" -> {
                val message = when (screen) {
                    "no-answer", "no-access" -> stringResource(R.string.no_answer, server.address)
                    "wrong-server" -> stringResource(R.string.wrong_server)
                    "old-server" -> stringResource(R.string.update_server, server.name)
                    "setup" -> stringResource(R.string.setup_needed, server.address)
                    else -> stringResource(R.string.storage_failure)
                }
                Failure(message, screen == "storage" || screen == "erase", {}, {}, if (screen == "no-access") ({}) else null,
                    title = if (screen == "no-answer" || screen == "no-access") stringResource(R.string.cant_reach, server.name) else null)
                if (screen == "erase") Confirm(Confirmation.Erase, {}, {})
            }
            "update" -> Update("1.2.0")
            "pair-loading", "pair", "add", "expired", "approved" -> {
                val ticket = when (screen) {
                    "pair-loading" -> null
                    "expired" -> code.copy(left = null)
                    "approved" -> code.copy(approved = "Iris")
                    else -> code
                }
                PairScreen(server, screen == "add", ticket, {}, {}, {})
            }
            "password", "signing-in", "wrong-password", "limited" -> {
                val error = when (screen) {
                    "wrong-password" -> R.string.wrong_password
                    "limited" -> R.string.too_many
                    else -> null
                }
                PasswordScreen(server.name, screen == "signing-in", error, 1, { _, _ -> }, {})
            }
            "who" -> WhoScreen(people, 2L, {}, {})
            "first-sync", "stop-sync" -> {
                FirstSyncScreen(SyncProgress(1284, 3361, reset = false))
                if (screen == "stop-sync") Confirm(Confirmation.StopSync(people[1], hasOthers = false), {}, {})
            }
            "home" -> HomeScreen(home, open = {})
            "server-away" -> HomeScreen(home.copy(serverAway = true), open = {})
            "empty" -> HomeScreen(home.copy(libraries = emptyList(), rows = HomeRows()), open = {})
            "panel", "one-person", "sign-out" -> {
                HomeScreen(home, open = {})
                PersonPanel(if (screen == "one-person") home.copy(people = listOf(home.person)) else home,
                    if (screen == "sign-out") PanelItem.SignOut else PanelItem.People, {}, {})
                if (screen == "sign-out") Confirm(Confirmation.Logout(home.person), {}, {})
            }
            "change" -> {
                HomeScreen(home, open = {})
                Confirm(Confirmation.Change, {}, {})
            }
            else -> error(screen)
        }
    }
}
