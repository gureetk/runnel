// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel.core

import kotlin.uuid.Uuid
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Deferred
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.channels.Channel
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch
import kotlinx.coroutines.selects.onTimeout
import kotlinx.coroutines.selects.select
import kotlinx.coroutines.withTimeoutOrNull
import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable

/** What the server is told of a playback (04-api.md, section 7.6). */
@Serializable
data class ProgressReport(
    val session: String,
    val seq: Int,
    @SerialName("item_id") val itemId: Long,
    @SerialName("file_id") val fileId: Long,
    @SerialName("position_ms") val positionMs: Long,
    val state: String,
    val mode: String,
    @SerialName("audio_idx") val audioIdx: Int? = null,
    @SerialName("sub_idx") val subIdx: Int? = null,
    val timings: Timings? = null,
    val stats: Stats? = null,
) {
    @Serializable
    data class Timings(
        @SerialName("pressed_to_loaded_ms") val loaded: Long?,
        @SerialName("pressed_to_playing_ms") val playing: Long?,
    )

    @Serializable
    data class Stats(
        val decoder: String?, val hardware: Boolean,
        @SerialName("dropped_frames") val dropped: Long,
        /** Whether a transcode had been started ahead of Play. */
        val warmed: Boolean = false,
    ) {
        constructor(engine: EngineStats, warmed: Boolean) : this(engine.decoder, engine.hardware, engine.dropped, warmed)
    }
}

/**
 * Sends reports one after another, of every visit to the player, and outlives them all. A stop or
 * a pause is what the saved position hangs on. One that gets no answer is held and sent again for
 * a while, under its own number, after what gets through before it, and never after something
 * newer about the same item.
 */
@OptIn(ExperimentalCoroutinesApi::class)
class Reports(scope: CoroutineScope) {
    internal class Entry(val person: String, val report: ProgressReport, val stats: Deferred<EngineStats>?, val warmed: Boolean,
        val send: suspend (ProgressReport) -> Unit) {
        val about get() = person to report.itemId
    }
    private val queue = Channel<Entry>(Channel.UNLIMITED)
    private val choices = Channel<suspend () -> Unit>(Channel.UNLIMITED)
    private val now = Channel<Unit>(Channel.CONFLATED)
    private val held = LinkedHashMap<Pair<String, Long>, Entry>()
    private val waiting = MutableStateFlow(emptyMap<String, Int>())
    private val moved = MutableStateFlow(0)
    /**
     * Another number each time a report or a choice is made, and each time one has been heard or given up.
     * What was asked of the server under the same one, while nobody [waits], is not older than any of them.
     */
    val moves get() = moved.value

    fun waits(person: String) = (waiting.value[person] ?: 0) != 0

    init {
        scope.launch {
            var tries = 0
            while (true) {
                val entry = select {
                    queue.onReceive { it }
                    now.onReceive {
                        tries = -1
                        null
                    }
                    if (held.isNotEmpty()) onTimeout(RETRY_AFTER_MS[tries]) { null }
                }
                if (entry != null) {
                    tries = 0
                    if (held.remove(entry.about) != null) wait(entry, -1)
                    val stats = entry.stats?.let { withTimeoutOrNull(2_000) { it.await() } }
                    val report = if (stats == null) entry.report else entry.report.copy(stats = ProgressReport.Stats(stats, entry.warmed))
                    // A report of steady playing is made up for by the next. Ten seconds later there is one.
                    if (deliver(Entry(entry.person, report, null, entry.warmed, entry.send), hold = report.state != PLAYING)) sendHeld()
                } else if (sendHeld()) tries = 0
                else if (++tries == RETRY_AFTER_MS.size) {
                    held.values.forEach { wait(it, -1) }
                    held.clear()
                    tries = 0
                }
            }
        }
        scope.launch {
            for (choice in choices) try {
                choice()
            } catch (_: ApiError) {
                // The tracks play as chosen. Only another season, and the next visit, do not know of it.
            } finally {
                moved.update { it + 1 }
            }
        }
    }

    /** True when the server was there. What it refuses is not sent again. */
    private suspend fun deliver(entry: Entry, hold: Boolean): Boolean {
        val away = try {
            entry.send(entry.report)
            false
        } catch (e: ApiError) {
            e is ApiError.NoAnswer || e is ApiError.Http && e.status in 500..599
        }
        if (away && hold) held[entry.about] = entry
        else {
            held.remove(entry.about)
            wait(entry, -1)
        }
        return !away
    }

    /** One person's server that is away keeps nobody else's from hearing. */
    private suspend fun sendHeld(): Boolean =
        held.values.groupBy { it.person }.values.map { theirs -> theirs.all { deliver(it, hold = true) } }.all { it }

    private fun wait(entry: Entry, more: Int) {
        moved.update { it + 1 }
        waiting.update { it + (entry.person to (it[entry.person] ?: 0) + more) }
    }

    internal fun add(entry: Entry) {
        wait(entry, 1)
        queue.trySend(entry)
    }

    internal fun keep(choice: suspend () -> Unit) {
        moved.update { it + 1 }
        choices.trySend(choice)
    }

    /** Returns once the server has had all of a person's, or it has been given up. What is held is tried at once. */
    suspend fun settled(person: String) {
        now.trySend(Unit)
        waiting.first { (it[person] ?: 0) == 0 }
    }

    internal companion object {
        const val PLAYING = "playing"
        const val PAUSED = "paused"
        const val STOPPED = "stopped"
        // The server closes a session that says nothing for five minutes, at its last report.
        const val CLOSED_AFTER_MS = 300_000L
        private val RETRY_AFTER_MS = listOf(1_000L, 2_000L, 5_000L, 10_000L, 30_000L, 60_000L, 120_000L)
    }
}

/** What one visit has to tell. [person] is nobody else's, on any server. [send] throws [ApiError]. */
class PersonReports(private val reports: Reports, private val person: String, private val send: suspend (ProgressReport) -> Unit) {
    internal fun add(report: ProgressReport, stats: Deferred<EngineStats>? = null, warmed: Boolean = false) =
        reports.add(Reports.Entry(person, report, stats, warmed, send))

    /** A choice of tracks is saved in its turn, also when the person leaves at once. */
    internal fun keep(choice: suspend () -> Unit) = reports.keep(choice)
}

/**
 * The reports of one playback, in the order of D64: none before the player has reached the
 * place it starts from, each with its number, one at once on a pause, a seek and the stop, and
 * one every ten seconds while it plays.
 */
internal class Reporter(
    private val reports: PersonReports, private val clock: () -> Long,
    private val now: () -> ProgressReport,
) {
    /** Ties a stream to the reports of what it plays. */
    val session = Uuid.random().toString()
    private var warmed = false
    private var seq = 0
    private var last = 0L
    private var silent = false
    private var ended = false
    val begun get() = seq > 0

    private fun report(state: String, timings: ProgressReport.Timings? = null, stats: Deferred<EngineStats>? = null) {
        last = clock()
        silent = state == Reports.PAUSED
        reports.add(now().copy(session = session, seq = ++seq, state = state, timings = timings), stats, warmed)
    }

    private fun steady(paused: Boolean) = if (paused) Reports.PAUSED else Reports.PLAYING

    fun begin(paused: Boolean, timings: ProgressReport.Timings, stats: Deferred<EngineStats>, warmed: Boolean) {
        this.warmed = warmed
        if (!begun && !ended) report(steady(paused), timings, stats)
    }

    fun change(paused: Boolean) {
        if (begun && !ended) report(steady(paused))
    }

    fun tick(paused: Boolean) {
        if (begun && !ended && !paused && clock() - last >= EVERY_MS) report(Reports.PLAYING)
    }

    fun stop(stats: Deferred<EngineStats>) {
        // The server has closed a playback that was paused for so long, and the person may have gone
        // on with the item elsewhere since. A stop from here would take them back.
        if (begun && !ended && !(silent && clock() - last > Reports.CLOSED_AFTER_MS)) report(Reports.STOPPED, stats = stats)
        ended = true
    }

    private companion object { const val EVERY_MS = 10_000L }
}
