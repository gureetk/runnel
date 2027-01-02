// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel

import android.content.pm.PackageManager
import android.view.KeyEvent
import androidx.compose.runtime.*
import androidx.compose.ui.input.key.Key
import androidx.compose.ui.semantics.SemanticsProperties
import androidx.compose.ui.test.*
import androidx.compose.ui.unit.dp
import ca.gureet.runnel.core.*
import coil3.ColorImage
import coil3.ImageLoader
import coil3.SingletonImageLoader
import coil3.annotation.DelicateCoilApi
import coil3.decode.DataSource
import coil3.intercept.Interceptor
import coil3.request.SuccessResult
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test
import org.robolectric.Shadows.shadowOf
import org.robolectric.shadows.ShadowLooper

/** The rows of Home, with more cards than the screen shows. */
@OptIn(ExperimentalTestApi::class, InternalComposeTracingApi::class, DelicateCoilApi::class)
open class HomeTest : TvTest() {
    /** Where Compose sees a TV, it brings what takes the focus to a third of the way down, and not only into view. */
    protected open val television = false

    private fun cards(name: String, first: Long, count: Int, type: ItemType = ItemType.MOVIE) = List(count) {
        val id = first + it
        HomeCard(ItemCard(id, type, 1, title = "$name ${it + 1}", sortTitle = "$name $id", runtimeMs = 3_600_000L,
            images = mapOf("backdrop" to image(id, 780, 1280), "thumb" to image(id, 440, 780), "poster" to image(id, 342, 500)), seq = id),
            ChangedState(id, positionMs = if (name == "Continue") 60_000 else 0, seq = id))
    }

    private fun image(id: Long, vararg widths: Int) =
        CardImage("%032x".format(id * 10 + widths.first() % 10), widths.toList(), color = "#35566d")

    private val full = HomeRows(cards("Pick", 1, 2), cards("Continue", 100, 20), cards("Next", 200, 20),
        cards("Recent", 300, 20), cards("Listed", 400, 20))
    private var home by mutableStateOf(Home(User(1, "Iris", false), listOf(User(1, "Iris", false)), "Studio TV",
        Destination("Juniper", "http://192.0.2.10:8610", "0.4.0", "first"),
        listOf(LocalLibrary(1, "Films", LibraryKind.MOVIES, true, 200, 0, emptyList())), rows = full))

    private var revision by mutableIntStateOf(0)
    private var shown by mutableStateOf(true)
    private var place = HomePlace()

    // What is asked of Coil, which answers at once. Every card asks for its picture as it is first composed.
    private val asked = mutableListOf<String>()
    private val sizes = mutableListOf<coil3.size.Size>()

    private fun answerPictures() {
        shadowOf(ui.activity.packageManager).setSystemFeature(PackageManager.FEATURE_LEANBACK, television)
        SingletonImageLoader.setUnsafe(ImageLoader.Builder(ui.activity).components {
            add(Interceptor { chain ->
                asked += chain.request.data.toString()
                sizes += chain.size
                SuccessResult(ColorImage(0xff336699.toInt(), 10, 10), chain.request, DataSource.MEMORY)
            })
        }.build())
    }

    private fun start() {
        answerPictures()
        ui.setContent { RunnelTheme { Frame(compact = true) {
            if (shown) HomeScreen(home, open = {}, revision = revision, place = place, loadGrid = { _, index, _ ->
                val offset = (index / 6 - 1).coerceAtLeast(0) * 6
                GridPage(library.size, offset, index, library.drop(offset).take(24))
            })
        } } }
    }

    private fun focused(title: String) = ui.onNode(isFocused()).assertTextContains(title).assertIsDisplayed()

    private fun back() {
        ui.activityRule.scenario.onActivity { it.onBackPressedDispatcher.onBackPressed() }
        ui.waitForIdle()
    }

    /** What a picture takes in memory: as large as it has to be to fill its place, with four bytes for each dot. */
    private fun bytes(of: String, place: coil3.size.Size): Long {
        val (width, height) = (place.width as coil3.size.Dimension.Pixels).px to (place.height as coil3.size.Dimension.Pixels).px
        val shape = if (of.substringAfterLast('/').toInt() in listOf(342, 500)) 2.0 / 3 else 16.0 / 9
        val filled = maxOf(width.toDouble(), height * shape)
        return Math.round(filled) * Math.round(filled / shape) * 4
    }

    @Test
    fun picturesAreAskedForAndDecodedAtTheSizeTheyAreShown() {
        start()
        val first = asked.zip(sizes) { url, size -> bytes(url, size) }
        // Two dots to a dp on a TV's screen, and the server has the widths 440, 780 and 1280, and 342 and 500.
        fun places() = asked.zip(sizes) { url, size -> url.substringAfterLast('/').toInt() to size.toString() }.toSet()
        for (row in 1..4) press(Key.DirectionDown)
        for (card in 1..25) press(Key.DirectionRight)
        assertEquals(setOf(1280 to coil3.size.Size(850, 360).toString(), 440 to coil3.size.Size(440, 248).toString(),
            342 to coil3.size.Size(264, 396).toString()), places())
        val total = first.sum() / 1_000
        assertTrue("$total KB for ${first.size} pictures", first.size <= 12 && total <= 6_800)
    }

    @Test
    fun aGenrePageLoadsThePicturesOfTheRowsAroundTheFocus() {
        answerPictures()
        val libraries = (1L..4L).map { LocalLibrary(it, "Library $it", LibraryKind.MOVIES, true, 20, 0, emptyList()) }
        ui.setContent { RunnelTheme { Frame(compact = true) {
            GenreScreen(home.copy(libraries = libraries), Genre("Drama", 80, libraries.map { it.id }), 0, remember { DetailPlace() },
                remember { object : Details {} }, { query, _, _ -> cards("Film ${query.libraryId}", query.libraryId * 100, 20).let { GridPage(20, 0, 0, it) } },
                {}, { _, _ -> }, {}, {})
        } } }
        fun rows() = asked.map { it.substringBeforeLast('/').takeLast(8).toLong(16) / 1_000 }.toSet()
        focused("Film 1 1")
        assertEquals("the first row and the one below it", setOf(1L, 2L), rows())
        press(Key.DirectionDown)
        focused("Film 2 1")
        assertEquals(setOf(1L, 2L, 3L), rows())
        repeat(2) { press(Key.DirectionDown) }
        focused("Film 4 1")
        assertEquals(setOf(1L, 2L, 3L, 4L), rows())
    }

    @Test
    fun twoPicksShareTheWidthAndOneKeepsItsSize() {
        start()
        press(Key.DirectionUp)
        focused("Pick 1").assertLeftPositionInRootIsEqualTo(48.dp).assertWidthIsEqualTo(425.dp)
        press(Key.DirectionLeft)
        focused("Pick 1")
        press(Key.DirectionRight)
        focused("Pick 2").assertLeftPositionInRootIsEqualTo(487.dp).assertWidthIsEqualTo(425.dp)
        press(Key.DirectionRight)
        focused("Pick 2")
        // The row is remembered as a whole, also by the one below it.
        press(Key.DirectionDown)
        focused("Continue 1")
        press(Key.DirectionUp)
        focused("Pick 2")
        // The one that was in focus is gone: its neighbour has the row, and the focus.
        ui.runOnIdle { home = home.copy(rows = full.copy(picks = full.picks.take(1))) }
        focused("Pick 1").assertLeftPositionInRootIsEqualTo(48.dp).assertWidthIsEqualTo(425.dp)
        press(Key.DirectionRight)
        focused("Pick 1")
        ui.runOnIdle { home = home.copy(rows = full.copy(picks = emptyList())) }
        focused("Continue 1")
        ui.onNodeWithText("Pick 1").assertDoesNotExist()
        press(Key.DirectionUp)
        ui.onNodeWithText("Home").assertIsFocused()
    }

    // Compose tells a tracer the name of each function that it runs. The app needs nothing for it.
    private var composed = 0

    @After
    fun stopCounting() {
        Composer.setTracer(null)
        SingletonImageLoader.reset()
    }

    /** How many cards are composed until the screen has settled. */
    private fun cardsComposed(act: () -> Unit): Int {
        ui.waitForIdle()
        composed = 0
        asked.clear()
        Composer.setTracer(object : CompositionTracer {
            override fun traceEventStart(key: Int, dirty1: Int, dirty2: Int, info: String) {
                if (info.startsWith("ca.gureet.runnel.HomeTile ")) composed++
            }
            override fun traceEventEnd() = Unit
            override fun isTraceInProgress() = true
        })
        act()
        ui.waitForIdle()
        Composer.setTracer(null)
        return composed
    }

    @Test
    fun aPressComposesOnlyTheCardsThatItChanges() {
        start()
        focused("Continue 1")
        for (key in listOf(Key.DirectionRight, Key.DirectionRight, Key.DirectionLeft, Key.DirectionDown, Key.DirectionRight,
            Key.DirectionDown, Key.DirectionUp, Key.DirectionUp, Key.DirectionUp, Key.DirectionRight, Key.DirectionUp)) {
            val count = cardsComposed { press(key) }
            // A card that comes into view is composed for the first time. The others are there already.
            val again = count - asked.size
            assertTrue("$key composed $again cards again", again in 1..4)
            assertTrue("$key brought ${asked.size} cards", asked.size <= 16)
        }
    }

    @Test
    fun aRefreshWithTheSameRowsComposesNoCard() {
        start()
        press(Key.DirectionRight)
        val count = cardsComposed {
            ui.runOnIdle {
                revision++
                home = home.copy(rows = full.copy(recent = full.recent.map { it.copy(card = it.card.copy()) }))
            }
        }
        assertEquals(0, count)
        focused("Continue 2")
    }

    @Test
    fun aCardThatGoesJustAfterItTookTheFocusGivesItToTheOneInItsPlace() {
        start()
        repeat(2) { press(Key.DirectionRight) }
        focused("Continue 3")
        // The focus moves and the card goes before the screen is composed again.
        ui.runOnUiThread {
            press(KeyEvent.KEYCODE_DPAD_RIGHT)
            home = home.copy(rows = full.copy(continuing = full.continuing.filter { it.card.id != 103L }))
        }
        ui.waitForIdle()
        focused("Continue 5")
        press(Key.DirectionLeft)
        focused("Continue 3")
    }

    private fun press(code: Int) {
        sendKey(KeyEvent.ACTION_DOWN, code)
        sendKey(KeyEvent.ACTION_UP, code)
    }

    @Test
    fun aRowDownInALibraryAsksOnlyForThePicturesOfTheRowThatComes() {
        start()
        back()
        press(Key.DirectionRight)
        ui.onNodeWithText("Films").assertIsFocused()
        press(Key.DirectionCenter)
        focused("Recent 301")
        for (row in 1..12) {
            val count = cardsComposed { press(Key.DirectionDown) }
            focused("Recent ${301 + row * 6}")
            assertTrue("$count cards and ${asked.size} pictures at row $row", asked.size <= 6 && count <= 20)
        }
        for (row in 11 downTo 1) {
            val count = cardsComposed { press(Key.DirectionUp) }
            focused("Recent ${301 + row * 6}")
            assertTrue("$count cards and ${asked.size} pictures back at row $row", asked.size <= 6 && count <= 20)
        }
    }

    private val library = cards("Recent", 1_000, 500).mapIndexed { at, it -> it.copy(card = it.card.copy(title = "Recent ${301 + at}")) }

    /** The most that fits with a row more: seven posters in each of two rows, and four wide cards in another. */
    private val fits = 7 + 7 + 4

    @Test
    fun comingBackToHomeComposesWhatTheScreenShows() {
        start()
        press(Key.DirectionRight)
        val first = cardsComposed {
            ui.runOnIdle { shown = false }
            ui.waitForIdle()
            ui.runOnIdle { shown = true }
        }
        assertTrue("$first cards, ${asked.size} pictures", first <= fits + 2 && asked.size <= fits)
        repeat(3) { press(Key.DirectionDown) }
        focused("Listed 1")
        press(Key.DirectionCenter)
        ui.onNodeWithText("Listed 1").assertExists()
        ui.onNodeWithText("My list").assertDoesNotExist()
        val count = cardsComposed { back() }
        assertTrue("$count cards, ${asked.size} pictures", count <= fits + 2 && asked.size <= fits)
        focused("Listed 1")
    }

    @Test
    fun aCardFarDownALongRowIsFoundAgain() {
        start()
        repeat(2) { press(Key.DirectionDown) }
        focused("Recent 1")
        repeat(15) { press(Key.DirectionRight) }
        focused("Recent 16")
        // The rows beside it were left at their start, and this one is remembered where it is.
        press(Key.DirectionUp)
        focused("Next 1")
        press(Key.DirectionUp)
        focused("Continue 1")
        press(Key.DirectionUp)
        focused("Pick 1")
        repeat(3) { press(Key.DirectionDown) }
        focused("Recent 16")
        press(Key.DirectionCenter)
        back()
        focused("Recent 16")
        press(Key.DirectionRight)
        focused("Recent 17")
        // From the tabs it is the first row again, and then the same way down.
        back()
        ui.onNodeWithText("Home").assertIsFocused().assertIsDisplayed()
        press(Key.DirectionDown)
        focused("Pick 1")
        repeat(3) { press(Key.DirectionDown) }
        focused("Recent 17")
    }

    @Test
    fun theFirstFocusIsOnALongRowWhoseLastCardIsOutOfView() {
        val place = HomePlace()
        place.last[HomeRow.Continuing] = "Continuing:117"
        this.place = place
        start()
        focused("Continue 18")
        press(Key.DirectionUp)
        press(Key.DirectionUp)
        ui.onNodeWithText("Home").assertIsFocused().assertIsDisplayed()
    }

    @Test
    fun aFocusedCardThatMovesInASyncStaysInViewWithTheFocus() {
        start()
        press(Key.DirectionDown)
        press(Key.DirectionRight)
        focused("Next 2")
        fun next(cards: List<HomeCard>) {
            ui.runOnIdle { home = home.copy(rows = home.rows.copy(nextUp = cards)) }
            ui.waitForIdle()
        }
        val card = full.nextUp[1]
        next(full.nextUp - card + card)
        focused("Next 2")
        press(Key.DirectionLeft)
        focused("Next 20")
        press(Key.DirectionRight)
        next(listOf(card) + (full.nextUp - card))
        focused("Next 2")
        press(Key.DirectionRight)
        focused("Next 1")
        // Rows that come and go above it leave it where it is.
        ui.runOnIdle { home = home.copy(rows = home.rows.copy(picks = emptyList(), continuing = emptyList())) }
        focused("Next 1")
        ui.runOnIdle { home = home.copy(rows = home.rows.copy(picks = full.picks, continuing = full.continuing)) }
        focused("Next 1")
        press(Key.DirectionUp)
        focused("Continue 1")
    }

    @Test
    fun theFocusedRowsHeadingIsAtTheTopAndTheTabsAreAboveTheFirstRow() {
        home = home.copy(serverAway = true)
        start()
        press(Key.DirectionDown)
        for (heading in listOf("Next up", "Recently added")) {
            ui.onNodeWithText(heading).assertIsDisplayed().assertTopPositionInRootIsEqualTo(27.dp)
            ui.onNodeWithText("Try again").assertIsNotDisplayed()
            press(Key.DirectionDown)
        }
        // The last row has nothing below it to fill the screen.
        focused("Listed 1")
        ui.onNode(hasText("My list") and !hasClickAction()).assertIsDisplayed()
        repeat(4) { press(Key.DirectionUp) }
        focused("Pick 1")
        press(Key.DirectionUp)
        ui.onNodeWithText("Try again").assertIsFocused().assertIsDisplayed()
        press(Key.DirectionUp)
        ui.onNodeWithText("Home").assertIsFocused().assertTopPositionInRootIsEqualTo(29.dp)
        press(Key.DirectionDown)
        press(Key.DirectionDown)
        focused("Pick 1")
    }

    @Test
    fun theLastTileOfMyListIsReachedAndFoundAgain() {
        start()
        repeat(3) { press(Key.DirectionDown) }
        repeat(20) { press(Key.DirectionRight) }
        ui.onNodeWithText("See all").assertIsFocused().assertIsDisplayed()
        press(Key.DirectionRight)
        ui.onNodeWithText("See all").assertIsFocused()
        press(Key.DirectionUp)
        focused("Recent 1")
        press(Key.DirectionDown)
        focused("Listed 20")
    }

    @Test
    fun aLongTitleFarDownARowDoesNotPushTheNextRowDown() {
        val long = full.recent[14].let { it.copy(card = it.card.copy(title = "Recent 15 and all that came of it after the long winter")) }
        home = home.copy(rows = full.copy(recent = full.recent.map { if (it.card.id == long.card.id) long else it }))
        start()
        repeat(2) { press(Key.DirectionDown) }
        focused("Recent 1")
        val listed = hasText("My list") and !hasClickAction()
        press(Key.DirectionRight)
        val before = ui.onNode(listed).getUnclippedBoundsInRoot().top
        repeat(13) { press(Key.DirectionRight) }
        focused("Recent 15 and all that came of it after the long winter")
        ui.onNode(listed).assertTopPositionInRootIsEqualTo(before)
    }

    @Test
    fun aHeldArrowKeepsTheFocusOnACard() {
        start()
        ui.waitForIdle()
        ui.mainClock.autoAdvance = false
        fun hold(key: Int, times: Int, last: String) {
            repeat(times) {
                sendKey(KeyEvent.ACTION_DOWN, key, it)
                ShadowLooper.idleMainLooper()
                // A frame for each repeat, which is faster than a row scrolls.
                ui.mainClock.advanceTimeByFrame()
                val text = ui.onNode(isFocused()).fetchSemanticsNode().config[SemanticsProperties.Text].first().text
                assertTrue("The focus is on $text", text.substringBefore(' ') in listOf("Pick", "Continue", "Next", "Recent", "Listed"))
            }
            sendKey(KeyEvent.ACTION_UP, key)
            ui.mainClock.advanceTimeBy(1_000)
            focused(last)
        }
        hold(KeyEvent.KEYCODE_DPAD_RIGHT, 30, "Continue 20")
        hold(KeyEvent.KEYCODE_DPAD_DOWN, 10, "Listed 1")
        hold(KeyEvent.KEYCODE_DPAD_RIGHT, 12, "Listed 13")
        hold(KeyEvent.KEYCODE_DPAD_UP, 4, "Pick 1")
        hold(KeyEvent.KEYCODE_DPAD_DOWN, 10, "Listed 13")
        hold(KeyEvent.KEYCODE_DPAD_LEFT, 30, "Listed 1")
    }

    @Test
    fun noTabTakesTheFocusOnTheWayBackToACard() {
        start()
        repeat(2) { press(Key.DirectionDown) }
        press(Key.DirectionCenter)
        ui.mainClock.autoAdvance = false
        ui.activityRule.scenario.onActivity { it.onBackPressedDispatcher.onBackPressed() }
        repeat(5) {
            ShadowLooper.idleMainLooper()
            val text = ui.onNode(isFocused()).fetchSemanticsNode().config[SemanticsProperties.Text].first().text
            assertTrue("The focus is on $text", text == if (it == 0) "Play" else "Recent 1")
            ui.mainClock.advanceTimeByFrame()
        }
    }
}

class HomeOnATelevisionTest : HomeTest() {
    override val television = true
}
