// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel

import android.Manifest
import android.content.Intent
import android.content.pm.PackageManager
import android.net.Uri
import android.net.nsd.NsdManager
import android.net.wifi.WifiManager
import android.os.Build
import android.os.SystemClock
import android.provider.Settings
import androidx.activity.compose.BackHandler
import androidx.activity.compose.ReportDrawnWhen
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.runtime.*
import androidx.compose.runtime.saveable.rememberSaveable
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
internal fun AppScreen(flow: SignInFlow) {
    val context = LocalContext.current
    val lifecycle = LocalLifecycleOwner.current.lifecycle
    fun allowed() = Build.VERSION.SDK_INT < 37 ||
        context.checkSelfPermission(Manifest.permission.ACCESS_LOCAL_NETWORK) == PackageManager.PERMISSION_GRANTED
    var access by rememberSaveable { mutableStateOf<Boolean?>(if (allowed()) true else null) }
    val request = rememberLauncherForActivityResult(ActivityResultContracts.RequestPermission()) { access = it }
    LaunchedEffect(lifecycle) {
        if (Build.VERSION.SDK_INT >= 37 && access == null) request.launch(Manifest.permission.ACCESS_LOCAL_NETWORK)
        lifecycle.repeatOnLifecycle(Lifecycle.State.RESUMED) {
            if (access != null) access = allowed()
        }
    }
    RunnelTheme(flow.settings.colorway) {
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
    var search by remember { mutableIntStateOf(0) }
    LaunchedEffect(permission, lifecycle) {
        if (!permission) return@LaunchedEffect
        lifecycle.repeatOnLifecycle(Lifecycle.State.STARTED) {
            servers.clear()
            timedOut = false
            focusAddress = false
            search++
            launch {
                delay(5_000)
                focusAddress = true
                delay(10_000)
                timedOut = true
            }
            val nsd = context.getSystemService(NsdManager::class.java) ?: return@repeatOnLifecycle
            TvAccounts.client.discover(nsd, context.applicationContext.getSystemService(WifiManager::class.java)).catch {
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
    ChooseServer(servers, permission, timedOut, focusAddress, search,
        { flow.page = flow.connect(it.address, it.id) }, { flow.page = Page.Type }, settings)
}

@Composable
private fun PairingRoute(flow: SignInFlow, page: Page.Pair, paused: Boolean, another: () -> Unit) {
    val lifecycle = LocalLifecycleOwner.current.lifecycle
    LaunchedEffect(page, lifecycle, paused) {
        if (paused) return@LaunchedEffect
        lifecycle.repeatOnLifecycle(Lifecycle.State.RESUMED) {
            if (page.display != null && page.display?.left == null) return@repeatOnLifecycle
            flow.perform(page, Page.Pair(page.server, page.addingFrom), page.server.address) {
                flow.ensureConnected(page.server, Page.Pair(page.server, page.addingFrom), page.back)
                    ?.let { return@perform it }
                val ticket = page.ticket ?: flow.accounts.startPairing().also {
                    page.ticket = it
                    page.deadline = SystemClock.elapsedRealtime() + it.expiresInMs
                }
                val approval = awaitApproval(page.deadline, ticket.pollEveryMs, SystemClock::elapsedRealtime,
                    { page.display = CodeDisplay(ticket.code, it) }, { flow.accounts.poll(ticket) })
                if (approval == null) {
                    page.display = CodeDisplay(ticket.code, null)
                    page
                } else {
                    // No writes in the timed poll. Only a still-current route can commit it.
                    flow.accept(page, approval)
                }
            }
        }
    }
    PairScreen(page.server, page.addingFrom != null, page.display,
        { flow.page = Page.Password(page) }, another, { flow.page = Page.Pair(page.server, page.addingFrom) })
}

@Composable
private fun PasswordRoute(flow: SignInFlow, page: Page.Password) {
    PasswordScreen(page.pair.server.name, page.busy, page.error, page.attempt,
        { name, password -> flow.submit(page, name, password) },
        { if (!page.busy) flow.page = page.pair })
}

@Composable
internal fun Failure(
    message: String, storage: Boolean, retry: () -> Unit, other: () -> Unit, settings: (() -> Unit)? = null,
    password: (() -> Unit)? = null, manage: (() -> Unit)? = null, title: String? = null,
) {
    val first = remember { FocusRequester() }
    Column(Modifier.verticalScroll(rememberScrollState()), verticalArrangement = Arrangement.spacedBy(24.dp)) {
        Brand()
        if (title == null) Spacer(Modifier.height(40.dp)) else Box(Modifier.padding(top = 20.dp)) { Headline(title) }
        Banner(message, error = true)
        if (settings != null) Note(stringResource(R.string.permission_help))
        Row(horizontalArrangement = Arrangement.spacedBy(16.dp)) {
            TvButton(stringResource(R.string.try_again), Modifier.focusRequester(first), onClick = retry)
            TvButton(stringResource(if (storage) R.string.erase else R.string.other_server),
                kind = if (storage) ButtonKind.Danger else ButtonKind.Tonal, onClick = other)
        }
        if (password != null) TvButton(stringResource(R.string.use_password), kind = ButtonKind.Tonal, onClick = password)
        if (manage != null) TvButton(stringResource(R.string.manage_people), kind = ButtonKind.Tonal, onClick = manage)
        if (settings != null) TvButton(stringResource(R.string.permission_settings), kind = ButtonKind.Text, onClick = settings)
    }
    LaunchedEffect(Unit) { first.requestFocus() }
}

@Composable
internal fun CopyFailure(
    message: String,
    retry: () -> Unit,
    rebuild: () -> Unit,
    switchPerson: (() -> Unit)? = null,
) {
    val first = remember { FocusRequester() }
    Column(Modifier.verticalScroll(rememberScrollState()), verticalArrangement = Arrangement.spacedBy(24.dp)) {
        Brand()
        Spacer(Modifier.height(40.dp))
        Banner(message, error = true)
        Row(horizontalArrangement = Arrangement.spacedBy(16.dp)) {
            TvButton(stringResource(R.string.try_again), Modifier.focusRequester(first), onClick = retry)
            TvButton(stringResource(R.string.rebuild_copy), kind = ButtonKind.Danger, onClick = rebuild)
        }
        if (switchPerson != null) {
            TvButton(stringResource(R.string.switch_person), kind = ButtonKind.Tonal, onClick = switchPerson)
        }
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
    class StopSync(val user: User, val hasOthers: Boolean) : Confirmation
    class RebuildCopy(val user: User) : Confirmation
    class GetAgain(val settings: Page.Settings) : Confirmation
    class Logout(val user: User) : Confirmation
}

@Composable
internal fun Confirm(action: Confirmation, cancel: () -> Unit, accept: () -> Unit) {
    val title = when (action) {
        Confirmation.Change -> stringResource(R.string.change_title)
        Confirmation.Erase -> stringResource(R.string.erase_title)
        is Confirmation.StopSync -> stringResource(R.string.stop_sync_title)
        is Confirmation.RebuildCopy -> stringResource(R.string.rebuild_copy_title, action.user.name)
        is Confirmation.GetAgain -> stringResource(R.string.get_again_title)
        is Confirmation.Logout -> stringResource(R.string.confirm_sign_out, action.user.name)
    }
    val body = when (action) {
        Confirmation.Change -> stringResource(R.string.change_body)
        Confirmation.Erase -> stringResource(R.string.erase_body)
        is Confirmation.StopSync -> if (action.hasOthers) {
            stringResource(R.string.stop_sync_body_other, action.user.name)
        } else {
            stringResource(R.string.stop_sync_body, action.user.name)
        }
        is Confirmation.RebuildCopy -> stringResource(R.string.rebuild_copy_body, action.user.name)
        is Confirmation.GetAgain -> stringResource(R.string.get_again_body, action.settings.dashboard.home.person.name)
        is Confirmation.Logout -> stringResource(R.string.confirm_body)
    }
    val button = when (action) {
        Confirmation.Change -> R.string.other_server
        Confirmation.Erase -> R.string.erase
        is Confirmation.StopSync -> R.string.stop_sync_confirm
        is Confirmation.RebuildCopy -> R.string.rebuild_copy_confirm
        is Confirmation.GetAgain -> R.string.get_again_confirm
        is Confirmation.Logout -> R.string.sign_out
    }
    TvDialog(title, body, stringResource(R.string.safe_cancel), stringResource(button), cancel, accept)
}

@Composable
private fun FirstSyncRoute(flow: SignInFlow, page: Page.FirstSync, stop: () -> Unit) {
    BackHandler(onBack = stop)
    LaunchedEffect(page) {
        flow.ensureFirstSync(page)
    }
    FirstSyncScreen(page.progress)
}

@Composable
private fun DashboardRoute(flow: SignInFlow, page: Page.Dashboard, prompt: (Confirmation) -> Unit) {
    val lifecycle = LocalLifecycleOwner.current.lifecycle
    LaunchedEffect(page, page.syncAttempt) {
        flow.home.ensureRefresh(page, page.syncAttempt)
    }
    LaunchedEffect(page) { flow.tellTvHome(page.home, opened = true) }
    DisposableEffect(page, lifecycle) {
        var stopped = false
        val observer = androidx.lifecycle.LifecycleEventObserver { _, event ->
            when (event) {
                Lifecycle.Event.ON_STOP -> {
                    stopped = true
                    if (flow.hasSession) flow.home.left(page.home)
                }
                Lifecycle.Event.ON_RESUME -> if (stopped) {
                    stopped = false
                    flow.home.refreshOnResume(page)
                }
                else -> {}
            }
        }
        lifecycle.addObserver(observer)
        onDispose { lifecycle.removeObserver(observer) }
    }
    HomeScreen(
        page.home,
        open = { page.panel = PanelItem.People },
        tryAgain = { page.syncAttempt++ },
        rebuildCopy = { prompt(Confirmation.RebuildCopy(page.home.person)) },
        restoreAvatar = page.panel != null,
        revision = page.copyRevision,
        synced = page.synced,
        loadPage = { flow.home.itemPage(page, it.card.seriesId ?: it.card.id) },
        refresh = { flow.home.refreshOnOpen(page) },
        details = remember(page) { flow.home.details(page) },
        browse = remember(page) { flow.home.browse(page) },
        place = page.place,
        change = { flow.home.refresh(page, it) },
        loadGrid = { query, index, anchor -> flow.home.grid(page, query, index, anchor) },
    )
    page.changeError?.let { Notice(stringResource(it)) { page.changeError = null } }
    page.panel?.let { initial ->
        PersonPanel(page.home, initial, { page.panel = null }) { item ->
            page.panel = item
            when (item) {
                PanelItem.People -> flow.page = if (page.home.people.size == 1)
                    flow.addPerson(page)
                else Page.Watching(page.home.people, page.home.person.id, page)
                PanelItem.Settings -> flow.page = Page.Settings(page)
                PanelItem.Device -> flow.page = Page.Approve(page, page)
                PanelItem.SignOut -> prompt(Confirmation.Logout(page.home.person))
            }
        }
    }
}

@Composable
internal fun Routes(flow: SignInFlow, permission: Boolean, settings: () -> Unit) {
    val page = flow.page
    var prompt by flow::prompt
    val change = {
        if (flow.hasAccounts) prompt = Confirmation.Change else flow.page = flow.leave()
    }
    BackHandler(page.back != null) {
        if (page !is Page.Password || !page.busy) page.back?.let { flow.page = it }
    }
    // Android times the start of the app to here: to Home with its rows, or to another page that the person can use.
    ReportDrawnWhen { flow.page !is Page.Loading && flow.page !is Page.FirstSync }
    key(page) {
        if (page is Page.Player) PlayerRoute(flow, page)
        else Frame(page is Page.Watching || page is Page.Dashboard || page is Page.FirstSync || page is Page.Settings ||
            page is Page.Approve || page is Page.Licences) {
            when (page) {
                Page.Choose -> Discovery(flow, permission, settings)
                Page.Type -> Address(flow.address) {
                    flow.address = it
                    flow.page = flow.connect(it, back = Page.Type)
                }
                Page.Storage -> Failure(stringResource(R.string.storage_failure), true,
                    { flow.page = flow.start() }, { prompt = Confirmation.Erase })
                is Page.CopyProblem -> {
                    val message = when (page.failure) {
                        CopyStorageFailure.CORRUPT -> stringResource(R.string.copy_corrupt, page.user.name)
                        CopyStorageFailure.FULL -> stringResource(R.string.copy_full, page.user.name)
                        CopyStorageFailure.UNAVAILABLE -> stringResource(R.string.copy_unavailable, page.user.name)
                    }
                    CopyFailure(
                        message = message,
                        retry = { flow.page = page.retry },
                        rebuild = { prompt = Confirmation.RebuildCopy(page.user) },
                        switchPerson = if (flow.people.size > 1 && page.back !is Page.Watching) {
                            { flow.page = Page.Watching(flow.people, page.user.id) }
                        } else null,
                    )
                }
                is Page.Update -> Update(page.minimum)
                is Page.Loading -> {
                    Loading()
                    LaunchedEffect(page) { flow.load(page) }
                }
                is Page.Problem -> Failure(stringResource(page.message, page.detail), false,
                    { flow.page = page.retry }, change,
                    if (!permission && page.message == R.string.no_answer) settings else null,
                    password = (page.retry as? Page.Pair)?.let { pair ->
                        { flow.page = Page.Password(pair, page) }
                    },
                    manage = if (flow.hasAccounts &&
                        (page.message == R.string.no_answer || page.message == R.string.server_error)) {
                        { flow.page = Page.Manage(flow.people, page) }
                    } else null,
                    title = if (page.message == R.string.no_answer) stringResource(R.string.cant_reach, flow.nameOf(page.detail))
                        else null)
                is Page.Manage -> ManagePeople(page.people) { prompt = Confirmation.Logout(it) }
                is Page.Removed -> Removed(page.name) { flow.page = page.next }
                is Page.Approved -> {
                    PairScreen(page.server, page.adding, CodeDisplay("", null, page.person.user.name), {}, {}, {})
                    LaunchedEffect(page) {
                        delay(1_000)
                        flow.page = flow.enter(page.person)
                    }
                }
                is Page.Pair -> PairingRoute(flow, page, prompt != null, change)
                is Page.Password -> PasswordRoute(flow, page)
                is Page.Watching -> {
                    LaunchedEffect(page) { flow.ensurePickerVerify(page) }
                    WhoScreen(page.people, page.focused, { user ->
                        page.focused = user?.id
                        flow.page = if (user == null) flow.addPerson(page) else flow.select(user, page)
                    }, { prompt = Confirmation.Logout(it) })
                }
                is Page.FirstSync -> FirstSyncRoute(flow, page) {
                    prompt = Confirmation.StopSync(
                        page.person.user,
                        hasOthers = flow.people.any { it.id != page.person.user.id },
                    )
                }
                is Page.Dashboard -> DashboardRoute(flow, page) { prompt = it }
                is Page.Settings -> SettingsRoute(flow, page, change)
                is Page.Licences -> LicencesScreen(page.heading)
                is Page.Approve -> ApproveRoute(flow, page)
                is Page.Player -> Unit
            }
        }
    }
    flow.toast?.let { toast ->
        ToastPill(stringResource(toast.text, *toast.names))
        LaunchedEffect(toast) {
            delay(3_000)
            flow.toast = null
        }
    }
    prompt?.let { action ->
        Confirm(action, { prompt = null }) {
            flow.page = when (action) {
                Confirmation.Change -> flow.leave()
                is Confirmation.StopSync -> flow.stopSync(action.user)
                Confirmation.Erase -> flow.start(erase = true)
                is Confirmation.RebuildCopy -> flow.rebuildCopy(action.user)
                is Confirmation.GetAgain -> flow.getAgain(action.settings)
                is Confirmation.Logout -> flow.logout(action.user)
            }
        }
    }
}

@Composable
private fun ManagePeople(people: List<User>, signOut: (User) -> Unit) {
    val first = remember { FocusRequester() }
    Column(Modifier.width(480.dp).verticalScroll(rememberScrollState()), verticalArrangement = Arrangement.spacedBy(12.dp)) {
        Brand()
        Headline(stringResource(R.string.manage_people))
        people.forEachIndexed { index, user ->
            TvListItem(stringResource(R.string.sign_out_person, user.name), R.drawable.ic_signout,
                if (index == 0) Modifier.focusRequester(first) else Modifier) { signOut(user) }
        }
    }
    LaunchedEffect(Unit) { first.requestFocus() }
}

@Composable
private fun Removed(name: String, done: () -> Unit) {
    val first = remember { FocusRequester() }
    Column(Modifier.width(560.dp), verticalArrangement = Arrangement.spacedBy(24.dp)) {
        Brand()
        Note(stringResource(R.string.local_only, name))
        TvButton(stringResource(R.string.continue_action), Modifier.focusRequester(first), onClick = done)
    }
    LaunchedEffect(Unit) { first.requestFocus() }
}
