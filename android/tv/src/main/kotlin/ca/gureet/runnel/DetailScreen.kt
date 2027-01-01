// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel

import androidx.compose.foundation.*
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.alpha
import androidx.compose.ui.focus.*
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.input.key.*
import androidx.compose.ui.res.*
import androidx.compose.ui.semantics.*
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.window.Dialog
import androidx.compose.ui.window.DialogProperties
import androidx.tv.material3.Icon
import androidx.tv.material3.Text
import ca.gureet.runnel.core.*

internal data class PageChange(val id: Long, val kind: ItemChange, val value: Boolean)

private enum class Area { Actions, Seasons, Episodes }

@Composable
internal fun DetailScreen(home: Home, page: ItemPage, initialEpisode: Long?, change: (PageChange) -> Unit) {
    val card = page.item.card
    val series = card.type == ItemType.SERIES
    val initial = remember { page.episodes.find { it.id == initialEpisode } }
    var area by remember { mutableStateOf(if (initial == null) Area.Actions else Area.Episodes) }
    var episodeId by remember { mutableStateOf(initial?.id) }
    var seasonId by remember { mutableStateOf(initial?.seasonId) }
    var options by remember { mutableStateOf<Long?>(null) }
    var confirm by remember { mutableStateOf<Boolean?>(null) }
    var notice by remember { mutableStateOf<Int?>(null) }
    val main = remember { FocusRequester() }
    val row = remember { FocusRequester() }
    // Follow resume until the viewer chooses a season or an episode. Keep that id through
    // insertions, reordering and edits. A removed episode cannot leave an orphaned panel.
    val current = page.episodes.find { it.id == episodeId }
    val season = page.seasons.find { it.id == (current?.seasonId ?: seasonId) }
        ?: page.seasons.find { it.id == page.resume?.seasonId } ?: page.seasons.firstOrNull()
    val rows = if (page.absolute) page.episodes else season?.episodes.orEmpty()
    val target = current ?: page.resume?.takeIf { it in rows } ?: rows.firstOrNull()
    val showChips = !page.absolute && season != null
    val panel = options?.let { id -> rows.find { it.id == id } }
    LaunchedEffect(area) {
        if (area == Area.Actions) {
            // Down from the header follows the current action, even after a mark changed it.
            seasonId = null
            episodeId = null
            main.requestFocus()
        }
    }
    LaunchedEffect(area, target?.id.takeIf { area == Area.Episodes }, season?.id, showChips) {
        if (options != panel?.id) options = null
        when {
            area == Area.Actions -> Unit
            target == null -> { episodeId = null; area = Area.Actions }
            area == Area.Seasons && !page.absolute && season != null -> seasonId = season.id
            else -> {
                area = Area.Episodes
                episodeId = target.id
                row.requestFocus()
            }
        }
    }

    fun play(available: Boolean) {
        notice = when {
            !available -> R.string.episode_away
            home.serverAway -> R.string.server_away
            else -> R.string.play_later
        }
    }
    fun submit(request: PageChange) {
        if (home.serverAway) notice = R.string.server_away else change(request)
    }
    val mark = when {
        series && page.played -> R.string.series_unplayed
        series -> R.string.series_played
        page.played -> R.string.mark_unplayed
        else -> R.string.mark_played
    }
    Box(Modifier.fillMaxSize().onPreviewKeyEvent { event ->
        if (event.type != KeyEventType.KeyDown) return@onPreviewKeyEvent false
        val down = event.key == Key.DirectionDown
        if (!down && event.key != Key.DirectionUp) return@onPreviewKeyEvent false
        when (area) {
            Area.Actions -> if (down && target != null) area = if (showChips) Area.Seasons else Area.Episodes
            Area.Seasons -> area = if (down) Area.Episodes else Area.Actions
            Area.Episodes -> {
                val next = rows.getOrNull(rows.indexOf(target) + if (down) 1 else -1)
                if (next != null) episodeId = next.id
                else if (!down) area = if (showChips) Area.Seasons else Area.Actions
            }
        }
        true
    }) {
        val top = area == Area.Actions
        if (top) {
            DetailHeader(home, page, main, stringResource(mark), play = { if (page.playable) play(true) },
                list = { submit(PageChange(card.id, ItemChange.LIST, page.item.listedAt == null)) },
                played = {
                    if (series) confirm = !page.played
                    else submit(PageChange(card.id, ItemChange.PLAYED, !page.played))
                })
        } else {
            Text(card.title, color = LocalColors.current.ink, style = TvType.titleLarge,
                maxLines = 1, overflow = TextOverflow.Ellipsis)
        }
        if (season != null && showChips) {
            SeasonBar(page, season, top, focusChips = area == Area.Seasons, select = {
                seasonId = it.id
                episodeId = null
                area = Area.Seasons
            }, mark = { submit(PageChange(season.id, ItemChange.PLAYED, season.unplayed > 0)) })
        }
        if (!top && target != null) {
            EpisodeRows(home, rows, target, row, showChips, play = { play(it.available) }, hold = { options = it.id })
        }
    }

    panel?.let { episode ->
        EpisodeOptions(card.title, episode, dismiss = { options = null }) {
            options = null
            submit(PageChange(episode.id, ItemChange.PLAYED, !episode.played))
        }
    }
    confirm?.let { value ->
        val label = stringResource(if (value) R.string.series_played else R.string.series_unplayed)
        TvDialog(stringResource(R.string.confirm_series, label), stringResource(R.string.confirm_episodes, card.title),
            stringResource(R.string.safe_cancel), label, { confirm = null }) {
            confirm = null
            submit(PageChange(card.id, ItemChange.PLAYED, value))
        }
    }
    notice?.let { Notice(stringResource(it)) { notice = null } }
}

@Composable
private fun DetailHeader(home: Home, page: ItemPage, main: FocusRequester, mark: String,
    play: () -> Unit, list: () -> Unit, played: () -> Unit) {
    val c = LocalColors.current
    val card = page.item.card
    val series = card.type == ItemType.SERIES
    val listed = page.item.listedAt != null
    val label = stringResource(if (listed) R.string.remove_list else R.string.add_list)
    val clear = c.background.copy(alpha = 0f)
    Box(Modifier.offset(272.dp, (-27).dp).size(640.dp, 360.dp)) {
        Artwork(home, card.images["backdrop"] ?: card.images["thumb"], 640.dp,
            Modifier.fillMaxSize().alpha(if (page.playable) 1f else 0.4f))
        Box(Modifier.fillMaxSize().background(Brush.horizontalGradient(0f to c.background, 0.5f to clear))
            .background(Brush.verticalGradient(0.5f to clear, 1f to c.background)))
    }
    Column(Modifier.padding(top = if (series) 48.dp else 58.dp).width(575.dp)) {
        Text(card.title, color = c.ink, style = TvType.displayLarge, maxLines = 1, overflow = TextOverflow.Ellipsis)
        Row(Modifier.padding(top = 14.dp).height(24.dp), horizontalArrangement = Arrangement.spacedBy(14.dp),
            verticalAlignment = Alignment.CenterVertically) {
            val meta = listOfNotNull(card.year?.toString(), card.runtimeMs?.takeUnless { series }?.let { duration(it) },
                card.counts?.seasons?.takeIf { it > 0 }?.let { pluralStringResource(R.plurals.season_count, it, it) },
                card.counts?.episodes?.takeIf { it > 0 }?.let { pluralStringResource(R.plurals.episode_count, it, it) }, card.contentRating)
            meta.forEach { Text(it, style = TvType.bodyLarge.tabular, color = c.ink, maxLines = 1) }
            card.rating?.let {
                Icon(painterResource(R.drawable.ic_star), null, Modifier.size(16.dp), tint = c.primary)
                Text(it.toString(), style = TvType.bodyLarge.tabular, color = c.ink)
            }
        }
        val count = if (series && page.unplayed > 0)
            pluralStringResource(R.plurals.unplayed_count, page.unplayed, page.unplayed) else null
        Text((card.genres + listOfNotNull(count)).joinToString(" · "), Modifier.padding(top = 14.dp).height(24.dp),
            color = c.muted, style = TvType.bodyLarge, maxLines = 1, overflow = TextOverflow.Ellipsis)
        // Reserve the file facts row even before the server supplies them.
        Row(Modifier.height(60.dp), verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            if (!page.playable) {
                Icon(painterResource(R.drawable.ic_disk_off), null, Modifier.size(20.dp), tint = c.warning)
                Text(stringResource(when (card.type) {
                    ItemType.SERIES -> R.string.episode_away
                    ItemType.VIDEO -> R.string.video_away
                    else -> R.string.film_away
                }), color = c.warning, style = TvType.bodyLarge)
            }
        }
        Row(horizontalArrangement = Arrangement.spacedBy(12.dp)) {
            val disabled = if (page.playable) Modifier else Modifier.semantics { disabled() }
            TvButton(page.actionLabel(), Modifier.focusRequester(main).widthIn(max = 440.dp)
                .then(disabled),
                if (page.playable) ButtonKind.Primary else ButtonKind.Tonal, R.drawable.ic_play, onClick = play)
            RoundAction(label, if (listed) R.drawable.ic_list_on else R.drawable.ic_list_add, listed, list)
            RoundAction(mark, R.drawable.ic_check, page.played, played)
        }
        // Keep the bar above the round buttons' captions even when the action is short.
        Box(Modifier.height(34.dp).padding(top = 6.dp)) {
            val position = page.resume?.positionMs ?: page.item.state?.positionMs ?: 0
            val runtime = page.resume?.runtimeMs ?: card.runtimeMs
            if (runtime != null && position > 0 && runtime > 0) {
                WatchProgress(position, runtime, Modifier.width(160.dp))
            }
        }
        Text(card.overview.orEmpty(), Modifier.width(550.dp), color = c.ink, style = TvType.bodyLarge,
            maxLines = if (series) 4 else 6, overflow = TextOverflow.Ellipsis)
    }
}

@Composable
private fun RoundAction(label: String, icon: Int, checked: Boolean, click: () -> Unit) {
    val c = LocalColors.current
    var active by remember { mutableStateOf(false) }
    Box(Modifier.size(40.dp).onFocusChanged { active = it.isFocused }
        .focusProperties { canFocus = true }.semantics { selected = checked }
        .background(if (active) c.focus else if (checked) c.primaryContainer else c.surface3, CircleShape)
        .clickable(interactionSource = remember { MutableInteractionSource() }, indication = null,
            role = Role.Button, onClick = click), contentAlignment = Alignment.Center) {
        Icon(painterResource(icon), label, Modifier.size(22.dp),
            tint = if (active) c.onFocus else if (checked) c.onPrimaryContainer else c.ink)
        if (active) Text(label, Modifier.offset(y = 42.dp).wrapContentWidth(unbounded = true)
            .clearAndSetSemantics {}, color = c.primary, style = TvType.bodyMedium, maxLines = 1)
    }
}

@Composable
internal fun WatchProgress(position: Long, runtime: Long, modifier: Modifier) {
    val c = LocalColors.current
    Box(modifier.height(4.dp).background(c.surface4, CircleShape)) {
        Box(Modifier.fillMaxWidth((position.toFloat() / runtime).coerceIn(0f, 1f))
            .fillMaxHeight().background(c.primary, CircleShape))
    }
}

@Composable
internal fun Notice(message: String, dismiss: () -> Unit) {
    val c = LocalColors.current
    Dialog(dismiss, DialogProperties(usePlatformDefaultWidth = false)) {
        val focus = remember { FocusRequester() }
        Box(Modifier.fillMaxSize().background(c.scrim).dismissOnBack(dismiss), contentAlignment = Alignment.Center) {
            Column(Modifier.width(480.dp).background(c.surface3, DialogShape).padding(32.dp),
                verticalArrangement = Arrangement.spacedBy(20.dp)) {
                Text(message, style = TvType.bodyLarge, color = c.ink)
                TvButton(stringResource(R.string.dismiss_notice), Modifier.fillMaxWidth().focusRequester(focus), onClick = dismiss)
            }
        }
        LaunchedEffect(Unit) { focus.requestFocus() }
    }
}
