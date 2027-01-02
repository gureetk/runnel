// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel

import android.os.SystemClock
import androidx.lifecycle.viewModelScope
import ca.gureet.runnel.core.*
import kotlinx.coroutines.*

private val Home.reporter get() = "${server.id}/${person.id}"

// Long enough for OK after a look at the button. The person may be going on elsewhere meanwhile.
private const val FRESH_MS = 10_000L

/** Opens the player and sees to it that nothing of a visit is lost when it ends, however it ends. */
internal class PlayerFlow(private val flow: SignInFlow, private val makePlayer: () -> TvPlayer, private val marks: Marks) {
    private var made: TvPlayer? = null
    /** Made once and kept: loading it takes longer than opening a file. It loads on a thread of its own. */
    val player get() = made ?: makePlayer().also { made = it }
    /** Android has asked for memory. From then on the engine is loaded when something plays, and not before. */
    private var scarce = false

    /** Waits until the server knows where the last visit ended, or for three seconds. */
    suspend fun settled(home: Home) {
        withTimeoutOrNull(3_000) { flow.reports.settled(home.reporter) }
    }

    private val warmUp = WarmUp()
    private var readying: Job? = null
    /** What the server said of the item that was got ready last, and what was so when it was asked. */
    private class Fetched(val detail: ItemDetail, val whose: String, val at: Long, val after: Pair<Int, Int>)
    private var fetched: Fetched? = null

    private var changes = 0
    private val after get() = changes to flow.reports.moves

    /** Something else than a report changes what the server says of an item. What it said before is out of date. */
    suspend fun <T> changing(change: suspend () -> T): T {
        changes++
        return try {
            change()
        } finally {
            changes++
        }
    }

    /** The details a moment old, once. Null when they could be out of date. */
    private fun fresh(home: Home, id: Long): ItemDetail? = fetched.also { fetched = null }?.takeIf {
        it.detail.id == id && it.whose == home.reporter && it.after == after && !flow.reports.waits(it.whose) && SystemClock.elapsedRealtime() - it.at <= FRESH_MS
    }?.detail

    private fun person(home: Home) = PersonPlayServer(flow.accounts, flow.sync, home.person.id, home.server.id, warmUp, flow.fonts, marks) {
        flow.session.finish(it)
    }

    /** Has the server get ready what Play would start. It makes way for what comes after it. */
    fun ready(page: Page.Dashboard, id: Long) {
        if (flow.page !== page || page.home.serverAway) return
        readying?.cancel()
        warmUp.forget()
        fetched = null
        // By the time of Play it is there.
        if (!scarce) player
        // It goes on while the player opens, which takes it over.
        val person = person(page.home)
        val asking = object : PlayServer by person {
            override suspend fun detail(id: Long): ItemDetail {
                val (at, before) = SystemClock.elapsedRealtime() to after
                return person.detail(id).also { fetched = Fetched(it, page.home.reporter, at, before) }
            }
        }
        readying = flow.viewModelScope.launch { asking.makeReady(id, flow.settings.decoding) }
    }

    fun play(page: Page.Dashboard, item: Long, fromStart: Boolean) {
        // What the server has been asked for is waited for. What it has not would only be in the way now.
        if (!warmUp.asked) readying?.cancel()
        if (flow.page === page) flow.page = Page.Player(page, item, fromStart)
    }

    /** The visit lasts as long as its page. */
    fun start(page: Page.Player) = flow.navigation.attend(page) {
        val home = page.dashboard.home
        val person = person(home)
        // Home may not have reached the server yet, or may have lost it since.
        suspend fun reach() {
            val other = try {
                flow.ensureConnected(home.server, page.dashboard, null, person = home.person.id)
            } catch (_: SignInStorageUnavailable) {
                throw ApiError.SignedOut()
            }
            if (other != null) throw ApiError.InstanceChanged()
        }
        val server = object : PlayServer by person {
            override suspend fun detail(id: Long): ItemDetail {
                // Where the last visit ended has to be in the answer.
                marks.around(Marks.Step.REPORT) { settled(home) }
                marks.around(Marks.Step.SERVER) { reach() }
                return fresh(home, id) ?: person.detail(id)
            }
            override suspend fun chosen(id: Long) = marks.around(Marks.Step.VERSION) { person.chosen(id) }
        }
        val told = PersonReports(flow.reports, home.reporter) {
            withContext(Dispatchers.Main) { reach() }
            person.report(it)
        }
        val playback = Playback(flow.navigation.jobs, player.engine, server, told, SystemClock::elapsedRealtime,
            { flow.settings.watching(home).nextByItself }, flow.settings.decoding)
        page.playback = playback
        try {
            playback.look(flow.settings.watching(home).look)
            playback.open(page.item, page.fromStart)
            if (page.behind) playback.pause(true)
            awaitCancellation()
        } finally {
            playback.close()
        }
    }

    /** Gives back what the engine takes while nothing plays. */
    fun saveMemory() {
        scarce = true
        if (flow.page !is Page.Player) release()
    }

    fun release() {
        made?.engine?.release()
        made = null
    }
}
