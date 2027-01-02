// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel

import androidx.lifecycle.ViewModel
import androidx.lifecycle.viewModelScope
import ca.gureet.runnel.core.*
import java.util.concurrent.atomic.AtomicLong
import kotlinx.coroutines.*
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock

/** Only a Loading page runs its operation. Leaving the page cancels the operation. */
internal class SignInFlow(
    val settings: TvSettings = TvSettings(),
    makePlayer: () -> TvPlayer = { error("Nothing to play with") },
    private val tvHome: TvHome = object : TvHome {},
    marks: Marks = TraceMarks,
    private val open: suspend (Boolean) -> TvSession,
) : ViewModel() {
    lateinit var accounts: SignIns
        private set
    lateinit var sync: LibrarySync
        private set
    lateinit var reports: Reports
        private set
    var fonts: Fonts? = null
        private set
    lateinit var session: TvSession
        private set
    val hasSession get() = ::accounts.isInitialized && ::sync.isInitialized
    lateinit var server: Destination
        private set
    val navigation = Navigation(viewModelScope, start())
    var page by navigation::page
    var prompt by navigation::prompt
    var toast by navigation::toast
    val home = HomeFlow(this)
    val player = PlayerFlow(this, makePlayer, marks)

    override fun onCleared() = player.release()

    fun load(origin: Page.Loading) = navigation.attend(origin) {
        perform(origin, origin, origin.address, copyUser = origin.copyUser, operation = origin.run)
    }

    var address = ""
    var people = emptyList<User>()
    val hasAccounts get() = people.isNotEmpty()
    var connected = false
    private val checking = Mutex()

    /**
     * Checks the server again. Settings can still be saving something while Home or another page
     * checks it too. One waits for the other, so that neither takes the connection from under it.
     */
    suspend fun check(address: String, id: String? = null): Server = checking.withLock { checkLocked(address, id) }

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

    fun start(erase: Boolean = false): Page.Loading = Page.Loading("", null) { begin(erase) }

    private suspend fun begin(erase: Boolean = false): Page {
        connected = false
        val session = try {
            if (erase) withContext(NonCancellable) { open(true) } else open(false)
        } catch (e: CancellationException) {
            throw e
        } catch (_: Exception) {
            return Page.Storage
        }
        this.session = session
        accounts = session.accounts
        sync = session.sync
        reports = session.reports
        fonts = session.fonts
        val saved = accounts.read()
        people = saved?.people.orEmpty().map { it.user }
        session.finish { tvHome.only(saved?.instanceId, saved?.people.orEmpty().map { it.user.id }) }
        if (saved == null) return Page.Choose

        // Promptly restore a usable completed copy without waiting on /server.
        return cachedPage(serverAway = false) ?: connect(saved.address, back = null, offlineCapable = true)
    }

    /** Plays what was chosen on the TV's own home screen, for the person it was shown for. Without them it only opens the app. */
    fun play(link: Link) {
        if (!hasSession) {
            page = Page.Loading("", null) {
                val usual = begin()
                (if (hasSession) linked(link) else null) ?: usual
            }
            return
        }
        // Whatever is open stays if there is nobody to play it for. Otherwise it goes at once: getting there can take a while.
        opening?.cancel()
        opening = kept {
            try {
                linked(link)?.let { page = it }
            } catch (_: SignInStorageUnavailable) {
                page = Page.Storage
            }
        }
    }

    private var opening: Job? = null

    private suspend fun linked(link: Link): Page? {
        val saved = accounts.read()?.takeIf { it.instanceId == link.server } ?: return null
        val person = saved.people.find { it.user.id == link.person } ?: return null
        return Page.Loading("", null, copyUser = person.user) {
            people = saved.people.map { it.user }
            if (!::server.isInitialized || server.id != saved.instanceId) server = saved.cachedDestination()
            when (val home = openHomeOrSync(person)) {
                is Page.Dashboard -> Page.Player(home, link.item, fromStart = false)
                else -> home
            }
        }
    }

    /** Puts what the person can go on with on the TV's own home screen, in place of what was there. */
    fun tellTvHome(home: Home, opened: Boolean = false) {
        if (!hasSession) return
        val session = session
        if (opened) session.inApp = home.person.id
        if (session.inApp != home.person.id) return
        session.telling?.cancel()
        session.telling = session.finish {
            val cleared = tvHome.cleared
            try {
                val saved = session.accounts.read()
                if (saved?.instanceId != home.server.id || saved.people.none { it.user.id == home.person.id }) return@finish
                session.sync.watchNext(home.person.id, home.server.id)?.let { tvHome.show(home, it, cleared) }
            } catch (_: CopyStorageException) {
                // The next sync tells it.
            } catch (_: SignInStorageUnavailable) {
            }
        }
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
            return@Loading cachedPage(serverAway = true) ?: throw e
        }
        if (!checked.info.setupDone) {
            Page.Problem(R.string.setup_needed, server.address, connect(input, id, back, offlineCapable), back)
        } else {
            resume()
        }
    }

    /**
     * What the copies of the saved people can show without the server, or null when none of them is
     * complete. Where the only person's copy can't be read, that is the page.
     */
    private suspend fun cachedPage(serverAway: Boolean): Page? {
        val saved = accounts.read() ?: return null
        val savedPeople = saved.people.map { it.user }
        val one = savedPeople.singleOrNull()
        var failure: CopyStorageFailure? = null
        var copy: LocalHome? = null
        if (one == null) {
            val ready = savedPeople.any { person ->
                try {
                    sync.state(person.id, saved.instanceId)?.completed == true
                } catch (_: CopyStorageException) {
                    false
                }
            }
            if (!ready) return null
        } else try {
            if (sync.state(one.id, saved.instanceId)?.completed != true) return null
            copy = localHome(one.id, saved.instanceId)
        } catch (e: CopyStorageException) {
            failure = e.kind
        }
        server = saved.cachedDestination()
        people = savedPeople
        return when {
            one == null -> picker()
            copy == null -> Page.CopyProblem(one, checkNotNull(failure), start(), null)
            else -> dashboard(one, copy, serverAway = serverAway)
        }
    }

    private suspend fun picker() = Page.Watching(people, accounts.lastUserId() ?: people.first().id)

    private fun dashboard(user: User, copy: LocalHome, on: Destination = server, serverAway: Boolean = false) =
        Page.Dashboard(Home(user, people, accounts.deviceName, on, copy.libraries, serverAway = serverAway, rows = copy.rows), copy)

    suspend fun resume(): Page {
        people = accounts.read()?.people.orEmpty().map { it.user }
        return when (people.size) {
            0 -> Page.Pair(server)
            1 -> select(people.single())
            else -> picker()
        }
    }

    fun checkVerifiedServer(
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
            return@Loading dashboard(user, localHome(user.id, server.id))
        }
        ensureConnected(server, select(user, back), back)?.let { return@Loading it }
        openHomeOrSync(accounts.select(user.id))
    }

    fun enter(person: Person) = Page.Loading(server.address, null, copyUser = person.user) {
        openHomeOrSync(person)
    }

    suspend fun openHomeOrSync(person: Person): Page {
        people = accounts.read()?.people.orEmpty().map { it.user }
        val state = sync.state(person.user.id, server.id)
        return if (state != null && state.completed) {
            dashboard(person.user, localHome(person.user.id, server.id))
        } else {
            val initial = state?.takeIf { it.itemCount > 0 }?.let {
                SyncProgress(it.itemCount, it.totalItems, reset = false)
            }
            Page.FirstSync(person, server, initial)
        }
    }

    fun ensureFirstSync(page: Page.FirstSync) {
        if (hasSession) navigation.attend(page) { syncFirst(page) }
    }

    private suspend fun syncFirst(page: Page.FirstSync) {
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
                onMain {
                    if (this.page === page && progressSeq.get() == seq) {
                        page.progress = progress
                    }
                }
            }
            val copy = localHome(page.person.user.id, page.server.id)
            people = accounts.read()?.people.orEmpty().map { it.user }
            dashboard(page.person.user, copy, page.server)
        }
    }

    fun ensurePickerVerify(page: Page.Watching) {
        if (!hasSession || connected) return
        val expectedInstance = server.id
        val targetAddress = server.address
        navigation.attend(page) {
            val next = try {
                val checked = check(targetAddress)
                if (this.page !== page) return@attend
                checkVerifiedServer(checked, expectedInstance, targetAddress,
                    connect(targetAddress, back = null, offlineCapable = true), null)
                    .also { if (it == null) people = accounts.read()?.people.orEmpty().map { saved -> saved.user } }
            } catch (_: SignInStorageUnavailable) {
                Page.Storage
            } catch (e: ApiError) {
                // Keep the cached picker browsable on temporary network/server outages.
                unusable(e, targetAddress)
            }
            if (next != null && this.page === page) this.page = next
        }
    }

    /** The page for a server that this app can't use, or null when the error is another. */
    fun unusable(e: ApiError, address: String, retry: Page = connect(address, back = null), back: Page? = null): Page? = when (e) {
        is ApiError.AppTooOld -> Page.Update(e.minimum)
        is ApiError.ServerTooOld -> Page.Problem(R.string.update_server, e.name, retry, back)
        is ApiError.MissingCall -> Page.Problem(R.string.update_server, address, retry, back)
        is ApiError.NotRunnel -> Page.Problem(R.string.wrong_server, "", retry, back)
        else -> null
    }

    suspend fun ensureConnected(expected: Destination, retry: Page, back: Page?, again: Boolean = false,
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

    /** Work that ends with the open page. */
    fun onPage(work: suspend () -> Unit) = navigation.jobs.launch { work() }

    /** Work that is finished even when the page is left. */
    fun kept(work: suspend () -> Unit) = viewModelScope.launch { work() }

    /** Shows something at once when it is called on the main thread already. */
    fun onMain(show: () -> Unit) = viewModelScope.launch(Dispatchers.Main.immediate) { show() }

    suspend fun localHome(userId: Long, instanceId: String): LocalHome {
        // First, so that what changes during the read has it read again.
        val changes = sync.changes(userId)
        val since = recentSince()
        return LocalHome(sync.libraries(userId, instanceId), sync.homeRows(userId, instanceId, since), changes, since)
    }

    /** Home as the copy has it, or null when it has nothing else than what [shown] was read from. */
    suspend fun localHomeAfter(shown: LocalHome?, userId: Long, instanceId: String): LocalHome? =
        if (shown != null && shown.changes == sync.changes(userId) && shown.since == recentSince()) null
        else localHome(userId, instanceId)

    suspend fun handleInstanceChanged(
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
        val result = signOut(person)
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

    /** What the server at [address] calls itself, where that is known. */
    fun nameOf(address: String) =
        if (::server.isInitialized && server.address == address) server.name else address.removePrefix("http://")

    /** What was confirmed is done, also when something else is opened meanwhile. */
    private suspend fun signOut(person: User) = withContext(NonCancellable) { accounts.logout(person.id) }

    fun logout(person: User) = Page.Loading(if (connected) server.address else address, null) {
        val result = signOut(person)
        val saved = accounts.read()
        people = saved?.people.orEmpty().map { it.user }
        session.finish { tvHome.only(saved?.instanceId, saved?.people.orEmpty().map { it.user.id }) }
        if (result == SignOut.LOCAL_ONLY) Page.Removed(person.name, start()) else resume()
    }

    fun leave() = Page.Loading("", null) {
        withContext(NonCancellable) {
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
        }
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
        is ApiError.TooMany -> Page.Problem(R.string.too_many, "", retry, back)
        is ApiError.SignedOut -> resume()
        is ApiError.NoAnswer -> Page.Problem(R.string.no_answer, target, retry, back)
        is ApiError.WrongPassword -> Page.Problem(R.string.wrong_password, "", retry, back)
        is ApiError.InvalidResponse -> Page.Problem(R.string.invalid_response, "", retry, back)
        else -> unusable(e, target, retry, back) ?: Page.Problem(R.string.server_error, "", retry, back)
    }
}

internal fun ApiError.isTemporaryOutage(): Boolean =
    this is ApiError.NoAnswer || (this is ApiError.Http && status in 500..599)
