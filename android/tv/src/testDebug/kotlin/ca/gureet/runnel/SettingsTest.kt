// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel

import android.view.KeyEvent
import androidx.compose.runtime.*
import androidx.compose.ui.test.*
import ca.gureet.runnel.core.*
import org.junit.Assert.*
import org.junit.Test

/** Settings and letting a device sign in, driven with the remote's keys. */
@OptIn(ExperimentalTestApi::class)
class SettingsTest : TvTest() {
    private val people = listOf(User(1, "Iris", false), User(2, "Jules", true), User(3, "Kai", false))
    private val server = Destination("Juniper", "http://192.0.2.10:8610", "0.4.0", "first")
    private var home by mutableStateOf(Home(people[0], people, "Studio TV", server, emptyList()))
    private val dashboard = Page.Dashboard(home)
    private val page = Page.Settings(dashboard)
    private var colorway by mutableStateOf(Colorway.Paper)
    private val did = mutableListOf<String>()
    private var watching by mutableStateOf(Watching())
    // A chip with H.264 and HEVC of both depths, and no AV1.
    private val settings = TvSettings(null) { format, _, _ -> format.codec == "hevc" || format == VideoFormat("h264", 8) }
    private val actions = object : SettingsActions {
        override fun switchPerson() { did.add("switch") }
        override fun addPerson() { did.add("add") }
        override fun signOut() { did.add("sign out") }
        override fun retry() { did.add("retry") }
        override fun choose(change: (TrackPrefs) -> TrackPrefs) {
            page.prefs = change(page.prefs!!).also { did.add("${it.audio} ${it.subMode} ${it.subtitles}") }
        }
        override fun choose(colorway: Colorway) { this@SettingsTest.colorway = colorway }
        override fun choose(watching: Watching) { this@SettingsTest.watching = watching }
        override fun choose(format: FormatSwitch, asItIs: Boolean) { settings.choose(format, asItIs) }
        override fun letIn() { did.add("let in") }
        override fun getAgain() { did.add("again") }
        override fun otherServer() { did.add("other") }
        override fun licences(heading: String?) { did.add("licences $heading") }
    }

    private fun start(theme: Colorway = Colorway.Paper) {
        colorway = theme
        ui.setContent { RunnelTheme(colorway) { Frame(true) {
            SettingsScreen(page, home, colorway, 3.25, "mpv 0.42.0", actions, watching, settings.decoding)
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

    @Test
    fun theEntryInFocusShowsItsPageAndRightEntersIt() {
        page.prefs = TrackPrefs("eng", "eng", "auto")
        start()
        focused("Iris")
        ui.onNodeWithText("Jules and Kai are signed in here too").assertIsDisplayed()
        up()
        focused("Iris")
        down()
        focused("Languages")
        ui.onNodeWithText("English · when a file has it").assertIsDisplayed()
        right()
        focused("Audio language")
        up()
        focused("Audio language")
        down(5)
        focused("Subtitle language")
        right()
        focused("Subtitle language")
        left()
        focused("Languages")
        ok()
        focused("Audio language")
        back()
        focused("Languages")
        down(9)
        focused("About")
        ok()
        down(9)
        focused("Open-source licences")
        ok()
        back()
        focused("About")
        assertEquals(listOf("licences null"), did)
    }

    @Test
    fun aLanguageOpensItsListOnTheChoiceAndReturnsToItsRow() {
        page.prefs = TrackPrefs("eng", null, "auto")
        start()
        down()
        right()
        down()
        focused("Automatic: when the audio isn’t English")
        ok()
        focused("Automatic")
        up(5)
        focused("Off")
        ok()
        focused("Show subtitles")
        assertEquals(listOf("eng off null"), did)
        down()
        focused("The file’s default")
        ok()
        focused("The file’s default")
        down(2)
        focused("Chinese")
        // Back and Left leave the list without choosing, one step at a time.
        back()
        focused("Subtitle language")
        up(2)
        ok()
        focused("English")
        down(40)
        focused("Vietnamese")
        ok()
        focused("Vietnamese · when a file has it")
        ok()
        focused("Vietnamese")
        left()
        focused("Audio language")
        left()
        focused("Languages")
        assertEquals(listOf("eng off null", "vie off null"), did)
    }

    @Test
    fun aChoiceFromAnotherDeviceIsKeptInTheLists() {
        page.prefs = TrackPrefs("isl", "qaa", "someday")
        start()
        down()
        right()
        focused("Icelandic · when a file has it")
        down()
        focused("As chosen on another device")
        ok()
        focused("Off")
        back()
        down()
        ok()
        focused("QAA")
    }

    @Test
    fun theLanguagesArriveLateOrAfterTryAgain() {
        start()
        down()
        right()
        focused("Languages")
        ui.runOnIdle { page.away = true }
        right()
        focused("Try again")
        ok()
        assertEquals(listOf("retry"), did)
        ui.runOnIdle { page.away = false; page.prefs = TrackPrefs("eng", "eng", "on") }
        ui.waitForIdle()
        focused("Audio language")
    }

    @Test
    fun heldArrowsNeverLeaveTheListOrThePage() {
        page.prefs = TrackPrefs("eng", "eng", "auto")
        start()
        repeat(40) { sendKey(KeyEvent.ACTION_DOWN, KeyEvent.KEYCODE_DPAD_DOWN, it) }
        ui.waitForIdle()
        focused("About")
        repeat(20) { sendKey(KeyEvent.ACTION_DOWN, KeyEvent.KEYCODE_DPAD_UP, it) }
        sendKey(KeyEvent.ACTION_UP, KeyEvent.KEYCODE_DPAD_UP)
        down()
        ok()
        ok()
        focused("English")
        // One held Left closes the list. It does not go on and leave the page.
        repeat(9) { sendKey(KeyEvent.ACTION_DOWN, KeyEvent.KEYCODE_DPAD_LEFT, it) }
        sendKey(KeyEvent.ACTION_UP, KeyEvent.KEYCODE_DPAD_LEFT)
        ui.waitForIdle()
        focused("Audio language")
    }

    @Test
    fun theThemeAppliesAtOnceAndKeepsTheFocus() {
        start()
        down(4)
        right()
        focused("Paper")
        down()
        focused("Lagoon")
        assertEquals(Colorway.Paper, colorway)
        ok()
        focused("Lagoon")
        assertEquals(Colorway.Lagoon, colorway)
        left()
        right()
        focused("Lagoon")
    }

    @Test
    fun subtitlesChangeWhereTheyStandAndOnlyTheBoxLeavesWithLeft() {
        start()
        down(2)
        focused("Subtitle appearance")
        right()
        focused("Default")
        right()
        focused("Larger")
        // Held, it takes one step. Past the last value it stays.
        repeat(9) { sendKey(KeyEvent.ACTION_DOWN, KeyEvent.KEYCODE_DPAD_RIGHT, it) }
        sendKey(KeyEvent.ACTION_UP, KeyEvent.KEYCODE_DPAD_RIGHT)
        ui.waitForIdle()
        focused("Largest")
        right()
        focused("Largest")
        ok()
        focused("Smaller")
        left()
        focused("Smaller")
        down()
        right(2)
        focused("Higher")
        down()
        ui.onNode(isFocused()).assertTextContains("Background box").assertIsOff()
        ok()
        ui.onNode(isFocused()).assertIsOn()
        assertEquals(Watching(SubtitleSize.Smaller, SubtitlePosition.Highest, box = true), watching)
        left()
        focused("Subtitle appearance")
        down()
        right()
        ui.onNode(isFocused()).assertTextContains("Play the next episode").assertIsOn()
        ok()
        assertEquals(false, watching.nextByItself)
        left()
        focused("Playback")
    }

    @Test
    fun aFormatIsTurnedOnAndOffAndTheChipsOwnStartOn() {
        page.formats = listOf(LibraryFormat("av1", 10), LibraryFormat("h264", 10), LibraryFormat("hevc", 8), LibraryFormat("mpeg2video", 8))
        start()
        down(3)
        right()
        down()
        fun switch(name: String) = ui.onNode(isFocused()).assertTextContains(name)
        switch("H.264 8-bit").assertTextContains("This TV decodes it").assertIsOn()
        down()
        switch("HEVC, 8 and 10-bit").assertIsOn()
        ok()
        switch("HEVC, 8 and 10-bit").assertIsOff()
        assertEquals(listOf(false, false), listOf(8, 10).map { settings.decoding.asItIs(VideoFormat("hevc", it)) })
        down()
        switch("AV1, 8 and 10-bit").assertTextContains("This TV decodes it only in software: may stutter").assertIsOff()
        ok()
        switch("AV1, 8 and 10-bit").assertIsOn()
        down()
        switch("H.264 10-bit").assertIsOff()
        down()
        switch("MPEG-2").assertIsOff()
        down()
        switch("MPEG-2")
        left()
        focused("Playback")
    }

    @Test
    fun theSwitchesOutliveTheApp() {
        val store = ui.activity.getSharedPreferences("switches", 0)
        val chip = { format: VideoFormat, _: Int, _: Int -> format == VideoFormat("h264", 8) }
        val av1 = FormatSwitch("av1", listOf(8, 10))
        TvSettings(store, chip).run {
            choose(av1, true)
            choose(FormatSwitch("h264", listOf(8)), false)
            choose(FormatSwitch("h264", listOf(8)), true)
        }
        val again = TvSettings(store, chip).decoding
        assertEquals(listOf(true, true, true, false), listOf(VideoFormat("av1", 8), VideoFormat("av1", 10), VideoFormat("h264", 8),
            VideoFormat("hevc", 8)).map(again::asItIs))
        assertEquals("av1/10/true av1/8/true", store.getString("formats", null)!!.split(' ').sorted().joinToString(" "))
        // What the chip does not take is still decoded in software.
        assertEquals(listOf(true, false), VideoTrack("av1", "Main", 1920, 1080, 10).let { listOf(again.plays(it), again.hardware(it)) })
    }

    @Test
    fun everyEntryDoesWhatItSays() {
        start()
        right()
        focused("Switch person")
        ok()
        down()
        ok()
        down()
        focused("Sign Iris out of this TV")
        ok()
        back()
        down(5)
        focused("Let a device sign in")
        right()
        focused("Enter a code")
        ok()
        back()
        down()
        right()
        focused("Get the library again")
        ok()
        down()
        focused("Choose another server")
        ok()
        back()
        down()
        right()
        focused("Licence and source code")
        ok()
        focused("Read the licence")
        ok()
        back()
        focused("Licence and source code")
        assertEquals(listOf("switch", "add", "sign out", "let in", "again", "other", "licences GNU General Public License"), did)
    }

    @Test
    fun onePersonCanOnlyAddAnother() {
        home = home.copy(people = people.take(1))
        start()
        right()
        focused("Add a person")
        ui.onNodeWithText("Switch person").assertDoesNotExist()
    }

    @Test
    fun theScreenReaderHearsWhatIsChosen() {
        start()
        down(4)
        right()
        ui.onAllNodes(isFocused()).onLast().assertIsSelected()
            .assert(SemanticsMatcher.expectValue(androidx.compose.ui.semantics.SemanticsProperties.Role, androidx.compose.ui.semantics.Role.RadioButton))
        down()
        ui.onAllNodes(isFocused()).onLast().assertIsNotSelected()
    }

    private fun shoot(theme: Colorway, name: String) = screenshot("${theme.name.lowercase()}-settings-$name").recycle()

    private fun screens(theme: Colorway) {
        page.prefs = TrackPrefs("eng", "eng", "auto")
        start(theme)
        shoot(theme, "person")
        down()
        right()
        shoot(theme, "languages")
        ok()
        shoot(theme, "language")
        back(); back()
        down()
        right()
        right()
        shoot(theme, "subtitles")
        back()
        down()
        right()
        shoot(theme, "playback")
        back()
        down()
        right()
        shoot(theme, "theme")
        back()
        down()
        shoot(theme, "device")
        down()
        right()
        shoot(theme, "server")
        back()
        down()
        right()
        shoot(theme, "about")
        ok()
        shoot(theme, "source")
    }

    @Test fun paper() = screens(Colorway.Paper)
    @Test fun lagoon() = screens(Colorway.Lagoon)

    private val approve = Page.Approve(page, dashboard)
    private var answer: (Page.Approve) -> Unit = {}

    private fun startApprove(theme: Colorway = Colorway.Paper) {
        ui.setContent { RunnelTheme(theme) { Frame(true) {
            ApproveScreen(approve, { did.add("look ${approve.code}"); answer(approve) },
                { did.add("approve ${approve.person.name}") }, { did.add("leave") })
        } } }
        ui.waitForIdle()
    }

    private fun type(text: String) { for (char in text) key(KeyEvent.keyCodeFromString("KEYCODE_$char")) }

    @Test
    fun theKeyboardSkipsWhatACodeNeverHas() {
        startApprove()
        focused("Q")
        ok()
        up()
        focused("2")
        left()
        focused("2")
        key(KeyEvent.KEYCODE_DPAD_RIGHT, 9)
        focused("9")
        down()
        // O is off, and P beside it is not. Neither are L and the apostrophe, so down finds K.
        focused("P")
        down()
        focused("K")
        // Keys that a code never has do nothing from a hardware keyboard either.
        type("0OIL1")
        assertEquals("Q", approve.code)
        type("7")
        assertEquals("Q7", approve.code)
        key(KeyEvent.KEYCODE_DEL)
        assertEquals("Q", approve.code)
        ui.onNodeWithContentDescription("Code: Q").assertExists()
    }

    @Test
    fun anUnknownCodeGoesToDeleteAndAnAwayServerToTryAgain() {
        startApprove()
        answer = { it.error = R.string.code_unknown; it.refused++ }
        type("K7Q2M9")
        ui.waitForIdle()
        ui.onNodeWithText("No device is waiting with that code.").assertIsDisplayed()
        ui.onAllNodes(isFocused()).onLast().assertContentDescriptionEquals("Delete")
        ok()
        assertEquals("K7Q2M", approve.code)
        ui.onNodeWithText("No device is waiting with that code.").assertDoesNotExist()
        answer = { it.error = R.string.code_away; it.retry = true; it.refused++ }
        type("8")
        focused("Try again")
        down()
        up()
        focused("Try again")
        answer = {
            it.error = null
            it.device = WaitingDevice("K7Q2M8", "Bedroom TV", "runnel-androidtv/1.0.0")
        }
        ok()
        focused("Approve")
        assertEquals(listOf("look K7Q2M9", "look K7Q2M8", "look K7Q2M8"), did)
    }

    @Test
    fun anAdminLetsItInAsSomebodyElse() {
        startApprove()
        answer = {
            it.device = WaitingDevice(it.code, "Bedroom TV", "runnel-androidtv/1.0.0")
            it.people = people
        }
        type("K7Q2M9")
        focused("Approve")
        ui.onNodeWithText("Runnel for Android TV 1.0.0 · will sign in as Iris").assertExists()
        down(2)
        focused("Sign in as: Iris")
        ok()
        focused("Iris")
        down(2)
        focused("Kai")
        ok()
        focused("Sign in as: Kai")
        up(2)
        focused("Approve")
        ok()
        down()
        focused("Cancel")
        ok()
        assertEquals(listOf("look K7Q2M9", "approve Kai", "leave"), did)
    }

    @Test
    fun theKeyThatEnteredTheCodeApprovesNothing() {
        startApprove()
        type("K7Q2M")
        answer = { it.device = WaitingDevice(it.code, "Bedroom TV", "runnel-androidtv/1.0.0"); it.people = people }
        // OK on Q enters the last character, and is pressed again and held as the device appears.
        ui.onAllNodes(isFocused()).onLast().assertTextContains("Q")
        sendKey(KeyEvent.ACTION_DOWN, KeyEvent.KEYCODE_DPAD_CENTER)
        sendKey(KeyEvent.ACTION_UP, KeyEvent.KEYCODE_DPAD_CENTER)
        ui.waitForIdle()
        focused("Approve")
        repeat(20) { sendKey(KeyEvent.ACTION_DOWN, KeyEvent.KEYCODE_DPAD_CENTER, it + 1) }
        sendKey(KeyEvent.ACTION_UP, KeyEvent.KEYCODE_DPAD_CENTER)
        ui.waitForIdle()
        assertEquals(listOf("look K7Q2MQ"), did)
        // While the server answers the person can't be changed any more.
        ui.runOnIdle { approve.busy = true }
        ui.waitForIdle()
        focused("Signing in…")
        down(3)
        focused("Cancel")
        ok()
        assertEquals(listOf("look K7Q2MQ", "leave"), did)
    }

    @Test
    fun clientsAreNamedAsThePersonKnowsThem() {
        assertEquals("Runnel for Android TV 1.0.0", clientName("runnel-androidtv/1.0.0"))
        assertEquals("Runnel in a browser", clientName("runnel-web"))
        assertEquals("other-player/3", clientName("other-player/3"))
        assertEquals("", clientName(""))
    }

    private fun approving(theme: Colorway) {
        startApprove(theme)
        type("K7Q2")
        shoot(theme, "code")
        answer = { it.error = R.string.code_unknown; it.refused++ }
        type("M8")
        shoot(theme, "code-unknown")
        answer = { it.device = WaitingDevice(it.code, "Bedroom TV", "runnel-androidtv/1.0.0"); it.people = people }
        key(KeyEvent.KEYCODE_DEL)
        type("9")
        shoot(theme, "approve")
    }

    @Test fun paperApproving() = approving(Colorway.Paper)
    @Test fun lagoonApproving() = approving(Colorway.Lagoon)

    @Test
    fun theLicencesAreReadAScreenAtATime() {
        var heading by mutableStateOf<String?>(null)
        ui.setContent { RunnelTheme { key(heading) { Frame(true) { LicencesScreen(heading); ToastPill("Bedroom TV is signed in") } } } }
        ui.waitUntil(5_000) { ui.onAllNodesWithText("The app’s libraries (Apache License 2.0)").fetchSemanticsNodes().isNotEmpty() }
        shoot(Colorway.Paper, "licences")
        down()
        ui.onNodeWithText("The app’s libraries (Apache License 2.0)").assertDoesNotExist()
        up()
        ui.onNodeWithText("The app’s libraries (Apache License 2.0)").assertIsDisplayed()
        ui.runOnIdle { heading = "GNU General Public License" }
        ui.waitUntil(5_000) { ui.onAllNodesWithText("GNU General Public License, version 3").fetchSemanticsNodes().isNotEmpty() }
        repeat(400) { sendKey(KeyEvent.ACTION_DOWN, KeyEvent.KEYCODE_DPAD_DOWN, it) }
        ui.waitForIdle()
        ui.onNodeWithText("why-not-lgpl", substring = true).assertIsDisplayed()
    }
}
