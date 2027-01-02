// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel

import androidx.compose.foundation.*
import androidx.compose.foundation.gestures.LocalBringIntoViewSpec
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.LazyListState
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.focus.*
import androidx.compose.ui.input.key.onPreviewKeyEvent
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.res.pluralStringResource
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.*
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.tv.material3.Icon
import androidx.tv.material3.Text
import ca.gureet.runnel.core.*
import kotlinx.coroutines.delay

/** What Search reads: the server's answer to a text, and the copy's genres. */
internal interface Browse {
    /** Null when the server did not answer. */
    suspend fun search(text: String): SearchResults? = SearchResults(emptyList())
    suspend fun genres(): List<Genre> = emptyList()
    /** Gets what the copy lacks. False when that can't be done now. */
    fun catchUp(): Boolean = false
}

internal object NoBrowse : Browse

/** The text, what was found and where the focus is. It is kept while the person uses the app. */
internal class SearchState {
    var text by mutableStateOf("")
    var found by mutableStateOf<SearchResults?>(null)
    /** The text that [found] answers. */
    var answered by mutableStateOf<String?>(null)
    var failed by mutableStateOf(false)
    var genres by mutableStateOf<List<Genre>?>(null)
    val keyboard = KeyboardPlace()
    /** Goes to the key that the focus left for the results. */
    val back = FocusRequester()
    /** The card or genre that has the focus, or null while the keyboard has it. */
    var tile by mutableStateOf<String?>(null)
    var list by mutableStateOf(LazyListState())
    /** The text whose results the copy did not have, so that it is caught up once for each. */
    var caughtUp: String? = null
    /** Titles were found that are on their way to the copy. */
    var coming by mutableStateOf(false)

    fun type(text: String) {
        if (text.isBlank() != this.text.isBlank()) list = LazyListState()
        this.text = text.take(100)
    }
}

// The server matches any part of a title from three letters on. A short wait lets a quick hand finish.
private const val TYPING_MS = 150L

/** [body] goes to what has the focus here, or had it last. */
@Composable
internal fun SearchContent(home: Home, state: SearchState, browse: Browse, revision: Int, synced: () -> Int, active: Boolean,
    body: FocusRequester, above: FocusRequester, focused: () -> Unit, options: (HomeCard) -> Unit,
    openGenre: (Genre) -> Unit, open: (HomeCard) -> Unit) {
    val c = LocalColors.current
    val text = state.text.trim()
    LaunchedEffect(text, revision, home.serverAway) {
        if (text.isEmpty()) {
            state.found = null
            state.answered = null
            state.failed = false
            state.genres = browse.genres()
            return@LaunchedEffect
        }
        if (state.answered != text) delay(TYPING_MS)
        untilAnswered(synced) {
            val found = browse.search(text)
            state.failed = found == null
            // What was found for this text stays while the server is away.
            if (found == null) {
                state.coming = false
                if (state.answered != text) state.found = null
                return@untilAnswered false
            }
            // The best answers are at the top, wherever the last ones were scrolled to.
            if (state.answered != text) state.list = LazyListState()
            state.found = found
            state.answered = text
            state.coming = found.missing && state.caughtUp != text && browse.catchUp()
            state.caughtUp = text.takeIf { found.missing }
            // The sync that is to bring a title can be the one that says it is not coming.
            !state.coming
        }
    }
    val cards = state.found?.cards.orEmpty()
    val genres = if (text.isEmpty()) state.genres.orEmpty() else emptyList()
    val tiles = if (text.isEmpty()) genres.map { "genre:${it.name}" } else cards.map { "card:${it.card.id}" }
    val columns = if (text.isEmpty()) 2 else 3
    val tile = state.tile?.takeIf { it in tiles }
    // A tile can move to another row, or go. By the time the effect runs, Android has given its
    // focus to something else. The keyboard is always there.
    val held = state.tile?.takeIf { active }
    LaunchedEffect(tiles, state.list) {
        if (held == null) {
            if (tile == null) state.tile = null
            return@LaunchedEffect
        }
        state.tile = tile
        if (tile != null) {
            val row = tiles.indexOf(tile) / columns
            if (state.list.layoutInfo.visibleItemsInfo.none { it.index == row }) state.list.scrollToItem(row)
        }
        withFrameNanos {}
        body.requestFocus()
    }
    val beside = remember { FocusRequester() }
    val first by remember(state.list) { derivedStateOf { state.list.firstVisibleItemIndex } }

    @Composable
    fun tileModifier(index: Int, key: String): Modifier {
        val column = index % columns
        return Modifier.then(if (key == tile) Modifier.focusRequester(body) else Modifier)
            .then(if (index == first * columns) Modifier.focusRequester(beside) else Modifier)
            .focusProperties {
                canFocus = true
                if (column == 0) left = state.back
                if (column == columns - 1 || index == tiles.lastIndex) right = FocusRequester.Cancel
                if (index < columns) up = above
                if (index / columns == tiles.lastIndex / columns) down = FocusRequester.Cancel
            }.onFocusChanged {
                if (it.isFocused) {
                    state.tile = key
                    focused()
                }
            }
    }

    Row(Modifier.fillMaxSize().padding(top = 12.dp).onPreviewKeyEvent { event ->
        val key = typed(event) ?: return@onPreviewKeyEvent false
        // The results are about to be others. The next letter is typed on the keyboard.
        if (state.tile != null) state.back.requestFocus()
        when (key) {
            '\b' -> state.type(state.text.dropLast(1))
            else -> state.type(state.text + key)
        }
        true
    }, horizontalArrangement = Arrangement.spacedBy(49.dp)) {
        Column(Modifier.width(405.dp), verticalArrangement = Arrangement.spacedBy(20.dp)) {
            val spoken = stringResource(R.string.search_text, state.text)
            Row(Modifier.fillMaxWidth().height(40.dp).background(c.surface2, CircleShape).padding(horizontal = 16.dp)
                .clearAndSetSemantics {
                    contentDescription = spoken
                    liveRegion = LiveRegionMode.Polite
                }, verticalAlignment = Alignment.CenterVertically) {
                Icon(painterResource(R.drawable.ic_search), null, Modifier.size(24.dp), tint = c.muted)
                Spacer(Modifier.width(10.dp))
                if (state.text.isEmpty()) Text(stringResource(R.string.search_hint), color = c.muted, style = TvType.titleLarge, maxLines = 1)
                else {
                    // The end of a long text is where the next letter goes.
                    Box(Modifier.weight(1f, fill = false), contentAlignment = Alignment.CenterEnd) {
                        Text(state.text, color = c.ink, style = TvType.titleLarge, maxLines = 1,
                            overflow = TextOverflow.StartEllipsis)
                    }
                    Box(Modifier.padding(start = 2.dp).size(1.5.dp, 24.dp).background(c.primary))
                }
            }
            Keyboard(state.keyboard, Modifier.focusRequester(state.back)
                .then(if (tile == null) Modifier.focusRequester(body) else Modifier), above, beside.takeIf { tiles.isNotEmpty() },
                { state.tile = null; focused() }, { state.type(state.text + it) },
                { state.type(state.text.dropLast(1)) }, { state.type("") })
        }
        Column(Modifier.weight(1f).fillMaxHeight(), verticalArrangement = Arrangement.spacedBy(14.dp)) {
            if (state.failed) Banner(stringResource(R.string.search_away), icon = R.drawable.ic_cloud_off)
            when {
                text.isEmpty() && genres.isEmpty() -> Unit
                text.isNotEmpty() && state.found == null -> Unit
                text.isNotEmpty() && cards.isEmpty() && state.coming -> Note(stringResource(R.string.search_coming))
                text.isNotEmpty() && cards.isEmpty() -> Column(Modifier.fillMaxWidth().padding(top = 80.dp),
                    horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(8.dp)) {
                    Icon(painterResource(R.drawable.ic_search), null, Modifier.size(40.dp), tint = c.muted)
                    Text(stringResource(R.string.search_none, state.answered.orEmpty()), color = c.ink, style = TvType.titleLarge,
                        maxLines = 1, overflow = TextOverflow.Ellipsis)
                    Note(stringResource(R.string.search_none_help))
                }
                else -> {
                    Row(verticalAlignment = Alignment.Bottom, horizontalArrangement = Arrangement.spacedBy(10.dp)) {
                        Text(stringResource(if (text.isEmpty()) R.string.browse_genre else R.string.results),
                            Modifier.semantics { heading() }, color = c.ink, style = TvType.titleMedium)
                        if (text.isNotEmpty()) Text(if (state.found?.more == true) stringResource(R.string.or_more, cards.size) else cards.size.toString(),
                            color = c.muted, style = TvType.bodyMedium.tabular)
                    }
                    CompositionLocalProvider(LocalBringIntoViewSpec provides RowStart) {
                        LazyColumn(state = state.list, verticalArrangement = Arrangement.spacedBy(if (text.isEmpty()) 14.dp else 20.dp),
                            modifier = Modifier.fillMaxSize()) {
                            itemsIndexed(tiles.chunked(columns), { _, row -> row.first() }) { line, row ->
                                Row(horizontalArrangement = Arrangement.spacedBy(14.dp)) {
                                    row.forEachIndexed { column, key ->
                                        val index = line * columns + column
                                        key(key) {
                                            if (text.isEmpty()) GenreTile(genres[index], tileModifier(index, key)) { openGenre(genres[index]) }
                                            else HomeTile(home, cards[index], HomeRow.Recent, tileModifier(index, key),
                                                { options(cards[index]) }, about(cards[index].card), 124.dp) { open(cards[index]) }
                                        }
                                    }
                                }
                            }
                        }
                    }
                }
            }
        }
    }
}

@Composable
private fun about(card: ItemCard): String = when (card.type) {
    ItemType.SERIES -> {
        val seasons = card.counts?.seasons ?: 0
        listOfNotNull(stringResource(R.string.series_kind),
            if (seasons > 0) pluralStringResource(R.plurals.season_count, seasons, seasons) else card.year?.toString())
    }
    ItemType.VIDEO -> listOfNotNull(stringResource(R.string.video_kind), card.year?.toString())
    else -> listOfNotNull(stringResource(R.string.film_kind), card.year?.toString())
}.joinToString(" · ")

@Composable
private fun GenreTile(genre: Genre, modifier: Modifier, open: () -> Unit) {
    val c = LocalColors.current
    var focused by remember { mutableStateOf(false) }
    Column(modifier.size(198.dp, 60.dp).onFocusChanged { focused = it.isFocused }.card(open, null)
        .background(if (focused) c.focus else c.surface2, ControlShape).padding(horizontal = 16.dp)
        .semantics(mergeDescendants = true) {}, verticalArrangement = Arrangement.Center) {
        Text(genre.name, color = if (focused) c.onFocus else c.ink, style = TvType.titleSmall, maxLines = 1, overflow = TextOverflow.Ellipsis)
        Text(genre.items.toString(), color = if (focused) c.onFocus else c.muted, style = TvType.bodyMedium.tabular)
    }
}
