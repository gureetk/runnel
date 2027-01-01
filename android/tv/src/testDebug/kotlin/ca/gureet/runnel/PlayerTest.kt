// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel

import android.view.KeyEvent
import android.view.accessibility.AccessibilityManager
import androidx.activity.ComponentActivity
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.runtime.*
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.test.*
import ca.gureet.runnel.core.*
import java.util.TimeZone
import org.junit.Assert.assertEquals
import org.junit.Before
import org.junit.Test
import org.robolectric.Shadows.shadowOf

/** The player's screen and keys, over a playback that is only written down. */
@OptIn(ExperimentalTestApi::class)
class PlayerTest : TvTest() {
    private val person = User(1, "Iris", false)
    private val home = Home(person, listOf(person), "epoch-one", Destination("Juniper", "http://192.0.2.10:8610", "0.1.0", "alpha"), emptyList())
    private val surround = AudioTrack(1, codec = "eac3", channels = 6, lang = "eng", default = true)
    private val stereo = AudioTrack(2, codec = "aac", channels = 2, lang = "jpn")
    private val talk = AudioTrack(3, codec = "aac", channels = 2, lang = "eng", comment = true)
    private val full = SubtitleTrack(4, codec = "subrip", lang = "eng", title = "Full", default = true)
    private val sdh = SubtitleTrack(5, codec = "subrip", lang = "eng", hearingImpaired = true)
    private val file = MediaFile(70, container = "matroska", durationMs = 1_440_000, video = VideoTrack("h264", width = 1920, height = 1080),
        audio = listOf(surround, stereo, talk), subtitles = listOf(full, sdh),
        chapters = listOf(Chapter(0, "Opening"), Chapter(172_000), Chapter(446_000, "The Watch"), Chapter(1_008_000), Chapter(1_267_000, "Credits")))
    private val detail = ItemDetail(32, 1, listOf(file), type = ItemType.EPISODE, title = "The Quiet Morning", seriesId = 20,
        seriesTitle = "Harbor Lantern", seasonId = 21, season = 1, episode = 5, next = NextEpisode(33, "Low Water", 1, 6), prefsFallback = emptyList())
    private val playing = PlayerState(PlayPhase.PLAYING, detail, detail.version(null), positionMs = 518_000, bufferedMs = 749_000,
        audio = surround, subtitles = full, startedMs = 640)

    private var state by mutableStateOf(playing)
    private var watching by mutableStateOf(Watching())
    private val place = PlayerPlace()
    private val did = mutableListOf<String>()
    private val actions = object : PlayerActions {
        override fun pause(paused: Boolean) { did.add(if (paused) "pause" else "play"); state = state.copy(paused = paused) }
        override fun steer(byMs: Long) { did.add("${byMs / 1000}"); state = state.copy(targetMs = state.placeMs + byMs) }
        override fun settle(): Boolean {
            val to = state.targetMs ?: return false
            did.add("go")
            state = state.copy(positionMs = to, targetMs = null)
            return true
        }
        override fun audio(track: AudioTrack) { did.add("audio ${track.idx}"); state = state.copy(audio = track) }
        override fun subtitles(pick: SubtitlePick) { did.add(pick.toString().substringBefore('(').substringBefore('@').substringAfterLast('.')) }
        override fun watch(watching: Watching) { this@PlayerTest.watching = watching }
        override fun stay() { did.add("stay"); state = state.copy(staying = true) }
        override fun next() { did.add("next") }
        override fun retry() { did.add("retry") }
        override fun playAsItIs() { did.add("as it is") }
        override fun leave() { did.add("leave") }
        override suspend fun stats() = EngineStats("mediacodec", true, 3, 1920, 1080, 4_200_000)
    }

    @Before fun zone() = TimeZone.setDefault(TimeZone.getTimeZone("UTC"))

    private fun start(theme: Colorway = Colorway.Paper) {
        ui.setContent { RunnelTheme(theme) {
            Box(Modifier.fillMaxSize().background(Brush.verticalGradient(0f to Color(0xff2a4c63), 0.55f to Color(0xffc98d5f),
                0.56f to Color(0xff24505c), 1f to Color(0xff0d2b33)))) {
                PlayerScreen(home, state, place, watching, actions, now = { 20 * 3_600_000L + 45 * 60_000 })
            }
        } }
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
    private fun back() = key(KeyEvent.KEYCODE_BACK)
    private fun named(text: String) = ui.onAllNodes(isFocused()).onLast().assertContentDescriptionEquals(text)
    private fun focused(text: String) = ui.onAllNodes(isFocused()).onLast().assertTextContains(text).assertIsDisplayed()

    @Test
    fun okPausesAndTheSamePressDoesNotPlayAgain() {
        start()
        named("Player")
        ui.onNodeWithText("Harbor Lantern").assertDoesNotExist()
        for (repeat in 0..4) sendKey(KeyEvent.ACTION_DOWN, KeyEvent.KEYCODE_DPAD_CENTER, repeat)
        sendKey(KeyEvent.ACTION_UP, KeyEvent.KEYCODE_DPAD_CENTER)
        ui.waitForIdle()
        assertEquals(listOf("pause"), did)
        named("Play")
        // Paused, the controls stay.
        ui.mainClock.advanceTimeBy(20_000)
        ui.onNodeWithText("Harbor Lantern").assertIsDisplayed()
        ok()
        assertEquals(listOf("pause", "play"), did)
        named("Pause")
        ui.mainClock.advanceTimeBy(3_900)
        ui.onNodeWithText("Harbor Lantern").assertIsDisplayed()
        ui.mainClock.advanceTimeBy(1_000)
        ui.waitForIdle()
        ui.onNodeWithText("Harbor Lantern").assertDoesNotExist()
        named("Player")
    }

    @Test
    fun arrowsMoveAlongTheBarAndHoldingGoesFaster() {
        start()
        left()
        named("Position")
        assertEquals(listOf("-10"), did)
        ui.onNodeWithText("Chapter 3 · The Watch", useUnmergedTree = true).assertExists()
        did.clear()
        for (repeat in 0..14) sendKey(KeyEvent.ACTION_DOWN, KeyEvent.KEYCODE_DPAD_RIGHT, repeat)
        sendKey(KeyEvent.ACTION_UP, KeyEvent.KEYCODE_DPAD_RIGHT)
        ui.waitForIdle()
        // Every other repeat counts. From the tenth on the whole episode would take 120 of them.
        assertEquals(List(5) { "10" } + List(3) { "12" }, did)
        ok()
        assertEquals("go", did.last())
        named("Position")
        // With nothing to go to, OK pauses here too.
        ok()
        assertEquals("pause", did.last())
        down()
        named("Play")
        right(2)
        named("Forward 30 seconds")
        ok()
        assertEquals("30", did.last())
        right()
        named("Audio")
        right(5)
        named("More")
        up()
        named("Position")
        up()
        named("Position")
    }

    @Test
    fun backHidesTheControlsAndThenLeaves() {
        start()
        down()
        named("Pause")
        back()
        assertEquals(emptyList<String>(), did)
        named("Player")
        back()
        assertEquals(listOf("leave"), did)
    }

    @Test
    fun theRemotesOwnKeysDoAsTheButtons() {
        start()
        key(KeyEvent.KEYCODE_MEDIA_FAST_FORWARD)
        named("Position")
        key(KeyEvent.KEYCODE_MEDIA_REWIND)
        key(KeyEvent.KEYCODE_MEDIA_PLAY_PAUSE)
        key(KeyEvent.KEYCODE_MEDIA_PLAY)
        key(KeyEvent.KEYCODE_MEDIA_PAUSE)
        key(KeyEvent.KEYCODE_MEDIA_NEXT)
        assertEquals(listOf("30", "-10", "pause", "play", "pause", "next"), did)
    }

    @Test
    fun aTrackIsPickedAndItsButtonKeepsTheFocus() {
        start()
        down()
        right(3)
        ok()
        focused("English · 5.1").assertIsSelected()
        down()
        focused("Japanese · Stereo").assertIsNotSelected()
        down()
        focused("English · Commentary")
        up()
        ok()
        assertEquals(listOf("audio 2"), did)
        named("Audio")
        // Nothing hides while a panel is open.
        right()
        ok()
        focused("English").assertIsSelected()
        ui.mainClock.advanceTimeBy(20_000)
        up()
        focused("Off")
        // What a pick is kept for: the season, the specials alone, or the series where the server knows no more.
        fun kept(detail: ItemDetail, line: String) {
            ui.runOnIdle { state = state.copy(detail = detail) }
            ui.onNodeWithText(line).assertExists()
        }
        kept(detail.copy(season = 0), "Remembered for the specials of Harbor Lantern.")
        kept(detail.copy(prefsFallback = null), "Remembered for every episode of Harbor Lantern.")
        kept(detail, "Remembered for season 1 of Harbor Lantern, and for its seasons without a choice of their own.")
        down(3)
        focused("Forced only")
        ok()
        assertEquals("ForcedOnly", did.last())
        named("Subtitles")
    }

    @Test
    fun theSubtitlesAreSetOverThePausedPicture() {
        start()
        down()
        right(4)
        ok()
        down(9)
        focused("Subtitle appearance")
        ok()
        assertEquals(listOf("pause"), did)
        focused("Default")
        right()
        focused("Larger")
        assertEquals(SubtitleSize.Larger, watching.size)
        back()
        assertEquals(listOf("pause", "play"), did)
        named("Subtitles")
        // What was paused before stays so.
        up(); ok()
        down(); right(4); ok(); down(9); ok(); back()
        assertEquals(listOf("pause", "play", "pause", "pause"), did)
    }

    @Test
    fun theOfferTakesTheFocusButNotAHeldPress() {
        start()
        down()
        sendKey(KeyEvent.ACTION_DOWN, KeyEvent.KEYCODE_DPAD_CENTER)
        ui.runOnIdle { state = state.copy(positionMs = 1_428_000) }
        ui.waitForIdle()
        sendKey(KeyEvent.ACTION_DOWN, KeyEvent.KEYCODE_DPAD_CENTER, 1)
        sendKey(KeyEvent.ACTION_UP, KeyEvent.KEYCODE_DPAD_CENTER)
        ui.waitForIdle()
        assertEquals(emptyList<String>(), did)
        focused("Play now")
        ui.onNodeWithText("Starts in 12 s").assertIsDisplayed()
        // The controls go by themselves, and the offer stays.
        ui.mainClock.advanceTimeBy(5_000)
        ui.waitForIdle()
        focused("Play now")
        ui.onNodeWithText("Harbor Lantern").assertDoesNotExist()
        down()
        named("Position")
        up()
        focused("Play now")
        ok()
        assertEquals(listOf("next"), did)
        right()
        focused("Hide")
        ok()
        assertEquals(listOf("next", "stay"), did)
        ui.onNodeWithText("Up next").assertDoesNotExist()
        named("Pause")
    }

    @Test
    fun theOfferIsStillPlayedAfterTheControlsHaveGone() {
        start()
        down()
        ui.runOnIdle { state = state.copy(positionMs = 1_428_000) }
        ui.waitForIdle()
        ui.mainClock.advanceTimeBy(5_000)
        ui.waitForIdle()
        ui.onNodeWithText("Harbor Lantern").assertDoesNotExist()
        right()
        focused("Hide")
        left()
        focused("Play now")
        ok()
        assertEquals(listOf("next"), did)
    }

    @Test
    fun aPanelGoesWithItsFileAndStaysAway() {
        start()
        down()
        right(3)
        ok()
        focused("English · 5.1")
        ui.runOnIdle { state = PlayerState(detail = detail) }
        ui.waitForIdle()
        ui.runOnIdle { state = playing }
        ui.waitForIdle()
        ui.onNodeWithText("Japanese · Stereo").assertDoesNotExist()
        named("Audio")
    }

    @Test
    fun nextKeepsTheFocusUntilTheLastEpisode() {
        start()
        down()
        right(5)
        named("Next episode")
        ok()
        ui.runOnIdle { state = PlayerState() }
        ui.waitForIdle()
        // A second press while the next one opens asks for nothing else.
        named("Next episode")
        ok()
        assertEquals(listOf("next", "next"), did)
        ui.runOnIdle { state = playing.copy(detail = detail.copy(next = null)) }
        ui.waitForIdle()
        named("Pause")
    }

    @Test
    fun whateverPausedItTheControlsShowIt() {
        start()
        ui.runOnIdle { state = state.copy(paused = true) }
        ui.waitForIdle()
        named("Play")
        // Back still takes them away from a paused picture.
        back()
        named("Player")
        ui.onNodeWithText("Harbor Lantern").assertDoesNotExist()
    }

    @Test
    fun theRemotesOwnKeysWorkInAPanelToo() {
        start()
        down()
        right(3)
        ok()
        key(KeyEvent.KEYCODE_MEDIA_PLAY_PAUSE)
        key(KeyEvent.KEYCODE_MEDIA_FAST_FORWARD)
        assertEquals(listOf("pause", "30"), did)
        focused("English · 5.1")
        back()
        named("Audio")
    }

    @Test
    fun aHeldPressDoesNotTryAgain() {
        start()
        down()
        sendKey(KeyEvent.ACTION_DOWN, KeyEvent.KEYCODE_DPAD_CENTER)
        ui.runOnIdle { state = state.copy(phase = PlayPhase.FAILED, failure = PlayFailure(PlayProblem.STREAM)) }
        ui.waitForIdle()
        for (repeat in 1..3) sendKey(KeyEvent.ACTION_DOWN, KeyEvent.KEYCODE_DPAD_CENTER, repeat)
        sendKey(KeyEvent.ACTION_UP, KeyEvent.KEYCODE_DPAD_CENTER)
        ui.waitForIdle()
        focused("Try again")
        assertEquals(emptyList<String>(), did)
        ok()
        assertEquals(listOf("retry"), did)
    }

    @Test
    fun theOfferLeavesSomeoneWhoIsSeekingAlone() {
        start()
        right()
        ui.runOnIdle { state = state.copy(positionMs = 1_428_000, targetMs = null) }
        ui.waitForIdle()
        ui.onNodeWithText("Up next").assertIsDisplayed()
        named("Position")
        left()
        ui.onNodeWithText("Up next").assertDoesNotExist()
        named("Position")
    }

    @Test
    fun withTheSettingOffNothingIsCounted() {
        watching = Watching(nextByItself = false)
        state = playing.copy(positionMs = 1_428_000)
        start()
        focused("Play now")
        ui.onNodeWithText("Starts in", substring = true).assertDoesNotExist()
        back()
        assertEquals(listOf("leave"), did)
    }

    @Test
    fun aFailureSaysWhyAndOffersTwoWaysOn() {
        start()
        down()
        right(3)
        ok()
        // It closes the panel that was open over it.
        ui.runOnIdle { state = state.copy(phase = PlayPhase.FAILED, failure = PlayFailure(PlayProblem.DISK, "unavailable · 503")) }
        ui.waitForIdle()
        focused("Try again")
        ui.onNodeWithText("The disk holding this file is away.").assertIsDisplayed()
        key(KeyEvent.KEYCODE_MEDIA_PLAY_PAUSE)
        ok()
        down()
        focused("Back")
        ok()
        assertEquals(listOf("retry", "leave"), did)
        ui.runOnIdle { state = playing }
        ui.waitForIdle()
        named("Player")
        ok()
        assertEquals("pause", did.last())
    }

    private val busy = PlayFailure(PlayProblem.BUSY, "busy · 503", asItIs = true, reason = "slots",
        holders = listOf(SlotHolder("Noor", "Bedroom TV"), SlotHolder("Sage", "Kitchen tablet", 52_000)))

    @Test
    fun noRoomSaysWhoIsWatchingAndTheFileCanBePlayedAsItIs() {
        state = playing.copy(phase = PlayPhase.FAILED, failure = busy)
        start()
        focused("Try again")
        ui.onNodeWithText("Noor is watching on Bedroom TV.").assertIsDisplayed()
        ui.onNodeWithText("Sage has paused on Kitchen tablet.").assertIsDisplayed()
        down()
        focused("Play without converting")
        ok()
        down()
        focused("Back")
        assertEquals(listOf("as it is"), did)
        ui.runOnIdle { state = state.copy(failure = PlayFailure(PlayProblem.BUSY, reason = "memory", holders = listOf(SlotHolder()))) }
        ui.onNodeWithText("The server has no room to convert another video now.").assertIsDisplayed()
        ui.onNodeWithText("Someone is watching on another device.").assertIsDisplayed()
        ui.onNodeWithText("Play without converting").assertDoesNotExist()
    }

    @Test
    fun theControlsStayForAScreenReader() {
        val manager = ui.activity.getSystemService(AccessibilityManager::class.java)
        shadowOf(manager).setTouchExplorationEnabled(true)
        start()
        down()
        ui.mainClock.advanceTimeBy(30_000)
        ui.waitForIdle()
        named("Pause")
    }

    @Test
    fun aWaitIsNamedOnlyWhenItLasts() {
        state = PlayerState()
        start()
        ui.runOnIdle { state = playing.copy(waiting = true) }
        ui.waitForIdle()
        ui.mainClock.advanceTimeBy(300)
        ui.onNodeWithText("Buffering…").assertDoesNotExist()
        ui.mainClock.advanceTimeBy(400)
        ui.onNodeWithText("Buffering…").assertExists()
        ui.runOnIdle { state = playing }
        ui.onNodeWithText("Buffering…").assertDoesNotExist()
    }

    private fun screens(theme: Colorway) {
        fun shoot(name: String) = screenshot("${theme.name.lowercase()}-player-$name").recycle()
        fun change(next: () -> Unit) { ui.runOnIdle(next); ui.waitForIdle(); ui.mainClock.advanceTimeBy(700); ui.waitForIdle() }
        state = PlayerState(detail = detail)
        start(theme)
        ui.mainClock.advanceTimeBy(700)
        shoot("starting")
        change { state = playing }
        down()
        shoot("controls")
        up()
        shoot("seeking")
        change { state = playing.copy(waiting = true) }
        down()
        shoot("buffering")
        change { state = playing }
        right(3)
        ok()
        shoot("audio")
        back()
        right()
        ok()
        shoot("subtitles")
        down(9)
        ok()
        shoot("subtitle-look")
        back()
        right(2)
        ok()
        shoot("more")
        down()
        ok()
        ui.mainClock.advanceTimeBy(1_500)
        shoot("stats")
        change { state = playing.copy(conversion = Conversion("hevc", 10)) }
        ui.onNodeWithText("Re-encoded to HEVC 10-bit").assertExists()
        change { place.stats = false; state = playing.copy(positionMs = 1_428_000) }
        shoot("up-next")
        change { state = state.copy(phase = PlayPhase.FAILED, failure = PlayFailure(PlayProblem.DISK, "unavailable · 503")) }
        shoot("failed")
        change { state = state.copy(failure = busy) }
        shoot("busy")
        change {
            state = playing.copy(detail = detail.copy(type = ItemType.MOVIE, title = "Paper Comets", seriesId = null, seriesTitle = null, next = null), paused = true)
            place.controls = true
            place.spot = PlayerSpot.Play
        }
        shoot("film")
    }

    @Test fun paper() = screens(Colorway.Paper)
    @Test fun lagoon() = screens(Colorway.Lagoon)
}
