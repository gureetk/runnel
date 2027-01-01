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

/** The parts of a page that take the focus, from the top down. Up and Down move between them. */
internal enum class Area { Chips, Actions, Seasons, Episodes, People, Films }

/** Where the viewer is on a page. It outlives the page while another is open above it. */
internal class DetailPlace(episode: Long? = null) {
    var area by mutableStateOf(if (episode == null) Area.Actions else Area.Episodes)
    var episode by mutableStateOf(episode)
    var season by mutableStateOf<Long?>(null)
    var person by mutableStateOf<String?>(null)
    var film by mutableStateOf<String?>(null)
    /** On a genre's page: the library whose row has the focus, and the card last focused in each. */
    var library by mutableStateOf<Long?>(null)
    val rows = mutableStateMapOf<Long, String>()
}

@Composable
internal fun DetailScreen(home: Home, page: ItemPage, initialEpisode: Long?,
    place: DetailPlace = remember { DetailPlace(initialEpisode.takeIf { id -> page.episodes.any { it.id == id } }) },
    details: Details = NoDetails, open: (HomeCard) -> Unit = {}, openPerson: (Credit) -> Unit = {},
    change: (PageChange) -> Unit) {
    val card = page.item.card
    val series = card.type == ItemType.SERIES
    val actions = rememberCardActions(home, details, change)
    val main = remember { FocusRequester() }
    val chipRow = remember { FocusRequester() }
    val row = remember { FocusRequester() }
    // Follow resume until the viewer chooses a season or an episode. Keep that id through
    // insertions, reordering and edits. A removed episode cannot leave an orphaned panel.
    val current = page.episodes.find { it.id == place.episode }
    val season = page.seasons.find { it.id == (current?.seasonId ?: place.season) }
        ?: page.seasons.find { it.id == page.resume?.seasonId } ?: page.seasons.firstOrNull()
    val rows = if (page.absolute) page.episodes else season?.episodes.orEmpty()
    val target = current ?: page.resume?.takeIf { it in rows } ?: rows.firstOrNull()
    val showChips = !page.absolute && season != null
    val facts = page.playing?.detail?.let { chips(it, page.playing?.chosen) }.orEmpty().takeIf { page.playable }.orEmpty()
    val people = page.kept?.detail?.credits?.row.orEmpty()
    val areas = Area.entries.filter {
        when (it) {
            Area.Chips -> facts.isNotEmpty()
            Area.Actions -> true
            Area.Seasons -> showChips
            Area.Episodes -> target != null
            Area.People -> people.isNotEmpty()
            Area.Films -> page.films.isNotEmpty()
        }
    }
    val area = place.area.takeIf { it in areas } ?: if (place.area == Area.Seasons && target != null) Area.Episodes else Area.Actions
    GetReady(details, when {
        home.serverAway -> null
        area == Area.Actions && page.playable -> page.playTarget?.first
        area == Area.Episodes -> target?.takeIf { it.available }?.id
        else -> null
    }, page.playing?.chosen)
    LaunchedEffect(area) {
        place.area = area
        when (area) {
            Area.Actions -> {
                // Down from the header follows the current action, even after a mark changed it.
                place.season = null
                place.episode = null
                main.requestFocus()
            }
            Area.Chips -> chipRow.requestFocus()
            else -> Unit
        }
    }
    LaunchedEffect(area, target?.id.takeIf { area == Area.Episodes }, season?.id) {
        if (actions.menu?.card?.type == ItemType.EPISODE && actions.menu?.card?.id != target?.id) actions.menu = null
        when (area) {
            Area.Seasons -> place.season = season?.id
            Area.Episodes -> {
                place.episode = target?.id
                row.requestFocus()
            }
            else -> Unit
        }
    }

    // A control can go while it has the focus, as Versions does when one file is left.
    var focused by remember { mutableStateOf(false) }
    LaunchedEffect(focused, area) {
        if (!focused) when (area) {
            Area.Actions -> main.requestFocus()
            Area.Chips -> chipRow.requestFocus()
            Area.Episodes -> row.requestFocus()
            else -> Unit
        }
    }

    Box(Modifier.fillMaxSize().onFocusChanged { focused = it.hasFocus }.onPreviewKeyEvent { event ->
        if (event.type != KeyEventType.KeyDown) return@onPreviewKeyEvent false
        val down = event.key == Key.DirectionDown
        if (!down && event.key != Key.DirectionUp) return@onPreviewKeyEvent false
        val step = if (down) 1 else -1
        val episode = if (area == Area.Episodes) rows.getOrNull(rows.indexOf(target) + step) else null
        if (episode != null) place.episode = episode.id
        else areas.getOrNull(areas.indexOf(area) + step)?.let { place.area = it }
        true
    }) {
        val top = area == Area.Actions || area == Area.Chips
        if (top) {
            DetailHeader(home, page, actions, facts, main, chipRow, area)
        } else {
            Text(card.title, color = LocalColors.current.ink, style = TvType.titleLarge,
                maxLines = 1, overflow = TextOverflow.Ellipsis)
        }
        if (season != null && showChips && area <= Area.Episodes) {
            SeasonBar(page, season, top, focusChips = area == Area.Seasons, select = {
                place.season = it.id
                place.episode = null
                place.area = Area.Seasons
            }, mark = { actions.submit(season.id, ItemChange.PLAYED, season.unplayed > 0) })
        }
        if (area == Area.Episodes && target != null || area == Area.Seasons && target != null) {
            EpisodeRows(home, rows, target, row, showChips, play = { actions.play(it.id, it.available) },
                hold = { actions.menu = it.asCard(page.item) })
        }
        // The cast waits at the foot of a film's page. The rows come up when they take the focus.
        Column(Modifier.padding(top = if (!top) 48.dp else if (card.type == ItemType.COLLECTION) 293.dp else 413.dp)
            .wrapContentHeight(Alignment.Top, unbounded = true), verticalArrangement = Arrangement.spacedBy(24.dp)) {
            if (people.isNotEmpty() && (area == Area.People || top && !series)) {
                CardRow(stringResource(R.string.cast_crew), people, { i, it ->
                    // Someone can be in both the cast and the crew.
                    "${it.personId}:${people.take(i).count { other -> other.personId == it.personId }}"
                }, area == Area.People,
                    place.person, { place.person = it }) { _, credit, modifier ->
                    PersonCard(home, credit, modifier) { openPerson(credit) }
                }
            }
            if (page.films.isNotEmpty() && (!top || people.isEmpty())) {
                FilmRow(home, page, area == Area.Films, place, actions) {
                    if (it.card.id == card.id) place.area = Area.Actions else open(it)
                }
            }
        }
    }
    CardPanels(actions)
}

/** A collection's films in order, numbered, with each one's progress. */
@Composable
private fun FilmRow(home: Home, page: ItemPage, active: Boolean, place: DetailPlace, actions: CardActions,
    open: (HomeCard) -> Unit) {
    val collection = page.collection
    val cards = page.films + listOfNotNull(collection)
    CardRow(collection?.card?.title ?: stringResource(R.string.films), cards, { _, it -> it.card.id.toString() },
        active, place.film, { place.film = it }) { index, entry, modifier ->
        if (entry == collection) SeeAll(modifier) { open(entry) }
        else HomeTile(home, entry, HomeRow.Recent, modifier, { actions.menu = entry },
            listOfNotNull((index + 1).toString(), entry.card.year?.toString()).joinToString(" · ")) { open(entry) }
    }
}

@Composable
private fun DetailHeader(home: Home, page: ItemPage, actions: CardActions, facts: List<String>,
    main: FocusRequester, chipRow: FocusRequester, area: Area) {
    val c = LocalColors.current
    val card = page.item.card
    val series = card.type == ItemType.SERIES
    val collection = card.type == ItemType.COLLECTION
    val artwork = card.images["backdrop"] ?: card.images["thumb"]
        ?: if (collection) page.films.firstNotNullOfOrNull { it.card.images["backdrop"] } else null
    // A title that has no artwork at all gets a plain tile, and keeps its place when details arrive.
    val bare = artwork == null && card.images["poster"] == null && (series || card.type == ItemType.MOVIE)
    val clear = c.background.copy(alpha = 0f)
    if (bare) NoArtwork(card.title, Modifier.padding(top = 58.dp).size(200.dp, 300.dp), large = true)
    else Box(Modifier.offset(272.dp, (-27).dp).size(640.dp, 360.dp)) {
        Artwork(home, artwork, 640.dp, Modifier.fillMaxSize().alpha(if (page.playable) 1f else 0.4f))
        Box(Modifier.fillMaxSize().background(Brush.horizontalGradient(0f to c.background, 0.5f to clear))
            .background(Brush.verticalGradient(0.5f to clear, 1f to c.background)))
    }
    Column(Modifier.padding(start = if (bare) 252.dp else 0.dp, top = if (series) 48.dp else if (collection) 33.dp else 58.dp)
        .width(575.dp)) {
        if (collection) Row(Modifier.padding(bottom = 14.dp), horizontalArrangement = Arrangement.spacedBy(8.dp),
            verticalAlignment = Alignment.CenterVertically) {
            Icon(painterResource(R.drawable.ic_collection), null, Modifier.size(24.dp), tint = c.muted)
            Text(stringResource(R.string.collection), color = c.muted, style = TvType.bodyLarge)
        }
        Text(card.title, color = c.ink, style = TvType.displayLarge, maxLines = 1, overflow = TextOverflow.Ellipsis)
        Row(Modifier.padding(top = 14.dp).height(24.dp), horizontalArrangement = Arrangement.spacedBy(14.dp),
            verticalAlignment = Alignment.CenterVertically) {
            page.meta().forEach { Text(it, style = TvType.bodyLarge.tabular, color = c.ink, maxLines = 1) }
            card.rating?.let {
                Icon(painterResource(R.drawable.ic_star), null, Modifier.size(16.dp), tint = c.primary)
                Text(it.toString(), style = TvType.bodyLarge.tabular, color = c.ink)
            }
        }
        if (collection) Spacer(Modifier.height(18.dp)) else {
            val count = if (series && page.unplayed > 0)
                pluralStringResource(R.plurals.unplayed_count, page.unplayed, page.unplayed) else null
            Text((card.genres + listOfNotNull(count)).joinToString(" · "), Modifier.padding(top = 14.dp).height(24.dp),
                color = c.muted, style = TvType.bodyLarge, maxLines = 1, overflow = TextOverflow.Ellipsis)
            // The file facts keep their row before the server supplies them.
            Row(Modifier.height(60.dp), verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                if (!page.playable) {
                    Icon(painterResource(R.drawable.ic_disk_off), null, Modifier.size(20.dp), tint = c.warning)
                    Text(stringResource(when (card.type) {
                        ItemType.SERIES -> R.string.episode_away
                        ItemType.VIDEO -> R.string.video_away
                        else -> R.string.film_away
                    }), color = c.warning, style = TvType.bodyLarge)
                } else if (facts.isNotEmpty()) {
                    InfoChips(facts, Modifier.focusRequester(chipRow).focusProperties { canFocus = area == Area.Chips }) {
                        actions.files = page.playingId
                    }
                }
            }
        }
        Row(horizontalArrangement = Arrangement.spacedBy(12.dp)) {
            val focusable = Modifier.focusProperties { canFocus = area == Area.Actions }
            val spoken = page.actionLabel(spoken = true)
            val disabled = if (page.playable) Modifier else Modifier.semantics { disabled() }
            TvButton(page.actionLabel(), focusable.focusRequester(main).widthIn(max = 440.dp).then(disabled)
                .semantics { contentDescription = spoken },
                if (page.playable) ButtonKind.Primary else ButtonKind.Tonal, R.drawable.ic_play) {
                if (page.playable) page.playTarget?.let { (id, fromStart) -> actions.play(id, fromStart = fromStart) }
            }
            if (!series && !collection && page.playable && (page.item.state?.positionMs ?: 0) > 0) {
                RoundAction(stringResource(R.string.play_beginning), R.drawable.ic_restart, false, focusable) {
                    actions.play(card.id, fromStart = true)
                }
            }
            if (!collection) {
                val listed = page.item.listedAt != null
                RoundAction(stringResource(if (listed) R.string.remove_list else R.string.add_list),
                    if (listed) R.drawable.ic_list_on else R.drawable.ic_list_add, listed, focusable) {
                    actions.submit(card.id, ItemChange.LIST, !listed)
                }
            }
            RoundAction(stringResource(card.type.markLabel(!page.played)), R.drawable.ic_check, page.played, focusable) {
                actions.mark(page.item, !page.played)
            }
            val start = page.episodes.firstOrNull { it.season > 0 } ?: page.episodes.firstOrNull()
            // Not where the main button does the same.
            if (series && start != null && (start != page.resume || start.positionMs > 0)) {
                RoundAction(stringResource(R.string.play_first), R.drawable.ic_restart, false, focusable) {
                    actions.play(start.id, start.available, fromStart = true)
                }
            }
            if (!series && page.playable && (page.kept?.detail?.versions?.size ?: 0) > 1) {
                RoundAction(stringResource(R.string.versions), R.drawable.ic_versions, false, focusable) {
                    actions.files = card.id
                }
            }
        }
        // Keep the bar above the round buttons' captions even when the action is short.
        Box(Modifier.height(34.dp).padding(top = 6.dp)) {
            val film = page.nextFilm
            val position = page.resume?.positionMs ?: (film ?: page.item).state?.positionMs ?: 0
            val runtime = page.resume?.runtimeMs ?: (film ?: page.item).card.runtimeMs
            if (runtime != null && position > 0 && runtime > 0) {
                WatchProgress(position, runtime, Modifier.width(160.dp))
            }
        }
        val state = page.kept?.detail?.match?.state
        val waiting = bare && state != null && state != "matched" && state != "manual"
        // Lines for what fits above the cast, the seasons or the films.
        Text(if (waiting && card.overview.isNullOrBlank()) stringResource(R.string.no_details) else card.overview.orEmpty(),
            Modifier.width(550.dp), color = if (waiting) c.muted else c.ink, style = TvType.bodyLarge,
            maxLines = when (card.type) { ItemType.VIDEO -> 6; ItemType.COLLECTION -> 3; else -> 4 },
            overflow = TextOverflow.Ellipsis)
    }
}

@Composable
private fun RoundAction(label: String, icon: Int, checked: Boolean, modifier: Modifier, click: () -> Unit) {
    val c = LocalColors.current
    var active by remember { mutableStateOf(false) }
    Box(modifier.size(40.dp).onFocusChanged { active = it.isFocused }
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
        Box(Modifier.fillMaxSize().background(c.scrim).dismissOnBack(dismiss).semantics { paneTitle = message },
            contentAlignment = Alignment.Center) {
            Column(Modifier.width(480.dp).background(c.surface3, DialogShape).padding(32.dp),
                verticalArrangement = Arrangement.spacedBy(20.dp)) {
                Text(message, style = TvType.bodyLarge, color = c.ink)
                TvButton(stringResource(R.string.dismiss_notice), Modifier.fillMaxWidth().focusRequester(focus), onClick = dismiss)
            }
        }
        LaunchedEffect(Unit) { focus.requestFocus() }
    }
}
