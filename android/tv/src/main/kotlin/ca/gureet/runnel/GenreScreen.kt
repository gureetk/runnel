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
    openLibrary: (Long, String) -> Unit, change: (PageChange) -> Unit) {
    val c = LocalColors.current
    val actions = rememberCardActions(home, details, change)
    val found = remember { mutableStateMapOf<Long, GridPage>() }
    val libraries = home.libraries.filter { it.id in genre.libraries }
    LaunchedEffect(revision, libraries.map { it.id }) {
        for (library in libraries) loadGrid(GridQuery(library.id, genre = genre.name), 0, null)?.let { found[library.id] = it }
    }
    val rows = libraries.filter { (found[it.id]?.total ?: 0) > 0 }
    val row = place.row.coerceIn(0, maxOf(0, rows.lastIndex))
    val scroll = rememberScrollState()
    val tops = remember { mutableStateMapOf<Long, Int>() }
    val top = rows.getOrNull(row)?.let { tops[it.id] }
    LaunchedEffect(row, top) { if (top != null) scroll.animateScrollTo(if (row == 0) 0 else top) }
    Column(Modifier.fillMaxSize().onPreviewKeyEvent { event ->
        if (event.type != KeyEventType.KeyDown || event.key != Key.DirectionDown && event.key != Key.DirectionUp) return@onPreviewKeyEvent false
        place.row = (row + if (event.key == Key.DirectionDown) 1 else -1).coerceIn(0, maxOf(0, rows.lastIndex))
        true
    }.verticalScroll(scroll), verticalArrangement = Arrangement.spacedBy(20.dp)) {
        Row(Modifier.padding(top = 9.dp), horizontalArrangement = Arrangement.spacedBy(12.dp),
            verticalAlignment = androidx.compose.ui.Alignment.Bottom) {
            Text(genre.name, color = c.ink, style = TvType.headlineLarge, maxLines = 1, overflow = TextOverflow.Ellipsis)
            val total = rows.sumOf { found[it.id]?.total ?: 0 }
            if (total > 0) Text(pluralStringResource(R.plurals.title_count, total, total), color = c.muted, style = TvType.bodyLarge)
        }
        rows.forEachIndexed { index, library ->
            key(library.id) {
                val page = found.getValue(library.id)
                val cards: List<HomeCard?> = if (page.total > 20) page.cards.take(20) + null else page.cards
                CardRow(library.name, cards, { _, it -> it?.card?.id?.toString() ?: SEE_ALL }, index == row,
                    place.rows[library.id], { place.rows[library.id] = it },
                    Modifier.onGloballyPositioned { tops[library.id] = it.positionInParent().y.roundToInt() }) { _, entry, modifier ->
                    if (entry == null) SeeAll(modifier) { openLibrary(library.id, genre.name) }
                    else HomeTile(home, entry, HomeRow.Recent, modifier, { actions.menu = entry }) { open(entry) }
                }
            }
        }
    }
    CardPanels(actions)
}
