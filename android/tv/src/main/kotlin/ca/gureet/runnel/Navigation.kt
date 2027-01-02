// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel

import androidx.compose.runtime.*
import ca.gureet.runnel.core.*
import kotlinx.coroutines.*

/** Home as it was read from the copy, when the copy had seen [changes], and with what was added [since]. */
internal class LocalHome(val libraries: List<LocalLibrary>, val rows: HomeRows, val changes: Long, val since: Long)

internal fun Server.destination() = Destination(info.name, address, info.version, info.instanceId)

internal sealed class Page(val back: Page? = null) {
    data object Choose : Page()
    data object Type : Page(Choose)
    data object Storage : Page()
    class CopyProblem(val user: User, val failure: CopyStorageFailure, val retry: Page, back: Page?) : Page(back)
    class Update(val minimum: String?) : Page()
    class Loading(val address: String, back: Page?, val copyUser: User? = null, val run: suspend () -> Page) : Page(back)
    class Problem(val message: Int, val detail: String, val retry: Page, back: Page?) : Page(back)
    class Pair(val server: Destination, val addingFrom: Page? = null) : Page(addingFrom ?: Choose) {
        var ticket: Pairing? = null
        var deadline = 0L
        var display by mutableStateOf<CodeDisplay?>(null)
    }
    class Approved(val server: Destination, val adding: Boolean, val person: Person) : Page()
    class Password(val pair: Pair, back: Page = pair) : Page(back) {
        var busy by mutableStateOf(false)
        var error by mutableStateOf<Int?>(null)
        var attempt by mutableIntStateOf(0)
    }
    class Manage(val people: List<User>, back: Problem) : Page(back)
    class Removed(val name: String, val next: Page) : Page(next)
    class Watching(val people: List<User>, val last: Long?, val from: Page? = null) : Page(from) {
        var focused = last
    }
    class FirstSync(val person: Person, val server: Destination, initial: SyncProgress? = null) : Page() {
        var progress by mutableStateOf(initial)
    }
    class Dashboard(initialHome: Home, /** What Home shows was read then. */ var read: LocalHome? = null) : Page() {
        var home by mutableStateOf(initialHome)
        var panel by mutableStateOf<PanelItem?>(null)
        /** Counts what changed in the copy. What is drawn from it is read again. */
        var copyRevision by mutableIntStateOf(0)
        /** Counts the syncs that went through, with news or without. What the server did not answer is asked for again. */
        var synced by mutableIntStateOf(0)
        var pendingChanges by mutableIntStateOf(0)
        val changing get() = pendingChanges > 0
        var changeError by mutableStateOf<Int?>(null)
        var syncAttempt by mutableIntStateOf(0)
        /** Kept here so that opening Settings, or a new activity, does not lose the person's place. */
        val place = HomePlace()
        var refreshedAt: Long? = null

        /** Shows nothing of a copy that may be gone. Where it is not, the next refresh reads it again. */
        fun empty() {
            read = null
            home = home.copy(libraries = emptyList(), rows = HomeRows())
        }
    }
    class Settings(val dashboard: Dashboard) : Page(dashboard) {
        var entry by mutableStateOf(SettingsEntry.Person)
        /** The list that an entry's page has opened in its own place. */
        var open by mutableStateOf<SettingsList?>(null)
        /** Whether the focus is in the entry's page, and on which of its items. */
        var inside by mutableStateOf(false)
        var row by mutableIntStateOf(0)
        var prefs by mutableStateOf<TrackPrefs?>(null)
        var savedPrefs: TrackPrefs? = null
        /** How the library's videos are coded, and whether the server can convert any. Empty and null until it has said so. */
        var formats by mutableStateOf<List<LibraryFormat>>(emptyList())
        var encodes by mutableStateOf<Boolean?>(null)
        var saves = 0
        var away by mutableStateOf(false)
        var loading by mutableStateOf(false)
    }
    /** The player, above whatever was open in Home. */
    class Player(val dashboard: Dashboard, val item: Long, val fromStart: Boolean) : Page(dashboard) {
        var playback by mutableStateOf<Playback?>(null)
        /** Another app is in front of it. */
        var behind = false
        val place = PlayerPlace()
    }
    class Licences(back: Page, val heading: String? = null) : Page(back)
    /** Letting another device in with the code that it shows. */
    class Approve(back: Page, val dashboard: Dashboard) : Page(back) {
        var code by mutableStateOf("")
        var error by mutableStateOf<Int?>(null)
        /** Counts the answers that leave the code to be changed, so that each moves the focus. */
        var refused by mutableIntStateOf(0)
        var retry by mutableStateOf(false)
        var device by mutableStateOf<WaitingDevice?>(null)
        var busy by mutableStateOf(false)
        var people by mutableStateOf<List<User>>(emptyList())
        var person by mutableStateOf(dashboard.home.person)
        val keyboard = KeyboardPlace()
    }
}

/** Shown for a moment at the bottom of whatever page is open. */
internal class Toast(val text: Int, vararg val names: String)

/**
 * Which page is open. Everything that leads from one page to another sets [page], and what runs
 * in [jobs] ends when another takes its place. Inside Home, [HomePlace] does the same for its
 * tabs and the pages above them.
 */
internal class Navigation(private val scope: CoroutineScope, first: Page) {
    var prompt by mutableStateOf<Confirmation?>(null)
    var toast by mutableStateOf<Toast?>(null)
    private var current by mutableStateOf(first)
    private var attending: Job? = null

    /** Holds what runs for the open page, and is another one for each page. */
    var jobs = pageScope()
        private set

    var page: Page
        get() = current
        set(value) {
            if (value === current) return
            jobs.cancel()
            jobs = pageScope()
            attending = null
            prompt = null
            current = value
        }

    private fun pageScope() = with(scope.coroutineContext) { CoroutineScope(this + SupervisorJob(this[Job])) }

    /** The work that [page] is there for. A new activity shows the same page, and finds it under way. */
    fun attend(page: Page, work: suspend () -> Unit) {
        if (current !== page || attending?.isActive == true) return
        attending = jobs.launch(start = CoroutineStart.LAZY) { work() }
        attending?.start()
    }
}
