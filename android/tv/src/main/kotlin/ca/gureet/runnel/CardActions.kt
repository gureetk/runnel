// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel

import androidx.compose.foundation.background
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.paneTitle
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.window.Dialog
import androidx.compose.ui.window.DialogProperties
import androidx.tv.material3.Text
import ca.gureet.runnel.core.*

/** What a page reads beyond the copy's cards: kept answers, and the server's when they are old. */
internal interface Details {
    suspend fun of(id: Long): KeptDetail? = null
    suspend fun person(id: Long): PersonPage? = null
    /** Asks the server and keeps the answer. False when there is nothing new to read. */
    suspend fun fetch(id: Long): Boolean = false
    suspend fun fetchPerson(id: Long): Boolean = false
    suspend fun choose(id: Long, fileId: Long) = Unit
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

    fun play(available: Boolean, missing: Int = R.string.episode_away) {
        notice = when {
            !available -> missing
            away() -> R.string.server_away
            else -> R.string.play_later
        }
    }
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
    SidePanel(card.title, dismiss, (about + listOfNotNull(card.runtimeMs?.let { duration(it) })).joinToString(" · ")) { first ->
        fun choose(act: () -> Unit) = { dismiss(); act() }
        if (!episode) {
            val listed = entry.listedAt != null
            TvListItem(stringResource(if (listed) R.string.remove_list else R.string.add_list),
                if (listed) R.drawable.ic_list_on else R.drawable.ic_list_add, Modifier.focusRequester(first),
                onClick = choose { actions.submit(card.id, ItemChange.LIST, !listed) })
        }
        TvListItem(stringResource(card.type.markLabel(!entry.played)), R.drawable.ic_check,
            if (episode) Modifier.focusRequester(first) else Modifier,
            onClick = choose { actions.mark(entry, !entry.played) })
        val series = actions.openSeries
        if (episode && series != null) TvListItem(stringResource(R.string.go_series), R.drawable.ic_shows,
            onClick = choose { series(entry) })
        if (card.type != ItemType.SERIES) TvListItem(stringResource(R.string.file_details), R.drawable.ic_info,
            detail = facts?.let { kept -> kept.detail?.let { chips(it, kept.chosen).joinToString(" · ") } }?.ifEmpty { null },
            onClick = choose { actions.files = card.id })
    }
}

/**
 * A panel from the right. It speaks its title as it opens, Back closes it, and the page behind
 * keeps its focus. A key held since before it opened does nothing in it until a fresh press.
 */
@Composable
internal fun SidePanel(title: String, dismiss: () -> Unit, detail: String = "",
    content: @Composable ColumnScope.(FocusRequester) -> Unit) {
    val c = LocalColors.current
    Dialog(dismiss, DialogProperties(usePlatformDefaultWidth = false)) {
        val first = remember { FocusRequester() }
        Box(Modifier.fillMaxSize().background(c.scrim).ignoreHeldOk().dismissOnBack(dismiss)
            .semantics { paneTitle = title }, contentAlignment = Alignment.CenterEnd) {
            Column(Modifier.width(400.dp).fillMaxHeight().background(c.surface2)
                .verticalScroll(rememberScrollState()).padding(SafeArea),
                verticalArrangement = Arrangement.spacedBy(8.dp)) {
                Text(title, color = c.ink, style = TvType.titleLarge, maxLines = 3, overflow = TextOverflow.Ellipsis)
                if (detail.isNotEmpty()) Text(detail, color = c.muted, style = TvType.bodyLarge,
                    maxLines = 3, overflow = TextOverflow.Ellipsis)
                content(first)
            }
        }
        LaunchedEffect(Unit) { first.requestFocus() }
    }
}
