// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel.core

import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Deferred
import kotlinx.coroutines.channels.Channel
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch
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
        constructor(engine: EngineStats) : this(engine.decoder, engine.hardware, engine.dropped)
    }
}

/**
 * Sends reports one after another, and outlives the player's page. A report that gets no
 * answer makes way for a newer one. The last one is what the saved position hangs on, so it is
 * sent again for a while, under its own number.
 */
class Reports(scope: CoroutineScope, private val send: suspend (ProgressReport) -> Unit) {
    private class Entry(val report: ProgressReport, val stats: Deferred<EngineStats>?)
    private val queue = Channel<Entry>(Channel.UNLIMITED)
    private val choices = Channel<suspend () -> Unit>(Channel.UNLIMITED)
    private val waiting = MutableStateFlow(0)

    init {
        scope.launch {
            for (entry in queue) {
                val stats = entry.stats?.let { withTimeoutOrNull(2_000) { it.await() } }
                deliver(if (stats == null) entry.report else entry.report.copy(stats = ProgressReport.Stats(stats)))
                waiting.update { it - 1 }
            }
        }
        scope.launch {
            for (choice in choices) try {
                choice()
            } catch (_: ApiError) {
                // The tracks play as chosen. Only the next visit does not know of it.
            }
        }
    }

    private suspend fun deliver(report: ProgressReport) {
        for (pause in RETRY_AFTER_MS + null) {
            try {
                return send(report)
            } catch (e: ApiError) {
                val away = e is ApiError.NoAnswer || e is ApiError.Http && e.status in 500..599
                // A report of steady playing is made up for by the next. Ten seconds later there is one.
                if (!away || waiting.value > 1 || report.state == PLAYING || pause == null) return
            }
            // A newer one does not wait behind this one.
            if (withTimeoutOrNull(pause) { waiting.first { it > 1 } } != null) return
        }
    }

    internal fun add(report: ProgressReport, stats: Deferred<EngineStats>? = null) {
        waiting.update { it + 1 }
        queue.trySend(Entry(report, stats))
    }

    /** A choice of tracks is saved in its turn, also when the person leaves at once. */
    internal fun keep(choice: suspend () -> Unit) {
        choices.trySend(choice)
    }

    /** Returns once the server has had everything, or it has been given up. */
    suspend fun settled() {
        waiting.first { it == 0 }
    }

    /** No more will come. What is on its way is still sent. */
    fun close() {
        queue.close()
        choices.close()
    }

    internal companion object {
        const val PLAYING = "playing"
        const val PAUSED = "paused"
        const val STOPPED = "stopped"
        // The server closes a session that says nothing for five minutes, at its last report.
        private val RETRY_AFTER_MS = listOf<Long?>(1_000, 2_000, 5_000, 10_000, 30_000, 60_000, 120_000)
    }
}

/**
 * The reports of one playback, in the order of D64: none before the player has reached the
 * place it starts from, each with its number, one at once on a pause, a seek and the stop, and
 * one every ten seconds while it plays.
 */
internal class Reporter(
    private val reports: Reports, private val session: String, private val clock: () -> Long,
    private val now: () -> ProgressReport,
) {
    private var seq = 0
    private var last = 0L
    private var ended = false
    val begun get() = seq > 0

    private fun report(state: String, timings: ProgressReport.Timings? = null, stats: Deferred<EngineStats>? = null) {
        last = clock()
        reports.add(now().copy(session = session, seq = ++seq, state = state, timings = timings), stats)
    }

    private fun steady(paused: Boolean) = if (paused) Reports.PAUSED else Reports.PLAYING

    fun begin(paused: Boolean, timings: ProgressReport.Timings, stats: Deferred<EngineStats>) {
        if (!begun && !ended) report(steady(paused), timings, stats)
    }

    fun change(paused: Boolean) {
        if (begun && !ended) report(steady(paused))
    }

    fun tick(paused: Boolean) {
        if (begun && !ended && !paused && clock() - last >= EVERY_MS) report(Reports.PLAYING)
    }

    fun stop(stats: Deferred<EngineStats>) {
        if (begun && !ended) report(Reports.STOPPED, stats = stats)
        ended = true
    }

    private companion object { const val EVERY_MS = 10_000L }
}
