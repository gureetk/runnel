// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel

import androidx.compose.runtime.*
import ca.gureet.runnel.core.*
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.currentCoroutineContext
import kotlinx.coroutines.ensureActive

internal fun Server.destination() = Destination(info.name, address, info.version, info.instanceId)

internal sealed class Page(val back: Page? = null) {
    data object Choose : Page()
    data object Type : Page(Choose)
    data object Storage : Page()
    class Update(val minimum: String?) : Page()
    class Loading(val address: String, back: Page?, val run: suspend () -> Page) : Page(back)
    class Problem(val message: Int, val detail: String, val retry: Page, back: Page?) : Page(back)
    class Pair(val server: Destination, val addingFrom: Page? = null) : Page(addingFrom ?: Choose) {
        var ticket: Pairing? = null
        var deadline = 0L
        var approved: Person? = null
        var display by mutableStateOf<CodeDisplay?>(null)
    }
    class Password(val pair: Pair) : Page(pair)
    class Watching(val people: List<User>, val last: Long?, val from: Dashboard? = null) : Page(from) {
        var focused = last
    }
    class Dashboard(val home: Home) : Page() {
        var panel by mutableStateOf<PanelItem?>(null)
    }
    class ServerDetails(val dashboard: Dashboard) : Page(dashboard)
}

/** Only a Loading page runs its operation. Leaving the page cancels the operation. */
internal class SignInFlow(private val open: suspend (Boolean) -> SignIns) {
    lateinit var accounts: SignIns
        private set
    lateinit var server: Destination
        private set
    var page by mutableStateOf<Page>(start())
    var address = ""
    var hasAccounts = false
        private set
    private var connected = false

    fun start(erase: Boolean = false) = Page.Loading("", null) {
        connected = false
        accounts = try {
            open(erase)
        } catch (e: CancellationException) {
            throw e
        } catch (_: Exception) {
            return@Loading Page.Storage
        }
        val saved = accounts.read()
        hasAccounts = !saved?.people.isNullOrEmpty()
        if (saved == null) Page.Choose else connect(saved.address, back = null)
    }

    fun connect(input: String, id: String? = null, back: Page? = Page.Choose): Page.Loading =
        Page.Loading(input, back) {
            connected = false
            val checked = accounts.connect(input, id)
            server = checked.destination()
            connected = true
            if (!checked.info.setupDone) Page.Problem(R.string.setup_needed, server.address, connect(input, id, back), back)
            else resume()
        }

    private suspend fun resume(): Page {
        val people = accounts.read()?.people.orEmpty().map { it.user }
        hasAccounts = people.isNotEmpty()
        return when (people.size) {
            0 -> Page.Pair(server)
            1 -> select(people.single())
            else -> Page.Watching(people, accounts.lastUserId() ?: people.first().id)
        }
    }

    fun select(user: User, back: Page? = null) = Page.Loading(server.address, back) {
        home(accounts.select(user.id))
    }

    fun home(person: Person) = Page.Loading(server.address, null) {
        hasAccounts = true
        val libraries = accounts.libraries(person.user.id)
        val people = accounts.read()?.people.orEmpty().map { it.user }
        Page.Dashboard(Home(person.user, people, accounts.deviceName, server, libraries.map { it.name }))
    }

    fun logout(person: User) = Page.Loading(server.address, null) {
        accounts.logout(person.id)
        resume()
    }

    fun leave() = Page.Loading("", null) {
        // Never send a token to a destination that was not rechecked on this launch.
        if (connected) {
            for (person in accounts.read()?.people.orEmpty()) {
                try {
                    accounts.logout(person.user.id)
                } catch (e: ApiError) {
                    if (e is ApiError.AppTooOld) throw e
                    // A server can be offline. The confirmation explains local removal.
                }
            }
        }
        accounts.disconnect()
        hasAccounts = false
        connected = false
        address = ""
        Page.Choose
    }

    suspend fun perform(origin: Page, retry: Page, target: String, operation: suspend () -> Page) {
        val next = try {
            operation()
        } catch (e: SignInStorageUnavailable) {
            Page.Storage
        } catch (e: ApiError) {
            when (e) {
                is ApiError.AppTooOld -> Page.Update(e.minimum)
                is ApiError.ServerTooOld -> Page.Problem(R.string.update_server, e.name, retry, origin.back)
                is ApiError.MissingCall -> Page.Problem(R.string.update_server, target, retry, origin.back)
                is ApiError.NotRunnel -> Page.Problem(R.string.wrong_server, "", retry, origin.back)
                is ApiError.TooMany -> Page.Problem(R.string.too_many, "", retry, origin.back)
                is ApiError.SignedOut -> resume()
                else -> Page.Problem(R.string.no_answer, target, retry, origin.back)
            }
        }
        currentCoroutineContext().ensureActive()
        if (page === origin) page = next
    }
}
