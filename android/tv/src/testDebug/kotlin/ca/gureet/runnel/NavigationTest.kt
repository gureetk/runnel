// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel

import android.os.Bundle
import android.os.Parcel
import android.os.SystemClock
import androidx.activity.compose.setContent
import androidx.compose.ui.input.key.Key
import androidx.compose.ui.test.*
import androidx.lifecycle.Lifecycle
import androidx.sqlite.driver.AndroidSQLiteDriver
import androidx.test.platform.app.InstrumentationRegistry
import ca.gureet.runnel.core.*
import com.sun.net.httpserver.HttpServer
import java.net.InetSocketAddress
import java.nio.file.Files
import java.time.Duration
import java.util.concurrent.atomic.AtomicBoolean
import java.util.concurrent.atomic.AtomicInteger
import java.util.concurrent.CountDownLatch
import java.util.concurrent.TimeUnit
import javax.crypto.KeyGenerator
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.runBlocking
import org.junit.*
import org.junit.Assert.*
import org.robolectric.shadows.ShadowSystemClock

/** Exercise Routes, the HTTP client and the actual encrypted file together. */
@OptIn(ExperimentalTestApi::class)
class NavigationTest : TvTest() {
    private val directory = Files.createTempDirectory("tv").toFile()
    private val key = KeyGenerator.getInstance("AES").generateKey()
    private val file = EncryptedFile(directory.resolve("accounts")) { key }
    private val client = RunnelClient(ClientIdentity("runnel-androidtv", "0.1.0", "android-tv"))
    private lateinit var server: HttpServer
    private var port = 0
    private lateinit var address: String
    @Volatile private var changesHandler: (String?) -> Pair<Int, String> = {
        200 to """{"instance_id":"alpha","epoch":"epoch-one","since":0,"upto":0,"latest":0,"total":{"items":0}}"""
    }
    private lateinit var flow: SignInFlow
    private var theme = Colorway.Paper
    private val logins = AtomicInteger()
    @Volatile private var logoutStatus = 401
    private val starts = AtomicInteger()
    private val polls = AtomicInteger()
    private val writes = AtomicInteger()
    private val release = CompletableDeferred<Unit>()
    @Volatile private var delayWrite = false
    @Volatile private var startStatus = 200
    @Volatile private var loginStatus = 200
    @Volatile private var approved = false
    @Volatile private var holdPoll = false
    private val finishPoll = CountDownLatch(1)
    private val storage = object : SignInStorage by file {
        override suspend fun replace(bytes: ByteArray) {
            if (delayWrite) {
                writes.incrementAndGet()
                release.await()
            }
            file.replace(bytes)
        }
    }

    private fun user(id: Int) = """{"id":$id,"name":"${if (id == 1) "Iris" else "Sage"}","is_admin":false}"""
    private fun login(id: Int) = """{"user":${user(id)},"token":"example$id","scope":"playback"}"""

    @Before
    fun listen() {
        startServer(0)
    }

    private fun startServer(bindPort: Int) {
        server = HttpServer.create(InetSocketAddress("127.0.0.1", bindPort), 0)
        port = server.address.port
        address = "http://127.0.0.1:$port"
        server.createContext("/api/v1/") { exchange ->
            exchange.use {
                val request = it.requestBody.bufferedReader().readText()
                if (it.requestURI.path.endsWith("/login")) logins.incrementAndGet()
                val (status, response) = when (it.requestURI.path.removePrefix("/api/v1/")) {
                    "server" -> 200 to """{"product":"runnel","name":"Juniper","version":"dev","instance_id":"alpha",
                        "epoch":"epoch-one","setup_done":true,"api":{"version":1,"revision":38,"features":["token_scope","pairing","changes","epoch"]}}"""
                    "auth/pair/start" -> {
                        starts.incrementAndGet()
                        startStatus to """{"code":"CDE234","secret":"private-ticket","expires_in_ms":60000,"poll_every_ms":500}"""
                    }
                    "auth/pair/poll" -> {
                        polls.incrementAndGet()
                        if (holdPoll) finishPoll.await(15, TimeUnit.SECONDS)
                        if (approved) 200 to login(1) else 202 to """{"waiting":true}"""
                    }
                    "auth/login" -> loginStatus to when (loginStatus) {
                        200 -> login(if ("Sage" in request) 2 else 1)
                        else -> "invalid"
                    }
                    "auth/me" -> 200 to """{"user":${user(2)},"device":{"scope":"playback"}}"""
                    "auth/logout" -> {
                        it.responseHeaders.set("Content-Type", "malformed")
                        logoutStatus to "{}"
                    }
                    "libraries" -> 200 to """{"libraries":[]}"""
                    "changes" -> changesHandler(it.requestURI.rawQuery)
                    else -> 404 to "{}"
                }
                val bytes = response.encodeToByteArray()
                it.sendResponseHeaders(status, bytes.size.toLong())
                it.responseBody.write(bytes)
            }
        }
        server.start()
    }

    @After
    fun close() {
        finishPoll.countDown()
        release.complete(Unit)
        server.stop(0)
        if (::flow.isInitialized && flow.hasSession) {
            runBlocking { flow.sync.removeAll() }
        }
        client.close()
        directory.deleteRecursively()
    }

    private suspend fun open(): TvSession {
        val store = FileCopyStore(directory.resolve("copies"), AndroidSQLiteDriver())
        val accounts = SignIns.open(client, storage, "TV", store)
        return TvSession(accounts, LibrarySync(client, accounts, store))
    }

    private fun start(people: Int = 0) {
        runBlocking {
            val accounts = open().accounts
            accounts.connect(address)
            if (people > 0) accounts.login("Iris", "example")
            if (people > 1) accounts.login("Sage", "example")
        }
        attach()
    }

    private fun attach() {
        ui.activityRule.scenario.onActivity { activity ->
            flow = activity.signInFlow { open() }
            activity.setContent { RunnelTheme(theme) { Routes(flow, true, {}) } }
        }
    }

    private fun recreate(newProcess: Boolean = false) {
        val before = flow
        if (newProcess) ui.activityRule.scenario.onActivity { it.viewModelStore.clear() }
        ui.activityRule.scenario.recreate()
        attach()
        if (newProcess) assertNotSame(before, flow) else assertSame(before, flow)
    }

    private fun awaitText(text: String) {
        ui.waitUntil(15_000) { ui.onAllNodesWithText(text, substring = true).fetchSemanticsNodes().isNotEmpty() }
    }

    private fun awaitHome() {
        ui.waitUntil(15_000) {
            ui.onAllNodesWithText("Home").fetchSemanticsNodes().isNotEmpty() && flow.page is Page.Dashboard
        }
    }

    private fun savedNames() = runBlocking { open().accounts.read()!!.people.map { it.user.name } }

    @Test
    fun acceptedPollSurvivesAWritePastExpiryAndRecreation() {
        start()
        awaitText("Waiting for approval")
        val deadline = (flow.page as Page.Pair).deadline
        delayWrite = true
        approved = true
        ui.waitUntil(15_000) { writes.get() == 1 }
        val completedPoll = polls.get()
        recreate()
        ShadowSystemClock.advanceBy(Duration.ofSeconds(61))
        ui.mainClock.advanceTimeBy(61_000, ignoreFrameDuration = true)
        assertTrue(SystemClock.elapsedRealtime() > deadline)
        assertTrue(flow.page is Page.Loading)
        assertTrue(savedNames().isEmpty())
        release.complete(Unit)
        awaitHome()
        assertEquals(listOf("Iris"), savedNames())
        assertEquals(1, writes.get())
        assertEquals(completedPoll, polls.get())
        assertEquals(1, starts.get())
    }

    @Test
    fun switchingToPasswordCancelsThePollWithoutSavingALateApproval() {
        holdPoll = true
        approved = true
        start()
        awaitText("Waiting for approval")
        ui.waitUntil(15_000) { polls.get() == 1 }
        press(Key.DirectionCenter)
        awaitText("Sign in to Juniper")
        finishPoll.countDown()
        ui.mainClock.advanceTimeBy(2000)
        assertTrue(flow.page is Page.Password)
        assertTrue(savedNames().isEmpty())
    }

    @Test
    fun pausedTicketExpiresAndARecreatedActivityDoesNotStartAnother() {
        start()
        awaitText("Waiting for approval")
        val pair = flow.page as Page.Pair
        recreate()
        assertSame(pair, flow.page)
        ui.activityRule.scenario.moveToState(Lifecycle.State.STARTED)
        val before = polls.get()
        ShadowSystemClock.advanceBy(Duration.ofSeconds(61))
        ui.activityRule.scenario.moveToState(Lifecycle.State.RESUMED)
        awaitText("This code expired")
        assertEquals(before, polls.get())
        assertEquals(1, starts.get())
        assertTrue(savedNames().isEmpty())
    }

    @Test
    fun passwordRouteSurvivesRecreationWithoutSecretsAndAColdStartRechecksStorage() {
        start()
        awaitText("Waiting for approval")
        press(Key.DirectionCenter)
        ui.onNodeWithContentDescription("Name").performKeyInput { pressKey(Key.DirectionCenter) }
        ui.onNodeWithContentDescription("Name").performTextInput("Iris")
        press(Key.DirectionDown)
        press(Key.DirectionCenter)
        ui.onNodeWithContentDescription("Password").performTextInput("private-password")
        ui.activityRule.scenario.onActivity { activity ->
            val bundle = Bundle()
            InstrumentationRegistry.getInstrumentation().callActivityOnSaveInstanceState(activity, bundle)
            val parcel = Parcel.obtain()
            parcel.writeBundle(bundle)
            val bytes = parcel.marshall()
            parcel.recycle()
            for (secret in listOf("private-password", "private-ticket", "CDE234")) {
                assertFalse(bytes.toString(Charsets.UTF_16LE).contains(secret))
                assertFalse(bytes.decodeToString().contains(secret))
            }
        }
        recreate()
        ui.onNodeWithContentDescription("Name").assertTextContains("Iris")
        ui.onNodeWithContentDescription("Password").assertTextEquals("")
        assertEquals(1, starts.get())
        recreate(newProcess = true)
        awaitText("Waiting for approval")
        assertEquals(2, starts.get())
        assertTrue(savedNames().isEmpty())
    }

    @Test
    fun pairingFailuresKeepPasswordAvailableAndLoginErrorsAreDistinct() {
        startStatus = 429
        start()
        awaitText("Too many tries")
        startStatus = 503
        press(Key.DirectionCenter)
        awaitText("The server could not complete")
        ui.onNodeWithText("Sign in with a password instead").performClick()
        for ((status, message) in listOf(401 to "Wrong name", 429 to "Too many tries",
            201 to "invalid response", 503 to "The server could not complete", 0 to "No answer")) {
            loginStatus = status
            if (status == 0) server.stop(0)
            ui.onNodeWithText("Sign in").performClick()
            awaitText(message)
            if (status in listOf(401, 429)) {
                ui.onNodeWithContentDescription("Password").assertIsFocused()
            } else if (status != 0) {
                press(Key.DirectionCenter)
                awaitText("Sign in to Juniper")
            }
        }
        assertEquals(2, starts.get())
    }

    @Test
    fun rateLimitedPairingDoesNotBlockPasswordSignIn() {
        theme = Colorway.Lagoon
        startStatus = 429
        start()
        awaitText("Too many tries")
        press(Key.DirectionDown)
        ui.onNodeWithText("Sign in with a password instead").assertIsDisplayed().assertIsFocused()
        press(Key.DirectionCenter)
        ui.onNodeWithText("Sign in").performClick()
        awaitHome()
        assertEquals(listOf("Iris"), savedNames())
        assertEquals(1, starts.get())
    }

    @Test
    fun confirmedOfflineRemovalPreservesTheOtherPersonAcrossRestart() {
        start(2)
        awaitText("Who’s watching?")
        server.stop(0)
        recreate(newProcess = true)
        awaitText("No answer")
        ui.onNodeWithText("Manage saved sign-ins").assertIsDisplayed().performClick()
        ui.onNodeWithText("Sign Iris out of this TV").performClick()
        ui.onNodeWithText("Cancel").assertIsFocused().performClick()
        assertEquals(listOf("Iris", "Sage"), savedNames())
        ui.onNodeWithText("Sign Iris out of this TV").performClick()
        ui.onNodeWithText("Sign out").performClick()
        awaitText("Remove this TV from their device list")
        assertEquals(listOf("Sage"), savedNames())
        press(Key.DirectionCenter)
        awaitText("No answer")
        ui.onNodeWithText("Manage saved sign-ins").assertIsDisplayed().performClick()
        ui.onNodeWithText("Sign Sage out of this TV").assertIsFocused()
    }

    @Test
    fun pickerConfirmationSurvivesRecreationAndLogoutCanFinishOffline() {
        theme = Colorway.Lagoon
        start(2)
        awaitText("Who’s watching?")
        ui.onNodeWithText("Iris").performSemanticsAction(androidx.compose.ui.semantics.SemanticsActions.OnLongClick)
        recreate()
        ui.onNodeWithText("Cancel").assertIsFocused()
        assertEquals(listOf("Iris", "Sage"), savedNames())
        server.stop(0)
        ui.onNodeWithText("Sign out").performClick()
        awaitText("Remove this TV from their device list")
        assertEquals(listOf("Sage"), savedNames())
    }

    @Test
    fun passwordWriteFinishesOnceAcrossRecreation() {
        start()
        awaitText("Waiting for approval")
        press(Key.DirectionCenter)
        delayWrite = true
        ui.onNodeWithText("Sign in").performClick()
        ui.waitUntil(15_000) { ui.waitForIdle(); writes.get() == 1 }
        recreate()
        ui.onNodeWithText("Signing in…").performClick()
        release.complete(Unit)
        awaitHome()
        assertEquals(1, logins.get())
        assertEquals(1, writes.get())
        assertEquals(listOf("Iris"), savedNames())
    }

    @Test
    fun unreadableGatewayErrorStillExplainsLocalRemoval() {
        logoutStatus = 502
        start(2)
        awaitText("Who’s watching?")
        ui.onNodeWithText("Iris").performSemanticsAction(androidx.compose.ui.semantics.SemanticsActions.OnLongClick)
        ui.onNodeWithText("Sign out").performClick()
        awaitText("Remove this TV from their device list")
        assertEquals(listOf("Sage"), savedNames())
    }

    @Test
    fun confirmedRevokedAccountReturnsToTheRemainingPerson() {
        start(2)
        awaitText("Who’s watching?")
        ui.onNodeWithText("Iris").performSemanticsAction(androidx.compose.ui.semantics.SemanticsActions.OnLongClick)
        ui.onNodeWithText("Sign out").performClick()
        awaitHome()
        assertEquals(listOf("Sage"), savedNames())
        ui.onNodeWithText("Sage").assertExists()
    }

    private fun queryLong(query: String?, key: String): Long =
        query?.split('&')
            ?.firstOrNull { it.startsWith("$key=") }
            ?.substringAfter('=')
            ?.toLongOrNull() ?: 0L

    @Test
    fun firstSyncShowsProgressDrawsHomeFromCopyOfflineAndRecoversOnTryAgain() {
        val releasePage2 = CountDownLatch(1)
        val serverRestarted = AtomicBoolean(false)
        changesHandler = { query ->
            when (queryLong(query, "since")) {
                0L -> 200 to """{
                    "instance_id":"alpha","epoch":"epoch-one","since":0,"upto":2,"latest":4,
                    "total":{"items":3},
                    "libraries":[
                        {"id":1,"name":"Films","kind":"movies","new_on_home":true,"roots":[{"id":10,"available":true}],"seq":1},
                        {"id":2,"name":"Shows","kind":"shows","new_on_home":true,"roots":[{"id":20,"available":true}],"seq":1}
                    ],
                    "library_ids":[1,2],
                    "items":[
                        {"id":101,"type":"movie","library_id":1,"title":"Amber Clockwork","sort_title":"amber clockwork","available":true,"added_at":1,"seq":1},
                        {"id":102,"type":"movie","library_id":1,"title":"Paper Comets","sort_title":"paper comets","available":true,"added_at":2,"seq":2}
                    ]
                }"""
                2L -> {
                    releasePage2.await(15, TimeUnit.SECONDS)
                    200 to """{
                        "instance_id":"alpha","epoch":"epoch-one","since":2,"upto":4,"latest":4,
                        "library_ids":[1,2],
                        "items":[
                            {"id":201,"type":"series","library_id":2,"title":"Harbor Lantern","sort_title":"harbor lantern","available":true,"added_at":3,"seq":3},
                            {"id":202,"type":"episode","library_id":2,"series_id":201,"season":1,"episode":1,"title":"Pilot","sort_title":"pilot","available":true,"added_at":3,"seq":3}
                        ],
                        "state":[
                            {"item_id":101,"position_ms":0,"played":true,"play_count":1,"seq":4}
                        ]
                    }"""
                }
                4L -> if (!serverRestarted.get()) {
                    200 to """{"instance_id":"alpha","epoch":"epoch-one","since":4,"upto":4,"latest":4,"library_ids":[1,2]}"""
                } else {
                    200 to """{
                        "instance_id":"alpha","epoch":"epoch-one","since":4,"upto":5,"latest":5,
                        "library_ids":[1,2],
                        "items":[
                            {"id":103,"type":"movie","library_id":1,"title":"Silver Lantern","sort_title":"silver lantern","available":true,"added_at":5,"seq":5}
                        ]
                    }"""
                }
                else -> 200 to """{"instance_id":"alpha","epoch":"epoch-one","since":5,"upto":5,"latest":5,"library_ids":[1,2]}"""
            }
        }
        try {
            start()
            awaitText("Waiting for approval")
            press(Key.DirectionCenter)
            awaitText("Sign in to Juniper")
            ui.onNodeWithText("Sign in").performClick()
            awaitText("Getting your library")
            awaitText("2 of 3 films and episodes")
            releasePage2.countDown()
            awaitHome()
            ui.onNodeWithText("Films").assertExists()
            ui.onNodeWithText("2 items · 1 unplayed").assertExists()
            ui.onNodeWithText("Shows").assertExists()
            ui.onNodeWithText("1 item · 1 unplayed").assertExists()

            server.stop(0)
            recreate(newProcess = true)
            awaitHome()
            ui.onNodeWithText("Films").assertExists()
            ui.onNodeWithText("2 items · 1 unplayed").assertExists()
            ui.onNodeWithText("Shows").assertExists()
            ui.onNodeWithText("1 item · 1 unplayed").assertExists()
            ui.onNodeWithText("The server is away. You can browse; playing needs the server.").assertExists()
            ui.onNodeWithText("Try again").assertExists()

            serverRestarted.set(true)
            startServer(port)
            ui.onNodeWithText("Try again").performClick()
            ui.waitUntil(15_000) {
                ui.onAllNodesWithText("The server is away", substring = true).fetchSemanticsNodes().isEmpty() &&
                    ui.onAllNodesWithText("3 items · 2 unplayed").fetchSemanticsNodes().isNotEmpty()
            }
        } finally {
            releasePage2.countDown()
        }
    }

    @Test
    fun backOnFirstSyncConfirmsAndReturnsToChooseServer() {
        val releasePage1 = CountDownLatch(1)
        changesHandler = {
            releasePage1.await(15, TimeUnit.SECONDS)
            200 to """{"instance_id":"alpha","epoch":"epoch-one","since":0,"upto":0,"latest":0,"total":{"items":0}}"""
        }
        try {
            start()
            awaitText("Waiting for approval")
            press(Key.DirectionCenter)
            awaitText("Sign in to Juniper")
            ui.onNodeWithText("Sign in").performClick()
            awaitText("Getting your library")
            assertTrue(flow.page is Page.FirstSync)

            ui.activityRule.scenario.onActivity { it.onBackPressedDispatcher.onBackPressed() }
            ui.waitForIdle()
            awaitText("Stop getting your library?")
            ui.onNodeWithText("Cancel").assertIsFocused()
            press(Key.DirectionCenter)
            ui.onNodeWithText("Stop getting your library?").assertDoesNotExist()
            assertTrue(flow.page is Page.FirstSync)

            ui.activityRule.scenario.onActivity { it.onBackPressedDispatcher.onBackPressed() }
            ui.waitForIdle()
            awaitText("Stop getting your library?")
            press(Key.DirectionDown)
            ui.onNodeWithText("Stop").assertIsFocused()
            press(Key.DirectionCenter)
            releasePage1.countDown()
            ui.waitUntil(15_000) {
                ui.onAllNodesWithText("Choose your server").fetchSemanticsNodes().isNotEmpty() &&
                    flow.page is Page.Choose
            }
            assertNull(runBlocking { open().accounts.read() })
            assertTrue(directory.resolve("copies").listFiles().orEmpty().isEmpty())
        } finally {
            releasePage1.countDown()
        }
    }
}
