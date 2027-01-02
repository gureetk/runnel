// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel

import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.runtime.*
import androidx.compose.ui.Modifier
import androidx.compose.ui.input.key.*
import androidx.compose.ui.layout.onGloballyPositioned
import androidx.compose.ui.layout.positionInParent
import androidx.compose.ui.res.pluralStringResource
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.tv.material3.Text
import ca.gureet.runnel.core.*
import kotlin.math.roundToInt

private const val SEE_ALL = "see-all"

/** A genre that several libraries have: a row for each, which ends in that library's filtered grid. */
@Composable
internal fun GenreScreen(home: Home, genre: Genre, revision: Int, place: DetailPlace, details: Details,
    loadGrid: suspend (GridQuery, Int, Long?) -> GridPage?, open: (HomeCard) -> Unit,
    openLibrary: (Long, String) -> Unit, close: () -> Unit, change: (PageChange) -> Unit) {
    val c = LocalColors.current
    val actions = rememberCardActions(home, details, change)
    var found by remember { mutableStateOf<Map<Long, GridPage>?>(null) }
    val libraries = home.libraries.filter { it.id in genre.libraries }
    LaunchedEffect(revision, libraries.map { it.id }) {
        // All at once: the focus would go to the first row that arrives. One that cannot be read stays.
        val read = libraries.associate { it.id to loadGrid(GridQuery(it.id, genre = genre.name), 0, null) }
        found = read.mapValues { (id, page) -> page ?: found?.get(id) ?: GridPage() }
        if (read.values.all { it?.total == 0 }) close()
    }
    val pages = found.orEmpty()
    val rows = libraries.filter { (pages[it.id]?.total ?: 0) > 0 }
    // The row's library can lose its last title. The one after it takes its place, or the last.
    val order = home.libraries.map { it.id }
    val at = order.indexOf(place.library)
    val row = rows.indexOfFirst { order.indexOf(it.id) >= at }.let { if (it < 0) maxOf(0, rows.lastIndex) else it }
    val scroll = rememberScrollState()
    val tops = remember { mutableStateMapOf<Long, Int>() }
    val top = rows.getOrNull(row)?.let { tops[it.id] }
    LaunchedEffect(row, top) { if (top != null) scroll.animateScrollTo(if (row == 0) 0 else top) }
    Column(Modifier.fillMaxSize().onPreviewKeyEvent { event ->
        if (event.type != KeyEventType.KeyDown || event.key != Key.DirectionDown && event.key != Key.DirectionUp) return@onPreviewKeyEvent false
        place.library = rows.getOrNull((row + if (event.key == Key.DirectionDown) 1 else -1).coerceIn(0, maxOf(0, rows.lastIndex)))?.id
        true
    }.verticalScroll(scroll), verticalArrangement = Arrangement.spacedBy(20.dp)) {
        Row(Modifier.padding(top = 9.dp), horizontalArrangement = Arrangement.spacedBy(12.dp),
            verticalAlignment = androidx.compose.ui.Alignment.Bottom) {
            Text(genre.name, color = c.ink, style = TvType.headlineLarge, maxLines = 1, overflow = TextOverflow.Ellipsis)
            val total = rows.sumOf { pages[it.id]?.total ?: 0 }
            if (total > 0) Text(pluralStringResource(R.plurals.title_count, total, total), color = c.muted, style = TvType.bodyLarge)
        }
        rows.forEachIndexed { index, library ->
            key(library.id) {
                val page = pages.getValue(library.id)
                val cards: List<HomeCard?> = if (page.total > 20) page.cards.take(20) + null else page.cards
                CardRow(library.name, cards, { _, it -> it?.card?.id?.toString() ?: SEE_ALL }, index == row,
                    place.rows[library.id], { place.rows[library.id] = it },
                    Modifier.onGloballyPositioned { tops[library.id] = it.positionInParent().y.roundToInt() }) { _, entry, modifier ->
                    if (entry == null) SeeAll(modifier) { openLibrary(library.id, genre.name) }
                    // The screen shows less than two rows. Those further away wait with their pictures.
                    else HomeTile(home, entry, HomeRow.Recent, modifier, { actions.menu = entry }, load = index in row - 1..row + 1) { open(entry) }
                }
            }
        }
    }
    CardPanels(actions)
}
