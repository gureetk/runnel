// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel.core

import kotlinx.serialization.Serializable

/** A card and the personal or row-specific facts the TV needs to draw it. */
data class HomeCard(
    val card: ItemCard,
    val state: ChangedState? = null,
    val listedAt: Long? = null,
    val newEpisodes: Int? = null,
    val available: Boolean = card.available,
    /** On a series: its numbered episodes outside the specials that are not played (D51). */
    val unplayed: Int? = null,
    /** On a series with episodes: how many are not played, the specials too, as marking it takes them all. */
    val left: Int? = null,
) {
    val played get() = if (card.type == ItemType.SERIES) left == 0
        else state?.played == true
}

data class HomeRows(
    /** At most [HOME_PICKS]. */
    val picks: List<HomeCard> = emptyList(),
    val continuing: List<HomeCard> = emptyList(),
    val nextUp: List<HomeCard> = emptyList(),
    val recent: List<HomeCard> = emptyList(),
    val listed: List<HomeCard> = emptyList(),
)

/** The large cards of Home stand side by side, with no more to scroll to (D126). */
const val HOME_PICKS = 2

/** An entry for the TV's own home screen, with a picture of 16:9 and when the person was last there. */
data class WatchNext(val card: HomeCard, val image: CardImage?, val at: Long)

/** What a search found. [more] says that the server may have left some out, [missing] that the copy lacks some. */
data class SearchResults(val cards: List<HomeCard>, val more: Boolean = false, val missing: Boolean = false)

/** The most that one search asks for, which is the most the server gives. */
internal const val SEARCH_LIMIT = 100

@Serializable
internal data class PickAnswer(val day: String, val count: Int, val pick: PickEntry?)

@Serializable
internal data class PickEntry(val item: ItemCard)
