// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel

import androidx.compose.runtime.*
import androidx.compose.ui.res.stringResource
import ca.gureet.runnel.core.*
import kotlinx.coroutines.delay
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock

private val saving = Mutex()

/**
 * A call as [dashboard]'s person from a page above it. Null means that the page is being left:
 * what ended the sign-in or changed the server is found again, and handled, by Home's own refresh.
 */
private suspend fun <T : Any> SignInFlow.askFrom(origin: Page, dashboard: Page.Dashboard, call: suspend (User, String) -> T): T? {
    val home = dashboard.home
    val next = try {
        ensureConnected(home.server, connect(home.server.address, back = null), null, person = home.person.id)
            ?: return call(home.person, home.server.id)
    } catch (_: ApiError.SignedOut) {
        dashboard
    } catch (_: ApiError.InstanceChanged) {
        dashboard
    } catch (_: SignInStorageUnavailable) {
        Page.Storage
    } catch (e: ApiError.AppTooOld) {
        Page.Update(e.minimum)
    }
    if (page === origin) {
        page = next
        if (next === dashboard) dashboard.syncAttempt++
    }
    return null
}

/** Nothing is dropped until the server has answered, so that a server that is away costs nobody their library. */
internal fun SignInFlow.getAgain(settings: Page.Settings): Page.Loading {
    val home = settings.dashboard.home
    return Page.Loading(home.server.address, settings, copyUser = home.person) {
        ensureConnected(home.server, getAgain(settings), settings, again = true)?.let { return@Loading it }
        val person = accounts.select(home.person.id)
        // From here the copy is going, and there is nothing to go back to.
        Page.Loading(home.server.address, null, copyUser = home.person) {
            sync.rebuild(person.user.id)
            openHomeOrSync(person)
        }
    }
}

private fun SignInFlow.loadPrefs(page: Page.Settings) {
    if (page.loading) return
    page.loading = true
    onPage {
        try {
            // What was chosen before this page opened may still be on its way to the server.
            val prefs = saving.withLock {
                askFrom(page, page.dashboard) { person, instance -> accounts.prefs(person.id, instance) }
            } ?: return@onPage
            page.savedPrefs = prefs
            page.prefs = prefs
            page.away = false
        } catch (_: ApiError) {
            page.away = true
        } finally {
            page.loading = false
        }
    }
}

/**
 * Shows the choice at once. It is saved even when the page is left, one after another, and each
 * changes only what was chosen: the rest is as the server has it, also from another device.
 */
private fun SignInFlow.choose(page: Page.Settings, change: (TrackPrefs) -> TrackPrefs) {
    page.prefs = page.prefs?.let(change) ?: return
    page.saves++
    kept {
        saving.withLock {
            try {
                askFrom(page, page.dashboard) { person, instance ->
                    val now = accounts.prefs(person.id, instance)
                    change(now).also { if (it != now) player.changing { accounts.setPrefs(person.id, instance, it) } }
                }?.let { page.savedPrefs = it }
            } catch (_: ApiError) {
                toast = Toast(R.string.languages_unsaved)
            } finally {
                // While another choice waits, the page shows that one.
                if (--page.saves == 0) page.prefs = page.savedPrefs
            }
        }
    }
}

@Composable
internal fun SettingsRoute(flow: SignInFlow, page: Page.Settings, change: () -> Unit) {
    val home = page.dashboard.home
    var time by remember { mutableStateOf<Double?>(null) }
    LaunchedEffect(page) { if (page.prefs == null) flow.loadPrefs(page) }
    LaunchedEffect(page.entry) {
        if (page.entry != SettingsEntry.Server || time != null) return@LaunchedEffect
        // Passing over the entry asks nothing.
        delay(300)
        time = try {
            responseTime { TvAccounts.client.check(home.server.address, home.server.id) }
        } catch (_: ApiError) {
            null
        }
    }
    LaunchedEffect(page.entry) {
        if (page.entry != SettingsEntry.Playback || page.formats.isNotEmpty()) return@LaunchedEffect
        delay(300)
        try {
            flow.askFrom(page, page.dashboard) { person, instance ->
                page.encodes = flow.accounts.encoders(person.id, instance).video.isNotEmpty()
                page.formats = flow.accounts.formats(person.id, instance)
            }
        } catch (_: ApiError) {
            // The usual formats are there without it.
        }
    }
    SettingsScreen(page, home, flow.settings.colorway, time, engineVersion(), object : SettingsActions {
        override fun switchPerson() { flow.page = Page.Watching(home.people, home.person.id, page) }
        override fun addPerson() { flow.page = flow.addPerson(page) }
        override fun signOut() { flow.prompt = Confirmation.Logout(home.person) }
        override fun retry() { flow.loadPrefs(page) }
        override fun choose(change: (TrackPrefs) -> TrackPrefs) = flow.choose(page, change)
        override fun choose(colorway: Colorway) = flow.settings.choose(colorway)
        override fun choose(watching: Watching) = flow.settings.choose(home, watching)
        override fun choose(format: FormatSwitch, asItIs: Boolean) = flow.settings.choose(format, asItIs)
        override fun letIn() { flow.page = Page.Approve(page, page.dashboard) }
        override fun getAgain() { flow.prompt = Confirmation.GetAgain(page) }
        override fun otherServer() = change()
        override fun licences(heading: String?) { flow.page = Page.Licences(page, heading) }
    }, flow.settings.watching(home), flow.settings.decoding)
}

private fun ApiError.onCode() = when (this) {
    is ApiError.Expired -> R.string.code_unknown
    is ApiError.TooMany -> R.string.too_many
    is ApiError.PlaybackOnly -> R.string.code_own
    is ApiError.Http -> if (status == 409) R.string.code_used else R.string.server_error
    else -> R.string.code_away
}

/** Another code, or the same one again, can be entered. */
private fun SignInFlow.refuse(page: Page.Approve, e: ApiError) = with(page) {
    val name = device?.name
    // Nobody is there to read the page's own line any more.
    if (name != null && this@refuse.page !== page) toast = Toast(R.string.let_in_failed, name)
    device = null
    error = e.onCode()
    retry = e !is ApiError.Expired && e !is ApiError.PlaybackOnly && (e as? ApiError.Http)?.status != 409
    refused++
}

internal fun SignInFlow.look(page: Page.Approve) {
    if (page.busy) return
    page.busy = true
    page.error = null
    // A choice of person was for the device before.
    page.person = page.dashboard.home.person
    onPage {
        try {
            val device = askFrom(page, page.dashboard) { person, instance ->
                accounts.waiting(person.id, instance, page.code)
            } ?: return@onPage
            page.people = try {
                askFrom(page, page.dashboard) { person, instance -> accounts.users(person.id, instance) }
                    ?: return@onPage
            } catch (_: ApiError) {
                emptyList() // They can still let it in as themselves.
            }
            page.device = device
        } catch (e: ApiError) {
            refuse(page, e)
        } finally {
            page.busy = false
        }
    }
}

/** The device is let in even when the page is left while the server answers. */
internal fun SignInFlow.approve(page: Page.Approve) {
    val device = page.device ?: return
    if (page.busy) return
    page.busy = true
    val person = page.person
    val home = page.dashboard.home
    kept {
        try {
            askFrom(page, page.dashboard) { own, instance ->
                accounts.approve(own.id, instance, device.code, person.id)
            } ?: return@kept
            toast = if (person.id == home.person.id) Toast(R.string.let_in_done, device.name)
                else Toast(R.string.let_in_done_as, device.name, person.name)
            // The panel would stand before the toast.
            if (this.page === page) page.dashboard.panel = null
            if (this.page === page) page.back?.let { this.page = it }
        } catch (e: ApiError) {
            refuse(page, e)
        } finally {
            page.busy = false
        }
    }
}

@Composable
internal fun ApproveRoute(flow: SignInFlow, page: Page.Approve) {
    ApproveScreen(page, { flow.look(page) }, { flow.approve(page) }) { page.back?.let { flow.page = it } }
}

/** The name of a language as the person reads it, or what stands for none. */
@Composable
internal fun languageOrDefault(code: String?) = language(code) ?: code?.ifEmpty { null } ?: stringResource(R.string.file_default)
