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
            clearPendingRefreshBestEffort(userId)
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
            // Establish durable recovery state before an incremental refresh on a completed copy
            // can receive a reset or instance-change response, so complete storage failure plus
            // process death cannot allow the stale copy to reappear offline.
            val guardRefresh = state.completed && since > 0L
            val wasPendingRefresh = signIns.isPendingRefresh(userId)
            var armedRefresh = false
            var receivedInvalidation = false
            val (sessionInstance, page) = try {
                if (guardRefresh && !wasPendingRefresh) {
                    try {
                        withContext(NonCancellable) {
                            signIns.markPendingRefresh(userId)
                            armedRefresh = true
                        }
                    } catch (_: SignInStorageUnavailable) {
                        throw CopyStorageException(CopyStorageFailure.UNAVAILABLE)
                    }
                    currentCoroutineContext().ensureActive()
                }
                signIns.withToken(userId) { server, token ->
                    val fetched = client.changes(
                        server,
                        token,
                        since,
                        if (since > 0L) state.epoch else null,
                        limit,
                    )
                    if (fetched.reset ||
                        fetched.instanceId != server.info.instanceId ||
                        server.info.instanceId != expectedInstance
                    ) {
                        receivedInvalidation = true
                    }
                    server.info.instanceId to fetched
                }
            } catch (e: CancellationException) {
                if (armedRefresh && !receivedInvalidation) clearPendingRefreshBestEffort(userId)
                throw e
            } catch (e: ApiError.SignedOut) {
                throw e
            } catch (e: Exception) {
                if (armedRefresh && !receivedInvalidation) clearPendingRefreshBestEffort(userId)
                throw e
            }
            pages++
            if (sessionInstance != expectedInstance ||
                page.instanceId != sessionInstance ||
                (state.instanceId.isNotEmpty() && state.instanceId != sessionInstance)
            ) {
                // Feed instance disagrees with the verified authenticated session (Finding 7).
                // Stop immediately, invalidate this copy and drop the stale connection so the
                // caller rechecks /server without credentials instead of reusing old tokens.
                withContext(NonCancellable) {
                    try {
                        copy.reset("")
                        clearPendingRefreshBestEffort(userId)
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
                withContext(NonCancellable) {
                    try {
                        copy.reset(page.instanceId)
                    } catch (e: CopyStorageException) {
                        invalidateAfterFailedResetUnderLock(userId)
                        throw e
                    }
                    clearPendingRefreshBestEffort(userId)
                }
                currentCoroutineContext().ensureActive()
                state = copy.state()
                resets++
                report(SyncProgress(0, null, reset = true))
                continue
            }
            // A clean restart names another epoch but carries the sequence on: never a reset (5).
            if (page.upto == page.since && page.upto < page.latest) {
                if (armedRefresh) clearPendingRefreshBestEffort(userId)
                throw ApiError.InvalidResponse()
            }
            state = try {
                copy.applyPage(page)
            } catch (e: CancellationException) {
                if (armedRefresh) clearPendingRefreshBestEffort(userId)
                throw e
            } catch (e: ApiError.InvalidResponse) {
                if (armedRefresh) clearPendingRefreshBestEffort(userId)
                throw e
            } catch (e: CopyStorageException) {
                if (armedRefresh) clearPendingRefreshBestEffort(userId)
                throw e
            }
            if (armedRefresh || wasPendingRefresh) {
                try {
                    withContext(NonCancellable) {
                        signIns.clearPendingRefresh(userId)
                    }
                } catch (_: SignInStorageUnavailable) {
                    throw CopyStorageException(CopyStorageFailure.UNAVAILABLE)
                }
            }
            report(SyncProgress(state.itemCount, state.totalItems, reset = false))
            if (page.upto == page.latest) return SyncResult(state, pages, resets)
        }
    }

    /**
     * The person's copy state, or null when they have no copy, one of another instance, or a
     * copy whose previous incremental refresh did not finish verification before process death.
     * Never makes a file just to look: a person who never synced leaves nothing behind (5).
     */
    suspend fun state(userId: Long, expectedInstanceId: String? = null): CopyState? = withPersonLock(userId) {
        ensureNotPendingDelete(userId)
        if (signIns.isPendingRefresh(userId)) return@withPersonLock null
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
     * The person's libraries as their copy counts them (4.1), or none when they have no copy,
     * one of another instance, or a copy awaiting online verification after an interrupted refresh.
     */
    suspend fun libraries(userId: Long, expectedInstanceId: String): List<LocalLibrary> =
        withPersonLock(userId) {
            ensureNotPendingDelete(userId)
            if (signIns.isPendingRefresh(userId)) return@withPersonLock emptyList()
            if (!store.exists(userId)) return@withPersonLock emptyList()
            try {
                val copy = openUnderLock(userId)
                if (copy.state().instanceId != expectedInstanceId) emptyList() else copy.libraries()
            } catch (e: CopyStorageException) {
                evictHandleUnderLock(userId)
                throw e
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
                signIns.pendingDeletes() + signIns.pendingRefreshes()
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

    private suspend fun clearPendingRefreshBestEffort(userId: Long) {
        withContext(NonCancellable) {
            try {
                signIns.clearPendingRefresh(userId)
            } catch (_: SignInStorageUnavailable) {
                // Keep the conservative durable marker on disk if sign-in storage cannot be updated.
            }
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
                // Keep the in-memory block (and any pre-request pendingRefresh already on disk)
                // and still try removing the copy file without risking sign-ins.
            }
            closeAndDeleteUnderLock(userId)
        }
    }

    // Caller must hold personMutex(userId). Synchronizes handle close and file deletion so no
    // reader or sync can reopen the copy halfway through removal.
    private suspend fun closeAndDeleteUnderLock(userId: Long): Boolean {
        val copy = guard.withLock {
            phases[userId]?.value = SyncPhase.Idle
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
