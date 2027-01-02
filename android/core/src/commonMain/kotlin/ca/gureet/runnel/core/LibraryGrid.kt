// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel.core

import androidx.sqlite.SQLiteConnection
import androidx.sqlite.SQLiteStatement

enum class LibrarySort {
    TITLE, ADDED, DATE, RATING,
    /** When it was put on My list, the newest first. */
    LISTED,
}

/** The titles of one library, or those on My list in every library, which takes [listed] and no library. */
data class GridQuery(
    val libraryId: Long = 0,
    val sort: LibrarySort = LibrarySort.TITLE,
    val genre: String? = null,
    val unwatched: Boolean = false,
    val listed: Boolean = false,
    /** Only films or only series, on My list. */
    val type: ItemType? = null,
)

/** A genre, how many films and series have it, and in which libraries. */
data class Genre(val name: String, val items: Int, val libraries: List<Long>)

data class GridPage(
    val total: Int = 0,
    val offset: Int = 0,
    val index: Int = 0,
    val cards: List<HomeCard> = emptyList(),
    val genres: Map<String, Int> = emptyMap(),
    val letters: Map<String, Int> = emptyMap(),
)

internal fun SQLiteConnection.grid(
    query: GridQuery,
    index: Int,
    anchor: Long?,
    cards: (List<Long>) -> List<HomeCard>,
): GridPage {
    // Keep the server's secondary keys even for equal dates, ratings and timestamps.
    val primary = when (query.sort) {
        LibrarySort.TITLE -> ""
        LibrarySort.DATE -> "COALESCE(i.date, CASE WHEN i.year IS NOT NULL THEN printf('%04d', i.year) END) DESC, "
        LibrarySort.RATING -> "i.rating DESC, "
        LibrarySort.ADDED -> """CASE WHEN i.type = 'series' THEN COALESCE(
            (SELECT MAX(e.added_at) FROM items e WHERE e.series_id=i.id AND e.type='episode'),
            i.added_at) ELSE i.added_at END DESC, """
        LibrarySort.LISTED -> "(SELECT l.listed_at FROM item_list l WHERE l.item_id=i.id) DESC, "
    }
    val order = "${primary}i.sort_title, i.id"
    // Match the default type in the server's list query. This also lets single-kind
    // libraries use the (library_id, type, sort_title, id) index in title order.
    val types = if (query.listed) when (query.type) {
        ItemType.MOVIE -> "i.type='movie'"
        ItemType.SERIES -> "i.type='series'"
        else -> "i.type IN ('movie','series','video')"
    } else prepare("SELECT kind FROM libraries WHERE id=?").use {
        it.bindLong(1, query.libraryId)
        if (!it.step()) return GridPage()
        when (it.getText(0)) {
            "movies" -> "i.type='movie'"
            "shows" -> "i.type='series'"
            "videos" -> "i.type='video'"
            else -> "i.type IN ('movie','series','video')"
        }
    }
    val from = buildString {
        // My list names no library. The bound one is not read then.
        append(if (query.listed) " FROM item_list m JOIN items i ON i.id=m.item_id WHERE ?1 IS NOT NULL AND $types"
            else " FROM items i WHERE i.library_id=?1 AND $types")
        if (query.genre != null) append(" AND EXISTS (SELECT 1 FROM item_genres g WHERE g.item_id=i.id AND g.genre=?2)")
        if (query.unwatched) append(" AND ($UNPLAYED)")
    }
    fun <T> read(sql: String, block: (SQLiteStatement) -> T): T = prepare(sql).use {
        it.bindLong(1, query.libraryId)
        query.genre?.let { genre -> it.bindText(2, genre) }
        block(it)
    }
    val genres = mutableMapOf<String, Int>()
    if (!query.listed) prepare("""SELECT g.genre, COUNT(*) FROM items i JOIN item_genres g ON g.item_id=i.id
        WHERE i.library_id=? AND i.type IN ('movie','series') GROUP BY g.genre ORDER BY g.genre""").use {
        it.bindLong(1, query.libraryId)
        while (it.step()) genres[it.getText(0)] = it.getLong(1).toInt()
    }
    val letters = mutableMapOf<String, Int>()
    var total = 0
    if (query.sort == LibrarySort.TITLE) {
        read("""SELECT CASE WHEN substr(i.sort_title,1,1) < 'a' THEN '#'
            WHEN substr(i.sort_title,1,1) > 'z' THEN '~' ELSE upper(substr(i.sort_title,1,1)) END AS letter,
            COUNT(*) $from GROUP BY letter ORDER BY MIN(i.sort_title)""") {
            while (it.step()) {
                letters[it.getText(0)] = total
                total += it.getLong(1).toInt()
            }
        }
    } else {
        total = read("SELECT COUNT(*) $from") { it.step(); it.getLong(0).toInt() }
    }
    if (total == 0) return GridPage(genres = genres)
    // Re-rank only on a change of filters, sort or copy. Ordinary paging uses the offset.
    // An anchor that left the list leaves its place to the card that moved up.
    val position = if (anchor == null) index.coerceIn(0, total - 1) else {
        read("SELECT pos FROM (SELECT i.id, ROW_NUMBER() OVER (ORDER BY $order)-1 AS pos $from) WHERE id=?3") {
            it.bindLong(3, anchor)
            if (it.step()) it.getLong(0).toInt() else index.coerceIn(0, total - 1)
        }
    }
    val offset = (position / 6 - 1).coerceAtLeast(0) * 6
    val ids = read("SELECT i.id $from ORDER BY $order LIMIT 24 OFFSET $offset") {
        buildList { while (it.step()) add(it.getLong(0)) }
    }
    return GridPage(total, offset, position, cards(ids), genres, letters)
}

/** The genres of every library, those with the most films and series first. */
internal fun SQLiteConnection.genres(): List<Genre> = prepare("""
    SELECT g.genre, i.library_id, COUNT(*) FROM items i JOIN item_genres g ON g.item_id=i.id
    WHERE i.type IN ('movie','series') GROUP BY g.genre, i.library_id ORDER BY g.genre, i.library_id
""").use {
    val found = linkedMapOf<String, Genre>()
    while (it.step()) {
        val name = it.getText(0)
        val before = found[name] ?: Genre(name, 0, emptyList())
        found[name] = Genre(name, before.items + it.getLong(2).toInt(), before.libraries + it.getLong(1))
    }
    found.values.sortedByDescending { genre -> genre.items }
}

// Shared with the library counts. A special or an unnumbered episode cannot keep a series here.
internal const val UNPLAYED = """
    (i.type IN ('movie', 'video') AND NOT EXISTS (
        SELECT 1 FROM item_state s WHERE s.item_id = i.id AND s.played = 1))
    OR (i.type = 'series' AND EXISTS (
        SELECT 1 FROM items e
        WHERE e.series_id = i.id AND e.type = 'episode' AND e.season > 0
          AND e.episode IS NOT NULL
          AND NOT EXISTS (SELECT 1 FROM item_state s WHERE s.item_id = e.id AND s.played = 1)))
"""
