// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel

import android.os.SystemClock
import androidx.compose.runtime.*
import androidx.lifecycle.ViewModel
import androidx.lifecycle.viewModelScope
import ca.gureet.runnel.core.*
import java.time.LocalDate
import java.time.ZoneId
import java.util.concurrent.atomic.AtomicBoolean
import java.util.concurrent.atomic.AtomicLong
import kotlinx.coroutines.*
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock

// How old the last sync may be before opening a library, a page or Home asks the server again.
private const val REFRESH_AFTER_MS = 60_000L

// The API does not give the server's time zone. Until it does, use the TV's calendar.
private fun recentSince(): Long = LocalDate.now().minusDays(30).atStartOfDay(ZoneId.systemDefault()).toInstant().toEpochMilli()

internal fun Server.destination() = Destination(info.name, address, info.version, info.instanceId)

internal sealed class Page(val back: Page? = null) {
    data object Choose : Page()
    data object Type : Page(Choose)
    data object Storage : Page()
    class CopyProblem(val user: User, val failure: CopyStorageFailure, val retry: Page, back: Page?) : Page(back)
    class Update(val minimum: String?) : Page()
    class Loading(val address: String, back: Page?, val copyUser: User? = null, val run: suspend () -> Page) : Page(back)
    class Problem(val message: Int, val detail: String, val retry: Page, back: Page?) : Page(back)
    class Pair(val server: Destination, val addingFrom: Page? = null) : Page(addingFrom ?: Choose) {
        var ticket: Pairing? = null
        var deadline = 0L
        var display by mutableStateOf<CodeDisplay?>(null)
    }
    class Approved(val server: Destination, val adding: Boolean, val person: Person) : Page()
    class Password(val pair: Pair, back: Page = pair) : Page(back) {
        var busy by mutableStateOf(false)
        var error by mutableStateOf<Int?>(null)
        var attempt by mutableIntStateOf(0)
    }
    class Manage(val people: List<User>, back: Problem) : Page(back)
    class Removed(val name: String, val next: Page) : Page(next)
    class Watching(val people: List<User>, val last: Long?, val from: Page? = null) : Page(from) {
        var focused = last
    }
    class FirstSync(val person: Person, val server: Destination, initial: SyncProgress? = null) : Page() {
        var progress by mutableStateOf(initial)
    }
    class Dashboard(initialHome: Home) : Page() {
        var home by mutableStateOf(initialHome)
        var panel by mutableStateOf<PanelItem?>(null)
        var copyRevision by mutableIntStateOf(0)
        var pendingChanges by mutableIntStateOf(0)
        val changing get() = pendingChanges > 0
        var changeError by mutableStateOf<Int?>(null)
        var syncAttempt by mutableIntStateOf(0)
        /** Kept here so that opening Settings, or a new activity, does not lose the person's place. */
        val place = HomePlace()
        var refreshedAt: Long? = null
    }
    class Settings(val dashboard: Dashboard) : Page(dashboard) {
        var entry by mutableStateOf(SettingsEntry.Person)
        /** The list that an entry's page has opened in its own place. */
        var open by mutableStateOf<SettingsList?>(null)
        /** Whether the focus is in the entry's page, and on which of its items. */
        var inside by mutableStateOf(false)
        var row by mutableIntStateOf(0)
        var prefs by mutableStateOf<TrackPrefs?>(null)
        var savedPrefs: TrackPrefs? = null
        var saves = 0
        var away by mutableStateOf(false)
        var loading by mutableStateOf(false)
    }
    class Licences(back: Page, val heading: String? = null) : Page(back)
    /** Letting another device in with the code that it shows. */
    class Approve(back: Page, val dashboard: Dashboard) : Page(back) {
        var code by mutableStateOf("")
        var error by mutableStateOf<Int?>(null)
        /** Counts the answers that leave the code to be changed, so that each moves the focus. */
        var refused by mutableIntStateOf(0)
        var retry by mutableStateOf(false)
        var device by mutableStateOf<WaitingDevice?>(null)
        var busy by mutableStateOf(false)
        var people by mutableStateOf<List<User>>(emptyList())
        var person by mutableStateOf(dashboard.home.person)
        val keyboard = KeyboardPlace()
    }
}

/** Shown for a moment at the bottom of whatever page is open. */
internal class Toast(val text: Int, vararg val names: String)

/** Only a Loading page runs its operation. Leaving the page cancels the operation. */
internal class SignInFlow(val settings: TvSettings = TvSettings(), private val open: suspend (Boolean) -> TvSession) :
    ViewModel() {
    lateinit var accounts: SignIns
        private set
    lateinit var sync: LibrarySync
        private set
    val hasSession get() = ::accounts.isInitialized && ::sync.isInitialized
    lateinit var server: Destination
        private set
    private var loading: Job? = null
    private var firstSyncJob: Job? = null
    private var firstSyncTarget: Page.FirstSync? = null
    // Holds every refresh and change of the open page. Each change waits for the one before it,
    // so cancelling only the newest would leave the others running after the page is left.
    private var refreshes = pageScope()
    private var refreshJob: Job? = null
    private var refreshTarget: Page.Dashboard? = null
    private var refreshAttemptSeen: Int = -1
    private var pickerVerifyJob: Job? = null
    private var pickerVerifyTarget: Page.Watching? = null
    var prompt by mutableStateOf<Confirmation?>(null)
    var toast by mutableStateOf<Toast?>(null)
    private var current by mutableStateOf<Page>(start())
    var page: Page
        get() = current
        set(value) {
            if (value === current) return
            loading?.cancel()
            loading = null
            firstSyncJob?.cancel()
            firstSyncJob = null
            firstSyncTarget = null
            refreshes.cancel()
            refreshes = pageScope()
            refreshJob = null
            refreshTarget = null
            refreshAttemptSeen = -1
            pickerVerifyJob?.cancel()
            pickerVerifyJob = null
            pickerVerifyTarget = null
            prompt = null
            current = value
        }

    // A replacement Activity attaches to the same operation, including an accepted approval.
    fun load(origin: Page.Loading) {
        if (page !== origin || loading != null) return
        loading = viewModelScope.launch(start = CoroutineStart.LAZY) {
            perform(origin, origin, origin.address, copyUser = origin.copyUser, operation = origin.run)
        }
        loading?.start()
    }

    var address = ""
    var people = emptyList<User>()
        private set
    val hasAccounts get() = people.isNotEmpty()
    private var connected = false
    private val checking = Mutex()

    /**
     * Checks the server again. Settings can still be saving something while Home or another page
     * checks it too. One waits for the other, so that neither takes the connection from under it.
     */
    private suspend fun check(address: String, id: String? = null): Server = checking.withLock { checkLocked(address, id) }

    private suspend fun checkLocked(address: String, id: String? = null): Server {
        connected = false
        val checked = accounts.connect(address, id)
        server = checked.destination()
        connected = true
        return checked
    }

    private suspend fun disconnect() = checking.withLock {
        accounts.disconnect()
        connected = false
    }

    private fun SavedServer.cachedDestination() = Destination(
        serverName?.ifEmpty { address } ?: address,
        address,
        serverVersion.orEmpty(),
        instanceId,
    )

    fun start(erase: Boolean = false): Page.Loading = Page.Loading("", null) {
        connected = false
        val session = try {
            open(erase)
        } catch (e: CancellationException) {
            throw e
        } catch (_: Exception) {
            return@Loading Page.Storage
        }
        accounts = session.accounts
        sync = session.sync
        val saved = accounts.read()
        people = saved?.people.orEmpty().map { it.user }
        if (saved == null) return@Loading Page.Choose

        // Promptly restore a usable completed copy without waiting on /server.
        val cached = saved.cachedDestination()
        if (people.size == 1) {
            val user = people.single()
            val state = try {
                sync.state(user.id, saved.instanceId)
            } catch (e: CopyStorageException) {
                server = cached
                return@Loading Page.CopyProblem(user, e.kind, start(), null)
            }
            if (state != null && state.completed) {
                val (libraries, rows) = try {
                    localHome(user.id, saved.instanceId)
                } catch (e: CopyStorageException) {
                    server = cached
                    return@Loading Page.CopyProblem(user, e.kind, start(), null)
                }
                server = cached
                return@Loading Page.Dashboard(Home(user, people, accounts.deviceName, server, libraries, serverAway = false, rows = rows))
            }
        } else if (people.size > 1) {
            val anyReady = people.any { person ->
                try {
                    sync.state(person.id, saved.instanceId)?.completed == true
                } catch (_: CopyStorageException) {
                    false
                }
            }
            if (anyReady) {
                server = cached
                return@Loading Page.Watching(people, accounts.lastUserId() ?: people.first().id)
            }
        }
        connect(saved.address, back = null, offlineCapable = true)
    }

    fun connect(
        input: String,
        id: String? = null,
        back: Page? = Page.Choose,
        offlineCapable: Boolean = false,
    ): Page.Loading = Page.Loading(input, back) {
        val checked = try {
            check(input, id)
        } catch (e: ApiError) {
            if (!offlineCapable || !e.isTemporaryOutage()) throw e
            return@Loading cachedPageAfterOutage() ?: throw e
        }
        if (!checked.info.setupDone) {
            Page.Problem(R.string.setup_needed, server.address, connect(input, id, back, offlineCapable), back)
        } else {
            resume()
        }
    }

    private suspend fun cachedPageAfterOutage(): Page? {
        val saved = accounts.read() ?: return null
        val savedPeople = saved.people.map { it.user }
        if (savedPeople.isEmpty()) return null
        val cached = saved.cachedDestination()
        if (savedPeople.size == 1) {
            val user = savedPeople.single()
            val state = try {
                sync.state(user.id, saved.instanceId)
            } catch (e: CopyStorageException) {
                server = cached
                people = savedPeople
                return Page.CopyProblem(user, e.kind, start(), null)
            }
            if (state == null || !state.completed) return null
            val (libraries, rows) = try {
                localHome(user.id, saved.instanceId)
            } catch (e: CopyStorageException) {
                server = cached
                people = savedPeople
                return Page.CopyProblem(user, e.kind, start(), null)
            }
            server = cached
            people = savedPeople
            return Page.Dashboard(Home(user, people, accounts.deviceName, server, libraries, serverAway = true, rows = rows))
        }
        val anyReady = savedPeople.any { person ->
            try {
                sync.state(person.id, saved.instanceId)?.completed == true
            } catch (_: CopyStorageException) {
                false
            }
        }
        if (!anyReady) return null
        server = cached
        people = savedPeople
        return Page.Watching(people, accounts.lastUserId() ?: people.first().id)
    }

    private suspend fun resume(): Page {
        people = accounts.read()?.people.orEmpty().map { it.user }
        return when (people.size) {
            0 -> Page.Pair(server)
            1 -> select(people.single())
            else -> Page.Watching(people, accounts.lastUserId() ?: people.first().id)
        }
    }

    private fun checkVerifiedServer(
        checked: Server,
        expectedInstanceId: String,
        targetAddress: String,
        setupRetry: Page,
        setupBack: Page?,
    ): Page? {
        if (checked.info.instanceId != expectedInstanceId) {
            people = emptyList()
            return if (!checked.info.setupDone) {
                Page.Problem(R.string.setup_needed, server.address, connect(targetAddress, back = null), null)
            } else {
                Page.Pair(server, addingFrom = null)
            }
        }
        if (!checked.info.setupDone) {
            return Page.Problem(R.string.setup_needed, server.address, setupRetry, setupBack)
        }
        return null
    }

    /**
     * Verifies the server connection before entering pairing or password sign-in from an
     * offline state so credentials are never sent to an unverified address.
     */
    fun addPerson(from: Page): Page {
        if (connected) return Page.Pair(server, from)
        val expectedInstance = server.id
        val targetAddress = server.address
        return Page.Loading(targetAddress, from) {
            val checked = check(targetAddress)
            checkVerifiedServer(checked, expectedInstance, targetAddress, addPerson(from), from)
                ?.let { return@Loading it }
            people = accounts.read()?.people.orEmpty().map { it.user }
            Page.Pair(server, addingFrom = from)
        }
    }

    fun select(user: User, back: Page? = null): Page.Loading = Page.Loading(server.address, back, copyUser = user) {
        // Restore a completed copy immediately without waiting on /server or /auth/me.
        val state = sync.state(user.id, server.id)
        if (state != null && state.completed) {
            people = accounts.read()?.people.orEmpty().map { it.user }
            val (libraries, rows) = localHome(user.id, server.id)
            return@Loading Page.Dashboard(Home(user, people, accounts.deviceName, server, libraries, serverAway = false, rows = rows))
        }
        ensureConnected(server, select(user, back), back)?.let { return@Loading it }
        openHomeOrSync(accounts.select(user.id))
    }

    fun home(person: Person) = Page.Loading(server.address, null, copyUser = person.user) {
        openHomeOrSync(person)
    }

    private suspend fun openHomeOrSync(person: Person): Page {
        people = accounts.read()?.people.orEmpty().map { it.user }
        val state = sync.state(person.user.id, server.id)
        return if (state != null && state.completed) {
            val (libraries, rows) = localHome(person.user.id, server.id)
            Page.Dashboard(Home(person.user, people, accounts.deviceName, server, libraries, serverAway = false, rows = rows))
        } else {
            val initial = state?.takeIf { it.itemCount > 0 }?.let {
                SyncProgress(it.itemCount, it.totalItems, reset = false)
            }
            Page.FirstSync(person, server, initial)
        }
    }

    fun ensureFirstSync(page: Page.FirstSync) {
        if (this.page !== page || !hasSession) return
        if (firstSyncTarget === page && firstSyncJob?.isActive == true) return
        firstSyncTarget = page
        firstSyncJob = viewModelScope.launch {
            syncFirst(page)
        }
    }

    suspend fun syncFirst(page: Page.FirstSync) {
        if (!hasSession) return
        perform(
            origin = page,
            retry = Page.FirstSync(page.person, page.server, page.progress),
            target = page.server.address,
            copyUser = page.person.user,
            previousInstanceId = page.server.id,
        ) {
            ensureConnected(page.server, Page.FirstSync(page.person, page.server, page.progress), null)
                ?.let { return@perform it }
            val progressSeq = AtomicLong(0L)
            sync.sync(page.person.user.id) { progress ->
                val seq = progressSeq.incrementAndGet()
                viewModelScope.launch(Dispatchers.Main.immediate) {
                    if (this@SignInFlow.page === page && progressSeq.get() == seq) {
                        page.progress = progress
                    }
                }
            }
            val (libraries, rows) = localHome(page.person.user.id, page.server.id)
            people = accounts.read()?.people.orEmpty().map { it.user }
            Page.Dashboard(
                Home(page.person.user, people, accounts.deviceName, page.server, libraries, serverAway = false, rows = rows)
            )
        }
    }

    fun ensurePickerVerify(page: Page.Watching) {
        if (this.page !== page || !hasSession || connected) return
        if (pickerVerifyTarget === page && pickerVerifyJob?.isActive == true) return
        pickerVerifyTarget = page
        val expectedInstance = server.id
        val targetAddress = server.address
        pickerVerifyJob = viewModelScope.launch {
            try {
                val checked = check(targetAddress)
                if (this@SignInFlow.page !== page) return@launch
                val redirected = checkVerifiedServer(
                    checked,
                    expectedInstance,
                    targetAddress,
                    connect(targetAddress, back = null, offlineCapable = true),
                    null,
                )
                if (redirected != null) {
                    this@SignInFlow.page = redirected
                } else {
                    people = accounts.read()?.people.orEmpty().map { it.user }
                }
            } catch (e: CancellationException) {
                throw e
            } catch (e: ApiError.AppTooOld) {
                if (this@SignInFlow.page === page) this@SignInFlow.page = Page.Update(e.minimum)
            } catch (e: ApiError.ServerTooOld) {
                if (this@SignInFlow.page === page) {
                    this@SignInFlow.page = Page.Problem(R.string.update_server, e.name, connect(targetAddress, back = null), null)
                }
            } catch (_: ApiError.MissingCall) {
                if (this@SignInFlow.page === page) {
                    this@SignInFlow.page = Page.Problem(R.string.update_server, targetAddress, connect(targetAddress, back = null), null)
                }
            } catch (_: ApiError.NotRunnel) {
                if (this@SignInFlow.page === page) {
                    this@SignInFlow.page = Page.Problem(R.string.wrong_server, "", connect(targetAddress, back = null), null)
                }
            } catch (_: SignInStorageUnavailable) {
                if (this@SignInFlow.page === page) this@SignInFlow.page = Page.Storage
            } catch (_: ApiError) {
                // Keep the cached picker browsable on temporary network/server outages.
            }
        }
    }

    internal suspend fun ensureConnected(expected: Destination, retry: Page, back: Page?, again: Boolean = false,
        person: Long? = null): Page? {
        val checked = checking.withLock {
            // Work that outlived its page must not bring back a server or a sign-in that was left since.
            if (person != null) accounts.read().let { saved ->
                if (saved?.instanceId != expected.id || saved.people.none { it.user.id == person }) throw ApiError.SignedOut()
            }
            if (!again && connected && accounts.connectedServer()?.info?.instanceId == expected.id) return null
            checkLocked(expected.address)
        }
        return checkVerifiedServer(checked, expected.id, expected.address, retry, back)
    }

    fun ensureDashboardRefresh(page: Page.Dashboard, attempt: Int) {
        if (this.page !== page || !hasSession || page.changing) return
        if (refreshTarget === page && refreshAttemptSeen == attempt) return
        refreshAttemptSeen = attempt
        refresh(page)
    }

    /** Work that ends with the open page. */
    fun onPage(work: suspend () -> Unit) = refreshes.launch { work() }

    /** Work that is finished even when the page is left. */
    fun kept(work: suspend () -> Unit) = viewModelScope.launch { work() }

    /**
     * A call as [dashboard]'s person from a page above it. Null means that the page is being left:
     * what ended the sign-in or changed the server is found again, and handled, by Home's own refresh.
     */
    suspend fun <T : Any> askFrom(origin: Page, dashboard: Page.Dashboard, call: suspend (User, String) -> T): T? {
        val home = dashboard.home
        val next = try {
            ensureConnected(home.server, connect(home.server.address, back = null), null, person = home.person.id)
                ?: return call(home.person, home.server.id)
        } catch (_: ApiError.SignedOut) {
            dashboard
        } catch (_: ApiError.InstanceChanged) {
            dashboard
        } catch (_: SignInStorageUnavailable) {
            Page.Storage
        } catch (e: ApiError.AppTooOld) {
            Page.Update(e.minimum)
        }
        if (page === origin) {
            page = next
            if (next === dashboard) dashboard.syncAttempt++
        }
        return null
    }

    private fun pageScope() = with(viewModelScope.coroutineContext) { CoroutineScope(this + SupervisorJob(this[Job])) }

    fun refreshOnResume(page: Page.Dashboard) = refresh(page)

    fun refresh(page: Page.Dashboard, change: PageChange? = null) {
        if (this.page !== page || !hasSession) return
        // Each change syncs before the next one starts. Only a plain refresh can be interrupted.
        if (page.changing && change == null) return
        val previous = refreshJob
        if (!page.changing) previous?.cancel()
        refreshTarget = page
        if (change != null) page.pendingChanges++
        refreshJob = refreshes.launch {
            try {
                previous?.join()
                if (this@SignInFlow.page === page) refreshDashboard(page, change)
            } finally {
                if (change != null) page.pendingChanges--
            }
        }
    }

    /** Opening a library, a page or Home asks for changes again once the last sync is a minute old (04-api.md, section 5). */
    fun refreshOnOpen(page: Page.Dashboard) {
        if (refreshJob?.isActive == true) return
        val last = page.refreshedAt
        if (last == null || SystemClock.elapsedRealtime() - last > REFRESH_AFTER_MS) refreshOnResume(page)
    }

    /** Null when the copy could not be read. An empty page means an empty library. */
    suspend fun grid(page: Page.Dashboard, query: GridQuery, index: Int, anchor: Long?): GridPage? =
        readCopy(page) { sync.grid(it.person.id, it.server.id, query, index, anchor) }

    suspend fun itemPage(page: Page.Dashboard, id: Long): ItemPage? =
        readCopy(page) { sync.itemPage(it.person.id, it.server.id, id) }

    fun browse(page: Page.Dashboard) = object : Browse {
        override fun catchUp(): Boolean {
            if (page.home.serverAway) return false
            // A sync under way may have asked for the changes before the title was there.
            refresh(page)
            return true
        }
        override suspend fun search(text: String) = ask(page) { sync.search(it.person.id, it.server.id, text) }
        override suspend fun genres() = readCopy(page) { sync.genres(it.person.id, it.server.id) }.orEmpty()
    }

    fun details(page: Page.Dashboard) = object : Details {
        override suspend fun of(id: Long) = readCopy(page) { sync.detail(it.person.id, it.server.id, id) }
        override suspend fun person(id: Long) = readCopy(page) { sync.person(it.person.id, it.server.id, id) }
        override suspend fun fetch(id: Long) = ask(page) { sync.fetchDetail(it.person.id, it.server.id, id) } != null
        override suspend fun fetchPerson(id: Long) = ask(page) { sync.fetchPerson(it.person.id, it.server.id, id) } != null
        override suspend fun choose(id: Long, fileId: Long) {
            // A sync can hold the copy for a moment. Closing the panel meanwhile keeps the choice.
            viewModelScope.launch {
                readCopy(page) { sync.chooseVersion(it.person.id, it.server.id, id, fileId) }
                page.copyRevision++
            }.join()
        }
    }

    // What the server does not answer is asked for again after the next sync. The page stays as it is.
    private suspend fun <T : Any> ask(page: Page.Dashboard, call: suspend (Home) -> T): T? {
        if (!hasSession || page.home.serverAway) return null
        return try {
            readCopy(page, call)
        } catch (e: ApiError) {
            when {
                // The refresh finds the same and leaves the page, as it does for every other call.
                e is ApiError.SignedOut || e is ApiError.InstanceChanged -> refresh(page)
                e is ApiError.Http && e.status == 404 -> refreshOnOpen(page)
            }
            null
        } catch (_: SignInStorageUnavailable) {
            // The token was refused, and its removal could not be written.
            if (this.page === page) this.page = Page.Storage
            null
        }
    }

    private suspend fun <T> readCopy(page: Page.Dashboard, read: suspend (Home) -> T): T? {
        val home = page.home
        return try {
            read(home)
        } catch (e: CopyStorageException) {
            if (this.page === page) {
                handleDashboardCopyFailure(page, home.person.id, home.server.id, e.kind) { this.page === page }
            }
            null
        }
    }

    suspend fun refreshDashboard(page: Page.Dashboard, change: PageChange? = null) {
        if (!hasSession) return
        val userId = page.home.person.id
        val expectedServerId = page.home.server.id
        val targetAddress = page.home.server.address
        fun isStillActive(): Boolean =
            this.page === page &&
                page.home.person.id == userId &&
                page.home.server.id == expectedServerId

        try {
            // Verify server identity before sending saved credentials during foreground refresh.
            val checked = check(targetAddress)
            if (checked.info.instanceId != expectedServerId) {
                // Server at this address was replaced; old accounts and copies are gone.
                page.home = page.home.copy(libraries = emptyList(), rows = HomeRows())
            }
            checkVerifiedServer(
                checked,
                expectedServerId,
                targetAddress,
                connect(targetAddress, back = null, offlineCapable = true),
                null,
            )?.let { redirected ->
                if (isStillActive()) this.page = redirected
                return
            }
            val savedPeople = accounts.read()?.people.orEmpty().map { it.user }
            people = savedPeople
            if (savedPeople.none { it.id == userId }) {
                page.home = page.home.copy(libraries = emptyList(), rows = HomeRows())
                if (isStillActive()) {
                    perform(page, connect(targetAddress, back = null), targetAddress) { resume() }
                }
                return
            }

            // Verify this person's token and refresh their profile metadata.
            val refreshedPerson = accounts.select(userId)
            val activePeople = accounts.read()?.people.orEmpty().map { it.user }
            currentCoroutineContext().ensureActive()
            people = activePeople
            if (isStillActive()) {
                page.home = page.home.copy(person = refreshedPerson.user, people = activePeople, server = server)
            }

            // Verify the destination before sending a write from an offline or long-open page.
            // Never replay it on retry. A missing item also needs a feed refresh (D99).
            if (change != null && isStillActive()) {
                try {
                    accounts.change(userId, expectedServerId, change.id, change.kind, change.value)
                } catch (e: ApiError.Http) {
                    if (e.status != 404) throw e
                    page.changeError = R.string.item_gone
                }
            }

            // Apply incremental updates on IO without blocking personMutex on Dispatchers.Main;
            // surface committed library removals immediately and hand off resets to FirstSync.
            val progressSeq = AtomicLong(0L)
            val resetTriggered = AtomicBoolean(false)
            try {
                sync.sync(userId) { progress ->
                    if (progress.reset) {
                        resetTriggered.set(true)
                        throw CancellationException("Copy reset handed off to FirstSync")
                    }
                    val (updatedLibraries, updatedRows) = localHome(userId, expectedServerId)
                    val seq = progressSeq.incrementAndGet()
                    viewModelScope.launch(Dispatchers.Main.immediate) {
                        if (isStillActive() && progressSeq.get() == seq) {
                            page.copyRevision++
                            page.home = page.home.copy(libraries = updatedLibraries, rows = updatedRows, copyFailure = null)
                        }
                    }
                }
            } catch (e: CancellationException) {
                if (resetTriggered.get() && currentCoroutineContext().isActive) {
                    progressSeq.incrementAndGet()
                    page.home = page.home.copy(libraries = emptyList(), rows = HomeRows())
                    if (isStillActive()) {
                        this@SignInFlow.page = Page.FirstSync(refreshedPerson, server, initial = null)
                    }
                    return
                }
                throw e
            }
            val (libraries, rows) = localHome(userId, expectedServerId)
            val updatedPeople = accounts.read()?.people.orEmpty().map { it.user }
            currentCoroutineContext().ensureActive()
            progressSeq.incrementAndGet()
            people = updatedPeople
            if (isStillActive()) {
                page.copyRevision++
                page.home = page.home.copy(
                    person = refreshedPerson.user,
                    people = updatedPeople,
                    server = server,
                    libraries = libraries,
                    rows = rows,
                    serverAway = false,
                    copyFailure = null,
                )
            }
            if (change != null) {
                page.refreshedAt = SystemClock.elapsedRealtime()
                return
            }
            // The copy is already on screen. Picking is optional artwork discovery, not a
            // prerequisite for Home; a failed request leaves the last remembered picks intact.
            try {
                sync.refreshPicks(userId, expectedServerId)
                val picksAndRows = sync.homeRows(userId, expectedServerId, recentSince())
                if (isStillActive()) page.home = page.home.copy(rows = picksAndRows)
            } catch (_: ApiError.MissingCall) {
                // Older servers can still draw all four local rows.
            } catch (_: ApiError.InvalidResponse) {
                // The day's candidate set may have changed mid-request. Keep the previous row.
            }
            page.refreshedAt = SystemClock.elapsedRealtime()
        } catch (e: CancellationException) {
            throw e
        } catch (e: SignInStorageUnavailable) {
            if (isStillActive()) this.page = Page.Storage
        } catch (e: CopyStorageException) {
            handleDashboardCopyFailure(page, userId, expectedServerId, e.kind, ::isStillActive)
        } catch (e: ApiError.AppTooOld) {
            if (isStillActive()) this.page = Page.Update(e.minimum)
        } catch (e: ApiError.ServerTooOld) {
            if (isStillActive()) {
                this.page = Page.Problem(R.string.update_server, e.name, connect(targetAddress, back = null), null)
            }
        } catch (_: ApiError.MissingCall) {
            if (isStillActive()) {
                this.page = Page.Problem(R.string.update_server, targetAddress, connect(targetAddress, back = null), null)
            }
        } catch (_: ApiError.NotRunnel) {
            if (isStillActive()) {
                this.page = Page.Problem(R.string.wrong_server, "", connect(targetAddress, back = null), null)
            }
        } catch (_: ApiError.SignedOut) {
            page.home = page.home.copy(libraries = emptyList(), rows = HomeRows())
            if (isStillActive()) {
                perform(page, connect(targetAddress, back = null), targetAddress) { resume() }
            }
        } catch (_: ApiError.InstanceChanged) {
            page.home = page.home.copy(libraries = emptyList(), rows = HomeRows())
            if (isStillActive()) {
                perform(
                    origin = page,
                    retry = connect(targetAddress, back = null),
                    target = targetAddress,
                    previousInstanceId = expectedServerId,
                ) {
                    handleInstanceChanged(targetAddress, expectedServerId, connect(targetAddress, back = null), null)
                }
            }
        } catch (e: ApiError) {
            if (change != null && isStillActive()) {
                page.changeError = when {
                    e.isTemporaryOutage() -> R.string.server_away
                    e is ApiError.PlaybackOnly -> R.string.password_required
                    else -> R.string.server_error
                }
                if (!e.isTemporaryOutage()) return
            }
            if (e is ApiError.NoAnswer) connected = false
            keepUsableCopyOrLeave(page, userId, expectedServerId, targetAddress, e, ::isStillActive)
        }
    }

    private suspend fun localHome(userId: Long, instanceId: String): Pair<List<LocalLibrary>, HomeRows> =
        sync.libraries(userId, instanceId) to sync.homeRows(userId, instanceId, recentSince())

    private suspend fun handleDashboardCopyFailure(
        page: Page.Dashboard,
        userId: Long,
        expectedServerId: String,
        failure: CopyStorageFailure,
        isStillActive: () -> Boolean,
    ) {
        val back = if (people.size > 1) Page.Watching(people, userId) else null
        if (failure == CopyStorageFailure.CORRUPT) {
            page.home = page.home.copy(libraries = emptyList(), rows = HomeRows())
            if (isStillActive()) {
                this.page = Page.CopyProblem(page.home.person, failure, select(page.home.person, back), back)
            }
            return
        }
        val readable = try {
            val state = sync.state(userId, expectedServerId)
            if (state != null && state.completed) localHome(userId, expectedServerId) else null
        } catch (_: SignInStorageUnavailable) {
            page.home = page.home.copy(libraries = emptyList(), rows = HomeRows())
            if (isStillActive()) this.page = Page.Storage
            return
        } catch (_: CopyStorageException) {
            null
        }
        if (readable != null) {
            if (isStillActive()) {
                // Re-read a displayed window once after reopening the copy. Do not loop on a
                // persistent error. A successful subsequent sync also advances the revision.
                if (page.home.copyFailure == null) page.copyRevision++
                page.home = page.home.copy(libraries = readable.first, rows = readable.second, copyFailure = failure)
            }
        } else {
            page.home = page.home.copy(libraries = emptyList(), rows = HomeRows())
            if (isStillActive()) {
                this.page = Page.CopyProblem(page.home.person, failure, select(page.home.person, back), back)
            }
        }
    }

    private suspend fun keepUsableCopyOrLeave(
        page: Page.Dashboard,
        userId: Long,
        expectedServerId: String,
        targetAddress: String,
        error: ApiError,
        isStillActive: () -> Boolean,
    ) {
        val back = if (people.size > 1) Page.Watching(people, userId) else null
        val state = try {
            sync.state(userId, expectedServerId)
        } catch (_: SignInStorageUnavailable) {
            page.home = page.home.copy(libraries = emptyList(), rows = HomeRows())
            if (isStillActive()) this.page = Page.Storage
            return
        } catch (e: CopyStorageException) {
            handleDashboardCopyFailure(page, userId, expectedServerId, e.kind, isStillActive)
            return
        }
        if (state != null && state.completed) {
            val committed = try {
                localHome(userId, expectedServerId)
            } catch (_: SignInStorageUnavailable) {
                page.home = page.home.copy(libraries = emptyList(), rows = HomeRows())
                if (isStillActive()) this.page = Page.Storage
                return
            } catch (e: CopyStorageException) {
                handleDashboardCopyFailure(page, userId, expectedServerId, e.kind, isStillActive)
                return
            }
            if (isStillActive()) {
                page.copyRevision++
                page.home = page.home.copy(libraries = committed.first, rows = committed.second, serverAway = true, copyFailure = null)
            }
        } else {
            // The copy was invalidated (e.g. reset) before failing: never keep obsolete libraries on Home.
            page.home = page.home.copy(libraries = emptyList(), rows = HomeRows())
            if (isStillActive()) {
                val retry = select(page.home.person, back)
                this.page = when (error) {
                    is ApiError.NoAnswer -> Page.Problem(R.string.no_answer, targetAddress, retry, back)
                    is ApiError.TooMany -> Page.Problem(R.string.too_many, "", retry, back)
                    is ApiError.InvalidResponse -> Page.Problem(R.string.invalid_response, "", retry, back)
                    else -> Page.Problem(R.string.server_error, "", retry, back)
                }
            }
        }
    }

    private suspend fun handleInstanceChanged(
        targetAddress: String,
        previousInstanceId: String,
        retry: Page,
        back: Page?,
    ): Page {
        // Recheck /server without credentials before trusting the address again.
        val checked = check(targetAddress)
        if (checked.info.instanceId == previousInstanceId) {
            // /server contradicted /changes; report an invalid response rather than looping.
            return Page.Problem(R.string.invalid_response, "", retry, back)
        }
        people = emptyList()
        return if (!checked.info.setupDone) {
            Page.Problem(R.string.setup_needed, server.address, connect(targetAddress, back = null), null)
        } else {
            Page.Pair(server, addingFrom = null)
        }
    }

    // Only the running request needs the password. No secret goes into navigation state.
    fun submit(form: Page.Password, name: String, password: String) {
        if (page !== form || form.busy) return
        form.busy = true
        viewModelScope.launch {
            try {
                perform(form, form, form.pair.server.address, previousInstanceId = form.pair.server.id) {
                    if (!connected || accounts.connectedServer()?.info?.instanceId != form.pair.server.id) {
                        val checked = check(form.pair.server.address)
                        if (checked.info.instanceId != form.pair.server.id) {
                            people = emptyList()
                            return@perform Page.Pair(server, addingFrom = null)
                        }
                    }
                    form.error = try {
                        return@perform openHomeOrSync(accounts.login(name.trim(), password))
                    } catch (_: ApiError.WrongPassword) {
                        R.string.wrong_password
                    } catch (_: ApiError.TooMany) {
                        R.string.too_many
                    }
                    form.attempt++
                    form
                }
            } finally {
                form.busy = false
            }
        }
    }

    fun accept(pair: Page.Pair, approval: Approval) = Page.Loading(pair.server.address, null) {
        Page.Approved(pair.server, pair.addingFrom != null, approval.accept())
    }

    /**
     * Stops only [person]'s First Sync, removing their sign-in and incomplete copy while
     * preserving all other saved people, their credentials and their databases.
     */
    fun stopSync(person: User) = Page.Loading(if (connected) server.address else address, null) {
        val result = accounts.logout(person.id)
        val remaining = accounts.read()?.people.orEmpty().map { it.user }
        people = remaining
        if (remaining.isEmpty()) {
            disconnect()
            address = ""
            if (result == SignOut.LOCAL_ONLY) Page.Removed(person.name, Page.Choose) else Page.Choose
        } else {
            if (result == SignOut.LOCAL_ONLY) Page.Removed(person.name, start()) else resume()
        }
    }

    /**
     * Explicitly confirmed recovery that clears only [user]'s local copy files and resyncs
     * from zero without touching encrypted credentials or other people's copies.
     */
    fun rebuildCopy(user: User): Page.Loading {
        val back = if (people.size > 1) Page.Watching(people, user.id) else null
        return Page.Loading(if (connected) server.address else address, back, copyUser = user) {
            sync.rebuild(user.id)
            ensureConnected(server, rebuildCopy(user), back)?.let { return@Loading it }
            if (accounts.read()?.people.orEmpty().none { it.user.id == user.id }) {
                resume()
            } else {
                openHomeOrSync(accounts.select(user.id))
            }
        }
    }

    /** Nothing is dropped until the server has answered, so that a server that is away costs nobody their library. */
    fun getAgain(settings: Page.Settings): Page.Loading {
        val home = settings.dashboard.home
        return Page.Loading(home.server.address, settings, copyUser = home.person) {
            ensureConnected(home.server, getAgain(settings), settings, again = true)?.let { return@Loading it }
            val person = accounts.select(home.person.id)
            // From here the copy is going, and there is nothing to go back to.
            Page.Loading(home.server.address, null, copyUser = home.person) {
                sync.rebuild(person.user.id)
                openHomeOrSync(person)
            }
        }
    }

    /** What the server at [address] calls itself, where that is known. */
    fun nameOf(address: String) =
        if (::server.isInitialized && server.address == address) server.name else address.removePrefix("http://")

    fun logout(person: User) = Page.Loading(if (connected) server.address else address, null) {
        val result = accounts.logout(person.id)
        people = accounts.read()?.people.orEmpty().map { it.user }
        if (result == SignOut.LOCAL_ONLY) Page.Removed(person.name, start()) else resume()
    }

    fun leave() = Page.Loading("", null) {
        // Never send a token to a destination that was not rechecked on this launch.
        if (connected) {
            for (person in accounts.read()?.people.orEmpty()) {
                try {
                    accounts.logout(person.user.id)
                } catch (e: ApiError) {
                    if (e is ApiError.AppTooOld) throw e
                    // A server can be offline. The confirmation explains local removal.
                }
            }
        }
        disconnect()
        people = emptyList()
        address = ""
        Page.Choose
    }

    suspend fun perform(
        origin: Page,
        retry: Page,
        target: String,
        copyUser: User? = null,
        previousInstanceId: String? = null,
        operation: suspend () -> Page,
    ) {
        val next = try {
            operation()
        } catch (e: SignInStorageUnavailable) {
            Page.Storage
        } catch (e: CopyStorageException) {
            val affected = copyUser
                ?: (origin as? Page.FirstSync)?.person?.user
                ?: (origin as? Page.Dashboard)?.home?.person
                ?: people.singleOrNull()
            if (affected != null) {
                Page.CopyProblem(affected, e.kind, retry, origin.back)
            } else {
                Page.Problem(R.string.server_error, "", retry, origin.back)
            }
        } catch (e: ApiError.InstanceChanged) {
            val oldId = previousInstanceId ?: if (::server.isInitialized) server.id else ""
            try {
                handleInstanceChanged(target, oldId, retry, origin.back)
            } catch (recheckError: SignInStorageUnavailable) {
                Page.Storage
            } catch (recheckError: ApiError) {
                apiErrorToPage(recheckError, target, retry, origin.back)
            }
        } catch (e: ApiError) {
            apiErrorToPage(e, target, retry, origin.back)
        }
        currentCoroutineContext().ensureActive()
        if (page === origin) page = next
    }

    private suspend fun apiErrorToPage(e: ApiError, target: String, retry: Page, back: Page?): Page = when (e) {
        is ApiError.AppTooOld -> Page.Update(e.minimum)
        is ApiError.ServerTooOld -> Page.Problem(R.string.update_server, e.name, retry, back)
        is ApiError.MissingCall -> Page.Problem(R.string.update_server, target, retry, back)
        is ApiError.NotRunnel -> Page.Problem(R.string.wrong_server, "", retry, back)
        is ApiError.TooMany -> Page.Problem(R.string.too_many, "", retry, back)
        is ApiError.SignedOut -> resume()
        is ApiError.NoAnswer -> Page.Problem(R.string.no_answer, target, retry, back)
        is ApiError.WrongPassword -> Page.Problem(R.string.wrong_password, "", retry, back)
        is ApiError.InvalidResponse -> Page.Problem(R.string.invalid_response, "", retry, back)
        else -> Page.Problem(R.string.server_error, "", retry, back)
    }

    private fun ApiError.isTemporaryOutage(): Boolean =
        this is ApiError.NoAnswer || (this is ApiError.Http && status in 500..599)
}
