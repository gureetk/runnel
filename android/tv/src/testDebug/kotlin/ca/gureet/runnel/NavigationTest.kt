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
import java.util.concurrent.CompletableFuture
import java.util.concurrent.CopyOnWriteArrayList
import java.util.concurrent.CountDownLatch
import java.util.concurrent.TimeUnit
import javax.crypto.KeyGenerator
import kotlin.coroutines.CoroutineContext
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.CoroutineDispatcher
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Runnable
import kotlinx.coroutines.Job
import kotlinx.coroutines.channels.Channel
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
    private var client = RunnelClient(ClientIdentity("runnel-androidtv", "0.1.0", "android-tv"))
    private lateinit var server: HttpServer
    private var port = 0
    private lateinit var address: String
    @Volatile private var changesHandler: (String?) -> Pair<Int, String> = {
        200 to """{"instance_id":"alpha","epoch":"epoch-one","since":0,"upto":0,"latest":0,"reset":false,"total":{"items":0},"items":[],"state":[],"prefs":[],"list":[],"deleted":[],"libraries":[],"library_ids":[]}"""
    }
    @Volatile private var changesWithAuth: ((String?, String?) -> Pair<Int, String>)? = null
    @Volatile private var serverHandler: (String?) -> Pair<Int, String> = {
        200 to """{"product":"runnel","name":"Juniper","version":"dev","instance_id":"alpha",
            "epoch":"epoch-one","setup_done":true,"api":{"version":1,"revision":38,"features":["credits","token_scope","pairing","changes","epoch"]}}"""
    }
    @Volatile private var meHandler: (String?) -> Pair<Int, String> = { auth ->
        val id = if (auth == "Bearer example1") 1 else 2
        200 to """{"user":${user(id)},"device":{"scope":"playback"}}"""
    }
    @Volatile private var pairPollHandler: (() -> Pair<Int, String>)? = null
    @Volatile private var playedHandler: ((String, String, String?) -> Pair<Int, String>)? = null
    @Volatile private var detailHandler: ((String, String?) -> Pair<Int, String>?)? = null
    @Volatile private var pickHandler: (() -> Pair<Int, String>)? = null
    @Volatile private var copyDriver: androidx.sqlite.SQLiteDriver = AndroidSQLiteDriver()
    @Volatile private var blockCopyDelete: ((Long) -> Boolean)? = null
    private lateinit var flow: SignInFlow
    private var settings = TvSettings()
    private val engine = object : PlayerEngine {
        override val events = Channel<EngineEvent>(Channel.UNLIMITED)
        val calls = CopyOnWriteArrayList<String>()
        @Volatile var load = 0
        override fun load(file: EngineFile, atMs: Long, paused: Boolean, hardware: Boolean, audio: EngineTrack?, subtitles: EngineTrack?): Int {
            calls += "load ${file.source.url.substringAfter("/v1/")} at $atMs"
            return ++load
        }
        override fun pause(paused: Boolean) { calls += if (paused) "pause" else "play" }
        override fun seek(ms: Long, exact: Boolean) { calls += "seek $ms" }
        override fun audio(track: EngineTrack?) = Unit
        override fun subtitles(track: EngineTrack?) = Unit
        override fun look(look: SubtitleLook) = Unit
        override fun stats() = CompletableDeferred(EngineStats())
        override fun stop() { calls += "stop" }
        override fun release() { calls += "release" }
    }
    /** What a start went through, in order: its marks, the making of the player, and what the server was asked. */
    private val steps = CopyOnWriteArrayList<String>()
    private val marks = object : Marks {
        override fun begin(step: Marks.Step) = 0.also { steps += step.name }
        override fun end(step: Marks.Step, mark: Int) { steps += "${step.name} ends" }
    }
    /** Whose entries the TV's own home screen may have. */
    @Volatile private var theirs = ""
    /** What it was told to show. */
    private val told = CopyOnWriteArrayList<String>()
    private val tvHome = object : TvHome {
        override suspend fun show(home: Home, entries: List<WatchNext>, cleared: Int) {
            told += home.person.name + entries.joinToString("") { " ${it.card.card.title} ${it.card.state?.positionMs}" }
        }
        override suspend fun only(server: String?, people: List<Long>) { theirs = "$server $people" }
    }
    private var theme = Colorway.Paper
    private val logins = AtomicInteger()
    @Volatile private var logoutStatus = 401
    @Volatile private var logoutHandler: () -> Unit = {}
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
    @Volatile private var failWrite = false
    /** Answers what the calls of Settings ask, by method and path. Null is a server that has no such call. */
    @Volatile private var settingsHandler: ((method: String, path: String, auth: String?, body: String) -> Pair<Int, String>?)? = null
    private val storage = object : SignInStorage by file {
        override suspend fun replace(bytes: ByteArray) {
            if (failWrite) throw java.io.IOException("No space left on device")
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
                val (status, response) = when (val path = it.requestURI.path.removePrefix("/api/v1/")) {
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
                        logoutHandler()
                        if (logoutStatus != 204) it.responseHeaders.set("Content-Type", "malformed")
                        logoutStatus to "{}"
                    }
                    "libraries" -> 200 to """{"libraries":[]}"""
                    "items/101/played", "items/201/played" ->
                        playedHandler?.invoke(path, it.requestMethod, auth) ?: (404 to "{}")
                    "home/pick" -> pickHandler?.invoke() ?: (404 to "{}")
                    "changes" -> changesWithAuth?.invoke(it.requestURI.rawQuery, auth) ?: changesHandler(it.requestURI.rawQuery)
                    else -> settingsHandler?.invoke(it.requestMethod, path, auth, request)
                        ?: detailHandler?.invoke(path, auth) ?: (404 to "{}")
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
        // A request that a test holds back must not hold the others.
        server.executor = requests
        server.start()
    }
    private val requests = java.util.concurrent.Executors.newCachedThreadPool()

    @After
    fun close() {
        blockCopyDelete = null
        finishPoll.countDown()
        release.complete(Unit)
        server.stop(0)
        requests.shutdownNow()
        if (::flow.isInitialized && flow.hasSession) {
            // Allow the main looper to finish callbacks while the last copy handles close.
            val cleanup = CompletableFuture.runAsync { runBlocking { flow.sync.removeAll() } }
            ui.waitUntil(15_000) { cleanup.isDone }
            cleanup.join()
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
        return TvSession(accounts, sync, FileFontStore(directory.resolve("fonts")))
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
            flow = activity.signInFlow(settings, makePlayer = { steps += "made"; TvPlayer(engine) }, tvHome, marks) { open() }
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

    private fun hasCounts(items: Int, unplayed: Int): Boolean = ui.runOnIdle {
        (flow.page as? Page.Dashboard)?.home?.libraries?.any { it.items == items && it.unplayed == unplayed } == true
    }

    private fun openPersonPanel() {
        val person = (flow.page as Page.Dashboard).home.person.name
        ui.onNodeWithContentDescription("Open $person’s person panel").performClick()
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
        ui.onNodeWithContentDescription("Open Sage’s person panel").assertExists()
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
            awaitText("2 of 3 items")
            releasePage2.countDown()
            awaitHome()
            ui.onNodeWithText("Films").assertExists()
            assertTrue(hasCounts(2, 1))
            ui.onNodeWithText("Shows").assertExists()
            assertTrue(hasCounts(1, 1))

            server.stop(0)
            recreate(newProcess = true)
            awaitHome()
            ui.onNodeWithText("Films").assertExists()
            assertTrue(hasCounts(2, 1))
            ui.onNodeWithText("Shows").assertExists()
            assertTrue(hasCounts(1, 1))
            awaitText("The server is away. You can browse; playing needs the server.")
            ui.onNodeWithText("Try again").assertExists()

            ui.onNodeWithText("Films").performClick()
            awaitText("Amber Clockwork")
            ui.onNode(isFocused()).assertTextContains("Amber Clockwork")
            press(Key.DirectionRight)
            ui.onNode(isFocused()).assertTextContains("Paper Comets")
            serverRestarted.set(true)
            startServer(port)
            ui.onNodeWithText("Try again").performClick()
            ui.waitUntil(15_000) {
                ui.onAllNodesWithText("The server is away", substring = true).fetchSemanticsNodes().isEmpty() &&
                    hasCounts(3, 2)
            }
            awaitText("Silver Lantern")
            ui.onNode(isFocused()).assertTextContains("Paper Comets")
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

    private fun movie(id: Int, title: String, seq: Int) =
        """{"id":$id,"type":"movie","library_id":1,"title":"$title","sort_title":"${title.lowercase()}","available":true,"added_at":1,"seq":$seq}"""

    @Test
    fun openingALibraryOrHomeAsksForChangesOnceTheLastSyncIsAMinuteOld() {
        val requests = AtomicInteger()
        val added = AtomicBoolean(false)
        val hold = AtomicBoolean(false)
        val releasePage = CountDownLatch(1)
        changesHandler = { query ->
            requests.incrementAndGet()
            if (hold.get()) releasePage.await(15, TimeUnit.SECONDS)
            val since = queryLong(query, "since")
            200 to when {
                since == 0L -> twoLibrariesPage
                since == 2L && added.get() -> """{
                    "instance_id":"alpha","epoch":"epoch-one","since":2,"upto":3,"latest":3,"reset":false,
                    "libraries":[],"library_ids":[1,2],"items":[${movie(102, "Paper", 3)}],
                    "state":[],"prefs":[],"list":[],"deleted":[]
                }"""
                else -> """{"instance_id":"alpha","epoch":"epoch-one","since":$since,"upto":$since,"latest":$since,"reset":false,"items":[],"state":[],"prefs":[],"list":[],"deleted":[],"libraries":[],"library_ids":[1,2]}"""
            }
        }
        fun refreshedAt() = (flow.page as Page.Dashboard).refreshedAt
        fun awaitRefresh(after: Long?) = ui.waitUntil(15_000) {
            org.robolectric.shadows.ShadowLooper.idleMainLooper()
            refreshedAt() != after
        }
        fun open(tab: String) {
            ui.onNodeWithText(tab).performClick()
            ui.waitForIdle()
        }
        // A request that should not be there would have arrived by now.
        fun settle() = repeat(20) {
            Thread.sleep(25)
            org.robolectric.shadows.ShadowLooper.idleMainLooper()
        }
        try {
            seedCompletedCopies("Iris")
            requests.set(0)
            attach()
            awaitHome()
            awaitRefresh(null)
            assertEquals(1, requests.get())

            added.set(true)
            open("Films")
            open("Shows")
            open("Home")
            settle()
            assertEquals("opened within a minute of the first sync", 1, requests.get())

            var last = refreshedAt()
            ShadowSystemClock.advanceBy(Duration.ofSeconds(61))
            open("Films")
            awaitRefresh(last)
            assertEquals(2, requests.get())
            // The grid reads the copy again after the refresh has said that it is over.
            awaitText("Paper")
            ui.onNodeWithText("Paper").assertIsDisplayed()

            // Opening something else while that sync runs neither cancels it nor adds another.
            last = refreshedAt()
            ShadowSystemClock.advanceBy(Duration.ofSeconds(61))
            hold.set(true)
            open("Home")
            ui.waitUntil(15_000) {
                org.robolectric.shadows.ShadowLooper.idleMainLooper()
                requests.get() == 3
            }
            open("Shows")
            open("Films")
            releasePage.countDown()
            awaitRefresh(last)
            settle()
            assertEquals(3, requests.get())
        } finally {
            releasePage.countDown()
        }
    }

    private fun noNews(since: Long) =
        """{"instance_id":"alpha","epoch":"epoch-one","since":$since,"upto":$since,"latest":$since,"reset":false,"items":[],"state":[],"prefs":[],"list":[],"deleted":[],"libraries":[],"library_ids":[1,2]}"""

    private fun refresh() {
        val before = (flow.page as Page.Dashboard).refreshedAt
        ShadowSystemClock.advanceBy(Duration.ofMillis(1))
        ui.runOnIdle { (flow.page as Page.Dashboard).syncAttempt++ }
        idle { (flow.page as Page.Dashboard).refreshedAt != before }
        ui.waitForIdle()
    }

    @Test
    @OptIn(androidx.compose.runtime.InternalComposeTracingApi::class)
    fun aRefreshWithNoNewsNeitherReadsHomeNorDrawsItAgain() {
        val reads = AtomicInteger()
        val driver = AndroidSQLiteDriver()
        copyDriver = object : androidx.sqlite.SQLiteDriver {
            override fun open(fileName: String): androidx.sqlite.SQLiteConnection {
                val db = driver.open(fileName)
                return object : androidx.sqlite.SQLiteConnection by db {
                    override fun prepare(sql: String): androidx.sqlite.SQLiteStatement {
                        // What only Home asks: which titles are new.
                        if ("top(id, t, n)" in sql) reads.incrementAndGet()
                        return db.prepare(sql)
                    }
                }
            }
        }
        serverHandler = serverHandler.let { old -> { auth -> old(auth).let { (status, body) -> status to body.replace("\"epoch\"]", "\"epoch\",\"home_pick\"]") } } }
        val picks = CopyOnWriteArrayList(listOf(101))
        pickHandler = { 200 to """{"day":"2026-12-31","count":1,"pick":{"item":${movie(picks.single(), "Picked", 1)}}}""" }
        val film = AtomicInteger(101)
        val added = System.currentTimeMillis()
        changesHandler = { query ->
            val since = queryLong(query, "since")
            200 to when {
                since == 0L -> twoLibrariesPage.replace(""""added_at":1,""", """"added_at":$added,""").replace(""""added_at":2,""", """"added_at":$added,""")
                since < film.get() - 99L -> noNews(since).replace(""""upto":$since,"latest":$since""", """"upto":${since + 1},"latest":${since + 1}""")
                    .replace(""""items":[]""", """"items":[${movie(film.get(), "Paper", since.toInt() + 1).replace(""""added_at":1""", """"added_at":$added""")}]""")
                else -> noNews(since)
            }
        }
        seedCompletedCopies("Iris")
        reads.set(0)
        attach()
        awaitHome()
        idle { (flow.page as Page.Dashboard).refreshedAt != null }
        // At the start, and once more for the pick that the copy did not have.
        assertEquals(2, reads.get())
        ui.onNodeWithText("Recently added").assertExists()

        var drawn = 0
        androidx.compose.runtime.Composer.setTracer(object : androidx.compose.runtime.CompositionTracer {
            override fun traceEventStart(key: Int, dirty1: Int, dirty2: Int, info: String) {
                if (info.startsWith("ca.gureet.runnel.HomeTile ")) drawn++
            }
            override fun traceEventEnd() = Unit
            override fun isTraceInProgress() = true
        })
        try {
            refresh()
            assertEquals("reads of Home without news", 2, reads.get())
            assertEquals("cards drawn without news", 0, drawn)
        } finally {
            androidx.compose.runtime.Composer.setTracer(null)
        }

        // A title that is new has it read once.
        film.set(102)
        refresh()
        assertEquals(3, reads.get())
        ui.onNodeWithText("Paper").assertExists()

        // What another sync brought meanwhile, as the one after the app was left, is read too.
        film.set(103)
        val other = CompletableFuture.supplyAsync { runBlocking { flow.sync.sync(1) } }
        ui.waitUntil(15_000) { other.isDone }
        assertTrue(other.join().news)
        refresh()
        assertEquals(4, reads.get())
        ui.runOnIdle { assertTrue((flow.page as Page.Dashboard).home.rows.recent.any { it.card.id == 103L }) }
    }

    @Test
    fun aHomeThatWasEmptiedFillsAgainAlsoWithoutNews() {
        changesHandler = { query -> 200 to queryLong(query, "since").let { if (it == 0L) twoLibrariesPage else noNews(it) } }
        seedCompletedCopies("Iris")
        attach()
        awaitHome()
        idle { (flow.page as Page.Dashboard).refreshedAt != null }
        // As when a playback ends because the sign-in could not be read, and it can be after all.
        ui.runOnUiThread { (flow.page as Page.Dashboard).empty() }
        ui.onNodeWithText("Films").assertDoesNotExist()
        refresh()
        awaitText("Films")
        assertTrue(hasCounts(1, 1))
    }

    @Test
    fun whatTheServerDidNotAnswerIsAskedForAgainAfterASyncWithoutNews() {
        val answers = AtomicBoolean(false)
        val asked = CopyOnWriteArrayList<String>()
        detailHandler = { path, _ ->
            asked.add(path)
            when {
                !answers.get() -> 503 to "{}"
                path == "items/101" -> 200 to detail(101, 2, 1080)
                path == "search" -> 200 to """{"items":[{"id":101}],"total":1}"""
                else -> null
            }
        }
        changesHandler = { query -> queryLong(query, "since").let { 200 to if (it == 0L) twoLibrariesPage else noNews(it) } }
        seedCompletedCopies("Iris")
        attach()
        awaitHome()
        idle { (flow.page as Page.Dashboard).refreshedAt != null }
        openFirstFilm()
        idle { "items/101" in asked }
        refresh()
        ui.onNodeWithContentDescription("File details: 1080p, HEVC, SDR").assertDoesNotExist()
        answers.set(true)
        refresh()
        chipRow("1080p, HEVC, SDR")
        // It has its answer, and gets the film ready. The next sync asks for nothing.
        idle { "files/7101/prepare" in asked }
        asked.clear()
        refresh()
        assertEquals(emptyList<String>(), asked)

        answers.set(false)
        ui.activityRule.scenario.onActivity { it.onBackPressedDispatcher.onBackPressed() }
        ui.onNodeWithText("Search").performClick()
        ui.waitForIdle()
        press(android.view.KeyEvent.KEYCODE_A)
        idle { (flow.page as Page.Dashboard).place.search.failed }
        ui.onNodeWithText("Amber").assertDoesNotExist()
        answers.set(true)
        refresh()
        awaitText("Amber")
    }

    private fun press(code: Int, times: Int = 1) = repeat(times) {
        sendKey(android.view.KeyEvent.ACTION_DOWN, code)
        sendKey(android.view.KeyEvent.ACTION_UP, code)
        ui.waitForIdle()
    }
    private val ok = android.view.KeyEvent.KEYCODE_DPAD_CENTER
    private val down = android.view.KeyEvent.KEYCODE_DPAD_DOWN
    private val right = android.view.KeyEvent.KEYCODE_DPAD_RIGHT

    private fun openSettings() {
        awaitHome()
        openPersonPanel()
        ui.onNodeWithText("Settings").performClick()
        ui.waitUntil(15_000) { flow.page is Page.Settings }
        ui.waitForIdle()
    }

    private fun serveTwoLibraries() {
        changesHandler = { query -> 200 to if (queryLong(query, "since") == 0L) twoLibrariesPage else unchangedTwoLibrariesPage }
    }

    /** The server's own record of the languages. [put] can hold a write back, or refuse it with its status. */
    private fun servePrefs(saved: MutableList<String>, put: () -> Int) {
        var now = """"audio_lang":"eng","sub_lang":null,"sub_mode":"auto""""
        settingsHandler = { method, path, auth, body ->
            when {
                path != "auth/me/prefs" -> null
                auth != "Bearer example1" -> 401 to "{}"
                method == "GET" -> 200 to """{"defaults":{$now},"series":[]}"""
                else -> put().let { status ->
                    if (status == 204) {
                        saved.add(body)
                        now = body.trim('{', '}')
                    }
                    status to "{}"
                }
            }
        }
    }

    private val up = android.view.KeyEvent.KEYCODE_DPAD_UP

    @Test
    fun aLanguageIsSavedEvenWhenSettingsIsLeftAndReadAfterIt() {
        serveTwoLibraries()
        val saved = java.util.Collections.synchronizedList(mutableListOf<String>())
        val hold = CountDownLatch(1)
        servePrefs(saved) {
            hold.await(15, TimeUnit.SECONDS)
            204
        }
        seedCompletedCopies("Iris")
        attach()
        openSettings()
        press(down)
        awaitText("English · when a file has it")
        press(ok)
        press(down)
        press(ok)
        press(up)
        press(ok)
        awaitText("Forced only: lines in another language")
        // The server has not answered yet, and the person goes to Home and comes back.
        ui.runOnIdle { flow.page = flow.page.back!! }
        openSettings()
        press(down)
        assertTrue(saved.isEmpty())
        hold.countDown()
        awaitText("Forced only: lines in another language")
        assertEquals("""{"audio_lang":"eng","sub_mode":"forced"}""", saved.single())
        // A change of another setting keeps the one before.
        press(ok)
        press(ok)
        press(up, 6)
        press(ok)
        ui.waitUntil(15_000) {
            org.robolectric.shadows.ShadowLooper.idleMainLooper()
            saved.size == 2
        }
        assertEquals("""{"sub_mode":"forced"}""", saved.last())
    }

    @Test
    fun aLanguageThatCannotBeSavedGoesBackAndNothingElseIsLost() {
        serveTwoLibraries()
        val saved = java.util.Collections.synchronizedList(mutableListOf<String>())
        val hold = CountDownLatch(1)
        var puts = 0
        servePrefs(saved) {
            hold.await(15, TimeUnit.SECONDS)
            if (puts++ == 0) 503 else 204
        }
        seedCompletedCopies("Iris")
        attach()
        openSettings()
        press(down)
        awaitText("English · when a file has it")
        press(ok)
        press(ok)
        press(up, 6)
        press(ok)
        awaitText("The file’s default")
        press(down)
        press(ok)
        press(down)
        press(ok)
        awaitText("Always")
        // Both are still on their way when the library is asked for again.
        press(android.view.KeyEvent.KEYCODE_DPAD_LEFT)
        press(down, 5)
        press(ok)
        press(ok)
        press(down)
        press(ok)
        hold.countDown()
        awaitHome()
        ui.waitUntil(15_000) {
            org.robolectric.shadows.ShadowLooper.idleMainLooper()
            saved.size == 1
        }
        assertEquals("""{"audio_lang":"eng","sub_mode":"on"}""", saved.single())
    }

    /** Opens Settings and changes two languages. The server holds the first one back. */
    private fun changeTwoLanguages() {
        seedCompletedCopies("Iris")
        attach()
        openSettings()
        press(down)
        awaitText("English · when a file has it")
        press(ok)
        press(ok)
        press(up, 6)
        press(ok)
        press(down)
        press(ok)
        press(down)
        press(ok)
        awaitText("Always")
    }

    private fun idle(until: () -> Boolean) = ui.waitUntil(15_000) {
        org.robolectric.shadows.ShadowLooper.idleMainLooper()
        until()
    }

    @Test
    fun aChoiceThatIsStillWaitingNeverBringsBackAServerThatWasLeft() {
        serveTwoLibraries()
        val saved = java.util.Collections.synchronizedList(mutableListOf<String>())
        val hold = CountDownLatch(1)
        val sent = CountDownLatch(1)
        servePrefs(saved) {
            sent.countDown()
            hold.await(15, TimeUnit.SECONDS)
            204
        }
        logoutStatus = 204
        changeTwoLanguages()
        // The first one is with the server by now, and not only about to be sent.
        idle { sent.count == 0L }
        ui.runOnIdle { flow.page = flow.leave() }
        idle { flow.page == Page.Choose }
        assertNull(runBlocking { flow.accounts.read() })
        hold.countDown()
        idle { saved.size == 1 }
        repeat(20) {
            Thread.sleep(25)
            org.robolectric.shadows.ShadowLooper.idleMainLooper()
        }
        assertNull(runBlocking { flow.accounts.read() })
        assertEquals(1, saved.size)
        assertNull(flow.toast)
    }

    @Test
    fun aChoiceThatTheServerTookIsNotCalledLostWhenHomeChecksTheServerMeanwhile() {
        serveTwoLibraries()
        val saved = java.util.Collections.synchronizedList(mutableListOf<String>())
        val hold = CountDownLatch(1)
        val sent = CountDownLatch(1)
        servePrefs(saved) {
            sent.countDown()
            hold.await(15, TimeUnit.SECONDS)
            204
        }
        changeTwoLanguages()
        // The first one is with the server by now, and not only about to be sent.
        idle { sent.count == 0L }
        // Home asks the server again, which takes its time, and the person goes on to another page.
        val answering = CountDownLatch(1)
        val answer = serverHandler
        val checks = AtomicInteger()
        serverHandler = {
            checks.incrementAndGet()
            answering.await(15, TimeUnit.SECONDS)
            answer(it)
        }
        ui.runOnIdle { flow.page = flow.page.back!! }
        idle { checks.get() > 0 }
        ui.runOnIdle { flow.page = Page.Licences(flow.page) }
        ui.waitForIdle()
        hold.countDown()
        idle { saved.size == 1 }
        answering.countDown()
        idle { saved.size == 2 }
        assertNull(flow.toast)
        assertEquals("""{"sub_mode":"on"}""", saved.last())
    }

    @Test
    fun aTitleThatIsNewOnTheServerIsSyncedAndFound() {
        val added = AtomicBoolean()
        val syncs = AtomicInteger()
        changesHandler = { query ->
            syncs.incrementAndGet()
            val since = queryLong(query, "since")
            200 to when {
                since == 0L -> twoLibrariesPage
                since == 2L && added.get() -> """{
                    "instance_id":"alpha","epoch":"epoch-one","since":2,"upto":3,"latest":3,"reset":false,
                    "libraries":[],"library_ids":[1,2],"items":[${movie(102, "Paper Comets", 3)}],
                    "state":[],"prefs":[],"list":[],"deleted":[]
                }"""
                else -> """{"instance_id":"alpha","epoch":"epoch-one","since":$since,"upto":$since,"latest":$since,"reset":false,"items":[],"state":[],"prefs":[],"list":[],"deleted":[],"libraries":[],"library_ids":[1,2]}"""
            }
        }
        val asked = java.util.Collections.synchronizedList(mutableListOf<String>())
        settingsHandler = { _, path, auth, _ ->
            if (path != "search") null else {
                asked.add(auth.orEmpty())
                200 to """{"items":[{"id":102},{"id":101}],"total":2}"""
            }
        }
        seedCompletedCopies("Iris")
        attach()
        awaitHome()
        idle { (flow.page as Page.Dashboard).refreshedAt != null }
        added.set(true)
        val before = syncs.get()
        ui.onNodeWithText("Search").performClick()
        ui.waitForIdle()
        press(android.view.KeyEvent.KEYCODE_A)
        awaitText("Paper Comets")
        ui.onNodeWithText("Amber").assertIsDisplayed()
        assertEquals(before + 1, syncs.get())
        assertEquals(setOf("Bearer example1"), asked.toSet())
    }

    @Test
    fun aDeviceIsLetInFromThePanelAndTheLastPageComesBack() {
        serveTwoLibraries()
        val asked = java.util.Collections.synchronizedList(mutableListOf<String>())
        settingsHandler = { method, path, auth, body ->
            if (!path.startsWith("auth/pair/")) null else {
                asked.add("$method $path $auth $body".trim())
                when (path) {
                    "auth/pair/K7Q2M9" -> 200 to
                        """{"code":"K7Q2M9","device":{"name":"Bedroom TV","client":"runnel-androidtv/1.0.0"},"expires_in_ms":412000}"""
                    "auth/pair/approve" -> 204 to ""
                    else -> 404 to """{"error":{"code":"not_found","message":"no device"}}"""
                }
            }
        }
        seedCompletedCopies("Iris")
        attach()
        awaitHome()
        openPersonPanel()
        ui.onNodeWithText("Let a device sign in").performClick()
        ui.waitUntil(15_000) { flow.page is Page.Approve }
        ui.waitForIdle()
        fun type(text: String) { for (char in text) press(android.view.KeyEvent.keyCodeFromString("KEYCODE_$char")) }
        type("K7Q2M8")
        awaitText("No device is waiting with that code.")
        press(android.view.KeyEvent.KEYCODE_DEL)
        type("9")
        awaitText("Bedroom TV")
        awaitText("Runnel for Android TV 1.0.0 · will sign in as Iris")
        press(ok)
        awaitText("Bedroom TV is signed in")
        assertTrue(flow.page is Page.Dashboard)
        // The panel would hide what the TV says.
        ui.onNodeWithText("Let a device sign in").assertDoesNotExist()
        ui.onNodeWithContentDescription("Open Iris’s person panel").assertIsFocused()
        assertEquals(listOf("GET auth/pair/K7Q2M8 Bearer example1", "GET auth/pair/K7Q2M9 Bearer example1",
            """POST auth/pair/approve Bearer example1 {"code":"K7Q2M9"}"""), asked)
    }

    @Test
    fun anAdminLetsADeviceInAsWhoWasShownWhenApproveWasPressed() {
        serveTwoLibraries()
        val admin = """{"id":1,"name":"Iris","is_admin":true}"""
        meHandler = { 200 to """{"user":$admin,"device":{"scope":"full"}}""" }
        val approvals = java.util.Collections.synchronizedList(mutableListOf<String>())
        val hold = CountDownLatch(1)
        settingsHandler = { _, path, _, body ->
            when {
                path == "admin/users" -> 200 to """{"users":[$admin,${user(2)}]}"""
                path == "auth/pair/approve" -> {
                    hold.await(15, TimeUnit.SECONDS)
                    approvals.add(body)
                    (if (approvals.size == 1) 204 else 410) to "{}"
                }
                path.startsWith("auth/pair/K7Q2") -> 200 to
                    """{"code":"${path.takeLast(6)}","device":{"name":"Bedroom TV","client":"runnel-androidtv/1.0.0"},"expires_in_ms":1}"""
                else -> null
            }
        }
        seedCompletedCopies("Iris")
        attach()
        awaitHome()
        ui.waitUntil(15_000) {
            org.robolectric.shadows.ShadowLooper.idleMainLooper()
            (flow.page as Page.Dashboard).home.person.isAdmin
        }
        fun openApprove(code: String) {
            openPersonPanel()
            ui.onNodeWithText("Let a device sign in").performClick()
            ui.waitForIdle()
            for (char in code) press(android.view.KeyEvent.keyCodeFromString("KEYCODE_$char"))
            awaitText("Sign in as: Iris")
        }
        openApprove("K7Q2M9")
        press(down, 2)
        press(ok)
        press(down)
        press(ok)
        awaitText("will sign in as Sage")
        press(up, 2)
        press(ok)
        awaitText("Signing in…")
        // Only the answer is missing. The person goes back to Home.
        ui.runOnIdle { flow.page = flow.page.back!! }
        hold.countDown()
        awaitText("Bedroom TV is signed in as Sage")
        assertEquals("""{"code":"K7Q2M9","user_id":2}""", approvals.single())
        ui.runOnIdle { (flow.page as Page.Dashboard).panel = null }

        // One that fails after the page is left says so. The person chosen before is not kept.
        openApprove("K7Q2M8")
        ui.runOnIdle {
            val page = flow.page as Page.Approve
            flow.approve(page)
            flow.page = page.back!!
        }
        awaitText("Bedroom TV was not let in. Try again with its code.")
        assertEquals("""{"code":"K7Q2M8"}""", approvals.last())
    }

    @Test
    fun theLibraryIsOnlyDroppedOnceTheServerHasAnswered() {
        serveTwoLibraries()
        seedCompletedCopies("Iris")
        attach()
        openSettings()
        press(down, 6)
        press(right)
        ui.onNodeWithText("Get the library again").assertIsFocused()
        server.stop(0)
        // It asks first, on Cancel.
        press(ok)
        press(ok)
        ui.onNodeWithText("Get the library again").assertIsFocused()
        press(ok)
        press(down)
        press(ok)
        awaitText("No answer from")
        ui.runOnIdle { flow.page = flow.page.back!! }
        ui.onNodeWithText("Get the library again").assertIsFocused()
        assertTrue(runBlocking { flow.sync.state(1, "alpha")!!.completed })

        startServer(port)
        val fromZero = AtomicInteger()
        changesHandler = { query ->
            if (queryLong(query, "since") == 0L) fromZero.incrementAndGet()
            200 to if (queryLong(query, "since") == 0L) twoLibrariesPage else unchangedTwoLibrariesPage
        }
        press(ok)
        press(down)
        press(ok)
        awaitHome()
        awaitText("Films")
        assertEquals(1, fromZero.get())
    }

    @Test
    fun aSignInRevokedWhileInSettingsIsNoticedThere() {
        serveTwoLibraries()
        seedCompletedCopies("Iris")
        attach()
        awaitHome()
        ui.waitUntil(15_000) {
            org.robolectric.shadows.ShadowLooper.idleMainLooper()
            (flow.page as Page.Dashboard).refreshedAt != null
        }
        meHandler = { 401 to "{}" }
        settingsHandler = { _, path, _, _ -> if (path == "auth/me/prefs") 401 to "{}" else null }
        openSettings()
        awaitText("Enter this code")
        assertTrue(flow.page is Page.Pair)
        assertTrue(savedNames().isEmpty())
    }

    private val fortyFilmsPage get() = """{
        "instance_id":"alpha","epoch":"epoch-one","since":0,"upto":40,"latest":40,"reset":false,
        "total":{"items":40},
        "libraries":[{"id":1,"name":"Films","kind":"movies","new_on_home":true,"roots":[{"id":10,"available":true}],"seq":1}],
        "library_ids":[1],
        "items":[${(1..40).joinToString { movie(100 + it, "Film ${it.toString().padStart(2, '0')}", it) }}],
        "state":[{"item_id":114,"position_ms":0,"played":true,"play_count":1,"seq":40}],"prefs":[],"list":[],"deleted":[]
    }"""

    private fun awaitFocus(title: String) = ui.waitUntil(15_000) {
        org.robolectric.shadows.ShadowLooper.idleMainLooper()
        ui.onAllNodes(hasText(title) and isFocused()).fetchSemanticsNodes().isNotEmpty()
    }

    private fun down(vararg titles: String) = titles.forEach {
        press(Key.DirectionDown)
        awaitFocus(it)
    }

    @Test
    fun aPosterThatLeavesTheListGivesItsPlaceToTheNextOne() {
        val played = AtomicBoolean(false)
        changesHandler = { query ->
            val since = queryLong(query, "since")
            200 to when {
                since == 0L -> fortyFilmsPage
                since == 40L && played.get() -> """{
                    "instance_id":"alpha","epoch":"epoch-one","since":40,"upto":41,"latest":41,"reset":false,
                    "libraries":[],"library_ids":[1],"items":[],
                    "state":[{"item_id":132,"position_ms":0,"played":true,"play_count":1,"seq":41}],
                    "prefs":[],"list":[],"deleted":[]
                }"""
                else -> """{"instance_id":"alpha","epoch":"epoch-one","since":$since,"upto":$since,"latest":$since,"reset":false,"items":[],"state":[],"prefs":[],"list":[],"deleted":[],"libraries":[],"library_ids":[1]}"""
            }
        }
        seedCompletedCopies("Iris")
        attach()
        awaitHome()
        ui.onNodeWithText("Films").performClick()
        awaitFocus("Film 01")
        press(Key.DirectionRight)
        down("Film 08", "Film 14")
        // Another filter without the focused film starts at the top.
        ui.onNodeWithText("Unwatched").performClick()
        awaitText("39 items")
        awaitFocus("Film 01")
        down("Film 07", "Film 13", "Film 20", "Film 26", "Film 32")

        played.set(true)
        ui.runOnIdle { (flow.page as Page.Dashboard).syncAttempt++ }
        awaitText("38 items")
        ui.onNode(isFocused()).assertTextContains("Film 33").assertIsDisplayed()
    }

    @Test
    fun aGridThatCannotBeReadKeepsItsPostersAndTheNextPressMoves() {
        val fail = AtomicBoolean(false)
        val baseDriver = AndroidSQLiteDriver()
        copyDriver = object : androidx.sqlite.SQLiteDriver {
            override fun open(fileName: String): androidx.sqlite.SQLiteConnection {
                val connection = baseDriver.open(fileName)
                return object : androidx.sqlite.SQLiteConnection by connection {
                    override fun prepare(sql: String): androidx.sqlite.SQLiteStatement {
                        if ("LIMIT 24" in sql && fail.compareAndSet(true, false)) {
                            throw androidx.sqlite.SQLiteException("Error code: 10, message: disk I/O error")
                        }
                        return connection.prepare(sql)
                    }
                }
            }
        }
        changesHandler = { query ->
            val since = queryLong(query, "since")
            200 to if (since == 0L) fortyFilmsPage else
                """{"instance_id":"alpha","epoch":"epoch-one","since":$since,"upto":$since,"latest":$since,"reset":false,"items":[],"state":[],"prefs":[],"list":[],"deleted":[],"libraries":[],"library_ids":[1]}"""
        }
        seedCompletedCopies("Iris")
        attach()
        awaitHome()
        ui.waitUntil(15_000) { ui.runOnIdle { (flow.page as Page.Dashboard).refreshedAt != null } }
        ui.onNodeWithText("Films").performClick()
        awaitFocus("Film 01")
        // The read ahead on the way down is the one that fails.
        fail.set(true)
        down("Film 07", "Film 13")
        awaitText("Rebuild library copy")
        ui.onNodeWithText("This library is empty").assertDoesNotExist()
        ui.onNode(isFocused()).assertTextContains("Film 13")
        down("Film 19")
    }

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
            openPersonPanel()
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
            ui.onNodeWithContentDescription("Open Iris’s person panel").assertExists()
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
        openPersonPanel()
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
        openPersonPanel()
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
        assertTrue(hasCounts(47, 47))

        // Part B: Incremental refresh on Home hits SQLITE_FULL -> Home stays browsable with banner!
        capFull = true
        serveIncrementalBig = true
        ui.runOnIdle { (flow.page as Page.Dashboard).syncAttempt++ }
        awaitText("Storage is full")
        assertTrue(flow.page is Page.Dashboard)
        ui.onNodeWithText("Films").assertExists()
        assertTrue(hasCounts(47, 47))

        // Free space -> Try again on banner clears error and finishes incremental refresh!
        capFull = false
        ui.onNodeWithText("Try again").performClick()
        ui.waitUntil(15_000) {
            ui.onAllNodesWithText("Storage is full", substring = true).fetchSemanticsNodes().isEmpty() &&
                hasCounts(103, 103)
        }
    }

    @Test
    fun aSecondChangeWaitsForTheFirstPutAndSync() {
        val calls = CopyOnWriteArrayList<String>()
        val releaseFirst = CountDownLatch(1)
        val releaseSecond = CountDownLatch(1)
        playedHandler = { path, method, auth ->
            calls.add("$method $path")
            val release = if (path == "items/101/played") releaseFirst else releaseSecond
            if (auth == "Bearer example1" && release.await(15, TimeUnit.SECONDS)) 204 to "" else 503 to "{}"
        }
        changesHandler = { query ->
            if (calls.isNotEmpty()) calls.add("sync")
            200 to if (queryLong(query, "since") == 0L) twoLibrariesPage else unchangedTwoLibrariesPage
        }
        seedCompletedCopies("Iris")
        attach()
        awaitHome()
        val page = ui.runOnIdle { flow.page as Page.Dashboard }
        try {
            ui.runOnIdle { flow.home.refresh(page, PageChange(101, ItemChange.PLAYED, true)) }
            ui.waitUntil(15_000) { ui.runOnIdle { calls.isNotEmpty() } }
            ui.runOnIdle {
                flow.home.refresh(page, PageChange(201, ItemChange.PLAYED, true))
                flow.home.refreshOnResume(page)
            }
            assertEquals(listOf("PUT items/101/played"), calls)
            releaseFirst.countDown()
            ui.waitUntil(15_000) { ui.runOnIdle { calls.size >= 3 || !page.changing } }
            assertEquals(listOf("PUT items/101/played", "sync", "PUT items/201/played"), calls)
            assertTrue(ui.runOnIdle { page.changing })
        } finally {
            releaseFirst.countDown()
            releaseSecond.countDown()
        }
        ui.waitUntil(15_000) { ui.runOnIdle { !page.changing } }
        assertEquals(listOf("PUT items/101/played", "sync", "PUT items/201/played", "sync"), calls)
    }

    private fun detail(id: Int, seq: Int, height: Int) = """{"id":$id,"seq":$seq,"match":{"state":"matched"},
        "files":[{"id":7$id,"available":true,"container":"matroska","size":900000000,
        "video":{"idx":0,"codec":"hevc","width":${height * 16 / 9},"height":$height,"bit_depth":8,"fps":24,"hdr":null}}],
        "credits":{"cast":[{"person_id":501,"name":"Maren Ostrova","role":"Ida","episodes":null}],"crew":[]}}"""

    private fun chipRow(facts: String) = ui.waitUntil(15_000) {
        ui.onAllNodesWithContentDescription("File details: $facts").fetchSemanticsNodes().isNotEmpty()
    }

    private fun openFirstFilm() {
        ui.onNodeWithText("Films").performClick()
        awaitFocus("Amber")
        press(Key.DirectionCenter)
        awaitFocus("Play")
    }

    @Test
    fun theFactsAreKeptForWhenTheServerGoesAndAskedForAgainWhenTheFilmMoves() {
        val asked = CopyOnWriteArrayList<String>()
        val moved = AtomicBoolean(false)
        detailHandler = { path, auth ->
            asked.add("$path $auth")
            when (path) {
                "items/101" -> 200 to detail(101, if (moved.get()) 9 else 2, if (moved.get()) 2160 else 1080)
                "people/501" -> 200 to """{"id":501,"name":"Maren Ostrova","department":"Acting","titles":1}"""
                "items" -> 200 to """{"items":[{"id":101,"credit":{"kind":"cast","role":"Ida"}}],"next":null}"""
                else -> null
            }
        }
        fun page(since: Long, upto: Int, items: String) = """{"instance_id":"alpha","epoch":"epoch-one","since":$since,
            "upto":$upto,"latest":$upto,"reset":false,"items":[$items],"state":[],"prefs":[],"list":[],"deleted":[],
            "libraries":[${if (since == 0L) """{"id":1,"name":"Films","kind":"movies","new_on_home":true,
            "roots":[{"id":10,"available":true}],"seq":1}""" else ""}],"library_ids":[1]}"""
        changesHandler = { query ->
            val since = queryLong(query, "since")
            200 to when {
                since == 0L -> page(0, 2, movie(101, "Amber", 2))
                moved.get() && since < 9 -> page(since, 9, movie(101, "Amber", 9))
                else -> page(since, since.toInt(), "")
            }
        }
        seedCompletedCopies("Iris")
        attach()
        awaitHome()
        openFirstFilm()
        chipRow("1080p, HEVC, SDR")
        assertEquals(listOf("items/101 Bearer example1"), asked.distinct())
        press(Key.DirectionDown)
        awaitFocus("Maren Ostrova")
        press(Key.DirectionCenter)
        awaitFocus("Amber")
        ui.onNodeWithText("Acting · 1 title in this library").assertExists()
        ui.activityRule.scenario.onActivity { it.onBackPressedDispatcher.onBackPressed() }
        awaitFocus("Maren Ostrova")

        moved.set(true)
        ui.runOnIdle { (flow.page as Page.Dashboard).syncAttempt++ }
        press(Key.DirectionUp)
        chipRow("4K, HEVC, SDR")

        // A new start with the server away has them from the copy.
        server.stop(0)
        asked.clear()
        recreate(newProcess = true)
        awaitHome()
        awaitText("The server is away")
        openFirstFilm()
        chipRow("4K, HEVC, SDR")
        press(Key.DirectionDown)
        awaitFocus("Maren Ostrova")
        press(Key.DirectionCenter)
        awaitFocus("Ida")
        assertEquals(emptyList<String>(), asked)
    }

    @Test
    fun aRevokedSignInFoundByTheFactsLeavesThePageAndItsCopy() {
        val revoked = AtomicBoolean(false)
        detailHandler = { path, _ ->
            if (path == "items/101") {
                revoked.set(true)
                401 to "{}"
            } else null
        }
        changesHandler = { query ->
            200 to if (queryLong(query, "since") == 0L) twoLibrariesPage else unchangedTwoLibrariesPage
        }
        val usual = meHandler
        meHandler = { auth -> if (revoked.get() && auth == "Bearer example1") 401 to "{}" else usual(auth) }
        seedCompletedCopies("Iris", "Sage")
        attach()
        awaitText("Who’s watching?")
        ui.onNodeWithText("Iris").performClick()
        awaitHome()
        ui.onNodeWithText("Films").performClick()
        ui.waitUntil(15_000) { ui.onAllNodes(hasText("Amber") and hasClickAction()).fetchSemanticsNodes().isNotEmpty() }
        ui.onNode(hasText("Amber") and hasClickAction()).performClick()
        ui.waitUntil(15_000) { ui.runOnIdle { revoked.get() && flow.page !is Page.Dashboard } }
        ui.waitUntil(15_000) { savedNames() == listOf("Sage") }
        assertFalse(directory.resolve("copies/user_1.db").exists())
        ui.onNodeWithText("Cast and crew").assertDoesNotExist()
    }

    @Test
    fun aRevokedSignInThatCannotBeRemovedSaysSoInsteadOfClosingTheApp() {
        detailHandler = { path, _ ->
            if (path == "items/101") {
                failWrite = true
                401 to "{}"
            } else null
        }
        changesHandler = { query ->
            200 to if (queryLong(query, "since") == 0L) twoLibrariesPage else unchangedTwoLibrariesPage
        }
        seedCompletedCopies("Iris")
        attach()
        awaitHome()
        ui.onNodeWithText("Films").performClick()
        ui.waitUntil(15_000) { ui.onAllNodes(hasText("Amber") and hasClickAction()).fetchSemanticsNodes().isNotEmpty() }
        ui.onNode(hasText("Amber") and hasClickAction()).performClick()
        ui.waitUntil(15_000) { ui.runOnIdle { flow.page == Page.Storage } }
        awaitText("The TV couldn’t open your saved sign-ins.")
    }

    @Test
    fun leavingThePageCancelsEveryQueuedChange() {
        val calls = CopyOnWriteArrayList<String>()
        val releaseFirst = CountDownLatch(1)
        val answered = CountDownLatch(1)
        playedHandler = { path, method, _ ->
            calls.add("$method $path")
            releaseFirst.await(15, TimeUnit.SECONDS)
            answered.countDown()
            204 to ""
        }
        changesHandler = { query ->
            if (calls.isNotEmpty()) calls.add("sync")
            200 to if (queryLong(query, "since") == 0L) twoLibrariesPage else unchangedTwoLibrariesPage
        }
        seedCompletedCopies("Iris")
        attach()
        awaitHome()
        val page = ui.runOnIdle { flow.page as Page.Dashboard }
        try {
            ui.runOnIdle { flow.home.refresh(page, PageChange(101, ItemChange.PLAYED, true)) }
            ui.waitUntil(15_000) { ui.runOnIdle { calls.isNotEmpty() } }
            ui.runOnIdle {
                flow.home.refresh(page, PageChange(201, ItemChange.PLAYED, true))
                flow.page = Page.Watching(page.home.people, page.home.person.id)
            }
        } finally {
            releaseFirst.countDown()
        }
        assertTrue(answered.await(15, TimeUnit.SECONDS))
        ui.waitUntil(15_000) { ui.runOnIdle { !page.changing } }
        // A call that should not be there would have arrived by now.
        repeat(20) {
            Thread.sleep(25)
            org.robolectric.shadows.ShadowLooper.idleMainLooper()
        }
        assertEquals(listOf("PUT items/101/played"), calls)
    }

    @Test
    fun gridReadRetriesAndAnOpenFilmWaitsForTheFeedBeforeShowingPlayed() {
        val reads = AtomicInteger()
        val driver = AndroidSQLiteDriver()
        copyDriver = object : androidx.sqlite.SQLiteDriver {
            override fun open(fileName: String): androidx.sqlite.SQLiteConnection {
                val db = driver.open(fileName)
                return object : androidx.sqlite.SQLiteConnection by db {
                    override fun prepare(sql: String): androidx.sqlite.SQLiteStatement {
                        if (sql.startsWith("SELECT kind FROM libraries WHERE id=") && reads.incrementAndGet() == 1) {
                            throw CopyStorageException(CopyStorageFailure.UNAVAILABLE)
                        }
                        return db.prepare(sql)
                    }
                }
            }
        }
        val marked = AtomicBoolean(false)
        val feed = CountDownLatch(1)
        val releaseFeed = CountDownLatch(1)
        playedHandler = { path, method, auth ->
            if (path == "items/101/played" && auth == "Bearer example1" && method == "PUT") {
                marked.set(true)
                204 to ""
            } else 503 to "{}"
        }
        changesHandler = { query ->
            when (queryLong(query, "since")) {
                0L -> 200 to twoLibrariesPage
                2L -> if (!marked.get()) 200 to unchangedTwoLibrariesPage else {
                    feed.countDown()
                    releaseFeed.await(15, TimeUnit.SECONDS)
                    200 to unchangedTwoLibrariesPage.replace(""""upto":2,"latest":2""", """"upto":3,"latest":3""")
                        .replace(""""state":[]""", """"state":[{"item_id":101,"position_ms":0,"played":true,"play_count":1,"last_played_at":123,"file_id":null,"seq":3}]""")
                }
                else -> 200 to unchangedTwoLibrariesPage.replace(":2,", ":3,")
            }
        }
        seedCompletedCopies("Iris")
        attach()
        awaitHome()
        ui.onNodeWithText("Films").performClick()
        awaitText("Amber")
        assertTrue(reads.get() >= 2)
        ui.onNodeWithText("This library is empty").assertDoesNotExist()
        ui.onNodeWithText("Amber").performKeyInput { pressKey(Key.DirectionCenter) }
        awaitText("Play")
        ui.onNodeWithText("Play").assertIsFocused()
        press(Key.DirectionRight)
        press(Key.DirectionRight)
        ui.onNodeWithContentDescription("Mark as played").assertIsFocused()
        try {
            press(Key.DirectionCenter)
            ui.waitUntil(15_000) { ui.runOnIdle { feed.count == 0L || !(flow.page as Page.Dashboard).changing } }
            assertTrue("Expected authenticated PUT", marked.get())
            assertEquals("Expected /changes after PUT", 0L, feed.count)
            ui.onNodeWithContentDescription("Mark as played").assertIsFocused()
        } finally {
            releaseFeed.countDown()
        }
        ui.waitUntil(15_000) { ui.onAllNodesWithContentDescription("Mark as unplayed").fetchSemanticsNodes().isNotEmpty() }
        ui.onNodeWithContentDescription("Mark as unplayed").assertIsFocused()
        ui.waitUntil(15_000) { ui.runOnIdle { !(flow.page as Page.Dashboard).changing } }
        press(Key.DirectionCenter)
        awaitText("The server is away")
        ui.onNodeWithText("OK").performKeyInput { pressKey(Key.Back) }
        ui.onNodeWithContentDescription("Mark as unplayed").assertIsFocused()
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
            openPersonPanel()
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
                        hasCounts(2, 2)) ||
                        flow.page is Page.Pair
                )
            }
            ui.waitForIdle()
            assertTrue("Sage must remain on Dashboard after verification, got ${flow.page}", flow.page is Page.Dashboard)
            val sageHome = (flow.page as Page.Dashboard).home
            assertEquals("Sage", sageHome.person.name)
            assertFalse("Sage's refresh must complete online", sageHome.serverAway)
            assertTrue("Sage's /changes refresh must complete", sageChangesCalls.get() >= 1)
            assertTrue(hasCounts(2, 2))
            assertEquals(listOf("Sage"), savedNames())
            assertFalse(directory.resolve("copies/user_1.db").exists())
            assertTrue(directory.resolve("copies/user_2.db").exists())

            // 4. Persisted accounts and Sage's refreshed Home survive Activity recreation.
            recreate()
            ui.waitForIdle()
            assertTrue(flow.page is Page.Dashboard)
            assertEquals("Sage", (flow.page as Page.Dashboard).home.person.name)
            assertTrue(hasCounts(2, 2))
            assertEquals(listOf("Sage"), savedNames())
            assertFalse(directory.resolve("copies/user_1.db").exists())
            assertTrue(directory.resolve("copies/user_2.db").exists())
        } finally {
            releaseServer.countDown()
        }
    }

    @Test
    fun revokingAllSavedAccountsClearsEveryCopyAndReturnsToPairing() {
        val pickStarted = AtomicBoolean(false)
        val releasePick = CountDownLatch(1)
        val oldServerHandler = serverHandler
        serverHandler = { auth ->
            val (status, body) = oldServerHandler(auth)
            status to body.replace("\"epoch\"]", "\"epoch\",\"home_pick\"]")
        }
        pickHandler = {
            pickStarted.set(true)
            releasePick.await(15, TimeUnit.SECONDS)
            200 to """{"day":"2026-12-31","count":0,"pick":null}"""
        }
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
        ui.waitUntil(15_000) { hasCounts(2, 2) }
        ui.waitForIdle()
        ui.onNodeWithText("Films").assertExists()
        assertTrue(directory.resolve("copies/user_1.db").exists())
        assertTrue(directory.resolve("copies/user_2.db").exists())

        // The copy is visible while the optional pick is still in flight. A new retry
        // must not be discarded just because the original refresh has not returned.
        try {
            ui.waitUntil(15_000) { ui.runOnIdle { pickStarted.get() } }
            revokedTokens += "Bearer example1"
            revokedTokens += "Bearer example2"
            ui.runOnIdle { (flow.page as Page.Dashboard).syncAttempt++ }
            ui.waitForIdle()
        } finally {
            releasePick.countDown()
        }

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

        // From content (or the selected Home tab), Back to the tab row and move to Shows.
        if (ui.onAllNodes(hasText("Home") and isFocused()).fetchSemanticsNodes().isEmpty()) {
            ui.activityRule.scenario.onActivity { it.onBackPressedDispatcher.onBackPressed() }
            ui.waitForIdle()
        }
        press(Key.DirectionRight)
        ui.onNodeWithText("Films").assertIsFocused()
        press(Key.DirectionRight)
        ui.onNodeWithText("Shows").assertIsFocused()

        // Recreate Activity -> the focused tab remains visible.
        recreate()
        ui.onNodeWithText("Shows").assertIsFocused()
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
        ui.waitUntil(15_000) { hasCounts(2, 2) }
        ui.waitForIdle()
        assertEquals("Juniper", (flow.page as Page.Dashboard).home.server.name)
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
        assertEquals("Cedar", (flow.page as Page.Dashboard).home.server.name)
        ui.onNodeWithText("Cedar Films").assertExists()
        ui.onNodeWithText("Films").assertDoesNotExist()
        assertEquals(listOf("Iris"), savedNames())
        val savedAfterPair = runBlocking { open().accounts.read() }
        assertEquals("beta", savedAfterPair?.instanceId)
        assertEquals("beta", runBlocking { open().sync.state(1, "beta")?.instanceId })
    }

    /** A client that is not ready before [ready], as on a slow stick. */
    private fun slowClient(ready: CompletableDeferred<Unit>) {
        client.close()
        client = RunnelClient(ClientIdentity("runnel-androidtv", "0.1.0", "android-tv"), object : CoroutineDispatcher() {
            override fun dispatch(context: CoroutineContext, block: Runnable) {
                ready.invokeOnCompletion { Dispatchers.Default.dispatch(context, block) }
            }
        })
    }

    /** Whether Android was told that the start is over. No frame is drawn by itself in a test, and it is told after one. */
    private fun drawn(): Boolean {
        var told = false
        ui.activityRule.scenario.onActivity {
            it.window.decorView.viewTreeObserver.dispatchOnDraw()
            told = it.fullyDrawnReporter.isFullyDrawnReported
        }
        return told
    }

    @Test
    fun aSavedPersonsHomeComesBeforeTheClientIsReadyAndTheServerIsAskedAfter() {
        val asked = AtomicInteger()
        changesHandler = { query ->
            asked.incrementAndGet()
            val since = queryLong(query, "since")
            200 to if (since == 0L) twoLibrariesPage else
                """{"instance_id":"alpha","epoch":"epoch-one","since":$since,"upto":$since,"latest":$since,"reset":false,"items":[],"state":[],"prefs":[],"list":[],"deleted":[],"libraries":[],"library_ids":[1,2]}"""
        }
        seedCompletedCopies("Iris")
        asked.set(0)
        val ready = CompletableDeferred<Unit>()
        slowClient(ready)
        attach()
        awaitHome()
        ui.onNodeWithText("Films").assertExists()
        ui.waitUntil(15_000) { drawn() }
        assertEquals(0, asked.get())
        assertTrue(ui.onAllNodesWithText("The server is away", substring = true).fetchSemanticsNodes().isEmpty())
        ready.complete(Unit)
        ui.waitUntil(15_000) { ui.runOnIdle { (flow.page as Page.Dashboard).refreshedAt != null } }
        assertTrue(asked.get() > 0)
    }

    @Test
    fun theStartIsReportedOnceAPersonCanUseThePage() {
        val ready = CompletableDeferred<Unit>()
        runBlocking { open().accounts.connect(address) }
        slowClient(ready)
        attach()
        ui.waitForIdle()
        // Nobody is signed in. The server's own page needs an answer first, and that needs the client.
        assertTrue(flow.page is Page.Loading)
        assertFalse(drawn())
        ready.complete(Unit)
        awaitText("Waiting for approval")
        ui.waitUntil(15_000) { drawn() }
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
        ui.waitUntil(15_000) { hasCounts(2, 2) }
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
    fun interruptedIncrementalRefreshStillDrawsHomeFromCopyOffline() {
        val incrementalStarted = CountDownLatch(1)
        val releaseIncremental = CountDownLatch(1)
        val holdIncremental = AtomicBoolean(false)
        var crashFileSnapshot: ByteArray? = null

        changesHandler = { query ->
            val since = queryLong(query, "since")
            when {
                since == 0L -> 200 to twoLibrariesPage
                holdIncremental.get() -> {
                    crashFileSnapshot = directory.resolve("accounts").readBytes()
                    incrementalStarted.countDown()
                    releaseIncremental.await(15, TimeUnit.SECONDS)
                    503 to "{}"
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

            server.stop(0)
            releaseIncremental.countDown()
            val dyingSync = flow.sync
            ui.activityRule.scenario.onActivity { it.viewModelStore.clear() }
            runBlocking { dyingSync.close(1) }
            directory.resolve("accounts").writeBytes(crashedBytes)
            holdIncremental.set(false)
            ui.activityRule.scenario.recreate()
            attach()

            awaitHome()
            awaitText("The server is away")
            ui.onNodeWithText("Films").assertExists()
            ui.onNodeWithText("Shows").assertExists()
            assertEquals(listOf("Iris"), savedNames())
        } finally {
            releaseIncremental.countDown()
        }
    }

    @Test
    fun addPersonFromCachedHomeAgainstUnsetReplacementServerDropsOldStateAndBlocksBack() {
        changesHandler = { query ->
            when (queryLong(query, "since")) {
                0L -> 200 to twoLibrariesPage
                else -> 200 to unchangedTwoLibrariesPage
            }
        }
        seedCompletedCopies("Iris")
        server.stop(0)
        attach()
        awaitHome()
        awaitText("The server is away")

        serverHandler = {
            200 to """{"product":"runnel","version":"0.2.0","name":"Beta","instance_id":"beta",
            "epoch":"epoch-beta","setup_done":false,"api":{"version":1,"revision":38,"features":["token_scope","pairing","changes","epoch"]}}"""
        }
        startServer(port)

        openPersonPanel()
        awaitText("Add a person")
        ui.onNodeWithText("Add a person").performClick()
        awaitText("set up this server first")

        assertTrue("expected Problem page, got ${flow.page}", flow.page is Page.Problem)
        assertEquals(null, flow.page.back)
        assertTrue("old people must be cleared, got ${flow.people}", flow.people.isEmpty())
        assertEquals(emptyList<String>(), savedNames())

        ui.activityRule.scenario.onActivity { it.onBackPressedDispatcher.onBackPressed() }
        ui.waitForIdle()
        assertFalse("Back must not return to old Home", flow.page is Page.Dashboard)
        ui.onNodeWithText("Films").assertDoesNotExist()
    }

    /** Amber, seen for ten of its twenty minutes, in every row of Home that it can be in. What the server hears goes to [heard]. */
    private fun serveAmber(heard: MutableList<String>, detail: () -> Int = { 200 }) {
        changesHandler = { query ->
            heard += "changes"
            200 to if (queryLong(query, "since") == 0L) twoLibrariesPage.replace(""""state":[]""",
                """"state":[{"item_id":101,"position_ms":600000,"played":false,"play_count":0,"last_played_at":5,"seq":2}]""")
                .replace(""""title":"Amber",""", """"title":"Amber","runtime_ms":1200000,""") else unchangedTwoLibrariesPage
        }
        settingsHandler = { method, path, _, body ->
            when {
                path == "items/101" -> detail() to """{"id":101,"seq":2,"type":"movie","title":"Amber","files":[{"id":70,"available":true,
                    "duration_ms":1200000,"audio":[{"idx":1,"lang":"eng"}],"subtitles":[]}],
                    "state":{"position_ms":600000,"played":false,"file_id":70}}"""
                method == "POST" && path == "progress" -> {
                    val (state, at) = Regex(""""state":"(\w+)"""").find(body)!!.groupValues[1] to Regex(""""position_ms":(\d+)""").find(body)!!.groupValues[1]
                    heard += "$state $at"
                    204 to ""
                }
                else -> null
            }
        }
    }

    private fun say(event: (Int) -> EngineEvent) {
        engine.events.trySend(event(engine.load))
        ui.waitForIdle()
    }

    private fun startAmber() {
        seedCompletedCopies("Iris")
        attach()
        awaitHome()
        idle { (flow.page as? Page.Dashboard)?.refreshedAt != null }
        // Continue watching plays at once.
        ui.onNode(isFocused()).assertTextContains("Amber")
        press(ok)
        idle { engine.load == 1 }
        say { EngineEvent.Loaded(it) }
        say { EngineEvent.Arrived(it) }
    }

    /** A film in a format that the chip lacks, on a server that makes H.264. [room] is asked before each answer to a prepare. */
    private fun serveConverted(asked: MutableList<String>, room: () -> Boolean) {
        serveAmber(CopyOnWriteArrayList())
        val rest = settingsHandler!!
        settingsHandler = { method, path, auth, body ->
            if (path == "items/101") 200 to rest(method, path, auth, body)!!.second.replace(""""duration_ms":1200000,""",
                """"duration_ms":1200000,"fingerprint":"f1","video":{"codec":"av1","width":1920,"height":1080,"bit_depth":10},
                    "attachments":[{"idx":4,"filename":"Lantern.ttf","mime":"font/ttf"}],""")
            else if (path == "files/70/attachments/4") 200 to "a font".also { asked += "font" }
            else if (path == "files/70/prepare") {
                asked += Regex(""""start_ms":(\d+)""").find(body)!!.groupValues[1]
                if (room()) 200 to """{"ticket":"p_1"}""" else 503 to """{"error":{"code":"busy"},"reason":"slots",
                    "holders":[{"user":"Noor","device":"Bedroom TV","stalled_ms":0}]}"""
            }
            else if (path == "files/70") 200 to """{"id":70,"available":true}"""
            else rest(method, path, auth, body)
        }
        val info = serverHandler
        serverHandler = { info(it).let { (status, body) -> status to body.replaceFirst("{", """{"transcode":{"video":["h264"],"depth10":[]},""") } }
        settings = TvSettings(null) { format, _, _ -> format == VideoFormat("h264", 8) }
    }

    /** Back takes the controls away first, while they are there. */
    private fun leavePlayer() {
        repeat(2) { if (flow.page is Page.Player) press(android.view.KeyEvent.KEYCODE_BACK) }
        assertTrue(flow.page is Page.Dashboard)
    }

    private fun between(begin: String, end: String) = steps.toList().let { it.subList(it.lastIndexOf(begin), it.lastIndexOf(end) + 1) }

    /** The film's details as [serveAmber] has them, but from where the last report was, each time noted in [steps]. */
    private fun serveWhereItIs(heard: List<String>) {
        val rest = settingsHandler!!
        settingsHandler = { method, path, auth, body ->
            if (path == "files/70/prepare") steps += "prepare"
            rest(method, path, auth, body)?.let { (status, answer) ->
                if (path == "items/101") steps += "asked"
                val at = heard.lastOrNull { it != "changes" }?.substringAfter(' ') ?: "600000"
                status to if (path == "items/101") answer.replace("\"position_ms\":600000", "\"position_ms\":$at") else answer
            }
        }
    }

    @Test
    fun aStartAsksForTheDetailsOnceTheLastReportIsThere() {
        serveAmber(CopyOnWriteArrayList())
        serveWhereItIs(emptyList())
        seedCompletedCopies("Iris")
        attach()
        awaitHome()
        idle { (flow.page as? Page.Dashboard)?.refreshedAt != null }
        // What was got ready too long ago counts for nothing.
        idle { "prepare" in steps }
        ui.waitForIdle()
        ShadowSystemClock.advanceBy(Duration.ofSeconds(11))
        steps.clear()
        press(ok)
        idle { engine.load == 1 }
        assertEquals(listOf("REPORT", "REPORT ends", "SERVER", "SERVER ends", "DETAILS", "asked", "DETAILS ends"), between("REPORT", "DETAILS ends"))
        assertTrue(steps.lastIndexOf("VERSION ends") > steps.lastIndexOf("DETAILS ends"))
    }

    @Test
    fun aPlaybackStartsBeforeItsDetailsAreWrittenAndAlsoWhenTheDiskIsFull() {
        serveAmber(CopyOnWriteArrayList())
        val write = CountDownLatch(1)
        val writes = AtomicInteger()
        val works = copyDriver
        copyDriver = object : androidx.sqlite.SQLiteDriver {
            override fun open(fileName: String): androidx.sqlite.SQLiteConnection {
                val connection = works.open(fileName)
                return object : androidx.sqlite.SQLiteConnection by connection {
                    override fun prepare(sql: String): androidx.sqlite.SQLiteStatement {
                        if (!sql.startsWith("INSERT INTO item_details")) return connection.prepare(sql)
                        write.await(15, TimeUnit.SECONDS)
                        writes.incrementAndGet()
                        throw androidx.sqlite.SQLiteException("Error code: 13, message: database or disk is full")
                    }
                }
            }
        }
        seedCompletedCopies("Iris")
        attach()
        ui.runOnUiThread { flow.play(Link("alpha", 1, 101)) }
        idle { engine.load == 1 }
        assertEquals(0, writes.get())
        say { EngineEvent.Loaded(it) }
        say { EngineEvent.Arrived(it) }
        write.countDown()
        idle { writes.get() == 1 && "KEEP ends" in steps }
        assertEquals(PlayPhase.PLAYING, (flow.page as Page.Player).playback!!.state.value.phase)
    }

    /** The player is made, and on its way, while the server still looks for the details. */
    @Test
    fun theEngineStartsBesideTheRequestForTheDetails() {
        serveAmber(CopyOnWriteArrayList())
        val rest = settingsHandler!!
        val asked = CountDownLatch(1)
        val answer = CountDownLatch(1)
        settingsHandler = { method, path, auth, body ->
            if (path == "items/101") {
                asked.countDown()
                answer.await(15, TimeUnit.SECONDS)
            }
            rest(method, path, auth, body)
        }
        seedCompletedCopies("Iris")
        attach()
        ui.runOnUiThread { flow.play(Link("alpha", 1, 101)) }
        idle { asked.count == 0L }
        assertEquals(1, steps.count { it == "made" })
        assertEquals(0, engine.load)
        answer.countDown()
        idle { engine.load == 1 }
        assertEquals(1, steps.count { it == "made" })
    }

    @Test
    fun playTakesTheDetailsThatTheWarmUpHasJustFetched() {
        serveAmber(CopyOnWriteArrayList())
        serveWhereItIs(emptyList())
        seedCompletedCopies("Iris")
        attach()
        awaitHome()
        idle { (flow.page as? Page.Dashboard)?.refreshedAt != null && "prepare" in steps }
        ui.waitForIdle()
        steps.clear()
        press(ok)
        idle { engine.load == 1 }
        assertFalse("asked" in steps)
        assertEquals("load files/70/raw at 600000", engine.calls.last())
        // They are taken once. Another try asks.
        say { EngineEvent.Ended(it, true) }
        awaitText("Try again")
        press(ok)
        idle { engine.load == 2 }
        assertTrue("asked" in steps)
    }

    @Test
    fun leavingAndPlayingAgainAtOnceGoesOnWhereTheVisitEnded() {
        val heard = CopyOnWriteArrayList<String>()
        serveAmber(heard)
        serveWhereItIs(heard)
        val rest = settingsHandler!!
        val hold = CountDownLatch(1)
        settingsHandler = { method, path, auth, body ->
            if (path == "progress" && "stopped" in body) hold.await(15, TimeUnit.SECONDS)
            rest(method, path, auth, body)
        }
        startAmber()
        say { EngineEvent.Position(it, 660_000) }
        idle { (flow.page as Page.Player).playback!!.state.value.positionMs == 660_000L }
        leavePlayer()
        // The button rests in focus and the film is got ready again, while the server has not heard of the end yet.
        awaitText("Resume")
        steps.clear()
        ui.mainClock.advanceTimeBy(1_000)
        idle { "prepare" in steps }
        press(ok)
        ui.waitForIdle()
        assertTrue("REPORT" in steps)
        assertFalse("the last report is waited for", "REPORT ends" in steps)
        hold.countDown()
        idle { engine.load == 2 }
        assertEquals(listOf("REPORT", "REPORT ends", "SERVER", "SERVER ends", "DETAILS", "asked", "DETAILS ends"), between("REPORT", "DETAILS ends"))
        assertEquals("load files/70/raw at 660000", engine.calls.last())
    }

    @Test
    fun aReportWithoutAnAnswerIsNeverTakenForOneThatIsThere() {
        val heard = CopyOnWriteArrayList<String>()
        serveAmber(heard)
        serveWhereItIs(heard)
        val rest = settingsHandler!!
        val warmed = CountDownLatch(1)
        val answer = CountDownLatch(1)
        settingsHandler = { method, path, auth, body ->
            // The server takes note of the end after the warm-up has asked, and its answer does not arrive.
            if (path == "progress" && "stopped" in body) warmed.await(15, TimeUnit.SECONDS)
            rest(method, path, auth, body).also { if (path == "progress" && "stopped" in body) answer.await(15, TimeUnit.SECONDS) }
        }
        try {
            startAmber()
            say { EngineEvent.Position(it, 660_000) }
            idle { (flow.page as Page.Player).playback!!.state.value.positionMs == 660_000L }
            leavePlayer()
            awaitText("Resume")
            steps.clear()
            ui.mainClock.advanceTimeBy(1_000)
            idle { "prepare" in steps }
            warmed.countDown()
            idle { heard.last { it != "changes" } == "stopped 660000" }
            steps.clear()
            press(ok)
            // Play gives up on the answer after three seconds, and asks.
            idle { org.robolectric.shadows.ShadowLooper.idleMainLooper(500, TimeUnit.MILLISECONDS); engine.load == 2 }
            assertTrue("asked" in steps)
            assertEquals("load files/70/raw at 660000", engine.calls.last())
        } finally {
            answer.countDown()
        }
    }

    @Test
    fun theEngineIsLoadedAheadOfPlayAndLetGoWhenAndroidNeedsTheMemory() {
        serveAmber(CopyOnWriteArrayList())
        seedCompletedCopies("Iris")
        attach()
        awaitHome()
        idle { "made" in steps }
        assertEquals("nothing plays yet", 0, engine.load)
        // It is the one that plays.
        press(ok)
        idle { engine.load == 1 }
        say { EngineEvent.Loaded(it) }
        say { EngineEvent.Arrived(it) }
        assertEquals(1, steps.count { it == "made" })
        // While it plays it stays, whatever Android asks.
        ui.runOnUiThread { flow.player.saveMemory() }
        assertFalse("release" in engine.calls)
        leavePlayer()
        awaitText("Resume")
        ui.runOnUiThread { flow.player.saveMemory() }
        assertEquals("release", engine.calls.last())
        // The button has had the focus for long enough. Play alone loads it again.
        ui.mainClock.advanceTimeBy(2_000)
        press(android.view.KeyEvent.KEYCODE_DPAD_RIGHT)
        press(android.view.KeyEvent.KEYCODE_DPAD_LEFT)
        ui.mainClock.advanceTimeBy(2_000)
        ui.waitForIdle()
        assertEquals(1, steps.count { it == "made" })
        press(ok)
        idle { engine.load == 2 }
        assertEquals(2, steps.count { it == "made" })
    }

    @Test
    fun leavingTheAppIsNoReasonToLetTheEngineGo() {
        // In Android's order: the app is in front and memory is moderate, low, critical; it was left; it is behind, and next to go.
        assertEquals(listOf(10, 15, 40, 60, 80), listOf(5, 10, 15, 20, 40, 60, 80).filter(::asksForMemory))
    }

    @Test
    fun aFilmThatRestsInFocusIsConvertedAheadOfPlay() {
        val asked = CopyOnWriteArrayList<String>()
        serveConverted(asked) { true }
        seedCompletedCopies("Iris")
        attach()
        awaitHome()
        idle { asked.size == 2 }
        assertEquals(listOf("font", "600000"), asked)
        press(ok)
        idle { engine.load == 1 }
        assertEquals("load files/70/transcode.mkv?v=h264&start_ms=600000&seek=key&fonts=false at 600000",
            engine.calls.last().replace(Regex("&session=[^&]*&ticket=p_1"), ""))
        assertTrue("ticket=p_1" in engine.calls.last())
    }

    @Test
    fun withNoRoomToConvertItTheFilmCanBePlayedAsItIs() {
        val asked = CopyOnWriteArrayList<String>()
        serveConverted(asked) { false }
        startAmber()
        engine.events.trySend(EngineEvent.Ended(engine.load, true))
        idle { engine.load == 2 }
        say { EngineEvent.Ended(it, true) }
        awaitText("Noor is watching on Bedroom TV.")
        press(android.view.KeyEvent.KEYCODE_DPAD_DOWN)
        press(ok)
        idle { engine.load == 3 }
        assertEquals("load files/70/raw at 600000", engine.calls.last())
    }

    @Test
    fun whatWasWatchedIsWithTheServerBeforeHomeAsksForChanges() {
        val heard = CopyOnWriteArrayList<String>()
        serveAmber(heard)
        startAmber()
        assertEquals("load files/70/raw at 600000", engine.calls.single { it.startsWith("load") })
        // A new activity finds the same playback, not a second one.
        recreate()
        ui.waitForIdle()
        assertEquals(1, engine.load)
        assertFalse("pause" in engine.calls)
        say { EngineEvent.Position(it, 660_000) }
        idle { (flow.page as Page.Player).playback!!.state.value.positionMs == 660_000L }
        // Home on the remote leaves the app. The picture waits there.
        idle { told.isNotEmpty() }
        told.clear()
        ui.activityRule.scenario.moveToState(Lifecycle.State.CREATED)
        assertEquals("pause", engine.calls.last())
        // The TV's own home screen is in front now, and hears where the person got to.
        idle { heard.lastOrNull() == "changes" && heard.contains("paused 660000") && told.isNotEmpty() }
        ui.activityRule.scenario.moveToState(Lifecycle.State.RESUMED)
        ui.waitForIdle()
        press(android.view.KeyEvent.KEYCODE_MEDIA_PLAY)
        assertEquals("play", engine.calls.last())
        idle { heard.lastOrNull() == "playing 660000" }
        press(android.view.KeyEvent.KEYCODE_BACK)
        press(android.view.KeyEvent.KEYCODE_BACK)
        idle { heard.lastOrNull() == "changes" }
        assertEquals(listOf("playing 600000", "paused 660000", "changes", "playing 660000", "stopped 660000", "changes"), heard.dropWhile { it == "changes" })
        assertEquals("stop", engine.calls.last())
        // The player leaves the film's own page behind, on its main button.
        awaitText("Resume")
        ui.onNodeWithText("Resume", substring = true).assertIsFocused()
        press(android.view.KeyEvent.KEYCODE_BACK)
        ui.onNode(isFocused()).assertTextContains("Amber")
    }

    @Test
    fun theTvsHomeScreenShowsWhatThePersonInTheAppCanGoOnWith() {
        serveAmber(CopyOnWriteArrayList())
        seedCompletedCopies("Iris", "Sage")
        attach()
        awaitText("Who’s watching?")
        assertEquals("nobody has said who they are", emptyList<String>(), told)
        ui.onNodeWithText("Sage").performClick()
        awaitHome()
        idle { told.lastOrNull() == "Sage Amber 600000" }
        // A film that is finished leaves it with the next sync.
        val before = changesHandler
        changesHandler = { query -> if (queryLong(query, "since") == 2L) 200 to unchangedTwoLibrariesPage.replace(""""upto":2,"latest":2""", """"upto":3,"latest":3""")
            .replace(""""state":[]""", """"state":[{"item_id":101,"position_ms":0,"played":true,"play_count":1,"last_played_at":9,"seq":3}]""") else before(query) }
        val hold = CountDownLatch(1)
        val finished = changesHandler
        changesHandler = { query -> hold.await(15, TimeUnit.SECONDS).let { finished(query) } }
        ui.runOnUiThread { flow.home.refresh(flow.page as Page.Dashboard) }
        // The person leaves before the answer, and the screen with them. The row hears of it all the same.
        ui.activityRule.scenario.moveToState(Lifecycle.State.DESTROYED)
        hold.countDown()
        idle { told.lastOrNull() == "Sage" }
    }

    @Test
    fun anEntryOfTheTvsHomeScreenPlaysForThePersonWhoseItIs() {
        serveAmber(CopyOnWriteArrayList())
        seedCompletedCopies("Iris", "Sage")
        attach()
        // The app was closed. Nobody is asked who is watching.
        ui.runOnUiThread { flow.play(Link("alpha", 2, 101)) }
        idle { engine.load == 1 }
        assertEquals("load files/70/raw at 600000", engine.calls.last())
        assertEquals("Sage", (flow.page as Page.Player).dashboard.home.person.name)
        say { EngineEvent.Loaded(it) }
        say { EngineEvent.Arrived(it) }
        // Another is chosen while this one waits behind the TV's home screen.
        ui.runOnUiThread { flow.play(Link("alpha", 1, 101)) }
        idle { engine.load == 2 }
        assertEquals("Iris", (flow.page as Page.Player).dashboard.home.person.name)
        // What this one played is not told over what the next person is shown.
        idle { told.lastOrNull() == "Iris Amber 600000" }
        told.clear()
        val sage = (flow.page as Page.Player).dashboard.home.let { it.copy(person = it.people.first { person -> person.name == "Sage" }) }
        val left = ui.runOnUiThread<Job> { flow.home.left(sage) }
        idle { left.isCompleted }
        assertEquals(emptyList<String>(), told)
        // Somebody who is not signed in here, and another server, change nothing.
        val playing = flow.page
        ui.runOnUiThread { flow.play(Link("alpha", 3, 101)) }
        ui.runOnUiThread { flow.play(Link("beta", 1, 101)) }
        ui.waitForIdle()
        assertSame(playing, flow.page)
        press(android.view.KeyEvent.KEYCODE_BACK)
        press(android.view.KeyEvent.KEYCODE_BACK)
        awaitHome()
        idle { told.lastOrNull() == "Iris Amber 600000" }
    }

    @Test
    fun theLastOfTwoEntriesIsTheOneThatPlays() {
        serveAmber(CopyOnWriteArrayList())
        startAmber()
        // Leaving the app asks for changes, and the server takes its time.
        val before = changesHandler
        val hold = CountDownLatch(1)
        val asked = CountDownLatch(1)
        changesHandler = { query ->
            asked.countDown()
            hold.await(15, TimeUnit.SECONDS)
            before(query)
        }
        ui.activityRule.scenario.moveToState(Lifecycle.State.CREATED)
        idle { asked.count == 0L }
        ui.activityRule.scenario.moveToState(Lifecycle.State.RESUMED)
        ui.runOnUiThread { flow.play(Link("alpha", 1, 102)) }
        idle { flow.page is Page.Loading }
        assertEquals("the old one does not wait with it", "stop", engine.calls.last())
        ui.runOnUiThread { flow.play(Link("alpha", 1, 101)) }
        ui.waitForIdle()
        hold.countDown()
        idle { engine.load == 2 }
        assertEquals(101L, (flow.page as Page.Player).item)
    }

    @Test
    fun anEntryForSomeoneWhoSignedOutOnlyOpensTheApp() {
        serveAmber(CopyOnWriteArrayList())
        seedCompletedCopies("Iris")
        attach()
        ui.runOnUiThread { flow.play(Link("alpha", 2, 101)) }
        awaitHome()
        ui.waitForIdle()
        assertEquals(0, engine.load)
        assertEquals("alpha [1]", theirs)
    }

    @Test
    fun anEntryDoesNotStopASignOutThatIsUnderWay() {
        serveAmber(CopyOnWriteArrayList())
        seedCompletedCopies("Iris", "Sage")
        attach()
        awaitText("Who’s watching?")
        idle { flow.connected }
        val asked = CountDownLatch(1)
        val answer = CountDownLatch(1)
        logoutHandler = {
            asked.countDown()
            answer.await(15, TimeUnit.SECONDS)
        }
        ui.runOnUiThread { flow.page = flow.logout(flow.people.first { it.name == "Sage" }) }
        idle { asked.count == 0L }
        ui.runOnUiThread { flow.play(Link("alpha", 1, 101)) }
        idle { engine.load == 1 }
        answer.countDown()
        idle { savedNames() == listOf("Iris") }
        assertEquals("Iris", (flow.page as Page.Player).dashboard.home.person.name)
    }

    @Test
    fun anEntryWhoseCopyCannotBeReadOffersToRebuildIt() {
        serveAmber(CopyOnWriteArrayList())
        seedCompletedCopies("Iris", "Sage")
        val works = copyDriver
        copyDriver = object : androidx.sqlite.SQLiteDriver {
            override fun open(fileName: String) =
                if ("2" in java.io.File(fileName).name) throw android.database.sqlite.SQLiteException("Error code: 26, message: file is not a database")
                else works.open(fileName)
        }
        attach()
        ui.runOnUiThread { flow.play(Link("alpha", 2, 101)) }
        idle { flow.page is Page.CopyProblem }
        assertEquals("Sage", (flow.page as Page.CopyProblem).user.name)
    }

    @Test
    fun aCopyThatWasEmptiedWhileAwayIsFetchedWhereThePersonSeesIt() {
        val heard = CopyOnWriteArrayList<String>()
        serveAmber(heard)
        startAmber()
        val before = changesHandler
        // The server was put back from an older copy.
        changesHandler = { query -> if (queryLong(query, "since") == 2L) 200 to unchangedTwoLibrariesPage.replace(""""reset":false""", """"reset":true""") else before(query) }
        told.clear()
        val left = ui.runOnUiThread<Job> { flow.home.left((flow.page as Page.Player).dashboard.home) }
        idle { left.isCompleted }
        assertEquals("an empty copy says nothing of what was watched", emptyList<String>(), told)
        val pages = mutableListOf<Page>()
        press(android.view.KeyEvent.KEYCODE_BACK)
        press(android.view.KeyEvent.KEYCODE_BACK)
        idle { flow.page.also { if (pages.lastOrNull() !== it) pages += it } is Page.Dashboard && pages.size > 1 && told.lastOrNull() == "Iris Amber 600000" }
        assertTrue(pages.any { it is Page.FirstSync })
    }

    @Test
    fun soundThatIsGivenBackOnlyStartsWhatItStopped() {
        serveAmber(CopyOnWriteArrayList())
        startAmber()
        val asked = org.robolectric.Shadows.shadowOf(ui.activity.getSystemService(android.media.AudioManager::class.java))
            .lastAudioFocusRequest.audioFocusRequest
        val listener = asked.javaClass.getMethod("getOnAudioFocusChangeListener").invoke(asked) as android.media.AudioManager.OnAudioFocusChangeListener
        fun change(to: Int) {
            ui.runOnUiThread { listener.onAudioFocusChange(to) }
            ui.waitForIdle()
        }
        val lost = android.media.AudioManager.AUDIOFOCUS_LOSS_TRANSIENT
        val back = android.media.AudioManager.AUDIOFOCUS_GAIN
        change(lost)
        assertEquals("pause", engine.calls.last())
        change(back)
        assertEquals("play", engine.calls.last())
        // What the person paused stays paused.
        press(android.view.KeyEvent.KEYCODE_MEDIA_PAUSE)
        change(lost)
        change(back)
        assertEquals("pause", engine.calls.last())
        // So does what is behind another app, whenever the sound was taken.
        press(android.view.KeyEvent.KEYCODE_MEDIA_PLAY)
        change(lost)
        ui.activityRule.scenario.moveToState(Lifecycle.State.CREATED)
        change(back)
        change(lost)
        change(back)
        assertEquals("pause", engine.calls.last())
    }

    @Test
    fun aFilmThatEndsClosesThePlayer() {
        val heard = CopyOnWriteArrayList<String>()
        serveAmber(heard)
        startAmber()
        say { EngineEvent.Position(it, 1_199_500) }
        say { EngineEvent.Ended(it, false) }
        idle { flow.page is Page.Dashboard }
        idle { "stopped 1200000" in heard }
    }

    @Test
    fun aSignInRevokedAtPlayIsNoticedThere() {
        var status = 200
        serveAmber(CopyOnWriteArrayList()) { status }
        seedCompletedCopies("Iris")
        attach()
        awaitHome()
        idle { (flow.page as? Page.Dashboard)?.refreshedAt != null }
        status = 401
        meHandler = { 401 to "{}" }
        press(ok)
        idle { ui.onAllNodesWithText("Enter this code", substring = true).fetchSemanticsNodes().isNotEmpty() }
        assertEquals(0, engine.load)
        assertTrue(savedNames().isEmpty())
    }

    @Test
    fun aServerThatGoesAwaySaysSoAndPlaysOnTryAgain() {
        serveAmber(CopyOnWriteArrayList())
        seedCompletedCopies("Iris")
        attach()
        awaitHome()
        idle { (flow.page as? Page.Dashboard)?.refreshedAt != null }
        server.stop(0)
        press(ok)
        idle { ui.onAllNodesWithText("The server does not answer.").fetchSemanticsNodes().isNotEmpty() }
        startServer(port)
        press(ok)
        idle { engine.load == 1 }
        assertEquals("load files/70/raw at 600000", engine.calls.last())
    }
}
