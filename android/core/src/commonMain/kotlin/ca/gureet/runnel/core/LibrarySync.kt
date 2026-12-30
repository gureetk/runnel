// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel.core

import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.Job
import kotlinx.coroutines.NonCancellable
import kotlinx.coroutines.currentCoroutineContext
import kotlinx.coroutines.job
import kotlinx.coroutines.ensureActive
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import kotlinx.coroutines.withContext

/** How far a running sync has come (5): items applied against the total a first page named. */
data class SyncProgress(val appliedItems: Int, val totalItems: Int?, val reset: Boolean)

/** What one finished sync did: the copy's state, and how many pages and resets it took. */
data class SyncResult(val state: CopyState, val pages: Int, val resets: Int)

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
) : CopyCleanup {

    init {
        // Sign-ins never take a copy's files on their own: this engine closes what it holds first.
        signIns.coordinate(this)
    }

    // One short lock for the maps; a person's work holds their own mutex, never this one.
    private val guard = Mutex()
    private val locks = HashMap<Long, Mutex>()
    private val copies = HashMap<Long, LocalCopy>()
    private val running = HashMap<Long, Job>()
    private val phases = HashMap<Long, MutableStateFlow<SyncPhase>>()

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
    ): SyncResult {
        val mutex = personMutex(userId)
        return mutex.withLock {
            val job = currentCoroutineContext().job
            guard.withLock { running[userId] = job }
            val phase = guard.withLock { phases.getOrPut(userId) { MutableStateFlow(SyncPhase.Idle) } }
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
            } catch (e: Exception) {
                phase.value = SyncPhase.Idle
                throw e
            } finally {
                // A cancelled sync still leaves its post taken down.
                withContext(NonCancellable) {
                    guard.withLock { if (running[userId] === job) running.remove(userId) }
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
        var instance = signIns.withToken(userId) { server, _ -> server.info.instanceId }
        val copy = open(userId)
        var state = copy.state()
        if (state.instanceId.isNotEmpty() && state.instanceId != instance) {
            // The copy belongs to another server: its rows are not ours to keep (5).
            copy.reset(instance)
            state = copy.state()
        }
        phase.value = SyncPhase.Syncing(SyncProgress(state.itemCount, state.totalItems, false))
        var pages = 0
        var resets = 0
        suspend fun report(progress: SyncProgress) {
            phase.value = SyncPhase.Syncing(progress)
            onProgress(progress)
        }
        while (true) {
            currentCoroutineContext().ensureActive()
            val since = state.seq
            val page = signIns.withToken(userId) { server, token ->
                client.changes(server, token, since, if (since > 0L) state.epoch else null, limit)
            }
            pages++
            if (page.instanceId != state.instanceId && state.instanceId.isNotEmpty()) {
                // Another instance answered. At `since` 0 the copy has just been pointed at
                // one and cannot be started again; bounded, or it never ends (5).
                if (since == 0L || resets >= 2) throw ApiError.InvalidResponse()
                copy.reset(page.instanceId)
                state = copy.state()
                resets++
                continue
            }
            if (page.reset) {
                // `reset` is the one thing in the feed that says the copy cannot carry on (5).
                if (since == 0L || resets >= 2) throw ApiError.InvalidResponse()
                copy.reset(page.instanceId)
                state = copy.state()
                resets++
                report(SyncProgress(0, null, reset = true))
                continue
            }
            // A clean restart names another epoch but carries the sequence on: never a reset (5).
            if (page.upto == page.since && page.upto < page.latest) throw ApiError.InvalidResponse()
            state = copy.applyPage(page)
            report(SyncProgress(state.itemCount, state.totalItems, reset = false))
            if (page.upto == page.latest) return SyncResult(state, pages, resets)
        }
    }

    /**
     * The person's copy state, or null when they have no copy or one of another instance.
     * Never makes a file just to look: a person who never synced leaves nothing behind (5).
     */
    suspend fun state(userId: Long, expectedInstanceId: String? = null): CopyState? = personMutex(userId).withLock {
        if (!store.exists(userId)) return@withLock null
        val found = open(userId).state()
        if (expectedInstanceId != null && found.instanceId != expectedInstanceId) null else found
    }

    /**
     * The person's libraries as their copy counts them (4.1), or none when they have no copy
     * or one of another instance.
     */
    suspend fun libraries(userId: Long, expectedInstanceId: String): List<LocalLibrary> =
        personMutex(userId).withLock {
            if (!store.exists(userId)) return@withLock emptyList()
            val copy = open(userId)
            if (copy.state().instanceId != expectedInstanceId) emptyList() else copy.libraries()
        }

    /** Closes the person's open copy, keeping its file for the next sync. */
    suspend fun close(userId: Long): Unit = personMutex(userId).withLock {
        guard.withLock { copies.remove(userId) }?.close()
    }

    /** Ends a person's sync, closes their copy and takes its files away (5). */
    override suspend fun remove(userId: Long) {
        val job = guard.withLock { running[userId] }
        if (job != null && job === currentCoroutineContext()[Job]) {
            // This very sync is between pages: its handle is free, and it will not touch the
            // copy again — a removal from the sync itself only happens as it gives up.
            takeOwn(userId)
        } else {
            if (job != null) stop(job)
            personMutex(userId).withLock {
                guard.withLock { copies.remove(userId) }?.close()
            }
        }
        store.remove(userId)
    }

    /** Ends every sync, closes every copy and takes every file away (5). */
    override suspend fun removeAll() {
        val self = currentCoroutineContext()[Job]
        val jobs = guard.withLock { running.toMap() }
        for ((_, job) in jobs) if (job !== self) stop(job)
        // A reader holds a person's mutex: take each one before closing that person's copy.
        val users = guard.withLock { (locks.keys + copies.keys).toList() }
        for (userId in users) {
            if (jobs[userId] !== self) {
                personMutex(userId).withLock {
                    guard.withLock { copies.remove(userId) }?.close()
                }
            }
        }
        // Whatever is still open belongs to this coroutine's own sync, which is giving up.
        guard.withLock {
            for (copy in copies.values) copy.close()
            copies.clear()
        }
        store.removeAll()
    }

    // Cancellation is checked between pages and inside every request, so a stopped sync leaves
    // its committed pages in place and the mutex free for the next one.
    private suspend fun stop(job: Job) {
        job.cancel()
        job.join()
    }

    // Called from the sync itself, which holds the person's mutex and sits between pages.
    private suspend fun takeOwn(userId: Long) {
        guard.withLock { copies.remove(userId) }?.close()
    }

    private suspend fun personMutex(userId: Long): Mutex = guard.withLock {
        locks.getOrPut(userId) { Mutex() }
    }

    private suspend fun open(userId: Long): LocalCopy = guard.withLock {
        copies.getOrPut(userId) { store.open(userId) }
    }
}
