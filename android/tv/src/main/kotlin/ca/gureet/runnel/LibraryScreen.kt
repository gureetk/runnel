// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel

import androidx.compose.animation.core.Animatable
import androidx.compose.animation.core.tween
import androidx.compose.foundation.*
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clipToBounds
import androidx.compose.ui.focus.*
import androidx.compose.ui.input.key.*
import androidx.compose.ui.res.*
import androidx.compose.ui.semantics.*
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.IntOffset
import androidx.compose.ui.unit.dp
import androidx.tv.material3.Icon
import androidx.tv.material3.Text
import ca.gureet.runnel.core.*

private const val SORT = "sort"
private const val GENRE = "genre"
private const val UNWATCHED = "unwatched"
private const val LETTERS = "letters"
private const val CLEAR = "clear"
private const val ALL = "all"
private const val FILMS = "films"
private const val SHOWS = "shows"
private fun poster(card: HomeCard) = "poster:${card.card.id}"

internal class GridState(start: GridQuery) {
    var query by mutableStateOf(start)
    var page by mutableStateOf<GridPage?>(null)
    var index by mutableIntStateOf(0)
    /** The one move that waits for its row, until a read has brought it. */
    var jump: Int? = null
    /** Which way the last move went. The library is read on ahead of it. */
    private var way by mutableIntStateOf(1)
    /** Whether the read ahead is under way. */
    var readingAhead by mutableStateOf(false)
    private var loadedQuery by mutableStateOf<GridQuery?>(null)
    private var loadedRevision = -1
    var request by mutableIntStateOf(0)
    var panel by mutableStateOf<String?>(null)
    var opener = SORT
    private val list = start.listed
    val current get() = page?.let { it.cards.getOrNull(index - it.offset) }
    val anchor get() = current?.card?.id
    // Where to stay when the anchor has left the list. Another sort or filter starts at the top.
    val place get() = if (query == loadedQuery) index else 0
    val row get() = index / 6
    val chips get() = if (list) listOf(ALL, FILMS, SHOWS, SORT) else listOf(SORT, GENRE, UNWATCHED) +
        if (query.sort == LibrarySort.TITLE && current != null) listOf(LETTERS) else emptyList()
    val visible get() = page?.let { it.cards.drop(row * 6 - it.offset).take(12) }.orEmpty()
    val filtered get() = loadedQuery?.let { it.genre != null || it.unwatched || it.type != null } == true
    val keys get() = when {
        page == null || current == null && !filtered -> emptyList()
        current == null -> chips + CLEAR
        else -> chips + visible.take(6).map(::poster)
    }
    val target get() = current?.let(::poster) ?: CLEAR.takeIf { filtered }

    // Reuse the bounded page only while it still covers this row and the preview below.
    fun cached(to: Int, revision: Int): GridPage? {
        val data = page ?: return null
        if (query != loadedQuery || revision != loadedRevision) return null
        val start = to / 6 * 6
        if (start < data.offset || to >= data.total ||
            minOf(start + 12, data.total) > data.offset + data.cards.size) return null
        return data.copy(index = to)
    }

    /** Where to read next, or null while two rows beyond those drawn are at hand in the way that the focus goes. */
    val ahead: Int? get() {
        val data = page ?: return null
        val first = data.offset / 6
        val last = (data.offset + data.cards.size - 1) / 6
        return when {
            way > 0 -> ((last + 1) * 6).takeIf { last - row < 3 && it < data.total }
            else -> ((first - 1) * 6).takeIf { row - first < 2 && first > 0 }
        }
    }

    /** Adds the rows of a read ahead to those at hand, and lets go of what is far behind. The place stays. */
    fun extend(more: GridPage, asked: GridQuery, revision: Int) {
        val data = page ?: return
        val end = data.offset + data.cards.size
        if (asked != loadedQuery || query != loadedQuery || revision != loadedRevision || more.total != data.total ||
            more.offset > end || more.offset + more.cards.size < data.offset) return
        // They share a row at least. Where it is not the same, the copy has changed since, and a new revision is on its way.
        val shared = maxOf(data.offset, more.offset) until minOf(end, more.offset + more.cards.size)
        if (shared.any { data.cards[it - data.offset].card.id != more.cards[it - more.offset].card.id }) return
        val offset = minOf(data.offset, more.offset)
        val cards = more.cards.take((data.offset - more.offset).coerceAtLeast(0)) + data.cards + more.cards.drop((end - more.offset).coerceAtLeast(0))
        val from = ((row - KEPT_ROWS) * 6).coerceIn(offset, offset + cards.size)
        page = data.copy(offset = from, cards = cards.drop(from - offset).take((2 * KEPT_ROWS + 1) * 6))
    }

    fun update(result: GridPage, revision: Int) {
        loadedQuery = query
        loadedRevision = revision
        page = result
        index = result.index
        jump = null
        if (result.total == 0 && (!filtered || panel == LETTERS)) panel = null
    }

    fun go(to: Int) {
        way = if (to < index) -1 else 1
        jump = to
        request++
    }

    /** Moves a row up or down. False where there is none. One move waits for a read, so a repeat never restarts it. */
    fun step(by: Int): Boolean {
        if (jump != null) return true
        if (by < 0 && row == 0 || by > 0 && (row + 1) * 6 >= (page?.total ?: 0)) return false
        go(if (by < 0) index - 6 else minOf(index + 6, page!!.total - 1))
        return true
    }
}

// How many rows stay at hand on each side of the focused one.
private const val KEPT_ROWS = 5

private val LibrarySort.label get() = when (this) {
    LibrarySort.TITLE -> R.string.sort_title
    LibrarySort.ADDED -> R.string.sort_added
    LibrarySort.DATE -> R.string.sort_date
    LibrarySort.RATING -> R.string.sort_rating
    LibrarySort.LISTED -> R.string.sort_added
}

@Composable
internal fun LibraryContent(
    home: Home, name: String, grid: GridState, above: FocusRequester,
    requester: (String) -> FocusRequester, focused: (String) -> Unit,
    restore: (String) -> Unit, options: (HomeCard) -> Unit, open: (HomeCard) -> Unit,
) {
    val c = LocalColors.current
    val page = grid.page ?: return
    val query = grid.query
    if (page.total == 0 && !grid.filtered) {
        Column(Modifier.fillMaxSize(), horizontalAlignment = Alignment.CenterHorizontally,
            verticalArrangement = Arrangement.spacedBy(8.dp, Alignment.CenterVertically)) {
            Icon(painterResource(R.drawable.ic_launcher_foreground), null, Modifier.size(64.dp), tint = c.primary)
            Headline(stringResource(if (query.listed) R.string.list_empty else R.string.library_empty))
            Note(if (query.listed) stringResource(R.string.list_help) else stringResource(R.string.library_help, home.server.address))
        }
        return
    }
    fun control(key: String) = Modifier.focusRequester(requester(key))
        .onFocusChanged { if (it.isFocused) focused(key) }
    Row(Modifier.fillMaxWidth().height(46.dp), verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(10.dp)) {
        Row(Modifier.weight(1f), verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(10.dp)) {
            Text(name, Modifier.weight(1f, fill = false), color = c.ink, style = TvType.headlineLarge,
                maxLines = 1, overflow = TextOverflow.Ellipsis)
            Note(pluralStringResource(R.plurals.library_items, page.total, page.total))
        }
        grid.chips.forEachIndexed { i, key ->
            val label = when (key) {
                SORT -> stringResource(R.string.library_sort, stringResource(query.sort.label))
                GENRE -> query.genre?.let { stringResource(R.string.genre_choice, it) } ?: stringResource(R.string.genre)
                UNWATCHED -> stringResource(R.string.unwatched)
                ALL -> stringResource(R.string.list_all)
                FILMS -> stringResource(R.string.list_films)
                SHOWS -> stringResource(R.string.list_shows)
                else -> stringResource(R.string.jump_letter)
            }
            val type = when (key) { FILMS -> ItemType.MOVIE; SHOWS -> ItemType.SERIES; else -> null }
            val narrows = key == ALL || type != null
            val active = key == UNWATCHED && query.unwatched || key == GENRE && query.genre != null || narrows && query.type == type
            Choice(control(key).height(40.dp).widthIn(max = 194.dp).focusProperties {
                up = above
                down = grid.target?.let(requester) ?: FocusRequester.Cancel
                left = grid.chips.getOrNull(i - 1)?.let(requester) ?: FocusRequester.Cancel
                right = grid.chips.getOrNull(i + 1)?.let(requester) ?: FocusRequester.Cancel
            }, active, pill = true, click = {
                if (key == UNWATCHED) grid.query = query.copy(unwatched = !query.unwatched)
                else if (narrows) grid.query = query.copy(type = type)
                else {
                    grid.opener = key
                    grid.panel = key
                }
            }) { color ->
                if (key == LETTERS) Icon(painterResource(R.drawable.ic_letters), label, Modifier.size(20.dp), tint = color)
                else {
                    if (active) Icon(painterResource(R.drawable.ic_check), null, Modifier.size(16.dp), tint = color)
                    Text(label, Modifier.widthIn(max = if (key == SORT) 145.dp else 115.dp), style = TvType.labelLarge, color = color,
                        maxLines = 1, overflow = TextOverflow.Ellipsis)
                    if (key != UNWATCHED && !narrows) Icon(painterResource(R.drawable.ic_chev_down), null, Modifier.size(16.dp), tint = color)
                }
            }
        }
    }
    if (page.total == 0) {
        Column(Modifier.fillMaxSize(), horizontalAlignment = Alignment.CenterHorizontally,
            verticalArrangement = Arrangement.spacedBy(16.dp, Alignment.CenterVertically)) {
            Headline(stringResource(if (query.unwatched) R.string.nothing_unwatched else R.string.no_matches, name))
            TvButton(stringResource(R.string.show_everything), control(CLEAR).focusProperties {
                up = requester(if (query.listed) SORT else UNWATCHED)
                down = FocusRequester.Cancel
            }, ButtonKind.Tonal) {
                grid.query = query.copy(unwatched = false, genre = null, type = null)
                grid.go(0)
            }
        }
    } else {
        PosterRows(home, grid, requester, focused, options, open)
    }
    if (grid.panel != null) GridPanel(grid) {
        grid.panel = null
        restore(grid.opener)
    }
}

@Composable
private fun PosterRows(home: Home, grid: GridState, requester: (String) -> FocusRequester,
    focused: (String) -> Unit, options: (HomeCard) -> Unit, open: (HomeCard) -> Unit) {
    val page = grid.page ?: return
    val row = grid.row
    val shift = remember { Animatable(0f) }
    val top = row * 6 - page.offset
    val before = if (top >= 6) 6 else 0
    var previous by remember { mutableIntStateOf(row) }
    LaunchedEffect(row) {
        val distance = row - previous
        previous = row
        if (distance == 1 || distance == -1) {
            shift.snapTo(distance * 304f)
            shift.animateTo(0f, tween(180))
        } else shift.snapTo(0f)
    }
    Box(Modifier.fillMaxSize().clipToBounds()) {
        Column(Modifier.offset { IntOffset(0, (shift.value - if (before == 0) 0 else 304).dp.roundToPx()) }
            .wrapContentHeight(Alignment.Top, unbounded = true),
            verticalArrangement = Arrangement.spacedBy(28.dp)) {
            page.cards.drop(top - before).take(before + 12).chunked(6).forEachIndexed { line, cards ->
                // A row that moves up or down a line stays composed. Without this each would take the posters of another.
                androidx.compose.runtime.key(row - before / 6 + line) {
                Row(Modifier.height(276.dp), horizontalArrangement = Arrangement.spacedBy(14.dp)) {
                    cards.forEachIndexed { col, entry ->
                        val key = poster(entry)
                        val modifier = if (line * 6 != before) Modifier.focusProperties { canFocus = false } else
                            Modifier.focusRequester(requester(key)).focusProperties {
                                canFocus = true
                                up = if (row == 0) requester(grid.chips.first()) else FocusRequester.Cancel
                                down = FocusRequester.Cancel
                                left = cards.getOrNull(col - 1)?.let { requester(poster(it)) } ?: FocusRequester.Cancel
                                right = cards.getOrNull(col + 1)?.let { requester(poster(it)) } ?: FocusRequester.Cancel
                            }.onFocusChanged {
                                if (it.isFocused) {
                                    grid.index = row * 6 + col
                                    focused(key)
                                }
                            }.onPreviewKeyEvent {
                                it.type == KeyEventType.KeyDown && when (it.key) {
                                    Key.DirectionUp -> grid.step(-1)
                                    Key.DirectionDown -> grid.step(1)
                                    else -> false
                                }
                            }
                        // A recycled slot can still hold focus when the next row replaces it.
                        // Give the new poster its own focus event and restoration key.
                        androidx.compose.runtime.key(key) {
                            HomeTile(home, entry, HomeRow.Recent, modifier, { options(entry) }) { open(entry) }
                        }
                    }
                }
                }
            }
        }
    }
}

@Composable
internal fun Choice(modifier: Modifier, checked: Boolean, pill: Boolean = false, click: () -> Unit,
    content: @Composable RowScope.(androidx.compose.ui.graphics.Color) -> Unit) {
    val c = LocalColors.current
    var focused by remember { mutableStateOf(false) }
    val shape = if (pill) CircleShape else ControlShape
    val fill = when {
        focused -> c.focus
        checked && pill -> c.primaryContainer
        else -> c.surface3
    }
    Row(modifier.focusProperties { canFocus = true }.background(fill, shape).onFocusChanged { focused = it.isFocused }
        .semantics { selected = checked }
        .clickable(interactionSource = remember { MutableInteractionSource() }, indication = null,
            role = Role.Button, onClick = click)
        .padding(horizontal = if (pill) 10.dp else 8.dp),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(6.dp, Alignment.CenterHorizontally)) {
        content(if (focused) c.onFocus else if (checked && pill) c.onPrimaryContainer else c.ink)
    }
}

@Composable
private fun GridPanel(grid: GridState, dismiss: () -> Unit) {
    val c = LocalColors.current
    val page = grid.page ?: return
    val query = grid.query
    val panel = grid.panel
    val letters = panel == LETTERS
    val back = {
        if (panel == GENRE && grid.opener == SORT) grid.panel = SORT else dismiss()
    }
    val title = stringResource(when (panel) {
        LETTERS -> R.string.jump_letter
        GENRE -> R.string.genre
        else -> if (query.listed) R.string.sort else R.string.sort_filter
    })
    SidePanel(title, back, width = if (letters) 372.dp else 400.dp,
        padding = if (letters) PaddingValues(start = 24.dp, end = 48.dp, top = 32.dp, bottom = 32.dp) else SafeArea,
        focus = panel) { first ->
        val initialSort = remember { query.sort }
        val initialGenre = remember(panel) { query.genre }
        var returning by remember { mutableStateOf(false) }
        @Composable
        fun option(text: String, selected: Boolean, initial: Boolean, count: Int? = null,
            switch: Boolean = false, menu: Boolean = false, choose: () -> Unit) {
            Choice(Modifier.fillMaxWidth().height(44.dp)
                .then(if (initial) Modifier.focusRequester(first) else Modifier), selected, click = choose) { ink ->
                Text(text, Modifier.weight(1f), color = ink, style = TvType.titleSmall,
                    maxLines = 1, overflow = TextOverflow.Ellipsis)
                if (count != null) Text(count.toString(), color = ink, style = TvType.bodyMedium)
                when {
                    menu -> Icon(painterResource(R.drawable.ic_chev_right), null, Modifier.size(20.dp), tint = ink)
                    switch -> Box(Modifier.size(34.dp, 20.dp).border(2.dp, ink, CircleShape).padding(4.dp),
                        contentAlignment = if (selected) Alignment.CenterEnd else Alignment.CenterStart) {
                        Box(Modifier.size(12.dp).background(ink, CircleShape))
                    }
                    else -> Box(Modifier.size(18.dp).border(2.dp, ink, CircleShape).padding(4.dp)) {
                        if (selected) Box(Modifier.fillMaxSize().background(ink, CircleShape))
                    }
                }
            }
        }
        when (panel) {
            LETTERS -> {
                Note(stringResource(R.string.letters_help))
                val start = page.letters.entries.lastOrNull { it.value <= grid.index }?.key
                val keys = "#ABCDEFGHIJKLMNOPQRSTUVWXYZ" + if ("~" in page.letters) "~" else ""
                keys.chunked(6).forEach { row ->
                    Row(horizontalArrangement = Arrangement.spacedBy(7.dp)) {
                        row.forEach { char ->
                            val letter = char.toString()
                            val offset = page.letters[letter]
                            val modifier = Modifier.size(44.dp)
                            if (offset == null) {
                                Box(modifier.semantics { disabled() }, contentAlignment = Alignment.Center) {
                                    Text(letter, color = c.muted.copy(alpha = 0.45f), style = TvType.titleMedium)
                                }
                            } else Choice(if (letter == start) modifier.focusRequester(first) else modifier,
                                false, click = { dismiss(); grid.go(offset) }) { ink ->
                                Text(letter, color = ink, style = TvType.titleMedium)
                            }
                        }
                    }
                }
            }
            GENRE -> {
                option(stringResource(R.string.all_genres), query.genre == null, initialGenre !in page.genres) {
                    grid.query = query.copy(genre = null)
                }
                page.genres.forEach { (name, count) ->
                    option(name, query.genre == name, initialGenre == name, count) {
                        grid.query = query.copy(genre = name)
                    }
                }
            }
            else -> {
                Note(stringResource(R.string.sort_by))
                val sorts = if (query.listed) listOf(LibrarySort.LISTED, LibrarySort.TITLE)
                    else LibrarySort.entries - LibrarySort.LISTED
                sorts.forEach { sort ->
                    option(stringResource(sort.label), query.sort == sort, !returning && initialSort == sort) {
                        grid.query = query.copy(sort = sort)
                    }
                }
                if (!query.listed) {
                    Note(stringResource(R.string.show_filter))
                    option(stringResource(R.string.unwatched_only), query.unwatched, false, switch = true) {
                        grid.query = query.copy(unwatched = !query.unwatched)
                    }
                    option(stringResource(R.string.genre_choice, query.genre ?: stringResource(R.string.all_genres)),
                        false, returning, menu = true) {
                        returning = true
                        grid.panel = GENRE
                    }
                }
            }
        }
    }
}
