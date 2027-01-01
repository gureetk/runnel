// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel.core

import kotlin.time.TimeSource
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Deferred
import kotlinx.coroutines.async
import kotlinx.coroutines.delay
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock

private fun clock(): () -> Long = TimeSource.Monotonic.markNow().let { start -> { start.elapsedNow().inWholeMilliseconds } }

/** The one stream that the server holds ready for this device (04-api.md, section 7.5). */
class WarmUp(private val now: () -> Long = clock()) {
    /** A ticket is for one file and one way of asking for it. */
    data class Key(val instance: String, val userId: Long, val file: Long, val request: StreamRequest)
    private class Held(val key: Key) {
        val ticket = CompletableDeferred<String?>()
        var until = Long.MAX_VALUE
    }
    private val lock = Mutex()
    private var held: Held? = null
    private var lastAt: Long? = null
    /** Whether the server holds one, or has been asked for it. */
    val asked get() = held != null

    fun forget() {
        held = null
    }

    /** Asks for a ticket and keeps it in place of the one before. Throws what the server answers instead. */
    suspend fun start(key: Key, ask: suspend () -> String?) {
        // One that comes sooner after the last is refused. Waiting here leaves the last one in place meanwhile.
        lastAt?.let { delay(it + APART_MS - now()) }
        val mine = Held(key)
        lock.withLock { held = mine }
        val before = lastAt
        lastAt = now()
        try {
            val ticket = try {
                ask()
            } catch (e: ApiError.Busy) {
                // Nothing was started, so nothing counts. One that is called off on its way does.
                lastAt = before
                throw e
            }
            mine.until = now() + GOOD_MS
            mine.ticket.complete(ticket)
        } finally {
            // Refused or called off. Who waits for it asks without.
            mine.ticket.complete(null)
        }
    }

    /** The ticket for this request, once. One that is still being made is waited for: asking anew would start over. */
    suspend fun claim(key: Key): String? {
        val mine = lock.withLock { held?.takeIf { it.key == key }?.also { held = null } } ?: return null
        return mine.ticket.await()?.takeIf { now() < mine.until }
    }

    // The server holds it for 30 seconds from its answer, which took a moment to get here.
    private companion object { const val GOOD_MS = 28_000L; const val APART_MS = 3_200L }
}

/** Where the fonts of files are kept on the device. A folder is there whole or not at all. */
interface FontStore {
    suspend fun folder(key: String): String?
    /** Keeps what [fetch] writes for each of [names]. False when there is no room for it. */
    suspend fun keep(key: String, names: List<String>, fetch: suspend (name: String, begin: () -> (ByteArray, Int) -> Unit) -> Unit): Boolean
}

/** A file's fonts are fetched once, and kept for as long as the file is the same (D67). */
class Fonts(private val store: FontStore, private val scope: CoroutineScope, private val now: () -> Long = clock()) {
    private val lock = Mutex()
    /** What could not be had is not asked for again at every jump. */
    private val failed = mutableMapOf<String, Long>()
    private val coming = mutableMapOf<String, Deferred<Boolean>>()

    suspend fun of(instance: String, file: MediaFile, wait: Boolean,
        fetch: suspend (idx: Int, begin: () -> (ByteArray, Int) -> Unit) -> Unit): String? {
        val print = file.fingerprint?.ifEmpty { null } ?: return null
        val key = "$instance-${file.id}-$print"
        store.folder(key)?.let { return it }
        val job = lock.withLock {
            if (failed[key]?.let { now() - it < AGAIN_MS } == true) return null
            coming.getOrPut(key) {
                scope.async {
                    try {
                        keep(key, file, fetch).also { if (!it) lock.withLock { failed[key] = now() } }
                    } finally {
                        lock.withLock { coming.remove(key) }
                    }
                }
            }
        }
        return if (wait && job.await()) store.folder(key) else null
    }

    private suspend fun keep(key: String, file: MediaFile, fetch: suspend (Int, () -> (ByteArray, Int) -> Unit) -> Unit): Boolean {
        for (last in listOf(false, true)) try {
            return store.keep(key, file.fonts.map { it.idx.toString() }) { name, begin -> fetch(name.toInt(), begin) }
        } catch (e: ApiError.Busy) {
            // The server reads them out of the file when no playback is starting. Once more, and no more than that.
            if (!last) delay((e.retryAfterSeconds ?: 5) * 1_000)
        } catch (_: ApiError) {
            return false
        }
        return false
    }

    private companion object { const val AGAIN_MS = 300_000L }
}
