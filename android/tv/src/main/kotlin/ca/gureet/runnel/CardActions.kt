// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel

import androidx.compose.foundation.layout.*
import androidx.compose.runtime.*
import androidx.compose.ui.Modifier
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.res.stringResource
import ca.gureet.runnel.core.*
import kotlinx.coroutines.delay

/** What a page needs beyond the copy's cards: kept answers, the server's when they are old, and the player. */
internal interface Details {
    suspend fun of(id: Long): KeptDetail? = null
    suspend fun person(id: Long): PersonPage? = null
    /** Asks the server and keeps the answer. False when there is nothing new to read. */
    suspend fun fetch(id: Long): Boolean = false
    suspend fun fetchPerson(id: Long): Boolean = false
    suspend fun choose(id: Long, fileId: Long) = Unit
    fun play(id: Long, fromStart: Boolean) = Unit
    /** Play of this item may be next: it has the focus, and has had it for a moment. */
    fun ready(id: Long) = Unit
}

internal object NoDetails : Details

/** What a card's menu or a page's buttons ask for. One panel, question or notice is open at a time. */
internal class CardActions(
    private val away: () -> Boolean,
    private val change: (PageChange) -> Unit,
    val details: Details,
    val openSeries: ((HomeCard) -> Unit)?,
) {
    var menu by mutableStateOf<HomeCard?>(null)
    var marking by mutableStateOf<Pair<HomeCard, Boolean>?>(null)
    var files by mutableStateOf<Long?>(null)
    var notice by mutableStateOf<Int?>(null)

    fun submit(id: Long, kind: ItemChange, value: Boolean) {
        if (away()) notice = R.string.server_away else change(PageChange(id, kind, value))
    }

    /** One press can mark many episodes or films. That asks first. */
    fun mark(card: HomeCard, played: Boolean) {
        if (card.card.type == ItemType.SERIES || card.card.type == ItemType.COLLECTION) marking = card to played
        else submit(card.card.id, ItemChange.PLAYED, played)
    }

    fun play(id: Long, available: Boolean = true, fromStart: Boolean = false) {
        if (!available) notice = R.string.episode_away
        else if (away()) notice = R.string.server_away
        else details.play(id, fromStart)
    }
}

/** Gets ready what OK would play here, once it has had the focus for half a second. Null for nothing. [version] is the one chosen. */
@Composable
internal fun GetReady(details: Details, id: Long?, version: Long? = null) = LaunchedEffect(details, id, version) {
    if (id == null) return@LaunchedEffect
    delay(500)
    details.ready(id)
}

@Composable
internal fun rememberCardActions(home: Home, details: Details, change: (PageChange) -> Unit,
    openSeries: ((HomeCard) -> Unit)? = null): CardActions {
    val away by rememberUpdatedState(home.serverAway)
    val send by rememberUpdatedState(change)
    val series by rememberUpdatedState(openSeries)
    return remember(details) {
        CardActions({ away }, { send(it) }, details, if (openSeries == null) null else { card -> series?.invoke(card) })
    }
}

@Composable
internal fun CardPanels(actions: CardActions) {
    actions.menu?.let { CardMenu(it, actions) { actions.menu = null } }
    actions.files?.let { FileDetails(it, actions.details) { actions.files = null } }
    actions.marking?.let { (card, played) ->
        val label = stringResource(card.card.type.markLabel(played))
        TvDialog(stringResource(R.string.confirm_series, label),
            stringResource(if (card.card.type == ItemType.SERIES) R.string.confirm_episodes else R.string.confirm_films,
                card.card.title),
            stringResource(R.string.safe_cancel), label, { actions.marking = null }) {
            actions.marking = null
            actions.submit(card.card.id, ItemChange.PLAYED, played)
        }
    }
    actions.notice?.let { Notice(stringResource(it)) { actions.notice = null } }
}

internal fun ItemType.markLabel(played: Boolean) = when (this) {
    ItemType.SERIES -> if (played) R.string.series_played else R.string.series_unplayed
    ItemType.COLLECTION -> if (played) R.string.collection_played else R.string.collection_unplayed
    else -> if (played) R.string.mark_played else R.string.mark_unplayed
}

@Composable
private fun CardMenu(entry: HomeCard, actions: CardActions, dismiss: () -> Unit) {
    val card = entry.card
    val episode = card.type == ItemType.EPISODE
    val facts by produceState<KeptDetail?>(null, card.id) { value = actions.details.of(card.id) }
    val about = if (episode) listOfNotNull(card.seriesTitle,
        episodeNumber(card.season, card.episode, card.episodeEnd, card.absolute)) else listOfNotNull(card.year?.toString())
    val detail = (about + listOfNotNull(card.runtimeMs?.let { duration(it) })).joinToString(" · ")
    SidePanel(card.title, dismiss, toEdge = true, header = { PanelTitle(card.title, detail) }) { first ->
        fun choose(act: () -> Unit) = { dismiss(); act() }
        if (episode) {
            TvListItem(stringResource(R.string.play), R.drawable.ic_play, Modifier.focusRequester(first), trail = null,
                onClick = choose { actions.play(card.id, entry.available) })
            if ((entry.state?.positionMs ?: 0) > 0) TvListItem(stringResource(R.string.play_beginning), R.drawable.ic_restart, trail = null,
                onClick = choose { actions.play(card.id, entry.available, fromStart = true) })
        } else {
            val listed = entry.listedAt != null
            TvListItem(stringResource(if (listed) R.string.remove_list else R.string.add_list),
                if (listed) R.drawable.ic_list_on else R.drawable.ic_list_add, Modifier.focusRequester(first),
                onClick = choose { actions.submit(card.id, ItemChange.LIST, !listed) })
        }
        TvListItem(stringResource(card.type.markLabel(!entry.played)), R.drawable.ic_check,
            onClick = choose { actions.mark(entry, !entry.played) })
        val series = actions.openSeries
        if (episode && series != null) TvListItem(stringResource(R.string.go_series), R.drawable.ic_shows,
            onClick = choose { series(entry) })
        if (card.type != ItemType.SERIES) TvListItem(stringResource(R.string.file_details), R.drawable.ic_info,
            detail = facts?.let { kept -> kept.detail?.let { chips(it, kept.chosen).joinToString(" · ") } }?.ifEmpty { null },
            onClick = choose { actions.files = card.id })
    }
}
