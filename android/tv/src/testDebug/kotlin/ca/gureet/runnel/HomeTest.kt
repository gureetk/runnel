// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel

import android.view.KeyEvent
import androidx.compose.runtime.*
import androidx.compose.ui.input.key.Key
import androidx.compose.ui.test.*
import androidx.compose.ui.unit.dp
import ca.gureet.runnel.core.*
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test

/** The rows of Home, with more cards than the screen shows. */
@OptIn(ExperimentalTestApi::class, InternalComposeTracingApi::class)
class HomeTest : TvTest() {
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

    private fun start() = ui.setContent { RunnelTheme { Frame(compact = true) {
        HomeScreen(home, open = {}, revision = revision)
    } } }

    private fun focused(title: String) = ui.onNode(isFocused()).assertTextContains(title)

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
    fun stopCounting() = Composer.setTracer(null)

    /** How many cards are composed until the screen has settled. */
    private fun cardsComposed(act: () -> Unit): Int {
        ui.waitForIdle()
        composed = 0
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
        // The first visit to a card may cost more than the later ones, and is counted too.
        for (key in listOf(Key.DirectionRight, Key.DirectionRight, Key.DirectionLeft, Key.DirectionDown, Key.DirectionRight,
            Key.DirectionDown, Key.DirectionUp, Key.DirectionUp, Key.DirectionUp, Key.DirectionRight, Key.DirectionUp)) {
            val count = cardsComposed { press(key) }
            assertTrue("$key composed $count cards", count in 1..4)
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
}
