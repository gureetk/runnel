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
        200 to """{"instance_id":"alpha","epoch":"epoch-one","since":0,"upto":0,"latest":0,"reset":false,"total":{"items":0},"items":[],"state":[],"prefs":[],"list":[],"deleted":[],"libraries":[],"library_ids":[]}"""
    }
    @Volatile private var changesWithAuth: ((String?, String?) -> Pair<Int, String>)? = null
    @Volatile private var serverHandler: (String?) -> Pair<Int, String> = {
        200 to """{"product":"runnel","name":"Juniper","version":"dev","instance_id":"alpha",
            "epoch":"epoch-one","setup_done":true,"api":{"version":1,"revision":38,"features":["token_scope","pairing","changes","epoch"]}}"""
    }
    @Volatile private var meHandler: (String?) -> Pair<Int, String> = { auth ->
        val id = if (auth == "Bearer example1") 1 else 2
        200 to """{"user":${user(id)},"device":{"scope":"playback"}}"""
    }
    @Volatile private var pairPollHandler: (() -> Pair<Int, String>)? = null
    @Volatile private var copyDriver: androidx.sqlite.SQLiteDriver = AndroidSQLiteDriver()
    @Volatile private var blockCopyDelete: ((Long) -> Boolean)? = null
    private lateinit var flow: SignInFlow
    private var theme = Colorway.Paper
    private val logins = AtomicInteger()
    @Volatile private var logoutStatus = 401
    private val starts = AtomicInteger()
    private val polls = AtomicInteger()
    private val writes = AtomicInteger()
    private val release = CompletableDeferred<Unit>()
    @Volatile private var delayWrite = false
    @Volatile private var failSignInWrite = false
    @Volatile private var startStatus = 200
    @Volatile private var loginStatus = 200
    @Volatile private var approved = false
    @Volatile private var holdPoll = false
    private val finishPoll = CountDownLatch(1)
    private val storage = object : SignInStorage by file {
        override suspend fun replace(bytes: ByteArray) {
            if (failSignInWrite) throw java.io.IOException("simulated sign-in storage write failure")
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
                val auth = it.requestHeaders.getFirst("Authorization")
                if (it.requestURI.path.endsWith("/login")) logins.incrementAndGet()
                val (status, response) = when (it.requestURI.path.removePrefix("/api/v1/")) {
                    "server" -> serverHandler(auth)
                    "auth/pair/start" -> {
                        starts.incrementAndGet()
                        startStatus to """{"code":"CDE234","secret":"private-ticket","expires_in_ms":60000,"poll_every_ms":500}"""
                    }
                    "auth/pair/poll" -> {
                        polls.incrementAndGet()
                        if (holdPoll) finishPoll.await(15, TimeUnit.SECONDS)
                        pairPollHandler?.invoke() ?: if (approved) 200 to login(1) else 202 to """{"waiting":true}"""
                    }
                    "auth/login" -> loginStatus to when (loginStatus) {
                        200 -> login(if ("Sage" in request) 2 else 1)
                        else -> "invalid"
                    }
                    "auth/me" -> meHandler(auth)
                    "auth/logout" -> {
                        if (logoutStatus != 204) it.responseHeaders.set("Content-Type", "malformed")
                        logoutStatus to "{}"
                    }
                    "libraries" -> 200 to """{"libraries":[]}"""
                    "changes" -> changesWithAuth?.invoke(it.requestURI.rawQuery, auth) ?: changesHandler(it.requestURI.rawQuery)
                    else -> 404 to "{}"
                }
                if (status == 204) {
                    it.sendResponseHeaders(204, -1)
                } else {
                    val bytes = response.encodeToByteArray()
                    it.sendResponseHeaders(status, bytes.size.toLong())
                    it.responseBody.write(bytes)
                }
            }
        }
        server.start()
    }

    @After
    fun close() {
        blockCopyDelete = null
        failSignInWrite = false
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
        val baseDriver = copyDriver
        val baseStore = FileCopyStore(directory.resolve("copies"), baseDriver)
        val store = object : LocalCopyStore by baseStore {
            override suspend fun remove(userId: Long): Boolean {
                if (blockCopyDelete?.invoke(userId) == true) return false
                return baseStore.remove(userId)
            }
        }
        val accounts = SignIns.open(client, storage, "TV", store)
        val sync = LibrarySync(client, accounts, store)
        sync.reconcile()
        return TvSession(accounts, sync)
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
                    "instance_id":"alpha","epoch":"epoch-one","since":0,"upto":2,"latest":4,"reset":false,
                    "total":{"items":3},
                    "libraries":[
                        {"id":1,"name":"Films","kind":"movies","new_on_home":true,"roots":[{"id":10,"available":true}],"seq":1},
                        {"id":2,"name":"Shows","kind":"shows","new_on_home":true,"roots":[{"id":20,"available":true}],"seq":1}
                    ],
                    "library_ids":[1,2],
                    "items":[
                        {"id":101,"type":"movie","library_id":1,"title":"Amber Clockwork","sort_title":"amber clockwork","available":true,"added_at":1,"seq":1},
                        {"id":102,"type":"movie","library_id":1,"title":"Paper Comets","sort_title":"paper comets","available":true,"added_at":2,"seq":2}
                    ],
                    "state":[],"prefs":[],"list":[],"deleted":[]
                }"""
                2L -> {
                    releasePage2.await(15, TimeUnit.SECONDS)
                    200 to """{
                        "instance_id":"alpha","epoch":"epoch-one","since":2,"upto":4,"latest":4,"reset":false,
                        "library_ids":[1,2],"libraries":[],
                        "items":[
                            {"id":201,"type":"series","library_id":2,"title":"Harbor Lantern","sort_title":"harbor lantern","available":true,"added_at":3,"seq":3},
                            {"id":202,"type":"episode","library_id":2,"series_id":201,"season":1,"episode":1,"title":"Pilot","sort_title":"pilot","available":true,"added_at":3,"seq":3}
                        ],
                        "state":[
                            {"item_id":101,"position_ms":0,"played":true,"play_count":1,"seq":4}
                        ],
                        "prefs":[],"list":[],"deleted":[]
                    }"""
                }
                4L -> if (!serverRestarted.get()) {
                    200 to """{"instance_id":"alpha","epoch":"epoch-one","since":4,"upto":4,"latest":4,"reset":false,"items":[],"state":[],"prefs":[],"list":[],"deleted":[],"libraries":[],"library_ids":[1,2]}"""
                } else {
                    200 to """{
                        "instance_id":"alpha","epoch":"epoch-one","since":4,"upto":5,"latest":5,"reset":false,
                        "library_ids":[1,2],"libraries":[],
                        "items":[
                            {"id":103,"type":"movie","library_id":1,"title":"Silver Lantern","sort_title":"silver lantern","available":true,"added_at":5,"seq":5}
                        ],
                        "state":[],"prefs":[],"list":[],"deleted":[]
                    }"""
                }
                else -> 200 to """{"instance_id":"alpha","epoch":"epoch-one","since":5,"upto":5,"latest":5,"reset":false,"items":[],"state":[],"prefs":[],"list":[],"deleted":[],"libraries":[],"library_ids":[1,2]}"""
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
            awaitText("The server is away. You can browse; playing needs the server.")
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
            200 to """{"instance_id":"alpha","epoch":"epoch-one","since":0,"upto":0,"latest":0,"reset":false,"total":{"items":0},"items":[],"state":[],"prefs":[],"list":[],"deleted":[],"libraries":[],"library_ids":[]}"""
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

    private fun seedCompletedCopies(vararg names: String) {
        runBlocking {
            val session = open()
            session.accounts.connect(address)
            for (name in names) {
                val person = session.accounts.login(name, "example")
                session.sync.sync(person.user.id)
                session.sync.close(person.user.id)
            }
        }
    }

    private val twoLibrariesPage = """{
        "instance_id":"alpha","epoch":"epoch-one","since":0,"upto":2,"latest":2,"reset":false,
        "total":{"items":2},
        "libraries":[
            {"id":1,"name":"Films","kind":"movies","new_on_home":true,"roots":[{"id":10,"available":true}],"seq":1},
            {"id":2,"name":"Shows","kind":"shows","new_on_home":true,"roots":[{"id":20,"available":true}],"seq":2}
        ],
        "library_ids":[1,2],
        "items":[
            {"id":101,"type":"movie","library_id":1,"title":"Amber","sort_title":"amber","available":true,"added_at":1,"seq":1},
            {"id":201,"type":"series","library_id":2,"title":"Harbor","sort_title":"harbor","available":true,"added_at":2,"seq":2}
        ],
        "state":[],"prefs":[],"list":[],"deleted":[]
    }"""

    private val unchangedTwoLibrariesPage =
        """{"instance_id":"alpha","epoch":"epoch-one","since":2,"upto":2,"latest":2,"reset":false,"items":[],"state":[],"prefs":[],"list":[],"deleted":[],"libraries":[],"library_ids":[1,2]}"""

    @Test
    fun secondPersonStoppingFirstSyncPreservesFirstPersonAndHandlesDelayedPage() {
        val sagePageStarted = CountDownLatch(1)
        val releaseSagePage = CountDownLatch(1)
        logoutStatus = 204
        changesWithAuth = { query, auth ->
            if (auth == "Bearer example2") {
                sagePageStarted.countDown()
                releaseSagePage.await(15, TimeUnit.SECONDS)
                200 to """{"instance_id":"alpha","epoch":"epoch-one","since":0,"upto":1,"latest":1,"reset":false,"total":{"items":1},"libraries":[{"id":9,"name":"Kids","kind":"movies","new_on_home":true,"roots":[{"id":90,"available":true}],"seq":1}],"library_ids":[9],"items":[{"id":901,"type":"movie","library_id":9,"title":"Kite","sort_title":"kite","available":true,"added_at":1,"seq":1}],"state":[],"prefs":[],"list":[],"deleted":[]}"""
            } else {
                when (queryLong(query, "since")) {
                    0L -> 200 to twoLibrariesPage
                    else -> 200 to unchangedTwoLibrariesPage
                }
            }
        }
        try {
            seedCompletedCopies("Iris")
            attach()
            awaitHome()
            ui.onNodeWithText("Films").assertExists()

            // Open PersonPanel -> Add a person -> sign in as Sage with password -> FirstSync.
            press(Key.DirectionCenter)
            awaitText("Add a person")
            ui.onNodeWithText("Add a person").performClick()
            awaitText("Add a person to this TV")
            press(Key.DirectionCenter)
            awaitText("Sign in to Juniper")
            ui.onNodeWithContentDescription("Name").performKeyInput { pressKey(Key.DirectionCenter) }
            ui.onNodeWithContentDescription("Name").performTextInput("Sage")
            ui.onNodeWithText("Sign in").performClick()
            awaitText("Getting your library")
            ui.waitUntil(10_000) { sagePageStarted.count == 0L }

            // Back -> Cancel keeps FirstSync running.
            ui.activityRule.scenario.onActivity { it.onBackPressedDispatcher.onBackPressed() }
            ui.waitForIdle()
            awaitText("Stop getting your library?")
            ui.onNodeWithText("Cancel").assertIsFocused().performClick()
            assertTrue(flow.page is Page.FirstSync)

            // Back -> Confirm Stop -> must sign out ONLY Sage and preserve Iris!
            ui.activityRule.scenario.onActivity { it.onBackPressedDispatcher.onBackPressed() }
            ui.waitForIdle()
            awaitText("Stop getting your library?")
            awaitText("This signs Sage out and removes their incomplete library copy. Other saved people stay signed in.")
            ui.onNodeWithText("Stop").performClick()
            releaseSagePage.countDown()

            awaitHome()
            assertEquals(listOf("Iris"), savedNames())
            ui.onNodeWithText("Iris").assertExists()
            ui.onNodeWithText("Films").assertExists()
            assertTrue(directory.resolve("copies/user_1.db").exists())
            assertFalse(directory.resolve("copies/user_2.db").exists())

            // Restarting after confirmation still opens straight to Iris's complete Home.
            recreate(newProcess = true)
            awaitHome()
            assertEquals(listOf("Iris"), savedNames())
            ui.onNodeWithText("Films").assertExists()
        } finally {
            releaseSagePage.countDown()
        }
    }

    @Test
    fun offlineAddPersonFromSinglePersonPanelAndMultiPersonPickerRecoversWithoutCrash() {
        changesHandler = { query ->
            when (queryLong(query, "since")) {
                0L -> 200 to twoLibrariesPage
                else -> 200 to unchangedTwoLibrariesPage
            }
        }
        // Part A: single-person offline Home -> Add a person.
        seedCompletedCopies("Iris")
        server.stop(0)
        attach()
        awaitHome()
        press(Key.DirectionCenter)
        awaitText("Add a person")
        ui.onNodeWithText("Add a person").performClick()
        awaitText("No answer")
        // Must not offer password sign-in before verifying /server!
        ui.onNodeWithText("Sign in with a password instead").assertDoesNotExist()
        // Safe Back returns to offline Home.
        ui.activityRule.scenario.onActivity { it.onBackPressedDispatcher.onBackPressed() }
        ui.waitForIdle()
        assertTrue(flow.page is Page.Dashboard)

        // Reconnect and Add a person succeeds into pairing.
        startServer(port)
        ui.onNodeWithText("Add a person").performClick()
        awaitText("Add a person to this TV")
        assertTrue(flow.page is Page.Pair)

        // Part B: multi-person offline picker -> Add person.
        runBlocking {
            val session = open()
            session.accounts.connect(address)
            val sage = session.accounts.login("Sage", "example")
            session.sync.sync(sage.user.id)
            session.sync.close(sage.user.id)
        }
        server.stop(0)
        recreate(newProcess = true)
        awaitText("Who’s watching?")
        ui.onNodeWithText("Add person").performClick()
        awaitText("No answer")
        ui.onNodeWithText("Sign in with a password instead").assertDoesNotExist()
        // Back safely returns to Who's watching?
        ui.activityRule.scenario.onActivity { it.onBackPressedDispatcher.onBackPressed() }
        ui.waitForIdle()
        awaitText("Who’s watching?")
        // Restart server -> Add person -> Try again reaches pairing.
        startServer(port)
        ui.onNodeWithText("Add person").performClick()
        awaitText("Add a person to this TV")
        assertTrue(flow.page is Page.Pair)
    }

    @Test
    fun damagedCopyOnStartupDoesNotCrashOrEraseCredentialsOrOtherUser() {
        changesHandler = { query ->
            when (queryLong(query, "since")) {
                0L -> 200 to twoLibrariesPage
                else -> 200 to unchangedTwoLibrariesPage
            }
        }
        seedCompletedCopies("Iris", "Sage")
        // Production uses BundledSQLiteDriver, which raises SQLITE_NOTADB (26) on a non-SQLite file
        // rather than silently wiping it via Android's DefaultDatabaseErrorHandler. Match that in
        // Robolectric so the UI recovery path is exercised against a genuinely damaged file on disk.
        val sqliteHeader = "SQLite format 3\u0000".encodeToByteArray()
        val baseDriver = AndroidSQLiteDriver()
        copyDriver = object : androidx.sqlite.SQLiteDriver {
            override fun open(fileName: String): androidx.sqlite.SQLiteConnection {
                val f = java.io.File(fileName)
                if (f.exists() && f.length() > 0L) {
                    val header = f.inputStream().use { it.readNBytes(16) }
                    if (!header.contentEquals(sqliteHeader)) {
                        throw androidx.sqlite.SQLiteException("Error code: 26, message: file is not a database")
                    }
                }
                return baseDriver.open(fileName)
            }
        }
        directory.resolve("copies/user_1.db").writeBytes("corrupted-not-sqlite".repeat(128).encodeToByteArray())

        attach()
        awaitText("Who’s watching?")
        // Selecting Iris must NOT crash and must NOT offer to erase encrypted sign-ins.
        ui.onNodeWithText("Iris").performClick()
        awaitText("Rebuild library copy")
        ui.onNodeWithText("Erase saved sign-ins").assertDoesNotExist()
        assertEquals(listOf("Iris", "Sage"), savedNames())

        // Back returns to Who's watching? where Sage's copy still works completely!
        ui.activityRule.scenario.onActivity { it.onBackPressedDispatcher.onBackPressed() }
        ui.waitForIdle()
        awaitText("Who’s watching?")
        ui.onNodeWithText("Sage").performClick()
        awaitHome()
        ui.onNodeWithText("Films").assertExists()

        // Switch back to Iris, confirm explicit Rebuild library copy -> Iris recovers from zero!
        press(Key.DirectionCenter)
        awaitText("Switch person")
        ui.onNodeWithText("Switch person").performClick()
        awaitText("Who’s watching?")
        ui.onNodeWithText("Iris").performClick()
        awaitText("Rebuild library copy")
        ui.onNodeWithText("Rebuild library copy").performClick()
        awaitText("Rebuild Iris’s library copy?")
        ui.onNodeWithText("Rebuild").performClick()
        awaitHome()
        ui.onNodeWithText("Films").assertExists()
        assertEquals(listOf("Iris", "Sage"), savedNames())
    }

    @Test
    fun fullDatabaseFailureDuringFirstSyncAndIncrementalRefreshPreservesCheckpoint() {
        var capFull = false
        val baseDriver = AndroidSQLiteDriver()
        copyDriver = object : androidx.sqlite.SQLiteDriver {
            override fun open(fileName: String): androidx.sqlite.SQLiteConnection {
                val conn = baseDriver.open(fileName)
                if (!fileName.endsWith("user_1.db")) return conn
                return object : androidx.sqlite.SQLiteConnection by conn {
                    override fun prepare(sql: String): androidx.sqlite.SQLiteStatement {
                        if (sql.startsWith("INSERT INTO items")) {
                            if (capFull) {
                                val pages = conn.prepare("PRAGMA page_count").use {
                                    if (it.step()) it.getLong(0) else 0L
                                }
                                conn.prepare("PRAGMA max_page_count = ${pages + 5L}").use { it.step() }
                            } else {
                                conn.prepare("PRAGMA max_page_count = 1073741823").use { it.step() }
                            }
                        }
                        return conn.prepare(sql)
                    }
                }
            }
        }
        val bigOverview = "z".repeat(4096)
        val bigItemsJson = (10..55).joinToString(",") { id ->
            """{"id":$id,"type":"movie","library_id":1,"title":"Film $id","sort_title":"film $id","overview":"$bigOverview","available":true,"added_at":$id,"seq":$id}"""
        }
        var serveIncrementalBig = false
        val changesCount = AtomicInteger(0)
        val sinceHistory = java.util.Collections.synchronizedList(mutableListOf<Long>())
        changesHandler = { query ->
            changesCount.incrementAndGet()
            val since = queryLong(query, "since")
            sinceHistory += since
            when {
                since == 0L -> 200 to """{
                    "instance_id":"alpha","epoch":"epoch-one","since":0,"upto":2,"latest":60,"reset":false,
                    "total":{"items":47},
                    "libraries":[{"id":1,"name":"Films","kind":"movies","new_on_home":true,"roots":[{"id":10,"available":true}],"seq":1}],
                    "library_ids":[1],
                    "items":[{"id":1,"type":"movie","library_id":1,"title":"First","sort_title":"first","available":true,"added_at":1,"seq":2}],
                    "state":[],"prefs":[],"list":[],"deleted":[]
                }"""
                since == 2L -> 200 to """{
                    "instance_id":"alpha","epoch":"epoch-one","since":2,"upto":60,"latest":60,"reset":false,
                    "libraries":[],"library_ids":[1],
                    "items":[$bigItemsJson],
                    "state":[],"prefs":[],"list":[],"deleted":[]
                }"""
                since == 60L && serveIncrementalBig -> {
                    val more = (100..155).joinToString(",") { id ->
                        """{"id":$id,"type":"movie","library_id":1,"title":"Extra $id","sort_title":"extra $id","overview":"$bigOverview","available":true,"added_at":$id,"seq":$id}"""
                    }
                    200 to """{
                        "instance_id":"alpha","epoch":"epoch-one","since":60,"upto":160,"latest":160,"reset":false,
                        "libraries":[],"library_ids":[1],
                        "items":[$more],
                        "state":[],"prefs":[],"list":[],"deleted":[]
                    }"""
                }
                else -> 200 to """{"instance_id":"alpha","epoch":"epoch-one","since":$since,"upto":$since,"latest":$since,"reset":false,"items":[],"state":[],"prefs":[],"list":[],"deleted":[],"libraries":[],"library_ids":[1]}"""
            }
        }

        // Part A: First Sync commits page 1 (seq=2) and hits SQLITE_FULL on page 2 (46 x 4KB items).
        capFull = true
        start(1)
        awaitText("Not enough storage space")
        assertTrue(flow.page is Page.CopyProblem)
        assertEquals(listOf("Iris"), savedNames())
        val callsWhenFailed = changesCount.get()
        // No automatic retry loop on CopyProblem.
        ui.mainClock.advanceTimeBy(1_000)
        ui.waitForIdle()
        assertEquals(callsWhenFailed, changesCount.get())

        // Free space -> Try again resumes from committed checkpoint (since=2, not 0) and reaches Home!
        sinceHistory.clear()
        capFull = false
        ui.onNodeWithText("Try again").performClick()
        awaitHome()
        assertTrue("retry should resume from committed checkpoint seq=2, saw $sinceHistory", sinceHistory.firstOrNull() == 2L)
        ui.onNodeWithText("47 items · 47 unplayed").assertExists()

        // Part B: Incremental refresh on Home hits SQLITE_FULL -> Home stays browsable with banner!
        capFull = true
        serveIncrementalBig = true
        ui.runOnIdle { (flow.page as Page.Dashboard).syncAttempt++ }
        awaitText("Storage is full")
        assertTrue(flow.page is Page.Dashboard)
        ui.onNodeWithText("Films").assertExists()
        ui.onNodeWithText("47 items · 47 unplayed").assertExists()

        // Free space -> Try again on banner clears error and finishes incremental refresh!
        capFull = false
        ui.onNodeWithText("Try again").performClick()
        ui.waitUntil(15_000) {
            ui.onAllNodesWithText("Storage is full", substring = true).fetchSemanticsNodes().isEmpty() &&
                ui.onAllNodesWithText("103 items · 103 unplayed").fetchSemanticsNodes().isNotEmpty()
        }
    }

    @Test
    fun withdrawnLibraryAfterResetOrPartialRemovalNeverStaysVisibleOnHome() {
        var mode = "seed"
        changesHandler = { query ->
            val since = queryLong(query, "since")
            when (mode) {
                "seed" -> when (since) {
                    0L -> 200 to twoLibrariesPage
                    else -> 200 to unchangedTwoLibrariesPage
                }
                "partial_remove_then_fail" -> when (since) {
                    2L -> 200 to """{"instance_id":"alpha","epoch":"epoch-one","since":2,"upto":4,"latest":6,"reset":false,"items":[],"state":[],"prefs":[],"list":[],"deleted":[],"libraries":[],"library_ids":[1]}"""
                    else -> 503 to "{}"
                }
                "reset_then_fail" -> when (since) {
                    4L -> 200 to """{"instance_id":"alpha","epoch":"epoch-two","since":4,"upto":4,"latest":10,"reset":true,"items":[],"state":[],"prefs":[],"list":[],"deleted":[],"libraries":[],"library_ids":[1]}"""
                    else -> 503 to "{}"
                }
                else -> 503 to "{}"
            }
        }
        seedCompletedCopies("Iris")
        attach()
        awaitHome()
        ui.onNodeWithText("Films").assertExists()
        ui.onNodeWithText("Shows").assertExists()

        // 1. Committed library removal (Shows dropped on page 1) followed by failure on page 2:
        // Shows MUST vanish from Home immediately while Films stays browsable!
        mode = "partial_remove_then_fail"
        ui.runOnIdle { (flow.page as Page.Dashboard).syncAttempt++ }
        awaitText("The server is away")
        ui.onNodeWithText("Films").assertExists()
        ui.onNodeWithText("Shows").assertDoesNotExist()

        // 2. Server sends reset: true followed by failed replacement page:
        // Withdrawn/stale Films MUST NOT remain visible on Home (including across recreation)!
        mode = "reset_then_fail"
        ui.onNodeWithText("Try again").performClick()
        awaitText("The server could not complete")
        assertTrue(flow.page is Page.Problem)
        ui.onNodeWithText("Films").assertDoesNotExist()
        ui.onNodeWithText("Shows").assertDoesNotExist()
        recreate()
        assertTrue(flow.page is Page.Problem)
        ui.onNodeWithText("Films").assertDoesNotExist()
    }

    @Test
    fun profileSwitchWhileRefreshInFlightNeverOverwritesNewPersonHome() {
        val irisRefreshStarted = CountDownLatch(1)
        val releaseIrisRefresh = CountDownLatch(1)
        val irisRefreshDone = CountDownLatch(1)
        var holdIris = false
        changesWithAuth = { query, auth ->
            val since = queryLong(query, "since")
            if (auth == "Bearer example1") {
                if (since == 0L) {
                    200 to """{"instance_id":"alpha","epoch":"epoch-one","since":0,"upto":1,"latest":1,"reset":false,"total":{"items":1},"libraries":[{"id":1,"name":"Iris Films","kind":"movies","new_on_home":true,"roots":[{"id":10,"available":true}],"seq":1}],"library_ids":[1],"items":[{"id":101,"type":"movie","library_id":1,"title":"Iris Movie","sort_title":"iris movie","available":true,"added_at":1,"seq":1}],"state":[],"prefs":[],"list":[],"deleted":[]}"""
                } else {
                    if (holdIris) {
                        irisRefreshStarted.countDown()
                        releaseIrisRefresh.await(15, TimeUnit.SECONDS)
                        irisRefreshDone.countDown()
                    }
                    200 to """{"instance_id":"alpha","epoch":"epoch-one","since":1,"upto":2,"latest":2,"reset":false,"items":[],"state":[],"prefs":[],"list":[],"deleted":[],"libraries":[{"id":1,"name":"Iris Updated","kind":"movies","new_on_home":true,"roots":[{"id":10,"available":true}],"seq":2}],"library_ids":[1]}"""
                }
            } else {
                if (since == 0L) {
                    200 to """{"instance_id":"alpha","epoch":"epoch-one","since":0,"upto":1,"latest":1,"reset":false,"total":{"items":1},"libraries":[{"id":2,"name":"Sage Shows","kind":"shows","new_on_home":true,"roots":[{"id":20,"available":true}],"seq":1}],"library_ids":[2],"items":[{"id":201,"type":"series","library_id":2,"title":"Sage Series","sort_title":"sage series","available":true,"added_at":1,"seq":1}],"state":[],"prefs":[],"list":[],"deleted":[]}"""
                } else {
                    200 to """{"instance_id":"alpha","epoch":"epoch-one","since":1,"upto":1,"latest":1,"reset":false,"items":[],"state":[],"prefs":[],"list":[],"deleted":[],"libraries":[],"library_ids":[2]}"""
                }
            }
        }
        try {
            seedCompletedCopies("Iris", "Sage")
            holdIris = true
            attach()
            awaitText("Who’s watching?")
            ui.onNodeWithText("Iris").performClick()
            awaitHome()
            ui.onNodeWithText("Iris Films").assertExists()
            ui.waitUntil(10_000) {
                org.robolectric.shadows.ShadowLooper.idleMainLooper()
                irisRefreshStarted.count == 0L
            }

            // Switch to Sage while Iris's refresh is still in flight.
            press(Key.DirectionCenter)
            awaitText("Switch person")
            ui.onNodeWithText("Switch person").performClick()
            awaitText("Who’s watching?")
            ui.onNodeWithText("Sage").performClick()
            awaitHome()
            ui.onNodeWithText("Sage Shows").assertExists()

            // Release Iris's stale in-flight refresh -> must NEVER overwrite Sage's Home!
            releaseIrisRefresh.countDown()
            ui.waitUntil(10_000) {
                org.robolectric.shadows.ShadowLooper.idleMainLooper()
                irisRefreshDone.count == 0L
            }
            ui.waitForIdle()
            assertEquals("Sage", (flow.page as Page.Dashboard).home.person.name)
            ui.onNodeWithText("Sage Shows").assertExists()
            ui.onNodeWithText("Iris Updated").assertDoesNotExist()
            ui.onNodeWithText("Iris Films").assertDoesNotExist()
        } finally {
            releaseIrisRefresh.countDown()
        }
    }

    @Test
    fun midSyncInstanceChangeRechecksServerWithoutCredentialsAndStartsFresh() {
        var instanceChanged = false
        val serverAuthSeen = mutableListOf<String?>()
        serverHandler = { auth ->
            serverAuthSeen += auth
            if (!instanceChanged) {
                200 to """{"product":"runnel","name":"Juniper","version":"dev","instance_id":"alpha",
                    "epoch":"epoch-one","setup_done":true,"api":{"version":1,"revision":38,"features":["token_scope","pairing","changes","epoch"]}}"""
            } else {
                200 to """{"product":"runnel","name":"Cedar","version":"dev","instance_id":"beta",
                    "epoch":"epoch-beta","setup_done":true,"api":{"version":1,"revision":38,"features":["token_scope","pairing","changes","epoch"]}}"""
            }
        }
        changesHandler = { query ->
            if (!instanceChanged) {
                when (queryLong(query, "since")) {
                    0L -> 200 to twoLibrariesPage
                    else -> 200 to unchangedTwoLibrariesPage
                }
            } else {
                200 to """{"instance_id":"beta","epoch":"epoch-beta","since":2,"upto":3,"latest":3,"reset":false,"items":[],"state":[],"prefs":[],"list":[],"deleted":[],"libraries":[],"library_ids":[]}"""
            }
        }
        seedCompletedCopies("Iris")
        attach()
        awaitHome()
        ui.onNodeWithText("Films").assertExists()

        // Server is replaced by a different instance ("beta" / "Cedar") at the same address.
        instanceChanged = true
        ui.runOnIdle { (flow.page as Page.Dashboard).syncAttempt++ }
        awaitText("Sign in to Cedar")
        assertTrue(flow.page is Page.Pair)
        ui.onNodeWithText("Films").assertDoesNotExist()
        assertTrue(serverAuthSeen.all { it == null })
        assertEquals("beta", runBlocking { open().accounts.read()?.instanceId })
        assertTrue(savedNames().isEmpty())
        assertFalse(directory.resolve("copies/user_1.db").exists())
    }

    @Test
    fun cachedHomeAppearsBeforeDelayedServerCheckAndSurvivesServer5xx() {
        changesHandler = { query ->
            when (queryLong(query, "since")) {
                0L -> 200 to twoLibrariesPage
                else -> 200 to unchangedTwoLibrariesPage
            }
        }
        seedCompletedCopies("Iris")

        val serverStarted = CountDownLatch(1)
        val releaseServer = CountDownLatch(1)
        val serverReturned = AtomicBoolean(false)
        serverHandler = {
            serverStarted.countDown()
            releaseServer.await(30, TimeUnit.SECONDS)
            serverReturned.set(true)
            503 to "{}"
        }
        try {
            attach()
            // Cached Home MUST appear promptly (well under Ktor's 15s timeout) BEFORE /server finishes!
            ui.waitUntil(3_000) {
                ui.onAllNodesWithText("Films").fetchSemanticsNodes().isNotEmpty() && flow.page is Page.Dashboard
            }
            assertFalse("cached Home must render before /server returns", serverReturned.get())
            ui.onNodeWithText("Films").assertExists()
            ui.onNodeWithText("Shows").assertExists()

            // Wait for background /server to start, then return HTTP 503 -> stays on Home with serverAway!
            assertTrue(serverStarted.await(10, TimeUnit.SECONDS))
            releaseServer.countDown()
            awaitText("The server is away")
            assertTrue(flow.page is Page.Dashboard)
            ui.onNodeWithText("Films").assertExists()
            ui.onNodeWithText("Shows").assertExists()
        } finally {
            releaseServer.countDown()
        }
    }

    @Test
    fun cachedPickerRendersBeforeDelayedServerAndMeFailureRevocationAndRecreatedRefreshHandledCleanly() {
        val sageChangesCalls = AtomicInteger(0)
        val irisMeStatus = AtomicInteger(503)
        changesWithAuth = { query, auth ->
            val since = queryLong(query, "since")
            when {
                since == 0L -> 200 to twoLibrariesPage
                auth == "Bearer example1" && irisMeStatus.get() == 401 -> 401 to """{"error":{"code":"unauthorized"}}"""
                auth == "Bearer example2" && since == 2L -> {
                    sageChangesCalls.incrementAndGet()
                    200 to """{
                        "instance_id":"alpha","epoch":"epoch-one","since":2,"upto":3,"latest":3,"reset":false,
                        "libraries":[],"library_ids":[1,2],
                        "items":[{"id":102,"type":"movie","library_id":1,"title":"Sage Verified","sort_title":"sage verified","available":true,"added_at":3,"seq":3}],
                        "state":[],"prefs":[],"list":[],"deleted":[]
                    }"""
                }
                else -> 200 to """{"instance_id":"alpha","epoch":"epoch-one","since":$since,"upto":$since,"latest":$since,"reset":false,"items":[],"state":[],"prefs":[],"list":[],"deleted":[],"libraries":[],"library_ids":[1,2]}"""
            }
        }
        seedCompletedCopies("Iris", "Sage")

        val serverStarted = CountDownLatch(1)
        val releaseServer = CountDownLatch(1)
        val serverReturned = AtomicBoolean(false)
        val meCalls = AtomicInteger(0)
        val sageMeCalls = AtomicInteger(0)
        serverHandler = {
            serverStarted.countDown()
            releaseServer.await(30, TimeUnit.SECONDS)
            serverReturned.set(true)
            200 to """{"product":"runnel","name":"Juniper","version":"dev","instance_id":"alpha",
                "epoch":"epoch-one","setup_done":true,"api":{"version":1,"revision":38,"features":["token_scope","pairing","changes","epoch"]}}"""
        }
        meHandler = { auth ->
            meCalls.incrementAndGet()
            when (auth) {
                "Bearer example1" -> when (irisMeStatus.get()) {
                    503 -> 503 to "{}"
                    401 -> 401 to """{"error":{"code":"unauthorized"}}"""
                    else -> 200 to """{"user":${user(1)},"device":{"scope":"playback"}}"""
                }
                "Bearer example2" -> {
                    sageMeCalls.incrementAndGet()
                    200 to """{"user":${user(2)},"device":{"scope":"playback"}}"""
                }
                else -> 401 to """{"error":{"code":"unauthorized"}}"""
            }
        }
        try {
            attach()
            // 1. Cached multi-person picker renders BEFORE delayed /server finishes!
            ui.waitUntil(3_000) {
                ui.onAllNodesWithText("Who’s watching?").fetchSemanticsNodes().isNotEmpty() && flow.page is Page.Watching
            }
            assertFalse("cached picker must render before /server returns", serverReturned.get())
            assertTrue(serverStarted.await(10, TimeUnit.SECONDS))
            releaseServer.countDown()

            // 2. Selecting Iris opens cached Home; /auth/me 503 keeps Home usable with serverAway (not error screen).
            ui.onNodeWithText("Iris").performClick()
            awaitHome()
            awaitText("The server is away")
            ui.onNodeWithText("Films").assertExists()

            // Recreating Activity on Home must NOT trigger a duplicate sync or retry loop.
            val meCountBeforeRecreate = meCalls.get()
            recreate()
            ui.waitForIdle()
            assertEquals(meCountBeforeRecreate, meCalls.get())

            // 3. Revoked token for Iris (401) removes ONLY Iris while keeping Sage valid;
            // wait for Sage's own /auth/me verification and /changes refresh to finish.
            irisMeStatus.set(401)
            ui.onNodeWithText("Try again").performClick()
            ui.waitUntil(15_000) {
                org.robolectric.shadows.ShadowLooper.idleMainLooper()
                sageMeCalls.get() >= 1 && (
                    (flow.page is Page.Dashboard &&
                        (flow.page as Page.Dashboard).home.person.name == "Sage" &&
                        sageChangesCalls.get() >= 1 &&
                        ui.onAllNodesWithText("2 items · 2 unplayed").fetchSemanticsNodes().isNotEmpty()) ||
                        flow.page is Page.Pair
                )
            }
            ui.waitForIdle()
            assertTrue("Sage must remain on Dashboard after verification, got ${flow.page}", flow.page is Page.Dashboard)
            val sageHome = (flow.page as Page.Dashboard).home
            assertEquals("Sage", sageHome.person.name)
            assertFalse("Sage's refresh must complete online", sageHome.serverAway)
            assertTrue("Sage's /changes refresh must complete", sageChangesCalls.get() >= 1)
            ui.onNodeWithText("2 items · 2 unplayed").assertExists()
            assertEquals(listOf("Sage"), savedNames())
            assertFalse(directory.resolve("copies/user_1.db").exists())
            assertTrue(directory.resolve("copies/user_2.db").exists())

            // 4. Persisted accounts and Sage's refreshed Home survive Activity recreation.
            recreate()
            ui.waitForIdle()
            assertTrue(flow.page is Page.Dashboard)
            assertEquals("Sage", (flow.page as Page.Dashboard).home.person.name)
            ui.onNodeWithText("2 items · 2 unplayed").assertExists()
            assertEquals(listOf("Sage"), savedNames())
            assertFalse(directory.resolve("copies/user_1.db").exists())
            assertTrue(directory.resolve("copies/user_2.db").exists())
        } finally {
            releaseServer.countDown()
        }
    }

    @Test
    fun revokingAllSavedAccountsClearsEveryCopyAndReturnsToPairing() {
        val revokedTokens = java.util.Collections.synchronizedSet(mutableSetOf<String>())
        val rejectedMeTokens = java.util.Collections.synchronizedSet(mutableSetOf<String>())
        changesWithAuth = { query, auth ->
            val since = queryLong(query, "since")
            if (auth != null && auth in revokedTokens) {
                401 to """{"error":{"code":"unauthorized"}}"""
            } else if (since == 0L) {
                200 to twoLibrariesPage
            } else if (auth == "Bearer example1" && since == 2L) {
                200 to """{
                    "instance_id":"alpha","epoch":"epoch-one","since":2,"upto":3,"latest":3,"reset":false,
                    "libraries":[],"library_ids":[1,2],
                    "items":[{"id":102,"type":"movie","library_id":1,"title":"Iris Ready","sort_title":"iris ready","available":true,"added_at":3,"seq":3}],
                    "state":[],"prefs":[],"list":[],"deleted":[]
                }"""
            } else {
                200 to """{"instance_id":"alpha","epoch":"epoch-one","since":$since,"upto":$since,"latest":$since,"reset":false,"items":[],"state":[],"prefs":[],"list":[],"deleted":[],"libraries":[],"library_ids":[1,2]}"""
            }
        }
        meHandler = { auth ->
            when {
                auth != null && auth in revokedTokens -> {
                    rejectedMeTokens += auth
                    401 to """{"error":{"code":"unauthorized"}}"""
                }
                auth == "Bearer example1" -> 200 to """{"user":${user(1)},"device":{"scope":"playback"}}"""
                auth == "Bearer example2" -> 200 to """{"user":${user(2)},"device":{"scope":"playback"}}"""
                else -> 401 to """{"error":{"code":"unauthorized"}}"""
            }
        }

        seedCompletedCopies("Iris", "Sage")
        attach()
        awaitText("Who’s watching?")
        ui.onNodeWithText("Iris").performClick()
        awaitHome()
        awaitText("2 items · 2 unplayed")
        ui.waitForIdle()
        ui.onNodeWithText("Films").assertExists()
        assertTrue(directory.resolve("copies/user_1.db").exists())
        assertTrue(directory.resolve("copies/user_2.db").exists())

        // Revoke every saved account on the same server ("Juniper" / "alpha") and refresh.
        revokedTokens += "Bearer example1"
        revokedTokens += "Bearer example2"
        ui.runOnIdle { (flow.page as Page.Dashboard).syncAttempt++ }

        ui.waitUntil(15_000) {
            org.robolectric.shadows.ShadowLooper.idleMainLooper()
            flow.page is Page.Pair &&
                "Bearer example1" in rejectedMeTokens &&
                "Bearer example2" in rejectedMeTokens
        }
        awaitText("Sign in to Juniper")
        val pair = flow.page as Page.Pair
        assertEquals("Juniper", pair.server.name)
        assertEquals("alpha", pair.server.id)
        ui.onNodeWithText("Films").assertDoesNotExist()
        assertTrue("all saved accounts must be removed", savedNames().isEmpty())
        assertEquals("alpha", runBlocking { open().accounts.read()?.instanceId })
        assertFalse(directory.resolve("copies/user_1.db").exists())
        assertFalse(directory.resolve("copies/user_2.db").exists())

        // Persisted removal survives Activity recreation and a cold process restart.
        recreate()
        ui.waitForIdle()
        assertTrue(flow.page is Page.Pair)
        awaitText("Sign in to Juniper")
        assertTrue(savedNames().isEmpty())
        assertFalse(directory.resolve("copies/user_1.db").exists())
        assertFalse(directory.resolve("copies/user_2.db").exists())

        val restarted = SignInFlow { open() }
        val loaded = runBlocking { restarted.start().run() }
        val afterConnect = if (loaded is Page.Loading) runBlocking { loaded.run() } else loaded
        assertTrue("cold restart after all accounts revoked must land on Pair, got $afterConnect", afterConnect is Page.Pair)
        assertEquals("alpha", (afterConnect as Page.Pair).server.id)
        assertTrue(savedNames().isEmpty())
    }

    @Test
    fun homeFocusSurvivesActivityRecreationOnFocusedLibraryRow() {
        changesHandler = { query ->
            when (queryLong(query, "since")) {
                0L -> 200 to twoLibrariesPage
                else -> 200 to unchangedTwoLibrariesPage
            }
        }
        seedCompletedCopies("Iris")
        attach()
        awaitHome()
        ui.onNodeWithText("Films").assertExists()
        ui.onNodeWithText("Shows").assertExists()

        // Focus Shows (second library row) and verify merged semantics on the focused element itself.
        press(Key.DirectionDown)
        ui.onNode(isFocused()).assertTextContains("Films")
        press(Key.DirectionDown)
        ui.onNode(isFocused()).assertTextContains("Shows").assertTextContains("1 item")

        // Recreate Activity -> focus remains visible and reachable on Shows with its combined semantics.
        recreate()
        ui.onNode(isFocused()).assertTextContains("Shows").assertTextContains("1 item")
    }

    @Test
    fun failedResetWithWorkingReadsNeverRedisplaysWithdrawnLibraryAcrossRecreationRestartAndRecovery() {
        var failWrites = false
        val baseDriver = AndroidSQLiteDriver()
        copyDriver = object : androidx.sqlite.SQLiteDriver {
            override fun open(fileName: String): androidx.sqlite.SQLiteConnection {
                val conn = baseDriver.open(fileName)
                if (!fileName.endsWith("user_1.db")) return conn
                return object : androidx.sqlite.SQLiteConnection by conn {
                    override fun prepare(sql: String): androidx.sqlite.SQLiteStatement {
                        val trimmed = sql.trimStart().uppercase()
                        if (failWrites && (
                                trimmed.startsWith("BEGIN IMMEDIATE") ||
                                    trimmed.startsWith("DELETE") ||
                                    trimmed.startsWith("INSERT") ||
                                    trimmed.startsWith("UPDATE") ||
                                    trimmed.startsWith("DROP")
                            )
                        ) {
                            throw androidx.sqlite.SQLiteException(
                                "Error code: 8, message: attempt to write a readonly database"
                            )
                        }
                        return conn.prepare(sql)
                    }
                }
            }
        }
        var withdrawn = false
        changesHandler = { query ->
            val since = queryLong(query, "since")
            val epoch = query?.split('&')?.firstOrNull { it.startsWith("epoch=") }?.substringAfter('=')
            when {
                !withdrawn && since == 0L -> 200 to twoLibrariesPage
                !withdrawn -> 200 to unchangedTwoLibrariesPage
                since > 0L && epoch != "epoch-one.1" -> 200 to
                    """{"instance_id":"alpha","epoch":"epoch-one.1","since":$since,"upto":$since,"latest":5,"reset":true,"items":[],"state":[],"prefs":[],"list":[],"deleted":[],"libraries":[],"library_ids":[1]}"""
                since == 0L -> 200 to """{
                    "instance_id":"alpha","epoch":"epoch-one.1","since":0,"upto":5,"latest":5,"reset":false,
                    "total":{"items":1},
                    "libraries":[{"id":1,"name":"Films","kind":"movies","new_on_home":true,"roots":[{"id":10,"available":true}],"seq":1}],
                    "library_ids":[1],
                    "items":[{"id":101,"type":"movie","library_id":1,"title":"Amber","sort_title":"amber","available":true,"added_at":1,"seq":5}],
                    "state":[],"prefs":[],"list":[],"deleted":[]
                }"""
                else -> 200 to
                    """{"instance_id":"alpha","epoch":"epoch-one.1","since":$since,"upto":5,"latest":5,"reset":false,"items":[],"state":[],"prefs":[],"list":[],"deleted":[],"libraries":[],"library_ids":[1]}"""
            }
        }

        // Seed a completed copy with two libraries (Films and Shows).
        seedCompletedCopies("Iris")
        attach()
        awaitHome()
        ui.onNodeWithText("Films").assertExists()
        ui.onNodeWithText("Shows").assertExists()

        // Withdraw Shows, fail DB writes (while reads still work) and also block file deletion so
        // the old DB file stays on disk and readable across recreation and process restart.
        withdrawn = true
        failWrites = true
        blockCopyDelete = { it == 1L }
        ui.runOnIdle { (flow.page as Page.Dashboard).syncAttempt++ }

        // Must NOT fall back to displaying the old copy containing withdrawn Shows.
        awaitText("Rebuild library copy")
        assertTrue("expected CopyProblem after failed reset, got ${flow.page}", flow.page is Page.CopyProblem)
        ui.onNodeWithText("Shows").assertDoesNotExist()
        ui.onNodeWithText("Films").assertDoesNotExist()
        ui.onNodeWithText("Erase saved sign-ins").assertDoesNotExist()
        assertEquals(listOf("Iris"), savedNames())

        // Activity recreation preserves CopyProblem without redisplaying withdrawn libraries.
        recreate(newProcess = false)
        assertTrue(flow.page is Page.CopyProblem)
        ui.onNodeWithText("Shows").assertDoesNotExist()
        ui.onNodeWithText("Films").assertDoesNotExist()
        assertEquals(listOf("Iris"), savedNames())

        // Process restart while writes and file deletion still fail must STILL refuse the old copy.
        recreate(newProcess = true)
        awaitText("Rebuild library copy")
        assertTrue(flow.page is Page.CopyProblem)
        ui.onNodeWithText("Shows").assertDoesNotExist()
        ui.onNodeWithText("Films").assertDoesNotExist()
        assertEquals(listOf("Iris"), savedNames())

        // Eventual recovery: storage becomes writable/deletable again -> Try again rebuilds from 0
        // and displays only the remaining library (Films), never withdrawn Shows.
        failWrites = false
        blockCopyDelete = null
        ui.onNodeWithText("Try again").performClick()
        awaitHome()
        ui.onNodeWithText("Films").assertExists()
        ui.onNodeWithText("Shows").assertDoesNotExist()
        assertEquals(listOf("Iris"), savedNames())
    }

    @Test
    fun warmResumeAfterServerReplacementRejectsOldSessionAndPairsWithReplacementServer() {
        val replaced = AtomicBoolean(false)
        val serverAuthSeen = java.util.Collections.synchronizedList(mutableListOf<String?>())
        val oldTokensSentToB = java.util.Collections.synchronizedList(mutableListOf<String?>())
        serverHandler = { auth ->
            serverAuthSeen += auth
            if (!replaced.get()) {
                200 to """{"product":"runnel","name":"Juniper","version":"0.4.0","instance_id":"alpha",
                    "epoch":"epoch-one","setup_done":true,"api":{"version":1,"revision":38,"features":["token_scope","pairing","changes","epoch"]}}"""
            } else {
                200 to """{"product":"runnel","name":"Cedar","version":"0.5.0","instance_id":"beta",
                    "epoch":"epoch-beta","setup_done":true,"api":{"version":1,"revision":38,"features":["token_scope","pairing","changes","epoch"]}}"""
            }
        }
        meHandler = { auth ->
            if (!replaced.get()) {
                val id = if (auth == "Bearer example1") 1 else 2
                200 to """{"user":${user(id)},"device":{"scope":"playback"}}"""
            } else {
                when (auth) {
                    "Bearer beta-token-1" -> 200 to """{"user":${user(1)},"device":{"scope":"playback"}}"""
                    else -> {
                        oldTokensSentToB += auth
                        401 to """{"error":{"code":"unauthorized"}}"""
                    }
                }
            }
        }
        changesWithAuth = { query, auth ->
            val since = queryLong(query, "since")
            if (!replaced.get()) {
                when (since) {
                    0L -> 200 to twoLibrariesPage
                    2L -> 200 to """{
                        "instance_id":"alpha","epoch":"epoch-one","since":2,"upto":3,"latest":3,"reset":false,
                        "libraries":[],"library_ids":[1,2],
                        "items":[{"id":102,"type":"movie","library_id":1,"title":"Paper","sort_title":"paper","available":true,"added_at":3,"seq":3}],
                        "state":[],"prefs":[],"list":[],"deleted":[]
                    }"""
                    else -> 200 to """{"instance_id":"alpha","epoch":"epoch-one","since":$since,"upto":$since,"latest":$since,"reset":false,"items":[],"state":[],"prefs":[],"list":[],"deleted":[],"libraries":[],"library_ids":[1,2]}"""
                }
            } else if (auth == "Bearer beta-token-1") {
                if (since == 0L) {
                    200 to """{
                        "instance_id":"beta","epoch":"epoch-beta","since":0,"upto":1,"latest":1,"reset":false,
                        "total":{"items":1},
                        "libraries":[{"id":10,"name":"Cedar Films","kind":"movies","new_on_home":true,"roots":[{"id":100,"available":true}],"seq":1}],
                        "library_ids":[10],
                        "items":[{"id":901,"type":"movie","library_id":10,"title":"Cedar Movie","sort_title":"cedar movie","available":true,"added_at":1,"seq":1}],
                        "state":[],"prefs":[],"list":[],"deleted":[]
                    }"""
                } else {
                    200 to """{"instance_id":"beta","epoch":"epoch-beta","since":1,"upto":1,"latest":1,"reset":false,"items":[],"state":[],"prefs":[],"list":[],"deleted":[],"libraries":[],"library_ids":[10]}"""
                }
            } else {
                oldTokensSentToB += auth
                401 to """{"error":{"code":"unauthorized"}}"""
            }
        }
        pairPollHandler = {
            if (approved) 200 to """{"user":${user(1)},"token":"beta-token-1","scope":"playback"}"""
            else 202 to """{"waiting":true}"""
        }

        // 1. Seed two accounts and copies on Server A ("Juniper" / "alpha"), open Iris's Home,
        // and wait for initial refresh to finish cleanly so the in-memory connection is warm on A.
        seedCompletedCopies("Iris", "Sage")
        attach()
        awaitText("Who’s watching?")
        ui.onNodeWithText("Iris").performClick()
        awaitHome()
        awaitText("2 items · 2 unplayed")
        ui.waitForIdle()
        ui.onNodeWithText("Juniper").assertExists()
        ui.onNodeWithText("Films").assertExists()
        assertTrue(directory.resolve("copies/user_1.db").exists())
        assertTrue(directory.resolve("copies/user_2.db").exists())

        // 2. Background the app, replace Server A with Server B ("Cedar" / "beta") at the same
        // address (B rejects A's tokens with 401), then warm-resume.
        ui.activityRule.scenario.moveToState(Lifecycle.State.CREATED)
        replaced.set(true)
        ui.activityRule.scenario.moveToState(Lifecycle.State.RESUMED)

        // 3. Wait for navigation off Iris's Home; must land on Pair for Cedar (not stale Juniper or Sage!).
        ui.waitUntil(15_000) {
            org.robolectric.shadows.ShadowLooper.idleMainLooper()
            flow.page is Page.Pair
        }
        val pair = flow.page as Page.Pair
        assertEquals("expected replacement server Cedar, got ${pair.server}", "Cedar", pair.server.name)
        assertEquals("beta", pair.server.id)
        assertEquals("0.5.0", pair.server.version)
        awaitText("Sign in to Cedar")
        ui.onNodeWithText("Sign in to Juniper").assertDoesNotExist()
        ui.onNodeWithText("Films").assertDoesNotExist()
        assertTrue("server probes must never send credentials", serverAuthSeen.all { it == null })
        assertTrue("old server A tokens must not be sent to server B: $oldTokensSentToB", oldTokensSentToB.isEmpty())

        val savedAfterReplace = runBlocking { open().accounts.read() }
        assertEquals("beta", savedAfterReplace?.instanceId)
        assertEquals("Cedar", savedAfterReplace?.serverName)
        assertEquals("0.5.0", savedAfterReplace?.serverVersion)
        assertTrue("all saved accounts from A must be cleared", savedAfterReplace?.people.orEmpty().isEmpty())
        assertFalse(directory.resolve("copies/user_1.db").exists())
        assertFalse(directory.resolve("copies/user_2.db").exists())

        // 4. Subsequent pairing with Server B succeeds and syncs Cedar's library from zero.
        awaitText("Waiting for approval")
        approved = true
        awaitHome()
        ui.onNodeWithText("Cedar").assertExists()
        ui.onNodeWithText("Cedar Films").assertExists()
        ui.onNodeWithText("Films").assertDoesNotExist()
        assertEquals(listOf("Iris"), savedNames())
        val savedAfterPair = runBlocking { open().accounts.read() }
        assertEquals("beta", savedAfterPair?.instanceId)
        assertEquals("beta", runBlocking { open().sync.state(1, "beta")?.instanceId })
    }

    @Test
    fun warmResumeWhenServerIsOfflineKeepsCopyBrowsableAndRecoversWhenBackOnline() {
        changesHandler = { query ->
            when (val since = queryLong(query, "since")) {
                0L -> 200 to twoLibrariesPage
                2L -> 200 to """{
                    "instance_id":"alpha","epoch":"epoch-one","since":2,"upto":3,"latest":3,"reset":false,
                    "libraries":[],"library_ids":[1,2],
                    "items":[{"id":102,"type":"movie","library_id":1,"title":"Paper","sort_title":"paper","available":true,"added_at":3,"seq":3}],
                    "state":[],"prefs":[],"list":[],"deleted":[]
                }"""
                else -> 200 to """{"instance_id":"alpha","epoch":"epoch-one","since":$since,"upto":$since,"latest":$since,"reset":false,"items":[],"state":[],"prefs":[],"list":[],"deleted":[],"libraries":[],"library_ids":[1,2]}"""
            }
        }
        seedCompletedCopies("Iris")
        attach()
        awaitHome()
        awaitText("2 items · 2 unplayed")
        ui.waitForIdle()
        ui.onNodeWithText("Films").assertExists()
        ui.onNodeWithText("Shows").assertExists()

        // Background, stop server (offline), then warm-resume -> Home remains browsable with banner.
        ui.activityRule.scenario.moveToState(Lifecycle.State.CREATED)
        server.stop(0)
        ui.activityRule.scenario.moveToState(Lifecycle.State.RESUMED)
        awaitText("The server is away")
        assertTrue(flow.page is Page.Dashboard)
        ui.onNodeWithText("Films").assertExists()
        ui.onNodeWithText("Shows").assertExists()
        assertEquals(listOf("Iris"), savedNames())
        assertTrue(directory.resolve("copies/user_1.db").exists())

        // Bring server back online -> Try again clears server-away banner.
        startServer(port)
        ui.onNodeWithText("Try again").performClick()
        ui.waitUntil(15_000) {
            ui.onAllNodesWithText("The server is away", substring = true).fetchSemanticsNodes().isEmpty()
        }
        assertTrue(flow.page is Page.Dashboard)
        ui.onNodeWithText("Films").assertExists()
    }

    @Test
    fun failedResetWithTotalStorageFailureNeverRedisplaysWithdrawnCopyAfterProcessDeathAndOfflineRecovery() {
        var failWrites = false
        val baseDriver = AndroidSQLiteDriver()
        copyDriver = object : androidx.sqlite.SQLiteDriver {
            override fun open(fileName: String): androidx.sqlite.SQLiteConnection {
                val conn = baseDriver.open(fileName)
                if (!fileName.endsWith("user_1.db")) return conn
                return object : androidx.sqlite.SQLiteConnection by conn {
                    override fun prepare(sql: String): androidx.sqlite.SQLiteStatement {
                        val trimmed = sql.trimStart().uppercase()
                        if (failWrites && (
                                trimmed.startsWith("BEGIN IMMEDIATE") ||
                                    trimmed.startsWith("DELETE") ||
                                    trimmed.startsWith("INSERT") ||
                                    trimmed.startsWith("UPDATE") ||
                                    trimmed.startsWith("DROP")
                            )
                        ) {
                            throw androidx.sqlite.SQLiteException(
                                "Error code: 8, message: attempt to write a readonly database"
                            )
                        }
                        return conn.prepare(sql)
                    }
                }
            }
        }
        val sageSeedPage = """{
            "instance_id":"alpha","epoch":"epoch-one","since":0,"upto":1,"latest":1,"reset":false,
            "total":{"items":1},
            "libraries":[{"id":3,"name":"Docs","kind":"videos","new_on_home":true,"roots":[{"id":30,"available":true}],"seq":1}],
            "library_ids":[3],
            "items":[{"id":301,"type":"video","library_id":3,"title":"Harbor","sort_title":"harbor","available":true,"added_at":1,"seq":1}],
            "state":[],"prefs":[],"list":[],"deleted":[]
        }"""
        val withdrawn = AtomicBoolean(false)
        val resetCount = AtomicInteger(0)
        val irisInitialRefreshDone = CountDownLatch(1)
        changesWithAuth = { query, auth ->
            val since = queryLong(query, "since")
            val epoch = query?.split('&')?.firstOrNull { it.startsWith("epoch=") }?.substringAfter('=')
            if (auth == "Bearer example2") {
                if (since == 0L) 200 to sageSeedPage
                else 200 to """{"instance_id":"alpha","epoch":"epoch-one","since":$since,"upto":1,"latest":1,"reset":false,"items":[],"state":[],"prefs":[],"list":[],"deleted":[],"libraries":[],"library_ids":[3]}"""
            } else {
                when {
                    !withdrawn.get() && since == 0L -> 200 to twoLibrariesPage
                    !withdrawn.get() -> {
                        irisInitialRefreshDone.countDown()
                        200 to unchangedTwoLibrariesPage
                    }
                    since > 0L && epoch != "epoch-one.1" -> {
                        // All three storage failures hit after receiving the reset response.
                        if (resetCount.incrementAndGet() == 1) {
                            failWrites = true
                            blockCopyDelete = { it == 1L }
                            failSignInWrite = true
                        }
                        200 to """{"instance_id":"alpha","epoch":"epoch-one.1","since":$since,"upto":$since,"latest":5,"reset":true,"items":[],"state":[],"prefs":[],"list":[],"deleted":[],"libraries":[],"library_ids":[1]}"""
                    }
                    since == 0L -> 200 to """{
                        "instance_id":"alpha","epoch":"epoch-one.1","since":0,"upto":5,"latest":5,"reset":false,
                        "total":{"items":1},
                        "libraries":[{"id":1,"name":"Films","kind":"movies","new_on_home":true,"roots":[{"id":10,"available":true}],"seq":1}],
                        "library_ids":[1],
                        "items":[{"id":101,"type":"movie","library_id":1,"title":"Amber","sort_title":"amber","available":true,"added_at":1,"seq":5}],
                        "state":[],"prefs":[],"list":[],"deleted":[]
                    }"""
                    else -> 200 to """{"instance_id":"alpha","epoch":"epoch-one.1","since":$since,"upto":5,"latest":5,"reset":false,"items":[],"state":[],"prefs":[],"list":[],"deleted":[],"libraries":[],"library_ids":[1]}"""
                }
            }
        }

        // 1. Completed copies: Iris has Films + Shows, Sage has Docs.
        seedCompletedCopies("Iris", "Sage")
        attach()
        awaitText("Who’s watching?")
        ui.onNodeWithText("Iris").performClick()
        awaitHome()
        ui.waitUntil(10_000) {
            org.robolectric.shadows.ShadowLooper.idleMainLooper()
            irisInitialRefreshDone.count == 0L
        }
        ui.waitForIdle()
        ui.onNodeWithText("Films").assertExists()
        ui.onNodeWithText("Shows").assertExists()

        // 2-5. Server withdraws Shows and returns reset; DB writes, copy deletion, and
        // sign-in storage replacement all fail after receiving the reset.
        withdrawn.set(true)
        ui.runOnIdle { flow.refreshOnResume(flow.page as Page.Dashboard) }
        awaitText("Rebuild library copy")
        assertEquals(1, resetCount.get())
        assertTrue("expected CopyProblem after failed reset, got ${flow.page}", flow.page is Page.CopyProblem)
        ui.onNodeWithText("Shows").assertDoesNotExist()
        ui.onNodeWithText("Films").assertDoesNotExist()
        ui.onNodeWithText("Erase saved sign-ins").assertDoesNotExist()
        assertTrue(directory.resolve("copies/user_1.db").exists())

        // Activity recreation before process death also keeps CopyProblem without showing Shows.
        recreate(newProcess = false)
        assertTrue(flow.page is Page.CopyProblem)
        ui.onNodeWithText("Shows").assertDoesNotExist()
        ui.onNodeWithText("Films").assertDoesNotExist()

        // 6-7. Process terminates; storage recovers with the server offline.
        failWrites = false
        blockCopyDelete = null
        failSignInWrite = false
        server.stop(0)
        recreate(newProcess = true)

        // 8-9. Unaffected Sage's copy remains browsable offline and both sign-ins stay intact,
        // while selecting Iris offline MUST NOT redisplay the withdrawn Films/Shows copy.
        awaitText("Who’s watching?")
        assertEquals(listOf("Iris", "Sage"), savedNames())
        ui.onNodeWithText("Sage").performClick()
        awaitHome()
        awaitText("The server is away")
        ui.onNodeWithText("Docs").assertExists()
        ui.onNodeWithText("Shows").assertDoesNotExist()

        press(Key.DirectionCenter)
        awaitText("Switch person")
        ui.onNodeWithText("Switch person").performClick()
        awaitText("Who’s watching?")
        ui.onNodeWithText("Iris").performClick()
        awaitText("No answer")
        assertTrue("expected offline Problem for Iris, got ${flow.page}", flow.page is Page.Problem)
        ui.onNodeWithText("Shows").assertDoesNotExist()
        ui.onNodeWithText("Films").assertDoesNotExist()
        ui.onNodeWithText("Erase saved sign-ins").assertDoesNotExist()
        assertEquals(listOf("Iris", "Sage"), savedNames())
        assertTrue(directory.resolve("copies/user_2.db").exists())

        // 10. Subsequent online recovery rebuilds Iris's copy with only Films while keeping Sage intact.
        startServer(port)
        ui.onNodeWithText("Try again").performClick()
        awaitHome()
        ui.onNodeWithText("Films").assertExists()
        ui.onNodeWithText("Shows").assertDoesNotExist()
        assertEquals(listOf("Iris", "Sage"), savedNames())
        assertEquals(listOf("Docs"), runBlocking { open().sync.libraries(2, "alpha").map { it.name } })
    }

    @Test
    fun singlePersonFailedResetWithTotalStorageFailureDoesNotReopenCachedHomeOffline() {
        var failWrites = false
        val baseDriver = AndroidSQLiteDriver()
        copyDriver = object : androidx.sqlite.SQLiteDriver {
            override fun open(fileName: String): androidx.sqlite.SQLiteConnection {
                val conn = baseDriver.open(fileName)
                if (!fileName.endsWith("user_1.db")) return conn
                return object : androidx.sqlite.SQLiteConnection by conn {
                    override fun prepare(sql: String): androidx.sqlite.SQLiteStatement {
                        val trimmed = sql.trimStart().uppercase()
                        if (failWrites && (
                                trimmed.startsWith("BEGIN IMMEDIATE") ||
                                    trimmed.startsWith("DELETE") ||
                                    trimmed.startsWith("INSERT") ||
                                    trimmed.startsWith("UPDATE") ||
                                    trimmed.startsWith("DROP")
                            )
                        ) {
                            throw androidx.sqlite.SQLiteException(
                                "Error code: 8, message: attempt to write a readonly database"
                            )
                        }
                        return conn.prepare(sql)
                    }
                }
            }
        }
        val withdrawn = AtomicBoolean(false)
        val resetCount = AtomicInteger(0)
        val initialRefreshDone = CountDownLatch(1)
        changesHandler = { query ->
            val since = queryLong(query, "since")
            val epoch = query?.split('&')?.firstOrNull { it.startsWith("epoch=") }?.substringAfter('=')
            when {
                !withdrawn.get() && since == 0L -> 200 to twoLibrariesPage
                !withdrawn.get() -> {
                    initialRefreshDone.countDown()
                    200 to unchangedTwoLibrariesPage
                }
                since > 0L && epoch != "epoch-one.1" -> {
                    if (resetCount.incrementAndGet() == 1) {
                        failWrites = true
                        blockCopyDelete = { it == 1L }
                        failSignInWrite = true
                    }
                    200 to """{"instance_id":"alpha","epoch":"epoch-one.1","since":$since,"upto":$since,"latest":5,"reset":true,"items":[],"state":[],"prefs":[],"list":[],"deleted":[],"libraries":[],"library_ids":[1]}"""
                }
                since == 0L -> 200 to """{
                    "instance_id":"alpha","epoch":"epoch-one.1","since":0,"upto":5,"latest":5,"reset":false,
                    "total":{"items":1},
                    "libraries":[{"id":1,"name":"Films","kind":"movies","new_on_home":true,"roots":[{"id":10,"available":true}],"seq":1}],
                    "library_ids":[1],
                    "items":[{"id":101,"type":"movie","library_id":1,"title":"Amber","sort_title":"amber","available":true,"added_at":1,"seq":5}],
                    "state":[],"prefs":[],"list":[],"deleted":[]
                }"""
                else -> 200 to """{"instance_id":"alpha","epoch":"epoch-one.1","since":$since,"upto":5,"latest":5,"reset":false,"items":[],"state":[],"prefs":[],"list":[],"deleted":[],"libraries":[],"library_ids":[1]}"""
            }
        }

        // 1. Seed single-person completed copy containing Films and Shows.
        seedCompletedCopies("Iris")
        attach()
        awaitHome()
        ui.waitUntil(10_000) {
            org.robolectric.shadows.ShadowLooper.idleMainLooper()
            initialRefreshDone.count == 0L
        }
        ui.waitForIdle()
        ui.onNodeWithText("Films").assertExists()
        ui.onNodeWithText("Shows").assertExists()

        // 2-5. Withdraw Shows and fail DB writes, copy deletion, and sign-in replacement after reset.
        withdrawn.set(true)
        ui.runOnIdle { flow.refreshOnResume(flow.page as Page.Dashboard) }
        awaitText("Rebuild library copy")
        assertEquals(1, resetCount.get())
        ui.onNodeWithText("Shows").assertDoesNotExist()
        ui.onNodeWithText("Films").assertDoesNotExist()
        ui.onNodeWithText("Erase saved sign-ins").assertDoesNotExist()

        // 6-8. Process terminates; storage recovers with server offline -> cold start MUST NOT
        // reopen the cached Home containing withdrawn Shows (SignInFlow.start single-person path).
        failWrites = false
        blockCopyDelete = null
        failSignInWrite = false
        server.stop(0)
        recreate(newProcess = true)
        awaitText("No answer")
        assertTrue("expected offline Problem on cold start, got ${flow.page}", flow.page is Page.Problem)
        ui.onNodeWithText("Shows").assertDoesNotExist()
        ui.onNodeWithText("Films").assertDoesNotExist()
        ui.onNodeWithText("Erase saved sign-ins").assertDoesNotExist()
        assertEquals(listOf("Iris"), savedNames())

        // 10. Subsequent online recovery rebuilds with only Films and re-enables normal offline Home.
        startServer(port)
        ui.onNodeWithText("Try again").performClick()
        awaitHome()
        ui.onNodeWithText("Films").assertExists()
        ui.onNodeWithText("Shows").assertDoesNotExist()
        assertEquals(listOf("Iris"), savedNames())

        server.stop(0)
        recreate(newProcess = true)
        awaitHome()
        awaitText("The server is away")
        ui.onNodeWithText("Films").assertExists()
        ui.onNodeWithText("Shows").assertDoesNotExist()
    }

    @Test
    fun normalOfflineStartupAfterIncrementalRefreshAndTransientErrorOpensCachedHome() {
        val failIncremental = AtomicBoolean(false)
        changesHandler = { query ->
            val since = queryLong(query, "since")
            when {
                since == 0L -> 200 to twoLibrariesPage
                failIncremental.get() -> 503 to "{}"
                since == 2L -> 200 to """{
                    "instance_id":"alpha","epoch":"epoch-one","since":2,"upto":3,"latest":3,"reset":false,
                    "libraries":[],"library_ids":[1,2],
                    "items":[{"id":102,"type":"movie","library_id":1,"title":"Paper","sort_title":"paper","available":true,"added_at":3,"seq":3}],
                    "state":[],"prefs":[],"list":[],"deleted":[]
                }"""
                else -> 200 to """{"instance_id":"alpha","epoch":"epoch-one","since":$since,"upto":$since,"latest":$since,"reset":false,"items":[],"state":[],"prefs":[],"list":[],"deleted":[],"libraries":[],"library_ids":[1,2]}"""
            }
        }
        seedCompletedCopies("Iris")
        attach()
        awaitHome()
        awaitText("2 items · 2 unplayed")
        ui.onNodeWithText("Films").assertExists()
        ui.onNodeWithText("Shows").assertExists()

        // 1. Cold offline restart after a clean incremental refresh opens cached Home promptly.
        server.stop(0)
        recreate(newProcess = true)
        awaitHome()
        awaitText("The server is away")
        ui.onNodeWithText("Films").assertExists()
        ui.onNodeWithText("2 items · 2 unplayed").assertExists()
        ui.onNodeWithText("Shows").assertExists()

        // 2. Transient 503 during an online incremental refresh still keeps offline startup working.
        failIncremental.set(true)
        startServer(port)
        ui.onNodeWithText("Try again").performClick()
        awaitText("The server is away")
        assertTrue(flow.page is Page.Dashboard)
        ui.onNodeWithText("Films").assertExists()

        server.stop(0)
        recreate(newProcess = true)
        awaitHome()
        awaitText("The server is away")
        ui.onNodeWithText("Films").assertExists()
        ui.onNodeWithText("2 items · 2 unplayed").assertExists()
        ui.onNodeWithText("Shows").assertExists()
    }

    @Test
    fun interruptedIncrementalRefreshRequiresOnlineCheckThenResumesIncrementallyWithoutFullRebuild() {
        val incrementalStarted = CountDownLatch(1)
        val releaseIncremental = CountDownLatch(1)
        val holdIncremental = AtomicBoolean(false)
        val serveDelta = AtomicBoolean(false)
        val recoveryQueries = java.util.Collections.synchronizedList(mutableListOf<String?>())
        var crashFileSnapshot: ByteArray? = null

        changesHandler = { query ->
            val since = queryLong(query, "since")
            when {
                since == 0L -> 200 to twoLibrariesPage
                holdIncremental.get() -> {
                    // Snapshot the encrypted sign-ins file while /changes is in flight to simulate SIGKILL.
                    crashFileSnapshot = directory.resolve("accounts").readBytes()
                    incrementalStarted.countDown()
                    releaseIncremental.await(15, TimeUnit.SECONDS)
                    503 to "{}"
                }
                serveDelta.get() -> {
                    recoveryQueries += query
                    if (since == 2L) {
                        200 to """{
                            "instance_id":"alpha","epoch":"epoch-one","since":2,"upto":3,"latest":3,"reset":false,
                            "libraries":[],"library_ids":[1,2],
                            "items":[{"id":102,"type":"movie","library_id":1,"title":"Delta","sort_title":"delta","available":true,"added_at":3,"seq":3}],
                            "state":[],"prefs":[],"list":[],"deleted":[]
                        }"""
                    } else {
                        200 to """{"instance_id":"alpha","epoch":"epoch-one","since":$since,"upto":$since,"latest":$since,"reset":false,"items":[],"state":[],"prefs":[],"list":[],"deleted":[],"libraries":[],"library_ids":[1,2]}"""
                    }
                }
                else -> 200 to unchangedTwoLibrariesPage
            }
        }

        try {
            seedCompletedCopies("Iris")
            holdIncremental.set(true)
            attach()
            awaitHome()
            ui.waitUntil(10_000) {
                org.robolectric.shadows.ShadowLooper.idleMainLooper()
                incrementalStarted.count == 0L
            }
            val crashedBytes = checkNotNull(crashFileSnapshot)

            // Stop server, prevent the dying process from writing anything else to sign-in storage,
            // drain its in-flight sync, restore the exact mid-flight crash snapshot onto disk
            // (simulating abrupt process termination), and cold-start offline.
            failSignInWrite = true
            server.stop(0)
            releaseIncremental.countDown()
            val dyingSync = flow.sync
            ui.activityRule.scenario.onActivity { it.viewModelStore.clear() }
            runBlocking { dyingSync.close(1) }
            directory.resolve("accounts").writeBytes(crashedBytes)
            failSignInWrite = false
            holdIncremental.set(false)
            ui.activityRule.scenario.recreate()
            attach()

            // Offline cold start must conservatively refuse to display the unverified copy,
            // while keeping Iris's sign-in and user_1.db intact on disk.
            awaitText("No answer")
            assertTrue("expected offline Problem after interrupted refresh, got ${flow.page}", flow.page is Page.Problem)
            ui.onNodeWithText("Films").assertDoesNotExist()
            ui.onNodeWithText("Shows").assertDoesNotExist()
            assertEquals(listOf("Iris"), savedNames())
            assertTrue(directory.resolve("copies/user_1.db").exists())

            // Bring server back online -> Try again resumes INCREMENTALLY from since=2 (no since=0 full rebuild!).
            serveDelta.set(true)
            startServer(port)
            ui.onNodeWithText("Try again").performClick()
            awaitHome()
            awaitText("2 items · 2 unplayed")
            ui.onNodeWithText("Films").assertExists()
            ui.onNodeWithText("Shows").assertExists()
            assertTrue(
                "recovery should resume from since=2 without full rebuild, saw $recoveryQueries",
                recoveryQueries.firstOrNull()?.startsWith("since=2&") == true &&
                    recoveryQueries.none { it?.startsWith("since=0&") == true },
            )

            // Once online verification completed, subsequent offline startup opens Home again.
            server.stop(0)
            recreate(newProcess = true)
            awaitHome()
            awaitText("The server is away")
            ui.onNodeWithText("Films").assertExists()
            ui.onNodeWithText("2 items · 2 unplayed").assertExists()
        } finally {
            releaseIncremental.countDown()
        }
    }
}
