// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel

import androidx.activity.compose.BackHandler
import androidx.compose.foundation.*
import androidx.compose.foundation.layout.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.focus.*
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.*
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.tv.material3.Icon
import androidx.tv.material3.Text
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.scale
import androidx.compose.ui.res.pluralStringResource
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.sp
import androidx.compose.ui.window.Dialog
import androidx.compose.ui.window.DialogProperties
import androidx.compose.runtime.saveable.rememberSaveable
import ca.gureet.runnel.core.CopyStorageFailure
import ca.gureet.runnel.core.LocalLibrary
import ca.gureet.runnel.core.SyncProgress
import ca.gureet.runnel.core.User
import java.text.NumberFormat

private val avatarColors = listOf(
    Color(0xff2f6b7b), Color(0xffb5573f), Color(0xff6e4a85),
    Color(0xff4f7340), Color(0xff94681a), Color(0xff3b5c94),
)

@Composable
private fun Avatar(user: User?, size: Int, focused: Boolean = false) {
    val c = LocalColors.current
    val background = if (user == null) c.surface3 else avatarColors[(user.id - 1).mod(avatarColors.size)]
    val ring = if (focused) Modifier.border(4.dp, c.focus, CircleShape) else Modifier
    Box(ring.padding(8.dp).size(size.dp).background(background, CircleShape).clearAndSetSemantics {},
        contentAlignment = Alignment.Center,
    ) {
        if (user == null) Icon(painterResource(R.drawable.ic_plus), null, Modifier.size(40.dp), tint = c.ink)
        else Text(user.name.take(1).uppercase(), color = Color.White,
            style = TvType.displayLarge.copy(fontSize = (size * 0.44).sp, lineHeight = (size * 0.55).sp,
                fontWeight = FontWeight.SemiBold))
    }
}

@Composable
private fun Modifier.personAction(
    focus: (Boolean) -> Unit, hold: (() -> Unit)? = null, click: () -> Unit,
): Modifier = focusProperties { canFocus = true }.onFocusChanged { focus(it.isFocused) }
    .combinedClickable(
        interactionSource = remember { MutableInteractionSource() }, indication = null, role = Role.Button,
        onLongClickLabel = if (hold != null) stringResource(R.string.sign_out) else null,
        onLongClick = hold, onClick = click,
    )

@Composable
internal fun WhoScreen(
    people: List<User>, selected: Long?, choose: (User?) -> Unit, signOut: (User) -> Unit,
) {
    val first = remember { FocusRequester() }
    val c = LocalColors.current
    Brand(compact = true)
    Column(Modifier.fillMaxWidth().padding(top = 103.dp), horizontalAlignment = Alignment.CenterHorizontally) {
        Headline(stringResource(R.string.who))
        Spacer(Modifier.height(36.dp))
        Row(Modifier.horizontalScroll(rememberScrollState()), horizontalArrangement = Arrangement.spacedBy(32.dp)) {
            for (person in people + listOf(null)) {
                key(person?.id) {
                    var focused by remember { mutableStateOf(false) }
                    val target = if (person?.id == selected) Modifier.focusRequester(first) else Modifier
                    Column(
                        target.width(112.dp).personAction(
                            { focused = it }, if (person != null) ({ signOut(person) }) else null,
                        ) { choose(person) },
                        horizontalAlignment = Alignment.CenterHorizontally,
                    ) {
                        Avatar(person, 96, focused)
                        Text(person?.name ?: stringResource(R.string.add_person), color = c.ink,
                            style = TvType.titleSmall, maxLines = 2, textAlign = TextAlign.Center,
                            overflow = TextOverflow.Ellipsis)
                    }
                }
            }
        }
    }
    Text(stringResource(R.string.hold_hint), Modifier.fillMaxWidth().padding(top = 403.dp),
        textAlign = TextAlign.Center, style = TvType.bodyMedium, color = c.muted)
    LaunchedEffect(Unit) { first.requestFocus() }
}

@Composable
internal fun FirstSyncScreen(progress: SyncProgress?) {
    val c = LocalColors.current
    val format = remember { NumberFormat.getIntegerInstance() }
    val total = progress?.totalItems
    val fraction = if (total != null && total > 0) {
        (progress.appliedItems.toFloat() / total.toFloat()).coerceIn(0f, 1f)
    } else 0f
    Box(Modifier.fillMaxSize(), contentAlignment = Alignment.TopCenter) {
        Column(
            Modifier.padding(top = 98.dp).width(500.dp),
            horizontalAlignment = Alignment.CenterHorizontally,
            verticalArrangement = Arrangement.spacedBy(16.dp),
        ) {
            Box(Modifier.size(64.dp).clip(RoundedCornerShape(16.dp)).background(Color(0xff0b3b48))) {
                Image(
                    painterResource(R.drawable.ic_launcher_foreground),
                    stringResource(R.string.app_name),
                    Modifier.fillMaxSize().scale(1.55f),
                )
            }
            Text(
                stringResource(R.string.first_sync_title),
                Modifier.padding(top = 12.dp),
                color = c.ink,
                style = TvType.headlineLarge,
                textAlign = TextAlign.Center,
            )
            Box(Modifier.width(400.dp).height(4.dp).progressSemantics(fraction).background(c.divider, CircleShape)) {
                if (fraction > 0f) {
                    Box(Modifier.fillMaxHeight().fillMaxWidth(fraction).background(c.primary, CircleShape))
                }
            }
            val countText = if (total != null) {
                stringResource(R.string.first_sync_count, format.format(progress.appliedItems), format.format(total))
            } else {
                stringResource(R.string.wait)
            }
            Text(countText, color = c.ink, style = TvType.bodyLarge.tabular, textAlign = TextAlign.Center)
            Text(
                stringResource(R.string.first_sync_note),
                color = c.muted,
                style = TvType.bodyMedium,
                textAlign = TextAlign.Center,
            )
        }
    }
}

internal data class Home(
    val person: User,
    val people: List<User>,
    val device: String,
    val server: Destination,
    val libraries: List<LocalLibrary>,
    val serverAway: Boolean = false,
    val copyFailure: CopyStorageFailure? = null,
)

@Composable
internal fun HomeScreen(
    home: Home,
    open: () -> Unit,
    tryAgain: () -> Unit = {},
    rebuildCopy: () -> Unit = {},
) {
    val c = LocalColors.current
    val first = remember { FocusRequester() }
    var focused by remember { mutableStateOf(false) }
    val label = stringResource(R.string.person_action, home.person.name)
    var inLibraries by remember { mutableStateOf(false) }
    var bannerFocused by remember { mutableStateOf(false) }
    var focusedLibraryId by rememberSaveable { mutableStateOf<Long?>(null) }
    var focusedLibraryIndex by rememberSaveable { mutableIntStateOf(-1) }
    val rowRequesters = remember { mutableMapOf<Long, FocusRequester>() }
    val libraryIds = remember(home.libraries) { home.libraries.map { it.id } }
    BackHandler(inLibraries) { first.requestFocus() }
    Column(verticalArrangement = Arrangement.spacedBy(24.dp)) {
        Row(verticalAlignment = Alignment.CenterVertically) {
            Brand()
            Spacer(Modifier.weight(1f))
            Note(stringResource(R.string.home))
            Spacer(Modifier.width(16.dp))
            Box(Modifier.focusRequester(first).semantics { contentDescription = label }
                .personAction({
                    focused = it
                    if (it) {
                        bannerFocused = false
                        focusedLibraryId = null
                        focusedLibraryIndex = -1
                    }
                }, click = open)) {
                Avatar(home.person, 36, focused)
            }
        }
        if (home.copyFailure != null) {
            val copyMessage = when (home.copyFailure) {
                CopyStorageFailure.FULL -> stringResource(R.string.copy_banner_full)
                else -> stringResource(R.string.copy_banner_unavailable)
            }
            Banner(copyMessage, error = true) {
                Row(
                    Modifier.onFocusChanged {
                        if (it.hasFocus) {
                            bannerFocused = true
                            focusedLibraryId = null
                            focusedLibraryIndex = -1
                        }
                    },
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    TvButton(
                        stringResource(R.string.try_again),
                        kind = ButtonKind.Text,
                        contentColor = c.onErrorContainer,
                        onClick = tryAgain,
                    )
                    TvButton(
                        stringResource(R.string.rebuild_copy),
                        kind = ButtonKind.Text,
                        contentColor = c.onErrorContainer,
                        onClick = rebuildCopy,
                    )
                }
            }
        } else if (home.serverAway) {
            Banner(stringResource(R.string.server_away), icon = R.drawable.ic_cloud_off) {
                TvButton(
                    stringResource(R.string.try_again),
                    Modifier.onFocusChanged {
                        if (it.isFocused) {
                            bannerFocused = true
                            focusedLibraryId = null
                            focusedLibraryIndex = -1
                        }
                    },
                    kind = ButtonKind.Text,
                    contentColor = c.onWarningContainer,
                    onClick = tryAgain,
                )
            }
        }
        Headline(home.person.name)
        Note(home.server.name)
        Text(stringResource(R.string.libraries), color = c.primary, style = TvType.titleMedium)
        if (home.libraries.isEmpty()) Note(stringResource(R.string.no_libraries))
        Column(Modifier.onFocusChanged { inLibraries = it.hasFocus }.focusGroup()
            .verticalScroll(rememberScrollState())) {
            home.libraries.forEachIndexed { index, library ->
                key(library.id) {
                    var active by remember { mutableStateOf(false) }
                    val rowRequester = remember(library.id) {
                        rowRequesters.getOrPut(library.id) { FocusRequester() }
                    }
                    val items = pluralStringResource(R.plurals.library_items, library.items, library.items)
                    val counts = if (library.unplayed > 0) {
                        stringResource(R.string.library_counts, items, library.unplayed)
                    } else {
                        items
                    }
                    val textColor = if (active) c.onFocus else c.ink
                    val countColor = if (active) c.onFocus else c.muted
                    Row(
                        Modifier.fillMaxWidth()
                            .focusRequester(rowRequester)
                            .semantics(mergeDescendants = true) {}
                            .onFocusChanged {
                                active = it.isFocused
                                if (it.isFocused) {
                                    bannerFocused = false
                                    focusedLibraryId = library.id
                                    focusedLibraryIndex = index
                                }
                            }
                            .focusable()
                            .background(if (active) c.focus else Color.Transparent, ControlShape)
                            .padding(12.dp),
                        horizontalArrangement = Arrangement.SpaceBetween,
                        verticalAlignment = Alignment.CenterVertically,
                    ) {
                        Text(library.name, color = textColor, style = TvType.bodyLarge)
                        Text(counts, color = countColor, style = TvType.bodyMedium.tabular)
                    }
                }
            }
        }
    }
    LaunchedEffect(Unit) {
        val savedTarget = focusedLibraryId?.let { rowRequesters[it] }
        if (savedTarget != null) savedTarget.requestFocus() else first.requestFocus()
    }
    LaunchedEffect(home.serverAway, home.copyFailure) {
        if (!home.serverAway && home.copyFailure == null && bannerFocused) {
            bannerFocused = false
            first.requestFocus()
        }
    }
    LaunchedEffect(libraryIds) {
        val activeIds = libraryIds.toSet()
        rowRequesters.keys.retainAll(activeIds)
        val lostId = focusedLibraryId
        if (lostId != null && lostId !in activeIds) {
            if (home.libraries.isNotEmpty()) {
                val targetIndex = focusedLibraryIndex.coerceIn(0, home.libraries.lastIndex)
                val target = home.libraries[targetIndex]
                focusedLibraryId = target.id
                focusedLibraryIndex = targetIndex
                rowRequesters[target.id]?.requestFocus() ?: first.requestFocus()
            } else {
                focusedLibraryId = null
                focusedLibraryIndex = -1
                first.requestFocus()
            }
        }
    }
}

internal enum class PanelItem { People, Server, SignOut }

@Composable
internal fun PersonPanel(home: Home, initial: PanelItem, dismiss: () -> Unit, select: (PanelItem) -> Unit) {
    val c = LocalColors.current
    Dialog(dismiss, DialogProperties(usePlatformDefaultWidth = false)) {
        val first = remember { FocusRequester() }
        fun target(item: PanelItem) = if (item == initial) Modifier.focusRequester(first) else Modifier
        Box(Modifier.fillMaxSize().background(c.scrim).dismissOnBack(dismiss).semantics { paneTitle = home.person.name },
            contentAlignment = Alignment.CenterEnd,
        ) {
            Column(Modifier.width(400.dp).fillMaxHeight().background(c.surface2)
                .padding(start = 24.dp, end = 48.dp, top = 36.dp),
                verticalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                Avatar(home.person, 56)
                Text(home.person.name, color = c.ink, style = TvType.titleLarge, maxLines = 1,
                    overflow = TextOverflow.Ellipsis)
                Text(stringResource(R.string.signed_in_on, home.server.name, home.device), color = c.muted,
                    style = TvType.bodyMedium, maxLines = 2, overflow = TextOverflow.Ellipsis)
                Spacer(Modifier.height(12.dp))
                val others = home.people.filter { it.id != home.person.id }
                TvListItem(stringResource(if (others.isEmpty()) R.string.add_one else R.string.switch_person),
                    if (others.isEmpty()) R.drawable.ic_plus else R.drawable.ic_person,
                    target(PanelItem.People), others.takeIf { it.isNotEmpty() }?.joinToString { it.name },
                ) { select(PanelItem.People) }
                TvListItem(stringResource(R.string.server), R.drawable.ic_server,
                    modifier = target(PanelItem.Server)) { select(PanelItem.Server) }
                TvListItem(stringResource(R.string.sign_out_person, home.person.name), R.drawable.ic_signout,
                    modifier = target(PanelItem.SignOut)) { select(PanelItem.SignOut) }
            }
        }
        LaunchedEffect(Unit) { first.requestFocus() }
    }
}

@Composable
internal fun ServerScreen(server: Destination, time: Double?, version: String?, change: () -> Unit) {
    val c = LocalColors.current
    val first = remember { FocusRequester() }
    Row(horizontalArrangement = Arrangement.spacedBy(40.dp)) {
        Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(16.dp)) {
            Brand()
            Headline(stringResource(R.string.server))
            val measurement = when {
                time == null -> stringResource(R.string.measuring)
                time.isNaN() -> stringResource(R.string.unavailable)
                else -> stringResource(R.string.milliseconds, time)
            }
            for ((label, value) in listOf(
                R.string.name to server.name, R.string.server_address to server.address,
                R.string.version to server.version, R.string.response_time to measurement,
            )) {
                Row {
                    Note(stringResource(label), Modifier.width(152.dp))
                    Text(value, color = c.ink, style = TvType.titleSmall.tabular,
                        maxLines = 2, overflow = TextOverflow.Ellipsis)
                }
            }
            if (version != null) Text(version, color = c.muted, style = TvType.bodyMedium.tabular)
            TvButton(stringResource(R.string.other_server), Modifier.focusRequester(first), onClick = change)
        }
        Column(Modifier.width(280.dp).padding(top = 64.dp), verticalArrangement = Arrangement.spacedBy(20.dp)) {
            Qr(server.address, Modifier.size(150.dp))
            Note(stringResource(R.string.manage_server))
        }
    }
    LaunchedEffect(Unit) { first.requestFocus() }
}
