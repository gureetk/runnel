// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel

import androidx.compose.runtime.*
import androidx.lifecycle.ViewModel
import androidx.lifecycle.viewModelScope
import ca.gureet.runnel.core.*
import java.util.concurrent.atomic.AtomicBoolean
import java.util.concurrent.atomic.AtomicLong
import kotlinx.coroutines.*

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
    class Watching(val people: List<User>, val last: Long?, val from: Dashboard? = null) : Page(from) {
        var focused = last
    }
    class FirstSync(val person: Person, val server: Destination, initial: SyncProgress? = null) : Page() {
        var progress by mutableStateOf(initial)
    }
    class Dashboard(initialHome: Home) : Page() {
        var home by mutableStateOf(initialHome)
        var panel by mutableStateOf<PanelItem?>(null)
        var syncAttempt by mutableIntStateOf(0)
    }
    class ServerDetails(val dashboard: Dashboard) : Page(dashboard)
}

/** Only a Loading page runs its operation. Leaving the page cancels the operation. */
internal class SignInFlow(private val open: suspend (Boolean) -> TvSession) : ViewModel() {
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
    private var refreshJob: Job? = null
    private var refreshTarget: Page.Dashboard? = null
    private var refreshAttemptSeen: Int = -1
    private var pickerVerifyJob: Job? = null
    private var pickerVerifyTarget: Page.Watching? = null
    var prompt by mutableStateOf<Confirmation?>(null)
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
            refreshJob?.cancel()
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

        // Promptly restore a usable completed copy without waiting on /server (Finding 8).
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
                val libraries = try {
                    sync.libraries(user.id, saved.instanceId)
                } catch (e: CopyStorageException) {
                    server = cached
                    return@Loading Page.CopyProblem(user, e.kind, start(), null)
                }
                server = cached
                return@Loading Page.Dashboard(Home(user, people, accounts.deviceName, server, libraries, serverAway = false))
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
        connected = false
        val checked = try {
            accounts.connect(input, id)
        } catch (e: ApiError) {
            if (!offlineCapable || !e.isTemporaryOutage()) throw e
            return@Loading cachedPageAfterOutage() ?: throw e
        }
        server = checked.destination()
        connected = true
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
            val libraries = try {
                sync.libraries(user.id, saved.instanceId)
            } catch (e: CopyStorageException) {
                server = cached
                people = savedPeople
                return Page.CopyProblem(user, e.kind, start(), null)
            }
            server = cached
            people = savedPeople
            return Page.Dashboard(Home(user, people, accounts.deviceName, server, libraries, serverAway = true))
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

    /**
     * Verifies the server connection before entering pairing or password sign-in from an
     * offline state so credentials are never sent to an unverified address (Finding 2).
     */
    fun addPerson(from: Page): Page {
        if (connected) return Page.Pair(server, from)
        val expectedInstance = server.id
        val targetAddress = server.address
        return Page.Loading(targetAddress, from) {
            val checked = accounts.connect(targetAddress)
            server = checked.destination()
            connected = true
            if (!checked.info.setupDone) {
                Page.Problem(R.string.setup_needed, server.address, addPerson(from), from)
            } else if (checked.info.instanceId != expectedInstance) {
                people = emptyList()
                Page.Pair(server, addingFrom = null)
            } else {
                people = accounts.read()?.people.orEmpty().map { it.user }
                Page.Pair(server, addingFrom = from)
            }
        }
    }

    fun select(user: User, back: Page? = null): Page.Loading = Page.Loading(server.address, back, copyUser = user) {
        // Restore a completed copy immediately without waiting on /server or /auth/me (Finding 8).
        val state = sync.state(user.id, server.id)
        if (state != null && state.completed) {
            people = accounts.read()?.people.orEmpty().map { it.user }
            val libraries = sync.libraries(user.id, server.id)
            return@Loading Page.Dashboard(Home(user, people, accounts.deviceName, server, libraries, serverAway = false))
        }
        if (!connected || accounts.connectedServer()?.info?.instanceId != server.id) {
            val previousInstance = server.id
            val checked = accounts.connect(server.address)
            server = checked.destination()
            connected = true
            if (!checked.info.setupDone) {
                return@Loading Page.Problem(R.string.setup_needed, server.address, select(user, back), back)
            }
            if (checked.info.instanceId != previousInstance) {
                people = emptyList()
                return@Loading Page.Pair(server, addingFrom = null)
            }
        }
        openHomeOrSync(accounts.select(user.id))
    }

    fun home(person: Person) = Page.Loading(server.address, null, copyUser = person.user) {
        openHomeOrSync(person)
    }

    private suspend fun openHomeOrSync(person: Person): Page {
        people = accounts.read()?.people.orEmpty().map { it.user }
        val state = sync.state(person.user.id, server.id)
        return if (state != null && state.completed) {
            val libraries = sync.libraries(person.user.id, server.id)
            Page.Dashboard(Home(person.user, people, accounts.deviceName, server, libraries, serverAway = false))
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
            if (!connected || accounts.connectedServer()?.info?.instanceId != page.server.id) {
                val checked = accounts.connect(page.server.address)
                server = checked.destination()
                connected = true
                if (checked.info.instanceId != page.server.id) {
                    people = emptyList()
                    return@perform if (!checked.info.setupDone) {
                        Page.Problem(R.string.setup_needed, server.address, connect(page.server.address, back = null), null)
                    } else {
                        Page.Pair(server, addingFrom = null)
                    }
                }
                if (!checked.info.setupDone) {
                    return@perform Page.Problem(
                        R.string.setup_needed,
                        server.address,
                        Page.FirstSync(page.person, page.server, page.progress),
                        null,
                    )
                }
            }
            val progressSeq = AtomicLong(0L)
            sync.sync(page.person.user.id) { progress ->
                val seq = progressSeq.incrementAndGet()
                viewModelScope.launch(Dispatchers.Main.immediate) {
                    if (this@SignInFlow.page === page && progressSeq.get() == seq) {
                        page.progress = progress
                    }
                }
            }
            val libraries = sync.libraries(page.person.user.id, page.server.id)
            people = accounts.read()?.people.orEmpty().map { it.user }
            Page.Dashboard(
                Home(page.person.user, people, accounts.deviceName, page.server, libraries, serverAway = false)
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
                val checked = accounts.connect(targetAddress)
                if (this@SignInFlow.page !== page) return@launch
                server = checked.destination()
                connected = true
                if (!checked.info.setupDone) {
                    this@SignInFlow.page = Page.Problem(
                        R.string.setup_needed,
                        server.address,
                        connect(targetAddress, back = null, offlineCapable = true),
                        null,
                    )
                } else if (checked.info.instanceId != expectedInstance) {
                    people = emptyList()
                    this@SignInFlow.page = Page.Pair(server, addingFrom = null)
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

    internal suspend fun ensureConnected(expected: Destination, retry: Page, back: Page?): Page? {
        if (connected && accounts.connectedServer()?.info?.instanceId == expected.id) return null
        val checked = accounts.connect(expected.address)
        server = checked.destination()
        connected = true
        if (!checked.info.setupDone) {
            return Page.Problem(R.string.setup_needed, server.address, retry, back)
        }
        if (checked.info.instanceId != expected.id) {
            people = emptyList()
            return Page.Pair(server, addingFrom = null)
        }
        return null
    }

    fun ensureDashboardRefresh(page: Page.Dashboard, attempt: Int) {
        if (this.page !== page || !hasSession) return
        if (refreshTarget === page && refreshJob?.isActive == true) return
        if (refreshTarget === page && refreshAttemptSeen == attempt) return
        refreshTarget = page
        refreshAttemptSeen = attempt
        refreshJob = viewModelScope.launch {
            refreshDashboard(page)
        }
    }

    fun refreshOnResume(page: Page.Dashboard) {
        if (this.page !== page || !hasSession) return
        val previous = refreshJob
        previous?.cancel()
        refreshTarget = page
        refreshJob = viewModelScope.launch {
            previous?.join()
            refreshDashboard(page)
        }
    }

    suspend fun refreshDashboard(page: Page.Dashboard) {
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
            connected = false
            val checked = accounts.connect(targetAddress)
            server = checked.destination()
            connected = true
            if (checked.info.instanceId != expectedServerId) {
                // Server at this address was replaced; old accounts and copies are gone.
                page.home = page.home.copy(libraries = emptyList())
                people = emptyList()
                if (isStillActive()) {
                    this.page = if (!checked.info.setupDone) {
                        Page.Problem(
                            R.string.setup_needed,
                            server.address,
                            connect(targetAddress, back = null),
                            null,
                        )
                    } else {
                        Page.Pair(server, addingFrom = null)
                    }
                }
                return
            }
            if (!checked.info.setupDone) {
                if (isStillActive()) {
                    this.page = Page.Problem(
                        R.string.setup_needed,
                        server.address,
                        connect(targetAddress, back = null, offlineCapable = true),
                        null,
                    )
                }
                return
            }
            val savedPeople = accounts.read()?.people.orEmpty().map { it.user }
            people = savedPeople
            if (savedPeople.none { it.id == userId }) {
                page.home = page.home.copy(libraries = emptyList())
                if (isStillActive()) {
                    perform(page, connect(targetAddress, back = null), targetAddress) { resume() }
                }
                return
            }

            // Verify this person's token and refresh their profile metadata (Finding 8).
            val refreshedPerson = accounts.select(userId)
            val activePeople = accounts.read()?.people.orEmpty().map { it.user }
            currentCoroutineContext().ensureActive()
            people = activePeople
            if (isStillActive()) {
                page.home = page.home.copy(person = refreshedPerson.user, people = activePeople, server = server)
            }

            // Apply incremental updates on IO without blocking personMutex on Dispatchers.Main;
            // surface committed library removals immediately and hand off resets to FirstSync (Finding 5).
            val progressSeq = AtomicLong(0L)
            val resetTriggered = AtomicBoolean(false)
            try {
                sync.sync(userId) { progress ->
                    if (progress.reset) {
                        resetTriggered.set(true)
                        throw CancellationException("Copy reset handed off to FirstSync")
                    }
                    val updatedLibraries = sync.libraries(userId, expectedServerId)
                    val seq = progressSeq.incrementAndGet()
                    viewModelScope.launch(Dispatchers.Main.immediate) {
                        if (isStillActive() && progressSeq.get() == seq) {
                            page.home = page.home.copy(libraries = updatedLibraries, copyFailure = null)
                        }
                    }
                }
            } catch (e: CancellationException) {
                if (resetTriggered.get() && currentCoroutineContext().isActive) {
                    progressSeq.incrementAndGet()
                    page.home = page.home.copy(libraries = emptyList())
                    if (isStillActive()) {
                        this@SignInFlow.page = Page.FirstSync(refreshedPerson, server, initial = null)
                    }
                    return
                }
                throw e
            }
            val libraries = sync.libraries(userId, expectedServerId)
            val updatedPeople = accounts.read()?.people.orEmpty().map { it.user }
            currentCoroutineContext().ensureActive()
            progressSeq.incrementAndGet()
            people = updatedPeople
            if (isStillActive()) {
                page.home = page.home.copy(
                    person = refreshedPerson.user,
                    people = updatedPeople,
                    server = server,
                    libraries = libraries,
                    serverAway = false,
                    copyFailure = null,
                )
            }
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
            page.home = page.home.copy(libraries = emptyList())
            if (isStillActive()) {
                perform(page, connect(targetAddress, back = null), targetAddress) { resume() }
            }
        } catch (_: ApiError.InstanceChanged) {
            page.home = page.home.copy(libraries = emptyList())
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
            if (e is ApiError.NoAnswer) connected = false
            keepUsableCopyOrLeave(page, userId, expectedServerId, targetAddress, e, ::isStillActive)
        }
    }

    private suspend fun handleDashboardCopyFailure(
        page: Page.Dashboard,
        userId: Long,
        expectedServerId: String,
        failure: CopyStorageFailure,
        isStillActive: () -> Boolean,
    ) {
        val back = if (people.size > 1) Page.Watching(people, userId) else null
        if (failure == CopyStorageFailure.CORRUPT) {
            page.home = page.home.copy(libraries = emptyList())
            if (isStillActive()) {
                this.page = Page.CopyProblem(page.home.person, failure, select(page.home.person, back), back)
            }
            return
        }
        val readable = try {
            val state = sync.state(userId, expectedServerId)
            if (state != null && state.completed) sync.libraries(userId, expectedServerId) else null
        } catch (_: SignInStorageUnavailable) {
            page.home = page.home.copy(libraries = emptyList())
            if (isStillActive()) this.page = Page.Storage
            return
        } catch (_: CopyStorageException) {
            null
        }
        if (readable != null) {
            if (isStillActive()) {
                page.home = page.home.copy(libraries = readable, copyFailure = failure)
            }
        } else {
            page.home = page.home.copy(libraries = emptyList())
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
            page.home = page.home.copy(libraries = emptyList())
            if (isStillActive()) this.page = Page.Storage
            return
        } catch (e: CopyStorageException) {
            handleDashboardCopyFailure(page, userId, expectedServerId, e.kind, isStillActive)
            return
        }
        if (state != null && state.completed) {
            val committed = try {
                sync.libraries(userId, expectedServerId)
            } catch (_: SignInStorageUnavailable) {
                page.home = page.home.copy(libraries = emptyList())
                if (isStillActive()) this.page = Page.Storage
                return
            } catch (e: CopyStorageException) {
                handleDashboardCopyFailure(page, userId, expectedServerId, e.kind, isStillActive)
                return
            }
            if (isStillActive()) {
                page.home = page.home.copy(libraries = committed, serverAway = true, copyFailure = null)
            }
        } else {
            // The copy was invalidated (e.g. reset) before failing: never keep obsolete libraries on Home.
            page.home = page.home.copy(libraries = emptyList())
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
        connected = false
        // Recheck /server without credentials before trusting the address again (Finding 7).
        val checked = accounts.connect(targetAddress)
        server = checked.destination()
        connected = true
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
                        val checked = accounts.connect(form.pair.server.address)
                        server = checked.destination()
                        connected = true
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
     * preserving all other saved people, their credentials and their databases (Finding 1).
     */
    fun stopSync(person: User) = Page.Loading(if (connected) server.address else address, null) {
        val result = accounts.logout(person.id)
        val remaining = accounts.read()?.people.orEmpty().map { it.user }
        people = remaining
        if (remaining.isEmpty()) {
            accounts.disconnect()
            connected = false
            address = ""
            if (result == SignOut.LOCAL_ONLY) Page.Removed(person.name, Page.Choose) else Page.Choose
        } else {
            if (result == SignOut.LOCAL_ONLY) Page.Removed(person.name, start()) else resume()
        }
    }

    /**
     * Explicitly confirmed recovery that clears only [user]'s local copy files and resyncs
     * from zero without touching encrypted credentials or other people's copies (Finding 3).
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
        accounts.disconnect()
        people = emptyList()
        connected = false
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
