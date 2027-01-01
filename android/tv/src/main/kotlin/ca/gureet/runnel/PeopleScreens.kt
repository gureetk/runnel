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
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.sp
import androidx.compose.ui.window.Dialog
import androidx.compose.ui.window.DialogProperties
import ca.gureet.runnel.core.CopyStorageFailure
import ca.gureet.runnel.core.LocalLibrary
import ca.gureet.runnel.core.HomeRows
import ca.gureet.runnel.core.SyncProgress
import ca.gureet.runnel.core.User
import java.text.NumberFormat

private val avatarColors = listOf(
    Color(0xff2f6b7b), Color(0xffb5573f), Color(0xff6e4a85),
    Color(0xff4f7340), Color(0xff94681a), Color(0xff3b5c94),
)

@Composable
internal fun Avatar(user: User?, size: Int, focused: Boolean = false) {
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
    val rows: HomeRows = HomeRows(),
)

internal enum class PanelItem { People, Settings, Device, SignOut }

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
                Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    Avatar(home.person, 56)
                    Column(verticalArrangement = Arrangement.spacedBy(2.dp)) {
                        Text(home.person.name, color = c.ink, style = TvType.titleLarge, maxLines = 1,
                            overflow = TextOverflow.Ellipsis)
                        Text(stringResource(R.string.signed_in_on, home.server.name, home.device), color = c.muted,
                            style = TvType.bodyMedium, maxLines = 2, overflow = TextOverflow.Ellipsis)
                    }
                }
                Spacer(Modifier.height(12.dp))
                val others = home.people.filter { it.id != home.person.id }
                TvListItem(stringResource(if (others.isEmpty()) R.string.add_one else R.string.switch_person),
                    if (others.isEmpty()) R.drawable.ic_plus else R.drawable.ic_person,
                    target(PanelItem.People), alsoHere(others),
                ) { select(PanelItem.People) }
                TvListItem(stringResource(R.string.settings), R.drawable.ic_settings,
                    modifier = target(PanelItem.Settings)) { select(PanelItem.Settings) }
                TvListItem(stringResource(R.string.let_in), R.drawable.ic_pair,
                    modifier = target(PanelItem.Device)) { select(PanelItem.Device) }
                TvListItem(stringResource(R.string.sign_out_person, home.person.name), R.drawable.ic_signout,
                    modifier = target(PanelItem.SignOut)) { select(PanelItem.SignOut) }
            }
        }
        LaunchedEffect(Unit) { first.requestFocus() }
    }
}

/** "Sam and Ilse are signed in here too", or null when nobody else is. */
@Composable
internal fun alsoHere(others: List<User>): String? {
    val names = others.map { it.name }
    return when (names.size) {
        0 -> null
        1 -> stringResource(R.string.one_here, names[0])
        else -> stringResource(R.string.more_here, names.dropLast(1).joinToString(), names.last())
    }
}
