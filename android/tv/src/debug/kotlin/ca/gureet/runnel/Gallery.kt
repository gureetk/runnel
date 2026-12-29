// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel

import androidx.compose.foundation.background
import androidx.compose.foundation.text.input.*
import androidx.compose.foundation.layout.*
import androidx.compose.runtime.*
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.focus.focusProperties
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.unit.dp
import androidx.tv.material3.Text
import ca.gureet.runnel.core.ClientIdentity

@Composable
fun Gallery(version: String = "") {
    var theme by rememberSaveable { mutableStateOf(Colorway.Paper) }
    val sample = stringResource(R.string.sample_address)
    val address = rememberTextFieldState(sample)
    var preview by rememberSaveable { mutableStateOf(true) }
    var dialog by remember { mutableStateOf(false) }
    val first = remember { FocusRequester() }
    val primary = remember { FocusRequester() }
    val remove = remember { FocusRequester() }
    RunnelTheme(theme) {
        val c = LocalColors.current
        Column(
            Modifier.fillMaxSize().background(c.background).padding(SafeArea),
            verticalArrangement = Arrangement.SpaceBetween,
        ) {
            Row(verticalAlignment = Alignment.CenterVertically) {
                Text(stringResource(R.string.gallery), Modifier.weight(1f), color = c.ink, style = TvType.headlineLarge)
                val paper = theme == Colorway.Paper
                TvButton(
                    stringResource(if (paper) R.string.paper else R.string.lagoon),
                    Modifier.focusRequester(first), ButtonKind.Tonal, R.drawable.ic_theme,
                ) { theme = if (paper) Colorway.Lagoon else Colorway.Paper }
            }
            val empty = address.text.isBlank()
            Banner(stringResource(if (empty) R.string.invalid else R.string.offline), error = empty)
            Row(horizontalArrangement = Arrangement.spacedBy(32.dp)) {
                Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(12.dp)) {
                    Text(stringResource(R.string.servers), color = c.ink, style = TvType.titleMedium)
                    TvListItem(stringResource(R.string.sample_server), R.drawable.ic_server, detail = sample) {
                        address.setTextAndPlaceCursorAtEnd(sample)
                    }
                    TvField(
                        stringResource(R.string.address), address,
                        Modifier.focusProperties { down = primary },
                    )
                }
                Column(
                    Modifier.width(336.dp).height(176.dp).background(c.surface2, DialogShape),
                    horizontalAlignment = Alignment.CenterHorizontally,
                    verticalArrangement = Arrangement.spacedBy(10.dp, Alignment.CenterVertically),
                ) {
                    Text(stringResource(R.string.code), color = c.muted, style = TvType.titleMedium)
                    Text(
                        if (preview) stringResource(R.string.sample_code) else "•••  •••",
                        color = c.primary, style = TvType.displayLarge.tabular,
                    )
                    Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        ProgressRing(0.75f)
                        Text(stringResource(R.string.remaining), color = c.ink, style = TvType.bodyMedium.tabular)
                    }
                }
            }
            Row(horizontalArrangement = Arrangement.spacedBy(16.dp)) {
                TvButton(
                    stringResource(if (preview) R.string.hide else R.string.preview),
                    Modifier.focusRequester(primary), icon = R.drawable.ic_pair,
                ) {
                    preview = !preview
                }
                TvButton(stringResource(R.string.reset), kind = ButtonKind.Tonal, icon = R.drawable.ic_refresh) {
                    address.setTextAndPlaceCursorAtEnd(sample)
                    preview = true
                }
                TvButton(stringResource(R.string.clear_field), kind = ButtonKind.Text) { address.clearText() }
                TvButton(stringResource(R.string.remove), Modifier.focusRequester(remove), ButtonKind.Danger) {
                    dialog = true
                }
            }
            Row(verticalAlignment = Alignment.CenterVertically) {
                Text(stringResource(R.string.controls), Modifier.weight(1f), color = c.muted, style = TvType.bodyMedium)
                val identity = ClientIdentity("runnel-androidtv", BuildConfig.VERSION_NAME, "android-tv")
                Text(
                    listOf(identity.client, version).filter { it.isNotEmpty() }.joinToString("   ·   "),
                    color = c.muted, style = TvType.labelMedium.tabular,
                )
            }
        }
        LaunchedEffect(Unit) {
            first.requestFocus()
        }
        if (dialog) {
            fun close() {
                dialog = false
                remove.requestFocus()
            }
            TvDialog(
                stringResource(R.string.remove_title), stringResource(R.string.remove_body),
                stringResource(R.string.cancel), stringResource(R.string.remove), ::close,
            ) {
                address.clearText()
                close()
            }
        }
    }
}
