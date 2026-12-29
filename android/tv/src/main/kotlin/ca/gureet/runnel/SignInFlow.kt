// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel

import androidx.compose.runtime.*
import androidx.lifecycle.ViewModel
import androidx.lifecycle.viewModelScope
import ca.gureet.runnel.core.*
import kotlinx.coroutines.*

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
    class Watching(val people: List<User>, val last: Long?, val from: Dashboard? = null) : Page(from) {
        var focused = last
    }
    class Dashboard(val home: Home) : Page() {
        var panel by mutableStateOf<PanelItem?>(null)
    }
    class ServerDetails(val dashboard: Dashboard) : Page(dashboard)
}

/** Only a Loading page runs its operation. Leaving the page cancels the operation. */
internal class SignInFlow(private val open: suspend (Boolean) -> SignIns) : ViewModel() {
    lateinit var accounts: SignIns
        private set
    lateinit var server: Destination
        private set
    private var loading: Job? = null
    var prompt by mutableStateOf<Confirmation?>(null)
    private var current by mutableStateOf<Page>(start())
    var page: Page
        get() = current
        set(value) {
            if (value === current) return
            loading?.cancel()
            loading = null
            prompt = null
            current = value
        }

    // A replacement Activity attaches to the same operation, including an accepted approval.
    fun load(origin: Page.Loading) {
        if (page !== origin || loading != null) return
        loading = viewModelScope.launch(start = CoroutineStart.LAZY) {
            perform(origin, origin, origin.address, origin.run)
        }
        loading?.start()
    }

    var address = ""
    var people = emptyList<User>()
        private set
    val hasAccounts get() = people.isNotEmpty()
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
        people = saved?.people.orEmpty().map { it.user }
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
        people = accounts.read()?.people.orEmpty().map { it.user }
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
        people = accounts.read()?.people.orEmpty().map { it.user }
        val libraries = accounts.libraries(person.user.id)
        Page.Dashboard(Home(person.user, people, accounts.deviceName, server, libraries.map { it.name }))
    }

    // Only the running request needs the password. No secret goes into navigation state.
    fun submit(form: Page.Password, name: String, password: String) {
        if (page !== form || form.busy) return
        form.busy = true
        viewModelScope.launch {
            try {
                perform(form, form, form.pair.server.address) {
                    form.error = try {
                        return@perform home(accounts.login(name.trim(), password))
                    } catch (_: ApiError.WrongPassword) {
                        R.string.wrong_password
                    } catch (_: ApiError.TooMany) {
                        R.string.too_many
                    }
                    form.attempt++
                    form
                }
            } finally {
                form.busy = false
            }
        }
    }

    fun accept(pair: Page.Pair, approval: Approval) = Page.Loading(pair.server.address, null) {
        Page.Approved(pair.server, pair.addingFrom != null, approval.accept())
    }

    fun logout(person: User) = Page.Loading(if (connected) server.address else address, null) {
        val result = accounts.logout(person.id)
        people = accounts.read()?.people.orEmpty().map { it.user }
        if (result == SignOut.LOCAL_ONLY) Page.Removed(person.name, start()) else resume()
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
        people = emptyList()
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
                is ApiError.NoAnswer -> Page.Problem(R.string.no_answer, target, retry, origin.back)
                is ApiError.WrongPassword -> Page.Problem(R.string.wrong_password, "", retry, origin.back)
                is ApiError.InvalidResponse -> Page.Problem(R.string.invalid_response, "", retry, origin.back)
                else -> Page.Problem(R.string.server_error, "", retry, origin.back)
            }
        }
        currentCoroutineContext().ensureActive()
        if (page === origin) page = next
    }
}
