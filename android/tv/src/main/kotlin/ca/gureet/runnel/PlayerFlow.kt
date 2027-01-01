// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel

import android.os.SystemClock
import ca.gureet.runnel.core.*
import kotlinx.coroutines.*

/** Opens the player and sees to it that nothing of a visit is lost when it ends, however it ends. */
internal class PlayerFlow(private val flow: SignInFlow, private val makePlayer: () -> TvPlayer) {
    private companion object {
        // What the server still has to hear does not end with the page, or with the activity.
        val reports = Reports(CoroutineScope(SupervisorJob() + Dispatchers.Default))
    }

    private var made: TvPlayer? = null
    /** Made once and kept: loading it takes longer than opening a file. */
    val player get() = made ?: makePlayer().also { made = it }

    /** Waits until the server knows where the last visit ended, or for three seconds. */
    suspend fun settled() {
        withTimeoutOrNull(3_000) { reports.settled() }
    }

    fun play(page: Page.Dashboard, item: Long, fromStart: Boolean) {
        if (flow.page === page) flow.page = Page.Player(page, item, fromStart)
    }

    /** The visit lasts as long as its page. */
    fun start(page: Page.Player) = flow.navigation.attend(page) {
        val home = page.dashboard.home
        val person = PersonPlayServer(flow.accounts, flow.sync, home.person.id, home.server.id)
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
                settled()
                reach()
                return person.detail(id)
            }
        }
        val told = PersonReports(reports, "${home.server.id}/${home.person.id}") {
            withContext(Dispatchers.Main) { reach() }
            person.report(it)
        }
        val playback = Playback(flow.navigation.jobs, player.engine, server, told, SystemClock::elapsedRealtime,
            { flow.settings.watching(home).nextByItself })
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

    fun release() {
        made?.engine?.release()
        made = null
    }
}
