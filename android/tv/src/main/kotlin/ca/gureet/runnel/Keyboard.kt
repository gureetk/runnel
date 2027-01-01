// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel

import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.alpha
import androidx.compose.ui.focus.*
import androidx.compose.ui.input.key.*
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.*
import androidx.compose.ui.unit.dp
import androidx.tv.material3.Icon
import androidx.tv.material3.Text
import kotlin.math.abs

private val ROWS = listOf("1234567890", "qwertyuiop", "asdfghjkl'", "zxcvbnm-&\b")
private const val SPACE = ' '
private const val CLEAR = '\u0000'
private const val DELETE = '\b'
private const val WIDTH = 10

/** Where the keyboard's focus is, and the column it goes back up to from the last row. */
internal class KeyboardPlace {
    var key by mutableStateOf('q')
    var column by mutableStateOf<Int?>(null)
}

/** What a hardware or a remote app's key types, or null when it is not for the text. */
internal fun typed(event: KeyEvent): Char? {
    if (event.type != KeyEventType.KeyDown || event.isCtrlPressed || event.isAltPressed || event.isMetaPressed) return null
    if (event.key == Key.Backspace) return DELETE
    return event.utf16CodePoint.toChar().takeIf { event.utf16CodePoint in 32..0xffff && !it.isISOControl() }
}

/**
 * The TV's own keyboard: ten columns, so that up and down keep the column. [current] goes to the
 * key that has the focus or had it last. Right from a row's last key goes to [beside].
 */
@Composable
internal fun Keyboard(place: KeyboardPlace, current: Modifier, above: FocusRequester?, beside: FocusRequester?,
    focused: () -> Unit, type: (Char) -> Unit, delete: () -> Unit, clear: () -> Unit,
    capitals: Boolean = false, enabled: (Char) -> Boolean = { true }) {
    val requesters = remember { mutableMapOf<Char, FocusRequester>() }
    fun requester(key: Char) = requesters.getOrPut(key) { FocusRequester() }
    fun at(row: Int, column: Int) = when {
        row < ROWS.size -> ROWS[row][column]
        column < 6 -> SPACE
        else -> CLEAR
    }

    // A key that is off is skipped: the next one in the row takes the focus, and up and down the
    // nearest one in the next row that has any.
    fun next(row: Int, column: Int, down: Int, right: Int): Char? {
        fun free(key: Char) = key.takeIf { it != at(row, column) && enabled(it) }
        if (down == 0) {
            val columns = if (right > 0) column + 1 until WIDTH else column - 1 downTo 0
            return columns.firstNotNullOfOrNull { free(at(row, it)) }
        }
        val rows = if (down > 0) row + 1..ROWS.size else row - 1 downTo 0
        return rows.firstNotNullOfOrNull { next ->
            (0 until WIDTH).sortedBy { abs(it - column) }.firstNotNullOfOrNull { free(at(next, it)) }
        }
    }

    @Composable
    fun RowScope.key(key: Char, row: Int, column: Int, modifier: Modifier) {
        val c = LocalColors.current
        val on = enabled(key)
        var focus by remember { mutableStateOf(false) }
        // From Space and Clear, up goes back to the column that the focus came down from.
        val from = if (row < ROWS.size) column else place.column?.takeIf { at(row, it) == key } ?: column
        val up = next(row, from, -1, 0)
        val spoken = when (key) {
            DELETE -> stringResource(R.string.key_delete)
            else -> null
        }
        val act = when (key) {
            DELETE -> delete
            CLEAR -> clear
            else -> { { type(if (capitals) key.uppercaseChar() else key) } }
        }
        Box(modifier.height(36.dp)
            .then(if (!on) Modifier.alpha(0.38f).semantics { disabled() } else Modifier
                .then(if (key == place.key) current else Modifier)
                .focusRequester(requester(key)).focusProperties {
                    canFocus = true
                    this.up = up?.let { requester(it) } ?: above.takeIf { row == 0 } ?: FocusRequester.Cancel
                    down = next(row, column, 1, 0)?.let { requester(it) } ?: FocusRequester.Cancel
                    left = next(row, column, 0, -1)?.let { requester(it) } ?: FocusRequester.Cancel
                    right = next(row, column, 0, 1)?.let { requester(it) } ?: beside ?: FocusRequester.Cancel
                }.onFocusChanged {
                    focus = it.isFocused
                    if (it.isFocused) {
                        place.key = key
                        if (row < ROWS.size) place.column = column
                        focused()
                    }
                }.then(if (key == DELETE) Modifier.repeating(act) else Modifier)
                .clickable(remember { MutableInteractionSource() }, null, role = Role.Button, onClick = act))
            .background(if (focus) c.focus else c.surface3, KeyShape)
            .then(if (spoken == null) Modifier else Modifier.semantics { contentDescription = spoken }),
            contentAlignment = Alignment.Center) {
            val ink = if (focus) c.onFocus else c.ink
            when (key) {
                DELETE -> Icon(painterResource(R.drawable.ic_backspace), null, Modifier.size(20.dp), tint = ink)
                SPACE -> Text(stringResource(R.string.key_space), color = ink, style = TvType.labelMedium)
                CLEAR -> Text(stringResource(R.string.key_clear), color = ink, style = TvType.labelMedium)
                else -> Text((if (capitals) key.uppercaseChar() else key).toString(), color = ink, style = TvType.titleSmall)
            }
        }
    }

    Column(verticalArrangement = Arrangement.spacedBy(5.dp)) {
        ROWS.forEachIndexed { row, keys ->
            Row(horizontalArrangement = Arrangement.spacedBy(5.dp)) {
                keys.forEachIndexed { column, key -> key(key, row, column, Modifier.width(36.dp)) }
            }
        }
        Row(horizontalArrangement = Arrangement.spacedBy(5.dp)) {
            key(SPACE, ROWS.size, 0, Modifier.width(241.dp))
            key(CLEAR, ROWS.size, 6, Modifier.width(159.dp))
        }
    }
}

private val KeyShape = RoundedCornerShape(6.dp)

/** OK acts as it goes down, and while it is held, ten times a second. */
@Composable
private fun Modifier.repeating(act: () -> Unit): Modifier {
    var last by remember { mutableLongStateOf(0) }
    return onPreviewKeyEvent {
        if (it.key != Key.DirectionCenter && it.key != Key.Enter && it.key != Key.NumPadEnter) return@onPreviewKeyEvent false
        val native = it.nativeKeyEvent
        if (it.type == KeyEventType.KeyDown && (native.repeatCount == 0 || native.eventTime - last >= 100)) {
            last = native.eventTime
            act()
        }
        true
    }
}
