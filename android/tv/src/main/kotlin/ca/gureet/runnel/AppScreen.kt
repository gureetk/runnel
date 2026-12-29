// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel

import android.Manifest
import android.content.Intent
import android.content.pm.PackageManager
import android.net.Uri
import android.net.nsd.NsdManager
import android.os.Build
import android.os.SystemClock
import android.provider.Settings
import androidx.activity.compose.BackHandler
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.unit.dp
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.compose.LocalLifecycleOwner
import androidx.lifecycle.repeatOnLifecycle
import ca.gureet.runnel.core.*
import kotlinx.coroutines.*
import kotlinx.coroutines.flow.catch

@Composable
fun AppScreen() {
    val context = LocalContext.current
    val lifecycle = LocalLifecycleOwner.current.lifecycle
    val flow = remember { SignInFlow { TvAccounts.open(context.applicationContext, it) } }
    fun allowed() = Build.VERSION.SDK_INT < 37 ||
        context.checkSelfPermission(Manifest.permission.ACCESS_LOCAL_NETWORK) == PackageManager.PERMISSION_GRANTED
    var access by remember { mutableStateOf<Boolean?>(if (allowed()) true else null) }
    val request = rememberLauncherForActivityResult(ActivityResultContracts.RequestPermission()) { access = it }
    LaunchedEffect(lifecycle) {
        if (Build.VERSION.SDK_INT >= 37 && access == null) request.launch(Manifest.permission.ACCESS_LOCAL_NETWORK)
        lifecycle.repeatOnLifecycle(Lifecycle.State.RESUMED) {
            if (access != null) access = allowed()
        }
    }
    RunnelTheme {
        access?.let { granted ->
            Routes(flow, granted) {
                context.startActivity(Intent(Settings.ACTION_APPLICATION_DETAILS_SETTINGS,
                    Uri.fromParts("package", context.packageName, null)))
            }
        }
    }
}

@Composable
internal fun Frame(compact: Boolean = false, content: @Composable BoxScope.() -> Unit) {
    Box(Modifier.fillMaxSize().background(LocalColors.current.background).padding(SafeArea)
        .padding(top = if (compact) 0.dp else 21.dp), content = content)
}

@Composable
private fun Discovery(flow: SignInFlow, permission: Boolean, settings: () -> Unit) {
    val context = LocalContext.current
    val lifecycle = LocalLifecycleOwner.current.lifecycle
    val servers = remember(permission) { mutableStateListOf<Found>() }
    var focusAddress by remember { mutableStateOf(false) }
    var timedOut by remember { mutableStateOf(false) }
    LaunchedEffect(permission, lifecycle) {
        if (!permission) return@LaunchedEffect
        lifecycle.repeatOnLifecycle(Lifecycle.State.STARTED) {
            servers.clear()
            timedOut = false
            launch {
                delay(5_000)
                focusAddress = true
                delay(10_000)
                timedOut = true
            }
            val nsd = context.getSystemService(NsdManager::class.java) ?: return@repeatOnLifecycle
            TvAccounts.client.discover(nsd).catch {
                timedOut = true
                focusAddress = true
            }.collect { result ->
                when (result) {
                    is DiscoveryResult.Available -> {
                        val server = result.server.destination()
                        if (servers.none { it.server?.id == server.id }) servers.add(Found(server.name, server))
                    }
                    is DiscoveryResult.ServerUpdate -> {
                        val old = Found(result.name)
                        if (old !in servers) servers.add(old)
                    }
                    is DiscoveryResult.AppUpdate -> flow.page = Page.Update(result.minimum)
                }
            }
        }
    }
    ChooseServer(servers, permission, timedOut, focusAddress,
        { flow.page = flow.connect(it.address, it.id) }, { flow.page = Page.Type }, settings)
}

@Composable
private fun PairingRoute(flow: SignInFlow, page: Page.Pair, paused: Boolean, another: () -> Unit) {
    val lifecycle = LocalLifecycleOwner.current.lifecycle
    LaunchedEffect(page, lifecycle, paused) {
        if (paused) return@LaunchedEffect
        lifecycle.repeatOnLifecycle(Lifecycle.State.RESUMED) {
            page.approved?.let {
                flow.page = flow.home(it)
                return@repeatOnLifecycle
            }
            if (page.display?.left == null && page.display != null) return@repeatOnLifecycle
            flow.perform(page, Page.Pair(page.server, page.addingFrom), page.server.address) {
                val ticket = page.ticket ?: flow.accounts.startPairing().also {
                    page.ticket = it
                    page.deadline = SystemClock.elapsedRealtime() + it.expiresInMs
                }
                val person = awaitApproval(page.deadline, ticket.pollEveryMs, SystemClock::elapsedRealtime,
                    { page.display = CodeDisplay(ticket.code, it) }, { flow.accounts.poll(ticket) })
                if (person == null) {
                    page.display = CodeDisplay(ticket.code, null)
                    page
                } else {
                    page.approved = person
                    page.display = CodeDisplay(ticket.code, null, person.user.name)
                    delay(1_000)
                    flow.home(person)
                }
            }
        }
    }
    PairScreen(page.server, page.addingFrom != null, page.display,
        { flow.page = Page.Password(page) }, another, { flow.page = Page.Pair(page.server, page.addingFrom) })
}

@Composable
private fun PasswordRoute(flow: SignInFlow, page: Page.Password) {
    val scope = rememberCoroutineScope()
    var busy by remember { mutableStateOf(false) }
    var error by remember { mutableStateOf<Int?>(null) }
    var attempt by remember { mutableIntStateOf(0) }
    PasswordScreen(page.pair.server.name, busy, error, attempt, { name, password ->
        if (!busy) {
            busy = true
            scope.launch {
                flow.perform(page, page, page.pair.server.address) {
                    try {
                        return@perform flow.home(flow.accounts.login(name.trim(), password))
                    } catch (_: ApiError.WrongPassword) {
                        error = R.string.wrong_password
                    } catch (_: ApiError.TooMany) {
                        error = R.string.too_many
                    }
                    attempt++
                    busy = false
                    page
                }
            }
        }
    }, { flow.page = page.pair })
}

@Composable
private fun ServerRoute(flow: SignInFlow, page: Page.ServerDetails, change: () -> Unit) {
    val server = page.dashboard.home.server
    var time by remember { mutableStateOf<Double?>(null) }
    LaunchedEffect(page) {
        time = try {
            responseTime { TvAccounts.client.check(server.address, server.id) }
        } catch (e: ApiError.AppTooOld) {
            flow.page = Page.Update(e.minimum)
            null
        } catch (_: ApiError) {
            Double.NaN
        }
    }
    ServerScreen(server, time, engineVersion(), change)
}

@Composable
internal fun Failure(
    message: String, storage: Boolean, retry: () -> Unit, other: () -> Unit, settings: (() -> Unit)? = null,
) {
    val first = remember { FocusRequester() }
    Column(verticalArrangement = Arrangement.spacedBy(24.dp)) {
        Brand()
        Spacer(Modifier.height(40.dp))
        Banner(message, error = true)
        if (settings != null) Note(stringResource(R.string.permission_help))
        Row(horizontalArrangement = Arrangement.spacedBy(16.dp)) {
            TvButton(stringResource(R.string.try_again), Modifier.focusRequester(first), onClick = retry)
            TvButton(stringResource(if (storage) R.string.erase else R.string.other_server),
                kind = if (storage) ButtonKind.Danger else ButtonKind.Tonal, onClick = other)
        }
        if (settings != null) TvButton(stringResource(R.string.permission_settings), kind = ButtonKind.Text, onClick = settings)
    }
    LaunchedEffect(Unit) { first.requestFocus() }
}

@Composable
internal fun BoxScope.Loading() {
    Note(stringResource(R.string.wait), Modifier.align(Alignment.Center))
}

@Composable
internal fun Update(minimum: String?) {
    Column(verticalArrangement = Arrangement.spacedBy(24.dp)) {
        Brand()
        Headline(stringResource(R.string.update_app))
        if (minimum != null) Note(stringResource(R.string.minimum, minimum))
    }
}

internal sealed interface Confirmation {
    data object Change : Confirmation
    data object Erase : Confirmation
    class Logout(val user: User) : Confirmation
}

@Composable
internal fun Confirm(action: Confirmation, cancel: () -> Unit, accept: () -> Unit) {
    val title = when (action) {
        Confirmation.Change -> stringResource(R.string.change_title)
        Confirmation.Erase -> stringResource(R.string.erase_title)
        is Confirmation.Logout -> stringResource(R.string.confirm_sign_out, action.user.name)
    }
    val (body, button) = when (action) {
        Confirmation.Change -> R.string.change_body to R.string.other_server
        Confirmation.Erase -> R.string.erase_body to R.string.erase
        is Confirmation.Logout -> R.string.confirm_body to R.string.sign_out
    }
    TvDialog(title, stringResource(body), stringResource(R.string.safe_cancel), stringResource(button), cancel, accept)
}

@Composable
internal fun Routes(flow: SignInFlow, permission: Boolean, settings: () -> Unit) {
    val page = flow.page
    var prompt by remember(page) { mutableStateOf<Confirmation?>(null) }
    val change = {
        if (flow.hasAccounts) prompt = Confirmation.Change else flow.page = flow.leave()
    }
    BackHandler(page.back != null) { page.back?.let { flow.page = it } }
    key(page) {
        Frame(page is Page.Watching || page is Page.Dashboard) {
            when (page) {
                Page.Choose -> Discovery(flow, permission, settings)
                Page.Type -> Address(flow.address) {
                    flow.address = it
                    flow.page = flow.connect(it, back = Page.Type)
                }
                Page.Storage -> Failure(stringResource(R.string.storage_failure), true,
                    { flow.page = flow.start() }, { prompt = Confirmation.Erase })
                is Page.Update -> Update(page.minimum)
                is Page.Loading -> {
                    Loading()
                    LaunchedEffect(page) { flow.perform(page, page, page.address, page.run) }
                }
                is Page.Problem -> Failure(stringResource(page.message, page.detail), false,
                    { flow.page = page.retry }, change,
                    if (!permission && page.message == R.string.no_answer) settings else null)
                is Page.Pair -> PairingRoute(flow, page, prompt != null, change)
                is Page.Password -> PasswordRoute(flow, page)
                is Page.Watching -> WhoScreen(page.people, page.focused, { user ->
                    page.focused = user?.id
                    flow.page = if (user == null) Page.Pair(flow.server, page) else flow.select(user, page)
                }, { prompt = Confirmation.Logout(it) })
                is Page.Dashboard -> {
                    HomeScreen(page.home) { page.panel = PanelItem.People }
                    page.panel?.let { initial ->
                        PersonPanel(page.home, initial, { page.panel = null }) { item ->
                            page.panel = item
                            when (item) {
                                PanelItem.People -> flow.page = if (page.home.people.size == 1)
                                    Page.Pair(flow.server, page)
                                else Page.Watching(page.home.people, page.home.person.id, page)
                                PanelItem.Server -> flow.page = Page.ServerDetails(page)
                                PanelItem.SignOut -> prompt = Confirmation.Logout(page.home.person)
                            }
                        }
                    }
                }
                is Page.ServerDetails -> ServerRoute(flow, page, change)
            }
        }
    }
    prompt?.let { action ->
        Confirm(action, { prompt = null }) {
            flow.page = when (action) {
                Confirmation.Change -> flow.leave()
                Confirmation.Erase -> flow.start(erase = true)
                is Confirmation.Logout -> flow.logout(action.user)
            }
        }
    }
}
