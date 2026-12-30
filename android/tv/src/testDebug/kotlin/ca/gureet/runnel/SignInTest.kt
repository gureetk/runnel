// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel

import android.graphics.Bitmap
import androidx.compose.foundation.layout.BoxScope
import androidx.compose.runtime.*
import androidx.compose.ui.input.key.Key
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.SemanticsProperties
import androidx.compose.ui.semantics.getOrNull
import androidx.compose.ui.test.*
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
import org.junit.Assert.*
import org.junit.Test

@OptIn(ExperimentalTestApi::class)
class SignInTest : TvTest() {
    private val server = Destination("Juniper", "http://192.0.2.10:8610", "0.4.0", "first")
    private val found = listOf(Found(server.name, server), Found("Willow"))
    private val people = listOf(User(1, "Iris", false), User(2, "Jules", true), User(3, "Kai", false))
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
    )
    private val code = CodeDisplay("H7W2M9", "9:41")

    @Test
    fun chooserSkipsAnOldServerAndKeepsTypingAvailable() {
        var typed = false
        var choice: Destination? = null
        ui.setContent {
            RunnelTheme { Frame { ChooseServer(found, true, false, false, { choice = it }, { typed = true }, {}) } }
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
    fun aLateResultDoesNotStealFocus() {
        var results by mutableStateOf(emptyList<Found>())
        ui.setContent {
            RunnelTheme { Frame { ChooseServer(results, true, false, true, {}, {}, {}) } }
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
        press(Key.DirectionCenter)
        ui.onNodeWithText("Switch person").assertIsFocused()
        ui.onNodeWithText("Switch person").performKeyInput {
            pressKey(Key.DirectionDown)
            pressKey(Key.DirectionDown)
        }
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
        ui.onNodeWithText("1,284 of 3,361 films and episodes").assertExists()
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
    fun serverAwayHomeReachesTryAgainAndLibrariesByDpad() {
        var retried = 0
        ui.setContent {
            RunnelTheme {
                Frame(compact = true) {
                    HomeScreen(home.copy(serverAway = true), open = {}, tryAgain = { retried++ })
                }
            }
        }
        ui.onNodeWithContentDescription("Open Jules’s person panel").assertIsFocused()
        press(Key.DirectionDown)
        ui.onNodeWithText("Try again").assertIsFocused()
        press(Key.DirectionCenter)
        assertEquals(1, retried)
        press(Key.DirectionDown)
        ui.onNode(isFocused()).assertTextContains("Films").assertTextContains("12 items · 4 unplayed")
        ui.onNodeWithText("12 items · 4 unplayed").assertIsDisplayed()
        ui.activityRule.scenario.onActivity { it.onBackPressedDispatcher.onBackPressed() }
        ui.waitForIdle()
        ui.onNodeWithContentDescription("Open Jules’s person panel").assertIsFocused()
    }

    @Test
    fun focusedLibraryRowExposesCombinedAccessibilitySemantics() {
        ui.setContent {
            RunnelTheme {
                Frame(compact = true) {
                    HomeScreen(home, open = {})
                }
            }
        }
        press(Key.DirectionDown)
        val mergedNode = ui.onNode(isFocused(), useUnmergedTree = false).fetchSemanticsNode()
        val unmergedNode = ui.onNode(isFocused(), useUnmergedTree = true).fetchSemanticsNode()
        val mergedText = mergedNode.config.getOrNull(androidx.compose.ui.semantics.SemanticsProperties.Text)
            ?.joinToString(" ") { it.text }.orEmpty()
        val mergedDesc = mergedNode.config.getOrNull(androidx.compose.ui.semantics.SemanticsProperties.ContentDescription)
            ?.joinToString(" ").orEmpty()
        val spoken = "$mergedDesc $mergedText"
        assertEquals("merged focused library row should merge its child text nodes", 0, mergedNode.children.size)
        assertEquals("unmerged focused library row still has its two text children", 2, unmergedNode.children.size)
        assertTrue("focused library row must include library name in its own merged semantics, got [$spoken]", "Films" in spoken)
        assertTrue("focused library row must include item count in its own merged semantics, got [$spoken]", "12 items" in spoken)
        assertTrue("focused library row must include unplayed count in its own merged semantics, got [$spoken]", "4 unplayed" in spoken)
    }

    @Test
    fun homeFocusRecoversWhenTryAgainDisappearsOrFocusedLibraryRemovedOrListScrolls() {
        var current by mutableStateOf(home.copy(serverAway = true))
        ui.setContent {
            RunnelTheme {
                Frame(compact = true) {
                    HomeScreen(current, open = {}, tryAgain = {})
                }
            }
        }
        // 1. Focus Try again, then reconnect so Try again disappears -> focus must stay visible & reachable on Home.
        press(Key.DirectionDown)
        ui.onNodeWithText("Try again").assertIsFocused()
        ui.runOnIdle { current = current.copy(serverAway = false) }
        ui.waitForIdle()
        assertTrue(
            "focus must recover when Try again disappears",
            ui.onAllNodes(isFocused()).fetchSemanticsNodes().isNotEmpty(),
        )
        ui.onNodeWithContentDescription("Open Jules’s person panel").assertIsFocused()

        // 2. Focus first library ("Films"), remove it -> focus must move to remaining library ("Series").
        press(Key.DirectionDown)
        ui.onNode(isFocused()).assertTextContains("Films")
        ui.runOnIdle { current = current.copy(libraries = current.libraries.drop(1)) }
        ui.waitForIdle()
        assertTrue(
            "focus must recover when focused library is removed",
            ui.onAllNodes(isFocused()).fetchSemanticsNodes().isNotEmpty(),
        )
        ui.onNode(isFocused()).assertTextContains("Series")

        // 3. Remove all remaining libraries -> focus recovers to avatar.
        ui.runOnIdle { current = current.copy(libraries = emptyList()) }
        ui.waitForIdle()
        ui.onNodeWithContentDescription("Open Jules’s person panel").assertIsFocused()

        // 4. Long library list requires scrolling -> D-pad down reaches and displays the last library.
        val many = (1..20).map { i ->
            LocalLibrary(i.toLong(), "Library $i", LibraryKind.MOVIES, true, i, 1, emptyList())
        }
        ui.runOnIdle { current = current.copy(libraries = many) }
        ui.waitForIdle()
        repeat(20) { press(Key.DirectionDown) }
        ui.onNode(isFocused()).assertTextContains("Library 20").assertIsDisplayed()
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
        "server", "measuring", "unavailable", "change",
    )

    @Test
    fun lagoon() = render(
        "choose", "pair", "password", "who", "first-sync", "home", "server-away", "panel", "server",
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
                            "sign-out",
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
            if (name == "server") assertEquals(server.address, readQr(image))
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
                screen == "none", screen != "looking", {}, {}, {},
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
                Failure(message, screen == "storage" || screen == "erase", {}, {}, if (screen == "no-access") ({}) else null)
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
            "empty" -> HomeScreen(home.copy(libraries = emptyList()), open = {})
            "panel", "one-person", "sign-out" -> {
                HomeScreen(home, open = {})
                PersonPanel(if (screen == "one-person") home.copy(people = listOf(home.person)) else home,
                    if (screen == "sign-out") PanelItem.SignOut else PanelItem.People, {}, {})
                if (screen == "sign-out") Confirm(Confirmation.Logout(home.person), {}, {})
            }
            "server", "measuring", "unavailable", "change" -> {
                val time = when (screen) {
                    "measuring" -> null
                    "unavailable" -> Double.NaN
                    else -> 3.25
                }
                ServerScreen(server, time, "mpv 0.42.0") {}
                if (screen == "change") Confirm(Confirmation.Change, {}, {})
            }
            else -> error(screen)
        }
    }
}
