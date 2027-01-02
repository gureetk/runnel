// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel

import android.os.SystemClock
import ca.gureet.runnel.core.*
import java.time.LocalDate
import java.time.ZoneId
import java.util.concurrent.atomic.AtomicBoolean
import java.util.concurrent.atomic.AtomicLong
import kotlinx.coroutines.*

// How old the last sync may be before opening a library, a page or Home asks the server again.
private const val REFRESH_AFTER_MS = 60_000L

// The API does not give the server's time zone. Until it does, use the TV's calendar.
internal fun recentSince(): Long = LocalDate.now().minusDays(30).atStartOfDay(ZoneId.systemDefault()).toInstant().toEpochMilli()

/** What Home and the pages above it read and change, and how they are kept up to date while they are open. */
internal class HomeFlow(private val flow: SignInFlow) {
    private val navigation get() = flow.navigation

    // Every refresh and change of the open page. Each change waits for the one before it, so
    // cancelling only the newest would leave the others running after the page is left.
    private class Refreshing(val page: CoroutineScope) {
        var job: Job? = null
        var attempt = -1
    }
    private var ofPage: Refreshing? = null
    private val refreshing get() = ofPage?.takeIf { it.page === navigation.jobs }
        ?: Refreshing(navigation.jobs).also { ofPage = it }

    fun ensureRefresh(page: Page.Dashboard, attempt: Int) {
        if (navigation.page !== page || !flow.hasSession || page.changing) return
        if (refreshing.attempt == attempt) return
        refreshing.attempt = attempt
        refresh(page)
    }

    fun refreshOnResume(page: Page.Dashboard) = refresh(page)

    fun refresh(page: Page.Dashboard, change: PageChange? = null) {
        if (navigation.page !== page || !flow.hasSession) return
        // Each change syncs before the next one starts. Only a plain refresh can be interrupted.
        if (page.changing && change == null) return
        // The person is back, and two checks of the server at once would take the connection from each other.
        flow.session.leaving?.cancel()
        val previous = refreshing.job
        if (!page.changing) previous?.cancel()
        if (change != null) page.pendingChanges++
        refreshing.job = navigation.jobs.launch {
            try {
                previous?.join()
                if (navigation.page === page) run(page, change)
            } finally {
                if (change != null) page.pendingChanges--
            }
        }
    }

    /** Opening a library, a page or Home asks for changes again once the last sync is a minute old (04-api.md, section 5). */
    fun refreshOnOpen(page: Page.Dashboard) {
        if (refreshing.job?.isActive == true) return
        val last = page.refreshedAt
        if (last == null || SystemClock.elapsedRealtime() - last > REFRESH_AFTER_MS) refreshOnResume(page)
    }

    /** The app was left. The TV's own home screen is in front now, and is to say where the person got to. */
    fun left(home: Home): Job {
        // Home's own refresh goes on, and tells it, unless Android takes the screen down with it.
        val own = refreshing.job
        flow.session.leaving?.cancel()
        return flow.session.finish {
            own?.join()
            if (own?.isCancelled == false) return@finish
            try {
                flow.player.settled(home)
                val other = withContext(Dispatchers.Main) {
                    flow.ensureConnected(home.server, flow.page, null, again = true, person = home.person.id)
                }
                // A copy that has to be fetched whole is left to Home, where the person can see it.
                if (other != null || flow.sync.state(home.person.id, home.server.id)?.completed != true) return@finish
                flow.sync.sync(home.person.id) { if (it.reset) throw CancellationException("Left to Home") }
            } catch (_: ApiError) {
            } catch (_: CopyStorageException) {
            } catch (_: SignInStorageUnavailable) {
            }
            withContext(Dispatchers.Main) { flow.tellTvHome(home) }
        }.also { flow.session.leaving = it }
    }

    /** Null when the copy could not be read. An empty page means an empty library. */
    suspend fun grid(page: Page.Dashboard, query: GridQuery, index: Int, anchor: Long?): GridPage? =
        readCopy(page) { flow.sync.grid(it.person.id, it.server.id, query, index, anchor) }

    suspend fun itemPage(page: Page.Dashboard, id: Long): ItemPage? =
        readCopy(page) { flow.sync.itemPage(it.person.id, it.server.id, id) }

    fun browse(page: Page.Dashboard) = object : Browse {
        override fun catchUp(): Boolean {
            if (page.home.serverAway) return false
            // A sync under way may have asked for the changes before the title was there.
            refresh(page)
            return true
        }
        override suspend fun search(text: String) = ask(page) { flow.sync.search(it.person.id, it.server.id, text) }
        override suspend fun genres() = readCopy(page) { flow.sync.genres(it.person.id, it.server.id) }.orEmpty()
    }

    fun details(page: Page.Dashboard) = object : Details {
        override suspend fun of(id: Long) = readCopy(page) { flow.sync.detail(it.person.id, it.server.id, id) }
        override suspend fun person(id: Long) = readCopy(page) { flow.sync.person(it.person.id, it.server.id, id) }
        override suspend fun fetch(id: Long) = ask(page) { flow.sync.fetchDetail(it.person.id, it.server.id, id) } != null
        override suspend fun fetchPerson(id: Long) = ask(page) { flow.sync.fetchPerson(it.person.id, it.server.id, id) } != null
        override fun play(id: Long, fromStart: Boolean) = flow.player.play(page, id, fromStart)
        override fun ready(id: Long) = flow.player.ready(page, id)
        override suspend fun choose(id: Long, fileId: Long) {
            // A sync can hold the copy for a moment. Closing the panel meanwhile keeps the choice.
            flow.kept {
                readCopy(page) { flow.sync.chooseVersion(it.person.id, it.server.id, id, fileId) }
                page.copyRevision++
            }.join()
        }
    }

    // What the server does not answer is asked for again after the next sync. The page stays as it is.
    private suspend fun <T : Any> ask(page: Page.Dashboard, call: suspend (Home) -> T): T? {
        if (!flow.hasSession || page.home.serverAway) return null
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
            if (navigation.page === page) navigation.page = Page.Storage
            null
        }
    }

    private suspend fun <T> readCopy(page: Page.Dashboard, read: suspend (Home) -> T): T? {
        val home = page.home
        return try {
            read(home)
        } catch (e: CopyStorageException) {
            if (navigation.page === page) {
                handleCopyFailure(page, home.person.id, home.server.id, e.kind) { navigation.page === page }
            }
            null
        }
    }

    private suspend fun run(page: Page.Dashboard, change: PageChange? = null) {
        if (!flow.hasSession) return
        val userId = page.home.person.id
        val expectedServerId = page.home.server.id
        val targetAddress = page.home.server.address
        fun isStillActive(): Boolean =
            navigation.page === page &&
                page.home.person.id == userId &&
                page.home.server.id == expectedServerId

        try {
            // What was just watched shows once the server knows of it.
            flow.player.settled(page.home)
            // Verify server identity before sending saved credentials during foreground refresh.
            if (flow.accounts.read()?.instanceId != expectedServerId) {
                // The server was left meanwhile. Asking it again would bring it back.
                page.empty()
                if (isStillActive()) navigation.page = flow.start()
                return
            }
            val checked = flow.check(targetAddress)
            if (checked.info.instanceId != expectedServerId) {
                // Server at this address was replaced; old accounts and copies are gone.
                page.empty()
            }
            flow.checkVerifiedServer(
                checked,
                expectedServerId,
                targetAddress,
                flow.connect(targetAddress, back = null, offlineCapable = true),
                null,
            )?.let { redirected ->
                if (isStillActive()) navigation.page = redirected
                return
            }
            val savedPeople = flow.accounts.read()?.people.orEmpty().map { it.user }
            flow.people = savedPeople
            if (savedPeople.none { it.id == userId }) {
                page.empty()
                if (isStillActive()) {
                    flow.perform(page, flow.connect(targetAddress, back = null), targetAddress) { flow.resume() }
                }
                return
            }

            // Verify this person's token and refresh their profile metadata.
            val refreshedPerson = flow.accounts.select(userId)
            val activePeople = flow.accounts.read()?.people.orEmpty().map { it.user }
            currentCoroutineContext().ensureActive()
            flow.people = activePeople
            if (isStillActive()) {
                page.home = page.home.copy(person = refreshedPerson.user, people = activePeople, server = flow.server)
            }

            // Verify the destination before sending a write from an offline or long-open page.
            // Never replay it on retry. A missing item also needs a feed refresh (D99).
            if (change != null && isStillActive()) {
                try {
                    flow.player.changing { flow.accounts.change(userId, expectedServerId, change.id, change.kind, change.value) }
                } catch (e: ApiError.Http) {
                    if (e.status != 404) throw e
                    page.changeError = R.string.item_gone
                }
            }

            // Apply incremental updates on IO without blocking personMutex on Dispatchers.Main;
            // surface committed library removals immediately and hand off resets to FirstSync.
            val progressSeq = AtomicLong(0L)
            val resetTriggered = AtomicBoolean(false)
            fun handOff() {
                resetTriggered.set(true)
                throw CancellationException("Copy reset handed off to FirstSync")
            }
            try {
                // Another sync may have met the reset before this one.
                if (flow.sync.state(userId, expectedServerId)?.completed == false) handOff()
                flow.sync.sync(userId) { progress ->
                    if (progress.reset) handOff()
                    // After the last page Home is read below, once.
                    if (!progress.more) return@sync
                    val updated = flow.localHomeAfter(page.read, userId, expectedServerId) ?: return@sync
                    val seq = progressSeq.incrementAndGet()
                    flow.onMain {
                        if (isStillActive() && progressSeq.get() == seq) {
                            page.read = updated
                            page.copyRevision++
                            page.home = page.home.copy(libraries = updated.libraries, rows = updated.rows, copyFailure = null)
                        }
                    }
                }
            } catch (e: CancellationException) {
                if (resetTriggered.get() && currentCoroutineContext().isActive) {
                    progressSeq.incrementAndGet()
                    page.empty()
                    if (isStillActive()) {
                        navigation.page = Page.FirstSync(refreshedPerson, flow.server, initial = null)
                    }
                    return
                }
                throw e
            }
            // A copy that could not be read is read again, whether or not there is news. What is open then is too.
            val updated = flow.localHomeAfter(page.read.takeIf { page.home.copyFailure == null }, userId, expectedServerId)
            val updatedPeople = flow.accounts.read()?.people.orEmpty().map { it.user }
            currentCoroutineContext().ensureActive()
            progressSeq.incrementAndGet()
            flow.people = updatedPeople
            if (isStillActive()) {
                if (updated != null) {
                    page.read = updated
                    page.copyRevision++
                }
                page.synced++
                page.home = page.home.copy(
                    person = refreshedPerson.user,
                    people = updatedPeople,
                    server = flow.server,
                    libraries = updated?.libraries ?: page.home.libraries,
                    rows = updated?.rows ?: page.home.rows,
                    serverAway = false,
                    copyFailure = null,
                )
            }
            flow.tellTvHome(page.home)
            if (change != null) {
                page.refreshedAt = SystemClock.elapsedRealtime()
                return
            }
            // The copy is already on screen. Picking is optional artwork discovery, not a
            // prerequisite for Home; a failed request leaves the last remembered picks intact.
            try {
                flow.sync.refreshPicks(userId, expectedServerId)
                val withPicks = flow.localHomeAfter(page.read, userId, expectedServerId)
                if (withPicks != null && isStillActive()) {
                    page.read = withPicks
                    page.home = page.home.copy(libraries = withPicks.libraries, rows = withPicks.rows)
                }
            } catch (_: ApiError.MissingCall) {
                // Older servers can still draw all four local rows.
            } catch (_: ApiError.InvalidResponse) {
                // The day's candidate set may have changed mid-request. Keep the previous row.
            }
            page.refreshedAt = SystemClock.elapsedRealtime()
        } catch (e: CancellationException) {
            throw e
        } catch (e: SignInStorageUnavailable) {
            if (isStillActive()) navigation.page = Page.Storage
        } catch (e: CopyStorageException) {
            handleCopyFailure(page, userId, expectedServerId, e.kind, ::isStillActive)
        } catch (_: ApiError.SignedOut) {
            page.empty()
            if (isStillActive()) {
                flow.perform(page, flow.connect(targetAddress, back = null), targetAddress) { flow.resume() }
            }
        } catch (_: ApiError.InstanceChanged) {
            page.empty()
            if (isStillActive()) {
                flow.perform(
                    origin = page,
                    retry = flow.connect(targetAddress, back = null),
                    target = targetAddress,
                    previousInstanceId = expectedServerId,
                ) {
                    flow.handleInstanceChanged(targetAddress, expectedServerId, flow.connect(targetAddress, back = null), null)
                }
            }
        } catch (e: ApiError) {
            flow.unusable(e, targetAddress)?.let {
                if (isStillActive()) navigation.page = it
                return
            }
            if (change != null && isStillActive()) {
                page.changeError = when {
                    e.isTemporaryOutage() -> R.string.server_away
                    e is ApiError.PlaybackOnly -> R.string.password_required
                    else -> R.string.server_error
                }
                if (!e.isTemporaryOutage()) return
            }
            if (e is ApiError.NoAnswer) flow.connected = false
            keepUsableCopyOrLeave(page, userId, expectedServerId, targetAddress, e, ::isStillActive)
        }
    }

    private suspend fun handleCopyFailure(
        page: Page.Dashboard,
        userId: Long,
        expectedServerId: String,
        failure: CopyStorageFailure,
        isStillActive: () -> Boolean,
    ) {
        val back = if (flow.people.size > 1) Page.Watching(flow.people, userId) else null
        if (failure == CopyStorageFailure.CORRUPT) {
            page.empty()
            if (isStillActive()) {
                navigation.page = Page.CopyProblem(page.home.person, failure, flow.select(page.home.person, back), back)
            }
            return
        }
        val readable = try {
            val state = flow.sync.state(userId, expectedServerId)
            if (state != null && state.completed) flow.localHome(userId, expectedServerId) else null
        } catch (_: SignInStorageUnavailable) {
            page.empty()
            if (isStillActive()) navigation.page = Page.Storage
            return
        } catch (_: CopyStorageException) {
            null
        }
        if (readable != null) {
            if (isStillActive()) {
                // Re-read a displayed window once after reopening the copy. Do not loop on a
                // persistent error. A successful subsequent sync also advances the revision.
                if (page.home.copyFailure == null) page.copyRevision++
                page.read = readable
                page.home = page.home.copy(libraries = readable.libraries, rows = readable.rows, copyFailure = failure)
            }
        } else {
            page.empty()
            if (isStillActive()) {
                navigation.page = Page.CopyProblem(page.home.person, failure, flow.select(page.home.person, back), back)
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
        val back = if (flow.people.size > 1) Page.Watching(flow.people, userId) else null
        val state = try {
            flow.sync.state(userId, expectedServerId)
        } catch (_: SignInStorageUnavailable) {
            page.empty()
            if (isStillActive()) navigation.page = Page.Storage
            return
        } catch (e: CopyStorageException) {
            handleCopyFailure(page, userId, expectedServerId, e.kind, isStillActive)
            return
        }
        if (state != null && state.completed) {
            val committed = try {
                flow.localHome(userId, expectedServerId)
            } catch (_: SignInStorageUnavailable) {
                page.empty()
                if (isStillActive()) navigation.page = Page.Storage
                return
            } catch (e: CopyStorageException) {
                handleCopyFailure(page, userId, expectedServerId, e.kind, isStillActive)
                return
            }
            if (isStillActive()) {
                page.copyRevision++
                page.read = committed
                page.home = page.home.copy(libraries = committed.libraries, rows = committed.rows, serverAway = true, copyFailure = null)
            }
        } else {
            // The copy was invalidated (e.g. reset) before failing: never keep obsolete libraries on Home.
            page.empty()
            if (isStillActive()) {
                val retry = flow.select(page.home.person, back)
                navigation.page = when (error) {
                    is ApiError.NoAnswer -> Page.Problem(R.string.no_answer, targetAddress, retry, back)
                    is ApiError.TooMany -> Page.Problem(R.string.too_many, "", retry, back)
                    is ApiError.InvalidResponse -> Page.Problem(R.string.invalid_response, "", retry, back)
                    else -> Page.Problem(R.string.server_error, "", retry, back)
                }
            }
        }
    }
}
