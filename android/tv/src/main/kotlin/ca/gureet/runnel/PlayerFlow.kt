// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel

import android.os.SystemClock
import androidx.lifecycle.viewModelScope
import ca.gureet.runnel.core.*
import kotlinx.coroutines.*

private val Home.reporter get() = "${server.id}/${person.id}"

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

    private fun person(home: Home) = PersonPlayServer(flow.accounts, flow.sync, home.person.id, home.server.id, warmUp, flow.fonts, marks)

    /** Has the server get ready what Play would start. It makes way for what comes after it. */
    fun ready(page: Page.Dashboard, id: Long) {
        if (flow.page !== page || page.home.serverAway) return
        readying?.cancel()
        warmUp.forget()
        // By the time of Play it is there.
        if (!scarce) player
        // It goes on while the player opens, which takes it over.
        readying = flow.viewModelScope.launch { person(page.home).makeReady(id, flow.settings.decoding) }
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
                return person.detail(id)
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
