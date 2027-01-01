// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel.core

import androidx.sqlite.SQLiteConnection

data class Episode(
    val id: Long,
    val seasonId: Long,
    val season: Int,
    val number: Int?,
    val title: String,
    val end: Int? = null,
    val absolute: Int? = null,
    val order: Double? = null,
    val overview: String? = null,
    val date: String? = null,
    val runtimeMs: Long? = null,
    val thumb: CardImage? = null,
    val available: Boolean = true,
    val played: Boolean = false,
    val positionMs: Long = 0,
    val lastPlayedAt: Long? = null,
)

data class Season(val id: Long, val number: Int, val episodes: List<Episode>) {
    val unplayed = episodes.count { !it.played }
}

/**
 * Episodes arrive in the server's list order, including its UTF-8 title tie-break.
 * A film's page has its collection and that collection's films. A collection's page has its own.
 */
data class ItemPage(
    val item: HomeCard,
    val episodes: List<Episode> = emptyList(),
    val collection: HomeCard? = null,
    val films: List<HomeCard> = emptyList(),
    val kept: KeptDetail? = null,
    /** On a series, the details of the episode that Play would start. */
    val keptEpisode: KeptDetail? = null,
) {
    val seasons = episodes.groupBy { it.seasonId }.map { (id, rows) -> Season(id, rows.first().season, rows) }
    val absolute = episodes.any { it.absolute != null }
    val unplayed = episodes.count { it.season > 0 && it.number != null && !it.played }
    val played = if (item.card.type == ItemType.SERIES) episodes.isNotEmpty() && episodes.all { it.played }
        else if (item.card.type == ItemType.COLLECTION) films.isNotEmpty() && films.all { it.played }
        else item.state?.played == true
    val resume = episodes.resumeEpisode()
    /** On a collection: the first film not played, in order, which its main button plays. */
    val nextFilm = films.firstOrNull { !it.played }
    /** The item whose file the main button plays, with what is known of that file. */
    val playing = if (item.card.type == ItemType.SERIES) keptEpisode else kept
    val playingId = if (item.card.type == ItemType.SERIES) resume?.id else item.card.id
    /** What to ask the server for: nothing kept, or kept from before the card last changed. */
    val stale = listOfNotNull(item.card.id.takeIf { kept?.current == false },
        resume?.id.takeIf { keptEpisode?.current == false })
}

// internal/db/state.go, resumeOf. Only the middle step excludes specials and unnumbered
// episodes. A gap before the last played episode does not make it Next up.
private fun List<Episode>.resumeEpisode(): Episode? {
    val latest = compareBy<Episode>({ it.lastPlayedAt }, { it.season }, { it.number?.toDouble() ?: it.order ?: 1e9 })
    filter { !it.played && it.positionMs > 0 }.maxWithOrNull(latest)?.let { return it }
    val numbered = filter { it.season > 0 && it.number != null }
    val last = numbered.filter { it.played }.maxWithOrNull(latest)
    return numbered.asSequence().filter {
        !it.played && (last == null || it.season > last.season ||
            it.season == last.season && it.number!! > last.number!!)
    }.minWithOrNull(compareBy({ it.season }, { it.number }, { it.absolute ?: 0 }, { it.id })) ?: firstOrNull()
}

// One indexed read for the whole series. Do not open a set of card queries per episode.
internal fun SQLiteConnection.episodes(series: HomeCard): List<Episode> = prepare("""
    SELECT e.id, e.season_id, e.season, e.episode, e.title, e.episode_end, e.absolute_number,
           e.episode_order, e.overview, e.date, e.runtime_ms, e.available,
           s.played, s.position_ms, s.last_played_at, t.image_key, t.widths, t.aspect, t.color
    FROM items e JOIN items p ON p.id=e.season_id AND p.series_id=e.series_id AND p.type='season'
    LEFT JOIN item_state s ON s.item_id=e.id
    LEFT JOIN item_images t ON t.item_id=e.id AND t.kind='thumb'
    WHERE e.series_id=? AND e.type='episode' AND e.library_id=? AND p.library_id=e.library_id
    ORDER BY e.season=0, e.season, COALESCE(e.episode, e.episode_order, 1e9),
             COALESCE(e.absolute_number, 0), e.sort_title, e.id
""").use { row ->
    row.bindLong(1, series.card.id)
    row.bindLong(2, series.card.libraryId)
    buildList {
        while (row.step()) {
            add(Episode(
                id = row.getLong(0), seasonId = row.getLong(1), season = row.getLong(2).toInt(),
                number = nullableInt(row, 3), title = row.getText(4), end = nullableInt(row, 5),
                absolute = nullableInt(row, 6), order = nullableDouble(row, 7),
                overview = nullableText(row, 8), date = nullableText(row, 9), runtimeMs = nullableLong(row, 10),
                available = series.available && row.getLong(11) == 1L, played = nullableLong(row, 12) == 1L,
                positionMs = nullableLong(row, 13) ?: 0L, lastPlayedAt = nullableLong(row, 14),
                thumb = nullableText(row, 15)?.let {
                    CardImage(it, row.getText(16).split(',').mapNotNull(String::toIntOrNull),
                        nullableDouble(row, 17), nullableText(row, 18))
                },
            ))
        }
    }
}

enum class ItemChange { LIST, PLAYED }
