// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel

import androidx.compose.runtime.*
import androidx.compose.ui.input.key.Key
import androidx.compose.ui.test.*
import androidx.compose.ui.unit.dp
import ca.gureet.runnel.core.*
import org.junit.Test

/** The rows of Home, with more cards than the screen shows. */
@OptIn(ExperimentalTestApi::class)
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

    private fun start() = ui.setContent { RunnelTheme { Frame(compact = true) { HomeScreen(home, open = {}) } } }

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
}
