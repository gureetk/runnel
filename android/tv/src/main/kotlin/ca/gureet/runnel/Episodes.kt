// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel

import androidx.compose.foundation.*
import androidx.compose.foundation.layout.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.alpha
import androidx.compose.ui.draw.clipToBounds
import androidx.compose.ui.focus.*
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.res.pluralStringResource
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.tv.material3.Icon
import androidx.tv.material3.Text
import ca.gureet.runnel.core.*

@Composable
internal fun SeasonBar(page: ItemPage, selected: Season, top: Boolean, focusChips: Boolean,
    select: (Season) -> Unit, mark: () -> Unit) {
    val focus = remember { FocusRequester() }
    var focusedChip by remember { mutableStateOf<Long?>(null) }
    LaunchedEffect(focusChips) {
        if (focusChips) focus.requestFocus()
    }
    // Arrows move focus without selecting. Leave a surviving chip or the mark button alone.
    LaunchedEffect(page.seasons) {
        if (focusChips && focusedChip != null && page.seasons.none { it.id == focusedChip }) {
            focus.requestFocus()
        }
    }
    Row(Modifier.fillMaxWidth().padding(top = if (top) 423.dp else 48.dp),
        horizontalArrangement = Arrangement.spacedBy(12.dp)) {
        Row(Modifier.weight(1f).horizontalScroll(rememberScrollState()), horizontalArrangement = Arrangement.spacedBy(10.dp)) {
            for (season in page.seasons) key(season.id) {
                val active = season.id == selected.id
                val title = if (season.number == 0) stringResource(R.string.specials)
                    else stringResource(R.string.season, season.number)
                val count = if (season.number == 0 || season.unplayed == 0) "" else
                    " · " + pluralStringResource(R.plurals.unplayed_count, season.unplayed, season.unplayed)
                val modifier = if (active) Modifier.focusRequester(focus) else Modifier
                Choice(modifier.height(40.dp).focusProperties { canFocus = focusChips }
                    .onFocusChanged { if (it.isFocused) focusedChip = season.id },
                    active, pill = true, click = { select(season) }) { ink ->
                    if (active) Icon(painterResource(R.drawable.ic_check), null, Modifier.size(18.dp), tint = ink)
                    Text(title + count, style = TvType.labelLarge, color = ink)
                }
            }
        }
        if (!top) {
            val label = when {
                selected.number == 0 && selected.unplayed == 0 -> R.string.specials_unplayed
                selected.number == 0 -> R.string.specials_played
                selected.unplayed == 0 -> R.string.season_unplayed
                else -> R.string.season_played
            }
            TvButton(stringResource(label, selected.number),
                Modifier.focusProperties { canFocus = focusChips }.onFocusChanged { if (it.isFocused) focusedChip = null }, kind = ButtonKind.Tonal,
                icon = R.drawable.ic_check, onClick = mark)
        }
    }
}

@Composable
internal fun EpisodeRows(home: Home, rows: List<Episode>, target: Episode, focus: FocusRequester,
    chips: Boolean, play: (Episode) -> Unit, hold: (Episode) -> Unit) {
    // Keep the preceding episode in view where possible. Only compose the visible window.
    val start = (rows.indexOf(target) - 1).coerceAtLeast(0)
    Column(Modifier.padding(top = if (chips) 108.dp else 48.dp).fillMaxSize()
        .clipToBounds().wrapContentHeight(Alignment.Top, unbounded = true),
        verticalArrangement = Arrangement.spacedBy(8.dp)) {
        for (episode in rows.subList(start, minOf(rows.size, start + 3))) key(episode.id) {
            val modifier = if (episode == target) Modifier.focusRequester(focus) else Modifier
            EpisodeItem(home, episode, modifier, { play(episode) }) { hold(episode) }
        }
    }
}

@Composable
private fun EpisodeItem(home: Home, episode: Episode, modifier: Modifier, play: () -> Unit, hold: () -> Unit) {
    val c = LocalColors.current
    var focused by remember { mutableStateOf(false) }
    val fill = if (focused) Modifier.background(c.surface3, ControlShape).border(4.dp, c.focus, ControlShape) else Modifier
    Row(modifier.fillMaxWidth().height(132.dp).then(fill).focusProperties { canFocus = true }
        .onFocusChanged { focused = it.isFocused }.card(play, hold).padding(10.dp),
        horizontalArrangement = Arrangement.spacedBy(16.dp), verticalAlignment = Alignment.CenterVertically) {
        Box(Modifier.width(200.dp).fillMaxHeight()) {
            Artwork(home, episode.thumb, 200.dp, Modifier.fillMaxSize().alpha(if (episode.available) 1f else 0.4f))
            val badge = Modifier.align(Alignment.TopEnd).padding(8.dp)
            if (!episode.available) IconBadge(R.drawable.ic_disk_off, R.string.unavailable, badge, away = true)
            else if (episode.played) IconBadge(R.drawable.ic_check, R.string.played, badge)
            val runtime = episode.runtimeMs ?: 0
            if (episode.positionMs > 0 && runtime > 0) {
                ArtworkProgress(episode.positionMs.toFloat() / runtime, Modifier.align(Alignment.BottomCenter))
            }
        }
        Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
            Text(episode.heading(), style = TvType.titleSmall, color = c.ink, maxLines = 1, overflow = TextOverflow.Ellipsis)
            Text(episode.meta(), style = TvType.bodyMedium.tabular, color = c.muted, maxLines = 1)
            Text(episode.overview.orEmpty(), style = TvType.bodyMedium, color = c.ink,
                maxLines = 2, overflow = TextOverflow.Ellipsis)
        }
    }
}

/** An episode has no page of its own, but it has a card's menu. */
internal fun Episode.asCard(series: HomeCard) = HomeCard(ItemCard(id, ItemType.EPISODE, series.card.libraryId,
    title = title, runtimeMs = runtimeMs, seriesId = series.card.id, seasonId = seasonId, seriesTitle = series.card.title,
    season = season, episode = number, episodeEnd = end, absolute = absolute, available = available, seq = 0),
    ChangedState(id, positionMs, played, seq = 0))
