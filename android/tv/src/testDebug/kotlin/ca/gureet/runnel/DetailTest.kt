// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel

import android.os.SystemClock
import android.view.KeyEvent
import android.view.inspector.WindowInspector
import androidx.compose.runtime.*
import androidx.compose.ui.input.key.Key
import androidx.compose.ui.test.*
import ca.gureet.runnel.core.*
import org.junit.Assert.*
import org.junit.Test

@OptIn(ExperimentalTestApi::class)
class DetailTest : TvTest() {
    private val person = User(1, "Iris", false)
    private val home = Home(person, listOf(person), "TV", Destination("Juniper", "http://192.0.2.10:8610", "1", "one"),
        listOf(LocalLibrary(1, "Stories", LibraryKind.SHOWS, true, 2, 1, emptyList())))
    private fun image(color: String) = CardImage("placeholder", listOf(300), color = color)
    private val film = ItemPage(HomeCard(ItemCard(1, ItemType.MOVIE, 1, title = "The Winter Post",
        year = 2024, runtimeMs = 6_240_000, rating = 8.1, contentRating = "PG", genres = listOf("Drama", "Adventure"),
        overview = "A letter arrives forty years late. Mira follows its return address to the last village on the northern line.",
        images = mapOf("backdrop" to image("#576f86")), seq = 1), ChangedState(1, 1_980_000, seq = 1)))
    private val episodes = listOf(
        Episode(30, 10, 1, 1, "The Breakwater", played = true, thumb = image("#5e746a")),
        Episode(31, 10, 1, 2, "A Silver Thread", positionMs = 480_000, thumb = image("#435976")),
        Episode(32, 10, 1, null, "Interlude", order = 2.5, thumb = image("#786657")),
        Episode(33, 11, 2, 1, "On the Water", end = 2, thumb = image("#425864")),
        Episode(34, 12, 0, 2, "The Long Day", available = false, thumb = image("#684a51")),
    ).map { it.copy(runtimeMs = 1_440_000, date = "2021-04-12",
        overview = "An old map turns up in the archives, sending the team back to the river.") }
    private val series = ItemPage(HomeCard(ItemCard(2, ItemType.SERIES, 1, title = "Blue Meridian",
        year = 2021, rating = 7.6, contentRating = "TV-14", genres = listOf("Drama"), counts = CardCounts(4, 2),
        overview = "Two surveyors follow a river from the mountains to the coast and trace the changing lives of the people along its banks.",
        images = mapOf("backdrop" to image("#35646e")), seq = 2), listedAt = 123), episodes)

    private fun ok() = press(Key.DirectionCenter)
    private fun right() = press(Key.DirectionRight)
    private fun down() = press(Key.DirectionDown)
    private fun up() = press(Key.DirectionUp)
    private fun focused(text: String) = ui.onNode(isFocused()).assertTextContains(text).assertIsDisplayed()

    // The long press starts on an episode, but its repeats and release go to the new window.
    private fun sendOk(action: Int, downTime: Long, repeat: Int = 0) {
        ui.runOnIdle {
            val event = KeyEvent(downTime, SystemClock.uptimeMillis(), action, KeyEvent.KEYCODE_DPAD_CENTER, repeat)
            WindowInspector.getGlobalWindowViews().last { it.isShown }.dispatchKeyEvent(event)
        }
    }

    private fun hold(text: String, option: String) {
        ui.onNodeWithText(text).assertIsFocused()
        val start = SystemClock.uptimeMillis()
        sendOk(KeyEvent.ACTION_DOWN, start)
        ui.mainClock.advanceTimeBy(1200)
        ui.onNodeWithText(option).assertIsFocused()
        for (repeat in 1..3) sendOk(KeyEvent.ACTION_DOWN, start, repeat)
        sendOk(KeyEvent.ACTION_UP, start)
        ui.waitForIdle()
    }

    private fun dismiss(text: String) {
        ui.onNodeWithText(text).assertIsFocused().performKeyInput { pressKey(Key.Back) }
        ui.waitForIdle()
    }

    @Test
    fun heldOkNeedsAFreshPressToMarkTheEpisode() {
        val changes = mutableListOf<PageChange>()
        ui.setContent { RunnelTheme { Frame(true) {
            DetailScreen(home, series, 31L) { changes.add(it) }
        } } }
        hold("2. A Silver Thread", "Play")
        assertEquals(emptyList<PageChange>(), changes)
        repeat(2) { ui.onAllNodes(isFocused()).onLast().performKeyInput { pressKey(Key.DirectionDown) } }
        ui.onNodeWithText("Mark as played").assertIsFocused()
        val start = SystemClock.uptimeMillis()
        sendOk(KeyEvent.ACTION_DOWN, start)
        sendOk(KeyEvent.ACTION_UP, start)
        ui.waitForIdle()
        assertEquals(listOf(PageChange(31, ItemChange.PLAYED, true)), changes)
        focused("2. A Silver Thread")
    }

    @Test fun paper() = detail(Colorway.Paper)
    @Test fun lagoon() = detail(Colorway.Lagoon)

    private fun detail(theme: Colorway) {
        var current by mutableStateOf(film)
        var away by mutableStateOf(false)
        val requests = mutableListOf<PageChange>()
        val plays = mutableListOf<Pair<Long, Boolean>>()
        val details = object : Details { override fun play(id: Long, fromStart: Boolean) { plays.add(id to fromStart) } }
        ui.setContent { RunnelTheme(theme) { Frame(true) {
            key(current.item.card.id) { DetailScreen(home.copy(serverAway = away), current, null, details = details) { requests.add(it) } }
        } } }
        fun shot(name: String) = screenshot("${theme.name.lowercase()}-detail-$name").recycle()
        focused("Resume · 1 h 11 min left")
        shot("film")
        ok()
        right()
        ui.onNodeWithContentDescription("Play from the beginning").assertIsFocused()
        ok()
        assertEquals(listOf(1L to false, 1L to true), plays)
        right()
        ui.onNodeWithContentDescription("Add to My list").assertIsFocused()
        ok()
        assertEquals(PageChange(1, ItemChange.LIST, true), requests.single())
        ui.onNodeWithContentDescription("Add to My list").assertIsFocused()
        ui.runOnIdle { current = film.copy(item = film.item.copy(listedAt = 123)) }
        ui.onNodeWithContentDescription("Remove from My list").assertIsFocused()
        shot("listed")
        right()
        ok()
        assertEquals(PageChange(1, ItemChange.PLAYED, true), requests.last())
        ui.runOnIdle { away = true }
        ok()
        ui.onNodeWithText("The server is away. You can browse; playing needs the server.").assertIsDisplayed()
        assertEquals(2, requests.size)
        shot("offline")
        dismiss("OK")
        ui.onNodeWithContentDescription("Mark as played").assertIsFocused()
        repeat(3) { press(Key.DirectionLeft) }
        ok()
        ui.onNodeWithText("The server is away. You can browse; playing needs the server.").assertIsDisplayed()
        dismiss("OK")
        assertEquals(2, plays.size)
        ui.runOnIdle { away = false; current = film.copy(item = film.item.copy(available = false)) }
        focused("Not available").assertIsNotEnabled()
        shot("unavailable")
        ui.runOnIdle { current = series }
        focused("Play S1 E2 · 16 min left")
        shot("series")
        right()
        right()
        ok()
        ui.onNodeWithText("Cancel").assertIsFocused()
        shot("confirm")
        dismiss("Cancel")
        ui.onNodeWithContentDescription("Mark the series as played").assertIsFocused()
        ok()
        ui.onNodeWithText("Cancel").performKeyInput { pressKey(Key.DirectionDown) }
        ui.onNode(hasText("Mark the series as played") and isFocused())
            .performKeyInput { pressKey(Key.DirectionCenter) }
        assertEquals(PageChange(2, ItemChange.PLAYED, true), requests.last())
        right()
        ui.onNodeWithContentDescription("Play from the first episode").assertIsFocused()
        ok()
        assertEquals(30L to true, plays.last())
        down()
        focused("Season 1 · 2 unwatched")
        down()
        focused("2. A Silver Thread")
        shot("episodes")
        ok()
        assertEquals(31L to false, plays.last())
        hold("2. A Silver Thread", "Play")
        shot("options")
        dismiss("Play")
        focused("2. A Silver Thread")
        hold("2. A Silver Thread", "Play")
        ui.onNodeWithText("Play").performKeyInput { pressKey(Key.DirectionDown); pressKey(Key.DirectionCenter) }
        assertEquals(31L to true, plays.last())
        hold("2. A Silver Thread", "Play")
        ui.onNodeWithText("Play").performKeyInput { repeat(2) { pressKey(Key.DirectionDown) } }
        ui.onNodeWithText("Mark as played").performKeyInput { pressKey(Key.DirectionCenter) }
        assertEquals(PageChange(31, ItemChange.PLAYED, true), requests.last())
        // Simulate a committed update that inserts an episode before the focused one.
        ui.runOnIdle { current = series.copy(episodes = listOf(episodes.first().copy(id = 29, number = 0)) +
            episodes.map { if (it.id == 31L) it.copy(played = true, positionMs = 0, title = "Silver Thread") else it }) }
        focused("2. Silver Thread")
        down()
        focused("Interlude")
        shot("unnumbered")
        repeat(4) { up() }
        right()
        ok()
        right()
        right()
        focused("Mark season 2 as played")
        ok()
        assertEquals(PageChange(11, ItemChange.PLAYED, true), requests.last())
        down()
        focused("1–2. On the Water")
        shot("range")
        up()
        right()
        ok()
        down()
        focused("Special 2. The Long Day")
        shot("special")
        ui.runOnIdle { current = series.copy(episodes = listOf(episodes[1].copy(absolute = 214))) }
        focused("E 214. A Silver Thread")
        up()
        focused("Play E 214 · 16 min left")
        ui.onNodeWithText("Season 1", substring = true).assertDoesNotExist()
        shot("running")
        down()
        focused("E 214. A Silver Thread")
        up()
        ui.runOnIdle { current = series.copy(episodes = episodes.map { it.copy(played = true, positionMs = 0) }) }
        focused("Play from start")
        ui.onNodeWithText("0 unwatched", substring = true).assertDoesNotExist()
        shot("complete")
        down()
        focused("Season 1")
        down()
        focused("1. The Breakwater")
        hold("1. The Breakwater", "Play")
        ui.onNodeWithText("Mark as unplayed").assertIsDisplayed()
        shot("played-options")
        dismiss("Play")
        up()
        up()
        ui.runOnIdle { current = series.copy(episodes = episodes.map { it.copy(positionMs = 0) }) }
        focused("Play S1 E2")
        shot("next")
        ui.runOnIdle { current = series.copy(episodes = listOf(episodes[3])) }
        focused("Play S2 E1–E2")
        ui.runOnIdle { current = series.copy(episodes = listOf(episodes[2].copy(positionMs = 480_000))) }
        focused("Play Interlude · 16 min left")
        ui.runOnIdle { current = series.copy(episodes = listOf(episodes[4].copy(available = true))) }
        focused("Play Special 2")
        ui.runOnIdle { current = series.copy(episodes = episodes.map { it.copy(available = false) }) }
        focused("Not available").assertIsNotEnabled()
        shot("series-away")
        // A short episode title puts the list caption over the end of the bar horizontally.
        ui.runOnIdle {
            current = series.copy(episodes = episodes.map {
                if (it.number == null) it.copy(title = "I", positionMs = 1_410_000) else it.copy(positionMs = 0)
            })
        }
        focused("Play I · 1 min left")
        right()
        ui.onNodeWithContentDescription("Remove from My list").assertIsFocused()
        shot("short-resume")
    }

    @Test
    fun seasonFocusSurvivesOtherChangesAndFallsBackWhenItsChipDisappears() {
        var current by mutableStateOf(series)
        ui.setContent { RunnelTheme { Frame(true) { DetailScreen(home, current, null) {} } } }
        down()
        focused("Season 1 · 2 unwatched")
        right()
        focused("Season 2 · 1 unwatched")
        // Moving between chips does not select one. Removing Specials must not steal focus.
        ui.runOnIdle { current = series.copy(episodes = episodes.filter { it.season != 0 }) }
        focused("Season 2 · 1 unwatched")
        ui.runOnIdle { current = series.copy(episodes = episodes.filter { it.season != 2 }) }
        focused("Season 1 · 2 unwatched")
        right()
        focused("Specials")
        press(Key.DirectionLeft)
        down()
        focused("2. A Silver Thread")
    }

    @Test
    fun zeroCountsAreOmitted() {
        val item = series.item.copy(card = series.item.card.copy(counts = CardCounts(0, 0)))
        ui.setContent { RunnelTheme { Frame(true) { DetailScreen(home, ItemPage(item), null) {} } } }
        for (count in listOf("0 seasons", "0 episodes", "0 unwatched")) {
            ui.onNodeWithText(count, substring = true).assertDoesNotExist()
        }
        ui.onNodeWithText("Drama").assertIsDisplayed()
    }

    @Test
    fun doubleEpisodesUseTheSeriesNumberingInActionsAndRows() {
        var current by mutableStateOf(series.copy(episodes = listOf(episodes[3])))
        ui.setContent { RunnelTheme { Frame(true) { DetailScreen(home, current, null) {} } } }
        focused("Play S2 E1–E2")
        // The first season holds 100 episodes. The server keeps the absolute start only.
        ui.runOnIdle { current = series.copy(episodes = listOf(episodes[3].copy(number = 13, end = 14, absolute = 113))) }
        focused("Play E 113–114")
        down()
        focused("E 113–114. On the Water")
        up()
        ui.runOnIdle { current = series.copy(episodes = listOf(episodes[4].copy(number = 1, end = 2, available = true))) }
        focused("Play Special 1–2")
        down()
        down()
        focused("Special 1–2. The Long Day")
    }

    @Test
    fun bothEpisodeShelvesPlayAndLoseTheirPageWithTheLibrary() {
        fun card(episode: Episode) = HomeCard(ItemCard(episode.id, ItemType.EPISODE, 1,
            title = episode.title, season = episode.season, episode = episode.number,
            seriesTitle = series.item.card.title, seriesId = 2, seq = 1))
        var state by mutableStateOf(home.copy(rows = HomeRows(
            continuing = listOf(card(episodes[1])), nextUp = listOf(card(episodes[3])))))
        val plays = mutableListOf<Long>()
        val details = object : Details { override fun play(id: Long, fromStart: Boolean) { plays.add(id) } }
        ui.setContent { RunnelTheme { Frame(true) {
            HomeScreen(state, open = {}, loadPage = { series }, details = details)
        } } }
        // They play at once. The series' page is what the player leaves behind.
        ok()
        assertEquals(listOf(31L), plays)
        focused("Play S1 E2 · 16 min left")
        ui.activityRule.scenario.onActivity { it.onBackPressedDispatcher.onBackPressed() }
        focused("Blue Meridian")
        down()
        ui.runOnIdle { state = state.copy(rows = state.rows.copy(nextUp = state.rows.nextUp.map { it.copy(available = false) })) }
        ok()
        // One that cannot play says so on its page.
        assertEquals(listOf(31L), plays)
        focused("1–2. On the Water")
        ui.runOnIdle { state = home.copy(libraries = emptyList()) }
        ui.onNodeWithText("Blue Meridian").assertDoesNotExist()
        ui.onNodeWithText("Home").assertIsFocused()
    }
}
