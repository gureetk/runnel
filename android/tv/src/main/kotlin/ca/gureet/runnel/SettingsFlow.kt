// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel

import androidx.compose.runtime.*
import androidx.compose.ui.res.stringResource
import ca.gureet.runnel.core.*
import kotlinx.coroutines.delay
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock

private val saving = Mutex()

private fun SignInFlow.loadPrefs(page: Page.Settings) = onPage {
    try {
        val prefs = askFrom(page, page.dashboard) { person, instance -> accounts.prefs(person.id, instance) }
        // What the person has just chosen is newer.
        if (page.prefs == null) page.prefs = prefs
        if (page.savedPrefs == null) page.savedPrefs = prefs
        page.away = false
    } catch (_: ApiError) {
        page.away = true
    }
}

/** Shows the choice at once. It is saved even when the page is left, one after another. */
private fun SignInFlow.choose(page: Page.Settings, prefs: TrackPrefs) {
    page.prefs = prefs
    kept {
        saving.withLock {
            // A newer choice is waiting, and replaces all of this one.
            if (page.prefs != prefs) return@withLock
            try {
                askFrom(page, page.dashboard) { person, instance -> accounts.setPrefs(person.id, instance, prefs) }
                    ?.let { page.savedPrefs = prefs }
            } catch (_: ApiError) {
                if (page.prefs == prefs) page.prefs = page.savedPrefs
                toast = Toast(R.string.languages_unsaved)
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
    SettingsScreen(page, home, flow.settings.colorway, time, engineVersion(), object : SettingsActions {
        override fun switchPerson() { flow.page = Page.Watching(home.people, home.person.id, page) }
        override fun addPerson() { flow.page = flow.addPerson(page) }
        override fun signOut() { flow.prompt = Confirmation.Logout(home.person) }
        override fun retry() { flow.loadPrefs(page) }
        override fun choose(prefs: TrackPrefs) = flow.choose(page, prefs)
        override fun choose(colorway: Colorway) = flow.settings.choose(colorway)
        override fun letIn() { flow.page = Page.Approve(page, page.dashboard) }
        override fun getAgain() { flow.page = flow.getAgain(page) }
        override fun otherServer() = change()
        override fun licences(heading: String?) { flow.page = Page.Licences(page, heading) }
    })
}

private fun ApiError.onCode() = when (this) {
    is ApiError.Expired -> R.string.code_unknown
    is ApiError.TooMany -> R.string.too_many
    is ApiError.PlaybackOnly -> R.string.code_own
    is ApiError.Http -> if (status == 409) R.string.code_used else R.string.server_error
    else -> R.string.code_away
}

/** Another code, or the same one again, can be entered. */
private fun Page.Approve.refuse(e: ApiError) {
    device = null
    error = e.onCode()
    retry = e !is ApiError.Expired && e !is ApiError.PlaybackOnly && (e as? ApiError.Http)?.status != 409
    refused++
}

internal fun SignInFlow.look(page: Page.Approve) {
    if (page.busy) return
    page.busy = true
    page.error = null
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
            page.refuse(e)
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
    kept {
        try {
            askFrom(page, page.dashboard) { person, instance ->
                accounts.approve(person.id, instance, device.code, page.person.id)
            } ?: return@kept
            toast = Toast(R.string.let_in_done, device.name)
            if (this.page === page) page.back?.let { this.page = it }
        } catch (e: ApiError) {
            page.refuse(e)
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
