// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel

import androidx.compose.foundation.*
import androidx.compose.foundation.layout.*
import androidx.compose.runtime.*
import androidx.compose.ui.*
import androidx.compose.ui.focus.*
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.input.key.KeyEvent
import androidx.compose.ui.input.key.onPreviewKeyEvent
import androidx.compose.ui.platform.LocalView
import androidx.compose.ui.semantics.*
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.*
import androidx.compose.ui.window.*
import androidx.tv.material3.Text

/** What a key does in every panel, over and above what the panel itself makes of it. */
internal val LocalPanelKeys = staticCompositionLocalOf<(KeyEvent) -> Boolean> { { false } }

/**
 * A panel from the right. It speaks its title as it opens, Back closes it, and the page behind
 * keeps its focus. A key held since before it opened does nothing in it until a fresh press.
 * [content] puts the focus requester it is given on the control that [focus] starts at, and the
 * focus goes there again when [focus] changes. Null leaves a panel with nothing to focus alone.
 * With [toEdge], what scrolls is seen up to the edge of the screen and not only to the [padding].
 * With [clear], what is behind stays as bright as it was.
 */
@Composable
internal fun SidePanel(
    title: String,
    dismiss: () -> Unit,
    width: Dp = 400.dp,
    padding: PaddingValues = SafeArea,
    toEdge: Boolean = false,
    clear: Boolean = false,
    focus: Any? = Unit,
    header: @Composable () -> Unit = { Headline(title) },
    content: @Composable ColumnScope.(FocusRequester) -> Unit,
) {
    val c = LocalColors.current
    Dialog(dismiss, DialogProperties(usePlatformDefaultWidth = false)) {
        val first = remember(focus) { FocusRequester() }
        val keys = LocalPanelKeys.current
        if (clear) (LocalView.current.parent as? DialogWindowProvider)?.window?.let { SideEffect { it.setDimAmount(0f) } }
        Box(Modifier.fillMaxSize().background(if (clear) Color.Transparent else c.scrim).ignoreHeldOk().onPreviewKeyEvent(keys).dismissOnBack(dismiss)
            .semantics { paneTitle = title }, contentAlignment = Alignment.CenterEnd) {
            val scroll = Modifier.verticalScroll(rememberScrollState())
            Column(Modifier.width(width).fillMaxHeight().background(c.surface2)
                .then(if (toEdge) scroll.padding(padding) else Modifier.padding(padding).then(scroll)),
                verticalArrangement = Arrangement.spacedBy(8.dp)) {
                header()
                content(first)
            }
        }
        LaunchedEffect(focus) { if (focus != null) first.requestFocus() }
    }
}

/** The smaller heading of a panel about one thing, whose [title] can be long. */
@Composable
internal fun PanelTitle(title: String, detail: String = "") {
    val c = LocalColors.current
    Text(title, color = c.ink, style = TvType.titleLarge, maxLines = 3, overflow = TextOverflow.Ellipsis)
    if (detail.isNotEmpty()) Text(detail, color = c.muted, style = TvType.bodyLarge,
        maxLines = 3, overflow = TextOverflow.Ellipsis)
}
