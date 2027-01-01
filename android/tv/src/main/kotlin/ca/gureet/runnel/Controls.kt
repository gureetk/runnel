// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel

import androidx.compose.foundation.Canvas
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.progressSemantics
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.text.BasicSecureTextField
import androidx.compose.foundation.text.BasicTextField
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.text.input.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.focus.FocusDirection
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.focus.focusProperties
import androidx.compose.ui.focus.onFocusChanged
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.SolidColor
import androidx.compose.ui.graphics.StrokeCap
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.input.key.*
import androidx.compose.ui.platform.LocalFocusManager
import androidx.compose.ui.platform.LocalSoftwareKeyboardController
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.semantics.*
import androidx.compose.ui.state.ToggleableState
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.window.Dialog
import androidx.compose.ui.window.DialogProperties
import androidx.tv.material3.Icon
import androidx.tv.material3.Text

enum class ButtonKind { Primary, Tonal, Text, Danger }

@Composable
private fun Modifier.action(
    focused: Boolean,
    onFocus: (Boolean) -> Unit,
    onClick: () -> Unit,
    pill: Boolean = false,
    role: Role = Role.Button,
): Modifier {
    val shape = if (pill) CircleShape else ControlShape
    val fill = if (focused) Modifier.background(LocalColors.current.focus, shape) else Modifier
    return focusProperties { canFocus = true }.onFocusChanged { onFocus(it.isFocused) }
        .clickable(
            interactionSource = remember { MutableInteractionSource() },
            indication = null, role = role, onClick = onClick,
        ).then(fill)
}

@Composable
fun TvButton(
    label: String,
    modifier: Modifier = Modifier,
    kind: ButtonKind = ButtonKind.Primary,
    icon: Int? = null,
    contentColor: Color? = null,
    onClick: () -> Unit,
) {
    val c = LocalColors.current
    var focused by remember { mutableStateOf(false) }
    val (background, text) = when (kind) {
        ButtonKind.Primary -> c.primary to c.onPrimary
        ButtonKind.Tonal -> c.surface3 to c.ink
        ButtonKind.Text -> Color.Transparent to c.primary
        ButtonKind.Danger -> c.errorContainer to c.onErrorContainer
    }
    val color = if (focused) c.onFocus else contentColor ?: text
    Row(
        modifier.height(40.dp)
            .background(if (focused) Color.Transparent else background, CircleShape)
            .action(focused, { focused = it }, onClick, pill = true)
            .padding(horizontal = 24.dp),
        horizontalArrangement = Arrangement.spacedBy(8.dp, Alignment.CenterHorizontally),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        if (icon != null) Icon(painterResource(icon), null, Modifier.size(20.dp), tint = color)
        Text(label, color = color, style = TvType.labelLarge)
    }
}

@Composable
fun TvListItem(
    title: String, icon: Int?, modifier: Modifier = Modifier, detail: String? = null,
    enabled: Boolean = true, selected: Boolean = false, role: Role = Role.Button,
    lead: (@Composable (Color) -> Unit)? = null,
    trail: (@Composable (Color) -> Unit)? = {
        Icon(painterResource(R.drawable.ic_chev_right), null, Modifier.size(24.dp), tint = it)
    },
    onClick: () -> Unit,
) {
    val c = LocalColors.current
    var focused by remember { mutableStateOf(false) }
    val ink = if (focused) c.onFocus else if (selected) c.onPrimaryContainer else c.ink
    val secondary = if (focused || selected) ink else c.muted
    Row(
        modifier.fillMaxWidth().height(if (detail == null) 48.dp else 64.dp)
            .then(if (selected && !focused) Modifier.background(c.primaryContainer, ControlShape) else Modifier)
            .then(if (enabled) Modifier.action(focused, { focused = it }, onClick, role = role)
                else Modifier.semantics(mergeDescendants = true) { disabled() })
            .padding(horizontal = 16.dp),
        horizontalArrangement = Arrangement.spacedBy(16.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        if (icon != null) Icon(painterResource(icon), null, Modifier.size(24.dp), tint = secondary)
        lead?.invoke(ink)
        Column(Modifier.weight(1f)) {
            Text(title, color = ink, style = TvType.titleSmall, maxLines = 1, overflow = TextOverflow.Ellipsis)
            if (detail != null) Text(detail, color = secondary, style = TvType.bodyMedium, maxLines = 1, overflow = TextOverflow.Ellipsis)
        }
        if (enabled) trail?.invoke(secondary)
    }
}

/** A list item that is on or off. */
@Composable
internal fun TvSwitch(title: String, detail: String, on: Boolean, modifier: Modifier = Modifier, flip: () -> Unit) {
    val c = LocalColors.current
    TvListItem(title, null, modifier.semantics { toggleableState = ToggleableState(on) }, detail, role = Role.Switch, trail = { ink ->
        // On and off differ in place and in filling, not by colour alone.
        val focused = ink == c.onFocus
        val line = if (on && !focused) c.primary else ink
        Box(Modifier.size(44.dp, 24.dp).then(if (on) Modifier.background(line, CircleShape) else Modifier.border(2.dp, line, CircleShape))
            .padding(5.dp), contentAlignment = if (on) Alignment.CenterEnd else Alignment.CenterStart) {
            Box(Modifier.size(14.dp).background(if (!on) line else if (focused) c.focus else c.onPrimary, CircleShape))
        }
    }, onClick = flip)
}

@Composable
fun TvField(
    label: String,
    state: TextFieldState,
    modifier: Modifier = Modifier,
    password: Boolean = false,
    placeholder: String? = null,
    onDone: (() -> Unit)? = null,
    error: String? = null,
    surface: Color = LocalColors.current.background,
) {
    var focused by remember { mutableStateOf(false) }
    val c = LocalColors.current
    var editing by remember { mutableStateOf(false) }
    val keyboard = LocalSoftwareKeyboardController.current
    val manager = LocalFocusManager.current
    LaunchedEffect(editing) { if (editing) keyboard?.show() }
    val line = when {
        focused -> c.focus
        error != null -> c.error
        else -> c.outline
    }
    Column {
        Box(Modifier.fillMaxWidth().padding(top = 8.dp)) {
            val field = modifier.fillMaxWidth().height(56.dp)
                .semantics {
                    contentDescription = label
                    if (error != null) error(error)
                }
                .onFocusChanged {
                    focused = it.isFocused
                    if (!focused) editing = false
                }
                .onPreviewKeyEvent {
                    // A single line has no vertical cursor movement. Leave it with Up or Down.
                    if (it.key == Key.DirectionUp || it.key == Key.DirectionDown) {
                        if (it.type == KeyEventType.KeyDown) {
                            val up = it.key == Key.DirectionUp
                            manager.moveFocus(if (up) FocusDirection.Up else FocusDirection.Down)
                        }
                        return@onPreviewKeyEvent true
                    }
                    if (it.key != Key.DirectionCenter && it.key != Key.Enter) return@onPreviewKeyEvent false
                    if (it.type == KeyEventType.KeyUp) {
                        if (editing) keyboard?.show() else editing = true
                    }
                    true
                }
                .border(if (focused) 4.dp else 1.dp, line, ControlShape)
                .padding(horizontal = 16.dp, vertical = 16.dp)
            val style = TvType.bodyLarge.copy(color = c.ink)
            val done = KeyboardActionHandler {
                keyboard?.hide()
                editing = false
                onDone?.invoke() ?: manager.moveFocus(FocusDirection.Down)
            }
            if (password) {
                BasicSecureTextField(
                    state, field, readOnly = !editing, textStyle = style,
                    cursorBrush = SolidColor(c.primary), textObfuscationMode = TextObfuscationMode.Hidden,
                    keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Password, imeAction = ImeAction.Done),
                    onKeyboardAction = done,
                )
            } else {
                if (placeholder != null && state.text.isEmpty()) {
                    Text(placeholder, Modifier.padding(16.dp), color = c.muted, style = TvType.bodyLarge)
                }
                BasicTextField(
                    state, field, readOnly = !editing, textStyle = style,
                    cursorBrush = SolidColor(c.primary), lineLimits = TextFieldLineLimits.SingleLine,
                    keyboardOptions = KeyboardOptions(
                        keyboardType = if (placeholder != null) KeyboardType.Uri else KeyboardType.Text,
                        imeAction = if (onDone == null) ImeAction.Next else ImeAction.Done,
                    ),
                    onKeyboardAction = done,
                )
            }
            Text(
                label,
                Modifier.offset(x = 12.dp, y = (-8).dp).background(surface).padding(horizontal = 4.dp),
                color = if (error != null) c.error else if (focused) c.focus else c.muted,
                style = TvType.labelMedium,
            )
        }
        if (error != null) Row(
            horizontalArrangement = Arrangement.spacedBy(6.dp), verticalAlignment = Alignment.CenterVertically,
        ) {
            Icon(painterResource(R.drawable.ic_warning), null, Modifier.size(16.dp), tint = c.error)
            Text(error, color = c.error, style = TvType.bodyMedium)
        }
    }
}

@Composable
fun Banner(
    message: String,
    error: Boolean = false,
    icon: Int = R.drawable.ic_warning,
    action: @Composable () -> Unit = {},
) {
    val c = LocalColors.current
    val color = if (error) c.onErrorContainer else c.onWarningContainer
    Row(
        Modifier.fillMaxWidth()
            .background(if (error) c.errorContainer else c.warningContainer, ControlShape)
            .padding(horizontal = 16.dp, vertical = 12.dp).semantics { liveRegion = LiveRegionMode.Polite },
        horizontalArrangement = Arrangement.spacedBy(12.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Icon(painterResource(icon), null, Modifier.size(24.dp), tint = color)
        Text(message, Modifier.weight(1f), color = color, style = TvType.bodyMedium)
        action()
    }
}

@Composable
fun ProgressRing(progress: Float) {
    val c = LocalColors.current
    val value = progress.coerceIn(0f, 1f)
    Canvas(Modifier.size(16.dp).progressSemantics(value).padding(1.dp)) {
        val stroke = Stroke(2.dp.toPx(), cap = StrokeCap.Round)
        drawArc(c.divider, 0f, 360f, false, style = stroke)
        drawArc(c.primary, -90f, value * 360, false, style = stroke)
    }
}

// A panel opened by a long press can receive that key's repeats and release in its own window.
@Composable
internal fun Modifier.ignoreHeldOk(): Modifier {
    var waitingForPress by remember { mutableStateOf(true) }
    return onPreviewKeyEvent { event ->
        when (event.key) {
            Key.DirectionCenter, Key.Enter, Key.NumPadEnter -> {
                if (event.type == KeyEventType.KeyDown && event.nativeKeyEvent.repeatCount == 0) {
                    waitingForPress = false
                }
                waitingForPress
            }
            else -> false
        }
    }
}

// A remote may deliver Back to the focused Compose tree inside the dialog window.
internal fun Modifier.dismissOnBack(dismiss: () -> Unit) = onPreviewKeyEvent {
    if (it.key != Key.Back) return@onPreviewKeyEvent false
    if (it.type == KeyEventType.KeyUp) dismiss()
    true
}

@Composable
fun TvDialog(
    title: String,
    message: String,
    cancel: String,
    confirm: String,
    onDismiss: () -> Unit,
    onConfirm: () -> Unit,
) {
    val c = LocalColors.current
    Dialog(onDismiss, DialogProperties(usePlatformDefaultWidth = false)) {
        val safe = remember { FocusRequester() }
        Box(Modifier.fillMaxSize().background(c.scrim).ignoreHeldOk().dismissOnBack(onDismiss).semantics { paneTitle = title }, contentAlignment = Alignment.Center) {
            Column(
                Modifier.width(480.dp).background(c.surface3, DialogShape).padding(32.dp),
                verticalArrangement = Arrangement.spacedBy(16.dp),
            ) {
                Text(title, color = c.ink, style = TvType.titleLarge)
                Text(message, color = c.muted, style = TvType.bodyLarge)
                TvButton(cancel, Modifier.fillMaxWidth().focusRequester(safe), onClick = onDismiss)
                TvButton(confirm, Modifier.fillMaxWidth(), ButtonKind.Danger, onClick = onConfirm)
            }
        }
        LaunchedEffect(Unit) { safe.requestFocus() }
    }
}
