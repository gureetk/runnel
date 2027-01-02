// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel.core

import kotlin.coroutines.AbstractCoroutineContextElement
import kotlin.coroutines.CoroutineContext
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineDispatcher
import kotlinx.coroutines.CoroutineStart
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.NonCancellable
import kotlinx.coroutines.async
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.currentCoroutineContext
import kotlinx.coroutines.ensureActive
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import kotlinx.coroutines.withContext

/** How far a running sync has come (5): items applied against the total a first page named. [more] says that another page follows. */
data class SyncProgress(val appliedItems: Int, val totalItems: Int?, val reset: Boolean, val more: Boolean = false)

/** What one finished sync did: the copy's state, how many pages and resets it took, and whether any of it changed the copy. */
data class SyncResult(val state: CopyState, val pages: Int, val resets: Int, val news: Boolean = true)

/** What a person's sync is doing, for a screen that watches it. */
sealed interface SyncPhase {
    data object Idle : SyncPhase
    data class Syncing(val progress: SyncProgress) : SyncPhase
    data class Done(val state: CopyState) : SyncPhase
}

/**
 * Keeps each person's local copy in step with the server's change feed (04-api.md, section 5).
 * It runs `/changes` through sign-ins, so a person's token never leaves them, applies every
 * page to the person's copy in one transaction, and never runs two syncs for one person at
 * once. When sign-ins drop a person — sign-out, a revoked token, another instance, leaving —
 * this engine closes what it holds before the copy's files go.
 */
class LibrarySync(
    private val client: RunnelClient,
    private val signIns: SignIns,
    private val store: LocalCopyStore,
    private val ioDispatcher: CoroutineDispatcher = Dispatchers.IO,
) : CopyCleanup {

    init {
        // Sign-ins never take a copy's files on their own: this engine closes what it holds first.
        signIns.coordinate(this)
    }

    // Marks that the current coroutine already holds personMutex(userId), surviving nested withContext.
    private class OwningPersonLock(val userId: Long) : AbstractCoroutineContextElement(Key) {
        companion object Key : CoroutineContext.Key<OwningPersonLock>
    }

    // One short lock for in-memory maps only; never held across SQLite/file I/O or personMutex.
    private val guard = Mutex()
    private val locks = HashMap<Long, Mutex>()
    private val copies = HashMap<Long, LocalCopy>()
    private val running = HashMap<Long, Job>()
    private val phases = HashMap<Long, MutableStateFlow<SyncPhase>>()
    private val pendingDeletes = HashSet<Long>()
    private val changes = HashMap<Long, Long>()

    /**
     * Counts what has changed a person's copy since the app started: what the feed brought, and other
     * picks. Who keeps the number from before a read knows later whether to read again, whoever
     * synced in between, and also when a sync was stopped after a page.
     */
    suspend fun changes(userId: Long): Long = guard.withLock { changes[userId] ?: 0L }

    private suspend fun changed(userId: Long) = guard.withLock { changes[userId] = (changes[userId] ?: 0L) + 1 }

    /** Makes a change of a person's copy and counts it where it is [news]. Who gives up meanwhile stops after both, since the change is there then. */
    private suspend fun <T> counted(userId: Long, news: (T) -> Boolean, change: suspend () -> T): T {
        val made = withContext(NonCancellable) { change().also { if (news(it)) changed(userId) } }
        currentCoroutineContext().ensureActive()
        return made
    }

    /** What a person's sync is doing. */
    suspend fun phase(userId: Long): StateFlow<SyncPhase> = guard.withLock {
        phases.getOrPut(userId) { MutableStateFlow(SyncPhase.Idle) }
    }

    /**
     * Brings the person's copy up to date. Pages are applied in one transaction each, so a
     * cancellation or a failure leaves the copy at its last committed page, and the next sync
     * picks up from there. Progress reports after every page is committed.
     */
    suspend fun sync(
        userId: Long,
        limit: Int = 500,
        onProgress: suspend (SyncProgress) -> Unit = {},
    ): SyncResult = withContext(ioDispatcher) {
        val mutex = personMutex(userId)
        mutex.withLock {
            withContext(OwningPersonLock(userId)) {
                coroutineScope {
                    val phase = guard.withLock {
                        phases.getOrPut(userId) { MutableStateFlow(SyncPhase.Idle) }
                    }
                    // Track a dedicated child Job running strictly on ioDispatcher so remove/removeAll/
                    // rebuild can cancel and join it without waiting for the caller's outer dispatcher.
                    val job = async(ioDispatcher, start = CoroutineStart.LAZY) {
                        try {
                            val result = run(userId, limit, onProgress, phase)
                            phase.value = SyncPhase.Done(result.state)
                            result
                        } catch (e: ApiError.SignedOut) {
                            // Sign-ins decide whose copy goes: a late 401 for a token that a newer login
                            // has replaced must not take the replacement's copy with it.
                            phase.value = SyncPhase.Idle
                            throw e
                        } catch (e: CancellationException) {
                            phase.value = SyncPhase.Idle
                            throw e
                        } catch (e: CopyStorageException) {
                            evictHandleUnderLock(userId)
                            phase.value = SyncPhase.Idle
                            throw e
                        } catch (e: Exception) {
                            phase.value = SyncPhase.Idle
                            throw e
                        }
                    }
                    guard.withLock { running[userId] = job }
                    try {
                        job.start()
                        job.await()
                    } finally {
                        withContext(NonCancellable) {
                            guard.withLock { if (running[userId] === job) running.remove(userId) }
                            job.cancel()
                        }
                    }
                }
            }
        }
    }

    // The loop itself. Holds the person's mutex; pages are the only thing kept between iterations.
    private suspend fun run(
        userId: Long,
        limit: Int,
        onProgress: suspend (SyncProgress) -> Unit,
        phase: MutableStateFlow<SyncPhase>,
    ): SyncResult {
        // Fail before any file is touched when the person cannot sync at all.
        val expectedInstance = signIns.withToken(userId) { server, _ -> server.info.instanceId }
        val copy = openUnderLock(userId)
        var state = copy.state()
        if (state.instanceId.isNotEmpty() && state.instanceId != expectedInstance) {
            // Leftover copy belongs to another server: reset it for this verified session (5).
            try {
                copy.reset(expectedInstance)
            } catch (e: CopyStorageException) {
                invalidateAfterFailedResetUnderLock(userId)
                throw e
            }
            state = copy.state()
        }
        phase.value = SyncPhase.Syncing(SyncProgress(state.itemCount, state.totalItems, false))
        var pages = 0
        var resets = 0
        var news = false
        suspend fun report(progress: SyncProgress) {
            phase.value = SyncPhase.Syncing(progress)
            onProgress(progress)
        }
        while (true) {
            currentCoroutineContext().ensureActive()
            val since = state.seq
            val (sessionInstance, page) = signIns.withToken(userId) { server, token ->
                server.info.instanceId to client.changes(
                    server,
                    token,
                    since,
                    if (since > 0L) state.epoch else null,
                    limit,
                )
            }
            pages++
            if (sessionInstance != expectedInstance ||
                page.instanceId != sessionInstance ||
                (state.instanceId.isNotEmpty() && state.instanceId != sessionInstance)
            ) {
                // Feed instance disagrees with the verified authenticated session.
                // Stop immediately, invalidate this copy and drop the stale connection so the
                // caller rechecks /server without credentials instead of reusing old tokens.
                withContext(NonCancellable) {
                    try {
                        copy.reset("")
                    } catch (_: CopyStorageException) {
                        invalidateAfterFailedResetUnderLock(userId)
                    }
                    signIns.invalidateConnection(sessionInstance)
                }
                throw ApiError.InstanceChanged()
            }
            if (page.reset) {
                // `reset` is the one thing in the feed that says the copy cannot carry on (5).
                if (since == 0L || resets >= 2) throw ApiError.InvalidResponse()
                try {
                    counted(userId, { true }) { copy.reset(page.instanceId) }
                } catch (e: CopyStorageException) {
                    invalidateAfterFailedResetUnderLock(userId)
                    throw e
                }
                state = copy.state()
                resets++
                news = true
                report(SyncProgress(0, null, reset = true))
                continue
            }
            // A clean restart names another epoch but carries the sequence on: never a reset (5).
            if (page.upto == page.since && page.upto < page.latest) throw ApiError.InvalidResponse()
            val applied = counted(userId, { it.news }) { copy.apply(page) }
            state = applied.state
            if (applied.news) news = true
            val last = page.upto == page.latest
            report(SyncProgress(state.itemCount, state.totalItems, reset = false, more = !last))
            if (last) return SyncResult(state, pages, resets, news)
        }
    }

    /**
     * The person's copy state, or null when they have no copy or one of another instance.
     * Never makes a file just to look: a person who never synced leaves nothing behind (5).
     */
    suspend fun state(userId: Long, expectedInstanceId: String? = null): CopyState? = withPersonLock(userId) {
        ensureNotPendingDelete(userId)
        if (!store.exists(userId)) return@withPersonLock null
        try {
            val found = openUnderLock(userId).state()
            if (expectedInstanceId != null && found.instanceId != expectedInstanceId) null else found
        } catch (e: CopyStorageException) {
            evictHandleUnderLock(userId)
            throw e
        }
    }

    /**
     * The person's libraries as their copy counts them (4.1), or none when they have no copy
     * or one of another instance.
     */
    suspend fun libraries(userId: Long, expectedInstanceId: String): List<LocalLibrary> =
        withPersonLock(userId) {
            ensureNotPendingDelete(userId)
            if (!store.exists(userId)) return@withPersonLock emptyList()
            try {
                val copy = openUnderLock(userId)
                if (copy.state().instanceId != expectedInstanceId) emptyList() else copy.libraries()
            } catch (e: CopyStorageException) {
                evictHandleUnderLock(userId)
                throw e
            }
        }

    suspend fun itemPage(userId: Long, instance: String, id: Long): ItemPage? {
        val copy = openCopy(userId)
        return withContext(ioDispatcher) { copy.itemPage(instance, id) }
    }

    /** What the copy keeps of an item's details, or null when it has no such item. */
    suspend fun detail(userId: Long, instance: String, id: Long): KeptDetail? {
        val copy = openCopy(userId)
        return withContext(ioDispatcher) { copy.detail(instance, id) }
    }

    /**
     * Asks the server for an item's details and keeps them with the copy, for the next visit
     * and for when the server is away. It runs beside a sync, so it takes no person lock.
     */
    suspend fun fetchDetail(userId: Long, instance: String, id: Long): ItemDetail {
        val (detail, body) = askDetail(userId, instance, id)
        keepDetail(userId, instance, detail, body)
        return detail
    }

    internal suspend fun askDetail(userId: Long, instance: String, id: Long): Pair<ItemDetail, String> =
        signIns.read(userId, instance) { server, token -> client.detail(server, token, id) }

    internal suspend fun keepDetail(userId: Long, instance: String, detail: ItemDetail, body: String) {
        val copy = openCopy(userId)
        withContext(ioDispatcher) { copy.saveDetail(instance, detail, body) }
    }

    suspend fun chooseVersion(userId: Long, instance: String, id: Long, fileId: Long) {
        val copy = openCopy(userId)
        withContext(ioDispatcher) { copy.chooseVersion(instance, id, fileId) }
    }

    /** A cast or crew member's page as it was last fetched, with today's cards, or null. */
    suspend fun person(userId: Long, instance: String, id: Long): PersonPage? {
        val copy = openCopy(userId)
        return withContext(ioDispatcher) { copy.person(instance, id) }
    }

    suspend fun fetchPerson(userId: Long, instance: String, id: Long) {
        val person = signIns.read(userId, instance) { server, token -> client.person(server, token, id) }
        val copy = openCopy(userId)
        withContext(ioDispatcher) { copy.savePerson(instance, person) }
    }

    private suspend fun openCopy(userId: Long): LocalCopy =
        guard.withLock { copies[userId]?.takeUnless { userId in pendingDeletes } }
            ?: throw CopyStorageException(CopyStorageFailure.UNAVAILABLE)

    // Home already opened this handle. The copy mutex serializes reads with commits and close.
    // Taking personMutex here would wait for the entire sync or the network fetch of picks.
    suspend fun grid(userId: Long, instance: String, query: GridQuery, index: Int = 0, anchor: Long? = null): GridPage {
        val copy = openCopy(userId)
        // Release the copy mutex on IO even if the UI is paused or being torn down.
        return withContext(ioDispatcher) { copy.grid(instance, query, index, anchor) }
    }

    suspend fun genres(userId: Long, instance: String): List<Genre> {
        val copy = openCopy(userId)
        return withContext(ioDispatcher) { copy.genres(instance) }
    }

    /** Asks the server, which also knows other titles than the copy, and draws from the copy. */
    suspend fun search(userId: Long, instance: String, text: String): SearchResults {
        val ids = signIns.read(userId, instance) { server, token -> client.search(server, token, text) }
        val copy = openCopy(userId)
        val cards = withContext(ioDispatcher) { copy.cards(instance, ids) }
        return SearchResults(cards, more = ids.size >= SEARCH_LIMIT, missing = cards.size < ids.size)
    }

    /** Read Home only from this person's matching copy. */
    suspend fun homeRows(userId: Long, expectedInstanceId: String, recentSince: Long): HomeRows =
        fromCopy(userId, expectedInstanceId) { it.homeRows(recentSince) } ?: HomeRows()

    /** What the TV's own home screen is to show for the person. Null while the copy is not whole and cannot say. */
    suspend fun watchNext(userId: Long, expectedInstanceId: String): List<WatchNext>? =
        fromCopy(userId, expectedInstanceId) { copy -> copy.takeIf { it.state().completed }?.watchNext() }

    private suspend fun <T : Any> fromCopy(userId: Long, expectedInstanceId: String, read: suspend (LocalCopy) -> T?): T? =
        withPersonLock(userId) {
            ensureNotPendingDelete(userId)
            if (!store.exists(userId)) return@withPersonLock null
            try {
                val copy = openUnderLock(userId)
                if (copy.state().instanceId != expectedInstanceId) null else read(copy)
            } catch (e: CopyStorageException) {
                evictHandleUnderLock(userId)
                throw e
            }
        }

    /** Get the server's picks independently of drawing Home. Only commit a complete answer. Other picks count as a change. */
    suspend fun refreshPicks(userId: Long, expectedInstanceId: String) = withPersonLock(userId) {
        withContext(OwningPersonLock(userId)) {
            val ids = signIns.withToken(userId) { server, token ->
                if (server.info.instanceId != expectedInstanceId) throw ApiError.InstanceChanged()
                client.homePicks(server, token)
            }
            if (!store.exists(userId)) return@withContext
            val copy = openUnderLock(userId)
            if (copy.state().instanceId == expectedInstanceId) counted(userId, { it }) { copy.savePicks(ids) }
        }
    }

    private suspend fun <T> withPersonLock(userId: Long, block: suspend () -> T): T {
        if (currentCoroutineContext()[OwningPersonLock]?.userId == userId) return block()
        return withContext(ioDispatcher) {
            personMutex(userId).withLock { block() }
        }
    }

    /** Closes the person's open copy, keeping its file for the next sync. */
    suspend fun close(userId: Long): Unit = withPersonLock(userId) {
        evictHandleUnderLock(userId)
    }

    /**
     * Explicitly stops any running sync for [userId], closes their copy handle and deletes only
     * their local copy files so the next sync starts cleanly from zero. Preserves encrypted
     * credentials and every other person's copy.
     */
    suspend fun rebuild(userId: Long) {
        withContext(NonCancellable + ioDispatcher) {
            val ownsLock = currentCoroutineContext()[OwningPersonLock]?.userId == userId
            val removed = if (ownsLock) {
                closeAndDeleteUnderLock(userId)
            } else {
                while (true) {
                    val job = guard.withLock { running[userId] } ?: break
                    stop(job)
                }
                personMutex(userId).withLock {
                    closeAndDeleteUnderLock(userId)
                }
            }
            if (!removed) throw CopyStorageException(CopyStorageFailure.UNAVAILABLE)
        }
    }

    /**
     * Removes abandoned copy files whose person is no longer saved in [signIns] (for example,
     * after a crash between encrypted sign-in removal and copy file deletion), and retries any
     * previously failed deletions. Active and concurrently re-added accounts are preserved.
     */
    suspend fun reconcile(): Boolean = withContext(ioDispatcher) {
        val stored = try {
            store.storedUserIds()
        } catch (e: CancellationException) {
            throw e
        } catch (_: Exception) {
            emptySet()
        }
        val pending = guard.withLock { pendingDeletes.toSet() } + signIns.pendingDeletes()
        val candidates = (stored + pending).sorted()
        var allClean = true
        for (userId in candidates) {
            if (userId !in pending && signIns.hasAccount(userId)) continue
            val clean = personMutex(userId).withLock {
                val isPending = guard.withLock { userId in pendingDeletes } || signIns.isPendingDelete(userId)
                if (!isPending && signIns.hasAccount(userId)) {
                    true
                } else {
                    closeAndDeleteUnderLock(userId)
                }
            }
            if (!clean) allClean = false
        }
        allClean
    }

    /** Ends a person's sync, closes their copy and takes its files away (5). */
    override suspend fun remove(userId: Long, expectedGeneration: Long?) {
        withContext(NonCancellable + ioDispatcher) {
            val ownsLock = currentCoroutineContext()[OwningPersonLock]?.userId == userId
            if (ownsLock) {
                if (expectedGeneration == null || signIns.userGeneration(userId) == expectedGeneration) {
                    closeAndDeleteUnderLock(userId)
                }
            } else {
                while (true) {
                    if (expectedGeneration != null && signIns.userGeneration(userId) != expectedGeneration) {
                        return@withContext
                    }
                    val job = guard.withLock { running[userId] } ?: break
                    stop(job)
                }
                personMutex(userId).withLock {
                    if (expectedGeneration == null || signIns.userGeneration(userId) == expectedGeneration) {
                        closeAndDeleteUnderLock(userId)
                    }
                }
            }
        }
    }

    /** Ends every sync, closes every copy and takes every file away (5). */
    override suspend fun removeAll() {
        withContext(NonCancellable + ioDispatcher) {
            val ownUser = currentCoroutineContext()[OwningPersonLock]?.userId
            while (true) {
                val jobs = guard.withLock { running.filterKeys { it != ownUser }.values.toList() }
                if (jobs.isEmpty()) break
                for (job in jobs) job.cancel()
                for (job in jobs) job.join()
            }
            val knownUsers = guard.withLock { (locks.keys + copies.keys + pendingDeletes).toSet() } +
                signIns.pendingDeletes()
            val diskUsers = try {
                store.storedUserIds()
            } catch (_: Exception) {
                emptySet()
            }
            for (userId in (knownUsers + diskUsers).sorted()) {
                if (userId == ownUser) {
                    closeAndDeleteUnderLock(userId)
                } else {
                    personMutex(userId).withLock {
                        closeAndDeleteUnderLock(userId)
                    }
                }
            }
            try {
                store.removeAll()
            } catch (_: Exception) {
            }
        }
    }

    // Cancellation is checked between pages and inside every request, so a stopped sync leaves
    // its committed pages in place and the mutex free for the next one.
    private suspend fun stop(job: Job) {
        job.cancel()
        job.join()
    }

    // Caller must hold personMutex(userId). Closes the cached handle on IO without deleting files.
    private suspend fun evictHandleUnderLock(userId: Long) {
        withContext(NonCancellable) {
            val copy = guard.withLock { copies.remove(userId) }
            copy?.closeCopy()
        }
    }

    // Caller must hold personMutex(userId). After a server-mandated reset fails to write, ensure
    // the stale completed copy cannot be displayed again, even across recreation and process restart.
    private suspend fun invalidateAfterFailedResetUnderLock(userId: Long) {
        withContext(NonCancellable) {
            guard.withLock { pendingDeletes.add(userId) }
            try {
                signIns.markPendingDelete(userId)
            } catch (_: SignInStorageUnavailable) {
                // Keep the in-memory block and still try removing the copy file without risking sign-ins.
            }
            closeAndDeleteUnderLock(userId)
        }
    }

    // Caller must hold personMutex(userId). Synchronizes handle close and file deletion so no
    // reader or sync can reopen the copy halfway through removal.
    private suspend fun closeAndDeleteUnderLock(userId: Long): Boolean {
        val copy = guard.withLock {
            phases[userId]?.value = SyncPhase.Idle
            changes[userId] = (changes[userId] ?: 0L) + 1
            copies.remove(userId)
        }
        copy?.closeCopy()
        val removed = try {
            store.remove(userId)
        } catch (e: CancellationException) {
            throw e
        } catch (_: Exception) {
            false
        }
        val persisted = if (removed) {
            try {
                signIns.clearPendingDelete(userId)
                true
            } catch (_: SignInStorageUnavailable) {
                false
            }
        } else {
            try {
                signIns.markPendingDelete(userId)
            } catch (_: SignInStorageUnavailable) {
            }
            false
        }
        guard.withLock {
            if (removed && persisted) pendingDeletes.remove(userId) else pendingDeletes.add(userId)
        }
        return removed && persisted
    }

    // Caller must hold personMutex(userId).
    private suspend fun ensureNotPendingDelete(userId: Long) {
        val isPending = guard.withLock { userId in pendingDeletes } || signIns.isPendingDelete(userId)
        if (!isPending) return
        evictHandleUnderLock(userId)
        val removed = try {
            store.remove(userId)
        } catch (e: CancellationException) {
            throw e
        } catch (_: Exception) {
            false
        }
        if (removed) {
            signIns.clearPendingDelete(userId)
            guard.withLock { pendingDeletes.remove(userId) }
        } else {
            try {
                signIns.markPendingDelete(userId)
            } catch (_: SignInStorageUnavailable) {
            }
            guard.withLock { pendingDeletes.add(userId) }
            throw CopyStorageException(CopyStorageFailure.UNAVAILABLE)
        }
    }

    private suspend fun personMutex(userId: Long): Mutex = guard.withLock {
        locks.getOrPut(userId) { Mutex() }
    }

    // Caller must hold personMutex(userId). Never holds guard across SQLite or file I/O.
    private suspend fun openUnderLock(userId: Long): LocalCopy {
        ensureNotPendingDelete(userId)
        guard.withLock { copies[userId] }?.let { return it }
        val created = store.open(userId)
        guard.withLock { copies[userId] = created }
        return created
    }
}
