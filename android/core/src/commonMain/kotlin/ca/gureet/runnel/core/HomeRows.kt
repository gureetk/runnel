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
)

data class HomeRows(
    val picks: List<HomeCard> = emptyList(),
    val continuing: List<HomeCard> = emptyList(),
    val nextUp: List<HomeCard> = emptyList(),
    val recent: List<HomeCard> = emptyList(),
    val listed: List<HomeCard> = emptyList(),
)

@Serializable
internal data class PickAnswer(val day: String, val count: Int, val pick: PickEntry?)

@Serializable
internal data class PickEntry(val item: ItemCard)
