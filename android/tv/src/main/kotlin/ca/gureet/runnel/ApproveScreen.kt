// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel

import androidx.compose.foundation.*
import androidx.compose.foundation.layout.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.input.key.onPreviewKeyEvent
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.*
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.tv.material3.Icon
import androidx.tv.material3.Text

private const val LENGTH = 6

/** Codes have no 0, 1, I, L or O (04-api.md, section 3.3). */
private fun inCode(key: Char) = key.uppercaseChar().let { it in '2'..'9' || it in 'A'..'Z' && it !in "ILO" }

/** "Runnel for Android TV 1.0.0" for "runnel-androidtv/1.0.0". Another client is named as it names itself. */
internal fun clientName(client: String): String {
    val name = when (client.substringBefore('/')) {
        "runnel-web" -> "Runnel in a browser"
        "runnel-androidtv" -> "Runnel for Android TV"
        "runnel-android" -> "Runnel for Android"
        "runnel-ios" -> "Runnel for iOS"
        "runnel-desktop" -> "Runnel for desktop"
        else -> return client
    }
    return "$name ${client.substringAfter('/', "")}".trim()
}

@Composable
internal fun ApproveScreen(page: Page.Approve, look: () -> Unit, approve: () -> Unit, leave: () -> Unit) {
    val device = page.device
    var choosing by remember { mutableStateOf(false) }
    Column(Modifier.offset(y = 9.dp), verticalArrangement = Arrangement.spacedBy(16.dp)) {
        Headline(stringResource(R.string.let_in))
        if (device == null) {
            CodeEntry(page, look)
            return@Column
        }
        val c = LocalColors.current
        val first = remember { FocusRequester() }
        // The OK that entered the last character may still be held. It must not approve anything.
        Column(Modifier.ignoreHeldOk(), verticalArrangement = Arrangement.spacedBy(16.dp)) {
            CodeSlots(page.code)
            Row(Modifier.width(440.dp).background(c.surface2, ControlShape).padding(16.dp)
                .semantics(mergeDescendants = true) {}, verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(16.dp)) {
                Icon(painterResource(R.drawable.ic_shows), null, Modifier.size(32.dp), tint = c.muted)
                Column {
                    Text(device.name, color = c.ink, style = TvType.titleSmall, maxLines = 2, overflow = TextOverflow.Ellipsis)
                    val client = clientName(device.client)
                    Text(if (client.isEmpty()) stringResource(R.string.will_sign_in_as, page.person.name)
                        else stringResource(R.string.will_sign_in, client, page.person.name),
                        color = c.muted, style = TvType.bodyMedium, maxLines = 2, overflow = TextOverflow.Ellipsis)
                }
            }
            Column(Modifier.width(300.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                TvButton(stringResource(if (page.busy) R.string.signing_in else R.string.approve),
                    Modifier.fillMaxWidth().focusRequester(first), onClick = approve)
                TvButton(stringResource(R.string.safe_cancel), Modifier.fillMaxWidth(), ButtonKind.Tonal, onClick = leave)
                if (page.people.size > 1) TvListItem(stringResource(R.string.sign_in_as, page.person.name), R.drawable.ic_person,
                    enabled = !page.busy) {
                    choosing = true
                }
            }
        }
        LaunchedEffect(Unit) { first.requestFocus() }
    }
    if (choosing) SidePanel(stringResource(R.string.sign_in_as_title), { choosing = false }, toEdge = true,
        header = { PanelTitle(stringResource(R.string.sign_in_as_title)) }) { first ->
        for (person in page.people) {
            val chosen = person.id == page.person.id
            TvListItem(person.name, null, Modifier.then(if (chosen) Modifier.focusRequester(first) else Modifier)
                .semantics { selected = chosen }, role = Role.RadioButton, trail = { Radio(chosen, it) }) {
                page.person = person
                choosing = false
            }
        }
    }
}

@Composable
private fun CodeEntry(page: Page.Approve, look: () -> Unit) {
    val c = LocalColors.current
    val key = remember { FocusRequester() }
    val again = remember { FocusRequester() }
    fun enter(text: String) {
        if (page.busy) return
        page.error = null
        page.code = text.take(LENGTH).uppercase()
        if (page.code.length == LENGTH) look()
    }
    fun type(key: Char) { if (inCode(key) && page.code.length < LENGTH) enter(page.code + key) }
    fun delete() = enter(page.code.dropLast(1))
    Note(stringResource(R.string.code_help))
    Row(Modifier.onPreviewKeyEvent { event ->
        when (val typed = typed(event)) {
            null -> return@onPreviewKeyEvent false
            '\b' -> delete()
            else -> type(typed)
        }
        true
    }, horizontalArrangement = Arrangement.spacedBy(49.dp)) {
        Column(Modifier.width(405.dp), verticalArrangement = Arrangement.spacedBy(16.dp)) {
            CodeSlots(page.code, current = true)
            val error = page.error
            if (error != null) Banner(stringResource(error), error = true) {
                if (page.retry) TvButton(stringResource(R.string.try_again), Modifier.focusRequester(again), ButtonKind.Text,
                    contentColor = c.onErrorContainer, onClick = look)
            }
            Keyboard(page.keyboard, Modifier.focusRequester(key), again.takeIf { error != null && page.retry }, null, {},
                ::type, ::delete, { enter("") }, capitals = true) { it == '\b' || it == '\u0000' || inCode(it) }
        }
        Column(Modifier.padding(top = 88.dp), verticalArrangement = Arrangement.spacedBy(12.dp)) {
            Note(stringResource(if (page.busy) R.string.code_looking else R.string.code_wait),
                Modifier.semantics { liveRegion = LiveRegionMode.Polite })
            Text(stringResource(R.string.code_letters), color = c.muted, style = TvType.bodyMedium)
        }
    }
    // After a code that is refused the next thing is to change it, or to ask again.
    LaunchedEffect(page.refused) {
        if (page.refused > 0 && page.retry && page.error != null) again.requestFocus()
        else {
            if (page.refused > 0) page.keyboard.key = '\b'
            withFrameNanos {}
            key.requestFocus()
        }
    }
}

@Composable
private fun CodeSlots(code: String, current: Boolean = false) {
    val c = LocalColors.current
    val label = if (code.isEmpty()) stringResource(R.string.code_empty)
        else stringResource(R.string.code_entered, code.toList().joinToString(" "))
    Row(Modifier.clearAndSetSemantics {
        contentDescription = label
        liveRegion = LiveRegionMode.Polite
    }, horizontalArrangement = Arrangement.spacedBy(10.dp)) {
        for (slot in 0 until LENGTH) Box(Modifier.size(56.dp, 72.dp).background(c.surface3, ControlShape)
            .then(if (current && slot == code.length) Modifier.border(2.dp, c.primary, ControlShape) else Modifier),
            contentAlignment = Alignment.Center) {
            Text(code.getOrNull(slot)?.toString().orEmpty(),
                style = TvType.displayLarge.tabular.copy(fontWeight = FontWeight.SemiBold), color = c.ink)
        }
    }
}
